package eventlog

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestR18MeshSyncConcurrentCoalescing(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, logA, syncA, nodeB, logB, _ := newTestMeshPair(t, nil)
	for i := 0; i < 16; i++ {
		if _, err := logB.AppendLocal(ctx, "chat:bot1", "msg.created", []byte("from-b")); err != nil {
			t.Fatalf("logB.AppendLocal: %v", err)
		}
	}

	const concurrency = 6
	var wg sync.WaitGroup
	errs := make([]error, concurrency)
	stats := make([]ReconcileStats, concurrency)
	start := make(chan struct{})
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			stats[idx], errs[idx] = syncA.SyncEventLog(ctx, nodeB.PeerID())
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d SyncEventLog failed: %v", i, err)
		}
	}
	evA, err := logA.QueryStream(ctx, "chat:bot1", HLC{}, 0)
	if err != nil || len(evA) != 16 {
		t.Fatalf("expected 16 converged events on logA, got %d err=%v", len(evA), err)
	}
}

func BenchmarkR18MeshSyncConcurrentCoalesced(b *testing.B) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _, syncA, nodeB, _, _ := newTestMeshPair(&testing.T{}, nil)
	// Warm up QUIC connection.
	if _, err := syncA.SyncEventLog(ctx, nodeB.PeerID()); err != nil {
		b.Fatalf("warmup SyncEventLog: %v", err)
	}

	const callers = 4
	b.Run("Baseline_Uncoalesced4x", func(b *testing.B) {
		b.ReportAllocs()
		var errCnt atomic.Int64
		for i := 0; i < b.N; i++ {
			var wg sync.WaitGroup
			for c := 0; c < callers; c++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := syncA.syncEventLogOnce(ctx, nodeB.PeerID()); err != nil {
						errCnt.Add(1)
					}
				}()
			}
			wg.Wait()
		}
		if errCnt.Load() > 0 {
			b.Fatalf("unexpected baseline errors: %d", errCnt.Load())
		}
	})

	b.Run("Optimized_Coalesced4x", func(b *testing.B) {
		b.ReportAllocs()
		var errCnt atomic.Int64
		for i := 0; i < b.N; i++ {
			var wg sync.WaitGroup
			for c := 0; c < callers; c++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := syncA.SyncEventLog(ctx, nodeB.PeerID()); err != nil {
						errCnt.Add(1)
					}
				}()
			}
			wg.Wait()
		}
		if errCnt.Load() > 0 {
			b.Fatalf("unexpected optimized errors: %d", errCnt.Load())
		}
	})
}
