package node

import (
	"fmt"
	"testing"
	"time"
)

func BenchmarkR6ResolveConnectedByName(b *testing.B) {
	reg := NewRegistry(nil)
	now := time.Now()
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("node_%02d", i)
		reg.nodes[id] = &nodeEntry{
			info: NodeInfo{
				ID:           id,
				Name:         fmt.Sprintf("Workstation %02d", i),
				Capabilities: []string{"agent", "desktop", "browser", "terminal", "files"},
				Harnesses:    []NodeHarnessInfo{{Kind: "claude", Installed: true}, {Kind: "codex", Installed: true}},
				Workspaces:   []NodeWorkspace{{ID: "ws1", Path: "/Users/dev/project-a"}, {ID: "ws2", Path: "/Users/dev/project-b"}},
			},
			connected: true,
			lastSeen:  now,
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		info, ok := reg.ResolveConnected("Workstation 24")
		if !ok || info.ID != "node_24" {
			b.Fatalf("unexpected result: ok=%v info=%+v", ok, info)
		}
	}
}

func BenchmarkR6TouchWSNodeParallel(b *testing.B) {
	reg := NewRegistry(nil)
	wsc := &wsConn{}
	reg.nodes["node_stream"] = &nodeEntry{
		info:      NodeInfo{ID: "node_stream", Name: "Stream"},
		connected: true,
		lastSeen:  time.Now(),
		ws:        wsc,
	}
	b.ResetTimer()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			reg.touchWSNode("node_stream", wsc)
		}
	})
}

func BenchmarkR6EncodeAndMarshalWSFrame(b *testing.B) {
	payload := map[string]any{
		"taskId": "task_12345678",
		"event": map[string]any{
			"type":  "chunk",
			"chunk": "Streaming token output from remote agent over WebSocket frame with moderate payload length.",
			"seq":   42,
		},
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		raw, err := marshalWSFrame("agent_event", payload)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}
