package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"fmt"
	"strings"
)

const (
	defaultModelContextWindowTokens  = 200_000
	coldTurnIdleThresholdSec         = 2700 // 45 minutes
	coldTurnOpportunisticMinTokens   = 100_000
	coldResetRotationRecordMinTokens = 24_000
	contextBudgetBadgeMinFillPct     = 50
	hotCompactThresholdPct           = 65
	longContextCliffSafetyPct        = 90
)

// modelContextWindowCatalog returns the known native context window size (in tokens) for a model identifier.
// When the model is unknown or empty, it falls back conservatively to 200,000 tokens so a larger global cap
// never masks real saturation on 128K-200K models.
func modelContextWindowCatalog(model string) int {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	if m == "" || m == "default" || m == "auto" {
		return defaultModelContextWindowTokens
	}
	switch {
	case strings.HasPrefix(m, "gemini-") || strings.Contains(m, "gemini"):
		return 1_000_000
	case strings.HasPrefix(m, "claude-") || strings.Contains(m, "claude"):
		if strings.Contains(m, "[1m]") || strings.Contains(m, "-1m") || strings.HasSuffix(m, ":1m") {
			return 1_000_000
		}
		return 200_000
	case strings.HasPrefix(m, "gpt-5") || strings.Contains(m, "codex") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "o4"):
		return 200_000
	case strings.HasPrefix(m, "deepseek-") || strings.Contains(m, "deepseek"):
		return 128_000
	default:
		return defaultModelContextWindowTokens
	}
}

// effectiveContextWindowTokensForModel resolves the effective context window by taking min(modelWindow, budgetCap),
// where modelWindow comes from runtime telemetry if available or modelContextWindowCatalog(model) otherwise,
// and budgetCap comes from an explicit SessionContextConfig.ContextWindowTokens or DefaultSessionContextWindowTokens (200K).
func effectiveContextWindowTokensForModel(sc *config.SessionContextConfig, model string, reportedWindow int) int {
	modelWindow := reportedWindow
	if modelWindow <= 0 {
		modelWindow = modelContextWindowCatalog(model)
	}
	budgetCap := config.DefaultSessionContextWindowTokens
	if sc != nil && sc.HasExplicitContextWindow() {
		budgetCap = sc.ContextWindowTokens
	}
	if modelWindow > 0 && modelWindow < budgetCap {
		return modelWindow
	}
	return budgetCap
}

// effectiveAutoCompactThresholdTokens computes the token threshold for auto-compaction,
// capped strictly below any model long-context pricing cliff (e.g., 90K for Haiku 5.5's
// 100K 5x pricing cliff).
func effectiveAutoCompactThresholdTokens(windowTokens, thresholdPct int, model string) int {
	if windowTokens <= 0 || thresholdPct <= 0 {
		return 0
	}
	thresh := windowTokens * thresholdPct / 100
	if cliff := harness.LongContextThresholdForModel(model); cliff > 0 {
		capTokens := cliff * longContextCliffSafetyPct / 100
		if capTokens > 0 && (thresh <= 0 || thresh > capTokens) {
			thresh = capTokens
		}
	}
	return thresh
}

// computeCompactionThresholds computes the unified effective working budget along with
// soft (50%), hot (65%), and hard (75% or 90% of model pricing cliff) thresholds so
// soft reminders, 3-tier default checkpoint timing, and hard auto-compaction share one scale.
func computeCompactionThresholds(windowTokens, softPct, hardPct int, modelName string) (effectiveBudget, softTokens, hotTokens, hardTokens int) {
	effectiveBudget = windowTokens
	hardTokens = effectiveAutoCompactThresholdTokens(windowTokens, hardPct, modelName)
	rawHard := 0
	if windowTokens > 0 && hardPct > 0 {
		rawHard = windowTokens * hardPct / 100
	}
	if hardTokens > 0 && rawHard > 0 && hardTokens < rawHard && hardPct > 0 {
		effectiveBudget = hardTokens * 100 / hardPct
	}
	if effectiveBudget > 0 && softPct > 0 {
		softTokens = effectiveBudget * softPct / 100
	}
	if hardTokens > 0 && softTokens >= hardTokens {
		if hardPct > 0 && softPct > 0 && softPct < hardPct {
			softTokens = hardTokens * softPct / hardPct
		}
		if softTokens >= hardTokens && hardTokens > 1 {
			softTokens = hardTokens - 1
		}
	}
	if effectiveBudget > 0 {
		hotTokens = effectiveBudget * hotCompactThresholdPct / 100
	}
	if hardTokens > 0 && (hotTokens <= 0 || hotTokens > hardTokens) {
		hotTokens = hardTokens
	}
	return effectiveBudget, softTokens, hotTokens, hardTokens
}

// resolveDefaultCheckpointTiming implements the 3-tier watermark default strategy:
//   - Normal zone (< 65% of effective working budget): "on_cold" (preserve warm cache)
//   - High zone (>= 65% and < hard threshold): "after_turn" (clean hot rotation before 75% hard compact)
//   - Hard zone (>= hard threshold / 90% cliff): "after_turn"
func resolveDefaultCheckpointTiming(gate CompactionGateResult) (timing, zone string, fillPct int) {
	budget := gate.EffectiveBudgetTokens
	if budget <= 0 {
		budget = gate.ContextWindowTokens
	}
	if budget > 0 && gate.ContextTokens > 0 {
		fillPct = gate.ContextTokens * 100 / budget
	}
	hotTokens := gate.HotCompactTokens
	if hotTokens <= 0 && budget > 0 {
		hotTokens = budget * hotCompactThresholdPct / 100
		if gate.HardCompactTokens > 0 && hotTokens > gate.HardCompactTokens {
			hotTokens = gate.HardCompactTokens
		}
	}
	if gate.HardCompactTokens > 0 && gate.ContextTokens >= gate.HardCompactTokens {
		return "after_turn", "hard", fillPct
	}
	if hotTokens > 0 && gate.ContextTokens >= hotTokens {
		return "after_turn", "high", fillPct
	}
	return "on_cold", "normal", fillPct
}

