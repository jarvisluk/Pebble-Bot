package hub

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

type steerTestHarness struct {
	kind          string
	supportsSteer bool
	mu            sync.Mutex
	prompts       []string
	steered       []string
	startedCh     chan string
	releaseCh     chan struct{}
}

func (h *steerTestHarness) Kind() string                             { return h.kind }
func (h *steerTestHarness) Label() string                            { return h.kind }
func (h *steerTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *steerTestHarness) Close()                                   {}

func (h *steerTestHarness) SupportsSteer() bool { return h.supportsSteer }

func (h *steerTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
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
				if req.ResultCh != nil {
					req.ResultCh <- nil
				}
			case <-h.releaseCh:
				break waitLoop
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "rt_" + h.kind,
		Text:      "ok:" + opts.Prompt,
	}, nil
}

func newQueueSteerTestHub(t *testing.T, runner harness.Harness, defaultRunningMode string) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(runner)
	cfg := &config.HubConfig{
		ProjectRoot:            tmp,
		SharedDir:              filepath.Join(tmp, "_shared"),
		StateFile:              filepath.Join(tmp, "sessions.json"),
		DefaultHarness:         runner.Kind(),
		DefaultRunningSendMode: defaultRunningMode,
		Bots: []config.BotConfig{
			{
				ID:        "alpha",
				Name:      "Alpha",
				Workspace: filepath.Join(tmp, "alpha"),
				Harness:   runner.Kind(),
			},
		},
	}
	h := New(cfg, st, nil, reg)
	t.Cleanup(h.Close)
	return h, st
}

func TestBotMidTurnSteerAndSlashGuardrail(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	started := make(chan string, 8)
	th := &steerTestHarness{
		kind:          "steerfake",
		supportsSteer: true,
		startedCh:     started,
		releaseCh:     release,
	}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)

	receipt1, err := h.SendAsyncWithReceipt("alpha", "first turn", SendOptions{Source: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if receipt1.AppliedMode != AppliedDeliveryStarted {
		t.Fatalf("first send appliedMode=%q, want %q", receipt1.AppliedMode, AppliedDeliveryStarted)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first turn start")
	}

	statuses, _ := h.Status("alpha")
	if len(statuses) != 1 || !statuses[0].SupportsSteer || !statuses[0].Busy {
		t.Fatalf("unexpected bot status while busy: %+v", statuses)
	}

	steerReceipt, err := h.SendAsyncWithReceipt("alpha", "adjust direction", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	if err != nil {
		t.Fatal(err)
	}
	if steerReceipt.AppliedMode != AppliedDeliverySteered {
		t.Fatalf("steer appliedMode=%q, want %q", steerReceipt.AppliedMode, AppliedDeliverySteered)
	}

	slashReceipt, err := h.SendAsyncWithReceipt("alpha", "/status check", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	if err != nil {
		t.Fatal(err)
	}
	if slashReceipt.AppliedMode != AppliedDeliveryQueued {
		t.Fatalf("slash command with steer mode appliedMode=%q, want %q", slashReceipt.AppliedMode, AppliedDeliveryQueued)
	}

	close(release)
	waitCondition(t, 4*time.Second, "slash queued turn drained", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.prompts) == 2
	})

	th.mu.Lock()
	defer th.mu.Unlock()
	if len(th.steered) != 1 || th.steered[0] != "adjust direction" {
		t.Fatalf("steered prompts=%v, want [adjust direction]", th.steered)
	}
	if len(th.prompts) != 2 || th.prompts[1] != "/status check" {
		t.Fatalf("prompts=%v, want second prompt to be slash command", th.prompts)
	}
}

func TestBotQueueDegradePriorityStopHoldCRUDAndResume(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	started := make(chan string, 16)
	th := &steerTestHarness{
		kind:          "nosteerfake",
		supportsSteer: false,
		startedCh:     started,
		releaseCh:     release,
	}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeQueue)

	if _, err := h.SendAsyncWithReceipt("alpha", "turn-0", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn-0")
	}

	r1, err := h.SendAsyncWithReceipt("alpha", "normal-1", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	if err != nil || r1.AppliedMode != AppliedDeliveryQueued {
		t.Fatalf("r1=%+v err=%v", r1, err)
	}
	r2, err := h.SendAsyncWithReceipt("alpha", "normal-2", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue})
	if err != nil || r2.AppliedMode != AppliedDeliveryQueued {
		t.Fatalf("r2=%+v err=%v", r2, err)
	}
	rFront, err := h.SendAsyncWithReceipt("alpha", "urgent-front", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	if err != nil || rFront.AppliedMode != AppliedDeliveryQueuedFront {
		t.Fatalf("steer on non-steering harness should degrade to queued_front, got %+v err=%v", rFront, err)
	}

	if _, err := h.UpdateBotQueueItem("alpha", r1.QueueItemID, "normal-1-edited"); err != nil {
		t.Fatalf("UpdateBotQueueItem failed: %v", err)
	}
	if err := h.DeleteBotQueueItem("alpha", r2.QueueItemID); err != nil {
		t.Fatalf("DeleteBotQueueItem failed: %v", err)
	}

	statuses, _ := h.Status("alpha")
	if len(statuses[0].QueuedItems) != 2 {
		t.Fatalf("queuedItems=%+v, want 2 items", statuses[0].QueuedItems)
	}
	if statuses[0].QueuedItems[0].Text != "urgent-front" || statuses[0].QueuedItems[1].Text != "normal-1-edited" {
		t.Fatalf("unexpected queue order: %+v", statuses[0].QueuedItems)
	}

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
	if promptCountWhileHeld != 1 {
		t.Fatalf("held queue drained unexpectedly: prompts=%d", promptCountWhileHeld)
	}

	close(release)
	if err := h.ResumeBotQueue("alpha"); err != nil {
		t.Fatalf("ResumeBotQueue failed: %v", err)
	}
	waitCondition(t, 4*time.Second, "resumed queue drained in priority order", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.prompts) == 3
	})

	th.mu.Lock()
	defer th.mu.Unlock()
	if !strings.Contains(th.prompts[1], "urgent-front") || !strings.Contains(th.prompts[2], "normal-1-edited") {
		t.Fatalf("unexpected drained order: %v", th.prompts)
	}
}

