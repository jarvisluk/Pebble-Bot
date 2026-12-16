package mesh

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestDefaultQUICConfigDeadPeerDetection(t *testing.T) {
	cfg := DefaultQUICConfig()
	tbFailIf(t, cfg.KeepAlivePeriod != 5*time.Second, "expected KeepAlivePeriod=5s, got %v", cfg.KeepAlivePeriod)
	tbFailIf(t, cfg.MaxIdleTimeout != 20*time.Second, "expected MaxIdleTimeout=20s, got %v", cfg.MaxIdleTimeout)
}

func TestNodeDialPeerFreshRemembersIndirectPathForFastFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	relaySrv, err := StartUDPRelayServer("127.0.0.1:0")
	tbFailIf(t, err != nil, "start relay server: %v", err)
	defer func() { _ = relaySrv.Close() }()

	idA, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idA: %v", err)
	idB, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idB: %v", err)

	relayA, err := NewUDPRelayClient(idA.PeerID, relaySrv.Addr().String())
	tbFailIf(t, err != nil, "relayA: %v", err)
	relayB, err := NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String())
	tbFailIf(t, err != nil, "relayB: %v", err)

	nodeA, err := NewNode(NodeConfig{
		Identity:          idA,
		ListenAddr:        "127.0.0.1:0",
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

	time.Sleep(50 * time.Millisecond)

	// Unreachable WAN IP forces fallback to relay.
	nodeA.AddPeer(idB.PeerID, "198.51.100.1:4789")

	t0 := time.Now()
	conn1, err := nodeA.DialPeer(ctx, idB.PeerID)
	d1 := time.Since(t0)
	tbFailIf(t, err != nil || conn1 == nil, "first DialPeer via relay: %v", err)
	tbFailIf(t, conn1.RemoteAddr().Network() != "mesh-relay", "expected relay conn, got %v", conn1.RemoteAddr().Network())
	tbFailIf(t, !nodeA.recentIndirectPath(idB.PeerID), "expected recentIndirectPath to be recorded after relay win")
	tbFailIf(t, d1 > 1200*time.Millisecond, "first relay fallback too slow: %v", d1)

	// Evict conn and redial: recent indirect path should trigger fast ~25ms fallback for WAN-only targets.
	nodeA.evictConn(idB.PeerID, conn1)
	_ = conn1.CloseWithError(errCodeNodeClosing, "test redial")

	t1 := time.Now()
	conn2, err := nodeA.DialPeer(ctx, idB.PeerID)
	d2 := time.Since(t1)
	tbFailIf(t, err != nil || conn2 == nil, "second DialPeer via relay: %v", err)
	tbFailIf(t, conn2.RemoteAddr().Network() != "mesh-relay", "expected relay conn on redial, got %v", conn2.RemoteAddr().Network())
	tbFailIf(t, d2 > 600*time.Millisecond, "second relay fallback with recentIndirectPath too slow: %v", d2)

	// Upgrading to direct LAN should clear the indirect path memory.
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	tbFailIf(t, !nodeA.UpgradePeerToDirectLAN(ctx, idB.PeerID), "expected UpgradePeerToDirectLAN to succeed")
	tbFailIf(t, nodeA.recentIndirectPath(idB.PeerID), "expected recentIndirectPath to be cleared after direct upgrade")
}

func TestRegisterConnProtectsAliveDirectLANFromIndirectOverwrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	relaySrv, err := StartUDPRelayServer("127.0.0.1:0")
	tbFailIf(t, err != nil, "start relay server: %v", err)
	defer func() { _ = relaySrv.Close() }()

	idA, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idA: %v", err)
	idB, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idB: %v", err)

	relayA, err := NewUDPRelayClient(idA.PeerID, relaySrv.Addr().String())
	tbFailIf(t, err != nil, "relayA: %v", err)
	relayB, err := NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String())
	tbFailIf(t, err != nil, "relayB: %v", err)

	nodeA, err := NewNode(NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0", Relay: relayA})
	tbFailIf(t, err != nil, "nodeA: %v", err)
	defer func() { _ = nodeA.Close() }()

	nodeB, err := NewNode(NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0", Relay: relayB})
	tbFailIf(t, err != nil, "nodeB: %v", err)
	defer func() { _ = nodeB.Close() }()

	time.Sleep(50 * time.Millisecond)

	// Establish direct LAN connection A -> B.
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	directConn, err := nodeA.DialPeerDirect(ctx, idB.PeerID)
	tbFailIf(t, err != nil || directConn == nil, "DialPeerDirect: %v", err)
	tbFailIf(t, !isDirectLANUDPAddr(nodeA.PeerRemoteAddr(idB.PeerID)), "expected direct LAN remote addr, got %v", nodeA.PeerRemoteAddr(idB.PeerID))

	// Dial an indirect relay connection from A -> B and pass it to registerConn.
	clientTLS, err := ClientTLSConfig(TLSOptions{Identity: idA, ExpectedPeer: &idB.PeerID, ALPN: nodeA.alpn})
	tbFailIf(t, err != nil, "clientTLS: %v", err)
	_, relayConn, err := nodeA.dialAndAttest(ctx, RelayAddr{Peer: idB.PeerID, RelayURL: relayA.URL()}, clientTLS, &idB.PeerID)
	tbFailIf(t, err != nil || relayConn == nil, "dial relay: %v", err)

	nodeA.registerConn(idB.PeerID, relayConn)
	tbFailIf(t, !isDirectLANUDPAddr(nodeA.PeerRemoteAddr(idB.PeerID)), "registerConn must not overwrite alive Direct LAN conn with relay conn, got %v", nodeA.PeerRemoteAddr(idB.PeerID))
	tbFailIf(t, nodeA.getPooledConn(idB.PeerID) != directConn, "expected directConn to remain active in n.conns")

	// Once directConn is evicted/closed, registering relayConn succeeds.
	tbFailIf(t, !nodeA.EvictPeerConn(idB.PeerID, directConn), "expected EvictPeerConn to evict directConn")
	nodeA.registerConn(idB.PeerID, relayConn)
	tbFailIf(t, nodeA.getPooledConn(idB.PeerID) != relayConn, "expected relayConn to be registered after directConn eviction")
}

func TestNodeEvictPeerConn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idA: %v", err)
	idB, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idB: %v", err)

	nodeA, err := NewNode(NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "nodeA: %v", err)
	defer func() { _ = nodeA.Close() }()

	nodeB, err := NewNode(NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "nodeB: %v", err)
	defer func() { _ = nodeB.Close() }()

	// Evicting non-existent peer returns false.
	tbFailIf(t, nodeA.EvictPeerConn(idB.PeerID, nil), "expected false when no conn exists")

	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	conn1, err := nodeA.DialPeer(ctx, idB.PeerID)
	tbFailIf(t, err != nil || conn1 == nil, "DialPeer: %v", err)

	// Open a second conn to use as a mismatched stale pointer.
	clientTLS, err := ClientTLSConfig(TLSOptions{Identity: idA, ExpectedPeer: &idB.PeerID, ALPN: nodeA.alpn})
	tbFailIf(t, err != nil, "clientTLS: %v", err)
	udpAddr, err := net.ResolveUDPAddr("udp", nodeB.LocalAddr().String())
	tbFailIf(t, err != nil, "resolve: %v", err)
	_, otherConn, err := nodeA.dialAndAttest(ctx, udpAddr, clientTLS, &idB.PeerID)
	tbFailIf(t, err != nil || otherConn == nil, "dial otherConn: %v", err)
	defer func() { _ = otherConn.CloseWithError(errCodeNodeClosing, "cleanup") }()

	// Mismatched stale conn must not evict active conn.
	tbFailIf(t, nodeA.EvictPeerConn(idB.PeerID, otherConn), "expected false when stale != active conn")
	tbFailIf(t, nodeA.getPooledConn(idB.PeerID) != conn1, "active conn1 must remain pooled")

	// Matching stale conn evicts and closes asynchronously.
	tbFailIf(t, !nodeA.EvictPeerConn(idB.PeerID, conn1), "expected true when stale == active conn")
	tbFailIf(t, nodeA.getPooledConn(idB.PeerID) != nil, "expected peer conn to be removed after EvictPeerConn")

	select {
	case <-conn1.Context().Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("expected evicted conn1 to be closed asynchronously")
	}

	// Re-dial and evict unconditionally with stale == nil.
	conn2, err := nodeA.DialPeer(ctx, idB.PeerID)
	tbFailIf(t, err != nil || conn2 == nil, "redial: %v", err)
	tbFailIf(t, !nodeA.EvictPeerConn(idB.PeerID, nil), "expected true when stale == nil")
	tbFailIf(t, nodeA.getPooledConn(idB.PeerID) != nil, "expected peer conn to be removed when stale == nil")
	select {
	case <-conn2.Context().Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("expected evicted conn2 to be closed asynchronously")
	}
}

