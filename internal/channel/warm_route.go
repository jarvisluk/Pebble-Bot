package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	headerWarmRoutedHost             = "X-Pebble-Routed-Host"
	errCodeWarmRouteAmbiguous        = "warm_route_ambiguous"
	warmRouteAsyncTimeout            = 10 * time.Second
	warmRouteAsyncConfirmTimeout     = 4 * time.Second
	warmRouteAsyncConfirmBackoff     = 250 * time.Millisecond
	warmRouteAsyncConfirmMaxAttempts = 2
	warmRouteControlTimeout          = 4 * time.Second
	warmRouteAttachTimeout           = 60 * time.Second
	warmRouteAttachMaxAttempt        = 3
	warmRouteSyncDialTimeout         = 10 * time.Minute
	warmRouteMaxRespBodyBytes        = 8 << 20
)

func (s *HTTPServer) warmAsyncTimeout() time.Duration {
	if s != nil && s.warmAsyncTimeoutOverride > 0 {
		return s.warmAsyncTimeoutOverride
	}
	return warmRouteAsyncTimeout
}

func (s *HTTPServer) warmConfirmTimeout() time.Duration {
	if s != nil && s.warmConfirmTimeoutOverride > 0 {
		return s.warmConfirmTimeoutOverride
	}
	return warmRouteAsyncConfirmTimeout
}

func (s *HTTPServer) warmConfirmBackoff() time.Duration {
	if s != nil && s.warmConfirmBackoffOverride > 0 {
		return s.warmConfirmBackoffOverride
	}
	return warmRouteAsyncConfirmBackoff
}

func (s *HTTPServer) warmControlTimeout() time.Duration {
	if s != nil && s.warmControlTimeoutOverride > 0 {
		return s.warmControlTimeoutOverride
	}
	return warmRouteControlTimeout
}

func isNaturallyIdempotentHTTPMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions:
		return true
	default:
		return false
	}
}

func requestIdempotencyKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Header.Get(HeaderIdempotencyKey))
}

func isIdempotentRemoteControlEndpoint(method, endpointPath string, r *http.Request) bool {
	if isNaturallyIdempotentHTTPMethod(method) || requestIdempotencyKey(r) != "" {
		return true
	}
	upper := strings.ToUpper(strings.TrimSpace(method))
	if upper == http.MethodPatch && strings.Contains(endpointPath, "/queue/") {
		return true
	}
	if upper == http.MethodPost {
		switch {
		case strings.HasSuffix(endpointPath, "/interrupt"),
			strings.HasSuffix(endpointPath, "/steer"),
			strings.HasSuffix(endpointPath, "/queue/resume"):
			return true
		case strings.HasPrefix(endpointPath, "/api/cards/") && strings.HasSuffix(endpointPath, "/respond"),
			strings.HasPrefix(endpointPath, "/api/messages/") && strings.HasSuffix(endpointPath, "/next-step"):
			return true
		}
	}
	return false
}

type warmForwardOutcome int

const (
	warmForwardNotSent warmForwardOutcome = iota
	warmForwardSuccess
	warmForwardAmbiguous
)

func isStaleKeepAliveConnErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "connection reset by peer") || strings.Contains(msg, "broken pipe")
}

func newWarmRouteTrace(wroteReq, reused *atomic.Bool) *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			reused.Store(info.Reused)
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wroteReq.Store(true)
			}
		},
	}
}

func isPeerDrainingResponse(status int, body []byte) bool {
	if status != http.StatusServiceUnavailable || len(body) == 0 {
		return false
	}
	var payload struct {
		Code string `json:"code"`
	}
	return json.Unmarshal(body, &payload) == nil && strings.TrimSpace(payload.Code) == "hub_draining"
}

func writeWarmRouteAmbiguousError(w http.ResponseWriter, peerID string, timedOut bool) {
	status := http.StatusBadGateway
	if timedOut {
		status = http.StatusGatewayTimeout
	}
	w.Header().Set(HeaderPebbleErrorCode, errCodeWarmRouteAmbiguous)
	w.Header().Set(headerWarmRoutedHost, peerID)
	writeJSON(w, status, map[string]any{
		"error":     fmt.Sprintf("forwarded request to host %q ended with an uncertain outcome; refusing duplicate fallback", peerID),
		"code":      errCodeWarmRouteAmbiguous,
		"host":      peerID,
		"retryable": false,
	})
}

func isNewSessionSlashCommand(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 4 || !strings.EqualFold(trimmed[:4], "/new") {
		return false
	}
	if len(trimmed) == 4 {
		return true
	}
	r, _ := utf8.DecodeRuneInString(trimmed[4:])
	return unicode.IsSpace(r)
}

func shouldRouteBotMessageToWarmHost(req messageReq) bool {
	if strings.TrimSpace(req.FromBotID) != "" {
		return false
	}
	if req.ForwardedFrom != nil {
		return true
	}
	trimmed := strings.TrimSpace(req.Message)
	if strings.HasPrefix(trimmed, "/") {
		lower := strings.ToLower(trimmed)
		return lower == "/compact" || strings.HasPrefix(lower, "/compact ")
	}
	return true
}

// sleepWithContext waits for d or until ctx is canceled.
// It uses a stoppable timer so early cancellation does not leak a timer.
func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	select {
	case <-ctx.Done():
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		return false
	case <-timer.C:
		return true
	}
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

