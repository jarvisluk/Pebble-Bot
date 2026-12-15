package mesh

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type RelayStats struct {
	ActivePeers      int    `json:"activePeers"`
	PacketsForwarded uint64 `json:"packetsForwarded"`
	BytesForwarded   uint64 `json:"bytesForwarded"`
	PacketsDropped   uint64 `json:"packetsDropped"`
	AuthFailures     uint64 `json:"authFailures"`
	RateLimited      uint64 `json:"rateLimited"`
}
type UDPRelayConfig struct {
	ListenAddr                                 string
	PeerTTL                                    time.Duration
	MaxPeers, MaxPacketBytes, MaxPacketsPerSec int
	AuthToken                                  string
}
type udpPeerEntry struct {
	addr     net.Addr
	lastSeen time.Time
}
type udpRateBucket struct {
	tokens         float64
	last, lastSeen time.Time
}
type UDPRelayServer struct {
	pc                                                                          net.PacketConn
	ctx                                                                         context.Context
	canc                                                                        context.CancelFunc
	wg                                                                          sync.WaitGroup
	closeOnce                                                                   sync.Once
	peerTTL                                                                     time.Duration
	maxPeers, maxPacketBytes, maxPPS                                            int
	authKey                                                                     []byte
	mu                                                                          sync.RWMutex
	peers                                                                       map[PeerID]udpPeerEntry
	rlMu                                                                        sync.Mutex
	limiters                                                                    map[string]*udpRateBucket
	packetsForwarded, bytesForwarded, packetsDropped, authFailures, rateLimited atomic.Uint64
}

func StartUDPRelayServer(listenAddr string) (*UDPRelayServer, error) {
	return StartUDPRelayServerWithConfig(UDPRelayConfig{ListenAddr: listenAddr})
}
func StartUDPRelayServerWithConfig(cfg UDPRelayConfig) (*UDPRelayServer, error) {
	listenAddr, peerTTL := cmp.Or(strings.TrimSpace(cfg.ListenAddr), "127.0.0.1:0"), cfg.PeerTTL
	zzIf(peerTTL <= 0, func() { peerTTL = defaultRelayPeerTTL })
	maxPeers := cfg.MaxPeers
	zzIf(maxPeers <= 0, func() { maxPeers = defaultRelayMaxPeers })
	maxPacketBytes := cfg.MaxPacketBytes
	zzIf(maxPacketBytes <= 0, func() { maxPacketBytes = defaultRelayMaxPacketBytes })
	maxPPS := cfg.MaxPacketsPerSec
	zzIf(maxPPS <= 0, func() { maxPPS = defaultRelayMaxPPS })
	var authKey []byte
	if tok := strings.TrimSpace(cfg.AuthToken); tok != "" {
		authKey = []byte(tok)
	}
	pc, err := net.ListenPacket("udp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen udp relay %q: %w", listenAddr, err)
	}
	tuneUDPSocketBuffers(pc)
	ctx, cancel := context.WithCancel(context.Background())
	s := &UDPRelayServer{pc: pc, ctx: ctx, canc: cancel, peerTTL: peerTTL, maxPeers: maxPeers, maxPacketBytes: maxPacketBytes, maxPPS: maxPPS, authKey: authKey, peers: make(map[PeerID]udpPeerEntry), limiters: make(map[string]*udpRateBucket)}
	s.wg.Add(2)
	go s.serveLoop()
	go s.gcLoop()
	return s, nil
}
func (s *UDPRelayServer) Addr() net.Addr { return s.pc.LocalAddr() }
func (s *UDPRelayServer) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.canc()
		err = s.pc.Close()
		s.wg.Wait()
	})
	return err
}
func (s *UDPRelayServer) Stats() RelayStats {
	now := time.Now()
	s.mu.RLock()
	active := 0
	for _, entry := range s.peers {
		zzIf(now.Sub(entry.lastSeen) <= s.peerTTL, func() { active++ })
	}
	s.mu.RUnlock()
	return RelayStats{ActivePeers: active, PacketsForwarded: s.packetsForwarded.Load(), BytesForwarded: s.bytesForwarded.Load(), PacketsDropped: s.packetsDropped.Load(), AuthFailures: s.authFailures.Load(), RateLimited: s.rateLimited.Load()}
}
func computeRelayAuthTag(key, body []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	sum := mac.Sum(nil)
	return sum[:relayAuthTagSize]
}
func isValidRelayAuthTimestamp(raw []byte, now time.Time) bool {
	if len(raw) != relayAuthTimestampSize {
		return false
	}
	u := binary.BigEndian.Uint64(raw)
	if u > math.MaxInt64 {
		return false
	}
	ts := int64(u)
	diff, skew := now.Unix()-ts, int64(relayAuthMaxClockSkew/time.Second)
	return diff >= -skew && diff <= skew
}
func relayAddrIPKey(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	if ua, ok := addr.(*net.UDPAddr); ok && ua.IP != nil {
		return ua.IP.String()
	}
	if host, _, err := net.SplitHostPort(addr.String()); err == nil && host != "" {
		return host
	}
	return addr.String()
}
func (s *UDPRelayServer) allowIP(ipKey string, now time.Time) bool {
	if s.maxPPS <= 0 || ipKey == "" {
		return true
	}
	burst := float64(s.maxPPS * 2)
	burst = max(burst, 16)
	s.rlMu.Lock()
	defer s.rlMu.Unlock()
	b, ok := s.limiters[ipKey]
	if !ok {
		s.limiters[ipKey] = &udpRateBucket{tokens: burst - 1, last: now, lastSeen: now}
		return true
	}
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * float64(s.maxPPS)
		b.tokens, b.last = min(b.tokens, burst), now
	}
	if b.lastSeen = now; b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
