//go:build windows

package hub

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

type hubInstanceLock struct {
	file *os.File
}

// tryAcquireHubInstanceLock attempts a non-blocking exclusive advisory lock on
// <stateDir>/hub.instance.lock so only one live Hub instance owns startup
// crash-recovery and task settlement for a given state directory.
func tryAcquireHubInstanceLock(stateDir string) (*hubInstanceLock, bool) {
	if stateDir == "" {
		return nil, true
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, true
	}
	lockPath := filepath.Join(stateDir, "hub.instance.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, true
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		return nil, false
	}
	return &hubInstanceLock{file: f}, true
}

func (l *hubInstanceLock) Close() {
	if l == nil || l.file == nil {
		return
	}
	f := l.file
	l.file = nil
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
	_ = f.Close()
}
