package eventlog

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestNegentropyMixedVersionOldUncompactedVsNewCompactedConvergesOverMesh(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	idOld, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity old: %v", err)
	}
	idNew, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity new: %v", err)
	}
	nodeOld, err := mesh.NewNode(mesh.NodeConfig{Identity: idOld, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode old: %v", err)
	}
	defer nodeOld.Close()
	nodeNew, err := mesh.NewNode(mesh.NodeConfig{Identity: idNew, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode new: %v", err)
	}
	defer nodeNew.Close()
	nodeOld.AddPeer(nodeNew.PeerID(), nodeNew.LocalAddr().String())
	nodeNew.AddPeer(nodeOld.PeerID(), nodeOld.LocalAddr().String())

	dir := t.TempDir()
	oldDB := filepath.Join(dir, "old.db")
	newDB := filepath.Join(dir, "new.db")

	base := time.Now().UTC().Add(-2 * time.Hour)
	var clkMu sync.Mutex
	curNow := base
	oldNowFn := func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		curNow = curNow.Add(2 * time.Millisecond)
		return curNow
	}

	logOld, err := Open(oldDB, idOld.PrivateKey, WithClockNowFunc(oldNowFn))
	if err != nil {
		t.Fatalf("Open logOld: %v", err)
	}
	defer logOld.Close()
	logNew, err := Open(newDB, idNew.PrivateKey)
	if err != nil {
		t.Fatalf("Open logNew: %v", err)
	}
	defer func() {
		if logNew != nil {
			_ = logNew.Close()
		}
	}()

	// 1. Seed 50 shared non-lease events + 20 tasks * 75 historical durable.lease
	// events (= 1,500 lease events total: 1,480 superseded + 20 winning releases).
	const (
		numLiveMsgs     = 50
		numTasks        = 20
		leasesPerTask   = 75
		totalLeases     = numTasks * leasesPerTask
		suppressedTotal = totalLeases - numTasks
	)
	msgInputs := make([]LocalEventInput, numLiveMsgs)
	for i := 0; i < numLiveMsgs; i++ {
		msgInputs[i] = LocalEventInput{
			StreamID: "msg:team",
			Kind:     "msg.appended",
			Payload:  []byte(fmt.Sprintf(`{"seq":%d,"text":"shared-history"}`, i)),
		}
	}
	msgEvs, err := logOld.AppendLocalBatch(ctx, msgInputs)
	if err != nil {
		t.Fatalf("AppendLocalBatch msgs: %v", err)
	}

	leaseInputs := make([]LocalEventInput, 0, totalLeases)
	for taskIdx := 0; taskIdx < numTasks; taskIdx++ {
		taskID := fmt.Sprintf("task-%02d", taskIdx)
		streamID := "task:" + taskID
		for hb := 0; hb < leasesPerTask-1; hb++ {
			leaseInputs = append(leaseInputs, LocalEventInput{
				StreamID: streamID,
				Kind:     DurableLeaseEventKind,
				Payload:  makeLeaseEventPayload(t, taskID, "peer-old", 1, true, base.Add(time.Duration(hb)*time.Second)),
			})
		}
		// Final winning release for this task (epoch 2, active=false).
		leaseInputs = append(leaseInputs, LocalEventInput{
			StreamID: streamID,
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, taskID, "peer-old", 2, false, base.Add(time.Duration(leasesPerTask)*time.Second)),
		})
	}
	leaseEvs, err := logOld.AppendLocalBatch(ctx, leaseInputs)
	if err != nil {
		t.Fatalf("AppendLocalBatch leases: %v", err)
	}

	// Seed logNew with the shared non-lease events + ONLY the 20 winning leases
	// (simulating an already-compacted newer node before upgrading).
	winningLeases := make([]Event, 0, numTasks)
	for taskIdx := 0; taskIdx < numTasks; taskIdx++ {
		winningLeases = append(winningLeases, leaseEvs[(taskIdx+1)*leasesPerTask-1])
	}
	if err := seedRawEventsForTest(ctx, logNew, msgEvs); err != nil {
		t.Fatalf("seed msgs into logNew: %v", err)
	}
	if err := seedRawEventsForTest(ctx, logNew, winningLeases); err != nil {
		t.Fatalf("seed winning leases into logNew: %v", err)
	}

	syncOld, err := NewMeshSync(nodeOld, logOld)
	if err != nil {
		t.Fatalf("NewMeshSync old: %v", err)
	}
	defer syncOld.Close()
	syncNew, err := NewMeshSync(nodeNew, logNew)
	if err != nil {
		t.Fatalf("NewMeshSync new: %v", err)
	}
	defer func() {
		if syncNew != nil {
			syncNew.Close()
		}
	}()

	// 2. Sync #1: New syncs with un-compacted Old.
	// All 1,480 superseded leases are pre-filtered with ZERO Ed25519 verifications,
	// 0 rows inserted, and recorded in reconcile_suppressed_ids for nodeOld.
	st1, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #1 failed: %v", err)
	}
	if st1.Received != 0 {
		t.Fatalf("Sync #1 Received = %d, want 0 (must not resurrect superseded leases)", st1.Received)
	}
	if st1.Suppressed != suppressedTotal {
		t.Fatalf("Sync #1 Suppressed = %d, want %d", st1.Suppressed, suppressedTotal)
	}
	if v := logNew.ed25519VerifyCount.Load(); v != 0 {
		t.Fatalf("Sync #1 performed %d Ed25519 verifications on superseded leases, want 0", v)
	}
	if gotSup := logNew.PeerSuppressedCount(ctx, [32]byte(nodeOld.PeerID())); gotSup != suppressedTotal {
		t.Fatalf("PeerSuppressedCount after Sync #1 = %d, want %d", gotSup, suppressedTotal)
	}
	if cnt, _ := logNew.CountEvents(ctx); cnt != numLiveMsgs+numTasks {
		t.Fatalf("logNew event count = %d, want %d", cnt, numLiveMsgs+numTasks)
	}

	// 3. Sync #2..#5 (both directions: New->Old and Old->New):
	// Must converge in O(1) (1-2 rounds) with 0 events transferred, 0 suppressed,
	// and 0 Ed25519 verifications.
	for round := 2; round <= 5; round++ {
		var st ReconcileStats
		if round%2 == 0 {
			st, err = syncNew.SyncEventLog(ctx, nodeOld.PeerID())
		} else {
			st, err = syncOld.SyncEventLog(ctx, nodeNew.PeerID())
		}
		if err != nil {
			t.Fatalf("Sync #%d failed: %v", round, err)
		}
		if st.Sent != 0 || st.Received != 0 || st.WireReceived != 0 || st.Suppressed != 0 {
			t.Fatalf("Sync #%d did not converge to zero traffic: %+v", round, st)
		}
		if st.Rounds > 2 {
			t.Fatalf("Sync #%d took %d rounds, want <= 2 (root fingerprint match)", round, st.Rounds)
		}
		if v := logNew.ed25519VerifyCount.Load(); v != 0 {
			t.Fatalf("Sync #%d triggered Ed25519 verifications=%d, want 0", round, v)
		}
	}

	// 4. Write 1 new message on Old and 1 new message on New:
	// Sync #6 must transfer ONLY the 2 new messages (0 superseded leases resent!).
	clkMu.Lock()
	curNow = time.Now().UTC()
	clkMu.Unlock()
	newMsgOld, err := logOld.AppendLocal(ctx, "msg:team", "msg.appended", []byte(`{"text":"fresh-from-old"}`))
	if err != nil {
		t.Fatalf("logOld AppendLocal new msg: %v", err)
	}
	newMsgNew, err := logNew.AppendLocal(ctx, "msg:team", "msg.appended", []byte(`{"text":"fresh-from-new"}`))
	if err != nil {
		t.Fatalf("logNew AppendLocal new msg: %v", err)
	}
	st6, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #6 failed: %v", err)
	}
	if st6.Sent != 1 || st6.Received != 1 || st6.WireReceived != 1 || st6.Suppressed != 0 {
		t.Fatalf("Sync #6 unexpected stats: %+v (want Sent=1 Received=1 WireReceived=1 Suppressed=0)", st6)
	}
	if v := logNew.ed25519VerifyCount.Load(); v != 1 {
		t.Fatalf("Sync #6 Ed25519 verifies = %d, want 1 (only newMsgOld)", v)
	}
	if _, ok, _ := logNew.GetEvent(ctx, newMsgOld.ID); !ok {
		t.Fatalf("logNew missing newMsgOld after Sync #6")
	}
	if _, ok, _ := logOld.GetEvent(ctx, newMsgNew.ID); !ok {
		t.Fatalf("logOld missing newMsgNew after Sync #6")
	}

	// 5. Write a newer winning epoch-3 durable.lease on Old: must be synced and stored!
	epoch3Ev, err := logOld.AppendLocal(ctx, "task:task-00", DurableLeaseEventKind,
		makeLeaseEventPayload(t, "task-00", "peer-old", 3, true, time.Now().UTC()))
	if err != nil {
		t.Fatalf("logOld AppendLocal epoch-3 lease: %v", err)
	}
	st7, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #7 failed: %v", err)
	}
	if st7.Received != 1 || st7.Suppressed != 0 {
		t.Fatalf("Sync #7 expected epoch-3 lease received without suppression, got %+v", st7)
	}
	if _, ok, _ := logNew.GetEvent(ctx, epoch3Ev.ID); !ok {
		t.Fatalf("logNew missing epoch-3 winning lease after Sync #7")
	}

	// 6. Restart logNew (close & reopen from disk): suppressed IDs must persist
	// across restarts so Sync #8 still converges in 1-2 rounds with 0 transfers.
	syncNew.Close()
	syncNew = nil
	if err := logNew.Close(); err != nil {
		t.Fatalf("close logNew: %v", err)
	}
	logNew, err = Open(newDB, idNew.PrivateKey)
	if err != nil {
		t.Fatalf("reopen logNew: %v", err)
	}
	syncNew, err = NewMeshSync(nodeNew, logNew)
	if err != nil {
		t.Fatalf("recreate syncNew: %v", err)
	}
	st8, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #8 after restart failed: %v", err)
	}
	if st8.Sent != 0 || st8.Received != 0 || st8.WireReceived != 0 || st8.Suppressed != 0 || st8.Rounds > 2 {
		t.Fatalf("Sync #8 after restart did not stay converged: %+v", st8)
	}
	if v := logNew.ed25519VerifyCount.Load(); v != 0 {
		t.Fatalf("Sync #8 after restart performed %d Ed25519 verifies, want 0", v)
	}

	// 7. Old node finally upgrades and compacts its historical leases (including
	// task-00's epoch-2 lease, which is now superseded by epoch-3).
	// Sync #9 self-heals New by evicting all 1,480 stale suppressed IDs while
	// New only sends its 1 still-uncompacted epoch-2 lease (which Old suppresses).
	// Sync #10 immediately converges in O(1) with 0 events transferred!
	compRep, err := logOld.CompactDurableLeases(ctx, CompactDurableLeasesOptions{MinAge: 0})
	if err != nil {
		t.Fatalf("logOld.CompactDurableLeases: %v", err)
	}
	if compRep.EventsDeleted != suppressedTotal+1 {
		t.Fatalf("logOld compacted %d events, want %d", compRep.EventsDeleted, suppressedTotal+1)
	}
	st9, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #9 self-heal failed: %v", err)
	}
	if st9.Sent != 1 || st9.Received != 0 || st9.WireReceived != 0 || st9.Suppressed != 0 {
		t.Fatalf("Sync #9 self-heal unexpected stats: %+v (want Sent=1 for New's uncompacted epoch-2 lease)", st9)
	}
	waitForSuppressed := func(l *Log, peer [32]byte, want int, label string) {
		t.Helper()
		if got := l.PeerSuppressedCount(ctx, peer); got == want {
			return
		}
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ticker.C:
				if l.PeerSuppressedCount(ctx, peer) == want {
					return
				}
			case <-timer.C:
				t.Fatalf("%s: PeerSuppressedCount = %d, want %d", label, l.PeerSuppressedCount(ctx, peer), want)
			}
		}
	}

	if gotSup := logNew.PeerSuppressedCount(ctx, [32]byte(nodeOld.PeerID())); gotSup != 0 {
		t.Fatalf("expected New PeerSuppressedCount=0 after Old compacted, got %d", gotSup)
	}
	waitForSuppressed(logOld, [32]byte(nodeNew.PeerID()), 1, "Old after Sync #9")
	st10, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #10 failed: %v", err)
	}
	if st10.Sent != 0 || st10.Received != 0 || st10.Suppressed != 0 || st10.Rounds > 2 {
		t.Fatalf("Sync #10 expected O(1) converged sync after self-heal, got %+v", st10)
	}

	// 8. Once New also compacts task-00's epoch-2 lease, Sync #11 self-heals Old's
	// 1 suppressed ID and Sync #12 converges in O(1) with 0 suppressed IDs on both sides.
	if _, err := logNew.CompactDurableLeases(ctx, CompactDurableLeasesOptions{MinAge: 0}); err != nil {
		t.Fatalf("logNew.CompactDurableLeases: %v", err)
	}
	st11, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #11 failed: %v", err)
	}
	if st11.Sent != 0 || st11.Received != 0 || st11.Suppressed != 0 {
		t.Fatalf("Sync #11 unexpected stats: %+v", st11)
	}
	waitForSuppressed(logOld, [32]byte(nodeNew.PeerID()), 0, "Old after Sync #11")
	st12, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	if err != nil {
		t.Fatalf("Sync #12 failed: %v", err)
	}
	if st12.Sent != 0 || st12.Received != 0 || st12.Suppressed != 0 || st12.Rounds > 2 {
		t.Fatalf("Sync #12 expected O(1) converged sync with zero suppressed IDs on both sides, got %+v", st12)
	}
}

