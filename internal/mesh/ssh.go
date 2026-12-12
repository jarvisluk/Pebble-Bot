package mesh

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	// EnvSSHSessionID is the SSH env variable used to create or reattach a persistent shell session.
	EnvSSHSessionID = "PEBBLE_SSH_SESSION"
	// EnvSSHWorkspace is the SSH env variable optionally requesting a workspace name.
	EnvSSHWorkspace = "PEBBLE_SSH_WORKSPACE"

	defaultScrollbackBytes = 64 * 1024
	defaultSessionIdleTTL  = 30 * time.Minute
	maxPersistentSessionID = 128
)

var (
	// ErrSSHUnauthorized indicates the peer failed SSH policy authorization.
	ErrSSHUnauthorized = errors.New("mesh ssh unauthorized")
	// ErrSSHInvalidPolicy indicates the authorization callback returned an unsafe or invalid policy.
	ErrSSHInvalidPolicy = errors.New("invalid mesh ssh policy")
	// ErrPathEscapesRoot indicates an SFTP or cwd path attempted to escape AllowedRoot.
	ErrPathEscapesRoot = errors.New("path escapes allowed workspace root")
)

// SSHAuthReq describes an incoming SSH session authorization request over StreamSSH.
type SSHAuthReq struct {
	User      string
	SessionID string
	Workspace string
}

// SSHPolicy pins the filesystem root, working directory, and capabilities for an authorized peer.
type SSHPolicy struct {
	// AllowedRoot is the mandatory directory root that pins cwd and SFTP access.
	AllowedRoot string
	// WorkDir is the initial working directory (defaults to AllowedRoot; must reside inside AllowedRoot).
	WorkDir string
	// AllowExec allows non-interactive SSH exec commands.
	AllowExec bool
	// AllowShell allows interactive PTY / persistent shell sessions.
	AllowShell bool
	// AllowSFTP allows SFTP file transfer scoped strictly to AllowedRoot.
	AllowSFTP bool
	// ReadOnlySFTP restricts SFTP operations to read-only access.
	ReadOnlySFTP bool
	// Shell overrides the interactive shell binary (defaults to $SHELL or /bin/sh).
	Shell string
	// Env appends additional KEY=VALUE environment entries for executed processes.
	Env []string
	// MaxSessionIdle sets how long a detached persistent shell survives before automatic cleanup.
	// Zero uses the default (30m); negative disables idle expiration.
	MaxSessionIdle time.Duration
	// ScrollbackBytes sets the replay buffer capacity for persistent shells (default 64 KiB).
	ScrollbackBytes int
}

// SSHAuthorizer authorizes an already mTLS-verified PeerID and returns its pinned SSHPolicy.
type SSHAuthorizer func(peer PeerID, req SSHAuthReq) (SSHPolicy, error)

type validatedSSHPolicy struct {
	SSHPolicy
	realRoot string
	workDir  string
}

func validateSSHPolicy(p SSHPolicy) (*validatedSSHPolicy, error) {
	root := strings.TrimSpace(p.AllowedRoot)
	if root == "" {
		return nil, fmt.Errorf("%w: AllowedRoot is required", ErrSSHInvalidPolicy)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve AllowedRoot: %v", ErrSSHInvalidPolicy, err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: AllowedRoot unavailable: %v", ErrSSHInvalidPolicy, err)
	}
	st, err := os.Stat(realRoot)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%w: AllowedRoot must be an existing directory", ErrSSHInvalidPolicy)
	}

	workDir := strings.TrimSpace(p.WorkDir)
	if workDir == "" {
		workDir = realRoot
	} else {
		if !filepath.IsAbs(workDir) {
			workDir = filepath.Join(realRoot, workDir)
		}
		absWork, err := filepath.Abs(workDir)
		if err != nil {
			return nil, fmt.Errorf("%w: resolve WorkDir: %v", ErrSSHInvalidPolicy, err)
		}
		realWork, err := filepath.EvalSymlinks(absWork)
		if err != nil {
			return nil, fmt.Errorf("%w: WorkDir unavailable: %v", ErrSSHInvalidPolicy, err)
		}
		wst, err := os.Stat(realWork)
		if err != nil || !wst.IsDir() {
			return nil, fmt.Errorf("%w: WorkDir must be an existing directory", ErrSSHInvalidPolicy)
		}
		if !isSubpath(realRoot, realWork) {
			return nil, fmt.Errorf("%w: WorkDir %q escapes AllowedRoot %q", ErrSSHInvalidPolicy, realWork, realRoot)
		}
		workDir = realWork
	}

	if p.ScrollbackBytes <= 0 {
		p.ScrollbackBytes = defaultScrollbackBytes
	}
	if p.MaxSessionIdle == 0 {
		p.MaxSessionIdle = defaultSessionIdleTTL
	}
	return &validatedSSHPolicy{
		SSHPolicy: p,
		realRoot:  realRoot,
		workDir:   workDir,
	}, nil
}

// SSHServer serves embedded SSH exec, interactive PTY, persistent reconnectable shells,
// and root-scoped SFTP directly over QUIC StreamSSH without opening TCP port 22 or using authorized_keys.
type SSHServer struct {
	hostSigner ssh.Signer
	authorize  SSHAuthorizer

	mu       sync.Mutex
	closed   bool
	sessions map[persistentSessionKey]*persistentSession
	wg       sync.WaitGroup
}

