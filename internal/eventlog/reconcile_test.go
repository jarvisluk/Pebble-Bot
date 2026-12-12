package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

func runPipeReconcile(t *testing.T, ctx context.Context, a, b *Log) (ReconcileStats, ReconcileStats, error, error) {
	t.Helper()
	connA, connB := net.Pipe()
	defer connA.Close()
	defer connB.Close()

	var (
		statsA, statsB ReconcileStats
		errA, errB     error
		wg             sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		statsA, errA = a.Reconcile(ctx, connA, b.PeerID())
	}()
	go func() {
		defer wg.Done()
		statsB, errB = b.Reconcile(ctx, connB, a.PeerID())
	}()
	wg.Wait()
	return statsA, statsB, errA, errB
}

func assertLogsBitForBitIdentical(t *testing.T, ctx context.Context, a, b *Log) {
	t.Helper()
	evA, err := a.QueryAll(ctx, HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryAll A: %v", err)
	}
	evB, err := b.QueryAll(ctx, HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryAll B: %v", err)
	}
	if len(evA) != len(evB) {
		t.Fatalf("event count mismatch: A=%d B=%d", len(evA), len(evB))
	}
	for i := range evA {
		if evA[i].ID != evB[i].ID ||
			evA[i].StreamID != evB[i].StreamID ||
			!evA[i].HLC.Equal(evB[i].HLC) ||
			evA[i].Kind != evB[i].Kind ||
			!bytes.Equal(evA[i].Payload, evB[i].Payload) ||
			!bytes.Equal(evA[i].Sig, evB[i].Sig) {
			t.Fatalf("event mismatch at index %d: A=%x B=%x", i, evA[i].ID[:4], evB[i].ID[:4])
		}
	}

	for _, etype := range []string{EntityTypeBot, EntityTypeProject, EntityTypeMessage, EntityTypeTask} {
		entA, err := a.ListEntities(ctx, etype, true)
		if err != nil {
			t.Fatalf("ListEntities A (%s): %v", etype, err)
		}
		entB, err := b.ListEntities(ctx, etype, true)
		if err != nil {
			t.Fatalf("ListEntities B (%s): %v", etype, err)
		}
		if len(entA) != len(entB) {
			t.Fatalf("entity count mismatch for %s: A=%d B=%d", etype, len(entA), len(entB))
		}
		for i := range entA {
			if entA[i].EntityID != entB[i].EntityID ||
				!entA[i].HLC.Equal(entB[i].HLC) ||
				entA[i].Deleted != entB[i].Deleted ||
				entA[i].OriginHost != entB[i].OriginHost ||
				!bytes.Equal(entA[i].Data, entB[i].Data) {
				t.Fatalf("entity mismatch for %s/%s: A=%+v B=%+v", etype, entA[i].EntityID, entA[i], entB[i])
			}
		}
	}
}

