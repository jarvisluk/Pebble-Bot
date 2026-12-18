package harness

import (
	"encoding/json"
	"testing"
)

var (
	r11BenchACPLine   = []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-123","update":{"sessionUpdate":"agent_message_chunk","messageId":"msg-42","content":{"type":"text","text":"Streaming a typical ACP token delta with \"quotes\" and newline.\n"}}}}`)
	r11BenchPiLine    = []byte(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Streaming a typical Pi token delta with newline.\n"}}`)
	r11BenchCodexArgs = []byte(`{"threadId":"thr-123","itemId":"itm-9","delta":"Streaming a typical Codex app-server delta.\n"}`)
)

func TestR11FastStreamDecodersEquivalence(t *testing.T) {
	// ACP message chunk
	kind, isThought, mid, txt, ok := decodeACPStreamDelta(r11BenchACPLine)
	if !ok || kind != "agent_message_chunk" || isThought || mid != "msg-42" || txt != "Streaming a typical ACP token delta with \"quotes\" and newline.\n" {
		t.Fatalf("unexpected ACP decode: ok=%v kind=%q thought=%v mid=%q txt=%q", ok, kind, isThought, mid, txt)
	}
	// ACP request with id must bail out
	reqLine := []byte(`{"jsonrpc":"2.0","id":1,"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"x"}}}}`)
	if _, _, _, _, ok := decodeACPStreamDelta(reqLine); ok {
		t.Fatal("expected bailout when JSON-RPC id is present")
	}
	// ACP thought chunk
	thoughtLine := []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hmm"}}}}`)
	kind, isThought, _, txt, ok = decodeACPStreamDelta(thoughtLine)
	if !ok || kind != "agent_thought_chunk" || !isThought || txt != "hmm" {
		t.Fatalf("unexpected ACP thought decode: ok=%v kind=%q thought=%v txt=%q", ok, kind, isThought, txt)
	}
	// Pi text & thought deltas
	isThought, delta, ok := decodePiStreamDelta(r11BenchPiLine)
	if !ok || isThought || delta != "Streaming a typical Pi token delta with newline.\n" {
		t.Fatalf("unexpected Pi decode: ok=%v thought=%v delta=%q", ok, isThought, delta)
	}
	piThought := []byte(`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"step 1"}}`)
	isThought, delta, ok = decodePiStreamDelta(piThought)
	if !ok || !isThought || delta != "step 1" {
		t.Fatalf("unexpected Pi thought decode: ok=%v thought=%v delta=%q", ok, isThought, delta)
	}
	// Codex delta params
	tid, iid, cDelta, ok := decodeCodexDeltaParams(r11BenchCodexArgs)
	if !ok || tid != "thr-123" || iid != "itm-9" || cDelta != "Streaming a typical Codex app-server delta.\n" {
		t.Fatalf("unexpected Codex decode: ok=%v tid=%q iid=%q delta=%q", ok, tid, iid, cDelta)
	}
}

func BenchmarkR11ACPChunkParseFull(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		kind, isThought, _, txt, ok := decodeACPStreamDelta(r11BenchACPLine)
		if !ok || kind != "agent_message_chunk" || isThought || txt == "" {
			b.Fatal("fast path failed")
		}
	}
}

func BenchmarkR11ACPChunkParseLegacy(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var msg rpcMessage
		if err := json.Unmarshal(r11BenchACPLine, &msg); err != nil {
			b.Fatal(err)
		}
		params, ok := parseACPSessionUpdate(msg)
		if !ok {
			b.Fatal("expected session update")
		}
		txt := extractACPChunkText(params.Update.Content)
		if txt == "" {
			b.Fatal("empty chunk")
		}
	}
}

func BenchmarkR11PiDeltaParseFull(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		isThought, delta, ok := decodePiStreamDelta(r11BenchPiLine)
		if !ok || isThought || delta == "" {
			b.Fatal("fast path failed")
		}
	}
}

func BenchmarkR11CodexDeltaParams(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tid, iid, delta, ok := decodeCodexDeltaParams(r11BenchCodexArgs)
		if !ok || tid == "" || iid == "" || delta == "" {
			b.Fatal("fast path failed")
		}
	}
}
