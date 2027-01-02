package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPerf20270101e_SQLitePragmas(t *testing.T) {
	store, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	var busyTimeout, syncMode, tempStore, foreignKeys, cacheSize, walAutoCheckpoint int
	var journalMode string
	if err := store.conn.QueryRowContext(context.Background(), `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if err := store.conn.QueryRowContext(context.Background(), `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if err := store.conn.QueryRowContext(context.Background(), `PRAGMA synchronous`).Scan(&syncMode); err != nil {
		t.Fatalf("PRAGMA synchronous: %v", err)
	}
	if err := store.conn.QueryRowContext(context.Background(), `PRAGMA temp_store`).Scan(&tempStore); err != nil {
		t.Fatalf("PRAGMA temp_store: %v", err)
	}
	if err := store.conn.QueryRowContext(context.Background(), `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if err := store.conn.QueryRowContext(context.Background(), `PRAGMA cache_size`).Scan(&cacheSize); err != nil {
		t.Fatalf("PRAGMA cache_size: %v", err)
	}
	if err := store.conn.QueryRowContext(context.Background(), `PRAGMA wal_autocheckpoint`).Scan(&walAutoCheckpoint); err != nil {
		t.Fatalf("PRAGMA wal_autocheckpoint: %v", err)
	}

	if busyTimeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busyTimeout)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}
	if syncMode != 1 {
		t.Errorf("synchronous = %d, want 1 (NORMAL)", syncMode)
	}
	if tempStore != 2 {
		t.Errorf("temp_store = %d, want 2 (MEMORY)", tempStore)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1 (ON)", foreignKeys)
	}
	if cacheSize != -8000 {
		t.Errorf("cache_size = %d, want -8000", cacheSize)
	}
	if walAutoCheckpoint != 2000 {
		t.Errorf("wal_autocheckpoint = %d, want 2000", walAutoCheckpoint)
	}
}

func BenchmarkPerf20270101e_AppendStep_Disk(b *testing.B) {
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
	payload := json.RawMessage(`{"ok":true,"tool":"exec","stdout":"hello world"}`)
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

func BenchmarkPerf20270101e_AcquireRenewRelease_Disk(b *testing.B) {
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tid := fmt.Sprintf("lease-%d", i%32)
		l, err := store.AcquireLease(ctx, tid, "peer-a", time.Minute)
		if err != nil {
			b.Fatal(err)
		}
		l, err = store.RenewLease(ctx, l, 2*time.Minute)
		if err != nil {
			b.Fatal(err)
		}
		if err := store.ReleaseLease(ctx, l); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20270101e_ListTaskIDs_ColdCache(b *testing.B) {
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	for i := 0; i < 64; i++ {
		tid := fmt.Sprintf("task-%03d", i)
		l, err := store.AcquireLease(ctx, tid, "peer-a", time.Hour)
		if err != nil {
			b.Fatal(err)
		}
		if err := store.AppendStep(ctx, StepRecord{
			TaskID: tid, StepSeq: 1, EventKind: EventStepCompleted,
			StepKind: "tool", Status: StepStatusDone, LeaseEpoch: l.Epoch, OwnerPeer: l.OwnerPeer,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.cacheMu.Lock()
		store.taskIDsValid = false
		store.taskIDsCache = nil
		store.cacheMu.Unlock()
		ids, err := store.ListTaskIDs(ctx)
		if err != nil || len(ids) != 64 {
			b.Fatalf("ListTaskIDs: len=%d err=%v", len(ids), err)
		}
	}
}

func BenchmarkPerf20270101e_LoadSteps_ColdCache(b *testing.B) {
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	taskID, _ := seedR21DurableSteps(b, store, 8, 32)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.cacheMu.Lock()
		delete(store.stepsCache, taskID)
		store.cacheMu.Unlock()
		steps, err := store.LoadSteps(ctx, taskID)
		if err != nil || len(steps) != 32 {
			b.Fatalf("LoadSteps: len=%d err=%v", len(steps), err)
		}
	}
}

func BenchmarkPerf20270101e_LoadCompletedStep_ColdCache(b *testing.B) {
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	taskID, _ := seedR21DurableSteps(b, store, 8, 32)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		seq := uint64(i%32 + 1)
		store.cacheMu.Lock()
		delete(store.completedCache, taskID)
		store.cacheMu.Unlock()
		_, ok, err := store.LoadCompletedStep(ctx, taskID, seq)
		if err != nil || !ok {
			b.Fatalf("LoadCompletedStep: ok=%v err=%v", ok, err)
		}
	}
}
