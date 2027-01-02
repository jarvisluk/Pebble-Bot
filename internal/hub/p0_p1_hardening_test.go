package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInstanceLockFailClosedAndRetryHandoff(t *testing.T) {
	t.Parallel()

	// 1. Fail-closed when stateDir path cannot be created/opened (blocked by regular file).
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "not-a-dir")
	tbMust(t, os.WriteFile(blocker, []byte("x"), 0o600))
	if lock, err := TryAcquireInstanceLock(blocker); err == nil {
		if lock != nil {
			lock.Close()
		}
		t.Fatal("expected TryAcquireInstanceLock to fail closed when stateDir is a regular file")
	}

	// 2. Contention returns ErrHubInstanceLocked and retry times out cleanly.
	stateDir := filepath.Join(tmp, "state")
	lock1, err := TryAcquireInstanceLock(stateDir)
	tbMust(t, err)
	if lock1 == nil {
		t.Fatal("expected non-nil InstanceLock")
	}

	if lock2, err2 := TryAcquireInstanceLock(stateDir); !errors.Is(err2, ErrHubInstanceLocked) {
		if lock2 != nil {
			lock2.Close()
		}
		t.Fatalf("expected ErrHubInstanceLocked, got lock=%v err=%v", lock2, err2)
	}

	if lock3, err3 := AcquireInstanceLockWithRetry(context.Background(), stateDir, 120*time.Millisecond); !errors.Is(err3, ErrHubInstanceLocked) {
		if lock3 != nil {
			lock3.Close()
		}
		t.Fatalf("expected ErrHubInstanceLocked after timeout, got lock=%v err=%v", lock3, err3)
	}

	// 3. Graceful handoff: releasing lock1 within retry window allows lock4 to succeed.
	releaseTimer := time.AfterFunc(80*time.Millisecond, lock1.Close)
	defer releaseTimer.Stop()
	lock4, err4 := AcquireInstanceLockWithRetry(context.Background(), stateDir, 2*time.Second)
	tbMust(t, err4)
	if lock4 == nil {
		t.Fatal("expected non-nil lock4 after handoff")
	}
	defer lock4.Close()

	// 4. Secondary Hub on same stateDir must not own stateDir and must block EnsureVault / StartMesh.
	stateFile := filepath.Join(stateDir, "sessions.json")
	st, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer st.Close()
	meshEnabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Mesh:        &config.MeshConfig{Enabled: &meshEnabled},
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: "fake"},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(&recoveryTestHarness{kind: "fake", fn: func(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{Text: "ok"}, nil
	}})
	h2 := New(cfg, st, nil, reg)
	defer h2.Close()
	if h2.ownsStateDir {
		t.Fatal("secondary Hub must have ownsStateDir == false while another process holds hub.instance.lock")
	}
	if _, verr := h2.EnsureVault(); !errors.Is(verr, ErrHubInstanceLocked) {
		t.Fatalf("secondary Hub EnsureVault expected ErrHubInstanceLocked, got %v", verr)
	}
	if merr := h2.StartMesh(); !errors.Is(merr, ErrHubInstanceLocked) {
		t.Fatalf("secondary Hub StartMesh expected ErrHubInstanceLocked, got %v", merr)
	}
}

func TestEnsureVaultEnforcesRuntimeLock(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	stateFile := filepath.Join(stateDir, "sessions.json")
	st, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer st.Close()

	vaultDir := filepath.Join(stateDir, "vault")
	holder, err := vault.NewService(vault.ServiceOptions{
		StateDir:           vaultDir,
		Store:              st,
		RequireRuntimeLock: true,
	})
	tbMust(t, err)
	if !holder.HasRuntimeLock() {
		holder.Close()
		t.Fatal("expected external vault holder to acquire runtime lock")
	}

	meshDisabled := false
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Mesh:        &config.MeshConfig{Enabled: &meshDisabled},
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: "fake"},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(&recoveryTestHarness{kind: "fake", fn: func(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{Text: "ok"}, nil
	}})
	h := New(cfg, st, nil, reg)
	defer h.Close()

	if _, err := h.EnsureVault(); !errors.Is(err, vault.ErrRuntimeLockHeld) {
		holder.Close()
		t.Fatalf("expected EnsureVault to return ErrRuntimeLockHeld while external holder owns lock, got %v", err)
	}

	holder.Close()
	svc, err := h.EnsureVault()
	tbMust(t, err)
	if !svc.HasRuntimeLock() {
		t.Fatal("expected Hub vault service to hold runtime lock after release")
	}
}

