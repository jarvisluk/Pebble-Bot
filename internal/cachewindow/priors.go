package cachewindow

import "strings"

const TTLSourceResponse1h, TTLSourceResponse, TTLSourceManual, TTLSourceProbed, TTLSourceLearned, TTLSourcePrior, TTLSourceFallback, Explicit1hCacheTTLSec, MinCacheWrite1hTokens, DefaultShortPriorTTLSec, DefaultLongPriorTTLSec = "response_1h", "response", "manual", "probed", "learned", "prior", "fallback", 3600, 1024, 300, 3600
const ExplorationMaxContextToken, ExplorationCadence = 80000, 5

type CacheMode string

const (
	CacheModeExplicit CacheMode = "explicit"
	CacheModeImplicit CacheMode = "implicit"
)

type PriorSpec struct {
	TTLSec             int       `json:"ttlSec"`
	ReadCostFactor     float64   `json:"readCostFactor"`
	WriteCostFactor    float64   `json:"writeCostFactor"`
	Write1hCostFactor  float64   `json:"write1hCostFactor"`
	CacheMode          CacheMode `json:"cacheMode,omitempty"`
	TelemetrySupported bool      `json:"telemetrySupported"`
	Known              bool      `json:"known"`
}
type ResolveTTLInput struct {
	Target                                           Target
	Profile                                          Profile
	SessionCacheTTLSec, ManualTTLSec, FallbackTTLSec int
}
type ResolvedTTL struct {
	TTLSec             int       `json:"ttlSec"`
	Source             string    `json:"source"`
	ReadCostFactor     float64   `json:"readCostFactor"`
	WriteCostFactor    float64   `json:"writeCostFactor"`
	CacheMode          CacheMode `json:"cacheMode,omitempty"`
	TelemetrySupported bool      `json:"telemetrySupported"`
}

func CacheModeForTarget(target Target) CacheMode {
	if p := LookupPrior(target); p.CacheMode != "" {
		return p.CacheMode
	}
	return CacheModeImplicit
}

func HasDeterministicTTL(target Target) bool {
	return CacheModeForTarget(target) == CacheModeExplicit
}

func IsMultiProviderDefault(target Target) bool {
	return target.Provider == defaultProvider
}

