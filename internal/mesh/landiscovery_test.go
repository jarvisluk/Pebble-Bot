package mesh

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestComputeSASCodeDeterministicAndFormatted(t *testing.T) {
	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("gen A: %v", err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("gen B: %v", err)
	}
	c1 := ComputeSASCode(idA.PeerID.String(), idB.PeerID.String(), "nonce-123")
	c2 := ComputeSASCode(strings.ToUpper(idA.PeerID.String()), idB.PeerID.String(), " nonce-123 ")
	if c1 != c2 {
		t.Fatalf("expected case/whitespace-normalized SAS match, got %q vs %q", c1, c2)
	}
	if len(c1) != 7 || c1[3] != ' ' {
		t.Fatalf("expected 'NNN NNN' format, got %q", c1)
	}
	if len(NormalizeSASCode(c1)) != 6 {
		t.Fatalf("expected 6 digits, got %q", NormalizeSASCode(c1))
	}
	c3 := ComputeSASCode(idA.PeerID.String(), idB.PeerID.String(), "nonce-456")
	if c3 == c1 {
		t.Fatalf("expected different nonces to produce different SAS codes")
	}
}

func TestInviteURIRoundTripAndMeshCompat(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("gen id: %v", err)
	}
	orig := InvitePayload{
		Version:     1,
		PeerID:      id.PeerID.String(),
		EnrollToken: "enr_abc123",
		Addrs:       []string{"192.168.1.10:4433", "10.0.0.2:4433"},
		Relay:       "https://relay.example.com",
		Tailcat:     "tc1234",
		Name:        "Mac Studio",
		MeshID:      "a1b2c3d4e5f6",
	}
	uri := FormatInviteURI(orig)
	if !strings.HasPrefix(uri, "pebble://join?") {
		t.Fatalf("unexpected invite uri %q", uri)
	}
	parsed, err := ParseInviteURI(uri)
	if err != nil {
		t.Fatalf("parse invite: %v", err)
	}
	if parsed.PeerID != orig.PeerID || parsed.EnrollToken != orig.EnrollToken || parsed.Name != orig.Name || parsed.MeshID != orig.MeshID || parsed.Relay != orig.Relay || parsed.Tailcat != orig.Tailcat {
		t.Fatalf("roundtrip mismatch: got %+v want %+v", parsed, orig)
	}
	if len(parsed.Addrs) != 2 || parsed.Addrs[0] != "192.168.1.10:4433" {
		t.Fatalf("unexpected addrs: %v", parsed.Addrs)
	}
	links := parsed.CandidateMeshLinks()
	if len(links) < 2 {
		t.Fatalf("expected candidate mesh links, got %v", links)
	}

	meshRaw := "mesh://" + id.PeerID.String() + "@192.168.1.20:4433#token=tok-xyz"
	meshParsed, err := ParseInviteURI(meshRaw)
	if err != nil {
		t.Fatalf("parse legacy mesh link: %v", err)
	}
	if meshParsed.PeerID != id.PeerID.String() || meshParsed.EnrollToken != "tok-xyz" || len(meshParsed.Addrs) != 1 || meshParsed.Addrs[0] != "192.168.1.20:4433" {
		t.Fatalf("unexpected mesh parsed: %+v", meshParsed)
	}
}

func TestMDNSBuildAndParseRoundTrip(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("gen id: %v", err)
	}
	q, err := BuildMDNSQueryPacket(MDNSServiceType)
	if err != nil {
		t.Fatalf("build query: %v", err)
	}
	if !isMDNSQueryForPebble(q) {
		t.Fatalf("expected pebble mdns query to match")
	}

	info := LANServiceInfo{
		PeerID:       id.PeerID.String(),
		MeshID:       "deadbeef1234",
		HostID:       "mac-mini",
		Name:         "Mac mini",
		PriorityTier: "primary",
		MeshPort:     4433,
		HTTPPort:     3789,
		Version:      "0.2.85",
		IPs:          []net.IP{net.ParseIP("192.168.1.50")},
	}
	resp, err := BuildMDNSResponsePacket(info, 120)
	if err != nil {
		t.Fatalf("build response: %v", err)
	}
	if isMDNSQueryForPebble(resp) {
		t.Fatalf("response packet must not match query check")
	}
	peers, ok := ParseMDNSResponsePacket(resp, nil)
	if !ok || len(peers) != 1 {
		t.Fatalf("expected 1 parsed peer, got ok=%v len=%d", ok, len(peers))
	}
	got := peers[0]
	if got.PeerID != id.PeerID.String() || got.MeshID != "deadbeef1234" || got.Name != "Mac mini" || got.PriorityTier != "primary" || got.MeshPort != 4433 || got.HTTPPort != 3789 || got.Version != "0.2.85" {
		t.Fatalf("unexpected parsed peer: %+v", got)
	}
	if len(got.Addrs) != 1 || got.Addrs[0] != "192.168.1.50:4433" {
		t.Fatalf("unexpected addrs: %v", got.Addrs)
	}

	bye, err := BuildMDNSResponsePacket(info, 0)
	if err != nil {
		t.Fatalf("build goodbye: %v", err)
	}
	if byePeers, _ := ParseMDNSResponsePacket(bye, nil); len(byePeers) != 0 {
		t.Fatalf("expected goodbye ttl=0 packet to yield 0 peers, got %+v", byePeers)
	}
}