func TestNegentropySuppressedIDsIsolatedAcrossThreePeers(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	base := time.Now().UTC().Add(-2 * time.Hour)
	var mu sync.Mutex
	cur := base
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		cur = cur.Add(time.Millisecond)
		return cur
	}

	logOld := openTestLog(t, newTestKey(t), WithClockNowFunc(nowFn))
	logNew := openTestLog(t, newTestKey(t))
	logFresh := openTestLog(t, newTestKey(t))

	const numMsgs = 30
	const numOldLeases = 300
	msgs := make([]LocalEventInput, numMsgs)
	for i := range msgs {
		msgs[i] = LocalEventInput{StreamID: "msg:shared", Kind: "msg.appended", Payload: []byte(fmt.Sprintf(`{"i":%d}`, i))}
	}
	msgEvs, err := logOld.AppendLocalBatch(ctx, msgs)
	if err != nil {
		t.Fatalf("append msgs: %v", err)
	}
	leases := make([]LocalEventInput, numOldLeases)
	for i := 0; i < numOldLeases-1; i++ {
		leases[i] = LocalEventInput{
			StreamID: "task:t1",
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, "t1", "old", 1, true, base.Add(time.Duration(i)*time.Second)),
		}
	}
	leases[numOldLeases-1] = LocalEventInput{
		StreamID: "task:t1",
		Kind:     DurableLeaseEventKind,
		Payload:  makeLeaseEventPayload(t, "t1", "old", 2, false, base.Add(time.Duration(numOldLeases)*time.Second)),
	}
	leaseEvs, err := logOld.AppendLocalBatch(ctx, leases)
	if err != nil {
		t.Fatalf("append leases: %v", err)
	}

	// Seed logNew with msgs (via AppendBatch so lww_entities match) + winning lease only.
	if _, err := logNew.AppendBatch(ctx, msgEvs); err != nil {
		t.Fatalf("seed msgs: %v", err)
	}
	if err := seedRawEventsForTest(ctx, logNew, leaseEvs[numOldLeases-1:]); err != nil {
		t.Fatalf("seed winner: %v", err)
	}

	// New <-> Old: New suppresses 299 old leases specifically for Old.
	stNew, _, err1, err2 := runPipeReconcile(t, ctx, logNew, logOld)
	if err1 != nil || err2 != nil {
		t.Fatalf("New<->Old reconcile failed: %v / %v", err1, err2)
	}
	if stNew.Suppressed != numOldLeases-1 {
		t.Fatalf("New suppressed = %d, want %d", stNew.Suppressed, numOldLeases-1)
	}

	// New <-> Fresh: Fresh must NOT see Old's 299 suppressed IDs at all!
	stNewF, stFresh, err1, err2 := runPipeReconcile(t, ctx, logNew, logFresh)
	if err1 != nil || err2 != nil {
		t.Fatalf("New<->Fresh reconcile failed: %v / %v", err1, err2)
	}
	if stNewF.Sent != numMsgs+1 || stFresh.Received != numMsgs+1 {
		t.Fatalf("New<->Fresh expected %d events, got stNew=%+v stFresh=%+v", numMsgs+1, stNewF, stFresh)
	}
	// Second sync New <-> Fresh converges in 1-2 rounds with 0 delta.
	stNewF2, stFresh2, err1, err2 := runPipeReconcile(t, ctx, logNew, logFresh)
	if err1 != nil || err2 != nil {
		t.Fatalf("New<->Fresh #2 failed: %v / %v", err1, err2)
	}
	if stNewF2.Sent != 0 || stNewF2.Received != 0 || stFresh2.Sent != 0 || stFresh2.Received != 0 || stNewF2.Rounds > 2 {
		t.Fatalf("New<->Fresh #2 did not converge: new=%+v fresh=%+v", stNewF2, stFresh2)
	}
	assertLogsBitForBitIdentical(t, ctx, logNew, logFresh)
}

