package harness

import (
	"bot-hub/internal/config"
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
		tbLazyF(t, !errors.Is(ctx.Err(), context.DeadlineExceeded), "expected context.DeadlineExceeded, got %v", func() []any { return []any{ctx.Err()} })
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
		tbLazyF(t, !errors.Is(ctx.Err(), context.DeadlineExceeded), "expected context.DeadlineExceeded after resume, got %v", func() []any { return []any{ctx.Err()} })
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
	for name, c := range map[string]context.Context{"outer": outerCtx, "inner": innerCtx, "late": lateCtx} {
		tbLazyF(t, c.Err() != nil, "expected %s not expired while paused, got %v", func() []any { return []any{name, c.Err()} })
	}
	resumeGroup()
	for name, c := range map[string]context.Context{"outer": outerCtx, "inner": innerCtx, "late": lateCtx} {
		select {
		case <-c.Done():
			tbLazyF(t, !errors.Is(c.Err(), context.DeadlineExceeded), "%s expected DeadlineExceeded after resume, got %v", func() []any { return []any{name, c.Err()} })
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
	for name, c := range map[string]context.Context{"outer": outerCtx, "mid": midCtx, "inner": innerCtx} {
		tbLazyF(t, c.Err() != nil, "expected %s not expired while nested g2 paused, got %v", func() []any { return []any{name, c.Err()} })
	}
	resumeG2()
	for name, c := range map[string]context.Context{"outer": outerCtx, "mid": midCtx, "inner": innerCtx} {
		select {
		case <-c.Done():
			tbLazyF(t, !errors.Is(c.Err(), context.DeadlineExceeded), "%s expected DeadlineExceeded after resume, got %v", func() []any { return []any{name, c.Err()} })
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
		tbLazyF(t, !errors.Is(ctx.Err(), context.Canceled), "expected context.Canceled on parent cancel while paused, got %v", func() []any { return []any{ctx.Err()} })
	case <-time.After(time.Second):
		t.Fatal("expected child pausable timeout to cancel immediately on parent cancel")
	}
}
func TestIdlePausableTimeoutExtendsOnTouchAndCapsAtMax(t *testing.T) {
	t.Parallel()
	ctx, cancel := NewIdlePausableTimeout(context.Background(), 80*time.Millisecond, 260*time.Millisecond)
	defer cancel()
	for i := 0; i < 4; i++ {
		time.Sleep(35 * time.Millisecond)
		TouchTurnTimeout(ctx)
		tbLazyF(t, ctx.Err() != nil, "expected active idle timeout to stay alive on touch %d, got %v", func() []any { return []any{i, ctx.Err()} })
	}
	select {
	case <-ctx.Done():
		tbLazyF(t, !errors.Is(ctx.Err(), context.DeadlineExceeded), "expected DeadlineExceeded after idle/cap, got %v", func() []any { return []any{ctx.Err()} })
	case <-time.After(time.Second):
		t.Fatal("expected idle pausable timeout to expire after touches stopped")
	}
}
func TestIdlePausableTimeoutPausePreservesCapAndIdle(t *testing.T) {
	t.Parallel()
	ctx, cancel := NewIdlePausableTimeout(context.Background(), 70*time.Millisecond, 140*time.Millisecond)
	defer cancel()
	time.Sleep(25 * time.Millisecond)
	resume := PauseTurnTimeout(ctx)
	time.Sleep(160 * time.Millisecond)
	tbLazyF(t, ctx.Err() != nil, "expected paused idle timeout not to expire, got %v", func() []any { return []any{ctx.Err()} })
	resume()
	select {
	case <-ctx.Done():
		tbLazyF(t, !errors.Is(ctx.Err(), context.DeadlineExceeded), "expected DeadlineExceeded after resume, got %v", func() []any { return []any{ctx.Err()} })
	case <-time.After(time.Second):
		t.Fatal("expected idle timeout to expire after resume")
	}
}
func TestPrepareTurnTimeoutUpdatesBotTimeoutAndWrapsProgress(t *testing.T) {
	t.Parallel()
	var gotText, gotThought, gotTool string
	var gotPlan PlanProgress
	turnCtx, wrapped, cancel := prepareTurnTimeout(context.Background(), RunOptions{Bot: config.BotConfig{ID: "forge", TimeoutSec: 300, PermissionMode: config.PermissionModeAuto}, OnQuestion: func(context.Context, QuestionRequest) (QuestionResponse, error) { return QuestionResponse{}, nil }, OnText: func(s string) { gotText = s }, OnThought: func(s string) { gotThought = s }, OnToolUse: func(s string) { gotTool = s }, OnPlan: func(p PlanProgress) { gotPlan = p }})
	defer cancel()
	tbFailIf(t, wrapped.Bot.TimeoutSec != approvalTurnMinTimeoutSec, "wrapped.Bot.TimeoutSec = %d, want %d", wrapped.Bot.TimeoutSec, approvalTurnMinTimeoutSec)
	if dl, ok := turnCtx.Deadline(); !ok || time.Until(dl) < 890*time.Second {
		t.Fatalf("expected effective deadline >= 890s, ok=%v rem=%v", ok, time.Until(dl))
	}
	wrapped.OnText("hi")
	wrapped.OnThought("thinking")
	wrapped.OnToolUse("exec")
	wrapped.OnPlan(PlanProgress{Done: 1, Total: 2, Current: "build"})
	tbFailIf(t, gotText != "hi" || gotThought != "thinking" || gotTool != "exec" || gotPlan.Current != "build", "wrapped callbacks did not forward: text=%q thought=%q tool=%q plan=%+v", gotText, gotThought, gotTool, gotPlan)
}