// NewSSHServer constructs an embedded SSHServer using id's Ed25519 key as the SSH host key.
// authorize must be non-nil (fail closed).
func NewSSHServer(id *Identity, authorize SSHAuthorizer) (*SSHServer, error) {
	if id == nil || len(id.PrivateKey) == 0 {
		return nil, errors.New("valid mesh identity is required for SSH server")
	}
	if authorize == nil {
		return nil, errors.New("SSH authorizer callback is required")
	}
	signer, err := ssh.NewSignerFromKey(id.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("create SSH host signer from Ed25519 identity: %w", err)
	}
	return &SSHServer{
		hostSigner: signer,
		authorize:  authorize,
		sessions:   make(map[persistentSessionKey]*persistentSession),
	}, nil
}

// AttachToNode registers this SSHServer to handle StreamSSH streams on node.
func (s *SSHServer) AttachToNode(node *Node) {
	if node == nil {
		return
	}
	node.HandleStream(StreamSSH, s.HandleStream)
}

// HandleStream serves one inbound StreamSSH connection from an already mTLS-verified peer.
func (s *SSHServer) HandleStream(ctx context.Context, peer PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed || peer.IsZero() {
		return
	}

	conn := asNetConn(stream, peer)

	var (
		policyMu sync.Mutex
		policy   *validatedSSHPolicy
		authReq  SSHAuthReq
	)

	srvCfg := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-PebbleMesh",
		NoClientAuth:  true,
		NoClientAuthCallback: func(meta ssh.ConnMetadata) (*ssh.Permissions, error) {
			req := parseSSHUserMetadata(meta.User())
			pol, err := s.authorize(peer, req)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrSSHUnauthorized, err)
			}
			vpol, err := validateSSHPolicy(pol)
			if err != nil {
				return nil, err
			}
			policyMu.Lock()
			policy = vpol
			authReq = req
			policyMu.Unlock()
			return &ssh.Permissions{
				Extensions: map[string]string{
					"peer_id": peer.String(),
				},
			}, nil
		},
	}
	srvCfg.AddHostKey(s.hostSigner)

	sconn, chans, reqs, err := ssh.NewServerConn(conn, srvCfg)
	if err != nil {
		return
	}
	defer func() { _ = sconn.Close() }()

	policyMu.Lock()
	activePolicy := policy
	initialReq := authReq
	policyMu.Unlock()
	if activePolicy == nil {
		return
	}

	connDone := make(chan struct{})
	defer close(connDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = sconn.Close()
		case <-connDone:
		}
	}()

	go ssh.DiscardRequests(reqs)

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "only session channels are supported")
			continue
		}
		ch, chReqs, err := newChan.Accept()
		if err != nil {
			continue
		}
		s.wg.Add(1)
		go func(c ssh.Channel, r <-chan *ssh.Request) {
			defer s.wg.Done()
			s.handleSessionChannel(ctx, peer, activePolicy, initialReq, c, r)
		}(ch, chReqs)
	}
}

// ActiveSessions returns the active persistent shell session IDs belonging to peer.
func (s *SSHServer) ActiveSessions(peer PeerID) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]struct{})
	var ids []string
	for k, ps := range s.sessions {
		if k.peer == peer && !ps.isExited() {
			if _, ok := seen[k.id]; !ok {
				seen[k.id] = struct{}{}
				ids = append(ids, k.id)
			}
		}
	}
	sort.Strings(ids)
	return ids
}

// CloseSession terminates and removes all persistent shell sessions owned by peer with sessionID.
func (s *SSHServer) CloseSession(peer PeerID, sessionID string) error {
	s.mu.Lock()
	var matched []*persistentSession
	for k, ps := range s.sessions {
		if k.peer == peer && k.id == sessionID {
			matched = append(matched, ps)
			delete(s.sessions, k)
		}
	}
	s.mu.Unlock()
	if len(matched) == 0 {
		return os.ErrNotExist
	}
	for _, ps := range matched {
		ps.terminate()
	}
	return nil
}

// Close shuts down all persistent shell sessions managed by the SSHServer.
func (s *SSHServer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	sessions := make([]*persistentSession, 0, len(s.sessions))
	for _, ps := range s.sessions {
		sessions = append(sessions, ps)
	}
	s.sessions = make(map[persistentSessionKey]*persistentSession)
	s.mu.Unlock()

	for _, ps := range sessions {
		ps.terminate()
	}
	s.wg.Wait()
	return nil
}

type ptyConfig struct {
	requested bool
	term      string
	cols      uint16
	rows      uint16
}

