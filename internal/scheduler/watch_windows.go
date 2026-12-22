//go:build windows

package scheduler

import (
	"context"
	"os/exec"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

func newWatchShellCmd(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd", "/c", command)
	procutil.HideWindowNoConsole(cmd)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
