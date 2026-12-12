package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"bot-hub/internal/cli"
	"bot-hub/internal/desktophost"
	"bot-hub/internal/update"
	webassets "bot-hub/internal/web"
)

type desktopStatePayload struct {
	Mode        string `json:"mode"`
	Link        string `json:"link"`
	Status      string `json:"status"`
	StatusState string `json:"statusState"`
	StatusError string `json:"statusError"`
	DataDir     string `json:"dataDir"`
}

type trayMenuSnapshot struct {
	snap           desktophost.Snapshot
	nodeHidden     bool
	nodeChecked    bool
	takeoverHidden bool
	pushbackHidden bool
}

func newTestDesktopWithHooks(t *testing.T, dir string, hooks desktophost.Hooks) *desktop {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	h := desktophost.New(dir, hooks)
	h.Load()
	d := &desktop{dir: dir, host: h}
	t.Cleanup(func() {
		h.Halt()
		h.CloseTailscale()
	})
	return d
}

func newTestDesktop(t *testing.T) *desktop {
	t.Helper()
	return newTestDesktopWithHooks(t, "", desktophost.Hooks{})
}

func attachTestTrayMenu(d *desktop) {
	menu := application.NewMenu()
	d.nodeItem = menu.AddCheckbox("Allow Primary Host to Control This Mac", false)
	d.nodeItem.SetHidden(true)
	d.takeoverItem = menu.Add("Take Over Locally (Failover)")
	d.takeoverItem.SetHidden(true)
	d.pushbackItem = menu.Add("Sync Changes & Return to Primary Host")
	d.pushbackItem.SetHidden(true)
	d.menu = menu
}

func getDesktopAPI(t *testing.T, d *desktop) desktopStatePayload {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/desktop", nil)
	rec := httptest.NewRecorder()
	d.serveSetup(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop status = %d, want 200 (body=%q)", rec.Code, rec.Body.String())
	}
	var out desktopStatePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode /api/desktop json: %v (body=%q)", err, rec.Body.String())
	}
	return out
}

func waitSnapshot(t *testing.T, ch <-chan desktophost.Snapshot, pred func(desktophost.Snapshot) bool, desc string) desktophost.Snapshot {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case snap := <-ch:
			if pred(snap) {
				return snap
			}
		case <-deadline:
			t.Fatalf("timed out waiting for snapshot condition: %s", desc)
		}
	}
}

func waitTraySnapshot(t *testing.T, ch <-chan trayMenuSnapshot, pred func(trayMenuSnapshot) bool, desc string) trayMenuSnapshot {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ts := <-ch:
			if pred(ts) {
				return ts
			}
		case <-deadline:
			t.Fatalf("timed out waiting for tray snapshot condition: %s", desc)
		}
	}
}