func (s *SSHServer) handleSessionChannel(
	ctx context.Context,
	peer PeerID,
	policy *validatedSSHPolicy,
	initialReq SSHAuthReq,
	ch ssh.Channel,
	reqs <-chan *ssh.Request,
) {
	defer func() { _ = ch.Close() }()

	var (
		ptyCfg       ptyConfig
		activePolicy = policy
		activeReq    = initialReq
		sessionID    = strings.TrimSpace(initialReq.SessionID)
		clientEnv    = make(map[string]string)
		started      bool
	)

	var (
		procMu    sync.Mutex
		activeCmd *exec.Cmd
		activePTY *os.File
		activePS  *persistentSession
	)

	reqDone := make(chan struct{})
	var startCh = make(chan func(), 1)

	go func() {
		defer close(reqDone)
		for req := range reqs {
			switch req.Type {
			case "pty-req":
				termName, cols, rows, ok := parsePTYReq(req.Payload)
				if !ok || started {
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
					continue
				}
				ptyCfg = ptyConfig{
					requested: true,
					term:      termName,
					cols:      cols,
					rows:      rows,
				}
				if req.WantReply {
					_ = req.Reply(true, nil)
				}

			case "window-change":
				cols, rows, ok := parseWindowChange(req.Payload)
				if ok {
					procMu.Lock()
					p := activePTY
					ps := activePS
					procMu.Unlock()
					if ps != nil {
						_ = ps.resize(cols, rows)
					} else if p != nil {
						_ = resizePTY(p, cols, rows)
					}
				}
				if req.WantReply {
					_ = req.Reply(ok, nil)
				}

			case "env":
				k, v, ok := parseEnvReq(req.Payload)
				accepted := ok && !started
				if accepted {
					switch k {
					case EnvSSHSessionID, EnvSSHWorkspace:
						nextReq := activeReq
						if k == EnvSSHSessionID {
							nextReq.SessionID = strings.TrimSpace(v)
						} else {
							nextReq.Workspace = strings.TrimSpace(v)
						}
						if nextReq != activeReq {
							pol, aerr := s.authorize(peer, nextReq)
							if aerr != nil {
								accepted = false
							} else if vpol, verr := validateSSHPolicy(pol); verr != nil {
								accepted = false
							} else {
								activeReq = nextReq
								activePolicy = vpol
								sessionID = nextReq.SessionID
							}
						}
					default:
						if isSafeClientEnvKey(k) {
							clientEnv[k] = v
						}
					}
				}
				if req.WantReply {
					_ = req.Reply(accepted, nil)
				}

			case "signal":
				sigName, ok := parseSingleString(req.Payload)
				if ok {
					procMu.Lock()
					cmd := activeCmd
					ps := activePS
					procMu.Unlock()
					if ps != nil {
						_ = ps.signal(sigName)
					} else if cmd != nil {
						_ = sendProcessSignal(cmd, sigName)
					}
				}
				if req.WantReply {
					_ = req.Reply(ok, nil)
				}

			case "exec":
				cmdStr, ok := parseSingleString(req.Payload)
				if !ok || started || !activePolicy.AllowExec {
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
					continue
				}
				started = true
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				capturedPTY := ptyCfg
				capturedEnv := copyStringMap(clientEnv)
				capturedPolicy := activePolicy
				startCh <- func() {
					code := s.runExec(ctx, capturedPolicy, cmdStr, capturedPTY, capturedEnv, ch, func(cmd *exec.Cmd, p *os.File) {
						procMu.Lock()
						activeCmd = cmd
						activePTY = p
						procMu.Unlock()
					})
					sendExitStatus(ch, code)
				}

			case "shell":
				if started || !activePolicy.AllowShell {
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
					continue
				}
				started = true
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				capturedPTY := ptyCfg
				capturedEnv := copyStringMap(clientEnv)
				capturedSID := sessionID
				capturedPolicy := activePolicy
				startCh <- func() {
					if capturedSID != "" {
						code, exited := s.runPersistentShell(ctx, peer, capturedPolicy, capturedSID, capturedPTY, capturedEnv, ch, func(ps *persistentSession) {
							procMu.Lock()
							activePS = ps
							procMu.Unlock()
						})
						if exited {
							sendExitStatus(ch, code)
						}
					} else {
						code := s.runEphemeralShell(ctx, capturedPolicy, capturedPTY, capturedEnv, ch, func(cmd *exec.Cmd, p *os.File) {
							procMu.Lock()
							activeCmd = cmd
							activePTY = p
							procMu.Unlock()
						})
						sendExitStatus(ch, code)
					}
				}

			case "subsystem":
				subName, ok := parseSingleString(req.Payload)
				if !ok || started || subName != "sftp" || !activePolicy.AllowSFTP {
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
					continue
				}
				started = true
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				capturedPolicy := activePolicy
				startCh <- func() {
					handlers := newScopedSFTPHandlers(capturedPolicy.realRoot, capturedPolicy.ReadOnlySFTP)
					srv := sftp.NewRequestServer(ch, handlers, sftp.WithStartDirectory("/"))
					_ = srv.Serve()
					_ = srv.Close()
				}

			default:
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
			}
		}
	}()

	select {
	case fn := <-startCh:
		fn()
	case <-reqDone:
	case <-ctx.Done():
	}
	_ = ch.Close()
	<-reqDone
}

func (s *SSHServer) buildProcessEnv(policy *validatedSSHPolicy, ptyCfg ptyConfig, clientEnv map[string]string) []string {
	env := append([]string(nil), os.Environ()...)
	env = append(env,
		"PWD="+policy.workDir,
		"PEBBLE_WORKSPACE="+policy.realRoot,
	)
	if ptyCfg.requested && strings.TrimSpace(ptyCfg.term) != "" {
		env = append(env, "TERM="+ptyCfg.term)
	}
	for k, v := range clientEnv {
		env = append(env, k+"="+v)
	}
	env = append(env, policy.Env...)
	return env
}

func (s *SSHServer) runExec(
	ctx context.Context,
	policy *validatedSSHPolicy,
	command string,
	ptyCfg ptyConfig,
	clientEnv map[string]string,
	ch ssh.Channel,
	onStart func(*exec.Cmd, *os.File),
) uint32 {
	bin, args := execCommandArgs(command)
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, bin, args...)
	cmd.Dir = policy.workDir
	cmd.Env = s.buildProcessEnv(policy, ptyCfg, clientEnv)

	if ptyCfg.requested {
		ptmx, err := startCommandPTY(cmd, ptyCfg.cols, ptyCfg.rows)
		if err == nil {
			onStart(cmd, ptmx)
			return bridgePTYChannel(cmd, ptmx, ch, cancel)
		}
	}

	cmd.Stdin = ch
	cmd.Stdout = ch
	cmd.Stderr = ch.Stderr()
	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintf(ch.Stderr(), "exec failed: %v\n", err)
		return 127
	}
	onStart(cmd, nil)
	return waitExitCode(cmd)
}

