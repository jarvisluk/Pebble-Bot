package hub

import (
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
// whenever fillPct >= 50% (covering both soft and hard states without skipping >=75% jumps).
func formatContextBudgetBadge(contextTokens, windowTokens int) string {
	if contextTokens <= 0 || windowTokens <= 0 {
		return ""
	}
	fillPct := contextTokens * 100 / windowTokens
	if fillPct < contextBudgetBadgeMinFillPct {
		return ""
	}
	return fmt.Sprintf(
		"[Context: %d%% (%s/%s) · After finishing this milestone/subtask, call compact_context(topic, summary, keyFiles, openTasks) to fold completed work (defaults to after_turn so next turn starts slim; pass timing='on_cold' to keep warm cache).]",
		fillPct,
		formatCompactTokenCount(contextTokens),
		formatCompactTokenCount(windowTokens),
	)
}
