package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type cacheTestTurnSpec struct {
	provider, model, text string
	usage                 harness.Usage
	sessionID             string
	err                   error
	onRun                 func(opts harness.RunOptions)
}
type cacheTestHarness struct {
	kind              string
	noCompact         bool
	nativeAutoCompact bool
	mu                sync.Mutex
	calls             []harness.RunOptions
	nextSpecs         []cacheTestTurnSpec
	defaultSpec       func(callIdx int, opts harness.RunOptions) cacheTestTurnSpec
	cleanedIDs        []string
	sessionSeq        atomic.Int64
}

func (c *cacheTestHarness) Kind() string          { return c.kind }
func (c *cacheTestHarness) Label() string         { return c.kind }
func (c *cacheTestHarness) SupportsCompact() bool { return !c.noCompact }
func (c *cacheTestHarness) HandlesNativeAutoCompact(opts harness.RunOptions) bool {
	return c.nativeAutoCompact && harness.EffectiveAutoCompactThresholdTokens(opts) > 0
}
func (c *cacheTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *cacheTestHarness) Close()                                   {}
func (c *cacheTestHarness) CleanupSession(_ context.Context, id string) error {
	c.mu.Lock()
	c.cleanedIDs = append(c.cleanedIDs, id)
	c.mu.Unlock()
	return nil
}
func (c *cacheTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	c.mu.Lock()
	idx := len(c.calls)
	c.calls = append(c.calls, opts)
	var spec cacheTestTurnSpec
	if len(c.nextSpecs) > 0 {
		spec, c.nextSpecs = c.nextSpecs[0], c.nextSpecs[1:]
	} else if c.defaultSpec != nil {
		spec = c.defaultSpec(idx, opts)
	}
	c.mu.Unlock()
	if spec.onRun != nil {
		spec.onRun(opts)
	}
	if spec.err != nil {
		return nil, spec.err
	}
	sid := spec.sessionID
	if sid = cmp.Or(sid, opts.SessionID); sid == "" {
		sid = fmt.Sprintf("rt_%d", c.sessionSeq.Add(1))
	}
	txt := spec.text
	txt = cmp.Or(txt, "ok")
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Provider: spec.provider, Model: spec.model, Text: txt, Usage: spec.usage}, nil
}
func (c *cacheTestHarness) getCalls() []harness.RunOptions {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]harness.RunOptions(nil), c.calls...)
}
func (c *cacheTestHarness) getCleaned() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.cleanedIDs...)
}
func newCacheTestHub(t *testing.T, harnessImpl harness.Harness, bots []config.BotConfig, sc *config.SessionContextConfig) (*Hub, *time.Time, *sync.Mutex) {
	t.Helper()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "pebble.db")))(t, "new store: %v"), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t, "new message store: %v"), harness.NewRegistry()
	reg.Register(harnessImpl)
	for i := range bots {
		if bots[i].Workspace == "" {
			bots[i].Workspace = filepath.Join(tmp, "workspaces", bots[i].ID)
		}
		if bots[i].Harness == "" {
			bots[i].Harness = harnessImpl.Kind()
		}
	}
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "pebble.db"), MessagesDir: filepath.Join(tmp, "messages"), SessionContext: sc, Bots: bots}
	h := New(cfg, store, msgStore, reg)
	var clockMu sync.Mutex
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	})
	t.Cleanup(func() { h.Close() })
	return h, &now, &clockMu
}
func TestCacheAwareAutoRotationAndRollingSeed(t *testing.T) {
	t.Parallel()
	mock, autoOn := &cacheTestHarness{kind: "claude", nextSpecs: []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", text: "First reply with architectural plan.", usage: harness.Usage{InputTokens: 30000, OutputTokens: 200, CacheWriteTokens: 28000}}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "Second reply while cache is hot.", usage: harness.Usage{InputTokens: 500, OutputTokens: 150, CacheReadTokens: 58500}}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "Third reply in freshly rotated session.", usage: harness.Usage{InputTokens: 2500, OutputTokens: 100, CacheWriteTokens: 2000}}}}, true
	h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
	target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-5", "claude-sonnet-4-5")
	tbMust(t, h.store.UpsertCacheWindowProfile(state.CacheWindowProfile{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Status: cachewindow.StatusProbed, LowerBoundSec: 240, UpperBoundSec: 360, EstimatedTTLSec: 300, Confidence: 0.9, SampleCount: 6}))
	tbMustf(t, tbDrop1(h.Send(context.Background(), "coder", "Draft the caching design", SendOptions{Source: "web"})), "turn 1: %v")
	sess1, ok := h.store.Get("coder")
	tbFailNowIf(t, !ok, "expected active session after turn 1")
	tbFailIf(t, sess1.LastContextTokens != 58000 || sess1.Provider != "anthropic", "unexpected session1 telemetry: ctx=%d provider=%q", sess1.LastContextTokens, sess1.Provider)
	clockMu.Lock()
	baseTime := *clock
	*clock = baseTime.Add(60 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess1.ID, baseTime)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "coder", "Add unit test plan", SendOptions{Source: "web"})), "turn 2: %v")
	sess2, ok := h.store.Get("coder")
	if !ok || sess2.ID != sess1.ID {
		t.Fatalf("expected hot cache to keep session %s, got %s", sess1.ID, sess2.ID)
	}
	tbMust(t, tbDrop1(h.store.RecordRoutineRun(state.RoutineRun{ID: "run_keep_me", BotID: "coder", RoutineID: "ci-watch", RoutineName: "CI Watch", Status: "ok", Delivery: "receipt", Output: "All checks green.", FinishedAt: baseTime.Add(90 * time.Second).Format(time.RFC3339)})))
	clockMu.Lock()
	touch2 := *clock
	*clock = touch2.Add(420 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess2.ID, touch2)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "coder", "Proceed with implementation", SendOptions{Source: "web"})), "turn 3: %v")
	sess3, ok := h.store.Get("coder")
	tbFailNowIf(t, !ok, "expected active session after turn 3")
	tbFailIf(t, sess3.ID == sess1.ID, "expected cache expiration to rotate to a new session, stayed on %s", sess1.ID)
	archived, ok := h.store.GetSessionByID(sess1.ID)
	tbFailIf(t, !ok || archived.Status != "cache_rotated", "expected archived session status=cache_rotated, got %+v", archived)
	msgs := tbVal(h.store.ListMessages("coder", 50))(t)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "system" && strings.Contains(strings.ToLower(m.Text), "session reset"), "unexpected noisy system reset message: %+v", m)
	}
	calls := mock.getCalls()
	tbFailIf(t, len(calls) != 3, "expected 3 harness calls, got %d", len(calls))
	tbFailIf(t, calls[1].SessionID == "", "expected turn 2 to resume runtime session")
	tbFailIf(t, calls[2].SessionID != "", "expected turn 3 to start fresh runtime session, got %q", calls[2].SessionID)
	p3 := calls[2].Prompt
	for _, want := range []string{"Draft the caching design", "First reply with architectural plan.", "Add unit test plan", "Second reply while cache is hot.", "search_history", "recall_session", "All checks green.", "Proceed with implementation"} {
		tbFailIf(t, !strings.Contains(p3, want), "expected turn 3 prompt to contain %q, got:\n%s", want, p3)
	}
	tbFailIf(t, strings.Count(p3, "Proceed with implementation") != 1, "expected current prompt to appear exactly once (not duplicated in seed window), got:\n%s", p3)
}
func TestCacheRotationSkippedWhenSmallContextOrDisabled(t *testing.T) {
	t.Parallel()
	autoOff := false
	mock := &cacheTestHarness{
		kind: "claude",
		defaultSpec: func(_ int, _ harness.RunOptions) cacheTestTurnSpec {
			return cacheTestTurnSpec{provider: "anthropic", model: "claude-sonnet-4-5", text: "ok", usage: harness.Usage{InputTokens: 4000, OutputTokens: 50}}
		},
	}
	autoOn := true
	h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "small", Name: "Small", Harness: "claude", Model: "claude-sonnet-4-5"}, {ID: "disabled", Name: "Disabled", Harness: "claude", Model: "claude-sonnet-4-5", SessionContext: &config.SessionContextConfig{AutoRotate: &autoOff}}}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
	tbMust(t, tbDrop1(h.Send(context.Background(), "small", "hi", SendOptions{Source: "web"})))
	s1, _ := h.store.Get("small")
	clockMu.Lock()
	base := *clock
	*clock = base.Add(1 * time.Hour)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, s1.ID, base)
	tbMust(t, tbDrop1(h.Send(context.Background(), "small", "still small", SendOptions{Source: "web"})))
	s2, _ := h.store.Get("small")
	tbFailIf(t, s2.ID != s1.ID, "expected small context not to rotate, got %s -> %s", s1.ID, s2.ID)
	mock.mu.Lock()
	mock.nextSpecs = []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", usage: harness.Usage{InputTokens: 50000}}, {provider: "anthropic", model: "claude-sonnet-4-5", usage: harness.Usage{InputTokens: 50000}}}
	mock.mu.Unlock()
	tbMust(t, tbDrop1(h.Send(context.Background(), "disabled", "big 1", SendOptions{Source: "web"})))
	d1, _ := h.store.Get("disabled")
	clockMu.Lock()
	t1 := *clock
	*clock = t1.Add(2 * time.Hour)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, d1.ID, t1)
	tbMust(t, tbDrop1(h.Send(context.Background(), "disabled", "big 2", SendOptions{Source: "web"})))
	d2, _ := h.store.Get("disabled")
	tbFailIf(t, d2.ID != d1.ID, "expected autoRotate=false not to rotate, got %s -> %s", d1.ID, d2.ID)
}
func TestPassiveCacheLearningUpdatesProfile(t *testing.T) {
	t.Parallel()
	mock, autoOff, showOn := &cacheTestHarness{kind: "pi", nextSpecs: []cacheTestTurnSpec{{provider: "openrouter", model: "anthropic/claude-sonnet-4-5", text: "warm", usage: harness.Usage{InputTokens: 8000, CacheWriteTokens: 8000}}, {provider: "openrouter", model: "anthropic/claude-sonnet-4-5", text: "hit at 120s", usage: harness.Usage{InputTokens: 500, CacheReadTokens: 14000}}, {provider: "openrouter", model: "anthropic/claude-sonnet-4-5", text: "miss at 400s", usage: harness.Usage{InputTokens: 15000, CacheReadTokens: 0, CacheWriteTokens: 15000}}, {provider: "openrouter", model: "anthropic/claude-sonnet-4-5", text: "session 2 warm", usage: harness.Usage{InputTokens: 8000, CacheWriteTokens: 8000}}, {provider: "openrouter", model: "anthropic/claude-sonnet-4-5", text: "session 2 miss at 400s", usage: harness.Usage{InputTokens: 15000, CacheReadTokens: 0, CacheWriteTokens: 15000}}}}, false, true
	h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "pi-bot", Name: "Pi Bot", Harness: "pi", Model: "openrouter/anthropic/claude-sonnet-4-5"}}, &config.SessionContextConfig{AutoRotate: &autoOff, ShowContextStats: &showOn})
	tbMust(t, tbDrop1(h.Send(context.Background(), "pi-bot", "turn 1", SendOptions{Source: "web"})))
	sess, _ := h.store.Get("pi-bot")
	clockMu.Lock()
	t0 := *clock
	*clock = t0.Add(120 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess.ID, t0)
	tbMust(t, tbDrop1(h.Send(context.Background(), "pi-bot", "turn 2", SendOptions{Source: "web"})))
	clockMu.Lock()
	t1 := *clock
	*clock = t1.Add(400 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess.ID, t1)
	tbMust(t, tbDrop1(h.Send(context.Background(), "pi-bot", "turn 3", SendOptions{Source: "web"})))
	target := cachewindow.NormalizeTarget("pi", "openrouter", "anthropic/claude-sonnet-4-5", "openrouter/anthropic/claude-sonnet-4-5")
	prof, found, err := h.store.GetCacheWindowProfile(target.Key())
	if err != nil || !found {
		t.Fatalf("expected learned profile for %s, found=%v err=%v", target.Key(), found, err)
	}
	tbFailIf(t, prof.Status != cachewindow.StatusLearning, "expected status=learning, got %q", prof.Status)
	tbFailIf(t, prof.LowerBoundSec != 120 || prof.UpperBoundSec != 0 || prof.SampleCount != 2, "single-session miss should hold UpperBoundSec=0 due to anti-noise: %+v", prof)
	if _, archived, _ := h.store.ArchiveSessionByID(sess.ID, "reset", "", ""); !archived {
		t.Fatalf("expected session archive")
	}
	tbMust(t, tbDrop1(h.Send(context.Background(), "pi-bot", "session 2 turn 1", SendOptions{Source: "web"})))
	sess2, _ := h.store.Get("pi-bot")
	clockMu.Lock()
	t2 := *clock
	*clock = t2.Add(400 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess2.ID, t2)
	tbMust(t, tbDrop1(h.Send(context.Background(), "pi-bot", "session 2 turn 2", SendOptions{Source: "web"})))
	prof, found, err = h.store.GetCacheWindowProfile(target.Key())
	tbFailIf(t, err != nil || !found, "expected learned profile after 2nd session, found=%v err=%v", found, err)
	tbFailIf(t, prof.LowerBoundSec != 120 || prof.UpperBoundSec != 400 || prof.SampleCount != 3, "expected UpperBoundSec=400 after 2 distinct sessions missed: %+v", prof)
}
func TestManualCacheProbeLifecycleCancelAndUnsupported(t *testing.T) {
	t.Parallel()
	var probeTurnCount atomic.Int32
	mock := &cacheTestHarness{
		kind: "opencode",
		defaultSpec: func(_ int, opts harness.RunOptions) cacheTestTurnSpec {
			probeTurnCount.Add(1)
			tbErrIf(t, !opts.NoPool, "expected probe turn to set NoPool=true")
			tbErrIf(t, opts.PermissionMode != config.PermissionModePlan, "expected probe turn permissionMode=plan, got %q", opts.PermissionMode)
			if opts.SessionID == "" {
				return cacheTestTurnSpec{provider: "anthropic", model: "claude-sonnet-4-5", usage: harness.Usage{InputTokens: 3200, CacheWriteTokens: 3000}}
			}
			return cacheTestTurnSpec{provider: "anthropic", model: "claude-sonnet-4-5", usage: harness.Usage{InputTokens: 400, CacheReadTokens: 3000}}
		},
	}
	h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "assistant", Name: "Assistant", Harness: "opencode", Model: "anthropic/claude-sonnet-4-5", Env: map[string]string{"CUSTOM_TOKEN": "secret"}}}, nil)
	time.Sleep(20 * time.Millisecond)
	if probeTurnCount.Load() != 0 {
		t.Fatalf("expected zero auto-probe turns on hub startup, got %d", probeTurnCount.Load())
	}
	cw, err := h.ListCacheWindows()
	tbMust(t, err)
	if len(cw.ActiveProbes) != 0 {
		t.Fatalf("expected 0 active probes on startup, got %d", len(cw.ActiveProbes))
	}
	var delayMu sync.Mutex
	var lastDelaySec int
	h.cacheProber.SleepFunc = func(ctx context.Context, d time.Duration) error {
		delayMu.Lock()
		lastDelaySec = int(d.Seconds())
		delayMu.Unlock()
		return ctx.Err()
	}
	h.probeOptsOverride = func() cachewindow.ProbeOptions {
		flake := false
		return cachewindow.ProbeOptions{SmokeDelaySec: 15, AnchorsSec: []int{120, 360}, MaxBinarySteps: 3, StepAlignSec: 15, MinBracketSec: 30, EnableFlakeGuard: &flake, ForceDeterministic: true}
	}
	sessionDelays := map[string]int{}
	var sdMu sync.Mutex
	mock.mu.Lock()
	mock.defaultSpec = func(_ int, opts harness.RunOptions) cacheTestTurnSpec {
		tbErrIf(t, opts.Bot.Model == "anthropic/claude-sonnet-4-5" && opts.Bot.Env["CUSTOM_TOKEN"] != "secret", "expected bot env to be copied into probe runner")
		if opts.SessionID == "" {
			sid := fmt.Sprintf("probe_s_%d", mock.sessionSeq.Add(1))
			return cacheTestTurnSpec{sessionID: sid, provider: "anthropic", model: "claude-sonnet-4-5", usage: harness.Usage{InputTokens: 3200, CacheWriteTokens: 3000}}
		}
		sdMu.Lock()
		d := sessionDelays[opts.SessionID]
		sdMu.Unlock()
		if d == 0 {
			delayMu.Lock()
			d = lastDelaySec
			delayMu.Unlock()
		}
		if d <= 240 {
			return cacheTestTurnSpec{sessionID: opts.SessionID, provider: "anthropic", model: "claude-sonnet-4-5", usage: harness.Usage{InputTokens: 300, CacheReadTokens: 3000}}
		}
		return cacheTestTurnSpec{sessionID: opts.SessionID, provider: "anthropic", model: "claude-sonnet-4-5", usage: harness.Usage{InputTokens: 3300, CacheReadTokens: 0, CacheWriteTokens: 3000}}
	}
	mock.mu.Unlock()
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	job, err := h.StartCacheWindowProbe(StartCacheProbeRequest{BotID: "assistant"})
	tbFailIf(t, err != nil, "StartCacheWindowProbe: %v", err)
	tbFailIf(t, job.ProfileKey != "opencode::anthropic::claude-sonnet-4-5", "unexpected profileKey %q", job.ProfileKey)
	deadline := time.After(5 * time.Second)
	var terminalJob *CacheProbeJob
	for terminalJob == nil {
		select {
		case ev := <-evCh:
			if ev.Type == "cache_probe_updated" {
				if j, ok := ev.Payload.(CacheProbeJob); ok && isTerminalProbePhase(j.Phase) {
					cp := j
					terminalJob = &cp
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for probe completion SSE event")
		}
	}
	tbFailIf(t, terminalJob.Phase != "done", "expected terminal phase=done, got %+v", terminalJob)
	tbFailIf(t, len(mock.getCleaned()) == 0, "expected SessionCleaner.CleanupSession to be called for probe sessions")
	cw, err = h.ListCacheWindows()
	tbMust(t, err)
	if len(cw.ActiveProbes) != 0 {
		t.Fatalf("expected 0 active probes after completion, got %d", len(cw.ActiveProbes))
	}
	if len(cw.Profiles) != 1 || cw.Profiles[0].Status != cachewindow.StatusProbed {
		t.Fatalf("expected 1 probed profile, got %+v", cw.Profiles)
	}
	unsup := &cacheTestHarness{
		kind: "customcli",
		defaultSpec: func(_ int, _ harness.RunOptions) cacheTestTurnSpec {
			return cacheTestTurnSpec{usage: harness.Usage{InputTokens: 3000, CacheReadTokens: 0, CacheWriteTokens: 0}}
		},
	}
	h.registry.Register(unsup)
	job2, err := h.StartCacheWindowProbe(StartCacheProbeRequest{Harness: "customcli", Model: "no-cache-model"})
	tbFailIf(t, err != nil, "start unsupported probe: %v", err)
	deadline = time.After(5 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "cache_probe_updated" {
				if j, ok := ev.Payload.(CacheProbeJob); ok && j.ProfileKey == job2.ProfileKey && isTerminalProbePhase(j.Phase) {
					goto unsupDone
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for unsupported probe completion")
		}
	}
unsupDone:
	prof2, ok, err := h.store.GetCacheWindowProfile(job2.ProfileKey)
	tbFailIf(t, err != nil || !ok || prof2.Status != cachewindow.StatusUnsupported, "expected unsupported profile persisted, ok=%v err=%v prof=%+v", ok, err, prof2)
	blockStarted := make(chan struct{}, 1)
	h.cacheProber.SleepFunc = func(ctx context.Context, _ time.Duration) error {
		select {
		case blockStarted <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	job3 := tbVal(h.StartCacheWindowProbe(StartCacheProbeRequest{Harness: "opencode", Model: "openai/gpt-5"}))(t, "start cancellable probe: %v")
	select {
	case <-blockStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("probe never entered sleep")
	}
	tbFailNowIf(t, !h.CancelCacheWindowProbe(job3.ProfileKey), "expected CancelCacheWindowProbe to return true")
	deadline = time.After(5 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "cache_probe_updated" {
				if j, ok := ev.Payload.(CacheProbeJob); ok && j.ProfileKey == job3.ProfileKey && j.Phase == "cancelled" {
					goto cancelDone
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for cancelled probe event")
		}
	}
cancelDone:
	tbMustf(t, h.DeleteCacheWindowProfile(job.ProfileKey), "DeleteCacheWindowProfile: %v")
	if _, found, _ := h.store.GetCacheWindowProfile(job.ProfileKey); found {
		t.Fatal("expected deleted profile to be removed from store")
	}
}
func setSessionTouchAt(t *testing.T, store *state.Store, sessionID string, ts time.Time) {
	t.Helper()
	tbMust(t, store.DB().QueryRow(`SELECT 1`).Scan(new(int)))
	tbMustf(t, tbDrop1(store.DB().Exec(`UPDATE sessions SET last_cache_touch_at = ? WHERE id = ?`, ts.UTC().Format(time.RFC3339), sessionID)), "update last_cache_touch_at: %v")
}
func TestMultiStepToolCallPreventsFalseHitAndTracksTrueContext(t *testing.T) {
	t.Parallel()
	var turn2Usage harness.Usage
	turn2Usage.RecordStep(500, 100, 0, 20000)
	turn2Usage.RecordStep(200, 100, 20600, 1000)
	turn2Usage.RecordStep(200, 100, 21800, 1000)
	turn2Usage.RecordStep(200, 100, 23000, 1000)
	turn2Usage.RecordStep(200, 150, 24200, 600)
	turn3Usage := harness.Usage{InputTokens: 4000, CacheReadTokens: 80000, AggregatedOnly: true}
	mock, autoOff, showOn := &cacheTestHarness{kind: "claude", nextSpecs: []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", text: "turn 1 reply", usage: harness.Usage{InputTokens: 500, OutputTokens: 100, CacheWriteTokens: 19500}}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "turn 2 multi-step reply", usage: turn2Usage}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "turn 3 aggregated reply", usage: turn3Usage}}}, false, true
	h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, &config.SessionContextConfig{AutoRotate: &autoOff, ShowContextStats: &showOn})
	tbMust(t, tbDrop1(h.Send(context.Background(), "coder", "step 1 prompt", SendOptions{Source: "web"})))
	sess1, _ := h.store.Get("coder")
	clockMu.Lock()
	t0 := *clock
	*clock = t0.Add(400 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess1.ID, t0)
	tbMust(t, tbDrop1(h.Send(context.Background(), "coder", "run 5 tool calls", SendOptions{Source: "web"})))
	sess2, _ := h.store.Get("coder")
	if sess2.LastContextTokens != 25000 {
		t.Fatalf("expected LastContextTokens = 25000 (Step 5 single-step size), got %d (cumulative would be %d)", sess2.LastContextTokens, turn2Usage.TotalInputTokens())
	}
	target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-5", "claude-sonnet-4-5")
	obs := tbVal(h.store.ListCacheWindowObservations(target.Key(), 10))(t)
	tbFailIf(t, len(obs) != 1 || obs[0].Hit, "expected exactly 1 MISS passive observation (no false HIT contamination!), got %+v", obs)
	msgs := tbVal(h.store.ListMessages("coder", 20))(t)
	var turn2Msg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Text == "turn 2 multi-step reply" {
			turn2Msg = &msgs[i]
		}
	}
	tbFailIf(t, turn2Msg == nil || turn2Msg.ContextTokens != 25000 || turn2Msg.CacheHitRate == nil || *turn2Msg.CacheHitRate != 0.0, "expected turn 2 assistant message contextTokens=25000 cacheHitRate=0.0, got %+v", turn2Msg)
	clockMu.Lock()
	t1 := *clock
	*clock = t1.Add(100 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess2.ID, t1)
	tbMust(t, tbDrop1(h.Send(context.Background(), "coder", "aggregated tool turn", SendOptions{Source: "web"})))
	obsAfter := tbVal(h.store.ListCacheWindowObservations(target.Key(), 10))(t)
	tbFailIf(t, len(obsAfter) != 1, "expected AggregatedOnly turn to skip passive learning (still 1 obs), got %d: %+v", len(obsAfter), obsAfter)
	msgs, _ = h.store.ListMessages("coder", 20)
	var turn3Msg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Text == "turn 3 aggregated reply" {
			turn3Msg = &msgs[i]
		}
	}
	tbFailIf(t, turn3Msg == nil || turn3Msg.CacheHitRate != nil, "expected AggregatedOnly turn message to have nil CacheHitRate, got %+v", turn3Msg)
}
func TestEstimateSeedTokensColdStartOverheadAndRotationDividerBackfill(t *testing.T) {
	t.Parallel()
	mock, autoOn := &cacheTestHarness{kind: "claude", nextSpecs: []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", text: "initial big analysis", usage: harness.Usage{InputTokens: 4000, OutputTokens: 200, CacheWriteTokens: 46000}}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "fresh rotated turn 1", usage: harness.Usage{InputTokens: 1500, OutputTokens: 100, CacheWriteTokens: 12000}}}}, true
	h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
	sc := &config.SessionContextConfig{}
	estPi, _, _, memPi := h.estimateSeedTokens(config.BotConfig{ID: "coder", Harness: "pi"}, sc, strings.Repeat("m", 900), "", "", "", nil, nil)
	tbFailIf(t, memPi != 900 || estPi != 7500+250, "pi estimateSeedTokens = (%d, mem=%d), want (7750, 900)", estPi, memPi)
	estClaude, _, _, _ := h.estimateSeedTokens(config.BotConfig{ID: "coder", Harness: "claude"}, sc, strings.Repeat("m", 900), "", "", "", nil, nil)
	tbFailIf(t, estClaude != 18000+250, "claude estimateSeedTokens = %d, want 18250", estClaude)
	estOther, _, _, _ := h.estimateSeedTokens(config.BotConfig{ID: "coder", Harness: "custom"}, sc, "", "", "", "", nil, nil)
	tbFailIf(t, estOther != 10000, "default estimateSeedTokens = %d, want 10000", estOther)
	target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-5", "claude-sonnet-4-5")
	tbMust(t, h.store.UpsertCacheWindowProfile(state.CacheWindowProfile{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Status: cachewindow.StatusProbed, LowerBoundSec: 270, UpperBoundSec: 330, EstimatedTTLSec: 300, Confidence: 0.95, SampleCount: 6}))
	tbMust(t, tbDrop1(h.Send(context.Background(), "coder", "analyze system", SendOptions{Source: "web"})))
	sts, err := h.Status("coder")
	tbFailIf(t, err != nil || len(sts) != 1 || sts[0].Session == nil || sts[0].Session.EffectiveTTLSec != 300, "expected Session.EffectiveTTLSec=300 in Status, got %+v err=%v", sts, err)
	sess1 := sts[0].Session
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	clockMu.Lock()
	t0 := *clock
	*clock = t0.Add(500 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, sess1.ID, t0)
	tbMust(t, tbDrop1(h.Send(context.Background(), "coder", "continue after break", SendOptions{Source: "web"})))
	var gotDividerUpdated *state.ChatMessage
	drain := true
	for drain {
		select {
		case ev := <-evCh:
			if ev.Type == "message_updated" {
				if msg, ok := ev.Payload.(state.ChatMessage); ok && msg.Role == "context_rotation" {
					cp := msg
					gotDividerUpdated = &cp
				}
			}
		default:
			drain = false
		}
	}
	tbFailIf(t, gotDividerUpdated == nil || gotDividerUpdated.Rotation == nil, "expected message_updated SSE event for context_rotation divider backfill")
	tbFailIf(t, gotDividerUpdated.Rotation.PrevContextTokens != 50000 || gotDividerUpdated.Rotation.ActualFirstTurnContextTokens != 13500 || gotDividerUpdated.Rotation.SavedTokens != 36500, "unexpected backfilled divider rotation: %+v", gotDividerUpdated.Rotation)
	stats := tbVal(h.ContextStats("coder", 30, 10))(t)
	tbFailIf(t, stats.RotationCount != 1 || stats.CompletedRotationCount != 1 || stats.TotalSavedTokens != 36500 || stats.AvgFirstTurnContextTokens != 13500, "unexpected Hub.ContextStats: %+v", stats)
}
func TestManualRotationFirstTurnBackfillAndStatsIsolation(t *testing.T) {
	calls := 0
	mock := &cacheTestHarness{
		kind: "claude",
		defaultSpec: func(callIdx int, opts harness.RunOptions) cacheTestTurnSpec {
			calls++
			if calls == 1 {
				return cacheTestTurnSpec{
					provider: "anthropic",
					model:    "claude-sonnet-4-5",
					text:     "first session reply",
					usage:    harness.Usage{InputTokens: 50000, OutputTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0},
				}
			}
			return cacheTestTurnSpec{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "new session reply",
				usage:    harness.Usage{InputTokens: 18500, OutputTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0},
			}
		},
	}
	h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, &config.SessionContextConfig{FallbackTTLSec: 300})
	tbMust(t, tbDrop1(h.Send(context.Background(), "coder", "initial turn", SendOptions{Source: "web"})))
	stsBefore, err := h.Status("coder")
	tbFailIf(t, err != nil || len(stsBefore) != 1 || stsBefore[0].Session == nil, "expected active session before /new: %+v err=%v", stsBefore, err)
	oldSessionID := stsBefore[0].Session.ID

	res, err := h.HandleInput(context.Background(), "coder", "/new", SendOptions{Source: "web"})
	tbMustf(t, err, "/new failed: %v")
	tbFailIf(t, res == nil || !strings.Contains(res.Text, oldSessionID), "unexpected /new result: %+v", res)

	msgsBefore := tbVal(h.Messages("coder", 20))(t)
	var rotBefore *state.ChatMessage
	for i := range msgsBefore {
		if msgsBefore[i].Role == "context_rotation" {
			cp := msgsBefore[i]
			rotBefore = &cp
		}
	}
	tbFailIf(t, rotBefore == nil || rotBefore.Rotation == nil, "expected manual context_rotation divider right after /new")
	tbFailIf(t, rotBefore.Rotation.Reason != "manual" || rotBefore.Rotation.PrevContextTokens != 50000 || rotBefore.Rotation.ActualFirstTurnContextTokens != 0 || rotBefore.Rotation.SavedTokens != 0 || rotBefore.Rotation.CompletedAt != "", "unexpected pending manual rotation: %+v", rotBefore.Rotation)

	statsBefore := tbVal(h.ContextStats("coder", 30, 10))(t)
	tbFailIf(t, statsBefore.CompletedRotationCount != 0 || statsBefore.TotalSavedTokens != 0 || statsBefore.NegativeSavingsCount != 0, "manual rotation must not skew stats before first turn: %+v", statsBefore)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	tbMust(t, tbDrop1(h.Send(context.Background(), "coder", "hello new session", SendOptions{Source: "web"})))

	var gotDividerUpdated *state.ChatMessage
	drain := true
	for drain {
		select {
		case ev := <-evCh:
			if ev.Type == "message_updated" {
				if msg, ok := ev.Payload.(state.ChatMessage); ok && msg.Role == "context_rotation" && msg.ID == rotBefore.ID {
					cp := msg
					gotDividerUpdated = &cp
				}
			}
		default:
			drain = false
		}
	}
	tbFailIf(t, gotDividerUpdated == nil || gotDividerUpdated.Rotation == nil, "expected message_updated SSE event for manual context_rotation backfill")
	tbFailIf(t, gotDividerUpdated.Rotation.ActualFirstTurnContextTokens != 18500 || gotDividerUpdated.Rotation.SavedTokens != 0 || gotDividerUpdated.Rotation.CompletedAt != "", "unexpected SSE backfilled manual rotation: %+v", gotDividerUpdated.Rotation)

	stsAfter, err := h.Status("coder")
	tbFailIf(t, err != nil || len(stsAfter) != 1 || stsAfter[0].Session == nil, "expected active session after first turn: %+v err=%v", stsAfter, err)
	newSessionID := stsAfter[0].Session.ID
	tbFailIf(t, newSessionID == "" || newSessionID == oldSessionID, "expected new session id after /new, got old=%s new=%s", oldSessionID, newSessionID)

	msgsAfter := tbVal(h.Messages("coder", 20))(t)
	var rotAfter *state.ChatMessage
	for i := range msgsAfter {
		if msgsAfter[i].ID == rotBefore.ID {
			cp := msgsAfter[i]
			rotAfter = &cp
		}
	}
	tbFailIf(t, rotAfter == nil || rotAfter.Rotation == nil || rotAfter.Rotation.ActualFirstTurnContextTokens != 18500 || rotAfter.Rotation.NewSessionID != newSessionID || rotAfter.Rotation.SavedTokens != 0 || rotAfter.Rotation.CompletedAt != "", "unexpected persisted backfilled manual divider: %+v", rotAfter)

	statsAfter := tbVal(h.ContextStats("coder", 30, 10))(t)
	tbFailIf(t, statsAfter.CompletedRotationCount != 0 || statsAfter.TotalSavedTokens != 0 || statsAfter.NegativeSavingsCount != 0, "manual rotation backfill must not skew auto_compact/aggregate savings stats: %+v", statsAfter)
	tbFailIf(t, len(statsAfter.RecentRotations) != 1 || statsAfter.RecentRotations[0].ActualFirstTurnContextTokens != 18500 || statsAfter.RecentRotations[0].NewSessionID != newSessionID, "expected recent context_rotations row backfilled: %+v", statsAfter.RecentRotations)
}
func TestAuditFixesZeroHiddenFlushNoDoubleSeedModelSwitchAndProbeGuards(t *testing.T) {
	t.Run("cache_rotate_does_not_fire_hidden_memory_flush_without_dream_model", func(t *testing.T) {
		mock := &cacheTestHarness{
			kind: "pi",
			defaultSpec: func(callIdx int, opts harness.RunOptions) cacheTestTurnSpec {
				return cacheTestTurnSpec{provider: "anthropic", model: "claude-sonnet-4-5", text: fmt.Sprintf("reply %d", callIdx), usage: harness.Usage{InputTokens: 45000, OutputTokens: 100, CacheWriteTokens: 10000}}
			},
		}
		autoOn := true
		h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "b1", Name: "B1", Harness: "pi", Model: "anthropic/claude-sonnet-4-5"}}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
		target := cachewindow.NormalizeTarget("pi", "anthropic", "claude-sonnet-4-5", "anthropic/claude-sonnet-4-5")
		_ = h.store.UpsertCacheWindowProfile(state.CacheWindowProfile{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Status: cachewindow.StatusProbed, LowerBoundSec: 270, UpperBoundSec: 330, EstimatedTTLSec: 300})
		for i := 0; i < 3; i++ {
			tbMust(t, tbDrop1(h.Send(context.Background(), "b1", fmt.Sprintf("turn %d", i+1), SendOptions{Source: "web"})))
		}
		sts, _ := h.Status("b1")
		clockMu.Lock()
		t0 := *clock
		*clock = t0.Add(600 * time.Second)
		clockMu.Unlock()
		setSessionTouchAt(t, h.store, sts[0].Session.ID, t0)
		tbMust(t, tbDrop1(h.Send(context.Background(), "b1", "turn 4 rotates", SendOptions{Source: "web"})))
		time.Sleep(50 * time.Millisecond)
		if calls := mock.getCalls(); len(calls) != 4 {
			t.Fatalf("expected exactly 4 LLM calls (zero hidden memory_flush on cache_rotate), got %d", len(calls))
		}
	})
	t.Run("turn0_failure_after_session_id_does_not_double_seed_and_explicit_reset_skips_seed", func(t *testing.T) {
		mock, autoOn := &cacheTestHarness{kind: "pi", nextSpecs: []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", text: "old context reply", usage: harness.Usage{InputTokens: 10000}}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "post reset reply", usage: harness.Usage{InputTokens: 40000}}, {sessionID: "rt_partial_0", err: fmt.Errorf("upstream timeout")}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "retry ok", usage: harness.Usage{InputTokens: 12000}}}}, true
		h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "b2", Name: "B2", Harness: "pi", Model: "anthropic/claude-sonnet-4-5"}}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
		tbMust(t, tbDrop1(h.Send(context.Background(), "b2", "hello before reset", SendOptions{Source: "web"})))
		tbMust(t, tbDrop2(h.ResetSession("b2")))
		tbMust(t, tbDrop1(h.Send(context.Background(), "b2", "fresh after reset", SendOptions{Source: "web"})))
		calls := mock.getCalls()
		if strings.Contains(calls[1].Prompt, "[Recent conversation window]") {
			t.Fatalf("explicit /reset must not re-seed old conversation:\n%s", calls[1].Prompt)
		}
		target := cachewindow.NormalizeTarget("pi", "anthropic", "claude-sonnet-4-5", "anthropic/claude-sonnet-4-5")
		_ = h.store.UpsertCacheWindowProfile(state.CacheWindowProfile{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Status: cachewindow.StatusProbed, LowerBoundSec: 270, UpperBoundSec: 330, EstimatedTTLSec: 300})
		sts, _ := h.Status("b2")
		clockMu.Lock()
		t0 := *clock
		*clock = t0.Add(600 * time.Second)
		clockMu.Unlock()
		setSessionTouchAt(t, h.store, sts[0].Session.ID, t0)
		_, _ = h.Send(context.Background(), "b2", "trigger rotate fail", SendOptions{Source: "web"})
		stsAfterFail, _ := h.Status("b2")
		_, _ = h.store.RecordTurnDetail(stsAfterFail[0].Session.ID, state.TurnRecordUpdate{RuntimeSessionID: "rt_partial_0", Harness: "pi", Model: "anthropic/claude-sonnet-4-5"})
		tbMust(t, tbDrop1(h.Send(context.Background(), "b2", "retry after partial", SendOptions{Source: "web"})))
		calls = mock.getCalls()
		tbFailIf(t, len(calls) < 4, "expected 4 calls, got %d", len(calls))
		if strings.Contains(calls[3].Prompt, "[Recent conversation window]") {
			t.Fatalf("retry on existing RuntimeSessionID must not double-inject seed:\n%s", calls[3].Prompt)
		}
	})
	t.Run("mid_session_model_switch_skips_passive_miss_pollution", func(t *testing.T) {
		mock, showOn := &cacheTestHarness{kind: "pi", nextSpecs: []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", text: "t1", usage: harness.Usage{InputTokens: 10000, CacheWriteTokens: 10000}}, {provider: "anthropic", model: "claude-opus-4-6", text: "t2", usage: harness.Usage{InputTokens: 10500, CacheReadTokens: 0, CacheWriteTokens: 10500}}}}, true
		h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "b3", Name: "B3", Harness: "pi", Model: "anthropic/claude-sonnet-4-5"}}, &config.SessionContextConfig{ShowContextStats: &showOn})
		tbMust(t, tbDrop1(h.Send(context.Background(), "b3", "first", SendOptions{Source: "web"})))
		sts, _ := h.Status("b3")
		clockMu.Lock()
		t0 := *clock
		*clock = t0.Add(15 * time.Second)
		clockMu.Unlock()
		setSessionTouchAt(t, h.store, sts[0].Session.ID, t0)
		tbMust(t, tbDrop1(h.Send(context.Background(), "b3", "second after model switch", SendOptions{Source: "web"})))
		opusTarget := cachewindow.NormalizeTarget("pi", "anthropic", "claude-opus-4-6", "")
		if obs, err := h.store.ListCacheWindowObservations(opusTarget.Key(), 10); err != nil || len(obs) != 0 {
			t.Fatalf("expected 0 observations for switched model %q, got len=%d err=%v", opusTarget.Key(), len(obs), err)
		}
	})
	t.Run("custom_gateway_bot_probe_uses_derived_provider_and_enforces_concurrency_cap_and_clean_delete", func(t *testing.T) {
		t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
		blockCh := make(chan struct{})
		mock := &cacheTestHarness{
			kind: "claude",
			defaultSpec: func(callIdx int, opts harness.RunOptions) cacheTestTurnSpec {
				tbErrIf(t, !opts.ProbeMode, "expected ProbeMode=true on probe turn")
				return cacheTestTurnSpec{provider: "relay.internal", model: "claude-sonnet-4-5", text: "OK", usage: harness.Usage{InputTokens: 4500, CacheReadTokens: 4400}, onRun: func(o harness.RunOptions) { <-blockCh }}
			},
		}
		h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "proxy-bot", Name: "ProxyBot", Harness: "claude", Model: "claude-sonnet-4-5", Env: map[string]string{"ANTHROPIC_BASE_URL": "https://relay.internal:8443/v1"}}}, nil)
		h.probeOptsOverride = func() cachewindow.ProbeOptions {
			return cachewindow.ProbeOptions{SmokeDelaySec: 1, AnchorsSec: []int{2}}
		}
		job1, err := h.StartCacheWindowProbe(StartCacheProbeRequest{BotID: "proxy-bot"})
		tbFailIf(t, err != nil, "StartCacheWindowProbe(botId): %v", err)
		tbFailIf(t, job1.Provider != "relay.internal", "expected botId probe provider=relay.internal, got %q", job1.Provider)
		tbFailIf(t, !h.isHarnessBusy("claude"), "expected isHarnessBusy(claude)=true while cache probe is active")
		job2, err := h.StartCacheWindowProbe(StartCacheProbeRequest{Harness: "claude", Provider: "p2", Model: "sonnet"})
		tbFailIf(t, err != nil, "second concurrent probe failed: %v", err)
		if _, err := h.StartCacheWindowProbe(StartCacheProbeRequest{Harness: "claude", Provider: "p3", Model: "sonnet"}); err != ErrTooManyActiveProbes {
			t.Fatalf("third concurrent probe err = %v, want ErrTooManyActiveProbes", err)
		}
		close(blockCh)
		tbMustf(t, h.DeleteCacheWindowProfile(job1.ProfileKey), "DeleteCacheWindowProfile: %v")
		h.CancelCacheWindowProbe(job2.ProfileKey)
		if _, found, err := h.store.GetCacheWindowProfile(job1.ProfileKey); err != nil || found {
			t.Fatalf("deleted profile %q was resurrected! found=%v err=%v", job1.ProfileKey, found, err)
		}
	})
	t.Run("disabled_auto_rotation_keeps_passive_cache_observation_and_default_enables_rotation", func(t *testing.T) {
		autoOff := false
		mock := &cacheTestHarness{kind: "claude", nextSpecs: []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", text: "warm", usage: harness.Usage{InputTokens: 4000, CacheWriteTokens: 46000}}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "after idle", usage: harness.Usage{InputTokens: 50000, CacheReadTokens: 0, CacheWriteTokens: 50000}}}}
		h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "default-bot", Name: "Default", Harness: "claude", Model: "claude-sonnet-4-5"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		tbMust(t, tbDrop1(h.Send(context.Background(), "default-bot", "first", SendOptions{Source: "web"})))
		s1, _ := h.store.Get("default-bot")
		clockMu.Lock()
		t0 := *clock
		*clock = t0.Add(15 * time.Minute)
		clockMu.Unlock()
		setSessionTouchAt(t, h.store, s1.ID, t0)
		tbMust(t, tbDrop1(h.Send(context.Background(), "default-bot", "second after 15m", SendOptions{Source: "web"})))
		s2, _ := h.store.Get("default-bot")
		tbFailIf(t, s2.ID != s1.ID, "expected autoRotate=false not to auto-rotate session, rotated %s -> %s", s1.ID, s2.ID)
		target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-5", "claude-sonnet-4-5")
		if obs, err := h.store.ListCacheWindowObservations(target.Key(), 10); err != nil || len(obs) != 1 || obs[0].Hit {
			t.Fatalf("expected 1 passive MISS observation with autoRotate=false, got obs=%+v err=%v", obs, err)
		}
		if _, found, err := h.store.GetCacheWindowProfile(target.Key()); err != nil || !found {
			t.Fatalf("expected passive cache profile to be recorded, found=%v err=%v", found, err)
		}
		mockDef := &cacheTestHarness{kind: "claude", nextSpecs: []cacheTestTurnSpec{{provider: "anthropic", model: "claude-sonnet-4-5", text: "warm", usage: harness.Usage{InputTokens: 4000, CacheWriteTokens: 46000}}, {provider: "anthropic", model: "claude-sonnet-4-5", text: "after idle", usage: harness.Usage{InputTokens: 50000, CacheReadTokens: 0, CacheWriteTokens: 50000}}}}
		hDef, clockDef, clockDefMu := newCacheTestHub(t, mockDef, []config.BotConfig{{ID: "auto-bot", Name: "Auto", Harness: "claude", Model: "claude-sonnet-4-5"}}, nil)
		tbMust(t, tbDrop1(hDef.Send(context.Background(), "auto-bot", "first", SendOptions{Source: "web"})))
		sd1, _ := hDef.store.Get("auto-bot")
		clockDefMu.Lock()
		td0 := *clockDef
		*clockDef = td0.Add(15 * time.Minute)
		clockDefMu.Unlock()
		setSessionTouchAt(t, hDef.store, sd1.ID, td0)
		tbMust(t, tbDrop1(hDef.Send(context.Background(), "auto-bot", "second after 15m", SendOptions{Source: "web"})))
		sd2, _ := hDef.store.Get("auto-bot")
		tbFailIf(t, sd2.ID != sd1.ID, "expected nil default config to keep auto-rotate disabled, rotated %s -> %s", sd1.ID, sd2.ID)
	})
}
func TestMultiStepTurnPreservesFirstStepContextAndRotationBackfill(t *testing.T) {
	t.Parallel()
	turn1Usage, rotatedTurn1Usage := harness.Usage{InputTokens: 112000, OutputTokens: 350, CacheReadTokens: 13850, ContextUsedTokens: 108000, FirstStep: &harness.StepUsage{InputTokens: 18500, OutputTokens: 200}, LastStep: &harness.StepUsage{InputTokens: 93500, OutputTokens: 150, CacheReadTokens: 13850}, Steps: 2}, harness.Usage{InputTokens: 98000, OutputTokens: 300, CacheReadTokens: 14000, ContextUsedTokens: 96000, FirstStep: &harness.StepUsage{InputTokens: 20500, OutputTokens: 180}, LastStep: &harness.StepUsage{InputTokens: 77500, OutputTokens: 120, CacheReadTokens: 14000}, Steps: 2}
	mock, autoOn := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "google", model: "gemini-3-pro", text: "heavy first turn with tools", usage: turn1Usage}, {provider: "google", model: "gemini-3-pro", text: "rotated turn 1 with tools", usage: rotatedTurn1Usage}}}, true
	h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "agy-bot", Name: "Agy", Harness: "agy", Model: "gemini-3-pro"}}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
	tbMust(t, tbDrop1(h.Send(context.Background(), "agy-bot", "inspect repo", SendOptions{Source: "web"})))
	s1, ok := h.store.Get("agy-bot")
	tbFailNowIf(t, !ok, "expected active session for agy-bot")
	tbFailIf(t, s1.LastContextTokens != 108000, "expected session LastContextTokens=108000, got %d", s1.LastContextTokens)
	clockMu.Lock()
	t0 := *clock
	*clock = t0.Add(600 * time.Second)
	clockMu.Unlock()
	setSessionTouchAt(t, h.store, s1.ID, t0)
	tbMust(t, tbDrop1(h.Send(context.Background(), "agy-bot", "continue work", SendOptions{Source: "web"})))
	stats := tbVal(h.store.GetContextStats("agy-bot", 30, 10))(t, "GetContextStats: %v")
	tbFailIf(t, stats.CompletedRotationCount != 1 || stats.AvgFirstTurnContextTokens != 20500, "expected completed rotation with AvgFirstTurnContextTokens=20500, got completed=%d avg=%d", stats.CompletedRotationCount, stats.AvgFirstTurnContextTokens)
	if len(stats.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", stats.HarnessEvaluations)
	}
	ev := stats.HarnessEvaluations[0]
	tbFailIf(t, ev.Harness != "agy" || ev.FirstTurnCount != 2 || ev.AvgFirstTurnTokens != 19500 || ev.P90FirstTurnTokens != 20500 || ev.StartupHealth != "good", "expected agy cold start avg=19500 p90=20500 good (not 108000/96000), got %+v", ev)
	tbFailNowIf(t, !harnessSupportsCacheTelemetry("dsh"), "expected harnessSupportsCacheTelemetry(dsh)=true to match cachewindow priors")
}

