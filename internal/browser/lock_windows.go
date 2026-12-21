//go:build windows

package browser

import "sync"

var (
	winSessionLocksMu sync.Mutex
	winSessionLocks   = make(map[string]*sync.Mutex)
)

func withAdvisoryFileLock(lockPath string, fn func() error) error {
	winSessionLocksMu.Lock()
	mu := winSessionLocks[lockPath]
	if mu == nil {
		mu = &sync.Mutex{}
		winSessionLocks[lockPath] = mu
	}
	winSessionLocksMu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	return fn()
}
