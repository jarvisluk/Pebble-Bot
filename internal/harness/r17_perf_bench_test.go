package harness

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func r17BaselineParseACPCapabilityFlag(raw json.RawMessage) (present bool, enabled bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return false, false
	}
	if trimmed == "null" {
		return true, false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return true, b
	}
	if strings.HasPrefix(trimmed, "{") {
		return true, true
	}
	return true, false
}

func r17BaselineStepTextAppend(t *stepTextTracker, msgID, chunk string) bool {
	if chunk == "" {
		return false
	}
	msgID = strings.TrimSpace(msgID)
	broke, idChanged := false, msgID != "" && t.curID != "" && msgID != t.curID
	if idChanged || t.sealed {
		hadCur := false
		if s := bytes.TrimSpace(t.cur); len(s) > 0 {
			t.lastNonEmpty, hadCur = string(s), true
		}
		if hadCur || t.lastNonEmpty != "" {
			broke = true
		}
		t.cur = t.cur[:0]
		t.sealed = false
	}
	if msgID != "" {
		t.curID = msgID
	}
	t.cur = append(t.cur, chunk...)
	return broke
}

func TestR17ACPCapabilityFlagAndStepTextParity(t *testing.T) {
	cases := []json.RawMessage{
		nil,
		json.RawMessage(``),
		json.RawMessage(`  null  `),
		json.RawMessage(`true`),
		json.RawMessage(` false `),
		json.RawMessage(`{"supported":true}`),
		json.RawMessage(`"unknown"`),
	}
	for _, c := range cases {
		wp, we := r17BaselineParseACPCapabilityFlag(c)
		gp, ge := parseACPCapabilityFlag(c)
		if gp != wp || ge != we {
			t.Fatalf("parseACPCapabilityFlag(%q) = (%v,%v), want (%v,%v)", string(c), gp, ge, wp, we)
		}
	}

	var base, opt stepTextTracker
	chunks := []struct{ id, text string }{
		{"step-1", "Hello "},
		{"step-1", "world"},
		{"step-1", "!"},
		{"step-2", "Next step"},
	}
	for _, ch := range chunks {
		wb := r17BaselineStepTextAppend(&base, ch.id, ch.text)
		gb := opt.appendChunk(ch.id, ch.text)
		if gb != wb {
			t.Fatalf("appendChunk break mismatch for (%q,%q): got %v want %v", ch.id, ch.text, gb, wb)
		}
	}
	if opt.finalText() != base.finalText() {
		t.Fatalf("finalText mismatch: got %q want %q", opt.finalText(), base.finalText())
	}
}

func BenchmarkR17ParseACPCapabilityFlag_Baseline(b *testing.B) {
	inputs := []json.RawMessage{
		json.RawMessage(`true`),
		json.RawMessage(`false`),
		json.RawMessage(`{"enabled":true}`),
		json.RawMessage(`null`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r17BaselineParseACPCapabilityFlag(inputs[i&3])
	}
}

func BenchmarkR17ParseACPCapabilityFlag_Optimized(b *testing.B) {
	inputs := []json.RawMessage{
		json.RawMessage(`true`),
		json.RawMessage(`false`),
		json.RawMessage(`{"enabled":true}`),
		json.RawMessage(`null`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = parseACPCapabilityFlag(inputs[i&3])
	}
}

func BenchmarkR17StepTextTrackerAppend_Baseline(b *testing.B) {
	var tr stepTextTracker
	tr.cur = make([]byte, 0, 16384)
	tr.appendChunk("step-1", "init")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(tr.cur) > 14000 {
			tr.cur = tr.cur[:0]
		}
		_ = r17BaselineStepTextAppend(&tr, "step-1", "token ")
	}
}

func BenchmarkR17StepTextTrackerAppend_Optimized(b *testing.B) {
	var tr stepTextTracker
	tr.cur = make([]byte, 0, 16384)
	tr.appendChunk("step-1", "init")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(tr.cur) > 14000 {
			tr.cur = tr.cur[:0]
		}
		_ = tr.appendChunk("step-1", "token ")
	}
}