func TestCacheHitRateSkipsColdFreshRuntimeAndKeepsWarmMiss(t *testing.T) {
	t.Parallel()
	findAssistantTurn := func(t *testing.T, h *Hub, botID string, turn int) state.ChatMessage {
		t.Helper()
		msgs := tbVal(h.store.ListMessages(botID, 50))(t, "ListMessages: %v")
		for _, m := range msgs {
			if m.Role == "assistant" && m.Turn == turn {
				return m
			}
		}
		t.Fatalf("assistant message for bot=%s turn=%d not found in %+v", botID, turn, msgs)
		return state.ChatMessage{}
	}
	t.Run("handoff_seed_cold_fresh_runtime_skips_zero_cache_hit_rate", func(t *testing.T) {
		t.Parallel()
		autoOff := false
		mock := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-4-neon-medium", text: "turn 1 reply", usage: harness.Usage{InputTokens: 20000, OutputTokens: 100}},
				{provider: "google", model: "gemini-4-neon-medium", text: "turn 2 cold handoff", usage: harness.Usage{InputTokens: 22000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "agy-handoff", Name: "Agy Handoff", Harness: "agy", Model: "gemini-4-neon-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-handoff", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")
		sess, ok := h.store.Get("agy-handoff")
		tbFailNowIf(t, !ok, "expected active session after turn 1")
		tbMustf(t, h.store.ClearSessionHarnessRuntime(sess.ID, "agy"), "ClearSessionHarnessRuntime: %v")
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-handoff", "turn 2 after cross-machine switch", SendOptions{Source: "web"})), "turn 2: %v")
		calls := mock.getCalls()
		if len(calls) != 2 {
			t.Fatalf("expected 2 harness calls, got %d", len(calls))
		}
		tbFailIf(t, calls[1].SessionID != "", "expected turn 2 handoffSeed to start fresh runtime session, got %q", calls[1].SessionID)
		m2 := findAssistantTurn(t, h, "agy-handoff", 2)
		if m2.CacheHitRate == nil {
			t.Fatalf("expected turn 2 cold handoff CacheHitRate=0.0 for footer display, got nil")
		}
		tbFailIf(t, *m2.CacheHitRate != 0, "expected turn 2 cold handoff CacheHitRate=0.0, got %v", *m2.CacheHitRate)
		tbFailIf(t, m2.ColdReason != state.ColdReasonMissingRuntimeSession, "expected missing_runtime_session cold reason, got %q", m2.ColdReason)
		stats := tbVal(h.store.GetContextStats("agy-handoff", 30, 10))(t, "GetContextStats: %v")
		if len(stats.HarnessEvaluations) != 1 {
			t.Fatalf("expected 1 harness evaluation, got %+v", stats.HarnessEvaluations)
		}
		// Missing runtime session is a real resume failure (not an expected cold start) and counts as a 0% hit.
		tbFailIf(t, stats.HarnessEvaluations[0].WarmTurnCount != 1 || stats.HarnessEvaluations[0].AvgCacheHitRate != 0, "expected missing_runtime_session counted as 0%% warm miss, got %+v", stats.HarnessEvaluations[0])
	})
	t.Run("model_switch_force_fresh_runtime_skips_zero_cache_hit_rate", func(t *testing.T) {
		t.Parallel()
		autoOff := false
		mock := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-4-neon-medium", text: "turn 1 reply", usage: harness.Usage{InputTokens: 30000, OutputTokens: 100}},
				{provider: "anthropic", model: "claude-sonnet-5-5-medium", text: "turn 2 model switch", usage: harness.Usage{InputTokens: 22000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "agy-switch", Name: "Agy Switch", Harness: "agy", Model: "gemini-4-neon-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-switch", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")
		nextModel := "claude-sonnet-5-5-medium"
		tbMustf(t, tbDrop1(h.UpdateBot("agy-switch", BotUpdate{Model: &nextModel})), "UpdateBot: %v")
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-switch", "turn 2 after model switch", SendOptions{Source: "web"})), "turn 2: %v")
		calls := mock.getCalls()
		if len(calls) != 2 {
			t.Fatalf("expected 2 harness calls, got %d", len(calls))
		}
		tbFailIf(t, calls[1].SessionID != "", "expected turn 2 ForceFreshRuntime to start fresh runtime session, got %q", calls[1].SessionID)
		m2 := findAssistantTurn(t, h, "agy-switch", 2)
		if m2.CacheHitRate == nil {
			t.Fatalf("expected turn 2 model-switch CacheHitRate=0.0 for footer display, got nil")
		}
		tbFailIf(t, *m2.CacheHitRate != 0, "expected turn 2 model-switch CacheHitRate=0.0, got %v", *m2.CacheHitRate)
		tbFailIf(t, m2.ColdReason != state.ColdReasonModelSwitched, "expected ColdReason=%q, got %q", state.ColdReasonModelSwitched, m2.ColdReason)
		stats := tbVal(h.store.GetContextStats("agy-switch", 30, 10))(t, "GetContextStats: %v")
		if len(stats.HarnessEvaluations) != 1 {
			t.Fatalf("expected 1 harness evaluation, got %+v", stats.HarnessEvaluations)
		}
		tbFailIf(t, stats.HarnessEvaluations[0].WarmTurnCount != 0, "expected model-switch cold turn excluded from WarmTurnCount, got %+v", stats.HarnessEvaluations[0])
	})
	t.Run("stale_local_binding_superseded_by_remote_turn_marks_cross_host", func(t *testing.T) {
		t.Parallel()
		autoOff := false
		mock := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-4-neon-medium", text: "turn 1 local", usage: harness.Usage{InputTokens: 30000, OutputTokens: 100}},
				{provider: "google", model: "gemini-4-hydrogen-medium", text: "turn 3 local after remote", usage: harness.Usage{InputTokens: 25000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		h, now, nowMu := newCacheTestHub(t, mock, []config.BotConfig{{ID: "agy-xhost", Name: "Agy XHost", Harness: "agy", Model: "gemini-4-neon-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		localHost := h.HostID()
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-xhost", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")
		sess, ok := h.store.Get("agy-xhost")
		tbFailNowIf(t, !ok, "expected active session after turn 1")
		nowMu.Lock()
		*now = now.Add(2 * time.Minute)
		nowMu.Unlock()
		remoteTS := time.Now().UTC().Add(2 * time.Minute).Format(state.FixedWidthUTCFormat)
		zero := 0.0
		tbMustf(t, tbDrop1(h.store.ImportMessages([]state.SyncMessageRow{{
			MsgUID:                 "msg_remote_turn_2",
			BotID:                  "agy-xhost",
			SessionID:              sess.ID,
			Turn:                   2,
			Role:                   "assistant",
			Sender:                 "bot:agy-xhost",
			Text:                   "remote turn on predator",
			InputTokens:            32000,
			ContextTokens:          32000,
			FirstStepContextTokens: 32000,
			CacheHitRate:           zero,
			OriginHost:             "host-predator-remote",
			CreatedAt:              remoteTS,
		}})), "import remote turn: %v")
		tbMustf(t, tbDrop1(h.store.DB().Exec(`UPDATE sessions SET turn_count = 2 WHERE id = ?`, sess.ID)), "bump turn_count: %v")
		nextModel := "gemini-4-hydrogen-medium"
		tbMustf(t, tbDrop1(h.UpdateBot("agy-xhost", BotUpdate{Model: &nextModel})), "UpdateBot: %v")
		nowMu.Lock()
		*now = now.Add(10 * time.Minute)
		nowMu.Unlock()
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-xhost", "turn 3 back on macbook", SendOptions{Source: "web"})), "turn 3: %v")
		calls := mock.getCalls()
		if len(calls) != 2 {
			t.Fatalf("expected 2 local harness calls, got %d", len(calls))
		}
		tbFailIf(t, calls[1].SessionID != "", "expected stale local binding to be cleared before resuming, got %q", calls[1].SessionID)
		mNext := findAssistantTurn(t, h, "agy-xhost", 3)
		tbFailIf(t, mNext.OriginHost != localHost, "expected turn 3 originHost=%q, got %q", localHost, mNext.OriginHost)
		if mNext.CacheHitRate == nil {
			t.Fatalf("expected cross-host cold turn CacheHitRate=0.0 for footer display, got nil")
		}
		tbFailIf(t, *mNext.CacheHitRate != 0, "expected cross-host cold turn CacheHitRate=0.0, got %v", *mNext.CacheHitRate)
		tbFailIf(t, mNext.ColdReason != state.ColdReasonCrossHostSuperseded, "expected ColdReason=%q (not model_switched), got %q", state.ColdReasonCrossHostSuperseded, mNext.ColdReason)
		stats := tbVal(h.store.GetContextStats("agy-xhost", 30, 10))(t, "GetContextStats: %v")
		if len(stats.HarnessEvaluations) != 1 {
			t.Fatalf("expected 1 harness evaluation, got %+v", stats.HarnessEvaluations)
		}
		tbFailIf(t, stats.HarnessEvaluations[0].WarmTurnCount != 1, "expected only remote warm-miss turn counted in WarmTurnCount (cross-host cold excluded), got %+v", stats.HarnessEvaluations[0])
	})
	t.Run("warm_session_real_cache_miss_records_zero_cache_hit_rate", func(t *testing.T) {
		t.Parallel()
		autoOff := false
		mock := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-4-neon-medium", text: "turn 1 reply", usage: harness.Usage{InputTokens: 20000, OutputTokens: 100}},
				{provider: "google", model: "gemini-4-neon-medium", text: "turn 2 warm miss", usage: harness.Usage{InputTokens: 22000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "agy-warm-miss", Name: "Agy Warm Miss", Harness: "agy", Model: "gemini-4-neon-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-warm-miss", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-warm-miss", "turn 2 same session miss", SendOptions{Source: "web"})), "turn 2: %v")
		calls := mock.getCalls()
		if len(calls) != 2 {
			t.Fatalf("expected 2 harness calls, got %d", len(calls))
		}
		tbFailIf(t, calls[1].SessionID == "", "expected turn 2 to reuse warm runtime session")
		m2 := findAssistantTurn(t, h, "agy-warm-miss", 2)
		if m2.CacheHitRate == nil {
			t.Fatalf("expected turn 2 warm miss CacheHitRate=0.0, got nil")
		}
		tbFailIf(t, *m2.CacheHitRate != 0, "expected turn 2 warm miss CacheHitRate=0.0, got %v", *m2.CacheHitRate)
		stats := tbVal(h.store.GetContextStats("agy-warm-miss", 30, 10))(t, "GetContextStats: %v")
		if len(stats.HarnessEvaluations) != 1 {
			t.Fatalf("expected 1 harness evaluation, got %+v", stats.HarnessEvaluations)
		}
		tbFailIf(t, stats.HarnessEvaluations[0].WarmTurnCount != 1 || stats.HarnessEvaluations[0].AvgCacheHitRate != 0, "expected WarmTurnCount=1 AvgCacheHitRate=0 for real warm miss, got %+v", stats.HarnessEvaluations[0])
	})
	t.Run("remote_session_without_local_binding_marks_cross_host_superseded", func(t *testing.T) {
		t.Parallel()
		autoOff := false
		mock := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-4-hydrogen-medium", text: "turn 2 on local host", usage: harness.Usage{InputTokens: 24000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "agy-remote-nb", Name: "Agy Remote NB", Harness: "agy", Model: "gemini-4-hydrogen-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		// Simulate a synced session whose previous turn ran on another host without any local harness_bindings row.
		sess, err := h.store.EnsureActiveSession("agy-remote-nb", "agy", "gemini-4-hydrogen-medium")
		tbMustf(t, err, "EnsureActiveSession: %v")
		tbMustf(t, tbDrop1(h.store.DB().Exec(`UPDATE sessions SET turn_count = 1, runtime_session_id = '', owner_host = 'host-remote-peer' WHERE id = ?`, sess.ID)), "seed remote session: %v")
		tbMustf(t, tbDrop1(h.store.AppendMessage(state.ChatMessage{
			BotID:       "agy-remote-nb",
			SessionID:   sess.ID,
			Turn:        1,
			Role:        "assistant",
			From:        "bot:agy-remote-nb",
			Text:        "turn 1 ran on remote host",
			InputTokens: 20000,
			OriginHost:  "host-remote-peer",
			CreatedAt:   time.Now().UTC().Add(-1 * time.Minute).Format(state.FixedWidthUTCFormat),
		})), "append remote turn 1: %v")

		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-remote-nb", "turn 2 locally", SendOptions{Source: "web"})), "turn 2: %v")
		m2 := findAssistantTurn(t, h, "agy-remote-nb", 2)
		tbFailIf(t, m2.ColdReason != state.ColdReasonCrossHostSuperseded, "expected ColdReason=%q (not harness_switched), got %q", state.ColdReasonCrossHostSuperseded, m2.ColdReason)
	})
	t.Run("cross_host_superseded_drains_stale_pending_model_switch", func(t *testing.T) {
		t.Parallel()
		autoOff := false
		mock := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-helium-medium", text: "turn 3 after host switch", usage: harness.Usage{InputTokens: 38000, OutputTokens: 150, CacheReadTokens: 35000}},
				{provider: "google", model: "gemini-helium-medium", text: "turn 4 warm continuation", usage: harness.Usage{InputTokens: 40000, OutputTokens: 150, CacheReadTokens: 38000}},
			},
		}
		h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{{ID: "agy-stale-pending", Name: "Agy Stale Pending", Harness: "agy", Model: "gemini-helium-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		sess, err := h.store.EnsureActiveSession("agy-stale-pending", "agy", "gemini-helium-medium")
		tbMustf(t, err, "EnsureActiveSession: %v")
		// Seed a local binding from an older turn + a newer remote turn + a stale pending model_switched reason.
		tbMustf(t, tbDrop1(h.store.DB().Exec(`UPDATE sessions SET turn_count = 2, runtime_session_id = 'rt_old_local', owner_host = 'host-remote-peer', last_context_tokens = 41449 WHERE id = ?`, sess.ID)), "seed session: %v")
		tbMustf(t, h.store.UpsertHarnessBinding(state.HarnessBinding{
			OwnerKind:           state.HarnessBindingOwnerSession,
			OwnerID:             sess.ID,
			Harness:             "agy",
			RuntimeSessionID:    "rt_old_local",
			LastProvider:        "google",
			LastModel:           "gemini-helium-medium",
			LastContextTokens:   41449,
			LastCacheTouchAt:    time.Now().UTC().Add(-2 * time.Hour).Format(state.FixedWidthUTCFormat),
			UpdatedAt:           time.Now().UTC().Add(-2 * time.Hour).Format(state.FixedWidthUTCFormat),
			HostID:              h.HostID(),
		}), "upsert stale local binding: %v")
		tbMustf(t, tbDrop1(h.store.AppendMessage(state.ChatMessage{
			BotID:       "agy-stale-pending",
			SessionID:   sess.ID,
			Turn:        2,
			Role:        "assistant",
			From:        "bot:agy-stale-pending",
			Text:        "turn 2 ran on remote host",
			InputTokens: 41449,
			OriginHost:  "host-remote-peer",
			CreatedAt:   time.Now().UTC().Add(-15 * time.Minute).Format(state.FixedWidthUTCFormat),
		})), "append remote turn 2: %v")
		tbMustf(t, h.store.SetPendingColdReason("agy-stale-pending", sess.ID, state.ColdReasonModelSwitched), "set stale pending cold reason: %v")

		// Turn 3 executes locally after host switch -> cross_host_superseded, draining stale pending_cold_reason.
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-stale-pending", "turn 3 locally", SendOptions{Source: "web"})), "turn 3: %v")
		m3 := findAssistantTurn(t, h, "agy-stale-pending", 3)
		tbFailIf(t, m3.ColdReason != state.ColdReasonCrossHostSuperseded, "expected Turn 3 ColdReason=%q, got %q", state.ColdReasonCrossHostSuperseded, m3.ColdReason)

		// Turn 4 continues on the exact same host & model -> must NOT trigger a phantom model_switched rotation.
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-stale-pending", "turn 4 locally", SendOptions{Source: "web"})), "turn 4: %v")
		m4 := findAssistantTurn(t, h, "agy-stale-pending", 4)
		tbFailIf(t, m4.ColdReason == state.ColdReasonModelSwitched, "expected Turn 4 NOT to emit phantom model_switched, got %q", m4.ColdReason)
		var rotCount int
		tbMustf(t, h.store.DB().QueryRow(`SELECT COUNT(*) FROM context_rotations WHERE bot_id = ? AND reason = ?`, "agy-stale-pending", string(state.ColdReasonModelSwitched)).Scan(&rotCount), "query context_rotations: %v")
		tbFailIf(t, rotCount != 0, "expected 0 phantom model_switched context_rotations, got %d", rotCount)
	})
	t.Run("actual_harness_switch_marks_harness_switched", func(t *testing.T) {
		t.Parallel()
		autoOff := false
		claudeMock := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1 on claude", usage: harness.Usage{InputTokens: 20000, OutputTokens: 100}},
			},
		}
		agyMock := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-4-hydrogen-medium", text: "turn 2 on agy", usage: harness.Usage{InputTokens: 22000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		h, _, _ := newCacheTestHub(t, claudeMock, []config.BotConfig{{ID: "switch-bot", Name: "Switch Bot", Harness: "claude", Model: "claude-sonnet-4-6"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		h.registry.Register(agyMock)
		tbMustf(t, tbDrop1(h.Send(context.Background(), "switch-bot", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")
		nextHarness, nextModel := "agy", "gemini-4-hydrogen-medium"
		tbMustf(t, tbDrop1(h.UpdateBot("switch-bot", BotUpdate{Harness: &nextHarness, Model: &nextModel})), "UpdateBot: %v")
		tbMustf(t, tbDrop1(h.Send(context.Background(), "switch-bot", "turn 2 after harness switch", SendOptions{Source: "web"})), "turn 2: %v")
		m2 := findAssistantTurn(t, h, "switch-bot", 2)
		tbFailIf(t, m2.ColdReason != state.ColdReasonHarnessSwitched, "expected ColdReason=%q, got %q", state.ColdReasonHarnessSwitched, m2.ColdReason)
	})
	t.Run("warm_implicit_short_idle_vs_expired_and_explicit_miss", func(t *testing.T) {
		autoOff := false
		mockAgy := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "google", model: "gemini-4-hydrogen-medium", text: "turn 1", usage: harness.Usage{InputTokens: 20000, OutputTokens: 100}},
				{provider: "google", model: "gemini-4-hydrogen-medium", text: "turn 2 short idle miss", usage: harness.Usage{InputTokens: 22000, OutputTokens: 100, CacheReadTokens: 0}},
				{provider: "google", model: "gemini-4-hydrogen-medium", text: "turn 3 expired miss", usage: harness.Usage{InputTokens: 24000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		h, now, nowMu := newCacheTestHub(t, mockAgy, []config.BotConfig{{ID: "agy-imp", Name: "Agy Imp", Harness: "agy", Model: "gemini-4-hydrogen-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-imp", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")

		// Advance 25s (< 300s prior): should classify as implicit_cache_miss and emit acp_resume_diag.
		var logBuf bytes.Buffer
		origOut := log.Writer()
		log.SetOutput(&logBuf)
		nowMu.Lock()
		*now = now.Add(25 * time.Second)
		nowMu.Unlock()
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-imp", "turn 2", SendOptions{Source: "web"})), "turn 2: %v")
		log.SetOutput(origOut)

		m2 := findAssistantTurn(t, h, "agy-imp", 2)
		tbFailIf(t, m2.ColdReason != state.ColdReasonImplicitCacheMiss, "expected short-idle implicit miss ColdReason=%q, got %q", state.ColdReasonImplicitCacheMiss, m2.ColdReason)
		tbFailIf(t, !strings.Contains(logBuf.String(), "[pebble] acp_resume_diag "), "expected [pebble] acp_resume_diag log line, got %q", logBuf.String())

		// Verify short-idle implicit miss did not pollute passive observations.
		tgt := cachewindow.NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", "")
		obs, err := h.store.ListCacheWindowObservations(tgt.Key(), 0)
		tbMustf(t, err, "ListCacheWindowObservations: %v")
		tbFailIf(t, len(obs) != 0, "expected 0 passive observations after 25s implicit miss, got %+v", obs)

		// Advance 400s (> 300s prior): should classify as provider_ttl_expired.
		nowMu.Lock()
		*now = now.Add(400 * time.Second)
		nowMu.Unlock()
		tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-imp", "turn 3", SendOptions{Source: "web"})), "turn 3: %v")
		m3 := findAssistantTurn(t, h, "agy-imp", 3)
		tbFailIf(t, m3.ColdReason != state.ColdReasonProviderTTLExpired, "expected expired implicit miss ColdReason=%q, got %q", state.ColdReasonProviderTTLExpired, m3.ColdReason)

		// Explicit-TTL target (claude/anthropic) at 25s still classifies as provider_ttl_expired (not implicit_cache_miss).
		mockClaude := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1", usage: harness.Usage{InputTokens: 20000, OutputTokens: 100}},
				{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 miss", usage: harness.Usage{InputTokens: 22000, OutputTokens: 100, CacheReadTokens: 0}},
			},
		}
		hClaude, nowC, nowMuC := newCacheTestHub(t, mockClaude, []config.BotConfig{{ID: "cl-exp", Name: "Claude Exp", Harness: "claude", Model: "claude-sonnet-4-6"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
		tbMustf(t, tbDrop1(hClaude.Send(context.Background(), "cl-exp", "turn 1", SendOptions{Source: "web"})), "claude turn 1: %v")
		nowMuC.Lock()
		*nowC = nowC.Add(25 * time.Second)
		nowMuC.Unlock()
		tbMustf(t, tbDrop1(hClaude.Send(context.Background(), "cl-exp", "turn 2", SendOptions{Source: "web"})), "claude turn 2: %v")
		mC2 := findAssistantTurn(t, hClaude, "cl-exp", 2)
		tbFailIf(t, mC2.ColdReason != state.ColdReasonProviderTTLExpired, "expected explicit target miss ColdReason=%q, got %q", state.ColdReasonProviderTTLExpired, mC2.ColdReason)
	})
}

func TestPassiveObservationImplicitShortMissFloor(t *testing.T) {
	t.Parallel()
	autoOff := false

	// 1. Implicit target agy::google::gemini-4-neon-medium (floor=300s):
	//    - 68s miss: skipped (passiveSkipReason=implicit_short_idle_miss), while message still records implicit_cache_miss
	//    - 68s hit: recorded
	//    - 300s miss: recorded
	mockAgy := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 1", usage: harness.Usage{InputTokens: 30000, OutputTokens: 100}},
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 2 short miss", usage: harness.Usage{InputTokens: 32000, OutputTokens: 100, CacheReadTokens: 0}},
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 3 short hit", usage: harness.Usage{InputTokens: 2000, OutputTokens: 100, CacheReadTokens: 30000}},
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 4 floor miss", usage: harness.Usage{InputTokens: 34000, OutputTokens: 100, CacheReadTokens: 0}},
		},
	}
	hAgy, nowAgy, nowMuAgy := newCacheTestHub(t, mockAgy, []config.BotConfig{{ID: "agy-neon", Name: "Agy Neon", Harness: "agy", Model: "gemini-4-neon-medium"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
	tbMustf(t, tbDrop1(hAgy.Send(context.Background(), "agy-neon", "turn 1", SendOptions{Source: "web"})), "agy turn 1: %v")

	nowMuAgy.Lock()
	*nowAgy = nowAgy.Add(68 * time.Second)
	nowMuAgy.Unlock()
	tbMustf(t, tbDrop1(hAgy.Send(context.Background(), "agy-neon", "turn 2", SendOptions{Source: "web"})), "agy turn 2: %v")

	neonTarget := cachewindow.NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	obs, err := hAgy.store.ListCacheWindowObservations(neonTarget.Key(), 0)
	tbMustf(t, err, "ListCacheWindowObservations after turn 2: %v")
	tbFailIf(t, len(obs) != 0, "expected 0 passive observations after 68s neon miss, got %+v", obs)

	msgs, err := hAgy.store.ListMessages("agy-neon", 20)
	tbMustf(t, err, "ListMessages: %v")
	var m2 *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && msgs[i].Turn == 2 {
			m2 = &msgs[i]
			break
		}
	}
	tbFailNowIf(t, m2 == nil, "assistant turn 2 message not found")
	tbFailIf(t, m2.ColdReason != state.ColdReasonImplicitCacheMiss, "expected turn 2 ColdReason=%q, got %q", state.ColdReasonImplicitCacheMiss, m2.ColdReason)
	tbFailIf(t, m2.CacheHitRate == nil || *m2.CacheHitRate != 0, "expected turn 2 CacheHitRate=0, got %v", m2.CacheHitRate)

	var foundT2Skip bool
	for _, e := range findDiagEntries(hAgy, "cache", "cache_diag") {
		if e.Fields["turn"] == "2" {
			foundT2Skip = true
			tbFailIf(t, e.Fields["passiveRecorded"] != "false" || e.Fields["passiveSkipReason"] != "implicit_short_idle_miss",
				"expected turn 2 passiveRecorded=false passiveSkipReason=implicit_short_idle_miss, got %+v", e.Fields)
		}
	}
	tbFailIf(t, !foundT2Skip, "expected turn 2 cache_diag entry")

	nowMuAgy.Lock()
	*nowAgy = nowAgy.Add(68 * time.Second)
	nowMuAgy.Unlock()
	tbMustf(t, tbDrop1(hAgy.Send(context.Background(), "agy-neon", "turn 3", SendOptions{Source: "web"})), "agy turn 3: %v")

	obs, err = hAgy.store.ListCacheWindowObservations(neonTarget.Key(), 0)
	tbMustf(t, err, "ListCacheWindowObservations after turn 3: %v")
	tbFailIf(t, len(obs) != 1 || !obs[0].Hit || obs[0].IdleSec != 68, "expected 1 hit observation at 68s, got %+v", obs)

	nowMuAgy.Lock()
	*nowAgy = nowAgy.Add(300 * time.Second)
	nowMuAgy.Unlock()
	tbMustf(t, tbDrop1(hAgy.Send(context.Background(), "agy-neon", "turn 4", SendOptions{Source: "web"})), "agy turn 4: %v")

	obs, err = hAgy.store.ListCacheWindowObservations(neonTarget.Key(), 0)
	tbMustf(t, err, "ListCacheWindowObservations after turn 4: %v")
	tbFailIf(t, len(obs) != 2, "expected 2 passive observations after 300s miss, got %+v", obs)
	var saw300Miss bool
	for _, o := range obs {
		if !o.Hit && o.IdleSec == 300 {
			saw300Miss = true
		}
	}
	tbFailIf(t, !saw300Miss, "expected miss observation at 300s in %+v", obs)

	// 2. Explicit target claude::anthropic::claude-sonnet-4-6 (floor=0):
	//    - 68s miss is still recorded as a passive observation.
	mockClaude := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1", usage: harness.Usage{InputTokens: 30000, OutputTokens: 100}},
			{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 miss", usage: harness.Usage{InputTokens: 32000, OutputTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 32000}},
		},
	}
	hClaude, nowC, nowMuC := newCacheTestHub(t, mockClaude, []config.BotConfig{{ID: "cl-exp-68", Name: "Claude Exp", Harness: "claude", Model: "claude-sonnet-4-6"}}, &config.SessionContextConfig{AutoRotate: &autoOff})
	tbMustf(t, tbDrop1(hClaude.Send(context.Background(), "cl-exp-68", "turn 1", SendOptions{Source: "web"})), "claude turn 1: %v")

	nowMuC.Lock()
	*nowC = nowC.Add(68 * time.Second)
	nowMuC.Unlock()
	tbMustf(t, tbDrop1(hClaude.Send(context.Background(), "cl-exp-68", "turn 2", SendOptions{Source: "web"})), "claude turn 2: %v")

	claudeTarget := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	obsC, err := hClaude.store.ListCacheWindowObservations(claudeTarget.Key(), 0)
	tbMustf(t, err, "ListCacheWindowObservations claude: %v")
	tbFailIf(t, len(obsC) != 1 || obsC[0].Hit || obsC[0].IdleSec != 68, "expected explicit target 68s miss to be recorded, got %+v", obsC)
}

func TestEstimateSeedTokensProjectContextEmpiricalVsFallback(t *testing.T) {
	t.Parallel()
	mock := &cacheTestHarness{kind: "agy"}
	h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{
		{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium"},
	}, &config.SessionContextConfig{})
	h.lanesMu.Lock()
	h.cfg.Node = &config.NodeConfig{
		ID:   "acer",
		Name: "Acer",
		Workspaces: []config.NodeWorkspaceConfig{
			{ID: "ws-pebble", ProjectID: "pebble", Path: "/home/acer/codespace/pebble"},
			{ID: "ws-kit", ProjectID: "pebble-kit", Path: "/home/acer/codespace/pebble-kit"},
		},
	}
	h.cfg.Projects = []project.ProjectConfig{
		{ID: "pebble", Name: "Pebble Bot Hub", DefaultBranch: "main"},
		{ID: "pebble-kit", Name: "Pebble Kit", DefaultBranch: "main"},
	}
	h.lanesMu.Unlock()

	bot := config.BotConfig{ID: "pebble", Harness: "agy"}
	sc := &config.SessionContextConfig{}
	projCtx := strings.TrimSpace(h.BuildBotProjectsContext(bot.ID))
	tbFailNowIf(t, projCtx == "", "expected non-empty BuildBotProjectsContext for test setup")
	projTokens := estimateTextTokens(projCtx)
	if projTokens <= 0 {
		t.Fatalf("expected positive project context tokens, got %d", projTokens)
	}

	// 1. Static fallback path (no empirical cold-start history): includes BuildBotProjectsContext.
	estFallback, _, _, _ := h.estimateSeedTokens(bot, sc, "", "", "", "", nil, nil)
	wantFallback := harnessColdStartTokens("agy") + projTokens
	tbFailIf(t, estFallback != wantFallback, "static fallback estimateSeedTokens = %d, want %d (base=%d + proj=%d)", estFallback, wantFallback, harnessColdStartTokens("agy"), projTokens)

	// 2. Empirical base path (base >= 3000): already includes project context, so must NOT double-count projCtx.
	now := time.Now().UTC()
	tbMust(t, tbDrop1(h.store.InsertContextRotation(state.ContextRotationRecord{
		BotID: "pebble", OldSessionID: "s1", NewSessionID: "s2", Harness: "agy",
		Reason: "cache_expired", ActualFirstTurnContextTokens: 18400,
		CreatedAt:   now.Add(-5 * time.Minute).Format(time.RFC3339Nano),
		CompletedAt: now.Add(-4 * time.Minute).Format(time.RFC3339Nano),
	})))
	mem := strings.Repeat("m", 360) // 100 tokens
	prompt := strings.Repeat("p", 180) // 50 tokens
	estEmpirical, _, _, memChars := h.estimateSeedTokens(bot, sc, mem, "", prompt, "", nil, nil)
	wantEmpirical := 18400 + estimateTextTokens(mem) + estimateTextTokens(prompt)
	tbFailIf(t, memChars != 360 || estEmpirical != wantEmpirical,
		"empirical estimateSeedTokens = (%d, mem=%d), want (%d, 360) without double-counting projTokens=%d", estEmpirical, memChars, wantEmpirical, projTokens)
}

func TestPassiveObservationPersistsRotateDecision(t *testing.T) {
	t.Parallel()
	autoOn := true
	target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "claude-sonnet-4-6")

	t.Run("insufficient_token_savings_persisted_and_excluded_from_missed_cold_turns", func(t *testing.T) {
		t.Parallel()
		mock := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				// Turn 1 builds 30000 context tokens (>= minRotateTokens 24000, < EstSeedTokens*1.6).
				{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1 reply", usage: harness.Usage{InputTokens: 2000, OutputTokens: 100, CacheWriteTokens: 28000}},
				// Turn 2 misses after 900s idle with post-turn context 36000 (>= empirical base * 1.6 = 35200).
				{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 cold miss", usage: harness.Usage{InputTokens: 4000, OutputTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 32000}},
			},
		}
		h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{
			{ID: "echo", Name: "Echo", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
		tbMust(t, h.store.UpsertCacheWindowProfile(state.CacheWindowProfile{
			ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model,
			Status: cachewindow.StatusProbed, LowerBoundSec: 240, UpperBoundSec: 600, EstimatedTTLSec: 420, Confidence: 0.9, SampleCount: 6,
		}))
		// Seed empirical cold-start base = 22000 (rotatable floor = 35200, EstSeedTokens >= 22000).
		now := time.Now().UTC()
		clockMu.Lock()
		*clock = now.Add(-1 * time.Hour)
		clockMu.Unlock()
		tbMust(t, tbDrop1(h.store.InsertContextRotation(state.ContextRotationRecord{
			BotID: "echo", OldSessionID: "old_1", NewSessionID: "old_2", Harness: "claude",
			Reason: "cache_expired", ActualFirstTurnContextTokens: 22000,
			CreatedAt:   now.Add(-2 * time.Hour).Format(time.RFC3339Nano),
			CompletedAt: now.Add(-119 * time.Minute).Format(time.RFC3339Nano),
		})))

		tbMustf(t, tbDrop1(h.Send(context.Background(), "echo", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")
		s1, ok := h.store.Get("echo")
		tbFailNowIf(t, !ok, "expected active session after turn 1")

		clockMu.Lock()
		t0 := *clock
		*clock = t0.Add(900 * time.Second)
		clockMu.Unlock()
		setSessionTouchAt(t, h.store, s1.ID, t0)

		tbMustf(t, tbDrop1(h.Send(context.Background(), "echo", "turn 2 after idle", SendOptions{Source: "web"})), "turn 2: %v")
		s2, ok := h.store.Get("echo")
		tbFailIf(t, !ok || s2.ID != s1.ID, "expected turn 2 to skip rotation and stay on session %s, got %s", s1.ID, s2.ID)

		obs := tbVal(h.store.ListCacheWindowObservations(target.Key(), 10))(t, "ListCacheWindowObservations: %v")
		tbFailIf(t, len(obs) != 1, "expected 1 passive observation, got %+v", obs)
		tbFailIf(t, obs[0].Hit || obs[0].RotateDecision != "skip:insufficient_token_savings",
			"expected passive miss with RotateDecision=skip:insufficient_token_savings, got %+v", obs[0])

		stats := tbVal(h.store.GetContextStats("echo", 30, 10))(t, "GetContextStats: %v")
		tbFailIf(t, stats.CacheEvalCount != 1 || stats.MissedColdTurns != 0 || stats.MissedColdTokens != 0,
			"expected intentional skip excluded from MissedColdTurns while counted in CacheEvalCount, got %+v", stats)
	})

	t.Run("cache_likely_warm_persisted_and_counted_in_missed_cold_turns", func(t *testing.T) {
		t.Parallel()
		mock := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				// Turn 1 builds 60000 context tokens (well above EstSeedTokens * 1.6).
				{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1 reply", usage: harness.Usage{InputTokens: 2000, OutputTokens: 100, CacheWriteTokens: 58000}},
				// Turn 2 misses at 260s idle (between LowerBoundSec=240 and EstimatedTTLSec=420 -> skip:cache_likely_warm).
				{provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 unexpected miss", usage: harness.Usage{InputTokens: 2000, OutputTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 60000}},
			},
		}
		h, clock, clockMu := newCacheTestHub(t, mock, []config.BotConfig{
			{ID: "slate", Name: "Slate", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, &config.SessionContextConfig{AutoRotate: &autoOn, MinRotateTokens: 24000, FallbackTTLSec: 300})
		clockMu.Lock()
		*clock = time.Now().UTC().Add(-1 * time.Hour)
		clockMu.Unlock()
		tbMust(t, h.store.UpsertCacheWindowProfile(state.CacheWindowProfile{
			ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model,
			Status: cachewindow.StatusProbed, LowerBoundSec: 240, UpperBoundSec: 600, EstimatedTTLSec: 420, Confidence: 0.9, SampleCount: 6,
		}))

		tbMustf(t, tbDrop1(h.Send(context.Background(), "slate", "turn 1", SendOptions{Source: "web"})), "turn 1: %v")
		s1, ok := h.store.Get("slate")
		tbFailNowIf(t, !ok, "expected active session after turn 1")

		clockMu.Lock()
		t0 := *clock
		*clock = t0.Add(260 * time.Second)
		clockMu.Unlock()
		setSessionTouchAt(t, h.store, s1.ID, t0)

		tbMustf(t, tbDrop1(h.Send(context.Background(), "slate", "turn 2 while predicted warm", SendOptions{Source: "web"})), "turn 2: %v")
		s2, ok := h.store.Get("slate")
		tbFailIf(t, !ok || s2.ID != s1.ID, "expected turn 2 to stay on session %s, got %s", s1.ID, s2.ID)

		obs := tbVal(h.store.ListCacheWindowObservations(target.Key(), 10))(t, "ListCacheWindowObservations: %v")
		tbFailIf(t, len(obs) != 1, "expected 1 passive observation, got %+v", obs)
		tbFailIf(t, obs[0].Hit || obs[0].RotateDecision != "skip:cache_likely_warm",
			"expected passive miss with RotateDecision=skip:cache_likely_warm, got %+v", obs[0])

		stats := tbVal(h.store.GetContextStats("slate", 30, 10))(t, "GetContextStats: %v")
		tbFailIf(t, stats.CacheEvalCount != 1 || stats.MissedColdTurns != 1 || stats.MissedColdTokens != 62000,
			"expected skip:cache_likely_warm miss to be counted in MissedColdTurns, got %+v", stats)
	})
}

func TestCrossHostTakeoverUsesRemoteContextTokensForRotationSavings(t *testing.T) {
	t.Parallel()
	autoOff := false
	mock := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 1 on host A", usage: harness.Usage{InputTokens: 29335, OutputTokens: 100}},
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 3 back on host A", usage: harness.Usage{InputTokens: 33000, OutputTokens: 100, CacheReadTokens: 0}},
		},
	}
	h, now, nowMu := newCacheTestHub(t, mock, []config.BotConfig{
		{ID: "agy-xhost-ctx", Name: "Agy XHost Ctx", Harness: "agy", Model: "gemini-4-neon-medium"},
	}, &config.SessionContextConfig{AutoRotate: &autoOff})
	nowMu.Lock()
	*now = time.Now().UTC().Add(-20 * time.Minute)
	nowMu.Unlock()

	tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-xhost-ctx", "turn 1 local", SendOptions{Source: "web"})), "turn 1: %v")
	sess, ok := h.store.Get("agy-xhost-ctx")
	tbFailNowIf(t, !ok, "expected active session after turn 1")
	tbFailIf(t, sess.LastContextTokens != 29335, "expected turn 1 LastContextTokens=29335, got %d", sess.LastContextTokens)

	// Simulate Host B running turn 2 with 65199 context tokens while Host A's sessions row
	// and harness_bindings row still hold stale 29335 (e.g. pre-upgrade row or lagged session sync).
	remoteTime := time.Now().UTC().Add(2 * time.Minute)
	nowMu.Lock()
	*now = remoteTime.Add(5 * time.Minute)
	nowMu.Unlock()
	zero := 0.0
	tbMustf(t, tbDrop1(h.store.AppendMessage(state.ChatMessage{
		BotID:                  "agy-xhost-ctx",
		SessionID:              sess.ID,
		Turn:                   2,
		Role:                   "assistant",
		From:                   "bot:agy-xhost-ctx",
		Text:                   "turn 2 on remote host",
		InputTokens:            65199,
		ContextTokens:          65199,
		FirstStepContextTokens: 65199,
		CacheHitRate:           &zero,
		OriginHost:             "host-remote-b",
		CreatedAt:              remoteTime.Format(state.FixedWidthUTCFormat),
	})), "append remote turn 2: %v")
	tbMustf(t, tbDrop1(h.store.DB().Exec(`UPDATE sessions SET turn_count = 2 WHERE id = ?`, sess.ID)), "bump turn_count: %v")

	// Turn 3 returns to Host A: cross_host_superseded must read 65199 from remote turn (not stale 29335).
	tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-xhost-ctx", "turn 3 back on host A", SendOptions{Source: "web"})), "turn 3: %v")

	stats := tbVal(h.store.GetContextStats("agy-xhost-ctx", 30, 10))(t, "GetContextStats: %v")
	tbFailIf(t, len(stats.RecentRotations) != 1, "expected 1 cross_host_superseded rotation, got %+v", stats.RecentRotations)
	rot := stats.RecentRotations[0]
	tbFailIf(t, rot.Reason != "cross_host_superseded", "expected reason=cross_host_superseded, got %q", rot.Reason)
	tbFailIf(t, rot.PrevContextTokens != 65199, "expected PrevContextTokens=65199 from remote host turn, got %d", rot.PrevContextTokens)
	tbFailIf(t, rot.ActualFirstTurnContextTokens != 33000, "expected ActualFirstTurnContextTokens=33000, got %d", rot.ActualFirstTurnContextTokens)
	tbFailIf(t, rot.SavedTokens != 32199, "expected positive SavedTokens=32199 (65199-33000), got %d", rot.SavedTokens)
	tbFailIf(t, stats.NegativeSavingsCount != 0, "expected NegativeSavingsCount=0, got %d", stats.NegativeSavingsCount)
	for _, d := range stats.Diagnostics {
		tbFailIf(t, d.Code == "negative_savings", "unexpected negative_savings diagnostic: %+v", stats.Diagnostics)
	}
}
