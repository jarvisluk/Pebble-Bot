package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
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

func TestAsyncDesktopTaskTakeoverSuspendAndResumePastTimeout(t *testing.T) {
	t.Parallel()
	var (
		h       *Hub
		turnNum atomic.Int32
		mu      sync.Mutex
		prompts []string
	)
	turn1Entered := make(chan struct{})
	releaseTurn1 := make(chan struct{})

	th := &taskTestHarness{
		kind: "deskasync",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnNum.Add(1)
			mu.Lock()
			prompts = append(prompts, opts.Prompt)
			mu.Unlock()
			if n == 1 {
				taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Sign in to DSM", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				close(turn1Entered)
				select {
				case <-releaseTurn1:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return &harness.TurnResult{
					BotID: opts.Bot.ID,
					Text:  "Opened DSM login page and requested takeover",
					Tools: []string{"node_exec", "request_takeover"},
				}, nil
			}
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  "Configured reverse proxy after login",
				Tools: []string{"node_exec"},
			}, nil
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "deskasync"
		cfg.DesktopModel = "cheap-desktop"
	})

	type deskRes struct {
		res *DesktopTaskResult
		err error
	}
	doneCh := make(chan deskRes, 1)
	go func() {
		r, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
			BotID:      "ops",
			Target:     "local",
			Mode:       DesktopTaskModeDesktop,
			Goal:       "Configure DSM reverse proxy",
			TimeoutSec: 1,
		})
		doneCh <- deskRes{res: r, err: err}
	}()

	<-turn1Entered
	close(releaseTurn1)

	var taskID string
	waitForHubCondition(t, 2*time.Second, func() bool {
		list, err := h.ListTasks("ops", state.TaskListFilter{Limit: 10})
		if err != nil || len(list) == 0 {
			return false
		}
		taskID = list[0].ID
		return list[0].Status == state.TaskStatusWaitingTakeover
	}, "task parked in waiting_takeover")

	time.Sleep(1250 * time.Millisecond)

	tk, err := h.GetTask(taskID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if tk.Status != state.TaskStatusWaitingTakeover {
		t.Fatalf("expected task to stay in waiting_takeover past TimeoutSec=1, got status=%s err=%q", tk.Status, tk.Error)
	}
	if len(h.Desktop().ListTakeovers()) != 1 {
		t.Fatalf("expected 1 active takeover, got %+v", h.Desktop().ListTakeovers())
	}

	if !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "Logged in with 2FA") {
		t.Fatal("ResolveTakeover returned false")
	}

	out := <-doneCh
	if out.err != nil {
		t.Fatalf("RunDesktopTaskResult failed: %v", out.err)
	}
	if out.res == nil || out.res.Turn == nil || out.res.Turn.Text != "Configured reverse proxy after login" {
		t.Fatalf("unexpected desktop task result: %+v", out.res)
	}
	if turnNum.Load() != 2 {
		t.Fatalf("expected 2 turns, got %d", turnNum.Load())
	}

	mu.Lock()
	p2 := prompts[1]
	mu.Unlock()
	for _, want := range []string{
		"Configure DSM reverse proxy",
		"Opened DSM login page and requested takeover",
		"Logged in with 2FA",
	} {
		if !strings.Contains(p2, want) {
			t.Fatalf("turn 2 resume prompt missing %q:\n%s", want, p2)
		}
	}

	if st := h.Desktop().ScreenState("local"); st.Owner != desktop.OwnerIdle {
		t.Fatalf("expected screen idle after desktop task completion, got %+v", st)
	}
	if holder := h.ActiveDesktopTaskBot("local"); holder != "" {
		t.Fatalf("expected desktop task lock released, got %q", holder)
	}
}

