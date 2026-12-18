package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func canonicalRPCIDBaseline(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (len(trimmed) == 4 && trimmed[0] == 'n' && trimmed[1] == 'u' && trimmed[2] == 'l' && trimmed[3] == 'l') {
		return "", false
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		simpleASCII := true
		for i := 1; i < len(trimmed)-1; i++ {
			b := trimmed[i]
			if b < 0x20 || b >= 0x80 || b == '"' || b == '\\' {
				simpleASCII = false
				break
			}
		}
		if simpleASCII {
			return "s:" + string(trimmed[1:len(trimmed)-1]), true
		}
	} else if isCompactJSONInt(trimmed) {
		return "r:" + string(trimmed), true
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return "s:" + s, true
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return "r:" + buf.String(), true
	}
	return "r:" + string(trimmed), true
}

func sanitizeOffloadToolNameBaseline(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "tool"
	}
	return b.String()
}

func TestR16ParityMCPHelpers(t *testing.T) {
	idCases := []string{`0`, `1`, `42`, `256`, `257`, `-1`, `"req-1"`, `null`, ``}
	for _, tc := range idCases {
		got, gotOK := canonicalRPCID(json.RawMessage(tc))
		want, wantOK := canonicalRPCIDBaseline(json.RawMessage(tc))
		if got != want || gotOK != wantOK {
			t.Fatalf("canonicalRPCID(%s) = (%q, %v), want (%q, %v)", tc, got, gotOK, want, wantOK)
		}
	}
	nameCases := []string{"", "pebble_read_file", "mcp:tool/name", "a-b_09"}
	for _, tc := range nameCases {
		if got, want := sanitizeOffloadToolName(tc), sanitizeOffloadToolNameBaseline(tc); got != want {
			t.Fatalf("sanitizeOffloadToolName(%q) = %q, want %q", tc, got, want)
		}
	}
}

func BenchmarkR16CanonicalRPCID(b *testing.B) {
	raw := json.RawMessage(`42`)
	b.Run("Baseline_StringConcat", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = canonicalRPCIDBaseline(raw)
		}
	})
	b.Run("Optimized_LookupTable", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = canonicalRPCID(raw)
		}
	})
}

func BenchmarkR16SanitizeOffloadToolName(b *testing.B) {
	name := "pebble_workspace_batch_search"
	b.Run("Baseline_Builder", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = sanitizeOffloadToolNameBaseline(name)
		}
	})
	b.Run("Optimized_ZeroAllocFastPath", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = sanitizeOffloadToolName(name)
		}
	})
}
