package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type liveTurnMockHarness struct {
	emitted, release chan struct{}
}

func (m *liveTurnMockHarness) Kind() string                             { return "mock-live" }
func (m *liveTurnMockHarness) Label() string                            { return "mock-live" }
func (m *liveTurnMockHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (m *liveTurnMockHarness) Close()                                   {}
func (m *liveTurnMockHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	tbIf(opts.OnText != nil, func() { opts.OnText("hello ") })
	tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read") })
	tbIf(opts.OnText != nil, func() { opts.OnText("world") })
	tbIf(m.emitted != nil, func() { m.emitted <- struct{}{} })
	if m.release != nil {
		select {
		case <-m.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "live-rt", Provider: "mock", Model: opts.Bot.Model, Text: "final reply", Usage: harness.Usage{InputTokens: 10}}, nil
}
func newLiveTurnTestHub(t *testing.T, m *liveTurnMockHarness) *Hub {
	t.Helper()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(m)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "mock-live", Model: "m1"}}}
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
	tbFailIf(t, err != nil || len(sts) != 1, "Status mid-flight: %v %v", sts, err)
	lt := sts[0].LiveTurn
	tbLazyF(t, lt == nil, "expected liveTurn on status mid-flight, got %+v", func() []any { return []any{sts[0]} })
	tbFailIf(t, lt.SessionID == "" || lt.Turn != 1 || lt.TurnID == "" || lt.StartedAt == 0, "unexpected liveTurn identity: %+v", lt)
	tbLazyF(t, len(lt.Steps) != 1 || lt.Steps[0].Kind != "tool" || lt.Steps[0].Tool != "read" || lt.Steps[0].Seq != 1, "unexpected liveTurn steps: %+v", func() []any { return []any{lt.Steps} })
	tbFailIf(t, lt.ToolCount != 1 || lt.LastTool != "read" || len(lt.Tools) != 1 || lt.Tools[0] != "read", "unexpected liveTurn tools: %+v", lt)
	tbFailIf(t, lt.Text != "hello \nworld", "unexpected liveTurn text: %q", lt.Text)
	close(m.release)
	<-sendDone
	sts, err = h.Status("alpha")
	tbFailIf(t, err != nil || len(sts) != 1 || sts[0].LiveTurn != nil, "expected liveTurn cleared after turn: %+v err=%v", sts, err)
	evts := drainEvents(ch, 300*time.Millisecond)
	var chunkIdx, toolIdx, replyIdx, clearedIdx int = -1, -1, -1, -1
	var toolPayload, chunkPayload map[string]any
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
				tbIf(json.Unmarshal(mustJSON(evt.Payload), &msg) == nil && msg.Text == "final reply", func() { replyIdx = i })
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
	tbFailIf(t, chunkIdx == -1, "no turn_chunk event emitted: %+v", evts)
	tbFailIf(t, chunkPayload["chunk"] != "hello ", "unexpected first chunk payload: %+v", chunkPayload)
	tbFailIf(t, chunkPayload["turnId"] == nil || chunkPayload["sessionId"] == nil || chunkPayload["startedAt"] == nil, "turn_chunk payload missing identity fields: %+v", chunkPayload)
	tbFailIf(t, toolIdx == -1, "no tool_use event emitted")
	for _, key := range []string{"turnId", "sessionId", "turn", "seq", "createdAt", "startedAt", "tools", "toolCount"} {
		if _, ok := toolPayload[key]; !ok {
			t.Fatalf("tool_use payload missing %q: %+v", key, toolPayload)
		}
	}
	tbFailIf(t, toolPayload["toolCount"].(float64) != 1 || toolPayload["tool"] != "read", "unexpected tool_use payload: %+v", toolPayload)
	tbFailIf(t, replyIdx == -1, "terminal reply event missing: %+v", evts)
	tbFailIf(t, chunkIdx > replyIdx || toolIdx > replyIdx, "live events after terminal reply: chunk=%d tool=%d reply=%d", chunkIdx, toolIdx, replyIdx)
	tbFailIf(t, clearedIdx != -1 && clearedIdx < toolIdx, "cleared bot_status (idx %d) arrived before tool_use (idx %d)", clearedIdx, toolIdx)
	tbIf(clearedStatus != nil && clearedStatus.Busy && clearedStatus.LiveTurn == nil && clearedIdx < replyIdx, func() { _ = clearedStatus })
	for i, evt := range evts {
		if evt.Type == "bot_status" && i > replyIdx {
			var st BotStatus
			tbFailIf(t, json.Unmarshal(mustJSON(evt.Payload), &st) == nil && st.LiveTurn != nil, "bot_status after terminal reply still has liveTurn at idx %d", i)
		}
	}
}
func TestLiveTurnOmittedForNonUserSource(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "scheduled job", SendOptions{Source: "schedule:daily"})))
	evts := drainEvents(ch, 300*time.Millisecond)
	for _, evt := range evts {
		tbFailIf(t, evt.Type == "turn_chunk", "turn_chunk emitted for non-user source: %+v", evt)
		if evt.Type == "bot_status" {
			var st BotStatus
			tbLazyF(t, json.Unmarshal(mustJSON(evt.Payload), &st) == nil && st.LiveTurn != nil, "bot_status carries liveTurn for non-user source: %+v", func() []any { return []any{st.LiveTurn} })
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
		tbFailIf(t, evt.Type != "turn_chunk", "expected immediate leading-edge turn_chunk, got %s", evt.Type)
		var lead map[string]any
		_ = json.Unmarshal(mustJSON(evt.Payload), &lead)
		tbFailIf(t, lead["chunk"] != "ab", "unexpected leading-edge chunk: %v", lead["chunk"])
	case <-time.After(100 * time.Millisecond):
		t.Fatal("expected immediate leading-edge chunk flush")
	}
	h.liveAppendText(lane, "cd")
	h.liveAppendText(lane, "ef")
	evt := <-ch
	tbFailIf(t, evt.Type != "turn_chunk", "expected turn_chunk, got %s", evt.Type)
	var payload map[string]any
	_ = json.Unmarshal(mustJSON(evt.Payload), &payload)
	tbFailIf(t, payload["chunk"] != "cdef", "unexpected coalesced trailing chunk: %v", payload["chunk"])
	big := strings.Repeat("x", 600)
	h.liveAppendText(lane, big)
	select {
	case evt := <-ch:
		tbFailIf(t, evt.Type != "turn_chunk", "expected turn_chunk for large chunk, got %s", evt.Type)
	default:
		t.Fatal("expected immediate flush for large chunk")
	}
	h.startLiveTurn(lane, "sess-2", 2, h.now())
	for i := 0; i < 200; i++ {
		h.liveAppendText(lane, strings.Repeat("x", 600))
	}
	lane.liveMu.Lock()
	lane.live.syncTextLocked()
	text := lane.live.Text
	lane.liveMu.Unlock()
	tbFailIf(t, len(text) > liveTextMaxBytes, "live text exceeded cap: %d", len(text))
	for i := range text {
		tbFailIf(t, text[i] == 0, "live text contains NUL at %d", i)
	}
	h.endLiveTurn(lane)
	if snap := lane.liveTurnSnapshot(); snap != nil {
		t.Fatalf("liveTurn not cleared: %+v", snap)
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
			tbIf(opts.OnText != nil, func() { opts.OnText("chunk-one") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read") })
			tbIf(opts.OnText != nil, func() { opts.OnText("chunk-two") })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "task-rt", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)
	tk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "Enrich", Prompt: "enrich", Delivery: state.TaskDeliverySilent}))(t)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	evts := drainEvents(ch, 300*time.Millisecond)
	var lastSeq, lastToolCount float64
	sawChunk, sawTool := false, false
	for _, evt := range evts {
		if evt.BotID != "ops" {
			continue
		}
		switch evt.Type {
		case "task_chunk":
			var payload map[string]any
			tbMust(t, json.Unmarshal(mustJSON(evt.Payload), &payload))
			if payload["taskId"] != tk.ID {
				continue
			}
			sawChunk = true
			seq, _ := payload["seq"].(float64)
			tbFailIf(t, seq <= lastSeq, "task_chunk seq not monotonic: %v after %v", seq, lastSeq)
			tbFailIf(t, payload["createdAt"] == nil || payload["startedAt"] == nil, "task_chunk payload missing createdAt/startedAt: %+v", payload)
			lastSeq = seq
		case "task_tool_use":
			var payload map[string]any
			tbMust(t, json.Unmarshal(mustJSON(evt.Payload), &payload))
			if payload["taskId"] != tk.ID {
				continue
			}
			sawTool = true
			if toolCount, _ := payload["toolCount"].(float64); toolCount != 1 && toolCount != 2 {
				t.Fatalf("task_tool_use toolCount = %v, want 1 or 2", payload["toolCount"])
			}
			lastToolCount, _ = payload["toolCount"].(float64)
			seq, _ := payload["seq"].(float64)
			tbFailIf(t, seq <= lastSeq, "task_tool_use seq not monotonic: %v after %v", seq, lastSeq)
			lastSeq = seq
			tbFailIf(t, payload["createdAt"] == nil || payload["startedAt"] == nil, "task_tool_use payload missing createdAt/startedAt: %+v", payload)
			tools, _ := payload["tools"].([]any)
			tbLazyF(t, lastToolCount == 2 && (len(tools) != 1 || tools[0] != "read×2"), "task_tool_use tools = %+v, want [read×2]", func() []any { return []any{payload["tools"]} })
		}
	}
	tbFailIf(t, lastToolCount != 2, "final task_tool_use toolCount = %v, want 2", lastToolCount)
	tbFailIf(t, !sawChunk || !sawTool, "missing task events: chunk=%v tool=%v", sawChunk, sawTool)
	persisted := tbVal(h.ListTaskEvents(tk.ID, 0, 200))(t)
	persistedBySeq := make(map[int64]string, len(persisted))
	for _, pe := range persisted {
		persistedBySeq[pe.Seq] = pe.EventType
	}
	for _, evt := range evts {
		if evt.BotID != "ops" || (evt.Type != "task_chunk" && evt.Type != "task_tool_use") {
			continue
		}
		var payload map[string]any
		if _ = json.Unmarshal(mustJSON(evt.Payload), &payload); payload["taskId"] != tk.ID {
			continue
		}
		seq, wantType := int64(payload["seq"].(float64)), state.TaskEventChunk
		tbIf(evt.Type == "task_tool_use", func() { wantType = state.TaskEventToolUse })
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
	tbFailNowIf(t, snap == nil, "expected active liveTurn snapshot")
	tbFailIf(t, snap.Text != "line1\nline2\nline3\nline4", "unexpected newline boundary text: %q", snap.Text)
	tbFailIf(t, snap.ToolCount != 225, "ToolCount = %d, want 225", snap.ToolCount)
	tbLazyF(t, len(snap.Steps) != liveStepsMax, "len(Steps) = %d, want capped at %d", func() []any { return []any{len(snap.Steps), liveStepsMax} })
	tbLazyF(t, snap.Steps[0].Seq != 26 || snap.Steps[len(snap.Steps)-1].Seq != 225, "step seq window = [%d..%d], want [26..225]", func() []any { return []any{snap.Steps[0].Seq, snap.Steps[len(snap.Steps)-1].Seq} })
	if wantTools := []string{"init", "read×150", "bash×74"}; strings.Join(snap.Tools, ",") != strings.Join(wantTools, ",") {
		t.Fatalf("BotStatus liveTurn.Tools = %v, want %v", snap.Tools, wantTools)
	}
	h.endLiveTurn(lane)
	_ = drainEvents(ch, 50*time.Millisecond)
}
func TestTaskLiveTextHydrationCoalescingAndMonotonicSeqAcrossFollowUp(t *testing.T) {
	t.Parallel()
	turnNum, midFlight, release := 0, make(chan struct{}), make(chan struct{})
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
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "Hydrate", Prompt: "first", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	<-midFlight
	liveTask, err := h.GetTask(tk.ID)
	tbMust(t, err)
	tbFailIf(t, liveTask.LiveText != "part1\npart2", "mid-flight GetTask LiveText = %q, want %q", liveTask.LiveText, "part1\npart2")
	tbLazyF(t, len(liveTask.Tools) != 1 || liveTask.Tools[0] != "read", "mid-flight GetTask Tools = %v, want [read]", func() []any { return []any{liveTask.Tools} })
	listed, err := h.ListTasks("ops", state.TaskListFilter{Limit: 10})
	tbFailIf(t, err != nil || len(listed) == 0 || listed[0].LiveText != "part1\npart2", "mid-flight ListTasks missing LiveText: %+v err=%v", listed, err)
	close(release)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	doneTask := tbVal(h.GetTask(tk.ID))(t)
	tbFailIf(t, doneTask.LiveText != "", "expected cleared LiveText after completion, got %q", doneTask.LiveText)
	t1Events := tbVal(h.ListTaskEvents(tk.ID, 0, 100))(t)
	var chunkTexts []string
	var t1MaxSeq int64
	for _, ev := range t1Events {
		tbIf(ev.Seq > t1MaxSeq, func() { t1MaxSeq = ev.Seq })
		if ev.EventType == state.TaskEventChunk {
			if m, ok := ev.Payload.(map[string]any); ok {
				chunkTexts = append(chunkTexts, m["chunk"].(string))
			}
		}
	}
	validLeading := len(chunkTexts) == 3 && chunkTexts[0] == "par" && chunkTexts[1] == "t1" && chunkTexts[2] == "\npart2"
	validCoalesced := len(chunkTexts) == 2 && chunkTexts[0] == "part1" && chunkTexts[1] == "\npart2"
	tbFailIf(t, !validLeading && !validCoalesced, "expected leading-edge [par, t1, \\npart2] or coalesced [part1, \\npart2] turn1 chunks, got %q", chunkTexts)
	_ = drainEvents(ch, 150*time.Millisecond)
	tbMust(t, tbDrop1(h.SendToTask(context.Background(), tk.ID, "second")))
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	t2SSE, sawT2Tool, sawT2Chunk := drainEvents(ch, 200*time.Millisecond), false, false
	for _, evt := range t2SSE {
		if evt.Type != "task_tool_use" && evt.Type != "task_chunk" {
			continue
		}
		var payload map[string]any
		if _ = json.Unmarshal(mustJSON(evt.Payload), &payload); payload["taskId"] != tk.ID {
			continue
		}
		if seq := int64(payload["seq"].(float64)); seq <= t1MaxSeq {
			t.Fatalf("follow-up SSE %s seq=%d did not continue past turn 1 maxSeq=%d", evt.Type, seq, t1MaxSeq)
		}
		tbIf(evt.Type == "task_tool_use", func() { sawT2Tool = true })
		tbIf(evt.Type == "task_chunk", func() { sawT2Chunk = true })
	}
	tbFailIf(t, !sawT2Tool || !sawT2Chunk, "missing turn 2 SSE events: tool=%v chunk=%v", sawT2Tool, sawT2Chunk)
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
	att := harness.Attachment{ID: "m1", Kind: "image", Name: "shot.png", Path: "/abs/path/workspaces/ops/.uploads/shot.png", WorkspacePath: ".uploads/shot.png"}
	isoTask := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "IsoAtt", Prompt: "check isolated", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent, Attachments: []harness.Attachment{att}}))(t)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), isoTask.ID)))
	tbFailIf(t, len(gotIsolated) != 1 || gotIsolated[0].WorkspacePath != "" || gotIsolated[0].Path != att.Path, "isolated task attachments = %+v, want WorkspacePath cleared and Path preserved", gotIsolated)
	tbFailIf(t, att.WorkspacePath != ".uploads/shot.png", "caller attachment mutated: %+v", att)
	curTask := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "CurAtt", Prompt: "check current", Isolation: state.TaskIsolationCurrent, Delivery: state.TaskDeliverySilent, Attachments: []harness.Attachment{att}}))(t)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), curTask.ID)))
	tbFailIf(t, len(gotCurrent) != 1 || gotCurrent[0].WorkspacePath != ".uploads/shot.png", "current-isolation task attachments = %+v, want WorkspacePath preserved", gotCurrent)
}
func TestLiveTurnThoughtProsePlanAndOrcaSplit(t *testing.T) {
	t.Parallel()
	bigPostTool := "Final report: " + strings.Repeat("verified-item ", 400)
	th := &taskTestHarness{
		kind: "orca-split",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnThought != nil, func() { opts.OnThought("**Inspecting catalog**\nCatalog registration missing the new study module.") })
			tbIf(opts.OnPlan != nil, func() { opts.OnPlan(harness.PlanProgress{Done: 1, Total: 3, Current: "Register module"}) })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
			tbIf(opts.OnText != nil, func() { opts.OnText("Found the missing registration, updating catalog now.") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("edit_file") })
			tbIf(opts.OnText != nil, func() { opts.OnText(bigPostTool) })
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Found the missing registration, updating catalog now.\n" + bigPostTool}, nil
		},
	}
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "orca-split", Model: "m1"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "fix catalog", SendOptions{Source: "web"})))
	evts := drainEvents(ch, 200*time.Millisecond)
	var sawPlan bool
	var maxSegSeq float64
	for _, evt := range evts {
		tbIf(evt.Type == "turn_plan", func() { sawPlan = true })
		if evt.Type == "turn_chunk" {
			var p map[string]any
			if json.Unmarshal(mustJSON(evt.Payload), &p) == nil {
				if v, ok := p["segmentSeq"].(float64); ok && v > maxSegSeq {
					maxSegSeq = v
				}
			}
		}
	}
	tbFailIf(t, !sawPlan, "expected turn_plan event in SSE stream")
	tbFailIf(t, maxSegSeq < 3, "expected >=3 interim segments (thought -> pre-tool prose -> post-tool prose), got maxSegSeq=%v", maxSegSeq)
	msgs := tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 2, "expected 2 visible messages (user, assistant; intermediate trace stored as internal), got %d: %+v", len(msgs), msgs)
	tbLazyF(t, msgs[1].Role != "assistant" || msgs[1].Text != strings.TrimSpace(bigPostTool), "expected untruncated post-tool prose promoted to assistant (len=%d), got role=%q len=%d", func() []any { return []any{len(strings.TrimSpace(bigPostTool)), msgs[1].Role, len(msgs[1].Text)} })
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
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "no-reply", Model: "m1"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "noted", SendOptions{Source: "web"})))
	msgs := tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 1 || msgs[0].Role != "user", "NO_REPLY turn must emit no visible assistant/agent_reply bubble, got %+v", msgs)
}
func TestQueuedSameSessionTurnReassignedAndBroadcast(t *testing.T) {
	t.Parallel()
	turn1Started, releaseTurn1 := make(chan struct{}), make(chan struct{})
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
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "queue-turn", Model: "m1"}}}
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
		if sts, _ := h.Status("alpha"); len(sts) == 1 && sts[0].Queued == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(releaseTurn1)
	tbMust(t, <-done1)
	tbMust(t, <-done2)
	msgs := tbVal(h.Messages("alpha", 20))(t)
	var secondUser state.ChatMessage
	for _, m := range msgs {
		if m.Role == "user" && m.Text == "second prompt" {
			secondUser = m
			break
		}
	}
	tbFailIf(t, secondUser.ID == "" || secondUser.Turn != 2, "expected queued second user prompt reassigned to turn=2, got %+v", secondUser)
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
	tbLazyF(t, !sawTurn2, "expected message or message_updated SSE for queued user prompt %s turn=2", func() []any { return []any{secondUser.ID} })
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
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "reset-drain", Model: "m1"}}}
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
		if sts, _ := h.Status("alpha"); len(sts) == 1 && sts[0].Queued == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbMust(t, tbDrop2(h.ResetSession("alpha")))
	select {
	case err := <-errCh:
		tbFailIf(t, err == nil, "expected queued turn cancelled by ResetSession, got nil error")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for drained queued turn")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range executed {
		tbFailIf(t, p == "stale queued", "queued turn from pre-reset session must not execute after ResetSession, executed=%v", executed)
	}
}
func TestLiveTurnAsyncWakeupTextBreakSplitsWaitingProse(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "wakeup-split",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("run_command") })
			tbIf(opts.OnText != nil, func() { opts.OnText("Waiting for eagle_say.py to finish.") })
			tbIf(opts.OnTextBreak != nil, func() { opts.OnTextBreak() })
			tbIf(opts.OnText != nil, func() { opts.OnText("\n\n12-13 14:00 Daily Report") })
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "12-13 14:00 Daily Report"}, nil
		},
	}
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "wakeup-split", Model: "m1"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "run report", SendOptions{Source: "web"})))
	msgs := tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 2, "expected 2 visible messages (user, assistant), got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[1].Role != "assistant" || msgs[1].Text != "12-13 14:00 Daily Report", "unexpected final assistant message: %+v", msgs[1])
}
func TestLiveTurnTrailingNoReplyRecoversPriorSubstantiveProse(t *testing.T) {
	t.Parallel()
	longReply := "Completed full setup and verification.\n\n" + strings.Repeat("detail-line-1234567890 ", 260) + "END_MARKER"
	th := &taskTestHarness{
		kind: "wakeup-noreply-recover",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnThought != nil, func() { opts.OnThought("Inspecting host configuration.") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("run_command") })
			tbIf(opts.OnText != nil, func() { opts.OnText(longReply) })
			tbIf(opts.OnTextBreak != nil, func() { opts.OnTextBreak() })
			tbIf(opts.OnText != nil, func() { opts.OnText("NO_REPLY") })
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
		},
	}
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "wakeup-noreply-recover", Model: "m1"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	if res := tbVal(h.Send(context.Background(), "alpha", "configure pi and plugin", SendOptions{Source: "mobile"}))(t); res.Text != longReply {
		t.Fatalf("expected TurnResult.Text to recover full reply (len=%d), got len=%d text=%q", len(longReply), len(res.Text), res.Text)
	}
	msgs := tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 2, "expected 2 visible messages (user, assistant), got %d: %+v", len(msgs), msgs)
	tbLazyF(t, msgs[1].Role != "assistant" || msgs[1].Text != longReply, "expected untruncated recovered reply in assistant bubble (len=%d), got role=%q len=%d", func() []any { return []any{len(longReply), msgs[1].Role, len(msgs[1].Text)} })
}
func TestLiveTurnToolWorkThenNoReplyEmitsFallbackNotice(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "tools-then-noreply",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("run_command") })
			tbIf(opts.OnText != nil, func() { opts.OnText("NO_REPLY") })
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
		},
	}
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "tools-then-noreply", Model: "m1"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "do work", SendOptions{Source: "web"})))
	msgs := tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 2, "expected 2 visible messages (user, system), got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[1].Role != "system" || msgs[1].Text != "No response returned.", "expected fallback system notice, got %+v", msgs[1])
}
func TestLiveTurnOutboundSendThenNoReplyStaysQuiet(t *testing.T) {
	t.Parallel()
	var h *Hub
	th := &taskTestHarness{
		kind: "send-then-noreply",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("send_message") })
			if _, err := h.SendOutboundMessage(opts.Bot.ID, "Delivered via tool", nil); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "`NO_REPLY`"}, nil
		},
	}
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "send-then-noreply", Model: "m1"}}}
	h = New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "send file", SendOptions{Source: "mobile"})))
	msgs := tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 2, "expected 2 messages (user, assistant from send_message), got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[1].Role != "assistant" || msgs[1].Text != "Delivered via tool", "unexpected outbound message: %+v", msgs[1])
}
func TestLiveTurnMidTurnSendThenToolOrCardPromotesFinalReply(t *testing.T) {
	t.Parallel()
	var h *Hub
	th := &taskTestHarness{
		kind: "send-then-work-then-reply",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.Prompt {
			case "check-with-tool":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("MCP Tool send_message") })
				if _, err := h.SendOutboundMessage(opts.Bot.ID, "Checking login options...", nil); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("pebble browser eval") })
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "All done: 2 vouchers available.", DurationMs: 4200, Usage: harness.Usage{InputTokens: 100, OutputTokens: 50, CostUSD: 0.012}}, nil
			case "check-with-noreply":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("MCP Tool send_message") })
				if _, err := h.SendOutboundMessage(opts.Bot.ID, "Sent final update via tool", nil); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("pebble secret revoke") })
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY", DurationMs: 1500, Usage: harness.Usage{CostUSD: 0.005}}, nil
			default:
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("MCP Tool send_message") })
				if _, err := h.SendOutboundMessage(opts.Bot.ID, "Immediate final send", nil); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Done sending above.", DurationMs: 900, Usage: harness.Usage{InputTokens: 80, OutputTokens: 20, CostUSD: 0.003}}, nil
			}
		},
	}
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "send-then-work-then-reply", Model: "m1"}}}
	h = New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	// 1. Mid-turn send_message + subsequent tool call -> final plain-text reply is promoted to assistant with single usage attribution.
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "check-with-tool", SendOptions{Source: "mobile"})))
	msgs := tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 3, "expected 3 visible messages (user, mid-turn send_message, final assistant), got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[1].Role != "assistant" || msgs[1].Text != "Checking login options..." || msgs[1].CostUSD != 0, "mid-turn send_message should remain visible without backfilled final cost: %+v", msgs[1])
	tbFailIf(t, msgs[2].Role != "assistant" || msgs[2].Text != "All done: 2 vouchers available." || msgs[2].CostUSD != 0.012, "final reply should be promoted to assistant with turn cost: %+v", msgs[2])

	// 2. Mid-turn send_message + tool call + NO_REPLY -> stays quiet, backfills meta on send_message.
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "check-with-noreply", SendOptions{Source: "mobile"})))
	msgs = tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 5, "expected 5 visible messages after NO_REPLY turn, got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[4].Text != "Sent final update via tool" || msgs[4].CostUSD != 0.005, "expected backfilled cost on outbound send_message: %+v", msgs[4])

	// 3. send_message with no subsequent tool/card -> trailing chatter stays internal (hidden) with zeroed cost.
	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "immediate-chatter", SendOptions{Source: "mobile"})))
	msgs = tbVal(h.Messages("alpha", 20))(t)
	tbFailIf(t, len(msgs) != 7, "expected trailing chatter after send_message without further work to stay hidden, got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[6].Text != "Immediate final send" || msgs[6].CostUSD != 0.003, "expected backfilled cost on immediate outbound send_message: %+v", msgs[6])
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
	evts, segCarrierCount := drainEvents(ch, 200*time.Millisecond), 0
	for _, evt := range evts {
		if evt.Type != "turn_chunk" {
			continue
		}
		var p map[string]any
		tbMust(t, json.Unmarshal(mustJSON(evt.Payload), &p))
		if segs, ok := p["segments"].([]any); ok && len(segs) > 0 {
			segCarrierCount++
			tbFailIf(t, len(segs) != 1, "expected delta segment count 1, got %d", len(segs))
		}
	}
	tbFailIf(t, segCarrierCount != 1, "expected archived segment emitted once as delta, got %d events carrying segments", segCarrierCount)
	sample := Event{Seq: 42, Type: "turn_chunk", BotID: "alpha", Payload: map[string]any{"chunk": "hello\nworld", "seq": 1}}
	wantWire, suffix := tbVal(EncodeSSEFrameWithEpoch("ep123", sample))(t), tbVal(preMarshalEventSuffix(sample))(t)
	gotWire := buildSSEFrameFromSuffix("ep123", sample.Seq, sample.Type, suffix)
	tbFailIf(t, string(gotWire) != string(wantWire), "pre-marshaled SSE mismatch:\ngot:  %q\nwant: %q", string(gotWire), string(wantWire))
}
func TestLiveTurnLinearOrderInterleavingAndPayloads(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)
	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-linear", 1, h.now())

	// 1. Thought 1 (order 1)
	h.liveAppendThought(lane, "First paragraph of reasoning.\n\nSecond paragraph that is longer than 200 runes: "+strings.Repeat("detail ", 35))
	h.flushLiveChunk(lane)

	// 2. Tool 1 (order 2)
	h.emitLiveToolStep(lane, "alpha", "read_file")

	// 3. Thought 2 (order 3)
	h.liveAppendThought(lane, "Evaluating read_file result before editing.")
	h.flushLiveChunk(lane)

	// 4. Tool 2 (order 4)
	h.emitLiveToolStep(lane, "alpha", "edit_file")

	// 5. Prose 1 (order 5)
	h.liveAppendText(lane, "Applied the requested fix.")
	h.flushLiveChunk(lane)

	snap := lane.liveTurnSnapshot()
	tbFailNowIf(t, snap == nil, "expected active liveTurn snapshot")
	tbFailIf(t, len(snap.Segments) != 2, "expected 2 archived segments, got %d: %+v", len(snap.Segments), snap.Segments)
	tbFailIf(t, len(snap.Steps) != 2, "expected 2 tool steps, got %d: %+v", len(snap.Steps), snap.Steps)

	// Verify monotonic turn-wide order across segments, steps, and active interim.
	tbFailIf(t, snap.Segments[0].Kind != "thought" || snap.Segments[0].Seq != 1 || snap.Segments[0].Order != 1, "unexpected segment[0]: %+v", snap.Segments[0])
	tbFailIf(t, !strings.Contains(snap.Segments[0].Text, "First paragraph of reasoning.") || !strings.Contains(snap.Segments[0].Text, "Second paragraph"), "thought segment should preserve multi-paragraph text beyond 200 runes: %q", snap.Segments[0].Text)
	tbFailIf(t, snap.Steps[0].Tool != "read_file" || snap.Steps[0].Seq != 1 || snap.Steps[0].Order != 2, "unexpected step[0]: %+v", snap.Steps[0])
	tbFailIf(t, snap.Segments[1].Kind != "thought" || snap.Segments[1].Seq != 2 || snap.Segments[1].Order != 3, "unexpected segment[1]: %+v", snap.Segments[1])
	tbFailIf(t, snap.Steps[1].Tool != "edit_file" || snap.Steps[1].Seq != 2 || snap.Steps[1].Order != 4, "unexpected step[1]: %+v", snap.Steps[1])
	tbFailIf(t, snap.InterimKind != "prose" || snap.SegmentSeq != 3 || snap.InterimOrder != 5 || snap.nextOrder != 5, "unexpected active interim: kind=%q seq=%d order=%d nextOrder=%d", snap.InterimKind, snap.SegmentSeq, snap.InterimOrder, snap.nextOrder)

	h.endLiveTurn(lane)

	evts := drainEvents(ch, 200*time.Millisecond)
	var chunkInterimOrders []int64
	var archivedSegOrders []int64
	var toolOrders, toolInterimOrders []int64
	for _, evt := range evts {
		var p map[string]any
		tbMust(t, json.Unmarshal(mustJSON(evt.Payload), &p))
		switch evt.Type {
		case "turn_chunk":
			if v, ok := p["interimOrder"].(float64); ok {
				chunkInterimOrders = append(chunkInterimOrders, int64(v))
			}
			if segs, ok := p["segments"].([]any); ok {
				for _, rawSeg := range segs {
					sm, _ := rawSeg.(map[string]any)
					if ord, ok := sm["order"].(float64); ok {
						archivedSegOrders = append(archivedSegOrders, int64(ord))
					}
				}
			}
		case "tool_use":
			ord, ok := p["order"].(float64)
			tbFailIf(t, !ok, "tool_use payload missing order: %+v", p)
			toolOrders = append(toolOrders, int64(ord))
			if io, ok := p["interimOrder"].(float64); ok {
				toolInterimOrders = append(toolInterimOrders, int64(io))
			}
		}
	}
	tbFailIf(t, len(chunkInterimOrders) < 3 || chunkInterimOrders[0] != 1 || chunkInterimOrders[1] != 3 || chunkInterimOrders[2] != 5, "expected turn_chunk interimOrders [1 3 5], got %v", chunkInterimOrders)
	tbFailIf(t, len(archivedSegOrders) != 2 || archivedSegOrders[0] != 1 || archivedSegOrders[1] != 3, "expected archived segment orders [1 3], got %v", archivedSegOrders)
	tbFailIf(t, len(toolOrders) != 2 || toolOrders[0] != 2 || toolOrders[1] != 4, "expected tool_use orders [2 4], got %v", toolOrders)
	tbFailIf(t, len(toolInterimOrders) != 2 || toolInterimOrders[0] != 1 || toolInterimOrders[1] != 3, "expected tool_use interimOrders [1 3], got %v", toolInterimOrders)
}
func TestLiveTurnThoughtResumesAfterSealedProse(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)
	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-prose-thought", 1, h.now())

	// Initial prose (order 1).
	h.liveAppendText(lane, "Checking the workspace first.")
	// Thought while prose is NOT sealed must still be ignored.
	h.liveAppendThought(lane, "ignored thought during active prose")
	snap := lane.liveTurnSnapshot()
	tbFailNowIf(t, snap == nil, "expected active liveTurn snapshot")
	tbFailIf(t, snap.InterimKind != "prose" || snap.SegmentSeq != 1 || snap.InterimOrder != 1, "unsealed prose should ignore thought: %+v", snap)

	// Tool call seals prose (order 2).
	h.emitLiveToolStep(lane, "alpha", "grep")

	// Thought after sealed prose must archive prose (order 1) and start thought (order 3).
	h.liveAppendThought(lane, "Found matching symbol, planning the patch.")
	h.flushLiveChunk(lane)

	snap = lane.liveTurnSnapshot()
	tbFailNowIf(t, snap == nil, "expected active liveTurn snapshot after thought resume")
	tbFailIf(t, len(snap.Segments) != 1 || snap.Segments[0].Kind != "prose" || snap.Segments[0].Order != 1 || snap.Segments[0].Text != "Checking the workspace first.", "expected archived prose segment with order=1, got %+v", snap.Segments)
	tbFailIf(t, len(snap.Steps) != 1 || snap.Steps[0].Order != 2, "expected tool step with order=2, got %+v", snap.Steps)
	tbFailIf(t, snap.InterimKind != "thought" || snap.SegmentSeq != 2 || snap.InterimOrder != 3 || snap.InterimText != "Found matching symbol, planning the patch.", "expected resumed thought with order=3, got kind=%q seq=%d order=%d text=%q", snap.InterimKind, snap.SegmentSeq, snap.InterimOrder, snap.InterimText)

	// Next prose archives thought (order 3) and starts prose (order 4).
	h.liveAppendText(lane, "All set.")
	h.flushLiveChunk(lane)
	snap = lane.liveTurnSnapshot()
	tbFailIf(t, len(snap.Segments) != 2 || snap.Segments[1].Kind != "thought" || snap.Segments[1].Order != 3, "expected archived thought segment with order=3, got %+v", snap.Segments)
	tbFailIf(t, snap.InterimKind != "prose" || snap.SegmentSeq != 3 || snap.InterimOrder != 4, "expected final prose with order=4, got kind=%q seq=%d order=%d", snap.InterimKind, snap.SegmentSeq, snap.InterimOrder)

	h.endLiveTurn(lane)
	_ = drainEvents(ch, 50*time.Millisecond)
}