func (s *SSHServer) runEphemeralShell(
	ctx context.Context,
	policy *validatedSSHPolicy,
	ptyCfg ptyConfig,
	clientEnv map[string]string,
	ch ssh.Channel,
	onStart func(*exec.Cmd, *os.File),
) uint32 {
	shellBin := defaultInteractiveShell(policy.Shell)
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, shellBin)
	cmd.Dir = policy.workDir
	cmd.Env = s.buildProcessEnv(policy, ptyCfg, clientEnv)

	if ptyCfg.requested {
		ptmx, err := startCommandPTY(cmd, ptyCfg.cols, ptyCfg.rows)
		if err == nil {
			onStart(cmd, ptmx)
			return bridgePTYChannel(cmd, ptmx, ch, cancel)
		}
	}

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return 1
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return 1
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return 1
	}
	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintf(ch.Stderr(), "shell start failed: %v\n", err)
		return 127
	}
	onStart(cmd, nil)

	var outWG sync.WaitGroup
	outWG.Add(2)
	go func() {
		defer outWG.Done()
		_, _ = io.Copy(ch, stdoutPipe)
	}()
	go func() {
		defer outWG.Done()
		_, _ = io.Copy(ch.Stderr(), stderrPipe)
	}()
	go func() {
		_, _ = io.Copy(stdinPipe, ch)
		_ = stdinPipe.Close()
	}()

	outWG.Wait()
	return waitExitCode(cmd)
}

func bridgePTYChannel(cmd *exec.Cmd, ptmx *os.File, ch ssh.Channel, cancel context.CancelFunc) uint32 {
	defer func() { _ = ptmx.Close() }()

	doneOut := make(chan struct{})
	go func() {
		defer close(doneOut)
		_, _ = io.Copy(ch, ptmx)
	}()

	go func() {
		_, _ = io.Copy(ptmx, ch)
		// On client close/EOF for ephemeral shell, cancel context so shell exits cleanly.
		cancel()
	}()

	<-doneOut
	return waitExitCode(cmd)
}

func waitExitCode(cmd *exec.Cmd) uint32 {
	err := cmd.Wait()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if code >= 0 {
			return uint32(code)
		}
	}
	return 1
}

type persistentSessionKey struct {
	peer     PeerID
	realRoot string
	id       string
}

type attachedClient struct {
	w        io.Writer
	writeMu  sync.Mutex
	detachCh chan struct{}
	activity chan struct{}
	once     sync.Once
}

func (a *attachedClient) write(p []byte) (int, error) {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	n, err := a.w.Write(p)
	if n > 0 && a.activity != nil {
		select {
		case a.activity <- struct{}{}:
		default:
		}
	}
	return n, err
}

func (a *attachedClient) detach() {
	a.once.Do(func() {
		close(a.detachCh)
	})
}

type persistentSession struct {
	server *SSHServer
	key    persistentSessionKey
	cmd    *exec.Cmd
	ptmx   *os.File
	stdin  io.WriteCloser
	idle   time.Duration

	mu         sync.Mutex
	scrollback *ringBuffer
	attached   *attachedClient
	exited     bool
	exitCode   uint32
	idleTimer  *time.Timer
	doneCh     chan struct{}
	termOnce   sync.Once
}