func TestNegentropyConcurrentDivergentConvergence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	base := time.UnixMilli(1700000000000).UTC()
	nowA := base
	nowB := base
	privA := newTestKey(t)
	privB := newTestKey(t)

	logA := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return nowA }))
	logB := openTestLog(t, privB, WithClockNowFunc(func() time.Time { return nowB }))

	// 1. Seed 150 shared events present on both peers before going offline.
	const sharedCount = 150
	for i := 0; i < sharedCount; i++ {
		p, err := EncodeEntityPayload(EntityPayload{
			EntityID:   fmt.Sprintf("shared-%03d", i),
			OriginHost: "host-a",
			Data:       []byte(fmt.Sprintf("shared-payload-%d", i)),
		})
		if err != nil {
			t.Fatalf("encode shared %d: %v", i, err)
		}
		ev, err := logA.AppendLocal(ctx, "msg:bot1", "msg.appended", p)
		if err != nil {
			t.Fatalf("append shared %d: %v", i, err)
		}
		if _, err := logB.Append(ctx, ev); err != nil {
			t.Fatalf("seed B shared %d: %v", i, err)
		}
	}

	// 2. Both peers diverge offline with 180 concurrent writes each (total 510 events).
	const divergentA = 180
	const divergentB = 180
	nowA = base.Add(2 * time.Second)
	nowB = base.Add(3 * time.Second)

	for i := 0; i < divergentA; i++ {
		p, _ := EncodeEntityPayload(EntityPayload{
			EntityID:   fmt.Sprintf("a-msg-%03d", i),
			OriginHost: "host-a",
			Data:       []byte(fmt.Sprintf("offline-a-%d", i)),
		})
		if _, err := logA.AppendLocal(ctx, "msg:bot1", "msg.appended", p); err != nil {
			t.Fatalf("append A %d: %v", i, err)
		}
	}
	for i := 0; i < divergentB; i++ {
		p, _ := EncodeEntityPayload(EntityPayload{
			EntityID:   fmt.Sprintf("b-msg-%03d", i),
			OriginHost: "host-b",
			Data:       []byte(fmt.Sprintf("offline-b-%d", i)),
		})
		if _, err := logB.AppendLocal(ctx, "msg:bot1", "msg.appended", p); err != nil {
			t.Fatalf("append B %d: %v", i, err)
		}
	}

	// 3. Reconcile over in-memory net.Pipe().
	statsA, statsB, errA, errB := runPipeReconcile(t, ctx, logA, logB)
	if errA != nil || errB != nil {
		t.Fatalf("Reconcile failed: errA=%v errB=%v", errA, errB)
	}
	if statsA.Sent != divergentA || statsA.Received != divergentB {
		t.Fatalf("unexpected statsA: %+v (want Sent=%d Received=%d)", statsA, divergentA, divergentB)
	}
	if statsB.Sent != divergentB || statsB.Received != divergentA {
		t.Fatalf("unexpected statsB: %+v (want Sent=%d Received=%d)", statsB, divergentB, divergentA)
	}
	if statsA.Rounds > 12 || statsB.Rounds > 12 {
		t.Fatalf("reconcile took too many rounds: A=%d B=%d", statsA.Rounds, statsB.Rounds)
	}

	assertLogsBitForBitIdentical(t, ctx, logA, logB)

	total, err := logA.CountEvents(ctx)
	if err != nil || total != sharedCount+divergentA+divergentB {
		t.Fatalf("expected %d total events, got %d (err=%v)", sharedCount+divergentA+divergentB, total, err)
	}

	// 4. Subsequent reconcile on already-converged logs skips in O(1) with 0 events transferred.
	statsA2, statsB2, errA2, errB2 := runPipeReconcile(t, ctx, logA, logB)
	if errA2 != nil || errB2 != nil {
		t.Fatalf("second Reconcile failed: errA=%v errB=%v", errA2, errB2)
	}
	if statsA2.Sent != 0 || statsA2.Received != 0 || statsB2.Sent != 0 || statsB2.Received != 0 {
		t.Fatalf("expected zero transfers on converged logs: A=%+v B=%+v", statsA2, statsB2)
	}
	if statsA2.SkippedRanges+statsB2.SkippedRanges < 1 {
		t.Fatalf("expected O(1) range skip on converged logs: A=%+v B=%+v", statsA2, statsB2)
	}
	if statsA2.Rounds > 2 || statsB2.Rounds > 2 {
		t.Fatalf("converged reconcile should finish in 1 round: A=%+v B=%+v", statsA2, statsB2)
	}
}

func TestNegentropyEmptyCatchupAndEmptyBoth(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	logA := openTestLog(t, newTestKey(t))
	logB := openTestLog(t, newTestKey(t))

	// Both empty.
	sA, sB, errA, errB := runPipeReconcile(t, ctx, logA, logB)
	if errA != nil || errB != nil {
		t.Fatalf("empty reconcile failed: errA=%v errB=%v", errA, errB)
	}
	if sA.Sent != 0 || sB.Sent != 0 {
		t.Fatalf("expected 0 sent on empty reconcile: A=%+v B=%+v", sA, sB)
	}

	// Populate 300 events on A (exceeds single batch size 128) while B stays empty.
	const n = 300
	for i := 0; i < n; i++ {
		if _, err := logA.AppendLocal(ctx, "task:t1", "task.event", []byte(fmt.Sprintf("step-%d", i))); err != nil {
			t.Fatalf("AppendLocal %d: %v", i, err)
		}
	}

	sA, sB, errA, errB = runPipeReconcile(t, ctx, logA, logB)
	if errA != nil || errB != nil {
		t.Fatalf("catchup reconcile failed: errA=%v errB=%v", errA, errB)
	}
	if sA.Sent != n || sB.Received != n {
		t.Fatalf("expected A.Sent=%d B.Received=%d; got A=%+v B=%+v", n, n, sA, sB)
	}
	assertLogsBitForBitIdentical(t, ctx, logA, logB)
}

