package desktophost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
)

func TestAppendPathIfMissing(t *testing.T) {
	sep := string(os.PathListSeparator)
	base := "/usr/bin" + sep + "/bin"
	extra := filepath.FromSlash("/App/Contents/Resources/bin")
	got := AppendPathIfMissing(base, extra)
	want := "/usr/bin" + sep + "/bin" + sep + extra
	if got != want {
		t.Fatalf("AppendPathIfMissing = %q, want %q", got, want)
	}
	withDup := "/usr/bin" + sep + extra + sep + "/bin"
	dup := AppendPathIfMissing(withDup, extra+string(os.PathSeparator))
	if dup != withDup {
		t.Fatalf("expected deduplicated PATH, got %q", dup)
	}
}

func TestChromiumExecutableFromHandlers(t *testing.T) {
	edge := filepath.FromSlash("/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge")
	chrome := filepath.FromSlash("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	arc := filepath.FromSlash("/Users/u/Applications/Arc.app/Contents/MacOS/Arc")
	home := filepath.FromSlash("/Users/u")

	plistChrome := []byte(`{"LSHandlers":[{"LSHandlerURLScheme":"https","LSHandlerRoleAll":"com.google.chrome"}]}`)
	got := ChromiumExecutableFromHandlers(plistChrome, home, func(p string) bool {
		return p == edge || p == chrome
	})
	if got != chrome {
		t.Fatalf("expected Chrome, got %q", got)
	}

	plistArc := []byte(`{"LSHandlers":[{"LSHandlerContentType":"com.apple.default-app.web-browser","LSHandlerRoleAll":"company.thebrowser.browser"}]}`)
	got = ChromiumExecutableFromHandlers(plistArc, home, func(p string) bool {
		return p == filepath.Clean(arc) || p == chrome
	})
	if got != arc {
		t.Fatalf("expected Arc from ~/Applications, got %q", got)
	}

	plistSafari := []byte(`{"LSHandlers":[{"LSHandlerURLScheme":"https","LSHandlerRoleAll":"com.apple.safari"}]}`)
	got = ChromiumExecutableFromHandlers(plistSafari, home, func(p string) bool {
		return p == chrome
	})
	if got != chrome {
		t.Fatalf("expected fallback to Chrome when Safari is default, got %q", got)
	}

	got = ChromiumExecutableFromHandlers(nil, home, func(string) bool { return false })
	if got != "" {
		t.Fatalf("expected empty when no Chromium installed, got %q", got)
	}
}

func TestParseRemoteTarget(t *testing.T) {
	ts, err := ParseRemoteTarget("tailscale://mac-mini.ts.net#token=sec123")
	if err != nil {
		t.Fatalf("tailscale parse error: %v", err)
	}
	if ts.Kind != "tailscale" || ts.Addr != "mac-mini.ts.net:3789" || ts.BaseURL != "http://mac-mini.ts.net:3789" || ts.Token != "sec123" {
		t.Fatalf("unexpected tailscale target: %+v", ts)
	}

	httpTarget, err := ParseRemoteTarget("https://100.64.0.2:8443#token=abc")
	if err != nil {
		t.Fatalf("https parse error: %v", err)
	}
	if httpTarget.Kind != "http" || httpTarget.BaseURL != "https://100.64.0.2:8443" || httpTarget.Token != "abc" {
		t.Fatalf("unexpected https target: %+v", httpTarget)
	}

	if _, err := ParseRemoteTarget("invalid-link"); err == nil {
		t.Fatal("expected error for invalid remote link")
	}
}

func TestControlServerEndpointsAndAuth(t *testing.T) {
	dir := t.TempDir()
	resetDone := make(chan struct{}, 1)
	host := New(dir, Hooks{
		OnReset: func() {
			select {
			case resetDone <- struct{}{}:
			default:
			}
		},
	})
	host.Load()
	cs := newControlServer(host, "test-secret")
	h := cs.handler()

	reqUnauth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9000/control/status", nil)
	recUnauth := httptest.NewRecorder()
	h.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", recUnauth.Code)
	}

	reqHost := httptest.NewRequest(http.MethodGet, "http://evil.example.com/control/status", nil)
	reqHost.Header.Set("Authorization", "Bearer test-secret")
	recHost := httptest.NewRecorder()
	h.ServeHTTP(recHost, reqHost)
	if recHost.Code != http.StatusForbidden {
		t.Fatalf("non-loopback host status = %d, want 403", recHost.Code)
	}

	reqStatus := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9000/control/status", nil)
	reqStatus.Header.Set("Authorization", "Bearer test-secret")
	recStatus := httptest.NewRecorder()
	h.ServeHTTP(recStatus, reqStatus)
	if recStatus.Code != http.StatusOK {
		t.Fatalf("GET /control/status = %d, want 200", recStatus.Code)
	}
	var snap Snapshot
	if err := json.Unmarshal(recStatus.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.DataDir != dir || snap.Mode != "" || snap.DaemonProtocol != protocol.CurrentProtocol {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if len(protocol.DaemonCapabilities()) == 0 {
		t.Fatal("expected daemon capabilities")
	}

	reqNode := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/local-node", strings.NewReader(`{"enabled":true,"name":"MacBook"}`))
	reqNode.Header.Set("Authorization", "Bearer test-secret")
	recNode := httptest.NewRecorder()
	h.ServeHTTP(recNode, reqNode)
	if recNode.Code != http.StatusOK {
		t.Fatalf("POST /control/local-node = %d, want 200", recNode.Code)
	}
	if !host.Prefs().AllowNode || host.Prefs().NodeName != "MacBook" {
		t.Fatalf("local-node prefs not updated: %+v", host.Prefs())
	}

	reqTS := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9000/control/tailscale", nil)
	reqTS.Header.Set("Authorization", "Bearer test-secret")
	recTS := httptest.NewRecorder()
	h.ServeHTTP(recTS, reqTS)
	if recTS.Code != http.StatusOK || !strings.Contains(recTS.Body.String(), `"state":"disabled"`) {
		t.Fatalf("unexpected tailscale status: %d %s", recTS.Code, recTS.Body.String())
	}

	reqPermsUnauth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9000/control/permissions", nil)
	recPermsUnauth := httptest.NewRecorder()
	h.ServeHTTP(recPermsUnauth, reqPermsUnauth)
	if recPermsUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET /control/permissions = %d, want 401", recPermsUnauth.Code)
	}

	reqPerms := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9000/control/permissions", nil)
	reqPerms.Header.Set("Authorization", "Bearer test-secret")
	recPerms := httptest.NewRecorder()
	h.ServeHTTP(recPerms, reqPerms)
	if recPerms.Code != http.StatusOK {
		t.Fatalf("GET /control/permissions = %d, want 200: %s", recPerms.Code, recPerms.Body.String())
	}
	var permsResp struct {
		Platform string `json:"platform"`
		Items    []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(recPerms.Body.Bytes(), &permsResp); err != nil {
		t.Fatalf("decode /control/permissions: %v", err)
	}
	if permsResp.Platform == "" || len(permsResp.Items) == 0 {
		t.Fatalf("unexpected /control/permissions payload: %+v", permsResp)
	}

	reqPermEmpty := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/permissions/request", strings.NewReader(`{}`))
	reqPermEmpty.Header.Set("Authorization", "Bearer test-secret")
	recPermEmpty := httptest.NewRecorder()
	h.ServeHTTP(recPermEmpty, reqPermEmpty)
	if recPermEmpty.Code != http.StatusBadRequest {
		t.Fatalf("empty POST /control/permissions/request = %d, want 400", recPermEmpty.Code)
	}

	reqPermUnknown := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/permissions/request", strings.NewReader(`{"permission":"unknown_perm"}`))
	reqPermUnknown.Header.Set("Authorization", "Bearer test-secret")
	recPermUnknown := httptest.NewRecorder()
	h.ServeHTTP(recPermUnknown, reqPermUnknown)
	if recPermUnknown.Code != http.StatusBadRequest {
		t.Fatalf("unknown POST /control/permissions/request = %d, want 400", recPermUnknown.Code)
	}

	reqReset := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/reset", nil)
	reqReset.Header.Set("Authorization", "Bearer test-secret")
	recReset := httptest.NewRecorder()
	h.ServeHTTP(recReset, reqReset)
	if recReset.Code != http.StatusOK {
		t.Fatalf("POST /control/reset = %d, want 200", recReset.Code)
	}
	select {
	case <-resetDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for async reset")
	}
}

func TestSyncRemoteTokenFromResponse(t *testing.T) {
	dir := t.TempDir()
	host := New(dir, Hooks{})
	host.Load()
	host.setRemoteToken("remote-token")

	reqBearer := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/bots", nil)
	reqBearer.Header.Set("Authorization", "Bearer remote-token")
	reqBearer.AddCookie(&http.Cookie{Name: "bot_hub_token", Value: "stale-local-token"})
	host.syncRemoteTokenFromResponse(&http.Response{
		StatusCode: http.StatusOK,
		Request:    reqBearer,
	})
	if got := host.Prefs().RemoteToken; got != "remote-token" {
		t.Fatalf("RemoteToken overwritten with Bearer present: got %q, want %q", got, "remote-token")
	}

	for _, targetURL := range []string{
		"http://127.0.0.1:3790/api/bots",
		"http://127.0.0.1:3790/api/media/abc?ticket=t1",
	} {
		reqCookie := httptest.NewRequest(http.MethodGet, targetURL, nil)
		reqCookie.AddCookie(&http.Cookie{Name: "bot_hub_token", Value: "forged-cookie-token"})
		host.syncRemoteTokenFromResponse(&http.Response{
			StatusCode: http.StatusOK,
			Request:    reqCookie,
		})
		if got := host.Prefs().RemoteToken; got != "remote-token" {
			t.Fatalf("RemoteToken overwritten by %s request cookie: got %q, want %q", targetURL, got, "remote-token")
		}
	}

	reqGetLogin := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/login", nil)
	host.syncRemoteTokenFromResponse(&http.Response{
		StatusCode: http.StatusOK,
		Request:    reqGetLogin,
		Header: http.Header{
			"Set-Cookie": []string{(&http.Cookie{Name: "bot_hub_token", Value: "get-login-token"}).String()},
		},
	})
	if got := host.Prefs().RemoteToken; got != "remote-token" {
		t.Fatalf("RemoteToken overwritten by GET /api/login: got %q, want %q", got, "remote-token")
	}

	reqLogin := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3790/api/login", nil)
	host.syncRemoteTokenFromResponse(&http.Response{
		StatusCode: http.StatusOK,
		Request:    reqLogin,
		Header: http.Header{
			"Set-Cookie": []string{(&http.Cookie{Name: "bot_hub_token", Value: "login-token"}).String()},
		},
	})
	if got := host.Prefs().RemoteToken; got != "login-token" {
		t.Fatalf("RemoteToken from POST /api/login = %q, want %q", got, "login-token")
	}
}

func TestSetLocalTokenUpdatesSnapshotAndNotifies(t *testing.T) {
	dir := t.TempDir()
	var snapshots []Snapshot
	host := New(dir, Hooks{
		OnChange: func(snap Snapshot) {
			snapshots = append(snapshots, snap)
		},
	})
	host.Load()

	host.mu.Lock()
	host.prefs.Mode = "local"
	host.activeURL = "http://127.0.0.1:3789/"
	host.activeToken = ""
	host.mu.Unlock()

	host.SetLocalToken("  new-local-tok  ")
	if got := host.Snapshot().ActiveToken; got != "new-local-tok" {
		t.Fatalf("Snapshot.ActiveToken = %q, want %q", got, "new-local-tok")
	}
	if len(snapshots) != 1 || snapshots[0].ActiveToken != "new-local-tok" {
		t.Fatalf("expected OnChange with new-local-tok, got %+v", snapshots)
	}

	host.SetLocalToken("new-local-tok")
	if len(snapshots) != 1 {
		t.Fatalf("expected no duplicate OnChange for same token, got %d", len(snapshots))
	}

	host.mu.Lock()
	host.prefs.Mode = "remote"
	host.activeToken = "remote-tok"
	host.mu.Unlock()

	host.SetLocalToken("local-should-be-ignored")
	if got := host.Snapshot().ActiveToken; got != "remote-tok" {
		t.Fatalf("remote ActiveToken overwritten by SetLocalToken: got %q, want %q", got, "remote-tok")
	}
}

func TestStartLocalIgnoresForeignPID(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	foreign := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/meta":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Pebble-PID", "99999999")
			_, _ = w.Write([]byte(`{"protocolVersion":2}`))
		default:
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}
	}))
	foreign.Listener = ln
	foreign.Start()
	defer foreign.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgBody := fmt.Sprintf(`{"http":{"host":"127.0.0.1","port":%d},"bots":[{"id":"a","name":"A"}]}`, port)
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}

	host := New(dir, Hooks{
		ServeLocal: func(_ context.Context, _ string) error {
			time.Sleep(120 * time.Millisecond)
			return errors.New("bind: address already in use")
		},
	})
	done := make(chan struct{})
	_, _, err = host.startLocal(context.Background(), done)
	<-done
	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("expected ServeLocal bind error instead of foreign /api/meta PID success, got: %v", err)
	}
}

