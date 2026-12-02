package node

import (
	"bot-hub/internal/harness"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemoteNodeStampsDispatchSeqAndIgnoresStaleCancel(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	srv := newWSTestServer(t, reg)

	turn2Entered := make(chan struct{})
	releaseTurn2 := make(chan struct{})
	turn3Entered := make(chan struct{})
	var turnCount atomic.Int32

	fake := &fakeRemoteHarness{
		kind: "opencode",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnCount.Add(1)
			switch n {
			case 1:
				if opts.OnText != nil {
					opts.OnText("chunk-1")
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("read_file")
				}
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "sess-fence-1",
					Text:      "done-1",
				}, nil
			case 2:
				close(turn2Entered)
				select {
				case <-releaseTurn2:
					if opts.OnText != nil {
						opts.OnText("chunk-2")
					}
					return &harness.TurnResult{
						BotID:     opts.Bot.ID,
						SessionID: opts.SessionID,
						Text:      "done-2",
					}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			default:
				close(turn3Entered)
				<-ctx.Done()
				return nil, ctx.Err()
			}
		},
	}
	hreg := harness.NewRegistry()
	hreg.Register(fake)

	agent := NewAgent(AgentOptions{
		NodeID:          "fence-node",
		BaseURL:         srv.URL,
		Permissions:     []string{PermAgent},
		Enabled:         true,
		HarnessRegistry: hreg,
	})
	defer agent.Close()

	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("fence-node")
		return ok && info.Connected && info.Transport == "ws"
	}, "fence-node connected")

	var (
		evMu   sync.Mutex
		events []AgentEvent
		doneCh = make(chan AgentEvent, 4)
		errCh  = make(chan AgentEvent, 4)
	)
	cb := AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			evMu.Lock()
			events = append(events, evt)
			evMu.Unlock()
			switch evt.Type {
			case AgentEventDone:
				doneCh <- evt
			case AgentEventError:
				errCh <- evt
			}
		},
	}

	// Turn 1 (DispatchSeq=1): verify status, chunk, tool_use, done all carry DispatchSeq=1.
	if err := reg.StartAgentTask(context.Background(), "fence-node", AgentStartRequest{
		TaskID:      "tsk-fence-1",
		DispatchSeq: 1,
		BotID:       "ops",
		Harness:     "opencode",
		Prompt:      "turn 1",
	}, cb); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}
	select {
	case ev := <-doneCh:
		if ev.DispatchSeq != 1 || ev.Text != "done-1" {
			t.Fatalf("unexpected turn 1 done event: %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 1 done")
	}

	evMu.Lock()
	var sawStatus, sawChunk, sawTool, sawDone bool
	for _, ev := range events {
		if ev.DispatchSeq != 1 {
			evMu.Unlock()
			t.Fatalf("expected all turn 1 events stamped with DispatchSeq=1, got %+v", ev)
		}
		switch ev.Type {
		case AgentEventStatus:
			sawStatus = true
		case AgentEventChunk:
			sawChunk = true
		case AgentEventToolUse:
			sawTool = true
		case AgentEventDone:
			sawDone = true
		}
	}
	events = nil
	evMu.Unlock()
	if !sawStatus || !sawChunk || !sawTool || !sawDone {
		t.Fatalf("missing expected stamped event types: status=%v chunk=%v tool=%v done=%v", sawStatus, sawChunk, sawTool, sawDone)
	}

	// Turn 2 (DispatchSeq=2): stale cancel with DispatchSeq=1 MUST be ignored by the node.
	if err := reg.SendAgentTask(context.Background(), "fence-node", AgentSendRequest{
		TaskID:      "tsk-fence-1",
		DispatchSeq: 2,
		Prompt:      "turn 2",
	}); err != nil {
		t.Fatalf("SendAgentTask turn 2: %v", err)
	}
	select {
	case <-turn2Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 2 to enter RunTurn")
	}

	if err := reg.CancelAgentTaskWithDispatch(context.Background(), "fence-node", "tsk-fence-1", 1, "stale cancel from turn 1"); err != nil {
		t.Fatalf("CancelAgentTaskWithDispatch stale: %v", err)
	}
	// Give the node time to process the stale cancel frame; turn 2 must NOT abort.
	select {
	case ev := <-errCh:
		t.Fatalf("stale cancel with DispatchSeq=1 cancelled turn 2: %+v", ev)
	case <-time.After(150 * time.Millisecond):
	}

	close(releaseTurn2)
	select {
	case ev := <-doneCh:
		if ev.DispatchSeq != 2 || ev.Text != "done-2" {
			t.Fatalf("unexpected turn 2 done event: %+v", ev)
		}
	case ev := <-errCh:
		t.Fatalf("turn 2 failed unexpectedly: %+v", ev)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 2 done")
	}

	// Turn 3 (DispatchSeq=3): matching cancel with DispatchSeq=3 cancels cleanly and stamps error with DispatchSeq=3.
	if err := reg.SendAgentTask(context.Background(), "fence-node", AgentSendRequest{
		TaskID:      "tsk-fence-1",
		DispatchSeq: 3,
		Prompt:      "turn 3",
	}); err != nil {
		t.Fatalf("SendAgentTask turn 3: %v", err)
	}
	select {
	case <-turn3Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 3 to enter RunTurn")
	}
	if err := reg.CancelAgentTaskWithDispatch(context.Background(), "fence-node", "tsk-fence-1", 3, "stop turn 3"); err != nil {
		t.Fatalf("CancelAgentTaskWithDispatch matching: %v", err)
	}
	select {
	case ev := <-errCh:
		if ev.DispatchSeq != 3 || !strings.Contains(ev.Error, "cancelled") {
			t.Fatalf("expected cancelled error stamped with DispatchSeq=3, got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 3 cancel error")
	}
}

func TestRemoteNodeSupersededTurnCannotCorruptNewerTurn(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	srv := newWSTestServer(t, reg)

	turn1Entered := make(chan struct{})
	turn2Entered := make(chan struct{})
	releaseTurn2 := make(chan struct{})
	var (
		cbMu           sync.Mutex
		staleOnText    func(string)
		turn2SessionID string
		turnCount      atomic.Int32
	)

	fake := &fakeRemoteHarness{
		kind: "opencode",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnCount.Add(1)
			if n == 1 {
				cbMu.Lock()
				staleOnText = opts.OnText
				cbMu.Unlock()
				close(turn1Entered)
				<-ctx.Done()
				// Even if a misbehaving harness ignores ctx.Done and tries returning a session/result:
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "stale-turn1-session",
					Text:      "stale-turn1-text",
				}, nil
			}
			cbMu.Lock()
			turn2SessionID = opts.SessionID
			cbMu.Unlock()
			close(turn2Entered)
			<-releaseTurn2
			if opts.OnText != nil {
				opts.OnText("fresh-turn2-chunk")
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "fresh-turn2-session",
				Text:      "fresh-turn2-done",
			}, nil
		},
	}
	hreg := harness.NewRegistry()
	hreg.Register(fake)

	agent := NewAgent(AgentOptions{
		NodeID:          "supersede-node",
		BaseURL:         srv.URL,
		Permissions:     []string{PermAgent},
		Enabled:         true,
		HarnessRegistry: hreg,
	})
	defer agent.Close()

	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("supersede-node")
		return ok && info.Connected && info.Transport == "ws"
	}, "supersede-node connected")

	var (
		evMu   sync.Mutex
		chunks []AgentEvent
		doneCh = make(chan AgentEvent, 4)
	)
	if err := reg.StartAgentTask(context.Background(), "supersede-node", AgentStartRequest{
		TaskID:      "tsk-sup",
		DispatchSeq: 1,
		BotID:       "ops",
		Harness:     "opencode",
		SessionID:   "orig-sess",
		Prompt:      "turn 1",
	}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			if evt.Type == AgentEventChunk {
				evMu.Lock()
				chunks = append(chunks, evt)
				evMu.Unlock()
			}
			if evt.Type == AgentEventDone {
				doneCh <- evt
			}
		},
	}); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}
	<-turn1Entered

	// Dispatch newer turn (DispatchSeq=2) while turn 1 is still active on the node.
	if err := reg.SendAgentTask(context.Background(), "supersede-node", AgentSendRequest{
		TaskID:      "tsk-sup",
		DispatchSeq: 2,
		Prompt:      "turn 2",
	}); err != nil {
		t.Fatalf("SendAgentTask: %v", err)
	}
	select {
	case <-turn2Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 2 to start after superseding turn 1")
	}

	// Fire a trailing rogue callback captured from turn 1 while turn 2 is running.
	cbMu.Lock()
	rogue := staleOnText
	gotT2Sess := turn2SessionID
	cbMu.Unlock()
	if gotT2Sess != "orig-sess" {
		t.Fatalf("stale turn 1 corrupted sessionID before turn 2: got %q, want %q", gotT2Sess, "orig-sess")
	}
	if rogue != nil {
		rogue("stale-leak-chunk")
	}

	close(releaseTurn2)
	select {
	case ev := <-doneCh:
		if ev.DispatchSeq != 2 || ev.Text != "fresh-turn2-done" {
			t.Fatalf("unexpected turn 2 done event: %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 2 done")
	}

	evMu.Lock()
	defer evMu.Unlock()
	for _, ch := range chunks {
		if ch.Chunk == "stale-leak-chunk" || ch.DispatchSeq != 2 {
			t.Fatalf("stale turn 1 chunk leaked into turn 2: %+v", chunks)
		}
	}
	if len(chunks) != 1 || chunks[0].Chunk != "fresh-turn2-chunk" {
		t.Fatalf("expected only fresh-turn2-chunk, got %+v", chunks)
	}
}

