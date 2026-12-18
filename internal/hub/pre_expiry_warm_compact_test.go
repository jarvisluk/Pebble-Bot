package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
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
				AutoRotate:           boolPtrAC(true),
				PreExpiryWarmCompact: boolPtrAC(true),
				MinRotateTokens:      24000,
				FallbackTTLSec:       300,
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
		{name: "opencode_vertex_gemini_implicit", harness: "opencode", provider: "vertex", model: "vertex/gemini-2.5-pro", wantArm: false},
		{name: "opencode_bedrock_nova_implicit", harness: "opencode", provider: "bedrock", model: "bedrock/amazon.nova-pro-v1:0", wantArm: false},
		{name: "claude_non_claude_model_implicit", harness: "claude", provider: "anthropic", model: "glm-4.7", wantArm: false},
		{name: "claude_custom_proxy_implicit", harness: "claude", provider: "open.bigmodel.cn", model: "claude-sonnet-4-5", wantArm: false},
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
				AutoRotate:           boolPtrAC(true),
				PreExpiryWarmCompact: boolPtrAC(true),
				MinRotateTokens:      24000,
				FallbackTTLSec:       300,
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
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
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
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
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
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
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
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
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
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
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

func TestPreExpiryWarmCompactDisabledCancelsTimersAndPreventsArming(t *testing.T) {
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
					ContextUsedTokens:   65000,
					ContextWindowTokens: 200000,
					InputTokens:         5000,
					CacheReadTokens:     60000,
					FirstStep:           &harness.StepUsage{InputTokens: 5000, CacheReadTokens: 60000},
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm := timers.waitArmed(t)
	tbFailIf(t, tm.isStopped(), "timer should be active before disabling setting")

	err = h.SetSessionContextConfig(&config.SessionContextConfig{PreExpiryWarmCompact: boolPtrAC(false)})
	tbFailIf(t, err != nil, "SetSessionContextConfig failed: %v", err)
	tbFailIf(t, !tm.isStopped(), "disabling preExpiryWarmCompact must immediately cancel armed timers")

	// Turning it off must also emit pre_expiry_warm_cancelled(settings_disabled).
	entries := h.DiagLogs().Query(diaglog.QueryFilter{Category: "cache", Limit: 50}).Entries
	var sawCancelled bool
	for _, e := range entries {
		if e.Message == "pre_expiry_warm_cancelled" && e.Fields["reason"] == "settings_disabled" && e.Fields["bot"] == "coder" {
			sawCancelled = true
			break
		}
	}
	tbFailIf(t, !sawCancelled, "expected pre_expiry_warm_cancelled with reason=settings_disabled, got %+v", entries)

	// Next turn with preExpiryWarmCompact=false must not arm a timer.
	_, err = h.HandleInput(context.Background(), "coder", "turn 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)
	tbGotEq(t, timers.count(), 1, "expected no new timer armed when preExpiryWarmCompact=false, got %d")
}

func TestCacheDiagLogsColdTurnsAndPreExpiryWarmLifecycle(t *testing.T) {
	t.Parallel()
	compactDone := make(chan struct{})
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
				text:     "compacted",
				usage: harness.Usage{
					ContextUsedTokens:   18000,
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
				text:     "turn 2 cold after ttl",
				usage: harness.Usage{
					ContextUsedTokens:   45000,
					ContextWindowTokens: 200000,
					InputTokens:         45000,
					CacheReadTokens:     0,
					FirstStep:           &harness.StepUsage{InputTokens: 45000, CacheReadTokens: 0},
					OutputTokens:        200,
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 3",
				usage: harness.Usage{
					ContextUsedTokens:   50000,
					ContextWindowTokens: 200000,
					InputTokens:         5000,
					CacheReadTokens:     45000,
					FirstStep:           &harness.StepUsage{InputTokens: 5000, CacheReadTokens: 45000},
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Turn 1: cold_turn(new_session) + pre_expiry_warm_armed.
	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm1 := timers.waitArmed(t)

	// Advance to T+225s and fire -> pre_expiry_warm_fired + pre_expiry_warm_completed(warm_hit=true).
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

	// Turn 2 after 400s idle with 0 cache reads -> cold_turn(provider_ttl_expired, warn) + pre_expiry_warm_skipped(cooldown).
	// Disable auto-rotate temporarily so Turn 2 doesn't rotate away before classifying provider_ttl_expired.
	tbFailIf(t, h.SetSessionContextConfig(&config.SessionContextConfig{AutoRotate: boolPtrAC(false)}) != nil, "disable autoRotate failed")
	clockMu.Lock()
	*clock = clock.Add(400 * time.Second)
	clockMu.Unlock()
	_, err = h.HandleInput(context.Background(), "coder", "turn 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)

	// Re-enable auto-rotate and clear cooldown by simulating 4 turns on Turn 3 -> arms timer, then fire past TTL -> pre_expiry_warm_skipped(ttl_missed).
	tbFailIf(t, h.SetSessionContextConfig(&config.SessionContextConfig{AutoRotate: boolPtrAC(true)}) != nil, "re-enable autoRotate failed")
	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()
	lane.compactMu.Lock()
	lane.lastCompactTurn = 0
	lane.lastCompactAfterTokens = 0
	lane.compactMu.Unlock()
	if sess, ok := h.store.Get("coder"); ok {
		_ = h.store.RecordHarnessCompactOutcome("session", sess.ID, "claude", 0, "", 0, false, false)
	}
	_, err = h.HandleInput(context.Background(), "coder", "turn 3", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 3 failed: %v", err)
	tm2 := timers.waitArmed(t)
	clockMu.Lock()
	*clock = clock.Add(320 * time.Second)
	clockMu.Unlock()
	tm2.fire()

	entries := h.DiagLogs().Query(diaglog.QueryFilter{Category: "cache", Limit: 100}).Entries
	var sawNewSession, sawAutoCompacted, sawArmed, sawFired, sawCompleted, sawSkippedTTL bool
	for _, e := range entries {
		switch e.Message {
		case "cold_turn":
			if e.Fields["reason"] == "new_session" && e.Level == "info" {
				sawNewSession = true
			}
			if e.Fields["reason"] == "auto_compacted" && e.Level == "info" {
				sawAutoCompacted = true
			}
		case "pre_expiry_warm_armed":
			if e.Level == "info" && e.Fields["ttl_sec"] == "300" && e.Fields["context_tokens"] != "" {
				sawArmed = true
			}
		case "pre_expiry_warm_fired":
			if e.Level == "info" && e.Fields["bot"] == "coder" {
				sawFired = true
			}
		case "pre_expiry_warm_completed":
			if e.Level == "info" && e.Fields["warm_hit"] == "true" && e.Fields["reason"] == "ok" {
				sawCompleted = true
			}
		case "pre_expiry_warm_skipped":
			if e.Level == "warn" && e.Fields["reason"] == "ttl_missed" {
				sawSkippedTTL = true
			}
		}
	}
	tbFailIf(t, !sawNewSession, "missing cold_turn(new_session) in cache diaglog: %+v", entries)
	tbFailIf(t, !sawAutoCompacted, "missing cold_turn(auto_compacted) in cache diaglog: %+v", entries)
	tbFailIf(t, !sawArmed, "missing pre_expiry_warm_armed in cache diaglog: %+v", entries)
	tbFailIf(t, !sawFired, "missing pre_expiry_warm_fired in cache diaglog: %+v", entries)
	tbFailIf(t, !sawCompleted, "missing pre_expiry_warm_completed in cache diaglog: %+v", entries)
	tbFailIf(t, !sawSkippedTTL, "missing pre_expiry_warm_skipped(ttl_missed) in cache diaglog: %+v", entries)
}

func TestPreExpiryWarmHarnessesDefaultRegistry(t *testing.T) {
	t.Parallel()
	var nilHub *Hub
	got := nilHub.PreExpiryWarmHarnesses()
	set := map[string]bool{}
	for _, k := range got {
		set[k] = true
	}
	tbFailIf(t, !set["claude"] || !set["opencode"] || !set["pi"], "expected claude, opencode, pi in PreExpiryWarmHarnesses, got %+v", got)
	tbFailIf(t, set["codex"] || set["dsh"] || set["grok"] || set["agy"], "expected non-deterministic/non-compactable harnesses excluded, got %+v", got)
}

func TestPreExpiryWarmCompactRunsWhenAutoRotateDefaultsOff(t *testing.T) {
	t.Parallel()
	compactDone := make(chan struct{})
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
				text:     "compacted",
				usage: harness.Usage{
					ContextUsedTokens:   18000,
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
		},
	}
	// Leave AutoRotate nil (defaults to false); PreExpiryWarmCompact defaults to false and must be explicitly enabled.
	defaultSC := &config.SessionContextConfig{
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	tbFailIf(t, defaultSC.IsAutoRotate(), "expected default AutoRotate=false")
	tbFailIf(t, defaultSC.IsPreExpiryWarmCompact(), "expected default PreExpiryWarmCompact=false")
	sc := &config.SessionContextConfig{
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	_, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm := timers.waitArmed(t)
	tbGotEq(t, tm.delay, 225*time.Second, "armed delay = %v, want 225s")

	clockMu.Lock()
	*clock = clock.Add(225 * time.Second)
	clockMu.Unlock()
	tm.fire()

	select {
	case <-compactDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pre-expiry warm compact with default autoRotate=false")
	}
	waitForBotIdleViaEvents(t, h, "coder", evCh, 2, th)
	calls := th.getCalls()
	tbGotEq(t, len(calls), 2, "expected 2 harness calls, got %d")
	tbFailIf(t, calls[1].Prompt != "/compact", "expected 2nd call prompt='/compact', got %q", calls[1].Prompt)
}

func TestPreExpiryWarmCompactQueuePreemptionSkipsStaleCompact(t *testing.T) {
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
				text:     "turn 2 user preemption",
				usage: harness.Usage{
					ContextUsedTokens:   62000,
					ContextWindowTokens: 200000,
					InputTokens:         2000,
					CacheReadTokens:     60000,
					FirstStep:           &harness.StepUsage{InputTokens: 2000, CacheReadTokens: 60000},
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	_ = timers.waitArmed(t)

	// User turn 2 preempts and advances TurnCount from 1 to 2, refreshing the cache.
	clockMu.Lock()
	*clock = clock.Add(60 * time.Second)
	clockMu.Unlock()
	_, err = h.HandleInput(context.Background(), "coder", "turn 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)
	_ = timers.waitArmed(t)

	sess, ok := h.store.Get("coder")
	tbFailIf(t, !ok || sess.TurnCount != 2, "expected TurnCount=2, got ok=%v sess=%+v", ok, sess)
	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()

	// Enqueue a stale pre-expiry warm compact job whose expectedTurnCount was 1 (pre-preemption) with a future deadline.
	clockMu.Lock()
	deadline := clock.Add(240 * time.Second)
	clockMu.Unlock()
	tbFailIf(t, !h.enqueueAutoCompactJob(lane, sess.ID, "claude", 60000, deadline, false, 1), "expected stale job enqueue to succeed")
	waitForBotIdleViaEvents(t, h, "coder", evCh, 2, th)
	// Give the lane worker a moment to finish draining the maintenance job and emit diaglog.
	waitForHubCondition(t, 3*time.Second, func() bool {
		for _, e := range h.DiagLogs().Query(diaglog.QueryFilter{Category: "cache", Limit: 50}).Entries {
			if e.Message == "pre_expiry_warm_skipped" && e.Fields["reason"] == "superseded_by_turn" {
				return true
			}
		}
		return false
	}, "expected pre_expiry_warm_skipped(superseded_by_turn)")
	tbGotEq(t, len(th.getCalls()), 2, "stale pre-expiry warm /compact must not invoke harness, got %d calls")
}

func TestPreExpiryWarmCompactEarlyFireGuardRearmsWhenTTLIncreases(t *testing.T) {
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
					ContextUsedTokens:   64000,
					ContextWindowTokens: 200000,
					InputTokens:         64000,
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm1 := timers.waitArmed(t)
	tbGotEq(t, tm1.delay, 225*time.Second, "initial 5m delay = %v, want 225s")

	// Increase effective TTL to 3600s directly in config without cancelling tm1 to test the early-fire guard.
	h.lanesMu.Lock()
	h.cfg.SessionContext.HarnessDefaultTTLSec = map[string]int{"claude": 3600}
	h.lanesMu.Unlock()

	// Fire tm1 at T+225s: for 3600s TTL, fireAt is T+3480s, so T+225s is early and must re-arm instead of compacting.
	clockMu.Lock()
	*clock = clock.Add(225 * time.Second)
	clockMu.Unlock()
	tm1.fire()

	tm2 := timers.waitArmed(t)
	tbGotEq(t, tm2.delay, 3255*time.Second, "re-armed delay after TTL 300->3600 = %v, want 3255s")
	tbGotEq(t, len(th.getCalls()), 1, "early-fire guard must not execute /compact, got %d calls")

	entries := h.DiagLogs().Query(diaglog.QueryFilter{Category: "cache", Limit: 50}).Entries
	var sawEarlyFire bool
	for _, e := range entries {
		if e.Message == "pre_expiry_warm_skipped" && e.Fields["reason"] == "early_fire_rearmed" && e.Fields["rearmed"] == "true" {
			sawEarlyFire = true
			break
		}
	}
	tbFailIf(t, !sawEarlyFire, "expected pre_expiry_warm_skipped(early_fire_rearmed), got %+v", entries)
}

func TestPreExpiryWarmCompactUpdateBotAndSettingsCancelTimers(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1",
				usage:    harness.Usage{ContextUsedTokens: 60000, ContextWindowTokens: 200000, InputTokens: 60000, OutputTokens: 200},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 2",
				usage:    harness.Usage{ContextUsedTokens: 62000, ContextWindowTokens: 200000, InputTokens: 2000, CacheReadTokens: 60000, OutputTokens: 200},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 3",
				usage:    harness.Usage{ContextUsedTokens: 64000, ContextWindowTokens: 200000, InputTokens: 2000, CacheReadTokens: 62000, OutputTokens: 200},
			},
		},
	}
	sc := &config.SessionContextConfig{
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	// Turn 1 arms tm1; UpdateBot disabling PreExpiryWarmCompact cancels tm1.
	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm1 := timers.waitArmed(t)
	_, err = h.UpdateBot("coder", BotUpdate{SessionContext: &config.SessionContextConfig{PreExpiryWarmCompact: boolPtrAC(false)}})
	tbFailIf(t, err != nil, "UpdateBot disable warm compact failed: %v", err)
	tbFailIf(t, !tm1.isStopped(), "UpdateBot disabling PreExpiryWarmCompact must cancel timer")

	// Re-enable via ClearSessionContext; Turn 2 arms tm2; UpdateBot changing HarnessDefaultTTLSec cancels tm2.
	_, err = h.UpdateBot("coder", BotUpdate{ClearSessionContext: true})
	tbFailIf(t, err != nil, "UpdateBot ClearSessionContext failed: %v", err)
	_, err = h.HandleInput(context.Background(), "coder", "turn 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)
	tm2 := timers.waitArmed(t)
	_, err = h.UpdateBot("coder", BotUpdate{SessionContext: &config.SessionContextConfig{HarnessDefaultTTLSec: map[string]int{"claude": 3600}}})
	tbFailIf(t, err != nil, "UpdateBot TTL change failed: %v", err)
	tbFailIf(t, !tm2.isStopped(), "UpdateBot changing HarnessDefaultTTLSec must cancel timer")

	// Clear bot override; Turn 3 arms tm3; SetSessionContextConfig changing MinRotateTokens cancels tm3.
	_, err = h.UpdateBot("coder", BotUpdate{ClearSessionContext: true})
	tbFailIf(t, err != nil, "UpdateBot ClearSessionContext 2 failed: %v", err)
	_, err = h.HandleInput(context.Background(), "coder", "turn 3", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 3 failed: %v", err)
	tm3 := timers.waitArmed(t)
	err = h.SetSessionContextConfig(&config.SessionContextConfig{MinRotateTokens: 32000})
	tbFailIf(t, err != nil, "SetSessionContextConfig MinRotateTokens failed: %v", err)
	tbFailIf(t, !tm3.isStopped(), "SetSessionContextConfig changing MinRotateTokens must cancel timer")
}

func TestPreExpiryWarmCompactBindingLastCacheTouchAtFallback(t *testing.T) {
	t.Parallel()
	compactDone := make(chan struct{})
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1 reply",
				usage: harness.Usage{
					ContextUsedTokens:   64000,
					ContextWindowTokens: 200000,
					InputTokens:         64000,
					OutputTokens:        200,
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "compacted via binding touchAt",
				usage: harness.Usage{
					ContextUsedTokens:   18000,
					ContextWindowTokens: 200000,
					InputTokens:         1000,
					CacheReadTokens:     63000,
					FirstStep:           &harness.StepUsage{InputTokens: 1000, CacheReadTokens: 63000},
					OutputTokens:        200,
				},
				onRun: func(harness.RunOptions) {
					close(compactDone)
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm := timers.waitArmed(t)

	// Clear sess.LastCacheTouchAt while keeping binding.LastCacheTouchAt intact.
	sess, ok := h.store.Get("coder")
	tbFailIf(t, !ok, "expected active session")
	_, err = h.store.RecordTurnDetail(sess.ID, state.TurnRecordUpdate{ClearCacheTouchAt: true})
	tbFailIf(t, err != nil, "RecordTurn ClearCacheTouchAt failed: %v", err)
	binding, hasBinding, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, "claude")
	tbFailIf(t, err != nil || !hasBinding || binding.LastCacheTouchAt == "", "expected binding.LastCacheTouchAt preserved, got has=%v b=%+v err=%v", hasBinding, binding, err)

	clockMu.Lock()
	*clock = clock.Add(225 * time.Second)
	clockMu.Unlock()
	tm.fire()

	select {
	case <-compactDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for warm compact via binding.LastCacheTouchAt fallback")
	}
	waitForBotIdleViaEvents(t, h, "coder", evCh, 2, th)
	tbGotEq(t, len(th.getCalls()), 2, "expected 2 harness calls, got %d")
	tbFailIf(t, th.getCalls()[1].Prompt != "/compact", "expected /compact call, got %q", th.getCalls()[1].Prompt)
}

func TestCrossModelSwitchClearsStickyLastCacheTTLSec(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1 with 1h cache write",
				usage: harness.Usage{
					ContextUsedTokens:   64000,
					ContextWindowTokens: 200000,
					InputTokens:         2000,
					CacheWriteTokens:    62000,
					CacheWrite1hTokens:  62000,
					OutputTokens:        200,
				},
			},
			{
				provider: "anthropic",
				model:    "claude-haiku-4-5",
				text:     "turn 2 on haiku with 5m cache",
				usage: harness.Usage{
					ContextUsedTokens:   58000,
					ContextWindowTokens: 200000,
					InputTokens:         2000,
					CacheWriteTokens:    56000,
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tm1 := timers.waitArmed(t)
	tbGotEq(t, tm1.delay, 3480*time.Second, "turn 1 1h delay = %v, want 3480s")
	sess1, ok := h.store.Get("coder")
	tbFailIf(t, !ok || sess1.LastCacheTTLSec != 3600, "expected sess.LastCacheTTLSec=3600 after turn 1, got %+v", sess1)

	nextModel := "claude-haiku-4-5"
	_, err = h.UpdateBot("coder", BotUpdate{Model: &nextModel})
	tbFailIf(t, err != nil, "UpdateBot model switch failed: %v", err)

	_, err = h.HandleInput(context.Background(), "coder", "turn 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)
	tm2 := timers.waitArmed(t)
	tbGotEq(t, tm2.delay, 225*time.Second, "turn 2 after model switch must use 5m TTL (225s), not sticky 1h, got %v")

	sess2, ok := h.store.Get("coder")
	tbFailIf(t, !ok || sess2.LastCacheTTLSec != 0, "expected sess.LastCacheTTLSec cleared to 0 after cross-model switch, got %d", sess2.LastCacheTTLSec)
	binding2, hasBinding, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess2.ID, "claude")
	tbFailIf(t, !hasBinding || binding2.LastCacheTTLSec != 0, "expected binding.LastCacheTTLSec cleared to 0 after cross-model switch, got %d", binding2.LastCacheTTLSec)
}

func TestTurnDoesNotOverwriteTargetProviderWithHeuristicInference(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "opencode",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "",
				model:    "claude-sonnet-4",
				text:     "opencode reply without explicit provider",
				usage: harness.Usage{
					ContextUsedTokens:   60000,
					ContextWindowTokens: 200000,
					InputTokens:         60000,
					OutputTokens:        200,
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "opencode", Model: "claude-sonnet-4"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)

	sess, ok := h.store.Get("coder")
	tbFailIf(t, !ok, "expected session")
	tbFailIf(t, sess.Provider != "default", "expected persisted sess.Provider='default' (not heuristic 'anthropic'), got %q", sess.Provider)
	binding, hasBinding, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, "opencode")
	tbFailIf(t, !hasBinding || binding.LastProvider != "default", "expected binding.LastProvider='default', got %q", binding.LastProvider)
}

func TestSetSessionContextConfigSingleFieldPreservesOtherFields(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{kind: "claude", nativeAutoCompact: true}
	initSC := &config.SessionContextConfig{
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      28000,
		FallbackTTLSec:       600,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, initSC)

	// Single-field patch toggling PreExpiryWarmCompact must preserve AutoRotate, MinRotateTokens, FallbackTTLSec.
	err := h.SetSessionContextConfig(&config.SessionContextConfig{PreExpiryWarmCompact: boolPtrAC(false)})
	tbFailIf(t, err != nil, "single-field PreExpiryWarmCompact patch failed: %v", err)
	got := h.SessionContextConfig()
	tbFailIf(t, got.IsPreExpiryWarmCompact(), "expected PreExpiryWarmCompact=false")
	tbFailIf(t, !got.IsAutoRotate(), "expected AutoRotate=true preserved")
	tbGotEq(t, got.EffectiveMinRotateTokens(), 28000, "expected MinRotateTokens=28000 preserved, got %d")
	tbGotEq(t, got.EffectiveFallbackTTLSec(), 600, "expected FallbackTTLSec=600 preserved, got %d")

	// Single-field patch updating MinRotateTokens must preserve PreExpiryWarmCompact=false and AutoRotate=true.
	err = h.SetSessionContextConfig(&config.SessionContextConfig{MinRotateTokens: 32000})
	tbFailIf(t, err != nil, "single-field MinRotateTokens patch failed: %v", err)
	got2 := h.SessionContextConfig()
	tbFailIf(t, got2.IsPreExpiryWarmCompact(), "expected PreExpiryWarmCompact=false preserved")
	tbFailIf(t, !got2.IsAutoRotate(), "expected AutoRotate=true preserved")
	tbGotEq(t, got2.EffectiveMinRotateTokens(), 32000, "expected MinRotateTokens=32000, got %d")
}
