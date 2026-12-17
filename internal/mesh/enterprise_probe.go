package mesh

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	// safeEnterpriseMTU is the RFC 9000 minimum QUIC packet size that traverses
	// IPv6, PPPoE, IPSec/WireGuard VPNs, and enterprise firewalls without
	// triggering MTU/PMTUD blackholes.
	safeEnterpriseMTU = 1200

	// safeClampedDatagramPayload leaves room for QUIC short header, AEAD tag,
	// and the 12-byte mesh datagram header inside a 1200-byte UDP datagram.
	safeClampedDatagramPayload = 1100

	// mtuBlackholeLargeThreshold is the number of consecutive >1200B UDP packets
	// sent to a remote address with zero inbound progress before the path is
	// automatically clamped to safeEnterpriseMTU with PMTUD disabled.
	mtuBlackholeLargeThreshold = 6

	mtuClampTTL            = 5 * time.Minute
	udpBlockedTTL          = 60 * time.Second
	directThrottledTTL     = 60 * time.Second
	pathTrackerMaxEntries  = 512
	autoSteerMinInterval   = 250 * time.Millisecond
	throttleLossThreshold  = 0.12
	wssSteerLossThreshold  = 0.02
	throttleMinDeltaPkts   = 12
	throttleCWNDThreshold  = 14400 // ~12 packets at 1200B
	throttleRTTThreshold   = 150 * time.Millisecond
)

// PeerPathHealth summarizes live transport health for an active peer connection.
type PeerPathHealth struct {
	Peer             PeerID
	RemoteAddr       string
	IsDirect         bool
	MTUClamped       bool
	DirectThrottled  bool
	SmoothedRTT      time.Duration
	MinRTT           time.Duration
	LossRate         float64
	CongestionWindow uint64
	DeliveryRateBPS  uint64
	PacketsSent      uint64
	PacketsLost      uint64
}

type addrTelemetry struct {
	txPackets            atomic.Uint64
	txBytes              atomic.Uint64
	txLargePackets       atomic.Uint64
	txSmallPackets       atomic.Uint64
	rxPackets            atomic.Uint64
	rxBytes              atomic.Uint64
	consecutiveLargeNoRx atomic.Int32
	lastTxNano           atomic.Int64
	lastRxNano           atomic.Int64
	mtuClampedUntilNano  atomic.Int64
}

func (a *addrTelemetry) isMTUClamped(nowNano int64) bool {
	until := a.mtuClampedUntilNano.Load()
	return until > 0 && nowNano < until
}

type addrTelemetryKey struct {
	ap  netip.AddrPort
	raw string
}

func makeAddrTelemetryKey(addr net.Addr) addrTelemetryKey {
	if addr == nil {
		return addrTelemetryKey{}
	}
	if u, ok := addr.(*net.UDPAddr); ok && u != nil {
		if ip, ok := netip.AddrFromSlice(u.IP); ok {
			return addrTelemetryKey{ap: netip.AddrPortFrom(ip.Unmap(), uint16(u.Port))}
		}
	}
	return addrTelemetryKey{raw: addr.String()}
}

func (k addrTelemetryKey) isZero() bool {
	return !k.ap.IsValid() && k.raw == ""
}

type cachedAddrTelemetry struct {
	key   addrTelemetryKey
	entry *addrTelemetry
}

// magicPathTracker tracks per-remote-address UDP packet telemetry for
// MTU/PMTUD blackhole detection and global UDP reachability detection.
type magicPathTracker struct {
	mu    sync.RWMutex
	addrs map[addrTelemetryKey]*addrTelemetry

	lastTx atomic.Pointer[cachedAddrTelemetry]
	lastRx atomic.Pointer[cachedAddrTelemetry]

	globalUDPRx                atomic.Uint64
	globalUDPBlockedUntilNano  atomic.Int64
	consecutiveUDPDialTimeouts atomic.Int32
}

func newMagicPathTracker() *magicPathTracker {
	return &magicPathTracker{
		addrs: make(map[addrTelemetryKey]*addrTelemetry, 32),
	}
}

