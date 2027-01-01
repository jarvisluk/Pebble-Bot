package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskWatchdogSkipsRemoteOriginTasksAndPreservesHostAttribution(t *testing.T) {
	t.Parallel()
	var coordWakes atomic.Int32
	rh := &recoveryTestHarness{
		kind: "remotewatchdogfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordWakes.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	// Reproduce exact incident: routine task originated on predator-a0c1 with
	// deviceId="local" (from predator's perspective) synced into local DB on MBP.
	createdAt := clk.Now().Format(state.FixedWidthUTCFormat)
	remoteTask := state.BotTask{
		ID:             "tsk_remote_routine_gh_watch",
		BotID:          "forge",
		Kind:           state.TaskKindRoutine,
		Title:          "CI Watch Routine",
		Prompt:         "gh run watch",
		Status:         state.TaskStatusRunning,
		DeviceID:       "local",
		OriginHost:     "predator-a0c1",
		Delivery:       state.TaskDeliverySilent,
		CreatedAt:      createdAt,
		StartedAt:      createdAt,
		LastProgressAt: createdAt,
		CurrentAction:  "gh run watch",
		UpdatedAt:      createdAt,
	}
	if _, err := st.CreateBotTask(remoteTask); err != nil {
		t.Fatalf("CreateBotTask(remote): %v", err)
	}

	// Host attribution must map deviceId="local" + remote OriginHost to predator-a0c1, NOT local MBP.
	if gotKey := h.canonicalTaskHostKey(remoteTask); gotKey != "predator-a0c1" {
		t.Fatalf("canonicalTaskHostKey(remoteTask) = %q, want %q", gotKey, "predator-a0c1")
	}
	if gotHost := h.resolveTaskHostDisplayName(remoteTask); !strings.Contains(gotHost, "predator-a0c1") {
		t.Fatalf("resolveTaskHostDisplayName(remoteTask) = %q, want predator-a0c1", gotHost)
	}
	// Local host congestion must NOT count predator-a0c1's tasks as local congestion.
	localCong := h.computeSameHostCongestion([]state.BotTask{remoteTask}, state.BotTask{ID: "tsk_local_other", DeviceID: "local"}, clk.Now().Add(15*time.Minute), nil)
	if localCong.StalledOrQueued() != 0 || localCong.OtherRunning != 0 {
		t.Fatalf("expected 0 local congestion from predator-a0c1 task, got %+v", localCong)
	}

	// Advance past Stage 1 (15m) and Stage 3 hard-stop (45m) across multiple watchdog ticks.
	for _, delta := range []time.Duration{11 * time.Minute, 4 * time.Minute, 5 * time.Minute, 25 * time.Minute} {
		clk.Advance(delta)
		h.CheckStalledTasksAt(clk.Now())
	}

	// Defensive direct calls must also be no-ops for remote-origin tasks.
	h.beginTaskStallCoordinatorCheck(remoteTask, nil, clk.Now(), 15*time.Minute, 10*time.Minute, clk.Now().Add(15*time.Minute), taskPhaseThinking, "", "gh run watch", hostCongestionSummary{})
	h.escalateTaskStallToUserCard(remoteTask.ID, 0, clk.Now(), "should not fire")
	h.autoStopStalledTask(remoteTask, nil, clk.Now(), 45*time.Minute, "gh run watch")

	if coordWakes.Load() != 0 {
		t.Fatalf("expected 0 coordinator wakes on non-owner node, got %d", coordWakes.Load())
	}
	got, ok, err := st.GetBotTaskFresh(remoteTask.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTaskFresh: ok=%v err=%v", ok, err)
	}
	if got.Status != state.TaskStatusRunning || got.StalledAt != "" || got.StallAlertCardID != "" {
		t.Fatalf("non-owner watchdog mutated remote task: status=%q stalledAt=%q card=%q", got.Status, got.StalledAt, got.StallAlertCardID)
	}
	if pending := h.findPendingTaskStallCards("forge", remoteTask.ID); len(pending) != 0 {
		t.Fatalf("expected 0 pending stall cards on non-owner node, got %d", len(pending))
	}
}

func TestTaskWatchdogEscalationDeduplicatesConcurrentPendingStallCards(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})

	rh := &recoveryTestHarness{
		kind: "dedupstallfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			close(started)
			select {
			case <-release:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Concurrent Escalation Task",
		Prompt:   "work",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}

	// Transition run to Stage 1 manually and race 8 concurrent escalateTaskStallToUserCard calls.
	clk.Advance(16 * time.Minute)
	run := h.lookupTaskRun(tk.ID)
	if run == nil {
		t.Fatal("expected active local run")
	}
	ep, _, _, meta, ok := run.beginStallCoordinatorCheck(clk.Now())
	if !ok {
		t.Fatal("beginStallCoordinatorCheck failed")
	}
	stalledStr := clk.Now().Format(state.FixedWidthUTCFormat)
	_ = st.UpdateBotTaskProgress(tk.ID, tk.CreatedAt, "working", stalledStr, "")
	_ = st.UpdateBotTaskStallMeta(tk.ID, meta)

	startBarrier := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startBarrier
			h.escalateTaskStallToUserCard(tk.ID, ep, clk.Now(), "stuck checking logs")
		}()
	}
	close(startBarrier)
	wg.Wait()

	pending := h.findPendingTaskStallCards("forge", tk.ID)
	if len(pending) != 1 {
		t.Fatalf("expected exactly 1 pending stall card after 8 concurrent escalations, got %d", len(pending))
	}

	// Also inject a stray duplicate pending stall card (simulating legacy pre-fix state)
	// and verify KeepWaitingTaskWithOptions resolves ALL pending stall cards for this task.
	wakeFalse := false
	dupMsg, err := h.CreateChatCard("forge", ChatCardCreateRequest{
		Kind:          "confirm",
		Code:          CardCodeTaskStalled,
		Title:         "Duplicate stall card",
		TaskID:        tk.ID,
		WakeOnResolve: &wakeFalse,
		Actions: []state.ChatCardAction{
			{ID: "keep_waiting", Label: "Keep waiting", Kind: "task_keep_waiting", Payload: map[string]any{"taskId": tk.ID}},
		},
	})
	if err != nil || dupMsg.Card == nil {
		t.Fatalf("CreateChatCard(dup): %v", err)
	}
	if got := h.findPendingTaskStallCards("forge", tk.ID); len(got) != 2 {
		t.Fatalf("expected 2 pending stall cards before keep-waiting, got %d", len(got))
	}

	if _, err := h.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
		Source:        "coordinator",
		ExtendMinutes: 15,
		Reason:        "verified process still running with active file writes",
	}); err != nil {
		t.Fatalf("KeepWaitingTaskWithOptions: %v", err)
	}
	if remaining := h.findPendingTaskStallCards("forge", tk.ID); len(remaining) != 0 {
		t.Fatalf("expected 0 pending stall cards after KeepWaitingTaskWithOptions, got %d", len(remaining))
	}

	close(release)
	waitUntil(t, 3*time.Second, "task completes", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted
	})
}

