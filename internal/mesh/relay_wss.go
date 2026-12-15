package mesh

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const defaultWSSSendQueueSize, defaultWSSPingInterval, defaultWSSDialTimeout = 1024, 30 * time.Second, 10 * time.Second

type WSSRelayConfig struct {
	AuthToken                               string
	MaxPeers, MaxPacketBytes, SendQueueSize int
	PingInterval                            time.Duration
	ExtraHealthStats                        func() map[string]any
}
type wssPeerConn struct {
	peer      PeerID
	ws        *websocket.Conn
	sendCh    chan []byte
	done      chan struct{}
	closeOnce sync.Once
}

func (p *wssPeerConn) close(code websocket.StatusCode, reason string) {
	p.closeOnce.Do(func() {
		close(p.done)
		zzIf(p.ws != nil, func() { _ = p.ws.Close(code, reason) })
	})
}

type WSSRelayServer struct {
	authToken                                                      string
	maxPeers, maxPacketBytes, sendQueueSize                        int
	pingInterval                                                   time.Duration
	extraHealthStats                                               func() map[string]any
	mux                                                            *http.ServeMux
	ctx                                                            context.Context
	canc                                                           context.CancelFunc
	wg                                                             sync.WaitGroup
	closeOnce                                                      sync.Once
	mu                                                             sync.RWMutex
	closed                                                         bool
	peers                                                          map[PeerID]*wssPeerConn
	packetsForwarded, bytesForwarded, packetsDropped, authFailures atomic.Uint64
}

