package harness

import (
	"strings"
	"testing"
)

func TestQuotaErrorSummaryParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		s    string
		max  int
		want string
	}{
		{"", 10, ""},
		{"  rate limit\nextra line  ", 20, "rate limit"},
		{"rate limit", 10, "rate limit"},
		{"rate limit exceeded", 10, "rate limit..."},
		{"rate limit", 0, "rate limit"},
		{"配额已用尽请稍后再试", 5, "配额已用尽..."},
		{"配额已用尽", 5, "配额已用尽"},
	}
	for _, tc := range cases {
		if got := quotaErrorSummary(tc.s, tc.max); got != tc.want {
			t.Errorf("quotaErrorSummary(%q, %d) = %q, want %q", tc.s, tc.max, got, tc.want)
		}
	}
}

func BenchmarkQuotaErrorSummary_NoTruncate(b *testing.B) {
	s := "rate limit exceeded: please retry after 30s\nmore details here"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = quotaErrorSummary(s, 120)
	}
}

func BenchmarkQuotaErrorSummary_Truncate(b *testing.B) {
	s := strings.Repeat("rate limit exceeded ", 10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = quotaErrorSummary(s, 80)
	}
}
