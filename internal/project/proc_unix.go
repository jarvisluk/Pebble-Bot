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

// WaitGitProcessGroupExit ensures any remaining helper processes in the git
// command's process group (such as git-index-pack or git-remote-http) have
// been killed and exited so their file descriptors on tmp_pack_* / tmp_objdir-*
// are closed before orphan artifact cleanup scans /proc or lsof.
func WaitGitProcessGroupExit(pid int, maxWait time.Duration) {
	if pid <= 0 {
		return
	}
	if err := syscall.Kill(-pid, 0); err == syscall.ESRCH || err == syscall.EPERM {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	if maxWait <= 0 {
		maxWait = 2 * time.Second
	}
	deadline := time.Now().Add(maxWait)
	sleep := 10 * time.Millisecond
	for {
		err := syscall.Kill(-pid, 0)
		if err == syscall.ESRCH || err == syscall.EPERM {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(sleep)
		if sleep < 50*time.Millisecond {
			sleep *= 2
			if sleep > 50*time.Millisecond {
				sleep = 50 * time.Millisecond
			}
		}
	}
}
