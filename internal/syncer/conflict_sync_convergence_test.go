package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncerHeterogeneousOldNewConflictResolutionConvergence(t *testing.T) {
	t.Parallel()
	dirNew := t.TempDir()
	dirOld := t.TempDir()

	storeNew, err := state.NewStore(filepath.Join(dirNew, "new.db"))
	if err != nil {
		t.Fatalf("NewStore new: %v", err)
	}
	defer storeNew.Close()
	_ = storeNew.SetMeta("sync_host_id", "host-new")

	storeOld, err := state.NewStore(filepath.Join(dirOld, "old.db"))
	if err != nil {
		t.Fatalf("NewStore old: %v", err)
	}
	defer storeOld.Close()
	_ = storeOld.SetMeta("sync_host_id", "host-old")

	cf, err := storeNew.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/note.md",
		LocalHost:    "host-new",
		RemoteHost:   "host-old",
		WinnerHost:   "host-new",
		ConflictHost: "host-old",
		WinnerSHA:    "sha-win",
		ConflictSHA:  "sha-old",
		ConflictPath: "workspaces/ops/note.conflict-host-old.md",
	})
	if err != nil {
		t.Fatalf("RecordSyncConflict: %v", err)
	}
	if _, err := storeNew.ResolveSyncConflictBy(cf.ConflictID, "keep_local", "host-new"); err != nil {
		t.Fatalf("ResolveSyncConflictBy: %v", err)
	}

	// Simulated legacy peer: ignores afterConflictResAt and ConflictResolutions.
	type legacySyncDelta struct {
		Messages      []state.SyncMessageRow `json:"messages,omitempty"`
		NextMsgCursor int64                  `json:"nextMsgCursor"`
	}
	var oldPostCount atomic.Int32
	muxOld := http.NewServeMux()
	muxOld.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		afterMsg, _ := strconv.ParseInt(q.Get("afterMsgId"), 10, 64)
		msgs, nextMsg, err := storeOld.ExportMessagesSinceExcludingOrigin(afterMsg, 1000, q.Get("excludeOrigin"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(legacySyncDelta{Messages: msgs, NextMsgCursor: nextMsg})
	})
	muxOld.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		oldPostCount.Add(1)
		var d legacySyncDelta
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	srvOld := httptest.NewServer(muxOld)
	defer srvOld.Close()

	svcNew := NewWithStore(&config.HubConfig{ProjectRoot: dirNew}, storeNew)
	ctx := context.Background()

	// 4 consecutive sync rounds against legacy peer: round 1 pushes delta, rounds 2..4 do 0 POSTs.
	for round := 1; round <= 4; round++ {
		postsBefore := oldPostCount.Load()
		if _, _, _, _, err := svcNew.pullDelta(ctx, srvOld.Client(), srvOld.URL, "", "host-old"); err != nil {
			t.Fatalf("round %d pullDelta: %v", round, err)
		}
		if _, _, _, err := svcNew.pushDelta(ctx, srvOld.Client(), srvOld.URL, "", "host-old"); err != nil {
			t.Fatalf("round %d pushDelta: %v", round, err)
		}
		if round == 1 && oldPostCount.Load()-postsBefore != 1 {
			t.Fatalf("round 1: expected 1 POST, got %d", oldPostCount.Load()-postsBefore)
		}
		if round >= 2 {
			if got := oldPostCount.Load() - postsBefore; got != 0 {
				t.Fatalf("round %d: expected 0 POSTs after convergence, got %d", round, got)
			}
		}
	}
}

