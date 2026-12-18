package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type wakeupTestHarness struct {
	mu       sync.Mutex
	prompts  map[string][]string
	blockCh  map[string]chan struct{}
	started  map[string]chan struct{}
	doneCh   chan string
	replyFn  func(botID, prompt string) string
}

func newWakeupTestHarness() *wakeupTestHarness {
	return &wakeupTestHarness{
		prompts: make(map[string][]string),
		blockCh: make(map[string]chan struct{}),
		started: make(map[string]chan struct{}),
		doneCh:  make(chan string, 64),
	}
}

func (h *wakeupTestHarness) Kind() string                             { return "wakeupfake" }
func (h *wakeupTestHarness) Label() string                            { return "WakeupFake" }
func (h *wakeupTestHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (h *wakeupTestHarness) Close()                                   {}

func (h *wakeupTestHarness) blockBot(botID string) (started chan struct{}, release chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	started = make(chan struct{}, 4)
	release = make(chan struct{})
	h.started[botID] = started
	h.blockCh[botID] = release
	return started, release
}

func (h *wakeupTestHarness) unblockBot(botID string) {
	h.mu.Lock()
	ch := h.blockCh[botID]
	delete(h.blockCh, botID)
	h.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (h *wakeupTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	botID := opts.Bot.ID
	h.mu.Lock()
	h.prompts[botID] = append(h.prompts[botID], opts.Prompt)
	started := h.started[botID]
	block := h.blockCh[botID]
	replyFn := h.replyFn
	h.mu.Unlock()

	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	reply := "ok:" + firstLineSummary(opts.Prompt, 60)
	if replyFn != nil {
		reply = replyFn(botID, opts.Prompt)
	}
	select {
	case h.doneCh <- botID:
	default:
	}
	return &harness.TurnResult{
		BotID:     botID,
		SessionID: "rt_" + botID,
		Text:      reply,
	}, nil
}

func (h *wakeupTestHarness) promptsFor(botID string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.prompts[botID]))
	copy(out, h.prompts[botID])
	return out
}

func newWakeupTestHub(t *testing.T, fh *wakeupTestHarness, bots ...config.BotConfig) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(fh)
	for i := range bots {
		if bots[i].Workspace == "" {
			bots[i].Workspace = filepath.Join(tmp, "ws_"+bots[i].ID)
		}
		if bots[i].Harness == "" {
			bots[i].Harness = fh.Kind()
		}
	}
	cfg := &config.HubConfig{
		SharedDir: filepath.Join(tmp, "_shared"),
		Bots:      bots,
	}
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h, store
}

type fakeWakeupTimer struct {
	mu      sync.Mutex
	stopped bool
	cb      func()
	delay   time.Duration
}

func (f *fakeWakeupTimer) Stop() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped {
		return false
	}
	f.stopped = true
	return true
}

func (f *fakeWakeupTimer) fire() {
	f.mu.Lock()
	stopped := f.stopped
	cb := f.cb
	f.mu.Unlock()
	if !stopped && cb != nil {
		cb()
	}
}

type fakeWakeupClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeWakeupTimer
}

func newFakeWakeupClock(start time.Time) *fakeWakeupClock {
	return &fakeWakeupClock{now: start}
}

func (c *fakeWakeupClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeWakeupClock) AfterFunc(d time.Duration, cb func()) hubTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeWakeupTimer{cb: cb, delay: d}
	c.timers = append(c.timers, ft)
	return ft
}

func (c *fakeWakeupClock) AdvanceAndFireAll(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	list := append([]*fakeWakeupTimer(nil), c.timers...)
	c.timers = nil
	c.mu.Unlock()
	for _, ft := range list {
		ft.fire()
	}
}

