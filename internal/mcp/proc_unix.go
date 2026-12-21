//go:build unix

package mcp

import (
	"errors"
	"os/exec"
	"syscall"
)

func configureUpstreamProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killUpstreamProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return
	}
	if err != nil {
		_ = cmd.Process.Kill()
	}
}
