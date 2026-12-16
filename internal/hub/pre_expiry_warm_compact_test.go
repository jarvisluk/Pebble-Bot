package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"sync"
	"testing"
	"time"
)

type fakeHubTimer struct {
	mu      sync.Mutex
	delay   time.Duration
	cb      func()
	stopped bool
	fired   bool
}

func (f *fakeHubTimer) Stop() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped || f.fired {
		return false
	}
	f.stopped = true
	return true
}

func (f *fakeHubTimer) isStopped() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopped
}

func (f *fakeHubTimer) fire() {
	f.mu.Lock()
	cb := f.cb
	f.fired = true
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
}

type fakeHubTimerFactory struct {
	mu     sync.Mutex
	timers []*fakeHubTimer
	armed  chan *fakeHubTimer
}

func newFakeHubTimerFactory() *fakeHubTimerFactory {
	return &fakeHubTimerFactory{armed: make(chan *fakeHubTimer, 16)}
}

func (f *fakeHubTimerFactory) afterFunc(d time.Duration, cb func()) hubTimer {
	t := &fakeHubTimer{delay: d, cb: cb}
	f.mu.Lock()
	f.timers = append(f.timers, t)
	f.mu.Unlock()
	select {
	case f.armed <- t:
	default:
	}
	return t
}

func (f *fakeHubTimerFactory) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.timers)
}

func (f *fakeHubTimerFactory) waitArmed(t *testing.T) *fakeHubTimer {
	t.Helper()
	select {
	case tm := <-f.armed:
		return tm
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pre-expiry warm timer to arm")
		return nil
	}
}

func waitForBotIdleViaEvents(t *testing.T, h *Hub, botID string, subCh <-chan Event, minCalls int, th *cacheTestHarness) {
	t.Helper()
	isDone := func() bool {
		if len(th.getCalls()) < minCalls {
			return false
		}
		sts, _ := h.Status(botID)
		return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
	}
	if isDone() {
		return
	}
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-subCh:
			if isDone() {
				return
			}
		case <-timeout.C:
			t.Fatalf("timed out waiting for bot %s to become idle with %d calls (got %d)", botID, minCalls, len(th.getCalls()))
		}
	}
}

func TestPreExpiryWarmLeadWindow(t *testing.T) {
	t.Parallel()
	tbGotEq(t, preExpiryWarmLeadWindow(0), time.Duration(0), "0 TTL lead = %v, want 0")
	tbGotEq(t, preExpiryWarmLeadWindow(60*time.Second), 15*time.Second, "1m TTL lead = %v, want 15s")
	tbGotEq(t, preExpiryWarmLeadWindow(5*time.Minute), 75*time.Second, "5m TTL lead = %v, want 75s")
	tbGotEq(t, preExpiryWarmLeadWindow(1*time.Hour), 120*time.Second, "1h TTL lead = %v, want 120s")
}