func TestLiveTurnCheckpointsOnBoundaryMessages(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	lane := h.lanes["alpha"]
	sess, err := h.store.EnsureActiveSession("alpha", "mock", "m1")
	tbMust(t, err)
	lane.turnMu.Lock()
	lane.activeSessionID = sess.ID
	lane.activeTurn = 1
	lane.turnMu.Unlock()

	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	h.startLiveTurn(lane, sess.ID, 1, t0)
	h.emitLiveToolStep(lane, "alpha", "read_file")
	h.liveAppendText(lane, "before outbound")
	beforeSnap := lane.liveTurnSnapshot()
	tbFailNowIf(t, beforeSnap == nil, "expected initial liveTurn snapshot")

	// 1. Mid-turn send_message checkpoints live turn into a fresh segment without emitting agent_reply.
	saved, err := h.SendOutboundMessage("alpha", "progress update", nil)
	tbMust(t, err)
	tbFailIf(t, saved.Role != "assistant", "expected assistant outbound message, got %+v", saved)
	afterSend := lane.liveTurnSnapshot()
	tbFailNowIf(t, afterSend == nil, "expected liveTurn after send_message checkpoint")
	tbFailIf(t, afterSend.TurnID == beforeSnap.TurnID, "expected new TurnID after send_message, still %q", afterSend.TurnID)
	tbFailIf(t, len(afterSend.Steps) != 0 || len(afterSend.Segments) != 0 || afterSend.InterimText != "", "expected reset liveTurn after send_message, got %+v", afterSend)
	tbFailIf(t, afterSend.StartedAt < beforeSnap.StartedAt, "expected monotonic StartedAt after send_message")

	// 2. Subsequent tool call + subagent task stage card checkpoints live turn again.
	h.emitLiveToolStep(lane, "alpha", "grep")
	midSnap := lane.liveTurnSnapshot()
	tbFailNowIf(t, midSnap == nil, "expected liveTurn in post-send segment")
	tbFailIf(t, len(midSnap.Steps) != 1, "expected 1 step in post-send segment, got %+v", midSnap)

	h.appendTaskStageCard(state.BotTask{
		ID:     "tsk_split_1",
		BotID:  "alpha",
		Kind:   state.TaskKindWorker,
		Title:  "Subagent task",
		Status: state.TaskStatusRunning,
	})
	afterTask := lane.liveTurnSnapshot()
	tbFailNowIf(t, afterTask == nil, "expected liveTurn after task stage card checkpoint")
	tbFailIf(t, afterTask.TurnID == midSnap.TurnID, "expected new TurnID after task stage card, still %q", afterTask.TurnID)
	tbFailIf(t, len(afterTask.Steps) != 0 || len(afterTask.Segments) != 0, "expected reset liveTurn after task stage card, got %+v", afterTask)

	// 3. Post-task tool call + streaming text starts cleanly in the new segment.
	h.emitLiveToolStep(lane, "alpha", "edit_file")
	h.liveAppendText(lane, "after task")
	finalSnap := lane.liveTurnSnapshot()
	tbFailNowIf(t, finalSnap == nil, "expected liveTurn after post-task events")
	tbFailIf(t, len(finalSnap.Steps) != 1 || finalSnap.Steps[0].Tool != "edit_file", "expected only post-task step, got %+v", finalSnap.Steps)
	h.endLiveTurn(lane)

	msgs, err := h.Messages("alpha", 20)
	tbMust(t, err)
	for _, msg := range msgs {
		tbFailIf(t, msg.Role == "agent_reply", "boundary checkpoint should not emit agent_reply, got %+v", msgs)
	}
}