func TestAsyncDesktopTaskTakeoverEarlyResolveBeforeTurn1Ends(t *testing.T) {
	t.Parallel()
	var (
		h       *Hub
		turnNum atomic.Int32
	)
	turn1Entered := make(chan struct{})
	releaseTurn1 := make(chan struct{})

	th := &taskTestHarness{
		kind: "deskearly",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnNum.Add(1)
			if n == 1 {
				taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Scan QR", "", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				close(turn1Entered)
				<-releaseTurn1
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "turn 1 done"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "turn 2 done"}, nil
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "deskearly"
		cfg.DesktopModel = "cheap-desktop"
	})

	doneCh := make(chan *DesktopTaskResult, 1)
	errCh := make(chan error, 1)
	go func() {
		r, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
			BotID:  "ops",
			Target: "local",
			Mode:   DesktopTaskModeDesktop,
			Goal:   "Complete QR login",
		})
		if err != nil {
			errCh <- err
			return
		}
		doneCh <- r
	}()

	<-turn1Entered
	waitForHubCondition(t, 2*time.Second, func() bool {
		return len(h.Desktop().ListTakeovers()) == 1
	}, "takeover registered")
	if !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "done early") {
		t.Fatal("early ResolveTakeover failed")
	}
	close(releaseTurn1)

	select {
	case err := <-errCh:
		t.Fatalf("RunDesktopTaskResult failed: %v", err)
	case res := <-doneCh:
		if res.Turn == nil || res.Turn.Text != "turn 2 done" {
			t.Fatalf("expected turn 2 done after early resolve, got %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for early-resolved desktop task")
	}
}

func TestAsyncDesktopTaskCancelWhileWaitingTakeover(t *testing.T) {
	t.Parallel()
	var h *Hub
	th := &taskTestHarness{
		kind: "deskcancel",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "2FA needed", "", "local"); !ok {
				return nil, errors.New("BeginTaskTakeover failed")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "waiting for user"}, nil
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "deskcancel"
		cfg.DesktopModel = "cheap-desktop"
	})

	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "Cancel during takeover",
		Async:  true,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult async failed: %v", err)
	}

	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(res.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task in waiting_takeover")

	var cuDir string
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(res.TaskID)
		if err != nil {
			return false
		}
		cuDir = tk.Workdir
		return cuDir != ""
	}, "task workdir recorded")

	if _, err := h.CancelTask(res.TaskID); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}

	finished, err := h.WaitTask(context.Background(), res.TaskID)
	if err != nil {
		t.Fatalf("WaitTask: %v", err)
	}
	if finished.Status != state.TaskStatusCancelled {
		t.Fatalf("expected cancelled status, got %s", finished.Status)
	}
	if len(h.Desktop().ListTakeovers()) != 0 {
		t.Fatalf("expected takeovers cleared on cancel, got %+v", h.Desktop().ListTakeovers())
	}
	waitForHubCondition(t, 2*time.Second, func() bool {
		return h.Desktop().ScreenState("local").Owner == desktop.OwnerIdle && h.ActiveDesktopTaskBot("local") == ""
	}, "desktop lease released")
	waitForHubCondition(t, 2*time.Second, func() bool {
		_, statErr := os.Stat(cuDir)
		return os.IsNotExist(statErr)
	}, "temp workdir removed on cancel")
}

func TestAsyncDesktopTaskTurnErrorClearsOrphanTakeover(t *testing.T) {
	t.Parallel()
	var h *Hub
	th := &taskTestHarness{
		kind: "deskerr",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Need login", "", "local"); !ok {
				return nil, errors.New("BeginTaskTakeover failed")
			}
			return nil, errors.New("synthetic harness crash")
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "deskerr"
		cfg.DesktopModel = "cheap-desktop"
	})

	_, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "Crash after takeover",
	})
	if err == nil {
		t.Fatal("expected error from failing turn")
	}
	if len(h.Desktop().ListTakeovers()) != 0 {
		t.Fatalf("expected orphan takeover cleared on turn failure, got %+v", h.Desktop().ListTakeovers())
	}
}

