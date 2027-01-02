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

func TestTaskStallWatchdogAlertKeepWaitingSelfRecoverAndRedispatch(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var emitProgress func()
	var finishRun1 = make(chan struct{})
	var run1Started = make(chan struct{})
	var workerCalls atomic.Int32
	var coordChecks atomic.Int32

	rh := &recoveryTestHarness{
		kind: "stallfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "[Task Stall Self-Check:") {
					coordChecks.Add(1)
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Build has been stuck on run_build; user decision needed."}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			n := workerCalls.Add(1)
			if n == 1 {
				if opts.OnToolUse != nil {
					opts.OnToolUse("run_build")
				}
				mu.Lock()
				emitProgress = func() {
					if opts.OnText != nil {
						opts.OnText("still compiling...")
					}
				}
				mu.Unlock()
				close(run1Started)
				select {
				case <-finishRun1:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "build finished"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "redispatched completed"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Slow Android Build",
		Prompt:   "build android apk",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-run1Started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for task run 1 to start")
	}

	// Simulate 16 minutes of silence (>= 15m): Stage 1 wakes Coordinator first, then escalates to user card with diagnosis.
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())

	waitUntil(t, 3*time.Second, "coordinator self-check escalates to stall card", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt != "" && cur.StallAlertCardID != ""
	})
	if coordChecks.Load() < 1 {
		t.Fatalf("expected coordinator self-check to run before user card")
	}

	got, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Status != state.TaskStatusRunning {
		t.Fatalf("expected stalled task to keep running at 11m, got status=%q", got.Status)
	}
	if got.CurrentAction != "run_build" {
		t.Fatalf("expected CurrentAction=run_build, got %q", got.CurrentAction)
	}

	// Verify mild reminder card exists with 3 one-click actions: keep_waiting, stop, redispatch.
	cardMsg, found, err := st.GetMessageByUID(got.StallAlertCardID)
	if err != nil || !found || cardMsg.Card == nil {
		t.Fatalf("expected stall alert card %q in store, found=%v err=%v", got.StallAlertCardID, found, err)
	}
	if cardMsg.Card.Code != CardCodeTaskStalled {
		t.Fatalf("expected card code %q, got %q", CardCodeTaskStalled, cardMsg.Card.Code)
	}
	if len(cardMsg.Card.Actions) != 3 {
		t.Fatalf("expected 3 actions on stall card, got %d", len(cardMsg.Card.Actions))
	}

	// Clicking "Keep waiting" clears StalledAt, resolves card, and does NOT kill the task.
	if _, err := h.RespondChatCard(context.Background(), got.StallAlertCardID, ChatCardRespondRequest{ActionID: "keep_waiting"}); err != nil {
		t.Fatalf("RespondChatCard(keep_waiting): %v", err)
	}
	afterKeep, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask after keep_waiting: %v", err)
	}
	if afterKeep.Status != state.TaskStatusRunning || afterKeep.StalledAt != "" {
		t.Fatalf("expected running & unstalled after keep_waiting, got status=%q stalledAt=%q", afterKeep.Status, afterKeep.StalledAt)
	}

	// Checking again 10 minutes later should NOT re-alert (snoozed for full 15m window).
	clk.Advance(10 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	stillClear, _ := h.GetTask(tk.ID)
	if stillClear.StalledAt != "" {
		t.Fatalf("expected stall alert to remain snoozed at +10m, got stalledAt=%q", stillClear.StalledAt)
	}

	// Checking again after another 6 minutes (16m total since keep_waiting) SHOULD alert again.
	clk.Advance(6 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 3*time.Second, "re-flagged stalled after snooze expired", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt != "" && cur.StallAlertCardID != ""
	})

	// New progress from the running task self-clears StalledAt!
	mu.Lock()
	fn := emitProgress
	mu.Unlock()
	fn()
	waitUntil(t, 2*time.Second, "progress self-clears stalledAt", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt == ""
	})

	// Flag stalled once more, then test Re-dispatch one-click action.
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 3*time.Second, "stall card recreated before redispatch", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StallAlertCardID != ""
	})
	stalledAgain, _ := h.GetTask(tk.ID)
	res, err := h.RespondChatCard(context.Background(), stalledAgain.StallAlertCardID, ChatCardRespondRequest{ActionID: "redispatch"})
	if err != nil {
		t.Fatalf("RespondChatCard(redispatch): %v", err)
	}
	if !strings.Contains(res.ResultSummary, "Re-dispatched") {
		t.Fatalf("unexpected redispatch summary: %q", res.ResultSummary)
	}
	waitUntil(t, 3*time.Second, "old task cancelled and redispatched task completed", func() bool {
		oldTk, _ := h.GetTask(tk.ID)
		if oldTk.Status != state.TaskStatusCancelled {
			return false
		}
		tasks, _ := h.ListTasks("forge", state.TaskListFilter{Limit: 10})
		for _, item := range tasks {
			if item.ID != tk.ID && item.Status == state.TaskStatusCompleted && strings.Contains(item.Output, "redispatched completed") {
				return true
			}
		}
		return false
	})
	close(finishRun1)
}

