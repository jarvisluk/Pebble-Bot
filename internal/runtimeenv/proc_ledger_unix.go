//go:build unix

package runtimeenv

import (
	"errors"
	"os/exec"
	"syscall"
)

func classifyManagedProcessExit(err error) {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr == nil || exitErr.ProcessState == nil {
		return
	}
	code := exitErr.ExitCode()
	if code == 137 {
		procLedgerAbnormal.Add(1)
		procLedgerSigkill.Add(1)
		return
	}
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		sig := ws.Signal()
		if sig == syscall.SIGKILL {
			procLedgerAbnormal.Add(1)
			procLedgerSigkill.Add(1)
			return
		}
		if sig == syscall.SIGTERM || sig == syscall.SIGINT {
			return
		}
		procLedgerAbnormal.Add(1)
		return
	}
	if code != 0 {
		procLedgerAbnormal.Add(1)
	}
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
