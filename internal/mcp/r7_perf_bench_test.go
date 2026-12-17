package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

func BenchmarkR7HandleToolsListCore(b *testing.B) {
	srv := NewServerWithOptions(ServerOptions{
		HubURL:    "http://127.0.0.1:18888",
		SelfBotID: "bench-bot",
		Toolset:   ToolsetCore,
	})
	ctx := context.Background()
	req := rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/list"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp := srv.handle(ctx, req)
		raw, err := json.Marshal(resp)
		if err != nil || len(raw) == 0 {
			b.Fatalf("marshal failed: %v", err)
		}
	}
}

func BenchmarkR7HandleToolsListFull(b *testing.B) {
	b.Setenv("PEBBLE_TASK_ID", "bench-task")
	srv := NewServerWithOptions(ServerOptions{
		HubURL:    "http://127.0.0.1:18888",
		SelfBotID: "bench-bot",
		Toolset:   ToolsetFull,
	})
	ctx := context.Background()
	req := rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`42`), Method: "tools/list"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp := srv.handle(ctx, req)
		raw, err := json.Marshal(resp)
		if err != nil || len(raw) == 0 {
			b.Fatalf("marshal failed: %v", err)
		}
	}
}

func BenchmarkR7CanonicalRPCIDInt(b *testing.B) {
	raw := json.RawMessage(`123456`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k, ok := canonicalRPCID(raw)
		if !ok || k == "" {
			b.Fatal("expected valid id")
		}
	}
}

func BenchmarkR7CanonicalRPCIDString(b *testing.B) {
	raw := json.RawMessage(`"req-tool-call-00987"`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k, ok := canonicalRPCID(raw)
		if !ok || k == "" {
			b.Fatal("expected valid id")
		}
	}
}

func TestR7CanonicalRPCIDEquivalence(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{``, "", false},
		{`   `, "", false},
		{`null`, "", false},
		{` null `, "", false},
		{`0`, "r:0", true},
		{`-0`, "r:-0", true},
		{`123456`, "r:123456", true},
		{`-42`, "r:-42", true},
		{` 99 `, "r:99", true},
		{`"req-1"`, "s:req-1", true},
		{`""`, "s:", true},
		{`"escaped\"quote"`, `s:escaped"quote`, true},
		{`"unicode-日本語"`, "s:unicode-日本語", true},
		{`[ 1, 2 ]`, "r:[1,2]", true},
		{`{"a": 1}`, `r:{"a":1}`, true},
	}
	for _, tc := range cases {
		got, ok := canonicalRPCID(json.RawMessage(tc.raw))
		if ok != tc.ok || got != tc.want {
			t.Errorf("canonicalRPCID(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestR7VisibleToolsJSONMatchesVisibleTools(t *testing.T) {
	ctx := context.Background()
	for _, ts := range []string{ToolsetCore, ToolsetVault} {
		srv := NewServerWithOptions(ServerOptions{
			HubURL:    "http://127.0.0.1:18888",
			SelfBotID: "test-bot",
			Toolset:   ts,
		})
		wantBytes, err := json.Marshal(map[string]any{"tools": srv.visibleTools(ctx)})
		if err != nil {
			t.Fatalf("marshal visibleTools(%s): %v", ts, err)
		}
		gotBytes := []byte(srv.visibleToolsJSON(ctx))
		if string(gotBytes) != string(wantBytes) {
			t.Fatalf("visibleToolsJSON(%s) mismatch: got len %d, want len %d", ts, len(gotBytes), len(wantBytes))
		}
	}
}
