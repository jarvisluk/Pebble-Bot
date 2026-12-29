//go:build !windows

package browser

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func listRunningBrowserProcesses(ctx context.Context) []runningBrowserProc {
	if runtime.GOOS == "linux" {
		if procs, ok := listLinuxProcFSProcesses("/proc"); ok {
			return procs
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cctx, "ps", "-axo", "pid=,command=")
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	return parseUnixPSOutput(out)
}

func listLinuxProcFSProcesses(procRoot string) ([]runningBrowserProc, bool) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, false
	}
	var procs []runningBrowserProc
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		parts := bytes.Split(raw, []byte{0})
		args := make([]string, 0, len(parts))
		for _, p := range parts {
			if len(p) == 0 {
				continue
			}
			args = append(args, string(p))
		}
		if len(args) == 0 {
			continue
		}
		procs = append(procs, runningBrowserProc{
			PID:         pid,
			Name:        filepath.Base(args[0]),
			CommandLine: strings.Join(args, " "),
			Args:        args,
		})
	}
	return procs, true
}
