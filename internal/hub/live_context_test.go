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

type cleanStartBlockingHarness struct {
	kind       string
	startedCh  chan struct{}
	releaseCh  chan struct{}
	emitUsage  chan int
	finalCtx   int
	compactCtx int
}

func (c *cleanStartBlockingHarness) Kind() string                             { return c.kind }
func (c *cleanStartBlockingHarness) Label() string                            { return c.kind }
func (c *cleanStartBlockingHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (c *cleanStartBlockingHarness) Close()                                   {}
func (c *cleanStartBlockingHarness) SupportsCompact() bool                    { return true }
func (c *cleanStartBlockingHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if opts.Prompt == "/compact" {
		return &harness.TurnResult{
			BotID:     opts.Bot.ID,
			SessionID: opts.SessionID,
			Provider:  "mock",
			Model:     opts.Bot.Model,
			Text:      "compacted",
			Usage: harness.Usage{
				ContextUsedTokens:   c.compactCtx,
				ContextWindowTokens: 400000,
			},
		}, nil
	}
	if c.startedCh != nil {
		select {
		case c.startedCh <- struct{}{}:
		default:
		}
	}
	if c.emitUsage != nil && opts.OnUsage != nil {
		if tok := <-c.emitUsage; tok > 0 {
			opts.OnUsage(tok, 400000)
		}
	}
	if c.releaseCh != nil {
		<-c.releaseCh
	}
	ctxTok := c.finalCtx
	if ctxTok <= 0 {
		ctxTok = 42000
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "rt-clean-new",
		Provider:  "mock",
		Model:     opts.Bot.Model,
		Text:      "fresh reply",
		Usage: harness.Usage{
			ContextUsedTokens:   ctxTok,
			ContextWindowTokens: 400000,
			InputTokens:         ctxTok,
			OutputTokens:        200,
		},
	}, nil
}

func TestAutoCleanStartEmitsSeedContextAndStatusBeforeTurnCompletes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	chHarness := &cleanStartBlockingHarness{
		kind:      "mock-clean",
		startedCh: make(chan struct{}, 1),
		emitUsage: make(chan int, 1),
		releaseCh: make(chan struct{}),
		finalCtx:  42000,
	}
	reg.Register(chHarness)
	autoRot := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		SessionContext: &config.SessionContextConfig{
			AutoRotate:          &autoRot,
			MinRotateTokens:     10000,
			FallbackTTLSec:      300,
			ContextWindowTokens: 400000,
		},
		Bots: []config.BotConfig{{
			ID:        "amber",
			Name:      "Amber",
			Workspace: filepath.Join(tmp, "workspaces", "amber"),
			Harness:   "mock-clean",
			Model:     "m1",
		}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// Seed an old cold session with 103K context tokens touched 2 hours ago.
	oldSess, err := store.EnsureActiveSession("amber", "mock-clean", "m1")
	if err != nil {
		t.Fatal(err)
	}
	oldTouch := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	if _, err := store.RecordTurnDetail(oldSess.ID, state.TurnRecordUpdate{
		RuntimeSessionID:    "rt-old-103k",
		Harness:             "mock-clean",
		Provider:            "mock",
		Model:               "m1",
		PromptTitle:         "old turn",
		TouchAt:             oldTouch,
		IncrementTurn:       true,
		ContextTokens:       103000,
		ContextWindowTokens: 400000,
		CacheTTLSec:         3600,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertHarnessBinding(state.HarnessBinding{
		OwnerKind:               state.HarnessBindingOwnerSession,
		OwnerID:                 oldSess.ID,
		Harness:                 "mock-clean",
		RuntimeSessionID:        "rt-old-103k",
		LastProvider:            "mock",
		LastModel:               "m1",
		LastContextTokens:       103000,
		LastContextWindowTokens: 400000,
		LastCacheTouchAt:        oldTouch,
		LastCacheTTLSec:         3600,
		HostID:                  h.HostID(),
		UpdatedAt:               oldTouch,
	}); err != nil {
		t.Fatal(err)
	}
	h.InvalidateBotStatusCache("amber")

	sub, evCh, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	sendDone := make(chan error, 1)
	go func() {
		_, sErr := h.Send(context.Background(), "amber", "What is daily chart?", SendOptions{Source: "web"})
		sendDone <- sErr
	}()

	select {
	case <-chHarness.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for rotated turn to reach harness")
	}

	// Collect events emitted before the turn completes.
	var rotMsg *state.ChatMessage
	var latestRotatedStatus *BotStatus
	deadline := time.After(2 * time.Second)
	for rotMsg == nil || latestRotatedStatus == nil {
		select {
		case ev := <-evCh:
			if ev.BotID != "amber" {
				continue
			}
			switch ev.Type {
			case "message":
				if m, ok := ev.Payload.(state.ChatMessage); ok && m.Role == "context_rotation" && m.Rotation != nil {
					cp := m
					rotMsg = &cp
				}
			case "bot_status":
				if st, ok := ev.Payload.(BotStatus); ok && st.Session != nil && st.Session.ID != "" && st.Session.ID != oldSess.ID {
					cp := st
					latestRotatedStatus = &cp
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for rotation message (%v) and synced bot_status (%v)", rotMsg != nil, latestRotatedStatus != nil)
		}
	}

	if rotMsg.Rotation.PrevContextTokens != 103000 || rotMsg.Rotation.EstSeedTokens <= 0 {
		t.Fatalf("unexpected rotation record: %+v", rotMsg.Rotation)
	}
	if latestRotatedStatus.Session.ID != rotMsg.Rotation.NewSessionID {
		t.Fatalf("expected rotated bot_status session id %q, got %q", rotMsg.Rotation.NewSessionID, latestRotatedStatus.Session.ID)
	}
	if latestRotatedStatus.Session.LastContextTokens != rotMsg.Rotation.EstSeedTokens {
		t.Fatalf("expected mid-turn bot_status lastContextTokens=%d (est seed), got %d", rotMsg.Rotation.EstSeedTokens, latestRotatedStatus.Session.LastContextTokens)
	}
	if latestRotatedStatus.Session.LastCacheTouchAt != "" {
		t.Fatalf("expected cleared lastCacheTouchAt after clean start, got %q", latestRotatedStatus.Session.LastCacheTouchAt)
	}

	// GET Status() mid-turn must match the rotated seed estimate, never stale 103000.
	stsMid, err := h.Status("amber")
	if err != nil || len(stsMid) != 1 || stsMid[0].Session == nil {
		t.Fatalf("Status(amber) mid-turn failed: %v %+v", err, stsMid)
	}
	if stsMid[0].Session.ID != rotMsg.Rotation.NewSessionID || stsMid[0].Session.LastContextTokens != rotMsg.Rotation.EstSeedTokens {
		t.Fatalf("mid-turn Status() mismatch: got session=%+v want id=%q tokens=%d", stsMid[0].Session, rotMsg.Rotation.NewSessionID, rotMsg.Rotation.EstSeedTokens)
	}

	// Persisted SQLite new session must remain 0 until turn completion commits real telemetry.
	persistedMid, ok := store.Get("amber")
	if !ok || persistedMid.ID != rotMsg.Rotation.NewSessionID || persistedMid.LastContextTokens != 0 {
		t.Fatalf("expected persisted new session last_context_tokens=0 mid-turn, got ok=%v rec=%+v", ok, persistedMid)
	}

	// Live OnUsage mid-turn overrides the seed estimate immediately.
	chHarness.emitUsage <- 39500
	liveDeadline := time.After(2 * time.Second)
	gotLive39500 := false
	for !gotLive39500 {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" && ev.BotID == "amber" {
				if st, ok := ev.Payload.(BotStatus); ok && st.Session != nil && st.Session.LastContextTokens == 39500 {
					gotLive39500 = true
				}
			}
		case <-liveDeadline:
			t.Fatal("timed out waiting for live OnUsage bot_status=39500")
		}
	}

	close(chHarness.releaseCh)
	if err := <-sendDone; err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	stsAfter, err := h.Status("amber")
	if err != nil || len(stsAfter) != 1 || stsAfter[0].Session == nil || stsAfter[0].Session.LastContextTokens != 42000 {
		t.Fatalf("expected post-turn lastContextTokens=42000, got %+v err=%v", stsAfter, err)
	}
}

func TestManualRotateResetNewAndCompactEmitSyncedContextStatus(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	chHarness := &cleanStartBlockingHarness{kind: "mock-clean", finalCtx: 88000, compactCtx: 21000}
	reg.Register(chHarness)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		SessionContext: &config.SessionContextConfig{
			CompactionMode:      config.CompactionModeNative,
			ContextWindowTokens: 400000,
		},
		Bots: []config.BotConfig{{
			ID:        "amber",
			Name:      "Amber",
			Workspace: filepath.Join(tmp, "workspaces", "amber"),
			Harness:   "mock-clean",
			Model:     "m1",
		}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	seedSession := func() {
		if _, err := h.Send(context.Background(), "amber", "seed", SendOptions{Source: "web"}); err != nil {
			t.Fatalf("seed Send failed: %v", err)
		}
		sts, err := h.Status("amber")
		if err != nil || len(sts) != 1 || sts[0].Session == nil || sts[0].Session.LastContextTokens != 88000 {
			t.Fatalf("expected seeded 88000 tokens, got %+v err=%v", sts, err)
		}
	}
	waitStatus := func(ch <-chan Event, match func(BotStatus) bool, desc string) {
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev.Type == "bot_status" && ev.BotID == "amber" {
					if st, ok := ev.Payload.(BotStatus); ok && match(st) {
						return
					}
				}
			case <-deadline:
				t.Fatalf("timed out waiting for bot_status: %s", desc)
			}
		}
	}

	sub, evCh, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	// 1. Manual RotateSession clears session immediately.
	seedSession()
	if _, err := h.RotateSession("amber", "", false); err != nil {
		t.Fatalf("RotateSession: %v", err)
	}
	waitStatus(evCh, func(st BotStatus) bool { return st.Session == nil }, "nil session after RotateSession")

	// 2. /new clears session immediately.
	seedSession()
	if _, err := h.HandleInput(context.Background(), "amber", "/new", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("/new: %v", err)
	}
	waitStatus(evCh, func(st BotStatus) bool { return st.Session == nil }, "nil session after /new")

	// 3. /reset clears session immediately.
	seedSession()
	if _, err := h.HandleInput(context.Background(), "amber", "/reset", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("/reset: %v", err)
	}
	waitStatus(evCh, func(st BotStatus) bool { return st.Session == nil }, "nil session after /reset")

	// 4. Native /compact updates session tokens to 21000 & clears cache touch immediately.
	seedSession()
	if _, err := h.HandleInput(context.Background(), "amber", "/compact", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("/compact: %v", err)
	}
	waitStatus(evCh, func(st BotStatus) bool {
		return !st.Busy && st.Session != nil && st.Session.LastContextTokens == 21000 && st.Session.LastCacheTouchAt == ""
	}, "compacted 21000 tokens after /compact")
}

func TestRemoteLiveStateOverlaysRotatedSessionWithoutStaleOldContext(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	oldSess, err := h.store.EnsureActiveSession("alpha", "mock-live", "m1")
	if err != nil {
		t.Fatal(err)
	}
	oldTouch := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	if _, err := h.store.RecordTurnDetail(oldSess.ID, state.TurnRecordUpdate{
		RuntimeSessionID:    "rt-old",
		Harness:             "mock-live",
		Provider:            "mock",
		Model:               "m1",
		TouchAt:             oldTouch,
		IncrementTurn:       true,
		ContextTokens:       103000,
		ContextWindowTokens: 400000,
		CacheTTLSec:         3600,
	}); err != nil {
		t.Fatal(err)
	}
	h.InvalidateBotStatusCache("alpha")

	sub, evCh, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	// Remote node rotated to ses_new with estSeedTokens=34000 before local SQLite synced.
	remoteSt := RemoteBotLiveStateFromStatus("remote-node-a", BotStatus{
		ID:       "alpha",
		Busy:     true,
		LiveTurn: &LiveTurnStatus{TurnID: "ses_new:1:100", SessionID: "ses_new", Turn: 1, StartedAt: 100},
		Session: &state.SessionRecord{
			ID:                  "ses_new",
			BotID:               "alpha",
			SessionID:           "ses_new",
			Status:              "active",
			LastContextTokens:   34000,
			ContextWindowTokens: 400000,
			LastCacheTouchAt:    "",
		},
	}, time.Now().UnixMilli())
	h.ApplyRemoteLiveBotState(remoteSt)

	var gotSSE *BotStatus
	deadline := time.After(2 * time.Second)
	for gotSSE == nil {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" && ev.BotID == "alpha" {
				if st, ok := ev.Payload.(BotStatus); ok {
					cp := st
					gotSSE = &cp
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for remote rotated bot_status SSE")
		}
	}
	if gotSSE.Session == nil || gotSSE.Session.ID != "ses_new" || gotSSE.Session.LastContextTokens != 34000 || gotSSE.Session.LastCacheTouchAt != "" {
		t.Fatalf("expected remote rotated session ses_new (34000, no touch), got %+v", gotSSE.Session)
	}

	// Backward-compat: older remote peer omits Session but sends LiveTurn with new SessionID.
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "remote-node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn:   &LiveTurnStatus{TurnID: "ses_legacy_new:1:200", SessionID: "ses_legacy_new", Turn: 1, StartedAt: 200, ContextTokens: 35500, ContextWindowTokens: 400000},
		UpdatedAt:  time.Now().UnixMilli() + 10,
	})
	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].Session == nil {
		t.Fatalf("Status(alpha) failed: %v %+v", err, sts)
	}
	if sts[0].Session.ID != "ses_legacy_new" || sts[0].Session.LastContextTokens != 35500 || sts[0].Session.LastCacheTouchAt != "" {
		t.Fatalf("expected legacy remote live fallback to drop stale old session, got %+v", sts[0].Session)
	}
}
