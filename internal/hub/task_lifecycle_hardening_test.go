package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeliverTaskResultStageCardDedupEmptyDeliveryAndBotReplyFallback(t *testing.T) {
	t.Parallel()
	var wakeMu sync.Mutex
	var wakePrompts []string
	th := &taskTestHarness{
		kind: "dedupfallback",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeMu.Lock()
				wakePrompts = append(wakePrompts, opts.Prompt)
				wakeMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "ack"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_task", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: th.Kind()},
			{ID: "peer", Name: "Peer", Workspace: filepath.Join(tmp, "workspaces", "peer"), Harness: th.Kind()},
		}
	})
	h.setTaskWakeCoalesceWindow(-1)

	// 1. Worker with receipt delivery in failed state wakes the main bot (no
	// silent invisible failure and no duplicate raw English bubble), while
	// cancelled worker with stage card skips duplicate bubble.
	h.deliverTaskResult(state.BotTask{
		ID: "tsk_w_fail", BotID: "ops", Kind: state.TaskKindWorker, Title: "Worker Fail",
		Status: state.TaskStatusFailed, Delivery: state.TaskDeliveryReceipt, Error: "boom",
	}, 0)
	h.deliverTaskResult(state.BotTask{
		ID: "tsk_w_cancel", BotID: "ops", Kind: state.TaskKindWorker, Title: "Worker Cancel",
		Status: state.TaskStatusCancelled, Delivery: state.TaskDeliveryReceipt, Error: "stopped",
	}, 0)

	// 2. Routine (no stage card) in failed/cancelled terminal state emits Role:"system", From:"error".
	h.deliverTaskResult(state.BotTask{
		ID: "tsk_r_fail", BotID: "ops", Kind: state.TaskKindRoutine, Title: "Routine Fail",
		Status: state.TaskStatusFailed, Delivery: "", Error: "timeout",
	}, 0)

	// 3. Worker with empty Delivery defaults to wake instead of silent no-op.
	h.deliverTaskResult(state.BotTask{
		ID: "tsk_empty_deliv", BotID: "ops", Kind: state.TaskKindWorker, Title: "Empty Delivery Worker",
		Status: state.TaskStatusCompleted, Delivery: "", Output: "finished work",
	}, 0)

	waitForHubCondition(t, 10*time.Second, func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		var sawFail, sawEmpty bool
		for _, p := range wakePrompts {
			if strings.Contains(p, "Worker Fail") {
				sawFail = true
			}
			if strings.Contains(p, "Empty Delivery Worker") {
				sawEmpty = true
			}
		}
		return sawFail && sawEmpty
	}, "failed receipt worker and empty delivery worker both wake main bot")

	msgs, err := h.Messages("ops", 50)
	tbMust(t, err)
	foundRoutineErr := false
	for _, m := range msgs {
		if m.Role == "system" && m.From == "error" && m.Stage != nil && (m.Stage.TaskID == "tsk_w_fail" || m.Stage.TaskID == "tsk_w_cancel") {
			t.Fatalf("worker with stage card must not emit duplicate failed/cancelled bubble: %+v", m)
		}
		if m.Role == "system" && m.From == "error" && m.Text == "Task failed: timeout" && m.Stage != nil && m.Stage.TaskID == "tsk_r_fail" {
			foundRoutineErr = true
		}
	}
	if !foundRoutineErr {
		t.Fatalf("expected system/error fallback card for routine without stage card, got: %+v", msgs)
	}

	// 4. deliverTaskBotReply empty output fallbacks for failed and completed tasks.
	tkFail, err := h.Store().CreateBotTask(state.BotTask{
		BotID: "peer", Kind: state.TaskKindWorker, Title: "Peer Fail", Prompt: "p",
		Status: state.TaskStatusFailed, ReplyToBotID: "ops", ReplyDelivery: state.TaskReplyDeliveryRecord,
	})
	tbMust(t, err)
	h.deliverTaskBotReply(tkFail, 0)

	tkEmptyDone, err := h.Store().CreateBotTask(state.BotTask{
		BotID: "peer", Kind: state.TaskKindWorker, Title: "Peer Empty", Prompt: "p",
		Status: state.TaskStatusCompleted, ReplyToBotID: "ops", ReplyDelivery: state.TaskReplyDeliveryRecord,
	})
	tbMust(t, err)
	h.deliverTaskBotReply(tkEmptyDone, 0)

	opsMsgs, err := h.Messages("ops", 50)
	tbMust(t, err)
	var sawFailReply, sawEmptyReply bool
	for _, m := range opsMsgs {
		if m.Role == "bot_in" && m.From == "bot:peer" && m.Text == "Task failed" {
			sawFailReply = true
		}
		if m.Role == "bot_in" && m.From == "bot:peer" && m.Text == "(no output)" {
			sawEmptyReply = true
		}
	}
	if !sawFailReply || !sawEmptyReply {
		t.Fatalf("expected empty-output fallbacks in deliverTaskBotReply (fail=%v empty=%v), msgs=%+v", sawFailReply, sawEmptyReply, opsMsgs)
	}
}

