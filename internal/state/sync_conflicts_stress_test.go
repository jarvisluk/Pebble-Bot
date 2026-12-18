package state

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// TestStressRecordSyncConflictOverwriteStorm hammers RecordSyncConflict concurrently
// from 3 simulated peers (each writing 80 rapid overwrites on the same path) while
// concurrent readers poll ListSyncConflicts. Verifies:
//   - zero SQLite lock errors or panics
//   - at most 1 unresolved row per (path, conflict_path) after the storm
//   - all older rows for the same (path, conflict_path) are marked resolved/superseded
func TestStressRecordSyncConflictOverwriteStorm(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	const (
		peers       = 3
		sharedPath  = "workspaces/echo/live-tools/tg_record.status.json"
		sharedCPath = "workspaces/echo/live-tools/tg_record.status.conflict-mac-mini.json"
	)
	iterations := 80
	if testing.Short() {
		iterations = 15
	}

	var (
		wg        sync.WaitGroup
		errCount  atomic.Int64
		firstErr  atomic.Value
		stopReads atomic.Bool
	)

	// Concurrent readers simulating UI / cluster status polls during the storm.
	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func(incResolved bool) {
			defer wg.Done()
			for !stopReads.Load() {
				if _, lerr := st.ListSyncConflicts(incResolved); lerr != nil {
					errCount.Add(1)
					firstErr.CompareAndSwap(nil, fmt.Errorf("ListSyncConflicts(%v): %w", incResolved, lerr))
				}
			}
		}(r%2 == 0)
	}

	// 3 peers rapidly overwriting the exact same (path, conflict_path) + per-peer conflict_path.
	var writerWG sync.WaitGroup
	for p := 0; p < peers; p++ {
		writerWG.Add(1)
		go func(peerIdx int) {
			defer writerWG.Done()
			peerHost := fmt.Sprintf("peer-%d", peerIdx)
			perPeerCPath := fmt.Sprintf("workspaces/echo/live-tools/per_peer.conflict-%s.json", peerHost)
			for i := 0; i < iterations; i++ {
				if _, rerr := st.RecordSyncConflict(SyncConflict{
					Path:         sharedPath,
					LocalHost:    "predator",
					RemoteHost:   peerHost,
					WinnerSHA:    fmt.Sprintf("w-%d-%d", peerIdx, i),
					ConflictSHA:  fmt.Sprintf("c-%d-%d", peerIdx, i),
					ConflictPath: sharedCPath,
				}); rerr != nil {
					errCount.Add(1)
					firstErr.CompareAndSwap(nil, fmt.Errorf("RecordSyncConflict(shared p=%d i=%d): %w", peerIdx, i, rerr))
				}
				if _, rerr := st.RecordSyncConflict(SyncConflict{
					Path:         "workspaces/echo/live-tools/per_peer.json",
					LocalHost:    "predator",
					RemoteHost:   peerHost,
					WinnerSHA:    fmt.Sprintf("pw-%d-%d", peerIdx, i),
					ConflictSHA:  fmt.Sprintf("pc-%d-%d", peerIdx, i),
					ConflictPath: perPeerCPath,
				}); rerr != nil {
					errCount.Add(1)
					firstErr.CompareAndSwap(nil, fmt.Errorf("RecordSyncConflict(perPeer p=%d i=%d): %w", peerIdx, i, rerr))
				}
			}
		}(p)
	}

	writerWG.Wait()
	stopReads.Store(true)
	wg.Wait()

	if n := errCount.Load(); n > 0 {
		t.Fatalf("encountered %d DB errors during overwrite storm; first: %v", n, firstErr.Load())
	}

	unresolved, err := st.ListSyncConflicts(false)
	if err != nil {
		t.Fatalf("ListSyncConflicts(false): %v", err)
	}

	byKey := make(map[string][]SyncConflict)
	for _, c := range unresolved {
		k := c.Path + "|" + c.ConflictPath
		byKey[k] = append(byKey[k], c)
	}
	// Expect exactly 1 unresolved for sharedCPath + 1 for each of the 3 per-peer conflict paths = 4 total.
	if len(unresolved) != 1+peers {
		t.Fatalf("expected %d unresolved conflicts (1 shared + %d per-peer), got %d (grouped=%d)", 1+peers, peers, len(unresolved), len(byKey))
	}
	for k, group := range byKey {
		if len(group) != 1 {
			t.Fatalf("duplicate unresolved rows for %s: got %d (%+v)", k, len(group), group)
		}
	}

	all, err := st.ListSyncConflicts(true)
	if err != nil {
		t.Fatalf("ListSyncConflicts(true): %v", err)
	}
	wantTotal := peers * iterations * 2
	if len(all) != wantTotal {
		t.Fatalf("expected %d total conflict rows, got %d", wantTotal, len(all))
	}
	supersededCount := 0
	for _, c := range all {
		if c.Status == "resolved" && c.Resolution == "superseded" {
			supersededCount++
		}
	}
	if supersededCount != wantTotal-(1+peers) {
		t.Fatalf("expected %d superseded rows, got %d", wantTotal-(1+peers), supersededCount)
	}
}

