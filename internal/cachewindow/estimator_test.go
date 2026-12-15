package cachewindow

import (
	"math"
	"testing"
	"time"
)

func TestClassifyHit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		prevCtx    int
		totalIn    int
		cacheRead  int
		cacheWrite int
		supported  bool
		wantUsable bool
		wantHit    bool
		minRatio   float64
		maxRatio   float64
	}{
		{
			name:       "telemetry unsupported is unusable",
			prevCtx:    10000,
			totalIn:    10500,
			cacheRead:  9000,
			supported:  false,
			wantUsable: false,
			wantHit:    false,
		},
		{
			name:       "small previous context is unusable",
			prevCtx:    1024,
			totalIn:    3000,
			cacheRead:  900,
			supported:  true,
			wantUsable: false,
			wantHit:    false,
		},
		{
			name:       "small total input is unusable",
			prevCtx:    4000,
			totalIn:    1500,
			cacheRead:  1200,
			supported:  true,
			wantUsable: false,
			wantHit:    false,
		},
		{
			name:       "zero cache read with sufficient tokens is clear miss",
			prevCtx:    8000,
			totalIn:    8500,
			cacheRead:  0,
			cacheWrite: 8500,
			supported:  true,
			wantUsable: true,
			wantHit:    false,
			minRatio:   0,
			maxRatio:   0,
		},
		{
			name:       "strong cache read is clear hit",
			prevCtx:    8000,
			totalIn:    8400,
			cacheRead:  7600,
			cacheWrite: 800,
			supported:  true,
			wantUsable: true,
			wantHit:    true,
			minRatio:   0.94,
			maxRatio:   0.96,
		},
		{
			name:       "tiny static prefix hit below 0.35 ratio is miss",
			prevCtx:    20000,
			totalIn:    20500,
			cacheRead:  1200,
			supported:  true,
			wantUsable: true,
			wantHit:    false,
			minRatio:   0.05,
			maxRatio:   0.07,
		},
		{
			name:       "below 512 cache read tokens is miss even if ratio could be marginal",
			prevCtx:    2048,
			totalIn:    2048,
			cacheRead:  500,
			supported:  true,
			wantUsable: true,
			wantHit:    false,
			minRatio:   0.24,
			maxRatio:   0.25,
		},
		{
			name:       "large new user turn still counts hit against previous context",
			prevCtx:    4000,
			totalIn:    14000,
			cacheRead:  3600,
			supported:  true,
			wantUsable: true,
			wantHit:    true,
			minRatio:   0.89,
			maxRatio:   0.91,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			usable, hit, ratio := ClassifyHit(tc.prevCtx, tc.totalIn, tc.cacheRead, tc.cacheWrite, tc.supported)
			if usable != tc.wantUsable || hit != tc.wantHit {
				t.Fatalf("ClassifyHit() = (usable=%v, hit=%v, ratio=%.3f), want (usable=%v, hit=%v)",
					usable, hit, ratio, tc.wantUsable, tc.wantHit)
			}
			if usable && (ratio < tc.minRatio-1e-6 || ratio > tc.maxRatio+1e-6) {
				t.Fatalf("ratio = %.4f, want in [%.4f, %.4f]", ratio, tc.minRatio, tc.maxRatio)
			}
		})
	}
}

