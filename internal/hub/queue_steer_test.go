package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type steerTestHarness struct {
	kind             string
	supportsSteer    bool
	mu               sync.Mutex
	prompts, steered []string
	startedCh        chan string
	releaseCh        chan struct{}
	customRun        func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *steerTestHarness) Kind() string                             { return h.kind }
func (h *steerTestHarness) Label() string                            { return h.kind }
func (h *steerTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *steerTestHarness) Close()                                   {}
func (h *steerTestHarness) SupportsSteer() bool                      { return h.supportsSteer }
func (h *steerTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if h.customRun != nil {
		return h.customRun(ctx, opts)
	}
	h.mu.Lock()
	h.prompts = append(h.prompts, opts.Prompt)
	h.mu.Unlock()
	if h.startedCh != nil {
		select {
		case h.startedCh <- opts.Prompt:
		default:
		}
	}
	if h.releaseCh != nil {
	waitLoop:
		for {
			select {
			case req, ok := <-opts.SteerCh:
				if !ok {
					opts.SteerCh = nil
					continue
				}
				h.mu.Lock()
				h.steered = append(h.steered, req.Prompt)
				h.mu.Unlock()
				tbIf(req.ResultCh != nil, func() { req.ResultCh <- nil })
			case <-h.releaseCh:
				break waitLoop
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_" + h.kind, Text: "ok:" + opts.Prompt}, nil
}
func newQueueSteerTestHub(t *testing.T, runner harness.Harness, defaultRunningMode string) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	st, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(runner)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DefaultHarness: runner.Kind(), DefaultRunningSendMode: defaultRunningMode, Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: runner.Kind()}}}
	h := New(cfg, st, nil, reg)
	t.Cleanup(h.Close)
	return h, st
}
func TestBotMidTurnSteerAndSlashGuardrail(t *testing.T) {
	t.Parallel()
	release, started := make(chan struct{}), make(chan string, 8)
	th := &steerTestHarness{kind: "steerfake", supportsSteer: true, startedCh: started, releaseCh: release}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	receipt1 := tbVal(h.SendAsyncWithReceipt("alpha", "first turn", SendOptions{Source: "web"}))(t)
	tbFailIf(t, receipt1.AppliedMode != AppliedDeliveryStarted, "first send appliedMode=%q, want %q", receipt1.AppliedMode, AppliedDeliveryStarted)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first turn start")
	}
	statuses, _ := h.Status("alpha")
	tbFailIf(t, len(statuses) != 1 || !statuses[0].SupportsSteer || !statuses[0].Busy, "unexpected bot status while busy: %+v", statuses)
	steerReceipt := tbVal(h.SendAsyncWithReceipt("alpha", "adjust direction", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer}))(t)
	tbFailIf(t, steerReceipt.AppliedMode != AppliedDeliverySteered, "steer appliedMode=%q, want %q", steerReceipt.AppliedMode, AppliedDeliverySteered)
	slashReceipt := tbVal(h.SendAsyncWithReceipt("alpha", "/status check", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer}))(t)
	tbFailIf(t, slashReceipt.AppliedMode != AppliedDeliveryQueued, "slash command with steer mode appliedMode=%q, want %q", slashReceipt.AppliedMode, AppliedDeliveryQueued)
	close(release)
	waitCondition(t, 4*time.Second, "slash queued turn drained", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.prompts) == 2
	})
	th.mu.Lock()
	defer th.mu.Unlock()
	tbLazyF(t, len(th.steered) != 1 || th.steered[0] != "adjust direction", "steered prompts=%v, want [adjust direction]", func() []any { return []any{th.steered} })
	tbLazyF(t, len(th.prompts) != 2 || th.prompts[1] != "/status check", "prompts=%v, want second prompt to be slash command", func() []any { return []any{th.prompts} })
}
func TestBotQueueDegradePriorityStopHoldCRUDAndResume(t *testing.T) {
	t.Parallel()
	release, started := make(chan struct{}), make(chan string, 16)
	th := &steerTestHarness{kind: "nosteerfake", supportsSteer: false, startedCh: started, releaseCh: release}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeQueue)
	tbMust(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "turn-0", SendOptions{Source: "web"})))
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn-0")
	}
	r1, err := h.SendAsyncWithReceipt("alpha", "normal-1", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil || r1.AppliedMode != AppliedDeliveryQueued, "r1=%+v err=%v", r1, err)
	r2, err := h.SendAsyncWithReceipt("alpha", "normal-2", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil || r2.AppliedMode != AppliedDeliveryQueued, "r2=%+v err=%v", r2, err)
	rFront, err := h.SendAsyncWithReceipt("alpha", "urgent-front", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	tbFailIf(t, err != nil || rFront.AppliedMode != AppliedDeliveryQueuedFront, "steer on non-steering harness should degrade to queued_front, got %+v err=%v", rFront, err)
	tbMustf(t, tbDrop1(h.UpdateBotQueueItem("alpha", r1.QueueItemID, "normal-1-edited")), "UpdateBotQueueItem failed: %v")
	tbMustf(t, h.DeleteBotQueueItem("alpha", r2.QueueItemID), "DeleteBotQueueItem failed: %v")
	statuses, _ := h.Status("alpha")
	tbLazyF(t, len(statuses[0].QueuedItems) != 2, "queuedItems=%+v, want 2 items", func() []any { return []any{statuses[0].QueuedItems} })
	tbFailIf(t, statuses[0].QueuedItems[0].Text != "urgent-front" || statuses[0].QueuedItems[1].Text != "normal-1-edited", "unexpected queue order: %+v", statuses[0].QueuedItems)
	if interrupted, err := h.Interrupt("alpha"); err != nil || !interrupted {
		t.Fatalf("Interrupt failed: interrupted=%v err=%v", interrupted, err)
	}
	waitCondition(t, 3*time.Second, "bot idle and queue held after stop", func() bool {
		st, _ := h.Status("alpha")
		return len(st) == 1 && !st[0].Busy && st[0].QueueHeld && st[0].Queued == 2
	})
	time.Sleep(80 * time.Millisecond)
	th.mu.Lock()
	promptCountWhileHeld := len(th.prompts)
	th.mu.Unlock()
	tbFailIf(t, promptCountWhileHeld != 1, "held queue drained unexpectedly: prompts=%d", promptCountWhileHeld)
	close(release)
	tbMustf(t, h.ResumeBotQueue("alpha"), "ResumeBotQueue failed: %v")
	waitCondition(t, 4*time.Second, "resumed queue drained in priority order", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.prompts) == 3
	})
	th.mu.Lock()
	defer th.mu.Unlock()
	tbLazyF(t, !strings.Contains(th.prompts[1], "urgent-front") || !strings.Contains(th.prompts[2], "normal-1-edited"), "unexpected drained order: %v", func() []any { return []any{th.prompts} })
}
func TestTaskMidTurnSteerAndQueueCRUD(t *testing.T) {
	t.Parallel()
	release, started := make(chan struct{}), make(chan string, 8)
	th := &steerTestHarness{kind: "tasksteer", supportsSteer: true, startedCh: started, releaseCh: release}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "alpha", Title: "Steerable Task", Prompt: "initial work", Harness: th.Kind(), Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for task turn start")
	}
	_, steerRec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "pivot now", TaskSendOptions{Mode: DeliveryModeSteer})
	tbMust(t, err)
	tbFailIf(t, steerRec.AppliedMode != AppliedDeliverySteered, "task steer appliedMode=%q, want %q", steerRec.AppliedMode, AppliedDeliverySteered)
	_, qRec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "after turn", TaskSendOptions{Mode: DeliveryModeQueue})
	tbMust(t, err)
	tbFailIf(t, qRec.AppliedMode != AppliedDeliveryQueued || qRec.QueueItemID == 0, "task queue receipt=%+v", qRec)
	if _, item, err := h.UpdateTaskQueueItem(tk.ID, qRec.QueueItemID, "after turn edited"); err != nil || item.Text != "after turn edited" {
		t.Fatalf("UpdateTaskQueueItem item=%+v err=%v", item, err)
	}
	gotTask := tbVal(h.GetTask(tk.ID))(t)
	tbFailIf(t, !gotTask.SupportsSteer || gotTask.Queued != 1 || len(gotTask.QueuedItems) != 1 || gotTask.QueuedItems[0].Text != "after turn edited", "unexpected task queue state: %+v", gotTask)
	close(release)
	waitCondition(t, 4*time.Second, "task finished with queued follow-up", func() bool {
		tNow, _ := h.GetTask(tk.ID)
		return tNow.Status == state.TaskStatusCompleted
	})
	th.mu.Lock()
	defer th.mu.Unlock()
	tbLazyF(t, len(th.steered) != 1 || th.steered[0] != "pivot now", "task steered=%v, want [pivot now]", func() []any { return []any{th.steered} })
	tbLazyF(t, len(th.prompts) < 2 || !strings.Contains(th.prompts[1], "after turn edited"), "expected second task turn with edited queued message, got %v", func() []any { return []any{th.prompts} })
}
func TestTaskDeliveryWakeCoalescesBurst(t *testing.T) {
	t.Parallel()
	th := &steerTestHarness{kind: "wakeburst", supportsSteer: false}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	h.setTaskWakeCoalesceWindow(400 * time.Millisecond)
	t1, t2, t3 := state.BotTask{ID: "tsk_1", BotID: "alpha", Title: "Sub 1", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}, state.BotTask{ID: "tsk_2", BotID: "alpha", Title: "Sub 2", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}, state.BotTask{ID: "tsk_3", BotID: "alpha", Title: "Sub 3", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}
	h.enqueueTaskWakeCoalesced(t1, "done-1", 1)
	h.enqueueTaskWakeCoalesced(t2, "done-2", 1)
	h.enqueueTaskWakeCoalesced(t3, "done-3", 1)
	waitCondition(t, 4*time.Second, "coalesced wake delivered", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.prompts) >= 1
	})
	time.Sleep(500 * time.Millisecond)
	th.mu.Lock()
	defer th.mu.Unlock()
	tbLazyF(t, len(th.prompts) != 1, "expected 3 rapid task wakes to coalesce into 1 turn, got %d turns: %v", func() []any { return []any{len(th.prompts), th.prompts} })
	for _, want := range []string{"done-1", "done-2", "done-3"} {
		tbLazyF(t, !strings.Contains(th.prompts[0], want), "coalesced wake prompt missing %q: %s", func() []any { return []any{want, th.prompts[0]} })
	}
}
func TestParseRippleMentionsIgnoresMarkdownCodeSpans(t *testing.T) {
	t.Parallel()
	body := strings.Join([]string{"@verifier ready for review; waiting on `@unread-badge` and `@notif-reply`.", "Also removed `@ScaledMetric` in SwiftUI:", "```swift", "@MainActor @coordinator @all", "```", "Ping @coordinator once verified."}, "\n")
	got := parseRippleMentions(body, nil)
	tbFailIf(t, len(got) != 2 || got[0] != "verifier" || got[1] != "coordinator", "parseRippleMentions = %v, want [verifier coordinator]", got)
}
func TestRippleBoardSteerAndCollapsedQueueHydration(t *testing.T) {
	t.Parallel()
	started, release := make(chan string, 2), make(chan struct{})
	th := &steerTestHarness{kind: "ripplesteer", supportsSteer: true, startedCh: started, releaseCh: release}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	r, err := h.CreateRipple(context.Background(), RippleCreateRequest{BotID: "alpha", Title: "Steer Board", Goal: "Verify board steer"})
	tbFailIf(t, err != nil, "StartRipple: %v", err)
	members, err := h.AddRippleMembers(context.Background(), r.ID, RippleAddMembersRequest{Alias: "worker", Role: state.TaskRoleWorker, Brief: "do work"})
	tbFailIf(t, err != nil || len(members) != 1, "AddRippleMembers: %v %+v", err, members)
	member := members[0]
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for ripple member to start")
	}
	post, err := h.PostRippleBoard(context.Background(), r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorCoordinator, AuthorID: "coordinator", AuthorAlias: "coordinator", Body: "@worker stop and adjust scope immediately"})
	tbFailIf(t, err != nil, "PostRippleBoard: %v", err)
	waitCondition(t, 4*time.Second, "board update steered into running worker", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.steered) >= 1
	})
	th.mu.Lock()
	steeredCopy := append([]string(nil), th.steered...)
	th.mu.Unlock()
	tbLazyF(t, !strings.Contains(steeredCopy[0], "stop and adjust scope immediately"), "expected board digest in steered prompt, got %q", func() []any { return []any{steeredCopy[0]} })
	gotTask, err := h.GetTask(member.ID)
	tbMust(t, err)
	tbFailIf(t, gotTask.Queued != 0, "expected steered board update not queued, got queued=%d items=%+v", gotTask.Queued, gotTask.QueuedItems)
	tbFailIf(t, gotTask.LastReadSeq < post.Seq, "expected LastReadSeq >= %d after board steer, got %d", post.Seq, gotTask.LastReadSeq)
	close(release)
	waitCondition(t, 4*time.Second, "worker settled", func() bool {
		tNow, _ := h.GetTask(member.ID)
		return tNow.Status == state.TaskStatusWaiting || tNow.Status == state.TaskStatusCompleted
	})
	postsBefore, _ := store.ListRipplePosts(r.ID, state.RipplePostFilter{})
	h.maybeAutoPostRippleWorkerOutput(member, "NO_REPLY", time.Now().UTC(), post.Seq)
	postsAfter, _ := store.ListRipplePosts(r.ID, state.RipplePostFilter{})
	tbFailIf(t, len(postsAfter) != len(postsBefore), "NO_REPLY must not auto-post to ripple board: before=%d after=%d", len(postsBefore), len(postsAfter))
	for _, seq := range []int64{8, 9, 14} {
		tbMust(t, tbDrop1(store.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: member.ID, Source: "ripple:" + r.ID, BoardSeq: seq, PayloadJSON: "{}"})))
	}
	collapsed, err := h.GetTask(member.ID)
	tbMust(t, err)
	tbFailIf(t, collapsed.Queued != 1 || len(collapsed.QueuedItems) != 1 || collapsed.QueuedItems[0].Text != "Board update #8..#14 (3)", "expected collapsed ripple board queue item, got queued=%d items=%+v", collapsed.Queued, collapsed.QueuedItems)
	tbFailIf(t, collapsed.QueuedItems[0].Kind != state.QueuedKindRipple || collapsed.QueuedItems[0].Editable, "expected ripple queued item kind=ripple editable=false, got %+v", collapsed.QueuedItems[0])
	if _, _, err := h.UpdateTaskQueueItem(member.ID, collapsed.QueuedItems[0].ID, "hacked"); !errors.Is(err, ErrQueueItemNotEditable) {
		t.Fatalf("expected ErrQueueItemNotEditable for ripple queue item, got %v", err)
	}
}
func TestQueueKindsEditGuardAndSteerBotReadStatus(t *testing.T) {
	t.Parallel()
	started, release := make(chan string, 2), make(chan struct{})
	th := &steerTestHarness{kind: "readcheck", supportsSteer: true, startedCh: started, releaseCh: release}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	tbMustf(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "initial work", SendOptions{Source: "web"})), "initial send: %v")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial turn")
	}
	taskWakeRec, err := h.SendAsyncWithReceipt("alpha", "[Task completed: Clean queue UI (id=tsk_1, kind=worker)]\nDone.", SendOptions{Source: "task:tsk_1"})
	tbFailIf(t, err != nil, "task wake enqueue: %v", err)
	tbFailIf(t, taskWakeRec.AppliedMode != AppliedDeliveryQueued || taskWakeRec.QueueItemID == 0, "expected task wake queued, got %+v", taskWakeRec)
	statuses, err := h.Status("alpha")
	tbFailIf(t, err != nil || len(statuses) != 1 || len(statuses[0].QueuedItems) != 1, "unexpected queued items: %+v err=%v", statuses, err)
	qItem := statuses[0].QueuedItems[0]
	tbFailIf(t, qItem.Kind != state.QueuedKindTask || qItem.Editable, "expected task item non-editable, got %+v", qItem)
	tbFailIf(t, qItem.Text != "Clean queue UI", "expected cleaned task label, got %q", qItem.Text)
	if _, err := h.UpdateBotQueueItem("alpha", qItem.ID, "tampered"); !errors.Is(err, ErrQueueItemNotEditable) {
		t.Fatalf("expected ErrQueueItemNotEditable, got %v", err)
	}
	steerRec, err := h.SendAsyncWithReceipt("alpha", "pivot right now", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	tbFailIf(t, err != nil, "steer send: %v", err)
	tbFailIf(t, steerRec.AppliedMode != AppliedDeliverySteered || steerRec.MessageID == "", "expected steered receipt with messageId, got %+v", steerRec)
	msgBefore, ok, err := store.GetMessageByUID(steerRec.MessageID)
	tbFailIf(t, err != nil || !ok, "GetMessageByUID before read: ok=%v err=%v", ok, err)
	tbFailIf(t, !msgBefore.Steered || msgBefore.BotReadAt != "", "expected steered=true botReadAt='', got %+v", msgBefore)
	close(release)
	waitCondition(t, 4*time.Second, "steered message marked read after turn completes", func() bool {
		m, ok, _ := store.GetMessageByUID(steerRec.MessageID)
		return ok && m.Steered && m.BotReadAt != ""
	})
}
func TestSteerIntoInternalTurnPromotesReplyToAssistant(t *testing.T) {
	t.Parallel()
	started, release := make(chan string, 4), make(chan struct{})
	runner := &steerTestHarness{kind: "fake-steer-internal", supportsSteer: true, startedCh: started, releaseCh: release}
	h, store := newQueueSteerTestHub(t, runner, DeliveryModeSteer)
	tbMustf(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "[Task failed: desktop task]", SendOptions{Source: "task:tsk_desktop_1"})), "internal wakeup send: %v")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for internal wakeup turn to start")
	}
	tbMustf(t, tbDrop1(h.SendOutboundMessage("alpha", "Earlier background progress update", nil)), "SendOutboundMessage before steer: %v")
	steerRec, err := h.SendAsyncWithReceipt("alpha", "Why did it stop again?", SendOptions{Source: "mobile", DeliveryMode: DeliveryModeSteer})
	tbFailIf(t, err != nil, "user steer send: %v", err)
	tbFailIf(t, steerRec.AppliedMode != AppliedDeliverySteered || steerRec.MessageID == "", "expected steered receipt, got %+v", steerRec)
	statuses, err := h.Status("alpha")
	tbFailIf(t, err != nil || len(statuses) != 1 || statuses[0].LiveTurn == nil, "expected live turn to be promoted after user steer, got %+v err=%v", statuses, err)
	close(release)
	waitCondition(t, 4*time.Second, "steered reply persisted as visible assistant message", func() bool {
		msgs, _ := store.ListMessages("alpha", 50)
		for _, m := range msgs {
			if m.Role == "assistant" && m.Text == "ok:[Task failed: desktop task]" {
				return true
			}
		}
		return false
	})
	steeredMsg, ok, err := store.GetMessageByUID(steerRec.MessageID)
	tbFailIf(t, err != nil || !ok || steeredMsg.BotReadAt == "", "expected steered user message to be marked read, got ok=%v err=%v msg=%+v", ok, err, steeredMsg)
}
func TestNormalAndQueuedUserMessagesMarkedBotRead(t *testing.T) {
	t.Parallel()
	started, release := make(chan string, 4), make(chan struct{})
	runner := &steerTestHarness{kind: "fake-normal-read", supportsSteer: false, startedCh: started, releaseCh: release}
	h, store := newQueueSteerTestHub(t, runner, DeliveryModeQueue)
	rec1, err := h.SendAsyncWithReceipt("alpha", "hello normal", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil || rec1.MessageID == "", "first send failed: rec=%+v err=%v", rec1, err)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 start")
	}
	m1Before, ok, err := store.GetMessageByUID(rec1.MessageID)
	tbFailIf(t, err != nil || !ok || m1Before.Steered || m1Before.BotReadAt != "", "expected normal user message unread before bot output, got ok=%v err=%v msg=%+v", ok, err, m1Before)
	rec2, err := h.SendAsyncWithReceipt("alpha", "hello queued", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil || rec2.AppliedMode != AppliedDeliveryQueued, "second queued send failed: rec=%+v err=%v", rec2, err)
	close(release)
	waitCondition(t, 4*time.Second, "first normal user message marked bot_read_at", func() bool {
		m, ok, _ := store.GetMessageByUID(rec1.MessageID)
		return ok && !m.Steered && m.BotReadAt != ""
	})
	waitCondition(t, 4*time.Second, "queued user message marked bot_read_at after execution", func() bool {
		msgs, _ := store.ListMessages("alpha", 50)
		for _, m := range msgs {
			if m.Role == "user" && m.Text == "hello queued" && !m.Steered && m.BotReadAt != "" {
				return true
			}
		}
		return false
	})
}
func TestDesktopTaskRunningSteerQueueAndRejectFinished(t *testing.T) {
	t.Parallel()
	release, started := make(chan struct{}), make(chan string, 8)
	th := &steerTestHarness{kind: "desksteer", supportsSteer: true, startedCh: started, releaseCh: release}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	tk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "alpha", Kind: state.TaskKindDesktop, Title: "Gemini: Connect MCP", Prompt: "Connect Gemini Workspace MCP in desktop app", Harness: th.Kind(), PermissionMode: config.PermissionModeAuto, MCPRole: "computer_use", Delivery: state.TaskDeliverySilent}))(t)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for desktop task turn start")
	}
	runningSnap := tbVal(h.GetTask(tk.ID))(t)
	tbFailIf(t, !runningSnap.SupportsSteer, "expected running desktop task SupportsSteer=true, got %+v", runningSnap)
	_, steerRec := tbVal2(h.SendToTaskWithReceipt(context.Background(), tk.ID, "look at the top right button", TaskSendOptions{Mode: DeliveryModeSteer}))(t, "desktop task steer failed: %v")
	tbFailIf(t, steerRec.AppliedMode != AppliedDeliverySteered, "desktop task steer appliedMode=%q, want %q", steerRec.AppliedMode, AppliedDeliverySteered)
	_, qRec := tbVal2(h.SendToTaskWithReceipt(context.Background(), tk.ID, "verify connection status", TaskSendOptions{Mode: DeliveryModeQueue}))(t, "desktop task queue failed: %v")
	tbFailIf(t, qRec.AppliedMode != AppliedDeliveryQueued || qRec.QueueItemID == 0, "desktop task queue receipt=%+v", qRec)
	queuedSnap := tbVal(h.GetTask(tk.ID))(t)
	tbFailIf(t, queuedSnap.Queued != 1 || len(queuedSnap.QueuedItems) != 1 || queuedSnap.QueuedItems[0].Text != "verify connection status", "expected hydrated desktop queue state, got %+v", queuedSnap)
	close(release)
	waitCondition(t, 4*time.Second, "desktop task completed after queued follow-up", func() bool {
		tNow, _ := h.GetTask(tk.ID)
		return tNow.Status == state.TaskStatusCompleted
	})
	th.mu.Lock()
	steeredCopy, promptsCopy := append([]string(nil), th.steered...), append([]string(nil), th.prompts...)
	th.mu.Unlock()
	tbFailIf(t, len(steeredCopy) != 1 || steeredCopy[0] != "look at the top right button", "desktop steered=%v, want [look at the top right button]", steeredCopy)
	tbFailIf(t, len(promptsCopy) < 2, "expected 2 desktop turns, got %d: %v", len(promptsCopy), promptsCopy)
	tbLazyF(t, !strings.Contains(promptsCopy[1], "verify connection status") || !strings.Contains(promptsCopy[1], "previous session context"), "expected desktop follow-up prompt to carry user instruction and session-preserved reminder, got %q", func() []any { return []any{promptsCopy[1]} })
	tbLazyF(t, strings.Contains(promptsCopy[1], "Connect Gemini Workspace MCP in desktop app"), "expected session-preserved desktop follow-up NOT to re-send initial goal, got %q", func() []any { return []any{promptsCopy[1]} })
	finishedSnap := tbVal(h.GetTask(tk.ID))(t)
	tbFailIf(t, finishedSnap.SupportsSteer, "expected finished desktop task SupportsSteer=false")
	tbFailNowIf(t, tbDrop1(h.SendToTask(context.Background(), tk.ID, "after finish")) == nil, "expected SendToTask on finished desktop task to be rejected")
}
func TestDesktopTaskFailedClearsQueuedDeliveries(t *testing.T) {
	t.Parallel()
	turnStarted, releaseTurn := make(chan struct{}), make(chan struct{})
	th := &taskTestHarness{
		kind: "deskfail",
		fn: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(turnStarted)
			<-releaseTurn
			return nil, errors.New("synthetic desktop failure")
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	tk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop, Title: "Failing Desktop", Prompt: "click button", Harness: th.Kind(), PermissionMode: config.PermissionModeAuto, MCPRole: "computer_use", Delivery: state.TaskDeliverySilent}))(t)
	select {
	case <-turnStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for desktop turn start")
	}
	tbMustf(t, tbDrop1(h.SendToTaskWithOptions(context.Background(), tk.ID, "queued hint", TaskSendOptions{Mode: DeliveryModeQueue})), "SendToTask queue on running desktop: %v")
	close(releaseTurn)
	waitCondition(t, 4*time.Second, "desktop task failed", func() bool {
		tNow, _ := h.GetTask(tk.ID)
		return tNow.Status == state.TaskStatusFailed
	})
	pending := tbVal(store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 10))(t)
	tbFailIf(t, len(pending) != 0, "expected failed desktop task pending deliveries cleared, got %d", len(pending))
}
func TestFastStartBotNeverEmitsQueuedStatus(t *testing.T) {
	t.Parallel()
	started, release := make(chan string, 4), make(chan struct{})
	runner := &steerTestHarness{kind: "fake-faststart-no-flicker", supportsSteer: false, startedCh: started, releaseCh: release}
	h, _ := newQueueSteerTestHub(t, runner, DeliveryModeQueue)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	rec, err := h.SendAsyncWithReceipt("alpha", "hello fast start", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil, "fastStart send failed: %v", err)
	tbFailIf(t, rec.AppliedMode != AppliedDeliveryStarted || rec.MessageID == "", "expected AppliedDeliveryStarted with messageId, got %+v", rec)
	statuses, err := h.Status("alpha")
	tbFailIf(t, err != nil || len(statuses) != 1, "status failed: %v %+v", err, statuses)
	tbFailIf(t, statuses[0].Queued != 0 || len(statuses[0].QueuedItems) != 0, "fastStart message leaked into immediate Status: queued=%d items=%+v", statuses[0].Queued, statuses[0].QueuedItems)
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for fastStart turn start")
	}
	drainEvents := func() []Event {
		var out []Event
		for {
			select {
			case ev := <-evCh:
				out = append(out, ev)
			default:
				return out
			}
		}
	}
	for _, ev := range drainEvents() {
		if ev.Type == "bot_status" && ev.BotID == "alpha" {
			st, ok := ev.Payload.(BotStatus)
			if !ok {
				continue
			}
			tbFailIf(t, st.Queued != 0 || len(st.QueuedItems) != 0, "fastStart emitted false queued bot_status: queued=%d items=%+v", st.Queued, st.QueuedItems)
		}
	}
	rec2, err := h.SendAsyncWithReceipt("alpha", "second queued while busy", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil || rec2.AppliedMode != AppliedDeliveryQueued, "expected queued second message while busy, got rec=%+v err=%v", rec2, err)
	statuses, err = h.Status("alpha")
	tbFailIf(t, err != nil || len(statuses) != 1 || statuses[0].Queued != 1 || len(statuses[0].QueuedItems) != 1, "expected 1 real queued item while busy, got %+v err=%v", statuses, err)
	close(release)
}
func TestIdleWorkerTaskFollowUpNeverEmitsQueuedItem(t *testing.T) {
	t.Parallel()
	turn2Started, releaseTurn2 := make(chan struct{}), make(chan struct{})
	var callNum int
	var mu sync.Mutex
	th := &taskTestHarness{
		kind: "worker-followup-no-flicker",
		fn: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			callNum++
			n := callNum
			mu.Unlock()
			if n == 2 {
				close(turn2Started)
				<-releaseTurn2
			}
			return &harness.TurnResult{Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	tk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Follow-up worker", Prompt: "initial task", Harness: th.Kind(), PermissionMode: config.PermissionModeAuto, Delivery: state.TaskDeliverySilent}))(t)
	waitCondition(t, 4*time.Second, "initial worker task completed", func() bool {
		cur, _ := h.GetTask(tk.ID)
		return cur != nil && cur.Status == state.TaskStatusCompleted
	})
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	updated, rec := tbVal2(h.SendToTaskWithReceipt(context.Background(), tk.ID, "follow-up message", TaskSendOptions{Mode: DeliveryModeQueue}))(t, "SendToTaskWithReceipt failed: %v")
	tbFailIf(t, rec.AppliedMode != AppliedDeliveryStarted, "expected AppliedDeliveryStarted, got %+v", rec)
	tbFailIf(t, updated.Queued != 0 || len(updated.QueuedItems) != 0, "idle worker follow-up leaked into QueuedItems: queued=%d items=%+v", updated.Queued, updated.QueuedItems)
	select {
	case <-turn2Started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for follow-up worker turn")
	}
	sawTaskEvent := false
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "task_event" {
				if tev, ok := ev.Payload.(state.BotTaskEvent); ok && tev.TaskID == tk.ID && tev.EventType == state.TaskEventMessage {
					sawTaskEvent = true
				}
			}
			if ev.Type == "task_updated" {
				if ut, ok := ev.Payload.(state.BotTask); ok && ut.ID == tk.ID {
					tbFailIf(t, ut.Queued != 0 || len(ut.QueuedItems) != 0, "idle worker follow-up emitted false queued task_updated: queued=%d items=%+v", ut.Queued, ut.QueuedItems)
				}
			}
		default:
			goto doneDrain
		}
	}
doneDrain:
	tbFailNowIf(t, !sawTaskEvent, "expected immediate task_event broadcast for idle worker follow-up message")
	close(releaseTurn2)
}