func TestCrossNodeMeshLedgerKeepWaitingConvergenceAndCardSuppression(t *testing.T) {
	t.Parallel()
	ownerStarted := make(chan struct{})
	ownerRelease := make(chan struct{})
	var peerCoordWakes atomic.Int32

	ownerHarness := &recoveryTestHarness{
		kind: "ownerconvfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Still watching CI run."}, nil
			}
			close(ownerStarted)
			select {
			case <-ownerRelease:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ci green"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	peerHarness := &recoveryTestHarness{
		kind: "peerconvfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				peerCoordWakes.Add(1)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
		},
	}

	newPeerHub := func(hostID string, hImpl harness.Harness, peerID string) (*Hub, *watchdogTestClock) {
		dir := t.TempDir()
		store, err := state.NewStore(filepath.Join(dir, "state", "sessions.json"))
		if err != nil {
			t.Fatalf("NewStore(%s): %v", hostID, err)
		}
		t.Cleanup(func() { _ = store.Close() })
		_ = store.GetOrCreateHostID(hostID)
		reg := harness.NewRegistry()
		reg.Register(hImpl)
		cfg := &config.HubConfig{
			ProjectRoot: dir,
			SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
			StateFile:   filepath.Join(dir, "state", "sessions.json"),
			Sync: &config.SyncConfig{
				Peers: []config.SyncPeerConfig{
					{ID: peerID, Label: peerID, URL: "http://127.0.0.1:1"},
				},
			},
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Harness: hImpl.Kind(), Workspace: filepath.Join(dir, "workspaces", "forge")},
			},
		}
		h := NewWithOptions(cfg, store, nil, reg, HubOptions{DisableAutoRecovery: true, SkipStartupSettlement: true})
		t.Cleanup(func() { h.Close() })
		clk := &watchdogTestClock{now: time.Date(2027, 1, 1, 4, 0, 0, 0, time.UTC)}
		h.setNowFunc(clk.Now)
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("GenerateKey: %v", err)
		}
		evLog, err := h.OpenEventLog(filepath.Join(dir, "state", "eventlog.db"), priv)
		if err != nil {
			t.Fatalf("OpenEventLog(%s): %v", hostID, err)
		}
		t.Cleanup(func() { _ = evLog.Close() })
		return h, clk
	}

	ownerHub, ownerClk := newPeerHub("predator", ownerHarness, "mbp")
	peerHub, peerClk := newPeerHub("mbp", peerHarness, "predator")

	tk, err := ownerHub.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindRoutine,
		Title:    "CI Watch",
		Prompt:   "gh run watch",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask on owner: %v", err)
	}
	select {
	case <-ownerStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("owner task did not start")
	}

	// Owner hits 16m silence (>= unified 15m threshold) -> escalates to stall card -> syncs to peer.
	ownerClk.Advance(16 * time.Minute)
	peerClk.Advance(16 * time.Minute)
	ownerHub.CheckStalledTasksAt(ownerClk.Now())
	waitUntil(t, 3*time.Second, "owner creates stall alert card", func() bool {
		cur, gErr := ownerHub.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt != "" && cur.StallAlertCardID != ""
	})
	ownerAfterStall, _ := ownerHub.GetTask(tk.ID)

	// Replicate task + pending stall card to peerHub.
	reconcileEventLogsPair(t, ownerHub.EventLog(), peerHub.EventLog())
	peerHub.SyncMeshLedger(context.Background())
	// Seed the synced pending stall card into peer's messages table (as message eventlog sync would).
	cardMsg, found, err := ownerHub.store.GetMessageByUID(ownerAfterStall.StallAlertCardID)
	if err != nil || !found {
		t.Fatalf("owner stall card missing: found=%v err=%v", found, err)
	}
	if _, err := peerHub.store.AppendMessage(cardMsg); err != nil {
		t.Fatalf("peer AppendMessage(stallCard): %v", err)
	}

	// Non-owner peer runs watchdog ticks -> MUST NOT wake coordinator or create cards.
	peerClk.Advance(5 * time.Minute)
	peerHub.CheckStalledTasksAt(peerClk.Now())
	if peerCoordWakes.Load() != 0 {
		t.Fatalf("expected 0 peer coordinator wakes, got %d", peerCoordWakes.Load())
	}
	if got := peerHub.findPendingTaskStallCards("forge", tk.ID); len(got) != 1 {
		t.Fatalf("expected only the 1 synced pending stall card on peer, got %d", len(got))
	}

	// Owner receives 3 keep-waiting calls (simulating forwarded coordinator calls).
	for i := 1; i <= 3; i++ {
		ownerClk.Advance(20 * time.Second)
		peerClk.Advance(20 * time.Second)
		if _, err := ownerHub.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
			Source:        "coordinator",
			ExtendMinutes: 10,
			Reason:        "verified gh run watch step progressing in GitHub Actions",
		}); err != nil {
			t.Fatalf("KeepWaiting #%d: %v", i, err)
		}
	}

	// Multi-round EventLog reconciliation (3 rounds): Round 1 propagates KeepWaitingCount=3
	// and resolves peer's pending stall card; Rounds 2 & 3 must be complete no-ops.
	reconcileEventLogsPair(t, ownerHub.EventLog(), peerHub.EventLog())
	peerHub.SyncMeshLedger(context.Background())

	peerTask, ok, err := peerHub.store.GetBotTaskFresh(tk.ID)
	if err != nil || !ok {
		t.Fatalf("peer GetBotTaskFresh: ok=%v err=%v", ok, err)
	}
	if peerTask.StallMeta == nil || peerTask.StallMeta.KeepWaitingCount != 3 {
		t.Fatalf("expected peer KeepWaitingCount=3 after sync, got %+v", peerTask.StallMeta)
	}
	if peerTask.StalledAt != "" || peerTask.StallAlertCardID != "" {
		t.Fatalf("expected peer stalled state cleared, got stalledAt=%q card=%q", peerTask.StalledAt, peerTask.StallAlertCardID)
	}
	if pending := peerHub.findPendingTaskStallCards("forge", tk.ID); len(pending) != 0 {
		t.Fatalf("expected peer pending stall card auto-resolved after keep-waiting sync, got %d", len(pending))
	}
	if ctxBlock := peerHub.formatStallAlertsContextBlock("forge", ""); strings.Contains(ctxBlock, "allowed=0") || strings.Contains(ctxBlock, "status=pending") {
		t.Fatalf("expected no stale allowed=0 pending stall alert in peer context block, got:\n%s", ctxBlock)
	}

	// Rounds 2 & 3 must converge with zero new task writes or oscillation.
	for round := 2; round <= 3; round++ {
		reconcileEventLogsPair(t, ownerHub.EventLog(), peerHub.EventLog())
		ownerHub.SyncMeshLedger(context.Background())
		peerHub.SyncMeshLedger(context.Background())
		pSnap, _, _ := peerHub.store.GetBotTaskFresh(tk.ID)
		oSnap, _, _ := ownerHub.store.GetBotTaskFresh(tk.ID)
		if ch, err := peerHub.store.UpsertSyncedBotTask(oSnap); err != nil || ch {
			t.Fatalf("round %d owner->peer expected changed=false, got changed=%v err=%v", round, ch, err)
		}
		if ch, err := ownerHub.store.UpsertSyncedBotTask(pSnap); err != nil || ch {
			t.Fatalf("round %d peer->owner expected changed=false, got changed=%v err=%v", round, ch, err)
		}
	}

	close(ownerRelease)
	waitUntil(t, 3*time.Second, "owner task completes", func() bool {
		cur, gErr := ownerHub.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted
	})
}