func TestSyncDesktopTaskTakeoverPausesParentBotLaneTimeout(t *testing.T) {
	t.Parallel()
	var (
		h           *Hub
		childCalls  atomic.Int32
		parentCalls atomic.Int32
	)
	childTaskIDCh := make(chan string, 1)

	th := &taskTestHarness{
		kind: "desksync",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if tid := opts.ExtraEnv["PEBBLE_TASK_ID"]; tid != "" {
				n := childCalls.Add(1)
				if n == 1 {
					if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Login needed", "", "local"); !ok {
						return nil, errors.New("BeginTaskTakeover failed")
					}
					childTaskIDCh <- tid
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "paused"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "child resumed"}, nil
			}
			parentCalls.Add(1)
			r, err := h.RunDesktopTaskResult(ctx, DesktopTaskRequest{
				BotID:      "ops",
				Target:     "local",
				Mode:       DesktopTaskModeDesktop,
				Goal:       "Sync child takeover",
				TimeoutSec: 1,
			})
			if err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "parent:" + r.Turn.Text}, nil
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "desksync"
		cfg.DesktopModel = "cheap-desktop"
		cfg.Bots[0].TimeoutSec = 1
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})

	type sendRes struct {
		res *harness.TurnResult
		err error
	}
	doneCh := make(chan sendRes, 1)
	go func() {
		r, err := h.Send(context.Background(), "ops", "run sync desktop task", SendOptions{})
		doneCh <- sendRes{res: r, err: err}
	}()

	childID := <-childTaskIDCh
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(childID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "child in waiting_takeover")

	time.Sleep(1250 * time.Millisecond)

	select {
	case out := <-doneCh:
		t.Fatalf("parent main lane timed out prematurely while child waited on takeover: res=%+v err=%v", out.res, out.err)
	default:
	}

	if !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "user logged in") {
		t.Fatal("ResolveTakeover failed")
	}

	out := <-doneCh
	if out.err != nil {
		t.Fatalf("parent Send failed: %v", out.err)
	}
	if out.res == nil || out.res.Text != "parent:child resumed" {
		t.Fatalf("unexpected parent result: %+v", out.res)
	}
	if parentCalls.Load() != 1 || childCalls.Load() != 2 {
		t.Fatalf("unexpected call counts parent=%d child=%d", parentCalls.Load(), childCalls.Load())
	}
}

func TestMainBotAsyncTakeoverWakeupAndReplaceNoDoubleWake(t *testing.T) {
	t.Parallel()
	var (
		h     *Hub
		calls atomic.Int32
	)
	th := &taskTestHarness{
		kind: "botasync",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := calls.Add(1)
			if n == 1 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "Please scan QR"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "Resumed after scan: " + opts.Prompt}, nil
		},
	}

	h, store := newTaskTestHub(t, th, nil)

	if _, err := h.Send(context.Background(), "ops", "open app", SendOptions{}); err != nil {
		t.Fatalf("initial Send failed: %v", err)
	}

	if _, ok := h.BeginBotTakeover("ops", "local", "Ops", "First QR", "App", "local"); !ok {
		t.Fatal("first BeginBotTakeover failed")
	}
	h2, ok := h.BeginBotTakeover("ops", "local", "Ops", "Second QR", "App", "local")
	if !ok {
		t.Fatal("second BeginBotTakeover failed")
	}

	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("replacing takeover must not trigger a wakeup turn, got calls=%d", calls.Load())
	}

	if !h.Desktop().ResolveTakeover(h2.ID, "QR scanned") {
		t.Fatal("ResolveTakeover failed")
	}

	var (
		msgs              []state.ChatMessage
		foundVisibleReply bool
	)
	waitForHubCondition(t, 2*time.Second, func() bool {
		if calls.Load() < 2 {
			return false
		}
		cur, mErr := h.Messages("ops", 50)
		if mErr != nil {
			return false
		}
		msgs = cur
		for _, m := range cur {
			if m.Role == "assistant" && strings.Contains(m.Text, "Resumed after scan:") {
				foundVisibleReply = true
				return true
			}
		}
		return false
	}, "main bot woken and reply persisted after takeover resolved")

	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(m.Text, "[Human Takeover Completed]") {
			t.Fatalf("internal takeover wakeup leaked into user chat bubble: %+v", m)
		}
	}
	exported, _, err := store.ExportMessagesSince(0, 500)
	if err != nil {
		t.Fatalf("ExportMessagesSince: %v", err)
	}
	var foundInternalWake bool
	for _, row := range exported {
		if row.BotID != "ops" {
			continue
		}
		if row.Role == "internal" && strings.Contains(row.Text, "[Human Takeover Completed]") {
			foundInternalWake = true
		}
		if row.Role == "user" && strings.Contains(row.Text, "[Human Takeover Completed]") {
			t.Fatalf("internal takeover wakeup persisted as role=user: %+v", row)
		}
	}
	if !foundInternalWake || !foundVisibleReply {
		t.Fatalf("expected internal wake=%v and visible reply=%v in msgs=%+v exported=%+v", foundInternalWake, foundVisibleReply, msgs, exported)
	}
}

