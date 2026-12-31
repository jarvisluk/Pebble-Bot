package syncstress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type workspaceNode struct {
	id         string
	dir        string
	legacyMode bool
	mu         sync.Mutex
	cfg        *config.HubConfig
	store      *state.Store
	svc        *syncer.Syncer
	srv        *httptest.Server
	client     *http.Client
	killed     atomic.Bool
}

func newWorkspaceNode(id, dir string, bots []string, legacyMode bool, chaos *ChaosController) (*workspaceNode, error) {
	n := &workspaceNode{
		id:         id,
		dir:        dir,
		legacyMode: legacyMode,
	}
	if err := n.boot(bots, chaos); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *workspaceNode) boot(bots []string, chaos *ChaosController) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	st, err := state.NewStore(filepath.Join(n.dir, "state", "hub.db"))
	if err != nil {
		return fmt.Errorf("open store for %s: %w", n.id, err)
	}
	if err := st.SetMeta("sync_host_id", n.id); err != nil {
		_ = st.Close()
		return err
	}
	botCfgs := make([]config.BotConfig, 0, len(bots))
	for _, bid := range bots {
		botCfgs = append(botCfgs, config.BotConfig{
			ID:        bid,
			Name:      strings.ToUpper(bid[:1]) + bid[1:],
			Workspace: filepath.Join(n.dir, "workspaces", bid),
			Harness:   "opencode",
			Model:     "gpt-5",
		})
	}
	cfg := &config.HubConfig{
		ProjectRoot:    n.dir,
		SharedDir:      filepath.Join(n.dir, "workspaces", "_shared"),
		DefaultHarness: "opencode",
		Bots:           botCfgs,
	}
	if err := syncer.RebuildWorkspaceGlue(cfg); err != nil {
		_ = st.Close()
		return fmt.Errorf("rebuild glue for %s: %w", n.id, err)
	}
	svc := syncer.NewWithStore(cfg, st)
	n.cfg = cfg
	n.store = st
	n.svc = svc
	n.killed.Store(false)

	var handler http.Handler = n.buildMux()
	if n.legacyMode {
		handler = LegacyPeerMiddleware(handler, true, true)
	}
	n.srv = httptest.NewServer(handler)
	n.client = chaos.NewClient(n.id, n.srv.Client().Transport, 15*time.Second)
	chaos.RegisterNodeURL(n.srv.URL, n.id)
	return nil
}

