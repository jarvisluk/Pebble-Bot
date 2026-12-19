package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func r21PercentileDuration(samples []time.Duration, pct int) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	cp := make([]time.Duration, len(samples))
	copy(cp, samples)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := (len(cp)*pct + 99) / 100
	if idx < 1 {
		idx = 1
	}
	if idx > len(cp) {
		idx = len(cp)
	}
	return cp[idx-1]
}

func TestR21ModelsParallelHedgedRaceAndSWRSingleflight(t *testing.T) {
	const (
		slowDelay   = 150 * time.Millisecond
		fastDelay   = 10 * time.Millisecond
		concurrency = 16
	)
	var slowHits atomic.Int32
	var fastHits atomic.Int32

	slowPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slowHits.Add(1)
		select {
		case <-time.After(slowDelay):
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "unreachable"})
		case <-r.Context().Done():
			return
		}
	}))
	defer slowPeer.Close()

	fastPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fastHits.Add(1)
		select {
		case <-time.After(fastDelay):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models":     []string{"claude-sonnet-4-5", "claude-opus-4-5"},
				"modelNames": map[string]string{"claude-sonnet-4-5": "Claude Sonnet 4.5"},
			})
		case <-r.Context().Done():
			return
		}
	}))
	defer fastPeer.Close()

	// Measure serial baseline (slow first peer -> fast second peer, no SWR/singleflight).
	beforeSamples := make([]time.Duration, concurrency)
	cli := &http.Client{Timeout: 5 * time.Second}
	var wgBefore sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wgBefore.Add(1)
		go func(idx int) {
			defer wgBefore.Done()
			start := time.Now()
			resp1, err1 := cli.Get(slowPeer.URL + "/api/models?harness=claude")
			if err1 == nil {
				_ = resp1.Body.Close()
			}
			resp2, err2 := cli.Get(fastPeer.URL + "/api/models?harness=claude")
			if err2 == nil {
				_ = resp2.Body.Close()
			}
			beforeSamples[idx] = time.Since(start)
		}(i)
	}
	wgBefore.Wait()
	beforeP50 := r21PercentileDuration(beforeSamples, 50)
	beforeP95 := r21PercentileDuration(beforeSamples, 95)
	beforeP99 := r21PercentileDuration(beforeSamples, 99)

	// Reset counters for AFTER measurement against real HTTPServer.
	slowHits.Store(0)
	fastHits.Store(0)

	srv, localHub, _ := newPerfR2TestServer(t, "tok")
	if localHub.Config().Sync == nil {
		localHub.Config().Sync = &config.SyncConfig{}
	}
	localHub.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: "peer-slow", Label: "Slow Peer", URL: slowPeer.URL, Priority: 10},
		{ID: "peer-fast", Label: "Fast Peer", URL: fastPeer.URL, Priority: 20},
	}
	if srv.fleetPeerObs == nil {
		srv.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srv.fleetPeerObs["peer-slow"] = cluster.PeerObservation{Online: true, Harnesses: []string{"claude"}}
	srv.fleetPeerObs["peer-fast"] = cluster.PeerObservation{Online: true, Harnesses: []string{"claude"}}

	// 1. Cold start with 16 concurrent callers: parallel hedged race + singleflight.
	coldSamples := make([]time.Duration, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			start := time.Now()
			rec := doPerfReq(srv, http.MethodGet, "/api/models?harness=claude", "tok", "")
			coldSamples[idx] = time.Since(start)
			if rec.Code != http.StatusOK {
				t.Errorf("cold GET /api/models = %d %s", rec.Code, rec.Body.String())
				return
			}
			var got struct {
				Models     []string          `json:"models"`
				ModelNames map[string]string `json:"modelNames"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Errorf("decode cold models: %v", err)
				return
			}
			if len(got.Models) != 2 || got.Models[0] != "claude-sonnet-4-5" {
				t.Errorf("unexpected cold models: %+v", got)
			}
		}(i)
	}
	wg.Wait()
	coldP50 := r21PercentileDuration(coldSamples, 50)
	coldP95 := r21PercentileDuration(coldSamples, 95)
	coldP99 := r21PercentileDuration(coldSamples, 99)

	if got := fastHits.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced fast peer fetch on cold start, got %d", got)
	}
	if coldP95 >= slowDelay {
		t.Fatalf("expected hedged race cold P95 < %v (serial slow peer delay), got %v", slowDelay, coldP95)
	}

	// 2. Age cache entry past freshTTL (still inside 10m staleTTL): 16 concurrent SWR hits.
	srv.modelsCache.mu.Lock()
	for k, e := range srv.modelsCache.entries {
		e.cachedAt = time.Now().Add(-(modelsCacheFreshTTL + 5*time.Second))
		srv.modelsCache.entries[k] = e
	}
	srv.modelsCache.mu.Unlock()

	fastHitsBeforeSWR := fastHits.Load()
	swrSamples := make([]time.Duration, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			start := time.Now()
			rec := doPerfReq(srv, http.MethodGet, "/api/models?harness=claude", "tok", "")
			swrSamples[idx] = time.Since(start)
			if rec.Code != http.StatusOK {
				t.Errorf("stale SWR GET /api/models = %d %s", rec.Code, rec.Body.String())
			}
		}(i)
	}
	wg.Wait()
	swrP50 := r21PercentileDuration(swrSamples, 50)
	swrP95 := r21PercentileDuration(swrSamples, 95)
	swrP99 := r21PercentileDuration(swrSamples, 99)

	// Wait briefly for the single detached background refresh to finish.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fastHits.Load() > fastHitsBeforeSWR {
			break
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — wait for async SWR refresh in test
	}
	if delta := fastHits.Load() - fastHitsBeforeSWR; delta != 1 {
		t.Fatalf("expected exactly 1 background SWR refresh, got %d", delta)
	}

	// 3. Explicit ?fresh=1 bypasses cache synchronously.
	hitsBeforeFresh := fastHits.Load()
	freshRec := doPerfReq(srv, http.MethodGet, "/api/models?harness=claude&fresh=1", "tok", "")
	if freshRec.Code != http.StatusOK {
		t.Fatalf("fresh GET /api/models = %d %s", freshRec.Code, freshRec.Body.String())
	}
	if fastHits.Load() <= hitsBeforeFresh {
		t.Fatalf("expected ?fresh=1 to bypass cache and hit peer")
	}

	// 4. PUT /api/settings invalidates models cache.
	putRec := doPerfReq(srv, http.MethodPut, "/api/settings", "tok", `{"customHarnesses":[]}`)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d %s", putRec.Code, putRec.Body.String())
	}
	hitsBeforePostPut := fastHits.Load()
	postPutRec := doPerfReq(srv, http.MethodGet, "/api/models?harness=claude", "tok", "")
	if postPutRec.Code != http.StatusOK {
		t.Fatalf("post-PUT GET /api/models = %d %s", postPutRec.Code, postPutRec.Body.String())
	}
	if fastHits.Load() <= hitsBeforePostPut {
		t.Fatalf("expected PUT /api/settings to invalidate models cache")
	}

	t.Logf("R21_E2E_MODELS BEFORE(serial 2-peer) P50=%v P95=%v P99=%v", beforeP50, beforeP95, beforeP99)
	t.Logf("R21_E2E_MODELS AFTER(cold hedged+SF) P50=%v P95=%v P99=%v fastHits=%d slowHits=%d", coldP50, coldP95, coldP99, 1, slowHits.Load())
	t.Logf("R21_E2E_MODELS AFTER(stale SWR)      P50=%v P95=%v P99=%v", swrP50, swrP95, swrP99)
}

func TestR21SettingsTopoSWRAndSingleflight(t *testing.T) {
	const (
		probeDelay  = 50 * time.Millisecond
		concurrency = 16
	)
	srv, _, _ := newPerfR2TestServer(t, "tok")
	var probeCalls atomic.Int32
	srv.settingsTopoComputeOverride = func(ctx context.Context) (settingsTopoSnapshot, int64, int64) {
		probeCalls.Add(1)
		start := time.Now()
		select {
		case <-time.After(probeDelay):
		case <-ctx.Done():
		}
		ms := time.Since(start).Milliseconds()
		return settingsTopoSnapshot{
			harnesses: []hub.HarnessInfo{{ID: "claude", Label: "Claude", Installed: true}},
			localCap:  execplane.PeerCapability{},
		}, ms, 0
	}

	// Measure BEFORE baseline (direct synchronous uncached probe).
	beforeSamples := make([]time.Duration, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			start := time.Now()
			_, _, _ = srv.computeSettingsTopo(context.Background())
			beforeSamples[idx] = time.Since(start)
		}(i)
	}
	wg.Wait()
	beforeP50 := r21PercentileDuration(beforeSamples, 50)
	beforeP95 := r21PercentileDuration(beforeSamples, 95)
	beforeP99 := r21PercentileDuration(beforeSamples, 99)

	probeCalls.Store(0)

	// 1. Cold miss with 16 concurrent callers coalesces into 1 computeSettingsTopo call.
	coldSamples := make([]time.Duration, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			start := time.Now()
			rec := doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
			coldSamples[idx] = time.Since(start)
			if rec.Code != http.StatusOK {
				t.Errorf("cold GET /api/settings = %d %s", rec.Code, rec.Body.String())
			}
		}(i)
	}
	wg.Wait()
	coldP50 := r21PercentileDuration(coldSamples, 50)
	coldP95 := r21PercentileDuration(coldSamples, 95)
	coldP99 := r21PercentileDuration(coldSamples, 99)

	if got := probeCalls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced computeSettingsTopo call on cold start, got %d", got)
	}

	// 2. Age topo cache past settingsTopoFreshTTL (still well inside 10m settingsTopoStaleTTL).
	srv.settingsTopoCacheMu.Lock()
	srv.settingsTopoCachedAt = time.Now().Add(-(settingsTopoFreshTTL + 2*time.Minute))
	srv.settingsTopoCacheMu.Unlock()

	callsBeforeSWR := probeCalls.Load()
	swrSamples := make([]time.Duration, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			start := time.Now()
			rec := doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
			swrSamples[idx] = time.Since(start)
			if rec.Code != http.StatusOK {
				t.Errorf("stale SWR GET /api/settings = %d %s", rec.Code, rec.Body.String())
			}
		}(i)
	}
	wg.Wait()
	swrP50 := r21PercentileDuration(swrSamples, 50)
	swrP95 := r21PercentileDuration(swrSamples, 95)
	swrP99 := r21PercentileDuration(swrSamples, 99)

	if swrP95 >= probeDelay {
		t.Fatalf("expected stale SWR P95 < %v, got %v", probeDelay, swrP95)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if probeCalls.Load() > callsBeforeSWR {
			break
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — wait for async SWR refresh in test
	}
	if delta := probeCalls.Load() - callsBeforeSWR; delta != 1 {
		t.Fatalf("expected exactly 1 background SWR topo refresh, got %d", delta)
	}

	// 3. ?fresh=1 forces synchronous refresh.
	callsBeforeFresh := probeCalls.Load()
	freshRec := doPerfReq(srv, http.MethodGet, "/api/settings?fresh=1", "tok", "")
	if freshRec.Code != http.StatusOK {
		t.Fatalf("fresh GET /api/settings = %d %s", freshRec.Code, freshRec.Body.String())
	}
	if probeCalls.Load() <= callsBeforeFresh {
		t.Fatalf("expected ?fresh=1 to force synchronous topo refresh")
	}

	// 4. PUT /api/settings updates are reflected immediately.
	putRec := doPerfReq(srv, http.MethodPut, "/api/settings", "tok", `{"node":{"name":"R21Mini"}}`)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d %s", putRec.Code, putRec.Body.String())
	}
	postPutRec := doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
	if postPutRec.Code != http.StatusOK {
		t.Fatalf("post-PUT GET /api/settings = %d %s", postPutRec.Code, postPutRec.Body.String())
	}
	var got struct {
		Node struct {
			Name string `json:"name"`
		} `json:"node"`
	}
	if err := json.Unmarshal(postPutRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode post-PUT settings: %v", err)
	}
	if got.Node.Name != "R21Mini" {
		t.Fatalf("expected node.name=R21Mini after PUT, got %q", got.Node.Name)
	}

	// 5. PrewarmSettingsTopo populates cache asynchronously after invalidation.
	srv.invalidateSettingsTopoCache()
	callsBeforeWarm := probeCalls.Load()
	srv.PrewarmSettingsTopo()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if probeCalls.Load() > callsBeforeWarm {
			break
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — wait for async prewarm in test
	}
	if probeCalls.Load() <= callsBeforeWarm {
		t.Fatalf("expected PrewarmSettingsTopo to populate cache asynchronously")
	}

	t.Logf("R21_E2E_SETTINGS BEFORE(sync uncached) P50=%v P95=%v P99=%v", beforeP50, beforeP95, beforeP99)
	t.Logf("R21_E2E_SETTINGS AFTER(cold SF)        P50=%v P95=%v P99=%v", coldP50, coldP95, coldP99)
	t.Logf("R21_E2E_SETTINGS AFTER(stale SWR)      P50=%v P95=%v P99=%v", swrP50, swrP95, swrP99)
}
