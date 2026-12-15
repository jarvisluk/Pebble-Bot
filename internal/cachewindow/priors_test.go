package cachewindow

import (
	"testing"
	"time"
)

func TestLookupPrior(t *testing.T) {
	cases := []struct {
		name      string
		target    Target
		wantTTL   int
		wantFound bool
	}{
		{
			name:      "codex native 1h",
			target:    NormalizeTarget("codex", "openai", "gpt-5.4", ""),
			wantTTL:   3600,
			wantFound: true,
		},
		{
			name:      "claude default 5m",
			target:    NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "opencode deepseek 1h",
			target:    NormalizeTarget("opencode", "deepseek", "deepseek-chat", ""),
			wantTTL:   3600,
			wantFound: true,
		},
		{
			name:      "pi google gemini 5m",
			target:    NormalizeTarget("pi", "google", "gemini-2.5-pro", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "pi gemini-4-neon does not hit agy override",
			target:    NormalizeTarget("pi", "google", "gemini-4-neon", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "opencode gemini-4-neon does not hit agy override",
			target:    NormalizeTarget("opencode", "google", "gemini-4-neon-medium", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "agy gemini-4-neon-medium 1h",
			target:    NormalizeTarget("agy", "google", "gemini-4-neon-medium", ""),
			wantTTL:   3600,
			wantFound: true,
		},
		{
			name:      "agy gemini-4-neon-medium inferred provider 1h",
			target:    Target{Harness: "agy", Model: "gemini-4-neon-medium"},
			wantTTL:   3600,
			wantFound: true,
		},
		{
			name:      "agy gemini-pro-orchestrator 10m",
			target:    NormalizeTarget("agy", "gemini", "gemini-pro-orchestrator", ""),
			wantTTL:   600,
			wantFound: true,
		},
		{
			name:      "agy gemini-4-hydrogen-medium 5m",
			target:    NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "agy gemini-flash-worker-agy 5m",
			target:    NormalizeTarget("agy", "google", "gemini-flash-worker-agy", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "agy gemini-3.8-flash 5m",
			target:    NormalizeTarget("agy", "google", "gemini-3.8-flash", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "agy deepseek keeps 1h",
			target:    NormalizeTarget("agy", "deepseek", "deepseek-chat", ""),
			wantTTL:   3600,
			wantFound: true,
		},
		{
			name:      "grok keeps 5m",
			target:    NormalizeTarget("grok", "", "grok-3", ""),
			wantTTL:   300,
			wantFound: true,
		},
		{
			name:      "unknown fallback",
			target:    NormalizeTarget("custom", "mystery", "foo-1", ""),
			wantTTL:   0,
			wantFound: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := LookupPrior(tc.target)
			if p.Known != tc.wantFound {
				t.Fatalf("Known=%v, want %v (prior=%+v)", p.Known, tc.wantFound, p)
			}
			if p.Known && p.TTLSec != tc.wantTTL {
				t.Fatalf("TTLSec=%d, want %d", p.TTLSec, tc.wantTTL)
			}
			if p.ReadCostFactor <= 0 || p.WriteCostFactor < 1.0 {
				t.Fatalf("invalid cost factors: %+v", p)
			}
		})
	}

	agyNeon := LookupPrior(NormalizeTarget("agy", "google", "gemini-4-neon-medium", ""))
	if agyNeon.ReadCostFactor != 0.25 || agyNeon.WriteCostFactor != 1.00 || agyNeon.Write1hCostFactor != 1.00 || !agyNeon.TelemetrySupported || !agyNeon.Known {
		t.Fatalf("unexpected agy neon prior fields: %+v", agyNeon)
	}
}

func TestResolveTTLPriorityChain(t *testing.T) {
	codexTarget := NormalizeTarget("codex", "openai", "gpt-5.4", "")
	claudeTarget := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	unknownTarget := NormalizeTarget("custom", "unknown", "m1", "")

	res := ResolveTTL(ResolveTTLInput{
		Target:             claudeTarget,
		SessionCacheTTLSec: 3600,
		ManualTTLSec:       600,
		Profile:            Profile{Status: StatusProbed, EstimatedTTLSec: 300},
		FallbackTTLSec:     300,
	})
	if res.TTLSec != 3600 || res.Source != TTLSourceResponse1h {
		t.Fatalf("expected response_1h 3600s, got %+v", res)
	}

	res = ResolveTTL(ResolveTTLInput{
		Target:         claudeTarget,
		ManualTTLSec:   900,
		Profile:        Profile{Status: StatusProbed, EstimatedTTLSec: 300},
		FallbackTTLSec: 300,
	})
	if res.TTLSec != 900 || res.Source != TTLSourceManual {
		t.Fatalf("expected manual 900s, got %+v", res)
	}

	res = ResolveTTL(ResolveTTLInput{
		Target:         claudeTarget,
		Profile:        Profile{Status: StatusProbed, LowerBoundSec: 310, UpperBoundSec: 330, EstimatedTTLSec: 310},
		FallbackTTLSec: 300,
	})
	if res.TTLSec != 310 || res.Source != TTLSourceProbed {
		t.Fatalf("expected probed 310s, got %+v", res)
	}

	res = ResolveTTL(ResolveTTLInput{
		Target:         codexTarget,
		FallbackTTLSec: 300,
	})
	if res.TTLSec != 3600 || res.Source != TTLSourcePrior {
		t.Fatalf("expected prior 3600s for codex, got %+v", res)
	}

	res = ResolveTTL(ResolveTTLInput{
		Target:         unknownTarget,
		FallbackTTLSec: 420,
	})
	if res.TTLSec != 420 || res.Source != TTLSourceFallback {
		t.Fatalf("expected fallback 420s, got %+v", res)
	}
}

func TestRecomputeProfileAntiNoiseAndStaleness(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	obsSingleSession := []Observation{
		{Source: SourcePassive, SessionID: "s1", IdleSec: 120, Hit: true, ContextTokens: 30000, CacheReadTokens: 25000, ObservedAt: now.Add(-10 * time.Minute)},
		{Source: SourcePassive, SessionID: "s1", IdleSec: 400, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-5 * time.Minute)},
	}
	p1 := RecomputeProfile(obsSingleSession, now)
	if p1.LowerBoundSec != 120 || p1.UpperBoundSec != 0 {
		t.Fatalf("single session miss should not tighten UpperBoundSec: %+v", p1)
	}

	obsTwoSessions := append(obsSingleSession,
		Observation{Source: SourcePassive, SessionID: "s2", IdleSec: 420, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-1 * time.Minute)},
	)
	p2 := RecomputeProfile(obsTwoSessions, now)
	if p2.LowerBoundSec != 120 || p2.UpperBoundSec != 420 {
		t.Fatalf("two distinct sessions should tighten UpperBoundSec to 420: %+v", p2)
	}

	staleUnsupportedObs := []Observation{
		{Source: SourcePassive, SessionID: "s1", IdleSec: 15, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-10 * 24 * time.Hour)},
		{Source: SourcePassive, SessionID: "s2", IdleSec: 20, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-9 * 24 * time.Hour)},
		{Source: SourcePassive, SessionID: "s3", IdleSec: 25, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-8 * 24 * time.Hour)},
	}
	pStale := RecomputeProfile(staleUnsupportedObs, now)
	if pStale.Status == StatusUnsupported {
		t.Fatalf("short misses older than 7d should not keep StatusUnsupported: %+v", pStale)
	}
}

