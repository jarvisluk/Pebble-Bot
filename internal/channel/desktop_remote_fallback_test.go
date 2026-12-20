package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopRemoteFallbackFrameAndInput(t *testing.T) {
	InvalidateRemoteDesktopFallbackCache()
	t.Cleanup(InvalidateRemoteDesktopFallbackCache)
	t.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", filepath.Join(t.TempDir(), "local-session.token"))

	fakeJPEG := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46}
	var gotInputHop string
	var gotFrameHop string
	var infoHits atomic.Int64

	prd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/info":
			infoHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"permissions": map[string]bool{
					"screenRecording": true,
					"accessibility":   true,
				},
			})
		case "/api/desktop/frame":
			gotFrameHop = r.Header.Get(desktopHopHeader)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(fakeJPEG)
		case "/api/desktop/input":
			gotInputHop = r.Header.Get(desktopHopHeader)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer prd.Close()

	t.Setenv("PEBBLE_REMOTE_DESKTOP_URL", prd.URL)
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})

	req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local", nil)
	fr, ok := srv.tryFallbackRemoteDesktopFrame(context.Background(), req, 1280, 65)
	if !ok {
		t.Fatalf("expected frame fallback to succeed")
	}
	if gotFrameHop != "1" {
		t.Fatalf("expected %s=1 on frame fallback, got %q", desktopHopHeader, gotFrameHop)
	}
	decoded, err := base64.StdEncoding.DecodeString(fr.JPEGBase64)
	if err != nil || string(decoded) != string(fakeJPEG) {
		t.Fatalf("decoded fallback JPEG mismatch: err=%v len=%d", err, len(decoded))
	}

	// Loop-prevention: incoming hop header must block re-forwarding.
	reqLoop := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local", nil)
	reqLoop.Header.Set(desktopHopHeader, "1")
	if _, ok := srv.tryFallbackRemoteDesktopFrame(context.Background(), reqLoop, 1280, 65); ok {
		t.Fatalf("expected hop header to prevent loopback fallback")
	}

	inReq := httptest.NewRequest(http.MethodPost, "/api/desktop/input", nil)
	if !srv.tryFallbackRemoteDesktopInput(context.Background(), inReq, desktop.UnifiedInput{}) {
		t.Fatalf("expected input fallback to succeed")
	}
	if gotInputHop != "1" {
		t.Fatalf("expected %s=1 on input fallback, got %q", desktopHopHeader, gotInputHop)
	}
	// Peer /api/info probe should be cached across frame + input fallback calls.
	if got := infoHits.Load(); got != 1 {
		t.Fatalf("expected cached /api/info probe (1 hit), got %d", got)
	}
}

func TestDesktopRemoteFallbackPermissionsCache(t *testing.T) {
	orig := listDesktopPermissionsFunc
	t.Cleanup(func() {
		listDesktopPermissionsFunc = orig
		InvalidateLocalDesktopPermissionsCache()
	})
	InvalidateLocalDesktopPermissionsCache()

	var calls atomic.Int64
	listDesktopPermissionsFunc = func(ctx context.Context) (*desktop.PermissionsResponse, error) {
		calls.Add(1)
		time.Sleep(15 * time.Millisecond)
		return &desktop.PermissionsResponse{
			Items: []desktop.PermissionItem{
				{ID: "screen_recording", Status: "denied"},
				{ID: "accessibility", Status: "granted"},
			},
		}, nil
	}

	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})

	// 16 concurrent callers should coalesce into a single underlying call.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !srv.shouldFallbackToRemoteDesktop(context.Background(), true, false) {
				t.Errorf("expected fallback when screen_recording is denied")
			}
			if srv.shouldFallbackToRemoteDesktop(context.Background(), false, true) {
				t.Errorf("expected no fallback when accessibility is granted")
			}
		}()
	}
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 permission check via singleflight+TTL cache, got %d", got)
	}

	// Explicit invalidation forces refresh.
	InvalidateLocalDesktopPermissionsCache()
	_ = srv.shouldFallbackToRemoteDesktop(context.Background(), true, false)
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 permission checks after invalidation, got %d", got)
	}

	// Swapping listDesktopPermissionsFunc to a new function automatically bypasses stale cache.
	listDesktopPermissionsFunc = func(ctx context.Context) (*desktop.PermissionsResponse, error) {
		return &desktop.PermissionsResponse{
			Items: []desktop.PermissionItem{
				{ID: "screen_recording", Status: "granted"},
				{ID: "accessibility", Status: "granted"},
			},
		}, nil
	}
	if srv.shouldFallbackToRemoteDesktop(context.Background(), true, true) {
		t.Fatalf("expected swapped listDesktopPermissionsFunc to bypass stale cache")
	}
}

