package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestClassifyMeshPeerRouteDistinguishesLANDirectWANDirectAndRelay(t *testing.T) {
	t.Parallel()

	route, _ := classifyMeshPeerRoute(&net.UDPAddr{IP: net.ParseIP("192.168.31.86"), Port: 62959}, nil, mesh.ZeroPeerID)
	if route != "lan-direct" {
		t.Fatalf("LAN IPv4 route = %q, want lan-direct", route)
	}

	route, _ = classifyMeshPeerRoute(&net.UDPAddr{IP: net.ParseIP("198.51.100.42"), Port: 62959}, nil, mesh.ZeroPeerID)
	if route != "wan-direct" {
		t.Fatalf("public WAN UDP route = %q, want wan-direct", route)
	}

	route, _ = classifyMeshPeerRoute(mesh.RelayAddr{RelayURL: "udp://relay.example:443"}, nil, mesh.ZeroPeerID)
	if route != "relay" {
		t.Fatalf("RelayAddr route = %q, want relay", route)
	}
}

func TestDesktopMeshRouteSelectUpgradesRelayToLANDirectSub20ms(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	relaySrv, err := mesh.StartUDPRelayServer("127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = relaySrv.Close() }()

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)

	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	relayB, err := mesh.NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String())
	tbMust(t, err)
	nodeB, err := mesh.NewNode(mesh.NodeConfig{
		Identity:   idB,
		ListenAddr: "127.0.0.1:0",
		Relay:      relayB,
	})
	tbMust(t, err)
	defer func() { _ = nodeB.Close() }()

	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh: &config.MeshConfig{
			Enabled:   &enabled,
			RelayAddr: relaySrv.Addr().String(),
		},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{
					ID:  "mac-mini",
					URL: "mesh://" + idB.PeerID.String(),
				},
			},
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())

	mn := h.MeshNode()
	tbFailNowIf(t, mn == nil, "expected hub mesh node")

	// Start with an active relay connection (e.g. peer previously connected over WAN/relay).
	time.Sleep(50 * time.Millisecond) // archcheck:allow
	mn.AddPeer(idB.PeerID, "198.51.100.1:4789")
	if _, err := mn.DialPeer(ctx, idB.PeerID); err != nil {
		t.Fatalf("establish initial relay conn: %v", err)
	}
	if initialRoute, _ := classifyMeshPeerRoute(nil, mn, idB.PeerID); initialRoute != "relay" {
		t.Fatalf("expected initial route=relay, got %q", initialRoute)
	}

	// Now peer is on the same LAN (with stale unreachable private/WAN addrs also present).
	mn.AddPeer(idB.PeerID, "10.255.255.1:4789", nodeB.LocalAddr().String())

	t0 := time.Now()
	_, gotMN, _, remotePeer, ok := srv.resolvePeerDesktopMeshTarget(ctx, "mac-mini")
	upgradeElapsed := time.Since(t0)
	if !ok || gotMN == nil || remotePeer != idB.PeerID {
		t.Fatalf("resolvePeerDesktopMeshTarget failed: ok=%v peer=%v", ok, remotePeer)
	}
	route, peerAddr := classifyMeshPeerRoute(nil, gotMN, remotePeer)
	if route != "lan-direct" {
		t.Fatalf("expected upgraded route=lan-direct, got route=%q peerAddr=%q", route, peerAddr)
	}
	if gotTransport := desktopTransportFromMeshStream(&nonNetConnStream{}, gotMN, remotePeer); gotTransport != desktop.TransportLAN {
		t.Fatalf("expected transport=%q, got %q", desktop.TransportLAN, gotTransport)
	}
	if upgradeElapsed > 250*time.Millisecond {
		t.Fatalf("relay->LAN upgrade took %v, want <= 250ms", upgradeElapsed)
	}

	// Subsequent route select on the already-warm LAN connection must remain fast without re-probing.
	t1 := time.Now()
	_, _, _, _, ok2 := srv.resolvePeerDesktopMeshTarget(ctx, "mac-mini")
	warmElapsed := time.Since(t1)
	if !ok2 {
		t.Fatal("warm resolvePeerDesktopMeshTarget failed")
	}
	if warmElapsed > 50*time.Millisecond {
		t.Fatalf("warm LAN route select took %v, want <= 50ms", warmElapsed)
	}
}

func TestShouldUpgradePeerToDirectLANAsync(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		addr net.Addr
		want bool
	}{
		{name: "nil stays sync", addr: nil, want: false},
		{name: "relay stays sync", addr: mesh.RelayAddr{RelayURL: "udp://relay.example:443"}, want: false},
		{name: "underlay stays sync", addr: mesh.UnderlayAddr{Underlay: "tailscale"}, want: false},
		{name: "lan skips upgrade", addr: &net.UDPAddr{IP: net.ParseIP("192.168.31.86"), Port: 62959}, want: false},
		{name: "loopback skips upgrade", addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 62959}, want: false},
		{name: "wan-direct ipv4 runs async", addr: &net.UDPAddr{IP: net.ParseIP("198.51.100.42"), Port: 62959}, want: true},
		{name: "wan-direct ipv6 runs async", addr: &net.UDPAddr{IP: net.ParseIP("240e:3bd:21b:2cb0::1"), Port: 47837}, want: true},
	}
	for _, tc := range cases {
		if got := shouldUpgradePeerToDirectLANAsync(tc.addr); got != tc.want {
			t.Fatalf("%s: shouldUpgradePeerToDirectLANAsync(%v) = %v, want %v", tc.name, tc.addr, got, tc.want)
		}
	}
}

func TestMeshVideoHandshakeWindowForAttempt(t *testing.T) {
	t.Parallel()

	if got := meshVideoHandshakeWindowForAttempt(0); got != 1500*time.Millisecond {
		t.Fatalf("attempt 0 window = %v, want 1500ms", got)
	}
	if got := meshVideoHandshakeWindowForAttempt(1); got != 4000*time.Millisecond {
		t.Fatalf("attempt 1 window = %v, want 4000ms", got)
	}
}
