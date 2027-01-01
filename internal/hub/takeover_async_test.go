package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/push"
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
	var h *Hub
	var turnNum atomic.Int32
	var mu sync.Mutex
	var prompts []string
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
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
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Opened DSM login page and requested takeover", Tools: []string{"node_exec", "request_takeover"}}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Configured reverse proxy after login", Tools: []string{"node_exec"}}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness, cfg.DesktopModel = "deskasync", "cheap-desktop"
	})
	type deskRes struct {
		res *DesktopTaskResult
		err error
	}
	doneCh := make(chan deskRes, 1)
	go func() {
		r, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Configure DSM reverse proxy", TimeoutSec: 1})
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
	},
		"task parked in waiting_takeover",
	)
	time.Sleep(1250 * time.Millisecond)
	tk, err := h.GetTask(taskID)
	tbFailIf(t, err != nil, "GetTask: %v", err)
	tbFailIf(t, tk.Status != state.TaskStatusWaitingTakeover, "expected task to stay in waiting_takeover past TimeoutSec=1, got status=%s err=%q", tk.Status, tk.Error)
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 1, "expected 1 active takeover, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
	tbFailNowIf(t, !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "Logged in with 2FA"), "ResolveTakeover returned false")
	out := <-doneCh
	tbFailIf(t, out.err != nil, "RunDesktopTaskResult failed: %v", out.err)
	tbFailIf(t, out.res == nil || out.res.Turn == nil || out.res.Turn.Text != "Configured reverse proxy after login", "unexpected desktop task result: %+v", out.res)
	tbLazyF(t, turnNum.Load() != 2, "expected 2 turns, got %d", func() []any { return []any{turnNum.Load()} })
	mu.Lock()
	p2 := prompts[1]
	mu.Unlock()
	for _, want := range []string{"Configure DSM reverse proxy", "Opened DSM login page and requested takeover", "Logged in with 2FA"} {
		tbFailIf(t, !strings.Contains(p2, want), "turn 2 resume prompt missing %q:\n%s", want, p2)
	}
	if st := h.Desktop().ScreenState("local"); st.Owner != desktop.OwnerIdle {
		t.Fatalf("expected screen idle after desktop task completion, got %+v", st)
	}
	tbGotEq(t, h.ActiveDesktopTaskBot("local"), "", "expected desktop task lock released, got %q")
}
func TestAsyncDesktopTaskTakeoverEarlyResolveBeforeTurn1Ends(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum atomic.Int32
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	th := &taskTestHarness{
		kind: "deskearly",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if n := turnNum.Add(1); n == 1 {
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
		cfg.DesktopHarness, cfg.DesktopModel = "deskearly", "cheap-desktop"
	})
	doneCh, errCh := make(chan *DesktopTaskResult, 1), make(chan error, 1)
	go func() {
		r, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Complete QR login"})
		if err != nil {
			errCh <- err
			return
		}
		doneCh <- r
	}()
	<-turn1Entered
	waitForHubCondition(t, 2*time.Second, func() bool { return len(h.Desktop().ListTakeovers()) == 1 }, "takeover registered")
	tbFailNowIf(t, !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "done early"), "early ResolveTakeover failed")
	close(releaseTurn1)
	select {
	case err := <-errCh:
		t.Fatalf("RunDesktopTaskResult failed: %v", err)
	case res := <-doneCh:
		tbFailIf(t, res.Turn == nil || res.Turn.Text != "turn 2 done", "expected turn 2 done after early resolve, got %+v", res)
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
		cfg.DesktopHarness, cfg.DesktopModel = "deskcancel", "cheap-desktop"
	})
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Cancel during takeover", Async: true})
	tbFailIf(t, err != nil, "RunDesktopTaskResult async failed: %v", err)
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
	},
		"task workdir recorded",
	)
	tbMustf(t, tbDrop1(h.CancelTask(res.TaskID)), "CancelTask: %v")
	finished := tbVal(h.WaitTask(context.Background(), res.TaskID))(t, "WaitTask: %v")
	tbFailIf(t, finished.Status != state.TaskStatusCancelled, "expected cancelled status, got %s", finished.Status)
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 0, "expected takeovers cleared on cancel, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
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
		cfg.DesktopHarness, cfg.DesktopModel = "deskerr", "cheap-desktop"
	})
	_, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Crash after takeover"})
	tbFailNowIf(t, err == nil, "expected error from failing turn")
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 0, "expected orphan takeover cleared on turn failure, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
}
func TestSyncDesktopTaskTakeoverPausesParentBotLaneTimeout(t *testing.T) {
	t.Parallel()
	var h *Hub
	var childCalls, parentCalls atomic.Int32
	childTaskIDCh := make(chan string, 1)
	th := &taskTestHarness{
		kind: "desksync",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if tid := opts.ExtraEnv["PEBBLE_TASK_ID"]; tid != "" {
				if n := childCalls.Add(1); n == 1 {
					if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Login needed", "", "local"); !ok {
						return nil, errors.New("BeginTaskTakeover failed")
					}
					childTaskIDCh <- tid
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "paused"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "child resumed"}, nil
			}
			parentCalls.Add(1)
			r, err := h.RunDesktopTaskResult(ctx, DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Sync child takeover", TimeoutSec: 1})
			if err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "parent:" + r.Turn.Text}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness, cfg.DesktopModel, cfg.Bots[0].TimeoutSec, cfg.Bots[0].PermissionMode = "desksync", "cheap-desktop", 1, config.PermissionModeAuto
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
	tbFailNowIf(t, !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "user logged in"), "ResolveTakeover failed")
	out := <-doneCh
	tbFailIf(t, out.err != nil, "parent Send failed: %v", out.err)
	tbFailIf(t, out.res == nil || out.res.Text != "parent:child resumed", "unexpected parent result: %+v", out.res)
	tbLazyF(t, parentCalls.Load() != 1 || childCalls.Load() != 2, "unexpected call counts parent=%d child=%d", func() []any { return []any{parentCalls.Load(), childCalls.Load()} })
}
func TestMainBotAsyncTakeoverWakeupAndReplaceNoDoubleWake(t *testing.T) {
	t.Parallel()
	var h *Hub
	var calls atomic.Int32
	th := &taskTestHarness{
		kind: "botasync",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if n := calls.Add(1); n == 1 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "Please scan QR"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "Resumed after scan: " + opts.Prompt}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "open app", SendOptions{})), "initial Send failed: %v")
	if _, ok := h.BeginBotTakeover("ops", "local", "Ops", "First QR", "App", "local"); !ok {
		t.Fatal("first BeginBotTakeover failed")
	}
	h2, ok := h.BeginBotTakeover("ops", "local", "Ops", "Second QR", "App", "local")
	tbFailNowIf(t, !ok, "second BeginBotTakeover failed")
	time.Sleep(50 * time.Millisecond)
	tbLazyF(t, calls.Load() != 1, "replacing takeover must not trigger a wakeup turn, got calls=%d", func() []any { return []any{calls.Load()} })
	tbFailNowIf(t, !h.Desktop().ResolveTakeover(h2.ID, "QR scanned"), "ResolveTakeover failed")
	var msgs []state.ChatMessage
	var foundVisibleReply bool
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
	},
		"main bot woken and reply persisted after takeover resolved",
	)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "user" && strings.Contains(m.Text, "[Human Takeover Completed]"), "internal takeover wakeup leaked into user chat bubble: %+v", m)
	}
	exported, _ := tbVal2(store.ExportMessagesSince(0, 500))(t, "ExportMessagesSince: %v")
	var foundInternalWake bool
	for _, row := range exported {
		if row.BotID != "ops" {
			continue
		}
		tbIf(row.Role == "internal" && strings.Contains(row.Text, "[Human Takeover Completed]"), func() { foundInternalWake = true })
		tbFailIf(t, row.Role == "user" && strings.Contains(row.Text, "[Human Takeover Completed]"), "internal takeover wakeup persisted as role=user: %+v", row)
	}
	tbFailIf(t, !foundInternalWake || !foundVisibleReply, "expected internal wake=%v and visible reply=%v in msgs=%+v exported=%+v", foundInternalWake, foundVisibleReply, msgs, exported)
}
func TestApprovalAndQuestionWaitPauseTurnTimeout(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "aprqpause", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAsk, config.PermissionModeAuto}, InteractiveApproval: true},
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			turnCtx, cancel := harness.NewPausableTimeout(ctx, 150*time.Millisecond)
			defer cancel()
			pResp, err := opts.OnPermission(turnCtx, harness.PermissionRequest{ToolName: "bash", Summary: "echo hi"})
			if err != nil {
				return nil, err
			}
			qResp, err := opts.OnQuestion(turnCtx, harness.QuestionRequest{Title: "Pick target", Fields: []harness.QuestionField{{Key: "env", Title: "Env", Type: "string"}}})
			if err != nil {
				return nil, err
			}
			ans, _ := qResp.Answers["env"].(string)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: pResp.Decision + ":" + ans}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].PermissionMode, cfg.Bots[0].TimeoutSec = config.PermissionModeAsk, 1
	})
	tk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, PermissionMode: config.PermissionModeAsk, Prompt: "wait approval then question", Delivery: state.TaskDeliverySilent}))(t, "SpawnTask: %v")
	var aprID string
	waitForHubCondition(t, 2*time.Second, func() bool {
		if list := h.ListApprovals("ops"); len(list) == 1 {
			aprID = list[0].ID
			return true
		}
		return false
	},
		"pending approval",
	)
	time.Sleep(300 * time.Millisecond)
	tbMustf(t, tbDrop1(h.ReplyApproval(aprID, "allow_once", "allow_once", "")), "ReplyApproval: %v")
	var qID string
	waitForHubCondition(t, 2*time.Second, func() bool {
		if list := h.ListQuestions("ops"); len(list) == 1 {
			qID = list[0].ID
			return true
		}
		return false
	},
		"pending question",
	)
	time.Sleep(300 * time.Millisecond)
	tbMustf(t, tbDrop1(h.AnswerQuestion(qID, map[string]any{"env": "prod"}, false, "")), "AnswerQuestion: %v")
	finished := tbVal(h.WaitTask(context.Background(), tk.ID))(t, "WaitTask: %v")
	tbFailIf(t, finished.Status != state.TaskStatusCompleted || finished.Output != "allow_once:prod", "expected completed allow_once:prod, got status=%s output=%q err=%q", finished.Status, finished.Output, finished.Error)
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
		cfg.DesktopHarness, cfg.DesktopModel = "deskbusytakeover", "cheap-desktop"
	})
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "First task waiting takeover", Async: true})
	tbFailIf(t, err != nil, "RunDesktopTaskResult async failed: %v", err)
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(res.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task waiting_takeover")
	_, busyErr := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Second colliding task"})
	tbFailIf(t, !errors.Is(busyErr, ErrDesktopTaskBusy), "expected ErrDesktopTaskBusy, got %v", busyErr)
	tbLazyF(t, !strings.Contains(busyErr.Error(), "waiting for human takeover") || !strings.Contains(busyErr.Error(), res.TaskID), "expected busy error to mention waiting for human takeover and taskId %s, got %q", func() []any { return []any{res.TaskID, busyErr.Error()} })
	tbMustf(t, tbDrop1(h.CancelTask(res.TaskID)), "CancelTask: %v")
	tbMustf(t, tbDrop1(h.WaitTask(context.Background(), res.TaskID)), "WaitTask: %v")
	waitForHubCondition(t, 2*time.Second, func() bool { return h.ActiveDesktopTaskBot("local") == "" }, "desktop lock released")
}
func TestRemoteNodeOfflineAndReconnectClearWaitingTakeover(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "remotetakeovercleanup"}
	h, store := newTaskTestHub(t, th, nil)
	offTask := tbVal(store.CreateBotTask(state.BotTask{BotID: "ops", Kind: state.TaskKindWorker, Prompt: "remote offline takeover", Status: state.TaskStatusWaitingTakeover, DeviceID: "mac-remote"}))(t, "CreateBotTask offline: %v")
	h.Desktop().StartTakeover("mac-remote", "ops", "Ops", "Need 2FA", "Chrome", offTask.ID, "mac-remote", h.HostID())
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 1, "expected 1 pending takeover before offline, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
	h.handleRemoteNodeOffline("mac-remote", nil)
	gotOff := tbVal(h.GetTask(offTask.ID))(t, "GetTask offline: %v")
	tbFailIf(t, gotOff.Status != state.TaskStatusPausedOffline || gotOff.RecoveryState != state.TaskRecoveryDeviceOffline || !strings.Contains(gotOff.Error, "remote device offline"), "expected offline task paused_offline with 'remote device offline', got status=%s recovery=%s err=%q", gotOff.Status, gotOff.RecoveryState, gotOff.Error)
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 0, "expected takeovers cleared on offline, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
	reconnTask := tbVal(store.CreateBotTask(state.BotTask{BotID: "ops", Kind: state.TaskKindWorker, Prompt: "remote reconnect orphan takeover", Status: state.TaskStatusWaitingTakeover, DeviceID: "mac-remote"}))(t, "CreateBotTask reconnect: %v")
	h.Desktop().StartTakeover("mac-remote", "ops", "Ops", "Scan QR", "App", reconnTask.ID, "mac-remote", h.HostID())
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 1, "expected 1 pending takeover before reconnect, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
	h.handleRemoteNodeReconnected("mac-remote", node.NodeInfo{ID: "mac-remote", Name: "Mac"}, nil)
	gotReconn := tbVal(h.GetTask(reconnTask.ID))(t, "GetTask reconnect: %v")
	tbFailIf(t, gotReconn.Status != state.TaskStatusFailed || !strings.Contains(gotReconn.Error, "lost after node reconnect"), "expected orphan reconnect task failed, got status=%s err=%q", gotReconn.Status, gotReconn.Error)
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 0, "expected takeovers cleared on reconnect, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
}
func TestAsyncDesktopTaskCancelNotifiesMainSession(t *testing.T) {
	t.Parallel()
	var h *Hub
	var mu sync.Mutex
	var wokeLog []string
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
		cfg.DesktopHarness, cfg.DesktopModel = "deskcancelwake", "cheap-desktop"
	})
	wakeRes, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "OAuth flow wake", Async: true, Delivery: state.TaskDeliveryWake})
	tbFailIf(t, err != nil, "RunDesktopTaskResult wake failed: %v", err)
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(wakeRes.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover
	}, "wake task in waiting_takeover")
	tbMustf(t, tbDrop1(h.CancelTask(wakeRes.TaskID)), "CancelTask wake: %v")
	waitForHubCondition(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range wokeLog {
			if strings.Contains(p, "[Task cancelled:") && strings.Contains(p, wakeRes.TaskID) {
				return true
			}
		}
		return false
	},
		"main session woken with cancelled task notification",
	)
	receiptRes, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "OAuth flow receipt", Async: true, Delivery: state.TaskDeliveryReceipt})
	tbFailIf(t, err != nil, "RunDesktopTaskResult receipt failed: %v", err)
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(receiptRes.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover
	}, "receipt task in waiting_takeover")
	tbMustf(t, tbDrop1(h.CancelTask(receiptRes.TaskID)), "CancelTask receipt: %v")
	waitForHubCondition(t, 2*time.Second, func() bool {
		msgs, _ := h.Messages("ops", 50)
		for _, m := range msgs {
			if m.Role == "stage" && m.Stage != nil && m.Stage.TaskID == receiptRes.TaskID && m.Stage.Subtitle == state.TaskStatusCancelled {
				return true
			}
		}
		return false
	},
		"main session stage card updated to cancelled",
	)
	msgs, _ := h.Messages("ops", 50)
	for _, m := range msgs {
		if m.Role != "stage" && strings.Contains(m.Text, "Task cancelled:") && m.Stage != nil && m.Stage.TaskID == receiptRes.TaskID {
			t.Fatalf("cancelled receipt desktop task with stage card must not emit duplicate Task cancelled bubble: %+v", m)
		}
	}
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
		cfg.DesktopHarness, cfg.DesktopModel = "deskinterruptiso", "cheap-desktop"
	})
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Background desktop login", Async: true})
	tbFailIf(t, err != nil, "RunDesktopTaskResult async failed: %v", err)
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h.GetTask(res.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "async desktop task waiting for takeover")
	interrupted, err := h.Interrupt("ops")
	tbFailIf(t, err != nil || interrupted, "expected Interrupt(ops) with only async desktop task to return (false, nil), got (%v, %v)", interrupted, err)
	tk, err := h.GetTask(res.TaskID)
	tbFailIf(t, err != nil || tk.Status != state.TaskStatusWaitingTakeover, "async desktop task must survive main Interrupt, got task=%+v err=%v", tk, err)
	tbLazyF(t, len(h.Desktop().ListTakeovers()) != 1, "async desktop task takeover must survive main Interrupt, got %+v", func() []any { return []any{h.Desktop().ListTakeovers()} })
	_, _ = h.CancelTask(res.TaskID)
}
func TestHubRestartDuringTakeoverSettlesAsInterruptedAndNotifiesMainSession(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "sessions.json")
	store1, err := state.NewStore(stateFile)
	tbMust(t, err)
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
	cfg1 := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: stateFile, DesktopHarness: "deskrestart", DesktopModel: "cheap-desktop", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "deskrestart"}}}
	h1 = New(cfg1, store1, nil, reg1)
	h1.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	res, err := h1.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Restart during takeover", Async: true, Delivery: state.TaskDeliveryWake})
	tbFailIf(t, err != nil, "RunDesktopTaskResult async failed: %v", err)
	waitForHubCondition(t, 2*time.Second, func() bool {
		tk, err := h1.GetTask(res.TaskID)
		return err == nil && tk.Status == state.TaskStatusWaitingTakeover
	}, "task in waiting_takeover before restart")
	h1.Close()
	store2, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer store2.Close()
	afterClose, ok, err := store2.GetBotTask(res.TaskID)
	tbFailIf(t, err != nil || !ok, "GetBotTask after close: ok=%v err=%v", ok, err)
	tbFailIf(t, afterClose.Status == state.TaskStatusCancelled, "hub shutdown must not stamp waiting_takeover task as cancelled, got %+v", afterClose)
	var mu sync.Mutex
	var wokeText string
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
	h2 := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: stateFile, DesktopHarness: "deskrestart", DesktopModel: "cheap-desktop", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "deskrestart"}}}, store2, nil, reg2)
	defer h2.Close()
	settled := tbVal(h2.GetTask(res.TaskID))(t, "GetTask after restart: %v")
	tbFailIf(t, settled.Status != state.TaskStatusFailed || settled.Error != "interrupted by hub restart", "expected failed/interrupted by hub restart after restart, got status=%s err=%q", settled.Status, settled.Error)
	waitForHubCondition(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(wokeText, res.TaskID) && strings.Contains(wokeText, "interrupted by hub restart")
	}, "main session woken after restart with interrupted task failure")
}

