package hub

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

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

func (m *liveTurnMockHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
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
		select {
		case <-m.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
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
	if lt.ToolCount != 1 || lt.LastTool != "read" || len(lt.Tools) != 1 || lt.Tools[0] != "read" {
		t.Fatalf("unexpected liveTurn tools: %+v", lt)
	}
	if lt.Text != "hello \nworld" {
		t.Fatalf("unexpected liveTurn text: %q", lt.Text)
	}

	close(m.release)
	<-sendDone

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
	if chunkIdx > replyIdx || toolIdx > replyIdx {
		t.Fatalf("live events after terminal reply: chunk=%d tool=%d reply=%d", chunkIdx, toolIdx, replyIdx)
	}
	if clearedIdx != -1 && clearedIdx < toolIdx {
		t.Fatalf("cleared bot_status (idx %d) arrived before tool_use (idx %d)", clearedIdx, toolIdx)
	}
	if clearedStatus != nil && clearedStatus.Busy && clearedStatus.LiveTurn == nil && clearedIdx < replyIdx {
		_ = clearedStatus
	}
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

	h.liveAppendText(lane, "ab")
	select {
	case evt := <-ch:
		t.Fatalf("chunk flushed too early: %+v", evt)
	case <-time.After(20 * time.Millisecond):
	}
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

	persisted, err := h.ListTaskEvents(tk.ID, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	persistedBySeq := make(map[int64]string, len(persisted))
	for _, pe := range persisted {
		persistedBySeq[pe.Seq] = pe.EventType
	}
	for _, evt := range evts {
		if evt.BotID != "ops" || (evt.Type != "task_chunk" && evt.Type != "task_tool_use") {
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal(mustJSON(evt.Payload), &payload)
		if payload["taskId"] != tk.ID {
			continue
		}
		seq := int64(payload["seq"].(float64))
		wantType := state.TaskEventChunk
		if evt.Type == "task_tool_use" {
			wantType = state.TaskEventToolUse
		}
		if gotType, ok := persistedBySeq[seq]; !ok || gotType != wantType {
			t.Fatalf("SSE %s seq=%d did not match SQLite bot_task_events (got %q ok=%v)", evt.Type, seq, gotType, ok)
		}
	}
}

func TestLiveTurnStepCapFormattedToolsAndNewlineBoundaries(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-cap", 1, h.now())

	h.emitLiveToolStep(lane, "alpha", "init")
	h.liveAppendText(lane, "line1")
	h.emitLiveToolStep(lane, "alpha", "read")
	h.liveAppendText(lane, "line2\n")
	h.emitLiveToolStep(lane, "alpha", "read")
	h.liveAppendText(lane, "line3")
	h.emitLiveToolStep(lane, "alpha", "bash")
	h.liveAppendText(lane, "\nline4")

	for i := 0; i < 148; i++ {
		h.emitLiveToolStep(lane, "alpha", "read")
	}
	for i := 0; i < 73; i++ {
		h.emitLiveToolStep(lane, "alpha", "bash")
	}

	snap := lane.liveTurnSnapshot()
	if snap == nil {
		t.Fatal("expected active liveTurn snapshot")
	}
	if snap.Text != "line1\nline2\nline3\nline4" {
		t.Fatalf("unexpected newline boundary text: %q", snap.Text)
	}
	if snap.ToolCount != 225 {
		t.Fatalf("ToolCount = %d, want 225", snap.ToolCount)
	}
	if len(snap.Steps) != liveStepsMax {
		t.Fatalf("len(Steps) = %d, want capped at %d", len(snap.Steps), liveStepsMax)
	}
	if snap.Steps[0].Seq != 26 || snap.Steps[len(snap.Steps)-1].Seq != 225 {
		t.Fatalf("step seq window = [%d..%d], want [26..225]", snap.Steps[0].Seq, snap.Steps[len(snap.Steps)-1].Seq)
	}
	wantTools := []string{"init", "read×150", "bash×74"}
	if strings.Join(snap.Tools, ",") != strings.Join(wantTools, ",") {
		t.Fatalf("BotStatus liveTurn.Tools = %v, want %v", snap.Tools, wantTools)
	}

	h.endLiveTurn(lane)
	_ = drainEvents(ch, 50*time.Millisecond)
}

func TestTaskLiveTextHydrationCoalescingAndMonotonicSeqAcrossFollowUp(t *testing.T) {
	t.Parallel()
	turnNum := 0
	midFlight := make(chan struct{})
	release := make(chan struct{})
	th := &taskTestHarness{
		kind: "task-live-hydrate",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			turnNum++
			if turnNum == 1 {
				opts.OnText("par")
				opts.OnText("t1")
				opts.OnToolUse("read")
				opts.OnText("part2")
				close(midFlight)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "t-rt", Text: "turn1-done"}, nil
			}
			opts.OnToolUse("edit")
			opts.OnText("turn2-chunk")
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "t-rt", Text: "turn2-done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Hydrate",
		Prompt:   "first",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}

	<-midFlight

	liveTask, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if liveTask.LiveText != "part1\npart2" {
		t.Fatalf("mid-flight GetTask LiveText = %q, want %q", liveTask.LiveText, "part1\npart2")
	}
	if len(liveTask.Tools) != 1 || liveTask.Tools[0] != "read" {
		t.Fatalf("mid-flight GetTask Tools = %v, want [read]", liveTask.Tools)
	}
	listed, err := h.ListTasks("ops", state.TaskListFilter{Limit: 10})
	if err != nil || len(listed) == 0 || listed[0].LiveText != "part1\npart2" {
		t.Fatalf("mid-flight ListTasks missing LiveText: %+v err=%v", listed, err)
	}

	close(release)
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	doneTask, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if doneTask.LiveText != "" {
		t.Fatalf("expected cleared LiveText after completion, got %q", doneTask.LiveText)
	}

	t1Events, err := h.ListTaskEvents(tk.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var chunkTexts []string
	var t1MaxSeq int64
	for _, ev := range t1Events {
		if ev.Seq > t1MaxSeq {
			t1MaxSeq = ev.Seq
		}
		if ev.EventType == state.TaskEventChunk {
			if m, ok := ev.Payload.(map[string]any); ok {
				chunkTexts = append(chunkTexts, m["chunk"].(string))
			}
		}
	}
	if len(chunkTexts) != 2 || chunkTexts[0] != "part1" || chunkTexts[1] != "\npart2" {
		t.Fatalf("expected coalesced turn1 chunks [part1, \\npart2], got %q", chunkTexts)
	}

	_ = drainEvents(ch, 150*time.Millisecond)
	if _, err := h.SendToTask(context.Background(), tk.ID, "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}
	t2SSE := drainEvents(ch, 200*time.Millisecond)
	sawT2Tool, sawT2Chunk := false, false
	for _, evt := range t2SSE {
		if evt.Type != "task_tool_use" && evt.Type != "task_chunk" {
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal(mustJSON(evt.Payload), &payload)
		if payload["taskId"] != tk.ID {
			continue
		}
		seq := int64(payload["seq"].(float64))
		if seq <= t1MaxSeq {
			t.Fatalf("follow-up SSE %s seq=%d did not continue past turn 1 maxSeq=%d", evt.Type, seq, t1MaxSeq)
		}
		if evt.Type == "task_tool_use" {
			sawT2Tool = true
		}
		if evt.Type == "task_chunk" {
			sawT2Chunk = true
		}
	}
	if !sawT2Tool || !sawT2Chunk {
		t.Fatalf("missing turn 2 SSE events: tool=%v chunk=%v", sawT2Tool, sawT2Chunk)
	}
}

func TestTaskIsolatedTempDirClearsAttachmentWorkspacePath(t *testing.T) {
	t.Parallel()
	var gotIsolated, gotCurrent []harness.Attachment
	th := &taskTestHarness{
		kind: "task-att",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "isolated") {
				gotIsolated = append([]harness.Attachment(nil), opts.Attachments...)
			} else {
				gotCurrent = append([]harness.Attachment(nil), opts.Attachments...)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)

	att := harness.Attachment{
		ID:            "m1",
		Kind:          "image",
		Name:          "shot.png",
		Path:          "/abs/path/workspaces/ops/.uploads/shot.png",
		WorkspacePath: ".uploads/shot.png",
	}

	isoTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:       "ops",
		Title:       "IsoAtt",
		Prompt:      "check isolated",
		Isolation:   state.TaskIsolationTempDir,
		Delivery:    state.TaskDeliverySilent,
		Attachments: []harness.Attachment{att},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), isoTask.ID); err != nil {
		t.Fatal(err)
	}
	if len(gotIsolated) != 1 || gotIsolated[0].WorkspacePath != "" || gotIsolated[0].Path != att.Path {
		t.Fatalf("isolated task attachments = %+v, want WorkspacePath cleared and Path preserved", gotIsolated)
	}
	if att.WorkspacePath != ".uploads/shot.png" {
		t.Fatalf("caller attachment mutated: %+v", att)
	}

	curTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:       "ops",
		Title:       "CurAtt",
		Prompt:      "check current",
		Isolation:   state.TaskIsolationCurrent,
		Delivery:    state.TaskDeliverySilent,
		Attachments: []harness.Attachment{att},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), curTask.ID); err != nil {
		t.Fatal(err)
	}
	if len(gotCurrent) != 1 || gotCurrent[0].WorkspacePath != ".uploads/shot.png" {
		t.Fatalf("current-isolation task attachments = %+v, want WorkspacePath preserved", gotCurrent)
	}
}

func TestLiveTurnThoughtProsePlanAndOrcaSplit(t *testing.T) {
	t.Parallel()
	bigPostTool := "Final report: " + strings.Repeat("verified-item ", 400)
	th := &taskTestHarness{
		kind: "orca-split",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnThought != nil {
				opts.OnThought("**Inspecting catalog**\nCatalog registration missing the new study module.")
			}
			if opts.OnPlan != nil {
				opts.OnPlan(harness.PlanProgress{Done: 1, Total: 3, Current: "Register module"})
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
			}
			if opts.OnText != nil {
				opts.OnText("Found the missing registration, updating catalog now.")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("edit_file")
			}
			if opts.OnText != nil {
				opts.OnText(bigPostTool)
			}
			// Simulate ACP-style concatenated res.Text (pre-tool + post-tool).
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  "Found the missing registration, updating catalog now.\n" + bigPostTool,
			}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "orca-split", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	if _, err := h.Send(context.Background(), "alpha", "fix catalog", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}

	evts := drainEvents(ch, 200*time.Millisecond)
	var sawPlan bool
	var maxSegSeq float64
	for _, evt := range evts {
		if evt.Type == "turn_plan" {
			sawPlan = true
		}
		if evt.Type == "turn_chunk" {
			var p map[string]any
			if json.Unmarshal(mustJSON(evt.Payload), &p) == nil {
				if v, ok := p["segmentSeq"].(float64); ok && v > maxSegSeq {
					maxSegSeq = v
				}
			}
		}
	}
	if !sawPlan {
		t.Fatalf("expected turn_plan event in SSE stream")
	}
	if maxSegSeq < 3 {
		t.Fatalf("expected >=3 interim segments (thought -> pre-tool prose -> post-tool prose), got maxSegSeq=%v", maxSegSeq)
	}

	msgs, err := h.Messages("alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	// Expected visible sequence: user -> agent_reply (tools + pre-tool trace) -> assistant (untruncated post-tool finalText).
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user, agent_reply, assistant), got %d: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != "agent_reply" || len(msgs[1].Tools) != 2 || !strings.Contains(msgs[1].Text, "Found the missing registration") {
		t.Fatalf("unexpected agent_reply: %+v", msgs[1])
	}
	if msgs[2].Role != "assistant" || msgs[2].Text != strings.TrimSpace(bigPostTool) {
		t.Fatalf("expected untruncated post-tool prose promoted to assistant (len=%d), got role=%q len=%d", len(strings.TrimSpace(bigPostTool)), msgs[2].Role, len(msgs[2].Text))
	}
}

func TestLiveTurnNoReplyStaysSilent(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "no-reply",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "no-reply", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	if _, err := h.Send(context.Background(), "alpha", "noted", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	msgs, err := h.Messages("alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Role != "user" {
		t.Fatalf("NO_REPLY turn must emit no visible assistant/agent_reply bubble, got %+v", msgs)
	}
}

func TestQueuedSameSessionTurnReassignedAndBroadcast(t *testing.T) {
	t.Parallel()
	turn1Started := make(chan struct{})
	releaseTurn1 := make(chan struct{})
	var callNum int
	th := &taskTestHarness{
		kind: "queue-turn",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			callNum++
			if callNum == 1 {
				close(turn1Started)
				<-releaseTurn1
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-1", Text: "first done"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-1", Text: "second done"}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "queue-turn", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	done1 := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "alpha", "first prompt", SendOptions{Source: "web"})
		done1 <- err
	}()
	<-turn1Started

	done2 := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "alpha", "second prompt", SendOptions{Source: "web"})
		done2 <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sts, _ := h.Status("alpha")
		if len(sts) == 1 && sts[0].Queued == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(releaseTurn1)
	if err := <-done1; err != nil {
		t.Fatal(err)
	}
	if err := <-done2; err != nil {
		t.Fatal(err)
	}

	msgs, err := h.Messages("alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	var secondUser state.ChatMessage
	for _, m := range msgs {
		if m.Role == "user" && m.Text == "second prompt" {
			secondUser = m
			break
		}
	}
	if secondUser.ID == "" || secondUser.Turn != 2 {
		t.Fatalf("expected queued second user prompt reassigned to turn=2, got %+v", secondUser)
	}

	evts := drainEvents(ch, 200*time.Millisecond)
	var sawTurn2 bool
	for _, ev := range evts {
		if ev.Type != "message_updated" && ev.Type != "message" {
			continue
		}
		var m state.ChatMessage
		if json.Unmarshal(mustJSON(ev.Payload), &m) == nil && m.ID == secondUser.ID && m.Turn == 2 {
			sawTurn2 = true
			break
		}
	}
	if !sawTurn2 {
		t.Fatalf("expected message or message_updated SSE for queued user prompt %s turn=2", secondUser.ID)
	}
}

func TestResetSessionDrainsQueuedTurns(t *testing.T) {
	t.Parallel()
	turn1Started := make(chan struct{})
	var executed []string
	var mu sync.Mutex
	th := &taskTestHarness{
		kind: "reset-drain",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			executed = append(executed, opts.Prompt)
			mu.Unlock()
			if opts.Prompt == "first" {
				close(turn1Started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-2", Text: "ok"}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "reset-drain", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	go func() {
		_, _ = h.Send(context.Background(), "alpha", "first", SendOptions{Source: "web"})
	}()
	<-turn1Started

	errCh := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "alpha", "stale queued", SendOptions{Source: "web"})
		errCh <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sts, _ := h.Status("alpha")
		if len(sts) == 1 && sts[0].Queued == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, _, err := h.ResetSession("alpha"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatalf("expected queued turn cancelled by ResetSession, got nil error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for drained queued turn")
	}

	mu.Lock()
	defer mu.Unlock()
	for _, p := range executed {
		if p == "stale queued" {
			t.Fatalf("queued turn from pre-reset session must not execute after ResetSession, executed=%v", executed)
		}
	}
}

func TestLiveTurnAsyncWakeupTextBreakSplitsWaitingProse(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "wakeup-split",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnToolUse != nil {
				opts.OnToolUse("run_command")
			}
			if opts.OnText != nil {
				opts.OnText("Waiting for eagle_say.py to finish.")
			}
			if opts.OnTextBreak != nil {
				opts.OnTextBreak()
			}
			if opts.OnText != nil {
				opts.OnText("\n\n12-13 14:00 Daily Report")
			}
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  "12-13 14:00 Daily Report",
			}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "wakeup-split", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	if _, err := h.Send(context.Background(), "alpha", "run report", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}

	msgs, err := h.Messages("alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user, agent_reply, assistant), got %d: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != "agent_reply" || msgs[1].Text != "Waiting for eagle_say.py to finish." {
		t.Fatalf("unexpected process trace agent_reply: %+v", msgs[1])
	}
	if msgs[2].Role != "assistant" || msgs[2].Text != "12-13 14:00 Daily Report" {
		t.Fatalf("unexpected final assistant message: %+v", msgs[2])
	}
}

func TestLiveTurnTrailingNoReplyRecoversPriorSubstantiveProse(t *testing.T) {
	t.Parallel()
	longReply := "Completed full setup and verification.\n\n" + strings.Repeat("detail-line-1234567890 ", 260) + "END_MARKER"
	th := &taskTestHarness{
		kind: "wakeup-noreply-recover",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnThought != nil {
				opts.OnThought("Inspecting host configuration.")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("run_command")
			}
			if opts.OnText != nil {
				opts.OnText(longReply)
			}
			if opts.OnTextBreak != nil {
				opts.OnTextBreak()
			}
			if opts.OnText != nil {
				opts.OnText("NO_REPLY")
			}
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  "NO_REPLY",
			}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "wakeup-noreply-recover", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	res, err := h.Send(context.Background(), "alpha", "configure pi and plugin", SendOptions{Source: "mobile"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != longReply {
		t.Fatalf("expected TurnResult.Text to recover full reply (len=%d), got len=%d text=%q", len(longReply), len(res.Text), res.Text)
	}

	msgs, err := h.Messages("alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user, agent_reply, assistant), got %d: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != "agent_reply" {
		t.Fatalf("expected msgs[1] to be agent_reply, got %+v", msgs[1])
	}
	if strings.Contains(msgs[1].Text, "NO_REPLY") || strings.Contains(msgs[1].Text, "Completed full setup") {
		t.Fatalf("process trace must not duplicate final reply or leak NO_REPLY: %q", msgs[1].Text)
	}
	if msgs[2].Role != "assistant" || msgs[2].Text != longReply {
		t.Fatalf("expected untruncated recovered reply in assistant bubble (len=%d), got role=%q len=%d", len(longReply), msgs[2].Role, len(msgs[2].Text))
	}
}

func TestLiveTurnToolWorkThenNoReplyEmitsFallbackNotice(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "tools-then-noreply",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnToolUse != nil {
				opts.OnToolUse("run_command")
			}
			if opts.OnText != nil {
				opts.OnText("NO_REPLY")
			}
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  "NO_REPLY",
			}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "tools-then-noreply", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	if _, err := h.Send(context.Background(), "alpha", "do work", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}

	msgs, err := h.Messages("alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user, agent_reply, system), got %d: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != "agent_reply" || len(msgs[1].Tools) != 1 {
		t.Fatalf("expected tool trace in agent_reply, got %+v", msgs[1])
	}
	if msgs[2].Role != "system" || msgs[2].Text != "No response returned." {
		t.Fatalf("expected fallback system notice, got %+v", msgs[2])
	}
}

func TestLiveTurnOutboundSendThenNoReplyStaysQuiet(t *testing.T) {
	t.Parallel()
	var h *Hub
	th := &taskTestHarness{
		kind: "send-then-noreply",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnToolUse != nil {
				opts.OnToolUse("send_message")
			}
			if _, err := h.SendOutboundMessage(opts.Bot.ID, "Delivered via tool", nil); err != nil {
				return nil, err
			}
			return &harness.TurnResult{
				BotID: opts.Bot.ID,
				Text:  "`NO_REPLY`",
			}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "send-then-noreply", Model: "m1"},
		},
	}
	h = New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	if _, err := h.Send(context.Background(), "alpha", "send file", SendOptions{Source: "mobile"}); err != nil {
		t.Fatal(err)
	}

	msgs, err := h.Messages("alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages (user, assistant from send_message), got %d: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != "assistant" || msgs[1].Text != "Delivered via tool" {
		t.Fatalf("unexpected outbound message: %+v", msgs[1])
	}
}

