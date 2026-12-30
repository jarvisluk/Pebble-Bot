package durable

import (
	"bot-hub/internal/eventlog"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestEventLog(t *testing.T, name string) *eventlog.Log {
	t.Helper()
	_, priv := tbVal2(ed25519.GenerateKey(rand.Reader))(t, "GenerateKey: %v")
	l := tbVal(eventlog.Open(filepath.Join(t.TempDir(), name+".db"), priv))(t, "eventlog.Open: %v")
	t.Cleanup(func() { _ = l.Close() })
	return l
}
func reconcilePair(t *testing.T, a, b *eventlog.Log) {
	t.Helper()
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		_, err := b.Reconcile(ctx, c2, a.PeerID())
		errCh <- err
	}()
	tbMustf(t, tbDrop1(a.Reconcile(ctx, c1, b.PeerID())), "a.Reconcile: %v")
	tbMustf(t, <-errCh, "b.Reconcile: %v")
}
func TestEventLogBackedStepStoreFailoverAndStaleLease(t *testing.T) {
	t.Parallel()
	ctx, logA, logB := context.Background(), newTestEventLog(t, "peer-a"), newTestEventLog(t, "peer-b")
	storeA, err := NewEventLogBackedStepStore(logA)
	tbMust(t, err)
	storeB, err := NewEventLogBackedStepStore(logB)
	tbMust(t, err)
	engA, engB := NewEngine(storeA, EngineOptions{OwnerPeer: "peer-a", LeaseTTL: 5 * time.Second, HeartbeatInterval: time.Second}), NewEngine(storeB, EngineOptions{OwnerPeer: "peer-b", LeaseTTL: 5 * time.Second, HeartbeatInterval: time.Second})
	tbMust(t, tbDrop1(engA.CreateTask(ctx, "task-failover-1", map[string]string{"goal": "deploy"})))
	tbMust(t, tbDrop1(engA.PlaceTask(ctx, "task-failover-1", PlacementMeta{Mode: "local_same_peer", BrainPeerID: "peer-a", HandsPeerID: "peer-a", Harness: "claude"})))
	var step1Count, step2Count atomic.Int32
	var staleLeaseA Lease
	runCtxA, cancelA := context.WithCancel(ctx)
	_, err = engA.RunTask(runCtxA, "task-failover-1", func(tctx context.Context, tc *TaskContext) (any, error) {
		staleLeaseA = tc.Lease()
		if _, err := tc.RunStep(tctx, 1, "side_effect", func(context.Context) (any, error) {
			step1Count.Add(1)
			return map[string]string{"artifact": "build-42"}, nil
		}); err != nil {
			return nil, err
		}
		cancelA()
		return nil, context.Canceled
	})
	tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled on simulated crash, got %v", err)
	tbLazyF(t, step1Count.Load() != 1, "expected step1Count == 1, got %d", func() []any { return []any{step1Count.Load()} })
	reconcilePair(t, logA, logB)
	snapB, err := engB.ResumeTask(ctx, "task-failover-1", func(tctx context.Context, tc *TaskContext) (any, error) {
		tbLazyErrF(t, tc.Lease().Epoch <= staleLeaseA.Epoch, "expected bumped lease epoch > %d, got %d", func() []any { return []any{staleLeaseA.Epoch, tc.Lease().Epoch} })
		res1, err := tc.RunStep(tctx, 1, "side_effect", func(context.Context) (any, error) {
			step1Count.Add(1)
			return map[string]string{"artifact": "should-not-rerun"}, nil
		})
		if err != nil {
			return nil, err
		}
		tbErrIf(t, !res1.Replayed, "expected step 1 to replay from cache")
		if _, err := tc.RunStep(tctx, 2, "finalize", func(context.Context) (any, error) {
			step2Count.Add(1)
			return map[string]string{"status": "shipped"}, nil
		}); err != nil {
			return nil, err
		}
		return map[string]string{"done": "yes"}, nil
	},
		WithForceTakeover(),
	)
	tbFailIf(t, err != nil, "engB.ResumeTask failed: %v", err)
	tbFailIf(t, snapB.State != StateCompleted, "expected StateCompleted, got %s", snapB.State)
	tbLazyF(t, step1Count.Load() != 1, "step 1 side effect must execute strictly once, got %d", func() []any { return []any{step1Count.Load()} })
	tbLazyF(t, step2Count.Load() != 1, "step 2 must execute once, got %d", func() []any { return []any{step2Count.Load()} })
	reconcilePair(t, logA, logB)
	if _, err := storeA.RenewLease(ctx, staleLeaseA, time.Second); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease renewing stale Peer A lease, got %v", err)
	}
	if _, err := engA.RunStep(WithLease(ctx, staleLeaseA), "task-failover-1", 3, "late_step", func(context.Context) (any, error) { return "bad", nil }); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease executing stale Peer A step, got %v", err)
	}
}
func TestMirroredEventLogStepStoreMirrorsToEventLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	primary, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable.db"))
	tbMust(t, err)
	defer primary.Close()
	evLog := newTestEventLog(t, "mirror")
	mirrored, err := NewMirroredEventLogStepStore(primary, evLog, "")
	tbMust(t, err)
	eng := NewEngine(mirrored, EngineOptions{OwnerPeer: "hub-1"})
	tbMust(t, tbDrop1(eng.CreateTask(ctx, "task-m1", "input")))
	snap, err := eng.RunTask(ctx, "task-m1", func(tctx context.Context, tc *TaskContext) (any, error) {
		_, err := tc.RunStep(tctx, 1, "turn", func(context.Context) (any, error) { return "ok", nil })
		return "done", err
	})
	tbFailIf(t, err != nil || snap.State != StateCompleted, "RunTask failed: snap=%+v err=%v", snap, err)
	events := tbVal(evLog.QueryStream(ctx, DefaultEventLogStreamPrefix+"task-m1", eventlog.HLC{}, 0))(t)
	tbFailIf(t, len(events) < 4, "expected mirrored durable events in eventlog, got %d", len(events))
	readBack := tbVal(NewEventLogBackedStepStore(evLog))(t)
	steps := tbVal(readBack.LoadSteps(ctx, "task-m1"))(t)
	replayed := tbVal(Replay("task-m1", steps))(t)
	tbFailIf(t, replayed.State != StateCompleted || len(replayed.CompletedSteps) != 1, "unexpected replayed mirrored snapshot: %+v", replayed)
}

