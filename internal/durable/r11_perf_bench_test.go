package durable

import (
	"testing"
	"time"
)

func TestR11TimeUTCEquivalence(t *testing.T) {
	ts := time.Date(2026, 12, 18, 1, 23, 45, 678901234, time.UTC)
	got := formatTimeUTC(ts)
	want := ts.Format(FixedWidthUTCFormat)
	if got != want {
		t.Fatalf("formatTimeUTC: got %q want %q", got, want)
	}
	parsed := parseTimeUTC(got)
	if !parsed.Equal(ts) {
		t.Fatalf("parseTimeUTC: got %v want %v", parsed, ts)
	}
	// Out-of-range calendar date must not silently roll over to March 2.
	if bad := parseTimeUTC("2026-02-30T00:00:00.000000000Z"); !bad.IsZero() {
		t.Fatalf("expected zero time for Feb 30, got %v", bad)
	}
	// Standard RFC3339 without fractional seconds still works.
	if p2 := parseTimeUTC("2026-12-18T01:23:45Z"); p2.IsZero() {
		t.Fatal("expected valid parse for RFC3339")
	}
	if k := formatStepIdemKey("task-abc", 42); k != "task-abc:42" {
		t.Fatalf("formatStepIdemKey: got %q", k)
	}
}

func BenchmarkR11ParseTimeUTC(b *testing.B) {
	raw := "2026-12-18T01:23:45.678901234Z"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := parseTimeUTC(raw)
		if t.IsZero() {
			b.Fatal("zero time")
		}
	}
}

func BenchmarkR11FormatTimeUTC(b *testing.B) {
	ts := time.Date(2026, 12, 18, 1, 23, 45, 678901234, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := formatTimeUTC(ts)
		if len(s) != 30 {
			b.Fatalf("unexpected len %d", len(s))
		}
	}
}
