package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func dialFakeHubNodeWS(t *testing.T, srvURL, nodeID string) (*websocket.Conn, func()) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srvURL, "http") + "/api/nodes/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial fake node ws: %v", err)
	}
	writeWSFrame := func(frameType string, payload any) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		b, err := json.Marshal(node.WSFrame{Type: frameType, Payload: raw})
		if err != nil {
			return err
		}
		return conn.Write(ctx, websocket.MessageText, b)
	}
	if err := writeWSFrame(node.FrameHello, node.WSHelloPayload{
		ID:          nodeID,
		Name:        nodeID,
		OS:          "darwin",
		Arch:        "arm64",
		Permissions: []string{node.PermAgent},
	}); err != nil {
		conn.CloseNow()
		t.Fatalf("write hello: %v", err)
	}
	_, data, err := conn.Read(ctx)
	if err != nil {
		conn.CloseNow()
		t.Fatalf("read hello_ack: %v", err)
	}
	var ack node.WSFrame
	if err := json.Unmarshal(data, &ack); err != nil || ack.Type != node.FrameHelloAck {
		conn.CloseNow()
		t.Fatalf("unexpected hello_ack: %s err=%v", string(data), err)
	}
	return conn, func() { conn.CloseNow() }
}

func writeFakeNodeFrame(t *testing.T, conn *websocket.Conn, frameType string, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	b, err := json.Marshal(node.WSFrame{Type: frameType, Payload: raw})
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatalf("write frame %s: %v", frameType, err)
	}
}

func readFakeNodeFrame(t *testing.T, conn *websocket.Conn) node.WSFrame {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		var f node.WSFrame
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatalf("unmarshal frame: %v", err)
		}
		if f.Type == node.FramePing {
			writeFakeNodeFrame(t, conn, node.FramePong, node.WSPingPayload{})
			continue
		}
		return f
	}
}

func TestRemoteTaskBridgeDropsStaleEventsAndAllowsLegacyZero(t *testing.T) {
	t.Parallel()
	bot := config.BotConfig{ID: "ops", Name: "Ops", Harness: "fake"}
	bridge := newRemoteTaskBridge("tsk-bridge-1", "node-1", bot, config.PermissionModeAuto, 1)

	// Advance turn context to dispatchSeq=2.
	bridge.setTurnContext(bot, config.PermissionModeAuto, 2)

	// Push stale events from dispatchSeq=1: ALL must be dropped without mutating state.
	for _, stale := range []node.AgentEvent{
		{TaskID: "tsk-bridge-1", DispatchSeq: 1, Type: node.AgentEventStatus, Status: "running"},
		{TaskID: "tsk-bridge-1", DispatchSeq: 1, Type: node.AgentEventChunk, Chunk: "stale-chunk"},
		{TaskID: "tsk-bridge-1", DispatchSeq: 1, Type: node.AgentEventToolUse, ToolName: "stale-tool"},
		{TaskID: "tsk-bridge-1", DispatchSeq: 1, Type: node.AgentEventDone, Text: "stale-done"},
		{TaskID: "tsk-bridge-1", DispatchSeq: 1, Type: node.AgentEventError, Error: "stale-error"},
	} {
		bridge.pushEvent(stale)
	}
	if bridge.hasStartedOnNode() {
		t.Fatal("stale events should not mark sawNodeStart")
	}
	if popped := bridge.popEvents(); len(popped) != 0 {
		t.Fatalf("expected all stale events dropped, got %+v", popped)
	}

	// Legacy remote node event (DispatchSeq=0) MUST pass through for backward compatibility.
	bridge.pushEvent(node.AgentEvent{
		TaskID: "tsk-bridge-1",
		Type:   node.AgentEventChunk,
		Chunk:  "legacy-chunk",
	})
	// Current dispatchSeq=2 event MUST pass through.
	bridge.pushEvent(node.AgentEvent{
		TaskID:      "tsk-bridge-1",
		DispatchSeq: 2,
		Type:        node.AgentEventDone,
		Text:        "fresh-done",
	})

	if !bridge.hasStartedOnNode() {
		t.Fatal("expected sawNodeStart after valid events")
	}
	popped := bridge.popEvents()
	if len(popped) != 2 {
		t.Fatalf("expected 2 valid events, got %+v", popped)
	}
	if popped[0].Chunk != "legacy-chunk" || popped[1].Text != "fresh-done" || popped[1].DispatchSeq != 2 {
		t.Fatalf("unexpected popped events: %+v", popped)
	}
}

