package harness

import (
	"encoding/json"
	"testing"
)

func TestR18DecodeFastJSONStringUnicode(t *testing.T) {
	cases := []string{
		`"if a \u003c b \u0026\u0026 c \u003e d"`,
		`"hello \u4e16\u754c \n\t \"quoted\""`,
		`"rocket \uD83D\uDE80 done"`,
		`"lone surrogate \uD800 end"`,
		`"plain ascii text"`,
	}
	for _, raw := range cases {
		var want string
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("json.Unmarshal(%s): %v", raw, err)
		}
		got, next, ok := decodeFastJSONString([]byte(raw), 0)
		if !ok || next != len(raw) || got != want {
			t.Fatalf("decodeFastJSONString(%s) = (%q, %d, %v), want (%q, %d, true)", raw, got, next, ok, want, len(raw))
		}
	}
}

func BenchmarkR18DecodeClaudeStreamDeltaUnicodeEscape(b *testing.B) {
	line := []byte(`{"type":"stream_event","session_id":"sess-42","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"if err != nil \u0026\u0026 x \u003c 10 \u003e 0 \uD83D\uDE80"}}}`)

	b.Run("Baseline_JSONUnmarshalFallback", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var fast claudeStreamDeltaFast
			if err := json.Unmarshal(line, &fast); err != nil || fast.Event.Delta.Text == "" {
				b.Fatalf("unexpected fallback err=%v", err)
			}
		}
	})
	b.Run("Optimized_FastUnicodeScanner", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			fast, ok := decodeClaudeStreamDeltaFast(line)
			if !ok || fast.Event.Delta.Text == "" {
				b.Fatalf("expected fast path hit, got ok=%v", ok)
			}
		}
	})
}
