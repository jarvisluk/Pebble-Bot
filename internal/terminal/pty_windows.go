//go:build windows

package terminal

import (
	"errors"
	"os"
	"os/exec"
)

func defaultShellBinary() string {
	if p, err := exec.LookPath("pwsh"); err == nil {
		return p
	}
	if p, err := exec.LookPath("powershell"); err == nil {
		return p
	}
	return "cmd.exe"
}

func startShellPTY(shellPath, cwd string, env []string, cols, rows uint16) (*exec.Cmd, *os.File, error) {
	return nil, nil, errors.New("interactive PTY terminal is not supported on Windows yet")
}

func resizeShellPTY(_ *os.File, _, _ uint16) error {
	return nil
}

func terminateProcessTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
