package channel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/mesh"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
)

func (s *HTTPServer) selfHostID() string {
	if s.hub != nil {
		return s.hub.HostID()
	}
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		return "pebble"
	}
	return host
}

func (s *HTTPServer) peerDesktopViewAllowed() bool {
	if s.hub == nil || s.hub.Config() == nil {
		return true
	}
	return s.hub.Config().Desktop.ShouldAllowPeerView()
}

func (s *HTTPServer) peerDesktopControlAllowed() bool {
	if s.hub == nil || s.hub.Config() == nil {
		return true
	}
	return s.hub.Config().Desktop.ShouldAllowPeerControl()
}

func (s *HTTPServer) configuredPeerHosts() []config.SyncPeerConfig {
	if s.hub == nil {
		return nil
	}
	_, peers, peerURL, peerToken := s.hub.ClusterSyncSnapshot()
	out := make([]config.SyncPeerConfig, 0, len(peers)+1)
	seen := make(map[string]bool)
	for _, p := range peers {
		u := strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if u == "" {
			continue
		}
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = strings.TrimSpace(p.Label)
		}
		if id == "" {
			id = u
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		p.ID = id
		p.URL = u
		if p.Priority <= 0 {
			p.Priority = 20
		}
		out = append(out, p)
	}
	if len(out) == 0 && strings.TrimSpace(peerURL) != "" {
		u := strings.TrimRight(strings.TrimSpace(peerURL), "/")
		out = append(out, config.SyncPeerConfig{
			ID:       "peer",
			Label:    "Peer Host",
			URL:      u,
			Token:    peerToken,
			Priority: 20,
		})
	}
	return out
}

func (s *HTTPServer) findPeerHost(hostID string) (config.SyncPeerConfig, bool) {
	want := strings.TrimSpace(hostID)
	if want == "" {
		return config.SyncPeerConfig{}, false
	}
	for _, p := range s.configuredPeerHosts() {
		if p.ID == want || strings.EqualFold(p.ID, want) {
			return p, true
		}
	}
	return config.SyncPeerConfig{}, false
}

const (
	defaultPeerPoolIdleTTL       = 2 * time.Minute
	defaultPeerPoolSweepInterval = 30 * time.Second
	defaultPeerPoolDialTimeout   = 30 * time.Second
)

type peerTailcatConnectFunc func(ctx context.Context, link string) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error)

type peerTunnelPoolOptions struct {
	baseCtx        context.Context
	idleTTL        time.Duration
	sweepInterval  time.Duration
	dialTimeout    time.Duration
	tailcatConnect peerTailcatConnectFunc
	tailscaleDial  func(ctx context.Context, addr string) (net.Conn, error)
	meshNode       func() *mesh.Node
	now            func() time.Time
}

type peerTunnelEntry struct {
	key       string
	baseURL   string
	transport *http.Transport
	closeFn   func() error

	active   int
	lastUsed time.Time
	evicted  bool
	closed   bool
}

func (e *peerTunnelEntry) closeNow() {
	if e == nil {
		return
	}
	if e.transport != nil {
		e.transport.CloseIdleConnections()
	}
	if e.closeFn != nil {
		_ = e.closeFn()
	}
}

type peerDialCall struct {
	done  chan struct{}
	entry *peerTunnelEntry
	err   error
}

type peerTunnelPool struct {
	ctx            context.Context
	cancel         context.CancelFunc
	idleTTL        time.Duration
	sweepInterval  time.Duration
	dialTimeout    time.Duration
	tailcatConnect peerTailcatConnectFunc
	tailscaleDial  func(ctx context.Context, addr string) (net.Conn, error)
	meshNode       func() *mesh.Node
	now            func() time.Time

	mu         sync.Mutex
	closed     bool
	entries    map[string]*peerTunnelEntry
	inflight   map[string]*peerDialCall
	sweepTimer *time.Timer
}

func newPeerTunnelPool(opts peerTunnelPoolOptions) *peerTunnelPool {
	baseCtx := opts.baseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	idleTTL := opts.idleTTL
	if idleTTL <= 0 {
		idleTTL = defaultPeerPoolIdleTTL
	}
	sweepInterval := opts.sweepInterval
	if sweepInterval <= 0 {
		sweepInterval = defaultPeerPoolSweepInterval
	}
	if sweepInterval > idleTTL {
		sweepInterval = idleTTL
	}
	dialTimeout := opts.dialTimeout
	if dialTimeout <= 0 {
		dialTimeout = defaultPeerPoolDialTimeout
	}
	tailcatConnect := opts.tailcatConnect
	if tailcatConnect == nil {
		tailcatConnect = tunnel.Connect
	}
	nowFn := opts.now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &peerTunnelPool{
		ctx:            ctx,
		cancel:         cancel,
		idleTTL:        idleTTL,
		sweepInterval:  sweepInterval,
		dialTimeout:    dialTimeout,
		tailcatConnect: tailcatConnect,
		tailscaleDial:  opts.tailscaleDial,
		meshNode:       opts.meshNode,
		now:            nowFn,
		entries:        make(map[string]*peerTunnelEntry),
		inflight:       make(map[string]*peerDialCall),
	}
}

