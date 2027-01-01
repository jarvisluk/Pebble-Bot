package durable

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestPerf20270102c_CacheHitNotBlockedByDBMu(t *testing.T) {
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	if err := store.AppendStep(ctx, StepRecord{
		TaskID:    "hot-task",
		StepSeq:   1,
		EventKind: EventStepCompleted,
		StepKind:  "work",
		Status:    StepStatusDone,
		Payload:   json.RawMessage(`{"v":1}`),
	}); err != nil {
		t.Fatal(err)
	}
	// Warm all caches.
	if _, err := store.LoadSteps(ctx, "hot-task"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.LoadCompletedStep(ctx, "hot-task", 1); err != nil || !ok {
		t.Fatalf("warm LoadCompletedStep: ok=%v err=%v", ok, err)
	}
	if _, err := store.ListTaskIDs(ctx); err != nil {
		t.Fatal(err)
	}

	// Simulate an in-flight write transaction / SQLITE_BUSY backoff holding dbMu.
	store.dbMu.Lock()
	defer store.dbMu.Unlock()

	done := make(chan error, 1)
	go func() {
		steps, err := store.LoadSteps(ctx, "hot-task")
		if err != nil || len(steps) != 1 {
			done <- fmt.Errorf("LoadSteps: len=%d err=%v", len(steps), err)
			return
		}
		ro, err := store.LoadStepsReadOnly(ctx, "hot-task")
		if err != nil || len(ro) != 1 {
			done <- fmt.Errorf("LoadStepsReadOnly: len=%d err=%v", len(ro), err)
			return
		}
		res, ok, err := store.LoadCompletedStep(ctx, "hot-task", 1)
		if err != nil || !ok || string(res.Output) != `{"v":1}` {
			done <- fmt.Errorf("LoadCompletedStep: ok=%v err=%v out=%s", ok, err, string(res.Output))
			return
		}
		ids, err := store.ListTaskIDs(ctx)
		if err != nil || len(ids) != 1 || ids[0] != "hot-task" {
			done <- fmt.Errorf("ListTaskIDs: ids=%v err=%v", ids, err)
			return
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("cache hit read failed while dbMu held: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("cache hit reads blocked by dbMu")
	}
}

func TestPerf20270102c_ConcurrentReadWriteNoDeadlock(t *testing.T) {
	store, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	lease, err := store.AcquireLease(ctx, "rw-task", "peer-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "rw-task", StepSeq: 1, EventKind: EventStepCompleted,
		StepKind: "work", Status: StepStatusDone, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer,
		Payload: json.RawMessage(`{"seed":true}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSteps(ctx, "rw-task"); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	// Writer goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 2; i <= 40; i++ {
			if err := store.AppendStep(ctx, StepRecord{
				TaskID: "rw-task", StepSeq: uint64(i), EventKind: EventStepCompleted,
				StepKind: "work", Status: StepStatusDone, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer,
				Payload: json.RawMessage(fmt.Sprintf(`{"i":%d}`, i)),
			}); err != nil {
				errCh <- fmt.Errorf("AppendStep(%d): %w", i, err)
				return
			}
		}
	}()
	// Reader goroutines.
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 80; i++ {
				steps, err := store.LoadSteps(ctx, "rw-task")
				if err != nil || len(steps) == 0 {
					errCh <- fmt.Errorf("LoadSteps: len=%d err=%v", len(steps), err)
					return
				}
				if _, _, err := store.LoadCompletedStep(ctx, "rw-task", 1); err != nil {
					errCh <- fmt.Errorf("LoadCompletedStep: %w", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestPerf20270102c_LRU512EvictionAndDeepCopy(t *testing.T) {
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	for i := 0; i < defaultMaxCachedTasks; i++ {
		tid := fmt.Sprintf("t-%04d", i)
		if err := store.AppendStep(ctx, StepRecord{
			TaskID: tid, StepSeq: 1, EventKind: EventStepCompleted,
			StepKind: "work", Status: StepStatusDone,
			Payload: json.RawMessage(fmt.Sprintf(`{"i":%d}`, i)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.LoadSteps(ctx, tid); err != nil {
			t.Fatal(err)
		}
	}

	// Touch oldest (t-0000), making t-0001 the new LRU victim.
	got, err := store.LoadSteps(ctx, "t-0000")
	if err != nil || len(got) != 1 {
		t.Fatalf("LoadSteps(t-0000): len=%d err=%v", len(got), err)
	}
	// Mutate returned payload and verify cached copy is isolated.
	orig := got[0].Payload[0]
	got[0].Payload[0] = 'X'
	gotAgain, err := store.LoadSteps(ctx, "t-0000")
	if err != nil || gotAgain[0].Payload[0] != orig {
		t.Fatalf("deep copy isolation violated: got=%q want=%q", gotAgain[0].Payload[0], orig)
	}

	// Insert 513th task; must evict t-0001 while keeping t-0000 and t-0512.
	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "t-0512", StepSeq: 1, EventKind: EventStepCompleted,
		StepKind: "work", Status: StepStatusDone,
		Payload: json.RawMessage(`{"i":512}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSteps(ctx, "t-0512"); err != nil {
		t.Fatal(err)
	}

	store.cacheMu.Lock()
	cacheLen := len(store.stepsCache)
	orderLen := len(store.stepsCacheOrder.index)
	_, has0 := store.stepsCache["t-0000"]
	_, has1 := store.stepsCache["t-0001"]
	_, has512 := store.stepsCache["t-0512"]
	store.cacheMu.Unlock()

	if cacheLen != defaultMaxCachedTasks || orderLen != defaultMaxCachedTasks {
		t.Fatalf("cache size mismatch: cache=%d order=%d want=%d", cacheLen, orderLen, defaultMaxCachedTasks)
	}
	if !has0 || has1 || !has512 {
		t.Fatalf("unexpected LRU state: has0=%v has1=%v has512=%v", has0, has1, has512)
	}
}

func TestPerf20270102c_BusyRetriesCounter(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "busy.db")
	store, err := OpenSQLiteStepStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if got := store.BusyRetries(); got != 0 {
		t.Fatalf("initial BusyRetries = %d, want 0", got)
	}

	// Lower SQLite's internal busy_timeout so beginImmediateLocked observes SQLITE_BUSY quickly.
	ctx := context.Background()
	store.dbMu.Lock()
	if _, err := store.conn.ExecContext(ctx, `PRAGMA busy_timeout = 1`); err != nil {
		store.dbMu.Unlock()
		t.Fatal(err)
	}
	store.dbMu.Unlock()

	// Open a second connection and hold a write transaction briefly.
	dsn, err := buildSQLiteDSN(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	otherDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = otherDB.Close() }()
	otherConn, err := otherDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = otherConn.Close() }()

	if _, err := otherConn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("otherConn BEGIN IMMEDIATE: %v", err)
	}
	// Release after 35ms so the first attempts hit SQLITE_BUSY and a retry succeeds.
	go func() {
		time.Sleep(35 * time.Millisecond) // archcheck:allow intentional SQLITE_BUSY contention window
		_, _ = otherConn.ExecContext(context.Background(), "COMMIT")
	}()

	if err := store.AppendStep(ctx, StepRecord{
		TaskID: "busy-task", StepSeq: 1, EventKind: EventStepCompleted,
		StepKind: "work", Status: StepStatusDone,
	}); err != nil {
		t.Fatalf("AppendStep should succeed after retry: %v", err)
	}
	if retries := store.BusyRetries(); retries == 0 {
		t.Fatalf("expected BusyRetries() > 0 after SQLITE_BUSY contention, got %d", retries)
	}
}
