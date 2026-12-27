package hub

import (
	"bot-hub/internal/config"
	"strings"
)

// ModelTargetOptions describes the inputs for resolving an effective
// (harness, model) pair across Hub orchestration paths (SpawnTask, Ripples,
// Routines, and BackgroundModel).
type ModelTargetOptions struct {
	// Bot is the owning bot configuration, if any.
	Bot *config.BotConfig
	// RequestedHarness and RequestedModel are explicit per-call overrides.
	RequestedHarness string
	RequestedModel   string
	// FallbackHarness is used when neither RequestedHarness nor Bot.Harness is set.
	FallbackHarness string
	// UseSubagentDefaults delegates to BotConfig.ResolveSubagentTarget when Bot != nil.
	UseSubagentDefaults bool
}

// ResolvedModelTarget is the normalized harness/model pair produced by
// ResolveHarnessAndModel.
type ResolvedModelTarget struct {
	Harness        string
	Model          string
	ModelInherited bool
}

// ResolveHarnessAndModel is the Hub-level single source of truth for resolving
// an effective (harness, model) target from request overrides, bot defaults,
// subagent defaults, and hub-level DefaultModelFor(harness).
func ResolveHarnessAndModel(cfg *config.HubConfig, opts ModelTargetOptions) ResolvedModelTarget {
	reqH := strings.TrimSpace(opts.RequestedHarness)
	reqM := strings.TrimSpace(opts.RequestedModel)

	if opts.UseSubagentDefaults && opts.Bot != nil {
		h, m := opts.Bot.ResolveSubagentTarget(cfg, reqH, reqM)
		return ResolvedModelTarget{
			Harness:        h,
			Model:          m,
			ModelInherited: reqM == "",
		}
	}

	targetHarness := reqH
	if targetHarness == "" && opts.Bot != nil {
		targetHarness = strings.TrimSpace(opts.Bot.Harness)
	}
	if targetHarness == "" {
		targetHarness = strings.TrimSpace(opts.FallbackHarness)
	}

	targetModel := reqM
	inherited := false
	if targetModel == "" {
		if opts.Bot != nil && targetHarness == strings.TrimSpace(opts.Bot.Harness) {
			targetModel = strings.TrimSpace(opts.Bot.Model)
			inherited = opts.Bot.ModelInherited
		} else if cfg != nil && targetHarness != "" {
			targetModel = strings.TrimSpace(cfg.DefaultModelFor(targetHarness))
			inherited = true
		}
	}

	return ResolvedModelTarget{
		Harness:        targetHarness,
		Model:          targetModel,
		ModelInherited: inherited,
	}
}
