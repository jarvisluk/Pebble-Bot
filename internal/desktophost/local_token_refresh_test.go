package desktophost

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestHostRefreshLocalTokenAndDaemonControlStatus(t *testing.T) {
	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	cfgPath := filepath.Join(dir, "config", "bots.json")
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.APIToken = "tok-aaaa"
		return nil
	}))

	changeCh := make(chan Snapshot, 8)
	h := New(dir, Hooks{
		OnChange: func(s Snapshot) {
			select {
			case changeCh <- s:
			default:
			}
		},
	})
	h.mu.Lock()
	h.prefs.Mode = "local"
	h.activeURL = "http://127.0.0.1:3789"
	h.activeToken = "tok-aaaa"
	h.mu.Unlock()

	cs := newControlServer(h, "ctrl-secret")

	// Simulate an out-of-process token rotation with the exact same file size and preserved mtime.
	origInfo, err := os.Stat(cfgPath)
	tbMust(t, err)
	rawBytes, err := os.ReadFile(cfgPath)
	tbMust(t, err)
	rotatedBytes := strings.Replace(string(rawBytes), "tok-aaaa", "tok-bbbb", 1)
	tbMust(t, os.WriteFile(cfgPath, []byte(rotatedBytes), 0o600))
	tbMust(t, os.Chtimes(cfgPath, origInfo.ModTime(), origInfo.ModTime()))

	req := httptest.NewRequest(http.MethodGet, "/control/status?refreshToken=1", nil)
	req.Host = "127.0.0.1:50000"
	req.Header.Set("Authorization", "Bearer ctrl-secret")
	rec := httptest.NewRecorder()
	cs.handler().ServeHTTP(rec, req)
	tbFailIf(t, rec.Code != http.StatusOK, "GET /control/status?refreshToken=1 status=%d body=%s", rec.Code, rec.Body.String())

	var snap Snapshot
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &snap))
	tbFailIf(t, snap.ActiveToken != "tok-bbbb", "expected rotated activeToken=tok-bbbb, got %q", snap.ActiveToken)

	select {
	case notified := <-changeCh:
		tbFailIf(t, notified.ActiveToken != "tok-bbbb", "expected OnChange activeToken=tok-bbbb, got %q", notified.ActiveToken)
	case <-time.After(2 * time.Second):
		t.Fatal("expected OnChange broadcast after out-of-process token refresh")
	}

	// Clearing apiToken back to empty must also propagate via /control/status?refreshToken=1.
	clearedBytes := strings.Replace(rotatedBytes, "tok-bbbb", "", 1)
	tbMust(t, os.WriteFile(cfgPath, []byte(clearedBytes), 0o600))
	req2 := httptest.NewRequest(http.MethodGet, "/control/status?refreshToken=1", nil)
	req2.Host = "127.0.0.1:50000"
	req2.Header.Set("Authorization", "Bearer ctrl-secret")
	rec2 := httptest.NewRecorder()
	cs.handler().ServeHTTP(rec2, req2)
	tbFailIf(t, rec2.Code != http.StatusOK, "GET /control/status?refreshToken=1 after clear status=%d", rec2.Code)
	var snap2 Snapshot
	tbMust(t, json.Unmarshal(rec2.Body.Bytes(), &snap2))
	tbFailIf(t, snap2.ActiveToken != "", "expected cleared activeToken=\"\", got %q", snap2.ActiveToken)
}

func TestWatchReusedLocalServiceRefreshesRotatedTokenWithoutRestart(t *testing.T) {
	origMonitor := localReusedMonitorPeriod
	localReusedMonitorPeriod = 30 * time.Millisecond
	t.Cleanup(func() { localReusedMonitorPeriod = origMonitor })

	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-ext-rot-1"}`), 0o600))

	port := freeLocalPort(t)
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port, raw.HTTP.APIToken = "127.0.0.1", port, "tok-v1"
		return nil
	}))
	cfg, _ = tbVal2(config.Load(dir, ""))(t)

	var currentTokMu sync.RWMutex
	currentTok := "tok-v1"
	sawRotatedAuthCh := make(chan struct{}, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		currentTokMu.RLock()
		want := currentTok
		currentTokMu.RUnlock()
		if want != "" && r.Header.Get("Authorization") != "Bearer "+want {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if want == "tok-v2" {
			select {
			case sawRotatedAuthCh <- struct{}{}:
			default:
			}
		}
		w.Header().Set("X-Pebble-PID", "999888")
		WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-ext-rot-1"})
	})
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, map[string]any{"ok": true}) })
	ln, err := net.Listen("tcp", strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"))
	tbMust(t, err)
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	var serveCalls atomic.Int32
	rotatedCh := make(chan struct{}, 1)
	h := New(dir, Hooks{
		ServeLocal: func(context.Context, string) error {
			serveCalls.Add(1)
			return &net.OpError{Op: "listen", Net: "tcp", Err: syscall.EADDRINUSE}
		},
		OnChange: func(s Snapshot) {
			if s.ActiveToken == "tok-v2" {
				select {
				case rotatedCh <- struct{}{}:
				default:
				}
			}
		},
	})
	defer h.Halt()

	h.Start(Prefs{Mode: "local"})
	tbFailIf(t, h.Snapshot().ActiveToken != "tok-v1", "expected initial ActiveToken=tok-v1, got %q", h.Snapshot().ActiveToken)
	tbFailIf(t, serveCalls.Load() != 0, "expected pre-probe reuse without invoking ServeLocal, got %d", serveCalls.Load())

	// Rotate the external service's apiToken on disk and in the server simultaneously.
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.APIToken = "tok-v2"
		return nil
	}))
	currentTokMu.Lock()
	currentTok = "tok-v2"
	currentTokMu.Unlock()

	select {
	case <-rotatedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for watchReusedLocalService to refresh rotated token; snapshot=%+v", h.Snapshot())
	}

	// Wait for monitor to authenticate with tok-v2 and confirm ServeLocal is never invoked.
	select {
	case <-sawRotatedAuthCh:
	case <-time.After(3 * time.Second):
		t.Fatal("expected monitor to authenticate with rotated tok-v2")
	}
	tbFailIf(t, serveCalls.Load() != 0, "expected reused service monitor not to fall back to ServeLocal on token rotation, got %d", serveCalls.Load())
}
