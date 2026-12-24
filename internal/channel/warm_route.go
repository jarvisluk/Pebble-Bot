package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	headerWarmRoutedHost      = "X-Pebble-Routed-Host"
	warmRouteAsyncTimeout     = 5 * time.Second
	warmRouteControlTimeout   = 4 * time.Second
	warmRouteAttachTimeout    = 60 * time.Second
	warmRouteAttachMaxAttempt = 3
	warmRouteSyncDialTimeout  = 10 * time.Minute
	warmRouteMaxRespBodyBytes = 8 << 20
)

func shouldRouteBotMessageToWarmHost(req messageReq) bool {
	if strings.TrimSpace(req.FromBotID) != "" {
		return false
	}
	trimmed := strings.TrimSpace(req.Message)
	if strings.HasPrefix(trimmed, "/") {
		lower := strings.ToLower(trimmed)
		return lower == "/compact" || strings.HasPrefix(lower, "/compact ")
	}
	return true
}

func (s *HTTPServer) isPeerKnownOffline(hostID string) bool {
	if s == nil {
		return false
	}
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return true
	}
	s.fleetObsMu.Lock()
	obs, hasObs := s.fleetPeerObs[peer.ID]
	s.fleetObsMu.Unlock()
	if hasObs && !obs.Online {
		return true
	}
	return false
}

func (s *HTTPServer) forwardAttachmentsToPeer(ctx context.Context, peer config.SyncPeerConfig, botID string, mediaIDs []string) ([]string, error) {
	if len(mediaIDs) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(mediaIDs))
	for _, rawID := range mediaIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		filename, filePath, ok := s.hub.ReadInboundAttachmentForForward(botID, id)
		if !ok {
			return nil, fmt.Errorf("local attachment %q unavailable for forwarding", id)
		}
		var (
			remoteID string
			lastErr  error
		)
		for attempt := 0; attempt < warmRouteAttachMaxAttempt; attempt++ {
			if attempt > 0 {
				backoff := time.Duration(400<<uint(attempt-1)) * time.Millisecond
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(backoff):
				}
			}
			upCtx, cancel := context.WithTimeout(ctx, warmRouteAttachTimeout)
			cli, base, tok, cleanup, err := s.dialPeerHTTP(upCtx, peer, warmRouteAttachTimeout)
			if err != nil {
				cancel()
				lastErr = err
				continue
			}
			endpoint := base + "/api/bots/" + url.PathEscape(botID) + "/attachments"
			f, err := os.Open(filePath)
			if err != nil {
				cleanup()
				cancel()
				return nil, err
			}
			pr, pw := io.Pipe()
			mw := multipart.NewWriter(pw)
			go func() {
				defer f.Close()
				part, perr := mw.CreateFormFile("file", filepath.Base(filename))
				if perr != nil {
					_ = pw.CloseWithError(perr)
					return
				}
				if _, cerr := io.Copy(part, f); cerr != nil {
					_ = pw.CloseWithError(cerr)
					return
				}
				_ = pw.CloseWithError(mw.Close())
			}()
			httpReq, err := http.NewRequestWithContext(upCtx, http.MethodPost, endpoint, pr)
			if err != nil {
				_ = pr.Close()
				cleanup()
				cancel()
				return nil, err
			}
			httpReq.Header.Set("Content-Type", mw.FormDataContentType())
			httpReq.Header.Set(headerPeerForwarded, "1")
			if tok != "" {
				httpReq.Header.Set("Authorization", "Bearer "+tok)
			}
			resp, err := cli.Do(httpReq)
			if err != nil {
				_ = pr.Close()
				cleanup()
				cancel()
				lastErr = err
				continue
			}
			raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			cleanup()
			cancel()
			if rerr != nil {
				lastErr = rerr
				continue
			}
			if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
				lastErr = fmt.Errorf("peer attachment upload status %d", resp.StatusCode)
				continue
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, fmt.Errorf("peer attachment upload status %d", resp.StatusCode)
			}
			var uploaded hub.InboundAttachment
			if err := json.Unmarshal(raw, &uploaded); err != nil {
				return nil, err
			}
			if strings.TrimSpace(uploaded.Media.ID) == "" {
				return nil, fmt.Errorf("peer attachment upload returned empty media id")
			}
			remoteID = strings.TrimSpace(uploaded.Media.ID)
			lastErr = nil
			break
		}
		if lastErr != nil {
			return nil, lastErr
		}
		out = append(out, remoteID)
	}
	return out, nil
}