func TestDataDirResolutionAndLegacyFallback(t *testing.T) {
	freshBase := t.TempDir()
	if got, want := resolveDefaultDataDir(freshBase), filepath.Join(freshBase, "pebble"); got != want {
		t.Fatalf("fresh resolveDefaultDataDir = %q, want %q", got, want)
	}

	legacyBase := t.TempDir()
	legacyDir := filepath.Join(legacyBase, "bot-hub")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := resolveDefaultDataDir(legacyBase); got != legacyDir {
		t.Fatalf("legacy resolveDefaultDataDir = %q, want %q", got, legacyDir)
	}

	pebbleDir := filepath.Join(legacyBase, "pebble")
	if err := os.MkdirAll(pebbleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := resolveDefaultDataDir(legacyBase); got != pebbleDir {
		t.Fatalf("both-exist resolveDefaultDataDir = %q, want %q", got, pebbleDir)
	}

	customLegacy := filepath.Join(t.TempDir(), "custom-legacy")
	customPebble := filepath.Join(t.TempDir(), "custom-pebble")
	t.Setenv("PEBBLE_DATA_DIR", "")
	t.Setenv("BOT_HUB_DATA_DIR", customLegacy)
	got, err := DataDir()
	if err != nil || got != customLegacy {
		t.Fatalf("DataDir fallback = (%q, %v), want %q", got, err, customLegacy)
	}
	t.Setenv("PEBBLE_DATA_DIR", customPebble)
	got, err = DataDir()
	if err != nil || got != customPebble {
		t.Fatalf("DataDir primary = (%q, %v), want %q", got, err, customPebble)
	}
}

func TestRemoteRebindResetsAllowNode(t *testing.T) {
	var srvBNodeHits atomic.Int32
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srvA.Close()

	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/nodes") {
			srvBNodeHits.Add(1)
		}
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srvB.Close()

	modeURLCh := make(chan string, 4)
	host := New(t.TempDir(), Hooks{
		OnModeURL: func(u string) { modeURLCh <- u },
	})
	host.Load()
	defer host.Halt()

	cs := newControlServer(host, "ctrl-secret")
	h := cs.handler()

	postStart := func(link, token string) {
		t.Helper()
		body := fmt.Sprintf(`{"mode":"remote","link":%q,"remoteToken":%q}`, link, token)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/start", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer ctrl-secret")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /control/start = %d: %s", rec.Code, rec.Body.String())
		}
		select {
		case <-modeURLCh:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for start (%s), snap=%+v", link, host.Snapshot())
		}
	}

	allow := true
	host.SetLocalNode(&allow, nil, nil)
	postStart(srvA.URL+"#token=tok-a", "")
	if host.Prefs().AllowNode || host.Snapshot().AllowNode {
		t.Fatalf("expected AllowNode=false on first remote bind, got prefs=%v snap=%v", host.Prefs().AllowNode, host.Snapshot().AllowNode)
	}

	host.SetLocalNode(&allow, nil, nil)
	if !host.Prefs().AllowNode {
		t.Fatal("expected AllowNode=true after explicit SetLocalNode")
	}
	postStart(srvB.URL+"#token=tok-b", "")
	if host.Prefs().AllowNode || host.Snapshot().AllowNode {
		t.Fatalf("expected AllowNode reset to false on remote rebind to srvB, got prefs=%v snap=%v", host.Prefs().AllowNode, host.Snapshot().AllowNode)
	}
	time.Sleep(150 * time.Millisecond)
	if hits := srvBNodeHits.Load(); hits != 0 {
		t.Fatalf("expected 0 /api/nodes hits on srvB after rebind, got %d", hits)
	}

	host.SetLocalNode(&allow, nil, nil)
	postStart(srvB.URL+"/#token=tok-b-2", "")
	if !host.Prefs().AllowNode || !host.Snapshot().AllowNode {
		t.Fatalf("expected AllowNode preserved on same-link reconnect, got prefs=%v snap=%v", host.Prefs().AllowNode, host.Snapshot().AllowNode)
	}
}