func (s *UDPRelayServer) purgeExpiredLocked(now time.Time) {
	for pid, entry := range s.peers {
		zzIf(now.Sub(entry.lastSeen) > s.peerTTL, func() { delete(s.peers, pid) })
	}
}
func (s *UDPRelayServer) gcLoop() {
	defer s.wg.Done()
	interval := s.peerTTL / 2
	zzIf(interval < 50*time.Millisecond, func() { interval = 50 * time.Millisecond })
	zzIf(interval > 30*time.Second, func() { interval = 30 * time.Second })
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			s.mu.Lock()
			s.purgeExpiredLocked(now)
			s.mu.Unlock()
			s.rlMu.Lock()
			for k, b := range s.limiters {
				zzIf(now.Sub(b.lastSeen) > s.peerTTL, func() { delete(s.limiters, k) })
			}
			s.rlMu.Unlock()
		}
	}
}

var relayPacketBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, maxUDPPacketSize)
		return &b
	},
}

func (s *UDPRelayServer) serveLoop() {
	defer s.wg.Done()
	buf, outBuf, maxWireSize := make([]byte, maxUDPPacketSize), make([]byte, maxUDPPacketSize), s.maxPacketBytes+relayHeaderForwardSize+relayAuthTimestampSize+relayAuthTagSize
	for {
		n, addr, err := s.pc.ReadFrom(buf)
		if err != nil {
			if s.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		now := time.Now()
		if !s.allowIP(relayAddrIPKey(addr), now) {
			s.rateLimited.Add(1)
			s.packetsDropped.Add(1)
			continue
		}
		if n < relayHeaderRegisterSize || n > maxWireSize {
			s.packetsDropped.Add(1)
			continue
		}
		pktType := buf[0]
		var isRegister, isForward bool
		var src, dst PeerID
		var payload []byte
		if len(s.authKey) > 0 {
			switch pktType {
			case relayTypeRegisterAuth:
				bodyEnd := relayHeaderRegisterSize + relayAuthTimestampSize
				if n != bodyEnd+relayAuthTagSize {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				if expected := computeRelayAuthTag(s.authKey, buf[:bodyEnd]); !hmac.Equal(buf[bodyEnd:n], expected) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				if !isValidRelayAuthTimestamp(buf[relayHeaderRegisterSize:bodyEnd], now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				isRegister = true
			case relayTypeForwardAuth:
				headerEnd := relayHeaderForwardSize + relayAuthTimestampSize
				if n <= headerEnd+relayAuthTagSize {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				bodyEnd := n - relayAuthTagSize
				if expected := computeRelayAuthTag(s.authKey, buf[:bodyEnd]); !hmac.Equal(buf[bodyEnd:n], expected) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				if !isValidRelayAuthTimestamp(buf[relayHeaderForwardSize:headerEnd], now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				payload, isForward = buf[headerEnd:bodyEnd], true
			default:
				s.authFailures.Add(1)
				s.packetsDropped.Add(1)
				continue
			}
		} else {
			switch pktType {
			case relayTypeRegister:
				isRegister = true
			case relayTypeForward:
				if n <= relayHeaderForwardSize {
					s.packetsDropped.Add(1)
					continue
				}
				payload, isForward = buf[relayHeaderForwardSize:n], true
			default:
				s.packetsDropped.Add(1)
				continue
			}
		}
		if isForward && len(payload) > s.maxPacketBytes {
			s.packetsDropped.Add(1)
			continue
		}
		copy(src[:], buf[1:33])
		if src.IsZero() {
			s.packetsDropped.Add(1)
			continue
		}
		zzIf(isForward, func() { copy(dst[:], buf[33:65]) })
		var dstEntry udpPeerEntry
		var dstOK bool
		s.mu.Lock()
		if existing, exists := s.peers[src]; !exists || now.Sub(existing.lastSeen) > s.peerTTL {
			zzIf(len(s.peers) >= s.maxPeers, func() { s.purgeExpiredLocked(now) })
			if _, stillExists := s.peers[src]; !stillExists && len(s.peers) >= s.maxPeers {
				s.mu.Unlock()
				s.packetsDropped.Add(1)
				continue
			}
		}
		s.peers[src] = udpPeerEntry{addr: addr, lastSeen: now}
		zzIf(isForward && !dst.IsZero(), func() { dstEntry, dstOK = s.peers[dst] })
		s.mu.Unlock()
		if isRegister {
			var ack [relayHeaderRegisterSize]byte
			ack[0] = relayTypeRegisterAck
			copy(ack[1:33], src[:])
			_, _ = s.pc.WriteTo(ack[:], addr)
			continue
		}
		if !isForward {
			continue
		}
		if dst.IsZero() || !dstOK || dstEntry.addr == nil || now.Sub(dstEntry.lastSeen) > s.peerTTL {
			s.packetsDropped.Add(1)
			continue
		}
		outLen := relayHeaderDeliverSize + len(payload)
		var out []byte
		if outLen <= len(outBuf) {
			out = outBuf[:outLen]
		} else {
			out = make([]byte, outLen)
		}
		out[0] = relayTypeForward
		copy(out[1:33], src[:])
		copy(out[33:], payload)
		if _, werr := s.pc.WriteTo(out, dstEntry.addr); werr != nil {
			s.packetsDropped.Add(1)
			continue
		}
		s.packetsForwarded.Add(1)
		s.bytesForwarded.Add(uint64(len(payload)))
	}
}

type udpRelayInbound struct {
	src     PeerID
	payload []byte
}
type UDPRelayClient struct {
	localPeer PeerID
	relayAddr *net.UDPAddr
	relayURL  string
	authKey   []byte
	pc        net.PacketConn
	ctx       context.Context
	canc      context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
	writeMu   sync.Mutex
	recvCh    chan udpRelayInbound
	ackCh     chan struct{}
	acked     atomic.Bool
}

var _ RelayTransport = (*UDPRelayClient)(nil)

func NewUDPRelayClient(localPeer PeerID, relayAddr string) (*UDPRelayClient, error) {
	return NewUDPRelayClientWithToken(localPeer, relayAddr, "")
}
func NewUDPRelayClientWithToken(localPeer PeerID, relayAddr, authToken string) (*UDPRelayClient, error) {
	if localPeer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	raddr, err := net.ResolveUDPAddr("udp", strings.TrimSpace(relayAddr))
	if err != nil {
		return nil, fmt.Errorf("resolve relay addr %q: %w", relayAddr, err)
	}
	bindAddr := ":0"
	zzIf(raddr.IP != nil && raddr.IP.IsLoopback(), func() { bindAddr = zzPick(raddr.IP.To4() != nil, "127.0.0.1:0", "[::1]:0") })
	pc, err := net.ListenPacket("udp", bindAddr)
	if err != nil {
		return nil, fmt.Errorf("listen relay client socket: %w", err)
	}
	tuneUDPSocketBuffers(pc)
	var authKey []byte
	if tok := strings.TrimSpace(authToken); tok != "" {
		authKey = []byte(tok)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &UDPRelayClient{localPeer: localPeer, relayAddr: raddr, relayURL: raddr.String(), authKey: authKey, pc: pc, ctx: ctx, canc: cancel, recvCh: make(chan udpRelayInbound, defaultRecvQueueSize), ackCh: make(chan struct{}, 1)}
	c.wg.Add(2)
	go c.readLoop()
	go c.keepaliveLoop()
	if err := c.register(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("register with udp relay: %w", err)
	}
	return c, nil
}
func (c *UDPRelayClient) register() error {
	if len(c.authKey) > 0 {
		bodyEnd := relayHeaderRegisterSize + relayAuthTimestampSize
		var pkt [relayHeaderRegisterSize + relayAuthTimestampSize + relayAuthTagSize]byte
		pkt[0] = relayTypeRegisterAuth
		copy(pkt[1:33], c.localPeer[:])
		binary.BigEndian.PutUint64(pkt[relayHeaderRegisterSize:bodyEnd], uint64(time.Now().Unix()))
		copy(pkt[bodyEnd:], computeRelayAuthTag(c.authKey, pkt[:bodyEnd]))
		_, err := c.pc.WriteTo(pkt[:], c.relayAddr)
		return err
	}
	var pkt [relayHeaderRegisterSize]byte
	pkt[0] = relayTypeRegister
	copy(pkt[1:33], c.localPeer[:])
	_, err := c.pc.WriteTo(pkt[:], c.relayAddr)
	return err
}
func (c *UDPRelayClient) WaitRegistered(ctx context.Context) error {
	if c.acked.Load() {
		return nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	_ = c.register()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if c.acked.Load() {
			return nil
		}
		select {
		case <-c.ackCh:
			return nil
		case <-ticker.C:
			_ = c.register()
		case <-c.ctx.Done():
			return net.ErrClosed
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func (c *UDPRelayClient) readLoop() {
	defer c.wg.Done()
	buf := make([]byte, maxUDPPacketSize)
	for {
		n, _, err := c.pc.ReadFrom(buf)
		if err != nil {
			if c.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			select {
			case <-c.ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
				continue
			}
		}
		if n < relayHeaderRegisterSize {
			continue
		}
		switch buf[0] {
		case relayTypeRegisterAck:
			var pid PeerID
			copy(pid[:], buf[1:33])
			if pid == c.localPeer {
				c.acked.Store(true)
				select {
				case c.ackCh <- struct{}{}:
				default:
				}
			}
		case relayTypeForward:
			if n <= relayHeaderDeliverSize {
				continue
			}
			var src PeerID
			copy(src[:], buf[1:33])
			if src.IsZero() {
				continue
			}
			payload := make([]byte, n-relayHeaderDeliverSize)
			copy(payload, buf[relayHeaderDeliverSize:n])
			select {
			case c.recvCh <- udpRelayInbound{src: src, payload: payload}:
			case <-c.ctx.Done():
				return
			default:
			}
		}
	}
}
func (c *UDPRelayClient) keepaliveLoop() {
	defer c.wg.Done()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
			_ = c.register()
		}
	}
}
func (c *UDPRelayClient) URL() string { return c.relayURL }
func (c *UDPRelayClient) Send(ctx context.Context, dst PeerID, payload []byte) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if dst.IsZero() {
		return ErrInvalidPeerID
	}
	var out []byte
	var pooled *[]byte
	var totalLen int
	if len(c.authKey) > 0 {
		headerEnd := relayHeaderForwardSize + relayAuthTimestampSize
		bodyEnd := headerEnd + len(payload)
		if totalLen = bodyEnd + relayAuthTagSize; totalLen <= maxUDPPacketSize {
			pooled = relayPacketBufPool.Get().(*[]byte)
			out = (*pooled)[:totalLen]
			defer relayPacketBufPool.Put(pooled)
		} else {
			out = make([]byte, totalLen)
		}
		out[0] = relayTypeForwardAuth
		copy(out[1:33], c.localPeer[:])
		copy(out[33:65], dst[:])
		binary.BigEndian.PutUint64(out[relayHeaderForwardSize:headerEnd], uint64(time.Now().Unix()))
		copy(out[headerEnd:bodyEnd], payload)
		copy(out[bodyEnd:], computeRelayAuthTag(c.authKey, out[:bodyEnd]))
	} else {
		if totalLen = relayHeaderForwardSize + len(payload); totalLen <= maxUDPPacketSize {
			pooled = relayPacketBufPool.Get().(*[]byte)
			out = (*pooled)[:totalLen]
			defer relayPacketBufPool.Put(pooled)
		} else {
			out = make([]byte, totalLen)
		}
		out[0] = relayTypeForward
		copy(out[1:33], c.localPeer[:])
		copy(out[33:65], dst[:])
		copy(out[65:], payload)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			_ = c.pc.SetWriteDeadline(dl)
			defer func() { _ = c.pc.SetWriteDeadline(time.Time{}) }()
		}
	}
	_, err := c.pc.WriteTo(out, c.relayAddr)
	return err
}
func (c *UDPRelayClient) Receive(ctx context.Context) (PeerID, []byte, error) {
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
func (c *UDPRelayClient) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.canc()
		err = c.pc.Close()
		c.wg.Wait()
	})
	return err
}
