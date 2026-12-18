package channel

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
)

func newSyncAPI100xBenchServer(tb testing.TB, fileCount int) (*HTTPServer, string) {
	tb.Helper()
	dir := tb.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		tb.Fatalf("mkdir ws: %v", err)
	}
	for i := 0; i < fileCount; i++ {
		p := filepath.Join(ws, fmt.Sprintf("doc_%04d.md", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("# Doc %04d\nsync benchmark payload\n", i)), 0o644); err != nil {
			tb.Fatalf("write file %d: %v", i, err)
		}
	}
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws}},
	}
	h := hub.New(cfg, st, nil, nil)
	tb.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	return srv, dir
}

func openBenchEventLog(tb testing.TB, h *hub.Hub, dir string) *eventlog.Log {
	tb.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		tb.Fatalf("GenerateKey: %v", err)
	}
	evLog, err := h.OpenEventLog(filepath.Join(dir, "eventlog.db"), priv)
	if err != nil {
		tb.Fatalf("OpenEventLog: %v", err)
	}
	return evLog
}

func TestSyncAPI100x_ManifestDualSlotNoThrash(t *testing.T) {
	t.Parallel()
	srv, _ := newSyncAPI100xBenchServer(t, 12)

	reqWith := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	reqWith.Header.Set("Accept-Encoding", "gzip")
	reqWithout := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=0", nil)
	reqWithout.Header.Set("Accept-Encoding", "gzip")

	rec1 := httptest.NewRecorder()
	srv.handleSyncManifest(rec1, reqWith)
	if rec1.Code != http.StatusOK || rec1.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("withMedia status=%d enc=%q", rec1.Code, rec1.Header().Get("Content-Encoding"))
	}

	rec2 := httptest.NewRecorder()
	srv.handleSyncManifest(rec2, reqWithout)
	if rec2.Code != http.StatusOK || rec2.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("withoutMedia status=%d enc=%q", rec2.Code, rec2.Header().Get("Content-Encoding"))
	}

	st := srv.syncManifestCacheState()
	pWith := st.withMedia.Load()
	pWithout := st.withoutMedia.Load()
	if pWith == nil || pWithout == nil {
		t.Fatalf("expected both dual-slot atomic payloads to remain populated: with=%v without=%v", pWith != nil, pWithout != nil)
	}

	// Alternating requests should reuse exact same payload pointers without thrashing.
	rec3 := httptest.NewRecorder()
	srv.handleSyncManifest(rec3, reqWith)
	if st.withMedia.Load() != pWith || st.withoutMedia.Load() != pWithout {
		t.Fatalf("expected dual-slot payloads to remain stable across alternating media=1/media=0 requests")
	}
}

func TestSyncAPI100x_ClusterStatusVolatileRTTPreservesSlowSnap(t *testing.T) {
	t.Parallel()
	srv, _ := newSyncAPI100xBenchServer(t, 1)

	// Prime the cluster status cache once.
	req := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
	rec := httptest.NewRecorder()
	srv.handleClusterStatus(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("initial cluster status=%d", rec.Code)
	}

	// Collect fast state twice and confirm topoHash matches and BusyBotsSnapshot works without SQLite.
	rt := srv.fleetRuntime()
	fast1 := srv.collectClusterStatusFastState(rt)
	fast2 := srv.collectClusterStatusFastState(rt)
	if fast1.topoHash != fast2.topoHash {
		t.Fatalf("expected stable topoHash: %x vs %x", fast1.topoHash, fast2.topoHash)
	}
	if busy := srv.hub.BusyBotsSnapshot(); len(busy) != 0 {
		t.Fatalf("expected 0 busy bots in idle hub, got %d", len(busy))
	}
}

