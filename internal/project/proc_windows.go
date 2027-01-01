//go:build windows

package project

import (
	"os/exec"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

// ConfigureGitProcessGroup hides console windows on Windows and bounds wait
// delay when a git command is canceled.
func ConfigureGitProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	procutil.HideWindowNoConsole(cmd)
	cmd.WaitDelay = 2 * time.Second
}
