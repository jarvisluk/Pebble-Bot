package channel

import (
	"bot-hub/internal/hub"
	"net/http"
	"strings"
)

func (s *HTTPServer) ensureSystemAlertsRollbackProvider() {
	if s == nil || s.hub == nil || s.hub.HasUpdateRollbackProvider() {
		return
	}
	s.updaterMu.RLock()
	u := s.updater
	s.updaterMu.RUnlock()
	if u == nil {
		u = s.updateManager()
	}
	if u != nil && !s.hub.HasUpdateRollbackProvider() {
		s.hub.SetUpdateRollbackProvider(u.RollbackEvent)
	}
}

func (s *HTTPServer) activeSystemAlerts() []hub.SystemAlert {
	if s == nil || s.hub == nil {
		return []hub.SystemAlert{}
	}
	alerts := s.hub.ActiveSystemAlerts()
	if alerts == nil {
		return []hub.SystemAlert{}
	}
	return alerts
}

func (s *HTTPServer) handleSystemAlerts(w http.ResponseWriter, r *http.Request) {
	s.ensureSystemAlertsRollbackProvider()
	alerts := s.activeSystemAlerts()
	writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts})
}

func (s *HTTPServer) handleSystemAlertDismiss(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	alertID := strings.TrimSpace(r.PathValue("id"))
	if alertID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "alert id is required"})
		return
	}
	dismissed := s.hub.DismissSystemAlert(alertID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        dismissed,
		"dismissed": dismissed,
		"alerts":    s.activeSystemAlerts(),
	})
}
