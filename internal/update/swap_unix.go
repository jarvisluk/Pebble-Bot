//go:build unix

package update

import (
	"errors"
	"os/exec"
	"syscall"
)

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || !errors.Is(err, syscall.ESRCH)
}

func configureDetachedProcess(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func replaceCurrentProcess(targetPath string, args, env []string) error {
	return syscall.Exec(targetPath, args, env)
}
