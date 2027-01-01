package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSecondaryHubSameStateDirSkipsStartupRecoveryWhilePrimaryLive(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	rh := &recoveryTestHarness{
		kind: "instancelockfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := calls.Add(1)
			if n == 1 {
				close(started)
				select {
				case <-release:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-1", Text: "primary finished cleanly"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-2", Text: "recovered after real restart"}, nil
		},
	}

	makeCfg := func() *config.HubConfig {
		meshDisabled := false
		return &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			Mesh:        &config.MeshConfig{Enabled: &meshDisabled},
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
			},
		}
	}

	st1, err := state.NewStore(stateFile)
	tbMust(t, err)
	reg1 := harness.NewRegistry()
	reg1.Register(rh)
	h1 := New(makeCfg(), st1, nil, reg1)

	tk, err := h1.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Primary Task",
		Prompt:   "run primary work",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for primary task to start")
	}
	waitUntil(t, 3*time.Second, "inflight run written by primary hub", func() bool {
		rows, rErr := st1.ListRunningInFlightRuns()
		return rErr == nil && len(rows) == 1 && rows[0].OwnerID == tk.ID
	})

	// Instantiate a second Hub pointing at the exact same stateFile while h1 is still alive.
	// The state-directory ownership lock must prevent h2 from running startup recovery/settlement.
	st2, err := state.NewStore(stateFile)
	tbMust(t, err)
	reg2 := harness.NewRegistry()
	reg2.Register(rh)
	h2 := New(makeCfg(), st2, nil, reg2)
	h2.Close()
	_ = st2.Close()

	// Verify h1's running task was completely untouched.
	mid, ok, err := st1.GetBotTask(tk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask after secondary hub: ok=%v err=%v", ok, err)
	if mid.Status != state.TaskStatusRunning || mid.DispatchSeq != 1 || mid.RecoveryState != "" {
		t.Fatalf("secondary Hub corrupted primary task: status=%q dispatchSeq=%d recoveryState=%q", mid.Status, mid.DispatchSeq, mid.RecoveryState)
	}
	if calls.Load() != 1 {
		t.Fatalf("secondary Hub must not spawn a recovery run, got calls=%d", calls.Load())
	}

	// Primary task completes cleanly without being fenced out.
	close(release)
	doneTk, err := h1.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)
	if doneTk.Status != state.TaskStatusCompleted || doneTk.Output != "primary finished cleanly" || doneTk.DispatchSeq != 1 {
		t.Fatalf("primary task failed to complete cleanly: %+v", doneTk)
	}

	// Seed an interrupted task and close h1; a subsequent h3 MUST acquire the lock and recover it.
	tk2, err := st1.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Interrupted Task",
		Prompt:   "resume after restart",
		Status:   state.TaskStatusRunning,
		Harness:  rh.Kind(),
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	tbMust(t, st1.UpsertInFlightRun(state.InFlightRun{
		RunID:     "task:" + tk2.ID + ":1:abc",
		OwnerKind: state.InFlightOwnerTask,
		OwnerID:   tk2.ID,
		BotID:     "forge",
		Harness:   rh.Kind(),
		Prompt:    "resume after restart",
		Status:    state.InFlightStatusRunning,
	}))
	h1.Close()
	_ = st1.Close()

	st3, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer st3.Close()
	reg3 := harness.NewRegistry()
	reg3.Register(rh)
	h3 := New(makeCfg(), st3, nil, reg3)
	defer h3.Close()

	waitUntil(t, 5*time.Second, "hub after clean shutdown acquires lock and recovers interrupted task", func() bool {
		got, gOk, gErr := st3.GetBotTask(tk2.ID)
		return gErr == nil && gOk && got.Status == state.TaskStatusCompleted && got.Output == "recovered after real restart"
	})
}