func TestSteerCheckpointsPreSteerToolsAndAvoidsPrematureRead(t *testing.T) {
	t.Parallel()
	preToolsDone := make(chan struct{})
	allowInFlightChunk := make(chan struct{})
	inFlightChunkSent := make(chan struct{})
	allowConsumeSteer := make(chan struct{})
	releaseTurn := make(chan struct{})
	th := &steerTestHarness{
		kind:          "steer-checkpoint",
		supportsSteer: true,
		customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnThought != nil {
				opts.OnThought("Inspecting cache metrics before steer")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
				opts.OnToolUse("shell")
			}
			close(preToolsDone)
			select {
			case req := <-opts.SteerCh:
				if req.ResultCh != nil {
					req.ResultCh <- nil
				}
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			<-allowInFlightChunk
			if opts.OnThought != nil {
				opts.OnThought("finishing previous step before reading steer")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("bash")
			}
			close(inFlightChunkSent)
			<-allowConsumeSteer
			if opts.OnSteerConsumed != nil {
				opts.OnSteerConsumed()
			}
			<-releaseTurn
			if opts.OnText != nil {
				opts.OnText("Final steered answer")
			}
			return &harness.TurnResult{Text: "Final steered answer"}, nil
		},
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	rec1 := tbVal(h.SendAsyncWithReceipt("alpha", "initial task", SendOptions{Source: "web"}))(t)
	select {
	case <-preToolsDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pre-steer tools")
	}
	waitCondition(t, 3*time.Second, "initial user message marked read on first tool", func() bool {
		m, ok, _ := store.GetMessageByUID(rec1.MessageID)
		return ok && m.BotReadAt != ""
	})
	stBefore, err := h.Status("alpha")
	tbFailIf(t, err != nil || len(stBefore) != 1 || stBefore[0].LiveTurn == nil, "expected live turn before steer: %+v err=%v", stBefore, err)
	oldTurnID := stBefore[0].LiveTurn.TurnID

	steerRec, err := h.SendAsyncWithReceipt("alpha", "cache hit rate", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	tbFailIf(t, err != nil || steerRec.AppliedMode != AppliedDeliverySteered || steerRec.MessageID == "", "steer failed: rec=%+v err=%v", steerRec, err)

	stAfter, err := h.Status("alpha")
	tbFailIf(t, err != nil || len(stAfter) != 1 || stAfter[0].LiveTurn == nil, "expected reset live turn after steer: %+v err=%v", stAfter, err)
	tbFailIf(t, stAfter[0].LiveTurn.TurnID == oldTurnID, "expected new live turnId after steer, still %q", oldTurnID)
	tbFailIf(t, stAfter[0].LiveTurn.ToolCount != 0 || len(stAfter[0].LiveTurn.Steps) != 0, "expected reset live turn with 0 steps, got %+v", stAfter[0].LiveTurn)

	msgsMid, err := store.ListMessages("alpha", 20)
	tbFailIf(t, err != nil || len(msgsMid) != 3, "expected [user1, pre-steer agent_reply, steered user2], got %d err=%v: %+v", len(msgsMid), err, msgsMid)
	tbFailIf(t, msgsMid[0].ID != rec1.MessageID || msgsMid[1].Role != "agent_reply" || msgsMid[2].ID != steerRec.MessageID, "unexpected mid-turn order: %+v", msgsMid)
	tbFailIf(t, len(msgsMid[1].Tools) != 2 || msgsMid[1].Tools[0] != "read_file" || msgsMid[1].Tools[1] != "shell", "expected pre-steer checkpoint tools [read_file, shell], got %+v", msgsMid[1].Tools)
	tbFailIf(t, msgsMid[1].Text != "Inspecting cache metrics before steer", "expected pre-steer checkpoint trace, got %q", msgsMid[1].Text)
	tbFailIf(t, !msgsMid[2].Steered || msgsMid[2].BotReadAt != "", "expected steered user message unread immediately after steer: %+v", msgsMid[2])

	close(allowInFlightChunk)
	select {
	case <-inFlightChunkSent:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight pre-steer chunk")
	}
	mStillUnread, ok, err := store.GetMessageByUID(steerRec.MessageID)
	tbFailIf(t, err != nil || !ok || mStillUnread.BotReadAt != "", "in-flight pre-steer thought/tool must NOT mark steered message read, got %+v", mStillUnread)

	close(allowConsumeSteer)
	waitCondition(t, 3*time.Second, "steered message marked read once OnSteerConsumed fires", func() bool {
		m, ok, _ := store.GetMessageByUID(steerRec.MessageID)
		return ok && m.BotReadAt != ""
	})

	close(releaseTurn)
	waitCondition(t, 4*time.Second, "final assistant reply persisted", func() bool {
		msgs, _ := store.ListMessages("alpha", 20)
		for _, m := range msgs {
			if m.Role == "assistant" && m.Text == "Final steered answer" {
				return true
			}
		}
		return false
	})
	msgsFinal, err := store.ListMessages("alpha", 20)
	tbFailIf(t, err != nil || len(msgsFinal) != 4, "expected [user1, pre-steer agent_reply, steered user2, assistant], got %d: %+v", len(msgsFinal), msgsFinal)
	tbFailIf(t, msgsFinal[1].Role != "agent_reply" || len(msgsFinal[1].Tools) != 2, "expected pre-steer agent_reply retained between user1 and user2, got %+v", msgsFinal[1])
	tbFailIf(t, msgsFinal[3].Role != "assistant" || len(msgsFinal[3].Tools) != 3, "expected final assistant with all 3 turn tools, got %+v", msgsFinal[3])
}

func TestTaskSteerAvoidsPrematureRead(t *testing.T) {
	t.Parallel()
	taskStarted := make(chan struct{})
	allowPreChunk := make(chan struct{})
	preChunkSent := make(chan struct{})
	allowConsume := make(chan struct{})
	releaseTask := make(chan struct{})
	th := &steerTestHarness{
		kind:          "task-steer-read",
		supportsSteer: true,
		customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
			}
			close(taskStarted)
			select {
			case req := <-opts.SteerCh:
				if req.ResultCh != nil {
					req.ResultCh <- nil
				}
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			<-allowPreChunk
			if opts.OnText != nil {
				opts.OnText("still finishing old task step")
			}
			close(preChunkSent)
			<-allowConsume
			if opts.OnSteerConsumed != nil {
				opts.OnSteerConsumed()
			}
			<-releaseTask
			return &harness.TurnResult{Text: "task done"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	tk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Steer Read Task", Prompt: "start work", Harness: th.Kind(), PermissionMode: config.PermissionModeAuto, Delivery: state.TaskDeliverySilent}))(t)
	select {
	case <-taskStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for task start")
	}
	_, rec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "pivot focus", TaskSendOptions{Mode: DeliveryModeSteer})
	tbFailIf(t, err != nil || rec.AppliedMode != AppliedDeliverySteered, "expected task steer, got rec=%+v err=%v", rec, err)

	findSteeredReadAt := func() string {
		evs, _ := store.ListBotTaskEvents(tk.ID, 0, 50)
		for _, ev := range evs {
			if ev.EventType == state.TaskEventMessage {
				if m, ok := ev.Payload.(map[string]any); ok {
					if intent, _ := m["intent"].(string); intent == "steer" {
						v, _ := m["botReadAt"].(string)
						return v
					}
				}
			}
		}
		return ""
	}
	close(allowPreChunk)
	select {
	case <-preChunkSent:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pre-steer task chunk")
	}
	tbFailIf(t, findSteeredReadAt() != "", "expected task steered message unread during pre-steer chunk, got botReadAt=%q", findSteeredReadAt())

	close(allowConsume)
	waitCondition(t, 3*time.Second, "task steered message marked read on OnSteerConsumed", func() bool {
		return findSteeredReadAt() != ""
	})
	close(releaseTask)
	waitCondition(t, 4*time.Second, "task completed", func() bool {
		cur, _ := h.GetTask(tk.ID)
		return cur != nil && cur.Status == state.TaskStatusCompleted
	})
}

func TestCheckpointLiveTurnForSteerMarksInitialUserReadBeforeAgentReply(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	th := &steerTestHarness{
		kind:          "steer-checkpoint-read",
		supportsSteer: true,
		customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(started)
			<-release
			return &harness.TurnResult{Text: "final"}, nil
		},
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	rec := tbVal(h.SendAsyncWithReceipt("alpha", "first prompt", SendOptions{Source: "web"}))(t)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn start")
	}

	h.lanesMu.RLock()
	lane := h.lanes["alpha"]
	h.lanesMu.RUnlock()
	tbFailIf(t, lane == nil, "missing lane for alpha")

	// Simulate buffered thought/tool activity before an agent_reply checkpoint is emitted.
	lane.liveMu.Lock()
	lane.live.InterimKind = "thought"
	lane.live.InterimText = "thinking before steer"
	lane.live.Tools = []string{"run_command"}
	sessID, turnNum := lane.live.SessionID, lane.live.Turn
	lane.liveMu.Unlock()

	ok := h.checkpointLiveTurnForSteer(lane, "alpha", sessID, turnNum, h.now())
	tbFailIf(t, !ok, "expected checkpointLiveTurnForSteer to emit agent_reply")

	got, found, err := store.GetMessageByUID(rec.MessageID)
	tbFailIf(t, err != nil || !found || got.BotReadAt == "", "expected initial user message marked read before agent_reply, got found=%v err=%v msg=%+v", found, err, got)

	close(release)
}

func TestMarkLaneMessagesBotReadNotifiesLocalSync(t *testing.T) {
	th := &steerTestHarness{
		kind:          "steer-sync-read",
		supportsSteer: false,
		customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnThought != nil {
				opts.OnThought("thinking")
			}
			return &harness.TurnResult{Text: "done"}, nil
		},
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeQueue)
	var notifiedMu sync.Mutex
	var notified []string
	h.SetOnLocalSyncChange(func(kind, msgID string) {
		notifiedMu.Lock()
		notified = append(notified, kind+":"+msgID)
		notifiedMu.Unlock()
	})

	rec := tbVal(h.SendAsyncWithReceipt("alpha", "sync read receipt", SendOptions{Source: "web"}))(t)
	waitCondition(t, 3*time.Second, "user message marked read and synced", func() bool {
		m, ok, _ := store.GetMessageByUID(rec.MessageID)
		if !ok || m.BotReadAt == "" {
			return false
		}
		notifiedMu.Lock()
		defer notifiedMu.Unlock()
		cnt := 0
		want := "messages:" + rec.MessageID
		for _, item := range notified {
			if item == want {
				cnt++
			}
		}
		// Once on insert, once on bot_read_at update.
		return cnt >= 2
	})
}

func TestSteerDuringFinalProseDegradesToQueuedFront(t *testing.T) {
	t.Parallel()
	proseStarted := make(chan struct{})
	releaseTurn1 := make(chan struct{})
	var turnCount int
	var mu sync.Mutex
	var prompts []string
	var steered []string
	th := &steerTestHarness{
		kind:          "steer-final-prose-degrade",
		supportsSteer: true,
		customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			turnCount++
			n := turnCount
			prompts = append(prompts, opts.Prompt)
			mu.Unlock()
			if n == 1 {
				if opts.OnText != nil {
					opts.OnText("Streaming the final answer now...")
				}
				close(proseStarted)
			waitT1:
				for {
					select {
					case req := <-opts.SteerCh:
						mu.Lock()
						steered = append(steered, req.Prompt)
						mu.Unlock()
						if req.ResultCh != nil {
							req.ResultCh <- nil
						}
					case <-releaseTurn1:
						break waitT1
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				if opts.OnText != nil {
					opts.OnText(" all done.")
				}
				return &harness.TurnResult{Text: "Streaming the final answer now... all done."}, nil
			}
			return &harness.TurnResult{Text: "second reply"}, nil
		},
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	tbMustf(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "first question", SendOptions{Source: "web"})), "first send: %v")
	select {
	case <-proseStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for final prose stream")
	}

	// Direct steer while final prose is streaming must degrade to queued_front.
	recSteer, err := h.SendAsyncWithReceipt("alpha", "follow up while streaming", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	tbFailIf(t, err != nil, "follow up send failed: %v", err)
	tbFailIf(t, recSteer.AppliedMode != AppliedDeliveryQueuedFront || recSteer.QueueItemID == 0, "expected queued_front during final prose streaming, got %+v", recSteer)

	// Explicitly steering a queued item while final prose is streaming also stays queued_front.
	qRec, err := h.SendAsyncWithReceipt("alpha", "queued item", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil || qRec.AppliedMode != AppliedDeliveryQueued, "queue send failed: %+v err=%v", qRec, err)
	promoteRec, err := h.SteerBotQueueItem(context.Background(), "alpha", qRec.QueueItemID)
	tbFailIf(t, err != nil || promoteRec.AppliedMode != AppliedDeliveryQueuedFront, "expected SteerBotQueueItem during final prose to degrade to queued_front, got %+v err=%v", promoteRec, err)

	close(releaseTurn1)
	waitCondition(t, 10*time.Second, "all turns completed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(prompts) == 3
	})
	mu.Lock()
	steeredCount := len(steered)
	mu.Unlock()
	tbFailIf(t, steeredCount != 0, "expected 0 mid-turn steers during final prose, got %d", steeredCount)

	waitCondition(t, 10*time.Second, "first full assistant reply persisted intact", func() bool {
		msgs, _ := store.ListMessages("alpha", 20)
		for _, m := range msgs {
			if m.Role == "assistant" && m.Text == "Streaming the final answer now... all done." {
				return true
			}
		}
		return false
	})
}

func TestSteerCheckpointPersistsStreamedProseAsAssistantAndAnchorsLiveTurn(t *testing.T) {
	t.Parallel()
	toolActive := make(chan struct{})
	releaseTurn := make(chan struct{})
	th := &steerTestHarness{
		kind:          "steer-checkpoint-prose-role",
		supportsSteer: true,
		customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnText != nil {
				opts.OnText("Pre-tool visible prose update")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("shell")
			}
			close(toolActive)
			for {
				select {
				case req, ok := <-opts.SteerCh:
					if !ok {
						opts.SteerCh = nil
						continue
					}
					if req.ResultCh != nil {
						req.ResultCh <- nil
					}
				case <-releaseTurn:
					if opts.OnText != nil {
						opts.OnText("Post-steer final reply")
					}
					return &harness.TurnResult{Text: "Post-steer final reply"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		},
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	tbMustf(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "initial request", SendOptions{Source: "web"})), "initial send: %v")
	select {
	case <-toolActive:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for active tool")
	}

	// Steer during active tool execution: prose was already streamed before tool, so checkpoint must save it as visible assistant.
	steerRec, err := h.SendAsyncWithReceipt("alpha", "new direction", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	tbFailIf(t, err != nil || steerRec.AppliedMode != AppliedDeliverySteered || steerRec.MessageID == "", "steer failed: %+v err=%v", steerRec, err)

	stAfter, err := h.Status("alpha")
	tbFailIf(t, err != nil || len(stAfter) != 1 || stAfter[0].LiveTurn == nil, "missing live turn after steer: %+v err=%v", stAfter, err)
	tbFailIf(t, stAfter[0].LiveTurn.AfterMessageID != steerRec.MessageID, "liveTurn.AfterMessageID=%q, want %q", stAfter[0].LiveTurn.AfterMessageID, steerRec.MessageID)

	msgsMid, err := store.ListMessages("alpha", 20)
	tbFailIf(t, err != nil || len(msgsMid) != 3, "expected [user1, assistant checkpoint, user2], got %d err=%v: %+v", len(msgsMid), err, msgsMid)
	tbFailIf(t, msgsMid[1].Role != "assistant" || msgsMid[1].Text != "Pre-tool visible prose update", "expected pre-steer prose checkpointed as role=assistant, got role=%q text=%q", msgsMid[1].Role, msgsMid[1].Text)

	// Verify turn_steered event carries turnId and afterMessageId.
	var sawSteeredEvt bool
	for !sawSteeredEvt {
		select {
		case ev := <-evCh:
			if ev.Type == "turn_steered" && ev.BotID == "alpha" {
				if payload, ok := ev.Payload.(TurnSteeredPayload); ok {
					if payload.AfterMessageID == steerRec.MessageID && payload.TurnID == stAfter[0].LiveTurn.TurnID {
						sawSteeredEvt = true
					}
				}
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for turn_steered event with turnId and afterMessageId")
		}
	}

	// Also verify SteerBotQueueItem anchors liveTurn.AfterMessageID to the steered user message.
	qRec, err := h.SendAsyncWithReceipt("alpha", "queued to steer", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	tbFailIf(t, err != nil || qRec.AppliedMode != AppliedDeliveryQueued, "queue send failed: %+v err=%v", qRec, err)
	qSteerRec, err := h.SteerBotQueueItem(context.Background(), "alpha", qRec.QueueItemID)
	tbFailIf(t, err != nil || qSteerRec.AppliedMode != AppliedDeliverySteered || qSteerRec.MessageID == "", "SteerBotQueueItem failed: %+v err=%v", qSteerRec, err)
	stAfter2, _ := h.Status("alpha")
	tbFailIf(t, len(stAfter2) != 1 || stAfter2[0].LiveTurn == nil || stAfter2[0].LiveTurn.AfterMessageID != qSteerRec.MessageID, "expected liveTurn anchored after SteerBotQueueItem msg %q, got %+v", qSteerRec.MessageID, stAfter2)

	close(releaseTurn)
	waitCondition(t, 10*time.Second, "final assistant message persisted", func() bool {
		msgs, _ := store.ListMessages("alpha", 20)
		for _, m := range msgs {
			if m.Role == "assistant" && m.Text == "Post-steer final reply" {
				return true
			}
		}
		return false
	})
}

func TestTurnCancelAndErrorPreserveVisibleStreamedProseAsAssistant(t *testing.T) {
	t.Parallel()
	t.Run("user_cancel_preserves_streamed_prose", func(t *testing.T) {
		t.Parallel()
		streamed := make(chan struct{})
		th := &steerTestHarness{
			kind:          "cancel-prose",
			supportsSteer: false,
			customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.OnText != nil {
					opts.OnText("Halfway streamed visible answer")
				}
				close(streamed)
				<-ctx.Done()
				return &harness.TurnResult{Text: "Halfway streamed visible answer"}, ctx.Err()
			},
		}
		h, store := newQueueSteerTestHub(t, th, config.RunningSendModeQueue)
		tbMustf(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "explain", SendOptions{Source: "web"})), "send: %v")
		select {
		case <-streamed:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for streamed prose")
		}
		interrupted, err := h.Interrupt("alpha")
		tbFailIf(t, err != nil || !interrupted, "Interrupt failed: interrupted=%v err=%v", interrupted, err)
		waitCondition(t, 10*time.Second, "partial assistant and Stopped persisted", func() bool {
			msgs, _ := store.ListMessages("alpha", 20)
			var sawAssistant, sawStopped bool
			for _, m := range msgs {
				if m.Role == "assistant" && m.Text == "Halfway streamed visible answer" {
					sawAssistant = true
				}
				if m.Role == "system" && m.Text == "Stopped" {
					sawStopped = true
				}
			}
			return sawAssistant && sawStopped
		})
	})

	t.Run("terminal_error_preserves_streamed_prose_and_hides_no_reply", func(t *testing.T) {
		t.Parallel()
		var call int
		var mu sync.Mutex
		th := &steerTestHarness{
			kind:          "error-prose",
			supportsSteer: false,
			customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				call++
				n := call
				mu.Unlock()
				if n == 1 {
					if opts.OnText != nil {
						opts.OnText("Visible progress before backend failure")
					}
					return nil, errors.New("synthetic fatal error")
				}
				if opts.OnText != nil {
					opts.OnText("NO_REPLY")
				}
				return &harness.TurnResult{Text: "NO_REPLY"}, errors.New("synthetic fatal error 2")
			},
		}
		h, store := newQueueSteerTestHub(t, th, config.RunningSendModeQueue)
		tbMustf(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "run 1", SendOptions{Source: "web"})), "send 1: %v")
		waitCondition(t, 10*time.Second, "error 1 persisted visible assistant prose", func() bool {
			msgs, _ := store.ListMessages("alpha", 20)
			var sawAssistant, sawErr bool
			for _, m := range msgs {
				if m.Role == "assistant" && m.Text == "Visible progress before backend failure" {
					sawAssistant = true
				}
				if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, "synthetic fatal error") {
					sawErr = true
				}
			}
			return sawAssistant && sawErr
		})

		tbMustf(t, tbDrop1(h.SendAsyncWithReceipt("alpha", "run 2", SendOptions{Source: "web"})), "send 2: %v")
		waitCondition(t, 10*time.Second, "error 2 completed", func() bool {
			msgs, _ := store.ListMessages("alpha", 20)
			for _, m := range msgs {
				if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, "synthetic fatal error 2") {
					return true
				}
			}
			return false
		})
		msgs, _ := store.ListMessages("alpha", 20)
		for _, m := range msgs {
			tbFailIf(t, m.Role == "assistant" && strings.Contains(m.Text, "NO_REPLY"), "NO_REPLY must never be promoted to assistant: %+v", m)
		}
	})
}