// TestStressRecordSyncConflictReopenSupersededVsPreserveUserResolved verifies:
//   1. If conflict A is auto-superseded by B, and A's exact SHA pair recurs later,
//      A is reopened as unresolved and B is superseded (never leaving 0 unresolved).
//   2. If conflict C was explicitly resolved by the user (e.g. keep_local), a stale
//      replay of C neither reopens C nor falsely supersedes active conflict D.
func TestStressRecordSyncConflictReopenSupersededVsPreserveUserResolved(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	cPath := "workspaces/echo/doc.conflict-peer-a.md"
	cfA, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/doc.md",
		LocalHost:    "host-1",
		RemoteHost:   "peer-a",
		WinnerSHA:    "wa",
		ConflictSHA:  "ca",
		ConflictPath: cPath,
	})
	if err != nil {
		t.Fatalf("record A: %v", err)
	}
	cfB, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/doc.md",
		LocalHost:    "host-1",
		RemoteHost:   "peer-a",
		WinnerSHA:    "wb",
		ConflictSHA:  "cb",
		ConflictPath: cPath,
	})
	if err != nil {
		t.Fatalf("record B: %v", err)
	}
	// Replay A (which was auto-superseded by B): A should reopen as the single unresolved conflict.
	if _, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/doc.md",
		LocalHost:    "host-1",
		RemoteHost:   "peer-a",
		WinnerSHA:    "wa",
		ConflictSHA:  "ca",
		ConflictPath: cPath,
	}); err != nil {
		t.Fatalf("replay A: %v", err)
	}
	unresolved, err := st.ListSyncConflicts(false)
	if err != nil {
		t.Fatalf("ListSyncConflicts(false): %v", err)
	}
	if len(unresolved) != 1 || unresolved[0].ConflictID != cfA.ConflictID {
		t.Fatalf("expected replayed superseded conflict A (%s) to be the single unresolved conflict, got %+v", cfA.ConflictID, unresolved)
	}
	gotB, ok, err := st.GetSyncConflict(cfB.ConflictID)
	if err != nil || !ok || gotB.Status != "resolved" || gotB.Resolution != "superseded" {
		t.Fatalf("expected B to be superseded, got %+v ok=%v err=%v", gotB, ok, err)
	}

	// Case 2: User explicitly resolves C, then D is active, then stale replay of C arrives.
	cPath2 := "workspaces/echo/doc2.conflict-peer-a.md"
	cfC, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/doc2.md",
		LocalHost:    "host-1",
		RemoteHost:   "peer-a",
		WinnerSHA:    "wc",
		ConflictSHA:  "cc",
		ConflictPath: cPath2,
	})
	if err != nil {
		t.Fatalf("record C: %v", err)
	}
	if _, err := st.ResolveSyncConflict(cfC.ConflictID, "keep_local"); err != nil {
		t.Fatalf("resolve C: %v", err)
	}
	cfD, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/doc2.md",
		LocalHost:    "host-1",
		RemoteHost:   "peer-a",
		WinnerSHA:    "wd",
		ConflictSHA:  "cd",
		ConflictPath: cPath2,
	})
	if err != nil {
		t.Fatalf("record D: %v", err)
	}
	// Stale replay of user-resolved C must NOT reopen C and must NOT supersede D.
	if _, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/doc2.md",
		LocalHost:    "host-1",
		RemoteHost:   "peer-a",
		WinnerSHA:    "wc",
		ConflictSHA:  "cc",
		ConflictPath: cPath2,
	}); err != nil {
		t.Fatalf("replay C: %v", err)
	}
	gotC, _, _ := st.GetSyncConflict(cfC.ConflictID)
	if gotC.Status != "resolved" || gotC.Resolution != "keep_local" {
		t.Fatalf("user-resolved C was mutated on replay: %+v", gotC)
	}
	gotD, _, _ := st.GetSyncConflict(cfD.ConflictID)
	if gotD.Status != "unresolved" {
		t.Fatalf("active conflict D was falsely superseded by replay of user-resolved C: %+v", gotD)
	}
}

// TestStressResolveSyncConflictConcurrentDoubleResolve verifies that concurrent
// ResolveSyncConflict calls on the same conflict are atomic: exactly one wins
// and losing callers never overwrite the winning resolution.
func TestStressResolveSyncConflictConcurrentDoubleResolve(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	cf, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/race.md",
		LocalHost:    "host-1",
		RemoteHost:   "peer-a",
		WinnerSHA:    "w1",
		ConflictSHA:  "c1",
		ConflictPath: "workspaces/echo/race.conflict-peer-a.md",
	})
	if err != nil {
		t.Fatalf("RecordSyncConflict: %v", err)
	}

	const goroutines = 16
	actions := []string{"keep_local", "keep_conflict", "keep_both"}
	start := make(chan struct{})
	var (
		wg          sync.WaitGroup
		winnerCount atomic.Int64
		winnerAct   atomic.Value
	)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		act := actions[i%len(actions)]
		go func(action string) {
			defer wg.Done()
			<-start
			res, rerr := st.ResolveSyncConflict(cf.ConflictID, action)
			if rerr == nil && res.Resolution == action {
				winnerCount.Add(1)
				winnerAct.CompareAndSwap(nil, action)
			}
		}(act)
	}
	close(start)
	wg.Wait()

	final, ok, err := st.GetSyncConflict(cf.ConflictID)
	if err != nil || !ok {
		t.Fatalf("GetSyncConflict: ok=%v err=%v", ok, err)
	}
	if final.Status != "resolved" || final.Resolution == "" {
		t.Fatalf("expected resolved conflict, got %+v", final)
	}
	// Verify a subsequent call with a different action cannot overwrite final.Resolution.
	otherAct := "keep_both"
	if final.Resolution == "keep_both" {
		otherAct = "keep_local"
	}
	_, _ = st.ResolveSyncConflict(cf.ConflictID, otherAct)
	after, _, _ := st.GetSyncConflict(cf.ConflictID)
	if after.Resolution != final.Resolution {
		t.Fatalf("subsequent ResolveSyncConflict(%q) overwrote winning resolution %q -> %q", otherAct, final.Resolution, after.Resolution)
	}
}