func TestRemoteProxyBlocksLocalNodeAndEnforcesLoopbackHost(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/ping":
			upstreamHits.Add(1)
			WriteJSON(w, map[string]any{"pong": true})
		case "/api/local-node":
			upstreamHits.Add(1)
			WriteJSON(w, map[string]any{"available": true, "enabled": true})
		default:
			upstreamHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer upstream.Close()

	modeURLCh := make(chan string, 2)
	host := New(t.TempDir(), Hooks{
		OnModeURL: func(u string) { modeURLCh <- u },
	})
	host.Load()
	defer host.Halt()

	host.Start(Prefs{
		Mode:        "remote",
		Link:        upstream.URL + "#token=remote-secret-123",
		RemoteToken: "remote-secret-123",
	})
	var proxyURL string
	select {
	case proxyURL = <-modeURLCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for remote proxy URL (snap=%+v)", host.Snapshot())
	}

	resp, err := http.Get(proxyURL + "api/ping")
	if err != nil {
		t.Fatalf("GET /api/ping: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/ping = %d, want 200", resp.StatusCode)
	}

	hitsBefore := upstreamHits.Load()
	rebindReq, err := http.NewRequest(http.MethodGet, proxyURL+"api/ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	rebindReq.Host = "evil.attacker.example:3790"
	rebindResp, err := http.DefaultClient.Do(rebindReq)
	if err != nil {
		t.Fatalf("rebind GET /api/ping: %v", err)
	}
	rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("DNS-rebinding Host status = %d, want 403", rebindResp.StatusCode)
	}
	if upstreamHits.Load() != hitsBefore {
		t.Fatalf("non-loopback Host request reached upstream (hits %d -> %d)", hitsBefore, upstreamHits.Load())
	}

	hitsBefore = upstreamHits.Load()
	for _, tc := range []struct {
		name   string
		method string
		body   string
		cookie bool
	}{
		{name: "get-bearer", method: http.MethodGet},
		{name: "get-cookie", method: http.MethodGet, cookie: true},
		{name: "post-bearer", method: http.MethodPost, body: `{"enabled":true,"permissions":["files","exec","desktop","agent"]}`},
		{name: "post-cookie", method: http.MethodPost, body: `{"enabled":true,"permissions":["files","exec","desktop","agent"]}`, cookie: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, proxyURL+"api/local-node", strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.cookie {
				req.AddCookie(&http.Cookie{Name: "bot_hub_token", Value: "remote-secret-123"})
			} else {
				req.Header.Set("Authorization", "Bearer remote-secret-123")
			}
			r, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("%s /api/local-node: %v", tc.method, err)
			}
			r.Body.Close()
			if r.StatusCode != http.StatusForbidden {
				t.Fatalf("%s /api/local-node status = %d, want 403", tc.method, r.StatusCode)
			}
		})
	}
	if host.Prefs().AllowNode || host.Snapshot().AllowNode {
		t.Fatal("AllowNode must remain false after blocked remote-proxy /api/local-node POSTs")
	}
	if upstreamHits.Load() != hitsBefore {
		t.Fatalf("blocked /api/local-node reached upstream (hits %d -> %d)", hitsBefore, upstreamHits.Load())
	}

	cs := newControlServer(host, "daemon-only-secret")
	ctrlReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/local-node", strings.NewReader(`{"enabled":true}`))
	ctrlReq.Header.Set("Authorization", "Bearer daemon-only-secret")
	ctrlRec := httptest.NewRecorder()
	cs.handler().ServeHTTP(ctrlRec, ctrlReq)
	if ctrlRec.Code != http.StatusOK || !host.Prefs().AllowNode {
		t.Fatalf("POST /control/local-node = %d allow=%v, want 200 true", ctrlRec.Code, host.Prefs().AllowNode)
	}
}