func TestExecuteRemoteBotTaskTurnFencingEndToEnd(t *testing.T) {
	t.Parallel()
	localHarness := &taskTestHarness{
		kind: "remotefence",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localHarness, func(cfg *config.HubConfig) {
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	srv := startTestNodeWSServer(t, h, nil)
	conn, cleanup := dialFakeHubNodeWS(t, srv.URL, "fake-remote-1")
	defer cleanup()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("fake-remote-1")
		return ok && info.Connected && info.Transport == "ws"
	}, "fake-remote-1 connected")
	time.Sleep(20 * time.Millisecond)

	// Turn 1: timeout after 1 second; verify StartAgentTask carries DispatchSeq=1 and CancelAgentTask carries DispatchSeq=1.
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:      "ops",
		Prompt:     "turn 1 timeout",
		DeviceID:   "fake-remote-1",
		Delivery:   state.TaskDeliverySilent,
		TimeoutSec: 1,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}

	f1 := readFakeNodeFrame(t, conn)
	if f1.Type != node.FrameAgentStart {
		t.Fatalf("expected FrameAgentStart, got %+v", f1)
	}
	var start1 node.AgentStartRequest
	if err := json.Unmarshal(f1.Payload, &start1); err != nil {
		t.Fatal(err)
	}
	if start1.TaskID != tk.ID || start1.DispatchSeq != 1 {
		t.Fatalf("expected turn 1 start with DispatchSeq=1, got %+v", start1)
	}

	// Wait for timeout cancel frame carrying DispatchSeq=1.
	fCancel := readFakeNodeFrame(t, conn)
	if fCancel.Type != node.FrameAgentCancel {
		t.Fatalf("expected FrameAgentCancel on timeout, got %+v", fCancel)
	}
	var cancelReq node.AgentCancelRequest
	if err := json.Unmarshal(fCancel.Payload, &cancelReq); err != nil {
		t.Fatal(err)
	}
	if cancelReq.TaskID != tk.ID || cancelReq.DispatchSeq != 1 {
		t.Fatalf("expected cancel with DispatchSeq=1, got %+v", cancelReq)
	}

	// Wait for turn 1 to settle as failed.
	failedTk, err := h.WaitTask(context.Background(), tk.ID)
	if err != nil || failedTk.Status != state.TaskStatusFailed || failedTk.DispatchSeq != 1 {
		t.Fatalf("expected failed turn 1 with DispatchSeq=1, got %+v err=%v", failedTk, err)
	}

	// Turn 2 via SendToTask: Hub bumps dispatch_seq to 2 and starts turn 2.
	if _, err := h.SendToTask(context.Background(), tk.ID, "turn 2 retry"); err != nil {
		t.Fatalf("SendToTask: %v", err)
	}
	f2 := readFakeNodeFrame(t, conn)
	if f2.Type != node.FrameAgentStart && f2.Type != node.FrameAgentSend {
		t.Fatalf("expected start/send for turn 2, got %+v", f2)
	}
	var turn2Seq int64
	if f2.Type == node.FrameAgentStart {
		var s node.AgentStartRequest
		_ = json.Unmarshal(f2.Payload, &s)
		turn2Seq = s.DispatchSeq
	} else {
		var s node.AgentSendRequest
		_ = json.Unmarshal(f2.Payload, &s)
		turn2Seq = s.DispatchSeq
	}
	if turn2Seq != 2 {
		t.Fatalf("expected turn 2 DispatchSeq=2, got %d", turn2Seq)
	}

	// Inject late stale events from turn 1 (DispatchSeq=1) right into active turn 2!
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID:      tk.ID,
		DispatchSeq: 1,
		Type:        node.AgentEventChunk,
		Chunk:       "STALE_TURN1_CHUNK",
	})
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID:      tk.ID,
		DispatchSeq: 1,
		Type:        node.AgentEventError,
		Error:       "STALE_TURN1_ERROR",
	})
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID:      tk.ID,
		DispatchSeq: 1,
		Type:        node.AgentEventDone,
		Text:        "STALE_TURN1_DONE",
	})

	// Now send legitimate turn 2 events (DispatchSeq=2).
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID:      tk.ID,
		DispatchSeq: 2,
		Type:        node.AgentEventChunk,
		Chunk:       "FRESH_TURN2_CHUNK",
	})
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID:      tk.ID,
		DispatchSeq: 2,
		Type:        node.AgentEventDone,
		SessionID:   "remote-s2",
		Text:        "FRESH_TURN2_RESULT",
	})

	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, gerr := h.GetTask(tk.ID)
		return gerr == nil && cur.Status == state.TaskStatusCompleted
	}, "turn 2 completed")

	doneTk, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if doneTk.Output != "FRESH_TURN2_RESULT" || doneTk.DispatchSeq != 2 || doneTk.RuntimeSessionID != "remote-s2" {
		t.Fatalf("unexpected turn 2 final task: %+v", doneTk)
	}

	// Verify bot_task_events NEVER recorded STALE_TURN1_CHUNK or STALE_TURN1_ERROR.
	evts, err := h.ListTaskEvents(tk.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var sawFreshChunk bool
	for _, ev := range evts {
		raw, _ := json.Marshal(ev.Payload)
		s := string(raw)
		if strings.Contains(s, "STALE_TURN1") {
			t.Fatalf("stale turn 1 event leaked into bot_task_events: %+v", ev)
		}
		if ev.EventType == state.TaskEventChunk && strings.Contains(s, "FRESH_TURN2_CHUNK") {
			sawFreshChunk = true
		}
	}
	if !sawFreshChunk {
		t.Fatalf("expected FRESH_TURN2_CHUNK in bot_task_events, got %+v", evts)
	}

	// Verify SSE stream NEVER broadcast STALE_TURN1_CHUNK.
drain:
	for {
		select {
		case ev := <-subCh:
			raw, _ := json.Marshal(ev.Payload)
			if strings.Contains(string(raw), "STALE_TURN1") {
				t.Fatalf("stale turn 1 payload leaked to SSE broadcast: %+v", ev)
			}
		default:
			break drain
		}
	}
}

