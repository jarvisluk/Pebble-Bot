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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/jarvisluk/pebble-kit/paths"
)

const (
	desktopHopHeader              = "X-Pebble-Desktop-Hop"
	remoteDesktopLocalTokenHeader = "X-Pebble-Local-Token"
	defaultRemoteDesktopBaseURL   = paths.DefaultLocalRemoteDesktopURL

	localPermCacheTTL          = 3 * time.Second
	remotePeerProbeCacheTTL    = 3 * time.Second
	remotePeerProbeNegTTL      = 500 * time.Millisecond
	remoteDesktopLocalTokenTTL = 5 * time.Second
	proxyBufferSize            = 32 << 10 // 32KB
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

type lastRemotePeerProbeEntry struct {
	envRaw  string
	baseURL string
	entry   remotePeerProbeEntry
}

var (
	localPermCache atomic.Pointer[localPermSnapshot]
	localPermSF    singleflightGroup[uintptr, *localPermSnapshot]

	remotePeerProbeCache sync.Map // map[string]remotePeerProbeEntry
	remotePeerProbeSF    singleflightGroup[string, remotePeerProbeEntry]
	lastRemotePeerProbe  atomic.Pointer[lastRemotePeerProbeEntry]

	parsedRemoteDesktopURLs sync.Map // map[string]*url.URL

	desktopHopHeaderSlice = []string{"1"}
	jsonCTHeaderSlice     = []string{"application/json"}
	jpegAcceptHeaderSlice = []string{"image/jpeg"}

	remoteDesktopDialer = &net.Dialer{
		Timeout:   3 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	remoteDesktopTransport = &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := remoteDesktopDialer.DialContext(ctx, network, addr)
			if err == nil {
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.SetNoDelay(true)
				}
			}
			return conn, err
		},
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

	remoteDesktopLocalTokenAtomic atomic.Pointer[remoteDesktopLocalTokenCacheEntry]
	remoteDesktopLocalTokenMu     sync.Mutex
)

type remoteDesktopLocalTokenCacheEntry struct {
	envPath       string
	path          string
	mtimeNano     int64
	size          int64
	token         string
	tokenHeader   []string
	expiresAtNano int64
}

func remoteDesktopLocalTokenPath() string {
	if envPath := strings.TrimSpace(os.Getenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE")); envPath != "" {
		return envPath
	}
	dir := strings.TrimSpace(paths.PebbleRemoteDesktopDataDir())
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			dir = filepath.Join(home, ".pebble-remote-desktop")
		}
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "local-session.token")
}

func readRemoteDesktopLocalToken(forceRefresh bool) string {
	envPath := os.Getenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE")
	nowNano := time.Now().UnixNano()
	if !forceRefresh {
		if snap := remoteDesktopLocalTokenAtomic.Load(); snap != nil && snap.envPath == envPath && nowNano < snap.expiresAtNano {
			return snap.token
		}
	}

	tokenPath := strings.TrimSpace(envPath)
	if tokenPath == "" {
		tokenPath = remoteDesktopLocalTokenPath()
	}
	if tokenPath == "" {
		return ""
	}

	remoteDesktopLocalTokenMu.Lock()
	defer remoteDesktopLocalTokenMu.Unlock()

	if !forceRefresh {
		if snap := remoteDesktopLocalTokenAtomic.Load(); snap != nil && snap.envPath == envPath && nowNano < snap.expiresAtNano {
			return snap.token
		}
	}

	info, err := os.Stat(tokenPath)
	if err != nil {
		remoteDesktopLocalTokenAtomic.Store(&remoteDesktopLocalTokenCacheEntry{
			envPath:       envPath,
			path:          tokenPath,
			expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano(),
		})
		return ""
	}
	mtimeNano, size := info.ModTime().UnixNano(), info.Size()
	if !forceRefresh {
		if snap := remoteDesktopLocalTokenAtomic.Load(); snap != nil &&
			snap.envPath == envPath &&
			snap.path == tokenPath &&
			snap.mtimeNano == mtimeNano &&
			snap.size == size {
			refreshed := *snap
			refreshed.expiresAtNano = time.Now().Add(remoteDesktopLocalTokenTTL).UnixNano()
			remoteDesktopLocalTokenAtomic.Store(&refreshed)
			return refreshed.token
		}
	}
	raw, err := os.ReadFile(tokenPath)
	if err != nil {
		return ""
	}
	tok := strings.TrimSpace(string(raw))
	var hdr []string
	if tok != "" {
		hdr = []string{tok}
	}
	remoteDesktopLocalTokenAtomic.Store(&remoteDesktopLocalTokenCacheEntry{
		envPath:       envPath,
		path:          tokenPath,
		mtimeNano:     mtimeNano,
		size:          size,
		token:         tok,
		tokenHeader:   hdr,
		expiresAtNano: time.Now().Add(remoteDesktopLocalTokenTTL).UnixNano(),
	})
	return tok
}