func TestTaskMidTurnSteerAndQueueCRUD(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	started := make(chan string, 8)
	th := &steerTestHarness{
		kind:          "tasksteer",
		supportsSteer: true,
		startedCh:     started,
		releaseCh:     release,
	}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "alpha",
		Title:    "Steerable Task",
		Prompt:   "initial work",
		Harness:  th.Kind(),
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for task turn start")
	}

	_, steerRec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "pivot now", TaskSendOptions{Mode: DeliveryModeSteer})
	if err != nil {
		t.Fatal(err)
	}
	if steerRec.AppliedMode != AppliedDeliverySteered {
		t.Fatalf("task steer appliedMode=%q, want %q", steerRec.AppliedMode, AppliedDeliverySteered)
	}

	_, qRec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "after turn", TaskSendOptions{Mode: DeliveryModeQueue})
	if err != nil {
		t.Fatal(err)
	}
	if qRec.AppliedMode != AppliedDeliveryQueued || qRec.QueueItemID == 0 {
		t.Fatalf("task queue receipt=%+v", qRec)
	}

	if _, item, err := h.UpdateTaskQueueItem(tk.ID, qRec.QueueItemID, "after turn edited"); err != nil || item.Text != "after turn edited" {
		t.Fatalf("UpdateTaskQueueItem item=%+v err=%v", item, err)
	}

	gotTask, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !gotTask.SupportsSteer || gotTask.Queued != 1 || len(gotTask.QueuedItems) != 1 || gotTask.QueuedItems[0].Text != "after turn edited" {
		t.Fatalf("unexpected task queue state: %+v", gotTask)
	}

	close(release)
	waitCondition(t, 4*time.Second, "task finished with queued follow-up", func() bool {
		tNow, _ := h.GetTask(tk.ID)
		return tNow.Status == state.TaskStatusCompleted
	})

	th.mu.Lock()
	defer th.mu.Unlock()
	if len(th.steered) != 1 || th.steered[0] != "pivot now" {
		t.Fatalf("task steered=%v, want [pivot now]", th.steered)
	}
	if len(th.prompts) < 2 || !strings.Contains(th.prompts[1], "after turn edited") {
		t.Fatalf("expected second task turn with edited queued message, got %v", th.prompts)
	}
}