func (t *magicPathTracker) getOrCreate(key addrTelemetryKey) *addrTelemetry {
	if t == nil || key.isZero() {
		return nil
	}
	t.mu.RLock()
	entry := t.addrs[key]
	t.mu.RUnlock()
	if entry != nil {
		return entry
	}
	t.mu.Lock()
	if entry = t.addrs[key]; entry == nil {
		if len(t.addrs) >= pathTrackerMaxEntries {
			t.addrs = make(map[addrTelemetryKey]*addrTelemetry, 32)
			t.lastTx.Store(nil)
			t.lastRx.Store(nil)
		}
		entry = &addrTelemetry{}
		t.addrs[key] = entry
	}
	t.mu.Unlock()
	return entry
}

func (t *magicPathTracker) lookup(key addrTelemetryKey) *addrTelemetry {
	if t == nil || key.isZero() {
		return nil
	}
	t.mu.RLock()
	entry := t.addrs[key]
	t.mu.RUnlock()
	return entry
}

func (t *magicPathTracker) recordTX(addr net.Addr, n int) {
	if t == nil || addr == nil || n <= 0 {
		return
	}
	key := makeAddrTelemetryKey(addr)
	var entry *addrTelemetry
	if cached := t.lastTx.Load(); cached != nil && cached.key == key {
		entry = cached.entry
	} else {
		entry = t.getOrCreate(key)
		if entry != nil {
			t.lastTx.Store(&cachedAddrTelemetry{key: key, entry: entry})
		}
	}
	if entry == nil {
		return
	}
	nowNano := time.Now().UnixNano()
	entry.txPackets.Add(1)
	entry.txBytes.Add(uint64(n))
	entry.lastTxNano.Store(nowNano)
	if n > safeEnterpriseMTU {
		entry.txLargePackets.Add(1)
		if entry.consecutiveLargeNoRx.Add(1) >= mtuBlackholeLargeThreshold {
			entry.mtuClampedUntilNano.Store(nowNano + int64(mtuClampTTL))
		}
	} else {
		entry.txSmallPackets.Add(1)
	}
}

func (t *magicPathTracker) recordRX(addr net.Addr, n int) {
	if t == nil || addr == nil || n <= 0 {
		return
	}
	t.globalUDPRx.Add(1)
	t.consecutiveUDPDialTimeouts.Store(0)
	if t.globalUDPBlockedUntilNano.Load() != 0 {
		t.globalUDPBlockedUntilNano.Store(0)
	}
	key := makeAddrTelemetryKey(addr)
	var entry *addrTelemetry
	if cached := t.lastRx.Load(); cached != nil && cached.key == key {
		entry = cached.entry
	} else {
		entry = t.getOrCreate(key)
		if entry != nil {
			t.lastRx.Store(&cachedAddrTelemetry{key: key, entry: entry})
		}
	}
	if entry == nil {
		return
	}
	entry.rxPackets.Add(1)
	entry.rxBytes.Add(uint64(n))
	entry.consecutiveLargeNoRx.Store(0)
	entry.lastRxNano.Store(time.Now().UnixNano())
}

// IsMTUClamped reports whether the given remote address has recently exhibited
// MTU/PMTUD blackhole behavior and should be clamped to 1200B with PMTUD off.
func (t *magicPathTracker) IsMTUClamped(addr net.Addr) bool {
	if t == nil || addr == nil {
		return false
	}
	entry := t.lookup(makeAddrTelemetryKey(addr))
	if entry == nil {
		return false
	}
	return entry.isMTUClamped(time.Now().UnixNano())
}

// MarkMTUClamped explicitly clamps a remote address to safeEnterpriseMTU.
func (t *magicPathTracker) MarkMTUClamped(addr net.Addr, ttl time.Duration) {
	if t == nil || addr == nil {
		return
	}
	if ttl <= 0 {
		ttl = mtuClampTTL
	}
	entry := t.getOrCreate(makeAddrTelemetryKey(addr))
	if entry == nil {
		return
	}
	entry.mtuClampedUntilNano.Store(time.Now().UnixNano() + int64(ttl))
}

// ClearMTUClamped clears an active MTU clamp for addr.
func (t *magicPathTracker) ClearMTUClamped(addr net.Addr) {
	if t == nil || addr == nil {
		return
	}
	if entry := t.lookup(makeAddrTelemetryKey(addr)); entry != nil {
		entry.mtuClampedUntilNano.Store(0)
		entry.consecutiveLargeNoRx.Store(0)
	}
}