type fakeTailscaleNode struct {
	opts       tunnel.TailscaleOptions
	startDelay time.Duration
	starts     atomic.Int32
	closes     atomic.Int32
	dialedAddr atomic.Value
	dialTarget string
}

func (f *fakeTailscaleNode) Options() tunnel.TailscaleOptions { return f.opts }
func (f *fakeTailscaleNode) Start() error {
	f.starts.Add(1)
	if f.startDelay > 0 {
		time.Sleep(f.startDelay)
	}
	return nil
}
func (f *fakeTailscaleNode) Close() error {
	f.closes.Add(1)
	return nil
}
func (f *fakeTailscaleNode) Logout(context.Context) error {
	f.closes.Add(1)
	return nil
}
func (f *fakeTailscaleNode) WaitStateChange(context.Context) tunnel.TailscaleState {
	return tunnel.TailscaleState{State: "running"}
}
func (f *fakeTailscaleNode) WaitRunning(context.Context) error { return nil }
func (f *fakeTailscaleNode) Status(context.Context, bool) tunnel.TailscaleState {
	return tunnel.TailscaleState{State: "running"}
}
func (f *fakeTailscaleNode) Dial(ctx context.Context, addr string) (net.Conn, error) {
	f.dialedAddr.Store(addr)
	var d net.Dialer
	return d.DialContext(ctx, "tcp", f.dialTarget)
}

