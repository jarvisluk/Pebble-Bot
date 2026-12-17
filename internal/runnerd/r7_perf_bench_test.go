package runnerd

import (
	"io"
	"testing"
)

func BenchmarkR7FrameWrite(b *testing.B) {
	fw := newFrameWriter(io.Discard)
	f := Frame{
		Kind:  FrameText,
		RunID: "run_0123456789abcdef",
		Seq:   42,
		Text:  "Hello, world! Streaming chunk payload for runnerd IPC benchmark.",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fw.Write(f); err != nil {
			b.Fatal(err)
		}
	}
}
