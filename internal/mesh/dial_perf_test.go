package mesh

import (
	"context"
	"testing"
	"time"
)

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

	// Unreachable LAN IP forces fallback to relay.
	nodeA.AddPeer(idB.PeerID, "10.255.255.1:4789")

	t0 := time.Now()
	conn1, err := nodeA.DialPeer(ctx, idB.PeerID)
	d1 := time.Since(t0)
	tbFailIf(t, err != nil || conn1 == nil, "first DialPeer via relay: %v", err)
	tbFailIf(t, conn1.RemoteAddr().Network() != "mesh-relay", "expected relay conn, got %v", conn1.RemoteAddr().Network())
	tbFailIf(t, !nodeA.recentIndirectPath(idB.PeerID), "expected recentIndirectPath to be recorded after relay win")
	tbFailIf(t, d1 > 1200*time.Millisecond, "first relay fallback too slow: %v", d1)

	// Evict conn and redial: recent indirect path should trigger fast ~25ms fallback.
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
