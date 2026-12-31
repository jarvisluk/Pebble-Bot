package durable

import (
	"context"
	"testing"
	"time"
)

func BenchmarkPerf20270101c_EngineInspect_CachedSteps32(b *testing.B) {
	s := openR21SQLiteStore(b)
	taskID, _ := seedR21DurableSteps(b, s, 4, 32)
	eng := NewEngine(s, EngineOptions{OwnerPeer: "peer-a", LeaseTTL: time.Hour})
	ctx := context.Background()
	if _, err := eng.Inspect(ctx, taskID); err != nil {
		b.Fatalf("warmup Inspect: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := eng.Inspect(ctx, taskID)
		if err != nil || len(snap.CompletedSteps) != 32 {
			b.Fatalf("Inspect: err=%v completed=%d", err, len(snap.CompletedSteps))
		}
	}
}

func BenchmarkPerf20270101c_SQLiteLoadStepsReadOnly(b *testing.B) {
	s := openR21SQLiteStore(b)
	taskID, _ := seedR21DurableSteps(b, s, 8, 32)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		steps, err := s.LoadStepsReadOnly(ctx, taskID)
		if err != nil || len(steps) != 32 {
			b.Fatalf("LoadStepsReadOnly: len=%d err=%v", len(steps), err)
		}
	}
}

func TestPerf20270101c_SQLiteLoadStepsReadOnly_CapAndParity(t *testing.T) {
	s := openR21SQLiteStore(t)
	ctx := context.Background()
	taskID, _ := seedR21DurableSteps(t, s, 2, 4)

	ro1, err := s.LoadStepsReadOnly(ctx, taskID)
	if err != nil || len(ro1) != 4 {
		t.Fatalf("LoadStepsReadOnly miss: len=%d err=%v", len(ro1), err)
	}
	if cap(ro1) != len(ro1) {
		t.Fatalf("expected capped slice cap==len, got cap=%d len=%d", cap(ro1), len(ro1))
	}
	ro2, err := s.LoadStepsReadOnly(ctx, taskID)
	if err != nil || len(ro2) != 4 || cap(ro2) != len(ro2) {
		t.Fatalf("LoadStepsReadOnly hit: len=%d cap=%d err=%v", len(ro2), cap(ro2), err)
	}
	// Mutating LoadSteps copy must not corrupt LoadStepsReadOnly cache view.
	cp, err := s.LoadSteps(ctx, taskID)
	if err != nil || len(cp) != 4 {
		t.Fatalf("LoadSteps: len=%d err=%v", len(cp), err)
	}
	orig := cp[0].Payload[0]
	cp[0].Payload[0] = '!'
	ro3, err := s.LoadStepsReadOnly(ctx, taskID)
	if err != nil || ro3[0].Payload[0] != orig {
		t.Fatalf("cache corrupted via LoadSteps mutation: got=%q want=%q err=%v", ro3[0].Payload[0], orig, err)
	}
}
