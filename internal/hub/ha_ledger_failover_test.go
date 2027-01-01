package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type haRecordingHarness struct {
	mu          sync.Mutex
	mainPrompts []string
	taskPrompts []string
	wakeCh      chan string
	onRun       func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func newHARecordingHarness() *haRecordingHarness {
	return &haRecordingHarness{
		wakeCh: make(chan string, 32),
	}
}

func (h *haRecordingHarness) Kind() string                             { return "hafake" }
func (h *haRecordingHarness) Label() string                            { return "HA Fake" }
func (h *haRecordingHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (h *haRecordingHarness) Binary() string                           { return "hafake" }
func (h *haRecordingHarness) Close()                                   {}
func (h *haRecordingHarness) Available(context.Context) (bool, string) {
	return true, ""
}
func (h *haRecordingHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	h.mu.Lock()
	isTask := (opts.MCPEnv != nil && strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"]) != "") ||
		(opts.ExtraEnv != nil && strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"]) != "")
	if isTask {
		h.taskPrompts = append(h.taskPrompts, opts.Prompt)
	} else {
		h.mainPrompts = append(h.mainPrompts, opts.Prompt)
	}
	fn := h.onRun
	h.mu.Unlock()
	if !isTask {
		select {
		case h.wakeCh <- opts.Prompt:
		default:
		}
	}
	if fn != nil {
		return fn(ctx, opts)
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "sess-ha",
		Text:      "acknowledged",
	}, nil
}

func (h *haRecordingHarness) counts() (mainCount, taskCount int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.mainPrompts), len(h.taskPrompts)
}

func (h *haRecordingHarness) prompts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.mainPrompts))
	copy(out, h.mainPrompts)
	return out
}

func newHATestHub(t *testing.T, hostID string, rec *haRecordingHarness, syncPeers []config.SyncPeerConfig) (*Hub, *eventlog.Log) {
	t.Helper()
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state", "sessions.json")
	store, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore(%s): %v", hostID, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_ = store.GetOrCreateHostID(hostID)

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   stateFile,
		Bots: []config.BotConfig{
			{
				ID:        "alpha",
				Name:      "Alpha",
				Harness:   "hafake",
				Workspace: filepath.Join(dir, "workspaces", "alpha"),
			},
			{
				ID:        "beta",
				Name:      "Beta",
				Harness:   "hafake",
				Workspace: filepath.Join(dir, "workspaces", "beta"),
			},
		},
	}
	if len(syncPeers) > 0 {
		cfg.Sync = &config.SyncConfig{
			Peers: syncPeers,
		}
	}

	reg := harness.NewRegistry()
	if rec != nil {
		reg.Register(rec)
	}
	h := New(cfg, store, nil, reg)
	h.setTaskWakeCoalesceWindow(-1)
	t.Cleanup(func() { h.Close() })

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	evLog, err := h.OpenEventLog(filepath.Join(dir, "eventlog.db"), priv)
	if err != nil {
		t.Fatalf("OpenEventLog(%s): %v", hostID, err)
	}
	t.Cleanup(func() { _ = evLog.Close() })
	return h, evLog
}

func reconcileEventLogsPair(t *testing.T, a, b *eventlog.Log) (eventlog.ReconcileStats, eventlog.ReconcileStats) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	var (
		stA, stB   eventlog.ReconcileStats
		errA, errB error
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		stA, errA = a.Reconcile(ctx, c1, b.PeerID())
	}()
	go func() {
		defer wg.Done()
		stB, errB = b.Reconcile(ctx, c2, a.PeerID())
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("Reconcile failed: errA=%v errB=%v", errA, errB)
	}
	return stA, stB
}