func TestDesktopRemoteFallbackReverseProxyReuseAndHop(t *testing.T) {
	InvalidateRemoteDesktopFallbackCache()
	t.Cleanup(InvalidateRemoteDesktopFallbackCache)
	t.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", filepath.Join(t.TempDir(), "local-session.token"))
	var gotHop, gotPath, gotQuery string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHop = r.Header.Get(desktopHopHeader)
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("proxied-ok"))
	}))
	defer upstream.Close()

	p1, err := getRemoteDesktopReverseProxy(upstream.URL)
	if err != nil {
		t.Fatalf("getRemoteDesktopReverseProxy failed: %v", err)
	}
	p2, err := getRemoteDesktopReverseProxy(upstream.URL)
	if err != nil {
		t.Fatalf("second getRemoteDesktopReverseProxy failed: %v", err)
	}
	if p1 != p2 {
		t.Fatalf("expected cached ReverseProxy instance to be reused")
	}
	if p1.FlushInterval != -1 {
		t.Fatalf("expected FlushInterval=-1, got %v", p1.FlushInterval)
	}
	authRT, ok := p1.Transport.(*remoteDesktopAuthTransport)
	if !ok || authRT.base != remoteDesktopTransport {
		t.Fatalf("expected tuned remoteDesktopTransport wrapped in remoteDesktopAuthTransport on proxy, got %T", p1.Transport)
	}
	if p1.BufferPool == nil {
		t.Fatalf("expected non-nil BufferPool on proxy")
	}

	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/local/ws?target=local&fps=30", nil)
	if !srv.proxyToRemoteDesktop(rec, req, upstream.URL, "/ws/desktop/v2") {
		t.Fatalf("expected proxyToRemoteDesktop to forward request")
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "proxied-ok" {
		t.Fatalf("unexpected proxied response: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if gotHop != "1" {
		t.Fatalf("expected %s=1 forwarded upstream, got %q", desktopHopHeader, gotHop)
	}
	if gotPath != "/ws/desktop/v2" || gotQuery != "target=local&fps=30" {
		t.Fatalf("unexpected upstream path/query: path=%q query=%q", gotPath, gotQuery)
	}

	// Loop-prevention: incoming hop header must block proxy.
	recLoop := httptest.NewRecorder()
	reqLoop := httptest.NewRequest(http.MethodGet, "/api/local/ws?target=local", nil)
	reqLoop.Header.Set(desktopHopHeader, "1")
	if srv.proxyToRemoteDesktop(recLoop, reqLoop, upstream.URL, "/ws/desktop/v2") {
		t.Fatalf("expected hop header to block proxy loop")
	}
}

func TestDesktopFrameRawFastPathAndCache(t *testing.T) {
	fakeJPEG := bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46}, 128)
	fc := &desktopFrameCache{entries: make(map[desktopFrameCacheKey]*cachedDesktopFrame)}
	key := desktopFrameCacheKey{target: "local", maxDim: 1280, quality: 75}

	var captures atomic.Int64
	fetch := func(ctx context.Context) (*cachedDesktopFrame, error) {
		captures.Add(1)
		time.Sleep(10 * time.Millisecond)
		return newCachedDesktopFrameFromRawJPEG(fakeJPEG, time.Now().UnixNano()), nil
	}

	// 16 concurrent callers coalesce via singleflight.
	var wg sync.WaitGroup
	var frames [16]*cachedDesktopFrame
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			f, err := fc.getOrFetch(context.Background(), key, fetch)
			if err != nil {
				t.Errorf("getOrFetch error: %v", err)
				return
			}
			frames[idx] = f
		}(i)
	}
	wg.Wait()
	if got := captures.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced capture, got %d", got)
	}

	// Fresh cache hit serves directly from RAM (<0.2ms).
	start := time.Now()
	hit, err := fc.getOrFetch(context.Background(), key, fetch)
	elapsed := time.Since(start)
	if err != nil || hit == nil {
		t.Fatalf("expected cache hit, got err=%v", err)
	}
	if got := captures.Load(); got != 1 {
		t.Fatalf("expected cache hit without new capture, got %d", got)
	}
	if elapsed > 2*time.Millisecond {
		t.Fatalf("expected sub-millisecond RAM cache hit, took %v", elapsed)
	}

	// 1) raw=1 query param writes raw image/jpeg.
	recRaw := httptest.NewRecorder()
	reqRaw := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local&raw=1", nil)
	writeDesktopFrameResponse(recRaw, reqRaw, hit)
	if ct := recRaw.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected Content-Type image/jpeg for raw=1, got %q", ct)
	}
	if !bytes.Equal(recRaw.Body.Bytes(), fakeJPEG) {
		t.Fatalf("raw=1 JPEG body mismatch: got %d bytes, want %d", recRaw.Body.Len(), len(fakeJPEG))
	}

	// 2) Accept: image/jpeg writes raw image/jpeg.
	recAccept := httptest.NewRecorder()
	reqAccept := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local", nil)
	reqAccept.Header.Set("Accept", "image/jpeg")
	writeDesktopFrameResponse(recAccept, reqAccept, hit)
	if ct := recAccept.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected Content-Type image/jpeg for Accept header, got %q", ct)
	}
	if !bytes.Equal(recAccept.Body.Bytes(), fakeJPEG) {
		t.Fatalf("Accept image/jpeg body mismatch")
	}

	// 3) Default JSON format remains 100% backward-compatible.
	recJSON := httptest.NewRecorder()
	reqJSON := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local", nil)
	writeDesktopFrameResponse(recJSON, reqJSON, hit)
	if ct := recJSON.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected Content-Type application/json by default, got %q", ct)
	}
	var decoded desktop.FrameResult
	if err := json.Unmarshal(recJSON.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("failed to decode default JSON frame: %v", err)
	}
	rawFromJSON, err := base64.StdEncoding.DecodeString(decoded.JPEGBase64)
	if err != nil || !bytes.Equal(rawFromJSON, fakeJPEG) {
		t.Fatalf("default JSON jpegBase64 mismatch: err=%v", err)
	}

	// 4) Stale-while-revalidate: age entry past fresh TTL (80ms) but within stale TTL (400ms).
	hit.capturedAt = time.Now().Add(-150 * time.Millisecond).UnixNano()
	swrFrame, err := fc.getOrFetch(context.Background(), key, fetch)
	if err != nil || swrFrame != hit {
		t.Fatalf("expected immediate stale entry during SWR window")
	}
	// Wait briefly for background refresh to complete.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && captures.Load() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := captures.Load(); got != 2 {
		t.Fatalf("expected SWR background refresh to trigger 2nd capture, got %d", got)
	}
}

