package execplane

import (
	"testing"
)

func makeR12TestPeers() []PeerCapability {
	return []PeerCapability{
		{
			PeerID:          "peer-local",
			Name:            "Mac Mini",
			IsLocal:         true,
			Online:          true,
			PriorityTier:    PriorityStandard,
			HasAgent:        true,
			HasShell:        true,
			HasDesktop:      true,
			HasEmbedding:    true,
			ActiveTasks:     1,
			RTTMs:           0,
			EmbeddingWarm:   true,
			EmbeddingModels: []string{"nomic-embed-text"},
			Workspaces:      []WorkspaceCap{{ID: "ws-local"}},
			Harnesses:       []HarnessCap{{Kind: "claude", Installed: true, AuthStatus: "ready"}},
		},
		{
			PeerID:          "peer-gpu",
			Name:            "Predator",
			Online:          true,
			PriorityTier:    PriorityPrimary,
			HasAgent:        true,
			HasShell:        true,
			HasEmbedding:    true,
			ActiveTasks:     0,
			RTTMs:           8,
			EmbeddingWarm:   true,
			EmbeddingModels: []string{"nomic-embed-text"},
			Workspaces:      []WorkspaceCap{{ID: "ws-gpu"}},
			Harnesses:       []HarnessCap{{Kind: "claude", Installed: true, AuthStatus: "ready"}, {Kind: "codex", Installed: true, AuthStatus: "ready"}},
		},
		{
			PeerID:          "peer-hands",
			Name:            "MacBook",
			Online:          true,
			PriorityTier:    PriorityOnDemand,
			OnBattery:       true,
			HasAgent:        false,
			HasShell:        true,
			HasDesktop:      true,
			HasEmbedding:    true,
			ActiveTasks:     0,
			RTTMs:           12,
			EmbeddingModels: []string{"nomic-embed-text"},
			Workspaces:      []WorkspaceCap{{ID: "ws-mbp"}},
		},
	}
}

func BenchmarkR12_RouterDecidePlacementSamePeer(b *testing.B) {
	r := NewRouter()
	peers := makeR12TestPeers()
	req := PlacementRequest{RequestedHarness: "claude", TaskKind: TaskKindCoding}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec, err := r.DecidePlacement(peers, req)
		if err != nil || dec.BrainPeerID == "" {
			b.Fatal(err)
		}
	}
}

func BenchmarkR12_RouterDecidePlacementSplit(b *testing.B) {
	r := NewRouter()
	peers := makeR12TestPeers()
	req := PlacementRequest{
		RequestedHarness: "claude",
		TaskKind:         TaskKindCoding,
		ExplicitDeviceID: "peer-hands",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec, err := r.DecidePlacement(peers, req)
		if err != nil || dec.Mode != ModeSplitRemoteShell {
			b.Fatalf("unexpected: %+v %v", dec, err)
		}
	}
}

func BenchmarkR12_RouterSelectEmbeddingPeers(b *testing.B) {
	r := NewRouter()
	peers := makeR12TestPeers()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := r.SelectEmbeddingPeers(peers, "nomic-embed-text")
		if len(out) == 0 {
			b.Fatal("empty embedding peers")
		}
	}
}
