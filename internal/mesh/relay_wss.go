package mesh

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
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
const (
	wssHighPriorityMaxBytes = 256
	wssHighPriorityQueueCap = 256
	wssClientBulkQueueSize  = 128
	wssBulkMaxBatchFrames   = 12
	wssBulkMaxBatchBytes    = 16 << 10
)

type WSSRelayConfig struct {
	AuthToken                               string
	RequirePeerAuth                         bool
	MaxPeers, MaxPacketBytes, SendQueueSize int
	PingInterval                            time.Duration
	ExtraHealthStats                        func() map[string]any
}

type wssServerItem struct {
	isControl bool
	raw       []byte
	src       PeerID
	payload   []byte
	pooled    *[]byte
}

type wssPeerConn struct {
	peer          PeerID
	ws            *websocket.Conn
	authenticated bool
	batchCapable  bool
	hiSendCh      chan wssServerItem
	sendCh        chan wssServerItem
	done          chan struct{}
	writeCtx      context.Context
	writeCancel   context.CancelFunc
	closeOnce     sync.Once
}

func (p *wssPeerConn) close(code websocket.StatusCode, reason string) {
	p.closeOnce.Do(func() {
		p.writeCancel()
		close(p.done)
		zzIf(p.ws != nil, func() { _ = p.ws.Close(code, reason) })
	})
}

type wssPeerGroup struct {
	peer          PeerID
	sessionID     string
	authenticated bool
	mu            sync.RWMutex
	conns         []*wssPeerConn
	closed        atomic.Bool
	rr            atomic.Uint64
}

func (g *wssPeerGroup) pickConnForPayload(payloadLen int) *wssPeerConn {
	g.mu.RLock()
	n := len(g.conns)
	if n == 0 {
		g.mu.RUnlock()
		return nil
	}
	if n == 1 {
		pc := g.conns[0]
		g.mu.RUnlock()
		return pc
	}
	// Dedicate stripe 0 to small low-latency packets (HID, PLI, QUIC ACKs) so
	// they never queue behind bulk video in the kernel TCP send buffer.
	if payloadLen <= wssHighPriorityMaxBytes {
		pc := g.conns[0]
		g.mu.RUnlock()
		return pc
	}
	idx := 1 + int(g.rr.Add(1)%uint64(n-1))
	pc := g.conns[idx]
	g.mu.RUnlock()
	return pc
}

func (g *wssPeerGroup) closeAll(code websocket.StatusCode, reason string) {
	g.closed.Store(true)
	g.mu.RLock()
	conns := append([]*wssPeerConn(nil), g.conns...)
	g.mu.RUnlock()
	for _, pc := range conns {
		pc.close(code, reason)
	}
}

