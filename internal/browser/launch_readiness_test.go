package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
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