func BenchmarkShouldFallbackToRemoteDesktop(b *testing.B) {
	orig := listDesktopPermissionsFunc
	b.Cleanup(func() {
		listDesktopPermissionsFunc = orig
		InvalidateLocalDesktopPermissionsCache()
	})
	InvalidateLocalDesktopPermissionsCache()

	listDesktopPermissionsFunc = func(ctx context.Context) (*desktop.PermissionsResponse, error) {
		return &desktop.PermissionsResponse{
			Items: []desktop.PermissionItem{
				{ID: "screen_recording", Status: "denied"},
				{ID: "accessibility", Status: "granted"},
			},
		}, nil
	}

	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
	ctx := context.Background()
	// Warm the 3s TTL cache.
	_ = srv.shouldFallbackToRemoteDesktop(ctx, true, false)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !srv.shouldFallbackToRemoteDesktop(ctx, true, false) {
			b.Fatal("expected fallback=true")
		}
	}
}

func BenchmarkFallbackProxyHTTP(b *testing.B) {
	payload := bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46}, 8192) // 64KB JPEG
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(payload)
	}))
	defer upstream.Close()

	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})

	// Warm proxy cache and keep-alive pool.
	warmRec := httptest.NewRecorder()
	warmReq := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local&raw=1", nil)
	if !srv.proxyToRemoteDesktop(warmRec, warmReq, upstream.URL, "/api/desktop/frame") {
		b.Fatal("warm proxy failed")
	}

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local&raw=1", nil)
		if !srv.proxyToRemoteDesktop(rec, req, upstream.URL, "/api/desktop/frame") {
			b.Fatal("proxy failed")
		}
		if rec.Code != http.StatusOK {
			b.Fatalf("unexpected status: %d", rec.Code)
		}
	}
}

