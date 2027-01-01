package channel

import (
	"bot-hub/internal/hub"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

func (s *HTTPServer) handleBotCardCreate(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	p := authPrincipalFromRequest(r)
	isComputerUse := strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Pebble-MCP-Role")), "computer_use")
	if p.Kind == principalScoped {
		if strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
			isComputerUse = true
		}
		if p.BotID != "" && p.BotID != botID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot create cards for another bot"})
			return
		}
	}
	var req hub.ChatCardCreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p.Kind == principalScoped && strings.TrimSpace(p.TaskID) != "" {
		req.TaskID = strings.TrimSpace(p.TaskID)
		kind := strings.ToLower(strings.TrimSpace(req.Kind))
		if len(req.Settings) > 0 || kind == "settings" || kind == "info" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "sub-bots can only send interactive confirm/choice cards"})
			return
		}
		for _, act := range req.Actions {
			ak := strings.ToLower(strings.TrimSpace(act.Kind))
			if ak == "memory_revert_global" || ak == "memory_demote_to_project" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "sub-bots cannot create memory mutation cards"})
				return
			}
		}
		for _, item := range req.Items {
			for _, act := range item.Actions {
				ak := strings.ToLower(strings.TrimSpace(act.Kind))
				if ak == "memory_revert_global" || ak == "memory_demote_to_project" {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "sub-bots cannot create memory mutation cards"})
					return
				}
			}
		}
	}
	if isComputerUse {
		if len(req.Settings) > 0 || strings.EqualFold(strings.TrimSpace(req.Kind), "settings") {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use workers cannot create settings cards"})
			return
		}
		for _, act := range req.Actions {
			ak := strings.ToLower(strings.TrimSpace(act.Kind))
			if ak != "" && ak != "confirm" && ak != "dismiss" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use workers can only send confirm/choice cards"})
				return
			}
		}
		for _, item := range req.Items {
			for _, act := range item.Actions {
				ak := strings.ToLower(strings.TrimSpace(act.Kind))
				if ak != "" && ak != "confirm" && ak != "dismiss" {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use workers can only send confirm/choice cards"})
					return
				}
			}
		}
	}
	msg, err := s.hub.CreateChatCard(botID, req)
	if err != nil {
		status := http.StatusBadRequest
		zzIf(errors.Is(err, hub.ErrBotNotFound), func() { status = http.StatusNotFound })
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg, "card": msg.Card})
}
func (s *HTTPServer) handleCardRespond(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped || p.IsChief {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot tokens cannot respond to interactive cards"})
		return
	}
	cardID := r.PathValue("id")
	var req hub.ChatCardRespondRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if taskID, actionKind, ok := s.hub.LookupCardTaskActionTarget(cardID, req.ActionID); ok {
		endpointPath := "/api/cards/" + url.PathEscape(cardID) + "/respond"
		if s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, http.MethodPost, endpointPath, req, remoteTaskForwardOptions{
			idempotent:                 actionKind == "task_keep_waiting" || actionKind == "task_cancel",
			idempotencyKey:             requestIdempotencyKey(r),
			fallbackLocalOnUnavailable: actionKind == "task_cancel" || actionKind == "task_resume",
			fallbackLocalOn404:         true,
			onSuccess: func(_ int, raw []byte) {
				var resp hub.ChatCardRespondResult
				if json.Unmarshal(raw, &resp) == nil && resp.Message.Card != nil {
					s.hub.ApplyForwardedCardResolution(resp.Message)
				}
			},
		}) {
			return
		}
	}
	if botID, ok := s.hub.MessageBotID(cardID); ok {
		endpointPath := "/api/cards/" + url.PathEscape(cardID) + "/respond"
		if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, endpointPath, req) {
			return
		}
		if s.tryForwardWarmBotRequest(w, r, botID, http.MethodPost, endpointPath, req, "", true, true) {
			return
		}
	}
	res, err := s.hub.RespondChatCard(r.Context(), cardID, req)
	if err != nil {
		status := http.StatusBadRequest
		code := ""
		switch {
		case errors.Is(err, hub.ErrCardNotFound):
			status = http.StatusNotFound
		case errors.Is(err, hub.ErrCardAlreadyResolved):
			status = http.StatusConflict
		case errors.Is(err, hub.ErrBotNotFound):
			status = http.StatusNotFound
		case errors.Is(err, hub.ErrVaultProposalExpired):
			status = http.StatusGone
			code = "vault_proposal_expired"
		case errors.Is(err, hub.ErrVaultSystemManagedProtected):
			status = http.StatusForbidden
			code = "vault_system_managed_protected"
		}
		payload := map[string]any{"error": err.Error()}
		if code != "" {
			payload["code"] = code
		}
		writeJSON(w, status, payload)
		return
	}
	if res != nil && res.MutatedMemory {
		s.invalidateManifestAndTriggerFileSync()
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleMessageNextStep(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot select next-step options"})
		return
	}
	msgID := r.PathValue("id")
	var req struct {
		OptionID string `json:"optionId"`
		Source   string `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if botID, ok := s.hub.MessageBotID(msgID); ok {
		endpointPath := "/api/messages/" + url.PathEscape(msgID) + "/next-step"
		if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, endpointPath, req) {
			return
		}
		if s.tryForwardWarmBotRequest(w, r, botID, http.MethodPost, endpointPath, req, "", true, true) {
			return
		}
	}
	updated, woke, err := s.hub.SelectNextStep(r.Context(), msgID, req.OptionID, req.Source)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, hub.ErrNextStepNotFound), errors.Is(err, hub.ErrBotNotFound):
			status = http.StatusNotFound
		case errors.Is(err, hub.ErrNextStepAlreadySelected):
			status = http.StatusConflict
		case errors.Is(err, hub.ErrNextStepInvalidOption):
			status = http.StatusBadRequest
		case errors.Is(err, hub.ErrHubDraining), errors.Is(err, hub.ErrHubClosed):
			status = http.StatusServiceUnavailable
		default:
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": updated, "wokeBot": woke})
}
