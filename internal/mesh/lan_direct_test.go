package mesh

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestIsLocalSubnetIPAndLANPriority(t *testing.T) {
	_, lanV4, err := net.ParseCIDR("192.168.31.6/24")
	tbFailIf(t, err != nil, "parse lanV4: %v", err)
	_, lanV6, err := net.ParseCIDR("2409:8a55:2a2:b930:1111::1/64")
	tbFailIf(t, err != nil, "parse lanV6: %v", err)

	restore := setLocalSubnetsOverrideForTest([]*net.IPNet{lanV4, lanV6})
	defer restore()

	tbFailIf(t, !IsLocalSubnetIP(net.ParseIP("192.168.31.86")), "expected 192.168.31.86 to match local /24")
	tbFailIf(t, !IsLocalSubnetIP(net.ParseIP("2409:8a55:2a2:b930:41a:75c4:9df3:2ac0")), "expected same-/64 global IPv6 to match local subnet")
	tbFailIf(t, !IsLANIP(net.ParseIP("2409:8a55:2a2:b930:41a:75c4:9df3:2ac0")), "expected same-/64 global IPv6 to be classified as LAN")
	tbFailIf(t, IsLocalSubnetIP(net.ParseIP("2001:db8::1")), "unrelated global IPv6 must not match local subnet")
	tbFailIf(t, IsLANIP(net.ParseIP("2001:db8::1")), "unrelated global IPv6 must not be LAN")
	tbFailIf(t, IsLocalSubnetIP(net.ParseIP("198.18.0.1")), "benchmark TUN IP must not be local subnet")
	tbFailIf(t, IsLocalSubnetIP(net.ParseIP("100.64.0.1")), "CGNAT IP must not be local subnet")

	raw := []string{
		"198.51.100.9:62959",
		"[2001:db8::9]:62959",
		"[2409:8a55:2a2:b930:41a:75c4:9df3:2ac0]:62959",
		"100.64.0.10:62959",
		"10.0.0.5:62959",
		"192.168.31.86:62959",
	}
	got := SortPeerAddrsLANFirst(raw)
	want := []string{
		"192.168.31.86:62959",
		"10.0.0.5:62959",
		"[2409:8a55:2a2:b930:41a:75c4:9df3:2ac0]:62959",
		"100.64.0.10:62959",
		"198.51.100.9:62959",
		"[2001:db8::9]:62959",
	}
	tbFailIf(t, len(got) != len(want), "sorted len=%d want %d", len(got), len(want))
	for i := range want {
		tbFailIf(t, got[i] != want[i], "sorted[%d] = %q, want %q (all=%v)", i, got[i], want[i], got)
	}
}

func TestDialPeerAbsoluteLANDirectEvenWithRecentIndirectAndThrottled(t *testing.T) {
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

	time.Sleep(50 * time.Millisecond) // archcheck:allow

	// Simulate prior WAN/relay state: recentIndirectPath + directThrottled set,
	// plus stale/unreachable WAN & private IPs listed BEFORE the reachable LAN endpoint.
	nodeA.recordPeerPath(idB.PeerID, true)
	nodeA.markDirectThrottled(idB.PeerID, 2*time.Minute)
	nodeA.AddPeer(idB.PeerID, "198.51.100.1:4789", "10.255.255.1:4789", nodeB.LocalAddr().String())

	t0 := time.Now()
	conn, err := nodeA.DialPeer(ctx, idB.PeerID)
	elapsed := time.Since(t0)
	tbFailIf(t, err != nil || conn == nil, "DialPeer: %v", err)
	tbFailIf(t, !isDirectLANUDPAddr(conn.RemoteAddr()), "expected direct LAN addr, got %v", conn.RemoteAddr())
	tbFailIf(t, nodeA.recentIndirectPath(idB.PeerID), "expected recentIndirectPath cleared after direct LAN win")
	tbFailIf(t, nodeA.isDirectThrottled(idB.PeerID), "expected directThrottled cleared after direct LAN win")
	tbFailIf(t, elapsed > 100*time.Millisecond, "direct LAN dial took %v, want < 100ms", elapsed)
}

func TestUpgradePeerToDirectLANFastEvenWithStaleBlackholeAddrs(t *testing.T) {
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
		Identity:   idA,
		ListenAddr: "127.0.0.1:0",
		Relay:      relayA,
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

	time.Sleep(50 * time.Millisecond) // archcheck:allow

	// Start on relay only.
	nodeA.AddPeer(idB.PeerID, "198.51.100.1:4789")
	conn1, err := nodeA.DialPeer(ctx, idB.PeerID)
	tbFailIf(t, err != nil || conn1 == nil, "initial relay dial: %v", err)
	tbFailIf(t, conn1.RemoteAddr().Network() != "mesh-relay", "expected initial relay conn, got %v", conn1.RemoteAddr())

	// Even with directThrottled set and unreachable blackhole private IPs present,
	// UpgradePeerToDirectLAN must immediately return on the reachable LAN winner.
	nodeA.markDirectThrottled(idB.PeerID, 2*time.Minute)
	nodeA.AddPeer(idB.PeerID, "10.255.255.1:4789", "192.0.2.1:4789", nodeB.LocalAddr().String())

	t0 := time.Now()
	ok := nodeA.UpgradePeerToDirectLAN(ctx, idB.PeerID)
	elapsed := time.Since(t0)
	tbFailIf(t, !ok, "expected UpgradePeerToDirectLAN to succeed")
	tbFailIf(t, !isDirectLANUDPAddr(nodeA.PeerRemoteAddr(idB.PeerID)), "expected direct LAN remote addr after upgrade, got %v", nodeA.PeerRemoteAddr(idB.PeerID))
	tbFailIf(t, elapsed > 50*time.Millisecond, "UpgradePeerToDirectLAN took %v, want < 50ms", elapsed)
}
