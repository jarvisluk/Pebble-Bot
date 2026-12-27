package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestStorageOpt20261228c_ScopedCacheInvalidation(t *testing.T) {
	store, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	l1, err := store.AcquireLease(ctx, "task-a", "peer-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-a", StepSeq: 1, EventKind: EventStepCompleted,
		StepKind: "tool", Status: StepStatusDone, LeaseEpoch: l1.Epoch, OwnerPeer: l1.OwnerPeer,
		Payload: json.RawMessage(`"step1-v1"`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.LoadCompletedStep(ctx, "task-a", 1); err != nil || !ok {
		t.Fatalf("expected step 1 completed, ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.LoadCompletedStep(ctx, "task-a", 2); err != nil || ok {
		t.Fatalf("expected step 2 missing, ok=%v err=%v", ok, err)
	}

	// Non-completed event must keep completedCache intact.
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-a", StepSeq: 2, EventKind: EventStepStarted,
		StepKind: "tool", Status: StepStatusStarted, LeaseEpoch: l1.Epoch, OwnerPeer: l1.OwnerPeer,
	}); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	_, step1StillCached := store.completedCache["task-a"][1]
	_, step2StillCached := store.completedCache["task-a"][2]
	store.mu.Unlock()
	if !step1StillCached || !step2StillCached {
		t.Fatalf("expected completedCache preserved on EventStepStarted, step1=%v step2=%v", step1StillCached, step2StillCached)
	}

	// Completing step 2 must invalidate only step 2, keeping step 1 cached.
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-a", StepSeq: 2, EventKind: EventStepCompleted,
		StepKind: "tool", Status: StepStatusDone, LeaseEpoch: l1.Epoch, OwnerPeer: l1.OwnerPeer,
		Payload: json.RawMessage(`"step2-done"`),
	}); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	_, step1StillCached = store.completedCache["task-a"][1]
	_, step2StillCached = store.completedCache["task-a"][2]
	store.mu.Unlock()
	if !step1StillCached {
		t.Fatalf("expected step 1 to remain cached when step 2 completes")
	}
	if step2StillCached {
		t.Fatalf("expected step 2 cache entry invalidated when step 2 completes")
	}
	got2, ok, err := store.LoadCompletedStep(ctx, "task-a", 2)
	if err != nil || !ok || string(got2.Output) != `"step2-done"` {
		t.Fatalf("unexpected step 2 result: ok=%v err=%v out=%s", ok, err, string(got2.Output))
	}

	// Warm ListTaskIDs, then append a brand-new task and verify incremental cache append preserves order.
	ids, err := store.ListTaskIDs(ctx)
	if err != nil || !reflect.DeepEqual(ids, []string{"task-a"}) {
		t.Fatalf("unexpected initial task IDs: %v err=%v", ids, err)
	}
	l2, err := store.AcquireLease(ctx, "task-b", "peer-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-b", StepSeq: 1, EventKind: EventStepStarted,
		StepKind: "tool", Status: StepStatusStarted, LeaseEpoch: l2.Epoch, OwnerPeer: l2.OwnerPeer,
	}); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	valid := store.taskIDsValid
	store.mu.Unlock()
	if !valid {
		t.Fatalf("expected taskIDsValid to remain true after incremental append")
	}
	ids, err = store.ListTaskIDs(ctx)
	if err != nil || !reflect.DeepEqual(ids, []string{"task-a", "task-b"}) {
		t.Fatalf("unexpected updated task IDs: %v err=%v", ids, err)
	}
}

func BenchmarkStorageOpt20261228c_ListTaskIDsAfterNewTask(b *testing.B) {
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	for i := 0; i < 200; i++ {
		tid := fmt.Sprintf("seed-%03d", i)
		l, err := store.AcquireLease(ctx, tid, "peer-1", time.Hour)
		if err != nil {
			b.Fatal(err)
		}
		if err := store.AppendStep(ctx, StepRecord{
			TaskID: tid, StepSeq: 1, EventKind: EventStepStarted,
			StepKind: "tool", Status: StepStatusStarted, LeaseEpoch: l.Epoch, OwnerPeer: l.OwnerPeer,
		}); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := store.ListTaskIDs(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tid := fmt.Sprintf("bench-%d", i)
		store.mu.Lock()
		store.invalidateTaskCacheLocked(tid, EventStepStarted, 1)
		store.mu.Unlock()
		if _, err := store.ListTaskIDs(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