func TestDecideRotationWarmBloatExploreAndMidTaskGuard(t *testing.T) {
	claudeTarget := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")

	dec1h := DecideRotation(RotationInput{
		Target:               claudeTarget,
		IdleSec:              1200,
		CurrentContextTokens: 80000,
		EstSeedTokens:        15000,
		MinRotateTokens:      24000,
		SessionCacheTTLSec:   3600,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
	})
	if dec1h.ShouldRotate || dec1h.EffectiveTTLSec != 3600 || dec1h.TTLSource != TTLSourceResponse1h {
		t.Fatalf("1h cache should stay warm at 1200s: %+v", dec1h)
	}

	decExplore := DecideRotation(RotationInput{
		Target:               claudeTarget,
		IdleSec:              450,
		CurrentContextTokens: 45000,
		EstSeedTokens:        15000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
		ExplorationDue:       true,
	})
	if decExplore.ShouldRotate || decExplore.Reason != "skipped_for_ttl_exploration" {
		t.Fatalf("expected skipped_for_ttl_exploration, got %+v", decExplore)
	}

	probed300 := Profile{Status: StatusProbed, LowerBoundSec: 300, UpperBoundSec: 320, EstimatedTTLSec: 300}
	decMidTask := DecideRotation(RotationInput{
		Target:               claudeTarget,
		Profile:              probed300,
		IdleSec:              360,
		CurrentContextTokens: 42000,
		EstSeedTokens:        20000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
		ShortFollowUpGuard:   true,
	})
	if decMidTask.ShouldRotate || decMidTask.Reason != "insufficient_token_savings" {
		t.Fatalf("short follow-up within 1.5x TTL with 2.1x ratio should be guarded: %+v", decMidTask)
	}
	decNoGuard := DecideRotation(RotationInput{
		Target:               claudeTarget,
		Profile:              probed300,
		IdleSec:              360,
		CurrentContextTokens: 42000,
		EstSeedTokens:        20000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
		ShortFollowUpGuard:   false,
	})
	if !decNoGuard.ShouldRotate {
		t.Fatalf("same input without short-follow-up guard should rotate: %+v", decNoGuard)
	}

	decWarmBloat := DecideRotation(RotationInput{
		Target:               claudeTarget,
		IdleSec:              30,
		CurrentContextTokens: 160000,
		ContextWindowTokens:  300000,
		EstSeedTokens:        15000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
		WarmBloatRotate:      true,
		SupportsCompact:      false,
	})
	if !decWarmBloat.ShouldRotate || decWarmBloat.Reason != "warm_bloat_cost" {
		t.Fatalf("expected warm_bloat_cost when compact unsupported and stale bloat high: %+v", decWarmBloat)
	}

	decWarmCompactHealthy := DecideRotation(RotationInput{
		Target:               claudeTarget,
		IdleSec:              30,
		CurrentContextTokens: 160000,
		ContextWindowTokens:  300000,
		EstSeedTokens:        15000,
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
		WarmBloatRotate:      true,
		SupportsCompact:      true,
		CompactLowGain:       false,
	})
	if decWarmCompactHealthy.ShouldRotate {
		t.Fatalf("should prefer native /compact when healthy instead of warm_bloat_rotate: %+v", decWarmCompactHealthy)
	}
}