func TestNegentropyRejectsInvalidSignatureAndPeerMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	privVictim := newTestKey(t)
	privRogue := newTestKey(t)
	victim := openTestLog(t, privVictim)

	var roguePeer [32]byte
	copy(roguePeer[:], privRogue.Public().(ed25519.PublicKey))

	// Forge a bad event claiming to be authored by roguePeer with corrupted signature.
	ev, err := SignEvent(privRogue, "msg:b1", HLC{PhysicalMs: time.Now().UTC().UnixMilli()}, "msg.appended", []byte("legit"))
	if err != nil {
		t.Fatalf("SignEvent: %v", err)
	}
	ev.Sig[0] ^= 0xFF

	connVictim, connRogue := net.Pipe()
	defer connVictim.Close()
	defer connRogue.Close()

	rogueDone := make(chan error, 1)
	go func() {
		// Perform raw hello as roguePeer.
		var hello [reconcileHelloSize]byte
		copy(hello[0:4], reconcileHelloMagic)
		hello[4] = reconcileProtoVersion
		copy(hello[8:40], roguePeer[:])
		hello[40] = 0xFF

		wErr := make(chan error, 1)
		go func() {
			_, e := connRogue.Write(hello[:])
			wErr <- e
		}()
		var peerHello [reconcileHelloSize]byte
		if _, err := readFullExact(connRogue, peerHello[:]); err != nil {
			<-wErr
			rogueDone <- err
			return
		}
		if err := <-wErr; err != nil {
			rogueDone <- err
			return
		}
		rogueInitiator := bytes.Compare(roguePeer[:], victim.peerID[:]) < 0
		if !rogueInitiator {
			var first reconcileMsg
			if err := readFramedCBOR(connRogue, &first); err != nil {
				rogueDone <- err
				return
			}
		}
		// Inject forged event with bad signature.
		rogueDone <- writeFramedCBOR(connRogue, reconcileMsg{
			Events: []wireEvent{toWireEvent(ev)},
			Done:   true,
		})
	}()

	_, err = victim.Reconcile(ctx, connVictim, roguePeer)
	<-rogueDone
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature from Reconcile, got %v", err)
	}
	cnt, _ := victim.CountEvents(ctx)
	if cnt != 0 {
		t.Fatalf("forged event must not be stored; count=%d", cnt)
	}

	// Verify peer mismatch rejection closes cleanly without hanging.
	logOther := openTestLog(t, newTestKey(t))
	c1, c2 := net.Pipe()
	var wg sync.WaitGroup
	var err1 error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer c1.Close()
		_, err1 = victim.Reconcile(ctx, c1, roguePeer) // wrong expected peer!
	}()
	go func() {
		defer wg.Done()
		defer c2.Close()
		_, _ = logOther.Reconcile(ctx, c2, victim.PeerID())
	}()
	wg.Wait()
	if !errors.Is(err1, ErrPeerMismatch) {
		t.Fatalf("expected ErrPeerMismatch, got %v", err1)
	}
}

func TestNegentropyThreePeerTransitiveGossipAndCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	logA := openTestLog(t, newTestKey(t))
	logB := openTestLog(t, newTestKey(t))
	logC := openTestLog(t, newTestKey(t))

	// A writes 40 events, B writes 20 events, C writes 10 events.
	for i := 0; i < 40; i++ {
		if _, err := logA.AppendLocal(ctx, "msg:team", "msg.appended", []byte(fmt.Sprintf("a-%d", i))); err != nil {
			t.Fatalf("append A: %v", err)
		}
	}
	for i := 0; i < 20; i++ {
		if _, err := logB.AppendLocal(ctx, "msg:team", "msg.appended", []byte(fmt.Sprintf("b-%d", i))); err != nil {
			t.Fatalf("append B: %v", err)
		}
	}
	for i := 0; i < 10; i++ {
		if _, err := logC.AppendLocal(ctx, "msg:team", "msg.appended", []byte(fmt.Sprintf("c-%d", i))); err != nil {
			t.Fatalf("append C: %v", err)
		}
	}

	// Sync A <-> B, then B <-> C, then A <-> B again -> all three hold all 70 events!
	if _, _, e1, e2 := runPipeReconcile(t, ctx, logA, logB); e1 != nil || e2 != nil {
		t.Fatalf("A<->B failed: %v / %v", e1, e2)
	}
	if _, _, e1, e2 := runPipeReconcile(t, ctx, logB, logC); e1 != nil || e2 != nil {
		t.Fatalf("B<->C failed: %v / %v", e1, e2)
	}
	if _, _, e1, e2 := runPipeReconcile(t, ctx, logA, logB); e1 != nil || e2 != nil {
		t.Fatalf("A<->B round 2 failed: %v / %v", e1, e2)
	}
	assertLogsBitForBitIdentical(t, ctx, logA, logB)
	assertLogsBitForBitIdentical(t, ctx, logB, logC)
	if cnt, _ := logC.CountEvents(ctx); cnt != 70 {
		t.Fatalf("expected C to hold 70 events via transitive gossip, got %d", cnt)
	}

	// Verify context cancellation unblocks Reconcile promptly on a silent peer.
	cLocal, cSilent := net.Pipe()
	defer cLocal.Close()
	defer cSilent.Close()
	cctx, ccancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer ccancel()
	start := time.Now()
	_, err := logA.Reconcile(cctx, cLocal, logB.PeerID())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("Reconcile cancel took too long: %v", time.Since(start))
	}
}

func readFullExact(r net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
