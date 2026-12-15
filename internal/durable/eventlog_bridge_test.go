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
