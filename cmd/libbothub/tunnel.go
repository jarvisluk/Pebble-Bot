package main

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type tunnelResp struct {
	URL         string `json:"url,omitempty"`
	Token       string `json:"token,omitempty"`
	MatchedLink string `json:"matchedLink,omitempty"`
	Error       string `json:"error,omitempty"`
	ErrorCode   string `json:"errorCode,omitempty"`
	Detail      string `json:"detail,omitempty"`
	PeerID      string `json:"peerId,omitempty"`
	Retryable   bool   `json:"retryable,omitempty"`
	HTTPStatus  int    `json:"httpStatus,omitempty"`
}

func isTimeoutLikeError(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "context deadline exceeded") ||
		strings.Contains(lower, "deadline exceeded") ||
		strings.Contains(lower, "i/o timeout") ||
		strings.Contains(lower, "timed out")
}

func classifyTunnelErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var ae *raceAggregateError
	if errors.As(err, &ae) && strings.TrimSpace(ae.Code) != "" {
		return ae.Code
	}
	if errors.Is(err, context.Canceled) {
		return errCodeTunnelTransient
	}
	if isTimeoutLikeError(err) {
		return errCodeTunnelTimeout
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "no valid tunnel race candidates") ||
		strings.Contains(lower, "no dialable tunnel candidates") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "no route to host") ||
		strings.Contains(lower, "network is unreachable") ||
		strings.Contains(lower, "host is down") ||
		strings.Contains(lower, "server unreachable") {
		return errCodeTunnelUnreachable
	}
	return errCodeTunnelTransient
}

func tunnelRespFromError(err error) tunnelResp {
	if err == nil {
		return tunnelResp{}
	}
	raw := err.Error()
	var pe *raceProbeError
	if errors.As(err, &pe) {
		return tunnelResp{
			Error:      raw,
			ErrorCode:  pe.Code,
			Detail:     raw,
			PeerID:     pe.PeerID,
			Retryable:  pe.Retryable,
			HTTPStatus: pe.HTTPStatus,
		}
	}
	retryable := !errors.Is(err, context.Canceled)
	return tunnelResp{
		Error:     raw,
		ErrorCode: classifyTunnelErrorCode(err),
		Detail:    raw,
		Retryable: retryable,
	}
}

var (
	tunnelOpMu      sync.Mutex
	tunnelMu        sync.Mutex
	tunnelGen       uint64
	connecting      context.CancelFunc
	connectingIsTS  bool
	active          *tunnelInstance
	tunnelConnectFn = tunnel.Connect
	meshIdentityOnce sync.Once
	meshIdentityVal  *mesh.Identity
	meshConnectFn    = func(ctx context.Context, rawLink string) (func(context.Context) (net.Conn, error), func() error, error) {
		return tunnel.ConnectMesh(ctx, rawLink, tunnel.MeshTransportOptions{Identity: sharedMeshIdentity()})
	}
)

func sharedMeshIdentity() *mesh.Identity {
	meshIdentityOnce.Do(func() {
		if id, err := mesh.GenerateIdentity(); err == nil {
			meshIdentityVal = id
		}
	})
	return meshIdentityVal
}

type tunnelInstance struct {
	ctx             context.Context
	cancel          context.CancelFunc
	done            chan struct{}
	url, token      string
	peerID          string
	matchedLink     string
	preJoinReusable bool
	updateToken     func(string)
	isTailscale     bool
	tr              *tunnel.AdaptiveTransport
}

func tryReusePreJoinMeshTunnel(targetPeerID, newToken string) (string, string, string, bool) {
	targetPeerID = strings.TrimSpace(targetPeerID)
	newToken = strings.TrimSpace(newToken)
	if targetPeerID == "" || newToken == "" {
		return "", "", "", false
	}
	tunnelMu.Lock()
	defer tunnelMu.Unlock()
	if active == nil || active.isTailscale || !active.preJoinReusable || active.peerID == "" || !strings.EqualFold(active.peerID, targetPeerID) {
		return "", "", "", false
	}
	if active.ctx != nil && active.ctx.Err() != nil {
		return "", "", "", false
	}
	select {
	case <-active.done:
		return "", "", "", false
	default:
	}
	if active.updateToken != nil {
		active.updateToken(newToken)
	}
	active.token = newToken
	active.preJoinReusable = false
	return active.url, newToken, active.matchedLink, true
}