func TestTaskDeliveryWakeCoalescesBurst(t *testing.T) {
	t.Parallel()
	th := &steerTestHarness{
		kind:          "wakeburst",
		supportsSteer: false,
	}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	h.setTaskWakeCoalesceWindow(120 * time.Millisecond)

	t1 := state.BotTask{ID: "tsk_1", BotID: "alpha", Title: "Sub 1", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}
	t2 := state.BotTask{ID: "tsk_2", BotID: "alpha", Title: "Sub 2", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}
	t3 := state.BotTask{ID: "tsk_3", BotID: "alpha", Title: "Sub 3", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}

	h.enqueueTaskWakeCoalesced(t1, "done-1", 1)
	h.enqueueTaskWakeCoalesced(t2, "done-2", 1)
	h.enqueueTaskWakeCoalesced(t3, "done-3", 1)

	waitCondition(t, 4*time.Second, "coalesced wake delivered", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.prompts) >= 1
	})
	time.Sleep(180 * time.Millisecond)

	th.mu.Lock()
	defer th.mu.Unlock()
	if len(th.prompts) != 1 {
		t.Fatalf("expected 3 rapid task wakes to coalesce into 1 turn, got %d turns: %v", len(th.prompts), th.prompts)
	}
	for _, want := range []string{"done-1", "done-2", "done-3"} {
		if !strings.Contains(th.prompts[0], want) {
			t.Fatalf("coalesced wake prompt missing %q: %s", want, th.prompts[0])
		}
	}
}

func TestParseRippleMentionsIgnoresMarkdownCodeSpans(t *testing.T) {
	t.Parallel()
	body := strings.Join([]string{
		"@verifier ready for review; waiting on `@unread-badge` and `@notif-reply`.",
		"Also removed `@ScaledMetric` in SwiftUI:",
		"```swift",
		"@MainActor @coordinator @all",
		"```",
		"Ping @coordinator once verified.",
	}, "\n")
	got := parseRippleMentions(body, nil)
	if len(got) != 2 || got[0] != "verifier" || got[1] != "coordinator" {
		t.Fatalf("parseRippleMentions = %v, want [verifier coordinator]", got)
	}
}

