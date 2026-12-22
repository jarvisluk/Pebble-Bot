package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newWP4TestServer(t *testing.T, bots []config.BotConfig) (*HTTPServer, *hub.Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	for i := range bots {
		if bots[i].Workspace == "" {
			bots[i].Workspace = filepath.Join(tmp, "workspaces", bots[i].ID)
		}
		if bots[i].Harness == "" {
			bots[i].Harness = "opencode"
		}
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        bots,
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv, h, store
}

func TestHarnessCacheHitCoalescingAndIsolation(t *testing.T) {
	t.Parallel()
	srv, _, _ := newWP4TestServer(t, []config.BotConfig{{ID: "ops", Name: "Ops"}})
	srv.harnessesCacheTTL = 5 * time.Second

	var calls atomic.Int32
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	srv.harnessesComputeFn = func(_ context.Context, forwarded bool) (peerHarnessesResponse, error) {
		n := calls.Add(1)
		if n == 1 {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-gate
		}
		peerTag := "mesh"
		if forwarded {
			peerTag = "forwarded"
		}
		return peerHarnessesResponse{
			PeerID: peerTag,
			Harnesses: []hub.HarnessInfo{
				{ID: "opencode", Installed: true, AuthStatus: "ready"},
			},
		}, nil
	}

	// Concurrent requests for the same key should coalesce via singleflight.
	const callers = 6
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/harnesses", nil)
			req.Host = "127.0.0.1:3789"
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				errs <- fmt.Errorf("status=%d body=%s", rec.Code, rec.Body.String())
				return
			}
			var resp peerHarnessesResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				errs <- err
				return
			}
			if resp.PeerID != "mesh" {
				errs <- fmt.Errorf("peerId=%q, want mesh", resp.PeerID)
			}
		}()
	}
	<-entered
	runtime.Gosched()
	close(gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent GET /api/harnesses error: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected singleflight coalesced calls=1, got %d", got)
	}

	// Repeat request hits cache without calling compute again.
	{
		req := httptest.NewRequest(http.MethodGet, "/api/harnesses", nil)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("cached GET /api/harnesses status=%d", rec.Code)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("expected cache hit calls=1, got %d", got)
		}
	}

	// Forwarded request uses a distinct cache key.
	{
		req := httptest.NewRequest(http.MethodGet, "/api/harnesses", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set(headerPeerForwarded, "1")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("forwarded GET /api/harnesses status=%d", rec.Code)
		}
		var resp peerHarnessesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal forwarded response: %v", err)
		}
		if resp.PeerID != "forwarded" {
			t.Fatalf("forwarded peerId=%q, want forwarded", resp.PeerID)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("expected forwarded key miss calls=2, got %d", got)
		}
	}

	// fresh=1 bypasses cache.
	{
		req := httptest.NewRequest(http.MethodGet, "/api/harnesses?fresh=1", nil)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("fresh GET /api/harnesses status=%d", rec.Code)
		}
		if got := calls.Load(); got != 3 {
			t.Fatalf("expected fresh=1 calls=3, got %d", got)
		}
	}

	// Disabling cache via TTL=0 always recomputes.
	srv.harnessesCacheTTL = 0
	for range 2 {
		req := httptest.NewRequest(http.MethodGet, "/api/harnesses", nil)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("uncached GET /api/harnesses status=%d", rec.Code)
		}
	}
	if got := calls.Load(); got != 5 {
		t.Fatalf("expected ttl=0 calls=5, got %d", got)
	}
}

func TestHarnessEnrichSnapshotDoesNotMutateInput(t *testing.T) {
	t.Parallel()
	srv, _, _ := newWP4TestServer(t, []config.BotConfig{{ID: "ops", Name: "Ops"}})
	orig := []hub.HarnessInfo{{ID: "opencode", Installed: true, AuthStatus: "ready"}}
	peers := []meshPeerView{{ID: "self", Name: "Self", IsSelf: true, Online: true}}
	caps := map[string]execplane.PeerCapability{}

	enriched := srv.enrichHarnessesWithMeshSnapshot(orig, peers, caps)
	if len(orig[0].MeshReadyPeers) != 0 || len(orig[0].MeshInstalledPeers) != 0 {
		t.Fatalf("input slice mutated in place: %+v", orig[0])
	}
	if len(enriched[0].MeshReadyPeers) != 1 || len(enriched[0].MeshInstalledPeers) != 1 {
		t.Fatalf("expected enriched self peer ref, got %+v", enriched[0])
	}
}

func TestBotMsgHTTPCacheLRUEviction(t *testing.T) {
	t.Parallel()
	srv, _, store := newWP4TestServer(t, []config.BotConfig{{ID: "alpha", Name: "Alpha"}})
	_, err := store.AppendMessage(state.ChatMessage{ID: "m1", BotID: "alpha", Role: "user", Text: "hello"})
	if err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	getMsgs := func(limit int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/bots/alpha/messages?limit=%d", limit), nil)
		req.Host = "127.0.0.1:3789"
		req.SetPathValue("id", "alpha")
		rec := httptest.NewRecorder()
		srv.handleBotMessages(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET messages limit=%d status=%d body=%s", limit, rec.Code, rec.Body.String())
		}
	}

	// Fill cache to capacity: limit=1..64.
	for limit := 1; limit <= maxBotMsgHTTPCacheEntries; limit++ {
		getMsgs(limit)
	}
	// Touch limit=1 so it becomes MRU; limit=2 becomes LRU.
	getMsgs(1)

	// Insert limit=65: must evict only limit=2 (not wipe the entire map).
	getMsgs(maxBotMsgHTTPCacheEntries + 1)

	srv.botMsgHTTPMu.Lock()
	defer srv.botMsgHTTPMu.Unlock()
	if got := len(srv.botMsgHTTPCache); got != maxBotMsgHTTPCacheEntries {
		t.Fatalf("expected cache len=%d after LRU eviction, got %d", maxBotMsgHTTPCacheEntries, got)
	}
	if _, ok := srv.botMsgHTTPCache[botMsgHTTPCacheKey{botID: "alpha", limit: 1}]; !ok {
		t.Fatalf("expected hot MRU key limit=1 to remain cached")
	}
	if _, ok := srv.botMsgHTTPCache[botMsgHTTPCacheKey{botID: "alpha", limit: 2}]; ok {
		t.Fatalf("expected cold LRU key limit=2 to be evicted")
	}
	if _, ok := srv.botMsgHTTPCache[botMsgHTTPCacheKey{botID: "alpha", limit: maxBotMsgHTTPCacheEntries + 1}]; !ok {
		t.Fatalf("expected new key limit=%d to be cached", maxBotMsgHTTPCacheEntries+1)
	}
}
