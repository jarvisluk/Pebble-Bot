package runnerd

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"testing"
)

func BenchmarkR9FrameWriteText(b *testing.B) {
	fw := newFrameWriter(io.Discard)
	f := Frame{
		Kind:  FrameText,
		RunID: "run_0123456789abcdef",
		Seq:   42,
		Text:  "Hello, world! Streaming chunk payload with \"quotes\" and\nnewlines for runnerd IPC benchmark.",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fw.Write(f); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR9FrameWriteBatchText(b *testing.B) {
	fw := newFrameWriter(io.Discard)
	batch := make([]Frame, 32)
	for i := range batch {
		switch i % 4 {
		case 0:
			batch[i] = Frame{Kind: FrameText, RunID: "run_0123456789abcdef", Seq: int64(i + 1), Text: "Streaming text delta chunk for batch encoding."}
		case 1:
			batch[i] = Frame{Kind: FrameThought, RunID: "run_0123456789abcdef", Seq: int64(i + 1), Text: "Reasoning step delta chunk."}
		case 2:
			batch[i] = Frame{Kind: FrameToolUse, RunID: "run_0123456789abcdef", Seq: int64(i + 1), ToolName: "bash"}
		default:
			batch[i] = Frame{Kind: FrameTextBreak, RunID: "run_0123456789abcdef", Seq: int64(i + 1)}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fw.WriteBatch(batch); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR9ManagedRunRingTrim(b *testing.B) {
	template := make([]Frame, maxBufferedEventsPerRun)
	for i := range template {
		template[i] = Frame{Kind: FrameText, RunID: "run_ring", Seq: int64(i + 1), Text: "chunk"}
	}
	f := Frame{Kind: FrameText, Text: "next"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		r := &managedRun{
			runID:   "run_ring",
			baseSeq: 1,
			lastSeq: maxBufferedEventsPerRun,
			events:  append(make([]Frame, 0, maxBufferedEventsPerRun), template...),
		}
		b.StartTimer()
		r.appendEventLocked(f)
	}
}

func TestR9FastStreamFrameEquivalence(t *testing.T) {
	frames := []Frame{
		{Kind: FrameText, RunID: "run_1", Seq: 7, Text: "Hello \"world\"\nline2\t<tag>&\u2028\u2029中文"},
		{Kind: FrameThought, RunID: "run_1", Seq: 8, Text: "Thinking... \x00\x1f"},
		{Kind: FrameToolUse, RunID: "run_1", Seq: 9, ToolName: "bash"},
		{Kind: FrameTextBreak, RunID: "run_1", Seq: 10},
		{Kind: FrameSteerConsumed, RunID: "run_1", Seq: 11},
		{Kind: FrameText, RunID: "run_1", Seq: 12, Text: "extra", Error: "fallback-check"},
	}
	for i, f := range frames {
		var buf bytes.Buffer
		if err := encodeLengthPrefixedFrame(&buf, &f); err != nil {
			t.Fatalf("case %d encode: %v", i, err)
		}
		raw := buf.Bytes()
		if len(raw) < 4 {
			t.Fatalf("case %d: short frame %d", i, len(raw))
		}
		n := int(binary.BigEndian.Uint32(raw[:4]))
		if n != len(raw)-4 {
			t.Fatalf("case %d: header len=%d payload=%d", i, n, len(raw)-4)
		}
		var got Frame
		if err := json.Unmarshal(raw[4:], &got); err != nil {
			t.Fatalf("case %d unmarshal: %v (json=%s)", i, err, string(raw[4:]))
		}
		if got.Kind != f.Kind || got.RunID != f.RunID || got.Seq != f.Seq || got.Text != f.Text || got.ToolName != f.ToolName || got.Error != f.Error {
			t.Fatalf("case %d round-trip mismatch: got=%+v want=%+v", i, got, f)
		}
	}
}