func TestHostSaveAtomicAndPermissions(t *testing.T) {
	dir := t.TempDir()
	host := New(dir, Hooks{})
	host.Load()

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("node-%d", i)
			host.SetLocalNode(nil, &name, nil)
		}()
	}
	wg.Wait()

	path := filepath.Join(dir, "desktop.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat desktop.json: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("desktop.json perm = %o, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Prefs
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("desktop.json corrupted after concurrent Save: %v\n%s", err, string(raw))
	}
	if !strings.HasPrefix(got.NodeName, "node-") {
		t.Fatalf("unexpected saved NodeName: %+v", got)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".desktop-") {
			t.Fatalf("leaked atomic save temp file: %s", e.Name())
		}
	}
}

func TestPeerHTTPClientTailscaleScheme(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer peer.Close()

	fakeNode := &fakeTailscaleNode{
		dialTarget: strings.TrimPrefix(peer.URL, "http://"),
	}
	host := New(t.TempDir(), Hooks{})
	host.Load()
	host.mu.Lock()
	host.tsNode = fakeNode
	host.mu.Unlock()

	cli, base, tok, cleanup, err := host.peerHTTPClient(context.Background(), "tailscale://mac-mini.ts.net:3789#token=ts-secret", "")
	if err != nil {
		t.Fatalf("peerHTTPClient tailscale:// failed: %v", err)
	}
	defer cleanup()
	if base != "http://mac-mini.ts.net:3789" || tok != "ts-secret" {
		t.Fatalf("unexpected peerHTTPClient result: base=%q tok=%q", base, tok)
	}

	resp, err := cli.Get(base + "/healthz")
	if err != nil {
		t.Fatalf("GET via tailscale peerHTTPClient failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz = %d, want 200", resp.StatusCode)
	}
	if dialed, _ := fakeNode.dialedAddr.Load().(string); dialed != "mac-mini.ts.net:3789" {
		t.Fatalf("expected tsNode.Dial called with mac-mini.ts.net:3789, got %q", dialed)
	}
}