func (s *SSHServer) runPersistentShell(
	ctx context.Context,
	peer PeerID,
	policy *validatedSSHPolicy,
	sessionID string,
	ptyCfg ptyConfig,
	clientEnv map[string]string,
	ch ssh.Channel,
	onAttach func(*persistentSession),
) (uint32, bool) {
	if len(sessionID) > maxPersistentSessionID {
		_, _ = fmt.Fprintf(ch.Stderr(), "invalid session id: exceeds %d bytes\n", maxPersistentSessionID)
		return 2, true
	}

	ps, err := s.getOrCreatePersistentSession(peer, sessionID, policy, ptyCfg, clientEnv)
	if err != nil {
		_, _ = fmt.Fprintf(ch.Stderr(), "persistent shell error: %v\n", err)
		return 1, true
	}
	onAttach(ps)

	if ptyCfg.requested {
		_ = ps.resize(ptyCfg.cols, ptyCfg.rows)
	}

	att, alreadyExited, exitCode := ps.attach(ch)
	if alreadyExited {
		return exitCode, true
	}

	// Copy stdin from the currently attached SSH channel into the persistent shell.
	// When the client disconnects (e.g. Wi-Fi switch or sleep), ch.Read returns EOF/error
	// and we ONLY detach the client — the underlying shell process keeps running!
	stdinDone := make(chan struct{})
	go func() {
		defer close(stdinDone)
		buf := make([]byte, 4096)
		for {
			n, rerr := ch.Read(buf)
			if n > 0 {
				if _, werr := ps.writeInput(buf[:n]); werr != nil {
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	select {
	case <-stdinDone:
		// If the client closed only stdin (e.g. piped commands) while keeping the SSH channel open,
		// allow buffered commands to flush output or exit before detaching without killing the shell.
		drainTimer := time.NewTimer(150 * time.Millisecond)
		defer drainTimer.Stop()
	drainLoop:
		for {
			select {
			case <-att.activity:
				if !drainTimer.Stop() {
					select {
					case <-drainTimer.C:
					default:
					}
				}
				drainTimer.Reset(150 * time.Millisecond)
			case <-ps.doneCh:
				ps.detach(att)
				return ps.getExitCode(), true
			case <-att.detachCh:
				if ps.isExited() {
					<-ps.doneCh
					return ps.getExitCode(), true
				}
				return 0, false
			case <-ctx.Done():
				ps.detach(att)
				return 0, false
			case <-drainTimer.C:
				break drainLoop
			}
		}
		ps.detach(att)
		if ps.isExited() {
			<-ps.doneCh
			return ps.getExitCode(), true
		}
		return 0, false
	case <-att.detachCh:
		// Superseded by a newer client attachment or session shutdown.
		if ps.isExited() {
			<-ps.doneCh
			return ps.getExitCode(), true
		}
		return 0, false
	case <-ps.doneCh:
		ps.detach(att)
		return ps.getExitCode(), true
	case <-ctx.Done():
		ps.detach(att)
		return 0, false
	}
}

func (s *SSHServer) getOrCreatePersistentSession(
	peer PeerID,
	sessionID string,
	policy *validatedSSHPolicy,
	ptyCfg ptyConfig,
	clientEnv map[string]string,
) (*persistentSession, error) {
	key := persistentSessionKey{peer: peer, realRoot: policy.realRoot, id: sessionID}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("ssh server closed")
	}
	if existing, ok := s.sessions[key]; ok && !existing.isExited() {
		s.mu.Unlock()
		return existing, nil
	}
	s.mu.Unlock()

	shellBin := defaultInteractiveShell(policy.Shell)
	cmd := exec.Command(shellBin)
	cmd.Dir = policy.workDir
	cmd.Env = s.buildProcessEnv(policy, ptyCfg, clientEnv)

	var (
		ptmx   *os.File
		stdin  io.WriteCloser
		stdout io.ReadCloser
		stderr io.ReadCloser
		err    error
	)

	if ptyCfg.requested {
		ptmx, err = startCommandPTY(cmd, ptyCfg.cols, ptyCfg.rows)
	}
	if ptmx == nil {
		// Fall back to standard pipes when PTY was not requested or unavailable.
		cmd = exec.Command(shellBin)
		cmd.Dir = policy.workDir
		cmd.Env = s.buildProcessEnv(policy, ptyCfg, clientEnv)
		stdin, err = cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		stdout, err = cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		stderr, err = cmd.StderrPipe()
		if err != nil {
			return nil, err
		}
		if err = cmd.Start(); err != nil {
			return nil, err
		}
	}

	ps := &persistentSession{
		server:     s,
		key:        key,
		cmd:        cmd,
		ptmx:       ptmx,
		stdin:      stdin,
		idle:       policy.MaxSessionIdle,
		scrollback: newRingBuffer(policy.ScrollbackBytes),
		doneCh:     make(chan struct{}),
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		ps.terminate()
		return nil, errors.New("ssh server closed")
	}
	if existing, ok := s.sessions[key]; ok && !existing.isExited() {
		s.mu.Unlock()
		ps.terminate()
		return existing, nil
	}
	s.sessions[key] = ps
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		ps.runOutputLoop(stdout, stderr)
	}()

	return ps, nil
}

func (ps *persistentSession) runOutputLoop(stdout, stderr io.ReadCloser) {
	defer close(ps.doneCh)

	pump := func(r io.Reader) {
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				ps.mu.Lock()
				ps.scrollback.Write(chunk)
				att := ps.attached
				ps.mu.Unlock()
				if att != nil {
					_, _ = att.write(chunk)
				}
			}
			if err != nil {
				return
			}
		}
	}

	if ps.ptmx != nil {
		pump(ps.ptmx)
	} else {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); pump(stdout) }()
		go func() { defer wg.Done(); pump(stderr) }()
		wg.Wait()
	}

	code := waitExitCode(ps.cmd)

	ps.mu.Lock()
	ps.exited = true
	ps.exitCode = code
	if ps.idleTimer != nil {
		ps.idleTimer.Stop()
		ps.idleTimer = nil
	}
	att := ps.attached
	ps.attached = nil
	ps.mu.Unlock()

	if att != nil {
		att.detach()
	}
	if ps.ptmx != nil {
		_ = ps.ptmx.Close()
	}
	if ps.stdin != nil {
		_ = ps.stdin.Close()
	}

	ps.server.mu.Lock()
	if ps.server.sessions[ps.key] == ps {
		delete(ps.server.sessions, ps.key)
	}
	ps.server.mu.Unlock()
}

func (ps *persistentSession) attach(w io.Writer) (*attachedClient, bool, uint32) {
	att := &attachedClient{
		w:        w,
		detachCh: make(chan struct{}),
		activity: make(chan struct{}, 1),
	}

	ps.mu.Lock()
	if ps.idleTimer != nil {
		ps.idleTimer.Stop()
		ps.idleTimer = nil
	}
	replay := ps.scrollback.Bytes()
	if ps.exited {
		code := ps.exitCode
		ps.mu.Unlock()
		if len(replay) > 0 {
			_, _ = w.Write(replay)
		}
		return nil, true, code
	}

	prev := ps.attached
	att.writeMu.Lock()
	ps.attached = att
	ps.mu.Unlock()

	if prev != nil {
		prev.detach()
	}
	if len(replay) > 0 {
		_, _ = w.Write(replay)
	}
	att.writeMu.Unlock()
	return att, false, 0
}

func (ps *persistentSession) detach(att *attachedClient) {
	if att == nil {
		return
	}
	att.detach()

	ps.mu.Lock()
	if ps.attached == att {
		ps.attached = nil
		if !ps.exited && ps.idle > 0 {
			if ps.idleTimer != nil {
				ps.idleTimer.Stop()
			}
			ps.idleTimer = time.AfterFunc(ps.idle, func() {
				ps.mu.Lock()
				stillDetached := ps.attached == nil && !ps.exited
				ps.mu.Unlock()
				if stillDetached {
					ps.terminate()
				}
			})
		}
	}
	ps.mu.Unlock()
}

