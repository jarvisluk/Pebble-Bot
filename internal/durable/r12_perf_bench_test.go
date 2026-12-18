package durable

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

type r12MemEventSink struct {
	streams map[string][]EventLogEntry
}

func newR12MemEventSink() *r12MemEventSink {
	return &r12MemEventSink{streams: make(map[string][]EventLogEntry)}
}

func (m *r12MemEventSink) AppendEvent(_ context.Context, streamID, kind string, payload []byte) error {
	cp := append([]byte(nil), payload...)
	m.streams[streamID] = append(m.streams[streamID], EventLogEntry{
		StreamID:  streamID,
		Kind:      kind,
		Payload:   cp,
		Timestamp: time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC),
	})
	return nil
}

func (m *r12MemEventSink) ReadStream(_ context.Context, streamID string) ([]EventLogEntry, error) {
	return m.streams[streamID], nil
}

func BenchmarkR12_EventLogAppendAndLoadSteps(b *testing.B) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	sink := newR12MemEventSink()
	store := NewEventLogStepStore(sink, WithEventLogClock(func() time.Time { return now }))
	lease, err := store.AcquireLease(ctx, "tsk_r12", "peer-a", 30*time.Second)
	if err != nil {
		b.Fatal(err)
	}
	payload := json.RawMessage(`{"ok":true,"result":"step completed cleanly"}`)
	for s := uint64(1); s <= 64; s++ {
		if err := store.AppendStep(ctx, StepRecord{
			TaskID:         "tsk_r12",
			StepSeq:        s,
			EventKind:      EventStepCompleted,
			StepKind:       "tool",
			Status:         StepStatusDone,
			LeaseEpoch:     lease.Epoch,
			OwnerPeer:      "peer-a",
			IdempotencyKey: "idem-key",
			Payload:        payload,
			CreatedAt:      now,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		steps, err := store.LoadSteps(ctx, "tsk_r12")
		if err != nil || len(steps) != 64 {
			b.Fatalf("load failed: len=%d err=%v", len(steps), err)
		}
	}
}

func BenchmarkR12_EventLogLeaseCycle(b *testing.B) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink := newR12MemEventSink()
		store := NewEventLogStepStore(sink, WithEventLogClock(func() time.Time { return now }))
		lease, err := store.AcquireLease(ctx, "tsk_lease", "peer-a", 30*time.Second)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := store.RenewLease(ctx, lease, 30*time.Second); err != nil {
			b.Fatal(err)
		}
		if _, ok, err := store.CurrentLease(ctx, "tsk_lease"); err != nil || !ok {
			b.Fatal("current lease failed")
		}
	}
}
