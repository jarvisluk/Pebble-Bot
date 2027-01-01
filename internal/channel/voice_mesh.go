package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"sync"
	"time"
)

const (
	meshVectorLookupTimeout            = 8 * time.Second
	meshVectorUnsupportedCooldown      = 10 * time.Minute
	meshVoiceASRForwardTimeout         = 60 * time.Second
	meshVoiceASRFailoverAttemptTimeout = 15 * time.Second
	meshVoiceASRTestForwardTimeout     = 20 * time.Second
)

func (s *HTTPServer) voiceASRForwardTimeout() time.Duration {
	if s != nil && s.voiceASRForwardTimeoutOverride > 0 {
		return s.voiceASRForwardTimeoutOverride
	}
	return meshVoiceASRForwardTimeout
}

func (s *HTTPServer) voiceASRFailoverAttemptTimeout() time.Duration {
	if s != nil && s.voiceASRFailoverTimeoutOverride > 0 {
		return s.voiceASRFailoverTimeoutOverride
	}
	return meshVoiceASRFailoverAttemptTimeout
}

type memoryVectorsLookupRequest struct {
	Model             string                          `json:"model"`
	MemoryChunkHashes []string                        `json:"memoryChunkHashes,omitempty"`
	SessionKeys       []memory.SessionVectorLookupKey `json:"sessionKeys,omitempty"`
}

type memoryVectorsLookupResponse struct {
	Model          string                             `json:"model"`
	MemoryVectors  []memory.MemoryVectorLookupRecord  `json:"memoryVectors,omitempty"`
	SessionVectors []memory.SessionVectorLookupRecord `json:"sessionVectors,omitempty"`
}

// httpMeshVectorCache queries online Mesh peer hubs via /api/memory/vectors/lookup
// so all devices share precomputed memory and session embeddings without
// duplicating local compute or paid embedding API calls.
type httpMeshVectorCache struct {
	srv            *HTTPServer
	mu             sync.Mutex
	unsupportedTTL map[string]time.Time
}

func newHTTPMeshVectorCache(s *HTTPServer) *httpMeshVectorCache {
	return &httpMeshVectorCache{
		srv:            s,
		unsupportedTTL: make(map[string]time.Time),
	}
}

func (c *httpMeshVectorCache) isPeerUnsupported(peerID string) bool {
	key := strings.ToLower(strings.TrimSpace(peerID))
	c.mu.Lock()
	until, ok := c.unsupportedTTL[key]
	c.mu.Unlock()
	return ok && time.Now().Before(until)
}

func (c *httpMeshVectorCache) markPeerUnsupported(peerID string) {
	key := strings.ToLower(strings.TrimSpace(peerID))
	c.mu.Lock()
	c.unsupportedTTL[key] = time.Now().Add(meshVectorUnsupportedCooldown)
	c.mu.Unlock()
}

func (c *httpMeshVectorCache) onlineRemotePeers(ctx context.Context, model string) []config.SyncPeerConfig {
	if c == nil || c.srv == nil || c.srv.hub == nil {
		return nil
	}
	configured := c.srv.configuredPeerHosts()
	if len(configured) == 0 {
		return nil
	}
	byID := make(map[string]config.SyncPeerConfig, len(configured))
	for _, p := range configured {
		byID[strings.ToLower(strings.TrimSpace(p.ID))] = p
	}
	// Prefer peers ranked by embedding/compute routing first, then any remaining configured online peers.
	var ordered []config.SyncPeerConfig
	seen := make(map[string]struct{}, len(configured))
	for _, cand := range c.srv.hub.MeshEmbedCandidates(ctx, model) {
		if cand.IsLocal {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(cand.PeerID))
		if p, ok := byID[key]; ok {
			if _, dup := seen[key]; !dup && !c.isPeerUnsupported(key) {
				seen[key] = struct{}{}
				ordered = append(ordered, p)
			}
		}
	}
	for _, p := range configured {
		key := strings.ToLower(strings.TrimSpace(p.ID))
		if _, dup := seen[key]; dup || c.isPeerUnsupported(key) {
			continue
		}
		if strings.EqualFold(key, strings.TrimSpace(c.srv.selfHostID())) {
			continue
		}
		seen[key] = struct{}{}
		ordered = append(ordered, p)
	}
	return ordered
}