func TestRippleBoardSteerAndCollapsedQueueHydration(t *testing.T) {
	t.Parallel()
	started := make(chan string, 2)
	release := make(chan struct{})
	th := &steerTestHarness{
		kind:          "ripplesteer",
		supportsSteer: true,
		startedCh:     started,
		releaseCh:     release,
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)

	r, err := h.CreateRipple(context.Background(), RippleCreateRequest{
		BotID: "alpha",
		Title: "Steer Board",
		Goal:  "Verify board steer",
	})
	if err != nil {
		t.Fatalf("StartRipple: %v", err)
	}
	members, err := h.AddRippleMembers(context.Background(), r.ID, RippleAddMembersRequest{
		Alias: "worker",
		Role:  state.TaskRoleWorker,
		Brief: "do work",
	})
	if err != nil || len(members) != 1 {
		t.Fatalf("AddRippleMembers: %v %+v", err, members)
	}
	member := members[0]

	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for ripple member to start")
	}

	post, err := h.PostRippleBoard(context.Background(), r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorID:    "coordinator",
		AuthorAlias: "coordinator",
		Body:        "@worker stop and adjust scope immediately",
	})
	if err != nil {
		t.Fatalf("PostRippleBoard: %v", err)
	}

	waitCondition(t, 4*time.Second, "board update steered into running worker", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.steered) >= 1
	})

	th.mu.Lock()
	steeredCopy := append([]string(nil), th.steered...)
	th.mu.Unlock()
	if !strings.Contains(steeredCopy[0], "stop and adjust scope immediately") {
		t.Fatalf("expected board digest in steered prompt, got %q", steeredCopy[0])
	}
	gotTask, err := h.GetTask(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.Queued != 0 {
		t.Fatalf("expected steered board update not queued, got queued=%d items=%+v", gotTask.Queued, gotTask.QueuedItems)
	}
	if gotTask.LastReadSeq < post.Seq {
		t.Fatalf("expected LastReadSeq >= %d after board steer, got %d", post.Seq, gotTask.LastReadSeq)
	}

	close(release)
	waitCondition(t, 4*time.Second, "worker settled", func() bool {
		tNow, _ := h.GetTask(member.ID)
		return tNow.Status == state.TaskStatusWaiting || tNow.Status == state.TaskStatusCompleted
	})

	postsBefore, _ := store.ListRipplePosts(r.ID, state.RipplePostFilter{})
	h.maybeAutoPostRippleWorkerOutput(member, "NO_REPLY", time.Now().UTC(), post.Seq)
	postsAfter, _ := store.ListRipplePosts(r.ID, state.RipplePostFilter{})
	if len(postsAfter) != len(postsBefore) {
		t.Fatalf("NO_REPLY must not auto-post to ripple board: before=%d after=%d", len(postsBefore), len(postsAfter))
	}

	for _, seq := range []int64{8, 9, 14} {
		if _, err := store.EnqueueAgentDelivery(state.AgentDelivery{
			TargetKind:  state.DeliveryTargetTask,
			TargetID:    member.ID,
			Source:      "ripple:" + r.ID,
			BoardSeq:    seq,
			PayloadJSON: "{}",
		}); err != nil {
			t.Fatal(err)
		}
	}
	collapsed, err := h.GetTask(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if collapsed.Queued != 1 || len(collapsed.QueuedItems) != 1 || collapsed.QueuedItems[0].Text != "Board update #8..#14 (3)" {
		t.Fatalf("expected collapsed ripple board queue item, got queued=%d items=%+v", collapsed.Queued, collapsed.QueuedItems)
	}
	if collapsed.QueuedItems[0].Kind != state.QueuedKindRipple || collapsed.QueuedItems[0].Editable {
		t.Fatalf("expected ripple queued item kind=ripple editable=false, got %+v", collapsed.QueuedItems[0])
	}
	if _, _, err := h.UpdateTaskQueueItem(member.ID, collapsed.QueuedItems[0].ID, "hacked"); !errors.Is(err, ErrQueueItemNotEditable) {
		t.Fatalf("expected ErrQueueItemNotEditable for ripple queue item, got %v", err)
	}
}

func TestQueueKindsEditGuardAndSteerBotReadStatus(t *testing.T) {
	t.Parallel()
	started := make(chan string, 2)
	release := make(chan struct{})
	th := &steerTestHarness{
		kind:          "readcheck",
		supportsSteer: true,
		startedCh:     started,
		releaseCh:     release,
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)

	if _, err := h.SendAsyncWithReceipt("alpha", "initial work", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("initial send: %v", err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial turn")
	}

	taskWakeRec, err := h.SendAsyncWithReceipt("alpha", "[Task completed: Clean queue UI (id=tsk_1, kind=worker)]\nDone.", SendOptions{
		Source: "task:tsk_1",
	})
	if err != nil {
		t.Fatalf("task wake enqueue: %v", err)
	}
	if taskWakeRec.AppliedMode != AppliedDeliveryQueued || taskWakeRec.QueueItemID == 0 {
		t.Fatalf("expected task wake queued, got %+v", taskWakeRec)
	}

	statuses, err := h.Status("alpha")
	if err != nil || len(statuses) != 1 || len(statuses[0].QueuedItems) != 1 {
		t.Fatalf("unexpected queued items: %+v err=%v", statuses, err)
	}
	qItem := statuses[0].QueuedItems[0]
	if qItem.Kind != state.QueuedKindTask || qItem.Editable {
		t.Fatalf("expected task item non-editable, got %+v", qItem)
	}
	if qItem.Text != "Clean queue UI" {
		t.Fatalf("expected cleaned task label, got %q", qItem.Text)
	}
	if _, err := h.UpdateBotQueueItem("alpha", qItem.ID, "tampered"); !errors.Is(err, ErrQueueItemNotEditable) {
		t.Fatalf("expected ErrQueueItemNotEditable, got %v", err)
	}

	steerRec, err := h.SendAsyncWithReceipt("alpha", "pivot right now", SendOptions{
		Source:       "web",
		DeliveryMode: DeliveryModeSteer,
	})
	if err != nil {
		t.Fatalf("steer send: %v", err)
	}
	if steerRec.AppliedMode != AppliedDeliverySteered || steerRec.MessageID == "" {
		t.Fatalf("expected steered receipt with messageId, got %+v", steerRec)
	}

	msgBefore, ok, err := store.GetMessageByUID(steerRec.MessageID)
	if err != nil || !ok {
		t.Fatalf("GetMessageByUID before read: ok=%v err=%v", ok, err)
	}
	if !msgBefore.Steered || msgBefore.BotReadAt != "" {
		t.Fatalf("expected steered=true botReadAt='', got %+v", msgBefore)
	}

	close(release)

	waitCondition(t, 4*time.Second, "steered message marked read after turn completes", func() bool {
		m, ok, _ := store.GetMessageByUID(steerRec.MessageID)
		return ok && m.Steered && m.BotReadAt != ""
	})
}

func TestSteerIntoInternalTurnPromotesReplyToAssistant(t *testing.T) {
	t.Parallel()
	started := make(chan string, 4)
	release := make(chan struct{})
	runner := &steerTestHarness{
		kind:          "fake-steer-internal",
		supportsSteer: true,
		startedCh:     started,
		releaseCh:     release,
	}

	h, store := newQueueSteerTestHub(t, runner, DeliveryModeSteer)

	if _, err := h.SendAsyncWithReceipt("alpha", "[Task failed: desktop task]", SendOptions{
		Source: "task:tsk_desktop_1",
	}); err != nil {
		t.Fatalf("internal wakeup send: %v", err)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for internal wakeup turn to start")
	}

	if _, err := h.SendOutboundMessage("alpha", "Earlier background progress update", nil); err != nil {
		t.Fatalf("SendOutboundMessage before steer: %v", err)
	}

	steerRec, err := h.SendAsyncWithReceipt("alpha", "Why did it stop again?", SendOptions{
		Source:       "mobile",
		DeliveryMode: DeliveryModeSteer,
	})
	if err != nil {
		t.Fatalf("user steer send: %v", err)
	}
	if steerRec.AppliedMode != AppliedDeliverySteered || steerRec.MessageID == "" {
		t.Fatalf("expected steered receipt, got %+v", steerRec)
	}

	statuses, err := h.Status("alpha")
	if err != nil || len(statuses) != 1 || statuses[0].LiveTurn == nil {
		t.Fatalf("expected live turn to be promoted after user steer, got %+v err=%v", statuses, err)
	}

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
	if err != nil || !ok || steeredMsg.BotReadAt == "" {
		t.Fatalf("expected steered user message to be marked read, got ok=%v err=%v msg=%+v", ok, err, steeredMsg)
	}
}

func TestNormalAndQueuedUserMessagesMarkedBotRead(t *testing.T) {
	t.Parallel()
	started := make(chan string, 4)
	release := make(chan struct{})
	runner := &steerTestHarness{
		kind:          "fake-normal-read",
		supportsSteer: false,
		startedCh:     started,
		releaseCh:     release,
	}

	h, store := newQueueSteerTestHub(t, runner, DeliveryModeQueue)

	rec1, err := h.SendAsyncWithReceipt("alpha", "hello normal", SendOptions{
		Source:       "web",
		DeliveryMode: DeliveryModeQueue,
	})
	if err != nil || rec1.MessageID == "" {
		t.Fatalf("first send failed: rec=%+v err=%v", rec1, err)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 start")
	}

	m1Before, ok, err := store.GetMessageByUID(rec1.MessageID)
	if err != nil || !ok || m1Before.Steered || m1Before.BotReadAt != "" {
		t.Fatalf("expected normal user message unread before bot output, got ok=%v err=%v msg=%+v", ok, err, m1Before)
	}

	rec2, err := h.SendAsyncWithReceipt("alpha", "hello queued", SendOptions{
		Source:       "web",
		DeliveryMode: DeliveryModeQueue,
	})
	if err != nil || rec2.AppliedMode != AppliedDeliveryQueued {
		t.Fatalf("second queued send failed: rec=%+v err=%v", rec2, err)
	}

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
	release := make(chan struct{})
	started := make(chan string, 8)
	th := &steerTestHarness{
		kind:          "desksteer",
		supportsSteer: true,
		startedCh:     started,
		releaseCh:     release,
	}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:          "alpha",
		Kind:           state.TaskKindDesktop,
		Title:          "Gemini: Connect MCP",
		Prompt:         "Connect Gemini Workspace MCP in desktop app",
		Harness:        th.Kind(),
		PermissionMode: config.PermissionModeAuto,
		MCPRole:        "computer_use",
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for desktop task turn start")
	}

	runningSnap, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !runningSnap.SupportsSteer {
		t.Fatalf("expected running desktop task SupportsSteer=true, got %+v", runningSnap)
	}

	_, steerRec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "look at the top right button", TaskSendOptions{Mode: DeliveryModeSteer})
	if err != nil {
		t.Fatalf("desktop task steer failed: %v", err)
	}
	if steerRec.AppliedMode != AppliedDeliverySteered {
		t.Fatalf("desktop task steer appliedMode=%q, want %q", steerRec.AppliedMode, AppliedDeliverySteered)
	}

	_, qRec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "verify connection status", TaskSendOptions{Mode: DeliveryModeQueue})
	if err != nil {
		t.Fatalf("desktop task queue failed: %v", err)
	}
	if qRec.AppliedMode != AppliedDeliveryQueued || qRec.QueueItemID == 0 {
		t.Fatalf("desktop task queue receipt=%+v", qRec)
	}

	queuedSnap, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if queuedSnap.Queued != 1 || len(queuedSnap.QueuedItems) != 1 || queuedSnap.QueuedItems[0].Text != "verify connection status" {
		t.Fatalf("expected hydrated desktop queue state, got %+v", queuedSnap)
	}

	close(release)
	waitCondition(t, 4*time.Second, "desktop task completed after queued follow-up", func() bool {
		tNow, _ := h.GetTask(tk.ID)
		return tNow.Status == state.TaskStatusCompleted
	})

	th.mu.Lock()
	steeredCopy := append([]string(nil), th.steered...)
	promptsCopy := append([]string(nil), th.prompts...)
	th.mu.Unlock()

	if len(steeredCopy) != 1 || steeredCopy[0] != "look at the top right button" {
		t.Fatalf("desktop steered=%v, want [look at the top right button]", steeredCopy)
	}
	if len(promptsCopy) < 2 {
		t.Fatalf("expected 2 desktop turns, got %d: %v", len(promptsCopy), promptsCopy)
	}
	if !strings.Contains(promptsCopy[1], "Connect Gemini Workspace MCP in desktop app") ||
		!strings.Contains(promptsCopy[1], "verify connection status") {
		t.Fatalf("expected desktop follow-up prompt to include original goal and user instruction, got %q", promptsCopy[1])
	}

	finishedSnap, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finishedSnap.SupportsSteer {
		t.Fatalf("expected finished desktop task SupportsSteer=false")
	}
	if _, err := h.SendToTask(context.Background(), tk.ID, "after finish"); err == nil {
		t.Fatal("expected SendToTask on finished desktop task to be rejected")
	}
}

