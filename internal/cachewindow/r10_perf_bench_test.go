package cachewindow

import (
	"fmt"
	"testing"
	"time"
)

func BenchmarkR10_RecomputeProfile_200_WithSessions(b *testing.B) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	obs := make([]Observation, 200)
	for i := range obs {
		idle := 30 + (i * 5)
		hit := idle <= 420
		obs[i] = Observation{
			Source:           SourcePassive,
			SessionID:        fmt.Sprintf("sess-%d", i%6),
			IdleSec:          idle,
			Hit:              hit,
			ContextTokens:    24000,
			CacheReadTokens:  18000,
			CacheWriteTokens: 2000,
			ObservedAt:       now.Add(-time.Duration(200-i) * time.Minute),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := RecomputeProfile(obs, now)
		if p.LowerBoundSec == 0 || p.UpperBoundSec == 0 {
			b.Fatalf("unexpected bounds: %+v", p)
		}
	}
}

func BenchmarkR10_RecomputeProfile_200_ContradictedLowerBound(b *testing.B) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	obs := make([]Observation, 200)
	for i := range obs {
		idle := 40 + (i * 3)
		// Early misses followed by newer hits to trigger computeLowerBound fallback loop.
		hit := i%5 == 0
		observedAt := now.Add(-time.Duration(400-i) * time.Minute)
		if hit {
			observedAt = now.Add(-time.Duration(5) * time.Minute)
		}
		obs[i] = Observation{
			Source:        SourcePassive,
			SessionID:     fmt.Sprintf("sess-%d", i%4),
			IdleSec:       idle,
			Hit:           hit,
			ContextTokens: 20000,
			ObservedAt:    observedAt,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RecomputeProfile(obs, now)
	}
}

func BenchmarkR10_RecomputeProfile_UnsupportedWithSessions(b *testing.B) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	obs := make([]Observation, 120)
	for i := range obs {
		obs[i] = Observation{
			Source:        SourcePassive,
			SessionID:     fmt.Sprintf("sess-%d", i%5),
			IdleSec:       5 + (i % 25),
			Hit:           false,
			ContextTokens: 16000,
			ObservedAt:    now.Add(-time.Duration(120-i) * time.Minute),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := RecomputeProfile(obs, now)
		if p.Status != StatusUnsupported {
			b.Fatalf("expected unsupported, got %s", p.Status)
		}
	}
}
