package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type r19HTTPCounters struct {
	manifestGET    atomic.Int64
	manifestGET304 atomic.Int64
	portableGET    atomic.Int64
	portableGET304 atomic.Int64
	portablePOST   atomic.Int64
	fileGET        atomic.Int64
	filePUT        atomic.Int64
	deltaGET       atomic.Int64
	deltaPOST      atomic.Int64
}

func (c *r19HTTPCounters) reset() {
	c.manifestGET.Store(0)
	c.manifestGET304.Store(0)
	c.portableGET.Store(0)
	c.portableGET304.Store(0)
	c.portablePOST.Store(0)
	c.fileGET.Store(0)
	c.filePUT.Store(0)
	c.deltaGET.Store(0)
	c.deltaPOST.Store(0)
}

type r19PeerNode struct {
	id       string
	dir      string
	cfg      *config.HubConfig
	st       *state.Store
	svc      *Syncer
	srv      *httptest.Server
	counters r19HTTPCounters
}

func newR19PeerNode(t *testing.T, id string, bots int) *r19PeerNode {
	t.Helper()
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore(%s): %v", id, err)
	}
	_ = st.SetMeta("sync_host_id", id)
	botCfgs := make([]config.BotConfig, 0, bots)
	for b := 0; b < bots; b++ {
		bid := fmt.Sprintf("bot-%02d", b)
		botCfgs = append(botCfgs, config.BotConfig{
			ID:        bid,
			Name:      "Bot " + bid,
			Workspace: filepath.Join(dir, "workspaces", bid),
			Harness:   "opencode",
			Model:     "gpt-5",
		})
	}
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		SharedDir:      filepath.Join(dir, "workspaces", "_shared"),
		DefaultHarness: "opencode",
		Bots:           botCfgs,
	}
	if err := RebuildWorkspaceGlue(cfg); err != nil {
		t.Fatalf("RebuildWorkspaceGlue(%s): %v", id, err)
	}
	svc := NewWithStore(cfg, st)
	n := &r19PeerNode{id: id, dir: dir, cfg: cfg, st: st, svc: svc}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		n.counters.portableGET.Add(1)
		snap, err := n.svc.ExportPortableCoalesced(func(hostID string) config.PortableBundle {
			return config.ExportPortable(n.cfg, hostID)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if snap.ETag != "" {
			w.Header().Set("ETag", snap.ETag)
			if strings.TrimSpace(r.Header.Get("If-None-Match")) == snap.ETag {
				n.counters.portableGET304.Add(1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(snap.JSONBytes)
	})
	mux.HandleFunc("POST /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		n.counters.portablePOST.Add(1)
		bodyReader, err := maybeGunzipRequest(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer bodyReader.Close()
		var b config.PortableBundle
		if err := json.NewDecoder(bodyReader).Decode(&b); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		changed, _, _, err := config.ApplyPortable(n.cfg, b)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed})
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, r *http.Request) {
		n.counters.manifestGET.Add(1)
		includeMedia := r.URL.Query().Get("media") == "1"
		snap, err := n.svc.BuildManifestSnapshotCoalesced(n.dir, n.st, includeMedia)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if snap.ETag != "" {
			w.Header().Set("ETag", snap.ETag)
			if strings.TrimSpace(r.Header.Get("If-None-Match")) == snap.ETag {
				n.counters.manifestGET304.Add(1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		raw, err := snap.JSONBytes()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		n.counters.fileGET.Add(1)
		rel := r.URL.Query().Get("path")
		rc, _, err := n.svc.OpenSyncedFile(n.dir, rel, n.st)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer rc.Close()
		_, _ = io.Copy(w, rc)
	})
	mux.HandleFunc("PUT /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		n.counters.filePUT.Add(1)
		q := r.URL.Query()
		rel := q.Get("path")
		host := q.Get("host")
		mtimeUnix, _ := strconv.ParseInt(q.Get("mtime"), 10, 64)
		deleted := q.Get("deleted") == "1"
		sha := q.Get("sha256")
		vc := ParseVectorClock(q.Get("vc"))

		var data []byte
		if !deleted {
			bodyReader, err := maybeGunzipRequest(r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer bodyReader.Close()
			var rErr error
			data, rErr = io.ReadAll(bodyReader)
			if rErr != nil {
				http.Error(w, rErr.Error(), http.StatusBadRequest)
				return
			}
		}
		entry := FileEntry{
			Path:        rel,
			Size:        int64(len(data)),
			ModTimeUnix: mtimeUnix,
			SHA256:      sha,
			Deleted:     deleted,
			VC:          vc,
			UpdatedBy:   host,
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}
		applied, conflictPath, err := ApplyRemoteFileEntry(n.dir, n.svc.HostID(), n.st, entry, func() ([]byte, error) {
			return data, nil
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if applied || conflictPath != "" {
			n.svc.InvalidateManifestCache()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"applied": applied, "conflictPath": conflictPath})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		n.counters.deltaGET.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state.SyncDelta{})
	})
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		n.counters.deltaPOST.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesInserted": 0, "routineRunsInserted": 0, "sessionsSynced": 0})
	})

	n.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		n.srv.Close()
		_ = n.st.Close()
	})
	return n
}

