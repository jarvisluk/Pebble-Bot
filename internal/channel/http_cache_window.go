package channel

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/hub"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (s *HTTPServer) handleContextStats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	botID, days := strings.TrimSpace(q.Get("botId")), 30
	if rawDays := strings.TrimSpace(q.Get("days")); rawDays != "" {
		v, err := strconv.Atoi(rawDays)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid days parameter"})
			return
		}
		zzIf(v > 0, func() { days = v })
	}
	limit := 20
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid limit parameter"})
			return
		}
		zzIf(v > 0, func() { limit = v })
	}
	res, err := s.hub.ContextStats(botID, days, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleListCacheWindows(w http.ResponseWriter, _ *http.Request) {
	res, err := s.hub.ListCacheWindows()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleStartCacheProbe(w http.ResponseWriter, r *http.Request) {
	var req hub.StartCacheProbeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	// Manual HTTP probes are explicitly user-initiated, so run even for providers
	// with deterministic TTLs (automatic background probes skip them).
	req.ForceDeterministic = true
	job, err := s.hub.StartCacheWindowProbe(req)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, cachewindow.ErrProbeAlreadyRunning):
			status = http.StatusConflict
		case errors.Is(err, hub.ErrTooManyActiveProbes):
			status = http.StatusTooManyRequests
		case errors.Is(err, hub.ErrBotNotFound):
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}
func (s *HTTPServer) handleCancelCacheProbe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileKey string `json:"profileKey"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(req.ProfileKey) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "profileKey is required"})
		return
	}
	cancelled := s.hub.CancelCacheWindowProbe(req.ProfileKey)
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": cancelled})
}
func (s *HTTPServer) handleDeleteCacheProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileKey string `json:"profileKey"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(req.ProfileKey) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "profileKey is required"})
		return
	}
	if err := s.hub.DeleteCacheWindowProfile(req.ProfileKey); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}
