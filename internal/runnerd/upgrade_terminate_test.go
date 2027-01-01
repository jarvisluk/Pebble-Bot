package runnerd

import (
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestTerminateProcessGracefulNoopOnInvalidPID(t *testing.T) {
	t.Parallel()
	terminateProcessGraceful(0)
	terminateProcessGraceful(-1)
}

func TestTerminateProcessGracefulStopsIdleChild(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix sleep subprocess test")
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	if !isProcessAlive(cmd.Process.Pid) {
		t.Fatalf("expected child pid %d to be alive", cmd.Process.Pid)
	}
	terminateProcessGraceful(cmd.Process.Pid)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("timed out waiting for child pid %d to terminate", cmd.Process.Pid)
	}
}
