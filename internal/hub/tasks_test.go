package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type taskTestHarness struct {
	kind string
	caps harness.PermissionCapabilities
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *taskTestHarness) Kind() string                                           { return h.kind }
func (h *taskTestHarness) Label() string                                          { return h.kind }
func (h *taskTestHarness) Models(context.Context) ([]string, error)               { return nil, nil }
func (h *taskTestHarness) Close()                                                 {}
func (h *taskTestHarness) PermissionCapabilities() harness.PermissionCapabilities { return h.caps }
func (h *taskTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if h == nil || h.fn == nil {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID}, nil
	}
	return h.fn(ctx, opts)
}
func newTaskTestHub(t *testing.T, th harness.Harness, mutCfg func(*config.HubConfig)) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: th.Kind()}}}
	if mutCfg != nil {
		mutCfg(cfg)
	}
	h := New(cfg, store, msgStore, reg)
	h.setTurnRetryBackoff(func(int) time.Duration { return time.Millisecond })
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	t.Cleanup(func() { h.Close() })
	return h, store
}
func TestBotTaskParallelFanOutAndMainLaneResponsiveness(t *testing.T) {
	t.Parallel()
	mainStarted, mainRelease := make(chan struct{}), make(chan struct{})
	var workerActive, workerMaxConc atomic.Int32
	allWorkersRunning, releaseWorkers := make(chan struct{}), make(chan struct{})
	th := &taskTestHarness{
		kind: "taskfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				select {
				case <-mainStarted:
				default:
					close(mainStarted)
				}
				select {
				case <-mainRelease:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_s1", Text: "main done"}, nil
			}
			cur := workerActive.Add(1)
			for {
				if prev := workerMaxConc.Load(); cur <= prev || workerMaxConc.CompareAndSwap(prev, cur) {
					break
				}
			}
			if cur == 3 {
				select {
				case <-allWorkersRunning:
				default:
					close(allWorkersRunning)
				}
			}
			if opts.OnText != nil {
				opts.OnText("chunk:" + opts.Prompt)
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("bash")
			}
			select {
			case <-releaseWorkers:
			case <-ctx.Done():
				workerActive.Add(-1)
				return nil, ctx.Err()
			}
			workerActive.Add(-1)
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "wrk_" + opts.ExtraEnv["PEBBLE_TASK_ID"], Text: "worker-ok:" + opts.Prompt, DurationMs: 15, Usage: harness.Usage{CostUSD: 0.01, InputTokens: 10, OutputTokens: 5}}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	mainErrCh := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "ops", "main work", SendOptions{})
		mainErrCh <- err
	}()
	<-mainStarted
	var tasks []*state.BotTask
	for i := 1; i <= 3; i++ {
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: fmt.Sprintf("Worker %d", i), Prompt: fmt.Sprintf("job-%d", i), Delivery: state.TaskDeliverySilent})
		tbFailIf(t, err != nil, "SpawnTask %d failed: %v", i, err)
		tasks = append(tasks, tk)
	}
	select {
	case <-allWorkersRunning:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected all 3 workers to run concurrently while botLane is blocked (maxConc=%d)", workerMaxConc.Load())
	}
	if workerMaxConc.Load() != 3 {
		t.Fatalf("expected workerMaxConc=3, got %d", workerMaxConc.Load())
	}
	close(releaseWorkers)
	for _, tk := range tasks {
		doneTk, err := h.WaitTask(context.Background(), tk.ID)
		if err != nil || doneTk.Status != state.TaskStatusCompleted {
			t.Fatalf("worker %s failed: %+v err=%v", tk.ID, doneTk, err)
		}
		if events, err := h.ListTaskEvents(tk.ID, 0, 50); err != nil || len(events) == 0 {
			t.Fatalf("expected task events for %s, got %+v err=%v", tk.ID, events, err)
		}
	}
	close(mainRelease)
	tbMustf(t, <-mainErrCh, "main turn failed: %v")
}
func TestBotTaskDependsOnDAGOrderingAndFailurePropagation(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var order []string
	th := &taskTestHarness{
		kind: "dagfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			order = append(order, opts.Prompt)
			mu.Unlock()
			if opts.Prompt == "step-fail" {
				return nil, errors.New("boom")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s", Text: "ok:" + opts.Prompt}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	a, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "step-A", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	b, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "step-B", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	c, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "step-C", DependsOn: []string{a.ID, b.ID}, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	doneC, err := h.WaitTask(context.Background(), c.ID)
	tbFailIf(t, err != nil || doneC.Status != state.TaskStatusCompleted, "expected C completed, got %+v err=%v", doneC, err)
	mu.Lock()
	if len(order) != 3 || order[2] != "step-C" {
		mu.Unlock()
		t.Fatalf("expected step-C to run last after A and B, got order=%v", order)
	}
	mu.Unlock()
	f, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "step-fail", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	d, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "step-D", DependsOn: []string{f.ID}, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	if doneD, err := h.WaitTask(context.Background(), d.ID); err != nil || doneD.Status != state.TaskStatusFailed || !strings.Contains(doneD.Error, f.ID) {
		t.Fatalf("expected downstream D to fail due to %s, got %+v err=%v", f.ID, doneD, err)
	}
}
func TestBotTaskDeliveriesWakeReceiptSilentAndHopGuard(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var mainPrompts []string
	th := &taskTestHarness{
		kind: "delfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				mu.Lock()
				mainPrompts = append(mainPrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_1", Text: "main-ack"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "tsk_1", Text: "result:" + opts.Prompt}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	sTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "silent-job", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), sTask.ID)))
	if msgs, _ := h.Messages("ops", 20); len(msgs) != 0 {
		t.Fatalf("silent delivery should not append timeline messages, got %+v", msgs)
	}
	rTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "Disk Audit", Prompt: "receipt-job", Delivery: state.TaskDeliveryReceipt})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), rTask.ID)))
	msgs, _ := h.Messages("ops", 20)
	tbFailIf(t, len(msgs) != 2 || msgs[0].Role != "stage" || msgs[0].Stage == nil || msgs[0].Stage.Kind != "task" || msgs[0].Stage.TaskID != rTask.ID || msgs[0].Stage.Title != "Disk Audit", "expected stage anchor before receipt on timeline, got %+v", msgs)
	tbFailIf(t, !strings.HasPrefix(msgs[1].From, "task:") || msgs[1].Text != "result:receipt-job", "expected receipt message on timeline, got %+v", msgs)
	tbFailIf(t, msgs[1].Stage == nil || msgs[1].Stage.Kind != "task" || msgs[1].Stage.TaskID != rTask.ID || msgs[1].Stage.Title != "Disk Audit", "expected receipt message to carry task stage ref, got %+v", msgs[1].Stage)
	if _, ok := store.Get("ops"); ok {
		t.Fatal("receipt delivery must not wake main session")
	}
	tbMust(t, tbDrop1(h.Send(context.Background(), "ops", "user question", SendOptions{Source: "web"})))
	mu.Lock()
	if len(mainPrompts) != 1 || !strings.Contains(mainPrompts[0], "result:receipt-job") {
		mu.Unlock()
		t.Fatalf("expected receipt injected into next main prompt, got %+v", mainPrompts)
	}
	mu.Unlock()
	if gotR, _ := h.GetTask(rTask.ID); gotR.InjectedAt == "" {
		t.Fatalf("expected receipt task injected_at marked after main turn")
	}
	wTask := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "Wake Job", Prompt: "wake-job"}))(t)
	tbFailIf(t, wTask.Delivery != state.TaskDeliveryWake, "expected standalone worker task to default to wake delivery, got %q", wTask.Delivery)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), wTask.ID)))
	deadline, woke := time.Now().Add(2*time.Second), false
	for time.Now().Before(deadline) {
		mu.Lock()
		if len(mainPrompts) >= 2 {
			woke = strings.Contains(mainPrompts[1], "result:wake-job") && strings.Contains(mainPrompts[1], "[Coordinator action:") && strings.Contains(mainPrompts[1], "plain-language outcomes") && strings.Contains(mainPrompts[1], "--land-to-main --remove-worktree")
			mu.Unlock()
			if woke {
				break
			}
		} else {
			mu.Unlock()
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailIf(t, !woke, "expected wake delivery to trigger main botLane turn, mainPrompts=%+v", mainPrompts)
	if ref := TaskStageRef(*wTask); ref == nil || ref.Kind != "task" || ref.TaskID != wTask.ID || ref.Title != "Wake Job" {
		t.Fatalf("TaskStageRef(wTask) = %+v", ref)
	}
	beforeCount, hTask := len(mainPrompts), tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "Deep Wake", Prompt: "deep-job", Delivery: state.TaskDeliveryWake, Hop: MaxBotHopDepth}))(t)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), hTask.ID)))
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	afterCount := len(mainPrompts)
	mu.Unlock()
	tbFailIf(t, afterCount != beforeCount, "expected wake at MaxBotHopDepth to be suppressed, mainPrompts grew from %d to %d", beforeCount, afterCount)
	deepMsgs, err := h.Messages("ops", 50)
	tbMust(t, err)
	foundDeepReceipt := false
	for _, m := range deepMsgs {
		for _, leaked := range []string{"[Coordinator action:", "NO_REPLY", "send_message", "pebble task read", "kind=worker", "[Task completed:"} {
			tbFailIf(t, strings.Contains(m.Text, leaked), "hop-limit degraded receipt must not leak %q in timeline msg: %+v", leaked, m)
		}
		if m.Role == "assistant" && m.From == "task:Deep Wake" && m.Text == "result:deep-job" && m.Stage != nil && m.Stage.TaskID == hTask.ID {
			foundDeepReceipt = true
		}
	}
	tbFailIf(t, !foundDeepReceipt, "expected clean direct receipt for Deep Wake on timeline, got %+v", deepMsgs)
	if gotH, err := h.GetTask(hTask.ID); err != nil || gotH.Delivery != state.TaskDeliveryReceipt {
		t.Fatalf("expected hop-limit task downgraded to receipt delivery, got %+v err=%v", gotH, err)
	}
}
func TestBotTaskSendFollowUpCancelAndStartupSettlement(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seenSessions []string
	var blockCancel, cancelStarted chan struct{}
	turnN := 0
	th := &taskTestHarness{
		kind: "sessfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "hang-for-cancel" {
				if cancelStarted != nil {
					select {
					case <-cancelStarted:
					default:
						close(cancelStarted)
					}
				}
				select {
				case <-blockCancel:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			mu.Lock()
			turnN++
			seenSessions = append(seenSessions, opts.SessionID)
			sid := opts.SessionID
			zzSet(sid == "", &sid, fmt.Sprintf("rt_task_%d", turnN))
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "ans:" + opts.Prompt}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	t1, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "turn-1", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	done1, err := h.WaitTask(context.Background(), t1.ID)
	tbFailIf(t, err != nil || done1.RuntimeSessionID != "rt_task_1", "unexpected first completion: %+v err=%v", done1, err)
	tbMustf(t, tbDrop1(h.SendToTask(context.Background(), t1.ID, "turn-2")), "SendToTask failed: %v")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, _ := h.GetTask(t1.ID); cur != nil && cur.Status == state.TaskStatusCompleted && cur.Output == "ans:turn-2" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	done2, _ := h.GetTask(t1.ID)
	tbFailIf(t, done2.Output != "ans:turn-2" || done2.RuntimeSessionID != "rt_task_1", "expected follow-up to preserve rt_task_1, got %+v", done2)
	mu.Lock()
	if len(seenSessions) != 2 || seenSessions[0] != "" || seenSessions[1] != "rt_task_1" {
		mu.Unlock()
		t.Fatalf("expected SessionID sequence ['', 'rt_task_1'], got %v", seenSessions)
	}
	mu.Unlock()
	blockCancel, cancelStarted = make(chan struct{}), make(chan struct{})
	tCancel, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "hang-for-cancel", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	<-cancelStarted
	cancelled, err := h.CancelTask(tCancel.ID)
	tbFailIf(t, err != nil || cancelled.Status != state.TaskStatusCancelled, "CancelTask failed: %+v err=%v", cancelled, err)
	tbFailNowIf(t, tbDrop1(h.SendToTask(context.Background(), tCancel.ID, "nope")) == nil, "expected SendToTask on cancelled task to fail")
	tmp := t.TempDir()
	s2 := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	for _, st := range []string{state.TaskStatusQueued, state.TaskStatusRunning, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingTakeover} {
		tbMust(t, tbDrop1(s2.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "stale-" + st, Status: st})))
	}
	tbMust(t, tbDrop1(s2.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "already-done", Status: state.TaskStatusCompleted, FinishedAt: time.Now().UTC().Format(time.RFC3339Nano)})))
	reg2 := harness.NewRegistry()
	reg2.Register(th)
	h2 := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: th.Kind()}}}, s2, nil, reg2)
	defer h2.Close()
	// Queued tasks auto-resume on hub restart; wait for the resumed queued task to finish while orphan non-queued tasks without inflight runs settle to failed.
	waitUntil(t, 3*time.Second, "stale-queued task should auto-resume and complete after Hub.New", func() bool {
		list, err := h2.ListTasks("ops", state.TaskListFilter{Limit: 20})
		if err != nil {
			return false
		}
		for _, item := range list {
			if item.Prompt == "stale-queued" {
				return item.Status == state.TaskStatusCompleted
			}
		}
		return false
	})
	settledList, failedCount, completedCount, resumedQueued := tbVal(h2.ListTasks("ops", state.TaskListFilter{Limit: 20}))(t), 0, 0, false
	for _, item := range settledList {
		switch item.Status {
		case state.TaskStatusFailed:
			failedCount++
			tbFailIf(t, item.Error != "interrupted by hub restart" || item.FinishedAt == "", "unexpected settled task: %+v", item)
		case state.TaskStatusCompleted:
			completedCount++
			if item.Prompt == "stale-queued" {
				resumedQueued = item.RecoveryState == state.TaskRecoveryAutoResumed
			}
		default:
			t.Fatalf("expected no non-terminal tasks after Hub.New, got %+v", item)
		}
	}
	tbFailIf(t, failedCount != 4 || completedCount != 2 || !resumedQueued, "expected 4 failed, 2 completed (including auto-resumed queued task), got failed=%d completed=%d resumedQueued=%v", failedCount, completedCount, resumedQueued)
	_ = store
}
func TestBotTaskApprovalsQuestionsAndCoordinatorRace(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "aprfake", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk}, InteractiveApproval: true, SupportsAllowAlways: true},
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnQuestion == nil || opts.OnPermission == nil {
				return nil, errors.New("expected OnQuestion and OnPermission on worker task")
			}
			qResp, err := opts.OnQuestion(ctx, harness.QuestionRequest{ID: "q_1", Title: "Pick env", Fields: []harness.QuestionField{{Key: "env", Title: "Env", Type: "string"}}})
			if err != nil {
				return nil, err
			}
			pResp, err := opts.OnPermission(ctx, harness.PermissionRequest{ID: "p_1", ToolName: "bash", Kind: "shell", Summary: "echo hi"})
			if err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "apr_s", Text: fmt.Sprintf("%v:%s", qResp.Answers["env"], pResp.Decision)}, nil
		},
	}
	allowCoord := true
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].PermissionMode, cfg.Bots[0].CoordinatorCanApprove = config.PermissionModeAsk, &allowCoord
	})
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop, Prompt: "need input and approval", DeviceID: "mac-mini", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	var q PendingQuestion
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		qs := h.ListQuestions("ops")
		if cur, _ := h.GetTask(tk.ID); len(qs) == 1 && cur != nil && cur.Status == state.TaskStatusWaitingQuestion {
			q = qs[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if q.ID == "" || q.TaskID != tk.ID || q.DeviceID != "mac-mini" {
		t.Fatalf("expected question bound to taskId=%s deviceId=mac-mini, got %+v", tk.ID, q)
	}
	if cur, _ := h.GetTask(tk.ID); cur.Status != state.TaskStatusWaitingQuestion {
		t.Fatalf("expected waiting_question status, got %q", cur.Status)
	}
	tbMust(t, tbDrop1(h.AnswerQuestion(q.ID, map[string]any{"env": "prod"}, false, "")))
	var apr PendingApproval
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		aprs := h.ListApprovals("ops")
		if cur, _ := h.GetTask(tk.ID); len(aprs) == 1 && cur != nil && cur.Status == state.TaskStatusWaitingApproval {
			apr = aprs[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if apr.ID == "" || apr.TaskID != tk.ID || apr.DeviceID != "mac-mini" {
		t.Fatalf("expected approval bound to taskId=%s deviceId=mac-mini, got %+v", tk.ID, apr)
	}
	if cur, _ := h.GetTask(tk.ID); cur.Status != state.TaskStatusWaitingApproval {
		t.Fatalf("expected waiting_approval status, got %q", cur.Status)
	}
	tbMustf(t, tbDrop1(h.ReplyApprovalAsCoordinator("ops", apr.ID, "allow_once", "", "")), "ReplyApprovalAsCoordinator failed: %v")
	if _, err := h.ReplyApproval(apr.ID, "reject", "", "too late"); !errors.Is(err, ErrApprovalNotFound) {
		t.Fatalf("expected ErrApprovalNotFound for human losing race, got %v", err)
	}
	done, err := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted || done.Output != "prod:allow_once", "unexpected task completion: %+v err=%v", done, err)
}
func TestBotTaskDesktopUnificationAndTakeover(t *testing.T) {
	t.Parallel()
	var seenTaskID, seenDeviceID string
	var hRef *Hub
	th := &taskTestHarness{
		kind: "deskuni",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenTaskID, seenDeviceID = opts.ExtraEnv["PEBBLE_TASK_ID"], opts.ExtraEnv["PEBBLE_DEVICE_ID"]
			if opts.OnText != nil {
				opts.OnText("observing screen")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("node_desktop")
			}
			hRef.NotifyTaskTakeoverStarted(seenTaskID, "local")
			if tk, _ := hRef.GetTask(seenTaskID); tk == nil || tk.Status != state.TaskStatusWaitingTakeover {
				return nil, fmt.Errorf("expected waiting_takeover, got %+v", tk)
			}
			hRef.NotifyTaskTakeoverEnded(seenTaskID)
			if tkAfter, _ := hRef.GetTask(seenTaskID); tkAfter == nil || tkAfter.Status != state.TaskStatusRunning {
				return nil, fmt.Errorf("expected running after takeover end, got %+v", tkAfter)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "desk_uni_1", Text: "desktop goal done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.DesktopHarness, cfg.DesktopModel = "deskuni", "desk-fast" })
	hRef = h
	res, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Goal: "click login", App: "Safari"})
	tbFailIf(t, err != nil || res.Text != "desktop goal done", "RunDesktopTask failed: res=%+v err=%v", res, err)
	tbFailIf(t, seenTaskID == "" || seenDeviceID != "local", "expected PEBBLE_TASK_ID and PEBBLE_DEVICE_ID=local, got task=%q dev=%q", seenTaskID, seenDeviceID)
	tasks, err := h.ListTasks("ops", state.TaskListFilter{Kind: state.TaskKindDesktop})
	tbFailIf(t, err != nil || len(tasks) != 1, "expected 1 desktop task persisted, got %+v err=%v", tasks, err)
	tbFailIf(t, tasks[0].ID != seenTaskID || tasks[0].Status != state.TaskStatusCompleted || tasks[0].DeviceID != "local", "unexpected desktop task record: %+v", tasks[0])
	events := tbVal(h.ListTaskEvents(seenTaskID, 0, 50))(t)
	var sawChunk, sawTool, sawTakeover bool
	for _, ev := range events {
		switch ev.EventType {
		case state.TaskEventChunk:
			sawChunk = true
		case state.TaskEventToolUse:
			sawTool = true
		case state.TaskEventTakeover:
			sawTakeover = true
		}
	}
	tbFailIf(t, !sawChunk || !sawTool || !sawTakeover, "expected chunk, tool_use, and takeover events, got %+v", events)
}
func TestExecuteBotTaskTurnTransientRetryAndSafetyGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("retries_transient_503_and_succeeds_on_third_attempt", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		th := &taskTestHarness{
			kind: "taskretryok",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				n := attempts.Add(1)
				if n == 1 {
					return nil, errors.New("HTTP 503 Service Unavailable")
				}
				if n == 2 {
					return nil, errors.New("read tcp: connection reset by peer")
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_retry_ok", Text: "recovered"}, nil
			},
		}
		h, _ := newTaskTestHub(t, th, nil)
		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "run check", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		done, err := h.WaitTask(ctx, tk.ID)
		tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted || done.Output != "recovered", "expected task to recover on 3rd attempt, got done=%+v err=%v", done, err)
		tbGotEq(t, attempts.Load(), 3, "attempts = %d, want 3")
	})
	t.Run("does_not_retry_after_tool_invocation_or_timeout", func(t *testing.T) {
		t.Parallel()
		var toolAttempts, timeoutAttempts atomic.Int32
		th := &taskTestHarness{
			kind: "taskretrysafe",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if strings.Contains(opts.Prompt, "with-tool") {
					toolAttempts.Add(1)
					if opts.OnToolUse != nil {
						opts.OnToolUse("bash")
					}
					return nil, errors.New("HTTP 429 Too Many Requests")
				}
				timeoutAttempts.Add(1)
				return nil, errors.New("bot timed out after 30s")
			},
		}
		h, _ := newTaskTestHub(t, th, nil)
		tkTool, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "with-tool", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		doneTool, err := h.WaitTask(ctx, tkTool.ID)
		tbFailIf(t, err != nil || doneTool.Status != state.TaskStatusPausedQuota, "expected paused_quota task after tool+429, got %+v err=%v", doneTool, err)
		tbGotEq(t, toolAttempts.Load(), 1, "tool task must not retry after tool invocation; attempts = %d, want 1")
		tkTO, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "will-timeout", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		doneTO, err := h.WaitTask(ctx, tkTO.ID)
		tbFailIf(t, err != nil || doneTO.Status != state.TaskStatusFailed, "expected failed task after timeout, got %+v err=%v", doneTO, err)
		tbGotEq(t, timeoutAttempts.Load(), 1, "timeout task must not retry; attempts = %d, want 1")
	})
	t.Run("cancel_aborts_backoff_sleep_immediately", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		firstFailed := make(chan struct{})
		th := &taskTestHarness{
			kind: "taskretrycancel",
			fn: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
				if attempts.Add(1) == 1 {
					close(firstFailed)
				}
				return nil, errors.New("HTTP 502 Bad Gateway")
			},
		}
		h, _ := newTaskTestHub(t, th, nil)
		h.setTurnRetryBackoff(func(int) time.Duration { return 10 * time.Second })
		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "cancel during backoff", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		<-firstFailed
		time.Sleep(20 * time.Millisecond)
		start := time.Now()
		tbMustf(t, tbDrop1(h.CancelTask(tk.ID)), "CancelTask: %v")
		done, err := h.WaitTask(ctx, tk.ID)
		elapsed := time.Since(start)
		tbFailIf(t, err != nil || done.Status != state.TaskStatusCancelled, "expected cancelled task, got %+v err=%v", done, err)
		tbFailIf(t, elapsed > 2*time.Second, "CancelTask took %s; expected immediate abort during 10s retry backoff", elapsed)
		tbGotEq(t, attempts.Load(), 1, "expected 1 attempt before cancel during backoff, got %d")
	})
}
func TestBotTaskStageAnchorOnSpawnAndActiveTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	th := &taskTestHarness{
		kind: "stageanchorfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_task", Text: "ok:" + opts.Prompt}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	h.lanesMu.RLock()
	lane := h.lanes["ops"]
	h.lanesMu.RUnlock()
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn = "sess_active", 7
	lane.turnMu.Unlock()
	workerTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Refactor timeline", Prompt: "work", Delivery: state.TaskDeliveryWake})
	tbFailIf(t, err != nil, "SpawnTask worker: %v", err)
	deskTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop, Title: "Async desktop check", Prompt: "desktop", Delivery: state.TaskDeliveryReceipt})
	tbFailIf(t, err != nil, "SpawnTask desktop: %v", err)
	routineTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Hourly check", Prompt: "routine", Delivery: state.TaskDeliveryReceipt})
	tbFailIf(t, err != nil, "SpawnTask routine: %v", err)
	managedDeskTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop, Title: "Sync desktop", Prompt: "sync-desktop", Delivery: state.TaskDeliveryReceipt, ManagedDelivery: true})
	tbFailIf(t, err != nil, "SpawnTask managed desktop: %v", err)
	silentTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Quiet job", Prompt: "silent", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask silent: %v", err)
	replyTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Collab reply", Prompt: "collab", Delivery: state.TaskDeliveryReceipt, ReplyToBotID: "other", ReplyDelivery: state.TaskReplyDeliveryRecord})
	tbFailIf(t, err != nil, "SpawnTask replyToBot: %v", err)
	rp, err := store.CreateRipple(state.Ripple{ID: "rip_anchor_1", BotID: "ops", Title: "Ripple", Goal: "goal", Status: state.RippleStatusActive, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	rippleMemberTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Ripple worker", Prompt: "member", RippleID: rp.ID, Delivery: state.TaskDeliveryWake})
	tbFailIf(t, err != nil, "SpawnTask ripple member: %v", err)
	for _, id := range []string{workerTk.ID, deskTk.ID, routineTk.ID, managedDeskTk.ID, silentTk.ID, replyTk.ID, rippleMemberTk.ID} {
		if _, err := h.WaitTask(ctx, id); err != nil {
			t.Fatalf("WaitTask(%s): %v", id, err)
		}
	}
	if got := h.getBotLatestStage("ops"); got != nil {
		t.Fatalf("SpawnTask stage anchor must not overwrite LatestStage, got %+v", got)
	}
	msgs, stageByTask := tbVal(h.Messages("ops", 50))(t, "Messages: %v"), map[string]state.ChatMessage{}
	for _, m := range msgs {
		if m.Role == "stage" && m.Stage != nil && m.Stage.Kind == "task" {
			stageByTask[m.Stage.TaskID] = m
		}
	}
	tbFailIf(t, len(stageByTask) != 2, "expected exactly 2 task stage anchors (worker + async desktop), got %d: %+v", len(stageByTask), stageByTask)
	for _, want := range []struct {
		id, title string
	}{{workerTk.ID, "Refactor timeline"}, {deskTk.ID, "Async desktop check"}} {
		m, ok := stageByTask[want.id]
		if !ok {
			t.Fatalf("missing stage anchor for %s", want.id)
		}
		if m.SessionID != "sess_active" || m.Turn != 7 {
			t.Fatalf("stage anchor for %s expected session=sess_active turn=7, got session=%q turn=%d", want.id, m.SessionID, m.Turn)
		}
		tbFailIf(t, m.Stage.Title != want.title || (m.Stage.Subtitle != state.TaskStatusQueued && m.Stage.Subtitle != state.TaskStatusRunning && m.Stage.Subtitle != state.TaskStatusCompleted), "unexpected stage ref for %s: %+v", want.id, m.Stage)
	}
	for _, excluded := range []string{routineTk.ID, managedDeskTk.ID, silentTk.ID, replyTk.ID, rippleMemberTk.ID} {
		if _, found := stageByTask[excluded]; found {
			t.Fatalf("did not expect stage anchor for %s", excluded)
		}
	}
}

func TestDeliverTaskResultHopLimitDegradesToCleanReceipt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var mainWakeCalls atomic.Int32
	mainStarted := make(chan string, 1)
	mainRelease := make(chan struct{})
	longHead := "LONG_RESULT_HEAD: 3 clusters checked, 0 alerts."
	longTail := "LONG_RESULT_TAIL: all nodes healthy."
	longOutput := longHead + "\n" + strings.Repeat("x", maxWakeOutputRunes+500) + "\n" + longTail

	th := &taskTestHarness{
		kind: "hoplimitreceipt",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "hold-main-busy") {
					select {
					case mainStarted <- opts.Prompt:
					default:
					}
					select {
					case <-mainRelease:
					case <-runCtx.Done():
						return nil, runCtx.Err()
					}
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_s1", Text: "main finished"}, nil
				}
				mainWakeCalls.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_s1", Text: "unexpected wake"}, nil
			}
			switch opts.Prompt {
			case "long-job":
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "t_s1", Text: longOutput}, nil
			case "silent-noreply":
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "t_s2", Text: "NO_REPLY"}, nil
			case "busy-job":
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "t_s3", Text: "Busy lane result: disk OK"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "t_s0", Text: "done:" + opts.Prompt}, nil
			}
		},
	}

	h, store := newTaskTestHub(t, th, nil)
	forbidden := []string{
		"[Task completed:",
		"[Task failed:",
		"[Task cancelled:",
		"[Coordinator action:",
		"NO_REPLY",
		"send_message",
		"kind=worker",
		"pebble task read",
		"[Output truncated",
		"[Note: this worker's raw result",
	}
	assertNoLeakedPrompts := func(msgs []state.ChatMessage) {
		t.Helper()
		for _, m := range msgs {
			for _, bad := range forbidden {
				tbFailIf(t, strings.Contains(m.Text, bad), "visible message leaked internal prompt token %q: %+v", bad, m)
			}
			tbFailIf(t, m.Role == "system" && m.From == "system", "hop-limit fallback must not append raw system prompt bubble: %+v", m)
		}
	}

	// 1. Long completed task at MaxBotHopDepth -> clean receipt without truncation/internal directives, downgraded in DB.
	longTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Cluster Audit", Prompt: "long-job", Delivery: state.TaskDeliveryWake, Hop: MaxBotHopDepth})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, longTk.ID)))

	gotLong, err := h.GetTask(longTk.ID)
	tbFailIf(t, err != nil || gotLong.Delivery != state.TaskDeliveryReceipt, "expected delivery downgraded to receipt, got %+v err=%v", gotLong, err)
	pending, err := store.ListPendingTaskReceipts("ops", 10)
	tbFailIf(t, err != nil || len(pending) != 1 || pending[0].ID != longTk.ID, "expected hop-limit task in pending receipts, got %+v err=%v", pending, err)

	msgs, err := h.Messages("ops", 50)
	tbMust(t, err)
	assertNoLeakedPrompts(msgs)
	foundLong := false
	for _, m := range msgs {
		if m.Role == "assistant" && m.From == "task:Cluster Audit" && m.Stage != nil && m.Stage.TaskID == longTk.ID {
			tbFailIf(t, !strings.Contains(m.Text, longHead) || !strings.Contains(m.Text, longTail), "expected readable full output preserved in receipt, got len=%d", len(m.Text))
			foundLong = true
		}
	}
	tbFailIf(t, !foundLong, "missing clean assistant receipt for long task: %+v", msgs)

	// 2. NO_REPLY completed task at MaxBotHopDepth -> suppressed cleanly (no NO_REPLY bubble).
	nrTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Silent Check", Prompt: "silent-noreply", Delivery: state.TaskDeliveryWake, Hop: MaxBotHopDepth})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, nrTk.ID)))
	msgs, err = h.Messages("ops", 50)
	tbMust(t, err)
	assertNoLeakedPrompts(msgs)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "assistant" && m.From == "task:Silent Check", "NO_REPLY task at hop limit must not emit assistant bubble: %+v", m)
	}

	// 3. Direct unit checks for failed & cancelled tasks at MaxBotHopDepth:
	//    - worker tasks already have a role:"stage" card, so failed/cancelled skips duplicate English bubbles;
	//    - routine tasks have no stage card, so failed/cancelled falls back to Role:"system", From:"error".
	h.deliverTaskResult(state.BotTask{
		ID:       "tsk_hop_fail",
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "Deploy Check",
		Status:   state.TaskStatusFailed,
		Delivery: state.TaskDeliveryWake,
		Error:    "upstream returned 503",
	}, MaxBotHopDepth)
	h.deliverTaskResult(state.BotTask{
		ID:       "tsk_hop_cancel",
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "Backup Sync",
		Status:   state.TaskStatusCancelled,
		Delivery: state.TaskDeliveryWake,
		Error:    "cancelled by user",
	}, MaxBotHopDepth)
	h.deliverTaskResult(state.BotTask{
		ID:       "tsk_hop_routine_fail",
		BotID:    "ops",
		Kind:     state.TaskKindRoutine,
		Title:    "Nightly Audit",
		Status:   state.TaskStatusFailed,
		Delivery: state.TaskDeliveryWake,
		Error:    "upstream returned 503",
	}, MaxBotHopDepth)
	h.deliverTaskResult(state.BotTask{
		ID:       "tsk_hop_routine_cancel",
		BotID:    "ops",
		Kind:     state.TaskKindRoutine,
		Title:    "Nightly Backup",
		Status:   state.TaskStatusCancelled,
		Delivery: state.TaskDeliveryWake,
		Error:    "cancelled by user",
	}, MaxBotHopDepth)

	msgs, err = h.Messages("ops", 50)
	tbMust(t, err)
	assertNoLeakedPrompts(msgs)
	foundWorkerFail, foundRoutineFail, foundRoutineCancel := false, false, false
	for _, m := range msgs {
		tbFailIf(t, m.Stage != nil && m.Stage.TaskID == "tsk_hop_cancel", "cancelled worker with stage card must skip duplicate cancelled receipt bubble: %+v", m)
		if m.Role == "system" && m.From == "error" && m.Text == "Task failed: upstream returned 503" && m.Stage != nil && m.Stage.TaskID == "tsk_hop_fail" {
			foundWorkerFail = true
		}
		if m.Role == "system" && m.From == "error" && m.Text == "Task failed: upstream returned 503" && m.Stage != nil && m.Stage.TaskID == "tsk_hop_routine_fail" {
			foundRoutineFail = true
		}
		if m.Role == "system" && m.From == "error" && m.Text == "Task cancelled: cancelled by user" && m.Stage != nil && m.Stage.TaskID == "tsk_hop_routine_cancel" {
			foundRoutineCancel = true
		}
	}
	tbFailIf(t, !foundWorkerFail, "missing fallback system error card for failed worker at hop limit: %+v", msgs)
	tbFailIf(t, !foundRoutineFail, "missing fallback system error card for routine failure at hop limit: %+v", msgs)
	tbFailIf(t, !foundRoutineCancel, "missing fallback system error card for routine cancel at hop limit: %+v", msgs)

	// 4. Busy main bot + hop limit -> single clean receipt (no duplicate, no raw system fallback).
	mainDone := make(chan error, 1)
	go func() {
		_, sendErr := h.Send(ctx, "ops", "hold-main-busy", SendOptions{Source: "web"})
		mainDone <- sendErr
	}()
	select {
	case mainPrompt := <-mainStarted:
		tbFailIf(t, !strings.Contains(mainPrompt, "[Background task receipt") || !strings.Contains(mainPrompt, longHead), "expected downgraded hop-limit receipt injected into next main prompt, got:\n%s", mainPrompt)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main bot lane to become busy")
	}
	busyTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Busy Hop Check", Prompt: "busy-job", Delivery: state.TaskDeliveryWake, Hop: MaxBotHopDepth})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, busyTk.ID)))
	close(mainRelease)
	select {
	case sendErr := <-mainDone:
		tbMust(t, sendErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main bot turn to finish")
	}

	msgs, err = h.Messages("ops", 50)
	tbMust(t, err)
	assertNoLeakedPrompts(msgs)
	busyReceipts := 0
	for _, m := range msgs {
		if m.Role == "assistant" && m.From == "task:Busy Hop Check" && m.Text == "Busy lane result: disk OK" {
			busyReceipts++
		}
	}
	tbFailIf(t, busyReceipts != 1, "expected exactly 1 clean receipt when main bot busy at hop limit, got %d (msgs=%+v)", busyReceipts, msgs)
	tbFailIf(t, mainWakeCalls.Load() != 0, "expected 0 coordinator wake calls at MaxBotHopDepth, got %d", mainWakeCalls.Load())
}