func BenchmarkDesktopFrameRawVsJSON(b *testing.B) {
	// Realistic 100KB JPEG frame.
	rawJPEG := bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46}, 12800)
	b64 := base64.StdEncoding.EncodeToString(rawJPEG)

	b.Run("RawJPEG_CachedHit", func(b *testing.B) {
		fc := &desktopFrameCache{entries: make(map[desktopFrameCacheKey]*cachedDesktopFrame)}
		key := desktopFrameCacheKey{target: "local", maxDim: 1280, quality: 75}
		entry := newCachedDesktopFrameFromRawJPEG(rawJPEG, time.Now().Add(time.Hour).UnixNano())
		fc.put(key, entry)
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local&raw=1", nil)

		b.SetBytes(int64(len(rawJPEG)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			f, err := fc.getOrFetch(context.Background(), key, nil)
			if err != nil {
				b.Fatal(err)
			}
			rec := httptest.NewRecorder()
			writeDesktopFrameResponse(rec, req, f)
		}
	})

	b.Run("JSON_CachedHit", func(b *testing.B) {
		fc := &desktopFrameCache{entries: make(map[desktopFrameCacheKey]*cachedDesktopFrame)}
		key := desktopFrameCacheKey{target: "local", maxDim: 1280, quality: 75}
		entry := newCachedDesktopFrameFromResult(desktop.FrameResult{
			JPEGBase64:  b64,
			ImageWidth:  1280,
			ImageHeight: 720,
			Backend:     "cg",
		}, time.Now().Add(time.Hour).UnixNano())
		_, _ = entry.jsonPayload()
		fc.put(key, entry)
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local", nil)

		b.SetBytes(int64(len(entry.jsonBytes)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			f, err := fc.getOrFetch(context.Background(), key, nil)
			if err != nil {
				b.Fatal(err)
			}
			rec := httptest.NewRecorder()
			writeDesktopFrameResponse(rec, req, f)
		}
	})

	b.Run("RawJPEG_FreshEncode", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local&raw=1", nil)
		b.SetBytes(int64(len(rawJPEG)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			f := newCachedDesktopFrameFromRawJPEG(rawJPEG, time.Now().UnixNano())
			rec := httptest.NewRecorder()
			writeDesktopFrameResponse(rec, req, f)
		}
	})

	b.Run("JSON_FreshEncode", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local", nil)
		b.SetBytes(int64(len(rawJPEG)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			f := newCachedDesktopFrameFromRawJPEG(rawJPEG, time.Now().UnixNano())
			rec := httptest.NewRecorder()
			writeDesktopFrameResponse(rec, req, f)
		}
	})
}

func TestDesktopRemoteFallbackLocalTokenAuthAndRetry(t *testing.T) {
	InvalidateRemoteDesktopFallbackCache()
	t.Cleanup(InvalidateRemoteDesktopFallbackCache)

	tmpDir := t.TempDir()
	tokenPath := filepath.Join(tmpDir, "local-session.token")
	oldTok := "prd-local-tok-1111"
	newTok := "prd-local-tok-2222"
	if err := os.WriteFile(tokenPath, []byte(oldTok), 0o600); err != nil {
		t.Fatalf("write initial token: %v", err)
	}
	origInfo, err := os.Stat(tokenPath)
	if err != nil {
		t.Fatalf("stat initial token: %v", err)
	}
	t.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", tokenPath)

	fakeJPEG := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46}
	var infoAttempts, frameAttempts, inputAttempts atomic.Int32
	var activeTok atomic.Value
	activeTok.Store(newTok)

	prd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := activeTok.Load().(string)
		got := r.Header.Get(remoteDesktopLocalTokenHeader)
		switch r.URL.Path {
		case "/api/info":
			n := infoAttempts.Add(1)
			if got != want {
				if n == 1 {
					// Rotate token with identical size and mtime to verify 401 bypasses mtime+size cache.
					_ = os.WriteFile(tokenPath, []byte(newTok), 0o600)
					_ = os.Chtimes(tokenPath, origInfo.ModTime(), origInfo.ModTime())
				}
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"permissions": map[string]bool{
					"screenRecording": true,
					"accessibility":   true,
				},
			})
		case "/api/desktop/frame":
			frameAttempts.Add(1)
			if got != want {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(fakeJPEG)
		case "/api/desktop/input":
			n := inputAttempts.Add(1)
			if got != want {
				if n == 1 {
					rotated := "prd-local-tok-3333"
					activeTok.Store(rotated)
					_ = os.WriteFile(tokenPath, []byte(rotated), 0o600)
					_ = os.Chtimes(tokenPath, origInfo.ModTime(), origInfo.ModTime())
				}
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer prd.Close()

	t.Setenv("PEBBLE_REMOTE_DESKTOP_URL", prd.URL)
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})

	req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local", nil)
	fr, ok := srv.tryFallbackRemoteDesktopFrame(context.Background(), req, 1280, 65)
	if !ok {
		t.Fatalf("expected frame fallback to succeed after /api/info 401 token refresh")
	}
	if infoAttempts.Load() != 2 {
		t.Fatalf("expected 2 /api/info attempts (401 + retry), got %d", infoAttempts.Load())
	}
	if frameAttempts.Load() != 1 {
		t.Fatalf("expected 1 /api/desktop/frame attempt with cached fresh token, got %d", frameAttempts.Load())
	}
	decoded, err := base64.StdEncoding.DecodeString(fr.JPEGBase64)
	if err != nil || string(decoded) != string(fakeJPEG) {
		t.Fatalf("decoded fallback JPEG mismatch: err=%v len=%d", err, len(decoded))
	}

	// Rotate expected token before POST /api/desktop/input to verify POST body replay on 401 retry.
	activeTok.Store("prd-local-tok-3333")
	inReq := httptest.NewRequest(http.MethodPost, "/api/desktop/input", nil)
	if !srv.tryFallbackRemoteDesktopInput(context.Background(), inReq, desktop.UnifiedInput{}) {
		t.Fatalf("expected input fallback POST to succeed after 401 token refresh")
	}
	if inputAttempts.Load() != 2 {
		t.Fatalf("expected 2 /api/desktop/input attempts (401 + retry), got %d", inputAttempts.Load())
	}
}