func normalizePeerTarget(peer config.SyncPeerConfig) (key, kind, dialTarget, baseURL, token string, err error) {
	rawURL := strings.TrimSpace(peer.URL)
	if rawURL == "" {
		return "", "", "", "", "", errors.New("peer url is empty")
	}
	cleanLink, linkTok := tunnel.ExtractTokenFromLink(rawURL)
	cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
	token = strings.TrimSpace(peer.Token)
	if token == "" {
		token = strings.TrimSpace(linkTok)
	}
	lower := strings.ToLower(cleanLink)
	if strings.HasPrefix(lower, "mesh://") {
		if _, _, merr := tunnel.ParseMeshLink(cleanLink); merr != nil {
			return "", "", "", "", "", merr
		}
		return cleanLink, "mesh", cleanLink, "http://mesh.local", token, nil
	}
	if strings.HasPrefix(lower, "tailcat://") {
		return cleanLink, "tailcat", cleanLink, "http://tailcat.local", token, nil
	}
	if strings.HasPrefix(lower, "tailscale://") {
		addr, perr := tunnel.ParseTailscaleLink(cleanLink)
		if perr != nil {
			return "", "", "", "", "", perr
		}
		return "tailscale://" + strings.ToLower(addr), "tailscale", addr, "http://" + addr, token, nil
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		u, uerr := url.Parse(cleanLink)
		if uerr != nil || u.Host == "" {
			return "", "", "", "", "", fmt.Errorf("invalid peer url: %s", cleanLink)
		}
		canon := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimRight(u.Path, "/")
		return canon, "http", "", cleanLink, token, nil
	}
	return cleanLink, "http", "", cleanLink, token, nil
}

func (p *peerTunnelPool) ensureSweepTimerLocked() {
	if p.closed || len(p.entries) == 0 || p.sweepTimer != nil {
		return
	}
	p.sweepTimer = time.AfterFunc(p.sweepInterval, p.sweepIdle)
}

func (p *peerTunnelPool) collectExpiredLocked() []*peerTunnelEntry {
	now := p.now()
	var expired []*peerTunnelEntry
	for k, e := range p.entries {
		if e.active == 0 && !e.lastUsed.IsZero() && now.Sub(e.lastUsed) >= p.idleTTL {
			delete(p.entries, k)
			e.evicted = true
			if !e.closed {
				e.closed = true
				expired = append(expired, e)
			}
		}
	}
	return expired
}

func (p *peerTunnelPool) sweepIdle() {
	p.mu.Lock()
	p.sweepTimer = nil
	if p.closed {
		p.mu.Unlock()
		return
	}
	expired := p.collectExpiredLocked()
	if len(p.entries) > 0 {
		p.ensureSweepTimerLocked()
	}
	p.mu.Unlock()

	for _, e := range expired {
		e.closeNow()
	}
}

