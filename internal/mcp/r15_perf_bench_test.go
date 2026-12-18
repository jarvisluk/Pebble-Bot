package mcp

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestR15FastRPCCodecEquivalence(t *testing.T) {
	frames := []string{
		`{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"pebble perf","limit":10}}}`,
		`{"jsonrpc":"2.0","id":"req-99","method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":7,"method":"ping"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":42}}`,
		`{"jsonrpc":"2.0","id":"esc\"id","method":"tools/call","params":{"name":"send_message","arguments":{"text":"line1\nline2"}}}`,
	}
	for _, raw := range frames {
		var want rpcRequest
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("baseline unmarshal %s: %v", raw, err)
		}
		got, err := unmarshalRPCRequest([]byte(raw))
		if err != nil {
			t.Fatalf("fast unmarshal %s: %v", raw, err)
		}
		if got.JSONRPC != want.JSONRPC || got.Method != want.Method || string(got.ID) != string(want.ID) || string(got.Params) != string(want.Params) {
			t.Fatalf("mismatch for %s:\ngot:  %+v\nwant: %+v", raw, got, want)
		}
	}

	// Verify malformed JSON still returns an error.
	if _, err := unmarshalRPCRequest([]byte(`{"jsonrpc":"2.0","id":1,`)); err == nil {
		t.Fatal("expected error for malformed JSON-RPC frame")
	}

	// Verify tool call params equivalence.
	paramsCases := []string{
		`{"name":"recall_memory","arguments":{"query":"hello","limit":5}}`,
		`{"arguments":{"a":1},"name":"send_message"}`,
		`{"name":"node_exec","arguments":{"command":"echo \"hi\""}}`,
	}
	for _, raw := range paramsCases {
		var want mcpToolCallParams
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("baseline params %s: %v", raw, err)
		}
		got, err := unmarshalToolCallParams([]byte(raw))
		if err != nil {
			t.Fatalf("fast params %s: %v", raw, err)
		}
		if got.Name != want.Name || string(got.Arguments) != string(want.Arguments) {
			t.Fatalf("params mismatch for %s: got=%+v want=%+v", raw, got, want)
		}
	}

	// Verify response encoding byte-for-byte equivalence with json.NewEncoder.
	resps := []rpcResponse{
		{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`42`),
			Result:  mcpToolCallResult{Content: [1]mcpTextContent{{Type: "text", Text: "hello <world> & \"friends\"\nline2\t\u2028ok"}}, IsError: false},
		},
		{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`"err-1"`),
			Result:  mcpToolCallResult{Content: [1]mcpTextContent{{Type: "text", Text: "boom"}}, IsError: true},
		},
		{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`1`),
			Result:  mcpInitializeResult{ProtocolVersion: "2024-11-05", Capabilities: mcpCapabilities{}, ServerInfo: mcpServerInfo{Name: "pebble-mcp", Version: "1.2.3"}},
		},
		{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`9`),
			Error:   &rpcError{Code: -32601, Message: `method "foo" not found`},
		},
	}
	for i, r := range resps {
		var wantBuf, gotBuf bytes.Buffer
		if err := json.NewEncoder(&wantBuf).Encode(r); err != nil {
			t.Fatalf("baseline encode %d: %v", i, err)
		}
		if err := encodeRPCResponseToBuf(&gotBuf, r); err != nil {
			t.Fatalf("fast encode %d: %v", i, err)
		}
		if !bytes.Equal(gotBuf.Bytes(), wantBuf.Bytes()) {
			t.Fatalf("resp %d mismatch:\ngot:  %s\nwant: %s", i, gotBuf.String(), wantBuf.String())
		}
	}
}

func BenchmarkR15_UnmarshalRPCRequest_Before(b *testing.B) {
	raw := []byte(`{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"pebble performance optimization","limit":10}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var req rpcRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			b.Fatal(err)
		}
		var params mcpToolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UnmarshalRPCRequest_After(b *testing.B) {
	raw := []byte(`{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"pebble performance optimization","limit":10}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, err := unmarshalRPCRequest(raw)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := unmarshalToolCallParams(req.Params); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_EncodeToolCallResp_Before(b *testing.B) {
	resp := rpcResponse{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`42`),
		Result:  mcpToolCallResult{Content: [1]mcpTextContent{{Type: "text", Text: "Recalled 5 memory entries matching query 'pebble performance optimization':\n- entry 1\n- entry 2\n- entry 3"}}, IsError: false},
	}
	var buf bytes.Buffer
	buf.Grow(512)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		if err := json.NewEncoder(&buf).Encode(resp); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_EncodeToolCallResp_After(b *testing.B) {
	resp := rpcResponse{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`42`),
		Result:  mcpToolCallResult{Content: [1]mcpTextContent{{Type: "text", Text: "Recalled 5 memory entries matching query 'pebble performance optimization':\n- entry 1\n- entry 2\n- entry 3"}}, IsError: false},
	}
	var buf bytes.Buffer
	buf.Grow(512)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		if err := encodeRPCResponseToBuf(&buf, resp); err != nil {
			b.Fatal(err)
		}
	}
}
