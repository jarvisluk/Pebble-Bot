package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMergeDailyLogMarkdownCommutativeIdempotentAndSorted(t *testing.T) {
	t.Parallel()
	base := "# 2026-12-31\n\n## 08:00 — Morning Check\n- Checked cluster health.\n"
	hostA := base + "\n## 10:15 — Host A Task\n- Fixed compaction sync.\n- Verified tests.\n"
	hostB := base + "\n## 09:30 — Host B Task\n- Updated routing table.\n"

	rel := "workspaces/ops/memory/daily/2026-12-31.md"
	ab := MergeDailyLogMarkdown([]byte(hostA), []byte(hostB), rel)
	ba := MergeDailyLogMarkdown([]byte(hostB), []byte(hostA), rel)
	if !bytes.Equal(ab, ba) {
		t.Fatalf("MergeDailyLogMarkdown is not commutative:\nA+B:\n%s\nB+A:\n%s", string(ab), string(ba))
	}

	// Idempotency.
	idemA := MergeDailyLogMarkdown(ab, []byte(hostA), rel)
	idemB := MergeDailyLogMarkdown(ab, []byte(hostB), rel)
	if !bytes.Equal(ab, idemA) || !bytes.Equal(ab, idemB) {
		t.Fatalf("MergeDailyLogMarkdown is not idempotent:\nmerged:\n%s\nidemA:\n%s\nidemB:\n%s", string(ab), string(idemA), string(idemB))
	}

	s := string(ab)
	idx0800 := strings.Index(s, "08:00")
	idx0930 := strings.Index(s, "09:30")
	idx1015 := strings.Index(s, "10:15")
	if idx0800 < 0 || idx0930 < 0 || idx1015 < 0 || !(idx0800 < idx0930 && idx0930 < idx1015) {
		t.Fatalf("expected chronological ordering 08:00 < 09:30 < 10:15, got:\n%s", s)
	}
	if strings.Count(s, "Morning Check") != 1 {
		t.Fatalf("expected shared entry deduplicated, got:\n%s", s)
	}
}

type syncFileTestNode struct {
	hostID        string
	root          string
	store         *state.Store
	legacyOldNode bool // old node without daily-log auto-merge
	srv           *httptest.Server
}

