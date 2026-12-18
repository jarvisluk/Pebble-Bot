package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

func BenchmarkCachePerf_VisibleToolsJSON(b *testing.B) {
	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot-1", Toolset: ToolsetFull})
	ctx := context.Background()
	_ = srv.visibleToolsJSON(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	var sink json.RawMessage
	for i := 0; i < b.N; i++ {
		sink = srv.visibleToolsJSON(ctx)
	}
	_ = sink
}

func BenchmarkCachePerf_HandleToolsList(b *testing.B) {
	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot-1", Toolset: ToolsetFull})
	ctx := context.Background()
	req := rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/list"}
	_ = srv.handle(ctx, req)
	b.ReportAllocs()
	b.ResetTimer()
	var sink rpcResponse
	for i := 0; i < b.N; i++ {
		sink = srv.handle(ctx, req)
	}
	_ = sink
}
