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
	orig := InvitePayload{Version: 1, PeerID: id.PeerID.String(), EnrollToken: "enr_abc123", Addrs: []string{"192.168.1.10:4433", "10.0.0.2:4433"}, Relay: "https://relay.example.com", Tailcat: "tc1234", Name: "Mac Studio", MeshID: "a1b2c3d4e5f6", MeshSize: 3}
	uri := FormatInviteURI(orig)
	tbFailIf(t, !strings.HasPrefix(uri, "pebble://join?"), "unexpected invite uri %q", uri)
	parsed := tbVal(ParseInviteURI(uri))(t, "parse invite: %v")
	tbFailIf(t, parsed.PeerID != orig.PeerID || parsed.EnrollToken != orig.EnrollToken || parsed.Name != orig.Name || parsed.MeshID != orig.MeshID || parsed.MeshSize != orig.MeshSize || parsed.Relay != orig.Relay || parsed.Tailcat != orig.Tailcat, "roundtrip mismatch: got %+v want %+v", parsed, orig)
	tbLazyF(t, len(parsed.Addrs) != 2 || parsed.Addrs[0] != "192.168.1.10:4433", "unexpected addrs: %v", func() []any { return []any{parsed.Addrs} })
	links := parsed.CandidateMeshLinks()
	tbFailIf(t, len(links) < 2, "expected candidate mesh links, got %v", links)
	meshRaw := "mesh://" + id.PeerID.String() + "@192.168.1.20:4433#token=tok-xyz"
	meshParsed := tbVal(ParseInviteURI(meshRaw))(t, "parse legacy mesh link: %v")
	tbFailIf(t, meshParsed.PeerID != id.PeerID.String() || meshParsed.EnrollToken != "tok-xyz" || len(meshParsed.Addrs) != 1 || meshParsed.Addrs[0] != "192.168.1.20:4433", "unexpected mesh parsed: %+v", meshParsed)
}

