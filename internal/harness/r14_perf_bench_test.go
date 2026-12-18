package harness

import (
	"encoding/json"
	"errors"
	"testing"
)

func BenchmarkR14_CodexStreamLineDecode_LegacyJSON(b *testing.B) {
	line := []byte(`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"thr_abc123","itemId":"item_42","delta":"Hello world, streaming token chunk from codex app-server"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var msg rpcMessage
		if json.Unmarshal(line, &msg) != nil {
			b.Fatal("unmarshal failed")
		}
		_, _, _, ok := decodeCodexDeltaParams(msg.Params)
		if !ok {
			b.Fatal("decode failed")
		}
	}
}

func BenchmarkR14_CodexStreamLineDecode_Fast(b *testing.B) {
	line := []byte(`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"thr_abc123","itemId":"item_42","delta":"Hello world, streaming token chunk from codex app-server"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		method, threadID, itemID, delta, ok := decodeCodexStreamLineFast(line)
		if !ok || method != "item/agentMessage/delta" || threadID != "thr_abc123" || itemID != "item_42" || delta == "" {
			b.Fatal("fast decode failed")
		}
	}
}

func TestR14_CodexStreamLineDecodeParity(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		wantOK bool
		method string
		thread string
		item   string
		delta  string
	}{
		{
			name:   "agent_delta",
			line:   `{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"thr_1","itemId":"it_1","delta":"hello\nworld"}}`,
			wantOK: true, method: "item/agentMessage/delta", thread: "thr_1", item: "it_1", delta: "hello\nworld",
		},
		{
			name:   "reasoning_summary",
			line:   `{"jsonrpc":"2.0","id":null,"method":"item/reasoning/summaryTextDelta","params":{"threadId":"thr_2","delta":"thinking..."}}`,
			wantOK: true, method: "item/reasoning/summaryTextDelta", thread: "thr_2", delta: "thinking...",
		},
		{
			name:   "server_request_falls_back",
			line:   `{"jsonrpc":"2.0","id":7,"method":"item/agentMessage/delta","params":{"threadId":"thr_1","delta":"x"}}`,
			wantOK: false,
		},
		{
			name:   "other_method_falls_back",
			line:   `{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thr_1"}}`,
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, th, it, d, ok := decodeCodexStreamLineFast([]byte(tc.line))
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want %v", ok, tc.wantOK)
			}
			if ok && (m != tc.method || th != tc.thread || it != tc.item || d != tc.delta) {
				t.Fatalf("got (%q,%q,%q,%q) want (%q,%q,%q,%q)", m, th, it, d, tc.method, tc.thread, tc.item, tc.delta)
			}
		})
	}
}

func TestR14_RedactACPLogTextParity(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"acp worker ready with 42 tools", "acp worker ready with 42 tools"},
		{"Bearer abcdef1234567890", "[REDACTED]"},
		{"Authorization: Bearer abcdef1234567890", "[REDACTED] abcdef1234567890"},
		{"api_key=supersecretvalue123, ok", "[REDACTED], ok"},
		{"token: my-secret-token", "[REDACTED]"},
		{"password = hunter2", "[REDACTED]"},
	}
	for _, tc := range cases {
		got := redactACPLogText(tc.in, 0)
		if got != tc.want {
			t.Fatalf("redactACPLogText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func BenchmarkR14_ClassifyError_Runtime(b *testing.B) {
	err := errors.New("command exited with status 1")
	stderr := "Traceback (most recent call last):\n  File \"main.py\", line 42, in run\n    raise ValueError('unexpected token in parser state')\nValueError: unexpected token in parser state\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ce := ClassifyError(err, stderr)
		if ce.Kind != ErrorKindRuntime {
			b.Fatalf("unexpected kind %v", ce.Kind)
		}
	}
}

func BenchmarkR14_ClassifyError_HTTP429(b *testing.B) {
	err := errors.New("request failed")
	stderr := `{"error":{"status_code": 429, "message": "slow down please"}}`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ce := ClassifyError(err, stderr)
		if ce.Kind != ErrorKindUsageLimit {
			b.Fatalf("unexpected kind %v", ce.Kind)
		}
	}
}

func BenchmarkR14_ClassifyError_Transient503(b *testing.B) {
	err := errors.New("upstream error")
	stderr := `HTTP/1.1 503 temporary outage`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ce := ClassifyError(err, stderr)
		if ce.Kind != ErrorKindTransient {
			b.Fatalf("unexpected kind %v", ce.Kind)
		}
	}
}

func BenchmarkR14_RedactACPLogText_Clean(b *testing.B) {
	s := "acp worker connected to session sess_12345 with 42 tools ready and 0 warnings after handshake"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := redactACPLogText(s, 400)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR14_RedactACPLogText_Secret(b *testing.B) {
	s := "request failed: Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abcdef1234567890"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := redactACPLogText(s, 400)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}
