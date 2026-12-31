package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestGuardTailscaleRequiresToken(t *testing.T) {
	t.Parallel()
	s := &HTTPServer{cfg: config.HTTPConfig{Host: "127.0.0.1", APIToken: "secret"}}
	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	do := func(host, token string) int {
		r := httptest.NewRequest("GET", "/api/bots", nil)
		r.Host = host
		tbIf(token != "", func() { r.Header.Set("Authorization", "Bearer "+token) })
		r = r.WithContext(context.WithValue(r.Context(), viaTailscaleKey, true))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if got := do("bothub-mac.ts.net:3789", ""); got != http.StatusUnauthorized {
		t.Fatalf("tailscale without token: %d", got)
	}
	if got := do("bothub-mac.ts.net:3789", "secret"); got != http.StatusOK {
		t.Fatalf("tailscale with token (any Host): %d", got)
	}
}
func TestTailscaleStartRefusesWithoutToken(t *testing.T) {
	t.Parallel()
	s := &HTTPServer{cfg: config.HTTPConfig{Host: "127.0.0.1", Tailscale: &config.TailscaleConfig{Enabled: true}}}
	tbFailNowIf(t, s.Start() == nil, "expected Start to fail when tailscale enabled without apiToken")
}
func TestTailscaleStatusAndConfigRedaction(t *testing.T) {
	t.Setenv("TS_TEST_AUTHKEY", "tskey-auth-secret")
	srv, h := newTestServer(
		t,
		`{
		"http": {
			"apiToken": "tok-123",
			"tailscale": {
				"enabled": false,
				"hostname": "bothub-test",
				"controlUrl": "https://headscale.example.com",
				"authKey": "${TS_TEST_AUTHKEY}"
			}
		},
		"bots": [{"id": "a", "name": "A"}]
	}`,
	)
	req := httptest.NewRequest("GET", "/api/tailscale", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok-123")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/tailscale status %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var got map[string]any
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &got))
	if _, leaked := got["apiToken"]; leaked {
		t.Fatalf("passive GET leaked apiToken: %v", got)
	}
	if _, leaked := got["authKey"]; leaked {
		t.Fatalf("GET leaked authKey: %v", got)
	}
	tbFailIf(t, got["authKeyEnvRef"] != "${TS_TEST_AUTHKEY}", "expected authKeyEnvRef, got %v", got["authKeyEnvRef"])
	tbFailIf(t, got["controlUrl"] != "https://headscale.example.com", "expected controlUrl, got %v", got["controlUrl"])
	req = httptest.NewRequest("POST", "/api/tailscale", strings.NewReader(`{"authKey":"tskey-other"}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok-123")
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusBadRequest, "expected 400 when overwriting env authKey, got %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	req = httptest.NewRequest("POST", "/api/tailscale", strings.NewReader(`{"logout":true}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok-123")
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "POST /api/tailscale logout status %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	rawCfg := tbVal(os.ReadFile(h.Config().ConfigPath))(t)
	tbFailIf(t, !strings.Contains(string(rawCfg), "${TS_TEST_AUTHKEY}"), "expected env ref preserved in config: %s", string(rawCfg))
}
func TestTailscaleTokenChangeCallback(t *testing.T) {
	srv, h := newTestServer(t, `{"http":{"apiToken":"initial-tok"},"bots":[{"id":"a","name":"A"}]}`)
	var got []string
	OnAPITokenChanged = func(tok string) { got = append(got, tok) }
	t.Cleanup(func() { OnAPITokenChanged = nil })
	req := httptest.NewRequest("POST", "/api/tailscale", strings.NewReader(`{"apiToken":"custom-ts-tok"}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer initial-tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "POST /api/tailscale custom apiToken status %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbFailIf(t, len(got) != 1 || got[0] != "custom-ts-tok", "expected callback [custom-ts-tok], got %v", got)
	req = httptest.NewRequest("POST", "/api/tailscale", strings.NewReader(`{"resetToken":true}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer custom-ts-tok")
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "POST /api/tailscale resetToken status %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	rotated, _ := resp["apiToken"].(string)
	tbFailIf(t, rotated == "" || rotated == "custom-ts-tok" || len(got) != 2 || got[1] != rotated, "expected rotated token callback (%q), got %v", rotated, got)
	tbLazyF(t, h.Config().HTTP.APIToken != rotated, "hub APIToken = %q, want %q", func() []any { return []any{h.Config().HTTP.APIToken, rotated} })
}

func TestHostTailscaleSystemReuseAndNonTailscaleControl(t *testing.T) {
	origProbe := probeHostSystemTailscaleFn
	t.Cleanup(func() { probeHostSystemTailscaleFn = origProbe })

	srv, _ := newTestServer(t, `{"http":{"apiToken":"tok-sys","port":3789},"bots":[{"id":"a","name":"A"}]}`)

	fetchStatus := func() map[string]any {
		req := httptest.NewRequest("GET", "/api/tailscale", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer tok-sys")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		tbLazyF(t, rec.Code != http.StatusOK, "GET /api/tailscale status %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
		var got map[string]any
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &got))
		return got
	}

	// 1. System Tailscale running -> mode="system", installed=true, reused without spawning embedded node
	probeHostSystemTailscaleFn = func(context.Context) tunnel.SystemTailscaleStatus {
		return tunnel.SystemTailscaleStatus{
			Installed: true,
			State:     "running",
			Hostname:  "predator",
			DNSName:   "predator.tail123.ts.net",
			IP:        "100.119.227.117",
			Tailnet:   "example.ts.net",
			Account:   "alice@example.com",
		}
	}
	srv.tailscale.mu.Lock()
	srv.tailscale.sysCacheAt = srv.tailscale.sysCacheAt.Add(-systemTailscaleCacheTTL * 2)
	srv.tailscale.mu.Unlock()

	got := fetchStatus()
	tbFailIf(t, got["mode"] != "system" || got["installed"] != true || got["enabled"] != true || got["state"] != "running", "unexpected running system status: %+v", got)
	tbFailIf(t, got["account"] != "alice@example.com" || got["link"] != "tailscale://predator.tail123.ts.net:3789", "unexpected account/link: %+v", got)
	srv.tailscale.mu.Lock()
	dupNode := srv.tailscale.node
	srv.tailscale.mu.Unlock()
	tbFailIf(t, dupNode != nil, "expected no duplicate embedded tsnet node when system Tailscale is running")

	// 2. System Tailscale installed but stopped
	probeHostSystemTailscaleFn = func(context.Context) tunnel.SystemTailscaleStatus {
		return tunnel.SystemTailscaleStatus{Installed: true, State: "stopped"}
	}
	srv.tailscale.mu.Lock()
	srv.tailscale.sysCacheAt = srv.tailscale.sysCacheAt.Add(-systemTailscaleCacheTTL * 2)
	srv.tailscale.mu.Unlock()

	got = fetchStatus()
	tbFailIf(t, got["mode"] != "system" || got["installed"] != true || got["enabled"] != false || got["state"] != "stopped", "unexpected stopped status: %+v", got)

	// 3. Non-Tailscale host control path: Tailscale not installed -> lightweight installUrl provided
	probeHostSystemTailscaleFn = func(context.Context) tunnel.SystemTailscaleStatus {
		return tunnel.SystemTailscaleStatus{Installed: false, State: "not_installed"}
	}
	srv.tailscale.mu.Lock()
	srv.tailscale.sysCacheAt = srv.tailscale.sysCacheAt.Add(-systemTailscaleCacheTTL * 2)
	srv.tailscale.mu.Unlock()

	got = fetchStatus()
	tbFailIf(t, got["mode"] != "none" || got["installed"] != false || got["enabled"] != false || got["state"] != "not_installed", "unexpected not_installed status: %+v", got)
	tbFailIf(t, got["installUrl"] != tunnel.TailscaleInstallURL, "expected installUrl=%q, got %v", tunnel.TailscaleInstallURL, got["installUrl"])
}

func TestViaTailscaleGuardDualPath(t *testing.T) {
	t.Parallel()
	s := &HTTPServer{cfg: config.HTTPConfig{Host: "127.0.0.1", APIToken: "secret"}}
	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	// Tailscale CGNAT RemoteAddr with valid Bearer token is allowed even with Tailscale Host header
	tsReq := httptest.NewRequest("GET", "/api/bots", nil)
	tsReq.Host = "predator.tail123.ts.net:3789"
	tsReq.RemoteAddr = "100.119.227.117:54321"
	tsReq.Header.Set("Authorization", "Bearer secret")
	tsRec := httptest.NewRecorder()
	h.ServeHTTP(tsRec, tsReq)
	tbFailIf(t, tsRec.Code != http.StatusOK, "expected CGNAT authenticated request to succeed, got %d", tsRec.Code)

	// Tailscale CGNAT RemoteAddr WITHOUT token must still be rejected (401)
	tsUnauth := httptest.NewRequest("GET", "/api/bots", nil)
	tsUnauth.Host = "predator.tail123.ts.net:3789"
	tsUnauth.RemoteAddr = "100.119.227.117:54321"
	tsUnauthRec := httptest.NewRecorder()
	h.ServeHTTP(tsUnauthRec, tsUnauth)
	tbFailIf(t, tsUnauthRec.Code != http.StatusUnauthorized, "expected CGNAT unauthenticated request to fail 401, got %d", tsUnauthRec.Code)

	// Non-Tailscale LAN RemoteAddr with non-loopback Host header on loopback-bound Hub must still be rejected (403)
	lanReq := httptest.NewRequest("GET", "/api/bots", nil)
	lanReq.Host = "192.168.1.42:3789"
	lanReq.RemoteAddr = "192.168.1.99:54321"
	lanReq.Header.Set("Authorization", "Bearer secret")
	lanRec := httptest.NewRecorder()
	h.ServeHTTP(lanRec, lanReq)
	tbFailIf(t, lanRec.Code != http.StatusForbidden, "expected non-Tailscale non-loopback Host on loopback Hub to be forbidden 403, got %d", lanRec.Code)
}
