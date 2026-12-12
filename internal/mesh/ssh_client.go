package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SSHDialOptions configures DialSSH over a mesh StreamSSH stream.
type SSHDialOptions struct {
	User      string
	SessionID string
	Workspace string
	Timeout   time.Duration
}

// SSHExecResult captures the outputs and exit status of a remote SSH command.
type SSHExecResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// WindowSize specifies terminal dimensions in columns and rows.
type WindowSize struct {
	Width  int
	Height int
}

// ShellOptions configures an interactive or persistent remote shell session.
type ShellOptions struct {
	SessionID string
	Term      string
	Width     int
	Height    int
	PTY       bool
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	ResizeCh  <-chan WindowSize
}

// SSHClient is an authenticated SSH/SFTP client running over a QUIC mesh StreamSSH stream.
type SSHClient struct {
	node   *Node
	peer   PeerID
	client *ssh.Client
	stream io.ReadWriteCloser
	once   sync.Once
}

// DialSSH opens a StreamSSH stream to peer over node and completes the embedded SSH handshake,
// pinning the SSH host key strictly to peer's Ed25519 public key.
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
	conn := asNetConn(stream, peer)

	user := encodeSSHUserMetadata(opts.User, opts.SessionID, opts.Workspace)

	expectedPub := peer.PublicKey()
	cfg := &ssh.ClientConfig{
		User:          user,
		ClientVersion: "SSH-2.0-PebbleMeshClient",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			cpk, ok := key.(ssh.CryptoPublicKey)
			if !ok {
				return fmt.Errorf("%w: unsupported SSH host key type %q", ErrPeerMismatch, key.Type())
			}
			pub, ok := cpk.CryptoPublicKey().(ed25519.PublicKey)
			if !ok || !bytes.Equal(pub, expectedPub) {
				return fmt.Errorf("%w: SSH host key does not match mesh peer %s", ErrPeerMismatch, peer.ShortString())
			}
			return nil
		},
	}

	// Ensure context cancellation aborts an in-flight SSH handshake cleanly.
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

	return &SSHClient{
		node:   node,
		peer:   peer,
		client: ssh.NewClient(sshConn, chans, reqs),
		stream: stream,
	}, nil
}

// PeerID returns the remote peer's verified Ed25519 PeerID.
func (c *SSHClient) PeerID() PeerID { return c.peer }

// RawClient returns the underlying golang.org/x/crypto/ssh Client.
func (c *SSHClient) RawClient() *ssh.Client { return c.client }

// Close closes the SSH connection and underlying QUIC stream.
func (c *SSHClient) Close() error {
	var err error
	c.once.Do(func() {
		if c.client != nil {
			err = c.client.Close()
		}
		if c.stream != nil {
			_ = c.stream.Close()
		}
	})
	return err
}

// RunCommand executes cmd remotely and captures stdout, stderr, and exit code.
func (c *SSHClient) RunCommand(ctx context.Context, cmd string) (SSHExecResult, error) {
	var stdout, stderr bytes.Buffer
	code, err := c.ExecStream(ctx, cmd, nil, &stdout, &stderr)
	return SSHExecResult{
		Stdout:   stdout.Bytes(),
		Stderr:   stderr.Bytes(),
		ExitCode: code,
	}, err
}

// ExecStream executes cmd remotely while streaming stdin, stdout, and stderr.
// Non-zero remote command exit codes are returned in exitCode with a nil error,
// while transport or protocol failures return a non-nil error.
func (c *SSHClient) ExecStream(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	sess, err := c.client.NewSession()
	if err != nil {
		return -1, fmt.Errorf("new ssh session: %w", err)
	}
	defer func() { _ = sess.Close() }()

	sess.Stdin = stdin
	sess.Stdout = stdout
	sess.Stderr = stderr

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

// OpenSFTP opens an SFTP client over the SSH connection scoped to the remote peer's policy root.
func (c *SSHClient) OpenSFTP(opts ...sftp.ClientOption) (*sftp.Client, error) {
	return sftp.NewClient(c.client, opts...)
}

// ShellSession is a live remote interactive or persistent shell handle.
type ShellSession struct {
	session   *ssh.Session
	stdin     io.WriteCloser
	stdout    io.Reader
	stderr    io.Reader
	done      chan struct{}
	stopOnce  sync.Once
	closeOnce sync.Once
}

func (s *ShellSession) stopWatcher() {
	s.stopOnce.Do(func() {
		if s.done != nil {
			close(s.done)
		}
	})
}

// Stdin returns the write end feeding input to the remote shell.
func (s *ShellSession) Stdin() io.WriteCloser { return s.stdin }

// Stdout returns the stream reading stdout (or combined PTY output) from the remote shell.
func (s *ShellSession) Stdout() io.Reader { return s.stdout }

// Stderr returns the stream reading stderr from the remote shell.
func (s *ShellSession) Stderr() io.Reader { return s.stderr }

// Resize sends a window-change notification to the remote PTY.
func (s *ShellSession) Resize(width, height int) error {
	if width <= 0 || height <= 0 {
		return nil
	}
	return s.session.WindowChange(height, width)
}

// Wait blocks until the remote shell exits (or detaches).
func (s *ShellSession) Wait() error {
	defer s.stopWatcher()
	return s.session.Wait()
}

// Close closes the SSH session channel (detaching without killing persistent shells).
func (s *ShellSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.stopWatcher()
		if s.stdin != nil {
			_ = s.stdin.Close()
		}
		if s.session != nil {
			err = s.session.Close()
		}
	})
	return err
}

// OpenShell opens an interactive or persistent remote shell session and returns
// a ShellSession for programmatic I/O control.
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
		if term == "" {
			term = "xterm-256color"
		}
		w, h := opts.Width, opts.Height
		if w <= 0 {
			w = 80
		}
		if h <= 0 {
			h = 24
		}
		modes := ssh.TerminalModes{
			ssh.ECHO:          1,
			ssh.TTY_OP_ISPEED: 14400,
			ssh.TTY_OP_OSPEED: 14400,
		}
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

	sh := &ShellSession{
		session: sess,
		stdin:   stdinPipe,
		stdout:  stdoutPipe,
		stderr:  stderrPipe,
		done:    make(chan struct{}),
	}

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

// InteractiveShell attaches Stdin/Stdout/Stderr and optional resize events to a remote shell
// until the shell exits, detaches, or ctx is canceled.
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
		if term == "" {
			term = "xterm-256color"
		}
		w, h := opts.Width, opts.Height
		if w <= 0 {
			w = 80
		}
		if h <= 0 {
			h = 24
		}
		modes := ssh.TerminalModes{
			ssh.ECHO:          1,
			ssh.TTY_OP_ISPEED: 14400,
			ssh.TTY_OP_OSPEED: 14400,
		}
		if err := sess.RequestPty(term, h, w, modes); err != nil {
			return fmt.Errorf("request remote pty: %w", err)
		}
	}

	sess.Stdin = opts.Stdin
	sess.Stdout = opts.Stdout
	sess.Stderr = opts.Stderr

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
					if sz.Width > 0 && sz.Height > 0 {
						_ = sess.WindowChange(sz.Height, sz.Width)
					}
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
			// Clean detach of a persistent session or transport disconnect.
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