func TestWakeupTimerNonBlockingAndInternalRole(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh, config.BotConfig{ID: "ops", Name: "Ops"})

	clk := newFakeWakeupClock(time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC))
	h.setNowFunc(clk.Now)
	h.setAfterFunc(clk.AfterFunc)

	res, err := h.ScheduleWakeup(context.Background(), "ops", ScheduleWakeupRequest{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "ops",
		DelaySec:   30,
		Prompt:     "Check deployment health.",
	})
	if err != nil {
		t.Fatalf("ScheduleWakeup: %v", err)
	}
	if res.FiredImmediately || res.Wakeup.Status != state.WakeupStatusPending {
		t.Fatalf("expected pending wakeup, got: %+v", res)
	}

	// BotStatus must include PendingWakeups immediately.
	statuses, err := h.Status("ops")
	if err != nil || len(statuses) != 1 || len(statuses[0].PendingWakeups) != 1 || statuses[0].PendingWakeups[0].ID != res.Wakeup.ID {
		t.Fatalf("expected BotStatus.PendingWakeups to include %s, got: %+v err=%v", res.Wakeup.ID, statuses, err)
	}

	// Pending wakeup must NOT block a regular user turn.
	userRes, err := h.Send(context.Background(), "ops", "normal user question", SendOptions{})
	if err != nil || !strings.Contains(userRes.Text, "normal user question") {
		t.Fatalf("user turn blocked or failed while wakeup pending: res=%+v err=%v", userRes, err)
	}

	// Advance clock and fire timer.
	clk.AdvanceAndFireAll(31 * time.Second)

	waitForCondition(t, 3*time.Second, func() bool {
		got, ok, _ := store.GetDeferredWakeup(res.Wakeup.ID)
		if !ok || got.Status != state.WakeupStatusFired {
			return false
		}
		for _, p := range fh.promptsFor("ops") {
			if strings.Contains(p, "Check deployment health.") {
				return true
			}
		}
		return false
	}, "wakeup fired and delivered")

	// Verify wakeup prompt was persisted as role="internal" and NEVER as role="user".
	msgs, err := h.Messages("ops", 50)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	for _, m := range msgs {
		if strings.Contains(m.Text, "Check deployment health.") && m.Role == "user" {
			t.Fatalf("wakeup prompt leaked as role=user: %+v", m)
		}
	}
}

func TestWakeupCheckOnRegisterAndDependencyTrigger(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh,
		config.BotConfig{ID: "coord", Name: "Coordinator"},
		config.BotConfig{ID: "worker", Name: "Worker"},
	)

	// 1. Check-on-register: worker is idle -> fires immediately!
	imm, err := h.ScheduleWakeup(context.Background(), "coord", ScheduleWakeupRequest{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "coord",
		WaitTargets: []state.WakeupWaitTarget{
			{Kind: state.WakeupWaitKindBot, ID: "worker"},
		},
		Prompt: "Worker is already idle.",
	})
	if err != nil {
		t.Fatalf("ScheduleWakeup immediate: %v", err)
	}
	if !imm.FiredImmediately || imm.Wakeup.Status != state.WakeupStatusFired {
		t.Fatalf("expected immediate fire on idle bot, got: %+v", imm)
	}

	// 2. Make worker busy, then register wakeup waiting on worker's session ID.
	started, _ := fh.blockBot("worker")
	if _, err := h.SendAsync("worker", "long job", SendOptions{}); err != nil {
		t.Fatalf("SendAsync worker: %v", err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for worker to start")
	}

	workerSess, ok := store.Get("worker")
	if !ok || workerSess.ID == "" {
		t.Fatalf("expected active session for worker")
	}

	dep, err := h.ScheduleWakeup(context.Background(), "coord", ScheduleWakeupRequest{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "coord",
		WaitTargets: []state.WakeupWaitTarget{
			{Kind: state.WakeupWaitKindSession, ID: workerSess.ID},
		},
		Prompt: "Synthesize worker output.",
	})
	if err != nil {
		t.Fatalf("ScheduleWakeup session dep: %v", err)
	}
	if dep.FiredImmediately || dep.Wakeup.Status != state.WakeupStatusPending {
		t.Fatalf("expected pending wakeup while worker busy, got: %+v", dep)
	}
	if len(dep.Wakeup.WaitTargets) != 1 || dep.Wakeup.WaitTargets[0].BotID != "worker" {
		t.Fatalf("expected session waitTarget to resolve botId=worker, got: %+v", dep.Wakeup.WaitTargets)
	}

	// Unblock worker -> onBotTurnFinished fires coord wakeup with bounded summary.
	fh.unblockBot("worker")
	waitForCondition(t, 3*time.Second, func() bool {
		got, ok, _ := store.GetDeferredWakeup(dep.Wakeup.ID)
		if !ok || got.Status != state.WakeupStatusFired {
			return false
		}
		for _, p := range fh.promptsFor("coord") {
			if strings.Contains(p, "Synthesize worker output.") && strings.Contains(p, "recall_session") {
				return true
			}
		}
		return false
	}, "dependency wakeup delivered to coord")
}

