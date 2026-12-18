package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkR13_ClusterStatus_AfterPeerHeartbeat(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Bots:        []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "peer-a", Label: "Peer A", URL: "http://127.0.0.1:9999", Priority: 20},
				{ID: "peer-b", Label: "Peer B", URL: "http://127.0.0.1:9998", Priority: 30},
			},
		},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)
	srv.fleetObsMu.Lock()
	srv.fleetPeerObs = map[string]cluster.PeerObservation{
		"peer-a": {HostID: "peer-a", Online: true, Version: protocol.AppVersion, OS: "darwin", Arch: "arm64", LastSeenAt: time.Now()},
		"peer-b": {HostID: "peer-b", Online: true, Version: protocol.AppVersion, OS: "linux", Arch: "amd64", LastSeenAt: time.Now()},
	}
	srv.fleetObsMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
	req.Header.Set(protocol.HeaderProtocol, currentProtocolHeaderVal)

	// Warm initial snapshot.
	warmRec := httptest.NewRecorder()
	srv.handleClusterStatus(warmRec, req)
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warm status=%d", warmRec.Code)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Simulate periodic peer heartbeat advancing obs.LastSeenAt without topology/state change.
		srv.fleetObsMu.Lock()
		obs := srv.fleetPeerObs["peer-a"]
		obs.LastSeenAt = obs.LastSeenAt.Add(time.Second)
		srv.fleetPeerObs["peer-a"] = obs
		srv.fleetObsMu.Unlock()

		rec := httptest.NewRecorder()
		srv.handleClusterStatus(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkR13_SyncPortableGet_IdleSWR(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	bots := make([]config.BotConfig, 8)
	for i := range bots {
		id := "bot-" + string(rune('a'+i))
		bots[i] = config.BotConfig{ID: id, Name: "Bot " + id, Workspace: dir, Harness: "codex", Model: "gpt-5"}
	}
	cfg := &config.HubConfig{ProjectRoot: dir, Bots: bots}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)

	req := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req.Header.Set(protocol.HeaderVersion, protocol.AppVersion)

	// Prime cache.
	warmRec := httptest.NewRecorder()
	srv.handleSyncPortableGet(warmRec, req)
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warm status=%d", warmRec.Code)
	}
	etag := warmRec.Header().Get("ETag")
	req304 := httptest.NewRequest(http.MethodGet, "/api/sync/portable", nil)
	req304.Header.Set(protocol.HeaderVersion, protocol.AppVersion)
	if etag != "" {
		req304.Header.Set("If-None-Match", etag)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Simulate an idle 2-minute gap between peer sync polls (past 5s freshTTL, within SWR window).
		srv.portableCache.mu.Lock()
		if srv.portableCache.entry != nil {
			srv.portableCache.entry.freshUntil = time.Now().Add(-2 * time.Minute)
			srv.portableCache.entry.staleUntil = srv.portableCache.entry.freshUntil.Add(portableExportStaleTTL)
			srv.portableCache.bgRefreshing.Store(true) // keep benchmark deterministic without spawning unbounded goroutines
		}
		srv.portableCache.mu.Unlock()

		rec := httptest.NewRecorder()
		srv.handleSyncPortableGet(rec, req304)
		if rec.Code != http.StatusNotModified && rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkR13_SyncManifest_304(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Bots:        []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)

	warmReq := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	warmRec := httptest.NewRecorder()
	srv.handleSyncManifest(warmRec, warmReq)
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warm status=%d", warmRec.Code)
	}
	etag := warmRec.Header().Get("ETag")
	req := httptest.NewRequest(http.MethodGet, "/api/sync/manifest?media=1", nil)
	req.Header.Set("If-None-Match", etag)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		srv.handleSyncManifest(rec, req)
		if rec.Code != http.StatusNotModified {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkR13_SyncLivePost(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Bots:        []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)
	payload := []byte(`{"originHost":"peer-remote","reconcile":false,"events":[]}`)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/sync/live", bytes.NewReader(payload))
		rec := httptest.NewRecorder()
		srv.handleSyncLivePost(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func TestR13_ClusterStatus_HeartbeatPreservesRenderedCache(t *testing.T) {
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Bots:        []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "peer-a", Label: "Peer A", URL: "http://127.0.0.1:9999", Priority: 20},
			},
		},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)
	srv.fleetObsMu.Lock()
	srv.fleetPeerObs = map[string]cluster.PeerObservation{
		"peer-a": {HostID: "peer-a", Online: true, Version: protocol.AppVersion, LastSeenAt: time.Now()},
	}
	srv.fleetObsMu.Unlock()

	rt := srv.fleetRuntime()
	h1 := srv.collectClusterStatusFastState(rt).stateHash

	// Heartbeat only advances LastSeenAt (which is not in clusterStatusResponse).
	srv.fleetObsMu.Lock()
	obs := srv.fleetPeerObs["peer-a"]
	obs.LastSeenAt = obs.LastSeenAt.Add(30 * time.Second)
	srv.fleetPeerObs["peer-a"] = obs
	srv.fleetObsMu.Unlock()

	h2 := srv.collectClusterStatusFastState(rt).stateHash
	if h1 != h2 {
		t.Fatalf("expected LastSeenAt heartbeat to preserve stateHash, got %d != %d", h1, h2)
	}

	// Changing a rendered field (Online) must invalidate stateHash.
	srv.fleetObsMu.Lock()
	obs.Online = false
	srv.fleetPeerObs["peer-a"] = obs
	srv.fleetObsMu.Unlock()

	h3 := srv.collectClusterStatusFastState(rt).stateHash
	if h3 == h2 {
		t.Fatalf("expected Online flip to change stateHash, both=%d", h3)
	}
}

func TestR13_SyncPortableGet_IdleSWRAndImmediateInvalidation(t *testing.T) {
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Bots:        []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)

	first, err := srv.getOrBuildPortableExport()
	if err != nil || first == nil {
		t.Fatalf("first export: entry=%v err=%v", first, err)
	}
	// Simulate 2-minute idle gap (past freshUntil, within 10m staleUntil).
	srv.portableCache.mu.Lock()
	srv.portableCache.entry.freshUntil = time.Now().Add(-2 * time.Minute)
	srv.portableCache.entry.staleUntil = srv.portableCache.entry.freshUntil.Add(portableExportStaleTTL)
	srv.portableCache.bgRefreshing.Store(true)
	srv.portableCache.mu.Unlock()

	second, err := srv.getOrBuildPortableExport()
	if err != nil || second != first {
		t.Fatalf("expected stale-while-revalidate hit to return cached entry, got same=%v err=%v", second == first, err)
	}

	// Mutation invalidation must immediately drop the cached entry.
	srv.invalidatePortableExportCache()
	third, err := srv.getOrBuildPortableExport()
	if err != nil || third == nil || third == first {
		t.Fatalf("expected fresh rebuild after invalidation, same=%v err=%v", third == first, err)
	}
}
