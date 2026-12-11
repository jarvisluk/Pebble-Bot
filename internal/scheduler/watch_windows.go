//go:build windows

package scheduler

import (
	"context"
	"os/exec"
	"time"
)

func newWatchShellCmd(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd", "/c", command)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