func TestIsLeakedControlTagFragment(t *testing.T) {
	t.Parallel()
	const incident = "< Specialty: I need to check if any live recording is in progress."
	if IsNoReplyMarker(incident) {
		t.Fatalf("IsNoReplyMarker must remain strict and not match %q", incident)
	}
	if !IsNoReplyMarker("NO_REPLY") || IsLeakedControlTagFragment("NO_REPLY") {
		t.Fatalf("NO_REPLY must be classified only by IsNoReplyMarker")
	}

	shouldMatch := []string{
		incident,
		"  " + incident + "  ",
		"<Specialty: checking active sessions",
		"< Thought: let me verify whether any recording is active.",
		"<Planning: inspect current status",
		"< Action: check live recordings",
		"< Tool_call: status",
	}
	for _, s := range shouldMatch {
		if !IsLeakedControlTagFragment(s) {
			t.Errorf("expected IsLeakedControlTagFragment(%q) == true", s)
		}
	}

	shouldNotMatch := []string{
		"",
		"Normal English summary of the live recording.",
		"正常的中文摘要文本，当前没有正在进行的录制。",
		"Summary<br>Second line",
		"<br>",
		"<p>Specialty: test</p>",
		"<div>hello</div>",
		"<stdio.h>",
		"`< Specialty: foo`",
		"< 50ms",
		"Latency dropped to < 50ms and a < b holds.",
		"< 50ms: p95 latency improved",
		"a < b",
		"< Note: disk usage is 91%",
		"< Alert: API returned 500",
		"< Specialty:",
		"< Specialty: //example.com",
		"< Specialty: line 1\nline 2",
		"Specialty: normal text without angle bracket",
	}
	for _, s := range shouldNotMatch {
		if IsLeakedControlTagFragment(s) {
			t.Errorf("expected IsLeakedControlTagFragment(%q) == false", s)
		}
	}
}

