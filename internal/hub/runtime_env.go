package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/runtimeenv"
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

func (h *Hub) runtimeBootstrapManager() *runtimeenv.BootstrapManager {
	if h == nil {
		return runtimeenv.NewBootstrapManager("")
	}
	h.runtimeBootstrapOnce.Do(func() {
		stateDir := ""
		if h.mediaDir != "" {
			stateDir = filepath.Dir(h.mediaDir)
		} else if h.cfg != nil && strings.TrimSpace(h.cfg.ProjectRoot) != "" {
			stateDir = filepath.Join(strings.TrimSpace(h.cfg.ProjectRoot), "state")
		}
		h.runtimeBootstrapMgr = runtimeenv.NewBootstrapManager(stateDir)
	})
	return h.runtimeBootstrapMgr
}

func (h *Hub) allDeclaredRequiredBins() []string {
	if h == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	add := func(bins []string) {
		for _, b := range bins {
			b = strings.TrimSpace(b)
			if b == "" {
				continue
			}
			if _, dup := seen[b]; !dup {
				seen[b] = struct{}{}
				out = append(out, b)
			}
		}
	}
	for _, b := range h.Bots() {
		add(b.RequiresBins)
		for _, sc := range b.Schedules {
			add(sc.RequiresBins)
		}
	}
	return out
}

func mergeRequiredBins(botBins, schedBins []string) []string {
	if len(botBins) == 0 && len(schedBins) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(botBins)+len(schedBins))
	out := make([]string, 0, len(botBins)+len(schedBins))
	for _, list := range [][]string{botBins, schedBins} {
		for _, raw := range list {
			b := strings.TrimSpace(raw)
			if b == "" {
				continue
			}
			if _, dup := seen[b]; dup {
				continue
			}
			seen[b] = struct{}{}
			out = append(out, b)
		}
	}
	return out
}

func mergeUniqueEnvRefs(botRefs, extraRefs []string) []string {
	if len(botRefs) == 0 && len(extraRefs) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(botRefs)+len(extraRefs))
	out := make([]string, 0, len(botRefs)+len(extraRefs))
	for _, list := range [][]string{botRefs, extraRefs} {
		for _, raw := range list {
			r := strings.TrimSpace(raw)
			if r == "" {
				continue
			}
			if _, dup := seen[r]; dup {
				continue
			}
			seen[r] = struct{}{}
			out = append(out, r)
		}
	}
	return out
}

func (h *Hub) missingVaultEnvRefs(bot config.BotConfig, extraRefs []string) []string {
	refs := mergeUniqueEnvRefs(h.customHarnessEnvRefs(bot.Harness), mergeUniqueEnvRefs(bot.EnvRefs, extraRefs))
	if len(refs) == 0 {
		return nil
	}
	v, err := h.EnsureVault()
	if err != nil || v == nil {
		return refs
	}
	_, _, missing, _ := v.ResolveEnvRefs(refs, h.selfCanonicalScheduleID(), bot.ID)
	return missing
}

func (h *Hub) EnsureBotRuntimeReady(ctx context.Context, botID, overrideSetupCmd string, extraEnvRefs []string, force bool) (runtimeenv.BootstrapResult, error) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return runtimeenv.BootstrapResult{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	setupCmd := strings.TrimSpace(overrideSetupCmd)
	if setupCmd == "" {
		setupCmd = strings.TrimSpace(bot.SetupCommand)
	}
	if setupCmd == "" {
		return runtimeenv.BootstrapResult{BotID: bot.ID, Skipped: true}, nil
	}
	vaultEnv, _ := h.ResolveExecutionVaultEnv(bot, extraEnvRefs, "bootstrap")
	extraEnv := make(map[string]string, len(bot.Env)+len(vaultEnv))
	redact := make([]string, 0, len(vaultEnv))
	for k, v := range vaultEnv {
		if k != "" && !config.IsBlockedVaultEnvKey(k) {
			extraEnv[k] = v
			if len(v) >= 4 {
				redact = append(redact, v)
			}
		}
	}
	for k, v := range bot.Env {
		if k != "" {
			extraEnv[k] = v
		}
	}
	sharedDir := ""
	if h.cfg != nil {
		sharedDir = h.cfg.SharedDir
	}
	config.ApplyWorkspacePathEnv(extraEnv, bot.Workspace, sharedDir)
	return h.runtimeBootstrapManager().EnsureReady(ctx, runtimeenv.BootstrapRequest{
		BotID:         bot.ID,
		Workdir:       bot.Workspace,
		SetupCommand:  setupCmd,
		ExtraEnv:      extraEnv,
		RedactSecrets: redact,
		Force:         force,
	})
}

func (h *Hub) PreflightSchedule(bot config.BotConfig, sched config.ScheduleConfig) runtimeenv.PreflightResult {
	setupCmd := strings.TrimSpace(sched.SetupCommand)
	if setupCmd == "" {
		setupCmd = strings.TrimSpace(bot.SetupCommand)
	}
	reqBins := mergeRequiredBins(bot.RequiresBins, sched.RequiresBins)
	refs := mergeUniqueEnvRefs(bot.EnvRefs, sched.EnvRefs)
	res := h.runtimeBootstrapManager().Preflight(runtimeenv.PreflightRequest{
		BotID:        bot.ID,
		Workdir:      bot.Workspace,
		RequiresBins: reqBins,
		SetupCommand: setupCmd,
		EnvRefs:      refs,
		MissingEnvRefsFn: func(checkRefs []string) []string {
			return h.missingVaultEnvRefs(bot, checkRefs)
		},
	})
	var portIssues []config.RoutinePortabilityIssue
	portIssues = append(portIssues, config.CheckRoutinePortability(sched)...)
	portIssues = append(portIssues, config.CheckRoutineWorkspaceScripts(bot.Workspace, sched)...)
	if len(portIssues) > 0 {
		mapped := make([]runtimeenv.PortabilityIssue, 0, len(portIssues))
		for _, iss := range portIssues {
			mapped = append(mapped, runtimeenv.PortabilityIssue{
				Code:     iss.Code,
				Field:    iss.Field,
				Severity: iss.Severity,
				Match:    iss.Match,
				Message:  iss.Message,
			})
			if iss.Severity == config.PortabilitySeverityError {
				res.Ready = false
			}
		}
		res.PortabilityIssues = mapped
	}
	return res
}

func (h *Hub) PreflightBot(botID string) (runtimeenv.PreflightResult, error) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return runtimeenv.PreflightResult{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	return h.PreflightSchedule(bot, config.ScheduleConfig{}), nil
}

func (h *Hub) PreflightRoutine(botID, routineID string) (runtimeenv.PreflightResult, error) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return runtimeenv.PreflightResult{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	rid := strings.TrimSpace(routineID)
	for _, sc := range bot.Schedules {
		if sc.EffectiveID() == rid {
			return h.PreflightSchedule(bot, sc), nil
		}
	}
	return runtimeenv.PreflightResult{}, fmt.Errorf("routine %q not found: %w", routineID, ErrRoutineNotFound)
}
