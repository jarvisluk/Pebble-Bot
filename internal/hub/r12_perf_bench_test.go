package hub

import (
	"testing"
)

func BenchmarkR12_PreMarshalTurnChunkSSE(b *testing.B) {
	evt := Event{
		Type:  "turn_chunk",
		BotID: "bot-alpha",
		Payload: liveTurnChunkPayload{
			BotID:        "bot-alpha",
			TurnID:       "turn_01JXYZ9876543210",
			SessionID:    "sess_01JXYZ9876543210",
			Turn:         7,
			Chunk:        "Here is the streaming delta text with a quote \"ok\" and newline\nfor SSE fanout.",
			StartedAt:    1770000000000,
			SegmentSeq:   4,
			InterimOrder: 9,
			InterimKind:  "prose",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		suf, err := preMarshalEventSuffix(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func BenchmarkR12_PreMarshalToolUseSSE(b *testing.B) {
	evt := Event{
		Type:  "tool_use",
		BotID: "bot-alpha",
		Payload: liveToolUseDetailPayload{
			BotID:        "bot-alpha",
			Tool:         "read_file",
			TurnID:       "turn_01JXYZ9876543210",
			SessionID:    "sess_01JXYZ9876543210",
			Turn:         7,
			Seq:          12,
			CreatedAt:    1770000001234,
			Order:        14,
			StartedAt:    1770000000000,
			Tools:        []string{"read_file×3", "grep", "edit_file"},
			ToolCount:    5,
			SegmentSeq:   4,
			InterimOrder: 9,
			InterimKind:  "thought",
			InterimText:  "Inspecting benchmark targets",
			Plan:         &LiveTurnPlan{Done: 2, Total: 5, Current: "Run benchmarks"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		suf, err := preMarshalEventSuffix(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func BenchmarkR12_PreMarshalTaskChunkSSE(b *testing.B) {
	evt := Event{
		Type:  "task_chunk",
		BotID: "bot-alpha",
		Payload: map[string]any{
			"taskId":    "tsk_01JXYZ9876543210",
			"botId":     "bot-alpha",
			"kind":      "coding",
			"chunk":     "Building package internal/hub...",
			"seq":       int64(42),
			"createdAt": int64(1770000001234),
			"startedAt": int64(1770000000000),
			"deviceId":  "mac-mini",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		suf, err := preMarshalEventSuffix(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}