func (s *HTTPServer) forwardBotMessageToPeer(w http.ResponseWriter, r *http.Request, botID string, req messageReq, peer config.SyncPeerConfig, route hub.WarmCacheRoute, reason string) bool {
	fwdReq := req
	fwdReq.TargetHostID = ""
	if len(req.MediaIDs) > 0 {
		remoteIDs, err := s.forwardAttachmentsToPeer(r.Context(), peer, botID, req.MediaIDs)
		if err != nil {
			log.Printf("[warm-route] attachment forward failed for bot=%s target=%s: %v", botID, peer.ID, err)
			return false
		}
		fwdReq.MediaIDs = remoteIDs
	}

	var (
		callCtx context.Context
		cancel  context.CancelFunc
		timeout time.Duration
	)
	if fwdReq.Async {
		timeout = warmRouteAsyncTimeout
		callCtx, cancel = context.WithTimeout(r.Context(), timeout)
	} else {
		timeout = warmRouteSyncDialTimeout
		callCtx, cancel = context.WithCancel(r.Context())
	}
	defer cancel()

	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, timeout)
	if err != nil {
		log.Printf("[warm-route] dial failed for bot=%s target=%s reason=%s: %v", botID, peer.ID, reason, err)
		return false
	}
	defer cleanup()

	bodyBytes, err := json.Marshal(fwdReq)
	if err != nil {
		return false
	}
	endpoint := base + "/api/bots/" + url.PathEscape(botID) + "/message"
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return false
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := cli.Do(httpReq)
	if err != nil {
		log.Printf("[warm-route] forward failed for bot=%s target=%s reason=%s: %v", botID, peer.ID, reason, err)
		return false
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, warmRouteMaxRespBodyBytes))
	_ = resp.Body.Close()
	if rerr != nil {
		log.Printf("[warm-route] read response failed for bot=%s target=%s: %v", botID, peer.ID, rerr)
		return false
	}

	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound || isUpstreamAuthStatus(resp.StatusCode) {
		log.Printf("[warm-route] target rejected bot=%s target=%s status=%d", botID, peer.ID, resp.StatusCode)
		return false
	}

	log.Printf("[warm-route] routed bot=%s -> %s (reason=%s idle=%ds warmTtl=%ds stickyTtl=%ds status=%d)", botID, peer.ID, reason, route.IdleSec, route.WarmTTLSec, route.StickyTTLSec, resp.StatusCode)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(headerWarmRoutedHost, peer.ID)
	w.WriteHeader(mapUpstreamStatusForClient(resp.StatusCode))
	_, _ = w.Write(raw)
	return true
}

