//go:build windows

package project

import (
	"os/exec"
	"time"
)

func configureReceivePackCmd(cmd *exec.Cmd) {
	cmd.WaitDelay = 2 * time.Second
}