func TestDesktopRemoteFallbackReverseProxyAuthStripRetryAnd502(t *testing.T) {
	InvalidateRemoteDesktopFallbackCache()
	t.Cleanup(InvalidateRemoteDesktopFallbackCache)

	tmpDir := t.TempDir()
	tokenPath := filepath.Join(tmpDir, "local-session.token")
	oldTok := "proxy-tok-1111"
	newTok := "proxy-tok-2222"
	if err := os.WriteFile(tokenPath, []byte(oldTok), 0o600); err != nil {
		t.Fatalf("write initial token: %v", err)
	}
	origInfo, err := os.Stat(tokenPath)
	if err != nil {
		t.Fatalf("stat initial token: %v", err)
	}
	t.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", tokenPath)

	var gotAuth, gotCookie string
	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCookie = r.Header.Get("Cookie")
		n := attempts.Add(1)
		if r.Header.Get(remoteDesktopLocalTokenHeader) != newTok {
			if n == 1 {
				_ = os.WriteFile(tokenPath, []byte(newTok), 0o600)
				_ = os.Chtimes(tokenPath, origInfo.ModTime(), origInfo.ModTime())
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"local token invalid"}`))
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("proxy-retried-ok"))
	}))
	defer upstream.Close()

	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/local/ws?target=local", nil)
	req.Header.Set("Authorization", "Bearer client-hub-session-token")
	req.Header.Set("Cookie", "pebble_session=secret")
	if !srv.proxyToRemoteDesktop(rec, req, upstream.URL, "/ws/desktop/v2") {
		t.Fatalf("expected proxyToRemoteDesktop to handle request")
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "proxy-retried-ok" {
		t.Fatalf("expected 200 after 401 token refresh, got status=%d body=%q", rec.Code, rec.Body.String())
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 upstream attempts, got %d", attempts.Load())
	}
	if gotAuth != "" || gotCookie != "" {
		t.Fatalf("expected client Authorization and Cookie stripped, got auth=%q cookie=%q", gotAuth, gotCookie)
	}

	// If upstream still returns 401 even after refresh, client must receive 502 (never 401).
	always401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"still unauthorized"}`))
	}))
	defer always401.Close()

	rec502 := httptest.NewRecorder()
	req502 := httptest.NewRequest(http.MethodGet, "/api/local/ws?target=local", nil)
	req502.Header.Set("Authorization", "Bearer client-hub-session-token")
	if !srv.proxyToRemoteDesktop(rec502, req502, always401.URL, "/ws/desktop/v2") {
		t.Fatalf("expected proxyToRemoteDesktop to handle 401->502 rewrite")
	}
	if rec502.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway when upstream stays 401, got %d (body=%s)", rec502.Code, rec502.Body.String())
	}
	var errBody map[string]any
	if err := json.Unmarshal(rec502.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("invalid json error body: %v", err)
	}
	if errBody["code"] != ErrCodePeerUnauthorized {
		t.Fatalf("expected code=%q, got %v", ErrCodePeerUnauthorized, errBody["code"])
	}
}