func TestRoutineTaskSupportsTakeoverAndInteractiveCallbacks(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum atomic.Int32
	var sawQuestionCB, sawPermissionCB atomic.Bool
	th := &taskTestHarness{
		kind: "routinetakeover",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnQuestion != nil {
				sawQuestionCB.Store(true)
			}
			if opts.OnPermission != nil {
				sawPermissionCB.Store(true)
			}
			if turnNum.Add(1) == 1 {
				taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Routine 2FA", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover rejected routine task")
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "routine waiting for takeover"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "routine resumed and finished"}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, nil)
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Nightly check", Prompt: "check status", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)

	waitForHubCondition(t, 2*time.Second, func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "routine task parked in waiting_takeover")
	tbFailIf(t, !sawQuestionCB.Load() || !sawPermissionCB.Load(), "expected routine task to wire OnQuestion and OnPermission callbacks")

	tbFailNowIf(t, !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "2FA done"), "ResolveTakeover failed")
	done, wErr := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, wErr != nil || done.Status != state.TaskStatusCompleted || done.Output != "routine resumed and finished", "unexpected routine completion: done=%+v err=%v", done, wErr)
}

func TestSimultaneousPendingTakeoverAndCardAndErrorCleanup(t *testing.T) {
	t.Parallel()
	t.Run("turn error clears pendingCard", func(t *testing.T) {
		var h *Hub
		var runRef *activeTaskRun
		th := &taskTestHarness{
			kind: "carderr",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
				runRef = h.lookupTaskRun(tid)
				runRef.setPendingCard(newTaskCardHandle("card-err-1"))
				return nil, errors.New("boom")
			},
		}
		h, _ = newTaskTestHub(t, th, nil)
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Card err", Prompt: "fail", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		done, wErr := h.WaitTask(context.Background(), tk.ID)
		tbFailIf(t, wErr != nil || done.Status != state.TaskStatusFailed, "expected failed task, got %+v err=%v", done, wErr)
		tbFailIf(t, runRef == nil || runRef.hasPendingCard(), "expected pendingCard cleared on turn error")
	})

	t.Run("simultaneous takeover and card resumes cleanly when card resolved", func(t *testing.T) {
		var h *Hub
		var turnNum atomic.Int32
		var secondPrompt string
		var mu sync.Mutex
		th := &taskTestHarness{
			kind: "bothcard",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if turnNum.Add(1) == 1 {
					tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
					if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Login", "", "local"); !ok {
						return nil, errors.New("BeginTaskTakeover failed")
					}
					h.lookupTaskRun(tid).setPendingCard(newTaskCardHandle("card-sim-1"))
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "paused on both"}, nil
				}
				mu.Lock()
				secondPrompt = opts.Prompt
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "resumed via card"}, nil
			},
		}
		h, _ = newTaskTestHub(t, th, nil)
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Both", Prompt: "work", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		waitForHubCondition(t, 2*time.Second, func() bool {
			cur, gErr := h.GetTask(tk.ID)
			return gErr == nil && cur.Status == state.TaskStatusWaitingTakeover && h.hasPendingCardForTask(tk.ID)
		}, "task waiting on both takeover and card")

		tbFailNowIf(t, !h.resolveTaskCard(tk.ID, "card-sim-1", "User chose option B"), "resolveTaskCard failed")
		done, wErr := h.WaitTask(context.Background(), tk.ID)
		tbFailIf(t, wErr != nil || done.Status != state.TaskStatusCompleted || done.Output != "resumed via card", "unexpected completion: done=%+v err=%v", done, wErr)
		tbFailIf(t, len(h.Desktop().ListTakeovers()) != 0, "expected takeover cancelled when card resumed task, got %+v", h.Desktop().ListTakeovers())
		mu.Lock()
		gotPrompt := secondPrompt
		mu.Unlock()
		tbFailIf(t, !strings.Contains(gotPrompt, "User chose option B"), "expected card prompt in turn 2, got %q", gotPrompt)
	})

	t.Run("simultaneous takeover and card does not stall turn 2 when takeover resolved", func(t *testing.T) {
		var h *Hub
		var turnNum atomic.Int32
		th := &taskTestHarness{
			kind: "bothtakeover",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if turnNum.Add(1) == 1 {
					tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
					if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Login", "", "local"); !ok {
						return nil, errors.New("BeginTaskTakeover failed")
					}
					h.lookupTaskRun(tid).setPendingCard(newTaskCardHandle("card-sim-2"))
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "paused on both"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "resumed via takeover"}, nil
			},
		}
		h, _ = newTaskTestHub(t, th, nil)
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Both2", Prompt: "work", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		waitForHubCondition(t, 2*time.Second, func() bool {
			cur, gErr := h.GetTask(tk.ID)
			return gErr == nil && cur.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
		}, "task waiting on takeover")

		tbFailNowIf(t, !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "logged in"), "ResolveTakeover failed")
		done, wErr := h.WaitTask(context.Background(), tk.ID)
		tbFailIf(t, wErr != nil || done.Status != state.TaskStatusCompleted || done.Output != "resumed via takeover", "unexpected completion: done=%+v err=%v", done, wErr)
	})
}

