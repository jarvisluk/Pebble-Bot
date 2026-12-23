package cachewindow

import (
	"math"
	"testing"
	"time"
)

func TestClassifyHit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                                    string
		prevCtx, totalIn, cacheRead, cacheWrite int
		supported, wantUsable, wantHit          bool
		minRatio, maxRatio                      float64
	}{{name: "telemetry unsupported is unusable", prevCtx: 10000, totalIn: 10500, cacheRead: 9000, supported: false, wantUsable: false, wantHit: false}, {name: "small previous context is unusable", prevCtx: 1024, totalIn: 3000, cacheRead: 900, supported: true, wantUsable: false, wantHit: false}, {name: "small total input is unusable", prevCtx: 4000, totalIn: 1500, cacheRead: 1200, supported: true, wantUsable: false, wantHit: false}, {name: "zero cache read with sufficient tokens is clear miss", prevCtx: 8000, totalIn: 8500, cacheRead: 0, cacheWrite: 8500, supported: true, wantUsable: true, wantHit: false, minRatio: 0, maxRatio: 0}, {name: "strong cache read is clear hit", prevCtx: 8000, totalIn: 8400, cacheRead: 7600, cacheWrite: 800, supported: true, wantUsable: true, wantHit: true, minRatio: 0.94, maxRatio: 0.96}, {name: "tiny static prefix hit below 0.35 ratio is miss", prevCtx: 20000, totalIn: 20500, cacheRead: 1200, supported: true, wantUsable: true, wantHit: false, minRatio: 0.05, maxRatio: 0.07}, {name: "below 512 cache read tokens is miss even if ratio could be marginal", prevCtx: 2048, totalIn: 2048, cacheRead: 500, supported: true, wantUsable: true, wantHit: false, minRatio: 0.24, maxRatio: 0.25}, {name: "large new user turn still counts hit against previous context", prevCtx: 4000, totalIn: 14000, cacheRead: 3600, supported: true, wantUsable: true, wantHit: true, minRatio: 0.89, maxRatio: 0.91}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			usable, hit, ratio := ClassifyHit(tc.prevCtx, tc.totalIn, tc.cacheRead, tc.cacheWrite, tc.supported)
			tbFailIf(t, usable != tc.wantUsable || hit != tc.wantHit, "ClassifyHit() = (usable=%v, hit=%v, ratio=%.3f), want (usable=%v, hit=%v)", usable, hit, ratio, tc.wantUsable, tc.wantHit)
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
	tbFailIf(t, empty.Status != StatusUnknown || empty.EstimatedTTLSec != 0 || empty.Confidence != 0, "empty profile = %+v, want unknown/0/0", empty)
	obsHigh := []Observation{{Source: SourcePassive, IdleSec: 300, Hit: true, ObservedAt: now.Add(-2 * time.Hour)}, {Source: SourcePassive, IdleSec: 600, Hit: true, ObservedAt: now.Add(-1 * time.Hour)}}
	pHigh := RecomputeProfile(obsHigh, now)
	tbFailIf(t, pHigh.Status != StatusLearning, "status = %q, want %q", pHigh.Status, StatusLearning)
	tbFailIf(t, pHigh.LowerBoundSec != 600 || pHigh.UpperBoundSec != 0 || pHigh.EstimatedTTLSec < 600, "pHigh = %+v, want lower=600 upper=0 est>=600", pHigh)
	dKeep := DecideRotation(RotationInput{Profile: pHigh, IdleSec: 450, CurrentContextTokens: 60000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
	tbFailIf(t, dKeep.ShouldRotate, "expected keep inside passive-raised hot window, got %+v", dKeep)
	obsShrunk := []Observation{{Source: SourcePassive, IdleSec: 600, Hit: true, ObservedAt: now.Add(-45 * 24 * time.Hour)}, {Source: SourcePassive, IdleSec: 120, Hit: true, ObservedAt: now.Add(-2 * time.Hour)}, {Source: SourcePassive, IdleSec: 150, Hit: true, ObservedAt: now.Add(-90 * time.Minute)}, {Source: SourcePassive, IdleSec: 210, Hit: false, ObservedAt: now.Add(-60 * time.Minute)}, {Source: SourcePassive, IdleSec: 240, Hit: false, ObservedAt: now.Add(-30 * time.Minute)}}
	pLow := RecomputeProfile(obsShrunk, now)
	tbFailIf(t, pLow.LowerBoundSec != 150, "pLow.LowerBoundSec = %d, want 150 (old 600s hit should be superseded)", pLow.LowerBoundSec)
	tbFailIf(t, pLow.UpperBoundSec != 210, "pLow.UpperBoundSec = %d, want 210", pLow.UpperBoundSec)
	tbFailIf(t, pLow.EstimatedTTLSec < 150 || pLow.EstimatedTTLSec > 210, "pLow.EstimatedTTLSec = %d, want in [150, 210]", pLow.EstimatedTTLSec)
	dRotate := DecideRotation(RotationInput{Profile: pLow, IdleSec: 220, CurrentContextTokens: 60000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
	tbFailIf(t, !dRotate.ShouldRotate, "expected rotate after lowered TTL expired, got %+v", dRotate)
}
func TestRecomputeProfileResistsSingleLRUMissOutlier(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	obs := []Observation{{Source: SourcePassive, IdleSec: 120, Hit: true, ObservedAt: now.Add(-3 * time.Hour)}, {Source: SourcePassive, IdleSec: 180, Hit: false, ObservedAt: now.Add(-2 * time.Hour)}, {Source: SourcePassive, IdleSec: 270, Hit: true, ObservedAt: now.Add(-1 * time.Hour)}, {Source: SourcePassive, IdleSec: 330, Hit: false, ObservedAt: now.Add(-30 * time.Minute)}}
	p := RecomputeProfile(obs, now)
	tbFailIf(t, p.LowerBoundSec != 270, "LowerBoundSec = %d, want 270 (outlier miss at 180s must not collapse lower bound)", p.LowerBoundSec)
	tbFailIf(t, p.UpperBoundSec != 330, "UpperBoundSec = %d, want 330 (outlier miss at 180s must not become upper bound)", p.UpperBoundSec)
	tbFailIf(t, p.EstimatedTTLSec < 285 || p.EstimatedTTLSec > 315, "EstimatedTTLSec = %d, want near 300 in [285, 315]", p.EstimatedTTLSec)
}
func TestHitProbabilityMonotonicityAndMidpoint(t *testing.T) {
	t.Parallel()
	p := Profile{Status: StatusProbed, LowerBoundSec: 240, UpperBoundSec: 360, EstimatedTTLSec: 300, Confidence: 0.85}
	p0, p240, p300, p360, p600 := HitProbability(p, 0, 300), HitProbability(p, 240, 300), HitProbability(p, 300, 300), HitProbability(p, 360, 300), HitProbability(p, 600, 300)
	tbFailIf(t, p0 != 1.0, "HitProbability(0) = %.4f, want 1.0", p0)
	tbFailIf(t, math.Abs(p300-0.5) > 1e-6, "HitProbability(EstimatedTTL) = %.4f, want 0.5", p300)
	tbFailIf(t, !(p0 > p240 && p240 > p300 && p300 > p360 && p360 > p600 && p600 > 0), "HitProbability not strictly decreasing: %.4f, %.4f, %.4f, %.4f, %.4f", p0, p240, p300, p360, p600)
}
func TestDecideRotationRules(t *testing.T) {
	t.Parallel()
	bracketed := Profile{Status: StatusProbed, LowerBoundSec: 240, UpperBoundSec: 360, EstimatedTTLSec: 300, Confidence: 0.85}
	t.Run("disabled auto rotate never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 1000, CurrentContextTokens: 80000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: false})
		tbFailIf(t, d.ShouldRotate || d.Reason != "auto_rotate_disabled", "got %+v, want no rotate (auto_rotate_disabled)", d)
	})
	t.Run("tiny session below minRotateTokens never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 1000, CurrentContextTokens: 15000, EstSeedTokens: 4000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, d.ShouldRotate || d.Reason != "below_min_rotate_tokens", "got %+v, want no rotate (below_min_rotate_tokens)", d)
	})
	t.Run("session smaller than 1.5x seed never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 1000, CurrentContextTokens: 28000, EstSeedTokens: 20000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, d.ShouldRotate || d.Reason != "insufficient_token_savings", "got %+v, want no rotate (insufficient_token_savings)", d)
	})
	t.Run("firmly hot cache inside LowerBoundSec never rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 200, CurrentContextTokens: 120000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, d.ShouldRotate || d.Reason != "cache_hot_lower_bound", "got %+v, want no rotate (cache_hot_lower_bound)", d)
	})
	t.Run("heavy expired session rotates", func(t *testing.T) {
		d := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 310, CurrentContextTokens: 80000, EstSeedTokens: 6000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, !d.ShouldRotate || d.Reason != "cache_expired", "got %+v, want rotate (cache_expired)", d)
	})
	t.Run("cost-aware uncertain zone rotates when savings exceed expected keep cost", func(t *testing.T) {
		dHeavy := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 296, CurrentContextTokens: 100000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, !dHeavy.ShouldRotate || dHeavy.Reason != "cost_optimal_uncertain_zone", "heavy uncertain zone: got %+v, want rotate (cost_optimal_uncertain_zone)", dHeavy)
		dClose := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 296, CurrentContextTokens: 40000, EstSeedTokens: 24000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, dClose.ShouldRotate || dClose.Reason != "cache_likely_warm", "cost-unfavorable uncertain zone: got %+v, want keep (cache_likely_warm)", dClose)
	})
	t.Run("manual ttl skips stale profile uncertain zone", func(t *testing.T) {
		d := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 296, CurrentContextTokens: 100000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, ManualTTLSec: 1800, AutoRotateEnabled: true})
		tbFailIf(t, d.ShouldRotate || d.Reason != "cache_likely_warm" || d.TTLSource != TTLSourceManual || d.EffectiveTTLSec != 1800, "manual ttl inside stale uncertain zone: got %+v, want keep (cache_likely_warm, manual, 1800)", d)
	})
	t.Run("response 1h ttl skips stale profile uncertain zone", func(t *testing.T) {
		d := DecideRotation(RotationInput{Profile: bracketed, IdleSec: 296, CurrentContextTokens: 100000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, SessionCacheTTLSec: 3600, AutoRotateEnabled: true})
		tbFailIf(t, d.ShouldRotate || d.Reason != "cache_hot_response_ttl" || d.TTLSource != TTLSourceResponse1h || d.EffectiveTTLSec != 3600, "response 1h ttl inside stale uncertain zone: got %+v, want keep (cache_hot_response_ttl, response_1h, 3600)", d)
	})
	t.Run("unknown profile falls back to fallbackTTLSec", func(t *testing.T) {
		unknown := Profile{Status: StatusUnknown}
		dKeep := DecideRotation(RotationInput{Profile: unknown, IdleSec: 120, CurrentContextTokens: 60000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, dKeep.ShouldRotate || dKeep.EffectiveTTLSec != 300, "unknown keep: got %+v, want keep with effectiveTTL=300", dKeep)
		dRot := DecideRotation(RotationInput{Profile: unknown, IdleSec: 305, CurrentContextTokens: 60000, EstSeedTokens: 5000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, !dRot.ShouldRotate || dRot.EffectiveTTLSec != 300, "unknown rotate: got %+v, want rotate with effectiveTTL=300", dRot)
	})
	t.Run("unlearned profile skips rotation on moderate context to break 1h-TTL deadlock", func(t *testing.T) {
		unknown := Profile{Status: StatusUnknown}
		d := DecideRotation(RotationInput{Profile: unknown, IdleSec: 360, CurrentContextTokens: 30000, EstSeedTokens: 18000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
		tbFailIf(t, d.ShouldRotate || d.Reason != "insufficient_token_savings", "expected keep to observe real TTL, got %+v", d)
	})
}
func TestZeroHitMissesNeverCollapseTTLOrOverwriteUnsupported(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	passiveMisses := []Observation{{Source: SourcePassive, IdleSec: 10, Hit: false, ObservedAt: now.Add(-3 * time.Minute)}, {Source: SourcePassive, IdleSec: 12, Hit: false, ObservedAt: now.Add(-2 * time.Minute)}, {Source: SourcePassive, IdleSec: 15, Hit: false, ObservedAt: now.Add(-1 * time.Minute)}}
	p := RecomputeProfile(passiveMisses, now)
	tbFailIf(t, p.Status != StatusUnsupported || p.EstimatedTTLSec != 0, "expected unsupported/0 on repeated short passive misses, got %+v", p)
	tbGotEq(t, EffectiveTTL(p, 300), 300, "EffectiveTTL(unsupported) = %d, want 300")
	probeThenPassive := []Observation{{Source: SourceProbe, IdleSec: 15, Hit: false, ObservedAt: now.Add(-10 * time.Minute)}, {Source: SourcePassive, IdleSec: 120, Hit: false, ObservedAt: now.Add(-1 * time.Minute)}}
	p2 := RecomputeProfile(probeThenPassive, now)
	tbFailIf(t, p2.Status != StatusUnsupported || p2.EstimatedTTLSec != 0, "probe smoke miss + passive miss overwrote unsupported: %+v", p2)
	singleMiss := RecomputeProfile([]Observation{{Source: SourcePassive, IdleSec: 10, Hit: false, ObservedAt: now}}, now)
	tbFailIf(t, singleMiss.EstimatedTTLSec != 0, "single 0-hit miss EstimatedTTLSec = %d, want 0", singleMiss.EstimatedTTLSec)
	tbGotEq(t, EffectiveTTL(singleMiss, 300), 300, "single 0-hit miss EffectiveTTL = %d, want 300")
	usable, _, _ := ClassifyHit(3000, 3200, 0, 0, true)
	tbFailIf(t, usable, "expected zero cacheRead/cacheWrite below 4096 to be unusable")
	usableWithWrite, hitWithWrite, _ := ClassifyHit(3000, 3200, 0, 3200, true)
	tbFailIf(t, !usableWithWrite || hitWithWrite, "expected cacheWrite>0 with cacheRead=0 to be usable MISS, got usable=%v hit=%v", usableWithWrite, hitWithWrite)
}
func TestRecomputeProfileSporadicShortMissesVsLongerHit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)

	t.Run("unbracketed agy neon with short hit preserves prior TTL instead of collapsing to 33s", func(t *testing.T) {
		target := NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
		obs := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 174, Hit: false, ContextTokens: 52613, ObservedAt: now.Add(-36 * time.Hour)},
			{Source: SourcePassive, SessionID: "s1", IdleSec: 33, Hit: true, ContextTokens: 55945, CacheReadTokens: 53245, ObservedAt: now.Add(-35 * time.Hour)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 1248, Hit: false, ContextTokens: 65214, ObservedAt: now.Add(-30 * time.Hour)},
			{Source: SourcePassive, SessionID: "s3", IdleSec: 1, Hit: true, ContextTokens: 66846, CacheReadTokens: 64470, ObservedAt: now.Add(-15 * time.Hour)},
			{Source: SourcePassive, SessionID: "s1", IdleSec: 22, Hit: false, ContextTokens: 54223, ObservedAt: now.Add(-9 * time.Hour)},
		}
		p := RecomputeProfileForTarget(target, obs, now)
		tbFailIf(t, p.LowerBoundSec != 33 || p.UpperBoundSec != 0, "got bounds [%d, %d], want [33, 0]", p.LowerBoundSec, p.UpperBoundSec)
		tbFailIf(t, p.EstimatedTTLSec != DefaultLongPriorTTLSec, "EstimatedTTLSec = %d, want %d (must not collapse to 33s)", p.EstimatedTTLSec, DefaultLongPriorTTLSec)
	})

	t.Run("sporadic 22s miss followed by 576s hit does not collapse TTL", func(t *testing.T) {
		obs := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 33, Hit: true, ContextTokens: 55000, CacheReadTokens: 52000, ObservedAt: now.Add(-20 * time.Minute)},
			{Source: SourcePassive, SessionID: "s1", IdleSec: 22, Hit: false, ContextTokens: 54000, ObservedAt: now.Add(-15 * time.Minute)},
			{Source: SourcePassive, SessionID: "s1", IdleSec: 576, Hit: true, ContextTokens: 62000, CacheReadTokens: 60639, ObservedAt: now.Add(-5 * time.Minute)},
		}
		p := RecomputeProfile(obs, now)
		tbFailIf(t, p.LowerBoundSec != 576 || p.UpperBoundSec != 0 || p.EstimatedTTLSec != 576, "got %+v, want lower=576 upper=0 est=576", p)
	})

	t.Run("multiple prior sporadic misses across sessions contradicted by newer 576s hit", func(t *testing.T) {
		obs := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 22, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-50 * time.Minute)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 180, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-40 * time.Minute)},
			{Source: SourcePassive, SessionID: "s3", IdleSec: 350, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-30 * time.Minute)},
			{Source: SourcePassive, SessionID: "s4", IdleSec: 576, Hit: true, ContextTokens: 62000, CacheReadTokens: 60639, ObservedAt: now.Add(-5 * time.Minute)},
		}
		p := RecomputeProfile(obs, now)
		tbFailIf(t, p.LowerBoundSec != 576 || p.UpperBoundSec != 0, "contradicted prior misses must not collapse LowerBoundSec: %+v", p)
		tbFailIf(t, p.EstimatedTTLSec < 576, "EstimatedTTLSec = %d, want >= 576", p.EstimatedTTLSec)
	})

	t.Run("single-session newer sporadic misses do not collapse established lower bound", func(t *testing.T) {
		obs := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 576, Hit: true, ContextTokens: 62000, CacheReadTokens: 60639, ObservedAt: now.Add(-30 * time.Minute)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 22, Hit: false, ContextTokens: 54000, ObservedAt: now.Add(-15 * time.Minute)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 180, Hit: false, ContextTokens: 54000, ObservedAt: now.Add(-10 * time.Minute)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 350, Hit: false, ContextTokens: 54000, ObservedAt: now.Add(-5 * time.Minute)},
		}
		p := RecomputeProfile(obs, now)
		tbFailIf(t, p.LowerBoundSec != 576 || p.UpperBoundSec != 0, "single-session sporadic misses must not collapse LowerBoundSec: %+v", p)
	})

	t.Run("corroborating newer multi-session misses still detect genuine TTL decay", func(t *testing.T) {
		obs := []Observation{
			{Source: SourcePassive, SessionID: "s0", IdleSec: 600, Hit: true, ContextTokens: 60000, CacheReadTokens: 55000, ObservedAt: now.Add(-20 * 24 * time.Hour)},
			{Source: SourcePassive, SessionID: "s1", IdleSec: 150, Hit: true, ContextTokens: 60000, CacheReadTokens: 55000, ObservedAt: now.Add(-90 * time.Minute)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 210, Hit: false, ContextTokens: 60000, ObservedAt: now.Add(-60 * time.Minute)},
			{Source: SourcePassive, SessionID: "s3", IdleSec: 240, Hit: false, ContextTokens: 60000, ObservedAt: now.Add(-30 * time.Minute)},
		}
		p := RecomputeProfile(obs, now)
		tbFailIf(t, p.LowerBoundSec != 150, "LowerBoundSec = %d, want 150 after genuine multi-session decay", p.LowerBoundSec)
		tbFailIf(t, p.UpperBoundSec != 240, "UpperBoundSec = %d, want 240", p.UpperBoundSec)
		tbFailIf(t, p.EstimatedTTLSec < 150 || p.EstimatedTTLSec > 240, "EstimatedTTLSec = %d, want in [150, 240]", p.EstimatedTTLSec)
	})
}