func (p *peerTunnelPool) dialEntry(kind, key, dialTarget, baseURL string) (*peerTunnelEntry, error) {
	dialCtx, cancel := context.WithTimeout(p.ctx, p.dialTimeout)
	defer cancel()

	switch kind {
	case "mesh":
		var (
			dial    func(context.Context) (net.Conn, error)
			closeFn func() error
			err     error
		)
		if p.meshNode != nil {
			if mn := p.meshNode(); mn != nil {
				var mtr *tunnel.MeshTransport
				mtr, err = tunnel.NewMeshTransport(tunnel.MeshTransportOptions{
					Node:       mn,
					OwnsNode:   false,
					StreamKind: mesh.StreamHTTP,
				})
				if err == nil {
					if _, derr := mtr.Node().DialTarget(dialCtx, dialTarget); derr != nil {
						_ = mtr.Close()
						err = derr
					} else {
						dial = mtr.DialFunc(dialTarget)
						closeFn = mtr.Close
					}
				}
			}
		}
		if dial == nil && err == nil {
			dial, closeFn, err = tunnel.ConnectMesh(dialCtx, dialTarget, tunnel.MeshTransportOptions{
				StreamKind: mesh.StreamHTTP,
			})
		}
		if err != nil {
			return nil, err
		}
		tr := &http.Transport{
			DialContext:         func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
			ReadBufferSize:      256 * 1024,
			WriteBufferSize:     256 * 1024,
		}
		return &peerTunnelEntry{
			key:       key,
			baseURL:   baseURL,
			transport: tr,
			closeFn:   closeFn,
			lastUsed:  p.now(),
		}, nil

	case "tailcat":
		dial, closeFn, err := p.tailcatConnect(dialCtx, dialTarget)
		if err != nil {
			return nil, err
		}
		tr := &http.Transport{
			DialContext:         func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
			ReadBufferSize:      256 * 1024,
			WriteBufferSize:     256 * 1024,
		}
		return &peerTunnelEntry{
			key:       key,
			baseURL:   baseURL,
			transport: tr,
			closeFn:   closeFn,
			lastUsed:  p.now(),
		}, nil

	case "tailscale":
		tr := &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
			ReadBufferSize:      256 * 1024,
			WriteBufferSize:     256 * 1024,
		}
		if p.tailscaleDial != nil {
			targetAddr := dialTarget
			dialFn := p.tailscaleDial
			tr.DialContext = func(dctx context.Context, _, _ string) (net.Conn, error) {
				return dialFn(dctx, targetAddr)
			}
		}
		return &peerTunnelEntry{
			key:       key,
			baseURL:   baseURL,
			transport: tr,
			lastUsed:  p.now(),
		}, nil

	default:
		tr := &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
			ReadBufferSize:      256 * 1024,
			WriteBufferSize:     256 * 1024,
		}
		return &peerTunnelEntry{
			key:       key,
			baseURL:   baseURL,
			transport: tr,
			lastUsed:  p.now(),
		}, nil
	}
}

func (p *peerTunnelPool) acquire(ctx context.Context, peer config.SyncPeerConfig) (*peerTunnelEntry, string, error) {
	key, kind, dialTarget, baseURL, token, err := normalizePeerTarget(peer)
	if err != nil {
		return nil, "", err
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}

		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, "", errors.New("peer tunnel pool is closed")
		}
		expired := p.collectExpiredLocked()

		if e := p.entries[key]; e != nil && !e.evicted {
			e.active++
			e.lastUsed = p.now()
			p.mu.Unlock()
			for _, ex := range expired {
				ex.closeNow()
			}
			return e, token, nil
		}

		call := p.inflight[key]
		leader := false
		if call == nil {
			call = &peerDialCall{done: make(chan struct{})}
			p.inflight[key] = call
			leader = true
		}
		p.mu.Unlock()

		for _, ex := range expired {
			ex.closeNow()
		}

		if leader {
			go func() {
				entry, derr := p.dialEntry(kind, key, dialTarget, baseURL)
				var closeAfterUnlock *peerTunnelEntry

				p.mu.Lock()
				delete(p.inflight, key)
				if derr != nil {
					call.err = derr
				} else if p.closed {
					entry.evicted = true
					entry.closed = true
					closeAfterUnlock = entry
					call.err = errors.New("peer tunnel pool is closed")
				} else {
					entry.lastUsed = p.now()
					p.entries[key] = entry
					p.ensureSweepTimerLocked()
					call.entry = entry
				}
				close(call.done)
				p.mu.Unlock()

				if closeAfterUnlock != nil {
					closeAfterUnlock.closeNow()
				}
			}()
		}

		select {
		case <-call.done:
			if call.err != nil {
				return nil, "", call.err
			}
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-p.ctx.Done():
			return nil, "", errors.New("peer tunnel pool is closed")
		}
	}
}

func (p *peerTunnelPool) release(entry *peerTunnelEntry) {
	if p == nil || entry == nil {
		return
	}
	var shouldClose bool
	p.mu.Lock()
	if entry.active > 0 {
		entry.active--
	}
	entry.lastUsed = p.now()
	if entry.evicted && entry.active == 0 && !entry.closed {
		entry.closed = true
		shouldClose = true
	}
	p.mu.Unlock()

	if shouldClose {
		entry.closeNow()
	}
}

func (p *peerTunnelPool) evict(entry *peerTunnelEntry) {
	if p == nil || entry == nil {
		return
	}
	var shouldClose bool
	p.mu.Lock()
	if p.entries[entry.key] == entry {
		delete(p.entries, entry.key)
	}
	entry.evicted = true
	if entry.active == 0 && !entry.closed {
		entry.closed = true
		shouldClose = true
	}
	if len(p.entries) == 0 && p.sweepTimer != nil {
		p.sweepTimer.Stop()
		p.sweepTimer = nil
	}
	p.mu.Unlock()

	if shouldClose {
		entry.closeNow()
	}
}

