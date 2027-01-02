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
	store.cacheMu.Lock()
	_, step1StillCached := store.completedCache["task-a"][1]
	_, step2StillCached := store.completedCache["task-a"][2]
	store.cacheMu.Unlock()
	if !step1StillCached || !step2StillCached {
		t.Fatalf("expected completedCache preserved on EventStepStarted, step1=%v step2=%v", step1StillCached, step2StillCached)
	}

	// Completing step 2 must update only step 2 in completedCache, keeping step 1 cached.
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-a", StepSeq: 2, EventKind: EventStepCompleted,
		StepKind: "tool", Status: StepStatusDone, LeaseEpoch: l1.Epoch, OwnerPeer: l1.OwnerPeer,
		Payload: json.RawMessage(`"step2-done"`),
	}); err != nil {
		t.Fatal(err)
	}
	store.cacheMu.Lock()
	_, step1StillCached = store.completedCache["task-a"][1]
	step2Entry, step2StillCached := store.completedCache["task-a"][2]
	store.cacheMu.Unlock()
	if !step1StillCached {
		t.Fatalf("expected step 1 to remain cached when step 2 completes")
	}
	if !step2StillCached || !step2Entry.ok || string(step2Entry.res.Output) != `"step2-done"` {
		t.Fatalf("expected step 2 cache entry updated in place when step 2 completes, hit=%v entry=%+v", step2StillCached, step2Entry)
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
	store.cacheMu.Lock()
	valid := store.taskIDsValid
	store.cacheMu.Unlock()
	if !valid {
		t.Fatalf("expected taskIDsValid to remain true after incremental append")
	}
	ids, err = store.ListTaskIDs(ctx)
	if err != nil || !reflect.DeepEqual(ids, []string{"task-a", "task-b"}) {
		t.Fatalf("unexpected updated task IDs: %v err=%v", ids, err)
	}
}

func TestSQLiteStepStore_IncrementalCacheAndLogSeqParity(t *testing.T) {
	store, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	// Warm empty cache for task-p and warm taskIDsCache.
	if steps, err := store.LoadSteps(ctx, "task-p"); err != nil || len(steps) != 0 {
		t.Fatalf("expected empty initial steps, len=%d err=%v", len(steps), err)
	}
	if _, err := store.ListTaskIDs(ctx); err != nil {
		t.Fatal(err)
	}
	l, err := store.AcquireLease(ctx, "task-p", "peer-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(`{"k":"v1"}`)
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-p", StepSeq: 1, EventKind: EventStepCompleted,
		StepKind: "tool", Status: StepStatusDone, LeaseEpoch: l.Epoch, OwnerPeer: l.OwnerPeer,
		Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	// Mutating caller buffer after AppendStep must not corrupt cached step.
	payload[6] = 'X'

	// Failed append (stale epoch) must not mutate stepsCache or taskIDsCache.
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-p", StepSeq: 2, EventKind: EventStepCompleted,
		StepKind: "tool", Status: StepStatusDone, LeaseEpoch: l.Epoch + 99, OwnerPeer: l.OwnerPeer,
		Payload: json.RawMessage(`{"bad":true}`),
	}); err == nil {
		t.Fatal("expected stale lease error")
	}
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "task-uncommitted", StepSeq: 1, EventKind: EventTaskCreated,
		State: StateQueued, LeaseEpoch: 1, OwnerPeer: "peer-1",
	}); err == nil {
		t.Fatal("expected stale lease error for task without lease")
	}

	cachedSteps, err := store.LoadSteps(ctx, "task-p")
	if err != nil || len(cachedSteps) != 1 {
		t.Fatalf("expected 1 cached step, len=%d err=%v", len(cachedSteps), err)
	}
	if string(cachedSteps[0].Payload) != `{"k":"v1"}` {
		t.Fatalf("cached payload corrupted by caller mutation: %s", string(cachedSteps[0].Payload))
	}
	ids, err := store.ListTaskIDs(ctx)
	if err != nil || !reflect.DeepEqual(ids, []string{"task-p"}) {
		t.Fatalf("expected only committed task-p in taskIDsCache, got %v err=%v", ids, err)
	}

	// Compare cached record against a fresh cold DB read.
	store.cacheMu.Lock()
	store.stepsCache = nil
	store.cacheMu.Unlock()
	freshSteps, err := store.LoadSteps(ctx, "task-p")
	if err != nil || len(freshSteps) != 1 {
		t.Fatalf("expected 1 fresh step, len=%d err=%v", len(freshSteps), err)
	}
	if cachedSteps[0].LogSeq != freshSteps[0].LogSeq || cachedSteps[0].LogSeq == 0 {
		t.Fatalf("LogSeq mismatch: cached=%d fresh=%d", cachedSteps[0].LogSeq, freshSteps[0].LogSeq)
	}
	if !cachedSteps[0].CreatedAt.Equal(freshSteps[0].CreatedAt) {
		t.Fatalf("CreatedAt mismatch: cached=%v fresh=%v", cachedSteps[0].CreatedAt, freshSteps[0].CreatedAt)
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
		store.cacheMu.Lock()
		store.applyAppendedStepCacheLocked(StepRecord{TaskID: tid, EventKind: EventStepStarted, StepSeq: 1}, 0, false, time.Time{})
		store.cacheMu.Unlock()
		if _, err := store.ListTaskIDs(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
