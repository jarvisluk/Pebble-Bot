package hub

import (
	"bot-hub/internal/config"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestR9LiveTurnEventPayloadJSONParity(t *testing.T) {
	chunkRaw, err := json.Marshal(liveTurnChunkPayload{
		BotID:      "bot-1",
		TurnID:     "ses-1:1:1000",
		SessionID:  "ses-1",
		Turn:       1,
		Chunk:      "hello",
		StartedAt:  1000,
		SegmentSeq: 2,
	})
	if err != nil {
		t.Fatalf("marshal chunk: %v", err)
	}
	var chunkMap map[string]any
	if err := json.Unmarshal(chunkRaw, &chunkMap); err != nil {
		t.Fatalf("unmarshal chunk: %v", err)
	}
	for _, wantKey := range []string{"botId", "turnId", "sessionId", "turn", "chunk", "startedAt", "segmentSeq"} {
		if _, ok := chunkMap[wantKey]; !ok {
			t.Fatalf("missing key %q in turn_chunk JSON: %s", wantKey, string(chunkRaw))
		}
	}
	for _, omitKey := range []string{"interimOrder", "interimKind", "interimText", "segments"} {
		if _, ok := chunkMap[omitKey]; ok {
			t.Fatalf("unexpected non-omitted key %q in turn_chunk JSON: %s", omitKey, string(chunkRaw))
		}
	}

	minRaw, err := json.Marshal(liveToolUseMinimalPayload{BotID: "bot-1", Tool: "read_file"})
	if err != nil {
		t.Fatalf("marshal minimal tool_use: %v", err)
	}
	var minMap map[string]any
	if err := json.Unmarshal(minRaw, &minMap); err != nil {
		t.Fatalf("unmarshal minimal tool_use: %v", err)
	}
	if len(minMap) != 2 || minMap["botId"] != "bot-1" || minMap["tool"] != "read_file" {
		t.Fatalf("unexpected minimal tool_use JSON: %s", string(minRaw))
	}

	detailRaw, err := json.Marshal(liveToolUseDetailPayload{
		BotID:     "bot-1",
		Tool:      "read_file",
		TurnID:    "ses-1:1:1000",
		SessionID: "ses-1",
		Turn:      1,
		Seq:       3,
		CreatedAt: 1050,
		Order:     3,
		StartedAt: 1000,
		Tools:     []string{"read_file×2"},
		ToolCount: 2,
	})
	if err != nil {
		t.Fatalf("marshal detail tool_use: %v", err)
	}
	var detailMap map[string]any
	if err := json.Unmarshal(detailRaw, &detailMap); err != nil {
		t.Fatalf("unmarshal detail tool_use: %v", err)
	}
	for _, wantKey := range []string{"botId", "tool", "turnId", "sessionId", "turn", "seq", "createdAt", "order", "startedAt", "tools", "toolCount"} {
		if _, ok := detailMap[wantKey]; !ok {
			t.Fatalf("missing key %q in tool_use JSON: %s", wantKey, string(detailRaw))
		}
	}

	planRaw, err := json.Marshal(liveTurnPlanPayload{
		BotID:     "bot-1",
		TurnID:    "ses-1:1:1000",
		SessionID: "ses-1",
		Turn:      1,
		StartedAt: 1000,
		Plan:      &LiveTurnPlan{Done: 1, Total: 3, Current: "Step 2"},
	})
	if err != nil {
		t.Fatalf("marshal turn_plan: %v", err)
	}
	var planMap map[string]any
	if err := json.Unmarshal(planRaw, &planMap); err != nil {
		t.Fatalf("unmarshal turn_plan: %v", err)
	}
	if _, ok := planMap["plan"]; !ok {
		t.Fatalf("missing plan key in turn_plan JSON: %s", string(planRaw))
	}
}

func TestR9EmitLiveToolStepIncrementalToolsParity(t *testing.T) {
	h := &Hub{}
	lane := &botLane{bot: config.BotConfig{ID: "bot-1"}}
	h.startLiveTurn(lane, "ses-1", 1, time.Unix(1700000000, 0))

	seq := []string{"read_file", "grep", "read_file", "edit_file", "read_file", "grep"}
	for _, tool := range seq {
		h.emitLiveToolStep(lane, "bot-1", tool)
	}

	lane.liveMu.Lock()
	got := append([]string(nil), lane.live.Tools...)
	want := formatToolCounts(lane.live.toolOrder, lane.live.toolCounts)
	lane.liveMu.Unlock()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("incremental Tools mismatch: got %v, want %v", got, want)
	}
}

func BenchmarkR9EmitLiveToolStep(b *testing.B) {
	h := &Hub{}
	lane := &botLane{bot: config.BotConfig{ID: "bot-1"}}
	h.startLiveTurn(lane, "ses-1", 1, time.Unix(1700000000, 0))
	tools := []string{"read_file", "grep_search", "edit_file", "run_command"}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.emitLiveToolStep(lane, "bot-1", tools[i%len(tools)])
	}
}

func BenchmarkR9LiveAppendTextStream(b *testing.B) {
	h := &Hub{}
	lane := &botLane{bot: config.BotConfig{ID: "bot-1"}}
	chunk := "streaming response token chunk with normal prose text\n"
	ts := time.Unix(1700000000, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.startLiveTurn(lane, "ses-1", i+1, ts)
		for j := 0; j < 20; j++ {
			h.liveAppendText(lane, chunk)
		}
		h.endLiveTurn(lane)
	}
}
