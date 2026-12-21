package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openR21SQLiteStore(tb testing.TB) *SQLiteStepStore {
	tb.Helper()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	s, err := OpenSQLiteStepStore(filepath.Join(tb.TempDir(), "durable.db"), WithSQLiteClock(func() time.Time { return now }))
	if err != nil {
		tb.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	tb.Cleanup(func() { _ = s.Close() })
	return s
}

func seedR21DurableSteps(tb testing.TB, s *SQLiteStepStore, taskCount, stepsPerTask int) (string, uint64) {
	tb.Helper()
	ctx := context.Background()
	var targetTask string
	for t := 0; t < taskCount; t++ {
		taskID := fmt.Sprintf("task-%03d", t)
		if t == taskCount/2 {
			targetTask = taskID
		}
		lease, err := s.AcquireLease(ctx, taskID, "peer-a", time.Hour)
		if err != nil {
			tb.Fatalf("AcquireLease(%s): %v", taskID, err)
		}
		for i := 1; i <= stepsPerTask; i++ {
			payload := json.RawMessage(fmt.Sprintf(`{"step":%d,"result":"ok-%s-%d"}`, i, taskID, i))
			if err := s.AppendStep(ctx, StepRecord{
				TaskID:         taskID,
				StepSeq:        uint64(i),
				EventKind:      EventStepCompleted,
				StepKind:       "tool_call",
				State:          StateRunning,
				Status:         StepStatusDone,
				LeaseEpoch:     lease.Epoch,
				OwnerPeer:      lease.OwnerPeer,
				IdempotencyKey: fmt.Sprintf("%s:%d", taskID, i),
				Payload:        payload,
			}); err != nil {
				tb.Fatalf("AppendStep(%s,%d): %v", taskID, i, err)
			}
		}
	}
	return targetTask, uint64(stepsPerTask / 2)
}

func BenchmarkR21_SQLiteLoadSteps(b *testing.B) {
	s := openR21SQLiteStore(b)
	taskID, _ := seedR21DurableSteps(b, s, 8, 32)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		steps, err := s.LoadSteps(ctx, taskID)
		if err != nil || len(steps) != 32 {
			b.Fatalf("LoadSteps: len=%d err=%v", len(steps), err)
		}
	}
}

