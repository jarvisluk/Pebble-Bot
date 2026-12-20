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
		{name: "codex native 1h", target: NormalizeTarget("codex", "openai", "gpt-5.4", ""), wantTTL: 3600, wantFound: true}, {name: "claude default 5m", target: NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", ""), wantTTL: 300, wantFound: true}, {name: "opencode deepseek 1h", target: NormalizeTarget("opencode", "deepseek", "deepseek-chat", ""), wantTTL: 3600, wantFound: true}, {name: "pi google gemini 5m", target: NormalizeTarget("pi", "google", "gemini-2.5-pro", ""), wantTTL: 300, wantFound: true},
		{name: "pi gemini-4-neon gets 1h prior without agy gate", target: NormalizeTarget("pi", "google", "gemini-4-neon", ""), wantTTL: 3600, wantFound: true}, {name: "opencode gemini-4-neon gets 1h prior without agy gate", target: NormalizeTarget("opencode", "google", "gemini-4-neon-medium", ""), wantTTL: 3600, wantFound: true}, {name: "agy gemini-4-neon-medium 1h", target: NormalizeTarget("agy", "google", "gemini-4-neon-medium", ""), wantTTL: 3600, wantFound: true}, {name: "agy gemini-4-neon-medium inferred provider 1h", target: Target{Harness: "agy", Model: "gemini-4-neon-medium"}, wantTTL: 3600, wantFound: true},
		{name: "agy gemini-pro-orchestrator 10m", target: NormalizeTarget("agy", "gemini", "gemini-pro-orchestrator", ""), wantTTL: 600, wantFound: true}, {name: "agy gemini-4-hydrogen-medium 5m", target: NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", ""), wantTTL: 300, wantFound: true}, {name: "agy gemini-flash-worker-agy 5m", target: NormalizeTarget("agy", "google", "gemini-flash-worker-agy", ""), wantTTL: 300, wantFound: true}, {name: "agy gemini-3.8-flash 5m", target: NormalizeTarget("agy", "google", "gemini-3.8-flash", ""), wantTTL: 300, wantFound: true},
		{name: "agy deepseek keeps 1h", target: NormalizeTarget("agy", "deepseek", "deepseek-chat", ""), wantTTL: 3600, wantFound: true}, {name: "grok keeps 5m", target: NormalizeTarget("grok", "", "grok-3", ""), wantTTL: 300, wantFound: true}, {name: "unknown fallback", target: NormalizeTarget("custom", "mystery", "foo-1", ""), wantTTL: 0, wantFound: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := LookupPrior(tc.target)
			tbFailIf(t, p.Known != tc.wantFound, "Known=%v, want %v (prior=%+v)", p.Known, tc.wantFound, p)
			if p.Known && p.TTLSec != tc.wantTTL {
				t.Fatalf("TTLSec=%d, want %d", p.TTLSec, tc.wantTTL)
			}
			tbFailIf(t, p.ReadCostFactor <= 0 || p.WriteCostFactor < 1.0, "invalid cost factors: %+v", p)
		})
	}
	agyNeon := LookupPrior(NormalizeTarget("agy", "google", "gemini-4-neon-medium", ""))
	tbFailIf(t, agyNeon.ReadCostFactor != 0.05 || agyNeon.WriteCostFactor != 1.00 || agyNeon.Write1hCostFactor != 1.00 || !agyNeon.TelemetrySupported || !agyNeon.Known, "unexpected agy neon prior fields: %+v", agyNeon)
}
func TestResolveTTLPriorityChain(t *testing.T) {
	codexTarget, claudeTarget, unknownTarget := NormalizeTarget("codex", "openai", "gpt-5.4", ""), NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", ""), NormalizeTarget("custom", "unknown", "m1", "")
	// Manual TTL takes precedence over 1h response header, and preserves prior CacheMode.
	res := ResolveTTL(ResolveTTLInput{Target: claudeTarget, SessionCacheTTLSec: 3600, ManualTTLSec: 600, Profile: Profile{Status: StatusProbed, EstimatedTTLSec: 300}, FallbackTTLSec: 300})
	tbFailIf(t, res.TTLSec != 600 || res.Source != TTLSourceManual || res.CacheMode != CacheModeExplicit, "expected manual 600s, got %+v", res)
	resManualImplicit := ResolveTTL(ResolveTTLInput{Target: codexTarget, SessionCacheTTLSec: 3600, ManualTTLSec: 600, FallbackTTLSec: 300})
	tbFailIf(t, resManualImplicit.TTLSec != 600 || resManualImplicit.Source != TTLSourceManual || resManualImplicit.CacheMode != CacheModeImplicit, "manual TTL must not promote implicit target to explicit: %+v", resManualImplicit)
	// Without manual TTL, >=1h response TTL takes precedence over probed profile.
	res = ResolveTTL(ResolveTTLInput{Target: claudeTarget, SessionCacheTTLSec: 3600, Profile: Profile{Status: StatusProbed, LowerBoundSec: 310, EstimatedTTLSec: 310}, FallbackTTLSec: 300})
	tbFailIf(t, res.TTLSec != 3600 || res.Source != TTLSourceResponse1h || res.CacheMode != CacheModeExplicit, "expected response_1h 3600s, got %+v", res)
	// Non-1h response TTL (<3600s) uses TTLSourceResponse instead of TTLSourceResponse1h.
	resShortResp := ResolveTTL(ResolveTTLInput{Target: claudeTarget, SessionCacheTTLSec: 300, FallbackTTLSec: 300})
	tbFailIf(t, resShortResp.TTLSec != 300 || resShortResp.Source != TTLSourceResponse, "expected response 300s (not response_1h), got %+v", resShortResp)
	res = ResolveTTL(ResolveTTLInput{Target: claudeTarget, ManualTTLSec: 900, Profile: Profile{Status: StatusProbed, EstimatedTTLSec: 300}, FallbackTTLSec: 300})
	tbFailIf(t, res.TTLSec != 900 || res.Source != TTLSourceManual, "expected manual 900s, got %+v", res)
	res = ResolveTTL(ResolveTTLInput{Target: claudeTarget, Profile: Profile{Status: StatusProbed, LowerBoundSec: 310, UpperBoundSec: 330, EstimatedTTLSec: 310}, FallbackTTLSec: 300})
	tbFailIf(t, res.TTLSec != 310 || res.Source != TTLSourceProbed, "expected probed 310s, got %+v", res)
	res = ResolveTTL(ResolveTTLInput{Target: codexTarget, FallbackTTLSec: 300})
	tbFailIf(t, res.TTLSec != 3600 || res.Source != TTLSourcePrior, "expected prior 3600s for codex, got %+v", res)
	res = ResolveTTL(ResolveTTLInput{Target: unknownTarget, FallbackTTLSec: 420})
	tbFailIf(t, res.TTLSec != 420 || res.Source != TTLSourceFallback, "expected fallback 420s, got %+v", res)
}
func TestRecomputeProfileAntiNoiseAndStaleness(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	obsSingleSession := []Observation{{Source: SourcePassive, SessionID: "s1", IdleSec: 120, Hit: true, ContextTokens: 30000, CacheReadTokens: 25000, ObservedAt: now.Add(-10 * time.Minute)}, {Source: SourcePassive, SessionID: "s1", IdleSec: 400, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-5 * time.Minute)}}
	p1 := RecomputeProfile(obsSingleSession, now)
	tbFailIf(t, p1.LowerBoundSec != 120 || p1.UpperBoundSec != 0, "single session miss should not tighten UpperBoundSec: %+v", p1)
	obsTwoSessions := append(obsSingleSession, Observation{Source: SourcePassive, SessionID: "s2", IdleSec: 420, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-1 * time.Minute)})
	p2 := RecomputeProfile(obsTwoSessions, now)
	tbFailIf(t, p2.LowerBoundSec != 120 || p2.UpperBoundSec != 420, "two distinct sessions should tighten UpperBoundSec to 420: %+v", p2)
	staleUnsupportedObs := []Observation{{Source: SourcePassive, SessionID: "s1", IdleSec: 15, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-10 * 24 * time.Hour)}, {Source: SourcePassive, SessionID: "s2", IdleSec: 20, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-9 * 24 * time.Hour)}, {Source: SourcePassive, SessionID: "s3", IdleSec: 25, Hit: false, ContextTokens: 30000, CacheWriteTokens: 30000, ObservedAt: now.Add(-8 * 24 * time.Hour)}}
	pStale := RecomputeProfile(staleUnsupportedObs, now)
	tbFailIf(t, pStale.Status == StatusUnsupported, "short misses older than 7d should not keep StatusUnsupported: %+v", pStale)
}
func TestDecideRotationExploreAndMidTaskGuard(t *testing.T) {
	claudeTarget := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	dec1h := DecideRotation(RotationInput{Target: claudeTarget, IdleSec: 1200, CurrentContextTokens: 80000, EstSeedTokens: 15000, MinRotateTokens: 24000, SessionCacheTTLSec: 3600, FallbackTTLSec: 300, AutoRotateEnabled: true})
	tbFailIf(t, dec1h.ShouldRotate || dec1h.EffectiveTTLSec != 3600 || dec1h.TTLSource != TTLSourceResponse1h, "1h cache should stay warm at 1200s: %+v", dec1h)
	decExplore := DecideRotation(RotationInput{Target: claudeTarget, IdleSec: 450, CurrentContextTokens: 45000, EstSeedTokens: 15000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true, ExplorationDue: true})
	tbFailIf(t, decExplore.ShouldRotate || decExplore.Reason != "skipped_for_ttl_exploration", "expected skipped_for_ttl_exploration, got %+v", decExplore)
	probed300 := Profile{Status: StatusProbed, LowerBoundSec: 300, UpperBoundSec: 320, EstimatedTTLSec: 300}
	decMidTask := DecideRotation(RotationInput{Target: claudeTarget, Profile: probed300, IdleSec: 360, CurrentContextTokens: 42000, EstSeedTokens: 20000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true, ShortFollowUpGuard: true})
	tbFailIf(t, decMidTask.ShouldRotate || decMidTask.Reason != "insufficient_token_savings", "short follow-up within 1.5x TTL with 2.1x ratio should be guarded: %+v", decMidTask)
	decNoGuard := DecideRotation(RotationInput{Target: claudeTarget, Profile: probed300, IdleSec: 360, CurrentContextTokens: 42000, EstSeedTokens: 20000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true, ShortFollowUpGuard: false})
	tbFailIf(t, !decNoGuard.ShouldRotate, "same input without short-follow-up guard should rotate: %+v", decNoGuard)
	decWarmStay := DecideRotation(RotationInput{Target: claudeTarget, IdleSec: 30, CurrentContextTokens: 160000, ContextWindowTokens: 400000, EstSeedTokens: 15000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
	tbFailIf(t, decWarmStay.ShouldRotate, "warm cache should not rotate before expiry: %+v", decWarmStay)
}
func TestCacheModeAndShortIdleImplicitMissGuard(t *testing.T) {
	explicitTargets := []Target{
		NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", ""),
		NormalizeTarget("claude", "anthropic", "sonnet", ""),
		NormalizeTarget("claude", "anthropic", "opus[1m]", ""),
		NormalizeTarget("claude", "anthropic", "", ""),
		NormalizeTarget("claude", "bedrock", "", ""),
		NormalizeTarget("claude", "vertex", "", ""),
		NormalizeTarget("pi", "anthropic", "claude-opus-4-6", ""),
		NormalizeTarget("opencode", "anthropic", "claude-sonnet-4-6", ""),
		NormalizeTarget("opencode", "bedrock", "anthropic.claude-sonnet-4-6", ""),
		NormalizeTarget("opencode", "bedrock", "claude-sonnet-4-6", ""),
		NormalizeTarget("pi", "vertex", "claude-sonnet-4-6", ""),
	}
	for _, tgt := range explicitTargets {
		tbFailIf(t, CacheModeForTarget(tgt) != CacheModeExplicit || !HasDeterministicTTL(tgt), "expected explicit deterministic TTL for %+v", tgt)
	}

	implicitTargets := []Target{
		NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", ""),
		NormalizeTarget("agy", "google", "gemini-4-neon-medium", ""),
		NormalizeTarget("agy", "", "gemini-4-hydrogen-medium", ""),
		NormalizeTarget("agy", "", "gemini-4-neon-medium", ""),
		NormalizeTarget("codex", "openai", "gpt-5.4", ""),
		NormalizeTarget("dsh", "deepseek", "deepseek-chat", ""),
		NormalizeTarget("opencode", "openai", "gpt-5.4", ""),
		NormalizeTarget("opencode", "openrouter", "anthropic/claude-sonnet-4-6", ""),
		NormalizeTarget("opencode", "vertex", "gemini-2.5-pro", ""),
		NormalizeTarget("opencode", "bedrock", "amazon.nova-pro-v1:0", ""),
		NormalizeTarget("opencode", "bedrock", "deepseek.r1-v1:0", ""),
		NormalizeTarget("claude", "anthropic", "deepseek-chat", ""),
		NormalizeTarget("claude", "anthropic", "glm-4.7", ""),
		NormalizeTarget("claude", "open.bigmodel.cn", "claude-sonnet-4-6", ""),
		NormalizeTarget("claude", "api.deepseek.com", "deepseek-chat", ""),
		NormalizeTarget("pi", "google", "gemini-2.5-pro", ""),
		NormalizeTarget("pi", "vertex", "gemini-2.5-pro", ""),
		NormalizeTarget("grok", "", "grok-3", ""),
		NormalizeTarget("codebuddy", "", "default", ""),
		NormalizeTarget("qoder", "", "default", ""),
		NormalizeTarget("trae", "", "default", ""),
	}
	for _, tgt := range implicitTargets {
		tbFailIf(t, CacheModeForTarget(tgt) != CacheModeImplicit || HasDeterministicTTL(tgt), "expected implicit cache mode for %+v", tgt)
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	agyHydrogen := NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", "")
	shortImplicitMisses := []Observation{
		{Source: SourcePassive, SessionID: "s1", IdleSec: 15, Hit: true, ContextTokens: 30000, CacheReadTokens: 25000, ObservedAt: now.Add(-15 * time.Minute)},
		{Source: SourcePassive, SessionID: "s1", IdleSec: 25, Hit: false, ContextTokens: 30000, CacheWriteTokens: 0, ObservedAt: now.Add(-10 * time.Minute)},
		{Source: SourcePassive, SessionID: "s2", IdleSec: 25, Hit: false, ContextTokens: 30000, CacheWriteTokens: 0, ObservedAt: now.Add(-5 * time.Minute)},
		{Source: SourcePassive, SessionID: "s3", IdleSec: 28, Hit: false, ContextTokens: 30000, CacheWriteTokens: 0, ObservedAt: now.Add(-2 * time.Minute)},
	}
	prof := RecomputeProfileForTarget(agyHydrogen, shortImplicitMisses, now)
	tbFailIf(t, prof.Status == StatusUnsupported, "short-idle implicit misses must not mark agy unsupported: %+v", prof)
	tbFailIf(t, prof.UpperBoundSec != 0, "short-idle implicit misses must not collapse UpperBoundSec to 25s: %+v", prof)
	resolved := ResolveTTL(ResolveTTLInput{Target: agyHydrogen, Profile: prof, FallbackTTLSec: 300})
	tbFailIf(t, resolved.TTLSec != 300 || resolved.CacheMode != CacheModeImplicit, "expected agy hydrogen TTL=300 implicit, got %+v", resolved)

	// Explicit-TTL targets still allow short-idle passive misses to inform profile bounds.
	claudeTarget := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	profClaude := RecomputeProfileForTarget(claudeTarget, shortImplicitMisses, now)
	tbFailIf(t, profClaude.UpperBoundSec != 25, "expected explicit target to retain passive upper bound 25s, got %+v", profClaude)
}

func TestLookupPriorBedrockVertexMultiProviderAndAgyFixes(t *testing.T) {
	// OpenCode real Bedrock & Vertex provider IDs.
	for _, tgt := range []Target{
		NormalizeTarget("opencode", "amazon-bedrock", "anthropic.claude-sonnet-4-6", ""),
		NormalizeTarget("opencode", "amazon-bedrock", "us.anthropic.claude-3-7-sonnet-20250219-v1:0", ""),
		NormalizeTarget("opencode", "google-vertex", "claude-sonnet-4-6", ""),
		NormalizeTarget("opencode", "google-vertex-anthropic", "claude-opus-4-6", ""),
		NormalizeTarget("claude", "anthropic", "sonnet:high", ""),
		NormalizeTarget("claude", "anthropic", "opus:max", ""),
		NormalizeTarget("claude", "anthropic", "haiku:low", ""),
	} {
		p := LookupPrior(tgt)
		tbFailIf(t, !p.Known || p.CacheMode != CacheModeExplicit, "expected known explicit prior for %+v, got %+v", tgt, p)
	}

	// Vertex / google-vertex non-Claude models route to google implicit prior (Known: true).
	for _, tgt := range []Target{
		NormalizeTarget("opencode", "vertex", "gemini-2.5-pro", ""),
		NormalizeTarget("opencode", "google-vertex", "gemini-2.5-pro", ""),
		NormalizeTarget("opencode", "google-vertex", "publishers/google/models/gemini-2.5-pro", ""),
		NormalizeTarget("pi", "vertex", "publishers/google/models/gemini-2.5-flash", ""),
	} {
		p := LookupPrior(tgt)
		tbFailIf(t, !p.Known || p.CacheMode != CacheModeImplicit || p.ReadCostFactor != 0.10 || p.TTLSec != DefaultShortPriorTTLSec, "expected google implicit prior for %+v, got %+v", tgt, p)
	}

	// Multi-provider harnesses with empty/default provider + bare Claude model must stay implicit.
	for _, tgt := range []Target{
		NormalizeTarget("opencode", "", "claude-sonnet-4-6", ""),
		NormalizeTarget("pi", "", "claude-opus-4-6", ""),
		{Harness: "opencode", Provider: "", Model: "claude-sonnet-4-6"},
		{Harness: "opencode", Provider: defaultProvider, Model: "claude-sonnet-4-6"},
		{Harness: "pi", Provider: defaultProvider, Model: "claude-haiku-4-5"},
	} {
		p := LookupPrior(tgt)
		tbFailIf(t, !p.Known || p.CacheMode != CacheModeImplicit || p.ReadCostFactor != 0.10 || p.WriteCostFactor != 1.25, "expected implicit anthropic-base prior for %+v, got %+v", tgt, p)
	}

	// Single-provider claude harness remains explicit with anthropic or empty provider.
	for _, tgt := range []Target{
		NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", ""),
		NormalizeTarget("claude", "", "claude-sonnet-4-6", ""),
		{Harness: "claude", Provider: "", Model: "claude-sonnet-4-6"},
	} {
		p := LookupPrior(tgt)
		tbFailIf(t, !p.Known || p.CacheMode != CacheModeExplicit, "expected explicit prior for claude %+v, got %+v", tgt, p)
	}

	// agy must always be implicit even for Claude models or anthropic/bedrock/vertex providers.
	for _, tgt := range []Target{
		NormalizeTarget("agy", "anthropic", "claude-opus-4-6", ""),
		NormalizeTarget("agy", "", "claude-sonnet-4-6", ""),
		NormalizeTarget("agy", "vertex", "claude-opus-4-6", ""),
		NormalizeTarget("agy", "bedrock", "claude-opus-4-6", ""),
	} {
		p := LookupPrior(tgt)
		tbFailIf(t, p.CacheMode != CacheModeImplicit || HasDeterministicTTL(tgt) || !p.TelemetrySupported, "expected implicit telemetry-supported prior for agy %+v, got %+v", tgt, p)
	}

	// Foundry / custom providers fall back to implicit.
	for _, tgt := range []Target{
		NormalizeTarget("claude", "foundry", "claude-sonnet-4-6", ""),
		NormalizeTarget("claude", "custom", "claude-sonnet-4-6", ""),
	} {
		p := LookupPrior(tgt)
		tbFailIf(t, p.CacheMode != CacheModeImplicit || HasDeterministicTTL(tgt), "expected implicit prior for %+v, got %+v", tgt, p)
	}
}

func TestIsClaudeModelTokenBoundaries(t *testing.T) {
	wantTrue := []string{
		"claude-sonnet-4-6",
		"anthropic.claude-sonnet-4-6",
		"us.anthropic.claude-3-7-sonnet-20250219-v1:0",
		"anthropic/claude-opus-4-6",
		"vertex:claude-sonnet-4-6",
		"sonnet",
		"sonnet-4-6",
		"opus[1m]",
		"sonnet:high",
		"opus:max",
		"haiku:low",
	}
	for _, m := range wantTrue {
		tbFailIf(t, !isClaudeModelToken(m), "expected isClaudeModelToken(%q) = true", m)
	}
	wantFalse := []string{
		"",
		"default",
		"my-notclaude-model",
		"nonclaude-v1",
		"foo-claude-clone",
		"gemini-2.5-pro",
		"sonneteer",
		"opuscule",
		"haikus",
	}
	for _, m := range wantFalse {
		tbFailIf(t, isClaudeModelToken(m), "expected isClaudeModelToken(%q) = false", m)
	}
}

func TestImplicitShortIdleMissFilteringAndLearnedFloor(t *testing.T) {
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)

	// 1. agy::google::gemini-4-neon-medium (3600s implicit prior -> 300s short-miss filter & learned floor).
	agyNeon := NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	neonNoisyObs := []Observation{
		{Source: SourcePassive, SessionID: "s1", IdleSec: 40, Hit: true, ContextTokens: 30000, CacheReadTokens: 25000, ObservedAt: now.Add(-30 * time.Minute)},
		{Source: SourcePassive, SessionID: "s1", IdleSec: 65, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-20 * time.Minute)},
		{Source: SourcePassive, SessionID: "s2", IdleSec: 103, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-15 * time.Minute)},
		{Source: SourcePassive, SessionID: "s3", IdleSec: 246, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-10 * time.Minute)},
	}
	neonProf := RecomputeProfileForTarget(agyNeon, neonNoisyObs, now)
	tbFailIf(t, neonProf.Status == StatusUnsupported, "short-idle implicit misses must not mark neon unsupported: %+v", neonProf)
	tbFailIf(t, neonProf.UpperBoundSec != 0, "short-idle implicit misses (<300s) must not tighten neon UpperBoundSec: %+v", neonProf)
	neonRes := ResolveTTL(ResolveTTLInput{Target: agyNeon, Profile: neonProf, FallbackTTLSec: 300})
	tbFailIf(t, neonRes.TTLSec != 3600 || neonRes.CacheMode != CacheModeImplicit, "expected neon TTL=3600 after filtering short misses, got %+v", neonRes)

	// Real passive misses >= 300s across 2 sessions still tighten UpperBoundSec.
	neonRealMissObs := append(append([]Observation(nil), neonNoisyObs...),
		Observation{Source: SourcePassive, SessionID: "s4", IdleSec: 450, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-5 * time.Minute)},
		Observation{Source: SourcePassive, SessionID: "s5", IdleSec: 480, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-2 * time.Minute)},
	)
	neonRealProf := RecomputeProfileForTarget(agyNeon, neonRealMissObs, now)
	tbFailIf(t, neonRealProf.UpperBoundSec != 480, "expected passive misses >=300s to tighten UpperBoundSec to 480, got %+v", neonRealProf)

	// Active probe misses below 300s are NOT filtered.
	neonProbeObs := []Observation{
		{Source: SourceProbe, SessionID: "p1", IdleSec: 40, Hit: true, ContextTokens: 30000, CacheReadTokens: 25000, ObservedAt: now.Add(-10 * time.Minute)},
		{Source: SourceProbe, SessionID: "p1", IdleSec: 120, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-5 * time.Minute)},
	}
	neonProbeProf := RecomputeProfileForTarget(agyNeon, neonProbeObs, now)
	tbFailIf(t, neonProbeProf.Status != StatusProbed || neonProbeProf.UpperBoundSec != 120, "active probe miss must not be filtered: %+v", neonProbeProf)

	// Polluted historical profile in DB (StatusLearning, EstimatedTTLSec=246) is protected by 300s learned floor in ResolveTTL & DecideRotation.
	pollutedNeon := Profile{Status: StatusLearning, LowerBoundSec: 180, UpperBoundSec: 260, EstimatedTTLSec: 246}
	pollutedRes := ResolveTTL(ResolveTTLInput{Target: agyNeon, Profile: pollutedNeon, FallbackTTLSec: 300})
	tbFailIf(t, pollutedRes.TTLSec != 300 || pollutedRes.Source != TTLSourceLearned, "expected polluted neon learned TTL clamped to 300s, got %+v", pollutedRes)
	pollutedDec := DecideRotation(RotationInput{Target: agyNeon, Profile: pollutedNeon, IdleSec: 250, CurrentContextTokens: 80000, EstSeedTokens: 15000, MinRotateTokens: 24000, FallbackTTLSec: 300, AutoRotateEnabled: true})
	tbFailIf(t, pollutedDec.ShouldRotate || pollutedDec.EffectiveTTLSec != 300, "polluted neon profile must not prematurely rotate at 250s: %+v", pollutedDec)

	// 2. agy::google::gemini-4-hydrogen-medium (300s implicit prior -> 150s short-miss filter & learned floor).
	agyHydrogen := NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", "")
	hydroNoisyObs := []Observation{
		{Source: SourcePassive, SessionID: "h1", IdleSec: 15, Hit: true, ContextTokens: 30000, CacheReadTokens: 25000, ObservedAt: now.Add(-20 * time.Minute)},
		{Source: SourcePassive, SessionID: "h1", IdleSec: 25, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-15 * time.Minute)},
		{Source: SourcePassive, SessionID: "h2", IdleSec: 26, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-10 * time.Minute)},
		{Source: SourcePassive, SessionID: "h3", IdleSec: 120, Hit: false, ContextTokens: 30000, ObservedAt: now.Add(-5 * time.Minute)},
	}
	hydroProf := RecomputeProfileForTarget(agyHydrogen, hydroNoisyObs, now)
	tbFailIf(t, hydroProf.UpperBoundSec != 0, "short-idle implicit misses (<150s) must not tighten hydrogen UpperBoundSec: %+v", hydroProf)
	hydroRes := ResolveTTL(ResolveTTLInput{Target: agyHydrogen, Profile: hydroProf, FallbackTTLSec: 300})
	tbFailIf(t, hydroRes.TTLSec != 300, "expected hydrogen TTL=300, got %+v", hydroRes)

	pollutedHydro := Profile{Status: StatusLearning, LowerBoundSec: 15, UpperBoundSec: 25, EstimatedTTLSec: 20}
	pollutedHydroRes := ResolveTTL(ResolveTTLInput{Target: agyHydrogen, Profile: pollutedHydro, FallbackTTLSec: 300})
	tbFailIf(t, pollutedHydroRes.TTLSec != 150 || pollutedHydroRes.Source != TTLSourceLearned, "expected polluted hydrogen learned TTL clamped to 150s, got %+v", pollutedHydroRes)

	// 3. Explicit target (claude) retains passive misses at 65s.
	claudeTarget := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	claudeProf := RecomputeProfileForTarget(claudeTarget, neonNoisyObs, now)
	tbFailIf(t, claudeProf.UpperBoundSec != 103, "expected explicit target to retain passive upper bound 103s, got %+v", claudeProf)
}

