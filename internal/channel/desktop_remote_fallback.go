package channel

import (
	"bot-hub/internal/desktop"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	desktopHopHeader            = "X-Pebble-Desktop-Hop"
	defaultRemoteDesktopBaseURL = "http://127.0.0.1:7890"
)

type remoteDesktopPeerInfo struct {
	Permissions struct {
		ScreenRecording bool `json:"screenRecording"`
		Accessibility   bool `json:"accessibility"`
	} `json:"permissions"`
}

func remoteDesktopFallbackBaseURL() string {
	if raw := strings.TrimSpace(os.Getenv("PEBBLE_REMOTE_DESKTOP_URL")); raw != "" {
		if strings.EqualFold(raw, "off") || strings.EqualFold(raw, "none") || strings.EqualFold(raw, "disabled") {
			return ""
		}
		return strings.TrimRight(raw, "/")
	}
	return defaultRemoteDesktopBaseURL
}

func hasDesktopHopHeader(r *http.Request) bool {
	return r != nil && strings.TrimSpace(r.Header.Get(desktopHopHeader)) != ""
}

func (s *HTTPServer) localDesktopPermissionsGranted(ctx context.Context) (screenRecording, accessibility bool) {
	resp, err := desktop.ListPermissions(ctx)
	if err != nil || resp == nil || len(resp.Items) == 0 {
		return true, true
	}
	screenRecording = true
	accessibility = true
	for _, it := range resp.Items {
		granted := strings.EqualFold(strings.TrimSpace(it.Status), "granted")
		switch strings.TrimSpace(it.ID) {
		case "screen_recording":
			screenRecording = granted
		case "accessibility":
			accessibility = granted
		}
	}
	return screenRecording, accessibility
}

func (s *HTTPServer) probeRemoteDesktopPeer(ctx context.Context, requireScreen, requireAccessibility bool) (string, bool) {
	baseURL := remoteDesktopFallbackBaseURL()
	if baseURL == "" {
		return "", false
	}
	pctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, baseURL+"/api/info", nil)
	if err != nil {
		return "", false
	}
	req.Header.Set(desktopHopHeader, "1")
	resp, err := (&http.Client{Timeout: 1200 * time.Millisecond}).Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var info remoteDesktopPeerInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
		return "", false
	}
	if requireScreen && !info.Permissions.ScreenRecording {
		return "", false
	}
	if requireAccessibility && !info.Permissions.Accessibility {
		return "", false
	}
	return baseURL, true
}

func (s *HTTPServer) tryFallbackRemoteDesktopFrame(ctx context.Context, r *http.Request, maxDim, quality int) (desktop.FrameResult, bool) {
	if hasDesktopHopHeader(r) {
		return desktop.FrameResult{}, false
	}
	baseURL, ok := s.probeRemoteDesktopPeer(ctx, true, false)
	if !ok {
		return desktop.FrameResult{}, false
	}
	q := url.Values{}
	q.Set("target", "local")
	if maxDim > 0 {
		q.Set("maxDim", strconv.Itoa(maxDim))
	}
	if quality > 0 {
		q.Set("quality", strconv.Itoa(quality))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/desktop/frame?"+q.Encode(), nil)
	if err != nil {
		return desktop.FrameResult{}, false
	}
	req.Header.Set(desktopHopHeader, "1")
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return desktop.FrameResult{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return desktop.FrameResult{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil || len(raw) == 0 {
		return desktop.FrameResult{}, false
	}
	return desktop.FrameResult{
		JPEGBase64: base64.StdEncoding.EncodeToString(raw),
	}, true
}

func (s *HTTPServer) tryFallbackRemoteDesktopInput(ctx context.Context, r *http.Request, ev desktop.UnifiedInput) bool {
	if hasDesktopHopHeader(r) {
		return false
	}
	baseURL, ok := s.probeRemoteDesktopPeer(ctx, false, true)
	if !ok {
		return false
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/desktop/input?target=local", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(desktopHopHeader, "1")
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (s *HTTPServer) tryProxyLocalDesktopWSToRemoteDesktop(w http.ResponseWriter, r *http.Request, upstreamPath string, requireScreen, requireAccessibility bool) bool {
	if hasDesktopHopHeader(r) {
		return false
	}
	target := s.resolveDesktopTarget(r, "")
	spec := desktop.ParseTarget(target)
	if !spec.IsLocalFor(s.selfHostID()) || spec.VirtualSlot != "" {
		return false
	}
	localScreen, localAX := s.localDesktopPermissionsGranted(r.Context())
	needFallback := (requireScreen && !localScreen) || (requireAccessibility && !localAX)
	if !needFallback {
		return false
	}
	baseURL, ok := s.probeRemoteDesktopPeer(r.Context(), requireScreen, requireAccessibility)
	if !ok {
		return false
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Director: func(out *http.Request) {
			out.URL.Scheme = parsed.Scheme
			out.URL.Host = parsed.Host
			out.Host = parsed.Host
			out.URL.Path = upstreamPath
			out.URL.RawQuery = r.URL.RawQuery
			out.Header.Set(desktopHopHeader, "1")
			out.Header.Set("Origin", baseURL)
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			writeJSON(rw, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("remote desktop fallback error: %v", err)})
		},
	}
	proxy.ServeHTTP(w, r)
	return true
}