func TestSteerAttachmentMaterializationBotAndTask(t *testing.T) {
	t.Parallel()
	t.Run("bot_steer", func(t *testing.T) {
		release, started := make(chan struct{}), make(chan struct{}, 2)
		var (
			mu          sync.Mutex
			gotROPaths  []string
			gotSteerReq harness.SteerRequest
			gotSteerSet bool
		)
		th := &steerTestHarness{
			kind:          "steerattbot",
			supportsSteer: true,
			customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				gotROPaths = append([]string(nil), opts.ReadOnlyPaths...)
				mu.Unlock()
				select {
				case started <- struct{}{}:
				default:
				}
				for {
					select {
					case req := <-opts.SteerCh:
						mu.Lock()
						gotSteerReq = req
						gotSteerSet = true
						mu.Unlock()
						if req.ResultCh != nil {
							req.ResultCh <- nil
						}
					case <-release:
						return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_steer_att_bot", Text: "done"}, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
			},
		}
		h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
		att, err := h.SaveInboundAttachment("alpha", "pasted-steer.md", []byte("# Steer\nDetails\n"))
		tbMust(t, err)
		rawMediaPath := filepath.Join(h.MediaDir(), att.Media.ID)

		r1, err := h.SendAsyncWithReceipt("alpha", "initial turn", SendOptions{Source: "web"})
		tbFailIf(t, err != nil || r1.AppliedMode != AppliedDeliveryStarted, "r1=%+v err=%v", r1, err)
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for bot turn start")
		}

		rSteer, err := h.SendAsyncWithReceipt("alpha", "", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer, MediaIDs: []string{att.Media.ID}})
		tbFailIf(t, err != nil || rSteer.AppliedMode != AppliedDeliverySteered, "steer receipt=%+v err=%v", rSteer, err)
		close(release)

		waitCondition(t, 3*time.Second, "bot steer received", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return gotSteerSet
		})
		mu.Lock()
		roPaths := append([]string(nil), gotROPaths...)
		sReq := gotSteerReq
		mu.Unlock()
		tbFailIf(t, len(sReq.Attachments) != 1, "expected 1 steered attachment, got %+v", sReq.Attachments)
		matPath := sReq.Attachments[0].Path
		tbFailIf(t, matPath == "" || evalCleanPath(matPath) == evalCleanPath(rawMediaPath), "expected materialized path instead of raw mediaDir path: mat=%q raw=%q", matPath, rawMediaPath)
		tbFailIf(t, len(roPaths) != 1 || !isPathWithinDir(roPaths[0], matPath), "expected materialized steer path %q inside turn ReadOnlyPaths %v", matPath, roPaths)
		if info, err := os.Stat(matPath); err != nil || info.Mode().Perm()&0o222 != 0 {
			t.Fatalf("expected materialized steer attachment read-only, err=%v mode=%v", err, info.Mode().Perm())
		}
		tbFailIf(t, sReq.Prompt != harness.DefaultAttachmentOnlyPrompt, "expected attachment-only steer prompt %q, got %q", harness.DefaultAttachmentOnlyPrompt, sReq.Prompt)
	})

	t.Run("task_steer", func(t *testing.T) {
		release, started := make(chan struct{}), make(chan struct{}, 2)
		var (
			mu          sync.Mutex
			gotROPaths  []string
			gotSteerReq harness.SteerRequest
			gotSteerSet bool
		)
		th := &steerTestHarness{
			kind:          "steerattask",
			supportsSteer: true,
			customRun: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				gotROPaths = append([]string(nil), opts.ReadOnlyPaths...)
				mu.Unlock()
				select {
				case started <- struct{}{}:
				default:
				}
				for {
					select {
					case req := <-opts.SteerCh:
						mu.Lock()
						gotSteerReq = req
						gotSteerSet = true
						mu.Unlock()
						if req.ResultCh != nil {
							req.ResultCh <- nil
						}
					case <-release:
						return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_steer_att_task", Text: "done"}, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
			},
		}
		h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
		att, err := h.SaveInboundAttachment("alpha", "task-steer.txt", []byte("line 1\nline 2\n"))
		tbMust(t, err)
		rawMediaPath := filepath.Join(h.MediaDir(), att.Media.ID)

		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "alpha", Title: "Steer Att Task", Prompt: "initial task", Harness: th.Kind(), Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for task turn start")
		}

		_, steerRec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "read attached", TaskSendOptions{Mode: DeliveryModeSteer, MediaIDs: []string{att.Media.ID}})
		tbFailIf(t, err != nil || steerRec.AppliedMode != AppliedDeliverySteered, "task steer receipt=%+v err=%v", steerRec, err)
		close(release)

		waitCondition(t, 4*time.Second, "task completed after steer", func() bool {
			tNow, _ := h.GetTask(tk.ID)
			return tNow != nil && tNow.Status == state.TaskStatusCompleted
		})
		mu.Lock()
		roPaths := append([]string(nil), gotROPaths...)
		sReq := gotSteerReq
		seen := gotSteerSet
		mu.Unlock()
		tbFailIf(t, !seen || len(sReq.Attachments) != 1, "expected 1 steered task attachment, seen=%v atts=%+v", seen, sReq.Attachments)
		matPath := sReq.Attachments[0].Path
		tbFailIf(t, matPath == "" || evalCleanPath(matPath) == evalCleanPath(rawMediaPath), "expected materialized task steer path instead of raw mediaDir path: mat=%q raw=%q", matPath, rawMediaPath)
		tbFailIf(t, len(roPaths) != 1 || !isPathWithinDir(roPaths[0], matPath), "expected materialized task steer path %q inside turn ReadOnlyPaths %v", matPath, roPaths)
	})
}
