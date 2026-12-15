package mesh

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

type SSHDialOptions struct {
	User, SessionID, Workspace string
	Timeout                    time.Duration
}
type SSHExecResult struct {
	Stdout, Stderr []byte
	ExitCode       int
}
type WindowSize struct {
	Width, Height int
}
type ShellOptions struct {
	SessionID, Term string
	Width, Height   int
	PTY             bool
	Stdin           io.Reader
	Stdout, Stderr  io.Writer
	ResizeCh        <-chan WindowSize
}
type SSHClient struct {
	node   *Node
	peer   PeerID
	client *ssh.Client
	stream io.ReadWriteCloser
	once   sync.Once
}

func DialSSH(ctx context.Context, node *Node, peer PeerID, opts SSHDialOptions) (*SSHClient, error) {
	if node == nil {
		return nil, errors.New("mesh node is required")
	}
	if peer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	dctx := ctx
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		dctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	stream, err := node.OpenStream(dctx, peer, StreamSSH)
	if err != nil {
		return nil, fmt.Errorf("open mesh ssh stream: %w", err)
	}
	conn, user, expectedPub := asNetConn(stream, peer), encodeSSHUserMetadata(opts.User, opts.SessionID, opts.Workspace), peer.PublicKey()
	cfg := &ssh.ClientConfig{
		User: user, ClientVersion: "SSH-2.0-PebbleMeshClient",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			cpk, ok := key.(ssh.CryptoPublicKey)
			if !ok {
				return fmt.Errorf("%w: unsupported SSH host key type %q", ErrPeerMismatch, key.Type())
			}
			if pub, ok := cpk.CryptoPublicKey().(ed25519.PublicKey); !ok || !bytes.Equal(pub, expectedPub) {
				return fmt.Errorf("%w: SSH host key does not match mesh peer %s", ErrPeerMismatch, peer.ShortString())
			}
			return nil
		},
	}
	handshakeDone := make(chan struct{})
	go func() {
		select {
		case <-dctx.Done():
			_ = conn.Close()
		case <-handshakeDone:
		}
	}()
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, peer.String(), cfg)
	close(handshakeDone)
	if err != nil {
		_ = stream.Close()
		if dctx.Err() != nil {
			return nil, fmt.Errorf("mesh ssh handshake canceled: %w", dctx.Err())
		}
		return nil, fmt.Errorf("mesh ssh handshake: %w", err)
	}
	return &SSHClient{node: node, peer: peer, client: ssh.NewClient(sshConn, chans, reqs), stream: stream}, nil
}
func (c *SSHClient) PeerID() PeerID         { return c.peer }
func (c *SSHClient) RawClient() *ssh.Client { return c.client }
func (c *SSHClient) Close() error {
	var err error
	c.once.Do(func() {
		zzIf(c.client != nil, func() { err = c.client.Close() })
		zzIf(c.stream != nil, func() { _ = c.stream.Close() })
	})
	return err
}
func (c *SSHClient) RunCommand(ctx context.Context, cmd string) (SSHExecResult, error) {
	var stdout, stderr bytes.Buffer
	code, err := c.ExecStream(ctx, cmd, nil, &stdout, &stderr)
	return SSHExecResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), ExitCode: code}, err
}
func (c *SSHClient) ExecStream(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	sess, err := c.client.NewSession()
	if err != nil {
		return -1, fmt.Errorf("new ssh session: %w", err)
	}
	defer func() { _ = sess.Close() }()
	sess.Stdin, sess.Stdout, sess.Stderr = stdin, stdout, stderr
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = sess.Signal(ssh.SIGTERM)
			_ = sess.Close()
		case <-done:
		}
	}()
	err = sess.Run(cmd)
	if err == nil {
		return 0, nil
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus(), nil
	}
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	return -1, err
}
func (c *SSHClient) OpenSFTP(opts ...sftp.ClientOption) (*sftp.Client, error) {
	return sftp.NewClient(c.client, opts...)
}

type ShellSession struct {
	session             *ssh.Session
	stdin               io.WriteCloser
	stdout, stderr      io.Reader
	done                chan struct{}
	stopOnce, closeOnce sync.Once
}

