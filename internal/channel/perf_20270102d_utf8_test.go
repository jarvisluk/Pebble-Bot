package channel

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCompactStandbySyncErrUTF8(t *testing.T) {
	if got := compactStandbySyncErr(nil); got != "" {
		t.Fatalf("nil err = %q, want empty", got)
	}
	if got := compactStandbySyncErr(errors.New("   \t\n  ")); got != "" {
		t.Fatalf("blank err = %q, want empty", got)
	}

	shortASCII := "dial tcp 127.0.0.1:443: connection refused"
	if got := compactStandbySyncErr(errors.New(shortASCII)); got != shortASCII {
		t.Fatalf("short ASCII = %q, want %q", got, shortASCII)
	}

	longASCII := strings.Repeat("a", 260)
	wantASCII := longASCII[:240] + "..."
	if got := compactStandbySyncErr(errors.New(longASCII)); got != wantASCII {
		t.Fatalf("long ASCII mismatch: len=%d got=%q want=%q", len(got), got, wantASCII)
	}

	// 3-byte UTF-8 (Chinese) crossing byte 240 at every possible offset.
	for pad := 0; pad < 3; pad++ {
		raw := strings.Repeat("x", pad) + strings.Repeat("中", 90)
		got := compactStandbySyncErr(errors.New(raw))
		if !utf8.ValidString(got) {
			t.Fatalf("chinese pad=%d: invalid UTF-8: %q", pad, got)
		}
		if !strings.HasSuffix(got, "...") {
			t.Fatalf("chinese pad=%d: missing ellipsis: %q", pad, got)
		}
		prefix := strings.TrimSuffix(got, "...")
		if len(prefix) > 240 {
			t.Fatalf("chinese pad=%d: prefix len %d > 240", pad, len(prefix))
		}
		if !strings.HasPrefix(raw, prefix) {
			t.Fatalf("chinese pad=%d: prefix is not a prefix of input", pad)
		}
	}

	// 4-byte UTF-8 (Emoji) crossing byte 240 at every possible offset.
	for pad := 0; pad < 4; pad++ {
		raw := strings.Repeat("y", pad) + strings.Repeat("🚀", 70)
		got := compactStandbySyncErr(errors.New(raw))
		if !utf8.ValidString(got) {
			t.Fatalf("emoji pad=%d: invalid UTF-8: %q", pad, got)
		}
		if !strings.HasSuffix(got, "...") {
			t.Fatalf("emoji pad=%d: missing ellipsis: %q", pad, got)
		}
		prefix := strings.TrimSuffix(got, "...")
		if len(prefix) > 240 {
			t.Fatalf("emoji pad=%d: prefix len %d > 240", pad, len(prefix))
		}
		if !strings.HasPrefix(raw, prefix) {
			t.Fatalf("emoji pad=%d: prefix is not a prefix of input", pad)
		}
	}
}

func TestTruncateUTF8BytesDeviceName64(t *testing.T) {
	longASCII := strings.Repeat("D", 80)
	if got := truncateUTF8Bytes(longASCII, 64); got != longASCII[:64] {
		t.Fatalf("long ASCII = %q, want %q", got, longASCII[:64])
	}

	// 3-byte Chinese runes crossing byte 64.
	for pad := 0; pad < 3; pad++ {
		name := strings.Repeat("a", pad) + strings.Repeat("设备", 20)
		got := truncateUTF8Bytes(name, 64)
		if !utf8.ValidString(got) {
			t.Fatalf("chinese pad=%d: invalid UTF-8: %q", pad, got)
		}
		if len(got) > 64 {
			t.Fatalf("chinese pad=%d: len %d > 64", pad, len(got))
		}
		if !strings.HasPrefix(name, got) {
			t.Fatalf("chinese pad=%d: truncated value is not a prefix", pad)
		}
	}

	// 4-byte Emoji runes crossing byte 64.
	for pad := 0; pad < 4; pad++ {
		name := strings.Repeat("b", pad) + strings.Repeat("💻", 20)
		got := truncateUTF8Bytes(name, 64)
		if !utf8.ValidString(got) {
			t.Fatalf("emoji pad=%d: invalid UTF-8: %q", pad, got)
		}
		if len(got) > 64 {
			t.Fatalf("emoji pad=%d: len %d > 64", pad, len(got))
		}
		if !strings.HasPrefix(name, got) {
			t.Fatalf("emoji pad=%d: truncated value is not a prefix", pad)
		}
	}
}

func BenchmarkCompactStandbySyncErr_UTF8(b *testing.B) {
	err := errors.New(strings.Repeat("节点同步失败🚀", 35))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = compactStandbySyncErr(err)
	}
}

func BenchmarkCompactStandbySyncErr_ASCII(b *testing.B) {
	err := errors.New(strings.Repeat("standby sync timeout ", 20))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = compactStandbySyncErr(err)
	}
}

func BenchmarkTruncateUTF8Bytes_DeviceName64_UTF8(b *testing.B) {
	name := strings.Repeat("测试设备💻", 12)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = truncateUTF8Bytes(name, 64)
	}
}
