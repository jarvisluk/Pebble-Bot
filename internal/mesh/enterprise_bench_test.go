package mesh

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// networkImpairment configures deterministic in-process enterprise network
// conditions on top of a real loopback UDP socket.
type networkImpairment struct {
	blockAllUDP        bool
	mtuBlackhole       int           // drop packets with len(p) > mtuBlackhole (0 = disabled)
	oneWayLatency      time.Duration // artificial one-way propagation delay
	jitter             time.Duration // +/- jitter around oneWayLatency
	lossRate           float64       // 0.0-1.0 deterministic pseudo-random drop rate
	throttleBytesPerS  float64       // >0 enables token-bucket UDP policing (drops excess)
	throttleBurstBytes float64       // token bucket burst capacity
}

type impairedPacketConn struct {
	net.PacketConn
	cfg networkImpairment

	mu          sync.Mutex
	closed      bool
	tokens      float64
	lastRefill  time.Time
	rngState    uint64
	droppedMTU  atomic.Uint64
	droppedLoss atomic.Uint64
	droppedRate atomic.Uint64
	sentPkts    atomic.Uint64
	sentBytes   atomic.Uint64
	wg          sync.WaitGroup
}

func newImpairedPacketConn(tb testing.TB, cfg networkImpairment) *impairedPacketConn {
	tb.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbFailIf(tb, err != nil, "listen impaired udp: %v", err)
	burst := cfg.throttleBurstBytes
	if cfg.throttleBytesPerS > 0 && burst <= 0 {
		burst = cfg.throttleBytesPerS / 4 // 250ms default burst
		if burst < 4096 {
			burst = 4096
		}
	}
	return &impairedPacketConn{
		PacketConn: pc,
		cfg:        cfg,
		tokens:     burst,
		lastRefill: time.Now(),
		rngState:   0x9e3779b97f4a7c15,
	}
}

func (c *impairedPacketConn) nextRandFloatLocked() float64 {
	// xorshift64* deterministic PRNG
	x := c.rngState
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	c.rngState = x
	return float64((x*0x2545F4914F6CDD1D)>>11) / float64(1<<53)
}

func (c *impairedPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if c.cfg.blockAllUDP {
		return len(p), nil
	}
	if c.cfg.mtuBlackhole > 0 && len(p) > c.cfg.mtuBlackhole {
		c.droppedMTU.Add(1)
		return len(p), nil
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, net.ErrClosed
	}
	if c.cfg.lossRate > 0 && c.nextRandFloatLocked() < c.cfg.lossRate {
		c.mu.Unlock()
		c.droppedLoss.Add(1)
		return len(p), nil
	}
	if c.cfg.throttleBytesPerS > 0 {
		now := time.Now()
		dt := now.Sub(c.lastRefill).Seconds()
		c.lastRefill = now
		burst := c.cfg.throttleBurstBytes
		if burst <= 0 {
			burst = c.cfg.throttleBytesPerS / 4
			if burst < 4096 {
				burst = 4096
			}
		}
		c.tokens += dt * c.cfg.throttleBytesPerS
		if c.tokens > burst {
			c.tokens = burst
		}
		if c.tokens < float64(len(p)) {
			c.mu.Unlock()
			c.droppedRate.Add(1)
			return len(p), nil
		}
		c.tokens -= float64(len(p))
	}
	delay := c.cfg.oneWayLatency
	if c.cfg.jitter > 0 {
		r := c.nextRandFloatLocked()*2 - 1 // [-1, 1]
		delay += time.Duration(r * float64(c.cfg.jitter))
		if delay < 0 {
			delay = 0
		}
	}
	c.mu.Unlock()

	c.sentPkts.Add(1)
	c.sentBytes.Add(uint64(len(p)))

	if delay <= 0 {
		return c.PacketConn.WriteTo(p, addr)
	}
	cp := make([]byte, len(p))
	copy(cp, p)
	c.wg.Add(1)
	time.AfterFunc(delay, func() {
		defer c.wg.Done()
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if !closed {
			_, _ = c.PacketConn.WriteTo(cp, addr)
		}
	})
	return len(p), nil
}

func (c *impairedPacketConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	err := c.PacketConn.Close()
	c.wg.Wait()
	return err
}

