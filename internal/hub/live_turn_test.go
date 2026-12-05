package hub

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

// liveTurnMockHarness emits chunks and a tool use, then blocks until released
// so tests can inspect the live turn state mid-flight.
type liveTurnMockHarness struct {
	emitted chan struct{}
	release chan struct{}
}

func (m *liveTurnMockHarness) Kind() string  { return "mock-live" }
func (m *liveTurnMockHarness) Label() string { return "mock-live" }
func (m *liveTurnMockHarness) Models(context.Context) ([]string, error) {
	return []string{"m1"}, nil
}
func (m *liveTurnMockHarness) Close() {}

func (m *liveTurnMockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if opts.OnText != nil {
		opts.OnText("hello ")
	}
	if opts.OnToolUse != nil {
		opts.OnToolUse("read")
	}
	if opts.OnText != nil {
		opts.OnText("world")
	}
	if m.emitted != nil {
		m.emitted <- struct{}{}
	}
	if m.release != nil {
		<-m.release
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "live-rt",
		Provider:  "mock",
		Model:     opts.Bot.Model,
		Text:      "final reply",
		Usage:     harness.Usage{InputTokens: 10},
	}, nil
}

func newLiveTurnTestHub(t *testing.T, m *liveTurnMockHarness) *Hub {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(m)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "mock-live", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	return h
}

func drainEvents(ch <-chan Event, dur time.Duration) []Event {
	var out []Event
	deadline := time.After(dur)
	for {
		select {
		case evt := <-ch:
			out = append(out, evt)
		case <-deadline:
			return out
		}
	}
}