func BenchmarkReadRemoteDesktopLocalToken(b *testing.B) {
	dir := b.TempDir()
	tokenPath := filepath.Join(dir, "local-session.token")
	if err := os.WriteFile(tokenPath, []byte("bench-local-token-0123456789abcdef\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	b.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", tokenPath)
	InvalidateRemoteDesktopFallbackCache()
	if got := readRemoteDesktopLocalToken(false); got == "" {
		b.Fatal("expected non-empty token")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if readRemoteDesktopLocalToken(false) == "" {
			b.Fatal("empty token")
		}
	}
}

func BenchmarkProbeRemoteDesktopPeer(b *testing.B) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"permissions":{"screenRecording":true,"accessibility":true}}`))
	}))
	defer upstream.Close()
	b.Setenv("PEBBLE_REMOTE_DESKTOP_URL", upstream.URL)
	InvalidateRemoteDesktopFallbackCache()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
	ctx := context.Background()
	if _, ok := srv.probeRemoteDesktopPeer(ctx, true, true); !ok {
		b.Fatal("expected peer probe ok")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := srv.probeRemoteDesktopPeer(ctx, true, true); !ok {
			b.Fatal("expected peer probe ok")
		}
	}
}

func BenchmarkTryFallbackRemoteDesktopInput(b *testing.B) {
	dir := b.TempDir()
	tokenPath := filepath.Join(dir, "local-session.token")
	if err := os.WriteFile(tokenPath, []byte("bench-local-token-0123456789abcdef\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/info" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"permissions":{"screenRecording":true,"accessibility":true}}`))
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()
	b.Setenv("PEBBLE_REMOTE_DESKTOP_URL", upstream.URL)
	b.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", tokenPath)
	InvalidateRemoteDesktopFallbackCache()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
	ctx := context.Background()
	req := httptest.NewRequest(http.MethodPost, "/api/desktop/input", nil)
	x, y := 0.42, 0.58
	ev := desktop.UnifiedInput{Kind: "mouse_move", X: &x, Y: &y}
	if !srv.tryFallbackRemoteDesktopInput(ctx, req, ev) {
		b.Fatal("warm fallback input failed")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !srv.tryFallbackRemoteDesktopInput(ctx, req, ev) {
			b.Fatal("fallback input failed")
		}
	}
}

func TestDesktopRemoteFallbackNonDarwinNoFalseFallback(t *testing.T) {
	orig := listDesktopPermissionsFunc
	t.Cleanup(func() {
		listDesktopPermissionsFunc = orig
		InvalidateRemoteDesktopFallbackCache()
	})

	for _, plat := range []string{"linux", "windows"} {
		t.Run(plat, func(t *testing.T) {
			InvalidateRemoteDesktopFallbackCache()
			listDesktopPermissionsFunc = func(ctx context.Context) (*desktop.PermissionsResponse, error) {
				return &desktop.PermissionsResponse{
					Platform: plat,
					Items: []desktop.PermissionItem{
						{ID: "screen_recording", Status: "unsupported"},
						{ID: "accessibility", Status: "unsupported"},
					},
				}, nil
			}
			srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
			if srv.shouldFallbackToRemoteDesktop(context.Background(), true, true) {
				t.Fatalf("expected no fallback on %s when status is unsupported", plat)
			}
		})
	}
}

func TestDesktopRemoteFallbackInvalidatesPeerOnTransportError(t *testing.T) {
	InvalidateRemoteDesktopFallbackCache()
	t.Cleanup(InvalidateRemoteDesktopFallbackCache)
	t.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", filepath.Join(t.TempDir(), "local-session.token"))

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/info" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"permissions":{"screenRecording":true,"accessibility":true}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Setenv("PEBBLE_REMOTE_DESKTOP_URL", upstream.URL)
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
	ctx := context.Background()

	if _, ok := srv.probeRemoteDesktopPeer(ctx, false, true); !ok {
		t.Fatal("expected initial probe to succeed")
	}

	// Simulate peer crash after positive cache is populated.
	upstream.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/desktop/input", nil)
	if srv.tryFallbackRemoteDesktopInput(ctx, req, desktop.UnifiedInput{Kind: "click"}) {
		t.Fatal("expected fallback input to fail against closed peer")
	}

	// Negative cache should now be populated immediately so subsequent probe fails fast.
	if _, ok := srv.probeRemoteDesktopPeer(ctx, false, true); ok {
		t.Fatal("expected peer probe to be invalidated after transport error")
	}
}