func TestRippleWatchdogAndStartupRecoverySkipRemoteOriginEntities(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "state", "sessions.json")
	preStore, err := state.NewStore(storePath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	_ = preStore.GetOrCreateHostID("mbp")

	now := time.Date(2027, 1, 1, 4, 0, 0, 0, time.UTC)
	nowStr := now.Format(state.FixedWidthUTCFormat)
	// Seed remote-origin running routine & worker tasks + active remote-origin ripple BEFORE Hub restart.
	for _, tk := range []state.BotTask{
		{
			ID: "tsk_remote_routine_survive", BotID: "forge", Kind: state.TaskKindRoutine,
			Title: "Remote Routine", Prompt: "watch", Status: state.TaskStatusRunning,
			DeviceID: "local", OriginHost: "predator-a0c1", CreatedAt: nowStr, UpdatedAt: nowStr,
		},
		{
			ID: "tsk_remote_worker_survive", BotID: "forge", Kind: state.TaskKindWorker,
			Title: "Remote Worker", Prompt: "build", Status: state.TaskStatusRunning,
			DeviceID: "local", OriginHost: "predator-a0c1", CreatedAt: nowStr, UpdatedAt: nowStr,
		},
	} {
		if _, err := preStore.CreateBotTask(tk); err != nil {
			t.Fatalf("CreateBotTask(%s): %v", tk.ID, err)
		}
	}
	if _, err := preStore.CreateRipple(state.Ripple{
		ID:              "rpl_remote_predator",
		BotID:           "missing-bot-on-peer",
		Title:           "Predator Ripple",
		Goal:            "Ship fix",
		Status:          state.RippleStatusActive,
		StallTimeoutSec: 60,
		OriginHost:      "predator-a0c1",
		CreatedAt:       nowStr,
		UpdatedAt:       nowStr,
	}); err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	if _, err := preStore.AppendRipplePost(state.RipplePost{
		RippleID:    "rpl_remote_predator",
		BotID:       "missing-bot-on-peer",
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorID:    "coordinator",
		AuthorAlias: "coordinator",
		Kind:        state.RipplePostKindBrief,
		Body:        "kickoff",
		OriginHost:  "predator-a0c1",
		CreatedAt:   nowStr,
	}); err != nil {
		t.Fatalf("AppendRipplePost: %v", err)
	}
	_ = preStore.Close()

	// Restart Hub WITH startup settlement enabled (SkipStartupSettlement: false).
	store2, err := state.NewStore(storePath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer store2.Close()
	rec := newHARecordingHarness()
	reg := harness.NewRegistry()
	reg.Register(rec)
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   storePath,
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "predator-a0c1", Label: "Predator", URL: "http://127.0.0.1:1"},
			},
		},
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Harness: "hafake", Workspace: filepath.Join(dir, "workspaces", "forge")},
		},
	}
	h := NewWithOptions(cfg, store2, nil, reg, HubOptions{DisableAutoRecovery: false, SkipStartupSettlement: false})
	defer h.Close()

	// 1. Remote-origin tasks MUST remain running (neither failed nor paused_offline).
	for _, id := range []string{"tsk_remote_routine_survive", "tsk_remote_worker_survive"} {
		got, ok, gErr := store2.GetBotTaskFresh(id)
		if gErr != nil || !ok {
			t.Fatalf("GetBotTaskFresh(%s): ok=%v err=%v", id, ok, gErr)
		}
		if got.Status != state.TaskStatusRunning {
			t.Fatalf("startup settlement corrupted remote task %s: status=%q err=%q, want running", id, got.Status, got.Error)
		}
	}

	// 2. Ripple watchdog MUST skip remote-origin ripple (no cancellation despite missing bot, no watchdog notice).
	h.checkStalledRipplesAt(now.Add(2 * time.Hour))
	rip, ok, err := store2.GetRipple("rpl_remote_predator")
	if err != nil || !ok {
		t.Fatalf("GetRipple: ok=%v err=%v", ok, err)
	}
	if rip.Status != state.RippleStatusActive {
		t.Fatalf("non-owner ripple watchdog cancelled remote ripple: status=%q", rip.Status)
	}
	posts, _ := store2.ListRipplePosts("rpl_remote_predator", state.RipplePostFilter{Limit: 20})
	if len(posts) != 1 {
		t.Fatalf("expected 1 post (no duplicate watchdog notice from non-owner), got %d", len(posts))
	}
}

