//go:build windows

package hub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// InstanceLock represents an OS-level exclusive advisory lock on
// <stateDir>/hub.instance.lock.
type InstanceLock struct {
	file *os.File
	path string
}

// TryAcquireInstanceLock attempts a non-blocking exclusive advisory lock on
// <stateDir>/hub.instance.lock. It is fail-closed: directory creation, open,
// and LockFileEx errors are returned rather than ignored.
func TryAcquireInstanceLock(stateDir string) (*InstanceLock, error) {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil, nil
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, fmt.Errorf("create state dir for hub instance lock: %w", err)
	}
	lockPath := filepath.Join(stateDir, "hub.instance.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open hub instance lock %s: %w", lockPath, err)
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, fmt.Errorf("%w: %s", ErrHubInstanceLocked, stateDir)
		}
		return nil, fmt.Errorf("lock hub instance lock %s: %w", lockPath, err)
	}
	return &InstanceLock{file: f, path: lockPath}, nil
}

func (l *InstanceLock) Close() {
	if l == nil || l.file == nil {
		return
	}
	f := l.file
	l.file = nil
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
	_ = f.Close()
}