func (s *HTTPServer) forwardWarmJSONToPeer(w http.ResponseWriter, r *http.Request, botID, method, endpointPath string, body any, peer config.SyncPeerConfig, route hub.WarmCacheRoute, reason string, async bool) bool {
	var (
		callCtx context.Context
		cancel  context.CancelFunc
		timeout time.Duration
	)
	if async {
		timeout = warmRouteAsyncTimeout
		callCtx, cancel = context.WithTimeout(r.Context(), timeout)
	} else {
		timeout = warmRouteSyncDialTimeout
		callCtx, cancel = context.WithCancel(r.Context())
	}
	defer cancel()

	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, timeout)
	if err != nil {
		log.Printf("[warm-route] dial failed for bot=%s target=%s %s %s reason=%s: %v", botID, peer.ID, method, endpointPath, reason, err)
		return false
	}
	defer cleanup()

	var reader io.Reader
	if body != nil {
		bodyBytes, merr := json.Marshal(body)
		if merr != nil {
			return false
		}
		reader = bytes.NewReader(bodyBytes)
	}
	httpReq, err := http.NewRequestWithContext(callCtx, method, base+endpointPath, reader)
	if err != nil {
		return false
	}
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	httpReq.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := cli.Do(httpReq)
	if err != nil {
		log.Printf("[warm-route] forward failed for bot=%s target=%s %s %s reason=%s: %v", botID, peer.ID, method, endpointPath, reason, err)
		return false
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, warmRouteMaxRespBodyBytes))
	_ = resp.Body.Close()
	if rerr != nil {
		log.Printf("[warm-route] read response failed for bot=%s target=%s %s %s: %v", botID, peer.ID, method, endpointPath, rerr)
		return false
	}

	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound || isUpstreamAuthStatus(resp.StatusCode) {
		log.Printf("[warm-route] target rejected bot=%s target=%s %s %s status=%d", botID, peer.ID, method, endpointPath, resp.StatusCode)
		return false
	}

	log.Printf("[warm-route] routed bot=%s -> %s %s %s (reason=%s idle=%ds warmTtl=%ds stickyTtl=%ds status=%d)", botID, peer.ID, method, endpointPath, reason, route.IdleSec, route.WarmTTLSec, route.StickyTTLSec, resp.StatusCode)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(headerWarmRoutedHost, peer.ID)
	w.WriteHeader(mapUpstreamStatusForClient(resp.StatusCode))
	_, _ = w.Write(raw)
	return true
}