// --- S2: UDP Blocked / TCP-443 WSS Relay Only ---

func TestEnterprise_S2_UDPBlockedFastFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	wssSrv := startTestWSSRelay(t, "")
	defer wssSrv.Close()

	idA := tbVal(GenerateIdentity())(t, "idA: %v")
	idB := tbVal(GenerateIdentity())(t, "idB: %v")

	relayA, err := NewWSSRelayClient(ctx, idA.PeerID, wssSrv.URL, WSSRelayClientOptions{Identity: idA})
	tbFailIf(t, err != nil, "relayA wss: %v", err)
	relayB, err := NewWSSRelayClient(ctx, idB.PeerID, wssSrv.URL, WSSRelayClientOptions{Identity: idB})
	tbFailIf(t, err != nil, "relayB wss: %v", err)

	blockedPC := newImpairedPacketConn(t, networkImpairment{blockAllUDP: true})
	nodeA, err := NewNode(NodeConfig{
		Identity:          idA,
		PacketConn:        blockedPC,
		Relay:             relayA,
		DirectDialTimeout: 1500 * time.Millisecond,
	})
	tbFailIf(t, err != nil, "nodeA: %v", err)
	defer func() { _ = nodeA.Close() }()

	nodeB, err := NewNode(NodeConfig{
		Identity:   idB,
		ListenAddr: "127.0.0.1:0",
		Relay:      relayB,
	})
	tbFailIf(t, err != nil, "nodeB: %v", err)
	defer func() { _ = nodeB.Close() }()

	time.Sleep(50 * time.Millisecond) // archcheck:allow intentional timing/network simulation

	// Give A a direct address that will be 100% silently dropped by the firewall.
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())

	// Cold dial: Happy Eyeballs should race WSS after ~120ms (not 400ms-1500ms).
	t0 := time.Now()
	conn1, err := nodeA.DialPeer(ctx, idB.PeerID)
	d1 := time.Since(t0)
	tbFailIf(t, err != nil || conn1 == nil, "cold dial under UDP block: %v", err)
	tbFailIf(t, conn1.RemoteAddr().Network() != "mesh-relay", "expected mesh-relay, got %s", conn1.RemoteAddr().Network())
	tbFailIf(t, d1 > 800*time.Millisecond, "S2 cold dial too slow under UDP block: %v", d1)

	// Mark UDP globally blocked (simulating enterprise firewall detection) and redial:
	// fallbackReady closes immediately (0ms delay).
	nodeA.MagicConn().PathTracker().MarkUDPBlocked(time.Minute)
	nodeA.EvictPeerConn(idB.PeerID, conn1)

	t1 := time.Now()
	conn2, err := nodeA.DialPeer(ctx, idB.PeerID)
	d2 := time.Since(t1)
	tbFailIf(t, err != nil || conn2 == nil, "redial under UDP block: %v", err)
	tbFailIf(t, conn2.RemoteAddr().Network() != "mesh-relay", "expected mesh-relay on redial, got %s", conn2.RemoteAddr().Network())
	tbFailIf(t, d2 > 400*time.Millisecond, "S2 redial under UDP-blocked fast path too slow: %v", d2)
	t.Logf("S2 UDP-blocked dial: cold=%v, udp-blocked-fastpath=%v", d1, d2)
}

// --- S3: Symmetric NAT with Stale LAN IP + Relay ---