func (n *workspaceNode) buildMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		if n.killed.Load() {
			http.Error(w, "node killed", http.StatusServiceUnavailable)
			return
		}
		n.mu.Lock()
		svc, cfg := n.svc, n.cfg
		n.mu.Unlock()
		snap, err := svc.ExportPortableCoalesced(func(hostID string) config.PortableBundle {
			return config.ExportPortable(cfg, hostID)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if snap.ETag != "" && !n.legacyMode {
			w.Header().Set("ETag", snap.ETag)
			if strings.TrimSpace(r.Header.Get("If-None-Match")) == snap.ETag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(snap.JSONBytes)
	})
	mux.HandleFunc("POST /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		if n.killed.Load() {
			http.Error(w, "node killed", http.StatusServiceUnavailable)
			return
		}
		bodyReader, err := gunzipBodyIfNeeded(r)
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
		n.mu.Lock()
		changed, _, _, aErr := config.ApplyPortable(n.cfg, b)
		n.mu.Unlock()
		if aErr != nil {
			http.Error(w, aErr.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed})
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, r *http.Request) {
		if n.killed.Load() {
			http.Error(w, "node killed", http.StatusServiceUnavailable)
			return
		}
		includeMedia := r.URL.Query().Get("media") == "1"
		n.mu.Lock()
		svc, st, dir := n.svc, n.store, n.dir
		n.mu.Unlock()
		snap, err := svc.BuildManifestSnapshotCoalesced(dir, st, includeMedia)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if snap.ETag != "" && !n.legacyMode {
			w.Header().Set("ETag", snap.ETag)
			if strings.TrimSpace(r.Header.Get("If-None-Match")) == snap.ETag {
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
		if n.killed.Load() {
			http.Error(w, "node killed", http.StatusServiceUnavailable)
			return
		}
		rel := r.URL.Query().Get("path")
		n.mu.Lock()
		svc, st, dir := n.svc, n.store, n.dir
		n.mu.Unlock()
		rc, _, err := svc.OpenSyncedFile(dir, rel, st)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer rc.Close()
		_, _ = io.Copy(w, rc)
	})
	mux.HandleFunc("PUT /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		if n.killed.Load() {
			http.Error(w, "node killed", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		rel := q.Get("path")
		host := q.Get("host")
		mtimeUnix, _ := strconv.ParseInt(q.Get("mtime"), 10, 64)
		deleted := q.Get("deleted") == "1"
		sha := q.Get("sha256")
		vc := syncer.ParseVectorClock(q.Get("vc"))
		var data []byte
		if !deleted {
			bodyReader, err := gunzipBodyIfNeeded(r)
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
		n.mu.Lock()
		svc, st, dir := n.svc, n.store, n.dir
		n.mu.Unlock()
		entry := syncer.FileEntry{
			Path:        rel,
			Size:        int64(len(data)),
			ModTimeUnix: mtimeUnix,
			SHA256:      sha,
			Deleted:     deleted,
			VC:          vc,
			UpdatedBy:   host,
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}
		applied, conflictPath, err := syncer.ApplyRemoteFileEntry(dir, svc.HostID(), st, entry, func() ([]byte, error) {
			return data, nil
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if applied || conflictPath != "" {
			svc.InvalidateManifestCache()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"applied": applied, "conflictPath": conflictPath})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		if n.killed.Load() {
			http.Error(w, "node killed", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state.SyncDelta{})
	})
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		if n.killed.Load() {
			http.Error(w, "node killed", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesInserted": 0, "routineRunsInserted": 0, "sessionsSynced": 0})
	})
	return mux
}

func gunzipBodyIfNeeded(r *http.Request) (io.ReadCloser, error) {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		return gzip.NewReader(r.Body)
	}
	return r.Body, nil
}

func (n *workspaceNode) hardKill(chaos *ChaosController) {
	n.killed.Store(true)
	chaos.RecordHardKill()
	n.mu.Lock()
	srv := n.srv
	st := n.store
	n.srv = nil
	n.store = nil
	n.svc = nil
	n.mu.Unlock()
	if srv != nil {
		srv.CloseClientConnections()
		srv.Close()
	}
	if st != nil {
		_ = st.Close()
	}
}

func (n *workspaceNode) close() {
	n.killed.Store(true)
	n.mu.Lock()
	srv := n.srv
	st := n.store
	cli := n.client
	n.srv = nil
	n.store = nil
	n.svc = nil
	n.client = nil
	n.mu.Unlock()
	if cli != nil {
		cli.CloseIdleConnections()
	}
	if srv != nil {
		srv.CloseClientConnections()
		srv.Close()
	}
	if st != nil {
		_ = st.Close()
	}
}

func (n *workspaceNode) url() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.srv == nil {
		return ""
	}
	return n.srv.URL
}

func (n *workspaceNode) pullFrom(ctx context.Context, peer *workspaceNode) (syncer.SyncSummary, error) {
	n.mu.Lock()
	svc, cli := n.svc, n.client
	n.mu.Unlock()
	if svc == nil || n.killed.Load() {
		return syncer.SyncSummary{}, fmt.Errorf("node %s is down", n.id)
	}
	peerURL := peer.url()
	if peerURL == "" || peer.killed.Load() {
		return syncer.SyncSummary{}, fmt.Errorf("peer %s is down", peer.id)
	}
	svc.InvalidateManifestCache()
	return svc.PullFromPeerWithOptions(ctx, cli, peerURL, "", syncer.SyncOptions{SkipDelta: true})
}

func (n *workspaceNode) writeFile(rel string, data []byte, perm os.FileMode) error {
	abs := filepath.Join(n.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(abs, data, perm); err != nil {
		return err
	}
	if err := os.Chmod(abs, perm); err != nil && runtime.GOOS != "windows" {
		return err
	}
	n.mu.Lock()
	if n.svc != nil {
		n.svc.InvalidateManifestCache()
	}
	n.mu.Unlock()
	return nil
}

func (n *workspaceNode) removeFile(rel string) error {
	abs := filepath.Join(n.dir, filepath.FromSlash(rel))
	if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
		return err
	}
	n.mu.Lock()
	if n.svc != nil {
		n.svc.InvalidateManifestCache()
	}
	n.mu.Unlock()
	return nil
}

func (n *workspaceNode) renameFile(oldRel, newRel string) error {
	oldAbs := filepath.Join(n.dir, filepath.FromSlash(oldRel))
	newAbs := filepath.Join(n.dir, filepath.FromSlash(newRel))
	if err := os.MkdirAll(filepath.Dir(newAbs), 0o755); err != nil {
		return err
	}
	if err := os.Rename(oldAbs, newAbs); err != nil {
		return err
	}
	n.mu.Lock()
	if n.svc != nil {
		n.svc.InvalidateManifestCache()
	}
	n.mu.Unlock()
	return nil
}

func (n *workspaceNode) refreshManifest() error {
	n.mu.Lock()
	svc, st, dir := n.svc, n.store, n.dir
	n.mu.Unlock()
	if svc == nil || st == nil {
		return nil
	}
	svc.InvalidateManifestCache()
	_, err := syncer.BuildManifestWithStore(dir, n.id, st, true)
	return err
}

func convergeWorkspaceCluster(
	ctx context.Context,
	nodes []*workspaceNode,
	topo Topology,
	maxRounds int,
	lat *LatencyTracker,
) (rounds int, steadyRounds int, steadyTransfers int64, hashes map[string]string, err error) {
	byID := make(map[string]*workspaceNode, len(nodes))
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		byID[n.id] = n
		ids = append(ids, n.id)
	}
	edges := TopologyEdges(ids, topo)

	for r := 1; r <= maxRounds; r++ {
		rounds = r
		roundChanged := 0
		for _, edge := range edges {
			dst := byID[edge[0]]
			src := byID[edge[1]]
			t0 := time.Now()
			sum, pErr := dst.pullFrom(ctx, src)
			lat.Record(time.Since(t0))
			if pErr != nil {
				return rounds, 0, 0, nil, fmt.Errorf("round %d pull %s<-%s: %w", r, dst.id, src.id, pErr)
			}
			roundChanged += sum.FilesSynced
		}
		hashes, err = computeWorkspaceHashes(nodes)
		if err != nil {
			return rounds, 0, 0, nil, err
		}
		if allMapValuesEqual(hashes) && roundChanged == 0 && r >= 2 {
			break
		}
	}

	// Steady-state oscillation verification: 2 consecutive extra rounds must transfer 0 files.
	steadyRounds = 2
	for sr := 0; sr < steadyRounds; sr++ {
		for _, edge := range edges {
			dst := byID[edge[0]]
			src := byID[edge[1]]
			t0 := time.Now()
			sum, pErr := dst.pullFrom(ctx, src)
			lat.Record(time.Since(t0))
			if pErr != nil {
				return rounds, sr, steadyTransfers, hashes, pErr
			}
			steadyTransfers += int64(sum.FilesSynced)
		}
	}
	hashes, err = computeWorkspaceHashes(nodes)
	return rounds, steadyRounds, steadyTransfers, hashes, err
}

