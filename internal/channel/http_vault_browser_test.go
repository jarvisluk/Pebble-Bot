package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/vault"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestHTTPVaultBrowserImportSecurityAndOwnerAuth(t *testing.T) {
	h, srv, mux, tmp := newVaultTestServer(t)
	h.SetVaultBrowserDetector(func() vault.LocalBrowsersStatus {
		return vault.DiscoverLocalBrowsersWithRoots("darwin", map[string]string{
			vault.BrowserChrome: tmp + "/synthetic-chrome",
			vault.BrowserEdge:   tmp + "/synthetic-edge",
		})
	})

	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1", "127.0.0.1:50000"
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	// 1. Scoped bot token and external agent token are strictly forbidden from browser import endpoints.
	botToken := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	svc, err := h.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault: %v", err)
	}
	extTokBytes, err := os.ReadFile(svc.ExternalAgentTokenPath())
	if err != nil {
		t.Fatalf("read external agent token: %v", err)
	}
	extToken := strings.TrimSpace(string(extTokBytes))
	for _, tok := range []string{botToken, extToken} {
		if tok == "" {
			continue
		}
		if w := doReq(http.MethodGet, "/api/vault/import/browsers", tok, ""); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for restricted principal on GET /api/vault/import/browsers, got %d %s", w.Code, w.Body.String())
		}
		if w := doReq(http.MethodPost, "/api/vault/import/browser", tok, `{"browser":"chrome","dryRun":true}`); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for restricted principal on POST /api/vault/import/browser, got %d %s", w.Code, w.Body.String())
		}
	}

	// 2. Owner GET /api/vault/import/browsers returns metadata only (no filesystem paths or secrets).
	wList := doReq(http.MethodGet, "/api/vault/import/browsers", "admin-tok", "")
	if wList.Code != http.StatusOK {
		t.Fatalf("GET /api/vault/import/browsers failed: %d %s", wList.Code, wList.Body.String())
	}
	if strings.Contains(wList.Body.String(), "Login Data") || strings.Contains(wList.Body.String(), "Local State") {
		t.Fatalf("browser discovery response leaked internal file paths: %s", wList.Body.String())
	}
	var status vault.LocalBrowsersStatus
	if err := json.Unmarshal(wList.Body.Bytes(), &status); err != nil {
		t.Fatalf("unmarshal browser status: %v", err)
	}
	if len(status.Browsers) != 2 {
		t.Fatalf("expected chrome & edge entries, got %+v", status.Browsers)
	}

	// 3. POST /api/vault/import/browser requires explicit owner auth.
	var authCalls int
	var authErr error = ErrOwnerAuthCancelled
	srv.SetOwnerAuthVerifier(func(_ context.Context, _ string) error {
		authCalls++
		return authErr
	})
	wCancel := doReq(http.MethodPost, "/api/vault/import/browser", "admin-tok", `{"browser":"chrome","dryRun":true}`)
	if wCancel.Code != http.StatusForbidden || !strings.Contains(wCancel.Body.String(), "owner_auth_cancelled") {
		t.Fatalf("expected 403 owner_auth_cancelled, got %d %s", wCancel.Code, wCancel.Body.String())
	}
	if authCalls != 1 {
		t.Fatalf("expected 1 owner auth call, got %d", authCalls)
	}

	// 4. Approved owner auth with invalid browser returns 400 invalid_browser.
	authErr = nil
	wInvalid := doReq(http.MethodPost, "/api/vault/import/browser", "admin-tok", `{"browser":"opera","dryRun":true}`)
	if wInvalid.Code != http.StatusBadRequest || !strings.Contains(wInvalid.Body.String(), "invalid_browser") {
		t.Fatalf("expected 400 invalid_browser, got %d %s", wInvalid.Code, wInvalid.Body.String())
	}
}