func TestEnterprise_S3_SymmetricNATStaleLANFastFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	relaySrv, err := StartUDPRelayServer("127.0.0.1:0")
	tbFailIf(t, err != nil, "start relay: %v", err)
	defer func() { _ = relaySrv.Close() }()

	idA := tbVal(GenerateIdentity())(t, "idA: %v")
	idB := tbVal(GenerateIdentity())(t, "idB: %v")
	relayA := tbVal(NewUDPRelayClient(idA.PeerID, relaySrv.Addr().String()))(t, "relayA: %v")
	relayB := tbVal(NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String()))(t, "relayB: %v")

	nodeA := tbVal(NewNode(NodeConfig{
		Identity:          idA,
		ListenAddr:        "127.0.0.1:0",
		Relay:             relayA,
		DirectDialTimeout: 1500 * time.Millisecond,
	}))(t, "nodeA: %v")
	defer func() { _ = nodeA.Close() }()

	nodeB := tbVal(NewNode(NodeConfig{
		Identity:   idB,
		ListenAddr: "127.0.0.1:0",
		Relay:      relayB,
	}))(t, "nodeB: %v")
	defer func() { _ = nodeB.Close() }()

	time.Sleep(50 * time.Millisecond) // archcheck:allow intentional timing/network simulation

	// Peer has BOTH an unreachable WAN IP (Symmetric NAT) AND a stale private LAN IP.
	// Previously, having a private LAN IP forced a 400ms wait even on redial!
	nodeA.AddPeer(idB.PeerID, "198.51.100.77:4433", "192.0.2.99:4433", "10.254.254.254:4433")

	t0 := time.Now()
	conn1, err := nodeA.DialPeer(ctx, idB.PeerID)
	d1 := time.Since(t0)
	tbFailIf(t, err != nil || conn1 == nil, "S3 cold dial: %v", err)
	tbFailIf(t, d1 > 600*time.Millisecond, "S3 cold dial too slow: %v", d1)

	nodeA.EvictPeerConn(idB.PeerID, conn1)
	t1 := time.Now()
	conn2, err := nodeA.DialPeer(ctx, idB.PeerID)
	d2 := time.Since(t1)
	tbFailIf(t, err != nil || conn2 == nil, "S3 redial: %v", err)
	tbFailIf(t, d2 > 250*time.Millisecond, "S3 redial with stale LAN IP should use 15ms recentIndirectPath, took %v", d2)
	t.Logf("S3 Symmetric NAT + stale LAN IP: cold=%v, redial=%v", d1, d2)
}

// --- S4: High Latency + Packet Loss + Adaptive FEC ---

func TestEnterprise_S4_HighLatencyLossAdaptiveFEC(t *testing.T) {
	// 1. Verify adaptive FEC group sizing dramatically cuts unrecoverable frame loss under 5% packet loss.
	payload := bytes.Repeat([]byte("video-keyframe-nalu-data-0123456789abcdef"), 600) // ~24.6 KB (~21 fragments)
	const totalFrames = 200
	const lossRate = 0.05

	runSim := func(adaptiveLoss float64) (completed int, recovered uint64) {
		r := NewDatagramReassembler(ReassemblerConfig{FrameTimeout: 5 * time.Second})
		rng := uint64(0xdeadbeefcafebabe)
		nextDrop := func() bool {
			rng ^= rng >> 12
			rng ^= rng << 25
			rng ^= rng >> 27
			v := float64((rng*0x2545F4914F6CDD1D)>>11) / float64(1<<53)
			return v < lossRate
		}
		for fid := uint32(1); fid <= totalFrames; fid++ {
			pkts, err := EncodeVideoNALUWithAdaptiveFEC(fid, DatagramFlagKeyframe, 0, payload, MaxDatagramPayload, adaptiveLoss)
			tbFailIf(t, err != nil, "encode adaptive FEC: %v", err)
			for _, pkt := range pkts {
				if nextDrop() {
					continue
				}
				frame, err := r.Push(pkt)
				tbFailIf(t, err != nil, "push pkt: %v", err)
				if frame != nil {
					completed++
				}
			}
		}
		return completed, r.Stats().FECRecovered
	}

	fixedDone, fixedRec := runSim(0.0)     // Fixed K=6
	adaptDone, adaptRec := runSim(lossRate) // Adaptive K=2 under 5% loss
	t.Logf("S4 5%% loss video frames (200 keyframes): fixed-FEC=%d/%d (rec=%d), adaptive-FEC=%d/%d (rec=%d)",
		fixedDone, totalFrames, fixedRec, adaptDone, totalFrames, adaptRec)
	tbFailIf(t, adaptDone <= fixedDone, "expected adaptive FEC (%d) to complete more frames than fixed FEC (%d) under 5%% loss", adaptDone, fixedDone)

	// 2. Verify QUIC stream transfer works cleanly under 80ms RTT (40ms one-way) + 3% packet loss + 10ms jitter.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pcA := newImpairedPacketConn(t, networkImpairment{
		oneWayLatency: 40 * time.Millisecond,
		jitter:        10 * time.Millisecond,
		lossRate:      0.03,
	})
	pcB := newImpairedPacketConn(t, networkImpairment{
		oneWayLatency: 40 * time.Millisecond,
		jitter:        10 * time.Millisecond,
		lossRate:      0.03,
	})
	nodeA := tbVal(NewNode(NodeConfig{PacketConn: pcA}))(t, "nodeA: %v")
	defer func() { _ = nodeA.Close() }()
	nodeB := tbVal(NewNode(NodeConfig{PacketConn: pcB}))(t, "nodeB: %v")
	defer func() { _ = nodeB.Close() }()

	nodeB.HandleStream(StreamBlobCAS, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		_, _ = io.Copy(st, st)
	})
	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())

	st, err := nodeA.OpenStream(ctx, nodeB.PeerID(), StreamBlobCAS)
	tbFailIf(t, err != nil, "open stream S4: %v", err)
	defer func() { _ = st.Close() }()

	data := bytes.Repeat([]byte("S4-BDP-PAYLOAD-"), 4096) // 60 KB
	t0 := time.Now()
	_, err = st.Write(data)
	tbFailIf(t, err != nil, "write S4: %v", err)
	if cw, ok := st.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	got, err := io.ReadAll(st)
	dur := time.Since(t0)
	tbFailIf(t, err != nil, "read S4: %v", err)
	tbFailIf(t, !bytes.Equal(got, data), "S4 echo mismatch")
	t.Logf("S4 80ms RTT + 3%% loss + 10ms jitter 60KB round-trip: %v", dur)
}