func (c *httpMeshVectorCache) callPeerLookup(ctx context.Context, peer config.SyncPeerConfig, reqBody memoryVectorsLookupRequest) (*memoryVectorsLookupResponse, error) {
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, meshVectorLookupTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := c.srv.dialPeerHTTP(callCtx, peer, meshVectorLookupTimeout)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(base, "/")+"/api/memory/vectors/lookup", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		c.markPeerUnsupported(peer.ID)
		return nil, fmt.Errorf("peer %s does not support vector cache lookup (HTTP %d)", peer.ID, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("peer %s vector lookup HTTP %d", peer.ID, resp.StatusCode)
	}
	var out memoryVectorsLookupResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *httpMeshVectorCache) LookupMemoryVectors(ctx context.Context, model string, chunkHashes []string) (map[string][]float32, error) {
	if len(chunkHashes) == 0 {
		return nil, nil
	}
	peers := c.onlineRemotePeers(ctx, model)
	if len(peers) == 0 {
		return nil, nil
	}
	out := make(map[string][]float32, len(chunkHashes))
	missing := append([]string(nil), chunkHashes...)
	for _, peer := range peers {
		if len(missing) == 0 || ctx.Err() != nil {
			break
		}
		resp, err := c.callPeerLookup(ctx, peer, memoryVectorsLookupRequest{
			Model:             model,
			MemoryChunkHashes: missing,
		})
		if err != nil || resp == nil {
			continue
		}
		for _, rec := range resp.MemoryVectors {
			if vec := memory.DecodeVectorBase64(rec.VecB64); len(vec) > 0 {
				out[rec.SHA256] = vec
			}
		}
		nextMissing := missing[:0]
		for _, h := range missing {
			if _, found := out[h]; !found {
				nextMissing = append(nextMissing, h)
			}
		}
		missing = nextMissing
	}
	return out, nil
}

func (c *httpMeshVectorCache) LookupSessionVectors(ctx context.Context, model string, keys []memory.SessionVectorLookupKey) (map[string][]float32, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	peers := c.onlineRemotePeers(ctx, model)
	if len(peers) == 0 {
		return nil, nil
	}
	out := make(map[string][]float32, len(keys))
	missing := append([]memory.SessionVectorLookupKey(nil), keys...)
	for _, peer := range peers {
		if len(missing) == 0 || ctx.Err() != nil {
			break
		}
		resp, err := c.callPeerLookup(ctx, peer, memoryVectorsLookupRequest{
			Model:       model,
			SessionKeys: missing,
		})
		if err != nil || resp == nil {
			continue
		}
		for _, rec := range resp.SessionVectors {
			if vec := memory.DecodeVectorBase64(rec.VecB64); len(vec) > 0 {
				out[rec.MsgUID] = vec
			}
		}
		nextMissing := missing[:0]
		for _, k := range missing {
			if _, found := out[k.MsgUID]; !found {
				nextMissing = append(nextMissing, k)
			}
		}
		missing = nextMissing
	}
	return out, nil
}

func (s *HTTPServer) handleMemoryVectorsLookup(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Memory() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "memory store unavailable"})
		return
	}
	var req memoryVectorsLookupRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	req.Model = strings.TrimSpace(req.Model)
	if req.Model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "model is required"})
		return
	}
	memVecs, err := s.hub.Memory().LookupLocalMemoryVectorsByHash(r.Context(), req.Model, req.MemoryChunkHashes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	sessVecs, err := s.hub.Memory().LookupLocalSessionVectors(r.Context(), req.Model, req.SessionKeys)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, memoryVectorsLookupResponse{
		Model:          req.Model,
		MemoryVectors:  memVecs,
		SessionVectors: sessVecs,
	})
}

func writeLocalASRErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, hub.ErrLocalASRBusy):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "local_asr_busy"})
	case errors.Is(err, hub.ErrLocalASRUnknown), errors.Is(err, hub.ErrLocalASRUnsupported), errors.Is(err, hub.ErrLocalASRNotReady):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "local_asr_invalid"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

func (s *HTTPServer) handleVoiceLocalASRStatus(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	writeJSON(w, http.StatusOK, s.hub.LocalASRStatus())
}

