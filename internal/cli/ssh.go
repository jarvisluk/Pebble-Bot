package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"bot-hub/internal/mesh"
	"golang.org/x/term"
)

func runSSHMain(ctx context.Context, args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	code, err := runSSHCmd(ctx, args, cwd, stdin, stdout, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		if code == 0 {
			return 1
		}
	}
	return code
}

func runSSHCmd(ctx context.Context, args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	fs := flag.NewFlagSet("ssh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", "", "optional directory storing mesh-identity.json")
	peerOverride := fs.String("peer", "", "optional expected remote peer ID")
	relayAddr := fs.String("relay", "", "optional stateless UDP/WSS relay address or URL")
	relayToken := fs.String("relay-token", "", "optional relay auth token (defaults to PEBBLE_RELAY_TOKEN)")
	sessionID := fs.String("session", "", "persistent reconnectable remote shell session ID")
	sessionShort := fs.String("s", "", "shorthand for --session")
	user := fs.String("user", "pebble", "SSH session user metadata")
	userShort := fs.String("u", "", "shorthand for --user")
	timeout := fs.Duration("timeout", 15*time.Second, "dial and handshake timeout")
	forcePTY := fs.Bool("tty", false, "force pseudo-terminal allocation")
	forcePTYShort := fs.Bool("t", false, "shorthand for --tty")
	noPTY := fs.Bool("no-tty", false, "disable pseudo-terminal allocation")
	noPTYShort := fs.Bool("T", false, "shorthand for --no-tty")

	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return 1, errors.New("usage: pebble ssh [flags] <peer-addr-or-id> [-- <cmd>]")
	}

	target := strings.TrimSpace(rest[0])
	cmdArgs := rest[1:]
	if len(cmdArgs) > 0 && cmdArgs[0] == "--" {
		cmdArgs = cmdArgs[1:]
	}

	parsedTarget, err := mesh.ParsePeerTargetFull(target)
	if err != nil {
		return 1, err
	}
	expectedPeer := parsedTarget.Peer
	addr := parsedTarget.Addr
	if po := strings.TrimSpace(*peerOverride); po != "" {
		parsed, perr := mesh.ParsePeerID(po)
		if perr != nil {
			return 1, fmt.Errorf("invalid --peer: %w", perr)
		}
		expectedPeer = &parsed
	}

	sid := strings.TrimSpace(*sessionID)
	if sid == "" {
		sid = strings.TrimSpace(*sessionShort)
	}
	sshUser := strings.TrimSpace(*userShort)
	if sshUser == "" {
		sshUser = strings.TrimSpace(*user)
	}

	id, err := loadMeshClientIdentity(*stateDir, cwd)
	if err != nil {
		return 1, err
	}

	rctx, rcancel := context.WithTimeout(ctx, *timeout)
	relay, err := dialMeshRelayForCLI(rctx, id.PeerID, *relayAddr, parsedTarget.Relay, *relayToken, addr != "")
	rcancel()
	if err != nil {
		return 1, err
	}

	node, err := mesh.NewNode(mesh.NodeConfig{
		Identity:   id,
		ListenAddr: ":0",
		Relay:      relay,
	})
	if err != nil {
		if relay != nil {
			_ = relay.Close()
		}
		return 1, err
	}
	defer func() { _ = node.Close() }()

	dialCtx, dialCancel := context.WithTimeout(ctx, *timeout)
	var peerID mesh.PeerID
	if expectedPeer != nil {
		if addr != "" {
			node.AddPeer(*expectedPeer, addr)
		}
		_, err = node.DialPeer(dialCtx, *expectedPeer)
		peerID = *expectedPeer
	} else if addr != "" {
		peerID, err = node.DialAddr(dialCtx, addr, nil)
	} else {
		err = errors.New("missing peer address or peer id")
	}
	if err != nil {
		dialCancel()
		return 1, fmt.Errorf("connect mesh peer: %w", err)
	}

	client, err := mesh.DialSSH(dialCtx, node, peerID, mesh.SSHDialOptions{
		User:      sshUser,
		SessionID: sid,
		Timeout:   *timeout,
	})
	dialCancel()
	if err != nil {
		return 1, err
	}
	defer func() { _ = client.Close() }()

	if len(cmdArgs) > 0 {
		command := strings.Join(cmdArgs, " ")
		exitCode, execErr := client.ExecStream(ctx, command, stdin, stdout, stderr)
		if execErr != nil {
			return 1, execErr
		}
		return exitCode, nil
	}

	var (
		inFD    int
		isTTY   bool
		width   = 80
		height  = 24
		restore func()
	)
	if f, ok := stdin.(*os.File); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			inFD = fd
			isTTY = true
			if w, h, serr := term.GetSize(fd); serr == nil && w > 0 && h > 0 {
				width, height = w, h
			}
		}
	}

	wantPTY := (*forcePTY || *forcePTYShort) || (!(*noPTY || *noPTYShort) && isTTY)
	var resizeCh chan mesh.WindowSize
	stopResize := make(chan struct{})
	defer close(stopResize)

	if isTTY && wantPTY {
		oldState, rerr := term.MakeRaw(inFD)
		if rerr == nil {
			restore = func() { _ = term.Restore(inFD, oldState) }
			defer restore()
		}
		resizeCh = make(chan mesh.WindowSize, 4)
		go func(fd, lastW, lastH int) {
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stopResize:
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					if w, h, err := term.GetSize(fd); err == nil && (w != lastW || h != lastH) && w > 0 && h > 0 {
						lastW, lastH = w, h
						select {
						case resizeCh <- mesh.WindowSize{Width: w, Height: h}:
						default:
						}
					}
				}
			}
		}(inFD, width, height)
	}

	termName := strings.TrimSpace(os.Getenv("TERM"))
	if termName == "" {
		termName = "xterm-256color"
	}

	shellErr := client.InteractiveShell(ctx, mesh.ShellOptions{
		SessionID: sid,
		Term:      termName,
		Width:     width,
		Height:    height,
		PTY:       wantPTY,
		Stdin:     stdin,
		Stdout:    stdout,
		Stderr:    stderr,
		ResizeCh:  resizeCh,
	})
	if shellErr != nil {
		if ctx.Err() != nil && errors.Is(shellErr, ctx.Err()) {
			return 0, nil
		}
		return 1, shellErr
	}
	return 0, nil
}
