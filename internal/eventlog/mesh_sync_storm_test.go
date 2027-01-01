package eventlog

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestMeshSyncErrBackoffAndResetOnSuccess(t *testing.T) {
	t.Parallel()
	_, _, syncA, nodeB, _, _ := newTestMeshPair(t, nil)
	peerB := nodeB.PeerID()

	now := time.Now()
	var nowMu sync.Mutex
	syncA.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}

	// 1st error sets jittered backoff around meshSyncErrBaseBackoff (2s).
	syncA.recordSyncOutcome(peerB, ReconcileStats{}, errors.New("boom-1"))
	syncA.syncFlightsMu.Lock()
	backed1, rem1 := syncA.checkErrBackoffLocked(peerB, now)
	errs1 := syncA.errBackoffs[peerB].consecutiveErrs
	syncA.syncFlightsMu.Unlock()
	if !backed1 || errs1 != 1 {
		t.Fatalf("expected backoff after 1st error, backed=%v errs=%d", backed1, errs1)
	}
	if rem1 < meshSyncErrBaseBackoff*3/4 || rem1 > meshSyncErrBaseBackoff*5/4 {
		t.Fatalf("unexpected 1st backoff duration %s (base=%s)", rem1, meshSyncErrBaseBackoff)
	}

	// Calling SyncEventLog during backoff window must fast-fail with ErrSyncBackedOff.
	if _, err := syncA.SyncEventLog(context.Background(), peerB); !errors.Is(err, ErrSyncBackedOff) {
		t.Fatalf("expected ErrSyncBackedOff during error backoff window, got %v", err)
	}

	// 2nd error escalates backoff exponentially (around 4s).
	syncA.recordSyncOutcome(peerB, ReconcileStats{}, errors.New("boom-2"))
	syncA.syncFlightsMu.Lock()
	backed2, rem2 := syncA.checkErrBackoffLocked(peerB, now)
	errs2 := syncA.errBackoffs[peerB].consecutiveErrs
	syncA.syncFlightsMu.Unlock()
	if !backed2 || errs2 != 2 {
		t.Fatalf("expected escalated backoff after 2nd error, backed=%v errs=%d", backed2, errs2)
	}
	if rem2 < 2*meshSyncErrBaseBackoff*3/4 || rem2 > 2*meshSyncErrBaseBackoff*5/4 {
		t.Fatalf("unexpected 2nd backoff duration %s (want ~%s)", rem2, 2*meshSyncErrBaseBackoff)
	}

	// Many consecutive errors must cap at meshSyncErrMaxBackoff.
	for i := 0; i < 10; i++ {
		syncA.recordSyncOutcome(peerB, ReconcileStats{}, errors.New("boom-cap"))
	}
	syncA.syncFlightsMu.Lock()
	_, remCap := syncA.checkErrBackoffLocked(peerB, now)
	syncA.syncFlightsMu.Unlock()
	if remCap > meshSyncErrMaxBackoff {
		t.Fatalf("backoff %s exceeded max %s", remCap, meshSyncErrMaxBackoff)
	}

	// Success clears per-peer error backoff state.
	syncA.recordSyncOutcome(peerB, ReconcileStats{Sent: 1}, nil)
	syncA.syncFlightsMu.Lock()
	_, stillBacked := syncA.errBackoffs[peerB]
	syncA.syncFlightsMu.Unlock()
	if stillBacked {
		t.Fatalf("expected errBackoffs cleared on success")
	}
}

type trackingStream struct {
	net.Conn
	closed atomic.Bool
}

func (s *trackingStream) Close() error {
	s.closed.Store(true)
	return s.Conn.Close()
}

