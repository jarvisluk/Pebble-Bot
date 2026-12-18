package mcp

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func BenchmarkR11VisibleToolsJSON_Parallel(b *testing.B) {
	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot-1", Toolset: ToolsetCore})
	ctx := context.Background()
	_ = srv.visibleToolsJSON(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			raw := srv.visibleToolsJSON(ctx)
			if len(raw) == 0 {
				b.Fatal("empty tools json")
			}
		}
	})
}

func BenchmarkR11IsComputerUseTool(b *testing.B) {
	names := []string{"send_message", "node_exec", "task_spawn", "request_secret", "recall_memory"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = isComputerUseTool(names[i%len(names)])
	}
}

func BenchmarkR11ServeStdio_PingAndToolsList(b *testing.B) {
	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot-1", Toolset: ToolsetCore})
	ctx := context.Background()
	_ = srv.visibleToolsJSON(ctx)

	var inBuilder strings.Builder
	for i := 0; i < 20; i++ {
		inBuilder.WriteString(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n")
		inBuilder.WriteString(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	}
	payload := inBuilder.String()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := srv.ServeStdio(ctx, bytes.NewBufferString(payload), io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}
