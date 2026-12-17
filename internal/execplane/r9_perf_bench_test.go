package execplane

import (
	"fmt"
	"testing"
)

func makeR9BenchPeers() []PeerCapability {
	peers := make([]PeerCapability, 12)
	for i := range peers {
		tier := PriorityStandard
		if i == 0 || i == 1 {
			tier = PriorityPrimary
		} else if i >= 9 {
			tier = PriorityOnDemand
		}
		peers[i] = PeerCapability{
			PeerID:       fmt.Sprintf("peer-%02d", i),
			Name:         fmt.Sprintf("Node %02d", i),
			IsLocal:      i == 0,
			Online:       i != 11,
			PriorityTier: tier,
			ActiveTasks:  i % 4,
			RTTMs:        10 + i*5,
			HasAgent:     true,
			HasShell:     true,
			HasDesktop:   i%2 == 0,
			Harnesses: []HarnessCap{
				{Kind: "claude", Installed: i%3 != 0, AuthStatus: "ready"},
				{Kind: "codex", Installed: true, AuthStatus: "ready"},
				{Kind: "opencode", Installed: true, AuthStatus: "ready"},
				{Kind: "agy", Installed: i%2 == 0, AuthStatus: "ready"},
			},
			Workspaces: []WorkspaceCap{
				{ID: fmt.Sprintf("ws-%02d", i), ProjectID: "proj-main", IsGit: true, SyncEnabled: true},
			},
			InstalledBins: []string{"git", "go", "node", "python3", "rg"},
		}
	}
	return peers
}

func BenchmarkR9DecidePlacementMultiPeer(b *testing.B) {
	router := NewRouter()
	peers := makeR9BenchPeers()
	req := PlacementRequest{
		RequestedHarness:     "claude",
		TaskKind:             TaskKindCoding,
		AllowHarnessFallback: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec, err := router.DecidePlacement(peers, req)
		if err != nil || dec.BrainPeerID == "" {
			b.Fatalf("placement failed: %v", err)
		}
	}
}

func BenchmarkR9DecidePlacementFallbackPass(b *testing.B) {
	router := NewRouter()
	peers := makeR9BenchPeers()
	req := PlacementRequest{
		RequestedHarness:     "nonexistent-harness",
		TaskKind:             TaskKindCoding,
		AllowHarnessFallback: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec, err := router.DecidePlacement(peers, req)
		if err != nil || !dec.HarnessFallback {
			b.Fatalf("fallback placement failed: %v", err)
		}
	}
}

func BenchmarkR9PeerCapabilityHasAllBins(b *testing.B) {
	peers := makeR9BenchPeers()
	p := peers[0]
	reqBins := []string{"git", "go", "rg"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !p.HasAllBins(reqBins) {
			b.Fatal("expected bins match")
		}
	}
}

func TestR9FirstReadyHarnessEquivalence(t *testing.T) {
	cases := []PeerCapability{
		{},
		{Harnesses: []HarnessCap{{Kind: "codex", Installed: true, AuthStatus: "ready"}, {Kind: "claude", Installed: true, AuthStatus: "ready"}}},
		{Harnesses: []HarnessCap{{Kind: "claude", Installed: true, AuthStatus: "ready"}, {Kind: "Claude", Installed: true, AuthStatus: "ready"}}},
		{Harnesses: []HarnessCap{{Kind: "opencode", Installed: true, AuthStatus: "expired"}, {Kind: "gemini", Installed: true, AuthStatus: "ready"}}},
	}
	for i, p := range cases {
		ready := p.ReadyHarnesses()
		got, ok := p.FirstReadyHarness()
		if len(ready) == 0 {
			if ok || got != "" {
				t.Fatalf("case %d: got=(%q,%v) want empty", i, got, ok)
			}
			continue
		}
		if !ok || got != ready[0] {
			t.Fatalf("case %d: got=(%q,%v) want=(%q,true)", i, got, ok, ready[0])
		}
	}
}