func TestAppendTaskDirectReceiptSuppressesLeakedControlTag(t *testing.T) {
	t.Parallel()
	h := newLiveTurnTestHub(t, &liveTurnMockHarness{})
	const incident = "< Specialty: I need to check if any live recording is in progress."

	if ok := h.appendTaskDirectReceipt(state.BotTask{
		ID:     "tsk_leak_0",
		BotID:  "alpha",
		Title:  "live-rolling-summary",
		Status: state.TaskStatusCompleted,
		Output: incident,
	}, "live-rolling-summary"); ok {
		t.Fatalf("expected leaked control tag fragment with 0 tool calls to be suppressed")
	}

	if ok := h.appendTaskDirectReceipt(state.BotTask{
		ID:     "tsk_ok_with_tool",
		BotID:  "alpha",
		Title:  "live-rolling-summary",
		Status: state.TaskStatusCompleted,
		Tools:  []string{"read"},
		Output: incident,
	}, "live-rolling-summary"); !ok {
		t.Fatalf("expected receipt with tool calls not to be suppressed")
	}

	if ok := h.appendTaskDirectReceipt(state.BotTask{
		ID:     "tsk_ok_normal",
		BotID:  "alpha",
		Title:  "live-rolling-summary",
		Status: state.TaskStatusCompleted,
		Output: "Latency < 50ms, a < b.<br>OK.",
	}, "live-rolling-summary"); !ok {
		t.Fatalf("expected normal summary with angle brackets and <br> not to be suppressed")
	}

	msgs, err := h.Messages("alpha", 20)
	tbMust(t, err)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 delivered receipts, got %d: %+v", len(msgs), msgs)
	}
}

