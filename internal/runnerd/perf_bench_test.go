package runnerd

import (
	"bytes"
	"testing"
)

func BenchmarkFrameRoundTrip(b *testing.B) {
	batch := make([]Frame, 32)
	for i := range batch {
		batch[i] = Frame{
			Kind:  FrameText,
			RunID: "run_bench_001",
			Seq:   int64(i + 1),
			Text:  "streaming runnerd chunk payload for framing allocation benchmark",
		}
	}
	var wire bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wire.Reset()
		fw := newFrameWriter(&wire)
		if err := fw.WriteBatch(batch); err != nil {
			b.Fatal(err)
		}
		br := newFrameReader(&wire)
		for range batch {
			if _, err := readFrame(br); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkSliceEventsAfter(b *testing.B) {
	r := &managedRun{runID: "run_bench"}
	for i := 0; i < 200; i++ {
		r.appendEventLocked(Frame{Kind: FrameText, Text: "chunk"})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cursor := int64((i % 190) + 1)
		out := r.sliceEventsAfterLocked(cursor)
		if len(out) == 0 {
			b.Fatal("expected events")
		}
	}
}

func BenchmarkSliceEventsAfterInto(b *testing.B) {
	r := &managedRun{runID: "run_bench"}
	for i := 0; i < 200; i++ {
		r.appendEventLocked(Frame{Kind: FrameText, Text: "chunk"})
	}
	var dst []Frame
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cursor := int64((i % 190) + 1)
		dst = r.sliceEventsAfterIntoLocked(cursor, dst)
		if len(dst) == 0 {
			b.Fatal("expected events")
		}
	}
}
