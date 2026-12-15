package mesh

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestListenPersistentUDPReusesPortAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	pc1, err := ListenPersistentUDP(dir, "")
	tbFailIf(t, err != nil, "first ListenPersistentUDP: %v", err)
	ua1, ok := pc1.LocalAddr().(*net.UDPAddr)
	tbFailIf(t, !ok || ua1 == nil || ua1.Port <= 0, "invalid udp addr: %v", pc1.LocalAddr())
	port1 := ua1.Port

	pcConflict, err := ListenPersistentUDP(dir, "")
	tbFailIf(t, err != nil, "conflict fallback ListenPersistentUDP: %v", err)
	uaConflict := pcConflict.LocalAddr().(*net.UDPAddr)
	tbFailIf(t, uaConflict.Port == port1 || uaConflict.Port <= 0, "expected distinct fallback port when %d is busy, got %d", port1, uaConflict.Port)
	_ = pcConflict.Close()
	_ = pc1.Close()

	writeSavedMeshPort(dir+"/"+defaultPortStateFile, port1)
	pc2, err := ListenPersistentUDP(dir, "")
	tbFailIf(t, err != nil, "second ListenPersistentUDP after close: %v", err)
	defer func() { _ = pc2.Close() }()
	ua2 := pc2.LocalAddr().(*net.UDPAddr)
	tbFailIf(t, ua2.Port != port1, "expected port %d to be reused across restart, got %d", port1, ua2.Port)

	pcExplicit, err := ListenPersistentUDP(dir, "127.0.0.1:0")
	tbFailIf(t, err != nil, "explicit ListenPersistentUDP: %v", err)
	defer func() { _ = pcExplicit.Close() }()
	tbFailIf(t, readSavedMeshPort(dir+"/"+defaultPortStateFile) != port1, "explicit bind should not overwrite persisted port")
}

func TestAddPeerHintDoesNotPoisonFreshEndpoint(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	server := tbVal(NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"}))(t, "server: %v")
	defer func() { _ = server.Close() }()
	client := tbVal(NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"}))(t, "client: %v")
	defer func() { _ = client.Close() }()

	freshAddr := server.LocalAddr().String()
	client.AddPeer(server.PeerID(), freshAddr)
	client.AddPeerHint(server.PeerID(), "127.0.0.1:1")

	addrs := client.PeerAddrs(server.PeerID())
	tbFailIf(t, len(addrs) != 2 || addrs[0] != freshAddr || addrs[1] != "127.0.0.1:1", "expected fresh addr first and hint second, got %v", addrs)

	staleLink := FormatPeerLink(server.PeerID(), "127.0.0.1:1")
	start := time.Now()
	gotPeer, err := client.DialTarget(ctx, staleLink)
	tbFailIf(t, err != nil, "DialTarget with stale link should use fresh addr: %v", err)
	tbFailIf(t, gotPeer != server.PeerID(), "peer mismatch: got %s want %s", gotPeer, server.PeerID())
	tbFailIf(t, time.Since(start) > 2*time.Second, "DialTarget took too long (%v), stale hint likely poisoned dial", time.Since(start))

	after := client.PeerAddrs(server.PeerID())
	tbFailIf(t, len(after) != 1 || after[0] != freshAddr, "successful direct dial should promote %s and drop stale port on same host, got %v", freshAddr, after)
}

func TestDialPeerHappyEyeballsFastFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relaySrv := tbVal(StartUDPRelayServer("127.0.0.1:0"))(t, "relay: %v")
	defer func() { _ = relaySrv.Close() }()

	idA := tbVal(GenerateIdentity())(t, "idA: %v")
	idB := tbVal(GenerateIdentity())(t, "idB: %v")
	relayA := tbVal(NewUDPRelayClient(idA.PeerID, relaySrv.Addr().String()))(t, "relayA: %v")
	relayB := tbVal(NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String()))(t, "relayB: %v")

	nodeA := tbVal(NewNode(NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0", Relay: relayA}))(t, "nodeA: %v")
	defer func() { _ = nodeA.Close() }()
	nodeB := tbVal(NewNode(NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0", Relay: relayB}))(t, "nodeB: %v")
	defer func() { _ = nodeB.Close() }()
	time.Sleep(50 * time.Millisecond)

	nodeA.AddPeer(idB.PeerID, "127.0.0.1:1")
	start := time.Now()
	conn, err := nodeA.DialPeer(ctx, idB.PeerID)
	elapsed := time.Since(start)
	tbFailIf(t, err != nil, "DialPeer fallback failed: %v", err)
	tbFailIf(t, conn.RemoteAddr().Network() != "mesh-relay", "expected mesh-relay fallback, got %s", conn.RemoteAddr().Network())
	tbFailIf(t, elapsed > 2*time.Second, "expected happy-eyeballs fallback well under 3s direct timeout, took %v", elapsed)
}

func TestLANDiscoveryAdvertiserObservesNeighborAnnouncement(t *testing.T) {
	idA := tbVal(GenerateIdentity())(t, "idA: %v")
	idB := tbVal(GenerateIdentity())(t, "idB: %v")
	observed := make(chan LANDiscoveredPeer, 4)

	advA, err := StartLANDiscoveryAdvertiserWithObserver(func() (LANServiceInfo, bool) {
		return LANServiceInfo{PeerID: idA.PeerID.String(), MeshID: "m-obs", HostID: "host-a", Name: "Host A", MeshPort: 4433, HTTPPort: 3789, IPs: []net.IP{net.ParseIP("192.168.31.10")}}, true
	}, func(p LANDiscoveredPeer) {
		if p.PeerID == idB.PeerID.String() {
			select {
			case observed <- p:
			default:
			}
		}
	})
	tbIf(err != nil, func() { t.Skipf("mDNS socket unavailable: %v", err) })
	defer func() { _ = advA.Close() }()

	advB, err := StartLANDiscoveryAdvertiser(func() (LANServiceInfo, bool) {
		return LANServiceInfo{PeerID: idB.PeerID.String(), MeshID: "m-obs", HostID: "host-b", Name: "Host B", MeshPort: 55894, HTTPPort: 3789, IPs: []net.IP{net.ParseIP("192.168.31.13")}}, true
	})
	tbIf(err != nil, func() { t.Skipf("mDNS socket unavailable: %v", err) })
	defer func() { _ = advB.Close() }()

	select {
	case got := <-observed:
		tbFailIf(t, got.MeshPort != 55894, "expected observed MeshPort 55894, got %d", got.MeshPort)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for passive mDNS observer to receive neighbor announcement")
	}
}
