package hub

import (
	"bot-hub/internal/execplane"
	"strings"
	"testing"
)

func TestClusterContextMultiNodeAndFilters(t *testing.T) {
	t.Parallel()
	peers := []execplane.PeerCapability{
		{
			PeerID:         "predator-1",
			Name:           "Predator",
			Online:         true,
			OS:             "linux",
			Arch:           "amd64",
			CPUCores:       24,
			MemoryGB:       64,
			HasDiscreteGPU: true,
			GPUName:        "RTX 4090",
			GPUMemoryGB:    24,
			SlotCap:        3,
			ActiveTasks:    2,
			Load1m:         1.44,
		},
		{
			PeerID:      "mini-1",
			Name:        "Mac Mini",
			Online:      true,
			OS:          "darwin",
			Arch:        "arm64",
			CPUCores:    10,
			MemoryGB:    24,
			OnBattery:   true,
			SlotCap:     2,
			ActiveTasks: 0,
			Load1m:      0.32,
		},
		{
			PeerID:      "local",
			Name:        "MacBook Pro",
			IsLocal:     true,
			Online:      true,
			OS:          "darwin",
			Arch:        "arm64",
			CPUCores:    14,
			MemoryGB:    48,
			SlotCap:     2,
			ActiveTasks: 1,
			Load1m:      2.05,
		},
		{
			PeerID: "offline-1",
			Name:   "Offline Node",
			Online: false,
			OS:     "linux",
			Arch:   "amd64",
		},
		{
			PeerID:       "iphone-1",
			Name:         "iPhone",
			Online:       true,
			PriorityTier: execplane.PriorityClientOnly,
			OS:           "ios",
			Arch:         "arm64",
		},
	}

	reserved := func(p execplane.PeerCapability) int {
		if p.PeerID == "predator-1" {
			return 1
		}
		return 0
	}

	got := FormatClusterNodesContext(peers, reserved)
	wantLines := []string{
		"## Cluster Nodes",
		"- MacBook Pro (local, darwin/arm64, 14c/48GB): 1/2 tasks, load 2.0",
		"- Mac Mini (mini-1, darwin/arm64, 10c/24GB, battery): 0/2 tasks, load 0.3",
		"- Predator (predator-1, linux/amd64, 24c/64GB, RTX 4090 24GB): 3/3 tasks [FULL], load 1.4",
	}
	want := strings.Join(wantLines, "\n")
	if got != want {
		t.Fatalf("FormatClusterNodesContext mismatch:\ngot:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestClusterContextEmptyAndOptionalOmission(t *testing.T) {
	t.Parallel()
	if got := FormatClusterNodesContext(nil, nil); got != "" {
		t.Fatalf("expected empty string for nil peers, got %q", got)
	}
	onlyExcluded := []execplane.PeerCapability{
		{PeerID: "off", Online: false},
		{PeerID: "cli", Online: true, PriorityTier: execplane.PriorityClientOnly},
	}
	if got := FormatClusterNodesContext(onlyExcluded, nil); got != "" {
		t.Fatalf("expected empty string when all peers excluded, got %q", got)
	}

	sparse := []execplane.PeerCapability{
		{
			PeerID:      "node-a",
			Online:      true,
			ActiveTasks: -2,
			Load1m:      0,
		},
	}
	got := FormatClusterNodesContext(sparse, nil)
	want := "## Cluster Nodes\n- node-a (node-a): 0/2 tasks"
	if got != want {
		t.Fatalf("sparse node mismatch:\ngot:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestBuildBotClusterContextObservabilityMetrics(t *testing.T) {
	before := ClusterContextStats()
	if got := (*Hub)(nil).BuildBotClusterContext(nil); got != "" {
		t.Fatalf("expected empty string for nil hub, got %q", got)
	}
	after := ClusterContextStats()
	if after.Calls != before.Calls {
		t.Fatalf("nil hub should not increment ClusterContextStats.Calls: before=%d after=%d", before.Calls, after.Calls)
	}
}

func BenchmarkFormatClusterNodesContext(b *testing.B) {
	peers := []execplane.PeerCapability{
		{
			PeerID:         "predator-1",
			Name:           "Predator",
			Online:         true,
			OS:             "linux",
			Arch:           "amd64",
			CPUCores:       24,
			MemoryGB:       64,
			HasDiscreteGPU: true,
			GPUName:        "RTX 4090",
			GPUMemoryGB:    24,
			SlotCap:        3,
			ActiveTasks:    2,
			Load1m:         1.44,
		},
		{
			PeerID:      "mini-1",
			Name:        "Mac Mini",
			Online:      true,
			OS:          "darwin",
			Arch:        "arm64",
			CPUCores:    10,
			MemoryGB:    24,
			OnBattery:   true,
			SlotCap:     2,
			ActiveTasks: 0,
			Load1m:      0.32,
		},
		{
			PeerID:      "local",
			Name:        "MacBook Pro",
			IsLocal:     true,
			Online:      true,
			OS:          "darwin",
			Arch:        "arm64",
			CPUCores:    14,
			MemoryGB:    48,
			SlotCap:     2,
			ActiveTasks: 1,
			Load1m:      2.05,
		},
	}
	reserved := func(p execplane.PeerCapability) int {
		if p.PeerID == "predator-1" {
			return 1
		}
		return 0
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := FormatClusterNodesContext(peers, reserved); out == "" {
			b.Fatal("unexpected empty cluster context")
		}
	}
}
