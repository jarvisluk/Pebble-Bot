package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

func (s *HTTPServer) handleReset(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	prev, existed, err := s.hub.ResetSession(botID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reset": existed, "previousSession": prev.SessionID, "sessionId": prev.ID})
}
func (s *HTTPServer) handleRotate(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot rotate another bot session"})
		return
	}
	var body struct {
		HandoffNote string `json:"handoffNote"`
		Defer       bool   `json:"defer"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	res, err := s.hub.RotateSession(botID, body.HandoffNote, body.Defer)
	if err != nil {
		status := http.StatusBadRequest
		zzIf(errors.Is(err, hub.ErrBotNotFound), func() { status = http.StatusNotFound })
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleListSessions(w http.ResponseWriter, r *http.Request) {
	s.serveSessionList(w, r, r.URL.Query().Get("botId"))
}
func (s *HTTPServer) handleListBotSessions(w http.ResponseWriter, r *http.Request) {
	s.serveSessionList(w, r, r.PathValue("id"))
}
func (s *HTTPServer) serveSessionList(w http.ResponseWriter, r *http.Request, botID string) {
	q, limit := r.URL.Query(), 20
	if raw := q.Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	callerBotID := s.effectiveCallerBotID(r, q.Get("callerBotId"))
	list, err := s.hub.ListSessions(callerBotID, state.SessionListOptions{BotID: botID, Query: q.Get("query"), Limit: limit, IncludeActive: q.Get("includeActive") != "false"})
	if err != nil {
		status := http.StatusBadRequest
		zzIf(errors.Is(err, hub.ErrForbidden), func() { status = http.StatusForbidden })
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}
func (s *HTTPServer) handleRecallSession(w http.ResponseWriter, r *http.Request) {
	s.serveSessionRecall(w, r, r.URL.Query().Get("botId"), r.PathValue("sessionId"))
}
func (s *HTTPServer) handleRecallBotSession(w http.ResponseWriter, r *http.Request) {
	s.serveSessionRecall(w, r, r.PathValue("id"), r.PathValue("sessionId"))
}
func (s *HTTPServer) serveSessionRecall(w http.ResponseWriter, r *http.Request, botID, sessionID string) {
	q := r.URL.Query()
	parseInt := func(name string) int {
		if v := q.Get(name); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
		return 0
	}
	callerBotID := s.effectiveCallerBotID(r, q.Get("callerBotId"))
	res, err := s.hub.RecallSession(callerBotID, state.RecallOptions{SessionID: sessionID, BotID: botID, Tail: parseInt("tail"), Offset: parseInt("offset"), Limit: parseInt("limit"), Query: q.Get("query"), MaxChars: parseInt("maxChars"), MessageID: q.Get("messageId")})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, hub.ErrForbidden):
			status = http.StatusForbidden
		case errors.Is(err, state.ErrSessionNotFound):
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleSearchHistory(w http.ResponseWriter, r *http.Request) {
	s.serveHistorySearch(w, r, r.URL.Query().Get("botId"))
}
func (s *HTTPServer) handleSearchBotHistory(w http.ResponseWriter, r *http.Request) {
	s.serveHistorySearch(w, r, r.PathValue("id"))
}
func (s *HTTPServer) serveHistorySearch(w http.ResponseWriter, r *http.Request, botID string) {
	q := r.URL.Query()
	parseInt := func(name string) int {
		if v := q.Get(name); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
		return 0
	}
	callerBotID := s.effectiveCallerBotID(r, q.Get("callerBotId"))
	res, err := s.hub.SearchHistory(callerBotID, state.HistorySearchOptions{Query: q.Get("query"), BotID: botID, SessionID: q.Get("sessionId"), Before: q.Get("before"), After: q.Get("after"), Limit: parseInt("limit"), MaxChars: parseInt("maxChars")})
	if err != nil {
		status := http.StatusBadRequest
		zzIf(errors.Is(err, hub.ErrForbidden), func() { status = http.StatusForbidden })
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
