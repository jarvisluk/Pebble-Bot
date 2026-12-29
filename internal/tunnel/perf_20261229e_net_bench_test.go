package tunnel

import (
	"testing"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/pathmgr"
)

func BenchmarkPerf20261229e_BuildMultiProtocolCandidates(b *testing.B) {
	parsed := mesh.ParsedMeshEndpoints{
		PrimaryAddr: "192.168.1.10:4433",
		ExtraAddrs:  []string{"10.0.0.2:4433", "[fe80::1]:4433"},
		TailcatAddr: "tc-node-1.example",
		Relay:       "https://relay.example/mesh",
		Endpoints: []mesh.EndpointRecord{
			{Proto: "quic", Addr: "192.168.1.10:4433", Priority: 10},
			{Proto: "tcp", Addr: "peer.example:443", Priority: 20, SNI: "peer.example", ALPN: "pebble-mesh"},
			{Proto: "wss", Addr: "peer.example:443", Priority: 30, Path: "/mesh/ws"},
			{Proto: "h2", Addr: "peer.example:443", Priority: 40, Path: "/mesh/h2"},
			{Proto: "poll", Addr: "peer.example:443", Priority: 50, Path: "/mesh/poll"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var n int
	for i := 0; i < b.N; i++ {
		cands := BuildMultiProtocolCandidates(parsed, pathmgr.LaneBulk)
		n = len(cands)
	}
	if n == 0 {
		b.Fatal("expected candidates")
	}
}
