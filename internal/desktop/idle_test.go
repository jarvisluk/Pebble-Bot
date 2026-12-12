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
	idle, supported := PhysicalUserIdleDuration()
	if runtime.GOOS == "darwin" {
		if supported && idle < 0 {
			t.Fatalf("expected non-negative idle duration on darwin, got %v", idle)
		}
	} else if supported {
		t.Fatalf("expected supported=false on %s, got supported=true idle=%v", runtime.GOOS, idle)
	}

	restore := SetPhysicalIdleFunc(func() (time.Duration, bool) {
		return 12 * time.Second, true
	})
	defer restore()

	gotIdle, gotSupported := PhysicalUserIdleDuration()
	if !gotSupported || gotIdle != 12*time.Second {
		t.Fatalf("PhysicalUserIdleDuration() = (%v, %v), want (12s, true)", gotIdle, gotSupported)
	}
}

func TestWaitPhysicalUserIdleUnsupportedOrAlreadyIdle(t *testing.T) {
	t.Parallel()
	coord := NewCoordinator(nil, nil)

	coord.SetPhysicalIdleFunc(func() (time.Duration, bool) {
		return 0, false
	})
	start := time.Now()
	if err := coord.WaitPhysicalUserIdle(context.Background(), 5*time.Second, 50*time.Millisecond); err != nil {
		t.Fatalf("WaitPhysicalUserIdle unsupported returned error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("WaitPhysicalUserIdle unsupported blocked for %v", elapsed)
	}

	coord.SetPhysicalIdleFunc(func() (time.Duration, bool) {
		return 8 * time.Second, true
	})
	start = time.Now()
	if err := coord.WaitPhysicalUserIdle(context.Background(), 5*time.Second, 50*time.Millisecond); err != nil {
		t.Fatalf("WaitPhysicalUserIdle already idle returned error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("WaitPhysicalUserIdle already idle blocked for %v", elapsed)
	}

	if err := coord.WaitPhysicalUserIdle(context.Background(), 0, 10*time.Millisecond); err != nil {
		t.Fatalf("WaitPhysicalUserIdle minIdle=0 returned error: %v", err)
	}
}

func TestWaitPhysicalUserIdleWaitsUntilIdleAndHonorsCancel(t *testing.T) {
	t.Parallel()
	coord := NewCoordinator(nil, nil)

	var idleNs atomic.Int64
	idleNs.Store(int64(100 * time.Millisecond))
	coord.SetPhysicalIdleFunc(func() (time.Duration, bool) {
		return time.Duration(idleNs.Load()), true
	})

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
		if err != nil {
			t.Fatalf("WaitPhysicalUserIdle returned error after user became idle: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("WaitPhysicalUserIdle did not unblock after user became idle")
	}

	idleNs.Store(int64(50 * time.Millisecond))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	err := coord.WaitPhysicalUserIdle(ctx, 5*time.Second, 15*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while user stays active, got %v", err)
	}
}
