//go:build !unix

package runtimeenv

import (
	"errors"
	"os"
	"os/exec"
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
	if code != 0 {
		procLedgerAbnormal.Add(1)
	}
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	_, err := os.FindProcess(pid)
	return err == nil
}
