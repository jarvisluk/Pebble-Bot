package mesh

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestComputeSASCodeDeterministicAndFormatted(t *testing.T) {
	idA, idB := tbVal(GenerateIdentity())(t, "gen A: %v"), tbVal(GenerateIdentity())(t, "gen B: %v")
	c1, c2 := ComputeSASCode(idA.PeerID.String(), idB.PeerID.String(), "nonce-123"), ComputeSASCode(strings.ToUpper(idA.PeerID.String()), idB.PeerID.String(), " nonce-123 ")
	tbFailIf(t, c1 != c2, "expected case/whitespace-normalized SAS match, got %q vs %q", c1, c2)
	tbFailIf(t, len(c1) != 7 || c1[3] != ' ', "expected 'NNN NNN' format, got %q", c1)
	tbLazyF(t, len(NormalizeSASCode(c1)) != 6, "expected 6 digits, got %q", func() []any { return []any{NormalizeSASCode(c1)} })
	c3 := ComputeSASCode(idA.PeerID.String(), idB.PeerID.String(), "nonce-456")
	tbFailIf(t, c3 == c1, "expected different nonces to produce different SAS codes")
}
func TestInviteURIRoundTripAndMeshCompat(t *testing.T) {
	id := tbVal(GenerateIdentity())(t, "gen id: %v")
	orig := InvitePayload{Version: 1, PeerID: id.PeerID.String(), EnrollToken: "enr_abc123", Addrs: []string{"192.168.1.10:4433", "10.0.0.2:4433"}, Relay: "https://relay.example.com", Tailcat: "tc1234", Name: "Mac Studio", MeshID: "a1b2c3d4e5f6"}
	uri := FormatInviteURI(orig)
	tbFailIf(t, !strings.HasPrefix(uri, "pebble://join?"), "unexpected invite uri %q", uri)
	parsed := tbVal(ParseInviteURI(uri))(t, "parse invite: %v")
	tbFailIf(t, parsed.PeerID != orig.PeerID || parsed.EnrollToken != orig.EnrollToken || parsed.Name != orig.Name || parsed.MeshID != orig.MeshID || parsed.Relay != orig.Relay || parsed.Tailcat != orig.Tailcat, "roundtrip mismatch: got %+v want %+v", parsed, orig)
	tbLazyF(t, len(parsed.Addrs) != 2 || parsed.Addrs[0] != "192.168.1.10:4433", "unexpected addrs: %v", func() []any { return []any{parsed.Addrs} })
	links := parsed.CandidateMeshLinks()
	tbFailIf(t, len(links) < 2, "expected candidate mesh links, got %v", links)
	meshRaw := "mesh://" + id.PeerID.String() + "@192.168.1.20:4433#token=tok-xyz"
	meshParsed := tbVal(ParseInviteURI(meshRaw))(t, "parse legacy mesh link: %v")
	tbFailIf(t, meshParsed.PeerID != id.PeerID.String() || meshParsed.EnrollToken != "tok-xyz" || len(meshParsed.Addrs) != 1 || meshParsed.Addrs[0] != "192.168.1.20:4433", "unexpected mesh parsed: %+v", meshParsed)
}
func TestMDNSBuildAndParseRoundTrip(t *testing.T) {
	id, q := tbVal(GenerateIdentity())(t, "gen id: %v"), tbVal(BuildMDNSQueryPacket(MDNSServiceType))(t, "build query: %v")
	tbFailIf(t, !isMDNSQueryForPebble(q), "expected pebble mdns query to match")
	info := LANServiceInfo{PeerID: id.PeerID.String(), MeshID: "deadbeef1234", HostID: "mac-mini", Name: "Mac mini", PriorityTier: "primary", MeshPort: 4433, HTTPPort: 3789, Version: "0.2.85", IPs: []net.IP{net.ParseIP("192.168.1.50")}}
	resp := tbVal(BuildMDNSResponsePacket(info, 120))(t, "build response: %v")
	tbFailIf(t, isMDNSQueryForPebble(resp), "response packet must not match query check")
	peers, ok := ParseMDNSResponsePacket(resp, nil)
	tbFailIf(t, !ok || len(peers) != 1, "expected 1 parsed peer, got ok=%v len=%d", ok, len(peers))
	got := peers[0]
	tbFailIf(t, got.PeerID != id.PeerID.String() || got.MeshID != "deadbeef1234" || got.Name != "Mac mini" || got.PriorityTier != "primary" || got.MeshPort != 4433 || got.HTTPPort != 3789 || got.Version != "0.2.85", "unexpected parsed peer: %+v", got)
	tbLazyF(t, len(got.Addrs) != 1 || got.Addrs[0] != "192.168.1.50:4433", "unexpected addrs: %v", func() []any { return []any{got.Addrs} })
	bye := tbVal(BuildMDNSResponsePacket(info, 0))(t, "build goodbye: %v")
	if byePeers, _ := ParseMDNSResponsePacket(bye, nil); len(byePeers) != 0 {
		t.Fatalf("expected goodbye ttl=0 packet to yield 0 peers, got %+v", byePeers)
	}
}
func TestGroupLANPeersByMeshPrefersPrimary(t *testing.T) {
	groups := GroupLANPeersByMesh([]LANDiscoveredPeer{{PeerID: "p-lap", MeshID: "m1", Name: "MacBook", PriorityTier: "standard"}, {PeerID: "p-mini", MeshID: "m1", Name: "Mac mini", PriorityTier: "primary"}, {PeerID: "p-gpu", MeshID: "m2", Name: "Linux GPU", PriorityTier: "on_demand"}})
	tbFailIf(t, len(groups) != 2, "expected 2 mesh groups, got %d", len(groups))
	var m1 *LANMeshGroup
	for i := range groups {
		tbIf(groups[i].MeshID == "m1", func() { m1 = &groups[i] })
	}
	tbFailIf(t, m1 == nil || m1.PrimaryPeer.PeerID != "p-mini" || len(m1.Peers) != 2, "expected m1 primary peer p-mini, got %+v", m1)
}
func TestIsExcludedLANInterface(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"meta", true},
		{"Meta", true},
		{"meta0", true},
		{"utun3", true},
		{"tun0", true},
		{"tailscale0", true},
		{"wg0", true},
		{"docker0", true},
		{"veth1234", true},
		{"br-abc", true},
		{"en0", false},
		{"eth0", false},
		{"Wi-Fi", false},
		{"Ethernet", false},
	}
	for _, tc := range cases {
		if got := isExcludedLANInterface(tc.name); got != tc.want {
			t.Fatalf("isExcludedLANInterface(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
func TestIsLANAdvertiseIPv4(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{{"192.168.31.6", true}, {"10.0.0.5", true}, {"172.16.1.2", true}, {"172.31.255.1", true}, {"100.103.254.44", false}, {"198.18.0.1", false}, {"127.0.0.1", false}, {"169.254.1.1", false}, {"8.8.8.8", false}}
	for _, tc := range cases {
		if got := IsLANAdvertiseIPv4(net.ParseIP(tc.ip)); got != tc.want {
			t.Fatalf("IsLANAdvertiseIPv4(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}
func TestSortLANIPv4sNumericAndDefaultRoutePreference(t *testing.T) {
	// Numeric sorting puts .86 before .186 (lexicographical would put "186" < "86").
	ips := []net.IP{
		net.ParseIP("192.168.31.186").To4(),
		net.ParseIP("192.168.31.86").To4(),
		net.ParseIP("192.168.31.9").To4(),
	}
	sortLANIPv4s(ips, nil)
	got := []string{ips[0].String(), ips[1].String(), ips[2].String()}
	want := []string{"192.168.31.9", "192.168.31.86", "192.168.31.186"}
	for i := range want {
		tbFailIf(t, got[i] != want[i], "numeric sort idx %d: got %s want %s (full=%v)", i, got[i], want[i], got)
	}

	// Default-route preferred interface IP is always placed first, remaining sorted numerically.
	ips2 := []net.IP{
		net.ParseIP("192.168.31.186").To4(),
		net.ParseIP("10.0.0.5").To4(),
		net.ParseIP("192.168.31.86").To4(),
	}
	sortLANIPv4s(ips2, net.ParseIP("192.168.31.86"))
	got2 := []string{ips2[0].String(), ips2[1].String(), ips2[2].String()}
	want2 := []string{"192.168.31.86", "10.0.0.5", "192.168.31.186"}
	for i := range want2 {
		tbFailIf(t, got2[i] != want2[i], "preferred sort idx %d: got %s want %s (full=%v)", i, got2[i], want2[i], got2)
	}
}
func TestIsPrivateOrLoopbackIPRecognizesCGNAT(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"100.64.0.1", true},
		{"100.103.254.44", true},
		{"100.127.255.254", true},
		{"100.63.255.255", false},
		{"100.128.0.1", false},
		{"192.168.31.86", true},
		{"127.0.0.1", true},
		{"1.1.1.1", false},
	}
	for _, tc := range cases {
		if got := IsPrivateOrLoopbackIP(net.ParseIP(tc.ip)); got != tc.want {
			t.Fatalf("IsPrivateOrLoopbackIP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}
func TestMDNSQueryParseQUAndLiveBrowseRoundTrip(t *testing.T) {
	qu, err := buildMDNSQueryPacket(MDNSServiceType, true)
	tbFailIf(t, err != nil, "build qu query: %v", err)
	matched, wantsUnicast, _ := parseMDNSQueryForPebble(qu)
	tbFailIf(t, !matched || !wantsUnicast, "expected QU query to match with wantsUnicast=true, got matched=%v unicast=%v", matched, wantsUnicast)
	id, err := GenerateIdentity()
	tbFailIf(t, err != nil, "gen id: %v", err)
	adv, err := StartLANDiscoveryAdvertiser(func() (LANServiceInfo, bool) {
		return LANServiceInfo{PeerID: id.PeerID.String(), MeshID: "roundtrip123", HostID: "test-host", Name: "Test Host", PriorityTier: "primary", MeshPort: 47077, HTTPPort: 3789, Version: "0.2.94", IPs: []net.IP{net.ParseIP("192.168.31.99")}}, true
	})
	tbIf(err != nil, func() { t.Skipf("mDNS socket unavailable in test env: %v", err) })
	defer func() { _ = adv.Close() }()
	peers, found := tbVal(BrowseLANPeers(context.Background(), 1200*time.Millisecond, ""))(t, "browse lan peers: %v"), false
	for _, p := range peers {
		if p.PeerID == id.PeerID.String() {
			found = true
			tbFailIf(t, p.MeshPort != 47077 || p.Name != "Test Host", "unexpected discovered peer: %+v", p)
			break
		}
	}
	tbLazyF(t, !found, "expected BrowseLANPeers to discover live advertiser %s, got %+v", func() []any { return []any{id.PeerID.String(), peers} })
}

func TestFilterOutLocalPeers(t *testing.T) {
	localIPs := map[string]struct{}{
		"127.0.0.1":     {},
		"::1":           {},
		"192.168.31.86": {},
	}
	peers := []LANDiscoveredPeer{
		{
			PeerID:   "self-pebble",
			Name:     "Mac-Mini",
			Addrs:    []string{"192.168.31.86:4242"},
			MeshLink: "mesh://self-pebble@192.168.31.86:4242",
		},
		{
			PeerID:   "self-desktop",
			Name:     "Mac-Mini",
			Addrs:    []string{"192.168.31.86:7890"},
			MeshLink: "mesh://self-desktop@192.168.31.86:7890",
		},
		{
			PeerID:   "self-loopback",
			Name:     "Loopback",
			Addrs:    []string{"127.0.0.1:4242"},
			MeshLink: "mesh://self-loopback@127.0.0.1:4242",
		},
		{
			PeerID:   "remote-predator",
			Name:     "predator",
			Addrs:    []string{"192.168.31.99:4242"},
			MeshLink: "mesh://remote-predator@192.168.31.99:4242",
		},
	}
	got := filterOutLocalPeersWithSet(peers, localIPs)
	if len(got) != 1 || got[0].PeerID != "remote-predator" {
		t.Fatalf("expected only remote-predator, got %+v", got)
	}
}