func (ps *persistentSession) writeInput(p []byte) (int, error) {
	if ps.ptmx != nil {
		return ps.ptmx.Write(p)
	}
	if ps.stdin != nil {
		return ps.stdin.Write(p)
	}
	return 0, io.ErrClosedPipe
}

func (ps *persistentSession) resize(cols, rows uint16) error {
	if ps.ptmx == nil {
		return nil
	}
	return resizePTY(ps.ptmx, cols, rows)
}

func (ps *persistentSession) signal(sigName string) error {
	return sendProcessSignal(ps.cmd, sigName)
}

func (ps *persistentSession) isExited() bool {
	ps.mu.Lock()
	ex := ps.exited
	ps.mu.Unlock()
	return ex
}

func (ps *persistentSession) getExitCode() uint32 {
	ps.mu.Lock()
	c := ps.exitCode
	ps.mu.Unlock()
	return c
}

func (ps *persistentSession) terminate() {
	ps.termOnce.Do(func() {
		ps.mu.Lock()
		if ps.idleTimer != nil {
			ps.idleTimer.Stop()
			ps.idleTimer = nil
		}
		att := ps.attached
		ps.attached = nil
		ps.mu.Unlock()
		if att != nil {
			att.detach()
		}
		if ps.cmd != nil && ps.cmd.Process != nil {
			_ = ps.cmd.Process.Kill()
		}
		if ps.ptmx != nil {
			_ = ps.ptmx.Close()
		}
		if ps.stdin != nil {
			_ = ps.stdin.Close()
		}
	})
}

type ringBuffer struct {
	buf  []byte
	cap  int
	head int
	size int
}

func newRingBuffer(capacity int) *ringBuffer {
	if capacity <= 0 {
		capacity = defaultScrollbackBytes
	}
	return &ringBuffer{
		buf: make([]byte, capacity),
		cap: capacity,
	}
}

func (rb *ringBuffer) Write(p []byte) {
	if len(p) == 0 || rb.cap == 0 {
		return
	}
	if len(p) >= rb.cap {
		copy(rb.buf, p[len(p)-rb.cap:])
		rb.head = 0
		rb.size = rb.cap
		return
	}
	for _, b := range p {
		idx := (rb.head + rb.size) % rb.cap
		rb.buf[idx] = b
		if rb.size < rb.cap {
			rb.size++
		} else {
			rb.head = (rb.head + 1) % rb.cap
		}
	}
}

func (rb *ringBuffer) Bytes() []byte {
	if rb.size == 0 {
		return nil
	}
	out := make([]byte, rb.size)
	first := min(rb.cap-rb.head, rb.size)
	copy(out[:first], rb.buf[rb.head:rb.head+first])
	if first < rb.size {
		copy(out[first:], rb.buf[:rb.size-first])
	}
	return out
}

// --- Root-Scoped SFTP Handler ---

type scopedSFTP struct {
	realRoot string
	readOnly bool
}

var (
	_ sftp.FileReader           = (*scopedSFTP)(nil)
	_ sftp.OpenFileWriter       = (*scopedSFTP)(nil)
	_ sftp.PosixRenameFileCmder = (*scopedSFTP)(nil)
	_ sftp.LstatFileLister      = (*scopedSFTP)(nil)
	_ sftp.RealPathFileLister   = (*scopedSFTP)(nil)
	_ sftp.ReadlinkFileLister   = (*scopedSFTP)(nil)
)

func newScopedSFTPHandlers(realRoot string, readOnly bool) sftp.Handlers {
	h := &scopedSFTP{
		realRoot: realRoot,
		readOnly: readOnly,
	}
	return sftp.Handlers{
		FileGet:  h,
		FilePut:  h,
		FileCmd:  h,
		FileList: h,
	}
}

func (h *scopedSFTP) resolvePath(reqPath string, followFinalSymlink bool) (hostPath, virtPath string, err error) {
	if strings.ContainsRune(reqPath, '\x00') {
		return "", "", ErrPathEscapesRoot
	}
	norm := strings.ReplaceAll(reqPath, "\\", "/")
	depth := 0
	for _, seg := range strings.Split(norm, "/") {
		switch seg {
		case "", ".":
		case "..":
			depth--
			if depth < 0 {
				return "", "", fmt.Errorf("%w: %q", ErrPathEscapesRoot, reqPath)
			}
		default:
			depth++
		}
	}

	virt := path.Clean("/" + norm)
	rel := strings.TrimPrefix(virt, "/")
	host := h.realRoot
	if rel != "" {
		host = filepath.Join(h.realRoot, filepath.FromSlash(rel))
	}
	if !isSubpath(h.realRoot, host) {
		return "", "", fmt.Errorf("%w: %q", ErrPathEscapesRoot, reqPath)
	}

	checkTarget := host
	if !followFinalSymlink && host != h.realRoot {
		checkTarget = filepath.Dir(host)
	}
	if err := h.verifySymlinkContainment(checkTarget); err != nil {
		return "", "", err
	}
	return host, virt, nil
}

func (h *scopedSFTP) verifySymlinkContainment(target string) error {
	cur := target
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			realCur, rerr := filepath.EvalSymlinks(cur)
			if rerr != nil {
				return fmt.Errorf("%w: %v", ErrPathEscapesRoot, rerr)
			}
			if !isSubpath(h.realRoot, realCur) {
				return fmt.Errorf("%w: symlink target escapes root", ErrPathEscapesRoot)
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ErrPathEscapesRoot
		}
		cur = parent
	}
}

func (h *scopedSFTP) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	host, _, err := h.resolvePath(r.Filepath, true)
	if err != nil {
		return nil, os.ErrPermission
	}
	return os.Open(host)
}

