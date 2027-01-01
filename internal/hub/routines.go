package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

type IsolatedOptions struct {
	Source, Harness, Model, PermissionMode, MCPRole string
	TimeoutSec                                      int
	TextOnly                                        bool
	EnvRefs                                         []string
	MCPAllow                                        []string
	MCPDeny                                         []string
	ExtraEnv                                        map[string]string
	OnToolUse                                       func(toolName string)
}
type RoutinePatch struct {
	Name               *string `json:"name,omitempty"`
	EveryMinutes       *int    `json:"everyMinutes,omitempty"`
	DailyAt            *string `json:"dailyAt,omitempty"`
	Cron               *string `json:"cron,omitempty"`
	RunAt              *string `json:"runAt,omitempty"`
	Timezone           *string `json:"timezone,omitempty"`
	WebhookTrigger     *bool   `json:"webhookTrigger,omitempty"`
	WebhookSecret      *string `json:"webhookSecret,omitempty"`
	ClearWebhookSecret *bool   `json:"clearWebhookSecret,omitempty"`
	WebhookURL         *string `json:"webhookUrl,omitempty"`
	WatchCommand       *string `json:"watchCommand,omitempty"`
	WatchTimeoutSec    *int    `json:"watchTimeoutSec,omitempty"`
	Prompt             *string `json:"prompt,omitempty"`
	Harness            *string `json:"harness,omitempty"`
	Model              *string `json:"model,omitempty"`
	MainDelivery       *string `json:"mainDelivery,omitempty"`
	TargetDevice       *string `json:"targetDevice,omitempty"`
	FailoverPolicy     *string `json:"failoverPolicy,omitempty"`
	OnError            *string `json:"onError,omitempty"`
	PermissionMode     *string   `json:"permissionMode,omitempty"`
	EnvRefs            *[]string `json:"envRefs,omitempty"`
	RequiresBins       *[]string `json:"requiresBins,omitempty"`
	SetupCommand       *string   `json:"setupCommand,omitempty"`
	WorkloadKey        *string   `json:"workloadKey,omitempty"`
	Enabled            *bool     `json:"enabled,omitempty"`
}

func (p RoutinePatch) IsEnabledOnly() bool {
	return p.Enabled != nil && p == RoutinePatch{Enabled: p.Enabled}
}