func TestFlushTaskWakeEntriesPrecisionDeleteAndFailureRetention(t *testing.T) {
	t.Parallel()
	var failFirst atomic.Bool
	failFirst.Store(true)
	inSend := make(chan struct{}, 1)
	releaseSend := make(chan struct{})
	var sendCalls atomic.Int32

	th := &taskTestHarness{
		kind: "wakeflushprec",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := sendCalls.Add(1)
			if n == 1 {
				select {
				case inSend <- struct{}{}:
				default:
				}
				<-releaseSend
			}
			if failFirst.Load() {
				return nil, errors.New("transient send failure")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)

	// Seed two pending wakes: t1 (flushed now) and t_sibling (arrives concurrently).
	tbMust(t, store.UpsertPendingTaskWake(state.PendingTaskWakeRow{BotID: "ops", TaskID: "t1", Summary: "wake-1", Hop: 1}))
	h.flushTaskWakeEntries("ops", []pendingTaskWakeEntry{{taskID: "t1", summary: "wake-1", hop: 1}})

	select {
	case <-inSend:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first flush Send to enter harness")
	}

	// Sibling arrives while t1's Send is in flight.
	tbMust(t, store.UpsertPendingTaskWake(state.PendingTaskWakeRow{BotID: "ops", TaskID: "t_sibling", Summary: "wake-sib", Hop: 1}))
	close(releaseSend)

	// First Send fails -> BOTH t1 and t_sibling must remain in pending_task_wakes!
	waitForHubCondition(t, 3*time.Second, func() bool {
		return h.taskCountForTest() == 0
	}, "first failed flush goroutine exits")

	rows, err := store.ListAllPendingTaskWakes()
	tbMust(t, err)
	if len(rows) != 2 {
		t.Fatalf("failed Send must retain pending_task_wakes rows (plus sibling), got %+v", rows)
	}

	// Now allow Send to succeed and flush ONLY t1 -> t1 is deleted, t_sibling stays!
	failFirst.Store(false)
	h.flushTaskWakeEntries("ops", []pendingTaskWakeEntry{{taskID: "t1", summary: "wake-1", hop: 1}})

	waitForHubCondition(t, 3*time.Second, func() bool {
		r, rerr := store.ListAllPendingTaskWakes()
		return rerr == nil && len(r) == 1 && r[0].TaskID == "t_sibling"
	}, "successful flush deletes only flushed taskIDs and preserves sibling")
}

func (h *Hub) taskCountForTest() int {
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	count := 0
	for _, st := range h.tasks {
		if st != nil && st.run != nil {
			count++
		}
	}
	return count
}

func TestDeliverTaskResultDefersBusyCheckUntilCoalesceWindow(t *testing.T) {
	t.Parallel()
	mainStarted := make(chan struct{}, 1)
	mainRelease := make(chan struct{})
	wakeCh := make(chan string, 2)

	th := &taskTestHarness{
		kind: "deferbusy",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_w", Text: "fast worker result"}, nil
			}
			if opts.Prompt == "main-turn" {
				select {
				case mainStarted <- struct{}{}:
				default:
				}
				select {
				case <-mainRelease:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_m", Text: "main finished"}, nil
			}
			wakeCh <- opts.Prompt
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_m", Text: "coordinator synthesized"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	h.setTaskWakeCoalesceWindow(800 * time.Millisecond)

	mainDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "ops", "main-turn", SendOptions{Source: "web"})
		mainDone <- err
	}()
	select {
	case <-mainStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main turn")
	}

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "Fast Worker",
		Prompt: "do fast work", Delivery: state.TaskDeliveryWake,
	})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))

	// Main turn finishes quickly (well before the 180ms coalesce window expires).
	close(mainRelease)
	tbMust(t, <-mainDone)

	select {
	case wp := <-wakeCh:
		if strings.Contains(wp, "already surfaced directly to the user") {
			t.Fatalf("fast worker should NOT have surfaced direct bubble when main turn finished before coalesce window, got:\n%s", wp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coordinator wake")
	}

	msgs, err := store.ListMessages("ops", 50)
	tbMust(t, err)
	for _, m := range msgs {
		if m.Role == "assistant" && m.From == "task:Fast Worker" {
			t.Fatalf("unexpected direct receipt bubble when main bot became idle before coalesce window: %+v", m)
		}
	}
}

func TestDrainPersistsPendingTaskWakeAndRecoversFailedCancelled(t *testing.T) {
	t.Parallel()
	wakeCh := make(chan string, 4)
	th := &taskTestHarness{
		kind: "drainwake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeCh <- opts.Prompt
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	h.setTaskWakeCoalesceWindow(10 * time.Millisecond)

	h.BeginDrain("restart")
	h.deliverTaskResult(state.BotTask{
		ID: "tsk_drain_fail", BotID: "ops", Kind: state.TaskKindWorker, Title: "Drain Fail",
		Status: state.TaskStatusFailed, Delivery: state.TaskDeliveryWake, Error: "disk full",
	}, 0)
	h.deliverTaskResult(state.BotTask{
		ID: "tsk_drain_cancel", BotID: "ops", Kind: state.TaskKindWorker, Title: "Drain Cancel",
		Status: state.TaskStatusCancelled, Delivery: state.TaskDeliveryWake, Error: "user cancelled",
	}, 0)

	// Both must be persisted in pending_task_wakes, and NO in-memory timer should be scheduled.
	rows, err := store.ListAllPendingTaskWakes()
	tbMust(t, err)
	if len(rows) != 2 {
		t.Fatalf("expected 2 pending_task_wakes during drain, got %+v", rows)
	}
	if reg := h.taskWakeReg(false); reg != nil {
		reg.mu.Lock()
		nPending := len(reg.pending)
		reg.mu.Unlock()
		if nPending != 0 {
			t.Fatalf("expected 0 in-memory coalesce timers during drain, got %d", nPending)
		}
	}

	// After drain ends (simulating restart), recoverPendingTaskWakes delivers both and clears DB.
	h.EndDrain()
	h.recoverPendingTaskWakes()

	select {
	case wp := <-wakeCh:
		if !strings.Contains(wp, "Drain Fail") || !strings.Contains(wp, "Drain Cancel") {
			t.Fatalf("expected recovered wake to contain both failed and cancelled tasks, got:\n%s", wp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovered pending task wakes")
	}

	waitForHubCondition(t, 3*time.Second, func() bool {
		r, rerr := store.ListAllPendingTaskWakes()
		return rerr == nil && len(r) == 0
	}, "pending_task_wakes cleared after recovery delivery")
}

func TestSpawnTaskCancelDuringIsolationSuppressesEarlyDelivery(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("hello\n")})
	var wakeCount atomic.Int32
	th := &taskTestHarness{
		kind: "isocancel",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeCount.Add(1)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots = []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: repo, Harness: th.Kind()}}
	})
	h.setTaskWakeCoalesceWindow(-1)

	markerFile := filepath.Join(t.TempDir(), "setup-started")
	spawnDone := make(chan error, 1)
	go func() {
		_, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:     "ops",
			Title:     "Iso Cancel Wake",
			Prompt:    "cancel-during-iso",
			Isolation: state.TaskIsolationWorktree,
			SetupCmd:  fmt.Sprintf("touch %q && sleep 0.3", markerFile),
			Delivery:  state.TaskDeliveryWake,
		})
		spawnDone <- err
	}()

	waitForHubCondition(t, 5*time.Second, func() bool {
		_, err := os.Stat(markerFile)
		return err == nil
	}, "setup_cmd started")

	var tid string
	tasks, _ := store.ListBotTasks("ops", state.TaskListFilter{Limit: 10})
	for _, tk := range tasks {
		if tk.Prompt == "cancel-during-iso" {
			tid = tk.ID
			break
		}
	}
	tbFailNowIf(t, tid == "", "expected in-flight task in store")

	_, err := h.CancelTask(tid)
	tbMust(t, err)

	select {
	case spawnErr := <-spawnDone:
		if !errors.Is(spawnErr, context.Canceled) {
			t.Fatalf("expected context.Canceled from SpawnTask cancelled during isolation, got %v", spawnErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SpawnTask to return")
	}

	// Must NOT have emitted a stage card, direct receipt, or coordinator wake!
	if wakeCount.Load() != 0 {
		t.Fatalf("expected 0 coordinator wakes when cancelled before start, got %d", wakeCount.Load())
	}
	msgs, err := store.ListMessages("ops", 20)
	tbMust(t, err)
	for _, m := range msgs {
		if m.Stage != nil && m.Stage.TaskID == tid {
			t.Fatalf("task cancelled before start must not leave stage card or receipt bubble: %+v", m)
		}
	}
}

func TestRemoteTaskStripsEnvSetupAndOrphanSettlesViaOutcomeAndRipple(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "remstrip",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{
				ID:             "ops",
				Name:           "Ops",
				Workspace:      filepath.Join(tmp, "workspaces", "ops"),
				Harness:        th.Kind(),
				PermissionMode: config.PermissionModeAuto,
				Env:            map[string]string{"LOCAL_SECRET": "topsecret"},
				SetupCommand:   "echo local-only-setup",
			},
			{
				ID:        "caller",
				Name:      "Caller",
				Workspace: filepath.Join(tmp, "workspaces", "caller"),
				Harness:   th.Kind(),
			},
		}
	})

	// 1. Verify executeRemoteBotTaskTurn strips remoteBot.Workspace, Env, and SetupCommand on the wire.
	srv := startTestNodeWSServer(t, h, nil)
	conn, cleanup := dialFakeHubNodeWS(t, srv.URL, "fake-remote-strip")
	defer cleanup()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("fake-remote-strip")
		return ok && info.Connected && info.Transport == "ws"
	}, "fake-remote-strip connected")

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "check strip",
		DeviceID: "fake-remote-strip",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	frame := readFakeNodeFrame(t, conn)
	tbFailIf(t, frame.Type != node.FrameAgentStart, "expected FrameAgentStart, got %+v", frame)
	var startReq node.AgentStartRequest
	tbMust(t, json.Unmarshal(frame.Payload, &startReq))
	if _, leaked := startReq.ExtraEnv["LOCAL_SECRET"]; leaked {
		t.Fatalf("remote task must not leak local bot Env onto wire ExtraEnv: %+v", startReq.ExtraEnv)
	}
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID: tk.ID, DispatchSeq: startReq.DispatchSeq, Type: node.AgentEventDone, Text: "remote ok",
	})
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))

	// 2. Verify settleOrphanedRemoteTask routes via deliverTaskOutcomeOnce (delivering ReplyToBotID)
	//    and notifies Ripple when RippleID != "".
	rip, err := store.CreateRipple(state.Ripple{
		BotID: "ops", Title: "Remote Ripple", Goal: "test", Status: state.RippleStatusActive,
	})
	tbMust(t, err)
	orphan, err := store.CreateBotTask(state.BotTask{
		BotID:         "ops",
		Kind:          state.TaskKindWorker,
		Title:         "Orphan Worker",
		Prompt:        "work",
		Status:        state.TaskStatusRunning,
		DeviceID:      "fake-remote-strip",
		RippleID:      rip.ID,
		Alias:         "worker1",
		Delivery:      state.TaskDeliverySilent,
		ReplyToBotID:  "caller",
		ReplyDelivery: state.TaskReplyDeliveryRecord,
	})
	tbMust(t, err)

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	h.settleOrphanedRemoteTask(orphan.ID, "remote device offline")

	// Verify ReplyToBotID received the error reply via deliverTaskOutcomeOnce.
	callerMsgs, err := store.ListMessages("caller", 20)
	tbMust(t, err)
	foundReply := false
	for _, m := range callerMsgs {
		if m.Role == "bot_in" && m.From == "bot:ops" && strings.Contains(m.Text, "remote device offline") {
			foundReply = true
		}
	}
	if !foundReply {
		t.Fatalf("expected settleOrphanedRemoteTask to deliver ReplyToBotID via deliverTaskOutcomeOnce, got %+v", callerMsgs)
	}

	// Verify ripple_updated broadcast and ripple board failure notification.
	sawRippleUpdated := false
drainEv:
	for {
		select {
		case ev := <-subCh:
			if ev.Type == "ripple_updated" {
				sawRippleUpdated = true
			}
		default:
			break drainEv
		}
	}
	if !sawRippleUpdated {
		t.Fatal("expected settleOrphanedRemoteTask to broadcast ripple_updated")
	}
	posts, err := store.ListRipplePosts(rip.ID, state.RipplePostFilter{})
	tbMust(t, err)
	foundFailurePost := false
	for _, p := range posts {
		if strings.Contains(p.Body, "remote device offline") {
			foundFailurePost = true
		}
	}
	if !foundFailurePost {
		t.Fatalf("expected settleOrphanedRemoteTask to post ripple worker failure notice, got %+v", posts)
	}
}