func TestRecomputeProfilePassiveRaisesAndLowersEstimate(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	empty := RecomputeProfile(nil, now)
	if empty.Status != StatusUnknown || empty.EstimatedTTLSec != 0 || empty.Confidence != 0 {
		t.Fatalf("empty profile = %+v, want unknown/0/0", empty)
	}

	obsHigh := []Observation{
		{Source: SourcePassive, IdleSec: 300, Hit: true, ObservedAt: now.Add(-2 * time.Hour)},
		{Source: SourcePassive, IdleSec: 600, Hit: true, ObservedAt: now.Add(-1 * time.Hour)},
	}
	pHigh := RecomputeProfile(obsHigh, now)
	if pHigh.Status != StatusLearning {
		t.Fatalf("status = %q, want %q", pHigh.Status, StatusLearning)
	}
	if pHigh.LowerBoundSec != 600 || pHigh.UpperBoundSec != 0 || pHigh.EstimatedTTLSec < 600 {
		t.Fatalf("pHigh = %+v, want lower=600 upper=0 est>=600", pHigh)
	}
	dKeep := DecideRotation(RotationInput{
		Profile:              pHigh,
		IdleSec:              450,
		CurrentContextTokens: 60000,
		EstSeedTokens:        5000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
	})
	if dKeep.ShouldRotate {
		t.Fatalf("expected keep inside passive-raised hot window, got %+v", dKeep)
	}

	obsShrunk := []Observation{
		{Source: SourcePassive, IdleSec: 600, Hit: true, ObservedAt: now.Add(-45 * 24 * time.Hour)},
		{Source: SourcePassive, IdleSec: 120, Hit: true, ObservedAt: now.Add(-2 * time.Hour)},
		{Source: SourcePassive, IdleSec: 150, Hit: true, ObservedAt: now.Add(-90 * time.Minute)},
		{Source: SourcePassive, IdleSec: 210, Hit: false, ObservedAt: now.Add(-60 * time.Minute)},
		{Source: SourcePassive, IdleSec: 240, Hit: false, ObservedAt: now.Add(-30 * time.Minute)},
	}
	pLow := RecomputeProfile(obsShrunk, now)
	if pLow.LowerBoundSec != 150 {
		t.Fatalf("pLow.LowerBoundSec = %d, want 150 (old 600s hit should be superseded)", pLow.LowerBoundSec)
	}
	if pLow.UpperBoundSec != 210 {
		t.Fatalf("pLow.UpperBoundSec = %d, want 210", pLow.UpperBoundSec)
	}
	if pLow.EstimatedTTLSec < 150 || pLow.EstimatedTTLSec > 210 {
		t.Fatalf("pLow.EstimatedTTLSec = %d, want in [150, 210]", pLow.EstimatedTTLSec)
	}
	dRotate := DecideRotation(RotationInput{
		Profile:              pLow,
		IdleSec:              220,
		CurrentContextTokens: 60000,
		EstSeedTokens:        5000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
	})
	if !dRotate.ShouldRotate {
		t.Fatalf("expected rotate after lowered TTL expired, got %+v", dRotate)
	}
}

func TestRecomputeProfileResistsSingleLRUMissOutlier(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	obs := []Observation{
		{Source: SourcePassive, IdleSec: 120, Hit: true, ObservedAt: now.Add(-3 * time.Hour)},
		{Source: SourcePassive, IdleSec: 180, Hit: false, ObservedAt: now.Add(-2 * time.Hour)},
		{Source: SourcePassive, IdleSec: 270, Hit: true, ObservedAt: now.Add(-1 * time.Hour)},
		{Source: SourcePassive, IdleSec: 330, Hit: false, ObservedAt: now.Add(-30 * time.Minute)},
	}
	p := RecomputeProfile(obs, now)
	if p.LowerBoundSec != 270 {
		t.Fatalf("LowerBoundSec = %d, want 270 (outlier miss at 180s must not collapse lower bound)", p.LowerBoundSec)
	}
	if p.UpperBoundSec != 330 {
		t.Fatalf("UpperBoundSec = %d, want 330 (outlier miss at 180s must not become upper bound)", p.UpperBoundSec)
	}
	if p.EstimatedTTLSec < 285 || p.EstimatedTTLSec > 315 {
		t.Fatalf("EstimatedTTLSec = %d, want near 300 in [285, 315]", p.EstimatedTTLSec)
	}
}

func TestHitProbabilityMonotonicityAndMidpoint(t *testing.T) {
	t.Parallel()
	p := Profile{
		Status:          StatusProbed,
		LowerBoundSec:   240,
		UpperBoundSec:   360,
		EstimatedTTLSec: 300,
		Confidence:      0.85,
	}

	p0 := HitProbability(p, 0, 300)
	p240 := HitProbability(p, 240, 300)
	p300 := HitProbability(p, 300, 300)
	p360 := HitProbability(p, 360, 300)
	p600 := HitProbability(p, 600, 300)

	if p0 != 1.0 {
		t.Fatalf("HitProbability(0) = %.4f, want 1.0", p0)
	}
	if math.Abs(p300-0.5) > 1e-6 {
		t.Fatalf("HitProbability(EstimatedTTL) = %.4f, want 0.5", p300)
	}
	if !(p0 > p240 && p240 > p300 && p300 > p360 && p360 > p600 && p600 > 0) {
		t.Fatalf("HitProbability not strictly decreasing: %.4f, %.4f, %.4f, %.4f, %.4f", p0, p240, p300, p360, p600)
	}
}