func isLoopbackHost(rawHost string) bool {
	host := strings.TrimSpace(rawHost)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
func isWorkspaceRawFilePath(p string) bool {
	if !strings.HasPrefix(p, "/api/bots/") || !strings.HasSuffix(p, "/files/raw") {
		return false
	}
	mid := strings.TrimPrefix(p, "/api/bots/")
	mid = strings.TrimSuffix(mid, "/files/raw")
	return mid != "" && !strings.Contains(mid, "/")
}
func hasCallerAuth(r *http.Request, expectedToken string) bool {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
		if provided := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")); provided != "" {
			if expectedToken == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) == 1 {
				return true
			}
		}
	}
	return zzPick((r.Method == http.MethodGet || r.Method == http.MethodHead) && isWorkspaceRawFilePath(r.URL.Path) && strings.TrimSpace(r.URL.Query().Get("ticket")) != "" || r.URL.Path == "/api/mesh/join" && r.Method == http.MethodPost || r.URL.Path == "/api/mesh/join-requests" && r.Method == http.MethodPost || r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/mesh/join-requests/"), true, false)
}

type proxyBufPool struct {
	pool sync.Pool
}

func (p *proxyBufPool) Get() []byte {
	if v := p.pool.Get(); v != nil {
		if b, ok := v.(*[]byte); ok && len(*b) > 0 {
			return *b
		}
	}
	return make([]byte, 128*1024)
}
func (p *proxyBufPool) Put(b []byte) {
	if cap(b) < 128*1024 {
		return
	}
	buf := b[:128*1024]
	p.pool.Put(&buf)
}

type lowLatencyLoopbackListener struct {
	net.Listener
}