// --- S5: MTU / PMTUD Blackhole Resilience (drops all packets > 1200B) ---

func TestEnterprise_S5_MTUBlackholeResilience(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Strict 1200B MTU blackhole in both directions!
	pcA := newImpairedPacketConn(t, networkImpairment{mtuBlackhole: 1200})
	pcB := newImpairedPacketConn(t, networkImpairment{mtuBlackhole: 1200})

	nodeA := tbVal(NewNode(NodeConfig{PacketConn: pcA}))(t, "nodeA: %v")
	defer func() { _ = nodeA.Close() }()
	nodeB := tbVal(NewNode(NodeConfig{PacketConn: pcB}))(t, "nodeB: %v")
	defer func() { _ = nodeB.Close() }()

	nodeB.HandleStream(StreamBlobCAS, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		_, _ = io.Copy(st, st)
	})
	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())

	// Handshake MUST succeed immediately because DefaultQUICConfig sets InitialPacketSize=1200.
	t0 := time.Now()
	st, err := nodeA.OpenStream(ctx, nodeB.PeerID(), StreamBlobCAS)
	dialDur := time.Since(t0)
	tbFailIf(t, err != nil, "S5 dial under 1200B MTU blackhole failed: %v", err)
	defer func() { _ = st.Close() }()
	tbFailIf(t, dialDur > 1500*time.Millisecond, "S5 dial stalled under 1200B MTU blackhole: %v", dialDur)

	// Transfer 512 KB round-trip across the 1200B MTU blackhole.
	payload := bytes.Repeat([]byte("MTU-BLACKHOLE-TEST-DATA-01234567"), 16384) // 512 KB
	t1 := time.Now()
	_, err = st.Write(payload)
	tbFailIf(t, err != nil, "S5 write: %v", err)
	if cw, ok := st.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	got, err := io.ReadAll(st)
	xferDur := time.Since(t1)
	tbFailIf(t, err != nil, "S5 read: %v", err)
	tbFailIf(t, !bytes.Equal(got, payload), "S5 payload mismatch")

	mbps := float64(len(payload)*2*8) / xferDur.Seconds() / 1e6
	t.Logf("S5 1200B MTU blackhole: dial=%v, 512KB echo=%v (%.1f Mbps), mtuDropsA=%d, mtuDropsB=%d",
		dialDur, xferDur, mbps, pcA.droppedMTU.Load(), pcB.droppedMTU.Load())

	// Verify MagicConn blackhole detector auto-clamps an address after consecutive >1200B drops.
	tracker := nodeA.MagicConn().PathTracker()
	fakeAddr := &net.UDPAddr{IP: net.ParseIP("198.51.100.200"), Port: 4433}
	tbFailIf(t, tracker.IsMTUClamped(fakeAddr), "expected fakeAddr not clamped initially")
	for i := 0; i < mtuBlackholeLargeThreshold; i++ {
		tracker.recordTX(fakeAddr, 1400)
	}
	tbFailIf(t, !tracker.IsMTUClamped(fakeAddr), "expected fakeAddr to be auto-clamped after %d unacked >1200B packets", mtuBlackholeLargeThreshold)
	clampedCfg := nodeA.quicConfigForAddr(fakeAddr)
	tbFailIf(t, !clampedCfg.DisablePathMTUDiscovery || clampedCfg.InitialPacketSize != safeEnterpriseMTU,
		"expected clamped QUIC config (DisablePathMTUDiscovery=true, InitialPacketSize=1200)")
}