// RecordDirectUDPDialResult updates global UDP reachability state and checks
// whether a failed direct dial exhibited large-packet blackholing.
func (t *magicPathTracker) RecordDirectUDPDialResult(addr net.Addr, err error) {
	if t == nil {
		return
	}
	if err == nil {
		t.consecutiveUDPDialTimeouts.Store(0)
		t.globalUDPBlockedUntilNano.Store(0)
		return
	}
	// If the failed dial sent large packets (>1200B) with no replies, clamp MTU.
	if addr != nil {
		if entry := t.lookup(makeAddrTelemetryKey(addr)); entry != nil {
			if entry.txLargePackets.Load() > 0 && entry.rxPackets.Load() == 0 {
				entry.mtuClampedUntilNano.Store(time.Now().UnixNano() + int64(mtuClampTTL))
			}
		}
	}
	// Immediate hard UDP block signals from kernel/firewall.
	if isHardUDPBlockErr(err) {
		t.globalUDPBlockedUntilNano.Store(time.Now().UnixNano() + int64(udpBlockedTTL))
		return
	}
	// If direct UDP timed out and we have never received a UDP packet, count toward global block.
	if errors.Is(err, context.DeadlineExceeded) || isTimeoutErr(err) {
		if t.consecutiveUDPDialTimeouts.Add(1) >= 2 && t.globalUDPRx.Load() == 0 {
			t.globalUDPBlockedUntilNano.Store(time.Now().UnixNano() + int64(udpBlockedTTL))
		}
	}
}

// IsUDPGloballyBlocked reports whether direct UDP appears blocked by an
// enterprise firewall so fallback transports can race immediately (0ms delay).
func (t *magicPathTracker) IsUDPGloballyBlocked() bool {
	if t == nil {
		return false
	}
	until := t.globalUDPBlockedUntilNano.Load()
	return until > 0 && time.Now().UnixNano() < until
}

// MarkUDPBlocked explicitly marks direct UDP as blocked for ttl (useful for
// enterprise policy hints or tests).
func (t *magicPathTracker) MarkUDPBlocked(ttl time.Duration) {
	if t == nil {
		return
	}
	if ttl <= 0 {
		ttl = udpBlockedTTL
	}
	t.globalUDPBlockedUntilNano.Store(time.Now().UnixNano() + int64(ttl))
}

func isHardUDPBlockErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "operation not permitted") || strings.Contains(msg, "network is unreachable")
}