func (s *HTTPServer) forwardAttachmentsToPeer(ctx context.Context, peer config.SyncPeerConfig, botID string, mediaIDs []string, needIDMap bool) ([]string, map[string]string, error) {
	if len(mediaIDs) == 0 {
		return nil, nil, nil
	}
	out := make([]string, 0, len(mediaIDs))
	var idMap map[string]string
	if needIDMap {
		idMap = make(map[string]string, len(mediaIDs))
	}
	for _, rawID := range mediaIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		filename, filePath, ok := s.hub.ReadInboundAttachmentForForward(botID, id)
		if !ok {
			return nil, nil, fmt.Errorf("local attachment %q unavailable for forwarding", id)
		}
		var (
			remoteID string
			lastErr  error
		)
		for attempt := 0; attempt < warmRouteAttachMaxAttempt; attempt++ {
			if attempt > 0 {
				backoff := time.Duration(400<<uint(attempt-1)) * time.Millisecond
				if !sleepWithContext(ctx, backoff) {
					return nil, nil, ctx.Err()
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
				return nil, nil, err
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
				return nil, nil, err
			}
			httpReq.Header.Set("Content-Type", mw.FormDataContentType())
			httpReq.Header.Set(headerPeerForwarded, "1")
			setPeerProtocolHeaders(httpReq.Header)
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
				return nil, nil, fmt.Errorf("peer attachment upload status %d", resp.StatusCode)
			}
			var uploaded hub.InboundAttachment
			if err := json.Unmarshal(raw, &uploaded); err != nil {
				return nil, nil, err
			}
			if strings.TrimSpace(uploaded.Media.ID) == "" {
				return nil, nil, fmt.Errorf("peer attachment upload returned empty media id")
			}
			remoteID = strings.TrimSpace(uploaded.Media.ID)
			lastErr = nil
			break
		}
		if lastErr != nil {
			return nil, nil, lastErr
		}
		out = append(out, remoteID)
		if idMap != nil {
			idMap[id] = remoteID
		}
	}
	return out, idMap, nil
}