func TestTaskPendingSummaryHydration(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	st, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	rh := &recoveryTestHarness{
		kind: "pendsumfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(rh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
		},
	}
	h := New(cfg, st, nil, reg)
	defer h.Close()

	tk, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Research Task",
		Prompt:   "investigate logs",
		Status:   state.TaskStatusCompleted,
		Delivery: state.TaskDeliveryWake,
		Output:   "found root cause",
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	if err := st.UpsertPendingTaskWake(state.PendingTaskWakeRow{
		BotID:   "forge",
		TaskID:  tk.ID,
		Summary: "completed",
	}); err != nil {
		t.Fatalf("UpsertPendingTaskWake: %v", err)
	}
	got, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if !got.PendingSummary {
		t.Fatalf("expected PendingSummary=true while pending_task_wakes row exists")
	}
	list, err := h.ListTasks("forge", state.TaskListFilter{Limit: 10})
	if err != nil || len(list) != 1 || !list[0].PendingSummary {
		t.Fatalf("expected ListTasks PendingSummary=true, got %+v err=%v", list, err)
	}
	_ = st.DeletePendingTaskWakesByTaskIDs("forge", []string{tk.ID})
	_ = st.MarkReceiptsInjected([]string{tk.ID})
	gotAfter, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask after inject: %v", err)
	}
	if gotAfter.PendingSummary {
		t.Fatalf("expected PendingSummary=false once wake flushed and injected")
	}
}

func TestHighRiskTaskRestartPausesForConfirmationAndResumesOnApproval(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	started1 := make(chan struct{})
	var calls atomic.Int32

	rh := &recoveryTestHarness{
		kind: "highriskfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := calls.Add(1)
			if n == 1 {
				if opts.OnToolUse != nil {
					opts.OnToolUse("prepare_email")
				}
				if opts.OnText != nil {
					opts.OnText("drafted email to customer")
				}
				close(started1)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "sent after confirmation"}, nil
		},
	}
	newHubInstance := func() (*Hub, *state.Store) {
		st, err := state.NewStore(stateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		reg := harness.NewRegistry()
		reg.Register(rh)
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
			},
		}
		h := New(cfg, st, nil, reg)
		return h, st
	}

	h1, st1 := newHubInstance()
	tk, err := h1.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Send customer release email",
		Prompt:   "Send email to all paying customers announcing v2.0",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-started1:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for high-risk task attempt 1")
	}
	waitUntil(t, 2*time.Second, "inflight run persisted with partial progress", func() bool {
		rows, rErr := st1.ListRunningInFlightRuns()
		return rErr == nil && len(rows) > 0
	})
	h1.Close()
	_ = st1.Close()

	// Restart hub: high-risk task MUST pause in waiting_confirm (NOT auto-re-execute!).
	h2, st2 := newHubInstance()
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()

	waitUntil(t, 3*time.Second, "high-risk task paused in waiting_confirm with summary and card", func() bool {
		got, gErr := h2.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusWaitingConfirm && got.RecoveryState == state.TaskRecoveryNeedsConfirm && got.StallAlertCardID != "" && got.RecoverySummary != ""
	})
	if calls.Load() != 1 {
		t.Fatalf("high-risk task must NOT auto-execute on restart; got calls=%d", calls.Load())
	}

	paused, _ := h2.GetTask(tk.ID)
	cardMsg, found, _ := st2.GetMessageByUID(paused.StallAlertCardID)
	if !found || cardMsg.Card == nil || cardMsg.Card.Code != CardCodeTaskRecoveryConfirm {
		t.Fatalf("expected recovery confirm card, got found=%v card=%+v", found, cardMsg.Card)
	}

	// User confirms resume via card action.
	if _, err := h2.RespondChatCard(context.Background(), paused.StallAlertCardID, ChatCardRespondRequest{ActionID: "resume"}); err != nil {
		t.Fatalf("RespondChatCard(resume): %v", err)
	}
	waitUntil(t, 3*time.Second, "confirmed high-risk task completes", func() bool {
		got, gErr := h2.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusCompleted && strings.Contains(got.Output, "sent after confirmation")
	})
}