func TestWakeupCycleDetectionHopLimitAndCancel(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh,
		config.BotConfig{ID: "a", Name: "Bot A"},
		config.BotConfig{ID: "b", Name: "Bot B"},
	)

	// Block both bots so wakeups stay pending.
	startedA, _ := fh.blockBot("a")
	startedB, _ := fh.blockBot("b")
	_, _ = h.SendAsync("a", "busy a", SendOptions{})
	_, _ = h.SendAsync("b", "busy b", SendOptions{})
	<-startedA
	<-startedB
	defer func() {
		fh.unblockBot("a")
		fh.unblockBot("b")
	}()

	// A waits on B -> allowed.
	w1, err := h.ScheduleWakeup(context.Background(), "a", ScheduleWakeupRequest{
		TargetKind:  state.WakeupTargetBot,
		TargetID:    "a",
		WaitTargets: []state.WakeupWaitTarget{{Kind: state.WakeupWaitKindBot, ID: "b"}},
		Prompt:      "a waits on b",
	})
	if err != nil {
		t.Fatalf("ScheduleWakeup A->B: %v", err)
	}

	// B waits on A -> cycle rejected!
	if _, err := h.ScheduleWakeup(context.Background(), "b", ScheduleWakeupRequest{
		TargetKind:  state.WakeupTargetBot,
		TargetID:    "b",
		WaitTargets: []state.WakeupWaitTarget{{Kind: state.WakeupWaitKindBot, ID: "a"}},
		Prompt:      "b waits on a",
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle detection error, got: %v", err)
	}

	// Hop limit exceeded -> rejected!
	if _, err := h.ScheduleWakeup(context.Background(), "a", ScheduleWakeupRequest{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "a",
		DelaySec:   60,
		Hop:        MaxBotHopDepth,
		Prompt:     "too deep",
	}); err == nil || !strings.Contains(err.Error(), "hop") {
		t.Fatalf("expected hop limit error, got: %v", err)
	}

	// Cancel w1.
	cancelled, err := h.CancelWakeup("a", w1.Wakeup.ID)
	if err != nil || cancelled.Status != state.WakeupStatusCancelled {
		t.Fatalf("CancelWakeup: got=%+v err=%v", cancelled, err)
	}
	got, ok, _ := store.GetDeferredWakeup(w1.Wakeup.ID)
	if !ok || got.Status != state.WakeupStatusCancelled {
		t.Fatalf("expected cancelled in store, got: %+v", got)
	}

	if _, err := h.CancelWakeup("a", "wkp_nonexistent"); !errors.Is(err, ErrWakeupNotFound) {
		t.Fatalf("expected ErrWakeupNotFound, got: %v", err)
	}
}

func TestWakeupListSessionsAllNonPrivateBots(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh,
		config.BotConfig{ID: "alpha", Name: "Alpha Bot"},
		config.BotConfig{ID: "beta", Name: "Beta Bot"},
		config.BotConfig{ID: "secret", Name: "Secret Bot", PrivateSessions: true},
	)

	sA, _ := store.EnsureActiveSession("alpha", fh.Kind(), "m1")
	_, _ = store.AppendMessage(state.ChatMessage{BotID: "alpha", SessionID: sA.ID, Turn: 1, Role: "assistant", Text: "Alpha latest reply"})
	sB, _ := store.EnsureActiveSession("beta", fh.Kind(), "m1")
	_, _ = store.AppendMessage(state.ChatMessage{BotID: "beta", SessionID: sB.ID, Turn: 1, Role: "assistant", Text: "Beta latest reply"})
	sS, _ := store.EnsureActiveSession("secret", fh.Kind(), "m1")
	_, _ = store.AppendMessage(state.ChatMessage{BotID: "secret", SessionID: sS.ID, Turn: 1, Role: "assistant", Text: "Private reply"})

	list, err := h.ListSessions("alpha", state.SessionListOptions{Limit: 20})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	found := map[string]state.SessionSummary{}
	for _, s := range list {
		found[s.BotID] = s
	}
	if _, ok := found["alpha"]; !ok {
		t.Fatalf("expected alpha in list, got: %+v", list)
	}
	if b, ok := found["beta"]; !ok || b.BotName != "Beta Bot" || !strings.Contains(b.LastMessagePreview, "Beta latest reply") {
		t.Fatalf("expected enriched beta session, got: %+v", found["beta"])
	}
	if _, ok := found["secret"]; ok {
		t.Fatalf("private bot 'secret' leaked into alpha's ListSessions: %+v", found["secret"])
	}
}