func NewWSSRelayServer(cfg WSSRelayConfig) *WSSRelayServer {
	maxPeers := cfg.MaxPeers
	zzIf(maxPeers <= 0, func() { maxPeers = defaultRelayMaxPeers })
	maxPacketBytes := cfg.MaxPacketBytes
	zzIf(maxPacketBytes <= 0, func() { maxPacketBytes = defaultRelayMaxPacketBytes })
	sendQueueSize := cfg.SendQueueSize
	zzIf(sendQueueSize <= 0, func() { sendQueueSize = defaultWSSSendQueueSize })
	pingInterval := cfg.PingInterval
	zzIf(pingInterval <= 0, func() { pingInterval = defaultWSSPingInterval })
	ctx, cancel := context.WithCancel(context.Background())
	s, mux := &WSSRelayServer{authToken: strings.TrimSpace(cfg.AuthToken), maxPeers: maxPeers, maxPacketBytes: maxPacketBytes, sendQueueSize: sendQueueSize, pingInterval: pingInterval, extraHealthStats: cfg.ExtraHealthStats, ctx: ctx, canc: cancel, peers: make(map[PeerID]*wssPeerConn)}, http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /relay", s.handleRelay)
	mux.HandleFunc("GET /", s.handleRoot)
	s.mux = mux
	return s
}
func (s *WSSRelayServer) Handler() http.Handler                            { return s.mux }
func (s *WSSRelayServer) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }
func (s *WSSRelayServer) Stats() RelayStats {
	s.mu.RLock()
	active := len(s.peers)
	s.mu.RUnlock()
	return RelayStats{ActivePeers: active, PacketsForwarded: s.packetsForwarded.Load(), BytesForwarded: s.bytesForwarded.Load(), PacketsDropped: s.packetsDropped.Load(), AuthFailures: s.authFailures.Load()}
}
func (s *WSSRelayServer) Close() error {
	s.closeOnce.Do(func() {
		s.canc()
		s.mu.Lock()
		s.closed = true
		conns := make([]*wssPeerConn, 0, len(s.peers))
		for pid, pc := range s.peers {
			conns = append(conns, pc)
			delete(s.peers, pid)
		}
		s.mu.Unlock()
		for _, pc := range conns {
			pc.close(websocket.StatusGoingAway, "relay closing")
		}
		s.wg.Wait()
	})
	return nil
}
func (s *WSSRelayServer) handleRoot(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		s.handleRelay(w, r)
		return
	}
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	s.handleHealthz(w, r)
}
func (s *WSSRelayServer) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	payload := map[string]any{"ok": true, "wss": s.Stats()}
	if s.extraHealthStats != nil {
		for k, v := range s.extraHealthStats() {
			if k == "token" || k == "authToken" || k == "relayToken" {
				continue
			}
			payload[k] = v
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}
func extractRelayHTTPAuthToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[len("bearer "):])
	}
	return strings.TrimSpace(r.Header.Get("X-Pebble-Relay-Token"))
}
func (s *WSSRelayServer) authorizedRequest(r *http.Request) bool {
	if s.authToken == "" {
		return true
	}
	provided := extractRelayHTTPAuthToken(r)
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.authToken)) == 1
}
func (s *WSSRelayServer) handleRelay(w http.ResponseWriter, r *http.Request) {
	if !s.authorizedRequest(r) {
		s.authFailures.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ws.SetReadLimit(int64(s.maxPacketBytes + relayHeaderForwardSize + 64))
	regCtx, regCancel := context.WithTimeout(s.ctx, 10*time.Second)
	msgType, firstFrame, rerr := ws.Read(regCtx)
	regCancel()
	if rerr != nil || msgType != websocket.MessageBinary || len(firstFrame) < relayHeaderRegisterSize || firstFrame[0] != relayTypeRegister {
		_ = ws.Close(websocket.StatusPolicyViolation, "expected initial relay registration frame")
		return
	}
	var connPeer PeerID
	copy(connPeer[:], firstFrame[1:33])
	if connPeer.IsZero() {
		_ = ws.Close(websocket.StatusPolicyViolation, "invalid peer id")
		return
	}
	pc, prev, ok := s.registerPeer(connPeer, ws)
	if !ok {
		s.packetsDropped.Add(1)
		_ = ws.Close(websocket.StatusPolicyViolation, "relay full or closing")
		return
	}
	zzIf(prev != nil, func() { prev.close(websocket.StatusNormalClosure, "superseded by reconnect") })
	defer func() {
		s.unregisterPeer(pc)
		pc.close(websocket.StatusNormalClosure, "")
	}()
	var ack [relayHeaderRegisterSize]byte
	ack[0] = relayTypeRegisterAck
	copy(ack[1:33], connPeer[:])
	ackCtx, ackCancel := context.WithTimeout(s.ctx, 5*time.Second)
	aerr := ws.Write(ackCtx, websocket.MessageBinary, ack[:])
	ackCancel()
	if aerr != nil {
		return
	}
	writeDone := make(chan struct{})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer close(writeDone)
		s.peerWriteLoop(pc)
	}()
	defer func() {
		pc.close(websocket.StatusNormalClosure, "")
		<-writeDone
	}()
	for {
		mt, frame, err := ws.Read(s.ctx)
		if err != nil {
			return
		}
		if mt != websocket.MessageBinary || len(frame) < relayHeaderRegisterSize {
			s.packetsDropped.Add(1)
			continue
		}
		switch frame[0] {
		case relayTypeRegister:
			var src PeerID
			copy(src[:], frame[1:33])
			if src != connPeer {
				s.authFailures.Add(1)
				s.packetsDropped.Add(1)
				continue
			}
			var reAck [relayHeaderRegisterSize]byte
			reAck[0] = relayTypeRegisterAck
			copy(reAck[1:33], connPeer[:])
			select {
			case pc.sendCh <- reAck[:]:
			case <-pc.done:
				return
			default:
			}
		case relayTypeForward:
			if len(frame) <= relayHeaderForwardSize {
				s.packetsDropped.Add(1)
				continue
			}
			var src, dst PeerID
			copy(src[:], frame[1:33])
			copy(dst[:], frame[33:65])
			if src != connPeer {
				s.authFailures.Add(1)
				s.packetsDropped.Add(1)
				continue
			}
			payload := frame[relayHeaderForwardSize:]
			if dst.IsZero() || len(payload) > s.maxPacketBytes {
				s.packetsDropped.Add(1)
				continue
			}
			s.mu.RLock()
			target := s.peers[dst]
			s.mu.RUnlock()
			if target == nil {
				s.packetsDropped.Add(1)
				continue
			}
			out := make([]byte, relayHeaderDeliverSize+len(payload))
			out[0] = relayTypeForward
			copy(out[1:33], connPeer[:])
			copy(out[33:], payload)
			select {
			case target.sendCh <- out:
				s.packetsForwarded.Add(1)
				s.bytesForwarded.Add(uint64(len(payload)))
			case <-target.done:
				s.packetsDropped.Add(1)
			default:
				s.packetsDropped.Add(1)
			}
		default:
			s.packetsDropped.Add(1)
		}
	}
}
func (s *WSSRelayServer) registerPeer(peer PeerID, ws *websocket.Conn) (*wssPeerConn, *wssPeerConn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, false
	}
	prev := s.peers[peer]
	if prev == nil && len(s.peers) >= s.maxPeers {
		return nil, nil, false
	}
	pc := &wssPeerConn{peer: peer, ws: ws, sendCh: make(chan []byte, s.sendQueueSize), done: make(chan struct{})}
	s.peers[peer] = pc
	return pc, prev, true
}
func (s *WSSRelayServer) unregisterPeer(pc *wssPeerConn) {
	if pc == nil {
		return
	}
	s.mu.Lock()
	if cur := s.peers[pc.peer]; cur == pc {
		delete(s.peers, pc.peer)
	}
	s.mu.Unlock()
}
func (s *WSSRelayServer) peerWriteLoop(pc *wssPeerConn) {
	pingTicker := time.NewTicker(s.pingInterval)
	defer pingTicker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-pc.done:
			return
		case pkt := <-pc.sendCh:
			wctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			err := pc.ws.Write(wctx, websocket.MessageBinary, pkt)
			cancel()
			if err != nil {
				pc.close(websocket.StatusGoingAway, "write error")
				return
			}
		case <-pingTicker.C:
			pctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			err := pc.ws.Ping(pctx)
			cancel()
			if err != nil {
				pc.close(websocket.StatusGoingAway, "ping timeout")
				return
			}
		}
	}
}

