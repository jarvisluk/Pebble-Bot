package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func seedFull512Cache(b *testing.B) (*SQLiteStepStore, []string) {
	b.Helper()
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	ids := make([]string, defaultMaxCachedTasks)
	payload := json.RawMessage(`{"ok":true,"n":1}`)
	for i := 0; i < defaultMaxCachedTasks; i++ {
		tid := fmt.Sprintf("task-%04d", i)
		ids[i] = tid
		if err := store.AppendStep(ctx, StepRecord{
			TaskID:    tid,
			StepSeq:   1,
			EventKind: EventStepCompleted,
			StepKind:  "work",
			Status:    StepStatusDone,
			Payload:   payload,
		}); err != nil {
			b.Fatalf("AppendStep(%s): %v", tid, err)
		}
		if _, err := store.LoadSteps(ctx, tid); err != nil {
			b.Fatalf("warm LoadSteps(%s): %v", tid, err)
		}
		if _, ok, err := store.LoadCompletedStep(ctx, tid, 1); err != nil || !ok {
			b.Fatalf("warm LoadCompletedStep(%s): ok=%v err=%v", tid, ok, err)
		}
	}
	return store, ids
}

func BenchmarkPerf20270102c_LoadSteps_Full512CacheHit(b *testing.B) {
	store, ids := seedFull512Cache(b)
	ctx := context.Background()
	const mask = defaultMaxCachedTasks - 1 // 512 is a power of 2
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		steps, err := store.LoadSteps(ctx, ids[i&mask])
		if err != nil || len(steps) != 1 {
			b.Fatalf("LoadSteps: len=%d err=%v", len(steps), err)
		}
	}
}

func BenchmarkPerf20270102c_LoadStepsReadOnly_Full512CacheHit(b *testing.B) {
	store, ids := seedFull512Cache(b)
	ctx := context.Background()
	const mask = defaultMaxCachedTasks - 1
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		steps, err := store.LoadStepsReadOnly(ctx, ids[i&mask])
		if err != nil || len(steps) != 1 {
			b.Fatalf("LoadStepsReadOnly: len=%d err=%v", len(steps), err)
		}
	}
}

func BenchmarkPerf20270102c_LoadCompletedStep_Full512CacheHit(b *testing.B) {
	store, ids := seedFull512Cache(b)
	ctx := context.Background()
	const mask = defaultMaxCachedTasks - 1
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, err := store.LoadCompletedStep(ctx, ids[i&mask], 1); err != nil || !ok {
			b.Fatalf("LoadCompletedStep: ok=%v err=%v", ok, err)
		}
	}
}
