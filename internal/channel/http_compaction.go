package channel

import (
	"bot-hub/internal/hub"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var validCompactionBlockIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (s *HTTPServer) handleCheckpointSession(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot checkpoint another bot session"})
		return
	}
	var in hub.CheckpointSessionInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(in.Topic) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "topic is required"})
		return
	}
	if strings.TrimSpace(in.Summary) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "summary is required"})
		return
	}
	callerBotID := s.effectiveCallerBotID(r, r.URL.Query().Get("callerBotId"))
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
	callerBotID := s.effectiveCallerBotID(r, r.URL.Query().Get("callerBotId"))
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
	q := r.URL.Query()
	activeOnly := true
	if raw := strings.TrimSpace(q.Get("activeOnly")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid activeOnly parameter"})
			return
		}
		activeOnly = v
	}
	limit := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid limit parameter"})
			return
		}
		limit = v
	}
	callerBotID := s.effectiveCallerBotID(r, q.Get("callerBotId"))
	blocks, err := s.hub.ListCompactionBlocks(callerBotID, botID, activeOnly, limit)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"blocks": blocks})
}

func (s *HTTPServer) handleExpandCompactedBlock(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	blockID := strings.TrimSpace(r.PathValue("blockId"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot expand another bot compaction block"})
		return
	}
	if !validCompactionBlockIDRe.MatchString(blockID) {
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
	callerBotID := s.effectiveCallerBotID(r, r.URL.Query().Get("callerBotId"))
	res, err := s.hub.ExpandCompactedBlock(callerBotID, botID, blockID, body.Mode, body.Offset, body.Limit, body.MaxChars)
	if err != nil {
		writeCompactionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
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
		strings.Contains(msg, "invalid expand mode")
}
