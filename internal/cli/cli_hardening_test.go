package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestUnknownSubcommandAndHelpDoNotMutateCWD(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{
			name:     "no_args",
			args:     nil,
			wantCode: 1,
			wantOut:  "Usage:",
		},
		{
			name:     "unknown_subcommand",
			args:     []string{"no-such-command"},
			wantCode: 1,
			wantOut:  "Usage:",
			wantErr:  "unknown command",
		},
		{
			name:     "help_subcommand",
			args:     []string{"help"},
			wantCode: 0,
			wantOut:  "Usage:",
		},
		{
			name:     "help_long_flag",
			args:     []string{"--help"},
			wantCode: 0,
			wantOut:  "Usage:",
		},
		{
			name:     "help_short_flag",
			args:     []string{"-h"},
			wantCode: 0,
			wantOut:  "Usage:",
		},
		{
			name:     "serve_help_flag",
			args:     []string{"serve", "--help"},
			wantCode: 0,
			wantErr:  "Usage of serve:",
		},
		{
			name:     "status_help_flag",
			args:     []string{"status", "--help"},
			wantCode: 0,
			wantErr:  "Usage of status:",
		},
		{
			name:     "serve_unknown_flag",
			args:     []string{"serve", "--unknown-flag-xyz"},
			wantCode: 2,
			wantErr:  "flag provided but not defined",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cwd := t.TempDir()
			var stdout, stderr bytes.Buffer
			code := runMain(tc.args, cwd, strings.NewReader(""), &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf("runMain(%v) code = %d, want %d (stdout=%q stderr=%q)", tc.args, code, tc.wantCode, stdout.String(), stderr.String())
			}
			if tc.wantOut != "" && !strings.Contains(stdout.String(), tc.wantOut) {
				t.Fatalf("stdout = %q, want substring %q", stdout.String(), tc.wantOut)
			}
			if tc.wantErr != "" && !strings.Contains(stderr.String(), tc.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErr)
			}
			entries, err := os.ReadDir(cwd)
			if err != nil {
				t.Fatalf("ReadDir(%s): %v", cwd, err)
			}
			if len(entries) != 0 {
				names := make([]string, 0, len(entries))
				for _, e := range entries {
					names = append(names, e.Name())
				}
				t.Fatalf("runMain(%v) mutated empty CWD %s: created %v", tc.args, cwd, names)
			}
		})
	}
}

func TestConnectProxyEnforcesLoopbackHost(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"host":"` + r.Host + `"}`))
	}))
	defer upstream.Close()

	upstreamAddr := upstream.Listener.Addr().String()
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", upstreamAddr)
		},
	}
	defer tr.CloseIdleConnections()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- serveConnectProxy(ctx, ln, tr)
	}()

	proxyAddr := ln.Addr().String()
	_, port, err := net.SplitHostPort(proxyAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", proxyAddr, err)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	doReq := func(hostHeader string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://"+proxyAddr+"/api/meta", nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Host = hostHeader
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Do(Host=%q): %v", hostHeader, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	// Non-loopback Host headers (DNS rebinding) MUST be rejected with 403 without hitting upstream.
	for _, badHost := range []string{
		"evil.example",
		"evil.example:" + port,
		"127.0.0.1.evil.example:" + port,
		"localhost.evil.example",
		"0.0.0.0:" + port,
	} {
		status, body := doReq(badHost)
		if status != http.StatusForbidden {
			t.Fatalf("Host=%q status = %d, want 403 (body=%q)", badHost, status, body)
		}
	}
	if got := upstreamHits.Load(); got != 0 {
		t.Fatalf("upstream received %d hits from rejected non-loopback hosts, want 0", got)
	}

	// Valid loopback Host headers MUST be proxied to upstream.
	for _, goodHost := range []string{
		"127.0.0.1:" + port,
		"localhost:" + port,
		"LOCALHOST:" + port,
		"[::1]:" + port,
		"127.0.0.1",
		"localhost",
		"[::1]",
	} {
		status, body := doReq(goodHost)
		if status != http.StatusOK || !strings.Contains(body, `"ok":true`) {
			t.Fatalf("Host=%q status=%d body=%q, want 200 ok", goodHost, status, body)
		}
	}
	if got := upstreamHits.Load(); got != 7 {
		t.Fatalf("upstream hits = %d, want 7", got)
	}

	cancel()
	select {
	case err := <-serveErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("serveConnectProxy err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveConnectProxy did not stop promptly after context cancellation")
	}
}

func TestRunMCPContextAndSignalCancellation(t *testing.T) {
	if os.Getenv("PEBBLE_TEST_MCP_SIGNAL_HELPER") == "1" {
		code := runMCP(nil, os.TempDir(), os.Stdin, os.Stdout, os.Stderr)
		os.Exit(code)
	}

	t.Run("context_cancel_unblocks_idle_stdin", func(t *testing.T) {
		pr, pw := io.Pipe()
		outR, outW := io.Pipe()
		t.Cleanup(func() {
			_ = pw.Close()
			_ = pr.Close()
			_ = outW.Close()
			_ = outR.Close()
		})

		ctx, cancel := context.WithCancel(context.Background())
		var errBuf bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- runMCPWithContext(ctx, nil, t.TempDir(), pr, outW, &errBuf)
		}()

		// Send a ping request to prove the server loop is live, then leave stdin open and cancel.
		if _, err := io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"); err != nil {
			t.Fatalf("write ping: %v", err)
		}
		line, err := bufio.NewReader(outR).ReadString('\n')
		if err != nil || !strings.Contains(line, `"id":1`) {
			t.Fatalf("ping response = %q (err=%v), want id:1", line, err)
		}

		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("runMCPWithContext exit code = %d, want 0 (stderr=%q)", code, errBuf.String())
			}
			if errBuf.Len() != 0 {
				t.Fatalf("expected empty stderr on clean cancel, got %q", errBuf.String())
			}
		case <-time.After(3 * time.Second):
			t.Fatal("runMCPWithContext hung after context cancellation with open stdin pipe")
		}
	})

	t.Run("sigterm_exits_cleanly_while_stdin_open", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX SIGTERM delivery is unsupported on windows")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestRunMCPContextAndSignalCancellation$")
		cmd.Env = append(os.Environ(), "PEBBLE_TEST_MCP_SIGNAL_HELPER=1")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatalf("StdinPipe: %v", err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatalf("StdoutPipe: %v", err)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("Start helper: %v", err)
		}
		defer func() {
			_ = stdin.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}()

		// Confirm runMCP is actively reading from stdin before sending SIGTERM.
		if _, err := io.WriteString(stdin, `{"jsonrpc":"2.0","id":9,"method":"ping"}`+"\n"); err != nil {
			t.Fatalf("write ping to helper: %v", err)
		}
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil || !strings.Contains(line, `"id":9`) {
			t.Fatalf("helper ping response = %q (err=%v), want id:9", line, err)
		}

		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}

		waitCh := make(chan error, 1)
		go func() { waitCh <- cmd.Wait() }()
		select {
		case err := <-waitCh:
			if err != nil {
				t.Fatalf("helper exited with error after SIGTERM: %v (stderr=%q)", err, stderr.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("runMCP ignored SIGTERM while stdin remained open (stderr=%q)", stderr.String())
		}
	})
}
