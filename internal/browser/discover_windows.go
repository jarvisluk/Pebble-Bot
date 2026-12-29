//go:build windows

package browser

import (
	"context"
	"os/exec"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

func listRunningBrowserProcesses(ctx context.Context) []runningBrowserProc {
	cctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	const psScript = `Get-CimInstance Win32_Process -Filter "CommandLine IS NOT NULL" | Select-Object ProcessId,Name,CommandLine | ConvertTo-Json -Compress`
	cmd := exec.CommandContext(cctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psScript)
	procutil.HideWindowNoConsole(cmd)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	return parseWindowsProcessListJSON(out)
}