func TestLiveTurnEmissionOrderingAndClear(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{emitted: make(chan struct{}), release: make(chan struct{})}
	h := newLiveTurnTestHub(t, m)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		if _, err := h.Send(context.Background(), "alpha", "hi", SendOptions{Source: "web"}); err != nil {
			t.Errorf("send: %v", err)
		}
	}()

	<-m.emitted

	// Mid-flight: live turn must be visible on status with recorded step and text.
	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 {
		t.Fatalf("Status mid-flight: %v %v", sts, err)
	}
	lt := sts[0].LiveTurn
	if lt == nil {
		t.Fatalf("expected liveTurn on status mid-flight, got %+v", sts[0])
	}
	if lt.SessionID == "" || lt.Turn != 1 || lt.TurnID == "" || lt.StartedAt == 0 {
		t.Fatalf("unexpected liveTurn identity: %+v", lt)
	}
	if len(lt.Steps) != 1 || lt.Steps[0].Kind != "tool" || lt.Steps[0].Tool != "read" || lt.Steps[0].Seq != 1 {
		t.Fatalf("unexpected liveTurn steps: %+v", lt.Steps)
	}
	if lt.ToolCount != 1 || lt.LastTool != "read" || len(lt.Tools) != 1 {
		t.Fatalf("unexpected liveTurn tools: %+v", lt)
	}
	if lt.Text != "hello world" {
		t.Fatalf("unexpected liveTurn text: %q", lt.Text)
	}

	close(m.release)
	<-sendDone

	// After completion the live turn must be cleared.
	sts, err = h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].LiveTurn != nil {
		t.Fatalf("expected liveTurn cleared after turn: %+v err=%v", sts, err)
	}

	evts := drainEvents(ch, 300*time.Millisecond)
	var chunkIdx, toolIdx, replyIdx, clearedIdx int = -1, -1, -1, -1
	var toolPayload map[string]any
	var chunkPayload map[string]any
	var clearedStatus *BotStatus
	for i, evt := range evts {
		switch evt.Type {
		case "turn_chunk":
			if chunkIdx == -1 {
				chunkIdx = i
				_ = json.Unmarshal(mustJSON(evt.Payload), &chunkPayload)
			}
		case "tool_use":
			if toolIdx == -1 {
				toolIdx = i
				_ = json.Unmarshal(mustJSON(evt.Payload), &toolPayload)
			}
		case "message":
			if replyIdx == -1 && evt.Payload != nil {
				var msg state.ChatMessage
				if json.Unmarshal(mustJSON(evt.Payload), &msg) == nil && msg.Text == "final reply" {
					replyIdx = i
				}
			}
		case "bot_status":
			var st BotStatus
			if json.Unmarshal(mustJSON(evt.Payload), &st) == nil && st.LiveTurn == nil {
				clearedIdx = i
				cp := st
				clearedStatus = &cp
			}
		}
	}
	if chunkIdx == -1 {
		t.Fatalf("no turn_chunk event emitted: %+v", evts)
	}
	if chunkPayload["chunk"] != "hello " {
		t.Fatalf("unexpected first chunk payload: %+v", chunkPayload)
	}
	if chunkPayload["turnId"] == nil || chunkPayload["sessionId"] == nil || chunkPayload["startedAt"] == nil {
		t.Fatalf("turn_chunk payload missing identity fields: %+v", chunkPayload)
	}
	if toolIdx == -1 {
		t.Fatalf("no tool_use event emitted")
	}
	for _, key := range []string{"turnId", "sessionId", "turn", "seq", "createdAt", "startedAt", "tools", "toolCount"} {
		if _, ok := toolPayload[key]; !ok {
			t.Fatalf("tool_use payload missing %q: %+v", key, toolPayload)
		}
	}
	if toolPayload["toolCount"].(float64) != 1 || toolPayload["tool"] != "read" {
		t.Fatalf("unexpected tool_use payload: %+v", toolPayload)
	}
	if replyIdx == -1 {
		t.Fatalf("terminal reply event missing: %+v", evts)
	}
	// Ordering: chunk/tool emission strictly before the terminal reply, and
	// the cleared bot_status after the live events.
	if chunkIdx > replyIdx || toolIdx > replyIdx {
		t.Fatalf("live events after terminal reply: chunk=%d tool=%d reply=%d", chunkIdx, toolIdx, replyIdx)
	}
	if clearedIdx != -1 && clearedIdx < toolIdx {
		t.Fatalf("cleared bot_status (idx %d) arrived before tool_use (idx %d)", clearedIdx, toolIdx)
	}
	if clearedStatus != nil && clearedStatus.Busy && clearedStatus.LiveTurn == nil && clearedIdx < replyIdx {
		// busy-clearing status can legitimately precede the reply; only enforce
		// that no status after the reply still carries a live turn.
		_ = clearedStatus
	}
	// No bot_status after the terminal reply may carry a liveTurn.
	for i, evt := range evts {
		if evt.Type == "bot_status" && i > replyIdx {
			var st BotStatus
			if json.Unmarshal(mustJSON(evt.Payload), &st) == nil && st.LiveTurn != nil {
				t.Fatalf("bot_status after terminal reply still has liveTurn at idx %d", i)
			}
		}
	}
}

func TestLiveTurnOmittedForNonUserSource(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	if _, err := h.Send(context.Background(), "alpha", "scheduled job", SendOptions{Source: "schedule:daily"}); err != nil {
		t.Fatal(err)
	}
	evts := drainEvents(ch, 300*time.Millisecond)
	for _, evt := range evts {
		if evt.Type == "turn_chunk" {
			t.Fatalf("turn_chunk emitted for non-user source: %+v", evt)
		}
		if evt.Type == "bot_status" {
			var st BotStatus
			if json.Unmarshal(mustJSON(evt.Payload), &st) == nil && st.LiveTurn != nil {
				t.Fatalf("bot_status carries liveTurn for non-user source: %+v", st.LiveTurn)
			}
		}
	}
}

