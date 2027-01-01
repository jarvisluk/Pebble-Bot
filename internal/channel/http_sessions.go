package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func isBackgroundRecallCaller(r *http.Request, rawQ string) bool {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		role := strings.TrimSpace(p.Role)
		if strings.TrimSpace(p.TaskID) != "" || strings.EqualFold(role, "computer_use") || strings.EqualFold(role, "watch_probe") {
			return true
		}
	}
	return strings.TrimSpace(queryParamFast(rawQ, "callerTaskId")) != ""
}

func (s *HTTPServer) handleReset(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, "/api/bots/"+url.PathEscape(botID)+"/reset", nil) {
		return
	}
	prev, existed, err := s.hub.ResetSession(botID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "bot_not_found"})
		return
	}
	notice := state.NewLocalizedNotice(state.NoticeSessionResetNone, nil)
	if existed {
		notice = state.NewLocalizedNotice(state.NoticeSessionReset, map[string]string{"sessionId": prev.SessionID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"reset": existed, "previousSession": prev.SessionID, "sessionId": prev.ID, "notice": notice})
}
func (s *HTTPServer) handleRotate(w http.ResponseWriter, r *http.Request) {
	if !ensureCoordinatorScoped(w, r, "rotating bot session") {
		return
	}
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
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, "/api/bots/"+url.PathEscape(botID)+"/rotate", body) {
		return
	}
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
	s.serveSessionList(w, r, queryParamFast(r.URL.RawQuery, "botId"))
}
func (s *HTTPServer) handleListBotSessions(w http.ResponseWriter, r *http.Request) {
	s.serveSessionList(w, r, r.PathValue("id"))
}
func (s *HTTPServer) serveSessionList(w http.ResponseWriter, r *http.Request, botID string) {
	rawQ, limit := r.URL.RawQuery, 20
	if raw := queryParamFast(rawQ, "limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	list, err := s.hub.ListSessions(callerBotID, state.SessionListOptions{BotID: botID, Query: queryParamFast(rawQ, "query"), Limit: limit, IncludeActive: queryParamFast(rawQ, "includeActive") != "false"})
	if err != nil {
		status := http.StatusBadRequest
		zzIf(errors.Is(err, hub.ErrForbidden), func() { status = http.StatusForbidden })
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}
func (s *HTTPServer) handleRecallSession(w http.ResponseWriter, r *http.Request) {
	s.serveSessionRecall(w, r, queryParamFast(r.URL.RawQuery, "botId"), r.PathValue("sessionId"))
}
func (s *HTTPServer) handleRecallBotSession(w http.ResponseWriter, r *http.Request) {
	s.serveSessionRecall(w, r, r.PathValue("id"), r.PathValue("sessionId"))
}
func (s *HTTPServer) serveSessionRecall(w http.ResponseWriter, r *http.Request, botID, sessionID string) {
	rawQ := r.URL.RawQuery
	parseInt := func(name string) int {
		if v := queryParamFast(rawQ, name); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
		return 0
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	res, err := s.hub.RecallSession(callerBotID, state.RecallOptions{SessionID: sessionID, BotID: botID, Tail: parseInt("tail"), Offset: parseInt("offset"), Limit: parseInt("limit"), Query: queryParamFast(rawQ, "query"), MaxChars: parseInt("maxChars"), MessageID: queryParamFast(rawQ, "messageId"), SkipRecallTrack: isBackgroundRecallCaller(r, rawQ)})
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
	s.serveHistorySearch(w, r, queryParamFast(r.URL.RawQuery, "botId"))
}
func (s *HTTPServer) handleSearchBotHistory(w http.ResponseWriter, r *http.Request) {
	s.serveHistorySearch(w, r, r.PathValue("id"))
}
func (s *HTTPServer) serveHistorySearch(w http.ResponseWriter, r *http.Request, botID string) {
	rawQ := r.URL.RawQuery
	parseInt := func(name string) int {
		if v := queryParamFast(rawQ, name); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
		return 0
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	res, err := s.hub.SearchHistory(callerBotID, state.HistorySearchOptions{Query: queryParamFast(rawQ, "query"), BotID: botID, SessionID: queryParamFast(rawQ, "sessionId"), Before: queryParamFast(rawQ, "before"), After: queryParamFast(rawQ, "after"), Limit: parseInt("limit"), MaxChars: parseInt("maxChars"), SkipRecallTrack: isBackgroundRecallCaller(r, rawQ)})
	if err != nil {
		status := http.StatusBadRequest
		zzIf(errors.Is(err, hub.ErrForbidden), func() { status = http.StatusForbidden })
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleSearchMessages(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	rawQ := r.URL.RawQuery
	q := strings.TrimSpace(queryParamFast(rawQ, "q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "q is required"})
		return
	}
	parseInt := func(name string) int {
		if v := queryParamFast(rawQ, name); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
		return 0
	}
	p := authPrincipalFromRequest(r)
	callerBotID := ""
	if p.Kind == principalScoped {
		callerBotID = p.BotID
	}
	restrictedDevice := p.Kind == principalDevice && p.isRestrictedDeviceToken()
	res, err := s.hub.SearchMessages(callerBotID, restrictedDevice, state.HistorySearchOptions{
		Query:           q,
		BotID:           strings.TrimSpace(queryParamFast(rawQ, "botId")),
		Before:          strings.TrimSpace(queryParamFast(rawQ, "before")),
		Limit:           parseInt("limit"),
		MaxChars:        parseInt("maxChars"),
		SkipRecallTrack: true,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrForbidden) {
			status = http.StatusForbidden
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
