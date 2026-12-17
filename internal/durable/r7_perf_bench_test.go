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

type benchMemEventLogSink struct {
	mu      sync.Mutex
	streams map[string][]EventLogEntry
}

func newBenchMemEventLogSink() *benchMemEventLogSink {
	return &benchMemEventLogSink{streams: make(map[string][]EventLogEntry)}
}

func (s *benchMemEventLogSink) AppendEvent(_ context.Context, streamID, kind string, payload []byte) error {
	s.mu.Lock()
	cp := append([]byte(nil), payload...)
	s.streams[streamID] = append(s.streams[streamID], EventLogEntry{
		StreamID:  streamID,
		Kind:      kind,
		Payload:   cp,
		Timestamp: time.Now().UTC(),
	})
	s.mu.Unlock()
	return nil
}

func (s *benchMemEventLogSink) ReadStream(_ context.Context, streamID string) ([]EventLogEntry, error) {
	s.mu.Lock()
	entries := s.streams[streamID]
	out := make([]EventLogEntry, len(entries))
	copy(out, entries)
	s.mu.Unlock()
	return out, nil
}

func BenchmarkR7EventLogAppendStep_100Steps(b *testing.B) {
	ctx := context.Background()
	payload := json.RawMessage(`{"ok":true}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink := newBenchMemEventLogSink()
		store := NewEventLogStepStore(sink)
		taskID := fmt.Sprintf("task-%d", i)
		lease, err := store.AcquireLease(ctx, taskID, "peer-a", time.Minute)
		if err != nil {
			b.Fatal(err)
		}
		for s := uint64(1); s <= 100; s++ {
			if s%10 == 0 {
				if lease, err = store.RenewLease(ctx, lease, time.Minute); err != nil {
					b.Fatal(err)
				}
			}
			if err := store.AppendStep(ctx, StepRecord{
				TaskID:     taskID,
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
	}
}

func BenchmarkR7SQLiteAppendStep(b *testing.B) {
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	lease, err := store.AcquireLease(ctx, "task-bench", "peer-a", time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	payload := json.RawMessage(`{"ok":true}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := store.AppendStep(ctx, StepRecord{
			TaskID:     "task-bench",
			StepSeq:    uint64(i + 1),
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
}

func BenchmarkR7SQLiteRenewLease(b *testing.B) {
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	lease, err := store.AcquireLease(ctx, "task-renew", "peer-a", time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lease, err = store.RenewLease(ctx, lease, time.Hour)
		if err != nil {
			b.Fatal(err)
		}
	}
}