func TestExecuteRemoteBotTaskTurnLegacyNodeZeroDispatchSeqCompat(t *testing.T) {
	t.Parallel()
	localHarness := &taskTestHarness{
		kind: "legacyremote",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localHarness, func(cfg *config.HubConfig) {
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})

	srv := startTestNodeWSServer(t, h, nil)
	conn, cleanup := dialFakeHubNodeWS(t, srv.URL, "legacy-node")
	defer cleanup()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("legacy-node")
		return ok && info.Connected && info.Transport == "ws"
	}, "legacy-node connected")
	time.Sleep(20 * time.Millisecond)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "run on old node",
		DeviceID: "legacy-node",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}

	f := readFakeNodeFrame(t, conn)
	if f.Type != node.FrameAgentStart {
		t.Fatalf("expected FrameAgentStart, got %+v", f)
	}

	// Legacy remote node omits dispatchSeq (zero value) on all emitted events.
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID: tk.ID,
		Type:   node.AgentEventStatus,
		Status: "running",
	})
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID: tk.ID,
		Type:   node.AgentEventChunk,
		Chunk:  "legacy-hello",
	})
	writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
		TaskID:    tk.ID,
		Type:      node.AgentEventDone,
		SessionID: "legacy-s1",
		Text:      "legacy-hello",
	})

	doneTk, err := h.WaitTask(context.Background(), tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if doneTk.Status != state.TaskStatusCompleted || doneTk.Output != "legacy-hello" || doneTk.DispatchSeq != 1 {
		t.Fatalf("unexpected legacy node completion: %+v", doneTk)
	}
}