func TestLiveAppendTextHoldsBackStreamingNoReply(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "stream-noreply",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnToolUse != nil {
				opts.OnToolUse("MCP Tool call_tool")
			}
			for _, chunk := range []string{" ", "`", "NO", "_RE", "PLY", "`"} {
				if opts.OnText != nil {
					opts.OnText(chunk)
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "`NO_REPLY`"}, nil
		},
	}
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: th.kind}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	subID, sub := h.Subscribe()
	defer h.Unsubscribe(subID)

	var leaked []Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		for evt := range sub {
			if evt.Type != "turn_chunk" {
				continue
			}
			raw, _ := json.Marshal(evt.Payload)
			upper := strings.ToUpper(string(raw))
			if strings.Contains(upper, "NO_REPLY") || strings.Contains(upper, "\"CHUNK\":\"NO") || strings.Contains(upper, "\"INTERIMTEXT\":\"NO") {
				leaked = append(leaked, evt)
			}
		}
	}()

	tbMust(t, tbDrop1(h.Send(context.Background(), "alpha", "check callback", SendOptions{Source: "mobile"})))
	h.Unsubscribe(subID)
	<-done

	tbFailIf(t, len(leaked) > 0, "streaming NO_REPLY must never leak in turn_chunk events, got %+v", leaked)
	msgs := tbVal(h.Messages("alpha", 20))(t)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "assistant" || strings.Contains(strings.ToUpper(m.Text), "NO_REPLY"), "NO_REPLY turn must emit no assistant or NO_REPLY message, got %+v", msgs)
	}
}

