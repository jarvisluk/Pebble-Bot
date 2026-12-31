package channel

import (
	"bot-hub/internal/hub"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func isValidCompactionBlockID(id string) bool {
	if len(id) == 0 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (s *HTTPServer) handleCheckpointSession(w http.ResponseWriter, r *http.Request) {
	if !ensureCoordinatorScoped(w, r, "checkpointing bot session") {
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot checkpoint another bot session"})
		return
	}
	var in hub.CheckpointSessionInput
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, "/api/bots/"+url.PathEscape(botID)+"/checkpoint", in) {
		return
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(r.URL.RawQuery, "callerBotId"))
	res, err := s.hub.CheckpointSession(callerBotID, botID, in)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleGetContextStatus(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot access another bot context status"})
		return
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(r.URL.RawQuery, "callerBotId"))
	res, err := s.hub.GetContextStatus(callerBotID, botID)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleListCompactionBlocks(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot list another bot compaction blocks"})
		return
	}
	rawQ := r.URL.RawQuery
	activeOnly := true
	if raw := strings.TrimSpace(queryParamFast(rawQ, "activeOnly")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid activeOnly parameter"})
			return
		}
		activeOnly = v
	}
	limit := 0
	if raw := strings.TrimSpace(queryParamFast(rawQ, "limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid limit parameter"})
			return
		}
		limit = v
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	blocks, err := s.hub.ListCompactionBlocks(callerBotID, botID, activeOnly, limit)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"blocks": blocks})
}

func (s *HTTPServer) handleExpandCompactedBlock(w http.ResponseWriter, r *http.Request) {
	if !ensureCoordinatorScoped(w, r, "expanding compaction block") {
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	blockID := strings.TrimSpace(r.PathValue("blockId"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot expand another bot compaction block"})
		return
	}
	if !isValidCompactionBlockID(blockID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid blockId"})
		return
	}
	var body struct {
		Mode     string `json:"mode"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
		MaxChars int    `json:"maxChars"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if body.Offset < 0 || body.Limit < 0 || body.MaxChars < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "offset, limit, and maxChars must be non-negative"})
		return
	}
	if mode := strings.ToLower(strings.TrimSpace(body.Mode)); mode != "" && mode != "file" && mode != "inline" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "mode must be 'file' or 'inline'"})
		return
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(r.URL.RawQuery, "callerBotId"))
	res, err := s.hub.ExpandCompactedBlock(callerBotID, botID, blockID, body.Mode, body.Offset, body.Limit, body.MaxChars)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleListContextReceipts(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot list another bot context receipts"})
		return
	}
	rawQ := r.URL.RawQuery
	limit := 20
	if raw := strings.TrimSpace(queryParamFast(rawQ, "limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid limit parameter"})
			return
		}
		if v > 0 {
			limit = v
		}
	}
	if limit > 50 {
		limit = 50
	}
	sessionID := strings.TrimSpace(queryParamFast(rawQ, "sessionId"))
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	receipts, err := s.hub.ListBotContextReceiptsForCaller(callerBotID, botID, sessionID, limit)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"receipts": receipts})
}

func (s *HTTPServer) handleGetTaskContextReceipt(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := strings.TrimSpace(r.PathValue("taskId"))
	if !s.ensureTaskAccessible(w, r, taskID) {
		return
	}
	receipt, err := s.hub.GetTaskContextReceipt(taskID)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

func writeCompactionError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, hub.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, hub.ErrBotNotFound), errors.Is(err, sql.ErrNoRows):
		status = http.StatusNotFound
	case isCompactionValidationError(err):
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func isCompactionValidationError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "is required") ||
		strings.Contains(msg, "invalid blockId") ||
		strings.Contains(msg, "invalid expand mode") ||
		strings.Contains(msg, "invalid timing")
}