func TestImplicitShortMissFloorSec(t *testing.T) {
	cases := []struct {
		name   string
		target Target
		want   int
	}{
		{name: "agy neon 1h implicit prior", target: NormalizeTarget("agy", "google", "gemini-4-neon-medium", ""), want: 300},
		{name: "agy hydrogen 5m implicit prior", target: NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", ""), want: 150},
		{name: "codex openai 1h implicit prior", target: NormalizeTarget("codex", "openai", "gpt-5.4", ""), want: 300},
		{name: "claude anthropic explicit", target: NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", ""), want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ImplicitShortMissFloorSec(tc.target)
			tbFailIf(t, got != tc.want, "ImplicitShortMissFloorSec(%+v) = %d, want %d", tc.target, got, tc.want)
		})
	}
}

func TestPriors2026OpenAIGPT56AndGemini4Floors(t *testing.T) {
	t.Parallel()
	gpt56 := LookupPrior(NormalizeTarget("opencode", "openai", "gpt-5.6", ""))
	tbFailIf(t, !gpt56.Known || gpt56.TTLSec != 1800 || gpt56.ReadCostFactor != 0.10 || gpt56.WriteCostFactor != 1.25 || gpt56.MinCacheTokens != 1024 || gpt56.ExtendedTTLSec != 43200 || gpt56.ExtendedWriteCostFactor != 2.50,
		"unexpected GPT-5.6 prior: %+v", gpt56)

	res12h := ResolveTTL(ResolveTTLInput{Target: NormalizeTarget("opencode", "openai", "gpt-5.6", ""), SessionCacheTTLSec: 43200, FallbackTTLSec: 300})
	tbFailIf(t, res12h.TTLSec != 43200 || res12h.WriteCostFactor != 2.50 || res12h.Source != TTLSourceResponse1h,
		"expected 12h extended tier at 2.5x write cost, got %+v", res12h)

	codexPrior := LookupPrior(NormalizeTarget("codex", "openai", "gpt-5.4", ""))
	tbFailIf(t, codexPrior.WriteCostFactor != 1.25 || codexPrior.MinCacheTokens != 1024, "unexpected codex prior: %+v", codexPrior)

	gem4 := LookupPrior(NormalizeTarget("opencode", "google", "gemini-4-neon-medium", ""))
	tbFailIf(t, gem4.TTLSec != 3600 || gem4.MinCacheTokens != 4096 || gem4.TrailingRecomputeTokens != 2050 || gem4.TTLAnchor != TTLAnchorResponseEnd,
		"unexpected Gemini 4 prior: %+v", gem4)

	gem3 := LookupPrior(NormalizeTarget("pi", "google", "gemini-3-pro", ""))
	tbFailIf(t, gem3.MinCacheTokens != 4096 || gem3.TrailingRecomputeTokens != 0, "unexpected Gemini 3 prior: %+v", gem3)

	gem25 := LookupPrior(NormalizeTarget("pi", "google", "gemini-2.5-pro", ""))
	tbFailIf(t, gem25.MinCacheTokens != 2048 || gem25.TrailingRecomputeTokens != 0, "unexpected Gemini 2.5 prior: %+v", gem25)

	claudeOpus := LookupPrior(NormalizeTarget("claude", "anthropic", "claude-opus-4-6", ""))
	tbFailIf(t, claudeOpus.MinCacheTokens != 4096 || claudeOpus.TTLAnchor != TTLAnchorRequestStart, "unexpected Claude Opus 4.6 prior: %+v", claudeOpus)
}