func (p *peerTunnelPool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	if p.sweepTimer != nil {
		p.sweepTimer.Stop()
		p.sweepTimer = nil
	}
	toClose := make([]*peerTunnelEntry, 0, len(p.entries))
	for k, e := range p.entries {
		delete(p.entries, k)
		e.evicted = true
		if !e.closed {
			e.closed = true
			toClose = append(toClose, e)
		}
	}
	p.mu.Unlock()

	p.cancel()
	for _, e := range toClose {
		e.closeNow()
	}
}

func (p *peerTunnelPool) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

type peerRoundTripper struct {
	pool  *peerTunnelPool
	entry *peerTunnelEntry
}

func (rt *peerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req != nil && (req.Header.Get(protocol.HeaderProtocol) == "" || req.Header.Get(protocol.HeaderVersion) == "") {
		clone := req.Clone(req.Context())
		if clone.Header.Get(protocol.HeaderProtocol) == "" {
			clone.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
		}
		if clone.Header.Get(protocol.HeaderVersion) == "" {
			clone.Header.Set(protocol.HeaderVersion, protocol.AppVersion)
		}
		req = clone
	}
	resp, err := rt.entry.transport.RoundTrip(req)
	if err != nil && !errors.Is(err, context.Canceled) {
		rt.pool.evict(rt.entry)
	}
	return resp, err
}

var (
	serverPeerPoolsMu sync.Mutex
	serverPeerPools   = make(map[*HTTPServer]*peerTunnelPool)
)

func (s *HTTPServer) peerPool() *peerTunnelPool {
	serverPeerPoolsMu.Lock()
	if p := serverPeerPools[s]; p != nil {
		serverPeerPoolsMu.Unlock()
		return p
	}
	baseCtx := s.serverBaseContext()
	p := newPeerTunnelPool(peerTunnelPoolOptions{
		baseCtx: baseCtx,
		tailscaleDial: func(ctx context.Context, addr string) (net.Conn, error) {
			s.tailscale.mu.Lock()
			n := s.tailscale.node
			s.tailscale.mu.Unlock()
			if n != nil {
				return n.Dial(ctx, addr)
			}
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		},
		meshNode: func() *mesh.Node {
			if s.hub == nil {
				return nil
			}
			return s.hub.MeshNode()
		},
	})
	serverPeerPools[s] = p
	serverPeerPoolsMu.Unlock()

	go func() {
		<-baseCtx.Done()
		p.Close()
		serverPeerPoolsMu.Lock()
		if serverPeerPools[s] == p {
			delete(serverPeerPools, s)
		}
		serverPeerPoolsMu.Unlock()
	}()
	return p
}

func (s *HTTPServer) setPeerPoolForTest(p *peerTunnelPool) func() {
	serverPeerPoolsMu.Lock()
	prev := serverPeerPools[s]
	serverPeerPools[s] = p
	serverPeerPoolsMu.Unlock()
	return func() {
		p.Close()
		serverPeerPoolsMu.Lock()
		if serverPeerPools[s] == p {
			if prev != nil {
				serverPeerPools[s] = prev
			} else {
				delete(serverPeerPools, s)
			}
		}
		serverPeerPoolsMu.Unlock()
	}
}

func (s *HTTPServer) dialPeerHTTP(ctx context.Context, peer config.SyncPeerConfig, timeout time.Duration) (*http.Client, string, string, func(), error) {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	pool := s.peerPool()
	entry, peerToken, err := pool.acquire(ctx, peer)
	if err != nil {
		return nil, "", "", func() {}, err
	}
	cli := &http.Client{
		Timeout: timeout,
		Transport: &peerRoundTripper{
			pool:  pool,
			entry: entry,
		},
	}
	var releaseOnce sync.Once
	cleanup := func() {
		releaseOnce.Do(func() {
			pool.release(entry)
		})
	}
	return cli, entry.baseURL, peerToken, cleanup, nil
}

func (s *HTTPServer) dialPeerWebSocket(
	ctx context.Context,
	hostID string,
	endpointPath string,
	extraHeaders http.Header,
) (*websocket.Conn, *http.Response, func(), error) {
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return nil, nil, func() {}, fmt.Errorf("peer host %q not configured", hostID)
	}
	return s.dialPeerWebSocketConfig(ctx, peer, endpointPath, extraHeaders)
}