func TestServeSetupAssetsAndSPAFallback(t *testing.T) {
	d := newTestDesktop(t)
	distFS := webassets.DistFS()

	spaPaths := []string{
		"/desktop-setup",
		"/",
		"/bots/assistant/settings",
		"/assets/",
		"/nonexistent-spa-route",
		"/../../etc/passwd",
	}
	for _, p := range spaPaths {
		t.Run("spa:"+p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rec := httptest.NewRecorder()
			d.serveSetup(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", p, rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
				t.Fatalf("GET %s Content-Type = %q, want text/html", p, ct)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("GET %s X-Content-Type-Options = %q, want nosniff", p, got)
			}
			if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
				t.Fatalf("GET %s X-Frame-Options = %q, want DENY", p, got)
			}
			if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
				t.Fatalf("GET %s Referrer-Policy = %q, want no-referrer", p, got)
			}
			if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
				t.Fatalf("GET %s unexpected CSP = %q", p, csp)
			}
			body := rec.Body.String()
			if !strings.Contains(body, `<div id="root"></div>`) {
				t.Fatalf("GET %s expected React index.html root mount", p)
			}
			hasInlineBootstrap := strings.Contains(body, "__bothubMacShell") && strings.Contains(body, "mac-app")
			hasExternalBootstrap := strings.Contains(body, "theme-init.js")
			if !hasInlineBootstrap && !hasExternalBootstrap {
				t.Fatalf("GET %s expected Wails macOS shell bootstrap markers in index.html", p)
			}
		})
	}

	t.Run("static:favicon.svg", func(t *testing.T) {
		want, err := fs.ReadFile(distFS, "favicon.svg")
		if err != nil {
			t.Fatalf("read embedded favicon.svg: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/favicon.svg", nil)
		rec := httptest.NewRecorder()
		d.serveSetup(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /favicon.svg status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
			t.Fatalf("GET /favicon.svg Content-Type = %q, want image/svg+xml", ct)
		}
		if !bytes.Equal(rec.Body.Bytes(), want) {
			t.Fatalf("GET /favicon.svg body mismatch (got %d bytes, want %d)", rec.Body.Len(), len(want))
		}
	})

	t.Run("static:assets", func(t *testing.T) {
		entries, err := fs.ReadDir(distFS, "assets")
		if err != nil {
			t.Fatalf("readdir embedded assets/: %v", err)
		}
		var assetName string
		for _, entry := range entries {
			if !entry.IsDir() {
				assetName = entry.Name()
				break
			}
		}
		if assetName == "" {
			t.Fatal("expected at least one embedded file in internal/web/dist/assets/")
		}
		want, err := fs.ReadFile(distFS, "assets/"+assetName)
		if err != nil {
			t.Fatalf("read embedded assets/%s: %v", assetName, err)
		}
		req := httptest.NewRequest(http.MethodGet, "/assets/"+assetName, nil)
		rec := httptest.NewRecorder()
		d.serveSetup(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /assets/%s status = %d, want 200", assetName, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "text/html") {
			t.Fatalf("GET /assets/%s unexpectedly fell back to text/html (%q)", assetName, ct)
		}
		if !bytes.Equal(rec.Body.Bytes(), want) {
			t.Fatalf("GET /assets/%s body mismatch (got %d bytes, want %d)", assetName, rec.Body.Len(), len(want))
		}
	})
}

func TestServeSetupAPIInitialStateAndMethodGuards(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"tailscaleBound":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tsDir := filepath.Join(dir, "tailscale-client")
	if err := os.MkdirAll(tsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	d := newTestDesktopWithHooks(t, dir, desktophost.Hooks{})

	state := getDesktopAPI(t, d)
	if state.DataDir != dir || state.Mode != "" || state.StatusState != "" || state.StatusError != "" {
		t.Fatalf("unexpected initial /api/desktop state: %+v", state)
	}

	methodCases := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodPost, path: "/api/desktop", body: `{}`},
		{method: http.MethodDelete, path: "/api/desktop"},
		{method: http.MethodGet, path: "/api/desktop/start"},
		{method: http.MethodPut, path: "/api/desktop/start", body: `{"mode":"local"}`},
		{method: http.MethodPost, path: "/api/desktop/tailscale", body: `{}`},
		{method: http.MethodGet, path: "/api/desktop/tailscale/start"},
		{method: http.MethodGet, path: "/api/desktop/tailscale/logout"},
		{method: http.MethodDelete, path: "/api/desktop/tailscale/logout"},
	}
	for _, tc := range methodCases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			var r io.Reader
			if tc.body != "" {
				r = strings.NewReader(tc.body)
			}
			req := httptest.NewRequest(tc.method, tc.path, r)
			rec := httptest.NewRecorder()
			d.serveSetup(rec, req)
			if strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("%s %s unexpectedly executed JSON API handler: status=%d body=%q", tc.method, tc.path, rec.Code, rec.Body.String())
			}
		})
	}

	if !d.host.Prefs().TailscaleBound {
		t.Fatal("mismatched HTTP method mutated TailscaleBound")
	}
	if _, err := os.Stat(tsDir); err != nil {
		t.Fatalf("mismatched HTTP method removed tailscale-client dir: %v", err)
	}
}