func TestTaskWakeNilSafetyGuards(t *testing.T) {
	t.Parallel()
	var nilHub *Hub
	nilHub.deliverTaskResult(state.BotTask{ID: "tsk_nil", BotID: "ops", Delivery: state.TaskDeliveryWake}, 0)
	nilHub.deliverTaskOutcomeOnce(nil, state.BotTask{ID: "tsk_nil", BotID: "ops", Delivery: state.TaskDeliveryWake}, 0, false)
	nilHub.deliverTaskCancellationOutcome(nil, state.BotTask{ID: "tsk_nil", BotID: "ops", Delivery: state.TaskDeliveryWake}, 0, false, state.TaskStatusRunning, taskCancelOptions{notifyCoordinator: true})
	nilHub.deliverTaskBotReply(state.BotTask{ID: "tsk_nil", BotID: "ops", ReplyToBotID: "ops"}, 0)
	nilHub.flushTaskWakeEntriesWithAttempt("ops", []pendingTaskWakeEntry{{taskID: "tsk_nil", summary: "hi", hop: 1}}, 0)
	nilHub.enqueueTaskWakeCoalesced(state.BotTask{ID: "tsk_nil", BotID: "ops"}, "hi", 1)

	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "nilfn"}, nil)
	h.setTaskWakeCoalesceWindow(-1)
	if _, _, err := h.executeViaRunnerOrLocal(context.Background(), "run_nil", state.InFlightOwnerBot, "ops", false, false, "nilfn", nil, harness.RunOptions{}, 0, nil); err == nil {
		t.Fatal("expected error from executeViaRunnerOrLocal with nil runner")
	}
	emptyHub := &Hub{}
	if _, _, err := emptyHub.buildTurnRuntimeEnv(context.Background(), &botLane{}, config.BotConfig{ID: "ops", Harness: "nilfn"}, SendOptions{}); err == nil {
		t.Fatal("expected error from buildTurnRuntimeEnv with nil registry")
	}
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "NilFn Wake", Prompt: "run", Delivery: state.TaskDeliveryWake})
	tbMust(t, err)
	done, err := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted, "expected nil-fn taskTestHarness task to complete cleanly, got %+v err=%v", done, err)
	waitForHubCondition(t, 3*time.Second, func() bool {
		rows, lErr := h.store.ListAllPendingTaskWakes()
		return lErr == nil && len(rows) == 0
	}, "nil-fn wake turn completed and cleared pending wake without SIGSEGV")
}