func (s *HTTPServer) dialPeerWebSocketConfig(
	ctx context.Context,
	peer config.SyncPeerConfig,
	endpointPath string,
	extraHeaders http.Header,
) (*websocket.Conn, *http.Response, func(), error) {
	pool := s.peerPool()
	entry, peerToken, err := pool.acquire(ctx, peer)
	if err != nil {
		return nil, nil, func() {}, err
	}
	hdr := make(http.Header, len(extraHeaders)+2)
	for k, vals := range extraHeaders {
		hdr[k] = append([]string(nil), vals...)
	}
	if hdr.Get(protocol.HeaderProtocol) == "" {
		hdr.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	}
	if peerToken != "" && hdr.Get("Authorization") == "" {
		hdr.Set("Authorization", "Bearer "+peerToken)
	}
	if endpointPath != "" && !strings.HasPrefix(endpointPath, "/") {
		endpointPath = "/" + endpointPath
	}
	wsClient := &http.Client{
		Transport: entry.transport,
	}
	conn, resp, err := websocket.Dial(ctx, entry.baseURL+endpointPath, &websocket.DialOptions{
		HTTPClient: wsClient,
		HTTPHeader: hdr,
	})
	if err != nil {
		if resp == nil && !errors.Is(err, context.Canceled) {
			pool.evict(entry)
		}
		pool.release(entry)
		return nil, resp, func() {}, err
	}
	var releaseOnce sync.Once
	cleanup := func() {
		releaseOnce.Do(func() {
			pool.release(entry)
		})
	}
	return conn, resp, cleanup, nil
}