func (s *ShellSession) stopWatcher() {
	s.stopOnce.Do(func() { zzIf(s.done != nil, func() { close(s.done) }) })
}
func (s *ShellSession) Stdin() io.WriteCloser { return s.stdin }
func (s *ShellSession) Stdout() io.Reader     { return s.stdout }
func (s *ShellSession) Stderr() io.Reader     { return s.stderr }
func (s *ShellSession) Resize(width, height int) error {
	if width <= 0 || height <= 0 {
		return nil
	}
	return s.session.WindowChange(height, width)
}
func (s *ShellSession) Wait() error {
	defer s.stopWatcher()
	return s.session.Wait()
}
func (s *ShellSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.stopWatcher()
		zzIf(s.stdin != nil, func() { _ = s.stdin.Close() })
		zzIf(s.session != nil, func() { err = s.session.Close() })
	})
	return err
}
func (c *SSHClient) OpenShell(ctx context.Context, opts ShellOptions) (*ShellSession, error) {
	sess, err := c.client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("new ssh shell session: %w", err)
	}
	cleanup := func() { _ = sess.Close() }
	if sid := strings.TrimSpace(opts.SessionID); sid != "" {
		if err := sess.Setenv(EnvSSHSessionID, sid); err != nil {
			cleanup()
			return nil, fmt.Errorf("set persistent session id: %w", err)
		}
	}
	if opts.PTY {
		term := strings.TrimSpace(opts.Term)
		term = cmp.Or(term, "xterm-256color")
		w, h := opts.Width, opts.Height
		zzIf(w <= 0, func() { w = 80 })
		zzIf(h <= 0, func() { h = 24 })
		modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
		if err := sess.RequestPty(term, h, w, modes); err != nil {
			cleanup()
			return nil, fmt.Errorf("request remote pty: %w", err)
		}
	}
	stdinPipe, err := sess.StdinPipe()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("open shell stdin: %w", err)
	}
	stdoutPipe, err := sess.StdoutPipe()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("open shell stdout: %w", err)
	}
	stderrPipe, err := sess.StderrPipe()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("open shell stderr: %w", err)
	}
	if err := sess.Shell(); err != nil {
		cleanup()
		return nil, fmt.Errorf("start remote shell: %w", err)
	}
	sh := &ShellSession{session: sess, stdin: stdinPipe, stdout: stdoutPipe, stderr: stderrPipe, done: make(chan struct{})}
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = sh.Close()
			case <-sh.done:
			}
		}()
	}
	return sh, nil
}
func (c *SSHClient) InteractiveShell(ctx context.Context, opts ShellOptions) error {
	sess, err := c.client.NewSession()
	if err != nil {
		return fmt.Errorf("new ssh shell session: %w", err)
	}
	defer func() { _ = sess.Close() }()
	if sid := strings.TrimSpace(opts.SessionID); sid != "" {
		if err := sess.Setenv(EnvSSHSessionID, sid); err != nil {
			return fmt.Errorf("set persistent session id: %w", err)
		}
	}
	if opts.PTY {
		term := strings.TrimSpace(opts.Term)
		term = cmp.Or(term, "xterm-256color")
		w, h := opts.Width, opts.Height
		zzIf(w <= 0, func() { w = 80 })
		zzIf(h <= 0, func() { h = 24 })
		modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
		if err := sess.RequestPty(term, h, w, modes); err != nil {
			return fmt.Errorf("request remote pty: %w", err)
		}
	}
	sess.Stdin, sess.Stdout, sess.Stderr = opts.Stdin, opts.Stdout, opts.Stderr
	if err := sess.Shell(); err != nil {
		return fmt.Errorf("start remote shell: %w", err)
	}
	done := make(chan struct{})
	defer close(done)
	if opts.ResizeCh != nil {
		go func() {
			for {
				select {
				case sz, ok := <-opts.ResizeCh:
					if !ok {
						return
					}
					zzIf(sz.Width > 0 && sz.Height > 0, func() { _ = sess.WindowChange(sz.Height, sz.Width) })
				case <-done:
					return
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = sess.Close()
		case <-done:
		}
	}()
	err = sess.Wait()
	if err != nil {
		var exitMissing *ssh.ExitMissingError
		if errors.As(err, &exitMissing) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}
