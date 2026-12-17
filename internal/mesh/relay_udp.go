package mesh

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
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
	RequirePeerAuth                            bool
}
type udpPeerEntry struct {
	addrPort      netip.AddrPort
	addr          net.Addr
	lastSeenNS    atomic.Int64
	authenticated bool
}
type udpRateBucket struct {
	tokens     float64
	lastNS     int64
	lastSeenNS int64
}
type UDPRelayServer struct {
	pc                                                                          net.PacketConn
	udpConn                                                                     *net.UDPConn
	ctx                                                                         context.Context
	canc                                                                        context.CancelFunc
	wg                                                                          sync.WaitGroup
	closeOnce                                                                   sync.Once
	peerTTL                                                                     time.Duration
	peerTTLNS                                                                   int64
	maxPeers, maxPacketBytes, maxPPS                                            int
	authKey                                                                     []byte
	hmacPool                                                                    *relayHMACPool
	requirePeerAuth                                                             bool
	replay                                                                      *relayReplayCache
	mu                                                                          sync.RWMutex
	peers                                                                       map[PeerID]*udpPeerEntry
	rlMu                                                                        sync.Mutex
	limiters                                                                    map[[16]byte]*udpRateBucket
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
	var hmacPool *relayHMACPool
	if tok := strings.TrimSpace(cfg.AuthToken); tok != "" {
		authKey = []byte(tok)
		hmacPool = newRelayHMACPool(authKey)
	}
	pc, err := net.ListenPacket("udp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen udp relay %q: %w", listenAddr, err)
	}
	tuneUDPSocketBuffers(pc)
	udpConn, _ := pc.(*net.UDPConn)
	ctx, cancel := context.WithCancel(context.Background())
	s := &UDPRelayServer{
		pc:              pc,
		udpConn:         udpConn,
		ctx:             ctx,
		canc:            cancel,
		peerTTL:         peerTTL,
		peerTTLNS:       peerTTL.Nanoseconds(),
		maxPeers:        maxPeers,
		maxPacketBytes:  maxPacketBytes,
		maxPPS:          maxPPS,
		authKey:         authKey,
		hmacPool:        hmacPool,
		requirePeerAuth: cfg.RequirePeerAuth,
		replay:          newRelayReplayCache(defaultRelayReplayCacheMax, defaultRelayReplayWindow),
		peers:           make(map[PeerID]*udpPeerEntry),
		limiters:        make(map[[16]byte]*udpRateBucket),
	}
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
	nowNS := time.Now().UnixNano()
	s.mu.RLock()
	active := 0
	for _, entry := range s.peers {
		if nowNS-entry.lastSeenNS.Load() <= s.peerTTLNS {
			active++
		}
	}
	s.mu.RUnlock()
	return RelayStats{ActivePeers: active, PacketsForwarded: s.packetsForwarded.Load(), BytesForwarded: s.bytesForwarded.Load(), PacketsDropped: s.packetsDropped.Load(), AuthFailures: s.authFailures.Load(), RateLimited: s.rateLimited.Load()}
}
func computeRelayAuthTag(key, body []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	var sumBuf [sha256.Size]byte
	sum := mac.Sum(sumBuf[:0])
	out := make([]byte, relayAuthTagSize)
	copy(out, sum[:relayAuthTagSize])
	return out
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
func (s *UDPRelayServer) allowIP16(ipKey [16]byte, hasKey bool, nowNS int64) bool {
	if s.maxPPS <= 0 || !hasKey {
		return true
	}
	burst := float64(s.maxPPS * 2)
	burst = max(burst, 16)
	s.rlMu.Lock()
	b, ok := s.limiters[ipKey]
	if !ok {
		s.limiters[ipKey] = &udpRateBucket{tokens: burst - 1, lastNS: nowNS, lastSeenNS: nowNS}
		s.rlMu.Unlock()
		return true
	}
	if elapsedNS := nowNS - b.lastNS; elapsedNS > 0 {
		b.tokens += (float64(elapsedNS) * 1e-9) * float64(s.maxPPS)
		if b.tokens > burst {
			b.tokens = burst
		}
		b.lastNS = nowNS
	}
	b.lastSeenNS = nowNS
	if b.tokens < 1 {
		s.rlMu.Unlock()
		return false
	}
	b.tokens--
	s.rlMu.Unlock()
	return true
}
func (s *UDPRelayServer) purgeExpiredLocked(nowNS int64) {
	for pid, entry := range s.peers {
		if nowNS-entry.lastSeenNS.Load() > s.peerTTLNS {
			delete(s.peers, pid)
		}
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
			nowNS := now.UnixNano()
			s.mu.Lock()
			s.purgeExpiredLocked(nowNS)
			s.mu.Unlock()
			s.rlMu.Lock()
			for k, b := range s.limiters {
				if nowNS-b.lastSeenNS > s.peerTTLNS {
					delete(s.limiters, k)
				}
			}
			s.rlMu.Unlock()
			s.replay.Purge(now)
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
	buf, outBuf, maxWireSize := make([]byte, maxUDPPacketSize), make([]byte, maxUDPPacketSize), max(s.maxPacketBytes+relayHeaderForwardSize+relayAuthTimestampSize+relayAuthTagSize, relayRegisterAuthSignedSize)
	useAddrPort := s.udpConn != nil
	for {
		var (
			n       int
			ap      netip.AddrPort
			addr    net.Addr
			err     error
			ipKey   [16]byte
			hasIP   bool
		)
		if useAddrPort {
			n, ap, err = s.udpConn.ReadFromUDPAddrPort(buf)
		} else {
			n, addr, err = s.pc.ReadFrom(buf)
		}
		if err != nil {
			if s.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		now := time.Now()
		nowNS := now.UnixNano()
		if useAddrPort {
			ipKey, hasIP = relayAddrIPKey16(ap)
		} else {
			ipKey, hasIP = relayNetAddrIPKey16(addr)
		}
		if !s.allowIP16(ipKey, hasIP, nowNS) {
			s.rateLimited.Add(1)
			s.packetsDropped.Add(1)
			continue
		}
		if n < relayHeaderRegisterSize || n > maxWireSize {
			s.packetsDropped.Add(1)
			continue
		}
		pktType := buf[0]
		var isRegister, isForward, isForwardFrag, peerAuthed bool
		var src, dst PeerID
		var payload []byte
		if len(s.authKey) > 0 {
			switch pktType {
			case relayTypeRegisterAuthSigned:
				if n != relayRegisterAuthSignedSize {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				bodyEnd := relayRegisterSignedSize
				if !s.hmacPool.verifyTag(buf[:bodyEnd], buf[bodyEnd:n]) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				pid, replayKey, valid := verifySignedRelayRegisterFrame(buf[:bodyEnd], now)
				if !valid || !s.replay.CheckAndRecord(replayKey, now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				src, isRegister, peerAuthed = pid, true, true
			case relayTypeRegisterAuth:
				if s.requirePeerAuth {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				bodyEnd := relayHeaderRegisterSize + relayAuthTimestampSize
				if n != bodyEnd+relayAuthTagSize {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				if !s.hmacPool.verifyTag(buf[:bodyEnd], buf[bodyEnd:n]) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				if !isValidRelayAuthTimestamp(buf[relayHeaderRegisterSize:bodyEnd], now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				var tagKey [16]byte
				copy(tagKey[:], buf[bodyEnd:n])
				if !s.replay.CheckAndRecord(tagKey, now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				isRegister = true
			case relayTypeForwardAuth, relayTypeForwardFragAuth:
				headerEnd := relayHeaderForwardSize + relayAuthTimestampSize
				if n <= headerEnd+relayAuthTagSize {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				bodyEnd := n - relayAuthTagSize
				if !s.hmacPool.verifyTag(buf[:bodyEnd], buf[bodyEnd:n]) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				if !isValidRelayAuthTimestamp(buf[relayHeaderForwardSize:headerEnd], now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				var tagKey [16]byte
				copy(tagKey[:], buf[bodyEnd:n])
				if !s.replay.CheckAndRecord(tagKey, now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				payload, isForward = buf[headerEnd:bodyEnd], true
				isForwardFrag = pktType == relayTypeForwardFragAuth
			default:
				s.authFailures.Add(1)
				s.packetsDropped.Add(1)
				continue
			}
		} else {
			switch pktType {
			case relayTypeRegisterSigned:
				if n != relayRegisterSignedSize {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				pid, replayKey, valid := verifySignedRelayRegisterFrame(buf[:n], now)
				if !valid || !s.replay.CheckAndRecord(replayKey, now) {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				src, isRegister, peerAuthed = pid, true, true
			case relayTypeRegister:
				if s.requirePeerAuth {
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				isRegister = true
			case relayTypeForward, relayTypeForwardFrag:
				if n <= relayHeaderForwardSize {
					s.packetsDropped.Add(1)
					continue
				}
				payload, isForward = buf[relayHeaderForwardSize:n], true
				isForwardFrag = pktType == relayTypeForwardFrag
			default:
				s.packetsDropped.Add(1)
				continue
			}
		}
		if isForward && (len(payload) > s.maxPacketBytes+udpRelayFragMetaSize || (isForwardFrag && len(payload) <= udpRelayFragMetaSize)) {
			s.packetsDropped.Add(1)
			continue
		}
		if !peerAuthed {
			copy(src[:], buf[1:33])
		}
		if src.IsZero() {
			s.packetsDropped.Add(1)
			continue
		}
		if isForward {
			copy(dst[:], buf[33:65])
		}

		var (
			dstAP     netip.AddrPort
			dstAddr   net.Addr
			dstActive bool
			fastDone  bool
		)

		// Fast path for steady-state forwarding: RLock + atomic lastSeenNS update (zero map writes, zero allocs).
		if isForward && !isRegister && useAddrPort {
			s.mu.RLock()
			if existing, exists := s.peers[src]; exists && nowNS-existing.lastSeenNS.Load() <= s.peerTTLNS && existing.addrPort == ap {
				existing.lastSeenNS.Store(nowNS)
				if !dst.IsZero() {
					if de, ok := s.peers[dst]; ok && nowNS-de.lastSeenNS.Load() <= s.peerTTLNS && de.addrPort.IsValid() {
						dstAP = de.addrPort
						dstActive = true
					}
				}
				fastDone = true
			}
			s.mu.RUnlock()
		}

		if !fastDone {
			s.mu.Lock()
			existing, exists := s.peers[src]
			existingActive := exists && nowNS-existing.lastSeenNS.Load() <= s.peerTTLNS
			if existingActive && existing.authenticated && !peerAuthed {
				addrMismatch := false
				if useAddrPort {
					addrMismatch = existing.addrPort != ap
				} else {
					addrMismatch = !relayNetAddrEqual(existing.addr, addr)
				}
				if isRegister || addrMismatch {
					s.mu.Unlock()
					s.authFailures.Add(1)
					s.packetsDropped.Add(1)
					continue
				}
				peerAuthed = true
			}
			if !existingActive {
				if len(s.peers) >= s.maxPeers {
					s.purgeExpiredLocked(nowNS)
				}
				if _, stillExists := s.peers[src]; !stillExists && len(s.peers) >= s.maxPeers {
					s.mu.Unlock()
					s.packetsDropped.Add(1)
					continue
				}
			}
			entry := &udpPeerEntry{addrPort: ap, addr: addr, authenticated: peerAuthed}
			entry.lastSeenNS.Store(nowNS)
			s.peers[src] = entry
			if isForward && !dst.IsZero() {
				if de, ok := s.peers[dst]; ok && nowNS-de.lastSeenNS.Load() <= s.peerTTLNS {
					dstAP = de.addrPort
					dstAddr = de.addr
					dstActive = (useAddrPort && dstAP.IsValid()) || (!useAddrPort && dstAddr != nil)
				}
			}
			s.mu.Unlock()
		}

		if isRegister {
			var ack [relayHeaderRegisterSize]byte
			ack[0] = relayTypeRegisterAck
			copy(ack[1:33], src[:])
			if useAddrPort {
				_, _ = s.udpConn.WriteToUDPAddrPort(ack[:], ap)
			} else {
				_, _ = s.pc.WriteTo(ack[:], addr)
			}
			continue
		}
		if !isForward {
			continue
		}
		if dst.IsZero() || !dstActive {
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
		if isForwardFrag {
			out[0] = relayTypeDeliverFrag
		} else {
			out[0] = relayTypeForward
		}
		copy(out[1:33], src[:])
		copy(out[33:], payload)
		var werr error
		if useAddrPort {
			_, werr = s.udpConn.WriteToUDPAddrPort(out, dstAP)
		} else {
			_, werr = s.pc.WriteTo(out, dstAddr)
		}
		if werr != nil {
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
	localPeer        PeerID
	privKey          ed25519.PrivateKey
	relayAddr        *net.UDPAddr
	relayAddrPort    netip.AddrPort
	relayURL         string
	authKey          []byte
	hmacPool         *relayHMACPool
	pc               net.PacketConn
	udpConn          *net.UDPConn
	ctx              context.Context
	canc             context.CancelFunc
	wg               sync.WaitGroup
	closeOnce        sync.Once
	writeMu          sync.RWMutex
	recvCh           chan udpRelayInbound
	ackCh            chan struct{}
	acked            atomic.Bool
	fragSeq          atomic.Uint32
	wssMu            sync.RWMutex
	wssDialMu        sync.Mutex
	wssFallbackURL   string
	wssFallbackToken string
	wssFallbackID    *Identity
	wssFallback      atomic.Pointer[WSSRelayClient]
	wssPeers         map[PeerID]bool
}

type udpRelayFragKey struct {
	src   PeerID
	msgID uint32
}

type udpRelayFragEntry struct {
	total      uint8
	received   uint8
	parts      [][]byte
	totalBytes int
	createdNS  int64
}

type udpRelayFragAssembler struct {
	entries map[udpRelayFragKey]*udpRelayFragEntry
	ops     uint32
}

func newUDPRelayFragAssembler() *udpRelayFragAssembler {
	return &udpRelayFragAssembler{
		entries: make(map[udpRelayFragKey]*udpRelayFragEntry, 32),
	}
}

func (a *udpRelayFragAssembler) add(src PeerID, msgID uint32, idx, total uint8, chunk []byte, nowNS int64) ([]byte, bool) {
	if total == 0 || total > udpRelayMaxFrags || idx >= total || len(chunk) == 0 {
		return nil, false
	}
	a.ops++
	if a.ops&0x3f == 0 || len(a.entries) >= 256 {
		cutoff := nowNS - int64(2*time.Second)
		for k, e := range a.entries {
			if e.createdNS < cutoff {
				delete(a.entries, k)
			}
		}
		if len(a.entries) >= 256 {
			a.entries = make(map[udpRelayFragKey]*udpRelayFragEntry, 32)
		}
	}
	key := udpRelayFragKey{src: src, msgID: msgID}
	entry, ok := a.entries[key]
	if !ok || entry.total != total {
		entry = &udpRelayFragEntry{
			total:     total,
			parts:     make([][]byte, total),
			createdNS: nowNS,
		}
		a.entries[key] = entry
	}
	if entry.parts[idx] == nil {
		cp := make([]byte, len(chunk))
		copy(cp, chunk)
		entry.parts[idx] = cp
		entry.received++
		entry.totalBytes += len(cp)
	}
	if entry.received < entry.total {
		return nil, false
	}
	delete(a.entries, key)
	out := make([]byte, 0, entry.totalBytes)
	for _, p := range entry.parts {
		out = append(out, p...)
	}
	return out, true
}

var _ RelayTransport = (*UDPRelayClient)(nil)

func NewUDPRelayClient(localPeer PeerID, relayAddr string) (*UDPRelayClient, error) {
	return NewUDPRelayClientWithToken(localPeer, relayAddr, "")
}
func NewUDPRelayClientWithToken(localPeer PeerID, relayAddr, authToken string) (*UDPRelayClient, error) {
	return newUDPRelayClient(localPeer, nil, relayAddr, authToken)
}
func NewUDPRelayClientWithIdentity(id *Identity, relayAddr, authToken string) (*UDPRelayClient, error) {
	if id == nil || id.PeerID.IsZero() || len(id.PrivateKey) != ed25519.PrivateKeySize {
		return nil, ErrInvalidPeerID
	}
	privCopy := make(ed25519.PrivateKey, len(id.PrivateKey))
	copy(privCopy, id.PrivateKey)
	return newUDPRelayClient(id.PeerID, privCopy, relayAddr, authToken)
}
func newUDPRelayClient(localPeer PeerID, privKey ed25519.PrivateKey, relayAddr, authToken string) (*UDPRelayClient, error) {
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
	udpConn, _ := pc.(*net.UDPConn)
	relayAP := raddr.AddrPort()
	var authKey []byte
	var hmacPool *relayHMACPool
	if tok := strings.TrimSpace(authToken); tok != "" {
		authKey = []byte(tok)
		hmacPool = newRelayHMACPool(authKey)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &UDPRelayClient{
		localPeer:     localPeer,
		privKey:       privKey,
		relayAddr:     raddr,
		relayAddrPort: relayAP,
		relayURL:      raddr.String(),
		authKey:       authKey,
		hmacPool:      hmacPool,
		pc:            pc,
		udpConn:       udpConn,
		ctx:           ctx,
		canc:          cancel,
		recvCh:        make(chan udpRelayInbound, defaultRecvQueueSize),
		ackCh:         make(chan struct{}, 1),
	}
	c.wg.Add(2)
	go c.readLoop()
	go c.keepaliveLoop()
	if err := c.register(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("register with udp relay: %w", err)
	}
	return c, nil
}
func (c *UDPRelayClient) writeRaw(pkt []byte) error {
	if c.udpConn != nil && c.relayAddrPort.IsValid() {
		_, err := c.udpConn.WriteToUDPAddrPort(pkt, c.relayAddrPort)
		return err
	}
	_, err := c.pc.WriteTo(pkt, c.relayAddr)
	return err
}
func (c *UDPRelayClient) register() error {
	if len(c.privKey) == ed25519.PrivateKeySize {
		pkt, err := buildSignedRelayRegisterFrame(c.localPeer, c.privKey, c.authKey, time.Now())
		if err != nil {
			return err
		}
		return c.writeRaw(pkt)
	}
	if len(c.authKey) > 0 {
		bodyEnd := relayHeaderRegisterSize + relayAuthTimestampSize
		var pkt [relayHeaderRegisterSize + relayAuthTimestampSize + relayAuthTagSize]byte
		pkt[0] = relayTypeRegisterAuth
		copy(pkt[1:33], c.localPeer[:])
		binary.BigEndian.PutUint64(pkt[relayHeaderRegisterSize:bodyEnd], uint64(time.Now().Unix()))
		c.hmacPool.writeTag(pkt[bodyEnd:], pkt[:bodyEnd])
		return c.writeRaw(pkt[:])
	}
	var pkt [relayHeaderRegisterSize]byte
	pkt[0] = relayTypeRegister
	copy(pkt[1:33], c.localPeer[:])
	return c.writeRaw(pkt[:])
}
func (c *UDPRelayClient) WaitRegistered(ctx context.Context) error {
	if c.acked.Load() {
		return nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	_ = c.register()
	retryDelay := 40 * time.Millisecond
	const maxRetryDelay = 250 * time.Millisecond
	timer := time.NewTimer(retryDelay)
	defer timer.Stop()
	for {
		if c.acked.Load() {
			return nil
		}
		select {
		case <-c.ackCh:
			return nil
		case <-timer.C:
			_ = c.register()
			retryDelay = min(retryDelay*2, maxRetryDelay)
			timer.Reset(retryDelay)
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
	reasm := newUDPRelayFragAssembler()
	useAddrPort := c.udpConn != nil
	for {
		var (
			n   int
			err error
		)
		if useAddrPort {
			n, _, err = c.udpConn.ReadFromUDPAddrPort(buf)
		} else {
			n, _, err = c.pc.ReadFrom(buf)
		}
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
		case relayTypeDeliverFrag:
			// Parse one or more relayTypeDeliverFrag records (resilient to Tailscale/Linux UDP GRO coalescing).
			off := 0
			for off+relayHeaderDeliverSize+udpRelayFragMetaSize < n && buf[off] == relayTypeDeliverFrag {
				var src PeerID
				copy(src[:], buf[off+1:off+33])
				metaOff := off + relayHeaderDeliverSize
				msgID := binary.BigEndian.Uint32(buf[metaOff : metaOff+4])
				fragIdx := buf[metaOff+4]
				fragTotal := buf[metaOff+5]
				chunkLen := int(binary.BigEndian.Uint16(buf[metaOff+6 : metaOff+8]))
				chunkStart := metaOff + udpRelayFragMetaSize
				chunkEnd := chunkStart + chunkLen
				if chunkLen <= 0 || chunkEnd > n {
					break
				}
				if !src.IsZero() {
					if full, ok := reasm.add(src, msgID, fragIdx, fragTotal, buf[chunkStart:chunkEnd], time.Now().UnixNano()); ok {
						select {
						case c.recvCh <- udpRelayInbound{src: src, payload: full}:
						case <-c.ctx.Done():
							return
						default:
						}
					}
				}
				off = chunkEnd
			}
		}
	}
}
func (c *UDPRelayClient) keepaliveLoop() {
	defer c.wg.Done()
	// Fast initial registration retry until first RegisterAck arrives (guards single-candidate UDP relay dials).
	for i := 0; i < 6 && !c.acked.Load(); i++ {
		rt := time.NewTimer(50 * time.Millisecond)
		select {
		case <-c.ctx.Done():
			rt.Stop()
			return
		case <-c.ackCh:
			rt.Stop()
			goto steady
		case <-rt.C:
			if !c.acked.Load() {
				_ = c.register()
			}
		}
	}
steady:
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

// AttachWSSFallback configures a warm-standby WSS relay fallback on this UDP
// relay client so peers experiencing DPI UDP throttling can steer to WSS/TCP
// instantaneously without losing registration on either side.
func (c *UDPRelayClient) AttachWSSFallback(wssURL, authToken string, id *Identity) {
	if c == nil || strings.TrimSpace(wssURL) == "" {
		return
	}
	c.wssMu.Lock()
	if c.wssFallbackURL != "" {
		c.wssMu.Unlock()
		return
	}
	c.wssFallbackURL = strings.TrimSpace(wssURL)
	c.wssFallbackToken = strings.TrimSpace(authToken)
	c.wssFallbackID = id
	if c.wssPeers == nil {
		c.wssPeers = make(map[PeerID]bool)
	}
	c.wssMu.Unlock()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		dctx, cancel := context.WithTimeout(c.ctx, 8*time.Second)
		_, _ = c.ensureWSSFallback(dctx)
		cancel()
	}()
}

// HasWSSFallback reports whether a WSS fallback relay candidate is configured.
func (c *UDPRelayClient) HasWSSFallback() bool {
	if c == nil {
		return false
	}
	c.wssMu.RLock()
	has := c.wssFallbackURL != ""
	c.wssMu.RUnlock()
	return has
}

// IsPeerWSS reports whether traffic to peer is currently routed over the
// promoted WSS fallback transport.
func (c *UDPRelayClient) IsPeerWSS(peer PeerID) bool {
	if c == nil || peer.IsZero() || c.wssFallback.Load() == nil {
		return false
	}
	c.wssMu.RLock()
	active := c.wssPeers[peer]
	c.wssMu.RUnlock()
	return active
}

func (c *UDPRelayClient) markPeerWSS(peer PeerID) {
	if c == nil || peer.IsZero() {
		return
	}
	c.wssMu.Lock()
	if c.wssPeers == nil {
		c.wssPeers = make(map[PeerID]bool)
	}
	c.wssPeers[peer] = true
	c.wssMu.Unlock()
}

func (c *UDPRelayClient) ensureWSSFallback(ctx context.Context) (*WSSRelayClient, error) {
	if wc := c.wssFallback.Load(); wc != nil {
		return wc, nil
	}
	c.wssDialMu.Lock()
	defer c.wssDialMu.Unlock()
	if wc := c.wssFallback.Load(); wc != nil {
		return wc, nil
	}
	if c.ctx.Err() != nil {
		return nil, net.ErrClosed
	}
	c.wssMu.RLock()
	wssURL := c.wssFallbackURL
	tok := c.wssFallbackToken
	id := c.wssFallbackID
	c.wssMu.RUnlock()
	if wssURL == "" {
		return nil, errors.New("no wss fallback configured")
	}
	if ctx == nil {
		ctx = c.ctx
	}
	wc, err := NewWSSRelayClient(ctx, c.localPeer, wssURL, WSSRelayClientOptions{
		AuthToken: tok,
		Identity:  id,
		Stripes:   2,
	})
	if err != nil {
		return nil, err
	}
	if c.ctx.Err() != nil {
		_ = wc.Close()
		return nil, net.ErrClosed
	}
	c.wssFallback.Store(wc)
	c.wg.Add(1)
	go c.wssReadLoop(wc)
	return wc, nil
}

func (c *UDPRelayClient) wssReadLoop(wc *WSSRelayClient) {
	defer c.wg.Done()
	for {
		src, payload, err := wc.Receive(c.ctx)
		if err != nil {
			return
		}
		if src.IsZero() || len(payload) == 0 {
			continue
		}
		c.markPeerWSS(src)
		select {
		case c.recvCh <- udpRelayInbound{src: src, payload: payload}:
		case <-c.ctx.Done():
			return
		default:
		}
	}
}

// PromoteWSS ensures the standby WSS fallback is connected and routes traffic
// for peer over unthrottled WSS/TCP.
func (c *UDPRelayClient) PromoteWSS(ctx context.Context, peer PeerID) error {
	if c == nil {
		return errors.New("nil udp relay client")
	}
	if _, err := c.ensureWSSFallback(ctx); err != nil {
		return err
	}
	c.markPeerWSS(peer)
	return nil
}

func (c *UDPRelayClient) Send(ctx context.Context, dst PeerID, payload []byte) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if dst.IsZero() {
		return ErrInvalidPeerID
	}
	if wc := c.wssFallback.Load(); wc != nil && c.IsPeerWSS(dst) {
		return wc.Send(ctx, dst, payload)
	}
	if len(payload) > udpRelayMaxSinglePayload {
		return c.sendFragmented(ctx, dst, payload)
	}
	return c.sendSingleFrame(ctx, dst, relayTypeForward, relayTypeForwardAuth, payload)
}

func (c *UDPRelayClient) sendFragmented(ctx context.Context, dst PeerID, payload []byte) error {
	fragTotal := (len(payload) + udpRelayMaxFragChunk - 1) / udpRelayMaxFragChunk
	if fragTotal < 3 {
		fragTotal = 3
	}
	if fragTotal > udpRelayMaxFrags {
		return c.sendSingleFrame(ctx, dst, relayTypeForward, relayTypeForwardAuth, payload)
	}
	// Compute strictly ascending chunk sizes when fragTotal == 3 (e.g. 1200B -> 360, 400, 440)
	// so Tailscale/Linux UDP GRO cannot coalesce consecutive fragments of the same packet,
	// and even a cross-packet tail coalesce (440+360) stays well under 1200B IP MTU.
	var sizes [udpRelayMaxFrags]int
	if fragTotal == 3 && len(payload) >= 120 {
		base := len(payload) / 3
		delta := 32
		if base <= delta+16 {
			delta = base / 4
		}
		sizes[0] = base - delta
		sizes[1] = base
		sizes[2] = len(payload) - sizes[0] - sizes[1]
	} else {
		chunkSize := (len(payload) + fragTotal - 1) / fragTotal
		rem := len(payload)
		for i := 0; i < fragTotal; i++ {
			sz := chunkSize
			if sz > rem {
				sz = rem
			}
			sizes[i] = sz
			rem -= sz
		}
	}
	msgID := c.fragSeq.Add(1)
	var fragBuf [udpRelayMaxFragChunk + udpRelayFragMetaSize + 128]byte
	pos := 0
	for idx := 0; idx < fragTotal; idx++ {
		sz := sizes[idx]
		if sz <= 0 || pos >= len(payload) {
			continue
		}
		chunk := payload[pos : pos+sz]
		pos += sz
		var framePayload []byte
		if udpRelayFragMetaSize+len(chunk) <= len(fragBuf) {
			framePayload = fragBuf[:udpRelayFragMetaSize+len(chunk)]
		} else {
			framePayload = make([]byte, udpRelayFragMetaSize+len(chunk))
		}
		binary.BigEndian.PutUint32(framePayload[0:4], msgID)
		framePayload[4] = byte(idx)
		framePayload[5] = byte(fragTotal)
		binary.BigEndian.PutUint16(framePayload[6:8], uint16(len(chunk)))
		copy(framePayload[udpRelayFragMetaSize:], chunk)
		if err := c.sendSingleFrame(ctx, dst, relayTypeForwardFrag, relayTypeForwardFragAuth, framePayload); err != nil {
			return err
		}
	}
	return nil
}

func (c *UDPRelayClient) sendSingleFrame(ctx context.Context, dst PeerID, unauthType, authType byte, payload []byte) error {
	var out []byte
	var pooled *[]byte
	if len(c.authKey) > 0 {
		headerEnd := relayHeaderForwardSize + relayAuthTimestampSize
		bodyEnd := headerEnd + len(payload)
		totalLen := bodyEnd + relayAuthTagSize
		pooled, out = getRelayBuf(totalLen)
		if pooled != nil {
			defer putRelayBuf(pooled)
		}
		out[0] = authType
		copy(out[1:33], c.localPeer[:])
		copy(out[33:65], dst[:])
		binary.BigEndian.PutUint64(out[relayHeaderForwardSize:headerEnd], uint64(time.Now().Unix()))
		copy(out[headerEnd:bodyEnd], payload)
		c.hmacPool.writeTag(out[bodyEnd:], out[:bodyEnd])
	} else {
		totalLen := relayHeaderForwardSize + len(payload)
		pooled, out = getRelayBuf(totalLen)
		if pooled != nil {
			defer putRelayBuf(pooled)
		}
		out[0] = unauthType
		copy(out[1:33], c.localPeer[:])
		copy(out[33:65], dst[:])
		copy(out[65:], payload)
	}
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			c.writeMu.Lock()
			_ = c.pc.SetWriteDeadline(dl)
			err := c.writeRaw(out)
			_ = c.pc.SetWriteDeadline(time.Time{})
			c.writeMu.Unlock()
			return err
		}
	}
	c.writeMu.RLock()
	err := c.writeRaw(out)
	c.writeMu.RUnlock()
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
	if c == nil {
		return nil
	}
	var err error
	c.closeOnce.Do(func() {
		c.canc()
		if wc := c.wssFallback.Swap(nil); wc != nil {
			_ = wc.Close()
		}
		err = c.pc.Close()
		c.wg.Wait()
	})
	return err
}