func TestDecideRotationRules(t *testing.T) {
	t.Parallel()
	bracketed := Profile{
		Status:          StatusProbed,
		LowerBoundSec:   240,
		UpperBoundSec:   360,
		EstimatedTTLSec: 300,
		Confidence:      0.85,
	}

	t.Run("disabled auto rotate never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              1000,
			CurrentContextTokens: 80000,
			EstSeedTokens:        5000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    false,
		})
		if d.ShouldRotate || d.Reason != "auto_rotate_disabled" {
			t.Fatalf("got %+v, want no rotate (auto_rotate_disabled)", d)
		}
	})

	t.Run("tiny session below minRotateTokens never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              1000,
			CurrentContextTokens: 15000,
			EstSeedTokens:        4000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if d.ShouldRotate || d.Reason != "below_min_rotate_tokens" {
			t.Fatalf("got %+v, want no rotate (below_min_rotate_tokens)", d)
		}
	})

	t.Run("session smaller than 1.5x seed never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              1000,
			CurrentContextTokens: 28000,
			EstSeedTokens:        20000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if d.ShouldRotate || d.Reason != "insufficient_token_savings" {
			t.Fatalf("got %+v, want no rotate (insufficient_token_savings)", d)
		}
	})

	t.Run("firmly hot cache inside LowerBoundSec never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              200,
			CurrentContextTokens: 120000,
			EstSeedTokens:        5000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if d.ShouldRotate || d.Reason != "cache_hot_lower_bound" {
			t.Fatalf("got %+v, want no rotate (cache_hot_lower_bound)", d)
		}
	})

	t.Run("heavy expired session rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              310,
			CurrentContextTokens: 80000,
			EstSeedTokens:        6000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if !d.ShouldRotate || d.Reason != "cache_expired" {
			t.Fatalf("got %+v, want rotate (cache_expired)", d)
		}
	})

	t.Run("cost-aware uncertain zone rotates when savings exceed expected keep cost", func(t *testing.T) {
		dHeavy := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              296,
			CurrentContextTokens: 100000,
			EstSeedTokens:        5000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if !dHeavy.ShouldRotate || dHeavy.Reason != "cost_optimal_uncertain_zone" {
			t.Fatalf("heavy uncertain zone: got %+v, want rotate (cost_optimal_uncertain_zone)", dHeavy)
		}

		dClose := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              296,
			CurrentContextTokens: 40000,
			EstSeedTokens:        24000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if dClose.ShouldRotate || dClose.Reason != "cache_likely_warm" {
			t.Fatalf("cost-unfavorable uncertain zone: got %+v, want keep (cache_likely_warm)", dClose)
		}
	})

	t.Run("manual ttl skips stale profile uncertain zone", func(t *testing.T) {
		d := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              296,
			CurrentContextTokens: 100000,
			EstSeedTokens:        5000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			ManualTTLSec:         1800,
			AutoRotateEnabled:    true,
		})
		if d.ShouldRotate || d.Reason != "cache_likely_warm" || d.TTLSource != TTLSourceManual || d.EffectiveTTLSec != 1800 {
			t.Fatalf("manual ttl inside stale uncertain zone: got %+v, want keep (cache_likely_warm, manual, 1800)", d)
		}
	})

	t.Run("response 1h ttl skips stale profile uncertain zone", func(t *testing.T) {
		d := DecideRotation(RotationInput{
			Profile:              bracketed,
			IdleSec:              296,
			CurrentContextTokens: 100000,
			EstSeedTokens:        5000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			SessionCacheTTLSec:   3600,
			AutoRotateEnabled:    true,
		})
		if d.ShouldRotate || d.Reason != "cache_hot_response_ttl" || d.TTLSource != TTLSourceResponse1h || d.EffectiveTTLSec != 3600 {
			t.Fatalf("response 1h ttl inside stale uncertain zone: got %+v, want keep (cache_hot_response_ttl, response_1h, 3600)", d)
		}
	})

	t.Run("unknown profile falls back to fallbackTTLSec", func(t *testing.T) {
		unknown := Profile{Status: StatusUnknown}
		dKeep := DecideRotation(RotationInput{
			Profile:              unknown,
			IdleSec:              120,
			CurrentContextTokens: 60000,
			EstSeedTokens:        5000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if dKeep.ShouldRotate || dKeep.EffectiveTTLSec != 300 {
			t.Fatalf("unknown keep: got %+v, want keep with effectiveTTL=300", dKeep)
		}
		dRot := DecideRotation(RotationInput{
			Profile:              unknown,
			IdleSec:              305,
			CurrentContextTokens: 60000,
			EstSeedTokens:        5000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if !dRot.ShouldRotate || dRot.EffectiveTTLSec != 300 {
			t.Fatalf("unknown rotate: got %+v, want rotate with effectiveTTL=300", dRot)
		}
	})

	t.Run("unlearned profile skips rotation on moderate context to break 1h-TTL deadlock", func(t *testing.T) {
		unknown := Profile{Status: StatusUnknown}
		d := DecideRotation(RotationInput{
			Profile:              unknown,
			IdleSec:              360,
			CurrentContextTokens: 30000,
			EstSeedTokens:        18000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		if d.ShouldRotate || d.Reason != "insufficient_token_savings" {
			t.Fatalf("expected keep to observe real TTL, got %+v", d)
		}
	})
}

func TestZeroHitMissesNeverCollapseTTLOrOverwriteUnsupported(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	passiveMisses := []Observation{
		{Source: SourcePassive, IdleSec: 10, Hit: false, ObservedAt: now.Add(-3 * time.Minute)},
		{Source: SourcePassive, IdleSec: 12, Hit: false, ObservedAt: now.Add(-2 * time.Minute)},
		{Source: SourcePassive, IdleSec: 15, Hit: false, ObservedAt: now.Add(-1 * time.Minute)},
	}
	p := RecomputeProfile(passiveMisses, now)
	if p.Status != StatusUnsupported || p.EstimatedTTLSec != 0 {
		t.Fatalf("expected unsupported/0 on repeated short passive misses, got %+v", p)
	}
	if eff := EffectiveTTL(p, 300); eff != 300 {
		t.Fatalf("EffectiveTTL(unsupported) = %d, want 300", eff)
	}

	probeThenPassive := []Observation{
		{Source: SourceProbe, IdleSec: 15, Hit: false, ObservedAt: now.Add(-10 * time.Minute)},
		{Source: SourcePassive, IdleSec: 120, Hit: false, ObservedAt: now.Add(-1 * time.Minute)},
	}
	p2 := RecomputeProfile(probeThenPassive, now)
	if p2.Status != StatusUnsupported || p2.EstimatedTTLSec != 0 {
		t.Fatalf("probe smoke miss + passive miss overwrote unsupported: %+v", p2)
	}

	singleMiss := RecomputeProfile([]Observation{
		{Source: SourcePassive, IdleSec: 10, Hit: false, ObservedAt: now},
	}, now)
	if singleMiss.EstimatedTTLSec != 0 {
		t.Fatalf("single 0-hit miss EstimatedTTLSec = %d, want 0", singleMiss.EstimatedTTLSec)
	}
	if eff := EffectiveTTL(singleMiss, 300); eff != 300 {
		t.Fatalf("single 0-hit miss EffectiveTTL = %d, want 300", eff)
	}

	usable, _, _ := ClassifyHit(3000, 3200, 0, 0, true)
	if usable {
		t.Fatalf("expected zero cacheRead/cacheWrite below 4096 to be unusable")
	}
	usableWithWrite, hitWithWrite, _ := ClassifyHit(3000, 3200, 0, 3200, true)
	if !usableWithWrite || hitWithWrite {
		t.Fatalf("expected cacheWrite>0 with cacheRead=0 to be usable MISS, got usable=%v hit=%v", usableWithWrite, hitWithWrite)
	}
}