func countLeaseEventsInLog(t *testing.T, evLog *eventlog.Log, taskID string) int {
	t.Helper()
	evs, err := evLog.QueryStream(context.Background(), DefaultEventLogStreamPrefix+taskID, eventlog.HLC{}, 0)
	tbFailIf(t, err != nil, "QueryStream(%s): %v", taskID, err)
	n := 0
	for _, ev := range evs {
		if ev.Kind == EventLogKindLease {
			n++
		}
	}
	return n
}

func TestRenewLeaseDoesNotBloatEventLogWhileTransitionsReplicate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var clkMu sync.Mutex
	curNow := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return curNow
	}
	advance := func(d time.Duration) {
		clkMu.Lock()
		curNow = curNow.Add(d)
		clkMu.Unlock()
	}

	primaryA, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable-a.db"), WithSQLiteClock(nowFn))
	tbMust(t, err)
	defer primaryA.Close()

	logA := newTestEventLog(t, "renew-peer-a")
	logB := newTestEventLog(t, "renew-peer-b")
	mirroredA, err := NewMirroredEventLogStepStore(primaryA, logA, "")
	tbMust(t, err)

	// 1. Acquire writes exactly 1 durable.lease event to eventlog.
	leaseA, err := mirroredA.AcquireLease(ctx, "tsk-hb", "peer-a", 30*time.Second)
	tbMust(t, err)
	if got := countLeaseEventsInLog(t, logA, "tsk-hb"); got != 1 {
		t.Fatalf("after AcquireLease: eventlog durable.lease count = %d, want 1", got)
	}

	// 2. Repeated RenewLease heartbeats update local durable_leases in-place
	// without appending ANY durable.lease events to eventlog.
	for i := 0; i < 20; i++ {
		advance(10 * time.Second)
		renewed, rErr := mirroredA.RenewLease(ctx, leaseA, 30*time.Second)
		tbFailIf(t, rErr != nil, "RenewLease #%d failed: %v", i, rErr)
		if !renewed.ExpiresAt.After(leaseA.ExpiresAt) {
			t.Fatalf("RenewLease #%d did not advance ExpiresAt: prev=%v next=%v", i, leaseA.ExpiresAt, renewed.ExpiresAt)
		}
		leaseA = renewed
	}
	if got := countLeaseEventsInLog(t, logA, "tsk-hb"); got != 1 {
		t.Fatalf("after 20 RenewLease heartbeats: eventlog durable.lease count = %d, want 1", got)
	}
	curLocal, ok, err := primaryA.CurrentLease(ctx, "tsk-hb")
	tbFailIf(t, err != nil || !ok || !curLocal.ExpiresAt.Equal(leaseA.ExpiresAt), "local durable_leases did not persist renewed ExpiresAt: cur=%+v want=%v err=%v", curLocal, leaseA.ExpiresAt, err)

	// 3. Reconcile to Peer B, perform ForceAcquireLease (Epoch bump / takeover)
	// and ReleaseLease, and verify all true state transitions replicate & fence.
	reconcilePair(t, logA, logB)
	storeB, err := NewEventLogBackedStepStore(logB, WithEventLogClock(nowFn))
	tbMust(t, err)

	leaseB, err := storeB.ForceAcquireLease(ctx, "tsk-hb", "peer-b", 30*time.Second)
	tbFailIf(t, err != nil || leaseB.Epoch != 2, "ForceAcquireLease on Peer B: lease=%+v err=%v", leaseB, err)

	// RenewLease on EventLogStepStore directly also keeps lease alive past TTL
	// without writing new durable.lease events to logB.
	beforeRenewB := countLeaseEventsInLog(t, logB, "tsk-hb")
	for i := 0; i < 5; i++ {
		advance(10 * time.Second)
		var rErr error
		leaseB, rErr = storeB.RenewLease(ctx, leaseB, 30*time.Second)
		tbFailIf(t, rErr != nil, "storeB.RenewLease #%d failed: %v", i, rErr)
	}
	if afterRenewB := countLeaseEventsInLog(t, logB, "tsk-hb"); afterRenewB != beforeRenewB {
		t.Fatalf("EventLogStepStore.RenewLease bloated logB: before=%d after=%d", beforeRenewB, afterRenewB)
	}
	if curB, ok, err := storeB.CurrentLease(ctx, "tsk-hb"); err != nil || !ok || !curB.ExpiresAt.Equal(leaseB.ExpiresAt) {
		t.Fatalf("storeB.CurrentLease missing renewed ExpiresAt: cur=%+v want=%v err=%v", curB, leaseB.ExpiresAt, err)
	}

	// Reconcile epoch 2 takeover back to Peer A: Peer A's EventLogStepStore must
	// immediately fence stale epoch 1 RenewLease with ErrStaleLease.
	reconcilePair(t, logB, logA)
	viewA, err := NewEventLogBackedStepStore(logA, WithEventLogClock(nowFn))
	tbMust(t, err)
	if _, rErr := viewA.RenewLease(ctx, leaseA, 30*time.Second); !errors.Is(rErr, ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease for stale epoch 1 after Peer B takeover, got %v", rErr)
	}

	// ReleaseLease writes a durable transition event and replicates cleanly.
	tbMust(t, storeB.ReleaseLease(ctx, leaseB))
	reconcilePair(t, logB, logA)
	finalLeaseA, ok, err := viewA.CurrentLease(ctx, "tsk-hb")
	tbFailIf(t, err != nil || !ok || finalLeaseA.Epoch != 2 || finalLeaseA.Active, "expected replicated released epoch 2 lease on Peer A, got %+v ok=%v err=%v", finalLeaseA, ok, err)

	// Concurrent renewals on MirroredStepLog under -race must never write to eventlog.
	leaseConc, err := mirroredA.AcquireLease(ctx, "tsk-conc", "peer-a", time.Minute)
	tbMust(t, err)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_, _ = mirroredA.RenewLease(ctx, leaseConc, time.Minute)
			}
		}()
	}
	wg.Wait()
	if got := countLeaseEventsInLog(t, logA, "tsk-conc"); got != 1 {
		t.Fatalf("concurrent RenewLease bloated eventlog: got %d durable.lease events, want 1", got)
	}
}
