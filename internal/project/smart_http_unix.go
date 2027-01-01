//go:build !windows

package project

import (
	"os/exec"
	"syscall"
	"time"
)

// configureReceivePackCmd places git-receive-pack into its own process group so
// cancellation kills helper children (e.g. git index-pack / unpack-objects)
// before tmp_pack_* cleanup runs.
func configureReceivePackCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return nil
		}
		return err
	}
}
