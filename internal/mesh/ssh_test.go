package mesh

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEmbeddedSSHExecAndAuthorization(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	wsRoot := t.TempDir()
	realRoot, err := filepath.EvalSymlinks(wsRoot)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	subDir := filepath.Join(realRoot, "repo")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}

	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("server node: %v", err)
	}
	defer func() { _ = serverNode.Close() }()

	allowedClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("allowed client node: %v", err)
	}
	defer func() { _ = allowedClient.Close() }()

	deniedClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("denied client node: %v", err)
	}
	defer func() { _ = deniedClient.Close() }()

	var (
		authMu     sync.Mutex
		seenPeerID PeerID
		seenUser   string
	)
	sshSrv, err := NewSSHServer(serverNode.Identity(), func(peer PeerID, req SSHAuthReq) (SSHPolicy, error) {
		authMu.Lock()
		seenPeerID = peer
		seenUser = req.User
		authMu.Unlock()
		if peer != allowedClient.PeerID() {
			return SSHPolicy{}, errors.New("peer not authorized for workspace")
		}
		return SSHPolicy{
			AllowedRoot: realRoot,
			WorkDir:     subDir,
			AllowExec:   true,
			AllowShell:  true,
			AllowSFTP:   true,
			Env:         []string{"PEBBLE_TEST_ENV=pinned_ok"},
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSSHServer: %v", err)
	}
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)

	allowedClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	deniedClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())

	// 1. Authorized peer executes commands in pinned WorkDir.
	sshCli, err := DialSSH(ctx, allowedClient, serverNode.PeerID(), SSHDialOptions{User: "alice"})
	if err != nil {
		t.Fatalf("DialSSH allowed: %v", err)
	}
	defer func() { _ = sshCli.Close() }()

	authMu.Lock()
	if seenPeerID != allowedClient.PeerID() || seenUser != "alice" {
		t.Fatalf("AuthorizeSSH saw (%s, %q), want (%s, alice)", seenPeerID, seenUser, allowedClient.PeerID())
	}
	authMu.Unlock()

	res, err := sshCli.RunCommand(ctx, "pwd && echo $PEBBLE_TEST_ENV && echo errline >&2")
	if err != nil {
		t.Fatalf("RunCommand: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", res.ExitCode, string(res.Stderr))
	}
	lines := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n")
	if len(lines) < 2 {
		t.Fatalf("stdout lines = %q, want pwd and env", string(res.Stdout))
	}
	gotPwd, _ := filepath.EvalSymlinks(strings.TrimSpace(lines[0]))
	if gotPwd != subDir {
		t.Fatalf("remote pwd = %q, want pinned WorkDir %q", gotPwd, subDir)
	}
	if strings.TrimSpace(lines[1]) != "pinned_ok" {
		t.Fatalf("PEBBLE_TEST_ENV = %q, want pinned_ok", lines[1])
	}
	if !strings.Contains(string(res.Stderr), "errline") {
		t.Fatalf("stderr = %q, want errline", string(res.Stderr))
	}

	// Non-zero exit code propagation.
	resFail, err := sshCli.RunCommand(ctx, "exit 42")
	if err != nil {
		t.Fatalf("RunCommand(exit 42) unexpected err: %v", err)
	}
	if resFail.ExitCode != 42 {
		t.Fatalf("exit code = %d, want 42", resFail.ExitCode)
	}

	// 2. Unauthorized peer is rejected strictly via AuthorizeSSH callback.
	if _, err := DialSSH(ctx, deniedClient, serverNode.PeerID(), SSHDialOptions{User: "mallory"}); err == nil {
		t.Fatal("expected DialSSH from unauthorized peer to fail")
	}
}

