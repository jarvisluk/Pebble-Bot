package terminal

import (
	"strings"
	"testing"
)

func applyBackspacesBaseline(line string) string {
	if strings.IndexByte(line, '\b') < 0 && strings.IndexByte(line, 0x7f) < 0 {
		return line
	}
	runes := make([]rune, 0, len(line))
	for _, r := range line {
		if r == '\b' || r == 0x7f {
			if len(runes) > 0 {
				runes = runes[:len(runes)-1]
			}
			continue
		}
		runes = append(runes, r)
	}
	return string(runes)
}

func redactBearerTokensBaseline(s string) string {
	n := len(s)
	if n < 19 {
		return s
	}
	var b strings.Builder
	lastCopied := 0
	for i := 0; i <= n-19; i++ {
		c := s[i]
		if c != 'b' && c != 'B' {
			continue
		}
		if i > 0 && isASCIIWordByte(s[i-1]) {
			continue
		}
		if !equalASCIIFold(s[i:i+6], "bearer") {
			continue
		}
		j := i + 6
		if j >= n || !isRegexSpaceByte(s[j]) {
			continue
		}
		for j < n && isRegexSpaceByte(s[j]) {
			j++
		}
		tokStart := j
		for j < n && isBearerTokenByte(s[j]) {
			j++
		}
		if j-tokStart < 12 {
			continue
		}
		if b.Len() == 0 {
			b.Grow(n)
		}
		b.WriteString(s[lastCopied:tokStart])
		b.WriteString("[REDACTED]")
		lastCopied = j
		i = j - 1
	}
	if lastCopied == 0 {
		return s
	}
	b.WriteString(s[lastCopied:])
	return b.String()
}

func TestR16ParityTerminalSanitize(t *testing.T) {
	bsCases := []string{
		"hello",
		"helo\blo world",
		"abc\x7f\x7fde",
		"你好世界\b!",
		"\b\bstart",
		strings.Repeat("a\bb", 200),
	}
	for _, tc := range bsCases {
		want := applyBackspacesBaseline(tc)
		got := applyBackspaces(tc)
		if got != want {
			t.Fatalf("applyBackspaces(%q) = %q, want %q", tc, got, want)
		}
	}

	bearerCases := []string{
		"clean terminal output without any tokens at all",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload.sig",
		"header: bearer   shorttoken11 and BEARER\tvalid_token_1234567890 done",
		"xbearer not_a_word_boundary_1234567890",
		strings.Repeat("0123456789abcdef", 64) + " Bearer secretTokenValue99999",
	}
	for _, tc := range bearerCases {
		want := redactBearerTokensBaseline(tc)
		got := redactBearerTokensFast(tc)
		if got != want {
			t.Fatalf("redactBearerTokensFast(%q) = %q, want %q", tc, got, want)
		}
	}
}

func BenchmarkR16RedactBearerTokens(b *testing.B) {
	cleanLog := strings.Repeat("2026-12-18T00:00:00Z INFO worker completed step 42 in 1.2ms status=ok\n", 128)
	b.Run("Baseline_ByteScan", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = redactBearerTokensBaseline(cleanLog)
		}
	})
	b.Run("Optimized_SWAR8Byte", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = redactBearerTokensFast(cleanLog)
		}
	})
}

func BenchmarkR16ApplyBackspaces(b *testing.B) {
	line := "progress: 10%\b\b\b25%\b\b\b50%\b\b\b75%\b\b\b100% done processing items"
	b.Run("Baseline_RuneSlice", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = applyBackspacesBaseline(line)
		}
	})
	b.Run("Optimized_StackBytes", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = applyBackspaces(line)
		}
	})
}