func TestPreExpiryWarmCompactClaude5mAnd1hTTL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		usage          harness.Usage
		wantDelay      time.Duration
		advanceToFire  time.Duration
		compactHitRead int
	}{
		{
			name: "claude_5m_ttl",
			usage: harness.Usage{
				ContextUsedTokens:   64000,
				ContextWindowTokens: 200000,
				InputTokens:         2000,
				CacheWriteTokens:    62000,
				OutputTokens:        400,
			},
			wantDelay:      225 * time.Second,
			advanceToFire:  225 * time.Second,
			compactHitRead: 62000,
		},
		{
			name: "claude_1h_ttl",
			usage: harness.Usage{
				ContextUsedTokens:   72000,
				ContextWindowTokens: 200000,
				InputTokens:         2000,
				CacheWriteTokens:    70000,
				CacheWrite1hTokens:  70000,
				OutputTokens:        400,
			},
			wantDelay:      3480 * time.Second,
			advanceToFire:  3480 * time.Second,
			compactHitRead: 70000,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			compactDone := make(chan struct{})
			th := &cacheTestHarness{
				kind:              "claude",
				nativeAutoCompact: true,
				nextSpecs: []cacheTestTurnSpec{
					{
						provider: "anthropic",
						model:    "claude-sonnet-4-5",
						text:     "Implemented the requested changes.",
						usage:    tc.usage,
					},
					{
						provider: "anthropic",
						model:    "claude-sonnet-4-5",
						text:     "Compacted session summary.",
						usage: harness.Usage{
							ContextUsedTokens:   18000,
							ContextWindowTokens: 200000,
							InputTokens:         1500,
							CacheReadTokens:     tc.compactHitRead,
							FirstStep:           &harness.StepUsage{InputTokens: 1500, CacheReadTokens: tc.compactHitRead},
							OutputTokens:        300,
						},
						onRun: func(harness.RunOptions) {
							close(compactDone)
						},
					},
				},
			}
			sc := &config.SessionContextConfig{
				AutoRotate:      boolPtrAC(true),
				MinRotateTokens: 24000,
				FallbackTTLSec:  300,
			}
			h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
			timers := newFakeHubTimerFactory()
			h.setAfterFunc(timers.afterFunc)
			subID, evCh := h.Subscribe()
			defer h.Unsubscribe(subID)

			res, err := h.HandleInput(context.Background(), "coder", "refactor the cache layer", SendOptions{Source: "web"})
			tbFailIf(t, err != nil, "turn 1 failed: %v", err)
			tbFailIf(t, res.Text != "Implemented the requested changes.", "unexpected turn 1 text: %q", res.Text)

			tm := timers.waitArmed(t)
			tbGotEq(t, tm.delay, tc.wantDelay, "armed delay = %v, want %v")
			tbGotEq(t, timers.count(), 1, "expected 1 armed timer, got %d")

			clockMu.Lock()
			*clock = clock.Add(tc.advanceToFire)
			clockMu.Unlock()
			tm.fire()

			select {
			case <-compactDone:
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for pre-expiry warm /compact execution")
			}
			waitForBotIdleViaEvents(t, h, "coder", evCh, 2, th)

			calls := th.getCalls()
			tbGotEq(t, len(calls), 2, "expected 2 harness calls, got %d")
			tbFailIf(t, calls[1].Prompt != "/compact", "expected 2nd call prompt='/compact', got %q", calls[1].Prompt)
			tbFailIf(t, calls[1].SessionID == "", "expected warm compact to reuse active runtime session, got empty SessionID")
			tbGotEq(t, timers.count(), 1, "warm compact must not re-arm pre-expiry timer, got %d timers")

			stats, err := h.store.GetContextStats("coder", 30, 10)
			tbFailIf(t, err != nil || len(stats.RecentRotations) != 1, "expected 1 context_rotations row, got err=%v stats=%+v", err, stats)
			rot := stats.RecentRotations[0]
			tbFailIf(t, rot.Reason != "auto_compact" || rot.PrevContextTokens != tc.usage.ContextUsedTokens || rot.ActualFirstTurnContextTokens != 18000, "unexpected rotation record: %+v", rot)
			tbFailIf(t, rot.WarmHit == nil || !*rot.WarmHit, "expected WarmHit=true on pre-expiry warm compact, got %+v", rot.WarmHit)
		})
	}
}

