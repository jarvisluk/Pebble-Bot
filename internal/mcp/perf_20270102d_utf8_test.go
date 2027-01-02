package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExtractToolErrorSummaryUTF8(t *testing.T) {
	if code, brief := extractToolErrorSummary("   \n\t "); code != "" || brief != "" {
		t.Fatalf("blank = (%q, %q), want empty", code, brief)
	}

	shortASCII := "permission denied"
	if code, brief := extractToolErrorSummary(shortASCII); code != "" || brief != shortASCII {
		t.Fatalf("short ASCII = (%q, %q), want (%q, %q)", code, brief, "", shortASCII)
	}

	longASCII := strings.Repeat("e", 240)
	if _, brief := extractToolErrorSummary(longASCII); brief != longASCII[:200] {
		t.Fatalf("long ASCII mismatch: len=%d got=%q want=%q", len(brief), brief, longASCII[:200])
	}

	// 3-byte Chinese runes crossing byte 200.
	for pad := 0; pad < 3; pad++ {
		raw := strings.Repeat("x", pad) + strings.Repeat("错", 80)
		_, brief := extractToolErrorSummary(raw)
		if !utf8.ValidString(brief) {
			t.Fatalf("chinese pad=%d: invalid UTF-8: %q", pad, brief)
		}
		if len(brief) > 200 {
			t.Fatalf("chinese pad=%d: len %d > 200", pad, len(brief))
		}
		if !strings.HasPrefix(raw, brief) {
			t.Fatalf("chinese pad=%d: brief is not a prefix", pad)
		}
	}

	// 4-byte Emoji runes crossing byte 200.
	for pad := 0; pad < 4; pad++ {
		raw := strings.Repeat("y", pad) + strings.Repeat("🔥", 60)
		_, brief := extractToolErrorSummary(raw)
		if !utf8.ValidString(brief) {
			t.Fatalf("emoji pad=%d: invalid UTF-8: %q", pad, brief)
		}
		if len(brief) > 200 {
			t.Fatalf("emoji pad=%d: len %d > 200", pad, len(brief))
		}
		if !strings.HasPrefix(raw, brief) {
			t.Fatalf("emoji pad=%d: brief is not a prefix", pad)
		}
	}

	// JSON error payload with Chinese and Emoji exceeding 200 bytes.
	msg := "调用失败:" + strings.Repeat("工具异常🚨", 30)
	payload, err := json.Marshal(map[string]string{"code": "E_TOOL", "error": msg})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	code, brief := extractToolErrorSummary(string(payload))
	if code != "E_TOOL" {
		t.Fatalf("code = %q, want E_TOOL", code)
	}
	if !utf8.ValidString(brief) {
		t.Fatalf("json brief invalid UTF-8: %q", brief)
	}
	if len(brief) > 200 {
		t.Fatalf("json brief len %d > 200", len(brief))
	}
	if !strings.HasPrefix(msg, brief) {
		t.Fatalf("json brief is not a prefix of msg")
	}
}

func BenchmarkExtractToolErrorSummary_UTF8(b *testing.B) {
	msg := "工具执行失败:" + strings.Repeat("超时错误🚀", 35)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = extractToolErrorSummary(msg)
	}
}

func BenchmarkExtractToolErrorSummary_ASCII(b *testing.B) {
	msg := strings.Repeat("tool execution failed ", 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = extractToolErrorSummary(msg)
	}
}
