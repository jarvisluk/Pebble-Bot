package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func dialTestNodeWS(t *testing.T, reg *Registry, nodeID string, activeTasks []string) (*wsConn, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWSWithAuth(r.Context(), c, NodeAuth{})
	}))
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		srv.Close()
		t.Fatalf("dial ws: %v", err)
	}
	wsc := newWSConn(raw)
	if err := wsc.writeFrame(ctx, FrameHello, WSHelloPayload{
		ID:            nodeID,
		Name:          nodeID,
		OS:            "darwin",
		Arch:          "arm64",
		Permissions:   []string{PermAgent},
		ActiveTaskIDs: activeTasks,
	}); err != nil {
		raw.CloseNow()
		srv.Close()
		t.Fatalf("write hello: %v", err)
	}
	ack, err := wsc.readFrame(ctx)
	if err != nil || ack.Type != FrameHelloAck {
		raw.CloseNow()
		srv.Close()
		t.Fatalf("read hello_ack: frame=%+v err=%v", ack, err)
	}
	return wsc, func() {
		raw.CloseNow()
		srv.Close()
	}
}

func TestWSPromptSemaphoreAndNotRunningRejection(t *testing.T) {
	origLimit := wsMaxConcurrentPrompts
	wsMaxConcurrentPrompts = 2
	t.Cleanup(func() { wsMaxConcurrentPrompts = origLimit })

	reg := NewRegistry(nil)
	reg.SetDisconnectGracePeriod(0)

	wsc, cleanup := dialTestNodeWS(t, reg, "flood-node", nil)
	defer cleanup()

	blockPrompts := make(chan struct{})
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	if err := reg.StartAgentTask(context.Background(), "flood-node", AgentStartRequest{
		TaskID:  "tsk-flood",
		BotID:   "ops",
		Harness: "fake",
		Prompt:  "go",
	}, AgentTaskCallbacks{
		OnApproval: func(ctx context.Context, _ AgentApprovalRequest) (harness.PermissionResponse, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)
			select {
			case <-blockPrompts:
				return harness.PermissionResponse{Decision: "allow_once"}, nil
			case <-ctx.Done():
				return harness.PermissionResponse{Decision: "cancelled"}, ctx.Err()
			}
		},
		OnQuestion: func(ctx context.Context, _ AgentQuestionRequest) (harness.QuestionResponse, error) {
			return harness.QuestionResponse{Answers: map[string]any{"ok": true}}, nil
		},
	}); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}

	rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer rcancel()
	startFrame, err := wsc.readFrame(rctx)
	if err != nil || startFrame.Type != FrameAgentStart {
		t.Fatalf("expected agent_start, got %+v err=%v", startFrame, err)
	}

	for i := 0; i < 5; i++ {
		if err := wsc.writeFrame(rctx, FrameAgentApprovalReq, AgentApprovalRequest{
			RequestID: fmt.Sprintf("req-%d", i),
			TaskID:    "tsk-flood",
			Request:   harness.PermissionRequest{ToolName: "bash"},
		}); err != nil {
			t.Fatalf("write approval req %d: %v", i, err)
		}
	}

	var rejectedCount int
	deadline := time.Now().Add(3 * time.Second)
	for rejectedCount < 3 && time.Now().Before(deadline) {
		fctx, fcancel := context.WithTimeout(context.Background(), 2*time.Second)
		fr, ferr := wsc.readFrame(fctx)
		fcancel()
		if ferr != nil {
			t.Fatalf("read overflow response: %v", ferr)
		}
		if fr.Type == FrameAgentApprovalResp {
			var resp AgentApprovalResponse
			_ = json.Unmarshal(fr.Payload, &resp)
			if resp.Response.Decision == "reject" && strings.Contains(resp.Error, "too many concurrent") {
				rejectedCount++
			}
		}
	}
	if rejectedCount < 3 {
		t.Fatalf("expected >=3 overflow prompts rejected, got %d", rejectedCount)
	}
	if got := maxInFlight.Load(); got > 2 {
		t.Fatalf("concurrent approval handlers = %d, exceeds semaphore cap 2", got)
	}

	close(blockPrompts)
	for drained := 0; drained < 2; {
		fctx, fcancel := context.WithTimeout(context.Background(), 2*time.Second)
		fr, ferr := wsc.readFrame(fctx)
		fcancel()
		if ferr != nil {
			t.Fatalf("drain allowed response: %v", ferr)
		}
		if fr.Type == FrameAgentApprovalResp {
			drained++
		}
	}

	if err := wsc.writeFrame(rctx, FrameAgentEvent, AgentEvent{
		TaskID: "tsk-flood",
		Type:   AgentEventDone,
		Text:   "finished",
	}); err != nil {
		t.Fatalf("write done: %v", err)
	}
	time.Sleep(30 * time.Millisecond)

	if err := wsc.writeFrame(rctx, FrameAgentApprovalReq, AgentApprovalRequest{
		RequestID: "after-done-apr",
		TaskID:    "tsk-flood",
		Request:   harness.PermissionRequest{ToolName: "bash"},
	}); err != nil {
		t.Fatalf("write post-done approval: %v", err)
	}
	fr1, err := wsc.readFrame(rctx)
	if err != nil || fr1.Type != FrameAgentApprovalResp {
		t.Fatalf("expected post-done approval resp, got %+v err=%v", fr1, err)
	}
	var aResp AgentApprovalResponse
	_ = json.Unmarshal(fr1.Payload, &aResp)
	if aResp.Response.Decision != "reject" || !strings.Contains(aResp.Error, "not running") {
		t.Fatalf("expected not-running rejection for approval, got %+v", aResp)
	}

	if err := wsc.writeFrame(rctx, FrameAgentQuestionReq, AgentQuestionRequest{
		RequestID: "after-done-q",
		TaskID:    "tsk-flood",
		Request:   harness.QuestionRequest{Title: "late"},
	}); err != nil {
		t.Fatalf("write post-done question: %v", err)
	}
	fr2, err := wsc.readFrame(rctx)
	if err != nil || fr2.Type != FrameAgentQuestionResp {
		t.Fatalf("expected post-done question resp, got %+v err=%v", fr2, err)
	}
	var qResp AgentQuestionResponse
	_ = json.Unmarshal(fr2.Payload, &qResp)
	if !qResp.Response.Cancelled || !strings.Contains(qResp.Error, "not running") {
		t.Fatalf("expected not-running rejection for question, got %+v", qResp)
	}
}

