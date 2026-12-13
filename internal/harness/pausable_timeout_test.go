package harness

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPausableTimeoutActiveExpiration(t *testing.T) {
	t.Parallel()
	ctx, cancel := NewPausableTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()

	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("expected active pausable timeout to report Deadline() ok=true")
	}

	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for active pausable timeout")
	}
}

func TestPausableTimeoutPausedDoesNotConsumeBudget(t *testing.T) {
	t.Parallel()
	ctx, cancel := NewPausableTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	time.Sleep(20 * time.Millisecond)
	resume := PauseTurnTimeout(ctx)
	if dl, ok := ctx.Deadline(); ok || !dl.IsZero() {
		t.Fatalf("expected paused deadline to report ok=false, got dl=%v ok=%v", dl, ok)
	}

	time.Sleep(150 * time.Millisecond)
	select {
	case <-ctx.Done():
		t.Fatalf("timeout fired while paused: %v", ctx.Err())
	default:
	}

	resume()
	resume()

	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("expected resumed pausable timeout to report Deadline() ok=true")
	}

	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded after resume, got %v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for resumed pausable timeout")
	}
}

func TestTurnTimeoutPauseGroupNestingAndLateRegistration(t *testing.T) {
	t.Parallel()
	outerCtx, outerCancel := NewPausableTimeout(context.Background(), 90*time.Millisecond)
	defer outerCancel()

	groupCtx, group := WithTurnTimeoutPauseGroup(outerCtx)
	innerCtx, innerCancel := NewPausableTimeout(groupCtx, 90*time.Millisecond)
	defer innerCancel()

	resumeGroup := group.Pause()
	lateCtx, lateCancel := NewPausableTimeout(groupCtx, 70*time.Millisecond)
	defer lateCancel()

	time.Sleep(150 * time.Millisecond)
	for name, c := range map[string]context.Context{
		"outer": outerCtx,
		"inner": innerCtx,
		"late":  lateCtx,
	} {
		if c.Err() != nil {
			t.Fatalf("expected %s not expired while paused, got %v", name, c.Err())
		}
	}

	resumeGroup()

	for name, c := range map[string]context.Context{
		"outer": outerCtx,
		"inner": innerCtx,
		"late":  lateCtx,
	} {
		select {
		case <-c.Done():
			if !errors.Is(c.Err(), context.DeadlineExceeded) {
				t.Fatalf("%s expected DeadlineExceeded after resume, got %v", name, c.Err())
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %s after resume", name)
		}
	}
}

func TestTurnTimeoutPauseGroupDeepNestingPausesAncestors(t *testing.T) {
	t.Parallel()
	outerCtx, outerCancel := NewPausableTimeout(context.Background(), 80*time.Millisecond)
	defer outerCancel()

	g1Ctx, _ := WithTurnTimeoutPauseGroup(outerCtx)
	midCtx, midCancel := NewPausableTimeout(g1Ctx, 80*time.Millisecond)
	defer midCancel()

	g2Ctx, g2 := WithTurnTimeoutPauseGroup(midCtx)
	innerCtx, innerCancel := NewPausableTimeout(g2Ctx, 80*time.Millisecond)
	defer innerCancel()

	resumeG2 := g2.Pause()
	time.Sleep(150 * time.Millisecond)

	for name, c := range map[string]context.Context{
		"outer": outerCtx,
		"mid":   midCtx,
		"inner": innerCtx,
	} {
		if c.Err() != nil {
			t.Fatalf("expected %s not expired while nested g2 paused, got %v", name, c.Err())
		}
	}

	resumeG2()
	for name, c := range map[string]context.Context{
		"outer": outerCtx,
		"mid":   midCtx,
		"inner": innerCtx,
	} {
		select {
		case <-c.Done():
			if !errors.Is(c.Err(), context.DeadlineExceeded) {
				t.Fatalf("%s expected DeadlineExceeded after resume, got %v", name, c.Err())
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %s after resume", name)
		}
	}
}

func TestPausableTimeoutParentCancelWhilePaused(t *testing.T) {
	t.Parallel()
	parent, parentCancel := context.WithCancel(context.Background())
	ctx, cancel := NewPausableTimeout(parent, 5*time.Second)
	defer cancel()

	resume := PauseTurnTimeout(ctx)
	defer resume()

	parentCancel()
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("expected context.Canceled on parent cancel while paused, got %v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("expected child pausable timeout to cancel immediately on parent cancel")
	}
}
