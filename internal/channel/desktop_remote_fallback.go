package channel

import (
	"bot-hub/internal/desktop"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"github.com/jarvisluk/pebble-kit/paths"
	"time"
)

const (
	desktopHopHeader            = "X-Pebble-Desktop-Hop"
	defaultRemoteDesktopBaseURL = paths.DefaultLocalRemoteDesktopURL

	localPermCacheTTL       = 3 * time.Second
	remotePeerProbeCacheTTL = 3 * time.Second
	remotePeerProbeNegTTL   = 500 * time.Millisecond
	proxyBufferSize         = 32 << 10 // 32KB
)

// listDesktopPermissionsFunc is a package hook over desktop.ListPermissions for testing.
var listDesktopPermissionsFunc = desktop.ListPermissions

type remoteDesktopPeerInfo struct {
	Permissions struct {
		ScreenRecording bool `json:"screenRecording"`
		Accessibility   bool `json:"accessibility"`
	} `json:"permissions"`
}

// singleflightGroup deduplicates concurrent in-flight work for the same key.
type sfCall[V any] struct {
	done chan struct{}
	val  V
	err  error
}

type singleflightGroup[K comparable, V any] struct {
	mu    sync.Mutex
	calls map[K]*sfCall[V]
}

func (g *singleflightGroup[K, V]) Do(ctx context.Context, key K, fn func() (V, error)) (V, error, bool) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[K]*sfCall[V])
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-c.done:
			return c.val, c.err, true
		case <-ctx.Done():
			var zero V
			return zero, ctx.Err(), false
		}
	}
	c := &sfCall[V]{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()

	c.val, c.err = fn()
	return c.val, c.err, false
}

// localPermSnapshot caches the local TCC/desktop permission check result.
type localPermSnapshot struct {
	screenRecording bool
	accessibility   bool
	expiresAtNano   int64
	fnPtr           uintptr
}

type remotePeerProbeEntry struct {
	ok              bool
	screenRecording bool
	accessibility   bool
	expiresAtNano   int64
}

type pooledBufferPool struct {
	pool sync.Pool
}

func newPooledBufferPool() *pooledBufferPool {
	return &pooledBufferPool{
		pool: sync.Pool{
			New: func() any {
				b := make([]byte, proxyBufferSize)
				return &b
			},
		},
	}
}

func (p *pooledBufferPool) Get() []byte {
	bp := p.pool.Get().(*[]byte)
	return *bp
}

func (p *pooledBufferPool) Put(b []byte) {
	if cap(b) < proxyBufferSize {
		return
	}
	b = b[:proxyBufferSize]
	p.pool.Put(&b)
}

var (
	localPermCache atomic.Pointer[localPermSnapshot]
	localPermSF    singleflightGroup[uintptr, *localPermSnapshot]

	remotePeerProbeCache sync.Map // map[string]remotePeerProbeEntry
	remotePeerProbeSF    singleflightGroup[string, remotePeerProbeEntry]

	remoteDesktopTransport = &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   3 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        256,
		MaxIdleConnsPerHost: 128,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
		WriteBufferSize:     64 << 10,
		ReadBufferSize:      64 << 10,
	}

	remoteDesktopHTTPClient = &http.Client{
		Transport: remoteDesktopTransport,
	}

	remoteDesktopBufferPool = newPooledBufferPool()
	remoteDesktopProxies    sync.Map // map[string]*httputil.ReverseProxy keyed by baseURL
)

// InvalidateLocalDesktopPermissionsCache clears the cached local desktop permission snapshot.
func InvalidateLocalDesktopPermissionsCache() {
	localPermCache.Store(nil)
}

