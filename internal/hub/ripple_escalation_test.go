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
	"sync/atomic"
	"testing"
	"time"
)

func TestRippleMemberWakeFailureImmediateAlert(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	var mu sync.Mutex
	var coordPrompts []string
	th := &taskTestHarness{
		kind: "ripwakefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				mu.Lock()
				coordPrompts = append(coordPrompts, opts.Prompt)
				mu.Unlock()
			}
			return &harness.TurnResult{Text: "NO_REPLY"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Harness: "ripwakefake", Workspace: filepath.Join(tmp, "ops")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	ctx := context.Background()
	rip, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "Wake Fail Audit",
		Goal:  "Verify immediate alert on wake failure",
	})
	tbMust(t, err)

	// Create a member pinned to an offline remote device so waking it fails deterministically.
	_, err = store.CreateBotTask(state.BotTask{
		ID:           "tsk_rip_offline_1",
		BotID:        "ops",
		Kind:         state.TaskKindWorker,
		Title:        "@ghost",
		Prompt:       "work",
		Status:       state.TaskStatusCompleted,
		DeviceID:     "offline-node-xyz",
		Harness:      "ripwakefake",
		Isolation:    state.TaskIsolationWorktree,
		WorktreePath: "/managed/worktrees/tsk-rip-offline",
		RippleID:     rip.ID,
		Alias:        "ghost",
		Role:         state.TaskRoleWorker,
		Delivery:     state.TaskDeliverySilent,
	})
	tbMust(t, err)

	_, err = h.PostRippleBoard(ctx, rip.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorAlias: "coordinator",
		Body:        "@ghost please continue",
	})
	tbMust(t, err)

	waitCondition(t, 3*time.Second, "coordinator immediately alerted on member wake failure", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range coordPrompts {
			if strings.Contains(p, "[Ripple Wake Failure Alert:") &&
				strings.Contains(p, "@ghost") &&
				strings.Contains(p, "tsk_rip_offline_1") &&
				strings.Contains(p, "cumulative wake failures: #1") {
				return true
			}
		}
		return false
	})

	posts, err := store.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 20})
	tbMust(t, err)
	sawBoardNotice := false
	for _, p := range posts {
		if p.AuthorKind == state.RippleAuthorSystem &&
			strings.Contains(p.Body, "@coordinator") &&
			strings.Contains(p.Body, "Could not wake @ghost") &&
			strings.Contains(p.Body, "attempt #1") {
			sawBoardNotice = true
		}
	}
	tbFailIf(t, !sawBoardNotice, "expected @coordinator system notice on board, got %+v", posts)
}