// --- S6: DPI / QoS UDP Throttling (256 kbps) Auto-Steering to Unthrottled Relay ---

func TestEnterprise_S6_DPIUDPThrottlingAutoSteer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	wssSrv := startTestWSSRelay(t, "")
	defer wssSrv.Close()

	idA := tbVal(GenerateIdentity())(t, "idA: %v")
	idB := tbVal(GenerateIdentity())(t, "idB: %v")

	relayA, err := NewWSSRelayClient(ctx, idA.PeerID, wssSrv.URL, WSSRelayClientOptions{Identity: idA})
	tbFailIf(t, err != nil, "relayA wss: %v", err)
	relayB, err := NewWSSRelayClient(ctx, idB.PeerID, wssSrv.URL, WSSRelayClientOptions{Identity: idB})
	tbFailIf(t, err != nil, "relayB wss: %v", err)

	// Simulate enterprise DPI firewall policing direct UDP to 256 kbps (32 KB/s) with 8 KB burst.
	throttledPC := newImpairedPacketConn(t, networkImpairment{
		throttleBytesPerS:  32 * 1024,
		throttleBurstBytes: 8 * 1024,
	})
	nodeA := tbVal(NewNode(NodeConfig{
		Identity:   idA,
		PacketConn: throttledPC,
		Relay:      relayA,
	}))(t, "nodeA: %v")
	defer func() { _ = nodeA.Close() }()

	nodeB := tbVal(NewNode(NodeConfig{
		Identity:   idB,
		ListenAddr: "127.0.0.1:0",
		Relay:      relayB,
	}))(t, "nodeB: %v")
	defer func() { _ = nodeB.Close() }()

	nodeB.HandleStream(StreamBlobCAS, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		_, _ = io.Copy(io.Discard, st)
		_, _ = io.WriteString(st, "OK")
	})

	time.Sleep(50 * time.Millisecond) // archcheck:allow intentional timing/network simulation

	// Initial direct UDP handshake succeeds (fits in the 8KB burst bucket!).
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	conn, err := nodeA.DialPeerDirect(ctx, idB.PeerID)
	tbFailIf(t, err != nil || conn == nil, "S6 initial direct dial: %v", err)
	tbFailIf(t, !isDirectUDPAddr(nodeA.PeerRemoteAddr(idB.PeerID)), "expected initial conn to be direct UDP")

	// Push 128 KB over throttled direct UDP -> triggers UDP policer packet drops.
	chunk := bytes.Repeat([]byte("DPI-THROTTLED-UDP-PAYLOAD-012345"), 4096) // 128 KB
	tBefore := time.Now()
	st1, err := nodeA.OpenStream(ctx, idB.PeerID, StreamBlobCAS)
	tbFailIf(t, err != nil, "open throttled stream: %v", err)
	_, err = st1.Write(chunk)
	tbFailIf(t, err != nil, "write throttled stream: %v", err)
	if cw, ok := st1.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	_, err = io.ReadAll(st1)
	_ = st1.Close()
	durThrottled := time.Since(tBefore)
	tbFailIf(t, err != nil, "read throttled ack: %v", err)

	healthBefore, ok := nodeA.PeerPathHealth(idB.PeerID)
	tbFailIf(t, !ok, "expected PeerPathHealth")
	t.Logf("S6 before steer (throttled UDP): 128KB took %v (%.1f KB/s), loss=%.1f%%, sent=%d, lost=%d, rateDrops=%d",
		durThrottled, float64(len(chunk))/durThrottled.Seconds()/1024,
		healthBefore.LossRate*100, healthBefore.PacketsSent, healthBefore.PacketsLost, throttledPC.droppedRate.Load())

	// Trigger path evaluation & steering (may already have steered in background).
	if isDirectUDPAddr(nodeA.PeerRemoteAddr(idB.PeerID)) {
		steered, serr := nodeA.CheckAndSteerPeerPath(ctx, idB.PeerID)
		tbFailIf(t, serr != nil, "CheckAndSteerPeerPath: %v", serr)
		tbFailIf(t, !steered, "expected CheckAndSteerPeerPath to steer away from 256kbps throttled UDP (loss=%.2f%%, sent=%d, lost=%d)",
			healthBefore.LossRate*100, healthBefore.PacketsSent, healthBefore.PacketsLost)
	}
	tbFailIf(t, nodeA.PeerRemoteAddr(idB.PeerID).Network() != "mesh-relay",
		"expected peer to be steered to mesh-relay, got %v", nodeA.PeerRemoteAddr(idB.PeerID))

	// Now push the same 128 KB over the promoted WSS/TCP-443 relay path!
	tAfter := time.Now()
	st2, err := nodeA.OpenStream(ctx, idB.PeerID, StreamBlobCAS)
	tbFailIf(t, err != nil, "open steered stream: %v", err)
	_, err = st2.Write(chunk)
	tbFailIf(t, err != nil, "write steered stream: %v", err)
	if cw, ok := st2.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	_, err = io.ReadAll(st2)
	_ = st2.Close()
	durSteered := time.Since(tAfter)
	tbFailIf(t, err != nil, "read steered ack: %v", err)

	speedup := float64(durThrottled) / float64(durSteered)
	t.Logf("S6 after steer (WSS relay): 128KB took %v (%.1f KB/s) -> %.1fx speedup!",
		durSteered, float64(len(chunk))/durSteered.Seconds()/1024, speedup)
	tbFailIf(t, durSteered >= durThrottled/3, "expected >=3x speedup after steering to WSS relay (before=%v, after=%v)", durThrottled, durSteered)
}