func TestEmbeddedSFTPScopedToPolicyRoot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	parentDir := t.TempDir()
	allowedDir := filepath.Join(parentDir, "workspace")
	if err := os.MkdirAll(allowedDir, 0o755); err != nil {
		t.Fatalf("mkdir allowedDir: %v", err)
	}
	outsideSecret := filepath.Join(parentDir, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("TOP_SECRET_OUTSIDE"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}
	// Place a symlink inside allowedDir pointing outside the policy root.
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideSecret, filepath.Join(allowedDir, "escape-link")); err != nil {
			t.Fatalf("create escape symlink: %v", err)
		}
	}

	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("server node: %v", err)
	}
	defer func() { _ = serverNode.Close() }()

	rwClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("rw client: %v", err)
	}
	defer func() { _ = rwClient.Close() }()

	roClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("ro client: %v", err)
	}
	defer func() { _ = roClient.Close() }()

	sshSrv, err := NewSSHServer(serverNode.Identity(), func(peer PeerID, _ SSHAuthReq) (SSHPolicy, error) {
		return SSHPolicy{
			AllowedRoot:  allowedDir,
			AllowSFTP:    true,
			ReadOnlySFTP: peer == roClient.PeerID(),
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSSHServer: %v", err)
	}
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)

	rwClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	roClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())

	sshCli, err := DialSSH(ctx, rwClient, serverNode.PeerID(), SSHDialOptions{})
	if err != nil {
		t.Fatalf("DialSSH rw: %v", err)
	}
	defer func() { _ = sshCli.Close() }()

	sftpCli, err := sshCli.OpenSFTP()
	if err != nil {
		t.Fatalf("OpenSFTP: %v", err)
	}
	defer func() { _ = sftpCli.Close() }()

	// Write, read, list, rename, and remove inside policy root.
	if err := sftpCli.Mkdir("/src"); err != nil {
		t.Fatalf("sftp Mkdir: %v", err)
	}
	wantPayload := bytes.Repeat([]byte("pebble-mesh-sftp-data\n"), 2048)
	wf, err := sftpCli.Create("/src/data.txt")
	if err != nil {
		t.Fatalf("sftp Create: %v", err)
	}
	if _, err := wf.Write(wantPayload); err != nil {
		t.Fatalf("sftp Write: %v", err)
	}
	if err := wf.Close(); err != nil {
		t.Fatalf("sftp Close write: %v", err)
	}

	// Verify file exists on host inside allowedDir.
	hostBytes, err := os.ReadFile(filepath.Join(allowedDir, "src", "data.txt"))
	if err != nil || !bytes.Equal(hostBytes, wantPayload) {
		t.Fatalf("host file mismatch: err=%v len=%d", err, len(hostBytes))
	}

	// Read back via SFTP.
	rf, err := sftpCli.Open("/src/data.txt")
	if err != nil {
		t.Fatalf("sftp Open: %v", err)
	}
	gotBytes, err := io.ReadAll(rf)
	_ = rf.Close()
	if err != nil || !bytes.Equal(gotBytes, wantPayload) {
		t.Fatalf("sftp read mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// Rename inside root.
	if err := sftpCli.Rename("/src/data.txt", "/src/renamed.txt"); err != nil {
		t.Fatalf("sftp Rename: %v", err)
	}
	entries, err := sftpCli.ReadDir("/src")
	if err != nil || len(entries) != 1 || entries[0].Name() != "renamed.txt" {
		t.Fatalf("sftp ReadDir = (%v, %v), want [renamed.txt]", entries, err)
	}

	// Symlink pointing outside policy root MUST be rejected.
	if runtime.GOOS != "windows" {
		if _, err := sftpCli.Open("/escape-link"); err == nil {
			t.Fatal("expected SFTP open of symlink escaping AllowedRoot to fail")
		}
	}

	// Path traversal attempting to read outsideSecret MUST NOT access parentDir/secret.txt.
	if f, err := sftpCli.Open("/../secret.txt"); err == nil {
		b, _ := io.ReadAll(f)
		_ = f.Close()
		t.Fatalf("traversal read unexpectedly succeeded with %q", string(b))
	}

	// ReadOnlySFTP client can read /src/renamed.txt but cannot write or remove.
	roSSH, err := DialSSH(ctx, roClient, serverNode.PeerID(), SSHDialOptions{})
	if err != nil {
		t.Fatalf("DialSSH ro: %v", err)
	}
	defer func() { _ = roSSH.Close() }()

	roSFTP, err := roSSH.OpenSFTP()
	if err != nil {
		t.Fatalf("OpenSFTP ro: %v", err)
	}
	defer func() { _ = roSFTP.Close() }()

	f, err := roSFTP.Open("/src/renamed.txt")
	if err != nil {
		t.Fatalf("ro SFTP Open: %v", err)
	}
	_ = f.Close()

	if _, err := roSFTP.Create("/src/forbidden.txt"); err == nil {
		t.Fatal("expected ReadOnlySFTP Create to fail")
	}
	if err := roSFTP.Remove("/src/renamed.txt"); err == nil {
		t.Fatal("expected ReadOnlySFTP Remove to fail")
	}
}

func TestPersistentShellSurvivesQUICDropAndReconnect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell and PTY test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	wsRoot := t.TempDir()

	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("server node: %v", err)
	}
	defer func() { _ = serverNode.Close() }()

	sshSrv, err := NewSSHServer(serverNode.Identity(), func(_ PeerID, _ SSHAuthReq) (SSHPolicy, error) {
		return SSHPolicy{
			AllowedRoot:    wsRoot,
			AllowShell:     true,
			Shell:          "/bin/sh",
			MaxSessionIdle: 5 * time.Minute,
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSSHServer: %v", err)
	}
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)

	// Persistent client identity reused across QUIC connection drop/reconnect.
	clientID, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("client identity: %v", err)
	}

	const sessionID = "build-session-42"

	// --- Connection #1: create persistent shell, export state, emit background output after drop ---
	clientNode1, err := NewNode(NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("clientNode1: %v", err)
	}
	clientNode1.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())

	ssh1, err := DialSSH(ctx, clientNode1, serverNode.PeerID(), SSHDialOptions{})
	if err != nil {
		_ = clientNode1.Close()
		t.Fatalf("DialSSH 1: %v", err)
	}
	shell1, err := ssh1.OpenShell(ctx, ShellOptions{
		SessionID: sessionID,
		PTY:       true,
		Width:     100,
		Height:    30,
	})
	if err != nil {
		_ = ssh1.Close()
		_ = clientNode1.Close()
		t.Fatalf("OpenShell 1: %v", err)
	}

	// Set an environment variable in the live shell and schedule output AFTER we disconnect.
	if _, err := io.WriteString(shell1.Stdin(), "export PEBBLE_PERSIST=survived_drop\n(sleep 0.2; echo OFFLINE_BUILD_DONE) &\necho PHASE1_ACK\n"); err != nil {
		t.Fatalf("write shell1: %v", err)
	}
	if err := waitForOutputSubstring(shell1.Stdout(), "PHASE1_ACK", 5*time.Second); err != nil {
		t.Fatalf("wait PHASE1_ACK: %v", err)
	}

	// Abruptly destroy the entire first QUIC Node (simulating laptop sleep / Wi-Fi network change).
	_ = shell1.Close()
	_ = ssh1.Close()
	_ = clientNode1.Close()

	// Wait while completely disconnected so the background command finishes into scrollback.
	time.Sleep(450 * time.Millisecond)

	// Session must still be alive on the server.
	active := sshSrv.ActiveSessions(clientID.PeerID)
	if len(active) != 1 || active[0] != sessionID {
		t.Fatalf("ActiveSessions while disconnected = %v, want [%s]", active, sessionID)
	}

	// --- Security check: a DIFFERENT peer asking for the SAME sessionID must NOT attach to clientID's shell ---
	otherNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("otherNode: %v", err)
	}
	defer func() { _ = otherNode.Close() }()
	otherNode.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())

	otherSSH, err := DialSSH(ctx, otherNode, serverNode.PeerID(), SSHDialOptions{})
	if err != nil {
		t.Fatalf("other DialSSH: %v", err)
	}
	otherShell, err := otherSSH.OpenShell(ctx, ShellOptions{SessionID: sessionID, PTY: false})
	if err != nil {
		t.Fatalf("other OpenShell: %v", err)
	}
	_, _ = io.WriteString(otherShell.Stdin(), "echo OTHER_VAL=${PEBBLE_PERSIST:-empty}\nexit\n")
	otherOut, _ := io.ReadAll(otherShell.Stdout())
	_ = otherShell.Close()
	_ = otherSSH.Close()
	if strings.Contains(string(otherOut), "survived_drop") {
		t.Fatalf("cross-peer session leak! other peer observed: %q", string(otherOut))
	}
	if !strings.Contains(string(otherOut), "OTHER_VAL=empty") {
		t.Fatalf("other peer expected isolated shell, got: %q", string(otherOut))
	}

	// --- Connection #2: same Identity reconnects on a brand-new QUIC Node ---
	clientNode2, err := NewNode(NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("clientNode2: %v", err)
	}
	defer func() { _ = clientNode2.Close() }()
	clientNode2.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())

	ssh2, err := DialSSH(ctx, clientNode2, serverNode.PeerID(), SSHDialOptions{})
	if err != nil {
		t.Fatalf("DialSSH 2: %v", err)
	}
	defer func() { _ = ssh2.Close() }()

	shell2, err := ssh2.OpenShell(ctx, ShellOptions{
		SessionID: sessionID,
		PTY:       true,
		Width:     120,
		Height:    40,
	})
	if err != nil {
		t.Fatalf("OpenShell 2: %v", err)
	}
	defer func() { _ = shell2.Close() }()

	// Query the env var set before the QUIC drop, and exit cleanly.
	if _, err := io.WriteString(shell2.Stdin(), "echo RECONNECTED_VAL=$PEBBLE_PERSIST\nexit\n"); err != nil {
		t.Fatalf("write shell2: %v", err)
	}
	out2, err := readUntilSubstrings(shell2.Stdout(), []string{"OFFLINE_BUILD_DONE", "RECONNECTED_VAL=survived_drop"}, 6*time.Second)
	if err != nil {
		t.Fatalf("reattached persistent shell output missing expected markers (%v):\n%s", err, out2)
	}
	_ = shell2.Wait()

	// Wait briefly for server to reap exited session.
	deadline := time.Now().Add(3 * time.Second)
	for len(sshSrv.ActiveSessions(clientID.PeerID)) != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := sshSrv.ActiveSessions(clientID.PeerID); len(got) != 0 {
		t.Fatalf("expected 0 active sessions after exit, got %v", got)
	}
}

