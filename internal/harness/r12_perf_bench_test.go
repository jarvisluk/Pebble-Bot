package harness

import (
	"encoding/json"
	"testing"
)

func BenchmarkR12_DecodeClaudeStreamDelta(b *testing.B) {
	line := []byte(`{"type":"stream_event","session_id":"sess_01JXYZ9876543210","parent_tool_use_id":"","isSidechain":false,"event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello, world! Here is a streaming token\nwith newline."}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, ok := decodeClaudeStreamDelta(line)
		if !ok || d.Event.Delta.Text == "" {
			b.Fatal("decode failed")
		}
	}
}

func BenchmarkR12_DecodeOpenCodeDelta(b *testing.B) {
	raw := json.RawMessage(`{"executionID":"exec_01JXYZ9876543210","delta":"Streaming delta chunk from OpenCode\nline 2"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := decodeOpenCodeDelta(raw)
		if d.Delta == "" || d.ExecutionID == "" {
			b.Fatal("decode failed")
		}
	}
}

func BenchmarkR12_DecodeAgyStepTextDelta(b *testing.B) {
	line := []byte(`{"event":"step_update","conversation_id":"conv_01JXYZ9876543210","step_update":{"conversation_id":"conv_01JXYZ9876543210","step_index":3,"state":"RUNNING","step_type":"agent_response","text_delta":"Streaming response chunk from Agy."}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, isFast, _, ok := decodeAgyEventLine(line)
		if !ok || !isFast || d.TextDelta == "" {
			b.Fatal("decode failed")
		}
	}
}
