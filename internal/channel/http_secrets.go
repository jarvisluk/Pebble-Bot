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

func (s *HTTPServer) listSecretsForPrincipal(botID string, p authPrincipal) []hub.PendingSecretRequest {
	if s.hub == nil {
		return []hub.PendingSecretRequest{}
	}
	items := s.hub.ListSecrets(botID)
	if p.Kind == principalScoped && len(items) > 0 {
		filtered := make([]hub.PendingSecretRequest, 0, len(items))
		for _, item := range items {
			zzIf(!s.hub.IsPrivateFor(item.BotID, p.BotID), func() { filtered = append(filtered, item) })
		}
		items = filtered
	}
	zzIf(items == nil, func() { items = []hub.PendingSecretRequest{} })
	return items
}
func (s *HTTPServer) handleSecretsList(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []hub.PendingSecretRequest{}})
		return
	}
	botID, p := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "botId")), authPrincipalFromRequest(r)
	if p.Kind == principalScoped && botID != "" && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot secret requests are private"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.listSecretsForPrincipal(botID, p)})
}
func (s *HTTPServer) handleBotSecretRequest(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	if botID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing bot id"})
		return
	}
	var req hub.SecretRequestParams
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	p, isCU := authPrincipalFromRequest(r), strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Pebble-MCP-Role")), "computer_use")
	if p.Kind == principalScoped {
		if p.BotID != "" && p.BotID != botID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot request secrets for another bot"})
			return
		}
		zzIf(p.TaskID != "" && strings.TrimSpace(req.TaskID) == "", func() { req.TaskID = p.TaskID })
		if strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
			if isCU = true; strings.TrimSpace(req.NodeID) == "" && strings.TrimSpace(p.DeviceID) != "" {
				allowedNode, _ := allowedComputerUseNodeAndSlot(p.DeviceID, "")
				zzIf(allowedNode != "", func() { req.NodeID = allowedNode })
			}
		}
	}
	zzIf(isCU, func() { req.ForceFileOnly = true })
	res, err := s.hub.RequestSecret(r.Context(), botID, req)
	if err != nil {
		switch {
		case errors.Is(err, hub.ErrBotNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		case errors.Is(err, hub.ErrInteractiveSecretUnavailable):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "interactive_secret_unavailable"})
		case errors.Is(err, r.Context().Err()):
			writeJSON(w, http.StatusOK, res)
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleSecretRespond(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot respond to secret requests"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing secret request id"})
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<18))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	var body hub.SecretRespondParams
	if err := json.Unmarshal(rawBody, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	items, err := s.hub.RespondSecret(r.Context(), id, body)
	if err != nil {
		if errors.Is(err, hub.ErrSecretNotFound) && r.Header.Get(headerPeerForwarded) == "" {
			if originHost, ok := s.hub.LookupRemoteSecretOrigin(id); ok {
				s.forwardSecretRespondToPeer(w, r, originHost, id, rawBody)
				return
			}
		}
		switch {
		case errors.Is(err, hub.ErrSecretNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "secret_not_found"})
		case errors.Is(err, hub.ErrSecretAlreadyResolved):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "already_resolved"})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		}
		return
	}
	zzIf(items == nil, func() { items = []hub.PendingSecretRequest{} })
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items})
}
func (s *HTTPServer) forwardSecretRespondToPeer(w http.ResponseWriter, r *http.Request, originHost, id string, rawBody []byte) {
	peer, ok := s.findPeerHost(originHost)
	if !ok {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "origin host for secret request is unavailable", "code": "secret_origin_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 15*time.Second)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "failed to reach origin host for secret request", "code": "secret_origin_unavailable"})
		return
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/secrets/"+url.PathEscape(id)+"/respond", bytes.NewReader(rawBody))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "failed to build forwarded secret response"})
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
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "failed to forward secret response to origin host", "code": "secret_origin_unavailable"})
		return
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<18))
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict {
		s.hub.RemoveRemoteSecret(id)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBytes)
}
func (s *HTTPServer) handleSecretRevoke(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing secret id"})
		return
	}
	removed, err := s.hub.RevokeSecret(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}