func computeWorkspaceHashes(nodes []*workspaceNode) (map[string]string, error) {
	hashes := make(map[string]string, len(nodes))
	for _, n := range nodes {
		snap, err := HashWorkspaceSyncTree(n.dir)
		if err != nil {
			return nil, fmt.Errorf("hash workspace %s: %w", n.id, err)
		}
		hashes[n.id] = snap.CanonicalHash
	}
	return hashes, nil
}

func allMapValuesEqual(m map[string]string) bool {
	if len(m) < 2 {
		return true
	}
	var ref string
	first := true
	for _, v := range m {
		if first {
			ref = v
			first = false
			continue
		}
		if v != ref {
			return false
		}
	}
	return true
}

// RunWorkspaceConcurrentStorm exercises Plane 1 across 3-4 nodes with concurrent
// high-frequency create/update/delete/rename mutations, +x routine scripts, media
// files, and private file isolation under injected latency/jitter/drops/reordering.
func RunWorkspaceConcurrentStorm(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	nodeCount := 3
	filesPerNode := 12
	if cfg.Profile == ProfileStandard {
		nodeCount = 4
		filesPerNode = 24
	} else if cfg.Profile == ProfileHeavy {
		nodeCount = 4
		filesPerNode = 60
	}

	res := ScenarioResult{
		Name:      "workspace_concurrent_storm",
		Plane:     PlaneWorkspaceFiles,
		Topology:  TopologyFullMesh,
		NodeCount: nodeCount,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 101,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(128)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:        res.Seed,
		LatencyMin:  1 * time.Millisecond,
		LatencyMax:  4 * time.Millisecond,
		DropRate:    0.08,
		ReorderRate: 0.15,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-ws-storm-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	bots := []string{"forge", "prism"}
	nodes := make([]*workspaceNode, 0, nodeCount)
	for i := 0; i < nodeCount; i++ {
		id := fmt.Sprintf("ws-node-%d", i+1)
		n, nErr := newWorkspaceNode(id, filepath.Join(baseDir, id), bots, false, chaos)
		if nErr != nil {
			for _, created := range nodes {
				created.close()
			}
			res.Error = nErr.Error()
			return res
		}
		nodes = append(nodes, n)
	}
	defer func() {
		for _, n := range nodes {
			n.close()
		}
	}()

	var opsTotal atomic.Int64
	// Seed private files that must NEVER sync across nodes.
	for i, n := range nodes {
		_ = n.writeFile(".env", []byte(fmt.Sprintf("SECRET_KEY=node-%d-only\n", i)), 0o600)
		_ = n.writeFile("workspaces/forge/.pebble/local-only.json", []byte(`{"local":true}`), 0o600)
	}

	// Seed shared scripts (+x), media files (must stay non-executable), and tombstoned files.
	botScript := "workspaces/forge/scripts/watch_ci.sh"
	sharedScript := "workspaces/_shared/scripts/health_probe.py"
	mediaFile := config.DefaultMediaRelDir + "/capture_storm.bin"
	deletedFile := "workspaces/forge/memory/obsolete_note.md"
	renamedOld := "workspaces/prism/notes/draft_v1.md"
	renamedNew := "workspaces/prism/notes/final_v2.md"

	_ = nodes[0].writeFile(botScript, []byte("#!/bin/sh\necho forge-ci-ok\n"), 0o755)
	_ = nodes[0].writeFile(sharedScript, []byte("#!/usr/bin/env python3\nprint('shared-probe-ok')\n"), 0o755)
	_ = nodes[0].writeFile(mediaFile, []byte("#!/bin/sh\nfake-media-binary-payload-0123456789\n"), 0o644)
	_ = nodes[0].writeFile(deletedFile, []byte("will be tombstoned\n"), 0o644)
	_ = nodes[0].writeFile(renamedOld, []byte("renamed document body\n"), 0o644)
	opsTotal.Add(5)

	// Initial propagation with drops disabled so every node sees baseline before concurrent storm.
	chaos.SetDropRate(0)
	for i := 1; i < len(nodes); i++ {
		_, _ = nodes[i].pullFrom(ctx, nodes[0])
	}
	chaos.ClearDropRateOverride()

	// Concurrent high-frequency write/update/delete/rename + background chaotic pulls.
	expectedSurviving := make(map[string]string)
	var expMu sync.Mutex
	var wg sync.WaitGroup
	for idx, node := range nodes {
		wg.Add(1)
		go func(i int, n *workspaceNode) {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(res.Seed+int64(i)*31), 0xa5a5a5a5))
			for f := 0; f < filesPerNode; f++ {
				rel := fmt.Sprintf("workspaces/%s/batch_%s/doc_%03d.md", bots[f%len(bots)], n.id, f)
				body := fmt.Sprintf("node=%s file=%d rev=1 rand=%d\n", n.id, f, rng.Uint64())
				if wErr := n.writeFile(rel, []byte(body), 0o644); wErr == nil {
					opsTotal.Add(1)
				}
				// Update half the files immediately to exercise rapid mtime/hash churn.
				if f%2 == 0 {
					body = fmt.Sprintf("node=%s file=%d rev=2 rand=%d\n", n.id, f, rng.Uint64())
					if wErr := n.writeFile(rel, []byte(body), 0o644); wErr == nil {
						opsTotal.Add(1)
					}
				}
				expMu.Lock()
				expectedSurviving[rel] = body
				expMu.Unlock()

				if f%4 == 0 {
					peer := nodes[(i+1)%len(nodes)]
					t0 := time.Now()
					_, _ = n.pullFrom(ctx, peer)
					lat.Record(time.Since(t0))
				}
			}
		}(idx, node)
	}
	// Apply delete and rename on distinct nodes.
	_ = nodes[0].removeFile(deletedFile)
	_ = nodes[0].refreshManifest()
	_ = nodes[1].renameFile(renamedOld, renamedNew)
	_ = nodes[1].refreshManifest()
	opsTotal.Add(2)
	wg.Wait()

	// Refresh manifests after storm, disable random drops for deterministic convergence phase.
	for _, n := range nodes {
		_ = n.refreshManifest()
	}
	chaos.SetDropRate(0)

	rounds, steadyRounds, steadyTransfers, hashes, convErr := convergeWorkspaceCluster(ctx, nodes, res.Topology, cfg.MaxRounds, lat)
	if convErr != nil {
		res.Error = convErr.Error()
	}

	// Hard invariants verification.
	ic.CheckStrongHashEquality("strong_state_hash_equality", hashes)
	ic.CheckBoundedConvergence(rounds, cfg.MaxRounds, steadyRounds, steadyTransfers)

	// Zero data loss across all surviving files + renamed file.
	missingCount := 0
	contentMismatch := 0
	ghostResurrected := 0
	execPermErrs := 0
	privateLeaks := 0
	for _, n := range nodes {
		snap, hErr := HashWorkspaceSyncTree(n.dir)
		if hErr != nil {
			missingCount++
			continue
		}
		for rel, want := range expectedSurviving {
			got, ok := snap.Files[rel]
			if !ok {
				missingCount++
				continue
			}
			raw, _ := os.ReadFile(filepath.Join(n.dir, filepath.FromSlash(rel)))
			if string(raw) != want || got.Size != int64(len(want)) {
				contentMismatch++
			}
		}
		if _, ok := snap.Files[renamedNew]; !ok {
			missingCount++
		}
		if _, ok := snap.Files[deletedFile]; ok {
			ghostResurrected++
		}
		if _, ok := snap.Files[renamedOld]; ok {
			ghostResurrected++
		}
		if runtime.GOOS != "windows" {
			if !snap.Files[botScript].Executable {
				execPermErrs++
			}
			if !snap.Files[sharedScript].Executable {
				execPermErrs++
			}
			if snap.Files[mediaFile].Executable {
				execPermErrs++
			}
		}
		// Security boundary: ensure .env from node-0 never overwrote node-1 and is absent from manifest.
		m, _ := syncer.BuildManifestWithStore(n.dir, n.id, n.store, true)
		for _, fe := range m.Files {
			if strings.HasSuffix(fe.Path, ".env") || strings.Contains(fe.Path, "hub.db") || strings.Contains(fe.Path, ".pebble/") {
				privateLeaks++
			}
		}
	}
	ic.Check("zero_data_loss", missingCount == 0 && contentMismatch == 0, "missing=%d contentMismatch=%d across %d files x %d nodes", missingCount, contentMismatch, len(expectedSurviving)+1, len(nodes))
	ic.Check("zero_ghost_resurrection", ghostResurrected == 0, "resurrected deleted/renamed files=%d", ghostResurrected)
	ic.Check("permission_and_security_boundary", execPermErrs == 0 && privateLeaks == 0, "execPermErrs=%d privateLeaks=%d", execPermErrs, privateLeaks)

	for _, n := range nodes {
		n.close()
	}
	finalizeScenario(&res, sampler, lat, chaos, ic, rounds, steadyRounds, steadyTransfers, 0, opsTotal.Load(), hashes)
	return res
}

