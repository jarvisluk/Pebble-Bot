package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDesktopRemoteFallbackFrameAndInput(t *testing.T) {
	fakeJPEG := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46}
	var gotInputHop string
	var gotFrameHop string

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
}
