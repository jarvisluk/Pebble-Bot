//go:build windows

package intranet

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const windowsTasklistCacheTTL = 10 * time.Second

var (
	winProcCacheMu    sync.Mutex
	winProcCache      map[int]string
	winProcCacheUntil time.Time
)

func listWindowsProcessNames(ctx context.Context) map[int]string {
	now := time.Now()
	winProcCacheMu.Lock()
	if now.Before(winProcCacheUntil) && winProcCache != nil {
		out := winProcCache
		winProcCacheMu.Unlock()
		return out
	}
	winProcCacheMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cctx, "tasklist", "/FO", "CSV", "/NH")
	procutil.HideWindowNoConsole(cmd)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	parsed := parseWindowsTasklistCSV(out)

	winProcCacheMu.Lock()
	winProcCache = parsed
	winProcCacheUntil = time.Now().Add(windowsTasklistCacheTTL)
	winProcCacheMu.Unlock()
	return parsed
}

func listOSListeningPorts(ctx context.Context) []rawListeningPort {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cctx, "netstat", "-ano", "-p", "tcp")
	procutil.HideWindowNoConsole(cmd)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	res := parseWindowsNetstatOutput(out)
	if len(res) == 0 {
		return res
	}
	needProc := false
	for _, r := range res {
		if r.PID > 0 && !IsNoisePortOrProcess(r.Port, "") {
			needProc = true
			break
		}
	}
	if !needProc {
		return res
	}
	procMap := listWindowsProcessNames(ctx)
	if len(procMap) == 0 {
		return res
	}
	for i := range res {
		if res[i].PID > 0 {
			res[i].Process = procMap[res[i].PID]
		}
	}
	return res
}