func newSyncFileTestNode(t *testing.T, hostID string, legacyOldNode bool) *syncFileTestNode {
	t.Helper()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore %s: %v", hostID, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_ = st.SetMeta("sync_host_id", hostID)
	node := &syncFileTestNode{hostID: hostID, root: root, store: st, legacyOldNode: legacyOldNode}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, _ *http.Request) {
		var (
			m   *Manifest
			err error
		)
		if node.legacyOldNode {
			m, err = BuildManifest(root, hostID, true)
		} else {
			m, err = BuildManifestWithStore(root, hostID, st, true)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		data, entry, err := ReadSyncedFile(root, r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if entry.ModTimeUnix > 0 {
			w.Header().Set("X-File-ModTime", time.Unix(entry.ModTimeUnix, 0).UTC().Format(time.RFC3339Nano))
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("PUT /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		rel := r.URL.Query().Get("path")
		fromHost := r.URL.Query().Get("sourceHost")
		if fromHost == "" {
			fromHost = r.URL.Query().Get("from")
		}
		var mod time.Time
		if rawUnix := strings.TrimSpace(r.URL.Query().Get("modTimeUnix")); rawUnix != "" {
			if sec, pErr := strconv.ParseInt(rawUnix, 10, 64); pErr == nil && sec > 0 {
				mod = time.Unix(sec, 0).UTC()
			}
		} else if rawMtime := strings.TrimSpace(r.URL.Query().Get("mtime")); rawMtime != "" {
			mod, _ = time.Parse(time.RFC3339Nano, rawMtime)
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var conflict string
		if node.legacyOldNode {
			// Legacy node overwrites if remote is newer or equal, keeps local if strictly newer.
			abs := filepath.Join(root, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(abs), 0o755)
			if stInfo, statErr := os.Stat(abs); statErr == nil && !mod.IsZero() && stInfo.ModTime().After(mod) {
				// keep local
			} else {
				_ = os.WriteFile(abs, data, 0o644)
				if !mod.IsZero() {
					_ = os.Chtimes(abs, mod, mod)
				}
			}
		} else {
			var remoteVC VectorClock
			if rawVC := strings.TrimSpace(r.URL.Query().Get("vc")); rawVC != "" {
				remoteVC = ParseVectorClock(rawVC)
			}
			var modUnix int64
			if !mod.IsZero() {
				modUnix = mod.Unix()
			}
			entry := FileEntry{
				Path:        rel,
				Size:        int64(len(data)),
				ModTimeUnix: modUnix,
				VC:          remoteVC,
				UpdatedBy:   fromHost,
				UpdatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
			}
			_, conflict, err = ApplyRemoteFileEntryVerified(root, hostID, node.store, entry, data, "")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "conflict": conflict})
	})
	node.srv = httptest.NewServer(mux)
	t.Cleanup(node.srv.Close)
	return node
}

func TestDailyLogOfflineConcurrentMergeMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	rel := "workspaces/ops/memory/daily/2026-12-31.md"

	runCase := func(t *testing.T, name string, peerLegacy bool) {
		t.Helper()
		nodeA := newSyncFileTestNode(t, "host-a", false)
		nodeB := newSyncFileTestNode(t, "host-b", peerLegacy)

		t1 := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 12, 31, 10, 5, 0, 0, time.UTC)

		absA := filepath.Join(nodeA.root, filepath.FromSlash(rel))
		absB := filepath.Join(nodeB.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(absA), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(absB), 0o755); err != nil {
			t.Fatal(err)
		}
		contentA := "# 2026-12-31\n\n## 10:00 — Host A Offline\n- Deployed patch alpha.\n"
		contentB := "# 2026-12-31\n\n## 10:05 — Host B Offline\n- Audited backup integrity.\n"
		if err := os.WriteFile(absA, []byte(contentA), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(absA, t1, t1)
		if err := os.WriteFile(absB, []byte(contentB), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(absB, t2, t2)

		cfgA := &config.HubConfig{
			ProjectRoot: nodeA.root,
			Node:        &config.NodeConfig{ID: "host-a"},
			Sync: &config.SyncConfig{
				Peers: []config.SyncPeerConfig{{ID: "host-b", URL: nodeB.srv.URL}},
			},
		}
		svcA := New(cfgA)
		svcA.SetStore(nodeA.store)
		peerB := cfgA.Sync.Peers[0]

		// Run 4 rounds; Round 1 merges and pushes merged daily log back, Rounds 2..4 MUST transfer 0 files.
		for round := 1; round <= 4; round++ {
			sums, err := svcA.SyncWithPeerWithOptions(context.Background(), nil, peerB.URL, peerB.Token, "both", SyncOptions{
				SkipPortable: true,
				SkipDelta:    true,
			})
			if err != nil {
				t.Fatalf("%s round %d SyncWithPeer: %v", name, round, err)
			}
			totalFiles := 0
			for _, sum := range sums {
				totalFiles += sum.FilesSynced
			}
			if round >= 2 && totalFiles != 0 {
				t.Fatalf("%s round %d expected 0 file transfers, got totalFiles=%d sums=%+v", name, round, totalFiles, sums)
			}
		}

		// Verify both entries exist on BOTH nodes and NO .conflict- files were generated.
		gotA, err := os.ReadFile(absA)
		if err != nil {
			t.Fatal(err)
		}
		gotB, err := os.ReadFile(absB)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotA, gotB) {
			t.Fatalf("%s nodes diverged:\nA:\n%s\nB:\n%s", name, string(gotA), string(gotB))
		}
		for _, want := range []string{"Host A Offline", "Deployed patch alpha.", "Host B Offline", "Audited backup integrity."} {
			if !strings.Contains(string(gotA), want) {
				t.Fatalf("%s missing %q in merged daily log:\n%s", name, want, string(gotA))
			}
		}
		entries, _ := os.ReadDir(filepath.Dir(absA))
		for _, e := range entries {
			if strings.Contains(e.Name(), ".conflict-") {
				t.Fatalf("%s unexpected conflict file for daily log: %s", name, e.Name())
			}
		}
	}

	t.Run("NewToNew", func(t *testing.T) { runCase(t, "NewToNew", false) })
	t.Run("NewToOldHeterogeneous", func(t *testing.T) { runCase(t, "NewToOldHeterogeneous", true) })
}

func TestCoreMemoryConflictCopyTaggingAndConvergence(t *testing.T) {
	t.Parallel()
	rel := "workspaces/ops/memory/items/rule-deploy.md"
	nodeA := newSyncFileTestNode(t, "host-a", false)
	nodeB := newSyncFileTestNode(t, "host-b", false)

	t1 := time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 31, 11, 5, 0, 0, time.UTC)

	absA := filepath.Join(nodeA.root, filepath.FromSlash(rel))
	absB := filepath.Join(nodeB.root, filepath.FromSlash(rel))
	_ = os.MkdirAll(filepath.Dir(absA), 0o755)
	_ = os.MkdirAll(filepath.Dir(absB), 0o755)

	itemA := "---\nid: mem_deploy01\ntitle: Deploy Rule\nkind: rule\ntags:\n  - ops\nupdated_at: 2026-12-31T11:00:00Z\n---\nAlways run canary first on host-a.\n"
	itemB := "---\nid: mem_deploy01\ntitle: Deploy Rule\nkind: rule\ntags:\n  - ops\nupdated_at: 2026-12-31T11:05:00Z\n---\nAlways verify rollback checksum on host-b.\n"
	if err := os.WriteFile(absA, []byte(itemA), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(absA, t1, t1)
	if err := os.WriteFile(absB, []byte(itemB), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(absB, t2, t2)

	cfgA := &config.HubConfig{
		ProjectRoot: nodeA.root,
		Node:        &config.NodeConfig{ID: "host-a"},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{{ID: "host-b", URL: nodeB.srv.URL}},
		},
	}
	svcA := New(cfgA)
	svcA.SetStore(nodeA.store)
	peerB := cfgA.Sync.Peers[0]

	for round := 1; round <= 3; round++ {
		sums, err := svcA.SyncWithPeerWithOptions(context.Background(), nil, peerB.URL, peerB.Token, "both", SyncOptions{
			SkipPortable: true,
			SkipDelta:    true,
		})
		if err != nil {
			t.Fatalf("round %d SyncWithPeer: %v", round, err)
		}
		totalFiles := 0
		for _, sum := range sums {
			totalFiles += sum.FilesSynced
		}
		if round >= 2 && totalFiles != 0 {
			t.Fatalf("round %d expected 0 file transfers after conflict tagging, got totalFiles=%d sums=%+v", round, totalFiles, sums)
		}
	}

	// Host A should now hold canonical itemB AND a tagged conflict copy preserving itemA.
	gotMain, err := os.ReadFile(absA)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotMain), "rollback checksum on host-b") {
		t.Fatalf("expected newer remote content in canonical file, got:\n%s", string(gotMain))
	}
	conflictPath := filepath.Join(filepath.Dir(absA), "rule-deploy.conflict-host-a.md")
	gotConflict, err := os.ReadFile(conflictPath)
	if err != nil {
		t.Fatalf("expected conflict copy at %s: %v", conflictPath, err)
	}
	cs := string(gotConflict)
	for _, want := range []string{"sync-conflict", "conflict_of:", "conflict_source_host:", "conflict_detected_at:", "Always run canary first on host-a."} {
		if !strings.Contains(cs, want) {
			t.Fatalf("conflict copy missing %q:\n%s", want, cs)
		}
	}
}