func TestRippleCoordinatorWakeFailureExplicitChatAlert(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{kind: "ripcoordfake"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Harness: "ripcoordfake", Workspace: filepath.Join(tmp, "ops")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	rip, err := h.CreateRipple(context.Background(), RippleCreateRequest{
		BotID: "ops",
		Title: "Coord Wake Fail",
		Goal:  "Verify coordinator wake failure alerts chat",
	})
	tbMust(t, err)

	// Mark lane stopping so SendAsync fails deterministically while bot still exists.
	h.lanesMu.RLock()
	lane := h.lanes["ops"]
	h.lanesMu.RUnlock()
	lane.enqueueMu.Lock()
	lane.stopping = true
	lane.enqueueMu.Unlock()
	defer func() {
		lane.enqueueMu.Lock()
		lane.stopping = false
		lane.enqueueMu.Unlock()
	}()

	post, err := store.AppendRipplePost(state.RipplePost{
		RippleID:    rip.ID,
		BotID:       "ops",
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_w1",
		AuthorAlias: "worker1",
		Mentions:    []string{"coordinator"},
		Kind:        state.RipplePostKindUpdate,
		Body:        "@coordinator finished my slice",
	})
	tbMust(t, err)

	h.flushRippleCoordinatorWake(*rip, post.Seq)

	msgs, err := store.ListMessages("ops", 20)
	tbMust(t, err)
	sawChatAlert := false
	for _, m := range msgs {
		if m.Role == "system" && m.From == "error" &&
			strings.Contains(m.Text, "failed to wake @coordinator") &&
			strings.Contains(m.Text, "attempt #1") &&
			strings.Contains(m.Text, rip.ID) {
			sawChatAlert = true
		}
	}
	tbFailIf(t, !sawChatAlert, "expected explicit chat error alert when coordinator wake fails, got %+v", msgs)

	wfs := h.snapshotRippleWakeFailures(rip.ID)
	cwf, ok := wfs["coordinator"]
	tbFailIf(t, !ok || cwf.FailCount != 1 || !cwf.Active, "expected coordinator wake failure tracked, got %+v", wfs)
}

func TestRippleStallWatchdogActualDurationAnomalousMembersAndEscalation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	var wakeRuns atomic.Int32
	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{
		kind: "ripstallfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			wakeRuns.Add(1)
			return &harness.TurnResult{Text: "NO_REPLY"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Harness: "ripstallfake", Workspace: filepath.Join(tmp, "ops")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	baseNow := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time { return baseNow })

	ctx := context.Background()
	rip, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:           "ops",
		Title:           "Stall Escalation",
		Goal:            "Test ripple stall escalation",
		StallTimeoutSec: 60,
	})
	tbMust(t, err)

	_, err = store.CreateBotTask(state.BotTask{
		ID:       "tsk_paused_1",
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "@alpha",
		Prompt:   "work alpha",
		Status:   state.TaskStatusPausedQuota,
		Error:    "HTTP 429 quota exceeded",
		RippleID: rip.ID,
		Alias:    "alpha",
		Role:     state.TaskRoleWorker,
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	_, err = store.CreateBotTask(state.BotTask{
		ID:       "tsk_wait_2",
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "@beta",
		Prompt:   "work beta",
		Status:   state.TaskStatusWaiting,
		RippleID: rip.ID,
		Alias:    "beta",
		Role:     state.TaskRoleWorker,
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)

	// Record 2 wake failures on @beta.
	h.recordRippleWakeFailure(rip.ID, "tsk_wait_2", "beta", errors.New("device beta offline"))
	h.recordRippleWakeFailure(rip.ID, "tsk_wait_2", "beta", errors.New("device beta offline"))

	// Append a real progress post anchored at baseNow.
	_, err = store.AppendRipplePost(state.RipplePost{
		RippleID:    rip.ID,
		BotID:       "ops",
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_wait_2",
		AuthorAlias: "beta",
		Kind:        state.RipplePostKindUpdate,
		Body:        "progress checkpoint",
		CreatedAt:   baseNow.Format(time.RFC3339Nano),
	})
	tbMust(t, err)

	watchdogPosts := func() []state.RipplePost {
		posts, _ := store.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 50})
		var out []state.RipplePost
		for _, p := range posts {
			if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "Watchdog notice") {
				out = append(out, p)
			}
		}
		return out
	}

	// +10m: Alert #1 fires with actual duration 10m and anomalous member details.
	h.checkStalledRipplesAt(baseNow.Add(10 * time.Minute))
	wPosts := watchdogPosts()
	tbGotEq(t, len(wPosts), 1, "expected 1st watchdog alert at +10m, got %d")
	body1 := wPosts[0].Body
	for _, want := range []string{"Watchdog notice (#1)", "stalled for 10m", "@alpha", "paused_quota", "429 quota exceeded", "@beta", "wake_failed x2", "device beta offline"} {
		tbFailIf(t, !strings.Contains(body1, want), "alert #1 missing %q in:\n%s", want, body1)
	}

	// Wait for coordinator lane to settle before next tick.
	waitCondition(t, 2*time.Second, "coordinator idle after alert #1", func() bool {
		return wakeRuns.Load() >= 1 && !h.isBotLaneBusy("ops")
	})

	// +15m (only 5m since alert #1, < 15m escalation interval): must NOT spam.
	h.checkStalledRipplesAt(baseNow.Add(15 * time.Minute))
	tbGotEq(t, len(watchdogPosts()), 1, "expected no duplicate alert at +15m, got %d")

	// +25m (15m since alert #1): Alert #2 escalates with TRUE cumulative duration 25m (not reset!).
	h.checkStalledRipplesAt(baseNow.Add(25 * time.Minute))
	wPosts = watchdogPosts()
	tbGotEq(t, len(wPosts), 2, "expected 2nd escalated watchdog alert at +25m, got %d")
	tbFailIf(t, !strings.Contains(wPosts[1].Body, "Watchdog notice (#2)") || !strings.Contains(wPosts[1].Body, "stalled for 25m"),
		"alert #2 should report #2 and actual 25m stall, got:\n%s", wPosts[1].Body)

	waitCondition(t, 2*time.Second, "coordinator idle after alert #2", func() bool {
		return wakeRuns.Load() >= 2 && !h.isBotLaneBusy("ops")
	})

	// +55m (30m since alert #2): Alert #3 escalates with TRUE cumulative duration 55m.
	h.checkStalledRipplesAt(baseNow.Add(55 * time.Minute))
	wPosts = watchdogPosts()
	tbGotEq(t, len(wPosts), 3, "expected 3rd escalated watchdog alert at +55m, got %d")
	tbFailIf(t, !strings.Contains(wPosts[2].Body, "Watchdog notice (#3)") || !strings.Contains(wPosts[2].Body, "stalled for 55m"),
		"alert #3 should report #3 and actual 55m stall, got:\n%s", wPosts[2].Body)

	waitCondition(t, 2*time.Second, "coordinator idle after alert #3", func() bool {
		return wakeRuns.Load() >= 3 && !h.isBotLaneBusy("ops")
	})

	// Real progress post arrives at +60m -> stall episode resets!
	resumeAt := baseNow.Add(60 * time.Minute)
	_, err = store.AppendRipplePost(state.RipplePost{
		RippleID:    rip.ID,
		BotID:       "ops",
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_wait_2",
		AuthorAlias: "beta",
		Kind:        state.RipplePostKindUpdate,
		Body:        "resumed and made progress",
		CreatedAt:   resumeAt.Format(time.RFC3339Nano),
	})
	tbMust(t, err)

	// Next stall at resumeAt + 5m should start fresh at Watchdog notice (#1) with stalled for 5m!
	h.checkStalledRipplesAt(resumeAt.Add(5 * time.Minute))
	wPosts = watchdogPosts()
	tbGotEq(t, len(wPosts), 4, "expected fresh stall episode alert #1 after reset, got %d")
	tbFailIf(t, !strings.Contains(wPosts[3].Body, "Watchdog notice (#1)") || !strings.Contains(wPosts[3].Body, "stalled for 5m"),
		"post-recovery alert should reset to #1 and 5m, got:\n%s", wPosts[3].Body)
}