func TestClassifyHitWithPriorGemini4FloorAndTrailingRecompute(t *testing.T) {
	t.Parallel()
	gem4Prior := LookupPrior(NormalizeTarget("agy", "google", "gemini-4-neon-medium", ""))
	// Below 4096 MinCacheTokens -> unusable.
	usable, _, _ := ClassifyHitWithPrior(gem4Prior, 3500, 3800, 1500, 0, true)
	tbFailIf(t, usable, "expected <4096 tokens on Gemini 4 to be unusable")

	// 4200 tokens with 1000 cacheRead: raw ratio 0.238 (<0.35), but after subtracting 2050 trailing tokens: 1000/2150 = 0.465 >= 0.35 (hit!).
	usable, hit, ratio := ClassifyHitWithPrior(gem4Prior, 4200, 4500, 1000, 0, true)
	tbFailIf(t, !usable || !hit || ratio < 0.45 || ratio > 0.48, "expected Gemini 4 trailing-adjusted hit (~0.465), got usable=%v hit=%v ratio=%.4f", usable, hit, ratio)
}

func TestRecomputeProfileForTargetDoesNotInflateFromSmokeHit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	target := NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	obs := []Observation{{Source: SourceProbe, IdleSec: 15, Hit: true, ContextTokens: 7000, CacheReadTokens: 4500, ObservedAt: now}}
	p := RecomputeProfileForTarget(target, obs, now)
	tbFailIf(t, p.EstimatedTTLSec != 15, "15s smoke hit must not inflate EstimatedTTLSec to prior 3600s, got %+v", p)
}

