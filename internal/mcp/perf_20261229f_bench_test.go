package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func makeBenchAggregator(numServers, toolsPerServer int) *Aggregator {
	entries := make([]externalToolEntry, 0, numServers*toolsPerServer)
	routes := make(map[string]externalToolRoute, numServers*toolsPerServer)
	servers := make(map[string]HostMCPServerConfig, numServers)
	for s := 0; s < numServers; s++ {
		srvID := fmt.Sprintf("srv_%02d", s)
		servers[srvID] = HostMCPServerConfig{
			URL:        fmt.Sprintf("https://example-%02d.invalid/mcp", s),
			ServerID:   srvID,
			ServerName: srvID,
			SourceNode: "node-a",
		}
		for t := 0; t < toolsPerServer; t++ {
			toolName := fmt.Sprintf("tool_%02d", t)
			ns := formatExternalToolName(srvID, toolName)
			entries = append(entries, externalToolEntry{
				namespacedName: ns,
				serverID:       srvID,
				serverName:     srvID,
				sourceNode:     "node-a",
				identityID:     "default",
				remoteName:     toolName,
				schemaHash:     "deadbeef0102",
				def: map[string]any{
					"name":        ns,
					"description": "[node-a/srv] benchmark tool",
					"inputSchema": map[string]any{"type": "object"},
				},
			})
			routes[ns] = externalToolRoute{serverName: srvID, remoteName: toolName}
		}
	}
	return &Aggregator{
		servers: servers,
		policy:  NewDefaultAllowAggregatorPolicy(nil, []string{"blocked_srv", "danger_srv:*"}),
		timeout: defaultUpstreamTimeout,
		clients: make(map[string]upstreamMCPClient),
		routes:  routes,
		cached:  entries,
		listed:  true,
	}
}

func BenchmarkPerf20261229f_AggregatorEnsureListedCached(b *testing.B) {
	agg := makeBenchAggregator(6, 12)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := agg.ensureListed(ctx)
		if len(got) != 72 {
			b.Fatalf("unexpected len %d", len(got))
		}
	}
}

func BenchmarkPerf20261229f_AggregatorHasToolConcurrent(b *testing.B) {
	agg := makeBenchAggregator(6, 12)
	ctx := context.Background()
	target := formatExternalToolName("srv_03", "tool_07")
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if !agg.HasTool(ctx, target) {
				b.Fatalf("expected tool %q to exist", target)
			}
		}
	})
}

func BenchmarkPerf20261229f_ExtractJSONFromHTTPBodySSE(b *testing.B) {
	var buf bytes.Buffer
	for i := 0; i < 16; i++ {
		buf.WriteString("event: progress\n")
		fmt.Fprintf(&buf, "data: {\"progress\":%d,\"status\":\"working\"}\n\n", i)
	}
	buf.WriteString("event: message\n")
	buf.WriteString("data: {\"jsonrpc\":\"2.0\",\"id\":42,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}],\"isError\":false}}\n\n")
	body := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := extractJSONFromHTTPBody(body, "text/event-stream; charset=utf-8")
		if len(out) == 0 || out[0] != '{' {
			b.Fatalf("unexpected output %q", out)
		}
	}
}

func BenchmarkPerf20261229f_AllowsServerConfig(b *testing.B) {
	policy := NewDefaultAllowAggregatorPolicy(nil, []string{
		"forbidden_a",
		"forbidden_b:*",
		"forbidden_c__*",
		"ext__forbidden_d__*",
		"http:0123456789abcdef",
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !policy.AllowsServerConfig("github_work", "github", "http:fedcba9876543210") {
			b.Fatal("expected allowed")
		}
	}
}

func BenchmarkPerf20261229f_ResolveFederatedTools(b *testing.B) {
	agg := makeBenchAggregator(6, 12)
	local := agg.cached
	remote := make([]RemoteMCPToolEntry, 0, 24)
	for i := 0; i < 24; i++ {
		remote = append(remote, RemoteMCPToolEntry{
			NodeID:            "node-b",
			SourceNode:        "node-b",
			ServerID:          fmt.Sprintf("remote_%02d", i/4),
			ServerName:        fmt.Sprintf("remote_%02d", i/4),
			TargetFingerprint: fmt.Sprintf("tfp_%02d", i),
			SchemaHash:        "aabbccddeeff",
			ToolName:          fmt.Sprintf("rtool_%02d", i%4),
			Description:       "remote bench tool",
			InputSchema:       map[string]any{"type": "object"},
			Online:            true,
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		routes := resolveFederatedTools(local, remote, "node-a")
		if len(routes) != 96 {
			b.Fatalf("unexpected routes len %d", len(routes))
		}
	}
}

func BenchmarkPerf20261229f_CatalogCacheGetConcurrent(b *testing.B) {
	cc := NewCatalogCache(time.Minute)
	entries := make([]RemoteMCPToolEntry, 0, 32)
	for i := 0; i < 32; i++ {
		entries = append(entries, RemoteMCPToolEntry{
			NodeID:     "node-b",
			ServerID:   "github",
			ServerName: "github",
			ToolName:   fmt.Sprintf("tool_%02d", i),
			Online:     true,
		})
	}
	cc.Set(entries)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			got, ok := cc.Get()
			if !ok || len(got) != 32 {
				b.Fatalf("unexpected cache result ok=%v len=%d", ok, len(got))
			}
		}
	})
}

func BenchmarkPerf20261229f_CatalogCacheGetReadOnlyConcurrent(b *testing.B) {
	cc := NewCatalogCache(time.Minute)
	entries := make([]RemoteMCPToolEntry, 0, 32)
	for i := 0; i < 32; i++ {
		entries = append(entries, RemoteMCPToolEntry{
			NodeID:     "node-b",
			ServerID:   "github",
			ServerName: "github",
			ToolName:   fmt.Sprintf("tool_%02d", i),
			Online:     true,
		})
	}
	cc.Set(entries)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			got, ok := cc.getReadOnly()
			if !ok || len(got) != 32 {
				b.Fatalf("unexpected cache result ok=%v len=%d", ok, len(got))
			}
		}
	})
}

var _ = json.RawMessage(nil)
