package cachewindow

import "strings"

const (
	TTLSourceResponse1h = "response_1h"
	TTLSourceManual     = "manual"
	TTLSourceProbed     = "probed"
	TTLSourceLearned    = "learned"
	TTLSourcePrior      = "prior"
	TTLSourceFallback   = "fallback"

	Explicit1hCacheTTLSec      = 3600
	MinCacheWrite1hTokens      = 1024
	DefaultShortPriorTTLSec    = 300
	DefaultLongPriorTTLSec     = 3600
	WarmBloatMinStaleTokens    = 40000
	WarmBloatHorizonTurns      = 6
	WarmWindowLimitPct         = 80
	ExplorationMaxContextToken = 80000
	ExplorationCadence         = 5
)

type PriorSpec struct {
	TTLSec             int     `json:"ttlSec"`
	ReadCostFactor     float64 `json:"readCostFactor"`
	WriteCostFactor    float64 `json:"writeCostFactor"`
	Write1hCostFactor  float64 `json:"write1hCostFactor"`
	TelemetrySupported bool    `json:"telemetrySupported"`
	Known              bool    `json:"known"`
}

type ResolveTTLInput struct {
	Target             Target
	Profile            Profile
	SessionCacheTTLSec int
	ManualTTLSec       int
	FallbackTTLSec     int
}

type ResolvedTTL struct {
	TTLSec             int     `json:"ttlSec"`
	Source             string  `json:"source"`
	ReadCostFactor     float64 `json:"readCostFactor"`
	WriteCostFactor    float64 `json:"writeCostFactor"`
	TelemetrySupported bool    `json:"telemetrySupported"`
}

func LookupPrior(target Target) PriorSpec {
	h := cleanToken(target.Harness)
	p := cleanToken(target.Provider)
	m := cleanToken(target.Model)

	if h == "" && p == "" && m == "" {
		return PriorSpec{
			TTLSec:             DefaultFallbackTTLSec,
			ReadCostFactor:     keepCachedCostFactor,
			WriteCostFactor:    missWriteCostFactor,
			Write1hCostFactor:  2.0,
			TelemetrySupported: true,
			Known:              false,
		}
	}

	switch h {
	case "grok", "codebuddy", "qoder", "trae":
		return PriorSpec{
			TTLSec:             DefaultShortPriorTTLSec,
			ReadCostFactor:     0.25,
			WriteCostFactor:    1.00,
			Write1hCostFactor:  1.00,
			TelemetrySupported: false,
			Known:              true,
		}
	}

	resolvedProvider := p
	if resolvedProvider == "" || resolvedProvider == defaultProvider {
		if inferred := inferProviderFromModelPrefix(m); inferred != "" {
			resolvedProvider = inferred
		} else {
			resolvedProvider = inferDefaultProvider(h, m)
		}
	}

	if h == "codex" && (resolvedProvider == "openai" || resolvedProvider == "chatgpt") {
		return PriorSpec{
			TTLSec:             DefaultLongPriorTTLSec,
			ReadCostFactor:     0.10,
			WriteCostFactor:    1.00,
			Write1hCostFactor:  1.00,
			TelemetrySupported: true,
			Known:              true,
		}
	}

	switch resolvedProvider {
	case "anthropic":
		return PriorSpec{
			TTLSec:             DefaultShortPriorTTLSec,
			ReadCostFactor:     0.10,
			WriteCostFactor:    1.25,
			Write1hCostFactor:  2.00,
			TelemetrySupported: true,
			Known:              true,
		}
	case "bedrock", "vertex":
		return PriorSpec{
			TTLSec:             DefaultShortPriorTTLSec,
			ReadCostFactor:     0.10,
			WriteCostFactor:    1.25,
			Write1hCostFactor:  2.00,
			TelemetrySupported: true,
			Known:              true,
		}
	case "deepseek":
		return PriorSpec{
			TTLSec:             DefaultLongPriorTTLSec,
			ReadCostFactor:     0.10,
			WriteCostFactor:    1.00,
			Write1hCostFactor:  1.00,
			TelemetrySupported: true,
			Known:              true,
		}
	case "openai":
		return PriorSpec{
			TTLSec:             DefaultShortPriorTTLSec,
			ReadCostFactor:     0.25,
			WriteCostFactor:    1.00,
			Write1hCostFactor:  1.00,
			TelemetrySupported: true,
			Known:              true,
		}
	case "google", "gemini":
		ttl := DefaultShortPriorTTLSec
		if h == "agy" {
			switch {
			case strings.HasPrefix(m, "gemini-4-neon"):
				ttl = DefaultLongPriorTTLSec
			case strings.HasPrefix(m, "gemini-pro-orchestrator"):
				ttl = 600
			}
		}
		return PriorSpec{
			TTLSec:             ttl,
			ReadCostFactor:     0.25,
			WriteCostFactor:    1.00,
			Write1hCostFactor:  1.00,
			TelemetrySupported: true,
			Known:              true,
		}
	}

	if strings.Contains(resolvedProvider, "deepseek") {
		return PriorSpec{
			TTLSec:             DefaultLongPriorTTLSec,
			ReadCostFactor:     0.10,
			WriteCostFactor:    1.00,
			Write1hCostFactor:  1.00,
			TelemetrySupported: true,
			Known:              true,
		}
	}

	return PriorSpec{
		TTLSec:             DefaultShortPriorTTLSec,
		ReadCostFactor:     keepCachedCostFactor,
		WriteCostFactor:    missWriteCostFactor,
		Write1hCostFactor:  2.00,
		TelemetrySupported: h == "claude" || h == "pi" || h == "opencode" || h == "codex" || h == "agy" || h == "dsh",
		Known:              false,
	}
}