func TestDesktopTaskFailedClearsQueuedDeliveries(t *testing.T) {
	t.Parallel()
	turnStarted := make(chan struct{})
	releaseTurn := make(chan struct{})
	th := &taskTestHarness{
		kind: "deskfail",
		fn: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(turnStarted)
			<-releaseTurn
			return nil, errors.New("synthetic desktop failure")
		},
	}
	h, store := newTaskTestHub(t, th, nil)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:          "ops",
		Kind:           state.TaskKindDesktop,
		Title:          "Failing Desktop",
		Prompt:         "click button",
		Harness:        th.Kind(),
		PermissionMode: config.PermissionModeAuto,
		MCPRole:        "computer_use",
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-turnStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for desktop turn start")
	}

	if _, err := h.SendToTaskWithOptions(context.Background(), tk.ID, "queued hint", TaskSendOptions{Mode: DeliveryModeQueue}); err != nil {
		t.Fatalf("SendToTask queue on running desktop: %v", err)
	}
	close(releaseTurn)

	waitCondition(t, 4*time.Second, "desktop task failed", func() bool {
		tNow, _ := h.GetTask(tk.ID)
		return tNow.Status == state.TaskStatusFailed
	})

	pending, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected failed desktop task pending deliveries cleared, got %d", len(pending))
	}
}