func (s *HTTPServer) handleVoiceLocalASRInstall(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var body struct {
		ModelID   string `json:"modelId,omitempty"`
		MirrorURL string `json:"mirrorUrl,omitempty"`
		Activate  *bool  `json:"activate,omitempty"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !strings.Contains(err.Error(), "EOF") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if err := validateLocalEmbedMirrorURL(body.MirrorURL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	activate := true
	if body.Activate != nil {
		activate = *body.Activate
	}
	st, err := s.hub.StartLocalASRInstall(body.ModelID, strings.TrimSpace(body.MirrorURL), activate)
	if err != nil {
		writeLocalASRErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, st)
}

func (s *HTTPServer) handleVoiceLocalASRCancel(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	cancelled := s.hub.CancelLocalASRInstall()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled": cancelled, "status": s.hub.LocalASRStatus()})
}

func (s *HTTPServer) handleVoiceLocalASRUninstall(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var body struct {
		ModelID       string `json:"modelId,omitempty"`
		RemoveRuntime bool   `json:"removeRuntime,omitempty"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !strings.Contains(err.Error(), "EOF") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	st, err := s.hub.UninstallLocalASR(body.ModelID, body.RemoveRuntime)
	if err != nil {
		writeLocalASRErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *HTTPServer) handleVoiceLocalASRStop(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	stopped := s.hub.StopLocalASRServer()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped, "status": s.hub.LocalASRStatus()})
}

func (s *HTTPServer) forwardVoiceTranscribeToPeer(ctx context.Context, peerID string, req hub.VoiceTranscribeRequest, attemptTimeout time.Duration) (*hub.VoiceTranscribeResult, error) {
	peer, ok := s.findPeerHost(normalizePeerTargetID(peerID))
	if !ok {
		return nil, fmt.Errorf("%w: peer %q offline", hub.ErrVoiceASRHostOffline, peerID)
	}
	if attemptTimeout <= 0 {
		attemptTimeout = s.voiceASRForwardTimeout()
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	filename := strings.TrimSpace(req.Filename)
	if filename == "" {
		filename = "audio.wav"
	}
	ct := strings.TrimSpace(req.ContentType)
	if ct == "" {
		ct = "audio/wav"
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, strings.NewReplacer("\"", "_", "\r", "", "\n", "").Replace(filename)))
	h.Set("Content-Type", ct)
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(req.Audio); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Language) != "" {
		_ = mw.WriteField("language", req.Language)
	}
	if strings.TrimSpace(req.Prompt) != "" {
		_ = mw.WriteField("prompt", req.Prompt)
	}
	if len(req.Hotwords) > 0 {
		_ = mw.WriteField("hotwords", strings.Join(req.Hotwords, "\n"))
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	callCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, attemptTimeout)
	if err != nil {
		s.evictPeerHTTP(peer)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			return nil, fmt.Errorf("%w: peer %q dial timed out", hub.ErrVoiceASRTimeout, peerID)
		}
		return nil, fmt.Errorf("%w: %v", hub.ErrVoiceASRHostOffline, err)
	}
	defer cleanup()
	upReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(base, "/")+"/api/voice/transcribe", &body)
	if err != nil {
		return nil, err
	}
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		upReq.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(upReq)
	if err != nil {
		s.evictPeerHTTP(peer)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			return nil, fmt.Errorf("%w: peer %q timed out", hub.ErrVoiceASRTimeout, peerID)
		}
		return nil, fmt.Errorf("%w: %v", hub.ErrVoiceASRHostOffline, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errBody struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &errBody)
		if errBody.Code == "voice_asr_timeout" || resp.StatusCode == http.StatusGatewayTimeout {
			return nil, fmt.Errorf("%w: %s", hub.ErrVoiceASRTimeout, errBody.Error)
		}
		if errBody.Code == "voice_asr_host_offline" || resp.StatusCode == http.StatusServiceUnavailable {
			return nil, fmt.Errorf("%w: %s", hub.ErrVoiceASRHostOffline, errBody.Error)
		}
		return nil, fmt.Errorf("peer %s ASR HTTP %d: %s", peerID, resp.StatusCode, strings.TrimSpace(errBody.Error))
	}
	var out hub.VoiceTranscribeResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	out.RoutePeerID = cmp.Or(strings.TrimSpace(out.RoutePeerID), peerID)
	out.RoutePeerName = cmp.Or(strings.TrimSpace(out.RoutePeerName), strings.TrimSpace(peer.Label), peerID)
	out.RouteIsLocal = false
	return &out, nil
}

func sanitizeVoiceASRPatchForPeerForward(patch *hub.VoiceASRConfigPatch) *hub.VoiceASRConfigPatch {
	if patch == nil {
		return nil
	}
	cp := *patch
	// Non-owner nodes never hold the owner's loopback BaseURL and submit baseUrl=""
	// from UI forms. Strip an empty BaseURL before forwarding so the owner node
	// preserves its own loopback BaseURL while applying any model/apiKey overrides.
	if cp.BaseURL != nil && strings.TrimSpace(*cp.BaseURL) == "" {
		cp.BaseURL = nil
	}
	return &cp
}