func TestApprovalAndQuestionWaitPauseTurnTimeout(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "aprqpause",
		caps: harness.PermissionCapabilities{
			Modes:               []string{config.PermissionModeAsk, config.PermissionModeAuto},
			InteractiveApproval: true,
		},
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			turnCtx, cancel := harness.NewPausableTimeout(ctx, 150*time.Millisecond)
			defer cancel()

			pResp, err := opts.OnPermission(turnCtx, harness.PermissionRequest{
				ToolName: "bash",
				Summary:  "echo hi",
			})
			if err != nil {
				return nil, err
			}
			qResp, err := opts.OnQuestion(turnCtx, harness.QuestionRequest{
				Title:  "Pick target",
				Fields: []harness.QuestionField{{Key: "env", Title: "Env", Type: "string"}},
			})
			if err != nil {
				return nil, err
			}
			ans, _ := qResp.Answers["env"].(string)
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  pResp.Decision + ":" + ans,
			}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].PermissionMode = config.PermissionModeAsk
		cfg.Bots[0].TimeoutSec = 1
	})

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:          "ops",
		Kind:           state.TaskKindWorker,
		PermissionMode: config.PermissionModeAsk,
		Prompt:         "wait approval then question",
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}

	var aprID string
	waitForHubCondition(t, 2*time.Second, func() bool {
		list := h.ListApprovals("ops")
		if len(list) == 1 {
			aprID = list[0].ID
			return true
		}
		return false
	}, "pending approval")

	time.Sleep(300 * time.Millisecond)
	if _, err := h.ReplyApproval(aprID, "allow_once", "allow_once", ""); err != nil {
		t.Fatalf("ReplyApproval: %v", err)
	}

	var qID string
	waitForHubCondition(t, 2*time.Second, func() bool {
		list := h.ListQuestions("ops")
		if len(list) == 1 {
			qID = list[0].ID
			return true
		}
		return false
	}, "pending question")

	time.Sleep(300 * time.Millisecond)
	if _, err := h.AnswerQuestion(qID, map[string]any{"env": "prod"}, false, ""); err != nil {
		t.Fatalf("AnswerQuestion: %v", err)
	}

	finished, err := h.WaitTask(context.Background(), tk.ID)
	if err != nil {
		t.Fatalf("WaitTask: %v", err)
	}
	if finished.Status != state.TaskStatusCompleted || finished.Output != "allow_once:prod" {
		t.Fatalf("expected completed allow_once:prod, got status=%s output=%q err=%q", finished.Status, finished.Output, finished.Error)
	}
}

func TestDesktopTaskBusyErrorMentionsPendingTakeover(t *testing.T) {
	t.Parallel()
	var h *Hub
	th := &taskTestHarness{
		kind: "deskbusytakeover",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "QR login required", "WeChat", "local"); !ok {
				return nil, errors.New("BeginTaskTakeover failed")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "waiting takeover"}, nil
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "deskbusytakeover"
		cfg.DesktopModel = "cheap-desktop"
	})

	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "First task waiting takeover",
		Async:  true,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult async failed: %v", err)
	}

	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(res.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task waiting_takeover")

	_, busyErr := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "Second colliding task",
	})
	if !errors.Is(busyErr, ErrDesktopTaskBusy) {
		t.Fatalf("expected ErrDesktopTaskBusy, got %v", busyErr)
	}
	if !strings.Contains(busyErr.Error(), "waiting for human takeover") || !strings.Contains(busyErr.Error(), res.TaskID) {
		t.Fatalf("expected busy error to mention waiting for human takeover and taskId %s, got %q", res.TaskID, busyErr.Error())
	}

	if _, err := h.CancelTask(res.TaskID); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), res.TaskID); err != nil {
		t.Fatalf("WaitTask: %v", err)
	}
	waitForHubCondition(t, 2*time.Second, func() bool {
		return h.ActiveDesktopTaskBot("local") == ""
	}, "desktop lock released")
}