func TestPreExpiryWarmCompactImplicitCacheHarnessesNeverArm(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		harness  string
		provider string
		model    string
		wantArm  bool
	}{
		{name: "agy_hydrogen_implicit", harness: "agy", provider: "google", model: "gemini-4-hydrogen-medium", wantArm: false},
		{name: "agy_neon_implicit", harness: "agy", provider: "google", model: "gemini-4-neon", wantArm: false},
		{name: "codex_openai_implicit", harness: "codex", provider: "openai", model: "gpt-5.4", wantArm: false},
		{name: "dsh_implicit", harness: "dsh", provider: "google", model: "gemini-2.5-pro", wantArm: false},
		{name: "grok_implicit", harness: "grok", provider: "xai", model: "grok-4", wantArm: false},
		{name: "codebuddy_implicit", harness: "codebuddy", provider: "tencent", model: "default", wantArm: false},
		{name: "qoder_implicit", harness: "qoder", provider: "alibaba", model: "default", wantArm: false},
		{name: "trae_implicit", harness: "trae", provider: "bytedance", model: "default", wantArm: false},
		{name: "pi_openai_implicit", harness: "pi", provider: "openai", model: "openai/gpt-5", wantArm: false},
		{name: "opencode_deepseek_implicit", harness: "opencode", provider: "deepseek", model: "deepseek/deepseek-chat", wantArm: false},
		{name: "pi_anthropic_explicit", harness: "pi", provider: "anthropic", model: "anthropic/claude-sonnet-4-5", wantArm: true},
		{name: "opencode_vertex_explicit", harness: "opencode", provider: "vertex", model: "vertex/claude-sonnet-4-5", wantArm: true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			th := &cacheTestHarness{
				kind: tc.harness,
				nextSpecs: []cacheTestTurnSpec{
					{
						provider: tc.provider,
						model:    tc.model,
						text:     "done",
						usage: harness.Usage{
							ContextUsedTokens:   60000,
							ContextWindowTokens: 400000,
							InputTokens:         60000,
							OutputTokens:        200,
						},
					},
				},
			}
			sc := &config.SessionContextConfig{
				AutoRotate:      boolPtrAC(true),
				MinRotateTokens: 24000,
				FallbackTTLSec:  300,
			}
			h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: tc.harness, Model: tc.model}}, sc)
			timers := newFakeHubTimerFactory()
			h.setAfterFunc(timers.afterFunc)

			_, err := h.HandleInput(context.Background(), "coder", "summarize changes", SendOptions{Source: "web"})
			tbFailIf(t, err != nil, "turn 1 failed: %v", err)

			if tc.wantArm {
				tm := timers.waitArmed(t)
				tbGotEq(t, tm.delay, 225*time.Second, "explicit deterministic-TTL target delay = %v, want 225s")
			} else {
				tbFailIf(t, timers.count() != 0, "implicit-cache target %s/%s must never arm pre-expiry timer, got %d", tc.harness, tc.model, timers.count())
			}
		})
	}
}