func TestLookupRemoteTaskOriginFallsBackToPersistedLedger(t *testing.T) {
	t.Parallel()
	rh := &recoveryTestHarness{
		kind: "lookuporiginlegacyfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	nowStr := clk.Now().Format(state.FixedWidthUTCFormat)
	_, err := st.CreateBotTask(state.BotTask{
		ID:         "tsk_silent_remote_1",
		BotID:      "forge",
		Kind:       state.TaskKindRoutine,
		Prompt:     "gh run watch",
		Status:     state.TaskStatusRunning,
		DeviceID:   "local",
		OriginHost: "predator-a0c1",
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	// Even with empty remoteLiveTasks (simulating >60s silent TTL expiry),
	// LookupRemoteTaskOrigin must still resolve predator-a0c1 from persisted ledger.
	if origin, ok := h.LookupRemoteTaskOrigin("tsk_silent_remote_1"); !ok || origin != "predator-a0c1" {
		t.Fatalf("LookupRemoteTaskOrigin = (%q, %v), want (predator-a0c1, true)", origin, ok)
	}

	// Terminal or paused_offline tasks should NOT route to remote origin.
	_, err = st.CreateBotTask(state.BotTask{
		ID:         "tsk_done_remote_1",
		BotID:      "forge",
		Kind:       state.TaskKindRoutine,
		Prompt:     "done",
		Status:     state.TaskStatusCompleted,
		DeviceID:   "local",
		OriginHost: "predator-a0c1",
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask(done): %v", err)
	}
	if origin, ok := h.LookupRemoteTaskOrigin("tsk_done_remote_1"); ok || origin != "" {
		t.Fatalf("LookupRemoteTaskOrigin(completed) = (%q, %v), want empty/false", origin, ok)
	}
}
