package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestDefaultScreenshotTimeoutConfigured(t *testing.T) {
	if defaultScreenshotTimeout <= 0 || defaultScreenshotTimeout > 60*time.Second {
		t.Fatalf("defaultScreenshotTimeout = %v, want (0, 60s]", defaultScreenshotTimeout)
	}
	if screenshotTimeout != defaultScreenshotTimeout {
		t.Fatalf("screenshotTimeout = %v, want %v", screenshotTimeout, defaultScreenshotTimeout)
	}
}

func TestScreenshotTimesOutWhenCDPHangs(t *testing.T) {
	orig := screenshotTimeout
	screenshotTimeout = 120 * time.Millisecond
	t.Cleanup(func() { screenshotTimeout = orig })

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/list":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/devtools/page/p1"
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]TargetInfo{
				{ID: "p1", Type: "page", Title: "Loading", URL: "https://example.com/welcome", WebSocketDebuggerURL: wsURL},
			})
		case "/json/version":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/devtools/browser/b1"
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(VersionInfo{Browser: "Chrome/test", WebSocketDebuggerURL: wsURL})
		case "/devtools/page/p1":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "")
			// Read messages and intentionally never reply to Page.captureScreenshot.
			for {
				_, _, err := conn.Read(r.Context())
				if err != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	start := time.Now()
	_, err := Screenshot(context.Background(), Options{
		Session:     "hang-test",
		CDPEndpoint: srv.URL,
		StateDir:    t.TempDir(),
	}, "", false)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected screenshot timeout error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if !strings.Contains(err.Error(), "page screenshot timed out after") {
		t.Fatalf("expected actionable timeout message, got %q", err.Error())
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("expected fast screenshot timeout, took %v", elapsed)
	}
}
