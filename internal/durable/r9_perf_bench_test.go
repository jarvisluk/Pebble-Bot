package durable

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func BenchmarkR9ReplayTaskSteps(b *testing.B) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	steps := make([]StepRecord, 0, 402)
	steps = append(steps, StepRecord{
		TaskID:    "task-replay",
		EventKind: EventTaskCreated,
		State:     StateQueued,
		OwnerPeer: "peer-a",
		CreatedAt: now,
	})
	steps = append(steps, StepRecord{
		TaskID:     "task-replay",
		EventKind:  EventTaskStateChanged,
		State:      StateRunning,
		LeaseEpoch: 1,
		OwnerPeer:  "peer-a",
		CreatedAt:  now.Add(time.Second),
	})
	payload := json.RawMessage(`{"ok":true,"n":42}`)
	for i := uint64(1); i <= 200; i++ {
		steps = append(steps,
			StepRecord{
				TaskID:     "task-replay",
				StepSeq:    i,
				EventKind:  EventStepStarted,
				StepKind:   "tool",
				Status:     StepStatusStarted,
				LeaseEpoch: 1,
				OwnerPeer:  "peer-a",
				CreatedAt:  now.Add(time.Duration(i) * time.Second),
			},
			StepRecord{
				TaskID:     "task-replay",
				StepSeq:    i,
				EventKind:  EventStepCompleted,
				StepKind:   "tool",
				Status:     StepStatusDone,
				LeaseEpoch: 1,
				OwnerPeer:  "peer-a",
				Payload:    payload,
				CreatedAt:  now.Add(time.Duration(i)*time.Second + 100*time.Millisecond),
			},
		)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := Replay("task-replay", steps)
		if err != nil || len(snap.CompletedSteps) != 200 {
			b.Fatalf("replay failed: err=%v len=%d", err, len(snap.CompletedSteps))
		}
	}
}

func BenchmarkR9EventLogLoadSteps(b *testing.B) {
	ctx := context.Background()
	sink := newBenchMemEventLogSink()
	store := NewEventLogStepStore(sink)
	lease, err := store.AcquireLease(ctx, "task-load", "peer-a", time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	payload := json.RawMessage(`{"ok":true}`)
	for s := uint64(1); s <= 200; s++ {
		if err := store.AppendStep(ctx, StepRecord{
			TaskID:     "task-load",
			StepSeq:    s,
			EventKind:  EventStepCompleted,
			StepKind:   "tool",
			Status:     StepStatusDone,
			LeaseEpoch: lease.Epoch,
			OwnerPeer:  lease.OwnerPeer,
			Payload:    payload,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		steps, err := store.LoadSteps(ctx, "task-load")
		if err != nil || len(steps) != 200 {
			b.Fatalf("load failed: err=%v len=%d", err, len(steps))
		}
	}
}