func TestSubtaskPlatformInstructionsWorkerTakeoverParity(t *testing.T) {
	t.Parallel()
	got := subtaskPlatformInstructions(state.BotTask{Kind: state.TaskKindWorker})
	for _, want := range []string{"list_vault_items", "use_vault_item", "request_secret", "request_takeover", "send_card", "3-tier login ladder"} {
		tbFailIf(t, !strings.Contains(got, want), "worker platform instructions missing %q:\n%s", want, got)
	}
	rippleGot := subtaskPlatformInstructions(state.BotTask{Kind: state.TaskKindWorker, RippleID: "rpl_1"})
	for _, want := range []string{"list_vault_items", "request_secret", "request_takeover", "3-tier login ladder"} {
		tbFailIf(t, !strings.Contains(rippleGot, want), "ripple platform instructions missing %q:\n%s", want, rippleGot)
	}
}

func TestRevokeTakeoverAndRedirectResumesSameTaskAndPreservesSession(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum atomic.Int32
	var mu sync.Mutex
	var prompts []string
	var browserSessions []string
	var taskIDs []string
	var sessionIDs []string
	var ephemerals []bool
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	th := &taskTestHarness{
		kind: "deskrevoke",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnNum.Add(1)
			mu.Lock()
			prompts = append(prompts, opts.Prompt)
			browserSessions = append(browserSessions, opts.ExtraEnv["AGENT_BROWSER_SESSION"])
			taskIDs = append(taskIDs, opts.ExtraEnv["PEBBLE_TASK_ID"])
			sessionIDs = append(sessionIDs, opts.SessionID)
			ephemerals = append(ephemerals, opts.Ephemeral)
			mu.Unlock()
			if n == 1 {
				taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Scan QR code", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				close(turn1Entered)
				select {
				case <-releaseTurn1:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_sess_1", Text: "Opened login page and paused"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_sess_1", Text: "Continued with API login on same page"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness, cfg.DesktopModel = "deskrevoke", "cheap-desktop"
		cfg.Node = &config.NodeConfig{Name: "Studio Mac"}
		cfg.Bots = append(cfg.Bots, config.BotConfig{ID: "other", Name: "Other", Workspace: filepath.Join(cfg.ProjectRoot, "other"), Harness: "deskrevoke"})
	})
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeBrowser, Goal: "Sign in to portal", Async: true, Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "RunDesktopTaskResult async failed: %v", err)
	<-turn1Entered
	close(releaseTurn1)
	waitForHubCondition(t, 3*time.Second, func() bool {
		tk, gErr := h.GetTask(res.TaskID)
		return gErr == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task parked in waiting_takeover")

	// Verify BeginTaskTakeover populated TargetName and DeviceID, and requested event included them.
	activeTK := h.Desktop().ListTakeovers()[0]
	tbFailIf(t, activeTK.TargetName != "Studio Mac", "expected TargetName='Studio Mac', got %q", activeTK.TargetName)
	tbFailIf(t, activeTK.DeviceID == "", "expected non-empty DeviceID on takeover, got %+v", activeTK)
	events, evErr := store.ListBotTaskEvents(res.TaskID, 0, 50)
	tbMust(t, evErr)
	var sawRequestedMeta bool
	for _, ev := range events {
		if ev.EventType == state.TaskEventTakeover {
			if m, ok := ev.Payload.(map[string]any); ok && m["state"] == "requested" && m["targetName"] == "Studio Mac" && m["deviceId"] != "" {
				sawRequestedMeta = true
			}
		}
	}
	tbFailIf(t, !sawRequestedMeta, "expected TaskEventTakeover requested payload to carry deviceId and targetName, events=%+v", events)

	// Guardrail checks: empty instruction -> ErrTakeoverInstructionRequired; wrong bot -> ErrTakeoverForbidden.
	_, emptyErr := h.RevokeTakeoverAndRedirect(context.Background(), "ops", "", res.TaskID, "   ")
	tbFailIf(t, !errors.Is(emptyErr, ErrTakeoverInstructionRequired), "expected ErrTakeoverInstructionRequired, got %v", emptyErr)
	_, forbidErr := h.RevokeTakeoverAndRedirect(context.Background(), "other", "", res.TaskID, "steal task")
	tbFailIf(t, !errors.Is(forbidErr, ErrTakeoverForbidden), "expected ErrTakeoverForbidden for non-owner bot, got %v", forbidErr)

	// Revoke & redirect via owning main bot.
	revRes, revErr := h.RevokeTakeoverAndRedirect(context.Background(), "ops", "", res.TaskID, "Skip QR login and use Vault password instead")
	tbFailIf(t, revErr != nil, "RevokeTakeoverAndRedirect failed: %v", revErr)
	tbFailIf(t, !revRes.OK || !revRes.Revoked || !revRes.Redirected || revRes.TaskID != res.TaskID || revRes.Items == nil || len(revRes.Items) != 0, "unexpected revoke result: %+v", revRes)
	tbFailIf(t, len(h.Desktop().ListTakeovers()) != 0, "expected takeovers cleared after revoke, got %+v", h.Desktop().ListTakeovers())

	finished, wErr := h.WaitTask(context.Background(), res.TaskID)
	tbFailIf(t, wErr != nil || finished.Status != state.TaskStatusCompleted || finished.Output != "Continued with API login on same page", "unexpected completion after revoke: done=%+v err=%v", finished, wErr)

	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(prompts) != 2, "expected 2 turns, got %d", len(prompts))
	tbFailIf(t, browserSessions[0] == "" || browserSessions[0] != browserSessions[1], "expected same browser session across revoke redirect, got %v", browserSessions)
	tbFailIf(t, taskIDs[0] != taskIDs[1], "expected same taskId across revoke redirect, got %v", taskIDs)
	tbFailIf(t, ephemerals[0] || ephemerals[1], "expected Ephemeral=false for desktop task turns, got %v", ephemerals)
	tbFailIf(t, sessionIDs[1] != "rt_sess_1", "expected Turn 2 to preserve RuntimeSessionID='rt_sess_1', got %q", sessionIDs[1])
	// Verify Turn 1 prompt follows 3-tier login ladder and removed "or visible login".
	tbFailIf(t, strings.Contains(prompts[0], "or visible login"), "desktop worker prompt must not list 'or visible login' as takeover trigger:\n%s", prompts[0])
	for _, want := range []string{"list_vault_items", "use_vault_item", "website_login", "authorized delegation"} {
		tbFailIf(t, !strings.Contains(prompts[0], want), "desktop worker prompt missing %q:\n%s", want, prompts[0])
	}
	for _, want := range []string{"[Manual Takeover Revoked", "Skip QR login and use Vault password instead", "previous session context", "close the current browser/app session"} {
		tbFailIf(t, !strings.Contains(prompts[1], want), "turn 2 redirect prompt missing %q:\n%s", want, prompts[1])
	}
	tbFailIf(t, strings.Contains(prompts[1], "Sign in to portal"), "session-preserved Turn 2 redirect prompt must not re-send initial task.Prompt:\n%s", prompts[1])
	eventsAfter, _ := store.ListBotTaskEvents(res.TaskID, 0, 100)
	var sawRevokedEvent bool
	for _, ev := range eventsAfter {
		if ev.EventType == state.TaskEventTakeover {
			if m, ok := ev.Payload.(map[string]any); ok && m["state"] == "revoked" && m["note"] == "Skip QR login and use Vault password instead" {
				sawRevokedEvent = true
			}
		}
	}
	tbFailIf(t, !sawRevokedEvent, "expected TaskEventTakeover state=revoked recorded, events=%+v", eventsAfter)
}

func TestWaitTaskInteractiveResumeHandlesRevokedTakeover(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum atomic.Int32
	var mu sync.Mutex
	var secondPrompt string
	th := &taskTestHarness{
		kind: "interactiverevoke",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if turnNum.Add(1) == 1 {
				tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Scan QR", "", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				h.lookupTaskRun(tid).setPendingCard(newTaskCardHandle("card-revoke-1"))
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "paused on both"}, nil
			}
			mu.Lock()
			secondPrompt = opts.Prompt
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "redirected cleanly"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Interactive revoke", Prompt: "work", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	waitForHubCondition(t, 3*time.Second, func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusWaitingTakeover && h.hasPendingCardForTask(tk.ID)
	}, "task waiting on takeover and card")

	revRes, revErr := h.RevokeTakeoverAndRedirect(context.Background(), "ops", "", tk.ID, "Try fallback endpoint")
	tbFailIf(t, revErr != nil || !revRes.Revoked, "RevokeTakeoverAndRedirect failed: res=%+v err=%v", revRes, revErr)

	done, wErr := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, wErr != nil || done.Status != state.TaskStatusCompleted || done.Output != "redirected cleanly", "unexpected completion: done=%+v err=%v", done, wErr)
	mu.Lock()
	gotPrompt := secondPrompt
	mu.Unlock()
	tbFailIf(t, !strings.Contains(gotPrompt, "[Manual Takeover Revoked") || !strings.Contains(gotPrompt, "Try fallback endpoint"), "expected revoked redirect prompt, got %q", gotPrompt)
	events, _ := store.ListBotTaskEvents(tk.ID, 0, 50)
	var sawRevoked bool
	for _, ev := range events {
		if ev.EventType == state.TaskEventTakeover {
			if m, ok := ev.Payload.(map[string]any); ok && m["state"] == "revoked" {
				sawRevoked = true
			}
		}
	}
	tbFailIf(t, !sawRevoked, "expected state=revoked event in interactive resume")
}