func TestLiveTurnDeltaSegmentsAndPreMarshaledSSEEquivalence(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-delta", 1, h.now())

	h.liveAppendText(lane, "seg one")
	h.emitLiveToolStep(lane, "alpha", "read")
	h.liveAppendText(lane, strings.Repeat("a", 600))
	h.liveAppendText(lane, strings.Repeat("b", 600))
	h.endLiveTurn(lane)

	evts := drainEvents(ch, 200*time.Millisecond)
	segCarrierCount := 0
	for _, evt := range evts {
		if evt.Type != "turn_chunk" {
			continue
		}
		var p map[string]any
		if err := json.Unmarshal(mustJSON(evt.Payload), &p); err != nil {
			t.Fatal(err)
		}
		if segs, ok := p["segments"].([]any); ok && len(segs) > 0 {
			segCarrierCount++
			if len(segs) != 1 {
				t.Fatalf("expected delta segment count 1, got %d", len(segs))
			}
		}
	}
	if segCarrierCount != 1 {
		t.Fatalf("expected archived segment emitted once as delta, got %d events carrying segments", segCarrierCount)
	}

	sample := Event{
		Seq:   42,
		Type:  "turn_chunk",
		BotID: "alpha",
		Payload: map[string]any{
			"chunk": "hello\nworld",
			"seq":   1,
		},
	}
	wantWire, err := EncodeSSEFrameWithEpoch("ep123", sample)
	if err != nil {
		t.Fatal(err)
	}
	suffix, err := preMarshalEventSuffix(sample)
	if err != nil {
		t.Fatal(err)
	}
	gotWire := buildSSEFrameFromSuffix("ep123", sample.Seq, sample.Type, suffix)
	if string(gotWire) != string(wantWire) {
		t.Fatalf("pre-marshaled SSE mismatch:\ngot:  %q\nwant: %q", string(gotWire), string(wantWire))
	}
}