func (h *Hub) RunIsolated(ctx context.Context, botID, prompt string, opts IsolatedOptions) (*harness.TurnResult, error) {
	if h.IsDraining() && !h.isBotActiveForDrain(botID) {
		return nil, ErrHubDraining
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var bot config.BotConfig
	var hubURL, cfgPath string
	var mcpCmd []string
	if ok {
		bot = lane.bot
		hubURL = h.cfg.HTTP.BaseURL()
		cfgPath = h.cfg.ConfigPath
		mcpCmd = config.MCPCommand(h.cfg, bot.ID)
	}
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	if strings.TrimSpace(opts.Harness) != "" || strings.TrimSpace(opts.Model) != "" {
		h.lanesMu.RLock()
		resolved := ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
			Bot:              &bot,
			RequestedHarness: opts.Harness,
			RequestedModel:   opts.Model,
		})
		h.lanesMu.RUnlock()
		bot.Harness, bot.Model, bot.ModelInherited = resolved.Harness, resolved.Model, resolved.ModelInherited
	}
	if opts.TimeoutSec > 0 {
		bot.TimeoutSec = opts.TimeoutSec
	}
	permMode := bot.EffectivePermissionMode()
	if norm, err := config.NormalizePermissionMode(opts.PermissionMode); err == nil && norm != "" {
		permMode, bot.PermissionMode, bot.AutoApprove = norm, norm, nil
	}
	runner, err := h.registry.Get(bot.Harness)
	if err != nil {
		return nil, err
	}
	h.activeEphemeralMu.Lock()
	h.activeEphemeral[bot.Harness]++
	h.activeEphemeralMu.Unlock()
	defer func() {
		h.activeEphemeralMu.Lock()
		if h.activeEphemeral[bot.Harness] > 0 {
			h.activeEphemeral[bot.Harness]--
		}
		h.activeEphemeralMu.Unlock()
		h.flushPendingReload(bot.Harness)
	}()
	role := strings.TrimSpace(opts.MCPRole)
	isComputerUse, isTextOnly := strings.EqualFold(role, "computer_use"), opts.TextOnly || opts.Source == "memory_dream" || opts.Source == "memory_flush"
	if isTextOnly {
		tmpDir, mkErr := os.MkdirTemp("", "pebble-textonly-*")
		if mkErr != nil {
			return nil, fmt.Errorf("create text-only workspace: %w", mkErr)
		}
		defer os.RemoveAll(tmpDir)
		bot.Workspace = tmpDir
	}
	var platPath string
	var sysPromptAppend string
	if !isTextOnly && !isComputerUse {
		platPath = h.platformInstructionsPath()
		skipWS := isTextOnly || isComputerUse
		injectUser := h.shouldInjectSharedUserMDInPrompt(bot.Harness, bot.Workspace, true, skipWS)
		switch fastLowerTrimHub(bot.Harness) {
		case "opencode":
			// OpenCode loads _shared/PEBBLE.md and _shared/USER.md from bot.Workspace/opencode.json.
			// Only inject USER.md via SystemPromptAppend if opencode.json does not already include it.
			if injectUser {
				sysPromptAppend = formatSharedUserRulesBlock(h.SharedUserMD())
			}
		case "agy":
			// AGY loads .agents/rules/user-prefs.md natively when synced above; only inject via
			// SystemPromptAppend if syncing user-prefs.md failed.
			if injectUser {
				var parts []string
				if plat := readStatCachedInstructionFile(platPath); plat != "" {
					parts = append(parts, plat)
				}
				if userBlock := formatSharedUserRulesBlock(h.SharedUserMD()); userBlock != "" {
					parts = append(parts, userBlock)
				}
				sysPromptAppend = strings.Join(parts, "\n\n")
			}
		default:
			var parts []string
			if plat := readStatCachedInstructionFile(platPath); plat != "" {
				parts = append(parts, plat)
			}
			if injectUser {
				if userBlock := formatSharedUserRulesBlock(h.SharedUserMD()); userBlock != "" {
					parts = append(parts, userBlock)
				}
			}
			sysPromptAppend = strings.Join(parts, "\n\n")
		}
	}
	effectivePrompt := prompt
	if !isTextOnly && !strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		if snap := h.buildMemorySnapshot(ctx, bot, min(h.memorySnapshotMaxChars(), 4000)); snap != "" {
			effectivePrompt = snap + "\n\n" + effectivePrompt
		}
	}
	var scopedTok string
	var mcpEnv map[string]string
	var vaultSecrets []string
	extraEnv := make(map[string]string, len(opts.ExtraEnv)+8)
	if isTextOnly {
		mcpCmd = nil
		for k, v := range opts.ExtraEnv {
			if k != "" && v != "" {
				extraEnv[k] = v
			}
		}
		if h.memoryDisableClaudeAutoMemory() {
			if _, overridden := bot.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !overridden {
				extraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
			}
		}
	} else {
		scopedTok = h.IssueScopedToken(ScopedTokenClaims{BotID: bot.ID, DeviceID: strings.TrimSpace(opts.ExtraEnv["PEBBLE_DEVICE_ID"]), Role: role, CanApprove: false})
		defer h.RevokeScopedToken(scopedTok)
		for k, v := range h.botBrowserEnv(bot) {
			if k != "" && v != "" {
				extraEnv[k] = v
			}
		}
		for k, v := range opts.ExtraEnv {
			if k != "" && v != "" {
				extraEnv[k] = v
			}
		}
		vaultSecrets = h.injectVaultEnv(bot, opts.EnvRefs, "", extraEnv)
		extraEnv["PEBBLE_URL"], extraEnv["PEBBLE_BOT_ID"], extraEnv["PEBBLE_HOP"] = hubURL, bot.ID, "0"
		sharedDir := ""
		if h.cfg != nil {
			sharedDir = h.cfg.SharedDir
		}
		config.ApplyWorkspacePathEnv(extraEnv, bot.Workspace, sharedDir)
		if cfgPath != "" && !isComputerUse {
			extraEnv["PEBBLE_CONFIG"] = cfgPath
		} else {
			delete(extraEnv, "PEBBLE_CONFIG")
		}
		if h.memoryDisableClaudeAutoMemory() {
			if _, overridden := bot.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !overridden {
				extraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
			}
		}
		if scopedTok != "" {
			extraEnv["PEBBLE_API_TOKEN"], mcpEnv = scopedTok, map[string]string{"PEBBLE_API_TOKEN": scopedTok}
		}
		if role != "" {
			if extraEnv["PEBBLE_MCP_ROLE"] = role; mcpEnv == nil {
				mcpEnv = make(map[string]string, 1)
			}
			mcpEnv["PEBBLE_MCP_ROLE"] = role
		}
		if !isComputerUse {
			gAllow, gDeny := h.globalMCPPolicy()
			allow := opts.MCPAllow
			if len(allow) == 0 {
				allow = mergeMCPPolicyLists(gAllow, bot.MCPAllow)
			} else {
				allow = mergeMCPPolicyLists(gAllow, allow)
			}
			deny := mergeMCPPolicyLists(gDeny, append(append([]string(nil), bot.MCPDeny...), opts.MCPDeny...))
			mcpEnv = applyExternalMCPEnv(mcpEnv, allow, deny)
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	cancelID := h.registerIsolatedCancel(bot.ID, cancel)
	defer func() {
		cancel()
		h.unregisterIsolatedCancel(bot.ID, cancelID)
	}()
	var toolMu sync.Mutex
	var toolOrder []string
	toolCounts := make(map[string]int)
	var res *harness.TurnResult
	for transientRetries := 0; ; transientRetries++ {
		res, err = harness.RunTurnWithRedaction(runCtx, runner, harness.RunOptions{
			Bot: bot, Prompt: effectivePrompt, SessionID: "", Ephemeral: true, NoPool: true, TextOnly: isTextOnly, SkipWorkspaceWrites: isTextOnly || isComputerUse, WorkspaceSandbox: bot.WorkspaceSandbox, InheritHostConfig: !h.StrictHarnessIsolation(), PermissionMode: permMode, PlatformInstructionsPath: platPath, SystemPromptAppend: sysPromptAppend, MCPCommand: mcpCmd, MCPEnv: mcpEnv, ExtraEnv: extraEnv, RedactSecrets: vaultSecrets,
			OnToolUse: func(toolName string) {
				if toolName != "" {
					toolMu.Lock()
					if toolCounts[toolName] == 0 {
						toolOrder = append(toolOrder, toolName)
					}
					toolCounts[toolName]++
					toolMu.Unlock()
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse(toolName)
				}
			},
		})
		toolMu.Lock()
		tc := len(toolOrder)
		toolMu.Unlock()
		if res != nil && len(res.Tools) > tc {
			tc = len(res.Tools)
		}
		if err != nil && transientRetries < maxTransientTurnRetries && !h.isClosed() && shouldRetryTransientTurn(runCtx, err, tc, 0) {
			delay, classified := h.retryBackoffDuration(transientRetries), harness.ClassifyError(err, "")
			log.Printf("[routines] transient error on isolated run bot=%s source=%s (attempt %d/%d, kind=%s): %v; retrying in %s", bot.ID, opts.Source, transientRetries+1, maxTransientTurnRetries+1, classified.Kind, err, delay)
			if sleepErr := sleepWithContext(runCtx, delay); sleepErr != nil {
				err = sleepErr
				break
			}
			continue
		}
		break
	}
	if err != nil {
		return res, err
	}
	if res != nil {
		harness.EnsureUsageCost(cmp.Or(strings.TrimSpace(res.Model), strings.TrimSpace(bot.Model)), &res.Usage)
	}
	toolMu.Lock()
	res.Tools = formatToolCounts(toolOrder, toolCounts)
	toolMu.Unlock()
	return res, nil
}
func applyExternalMCPEnv(mcpEnv map[string]string, allow, deny []string) map[string]string {
	if len(allow) > 0 {
		if mcpEnv == nil {
			mcpEnv = make(map[string]string, 2)
		}
		mcpEnv["PEBBLE_MCP_EXTERNAL_ALLOW"] = strings.Join(allow, ",")
	}
	if len(deny) > 0 {
		if mcpEnv == nil {
			mcpEnv = make(map[string]string, 1)
		}
		mcpEnv["PEBBLE_MCP_EXTERNAL_DENY"] = strings.Join(deny, ",")
	}
	return mcpEnv
}
func (h *Hub) AppendRoutineReceipt(botID, routineName, text string, durMs int64, costUSD float64, inTok, outTok int) state.ChatMessage {
	return h.AppendRoutineReceiptWithMeta(botID, routineName, text, durMs, costUSD, inTok, outTok, nil, nil)
}
func (h *Hub) AppendRoutineReceiptWithStage(botID, routineName, text string, durMs int64, costUSD float64, inTok, outTok int, stage *state.StageRef) state.ChatMessage {
	return h.AppendRoutineReceiptWithMeta(botID, routineName, text, durMs, costUSD, inTok, outTok, stage, nil)
}
func (h *Hub) AppendRoutineReceiptWithMeta(botID, routineName, text string, durMs int64, costUSD float64, inTok, outTok int, stage *state.StageRef, modelFallback *state.ModelFallbackInfo) state.ChatMessage {
	var sessID string
	var turn int
	if h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			sessID, turn = rec.ID, rec.TurnCount
		}
	}
	return h.appendMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turn, Role: "assistant", From: "routine:" + routineName, Text: text, Stage: stage, ModelFallback: state.CloneModelFallbackInfo(modelFallback), DurationMs: durMs, CostUSD: costUSD, InputTokens: inTok, OutputTokens: outTok})
}
type RoutineFailureContext struct {
	ConsecutiveFailures  int
	FirstFailedAt        time.Time
	FailingDuration      time.Duration
	InBackoff            bool
	BackoffUntil         time.Time
	NextRunAt            time.Time
	SameHostOtherFailing int
	SameHostTotalFailing int
	EscalationReason     string
	ModelFailureContext  string
}

