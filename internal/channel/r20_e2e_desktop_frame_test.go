package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func r20PercentileMs(samples []time.Duration, p float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := make([]time.Duration, len(samples))
	copy(cp, samples)
	slices.Sort(cp)
	idx := int(float64(len(cp)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return float64(cp[idx].Microseconds()) / 1000.0
}

func TestR20ActiveStreamThrottlingAndSWR(t *testing.T) {
	fakeJPEG := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0x4A, 0x46}, 256)

	var peerCaptures atomic.Int64
	var peerRawHits atomic.Int64
	refreshDone := make(chan struct{}, 8)
	captureDelay := 40 * time.Millisecond

	peerTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/peer/desktop/frame" {
			http.NotFound(w, r)
			return
		}
		peerCaptures.Add(1)
		if r.URL.Query().Get("raw") == "1" {
			peerRawHits.Add(1)
		}
		timer := time.NewTimer(captureDelay)
		select {
		case <-r.Context().Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Frame-Width", "1280")
		w.Header().Set("X-Frame-Height", "720")
		_, _ = w.Write(fakeJPEG)
		select {
		case refreshDone <- struct{}{}:
		default:
		}
	}))
	defer peerTS.Close()

	cfg := &config.HubConfig{
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "mac-mini", URL: peerTS.URL, Token: "tok"},
			},
		},
	}
	srv := &HTTPServer{hub: hub.New(cfg, nil, nil, nil)}
	pool := newPeerTunnelPool(peerTunnelPoolOptions{idleTTL: time.Minute})
	defer srv.setPeerPoolForTest(pool)()

	const pollers = 16
	const waves = 4

	runConcurrentWave := func(urlPath string, wantThrottle string) []time.Duration {
		t.Helper()
		latencies := make([]time.Duration, pollers)
		var wg sync.WaitGroup
		wg.Add(pollers)
		for i := 0; i < pollers; i++ {
			go func(idx int) {
				defer wg.Done()
				start := time.Now()
				req := httptest.NewRequest(http.MethodGet, urlPath, nil)
				rec := httptest.NewRecorder()
				srv.handleDesktopFrame(rec, req)
				latencies[idx] = time.Since(start)
				if rec.Code != http.StatusOK {
					t.Errorf("poller %d status=%d body=%s", idx, rec.Code, rec.Body.String())
					return
				}
				if got := rec.Header().Get(headerPebbleFrameThrottled); got != wantThrottle {
					t.Errorf("poller %d %s=%q, want %q", idx, headerPebbleFrameThrottled, got, wantThrottle)
				}
				if !bytes.Equal(rec.Body.Bytes(), fakeJPEG) {
					t.Errorf("poller %d jpeg mismatch: got %d bytes", idx, rec.Body.Len())
				}
			}(i)
		}
		wg.Wait()
		return latencies
	}

	rawKey := desktopFrameCacheKey{
		target:   "host:mac-mini",
		windowID: "",
		maxDim:   1280,
		quality:  75,
		rawOnly:  true,
	}

	// --- BEFORE: No active stream throttling; 5s-old cache expires past 1.2s StaleTTL every wave ---
	var beforeLatencies []time.Duration
	beforeStartCaptures := peerCaptures.Load()
	for w := 0; w < waves; w++ {
		srv.frameCache().put(rawKey, newCachedDesktopFrameFromRawJPEG(fakeJPEG, time.Now().Add(-5*time.Second).UnixNano()))
		beforeLatencies = append(beforeLatencies, runConcurrentWave("/api/desktop/frame?target=host:mac-mini&maxDim=1280&quality=75&raw=1", "")...)
	}
	beforeCaptures := peerCaptures.Load() - beforeStartCaptures
	if beforeCaptures != waves {
		t.Fatalf("before: expected %d coalesced captures across %d waves, got %d", waves, waves, beforeCaptures)
	}
	if peerRawHits.Load() != beforeCaptures {
		t.Fatalf("expected peer frame fetches to prefer raw=1 JPEG, rawHits=%d total=%d", peerRawHits.Load(), beforeCaptures)
	}

	// --- AFTER (1): Same target has an active live V2/Mesh video stream ---
	releaseTargetStream, ok := srv.acquireDesktopV2Viewer("host:mac-mini")
	if !ok {
		t.Fatalf("expected acquireDesktopV2Viewer to succeed")
	}
	if !srv.hasActiveVideoStreamForTarget("host:mac-mini") || !srv.hasAnyActiveVideoStream() {
		t.Fatalf("expected active video stream to be tracked for host:mac-mini")
	}

	var afterLatencies []time.Duration
	afterStartCaptures := peerCaptures.Load()
	for w := 0; w < waves; w++ {
		// Age cache to 5s (past normal 1.2s stale TTL, within 30s activeStreamFrameMaxAge).
		srv.frameCache().put(rawKey, newCachedDesktopFrameFromRawJPEG(fakeJPEG, time.Now().Add(-5*time.Second).UnixNano()))
		afterLatencies = append(afterLatencies, runConcurrentWave("/api/desktop/frame?target=host:mac-mini&maxDim=1280&quality=75&raw=1", frameThrottledActiveStream)...)
	}
	afterCaptures := peerCaptures.Load() - afterStartCaptures
	if afterCaptures != 0 {
		t.Fatalf("after active-stream: expected 0 captures, got %d", afterCaptures)
	}

	// Cross-dimension cache reuse while active stream is running (e.g. 480px grid thumb reuses 1280px cached frame).
	reqSmall := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=host:mac-mini&maxDim=480&quality=60&raw=1", nil)
	recSmall := httptest.NewRecorder()
	srv.handleDesktopFrame(recSmall, reqSmall)
	if recSmall.Code != http.StatusOK || recSmall.Header().Get(headerPebbleFrameThrottled) != frameThrottledActiveStream {
		t.Fatalf("cross-dim active-stream reuse failed: code=%d header=%q", recSmall.Code, recSmall.Header().Get(headerPebbleFrameThrottled))
	}
	if peerCaptures.Load()-afterStartCaptures != 0 {
		t.Fatalf("expected cross-dim reuse to invoke 0 captures")
	}

	// Idempotent double release must not underflow.
	releaseTargetStream()
	releaseTargetStream()
	if srv.hasActiveVideoStreamForTarget("host:mac-mini") || srv.hasAnyActiveVideoStream() {
		t.Fatalf("expected active video stream count to return to 0 after release, got count=%d", srv.activeVideoStreamsCount.Load())
	}

	// --- AFTER (2): Another target ("local") has an active live stream -> remote target gets 10s fresh / 30s stale SWR ---
	releaseLocalStream := srv.registerActiveVideoStream("local")
	defer releaseLocalStream()

	// Drain any previous refresh signals.
	for len(refreshDone) > 0 {
		<-refreshDone
	}

	// 5s age <= 10s fresh TTL: immediate other-stream hit, 0 captures.
	otherFreshStart := peerCaptures.Load()
	srv.frameCache().put(rawKey, newCachedDesktopFrameFromRawJPEG(fakeJPEG, time.Now().Add(-5*time.Second).UnixNano()))
	_ = runConcurrentWave("/api/desktop/frame?target=host:mac-mini&maxDim=1280&quality=75&raw=1", frameThrottledOtherStream)
	if got := peerCaptures.Load() - otherFreshStart; got != 0 {
		t.Fatalf("other-stream fresh window: expected 0 captures, got %d", got)
	}

	// 15s age (10s < age <= 30s stale TTL): immediate other-stream hit + exactly 1 async SWR refresh.
	otherStaleStart := peerCaptures.Load()
	srv.frameCache().put(rawKey, newCachedDesktopFrameFromRawJPEG(fakeJPEG, time.Now().Add(-15*time.Second).UnixNano()))
	_ = runConcurrentWave("/api/desktop/frame?target=host:mac-mini&maxDim=1280&quality=75&raw=1", frameThrottledOtherStream)
	select {
	case <-refreshDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for async SWR background refresh")
	}
	if got := peerCaptures.Load() - otherStaleStart; got != 1 {
		t.Fatalf("other-stream stale SWR window: expected 1 async capture, got %d", got)
	}

	// --- AFTER (3): handlePeerDesktopFrame active-stream throttling on local host ---
	localKey := desktopFrameCacheKey{target: "local", windowID: "", maxDim: 1280, quality: 75}
	srv.frameCache().put(localKey, newCachedDesktopFrameFromRawJPEG(fakeJPEG, time.Now().Add(-5*time.Second).UnixNano()))

	var peerEndpointLatencies []time.Duration
	var peerWG sync.WaitGroup
	peerLatSlice := make([]time.Duration, pollers)
	peerWG.Add(pollers)
	for i := 0; i < pollers; i++ {
		go func(idx int) {
			defer peerWG.Done()
			start := time.Now()
			req := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1280&quality=75&raw=1", nil)
			rec := httptest.NewRecorder()
			srv.handlePeerDesktopFrame(rec, req)
			peerLatSlice[idx] = time.Since(start)
			if rec.Code != http.StatusOK {
				t.Errorf("peer poller %d status=%d body=%s", idx, rec.Code, rec.Body.String())
				return
			}
			if got := rec.Header().Get(headerPebbleFrameThrottled); got != frameThrottledActiveStream {
				t.Errorf("peer poller %d %s=%q, want %q", idx, headerPebbleFrameThrottled, got, frameThrottledActiveStream)
			}
			if !bytes.Equal(rec.Body.Bytes(), fakeJPEG) {
				t.Errorf("peer poller %d jpeg mismatch", idx)
			}
		}(i)
	}
	peerWG.Wait()
	peerEndpointLatencies = append(peerEndpointLatencies, peerLatSlice...)

	t.Logf("R20 E2E /api/desktop/frame (16 concurrent pollers x %d waves):", waves)
	t.Logf("  BEFORE (no active-stream throttle): P50=%.3fms P95=%.3fms P99=%.3fms captures=%d",
		r20PercentileMs(beforeLatencies, 0.50),
		r20PercentileMs(beforeLatencies, 0.95),
		r20PercentileMs(beforeLatencies, 0.99),
		beforeCaptures,
	)
	t.Logf("  AFTER  (active-stream throttled):   P50=%.3fms P95=%.3fms P99=%.3fms captures=%d",
		r20PercentileMs(afterLatencies, 0.50),
		r20PercentileMs(afterLatencies, 0.95),
		r20PercentileMs(afterLatencies, 0.99),
		afterCaptures,
	)
	t.Logf("R20 E2E /api/peer/desktop/frame (16 concurrent pollers, active local stream):")
	t.Logf("  AFTER  (active-stream throttled):   P50=%.3fms P95=%.3fms P99=%.3fms",
		r20PercentileMs(peerEndpointLatencies, 0.50),
		r20PercentileMs(peerEndpointLatencies, 0.95),
		r20PercentileMs(peerEndpointLatencies, 0.99),
	)
}

