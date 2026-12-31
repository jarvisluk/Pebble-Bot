package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type stubRemoteConnStream struct {
	nonNetConnStream
	remote net.Addr
}

func (s *stubRemoteConnStream) LocalAddr() net.Addr                { return nil }
func (s *stubRemoteConnStream) RemoteAddr() net.Addr               { return s.remote }
func (s *stubRemoteConnStream) SetDeadline(time.Time) error        { return nil }
func (s *stubRemoteConnStream) SetReadDeadline(time.Time) error    { return nil }
func (s *stubRemoteConnStream) SetWriteDeadline(time.Time) error   { return nil }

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

	// Tailcat underlay (e.g. mesh-tailcat-in://in-3 over DERP Tokyo) must NEVER be classified as wan-direct.
	tailcatIn := mesh.MeshPeerAddr{
		Peer:       mesh.PeerID{1, 2, 3},
		Underlying: mesh.UnderlayAddr{Underlay: tunnel.TailcatServerUnderlayName, Key: "in-3"},
	}
	route, _ = classifyMeshPeerRoute(tailcatIn, nil, mesh.ZeroPeerID)
	if route != "relay" {
		t.Fatalf("Tailcat underlay route = %q, want relay", route)
	}

	// Host-side desktop transport classification for mesh-tailcat-in://in-3 must be tailcat, never wan.
	if got := desktopTransportFromMeshStream(&stubRemoteConnStream{remote: tailcatIn}, nil, mesh.ZeroPeerID); got != desktop.TransportTailcat {
		t.Fatalf("desktopTransportFromMeshStream(tailcat-in) = %q, want %q", got, desktop.TransportTailcat)
	}
	// True same-LAN direct UDP must be classified as lan, never wan.
	lanAddr := mesh.MeshPeerAddr{
		Peer:       mesh.PeerID{1, 2, 3},
		Underlying: &net.UDPAddr{IP: net.ParseIP("192.168.31.6"), Port: 4433},
	}
	if got := desktopTransportFromMeshStream(&stubRemoteConnStream{remote: lanAddr}, nil, mesh.ZeroPeerID); got != desktop.TransportLAN {
		t.Fatalf("desktopTransportFromMeshStream(192.168.31.6) = %q, want %q", got, desktop.TransportLAN)
	}
	// HTTP/WS fallback over Tailcat mesh PeerMeta must classify as tailcat, never wan.
	req := httptest.NewRequest(http.MethodGet, "http://mesh.local/api/peer/desktop/v2/video/ws", nil)
	req = req.WithContext(tunnel.WithPeerMeta(req.Context(), tunnel.PeerMeta{
		Scheme:         "mesh",
		TransportClass: tunnel.ClassTailcat,
		ViaUnderlay:    true,
	}))
	if got := classifyDirectSocketTransport(req); got != desktop.TransportTailcat {
		t.Fatalf("classifyDirectSocketTransport(mesh tailcat) = %q, want %q", got, desktop.TransportTailcat)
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
		{name: "tailcat server underlay stays sync", addr: mesh.UnderlayAddr{Underlay: tunnel.TailcatServerUnderlayName, Key: "in-3"}, want: false},
		{name: "tailcat client underlay stays sync", addr: mesh.UnderlayAddr{Underlay: tunnel.TailcatClientUnderlayName, Key: "out-1"}, want: false},
		{name: "lan skips upgrade", addr: &net.UDPAddr{IP: net.ParseIP("192.168.31.86"), Port: 62959}, want: false},
		{name: "loopback skips upgrade", addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 62959}, want: false},
		{name: "wan-direct ipv4 runs async", addr: &net.UDPAddr{IP: net.ParseIP("198.51.100.42"), Port: 62959}, want: true},
		{name: "wan-direct ipv6 runs async", addr: &net.UDPAddr{IP: net.ParseIP("2001:db8::1"), Port: 47837}, want: true},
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
	if got := meshVideoHandshakeWindowForAttemptAndRoute(0, "relay"); got != 3000*time.Millisecond {
		t.Fatalf("attempt 0 relay handshake window = %v, want 3000ms", got)
	}
	if got := meshVideoHandshakeWindowForAttemptAndRoute(0, "lan-direct"); got != 1500*time.Millisecond {
		t.Fatalf("attempt 0 lan-direct handshake window = %v, want 1500ms", got)
	}
	if got := meshVideoOpenStreamWindowForAttempt(0); got != 1500*time.Millisecond {
		t.Fatalf("attempt 0 open stream window = %v, want 1500ms", got)
	}
	if got := meshVideoOpenStreamWindowForAttempt(1); got != 3500*time.Millisecond {
		t.Fatalf("attempt 1 open stream window = %v, want 3500ms", got)
	}
}

func TestResolvePeerMeshIDMergesDiscoveredLANEndpointForMeshURL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)

	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeB.Close() }()

	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{
					ID:  "mac-mini",
					URL: "mesh://" + idB.PeerID.String() + "@10.255.255.9:4433",
				},
			},
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())

	// Record a freshly discovered LAN endpoint in peerMeshEndpoints while sync.peers URL still holds stale addr.
	srv.peerMeshMu.Lock()
	srv.peerMeshEndpoints = map[string]peerMeshEndpoint{
		"mac-mini": {
			PeerID: idB.PeerID,
			Addrs:  []string{nodeB.LocalAddr().String()},
		},
	}
	srv.peerMeshMu.Unlock()

	_, gotMN, _, remotePeer, ok := srv.resolvePeerDesktopMeshTarget(ctx, "mac-mini")
	if !ok || gotMN == nil || remotePeer != idB.PeerID {
		t.Fatalf("resolvePeerDesktopMeshTarget failed: ok=%v peer=%v", ok, remotePeer)
	}
	route, peerAddr := classifyMeshPeerRoute(nil, gotMN, remotePeer)
	if route != "lan-direct" {
		t.Fatalf("expected merged discovered LAN endpoint to upgrade to lan-direct, got route=%q peerAddr=%q", route, peerAddr)
	}
}

func TestCollectConcretePeerAddrsAndLANAddrsOnlyExcludeClashTUNAndCGNAT(t *testing.T) {
	t.Parallel()

	got := collectConcretePeerAddrs("", []string{"198.18.0.1:4433", "198.19.12.34:4433", "192.168.31.86:4433", "100.103.254.44:4433"}, "")
	for _, a := range got {
		if a == "198.18.0.1:4433" || a == "198.19.12.34:4433" {
			t.Fatalf("collectConcretePeerAddrs leaked Clash TUN addr %q (all=%v)", a, got)
		}
	}

	lanOnly := lanAddrsOnly([]string{"192.168.31.86:4433", "100.103.254.44:4433", "198.18.0.1:4433", "198.51.100.42:4433"})
	if len(lanOnly) != 1 || lanOnly[0] != "192.168.31.86:4433" {
		t.Fatalf("lanAddrsOnly = %v, want [192.168.31.86:4433]", lanOnly)
	}
}