// --- Benchmarks (S1 - S6) ---

func BenchmarkEnterprise_S1_MagicConnHotPath(b *testing.B) {
	sink, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbFailIf(b, err != nil, "listen sink: %v", err)
	defer func() { _ = sink.Close() }()

	mc, err := NewMagicConn("127.0.0.1:0", nil, nil)
	tbFailIf(b, err != nil, "NewMagicConn: %v", err)
	defer func() { _ = mc.Close() }()

	// Drain sink in background.
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := sink.ReadFrom(buf); err != nil {
				return
			}
		}
	}()

	pkt := make([]byte, 1200)
	dst := sink.LocalAddr()
	b.SetBytes(int64(len(pkt)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mc.WriteTo(pkt, dst); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEnterprise_S1_FECEncodeWordWise(b *testing.B) {
	payload := bytes.Repeat([]byte("video-keyframe-nalu-0123456789ab"), 1024) // 32 KB
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkts, err := EncodeVideoNALUWithAdaptiveFEC(uint32(i+1), DatagramFlagKeyframe, 0, payload, MaxDatagramPayload, 0.05)
		if err != nil || len(pkts) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkEnterprise_S1_MultiStreamThroughput(b *testing.B) {
	ctx := context.Background()
	srv := tbVal(NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"}))(b, "srv: %v")
	defer func() { _ = srv.Close() }()
	cli := tbVal(NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"}))(b, "cli: %v")
	defer func() { _ = cli.Close() }()

	srv.HandleStream(StreamBlobCAS, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		_, _ = io.Copy(io.Discard, st)
		_, _ = io.WriteString(st, "1")
	})
	cli.AddPeer(srv.PeerID(), srv.LocalAddr().String())
	if _, err := cli.DialPeer(ctx, srv.PeerID()); err != nil {
		b.Fatal(err)
	}

	payload := bytes.Repeat([]byte("A"), 64*1024) // 64 KB per stream
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, err := cli.OpenStream(ctx, srv.PeerID(), StreamBlobCAS)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := st.Write(payload); err != nil {
			b.Fatal(err)
		}
		if cw, ok := st.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		var ack [1]byte
		if _, err := io.ReadFull(st, ack[:]); err != nil {
			b.Fatal(err)
		}
		_ = st.Close()
	}
}

func BenchmarkEnterprise_S2_UDPBlockedDial(b *testing.B) {
	ctx := context.Background()
	wssSrv := startTestWSSRelay(b, "")
	defer wssSrv.Close()

	idA := tbVal(GenerateIdentity())(b, "idA: %v")
	idB := tbVal(GenerateIdentity())(b, "idB: %v")
	relayA := tbVal(NewWSSRelayClient(ctx, idA.PeerID, wssSrv.URL, WSSRelayClientOptions{Identity: idA}))(b, "relayA: %v")
	relayB := tbVal(NewWSSRelayClient(ctx, idB.PeerID, wssSrv.URL, WSSRelayClientOptions{Identity: idB}))(b, "relayB: %v")

	blockedPC := newImpairedPacketConn(b, networkImpairment{blockAllUDP: true})
	nodeA := tbVal(NewNode(NodeConfig{Identity: idA, PacketConn: blockedPC, Relay: relayA}))(b, "nodeA: %v")
	defer func() { _ = nodeA.Close() }()
	nodeB := tbVal(NewNode(NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0", Relay: relayB}))(b, "nodeB: %v")
	defer func() { _ = nodeB.Close() }()

	time.Sleep(50 * time.Millisecond) // archcheck:allow intentional timing/network simulation
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	nodeA.MagicConn().PathTracker().MarkUDPBlocked(10 * time.Minute)

	// Warm session ticket once.
	conn, err := nodeA.DialPeer(ctx, idB.PeerID)
	tbFailIf(b, err != nil, "warmup dial: %v", err)
	nodeA.EvictPeerConn(idB.PeerID, conn)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c, err := nodeA.DialPeer(ctx, idB.PeerID)
		if err != nil {
			b.Fatal(err)
		}
		nodeA.EvictPeerConn(idB.PeerID, c)
	}
}

func BenchmarkEnterprise_S5_MTUBlackholeThroughput(b *testing.B) {
	ctx := context.Background()
	pcA := newImpairedPacketConn(b, networkImpairment{mtuBlackhole: 1200})
	pcB := newImpairedPacketConn(b, networkImpairment{mtuBlackhole: 1200})
	nodeA := tbVal(NewNode(NodeConfig{PacketConn: pcA}))(b, "nodeA: %v")
	defer func() { _ = nodeA.Close() }()
	nodeB := tbVal(NewNode(NodeConfig{PacketConn: pcB}))(b, "nodeB: %v")
	defer func() { _ = nodeB.Close() }()

	nodeB.HandleStream(StreamBlobCAS, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		_, _ = io.Copy(io.Discard, st)
		_, _ = io.WriteString(st, "1")
	})
	nodeA.AddPeer(nodeB.PeerID(), nodeB.LocalAddr().String())
	if _, err := nodeA.DialPeer(ctx, nodeB.PeerID()); err != nil {
		b.Fatal(err)
	}

	payload := bytes.Repeat([]byte("M"), 64*1024)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, err := nodeA.OpenStream(ctx, nodeB.PeerID(), StreamBlobCAS)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := st.Write(payload); err != nil {
			b.Fatal(err)
		}
		if cw, ok := st.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		var ack [1]byte
		if _, err := io.ReadFull(st, ack[:]); err != nil {
			b.Fatal(err)
		}
		_ = st.Close()
	}
}

// startTestWSSRelay launches an in-process WSS relay server over httptest.
func startTestWSSRelay(tb testing.TB, authToken string) *testWSSRelay {
	tb.Helper()
	relaySrv := NewWSSRelayServer(WSSRelayConfig{AuthToken: authToken})
	httpSrv := httptest.NewServer(relaySrv.Handler())
	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/relay"
	return &testWSSRelay{relaySrv: relaySrv, httpSrv: httpSrv, URL: wsURL}
}

type testWSSRelay struct {
	relaySrv *WSSRelayServer
	httpSrv  *httptest.Server
	URL      string
}

func (r *testWSSRelay) Close() {
	if r == nil {
		return
	}
	if r.relaySrv != nil {
		_ = r.relaySrv.Close()
	}
	if r.httpSrv != nil {
		r.httpSrv.Close()
	}
}