func TestSyncAPI100x_MeshReplayZeroSQLiteFastPath(t *testing.T) {
	t.Parallel()
	srv, dir := newSyncAPI100xBenchServer(t, 1)
	evLog := openBenchEventLog(t, srv.hub, dir)
	ctx := context.Background()

	// First call initializes meshReplayInit & meshReplayLastGen.
	res1, err := srv.replayMeshEventLog(ctx, mesh.PeerID{}, eventlog.ReconcileStats{})
	if err != nil {
		t.Fatalf("first replayMeshEventLog: %v", err)
	}
	if res1.ReplayedMessages != 0 {
		t.Fatalf("expected 0 replayed messages, got %d", res1.ReplayedMessages)
	}

	srv.meshReplayMu.Lock()
	initialized := srv.meshReplayInit
	gen1 := srv.meshReplayLastGen
	srv.meshReplayMu.Unlock()
	if !initialized {
		t.Fatalf("expected meshReplayInit=true after clean replay")
	}

	// Second call with Received=0 and unchanged LocalAppendGen hits zero-SQLite fast path.
	res2, err := srv.replayMeshEventLog(ctx, mesh.PeerID{}, eventlog.ReconcileStats{})
	if err != nil {
		t.Fatalf("second replayMeshEventLog: %v", err)
	}
	if res2.ReplayedMessages != 0 {
		t.Fatalf("expected 0 replayed messages on fast path, got %d", res2.ReplayedMessages)
	}

	// Append a local event -> LocalAppendGen increments -> next replay advances gen.
	if _, err := evLog.AppendLocal(ctx, "task:sync-1", "task.created", []byte(`{"id":"sync-1"}`)); err != nil {
		t.Fatalf("AppendLocal: %v", err)
	}
	if _, err := srv.replayMeshEventLog(ctx, mesh.PeerID{}, eventlog.ReconcileStats{}); err != nil {
		t.Fatalf("third replayMeshEventLog: %v", err)
	}
	srv.meshReplayMu.Lock()
	gen2 := srv.meshReplayLastGen
	srv.meshReplayMu.Unlock()
	if gen2 <= gen1 {
		t.Fatalf("expected meshReplayLastGen to advance after append: gen1=%d gen2=%d", gen1, gen2)
	}
}

