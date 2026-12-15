package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openBenchLog(b *testing.B, priv ed25519.PrivateKey) *Log {
	b.Helper()
	l, err := Open(filepath.Join(b.TempDir(), "events.db"), priv)
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { _ = l.Close() })
	return l
}

func runBenchReconcile(b *testing.B, ctx context.Context, a, c *Log) (ReconcileStats, ReconcileStats) {
	b.Helper()
	connA, connC := net.Pipe()
	defer connA.Close()
	defer connC.Close()
	var (
		statsA, statsC ReconcileStats
		errA, errC     error
		wg             sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		statsA, errA = a.Reconcile(ctx, connA, c.PeerID())
	}()
	go func() {
		defer wg.Done()
		statsC, errC = c.Reconcile(ctx, connC, a.PeerID())
	}()
	wg.Wait()
	if errA != nil || errC != nil {
		b.Fatalf("reconcile errA=%v errC=%v", errA, errC)
	}
	return statsA, statsC
}

func BenchmarkNegentropyReconcile_Identical10k(b *testing.B) {
	ctx := context.Background()
	_, privA, _ := ed25519.GenerateKey(rand.Reader)
	_, privB, _ := ed25519.GenerateKey(rand.Reader)
	logA := openBenchLog(b, privA)
	logB := openBenchLog(b, privB)

	events := make([]Event, 0, 10000)
	for i := 0; i < 10000; i++ {
		ev, err := logA.AppendLocal(ctx, "msg:b1", "msg.appended", []byte(fmt.Sprintf(`{"uid":"u-%d","text":"hello world"}`, i)))
		if err != nil {
			b.Fatalf("append %d: %v", i, err)
		}
		events = append(events, ev)
	}
	if _, err := logB.AppendBatch(ctx, events); err != nil {
		b.Fatalf("seed B: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runBenchReconcile(b, ctx, logA, logB)
	}
}

func BenchmarkNegentropyReconcile_Delta50Of2k(b *testing.B) {
	ctx := context.Background()
	_, privA, _ := ed25519.GenerateKey(rand.Reader)
	_, privB, _ := ed25519.GenerateKey(rand.Reader)

	seedLog := openBenchLog(b, privA)
	shared := make([]Event, 0, 2000)
	for i := 0; i < 2000; i++ {
		ev, err := seedLog.AppendLocal(ctx, "msg:b1", "msg.appended", []byte(fmt.Sprintf(`{"uid":"s-%d","text":"shared"}`, i)))
		if err != nil {
			b.Fatalf("seed %d: %v", i, err)
		}
		shared = append(shared, ev)
	}
	delta := make([]Event, 0, 50)
	for i := 0; i < 50; i++ {
		ev, err := seedLog.AppendLocal(ctx, "msg:b1", "msg.appended", []byte(fmt.Sprintf(`{"uid":"d-%d","text":"delta"}`, i)))
		if err != nil {
			b.Fatalf("delta %d: %v", i, err)
		}
		delta = append(delta, ev)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		logA := openBenchLog(b, privA)
		logB := openBenchLog(b, privB)
		if _, err := logA.AppendBatch(ctx, shared); err != nil {
			b.Fatalf("seed A: %v", err)
		}
		if _, err := logA.AppendBatch(ctx, delta); err != nil {
			b.Fatalf("delta A: %v", err)
		}
		if _, err := logB.AppendBatch(ctx, shared); err != nil {
			b.Fatalf("seed B: %v", err)
		}
		b.StartTimer()

		_, statsB := runBenchReconcile(b, ctx, logA, logB)
		if statsB.Received != len(delta) {
			b.Fatalf("received=%d want=%d", statsB.Received, len(delta))
		}
	}
}

func BenchmarkAppendBatch_500(b *testing.B) {
	ctx := context.Background()
	_, privA, _ := ed25519.GenerateKey(rand.Reader)
	_, privB, _ := ed25519.GenerateKey(rand.Reader)
	seedLog := openBenchLog(b, privA)
	events := make([]Event, 0, 500)
	for i := 0; i < 500; i++ {
		ev, err := seedLog.AppendLocal(ctx, "msg:b1", "msg.appended", []byte(fmt.Sprintf(`{"uid":"b-%d","text":"payload-%d","ts":"%s"}`, i, i, time.Now().UTC().Format(time.RFC3339Nano))))
		if err != nil {
			b.Fatalf("append %d: %v", i, err)
		}
		events = append(events, ev)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		dst := openBenchLog(b, privB)
		b.StartTimer()
		if _, err := dst.AppendBatch(ctx, events); err != nil {
			b.Fatalf("AppendBatch: %v", err)
		}
	}
}