func isTimeoutErr(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// peerPathSample holds the previous QUIC stats snapshot for windowed loss and
// delivery-rate calculation.
type peerPathSample struct {
	conn           *quic.Conn
	ts             time.Time
	packetsSent    uint64
	packetsLost    uint64
	bytesSent      uint64
	bytesReceived  uint64
	lastLossRate   float64
	lastDeliverBPS uint64
	lastSteerCheck time.Time
}

func evaluateConnDegradation(stats quic.ConnectionStats, prev *peerPathSample, now time.Time) (degraded bool, lossRate float64, deliveryBPS uint64) {
	var dSent, dLost, dBytes uint64
	var dt float64
	if prev != nil && !prev.ts.IsZero() {
		dt = now.Sub(prev.ts).Seconds()
		if stats.PacketsSent >= prev.packetsSent {
			dSent = stats.PacketsSent - prev.packetsSent
		}
		if stats.PacketsLost >= prev.packetsLost {
			dLost = stats.PacketsLost - prev.packetsLost
		}
		if stats.BytesSent >= prev.bytesSent {
			dBytes += stats.BytesSent - prev.bytesSent
		}
		if stats.BytesReceived >= prev.bytesReceived {
			dBytes += stats.BytesReceived - prev.bytesReceived
		}
	}

	if dSent >= 8 {
		lossRate = float64(dLost) / float64(dSent)
	} else if stats.PacketsSent >= 16 {
		lossRate = float64(stats.PacketsLost) / float64(stats.PacketsSent)
	}
	if lossRate > 1 {
		lossRate = 1
	}
	if dt > 0.05 && dBytes > 0 {
		deliveryBPS = uint64(float64(dBytes) / dt)
	} else if prev != nil {
		deliveryBPS = prev.lastDeliverBPS
	}

	// Criterion 1: Sustained severe packet loss (e.g. DPI UDP policer dropping bursts).
	// Require a large enough packet window so 3% random WAN loss never false-triggers WSS.
	if (dSent >= 40 && lossRate >= 0.20) ||
		(stats.PacketsSent >= 60 && float64(stats.PacketsLost)/float64(stats.PacketsSent) >= 0.20) {
		return true, lossRate, deliveryBPS
	}
	// Criterion 2: Congestion window crushed alongside persistent severe loss and high RTT.
	if dSent >= 24 && lossRate >= 0.15 && stats.CongestionWindow > 0 && stats.CongestionWindow <= throttleCWNDThreshold && stats.SmoothedRTT >= throttleRTTThreshold {
		return true, lossRate, deliveryBPS
	}
	// Criterion 3: Extreme latency + severe loss combination.
	if stats.SmoothedRTT >= 500*time.Millisecond && lossRate >= 0.15 && stats.PacketsSent >= 32 {
		return true, lossRate, deliveryBPS
	}
	// Criterion 4: Severe DPI bandwidth throttling (e.g. 256kbps = 32KB/s policer
	// inflating RTT & crushing throughput far below normal WAN video rates).
	if stats.SmoothedRTT >= 250*time.Millisecond && stats.BytesSent >= 24*1024 && deliveryBPS > 0 && deliveryBPS < 55*1024 {
		return true, lossRate, deliveryBPS
	}
	return false, lossRate, deliveryBPS
}

// PeerPathHealth returns live transport telemetry for a connected peer.
func (n *Node) PeerPathHealth(peer PeerID) (PeerPathHealth, bool) {
	if n == nil || peer.IsZero() {
		return PeerPathHealth{}, false
	}
	n.mu.RLock()
	conn := n.conns[peer]
	throttledUntil := n.directThrottledUntil[peer]
	sample := n.peerPathSamples[peer]
	n.mu.RUnlock()
	if conn == nil || conn.Context().Err() != nil {
		return PeerPathHealth{}, false
	}
	stats := conn.ConnectionStats()
	now := time.Now()
	_, lossRate, deliveryBPS := evaluateConnDegradation(stats, sample, now)
	raddr := conn.RemoteAddr()
	return PeerPathHealth{
		Peer:             peer,
		RemoteAddr:       raddr.String(),
		IsDirect:         isDirectUDPAddr(raddr),
		MTUClamped:       n.magic.PathTracker().IsMTUClamped(raddr),
		DirectThrottled:  !throttledUntil.IsZero() && now.Before(throttledUntil),
		SmoothedRTT:      stats.SmoothedRTT,
		MinRTT:           stats.MinRTT,
		LossRate:         lossRate,
		CongestionWindow: stats.CongestionWindow,
		DeliveryRateBPS:  deliveryBPS,
		PacketsSent:      stats.PacketsSent,
		PacketsLost:      stats.PacketsLost,
	}, true
}

func (n *Node) isDirectThrottled(peer PeerID) bool {
	if n == nil || peer.IsZero() {
		return false
	}
	n.mu.RLock()
	until := n.directThrottledUntil[peer]
	n.mu.RUnlock()
	return !until.IsZero() && time.Now().Before(until)
}

func (n *Node) markDirectThrottled(peer PeerID, ttl time.Duration) {
	if n == nil || peer.IsZero() {
		return
	}
	if ttl <= 0 {
		ttl = directThrottledTTL
	}
	n.mu.Lock()
	n.directThrottledUntil[peer] = time.Now().Add(ttl)
	n.mu.Unlock()
}

func (n *Node) clearDirectThrottled(peer PeerID) {
	if n == nil || peer.IsZero() {
		return
	}
	n.mu.Lock()
	delete(n.directThrottledUntil, peer)
	n.mu.Unlock()
}

// peerLossRate computes and caches the recent windowed loss rate for peer.
func (n *Node) peerLossRate(peer PeerID, conn *quic.Conn) float64 {
	if n == nil || conn == nil {
		return 0
	}
	stats := conn.ConnectionStats()
	now := time.Now()
	n.mu.Lock()
	prev := n.peerPathSamples[peer]
	if prev != nil && prev.conn != conn {
		prev = nil
	}
	_, lossRate, deliveryBPS := evaluateConnDegradation(stats, prev, now)
	// Only refresh the sample window if a background steer check is not due;
	// otherwise let maybeTriggerBackgroundSteer observe the full delta window.
	if prev == nil || (now.Sub(prev.ts) >= 500*time.Millisecond && now.Sub(prev.lastSteerCheck) < autoSteerMinInterval) {
		var lastSteer time.Time
		if prev != nil {
			lastSteer = prev.lastSteerCheck
		}
		n.peerPathSamples[peer] = &peerPathSample{
			conn:           conn,
			ts:             now,
			packetsSent:    stats.PacketsSent,
			packetsLost:    stats.PacketsLost,
			bytesSent:      stats.BytesSent,
			bytesReceived:  stats.BytesReceived,
			lastLossRate:   lossRate,
			lastDeliverBPS: deliveryBPS,
			lastSteerCheck: lastSteer,
		}
	}
	n.mu.Unlock()
	return lossRate
}

// promoteFallbackConn replaces an active degraded/throttled direct UDP
// connection with a healthier relay/underlay connection.
func (n *Node) promoteFallbackConn(peer PeerID, newConn *quic.Conn) {
	n.mu.Lock()
	if n.closed {
		delete(n.connPQC, newConn)
		n.mu.Unlock()
		_ = newConn.CloseWithError(errCodeNodeClosing, "node closing")
		return
	}
	old := n.conns[peer]
	n.conns[peer] = newConn
	n.allConns[newConn] = struct{}{}
	pqcState := n.connPQC[newConn]
	n.lastPathIndirect[peer] = time.Now()
	n.directThrottledUntil[peer] = time.Now().Add(directThrottledTTL)
	n.mu.Unlock()

	n.wg.Add(2)
	go n.acceptStreamsLoop(peer, newConn, pqcState)
	go n.acceptDatagramsLoop(peer, newConn, pqcState)
	// Keep old conn alive in n.allConns so any in-flight streams/RPCs finish cleanly
	// without abrupt resets; new OpenStream/SendDatagram calls immediately use newConn.
	_ = old
}

func isWSSOnlyRelayAvailable(relay RelayTransport, relayHint string) bool {
	if relay != nil {
		return isWSSRelayURL(relay.URL())
	}
	hasWSS := false
	hasUDP := false
	for _, part := range strings.Split(relayHint, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if isWSSRelayURL(p) {
			hasWSS = true
		} else {
			hasUDP = true
		}
	}
	return hasWSS && !hasUDP
}

func extractWSSRelayCandidate(rawSpec string) string {
	for _, part := range strings.Split(rawSpec, ",") {
		p := strings.TrimSpace(part)
		if isWSSRelayURL(p) {
			return p
		}
	}
	return ""
}

// CheckAndSteerPeerPath evaluates an active direct UDP connection for DPI/QoS
// throttling or severe loss and dynamically promotes a Relay/WSS fallback path
// when the direct path is degraded.
func (n *Node) CheckAndSteerPeerPath(ctx context.Context, peer PeerID) (bool, error) {
	if n == nil || peer.IsZero() {
		return false, ErrInvalidPeerID
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return false, ErrNodeClosed
	}
	conn := n.conns[peer]
	relayHint := n.peerRelayHints[peer]
	prev := n.peerPathSamples[peer]
	if prev != nil && prev.conn != conn {
		prev = nil
	}
	n.mu.Unlock()

	if conn == nil || conn.Context().Err() != nil || !isDirectUDPAddr(conn.RemoteAddr()) {
		return false, nil
	}
	relay := n.magic.Relay()
	if relay == nil && strings.TrimSpace(relayHint) == "" {
		return false, nil
	}

	stats := conn.ConnectionStats()
	now := time.Now()
	degraded, lossRate, deliveryBPS := evaluateConnDegradation(stats, prev, now)
	if !degraded && isWSSOnlyRelayAvailable(relay, relayHint) {
		if (stats.PacketsSent >= 6 && stats.PacketsLost >= 1) ||
			lossRate >= wssSteerLossThreshold ||
			(stats.MinRTT > 0 && stats.PacketsSent >= 8 && (stats.SmoothedRTT >= stats.MinRTT*3/2+15*time.Millisecond || stats.LatestRTT >= stats.MinRTT*3+40*time.Millisecond)) ||
			(stats.BytesSent >= 32*1024 && deliveryBPS > 0 && deliveryBPS < 300*1024) {
			degraded = true
		}
	}

	n.mu.Lock()
	n.peerPathSamples[peer] = &peerPathSample{
		conn:           conn,
		ts:             now,
		packetsSent:    stats.PacketsSent,
		packetsLost:    stats.PacketsLost,
		bytesSent:      stats.BytesSent,
		bytesReceived:  stats.BytesReceived,
		lastLossRate:   lossRate,
		lastDeliverBPS: deliveryBPS,
		lastSteerCheck: now,
	}
	n.mu.Unlock()

	if !degraded {
		return false, nil
	}
	return n.steerPeerToFallback(ctx, peer, relay, relayHint)
}

func (n *Node) steerPeerToFallback(ctx context.Context, peer PeerID, relay RelayTransport, relayHint string) (bool, error) {
	// Dial relay fallback and verify PQC before promoting.
	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = n.ctx
	}
	steerCtx, cancel := context.WithTimeout(baseCtx, 3*time.Second)
	defer cancel()

	if relay == nil {
		var rerr error
		relay, rerr = n.ensureRelay(steerCtx, relayHint)
		if rerr != nil || relay == nil {
			return false, rerr
		}
	}
	// If the active relay is a UDP relay with a warm-standby WSS fallback,
	// promote WSS for this peer so DPI UDP throttling is bypassed completely.
	if uc, ok := relay.(*UDPRelayClient); ok && uc.HasWSSFallback() {
		_ = uc.PromoteWSS(steerCtx, peer)
	}
	clientTLS, err := n.clientTLSConfig(&peer)
	if err != nil {
		return false, err
	}
	raddr := RelayAddr{Peer: peer, RelayURL: relay.URL()}
	_, relayConn, err := n.dialAndAttest(steerCtx, raddr, clientTLS, &peer)
	if err != nil {
		return false, err
	}
	if pqcState := n.getConnPQC(relayConn); pqcState != nil {
		if perr := pqcState.wait(steerCtx); perr != nil {
			_ = relayConn.CloseWithError(errCodePQCAuthFailed, "steer relay pqc failed")
			return false, perr
		}
	}
	n.promoteFallbackConn(peer, relayConn)
	return true, nil
}