func TestNoReplyStreamFilterUnit(t *testing.T) {
	t.Parallel()
	// 1. Chunked NO_REPLY variants must emit nothing while streaming and nothing on FlushNonMarker.
	for _, chunks := range [][]string{
		{"NO_REPLY"},
		{"N", "O", "_", "R", "E", "P", "L", "Y"},
		{"  ", "`", "no_reply", "`", "."},
		{"**NO_REPLY**\n"},
	} {
		var f noReplyStreamFilter
		var out strings.Builder
		for _, c := range chunks {
			out.WriteString(f.Filter(c))
		}
		tbFailIf(t, out.Len() != 0, "expected NO_REPLY chunks %v to be fully held, got %q", chunks, out.String())
		tbFailIf(t, f.FlushNonMarker() != "", "expected FlushNonMarker to suppress NO_REPLY for %v", chunks)
	}

	// 2. False-positive prefixes must flush immediately once disambiguated.
	for _, tc := range []struct {
		chunks []string
		want   string
	}{
		{[]string{"NO", " problem, fixing now."}, "NO problem, fixing now."},
		{[]string{"No", "w checking mesh."}, "Now checking mesh."},
		{[]string{"NO_REPLY", " is a sentinel."}, "NO_REPLY is a sentinel."},
		{[]string{"`", "foo` bar"}, "`foo` bar"},
		{[]string{"Normal ", "reply"}, "Normal reply"},
	} {
		var f noReplyStreamFilter
		var out strings.Builder
		for _, c := range tc.chunks {
			out.WriteString(f.Filter(c))
		}
		tbGotEq(t, out.String(), tc.want, "disambiguated stream output")
	}

	// 3. Genuine short prefix ("No") held during streaming must flush on FlushNonMarker.
	var f noReplyStreamFilter
	tbGotEq(t, f.Filter("No"), "", "short prefix held while ambiguous")
	tbGotEq(t, f.FlushNonMarker(), "No", "short non-marker flushed on close/tool")
}

