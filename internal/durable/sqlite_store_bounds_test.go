package durable

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteStepStoreBoundedCacheEviction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := OpenSQLiteStepStore(":memory:", WithSQLiteCacheLimits(2, 3))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Seed 4 tasks with 1 completed step each.
	for i := 1; i <= 4; i++ {
		tid := fmt.Sprintf("tsk-%d", i)
		if err := st.AppendStep(ctx, StepRecord{
			TaskID:    tid,
			StepSeq:   1,
			EventKind: EventStepCompleted,
			StepKind:  "work",
			Status:    StepStatusDone,
			Payload:   []byte(fmt.Sprintf(`{"i":%d}`, i)),
		}); err != nil {
			t.Fatalf("AppendStep(%s): %v", tid, err)
		}
	}

	// Load steps for tsk-1, tsk-2 -> both cached.
	for _, tid := range []string{"tsk-1", "tsk-2"} {
		if _, err := st.LoadSteps(ctx, tid); err != nil {
			t.Fatalf("LoadSteps(%s): %v", tid, err)
		}
	}
	// Touch tsk-1 so tsk-2 becomes LRU.
	if _, err := st.LoadStepsReadOnly(ctx, "tsk-1"); err != nil {
		t.Fatalf("LoadStepsReadOnly(tsk-1): %v", err)
	}
	// Loading tsk-3 must evict tsk-2 and keep tsk-1, tsk-3.
	if _, err := st.LoadSteps(ctx, "tsk-3"); err != nil {
		t.Fatalf("LoadSteps(tsk-3): %v", err)
	}

	st.cacheMu.Lock()
	stepsLen := len(st.stepsCache)
	_, has1 := st.stepsCache["tsk-1"]
	_, has2 := st.stepsCache["tsk-2"]
	_, has3 := st.stepsCache["tsk-3"]
	st.cacheMu.Unlock()
	if stepsLen != 2 {
		t.Fatalf("stepsCache len = %d, want 2", stepsLen)
	}
	if !has1 || has2 || !has3 {
		t.Fatalf("unexpected stepsCache LRU contents: has1=%v has2=%v has3=%v", has1, has2, has3)
	}

	// Completed step cache must also evict LRU beyond maxCachedTasks=2.
	for _, tid := range []string{"tsk-1", "tsk-2"} {
		if _, ok, err := st.LoadCompletedStep(ctx, tid, 1); err != nil || !ok {
			t.Fatalf("LoadCompletedStep(%s): ok=%v err=%v", tid, ok, err)
		}
	}
	if _, ok, err := st.LoadCompletedStep(ctx, "tsk-1", 1); err != nil || !ok {
		t.Fatalf("LoadCompletedStep touch tsk-1: ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.LoadCompletedStep(ctx, "tsk-3", 1); err != nil || !ok {
		t.Fatalf("LoadCompletedStep(tsk-3): ok=%v err=%v", ok, err)
	}

	st.cacheMu.Lock()
	compLen := len(st.completedCache)
	_, ch1 := st.completedCache["tsk-1"]
	_, ch2 := st.completedCache["tsk-2"]
	_, ch3 := st.completedCache["tsk-3"]
	st.cacheMu.Unlock()
	if compLen != 2 {
		t.Fatalf("completedCache len = %d, want 2", compLen)
	}
	if !ch1 || ch2 || !ch3 {
		t.Fatalf("unexpected completedCache LRU contents: ch1=%v ch2=%v ch3=%v", ch1, ch2, ch3)
	}

	// ListTaskIDs returns all 4 tasks from DB, but does not retain > maxTaskIDsCache (3).
	ids, err := st.ListTaskIDs(ctx)
	if err != nil {
		t.Fatalf("ListTaskIDs: %v", err)
	}
	if len(ids) != 4 {
		t.Fatalf("ListTaskIDs len = %d, want 4", len(ids))
	}
	st.cacheMu.Lock()
	valid := st.taskIDsValid
	knownLen := len(st.knownTaskIDs)
	cacheLen := len(st.taskIDsCache)
	st.cacheMu.Unlock()
	if valid || knownLen != 0 || cacheLen != 0 {
		t.Fatalf("expected taskIDsCache unpopulated above limit, got valid=%v knownLen=%d cacheLen=%d", valid, knownLen, cacheLen)
	}
}

func TestSQLiteStepStorePruneTerminalRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	dbPath := filepath.Join(t.TempDir(), "durable.db")
	st, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	oldTS := now.Add(-40 * 24 * time.Hour)
	recentTS := now.Add(-2 * 24 * time.Hour)

	insertStep := func(taskID string, kind EventKind, state TaskState, ts time.Time) {
		t.Helper()
		if err := st.AppendStep(ctx, StepRecord{
			TaskID:    taskID,
			EventKind: kind,
			State:     state,
			CreatedAt: ts,
		}); err != nil {
			t.Fatalf("AppendStep(%s, %s): %v", taskID, state, err)
		}
	}

	// Old terminal tasks (must be pruned).
	insertStep("old-done", EventTaskCreated, StateQueued, oldTS)
	insertStep("old-done", EventTaskStateChanged, StateCompleted, oldTS)
	insertStep("old-failed", EventTaskStateChanged, StateFailed, oldTS)
	insertStep("old-cancelled", EventTaskStateChanged, StateCancelled, oldTS)

	// Old non-terminal task (must be preserved).
	insertStep("old-running", EventTaskStateChanged, StateRunning, oldTS)

	// Recent terminal task (must be preserved).
	insertStep("recent-done", EventTaskStateChanged, StateCompleted, recentTS)

	// Insert an old inactive lease for old-done and an old expired orphan lease.
	oldStr := formatTimeUTC(oldTS)
	if _, err := st.conn.ExecContext(ctx, `
		INSERT INTO durable_leases (task_id, owner_peer, epoch, active, acquired_at, expires_at, updated_at)
		VALUES ('old-done', 'p1', 1, 0, ?, ?, ?), ('orphan-expired', 'p1', 1, 1, ?, ?, ?)
	`, oldStr, oldStr, oldStr, oldStr, oldStr, oldStr); err != nil {
		t.Fatalf("seed leases: %v", err)
	}

	// Warm caches for old-done.
	if _, err := st.LoadSteps(ctx, "old-done"); err != nil {
		t.Fatalf("LoadSteps(old-done): %v", err)
	}
	if _, _, err := st.LoadCompletedStep(ctx, "old-done", 1); err != nil {
		t.Fatalf("LoadCompletedStep(old-done): %v", err)
	}
	if _, err := st.ListTaskIDs(ctx); err != nil {
		t.Fatalf("ListTaskIDs: %v", err)
	}

	cutoff := now.Add(-30 * 24 * time.Hour)
	// First batch with limit=1 prunes old-done (2 steps + 1 lease) and orphan-expired lease (1 lease).
	deleted1, err := st.PruneTerminalRecords(ctx, cutoff, 1)
	if err != nil {
		t.Fatalf("PruneTerminalRecords batch 1: %v", err)
	}
	if deleted1 == 0 {
		t.Fatalf("expected deleted rows > 0 in batch 1")
	}

	// Caches for old-done must be invalidated.
	st.cacheMu.Lock()
	_, inSteps := st.stepsCache["old-done"]
	_, inComp := st.completedCache["old-done"]
	taskIDsValid := st.taskIDsValid
	st.cacheMu.Unlock()
	if inSteps || inComp || taskIDsValid {
		t.Fatalf("expected old-done caches invalidated, got inSteps=%v inComp=%v taskIDsValid=%v", inSteps, inComp, taskIDsValid)
	}

	// Second batch prunes remaining old terminal tasks (old-failed, old-cancelled).
	if _, err := st.PruneTerminalRecords(ctx, cutoff, 10); err != nil {
		t.Fatalf("PruneTerminalRecords batch 2: %v", err)
	}

	ids, err := st.ListTaskIDs(ctx)
	if err != nil {
		t.Fatalf("ListTaskIDs after prune: %v", err)
	}
	want := map[string]bool{"old-running": true, "recent-done": true}
	if len(ids) != len(want) {
		t.Fatalf("remaining tasks = %v, want %v", ids, want)
	}
	for _, id := range ids {
		if !want[id] {
			t.Fatalf("unexpected remaining task %q (got %v)", id, ids)
		}
	}

	var leaseCount int
	if err := st.conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM durable_leases`).Scan(&leaseCount); err != nil {
		t.Fatalf("count durable_leases: %v", err)
	}
	if leaseCount != 0 {
		t.Fatalf("expected 0 remaining expired/inactive leases, got %d", leaseCount)
	}
}
