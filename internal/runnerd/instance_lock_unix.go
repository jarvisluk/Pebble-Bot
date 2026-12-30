//go:build !windows

package runnerd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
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
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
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
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