func TestRemoteTaskOfflineOnRestartPreservesSummaryAndPostsCard(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	st, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	tk, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Remote Linux Build",
		Prompt:   "run integration tests on predator",
		Status:   state.TaskStatusRunning,
		DeviceID: "predator-offline",
		Harness:  "offlinefake",
		Delivery: state.TaskDeliverySilent,
		Tools:    []string{"run_command"},
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	if err := st.UpsertInFlightRun(state.InFlightRun{
		RunID:       "task:" + tk.ID + ":1:abc",
		OwnerKind:   state.InFlightOwnerTask,
		OwnerID:     tk.ID,
		BotID:       "forge",
		Harness:     "offlinefake",
		Prompt:      tk.Prompt,
		Tools:       []string{"run_command"},
		PartialText: "compiled 12/14 packages",
		Status:      state.InFlightStatusRunning,
	}); err != nil {
		t.Fatalf("UpsertInFlightRun: %v", err)
	}
	_ = st.Close()

	st2, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore2: %v", err)
	}
	defer st2.Close()

	rh := &recoveryTestHarness{
		kind: "offlinefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{Text: "ok"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(rh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
		},
	}
	h := New(cfg, st2, nil, reg)
	h.SetRemoteRecoveryGrace(50 * time.Millisecond)
	defer h.Close()

	// Note: prepareInFlightStartupSettlement ran during New with default 15s grace,
	// so verify directly via settleTaskDeviceOfflineAfterRestart or shorter grace by spawning a fresh Hub with short grace?
	// Better: test waitForRemoteDeviceOnline + settle directly or check that after grace it settles.
	// Let's also verify a queued remote task with explicit short grace settles cleanly!
	qTask, err := st2.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Queued Remote Task",
		Prompt:   "check remote disk",
		Status:   state.TaskStatusQueued,
		DeviceID: "predator-offline",
		Harness:  "offlinefake",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask queued: %v", err)
	}
	h.resumeQueuedTaskOnStartup(qTask)

	waitUntil(t, 2*time.Second, "offline remote task pauses with paused_offline summary and card", func() bool {
		got, gErr := h.GetTask(qTask.ID)
		return gErr == nil && got.Status == state.TaskStatusPausedOffline && got.RecoveryState == state.TaskRecoveryDeviceOffline && got.StallAlertCardID != "" && got.RecoverySummary != ""
	})
	gotQ, _ := h.GetTask(qTask.ID)
	cardMsg, found, _ := st2.GetMessageByUID(gotQ.StallAlertCardID)
	if !found || cardMsg.Card == nil || cardMsg.Card.Code != CardCodeTaskRecoveryOffline {
		t.Fatalf("expected recovery offline card, got found=%v card=%+v", found, cardMsg.Card)
	}
}

func TestClassifyTaskRecoveryRisk(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		task     state.BotTask
		tools    []string
		partial  string
		wantRisk bool
	}{
		{name: "normal research", task: state.BotTask{Title: "Investigate timeout", Prompt: "Check logs and analyze root cause"}, wantRisk: false},
		{name: "normal code refactor mentioning payment", task: state.BotTask{Title: "Refactor payment service", Prompt: "Fix unit test in payment checkout handler"}, wantRisk: false},
		{name: "external email", task: state.BotTask{Title: "Notify users", Prompt: "Send email to all beta testers"}, wantRisk: true},
		{name: "prod deploy", task: state.BotTask{Title: "Release", Prompt: "Deploy to production and publish release"}, wantRisk: true},
		{name: "financial transfer", task: state.BotTask{Title: "Pay vendor", Prompt: "Transfer funds to vendor account"}, wantRisk: true},
		{name: "high risk tool already called", task: state.BotTask{Title: "Routine job", Prompt: "run sync"}, tools: []string{"send_email"}, wantRisk: true},
		{name: "zh release", task: state.BotTask{Title: "发版", Prompt: "将当前版本发布上线"}, wantRisk: true}, // i18n:allow-cjk
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := classifyTaskRecoveryRisk(tc.task, tc.tools, tc.partial)
			if got != tc.wantRisk {
				t.Fatalf("classifyTaskRecoveryRisk(%s) = %v, want %v", tc.name, got, tc.wantRisk)
			}
		})
	}
}

type watchdogTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *watchdogTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *watchdogTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newWatchdogTestHub(t *testing.T, rh harness.Harness) (*Hub, *state.Store, *watchdogTestClock) {
	t.Helper()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	st, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	reg.Register(rh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
		},
	}
	clk := &watchdogTestClock{now: time.Now().UTC().Truncate(time.Second)}
	h := New(cfg, st, nil, reg)
	h.setTaskWakeCoalesceWindow(-1)
	fn := clk.Now
	h.nowFunc.Store(&fn)
	t.Cleanup(h.Close)
	return h, st, clk
}

func TestTaskFailurePreservesLastProgressAndAction(t *testing.T) {
	t.Parallel()
	failCh := make(chan struct{})
	toolSentCh := make(chan struct{})
	var toolSentOnce sync.Once
	rh := &recoveryTestHarness{
		kind: "failprogressfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{Text: "acknowledged"}, nil
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("xcodebuild test")
			}
			toolSentOnce.Do(func() { close(toolSentCh) })
			<-failCh
			return nil, errors.New("read mesh turn frame: timeout: no recent network activity")
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Remote build test",
		Prompt:   "run xcodebuild",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-toolSentCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tool event")
	}
	// Advance clock past persist interval and emit another tool event so
	// lastProgressAt moves strictly ahead of startedAt.
	clk.Advance(2 * time.Minute)
	h.recordTaskProgress(tk.ID, "xcodebuild -scheme PebbleMac")
	expectedProg := clk.Now().UTC().Format(state.FixedWidthUTCFormat)
	close(failCh)

	waitUntil(t, 3*time.Second, "task reaches failed status", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusFailed
	})

	saved, ok, err := st.GetBotTask(tk.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask: ok=%v err=%v", ok, err)
	}
	if saved.LastProgressAt != expectedProg {
		t.Fatalf("expected LastProgressAt=%q preserved on failure, got %q (startedAt=%q)", expectedProg, saved.LastProgressAt, saved.StartedAt)
	}
	if saved.CurrentAction != "xcodebuild -scheme PebbleMac" {
		t.Fatalf("expected CurrentAction preserved on failure, got %q", saved.CurrentAction)
	}
}

func TestTaskThoughtAndPlanPreventFalseStallAlert(t *testing.T) {
	t.Parallel()
	step1 := make(chan struct{})
	step2 := make(chan struct{})
	release := make(chan struct{})
	rh := &recoveryTestHarness{
		kind: "thoughtfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			<-step1
			if opts.OnThought != nil {
				opts.OnThought("deep reasoning...")
			}
			<-step2
			if opts.OnPlan != nil {
				opts.OnPlan(harness.PlanProgress{Done: 1, Total: 3, Current: "Running tests"})
			}
			<-release
			return &harness.TurnResult{Text: "done"}, nil
		},
	}
	h, _, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Deep thinking worker",
		Prompt:   "think carefully",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	waitUntil(t, 3*time.Second, "task running", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusRunning
	})

	clk.Advance(8 * time.Minute)
	close(step1)
	waitUntil(t, 2*time.Second, "thought updated lastProgressAt", func() bool {
		run := h.lookupTaskRun(tk.ID)
		if run == nil {
			return false
		}
		lp, _, _, _ := run.progressSnapshot()
		return lp >= clk.Now().UTC().Add(-time.Second).Format(state.FixedWidthUTCFormat)
	})

	clk.Advance(6 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, _ := h.GetTask(tk.ID)
	if cur.StalledAt != "" {
		t.Fatalf("expected no stall alert after OnThought progress, got stalledAt=%q", cur.StalledAt)
	}

	close(step2)
	waitUntil(t, 2*time.Second, "plan updated currentAction", func() bool {
		run := h.lookupTaskRun(tk.ID)
		if run == nil {
			return false
		}
		_, act, _, _ := run.progressSnapshot()
		return act == "Running tests"
	})
	close(release)
	waitUntil(t, 3*time.Second, "task completed", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusCompleted
	})
}