func TestRemoteNodeOfflineAndReconnectClearWaitingTakeover(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "remotetakeovercleanup"}
	h, store := newTaskTestHub(t, th, nil)

	offTask, err := store.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Prompt:   "remote offline takeover",
		Status:   state.TaskStatusWaitingTakeover,
		DeviceID: "mac-remote",
	})
	if err != nil {
		t.Fatalf("CreateBotTask offline: %v", err)
	}
	h.Desktop().StartTakeover("mac-remote", "ops", "Ops", "Need 2FA", "Chrome", offTask.ID, "mac-remote", h.HostID())
	if len(h.Desktop().ListTakeovers()) != 1 {
		t.Fatalf("expected 1 pending takeover before offline, got %+v", h.Desktop().ListTakeovers())
	}

	h.handleRemoteNodeOffline("mac-remote", nil)

	gotOff, err := h.GetTask(offTask.ID)
	if err != nil {
		t.Fatalf("GetTask offline: %v", err)
	}
	if gotOff.Status != state.TaskStatusFailed || gotOff.Error != "remote device offline" {
		t.Fatalf("expected offline task failed with 'remote device offline', got status=%s err=%q", gotOff.Status, gotOff.Error)
	}
	if len(h.Desktop().ListTakeovers()) != 0 {
		t.Fatalf("expected takeovers cleared on offline, got %+v", h.Desktop().ListTakeovers())
	}

	reconnTask, err := store.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Prompt:   "remote reconnect orphan takeover",
		Status:   state.TaskStatusWaitingTakeover,
		DeviceID: "mac-remote",
	})
	if err != nil {
		t.Fatalf("CreateBotTask reconnect: %v", err)
	}
	h.Desktop().StartTakeover("mac-remote", "ops", "Ops", "Scan QR", "App", reconnTask.ID, "mac-remote", h.HostID())
	if len(h.Desktop().ListTakeovers()) != 1 {
		t.Fatalf("expected 1 pending takeover before reconnect, got %+v", h.Desktop().ListTakeovers())
	}

	h.handleRemoteNodeReconnected("mac-remote", node.NodeInfo{ID: "mac-remote", Name: "Mac"}, nil)

	gotReconn, err := h.GetTask(reconnTask.ID)
	if err != nil {
		t.Fatalf("GetTask reconnect: %v", err)
	}
	if gotReconn.Status != state.TaskStatusFailed || !strings.Contains(gotReconn.Error, "lost after node reconnect") {
		t.Fatalf("expected orphan reconnect task failed, got status=%s err=%q", gotReconn.Status, gotReconn.Error)
	}
	if len(h.Desktop().ListTakeovers()) != 0 {
		t.Fatalf("expected takeovers cleared on reconnect, got %+v", h.Desktop().ListTakeovers())
	}
}

func TestAsyncDesktopTaskCancelNotifiesMainSession(t *testing.T) {
	t.Parallel()
	var (
		h       *Hub
		mu      sync.Mutex
		wokeLog []string
	)
	th := &taskTestHarness{
		kind: "deskcancelwake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if taskID == "" {
				mu.Lock()
				wokeLog = append(wokeLog, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "acknowledged cancellation"}, nil
			}
			if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Google OAuth login", "Gemini", "local"); !ok {
				return nil, errors.New("BeginTaskTakeover failed")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "waiting for OAuth takeover"}, nil
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "deskcancelwake"
		cfg.DesktopModel = "cheap-desktop"
	})

	wakeRes, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeDesktop,
		Goal:     "OAuth flow wake",
		Async:    true,
		Delivery: state.TaskDeliveryWake,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult wake failed: %v", err)
	}
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(wakeRes.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover
	}, "wake task in waiting_takeover")

	if _, err := h.CancelTask(wakeRes.TaskID); err != nil {
		t.Fatalf("CancelTask wake: %v", err)
	}

	waitForHubCondition(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range wokeLog {
			if strings.Contains(p, "[Task cancelled:") && strings.Contains(p, wakeRes.TaskID) {
				return true
			}
		}
		return false
	}, "main session woken with cancelled task notification")

	receiptRes, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeDesktop,
		Goal:     "OAuth flow receipt",
		Async:    true,
		Delivery: state.TaskDeliveryReceipt,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult receipt failed: %v", err)
	}
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(receiptRes.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover
	}, "receipt task in waiting_takeover")

	if _, err := h.CancelTask(receiptRes.TaskID); err != nil {
		t.Fatalf("CancelTask receipt: %v", err)
	}

	waitForHubCondition(t, 2*time.Second, func() bool {
		msgs, _ := h.Messages("ops", 50)
		for _, m := range msgs {
			if strings.Contains(m.Text, "Task cancelled:") && m.Stage != nil && m.Stage.TaskID == receiptRes.TaskID {
				return true
			}
		}
		return false
	}, "main session received cancelled task receipt")
}