func (h *scopedSFTP) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	if h.readOnly {
		return nil, os.ErrPermission
	}
	host, _, err := h.resolvePath(r.Filepath, true)
	if err != nil {
		return nil, os.ErrPermission
	}
	return os.OpenFile(host, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
}

func (h *scopedSFTP) OpenFile(r *sftp.Request) (sftp.WriterAtReaderAt, error) {
	pflags := r.Pflags()
	if h.readOnly && (pflags.Write || pflags.Creat || pflags.Trunc || pflags.Excl || pflags.Append) {
		return nil, os.ErrPermission
	}
	host, _, err := h.resolvePath(r.Filepath, true)
	if err != nil {
		return nil, os.ErrPermission
	}
	var flags int
	switch {
	case pflags.Read && pflags.Write:
		flags = os.O_RDWR
	case pflags.Write:
		flags = os.O_WRONLY
	default:
		flags = os.O_RDONLY
	}
	if pflags.Creat {
		flags |= os.O_CREATE
	}
	if pflags.Trunc {
		flags |= os.O_TRUNC
	}
	if pflags.Excl {
		flags |= os.O_EXCL
	}
	// Note: Do not set os.O_APPEND because pkg/sftp uses WriteAt with explicit offsets.
	return os.OpenFile(host, flags, 0o644)
}

func (h *scopedSFTP) Filecmd(r *sftp.Request) error {
	if h.readOnly {
		return os.ErrPermission
	}
	switch r.Method {
	case "Setstat":
		host, _, err := h.resolvePath(r.Filepath, true)
		if err != nil {
			return os.ErrPermission
		}
		attrs := r.Attributes()
		af := r.AttrFlags()
		if af.Permissions {
			if err := os.Chmod(host, attrs.FileMode()); err != nil {
				return err
			}
		}
		if af.Acmodtime {
			if err := os.Chtimes(host, attrs.AccessTime(), attrs.ModTime()); err != nil {
				return err
			}
		}
		if af.Size {
			if err := os.Truncate(host, int64(attrs.Size)); err != nil {
				return err
			}
		}
		return nil

	case "Rename":
		return h.PosixRename(r)

	case "Rmdir":
		host, _, err := h.resolvePath(r.Filepath, false)
		if err != nil || host == h.realRoot {
			return os.ErrPermission
		}
		return os.Remove(host)

	case "Remove":
		host, _, err := h.resolvePath(r.Filepath, false)
		if err != nil || host == h.realRoot {
			return os.ErrPermission
		}
		return os.Remove(host)

	case "Mkdir":
		host, _, err := h.resolvePath(r.Filepath, false)
		if err != nil {
			return os.ErrPermission
		}
		return os.Mkdir(host, 0o755)

	case "Link":
		oldHost, _, err := h.resolvePath(r.Filepath, true)
		if err != nil {
			return os.ErrPermission
		}
		newHost, _, err := h.resolvePath(r.Target, false)
		if err != nil {
			return os.ErrPermission
		}
		return os.Link(oldHost, newHost)

	case "Symlink":
		// Verify both link path and target resolve within AllowedRoot.
		linkHost, _, err := h.resolvePath(r.Target, false)
		if err != nil {
			return os.ErrPermission
		}
		targetHost, _, err := h.resolvePath(r.Filepath, true)
		if err != nil {
			return os.ErrPermission
		}
		return os.Symlink(targetHost, linkHost)

	default:
		return sftp.ErrSSHFxOpUnsupported
	}
}

func (h *scopedSFTP) PosixRename(r *sftp.Request) error {
	if h.readOnly {
		return os.ErrPermission
	}
	oldHost, _, err := h.resolvePath(r.Filepath, false)
	if err != nil || oldHost == h.realRoot {
		return os.ErrPermission
	}
	newHost, _, err := h.resolvePath(r.Target, false)
	if err != nil || newHost == h.realRoot {
		return os.ErrPermission
	}
	return os.Rename(oldHost, newHost)
}

func (h *scopedSFTP) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	switch r.Method {
	case "List":
		host, _, err := h.resolvePath(r.Filepath, true)
		if err != nil {
			return nil, os.ErrPermission
		}
		entries, err := os.ReadDir(host)
		if err != nil {
			return nil, err
		}
		infos := make([]os.FileInfo, 0, len(entries))
		for _, e := range entries {
			if info, ierr := e.Info(); ierr == nil {
				infos = append(infos, info)
			}
		}
		return fileInfoLister(infos), nil

	case "Stat":
		host, _, err := h.resolvePath(r.Filepath, true)
		if err != nil {
			return nil, os.ErrPermission
		}
		st, err := os.Stat(host)
		if err != nil {
			return nil, err
		}
		return fileInfoLister{st}, nil

	default:
		return nil, sftp.ErrSSHFxOpUnsupported
	}
}

func (h *scopedSFTP) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	host, _, err := h.resolvePath(r.Filepath, false)
	if err != nil {
		return nil, os.ErrPermission
	}
	st, err := os.Lstat(host)
	if err != nil {
		return nil, err
	}
	return fileInfoLister{st}, nil
}

func (h *scopedSFTP) RealPath(p string) (string, error) {
	_, virt, err := h.resolvePath(p, true)
	if err != nil {
		return "", os.ErrPermission
	}
	return virt, nil
}

func (h *scopedSFTP) Readlink(p string) (string, error) {
	host, _, err := h.resolvePath(p, false)
	if err != nil {
		return "", os.ErrPermission
	}
	target, err := os.Readlink(host)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(host), target)
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil || !isSubpath(h.realRoot, realTarget) {
		return "", os.ErrPermission
	}
	rel, err := filepath.Rel(h.realRoot, realTarget)
	if err != nil {
		return "", os.ErrPermission
	}
	if rel == "." {
		return "/", nil
	}
	return "/" + filepath.ToSlash(rel), nil
}

