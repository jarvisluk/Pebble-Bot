//go:build !windows

package project

import (
	"os/exec"
	"syscall"
	"time"
)

// ConfigureGitProcessGroup places a git command in its own process group so
// context cancellation or timeout kills git and all spawned helper processes
// (such as git-index-pack, git-unpack-objects, and git-remote-http) together.
func ConfigureGitProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
}