type WSSRelayServer struct {
	authToken                                                      string
	requirePeerAuth                                                bool
	maxPeers, maxPacketBytes, sendQueueSize                        int
	pingInterval                                                   time.Duration
	extraHealthStats                                               func() map[string]any
	replay                                                         *relayReplayCache
	mux                                                            *http.ServeMux
	ctx                                                            context.Context
	canc                                                           context.CancelFunc
	wg                                                             sync.WaitGroup
	closeOnce                                                      sync.Once
	mu                                                             sync.RWMutex
	closed                                                         bool
	peers                                                          map[PeerID]*wssPeerGroup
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
	s, mux := &WSSRelayServer{
		authToken:        strings.TrimSpace(cfg.AuthToken),
		requirePeerAuth:  cfg.RequirePeerAuth,
		maxPeers:         maxPeers,
		maxPacketBytes:   maxPacketBytes,
		sendQueueSize:    sendQueueSize,
		pingInterval:     pingInterval,
		extraHealthStats: cfg.ExtraHealthStats,
		replay:           newRelayReplayCache(defaultRelayReplayCacheMax, defaultRelayReplayWindow),
		ctx:              ctx,
		canc:             cancel,
		peers:            make(map[PeerID]*wssPeerGroup),
	}, http.NewServeMux()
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
		groups := make([]*wssPeerGroup, 0, len(s.peers))
		for pid, g := range s.peers {
			groups = append(groups, g)
			delete(s.peers, pid)
		}
		s.mu.Unlock()
		for _, g := range groups {
			g.closeAll(websocket.StatusGoingAway, "relay closing")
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
	batchCapable := hasRelayCap(r.Header.Get(relayCapsHeader), relayCapBatchV1)
	stripeSession := strings.TrimSpace(r.Header.Get(relayStripeHeader))
	if len(stripeSession) > 64 {
		stripeSession = stripeSession[:64]
	}
	if batchCapable {
		w.Header().Set(relayCapsHeader, relayCapBatchV1)
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	readLimit := s.maxPacketBytes + relayHeaderForwardSize + 64
	if batchCapable && relayWSSBatchReadLimit > readLimit {
		readLimit = relayWSSBatchReadLimit
	}
	ws.SetReadLimit(int64(readLimit))
	regCtx, regCancel := context.WithTimeout(s.ctx, 10*time.Second)
	msgType, firstFrame, rerr := ws.Read(regCtx)
	regCancel()
	if rerr != nil || msgType != websocket.MessageBinary || len(firstFrame) < relayHeaderRegisterSize {
		_ = ws.Close(websocket.StatusPolicyViolation, "expected initial relay registration frame")
		return
	}
	var connPeer PeerID
	var peerAuthed bool
	switch firstFrame[0] {
	case relayTypeRegisterSigned:
		now := time.Now()
		pid, replayKey, valid := verifySignedRelayRegisterFrame(firstFrame, now)
		if !valid || len(firstFrame) != relayRegisterSignedSize || !s.replay.CheckAndRecord(replayKey, now) {
			s.authFailures.Add(1)
			_ = ws.Close(websocket.StatusPolicyViolation, "invalid signed relay registration")
			return
		}
		connPeer, peerAuthed = pid, true
	case relayTypeRegister:
		if s.requirePeerAuth {
			s.authFailures.Add(1)
			_ = ws.Close(websocket.StatusPolicyViolation, "signed peer registration required")
			return
		}
		copy(connPeer[:], firstFrame[1:33])
	default:
		_ = ws.Close(websocket.StatusPolicyViolation, "expected initial relay registration frame")
		return
	}
	if connPeer.IsZero() {
		_ = ws.Close(websocket.StatusPolicyViolation, "invalid peer id")
		return
	}
	pc, group, prev, ok, authErr := s.registerPeer(connPeer, ws, peerAuthed, batchCapable, stripeSession)
	if !ok {
		if authErr {
			s.authFailures.Add(1)
			_ = ws.Close(websocket.StatusPolicyViolation, "cannot supersede authenticated peer without signature")
			return
		}
		s.packetsDropped.Add(1)
		_ = ws.Close(websocket.StatusPolicyViolation, "relay full or closing")
		return
	}
	zzIf(prev != nil, func() { prev.closeAll(websocket.StatusNormalClosure, "superseded by reconnect") })
	defer func() {
		s.unregisterPeer(group, pc)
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

	readBuf := make([]byte, 0, min(readLimit, 65536))
	var (
		lastDst    PeerID
		lastTarget *wssPeerGroup
	)
	resolveTarget := func(dst PeerID) *wssPeerGroup {
		if dst.IsZero() {
			return nil
		}
		if lastTarget != nil && dst == lastDst && !lastTarget.closed.Load() {
			return lastTarget
		}
		s.mu.RLock()
		target := s.peers[dst]
		s.mu.RUnlock()
		if target != nil {
			lastDst = dst
			lastTarget = target
		}
		return target
	}

	for {
		mt, reader, err := ws.Reader(s.ctx)
		if err != nil {
			return
		}
		frame, rerr := readWSSMessageInto(reader, readBuf, readLimit)
		if rerr != nil {
			return
		}
		if cap(frame) > cap(readBuf) {
			readBuf = frame[:0]
		}
		if mt != websocket.MessageBinary || len(frame) < relayHeaderRegisterSize {
			s.packetsDropped.Add(1)
			continue
		}
		switch frame[0] {
		case relayTypeRegister, relayTypeRegisterSigned:
			var src PeerID
			if frame[0] == relayTypeRegisterSigned {
				now := time.Now()
				pid, replayKey, valid := verifySignedRelayRegisterFrame(frame, now)
				if !valid || len(frame) != relayRegisterSignedSize || pid != connPeer || !s.replay.CheckAndRecord(replayKey, now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				src = pid
			} else {
				copy(src[:], frame[1:33])
				if src != connPeer {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
			}
			reAck := make([]byte, relayHeaderRegisterSize)
			reAck[0] = relayTypeRegisterAck
			copy(reAck[1:33], connPeer[:])
			select {
			case pc.sendCh <- wssServerItem{isControl: true, raw: reAck}:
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
			target := resolveTarget(dst)
			if target == nil {
				s.packetsDropped.Add(1)
				continue
			}
			s.enqueueDelivery(target, connPeer, payload)
		case relayTypeForwardBatch:
			if len(frame) < 1+32+32+2 {
				s.packetsDropped.Add(1)
				continue
			}
			var src PeerID
			copy(src[:], frame[1:33])
			if src != connPeer {
				s.authFailures.Add(1)
				s.packetsDropped.Add(1)
				continue
			}
			off := 33
			for off+34 <= len(frame) {
				var dst PeerID
				copy(dst[:], frame[off:off+32])
				plen := int(binary.BigEndian.Uint16(frame[off+32 : off+34]))
				off += 34
				if plen == 0 || off+plen > len(frame) {
					s.packetsDropped.Add(1)
					break
				}
				payload := frame[off : off+plen]
				off += plen
				if dst.IsZero() || plen > s.maxPacketBytes {
					s.packetsDropped.Add(1)
					continue
				}
				target := resolveTarget(dst)
				if target == nil {
					s.packetsDropped.Add(1)
					continue
				}
				s.enqueueDelivery(target, connPeer, payload)
			}
		default:
			s.packetsDropped.Add(1)
		}
	}
}

func (s *WSSRelayServer) enqueueDelivery(target *wssPeerGroup, src PeerID, payload []byte) {
	dstPC := target.pickConnForPayload(len(payload))
	if dstPC == nil {
		s.packetsDropped.Add(1)
		return
	}
	pooled, cp := getRelayBuf(len(payload))
	copy(cp, payload)
	item := wssServerItem{src: src, payload: cp, pooled: pooled}
	ch := dstPC.sendCh
	if len(payload) <= wssHighPriorityMaxBytes {
		ch = dstPC.hiSendCh
	}
	select {
	case ch <- item:
		s.packetsForwarded.Add(1)
		s.bytesForwarded.Add(uint64(len(payload)))
	case <-dstPC.done:
		putRelayBuf(pooled)
		s.packetsDropped.Add(1)
	default:
		// Drop-oldest to avoid TCP/queue head-of-line bufferbloat under S4 loss.
		select {
		case stale := <-ch:
			putRelayBuf(stale.pooled)
			s.packetsDropped.Add(1)
		default:
		}
		select {
		case ch <- item:
			s.packetsForwarded.Add(1)
			s.bytesForwarded.Add(uint64(len(payload)))
		default:
			putRelayBuf(pooled)
			s.packetsDropped.Add(1)
		}
	}
}

func (s *WSSRelayServer) registerPeer(peer PeerID, ws *websocket.Conn, authenticated, batchCapable bool, sessionID string) (*wssPeerConn, *wssPeerGroup, *wssPeerGroup, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, nil, false, false
	}
	prev := s.peers[peer]
	if prev != nil && prev.authenticated && !authenticated {
		return nil, nil, nil, false, true
	}
	wctx, wcancel := context.WithCancel(s.ctx)
	pc := &wssPeerConn{
		peer:          peer,
		ws:            ws,
		authenticated: authenticated,
		batchCapable:  batchCapable,
		hiSendCh:      make(chan wssServerItem, wssHighPriorityQueueCap),
		sendCh:        make(chan wssServerItem, s.sendQueueSize),
		done:          make(chan struct{}),
		writeCtx:      wctx,
		writeCancel:   wcancel,
	}
	if prev != nil && sessionID != "" && prev.sessionID == sessionID {
		prev.mu.Lock()
		if len(prev.conns) < relayMaxStripes {
			prev.conns = append(prev.conns, pc)
			prev.mu.Unlock()
			return pc, prev, nil, true, false
		}
		prev.mu.Unlock()
		wcancel()
		return nil, nil, nil, false, false
	}
	if prev == nil && len(s.peers) >= s.maxPeers {
		wcancel()
		return nil, nil, nil, false, false
	}
	group := &wssPeerGroup{
		peer:          peer,
		sessionID:     sessionID,
		authenticated: authenticated,
		conns:         []*wssPeerConn{pc},
	}
	s.peers[peer] = group
	return pc, group, prev, true, false
}

func (s *WSSRelayServer) unregisterPeer(group *wssPeerGroup, pc *wssPeerConn) {
	if group == nil || pc == nil {
		return
	}
	group.mu.Lock()
	for i, c := range group.conns {
		if c == pc {
			group.conns = append(group.conns[:i], group.conns[i+1:]...)
			break
		}
	}
	empty := len(group.conns) == 0
	group.mu.Unlock()
	if empty {
		group.closed.Store(true)
		s.mu.Lock()
		if cur := s.peers[group.peer]; cur == group {
			delete(s.peers, group.peer)
		}
		s.mu.Unlock()
	}
}

func (s *WSSRelayServer) peerWriteLoop(pc *wssPeerConn) {
	pingTicker := time.NewTicker(s.pingInterval)
	defer pingTicker.Stop()
	defer func() {
		for {
			select {
			case item := <-pc.hiSendCh:
				putRelayBuf(item.pooled)
			case item := <-pc.sendCh:
				putRelayBuf(item.pooled)
			default:
				return
			}
		}
	}()

	writeBufPtr := wssBatchBufPool.Get().(*[]byte)
	writeBuf := (*writeBufPtr)[:0]
	defer func() {
		*writeBufPtr = writeBuf[:0]
		wssBatchBufPool.Put(writeBufPtr)
	}()

	var batch [relayMaxBatchFrames]wssServerItem
	for {
		var first wssServerItem
		var fromHi bool
		// Strictly prioritize high-priority small packets (HID, PLI, QUIC ACKs).
		select {
		case first = <-pc.hiSendCh:
			fromHi = true
		default:
			select {
			case <-s.ctx.Done():
				return
			case <-pc.done:
				return
			case first = <-pc.hiSendCh:
				fromHi = true
			case first = <-pc.sendCh:
			case <-pingTicker.C:
				pctx, cancel := context.WithTimeout(pc.writeCtx, 5*time.Second)
				err := pc.ws.Ping(pctx)
				cancel()
				if err != nil {
					pc.close(websocket.StatusGoingAway, "ping timeout")
					return
				}
				continue
			}
		}
		if first.isControl {
			err := pc.ws.Write(pc.writeCtx, websocket.MessageBinary, first.raw)
			if err != nil {
				pc.close(websocket.StatusGoingAway, "write error")
				return
			}
			continue
		}
		batch[0] = first
		count := 1
		totalBytes := 34 + len(first.payload)
		var deferredControl *wssServerItem
		if pc.batchCapable {
			if fromHi {
				for count < relayMaxBatchFrames && totalBytes < wssBulkMaxBatchBytes {
					select {
					case next := <-pc.hiSendCh:
						if next.isControl {
							cp := next
							deferredControl = &cp
							goto flushBatch
						}
						batch[count] = next
						count++
						totalBytes += 34 + len(next.payload)
					default:
						goto flushBatch
					}
				}
			} else {
				for count < wssBulkMaxBatchFrames && totalBytes < wssBulkMaxBatchBytes {
					select {
					case next := <-pc.hiSendCh:
						// Immediately preempt bulk batching by placing hi-prio item in the same flush.
						if next.isControl {
							cp := next
							deferredControl = &cp
							goto flushBatch
						}
						batch[count] = next
						count++
						goto flushBatch
					default:
					}
					select {
					case next := <-pc.sendCh:
						if next.isControl {
							cp := next
							deferredControl = &cp
							goto flushBatch
						}
						batch[count] = next
						count++
						totalBytes += 34 + len(next.payload)
					default:
						goto flushBatch
					}
				}
			}
		}
	flushBatch:
		writeBuf = writeBuf[:0]
		if count == 1 || !pc.batchCapable {
			it := batch[0]
			writeBuf = append(writeBuf, relayTypeForward)
			writeBuf = append(writeBuf, it.src[:]...)
			writeBuf = append(writeBuf, it.payload...)
			putRelayBuf(it.pooled)
		} else {
			writeBuf = append(writeBuf, relayTypeDeliverBatch)
			for i := 0; i < count; i++ {
				it := batch[i]
				writeBuf = appendDeliverBatchEntry(writeBuf, it.src, it.payload)
				putRelayBuf(it.pooled)
			}
		}
		if err := pc.ws.Write(pc.writeCtx, websocket.MessageBinary, writeBuf); err != nil {
			pc.close(websocket.StatusGoingAway, "write error")
			return
		}
		if deferredControl != nil {
			if err := pc.ws.Write(pc.writeCtx, websocket.MessageBinary, deferredControl.raw); err != nil {
				pc.close(websocket.StatusGoingAway, "write error")
				return
			}
		}
	}
}

type WSSRelayClientOptions struct {
	AuthToken   string
	Identity    *Identity
	DialTimeout time.Duration
	HTTPClient  *http.Client
	// Stripes configures parallel striped WebSocket connections (1..8) to eliminate
	// single-TCP head-of-line blocking under high-RTT + packet loss enterprise networks.
	// Defaults to 1 when <= 1.
	Stripes int
}

type wssClientOutbound struct {
	dst     PeerID
	payload []byte
	pooled  *[]byte
}

type wssClientStripe struct {
	conn         atomic.Pointer[websocket.Conn]
	batchCapable atomic.Bool
	hiSendCh     chan wssClientOutbound
	sendCh       chan wssClientOutbound
}

type WSSRelayClient struct {
	localPeer           PeerID
	privKey             ed25519.PrivateKey
	relayURL, authToken string
	sessionID           string
	dialTimeout         time.Duration
	httpClient          *http.Client
	ctx                 context.Context
	canc                context.CancelFunc
	wg                  sync.WaitGroup
	closeOnce           sync.Once
	stripes             []*wssClientStripe
	stripeRR            atomic.Uint64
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
		tr.DisableCompression = true
		tr.ReadBufferSize = 256 << 10
		tr.WriteBufferSize = 256 << 10
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{ClientSessionCache: defaultWSSClientSessionCache}
		} else if tr.TLSClientConfig.ClientSessionCache == nil {
			tlsCfg := tr.TLSClientConfig.Clone()
			tlsCfg.ClientSessionCache = defaultWSSClientSessionCache
			tr.TLSClientConfig = tlsCfg
		}
		tr.DialContext = func(dctx context.Context, network, addr string) (net.Conn, error) {
			conn, derr := baseDialer.DialContext(dctx, network, addr)
			if derr != nil {
				return nil, derr
			}
			if tc, ok := conn.(*net.TCPConn); ok {
				tuneTCPSocketBuffers(tc)
			}
			return conn, nil
		}
		httpCli = &http.Client{Transport: tr}
	}
	var privKey ed25519.PrivateKey
	if opts.Identity != nil && opts.Identity.PeerID == localPeer && len(opts.Identity.PrivateKey) == ed25519.PrivateKeySize {
		privKey = make(ed25519.PrivateKey, len(opts.Identity.PrivateKey))
		copy(privKey, opts.Identity.PrivateKey)
	}
	numStripes := opts.Stripes
	if numStripes < 1 {
		numStripes = 1
	}
	if numStripes > relayMaxStripes {
		numStripes = relayMaxStripes
	}
	var sessionID string
	if numStripes > 1 {
		var sid [12]byte
		_, _ = rand.Read(sid[:])
		sessionID = hex.EncodeToString(sid[:])
	}
	clientCtx, cancel := context.WithCancel(context.Background())
	stripes := make([]*wssClientStripe, numStripes)
	for i := range stripes {
		stripes[i] = &wssClientStripe{
			hiSendCh: make(chan wssClientOutbound, wssHighPriorityQueueCap),
			sendCh:   make(chan wssClientOutbound, wssClientBulkQueueSize),
		}
	}
	c, parent := &WSSRelayClient{
		localPeer:   localPeer,
		privKey:     privKey,
		relayURL:    normURL,
		authToken:   strings.TrimSpace(opts.AuthToken),
		sessionID:   sessionID,
		dialTimeout: dialTimeout,
		httpClient:  httpCli,
		ctx:         clientCtx,
		canc:        cancel,
		stripes:     stripes,
		recvCh:      make(chan udpRelayInbound, defaultRecvQueueSize),
	}, ctx
	zzIf(parent == nil, func() { parent = context.Background() })
	dctx, dcancel := context.WithTimeout(parent, dialTimeout)
	ws0, batchCap0, derr := c.dialAndRegister(dctx)
	dcancel()
	if derr != nil {
		cancel()
		return nil, derr
	}
	stripes[0].batchCapable.Store(batchCap0)
	stripes[0].conn.Store(ws0)
	c.wg.Add(2)
	go c.runStripeReadLoop(stripes[0], ws0)
	go c.runStripeWriteLoop(stripes[0])

	for i := 1; i < numStripes; i++ {
		st := stripes[i]
		c.wg.Add(2)
		go c.runStripeReadLoop(st, nil)
		go c.runStripeWriteLoop(st)
	}
	return c, nil
}
func (c *WSSRelayClient) dialAndRegister(ctx context.Context) (*websocket.Conn, bool, error) {
	hdr := make(http.Header, 3)
	hdr.Set(relayCapsHeader, relayCapBatchV1)
	if c.authToken != "" {
		hdr.Set("Authorization", "Bearer "+c.authToken)
	}
	if c.sessionID != "" {
		hdr.Set(relayStripeHeader, c.sessionID)
	}
	ws, resp, err := websocket.Dial(ctx, c.relayURL, &websocket.DialOptions{
		HTTPClient:      c.httpClient,
		HTTPHeader:      hdr,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		if resp != nil {
			zzIf(resp.Body != nil, func() { _ = resp.Body.Close() })
			return nil, false, fmt.Errorf("dial wss relay %s (http %d): %w", c.relayURL, resp.StatusCode, err)
		}
		return nil, false, fmt.Errorf("dial wss relay %s: %w", c.relayURL, err)
	}
	batchCapable := resp != nil && hasRelayCap(resp.Header.Get(relayCapsHeader), relayCapBatchV1)
	readLimit := int64(maxUDPPacketSize)
	if batchCapable && int64(relayWSSBatchReadLimit) > readLimit {
		readLimit = int64(relayWSSBatchReadLimit)
	}
	ws.SetReadLimit(readLimit)
	var regBytes []byte
	if len(c.privKey) == ed25519.PrivateKeySize {
		var berr error
		regBytes, berr = buildSignedRelayRegisterFrame(c.localPeer, c.privKey, nil, time.Now())
		if berr != nil {
			_ = ws.CloseNow()
			return nil, false, fmt.Errorf("sign wss relay registration: %w", berr)
		}
	} else {
		var reg [relayHeaderRegisterSize]byte
		reg[0] = relayTypeRegister
		copy(reg[1:33], c.localPeer[:])
		regBytes = reg[:]
	}
	if werr := ws.Write(ctx, websocket.MessageBinary, regBytes); werr != nil {
		_ = ws.CloseNow()
		return nil, false, fmt.Errorf("register with wss relay: %w", werr)
	}
	for {
		mt, frame, rerr := ws.Read(ctx)
		if rerr != nil {
			_ = ws.CloseNow()
			return nil, false, fmt.Errorf("await wss relay ack: %w", rerr)
		}
		if mt != websocket.MessageBinary || len(frame) < relayHeaderRegisterSize {
			continue
		}
		if frame[0] == relayTypeRegisterAck {
			var pid PeerID
			copy(pid[:], frame[1:33])
			if pid == c.localPeer {
				return ws, batchCapable, nil
			}
		}
		c.enqueueInbound(frame)
	}
}
func (c *WSSRelayClient) enqueueInbound(frame []byte) {
	if len(frame) < 2 {
		return
	}
	switch frame[0] {
	case relayTypeForward:
		if len(frame) <= relayHeaderDeliverSize {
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
	case relayTypeDeliverBatch:
		off := 1
		for off+34 <= len(frame) {
			var src PeerID
			copy(src[:], frame[off:off+32])
			plen := int(binary.BigEndian.Uint16(frame[off+32 : off+34]))
			off += 34
			if plen == 0 || off+plen > len(frame) {
				break
			}
			if !src.IsZero() {
				payload := make([]byte, plen)
				copy(payload, frame[off:off+plen])
				select {
				case c.recvCh <- udpRelayInbound{src: src, payload: payload}:
				case <-c.ctx.Done():
					return
				default:
				}
			}
			off += plen
		}
	}
}
func (c *WSSRelayClient) runStripeReadLoop(st *wssClientStripe, ws *websocket.Conn) {
	defer c.wg.Done()
	const minBackoff = 50 * time.Millisecond
	const maxBackoff = 5 * time.Second
	backoff := minBackoff
	readBuf := make([]byte, 0, 65536)
	for {
		for ws != nil {
			mt, reader, err := ws.Reader(c.ctx)
			if err != nil {
				st.conn.CompareAndSwap(ws, nil)
				_ = ws.CloseNow()
				ws = nil
				break
			}
			frame, rerr := readWSSMessageInto(reader, readBuf, relayWSSBatchReadLimit)
			if rerr != nil {
				st.conn.CompareAndSwap(ws, nil)
				_ = ws.CloseNow()
				ws = nil
				break
			}
			if cap(frame) > cap(readBuf) {
				readBuf = frame[:0]
			}
			backoff = minBackoff
			if mt == websocket.MessageBinary {
				c.enqueueInbound(frame)
			}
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
		backoff = min(backoff*2, maxBackoff)
		rctx, rcancel := context.WithTimeout(c.ctx, c.dialTimeout)
		nextWS, batchCap, err := c.dialAndRegister(rctx)
		rcancel()
		if err != nil {
			continue
		}
		if c.ctx.Err() != nil {
			_ = nextWS.CloseNow()
			return
		}
		st.batchCapable.Store(batchCap)
		st.conn.Store(nextWS)
		ws, backoff = nextWS, minBackoff
	}
}
func (c *WSSRelayClient) runStripeWriteLoop(st *wssClientStripe) {
	defer c.wg.Done()
	defer func() {
		for {
			select {
			case item := <-st.hiSendCh:
				putRelayBuf(item.pooled)
			case item := <-st.sendCh:
				putRelayBuf(item.pooled)
			default:
				return
			}
		}
	}()

	writeBufPtr := wssBatchBufPool.Get().(*[]byte)
	writeBuf := (*writeBufPtr)[:0]
	defer func() {
		*writeBufPtr = writeBuf[:0]
		wssBatchBufPool.Put(writeBufPtr)
	}()

	var batch [relayMaxBatchFrames]wssClientOutbound
	for {
		var first wssClientOutbound
		var fromHi bool
		select {
		case first = <-st.hiSendCh:
			fromHi = true
		default:
			select {
			case <-c.ctx.Done():
				return
			case first = <-st.hiSendCh:
				fromHi = true
			case first = <-st.sendCh:
			}
		}
		batch[0] = first
		count := 1
		totalBytes := 34 + len(first.payload)
		batchCap := st.batchCapable.Load()
		if batchCap {
			if fromHi {
				for count < relayMaxBatchFrames && totalBytes < wssBulkMaxBatchBytes {
					select {
					case next := <-st.hiSendCh:
						batch[count] = next
						count++
						totalBytes += 34 + len(next.payload)
					default:
						goto encodeBatch
					}
				}
			} else {
				for count < wssBulkMaxBatchFrames && totalBytes < wssBulkMaxBatchBytes {
					select {
					case next := <-st.hiSendCh:
						batch[count] = next
						count++
						goto encodeBatch
					default:
					}
					select {
					case next := <-st.sendCh:
						batch[count] = next
						count++
						totalBytes += 34 + len(next.payload)
					default:
						goto encodeBatch
					}
				}
			}
		}
	encodeBatch:
		ws := st.conn.Load()
		if ws == nil {
			for i := 0; i < count; i++ {
				putRelayBuf(batch[i].pooled)
			}
			continue
		}
		writeBuf = writeBuf[:0]
		if count == 1 || !batchCap {
			it := batch[0]
			writeBuf = append(writeBuf, relayTypeForward)
			writeBuf = append(writeBuf, c.localPeer[:]...)
			writeBuf = append(writeBuf, it.dst[:]...)
			writeBuf = append(writeBuf, it.payload...)
			putRelayBuf(it.pooled)
		} else {
			writeBuf = appendForwardBatchHeader(writeBuf, c.localPeer)
			for i := 0; i < count; i++ {
				it := batch[i]
				writeBuf = appendForwardBatchEntry(writeBuf, it.dst, it.payload)
				putRelayBuf(it.pooled)
			}
		}
		if err := ws.Write(c.ctx, websocket.MessageBinary, writeBuf); err != nil {
			st.conn.CompareAndSwap(ws, nil)
			_ = ws.CloseNow()
		}
	}
}
func (c *WSSRelayClient) pickStripeForPayload(payloadLen int) *wssClientStripe {
	n := len(c.stripes)
	if n == 1 {
		if c.stripes[0].conn.Load() != nil {
			return c.stripes[0]
		}
		return nil
	}
	// Dedicate stripe 0 to small low-latency packets (HID, PLI, QUIC ACKs) so
	// they bypass bulk video queued in other stripes' TCP kernel send buffers.
	if payloadLen <= wssHighPriorityMaxBytes {
		if c.stripes[0].conn.Load() != nil {
			return c.stripes[0]
		}
	} else {
		start := 1 + int(c.stripeRR.Add(1)%uint64(n-1))
		for i := 0; i < n-1; i++ {
			st := c.stripes[1+((start-1+i)%(n-1))]
			if st.conn.Load() != nil {
				return st
			}
		}
	}
	for i := 0; i < n; i++ {
		if c.stripes[i].conn.Load() != nil {
			return c.stripes[i]
		}
	}
	return nil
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
	st := c.pickStripeForPayload(len(payload))
	if st == nil {
		return errors.New("wss relay reconnecting")
	}
	pooled, cp := getRelayBuf(len(payload))
	copy(cp, payload)
	item := wssClientOutbound{dst: dst, payload: cp, pooled: pooled}
	ch := st.sendCh
	if len(payload) <= wssHighPriorityMaxBytes {
		ch = st.hiSendCh
	}
	select {
	case ch <- item:
		return nil
	default:
		// Drop oldest to avoid blocking QUIC sender on TCP backpressure.
		select {
		case stale := <-ch:
			putRelayBuf(stale.pooled)
		default:
		}
		select {
		case ch <- item:
			return nil
		default:
			putRelayBuf(pooled)
			return nil
		}
	}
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
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		c.canc()
		for _, st := range c.stripes {
			if ws := st.conn.Swap(nil); ws != nil {
				_ = ws.Close(websocket.StatusNormalClosure, "closed")
			}
		}
		c.wg.Wait()
	})
	return nil
}
