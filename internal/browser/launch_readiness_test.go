package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLaunchHelperProcess(t *testing.T) {
	mode := os.Getenv("PEBBLE_BROWSER_LAUNCH_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "early-exit":
		msg := os.Getenv("PEBBLE_BROWSER_LAUNCH_STDERR")
		if msg != "" {
			_, _ = fmt.Fprintln(os.Stderr, msg)
		}
		os.Exit(42)
	case "stay-alive":
		if msg := os.Getenv("PEBBLE_BROWSER_LAUNCH_STDERR"); msg != "" {
			_, _ = fmt.Fprintln(os.Stderr, msg)
		}
		if portFile := os.Getenv("PEBBLE_BROWSER_LAUNCH_ACTIVE_PORT_FILE"); portFile != "" {
			content := os.Getenv("PEBBLE_BROWSER_LAUNCH_ACTIVE_PORT_CONTENT")
			_ = os.WriteFile(portFile, []byte(content), 0o600)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		<-ctx.Done()
		os.Exit(0)
	}
}

func TestBoundedStderrBufferTail(t *testing.T) {
	var b boundedStderrBuffer
	b.limit = 10
	if _, err := b.Write([]byte("012345")); err != nil {
		t.Fatalf("write 1: %v", err)
	}
	if _, err := b.Write([]byte("6789abcd")); err != nil {
		t.Fatalf("write 2: %v", err)
	}
	if got := b.String(); got != "456789abcd" {
		t.Fatalf("got %q, want %q", got, "456789abcd")
	}
	if _, err := b.Write([]byte("  final-tail-payload \n")); err != nil {
		t.Fatalf("write 3: %v", err)
	}
	if got := b.String(); got != "-payload" {
		t.Fatalf("got %q, want %q", got, "-payload")
	}
}

func TestDefaultCDPReadyTimeoutWidened(t *testing.T) {
	if defaultCDPReadyTimeout < 30*time.Second {
		t.Fatalf("defaultCDPReadyTimeout = %v, want >= 30s", defaultCDPReadyTimeout)
	}
	if cdpReadyTimeout < 30*time.Second {
		t.Fatalf("cdpReadyTimeout = %v, want >= 30s", cdpReadyTimeout)
	}
}

func TestStartProcessAndWaitCDP_EarlyExitIncludesStderr(t *testing.T) {
	t.Setenv("PEBBLE_BROWSER_LAUNCH_HELPER", "early-exit")
	t.Setenv("PEBBLE_BROWSER_LAUNCH_STDERR", "missing shared library libGL.so.1")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	start := time.Now()
	pid, ver, err := startProcessAndWaitCDP(
		ctx,
		os.Args[0],
		[]string{"-test.run=^TestLaunchHelperProcess$"},
		"http://127.0.0.1:0",
		10*time.Second,
		func(context.Context, string) (*VersionInfo, error) {
			return nil, errors.New("connection refused")
		},
	)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected early exit error, got pid=%d ver=%+v", pid, ver)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("expected fast failure on early exit, took %v", elapsed)
	}
	msg := err.Error()
	if !strings.Contains(msg, "exited") {
		t.Errorf("error %q should mention process exited", msg)
	}
	if !strings.Contains(msg, "42") {
		t.Errorf("error %q should include exit status 42", msg)
	}
	if !strings.Contains(msg, "missing shared library libGL.so.1") {
		t.Errorf("error %q should include stderr tail", msg)
	}
}

func TestStartProcessAndWaitCDP_NormalReadiness(t *testing.T) {
	t.Setenv("PEBBLE_BROWSER_LAUNCH_HELPER", "stay-alive")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	want := &VersionInfo{
		Browser:              "Chrome/130.0.0.0",
		WebSocketDebuggerURL: "ws://127.0.0.1:9222/devtools/browser/test",
	}
	pid, ver, err := startProcessAndWaitCDP(
		ctx,
		os.Args[0],
		[]string{"-test.run=^TestLaunchHelperProcess$"},
		"http://127.0.0.1:9222",
		5*time.Second,
		func(context.Context, string) (*VersionInfo, error) {
			return want, nil
		},
	)
	if err != nil {
		t.Fatalf("expected normal readiness success, got err=%v", err)
	}
	t.Cleanup(func() { terminateProcess(pid) })
	if pid <= 0 {
		t.Fatalf("expected positive pid, got %d", pid)
	}
	if ver == nil || ver.WebSocketDebuggerURL != want.WebSocketDebuggerURL {
		t.Fatalf("got ver=%+v, want %+v", ver, want)
	}
}