func TestLiveTurnTextCapAndCoalescing(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-1", 1, h.now())

	// Small chunk stays buffered until the 80ms timer fires.
	h.liveAppendText(lane, "ab")
	select {
	case evt := <-ch:
		t.Fatalf("chunk flushed too early: %+v", evt)
	case <-time.After(20 * time.Millisecond):
	}
	// Timer coalesces both chunks into one event.
	h.liveAppendText(lane, "cd")
	evt := <-ch
	if evt.Type != "turn_chunk" {
		t.Fatalf("expected turn_chunk, got %s", evt.Type)
	}
	var payload map[string]any
	_ = json.Unmarshal(mustJSON(evt.Payload), &payload)
	if payload["chunk"] != "abcd" {
		t.Fatalf("unexpected coalesced chunk: %v", payload["chunk"])
	}

	// A >=512-byte chunk flushes immediately.
	big := strings.Repeat("x", 600)
	h.liveAppendText(lane, big)
	select {
	case evt := <-ch:
		if evt.Type != "turn_chunk" {
			t.Fatalf("expected turn_chunk for large chunk, got %s", evt.Type)
		}
	default:
		t.Fatal("expected immediate flush for large chunk")
	}

	// Total live text is capped at 64KiB.
	h.startLiveTurn(lane, "sess-2", 2, h.now())
	for i := 0; i < 200; i++ {
		h.liveAppendText(lane, strings.Repeat("x", 600))
	}
	lane.liveMu.Lock()
	text := lane.live.Text
	lane.liveMu.Unlock()
	if len(text) > liveTextMaxBytes {
		t.Fatalf("live text exceeded cap: %d", len(text))
	}
	for i := range text {
		if text[i] == 0 {
			t.Fatalf("live text contains NUL at %d", i)
		}
	}

	h.endLiveTurn(lane)
	if lt := lane.liveTurnSnapshot(); lt != nil {
		t.Fatalf("liveTurn not cleared: %+v", lt)
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestTaskEventPayloadEnrichment(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "task-live",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnText != nil {
				opts.OnText("chunk-one")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read")
			}
			if opts.OnText != nil {
				opts.OnText("chunk-two")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "task-rt", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Enrich",
		Prompt:   "enrich",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	evts := drainEvents(ch, 300*time.Millisecond)
	var lastSeq float64
	var lastToolCount float64
	sawChunk, sawTool := false, false
	for _, evt := range evts {
		if evt.BotID != "ops" {
			continue
		}
		switch evt.Type {
		case "task_chunk":
			var payload map[string]any
			if err := json.Unmarshal(mustJSON(evt.Payload), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["taskId"] != tk.ID {
				continue
			}
			sawChunk = true
			seq, _ := payload["seq"].(float64)
			if seq <= lastSeq {
				t.Fatalf("task_chunk seq not monotonic: %v after %v", seq, lastSeq)
			}
			if payload["createdAt"] == nil || payload["startedAt"] == nil {
				t.Fatalf("task_chunk payload missing createdAt/startedAt: %+v", payload)
			}
			lastSeq = seq
		case "task_tool_use":
			var payload map[string]any
			if err := json.Unmarshal(mustJSON(evt.Payload), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["taskId"] != tk.ID {
				continue
			}
			sawTool = true
			if toolCount, _ := payload["toolCount"].(float64); toolCount != 1 && toolCount != 2 {
				t.Fatalf("task_tool_use toolCount = %v, want 1 or 2", payload["toolCount"])
			}
			lastToolCount, _ = payload["toolCount"].(float64)
			seq, _ := payload["seq"].(float64)
			if seq <= lastSeq {
				t.Fatalf("task_tool_use seq not monotonic: %v after %v", seq, lastSeq)
			}
			lastSeq = seq
			if payload["createdAt"] == nil || payload["startedAt"] == nil {
				t.Fatalf("task_tool_use payload missing createdAt/startedAt: %+v", payload)
			}
			tools, _ := payload["tools"].([]any)
			if lastToolCount == 2 && (len(tools) != 1 || tools[0] != "read×2") {
				t.Fatalf("task_tool_use tools = %+v, want [read×2]", payload["tools"])
			}
		}
	}
	if lastToolCount != 2 {
		t.Fatalf("final task_tool_use toolCount = %v, want 2", lastToolCount)
	}
	if !sawChunk || !sawTool {
		t.Fatalf("missing task events: chunk=%v tool=%v", sawChunk, sawTool)
	}
}