func ResolveTTL(in ResolveTTLInput) ResolvedTTL {
	prior := LookupPrior(in.Target)
	fallback := in.FallbackTTLSec
	if fallback <= 0 {
		fallback = DefaultFallbackTTLSec
	}

	base := ResolvedTTL{
		ReadCostFactor:     prior.ReadCostFactor,
		WriteCostFactor:    prior.WriteCostFactor,
		TelemetrySupported: prior.TelemetrySupported,
	}

	if in.SessionCacheTTLSec >= Explicit1hCacheTTLSec {
		base.TTLSec = in.SessionCacheTTLSec
		base.Source = TTLSourceResponse1h
		if prior.Write1hCostFactor > 0 {
			base.WriteCostFactor = prior.Write1hCostFactor
		}
		return base
	}

	if in.ManualTTLSec > 0 {
		base.TTLSec = clampMinTTL(in.ManualTTLSec, fallback)
		base.Source = TTLSourceManual
		return base
	}

	baselineFallback := fallback
	baselineSource := TTLSourceFallback
	if prior.Known && prior.TTLSec > 0 {
		baselineFallback = prior.TTLSec
		baselineSource = TTLSourcePrior
	}

	if in.Profile.Status != StatusUnsupported && in.Profile.LowerBoundSec > 0 {
		eff := effectiveTTLForProfile(in.Profile, baselineFallback)
		base.TTLSec = eff
		if in.Profile.Status == StatusProbed {
			base.Source = TTLSourceProbed
		} else {
			base.Source = TTLSourceLearned
		}
		return base
	}

	if in.SessionCacheTTLSec > 0 {
		base.TTLSec = clampMinTTL(in.SessionCacheTTLSec, fallback)
		base.Source = TTLSourceResponse1h
		return base
	}

	base.TTLSec = baselineFallback
	base.Source = baselineSource
	return base
}

func clampMinTTL(ttl, fallback int) int {
	minFloor := MinEffectiveTTLSec
	if fallback > 0 && fallback < minFloor {
		minFloor = fallback
	}
	if ttl < minFloor {
		return minFloor
	}
	return ttl
}