func TestParseDevToolsListeningHTTPBase(t *testing.T) {
	cases := []struct {
		line     string
		wantBase string
		wantOK   bool
	}{
		{
			line:     "DevTools listening on ws://127.0.0.1:35379/devtools/browser/88b5a936",
			wantBase: "http://127.0.0.1:35379",
			wantOK:   true,
		},
		{
			line:     "DevTools listening on ws://[::1]:34707/devtools/browser/0b2039f5-20ee-4fc2",
			wantBase: "http://[::1]:34707",
			wantOK:   true,
		},
		{
			line:     "[123:456] DevTools listening on wss://127.0.0.1:9443/devtools/browser/abc\r",
			wantBase: "https://127.0.0.1:9443",
			wantOK:   true,
		},
		{
			line:   "DevTools listening on ws://127.0.0.1:0/devtools/browser/bad",
			wantOK: false,
		},
		{
			line:   "DevTools listening on http://127.0.0.1:9222/json",
			wantOK: false,
		},
		{
			line:   "unrelated stderr output",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		got, ok := parseDevToolsListeningHTTPBase(tc.line)
		if ok != tc.wantOK || got != tc.wantBase {
			t.Errorf("parseDevToolsListeningHTTPBase(%q) = (%q, %v), want (%q, %v)", tc.line, got, ok, tc.wantBase, tc.wantOK)
		}
	}
}

func TestCDPStderrCaptureSplitChunksAndTailEviction(t *testing.T) {
	cap := newCDPStderrCapture(64)
	// Split right inside the port number to ensure partial chunks are never misparsed.
	_, _ = cap.Write([]byte("DevTools listening on ws://[::1]:34"))
	if got := cap.DiscoveredHTTPBase(); got != "" {
		t.Fatalf("unexpected premature discovery on partial line: %q", got)
	}
	_, _ = cap.Write([]byte("707/devtools/browser/abc\n"))
	if got := cap.DiscoveredHTTPBase(); got != "http://[::1]:34707" {
		t.Fatalf("DiscoveredHTTPBase() = %q, want %q", got, "http://[::1]:34707")
	}
	// Flooding stderr past the 64-byte tail limit must not erase the discovered URL.
	_, _ = cap.Write([]byte(strings.Repeat("ERROR:dbus/object_proxy.cc noise\n", 10)))
	if got := cap.DiscoveredHTTPBase(); got != "http://[::1]:34707" {
		t.Fatalf("DiscoveredHTTPBase() after noise = %q, want %q", got, "http://[::1]:34707")
	}
	select {
	case <-cap.readyCh:
	default:
		t.Fatalf("expected readyCh signal after discovering DevTools URL")
	}
}

func TestStartProcessAndWaitCDP_DiscoversIPv6FallbackFromStderr(t *testing.T) {
	t.Setenv("PEBBLE_BROWSER_LAUNCH_HELPER", "stay-alive")
	t.Setenv("PEBBLE_BROWSER_LAUNCH_STDERR", "[34617:39773] bind() failed: Address already in use (98)\n\nDevTools listening on ws://[::1]:34707/devtools/browser/test-ipv6")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	want := &VersionInfo{
		Browser:              "Chrome/159.0.0.0",
		WebSocketDebuggerURL: "ws://[::1]:34707/devtools/browser/test-ipv6",
	}
	pid, resolvedBase, ver, err := startProcessAndWaitCDPWithDiscovery(
		ctx,
		os.Args[0],
		[]string{"-test.run=^TestLaunchHelperProcess$"},
		"http://127.0.0.1:34707",
		"",
		5*time.Second,
		func(_ context.Context, base string) (*VersionInfo, error) {
			if base == "http://[::1]:34707" {
				return want, nil
			}
			return nil, errors.New("not a cdp endpoint on ipv4")
		},
	)
	if err != nil {
		t.Fatalf("expected IPv6 fallback discovery to succeed, got err=%v", err)
	}
	t.Cleanup(func() { terminateProcess(pid) })
	if resolvedBase != "http://[::1]:34707" {
		t.Fatalf("resolvedBase = %q, want %q", resolvedBase, "http://[::1]:34707")
	}
	if ver == nil || ver.WebSocketDebuggerURL != want.WebSocketDebuggerURL {
		t.Fatalf("got ver=%+v, want %+v", ver, want)
	}
}

func TestStartProcessAndWaitCDP_DiscoversEphemeralPortFromStderr(t *testing.T) {
	t.Setenv("PEBBLE_BROWSER_LAUNCH_HELPER", "stay-alive")
	t.Setenv("PEBBLE_BROWSER_LAUNCH_STDERR", "DevTools listening on ws://127.0.0.1:41234/devtools/browser/ephemeral")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	want := &VersionInfo{
		Browser:              "Chrome/159.0.0.0",
		WebSocketDebuggerURL: "ws://127.0.0.1:41234/devtools/browser/ephemeral",
	}
	pid, resolvedBase, ver, err := startProcessAndWaitCDPWithDiscovery(
		ctx,
		os.Args[0],
		[]string{"-test.run=^TestLaunchHelperProcess$"},
		"",
		t.TempDir(),
		5*time.Second,
		func(_ context.Context, base string) (*VersionInfo, error) {
			if base == "http://127.0.0.1:41234" {
				return want, nil
			}
			return nil, fmt.Errorf("unexpected base %q", base)
		},
	)
	if err != nil {
		t.Fatalf("expected ephemeral port discovery to succeed, got err=%v", err)
	}
	t.Cleanup(func() { terminateProcess(pid) })
	if resolvedBase != "http://127.0.0.1:41234" {
		t.Fatalf("resolvedBase = %q, want %q", resolvedBase, "http://127.0.0.1:41234")
	}
	if parseHTTPBasePort(resolvedBase) != 41234 {
		t.Fatalf("parseHTTPBasePort(%q) = %d, want 41234", resolvedBase, parseHTTPBasePort(resolvedBase))
	}
	if ver == nil || ver.WebSocketDebuggerURL != want.WebSocketDebuggerURL {
		t.Fatalf("got ver=%+v, want %+v", ver, want)
	}
}

func TestStartProcessAndWaitCDP_FallbackToFreshDevToolsActivePort(t *testing.T) {
	profileDir := t.TempDir()
	portFile := filepath.Join(profileDir, "DevToolsActivePort")
	// Pre-populate a stale DevToolsActivePort from a previous run; it must be ignored until updated.
	if err := os.WriteFile(portFile, []byte("19999\n/devtools/browser/stale\n"), 0o600); err != nil {
		t.Fatalf("write stale DevToolsActivePort: %v", err)
	}

	t.Setenv("PEBBLE_BROWSER_LAUNCH_HELPER", "stay-alive")
	t.Setenv("PEBBLE_BROWSER_LAUNCH_STDERR", "")
	t.Setenv("PEBBLE_BROWSER_LAUNCH_ACTIVE_PORT_FILE", portFile)
	t.Setenv("PEBBLE_BROWSER_LAUNCH_ACTIVE_PORT_CONTENT", "45678\n/devtools/browser/fresh\n")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	want := &VersionInfo{
		Browser:              "Chrome/159.0.0.0",
		WebSocketDebuggerURL: "ws://[::1]:45678/devtools/browser/fresh",
	}
	pid, resolvedBase, ver, err := startProcessAndWaitCDPWithDiscovery(
		ctx,
		os.Args[0],
		[]string{"-test.run=^TestLaunchHelperProcess$"},
		"",
		profileDir,
		5*time.Second,
		func(_ context.Context, base string) (*VersionInfo, error) {
			if base == "http://127.0.0.1:19999" || base == "http://[::1]:19999" {
				t.Errorf("stale DevToolsActivePort endpoint %q should never be probed", base)
			}
			if base == "http://[::1]:45678" {
				return want, nil
			}
			return nil, errors.New("connection refused")
		},
	)
	if err != nil {
		t.Fatalf("expected DevToolsActivePort fallback discovery to succeed, got err=%v", err)
	}
	t.Cleanup(func() { terminateProcess(pid) })
	if resolvedBase != "http://[::1]:45678" {
		t.Fatalf("resolvedBase = %q, want %q", resolvedBase, "http://[::1]:45678")
	}
	if ver == nil || ver.WebSocketDebuggerURL != want.WebSocketDebuggerURL {
		t.Fatalf("got ver=%+v, want %+v", ver, want)
	}
}