func TestRevokeTakeoverAmbiguousAndMainBotNoFakeCompletedWake(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	wokeCh := make(chan struct{}, 1)
	th := &taskTestHarness{
		kind: "revokeambig",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			calls.Add(1)
			select {
			case wokeCh <- struct{}{}:
			default:
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	h1, ok := h.BeginBotTakeover("ops", "local", "Ops", "Main QR", "App", "local")
	tbFailNowIf(t, !ok, "BeginBotTakeover failed")
	// Add a second takeover for same bot (tagged with a task) to trigger ambiguity when neither taskId nor takeoverId is provided.
	h.Desktop().StartTakeoverWithMeta(desktop.TakeoverRequest{Target: "local", BotID: "ops", BotName: "Ops", TaskID: "tsk_ambig_1", Reason: "Task QR"})
	_, ambErr := h.RevokeTakeoverAndRedirect(context.Background(), "ops", "", "", "do something")
	tbFailIf(t, !errors.Is(ambErr, ErrTakeoverAmbiguous), "expected ErrTakeoverAmbiguous, got %v", ambErr)

	// Revoking main-bot takeover by takeoverID clears it without waking main bot with "[Human Takeover Completed]".
	res, err := h.RevokeTakeoverAndRedirect(context.Background(), "ops", h1.ID, "", "never mind")
	tbFailIf(t, err != nil || !res.Revoked || res.Redirected, "unexpected main takeover revoke: res=%+v err=%v", res, err)
	select {
	case <-wokeCh:
		t.Fatalf("revoking main-bot takeover must not trigger a fake completed wakeup, got calls=%d", calls.Load())
	case <-time.After(80 * time.Millisecond):
	}
	tbFailIf(t, calls.Load() != 0, "revoking main-bot takeover must not trigger a fake completed wakeup, got calls=%d", calls.Load())
	h.Desktop().CancelTakeoversByTask("tsk_ambig_1")
}

func TestTakeoverProgressCardMultiPhaseSupersedeResolveRevokeCancel(t *testing.T) {
	t.Parallel()
	var h *Hub
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	turn2Entered, releaseTurn2 := make(chan struct{}), make(chan struct{})
	var turnNum atomic.Int32
	th := &taskTestHarness{
		kind: "tkocard",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnNum.Add(1)
			tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if n == 1 {
				if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Phase 1: Scan QR code on login screen with full detail", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover 1 failed")
				}
				// Second takeover on the same task must append a fresh bottom card and supersede card 1.
				if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Phase 2: Approve hardware Passkey prompt on device", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover 2 failed")
				}
				close(turn1Entered)
				<-releaseTurn1
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "tko_sess_1", Text: "waiting passkey"}, nil
			}
			if n == 2 {
				if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Phase 3: Confirm final MFA push", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover 3 failed")
				}
				close(turn2Entered)
				<-releaseTurn2
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "tko_sess_1", Text: "waiting mfa"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "tko_sess_1", Text: "all done"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness, cfg.DesktopModel = "tkocard", "cheap-desktop"
		cfg.Node = &config.NodeConfig{Name: "Studio Mac"}
	})
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeBrowser,
		Goal:     "Sign in to bank portal",
		Async:    true,
		Delivery: state.TaskDeliverySilent,
	})
	tbMustf(t, err, "RunDesktopTaskResult: %v")
	<-turn1Entered
	close(releaseTurn1)
	waitForHubCondition(t, 3*time.Second, func() bool {
		tk, gErr := h.GetTask(res.TaskID)
		return gErr == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task waiting on phase 2 takeover")

	// Verify 2 distinct bottom progress cards were appended; card 1 superseded, card 2 pending.
	msgs, _ := h.Messages("ops", 50)
	var tkoCards []state.ChatCard
	for _, m := range msgs {
		if m.Card != nil && m.Card.Code == CardCodeTakeoverProgress {
			tkoCards = append(tkoCards, *m.Card)
		}
	}
	if len(tkoCards) != 2 {
		t.Fatalf("expected 2 takeover_progress cards, got %d: %+v", len(tkoCards), tkoCards)
	}
	c1, c2 := tkoCards[0], tkoCards[1]
	tbFailIf(t, c1.ID == c2.ID || !strings.HasPrefix(c1.ID, "tko_") || !strings.HasPrefix(c2.ID, "tko_"), "expected distinct tko_ card IDs: c1=%q c2=%q", c1.ID, c2.ID)
	tbFailIf(t, c1.Status != state.ChatCardStatusDismissed || c1.ResolvedActionID != "superseded" || c1.ResolvedLabel != "Replaced by newer takeover", "expected card 1 superseded, got %+v", c1)
	tbFailIf(t, c2.Status != state.ChatCardStatusPending || c2.Kind != "confirm" || c2.Title != "Human takeover required", "expected card 2 pending confirm card, got %+v", c2)
	tbFailIf(t, c2.Badge != "Studio Mac" || c2.Description != "Phase 2: Approve hardware Passkey prompt on device", "unexpected card 2 badge/description: %+v", c2)
	tbFailIf(t, c2.TaskID != res.TaskID, "expected card 2 TaskID=%q, got %q", res.TaskID, c2.TaskID)
	tbFailIf(t, len(c2.Actions) != 3 || c2.Actions[0].Kind != "takeover_open_desktop" || c2.Actions[1].Kind != "takeover_resolve" || c2.Actions[2].Kind != "takeover_cancel", "unexpected card 2 actions: %+v", c2.Actions)
	var sawDeviceField, sawTaskField, sawAppField bool
	for _, f := range c2.Fields {
		switch f.Label {
		case "Device":
			sawDeviceField = f.Value == "Studio Mac"
		case "Task":
			sawTaskField = f.Value != ""
		case "App":
			sawAppField = f.Value == "Chrome"
		}
	}
	tbFailIf(t, !sawDeviceField || !sawTaskField || !sawAppField, "expected Device/Task/App fields on card 2, got %+v", c2.Fields)

	// Resolve card 2 directly via RespondChatCard ("takeover_resolve" action).
	resp2, rErr := h.RespondChatCard(context.Background(), c2.ID, ChatCardRespondRequest{ActionID: "resolve"})
	tbMustf(t, rErr, "RespondChatCard(resolve): %v")
	tbFailIf(t, resp2.Message.Card.Status != state.ChatCardStatusConfirmed || resp2.Message.Card.ResolvedActionID != "resolved" || resp2.Message.Card.ResolvedLabel != "Continued", "unexpected resolved card 2 state: %+v", resp2.Message.Card)

	<-turn2Entered
	close(releaseTurn2)
	waitForHubCondition(t, 3*time.Second, func() bool {
		tk, gErr := h.GetTask(res.TaskID)
		return gErr == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task waiting on phase 3 takeover")

	// Revoke phase 3 takeover -> card 3 marked dismissed/revoked.
	active3 := h.Desktop().ListTakeovers()[0]
	_, revErr := h.RevokeTakeoverAndRedirect(context.Background(), "ops", active3.ID, res.TaskID, "Skip MFA push and use backup code")
	tbMustf(t, revErr, "RevokeTakeoverAndRedirect: %v")
	waitForHubCondition(t, 3*time.Second, func() bool {
		m, ok, _ := store.GetMessageByUID("tko_" + active3.ID)
		return ok && m.Card != nil && m.Card.Status == state.ChatCardStatusDismissed && m.Card.ResolvedActionID == "revoked" && m.Card.ResolvedLabel == "Revoked"
	}, "card 3 marked dismissed/revoked")

	doneTk, wErr := h.WaitTask(context.Background(), res.TaskID)
	tbFailIf(t, wErr != nil || doneTk.Status != state.TaskStatusCompleted, "expected task completion, got %+v err=%v", doneTk, wErr)

	// Test catch-all cancel reconciliation when a main-bot takeover vanishes directly on desktop coordinator.
	hCancel, ok := h.BeginBotTakeover("ops", "local", "Ops", "Confirm dialog", "Finder", "local")
	tbFailNowIf(t, !ok, "BeginBotTakeover failed")
	h.Desktop().CancelMainSessionTakeoversByBot("ops")
	waitForHubCondition(t, 3*time.Second, func() bool {
		m, found, _ := store.GetMessageByUID("tko_" + hCancel.ID)
		return found && m.Card != nil && m.Card.Status == state.ChatCardStatusDismissed && m.Card.ResolvedActionID == "cancelled" && m.Card.ResolvedLabel == "Cancelled"
	}, "cancelled takeover card reconciled to dismissed/cancelled")

	// Test cancel via RespondChatCard ("takeover_cancel" action) on a new main-bot takeover.
	hCardCancel, ok := h.BeginBotTakeover("ops", "local", "Ops", "Approve system prompt", "Settings", "local")
	tbFailNowIf(t, !ok, "BeginBotTakeover card cancel failed")
	cancelResp, cErr := h.RespondChatCard(context.Background(), "tko_"+hCardCancel.ID, ChatCardRespondRequest{ActionID: "cancel"})
	tbMustf(t, cErr, "RespondChatCard(cancel): %v")
	tbFailIf(t, cancelResp.Message.Card.Status != state.ChatCardStatusDismissed || cancelResp.Message.Card.ResolvedActionID != "cancelled" || cancelResp.Message.Card.ResolvedLabel != "Cancelled", "unexpected cancelled card state: %+v", cancelResp.Message.Card)
	tbFailIf(t, len(h.Desktop().ListTakeovers()) != 0, "expected 0 active takeovers after card cancel, got %+v", h.Desktop().ListTakeovers())

	// Test remote forwarding hook when clicking resolve on a card whose takeover lives on a remote host.
	var fwdMu sync.Mutex
	var fwdOrigin, fwdID string
	var fwdCancelled bool
	h.SetRemoteTakeoverResolveHook(func(_ context.Context, originHost, takeoverID string, cancelled bool, _ string) error {
		fwdMu.Lock()
		fwdOrigin, fwdID, fwdCancelled = originHost, takeoverID, cancelled
		fwdMu.Unlock()
		return nil
	})
	remoteReq := desktop.TakeoverRequest{
		ID:           "to_remote_card_1",
		Target:       "host:mac-mini",
		TargetName:   "Mac mini",
		BotID:        "ops",
		BotName:      "Ops",
		OriginHostID: "mac-mini",
		Reason:       "Remote QR scan",
		CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
	}
	h.ApplyRemoteTakeovers("mac-mini", []desktop.TakeoverRequest{remoteReq})
	h.appendTakeoverProgressCard(remoteReq)
	_, remoteRespErr := h.RespondChatCard(context.Background(), "tko_"+remoteReq.ID, ChatCardRespondRequest{ActionID: "resolve"})
	tbMustf(t, remoteRespErr, "RespondChatCard(remote resolve): %v")
	fwdMu.Lock()
	gotOrigin, gotID, gotCancelled := fwdOrigin, fwdID, fwdCancelled
	fwdMu.Unlock()
	tbFailIf(t, gotOrigin != "mac-mini" || gotID != remoteReq.ID || gotCancelled, "expected remote hook forwarded (mac-mini, %s, false), got (%q, %q, %v)", remoteReq.ID, gotOrigin, gotID, gotCancelled)
}

func TestTakeoverMainBotContextInjectedInVolatileParts(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var capturedPrompts []string
	th := &taskTestHarness{
		kind: "mainctx",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			capturedPrompts = append(capturedPrompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_s1", Text: "acknowledged"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{Name: "Main Mac"}
		cfg.Bots = append(cfg.Bots, config.BotConfig{ID: "other", Name: "Other", Workspace: filepath.Join(cfg.ProjectRoot, "other"), Harness: "mainctx"})
	})
	hLocal, ok := h.BeginBotTakeover("ops", "local", "Ops", "Scan WeChat QR code on screen", "WeChat", "local")
	tbFailNowIf(t, !ok, "BeginBotTakeover ops failed")
	hOther, ok := h.BeginBotTakeover("other", "local", "Other", "Other bot secret reason", "Safari", "local")
	tbFailNowIf(t, !ok, "BeginBotTakeover other failed")
	h.ApplyRemoteTakeovers("peer-mini", []desktop.TakeoverRequest{{
		ID:           "to_remote_99",
		Target:       "host:peer-mini",
		TargetName:   "Peer Mini",
		BotID:        "ops",
		BotName:      "Ops",
		TaskID:       "tsk_remote_99",
		OriginHostID: "peer-mini",
		Reason:       "Complete SSO approval on Peer Mini",
		App:          "Chrome",
		CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
	}})

	_, err := h.Send(context.Background(), "ops", "Skip the QR and use password", SendOptions{Source: "web"})
	tbMustf(t, err, "Send 1: %v")

	h.CancelLocalTakeover(hLocal.ID)
	h.CancelLocalTakeover(hOther.ID)
	h.RemoveRemoteTakeover("to_remote_99")

	_, err = h.Send(context.Background(), "ops", "All clear now", SendOptions{Source: "web"})
	tbMustf(t, err, "Send 2: %v")

	mu.Lock()
	defer mu.Unlock()
	if len(capturedPrompts) != 2 {
		t.Fatalf("expected 2 main-bot prompts, got %d", len(capturedPrompts))
	}
	p1, p2 := capturedPrompts[0], capturedPrompts[1]
	for _, want := range []string{
		"[Active Human Takeover(s) — Live State]",
		hLocal.ID,
		"Scan WeChat QR code on screen",
		"to_remote_99",
		"tsk_remote_99",
		"Complete SSO approval on Peer Mini",
	} {
		tbFailIf(t, !strings.Contains(p1, want), "turn 1 main bot prompt missing %q:\n%s", want, p1)
	}
	tbFailIf(t, strings.Contains(p1, "Other bot secret reason"), "turn 1 prompt leaked other bot's takeover:\n%s", p1)
	tbFailIf(t, strings.Contains(p2, "[Active Human Takeover(s) — Live State]"), "turn 2 prompt should not include cleared takeovers:\n%s", p2)
}

func TestDesktopTaskTakeoverPreservesRuntimeSessionLocalAndRemote(t *testing.T) {
	t.Parallel()
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		var h *Hub
		var turnNum atomic.Int32
		var mu sync.Mutex
		var seenOpts []harness.RunOptions
		turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
		th := &taskTestHarness{
			kind: "desksesslocal",
			fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				n := turnNum.Add(1)
				mu.Lock()
				seenOpts = append(seenOpts, opts)
				mu.Unlock()
				if n == 1 {
					tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
					if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Solve CAPTCHA", "Chrome", "local"); !ok {
						return nil, errors.New("BeginTaskTakeover failed")
					}
					close(turn1Entered)
					<-releaseTurn1
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "desk_rt_local_1", Text: "Hit CAPTCHA on portal"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "desk_rt_local_1", Text: "Downloaded invoice"}, nil
			},
		}
		h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
			cfg.DesktopHarness, cfg.DesktopModel = "desksesslocal", "cheap-desktop"
		})
		res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
			BotID:    "ops",
			Target:   "local",
			Mode:     DesktopTaskModeBrowser,
			Goal:     "Open portal and download invoice #42",
			Async:    true,
			Delivery: state.TaskDeliverySilent,
		})
		tbMustf(t, err, "RunDesktopTaskResult: %v")
		<-turn1Entered
		close(releaseTurn1)
		waitForHubCondition(t, 3*time.Second, func() bool {
			tk, gErr := h.GetTask(res.TaskID)
			return gErr == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
		}, "local desktop task waiting_takeover")

		tbFailNowIf(t, !h.ResolveLocalTakeover(h.Desktop().ListTakeovers()[0].ID, "CAPTCHA solved"), "ResolveLocalTakeover failed")
		doneTk, wErr := h.WaitTask(context.Background(), res.TaskID)
		tbFailIf(t, wErr != nil || doneTk.Status != state.TaskStatusCompleted || doneTk.RuntimeSessionID != "desk_rt_local_1", "unexpected completion: %+v err=%v", doneTk, wErr)

		b, hasB, _ := store.GetHarnessBinding(state.HarnessBindingOwnerTask, res.TaskID, "desksesslocal")
		tbFailIf(t, !hasB || b.RuntimeSessionID != "desk_rt_local_1", "expected persisted desktop task harness binding, got has=%v binding=%+v", hasB, b)

		mu.Lock()
		defer mu.Unlock()
		if len(seenOpts) != 2 {
			t.Fatalf("expected 2 turns, got %d", len(seenOpts))
		}
		tbFailIf(t, seenOpts[0].Ephemeral || seenOpts[1].Ephemeral, "expected Ephemeral=false on both turns, got %v / %v", seenOpts[0].Ephemeral, seenOpts[1].Ephemeral)
		tbFailIf(t, seenOpts[1].SessionID != "desk_rt_local_1", "expected Turn 2 SessionID='desk_rt_local_1', got %q", seenOpts[1].SessionID)
		tbFailIf(t, strings.Contains(seenOpts[1].Prompt, "Open portal and download invoice #42"), "Turn 2 prompt must NOT re-send initial task.Prompt when RuntimeSessionID is preserved:\n%s", seenOpts[1].Prompt)
		for _, want := range []string{"[Human Takeover Completed]", "CAPTCHA solved", "previous session context", "do NOT re-fetch credentials"} {
			tbFailIf(t, !strings.Contains(seenOpts[1].Prompt, want), "Turn 2 resume prompt missing %q:\n%s", want, seenOpts[1].Prompt)
		}
	})

	t.Run("remote_brain", func(t *testing.T) {
		t.Parallel()
		var h *Hub
		var turnNum atomic.Int32
		var mu sync.Mutex
		var remoteSeen []harness.RunOptions
		turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})

		localH := &taskTestHarness{
			kind: "deskrembrain",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "unexpected local"}, nil
			},
		}
		h, _ = newTaskTestHub(t, localH, func(cfg *config.HubConfig) {
			cfg.Node = &config.NodeConfig{ID: "local-hub", Name: "Local Hub", PriorityTier: config.PeerPriorityStandard}
			cfg.DesktopHarness, cfg.DesktopModel = "deskrembrain", "cheap-desktop"
			cfg.Bots[0].PermissionMode = config.PermissionModeAuto
		})
		h.SetLocalBatteryHook(func() bool { return false })

		srv := startTestNodeWSServer(t, h, nil)
		remoteReg := harness.NewRegistry()
		remoteReg.Register(&taskTestHarness{
			kind: "deskrembrain",
			fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				n := turnNum.Add(1)
				mu.Lock()
				remoteSeen = append(remoteSeen, opts)
				mu.Unlock()
				if n == 1 {
					tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
					if _, ok := h.BeginTaskTakeover(tid, "remote-desk-node", opts.Bot.ID, opts.Bot.Name, "Scan remote QR", "Chrome", "remote-desk-node"); !ok {
						return nil, errors.New("BeginTaskTakeover remote failed")
					}
					close(turn1Entered)
					<-releaseTurn1
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "remote_desk_rt_1", Text: "Waiting on remote QR"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "remote_desk_rt_1", Text: "Remote desktop goal done"}, nil
			},
		})
		remoteAgent := node.NewAgent(node.AgentOptions{
			NodeID:          "remote-desk-node",
			Name:            "Remote Desk Node",
			PriorityTier:    protocol.PeerPriorityPrimary,
			OnBatteryFunc:   func() bool { return false },
			BaseURL:         srv.URL,
			Permissions:     []string{node.PermAgent, node.PermExec, node.PermFiles, node.PermDesktop},
			HarnessRegistry: remoteReg,
			Enabled:         true,
		})
		defer remoteAgent.Close()

		waitForHubCondition(t, 5*time.Second, func() bool {
			p, ok := h.Nodes().Get("remote-desk-node")
			return ok && p.Connected
		}, "remote-desk-node connected")

		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:          "ops",
			Kind:           state.TaskKindDesktop,
			Title:          "Remote Portal Login",
			Prompt:         "Open remote admin portal and export CSV #99",
			DeviceID:       "remote-desk-node",
			Harness:        "deskrembrain",
			PermissionMode: config.PermissionModeAuto,
			MCPRole:        "computer_use",
			Delivery:       state.TaskDeliverySilent,
		})
		tbMustf(t, err, "SpawnTask remote desktop: %v")

		dec, hasDec := h.GetTaskPlacement(tk.ID)
		if !hasDec || dec.BrainIsLocal || dec.BrainPeerID != "remote-desk-node" || dec.Mode != execplane.ModeRemoteSamePeer {
			t.Fatalf("expected remote_same_peer placement on remote-desk-node, got has=%v dec=%+v", hasDec, dec)
		}

		<-turn1Entered
		close(releaseTurn1)
		waitForHubCondition(t, 4*time.Second, func() bool {
			cur, gErr := h.GetTask(tk.ID)
			return gErr == nil && cur.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
		}, "remote desktop task waiting_takeover")

		tbFailNowIf(t, !h.ResolveLocalTakeover(h.Desktop().ListTakeovers()[0].ID, "Remote QR scanned"), "ResolveLocalTakeover remote failed")
		doneTk, wErr := h.WaitTask(context.Background(), tk.ID)
		tbFailIf(t, wErr != nil || doneTk.Status != state.TaskStatusCompleted || doneTk.Output != "Remote desktop goal done", "unexpected remote completion: %+v err=%v", doneTk, wErr)

		mu.Lock()
		defer mu.Unlock()
		if len(remoteSeen) != 2 {
			t.Fatalf("expected 2 remote turns, got %d", len(remoteSeen))
		}
		tbFailIf(t, remoteSeen[0].Ephemeral || remoteSeen[1].Ephemeral, "expected Ephemeral=false on remote desktop turns, got %v / %v", remoteSeen[0].Ephemeral, remoteSeen[1].Ephemeral)
		tbFailIf(t, remoteSeen[1].SessionID != "remote_desk_rt_1", "expected remote Turn 2 SessionID='remote_desk_rt_1', got %q", remoteSeen[1].SessionID)
		tbFailIf(t, strings.Contains(remoteSeen[1].Prompt, "Open remote admin portal and export CSV #99"), "remote Turn 2 must NOT re-send initial task.Prompt:\n%s", remoteSeen[1].Prompt)
		tbFailIf(t, !strings.Contains(remoteSeen[1].Prompt, "Remote QR scanned") || !strings.Contains(remoteSeen[1].Prompt, "previous session context"), "remote Turn 2 missing resume/session reminder:\n%s", remoteSeen[1].Prompt)
	})
}

