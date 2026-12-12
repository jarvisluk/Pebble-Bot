package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/mesh"
)

func TestMeshAndSSHHelpDoNotMutateCWD(t *testing.T) {
	cases := [][]string{
		{"mesh", "--help"},
		{"mesh", "help"},
		{"ssh", "--help"},
	}
	for _, args := range cases {
		cwd := t.TempDir()
		var stdout, stderr bytes.Buffer
		code := runMain(args, cwd, strings.NewReader(""), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("runMain(%v) code = %d, want 0 (stdout=%q stderr=%q)", args, code, stdout.String(), stderr.String())
		}
		entries, err := os.ReadDir(cwd)
		if err != nil {
			t.Fatalf("ReadDir: %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("runMain(%v) mutated empty CWD: %v", args, entries)
		}
	}
}

func TestMeshIDListenPingAndSSHSubcommands(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	serverDir := t.TempDir()
	wsRoot := filepath.Join(serverDir, "workspace")
	if err := os.MkdirAll(wsRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	stateDir := filepath.Join(serverDir, "state")

	// 1. pebble mesh id creates deterministic Ed25519 identity.
	var idOut1, idErr1 bytes.Buffer
	if code := runMeshMain(ctx, []string{"id", "--state-dir", stateDir}, serverDir, &idOut1, &idErr1); code != 0 {
		t.Fatalf("mesh id 1 failed (%d): %s", code, idErr1.String())
	}
	peerID1 := strings.TrimSpace(idOut1.String())
	if _, err := mesh.ParsePeerID(peerID1); err != nil {
		t.Fatalf("mesh id output %q invalid: %v", peerID1, err)
	}

	var idOut2, idErr2 bytes.Buffer
	if code := runMeshMain(ctx, []string{"id", "--state-dir", stateDir, "--json"}, serverDir, &idOut2, &idErr2); code != 0 {
		t.Fatalf("mesh id 2 --json failed (%d): %s", code, idErr2.String())
	}
	var idDoc struct {
		PeerID       string `json:"peerId"`
		IdentityPath string `json:"identityPath"`
	}
	if err := json.Unmarshal(idOut2.Bytes(), &idDoc); err != nil {
		t.Fatalf("parse mesh id json: %v (%q)", err, idOut2.String())
	}
	if idDoc.PeerID != peerID1 {
		t.Fatalf("mesh id not deterministic: %q vs %q", idDoc.PeerID, peerID1)
	}

	// 2. pebble mesh listen --listen 127.0.0.1:0 --json
	listenCtx, listenCancel := context.WithCancel(ctx)
	defer listenCancel()

	pr, pw := io.Pipe()
	var listenErr bytes.Buffer
	listenDone := make(chan int, 1)
	go func() {
		listenDone <- runMeshMain(
			listenCtx,
			[]string{"listen", "--listen", "127.0.0.1:0", "--state-dir", stateDir, "--root", wsRoot, "--json"},
			serverDir,
			pw,
			&listenErr,
		)
		_ = pw.Close()
	}()

	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatalf("read mesh listen output: %v (stderr=%q)", err, listenErr.String())
	}
	var listenInfo struct {
		PeerID     string `json:"peerId"`
		ListenAddr string `json:"listenAddr"`
		Link       string `json:"link"`
		Root       string `json:"root"`
	}
	if err := json.Unmarshal([]byte(line), &listenInfo); err != nil {
		t.Fatalf("parse mesh listen json %q: %v", line, err)
	}
	if listenInfo.PeerID != peerID1 || listenInfo.Link == "" || listenInfo.ListenAddr == "" {
		t.Fatalf("unexpected listen info: %+v", listenInfo)
	}

	// 3. pebble mesh ping --json --count 2 <link>
	clientCwd := t.TempDir()
	var pingOut, pingErr bytes.Buffer
	if code := runMeshMain(ctx, []string{"ping", "--count", "2", "--json", listenInfo.Link}, clientCwd, &pingOut, &pingErr); code != 0 {
		t.Fatalf("mesh ping failed (%d): %s", code, pingErr.String())
	}
	var pingDoc struct {
		PeerID string    `json:"peerId"`
		Count  int       `json:"count"`
		RTTsMs []float64 `json:"rttsMs"`
	}
	if err := json.Unmarshal(pingOut.Bytes(), &pingDoc); err != nil {
		t.Fatalf("parse mesh ping json: %v (%q)", err, pingOut.String())
	}
	if pingDoc.PeerID != peerID1 || pingDoc.Count != 2 || len(pingDoc.RTTsMs) != 2 {
		t.Fatalf("unexpected ping response: %+v", pingDoc)
	}

	// 4. pebble ssh <link> -- <cmd>
	var sshOut, sshErr bytes.Buffer
	code := runSSHMain(ctx, []string{listenInfo.Link, "--", "echo", "hello_mesh_cli"}, clientCwd, strings.NewReader(""), &sshOut, &sshErr)
	if code != 0 {
		t.Fatalf("pebble ssh exec failed (%d): stderr=%q", code, sshErr.String())
	}
	if strings.TrimSpace(sshOut.String()) != "hello_mesh_cli" {
		t.Fatalf("pebble ssh stdout = %q, want hello_mesh_cli", sshOut.String())
	}

	// Non-zero remote exit code propagates through pebble ssh.
	sshOut.Reset()
	sshErr.Reset()
	code = runSSHMain(ctx, []string{listenInfo.Link, "--", "exit", "7"}, clientCwd, strings.NewReader(""), &sshOut, &sshErr)
	if code != 7 {
		t.Fatalf("pebble ssh exit code = %d, want 7 (stderr=%q)", code, sshErr.String())
	}

	// 5. pebble ssh --session <id> with persistent client identity preserves state across reconnect.
	if runtime.GOOS != "windows" {
		clientState := filepath.Join(t.TempDir(), "cli-state")
		var sOut1, sErr1 bytes.Buffer
		c1 := runSSHMain(
			ctx,
			[]string{"--state-dir", clientState, "--session", "cli-persist", "--no-tty", listenInfo.ListenAddr},
			clientCwd,
			strings.NewReader("export CLI_VAR=persisted_across_cli\necho FIRST_DONE\n"),
			&sOut1,
			&sErr1,
		)
		if c1 != 0 {
			t.Fatalf("pebble ssh session 1 failed (%d): %s", c1, sErr1.String())
		}
		if !strings.Contains(sOut1.String(), "FIRST_DONE") {
			t.Fatalf("session 1 stdout = %q, want FIRST_DONE", sOut1.String())
		}

		var sOut2, sErr2 bytes.Buffer
		c2 := runSSHMain(
			ctx,
			[]string{"--state-dir", clientState, "--session", "cli-persist", "--no-tty", listenInfo.Link},
			clientCwd,
			strings.NewReader("echo SECOND_VAR=$CLI_VAR\nexit\n"),
			&sOut2,
			&sErr2,
		)
		if c2 != 0 {
			t.Fatalf("pebble ssh session 2 failed (%d): %s", c2, sErr2.String())
		}
		if !strings.Contains(sOut2.String(), "SECOND_VAR=persisted_across_cli") {
			t.Fatalf("session 2 stdout = %q, want SECOND_VAR=persisted_across_cli", sOut2.String())
		}
	}

	// Cleanly shut down listener.
	listenCancel()
	select {
	case lcode := <-listenDone:
		if lcode != 0 {
			t.Fatalf("mesh listen exit code = %d, want 0 (stderr=%q)", lcode, listenErr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mesh listen did not exit cleanly after cancellation")
	}
}