func TestDecideRotationRequestStartAnchorAndAmortization(t *testing.T) {
	t.Parallel()
	claudeTarget := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	// At IdleSec=290 with Claude request_start safety buffer (+15s => 305s >= 300s), should rotate.
	decClaude := DecideRotation(RotationInput{
		Target: claudeTarget, IdleSec: 290, CurrentContextTokens: 80000, EstSeedTokens: 15000,
		MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true,
	})
	tbFailIf(t, !decClaude.ShouldRotate || decClaude.Reason != "cache_expired",
		"expected Claude request_start safety buffer to trigger cache_expired at 290s, got %+v", decClaude)

	// Same IdleSec=290 on response_end target stays warm.
	gemTarget := NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", "")
	decGem := DecideRotation(RotationInput{
		Target: gemTarget, IdleSec: 290, CurrentContextTokens: 80000, EstSeedTokens: 15000,
		MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true,
	})
	tbFailIf(t, decGem.ShouldRotate, "expected response_end target to stay warm at 290s, got %+v", decGem)

	// Amortization over expected remaining turns: 1-turn horizon keeps, 6-turn horizon rotates.
	bracketed := Profile{Status: StatusProbed, LowerBoundSec: 240, UpperBoundSec: 360, EstimatedTTLSec: 300, Confidence: 0.85}
	dec1Turn := DecideRotation(RotationInput{
		Profile: bracketed, IdleSec: 296, CurrentContextTokens: 40000, EstSeedTokens: 24000,
		MinRotateTokens: 24000, FallbackTTLSec: 300, ExpectedRemainingTurns: 1, AutoRotateEnabled: true,
	})
	tbFailIf(t, dec1Turn.ShouldRotate, "expected 1-turn horizon to keep, got %+v", dec1Turn)
	dec6Turns := DecideRotation(RotationInput{
		Profile: bracketed, IdleSec: 296, CurrentContextTokens: 40000, EstSeedTokens: 24000,
		MinRotateTokens: 24000, FallbackTTLSec: 300, ExpectedRemainingTurns: 6, AutoRotateEnabled: true,
	})
	tbFailIf(t, !dec6Turns.ShouldRotate || dec6Turns.Reason != "cost_optimal_uncertain_zone",
		"expected 6-turn amortized horizon to rotate, got %+v", dec6Turns)
}