func TestLiveAppendTextNoReplyHoldDoesNotTriggerDoubleWrite(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-no-dbl", 1, h.now())

	// Prefix "N" briefly holds in noReplyFilter, then disambiguates cleanly.
	h.liveAppendText(lane, "N")
	lane.liveMu.Lock()
	tbFailIf(t, !lane.live.noReplyFilter.Holding(), "expected short prefix to be held")
	tbFailIf(t, lane.live.activeProseFullDiverged, "holding alone must not mark activeProseFullDiverged")
	tbFailIf(t, lane.live.activeProseFullBuf.Len() != 0, "holding alone must not allocate/write activeProseFullBuf")
	lane.liveMu.Unlock()

	h.liveAppendText(lane, "ote: ")
	h.liveAppendText(lane, "stream continues normally without divergence.")
	lane.liveMu.Lock()
	tbFailIf(t, lane.live.activeProseFullDiverged, "normal reply after hold release must not double-write")
	tbFailIf(t, lane.live.activeProseFullBuf.Len() != 0, "activeProseFullBuf should remain empty")
	tbGotEq(t, lane.live.Text, "", "lt.Text should stay lazy until snapshot/sync")
	lane.liveMu.Unlock()

	snap := lane.liveTurnSnapshot()
	tbGotEq(t, snap.Text, "Note: stream continues normally without divergence.", "snapshot text")
	tbGotEq(t, snap.activeProseFull, "Note: stream continues normally without divergence.", "snapshot activeProseFull")

	// Chunked NO_REPLY must still report full raw marker via activeProseFullStringLocked.
	h.startLiveTurn(lane, "sess-no-reply-raw", 2, h.now())
	h.liveAppendText(lane, "NO")
	h.liveAppendText(lane, "_REPLY")
	lane.liveMu.Lock()
	tbFailIf(t, lane.live.activeProseFullDiverged, "held NO_REPLY should not duplicate into activeProseFullBuf")
	tbGotEq(t, lane.live.activeProseFullStringLocked(), "NO_REPLY", "held NO_REPLY full prose")
	tbGotEq(t, lane.live.textBuf.String(), "", "held NO_REPLY must not enter visible textBuf")
	lane.liveMu.Unlock()
}

