package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *HTTPServer) listQuestionsForPrincipal(botID string, p authPrincipal) []hub.PendingQuestion {
	if s.hub == nil {
		return []hub.PendingQuestion{}
	}
	items := s.hub.ListQuestions(botID)
	if p.Kind == principalScoped && len(items) > 0 {
		filtered := make([]hub.PendingQuestion, 0, len(items))
		for _, item := range items {
			zzIf(!s.hub.IsPrivateFor(item.BotID, p.BotID), func() { filtered = append(filtered, item) })
		}
		items = filtered
	}
	zzIf(items == nil, func() { items = []hub.PendingQuestion{} })
	return items
}
func (s *HTTPServer) handleQuestions(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []hub.PendingQuestion{}})
		return
	}
	botID, p := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "botId")), authPrincipalFromRequest(r)
	if p.Kind == principalScoped && botID != "" && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot questions are private"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.listQuestionsForPrincipal(botID, p)})
}
func (s *HTTPServer) handleQuestionReply(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing question id"})
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	var body struct {
		Answers   map[string]any `json:"answers"`
		Cancelled bool           `json:"cancelled"`
		Message   string         `json:"message"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	items, err := s.hub.AnswerQuestion(id, body.Answers, body.Cancelled, body.Message)
	if err != nil {
		if errors.Is(err, hub.ErrQuestionNotFound) && r.Header.Get(headerPeerForwarded) == "" {
			if originHost, ok := s.hub.LookupRemoteQuestionOrigin(id); ok {
				s.forwardPendingReplyToPeer(w, r, originHost, "/api/questions/"+url.PathEscape(id)+"/reply", rawBody, "question", func() {
					s.hub.RemoveRemoteQuestion(id)
				})
				return
			}
		}
		if errors.Is(err, hub.ErrQuestionNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && len(items) > 0 {
		filtered := make([]hub.PendingQuestion, 0, len(items))
		for _, item := range items {
			zzIf(!s.hub.IsPrivateFor(item.BotID, p.BotID), func() { filtered = append(filtered, item) })
		}
		items = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items})
}
func (s *HTTPServer) listApprovalsForPrincipal(botID string, p authPrincipal) []hub.PendingApproval {
	if s.hub == nil {
		return []hub.PendingApproval{}
	}
	items := s.hub.ListApprovals(botID)
	if p.Kind == principalScoped && len(items) > 0 {
		filtered := make([]hub.PendingApproval, 0, len(items))
		for _, item := range items {
			zzIf(!s.hub.IsPrivateFor(item.BotID, p.BotID), func() { filtered = append(filtered, item) })
		}
		items = filtered
	}
	zzIf(items == nil, func() { items = []hub.PendingApproval{} })
	return items
}
func (s *HTTPServer) handleApprovals(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []hub.PendingApproval{}})
		return
	}
	botID, p := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "botId")), authPrincipalFromRequest(r)
	if p.Kind == principalScoped && botID != "" && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot approvals are private"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.listApprovalsForPrincipal(botID, p)})
}
func (s *HTTPServer) handleApprovalReply(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing approval id"})
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	var body struct {
		Decision    string `json:"decision"`
		OptionID    string `json:"optionId"`
		Reason      string `json:"reason"`
		CallerBotID string `json:"callerBotId"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	var items []hub.PendingApproval
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped || p.IsChief {
		if !p.CanApprove || p.TaskID != "" || strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "coordinator approval is not permitted for this token"})
			return
		}
		items, err = s.hub.ReplyApprovalAsCoordinator(p.BotID, id, body.Decision, body.OptionID, body.Reason)
	} else if strings.TrimSpace(body.CallerBotID) != "" {
		items, err = s.hub.ReplyApprovalAsCoordinator(body.CallerBotID, id, body.Decision, body.OptionID, body.Reason)
	} else {
		items, err = s.hub.ReplyApproval(id, body.Decision, body.OptionID, body.Reason)
	}
	if err != nil {
		if errors.Is(err, hub.ErrApprovalNotFound) && r.Header.Get(headerPeerForwarded) == "" {
			if originHost, ok := s.hub.LookupRemoteApprovalOrigin(id); ok {
				s.forwardPendingReplyToPeer(w, r, originHost, "/api/approvals/"+url.PathEscape(id)+"/reply", rawBody, "approval", func() {
					s.hub.RemoveRemoteApproval(id)
				})
				return
			}
		}
		if errors.Is(err, hub.ErrUpdateApprovalSuperseded) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "update_approval_superseded"})
			return
		}
		if errors.Is(err, hub.ErrUpdateApprovalTimeout) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "update_approval_timeout"})
			return
		}
		if errors.Is(err, hub.ErrUpdateApprovalCancelled) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "update_approval_cancelled"})
			return
		}
		if errors.Is(err, hub.ErrApprovalNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		if errors.Is(err, hub.ErrForbidden) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && len(items) > 0 {
		filtered := make([]hub.PendingApproval, 0, len(items))
		for _, item := range items {
			zzIf(!s.hub.IsPrivateFor(item.BotID, p.BotID), func() { filtered = append(filtered, item) })
		}
		items = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items})
}
func (s *HTTPServer) forwardPendingReplyToPeer(w http.ResponseWriter, r *http.Request, originHost, path string, rawBody []byte, kind string, onResolved func()) {
	peer, ok := s.findPeerHost(originHost)
	if !ok {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "origin host for " + kind + " is unavailable", "code": kind + "_origin_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 15*time.Second)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "failed to reach origin host for " + kind, "code": kind + "_origin_unavailable"})
		return
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(rawBody))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "failed to build forwarded " + kind + " reply"})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if v := strings.TrimSpace(protocol.AppVersion); v != "" {
		req.Header.Set(protocol.HeaderVersion, v)
	}
	resp, err := cli.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "failed to forward " + kind + " reply to origin host", "code": kind + "_origin_unavailable"})
		return
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<18))
	if onResolved != nil && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict) {
		onResolved()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBytes)
}