func newRemoteDesktopRequest(ctx context.Context, method, baseURL, path, rawQuery string, bodyBytes []byte) (*http.Request, error) {
	var parsed *url.URL
	if v, ok := parsedRemoteDesktopURLs.Load(baseURL); ok {
		parsed = v.(*url.URL)
	} else if u, err := url.Parse(baseURL); err == nil {
		actual, _ := parsedRemoteDesktopURLs.LoadOrStore(baseURL, u)
		parsed = actual.(*url.URL)
	}
	if parsed != nil {
		u := *parsed
		u.Path = path
		u.RawPath = ""
		u.RawQuery = rawQuery
		req := (&http.Request{
			Method:     method,
			URL:        &u,
			Proto:      "HTTP/1.1",
			ProtoMajor: 1,
			ProtoMinor: 1,
			Header:     make(http.Header, 4),
			Host:       u.Host,
		}).WithContext(ctx)
		if len(bodyBytes) > 0 {
			req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			req.ContentLength = int64(len(bodyBytes))
			b := bodyBytes
			req.GetBody = func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(b)), nil
			}
		}
		return req, nil
	}
	targetURL := baseURL + path
	if rawQuery != "" {
		targetURL += "?" + rawQuery
	}
	var reqBody io.Reader
	if len(bodyBytes) > 0 {
		reqBody = bytes.NewReader(bodyBytes)
	}
	return http.NewRequestWithContext(ctx, method, targetURL, reqBody)
}

func applyRemoteDesktopLocalToken(req *http.Request, tok string) {
	if req == nil {
		return
	}
	if tok != "" {
		req.Header.Set(remoteDesktopLocalTokenHeader, tok)
	} else {
		req.Header.Del(remoteDesktopLocalTokenHeader)
	}
}

func doRemoteDesktopRequest(buildReq func(token string) (*http.Request, error)) (*http.Response, error) {
	tok := readRemoteDesktopLocalToken(false)
	req, err := buildReq(tok)
	if err != nil {
		return nil, err
	}
	resp, err := remoteDesktopHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		if fresh := readRemoteDesktopLocalToken(true); fresh != "" && fresh != tok {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			_ = resp.Body.Close()
			retryReq, rerr := buildReq(fresh)
			if rerr != nil {
				return nil, rerr
			}
			return remoteDesktopHTTPClient.Do(retryReq)
		}
	}
	return resp, nil
}

type remoteDesktopAuthTransport struct {
	base http.RoundTripper
}