func TestRecomputeProfileForTargetLogSpaceAndOvernightMissMonotonicity(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	t.Run("gemini-4-neon-medium overnight misses stay <= prior 3600s", func(t *testing.T) {
		target := NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
		hitsOnly := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 120, Hit: true, ContextTokens: 50000, ObservedAt: now.Add(-48 * time.Hour)},
			{Source: SourcePassive, SessionID: "s1", IdleSec: 998, Hit: true, ContextTokens: 50000, ObservedAt: now.Add(-36 * time.Hour)},
		}
		pBefore := RecomputeProfileForTarget(target, hitsOnly, now)
		obs := append(append([]Observation(nil), hitsOnly...),
			Observation{Source: SourcePassive, SessionID: "s2", IdleSec: 15588, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-24 * time.Hour)},
			Observation{Source: SourcePassive, SessionID: "s3", IdleSec: 27616, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-18 * time.Hour)},
			Observation{Source: SourcePassive, SessionID: "s4", IdleSec: 79414, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-6 * time.Hour)},
			Observation{Source: SourcePassive, SessionID: "s5", IdleSec: 130094, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-2 * time.Hour)},
		)
		pAfter := RecomputeProfileForTarget(target, obs, now)
		tbFailIf(t, pAfter.LowerBoundSec != 998 || pAfter.UpperBoundSec != 27616,
			"unexpected bounds: %+v", pAfter)
		tbFailIf(t, pAfter.EstimatedTTLSec > 3600,
			"gemini-4-neon-medium EstimatedTTLSec = %d, want <= 3600 (before=%d)", pAfter.EstimatedTTLSec, pBefore.EstimatedTTLSec)
		tbFailIf(t, pAfter.EstimatedTTLSec > pBefore.EstimatedTTLSec,
			"adding overnight misses raised EstimatedTTLSec from %d to %d", pBefore.EstimatedTTLSec, pAfter.EstimatedTTLSec)
	})

	t.Run("gemini-helium-medium overnight misses stay <= prior 300s", func(t *testing.T) {
		target := NormalizeTarget("agy", "google", "gemini-helium-medium", "")
		hitsOnly := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 60, Hit: true, ContextTokens: 50000, ObservedAt: now.Add(-24 * time.Hour)},
			{Source: SourcePassive, SessionID: "s1", IdleSec: 182, Hit: true, ContextTokens: 50000, ObservedAt: now.Add(-18 * time.Hour)},
		}
		pBefore := RecomputeProfileForTarget(target, hitsOnly, now)
		obs := append(append([]Observation(nil), hitsOnly...),
			Observation{Source: SourcePassive, SessionID: "s2", IdleSec: 617, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-12 * time.Hour)},
			Observation{Source: SourcePassive, SessionID: "s3", IdleSec: 43147, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-6 * time.Hour)},
			Observation{Source: SourcePassive, SessionID: "s4", IdleSec: 43325, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-2 * time.Hour)},
		)
		pAfter := RecomputeProfileForTarget(target, obs, now)
		tbFailIf(t, pAfter.LowerBoundSec != 182 || pAfter.UpperBoundSec != 43147,
			"unexpected bounds: %+v", pAfter)
		tbFailIf(t, pAfter.EstimatedTTLSec > 300,
			"gemini-helium-medium EstimatedTTLSec = %d, want <= 300 (before=%d)", pAfter.EstimatedTTLSec, pBefore.EstimatedTTLSec)
		tbFailIf(t, pAfter.EstimatedTTLSec > pBefore.EstimatedTTLSec,
			"adding overnight misses raised EstimatedTTLSec from %d to %d", pBefore.EstimatedTTLSec, pAfter.EstimatedTTLSec)
	})

	t.Run("unknown prior caps wide overnight passive interval at 2x lowerBound", func(t *testing.T) {
		target := NormalizeTarget("custom", "example.com", "custom-model-x", "")
		obs := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 600, Hit: true, ContextTokens: 50000, ObservedAt: now.Add(-24 * time.Hour)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 43200, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-2 * time.Hour)},
			{Source: SourcePassive, SessionID: "s3", IdleSec: 86400, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-1 * time.Hour)},
		}
		p := RecomputeProfileForTarget(target, obs, now)
		tbFailIf(t, p.LowerBoundSec != 600 || p.UpperBoundSec != 86400, "unexpected bounds: %+v", p)
		tbFailIf(t, p.EstimatedTTLSec > 1200, "EstimatedTTLSec = %d, want <= 1200 (2x lowerBound)", p.EstimatedTTLSec)
	})

	t.Run("narrow bracket stays close to geometric midpoint", func(t *testing.T) {
		obs := []Observation{
			{Source: SourcePassive, SessionID: "s1", IdleSec: 240, Hit: true, ContextTokens: 50000, ObservedAt: now.Add(-2 * time.Hour)},
			{Source: SourcePassive, SessionID: "s2", IdleSec: 240, Hit: true, ContextTokens: 50000, ObservedAt: now.Add(-100 * time.Minute)},
			{Source: SourcePassive, SessionID: "s3", IdleSec: 360, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-90 * time.Minute)},
			{Source: SourcePassive, SessionID: "s4", IdleSec: 360, Hit: false, ContextTokens: 50000, ObservedAt: now.Add(-1 * time.Hour)},
		}
		p := RecomputeProfile(obs, now)
		tbFailIf(t, p.LowerBoundSec != 240 || p.UpperBoundSec != 360, "unexpected bounds: %+v", p)
		tbFailIf(t, p.EstimatedTTLSec < 285 || p.EstimatedTTLSec > 315, "narrow bracket EstimatedTTLSec = %d, want in [285, 315]", p.EstimatedTTLSec)
	})
}