func TestPreFilterSupersededDurableLeasesRejectsTamperedIDAndVerifiesWinners(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	privRemote := newTestKey(t)
	logRemote := openTestLog(t, privRemote)
	logLocal := openTestLog(t, newTestKey(t))

	base := time.Now().UTC().Add(-time.Hour)
	inputs := make([]LocalEventInput, 100)
	for i := 0; i < 99; i++ {
		inputs[i] = LocalEventInput{
			StreamID: "task:sec",
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, "sec", "peer-r", 1, true, base.Add(time.Duration(i)*time.Second)),
		}
	}
	inputs[99] = LocalEventInput{
		StreamID: "task:sec",
		Kind:     DurableLeaseEventKind,
		Payload:  makeLeaseEventPayload(t, "sec", "peer-r", 2, false, base.Add(100*time.Second)),
	}
	evs, err := logRemote.AppendLocalBatch(ctx, inputs)
	if err != nil {
		t.Fatalf("AppendLocalBatch remote: %v", err)
	}

	// 1. Batch with 99 superseded + 1 winner whose Ed25519 signature is forged:
	// must fail with ErrInvalidSignature, store 0 events, suppress 0 IDs.
	forgedBatch := append([]Event(nil), evs...)
	forgedBatch[99].Sig = append([]byte(nil), forgedBatch[99].Sig...)
	forgedBatch[99].Sig[0] ^= 0xFF
	inserted, sup, err := logLocal.appendBatchReturningDetailed(ctx, forgedBatch)
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for forged winner, got err=%v inserted=%d sup=%d", err, len(inserted), len(sup))
	}
	if cnt, _ := logLocal.CountEvents(ctx); cnt != 0 {
		t.Fatalf("forged batch must not persist events, count=%d", cnt)
	}

	// 2. Valid batch with 99 superseded + 1 valid winner:
	// must verify ONLY the 1 winner (not all 100!), insert 1 row, suppress 99.
	logLocal.ed25519VerifyCount.Store(0)
	inserted, sup, err = logLocal.appendBatchReturningDetailed(ctx, evs)
	if err != nil {
		t.Fatalf("valid batch failed: %v", err)
	}
	if len(inserted) != 1 || inserted[0].ID != evs[99].ID {
		t.Fatalf("expected only winner inserted, got %d", len(inserted))
	}
	if len(sup) != 99 {
		t.Fatalf("expected 99 suppressed IDs, got %d", len(sup))
	}
	if v := logLocal.ed25519VerifyCount.Load(); v != 1 {
		t.Fatalf("expected 1 Ed25519 verify (winner only), got %d", v)
	}

	// 3. Tampered event ID on a superseded lease must be rejected with ErrInvalidEventID.
	tampered := evs[0]
	tampered.ID[0] ^= 0x01
	if _, _, err := logLocal.appendBatchReturningDetailed(ctx, []Event{tampered}); !errors.Is(err, ErrInvalidEventID) {
		t.Fatalf("expected ErrInvalidEventID for tampered superseded lease, got %v", err)
	}
}