// RunWorkspaceDeepLargeStorm exercises deep nested directory trees (8 levels)
// and multi-megabyte binary/script assets across a chain topology, measuring
// throughput, bandwidth, and ETag 304 steady-state efficiency.
func RunWorkspaceDeepLargeStorm(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	largeSizeBytes := 1 << 20 // 1 MiB in short mode
	deepCount := 12
	if cfg.Profile == ProfileStandard {
		largeSizeBytes = 2 << 20 // 2 MiB
		deepCount = 24
	} else if cfg.Profile == ProfileHeavy {
		largeSizeBytes = 4 << 20 // 4 MiB
		deepCount = 48
	}

	res := ScenarioResult{
		Name:      "workspace_deep_large_storm",
		Plane:     PlaneWorkspaceFiles,
		Topology:  TopologyChain,
		NodeCount: 3,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 102,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(64)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:       res.Seed,
		LatencyMin: 500 * time.Microsecond,
		LatencyMax: 2 * time.Millisecond,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-ws-large-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	nodes := make([]*workspaceNode, 0, 3)
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("large-node-%d", i+1)
		n, nErr := newWorkspaceNode(id, filepath.Join(baseDir, id), []string{"forge"}, false, chaos)
		if nErr != nil {
			for _, created := range nodes {
				created.close()
			}
			res.Error = nErr.Error()
			return res
		}
		nodes = append(nodes, n)
	}
	defer func() {
		for _, n := range nodes {
			n.close()
		}
	}()

	var ops int64
	// Generate deterministic large payload (incompressible-ish pattern + header).
	rng := rand.New(rand.NewPCG(uint64(res.Seed), 0x517cc1b727220a95))
	largeBuf := make([]byte, largeSizeBytes)
	for i := 0; i+8 <= len(largeBuf); i += 8 {
		v := rng.Uint64()
		largeBuf[i] = byte(v)
		largeBuf[i+1] = byte(v >> 8)
		largeBuf[i+2] = byte(v >> 16)
		largeBuf[i+3] = byte(v >> 24)
		largeBuf[i+4] = byte(v >> 32)
		largeBuf[i+5] = byte(v >> 40)
		largeBuf[i+6] = byte(v >> 48)
		largeBuf[i+7] = byte(v >> 56)
	}
	largeMediaRel := config.DefaultMediaRelDir + "/large_artifact.bin"
	largeWsRel := "workspaces/forge/artifacts/large_blob.dat"
	_ = nodes[0].writeFile(largeMediaRel, largeBuf, 0o644)
	_ = nodes[2].writeFile(largeWsRel, largeBuf[:largeSizeBytes/2], 0o644)
	ops += 2

	// Deep 8-level nested directory storm with executable scripts at leaves.
	deepPaths := make([]string, 0, deepCount)
	for i := 0; i < deepCount; i++ {
		rel := fmt.Sprintf("workspaces/forge/l1/l2/l3/l4/l5/l6/l7/l8/leaf_%03d.sh", i)
		deepPaths = append(deepPaths, rel)
		target := nodes[i%len(nodes)]
		_ = target.writeFile(rel, []byte(fmt.Sprintf("#!/bin/sh\necho deep-%03d\n", i)), 0o755)
		ops++
	}
	for _, n := range nodes {
		_ = n.refreshManifest()
	}

	rounds, steadyRounds, steadyTransfers, hashes, convErr := convergeWorkspaceCluster(ctx, nodes, res.Topology, cfg.MaxRounds, lat)
	if convErr != nil {
		res.Error = convErr.Error()
	}

	ic.CheckStrongHashEquality("strong_state_hash_equality", hashes)
	ic.CheckBoundedConvergence(rounds, cfg.MaxRounds, steadyRounds, steadyTransfers)

	missing := 0
	execMissing := 0
	for _, n := range nodes {
		snap, _ := HashWorkspaceSyncTree(n.dir)
		if snap.Files[largeMediaRel].Size != int64(largeSizeBytes) {
			missing++
		}
		if snap.Files[largeWsRel].Size != int64(largeSizeBytes/2) {
			missing++
		}
		for _, rel := range deepPaths {
			d, ok := snap.Files[rel]
			if !ok {
				missing++
				continue
			}
			if runtime.GOOS != "windows" && !d.Executable {
				execMissing++
			}
		}
	}
	ic.Check("deep_and_large_integrity", missing == 0 && execMissing == 0, "missing=%d execMissing=%d largeBytes=%d deepFiles=%d", missing, execMissing, largeSizeBytes, deepCount)
	ic.Check("etag_304_steady_state_efficiency", chaos.Stats().Cache304Hits > 0, "cache304Hits=%d", chaos.Stats().Cache304Hits)

	for _, n := range nodes {
		n.close()
	}
	finalizeScenario(&res, sampler, lat, chaos, ic, rounds, steadyRounds, steadyTransfers, 0, ops, hashes)
	return res
}

