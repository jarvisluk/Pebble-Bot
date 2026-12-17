package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
)

func BenchmarkR9ServeStdioPingAndToolCall(b *testing.B) {
	srv := &Server{
		toolset: ToolsetCore,
		toolHandler: func(_ context.Context, name string, _ json.RawMessage) (string, bool) {
			return "ok:" + name, false
		},
	}
	var input bytes.Buffer
	for i := 0; i < 32; i++ {
		fmt.Fprintf(&input, `{"jsonrpc":"2.0","id":%d,"method":"ping"}`+"\n", i*2+1)
		fmt.Fprintf(&input, `{"jsonrpc":"2.0","id":"call-%d","method":"tools/call","params":{"name":"context_status","arguments":{}}}`+"\n", i*2+2)
	}
	rawIn := input.Bytes()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := srv.ServeStdio(ctx, bytes.NewReader(rawIn), io.Discard); err != nil {
			b.Fatalf("ServeStdio failed: %v", err)
		}
	}
}