func TestFastStartBotNeverEmitsQueuedStatus(t *testing.T) {
	t.Parallel()
	started := make(chan string, 4)
	release := make(chan struct{})
	runner := &steerTestHarness{
		kind:          "fake-faststart-no-flicker",
		supportsSteer: false,
		startedCh:     started,
		releaseCh:     release,
	}

	h, _ := newQueueSteerTestHub(t, runner, DeliveryModeQueue)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	rec, err := h.SendAsyncWithReceipt("alpha", "hello fast start", SendOptions{
		Source:       "web",
		DeliveryMode: DeliveryModeQueue,
	})
	if err != nil {
		t.Fatalf("fastStart send failed: %v", err)
	}
	if rec.AppliedMode != AppliedDeliveryStarted || rec.MessageID == "" {
		t.Fatalf("expected AppliedDeliveryStarted with messageId, got %+v", rec)
	}

	statuses, err := h.Status("alpha")
	if err != nil || len(statuses) != 1 {
		t.Fatalf("status failed: %v %+v", err, statuses)
	}
	if statuses[0].Queued != 0 || len(statuses[0].QueuedItems) != 0 {
		t.Fatalf("fastStart message leaked into immediate Status: queued=%d items=%+v", statuses[0].Queued, statuses[0].QueuedItems)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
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
			if st.Queued != 0 || len(st.QueuedItems) != 0 {
				t.Fatalf("fastStart emitted false queued bot_status: queued=%d items=%+v", st.Queued, st.QueuedItems)
			}
		}
	}

	rec2, err := h.SendAsyncWithReceipt("alpha", "second queued while busy", SendOptions{
		Source:       "web",
		DeliveryMode: DeliveryModeQueue,
	})
	if err != nil || rec2.AppliedMode != AppliedDeliveryQueued {
		t.Fatalf("expected queued second message while busy, got rec=%+v err=%v", rec2, err)
	}
	statuses, err = h.Status("alpha")
	if err != nil || len(statuses) != 1 || statuses[0].Queued != 1 || len(statuses[0].QueuedItems) != 1 {
		t.Fatalf("expected 1 real queued item while busy, got %+v err=%v", statuses, err)
	}

	close(release)
}