// RunWorkspacePartitionAndHardKill isolates a node during mutations and deletes,
// injects an abrupt hard-kill + disk restart on another node, then heals the
// network and verifies recovery latency, tombstone integrity, and convergence.
func RunWorkspacePartitionAndHardKill(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	res := ScenarioResult{
		Name:      "workspace_partition_hardkill",
		Plane:     PlaneWorkspaceFiles,
		Topology:  TopologyFullMesh,
		NodeCount: 3,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 103,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(64)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:             res.Seed,
		LatencyMin:       1 * time.Millisecond,
		LatencyMax:       3 * time.Millisecond,
		EnablePartitions: true,
		EnableHardKill:   true,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-ws-part-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	bots := []string{"forge"}
	nodes := make([]*workspaceNode, 0, 3)
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("part-node-%d", i+1)
		n, nErr := newWorkspaceNode(id, filepath.Join(baseDir, id), bots, false, chaos)
		if nErr != nil {
			for _, created := range nodes {
				created.close()
			}
			res.Error = nErr.Error()
			return res
		}
		nodes = append(nodes, n)
	}
	defer func() {
		for _, n := range nodes {
			n.close()
		}
	}()

	// Phase 1: Baseline sync across all 3 nodes.
	tombRel := "workspaces/forge/memory/to_delete.md"
	keepRel := "workspaces/forge/memory/shared_truth.md"
	conflictRel := "workspaces/forge/memory/split_brain.md"
	_ = nodes[0].writeFile(tombRel, []byte("initial-ephemeral\n"), 0o644)
	_ = nodes[0].writeFile(keepRel, []byte("v1\n"), 0o644)
	_ = nodes[0].writeFile(conflictRel, []byte("base-version\n"), 0o644)
	_, _, _, _, _ = convergeWorkspaceCluster(ctx, nodes, TopologyFullMesh, cfg.MaxRounds, lat)

	// Phase 2: Partition node-3 from [node-1, node-2].
	chaos.IsolateNode(nodes[2].id)
	// Confirm partitioned pull actually fails.
	_, partErr := nodes[2].pullFrom(ctx, nodes[0])
	partitionBlocked := partErr != nil

	// While partitioned:
	// - node-1 deletes tombRel and updates keepRel + conflictRel
	// - node-3 writes its own exclusive file and concurrently edits conflictRel
	_ = nodes[0].removeFile(tombRel)
	_ = nodes[0].writeFile(keepRel, []byte("v2-from-majority\n"), 0o644)
	_ = nodes[0].writeFile(conflictRel, []byte("edit-majority\n"), 0o644)
	_ = nodes[0].refreshManifest()
	_, _ = nodes[1].pullFrom(ctx, nodes[0])

	node3Exclusive := "workspaces/forge/memory/from_partitioned_node3.md"
	_ = nodes[2].writeFile(node3Exclusive, []byte("authored-while-partitioned\n"), 0o644)
	_ = nodes[2].writeFile(conflictRel, []byte("edit-minority\n"), 0o644)
	_ = nodes[2].refreshManifest()

	// Phase 3: Hard-kill node-2 mid-operation, then reboot from disk!
	nodes[1].hardKill(chaos)
	if rebootErr := nodes[1].boot(bots, chaos); rebootErr != nil {
		res.Error = fmt.Sprintf("reboot node-2 failed: %v", rebootErr)
		finalizeScenario(&res, sampler, lat, chaos, ic, 0, 0, 0, 0, 6, nil)
		return res
	}

	// Phase 4: Heal partition and measure recovery convergence duration.
	healStart := time.Now()
	chaos.HealAll()
	rounds, steadyRounds, steadyTransfers, hashes, convErr := convergeWorkspaceCluster(ctx, nodes, TopologyFullMesh, cfg.MaxRounds, lat)
	recoveryMs := round3(float64(time.Since(healStart)) / float64(time.Millisecond))
	if convErr != nil {
		res.Error = convErr.Error()
	}

	ic.Check("partition_actually_blocked_traffic", partitionBlocked, "partitioned pull error=%v", partErr)
	ic.Check("hard_kill_injected_and_restarted", chaos.Stats().HardKillsInjected == 1, "hardKills=%d", chaos.Stats().HardKillsInjected)
	ic.CheckStrongHashEquality("strong_state_hash_equality", hashes)
	ic.CheckBoundedConvergence(rounds, cfg.MaxRounds, steadyRounds, steadyTransfers)

	// Verify tombstone did not resurrect, majority + minority unique writes both survived,
	// and split-brain conflict preserved both versions (winner + .conflict-* copy) consistently.
	tombAlive := 0
	keepBad := 0
	node3Missing := 0
	conflictArtifacts := 0
	for _, n := range nodes {
		snap, _ := HashWorkspaceSyncTree(n.dir)
		if _, ok := snap.Files[tombRel]; ok {
			tombAlive++
		}
		if raw, rErr := os.ReadFile(filepath.Join(n.dir, filepath.FromSlash(keepRel))); rErr != nil || string(raw) != "v2-from-majority\n" {
			keepBad++
		}
		if _, ok := snap.Files[node3Exclusive]; !ok {
			node3Missing++
		}
		if entries, rErr := os.ReadDir(filepath.Join(n.dir, "workspaces", "forge", "memory")); rErr == nil {
			for _, e := range entries {
				if strings.Contains(e.Name(), "split_brain.conflict-") {
					conflictArtifacts++
				}
			}
		}
	}
	ic.Check("zero_ghost_resurrection_after_partition", tombAlive == 0, "resurrected tombstones=%d", tombAlive)
	ic.Check("zero_data_loss_across_split_brain", keepBad == 0 && node3Missing == 0 && conflictArtifacts > 0,
		"keepBad=%d node3Missing=%d conflictCopiesAcrossNodes=%d", keepBad, node3Missing, conflictArtifacts)

	for _, n := range nodes {
		n.close()
	}
	finalizeScenario(&res, sampler, lat, chaos, ic, rounds, steadyRounds, steadyTransfers, recoveryMs, 8, hashes)
	return res
}