func TestCombinedSplitOrListRangeMatchesNaiveMerge(t *testing.T) {
	t.Parallel()
	var live, sup idIndex

	randID := func() [32]byte {
		var id [32]byte
		_, _ = rand.Read(id[:])
		return id
	}

	all := make([][32]byte, 0, 500)
	seen := make(map[[32]byte]struct{}, 500)
	for len(all) < 500 {
		id := randID()
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		all = append(all, id)
	}
	var liveIDs, supIDs [][32]byte
	for i, id := range all {
		if i%3 == 0 {
			liveIDs = append(liveIDs, id)
		} else {
			supIDs = append(supIDs, id)
		}
	}
	liveIDs = dedupSortedIDs(liveIDs)
	supIDs = dedupSortedIDs(supIDs)
	mergedAll := dedupSortedIDs(append([][32]byte(nil), all...))

	live.load(liveIDs)
	sup.load(supIDs)

	// Verify selectKthTwoSorted for every single k.
	for k := 0; k < len(mergedAll); k++ {
		got := selectKthTwoSorted(liveIDs, supIDs, k)
		if got != mergedAll[k] {
			t.Fatalf("selectKthTwoSorted(k=%d) = %x, want %x", k, got[:4], mergedAll[k][:4])
		}
	}

	// Verify full-range fingerprint matches naive computeFingerprint16.
	cnt, fp, ok := combinedRangeFingerprint(&live, &sup, nil, nil)
	if !ok || cnt != uint64(len(mergedAll)) || fp != computeFingerprint16(mergedAll) {
		t.Fatalf("combinedRangeFingerprint mismatch: ok=%v cnt=%d/%d fp=%x/%x", ok, cnt, len(mergedAll), fp, computeFingerprint16(mergedAll))
	}

	// Verify combinedSplitOrListRange partitions the entire keyspace cleanly
	// and every bucket matches naive range count + XOR fingerprint.
	totalCnt, ids, ranges, ok := combinedSplitOrListRange(&live, &sup, nil, nil, 64, 8)
	if !ok || totalCnt != uint64(len(mergedAll)) || len(ids) != 0 || len(ranges) != 8 {
		t.Fatalf("combinedSplitOrListRange unexpected: ok=%v cnt=%d ids=%d ranges=%d", ok, totalCnt, len(ids), len(ranges))
	}
	var sumCnt uint64
	var sumFP [16]byte
	for i, r := range ranges {
		if i > 0 && !bytes.Equal(ranges[i-1].UpperKey, r.LowerKey) {
			t.Fatalf("discontinuous split bounds at %d", i)
		}
		var sub [][32]byte
		for _, id := range mergedAll {
			if len(r.LowerKey) == 32 && bytes.Compare(id[:], r.LowerKey) < 0 {
				continue
			}
			if len(r.UpperKey) == 32 && bytes.Compare(id[:], r.UpperKey) >= 0 {
				continue
			}
			sub = append(sub, id)
		}
		if r.Count != uint64(len(sub)) || r.Fingerprint16 != computeFingerprint16(sub) {
			t.Fatalf("bucket %d mismatch: got cnt=%d fp=%x, want cnt=%d fp=%x", i, r.Count, r.Fingerprint16, len(sub), computeFingerprint16(sub))
		}
		sumCnt += r.Count
		sumFP = xorFP16(sumFP, r.Fingerprint16)
	}
	if sumCnt != uint64(len(mergedAll)) || sumFP != computeFingerprint16(mergedAll) {
		t.Fatalf("buckets do not sum to full set: cnt=%d/%d", sumCnt, len(mergedAll))
	}

	// Verify small subrange returns exact merged sorted IDs.
	subLower := mergedAll[10][:]
	subUpper := mergedAll[40][:]
	sCnt, sIDs, sRanges, ok := combinedSplitOrListRange(&live, &sup, subLower, subUpper, 64, 8)
	if !ok || sCnt != 30 || len(sRanges) != 0 || !slices.Equal(sIDs, mergedAll[10:40]) {
		t.Fatalf("small combinedSplitOrListRange mismatch: ok=%v cnt=%d len=%d ranges=%d", ok, sCnt, len(sIDs), len(sRanges))
	}
}

