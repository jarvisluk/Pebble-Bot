package execplane

import "testing"

func benchCachePerfPeers() []PeerCapability {
	return []PeerCapability{
		{
			PeerID:         "local",
			Name:           "Mac Mini",
			IsLocal:        true,
			Online:         true,
			HasAgent:       true,
			HasShell:       true,
			HasDesktop:     true,
			PriorityTier:   PriorityStandard,
			PriorityWeight: 100,
			RTTMs:          0,
			ActiveTasks:    1,
			Harnesses: []HarnessCap{
				{Kind: "claude", Installed: true, AuthStatus: "ready"},
				{Kind: "codex", Installed: true, AuthStatus: "ready"},
				{Kind: "agy", Installed: true, AuthStatus: "ready"},
			},
			Workspaces: []WorkspaceCap{{ID: "ws-main", ProjectID: "pebble"}},
		},
		{
			PeerID:         "macbook-pro",
			Name:           "MacBook Pro",
			IsLocal:        false,
			Online:         true,
			HasAgent:       true,
			HasShell:       true,
			HasDesktop:     true,
			PriorityTier:   PriorityPrimary,
			PriorityWeight: 140,
			RTTMs:          8,
			ActiveTasks:    0,
			Harnesses: []HarnessCap{
				{Kind: "claude", Installed: true, AuthStatus: "ready"},
				{Kind: "codex", Installed: true, AuthStatus: "ready"},
				{Kind: "agy", Installed: true, AuthStatus: "ready"},
			},
			Workspaces: []WorkspaceCap{{ID: "ws-main", ProjectID: "pebble"}},
		},
		{
			PeerID:         "predator-linux",
			Name:           "Predator Linux",
			IsLocal:        false,
			Online:         true,
			HasAgent:       true,
			HasShell:       true,
			HasDesktop:     false,
			PriorityTier:   PriorityOnDemand,
			PriorityWeight: 120,
			RTTMs:          12,
			ActiveTasks:    0,
			Harnesses: []HarnessCap{
				{Kind: "claude", Installed: true, AuthStatus: "ready"},
				{Kind: "codex", Installed: true, AuthStatus: "ready"},
			},
			Workspaces: []WorkspaceCap{{ID: "ws-main", ProjectID: "pebble"}},
		},
		{
			PeerID:       "iphone-client",
			Name:         "iPhone",
			IsLocal:      false,
			Online:       true,
			HasAgent:     false,
			HasShell:     false,
			HasDesktop:   false,
			PriorityTier: PriorityClientOnly,
		},
	}
}

func BenchmarkCachePerf_DecidePlacementPreferredPeer(b *testing.B) {
	router := NewRouter()
	peers := benchCachePerfPeers()
	req := PlacementRequest{
		RequestedHarness: "claude",
		RequestedModel:   "claude-opus-4-6",
		PreferredPeerID:  "predator-linux",
		TaskKind:         TaskKindCoding,
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink PlacementDecision
	for i := 0; i < b.N; i++ {
		d, err := router.DecidePlacement(peers, req)
		if err != nil {
			b.Fatal(err)
		}
		sink = d
	}
	_ = sink
}

func BenchmarkCachePerf_DecidePlacementSplitPreferred(b *testing.B) {
	router := NewRouter()
	peers := benchCachePerfPeers()
	req := PlacementRequest{
		RequestedHarness: "agy",
		RequestedModel:   "gemini-4-hydrogen-medium",
		ExplicitDeviceID: "predator-linux",
		PreferredPeerID:  "macbook-pro",
		ProjectID:        "pebble",
		ProjectGitSynced: true,
		TaskKind:         TaskKindCoding,
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink PlacementDecision
	for i := 0; i < b.N; i++ {
		d, err := router.DecidePlacement(peers, req)
		if err != nil {
			b.Fatal(err)
		}
		sink = d
	}
	_ = sink
}
