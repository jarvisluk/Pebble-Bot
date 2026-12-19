package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveUsageUpdatesOverlayWithoutMutatingStore(t *testing.T) {
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	sess, err := h.store.EnsureActiveSession("alpha", "mock-live", "m1")
	if err != nil {
		t.Fatal(err)
	}

	h.lanesMu.RLock()
	lane := h.lanes["alpha"]
	h.lanesMu.RUnlock()
	if lane == nil {
		t.Fatal("expected lane for alpha")
	}

	h.startLiveTurn(lane, sess.ID, 1, time.Now().UTC())
	clearLive := func() {
		lane.liveMu.Lock()
		lane.live = nil
		lane.liveMu.Unlock()
	}
	defer clearLive()

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	h.emitLiveUsage(lane, sess.ID, 44443, 1000000)
	events := drainEvents(ch, 100*time.Millisecond)
	var sawLiveStatus bool
	for _, ev := range events {
		if ev.Type == "bot_status" && ev.BotID == "alpha" {
			if st, ok := ev.Payload.(BotStatus); ok && st.Session != nil && st.Session.LastContextTokens == 44443 {
				sawLiveStatus = true
			}
		}
	}
	if !sawLiveStatus {
		t.Fatalf("expected bot_status event with live lastContextTokens=44443, got %d events", len(events))
	}

	// Second update within the 500ms throttle window still updates the live snapshot returned by Status().
	h.emitLiveUsage(lane, sess.ID, 58153, 1000000)
	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].Session == nil {
		t.Fatalf("Status(alpha) failed: %v %+v", err, sts)
	}
	if sts[0].Session.LastContextTokens != 58153 || sts[0].LiveTurn == nil || sts[0].LiveTurn.ContextTokens != 58153 {
		t.Fatalf("expected live overlay 58153, got session=%+v live=%+v", sts[0].Session, sts[0].LiveTurn)
	}

	// Store remains untouched (0) until turn completion commits RecordTurnDetail.
	persisted, ok := h.store.Get("alpha")
	if !ok || persisted.LastContextTokens != 0 {
		t.Fatalf("expected persisted last_context_tokens=0 mid-turn, got ok=%v rec=%+v", ok, persisted)
	}

	// Clearing the live turn reverts Status() back to persisted SQLite state.
	clearLive()
	stsAfter, err := h.Status("alpha")
	if err != nil || len(stsAfter) != 1 || stsAfter[0].Session == nil {
		t.Fatalf("Status(alpha) after clear failed: %v %+v", err, stsAfter)
	}
	if stsAfter[0].Session.LastContextTokens != 0 {
		t.Fatalf("expected status to revert to persisted 0 after clearLiveTurn, got %d", stsAfter[0].Session.LastContextTokens)
	}
}

type usageMidFlightHarness struct {
	switched chan struct{}
	onSwitch func()
}

func (u *usageMidFlightHarness) Kind() string                             { return "mock-live" }
func (u *usageMidFlightHarness) Label() string                            { return "mock-live" }
func (u *usageMidFlightHarness) Models(context.Context) ([]string, error) { return []string{"m1", "m2"}, nil }
func (u *usageMidFlightHarness) Close()                                   {}
func (u *usageMidFlightHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if opts.OnUsage != nil {
		opts.OnUsage(44443, 1000000)
	}
	if u.onSwitch != nil {
		u.onSwitch()
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "rt-switch-1",
		Provider:  "mock",
		Model:     opts.Bot.Model,
		Text:      "done after model switch",
		Usage: harness.Usage{
			ContextUsedTokens:   58153,
			ContextWindowTokens: 1000000,
			InputTokens:         62444,
			OutputTokens:        5261,
			CacheReadTokens:     279709,
		},
	}, nil
}

func TestModelSwitchMidFlightCommitPreservesContextTokens(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	mh := &usageMidFlightHarness{}
	reg.Register(mh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "mock-live", Model: "m1"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	mh.onSwitch = func() {
		h.lanesMu.Lock()
		if lane := h.lanes["alpha"]; lane != nil {
			lane.bot.Model = "m2"
			lane.sessionGen.Add(1)
		}
		h.lanesMu.Unlock()
	}

	if _, err := h.Send(context.Background(), "alpha", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].Session == nil {
		t.Fatalf("Status(alpha) failed: %v %+v", err, sts)
	}
	if sts[0].Session.LastContextTokens != 58153 {
		t.Fatalf("expected post-turn lastContextTokens=58153 after mid-flight model switch, got %d", sts[0].Session.LastContextTokens)
	}
}