type stagedOnColdRotationInput struct {
	HasStagedOnCold     bool
	IdleSec             int
	LastTurnDurationSec int
	ResolvedTTL         cachewindow.ResolvedTTL
	AlreadyRotating     bool
}

type stagedOnColdRotationDecision struct {
	ShouldRotate    bool
	EffectiveTTLSec int
	TTLSource       string
	ElapsedSec      int
}

// evaluateStagedOnColdRotation checks whether a session with a staged on_cold milestone
// checkpoint has idled past its model's real cache TTL and should rotate cleanly now,
// unlocking low/mid-context on_cold checkpoints without requiring the 45m/100K fallback gate.
func evaluateStagedOnColdRotation(in stagedOnColdRotationInput) stagedOnColdRotationDecision {
	out := stagedOnColdRotationDecision{
		EffectiveTTLSec: in.ResolvedTTL.TTLSec,
		TTLSource:       in.ResolvedTTL.Source,
		ElapsedSec:      in.IdleSec,
	}
	if !in.HasStagedOnCold || in.AlreadyRotating || in.IdleSec <= 0 || in.ResolvedTTL.TTLSec <= 0 {
		return out
	}
	elapsed := in.IdleSec
	if in.ResolvedTTL.TTLAnchor == cachewindow.TTLAnchorRequestStart && in.LastTurnDurationSec > 0 {
		elapsed += in.LastTurnDurationSec
	}
	out.ElapsedSec = elapsed
	out.ShouldRotate = elapsed >= in.ResolvedTTL.TTLSec
	return out
}

// isRetiredWarmRotationReason reports whether a cachewindow rotation reason represents a retired mid-burst
// warm rotation that should never break an active prompt cache.
func isRetiredWarmRotationReason(reason string) bool {
	return reason == "warm_bloat_cost"
}

type coldTurnPolicyInput struct {
	IdleSec               int
	ModelSwitchForceFresh bool
	StaleRemoteOwner      bool
	PrevContextTokens     int
	AlreadyRotating       bool
}

type coldTurnPolicyDecision struct {
	IsCold              bool
	ShouldCompactRotate bool
	Reason              string
}

// evaluateColdTurnOpportunisticCompaction evaluates L2 cold-turn opportunistic compaction:
// when a turn is cold (45+ min idle, model switch forcing fresh runtime, or cross-host takeover)
// and prior context reached >= 100K tokens without an already-scheduled rotation, it recommends
// a clean cold-turn compaction handoff.
func evaluateColdTurnOpportunisticCompaction(in coldTurnPolicyInput) coldTurnPolicyDecision {
	isCold := in.IdleSec >= coldTurnIdleThresholdSec || in.ModelSwitchForceFresh || in.StaleRemoteOwner
	if !isCold || in.AlreadyRotating || in.PrevContextTokens < coldTurnOpportunisticMinTokens {
		return coldTurnPolicyDecision{IsCold: isCold}
	}
	reason := "cold_turn_compact"
	switch {
	case in.StaleRemoteOwner:
		reason = "cross_host_superseded"
	case in.ModelSwitchForceFresh:
		reason = "model_switched"
	}
	return coldTurnPolicyDecision{
		IsCold:              true,
		ShouldCompactRotate: true,
		Reason:              reason,
	}
}

func formatCompactTokenCount(tokens int) string {
	if tokens >= 1_000_000 {
		if tokens%1_000_000 == 0 {
			return fmt.Sprintf("%dM", tokens/1_000_000)
		}
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000.0)
	}
	if tokens >= 1000 {
		return fmt.Sprintf("%dK", (tokens+500)/1000)
	}
	return fmt.Sprintf("%d", tokens)
}

// formatContextBudgetBadge builds the passive inline context budget badge appended to the user turn tail
// whenever fillPct >= 50% (aligned with the 3-tier watermark strategy: 50%-64% stages on_cold by default,
// >=65% auto-upgrades to after_turn before the 75% hard compact).
func formatContextBudgetBadge(contextTokens, windowTokens int) string {
	if contextTokens <= 0 || windowTokens <= 0 {
		return ""
	}
	fillPct := contextTokens * 100 / windowTokens
	if fillPct < contextBudgetBadgeMinFillPct {
		return ""
	}
	if fillPct >= hotCompactThresholdPct {
		return fmt.Sprintf(
			"[Context: %d%% (%s/%s) · High watermark (>=65%%). After finishing this milestone/subtask, call compact_context(topic, summary, keyFiles, openTasks) to rotate cleanly (auto-selects after_turn before 75%% hard compact; pass timing='on_cold' to keep warm cache).]",
			fillPct,
			formatCompactTokenCount(contextTokens),
			formatCompactTokenCount(windowTokens),
		)
	}
	return fmt.Sprintf(
		"[Context: %d%% (%s/%s) · After finishing this milestone/subtask, call compact_context(topic, summary, keyFiles, openTasks) to stage an on_cold checkpoint (default <65%% keeps warm cache; auto-upgrades to after_turn at >=65%%).]",
		fillPct,
		formatCompactTokenCount(contextTokens),
		formatCompactTokenCount(windowTokens),
	)
}