func TestSSHSessionIDForwardingReauthAndWorkspaceIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	wsA, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks wsA: %v", err)
	}
	wsB, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks wsB: %v", err)
	}

	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("server node: %v", err)
	}
	defer func() { _ = serverNode.Close() }()

	clientNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("client node: %v", err)
	}
	defer func() { _ = clientNode.Close() }()
	clientNode.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())

	var (
		authMu    sync.Mutex
		authReqs  []SSHAuthReq
		grantRoot = wsA
	)
	sshSrv, err := NewSSHServer(serverNode.Identity(), func(_ PeerID, req SSHAuthReq) (SSHPolicy, error) {
		authMu.Lock()
		authReqs = append(authReqs, req)
		root := grantRoot
		authMu.Unlock()
		if req.SessionID == "forbidden-sess" {
			return SSHPolicy{}, errors.New("session id forbidden by policy")
		}
		if req.Workspace == "ws-b" {
			root = wsB
		} else if req.Workspace == "ws-a" {
			root = wsA
		}
		return SSHPolicy{
			AllowedRoot:    root,
			WorkDir:        root,
			AllowShell:     true,
			Shell:          "/bin/sh",
			MaxSessionIdle: 5 * time.Minute,
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSSHServer: %v", err)
	}
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)

	// 1. DialSSH with BOTH explicit User and SessionID (+ Workspace) forwards all fields to AuthorizeSSH.
	sshA, err := DialSSH(ctx, clientNode, serverNode.PeerID(), SSHDialOptions{
		User:      "alice",
		SessionID: "shared-id",
		Workspace: "ws-a",
	})
	if err != nil {
		t.Fatalf("DialSSH ws-a: %v", err)
	}
	authMu.Lock()
	if len(authReqs) == 0 {
		authMu.Unlock()
		t.Fatal("AuthorizeSSH was not invoked")
	}
	firstReq := authReqs[len(authReqs)-1]
	authMu.Unlock()
	if firstReq.User != "alice" || firstReq.SessionID != "shared-id" || firstReq.Workspace != "ws-a" {
		t.Fatalf("AuthorizeSSH got %+v, want {User:alice SessionID:shared-id Workspace:ws-a}", firstReq)
	}

	// Create persistent session "shared-id" in Workspace A using context.Background() to verify watcher cleanup too.
	shA, err := sshA.OpenShell(context.Background(), ShellOptions{
		SessionID: "shared-id",
		PTY:       false,
	})
	if err != nil {
		_ = sshA.Close()
		t.Fatalf("OpenShell ws-a: %v", err)
	}
	if _, err := io.WriteString(shA.Stdin(), "export WS_MARK=from_A\npwd\necho A_READY\n"); err != nil {
		t.Fatalf("write shA: %v", err)
	}
	outA, err := readUntilSubstrings(shA.Stdout(), []string{wsA, "A_READY"}, 5*time.Second)
	if err != nil {
		t.Fatalf("read shA (%v): %q", err, outA)
	}
	_ = shA.Close()
	select {
	case <-shA.done:
	case <-time.After(time.Second):
		t.Fatal("ShellSession.done was not closed by Close() (watcher goroutine leak)")
	}
	_ = sshA.Close()

	// 2. Same peer reattaching "shared-id" under Workspace B MUST be isolated from Workspace A's shell.
	authMu.Lock()
	grantRoot = wsB
	authMu.Unlock()

	sshB, err := DialSSH(ctx, clientNode, serverNode.PeerID(), SSHDialOptions{
		User:      "alice",
		SessionID: "shared-id",
		Workspace: "ws-b",
	})
	if err != nil {
		t.Fatalf("DialSSH ws-b: %v", err)
	}
	defer func() { _ = sshB.Close() }()

	shB, err := sshB.OpenShell(ctx, ShellOptions{
		SessionID: "shared-id",
		PTY:       false,
	})
	if err != nil {
		t.Fatalf("OpenShell ws-b: %v", err)
	}
	if _, err := io.WriteString(shB.Stdin(), "pwd\necho MARK=${WS_MARK:-none}\nexit\n"); err != nil {
		t.Fatalf("write shB: %v", err)
	}
	outB, err := readUntilSubstrings(shB.Stdout(), []string{wsB, "MARK=none"}, 5*time.Second)
	if err != nil {
		t.Fatalf("read shB (%v): %q", err, outB)
	}
	if strings.Contains(outB, "from_A") {
		t.Fatalf("cross-workspace persistent session leak! Workspace B shell saw Workspace A state: %q", outB)
	}
	_ = shB.Wait()
	_ = shB.Close()

	// 3. Attempting to switch to a forbidden SessionID via SSH env re-runs AuthorizeSSH and is rejected.
	sshPlain, err := DialSSH(ctx, clientNode, serverNode.PeerID(), SSHDialOptions{User: "alice"})
	if err != nil {
		t.Fatalf("DialSSH plain: %v", err)
	}
	defer func() { _ = sshPlain.Close() }()

	if shForbidden, err := sshPlain.OpenShell(ctx, ShellOptions{SessionID: "forbidden-sess", PTY: false}); err == nil {
		_ = shForbidden.Close()
		t.Fatal("expected env switch to forbidden-sess to be rejected by AuthorizeSSH")
	}

	// Clean up Workspace A's still-detached persistent session.
	if err := sshSrv.CloseSession(clientNode.PeerID(), "shared-id"); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
}

func waitForOutputSubstring(r io.Reader, want string, timeout time.Duration) error {
	_, err := readUntilSubstrings(r, []string{want}, timeout)
	return err
}

func readUntilSubstrings(r io.Reader, wants []string, timeout time.Duration) (string, error) {
	ch := make(chan string, 64)
	errCh := make(chan error, 1)
	go func() {
		br := bufio.NewReader(r)
		buf := make([]byte, 1024)
		for {
			n, err := br.Read(buf)
			if n > 0 {
				ch <- string(buf[:n])
			}
			if err != nil {
				errCh <- err
				return
			}
		}
	}()

	var acc strings.Builder
	allFound := func() bool {
		s := acc.String()
		for _, w := range wants {
			if !strings.Contains(s, w) {
				return false
			}
		}
		return true
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case chunk := <-ch:
			acc.WriteString(chunk)
			if allFound() {
				return acc.String(), nil
			}
		case err := <-errCh:
			if allFound() {
				return acc.String(), nil
			}
			return acc.String(), err
		case <-timer.C:
			return acc.String(), errors.New("timed out waiting for shell output")
		}
	}
}
