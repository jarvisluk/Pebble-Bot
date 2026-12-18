package cachewindow

import (
	"fmt"
	"testing"
	"time"
)

func BenchmarkR12_ComputeLowerBound_HeavyContradictions(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := make([]Observation, 0, 400)
	// Build 200 misses at low/medium idle times and 200 hits across distinct idle times
	// so computeLowerBound exercises its inner contradiction scan across many groups.
	for i := 1; i <= 200; i++ {
		obs = append(obs, Observation{
			IdleSec:    i * 3,
			Hit:        false,
			Source:     SourcePassive,
			SessionID:  fmt.Sprintf("sess-%d", i%4),
			ObservedAt: now.Add(-time.Duration(10+i) * time.Minute),
		})
	}
	for i := 1; i <= 200; i++ {
		obs = append(obs, Observation{
			IdleSec:    100 + i*5,
			Hit:        true,
			Source:     SourcePassive,
			SessionID:  fmt.Sprintf("sess-%d", i%4),
			ObservedAt: now.Add(-time.Duration(250+i) * time.Minute),
		})
	}
	est := NewEstimator()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = est.RecomputeProfile(obs, now)
	}
}