func TestSyncThoughtLockedThrottlesAndForceSyncs(t *testing.T) {
	t.Parallel()
	var lt LiveTurnStatus
	lt.InterimKind = "thought"
	lt.activeThoughtBuf.WriteString("Initial thought line")
	lt.thoughtDirty = true

	// First sync always executes even below threshold.
	lt.syncThoughtLocked(false)
	tbGotEq(t, lt.InterimText, "Initial thought line", "initial thought sync")
	tbFailIf(t, lt.thoughtDirty, "thoughtDirty should clear after sync")

	// Small append (<128B) is deferred when force=false.
	lt.activeThoughtBuf.WriteString(" plus small delta")
	lt.thoughtDirty = true
	lt.syncThoughtLocked(false)
	tbGotEq(t, lt.InterimText, "Initial thought line", "small delta should be throttled")
	tbFailIf(t, !lt.thoughtDirty, "thoughtDirty must stay true when throttled")

	// Force sync materializes exact content.
	lt.syncThoughtLocked(true)
	tbGotEq(t, lt.InterimText, "Initial thought line plus small delta", "force sync must flush exact thought")
	tbFailIf(t, lt.thoughtDirty, "thoughtDirty should clear after force sync")

	// Large append (>=128B) triggers automatic sync even when force=false.
	lt.activeThoughtBuf.WriteString(" " + strings.Repeat("x", thoughtSyncMinDeltaBytes))
	lt.thoughtDirty = true
	lt.syncThoughtLocked(false)
	tbFailIf(t, !strings.Contains(lt.InterimText, strings.Repeat("x", 16)), "large delta should trigger throttled sync")
	tbFailIf(t, lt.thoughtDirty, "thoughtDirty should clear after large-delta sync")
}