func TestSyncerConflictResolutionMultiNodeConvergenceAndCleanup(t *testing.T) {
	t.Parallel()
	type nodeEnv struct {
		id    string
		dir   string
		store *state.Store
		svc   *Syncer
		srv   *httptest.Server
		posts atomic.Int32
		gets  atomic.Int32
	}
	makeNode := func(id string) *nodeEnv {
		dir := t.TempDir()
		st, err := state.NewStore(filepath.Join(dir, id+".db"))
		if err != nil {
			t.Fatalf("NewStore %s: %v", id, err)
		}
		_ = st.SetMeta("sync_host_id", id)
		n := &nodeEnv{id: id, dir: dir, store: st, svc: NewWithStore(&config.HubConfig{ProjectRoot: dir}, st)}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			res, next, err := st.ExportSyncConflictResolutionsSinceExcludingOrigin(q.Get("afterConflictResAt"), 1000, q.Get("excludeOrigin"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			n.gets.Add(int32(len(res)))
			_ = json.NewEncoder(w).Encode(state.SyncDelta{
				ConflictResolutions:   res,
				NextConflictResCursor: next,
			})
		})
		mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
			n.posts.Add(1)
			var d state.SyncDelta
			if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			imp, err := st.ImportSyncDelta(d)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if len(imp.AppliedConflictResolutions) > 0 {
				CleanupResolvedConflictCopies(dir, st, imp.AppliedConflictResolutions)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "conflictResolutionsSynced": imp.ConflictResolutionsSynced})
		})
		n.srv = httptest.NewServer(mux)
		t.Cleanup(func() {
			n.srv.Close()
			_ = st.Close()
		})
		return n
	}

	nodeA := makeNode("host-a")
	nodeB := makeNode("host-b")
	nodeC := makeNode("host-c")

	// Seed the same conflict cf1 on A, B, C (and its .conflict-* copy on disk on all 3).
	relMain := "workspaces/ops/note.md"
	relCopy1 := "workspaces/ops/note.conflict-host-b.md"
	var cf1 state.SyncConflict
	for _, n := range []*nodeEnv{nodeA, nodeB, nodeC} {
		mustWriteFile(t, filepath.Join(n.dir, filepath.FromSlash(relMain)), "winner content")
		mustWriteFile(t, filepath.Join(n.dir, filepath.FromSlash(relCopy1)), "conflict copy 1")
		var err error
		cf1, err = n.store.RecordSyncConflict(state.SyncConflict{
			Path:         relMain,
			LocalHost:    n.id,
			RemoteHost:   "host-b",
			WinnerHost:   "host-a",
			ConflictHost: "host-b",
			WinnerSHA:    "sha-win-1",
			ConflictSHA:  "sha-copy-1",
			ConflictPath: relCopy1,
		})
		if err != nil {
			t.Fatalf("RecordSyncConflict %s: %v", n.id, err)
		}
	}

	// Seed a second conflict cfKeepBoth on A and B.
	relCopyBoth := "workspaces/ops/both.conflict-host-b.md"
	var cfBoth state.SyncConflict
	for _, n := range []*nodeEnv{nodeA, nodeB} {
		mustWriteFile(t, filepath.Join(n.dir, "workspaces/ops/both.md"), "winner both")
		mustWriteFile(t, filepath.Join(n.dir, filepath.FromSlash(relCopyBoth)), "copy both")
		var err error
		cfBoth, err = n.store.RecordSyncConflict(state.SyncConflict{
			Path:         "workspaces/ops/both.md",
			LocalHost:    n.id,
			RemoteHost:   "host-b",
			WinnerHost:   "host-a",
			ConflictHost: "host-b",
			WinnerSHA:    "sha-both-w",
			ConflictSHA:  "sha-both-c",
			ConflictPath: relCopyBoth,
		})
		if err != nil {
			t.Fatalf("RecordSyncConflict both %s: %v", n.id, err)
		}
	}

	// Seed a third conflict cfMissing on A and B; archive on A as missing_copy (must NOT propagate to B).
	relCopyMissing := "workspaces/ops/missing.conflict-host-b.md"
	mustWriteFile(t, filepath.Join(nodeB.dir, filepath.FromSlash(relCopyMissing)), "intact on B")
	var cfMissing state.SyncConflict
	for _, n := range []*nodeEnv{nodeA, nodeB} {
		var err error
		cfMissing, err = n.store.RecordSyncConflict(state.SyncConflict{
			Path:         "workspaces/ops/missing.md",
			LocalHost:    n.id,
			RemoteHost:   "host-b",
			WinnerHost:   "host-a",
			ConflictHost: "host-b",
			WinnerSHA:    "sha-miss-w",
			ConflictSHA:  "sha-miss-c",
			ConflictPath: relCopyMissing,
		})
		if err != nil {
			t.Fatalf("RecordSyncConflict missing %s: %v", n.id, err)
		}
	}
	if _, err := nodeA.store.RunStorageMaintenance(context.Background(), state.StorageMaintenanceOptions{
		ProjectRoot:       nodeA.dir,
		SkipWALCheckpoint: true,
		SkipOptimize:      true,
	}); err != nil {
		t.Fatalf("RunStorageMaintenance A: %v", err)
	}

	// Resolve cf1 (keep_local) and cfBoth (keep_both) on A.
	if _, err := ResolveConflict(nodeA.dir, nodeA.id, nodeA.store, cf1.ConflictID, "keep_local"); err != nil {
		t.Fatalf("ResolveConflict cf1: %v", err)
	}
	if _, err := ResolveConflict(nodeA.dir, nodeA.id, nodeA.store, cfBoth.ConflictID, "keep_both"); err != nil {
		t.Fatalf("ResolveConflict cfBoth: %v", err)
	}

	ctx := context.Background()
	syncPair := func(x, y *nodeEnv) {
		if _, _, _, _, err := x.svc.pullDelta(ctx, y.srv.Client(), y.srv.URL, "", y.id); err != nil {
			t.Fatalf("%s pull %s: %v", x.id, y.id, err)
		}
		if _, _, _, err := x.svc.pushDelta(ctx, y.srv.Client(), y.srv.URL, "", y.id); err != nil {
			t.Fatalf("%s push %s: %v", x.id, y.id, err)
		}
		if _, _, _, _, err := y.svc.pullDelta(ctx, x.srv.Client(), x.srv.URL, "", x.id); err != nil {
			t.Fatalf("%s pull %s: %v", y.id, x.id, err)
		}
		if _, _, _, err := y.svc.pushDelta(ctx, x.srv.Client(), x.srv.URL, "", x.id); err != nil {
			t.Fatalf("%s push %s: %v", y.id, x.id, err)
		}
	}

	// First verify 2-node A <-> B converges in 1 round (round 2+ = strictly 0 POSTs and 0 GETs).
	for round := 1; round <= 3; round++ {
		pA, pB := nodeA.posts.Load(), nodeB.posts.Load()
		gA, gB := nodeA.gets.Load(), nodeB.gets.Load()
		syncPair(nodeA, nodeB)
		if round >= 2 {
			if nodeA.posts.Load()-pA != 0 || nodeB.posts.Load()-pB != 0 ||
				nodeA.gets.Load()-gA != 0 || nodeB.gets.Load()-gB != 0 {
				t.Fatalf("2-node round %d: expected zero transfers after convergence, got posts=(%d,%d) gets=(%d,%d)",
					round, nodeA.posts.Load()-pA, nodeB.posts.Load()-pB, nodeA.gets.Load()-gA, nodeB.gets.Load()-gB)
			}
		}
	}

	// Next verify transitive 3-node propagation A -> B -> C converges with 0 transfers once B's pull cursor from C catches up.
	for round := 1; round <= 4; round++ {
		pA, pB, pC := nodeA.posts.Load(), nodeB.posts.Load(), nodeC.posts.Load()
		gA, gB, gC := nodeA.gets.Load(), nodeB.gets.Load(), nodeC.gets.Load()
		syncPair(nodeA, nodeB)
		syncPair(nodeB, nodeC)
		if round >= 2 && (nodeA.posts.Load()-pA != 0 || nodeB.posts.Load()-pB != 0 || nodeC.posts.Load()-pC != 0) {
			t.Fatalf("3-node round %d: expected zero POSTs after convergence, got posts=(%d,%d,%d)",
				round, nodeA.posts.Load()-pA, nodeB.posts.Load()-pB, nodeC.posts.Load()-pC)
		}
		if round >= 3 {
			if nodeA.gets.Load()-gA != 0 || nodeB.gets.Load()-gB != 0 || nodeC.gets.Load()-gC != 0 {
				t.Fatalf("3-node round %d: expected zero GET exports after convergence, got gets=(%d,%d,%d)",
					round, nodeA.gets.Load()-gA, nodeB.gets.Load()-gB, nodeC.gets.Load()-gC)
			}
		}
	}

	// Verify cf1 resolved and .conflict-* file cleaned up on both B and C (transitive A -> B -> C).
	for _, n := range []*nodeEnv{nodeB, nodeC} {
		got, ok, err := n.store.GetSyncConflict(cf1.ConflictID)
		if err != nil || !ok {
			t.Fatalf("%s GetSyncConflict(cf1): ok=%v err=%v", n.id, ok, err)
		}
		if got.Status != "resolved" || got.Resolution != "keep_local" || got.ResolvedBy != "host-a" {
			t.Fatalf("%s cf1 = %+v, want resolved/keep_local/host-a", n.id, got)
		}
		if _, err := os.Stat(filepath.Join(n.dir, filepath.FromSlash(relCopy1))); !os.IsNotExist(err) {
			t.Fatalf("%s expected %s removed on disk, stat err=%v", n.id, relCopy1, err)
		}
	}

	// Verify cfBoth resolved on B and its .conflict-* copy is PRESERVED on disk.
	gotBoth, ok, err := nodeB.store.GetSyncConflict(cfBoth.ConflictID)
	if err != nil || !ok || gotBoth.Status != "resolved" || gotBoth.Resolution != "keep_both" {
		t.Fatalf("B cfBoth = %+v ok=%v err=%v", gotBoth, ok, err)
	}
	if _, err := os.Stat(filepath.Join(nodeB.dir, filepath.FromSlash(relCopyBoth))); err != nil {
		t.Fatalf("B expected keep_both copy preserved on disk: %v", err)
	}

	// Verify missing_copy on A did NOT propagate to B (B's intact copy remains unresolved).
	gotMissingB, ok, err := nodeB.store.GetSyncConflict(cfMissing.ConflictID)
	if err != nil || !ok || gotMissingB.Status != "unresolved" {
		t.Fatalf("B cfMissing should remain unresolved, got %+v ok=%v err=%v", gotMissingB, ok, err)
	}
	if _, err := os.Stat(filepath.Join(nodeB.dir, filepath.FromSlash(relCopyMissing))); err != nil {
		t.Fatalf("B cfMissing disk copy must remain intact: %v", err)
	}

	// Verify shared conflict_path protection: resolving an older conflict must NOT delete a
	// copy file now referenced by a newer unresolved conflict on the peer.
	sharedCopy := "workspaces/ops/shared.conflict-host-b.md"
	mustWriteFile(t, filepath.Join(nodeB.dir, filepath.FromSlash(sharedCopy)), "newer copy payload")
	oldShared, err := nodeB.store.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/shared.md",
		LocalHost:    "host-b",
		RemoteHost:   "host-b",
		WinnerSHA:    "sw1",
		ConflictSHA:  "sc1",
		ConflictPath: sharedCopy,
	})
	if err != nil {
		t.Fatalf("RecordSyncConflict oldShared: %v", err)
	}
	if _, err := nodeB.store.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/shared.md",
		LocalHost:    "host-b",
		RemoteHost:   "host-b",
		WinnerSHA:    "sw2",
		ConflictSHA:  "sc2",
		ConflictPath: sharedCopy,
	}); err != nil {
		t.Fatalf("RecordSyncConflict newShared: %v", err)
	}
	applied, err := nodeB.store.ImportSyncConflictResolutions([]state.SyncConflictResolution{{
		ConflictID:   oldShared.ConflictID,
		Path:         "workspaces/ops/shared.md",
		ConflictPath: sharedCopy,
		Resolution:   "keep_local",
		ResolvedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		ResolvedBy:   "host-a",
	}})
	if err != nil {
		t.Fatalf("ImportSyncConflictResolutions shared: %v", err)
	}
	if removed := CleanupResolvedConflictCopies(nodeB.dir, nodeB.store, applied); removed != 0 {
		t.Fatalf("expected 0 files removed when shared copy is owned by newer unresolved conflict, got %d", removed)
	}
	if _, err := os.Stat(filepath.Join(nodeB.dir, filepath.FromSlash(sharedCopy))); err != nil {
		t.Fatalf("shared copy file must still exist on disk: %v", err)
	}
}