func (s *HTTPServer) tryForwardWarmBotRequest(w http.ResponseWriter, r *http.Request, botID, method, endpointPath string, body any, targetHostOverride string, async bool) bool {
	if s == nil || s.hub == nil {
		return false
	}
	if isPeerForwardedRequest(r) {
		log.Printf("[warm-route] local exec bot=%s (reason=peer_forwarded)", botID)
		return false
	}
	route := s.hub.ResolveExecutionRoute(botID, hub.ExecutionRouteOptions{
		TargetHostOverride: targetHostOverride,
		IsHostOffline:      s.isPeerKnownOffline,
	})
	candidates := make([]string, 0, 2+len(route.FallbackHostIDs))
	stickyOfflineProbe := false
	// Avoid silently breaking session stickiness on a stale fleetPeerObs offline flap:
	// attempt a quick liveness probe/dial to the sticky host inside its TTL first.
	if route.Reason == "sticky_offline_priority" && strings.TrimSpace(route.StickyHostID) != "" &&
		!strings.EqualFold(strings.TrimSpace(route.StickyHostID), strings.TrimSpace(s.hub.HostID())) {
		candidates = append(candidates, strings.TrimSpace(route.StickyHostID))
		stickyOfflineProbe = true
	}
	if route.TargetHostID != "" {
		candidates = append(candidates, route.TargetHostID)
	}
	candidates = append(candidates, route.FallbackHostIDs...)
	if len(candidates) == 0 {
		log.Printf("[warm-route] local exec bot=%s (reason=no_candidates routeReason=%s stickyHost=%s idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, route.IdleSec, route.StickyTTLSec)
		return false
	}
	seen := make(map[string]bool, len(candidates))
	missedPeers := 0
	for i, hostID := range candidates {
		key := strings.ToLower(strings.TrimSpace(hostID))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		peer, ok := s.findPeerHost(hostID)
		if !ok {
			missedPeers++
			log.Printf("[warm-route] findPeerHost_miss bot=%s target=%s routeReason=%s stickyHost=%s", botID, hostID, route.Reason, route.StickyHostID)
			continue
		}
		reason := route.Reason
		if stickyOfflineProbe && i == 0 {
			reason = "sticky_offline_probe"
		} else if i > 0 {
			reason = "device_order_fallback"
		}
		if s.forwardWarmJSONToPeer(w, r, botID, method, endpointPath, body, peer, route, reason, async) {
			return true
		}
	}
	log.Printf("[warm-route] local exec bot=%s (reason=all_candidates_failed routeReason=%s stickyHost=%s candidates=%d missedPeers=%d idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, len(candidates), missedPeers, route.IdleSec, route.StickyTTLSec)
	return false
}

func (s *HTTPServer) tryForwardWarmBotMessage(w http.ResponseWriter, r *http.Request, botID string, req messageReq) bool {
	if s == nil || s.hub == nil {
		return false
	}
	if isPeerForwardedRequest(r) {
		log.Printf("[warm-route] local exec bot=%s (reason=peer_forwarded)", botID)
		return false
	}
	if !shouldRouteBotMessageToWarmHost(req) {
		return false
	}
	route := s.hub.ResolveExecutionRoute(botID, hub.ExecutionRouteOptions{
		TargetHostOverride: req.TargetHostID,
		IsHostOffline:      s.isPeerKnownOffline,
	})
	candidates := make([]string, 0, 2+len(route.FallbackHostIDs))
	stickyOfflineProbe := false
	// Avoid silently breaking session stickiness on a stale fleetPeerObs offline flap:
	// attempt a quick liveness probe/dial to the sticky host inside its TTL first.
	if route.Reason == "sticky_offline_priority" && strings.TrimSpace(route.StickyHostID) != "" &&
		!strings.EqualFold(strings.TrimSpace(route.StickyHostID), strings.TrimSpace(s.hub.HostID())) {
		candidates = append(candidates, strings.TrimSpace(route.StickyHostID))
		stickyOfflineProbe = true
	}
	if route.TargetHostID != "" {
		candidates = append(candidates, route.TargetHostID)
	}
	candidates = append(candidates, route.FallbackHostIDs...)
	if len(candidates) == 0 {
		log.Printf("[warm-route] local exec bot=%s (reason=no_candidates routeReason=%s stickyHost=%s idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, route.IdleSec, route.StickyTTLSec)
		return false
	}
	seen := make(map[string]bool, len(candidates))
	missedPeers := 0
	for i, hostID := range candidates {
		key := strings.ToLower(strings.TrimSpace(hostID))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		peer, ok := s.findPeerHost(hostID)
		if !ok {
			missedPeers++
			log.Printf("[warm-route] findPeerHost_miss bot=%s target=%s routeReason=%s stickyHost=%s", botID, hostID, route.Reason, route.StickyHostID)
			continue
		}
		reason := route.Reason
		if stickyOfflineProbe && i == 0 {
			reason = "sticky_offline_probe"
		} else if i > 0 {
			reason = "device_order_fallback"
		}
		if s.forwardBotMessageToPeer(w, r, botID, req, peer, route, reason) {
			return true
		}
	}
	log.Printf("[warm-route] local exec bot=%s (reason=all_candidates_failed routeReason=%s stickyHost=%s candidates=%d missedPeers=%d idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, len(candidates), missedPeers, route.IdleSec, route.StickyTTLSec)
	return false
}

func (s *HTTPServer) handleGetBotHost(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot host is private"})
		return
	}
	if _, ok := s.hub.GetBot(botID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": hub.ErrBotNotFound.Error()})
		return
	}
	affinity, hasSticky := s.hub.BotExecutionHostSnapshot(botID)
	route := s.hub.ResolveExecutionRoute(botID, hub.ExecutionRouteOptions{IsHostOffline: s.isPeerKnownOffline})
	sched := s.hub.MeshDeviceScheduleSnapshot()
	effectiveHost := route.TargetHostID
	if effectiveHost == "" {
		effectiveHost = s.selfHostID()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"botId":           botID,
		"selfHostId":      s.selfHostID(),
		"effectiveHostId": effectiveHost,
		"sticky":          hasSticky,
		"affinity":        affinity,
		"route":           route,
		"deviceOrder":     sched.DeviceOrder,
	})
}

func (s *HTTPServer) handleSetBotHost(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot host is private"})
		return
	}
	var body struct {
		HostID string `json:"hostId"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	rec, err := s.hub.SetBotManualExecutionHost(botID, body.HostID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	route := s.hub.ResolveExecutionRoute(botID, hub.ExecutionRouteOptions{IsHostOffline: s.isPeerKnownOffline})
	effectiveHost := route.TargetHostID
	if effectiveHost == "" {
		effectiveHost = s.selfHostID()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"botId":           botID,
		"effectiveHostId": effectiveHost,
		"affinity":        rec,
		"route":           route,
	})
}

func (s *HTTPServer) tryForwardRemoteLiveBotControl(w http.ResponseWriter, r *http.Request, botID, method, endpointPath string, body any) bool {
	if s == nil || s.hub == nil || isPeerForwardedRequest(r) {
		return false
	}
	if s.hub.IsLocalBotActive(botID) {
		return false
	}
	remoteHost, ok := s.hub.RemoteLiveBotHost(botID)
	if !ok {
		return false
	}
	writeUnavailable := func(msg string) bool {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": msg,
			"code":  "remote_control_unavailable",
			"host":  remoteHost,
		})
		return true
	}
	peer, ok := s.findPeerHost(remoteHost)
	if !ok {
		log.Printf("[warm-route] control forward failed bot=%s target=%s %s %s: peer host not found", botID, remoteHost, method, endpointPath)
		return writeUnavailable(fmt.Sprintf("remote host %q for bot %q is unavailable", remoteHost, botID))
	}

	callCtx, cancel := context.WithTimeout(r.Context(), warmRouteControlTimeout)
	defer cancel()

	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, warmRouteControlTimeout)
	if err != nil {
		log.Printf("[warm-route] control dial failed bot=%s target=%s %s %s: %v", botID, peer.ID, method, endpointPath, err)
		return writeUnavailable(fmt.Sprintf("failed to connect to remote host %q", peer.ID))
	}
	defer cleanup()

	var reader io.Reader
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			log.Printf("[warm-route] control marshal failed bot=%s target=%s %s %s: %v", botID, peer.ID, method, endpointPath, merr)
			return writeUnavailable("failed to encode remote control request")
		}
		reader = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequestWithContext(callCtx, method, base+endpointPath, reader)
	if err != nil {
		log.Printf("[warm-route] control build request failed bot=%s target=%s %s %s: %v", botID, peer.ID, method, endpointPath, err)
		return writeUnavailable("failed to build remote control request")
	}
	httpReq.Header.Set(headerPeerForwarded, "1")
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := cli.Do(httpReq)
	if err != nil {
		log.Printf("[warm-route] control request failed bot=%s target=%s %s %s: %v", botID, peer.ID, method, endpointPath, err)
		return writeUnavailable(fmt.Sprintf("remote host %q unreachable for %s", peer.ID, endpointPath))
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if rerr != nil {
		log.Printf("[warm-route] control read failed bot=%s target=%s %s %s: %v", botID, peer.ID, method, endpointPath, rerr)
		return writeUnavailable(fmt.Sprintf("failed reading response from remote host %q", peer.ID))
	}
	if resp.StatusCode >= 500 || isUpstreamAuthStatus(resp.StatusCode) {
		log.Printf("[warm-route] control target rejected bot=%s target=%s %s %s status=%d", botID, peer.ID, method, endpointPath, resp.StatusCode)
		return writeUnavailable(fmt.Sprintf("remote host %q rejected control request (status %d)", peer.ID, resp.StatusCode))
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(headerWarmRoutedHost, peer.ID)
	w.WriteHeader(mapUpstreamStatusForClient(resp.StatusCode))
	_, _ = w.Write(raw)
	return true
}