func TestHitProbabilityLogScaleMatchesFitLogisticMidpoint(t *testing.T) {
	t.Parallel()

	t.Run("26h overnight miss does not flatten 28m46s/1h hit probability below threshold", func(t *testing.T) {
		// Exact screenshot scenario: agy / google / gemini-4-neon-medium,
		// 93.2K -> ~41K, Idle 28m46s (1726s) / TTL 1h (3600s), overnight miss ~26h (93655s).
		prof := Profile{
			Status:          StatusLearning,
			LowerBoundSec:   998,
			UpperBoundSec:   93655,
			EstimatedTTLSec: 3600,
			Confidence:      0.25,
		}
		idleSec := 28*60 + 46
		prob := HitProbability(prof, idleSec, 300)
		tbFailIf(t, prob <= uncertainRotateProb, "HitProbability(1726s) = %.4f, want > %.2f (previously mispredicted ~0.52 in linear scale)", prob, uncertainRotateProb)
		tbFailIf(t, prob < 0.62 || prob > 0.70, "HitProbability(1726s) = %.4f, want ~0.656 in log-time scale", prob)

		// Verify exact midpoint property in log space.
		pMid := HitProbability(prof, 3600, 300)
		tbFailIf(t, math.Abs(pMid-0.5) > 1e-6, "HitProbability(3600s) = %.6f, want 0.5", pMid)

		// Verify DecideRotation does not prematurely trigger cost_optimal_uncertain_zone.
		target := NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
		dec := DecideRotation(RotationInput{
			Target:               target,
			Profile:              prof,
			IdleSec:              idleSec,
			CurrentContextTokens: 93200,
			EstSeedTokens:        41000,
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
			AutoRotateEnabled:    true,
		})
		tbFailIf(t, dec.ShouldRotate, "expected keep at 28m46s / 1h with ~26h upper bound, got %+v", dec)
		tbFailIf(t, dec.Reason != "cache_likely_warm", "got reason %q, want cache_likely_warm", dec.Reason)
	})

	t.Run("week-wide overnight upper bound stays well above threshold", func(t *testing.T) {
		prof := Profile{
			Status:          StatusLearning,
			LowerBoundSec:   998,
			UpperBoundSec:   7 * 24 * 3600,
			EstimatedTTLSec: 3600,
		}
		prob := HitProbability(prof, 1726, 300)
		tbFailIf(t, prob <= uncertainRotateProb, "week-wide HitProbability(1726s) = %.4f, want > %.2f", prob, uncertainRotateProb)
	})

	t.Run("zero EstimatedTTLSec falls back to geometric midpoint", func(t *testing.T) {
		prof := Profile{
			Status:          StatusLearning,
			LowerBoundSec:   1000,
			UpperBoundSec:   9000,
			EstimatedTTLSec: 0,
		}
		geoMid := int(math.Round(math.Sqrt(1000.0 * 9000.0))) // 3000s, not linear 5000s
		pGeo := HitProbability(prof, geoMid, 300)
		tbFailIf(t, math.Abs(pGeo-0.5) > 1e-3, "HitProbability(geometric midpoint %ds) = %.6f, want ~0.5", geoMid, pGeo)
	})

	t.Run("equal bounds fall back safely without NaN or Inf", func(t *testing.T) {
		prof := Profile{
			Status:          StatusProbed,
			LowerBoundSec:   3600,
			UpperBoundSec:   3600,
			EstimatedTTLSec: 3600,
		}
		prob := HitProbability(prof, 1726, 300)
		tbFailIf(t, math.IsNaN(prob) || math.IsInf(prob, 0) || prob < 0 || prob > 1, "invalid prob for equal bounds: %v", prob)
	})

	t.Run("strict monotonicity across idle range with wide bounds", func(t *testing.T) {
		prof := Profile{
			Status:          StatusLearning,
			LowerBoundSec:   998,
			UpperBoundSec:   93655,
			EstimatedTTLSec: 3600,
		}
		prev := HitProbability(prof, 0, 300)
		tbFailIf(t, prev != 1.0, "HitProbability(0) = %.4f, want 1.0", prev)
		for _, idle := range []int{1, 60, 600, 1726, 3600, 7200, 43200, 93655, 200000} {
			cur := HitProbability(prof, idle, 300)
			tbFailIf(t, !(cur < prev && cur > 0), "not strictly decreasing at %ds: prev=%.6f cur=%.6f", idle, prev, cur)
			prev = cur
		}
	})
}