type fileInfoLister []os.FileInfo

func (l fileInfoLister) ListAt(dst []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(dst, l[offset:])
	if n < len(dst) {
		return n, io.EOF
	}
	return n, nil
}

// --- Wire Helpers ---

func isSubpath(root, candidate string) bool {
	root = filepath.Clean(root)
	candidate = filepath.Clean(candidate)
	if candidate == root {
		return true
	}
	sep := string(filepath.Separator)
	if strings.HasSuffix(root, sep) {
		return strings.HasPrefix(candidate, root)
	}
	return strings.HasPrefix(candidate, root+sep)
}

func encodeSSHUserMetadata(user, sessionID, workspace string) string {
	u := strings.TrimSpace(user)
	if u == "" {
		u = "pebble"
	}
	sid := strings.TrimSpace(sessionID)
	ws := strings.TrimSpace(workspace)
	if sid == "" && ws == "" {
		return u
	}
	q := url.Values{}
	if sid != "" {
		q.Set("session", sid)
	}
	if ws != "" {
		q.Set("workspace", ws)
	}
	return u + "?" + q.Encode()
}

func parseSSHUserMetadata(raw string) SSHAuthReq {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return SSHAuthReq{User: "pebble"}
	}
	if idx := strings.IndexByte(raw, '?'); idx >= 0 {
		u := strings.TrimSpace(raw[:idx])
		if u == "" {
			u = "pebble"
		}
		q, err := url.ParseQuery(raw[idx+1:])
		if err == nil {
			return SSHAuthReq{
				User:      u,
				SessionID: strings.TrimSpace(q.Get("session")),
				Workspace: strings.TrimSpace(q.Get("workspace")),
			}
		}
	}
	req := SSHAuthReq{User: raw}
	if strings.HasPrefix(raw, "session:") {
		req.SessionID = strings.TrimSpace(strings.TrimPrefix(raw, "session:"))
		req.User = "pebble"
	}
	return req
}

func isSafeClientEnvKey(k string) bool {
	if k == "" || len(k) > 64 {
		return false
	}
	switch strings.ToUpper(k) {
	case "PATH", "HOME", "PWD", "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH", "PEBBLE_WORKSPACE", "SHELL":
		return false
	}
	for i, r := range k {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || (i > 0 && r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func copyStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func sendExitStatus(ch ssh.Channel, code uint32) {
	var payload [4]byte
	binary.BigEndian.PutUint32(payload[:], code)
	_, _ = ch.SendRequest("exit-status", false, payload[:])
}

func parseSingleString(payload []byte) (string, bool) {
	if len(payload) < 4 {
		return "", false
	}
	n := binary.BigEndian.Uint32(payload[:4])
	if int(n) > len(payload)-4 {
		return "", false
	}
	return string(payload[4 : 4+n]), true
}

func parseEnvReq(payload []byte) (string, string, bool) {
	if len(payload) < 4 {
		return "", "", false
	}
	klen := binary.BigEndian.Uint32(payload[:4])
	if int(klen) > len(payload)-4 {
		return "", "", false
	}
	k := string(payload[4 : 4+klen])
	rest := payload[4+klen:]
	if len(rest) < 4 {
		return "", "", false
	}
	vlen := binary.BigEndian.Uint32(rest[:4])
	if int(vlen) > len(rest)-4 {
		return "", "", false
	}
	v := string(rest[4 : 4+vlen])
	return k, v, true
}

func parsePTYReq(payload []byte) (term string, cols, rows uint16, ok bool) {
	if len(payload) < 4 {
		return "", 0, 0, false
	}
	tlen := binary.BigEndian.Uint32(payload[:4])
	if int(tlen) > len(payload)-4 {
		return "", 0, 0, false
	}
	term = string(payload[4 : 4+tlen])
	rest := payload[4+tlen:]
	if len(rest) < 8 {
		return "", 0, 0, false
	}
	c := binary.BigEndian.Uint32(rest[0:4])
	r := binary.BigEndian.Uint32(rest[4:8])
	if c == 0 {
		c = 80
	}
	if r == 0 {
		r = 24
	}
	if c > 0xffff {
		c = 0xffff
	}
	if r > 0xffff {
		r = 0xffff
	}
	return term, uint16(c), uint16(r), true
}

func parseWindowChange(payload []byte) (cols, rows uint16, ok bool) {
	if len(payload) < 8 {
		return 0, 0, false
	}
	c := binary.BigEndian.Uint32(payload[0:4])
	r := binary.BigEndian.Uint32(payload[4:8])
	if c == 0 || r == 0 {
		return 0, 0, false
	}
	if c > 0xffff {
		c = 0xffff
	}
	if r > 0xffff {
		r = 0xffff
	}
	return uint16(c), uint16(r), true
}

type rwcNetConn struct {
	io.ReadWriteCloser
	peer PeerID
}

func asNetConn(rwc io.ReadWriteCloser, peer PeerID) net.Conn {
	if c, ok := rwc.(net.Conn); ok {
		return c
	}
	return &rwcNetConn{ReadWriteCloser: rwc, peer: peer}
}

func (c *rwcNetConn) LocalAddr() net.Addr                { return MeshPeerAddr{} }
func (c *rwcNetConn) RemoteAddr() net.Addr               { return MeshPeerAddr{Peer: c.peer} }
func (c *rwcNetConn) SetDeadline(_ time.Time) error      { return nil }
func (c *rwcNetConn) SetReadDeadline(_ time.Time) error  { return nil }
func (c *rwcNetConn) SetWriteDeadline(_ time.Time) error { return nil }