// BenchmarkSyncAPI100x_ManifestHTTP compares GET /api/sync/manifest?media=1 (gzip)
// after a single-file write:
// - Before: full cache invalidation + 500-file disk walk + JSON marshal + gzip.
// - After: O(N) PatchManifestEntry + lock-free dual-slot pre-serialized gzip cache.
func BenchmarkSyncAPI100x_ManifestHTTP_AfterSingleFileWrite(b *testing.B) {
	b.Run("Before_InvalidateAndFullRebuild_500Files", func(b *testing.B) {
		srv, _ := newSyncAPI100xBenchServer(b, 500)
		svc := srv.syncService()
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			svc.InvalidateManifestCache()
			rec := httptest.NewRecorder()
			srv.handleSyncManifest(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})

	b.Run("After_PatchAndDualSlotCache_500Files", func(b *testing.B) {
		srv, dir := newSyncAPI100xBenchServer(b, 500)
		svc := srv.syncService()
		req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		// Warm cache once.
		warm := httptest.NewRecorder()
		srv.handleSyncManifest(warm, req)
		if warm.Code != http.StatusOK {
			b.Fatalf("warm status=%d", warm.Code)
		}
		entry := syncer.FileEntry{
			Path:        "workspaces/alpha/doc_0250.md",
			SHA256:      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			Size:        34,
			ModTimeUnix: 1797605000,
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			entry.ModTimeUnix = 1797605000 + int64(i)
			svc.PatchManifestEntry(dir, entry)
			rec := httptest.NewRecorder()
			srv.handleSyncManifest(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})

	b.Run("After_WarmAlternatingMedia1AndMedia0_Gzip", func(b *testing.B) {
		srv, _ := newSyncAPI100xBenchServer(b, 500)
		reqWith := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
		reqWith.Header.Set("Accept-Encoding", "gzip")
		reqWithout := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=0", nil)
		reqWithout.Header.Set("Accept-Encoding", "gzip")
		srv.handleSyncManifest(httptest.NewRecorder(), reqWith)
		srv.handleSyncManifest(httptest.NewRecorder(), reqWithout)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := reqWith
			if i&1 == 1 {
				req = reqWithout
			}
			rec := httptest.NewRecorder()
			srv.handleSyncManifest(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})
}

// BenchmarkSyncAPI100x_ClusterStatus compares GET /api/cluster/status:
// - Before: uncached hub.Status("") SQLite queries + full slow snapshot + JSON marshal.
// - After: lock-free cached snapshot + stable topoHash + pure in-memory BusyBotsSnapshot().
func BenchmarkSyncAPI100x_ClusterStatus_VolatileRTTChurn(b *testing.B) {
	b.Run("Before_UncachedStatusWithSQLite", func(b *testing.B) {
		srv, _ := newSyncAPI100xBenchServer(b, 1)
		rt := srv.fleetRuntime()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := srv.hub.Status(""); err != nil {
				b.Fatalf("hub.Status: %v", err)
			}
			fast := srv.collectClusterStatusFastState(rt)
			slow := srv.collectClusterSlowSnapshot(context.Background(), fast.selfHostID, fast.activeHostID, nil)
			resp := srv.assembleClusterStatusResponse(&fast, slow)
			if _, err := json.Marshal(resp); err != nil {
				b.Fatalf("marshal: %v", err)
			}
		}
	})

	b.Run("After_CachedWithBusyBotsSnapshot", func(b *testing.B) {
		srv, _ := newSyncAPI100xBenchServer(b, 1)
		req := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
		warm := httptest.NewRecorder()
		srv.handleClusterStatus(warm, req)
		if warm.Code != http.StatusOK {
			b.Fatalf("warm status=%d", warm.Code)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			srv.handleClusterStatus(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})
}

func newSyncAPI100xPortableServer(tb testing.TB, botCount int) *HTTPServer {
	tb.Helper()
	dir := tb.TempDir()
	bots := make([]config.BotConfig, 0, botCount)
	for i := 0; i < botCount; i++ {
		id := fmt.Sprintf("bot-%02d", i)
		ws := filepath.Join(dir, "workspaces", id)
		if err := os.MkdirAll(ws, 0o755); err != nil {
			tb.Fatalf("mkdir ws: %v", err)
		}
		bots = append(bots, config.BotConfig{
			ID:          id,
			Name:        fmt.Sprintf("Bot %02d", i),
			Description: "Realistic portable config payload for benchmark gzip compression",
			Workspace:   ws,
			Harness:     "claude",
			Model:       "claude-sonnet-4-5",
		})
	}
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{ProjectRoot: dir, Bots: bots}
	h := hub.New(cfg, st, nil, nil)
	tb.Cleanup(func() { h.Close() })
	return NewHTTPServer(h, cfg.HTTP)
}

// BenchmarkSyncAPI100x_SyncPortable compares GET /api/sync/portable (gzip):
// - Before: cold ExportPortableCoalesced + JSON marshal + gzip on request path.
// - After: prewarmed lock-free SWR atomic pointer + pre-gzipped bytes.
func BenchmarkSyncAPI100x_SyncPortable_GzipServe(b *testing.B) {
	b.Run("Before_ColdExportMarshalAndGzip", func(b *testing.B) {
		srv := newSyncAPI100xPortableServer(b, 10)
		svc := srv.syncService()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			snap, err := svc.ExportPortableCoalesced(srv.hub.ExportPortableBundle)
			if err != nil {
				b.Fatalf("ExportPortableCoalesced: %v", err)
			}
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			if _, err := gz.Write(snap.JSONBytes); err != nil {
				b.Fatalf("gzip write: %v", err)
			}
			if err := gz.Close(); err != nil {
				b.Fatalf("gzip close: %v", err)
			}
		}
	})

	b.Run("After_LockFreePreGzippedSWR", func(b *testing.B) {
		srv := newSyncAPI100xPortableServer(b, 10)
		req := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		warm := httptest.NewRecorder()
		srv.handleSyncPortableGet(warm, req)
		if warm.Code != http.StatusOK || warm.Header().Get("Content-Encoding") != "gzip" {
			b.Fatalf("warm status=%d enc=%q len=%d", warm.Code, warm.Header().Get("Content-Encoding"), warm.Body.Len())
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			srv.handleSyncPortableGet(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})
}

// BenchmarkSyncAPI100x_MeshSync compares steady-state POST /api/mesh/sync
// post-reconcile replay + eventlog flush overhead:
// - Before: cold replay (3x loadHLCMeta + evLog.QueryAll) on every sync.
// - After: zero-SQLite LocalAppendGen fast path + zero-alloc empty FlushEventLog.
func BenchmarkSyncAPI100x_MeshSync_NoOpReplayAndFlush(b *testing.B) {
	b.Run("Before_SQLiteReplayOnEverySync", func(b *testing.B) {
		srv, dir := newSyncAPI100xBenchServer(b, 1)
		_ = openBenchEventLog(b, srv.hub, dir)
		ctx := context.Background()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			// Force old path (no generation fast-path).
			srv.meshReplayMu.Lock()
			srv.meshReplayInit = false
			srv.meshReplayMu.Unlock()
			_ = srv.hub.FlushEventLog(ctx)
			if _, err := srv.replayMeshEventLog(ctx, mesh.PeerID{}, eventlog.ReconcileStats{}); err != nil {
				b.Fatalf("replayMeshEventLog: %v", err)
			}
		}
	})

	b.Run("After_ZeroSQLiteGenFastPathAndEmptyFlush", func(b *testing.B) {
		srv, dir := newSyncAPI100xBenchServer(b, 1)
		_ = openBenchEventLog(b, srv.hub, dir)
		ctx := context.Background()
		// Prime once.
		if _, err := srv.replayMeshEventLog(ctx, mesh.PeerID{}, eventlog.ReconcileStats{}); err != nil {
			b.Fatalf("prime replayMeshEventLog: %v", err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = srv.hub.FlushEventLog(ctx)
			if _, err := srv.replayMeshEventLog(ctx, mesh.PeerID{}, eventlog.ReconcileStats{}); err != nil {
				b.Fatalf("replayMeshEventLog: %v", err)
			}
		}
	})
}
