package channel

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalLoopbackNotDeadlockedBySyncedDeviceTokens(t *testing.T) {
	// Host A has paired mobile device tokens; Host B is a fresh local desktop node
	// with empty http.apiToken bound to 127.0.0.1.
	srvA, hubA := newMeshOnboardingTestServer(t, "admin-tok-a")
	srvB, _ := newMeshOnboardingTestServer(t, "")

	rawDevTok, minted, err := srvA.mintPairedDeviceToken("", "iPhone Air", "ios", "client")
	if err != nil {
		t.Fatalf("mintPairedDeviceToken on host A: %v", err)
	}

	doB := func(method, path, remoteAddr, host, auth, body string, extraHeaders map[string]string, tunneled bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = remoteAddr
		req.Host = host
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		if tunneled {
			req = req.WithContext(context.WithValue(req.Context(), viaTailcatKey, true))
		}
		rec := httptest.NewRecorder()
		srvB.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// Sync Host A's portable bundle (hashed DeviceTokens only) onto Host B.
	bundle := hubA.ExportPortableBundle("host-a")
	rawJSON, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal portable bundle: %v", err)
	}
	if rec := doB(http.MethodPost, "/api/sync/portable", "127.0.0.1:50000", "127.0.0.1:3789", "", string(rawJSON), nil, false); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/portable on host B status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 1. Direct loopback desktop/CLI request with no token MUST succeed (never deadlock).
	if rec := doB(http.MethodGet, "/api/bots", "127.0.0.1:51234", "127.0.0.1:3789", "", "", nil, false); rec.Code != http.StatusOK {
		t.Fatalf("direct loopback GET /api/bots after DeviceTokens sync status=%d body=%s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doB(http.MethodGet, "/api/bots", "[::1]:51234", "[::1]:3789", "", "", map[string]string{"Sec-Fetch-Site": "same-origin"}, false); rec.Code != http.StatusOK {
		t.Fatalf("IPv6 loopback same-origin GET /api/bots status=%d body=%s, want 200", rec.Code, rec.Body.String())
	}

	// 2. POST /api/login from direct loopback when apiToken=="" succeeds and clears stale cookie.
	loginRec := doB(http.MethodPost, "/api/login", "127.0.0.1:51234", "127.0.0.1:3789", "", `{"token":""}`, nil, false)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("direct loopback POST /api/login with empty apiToken status=%d body=%s, want 200", loginRec.Code, loginRec.Body.String())
	}
	var sawClearCookie bool
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == authCookie && c.MaxAge < 0 {
			sawClearCookie = true
		}
	}
	if !sawClearCookie {
		t.Fatalf("expected POST /api/login with empty apiToken to expire stale %s cookie, got %+v", authCookie, loginRec.Result().Cookies())
	}

	// 3. Tunneled / remote / proxied / cross-site / DNS-rebound requests MUST still be rejected!
	if rec := doB(http.MethodGet, "/api/bots", "127.0.0.1:51234", "127.0.0.1:3789", "", "", nil, true); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tunneled request without token status=%d body=%s, want 401", rec.Code, rec.Body.String())
	}
	if rec := doB(http.MethodGet, "/api/bots", "192.168.1.42:51234", "127.0.0.1:3789", "", "", nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback remote IP without token status=%d body=%s, want 401", rec.Code, rec.Body.String())
	}
	for _, hdr := range []map[string]string{
		{"X-Forwarded-For": "203.0.113.10"},
		{"Forwarded": "for=203.0.113.10"},
		{"X-Real-IP": "203.0.113.10"},
		{"Sec-Fetch-Site": "cross-site"},
	} {
		if rec := doB(http.MethodGet, "/api/bots", "127.0.0.1:51234", "127.0.0.1:3789", "", "", hdr, false); rec.Code != http.StatusUnauthorized {
			t.Fatalf("untrusted loopback request with headers %v status=%d body=%s, want 401", hdr, rec.Code, rec.Body.String())
		}
	}
	if rec := doB(http.MethodGet, "/api/bots", "127.0.0.1:51234", "127.0.0.1:3789", "", "", map[string]string{"Origin": "https://evil.example"}, false); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin request status=%d body=%s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doB(http.MethodGet, "/api/bots", "127.0.0.1:51234", "evil.example:3789", "", "", nil, false); rec.Code != http.StatusForbidden {
		t.Fatalf("DNS-rebound Host header status=%d body=%s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doB(http.MethodPost, "/api/login", "192.168.1.42:51234", "127.0.0.1:3789", "", `{"token":""}`, nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("remote POST /api/login when apiToken==\"\" status=%d body=%s, want 401", rec.Code, rec.Body.String())
	}

	// 4. Valid synced DeviceToken still works over tunnel, and revoked DeviceToken is rejected everywhere.
	if rec := doB(http.MethodGet, "/api/bots", "127.0.0.1:51234", "127.0.0.1:3789", rawDevTok, "", nil, true); rec.Code != http.StatusOK {
		t.Fatalf("tunneled request with valid synced DeviceToken status=%d body=%s, want 200", rec.Code, rec.Body.String())
	}
	if _, ok, rerr := hubA.RevokeDeviceToken(minted.ID); rerr != nil || !ok {
		t.Fatalf("RevokeDeviceToken on host A: ok=%v err=%v", ok, rerr)
	}
	revokedJSON, err := json.Marshal(hubA.ExportPortableBundle("host-a"))
	if err != nil {
		t.Fatalf("marshal revoked bundle: %v", err)
	}
	if rec := doB(http.MethodPost, "/api/sync/portable", "127.0.0.1:50000", "127.0.0.1:3789", "", string(revokedJSON), nil, false); rec.Code != http.StatusOK {
		t.Fatalf("POST revoked portable bundle status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doB(http.MethodGet, "/api/bots", "127.0.0.1:51234", "127.0.0.1:3789", rawDevTok, "", nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked DeviceToken presented explicitly on loopback status=%d body=%s, want 401", rec.Code, rec.Body.String())
	}

	// 5. Non-loopback-bound Hub with DeviceTokens and empty apiToken MUST still reject even loopback RemoteAddr.
	nonLoopback := NewHTTPServer(nil, config.HTTPConfig{
		Host:         "0.0.0.0",
		Port:         3789,
		DeviceTokens: []config.DeviceTokenConfig{{ID: "dt-1", Token: "pbd_remote_only_tok"}},
	})
	reqNL := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	reqNL.RemoteAddr = "127.0.0.1:51234"
	reqNL.Host = "127.0.0.1:3789"
	recNL := httptest.NewRecorder()
	nonLoopback.srv.Handler.ServeHTTP(recNL, reqNL)
	if recNL.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback-bound Hub without token status=%d body=%s, want 401", recNL.Code, recNL.Body.String())
	}
}