func TestGroupLANPeersByMeshPrefersPrimary(t *testing.T) {
	groups := GroupLANPeersByMesh([]LANDiscoveredPeer{
		{PeerID: "p-lap", MeshID: "m1", Name: "MacBook", PriorityTier: "standard"},
		{PeerID: "p-mini", MeshID: "m1", Name: "Mac mini", PriorityTier: "primary"},
		{PeerID: "p-gpu", MeshID: "m2", Name: "Linux GPU", PriorityTier: "on_demand"},
	})
	if len(groups) != 2 {
		t.Fatalf("expected 2 mesh groups, got %d", len(groups))
	}
	var m1 *LANMeshGroup
	for i := range groups {
		if groups[i].MeshID == "m1" {
			m1 = &groups[i]
		}
	}
	if m1 == nil || m1.PrimaryPeer.PeerID != "p-mini" || len(m1.Peers) != 2 {
		t.Fatalf("expected m1 primary peer p-mini, got %+v", m1)
	}
}

func TestIsLANAdvertiseIPv4(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"192.168.31.6", true},
		{"10.0.0.5", true},
		{"172.16.1.2", true},
		{"172.31.255.1", true},
		{"100.103.254.44", false},
		{"198.18.0.1", false},
		{"127.0.0.1", false},
		{"169.254.1.1", false},
		{"8.8.8.8", false},
	}
	for _, tc := range cases {
		if got := IsLANAdvertiseIPv4(net.ParseIP(tc.ip)); got != tc.want {
			t.Fatalf("IsLANAdvertiseIPv4(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestMDNSQueryParseQUAndLiveBrowseRoundTrip(t *testing.T) {
	qu, err := buildMDNSQueryPacket(MDNSServiceType, true)
	if err != nil {
		t.Fatalf("build qu query: %v", err)
	}
	matched, wantsUnicast, _ := parseMDNSQueryForPebble(qu)
	if !matched || !wantsUnicast {
		t.Fatalf("expected QU query to match with wantsUnicast=true, got matched=%v unicast=%v", matched, wantsUnicast)
	}

	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("gen id: %v", err)
	}
	adv, err := StartLANDiscoveryAdvertiser(func() (LANServiceInfo, bool) {
		return LANServiceInfo{
			PeerID:       id.PeerID.String(),
			MeshID:       "roundtrip123",
			HostID:       "test-host",
			Name:         "Test Host",
			PriorityTier: "primary",
			MeshPort:     47077,
			HTTPPort:     3789,
			Version:      "0.2.94",
			IPs:          []net.IP{net.ParseIP("192.168.31.99")},
		}, true
	})
	if err != nil {
		t.Skipf("mDNS socket unavailable in test env: %v", err)
	}
	defer func() { _ = adv.Close() }()

	peers, err := BrowseLANPeers(context.Background(), 1200*time.Millisecond, "")
	if err != nil {
		t.Fatalf("browse lan peers: %v", err)
	}
	found := false
	for _, p := range peers {
		if p.PeerID == id.PeerID.String() {
			found = true
			if p.MeshPort != 47077 || p.Name != "Test Host" {
				t.Fatalf("unexpected discovered peer: %+v", p)
			}
			break
		}
	}
	if !found {
		t.Fatalf("expected BrowseLANPeers to discover live advertiser %s, got %+v", id.PeerID.String(), peers)
	}
}