func (t *remoteDesktopAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if !isUpstreamAuthStatus(resp.StatusCode) {
		return resp, nil
	}
	prevTok := req.Header.Get(remoteDesktopLocalTokenHeader)
	if fresh := readRemoteDesktopLocalToken(true); fresh != "" && fresh != prevTok && canRetryRemoteDesktopRequest(req) {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		retryReq := req.Clone(req.Context())
		if req.GetBody != nil {
			body, berr := req.GetBody()
			if berr != nil {
				return nil, berr
			}
			retryReq.Body = body
		}
		applyRemoteDesktopLocalToken(retryReq, fresh)
		resp, err = t.base.RoundTrip(retryReq)
		if err != nil {
			return nil, err
		}
		if !isUpstreamAuthStatus(resp.StatusCode) {
			return resp, nil
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()
	payload, _ := json.Marshal(map[string]any{
		"error":     "local remote-desktop authentication failed",
		"code":      ErrCodePeerTokenMismatch,
		"retryable": true,
	})
	hdr := make(http.Header)
	hdr.Set("Content-Type", "application/json")
	hdr.Set(HeaderPebbleErrorCode, ErrCodePeerTokenMismatch)
	hdr.Set("Content-Length", strconv.Itoa(len(payload)))
	return &http.Response{
		StatusCode:    http.StatusBadGateway,
		Status:        fmt.Sprintf("%d %s", http.StatusBadGateway, http.StatusText(http.StatusBadGateway)),
		Proto:         resp.Proto,
		ProtoMajor:    resp.ProtoMajor,
		ProtoMinor:    resp.ProtoMinor,
		Header:        hdr,
		Body:          io.NopCloser(bytes.NewReader(payload)),
		ContentLength: int64(len(payload)),
		Request:       req,
	}, nil
}

func canRetryRemoteDesktopRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

// InvalidateLocalDesktopPermissionsCache clears the cached local desktop permission snapshot.
func InvalidateLocalDesktopPermissionsCache() {
	localPermCache.Store(nil)
}

// InvalidateRemoteDesktopFallbackCache clears both local permission and remote peer probe caches.
func InvalidateRemoteDesktopFallbackCache() {
	localPermCache.Store(nil)
	lastRemotePeerProbe.Store(nil)
	remotePeerProbeCache.Range(func(k, _ any) bool {
		remotePeerProbeCache.Delete(k)
		return true
	})
	remoteDesktopLocalTokenAtomic.Store(nil)
}

func markRemoteDesktopPeerDown(baseURL string) {
	if baseURL == "" {
		return
	}
	neg := remotePeerProbeEntry{
		ok:            false,
		expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano(),
	}
	remotePeerProbeCache.Store(baseURL, neg)
	lastRemotePeerProbe.Store(&lastRemotePeerProbeEntry{
		envRaw:  os.Getenv("PEBBLE_REMOTE_DESKTOP_URL"),
		baseURL: baseURL,
		entry:   neg,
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
	fnPtr := *(*uintptr)(unsafe.Pointer(&fn))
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
			plat := strings.TrimSpace(resp.Platform)
			if plat == "" || strings.EqualFold(plat, "darwin") {
				for _, it := range resp.Items {
					st := strings.TrimSpace(it.Status)
					granted := strings.EqualFold(st, "granted") ||
						strings.EqualFold(st, "not_required") ||
						strings.EqualFold(st, "unsupported")
					switch strings.TrimSpace(it.ID) {
					case "screen_recording":
						sr = granted
					case "accessibility":
						ax = granted
					}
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
	envRaw := os.Getenv("PEBBLE_REMOTE_DESKTOP_URL")
	nowNano := time.Now().UnixNano()
	if last := lastRemotePeerProbe.Load(); last != nil && last.envRaw == envRaw && nowNano < last.entry.expiresAtNano {
		if !last.entry.ok || last.baseURL == "" {
			return "", false
		}
		if requireScreen && !last.entry.screenRecording {
			return "", false
		}
		if requireAccessibility && !last.entry.accessibility {
			return "", false
		}
		return last.baseURL, true
	}

	baseURL := remoteDesktopFallbackBaseURL()
	if baseURL == "" {
		return "", false
	}
	if v, ok := remotePeerProbeCache.Load(baseURL); ok {
		entry := v.(remotePeerProbeEntry)
		if nowNano < entry.expiresAtNano {
			lastRemotePeerProbe.Store(&lastRemotePeerProbeEntry{envRaw: envRaw, baseURL: baseURL, entry: entry})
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
		resp, err := doRemoteDesktopRequest(func(tok string) (*http.Request, error) {
			req, rerr := newRemoteDesktopRequest(pctx, http.MethodGet, baseURL, "/api/info", "", nil)
			if rerr != nil {
				return nil, rerr
			}
			req.Header[desktopHopHeader] = desktopHopHeaderSlice
			applyRemoteDesktopLocalToken(req, tok)
			return req, nil
		})
		if err != nil {
			neg := remotePeerProbeEntry{ok: false, expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano()}
			remotePeerProbeCache.Store(baseURL, neg)
			lastRemotePeerProbe.Store(&lastRemotePeerProbeEntry{envRaw: envRaw, baseURL: baseURL, entry: neg})
			return neg, nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			neg := remotePeerProbeEntry{ok: false, expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano()}
			remotePeerProbeCache.Store(baseURL, neg)
			lastRemotePeerProbe.Store(&lastRemotePeerProbeEntry{envRaw: envRaw, baseURL: baseURL, entry: neg})
			return neg, nil
		}
		var info remoteDesktopPeerInfo
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
			neg := remotePeerProbeEntry{ok: false, expiresAtNano: time.Now().Add(remotePeerProbeNegTTL).UnixNano()}
			remotePeerProbeCache.Store(baseURL, neg)
			lastRemotePeerProbe.Store(&lastRemotePeerProbeEntry{envRaw: envRaw, baseURL: baseURL, entry: neg})
			return neg, nil
		}
		res := remotePeerProbeEntry{
			ok:              true,
			screenRecording: info.Permissions.ScreenRecording,
			accessibility:   info.Permissions.Accessibility,
			expiresAtNano:   time.Now().Add(remotePeerProbeCacheTTL).UnixNano(),
		}
		remotePeerProbeCache.Store(baseURL, res)
		lastRemotePeerProbe.Store(&lastRemotePeerProbeEntry{envRaw: envRaw, baseURL: baseURL, entry: res})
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
	raw, ok, _ := s.tryFallbackRemoteDesktopFrameRawWithHop(ctx, hasDesktopHopHeader(r), maxDim, quality)
	return raw, ok
}

func (s *HTTPServer) tryFallbackRemoteDesktopFrameRawWithHop(ctx context.Context, hasHop bool, maxDim, quality int) ([]byte, bool, error) {
	if hasHop {
		return nil, false, nil
	}
	baseURL, ok := s.probeRemoteDesktopPeer(ctx, true, false)
	if !ok {
		return nil, false, nil
	}
	var qBuf [96]byte
	qb := append(qBuf[:0], "target=local"...)
	if maxDim > 0 {
		qb = append(qb, "&maxDim="...)
		qb = strconv.AppendInt(qb, int64(maxDim), 10)
	}
	if quality > 0 {
		qb = append(qb, "&quality="...)
		qb = strconv.AppendInt(qb, int64(quality), 10)
	}
	rawQuery := string(qb)
	fctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := doRemoteDesktopRequest(func(tok string) (*http.Request, error) {
		req, rerr := newRemoteDesktopRequest(fctx, http.MethodGet, baseURL, "/api/desktop/frame", rawQuery, nil)
		if rerr != nil {
			return nil, rerr
		}
		req.Header[desktopHopHeader] = desktopHopHeaderSlice
		req.Header["Accept"] = jpegAcceptHeaderSlice
		applyRemoteDesktopLocalToken(req, tok)
		return req, nil
	})
	if err != nil {
		if ctx.Err() == nil {
			markRemoteDesktopPeerDown(baseURL)
		}
		return nil, false, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		var errPayload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if json.Unmarshal(errBody, &errPayload) == nil {
			code := strings.ToLower(strings.TrimSpace(errPayload.Code))
			msg := strings.TrimSpace(errPayload.Error)
			switch code {
			case ErrCodeScreenLocked:
				if msg != "" {
					return nil, false, fmt.Errorf("%w: %s", desktop.ErrScreenLocked, msg)
				}
				return nil, false, desktop.ErrScreenLocked
			case ErrCodeDisplayAsleep:
				if msg != "" {
					return nil, false, fmt.Errorf("%w: %s", desktop.ErrDisplayAsleep, msg)
				}
				return nil, false, desktop.ErrDisplayAsleep
			case ErrCodeScreenRecordingDenied:
				if msg != "" {
					return nil, false, fmt.Errorf("%w: %s", desktop.ErrScreenRecordingDenied, msg)
				}
				return nil, false, desktop.ErrScreenRecordingDenied
			}
		}
		return nil, false, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil || len(raw) == 0 {
		return nil, false, nil
	}
	return raw, true, nil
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
	resp, err := doRemoteDesktopRequest(func(tok string) (*http.Request, error) {
		req, rerr := newRemoteDesktopRequest(ictx, http.MethodPost, baseURL, "/api/desktop/input", "target=local", payload)
		if rerr != nil {
			return nil, rerr
		}
		req.Header["Content-Type"] = jsonCTHeaderSlice
		req.Header[desktopHopHeader] = desktopHopHeaderSlice
		applyRemoteDesktopLocalToken(req, tok)
		return req, nil
	})
	if err != nil {
		if ctx.Err() == nil {
			markRemoteDesktopPeerDown(baseURL)
		}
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
		Transport:     &remoteDesktopAuthTransport{base: remoteDesktopTransport},
		FlushInterval: -1,
		BufferPool:    remoteDesktopBufferPool,
		Director: func(out *http.Request) {
			out.URL.Scheme = parsed.Scheme
			out.URL.Host = parsed.Host
			out.Host = parsed.Host
			out.Header.Del("Authorization")
			out.Header.Del("Cookie")
			out.Header.Set(desktopHopHeader, "1")
			out.Header.Set("Origin", baseURL)
			applyRemoteDesktopLocalToken(out, readRemoteDesktopLocalToken(false))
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
	if s.v2LocalHooks != nil || hasDesktopHopHeader(r) {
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