func TestAgentTasksCleanupOnTerminalErrorDisconnectReconnectAndIdleBound(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	reg.SetDisconnectGracePeriod(0)
	reg.mu.Lock()
	reg.maxIdleAgentTasks = 3
	reg.mu.Unlock()

	wsc, cleanup := dialTestNodeWS(t, reg, "clean-node", nil)
	defer cleanup()

	var errMu sync.Mutex
	var sawErr bool
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := reg.StartAgentTask(ctx, "clean-node", AgentStartRequest{
		TaskID: "tsk-err", BotID: "ops", Harness: "fake", Prompt: "fail",
	}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			if evt.Type == AgentEventError {
				errMu.Lock()
				sawErr = true
				errMu.Unlock()
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = wsc.readFrame(ctx)
	if err := wsc.writeFrame(ctx, FrameAgentEvent, AgentEvent{TaskID: "tsk-err", Type: AgentEventError, Error: "boom"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		reg.mu.Lock()
		_, exists := reg.agentTasks["tsk-err"]
		reg.mu.Unlock()
		if !exists {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	reg.mu.Lock()
	if _, exists := reg.agentTasks["tsk-err"]; exists {
		reg.mu.Unlock()
		t.Fatal("expected r.agentTasks[tsk-err] to be deleted on AgentEventError")
	}
	reg.mu.Unlock()
	errMu.Lock()
	if !sawErr {
		errMu.Unlock()
		t.Fatal("expected OnEvent to receive AgentEventError")
	}
	errMu.Unlock()

	for i := 0; i < 5; i++ {
		tid := fmt.Sprintf("tsk-done-%d", i)
		if err := reg.StartAgentTask(ctx, "clean-node", AgentStartRequest{
			TaskID: tid, BotID: "ops", Harness: "fake", Prompt: "ok",
		}, AgentTaskCallbacks{}); err != nil {
			t.Fatal(err)
		}
		_, _ = wsc.readFrame(ctx)
		if err := wsc.writeFrame(ctx, FrameAgentEvent, AgentEvent{TaskID: tid, Type: AgentEventDone, Text: "ok"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)
	}
	reg.mu.Lock()
	idleCount := len(reg.agentTasks)
	reg.mu.Unlock()
	if idleCount > 3 {
		t.Fatalf("expected idle r.agentTasks bounded <= 3, got %d", idleCount)
	}

	wsc2, cleanup2 := dialTestNodeWS(t, reg, "clean-node", nil)
	defer cleanup2()
	_ = wsc2
	reg.mu.Lock()
	afterReconnect := len(reg.agentTasks)
	reg.mu.Unlock()
	if afterReconnect != 0 {
		t.Fatalf("expected 0 stale r.agentTasks after reconnect with empty ActiveTaskIDs, got %d", afterReconnect)
	}

	if err := reg.StartAgentTask(ctx, "clean-node", AgentStartRequest{
		TaskID: "tsk-disc", BotID: "ops", Harness: "fake", Prompt: "ok",
	}, AgentTaskCallbacks{}); err != nil {
		t.Fatal(err)
	}
	_, _ = wsc2.readFrame(ctx)
	if err := wsc2.writeFrame(ctx, FrameAgentEvent, AgentEvent{TaskID: "tsk-disc", Type: AgentEventDone, Text: "ok"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	reg.Disconnect("clean-node")
	reg.mu.Lock()
	afterDisc := len(reg.agentTasks)
	reg.mu.Unlock()
	if afterDisc != 0 {
		t.Fatalf("expected 0 r.agentTasks after Disconnect, got %d", afterDisc)
	}
}

func TestOutboundFlushFailureRequeuesAllUnsentInOrder(t *testing.T) {
	t.Parallel()
	agent := NewAgent(AgentOptions{NodeID: "flush-node", Enabled: false})
	defer agent.Close()

	makeFrame := func(seq int) WSFrame {
		f, err := encodeWSFrame(FrameAgentEvent, AgentEvent{
			TaskID: "tsk-1",
			Type:   AgentEventDone,
			Text:   fmt.Sprintf("msg-%d", seq),
		})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	extractText := func(f WSFrame) string {
		var ev AgentEvent
		if err := json.Unmarshal(f.Payload, &ev); err != nil {
			t.Fatal(err)
		}
		return ev.Text
	}

	for i := 0; i < 4; i++ {
		agent.enqueueOutbound(makeFrame(i))
	}

	var sentFirst []string
	err := agent.flushOutboundAndActivate(context.Background(), nil, func(_ context.Context, f WSFrame) error {
		txt := extractText(f)
		if txt == "msg-1" {
			agent.enqueueOutbound(makeFrame(4))
			return errors.New("simulated write failure")
		}
		sentFirst = append(sentFirst, txt)
		return nil
	})
	if err == nil {
		t.Fatal("expected flush error on msg-1")
	}
	if len(sentFirst) != 1 || sentFirst[0] != "msg-0" {
		t.Fatalf("expected only msg-0 sent before error, got %v", sentFirst)
	}

	agent.wsMu.Lock()
	var queuedTexts []string
	for _, f := range agent.outboundQueue {
		queuedTexts = append(queuedTexts, extractText(f))
	}
	agent.wsMu.Unlock()
	want := []string{"msg-1", "msg-2", "msg-3", "msg-4"}
	if strings.Join(queuedTexts, ",") != strings.Join(want, ",") {
		t.Fatalf("requeued outbound frames = %v, want %v", queuedTexts, want)
	}

	var sentSecond []string
	if err := agent.flushOutboundAndActivate(context.Background(), nil, func(_ context.Context, f WSFrame) error {
		sentSecond = append(sentSecond, extractText(f))
		return nil
	}); err != nil {
		t.Fatalf("second flush failed: %v", err)
	}
	if strings.Join(sentSecond, ",") != strings.Join(want, ",") {
		t.Fatalf("second flush frames = %v, want %v", sentSecond, want)
	}
}

func TestOutboundQueuePriorityEvictionPreservesCriticalFrames(t *testing.T) {
	t.Parallel()
	agent := NewAgent(AgentOptions{NodeID: "evict-node", Enabled: false})
	defer agent.Close()

	mustFrame := func(typ string, payload any) WSFrame {
		f, err := encodeWSFrame(typ, payload)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	critDone := mustFrame(FrameAgentEvent, AgentEvent{TaskID: "t1", Type: AgentEventDone, Text: "crit-done"})
	critErr := mustFrame(FrameAgentEvent, AgentEvent{TaskID: "t2", Type: AgentEventError, Error: "crit-err"})
	critApr := mustFrame(FrameAgentApprovalReq, AgentApprovalRequest{RequestID: "apr-1", TaskID: "t3"})
	critQ := mustFrame(FrameAgentQuestionReq, AgentQuestionRequest{RequestID: "q-1", TaskID: "t4"})

	agent.enqueueOutbound(critDone)
	agent.enqueueOutbound(critErr)
	agent.enqueueOutbound(critApr)
	agent.enqueueOutbound(critQ)

	for i := 0; i < 200; i++ {
		if i%2 == 0 {
			agent.enqueueOutbound(mustFrame(FrameAgentEvent, AgentEvent{TaskID: "t5", Type: AgentEventChunk, Chunk: fmt.Sprintf("c-%d", i)}))
		} else {
			agent.enqueueOutbound(mustFrame(FrameAgentEvent, AgentEvent{TaskID: "t5", Type: AgentEventToolUse, ToolName: fmt.Sprintf("tool-%d", i)}))
		}
	}

	agent.wsMu.Lock()
	snapshot := append([]WSFrame(nil), agent.outboundQueue...)
	agent.wsMu.Unlock()

	if len(snapshot) != maxOutboundQueueSize {
		t.Fatalf("outboundQueue len = %d, want %d", len(snapshot), maxOutboundQueueSize)
	}
	var sawDone, sawErr, sawApr, sawQ bool
	for _, f := range snapshot {
		switch f.Type {
		case FrameAgentApprovalReq:
			sawApr = true
		case FrameAgentQuestionReq:
			sawQ = true
		case FrameAgentEvent:
			var ev AgentEvent
			_ = json.Unmarshal(f.Payload, &ev)
			if ev.Type == AgentEventDone && ev.Text == "crit-done" {
				sawDone = true
			}
			if ev.Type == AgentEventError && ev.Error == "crit-err" {
				sawErr = true
			}
		}
	}
	if !sawDone || !sawErr || !sawApr || !sawQ {
		t.Fatalf("critical frames lost during chunk overflow: done=%v err=%v apr=%v q=%v", sawDone, sawErr, sawApr, sawQ)
	}

	agentFullCrit := NewAgent(AgentOptions{NodeID: "full-crit", Enabled: false})
	defer agentFullCrit.Close()
	for i := 0; i < maxOutboundQueueSize; i++ {
		agentFullCrit.enqueueOutbound(mustFrame(FrameAgentEvent, AgentEvent{TaskID: fmt.Sprintf("t-%d", i), Type: AgentEventDone, Text: fmt.Sprintf("done-%d", i)}))
	}
	agentFullCrit.enqueueOutbound(mustFrame(FrameAgentEvent, AgentEvent{TaskID: "t-chunk", Type: AgentEventChunk, Chunk: "drop-me"}))

	agentFullCrit.wsMu.Lock()
	defer agentFullCrit.wsMu.Unlock()
	if len(agentFullCrit.outboundQueue) != maxOutboundQueueSize {
		t.Fatalf("len = %d, want %d", len(agentFullCrit.outboundQueue), maxOutboundQueueSize)
	}
	for i, f := range agentFullCrit.outboundQueue {
		if !isCriticalOutboundFrame(f) {
			t.Fatalf("droppable chunk entered all-critical queue at index %d", i)
		}
	}
}

func TestRemoteAgentTurnTimeoutExtendedForNonAutoMode(t *testing.T) {
	t.Parallel()
	if got := effectiveRemoteTurnTimeoutSec(0, 0, config.PermissionModeAuto); got != defaultRemoteAgentTimeoutSec {
		t.Fatalf("auto default timeout = %d, want %d", got, defaultRemoteAgentTimeoutSec)
	}
	if got := effectiveRemoteTurnTimeoutSec(60, 0, config.PermissionModeAuto); got != 60 {
		t.Fatalf("auto explicit timeout = %d, want 60", got)
	}
	if got := effectiveRemoteTurnTimeoutSec(0, 0, config.PermissionModeAsk); got != minInteractiveRemoteTimeoutSec {
		t.Fatalf("ask default timeout = %d, want %d", got, minInteractiveRemoteTimeoutSec)
	}
	if got := effectiveRemoteTurnTimeoutSec(300, 300, config.PermissionModeAsk); got != minInteractiveRemoteTimeoutSec {
		t.Fatalf("ask 300s timeout = %d, want %d", got, minInteractiveRemoteTimeoutSec)
	}
	if got := effectiveRemoteTurnTimeoutSec(1800, 300, config.PermissionModeAsk); got != 1800 {
		t.Fatalf("ask 1800s timeout = %d, want 1800", got)
	}
	if got := effectiveRemoteTurnTimeoutSec(120, 0, config.PermissionModePlan); got != minInteractiveRemoteTimeoutSec {
		t.Fatalf("plan 120s timeout = %d, want %d", got, minInteractiveRemoteTimeoutSec)
	}

	reg := NewRegistry(nil)
	srv := newWSTestServer(t, reg)

	var gotRemaining time.Duration
	var gotBotTimeout int
	fake := &fakeRemoteHarness{
		kind: "opencode",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if dl, ok := ctx.Deadline(); ok {
				gotRemaining = time.Until(dl)
			}
			gotBotTimeout = opts.Bot.TimeoutSec
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	hreg := harness.NewRegistry()
	hreg.Register(fake)

	agent := NewAgent(AgentOptions{
		NodeID:          "timeout-node",
		BaseURL:         srv.URL,
		Permissions:     []string{PermAgent},
		Enabled:         true,
		HarnessRegistry: hreg,
	})
	defer agent.Close()

	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("timeout-node")
		return ok && info.Connected
	}, "timeout-node connected")

	doneCh := make(chan AgentEvent, 1)
	if err := reg.StartAgentTask(context.Background(), "timeout-node", AgentStartRequest{
		TaskID:         "tsk-ask-timeout",
		BotID:          "coder",
		Harness:        "opencode",
		PermissionMode: config.PermissionModeAsk,
		TimeoutSec:     300,
		Prompt:         "check timeout",
	}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			if evt.Type == AgentEventDone || evt.Type == AgentEventError {
				select {
				case doneCh <- evt:
				default:
				}
			}
		},
	}); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}

	select {
	case ev := <-doneCh:
		if ev.Type != AgentEventDone {
			t.Fatalf("expected done event, got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ask-mode remote turn")
	}
	if gotBotTimeout != minInteractiveRemoteTimeoutSec {
		t.Fatalf("botCopy.TimeoutSec = %d, want %d", gotBotTimeout, minInteractiveRemoteTimeoutSec)
	}
	if gotRemaining < 880*time.Second {
		t.Fatalf("expected turnCtx deadline >= 880s for ask mode, got %v", gotRemaining)
	}
}

func TestPromptResponsesRetainedDuringGraceAndFlushedOnReconnect(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	reg.SetDisconnectGracePeriod(3 * time.Second)

	var (
		connMu sync.Mutex
		lastWS *websocket.Conn
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		connMu.Lock()
		lastWS = conn
		connMu.Unlock()
		reg.ServeWS(r.Context(), conn)
	})
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	fake := &fakeRemoteHarness{
		kind: "opencode",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			pResp, err := opts.OnPermission(ctx, harness.PermissionRequest{
				ID:       "apr-grace",
				ToolName: "bash",
				Summary:  "run build",
			})
			if err != nil {
				return nil, err
			}
			qResp, err := opts.OnQuestion(ctx, harness.QuestionRequest{
				ID:    "q-grace",
				Title: "Target env",
			})
			if err != nil {
				return nil, err
			}
			envAns, _ := qResp.Answers["env"].(string)
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  pResp.Decision + ":" + envAns,
			}, nil
		},
	}
	hreg := harness.NewRegistry()
	hreg.Register(fake)

	agent := NewAgent(AgentOptions{
		NodeID:          "grace-prompt-node",
		BaseURL:         srv.URL,
		Permissions:     []string{PermAgent},
		Enabled:         true,
		HarnessRegistry: hreg,
	})
	defer agent.Close()

	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("grace-prompt-node")
		return ok && info.Connected && !info.Reconnecting
	}, "grace-prompt-node connected")

	approvalEntered := make(chan struct{})
	releaseApproval := make(chan struct{})
	questionEntered := make(chan struct{})
	releaseQuestion := make(chan struct{})
	doneCh := make(chan AgentEvent, 1)

	if err := reg.StartAgentTask(context.Background(), "grace-prompt-node", AgentStartRequest{
		TaskID:         "tsk-grace-prompt",
		BotID:          "coder",
		Harness:        "opencode",
		PermissionMode: config.PermissionModeAsk,
		Prompt:         "deploy",
	}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			if evt.Type == AgentEventDone || evt.Type == AgentEventError {
				select {
				case doneCh <- evt:
				default:
				}
			}
		},
		OnApproval: func(ctx context.Context, _ AgentApprovalRequest) (harness.PermissionResponse, error) {
			close(approvalEntered)
			select {
			case <-releaseApproval:
				return harness.PermissionResponse{Decision: "allow_once", OptionID: "allow_once"}, nil
			case <-ctx.Done():
				return harness.PermissionResponse{Decision: "cancelled"}, ctx.Err()
			}
		},
		OnQuestion: func(ctx context.Context, _ AgentQuestionRequest) (harness.QuestionResponse, error) {
			close(questionEntered)
			select {
			case <-releaseQuestion:
				return harness.QuestionResponse{Answers: map[string]any{"env": "staging"}}, nil
			case <-ctx.Done():
				return harness.QuestionResponse{Cancelled: true}, ctx.Err()
			}
		},
	}); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}

	dropAndWaitGrace := func(label string) {
		t.Helper()
		connMu.Lock()
		c := lastWS
		connMu.Unlock()
		_ = c.Close(websocket.StatusInternalError, "simulated drop "+label)
		waitForNodeCondition(t, 3*time.Second, func() bool {
			info, ok := reg.Get("grace-prompt-node")
			return ok && info.Connected && info.Reconnecting
		}, "node in grace during "+label)
	}
	wakeAndWaitReconnected := func(label string) {
		t.Helper()
		select {
		case agent.wakeCh <- struct{}{}:
		default:
		}
		waitForNodeCondition(t, 5*time.Second, func() bool {
			info, ok := reg.Get("grace-prompt-node")
			return ok && info.Connected && !info.Reconnecting
		}, "node reconnected after "+label)
	}

	select {
	case <-approvalEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnApproval")
	}
	dropAndWaitGrace("approval")
	close(releaseApproval)
	waitForNodeCondition(t, 2*time.Second, func() bool {
		registryPendingPromptStore.mu.Lock()
		defer registryPendingPromptStore.mu.Unlock()
		return len(registryPendingPromptStore.byReg[reg]["grace-prompt-node"]) == 1
	}, "retained approval response in grace store")
	wakeAndWaitReconnected("approval")

	select {
	case <-questionEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for OnQuestion after approval reconnect flush")
	}
	dropAndWaitGrace("question")
	close(releaseQuestion)
	waitForNodeCondition(t, 2*time.Second, func() bool {
		registryPendingPromptStore.mu.Lock()
		defer registryPendingPromptStore.mu.Unlock()
		return len(registryPendingPromptStore.byReg[reg]["grace-prompt-node"]) == 1
	}, "retained question response in grace store")
	wakeAndWaitReconnected("question")

	select {
	case ev := <-doneCh:
		if ev.Type != AgentEventDone || ev.Text != "allow_once:staging" {
			t.Fatalf("expected done event with allow_once:staging, got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for task completion after question reconnect flush")
	}

	registryPendingPromptStore.mu.Lock()
	_, leftover := registryPendingPromptStore.byReg[reg]
	registryPendingPromptStore.mu.Unlock()
	if leftover {
		t.Fatal("expected registryPendingPromptStore entry cleaned up after reconnect flush")
	}
}

