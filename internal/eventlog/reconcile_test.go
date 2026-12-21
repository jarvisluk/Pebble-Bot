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
	var statsA, statsB ReconcileStats
	var errA, errB error
	var wg sync.WaitGroup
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
	tbFailIf(t, err != nil, "QueryAll A: %v", err)
	evB, err := b.QueryAll(ctx, HLC{}, 0)
	tbFailIf(t, err != nil, "QueryAll B: %v", err)
	tbFailIf(t, len(evA) != len(evB), "event count mismatch: A=%d B=%d", len(evA), len(evB))
	for i := range evA {
		tbLazyF(t, evA[i].ID != evB[i].ID || evA[i].StreamID != evB[i].StreamID || !evA[i].HLC.Equal(evB[i].HLC) || evA[i].Kind != evB[i].Kind || !bytes.Equal(evA[i].Payload, evB[i].Payload) || !bytes.Equal(evA[i].Sig, evB[i].Sig), "event mismatch at index %d: A=%x B=%x", func() []any { return []any{i, evA[i].ID[:4], evB[i].ID[:4]} })
	}
	for _, etype := range []string{EntityTypeBot, EntityTypeProject, EntityTypeMessage, EntityTypeTask, EntityTypeCompactionBlock} {
		entA, err := a.ListEntities(ctx, etype, true)
		tbFailIf(t, err != nil, "ListEntities A (%s): %v", etype, err)
		entB, err := b.ListEntities(ctx, etype, true)
		tbFailIf(t, err != nil, "ListEntities B (%s): %v", etype, err)
		tbFailIf(t, len(entA) != len(entB), "entity count mismatch for %s: A=%d B=%d", etype, len(entA), len(entB))
		for i := range entA {
			tbFailIf(t, entA[i].EntityID != entB[i].EntityID || !entA[i].HLC.Equal(entB[i].HLC) || entA[i].Deleted != entB[i].Deleted || entA[i].OriginHost != entB[i].OriginHost || !bytes.Equal(entA[i].Data, entB[i].Data), "entity mismatch for %s/%s: A=%+v B=%+v", etype, entA[i].EntityID, entA[i], entB[i])
		}
	}
}
func TestNegentropyConcurrentDivergentConvergence(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	base := time.UnixMilli(1700000000000).UTC()
	nowA, nowB, privA, privB := base, base, newTestKey(t), newTestKey(t)
	logA, logB := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return nowA })), openTestLog(t, privB, WithClockNowFunc(func() time.Time { return nowB }))
	const sharedCount = 150
	for i := 0; i < sharedCount; i++ {
		p, err := EncodeEntityPayload(EntityPayload{EntityID: fmt.Sprintf("shared-%03d", i), OriginHost: "host-a", Data: []byte(fmt.Sprintf("shared-payload-%d", i))})
		tbFailIf(t, err != nil, "encode shared %d: %v", i, err)
		ev, err := logA.AppendLocal(ctx, "msg:bot1", "msg.appended", p)
		tbFailIf(t, err != nil, "append shared %d: %v", i, err)
		if _, err := logB.Append(ctx, ev); err != nil {
			t.Fatalf("seed B shared %d: %v", i, err)
		}
	}
	const divergentA = 180
	const divergentB = 180
	nowA = base.Add(2 * time.Second)
	nowB = base.Add(3 * time.Second)
	for i := 0; i < divergentA; i++ {
		p, _ := EncodeEntityPayload(EntityPayload{EntityID: fmt.Sprintf("a-msg-%03d", i), OriginHost: "host-a", Data: []byte(fmt.Sprintf("offline-a-%d", i))})
		if _, err := logA.AppendLocal(ctx, "msg:bot1", "msg.appended", p); err != nil {
			t.Fatalf("append A %d: %v", i, err)
		}
	}
	for i := 0; i < divergentB; i++ {
		p, _ := EncodeEntityPayload(EntityPayload{EntityID: fmt.Sprintf("b-msg-%03d", i), OriginHost: "host-b", Data: []byte(fmt.Sprintf("offline-b-%d", i))})
		if _, err := logB.AppendLocal(ctx, "msg:bot1", "msg.appended", p); err != nil {
			t.Fatalf("append B %d: %v", i, err)
		}
	}
	statsA, statsB, errA, errB := runPipeReconcile(t, ctx, logA, logB)
	tbFailIf(t, errA != nil || errB != nil, "Reconcile failed: errA=%v errB=%v", errA, errB)
	tbFailIf(t, statsA.Sent != divergentA || statsA.Received != divergentB, "unexpected statsA: %+v (want Sent=%d Received=%d)", statsA, divergentA, divergentB)
	tbFailIf(t, statsB.Sent != divergentB || statsB.Received != divergentA, "unexpected statsB: %+v (want Sent=%d Received=%d)", statsB, divergentB, divergentA)
	tbLazyF(t, statsA.Rounds > 12 || statsB.Rounds > 12, "reconcile took too many rounds: A=%d B=%d", func() []any { return []any{statsA.Rounds, statsB.Rounds} })
	assertLogsBitForBitIdentical(t, ctx, logA, logB)
	if total, err := logA.CountEvents(ctx); err != nil || total != sharedCount+divergentA+divergentB {
		t.Fatalf("expected %d total events, got %d (err=%v)", sharedCount+divergentA+divergentB, total, err)
	}
	statsA2, statsB2, errA2, errB2 := runPipeReconcile(t, ctx, logA, logB)
	tbFailIf(t, errA2 != nil || errB2 != nil, "second Reconcile failed: errA=%v errB=%v", errA2, errB2)
	tbFailIf(t, statsA2.Sent != 0 || statsA2.Received != 0 || statsB2.Sent != 0 || statsB2.Received != 0, "expected zero transfers on converged logs: A=%+v B=%+v", statsA2, statsB2)
	tbFailIf(t, statsA2.SkippedRanges+statsB2.SkippedRanges < 1, "expected O(1) range skip on converged logs: A=%+v B=%+v", statsA2, statsB2)
	tbFailIf(t, statsA2.Rounds > 2 || statsB2.Rounds > 2, "converged reconcile should finish in 1 round: A=%+v B=%+v", statsA2, statsB2)
}
func TestNegentropyEmptyCatchupAndEmptyBoth(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	logA, logB := openTestLog(t, newTestKey(t)), openTestLog(t, newTestKey(t))
	sA, sB, errA, errB := runPipeReconcile(t, ctx, logA, logB)
	tbFailIf(t, errA != nil || errB != nil, "empty reconcile failed: errA=%v errB=%v", errA, errB)
	tbFailIf(t, sA.Sent != 0 || sB.Sent != 0, "expected 0 sent on empty reconcile: A=%+v B=%+v", sA, sB)
	const n = 300
	for i := 0; i < n; i++ {
		if _, err := logA.AppendLocal(ctx, "task:t1", "task.event", []byte(fmt.Sprintf("step-%d", i))); err != nil {
			t.Fatalf("AppendLocal %d: %v", i, err)
		}
	}
	sA, sB, errA, errB = runPipeReconcile(t, ctx, logA, logB)
	tbFailIf(t, errA != nil || errB != nil, "catchup reconcile failed: errA=%v errB=%v", errA, errB)
	tbFailIf(t, sA.Sent != n || sB.Received != n, "expected A.Sent=%d B.Received=%d; got A=%+v B=%+v", n, n, sA, sB)
	assertLogsBitForBitIdentical(t, ctx, logA, logB)
}
func TestNegentropyRejectsInvalidSignatureAndPeerMismatch(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	privVictim, privRogue := newTestKey(t), newTestKey(t)
	victim := openTestLog(t, privVictim)
	var roguePeer [32]byte
	copy(roguePeer[:], privRogue.Public().(ed25519.PublicKey))
	ev, err := SignEvent(privRogue, "msg:b1", HLC{PhysicalMs: time.Now().UTC().UnixMilli()}, "msg.appended", []byte("legit"))
	tbFailIf(t, err != nil, "SignEvent: %v", err)
	ev.Sig[0] ^= 0xFF
	connVictim, connRogue := net.Pipe()
	defer connVictim.Close()
	defer connRogue.Close()
	rogueDone := make(chan error, 1)
	go func() {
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
		if rogueInitiator := bytes.Compare(roguePeer[:], victim.peerID[:]) < 0; !rogueInitiator {
			var first reconcileMsg
			if err := readFramedCBOR(connRogue, &first); err != nil {
				rogueDone <- err
				return
			}
		}
		rogueDone <- writeFramedCBOR(connRogue, reconcileMsg{Events: []wireEvent{toWireEvent(ev)}, Done: true})
	}()
	_, err = victim.Reconcile(ctx, connVictim, roguePeer)
	<-rogueDone
	tbFailIf(t, !errors.Is(err, ErrInvalidSignature), "expected ErrInvalidSignature from Reconcile, got %v", err)
	cnt, _ := victim.CountEvents(ctx)
	tbFailIf(t, cnt != 0, "forged event must not be stored; count=%d", cnt)
	logOther := openTestLog(t, newTestKey(t))
	c1, c2 := net.Pipe()
	var wg sync.WaitGroup
	var err1 error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer c1.Close()
		_, err1 = victim.Reconcile(ctx, c1, roguePeer)
	}()
	go func() {
		defer wg.Done()
		defer c2.Close()
		_, _ = logOther.Reconcile(ctx, c2, victim.PeerID())
	}()
	wg.Wait()
	tbFailIf(t, !errors.Is(err1, ErrPeerMismatch), "expected ErrPeerMismatch, got %v", err1)
}
func TestNegentropyThreePeerTransitiveGossipAndCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	logA, logB, logC := openTestLog(t, newTestKey(t)), openTestLog(t, newTestKey(t)), openTestLog(t, newTestKey(t))
	for i := 0; i < 40; i++ {
		tbMustf(t, tbDrop1(logA.AppendLocal(ctx, "msg:team", "msg.appended", []byte(fmt.Sprintf("a-%d", i)))), "append A: %v")
	}
	for i := 0; i < 20; i++ {
		tbMustf(t, tbDrop1(logB.AppendLocal(ctx, "msg:team", "msg.appended", []byte(fmt.Sprintf("b-%d", i)))), "append B: %v")
	}
	for i := 0; i < 10; i++ {
		tbMustf(t, tbDrop1(logC.AppendLocal(ctx, "msg:team", "msg.appended", []byte(fmt.Sprintf("c-%d", i)))), "append C: %v")
	}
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
	cLocal, cSilent := net.Pipe()
	defer cLocal.Close()
	defer cSilent.Close()
	cctx, ccancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer ccancel()
	start := time.Now()
	_, err := logA.Reconcile(cctx, cLocal, logB.PeerID())
	tbFailIf(t, !errors.Is(err, context.DeadlineExceeded), "expected context.DeadlineExceeded, got %v", err)
	tbLazyF(t, time.Since(start) > 2*time.Second, "Reconcile cancel took too long: %v", func() []any { return []any{time.Since(start)} })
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