func TestRegistryDropsStaleDispatchSeqEventsAndAllowsLegacyZero(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	reg.SetDisconnectGracePeriod(0)

	wsc, cleanup := dialTestNodeWS(t, reg, "raw-fence-node", nil)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		evMu   sync.Mutex
		events []AgentEvent
		doneCh = make(chan AgentEvent, 2)
	)
	if err := reg.StartAgentTask(ctx, "raw-fence-node", AgentStartRequest{
		TaskID:      "tsk-raw",
		DispatchSeq: 2,
		BotID:       "ops",
		Harness:     "fake",
		Prompt:      "turn 2",
	}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			evMu.Lock()
			events = append(events, evt)
			evMu.Unlock()
			if evt.Type == AgentEventDone {
				doneCh <- evt
			}
		},
	}); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}

	// Verify start frame carries dispatchSeq=2.
	startFrame, err := wsc.readFrame(ctx)
	if err != nil || startFrame.Type != FrameAgentStart {
		t.Fatalf("expected agent_start frame, got %+v err=%v", startFrame, err)
	}
	var startReq AgentStartRequest
	if err := json.Unmarshal(startFrame.Payload, &startReq); err != nil || startReq.DispatchSeq != 2 {
		t.Fatalf("expected AgentStartRequest.DispatchSeq=2, got %+v err=%v", startReq, err)
	}

	// Inject stale chunk and stale terminal error from DispatchSeq=1.
	for _, staleEvt := range []AgentEvent{
		{TaskID: "tsk-raw", DispatchSeq: 1, Type: AgentEventChunk, Chunk: "stale-chunk"},
		{TaskID: "tsk-raw", DispatchSeq: 1, Type: AgentEventError, Error: "stale-error"},
		{TaskID: "tsk-raw", DispatchSeq: 1, Type: AgentEventDone, Text: "stale-done"},
	} {
		if err := wsc.writeFrame(ctx, FrameAgentEvent, staleEvt); err != nil {
			t.Fatalf("write stale event: %v", err)
		}
	}

	// Inject legacy event with DispatchSeq=0 (must be allowed for backward compatibility).
	if err := wsc.writeFrame(ctx, FrameAgentEvent, AgentEvent{
		TaskID: "tsk-raw",
		Type:   AgentEventChunk,
		Chunk:  "legacy-zero-chunk",
	}); err != nil {
		t.Fatalf("write legacy zero event: %v", err)
	}

	// Inject matching terminal done with DispatchSeq=2 (proves stale error did not delete task entry).
	if err := wsc.writeFrame(ctx, FrameAgentEvent, AgentEvent{
		TaskID:      "tsk-raw",
		DispatchSeq: 2,
		Type:        AgentEventDone,
		Text:        "fresh-done",
	}); err != nil {
		t.Fatalf("write matching done: %v", err)
	}

	select {
	case ev := <-doneCh:
		if ev.DispatchSeq != 2 || ev.Text != "fresh-done" {
			t.Fatalf("unexpected done event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for matching done event")
	}

	evMu.Lock()
	defer evMu.Unlock()
	if len(events) != 2 {
		t.Fatalf("expected exactly 2 accepted events (legacy chunk + matching done), got %+v", events)
	}
	if events[0].Type != AgentEventChunk || events[0].Chunk != "legacy-zero-chunk" || events[0].DispatchSeq != 0 {
		t.Fatalf("unexpected first event: %+v", events[0])
	}
	if events[1].Type != AgentEventDone || events[1].Text != "fresh-done" || events[1].DispatchSeq != 2 {
		t.Fatalf("unexpected second event: %+v", events[1])
	}
}