func LookupPrior(target Target) PriorSpec {
	h, p, m := cleanToken(target.Harness), cleanToken(target.Provider), cleanToken(target.Model)
	if h == "" && p == "" && m == "" {
		return PriorSpec{TTLSec: DefaultFallbackTTLSec, ReadCostFactor: keepCachedCostFactor, WriteCostFactor: missWriteCostFactor, Write1hCostFactor: 2.0, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: false}
	}
	switch h {
	case "grok", "codebuddy", "qoder", "trae", "copilot", "kimi", "qwen", "minimax":
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: 0.25, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, CacheMode: CacheModeImplicit, TelemetrySupported: false, Known: true}
	}
	resolvedProvider := p
	inferredFromModel := false
	if resolvedProvider == "" || resolvedProvider == defaultProvider {
		if inferred := inferProviderFromModelPrefix(m); inferred != "" {
			resolvedProvider = inferred
			inferredFromModel = true
		} else {
			resolvedProvider = inferDefaultProvider(h, m)
		}
	}
	if h == "codex" && (resolvedProvider == "openai" || resolvedProvider == "chatgpt") {
		return PriorSpec{TTLSec: DefaultLongPriorTTLSec, ReadCostFactor: 0.10, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: true}
	}
	switch resolvedProvider {
	case "anthropic":
		if m == "" || m == defaultModel || isClaudeModelToken(m) {
			mode := CacheModeExplicit
			if h == "agy" || (inferredFromModel && h != "claude") {
				mode = CacheModeImplicit
			}
			return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: 0.10, WriteCostFactor: 1.25, Write1hCostFactor: 2.00, CacheMode: mode, TelemetrySupported: true, Known: true}
		}
		if inferred := inferProviderFromModelPrefix(m); inferred != "" && inferred != "anthropic" {
			return lookupImplicitProviderPrior(h, inferred, m)
		}
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: keepCachedCostFactor, WriteCostFactor: missWriteCostFactor, Write1hCostFactor: 2.00, CacheMode: CacheModeImplicit, TelemetrySupported: h == "claude" || h == "pi" || h == "opencode" || h == "codex" || h == "agy" || h == "dsh", Known: false}
	case "bedrock", "amazon-bedrock", "vertex", "google-vertex", "google-vertex-anthropic":
		if isClaudeModelToken(m) || ((m == "" || m == defaultModel) && h == "claude") {
			mode := CacheModeExplicit
			if h == "agy" {
				mode = CacheModeImplicit
			}
			return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: 0.10, WriteCostFactor: 1.25, Write1hCostFactor: 2.00, CacheMode: mode, TelemetrySupported: true, Known: true}
		}
		if inferred := inferProviderFromModelPrefix(m); inferred != "" && inferred != "anthropic" {
			return lookupImplicitProviderPrior(h, inferred, m)
		}
		if resolvedProvider == "vertex" || resolvedProvider == "google-vertex" {
			return lookupImplicitProviderPrior(h, "google", m)
		}
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: keepCachedCostFactor, WriteCostFactor: missWriteCostFactor, Write1hCostFactor: 2.00, CacheMode: CacheModeImplicit, TelemetrySupported: h == "claude" || h == "pi" || h == "opencode" || h == "codex" || h == "agy" || h == "dsh", Known: false}
	case "deepseek", "openai", "google", "gemini":
		return lookupImplicitProviderPrior(h, resolvedProvider, m)
	}
	if strings.Contains(resolvedProvider, "deepseek") {
		return PriorSpec{TTLSec: DefaultLongPriorTTLSec, ReadCostFactor: 0.10, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: true}
	}
	return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: keepCachedCostFactor, WriteCostFactor: missWriteCostFactor, Write1hCostFactor: 2.00, CacheMode: CacheModeImplicit, TelemetrySupported: h == "claude" || h == "pi" || h == "opencode" || h == "codex" || h == "agy" || h == "dsh", Known: false}
}
func isClaudeModelToken(model string) bool {
	m := cleanToken(model)
	if m == "" || m == defaultModel {
		return false
	}
	if strings.HasPrefix(m, "claude") || strings.Contains(m, ".claude") || strings.Contains(m, "/claude") || strings.Contains(m, ":claude") {
		return true
	}
	return hasClaudeAliasToken(m, "sonnet") || hasClaudeAliasToken(m, "opus") || hasClaudeAliasToken(m, "haiku")
}
func hasClaudeAliasToken(m, alias string) bool {
	if !strings.HasPrefix(m, alias) {
		return false
	}
	if len(m) == len(alias) {
		return true
	}
	c := m[len(alias)]
	return c == '-' || c == '[' || c == ':'
}
func lookupImplicitProviderPrior(h, resolvedProvider, m string) PriorSpec {
	switch resolvedProvider {
	case "deepseek":
		return PriorSpec{TTLSec: DefaultLongPriorTTLSec, ReadCostFactor: 0.10, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: true}
	case "openai":
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: 0.25, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: true}
	case "google", "gemini":
		ttl := DefaultShortPriorTTLSec
		if h == "agy" {
			switch {
			case strings.HasPrefix(m, "gemini-4-neon"):
				ttl = DefaultLongPriorTTLSec
			case strings.HasPrefix(m, "gemini-pro-orchestrator"):
				ttl = 600
			case strings.HasPrefix(m, "gemini-4-hydrogen"):
				ttl = DefaultShortPriorTTLSec
			}
		}
		return PriorSpec{TTLSec: ttl, ReadCostFactor: 0.25, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: true}
	default:
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: keepCachedCostFactor, WriteCostFactor: missWriteCostFactor, Write1hCostFactor: 2.00, CacheMode: CacheModeImplicit, TelemetrySupported: h == "claude" || h == "pi" || h == "opencode" || h == "codex" || h == "agy" || h == "dsh", Known: false}
	}
}
func ResolveTTL(in ResolveTTLInput) ResolvedTTL {
	prior, fallback := LookupPrior(in.Target), in.FallbackTTLSec
	zzSet(fallback <= 0, &fallback, DefaultFallbackTTLSec)
	base := ResolvedTTL{ReadCostFactor: prior.ReadCostFactor, WriteCostFactor: prior.WriteCostFactor, CacheMode: prior.CacheMode, TelemetrySupported: prior.TelemetrySupported}
	if in.ManualTTLSec > 0 {
		base.TTLSec = clampMinTTL(in.ManualTTLSec, fallback)
		base.Source = TTLSourceManual
		return base
	}
	if in.SessionCacheTTLSec >= Explicit1hCacheTTLSec {
		base.TTLSec, base.Source, base.CacheMode = in.SessionCacheTTLSec, TTLSourceResponse1h, CacheModeExplicit
		if prior.Write1hCostFactor > 0 {
			base.WriteCostFactor = prior.Write1hCostFactor
		}
		return base
	}
	baselineFallback, baselineSource := fallback, TTLSourceFallback
	if prior.Known && prior.TTLSec > 0 {
		baselineFallback, baselineSource = prior.TTLSec, TTLSourcePrior
	}
	if in.Profile.Status != StatusUnsupported && in.Profile.LowerBoundSec > 0 {
		eff := effectiveTTLForProfile(in.Profile, baselineFallback)
		if in.Profile.Status == StatusProbed {
			base.TTLSec = eff
			base.Source = TTLSourceProbed
		} else {
			if floor := implicitShortMissFloorSec(prior); floor > 0 && eff < floor {
				eff = floor
			}
			base.TTLSec = eff
			base.Source = TTLSourceLearned
		}
		return base
	}
	if in.SessionCacheTTLSec > 0 {
		base.TTLSec = clampMinTTL(in.SessionCacheTTLSec, fallback)
		base.Source = TTLSourceResponse
		return base
	}
	base.TTLSec, base.Source = baselineFallback, baselineSource
	return base
}

func ImplicitShortMissFloorSec(target Target) int {
	return implicitShortMissFloorSec(LookupPrior(target))
}

func implicitShortMissFloorSec(prior PriorSpec) int {
	if prior.CacheMode != CacheModeImplicit {
		return 0
	}
	floor := MinEffectiveTTLSec
	if prior.TTLSec >= DefaultShortPriorTTLSec {
		candidate := prior.TTLSec / 2
		if candidate > DefaultShortPriorTTLSec {
			candidate = DefaultShortPriorTTLSec
		}
		if candidate > floor {
			floor = candidate
		}
	}
	return floor
}
func clampMinTTL(ttl, fallback int) int {
	minFloor := MinEffectiveTTLSec
	zzSet(fallback > 0 && fallback < minFloor, &minFloor, fallback)
	if ttl < minFloor {
		return minFloor
	}
	return ttl
}
