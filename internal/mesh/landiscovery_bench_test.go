package mesh

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"testing"
)

func buildBenchNoiseMDNSPacket(serviceType, instance string, port uint16, ip net.IP) []byte {
	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[2:4], 0x8400) // response
	binary.BigEndian.PutUint16(hdr[6:8], 4)      // 4 answers
	buf.Write(hdr[:])

	instName := instance + "." + serviceType
	hostTarget := instance + ".local."

	var ptrRData bytes.Buffer
	_ = encodeDNSName(&ptrRData, instName)
	_ = writeDNSRR(&buf, serviceType, dnsTypePTR, dnsClassIN, 120, ptrRData.Bytes())

	var srvRData bytes.Buffer
	var srvHdr [6]byte
	binary.BigEndian.PutUint16(srvHdr[4:6], port)
	srvRData.Write(srvHdr[:])
	_ = encodeDNSName(&srvRData, hostTarget)
	_ = writeDNSRR(&buf, instName, dnsTypeSRV, dnsClassIN|0x8000, 120, srvRData.Bytes())

	txtRData := encodeMDNSTXT(map[string]string{
		"model":    "AppleTV14,1",
		"features": "0x5A7FFFF7,0x1E",
		"flags":    "0x244",
		"deviceid": "AA:BB:CC:DD:EE:FF",
		"pk":       "0123456789abcdef0123456789abcdef",
		"srcvers":  "775.3.1",
	})
	_ = writeDNSRR(&buf, instName, dnsTypeTXT, dnsClassIN|0x8000, 120, txtRData)
	_ = writeDNSRR(&buf, hostTarget, dnsTypeA, dnsClassIN|0x8000, 120, ip.To4())
	return buf.Bytes()
}

type benchFixtures struct {
	pebbleInfo       LANServiceInfo
	pebblePkt        []byte
	remoteDesktopPkt []byte
	noisePkts        [][]byte
	mixed100         [][]byte
	stream1000       [][]byte
	groupPeers       []LANDiscoveredPeer
	srcIP            net.IP
}

func makeBenchFixtures(b *testing.B) benchFixtures {
	b.Helper()
	id1, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}
	id2, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}
	id3, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}

	pebbleInfo := LANServiceInfo{
		PeerID:       id1.PeerID.String(),
		MeshID:       "8f7b38121f99",
		HostID:       "predator",
		Name:         "predator-a0c1",
		Hostname:     "predator.local",
		OS:           "linux",
		Arch:         "amd64",
		Service:      "pebble",
		ServiceType:  MDNSServiceType,
		PriorityTier: "primary",
		MeshPort:     43237,
		HTTPPort:     3789,
		MeshPeers:    3,
		Version:      "0.2.253",
		IPs:          []net.IP{net.ParseIP("192.168.31.13"), net.ParseIP("192.168.31.113")},
	}
	pebblePkt, err := BuildMDNSResponsePacketForService(pebbleInfo, MDNSServiceType, 120)
	if err != nil {
		b.Fatal(err)
	}

	pebbleInfo2 := LANServiceInfo{
		PeerID:       id2.PeerID.String(),
		MeshID:       "8f7b38121f99",
		HostID:       "mac-mini",
		Name:         "Mac mini (2)",
		Hostname:     "Mac-mini.local",
		OS:           "darwin",
		Arch:         "arm64",
		Service:      "pebble",
		ServiceType:  MDNSServiceType,
		PriorityTier: "standard",
		MeshPort:     4433,
		HTTPPort:     3789,
		Version:      "0.2.253",
		IPs:          []net.IP{net.ParseIP("192.168.31.86")},
	}
	pebblePkt2, err := BuildMDNSResponsePacketForService(pebbleInfo2, MDNSServiceType, 120)
	if err != nil {
		b.Fatal(err)
	}

	remoteInfo := LANServiceInfo{
		PeerID:      id1.PeerID.String()[:12],
		MeshID:      "2db25013de25",
		HostID:      "predator",
		Name:        "predator",
		Hostname:    "predator",
		OS:          "linux",
		Arch:        "amd64",
		Service:     "pebble-remote-desktop",
		ServiceType: MDNSRemoteDesktopServiceType,
		HTTPPort:    7890,
		Version:     "0.1.0",
		IPs:         []net.IP{net.ParseIP("192.168.31.13")},
	}
	remoteDesktopPkt, err := BuildMDNSResponsePacketForService(remoteInfo, MDNSRemoteDesktopServiceType, 120)
	if err != nil {
		b.Fatal(err)
	}

	noiseSpecs := []struct {
		svc  string
		inst string
		port uint16
		ip   string
	}{
		{"_airplay._tcp.local.", "LivingRoomTV", 7000, "192.168.31.40"},
		{"_raop._tcp.local.", "AABBCCDDEEFF@HomePod", 7000, "192.168.31.41"},
		{"_hap._tcp.local.", "HueBridge", 80, "192.168.31.42"},
		{"_companion-link._tcp.local.", "MacBookPro", 49152, "192.168.31.43"},
		{"_googlecast._tcp.local.", "NestHub-1234", 8009, "192.168.31.44"},
		{"_ipp._tcp.local.", "BrotherPrinter", 631, "192.168.31.45"},
		{"_smb._tcp.local.", "SynologyNAS", 445, "192.168.31.46"},
		{"_ssh._tcp.local.", "UbuntuServer", 22, "192.168.31.47"},
	}
	noisePkts := make([][]byte, 0, len(noiseSpecs))
	for _, s := range noiseSpecs {
		noisePkts = append(noisePkts, buildBenchNoiseMDNSPacket(s.svc, s.inst, s.port, net.ParseIP(s.ip)))
	}

	mixed100 := make([][]byte, 100)
	for i := 0; i < 100; i++ {
		switch {
		case i%10 == 0:
			mixed100[i] = pebblePkt
		case i%10 == 5:
			mixed100[i] = remoteDesktopPkt
		default:
			mixed100[i] = noisePkts[i%len(noisePkts)]
		}
	}

	stream1000 := make([][]byte, 1000)
	for i := 0; i < 1000; i++ {
		switch {
		case i%20 == 0:
			stream1000[i] = pebblePkt
		case i%20 == 10:
			stream1000[i] = pebblePkt2
		case i%10 == 3:
			stream1000[i] = remoteDesktopPkt
		default:
			stream1000[i] = noisePkts[i%len(noisePkts)]
		}
	}

	groupPeers := make([]LANDiscoveredPeer, 0, 32)
	ids := []PeerID{id1.PeerID, id2.PeerID, id3.PeerID}
	for i := 0; i < 32; i++ {
		pid := ids[i%len(ids)]
		meshID := "8f7b38121f99"
		if i%3 == 2 {
			meshID = "aabbccddeeff"
		}
		name := fmt.Sprintf("host-%d", i%4)
		if i%2 == 1 {
			name = fmt.Sprintf("host-%d (2)", i%4)
		}
		tier := "standard"
		if i%4 == 0 {
			tier = "primary"
		}
		addr := fmt.Sprintf("192.168.31.%d:43237", 10+(i%6))
		groupPeers = append(groupPeers, LANDiscoveredPeer{
			PeerID:       pid.String(),
			MeshID:       meshID,
			HostID:       fmt.Sprintf("host-%d", i%4),
			Name:         name,
			Hostname:     fmt.Sprintf("host-%d.local", i%4),
			Service:      "pebble",
			ServiceType:  MDNSServiceType,
			PriorityTier: tier,
			MeshPort:     43237,
			HTTPPort:     3789,
			Addrs:        []string{addr},
			MeshLink:     FormatPeerLink(pid, addr),
		})
	}

	return benchFixtures{
		pebbleInfo:       pebbleInfo,
		pebblePkt:        pebblePkt,
		remoteDesktopPkt: remoteDesktopPkt,
		noisePkts:        noisePkts,
		mixed100:         mixed100,
		stream1000:       stream1000,
		groupPeers:       groupPeers,
		srcIP:            net.ParseIP("192.168.31.13"),
	}
}