func TestRemoteAgentApprovalAndQuestionPauseTurnTimeout(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), conn)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	fake := &fakeRemoteHarness{
		kind: "opencode",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			pResp, err := opts.OnPermission(ctx, harness.PermissionRequest{
				ID:       "apr-pause",
				ToolName: "bash",
				Summary:  "run step",
			})
			if err != nil {
				return nil, err
			}
			qResp, err := opts.OnQuestion(ctx, harness.QuestionRequest{
				ID:    "q-pause",
				Title: "Confirm",
			})
			if err != nil {
				return nil, err
			}
			ans, _ := qResp.Answers["k"].(string)
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  pResp.Decision + ":" + ans,
			}, nil
		},
	}
	hreg := harness.NewRegistry()
	hreg.Register(fake)

	agent := NewAgent(AgentOptions{
		NodeID:          "pause-timeout-node",
		BaseURL:         srv.URL,
		Permissions:     []string{PermAgent},
		Enabled:         true,
		HarnessRegistry: hreg,
	})
	defer agent.Close()

	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("pause-timeout-node")
		return ok && info.Connected
	}, "pause-timeout-node connected")

	doneCh := make(chan AgentEvent, 1)
	if err := reg.StartAgentTask(context.Background(), "pause-timeout-node", AgentStartRequest{
		TaskID:         "tsk-pause-timeout",
		BotID:          "coder",
		Harness:        "opencode",
		PermissionMode: config.PermissionModeAuto,
		TimeoutSec:     1,
		Prompt:         "wait past 1s",
	}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			if evt.Type == AgentEventDone || evt.Type == AgentEventError {
				select {
				case doneCh <- evt:
				default:
				}
			}
		},
		OnApproval: func(ctx context.Context, _ AgentApprovalRequest) (harness.PermissionResponse, error) {
			select {
			case <-time.After(650 * time.Millisecond):
				return harness.PermissionResponse{Decision: "allow_once", OptionID: "allow_once"}, nil
			case <-ctx.Done():
				return harness.PermissionResponse{Decision: "cancelled"}, ctx.Err()
			}
		},
		OnQuestion: func(ctx context.Context, _ AgentQuestionRequest) (harness.QuestionResponse, error) {
			select {
			case <-time.After(650 * time.Millisecond):
				return harness.QuestionResponse{Answers: map[string]any{"k": "ok"}}, nil
			case <-ctx.Done():
				return harness.QuestionResponse{Cancelled: true}, ctx.Err()
			}
		},
	}); err != nil {
		t.Fatalf("StartAgentTask: %v", err)
	}

	select {
	case ev := <-doneCh:
		if ev.Type != AgentEventDone || ev.Text != "allow_once:ok" {
			t.Fatalf("expected done allow_once:ok after >1.3s paused waits, got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for paused remote turn")
	}
}