func FormatRoutineFailureContext(ctx *RoutineFailureContext) string {
	if ctx == nil || ctx.ConsecutiveFailures <= 0 {
		return ""
	}
	var lines []string
	if reason := strings.TrimSpace(ctx.EscalationReason); reason != "" {
		lines = append(lines, fmt.Sprintf("Escalation: %s", reason))
	}
	if !ctx.FirstFailedAt.IsZero() {
		lines = append(lines, fmt.Sprintf("Consecutive failures: %d (failing for %s, since %s)",
			ctx.ConsecutiveFailures, formatCompactDuration(ctx.FailingDuration), ctx.FirstFailedAt.UTC().Format(time.RFC3339)))
	} else {
		lines = append(lines, fmt.Sprintf("Consecutive failures: %d", ctx.ConsecutiveFailures))
	}
	if ctx.InBackoff {
		backoffLine := "Backoff: active"
		if !ctx.BackoffUntil.IsZero() {
			backoffLine += fmt.Sprintf(" (until %s)", ctx.BackoffUntil.UTC().Format(time.RFC3339))
		}
		if !ctx.NextRunAt.IsZero() {
			backoffLine += fmt.Sprintf("; next scheduled run: %s", ctx.NextRunAt.UTC().Format(time.RFC3339))
		}
		lines = append(lines, backoffLine)
	} else {
		backoffLine := "Backoff: none"
		if !ctx.NextRunAt.IsZero() {
			backoffLine += fmt.Sprintf(" (next scheduled run: %s)", ctx.NextRunAt.UTC().Format(time.RFC3339))
		}
		lines = append(lines, backoffLine)
	}
	lines = append(lines, fmt.Sprintf("Same-host failing routines: %d other (%d total on this host)",
		ctx.SameHostOtherFailing, max(ctx.SameHostTotalFailing, ctx.SameHostOtherFailing+1)))
	if mctx := strings.TrimSpace(ctx.ModelFailureContext); mctx != "" {
		lines = append(lines, mctx)
	}
	return strings.Join(lines, "\n")
}

