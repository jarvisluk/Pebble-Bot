package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (s *HTTPServer) handleListWakeups(w http.ResponseWriter, r *http.Request) {
	rawQ := r.URL.RawQuery
	limit := 100
	if raw := queryParamFast(rawQ, "limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	list, err := s.hub.ListWakeups(callerBotID, state.WakeupListFilter{
		TargetKind: queryParamFast(rawQ, "targetKind"),
		TargetID:   queryParamFast(rawQ, "targetId"),
		Status:     queryParamFast(rawQ, "status"),
		Limit:      limit,
	})
	if err != nil {
		writeWakeupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"wakeups": list})
}

func (s *HTTPServer) handleScheduleWakeup(w http.ResponseWriter, r *http.Request) {
	var req hub.ScheduleWakeupRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(r.URL.RawQuery, "callerBotId"))
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		if p.BotID != "" {
			callerBotID = p.BotID
			req.CreatedByBotID = p.BotID
		}
		if p.TaskID != "" {
			req.CreatedByTaskID = p.TaskID
		}
	}
	hopBotID := strings.TrimSpace(req.CreatedByBotID)
	if hopBotID == "" {
		hopBotID = callerBotID
	}
	if p.Kind == principalScoped || s.hub.HasActiveCallerHop(hopBotID, req.CreatedByTaskID) {
		req.Hop = 0
	}
	res, err := s.hub.ScheduleWakeup(r.Context(), callerBotID, req)
	if err != nil {
		writeWakeupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleFireWakeupNow(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(r.URL.RawQuery, "callerBotId"))
	wk, err := s.hub.FireWakeupNow(r.Context(), callerBotID, id)
	if err != nil {
		writeWakeupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"wakeup": wk})
}

func (s *HTTPServer) handleCancelWakeup(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(r.URL.RawQuery, "callerBotId"))
	wk, err := s.hub.CancelWakeup(callerBotID, id)
	if err != nil {
		writeWakeupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": wk.ID})
}

func writeWakeupError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, hub.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, hub.ErrWakeupNotFound),
		errors.Is(err, hub.ErrBotNotFound),
		errors.Is(err, state.ErrTaskNotFound),
		errors.Is(err, state.ErrSessionNotFound):
		status = http.StatusNotFound
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}
