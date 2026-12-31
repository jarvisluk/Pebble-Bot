package channel

import (
	"bot-hub/internal/vault"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jarvisluk/pebble-kit/pairing"
)

func (s *HTTPServer) handleVaultImportBrowsers(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	if s == nil || s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	status := s.hub.DetectLocalVaultBrowsers()
	writeJSON(w, http.StatusOK, status)
}

func (s *HTTPServer) handleVaultImportFromBrowser(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{ForwardOwnerPIN: true}) {
		return
	}
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	if err := s.verifyOwnerAuth(r, pairing.OwnerAuthRequest{
		Action: ownerAuthActionVaultBrowserImport,
		Reason: "Import saved logins from local browser",
	}); err != nil {
		writeOwnerAuthError(w, err)
		return
	}
	if _, err := s.ensureVaultWithMirror(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var req vault.BrowserImportRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body", "code": "invalid_request"})
		return
	}
	if vault.NormalizeBrowserKind(req.Browser) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported browser (expected chrome or edge)", "code": "invalid_browser"})
		return
	}
	// Strip any internal-only fields (already json:"-", defensive clear).
	req.UserDataDir = ""
	req.RawKey = nil
	req.OSOverride = ""

	res, err := s.hub.ImportVaultFromBrowser(req)
	if err != nil {
		code := vault.BrowserErrorCode(err)
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, vault.ErrBrowserKeychainDenied), errors.Is(err, vault.ErrBrowserKeychainLocked):
			status = http.StatusForbidden
		case errors.Is(err, vault.ErrBrowserNotFound), errors.Is(err, vault.ErrBrowserProfileNotFound), errors.Is(err, vault.ErrBrowserKeychainNotFound):
			status = http.StatusNotFound
		case errors.Is(err, vault.ErrBrowserUnsupportedOS):
			status = http.StatusNotImplemented
		}
		writeJSON(w, status, map[string]any{"error": err.Error(), "code": code})
		return
	}
	if !req.DryRun && (res.Added > 0 || res.Updated > 0 || res.Enriched > 0) {
		s.hub.BroadcastVaultUpdated()
		s.triggerAsyncVaultSync()
	}
	writeJSON(w, http.StatusOK, res)
}