func TestConcurrentTailscaleStartSerializedSingleNode(t *testing.T) {
	dir := t.TempDir()
	host := New(dir, Hooks{})
	host.Load()

	var created atomic.Int32
	var createdNode *fakeTailscaleNode
	var mu sync.Mutex
	host.newTailscaleNodeFn = func(opts tunnel.TailscaleOptions) tailscaleNodeHandle {
		created.Add(1)
		n := &fakeTailscaleNode{opts: opts, startDelay: 40 * time.Millisecond}
		mu.Lock()
		createdNode = n
		mu.Unlock()
		return n
	}

	const callers = 8
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := host.TailscaleStart(context.Background(), "", "", false)
			if err != nil {
				errs <- err
				return
			}
			if st.State != "running" {
				errs <- fmt.Errorf("unexpected state %q", st.State)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent TailscaleStart error: %v", err)
	}

	if got := created.Load(); got != 1 {
		t.Fatalf("expected exactly 1 TailscaleNode created across %d concurrent TailscaleStart calls, got %d", callers, got)
	}
	mu.Lock()
	n := createdNode
	mu.Unlock()
	if n == nil || n.starts.Load() != 1 {
		t.Fatalf("expected Start() called once, got %v", n)
	}

	host.CloseTailscale()
	if n.closes.Load() != 1 {
		t.Fatalf("expected Close() called once on CloseTailscale, got %d", n.closes.Load())
	}
}