func (h *Hub) AppendRoutineError(botID, routineName, errText string) state.ChatMessage {
	return h.AppendRoutineErrorWithContext(botID, routineName, errText, "", nil)
}
func (h *Hub) AppendRoutineErrorWithTask(botID, routineName, errText, taskID string) state.ChatMessage {
	return h.AppendRoutineErrorWithContext(botID, routineName, errText, taskID, nil)
}
func (h *Hub) AppendRoutineErrorWithContext(botID, routineName, errText, taskID string, failCtx *RoutineFailureContext) state.ChatMessage {
	var sessID string
	var turn int
	if h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			sessID, turn = rec.ID, rec.TurnCount
		}
	}
	name, detail := strings.TrimSpace(routineName), strings.TrimSpace(errText)
	detail = cmp.Or(detail, "execution failed")
	text := detail
	if name != "" {
		text = fmt.Sprintf("Routine %q failed: %s", name, detail)
	}
	if ctxBlock := FormatRoutineFailureContext(failCtx); ctxBlock != "" {
		text += "\n" + ctxBlock
	}
	var stage *state.StageRef
	if tid := strings.TrimSpace(taskID); tid != "" {
		stage = &state.StageRef{Kind: "task", Title: name, TaskID: tid}
	}
	var notice *state.LocalizedNotice
	if name != "" {
		notice = state.NewLocalizedNotice(state.NoticeRoutineFailed, map[string]string{"name": name, "detail": detail})
	}
	return h.appendMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turn, Role: "system", From: "error", Text: text, Notice: notice, Stage: stage})
}
func (h *Hub) AppendRoutineNoticeWithTask(botID, routineName, noticeText, taskID string) state.ChatMessage {
	var sessID string
	var turn int
	if h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			sessID, turn = rec.ID, rec.TurnCount
		}
	}
	name, detail := strings.TrimSpace(routineName), strings.TrimSpace(noticeText)
	if detail == "" {
		return state.ChatMessage{}
	}
	text := detail
	if name != "" {
		text = fmt.Sprintf("Routine %q: %s", name, detail)
	}
	var stage *state.StageRef
	if tid := strings.TrimSpace(taskID); tid != "" {
		stage = &state.StageRef{Kind: "task", Title: name, TaskID: tid}
	}
	return h.appendMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turn, Role: "system", From: "system", Text: text, Stage: stage})
}
func formatLegacyModelFallbackNoticeText(routineName string, info *state.ModelFallbackInfo) string {
	if info == nil || !info.HasContent() {
		return ""
	}
	from := cmp.Or(strings.TrimSpace(info.FromDisplayName), HumanizeModelSlug(info.FromModel), strings.TrimSpace(info.FromModel))
	to := cmp.Or(strings.TrimSpace(info.ToDisplayName), HumanizeModelSlug(info.ToModel), strings.TrimSpace(info.ToModel))
	var body string
	switch {
	case from != "" && to != "":
		body = fmt.Sprintf("Model %s was unavailable; ran with %s instead.", from, to)
	case to != "":
		body = fmt.Sprintf("Configured model was unavailable; ran with %s instead.", to)
	default:
		body = "Configured model was unavailable; ran with default model instead."
	}
	name := cmp.Or(strings.TrimSpace(routineName), strings.TrimSpace(info.RoutineName))
	if name != "" {
		return fmt.Sprintf("%s · %s", name, body)
	}
	return body
}
func (h *Hub) AppendRoutineModelFallbackNotice(botID, routineName string, fallback *state.ModelFallbackInfo, taskID string) state.ChatMessage {
	cloned := state.CloneModelFallbackInfo(fallback)
	if cloned == nil {
		return state.ChatMessage{}
	}
	name := cmp.Or(strings.TrimSpace(routineName), strings.TrimSpace(cloned.RoutineName))
	if name != "" {
		cloned.RoutineName = name
	}
	var sessID string
	var turn int
	if h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			sessID, turn = rec.ID, rec.TurnCount
		}
	}
	var stage *state.StageRef
	if tid := strings.TrimSpace(taskID); tid != "" {
		stage = &state.StageRef{Kind: "task", Title: name, TaskID: tid}
	}
	return h.appendMessage(state.ChatMessage{
		BotID:         botID,
		SessionID:     sessID,
		Turn:          turn,
		Role:          "system",
		From:          "system",
		Text:          formatLegacyModelFallbackNoticeText(name, cloned),
		Stage:         stage,
		ModelFallback: cloned,
	})
}
func (h *Hub) ListRoutines(botID string) ([]config.ScheduleConfig, error) {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	lane, ok := h.lanes[botID]
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	out := make([]config.ScheduleConfig, len(lane.bot.Schedules))
	copy(out, lane.bot.Schedules)
	return out, nil
}
func (h *Hub) CreateRoutine(botID string, raw config.ScheduleConfig) (config.ScheduleConfig, error) {
	return h.saveRoutine(botID, raw, "", true, false)
}
func (h *Hub) UpsertRoutine(botID string, raw config.ScheduleConfig) (config.ScheduleConfig, error) {
	return h.saveRoutine(botID, raw, strings.TrimSpace(raw.ID), false, false)
}
func (h *Hub) UpdateRoutine(botID, routineID string, patch RoutinePatch) (config.ScheduleConfig, error) {
	if routineID = strings.TrimSpace(routineID); routineID == "" {
		return config.ScheduleConfig{}, fmt.Errorf("routine id is required: %w", ErrRoutineNotFound)
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	if !ok {
		h.lanesMu.RUnlock()
		return config.ScheduleConfig{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	var base config.ScheduleConfig
	found := false
	for _, sc := range lane.bot.Schedules {
		if sc.EffectiveID() == routineID {
			base, found = sc, true
			break
		}
	}
	h.lanesMu.RUnlock()
	if !found {
		return config.ScheduleConfig{}, fmt.Errorf("routine %q not found: %w", routineID, ErrRoutineNotFound)
	}
	if patch.Name != nil {
		base.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.EveryMinutes != nil {
		base.EveryMinutes = *patch.EveryMinutes
	}
	if patch.DailyAt != nil {
		base.DailyAt = strings.TrimSpace(*patch.DailyAt)
	}
	if patch.Cron != nil {
		base.Cron = strings.TrimSpace(*patch.Cron)
	}
	if patch.RunAt != nil {
		base.RunAt = strings.TrimSpace(*patch.RunAt)
	}
	if patch.Timezone != nil {
		base.Timezone = strings.TrimSpace(*patch.Timezone)
	}
	if patch.WebhookTrigger != nil {
		base.WebhookTrigger = *patch.WebhookTrigger
	}
	if patch.ClearWebhookSecret != nil && *patch.ClearWebhookSecret {
		base.WebhookSecret = ""
	} else if patch.WebhookSecret != nil && strings.TrimSpace(*patch.WebhookSecret) != "" {
		base.WebhookSecret = strings.TrimSpace(*patch.WebhookSecret)
	}
	if patch.WebhookURL != nil {
		base.WebhookURL = strings.TrimSpace(*patch.WebhookURL)
	}
	if patch.WatchCommand != nil {
		base.WatchCommand = strings.TrimSpace(*patch.WatchCommand)
	}
	if patch.WatchTimeoutSec != nil {
		base.WatchTimeoutSec = *patch.WatchTimeoutSec
	}
	if patch.Prompt != nil {
		base.Prompt = strings.TrimSpace(*patch.Prompt)
	}
	if patch.Harness != nil {
		base.Harness = strings.TrimSpace(*patch.Harness)
	}
	if patch.Model != nil {
		base.Model = strings.TrimSpace(*patch.Model)
	}
	if patch.MainDelivery != nil {
		base.MainDelivery = strings.TrimSpace(*patch.MainDelivery)
	}
	if patch.TargetDevice != nil {
		base.TargetDevice = strings.TrimSpace(*patch.TargetDevice)
	}
	if patch.FailoverPolicy != nil {
		base.FailoverPolicy = strings.TrimSpace(*patch.FailoverPolicy)
	}
	if patch.OnError != nil {
		base.OnError = strings.TrimSpace(*patch.OnError)
	}
	if patch.PermissionMode != nil {
		base.PermissionMode = strings.TrimSpace(*patch.PermissionMode)
	}
	if patch.EnvRefs != nil {
		base.EnvRefs = config.CloneEnvRefs(*patch.EnvRefs)
	}
	if patch.RequiresBins != nil {
		base.RequiresBins = config.CloneStringSlice(*patch.RequiresBins)
	}
	if patch.SetupCommand != nil {
		base.SetupCommand = strings.TrimSpace(*patch.SetupCommand)
	}
	if patch.WorkloadKey != nil {
		base.WorkloadKey = strings.TrimSpace(*patch.WorkloadKey)
	}
	if patch.Enabled != nil {
		v := *patch.Enabled
		base.Enabled = &v
	}
	return h.saveRoutine(botID, base, routineID, false, patch.IsEnabledOnly())
}
func (h *Hub) saveRoutine(botID string, raw config.ScheduleConfig, targetID string, createOnly, skipPortabilityCheck bool) (config.ScheduleConfig, error) {
	clean := cleanScheduleInput(raw)
	clean.TargetDevice = normalizeRoutineTargetDevice(clean.TargetDevice, h.HostID())
	if err := clean.Validate(); err != nil {
		return config.ScheduleConfig{}, err
	}
	if !skipPortabilityCheck {
		if err := config.ValidateRoutinePortability(clean); err != nil {
			return config.ScheduleConfig{}, err
		}
	}
	if clean.Harness != "" && h.registry != nil {
		if _, err := h.registry.Get(clean.Harness); err != nil {
			return config.ScheduleConfig{}, err
		}
	}
	h.lanesMu.Lock()
	lane, ok := h.lanes[botID]
	if !ok {
		h.lanesMu.Unlock()
		return config.ScheduleConfig{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	curExpanded := make([]config.ScheduleConfig, len(lane.bot.Schedules))
	copy(curExpanded, lane.bot.Schedules)
	idx := -1
	if createOnly {
		if clean.ID != "" {
			for _, sc := range curExpanded {
				if sc.EffectiveID() == clean.ID {
					h.lanesMu.Unlock()
					return config.ScheduleConfig{}, fmt.Errorf("routine %q already exists", clean.ID)
				}
			}
		}
	} else {
		matchID := strings.TrimSpace(targetID)
		if matchID = cmp.Or(matchID, clean.ID); matchID != "" {
			for i, sc := range curExpanded {
				if sc.EffectiveID() == matchID {
					idx = i
					break
				}
			}
			if targetID != "" && idx == -1 && clean.ID == "" {
				h.lanesMu.Unlock()
				return config.ScheduleConfig{}, fmt.Errorf("routine %q not found: %w", targetID, ErrRoutineNotFound)
			}
		} else {
			for i, sc := range curExpanded {
				if strings.EqualFold(strings.TrimSpace(sc.Name), clean.Name) {
					idx = i
					break
				}
			}
		}
		if idx >= 0 && clean.ID == "" {
			clean.ID = curExpanded[idx].EffectiveID()
		}
	}
	var prevExpanded config.ScheduleConfig
	if idx >= 0 {
		prevExpanded = curExpanded[idx]
	}
	nextRawList := make([]config.ScheduleConfig, len(curExpanded))
	copy(nextRawList, curExpanded)
	if idx >= 0 {
		nextRawList[idx] = clean
	} else {
		nextRawList = append(nextRawList, clean)
		idx = len(nextRawList) - 1
	}
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(h.cfg, func(rawCfg *config.HubConfig) error {
			for i := range rawCfg.Bots {
				rb := &rawCfg.Bots[i]
				if rb.ID != botID {
					continue
				}
				normExisting, diskIdx := config.NormalizeSchedules(rb.Schedules), -1
				if idx < len(normExisting) && normExisting[idx].EffectiveID() == prevExpanded.EffectiveID() && prevExpanded.EffectiveID() != "" {
					diskIdx = idx
				} else if prevExpanded.EffectiveID() != "" {
					for j, ns := range normExisting {
						if ns.EffectiveID() == prevExpanded.EffectiveID() {
							diskIdx = j
							break
						}
					}
				}
				if toDisk := clean; diskIdx >= 0 {
					if toDisk = preserveRoutineEnvRefs(toDisk, rb.Schedules[diskIdx], prevExpanded); toDisk.ID == "" {
						toDisk.ID = normExisting[diskIdx].EffectiveID()
					}
					rb.Schedules[diskIdx] = toDisk
				} else {
					normAll := config.NormalizeSchedules(append(append([]config.ScheduleConfig(nil), rb.Schedules...), toDisk))
					toDisk.ID = normAll[len(normAll)-1].ID
					rb.Schedules = append(rb.Schedules, toDisk)
				}
				return nil
			}
			return fmt.Errorf("bot %q is not in %s", botID, h.cfg.ConfigPath)
		}); err != nil {
			h.lanesMu.Unlock()
			return config.ScheduleConfig{}, fmt.Errorf("save config: %w", err)
		}
	}
	normalized := config.NormalizeSchedules(nextRawList)
	h.setBotSchedulesLocked(lane, normalized)
	saved := normalized[idx]
	watchChanged := prevExpanded.EffectiveID() != "" && prevExpanded.WatchCommand != saved.WatchCommand
	h.lanesMu.Unlock()
	if watchChanged && h.store != nil {
		_ = h.store.DeleteRoutineWatchState(botID, saved.EffectiveID())
	}
	h.InvalidateBotStatusCache(botID)
	redacted, webhookSecretSet := saved, strings.TrimSpace(saved.WebhookSecret) != ""
	redacted.WebhookSecret = ""
	h.broadcast(Event{Type: "routine_updated", BotID: botID, Payload: map[string]any{"botId": botID, "routine": redacted, "webhookSecretSet": webhookSecretSet}})
	h.notifySchedulesChanged()
	h.SyncPortableMetaSnapshotForSchedule(botID, saved.EffectiveID())
	h.notifyLocalSyncChange("portable", "")
	return saved, nil
}
func (h *Hub) DeleteRoutine(botID, routineID string) error {
	if routineID = strings.TrimSpace(routineID); routineID == "" {
		return fmt.Errorf("routine %q not found: %w", routineID, ErrRoutineNotFound)
	}
	h.lanesMu.Lock()
	lane, ok := h.lanes[botID]
	if !ok {
		h.lanesMu.Unlock()
		return fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	next, found := make([]config.ScheduleConfig, 0, len(lane.bot.Schedules)), false
	for _, sc := range lane.bot.Schedules {
		if sc.EffectiveID() == routineID {
			found = true
			continue
		}
		next = append(next, sc)
	}
	if !found {
		h.lanesMu.Unlock()
		return fmt.Errorf("routine %q not found: %w", routineID, ErrRoutineNotFound)
	}
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(h.cfg, func(rawCfg *config.HubConfig) error {
			for i := range rawCfg.Bots {
				rb := &rawCfg.Bots[i]
				if rb.ID != botID {
					continue
				}
				normExisting, filtered := config.NormalizeSchedules(rb.Schedules), make([]config.ScheduleConfig, 0, len(rb.Schedules))
				for j, sc := range rb.Schedules {
					if j < len(normExisting) && normExisting[j].EffectiveID() == routineID {
						continue
					}
					filtered = append(filtered, sc)
				}
				rb.Schedules = filtered
				return nil
			}
			return fmt.Errorf("bot %q is not in %s", botID, h.cfg.ConfigPath)
		}); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	h.setBotSchedulesLocked(lane, config.NormalizeSchedules(next))
	h.lanesMu.Unlock()
	if h.store != nil {
		_ = h.store.DeleteRoutineWatchState(botID, routineID)
		_ = h.store.DeleteRoutineFailureState(botID, routineID)
	}
	h.InvalidateBotStatusCache(botID)
	h.broadcast(Event{Type: "routine_updated", BotID: botID, Payload: map[string]any{"botId": botID, "deletedId": routineID}})
	h.notifySchedulesChanged()
	h.RecordScheduleDeletionTombstone(botID, routineID)
	h.notifyLocalSyncChange("portable", "")
	return nil
}
func (h *Hub) setBotSchedulesLocked(lane *botLane, schedules []config.ScheduleConfig) {
	lane.bot.Schedules = schedules
	lane.enabledRoutines = buildEnabledRoutines(schedules)
	for i := range h.cfg.Bots {
		if h.cfg.Bots[i].ID == lane.bot.ID {
			h.cfg.Bots[i].Schedules = schedules
		}
	}
}
func cleanScheduleInput(raw config.ScheduleConfig) config.ScheduleConfig {
	raw.ID = strings.TrimSpace(raw.ID)
	raw.Name = strings.TrimSpace(raw.Name)
	raw.DailyAt = strings.TrimSpace(raw.DailyAt)
	raw.Cron = strings.TrimSpace(raw.Cron)
	raw.RunAt = strings.TrimSpace(raw.RunAt)
	raw.Timezone = strings.TrimSpace(raw.Timezone)
	raw.WebhookSecret = strings.TrimSpace(raw.WebhookSecret)
	raw.WebhookURL = strings.TrimSpace(raw.WebhookURL)
	raw.WatchCommand = strings.TrimSpace(raw.WatchCommand)
	raw.Prompt = strings.TrimSpace(raw.Prompt)
	raw.Harness = strings.TrimSpace(raw.Harness)
	raw.Model = strings.TrimSpace(raw.Model)
	raw.MainDelivery = raw.EffectiveMainDelivery()
	raw.TargetDevice = strings.TrimSpace(raw.TargetDevice)
	if fp := strings.TrimSpace(raw.FailoverPolicy); fp != "" {
		raw.FailoverPolicy = strings.ToLower(fp)
	}
	raw.OnError = raw.EffectiveOnError()
	if rpm, err := config.NormalizeRoutinePermissionMode(raw.PermissionMode); err == nil {
		raw.PermissionMode = rpm
	}
	if normRefs, err := config.NormalizeEnvRefs(raw.EnvRefs); err == nil {
		raw.EnvRefs = normRefs
	}
	if normBins, err := config.NormalizeBinList(raw.RequiresBins); err == nil {
		raw.RequiresBins = normBins
	}
	raw.SetupCommand = strings.TrimSpace(raw.SetupCommand)
	raw.WorkloadKey = strings.TrimSpace(raw.WorkloadKey)
	if raw.Enabled == nil {
		v := true
		raw.Enabled = &v
	}
	return raw
}
func normalizeRoutineTargetDevice(raw, selfHostID string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "host:") {
		s = strings.TrimSpace(s[len("host:"):])
	} else if strings.HasPrefix(lower, "node:") {
		s = strings.TrimSpace(s[len("node:"):])
	}
	if s == "" || strings.EqualFold(s, "auto") {
		return ""
	}
	if strings.EqualFold(s, "local") && strings.TrimSpace(selfHostID) != "" {
		return strings.TrimSpace(selfHostID)
	}
	return s
}
func preserveRoutineEnvRefs(next, curDisk, curExpanded config.ScheduleConfig) config.ScheduleConfig {
	if next.Model == curExpanded.Model && config.ContainsEnvRef(curDisk.Model) {
		next.Model = curDisk.Model
	}
	if next.WebhookSecret == curExpanded.WebhookSecret && config.ContainsEnvRef(curDisk.WebhookSecret) {
		next.WebhookSecret = curDisk.WebhookSecret
	}
	if next.WebhookURL == curExpanded.WebhookURL && config.ContainsEnvRef(curDisk.WebhookURL) {
		next.WebhookURL = curDisk.WebhookURL
	}
	return next
}
func (h *Hub) DefaultModelForHarness(harnessKey string) string {
	if h == nil {
		return ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return ""
	}
	return h.cfg.DefaultModelFor(strings.TrimSpace(harnessKey))
}
func (h *Hub) RecordRoutineRun(run state.RoutineRun) (state.RoutineRun, error) {
	if h.store == nil {
		return run, nil
	}
	saved, err := h.store.RecordRoutineRun(run)
	if err == nil {
		if saved.BotID != "" {
			h.InvalidateBotStatusCache(saved.BotID)
		}
		h.recordMeshRoutineSlot(saved)
		if status := strings.ToLower(strings.TrimSpace(saved.Status)); status == "error" || status == "failed" {
			errDetail := strings.TrimSpace(saved.Error)
			if errDetail == "" {
				errDetail = "execution failed"
			}
			label := cmp.Or(strings.TrimSpace(saved.RoutineName), saved.RoutineID)
			h.LogDiag("error", "routine", fmt.Sprintf("Routine %q failed: %s", label, errDetail), map[string]string{
				"botId":     saved.BotID,
				"routineId": saved.RoutineID,
				"runId":     saved.ID,
				"err":       errDetail,
			})
		}
	}
	return saved, err
}
func (h *Hub) ListRoutineRuns(botID, routineID string, limit int) ([]state.RoutineRun, error) {
	if _, ok := h.GetBot(botID); !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	if h.store == nil {
		return []state.RoutineRun{}, nil
	}
	return h.store.ListRoutineRuns(botID, routineID, limit)
}
func (h *Hub) LatestRoutineRun(botID, routineID string) (state.RoutineRun, bool) {
	if h.store == nil {
		return state.RoutineRun{}, false
	}
	return h.store.LatestRoutineRun(botID, routineID)
}
func (h *Hub) LatestRoutineRunsBatch(botIDs []string) map[string]map[string]state.RoutineRun {
	if h == nil || h.store == nil {
		return map[string]map[string]state.RoutineRun{}
	}
	return h.store.LatestRoutineRunsBatch(botIDs)
}
func (h *Hub) HasDailyRunOnDate(botID, routineID, localDate string) bool {
	if h.store == nil {
		return false
	}
	return h.store.HasDailyRunOnDate(botID, routineID, localDate)
}
func (h *Hub) HasDailyRunOnDateInLocation(botID, routineID, localDate string, loc *time.Location) bool {
	if h.store == nil {
		return false
	}
	return h.store.HasDailyRunOnDateInLocation(botID, routineID, localDate, loc)
}
func (h *Hub) HasCompletedRoutineSlotKey(slotKey string) bool {
	return h.HasMeshRoutineSlotKey(slotKey, true)
}
func (h *Hub) GetRoutineWatchState(botID, routineID string) (state.RoutineWatchState, bool) {
	if h.store == nil {
		return state.RoutineWatchState{}, false
	}
	return h.store.GetRoutineWatchState(botID, routineID)
}
func (h *Hub) RoutineWatchStatesBatch(botIDs []string) map[string]map[string]state.RoutineWatchState {
	if h == nil || h.store == nil {
		return map[string]map[string]state.RoutineWatchState{}
	}
	return h.store.RoutineWatchStatesBatch(botIDs)
}
func (h *Hub) UpsertRoutineWatchState(st state.RoutineWatchState) error {
	if h.store == nil {
		return nil
	}
	if err := h.store.UpsertRoutineWatchState(st); err != nil {
		return err
	}
	h.publishMeshLedgerWatchState(st)
	if st.BotID != "" {
		h.InvalidateBotStatusCache(st.BotID)
	}
	h.broadcast(Event{Type: "routine_updated", BotID: st.BotID, Payload: map[string]any{"botId": st.BotID, "routineId": st.RoutineID, "watchState": st}})
	return nil
}
func (h *Hub) GetRoutineFailureState(botID, routineID string) (state.RoutineFailureState, bool) {
	if h == nil || h.store == nil {
		return state.RoutineFailureState{}, false
	}
	return h.store.GetRoutineFailureState(botID, routineID)
}
func (h *Hub) UpsertRoutineFailureState(st state.RoutineFailureState) error {
	if h == nil || h.store == nil {
		return nil
	}
	return h.store.UpsertRoutineFailureState(st)
}
func (h *Hub) DeleteRoutineFailureState(botID, routineID string) error {
	if h == nil || h.store == nil {
		return nil
	}
	return h.store.DeleteRoutineFailureState(botID, routineID)
}
func (h *Hub) ListFailingRoutineStates() ([]state.RoutineFailureState, error) {
	if h == nil || h.store == nil {
		return nil, nil
	}
	return h.store.ListFailingRoutineStates()
}
func (h *Hub) GetRoutineErrorAck(botID, routineID string) (state.RoutineErrorAck, bool) {
	if h == nil || h.store == nil {
		return state.RoutineErrorAck{}, false
	}
	return h.store.GetRoutineErrorAck(botID, routineID)
}
func (h *Hub) RoutineErrorAcksBatch(botIDs []string) map[string]map[string]state.RoutineErrorAck {
	if h == nil || h.store == nil {
		return map[string]map[string]state.RoutineErrorAck{}
	}
	return h.store.RoutineErrorAcksBatch(botIDs)
}
func (h *Hub) AckRoutineError(botID, routineID string) (state.RoutineErrorAck, error) {
	if _, ok := h.GetBot(botID); !ok {
		return state.RoutineErrorAck{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	list, err := h.ListRoutines(botID)
	if err != nil {
		return state.RoutineErrorAck{}, err
	}
	var target *config.ScheduleConfig
	for i := range list {
		if list[i].EffectiveID() == routineID {
			sc := list[i]
			target = &sc
			break
		}
	}
	if target == nil {
		return state.RoutineErrorAck{}, fmt.Errorf("routine %q not found: %w", routineID, ErrRoutineNotFound)
	}
	var ackRunID, ackWatchAt string
	if last, ok := h.LatestRoutineRun(botID, routineID); ok && last.Status == "error" {
		ackRunID = last.ID
	}
	if strings.TrimSpace(target.WatchCommand) != "" {
		if ws, ok := h.GetRoutineWatchState(botID, routineID); ok && ws.LastExitCode != 0 {
			if ackWatchAt = ws.LastCheckedAt; ackWatchAt == "" {
				ackWatchAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
			}
		}
	}
	if h.store == nil {
		return state.RoutineErrorAck{BotID: botID, RoutineID: routineID, AckedRunID: ackRunID, AckedWatchAt: ackWatchAt}, nil
	}
	ack, err := h.store.AckRoutineError(botID, routineID, ackRunID, ackWatchAt)
	if err != nil {
		return ack, err
	}
	h.InvalidateBotStatusCache(botID)
	h.broadcast(Event{Type: "routine_updated", BotID: botID, Payload: map[string]any{"botId": botID, "routineId": routineID, "errorAck": ack}})
	h.notifyLocalSyncChange("portable", "")
	return ack, nil
}
func (h *Hub) ClearRoutineErrorAck(botID, routineID string) error {
	if _, ok := h.GetBot(botID); !ok {
		return fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	if h.store == nil {
		return nil
	}
	if err := h.store.ClearRoutineErrorAck(botID, routineID); err != nil {
		return err
	}
	h.InvalidateBotStatusCache(botID)
	h.broadcast(Event{Type: "routine_updated", BotID: botID, Payload: map[string]any{"botId": botID, "routineId": routineID}})
	h.notifyLocalSyncChange("portable", "")
	return nil
}
func (h *Hub) AckAllRoutineErrors(botID string) (int, error) {
	list, err := h.ListRoutines(botID)
	if err != nil {
		return 0, err
	}
	acked := 0
	for _, sc := range list {
		rid := sc.EffectiveID()
		var needRunID, needWatchAt string
		existing, hasExisting := h.GetRoutineErrorAck(botID, rid)
		if last, ok := h.LatestRoutineRun(botID, rid); ok && last.Status == "error" {
			if !hasExisting || existing.AckedRunID != last.ID {
				needRunID = last.ID
			}
		}
		if strings.TrimSpace(sc.WatchCommand) != "" {
			if ws, ok := h.GetRoutineWatchState(botID, rid); ok && ws.LastExitCode != 0 {
				if !hasExisting || !state.IsWatchErrorAcked(existing, ws.LastCheckedAt) {
					if needWatchAt = ws.LastCheckedAt; needWatchAt == "" {
						needWatchAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
					}
				}
			}
		}
		if needRunID == "" && needWatchAt == "" {
			continue
		}
		if _, err := h.AckRoutineError(botID, rid); err != nil {
			return acked, err
		}
		acked++
	}
	return acked, nil
}
func (h *Hub) MarkReceiptsInjected(ids []string) error {
	if h.store == nil {
		return nil
	}
	return h.store.MarkReceiptsInjected(ids)
}
func (h *Hub) BroadcastRoutineRun(run state.RoutineRun) {
	h.broadcastInternalWithMode(Event{Type: "routine_run", BotID: run.BotID, Payload: run}, pushModeNoPush)
}
func (h *Hub) registerIsolatedCancel(botID string, cancel context.CancelFunc) uint64 {
	id := h.isolatedSeq.Add(1)
	h.isolatedCancelsMu.Lock()
	m := h.isolatedCancels[botID]
	if m == nil {
		m = make(map[uint64]context.CancelFunc)
		h.isolatedCancels[botID] = m
	}
	m[id] = cancel
	h.isolatedCancelsMu.Unlock()
	return id
}
func (h *Hub) unregisterIsolatedCancel(botID string, id uint64) {
	h.isolatedCancelsMu.Lock()
	if m := h.isolatedCancels[botID]; m != nil {
		delete(m, id)
		if len(m) == 0 {
			delete(h.isolatedCancels, botID)
		}
	}
	h.isolatedCancelsMu.Unlock()
	h.notifyDrainState()
}
func (h *Hub) cancelIsolatedByBot(botID string) int {
	h.isolatedCancelsMu.Lock()
	m := h.isolatedCancels[botID]
	cancels := make([]context.CancelFunc, 0, len(m))
	for _, fn := range m {
		cancels = append(cancels, fn)
	}
	h.isolatedCancelsMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	return len(cancels)
}