func TestIdleWorkerTaskFollowUpNeverEmitsQueuedItem(t *testing.T) {
	t.Parallel()
	turn2Started := make(chan struct{})
	releaseTurn2 := make(chan struct{})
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

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:          "ops",
		Kind:           state.TaskKindWorker,
		Title:          "Follow-up worker",
		Prompt:         "initial task",
		Harness:        th.Kind(),
		PermissionMode: config.PermissionModeAuto,
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "initial worker task completed", func() bool {
		cur, _ := h.GetTask(tk.ID)
		return cur != nil && cur.Status == state.TaskStatusCompleted
	})

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	updated, rec, err := h.SendToTaskWithReceipt(context.Background(), tk.ID, "follow-up message", TaskSendOptions{
		Mode: DeliveryModeQueue,
	})
	if err != nil {
		t.Fatalf("SendToTaskWithReceipt failed: %v", err)
	}
	if rec.AppliedMode != AppliedDeliveryStarted {
		t.Fatalf("expected AppliedDeliveryStarted, got %+v", rec)
	}
	if updated.Queued != 0 || len(updated.QueuedItems) != 0 {
		t.Fatalf("idle worker follow-up leaked into QueuedItems: queued=%d items=%+v", updated.Queued, updated.QueuedItems)
	}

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
					if ut.Queued != 0 || len(ut.QueuedItems) != 0 {
						t.Fatalf("idle worker follow-up emitted false queued task_updated: queued=%d items=%+v", ut.Queued, ut.QueuedItems)
					}
				}
			}
		default:
			goto doneDrain
		}
	}
doneDrain:
	if !sawTaskEvent {
		t.Fatal("expected immediate task_event broadcast for idle worker follow-up message")
	}
	close(releaseTurn2)
}