// maybeTriggerBackgroundSteer opportunistically checks a direct UDP connection
// under load (rate-limited to autoSteerMinInterval) and steers to relay if
// DPI throttling or severe loss is detected.
func (n *Node) maybeTriggerBackgroundSteer(peer PeerID, conn *quic.Conn) {
	if n == nil || conn == nil || !isDirectUDPAddr(conn.RemoteAddr()) {
		return
	}
	relay := n.magic.Relay()
	n.mu.RLock()
	relayHint := n.peerRelayHints[peer]
	n.mu.RUnlock()
	if relay == nil && strings.TrimSpace(relayHint) == "" {
		return
	}
	now := time.Now()
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	prev := n.peerPathSamples[peer]
	if prev != nil && prev.conn == conn && now.Sub(prev.lastSteerCheck) < autoSteerMinInterval {
		n.mu.Unlock()
		return
	}
	stats := conn.ConnectionStats()
	degraded, lossRate, deliveryBPS := evaluateConnDegradation(stats, prev, now)
	if !degraded && isWSSOnlyRelayAvailable(relay, relayHint) {
		if (stats.PacketsSent >= 6 && stats.PacketsLost >= 1) ||
			lossRate >= wssSteerLossThreshold ||
			(stats.MinRTT > 0 && stats.PacketsSent >= 8 && (stats.SmoothedRTT >= stats.MinRTT*3/2+15*time.Millisecond || stats.LatestRTT >= stats.MinRTT*3+40*time.Millisecond)) ||
			(stats.BytesSent >= 32*1024 && deliveryBPS > 0 && deliveryBPS < 300*1024) {
			degraded = true
		}
	}
	if degraded && n.steeringPeers[peer] {
		n.mu.Unlock()
		return
	}
	if degraded {
		n.steeringPeers[peer] = true
	}
	n.peerPathSamples[peer] = &peerPathSample{
		conn:           conn,
		ts:             now,
		packetsSent:    stats.PacketsSent,
		packetsLost:    stats.PacketsLost,
		bytesSent:      stats.BytesSent,
		bytesReceived:  stats.BytesReceived,
		lastLossRate:   lossRate,
		lastDeliverBPS: deliveryBPS,
		lastSteerCheck: now,
	}
	n.mu.Unlock()
	if !degraded {
		return
	}
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		defer func() {
			n.mu.Lock()
			delete(n.steeringPeers, peer)
			n.mu.Unlock()
		}()
		_, _ = n.steerPeerToFallback(n.ctx, peer, relay, relayHint)
	}()
}
