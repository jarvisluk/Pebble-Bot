package hub

import (
	"fmt"
	"strings"
	"testing"
)

func TestSliceFirstRunesParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		s    string
		max  int
		want string
	}{
		{"", 5, ""},
		{"hello", 0, ""},
		{"hello", -1, ""},
		{"hello", 5, "hello"},
		{"hello", 10, "hello"},
		{"hello", 3, "hel"},
		{"你好世界", 4, "你好世界"},
		{"你好世界", 2, "你好"},
		{"你好世界", 1, "你"},
	}
	for _, tc := range cases {
		if got := sliceFirstRunes(tc.s, tc.max); got != tc.want {
			t.Errorf("sliceFirstRunes(%q, %d) = %q, want %q", tc.s, tc.max, got, tc.want)
		}
	}
}

func TestTruncateRunesSummaryParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		s    string
		max  int
		want string
	}{
		{"", 10, ""},
		{"  hello  ", 10, "hello"},
		{"hello", 5, "hello"},
		{"hello", 4, "hel…"},
		{"hello", 1, "h"},
		{"hello", 0, "hello"},
		{"你好世界", 4, "你好世界"},
		{"你好世界", 3, "你好…"},
		{"你好世界", 1, "你"},
		{"ab cd ef", 4, "ab…"},
	}
	for _, tc := range cases {
		if got := truncateRunesSummary(tc.s, tc.max); got != tc.want {
			t.Errorf("truncateRunesSummary(%q, %d) = %q, want %q", tc.s, tc.max, got, tc.want)
		}
	}
}

func TestFirstLineSummaryParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		s    string
		max  int
		want string
	}{
		{"", 10, ""},
		{"  hello   world  ", 20, "hello world"},
		{"hello world", 20, "hello world"},
		{"hello\nworld\tfoo", 20, "hello world foo"},
		{"hello world", 5, "hell…"},
		{"hello world", 1, "h"},
		{"你好世界测试", 4, "你好世…"},
		{"你好世界", 4, "你好世界"},
		{"hello world", 0, "hello world"},
	}
	for _, tc := range cases {
		if got := firstLineSummary(tc.s, tc.max); got != tc.want {
			t.Errorf("firstLineSummary(%q, %d) = %q, want %q", tc.s, tc.max, got, tc.want)
		}
	}
}

func BenchmarkFirstLineSummary_Clean(b *testing.B) {
	s := "Fix SSE reconnect replay lock hold time during hub event bursts"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = firstLineSummary(s, 80)
	}
}

func BenchmarkFirstLineSummary_Truncate(b *testing.B) {
	s := strings.Repeat("word ", 40)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = firstLineSummary(s, 60)
	}
}

func BenchmarkCompactRoutineTextForContext_Truncate(b *testing.B) {
	s := strings.Repeat("routine status line with enough characters to trigger rune truncation\n", 8)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = compactRoutineTextForContext(s)
	}
}

func BenchmarkTruncateRunesSummary_NoTruncate(b *testing.B) {
	s := strings.Repeat("a", 80)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = truncateRunesSummary(s, 120)
	}
}

func BenchmarkTruncateRunesSummary_Truncate(b *testing.B) {
	s := strings.Repeat("a", 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = truncateRunesSummary(s, 80)
	}
}

func BenchmarkSSE_SubscribeResumeUnencoded(b *testing.B) {
	h := &Hub{
		hubEpoch:     "epbench",
		eventRingCap: 256,
		sseSubs:      make(map[uint64]*sseSubscription),
	}
	for i := 1; i <= 128; i++ {
		evt := Event{
			Seq:   uint64(i),
			Type:  "bot_status",
			BotID: "bot-alpha",
			Payload: map[string]any{
				"id":     "bot-alpha",
				"status": "running",
				"detail": fmt.Sprintf("event-%d", i),
			},
		}
		h.eventRing = append(h.eventRing, eventRingEntry{evt: evt})
	}
	h.eventRingCount = len(h.eventRing)
	h.eventSeq = 128
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id, _, res := h.SubscribeSSEWithResume("epbench:1")
		if len(res.Missed) != 127 {
			b.Fatalf("expected 127 missed frames, got %d", len(res.Missed))
		}
		h.Unsubscribe(id)
	}
}
