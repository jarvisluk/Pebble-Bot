package runnerd

import (
	"testing"
)

func BenchmarkR12_ManagedRunAppendOverflow(b *testing.B) {
	r := &managedRun{runID: "run_r12", notify: make(chan struct{}, 1)}
	for i := 0; i < maxBufferedEventsPerRun; i++ {
		r.appendEventLocked(Frame{Kind: FrameText, Text: "chunk"})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.appendEventLocked(Frame{Kind: FrameText, Text: "chunk"})
	}
}

func BenchmarkR12_ChunkBatcherAppendFlush(b *testing.B) {
	r := &managedRun{runID: "run_r12", notify: make(chan struct{}, 1)}
	cb := newRunChunkBatcher(r)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cb.append(FrameText, "hello ")
		cb.append(FrameText, "world!")
		cb.Flush()
	}
}
