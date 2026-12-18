package cachewindow

import (
	"testing"
	"time"
)

func BenchmarkCachePerf_NormalizeTarget(b *testing.B) {
	cases := [][4]string{
		{"claude", "Anthropic", "anthropic/claude-opus-4-6", "claude-opus-4-6"},
		{"codex", "", "openai/gpt-5.4", "gpt-5.4"},
		{"agy", "google", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-medium"},
		{"opencode", "", "bedrock/anthropic.claude-sonnet-4-5", ""},
		{"dsh", "", "deepseek-reasoner", "deepseek-chat"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink Target
	for i := 0; i < b.N; i++ {
		c := cases[i%len(cases)]
		sink = NormalizeTarget(c[0], c[1], c[2], c[3])
	}
	_ = sink
}

func BenchmarkCachePerf_LookupPrior(b *testing.B) {
	targets := []Target{
		{Harness: "claude", Provider: "anthropic", Model: "claude-opus-4-6"},
		{Harness: "codex", Provider: "openai", Model: "gpt-5.6-codex"},
		{Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-medium"},
		{Harness: "dsh", Provider: "deepseek", Model: "deepseek-chat"},
		{Harness: "opencode", Provider: "bedrock", Model: "anthropic.claude-sonnet-4-5"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink PriorSpec
	for i := 0; i < b.N; i++ {
		sink = LookupPrior(targets[i%len(targets)])
	}
	_ = sink
}

func BenchmarkCachePerf_ClassifyHitWithPrior(b *testing.B) {
	prior := LookupPrior(Target{Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-medium"})
	b.ReportAllocs()
	b.ResetTimer()
	var usable, hit bool
	var ratio float64
	for i := 0; i < b.N; i++ {
		usable, hit, ratio = ClassifyHitWithPrior(prior, 24000, 26000, 19500, 0, true)
	}
	_, _, _ = usable, hit, ratio
}

func BenchmarkCachePerf_DecideRotation(b *testing.B) {
	target := Target{Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6"}
	prof := Profile{
		Key:             target.Key(),
		Status:          StatusProbed,
		EstimatedTTLSec: 300,
		LowerBoundSec:   240,
		UpperBoundSec:   360,
		SampleCount:     12,
	}
	in := RotationInput{
		Target:               target,
		Profile:              prof,
		IdleSec:              260,
		LastTurnDurationSec:  45,
		CurrentContextTokens: 65000,
		ContextWindowTokens:  200000,
		EstSeedTokens:        8000,
		MinRotateTokens:      25000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink RotationDecision
	for i := 0; i < b.N; i++ {
		sink = DecideRotation(in)
	}
	_ = sink
}

func BenchmarkCachePerf_RecomputeProfileForTarget(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	target := Target{Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-medium"}
	obs := make([]Observation, 60)
	for i := range obs {
		idle := 60 + (i%12)*120
		obs[i] = Observation{
			SessionID:       "sess-" + string(rune('a'+(i%6))),
			Source:          SourcePassive,
			IdleSec:         idle,
			Hit:             idle <= 600,
			ContextTokens:   30000,
			CacheReadTokens: 22000,
			ObservedAt:      now.Add(-time.Duration(i) * 30 * time.Minute),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink Profile
	for i := 0; i < b.N; i++ {
		sink = RecomputeProfileForTarget(target, obs, now)
	}
	_ = sink
}

func BenchmarkCachePerf_BuildProbePromptForTarget(b *testing.B) {
	target := Target{Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-medium"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = BuildProbePromptForTarget(target, "probe-nonce-20261218")
	}
	_ = sink
}