func TestServeSetupStartValidationAndErrorPaths(t *testing.T) {
	t.Run("bad-json-and-oversized-body", func(t *testing.T) {
		d := newTestDesktop(t)
		cases := []struct {
			name string
			body string
		}{
			{name: "invalid-json", body: `{not-json`},
			{name: "empty-body", body: ``},
			{name: "oversized-body", body: `{"mode":"local","link":"` + strings.Repeat("a", 70<<10) + `"}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/api/desktop/start", strings.NewReader(tc.body))
				rec := httptest.NewRecorder()
				d.serveSetup(rec, req)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("POST /api/desktop/start (%s) status = %d, want 400 (body=%q)", tc.name, rec.Code, rec.Body.String())
				}
			})
		}
	})

	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate closed port: %v", err)
	}
	closedAddr := closedLn.Addr().String()
	_ = closedLn.Close()

	asyncErrCases := []struct {
		name        string
		payload     string
		wantErrPart string
	}{
		{
			name:        "unknown-mode",
			payload:     `{"mode":"bogus"}`,
			wantErrPart: "unknown mode",
		},
		{
			name:        "local-without-serve-hook",
			payload:     `{"mode":"local"}`,
			wantErrPart: "local server handler not configured",
		},
		{
			name:        "remote-empty-link",
			payload:     `{"mode":"remote","link":"   "}`,
			wantErrPart: "remote address is required",
		},
		{
			name:        "remote-invalid-scheme",
			payload:     `{"mode":"remote","link":"ftp://example.com"}`,
			wantErrPart: "expected tailcat://",
		},
		{
			name:        "remote-invalid-tailcat",
			payload:     `{"mode":"remote","link":"tailcat://bad-host"}`,
			wantErrPart: "invalid tailcat link",
		},
		{
			name:        "remote-invalid-http-host",
			payload:     `{"mode":"remote","link":"http:///missing-host"}`,
			wantErrPart: "invalid remote address",
		},
		{
			name:        "remote-unreachable-http",
			payload:     fmt.Sprintf(`{"mode":"remote","link":"http://%s"}`, closedAddr),
			wantErrPart: "cannot reach",
		},
	}

	for _, tc := range asyncErrCases {
		t.Run(tc.name, func(t *testing.T) {
			changes := make(chan desktophost.Snapshot, 16)
			d := newTestDesktopWithHooks(t, "", desktophost.Hooks{
				OnChange: func(snap desktophost.Snapshot) {
					changes <- snap
				},
			})

			req := httptest.NewRequest(http.MethodPost, "/api/desktop/start", strings.NewReader(tc.payload))
			rec := httptest.NewRecorder()
			d.serveSetup(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /api/desktop/start status = %d, want 200 (body=%q)", rec.Code, rec.Body.String())
			}
			var ack map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &ack); err != nil || ack["ok"] != true {
				t.Fatalf("unexpected /api/desktop/start ack: %q (err=%v)", rec.Body.String(), err)
			}

			errSnap := waitSnapshot(t, changes, func(s desktophost.Snapshot) bool {
				return s.StatusState == "error"
			}, tc.name+" error state")
			if !strings.Contains(errSnap.StatusError, tc.wantErrPart) {
				t.Fatalf("StatusError = %q, want substring %q", errSnap.StatusError, tc.wantErrPart)
			}

			state := getDesktopAPI(t, d)
			if state.StatusState != "error" || !strings.Contains(state.StatusError, tc.wantErrPart) {
				t.Fatalf("GET /api/desktop after error = %+v, want statusState=error containing %q", state, tc.wantErrPart)
			}
		})
	}
}

func TestServeSetupLocalStartTokenRotationAndReset(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	const localToken = "test-local-token"
	cfgJSON := fmt.Sprintf(`{"http":{"host":"127.0.0.1","port":%d,"apiToken":%q},"bots":[{"id":"assistant","name":"Pebble"}]}`, port, localToken)
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	modeURLCh := make(chan string, 4)
	resetCh := make(chan struct{}, 4)
	serveStoppedCh := make(chan struct{}, 1)
	var settingsHit sync.Mutex
	sawSettings := false

	d := newTestDesktopWithHooks(t, dir, desktophost.Hooks{
		ServeLocal: func(ctx context.Context, _ string) error {
			mux := http.NewServeMux()
			mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+localToken {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				w.Header().Set("X-Pebble-PID", fmt.Sprintf("%d", os.Getpid()))
				desktophost.WriteJSON(w, map[string]any{"protocolVersion": 2})
			})
			mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+localToken {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				settingsHit.Lock()
				sawSettings = true
				settingsHit.Unlock()
				desktophost.WriteJSON(w, map[string]any{"ok": true})
			})
			srv := &http.Server{Handler: mux}
			go func() {
				<-ctx.Done()
				sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = srv.Shutdown(sctx)
			}()
			err := srv.Serve(ln)
			serveStoppedCh <- struct{}{}
			if err == http.ErrServerClosed {
				return nil
			}
			return err
		},
		OnModeURL: func(u string) { modeURLCh <- u },
		OnReset:   func() { resetCh <- struct{}{} },
	})

	req := httptest.NewRequest(http.MethodPost, "/api/desktop/start", strings.NewReader(`{"mode":"  local  "}`))
	rec := httptest.NewRecorder()
	d.serveSetup(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/desktop/start local status = %d, want 200", rec.Code)
	}

	wantURL := fmt.Sprintf("http://127.0.0.1:%d/", port)
	select {
	case gotURL := <-modeURLCh:
		if gotURL != wantURL {
			t.Fatalf("OnModeURL = %q, want %q", gotURL, wantURL)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for local mode URL (state=%+v)", d.host.Snapshot())
	}

	settingsHit.Lock()
	warmed := sawSettings
	settingsHit.Unlock()
	if !warmed {
		t.Fatal("expected startLocal warmup probe to hit /api/settings")
	}

	state := getDesktopAPI(t, d)
	if state.Mode != "local" || state.StatusState != "" || state.StatusError != "" || state.DataDir != dir {
		t.Fatalf("unexpected /api/desktop in local mode: %+v", state)
	}
	if got := d.host.Snapshot().ActiveToken; got != localToken {
		t.Fatalf("ActiveToken = %q, want %q", got, localToken)
	}

	d.host.SetLocalToken("rotated-local-token")
	if got := d.host.Snapshot().ActiveToken; got != "rotated-local-token" {
		t.Fatalf("rotated ActiveToken = %q, want %q", got, "rotated-local-token")
	}

	d.host.Reset()
	select {
	case <-resetCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnReset callback")
	}
	select {
	case <-serveStoppedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for ServeLocal shutdown on Reset")
	}

	afterReset := getDesktopAPI(t, d)
	if afterReset.Mode != "" || afterReset.StatusState != "" || afterReset.StatusError != "" {
		t.Fatalf("unexpected /api/desktop after Reset: %+v", afterReset)
	}
	rawPrefs, err := os.ReadFile(filepath.Join(dir, "desktop.json"))
	if err != nil {
		t.Fatalf("read persisted desktop.json: %v", err)
	}
	var saved desktophost.Prefs
	if err := json.Unmarshal(rawPrefs, &saved); err != nil {
		t.Fatalf("decode persisted desktop.json: %v", err)
	}
	if saved.Mode != "" {
		t.Fatalf("persisted Mode after Reset = %q, want empty", saved.Mode)
	}
}

func TestServeSetupRemoteStartProxyAndTraySync(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			desktophost.WriteJSON(w, map[string]any{"ok": true})
		case "/api/ping":
			desktophost.WriteJSON(w, map[string]any{"pong": true, "auth": r.Header.Get("Authorization")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	var trayMu sync.Mutex
	trayEvents := make(chan trayMenuSnapshot, 32)
	modeURLCh := make(chan string, 4)
	resetCh := make(chan struct{}, 4)

	var d *desktop
	d = newTestDesktopWithHooks(t, "", desktophost.Hooks{
		OnChange: func(snap desktophost.Snapshot) {
			trayMu.Lock()
			d.syncTrayFromSnapshot(snap)
			ev := trayMenuSnapshot{
				snap:           snap,
				nodeHidden:     d.nodeItem.Hidden(),
				nodeChecked:    d.nodeItem.Checked(),
				takeoverHidden: d.takeoverItem.Hidden(),
				pushbackHidden: d.pushbackItem.Hidden(),
			}
			trayMu.Unlock()
			select {
			case trayEvents <- ev:
			default:
			}
		},
		OnModeURL: func(u string) { modeURLCh <- u },
		OnReset:   func() { resetCh <- struct{}{} },
	})
	attachTestTrayMenu(d)

	startBody := fmt.Sprintf(`{"mode":"remote","link":"  %s#token=tok-from-link  "}`, upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/api/desktop/start", strings.NewReader(startBody))
	rec := httptest.NewRecorder()
	d.serveSetup(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/desktop/start remote status = %d, want 200", rec.Code)
	}

	var proxyURL string
	select {
	case proxyURL = <-modeURLCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for remote proxy URL (state=%+v)", d.host.Snapshot())
	}
	if !strings.HasPrefix(proxyURL, "http://127.0.0.1:") || !strings.HasSuffix(proxyURL, "/") {
		t.Fatalf("unexpected remote proxy URL: %q", proxyURL)
	}

	state := getDesktopAPI(t, d)
	if state.Mode != "remote" || state.Link != upstream.URL || state.StatusState != "" {
		t.Fatalf("unexpected /api/desktop in remote mode: %+v", state)
	}
	if got := d.host.Prefs().RemoteToken; got != "tok-from-link" {
		t.Fatalf("RemoteToken = %q, want %q", got, "tok-from-link")
	}

	resp, err := http.Get(proxyURL + "api/ping")
	if err != nil {
		t.Fatalf("GET proxy /api/ping: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), `"pong":true`) {
		t.Fatalf("unexpected proxy /api/ping response: %d %s", resp.StatusCode, string(bodyBytes))
	}

	nodeReq, err := http.NewRequest(http.MethodPost, proxyURL+"api/local-node", strings.NewReader(`{"enabled":true}`))
	if err != nil {
		t.Fatalf("new POST proxy /api/local-node request: %v", err)
	}
	nodeReq.Header.Set("Authorization", "Bearer tok-from-link")
	nodeResp, err := http.DefaultClient.Do(nodeReq)
	if err != nil {
		t.Fatalf("POST proxy /api/local-node: %v", err)
	}
	nodeBody, _ := io.ReadAll(nodeResp.Body)
	nodeResp.Body.Close()
	if nodeResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected POST proxy /api/local-node blocked with 403, got %d %s", nodeResp.StatusCode, string(nodeBody))
	}
	if d.host.Prefs().AllowNode {
		t.Fatal("expected AllowNode to remain false after blocked remote-proxy /api/local-node POST")
	}

	remoteTray := waitTraySnapshot(t, trayEvents, func(ts trayMenuSnapshot) bool {
		return ts.snap.Mode == "remote" && ts.snap.StatusState == "" && !ts.nodeHidden && !ts.takeoverHidden
	}, "remote mode tray items visible")
	if remoteTray.nodeChecked {
		t.Fatal("expected nodeItem initially unchecked")
	}
	if !remoteTray.pushbackHidden {
		t.Fatal("expected pushbackItem hidden in remote mode")
	}

	allow := true
	d.host.SetLocalNode(&allow, nil, nil)
	checkedTray := waitTraySnapshot(t, trayEvents, func(ts trayMenuSnapshot) bool {
		return ts.snap.Mode == "remote" && ts.nodeChecked
	}, "nodeItem checked after SetLocalNode(true)")
	if checkedTray.nodeHidden {
		t.Fatal("expected nodeItem visible while in remote mode")
	}

	reqOverride := httptest.NewRequest(
		http.MethodPost,
		"/api/desktop/start",
		strings.NewReader(fmt.Sprintf(`{"mode":"remote","link":%q,"remoteToken":"  override-tok  "}`, upstream.URL)),
	)
	recOverride := httptest.NewRecorder()
	d.serveSetup(recOverride, reqOverride)
	if recOverride.Code != http.StatusOK {
		t.Fatalf("POST /api/desktop/start override status = %d, want 200", recOverride.Code)
	}
	select {
	case <-modeURLCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for remote restart with override token")
	}
	if got := d.host.Prefs().RemoteToken; got != "override-tok" {
		t.Fatalf("RemoteToken after override = %q, want %q", got, "override-tok")
	}

	d.host.Reset()
	select {
	case <-resetCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnReset in remote mode")
	}
	resetTray := waitTraySnapshot(t, trayEvents, func(ts trayMenuSnapshot) bool {
		return ts.snap.Mode == "" && ts.nodeHidden && ts.takeoverHidden && ts.pushbackHidden
	}, "tray items hidden after Reset")
	if !resetTray.nodeHidden || !resetTray.takeoverHidden || !resetTray.pushbackHidden {
		t.Fatalf("unexpected tray state after Reset: %+v", resetTray)
	}
}

func TestServeSetupTailscaleStatusAndLogout(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"tailscaleBound":true,"tailscaleControlUrl":"https://hs.example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tsDir := filepath.Join(dir, "tailscale-client")
	if err := os.MkdirAll(tsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tsDir, "state.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	changes := make(chan desktophost.Snapshot, 8)
	d := newTestDesktopWithHooks(t, dir, desktophost.Hooks{
		OnChange: func(snap desktophost.Snapshot) {
			changes <- snap
		},
	})

	for _, target := range []string{"/api/desktop/tailscale", "/api/desktop/tailscale?peers=1"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		d.serveSetup(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", target, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"state":"disabled"`) {
			t.Fatalf("GET %s unexpected body: %s", target, rec.Body.String())
		}
	}

	reqLogout := httptest.NewRequest(http.MethodPost, "/api/desktop/tailscale/logout", nil)
	recLogout := httptest.NewRecorder()
	d.serveSetup(recLogout, reqLogout)
	if recLogout.Code != http.StatusOK {
		t.Fatalf("POST /api/desktop/tailscale/logout status = %d, want 200", recLogout.Code)
	}
	if !strings.Contains(recLogout.Body.String(), `"state":"disabled"`) {
		t.Fatalf("POST /api/desktop/tailscale/logout unexpected body: %s", recLogout.Body.String())
	}

	snap := waitSnapshot(t, changes, func(s desktophost.Snapshot) bool {
		return !s.TailscaleBound
	}, "TailscaleBound cleared after logout")
	if snap.TailscaleBound {
		t.Fatal("expected TailscaleBound=false in snapshot")
	}
	if _, err := os.Stat(tsDir); !os.IsNotExist(err) {
		t.Fatalf("expected tailscale-client dir removed after logout, stat err = %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "desktop.json"))
	if err != nil {
		t.Fatalf("read desktop.json after logout: %v", err)
	}
	var prefs desktophost.Prefs
	if err := json.Unmarshal(raw, &prefs); err != nil {
		t.Fatalf("decode desktop.json: %v", err)
	}
	if prefs.TailscaleBound {
		t.Fatal("expected persisted TailscaleBound=false after logout")
	}
}

func TestSyncTrayFromSnapshotStateMatrix(t *testing.T) {
	empty := &desktop{}
	empty.syncTrayFromSnapshot(desktophost.Snapshot{Mode: "remote", AllowNode: true, CanFailover: true, CanFailback: true})
	empty.setWindowURL("/desktop-setup")
	configureMacWindow(nil)

	d := newTestDesktop(t)
	attachTestTrayMenu(d)

	cases := []struct {
		name               string
		snap               desktophost.Snapshot
		wantNodeHidden     bool
		wantNodeChecked    bool
		wantTakeoverHidden bool
		wantPushbackHidden bool
	}{
		{
			name:               "initial-setup",
			snap:               desktophost.Snapshot{Mode: "", AllowNode: false, CanFailover: false, CanFailback: false},
			wantNodeHidden:     true,
			wantNodeChecked:    false,
			wantTakeoverHidden: true,
			wantPushbackHidden: true,
		},
		{
			name:               "standalone-local",
			snap:               desktophost.Snapshot{Mode: "local", AllowNode: false, CanFailover: false, CanFailback: false},
			wantNodeHidden:     true,
			wantNodeChecked:    false,
			wantTakeoverHidden: true,
			wantPushbackHidden: true,
		},
		{
			name:               "remote-without-link",
			snap:               desktophost.Snapshot{Mode: "remote", AllowNode: false, CanFailover: false, CanFailback: false},
			wantNodeHidden:     false,
			wantNodeChecked:    false,
			wantTakeoverHidden: true,
			wantPushbackHidden: true,
		},
		{
			name:               "remote-with-link-and-node-enabled",
			snap:               desktophost.Snapshot{Mode: "remote", Link: "tailcat://connect/tc1?port=3789", AllowNode: true, CanFailover: true, CanFailback: false},
			wantNodeHidden:     false,
			wantNodeChecked:    true,
			wantTakeoverHidden: false,
			wantPushbackHidden: true,
		},
		{
			name:               "local-failover-with-primary-link",
			snap:               desktophost.Snapshot{Mode: "local", Link: "tailcat://connect/tc1?port=3789", AllowNode: true, CanFailover: false, CanFailback: true},
			wantNodeHidden:     true,
			wantNodeChecked:    true,
			wantTakeoverHidden: true,
			wantPushbackHidden: false,
		},
		{
			name:               "reset-back-to-setup",
			snap:               desktophost.Snapshot{Mode: "", Link: "tailcat://connect/tc1?port=3789", AllowNode: false, CanFailover: false, CanFailback: false},
			wantNodeHidden:     true,
			wantNodeChecked:    false,
			wantTakeoverHidden: true,
			wantPushbackHidden: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d.syncTrayFromSnapshot(tc.snap)
			if got := d.nodeItem.Hidden(); got != tc.wantNodeHidden {
				t.Fatalf("nodeItem.Hidden() = %v, want %v", got, tc.wantNodeHidden)
			}
			if got := d.nodeItem.Checked(); got != tc.wantNodeChecked {
				t.Fatalf("nodeItem.Checked() = %v, want %v", got, tc.wantNodeChecked)
			}
			if got := d.takeoverItem.Hidden(); got != tc.wantTakeoverHidden {
				t.Fatalf("takeoverItem.Hidden() = %v, want %v", got, tc.wantTakeoverHidden)
			}
			if got := d.pushbackItem.Hidden(); got != tc.wantPushbackHidden {
				t.Fatalf("pushbackItem.Hidden() = %v, want %v", got, tc.wantPushbackHidden)
			}
		})
	}
}

func TestTrayIconAssets(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		size int
	}{
		{name: "tray_mac_template.png", data: trayMacTemplateIcon, size: 44},
		{name: "tray_color.png", data: trayColorIcon, size: 64},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img, err := png.Decode(bytes.NewReader(tc.data))
			if err != nil {
				t.Fatalf("decode %s: %v", tc.name, err)
			}
			b := img.Bounds()
			if b.Dx() != tc.size || b.Dy() != tc.size {
				t.Fatalf("%s bounds = %dx%d, want %dx%d", tc.name, b.Dx(), b.Dy(), tc.size, tc.size)
			}
			for _, pt := range [][2]int{{0, 0}, {tc.size - 1, 0}, {0, tc.size - 1}, {tc.size - 1, tc.size - 1}} {
				_, _, _, a := img.At(pt[0], pt[1]).RGBA()
				if a != 0 {
					t.Fatalf("%s corner (%d,%d) alpha = %d, want 0", tc.name, pt[0], pt[1], a)
				}
			}
			nonTransparent := 0
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					_, _, _, a := img.At(x, y).RGBA()
					if a > 0 {
						nonTransparent++
					}
				}
			}
			if nonTransparent == 0 {
				t.Fatalf("%s has no non-transparent pixels", tc.name)
			}
		})
	}
}