func TestFencedOutTaskWithoutReplacementRunnerSettlesCleanlyInsteadOfZombie(t *testing.T) {
	t.Parallel()
	turnEntered, releaseTurn := make(chan struct{}), make(chan struct{})
	var enterOnce sync.Once
	th := &recoveryTestHarness{
		kind: "fencedorphanfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-main", Text: "NO_REPLY"}, nil
			}
			enterOnce.Do(func() { close(turnEntered) })
			<-releaseTurn
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-stale", Text: "stale output"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, th)
	h.SetFencedOrphanGrace(30 * time.Second)

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Fenced Orphan Candidate",
		Prompt:   "do work",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	select {
	case <-turnEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn start")
	}

	run := h.lookupTaskRun(tk.ID)
	tbFailNowIf(t, run == nil, "expected active task run")

	// Simulate phantom external dispatch_seq bump with no replacement runner.
	nextSeq, err := st.BumpBotTaskDispatchSeq(tk.ID)
	tbFailIf(t, err != nil || nextSeq != 2, "BumpBotTaskDispatchSeq = (%d, %v), want (2, nil)", nextSeq, err)

	close(releaseTurn)
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for fenced turn to exit")
	}

	// Strict fencing holds immediately after exit (stale output rejected, row untouched).
	immediate, ok, err := st.GetBotTask(tk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask: ok=%v err=%v", ok, err)
	if immediate.Status != state.TaskStatusRunning || immediate.DispatchSeq != 2 || immediate.Output != "" {
		t.Fatalf("immediate post-fence state unexpected: %+v", immediate)
	}

	// Before grace expires, watchdog must NOT settle prematurely.
	clk.Advance(10 * time.Second)
	h.CheckStalledTasksAt(clk.Now())
	stillRunning, _, _ := st.GetBotTask(tk.ID)
	if stillRunning.Status != state.TaskStatusRunning {
		t.Fatalf("fenced orphan settled before grace window: %+v", stillRunning)
	}

	// Once grace expires with still no active replacement runner, watchdog settles it to failed.
	clk.Advance(25 * time.Second)
	h.CheckStalledTasksAt(clk.Now())

	settled, ok, err := st.GetBotTask(tk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask after orphan settlement: ok=%v err=%v", ok, err)
	if settled.Status != state.TaskStatusFailed || !strings.Contains(settled.Error, "fenced out without an active replacement runner") || settled.FinishedAt == "" {
		t.Fatalf("expected fenced orphan to settle to failed, got: %+v", settled)
	}
	rows, _ := st.ListRunningInFlightRuns()
	if len(rows) != 0 {
		t.Fatalf("expected inflight_runs cleared for settled fenced orphan, got: %+v", rows)
	}

	sawCompleted := false
drain:
	for {
		select {
		case ev := <-subCh:
			if ev.Type == "task_completed" {
				if p, ok := ev.Payload.(state.BotTask); ok && p.ID == tk.ID && p.Status == state.TaskStatusFailed {
					sawCompleted = true
				}
			}
		default:
			break drain
		}
	}
	if !sawCompleted {
		t.Fatal("expected task_completed SSE event when fenced orphan settled")
	}
}

func TestRemoteLiveTaskEventsDoNotOverwriteLocallyActiveTask(t *testing.T) {
	t.Parallel()
	turnEntered, releaseTurn := make(chan struct{}), make(chan struct{})
	th := &recoveryTestHarness{
		kind: "remoteliveguardfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(turnEntered)
			<-releaseTurn
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "local ok"}, nil
		},
	}
	h, st, _ := newWatchdogTestHub(t, th)
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Local Active Task",
		Prompt:   "run locally",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	select {
	case <-turnEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for local task start")
	}

	// Simulate remote peer sending live sync snapshot and task_updated event for the same task ID.
	fakeRemote := state.BotTask{
		ID:            tk.ID,
		BotID:         tk.BotID,
		Status:        state.TaskStatusRunning,
		DispatchSeq:   2,
		RecoveryState: state.TaskRecoveryAutoResumed,
	}
	h.ReconcileRemoteLiveHost("remote-peer-1", nil, []state.BotTask{fakeRemote})
	rawPayload, _ := json.Marshal(fakeRemote)
	h.ApplyRemoteLiveEvent("remote-peer-1", "task_updated", tk.BotID, rawPayload)

	if _, exists := h.lookupRemoteLiveTask(tk.ID); exists {
		t.Fatal("remote live overlay must not store or shadow a locally active task")
	}

	// Local task must still have dispatchSeq=1 and complete cleanly.
	cur, ok, err := st.GetBotTask(tk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask: ok=%v err=%v", ok, err)
	if cur.DispatchSeq != 1 || cur.RecoveryState != "" {
		t.Fatalf("remote live events mutated local task: %+v", cur)
	}
	close(releaseTurn)
	doneTk, err := h.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)
	if doneTk.Status != state.TaskStatusCompleted || doneTk.Output != "local ok" {
		t.Fatalf("local task failed to complete cleanly: %+v", doneTk)
	}
}