func BenchmarkParseMDNSResponsePacket_Pebble(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		peers, ok := ParseMDNSResponsePacket(f.pebblePkt, f.srcIP)
		if !ok || len(peers) == 0 {
			b.Fatal("expected pebble peer")
		}
	}
}

func BenchmarkParseMDNSResponsePacket_RemoteDesktop(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = ParseMDNSResponsePacket(f.remoteDesktopPkt, f.srcIP)
	}
}

func BenchmarkParseMDNSResponsePacket_NoiseMDNS(b *testing.B) {
	f := makeBenchFixtures(b)
	n := len(f.noisePkts)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if peers, ok := ParseMDNSResponsePacket(f.noisePkts[i%n], f.srcIP); ok || len(peers) != 0 {
			b.Fatal("unexpected noise match")
		}
	}
}

func BenchmarkParseMDNSResponsePacket_Mixed100(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, pkt := range f.mixed100 {
			_, _ = ParseMDNSResponsePacket(pkt, f.srcIP)
		}
	}
}

func BenchmarkParseMDNSResponsePacketForServices_PebbleOnly_Mixed100(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, pkt := range f.mixed100 {
			_, _ = ParseMDNSResponsePacketForServices(pkt, f.srcIP, MDNSServiceType)
		}
	}
}

func BenchmarkParseMDNSResponsePacketForServices_RemoteDesktopReject(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if peers, ok := ParseMDNSResponsePacketForServices(f.remoteDesktopPkt, f.srcIP, MDNSServiceType); ok || len(peers) != 0 {
			b.Fatal("expected remote desktop packet to be rejected")
		}
	}
}

func BenchmarkBuildMDNSResponsePacketForService(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkt, err := BuildMDNSResponsePacketForService(f.pebbleInfo, MDNSServiceType, 120)
		if err != nil || len(pkt) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkGroupLANPeersByMesh(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		groups := GroupLANPeersByMesh(f.groupPeers)
		if len(groups) == 0 {
			b.Fatal("expected groups")
		}
	}
}

func BenchmarkLANIngestDedupGroupPipeline_1000(b *testing.B) {
	f := makeBenchFixtures(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		found := make(map[string]LANDiscoveredPeer, 8)
		for _, pkt := range f.stream1000 {
			peers, ok := ParseMDNSResponsePacketForServices(pkt, f.srcIP, MDNSServiceType)
			if !ok {
				continue
			}
			for _, p := range peers {
				if !IsValidPebbleMeshPeer(p) {
					continue
				}
				key := asciiLowerIfNeeded(strings.TrimSpace(p.PeerID))
				if key == "" {
					continue
				}
				if prev, exists := found[key]; exists {
					mergeDiscoveredPeersInPlace(&prev, &p)
					found[key] = prev
				} else {
					found[key] = p
				}
			}
		}
		out := make([]LANDiscoveredPeer, 0, len(found))
		for _, p := range found {
			out = append(out, p)
		}
		groups := GroupLANPeersByMesh(out)
		if len(groups) == 0 {
			b.Fatal("expected groups")
		}
	}
}
