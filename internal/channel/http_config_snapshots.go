package channel

import (
	"bot-hub/internal/hub"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (s *HTTPServer) handleConfigSnapshotsList(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid limit"})
			return
		}
		limit = n
	}
	st, err := s.hub.ListConfigSnapshots(r.Context(), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *HTTPServer) handleConfigSnapshotCreate(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil && err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	actor := "api"
	if p := authPrincipalFromRequest(r); p.BotID != "" {
		actor = "bot:" + p.BotID
	} else if p.NodeID != "" {
		actor = "node:" + p.NodeID
	}
	entry, created, err := s.hub.RecordConfigSnapshotNow(r.Context(), "manual", actor, strings.TrimSpace(req.Note))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"created":  created,
		"snapshot": entry,
	})
}

func (s *HTTPServer) handleConfigSnapshotDiff(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	rev := strings.TrimSpace(r.PathValue("rev"))
	if rev == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "snapshot rev is required"})
		return
	}
	diff, err := s.hub.DiffConfigSnapshot(r.Context(), rev)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

func (s *HTTPServer) handleConfigSnapshotRollback(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	rev := strings.TrimSpace(r.PathValue("rev"))
	if rev == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "snapshot rev is required"})
		return
	}
	var req struct {
		DryRun bool     `json:"dryRun"`
		BotIDs []string `json:"botIds"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	p := authPrincipalFromRequest(r)
	if isBotPrincipal(p) && !req.DryRun {
		writeForbidden(w, "settings_card_required", "bot tokens cannot silently roll back settings; use dryRun=true to preview and propose changes via send_card(kind=\"settings\", ...)")
		return
	}
	actor := "api"
	if p.BotID != "" {
		actor = "bot:" + p.BotID
	} else if p.NodeID != "" {
		actor = "node:" + p.NodeID
	}
	res, err := s.hub.RollbackConfigSnapshot(r.Context(), rev, hub.ConfigRollbackOptions{
		DryRun: req.DryRun,
		BotIDs: req.BotIDs,
		Actor:  actor,
	})
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