func TestHostStartPreemptedByResetLeavesNoOrphanedServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgBody := fmt.Sprintf(`{"http":{"host":"127.0.0.1","port":%d},"bots":[{"id":"a","name":"A"}]}`, port)
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}

	serveStarted := make(chan struct{})
	serveExited := make(chan struct{})
	var serveCount atomic.Int32

	host := New(dir, Hooks{
		ServeLocal: func(ctx context.Context, _ string) error {
			serveCount.Add(1)
			close(serveStarted)
			<-ctx.Done()
			close(serveExited)
			return ctx.Err()
		},
	})
	host.Load()

	startDone := make(chan struct{})
	go func() {
		defer close(startDone)
		host.Start(Prefs{Mode: "local"})
	}()

	select {
	case <-serveStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ServeLocal to begin")
	}

	host.Reset()

	select {
	case <-serveExited:
	case <-time.After(5 * time.Second):
		t.Fatal("ServeLocal goroutine was not canceled and awaited by Reset()")
	}
	select {
	case <-startDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Start() goroutine did not exit promptly after Reset()")
	}

	snap := host.Snapshot()
	if snap.Mode != "" || snap.ActiveURL != "" || snap.StatusState == "error" {
		t.Fatalf("expected clean reset state after preempted Start, got %+v", snap)
	}
	if serveCount.Load() != 1 {
		t.Fatalf("expected 1 ServeLocal invocation, got %d", serveCount.Load())
	}
}

func TestLocalNodePriorityControlAndPersistence(t *testing.T) {
	dir := t.TempDir()
	host := New(dir, Hooks{})
	host.Load()
	cs := newControlServer(host, "prio-secret")
	h := cs.handler()

	postLocalNode := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/local-node", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer prio-secret")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Reject invalid tier and out-of-range weight.
	if rec := postLocalNode(`{"priorityTier":"warp_speed"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid priorityTier, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := postLocalNode(`{"priorityTier":"primary","priorityWeight":1001}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid priorityWeight, got %d %s", rec.Code, rec.Body.String())
	}

	// Set valid priorityTier + priorityWeight.
	rec := postLocalNode(`{"enabled":true,"name":"Mac Studio","priorityTier":"primary","priorityWeight":90}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /control/local-node failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Enabled                 bool   `json:"enabled"`
		Name                    string `json:"name"`
		PriorityTier            string `json:"priorityTier"`
		PriorityWeight          int    `json:"priorityWeight"`
		LocalNodePriorityTier   string `json:"localNodePriorityTier"`
		LocalNodePriorityWeight int    `json:"localNodePriorityWeight"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Enabled || resp.Name != "Mac Studio" ||
		resp.PriorityTier != protocol.PeerPriorityPrimary || resp.PriorityWeight != 90 ||
		resp.LocalNodePriorityTier != protocol.PeerPriorityPrimary || resp.LocalNodePriorityWeight != 90 {
		t.Fatalf("unexpected /control/local-node response: %+v", resp)
	}

	snap := host.Snapshot()
	if snap.LocalNodePriorityTier != protocol.PeerPriorityPrimary || snap.LocalNodePriorityWeight != 90 {
		t.Fatalf("Snapshot missing priority fields: %+v", snap)
	}

	// Reloading a fresh Host from the same dataDir preserves priority tier and weight.
	host2 := New(dir, Hooks{})
	host2.Load()
	p2 := host2.Prefs()
	if p2.LocalNodePriorityTier != protocol.PeerPriorityPrimary || p2.LocalNodePriorityWeight != 90 {
		t.Fatalf("reloaded Prefs lost priority: %+v", p2)
	}

	// Alias key localNodePriorityTier updates tier and resets weight when omitted.
	rec2 := postLocalNode(`{"localNodePriorityTier":"client_only"}`)
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /control/local-node alias failed: %d %s", rec2.Code, rec2.Body.String())
	}
	if p := host.Prefs(); p.LocalNodePriorityTier != protocol.PeerPriorityClientOnly || p.LocalNodePriorityWeight != 0 {
		t.Fatalf("expected tier=client_only weight=0 after alias update, got %+v", p)
	}
}