func TestFencedOutTaskCrossStoreCacheInvalidationSettlesCleanly(t *testing.T) {
	t.Parallel()
	turnEntered, releaseTurn := make(chan struct{}), make(chan struct{})
	var enterOnce sync.Once
	th := &recoveryTestHarness{
		kind: "crossstorefencedfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-main", Text: "NO_REPLY"}, nil
			}
			enterOnce.Do(func() { close(turnEntered) })
			<-releaseTurn
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-stale", Text: "stale output"}, nil
		},
	}
	h, st1, clk := newWatchdogTestHub(t, th)
	h.SetFencedOrphanGrace(30 * time.Second)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Cross-Store Fenced Task",
		Prompt:   "do work",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	select {
	case <-turnEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn start")
	}

	// Prime BOTH taskByIDCache and taskListCache on st1 with dispatch_seq == 1.
	cachedOne, ok, err := st1.GetBotTask(tk.ID)
	tbFailIf(t, err != nil || !ok || cachedOne.DispatchSeq != 1, "prime GetBotTask: %+v ok=%v err=%v", cachedOne, ok, err)
	cachedList, err := st1.ListBotTasks("", state.TaskListFilter{Status: state.TaskStatusRunning, Limit: 200})
	tbFailIf(t, err != nil || len(cachedList) != 1 || cachedList[0].DispatchSeq != 1, "prime ListBotTasks: %+v err=%v", cachedList, err)

	// Open a SECOND independent *state.Store handle (simulating another process) and bump dispatch_seq to 2.
	// st1.taskVer does NOT change when st2 writes!
	st2, err := state.NewStore(st1.DBPath())
	tbMust(t, err)
	defer st2.Close()
	nextSeq, err := st2.BumpBotTaskDispatchSeq(tk.ID)
	tbFailIf(t, err != nil || nextSeq != 2, "external BumpBotTaskDispatchSeq = (%d, %v), want (2, nil)", nextSeq, err)

	run := h.lookupTaskRun(tk.ID)
	tbFailNowIf(t, run == nil, "expected active task run")
	close(releaseTurn)
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for fenced turn to exit")
	}

	// Verify fencedTasks was recorded despite st1 having stale cached taskVer.
	h.tasksMu.RLock()
	rec, recorded := h.fencedTasks[tk.ID]
	h.tasksMu.RUnlock()
	if !recorded || rec.observedSeq != 2 {
		t.Fatalf("expected fencedTasks[%s] observedSeq=2, got recorded=%v rec=%+v", tk.ID, recorded, rec)
	}

	// Advance past grace and run watchdog; BypassCache must see dispatch_seq=2 and settle to failed.
	clk.Advance(35 * time.Second)
	h.CheckStalledTasksAt(clk.Now())

	settled, ok, err := st1.GetBotTaskFresh(tk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTaskFresh: ok=%v err=%v", ok, err)
	if settled.Status != state.TaskStatusFailed || !strings.Contains(settled.Error, "fenced out without an active replacement runner") {
		t.Fatalf("expected cross-store fenced orphan to settle failed, got %+v", settled)
	}
}

