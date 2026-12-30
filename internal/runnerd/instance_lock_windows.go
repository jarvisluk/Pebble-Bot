//go:build windows

package runnerd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

type runnerInstanceLock struct {
	file *os.File
}

func acquireRunnerInstanceLock(stateDir string) (*runnerInstanceLock, error) {
	lockPath := filepath.Join(stateDir, "runner.instance.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open runnerd lock %s: %w", lockPath, err)
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, fmt.Errorf("runnerd already active in %s: %w", stateDir, syscall.EADDRINUSE)
		}
		return nil, fmt.Errorf("lock runnerd %s: %w", lockPath, err)
	}
	return &runnerInstanceLock{file: f}, nil
}

func (l *runnerInstanceLock) Close() {
	if l == nil || l.file == nil {
		return
	}
	f := l.file
	l.file = nil
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
	_ = f.Close()
}
