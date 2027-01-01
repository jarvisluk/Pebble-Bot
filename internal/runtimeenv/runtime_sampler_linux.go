//go:build linux

package runtimeenv

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func readSelfRSSBytes() uint64 {
	return readProcessRSSBytes(os.Getpid())
}

func readProcessRSSBytes(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	pageSize := os.Getpagesize()
	if pageSize <= 0 {
		pageSize = 4096
	}
	return pages * uint64(pageSize)
}

func readSelfFDUsage() (openFDs int, maxFDs uint64) {
	if f, err := os.Open("/proc/self/fd"); err == nil {
		if names, rerr := f.Readdirnames(-1); rerr == nil {
			// Subtract 1 for the directory FD opened above.
			openFDs = len(names) - 1
			if openFDs < 0 {
				openFDs = 0
			}
		}
		_ = f.Close()
	}
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil {
		maxFDs = rl.Cur
	}
	return openFDs, maxFDs
}