func TestDesktopTaskRevokePreservesRuntimeSession(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum atomic.Int32
	var mu sync.Mutex
	var seenOpts []harness.RunOptions
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	th := &taskTestHarness{
		kind: "deskrevpres",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnNum.Add(1)
			mu.Lock()
			seenOpts = append(seenOpts, opts)
			mu.Unlock()
			if n == 1 {
				tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "Scan QR", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				close(turn1Entered)
				<-releaseTurn1
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "desk_rev_rt_1", Text: "Paused at QR screen"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "desk_rev_rt_1", Text: "Logged in with email password"}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness, cfg.DesktopModel = "deskrevpres", "cheap-desktop"
	})
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeBrowser,
		Goal:     "Sign in to vendor portal #77",
		Async:    true,
		Delivery: state.TaskDeliverySilent,
	})
	tbMustf(t, err, "RunDesktopTaskResult: %v")
	<-turn1Entered
	close(releaseTurn1)
	waitForHubCondition(t, 3*time.Second, func() bool {
		tk, gErr := h.GetTask(res.TaskID)
		return gErr == nil && tk.Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task waiting_takeover")

	_, revErr := h.RevokeTakeoverAndRedirect(context.Background(), "ops", "", res.TaskID, "Switch to email password login using already-fetched Vault credentials")
	tbMustf(t, revErr, "RevokeTakeoverAndRedirect: %v")
	doneTk, wErr := h.WaitTask(context.Background(), res.TaskID)
	tbFailIf(t, wErr != nil || doneTk.Status != state.TaskStatusCompleted, "unexpected completion: %+v err=%v", doneTk, wErr)

	mu.Lock()
	defer mu.Unlock()
	if len(seenOpts) != 2 {
		t.Fatalf("expected 2 turns, got %d", len(seenOpts))
	}
	tbFailIf(t, seenOpts[0].Ephemeral || seenOpts[1].Ephemeral, "expected Ephemeral=false on both turns, got %v / %v", seenOpts[0].Ephemeral, seenOpts[1].Ephemeral)
	tbFailIf(t, seenOpts[1].SessionID != "desk_rev_rt_1", "expected Turn 2 SessionID='desk_rev_rt_1', got %q", seenOpts[1].SessionID)
	tbFailIf(t, strings.Contains(seenOpts[1].Prompt, "Sign in to vendor portal #77"), "Turn 2 redirect prompt must NOT re-send initial task.Prompt:\n%s", seenOpts[1].Prompt)
	for _, want := range []string{"[Manual Takeover Revoked", "Switch to email password login", "previous session context", "do NOT re-fetch credentials"} {
		tbFailIf(t, !strings.Contains(seenOpts[1].Prompt, want), "Turn 2 redirect prompt missing %q:\n%s", want, seenOpts[1].Prompt)
	}
}

type takeoverPushCaptureSender struct {
	mu   sync.Mutex
	reqs []push.SendRequest
}

func (s *takeoverPushCaptureSender) Mode() string { return "direct" }
func (s *takeoverPushCaptureSender) Send(_ context.Context, req push.SendRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	return nil
}
func (s *takeoverPushCaptureSender) snapshot() []push.SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]push.SendRequest, len(s.reqs))
	copy(out, s.reqs)
	return out
}