func TestR20PeerDesktopFrameRemoteDesktopFallback(t *testing.T) {
	InvalidateRemoteDesktopFallbackCache()
	InvalidateLocalDesktopPermissionsCache()
	origPerm := listDesktopPermissionsFunc
	t.Cleanup(func() {
		listDesktopPermissionsFunc = origPerm
		InvalidateRemoteDesktopFallbackCache()
		InvalidateLocalDesktopPermissionsCache()
	})

	// Simulate local macOS host-daemon lacking Screen Recording permission.
	listDesktopPermissionsFunc = func(context.Context) (*desktop.PermissionsResponse, error) {
		return &desktop.PermissionsResponse{
			Items: []desktop.PermissionItem{
				{ID: "screen_recording", Status: "denied"},
				{ID: "accessibility", Status: "granted"},
			},
		}, nil
	}

	fakeJPEG := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x12, 0x34, 0x56, 0x78}, 128)
	var prdFrameHits atomic.Int64
	var gotHopHeader atomic.Value

	prd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/info":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"permissions": map[string]bool{
					"screenRecording": true,
					"accessibility":   true,
				},
			})
		case "/api/desktop/frame":
			prdFrameHits.Add(1)
			gotHopHeader.Store(r.Header.Get(desktopHopHeader))
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(fakeJPEG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer prd.Close()

	t.Setenv("PEBBLE_REMOTE_DESKTOP_URL", prd.URL)
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})

	// 1) Raw JPEG request to /api/peer/desktop/frame falls back directly to PebbleRemoteDesktop.
	const iters = 16
	afterLatencies := make([]time.Duration, 0, iters)
	for i := 0; i < iters; i++ {
		// Use distinct maxDim on iteration 0 vs cached hits on 1..15, or measure uncached fallback on each distinct dim.
		urlPath := fmt.Sprintf("/api/peer/desktop/frame?maxDim=%d&quality=75&raw=1", 800+i)
		start := time.Now()
		req := httptest.NewRequest(http.MethodGet, urlPath, nil)
		rec := httptest.NewRecorder()
		srv.handlePeerDesktopFrame(rec, req)
		afterLatencies = append(afterLatencies, time.Since(start))
		if rec.Code != http.StatusOK {
			t.Fatalf("iter %d: expected 200 from fallback, got %d: %s", i, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
			t.Fatalf("iter %d: expected image/jpeg, got %q", i, ct)
		}
		if !bytes.Equal(rec.Body.Bytes(), fakeJPEG) {
			t.Fatalf("iter %d: fallback JPEG mismatch", i)
		}
	}
	if got := prdFrameHits.Load(); got != iters {
		t.Fatalf("expected %d PebbleRemoteDesktop fallback hits, got %d", iters, got)
	}
	if hop, _ := gotHopHeader.Load().(string); hop != "1" {
		t.Fatalf("expected %s=1 forwarded to PebbleRemoteDesktop, got %q", desktopHopHeader, hop)
	}

	// 2) Default JSON request to /api/peer/desktop/frame also works seamlessly via fallback.
	reqJSON := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=800&quality=75", nil)
	recJSON := httptest.NewRecorder()
	srv.handlePeerDesktopFrame(recJSON, reqJSON)
	if recJSON.Code != http.StatusOK {
		t.Fatalf("expected 200 for JSON fallback, got %d: %s", recJSON.Code, recJSON.Body.String())
	}
	var fr desktop.FrameResult
	if err := json.Unmarshal(recJSON.Body.Bytes(), &fr); err != nil {
		t.Fatalf("unmarshal JSON fallback: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(fr.JPEGBase64)
	if err != nil || !bytes.Equal(decoded, fakeJPEG) {
		t.Fatalf("JSON fallback jpegBase64 mismatch: err=%v len=%d", err, len(decoded))
	}

	t.Logf("R20 E2E /api/peer/desktop/frame PebbleRemoteDesktop fallback (%d uncached requests):", iters)
	t.Logf("  AFTER  (PebbleRemoteDesktop fallback): P50=%.3fms P95=%.3fms P99=%.3fms prdHits=%d",
		r20PercentileMs(afterLatencies, 0.50),
		r20PercentileMs(afterLatencies, 0.95),
		r20PercentileMs(afterLatencies, 0.99),
		prdFrameHits.Load(),
	)
}