func (s *HTTPServer) forwardVoiceASRTestToPeer(ctx context.Context, peerID string, patch *hub.VoiceASRConfigPatch) (*hub.VoiceASRTestResult, error) {
	peer, ok := s.findPeerHost(normalizePeerTargetID(peerID))
	if !ok {
		return nil, fmt.Errorf("%w: peer %q offline", hub.ErrVoiceASRHostOffline, peerID)
	}
	payload := []byte("{}")
	if patch != nil {
		var err error
		payload, err = json.Marshal(patch)
		if err != nil {
			return nil, err
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, meshVoiceASRTestForwardTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, meshVoiceASRTestForwardTimeout)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", hub.ErrVoiceASRHostOffline, err)
	}
	defer cleanup()
	upReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(base, "/")+"/api/settings/voice-asr/test", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		upReq.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(upReq)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", hub.ErrVoiceASRHostOffline, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var out hub.VoiceASRTestResult
	if err := json.Unmarshal(raw, &out); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("peer %s ASR test HTTP %d", peerID, resp.StatusCode)
		}
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if strings.TrimSpace(out.Error) == "" {
			out.Error = fmt.Sprintf("peer %s ASR test HTTP %d", peerID, resp.StatusCode)
		}
		out.OK = false
	}
	return &out, nil
}

// transcribeVoiceDistributed executes ASR locally or forwards via Mesh to the
// strongest eligible host / loopback owner host with automatic candidate failover
// on offline, unreachable, or timed-out hosts.
func (s *HTTPServer) transcribeVoiceDistributed(ctx context.Context, r *http.Request, req hub.VoiceTranscribeRequest) (*hub.VoiceTranscribeResult, error) {
	if isPeerForwardedRequest(r) {
		return s.hub.TranscribeVoice(ctx, req)
	}
	_, cands, needsMesh := s.hub.ResolveVoiceASRCandidates(ctx)
	if !needsMesh {
		res, err := s.hub.TranscribeVoice(ctx, req)
		if err == nil {
			return res, nil
		}
		if ctx.Err() == nil && (errors.Is(err, hub.ErrVoiceASRHostOffline) || errors.Is(err, hub.ErrVoiceASRTimeout)) {
			backups := s.hub.ResolveVoiceASRBackupCandidates(ctx)
			for idx, cand := range backups {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				attemptTO := s.voiceASRForwardTimeout()
				if idx < len(backups)-1 {
					attemptTO = s.voiceASRFailoverAttemptTimeout()
				}
				if bRes, bErr := s.forwardVoiceTranscribeToPeer(ctx, cand.PeerID, req, attemptTO); bErr == nil {
					bRes.FallbackUsed = true
					return bRes, nil
				}
			}
		}
		return nil, err
	}
	if len(cands) == 0 {
		return nil, hub.ErrVoiceASRHostOffline
	}
	var lastErr error
	for idx, cand := range cands {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var (
			res *hub.VoiceTranscribeResult
			err error
		)
		attemptTO := s.voiceASRForwardTimeout()
		if idx < len(cands)-1 {
			attemptTO = s.voiceASRFailoverAttemptTimeout()
		}
		if cand.IsLocal {
			runCtx := ctx
			var cancel context.CancelFunc
			if idx < len(cands)-1 {
				runCtx, cancel = context.WithTimeout(ctx, attemptTO)
			}
			res, err = s.hub.TranscribeVoice(runCtx, req)
			if cancel != nil {
				cancel()
			}
		} else {
			res, err = s.forwardVoiceTranscribeToPeer(ctx, cand.PeerID, req, attemptTO)
		}
		if err == nil {
			if idx > 0 {
				res.FallbackUsed = true
			}
			if res.RoutePeerName == "" {
				res.RoutePeerName = cand.DisplayName()
			}
			if res.RoutePeerID == "" {
				res.RoutePeerID = cand.PeerID
			}
			return res, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, hub.ErrVoiceASRHostOffline
}

func firstNonLocalCandidate(cands []execplane.PeerCapability) (execplane.PeerCapability, bool) {
	for _, c := range cands {
		if !c.IsLocal {
			return c, true
		}
	}
	return execplane.PeerCapability{}, false
}
