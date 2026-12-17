package cachewindow

import (
	"testing"
	"time"
)

func BenchmarkR8_RecomputeProfileForTarget_500(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := makeBenchObservations(500, now)
	target := Target{Harness: "codex", Provider: "openai", Model: "gpt-5.4"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := RecomputeProfileForTarget(target, obs, now)
		if p.SampleCount == 0 {
			b.Fatal("empty profile")
		}
	}
}

func BenchmarkR8_RecomputeProfile_64(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := makeBenchObservations(64, now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := RecomputeProfile(obs, now)
		if p.SampleCount == 0 {
			b.Fatal("empty profile")
		}
	}
}