func maybeGunzipRequest(r *http.Request) (io.ReadCloser, error) {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		return gzip.NewReader(r.Body)
	}
	return r.Body, nil
}

// seedWorkspaceTree creates bots * subdirsPerBot * filesPerSubdir files and
// backdates directory/file mtimes by 10s so directories qualify for the
// directory-mtime listing cache just like steady-state production workspaces.
func seedWorkspaceTree(t *testing.T, root string, bots, subdirsPerBot, filesPerSubdir int) []string {
	t.Helper()
	payload := bytes.Repeat([]byte("pebble-r19-e2e-workspace-content\n"), 16)
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	rels := make([]string, 0, bots*subdirsPerBot*filesPerSubdir)
	dirs := make([]string, 0, bots*(subdirsPerBot+1)+1)
	wsRoot := filepath.Join(root, "workspaces")
	dirs = append(dirs, wsRoot)

	for b := 0; b < bots; b++ {
		botDir := filepath.Join(wsRoot, fmt.Sprintf("bot-%02d", b))
		dirs = append(dirs, botDir)
		for s := 0; s < subdirsPerBot; s++ {
			subDir := filepath.Join(botDir, fmt.Sprintf("sub-%02d", s))
			if err := os.MkdirAll(subDir, 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			dirs = append(dirs, subDir)
			for f := 0; f < filesPerSubdir; f++ {
				name := fmt.Sprintf("doc-%03d.md", f)
				abs := filepath.Join(subDir, name)
				if err := os.WriteFile(abs, payload, 0o644); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
				_ = os.Chtimes(abs, past, past)
				rels = append(rels, fmt.Sprintf("workspaces/bot-%02d/sub-%02d/%s", b, s, name))
			}
		}
	}
	// Backdate directories bottom-up so child writes don't bump parent mtimes.
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Chtimes(dirs[i], past, past)
	}
	return rels
}