func TestLocalLoopbackWithConfiguredAPITokenStillEnforcesAuth(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-admin-tok")

	// Direct loopback request without token must still fail closed with 401 when apiToken is configured.
	req := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	req.RemoteAddr = "127.0.0.1:51234"
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/bots without token when apiToken set status=%d body=%s, want 401", rec.Code, rec.Body.String())
	}

	// GET / must never blindly hand out bot_hub_token cookie to arbitrary browsers.
	idxReq := httptest.NewRequest(http.MethodGet, "/", nil)
	idxReq.RemoteAddr = "127.0.0.1:51234"
	idxReq.Host = "127.0.0.1:3789"
	idxRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(idxRec, idxReq)
	for _, c := range idxRec.Result().Cookies() {
		if c.Name == authCookie && c.Value != "" {
			t.Fatalf("GET / must not auto-issue %s cookie to arbitrary callers", authCookie)
		}
	}

	// POST /api/login with wrong token -> 401; with correct token -> 200 + HttpOnly SameSite=Strict cookie.
	badLogin := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"token":"wrong"}`))
	badLogin.RemoteAddr, badLogin.Host = "127.0.0.1:51234", "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(badRec, badLogin)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/login wrong token status=%d, want 401", badRec.Code)
	}

	okLogin := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"token":"secret-admin-tok"}`))
	okLogin.RemoteAddr, okLogin.Host = "127.0.0.1:51234", "127.0.0.1:3789"
	okRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(okRec, okLogin)
	if okRec.Code != http.StatusOK {
		t.Fatalf("POST /api/login valid token status=%d body=%s, want 200", okRec.Code, okRec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range okRec.Result().Cookies() {
		if c.Name == authCookie {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict %s cookie, got %+v", authCookie, sessionCookie)
	}

	// Subsequent request carrying the session cookie succeeds.
	authedReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	authedReq.RemoteAddr, authedReq.Host = "127.0.0.1:51234", "127.0.0.1:3789"
	authedReq.AddCookie(sessionCookie)
	authedRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(authedRec, authedReq)
	if authedRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots with session cookie status=%d body=%s, want 200", authedRec.Code, authedRec.Body.String())
	}
}