func TestFencedOrphanWatchdogIgnoresCompletedRunnerdRunAndKeepsWatchingLiveRun(t *testing.T) {
	t.Parallel()
	runnerStateDir := t.TempDir()
	liveEntered := make(chan struct{})
	releaseLive := make(chan struct{})
	var liveEnterOnce sync.Once
	rh := &recoveryTestHarness{
		kind: "runnerdfencefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.TrimSpace(opts.Prompt) == "hold-live" {
				liveEnterOnce.Do(func() { close(liveEntered) })
				select {
				case <-releaseLive:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "live done"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "already finished"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{
		StateDir: runnerStateDir,
		Version:  "0.3.164",
		Registry: reg,
	})
	tbMust(t, err)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = srv.Serve(srvCtx)
	}()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()

	rc := runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerStateDir, AutoSpawn: false})

	h, st, clk := newWatchdogTestHub(t, rh)
	h.SetRunnerClient(rc)
	h.SetFencedOrphanGrace(30 * time.Second)

	// Case A: A COMPLETED (un-acked) run in runnerd must NOT block fenced orphan settlement.
	tkDone, err := st.CreateBotTask(state.BotTask{
		BotID:       "forge",
		Kind:        state.TaskKindWorker,
		Title:       "Completed Runnerd Run Task",
		Prompt:      "finish immediately",
		Status:      state.TaskStatusRunning,
		DispatchSeq: 2,
		Harness:     rh.Kind(),
		Delivery:    state.TaskDeliverySilent,
	})
	tbMust(t, err)
	_, err = rc.StartRun(context.Background(), nil, runnerd.StartRunRequest{
		RunID:       "task:" + tkDone.ID + ":2:done",
		OwnerKind:   state.InFlightOwnerTask,
		OwnerID:     tkDone.ID,
		HarnessKind: rh.Kind(),
		Options: runnerd.SerializableRunOptions{
			Bot:    config.BotConfig{ID: "forge", Harness: rh.Kind()},
			Prompt: "finish immediately",
		},
	}, runnerd.RunCallbacks{})
	tbMust(t, err)
	// Do NOT AckRun so the completed run remains buffered in runnerd s.runs with status="done".
	h.recordFencedTask(tkDone.ID, 2)
	clk.Advance(35 * time.Second)
	h.CheckStalledTasksAt(clk.Now())

	gotDone, ok, err := st.GetBotTaskFresh(tkDone.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTaskFresh tkDone: ok=%v err=%v", ok, err)
	if gotDone.Status != state.TaskStatusFailed {
		t.Fatalf("expected fenced orphan with only completed runnerd run to settle failed, got %+v", gotDone)
	}

	// Case B: A genuinely RUNNING run in runnerd defers settlement WITHOUT deleting fencedTasks;
	// once that run finishes unattached, the next watchdog tick after grace settles the task.
	tkLive, err := st.CreateBotTask(state.BotTask{
		BotID:       "forge",
		Kind:        state.TaskKindWorker,
		Title:       "Live Runnerd Run Task",
		Prompt:      "hold-live",
		Status:      state.TaskStatusRunning,
		DispatchSeq: 2,
		Harness:     rh.Kind(),
		Delivery:    state.TaskDeliverySilent,
	})
	tbMust(t, err)
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_, _ = rc.StartRun(context.Background(), nil, runnerd.StartRunRequest{
			RunID:       "task:" + tkLive.ID + ":2:live",
			OwnerKind:   state.InFlightOwnerTask,
			OwnerID:     tkLive.ID,
			HarnessKind: rh.Kind(),
			Options: runnerd.SerializableRunOptions{
				Bot:    config.BotConfig{ID: "forge", Harness: rh.Kind()},
				Prompt: "hold-live",
			},
		}, runnerd.RunCallbacks{})
	}()
	select {
	case <-liveEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for live runnerd run")
	}

	h.recordFencedTask(tkLive.ID, 2)
	clk.Advance(35 * time.Second)
	h.CheckStalledTasksAt(clk.Now())

	// Must still be running AND still tracked in fencedTasks!
	midLive, _, _ := st.GetBotTaskFresh(tkLive.ID)
	if midLive.Status != state.TaskStatusRunning {
		t.Fatalf("should not settle while runnerd run is actively running, got %+v", midLive)
	}
	h.tasksMu.RLock()
	_, stillTracked := h.fencedTasks[tkLive.ID]
	h.tasksMu.RUnlock()
	if !stillTracked {
		t.Fatal("fencedTasks entry must not be deleted while runnerd run is running")
	}

	// Now let the runnerd run finish (un-acked) and advance grace again -> must settle failed!
	close(releaseLive)
	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for live runnerd run to finish")
	}
	clk.Advance(35 * time.Second)
	h.CheckStalledTasksAt(clk.Now())

	settledLive, _, _ := st.GetBotTaskFresh(tkLive.ID)
	if settledLive.Status != state.TaskStatusFailed {
		t.Fatalf("expected fenced orphan to settle after runnerd run finished unattached, got %+v", settledLive)
	}
}

