package durable

import "testing"

func BenchmarkStorageOpt20261226f_ParseTimeUTC_RFC3339(b *testing.B) {
	ts := "2026-12-26T12:34:56Z"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if t := parseTimeUTC(ts); t.IsZero() {
			b.Fatal("expected valid time")
		}
	}
}
