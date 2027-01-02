package scheduler

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateUTF8Bytes_Boundaries(t *testing.T) {
	t.Run("non-positive maxBytes returns empty", func(t *testing.T) {
		if got := truncateUTF8Bytes("abc", 0); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if got := truncateUTF8Bytes("abc", -5); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})

	t.Run("within limit returns original with zero allocs", func(t *testing.T) {
		s := "调度任务正常执行🔥"
		allocs := testing.AllocsPerRun(100, func() {
			if got := truncateUTF8Bytes(s, len(s)); got != s {
				t.Fatalf("got %q, want %q", got, s)
			}
		})
		if allocs != 0 {
			t.Fatalf("allocs = %v, want 0", allocs)
		}
	})

	t.Run("over limit slices on rune boundary with zero allocs", func(t *testing.T) {
		s := strings.Repeat("中", 100) // 300 bytes
		allocs := testing.AllocsPerRun(100, func() {
			got := truncateUTF8Bytes(s, 97)
			if !utf8.ValidString(got) || len(got) != 96 {
				t.Fatalf("got len=%d valid=%v, want len=96 valid=true", len(got), utf8.ValidString(got))
			}
		})
		if allocs != 0 {
			t.Fatalf("allocs = %v, want 0", allocs)
		}
	})

	t.Run("ascii exact equivalence", func(t *testing.T) {
		s := strings.Repeat("a", 300)
		for _, limit := range []int{96, 200, 240} {
			got := truncateUTF8Bytes(s, limit)
			if got != s[:limit] {
				t.Fatalf("limit=%d: got len=%d, want %d", limit, len(got), limit)
			}
		}
	})
}

func TestStripInternalIDsForSummary_UTF8AndASCII(t *testing.T) {
	// Test every prefix offset around 240 bytes for 3-byte CJK and 4-byte Emoji.
	for _, prefixLen := range []int{0, 1, 2, 3} {
		prefix := strings.Repeat("x", prefixLen)
		cjk := prefix + strings.Repeat("错", 90)
		got := stripInternalIDsForSummary(cjk)
		if !utf8.ValidString(got) {
			t.Fatalf("cjk prefix=%d produced invalid UTF-8: %q", prefixLen, got)
		}
		if !strings.HasSuffix(got, "...") {
			t.Fatalf("cjk prefix=%d missing ellipsis suffix: %q", prefixLen, got)
		}
		if bodyLen := len(got) - 3; bodyLen > 240 || bodyLen < 238 {
			t.Fatalf("cjk prefix=%d unexpected body len=%d (want 238..240)", prefixLen, bodyLen)
		}

		emoji := prefix + strings.Repeat("🚨", 70)
		gotEmoji := stripInternalIDsForSummary(emoji)
		if !utf8.ValidString(gotEmoji) {
			t.Fatalf("emoji prefix=%d produced invalid UTF-8: %q", prefixLen, gotEmoji)
		}
		if !strings.HasSuffix(gotEmoji, "...") {
			t.Fatalf("emoji prefix=%d missing ellipsis suffix: %q", prefixLen, gotEmoji)
		}
		if bodyLen := len(gotEmoji) - 3; bodyLen > 240 || bodyLen < 237 {
			t.Fatalf("emoji prefix=%d unexpected body len=%d (want 237..240)", prefixLen, bodyLen)
		}
	}

	asciiLong := strings.Repeat("E", 260)
	if got := stripInternalIDsForSummary(asciiLong); got != asciiLong[:240]+"..." {
		t.Fatalf("ascii mismatch: got len=%d, want %d", len(got), 243)
	}
	asciiShort := strings.Repeat("S", 240)
	if got := stripInternalIDsForSummary(asciiShort); got != asciiShort {
		t.Fatalf("ascii boundary 240 mismatch: got %q", got)
	}
}