func percentileDuration(samples []time.Duration, pct float64) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	cp := slices.Clone(samples)
	slices.Sort(cp)
	idx := int(float64(len(cp)-1) * pct)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func TestR19_DirMTimeCacheDetectsAllMutations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	dc := newManifestDirCache()
	subDir := filepath.Join(root, "workspaces", "alpha", "notes")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(subDir, "a.md")
	f2 := filepath.Join(subDir, "b.md")
	if err := os.WriteFile(f1, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Backdate files and directory so dirCache populates on the first build.
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	_ = os.Chtimes(f1, past, past)
	_ = os.Chtimes(f2, past, past)
	_ = os.Chtimes(subDir, past, past)
	_ = os.Chtimes(filepath.Join(root, "workspaces", "alpha"), past, past)

	m1, err := buildManifestWithStoreAndCache(root, "host-a", st, false, nil, dc)
	if err != nil {
		t.Fatal(err)
	}
	if len(m1.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(m1.Files))
	}
	origSHA := m1.Files[0].SHA256

	// Verify dir cache actually populated for subDir.
	mt, isDir, err := lstatDirMTimeNano(subDir)
	if err != nil || !isDir {
		t.Fatalf("lstatDirMTimeNano failed: isDir=%v err=%v", isDir, err)
	}
	if _, ok := dc.Lookup(subDir, mt, time.Now().Add(-dirMTimeCacheSafeAge).UnixNano()); !ok {
		t.Fatalf("expected subDir to be cached in manifestDirCache")
	}

	// 1) In-place file content edit (does NOT change subDir mtime on POSIX/APFS!).
	if err := os.WriteFile(f1, []byte("v2-edited-in-place"), 0o644); err != nil {
		t.Fatal(err)
	}
	m2, err := buildManifestWithStoreAndCache(root, "host-a", st, false, nil, dc)
	if err != nil {
		t.Fatal(err)
	}
	if len(m2.Files) != 2 || m2.Files[0].SHA256 == origSHA {
		t.Fatalf("in-place edit was not detected while dir mtime cache was warm: orig=%s got=%+v", origSHA, m2.Files)
	}

	// 2) New file creation.
	f3 := filepath.Join(subDir, "c.md")
	if err := os.WriteFile(f3, []byte("new-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	m3, err := buildManifestWithStoreAndCache(root, "host-a", st, false, nil, dc)
	if err != nil {
		t.Fatal(err)
	}
	if len(m3.Files) != 3 {
		t.Fatalf("expected 3 files after create, got %d", len(m3.Files))
	}

	// 3) Rename file.
	f3Renamed := filepath.Join(subDir, "c-renamed.md")
	if err := os.Rename(f3, f3Renamed); err != nil {
		t.Fatal(err)
	}
	m4, err := buildManifestWithStoreAndCache(root, "host-a", st, false, nil, dc)
	if err != nil {
		t.Fatal(err)
	}
	var sawRenamed, sawTombstone bool
	for _, fe := range m4.Files {
		if fe.Path == "workspaces/alpha/notes/c-renamed.md" && !fe.Deleted {
			sawRenamed = true
		}
		if fe.Path == "workspaces/alpha/notes/c.md" && fe.Deleted {
			sawTombstone = true
		}
	}
	if !sawRenamed || !sawTombstone {
		t.Fatalf("rename not detected cleanly: sawRenamed=%v sawTombstone=%v files=%+v", sawRenamed, sawTombstone, m4.Files)
	}

	// 4) Delete file.
	if err := os.Remove(f2); err != nil {
		t.Fatal(err)
	}
	m5, err := buildManifestWithStoreAndCache(root, "host-a", st, false, nil, dc)
	if err != nil {
		t.Fatal(err)
	}
	var sawBDeleted bool
	for _, fe := range m5.Files {
		if fe.Path == "workspaces/alpha/notes/b.md" && fe.Deleted {
			sawBDeleted = true
		}
	}
	if !sawBDeleted {
		t.Fatalf("deletion of b.md not reflected as tombstone: %+v", m5.Files)
	}
}

func TestR19_PortableShortCircuitOn304AndUnchangedHash(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	peerA := newR19PeerNode(t, "node-a", 2)
	peerB := newR19PeerNode(t, "node-b", 2)

	var applyCalls atomic.Int64
	peerA.svc.SetApplyPortableFunc(func(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
		applyCalls.Add(1)
		changed, added, updated, err := config.ApplyPortable(peerA.cfg, bundle)
		return changed, added, updated, peerA.cfg, err
	})

	// First pull: 200 OK -> applyPortable runs once.
	if _, err := peerA.svc.PullFromPeer(ctx, peerB.srv.Client(), peerB.srv.URL, ""); err != nil {
		t.Fatalf("1st PullFromPeer: %v", err)
	}
	if got := applyCalls.Load(); got != 1 {
		t.Fatalf("expected 1 applyPortable call on initial pull, got %d", got)
	}

	// Second pull: 304 Not Modified -> applyPortable MUST be skipped.
	if _, err := peerA.svc.PullFromPeer(ctx, peerB.srv.Client(), peerB.srv.URL, ""); err != nil {
		t.Fatalf("2nd PullFromPeer: %v", err)
	}
	if got := applyCalls.Load(); got != 1 {
		t.Fatalf("expected applyPortable skipped on 304 (still 1), got %d", got)
	}
	if peerB.counters.portableGET304.Load() != 1 {
		t.Fatalf("expected 1 portable 304 response, got %d", peerB.counters.portableGET304.Load())
	}

	// Mutate remote config -> new ETag -> 200 OK -> applyPortable runs again.
	peerB.cfg.Bots = append(peerB.cfg.Bots, config.BotConfig{
		ID:        "bot-new",
		Name:      "New Bot",
		Workspace: filepath.Join(peerB.dir, "workspaces", "bot-new"),
		Harness:   "opencode",
		Model:     "gpt-5",
	})
	if _, err := peerA.svc.PullFromPeer(ctx, peerB.srv.Client(), peerB.srv.URL, ""); err != nil {
		t.Fatalf("3rd PullFromPeer: %v", err)
	}
	if got := applyCalls.Load(); got != 2 {
		t.Fatalf("expected applyPortable to run after remote config change (2), got %d", got)
	}

	// Push portable: 1st push POSTs, 2nd push skips POST even across a 1s
	// wall-clock boundary when semantic portable content is unchanged.
	if _, err := peerA.svc.PushToPeer(ctx, peerB.srv.Client(), peerB.srv.URL, ""); err != nil {
		t.Fatalf("1st PushToPeer: %v", err)
	}
	if got := peerB.counters.portablePOST.Load(); got != 1 {
		t.Fatalf("expected 1 POST /api/sync/portable on 1st push, got %d", got)
	}
	time.Sleep(1100 * time.Millisecond) // archcheck:allow
	if _, err := peerA.svc.PushToPeer(ctx, peerB.srv.Client(), peerB.srv.URL, ""); err != nil {
		t.Fatalf("2nd PushToPeer: %v", err)
	}
	if got := peerB.counters.portablePOST.Load(); got != 1 {
		t.Fatalf("expected 2nd PushToPeer to skip POST /api/sync/portable (still 1), got %d", got)
	}

	// Mutate local config -> ContentHash changes -> 3rd push POSTs again.
	peerA.cfg.Bots[0].Model = "gpt-5.4"
	if _, err := peerA.svc.PushToPeer(ctx, peerB.srv.Client(), peerB.srv.URL, ""); err != nil {
		t.Fatalf("3rd PushToPeer: %v", err)
	}
	if got := peerB.counters.portablePOST.Load(); got != 2 {
		t.Fatalf("expected 3rd PushToPeer to POST after config change (2), got %d", got)
	}
}

func TestR19_SyncWithPeer_BidirectionalCorrectness(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	peerA := newR19PeerNode(t, "node-a", 2)
	peerB := newR19PeerNode(t, "node-b", 2)

	// Initial sync so both peers start from converged glue/portable state.
	if _, err := peerA.svc.SyncWithPeer(ctx, peerB.srv.Client(), peerB.srv.URL, "", "both"); err != nil {
		t.Fatalf("warmup SyncWithPeer(both): %v", err)
	}
	peerB.counters.reset()

	// Seed 5 files on A and 5 distinct files on B.
	for i := 0; i < 5; i++ {
		relA := fmt.Sprintf("workspaces/bot-00/from-a-%d.md", i)
		absA := filepath.Join(peerA.dir, filepath.FromSlash(relA))
		_ = os.MkdirAll(filepath.Dir(absA), 0o755)
		_ = os.WriteFile(absA, []byte(fmt.Sprintf("payload-a-%d", i)), 0o644)

		relB := fmt.Sprintf("workspaces/bot-01/from-b-%d.md", i)
		absB := filepath.Join(peerB.dir, filepath.FromSlash(relB))
		_ = os.MkdirAll(filepath.Dir(absB), 0o755)
		_ = os.WriteFile(absB, []byte(fmt.Sprintf("payload-b-%d", i)), 0o644)
	}
	peerB.svc.InvalidateManifestCache()

	sums, err := peerA.svc.SyncWithPeer(ctx, peerB.srv.Client(), peerB.srv.URL, "", "both")
	if err != nil {
		t.Fatalf("SyncWithPeer(both): %v", err)
	}
	if len(sums) != 2 || sums[0].Direction != "pull" || sums[1].Direction != "push" {
		t.Fatalf("unexpected summaries: %+v", sums)
	}
	if sums[0].FilesSynced != 5 || sums[1].FilesSynced != 5 {
		t.Fatalf("expected pull=5 push=5, got pull=%d push=%d", sums[0].FilesSynced, sums[1].FilesSynced)
	}
	if got := peerB.counters.manifestGET.Load(); got != 1 {
		t.Fatalf("expected exactly 1 GET /api/sync/manifest in SyncWithPeer(both), got %d", got)
	}
	// Verify all 10 files exist identically on both peers.
	for i := 0; i < 5; i++ {
		relA := fmt.Sprintf("workspaces/bot-00/from-a-%d.md", i)
		gotB, err := os.ReadFile(filepath.Join(peerB.dir, filepath.FromSlash(relA)))
		if err != nil || string(gotB) != fmt.Sprintf("payload-a-%d", i) {
			t.Fatalf("peerB missing/mismatched %s: %q (%v)", relA, gotB, err)
		}
		relB := fmt.Sprintf("workspaces/bot-01/from-b-%d.md", i)
		gotA, err := os.ReadFile(filepath.Join(peerA.dir, filepath.FromSlash(relB)))
		if err != nil || string(gotA) != fmt.Sprintf("payload-b-%d", i) {
			t.Fatalf("peerA missing/mismatched %s: %q (%v)", relB, gotA, err)
		}
	}

	// Verify invalid direction returns error.
	if _, err := peerA.svc.SyncWithPeer(ctx, peerB.srv.Client(), peerB.srv.URL, "", "invalid"); err == nil {
		t.Fatalf("expected error for invalid direction")
	}
}

func TestR19_E2E_BidirectionalSync_1500Files(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const (
		bots           = 6
		subdirsPerBot  = 10
		filesPerSubdir = 25 // 6 * 10 * 25 = 1,500 files
		iterations     = 15
	)

	// Helper to spin up an identical synchronized 1,500-file peer pair.
	setupPair := func(label string) (*r19PeerNode, *r19PeerNode, []string, *atomic.Int64) {
		nodeA := newR19PeerNode(t, label+"-a", bots)
		nodeB := newR19PeerNode(t, label+"-b", bots)
		rels := seedWorkspaceTree(t, nodeA.dir, bots, subdirsPerBot, filesPerSubdir)
		_ = seedWorkspaceTree(t, nodeB.dir, bots, subdirsPerBot, filesPerSubdir)

		var applyCount atomic.Int64
		nodeA.svc.SetApplyPortableFunc(func(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
			applyCount.Add(1)
			changed, added, updated, err := config.ApplyPortable(nodeA.cfg, bundle)
			return changed, added, updated, nodeA.cfg, err
		})

		// Initial warm-up syncs so both nodes converge portable config, tracked
		// file state, vector clocks, and manifest/portable ETags before timing.
		for w := 0; w < 2; w++ {
			if _, err := nodeA.svc.SyncWithPeer(ctx, nodeB.srv.Client(), nodeB.srv.URL, "", "both"); err != nil {
				t.Fatalf("%s warmup sync %d: %v", label, w, err)
			}
		}
		nodeB.counters.reset()
		applyCount.Store(0)
		return nodeA, nodeB, rels, &applyCount
	}

	// Run all 4 independent peer pairs concurrently to keep exact 1,500-file / 15-iter
	// assertions while cutting wall-clock time ~4x.
	var (
		oldB, newB, oldDeltaB, newDeltaB *r19PeerNode
		oldApply, newApply                *atomic.Int64
		oldSteadyDurs, newSteadyDurs      []time.Duration
		oldDeltaDurs, newDeltaDurs        []time.Duration
	)

	mutateDelta := func(nodeA, nodeB *r19PeerNode, rels []string, iter int) {
		t.Helper()
		// 5 files edited on remote B (to be pulled) + 5 distinct files edited on local A (to be pushed).
		baseIdx := (iter * 10) % (len(rels) - 10)
		for k := 0; k < 5; k++ {
			relPull := rels[baseIdx+k]
			absPull := filepath.Join(nodeB.dir, filepath.FromSlash(relPull))
			if err := os.WriteFile(absPull, []byte(fmt.Sprintf("remote-delta-iter-%d-file-%d-content", iter, k)), 0o644); err != nil {
				t.Errorf("write remote delta: %v", err)
				return
			}
			relPush := rels[baseIdx+5+k]
			absPush := filepath.Join(nodeA.dir, filepath.FromSlash(relPush))
			if err := os.WriteFile(absPush, []byte(fmt.Sprintf("local-delta-iter-%d-file-%d-content", iter, k)), 0o644); err != nil {
				t.Errorf("write local delta: %v", err)
				return
			}
		}
		nodeB.svc.InvalidateManifestCache()
	}

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		var oldA *r19PeerNode
		oldA, oldB, _, oldApply = setupPair("old-steady")
		oldA.svc.dirCache = nil
		oldSteadyDurs = make([]time.Duration, 0, iterations)
		for i := 0; i < iterations; i++ {
			oldA.svc.mu.Lock()
			oldA.svc.lastAppliedRemotePortableETag = nil
			oldA.svc.peerLastPushedPortableHash = nil
			oldA.svc.mu.Unlock()
			start := time.Now()
			if _, err := oldA.svc.PullFromPeer(ctx, oldB.srv.Client(), oldB.srv.URL, ""); err != nil {
				t.Errorf("old steady pull iter %d: %v", i, err)
				return
			}
			if _, err := oldA.svc.PushToPeer(ctx, oldB.srv.Client(), oldB.srv.URL, ""); err != nil {
				t.Errorf("old steady push iter %d: %v", i, err)
				return
			}
			oldSteadyDurs = append(oldSteadyDurs, time.Since(start))
		}
	}()
	go func() {
		defer wg.Done()
		var newA *r19PeerNode
		newA, newB, _, newApply = setupPair("new-steady")
		newSteadyDurs = make([]time.Duration, 0, iterations)
		for i := 0; i < iterations; i++ {
			start := time.Now()
			if _, err := newA.svc.SyncWithPeer(ctx, newB.srv.Client(), newB.srv.URL, "", "both"); err != nil {
				t.Errorf("new steady sync iter %d: %v", i, err)
				return
			}
			newSteadyDurs = append(newSteadyDurs, time.Since(start))
		}
	}()
	go func() {
		defer wg.Done()
		var oldDeltaA *r19PeerNode
		var oldRels []string
		oldDeltaA, oldDeltaB, oldRels, _ = setupPair("old-delta")
		oldDeltaA.svc.dirCache = nil
		oldDeltaDurs = make([]time.Duration, 0, iterations)
		for i := 0; i < iterations; i++ {
			mutateDelta(oldDeltaA, oldDeltaB, oldRels, i)
			oldDeltaA.svc.mu.Lock()
			oldDeltaA.svc.lastAppliedRemotePortableETag = nil
			oldDeltaA.svc.peerLastPushedPortableHash = nil
			oldDeltaA.svc.mu.Unlock()
			start := time.Now()
			pSum, err := oldDeltaA.svc.PullFromPeer(ctx, oldDeltaB.srv.Client(), oldDeltaB.srv.URL, "")
			if err != nil {
				t.Errorf("old delta pull iter %d: %v", i, err)
				return
			}
			uSum, err := oldDeltaA.svc.PushToPeer(ctx, oldDeltaB.srv.Client(), oldDeltaB.srv.URL, "")
			if err != nil {
				t.Errorf("old delta push iter %d: %v", i, err)
				return
			}
			oldDeltaDurs = append(oldDeltaDurs, time.Since(start))
			if pSum.FilesSynced != 5 || uSum.FilesSynced != 5 {
				t.Errorf("old delta iter %d: expected pull=5 push=5, got pull=%d push=%d", i, pSum.FilesSynced, uSum.FilesSynced)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		var newDeltaA *r19PeerNode
		var newRels []string
		newDeltaA, newDeltaB, newRels, _ = setupPair("new-delta")
		newDeltaDurs = make([]time.Duration, 0, iterations)
		for i := 0; i < iterations; i++ {
			mutateDelta(newDeltaA, newDeltaB, newRels, i)
			start := time.Now()
			sums, err := newDeltaA.svc.SyncWithPeer(ctx, newDeltaB.srv.Client(), newDeltaB.srv.URL, "", "both")
			if err != nil {
				t.Errorf("new delta sync iter %d: %v", i, err)
				return
			}
			newDeltaDurs = append(newDeltaDurs, time.Since(start))
			if len(sums) != 2 || sums[0].FilesSynced != 5 || sums[1].FilesSynced != 5 {
				t.Errorf("new delta iter %d: expected pull=5 push=5, got %+v", i, sums)
				return
			}
		}
	}()
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}

	// Verify exact steady-state HTTP request count reductions.
	if oldB.counters.manifestGET.Load() != iterations*2 {
		t.Fatalf("expected old steady manifestGET=%d, got %d", iterations*2, oldB.counters.manifestGET.Load())
	}
	if newB.counters.manifestGET.Load() != iterations {
		t.Fatalf("expected new steady manifestGET=%d, got %d", iterations, newB.counters.manifestGET.Load())
	}
	if oldB.counters.portablePOST.Load() != iterations {
		t.Fatalf("expected old steady portablePOST=%d, got %d", iterations, oldB.counters.portablePOST.Load())
	}
	if newB.counters.portablePOST.Load() != 0 {
		t.Fatalf("expected new steady portablePOST=0, got %d", newB.counters.portablePOST.Load())
	}
	if oldApply.Load() != iterations {
		t.Fatalf("expected old steady applyPortable=%d, got %d", iterations, oldApply.Load())
	}
	if newApply.Load() != 0 {
		t.Fatalf("expected new steady applyPortable=0, got %d", newApply.Load())
	}

	if oldDeltaB.counters.manifestGET.Load() != iterations*2 {
		t.Fatalf("expected old delta manifestGET=%d, got %d", iterations*2, oldDeltaB.counters.manifestGET.Load())
	}
	if newDeltaB.counters.manifestGET.Load() != iterations {
		t.Fatalf("expected new delta manifestGET=%d, got %d", iterations, newDeltaB.counters.manifestGET.Load())
	}
	if oldDeltaB.counters.portablePOST.Load() != iterations {
		t.Fatalf("expected old delta portablePOST=%d, got %d", iterations, oldDeltaB.counters.portablePOST.Load())
	}
	if newDeltaB.counters.portablePOST.Load() != 0 {
		t.Fatalf("expected new delta portablePOST=0, got %d", newDeltaB.counters.portablePOST.Load())
	}
	if newDeltaB.counters.fileGET.Load() != iterations*5 || newDeltaB.counters.filePUT.Load() != iterations*5 {
		t.Fatalf("expected new delta fileGET=%d filePUT=%d, got fileGET=%d filePUT=%d",
			iterations*5, iterations*5, newDeltaB.counters.fileGET.Load(), newDeltaB.counters.filePUT.Load())
	}

	t.Logf("\n=== R19 E2E Sync Report (1,500 files, real WAL state.Store, %d iterations) ===\n"+
		"Steady-State (unchanged):\n"+
		"  BEFORE (Pull+Push): P50=%v  P95=%v  P99=%v | HTTP manifestGET=%d portableGET=%d portablePOST=%d fileGET=%d filePUT=%d | applyPortable=%d\n"+
		"  AFTER  (SyncBoth):  P50=%v  P95=%v  P99=%v | HTTP manifestGET=%d portableGET=%d portablePOST=%d fileGET=%d filePUT=%d | applyPortable=%d\n"+
		"10-File Delta (5 pull + 5 push per iter):\n"+
		"  BEFORE (Pull+Push): P50=%v  P95=%v  P99=%v | HTTP manifestGET=%d portableGET=%d portablePOST=%d fileGET=%d filePUT=%d\n"+
		"  AFTER  (SyncBoth):  P50=%v  P95=%v  P99=%v | HTTP manifestGET=%d portableGET=%d portablePOST=%d fileGET=%d filePUT=%d",
		iterations,
		percentileDuration(oldSteadyDurs, 0.50), percentileDuration(oldSteadyDurs, 0.95), percentileDuration(oldSteadyDurs, 0.99),
		oldB.counters.manifestGET.Load(), oldB.counters.portableGET.Load(), oldB.counters.portablePOST.Load(), oldB.counters.fileGET.Load(), oldB.counters.filePUT.Load(), oldApply.Load(),
		percentileDuration(newSteadyDurs, 0.50), percentileDuration(newSteadyDurs, 0.95), percentileDuration(newSteadyDurs, 0.99),
		newB.counters.manifestGET.Load(), newB.counters.portableGET.Load(), newB.counters.portablePOST.Load(), newB.counters.fileGET.Load(), newB.counters.filePUT.Load(), newApply.Load(),
		percentileDuration(oldDeltaDurs, 0.50), percentileDuration(oldDeltaDurs, 0.95), percentileDuration(oldDeltaDurs, 0.99),
		oldDeltaB.counters.manifestGET.Load(), oldDeltaB.counters.portableGET.Load(), oldDeltaB.counters.portablePOST.Load(), oldDeltaB.counters.fileGET.Load(), oldDeltaB.counters.filePUT.Load(),
		percentileDuration(newDeltaDurs, 0.50), percentileDuration(newDeltaDurs, 0.95), percentileDuration(newDeltaDurs, 0.99),
		newDeltaB.counters.manifestGET.Load(), newDeltaB.counters.portableGET.Load(), newDeltaB.counters.portablePOST.Load(), newDeltaB.counters.fileGET.Load(), newDeltaB.counters.filePUT.Load(),
	)
}