func TestGeometricMidpointAndEffectiveTTLFallback(t *testing.T) {
	t.Parallel()
	tbGotEq(t, geometricMidpoint(1000, 9000), 3000, "geometricMidpoint(1000, 9000) = %d, want 3000")
	tbGotEq(t, geometricMidpoint(998, 93655), 9668, "geometricMidpoint(998, 93655) = %d, want 9668")
	tbGotEq(t, geometricMidpoint(100, 100), 100, "geometricMidpoint(100, 100) = %d, want 100")
	tbGotEq(t, geometricMidpoint(0, 300), 300, "geometricMidpoint(0, 300) = %d, want 300")
	tbGotEq(t, geometricMidpoint(0, 0), 0, "geometricMidpoint(0, 0) = %d, want 0")

	// When EstimatedTTLSec <= 0 on a wide bracket, EffectiveTTL uses geometric midpoint (9668), not linear (47326).
	prof := Profile{Status: StatusLearning, LowerBoundSec: 998, UpperBoundSec: 93655, EstimatedTTLSec: 0}
	tbGotEq(t, EffectiveTTL(prof, 300), 9668, "EffectiveTTL(wide unestimated) = %d, want 9668")
}

func TestComputeConfidenceLogScale(t *testing.T) {
	t.Parallel()
	items := []weightedObs{{idleSec: 240, weight: 2.0, hit: true}, {idleSec: 360, weight: 2.0, hit: false}}
	// Narrow bracket [240, 360] -> relGap = ln(1.5) ≈ 0.4055, tightness ≈ 0.5522.
	narrow := computeConfidence(items, 4.0, 240, 360, 300, true)
	tbFailIf(t, narrow < 0.50 || narrow > 0.56, "narrow confidence = %.4f, want in [0.50, 0.56]", narrow)

	// Same 1.5x ratio at 1h scale [2400, 3600] -> identical log-scale confidence.
	narrow1h := computeConfidence(items, 4.0, 2400, 3600, 3000, true)
	tbFailIf(t, math.Abs(narrow1h-narrow) > 1e-6, "log-scale confidence not scale-invariant: %.6f vs %.6f", narrow1h, narrow)

	// Wide overnight bracket [998, 93655] -> lower than narrow, but not crushed to linear floor (~0.18).
	wide := computeConfidence(items, 4.0, 998, 93655, 3600, false)
	tbFailIf(t, !(wide < narrow && wide > 0.22), "wide confidence = %.4f, want in (0.22, %.4f)", wide, narrow)
}
