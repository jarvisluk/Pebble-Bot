package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/vault"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const secretPeerListTimeout = 2500 * time.Millisecond

func (s *HTTPServer) listLocalSecretsForPrincipal(botID string, p authPrincipal) []hub.PendingSecretRequest {
	if s.hub == nil {
		return []hub.PendingSecretRequest{}
	}
	items := s.hub.SnapshotActiveLocalSecrets()
	if len(items) == 0 {
		return []hub.PendingSecretRequest{}
	}
	filtered := make([]hub.PendingSecretRequest, 0, len(items))
	for _, item := range items {
		if botID != "" && item.BotID != botID {
			continue
		}
		if p.Kind == principalScoped && s.hub.IsPrivateFor(item.BotID, p.BotID) {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func (s *HTTPServer) refreshRemoteSecretsFromPeers(ctx context.Context) {
	if s == nil || s.hub == nil {
		return
	}
	_, peers, peerURL, peerToken := s.hub.ClusterSyncSnapshot()
	selfHost := strings.TrimSpace(s.hub.HostID())
	targets := make([]config.SyncPeerConfig, 0, len(peers)+1)
	for _, p := range peers {
		u := strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if u == "" {
			continue
		}
		id := strings.TrimSpace(p.ID)
		zzIf(id == "", func() { id = strings.TrimSpace(p.Label) })
		if id == "" {
			id = u
		}
		if selfHost != "" && strings.EqualFold(id, selfHost) {
			continue
		}
		p.ID, p.URL = id, u
		targets = append(targets, p)
	}
	if len(targets) == 0 && strings.TrimSpace(peerURL) != "" {
		u := strings.TrimRight(strings.TrimSpace(peerURL), "/")
		targets = append(targets, config.SyncPeerConfig{ID: "peer", Label: "Peer Host", URL: u, Token: peerToken, Priority: 20})
	}
	if len(targets) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, peer := range targets {
		wg.Add(1)
		go func(peer config.SyncPeerConfig) {
			defer wg.Done()
			pCtx, cancel := context.WithTimeout(ctx, secretPeerListTimeout)
			defer cancel()
			cli, base, tok, cleanup, err := s.dialPeerHTTP(pCtx, peer, secretPeerListTimeout)
			if err != nil {
				return
			}
			defer cleanup()
			req, err := http.NewRequestWithContext(pCtx, http.MethodGet, base+"/api/secrets?localOnly=1", nil)
			if err != nil {
				return
			}
			req.Header.Set(headerPeerForwarded, "1")
			if tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			if v := strings.TrimSpace(protocol.AppVersion); v != "" {
				req.Header.Set(protocol.HeaderVersion, v)
			}
			resp, err := cli.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			var out struct {
				Items []hub.PendingSecretRequest `json:"items"`
			}
			if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<18)).Decode(&out); err != nil {
				return
			}
			s.hub.ApplyRemoteSecrets(peer.ID, out.Items)
		}(peer)
	}
	wg.Wait()
}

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
	localOnly := queryParamFast(r.URL.RawQuery, "localOnly") == "1" || r.Header.Get(headerPeerForwarded) != ""
	if localOnly {
		writeJSON(w, http.StatusOK, map[string]any{"items": s.listLocalSecretsForPrincipal(botID, p)})
		return
	}
	s.refreshRemoteSecretsFromPeers(r.Context())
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
			isCU = true
			nodeID, ok := s.enforceComputerUseDeviceNodeID(p, req.NodeID)
			if !ok {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use worker cannot request secrets for a different device"})
				return
			}
			req.NodeID = nodeID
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
			originHost, ok := s.hub.LookupRemoteSecretOrigin(id)
			if !ok {
				if hint := strings.TrimSpace(body.OriginHost); hint != "" && !strings.EqualFold(hint, strings.TrimSpace(s.hub.HostID())) {
					originHost, ok = hint, true
				}
			}
			if !ok {
				s.refreshRemoteSecretsFromPeers(r.Context())
				originHost, ok = s.hub.LookupRemoteSecretOrigin(id)
			}
			if ok {
				s.forwardSecretRespondToPeer(w, r, originHost, id, rawBody)
				return
			}
		}
		var dupErr *hub.VaultDuplicateDetectedError
		switch {
		case errors.As(err, &dupErr):
			cands := dupErr.Candidates
			if cands == nil {
				cands = []vault.PreWriteCandidate{}
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"code":              "vault_duplicate_detected",
				"error":             dupErr.Error(),
				"matchStatus":       dupErr.MatchStatus,
				"recommendedAction": dupErr.RecommendedAction,
				"candidates":        cands,
			})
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
	if removed == 0 && !isPeerForwardedRequest(r) {
		var targets []string
		if originHost, ok := s.hub.LookupRemoteSecretOrigin(id); ok {
			targets = []string{originHost}
		} else {
			for _, p := range s.configuredPeerHosts() {
				if p.ID != "" {
					targets = append(targets, p.ID)
				}
			}
		}
		if len(targets) > 0 {
			var wg sync.WaitGroup
			var mu sync.Mutex
			for _, hostID := range targets {
				peer, ok := s.findPeerHost(hostID)
				if !ok {
					continue
				}
				wg.Add(1)
				go func(hostID string) {
					defer wg.Done()
					fctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
					defer cancel()
					cli, base, tok, cleanup, derr := s.dialPeerHTTP(fctx, peer, 5*time.Second)
					if derr != nil {
						log.Printf("[secrets] revoke forward dial failed id=%s target=%s: %v", id, peer.ID, derr)
						return
					}
					defer cleanup()
					req, rerr := http.NewRequestWithContext(fctx, http.MethodDelete, base+"/api/secrets/"+url.PathEscape(id), nil)
					if rerr != nil {
						log.Printf("[secrets] revoke forward build failed id=%s target=%s: %v", id, peer.ID, rerr)
						return
					}
					req.Header.Set(headerPeerForwarded, "1")
					if tok != "" {
						req.Header.Set("Authorization", "Bearer "+tok)
					}
					resp, serr := cli.Do(req)
					if serr != nil {
						log.Printf("[secrets] revoke forward failed id=%s target=%s: %v", id, peer.ID, serr)
						return
					}
					raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<14))
					_ = resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						var parsed struct {
							Removed int `json:"removed"`
						}
						if json.Unmarshal(raw, &parsed) == nil && parsed.Removed > 0 {
							mu.Lock()
							removed += parsed.Removed
							mu.Unlock()
						}
					} else {
						log.Printf("[secrets] revoke forward rejected id=%s target=%s status=%d", id, peer.ID, resp.StatusCode)
					}
				}(hostID)
			}
			wg.Wait()
		}
		if removed > 0 {
			s.hub.RemoveRemoteSecret(id)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}