func TestResolvePairingDirection(t *testing.T) {
	cases := []struct {
		name           string
		localMeshID    string
		localMeshSize  int
		targetMeshID   string
		targetMeshSize int
		want           PairingDirection
	}{
		{"same_mesh_case_insensitive", "abc123", 3, "ABC123", 3, PairingDirectionAlreadySameMesh},
		{"standalone_scans_standalone", "m1", 1, "m2", 1, PairingDirectionJoinTarget},
		{"standalone_scans_existing_mesh", "", 1, "m2", 3, PairingDirectionJoinTarget},
		{"existing_mesh_scans_standalone", "m1", 3, "m2", 1, PairingDirectionPullTarget},
		{"existing_mesh_scans_zero_size_legacy", "m1", 2, "m2", 0, PairingDirectionPullTarget},
		{"two_distinct_multi_device_meshes", "m1", 3, "m2", 4, PairingDirectionChoose},
	}
	for _, tc := range cases {
		if got := ResolvePairingDirection(tc.localMeshID, tc.localMeshSize, tc.targetMeshID, tc.targetMeshSize); got != tc.want {
			t.Fatalf("%s: ResolvePairingDirection(%q,%d,%q,%d) = %q, want %q", tc.name, tc.localMeshID, tc.localMeshSize, tc.targetMeshID, tc.targetMeshSize, got, tc.want)
		}
	}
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

func TestParseMDNSResponsePacketForServicesRejectsRemoteDesktop(t *testing.T) {
	id := tbVal(GenerateIdentity())(t, "gen id: %v")
	pebblePkt := tbVal(BuildMDNSResponsePacketForService(LANServiceInfo{
		PeerID:       id.PeerID.String(),
		MeshID:       "8f7b38121f99",
		HostID:       "predator",
		Name:         "predator-a0c1",
		Hostname:     "predator.local",
		Service:      "pebble",
		ServiceType:  MDNSServiceType,
		PriorityTier: "primary",
		MeshPort:     43237,
		HTTPPort:     3789,
		IPs:          []net.IP{net.ParseIP("192.168.31.13")},
	}, MDNSServiceType, 120))(t, "build pebble pkt: %v")

	remotePkt := tbVal(BuildMDNSResponsePacketForService(LANServiceInfo{
		PeerID:      id.PeerID.String()[:12],
		MeshID:      "2db25013de25",
		HostID:      "predator",
		Name:        "predator",
		Hostname:    "predator",
		Service:     "pebble-remote-desktop",
		ServiceType: MDNSRemoteDesktopServiceType,
		HTTPPort:    7890,
		IPs:         []net.IP{net.ParseIP("192.168.31.13")},
	}, MDNSRemoteDesktopServiceType, 120))(t, "build remote pkt: %v")

	legacyPkt := tbVal(BuildMDNSResponsePacketForService(LANServiceInfo{
		PeerID:      id.PeerID.String()[:12],
		MeshID:      "2db25013de25",
		HostID:      "predator",
		Name:        "predator",
		Service:     "pebble-desktop",
		ServiceType: MDNSDesktopLegacyServiceType,
		HTTPPort:    7890,
		IPs:         []net.IP{net.ParseIP("192.168.31.13")},
	}, MDNSDesktopLegacyServiceType, 120))(t, "build legacy pkt: %v")

	srcIP := net.ParseIP("192.168.31.13")
	peers, ok := ParseMDNSResponsePacketForServices(pebblePkt, srcIP, MDNSServiceType)
	tbFailIf(t, !ok || len(peers) != 1, "expected 1 pebble peer, got ok=%v len=%d", ok, len(peers))
	tbFailIf(t, !IsValidPebbleMeshPeer(peers[0]), "expected valid pebble mesh peer: %+v", peers[0])

	if rp, rok := ParseMDNSResponsePacketForServices(remotePkt, srcIP, MDNSServiceType); rok || len(rp) != 0 {
		t.Fatalf("expected _pebble-remote._tcp.local. to be rejected, got ok=%v peers=%+v", rok, rp)
	}
	if lp, lok := ParseMDNSResponsePacketForServices(legacyPkt, srcIP, MDNSServiceType); lok || len(lp) != 0 {
		t.Fatalf("expected _pebble-desktop._tcp.local. to be rejected, got ok=%v peers=%+v", lok, lp)
	}
}

func TestDeduplicateLANPeersComprehensive(t *testing.T) {
	id1 := tbVal(GenerateIdentity())(t, "gen id1: %v")
	id2 := tbVal(GenerateIdentity())(t, "gen id2: %v")
	pid1 := id1.PeerID.String()
	pid2 := id2.PeerID.String()

	input := []LANDiscoveredPeer{
		// Exact canonical PeerID duplicate across two NICs + Bonjour (2) suffix.
		{
			PeerID:       strings.ToUpper(pid1),
			MeshID:       "8f7b38121f99",
			HostID:       "predator",
			Name:         "predator-a0c1 (2)",
			Hostname:     "predator.local",
			Service:      "pebble",
			ServiceType:  MDNSServiceType,
			PriorityTier: "standard",
			MeshPort:     43237,
			Addrs:        []string{"192.168.31.13:43237"},
			MeshLink:     FormatPeerLink(id1.PeerID, "192.168.31.13:43237"),
		},
		{
			PeerID:       pid1,
			MeshID:       "8f7b38121f99",
			HostID:       "predator",
			Name:         "predator-a0c1",
			Hostname:     "predator.local",
			Service:      "pebble",
			ServiceType:  MDNSServiceType,
			PriorityTier: "primary",
			MeshPort:     43237,
			Addrs:        []string{"192.168.31.113:43237"},
			MeshLink:     FormatPeerLink(id1.PeerID, "192.168.31.113:43237"),
		},
		// Short 12-hex PeerID prefix on same host (remote desktop port 7890 must NOT pollute Addrs).
		{
			PeerID:      pid1[:12],
			MeshID:      "2db25013de25",
			HostID:      "predator",
			Name:        "predator",
			Service:     "pebble-remote-desktop",
			ServiceType: MDNSRemoteDesktopServiceType,
			HTTPPort:    7890,
			Addrs:       []string{"192.168.31.13:7890"},
		},
		// Bonjour (2) collision on same host IP + port with a stale/different peer ID.
		{
			PeerID:       pid2,
			MeshID:       "8f7b38121f99",
			HostID:       "mac-mini",
			Name:         "Mac mini (2)",
			Hostname:     "Mac-mini.local",
			Service:      "pebble",
			ServiceType:  MDNSServiceType,
			PriorityTier: "standard",
			MeshPort:     4433,
			Addrs:        []string{"192.168.31.86:4433"},
			MeshLink:     FormatPeerLink(id2.PeerID, "192.168.31.86:4433"),
		},
		{
			PeerID:       pid2[:12],
			MeshID:       "8f7b38121f99",
			HostID:       "mac-mini",
			Name:         "Mac mini",
			Hostname:     "Mac-mini.local",
			Service:      "pebble",
			ServiceType:  MDNSServiceType,
			PriorityTier: "standard",
			MeshPort:     4433,
			Addrs:        []string{"192.168.31.86:4433"},
		},
	}

	deduped := DeduplicateLANPeers(input)
	tbFailIf(t, len(deduped) != 3, "expected 3 deduplicated peers (2 pebble mesh + 1 isolated remote-desktop), got %d: %+v", len(deduped), deduped)
	var predator, macMini *LANDiscoveredPeer
	for i := range deduped {
		switch deduped[i].PeerID {
		case pid1:
			predator = &deduped[i]
		case pid2:
			macMini = &deduped[i]
		}
	}
	tbFailIf(t, predator == nil, "missing predator peer in %+v", deduped)
	tbFailIf(t, predator.Name != "predator-a0c1", "expected clean name without (2), got %q", predator.Name)
	tbFailIf(t, predator.PriorityTier != "primary", "expected primary tier preserved, got %q", predator.PriorityTier)
	tbFailIf(t, len(predator.Addrs) != 2, "expected 2 merged mesh addrs (and no 7890), got %v", predator.Addrs)
	for _, a := range predator.Addrs {
		tbFailIf(t, strings.HasSuffix(a, ":7890"), "remote desktop port 7890 leaked into addrs: %v", predator.Addrs)
	}
	tbFailIf(t, macMini == nil, "missing macMini peer in %+v", deduped)
	tbFailIf(t, macMini.Name != "Mac mini", "expected clean Mac mini name, got %q", macMini.Name)
}
