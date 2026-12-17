package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func BenchmarkCallPeerDesktopJSON(b *testing.B) {
	payload := `{"jpegBase64":"` + strings.Repeat("QUFBQUFBQUFBQUFB", 4096) + `","imageWidth":1440,"imageHeight":900,"logicalWidth":1440,"logicalHeight":900,"backend":"sck-active-jpeg","timestamp":1760000000000}`
	payloadBytes := []byte(payload)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payloadBytes)
	}))
	defer ts.Close()

	cfg := &config.HubConfig{
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "mac-mini", Label: "Mac mini", URL: ts.URL, Token: "bench-tok", Priority: 10},
			},
		},
	}
	h := hub.New(cfg, nil, nil, nil)
	s := &HTTPServer{hub: h}
	pool := newPeerTunnelPool(peerTunnelPoolOptions{idleTTL: time.Minute})
	restore := s.setPeerPoolForTest(pool)
	defer restore()

	ctx := context.Background()
	var out map[string]any
	if err := s.callPeerDesktopJSON(ctx, "mac-mini", http.MethodGet, "/api/peer/desktop/frame", nil, &out); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(payloadBytes)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var res struct {
			JPEGBase64 string `json:"jpegBase64"`
			Timestamp  int64  `json:"timestamp"`
		}
		if err := s.callPeerDesktopJSON(ctx, "mac-mini", http.MethodGet, "/api/peer/desktop/frame", nil, &res); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHandlePeerDesktopFrameCacheHit(b *testing.B) {
	s := &HTTPServer{}
	key := desktopFrameCacheKey{target: "local", windowID: "", maxDim: 1440, quality: 75}
	seeded := newCachedDesktopFrameFromResult(desktop.FrameResult{
		JPEGBase64:    strings.Repeat("QUFBQUFBQUFBQUFB", 4096),
		ImageWidth:    1440,
		ImageHeight:   900,
		LogicalWidth:  1440,
		LogicalHeight: 900,
		Backend:       "sck-active-jpeg",
		Timestamp:     time.Now().UnixMilli(),
	}, time.Now().Add(time.Hour).UnixNano())
	fc := s.frameCache()
	fc.put(key, seeded)

	req := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1440&quality=75", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		s.handlePeerDesktopFrame(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("unexpected status %d", rec.Code)
		}
	}
}

func TestDesktopPeerFrameUsesSharedFrameCacheAndRawJPEG(t *testing.T) {
	s := &HTTPServer{}
	key := desktopFrameCacheKey{target: "local", windowID: "", maxDim: 1280, quality: 70}
	fc := s.frameCache()
	seeded := newCachedDesktopFrameFromResult(desktop.FrameResult{
		JPEGBase64:    "AAAA",
		ImageWidth:    1280,
		ImageHeight:   720,
		LogicalWidth:  1280,
		LogicalHeight: 720,
		Backend:       "test-cache",
		Timestamp:     1760000000000,
	}, time.Now().Add(time.Minute).UnixNano())
	fc.put(key, seeded)

	req := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1280&quality=70", nil)
	rec := httptest.NewRecorder()
	s.handlePeerDesktopFrame(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var got desktop.FrameResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got.JPEGBase64 != "AAAA" || got.Backend != "test-cache" {
		t.Fatalf("unexpected frame payload: %+v", got)
	}
	if rec.Header().Get("Content-Length") == "" {
		t.Fatalf("expected Content-Length header from shared frame cache")
	}

	// Second request with ?raw=1 should return decoded raw JPEG bytes from the same cached frame.
	reqRaw := httptest.NewRequest(http.MethodGet, "/api/peer/desktop/frame?maxDim=1280&quality=70&raw=1", nil)
	recRaw := httptest.NewRecorder()
	s.handlePeerDesktopFrame(recRaw, reqRaw)
	if recRaw.Code != http.StatusOK {
		t.Fatalf("expected 200 for raw=1, got %d", recRaw.Code)
	}
	if ct := recRaw.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected image/jpeg, got %q", ct)
	}
	if recRaw.Header().Get("X-Frame-Width") != "1280" || recRaw.Header().Get("X-Frame-Height") != "720" {
		t.Fatalf("expected frame dimension headers, got %q x %q", recRaw.Header().Get("X-Frame-Width"), recRaw.Header().Get("X-Frame-Height"))
	}
	if len(recRaw.Body.Bytes()) != 3 {
		t.Fatalf("expected 3 decoded bytes from AAAA, got %d", len(recRaw.Body.Bytes()))
	}
}