func TestHubTakeoverRevokeAndCancelDispatchPushLiveActivityImmediateEnd(t *testing.T) {
	t.Parallel()
	var h *Hub
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	var turnCount atomic.Int32
	th := &taskTestHarness{
		kind: "deskpushrev",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnCount.Add(1)
			if n == 1 {
				tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(tid, "local", opts.Bot.ID, opts.Bot.Name, "PostHog CAPTCHA required", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				close(turn1Entered)
				<-releaseTurn1
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "waiting takeover"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "resumed after revoke"}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness, cfg.DesktopModel = "deskpushrev", "cheap-desktop"
		if len(cfg.Bots) > 0 {
			cfg.Bots[0].Name = "Beacon"
			cfg.Bots[0].Avatar = "pebble-2"
			cfg.Bots[0].Color = "#c4605e"
		}
	})
	sender := &takeoverPushCaptureSender{}
	mgr := push.NewManagerWithSender(h.Store(), sender)
	t.Cleanup(mgr.Close)
	mgr.SetBotLookup(func(botID string) (push.BotProfile, bool) {
		if botID == "ops" {
			return push.BotProfile{ID: "ops", Name: "Beacon", Avatar: "pebble-2", Color: "#c4605e", Index: 0}, true
		}
		return push.BotProfile{}, false
	})
	mgr.SetTaskLookup(func(taskID string) (push.TaskProfile, bool) {
		alias, title, _ := h.lookupTaskAttribution(taskID)
		if alias == "" && title == "" {
			return push.TaskProfile{}, false
		}
		return push.TaskProfile{ID: taskID, Alias: alias, Title: title}, true
	})
	mgr.SetSelfHostID(h.HostID())
	h.push = mgr

	tbMustf(t, h.Store().UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok-hub",
		LiveActivityStartToken: "start-tok-hub",
		Enabled:                true,
	}), "UpsertPushDevice: %v")

	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeBrowser,
		Goal:     "Open PostHog dashboard",
		Async:    true,
		Delivery: state.TaskDeliverySilent,
	})
	tbMustf(t, err, "RunDesktopTaskResult: %v")
	<-turn1Entered
	close(releaseTurn1)

	// Wait for broadcastTakeovers -> push.Manager to emit both alert + Live Activity start
	waitForHubCondition(t, 3*time.Second, func() bool {
		var sawAlert, sawStart bool
		for _, r := range sender.snapshot() {
			pl, ok := r.Payload.(push.APNSPayload)
			if !ok {
				continue
			}
			if r.PushType == push.PushTypeAlert && pl.Kind == "takeover" {
				sawAlert = true
			}
			if r.PushType == push.PushTypeLiveActivity && pl.APS.Event == "start" && pl.APS.Attributes != nil && pl.APS.Attributes.Kind == "bot" && pl.APS.ContentState != nil && pl.APS.ContentState.Phase == "takeover" {
				sawStart = true
			}
		}
		return sawAlert && sawStart
	}, "takeover push alert and unified live activity start")

	var startPl push.APNSPayload
	for _, r := range sender.snapshot() {
		if pl, ok := r.Payload.(push.APNSPayload); ok && r.PushType == push.PushTypeLiveActivity && pl.APS.Event == "start" && pl.APS.Attributes != nil && pl.APS.Attributes.Kind == "bot" && pl.APS.ContentState != nil && pl.APS.ContentState.Phase == "takeover" {
			startPl = pl
		}
	}
	tbFailNowIf(t, startPl.APS.Attributes == nil || startPl.APS.ContentState == nil, "missing start LA payload")
	tbFailIf(t, startPl.APS.Attributes.BotName != "Beacon" || startPl.APS.Attributes.BotAvatar != "pebble-2" || startPl.APS.Attributes.BotColor != "#c4605e",
		"expected Beacon avatar/color in LA attributes, got %+v", startPl.APS.Attributes)
	tbFailIf(t, len(startPl.APS.ContentState.SubBots) != 1 || startPl.APS.ContentState.SubBots[0].TaskID != res.TaskID,
		"expected sub-bot entry for task %s in LA content-state, got %+v", res.TaskID, startPl.APS.ContentState.SubBots)

	// Register unified "bots" activity token AND legacy host alias token (matching cross-node mesh scenario)
	aliasKey := "desktop:host:" + h.HostID()
	tbMustf(t, h.SetPushActivityToken("iphone-1", "bots", "act-tok-unified-revoke"), "SetPushActivityToken bots: %v")
	tbMustf(t, h.SetPushActivityToken("iphone-1", aliasKey, "act-tok-revoke"), "SetPushActivityToken: %v")
	beforeRevoke := len(sender.snapshot())

	// Revoke takeover -> must immediately dispatch APNs LA end on legacy alias token and downgrade/end unified token
	revBeforeUnix := time.Now().Unix()
	_, revErr := h.RevokeTakeoverAndRedirect(context.Background(), "ops", "", res.TaskID, "Skip CAPTCHA and use API key")
	tbMustf(t, revErr, "RevokeTakeoverAndRedirect: %v")

	waitForHubCondition(t, 3*time.Second, func() bool {
		for _, r := range sender.snapshot()[beforeRevoke:] {
			if pl, ok := r.Payload.(push.APNSPayload); ok && r.PushType == push.PushTypeLiveActivity && pl.APS.Event == "end" && r.Token == "act-tok-revoke" {
				return true
			}
		}
		return false
	}, "immediate legacy LA end push after revoke_takeover")

	var endPl push.APNSPayload
	for _, r := range sender.snapshot()[beforeRevoke:] {
		if pl, ok := r.Payload.(push.APNSPayload); ok && r.PushType == push.PushTypeLiveActivity && pl.APS.Event == "end" && r.Token == "act-tok-revoke" {
			endPl = pl
		}
	}
	tbFailIf(t, endPl.APS.DismissalDate < revBeforeUnix || endPl.APS.DismissalDate > time.Now().Unix()+5,
		"expected immediate dismissal-date near %d, got %d", revBeforeUnix, endPl.APS.DismissalDate)

	// Also verify CancelTakeoversByTask dispatches immediate unified LA end
	tbMustf(t, h.SetPushActivityToken("iphone-1", "bots", "act-tok-cancel-unified"), "SetPushActivityToken cancel unified: %v")
	h.Desktop().StartTakeoverWithMeta(desktop.TakeoverRequest{
		Target:       "local",
		BotID:        "ops",
		BotName:      "Beacon",
		TaskID:       "tsk_cancel_la",
		OriginHostID: h.HostID(),
		Reason:       "Verify 2FA",
	})
	waitForHubCondition(t, 3*time.Second, func() bool {
		for _, r := range sender.snapshot()[beforeRevoke:] {
			if pl, ok := r.Payload.(push.APNSPayload); ok && r.PushType == push.PushTypeLiveActivity && r.Token == "act-tok-cancel-unified" && pl.APS.Event == "update" && pl.APS.ContentState != nil && pl.APS.ContentState.Phase == "takeover" && pl.APS.ContentState.TakeoverReason == "Verify 2FA" {
				return true
			}
		}
		return false
	}, "takeover #2 unified LA update")
	tbMustf(t, h.SetPushActivityToken("iphone-1", "desktop:local", "act-tok-cancel"), "SetPushActivityToken cancel: %v")
	beforeCancel := len(sender.snapshot())
	cancelUnix := time.Now().Unix()
	h.Desktop().CancelTakeoversByTask("tsk_cancel_la")
	waitForHubCondition(t, 3*time.Second, func() bool {
		var sawLegacy, sawUnified bool
		for _, r := range sender.snapshot()[beforeCancel:] {
			pl, ok := r.Payload.(push.APNSPayload)
			if !ok || r.PushType != push.PushTypeLiveActivity {
				continue
			}
			if r.Token == "act-tok-cancel" && pl.APS.Event == "end" && pl.APS.DismissalDate >= cancelUnix && pl.APS.DismissalDate <= time.Now().Unix()+5 {
				sawLegacy = true
			}
			if r.Token == "act-tok-cancel-unified" && (pl.APS.Event == "end" || (pl.APS.Event == "update" && pl.APS.ContentState != nil && pl.APS.ContentState.Phase != "takeover")) {
				sawUnified = true
			}
		}
		return sawLegacy && sawUnified
	}, "immediate LA end/downgrade push after CancelTakeoversByTask")
}

func TestTakeoverCardCanonicalizesLocalVirtualTargetWithOriginHost(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "deskcardvirt",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	selfHost := h.HostID()
	tbFailNowIf(t, selfHost == "", "expected non-empty h.HostID()")
	handle, ok := h.BeginBotTakeover("ops", "virtual:beacon", "Beacon", "Solve CAPTCHA", "Chrome", selfHost)
	tbFailNowIf(t, !ok || handle == nil, "BeginBotTakeover failed")
	t.Cleanup(func() { h.Desktop().CancelTakeoversByBot("ops") })

	msgs, err := h.Store().ListMessages("ops", 20)
	tbMustf(t, err, "ListMessages: %v")
	var gotTarget string
	for _, m := range msgs {
		if m.Card == nil || m.Card.Code != CardCodeTakeoverProgress {
			continue
		}
		for _, act := range m.Card.Actions {
			if act.Kind == "takeover_open_desktop" {
				if v, ok := act.Payload["target"].(string); ok {
					gotTarget = v
				}
			}
		}
	}
	wantTarget := "host:" + selfHost + ":virtual:beacon"
	if gotTarget != wantTarget {
		t.Fatalf("takeover card open_desktop target = %q, want %q", gotTarget, wantTarget)
	}
}