func TestOfflineRemoteTaskSettlementWakesDependentTask(t *testing.T) {
	t.Parallel()
	rh := &recoveryTestHarness{
		kind: "depwakefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{Text: "should not run"}, nil
		},
	}
	h, st, _ := newWatchdogTestHub(t, rh)

	depTask, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Offline parent task",
		Prompt:   "run on offline mac",
		Status:   state.TaskStatusRunning,
		DeviceID: "offline-peer",
		Harness:  rh.Kind(),
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask parent: %v", err)
	}
	child, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:        "forge",
		Kind:         state.TaskKindWorker,
		Title:        "Dependent child task",
		Prompt:       "wait for parent",
		DependsOn:    []string{depTask.ID},
		Delivery:     state.TaskDeliverySilent,
		AllowNonWake: true,
	})
	if err != nil {
		t.Fatalf("SpawnTask child: %v", err)
	}
	waitUntil(t, 2*time.Second, "child waiting on dependency", func() bool {
		run := h.lookupTaskRun(child.ID)
		if run == nil {
			return false
		}
		_, act, _, _ := run.progressSnapshot()
		return act == "waiting_deps"
	})

	h.settleTaskDeviceOfflineAfterRestart(depTask, nil, "")

	waitUntil(t, 3*time.Second, "child pauses in waiting_dep_offline instead of cascading permanent failure", func() bool {
		cur, gErr := h.GetTask(child.ID)
		return gErr == nil && cur.Status == state.TaskStatusWaiting && cur.CurrentAction == "waiting_dep_offline" && cur.RecoveryState == state.TaskRecoveryDeviceOffline
	})
}

func TestLaunchRecoveredTaskFromInFlightInitializesCancelAndMetadata(t *testing.T) {
	t.Parallel()
	startedCh := make(chan struct{})
	cancelledCh := make(chan struct{})
	rh := &recoveryTestHarness{
		kind: "recovermetafake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			close(startedCh)
			<-ctx.Done()
			close(cancelledCh)
			return nil, ctx.Err()
		},
	}
	h, st, _ := newWatchdogTestHub(t, rh)

	tk, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Recovered ripple member",
		Prompt:   "keep running",
		Status:   state.TaskStatusRunning,
		Harness:  rh.Kind(),
		Alias:    "audit-worker",
		RippleID: "rpl_test_1",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	row := state.InFlightRun{
		RunID:     "task:" + tk.ID + ":1:abc",
		OwnerKind: state.InFlightOwnerTask,
		OwnerID:   tk.ID,
		BotID:     tk.BotID,
		Harness:   rh.Kind(),
		Prompt:    tk.Prompt,
		Status:    state.InFlightStatusRunning,
	}
	h.launchRecoveredTaskFromInFlight(row, false)

	select {
	case <-startedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("recovered task did not start")
	}
	run := h.lookupTaskRun(tk.ID)
	if run == nil {
		t.Fatal("expected activeTaskRun for recovered task")
	}
	if run.alias != "audit-worker" || run.title != "Recovered ripple member" || run.rippleID != "rpl_test_1" {
		t.Fatalf("recovered run metadata missing: alias=%q title=%q rippleID=%q", run.alias, run.title, run.rippleID)
	}
	if _, err := h.CancelTask(tk.ID); err != nil {
		t.Fatalf("CancelTask on recovered task: %v", err)
	}
	select {
	case <-cancelledCh:
	case <-time.After(3 * time.Second):
		t.Fatal("recovered task was not cancelled")
	}
}

