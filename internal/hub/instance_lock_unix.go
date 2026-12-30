//go:build !windows

package hub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// InstanceLock represents an OS-level exclusive advisory lock on
// <stateDir>/hub.instance.lock.
type InstanceLock struct {
	file *os.File
	path string
}

// TryAcquireInstanceLock attempts a non-blocking exclusive advisory lock on
// <stateDir>/hub.instance.lock. It is fail-closed: directory creation, open,
// and flock errors are returned rather than ignored.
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
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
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
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
