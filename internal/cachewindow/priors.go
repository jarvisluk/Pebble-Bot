package cachewindow

import (
	"bot-hub/internal/harness"
	"strings"
	"sync/atomic"
)

const TTLSourceResponse1h, TTLSourceResponse, TTLSourceManual, TTLSourceProbed, TTLSourceLearned, TTLSourcePrior, TTLSourceFallback, Explicit1hCacheTTLSec, Extended12hCacheTTLSec, MinCacheWrite1hTokens, DefaultShortPriorTTLSec, DefaultOpenAI30mPriorTTLSec, DefaultLongPriorTTLSec = "response_1h", "response", "manual", "probed", "learned", "prior", "fallback", 3600, 43200, 1024, 300, 1800, 3600
const TTLAnchorRequestStart, TTLAnchorResponseEnd = "request_start", "response_end"
const ExplorationMaxContextToken, ExplorationCadence = 80000, 5

type CacheMode string

const (
	CacheModeExplicit CacheMode = "explicit"
	CacheModeImplicit CacheMode = "implicit"
)

type PriorSpec struct {
	TTLSec                  int       `json:"ttlSec"`
	ReadCostFactor          float64   `json:"readCostFactor"`
	WriteCostFactor         float64   `json:"writeCostFactor"`
	Write1hCostFactor       float64   `json:"write1hCostFactor"`
	ExtendedTTLSec          int       `json:"extendedTtlSec,omitempty"`
	ExtendedWriteCostFactor float64   `json:"extendedWriteCostFactor,omitempty"`
	MinCacheTokens          int       `json:"minCacheTokens,omitempty"`
	TrailingRecomputeTokens int       `json:"trailingRecomputeTokens,omitempty"`
	LongContextThreshold    int       `json:"longContextThreshold,omitempty"`
	TTLAnchor               string    `json:"ttlAnchor,omitempty"`
	CacheMode               CacheMode `json:"cacheMode,omitempty"`
	TelemetrySupported      bool      `json:"telemetrySupported"`
	Known                   bool      `json:"known"`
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
	TTLAnchor          string    `json:"ttlAnchor,omitempty"`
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

type priorCacheEntry struct {
	target Target
	spec   PriorSpec
}

var priorLookupCache [256]atomic.Pointer[priorCacheEntry]

func fnv1aTarget(t Target) uint32 {
	h := fastHashStr(2166136261, t.Harness)
	h = fastHashStr(h, t.Provider)
	return fastHashStr(h, t.Model)
}

func LookupPrior(target Target) PriorSpec {
	slot := fnv1aTarget(target) & 255
	if e := priorLookupCache[slot].Load(); e != nil && e.target == target {
		return e.spec
	}
	spec := applyPricingSSOT(lookupPriorUncached(target), target.Model)
	priorLookupCache[slot].Store(&priorCacheEntry{target: target, spec: spec})
	return spec
}

func applyPricingSSOT(spec PriorSpec, model string) PriorSpec {
	m := cleanToken(model)
	if m == "" || m == defaultModel {
		return spec
	}
	if f, ok := harness.CacheReadCostFactor(model); ok && f > 0 {
		spec.ReadCostFactor = f
	}
	if thresh := harness.LongContextThresholdForModel(model); thresh > 0 {
		spec.LongContextThreshold = thresh
	}
	return spec
}

func lookupPriorUncached(target Target) PriorSpec {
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
		spec := PriorSpec{
			TTLSec:             DefaultLongPriorTTLSec,
			ReadCostFactor:     0.10,
			WriteCostFactor:    1.25,
			Write1hCostFactor:  1.25,
			MinCacheTokens:     1024,
			TTLAnchor:          TTLAnchorResponseEnd,
			CacheMode:          CacheModeImplicit,
			TelemetrySupported: true,
			Known:              true,
		}
		if isOpenAIGPT56OrNewer(m) {
			spec.ExtendedTTLSec = Extended12hCacheTTLSec
			spec.ExtendedWriteCostFactor = 2.50
		}
		return spec
	}
	switch resolvedProvider {
	case "anthropic":
		if m == "" || m == defaultModel || isClaudeModelToken(m) {
			mode := CacheModeExplicit
			if h == "agy" || (inferredFromModel && h != "claude") {
				mode = CacheModeImplicit
			}
			return PriorSpec{
				TTLSec:             DefaultShortPriorTTLSec,
				ReadCostFactor:     0.10,
				WriteCostFactor:    1.25,
				Write1hCostFactor:  2.00,
				MinCacheTokens:     claudeMinCacheTokens(m),
				TTLAnchor:          TTLAnchorRequestStart,
				CacheMode:          mode,
				TelemetrySupported: true,
				Known:              true,
			}
		}
		if inferred := inferProviderFromModelPrefix(m); inferred != "" && inferred != "anthropic" {
			return lookupImplicitProviderPrior(h, inferred, m)
		}
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: keepCachedCostFactor, WriteCostFactor: missWriteCostFactor, Write1hCostFactor: 2.00, TTLAnchor: TTLAnchorResponseEnd, CacheMode: CacheModeImplicit, TelemetrySupported: h == "claude" || h == "pi" || h == "opencode" || h == "codex" || h == "agy" || h == "dsh", Known: false}
	case "bedrock", "amazon-bedrock", "vertex", "google-vertex", "google-vertex-anthropic":
		if isClaudeModelToken(m) || ((m == "" || m == defaultModel) && h == "claude") {
			mode := CacheModeExplicit
			if h == "agy" {
				mode = CacheModeImplicit
			}
			return PriorSpec{
				TTLSec:             DefaultShortPriorTTLSec,
				ReadCostFactor:     0.10,
				WriteCostFactor:    1.25,
				Write1hCostFactor:  2.00,
				MinCacheTokens:     claudeMinCacheTokens(m),
				TTLAnchor:          TTLAnchorRequestStart,
				CacheMode:          mode,
				TelemetrySupported: true,
				Known:              true,
			}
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
	return hasClaudeAliasToken(m, "sonnet") || hasClaudeAliasToken(m, "opus") || hasClaudeAliasToken(m, "haiku") || hasClaudeAliasToken(m, "fable") || hasClaudeAliasToken(m, "mythos")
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
func claudeMinCacheTokens(m string) int {
	m = cleanToken(m)
	switch {
	case strings.Contains(m, "fable"), strings.Contains(m, "mythos"),
		strings.Contains(m, "opus-5"),
		strings.Contains(m, "opus-4-5"), strings.Contains(m, "opus-4.5"),
		strings.Contains(m, "opus-4-6"), strings.Contains(m, "opus-4.6"),
		strings.Contains(m, "opus-4-7"), strings.Contains(m, "opus-4.7"),
		strings.Contains(m, "opus-4-8"), strings.Contains(m, "opus-4.8"),
		strings.Contains(m, "haiku-5"),
		strings.Contains(m, "haiku-4-5"), strings.Contains(m, "haiku-4.5"):
		return 4096
	case strings.Contains(m, "sonnet-5"),
		strings.Contains(m, "sonnet-4-6"), strings.Contains(m, "sonnet-4.6"),
		strings.Contains(m, "haiku-3"):
		return 2048
	default:
		return 1024
	}
}

func isOpenAIGPT56OrNewer(m string) bool {
	m = cleanToken(m)
	if idx := strings.LastIndexByte(m, '/'); idx >= 0 {
		m = m[idx+1:]
	}
	var rest string
	switch {
	case strings.HasPrefix(m, "gpt-"):
		rest = m[4:]
	case strings.HasPrefix(m, "gpt"):
		rest = m[3:]
	default:
		return false
	}
	if len(rest) == 0 || rest[0] < '0' || rest[0] > '9' {
		return false
	}
	major, i := 0, 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		major = major*10 + int(rest[i]-'0')
		i++
	}
	if major > 5 {
		return true
	}
	if major < 5 {
		return false
	}
	if i < len(rest) && (rest[i] == '.' || rest[i] == '-') {
		j := i + 1
		minor, hasDigits := 0, false
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			minor = minor*10 + int(rest[j]-'0')
			hasDigits = true
			j++
		}
		return hasDigits && minor >= 6
	}
	return false
}