func TestMeshSyncSuppressedStallBackoffAndLocalWriteBypass(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, logA, syncA, nodeB, _, _ := newTestMeshPair(t, nil)
	peerB := nodeB.PeerID()

	// Simulate 2 consecutive suppressed-only zero-progress stalls.
	syncA.recordSyncOutcome(peerB, ReconcileStats{Suppressed: 100, Received: 0, Sent: 0}, nil)
	syncA.syncFlightsMu.Lock()
	backed1 := syncA.checkSuppressedBackoffLocked(peerB, time.Now())
	syncA.syncFlightsMu.Unlock()
	if backed1 {
		t.Fatalf("must not back off after only 1 suppressed stall")
	}

	syncA.recordSyncOutcome(peerB, ReconcileStats{Suppressed: 100, Received: 0, Sent: 0}, nil)
	syncA.syncFlightsMu.Lock()
	backed2 := syncA.checkSuppressedBackoffLocked(peerB, time.Now())
	syncA.syncFlightsMu.Unlock()
	if !backed2 {
		t.Fatalf("expected backoff after %d consecutive suppressed-only stalls", meshSyncSuppressedStallThreshold)
	}

	// Appending a new local event must immediately bypass the backoff so local
	// writes are never delayed.
	if _, err := logA.AppendLocal(ctx, "msg:urgent", "msg.appended", []byte(`{"urgent":true}`)); err != nil {
		t.Fatalf("AppendLocal: %v", err)
	}
	syncA.syncFlightsMu.Lock()
	backedAfterWrite := syncA.checkSuppressedBackoffLocked(peerB, time.Now())
	syncA.syncFlightsMu.Unlock()
	if backedAfterWrite {
		t.Fatalf("local write must bypass suppressed-stall backoff")
	}

	// SyncEventLog succeeds and resets stall state cleanly.
	st, err := syncA.SyncEventLog(ctx, peerB)
	if err != nil {
		t.Fatalf("SyncEventLog after bypass failed: %v", err)
	}
	if st.Sent != 1 {
		t.Fatalf("expected 1 sent event after bypass, got %+v", st)
	}
	syncA.syncFlightsMu.Lock()
	_, stillTracked := syncA.suppressedStalls[peerB]
	syncA.syncFlightsMu.Unlock()
	if stillTracked {
		t.Fatalf("expected suppressedStalls cleared after productive sync")
	}
}

