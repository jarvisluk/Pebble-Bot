package mcp

import (
	"context"
	"testing"
)

func BenchmarkVisibleTools(b *testing.B) {
	srv := NewServerWithOptions(ServerOptions{
		HubURL:    "http://127.0.0.1:18888",
		SelfBotID: "bench-bot",
		Toolset:   ToolsetCore,
	})
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tools := srv.visibleTools(ctx)
		if len(tools) == 0 {
			b.Fatal("expected tools")
		}
	}
}
