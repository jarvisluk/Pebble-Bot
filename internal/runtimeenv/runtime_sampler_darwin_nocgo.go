//go:build darwin && !cgo

package runtimeenv

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func readSelfRSSBytes() uint64 {
	return readProcessRSSBytes(os.Getpid())
}

func readProcessRSSBytes(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	kb, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0
	}
	return kb * 1024
}

func readSelfFDUsage() (openFDs int, maxFDs uint64) {
	if entries, err := os.ReadDir("/dev/fd"); err == nil {
		openFDs = len(entries)
	}
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil {
		maxFDs = rl.Cur
	}
	return openFDs, maxFDs
}