func TestNegentropyMixedVersionConcurrentSyncRace(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	base := time.Now().UTC().Add(-2 * time.Hour)
	var mu sync.Mutex
	cur := base
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		cur = cur.Add(time.Millisecond)
		return cur
	}

	logOld := openTestLog(t, newTestKey(t), WithClockNowFunc(nowFn))
	logNew := openTestLog(t, newTestKey(t))

	// Seed 250 historical durable.lease events on Old and 1 winning lease on New.
	leases := make([]LocalEventInput, 250)
	for i := 0; i < 249; i++ {
		leases[i] = LocalEventInput{
			StreamID: "task:race",
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, "race", "old", 1, true, base.Add(time.Duration(i)*time.Second)),
		}
	}
	leases[249] = LocalEventInput{
		StreamID: "task:race",
		Kind:     DurableLeaseEventKind,
		Payload:  makeLeaseEventPayload(t, "race", "old", 2, false, base.Add(250*time.Second)),
	}
	leaseEvs, err := logOld.AppendLocalBatch(ctx, leases)
	if err != nil {
		t.Fatalf("AppendLocalBatch: %v", err)
	}
	if err := seedRawEventsForTest(ctx, logNew, leaseEvs[249:]); err != nil {
		t.Fatalf("seed winner: %v", err)
	}

	// Advance Old's wall clock to now before concurrent live writes begin so
	// logOld accepts live events from logNew without ErrClockDriftExceeded.
	mu.Lock()
	cur = time.Now().UTC()
	mu.Unlock()

	// Run concurrent reconciles + concurrent local appends under -race.
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				c1, c2 := net.Pipe()
				var rwg sync.WaitGroup
				rwg.Add(2)
				var e1, e2 error
				go func() {
					defer rwg.Done()
					_, e1 = logNew.Reconcile(ctx, c1, logOld.PeerID())
				}()
				go func() {
					defer rwg.Done()
					_, e2 = logOld.Reconcile(ctx, c2, logNew.PeerID())
				}()
				rwg.Wait()
				_ = c1.Close()
				_ = c2.Close()
				if e1 != nil {
					errCh <- e1
					return
				}
				if e2 != nil {
					errCh <- e2
					return
				}
			}
		}(w)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			if _, aerr := logNew.AppendLocal(ctx, "msg:race", "msg.appended", []byte(fmt.Sprintf(`{"n":%d}`, i))); aerr != nil {
				errCh <- aerr
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent reconcile/append error: %v", e)
	}

	// Final reconcile must settle cleanly with 0 superseded leases resurrected.
	_, _, e1, e2 := runPipeReconcile(t, ctx, logNew, logOld)
	if e1 != nil || e2 != nil {
		t.Fatalf("final reconcile failed: %v / %v", e1, e2)
	}
	stFinal, _, e1, e2 := runPipeReconcile(t, ctx, logNew, logOld)
	if e1 != nil || e2 != nil {
		t.Fatalf("post-final reconcile failed: %v / %v", e1, e2)
	}
	if stFinal.Sent != 0 || stFinal.Received != 0 || stFinal.Suppressed != 0 || stFinal.Rounds > 2 {
		t.Fatalf("expected O(1) converged state after concurrent race test, got %+v", stFinal)
	}
	leaseRows, err := logNew.QueryStream(ctx, "task:race", HLC{}, 0)
	if err != nil || len(leaseRows) != 1 {
		t.Fatalf("expected 1 winning lease on logNew, got %d (err=%v)", len(leaseRows), err)
	}
}