// TestHeterogeneousOldNewLedgerMultiRoundConvergence verifies the global iron
// rule for cross-node sync changes: a NEW node (A), an OLD legacy node (B) that
// does not understand mesh:ledger:* streams (storing them opaquely in EventLog
// and only emitting legacy /api/sync/live tasks), and a second NEW node (C)
// converge cleanly across 4 rounds with zero echo loops, zero duplicate records,
// zero local RuntimeSessionID overwrite, and zero 30s evaporation / 404.
func TestHeterogeneousOldNewLedgerMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	nodeA, logA := newHATestHub(t, "node-a-new", newHARecordingHarness(), nil)
	nodeC, logC := newHATestHub(t, "node-c-new", newHARecordingHarness(), nil)

	// Old legacy node B: has an EventLog that stores unknown streams without
	// projecting mesh:ledger:*, simulating a pre-HA node version.
	_, privB, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey(old): %v", err)
	}
	logOldB, err := eventlog.Open(filepath.Join(t.TempDir(), "old-eventlog.db"), privB)
	if err != nil {
		t.Fatalf("eventlog.Open(old): %v", err)
	}
	t.Cleanup(func() { _ = logOldB.Close() })

	baseNow := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() }
	nodeA.setNowFunc(nowFn)
	nodeC.setNowFunc(nowFn)

	nowStr := baseNow.Format(state.FixedWidthUTCFormat)
	// Seed NEW node A with Ripple + RipplePost + BotTasks (with dependsOn & cross-bot reply) + DeferredWakeup.
	rip, err := nodeA.store.CreateRipple(state.Ripple{
		ID:         "rpl_ha_conv_1",
		BotID:      "alpha",
		Title:      "HA Sync Ripple",
		Goal:       "Verify cross-node ledger sync",
		Status:     state.RippleStatusActive,
		OriginHost: "node-a-new",
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	nodeA.publishMeshLedgerRipple(rip)

	post, err := nodeA.store.AppendRipplePost(state.RipplePost{
		RippleID:    rip.ID,
		BotID:       "alpha",
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorAlias: "coordinator",
		Kind:        state.RipplePostKindBrief,
		Body:        "Kick off HA ledger sync verification",
		OriginHost:  "node-a-new",
		CreatedAt:   nowStr,
	})
	if err != nil {
		t.Fatalf("AppendRipplePost: %v", err)
	}
	nodeA.publishMeshLedgerRipplePost(post)

	taskParent, err := nodeA.store.CreateBotTask(state.BotTask{
		ID:               "tsk_ha_parent",
		BotID:            "alpha",
		Kind:             state.TaskKindWorker,
		Title:            "Parent Worker",
		Prompt:           "Run migration",
		Status:           state.TaskStatusRunning,
		DeviceID:         "node-a-new",
		OriginHost:       "node-a-new",
		RippleID:         rip.ID,
		Alias:            "worker-1",
		Role:             "worker",
		Delivery:         state.TaskDeliveryWake,
		RuntimeSessionID: "local-only-session-a",
		WorktreeBranch:   "pebble/ha-parent",
		CreatedAt:        nowStr,
		UpdatedAt:        nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask(parent): %v", err)
	}
	nodeA.publishMeshLedgerTask(taskParent)

	taskChild, err := nodeA.store.CreateBotTask(state.BotTask{
		ID:            "tsk_ha_child",
		BotID:         "alpha",
		Kind:          state.TaskKindWorker,
		Title:         "Dependent Cross-Bot Worker",
		Prompt:        "Verify migration",
		Status:        state.TaskStatusQueued,
		DeviceID:      "node-a-new",
		OriginHost:    "node-a-new",
		Delivery:      state.TaskDeliveryWake,
		DependsOn:     []string{taskParent.ID},
		ReplyToBotID:  "beta",
		ReplyDelivery: "wake",
		CreatedAt:     nowStr,
		UpdatedAt:     nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask(child): %v", err)
	}
	nodeA.publishMeshLedgerTask(taskChild)

	wk, err := nodeA.store.CreateDeferredWakeup(state.DeferredWakeup{
		ID:         "wk_ha_sync_1",
		TargetKind: state.WakeupTargetBot,
		TargetID:   "alpha",
		WaitMode:   state.WakeupWaitModeAll,
		Prompt:     "Check deploy status",
		FireAt:     baseNow.Add(5 * time.Minute).Format(state.FixedWidthUTCFormat),
		Status:     state.WakeupStatusPending,
		OriginHost: "node-a-new",
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateDeferredWakeup: %v", err)
	}
	nodeA.publishMeshLedgerWakeup(wk)

	// Pre-populate node C with a local RuntimeSessionID for taskParent to verify
	// remote ledger sync never clobbers host-local runtime session handles.
	localCopy := taskParent
	localCopy.Status = state.TaskStatusQueued
	localCopy.RuntimeSessionID = "local-session-on-c"
	localCopy.UpdatedAt = baseNow.Add(-1 * time.Minute).Format(state.FixedWidthUTCFormat)
	if _, err := nodeC.store.CreateBotTask(localCopy); err != nil {
		t.Fatalf("CreateBotTask(localCopy): %v", err)
	}

	// Simulate legacy OLD node B sending a task only via /api/sync/live event.
	legacyTask := state.BotTask{
		ID:        "tsk_legacy_old_b",
		BotID:     "alpha",
		Kind:      state.TaskKindWorker,
		Title:     "Legacy Node B Task",
		Prompt:    "Legacy run",
		Status:    state.TaskStatusRunning,
		DeviceID:  "node-b-old",
		CreatedAt: nowStr,
	}
	rawLegacy, _ := json.Marshal(legacyTask)
	nodeC.ApplyRemoteLiveEvent("node-b-old", "task_created", "alpha", rawLegacy)

	// Run 4 full heterogeneous rounds: A <-> OldB, OldB <-> C, C <-> A.
	ctx := context.Background()
	for round := 1; round <= 4; round++ {
		stAB, stBA := reconcileEventLogsPair(t, logA, logOldB)
		nodeA.SyncMeshLedgerFromStats(ctx, stAB)

		stBC, stCB := reconcileEventLogsPair(t, logOldB, logC)
		nodeC.SyncMeshLedgerFromStats(ctx, stCB)

		stCA, stAC := reconcileEventLogsPair(t, logC, logA)
		nodeC.SyncMeshLedgerFromStats(ctx, stCA)
		nodeA.SyncMeshLedgerFromStats(ctx, stAC)

		if round >= 2 {
			// Strict multi-round convergence assertion: zero echo / zero ping-pong!
			for name, st := range map[string]eventlog.ReconcileStats{
				"A<-OldB": stAB, "OldB<-A": stBA,
				"OldB<-C": stBC, "C<-OldB": stCB,
				"C<-A": stCA, "A<-C": stAC,
			} {
				if st.Sent != 0 || st.Received != 0 {
					t.Fatalf("round %d %s not converged: sent=%d received=%d", round, name, st.Sent, st.Received)
				}
			}
		}
	}

	// Advance clock well past the 30s ephemeral remote live TTL and reap live caches.
	clockNanos.Store(baseNow.Add(5 * time.Minute).UnixNano())
	nodeC.ReapExpiredRemoteLiveStates()

	// Verify ALL synced ledger records survive on Node C with zero 404 / zero evaporation.
	gotParent, err := nodeC.GetTask(taskParent.ID)
	if err != nil || gotParent == nil {
		t.Fatalf("Node C GetTask(parent) after TTL expiry failed: err=%v", err)
	}
	if gotParent.Status != state.TaskStatusRunning || gotParent.OriginHost != "node-a-new" {
		t.Fatalf("unexpected parent on Node C: %+v", gotParent)
	}
	if gotParent.RuntimeSessionID != "local-session-on-c" {
		t.Fatalf("remote sync overwrote local RuntimeSessionID: got %q", gotParent.RuntimeSessionID)
	}

	gotChild, err := nodeC.GetTask(taskChild.ID)
	if err != nil || gotChild == nil {
		t.Fatalf("Node C GetTask(child) failed: err=%v", err)
	}
	if len(gotChild.DependsOn) != 1 || gotChild.DependsOn[0] != taskParent.ID || gotChild.ReplyToBotID != "beta" {
		t.Fatalf("child dependsOn/cross-bot fields lost: %+v", gotChild)
	}

	// Legacy node B task persisted from /api/sync/live also survives 30s+ TTL reap!
	gotLegacy, err := nodeC.GetTask(legacyTask.ID)
	if err != nil || gotLegacy == nil {
		t.Fatalf("legacy remote live task evaporated after 30s TTL reap: err=%v", err)
	}

	gotRip, err := nodeC.GetRipple(rip.ID)
	if err != nil || gotRip == nil || gotRip.Title != rip.Title {
		t.Fatalf("Node C GetRipple failed: rip=%+v err=%v", gotRip, err)
	}
	posts, err := nodeC.store.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 50})
	if err != nil || len(posts) != 1 {
		t.Fatalf("expected exactly 1 deduplicated ripple post on Node C, got len=%d err=%v", len(posts), err)
	}

	wakeups, err := nodeC.store.ListDeferredWakeups(state.WakeupListFilter{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "alpha",
		Status:     state.WakeupStatusPending,
	})
	if err != nil || len(wakeups) != 1 || wakeups[0].ID != wk.ID {
		t.Fatalf("expected synced pending wakeup on Node C, got %+v err=%v", wakeups, err)
	}
}

// TestNodeOfflineFailoverPausesTasksWakesMainBotAndPausesDependents verifies:
// - Confirmed peer offline marks active worker, Ripple member, and cross-bot tasks
//   as paused_offline (NEVER blindly auto-rerunning them).
// - Main Bot is woken immediately with a coalesced report listing affected tasks,
//   saved progress, and unlanded worktree/branch warning.
// - Downstream dependsOn task pauses in waiting/waiting_dep_offline instead of
//   cascading permanent failed, and unblocks automatically when upstream completes.
func TestNodeOfflineFailoverPausesTasksWakesMainBotAndPausesDependents(t *testing.T) {
	t.Parallel()
	rec := newHARecordingHarness()
	h, _ := newHATestHub(t, "mac-mini", rec, []config.SyncPeerConfig{
		{ID: "acer", Label: "Acer Predator", URL: "http://127.0.0.1:1"},
	})

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	rip, err := h.store.CreateRipple(state.Ripple{
		ID:         "rpl_acer_1",
		BotID:      "alpha",
		Title:      "Acer Feature Ripple",
		Goal:       "Ship feature",
		Status:     state.RippleStatusActive,
		OriginHost: "acer",
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}

	workerTask, err := h.store.CreateBotTask(state.BotTask{
		ID:             "tsk_acer_worker",
		BotID:          "alpha",
		Kind:           state.TaskKindWorker,
		Title:          "Refactor billing worker",
		Prompt:         "Refactor billing module",
		Status:         state.TaskStatusRunning,
		DeviceID:       "acer",
		OriginHost:     "acer",
		Delivery:       state.TaskDeliveryWake,
		Isolation:      "worktree",
		WorktreeBranch: "pebble/acer-billing",
		WorktreePath:   "/tmp/wt-acer-billing",
		Output:         "Updated schema and half of handlers",
		CreatedAt:      nowStr,
		UpdatedAt:      nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask(worker): %v", err)
	}
	rippleTask, err := h.store.CreateBotTask(state.BotTask{
		ID:         "tsk_acer_ripple",
		BotID:      "alpha",
		Kind:       state.TaskKindWorker,
		Title:      "Ripple worker on Acer",
		Prompt:     "Write tests",
		Status:     state.TaskStatusRunning,
		DeviceID:   "acer",
		OriginHost: "acer",
		RippleID:   rip.ID,
		Alias:      "tester",
		Role:       "worker",
		Delivery:   state.TaskDeliveryWake,
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask(ripple): %v", err)
	}
	crossBotTask, err := h.store.CreateBotTask(state.BotTask{
		ID:            "tsk_acer_xbot",
		BotID:         "beta",
		Kind:          state.TaskKindWorker,
		Title:         "Cross-bot research on Acer",
		Prompt:        "Inspect logs",
		Status:        state.TaskStatusRunning,
		DeviceID:      "acer",
		OriginHost:    "acer",
		ReplyToBotID:  "alpha",
		ReplyDelivery: "wake",
		Delivery:      state.TaskDeliveryReceipt,
		CreatedAt:     nowStr,
		UpdatedAt:     nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask(crossBot): %v", err)
	}

	// Start a local downstream task waiting on workerTask via waitForTaskDependencies.
	childTask, err := h.store.CreateBotTask(state.BotTask{
		ID:        "tsk_dep_downstream",
		BotID:     "alpha",
		Kind:      state.TaskKindWorker,
		Title:     "Deploy after billing refactor",
		Prompt:    "Deploy billing",
		Status:    state.TaskStatusQueued,
		DeviceID:  "local",
		Delivery:  state.TaskDeliverySilent,
		DependsOn: []string{workerTask.ID},
		CreatedAt: nowStr,
		UpdatedAt: nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask(child): %v", err)
	}
	depDone := make(chan error, 1)
	depCtx, depCancel := context.WithCancel(context.Background())
	defer depCancel()
	go func() {
		depDone <- h.waitForTaskDependencies(depCtx, childTask)
	}()

	// Trigger confirmed offline failover for "acer".
	res := h.HandlePeerHostOffline("acer")
	if res.Deduplicated {
		t.Fatal("expected first HandlePeerHostOffline not to be deduplicated")
	}

	// 1. All 3 Acer tasks must be paused_offline (NOT failed, NOT auto-rerun).
	for _, id := range []string{workerTask.ID, rippleTask.ID, crossBotTask.ID} {
		tk, ok, err := h.store.GetBotTask(id)
		if err != nil || !ok {
			t.Fatalf("GetBotTask(%s): ok=%v err=%v", id, ok, err)
		}
		if tk.Status != state.TaskStatusPausedOffline {
			t.Fatalf("task %s status = %q, want %q", id, tk.Status, state.TaskStatusPausedOffline)
		}
		if tk.RecoveryState != state.TaskRecoveryDeviceOffline {
			t.Fatalf("task %s recoveryState = %q, want %q", id, tk.RecoveryState, state.TaskRecoveryDeviceOffline)
		}
	}

	// 2. Downstream dependsOn task must enter waiting + waiting_dep_offline (NOT failed!).
	waitUntil(t, 3*time.Second, "downstream task paused for offline dependency", func() bool {
		tk, ok, _ := h.store.GetBotTask(childTask.ID)
		return ok && tk.Status == state.TaskStatusWaiting && tk.CurrentAction == "waiting_dep_offline"
	})

	// 3. Main Bot must be woken immediately with coalesced report including unlanded worktree warning.
	waitUntil(t, 3*time.Second, "main bot woken on peer offline", func() bool {
		mainN, _ := rec.counts()
		return mainN >= 1
	})
	_, taskCalls := rec.counts()
	if taskCalls != 0 {
		t.Fatalf("expected 0 blind sub-task auto-reruns on peer offline, got %d", taskCalls)
	}
	allPrompts := strings.Join(rec.prompts(), "\n---\n")
	for _, want := range []string{
		"Acer Predator",
		workerTask.ID,
		crossBotTask.ID,
		"pebble/acer-billing",
		"NOT automatically re-run",
	} {
		if !strings.Contains(allPrompts, want) {
			t.Fatalf("expected main bot wake prompt to contain %q, got:\n%s", want, allPrompts)
		}
	}
	// Verify the affected Ripple board also received the @coordinator offline interruption post.
	ripPosts, err := h.store.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 20})
	if err != nil || len(ripPosts) == 0 {
		t.Fatalf("expected offline interruption post on Ripple board %s, got len=%d err=%v", rip.ID, len(ripPosts), err)
	}
	if !strings.Contains(ripPosts[len(ripPosts)-1].Body, rippleTask.ID) || !strings.Contains(ripPosts[len(ripPosts)-1].Body, "@coordinator") {
		t.Fatalf("expected Ripple offline post to mention @coordinator and %s, got:\n%s", rippleTask.ID, ripPosts[len(ripPosts)-1].Body)
	}

	// 4. When upstream is later completed by main Bot / operator, downstream automatically unblocks!
	doneUpstream, _, _ := h.store.GetBotTask(workerTask.ID)
	doneUpstream.Status = state.TaskStatusCompleted
	doneUpstream.FinishedAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	if err := h.store.UpdateBotTask(doneUpstream); err != nil {
		t.Fatalf("UpdateBotTask(doneUpstream): %v", err)
	}
	h.notifyTaskWaiters(workerTask.ID)
	select {
	case depErr := <-depDone:
		if depErr != nil {
			t.Fatalf("expected downstream waitForTaskDependencies to succeed after upstream completed, got %v", depErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for downstream task to unblock after upstream completion")
	}
}

// TestWakeupScheduleCrossNodeSyncAndOfflineHostFailover verifies that a
// DeferredWakeup created on Node A is synced via EventLog to surviving Node B & C,
// and when Node A goes offline, a surviving host claims & fires the due wakeup
// exactly once to wake the main Bot.
func TestWakeupScheduleCrossNodeSyncAndOfflineHostFailover(t *testing.T) {
	t.Parallel()
	recA := newHARecordingHarness()
	recB := newHARecordingHarness()
	recC := newHARecordingHarness()

	nodeA, logA := newHATestHub(t, "node-a", recA, nil)
	nodeB, logB := newHATestHub(t, "node-b", recB, nil)
	nodeC, logC := newHATestHub(t, "node-c", recC, nil)
	// Keep the remote grace window longer than the simulated clock jump (+1m past FireAt)
	// so background wakeup sweepers on surviving peers do not preempt the explicit
	// offline-host sweep / EventLog claim sync under parallel test load.
	nodeB.SetWakeupRemoteGrace(5 * time.Minute)
	nodeC.SetWakeupRemoteGrace(5 * time.Minute)

	// Use a controllable clock so sync completes before the wakeup becomes due.
	baseNow := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() }
	nodeA.setNowFunc(nowFn)
	nodeB.setNowFunc(nowFn)
	nodeC.setNowFunc(nowFn)

	wk, err := nodeA.store.CreateDeferredWakeup(state.DeferredWakeup{
		ID:         "wk_failover_1",
		TargetKind: state.WakeupTargetBot,
		TargetID:   "alpha",
		WaitMode:   state.WakeupWaitModeAll,
		Prompt:     "Check production deploy after 15m",
		FireAt:     baseNow.Add(10 * time.Minute).Format(state.FixedWidthUTCFormat),
		Status:     state.WakeupStatusPending,
		OriginHost: "node-a",
		CreatedAt:  baseNow.Format(state.FixedWidthUTCFormat),
		UpdatedAt:  baseNow.Format(state.FixedWidthUTCFormat),
	})
	if err != nil {
		t.Fatalf("CreateDeferredWakeup: %v", err)
	}
	nodeA.publishMeshLedgerWakeup(wk)

	// Sync Node A -> Node B and Node A -> Node C via EventLog before FireAt arrives.
	ctx := context.Background()
	_, stBA := reconcileEventLogsPair(t, logA, logB)
	nodeB.SyncMeshLedgerFromStats(ctx, stBA)
	_, stCA := reconcileEventLogsPair(t, logA, logC)
	nodeC.SyncMeshLedgerFromStats(ctx, stCA)

	// Advance clock past FireAt and simulate Node A offline -> Node B fires directly.
	clockNanos.Store(baseNow.Add(11 * time.Minute).UnixNano())
	firedB := nodeB.SweepDueWakeupsForOfflineHost("node-a")
	if len(firedB) != 1 || firedB[0] != wk.ID {
		t.Fatalf("expected Node B to fire wakeup %s, got %v", wk.ID, firedB)
	}
	waitUntil(t, 3*time.Second, "Node B wakes main bot for due wakeup", func() bool {
		mainN, _ := recB.counts()
		return mainN >= 1
	})
	if !strings.Contains(strings.Join(recB.prompts(), "\n"), "Check production deploy after 15m") {
		t.Fatalf("expected Node B wake prompt to include wakeup reason, got %v", recB.prompts())
	}

	// Sync claim event from Node B -> Node C; Node C must NOT double-fire.
	_, stCB := reconcileEventLogsPair(t, logB, logC)
	nodeC.SyncMeshLedgerFromStats(ctx, stCB)
	firedC := nodeC.SweepDueWakeupsForOfflineHost("node-a")
	if len(firedC) != 0 {
		t.Fatalf("expected Node C to skip already-claimed wakeup, got fired=%v", firedC)
	}
	if mainC, _ := recC.counts(); mainC != 0 {
		t.Fatalf("expected 0 duplicate wakes on Node C, got %d", mainC)
	}
}

// TestClusterNodeRestartReconcilesWithoutBlindBatchRerun verifies P0 Rule 3:
// when a node in a cluster restarts/rejoins with leftover running/queued tasks
// from before a crash or power cut, it MUST NOT blindly batch-restart them;
// instead it pauses them in paused_offline and sends one coalesced main Bot wake.
func TestClusterNodeRestartReconcilesWithoutBlindBatchRerun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	storePath := filepath.Join(dir, "state", "sessions.json")
	store, err := state.NewStore(storePath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	_ = store.GetOrCreateHostID("acer")

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	taskIDs := []string{"tsk_pre_1", "tsk_pre_2", "tsk_pre_3", "tsk_pre_4", "tsk_pre_5"}
	for i, id := range taskIDs {
		status := state.TaskStatusRunning
		if i >= 3 {
			status = state.TaskStatusQueued
		}
		tk, err := store.CreateBotTask(state.BotTask{
			ID:         id,
			BotID:      "alpha",
			Kind:       state.TaskKindWorker,
			Title:      "Pre-crash task " + id,
			Prompt:     "Do work " + id,
			Status:     status,
			DeviceID:   "local",
			OriginHost: "acer",
			Delivery:   state.TaskDeliveryWake,
			CreatedAt:  nowStr,
			UpdatedAt:  nowStr,
		})
		if err != nil {
			t.Fatalf("CreateBotTask(%s): %v", id, err)
		}
		if status == state.TaskStatusRunning {
			if err := store.UpsertInFlightRun(state.InFlightRun{
				RunID:     "run-" + id,
				OwnerKind: state.InFlightOwnerTask,
				OwnerID:   id,
				BotID:     "alpha",
				Harness:   "hafake",
				Prompt:    tk.Prompt,
				Status:    state.InFlightStatusRunning,
				CreatedAt: nowStr,
				UpdatedAt: nowStr,
			}); err != nil {
				t.Fatalf("UpsertInFlightRun(%s): %v", id, err)
			}
		}
	}
	_ = store.Close()

	// Reopen store and boot Hub in cluster mode (Sync.Peers configured).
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
				{ID: "mac-mini", Label: "Mac mini", URL: "http://127.0.0.1:1"},
			},
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "hafake", Workspace: ws},
		},
	}
	h := New(cfg, store2, nil, reg)
	h.setTaskWakeCoalesceWindow(-1)
	defer h.Close()

	// Wait for the single coalesced main Bot wake.
	waitUntil(t, 3*time.Second, "single coalesced main bot wake after cluster restart", func() bool {
		mainN, _ := rec.counts()
		return mainN >= 1
	})

	// Wait briefly via timer to verify no stray sub-tasks auto-restart.
	tWait := time.NewTimer(100 * time.Millisecond)
	<-tWait.C

	mainCalls, taskCalls := rec.counts()
	if taskCalls != 0 {
		t.Fatalf("expected 0 blindly restarted sub-tasks on cluster rejoin, got %d", taskCalls)
	}
	if mainCalls != 1 {
		t.Fatalf("expected exactly 1 coalesced main bot wake, got %d", mainCalls)
	}
	for _, id := range taskIDs {
		tk, ok, err := store2.GetBotTask(id)
		if err != nil || !ok {
			t.Fatalf("GetBotTask(%s): ok=%v err=%v", id, ok, err)
		}
		if tk.Status != state.TaskStatusPausedOffline {
			t.Fatalf("task %s status = %q, want %q", id, tk.Status, state.TaskStatusPausedOffline)
		}
		if tk.RecoveryState != state.TaskRecoveryDeviceOffline {
			t.Fatalf("task %s recoveryState = %q, want %q", id, tk.RecoveryState, state.TaskRecoveryDeviceOffline)
		}
	}
	prompt := rec.prompts()[0]
	for _, id := range taskIDs {
		if !strings.Contains(prompt, id) {
			t.Fatalf("expected coalesced wake prompt to list %s, got:\n%s", id, prompt)
		}
	}
}

// TestLedgerMergePausedOfflineNeverRegressesCompletedOrCancelled verifies that
// an incoming paused_offline snapshot NEVER overwrites a locally completed or
// cancelled task, even if the paused_offline timestamp is strictly newer.
func TestLedgerMergePausedOfflineNeverRegressesCompletedOrCancelled(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "state", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	older := "2026-12-31T10:00:00.000000000Z"
	newer := "2026-12-31T10:05:00.000000000Z"
	for _, tc := range []struct {
		id     string
		status string
	}{
		{id: "tsk_term_completed", status: state.TaskStatusCompleted},
		{id: "tsk_term_cancelled", status: state.TaskStatusCancelled},
	} {
		_, err := store.CreateBotTask(state.BotTask{
			ID:         tc.id,
			BotID:      "alpha",
			Kind:       state.TaskKindWorker,
			Title:      tc.id,
			Prompt:     "work",
			Status:     tc.status,
			DeviceID:   "mac-mini",
			OriginHost: "mac-mini",
			CreatedAt:  older,
			UpdatedAt:  older,
			FinishedAt: older,
		})
		if err != nil {
			t.Fatalf("CreateBotTask(%s): %v", tc.id, err)
		}
		changed, err := store.UpsertSyncedBotTask(state.BotTask{
			ID:            tc.id,
			BotID:         "alpha",
			Kind:          state.TaskKindWorker,
			Title:         tc.id,
			Prompt:        "work",
			Status:        state.TaskStatusPausedOffline,
			RecoveryState: state.TaskRecoveryDeviceOffline,
			DeviceID:      "acer",
			OriginHost:    "acer",
			CreatedAt:     older,
			UpdatedAt:     newer,
		})
		if err != nil {
			t.Fatalf("UpsertSyncedBotTask(%s): %v", tc.id, err)
		}
		if changed {
			t.Fatalf("expected paused_offline to be rejected for %s task, got changed=true", tc.status)
		}
		got, ok, _ := store.GetBotTaskFresh(tc.id)
		if !ok || got.Status != tc.status {
			t.Fatalf("task %s regressed to %q, want %q", tc.id, got.Status, tc.status)
		}
	}
}

// TestClusterRestartReconcilesBeforeWakingMainBot verifies P0 Rule 3 startup
// ordering: when a cluster node restarts with pre-crash tasks, it waits for
// first-round EventLog reconciliation before waking the main Bot, adopts tasks
// already completed or taken over by a surviving peer, and ONLY wakes the main
// Bot with the remaining paused_offline tasks.
func TestClusterRestartReconcilesBeforeWakingMainBot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	storePath := filepath.Join(dir, "state", "sessions.json")

	// Seed surviving peer ("mac-mini") where tsk_done was completed and tsk_taken was taken over.
	survRec := newHARecordingHarness()
	survHub, survLog := newHATestHub(t, "mac-mini", survRec, []config.SyncPeerConfig{
		{ID: "acer", Label: "Acer", URL: "http://127.0.0.1:1"},
	})
	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	for _, tk := range []state.BotTask{
		{
			ID: "tsk_rec_done", BotID: "alpha", Kind: state.TaskKindWorker, Title: "Done on Mac mini",
			Prompt: "work", Status: state.TaskStatusCompleted, DeviceID: "mac-mini", OriginHost: "mac-mini",
			CreatedAt: nowStr, UpdatedAt: nowStr, FinishedAt: nowStr,
		},
		{
			ID: "tsk_rec_taken", BotID: "alpha", Kind: state.TaskKindWorker, Title: "Taken over on Mac mini",
			Prompt: "work", Status: state.TaskStatusRunning, DeviceID: "mac-mini", OriginHost: "mac-mini",
			CreatedAt: nowStr, UpdatedAt: nowStr,
		},
	} {
		if _, err := survHub.store.CreateBotTask(tk); err != nil {
			t.Fatalf("surv CreateBotTask(%s): %v", tk.ID, err)
		}
		survHub.publishMeshLedgerTask(tk)
	}

	// Seed pre-crash DB on restarting node ("acer") with 3 running tasks.
	preStore, err := state.NewStore(storePath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	_ = preStore.GetOrCreateHostID("acer")
	for _, id := range []string{"tsk_rec_done", "tsk_rec_taken", "tsk_rec_still_paused"} {
		if _, err := preStore.CreateBotTask(state.BotTask{
			ID: id, BotID: "alpha", Kind: state.TaskKindWorker, Title: id, Prompt: "work",
			Status: state.TaskStatusRunning, DeviceID: "local", OriginHost: "acer",
			Delivery: state.TaskDeliveryWake, CreatedAt: nowStr, UpdatedAt: nowStr,
		}); err != nil {
			t.Fatalf("preStore CreateBotTask(%s): %v", id, err)
		}
	}
	_ = preStore.Close()

	// Reboot Acer in cluster mode and immediately attach EventLog + reconcile with Mac mini.
	store2, err := state.NewStore(storePath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer store2.Close()

	_, acerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	rec := newHARecordingHarness()
	reg := harness.NewRegistry()
	reg.Register(rec)
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   storePath,
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "mac-mini", Label: "Mac mini", URL: "http://127.0.0.1:1"},
			},
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "hafake", Workspace: ws},
		},
	}
	h := NewWithOptions(cfg, store2, nil, reg, HubOptions{
		ClusterReconcileTimeout: 5 * time.Second,
	})
	h.setTaskWakeCoalesceWindow(-1)
	defer h.Close()
	acerLog, err := h.OpenEventLog(filepath.Join(dir, "state", "eventlog.db"), acerPriv)
	if err != nil {
		t.Fatalf("OpenEventLog: %v", err)
	}
	defer acerLog.Close()

	// Reconcile EventLog with surviving peer and signal completion.
	reconcileEventLogsPair(t, acerLog, survLog)
	h.SyncMeshLedger(context.Background())
	h.SignalClusterReconciled()

	waitUntil(t, 3*time.Second, "single filtered main bot wake after reconciliation", func() bool {
		mainN, _ := rec.counts()
		return mainN >= 1
	})
	mainN, taskN := rec.counts()
	if taskN != 0 {
		t.Fatalf("expected 0 auto-restarted tasks, got %d", taskN)
	}
	if mainN != 1 {
		t.Fatalf("expected 1 coalesced main bot wake, got %d", mainN)
	}
	prompt := rec.prompts()[0]
	if !strings.Contains(prompt, "tsk_rec_still_paused") {
		t.Fatalf("expected wake prompt to include still-paused task, got:\n%s", prompt)
	}
	if strings.Contains(prompt, "tsk_rec_done") || strings.Contains(prompt, "tsk_rec_taken") {
		t.Fatalf("expected wake prompt to exclude already completed/taken-over tasks, got:\n%s", prompt)
	}
	doneTk, _, _ := store2.GetBotTaskFresh("tsk_rec_done")
	if doneTk.Status != state.TaskStatusCompleted {
		t.Fatalf("expected tsk_rec_done to adopt completed status, got %q", doneTk.Status)
	}
	takenTk, _, _ := store2.GetBotTaskFresh("tsk_rec_taken")
	if takenTk.Status != state.TaskStatusRunning || takenTk.OriginHost != "mac-mini" {
		t.Fatalf("expected tsk_rec_taken to adopt surviving peer state, got status=%q origin=%q", takenTk.Status, takenTk.OriginHost)
	}
}
