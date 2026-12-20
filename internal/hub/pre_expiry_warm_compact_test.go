package hub

import (
	"bot-hub/internal/config"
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
		t.Fatal("timed out waiting for timer to arm")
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

func TestPreExpiryWarmCompactIsRetiredNoOp(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1",
				usage: harness.Usage{
					ContextUsedTokens:   64000,
					ContextWindowTokens: 200000,
					InputTokens:         2000,
					CacheWriteTokens:    62000,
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
	tbGotEq(t, timers.count(), 0, "retired pre_expiry_warm_compact must not arm timers, got %d")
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
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)

	_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	sess1, ok := h.store.Get("coder")
	tbFailIf(t, !ok || sess1.LastCacheTTLSec != 3600, "expected sess.LastCacheTTLSec=3600 after turn 1, got %+v", sess1)

	nextModel := "claude-haiku-4-5"
	_, err = h.UpdateBot("coder", BotUpdate{Model: &nextModel})
	tbFailIf(t, err != nil, "UpdateBot model switch failed: %v", err)

	_, err = h.HandleInput(context.Background(), "coder", "turn 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)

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
		MinRotateTokens: 24000,
		FallbackTTLSec:  300,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "opencode", Model: "claude-sonnet-4"}}, sc)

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