func TestNewDesktopWiresServeWithRestart(t *testing.T) {
	dir := t.TempDir()
	d := newDesktop(dir)
	t.Cleanup(func() {
		d.host.Halt()
		d.host.CloseTailscale()
	})

	if d.serveWithRestart == nil {
		t.Fatal("newDesktop must wire serveWithRestart")
	}
	if reflect.ValueOf(d.serveWithRestart).Pointer() != reflect.ValueOf(cli.ServeWithRestart).Pointer() {
		t.Fatal("newDesktop must default serveWithRestart to cli.ServeWithRestart")
	}

	quitCalled := make(chan struct{}, 1)
	var execCalls atomic.Int32
	var gotDir string
	var gotOnRestart bool

	d.quitApp = func() {
		select {
		case quitCalled <- struct{}{}:
		default:
		}
	}
	d.serveWithRestart = func(_ context.Context, root string, onRestart func(update.RestartRequest)) error {
		gotDir = root
		gotOnRestart = onRestart != nil
		if onRestart != nil {
			onRestart(update.RestartRequest{
				Kind:       update.InstallKindMacOSApp,
				NewVersion: "9.9.9",
				Exec: func() error {
					execCalls.Add(1)
					return nil
				},
			})
		}
		return nil
	}

	if err := d.serveLocal(context.Background(), dir); err != nil {
		t.Fatalf("serveLocal returned error: %v", err)
	}
	if gotDir != dir || !gotOnRestart {
		t.Fatalf("serveWithRestart got dir=%q onRestart=%v, want dir=%q onRestart=true", gotDir, gotOnRestart, dir)
	}
	select {
	case <-quitCalled:
	case <-time.After(2 * time.Second):
		t.Fatal("requestUpdateRestart did not trigger app quit")
	}

	if execCalls.Load() != 0 {
		t.Fatalf("restart Exec ran prematurely before app shutdown: %d", execCalls.Load())
	}
	if err := d.execPendingRestart(); err != nil {
		t.Fatalf("execPendingRestart failed: %v", err)
	}
	if execCalls.Load() != 1 {
		t.Fatalf("restart Exec count = %d, want 1", execCalls.Load())
	}
	if err := d.execPendingRestart(); err != nil {
		t.Fatalf("second execPendingRestart failed: %v", err)
	}
	if execCalls.Load() != 1 {
		t.Fatalf("restart Exec count after second call = %d, want 1", execCalls.Load())
	}
}

func TestSyncTrayFromSnapshotConcurrent(t *testing.T) {
	d := newTestDesktop(t)
	attachTestTrayMenu(d)

	snaps := []desktophost.Snapshot{
		{Mode: "remote", AllowNode: true, CanFailover: true, CanFailback: false},
		{Mode: "local", AllowNode: false, CanFailover: false, CanFailback: true},
		{Mode: "", AllowNode: false, CanFailover: false, CanFailback: false},
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				d.syncTrayFromSnapshot(snaps[(id+i)%len(snaps)])
			}
		}(g)
	}
	wg.Wait()
}