func splicePeerWebSockets(ctx context.Context, clientConn, peerConn *websocket.Conn, clientReadLimit, peerReadLimit int64) error {
	if clientReadLimit > 0 {
		clientConn.SetReadLimit(clientReadLimit)
	}
	if peerReadLimit > 0 {
		peerConn.SetReadLimit(peerReadLimit)
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type pumpResult struct {
		err      error
		fromPeer bool
	}
	resCh := make(chan pumpResult, 2)

	pump := func(src, dst *websocket.Conn, fromPeer bool) {
		for {
			typ, data, err := src.Read(sctx)
			if err != nil {
				resCh <- pumpResult{err: err, fromPeer: fromPeer}
				return
			}
			if werr := dst.Write(sctx, typ, data); werr != nil {
				resCh <- pumpResult{err: werr, fromPeer: fromPeer}
				return
			}
		}
	}

	go pump(peerConn, clientConn, true)
	go pump(clientConn, peerConn, false)

	first := <-resCh
	if code := websocket.CloseStatus(first.err); isValidWireCloseCode(code) {
		var dst *websocket.Conn
		if first.fromPeer {
			dst = clientConn
		} else {
			dst = peerConn
		}
		doneClose := make(chan struct{})
		go func() {
			defer close(doneClose)
			_ = dst.Close(code, "")
		}()
		select {
		case <-doneClose:
		case <-time.After(300 * time.Millisecond):
			_ = dst.CloseNow()
			<-doneClose
		}
	}
	cancel()
	_ = clientConn.CloseNow()
	_ = peerConn.CloseNow()
	<-resCh

	if ctx.Err() != nil {
		return nil
	}
	if code := websocket.CloseStatus(first.err); code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway {
		return nil
	}
	return first.err
}

type peerVideoFrame struct {
	typ  websocket.MessageType
	data []byte
}

func splicePeerV2VideoWebSockets(
	ctx context.Context,
	clientConn, peerConn *websocket.Conn,
	clientReadLimit, peerReadLimit int64,
	writeTimeout time.Duration,
) error {
	if clientReadLimit > 0 {
		clientConn.SetReadLimit(clientReadLimit)
	}
	if peerReadLimit > 0 {
		peerConn.SetReadLimit(peerReadLimit)
	}
	if writeTimeout <= 0 {
		writeTimeout = v2VideoWriteTimeout
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type pumpResult struct {
		err      error
		fromPeer bool
	}
	resCh := make(chan pumpResult, 2)

	var (
		qMu          sync.Mutex
		ctrlQueue    []peerVideoFrame
		cfgFrame     *peerVideoFrame
		keyFrame     *peerVideoFrame
		stillFrame   *peerVideoFrame
		deltaQueue   []peerVideoFrame
		needKey      bool
		peerDone     bool
		peerErr      error
		peerWriteMu  sync.Mutex
		lastKeyReqAt time.Time
		qNotify      = make(chan struct{}, 1)
		readerWG     sync.WaitGroup
	)
	const maxPeerSpliceDeltas = 3

	notifyWriter := func() {
		select {
		case qNotify <- struct{}{}:
		default:
		}
	}

	writeToPeer := func(typ websocket.MessageType, data []byte) error {
		peerWriteMu.Lock()
		defer peerWriteMu.Unlock()
		wctx, wcancel := context.WithTimeout(sctx, writeTimeout)
		defer wcancel()
		return peerConn.Write(wctx, typ, data)
	}

	requestPeerKeyframe := func() {
		now := time.Now()
		qMu.Lock()
		if !lastKeyReqAt.IsZero() && now.Sub(lastKeyReqAt) < 300*time.Millisecond {
			qMu.Unlock()
			return
		}
		lastKeyReqAt = now
		qMu.Unlock()
		go func() {
			_ = writeToPeer(websocket.MessageText, []byte(`{"type":"keyframe"}`))
		}()
	}

	popNext := func() (peerVideoFrame, bool, bool, error) {
		qMu.Lock()
		defer qMu.Unlock()
		if len(ctrlQueue) > 0 {
			f := ctrlQueue[0]
			ctrlQueue = ctrlQueue[1:]
			return f, true, false, nil
		}
		if cfgFrame != nil {
			f := *cfgFrame
			cfgFrame = nil
			return f, true, false, nil
		}
		if keyFrame != nil {
			f := *keyFrame
			keyFrame = nil
			return f, true, false, nil
		}
		if stillFrame != nil {
			f := *stillFrame
			stillFrame = nil
			return f, true, false, nil
		}
		if len(deltaQueue) > 0 {
			f := deltaQueue[0]
			deltaQueue = deltaQueue[1:]
			return f, true, false, nil
		}
		return peerVideoFrame{}, false, peerDone, peerErr
	}

	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			typ, data, err := peerConn.Read(sctx)
			if err != nil {
				qMu.Lock()
				peerDone = true
				peerErr = err
				qMu.Unlock()
				notifyWriter()
				return
			}
			f := peerVideoFrame{typ: typ, data: data}
			if typ == websocket.MessageText {
				qMu.Lock()
				ctrlQueue = append(ctrlQueue, f)
				qMu.Unlock()
				notifyWriter()
				continue
			}
			hdr, perr := DecodeV2FrameHeader(data)
			if perr != nil {
				qMu.Lock()
				ctrlQueue = append(ctrlQueue, f)
				qMu.Unlock()
				notifyWriter()
				continue
			}
			var wantKey bool
			qMu.Lock()
			switch hdr.MsgType {
			case V2MsgCodecConfig:
				cp := f
				cfgFrame = &cp
				deltaQueue = deltaQueue[:0]
			case V2MsgStillJPEG:
				cp := f
				stillFrame = &cp
			case V2MsgVideoFrame:
				if hdr.Flags&V2FlagKey != 0 {
					cp := f
					keyFrame = &cp
					deltaQueue = deltaQueue[:0]
					needKey = false
				} else if !needKey {
					if len(deltaQueue) < maxPeerSpliceDeltas {
						deltaQueue = append(deltaQueue, f)
					} else {
						deltaQueue = deltaQueue[:0]
						needKey = true
						wantKey = true
					}
				}
			default:
				ctrlQueue = append(ctrlQueue, f)
			}
			qMu.Unlock()
			if wantKey {
				requestPeerKeyframe()
			}
			notifyWriter()
		}
	}()

	go func() {
		for {
			for {
				f, ok, done, perr := popNext()
				if !ok {
					if done {
						resCh <- pumpResult{err: perr, fromPeer: true}
						return
					}
					break
				}
				wctx, wcancel := context.WithTimeout(sctx, writeTimeout)
				werr := clientConn.Write(wctx, f.typ, f.data)
				wcancel()
				if werr != nil {
					resCh <- pumpResult{err: werr, fromPeer: false}
					return
				}
			}
			select {
			case <-sctx.Done():
				resCh <- pumpResult{err: sctx.Err(), fromPeer: false}
				return
			case <-qNotify:
			}
		}
	}()

	go func() {
		for {
			typ, data, err := clientConn.Read(sctx)
			if err != nil {
				resCh <- pumpResult{err: err, fromPeer: false}
				return
			}
			if werr := writeToPeer(typ, data); werr != nil {
				resCh <- pumpResult{err: werr, fromPeer: false}
				return
			}
		}
	}()

	first := <-resCh
	if code := websocket.CloseStatus(first.err); isValidWireCloseCode(code) {
		var dst *websocket.Conn
		if first.fromPeer {
			dst = clientConn
		} else {
			dst = peerConn
		}
		doneClose := make(chan struct{})
		go func() {
			defer close(doneClose)
			_ = dst.Close(code, "")
		}()
		select {
		case <-doneClose:
		case <-time.After(300 * time.Millisecond):
			_ = dst.CloseNow()
			<-doneClose
		}
	}
	cancel()
	_ = clientConn.CloseNow()
	_ = peerConn.CloseNow()
	<-resCh
	readerWG.Wait()

	if ctx.Err() != nil {
		return nil
	}
	if code := websocket.CloseStatus(first.err); code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway {
		return nil
	}
	return first.err
}

