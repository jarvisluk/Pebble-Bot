package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bytes"
	"context"
	"encoding/json"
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
	warmRouteAttachTimeout    = 20 * time.Second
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

func (s *HTTPServer) forwardAttachmentsToPeer(ctx context.Context, peer config.SyncPeerConfig, botID string, mediaIDs []string) ([]string, error) {
	if len(mediaIDs) == 0 {
		return nil, nil
	}
	upCtx, cancel := context.WithTimeout(ctx, warmRouteAttachTimeout)
	defer cancel()

	cli, base, tok, cleanup, err := s.dialPeerHTTP(upCtx, peer, warmRouteAttachTimeout)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	endpoint := base + "/api/bots/" + url.PathEscape(botID) + "/attachments"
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
		f, err := os.Open(filePath)
		if err != nil {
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
			return nil, err
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if rerr != nil {
			return nil, rerr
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
		out = append(out, strings.TrimSpace(uploaded.Media.ID))
	}
	return out, nil
}

func (s *HTTPServer) tryForwardWarmBotMessage(w http.ResponseWriter, r *http.Request, botID string, req messageReq) bool {
	if s == nil || s.hub == nil || isPeerForwardedRequest(r) || !shouldRouteBotMessageToWarmHost(req) {
		return false
	}
	route := s.hub.ResolveWarmCacheRoute(botID)
	if route.TargetHostID == "" {
		return false
	}
	peer, ok := s.findPeerHost(route.TargetHostID)
	if !ok {
		return false
	}

	fwdReq := req
	if len(req.MediaIDs) > 0 {
		remoteIDs, err := s.forwardAttachmentsToPeer(r.Context(), peer, botID, req.MediaIDs)
		if err != nil {
			log.Printf("[warm-route] attachment forward failed for bot=%s target=%s (falling back to local): %v", botID, peer.ID, err)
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
		log.Printf("[warm-route] dial failed for bot=%s target=%s reason=%s (falling back to local): %v", botID, peer.ID, route.Reason, err)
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
		log.Printf("[warm-route] forward failed for bot=%s target=%s reason=%s (falling back to local): %v", botID, peer.ID, route.Reason, err)
		return false
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, warmRouteMaxRespBodyBytes))
	_ = resp.Body.Close()
	if rerr != nil {
		log.Printf("[warm-route] read response failed for bot=%s target=%s (falling back to local): %v", botID, peer.ID, rerr)
		return false
	}

	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
		log.Printf("[warm-route] target rejected bot=%s target=%s status=%d (falling back to local)", botID, peer.ID, resp.StatusCode)
		return false
	}

	log.Printf("[warm-route] routed bot=%s -> %s (reason=%s idle=%ds ttl=%ds status=%d)", botID, peer.ID, route.Reason, route.IdleSec, route.WarmTTLSec, resp.StatusCode)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(headerWarmRoutedHost, peer.ID)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
	return true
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
	peer, ok := s.findPeerHost(remoteHost)
	if !ok {
		return false
	}

	callCtx, cancel := context.WithTimeout(r.Context(), warmRouteControlTimeout)
	defer cancel()

	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, warmRouteControlTimeout)
	if err != nil {
		return false
	}
	defer cleanup()

	var reader io.Reader
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			return false
		}
		reader = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequestWithContext(callCtx, method, base+endpointPath, reader)
	if err != nil {
		return false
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
		return false
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if rerr != nil || resp.StatusCode >= 500 {
		return false
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(headerWarmRoutedHost, peer.ID)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
	return true
}
