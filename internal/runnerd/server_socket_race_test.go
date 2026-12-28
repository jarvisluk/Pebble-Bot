package runnerd

import (
	"bot-hub/internal/harness"
	"errors"
	"net"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestNewServerRefusesToUnlinkLiveUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test only applies on unix platforms")
	}
	t.Parallel()
	stateDir := t.TempDir()
	mh := &mockHarness{kind: "fake"}
	s1, stop1 := startTestServer(t, stateDir, "0.3.40", "abc", mh)
	defer stop1()

	reg := harness.NewRegistry()
	reg.Register(mh)
	s2, err := NewServer(ServerOptions{StateDir: stateDir, Version: "0.3.40", Commit: "abc", Registry: reg})
	if err == nil {
		s2.Close()
		t.Fatal("expected second NewServer on active unix socket to fail with EADDRINUSE")
	}
	tbFailIf(t, !errors.Is(err, syscall.EADDRINUSE), "expected syscall.EADDRINUSE, got %v", err)

	// Confirm the original server's socket is still alive and reachable.
	conn, derr := net.DialTimeout(s1.Meta().Network, s1.Meta().Address, time.Second)
	tbMust(t, derr)
	_ = conn.Close()
}