// InvalidateRemoteDesktopFallbackCache clears both local permission and remote peer probe caches.
func InvalidateRemoteDesktopFallbackCache() {
	localPermCache.Store(nil)
	remotePeerProbeCache.Range(func(k, _ any) bool {
		remotePeerProbeCache.Delete(k)
		return true
	})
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
	fn := listDesktopPermissionsFunc
	if fn == nil {
		return true, true
	}
	fnPtr := reflect.ValueOf(fn).Pointer()
	nowNano := time.Now().UnixNano()
	if snap := localPermCache.Load(); snap != nil && snap.fnPtr == fnPtr && nowNano < snap.expiresAtNano {
		return snap.screenRecording, snap.accessibility
	}
	snap, err, _ := localPermSF.Do(ctx, fnPtr, func() (*localPermSnapshot, error) {
		now := time.Now().UnixNano()
		if cur := localPermCache.Load(); cur != nil && cur.fnPtr == fnPtr && now < cur.expiresAtNano {
			return cur, nil
		}
		sr, ax := true, true
		resp, err := fn(context.WithoutCancel(ctx))
		if err == nil && resp != nil && len(resp.Items) > 0 {
			for _, it := range resp.Items {
				granted := strings.EqualFold(strings.TrimSpace(it.Status), "granted")
				switch strings.TrimSpace(it.ID) {
				case "screen_recording":
					sr = granted
				case "accessibility":
					ax = granted
				}
			}
		}
		next := &localPermSnapshot{
			screenRecording: sr,
			accessibility:   ax,
			expiresAtNano:   time.Now().Add(localPermCacheTTL).UnixNano(),
			fnPtr:           fnPtr,
		}
		localPermCache.Store(next)
		return next, nil
	})
	if err != nil || snap == nil {
		return true, true
	}
	return snap.screenRecording, snap.accessibility
}

func (s *HTTPServer) shouldFallbackToRemoteDesktop(ctx context.Context, requireScreen, requireAccessibility bool) bool {
	if !requireScreen && !requireAccessibility {
		return false
	}
	localScreen, localAX := s.localDesktopPermissionsGranted(ctx)
	return (requireScreen && !localScreen) || (requireAccessibility && !localAX)
}

func (s *HTTPServer) probeRemoteDesktopPeer(ctx context.Context, requireScreen, requireAccessibility bool) (string, bool) {
	baseURL := remoteDesktopFallbackBaseURL()
	if baseURL == "" {
		return "", false
	}
	nowNano := time.Now().UnixNano()
	if v, ok := remotePeerProbeCache.Load(baseURL); ok {
		entry := v.(remotePeerProbeEntry)
		if nowNano < entry.expiresAtNano {
			if !entry.ok {
				return "", false
			}
			if requireScreen && !entry.screenRecording {
				return "", false
			}
			if requireAccessibility && !entry.accessibility {
				return "", false
			}
			return baseURL, true
		}
	}

	entry, err, _ := remotePeerProbeSF.Do(ctx, baseURL, func() (remotePeerProbeEntry, error) {
		if v, ok := remotePeerProbeCache.Load(baseURL); ok {
			cur := v.(remotePeerProbeEntry)
			if time.Now().UnixNano() < cur.expiresAtNano {
				return cur, nil
			}
		}
		pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 1200*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(pctx, http.MethodGet, baseURL+"/api/info", nil)
		if err != nil {
			neg := remotePeerProbeEntry{ok: false, expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano()}
			remotePeerProbeCache.Store(baseURL, neg)
			return neg, nil
		}
		req.Header.Set(desktopHopHeader, "1")
		resp, err := remoteDesktopHTTPClient.Do(req)
		if err != nil {
			neg := remotePeerProbeEntry{ok: false, expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano()}
			remotePeerProbeCache.Store(baseURL, neg)
			return neg, nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			neg := remotePeerProbeEntry{ok: false, expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano()}
			remotePeerProbeCache.Store(baseURL, neg)
			return neg, nil
		}
		var info remoteDesktopPeerInfo
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
			neg := remotePeerProbeEntry{ok: false, expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano()}
			remotePeerProbeCache.Store(baseURL, neg)
			return neg, nil
		}
		res := remotePeerProbeEntry{
			ok:              true,
			screenRecording: info.Permissions.ScreenRecording,
			accessibility:   info.Permissions.Accessibility,
			expiresAtNano:   time.Now().Add(remotePeerProbeCacheTTL).UnixNano(),
		}
		remotePeerProbeCache.Store(baseURL, res)
		return res, nil
	})
	if err != nil || !entry.ok {
		return "", false
	}
	if requireScreen && !entry.screenRecording {
		return "", false
	}
	if requireAccessibility && !entry.accessibility {
		return "", false
	}
	return baseURL, true
}