func BenchmarkR21_SQLiteLoadCompletedStep(b *testing.B) {
	s := openR21SQLiteStore(b)
	taskID, stepSeq := seedR21DurableSteps(b, s, 8, 32)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, ok, err := s.LoadCompletedStep(ctx, taskID, stepSeq)
		if err != nil || !ok || res.StepSeq != stepSeq {
			b.Fatalf("LoadCompletedStep: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR21_SQLiteListTaskIDs(b *testing.B) {
	s := openR21SQLiteStore(b)
	seedR21DurableSteps(b, s, 32, 4)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ids, err := s.ListTaskIDs(ctx)
		if err != nil || len(ids) != 32 {
			b.Fatalf("ListTaskIDs: len=%d err=%v", len(ids), err)
		}
	}
}

func TestR21_SQLiteStepStoreCache_InvalidationAndCopySafety(t *testing.T) {
	s := openR21SQLiteStore(t)
	ctx := context.Background()

	taskID, stepSeq := seedR21DurableSteps(t, s, 4, 6)

	steps1, err := s.LoadSteps(ctx, taskID)
	if err != nil || len(steps1) != 6 {
		t.Fatalf("LoadSteps initial: len=%d err=%v", len(steps1), err)
	}
	origByte := steps1[0].Payload[0]
	steps1[0].Payload[0] = 'X'
	steps1[0].StepKind = "corrupted"
	steps2, err := s.LoadSteps(ctx, taskID)
	if err != nil || len(steps2) != 6 {
		t.Fatalf("LoadSteps second: len=%d err=%v", len(steps2), err)
	}
	if steps2[0].Payload[0] != origByte || steps2[0].StepKind == "corrupted" {
		t.Fatalf("LoadSteps cache corrupted by caller mutation: %+v", steps2[0])
	}

	res1, ok, err := s.LoadCompletedStep(ctx, taskID, stepSeq)
	if err != nil || !ok {
		t.Fatalf("LoadCompletedStep initial: ok=%v err=%v", ok, err)
	}
	origOut := res1.Output[0]
	res1.Output[0] = 'Z'
	res2, ok, err := s.LoadCompletedStep(ctx, taskID, stepSeq)
	if err != nil || !ok {
		t.Fatalf("LoadCompletedStep second: ok=%v err=%v", ok, err)
	}
	if res2.Output[0] != origOut {
		t.Fatalf("LoadCompletedStep cache corrupted by caller mutation")
	}

	ids1, err := s.ListTaskIDs(ctx)
	if err != nil || len(ids1) != 4 {
		t.Fatalf("ListTaskIDs initial: len=%d err=%v", len(ids1), err)
	}
	ids1[0] = "tampered"
	ids2, err := s.ListTaskIDs(ctx)
	if err != nil || ids2[0] == "tampered" {
		t.Fatalf("ListTaskIDs cache corrupted by caller mutation: %v", ids2)
	}

	lease, ok, err := s.CurrentLease(ctx, taskID)
	if err != nil || !ok {
		t.Fatalf("CurrentLease: ok=%v err=%v", ok, err)
	}
	if err := s.AppendStep(ctx, StepRecord{
		TaskID:         taskID,
		StepSeq:        7,
		EventKind:      EventStepCompleted,
		StepKind:       "tool_call",
		State:          StateRunning,
		Status:         StepStatusDone,
		LeaseEpoch:     lease.Epoch,
		OwnerPeer:      lease.OwnerPeer,
		IdempotencyKey: taskID + ":7",
		Payload:        json.RawMessage(`{"step":7}`),
	}); err != nil {
		t.Fatalf("AppendStep(7): %v", err)
	}
	steps3, err := s.LoadSteps(ctx, taskID)
	if err != nil || len(steps3) != 7 {
		t.Fatalf("LoadSteps after append: len=%d err=%v", len(steps3), err)
	}
	if _, ok, err := s.LoadCompletedStep(ctx, taskID, 7); err != nil || !ok {
		t.Fatalf("LoadCompletedStep(7) after append: ok=%v err=%v", ok, err)
	}

	newLease, err := s.AcquireLease(ctx, "task-new", "peer-a", time.Hour)
	if err != nil {
		t.Fatalf("AcquireLease(task-new): %v", err)
	}
	if err := s.AppendStep(ctx, StepRecord{
		TaskID:     "task-new",
		StepSeq:    1,
		EventKind:  EventTaskCreated,
		State:      StateRunning,
		LeaseEpoch: newLease.Epoch,
		OwnerPeer:  newLease.OwnerPeer,
	}); err != nil {
		t.Fatalf("AppendStep(task-new): %v", err)
	}
	ids3, err := s.ListTaskIDs(ctx)
	if err != nil || len(ids3) != 5 || ids3[4] != "task-new" {
		t.Fatalf("ListTaskIDs after new task: %v err=%v", ids3, err)
	}
}

func TestR21_SQLiteStepStoreCache_ConcurrentRace(t *testing.T) {
	s := openR21SQLiteStore(t)
	ctx := context.Background()
	taskID, stepSeq := seedR21DurableSteps(t, s, 4, 8)
	lease, ok, err := s.CurrentLease(ctx, taskID)
	if err != nil || !ok {
		t.Fatalf("CurrentLease: ok=%v err=%v", ok, err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if id == 0 && i%5 == 0 {
					_ = s.AppendStep(ctx, StepRecord{
						TaskID:     taskID,
						StepSeq:    uint64(100 + i),
						EventKind:  EventStepCompleted,
						StepKind:   "tool_call",
						State:      StateRunning,
						Status:     StepStatusDone,
						LeaseEpoch: lease.Epoch,
						OwnerPeer:  lease.OwnerPeer,
						Payload:    json.RawMessage(`{"ok":true}`),
					})
				} else {
					_, _ = s.LoadSteps(ctx, taskID)
					_, _, _ = s.LoadCompletedStep(ctx, taskID, stepSeq)
					_, _ = s.ListTaskIDs(ctx)
				}
			}
		}(g)
	}
	wg.Wait()
}