func (s *HTTPServer) forwardBotMessageToPeer(w http.ResponseWriter, r *http.Request, botID string, req messageReq, peer config.SyncPeerConfig, route hub.WarmCacheRoute, reason string) warmForwardOutcome {
	fwdReq := req
	fwdReq.TargetHostID = ""
	if len(req.MediaIDs) > 0 {
		needIDMap := false
		if req.ForwardedFrom != nil {
			if len(req.ForwardedFrom.MediaIDs) > 0 {
				needIDMap = true
			} else {
				for _, item := range req.ForwardedFrom.Items {
					if len(item.MediaIDs) > 0 {
						needIDMap = true
						break
					}
				}
			}
		}
		remoteIDs, idMap, err := s.forwardAttachmentsToPeer(r.Context(), peer, botID, req.MediaIDs, needIDMap)
		if err != nil {
			log.Printf("[warm-route] attachment forward failed for bot=%s target=%s: %v", botID, peer.ID, err)
			return warmForwardNotSent
		}
		fwdReq.MediaIDs = remoteIDs
		if needIDMap {
			remapIDs := func(src []string) []string {
				if len(src) == 0 {
					return nil
				}
				remapped := make([]string, 0, len(src))
				for _, rawID := range src {
					id := strings.TrimSpace(rawID)
					if id == "" {
						continue
					}
					if mapped, ok := idMap[id]; ok && mapped != "" {
						remapped = append(remapped, mapped)
					} else {
						remapped = append(remapped, id)
					}
				}
				if len(remapped) == 0 {
					return nil
				}
				return remapped
			}
			cp := *req.ForwardedFrom
			cp.MediaIDs = remapIDs(cp.MediaIDs)
			if len(cp.Items) > 0 {
				cp.Items = append([]state.ForwardedMessageItem(nil), cp.Items...)
				for i := range cp.Items {
					cp.Items[i].MediaIDs = remapIDs(cp.Items[i].MediaIDs)
				}
			}
			fwdReq.ForwardedFrom = &cp
		}
	}

	bodyBytes, err := json.Marshal(fwdReq)
	if err != nil {
		return warmForwardNotSent
	}

	doAttempt := func(parentCtx context.Context, timeout time.Duration, bounded bool) (status int, raw []byte, sent, reused bool, callErr error) {
		var (
			callCtx context.Context
			cancel  context.CancelFunc
		)
		if bounded {
			callCtx, cancel = context.WithTimeout(parentCtx, timeout)
		} else {
			callCtx, cancel = context.WithCancel(parentCtx)
		}
		defer cancel()

		cli, base, tok, cleanup, derr := s.dialPeerHTTP(callCtx, peer, timeout)
		if derr != nil {
			return 0, nil, false, false, derr
		}
		defer cleanup()

		var wroteReq, connReused atomic.Bool
		trace := newWarmRouteTrace(&wroteReq, &connReused)
		endpoint := base + "/api/bots/" + url.PathEscape(botID) + "/message"
		httpReq, rerr := http.NewRequestWithContext(httptrace.WithClientTrace(callCtx, trace), http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if rerr != nil {
			return 0, nil, false, false, rerr
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set(headerPeerForwarded, "1")
		setPeerProtocolHeaders(httpReq.Header)
		if cid := strings.TrimSpace(fwdReq.ClientMsgID); cid != "" {
			httpReq.Header.Set(HeaderIdempotencyKey, cid)
		}
		if tok != "" {
			httpReq.Header.Set("Authorization", "Bearer "+tok)
		}

		resp, herr := cli.Do(httpReq)
		if herr != nil {
			return 0, nil, wroteReq.Load(), connReused.Load(), herr
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, warmRouteMaxRespBodyBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return resp.StatusCode, nil, true, connReused.Load(), readErr
		}
		return resp.StatusCode, body, true, connReused.Load(), nil
	}

	writeSuccess := func(status int, raw []byte) warmForwardOutcome {
		log.Printf("[warm-route] routed bot=%s -> %s (reason=%s idle=%ds warmTtl=%ds stickyTtl=%ds status=%d)", botID, peer.ID, reason, route.IdleSec, route.WarmTTLSec, route.StickyTTLSec, status)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(headerWarmRoutedHost, peer.ID)
		w.WriteHeader(mapUpstreamStatusForClient(status))
		_, _ = w.Write(raw)
		return warmForwardSuccess
	}

	trySyncedClientMsgReceipt := func() bool {
		if !fwdReq.Async {
			return false
		}
		cid := strings.TrimSpace(fwdReq.ClientMsgID)
		if cid == "" || s.hub == nil || s.hub.Store() == nil {
			return false
		}
		msgUID, ok := s.hub.Store().FindMessageByClientMsgID(botID, cid)
		if !ok || msgUID == "" {
			return false
		}
		log.Printf("[warm-route] confirmed synced receipt bot=%s target=%s clientMsgId=%s messageId=%s", botID, peer.ID, cid, msgUID)
		w.Header().Set(headerWarmRoutedHost, peer.ID)
		writeJSON(w, http.StatusAccepted, map[string]any{
			"async":        true,
			"accepted":     true,
			"messageId":    msgUID,
			"clientMsgId":  cid,
			"appliedMode":  hub.AppliedDeliveryStarted,
			"deduplicated": true,
		})
		return true
	}

	// confirmSamePeer performs bounded idempotent confirmation retries against
	// the SAME peer when an async message with clientMsgId has an uncertain
	// post-transmit outcome (timeout, stream reset, or transient 5xx). It evicts
	// any stale/half-open pooled peer transport first and NEVER falls back to
	// another host or local execution.
	confirmSamePeer := func(timedOut *bool) (warmForwardOutcome, bool) {
		cid := strings.TrimSpace(fwdReq.ClientMsgID)
		if !fwdReq.Async || cid == "" || r.Context().Err() != nil {
			return warmForwardAmbiguous, false
		}
		for attempt := 0; attempt < warmRouteAsyncConfirmMaxAttempts; attempt++ {
			s.evictPeerHTTP(peer)
			if attempt > 0 {
				if !sleepWithContext(r.Context(), s.warmConfirmBackoff()) {
					return warmForwardAmbiguous, false
				}
			}
			if trySyncedClientMsgReceipt() {
				return warmForwardSuccess, true
			}
			if r.Context().Err() != nil {
				return warmForwardAmbiguous, false
			}
			rStatus, rRaw, _, _, rErr := doAttempt(r.Context(), s.warmConfirmTimeout(), true)
			if rErr == nil && rStatus < 500 && rStatus != http.StatusNotFound && !isUpstreamAuthStatus(rStatus) {
				log.Printf("[warm-route] idempotent confirm succeeded bot=%s target=%s clientMsgId=%s attempt=%d status=%d", botID, peer.ID, cid, attempt+1, rStatus)
				return writeSuccess(rStatus, rRaw), true
			}
			if trySyncedClientMsgReceipt() {
				return warmForwardSuccess, true
			}
			if rErr != nil {
				if isTransientPeerTimeoutErr(rErr) {
					*timedOut = true
				}
				continue
			}
			if rStatus == http.StatusGatewayTimeout {
				*timedOut = true
			}
			if rStatus == http.StatusNotFound || isUpstreamAuthStatus(rStatus) || isPeerDrainingResponse(rStatus, rRaw) {
				break
			}
		}
		return warmForwardAmbiguous, false
	}

	timeout := warmRouteSyncDialTimeout
	if fwdReq.Async {
		timeout = s.warmAsyncTimeout()
	}
	status, raw, sent, reused, err := doAttempt(r.Context(), timeout, fwdReq.Async)
	if err != nil && sent && reused && isStaleKeepAliveConnErr(err) && r.Context().Err() == nil {
		log.Printf("[warm-route] stale keep-alive conn closed before response for bot=%s target=%s reason=%s; retrying once on fresh conn: %v", botID, peer.ID, reason, err)
		s.evictPeerHTTP(peer)
		status, raw, sent, _, err = doAttempt(r.Context(), timeout, fwdReq.Async)
	}
	if err != nil {
		if !sent {
			log.Printf("[warm-route] forward failed before transmit for bot=%s target=%s reason=%s: %v", botID, peer.ID, reason, err)
			return warmForwardNotSent
		}
		log.Printf("[warm-route] ambiguous post-transmit failure for bot=%s target=%s reason=%s clientMsgId=%s: %v", botID, peer.ID, reason, fwdReq.ClientMsgID, err)
		if trySyncedClientMsgReceipt() {
			return warmForwardSuccess
		}
		timedOut := isTransientPeerTimeoutErr(err)
		if outcome, ok := confirmSamePeer(&timedOut); ok {
			return outcome
		}
		writeWarmRouteAmbiguousError(w, peer.ID, timedOut)
		return warmForwardAmbiguous
	}

	if status == http.StatusNotFound || isUpstreamAuthStatus(status) || isPeerDrainingResponse(status, raw) {
		log.Printf("[warm-route] target rejected pre-exec bot=%s target=%s status=%d", botID, peer.ID, status)
		return warmForwardNotSent
	}
	if status >= 500 {
		log.Printf("[warm-route] target returned 5xx post-exec bot=%s target=%s status=%d clientMsgId=%s", botID, peer.ID, status, fwdReq.ClientMsgID)
		if trySyncedClientMsgReceipt() {
			return warmForwardSuccess
		}
		timedOut := status == http.StatusGatewayTimeout
		if outcome, ok := confirmSamePeer(&timedOut); ok {
			return outcome
		}
		writeWarmRouteAmbiguousError(w, peer.ID, timedOut)
		return warmForwardAmbiguous
	}

	return writeSuccess(status, raw)
}

func (s *HTTPServer) forwardWarmJSONToPeer(w http.ResponseWriter, r *http.Request, botID, method, endpointPath string, body any, peer config.SyncPeerConfig, route hub.WarmCacheRoute, reason string, async, idempotent bool) warmForwardOutcome {
	var bodyBytes []byte
	if body != nil {
		var merr error
		bodyBytes, merr = json.Marshal(body)
		if merr != nil {
			return warmForwardNotSent
		}
	}
	idemKey := requestIdempotencyKey(r)
	canConfirm := idempotent || idemKey != "" || isNaturallyIdempotentHTTPMethod(method)

	doAttempt := func(parentCtx context.Context, timeout time.Duration, bounded bool) (status int, raw []byte, sent, reused bool, callErr error) {
		var (
			callCtx context.Context
			cancel  context.CancelFunc
		)
		if bounded {
			callCtx, cancel = context.WithTimeout(parentCtx, timeout)
		} else {
			callCtx, cancel = context.WithCancel(parentCtx)
		}
		defer cancel()

		cli, base, tok, cleanup, derr := s.dialPeerHTTP(callCtx, peer, timeout)
		if derr != nil {
			return 0, nil, false, false, derr
		}
		defer cleanup()

		var reader io.Reader
		if bodyBytes != nil {
			reader = bytes.NewReader(bodyBytes)
		}
		var wroteReq, connReused atomic.Bool
		trace := newWarmRouteTrace(&wroteReq, &connReused)
		httpReq, rerr := http.NewRequestWithContext(httptrace.WithClientTrace(callCtx, trace), method, base+endpointPath, reader)
		if rerr != nil {
			return 0, nil, false, false, rerr
		}
		if bodyBytes != nil {
			httpReq.Header.Set("Content-Type", "application/json")
		}
		httpReq.Header.Set(headerPeerForwarded, "1")
		setPeerProtocolHeaders(httpReq.Header)
		if idemKey != "" {
			httpReq.Header.Set(HeaderIdempotencyKey, idemKey)
		}
		if tok != "" {
			httpReq.Header.Set("Authorization", "Bearer "+tok)
		}

		resp, herr := cli.Do(httpReq)
		if herr != nil {
			return 0, nil, wroteReq.Load(), connReused.Load(), herr
		}
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, warmRouteMaxRespBodyBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return resp.StatusCode, nil, true, connReused.Load(), readErr
		}
		return resp.StatusCode, respBody, true, connReused.Load(), nil
	}

	writeSuccess := func(status int, raw []byte) warmForwardOutcome {
		log.Printf("[warm-route] routed bot=%s -> %s %s %s (reason=%s idle=%ds warmTtl=%ds stickyTtl=%ds status=%d)", botID, peer.ID, method, endpointPath, reason, route.IdleSec, route.WarmTTLSec, route.StickyTTLSec, status)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(headerWarmRoutedHost, peer.ID)
		w.WriteHeader(mapUpstreamStatusForClient(status))
		_, _ = w.Write(raw)
		return warmForwardSuccess
	}

	confirmSamePeer := func(timedOut *bool) (warmForwardOutcome, bool) {
		if !canConfirm || r.Context().Err() != nil {
			return warmForwardAmbiguous, false
		}
		for attempt := 0; attempt < warmRouteAsyncConfirmMaxAttempts; attempt++ {
			s.evictPeerHTTP(peer)
			if attempt > 0 {
				if !sleepWithContext(r.Context(), s.warmConfirmBackoff()) {
					return warmForwardAmbiguous, false
				}
			}
			if r.Context().Err() != nil {
				return warmForwardAmbiguous, false
			}
			rStatus, rRaw, _, _, rErr := doAttempt(r.Context(), s.warmConfirmTimeout(), true)
			if rErr == nil && rStatus < 500 && rStatus != http.StatusNotFound && !isUpstreamAuthStatus(rStatus) {
				log.Printf("[warm-route] idempotent confirm succeeded bot=%s target=%s %s %s attempt=%d status=%d", botID, peer.ID, method, endpointPath, attempt+1, rStatus)
				return writeSuccess(rStatus, rRaw), true
			}
			if rErr != nil {
				if isTransientPeerTimeoutErr(rErr) {
					*timedOut = true
				}
				continue
			}
			if rStatus == http.StatusGatewayTimeout {
				*timedOut = true
			}
			if rStatus == http.StatusNotFound || isUpstreamAuthStatus(rStatus) || isPeerDrainingResponse(rStatus, rRaw) {
				break
			}
		}
		return warmForwardAmbiguous, false
	}

	timeout := warmRouteSyncDialTimeout
	if async {
		timeout = s.warmAsyncTimeout()
	}
	status, raw, sent, reused, err := doAttempt(r.Context(), timeout, async)
	if err != nil && sent && reused && isStaleKeepAliveConnErr(err) && r.Context().Err() == nil {
		log.Printf("[warm-route] stale keep-alive conn closed before response for bot=%s target=%s %s %s reason=%s; retrying once on fresh conn: %v", botID, peer.ID, method, endpointPath, reason, err)
		s.evictPeerHTTP(peer)
		status, raw, sent, _, err = doAttempt(r.Context(), timeout, async)
	}
	if err != nil {
		if !sent {
			log.Printf("[warm-route] forward failed before transmit for bot=%s target=%s %s %s reason=%s: %v", botID, peer.ID, method, endpointPath, reason, err)
			return warmForwardNotSent
		}
		log.Printf("[warm-route] ambiguous post-transmit failure for bot=%s target=%s %s %s reason=%s: %v", botID, peer.ID, method, endpointPath, reason, err)
		timedOut := isTransientPeerTimeoutErr(err)
		if outcome, ok := confirmSamePeer(&timedOut); ok {
			return outcome
		}
		writeWarmRouteAmbiguousError(w, peer.ID, timedOut)
		return warmForwardAmbiguous
	}

	if status == http.StatusNotFound || isUpstreamAuthStatus(status) || isPeerDrainingResponse(status, raw) {
		log.Printf("[warm-route] target rejected pre-exec bot=%s target=%s %s %s status=%d", botID, peer.ID, method, endpointPath, status)
		return warmForwardNotSent
	}
	if status >= 500 {
		log.Printf("[warm-route] target returned 5xx post-exec bot=%s target=%s %s %s status=%d", botID, peer.ID, method, endpointPath, status)
		timedOut := status == http.StatusGatewayTimeout
		if outcome, ok := confirmSamePeer(&timedOut); ok {
			return outcome
		}
		writeWarmRouteAmbiguousError(w, peer.ID, timedOut)
		return warmForwardAmbiguous
	}

	return writeSuccess(status, raw)
}

func collectWarmRouteCandidates(route hub.WarmCacheRoute, selfHost string) ([]string, bool) {
	total := 2 + len(route.FallbackHostIDs)
	stickyOfflineProbe := false
	raw := make([]string, 0, total)
	// Avoid silently breaking session stickiness on a stale fleetPeerObs offline flap:
	// attempt a quick liveness probe/dial to the sticky host inside its TTL first.
	if route.Reason == "sticky_offline_priority" && strings.TrimSpace(route.StickyHostID) != "" &&
		!strings.EqualFold(strings.TrimSpace(route.StickyHostID), strings.TrimSpace(selfHost)) {
		raw = append(raw, strings.TrimSpace(route.StickyHostID))
		stickyOfflineProbe = true
	}
	if route.TargetHostID != "" {
		raw = append(raw, route.TargetHostID)
	}
	raw = append(raw, route.FallbackHostIDs...)
	if len(raw) == 0 {
		return nil, stickyOfflineProbe
	}
	if len(raw) <= 8 {
		var dedup []string
		for _, hostID := range raw {
			id := strings.TrimSpace(hostID)
			if id == "" {
				continue
			}
			dup := false
			for _, prev := range dedup {
				if strings.EqualFold(prev, id) {
					dup = true
					break
				}
			}
			if !dup {
				if dedup == nil {
					dedup = make([]string, 0, len(raw))
				}
				dedup = append(dedup, id)
			}
		}
		return dedup, stickyOfflineProbe
	}
	seen := make(map[string]struct{}, len(raw))
	dedup := make([]string, 0, len(raw))
	for _, hostID := range raw {
		id := strings.TrimSpace(hostID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		dedup = append(dedup, id)
	}
	return dedup, stickyOfflineProbe
}

func (s *HTTPServer) tryForwardWarmBotRequest(w http.ResponseWriter, r *http.Request, botID, method, endpointPath string, body any, targetHostOverride string, async, idempotent bool) bool {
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
	candidates, stickyOfflineProbe := collectWarmRouteCandidates(route, s.hub.HostID())
	if len(candidates) == 0 {
		log.Printf("[warm-route] local exec bot=%s (reason=no_candidates routeReason=%s stickyHost=%s idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, route.IdleSec, route.StickyTTLSec)
		return false
	}
	missedPeers := 0
	for i, hostID := range candidates {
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
		if outcome := s.forwardWarmJSONToPeer(w, r, botID, method, endpointPath, body, peer, route, reason, async, idempotent); outcome != warmForwardNotSent {
			s.hub.RecordWarmRouteHit()
			if i > 0 {
				s.hub.RecordCrossHostHandoff()
			}
			return true
		}
	}
	s.hub.RecordWarmRouteFallback()
	log.Printf("[warm-route] local exec bot=%s (reason=all_candidates_failed routeReason=%s stickyHost=%s candidates=%d missedPeers=%d idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, len(candidates), missedPeers, route.IdleSec, route.StickyTTLSec)
	return false
}

func (s *HTTPServer) tryForwardWarmBotMessage(w http.ResponseWriter, r *http.Request, botID string, req messageReq) bool {
	forwarded, _ := s.tryForwardWarmBotMessageWithOutcome(w, r, botID, req)
	return forwarded
}

func (s *HTTPServer) tryForwardWarmBotMessageWithOutcome(w http.ResponseWriter, r *http.Request, botID string, req messageReq) (forwarded bool, placementOutcome string) {
	if s == nil || s.hub == nil {
		return false, "local"
	}
	if isPeerForwardedRequest(r) {
		log.Printf("[warm-route] local exec bot=%s (reason=peer_forwarded)", botID)
		return false, "warm_remote"
	}
	if !shouldRouteBotMessageToWarmHost(req) {
		if strings.TrimSpace(req.FromBotID) != "" || !isNewSessionSlashCommand(req.Message) {
			return false, "local"
		}
		if _, liveRemote := s.hub.RemoteLiveBotHost(botID); !liveRemote {
			return false, "local"
		}
	}
	route := s.hub.ResolveExecutionRoute(botID, hub.ExecutionRouteOptions{
		TargetHostOverride: req.TargetHostID,
		IsHostOffline:      s.isPeerKnownOffline,
	})
	candidates, stickyOfflineProbe := collectWarmRouteCandidates(route, s.hub.HostID())
	if len(candidates) == 0 {
		log.Printf("[warm-route] local exec bot=%s (reason=no_candidates routeReason=%s stickyHost=%s idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, route.IdleSec, route.StickyTTLSec)
		return false, "local"
	}
	missedPeers := 0
	for i, hostID := range candidates {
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
		if outcome := s.forwardBotMessageToPeer(w, r, botID, req, peer, route, reason); outcome != warmForwardNotSent {
			s.hub.RecordWarmRouteHit()
			if i > 0 {
				s.hub.RecordCrossHostHandoff()
			}
			return true, "warm_remote"
		}
	}
	s.hub.RecordWarmRouteFallback()
	log.Printf("[warm-route] local exec bot=%s (reason=all_candidates_failed routeReason=%s stickyHost=%s candidates=%d missedPeers=%d idle=%ds stickyTtl=%ds)", botID, route.Reason, route.StickyHostID, len(candidates), missedPeers, route.IdleSec, route.StickyTTLSec)
	return false, "fallback_handoff"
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
	affinity, hasSticky, route, sched := s.hub.ResolveBotHostView(botID, hub.ExecutionRouteOptions{IsHostOffline: s.isPeerKnownOffline})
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

	var bodyBytes []byte
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			log.Printf("[warm-route] control marshal failed bot=%s target=%s %s %s: %v", botID, peer.ID, method, endpointPath, merr)
			return writeUnavailable("failed to encode remote control request")
		}
		bodyBytes = b
	}
	idemKey := requestIdempotencyKey(r)
	canConfirm := isIdempotentRemoteControlEndpoint(method, endpointPath, r)

	doAttempt := func(timeout time.Duration) (status int, raw []byte, sent, reused bool, callErr error) {
		callCtx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()

		cli, base, tok, cleanup, derr := s.dialPeerHTTP(callCtx, peer, timeout)
		if derr != nil {
			return 0, nil, false, false, derr
		}
		defer cleanup()

		var reader io.Reader
		if bodyBytes != nil {
			reader = bytes.NewReader(bodyBytes)
		}
		var wroteReq, connReused atomic.Bool
		trace := newWarmRouteTrace(&wroteReq, &connReused)
		httpReq, rerr := http.NewRequestWithContext(httptrace.WithClientTrace(callCtx, trace), method, base+endpointPath, reader)
		if rerr != nil {
			return 0, nil, false, false, rerr
		}
		httpReq.Header.Set(headerPeerForwarded, "1")
		setPeerProtocolHeaders(httpReq.Header)
		if bodyBytes != nil {
			httpReq.Header.Set("Content-Type", "application/json")
		}
		if idemKey != "" {
			httpReq.Header.Set(HeaderIdempotencyKey, idemKey)
		}
		if tok != "" {
			httpReq.Header.Set("Authorization", "Bearer "+tok)
		}

		resp, herr := cli.Do(httpReq)
		if herr != nil {
			return 0, nil, wroteReq.Load(), connReused.Load(), herr
		}
		respBody, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if rerr != nil {
			return resp.StatusCode, nil, true, connReused.Load(), rerr
		}
		return resp.StatusCode, respBody, true, connReused.Load(), nil
	}

	writeSuccess := func(status int, raw []byte) bool {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(headerWarmRoutedHost, peer.ID)
		w.WriteHeader(mapUpstreamStatusForClient(status))
		_, _ = w.Write(raw)
		return true
	}

	retrySamePeer := func(maxAttempts int) bool {
		if r.Context().Err() != nil {
			return false
		}
		for attempt := 0; attempt < maxAttempts; attempt++ {
			s.evictPeerHTTP(peer)
			if attempt > 0 {
				if !sleepWithContext(r.Context(), s.warmConfirmBackoff()) {
					return false
				}
			}
			if r.Context().Err() != nil {
				return false
			}
			rStatus, rRaw, _, _, rErr := doAttempt(s.warmConfirmTimeout())
			if rErr == nil && rStatus < 500 && !isUpstreamAuthStatus(rStatus) {
				log.Printf("[warm-route] control idempotent confirm succeeded bot=%s target=%s %s %s attempt=%d status=%d", botID, peer.ID, method, endpointPath, attempt+1, rStatus)
				return writeSuccess(rStatus, rRaw)
			}
			if rErr == nil && isUpstreamAuthStatus(rStatus) {
				break
			}
		}
		return false
	}

	status, raw, sent, reused, err := doAttempt(s.warmControlTimeout())
	if err != nil && sent && reused && isStaleKeepAliveConnErr(err) && r.Context().Err() == nil {
		log.Printf("[warm-route] control stale keep-alive conn closed before response bot=%s target=%s %s %s; retrying once on fresh conn: %v", botID, peer.ID, method, endpointPath, err)
		s.evictPeerHTTP(peer)
		status, raw, sent, _, err = doAttempt(s.warmControlTimeout())
	}
	if err != nil {
		log.Printf("[warm-route] control request failed bot=%s target=%s %s %s sent=%v: %v", botID, peer.ID, method, endpointPath, sent, err)
		if !sent {
			if retrySamePeer(1) {
				return true
			}
		} else if canConfirm {
			if retrySamePeer(warmRouteAsyncConfirmMaxAttempts) {
				return true
			}
		}
		return writeUnavailable(fmt.Sprintf("remote host %q unreachable for %s", peer.ID, endpointPath))
	}
	if status >= 500 || isUpstreamAuthStatus(status) {
		log.Printf("[warm-route] control target rejected bot=%s target=%s %s %s status=%d", botID, peer.ID, method, endpointPath, status)
		if status >= 500 && canConfirm {
			if retrySamePeer(warmRouteAsyncConfirmMaxAttempts) {
				return true
			}
		}
		return writeUnavailable(fmt.Sprintf("remote host %q rejected control request (status %d)", peer.ID, status))
	}

	return writeSuccess(status, raw)
}

func newInternalWarmWakeClientMsgID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "iwake_" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("iwake_%d", time.Now().UTC().UnixNano())
}

// forwardInternalWarmWake routes internal Hub background wakeups (task stall
// checks, task completion wakes, ripple wakes, routine notifications, deferred
// wakeups, etc.) to the bot's warm/sticky remote host using the exact same
// ResolveExecutionRoute + candidate selection policy as HTTP /api/bots/{id}/message.
//
// When no remote warm candidate is eligible or all candidates fail pre-transmit,
// it returns handled=false so Hub seamlessly falls back to local execution.
func (s *HTTPServer) forwardInternalWarmWake(ctx context.Context, botID, prompt string, opts hub.SendOptions, async bool) (*harness.TurnResult, hub.SendReceipt, bool, error) {
	if s == nil || s.hub == nil {
		return nil, hub.SendReceipt{}, false, nil
	}
	if ctx == nil {
		ctx = s.hub.TurnContext()
	}
	route := s.hub.ResolveExecutionRoute(botID, hub.ExecutionRouteOptions{
		IsHostOffline: s.isPeerKnownOffline,
	})
	candidates, stickyOfflineProbe := collectWarmRouteCandidates(route, s.hub.HostID())
	if len(candidates) == 0 {
		return nil, hub.SendReceipt{}, false, nil
	}

	cid := strings.TrimSpace(opts.ClientMsgID)
	if async && cid == "" {
		cid = newInternalWarmWakeClientMsgID()
	}
	fwdReq := messageReq{
		Message:        prompt,
		Hop:            opts.Hop,
		Source:         strings.TrimSpace(opts.Source),
		Async:          async,
		Mode:           opts.DeliveryMode,
		ClientMsgID:    cid,
		TaskID:         strings.TrimSpace(opts.TaskID),
		Stage:          opts.Stage,
		ModelFallback:  state.CloneModelFallbackInfo(opts.ModelFallback),
		InternalWakeup: true,
	}
	bodyBytes, err := json.Marshal(fwdReq)
	if err != nil {
		return nil, hub.SendReceipt{}, false, nil
	}

	parseSuccess := func(peerID, reason string, status int, raw []byte) (*harness.TurnResult, hub.SendReceipt, bool, error) {
		log.Printf("[warm-route] internal wake routed bot=%s source=%s -> %s (async=%v reason=%s idle=%ds warmTtl=%ds stickyTtl=%ds status=%d)",
			botID, fwdReq.Source, peerID, async, reason, route.IdleSec, route.WarmTTLSec, route.StickyTTLSec, status)
		if status < 200 || status >= 300 {
			var errPayload struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(raw, &errPayload)
			msg := strings.TrimSpace(errPayload.Error)
			if msg == "" {
				msg = fmt.Sprintf("warm host %q rejected internal wake (status %d)", peerID, status)
			}
			return nil, hub.SendReceipt{}, true, errors.New(msg)
		}
		if async {
			var respPayload struct {
				MessageID    string `json:"messageId"`
				ClientMsgID  string `json:"clientMsgId"`
				AppliedMode  string `json:"appliedMode"`
				QueueItemID  int64  `json:"queueItemId"`
				Deduplicated bool   `json:"deduplicated"`
			}
			_ = json.Unmarshal(raw, &respPayload)
			return nil, hub.SendReceipt{
				MessageID:    respPayload.MessageID,
				ClientMsgID:  cmp.Or(respPayload.ClientMsgID, cid),
				AppliedMode:  respPayload.AppliedMode,
				QueueItemID:  respPayload.QueueItemID,
				Deduplicated: respPayload.Deduplicated,
			}, true, nil
		}
		var turnRes harness.TurnResult
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &turnRes)
		}
		if strings.TrimSpace(turnRes.BotID) == "" {
			turnRes.BotID = botID
		}
		return &turnRes, hub.SendReceipt{}, true, nil
	}

	trySyncedClientMsgReceipt := func(peerID string) (hub.SendReceipt, bool) {
		if !async || cid == "" || s.hub == nil || s.hub.Store() == nil {
			return hub.SendReceipt{}, false
		}
		msgUID, ok := s.hub.Store().FindMessageByClientMsgID(botID, cid)
		if !ok || msgUID == "" {
			return hub.SendReceipt{}, false
		}
		log.Printf("[warm-route] internal wake confirmed synced receipt bot=%s source=%s target=%s clientMsgId=%s messageId=%s",
			botID, fwdReq.Source, peerID, cid, msgUID)
		return hub.SendReceipt{
			MessageID:    msgUID,
			ClientMsgID:  cid,
			AppliedMode:  hub.AppliedDeliveryStarted,
			Deduplicated: true,
		}, true
	}

	missedPeers := 0
	for i, hostID := range candidates {
		peer, ok := s.findPeerHost(hostID)
		if !ok {
			missedPeers++
			log.Printf("[warm-route] internal wake findPeerHost_miss bot=%s source=%s target=%s routeReason=%s stickyHost=%s",
				botID, fwdReq.Source, hostID, route.Reason, route.StickyHostID)
			continue
		}
		reason := route.Reason
		if stickyOfflineProbe && i == 0 {
			reason = "sticky_offline_probe"
		} else if i > 0 {
			reason = "device_order_fallback"
		}

		doAttempt := func(parentCtx context.Context, timeout time.Duration, bounded bool) (status int, raw []byte, sent, reused bool, callErr error) {
			var (
				callCtx context.Context
				cancel  context.CancelFunc
			)
			if bounded {
				callCtx, cancel = context.WithTimeout(parentCtx, timeout)
			} else {
				callCtx, cancel = context.WithCancel(parentCtx)
			}
			defer cancel()

			cli, base, tok, cleanup, derr := s.dialPeerHTTP(callCtx, peer, timeout)
			if derr != nil {
				return 0, nil, false, false, derr
			}
			defer cleanup()

			var wroteReq, connReused atomic.Bool
			trace := newWarmRouteTrace(&wroteReq, &connReused)
			endpoint := base + "/api/bots/" + url.PathEscape(botID) + "/message"
			httpReq, rerr := http.NewRequestWithContext(httptrace.WithClientTrace(callCtx, trace), http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
			if rerr != nil {
				return 0, nil, false, false, rerr
			}
			httpReq.Header.Set("Content-Type", "application/json")
			httpReq.Header.Set(headerPeerForwarded, "1")
			setPeerProtocolHeaders(httpReq.Header)
			if cid != "" {
				httpReq.Header.Set(HeaderIdempotencyKey, cid)
			}
			if tok != "" {
				httpReq.Header.Set("Authorization", "Bearer "+tok)
			}
			resp, herr := cli.Do(httpReq)
			if herr != nil {
				return 0, nil, wroteReq.Load(), connReused.Load(), herr
			}
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, warmRouteMaxRespBodyBytes))
			_ = resp.Body.Close()
			if readErr != nil {
				return resp.StatusCode, nil, true, connReused.Load(), readErr
			}
			return resp.StatusCode, body, true, connReused.Load(), nil
		}

		confirmSamePeer := func() (*harness.TurnResult, hub.SendReceipt, bool, error) {
			if !async || cid == "" || ctx.Err() != nil {
				return nil, hub.SendReceipt{}, false, nil
			}
			for attempt := 0; attempt < warmRouteAsyncConfirmMaxAttempts; attempt++ {
				s.evictPeerHTTP(peer)
				if attempt > 0 {
					if !sleepWithContext(ctx, s.warmConfirmBackoff()) {
						return nil, hub.SendReceipt{}, false, nil
					}
				}
				if receipt, ok := trySyncedClientMsgReceipt(peer.ID); ok {
					return nil, receipt, true, nil
				}
				if ctx.Err() != nil {
					return nil, hub.SendReceipt{}, false, nil
				}
				rStatus, rRaw, _, _, rErr := doAttempt(ctx, s.warmConfirmTimeout(), true)
				if rErr == nil && rStatus < 500 && rStatus != http.StatusNotFound && !isUpstreamAuthStatus(rStatus) {
					return parseSuccess(peer.ID, reason, rStatus, rRaw)
				}
				if receipt, ok := trySyncedClientMsgReceipt(peer.ID); ok {
					return nil, receipt, true, nil
				}
				if rErr == nil && (rStatus == http.StatusNotFound || isUpstreamAuthStatus(rStatus) || isPeerDrainingResponse(rStatus, rRaw)) {
					break
				}
			}
			return nil, hub.SendReceipt{}, false, nil
		}

		timeout := warmRouteSyncDialTimeout
		if async {
			timeout = s.warmAsyncTimeout()
		}
		status, raw, sent, reused, callErr := doAttempt(ctx, timeout, async)
		if callErr != nil && sent && reused && isStaleKeepAliveConnErr(callErr) && ctx.Err() == nil {
			log.Printf("[warm-route] internal wake stale keep-alive conn closed bot=%s source=%s target=%s; retrying once on fresh conn: %v",
				botID, fwdReq.Source, peer.ID, callErr)
			s.evictPeerHTTP(peer)
			status, raw, sent, _, callErr = doAttempt(ctx, timeout, async)
		}
		if callErr != nil {
			if !sent {
				log.Printf("[warm-route] internal wake forward failed before transmit bot=%s source=%s target=%s reason=%s: %v",
					botID, fwdReq.Source, peer.ID, reason, callErr)
				continue
			}
			log.Printf("[warm-route] internal wake ambiguous post-transmit failure bot=%s source=%s target=%s reason=%s: %v",
				botID, fwdReq.Source, peer.ID, reason, callErr)
			if receipt, ok := trySyncedClientMsgReceipt(peer.ID); ok {
				return nil, receipt, true, nil
			}
			if res, receipt, confirmed, cerr := confirmSamePeer(); confirmed {
				return res, receipt, true, cerr
			}
			return nil, hub.SendReceipt{}, true, fmt.Errorf("internal wake forwarded to warm host %q ended with an uncertain outcome: %w", peer.ID, callErr)
		}
		if status == http.StatusNotFound || isUpstreamAuthStatus(status) || isPeerDrainingResponse(status, raw) {
			log.Printf("[warm-route] internal wake target rejected pre-exec bot=%s source=%s target=%s status=%d",
				botID, fwdReq.Source, peer.ID, status)
			continue
		}
		if status >= 500 {
			log.Printf("[warm-route] internal wake target returned 5xx post-exec bot=%s source=%s target=%s status=%d",
				botID, fwdReq.Source, peer.ID, status)
			if receipt, ok := trySyncedClientMsgReceipt(peer.ID); ok {
				return nil, receipt, true, nil
			}
			if res, receipt, confirmed, cerr := confirmSamePeer(); confirmed {
				return res, receipt, true, cerr
			}
			return nil, hub.SendReceipt{}, true, fmt.Errorf("warm host %q returned status %d for internal wake", peer.ID, status)
		}
		return parseSuccess(peer.ID, reason, status, raw)
	}

	log.Printf("[warm-route] internal wake local fallback bot=%s source=%s (reason=all_candidates_failed routeReason=%s stickyHost=%s candidates=%d missedPeers=%d)",
		botID, fwdReq.Source, route.Reason, route.StickyHostID, len(candidates), missedPeers)
	return nil, hub.SendReceipt{}, false, nil
}