// RunWorkspaceHeterogeneousOldNew verifies multi-round convergence between a
// pre-upgrade node (stripping Executable and ETag from manifest responses) and
// a current node over 4+ consecutive bidirectional rounds.
func RunWorkspaceHeterogeneousOldNew(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	res := ScenarioResult{
		Name:      "workspace_heterogeneous_old_new",
		Plane:     PlaneWorkspaceFiles,
		Topology:  TopologyFullMesh,
		NodeCount: 2,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 104,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(32)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:              res.Seed,
		EnableHeteroPeers: true,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-ws-hetero-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	bots := []string{"forge"}
	oldNode, err := newWorkspaceNode("ws-old-node", filepath.Join(baseDir, "old"), bots, true, chaos)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer oldNode.close()
	newNode, err := newWorkspaceNode("ws-new-node", filepath.Join(baseDir, "new"), bots, false, chaos)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer newNode.close()

	botScript := "workspaces/forge/scripts/deploy_check.sh"
	sharedScript := "workspaces/_shared/scripts/sync_helper.py"
	mediaFile := config.DefaultMediaRelDir + "/legacy_image.png"
	_ = oldNode.writeFile(botScript, []byte("#!/bin/sh\necho old-peer-script\n"), 0o755)
	_ = oldNode.writeFile(sharedScript, []byte("#!/usr/bin/env python3\nprint('legacy-shared')\n"), 0o755)
	_ = oldNode.writeFile(mediaFile, []byte("#!/bin/sh\nmedia-bytes\n"), 0o755)
	_ = oldNode.refreshManifest()

	// Round 1: new pulls from legacy old node; old pulls from new node.
	t0 := time.Now()
	s1, err := newNode.pullFrom(ctx, oldNode)
	lat.Record(time.Since(t0))
	if err != nil {
		res.Error = err.Error()
	}
	t1 := time.Now()
	_, err2 := oldNode.pullFrom(ctx, newNode)
	lat.Record(time.Since(t1))
	if err2 != nil && res.Error == "" {
		res.Error = err2.Error()
	}

	// Rounds 2..5: must transfer strictly 0 files in both directions (no oscillation).
	var steadyTransfers int64
	steadyRounds := 4
	for r := 2; r <= 5; r++ {
		tA := time.Now()
		sumA, eA := newNode.pullFrom(ctx, oldNode)
		lat.Record(time.Since(tA))
		if eA != nil && res.Error == "" {
			res.Error = eA.Error()
		}
		tB := time.Now()
		sumB, eB := oldNode.pullFrom(ctx, newNode)
		lat.Record(time.Since(tB))
		if eB != nil && res.Error == "" {
			res.Error = eB.Error()
		}
		steadyTransfers += int64(sumA.FilesSynced + sumB.FilesSynced)
	}

	hashes, _ := computeWorkspaceHashes([]*workspaceNode{oldNode, newNode})
	ic.Check("round1_pulled_all_assets", s1.FilesSynced == 3, "round1 filesSynced=%d (want 3)", s1.FilesSynced)
	ic.CheckBoundedConvergence(1, cfg.MaxRounds, steadyRounds, steadyTransfers)

	// Verify +x restored on new node scripts even though old peer stripped Executable,
	// while media file remained non-executable on new node.
	execOK := true
	if runtime.GOOS != "windows" {
		snapNew, _ := HashWorkspaceSyncTree(newNode.dir)
		if !snapNew.Files[botScript].Executable || !snapNew.Files[sharedScript].Executable || snapNew.Files[mediaFile].Executable {
			execOK = false
		}
	}
	ic.Check("heterogeneous_exec_permission_parity", execOK, "scripts +x restored on new node and media stays non-executable")

	// Verify file contents match identically across old and new nodes.
	sameContent := true
	for _, rel := range []string{botScript, sharedScript, mediaFile} {
		a, e1 := os.ReadFile(filepath.Join(oldNode.dir, filepath.FromSlash(rel)))
		b, e2 := os.ReadFile(filepath.Join(newNode.dir, filepath.FromSlash(rel)))
		if e1 != nil || e2 != nil || !bytes.Equal(a, b) {
			sameContent = false
		}
	}
	ic.Check("heterogeneous_content_equality", sameContent, "all synced files byte-identical across old and new nodes")

	oldNode.close()
	newNode.close()
	finalizeScenario(&res, sampler, lat, chaos, ic, 1, steadyRounds, steadyTransfers, 0, 3, hashes)
	return res
}

func finalizeScenario(
	res *ScenarioResult,
	sampler *ResourceSampler,
	lat *LatencyTracker,
	chaos *ChaosController,
	ic *InvariantChecker,
	rounds int,
	steadyRounds int,
	steadyTransfers int64,
	recoveryMs float64,
	opsTotal int64,
	hashes map[string]string,
) {
	snap := sampler.Stop()
	// Allow slight background variance from Go runtime/SQLite/net transport pools.
	ic.CheckGoroutineLeak(snap.GoroutineDelta, 24)

	cStats := chaos.Stats()
	durSec := snap.DurationMs / 1000.0
	if durSec <= 0 {
		durSec = 0.001
	}
	res.StateHashes = hashes
	res.Invariants = ic.Results()
	res.Metrics = ScenarioMetrics{
		DurationMs:          snap.DurationMs,
		ConvergenceRounds:   rounds,
		SteadyStateRounds:   steadyRounds,
		SteadyStateTransfer: steadyTransfers,
		RecoveryDurationMs:  recoveryMs,
		OperationsTotal:     opsTotal,
		ThroughputOpsPerSec: round3(float64(opsTotal) / durSec),
		BandwidthMBPerSec:   round3((float64(cStats.TotalBytesTransfer) / (1024 * 1024)) / durSec),
		Latency:             lat.Summary(),
		PeakHeapMB:          snap.PeakHeapMB,
		PeakSysMB:           snap.PeakSysMB,
		AllocDeltaMB:        snap.AllocDeltaMB,
		CPUTimeMs:           snap.CPUTimeMs,
		GoroutineStart:      snap.GoroutineStart,
		GoroutineEnd:        snap.GoroutineEnd,
		GoroutineDelta:      snap.GoroutineDelta,
		Chaos:               cStats,
	}
	if res.Error == "" && !ic.AllPassed() {
		res.Error = ic.FirstFailure()
	}
	res.Passed = res.Error == "" && ic.AllPassed()
}

// Keep slices import used for deterministic sorting helpers if needed.
var _ = slices.Sort[[]string]
