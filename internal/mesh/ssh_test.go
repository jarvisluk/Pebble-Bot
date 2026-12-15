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
	tbFailIf(t, err != nil, "EvalSymlinks: %v", err)
	subDir := filepath.Join(realRoot, "repo")
	tbMustf(t, os.MkdirAll(subDir, 0o755), "mkdir subdir: %v")
	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "server node: %v", err)
	defer func() { _ = serverNode.Close() }()
	allowedClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "allowed client node: %v", err)
	defer func() { _ = allowedClient.Close() }()
	deniedClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "denied client node: %v", err)
	defer func() { _ = deniedClient.Close() }()
	var authMu sync.Mutex
	var seenPeerID PeerID
	var seenUser string
	sshSrv, err := NewSSHServer(serverNode.Identity(), func(peer PeerID, req SSHAuthReq) (SSHPolicy, error) {
		authMu.Lock()
		seenPeerID, seenUser = peer, req.User
		authMu.Unlock()
		if peer != allowedClient.PeerID() {
			return SSHPolicy{}, errors.New("peer not authorized for workspace")
		}
		return SSHPolicy{AllowedRoot: realRoot, WorkDir: subDir, AllowExec: true, AllowShell: true, AllowSFTP: true, Env: []string{"PEBBLE_TEST_ENV=pinned_ok"}}, nil
	})
	tbFailIf(t, err != nil, "NewSSHServer: %v", err)
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)
	allowedClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	deniedClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	sshCli := tbVal(DialSSH(ctx, allowedClient, serverNode.PeerID(), SSHDialOptions{User: "alice"}))(t, "DialSSH allowed: %v")
	defer func() { _ = sshCli.Close() }()
	authMu.Lock()
	if seenPeerID != allowedClient.PeerID() || seenUser != "alice" {
		t.Fatalf("AuthorizeSSH saw (%s, %q), want (%s, alice)", seenPeerID, seenUser, allowedClient.PeerID())
	}
	authMu.Unlock()
	res := tbVal(sshCli.RunCommand(ctx, "pwd && echo $PEBBLE_TEST_ENV && echo errline >&2"))(t, "RunCommand: %v")
	if res.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", res.ExitCode, string(res.Stderr))
	}
	lines := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n")
	if len(lines) < 2 {
		t.Fatalf("stdout lines = %q, want pwd and env", string(res.Stdout))
	}
	gotPwd, _ := filepath.EvalSymlinks(strings.TrimSpace(lines[0]))
	tbFailIf(t, gotPwd != subDir, "remote pwd = %q, want pinned WorkDir %q", gotPwd, subDir)
	if strings.TrimSpace(lines[1]) != "pinned_ok" {
		t.Fatalf("PEBBLE_TEST_ENV = %q, want pinned_ok", lines[1])
	}
	if !strings.Contains(string(res.Stderr), "errline") {
		t.Fatalf("stderr = %q, want errline", string(res.Stderr))
	}
	resFail := tbVal(sshCli.RunCommand(ctx, "exit 42"))(t, "RunCommand(exit 42) unexpected err: %v")
	tbFailIf(t, resFail.ExitCode != 42, "exit code = %d, want 42", resFail.ExitCode)
	tbFailNowIf(t, tbDrop1(DialSSH(ctx, deniedClient, serverNode.PeerID(), SSHDialOptions{User: "mallory"})) == nil, "expected DialSSH from unauthorized peer to fail")
}
func TestEmbeddedSFTPScopedToPolicyRoot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	parentDir := t.TempDir()
	allowedDir := filepath.Join(parentDir, "workspace")
	tbMustf(t, os.MkdirAll(allowedDir, 0o755), "mkdir allowedDir: %v")
	outsideSecret := filepath.Join(parentDir, "secret.txt")
	tbMustf(t, os.WriteFile(outsideSecret, []byte("TOP_SECRET_OUTSIDE"), 0o600), "write outside secret: %v")
	if runtime.GOOS != "windows" {
		tbMustf(t, os.Symlink(outsideSecret, filepath.Join(allowedDir, "escape-link")), "create escape symlink: %v")
	}
	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "server node: %v", err)
	defer func() { _ = serverNode.Close() }()
	rwClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "rw client: %v", err)
	defer func() { _ = rwClient.Close() }()
	roClient, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "ro client: %v", err)
	defer func() { _ = roClient.Close() }()
	sshSrv, err := NewSSHServer(serverNode.Identity(), func(peer PeerID, _ SSHAuthReq) (SSHPolicy, error) {
		return SSHPolicy{AllowedRoot: allowedDir, AllowSFTP: true, ReadOnlySFTP: peer == roClient.PeerID()}, nil
	})
	tbFailIf(t, err != nil, "NewSSHServer: %v", err)
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)
	rwClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	roClient.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	sshCli, err := DialSSH(ctx, rwClient, serverNode.PeerID(), SSHDialOptions{})
	tbFailIf(t, err != nil, "DialSSH rw: %v", err)
	defer func() { _ = sshCli.Close() }()
	sftpCli, err := sshCli.OpenSFTP()
	tbFailIf(t, err != nil, "OpenSFTP: %v", err)
	defer func() { _ = sftpCli.Close() }()
	tbMustf(t, sftpCli.Mkdir("/src"), "sftp Mkdir: %v")
	wantPayload := bytes.Repeat([]byte("pebble-mesh-sftp-data\n"), 2048)
	wf, err := sftpCli.Create("/src/data.txt")
	tbFailIf(t, err != nil, "sftp Create: %v", err)
	tbMustf(t, tbDrop1(wf.Write(wantPayload)), "sftp Write: %v")
	tbMustf(t, wf.Close(), "sftp Close write: %v")
	hostBytes, err := os.ReadFile(filepath.Join(allowedDir, "src", "data.txt"))
	tbFailIf(t, err != nil || !bytes.Equal(hostBytes, wantPayload), "host file mismatch: err=%v len=%d", err, len(hostBytes))
	rf, err := sftpCli.Open("/src/data.txt")
	tbFailIf(t, err != nil, "sftp Open: %v", err)
	gotBytes, err := io.ReadAll(rf)
	_ = rf.Close()
	tbFailIf(t, err != nil || !bytes.Equal(gotBytes, wantPayload), "sftp read mismatch: err=%v len=%d", err, len(gotBytes))
	tbMustf(t, sftpCli.Rename("/src/data.txt", "/src/renamed.txt"), "sftp Rename: %v")
	entries, err := sftpCli.ReadDir("/src")
	tbFailIf(t, err != nil || len(entries) != 1 || entries[0].Name() != "renamed.txt", "sftp ReadDir = (%v, %v), want [renamed.txt]", entries, err)
	if runtime.GOOS != "windows" {
		tbFailNowIf(t, tbDrop1(sftpCli.Open("/escape-link")) == nil, "expected SFTP open of symlink escaping AllowedRoot to fail")
	}
	if f, err := sftpCli.Open("/../secret.txt"); err == nil {
		b, _ := io.ReadAll(f)
		_ = f.Close()
		t.Fatalf("traversal read unexpectedly succeeded with %q", string(b))
	}
	roSSH, err := DialSSH(ctx, roClient, serverNode.PeerID(), SSHDialOptions{})
	tbFailIf(t, err != nil, "DialSSH ro: %v", err)
	defer func() { _ = roSSH.Close() }()
	roSFTP, err := roSSH.OpenSFTP()
	tbFailIf(t, err != nil, "OpenSFTP ro: %v", err)
	defer func() { _ = roSFTP.Close() }()
	f, err := roSFTP.Open("/src/renamed.txt")
	tbFailIf(t, err != nil, "ro SFTP Open: %v", err)
	_ = f.Close()
	tbFailNowIf(t, tbDrop1(roSFTP.Create("/src/forbidden.txt")) == nil, "expected ReadOnlySFTP Create to fail")
	tbFailNowIf(t, roSFTP.Remove("/src/renamed.txt") == nil, "expected ReadOnlySFTP Remove to fail")
}
func TestPersistentShellSurvivesQUICDropAndReconnect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell and PTY test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	wsRoot := t.TempDir()
	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "server node: %v", err)
	defer func() { _ = serverNode.Close() }()
	sshSrv, err := NewSSHServer(serverNode.Identity(), func(_ PeerID, _ SSHAuthReq) (SSHPolicy, error) {
		return SSHPolicy{AllowedRoot: wsRoot, AllowShell: true, Shell: "/bin/sh", MaxSessionIdle: 5 * time.Minute}, nil
	})
	tbFailIf(t, err != nil, "NewSSHServer: %v", err)
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)
	clientID, err := GenerateIdentity()
	tbFailIf(t, err != nil, "client identity: %v", err)
	const sessionID = "build-session-42"
	clientNode1, err := NewNode(NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "clientNode1: %v", err)
	clientNode1.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	ssh1, err := DialSSH(ctx, clientNode1, serverNode.PeerID(), SSHDialOptions{})
	if err != nil {
		_ = clientNode1.Close()
		t.Fatalf("DialSSH 1: %v", err)
	}
	shell1, err := ssh1.OpenShell(ctx, ShellOptions{SessionID: sessionID, PTY: true, Width: 100, Height: 30})
	if err != nil {
		_ = ssh1.Close()
		_ = clientNode1.Close()
		t.Fatalf("OpenShell 1: %v", err)
	}
	tbMustf(t, tbDrop1(io.WriteString(shell1.Stdin(), "export PEBBLE_PERSIST=survived_drop\n(sleep 0.2; echo OFFLINE_BUILD_DONE) &\necho PHASE1_ACK\n")), "write shell1: %v")
	tbMustf(t, waitForOutputSubstring(shell1.Stdout(), "PHASE1_ACK", 5*time.Second), "wait PHASE1_ACK: %v")
	_ = shell1.Close()
	_ = ssh1.Close()
	_ = clientNode1.Close()
	time.Sleep(450 * time.Millisecond)
	active := sshSrv.ActiveSessions(clientID.PeerID)
	tbFailIf(t, len(active) != 1 || active[0] != sessionID, "ActiveSessions while disconnected = %v, want [%s]", active, sessionID)
	otherNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "otherNode: %v", err)
	defer func() { _ = otherNode.Close() }()
	otherNode.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	otherSSH, err := DialSSH(ctx, otherNode, serverNode.PeerID(), SSHDialOptions{})
	tbFailIf(t, err != nil, "other DialSSH: %v", err)
	otherShell, err := otherSSH.OpenShell(ctx, ShellOptions{SessionID: sessionID, PTY: false})
	tbFailIf(t, err != nil, "other OpenShell: %v", err)
	_, _ = io.WriteString(otherShell.Stdin(), "echo OTHER_VAL=${PEBBLE_PERSIST:-empty}\nexit\n")
	otherOut, _ := io.ReadAll(otherShell.Stdout())
	_ = otherShell.Close()
	_ = otherSSH.Close()
	tbFailIf(t, strings.Contains(string(otherOut), "survived_drop"), "cross-peer session leak! other peer observed: %q", string(otherOut))
	tbFailIf(t, !strings.Contains(string(otherOut), "OTHER_VAL=empty"), "other peer expected isolated shell, got: %q", string(otherOut))
	clientNode2, err := NewNode(NodeConfig{Identity: clientID, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "clientNode2: %v", err)
	defer func() { _ = clientNode2.Close() }()
	clientNode2.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	ssh2, err := DialSSH(ctx, clientNode2, serverNode.PeerID(), SSHDialOptions{})
	tbFailIf(t, err != nil, "DialSSH 2: %v", err)
	defer func() { _ = ssh2.Close() }()
	shell2, err := ssh2.OpenShell(ctx, ShellOptions{SessionID: sessionID, PTY: true, Width: 120, Height: 40})
	tbFailIf(t, err != nil, "OpenShell 2: %v", err)
	defer func() { _ = shell2.Close() }()
	tbMustf(t, tbDrop1(io.WriteString(shell2.Stdin(), "echo RECONNECTED_VAL=$PEBBLE_PERSIST\nexit\n")), "write shell2: %v")
	out2, err := readUntilSubstrings(shell2.Stdout(), []string{"OFFLINE_BUILD_DONE", "RECONNECTED_VAL=survived_drop"}, 6*time.Second)
	tbFailIf(t, err != nil, "reattached persistent shell output missing expected markers (%v):\n%s", err, out2)
	_ = shell2.Wait()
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
	tbFailIf(t, err != nil, "EvalSymlinks wsA: %v", err)
	wsB, err := filepath.EvalSymlinks(t.TempDir())
	tbFailIf(t, err != nil, "EvalSymlinks wsB: %v", err)
	serverNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "server node: %v", err)
	defer func() { _ = serverNode.Close() }()
	clientNode, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "client node: %v", err)
	defer func() { _ = clientNode.Close() }()
	clientNode.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	var authMu sync.Mutex
	var authReqs []SSHAuthReq
	var grantRoot = wsA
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
		return SSHPolicy{AllowedRoot: root, WorkDir: root, AllowShell: true, Shell: "/bin/sh", MaxSessionIdle: 5 * time.Minute}, nil
	})
	tbFailIf(t, err != nil, "NewSSHServer: %v", err)
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(serverNode)
	sshA, err := DialSSH(ctx, clientNode, serverNode.PeerID(), SSHDialOptions{User: "alice", SessionID: "shared-id", Workspace: "ws-a"})
	tbFailIf(t, err != nil, "DialSSH ws-a: %v", err)
	authMu.Lock()
	if len(authReqs) == 0 {
		authMu.Unlock()
		t.Fatal("AuthorizeSSH was not invoked")
	}
	firstReq := authReqs[len(authReqs)-1]
	authMu.Unlock()
	tbFailIf(t, firstReq.User != "alice" || firstReq.SessionID != "shared-id" || firstReq.Workspace != "ws-a", "AuthorizeSSH got %+v, want {User:alice SessionID:shared-id Workspace:ws-a}", firstReq)
	shA, err := sshA.OpenShell(context.Background(), ShellOptions{SessionID: "shared-id", PTY: false})
	if err != nil {
		_ = sshA.Close()
		t.Fatalf("OpenShell ws-a: %v", err)
	}
	tbMustf(t, tbDrop1(io.WriteString(shA.Stdin(), "export WS_MARK=from_A\npwd\necho A_READY\n")), "write shA: %v")
	outA, err := readUntilSubstrings(shA.Stdout(), []string{wsA, "A_READY"}, 5*time.Second)
	tbFailIf(t, err != nil, "read shA (%v): %q", err, outA)
	_ = shA.Close()
	select {
	case <-shA.done:
	case <-time.After(time.Second):
		t.Fatal("ShellSession.done was not closed by Close() (watcher goroutine leak)")
	}
	_ = sshA.Close()
	authMu.Lock()
	grantRoot = wsB
	authMu.Unlock()
	sshB, err := DialSSH(ctx, clientNode, serverNode.PeerID(), SSHDialOptions{User: "alice", SessionID: "shared-id", Workspace: "ws-b"})
	tbFailIf(t, err != nil, "DialSSH ws-b: %v", err)
	defer func() { _ = sshB.Close() }()
	shB, err := sshB.OpenShell(ctx, ShellOptions{SessionID: "shared-id", PTY: false})
	tbFailIf(t, err != nil, "OpenShell ws-b: %v", err)
	tbMustf(t, tbDrop1(io.WriteString(shB.Stdin(), "pwd\necho MARK=${WS_MARK:-none}\nexit\n")), "write shB: %v")
	outB, err := readUntilSubstrings(shB.Stdout(), []string{wsB, "MARK=none"}, 5*time.Second)
	tbFailIf(t, err != nil, "read shB (%v): %q", err, outB)
	tbFailIf(t, strings.Contains(outB, "from_A"), "cross-workspace persistent session leak! Workspace B shell saw Workspace A state: %q", outB)
	_ = shB.Wait()
	_ = shB.Close()
	sshPlain, err := DialSSH(ctx, clientNode, serverNode.PeerID(), SSHDialOptions{User: "alice"})
	tbFailIf(t, err != nil, "DialSSH plain: %v", err)
	defer func() { _ = sshPlain.Close() }()
	if shForbidden, err := sshPlain.OpenShell(ctx, ShellOptions{SessionID: "forbidden-sess", PTY: false}); err == nil {
		_ = shForbidden.Close()
		t.Fatal("expected env switch to forbidden-sess to be rejected by AuthorizeSSH")
	}
	tbMustf(t, sshSrv.CloseSession(clientNode.PeerID(), "shared-id"), "CloseSession: %v")
}
func waitForOutputSubstring(r io.Reader, want string, timeout time.Duration) error {
	_, err := readUntilSubstrings(r, []string{want}, timeout)
	return err
}
func readUntilSubstrings(r io.Reader, wants []string, timeout time.Duration) (string, error) {
	ch, errCh := make(chan string, 64), make(chan error, 1)
	go func() {
		br, buf := bufio.NewReader(r), make([]byte, 1024)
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