type countingDeadlinePacketConn struct {
	net.PacketConn
	setWriteDeadlineCalls atomic.Int64
}

func (c *countingDeadlinePacketConn) SetWriteDeadline(t time.Time) error {
	c.setWriteDeadlineCalls.Add(1)
	return c.PacketConn.SetWriteDeadline(t)
}

func TestMagicConnWriteToZeroDeadlineFastPath(t *testing.T) {
	rawPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbFailIf(t, err != nil, "listen raw udp: %v", err)
	countingPC := &countingDeadlinePacketConn{PacketConn: rawPC}

	sinkPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbFailIf(t, err != nil, "listen sink udp: %v", err)
	defer func() { _ = sinkPC.Close() }()

	mc, err := NewMagicConn("", countingPC, nil)
	tbFailIf(t, err != nil, "NewMagicConn: %v", err)
	defer func() { _ = mc.Close() }()

	// Repeated writes with zero deadline must skip udp.SetWriteDeadline completely.
	for i := 0; i < 10; i++ {
		_, err := mc.WriteTo([]byte("ping"), sinkPC.LocalAddr())
		tbFailIf(t, err != nil, "WriteTo zero-deadline #%d: %v", i, err)
	}
	tbFailIf(t, countingPC.setWriteDeadlineCalls.Load() != 0, "expected 0 SetWriteDeadline calls on zero-deadline hot path, got %d", countingPC.setWriteDeadlineCalls.Load())

	// Setting a non-zero deadline triggers SetWriteDeadline once across multiple writes.
	dl := time.Now().Add(5 * time.Second)
	tbFailIf(t, mc.SetWriteDeadline(dl) != nil, "SetWriteDeadline non-zero")
	for i := 0; i < 5; i++ {
		_, err := mc.WriteTo([]byte("ping"), sinkPC.LocalAddr())
		tbFailIf(t, err != nil, "WriteTo non-zero #%d: %v", i, err)
	}
	tbFailIf(t, countingPC.setWriteDeadlineCalls.Load() != 1, "expected 1 SetWriteDeadline call for unchanged non-zero deadline, got %d", countingPC.setWriteDeadlineCalls.Load())

	// Clearing back to zero triggers SetWriteDeadline once, then skips subsequent zero writes.
	tbFailIf(t, mc.SetWriteDeadline(time.Time{}) != nil, "SetWriteDeadline zero")
	for i := 0; i < 5; i++ {
		_, err := mc.WriteTo([]byte("ping"), sinkPC.LocalAddr())
		tbFailIf(t, err != nil, "WriteTo cleared-zero #%d: %v", i, err)
	}
	tbFailIf(t, countingPC.setWriteDeadlineCalls.Load() != 2, "expected 2 total SetWriteDeadline calls after clearing to zero, got %d", countingPC.setWriteDeadlineCalls.Load())
}