func TestPreExpiryWarmCompactCancelledByNewUserTurn(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1 reply",
				usage: harness.Usage{
					ContextUsedTokens:   60000,
					ContextWindowTokens: 200000,
					InputTokens:         60000,
					OutputTokens:        200,
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 2 reply",
				usage: harness.Usage{
					ContextUsedTokens:   18000,
					ContextWindowTokens: 200000,
					InputTokens:         18000,
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:      boolPtrAC(true),
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "first message", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm1 := timers.waitArmed(t)
	tbFailIf(t, tm1.isStopped(), "timer 1 should be active before turn 2")

	clockMu.Lock()
	*clock = clock.Add(60 * time.Second)
	clockMu.Unlock()

	_, err = h.HandleInput(context.Background(), "coder", "follow up before timer fires", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)

	tbFailIf(t, !tm1.isStopped(), "expected turn 2 arrival to cancel pending timer 1")

	// Even if timer 1's stale callback executes concurrently, it must be a no-op.
	tm1.fire()
	tbGotEq(t, len(th.getCalls()), 2, "stale cancelled timer must not trigger /compact, got %d calls")
	tbGotEq(t, timers.count(), 1, "turn 2 below threshold must not arm a new timer, got %d")
}

func TestPreExpiryWarmCompactSkipsWhenClockJumpsPastTTL(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1 reply",
				usage: harness.Usage{
					ContextUsedTokens:   65000,
					ContextWindowTokens: 200000,
					InputTokens:         65000,
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:      boolPtrAC(true),
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm := timers.waitArmed(t)
	tbGotEq(t, tm.delay, 225*time.Second, "delay = %v, want 225s")

	// Simulate clock jump past the 300s TTL (e.g. laptop sleep/wake).
	clockMu.Lock()
	*clock = clock.Add(305 * time.Second)
	clockMu.Unlock()

	tm.fire()

	tbGotEq(t, len(th.getCalls()), 1, "expired warm window must skip idle /compact (no cold compact), got %d calls")
	stats, err := h.store.GetContextStats("coder", 30, 10)
	tbFailIf(t, err != nil || len(stats.RecentRotations) != 0, "expected 0 rotation records when cold compact skipped, got err=%v stats=%+v", err, stats)
}

func TestPreExpiryWarmCompactBelowThresholdDoesNotArm(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "short reply",
				usage: harness.Usage{
					ContextUsedTokens:   12000,
					ContextWindowTokens: 200000,
					InputTokens:         12000,
					OutputTokens:        100,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:      boolPtrAC(true),
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "quick question", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tbGotEq(t, timers.count(), 0, "below-threshold context must not arm pre-expiry timer, got %d")
}

func TestPreExpiryWarmCompactHubCloseCancelsTimersCleanly(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1 reply",
				usage: harness.Usage{
					ContextUsedTokens:   70000,
					ContextWindowTokens: 200000,
					InputTokens:         70000,
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:      boolPtrAC(true),
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "work on task", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm := timers.waitArmed(t)
	tbFailIf(t, tm.isStopped(), "timer should be active before Hub.Close()")

	h.Close()
	tbFailIf(t, !tm.isStopped(), "expected Hub.Close() to stop armed pre-expiry timer")

	// Firing callback after Hub.Close() must be a safe no-op with zero panics or calls.
	tm.fire()
	tbGotEq(t, len(th.getCalls()), 1, "post-Close timer fire must not run /compact, got %d calls")
}

func TestPreExpiryWarmCompactCooldownPreventsLoop(t *testing.T) {
	t.Parallel()
	compactDone := make(chan struct{})
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1",
				usage: harness.Usage{
					ContextUsedTokens:   60000,
					ContextWindowTokens: 200000,
					InputTokens:         60000,
					OutputTokens:        200,
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "compacted",
				usage: harness.Usage{
					ContextUsedTokens:   20000,
					ContextWindowTokens: 200000,
					InputTokens:         1000,
					CacheReadTokens:     59000,
					FirstStep:           &harness.StepUsage{InputTokens: 1000, CacheReadTokens: 59000},
					OutputTokens:        200,
				},
				onRun: func(harness.RunOptions) {
					close(compactDone)
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 2 right after compact",
				usage: harness.Usage{
					ContextUsedTokens:   30000,
					ContextWindowTokens: 200000,
					InputTokens:         30000,
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:      boolPtrAC(true),
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm1 := timers.waitArmed(t)

	clockMu.Lock()
	*clock = clock.Add(225 * time.Second)
	clockMu.Unlock()
	tm1.fire()

	select {
	case <-compactDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for warm compact")
	}
	waitForBotIdleViaEvents(t, h, "coder", evCh, 2, th)

	// Next user turn immediately after compaction is still within cooldown (turn 2 - lastCompactTurn 1 < 3)
	// and below min growth (+15k), so it must not arm another timer.
	clockMu.Lock()
	*clock = clock.Add(30 * time.Second)
	clockMu.Unlock()
	_, err = h.HandleInput(context.Background(), "coder", "turn 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)
	tbGotEq(t, timers.count(), 1, "cooldown must prevent re-arming pre-expiry timer immediately after compaction, got %d")

	msgs, _ := h.Messages("coder", 20)
	var dividers int
	for _, m := range msgs {
		if m.Role == "context_rotation" && m.Rotation != nil && m.Rotation.Reason == "auto_compact" {
			dividers++
			tbFailIf(t, m.Rotation.OldSessionID != m.Rotation.NewSessionID, "expected in-place compact divider, got %+v", m.Rotation)
		}
	}
	tbGotEq(t, dividers, 1, "expected 1 auto_compact divider, got %d")
}
