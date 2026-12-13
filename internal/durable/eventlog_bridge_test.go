package durable

import (
	"bot-hub/internal/eventlog"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func newTestEventLog(t *testing.T, name string) *eventlog.Log {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	l, err := eventlog.Open(filepath.Join(t.TempDir(), name+".db"), priv)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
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
	if _, err := a.Reconcile(ctx, c1, b.PeerID()); err != nil {
		t.Fatalf("a.Reconcile: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("b.Reconcile: %v", err)
	}
}

func TestEventLogBackedStepStoreFailoverAndStaleLease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	logA := newTestEventLog(t, "peer-a")
	logB := newTestEventLog(t, "peer-b")

	storeA, err := NewEventLogBackedStepStore(logA)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := NewEventLogBackedStepStore(logB)
	if err != nil {
		t.Fatal(err)
	}

	engA := NewEngine(storeA, EngineOptions{
		OwnerPeer:         "peer-a",
		LeaseTTL:          5 * time.Second,
		HeartbeatInterval: time.Second,
	})
	engB := NewEngine(storeB, EngineOptions{
		OwnerPeer:         "peer-b",
		LeaseTTL:          5 * time.Second,
		HeartbeatInterval: time.Second,
	})

	if _, err := engA.CreateTask(ctx, "task-failover-1", map[string]string{"goal": "deploy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := engA.PlaceTask(ctx, "task-failover-1", PlacementMeta{
		Mode:        "local_same_peer",
		BrainPeerID: "peer-a",
		HandsPeerID: "peer-a",
		Harness:     "claude",
	}); err != nil {
		t.Fatal(err)
	}

	var step1Count atomic.Int32
	var step2Count atomic.Int32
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
		// Simulate crash right after Step 1.
		cancelA()
		return nil, context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on simulated crash, got %v", err)
	}
	if step1Count.Load() != 1 {
		t.Fatalf("expected step1Count == 1, got %d", step1Count.Load())
	}

	// Replicate Peer A -> Peer B via Negentropy.
	reconcilePair(t, logA, logB)

	// Failover: resume on Peer B with bumped LeaseEpoch.
	snapB, err := engB.ResumeTask(ctx, "task-failover-1", func(tctx context.Context, tc *TaskContext) (any, error) {
		if tc.Lease().Epoch <= staleLeaseA.Epoch {
			t.Errorf("expected bumped lease epoch > %d, got %d", staleLeaseA.Epoch, tc.Lease().Epoch)
		}
		res1, err := tc.RunStep(tctx, 1, "side_effect", func(context.Context) (any, error) {
			step1Count.Add(1)
			return map[string]string{"artifact": "should-not-rerun"}, nil
		})
		if err != nil {
			return nil, err
		}
		if !res1.Replayed {
			t.Errorf("expected step 1 to replay from cache")
		}
		if _, err := tc.RunStep(tctx, 2, "finalize", func(context.Context) (any, error) {
			step2Count.Add(1)
			return map[string]string{"status": "shipped"}, nil
		}); err != nil {
			return nil, err
		}
		return map[string]string{"done": "yes"}, nil
	}, WithForceTakeover())
	if err != nil {
		t.Fatalf("engB.ResumeTask failed: %v", err)
	}
	if snapB.State != StateCompleted {
		t.Fatalf("expected StateCompleted, got %s", snapB.State)
	}
	if step1Count.Load() != 1 {
		t.Fatalf("step 1 side effect must execute strictly once, got %d", step1Count.Load())
	}
	if step2Count.Load() != 1 {
		t.Fatalf("step 2 must execute once, got %d", step2Count.Load())
	}

	// Replicate Peer B's bumped lease & completion back to Peer A.
	reconcilePair(t, logA, logB)

	// Stale Peer A write with old LeaseEpoch must fail with ErrStaleLease.
	if _, err := storeA.RenewLease(ctx, staleLeaseA, time.Second); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease renewing stale Peer A lease, got %v", err)
	}
	if _, err := engA.RunStep(WithLease(ctx, staleLeaseA), "task-failover-1", 3, "late_step", func(context.Context) (any, error) {
		return "bad", nil
	}); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease executing stale Peer A step, got %v", err)
	}
}

func TestMirroredEventLogStepStoreMirrorsToEventLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	primary, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer primary.Close()

	evLog := newTestEventLog(t, "mirror")
	mirrored, err := NewMirroredEventLogStepStore(primary, evLog, "")
	if err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(mirrored, EngineOptions{OwnerPeer: "hub-1"})
	if _, err := eng.CreateTask(ctx, "task-m1", "input"); err != nil {
		t.Fatal(err)
	}
	snap, err := eng.RunTask(ctx, "task-m1", func(tctx context.Context, tc *TaskContext) (any, error) {
		_, err := tc.RunStep(tctx, 1, "turn", func(context.Context) (any, error) {
			return "ok", nil
		})
		return "done", err
	})
	if err != nil || snap.State != StateCompleted {
		t.Fatalf("RunTask failed: snap=%+v err=%v", snap, err)
	}

	// Verify steps + leases were mirrored into the eventlog stream.
	events, err := evLog.QueryStream(ctx, DefaultEventLogStreamPrefix+"task-m1", eventlog.HLC{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 4 {
		t.Fatalf("expected mirrored durable events in eventlog, got %d", len(events))
	}

	// Reconstruct snapshot purely from eventlog via EventLogBackedStepStore.
	readBack, err := NewEventLogBackedStepStore(evLog)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := readBack.LoadSteps(ctx, "task-m1")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := Replay("task-m1", steps)
	if err != nil {
		t.Fatal(err)
	}
	if replayed.State != StateCompleted || len(replayed.CompletedSteps) != 1 {
		t.Fatalf("unexpected replayed mirrored snapshot: %+v", replayed)
	}
}
