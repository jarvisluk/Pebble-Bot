package state

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStoreTelemetryMaintenanceGroupCommitAndBusySlow(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	var diagEvents atomic.Int32
	store.SetStorageDiagHook(func(level, event, msg string, fields map[string]string) {
		if level != "" && event != "" && msg != "" {
			diagEvents.Add(1)
		}
	})

	// Concurrent group-commit writes.
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				_, _ = store.AppendBotTaskEvent("tsk_test", "bot1", "progress", map[string]any{"i": i, "g": idx})
			}
		}(g)
	}
	wg.Wait()

	// Exercise SQLITE_BUSY and slow-write observation helpers directly.
	store.observeSQLiteOp("test_busy_write", true, time.Now().Add(-250*time.Millisecond), errors.New("SQLITE_BUSY: database is locked"))
	store.observeSQLiteOp("test_slow_query", false, time.Now().Add(-260*time.Millisecond), nil)

	// Run storage maintenance and verify report is retained on TelemetrySnapshot.
	rep, err := store.RunStorageMaintenance(context.Background(), StorageMaintenanceOptions{})
	if err != nil {
		t.Fatalf("RunStorageMaintenance: %v", err)
	}

	snap := store.TelemetrySnapshot()
	if snap.BusyErrors != 1 {
		t.Fatalf("BusyErrors = %d, want 1", snap.BusyErrors)
	}
	if snap.SlowWrites < 1 || snap.SlowQueries < 1 {
		t.Fatalf("expected SlowWrites>=1 and SlowQueries>=1, got %+v", snap)
	}
	if snap.TaskEventGroupCommit.Items != 60 || snap.TaskEventGroupCommit.Batches == 0 {
		t.Fatalf("unexpected TaskEventGroupCommit stats: %+v", snap.TaskEventGroupCommit)
	}
	if snap.Maintenance.RunCount != 1 || snap.Maintenance.LastRunAt == "" {
		t.Fatalf("expected Maintenance report retained, got %+v (rep=%+v)", snap.Maintenance, rep)
	}
	if diagEvents.Load() == 0 {
		t.Fatalf("expected StorageDiagHook to be invoked on busy/slow ops")
	}
}
