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
	tbFailIf(t, gotOff.Status != state.TaskStatusFailed || gotOff.Error != "remote device offline", "expected offline task failed with 'remote device offline', got status=%s err=%q", gotOff.Status, gotOff.Error)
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
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	th := &taskTestHarness{
		kind: "deskrevoke",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnNum.Add(1)
			mu.Lock()
			prompts = append(prompts, opts.Prompt)
			browserSessions = append(browserSessions, opts.ExtraEnv["AGENT_BROWSER_SESSION"])
			taskIDs = append(taskIDs, opts.ExtraEnv["PEBBLE_TASK_ID"])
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
	// Verify Turn 1 prompt follows 3-tier login ladder and removed "or visible login".
	tbFailIf(t, strings.Contains(prompts[0], "or visible login"), "desktop worker prompt must not list 'or visible login' as takeover trigger:\n%s", prompts[0])
	for _, want := range []string{"list_vault_items", "use_vault_item", "website_login", "authorized delegation"} {
		tbFailIf(t, !strings.Contains(prompts[0], want), "desktop worker prompt missing %q:\n%s", want, prompts[0])
	}
	for _, want := range []string{"[Manual Takeover Revoked", "Skip QR login and use Vault password instead", "Do NOT restart or close the current browser/app session", "Opened login page and paused"} {
		tbFailIf(t, !strings.Contains(prompts[1], want), "turn 2 redirect prompt missing %q:\n%s", want, prompts[1])
	}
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