func TestRegistryOfflineCancelWithStaleDispatchSeqPreservesActiveTask(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	reg.SetDisconnectGracePeriod(5 * time.Second)

	wsc, cleanup := dialTestNodeWS(t, reg, "grace-fence-node", nil)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var errCalled atomic.Bool
	if err := reg.StartAgentTask(ctx, "grace-fence-node", AgentStartRequest{
		TaskID:      "tsk-grace-fence",
		DispatchSeq: 2,
		BotID:       "ops",
		Harness:     "fake",
		Prompt:      "turn 2",
	}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			if evt.Type == AgentEventError {
				errCalled.Store(true)
			}
		},
	}); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}
	_, _ = wsc.readFrame(ctx)

	// Drop WS so node enters grace (wsc == nil) with active task at DispatchSeq=2.
	wsc.closeNormal("temp drop")
	waitForNodeCondition(t, 3*time.Second, func() bool {
		info, ok := reg.Get("grace-fence-node")
		return ok && info.Reconnecting
	}, "grace-fence-node in grace")

	// Stale cancel with DispatchSeq=1 MUST NOT tear down task at DispatchSeq=2.
	if err := reg.CancelAgentTaskWithDispatch(ctx, "grace-fence-node", "tsk-grace-fence", 1, "stale cancel"); err != nil {
		t.Fatalf("CancelAgentTaskWithDispatch stale: %v", err)
	}
	if errCalled.Load() {
		t.Fatal("stale offline cancel unexpectedly errored active task")
	}
	reg.mu.Lock()
	task, exists := reg.agentTasks["tsk-grace-fence"]
	stillRunning := exists && task.running && task.dispatchSeq == 2
	reg.mu.Unlock()
	if !stillRunning {
		t.Fatal("expected active task at DispatchSeq=2 to remain intact after stale offline cancel")
	}

	// Matching cancel with DispatchSeq=2 tears down locally and notifies error.
	if err := reg.CancelAgentTaskWithDispatch(ctx, "grace-fence-node", "tsk-grace-fence", 2, "real cancel"); err != nil {
		t.Fatalf("CancelAgentTaskWithDispatch matching: %v", err)
	}
	if !errCalled.Load() {
		t.Fatal("expected matching offline cancel to notify AgentEventError")
	}
}
