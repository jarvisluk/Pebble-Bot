package node

import (
	"fmt"
	"testing"
	"time"
)

func BenchmarkR8_IsValidNodeID(b *testing.B) {
	ids := []string{"mac-mini.local", "predator_01", "node-abc.123", "bad node!", ".."}
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = IsValidNodeID(ids[i%len(ids)])
	}
	_ = sink
}

func seedR8BenchRegistry(n int) *Registry {
	reg := NewRegistry(nil)
	now := time.Now()
	reg.mu.Lock()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("node-%02d", i)
		e := &nodeEntry{
			info: NodeInfo{
				ID:              id,
				Name:            "Node " + id,
				OS:              "darwin",
				Arch:            "arm64",
				Hostname:        id + ".local",
				Permissions:     []string{PermFiles, PermExec, PermDesktop, PermAgent},
				Capabilities:    []string{"files", "exec", "desktop", "agent"},
				MeshListenAddrs: []string{"/ip4/127.0.0.1/tcp/4001"},
				Workspaces: []NodeWorkspace{
					{ID: "ws-1", Name: "main", Path: "/tmp/ws-1", ProjectID: "proj-1"},
				},
			},
			connected:   true,
			activePolls: 1,
			activeTasks: map[string]struct{}{},
		}
		e.setLastSeen(now)
		reg.nodes[id] = e
	}
	reg.mu.Unlock()
	return reg
}

func BenchmarkR8_RegistryListParallel(b *testing.B) {
	reg := seedR8BenchRegistry(12)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			list := reg.List()
			if len(list) != 12 {
				b.Fatalf("len=%d", len(list))
			}
		}
	})
}

func BenchmarkR8_RegistryGetParallel(b *testing.B) {
	reg := seedR8BenchRegistry(12)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			info, ok := reg.Get("node-05")
			if !ok || info.ID != "node-05" {
				b.Fatalf("ok=%v id=%q", ok, info.ID)
			}
		}
	})
}
