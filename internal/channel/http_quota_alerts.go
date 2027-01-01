package channel

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
)

func (s *HTTPServer) fetchPeerQuotasForAlerts(ctx context.Context, peerID string) ([]harness.HarnessQuota, error) {
	var resp harnessQuotasResponse
	if err := s.callPeerJSON(ctx, peerID, http.MethodGet, "/api/harnesses/quota", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Quotas, nil
}

// requireQuotaAlertsAdmin enforces that quota alert config & test endpoints are
// accessible only to admin, Chief (non-subtask/non-role), or full-access (allowAll) devices.
// These routes are intentionally excluded from scopedTokenAllowsRequest.
func requireQuotaAlertsAdmin(w http.ResponseWriter, r *http.Request) bool {
	p := authPrincipalFromRequest(r)
	switch p.Kind {
	case principalAdmin:
		return true
	case principalDevice:
		if scopesAllowAll(p.Scopes) {
			return true
		}
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "code": "quota_alerts_forbidden"})
		return false
	case principalScoped:
		if p.IsChief && p.TaskID == "" {
			return true
		}
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "code": "quota_alerts_forbidden"})
		return false
	default:
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "code": "quota_alerts_forbidden"})
		return false
	}
}

func (s *HTTPServer) handleGetQuotaAlertsConfig(w http.ResponseWriter, r *http.Request) {
	if !requireQuotaAlertsAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.hub.GetQuotaAlertsConfig())
}

func (s *HTTPServer) handlePutQuotaAlertsConfig(w http.ResponseWriter, r *http.Request) {
	if isBotPrincipal(authPrincipalFromRequest(r)) {
		writeForbidden(w, "settings_card_required", "bot tokens cannot directly modify quota alert settings; propose changes via send_card(kind=\"settings\", ...) so the user can review and confirm")
		return
	}
	if !requireQuotaAlertsAdmin(w, r) {
		return
	}
	var cfg state.QuotaAlertsConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body", "code": "invalid_json"})
		return
	}
	if err := state.NormalizeAndValidateQuotaAlertsConfig(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_config"})
		return
	}
	if err := s.hub.SetQuotaAlertsConfig(cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "save_failed"})
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *HTTPServer) handleTestQuotaAlert(w http.ResponseWriter, r *http.Request) {
	if !requireQuotaAlertsAdmin(w, r) {
		return
	}
	sent := s.hub.SendTestQuotaAlert(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sent": sent})
}

func (s *HTTPServer) handleGetPushCategories(w http.ResponseWriter, r *http.Request) {
	if !requireQuotaAlertsAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.hub.GetPushCategories())
}

func (s *HTTPServer) handlePutPushCategories(w http.ResponseWriter, r *http.Request) {
	if isBotPrincipal(authPrincipalFromRequest(r)) {
		writeForbidden(w, "settings_card_required", "bot tokens cannot directly modify notification category settings; propose changes via send_card(kind=\"settings\", ...) so the user can review and confirm")
		return
	}
	if !requireQuotaAlertsAdmin(w, r) {
		return
	}
	var view hub.PushCategoriesView
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&view); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body", "code": "invalid_json"})
		return
	}
	saved, err := s.hub.SetPushCategories(view)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "save_failed"})
		return
	}
	writeJSON(w, http.StatusOK, saved)
}