func TestPricingSSOTAndClaude5xModels(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		target     Target
		wantRead   float64
		wantMinTok int
		wantCliff  int
	}{
		{name: "claude-fable-5.2", target: NormalizeTarget("claude", "anthropic", "claude-fable-5.2", ""), wantRead: 0.025, wantMinTok: 4096, wantCliff: 0},
		{name: "claude-fable-5.1", target: NormalizeTarget("claude", "anthropic", "claude-fable-5.1", ""), wantRead: 0.025, wantMinTok: 4096, wantCliff: 0},
		{name: "claude-mythos-5.2", target: NormalizeTarget("claude", "anthropic", "claude-mythos-5.2", ""), wantRead: 0.025, wantMinTok: 4096, wantCliff: 0},
		{name: "claude-mythos-5.1", target: NormalizeTarget("claude", "anthropic", "claude-mythos-5.1", ""), wantRead: 0.025, wantMinTok: 4096, wantCliff: 0},
		{name: "claude-opus-5.5", target: NormalizeTarget("claude", "anthropic", "claude-opus-5.5", ""), wantRead: 0.05, wantMinTok: 4096, wantCliff: 0},
		{name: "claude-sonnet-5.5", target: NormalizeTarget("claude", "anthropic", "claude-sonnet-5.5", ""), wantRead: 0.05, wantMinTok: 2048, wantCliff: 0},
		{name: "claude-haiku-5.5", target: NormalizeTarget("claude", "anthropic", "claude-haiku-5.5", ""), wantRead: 0.10, wantMinTok: 4096, wantCliff: 100000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := LookupPrior(tc.target)
			tbFailIf(t, !p.Known || p.CacheMode != CacheModeExplicit, "expected known explicit prior for %+v, got %+v", tc.target, p)
			tbFailIf(t, p.ReadCostFactor != tc.wantRead, "ReadCostFactor=%v, want %v", p.ReadCostFactor, tc.wantRead)
			tbFailIf(t, p.MinCacheTokens != tc.wantMinTok, "MinCacheTokens=%d, want %d", p.MinCacheTokens, tc.wantMinTok)
			tbFailIf(t, p.LongContextThreshold != tc.wantCliff, "LongContextThreshold=%d, want %d", p.LongContextThreshold, tc.wantCliff)
		})
	}
}