func TestTaskWatchdogLongToolCallAvoidsFalseStallAndAlertsOnRealHang(t *testing.T) {
	t.Parallel()
	toolStartDone := make(chan struct{})
	triggerUpdate := make(chan struct{})
	toolUpdateDone := make(chan struct{})
	triggerClose := make(chan struct{})
	toolCloseDone := make(chan struct{})
	release := make(chan struct{})
	coordWakeCh := make(chan string, 4)
	coordRelease := make(chan struct{})

	rh := &recoveryTestHarness{
		kind: "longtoolfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordWakeCh <- opts.Prompt
				select {
				case <-coordRelease:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Still investigating."}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("xcodebuild test")
			}
			if opts.OnToolState != nil {
				opts.OnToolState(1, "xcodebuild test")
			}
			close(toolStartDone)
			select {
			case <-triggerUpdate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if opts.OnToolState != nil {
				opts.OnToolState(1, "xcodebuild test")
			}
			close(toolUpdateDone)
			select {
			case <-triggerClose:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if opts.OnToolState != nil {
				opts.OnToolState(0, "")
			}
			close(toolCloseDone)
			select {
			case <-release:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "build passed"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, _, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Long Xcode Build",
		Prompt:   "run xcodebuild test",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-toolStartDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tool start")
	}

	// 11m silent during active long blocking build command ("xcodebuild test"):
	// MUST NOT false-alarm before unified 15m threshold.
	clk.Advance(11 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask at 11m: %v", err)
	}
	if cur.StalledAt != "" || cur.StallAlertCardID != "" {
		t.Fatalf("expected NO false stall alert at 11m during active xcodebuild test, got stalledAt=%q card=%q", cur.StalledAt, cur.StallAlertCardID)
	}

	// 16 minutes silent during active tool call: Stage 1 wakes Coordinator FIRST with phase=running_tool
	// and does NOT immediately pop a user-facing card while Coordinator inspects!
	clk.Advance(5 * time.Minute) // total 16m
	h.CheckStalledTasksAt(clk.Now())
	select {
	case wakePrompt := <-coordWakeCh:
		if !strings.Contains(wakePrompt, "Phase: running_tool") || !strings.Contains(wakePrompt, "xcodebuild test") {
			t.Fatalf("expected coordinator wake to report running_tool phase and tool name, got: %s", wakePrompt)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected coordinator self-check wake at 16m silence")
	}
	cur, err = h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if cur.StallAlertCardID != "" {
		t.Fatalf("expected NO user card while Coordinator self-check is running, got card=%q", cur.StallAlertCardID)
	}

	// Tool state update refreshes progress timestamp, self-clears stall state, and prevents escalation.
	close(triggerUpdate)
	select {
	case <-toolUpdateDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tool update")
	}
	waitUntil(t, 2*time.Second, "tool update clears stall flag", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.StalledAt == ""
	})
	close(coordRelease)

	// 14 minutes after tool update: still below unified 15m threshold -> no stall alert.
	clk.Advance(14 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, _ = h.GetTask(tk.ID)
	if cur.StalledAt != "" || cur.StallAlertCardID != "" {
		t.Fatalf("expected no stall alert 14m after tool update, got stalledAt=%q card=%q", cur.StalledAt, cur.StallAlertCardID)
	}

	// Closing the tool refreshes progress and transitions phase back to thinking.
	close(triggerClose)
	select {
	case <-toolCloseDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tool close")
	}

	// Now in thinking phase (openToolCount == 0), 16m silence triggers Stage 1 -> Coordinator -> User Card.
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	select {
	case wakePrompt := <-coordWakeCh:
		if !strings.Contains(wakePrompt, "Phase: thinking") {
			t.Fatalf("expected thinking phase in coordinator wake, got: %s", wakePrompt)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected coordinator self-check wake in thinking phase")
	}
	waitUntil(t, 3*time.Second, "escalates to stall card after unresolved coordinator check", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.StalledAt != "" && got.StallAlertCardID != ""
	})

	close(release)
	waitUntil(t, 3*time.Second, "task completes cleanly", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusCompleted
	})
}

func TestTaskWatchdogSkipsStallAlertWhileReconnecting(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})

	rh := &recoveryTestHarness{
		kind: "reconnwatchdogfake",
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
	h, _, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Reconnecting task",
		Prompt:   "remote work",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("task did not start")
	}

	h.recordTaskReconnectState(tk.ID, true, 1)
	clk.Advance(35 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, _ := h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusRunning || cur.StalledAt != "" {
		t.Fatalf("expected no stall alert or auto-stop while task is reconnecting, got status=%q stalledAt=%q", cur.Status, cur.StalledAt)
	}
	if !strings.HasPrefix(cur.CurrentAction, "reconnecting") {
		t.Fatalf("expected reconnecting currentAction, got %q", cur.CurrentAction)
	}

	// Exiting reconnect restores thinking phase; 16m silence then triggers Stage 1 stall check.
	h.recordTaskReconnectState(tk.ID, false, 1)
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, _ = h.GetTask(tk.ID)
	if cur.StalledAt == "" {
		t.Fatalf("expected stall check after leaving reconnect phase and staying silent 16m")
	}

	close(release)
	waitUntil(t, 3*time.Second, "task completes", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusCompleted
	})
}
