package node

import (
	"bot-hub/internal/protocol"
	"fmt"
	"testing"
	"time"
)

func newBenchRegistry16Nodes() *Registry {
	reg := NewRegistry(nil)
	now := time.Now()
	reg.mu.Lock()
	for i := range 16 {
		id := fmt.Sprintf("node-%02d", i)
		osName := "linux"
		if i == 15 {
			osName = "darwin"
		}
		e := &nodeEntry{
			info: NodeInfo{
				ID:              id,
				Name:            fmt.Sprintf("Worker %d", i),
				OS:              osName,
				Arch:            "arm64",
				Version:         "0.3.143",
				ProtocolVersion: 4,
				PriorityTier:    "normal",
				PriorityWeight:  100,
				Permissions:     []string{"shell", "desktop"},
				Capabilities:    []string{"agent", "shell", protocol.CapNodeDesktopV2Video},
				Harnesses: []NodeHarnessInfo{
					{Kind: "claude", Label: "Claude", Installed: true},
					{Kind: "codex", Label: "Codex", Installed: true},
				},
				Workspaces: []NodeWorkspace{
					{ID: "ws-1", Name: "Pebble", Path: "/tmp/pebble"},
				},
			},
			connected:   true,
			transport:   "ws",
			activeTasks: map[string]struct{}{"tsk_a": {}},
		}
		e.setLastSeen(now)
		reg.nodes[id] = e
	}
	reg.mu.Unlock()
	return reg
}

func BenchmarkPerf20261229bHevcNodeScan_List(b *testing.B) {
	reg := newBenchRegistry16Nodes()
	b.ReportAllocs()
	for b.Loop() {
		found := false
		for _, n := range reg.List() {
			if n.Connected && n.OS == "darwin" && n.HasCapability(protocol.CapNodeDesktopV2Video) {
				found = true
				break
			}
		}
		if !found {
			b.Fatal("expected darwin HEVC node")
		}
	}
}

func BenchmarkPerf20261229bHevcNodeScan_HasConnected(b *testing.B) {
	reg := newBenchRegistry16Nodes()
	b.ReportAllocs()
	for b.Loop() {
		if !reg.HasConnectedOSWithCapability("darwin", protocol.CapNodeDesktopV2Video) {
			b.Fatal("expected darwin HEVC node")
		}
	}
}
