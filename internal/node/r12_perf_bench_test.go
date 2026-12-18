package node

import (
	"bot-hub/internal/desktop"
	"testing"
)

func BenchmarkR12_FastInputWorker_EnqueuePop(b *testing.B) {
	w := &nodeFastInputWorker{
		notify: make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	xy := 0.5
	moveEv := desktop.UnifiedInput{Kind: "move", X: &xy, Y: &xy}
	clickEv := desktop.UnifiedInput{Kind: "down", Button: "left", X: &xy, Y: &xy}
	keyEv := desktop.UnifiedInput{Kind: "keydown", Key: "a"}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.enqueue(moveEv)
		w.enqueue(moveEv)
		w.enqueue(clickEv)
		w.enqueue(keyEv)
		for {
			if _, ok := w.pop(); !ok {
				break
			}
		}
	}
}