func TestNormalizeRoutineFailureFoldKey_UTF8AndASCII(t *testing.T) {
	const code = "runtime_error"
	const header = code + "|"
	for _, prefixLen := range []int{0, 1, 2, 3} {
		prefix := strings.Repeat("p", prefixLen)
		cjk := prefix + strings.Repeat("失", 40)
		got := normalizeRoutineFailureFoldKey(code, cjk)
		if !utf8.ValidString(got) {
			t.Fatalf("cjk prefix=%d produced invalid UTF-8: %q", prefixLen, got)
		}
		if !strings.HasPrefix(got, header) {
			t.Fatalf("cjk prefix=%d missing header %q: %q", prefixLen, header, got)
		}
		if bodyLen := len(got) - len(header); bodyLen > 96 || bodyLen < 94 {
			t.Fatalf("cjk prefix=%d unexpected body len=%d (want 94..96)", prefixLen, bodyLen)
		}

		emoji := prefix + strings.Repeat("🔥", 30)
		gotEmoji := normalizeRoutineFailureFoldKey(code, emoji)
		if !utf8.ValidString(gotEmoji) {
			t.Fatalf("emoji prefix=%d produced invalid UTF-8: %q", prefixLen, gotEmoji)
		}
		if bodyLen := len(gotEmoji) - len(header); bodyLen > 96 || bodyLen < 93 {
			t.Fatalf("emoji prefix=%d unexpected body len=%d (want 93..96)", prefixLen, bodyLen)
		}
	}

	asciiLong := strings.Repeat("A", 140)
	want := header + strings.ToLower(asciiLong)[:96]
	if got := normalizeRoutineFailureFoldKey(code, asciiLong); got != want {
		t.Fatalf("ascii mismatch: got %q, want %q", got, want)
	}
	asciiShort := strings.Repeat("b", 96)
	if got := normalizeRoutineFailureFoldKey(code, asciiShort); got != header+asciiShort {
		t.Fatalf("ascii boundary 96 mismatch: got %q", got)
	}
}

func TestNormalizeTriageErrSig_UTF8AndASCII(t *testing.T) {
	for _, prefixLen := range []int{0, 1, 2, 3} {
		prefix := strings.Repeat("k", prefixLen)
		cjk := prefix + strings.Repeat("错", 80)
		got := normalizeTriageErrSig(cjk)
		if !utf8.ValidString(got) {
			t.Fatalf("cjk prefix=%d produced invalid UTF-8: %q", prefixLen, got)
		}
		if len(got) > 200 || len(got) < 198 {
			t.Fatalf("cjk prefix=%d unexpected len=%d (want 198..200)", prefixLen, len(got))
		}

		emoji := prefix + strings.Repeat("⚠️", 60)
		gotEmoji := normalizeTriageErrSig(emoji)
		if !utf8.ValidString(gotEmoji) {
			t.Fatalf("emoji prefix=%d produced invalid UTF-8: %q", prefixLen, gotEmoji)
		}
		if len(gotEmoji) > 200 || len(gotEmoji) < 197 {
			t.Fatalf("emoji prefix=%d unexpected len=%d (want 197..200)", prefixLen, len(gotEmoji))
		}
	}

	asciiLong := strings.Repeat("Z", 250)
	want := strings.ToLower(asciiLong)[:200]
	if got := normalizeTriageErrSig(asciiLong); got != want {
		t.Fatalf("ascii mismatch: got len=%d, want %d", len(got), len(want))
	}
	asciiShort := strings.Repeat("m", 200)
	if got := normalizeTriageErrSig(asciiShort); got != asciiShort {
		t.Fatalf("ascii boundary 200 mismatch: got len=%d", len(got))
	}
}

func BenchmarkStripInternalIDsForSummary(b *testing.B) {
	cases := []struct {
		name string
		in   string
	}{
		{"ShortASCII", "task failed due to temporary upstream error"},
		{"LongASCII", strings.Repeat("error detail ", 30)},
		{"LongCJK", "x" + strings.Repeat("调度任务执行失败中文详情", 20)},
		{"LongEmoji", "x" + strings.Repeat("🚨🔥执行异常", 25)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = stripInternalIDsForSummary(tc.in)
			}
		})
	}
}

func BenchmarkNormalizeRoutineFailureFoldKey(b *testing.B) {
	cases := []struct {
		name string
		in   string
	}{
		{"ShortASCII", "connection refused on port"},
		{"LongASCII", strings.Repeat("failure reason ", 15)},
		{"LongCJK", "x" + strings.Repeat("调度任务执行失败", 10)},
		{"LongEmoji", "x" + strings.Repeat("🔥异常", 15)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = normalizeRoutineFailureFoldKey("runtime_error", tc.in)
			}
		})
	}
}

func BenchmarkNormalizeTriageErrSig(b *testing.B) {
	cases := []struct {
		name string
		in   string
	}{
		{"ShortASCII", "Runtime_Error|connection reset by peer"},
		{"LongASCII", "Runtime_Error|" + strings.Repeat("context deadline exceeded ", 12)},
		{"LongCJK", "Runtime_Error|x" + strings.Repeat("超时错误详情中文", 15)},
		{"LongEmoji", "Runtime_Error|x" + strings.Repeat("🚨超时", 30)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = normalizeTriageErrSig(tc.in)
			}
		})
	}
}
