package scheduler

import (
	"bot-hub/internal/hub"
	"context"
	"sync"
	"testing"
	"time"
)

func TestSchedulerDreamTimerSyncAndFailover(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60)
	s := New(h)
	var clockMu sync.Mutex
	now := time.Date(2026, 11, 27, 5, 15, 0, 0, time.UTC)
	s.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) time.Time {
		clockMu.Lock()
		now = now.Add(d)
		cur := now
		clockMu.Unlock()
		return cur
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	h.SetOnSchedulesChanged(s.Sync)
	s.Start(ctx)
	firstNext := s.DreamNextRunAt()
	tbFailIf(t, firstNext.IsZero() || firstNext.In(time.Local).Format("15:04") != "03:30", "expected system Dream timer armed by default at 03:30 on Start, got %v", firstNext)
	newTime := "05:15"
	tbMust(t, h.SetMemoryConfig(hub.MemoryConfigPatch{Dream: &hub.MemoryDreamConfigPatch{DailyAt: &newTime}}))
	if secondNext := s.DreamNextRunAt(); secondNext.IsZero() || secondNext.In(time.Local).Format("15:04") != "05:15" {
		t.Fatalf("expected Dream timer armed to 05:15 even when dreamModel is empty, got %v", secondNext)
	}
	var probeMu sync.Mutex
	primaryAlive := true
	s.SetPrimaryProbe(func(context.Context) bool {
		probeMu.Lock()
		defer probeMu.Unlock()
		return primaryAlive
	})
	setPrimaryAlive := func(v bool) {
		probeMu.Lock()
		primaryAlive = v
		probeMu.Unlock()
	}
	ran, err := s.executeMemoryDream(ctx, s.currentTime())
	tbFailIf(t, err != nil || ran, "expected standby Dream skipped while primary alive, got ran=%v err=%v", ran, err)
	setPrimaryAlive(false)
	cur := advance(30 * time.Second)
	ran, err = s.executeMemoryDream(ctx, cur)
	tbFailIf(t, err != nil || ran, "expected standby Dream wait before failover timeout, got ran=%v err=%v", ran, err)
	cur = advance(40 * time.Second)
	ran, err = s.executeMemoryDream(ctx, cur)
	tbFailIf(t, err != nil || ran, "expected standby Dream still waiting at 40s < 60s, got ran=%v err=%v", ran, err)
	cur = advance(25 * time.Second)
	ran, err = s.executeMemoryDream(ctx, cur)
	tbFailIf(t, err != nil || !ran, "expected standby Dream takeover after failover timeout, got ran=%v err=%v", ran, err)
	ran2, err := s.executeMemoryDream(ctx, cur)
	tbFailIf(t, err != nil || ran2, "expected duplicate Dream slot skipped, got ran=%v err=%v", ran2, err)
	disabled := false
	tbMust(t, h.SetMemoryConfig(hub.MemoryConfigPatch{Dream: &hub.MemoryDreamConfigPatch{Enabled: &disabled}}))
	if next := s.DreamNextRunAt(); !next.IsZero() {
		t.Fatalf("expected Dream timer unarmed when disabled, got %v", next)
	}
}