func TestMainChatInterruptDoesNotKillAsyncDesktopTaskOrTakeover(t *testing.T) {
	t.Parallel()
	var h *Hub
	th := &taskTestHarness{
		kind: "deskinterruptiso",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if taskID == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
			}
			if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Complete login", "Gemini", "local"); !ok {
				return nil, errors.New("BeginTaskTakeover failed")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "waiting"}, nil
		},
	}

	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "deskinterruptiso"
		cfg.DesktopModel = "cheap-desktop"
	})

	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "Background desktop login",
		Async:  true,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult async failed: %v", err)
	}
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(res.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "async desktop task waiting for takeover")

	interrupted, err := h.Interrupt("ops")
	if err != nil || interrupted {
		t.Fatalf("expected Interrupt(ops) with only async desktop task to return (false, nil), got (%v, %v)", interrupted, err)
	}
	tk, err := h.GetTask(res.TaskID)
	if err != nil || tk.Status != state.TaskStatusWaitingTakeover {
		t.Fatalf("async desktop task must survive main Interrupt, got task=%+v err=%v", tk, err)
	}
	if len(h.Desktop().ListTakeovers()) != 1 {
		t.Fatalf("async desktop task takeover must survive main Interrupt, got %+v", h.Desktop().ListTakeovers())
	}

	_, _ = h.CancelTask(res.TaskID)
}

func TestHubRestartDuringTakeoverSettlesAsInterruptedAndNotifiesMainSession(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "sessions.json")
	store1, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var h1 *Hub
	th1 := &taskTestHarness{
		kind: "deskrestart",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if _, ok := h1.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Sign in", "Gemini", "local"); !ok {
				return nil, errors.New("BeginTaskTakeover failed")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "waiting for login"}, nil
		},
	}
	reg1 := harness.NewRegistry()
	reg1.Register(th1)
	cfg1 := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      stateFile,
		DesktopHarness: "deskrestart",
		DesktopModel:   "cheap-desktop",
		Bots:           []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "deskrestart"}},
	}
	h1 = New(cfg1, store1, nil, reg1)
	h1.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	res, err := h1.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeDesktop,
		Goal:     "Restart during takeover",
		Async:    true,
		Delivery: state.TaskDeliveryWake,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult async failed: %v", err)
	}
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h1.GetTask(res.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover
	}, "task in waiting_takeover before restart")

	h1.Close()

	store2, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()

	afterClose, ok, err := store2.GetBotTask(res.TaskID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask after close: ok=%v err=%v", ok, err)
	}
	if afterClose.Status == state.TaskStatusCancelled {
		t.Fatalf("hub shutdown must not stamp waiting_takeover task as cancelled, got %+v", afterClose)
	}

	var (
		mu       sync.Mutex
		wokeText string
	)
	th2 := &taskTestHarness{
		kind: "deskrestart",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			wokeText = opts.Prompt
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "informed user of restart interruption"}, nil
		},
	}
	reg2 := harness.NewRegistry()
	reg2.Register(th2)
	h2 := New(&config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      stateFile,
		DesktopHarness: "deskrestart",
		DesktopModel:   "cheap-desktop",
		Bots:           []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "deskrestart"}},
	}, store2, nil, reg2)
	defer h2.Close()

	settled, err := h2.GetTask(res.TaskID)
	if err != nil {
		t.Fatalf("GetTask after restart: %v", err)
	}
	if settled.Status != state.TaskStatusFailed || settled.Error != "interrupted by hub restart" {
		t.Fatalf("expected failed/interrupted by hub restart after restart, got status=%s err=%q", settled.Status, settled.Error)
	}
	waitForHubCondition(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(wokeText, res.TaskID) && strings.Contains(wokeText, "interrupted by hub restart")
	}, "main session woken after restart with interrupted task failure")
}