func TestControlRetryEndpoint(t *testing.T) {
	dir := t.TempDir()
	host := New(dir, Hooks{})
	host.Load()
	cs := newControlServer(host, "retry-secret")
	h := cs.handler()

	reqEmpty := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/retry", nil)
	reqEmpty.Header.Set("Authorization", "Bearer retry-secret")
	recEmpty := httptest.NewRecorder()
	h.ServeHTTP(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusBadRequest {
		t.Fatalf("POST /control/retry with empty mode = %d, want 400", recEmpty.Code)
	}

	started := make(chan struct{}, 1)
	host2 := New(dir, Hooks{
		ServeLocal: func(ctx context.Context, _ string) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return nil
		},
	})
	host2.mu.Lock()
	host2.prefs.Mode = "local"
	host2.mu.Unlock()
	cs2 := newControlServer(host2, "retry-secret")
	h2 := cs2.handler()

	reqOK := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/retry", nil)
	reqOK.Header.Set("Authorization", "Bearer retry-secret")
	recOK := httptest.NewRecorder()
	h2.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("POST /control/retry = %d, want 200 (%s)", recOK.Code, recOK.Body.String())
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ServeLocal to start after /control/retry")
	}
	host2.Halt()
}

func TestFailoverActiveStateAndStayLocal(t *testing.T) {
	dir := t.TempDir()
	host := New(dir, Hooks{})
	host.Load()

	host.mu.Lock()
	host.prefs.Mode = "local"
	host.prefs.Link = "tailscale://mac-mini.ts.net:3789"
	host.prefs.FailoverActive = false
	host.mu.Unlock()
	snap := host.Snapshot()
	if snap.CanFailback || snap.FailoverActive {
		t.Fatalf("normal local mode with retained link must not advertise failback: %+v", snap)
	}

	host.mu.Lock()
	host.prefs.Mode = "remote"
	host.mu.Unlock()
	snapRemote := host.Snapshot()
	if !snapRemote.CanFailover || snapRemote.CanFailback || snapRemote.FailoverActive {
		t.Fatalf("remote mode with link should advertise CanFailover only: %+v", snapRemote)
	}

	host.mu.Lock()
	host.prefs.Mode = "local"
	host.prefs.FailoverActive = true
	host.mu.Unlock()
	host.Save()

	snapFailover := host.Snapshot()
	if !snapFailover.FailoverActive || !snapFailover.CanFailback || snapFailover.CanFailover {
		t.Fatalf("active local failover should advertise FailoverActive & CanFailback: %+v", snapFailover)
	}

	reloaded := New(dir, Hooks{})
	reloaded.Load()
	if snapReload := reloaded.Snapshot(); !snapReload.FailoverActive || !snapReload.CanFailback {
		t.Fatalf("reloaded host lost FailoverActive state: %+v", snapReload)
	}

	cs := newControlServer(host, "stay-secret")
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9000/control/stay-local", nil)
	req.Header.Set("Authorization", "Bearer stay-secret")
	rec := httptest.NewRecorder()
	cs.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /control/stay-local = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if snapAfter := host.Snapshot(); snapAfter.FailoverActive || snapAfter.CanFailback {
		t.Fatalf("expected StayLocal to clear FailoverActive and CanFailback, got %+v", snapAfter)
	}

	host.mu.Lock()
	host.prefs.FailoverActive = true
	host.mu.Unlock()
	host.Reset()
	if snapReset := host.Snapshot(); snapReset.FailoverActive || snapReset.CanFailback || snapReset.Mode != "" {
		t.Fatalf("expected Reset to clear Mode and FailoverActive, got %+v", snapReset)
	}
}