func TestRunBotTaskFencedWriteRejectsStaleCompletionFailureAndBumpsFollowUp(t *testing.T) {
	t.Parallel()

	t.Run("rejects stale completion when dispatch_seq moved ahead", func(t *testing.T) {
		t.Parallel()
		turnEntered := make(chan struct{})
		releaseTurn := make(chan struct{})
		var onFinishedCalled atomic.Bool

		th := &taskTestHarness{
			kind: "fencelocal",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				close(turnEntered)
				<-releaseTurn
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "stale-s1",
					Text:      "stale-turn-1-output",
				}, nil
			},
		}
		h, store := newTaskTestHub(t, th, nil)
		subID, subCh := h.Subscribe()
		defer h.Unsubscribe(subID)

		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:    "ops",
			Prompt:   "slow turn 1",
			Delivery: state.TaskDeliverySilent,
			OnFinished: func(_ state.BotTask) {
				onFinishedCalled.Store(true)
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		<-turnEntered

		// Capture active run handle so we can wait deterministically for runBotTask to exit.
		h.tasksMu.Lock()
		run := h.taskRuns[tk.ID]
		h.tasksMu.Unlock()
		if run == nil {
			t.Fatal("expected active task run")
		}

		// Simulate a newer dispatch advancing dispatch_seq in SQLite while turn 1 is still in flight.
		nextSeq, err := store.BumpBotTaskDispatchSeq(tk.ID)
		if err != nil || nextSeq != 2 {
			t.Fatalf("expected BumpBotTaskDispatchSeq=2, got %d err=%v", nextSeq, err)
		}
		cur, ok, err := store.GetBotTask(tk.ID)
		if err != nil || !ok {
			t.Fatalf("GetBotTask: ok=%v err=%v", ok, err)
		}
		cur.Output = "newer-dispatch-output"
		if updated, uErr := store.UpdateBotTaskFenced(cur, 2); uErr != nil || !updated {
			t.Fatalf("UpdateBotTaskFenced seq=2: updated=%v err=%v", updated, uErr)
		}

		// Drain earlier task_created / task_updated events before releasing stale turn 1.
	drainBefore:
		for {
			select {
			case <-subCh:
			default:
				break drainBefore
			}
		}

		// Release stale turn 1 and wait for its goroutine to exit.
		close(releaseTurn)
		select {
		case <-run.done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for fenced runBotTask to exit")
		}

		// DB MUST retain newer dispatch's state (running, output="newer-dispatch-output", dispatch_seq=2).
		after, ok, err := store.GetBotTask(tk.ID)
		if err != nil || !ok {
			t.Fatalf("GetBotTask after fenced exit: ok=%v err=%v", ok, err)
		}
		if after.Status != state.TaskStatusRunning || after.Output != "newer-dispatch-output" || after.DispatchSeq != 2 {
			t.Fatalf("stale turn 1 corrupted DB row: %+v", after)
		}
		if onFinishedCalled.Load() {
			t.Fatal("stale fenced turn must not invoke OnFinished")
		}

		// Verify no stale task_completed SSE broadcast occurred.
	drainAfter:
		for {
			select {
			case ev := <-subCh:
				if ev.Type == "task_completed" {
					t.Fatalf("stale fenced turn broadcast task_completed: %+v", ev)
				}
			default:
				break drainAfter
			}
		}

		// Verify no stale assistant message or completed status event was appended.
		evts, err := store.ListBotTaskEvents(tk.ID, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evts {
			raw, _ := json.Marshal(ev.Payload)
			if strings.Contains(string(raw), "stale-turn-1-output") || strings.Contains(string(raw), `"completed"`) {
				t.Fatalf("stale fenced turn appended task event: %+v", ev)
			}
		}
	})

	t.Run("rejects stale failure when dispatch_seq moved ahead", func(t *testing.T) {
		t.Parallel()
		turnEntered := make(chan struct{})
		releaseTurn := make(chan struct{})

		th := &taskTestHarness{
			kind: "fencefail",
			fn: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
				close(turnEntered)
				<-releaseTurn
				return nil, errors.New("stale turn 1 boom")
			},
		}
		h, store := newTaskTestHub(t, th, nil)
		subID, subCh := h.Subscribe()
		defer h.Unsubscribe(subID)

		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:    "ops",
			Prompt:   "failing turn 1",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatal(err)
		}
		<-turnEntered

		h.tasksMu.Lock()
		run := h.taskRuns[tk.ID]
		h.tasksMu.Unlock()

		if nextSeq, err := store.BumpBotTaskDispatchSeq(tk.ID); err != nil || nextSeq != 2 {
			t.Fatalf("BumpBotTaskDispatchSeq: seq=%d err=%v", nextSeq, err)
		}

	drainBefore:
		for {
			select {
			case <-subCh:
			default:
				break drainBefore
			}
		}

		close(releaseTurn)
		select {
		case <-run.done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for fenced failed turn to exit")
		}

		after, ok, err := store.GetBotTask(tk.ID)
		if err != nil || !ok {
			t.Fatalf("GetBotTask: ok=%v err=%v", ok, err)
		}
		if after.Status != state.TaskStatusRunning || after.Error != "" || after.DispatchSeq != 2 {
			t.Fatalf("stale failure overwrote newer dispatch state: %+v", after)
		}
	drainAfter:
		for {
			select {
			case ev := <-subCh:
				if ev.Type == "task_completed" {
					t.Fatalf("stale fenced failure broadcast task_completed: %+v", ev)
				}
			default:
				break drainAfter
			}
		}
	})

	t.Run("bumps dispatch_seq monotonically across queued follow-up turns", func(t *testing.T) {
		t.Parallel()
		turn1Entered := make(chan struct{})
		releaseTurn1 := make(chan struct{})
		var (
			mu       sync.Mutex
			turnSeqs []int64
		)

		var storeRef *state.Store
		th := &taskTestHarness{
			kind: "fencefu",
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
				cur, _, _ := storeRef.GetBotTask(tid)
				mu.Lock()
				turnSeqs = append(turnSeqs, cur.DispatchSeq)
				n := len(turnSeqs)
				mu.Unlock()
				if n == 1 {
					close(turn1Entered)
					<-releaseTurn1
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "first"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "second:" + opts.Prompt}, nil
			},
		}
		h, store := newTaskTestHub(t, th, nil)
		storeRef = store

		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:    "ops",
			Prompt:   "first prompt",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatal(err)
		}
		<-turn1Entered

		// Queue follow-up while turn 1 is still active.
		if _, err := h.SendToTask(context.Background(), tk.ID, "follow-up prompt"); err != nil {
			t.Fatalf("SendToTask queued: %v", err)
		}
		close(releaseTurn1)

		doneTk, err := h.WaitTask(context.Background(), tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		if doneTk.Status != state.TaskStatusCompleted || doneTk.Output != "second:follow-up prompt" || doneTk.DispatchSeq != 2 {
			t.Fatalf("unexpected follow-up completion: %+v", doneTk)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(turnSeqs) != 2 || turnSeqs[0] != 1 || turnSeqs[1] != 2 {
			t.Fatalf("expected monotonic dispatch_seq [1 2] across turns, got %v", turnSeqs)
		}
	})

	t.Run("fenced finalizeTaskFailed does not touch bridge or OnFinished when newer seq is cancelled", func(t *testing.T) {
		t.Parallel()
		th := &taskTestHarness{kind: "fencecancel"}
		h, store := newTaskTestHub(t, th, nil)

		tk, err := store.CreateBotTask(state.BotTask{
			BotID:    "ops",
			Prompt:   "test",
			Status:   state.TaskStatusCancelled,
			DeviceID: "remote-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if seq, err := store.BumpBotTaskDispatchSeq(tk.ID); err != nil || seq != 1 {
			t.Fatalf("bump 1: %d %v", seq, err)
		}
		if seq, err := store.BumpBotTaskDispatchSeq(tk.ID); err != nil || seq != 2 {
			t.Fatalf("bump 2: %d %v", seq, err)
		}
		h.getOrCreateRemoteBridge(tk.ID, "remote-1", config.BotConfig{ID: "ops"}, config.PermissionModeAuto, 2)

		var onFinishedCalled atomic.Bool
		stale := tk
		stale.DispatchSeq = 1
		updated := h.finalizeTaskFailed(&stale, "stale err", nil, TaskSpawnRequest{
			OnFinished: func(_ state.BotTask) { onFinishedCalled.Store(true) },
		}, 0, 1, 0)
		if updated {
			t.Fatal("expected finalizeTaskFailed to return false when fenced out")
		}
		if onFinishedCalled.Load() {
			t.Fatal("fenced finalizeTaskFailed must not invoke OnFinished")
		}
		h.tasksMu.Lock()
		_, bridgeExists := h.remoteTasks[tk.ID]
		h.tasksMu.Unlock()
		if !bridgeExists {
			t.Fatal("fenced finalizeTaskFailed must not delete newer turn's remote bridge")
		}
	})
}
