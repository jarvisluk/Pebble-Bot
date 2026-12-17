package node

import (
	"bot-hub/internal/protocol"
	"fmt"
	"testing"
	"time"
)

func BenchmarkR10_RegistryList_16Nodes(b *testing.B) {
	reg := NewRegistry(nil)
	now := time.Now()
	reg.mu.Lock()
	for i := 0; i < 16; i++ {
		id := fmt.Sprintf("node-%02d", i)
		e := &nodeEntry{
			info: NodeInfo{
				ID:              id,
				Name:            fmt.Sprintf("Worker %d", i),
				OS:              "darwin",
				Arch:            "arm64",
				Version:         "0.2.294",
				ProtocolVersion: 4,
				PriorityTier:    "normal",
				PriorityWeight:  100,
				Permissions:     []string{"shell", "desktop"},
				Capabilities:    []string{"agent", "shell", "desktop"},
				Harnesses: []NodeHarnessInfo{
					{Kind: "claude", Label: "Claude", Installed: true},
					{Kind: "codex", Label: "Codex", Installed: true},
				},
				Workspaces: []NodeWorkspace{
					{ID: "ws-1", Name: "Pebble", Path: "/tmp/pebble"},
				},
				MeshListenAddrs: []string{"/ip4/127.0.0.1/tcp/4001"},
			},
			connected:   true,
			transport:   "ws",
			activeTasks: map[string]struct{}{"tsk_b": {}, "tsk_a": {}},
		}
		e.setLastSeen(now)
		reg.nodes[id] = e
	}
	reg.mu.Unlock()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list := reg.List()
		if len(list) != 16 {
			b.Fatalf("expected 16 nodes, got %d", len(list))
		}
	}
}

func BenchmarkR10_ApplyWSHeartbeat_NoChange(b *testing.B) {
	reg := NewRegistry(nil)
	wsc := &wsConn{}
	tr := true
	fa := false
	zero := 0
	harnesses := []NodeHarnessInfo{
		{Kind: "claude", Label: "Claude", Installed: true},
		{Kind: "codex", Label: "Codex", Installed: true},
	}
	embedModels := []string{"nomic-embed-text"}
	tier := protocol.EffectivePriorityTier("normal")
	weight := protocol.EffectivePriorityWeight(tier, 100)
	reg.mu.Lock()
	e := &nodeEntry{
		info: NodeInfo{
			ID:              "node-hb",
			PriorityTier:    tier,
			PriorityWeight:  weight,
			OnBattery:       false,
			HarnessesProbed: true,
			Harnesses:       append([]NodeHarnessInfo(nil), harnesses...),
			EmbeddingWarm:   true,
			EmbeddingModels: append([]string(nil), embedModels...),
		},
		reportedPriorityTier:   tier,
		reportedPriorityWeight: weight,
		connected:              true,
		ws:                     wsc,
	}
	e.setLastSeen(time.Now())
	reg.nodes["node-hb"] = e
	reg.mu.Unlock()

	ping := WSPingPayload{
		PriorityTier:    tier,
		PriorityWeight:  weight,
		ActiveTaskCount: &zero,
		OnBattery:       &fa,
		HarnessesProbed: &tr,
		Harnesses:       harnesses,
		EmbeddingWarm:   &tr,
		EmbeddingModels: embedModels,
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if changed := reg.applyWSHeartbeat("node-hb", wsc, ping, false); changed {
				b.Error("expected unchanged heartbeat")
			}
		}
	})
}
