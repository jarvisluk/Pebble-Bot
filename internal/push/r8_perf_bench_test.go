package push

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestR8PushHotPathParity(t *testing.T) {
	t.Parallel()
	// 1. fnv1aUTF16 parity with utf16.Encode([]rune(s)) across ASCII, CJK, and surrogate-pair emoji.
	for _, s := range []string{"", "alpha", "bot-123", "\u5c0f\u77f3\u5b50", "rock\U0001faa8pebble\U0001f680"} {
		var want uint32 = 2166136261
		for _, u := range utf16.Encode([]rune(s)) {
			want = (want ^ uint32(u)) * 16777619
		}
		if got := fnv1aUTF16(s); got != want {
			t.Fatalf("fnv1aUTF16(%q) = %d, want %d", s, got, want)
		}
	}

	// 2. buildAlertDedupKey parity for both <=512B stack path and >512B heap path.
	for _, body := range []string{"short body", strings.Repeat("long-body-text-", 60)} {
		alert := APSAlert{Title: "Bot Done", Subtitle: "mac-mini", Body: body}
		h := sha256.New()
		for _, part := range []string{"done", "c1", "bot-a", "local", "Bot Done", "mac-mini", body} {
			h.Write([]byte(part))
			h.Write([]byte{0})
		}
		want := hex.EncodeToString(h.Sum(nil)[:12])
		if got := buildAlertDedupKey("done", "c1", "bot-a", "local", alert); got != want {
			t.Fatalf("buildAlertDedupKey(len=%d) = %q, want %q", len(body), got, want)
		}
	}

	// 3. compactPreview whitespace & truncation parity.
	cases := []struct {
		in       string
		maxRunes int
		want     string
	}{
		{"read_file", 64, "read_file"},
		{"  hello   world \t\n ok  ", 64, "hello world ok"},
		{"hello\u00a0world", 64, "hello world"},
		{"abcdef", 4, "abc…"},
		{"\u4f60\u597d\u4e16\u754c\u6d4b\u8bd5", 4, "\u4f60\u597d\u4e16\u2026"},
		{"a", 1, "a"},
		{"ab", 1, "…"},
	}
	for _, tc := range cases {
		if got := compactPreview(tc.in, tc.maxRunes); got != tc.want {
			t.Fatalf("compactPreview(%q, %d) = %q, want %q", tc.in, tc.maxRunes, got, tc.want)
		}
	}
}

func BenchmarkR8CompactPreviewPlain(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if compactPreview("read_file", 64) != "read_file" {
			b.Fatal("mismatch")
		}
	}
}

func BenchmarkR8CompactPreviewSentence(b *testing.B) {
	s := "All 42 unit tests passed cleanly on Mac Mini"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if compactPreview(s, 120) == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR8FNV1aUTF16(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = fnv1aUTF16("bot-prod-worker-alpha-🪨")
	}
}

func BenchmarkR8BuildAlertDedupKey(b *testing.B) {
	alert := APSAlert{Title: "Alpha finished", Subtitle: "Mac Mini", Body: "All tests passed in 2.4s"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if buildAlertDedupKey("done", "collapse-1", "alpha", "local", alert) == "" {
			b.Fatal("empty")
		}
	}
}