func TestRemoteWinsConflictWriteFailureDoesNotRecordGhostConflict(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := state.NewStore(filepath.Join(root, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	rel := "workspaces/ops/doc.md"
	mainAbs := filepath.Join(root, filepath.FromSlash(rel))
	mustWriteFile(t, mainAbs, "local v1")

	localSum := sha256HexBytes([]byte("local v1"))
	localVC := VectorClock{"host-a": 1}
	if err := store.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    localSum,
		Size:      int64(len("local v1")),
		MTimeUnix: time.Now().Add(-10 * time.Second).Unix(),
		VCJSON:    localVC.MarshalJSONString(),
		UpdatedBy: "host-a",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertSyncFile: %v", err)
	}

	// Block the conflict copy target path by placing a directory there so atomicWriteFile fails with EISDIR.
	conflictRel := conflictRelPath(rel, "host-a")
	conflictAbs := filepath.Join(root, filepath.FromSlash(conflictRel))
	if err := os.MkdirAll(conflictAbs, 0o755); err != nil {
		t.Fatalf("MkdirAll blocker: %v", err)
	}

	remoteData := []byte("remote winner v2")
	remoteEntry := FileEntry{
		Path:        rel,
		Size:        int64(len(remoteData)),
		ModTimeUnix: time.Now().Unix(),
		SHA256:      sha256HexBytes(remoteData),
		VC:          VectorClock{"host-b": 2},
		UpdatedBy:   "host-b",
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	applied, cp, err := ApplyRemoteFileEntry(root, "host-a", store, remoteEntry, func() ([]byte, error) {
		return remoteData, nil
	})
	if err == nil {
		t.Fatalf("expected error when conflict copy write fails, got applied=%v conflictPath=%q", applied, cp)
	}
	// Main file must NOT be overwritten when conflict backup fails.
	gotMain, rErr := os.ReadFile(mainAbs)
	if rErr != nil || string(gotMain) != "local v1" {
		t.Fatalf("main file = %q err=%v, want untouched local v1", string(gotMain), rErr)
	}
	// No ghost sync_conflicts row may be recorded.
	conflicts, lErr := store.ListSyncConflicts(true)
	if lErr != nil || len(conflicts) != 0 {
		t.Fatalf("expected 0 ghost sync_conflicts, got %d (err=%v): %+v", len(conflicts), lErr, conflicts)
	}

	// Also verify WriteSyncedFile fails cleanly without swallowing atomicWriteFile errors.
	legacyBlocker := filepath.Join(root, filepath.FromSlash(conflictRelPath(rel, "local")))
	if err := os.MkdirAll(legacyBlocker, 0o755); err != nil {
		t.Fatalf("MkdirAll legacy blocker: %v", err)
	}
	if _, wErr := WriteSyncedFile(root, rel, "host-b", remoteData, time.Now().Add(time.Minute)); wErr == nil {
		t.Fatalf("expected WriteSyncedFile error when conflict copy path is blocked")
	}
}

func TestConflictHostAndWinnerHostAttribution(t *testing.T) {
	t.Parallel()
	t.Run("remote_wins", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		store, err := state.NewStore(filepath.Join(root, "hub.db"))
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		defer store.Close()

		rel := "workspaces/ops/spec.md"
		mustWriteFile(t, filepath.Join(root, filepath.FromSlash(rel)), "local old draft")
		if err := store.UpsertSyncFile(state.SyncFileRecord{
			Path:      rel,
			SHA256:    sha256HexBytes([]byte("local old draft")),
			Size:      int64(len("local old draft")),
			MTimeUnix: time.Now().Add(-30 * time.Second).Unix(),
			VCJSON:    VectorClock{"mac-local": 1}.MarshalJSONString(),
			UpdatedBy: "mac-local",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("UpsertSyncFile: %v", err)
		}

		remoteBytes := []byte("remote winner draft")
		applied, cp, err := ApplyRemoteFileEntry(root, "mac-local", store, FileEntry{
			Path:        rel,
			Size:        int64(len(remoteBytes)),
			ModTimeUnix: time.Now().Unix(),
			SHA256:      sha256HexBytes(remoteBytes),
			VC:          VectorClock{"linux-remote": 2},
			UpdatedBy:   "linux-remote",
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}, func() ([]byte, error) { return remoteBytes, nil })
		if err != nil || !applied || cp == "" {
			t.Fatalf("ApplyRemoteFileEntry: applied=%v cp=%q err=%v", applied, cp, err)
		}

		list, err := store.ListSyncConflicts(false)
		if err != nil || len(list) != 1 {
			t.Fatalf("ListSyncConflicts: len=%d err=%v", len(list), err)
		}
		got := list[0]
		if got.WinnerHost != "linux-remote" {
			t.Fatalf("WinnerHost = %q, want linux-remote", got.WinnerHost)
		}
		if got.ConflictHost != "mac-local" {
			t.Fatalf("ConflictHost = %q, want mac-local", got.ConflictHost)
		}
		if got.RemoteHost != "linux-remote" {
			t.Fatalf("RemoteHost (compat) = %q, want linux-remote", got.RemoteHost)
		}
		if !strings.Contains(got.ConflictPath, ".conflict-mac-local.") {
			t.Fatalf("ConflictPath = %q, expected .conflict-mac-local.", got.ConflictPath)
		}
	})

	t.Run("local_wins", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		store, err := state.NewStore(filepath.Join(root, "hub.db"))
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		defer store.Close()

		rel := "workspaces/ops/spec.md"
		mustWriteFile(t, filepath.Join(root, filepath.FromSlash(rel)), "local winner draft")
		if err := store.UpsertSyncFile(state.SyncFileRecord{
			Path:      rel,
			SHA256:    sha256HexBytes([]byte("local winner draft")),
			Size:      int64(len("local winner draft")),
			MTimeUnix: time.Now().Unix(),
			VCJSON:    VectorClock{"mac-local": 3}.MarshalJSONString(),
			UpdatedBy: "mac-local",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("UpsertSyncFile: %v", err)
		}

		remoteBytes := []byte("remote losing draft")
		applied, cp, err := ApplyRemoteFileEntry(root, "mac-local", store, FileEntry{
			Path:        rel,
			Size:        int64(len(remoteBytes)),
			ModTimeUnix: time.Now().Add(-30 * time.Second).Unix(),
			SHA256:      sha256HexBytes(remoteBytes),
			VC:          VectorClock{"linux-remote": 1},
			UpdatedBy:   "linux-remote",
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}, func() ([]byte, error) { return remoteBytes, nil })
		if err != nil || applied || cp == "" {
			t.Fatalf("ApplyRemoteFileEntry: applied=%v cp=%q err=%v", applied, cp, err)
		}

		list, err := store.ListSyncConflicts(false)
		if err != nil || len(list) != 1 {
			t.Fatalf("ListSyncConflicts: len=%d err=%v", len(list), err)
		}
		got := list[0]
		if got.WinnerHost != "mac-local" {
			t.Fatalf("WinnerHost = %q, want mac-local", got.WinnerHost)
		}
		if got.ConflictHost != "linux-remote" {
			t.Fatalf("ConflictHost = %q, want linux-remote", got.ConflictHost)
		}
		if got.RemoteHost != "linux-remote" {
			t.Fatalf("RemoteHost = %q, want linux-remote", got.RemoteHost)
		}
	})
}

func TestReadConflictDetailMarksMissingConflictCopy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := state.NewStore(filepath.Join(root, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	relMain := "workspaces/ops/note.md"
	relCopy := "workspaces/ops/note.conflict-peer.md"
	mustWriteFile(t, filepath.Join(root, filepath.FromSlash(relMain)), "main body")
	mustWriteFile(t, filepath.Join(root, filepath.FromSlash(relCopy)), "copy body")

	cf, err := store.RecordSyncConflict(state.SyncConflict{
		Path:         relMain,
		LocalHost:    "host-a",
		RemoteHost:   "host-b",
		WinnerHost:   "host-a",
		ConflictHost: "host-b",
		WinnerSHA:    "w1",
		ConflictSHA:  "c1",
		ConflictPath: relCopy,
	})
	if err != nil {
		t.Fatalf("RecordSyncConflict: %v", err)
	}

	present := ReadConflictDetail(root, cf, true)
	if present.LocalMissing || present.ConflictMissing {
		t.Fatalf("expected both files present, got localMissing=%v conflictMissing=%v", present.LocalMissing, present.ConflictMissing)
	}
	if present.ConflictPreview != "copy body" {
		t.Fatalf("ConflictPreview = %q, want copy body", present.ConflictPreview)
	}

	if err := os.Remove(filepath.Join(root, filepath.FromSlash(relCopy))); err != nil {
		t.Fatalf("Remove copy: %v", err)
	}
	missing := ReadConflictDetail(root, cf, true)
	if missing.LocalMissing {
		t.Fatalf("expected LocalMissing=false")
	}
	if !missing.ConflictMissing {
		t.Fatalf("expected ConflictMissing=true after disk removal")
	}
	if missing.ConflictPreview != "" {
		t.Fatalf("expected empty ConflictPreview when missing, got %q", missing.ConflictPreview)
	}

	if _, err := ResolveConflict(root, "host-a", store, cf.ConflictID, "keep_conflict"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist when resolving missing copy with keep_conflict, got %v", err)
	}
}

func TestReadSyncedFileForPushDetectsAppendedFileAndSkipsStaleVC(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := state.NewStore(filepath.Join(root, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	rel := "workspaces/ops/app.log"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	mustWriteFile(t, abs, "line1\n")

	m1, err := BuildManifestWithStore(root, "host-a", store, false)
	if err != nil {
		t.Fatalf("BuildManifestWithStore 1: %v", err)
	}
	if len(m1.Files) != 1 {
		t.Fatalf("expected 1 file in manifest, got %d", len(m1.Files))
	}
	entry := m1.Files[0]
	if entry.VC["host-a"] != 1 {
		t.Fatalf("expected initial VC host-a=1, got %+v", entry.VC)
	}

	// Unmodified file must read cleanly even within the same second.
	if data, out, err := readSyncedFileForPush(root, entry); err != nil || string(data) != "line1\n" || out.VC["host-a"] != 1 {
		t.Fatalf("unchanged readSyncedFileForPush failed: data=%q vc=%+v err=%v", string(data), out.VC, err)
	}

	// Append to file after BuildManifest: must NOT return mutated content with stale VC=1.
	mustWriteFile(t, abs, "line1\nline2\n")
	if _, _, err := readSyncedFileForPush(root, entry); !errors.Is(err, ErrSyncFileChangedDuringPush) {
		t.Fatalf("expected ErrSyncFileChangedDuringPush on append, got %v", err)
	}

	// Same-size in-place overwrite must also be rejected rather than pushed under stale VC=1.
	mustWriteFile(t, abs, "LINE1\n")
	if _, _, err := readSyncedFileForPush(root, entry); !errors.Is(err, ErrSyncFileChangedDuringPush) {
		t.Fatalf("expected ErrSyncFileChangedDuringPush on same-size edit, got %v", err)
	}

	// End-to-end pushFilesAgainstManifest: skips pushing stale VC, invalidates manifest cache,
	// and subsequent BuildManifestWithStore increments VC to 2 and pushes cleanly.
	mustWriteFile(t, abs, "line1\nline2\n")
	var putCount atomic.Int32
	var lastPushedVC string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		putCount.Add(1)
		lastPushedVC = r.URL.Query().Get("vc")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, store)
	pushed1, _, err := svc.pushFilesAgainstManifest(context.Background(), srv.Client(), srv.URL, "", "host-a", store, m1, Manifest{})
	if err != nil {
		t.Fatalf("pushFilesAgainstManifest 1: %v", err)
	}
	if pushed1 != 0 || putCount.Load() != 0 {
		t.Fatalf("expected 0 PUTs when file mutated after BuildManifest, got pushed=%d puts=%d", pushed1, putCount.Load())
	}

	m2, err := BuildManifestWithStore(root, "host-a", store, false)
	if err != nil {
		t.Fatalf("BuildManifestWithStore 2: %v", err)
	}
	if len(m2.Files) != 1 || m2.Files[0].VC["host-a"] != 2 {
		t.Fatalf("expected VC incremented to 2 on next manifest, got %+v", m2.Files)
	}
	pushed2, _, err := svc.pushFilesAgainstManifest(context.Background(), srv.Client(), srv.URL, "", "host-a", store, m2, Manifest{})
	if err != nil {
		t.Fatalf("pushFilesAgainstManifest 2: %v", err)
	}
	if pushed2 != 1 || putCount.Load() != 1 || !strings.Contains(lastPushedVC, `"host-a":2`) {
		t.Fatalf("expected 1 PUT with VC host-a=2, got pushed=%d puts=%d vc=%q", pushed2, putCount.Load(), lastPushedVC)
	}
}

func mustWriteFile(t *testing.T, abs, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("MkdirAll %s: %v", abs, err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile %s: %v", abs, err)
	}
}