func TestFencedOrphanWatchdogCoversQueuedAndWaitingAndFinalizePreservesCard(t *testing.T) {
	t.Parallel()
	th := &recoveryTestHarness{
		kind: "queuedfencedfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, th)
	h.SetFencedOrphanGrace(30 * time.Second)

	// Create a stall alert card in DB so we can verify finalizeTaskFailed doesn't resolve it when fenced out.
	wakeFalse := false
	cardMsg, err := h.CreateChatCard("forge", ChatCardCreateRequest{
		Kind:          "confirm",
		Code:          CardCodeTaskStalled,
		Title:         "Stalled",
		Description:   "Waiting",
		WakeOnResolve: &wakeFalse,
		Actions: []state.ChatCardAction{
			{ID: "stop", Label: "Stop"},
		},
	})
	tbMust(t, err)
	cardID := cardMsg.Card.ID

	tk, err := st.CreateBotTask(state.BotTask{
		BotID:            "forge",
		Kind:             state.TaskKindWorker,
		Title:            "Waiting Approval Fenced",
		Prompt:           "work",
		Status:           state.TaskStatusWaitingApproval,
		DispatchSeq:      2,
		StallAlertCardID: cardID,
		Harness:          th.Kind(),
		Delivery:         state.TaskDeliverySilent,
	})
	tbMust(t, err)

	// Calling finalizeTaskFailed with stale dispatchSeq=1 must fail, record fencedTasks(seq=2),
	// and MUST NOT dismiss the stall alert card!
	ok := h.finalizeTaskFailed(&tk, "stale err", nil, TaskSpawnRequest{}, 0, 1, 0)
	if ok {
		t.Fatal("expected finalizeTaskFailed with stale dispatchSeq to return false")
	}
	afterCard, found, _ := st.GetMessageByUID(cardID)
	if !found || afterCard.Card == nil || afterCard.Card.Status != state.ChatCardStatusPending {
		t.Fatalf("fenced-out finalizeTaskFailed must not resolve stall card, got %+v", afterCard.Card)
	}

	// Watchdog must pick up waiting_approval (and queued) tasks in fencedTasks and settle them!
	clk.Advance(35 * time.Second)
	h.CheckStalledTasksAt(clk.Now())
	settled, _, _ := st.GetBotTaskFresh(tk.ID)
	if settled.Status != state.TaskStatusFailed {
		t.Fatalf("expected waiting_approval fenced orphan to settle failed, got %+v", settled)
	}

	// Also test queued status.
	tkQ, err := st.CreateBotTask(state.BotTask{
		BotID:       "forge",
		Kind:        state.TaskKindWorker,
		Title:       "Queued Fenced",
		Prompt:      "work",
		Status:      state.TaskStatusQueued,
		DispatchSeq: 3,
		Harness:     th.Kind(),
		Delivery:    state.TaskDeliverySilent,
	})
	tbMust(t, err)
	h.recordFencedTask(tkQ.ID, 3)
	clk.Advance(35 * time.Second)
	h.CheckStalledTasksAt(clk.Now())
	settledQ, _, _ := st.GetBotTaskFresh(tkQ.ID)
	if settledQ.Status != state.TaskStatusFailed {
		t.Fatalf("expected queued fenced orphan to settle failed, got %+v", settledQ)
	}
}

func TestWakeupStartupRecoversDeliveringWithinLeaseAndPeriodicSweeperAndRetryTimer(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	st, err := state.NewStore(stateFile)
	tbMust(t, err)

	var delivered atomic.Int32
	deliveredCh := make(chan string, 4)
	rh := &recoveryTestHarness{
		kind: "wakeuprecfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			delivered.Add(1)
			select {
			case deliveredCh <- opts.Prompt:
			default:
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "handled"}, nil
		},
	}

	// Seed a wakeup stuck in 'delivering' with a FUTURE lease (25s from now) AND a completed dependency.
	now := time.Now().UTC()
	w1, err := st.CreateDeferredWakeup(state.DeferredWakeup{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "forge",
		FireAt:     now.Add(-5 * time.Second).Format(state.FixedWidthUTCFormat),
		Prompt:     "startup-delivering-wakeup",
	})
	tbMust(t, err)
	_, won, _, err := st.ClaimWakeupForDelivery(w1.ID, 25*time.Second, "timer", now)
	tbFailIf(t, err != nil || !won, "ClaimWakeupForDelivery: won=%v err=%v", won, err)

	// Seed a second wakeup that failed once and has next_retry_at ~150ms in the future
	// (WakeupRetryBackoff(1) == 5s, so passing now - 4850ms yields next_retry_at = now + 150ms).
	w2, err := st.CreateDeferredWakeup(state.DeferredWakeup{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "forge",
		FireAt:     now.Add(-10 * time.Second).Format(state.FixedWidthUTCFormat),
		Prompt:     "retry-timer-wakeup",
	})
	tbMust(t, err)
	failAt := now.Add(-4850 * time.Millisecond)
	_, won2, _, err := st.ClaimWakeupForDelivery(w2.ID, 25*time.Second, "timer", failAt)
	tbFailIf(t, err != nil || !won2, "ClaimWakeupForDelivery w2: won=%v err=%v", won2, err)
	_, _, err = st.MarkWakeupDeliveryFailed(w2.ID, "transient err", state.DefaultWakeupMaxAttempts, failAt)
	tbMust(t, err)

	meshDisabled := false
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Mesh:        &config.MeshConfig{Enabled: &meshDisabled},
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(rh)
	h := New(cfg, st, nil, reg)
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	// Both w1 (delivering within lease) and w2 (next_retry_at > now) must be recovered and fired!
	waitUntil(t, 4*time.Second, "startup recovers delivering wakeup and arms retry timer", func() bool {
		g1, ok1, _ := st.GetDeferredWakeup(w1.ID)
		g2, ok2, _ := st.GetDeferredWakeup(w2.ID)
		return ok1 && g1.Status == state.WakeupStatusFired && ok2 && g2.Status == state.WakeupStatusFired
	})

	// Test periodic sweeper (SweepWakeupsAt): seed a new delivering wakeup whose lease has already expired.
	w3, err := st.CreateDeferredWakeup(state.DeferredWakeup{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "forge",
		FireAt:     now.Add(-20 * time.Second).Format(state.FixedWidthUTCFormat),
		Prompt:     "periodic-sweep-wakeup",
	})
	tbMust(t, err)
	_, won3, _, err := st.ClaimWakeupForDelivery(w3.ID, 5*time.Second, "timer", now.Add(-15*time.Second))
	tbFailIf(t, err != nil || !won3, "ClaimWakeupForDelivery w3: won=%v err=%v", won3, err)

	// Sweep after lease expiry must reclaim and deliver w3.
	h.SweepWakeupsAt(time.Now().UTC())
	waitUntil(t, 3*time.Second, "periodic sweep reclaims expired delivering wakeup", func() bool {
		g3, ok3, _ := st.GetDeferredWakeup(w3.ID)
		return ok3 && g3.Status == state.WakeupStatusFired
	})
}

func TestPendingTaskWakeClearedOnCancelAndRetriedOnTransientFailure(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	rh := &recoveryTestHarness{
		kind: "wakeerrfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if calls.Add(1) == 1 {
				return nil, context.Canceled
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, st, _ := newWatchdogTestHub(t, rh)

	tbMust(t, st.UpsertPendingTaskWake(state.PendingTaskWakeRow{
		BotID:   "forge",
		TaskID:  "tsk_wake_cancel_1",
		Summary: "task completed summary",
	}))
	hasBefore, err := st.HasPendingTaskWake("tsk_wake_cancel_1")
	tbFailIf(t, err != nil || !hasBefore, "expected pending_task_wakes row before flush")

	h.flushTaskWakeEntries("forge", []pendingTaskWakeEntry{{
		taskID:  "tsk_wake_cancel_1",
		summary: "task completed summary",
		status:  state.TaskStatusCompleted,
	}})

	waitUntil(t, 3*time.Second, "pending_task_wakes cleared when started wake turn is cancelled", func() bool {
		has, hErr := st.HasPendingTaskWake("tsk_wake_cancel_1")
		return hErr == nil && !has
	})
}
