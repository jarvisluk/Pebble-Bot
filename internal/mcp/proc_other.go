//go:build !unix

package mcp

import (
	"os/exec"

	"github.com/jarvisluk/pebble-kit/procutil"
)

func configureUpstreamProcessGroup(cmd *exec.Cmd) {
	procutil.HideWindowNoConsole(cmd)
}

func killUpstreamProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