func TestMeshSyncInboundConcurrencyGate(t *testing.T) {
	t.Parallel()
	_, _, syncA, _, _, _ := newTestMeshPair(t, nil)
	syncA.inboundWaitGrace = 20 * time.Millisecond

	var busyCount atomic.Int32
	syncA.onErr = func(kind mesh.StreamKind, _ mesh.PeerID, err error) {
		if kind == mesh.StreamEventSync && errors.Is(err, ErrInboundSyncBusy) {
			busyCount.Add(1)
		}
	}

	makePeer := func(b byte) mesh.PeerID {
		var p mesh.PeerID
		p[0] = b
		return p
	}

	// Per-peer limit (1): second concurrent stream from same peer must be rejected and closed.
	p1 := makePeer(1)
	if !syncA.acquireInboundSyncSlot(p1) {
		t.Fatalf("expected first slot for peer 1 to succeed")
	}
	c1, c2 := net.Pipe()
	defer c2.Close()
	ts := &trackingStream{Conn: c1}
	syncA.handleEventSyncStream(context.Background(), p1, ts)
	if !ts.closed.Load() {
		t.Fatalf("expected rejected per-peer stream to be closed")
	}
	if busyCount.Load() != 1 {
		t.Fatalf("expected ErrInboundSyncBusy reported once, got %d", busyCount.Load())
	}

	// Releasing peer 1 slot allows acquiring again.
	syncA.releaseInboundSyncSlot(p1)
	if !syncA.acquireInboundSyncSlot(p1) {
		t.Fatalf("expected slot for peer 1 after release")
	}
	syncA.releaseInboundSyncSlot(p1)

	// Global limit (8): fill all 8 slots with distinct peers, 9th must be rejected and closed.
	acquired := make([]mesh.PeerID, 0, meshSyncInboundMaxConcurrent)
	for i := 1; i <= meshSyncInboundMaxConcurrent; i++ {
		p := makePeer(byte(i))
		if !syncA.acquireInboundSyncSlot(p) {
			t.Fatalf("expected global slot %d to succeed", i)
		}
		acquired = append(acquired, p)
	}
	c3, c4 := net.Pipe()
	defer c4.Close()
	tsGlobal := &trackingStream{Conn: c3}
	syncA.handleEventSyncStream(context.Background(), makePeer(99), tsGlobal)
	if !tsGlobal.closed.Load() {
		t.Fatalf("expected stream rejected by global cap to be closed")
	}
	if busyCount.Load() != 2 {
		t.Fatalf("expected ErrInboundSyncBusy reported twice, got %d", busyCount.Load())
	}
	for _, p := range acquired {
		syncA.releaseInboundSyncSlot(p)
	}
	if !syncA.acquireInboundSyncSlot(makePeer(99)) {
		t.Fatalf("expected slot after releasing global slots")
	}
	syncA.releaseInboundSyncSlot(makePeer(99))

	// Sanity check io.ReadWriteCloser satisfaction.
	var _ io.ReadWriteCloser = ts
}

func TestMeshSyncInboundSlotWaitGraceAllowsBackToBackRelease(t *testing.T) {
	t.Parallel()
	_, _, syncA, _, _, _ := newTestMeshPair(t, nil)
	syncA.inboundWaitGrace = 500 * time.Millisecond

	var p1 mesh.PeerID
	p1[0] = 7
	if !syncA.acquireInboundSyncSlot(p1) {
		t.Fatalf("expected initial slot for peer 7")
	}

	acquired := make(chan bool, 1)
	go func() {
		acquired <- syncA.acquireInboundSyncSlotWithWait(context.Background(), p1)
	}()

	// Wait until the waiter has registered on inboundReleased, then release.
	deadline := time.Now().Add(2 * time.Second)
	pollTick := time.NewTicker(time.Millisecond)
	defer pollTick.Stop()
	for {
		syncA.inboundMu.Lock()
		waiting := syncA.inboundReleased != nil
		syncA.inboundMu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for inbound slot waiter")
		}
		<-pollTick.C
	}
	syncA.releaseInboundSyncSlot(p1)

	select {
	case ok := <-acquired:
		if !ok {
			t.Fatalf("expected back-to-back waiter to acquire slot upon release within grace window")
		}
		syncA.releaseInboundSyncSlot(p1)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for back-to-back slot acquisition")
	}
}

func TestMeshSyncWaiterDeadlineExceededRespectsBackoff(t *testing.T) {
	t.Parallel()
	_, _, syncA, nodeB, _, _ := newTestMeshPair(t, nil)
	peerB := nodeB.PeerID()

	// Install an in-flight sync flight and wait on it as a second caller.
	f := &eventSyncFlight{done: make(chan struct{})}
	syncA.syncFlightsMu.Lock()
	syncA.syncFlights = map[mesh.PeerID]*eventSyncFlight{peerB: f}
	syncA.syncFlightsMu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		_, err := syncA.SyncEventLog(context.Background(), peerB)
		errCh <- err
	}()

	// Wait until the waiter joins the in-flight sync, then simulate leader finishing
	// with DeadlineExceeded after recording per-peer error backoff.
	waitDeadline := time.Now().Add(3 * time.Second)
	pollTick := time.NewTicker(time.Millisecond)
	for f.waiters.Load() < 1 {
		if time.Now().After(waitDeadline) {
			pollTick.Stop()
			t.Fatal("timed out waiting for SyncEventLog waiter to join in-flight sync")
		}
		<-pollTick.C
	}
	pollTick.Stop()
	syncA.recordSyncOutcome(peerB, ReconcileStats{}, context.DeadlineExceeded)
	f.err = context.DeadlineExceeded
	syncA.syncFlightsMu.Lock()
	delete(syncA.syncFlights, peerB)
	syncA.syncFlightsMu.Unlock()
	close(f.done)

	select {
	case err := <-errCh:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected waiter to return context.DeadlineExceeded without hot-retrying, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter hung after in-flight DeadlineExceeded")
	}
}
