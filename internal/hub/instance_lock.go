package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrHubInstanceLocked is returned when another live Hub process already holds
// the exclusive advisory lock on <stateDir>/hub.instance.lock.
var ErrHubInstanceLocked = errors.New("pebble state directory is already locked by another live Hub instance")

// AcquireInstanceLockWithRetry acquires the exclusive state-directory lock,
// retrying with short backoff up to timeout to bridge graceful restart handoff
// windows. Non-contention OS errors fail closed immediately.
func AcquireInstanceLockWithRetry(ctx context.Context, stateDir string, timeout time.Duration) (*InstanceLock, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, nil
	}
	lock, err := TryAcquireInstanceLock(stateDir)
	if err == nil || !errors.Is(err, ErrHubInstanceLocked) || timeout <= 0 {
		return lock, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(timeout)
	backoff := 50 * time.Millisecond
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("%w (waited %s): %s", ErrHubInstanceLocked, timeout.Round(time.Millisecond), stateDir)
		}
		wait := backoff
		if wait > remaining {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		lock, err = TryAcquireInstanceLock(stateDir)
		if err == nil || !errors.Is(err, ErrHubInstanceLocked) {
			return lock, err
		}
		if backoff < 200*time.Millisecond {
			backoff *= 2
			if backoff > 200*time.Millisecond {
				backoff = 200 * time.Millisecond
			}
		}
	}
}