func (s *HTTPServer) tryFallbackRemoteDesktopFrameRaw(ctx context.Context, r *http.Request, maxDim, quality int) ([]byte, bool) {
	return s.tryFallbackRemoteDesktopFrameRawWithHop(ctx, hasDesktopHopHeader(r), maxDim, quality)
}

func (s *HTTPServer) tryFallbackRemoteDesktopFrameRawWithHop(ctx context.Context, hasHop bool, maxDim, quality int) ([]byte, bool) {
	if hasHop {
		return nil, false
	}
	baseURL, ok := s.probeRemoteDesktopPeer(ctx, true, false)
	if !ok {
		return nil, false
	}
	q := url.Values{}
	q.Set("target", "local")
	if maxDim > 0 {
		q.Set("maxDim", strconv.Itoa(maxDim))
	}
	if quality > 0 {
		q.Set("quality", strconv.Itoa(quality))
	}
	fctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, baseURL+"/api/desktop/frame?"+q.Encode(), nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set(desktopHopHeader, "1")
	req.Header.Set("Accept", "image/jpeg")
	resp, err := remoteDesktopHTTPClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	return raw, true
}

func (s *HTTPServer) tryFallbackRemoteDesktopFrame(ctx context.Context, r *http.Request, maxDim, quality int) (desktop.FrameResult, bool) {
	raw, ok := s.tryFallbackRemoteDesktopFrameRaw(ctx, r, maxDim, quality)
	if !ok {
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
	ictx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ictx, http.MethodPost, baseURL+"/api/desktop/input?target=local", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(desktopHopHeader, "1")
	resp, err := remoteDesktopHTTPClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func getRemoteDesktopReverseProxy(baseURL string) (*httputil.ReverseProxy, error) {
	if v, ok := remoteDesktopProxies.Load(baseURL); ok {
		return v.(*httputil.ReverseProxy), nil
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	proxy := &httputil.ReverseProxy{
		Transport:     remoteDesktopTransport,
		FlushInterval: -1,
		BufferPool:    remoteDesktopBufferPool,
		Director: func(out *http.Request) {
			out.URL.Scheme = parsed.Scheme
			out.URL.Host = parsed.Host
			out.Host = parsed.Host
			out.Header.Set(desktopHopHeader, "1")
			out.Header.Set("Origin", baseURL)
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			writeJSON(rw, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("remote desktop fallback error: %v", err)})
		},
	}
	actual, _ := remoteDesktopProxies.LoadOrStore(baseURL, proxy)
	return actual.(*httputil.ReverseProxy), nil
}

func (s *HTTPServer) proxyToRemoteDesktop(w http.ResponseWriter, r *http.Request, baseURL, upstreamPath string) bool {
	if hasDesktopHopHeader(r) {
		return false
	}
	proxy, err := getRemoteDesktopReverseProxy(baseURL)
	if err != nil {
		return false
	}
	outReq := r
	if upstreamPath != "" && r.URL.Path != upstreamPath {
		rCopy := *r
		uCopy := *r.URL
		uCopy.Path = upstreamPath
		rCopy.URL = &uCopy
		outReq = &rCopy
	}
	proxy.ServeHTTP(w, outReq)
	return true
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
	if !s.shouldFallbackToRemoteDesktop(r.Context(), requireScreen, requireAccessibility) {
		return false
	}
	baseURL, ok := s.probeRemoteDesktopPeer(r.Context(), requireScreen, requireAccessibility)
	if !ok {
		return false
	}
	return s.proxyToRemoteDesktop(w, r, baseURL, upstreamPath)
}
