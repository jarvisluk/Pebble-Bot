package execplane

import (
	"bufio"
	"bytes"
	"fmt"
	"testing"
)

func BenchmarkMeshTurnFrameRoundTrip(b *testing.B) {
	frame := meshTurnFrame{
		Kind:        meshTurnFrameChunk,
		TaskID:      "tsk_bench_001",
		DispatchSeq: 42,
		Text:        "streaming token output chunk for benchmark verification of framing overhead",
	}
	var wire bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wire.Reset()
		fw := &meshTurnFrameWriter{w: &wire}
		for j := 0; j < 64; j++ {
			if err := fw.WriteFrame(frame); err != nil {
				b.Fatal(err)
			}
		}
		br := bufio.NewReaderSize(&wire, meshTurnIOBufSize)
		for j := 0; j < 64; j++ {
			if _, err := readMeshTurnFrame(br); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkRouterDecidePlacement(b *testing.B) {
	router := NewRouter()
	peers := make([]PeerCapability, 0, 16)
	for i := 0; i < 16; i++ {
		tier := PriorityStandard
		if i%4 == 0 {
			tier = PriorityPrimary
		} else if i%4 == 3 {
			tier = PriorityOnDemand
		}
		peers = append(peers, PeerCapability{
			PeerID:         fmt.Sprintf("peer-%02d", i),
			Name:           fmt.Sprintf("Peer %02d", i),
			IsLocal:        i == 0,
			Online:         true,
			PriorityTier:   tier,
			PriorityWeight: DefaultWeightStandard + (i%5)*10,
			ActiveTasks:    i % 3,
			RTTMs:          5 + i*2,
			HasAgent:       true,
			HasShell:       true,
			Harnesses: []HarnessCap{
				{Kind: "claude", Installed: true, AuthStatus: "ready"},
				{Kind: "codex", Installed: true, AuthStatus: "ready"},
			},
		})
	}
	req := PlacementRequest{
		TaskKind:         TaskKindCoding,
		RequestedHarness: "claude",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := router.DecidePlacement(peers, req); err != nil {
			b.Fatal(err)
		}
	}
}
