package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultPresencePeerSyncDebounce = 40 * time.Millisecond
	presencePeerPushTimeout         = 2 * time.Second
)

type presencePutRequest struct {
	ClientID    string `json:"clientId"`
	DeviceID    string `json:"deviceId,omitempty"`
	Platform    string `json:"platform,omitempty"`
	ActiveBotID string `json:"activeBotId,omitempty"`
	Focused     bool   `json:"focused"`
}

type peerPresenceSyncPayload struct {
	OriginHost string               `json:"originHost"`
	Presences  []hub.ClientPresence `json:"presences"`
}

func (s *HTTPServer) handlePresencePut(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var req presencePutRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	clientID := strings.TrimSpace(req.ClientID)
	if clientID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "clientId is required"})
		return
	}
	s.hub.UpdateLocalPresence(hub.ClientPresence{
		ClientID:    clientID,
		DeviceID:    strings.TrimSpace(req.DeviceID),
		Platform:    strings.TrimSpace(req.Platform),
		ActiveBotID: strings.TrimSpace(req.ActiveBotID),
		Focused:     req.Focused,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *HTTPServer) handleSyncPeerPresencePost(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var payload peerPresenceSyncPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid presence sync json"})
		return
	}
	origin := strings.TrimSpace(payload.OriginHost)
	if origin == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "originHost is required"})
		return
	}
	if !strings.EqualFold(origin, s.selfHostID()) {
		s.hub.ApplyRemotePresence(origin, payload.Presences)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *HTTPServer) presencePeerSyncDebounce() time.Duration {
	if s != nil && s.presenceSyncDebounceOverride > 0 {
		return s.presenceSyncDebounceOverride
	}
	return defaultPresencePeerSyncDebounce
}

func (s *HTTPServer) schedulePresencePeerSync(originHost string, snapshot []hub.ClientPresence) {
	if s == nil || s.hub == nil {
		return
	}
	if enabled, _ := s.hub.SyncAutoConfig(); !enabled || len(s.configuredPeerHosts()) == 0 {
		return
	}
	if s.serverBaseContext().Err() != nil {
		return
	}
	cp := append([]hub.ClientPresence(nil), snapshot...)
	s.presenceSyncMu.Lock()
	s.presenceSyncOrigin = originHost
	s.presenceSyncSnap = cp
	if s.presenceSyncTimer == nil {
		delay := s.presencePeerSyncDebounce()
		s.presenceSyncTimer = time.AfterFunc(delay, s.flushPresencePeerSync)
	}
	s.presenceSyncMu.Unlock()
}

func (s *HTTPServer) stopPresencePeerSync() {
	if s == nil {
		return
	}
	s.presenceSyncMu.Lock()
	if s.presenceSyncTimer != nil {
		s.presenceSyncTimer.Stop()
		s.presenceSyncTimer = nil
	}
	s.presenceSyncSnap = nil
	s.presenceSyncMu.Unlock()
}

func (s *HTTPServer) flushPresencePeerSync() {
	if s == nil || s.hub == nil {
		return
	}
	s.presenceSyncMu.Lock()
	s.presenceSyncTimer = nil
	origin := s.presenceSyncOrigin
	snap := s.presenceSyncSnap
	s.presenceSyncSnap = nil
	s.presenceSyncMu.Unlock()

	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return
	}
	if origin == "" {
		origin = s.selfHostID()
	}
	if snap == nil {
		snap = []hub.ClientPresence{}
	}
	body, err := json.Marshal(peerPresenceSyncPayload{
		OriginHost: origin,
		Presences:  snap,
	})
	if err != nil {
		return
	}
	for _, p := range peers {
		if isMesh, connected := s.liveSyncMeshPeerState(p); isMesh && !connected {
			continue
		}
		peer := p
		s.bgWG.Add(1)
		go func() {
			defer s.bgWG.Done()
			s.deliverPresenceToPeer(ctx, peer, body)
		}()
	}
}

func (s *HTTPServer) deliverPresenceToPeer(parentCtx context.Context, peer config.SyncPeerConfig, body []byte) {
	pctx, cancel := context.WithTimeout(parentCtx, presencePeerPushTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, presencePeerPushTimeout)
	if err != nil {
		return
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(pctx, http.MethodPost, base+"/api/sync/peer/presence", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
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
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
}

func (s *HTTPServer) trackSSEClientPresence(clientID string) func() {
	clientID = strings.TrimSpace(clientID)
	if s == nil || clientID == "" {
		return func() {}
	}
	s.sseClientPresenceMu.Lock()
	if s.sseClientPresenceCounts == nil {
		s.sseClientPresenceCounts = make(map[string]int, 8)
	}
	s.sseClientPresenceCounts[clientID]++
	s.sseClientPresenceMu.Unlock()
	return func() {
		s.sseClientPresenceMu.Lock()
		rem := s.sseClientPresenceCounts[clientID] - 1
		if rem <= 0 {
			delete(s.sseClientPresenceCounts, clientID)
		} else {
			s.sseClientPresenceCounts[clientID] = rem
		}
		s.sseClientPresenceMu.Unlock()
		if rem <= 0 && s.hub != nil {
			s.hub.RemoveLocalPresence(clientID)
		}
	}
}