func (l lowLatencyLoopbackListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetReadBuffer(512 * 1024)
		_ = tc.SetWriteBuffer(512 * 1024)
	}
	return c, nil
}
func newTunnelProxyHandler(dial func(context.Context) (net.Conn, error), expectedToken string) (http.Handler, *tunnel.AdaptiveTransport, func(string)) {
	var tokenMu sync.RWMutex
	activeToken := strings.TrimSpace(expectedToken)
	setToken := func(tok string) {
		if trimmed := strings.TrimSpace(tok); trimmed != "" {
			tokenMu.Lock()
			activeToken = trimmed
			tokenMu.Unlock()
		}
	}
	tr := tunnel.NewAdaptiveTransport(dial, tunnel.AdaptiveTransportOptions{
		MaxIdleConnsPerHost:    16,
		IdleConnTimeout:        40 * time.Second,
		AllowDirectMeshUpgrade: true,
	})
	rp := &httputil.ReverseProxy{
		Transport: tr, FlushInterval: -1, BufferPool: &proxyBufPool{},
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", "127.0.0.1:3789", "127.0.0.1:3789"
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, proxyErr error) {
			if errors.Is(proxyErr, context.Canceled) || r.Context().Err() != nil {
				return
			}
			status := http.StatusBadGateway
			code := "tunnel_bad_gateway"
			msg := "tunnel connection interrupted; please retry"
			var ne net.Error
			if errors.Is(proxyErr, context.DeadlineExceeded) || (errors.As(proxyErr, &ne) && ne.Timeout()) || strings.Contains(strings.ToLower(proxyErr.Error()), "timeout") {
				status = http.StatusGatewayTimeout
				code = "tunnel_timeout"
				msg = "tunnel connection timed out; please retry"
			}
			log.Printf("[libbothub] proxy error %s %s status=%d code=%s: %v", r.Method, r.URL.Path, status, code, proxyErr)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Pebble-Error-Code", errCodeTunnelTransient)
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": msg, "code": code, "retryable": true})
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp == nil || resp.Request == nil || resp.StatusCode != http.StatusOK || resp.Request.Method != http.MethodPost {
				return nil
			}
			if p := resp.Request.URL.Path; p != "/api/tailcat" && p != "/api/tailscale" && p != "/api/mesh/join" {
				return nil
			}
			if strings.TrimSpace(resp.Header.Get("Content-Encoding")) != "" || resp.Body == nil {
				return nil
			}
			const maxInspect = 64 * 1024
			body, err := io.ReadAll(io.LimitReader(resp.Body, maxInspect+1))
			if err != nil {
				return err
			}
			if len(body) <= maxInspect {
				_ = resp.Body.Close()
				resp.Body = io.NopCloser(bytes.NewReader(body))
				var payload struct {
					APIToken  string `json:"apiToken"`
					Bootstrap *struct {
						Token string `json:"token"`
					} `json:"bootstrap"`
				}
				if json.Unmarshal(body, &payload) == nil {
					rotated := strings.TrimSpace(payload.APIToken)
					if rotated == "" && payload.Bootstrap != nil {
						rotated = strings.TrimSpace(payload.Bootstrap.Token)
					}
					if rotated != "" {
						tokenMu.Lock()
						activeToken = rotated
						tokenMu.Unlock()
					}
				}
			} else {
				orig := resp.Body
				resp.Body = struct {
					io.Reader
					io.Closer
				}{Reader: io.MultiReader(bytes.NewReader(body), orig), Closer: orig}
			}
			return nil
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			http.Error(w, `{"error":"forbidden host"}`, http.StatusForbidden)
			return
		}
		if strings.TrimSpace(r.Header.Get("Origin")) != "" {
			http.Error(w, `{"error":"cross-origin request rejected"}`, http.StatusForbidden)
			return
		}
		tokenMu.RLock()
		tok := activeToken
		tokenMu.RUnlock()
		if !hasCallerAuth(r, tok) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Pebble-Error-Code", errCodePeerTokenMismatch)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized","code":"peer_token_mismatch","retryable":true}`))
			return
		}
		rp.ServeHTTP(w, r)
	})
	return handler, tr, setToken
}
func startTunnelJSON(rawLink, explicitToken string) string {
	if spec, isRace, perr := parseTunnelRaceSpec(rawLink); isRace {
		if perr != nil {
			b, _ := json.Marshal(tunnelRespFromError(perr))
			return string(b)
		}
		localURL, tok, matched, err := startTunnelRaceInternal(spec, explicitToken)
		if err != nil {
			b, _ := json.Marshal(tunnelRespFromError(err))
			return string(b)
		}
		b, _ := json.Marshal(tunnelResp{URL: localURL, Token: tok, MatchedLink: matched})
		return string(b)
	}
	url, tok, err := startTunnelInternal(rawLink, explicitToken)
	if err != nil {
		b, _ := json.Marshal(tunnelRespFromError(err))
		return string(b)
	}
	b, _ := json.Marshal(tunnelResp{URL: url, Token: tok})
	return string(b)
}
func extractMeshDirectTimeout(rawMeshLink string) (string, time.Duration) {
	u, err := url.Parse(rawMeshLink)
	if err != nil || u.RawQuery == "" {
		return rawMeshLink, 0
	}
	q := u.Query()
	rawMs := strings.TrimSpace(q.Get("directTimeoutMs"))
	if rawMs == "" {
		return rawMeshLink, 0
	}
	q.Del("directTimeoutMs")
	u.RawQuery = q.Encode()
	ms, perr := strconv.Atoi(rawMs)
	if perr != nil || ms <= 0 {
		return u.String(), 0
	}
	if ms < 300 {
		ms = 300
	}
	if ms > 15000 {
		ms = 15000
	}
	return u.String(), time.Duration(ms) * time.Millisecond
}
func startTunnelInternal(rawLink, explicitToken string) (string, string, error) {
	cleanLink, fragTok := tunnel.ExtractTokenFromLink(rawLink)
	lowerLink := strings.ToLower(strings.TrimSpace(cleanLink))
	isMesh, isTailscale := tunnel.IsMeshURL(cleanLink), strings.HasPrefix(lowerLink, "tailscale://")
	var tsTarget string
	var meshDialTimeout time.Duration
	var targetPeerID string
	if isMesh {
		cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
		cleanLink, meshDialTimeout = extractMeshDirectTimeout(cleanLink)
		pid, _, err := tunnel.ParseMeshLink(cleanLink)
		if err != nil {
			return "", "", err
		}
		if pid != nil && !pid.IsZero() {
			targetPeerID = pid.String()
		}
	} else if isTailscale {
		var err error
		if tsTarget, err = tunnel.ParseTailscaleLink(cleanLink); err != nil {
			return "", "", err
		}
	} else if _, _, err := tunnel.ParseLink(cleanLink); err != nil {
		return "", "", err
	}
	tok := cmp.Or(strings.TrimSpace(explicitToken), fragTok)
	if isMesh && targetPeerID != "" && tok != "" {
		if url, reusedTok, _, ok := tryReusePreJoinMeshTunnel(targetPeerID, tok); ok {
			return url, reusedTok, nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	tunnelMu.Lock()
	tunnelGen++
	myGen, prevConnect := tunnelGen, connecting
	connecting, connectingIsTS = cancel, isTailscale
	tunnelMu.Unlock()
	zzIf(prevConnect != nil, func() { prevConnect() })
	tunnelOpMu.Lock()
	tunnelMu.Lock()
	stillCurrent := tunnelGen == myGen
	tunnelMu.Unlock()
	zzIf(stillCurrent, func() { stopTunnelInternalLocked() })
	tunnelOpMu.Unlock()
	if !stillCurrent || ctx.Err() != nil {
		cancel()
		return "", "", context.Canceled
	}
	var dial func(context.Context) (net.Conn, error)
	var closeClient func() error
	var err error
	if isMesh {
		dialCtx := ctx
		var dialCancel context.CancelFunc
		if meshDialTimeout > 0 {
			dialCtx, dialCancel = context.WithTimeout(ctx, meshDialTimeout)
		}
		dial, closeClient, err = meshConnectFn(dialCtx, cleanLink)
		if dialCancel != nil {
			dialCancel()
		}
	} else if isTailscale {
		waitCtx, waitCancel := context.WithTimeout(ctx, 25*time.Second)
		_, err = dialTailscaleCheck(waitCtx)
		waitCancel()
		if err == nil {
			dial = func(dctx context.Context) (net.Conn, error) { return dialTailscale(dctx, tsTarget) }
			closeClient = func() error { return nil }
		}
	} else {
		dial, closeClient, err = tunnelConnectFn(ctx, cleanLink)
	}
	tunnelMu.Lock()
	zzIf(tunnelGen == myGen, func() { connecting, connectingIsTS = nil, false })
	stale := tunnelGen != myGen
	tunnelMu.Unlock()
	if err != nil {
		cancel()
		zzIf(closeClient != nil, func() { _ = closeClient() })
		return "", "", err
	}
	if stale || ctx.Err() != nil {
		cancel()
		zzIf(closeClient != nil, func() { _ = closeClient() })
		return "", "", context.Canceled
	}
	tunnelOpMu.Lock()
	defer tunnelOpMu.Unlock()
	return startTunnelServerForGenLocked(myGen, ctx, cancel, dial, closeClient, tok, isTailscale, targetPeerID, cleanLink)
}
func startTunnelServerLocked(ctx context.Context, cancel context.CancelFunc, dial func(context.Context) (net.Conn, error), closeClient func() error, tok string, isTailscale bool) (string, string, error) {
	tunnelMu.Lock()
	tunnelGen++
	gen := tunnelGen
	tunnelMu.Unlock()
	return startTunnelServerForGenLocked(gen, ctx, cancel, dial, closeClient, tok, isTailscale, "", "")
}
func startTunnelServerForGenLocked(expectedGen uint64, ctx context.Context, cancel context.CancelFunc, dial func(context.Context) (net.Conn, error), closeClient func() error, tok string, isTailscale bool, peerID string, matchedLink string) (string, string, error) {
	if closeClient == nil {
		closeClient = func() error { return nil }
	}
	tunnelMu.Lock()
	stale := tunnelGen != expectedGen
	tunnelMu.Unlock()
	if stale || ctx.Err() != nil {
		cancel()
		_ = closeClient()
		return "", "", context.Canceled
	}
	stopTunnelInternalLocked()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		_ = closeClient()
		return "", "", err
	}
	localURL := "http://" + ln.Addr().String()
	handler, tr, setToken := newTunnelProxyHandler(dial, tok)
	srv, done := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}, make(chan struct{})
	inst := &tunnelInstance{ctx: ctx, cancel: cancel, done: done, url: localURL, token: tok, peerID: strings.TrimSpace(peerID), matchedLink: strings.TrimSpace(matchedLink), preJoinReusable: strings.TrimSpace(tok) == "" && strings.TrimSpace(peerID) != "", updateToken: setToken, isTailscale: isTailscale, tr: tr}
	tunnelMu.Lock()
	if tunnelGen != expectedGen {
		tunnelMu.Unlock()
		_ = ln.Close()
		cancel()
		_ = tr.Close()
		_ = closeClient()
		return "", "", context.Canceled
	}
	active = inst
	tunnelMu.Unlock()
	go func() {
		defer close(done)
		defer func() {
			_ = tr.Close()
			_ = closeClient()
		}()
		<-ctx.Done()
		sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := srv.Shutdown(sctx)
		scancel()
		zzIf(err != nil, func() { _ = srv.Close() })
	}()
	go func() {
		if err := srv.Serve(lowLatencyLoopbackListener{Listener: ln}); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[libbothub] proxy serve: %v", err)
		}
	}()
	return localURL, tok, nil
}
func NotifyNetworkChanged() {
	clearLastFastPeer()
	tunnelMu.Lock()
	inst := active
	var tr *tunnel.AdaptiveTransport
	if inst != nil {
		tr = inst.tr
	}
	tunnelMu.Unlock()
	if tr != nil {
		tr.OnNetworkChanged()
	}
}

func stopTunnelInternal() {
	tunnelMu.Lock()
	tunnelGen++
	cancelConnect := connecting
	connecting, connectingIsTS = nil, false
	tunnelMu.Unlock()
	zzIf(cancelConnect != nil, func() { cancelConnect() })
	tunnelOpMu.Lock()
	defer tunnelOpMu.Unlock()
	stopTunnelInternalLocked()
}
func stopTunnelInternalLocked() {
	tunnelMu.Lock()
	inst := active
	active = nil
	tunnelMu.Unlock()
	if inst == nil {
		return
	}
	inst.cancel()
	select {
	case <-inst.done:
	case <-time.After(500 * time.Millisecond):
	}
}
func stopTailscaleTunnelIfActive() {
	tunnelMu.Lock()
	var cancelConnect context.CancelFunc
	if connecting != nil && connectingIsTS {
		tunnelGen++
		cancelConnect, connecting, connectingIsTS = connecting, nil, false
	}
	tunnelMu.Unlock()
	zzIf(cancelConnect != nil, func() { cancelConnect() })
	tunnelOpMu.Lock()
	defer tunnelOpMu.Unlock()
	tunnelMu.Lock()
	inst := active
	isTS := inst != nil && inst.isTailscale
	tunnelMu.Unlock()
	zzIf(isTS, func() { stopTunnelInternalLocked() })
}
func dialTailscaleCheck(ctx context.Context) (*tunnel.TailscaleNode, error) {
	tsMu.Lock()
	node := tsNode
	tsMu.Unlock()
	if node == nil {
		return nil, errors.New("tailscale is not bound")
	}
	if err := node.WaitRunning(ctx); err != nil {
		return nil, err
	}
	return node, nil
}