func geminiCacheParams(m string) (minCacheTokens int, trailingRecomputeTokens int) {
	m = cleanToken(m)
	switch {
	case strings.Contains(m, "gemini-4"):
		return 4096, 2050
	case strings.Contains(m, "gemini-3"):
		return 4096, 0
	case strings.Contains(m, "gemini-2.5"):
		return 2048, 0
	default:
		return 2048, 0
	}
}

func lookupImplicitProviderPrior(h, resolvedProvider, m string) PriorSpec {
	switch resolvedProvider {
	case "deepseek":
		return PriorSpec{TTLSec: DefaultLongPriorTTLSec, ReadCostFactor: 0.10, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, TTLAnchor: TTLAnchorResponseEnd, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: true}
	case "openai":
		if isOpenAIGPT56OrNewer(m) {
			return PriorSpec{
				TTLSec:                  DefaultOpenAI30mPriorTTLSec,
				ReadCostFactor:          0.10,
				WriteCostFactor:         1.25,
				Write1hCostFactor:       1.25,
				ExtendedTTLSec:          Extended12hCacheTTLSec,
				ExtendedWriteCostFactor: 2.50,
				MinCacheTokens:          1024,
				TTLAnchor:               TTLAnchorResponseEnd,
				CacheMode:               CacheModeImplicit,
				TelemetrySupported:      true,
				Known:                   true,
			}
		}
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: 0.25, WriteCostFactor: 1.00, Write1hCostFactor: 1.00, MinCacheTokens: 1024, TTLAnchor: TTLAnchorResponseEnd, CacheMode: CacheModeImplicit, TelemetrySupported: true, Known: true}
	case "google", "gemini":
		ttl := DefaultShortPriorTTLSec
		switch {
		case strings.HasPrefix(m, "gemini-4-neon") || strings.Contains(m, "/gemini-4-neon"):
			ttl = DefaultLongPriorTTLSec
		case strings.HasPrefix(m, "gemini-pro-orchestrator") || strings.Contains(m, "/gemini-pro-orchestrator"):
			ttl = 600
		case strings.HasPrefix(m, "gemini-4-hydrogen") || strings.Contains(m, "/gemini-4-hydrogen"):
			ttl = DefaultShortPriorTTLSec
		}
		minCache, trailing := geminiCacheParams(m)
		return PriorSpec{
			TTLSec:                  ttl,
			ReadCostFactor:          0.25,
			WriteCostFactor:         1.00,
			Write1hCostFactor:       1.00,
			MinCacheTokens:          minCache,
			TrailingRecomputeTokens: trailing,
			TTLAnchor:               TTLAnchorResponseEnd,
			CacheMode:               CacheModeImplicit,
			TelemetrySupported:      true,
			Known:                   true,
		}
	default:
		return PriorSpec{TTLSec: DefaultShortPriorTTLSec, ReadCostFactor: keepCachedCostFactor, WriteCostFactor: missWriteCostFactor, Write1hCostFactor: 2.00, TTLAnchor: TTLAnchorResponseEnd, CacheMode: CacheModeImplicit, TelemetrySupported: h == "claude" || h == "pi" || h == "opencode" || h == "codex" || h == "agy" || h == "dsh", Known: false}
	}
}
func ResolveTTL(in ResolveTTLInput) ResolvedTTL {
	prior, fallback := LookupPrior(in.Target), in.FallbackTTLSec
	zzSet(fallback <= 0, &fallback, DefaultFallbackTTLSec)
	anchor := prior.TTLAnchor
	if anchor == "" {
		anchor = TTLAnchorResponseEnd
	}
	base := ResolvedTTL{ReadCostFactor: prior.ReadCostFactor, WriteCostFactor: prior.WriteCostFactor, TTLAnchor: anchor, CacheMode: prior.CacheMode, TelemetrySupported: prior.TelemetrySupported}
	if in.ManualTTLSec > 0 {
		base.TTLSec = clampMinTTL(in.ManualTTLSec, fallback)
		base.Source = TTLSourceManual
		return base
	}
	if in.SessionCacheTTLSec >= Explicit1hCacheTTLSec {
		base.TTLSec, base.Source, base.CacheMode = in.SessionCacheTTLSec, TTLSourceResponse1h, CacheModeExplicit
		if prior.ExtendedTTLSec > 0 && in.SessionCacheTTLSec >= prior.ExtendedTTLSec && prior.ExtendedWriteCostFactor > 0 {
			base.WriteCostFactor = prior.ExtendedWriteCostFactor
		} else if prior.Write1hCostFactor > 0 {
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
