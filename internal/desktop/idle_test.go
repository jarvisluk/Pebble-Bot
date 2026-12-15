package desktop

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestPhysicalUserIdleDurationNativeAndHook(t *testing.T) {
	if idle, supported := PhysicalUserIdleDuration(); runtime.GOOS == "darwin" {
		tbFailIf(t, supported && idle < 0, "expected non-negative idle duration on darwin, got %v", idle)
	} else if supported {
		t.Fatalf("expected supported=false on %s, got supported=true idle=%v", runtime.GOOS, idle)
	}
	restore := SetPhysicalIdleFunc(func() (time.Duration, bool) { return 12 * time.Second, true })
	defer restore()
	gotIdle, gotSupported := PhysicalUserIdleDuration()
	tbFailIf(t, !gotSupported || gotIdle != 12*time.Second, "PhysicalUserIdleDuration() = (%v, %v), want (12s, true)", gotIdle, gotSupported)
}
func TestWaitPhysicalUserIdleUnsupportedOrAlreadyIdle(t *testing.T) {
	t.Parallel()
	coord := NewCoordinator(nil, nil)
	coord.SetPhysicalIdleFunc(func() (time.Duration, bool) { return 0, false })
	start := time.Now()
	tbMustf(t, coord.WaitPhysicalUserIdle(context.Background(), 5*time.Second, 50*time.Millisecond), "WaitPhysicalUserIdle unsupported returned error: %v")
	tbDurLe(t, time.Since(start), 100*time.Millisecond, "WaitPhysicalUserIdle unsupported blocked for %v")
	coord.SetPhysicalIdleFunc(func() (time.Duration, bool) { return 8 * time.Second, true })
	start = time.Now()
	tbMustf(t, coord.WaitPhysicalUserIdle(context.Background(), 5*time.Second, 50*time.Millisecond), "WaitPhysicalUserIdle already idle returned error: %v")
	tbDurLe(t, time.Since(start), 100*time.Millisecond, "WaitPhysicalUserIdle already idle blocked for %v")
	tbMustf(t, coord.WaitPhysicalUserIdle(context.Background(), 0, 10*time.Millisecond), "WaitPhysicalUserIdle minIdle=0 returned error: %v")
}
func TestWaitPhysicalUserIdleWaitsUntilIdleAndHonorsCancel(t *testing.T) {
	t.Parallel()
	coord := NewCoordinator(nil, nil)
	var idleNs atomic.Int64
	idleNs.Store(int64(100 * time.Millisecond))
	coord.SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Duration(idleNs.Load()), true })
	done := make(chan error, 1)
	go func() {
		done <- coord.WaitPhysicalUserIdle(context.Background(), 5*time.Second, 15*time.Millisecond)
	}()
	select {
	case err := <-done:
		t.Fatalf("WaitPhysicalUserIdle returned prematurely while user active: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	idleNs.Store(int64(6 * time.Second))
	select {
	case err := <-done:
		tbFailIf(t, err != nil, "WaitPhysicalUserIdle returned error after user became idle: %v", err)
	case <-time.After(1 * time.Second):
		t.Fatal("WaitPhysicalUserIdle did not unblock after user became idle")
	}
	idleNs.Store(int64(50 * time.Millisecond))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	err := coord.WaitPhysicalUserIdle(ctx, 5*time.Second, 15*time.Millisecond)
	tbFailIf(t, !errors.Is(err, context.DeadlineExceeded), "expected context.DeadlineExceeded while user stays active, got %v", err)
}