func isValidWireCloseCode(code websocket.StatusCode) bool {
	switch code {
	case websocket.StatusNormalClosure,
		websocket.StatusGoingAway,
		websocket.StatusProtocolError,
		websocket.StatusUnsupportedData,
		websocket.StatusPolicyViolation,
		websocket.StatusMessageTooBig,
		websocket.StatusInternalError:
		return true
	default:
		return code >= 3000 && code <= 4999
	}
}

type peerHTTPError struct {
	Status int
	Code   string
	Msg    string
}

func (e *peerHTTPError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("peer desktop request failed (http %d)", e.Status)
}

func (s *HTTPServer) callPeerDesktopJSON(ctx context.Context, hostID, method, endpointPath string, body any, out any) error {
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return fmt.Errorf("peer host %q not configured", hostID)
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 8*time.Second)
	if err != nil {
		return err
	}
	defer cleanup()

	var reader io.Reader
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			return merr
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+endpointPath, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if rerr != nil {
		return rerr
	}
	if resp.StatusCode >= 400 {
		var errPayload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &errPayload)
		return &peerHTTPError{
			Status: resp.StatusCode,
			Code:   errPayload.Code,
			Msg:    strings.TrimSpace(errPayload.Error),
		}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (s *HTTPServer) fetchPeerGridThumb(
	ctx context.Context,
	hostID, slot string,
	maxDim, quality int,
	ifNoneMatchHash string,
) (jpegBytes []byte, hash string, stateStr string, unchanged bool, err error) {
	q := url.Values{}
	if slot != "" {
		q.Set("slot", slot)
	}
	if maxDim > 0 {
		q.Set("maxDim", strconv.Itoa(maxDim))
	}
	if quality > 0 {
		q.Set("quality", strconv.Itoa(quality))
	}
	if ifNoneMatchHash != "" {
		q.Set("ifNoneMatchHash", ifNoneMatchHash)
	}
	var resp struct {
		Asleep     bool   `json:"asleep"`
		Unchanged  bool   `json:"unchanged"`
		PowerState string `json:"powerState"`
		Hash       string `json:"hash"`
		JPEGBase64 string `json:"jpegBase64"`
	}
	err = s.callPeerDesktopJSON(ctx, hostID, http.MethodGet, "/api/peer/desktop/thumb?"+q.Encode(), nil, &resp)
	if err != nil {
		var pe *peerHTTPError
		if errors.As(err, &pe) && (pe.Code == "peer_view_disabled" || pe.Code == "screen_recording_denied") {
			return nil, "", "permission_denied", false, err
		}
		return nil, "", "offline", false, err
	}
	if resp.Asleep {
		st := resp.PowerState
		if st == "" {
			st = "frozen"
		}
		return nil, "", st, false, nil
	}
	if resp.Unchanged {
		return nil, resp.Hash, "live", true, nil
	}
	if resp.JPEGBase64 == "" {
		return nil, resp.Hash, "live", true, nil
	}
	raw, derr := base64.StdEncoding.DecodeString(resp.JPEGBase64)
	if derr != nil {
		return nil, "", "live", false, derr
	}
	h := resp.Hash
	if h == "" {
		h = desktop.FrameBytesHash(raw)
	}
	return raw, h, "live", false, nil
}