type WSSRelayClientOptions struct {
	AuthToken   string
	DialTimeout time.Duration
	HTTPClient  *http.Client
}
type WSSRelayClient struct {
	localPeer           PeerID
	relayURL, authToken string
	dialTimeout         time.Duration
	httpClient          *http.Client
	ctx                 context.Context
	canc                context.CancelFunc
	wg                  sync.WaitGroup
	closeOnce           sync.Once
	connMu, writeMu     sync.Mutex
	conn                *websocket.Conn
	recvCh              chan udpRelayInbound
}

var _ RelayTransport = (*WSSRelayClient)(nil)

func NormalizeWSSRelayURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty wss relay url")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid relay url %q: %w", raw, err)
	}
	switch strings.ToLower(strings.TrimSpace(u.Scheme)) {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
		u.Scheme = strings.ToLower(u.Scheme)
	default:
		return "", fmt.Errorf("unsupported wss relay scheme %q", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("missing host in relay url %q", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.Path, u.Fragment, u.RawFragment = cmp.Or(u.Path, "/relay"), "", ""
	return u.String(), nil
}
func isWSSRelayURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "ws://") || strings.HasPrefix(lower, "wss://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}
func NewWSSRelayClient(ctx context.Context, localPeer PeerID, rawURL string, opts WSSRelayClientOptions) (*WSSRelayClient, error) {
	if localPeer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	normURL, err := NormalizeWSSRelayURL(rawURL)
	if err != nil {
		return nil, err
	}
	dialTimeout := opts.DialTimeout
	zzIf(dialTimeout <= 0, func() { dialTimeout = defaultWSSDialTimeout })
	httpCli := opts.HTTPClient
	if httpCli == nil {
		baseDialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ReadBufferSize = 256 << 10
		tr.WriteBufferSize = 256 << 10
		tr.DialContext = func(dctx context.Context, network, addr string) (net.Conn, error) {
			conn, derr := baseDialer.DialContext(dctx, network, addr)
			if derr != nil {
				return nil, derr
			}
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetNoDelay(true)
				_ = tc.SetReadBuffer(256 << 10)
				_ = tc.SetWriteBuffer(256 << 10)
			}
			return conn, nil
		}
		httpCli = &http.Client{Transport: tr}
	}
	clientCtx, cancel := context.WithCancel(context.Background())
	c, parent := &WSSRelayClient{localPeer: localPeer, relayURL: normURL, authToken: strings.TrimSpace(opts.AuthToken), dialTimeout: dialTimeout, httpClient: httpCli, ctx: clientCtx, canc: cancel, recvCh: make(chan udpRelayInbound, defaultRecvQueueSize)}, ctx
	zzIf(parent == nil, func() { parent = context.Background() })
	dctx, dcancel := context.WithTimeout(parent, dialTimeout)
	ws, derr := c.dialAndRegister(dctx)
	dcancel()
	if derr != nil {
		cancel()
		return nil, derr
	}
	c.connMu.Lock()
	c.conn = ws
	c.connMu.Unlock()
	c.wg.Add(1)
	go c.runLoop(ws)
	return c, nil
}
func (c *WSSRelayClient) dialAndRegister(ctx context.Context) (*websocket.Conn, error) {
	var hdr http.Header
	if c.authToken != "" {
		hdr = make(http.Header, 1)
		hdr.Set("Authorization", "Bearer "+c.authToken)
	}
	ws, resp, err := websocket.Dial(ctx, c.relayURL, &websocket.DialOptions{HTTPClient: c.httpClient, HTTPHeader: hdr})
	if err != nil {
		if resp != nil {
			zzIf(resp.Body != nil, func() { _ = resp.Body.Close() })
			return nil, fmt.Errorf("dial wss relay %s (http %d): %w", c.relayURL, resp.StatusCode, err)
		}
		return nil, fmt.Errorf("dial wss relay %s: %w", c.relayURL, err)
	}
	ws.SetReadLimit(int64(maxUDPPacketSize))
	var reg [relayHeaderRegisterSize]byte
	reg[0] = relayTypeRegister
	copy(reg[1:33], c.localPeer[:])
	if werr := ws.Write(ctx, websocket.MessageBinary, reg[:]); werr != nil {
		_ = ws.CloseNow()
		return nil, fmt.Errorf("register with wss relay: %w", werr)
	}
	for {
		mt, frame, rerr := ws.Read(ctx)
		if rerr != nil {
			_ = ws.CloseNow()
			return nil, fmt.Errorf("await wss relay ack: %w", rerr)
		}
		if mt != websocket.MessageBinary || len(frame) < relayHeaderRegisterSize {
			continue
		}
		if frame[0] == relayTypeRegisterAck {
			var pid PeerID
			copy(pid[:], frame[1:33])
			if pid == c.localPeer {
				return ws, nil
			}
		}
		zzIf(frame[0] == relayTypeForward && len(frame) > relayHeaderDeliverSize, func() { c.enqueueInbound(frame) })
	}
}
func (c *WSSRelayClient) enqueueInbound(frame []byte) {
	if len(frame) <= relayHeaderDeliverSize || frame[0] != relayTypeForward {
		return
	}
	var src PeerID
	copy(src[:], frame[1:33])
	if src.IsZero() {
		return
	}
	payload := make([]byte, len(frame)-relayHeaderDeliverSize)
	copy(payload, frame[relayHeaderDeliverSize:])
	select {
	case c.recvCh <- udpRelayInbound{src: src, payload: payload}:
	case <-c.ctx.Done():
	default:
	}
}
func (c *WSSRelayClient) runLoop(ws *websocket.Conn) {
	defer c.wg.Done()
	backoff := 250 * time.Millisecond
	const maxBackoff = 5 * time.Second
	for {
		for ws != nil {
			mt, frame, err := ws.Read(c.ctx)
			if err != nil {
				c.connMu.Lock()
				zzIf(c.conn == ws, func() { c.conn = nil })
				c.connMu.Unlock()
				_ = ws.CloseNow()
				ws = nil
				break
			}
			backoff = 250 * time.Millisecond
			zzIf(mt == websocket.MessageBinary, func() { c.enqueueInbound(frame) })
		}
		if c.ctx.Err() != nil {
			return
		}
		timer := time.NewTimer(backoff)
		select {
		case <-c.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		backoff = min(backoff, maxBackoff)
		rctx, rcancel := context.WithTimeout(c.ctx, c.dialTimeout)
		nextWS, err := c.dialAndRegister(rctx)
		rcancel()
		if err != nil {
			continue
		}
		c.connMu.Lock()
		if c.ctx.Err() != nil {
			c.connMu.Unlock()
			_ = nextWS.CloseNow()
			return
		}
		c.conn = nextWS
		c.connMu.Unlock()
		ws, backoff = nextWS, 250*time.Millisecond
	}
}
func (c *WSSRelayClient) URL() string { return c.relayURL }
func (c *WSSRelayClient) Send(ctx context.Context, dst PeerID, payload []byte) error {
	if c.ctx.Err() != nil {
		return net.ErrClosed
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if dst.IsZero() {
		return ErrInvalidPeerID
	}
	c.connMu.Lock()
	ws := c.conn
	c.connMu.Unlock()
	if ws == nil {
		return errors.New("wss relay reconnecting")
	}
	totalLen := relayHeaderForwardSize + len(payload)
	var out []byte
	if totalLen <= maxUDPPacketSize {
		pooled := relayPacketBufPool.Get().(*[]byte)
		out = (*pooled)[:totalLen]
		defer relayPacketBufPool.Put(pooled)
	} else {
		out = make([]byte, totalLen)
	}
	out[0] = relayTypeForward
	copy(out[1:33], c.localPeer[:])
	copy(out[33:65], dst[:])
	copy(out[65:], payload)
	wctx := c.ctx
	var cancel context.CancelFunc
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			wctx, cancel = context.WithDeadline(c.ctx, dl)
		} else {
			wctx, cancel = context.WithTimeout(c.ctx, 5*time.Second)
		}
	} else {
		wctx, cancel = context.WithTimeout(c.ctx, 5*time.Second)
	}
	defer cancel()
	c.writeMu.Lock()
	err := ws.Write(wctx, websocket.MessageBinary, out)
	c.writeMu.Unlock()
	return err
}
func (c *WSSRelayClient) Receive(ctx context.Context) (PeerID, []byte, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	select {
	case pkt := <-c.recvCh:
		return pkt.src, pkt.payload, nil
	case <-c.ctx.Done():
		return ZeroPeerID, nil, net.ErrClosed
	case <-ctx.Done():
		return ZeroPeerID, nil, ctx.Err()
	}
}
func (c *WSSRelayClient) Close() error {
	c.closeOnce.Do(func() {
		c.canc()
		c.connMu.Lock()
		ws := c.conn
		c.conn = nil
		c.connMu.Unlock()
		zzIf(ws != nil, func() { _ = ws.Close(websocket.StatusNormalClosure, "closed") })
		c.wg.Wait()
	})
	return nil
}
