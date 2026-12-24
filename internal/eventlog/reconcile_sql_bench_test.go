package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"
)

func seedBenchEventLog(b *testing.B, count int) *Log {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("GenerateKey: %v", err)
	}
	l := openBenchLog(b, priv)
	ctx := context.Background()
	for i := 0; i < count; i++ {
		if _, err := l.AppendLocal(ctx, "bench", fmt.Sprintf("k%d", i), []byte(`{"ok":true}`)); err != nil {
			b.Fatalf("AppendLocal %d: %v", i, err)
		}
	}
	// Force cold SQL fallback path by marking idIdx uninitialized.
	l.idIdx.mu.Lock()
	l.idIdx.initialized = false
	l.idIdx.ids = nil
	l.idIdx.prefixValid = false
	l.idIdx.mu.Unlock()
	return l
}

func BenchmarkStorage_ReconcileListIDsInRange_SQL(b *testing.B) {
	ctx := context.Background()
	log := seedBenchEventLog(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ids, err := log.listIDsInRange(ctx, nil, nil)
		if err != nil || len(ids) != 500 {
			b.Fatalf("listIDsInRange: err=%v len=%d", err, len(ids))
		}
	}
}

func BenchmarkStorage_ReconcileComputeFingerprint_SQL(b *testing.B) {
	ctx := context.Background()
	log := seedBenchEventLog(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fp, err := log.ComputeRangeFingerprint(ctx, nil, nil)
		if err != nil || fp.Count != 500 {
			b.Fatalf("ComputeRangeFingerprint: err=%v count=%d", err, fp.Count)
		}
	}
}