func (s *HTTPServer) handlePeerDesktopThumb(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer screen viewing is disabled on this host",
			"code":  "peer_view_disabled",
		})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	maxDim, _ := strconv.Atoi(r.URL.Query().Get("maxDim"))
	quality, _ := strconv.Atoi(r.URL.Query().Get("quality"))
	ifNone := strings.TrimSpace(r.URL.Query().Get("ifNoneMatchHash"))
	if maxDim <= 0 {
		maxDim = 640
	}
	if quality <= 0 {
		quality = 62
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	fr, hash, pState, err := eng.FrameIfAwake(ctx, maxDim, quality)
	if errors.Is(err, desktop.ErrVirtualScreenAsleep) {
		writeJSON(w, http.StatusOK, map[string]any{
			"asleep":     true,
			"powerState": string(pState),
		})
		return
	}
	if err != nil {
		status := http.StatusBadRequest
		payload := map[string]any{"error": err.Error()}
		if desktop.IsScreenRecordingDeniedError(err) {
			status = http.StatusForbidden
			payload["code"] = "screen_recording_denied"
		}
		writeJSON(w, status, payload)
		return
	}
	if ifNone != "" && hash == ifNone {
		writeJSON(w, http.StatusOK, map[string]any{
			"unchanged":  true,
			"hash":       hash,
			"powerState": string(pState),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jpegBase64":    fr.JPEGBase64,
		"imageWidth":    fr.ImageWidth,
		"imageHeight":   fr.ImageHeight,
		"logicalX":      fr.LogicalX,
		"logicalY":      fr.LogicalY,
		"logicalWidth":  fr.LogicalWidth,
		"logicalHeight": fr.LogicalHeight,
		"hash":          hash,
		"powerState":    string(pState),
		"timestamp":     fr.Timestamp,
	})
}

func (s *HTTPServer) handlePeerDesktopState(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer screen viewing is disabled on this host",
			"code":  "peer_view_disabled",
		})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	st, err := eng.Status(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if hooks := s.v2LocalHooks; hooks != nil && hooks.displayMetrics != nil && st != nil {
		m := hooks.displayMetrics(ctx, slot)
		st.LogicalX = m.LogicalX
		st.LogicalY = m.LogicalY
		st.LogicalWidth = m.LogicalWidth
		st.LogicalHeight = m.LogicalHeight
	}
	respPayload := map[string]any{
		"status":           st,
		"allowPeerView":    s.peerDesktopViewAllowed(),
		"allowPeerControl": s.peerDesktopControlAllowed(),
	}
	if bridge := s.DesktopMeshBridge(); bridge != nil {
		respPayload["meshEnabled"] = true
		respPayload["meshDisplaySlot"] = bridge.ResolveOrAssignDisplaySlot(slot)
	}
	writeJSON(w, http.StatusOK, respPayload)
}

func (s *HTTPServer) handlePeerDesktopFrame(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer screen viewing is disabled on this host",
			"code":  "peer_view_disabled",
		})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	winID := strings.TrimSpace(r.URL.Query().Get("windowId"))
	maxDim, _ := strconv.Atoi(r.URL.Query().Get("maxDim"))
	quality, _ := strconv.Atoi(r.URL.Query().Get("quality"))
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	fr, err := eng.Frame(ctx, winID, maxDim, quality)
	if err != nil {
		status := http.StatusBadRequest
		payload := map[string]any{"error": err.Error()}
		if desktop.IsScreenRecordingDeniedError(err) {
			status = http.StatusForbidden
			payload["code"] = "screen_recording_denied"
		}
		writeJSON(w, status, payload)
		return
	}
	writeJSON(w, http.StatusOK, fr)
}

func (s *HTTPServer) handlePeerDesktopWindows(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer screen viewing is disabled on this host",
			"code":  "peer_view_disabled",
		})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	wins, err := eng.Windows(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if wins == nil {
		wins = []desktop.WindowInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"windows": wins})
}

func (s *HTTPServer) handlePeerDesktopFocus(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopControlAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer desktop control is disabled on this host",
			"code":  "peer_control_disabled",
		})
		return
	}
	var body struct {
		Slot     string `json:"slot"`
		App      string `json:"app"`
		WindowID string `json:"windowId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(body.Slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := eng.Focus(ctx, body.App, body.WindowID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *HTTPServer) handlePeerDesktopInput(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopControlAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer desktop control is disabled on this host",
			"code":  "peer_control_disabled",
		})
		return
	}
	var body struct {
		Slot string `json:"slot"`
		desktop.UnifiedInput
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(body.Slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := eng.SendInput(ctx, body.UnifiedInput); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *HTTPServer) handlePeerDesktopPermissions(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer screen viewing is disabled on this host",
			"code":  "peer_view_disabled",
		})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	lp, err := eng.Permissions(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	var resp desktop.PermissionsResponse
	if lp != nil {
		resp = *lp
	}
	if resp.Items == nil {
		resp.Items = []desktop.PermissionItem{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *HTTPServer) handlePeerDesktopPermissionRequest(w http.ResponseWriter, r *http.Request) {
	if !s.peerDesktopControlAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "peer desktop control is disabled on this host",
			"code":  "peer_control_disabled",
		})
		return
	}
	var body struct {
		Slot         string `json:"slot"`
		Permission   string `json:"permission"`
		OpenSettings bool   `json:"openSettings"`
		Reset        bool   `json:"reset"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || strings.TrimSpace(body.Permission) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "permission is required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	eng, err := s.localDeskPool().ForSlot(body.Slot)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	rp, err := eng.RequestPermissionWithOptions(ctx, desktop.PermissionRequestOptions{
		ID:           body.Permission,
		OpenSettings: body.OpenSettings,
		Reset:        body.Reset,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	var res desktop.PermissionRequestResult
	if rp != nil {
		res = *rp
	}
	if res.Items == nil {
		res.Items = []desktop.PermissionItem{}
	}
	writeJSON(w, http.StatusOK, res)
}
