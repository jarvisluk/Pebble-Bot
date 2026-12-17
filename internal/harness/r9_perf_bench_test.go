package harness

import (
	"encoding/json"
	"testing"
)

var r9ClaudeTextDeltaLine = []byte(`{"type":"stream_event","session_id":"ses_019abcdef","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"The quick brown fox jumps over the lazy dog."}}}`)
var r9ClaudeThinkingDeltaLine = []byte(`{"type":"stream_event","session_id":"ses_019abcdef","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Analyzing the streaming parser hot path..."}}}`)
var r9OpenCodeDeltaData = json.RawMessage(`{"executionID":"exec_9911","delta":"The quick brown fox jumps over the lazy dog."}`)

func BenchmarkR9ClaudeDecodeStreamDelta(b *testing.B) {
	lines := [][]byte{r9ClaudeTextDeltaLine, r9ClaudeThinkingDeltaLine}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fast, ok := decodeClaudeStreamDelta(lines[i&1])
		if !ok || (fast.Event.Delta.Text == "" && fast.Event.Delta.Thinking == "") {
			b.Fatal("expected delta")
		}
	}
}

func BenchmarkR9OpenCodeDecodeDelta(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := decodeOpenCodeDelta(r9OpenCodeDeltaData)
		if d.Delta == "" {
			b.Fatal("expected delta")
		}
	}
}

func TestR9DecodeClaudeStreamDeltaEquivalence(t *testing.T) {
	cases := [][]byte{
		r9ClaudeTextDeltaLine,
		r9ClaudeThinkingDeltaLine,
		[]byte(`{"type":"stream_event","session_id":"s1","parent_tool_use_id":"toolu_1","isSidechain":true,"event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}}`),
		[]byte(`{"type":"assistant","session_id":"s1","message":{"id":"m1","content":[{"type":"text","text":"content_block_delta stream_event"}]}}`),
	}
	for i, line := range cases {
		var full claudeEvent
		if err := json.Unmarshal(line, &full); err != nil {
			t.Fatalf("case %d unmarshal full: %v", i, err)
		}
		fast, ok := decodeClaudeStreamDelta(line)
		wantOK := full.Type == "stream_event" && full.Event != nil && full.Event.Type == "content_block_delta"
		if ok != wantOK {
			t.Fatalf("case %d: ok=%v want=%v", i, ok, wantOK)
		}
		if !ok {
			continue
		}
		if fast.SessionID != full.SessionID || fast.ParentToolUseID != full.ParentToolUseID || fast.IsSidechain != full.IsSidechain {
			t.Fatalf("case %d: header mismatch fast=%+v full=%+v", i, fast, full)
		}
		if full.Event.Delta != nil {
			if fast.Event.Delta.Type != full.Event.Delta.Type || fast.Event.Delta.Text != full.Event.Delta.Text || fast.Event.Delta.Thinking != full.Event.Delta.Thinking {
				t.Fatalf("case %d: delta mismatch fast=%+v full=%+v", i, fast.Event.Delta, *full.Event.Delta)
			}
		}
	}
}

func TestR9DecodeOpenCodeDeltaEquivalence(t *testing.T) {
	d := decodeOpenCodeDelta(r9OpenCodeDeltaData)
	if d.ExecutionID != "exec_9911" || d.Delta != "The quick brown fox jumps over the lazy dog." {
		t.Fatalf("unexpected delta: %+v", d)
	}
}

func BenchmarkR9StepTextTrackerAppend(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var tr stepTextTracker
		for step := 0; step < 5; step++ {
			msgID := "step-1"
			if step%2 == 1 {
				msgID = "step-2"
			}
			for c := 0; c < 40; c++ {
				tr.appendChunk(msgID, "streaming delta chunk text ")
			}
			tr.markBoundary()
		}
		if tr.finalText() == "" {
			b.Fatal("expected text")
		}
	}
}
