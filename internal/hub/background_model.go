package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/secretstore"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultBackgroundModelTimeoutSec, maxBackgroundOpenAIRespBytes = 90, 4 << 20

var ErrBackgroundModelNotConfigured = errors.New("background model is not configured")

type BackgroundTaskKind string

const BgTaskMemoryDream, BgTaskSessionFlush, BgTaskMemoryImport, BgTaskComposerPrediction, BgTaskTest BackgroundTaskKind = "memory_dream", "session_flush", "memory_import", "composer_prediction", "test"

type RedactedBackgroundModelConfig struct {
	Provider         string `json:"provider"`
	Harness          string `json:"harness,omitempty"`
	Model            string `json:"model,omitempty"`
	BaseURL          string `json:"baseUrl,omitempty"`
	HasAPIKey        bool   `json:"hasApiKey,omitempty"`
	APIKeyConfigured bool   `json:"apiKeyConfigured,omitempty"`
	APIKeyVaultRef   string `json:"apiKeyVaultRef,omitempty"`
	APIKeySynced     bool   `json:"apiKeySynced,omitempty"`
	APIKeySyncMode   string `json:"apiKeySyncMode,omitempty"`
	APIKeyEnvRef     string `json:"apiKeyEnvRef,omitempty"`
	Configured       bool   `json:"configured"`
	EffectiveLabel   string `json:"effectiveLabel,omitempty"`
	LegacyDreamModel string `json:"legacyDreamModel,omitempty"`
}
type BackgroundModelConfigPatch struct {
	Provider       *string `json:"provider,omitempty"`
	Harness        *string `json:"harness,omitempty"`
	Model          *string `json:"model,omitempty"`
	BaseURL        *string `json:"baseUrl,omitempty"`
	APIKey         *string `json:"apiKey,omitempty"`
	APIKeyVaultRef *string `json:"apiKeyVaultRef,omitempty"`
	ClearAPIKey    *bool   `json:"clearApiKey,omitempty"`
}
type BackgroundRunOptions struct {
	Kind                        BackgroundTaskKind
	BotID, SystemPrompt, Prompt string
	TimeoutSec                  int
}
type BackgroundRunResult struct {
	Text         string `json:"text"`
	Provider     string `json:"provider"`
	Harness      string `json:"harness,omitempty"`
	Model        string `json:"model,omitempty"`
	DurationMs   int64  `json:"durationMs"`
	InputTokens  int    `json:"inputTokens,omitempty"`
	OutputTokens int    `json:"outputTokens,omitempty"`
}
type BackgroundModelTestResult struct {
	OK        bool   `json:"ok"`
	Provider  string `json:"provider,omitempty"`
	Harness   string `json:"harness,omitempty"`
	Model     string `json:"model,omitempty"`
	Reply     string `json:"reply,omitempty"`
	LatencyMs int64  `json:"latencyMs,omitempty"`
	Error     string `json:"error,omitempty"`
}
type resolvedBackgroundTarget struct {
	provider, harness, model, baseURL, apiKey string
	configured, legacy                        bool
}

// ResolvedBackgroundTargetInfo describes the effective provider/harness/model
// target resolved for a background or voice-polish model call.
type ResolvedBackgroundTargetInfo struct {
	Provider   string
	Harness    string
	Model      string
	Configured bool
	Legacy     bool
}

func (h *Hub) resolveEffectiveHarnessTargetLocked(target resolvedBackgroundTarget, botID string) ResolvedBackgroundTargetInfo {
	info := ResolvedBackgroundTargetInfo{
		Provider:   target.provider,
		Harness:    strings.TrimSpace(target.harness),
		Model:      strings.TrimSpace(target.model),
		Configured: target.configured,
		Legacy:     target.legacy,
	}
	if !target.configured || target.provider != config.BackgroundModelProviderHarness {
		return info
	}
	targetHarness, targetModel := info.Harness, info.Model
	if targetHarness == "" && target.legacy && botID != "" {
		if lane := h.lanes[botID]; lane != nil {
			targetHarness = strings.TrimSpace(lane.bot.Harness)
		}
	}
	resolved := ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
		RequestedHarness: targetHarness,
		RequestedModel:   targetModel,
		FallbackHarness:  h.defaultHarnessLocked(),
	})
	info.Harness, info.Model = resolved.Harness, resolved.Model
	return info
}

// ResolveBackgroundModelTarget resolves the effective background model target
// (optionally overlaid with an unsaved draft patch) without running a turn.
func (h *Hub) ResolveBackgroundModelTarget(botID string, override *BackgroundModelConfigPatch) (ResolvedBackgroundTargetInfo, error) {
	if h == nil {
		return ResolvedBackgroundTargetInfo{}, nil
	}
	if override != nil {
		if err := rejectBackgroundModelPatchEnvRefs(*override); err != nil {
			return ResolvedBackgroundTargetInfo{}, err
		}
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	var merged *config.BackgroundModelConfig
	if override != nil {
		merged = mergeBackgroundModelExpanded(h.cfg.BackgroundModel, *override)
		if err := config.ValidateBackgroundModelConfig(merged); err != nil {
			return ResolvedBackgroundTargetInfo{}, err
		}
	}
	target := h.resolveBackgroundTargetLocked(merged)
	return h.resolveEffectiveHarnessTargetLocked(target, strings.TrimSpace(botID)), nil
}

// LocalBackgroundHarnessReady reports whether kind is installed on this host
// and does not require interactive login before executing a background turn.
func (h *Hub) LocalBackgroundHarnessReady(ctx context.Context, kind string) (installed bool, ready bool) {
	if h == nil || h.registry == nil {
		return false, false
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return false, false
	}
	r, err := h.registry.Get(kind)
	if err != nil {
		return false, false
	}
	if bd, ok := r.(harness.BinaryDetector); ok && bd.IsCustom() {
		inst, _ := bd.DetectBinary()
		return inst, inst
	}
	inst, _ := currentDetectHarnessFunc()(kind)
	if !inst {
		return false, false
	}
	if !harness.HarnessInstallMeta(kind).RequiresLogin {
		return true, true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	status, _ := currentDetectHarnessAuthFunc()(ctx, kind)
	return true, status != "needs_login"
}

func (h *Hub) resolveBackgroundTargetLocked(override *config.BackgroundModelConfig) resolvedBackgroundTarget {
	bg := override
	zzIf(bg == nil && h.cfg != nil, func() { bg = h.cfg.BackgroundModel })
	if bg != nil && bg.IsConfigured() {
		if prov := bg.EffectiveProvider(); prov == config.BackgroundModelProviderOpenAI {
			return resolvedBackgroundTarget{provider: prov, model: strings.TrimSpace(bg.Model), baseURL: strings.TrimSpace(bg.BaseURL), apiKey: h.ResolveConfigAPIKey(bg.APIKey, bg.APIKeyVaultRef), configured: true}
		}
		resolved := ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
			RequestedHarness: bg.Harness,
			RequestedModel:   bg.Model,
			FallbackHarness:  h.defaultHarnessLocked(),
		})
		return resolvedBackgroundTarget{provider: config.BackgroundModelProviderHarness, harness: resolved.Harness, model: resolved.Model, configured: true}
	}
	if override == nil && h.cfg != nil && h.cfg.Memory != nil {
		if legacy := h.cfg.Memory.EffectiveDreamModel(); legacy != "" {
			return resolvedBackgroundTarget{provider: config.BackgroundModelProviderHarness, model: legacy, configured: true, legacy: true}
		}
	}
	return resolvedBackgroundTarget{provider: config.BackgroundModelProviderHarness}
}
func (h *Hub) defaultHarnessLocked() string {
	if h.cfg != nil {
		if explicit := strings.TrimSpace(h.cfg.DefaultHarness); explicit != "" {
			return explicit
		}
	}
	detect := currentDetectHarnessFunc()
	if installed, _ := detect("opencode"); installed {
		return "opencode"
	}
	if h.registry != nil {
		for _, r := range h.registry.All() {
			if installed, _ := detect(r.Kind()); installed {
				return r.Kind()
			}
		}
	}
	return "opencode"
}
func formatBackgroundEffectiveLabel(t resolvedBackgroundTarget) string {
	if !t.configured {
		return ""
	}
	if t.provider == config.BackgroundModelProviderOpenAI {
		if t.model != "" {
			return "OpenAI API · " + t.model
		}
		return "OpenAI API"
	}
	if t.legacy {
		return t.model
	}
	if t.harness != "" && t.model != "" {
		return t.harness + " · " + t.model
	}
	if t.harness != "" {
		return t.harness
	}
	return t.model
}
func (h *Hub) BackgroundModelConfig() RedactedBackgroundModelConfig {
	h.lanesMu.RLock()
	bg, cfgPath, resolved := config.CloneBackgroundModelConfig(h.cfg.BackgroundModel), h.cfg.ConfigPath, h.resolveBackgroundTargetLocked(nil)
	h.lanesMu.RUnlock()
	envRef := config.RawBackgroundModelAPIKeyEnvRef(cfgPath)
	out := RedactedBackgroundModelConfig{Provider: config.BackgroundModelProviderHarness, Configured: resolved.configured, EffectiveLabel: formatBackgroundEffectiveLabel(resolved), APIKeyEnvRef: envRef}
	rawKey, vaultRef := "", ""
	if bg != nil {
		out.Provider = bg.EffectiveProvider()
		out.Harness, out.Model, out.BaseURL = strings.TrimSpace(bg.Harness), strings.TrimSpace(bg.Model), strings.TrimSpace(bg.BaseURL)
		rawKey, vaultRef = strings.TrimSpace(bg.APIKey), strings.TrimSpace(bg.APIKeyVaultRef)
	}
	configured, synced, syncMode := computeAPIKeySyncMeta(rawKey, vaultRef, envRef, h.HasVaultAPIKey(vaultRef))
	out.HasAPIKey = configured
	out.APIKeyConfigured = configured
	out.APIKeyVaultRef = vaultRef
	out.APIKeySynced = synced
	out.APIKeySyncMode = syncMode
	zzIf(resolved.legacy, func() { out.LegacyDreamModel = resolved.model; out.Model = cmp.Or(out.Model, resolved.model) })
	return out
}
func (h *Hub) BackgroundModelConfigured() bool {
	h.lanesMu.RLock()
	resolved := h.resolveBackgroundTargetLocked(nil)
	h.lanesMu.RUnlock()
	return resolved.configured
}
func (h *Hub) BackgroundModelEffectiveLabel() string {
	h.lanesMu.RLock()
	resolved := h.resolveBackgroundTargetLocked(nil)
	h.lanesMu.RUnlock()
	return formatBackgroundEffectiveLabel(resolved)
}
func rejectBackgroundModelPatchEnvRefs(patch BackgroundModelConfigPatch) error {
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(rawKey) && config.ContainsEnvRef(rawKey) {
			return fmt.Errorf("backgroundModel.apiKey cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly")
		}
	}
	return nil
}
func mergeBackgroundModelExpanded(cur *config.BackgroundModelConfig, patch BackgroundModelConfigPatch) *config.BackgroundModelConfig {
	next := config.CloneBackgroundModelConfig(cur)
	zzIf(next == nil, func() { next = &config.BackgroundModelConfig{} })
	zzIf(patch.Provider != nil, func() { next.Provider = strings.ToLower(strings.TrimSpace(*patch.Provider)) })
	zzIf(patch.Harness != nil, func() { next.Harness = strings.TrimSpace(*patch.Harness) })
	zzIf(patch.Model != nil, func() { next.Model = strings.TrimSpace(*patch.Model) })
	zzIf(patch.BaseURL != nil, func() { next.BaseURL = strings.TrimSpace(*patch.BaseURL) })
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		next.APIKey = ""
		next.APIKeyVaultRef = ""
	} else if patch.APIKeyVaultRef != nil {
		ref := strings.TrimSpace(*patch.APIKeyVaultRef)
		next.APIKeyVaultRef = ref
		if ref != "" {
			next.APIKey = ""
		}
	} else if patch.APIKey != nil {
		rawKey := strings.TrimSpace(*patch.APIKey)
		zzIf(!isRedactedPlaceholder(rawKey), func() { next.APIKey = rawKey })
	}
	next.Provider = next.EffectiveProvider()
	return next
}
func mergeBackgroundModelOnDisk(curDisk, prevExpanded, nextExpanded *config.BackgroundModelConfig, patch BackgroundModelConfigPatch) *config.BackgroundModelConfig {
	out := config.CloneBackgroundModelConfig(curDisk)
	zzIf(out == nil, func() { out = &config.BackgroundModelConfig{} })
	out.Provider = nextExpanded.EffectiveProvider()
	out.Harness = nextExpanded.Harness
	out.APIKeyVaultRef = strings.TrimSpace(nextExpanded.APIKeyVaultRef)
	zzIf(nextExpanded.UpdatedAt != "", func() { out.UpdatedAt = nextExpanded.UpdatedAt })
	prevBase, prevModel, prevKey := "", "", ""
	if prevExpanded != nil {
		prevBase, prevModel, prevKey = strings.TrimSpace(prevExpanded.BaseURL), strings.TrimSpace(prevExpanded.Model), strings.TrimSpace(prevExpanded.APIKey)
	}
	if patch.BaseURL != nil {
		submitted := strings.TrimSpace(*patch.BaseURL)
		zzIf(!(submitted == prevBase && config.ContainsEnvRef(out.BaseURL)), func() { out.BaseURL = submitted })
	}
	if patch.Model != nil {
		submitted := strings.TrimSpace(*patch.Model)
		zzIf(!(submitted == prevModel && config.ContainsEnvRef(out.Model)), func() { out.Model = submitted })
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		out.APIKey = ""
		out.APIKeyVaultRef = ""
	} else if out.APIKeyVaultRef != "" {
		if !config.ContainsEnvRef(out.APIKey) {
			out.APIKey = ""
		}
	} else if patch.APIKey != nil {
		if submitted := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(submitted) {
			zzIf(!(submitted == prevKey && config.ContainsEnvRef(out.APIKey)), func() { out.APIKey = submitted })
		}
	}
	return out
}
func (h *Hub) ValidateBackgroundModelPatch(patch BackgroundModelConfigPatch) error {
	if err := rejectBackgroundModelPatchEnvRefs(patch); err != nil {
		return err
	}
	h.lanesMu.RLock()
	merged := mergeBackgroundModelExpanded(h.cfg.BackgroundModel, patch)
	h.lanesMu.RUnlock()
	if err := config.ValidateBackgroundModelConfig(merged); err != nil {
		return err
	}
	if merged.EffectiveProvider() == config.BackgroundModelProviderHarness && merged.Harness != "" {
		if err := h.ValidateHarnessKey(merged.Harness); err != nil {
			return err
		}
	}
	if merged.EffectiveProvider() == config.BackgroundModelProviderOpenAI {
		hasBase := strings.TrimSpace(merged.BaseURL) != ""
		if hasModel := strings.TrimSpace(merged.Model) != ""; hasBase != hasModel {
			return errors.New("backgroundModel openai provider requires both baseUrl and model (or leave both empty to disable)")
		}
	}
	return nil
}
func (h *Hub) SetBackgroundModelConfig(patch BackgroundModelConfigPatch) error {
	if err := rejectBackgroundModelPatchEnvRefs(patch); err != nil {
		return err
	}
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); strings.HasPrefix(rawKey, secretstore.RefPrefix) {
			resolved, err := h.ConsumeSecretRef(rawKey, "")
			if err != nil {
				return fmt.Errorf("resolve backgroundModel.apiKey secretRef: %w", err)
			}
			patch.APIKey = &resolved
		}
	}
	if patch.APIKeyVaultRef != nil && (patch.ClearAPIKey == nil || !*patch.ClearAPIKey) {
		if err := h.ValidateConfigVaultRef(*patch.APIKeyVaultRef); err != nil {
			return err
		}
	} else if patch.APIKey != nil && (patch.ClearAPIKey == nil || !*patch.ClearAPIKey) {
		if rawKey := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(rawKey) {
			h.lanesMu.RLock()
			curRef := ""
			if h.cfg.BackgroundModel != nil {
				curRef = h.cfg.BackgroundModel.APIKeyVaultRef
			}
			h.lanesMu.RUnlock()
			if ref, ok, vErr := h.StoreConfigAPIKeyInVault(configVaultSlotBackgroundModel, curRef, rawKey); vErr == nil && ok {
				patch.APIKeyVaultRef = &ref
				patch.APIKey = nil
			}
		}
	}
	h.lanesMu.Lock()
	prevExpanded := config.CloneBackgroundModelConfig(h.cfg.BackgroundModel)
	nextExpanded := mergeBackgroundModelExpanded(prevExpanded, patch)
	if err := config.ValidateBackgroundModelConfig(nextExpanded); err != nil {
		h.lanesMu.Unlock()
		return err
	}
	if nextExpanded.EffectiveProvider() == config.BackgroundModelProviderHarness && nextExpanded.Harness != "" {
		if _, err := h.registry.Get(nextExpanded.Harness); err != nil {
			h.lanesMu.Unlock()
			return err
		}
	}
	if nextExpanded.EffectiveProvider() == config.BackgroundModelProviderOpenAI {
		hasBase := strings.TrimSpace(nextExpanded.BaseURL) != ""
		if hasModel := strings.TrimSpace(nextExpanded.Model) != ""; hasBase != hasModel {
			h.lanesMu.Unlock()
			return errors.New("backgroundModel openai provider requires both baseUrl and model (or leave both empty to disable)")
		}
	}
	prevAt := ""
	if prevExpanded != nil {
		prevAt = strings.TrimSpace(prevExpanded.UpdatedAt)
	}
	nextExpanded.UpdatedAt = nextMonotonicEmbedTimestamp(prevAt)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.BackgroundModel = nextExpanded
	nextExpandedSnap := config.CloneBackgroundModelConfig(nextExpanded)
	zzIf(h.cfg.Memory != nil && h.cfg.Memory.Dream != nil && h.cfg.Memory.Dream.Model != "", func() { h.cfg.Memory.Dream.Model = "" })
	memStore, engineCfg := h.memory, h.buildMemoryEngineConfigResolved(h.cfg.Memory, "", formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil)))
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "", func(raw *config.HubConfig) error {
			raw.BackgroundModel = mergeBackgroundModelOnDisk(raw.BackgroundModel, prevExpanded, nextExpandedSnap, patch)
			zzIf(raw.Memory != nil && raw.Memory.Dream != nil && raw.Memory.Dream.Model != "", func() { raw.Memory.Dream.Model = "" })
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	zzIf(memStore != nil, func() { memStore.UpdateConfig(engineCfg) })
	h.notifySchedulesChanged()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) RunBackgroundTask(ctx context.Context, opts BackgroundRunOptions) (*BackgroundRunResult, error) {
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	h.lanesMu.RLock()
	target := h.resolveBackgroundTargetLocked(nil)
	h.lanesMu.RUnlock()
	if !target.configured {
		return nil, ErrBackgroundModelNotConfigured
	}
	return h.runBackgroundTaskWithTarget(ctx, target, opts)
}
func (h *Hub) TestBackgroundModel(ctx context.Context, override *BackgroundModelConfigPatch) BackgroundModelTestResult {
	h.lanesMu.RLock()
	var merged *config.BackgroundModelConfig
	if override != nil {
		if err := rejectBackgroundModelPatchEnvRefs(*override); err != nil {
			h.lanesMu.RUnlock()
			return BackgroundModelTestResult{OK: false, Error: err.Error()}
		}
		merged = mergeBackgroundModelExpanded(h.cfg.BackgroundModel, *override)
		if err := config.ValidateBackgroundModelConfig(merged); err != nil {
			h.lanesMu.RUnlock()
			return BackgroundModelTestResult{OK: false, Error: err.Error()}
		}
		if merged.EffectiveProvider() == config.BackgroundModelProviderOpenAI {
			if strings.TrimSpace(merged.BaseURL) == "" || strings.TrimSpace(merged.Model) == "" {
				h.lanesMu.RUnlock()
				return BackgroundModelTestResult{OK: false, Provider: config.BackgroundModelProviderOpenAI, Error: "baseUrl and model are required for OpenAI-compatible API"}
			}
		}
	}
	target := h.resolveBackgroundTargetLocked(merged)
	h.lanesMu.RUnlock()
	if !target.configured {
		return BackgroundModelTestResult{OK: false, Error: ErrBackgroundModelNotConfigured.Error()}
	}
	testCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := h.runBackgroundTaskWithTarget(testCtx, target, BackgroundRunOptions{Kind: BgTaskTest, SystemPrompt: "Reply with OK only.", Prompt: "ping", TimeoutSec: 30})
	if err != nil {
		return BackgroundModelTestResult{OK: false, Provider: target.provider, Harness: target.harness, Model: target.model, Error: err.Error()}
	}
	return BackgroundModelTestResult{OK: true, Provider: res.Provider, Harness: res.Harness, Model: res.Model, Reply: truncateRunes(strings.TrimSpace(res.Text), 120), LatencyMs: res.DurationMs}
}
func (h *Hub) acquireBackgroundSlot(ctx context.Context) (func(), error) {
	sem := h.bgModelSem
	if sem == nil {
		return func() {}, nil
	}
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (h *Hub) runBackgroundTaskWithTarget(ctx context.Context, target resolvedBackgroundTarget, opts BackgroundRunOptions) (*BackgroundRunResult, error) {
	release, err := h.acquireBackgroundSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	timeoutSec := opts.TimeoutSec
	zzIf(timeoutSec <= 0, func() { timeoutSec = defaultBackgroundModelTimeoutSec })
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	started := time.Now()
	var res *BackgroundRunResult
	if target.provider == config.BackgroundModelProviderOpenAI {
		effectiveTarget := target
		if opts.Kind == BgTaskComposerPrediction {
			effectiveTarget.model = downgradeComposerPredictionOpenAIModel(effectiveTarget.model)
		}
		res, err = runBackgroundOpenAITurn(runCtx, effectiveTarget, opts, timeoutSec)
	} else {
		res, err = h.runBackgroundHarnessTurn(runCtx, target, opts, timeoutSec)
	}
	durMs := time.Since(started).Milliseconds()
	if err != nil {
		status := "error"
		if runCtx.Err() != nil {
			status = "cancelled"
		}
		if runCtx.Err() == nil {
			log.Printf("[bg-model] kind=%s provider=%s harness=%s model=%s bot=%s failed in %dms: %v", opts.Kind, target.provider, target.harness, target.model, opts.BotID, durMs, err)
		}
		h.LogDiag("warn", "perf", fmt.Sprintf("bg_model_perf %s %s (%dms)", opts.Kind, status, durMs), map[string]string{
			"kind":         string(opts.Kind),
			"provider":     target.provider,
			"harness":      target.harness,
			"model":        target.model,
			"botId":        opts.BotID,
			"status":       status,
			"durationMs":   strconv.FormatInt(durMs, 10),
			"inputTokens":  "0",
			"outputTokens": "0",
		})
		return nil, err
	}
	res.DurationMs = durMs
	log.Printf("[bg-model] kind=%s provider=%s harness=%s model=%s bot=%s ok in %dms (in=%d out=%d)", opts.Kind, res.Provider, res.Harness, res.Model, opts.BotID, durMs, res.InputTokens, res.OutputTokens)
	lvl := "info"
	if durMs >= 30000 {
		lvl = "warn"
	}
	h.LogDiag(lvl, "perf", fmt.Sprintf("bg_model_perf %s ok (%dms)", opts.Kind, durMs), map[string]string{
		"kind":         string(opts.Kind),
		"provider":     res.Provider,
		"harness":      res.Harness,
		"model":        res.Model,
		"botId":        opts.BotID,
		"status":       "ok",
		"durationMs":   strconv.FormatInt(durMs, 10),
		"inputTokens":  strconv.Itoa(res.InputTokens),
		"outputTokens": strconv.Itoa(res.OutputTokens),
	})
	return res, nil
}
func (h *Hub) runBackgroundHarnessTurn(ctx context.Context, target resolvedBackgroundTarget, opts BackgroundRunOptions, timeoutSec int) (*BackgroundRunResult, error) {
	targetHarness, targetModel := strings.TrimSpace(target.harness), strings.TrimSpace(target.model)
	var botEnv map[string]string
	h.lanesMu.RLock()
	if targetHarness == "" && target.legacy && opts.BotID != "" {
		if lane := h.lanes[opts.BotID]; lane != nil {
			if targetHarness = strings.TrimSpace(lane.bot.Harness); len(lane.bot.Env) > 0 {
				botEnv = make(map[string]string, len(lane.bot.Env))
				for k, v := range lane.bot.Env {
					botEnv[k] = v
				}
			}
		}
	}
	resolved := ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
		RequestedHarness: targetHarness,
		RequestedModel:   targetModel,
		FallbackHarness:  h.defaultHarnessLocked(),
	})
	targetHarness, targetModel = resolved.Harness, resolved.Model
	disableClaudeAutoMem := h.cfg == nil || h.cfg.Memory.ShouldDisableClaudeAutoMemory()
	h.lanesMu.RUnlock()
	runner, err := h.registry.Get(targetHarness)
	if err != nil {
		return nil, err
	}
	var synthModelOptions map[string]string
	if opts.Kind == BgTaskComposerPrediction {
		targetModel, synthModelOptions = downgradeComposerPredictionModel(targetHarness, targetModel, runner)
	}
	h.activeEphemeralMu.Lock()
	h.activeEphemeral[targetHarness]++
	h.activeEphemeralMu.Unlock()
	defer func() {
		h.activeEphemeralMu.Lock()
		zzIf(h.activeEphemeral[targetHarness] > 0, func() { h.activeEphemeral[targetHarness]-- })
		h.activeEphemeralMu.Unlock()
		h.flushPendingReload(targetHarness)
	}()
	tmpDir, mkErr := os.MkdirTemp("", "pebble-bg-*")
	if mkErr != nil {
		return nil, fmt.Errorf("create background workspace: %w", mkErr)
	}
	defer os.RemoveAll(tmpDir)
	extraEnv := map[string]string{}
	if disableClaudeAutoMem {
		if _, overridden := botEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !overridden {
			extraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
		}
	}
	prompt := opts.Prompt
	if sp := strings.TrimSpace(opts.SystemPrompt); sp != "" {
		prompt = sp + "\n\n" + prompt
	}
	synthBot := config.BotConfig{ID: "_bg_" + string(opts.Kind), Name: "Background Task", Workspace: tmpDir, Harness: targetHarness, Model: targetModel, ModelOptions: synthModelOptions, PermissionMode: config.PermissionModePlan, TimeoutSec: timeoutSec, Env: botEnv}
	turnRes, err := runner.RunTurn(ctx, harness.RunOptions{Bot: synthBot, Prompt: prompt, SessionID: "", Ephemeral: true, NoPool: true, TextOnly: true, SkipWorkspaceWrites: true, PermissionMode: config.PermissionModePlan, ExtraEnv: extraEnv})
	if err != nil {
		return nil, err
	}
	res := &BackgroundRunResult{Provider: config.BackgroundModelProviderHarness, Harness: targetHarness, Model: targetModel}
	if turnRes != nil {
		res.Text = turnRes.Text
		zzIf(turnRes.Model != "", func() { res.Model = turnRes.Model })
		res.InputTokens, res.OutputTokens = turnRes.Usage.InputTokens, turnRes.Usage.OutputTokens
	}
	return res, nil
}

func isHighOrMediumThinkingLevel(level string) bool {
	switch level {
	case "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func splitModelThinkingSuffixForDowngrade(harnessKind, rawModel string) (base string, sep byte, normLevel string) {
	s := strings.TrimSpace(rawModel)
	if s == "" {
		return "", 0, ""
	}
	kind := strings.ToLower(strings.TrimSpace(harnessKind))
	if idx := strings.LastIndexByte(s, ':'); idx > 0 && idx < len(s)-1 {
		if norm := normalizeModelThinkingLevel(s[idx+1:]); norm != "" {
			if b := strings.TrimSpace(s[:idx]); b != "" && !strings.HasSuffix(b, "/") {
				return b, ':', norm
			}
		}
	}
	if kind == "pi" {
		return s, 0, ""
	}
	for _, c := range []byte{'-', '_'} {
		if idx := strings.LastIndexByte(s, c); idx > 0 && idx < len(s)-1 {
			norm := normalizeModelThinkingLevel(s[idx+1:])
			if norm == "" || norm == "default" {
				continue
			}
			// Guard model names such as qwen-max / qwen3-max on non-claude harnesses.
			if norm == "max" && kind != "claude" {
				continue
			}
			if b := strings.TrimSpace(s[:idx]); b != "" && !strings.HasSuffix(b, "/") {
				return b, c, norm
			}
		}
	}
	return s, 0, ""
}

func pickLowestThinkingOption(runner harness.Harness) (optKey, optVal string, isBool bool, found bool) {
	if runner == nil {
		return "", "", false, false
	}
	descs := harness.ModelOptionDescriptorsOf(runner)
	if len(descs) == 0 {
		return "", "", false, false
	}
	var boolKey string
	for _, d := range descs {
		if !harness.IsThinkingOptionID(d.ID) {
			continue
		}
		if d.Kind == harness.ModelOptionKindSelect && len(d.Options) > 0 {
			for _, ch := range harness.SortThinkingChoices(d.Options) {
				v := strings.TrimSpace(ch.Value)
				switch normalizeModelThinkingLevel(v) {
				case "off", "minimal", "low":
					return d.ID, v, false, true
				}
			}
		} else if d.Kind == harness.ModelOptionKindBoolean && boolKey == "" {
			boolKey = d.ID
		}
	}
	if boolKey != "" {
		return boolKey, "false", true, true
	}
	return "", "", false, false
}

func acpLiveModelsSlice(runner harness.Harness) []string {
	acpRunner, ok := runner.(*harness.ACPHarness)
	if !ok || acpRunner == nil {
		return nil
	}
	models, ok, err := acpRunner.LiveModels(context.Background())
	if err != nil || !ok {
		return nil
	}
	return models
}

func hasCatalogModelFold(models []string, want string) bool {
	for _, m := range models {
		if strings.EqualFold(strings.TrimSpace(m), want) {
			return true
		}
	}
	return false
}

// downgradeComposerPredictionModel lowers high/medium thinking-tier qualifiers
// on backgroundModel ONLY for ephemeral composer prediction turns, producing
// harness-compatible model/options without mutating user configuration.
func downgradeComposerPredictionModel(harnessKind, rawModel string, runner harness.Harness) (string, map[string]string) {
	trimmed := strings.TrimSpace(rawModel)
	if trimmed == "" {
		return trimmed, nil
	}
	base, sep, normLevel := splitModelThinkingSuffixForDowngrade(harnessKind, trimmed)
	if !isHighOrMediumThinkingLevel(normLevel) {
		return trimmed, nil
	}
	kind := strings.ToLower(strings.TrimSpace(harnessKind))
	switch kind {
	case "pi":
		return base + ":off", nil
	case "claude", "codex":
		return base, map[string]string{harness.ModelOptionIDEffort: "low"}
	case "opencode":
		if sep == '-' {
			return base + "-low", map[string]string{harness.ModelOptionIDEffort: "low"}
		}
		return base, map[string]string{harness.ModelOptionIDEffort: "low"}
	case "dsh":
		optKey, optVal, _, ok := pickLowestThinkingOption(runner)
		if !ok {
			optKey, optVal = harness.ModelOptionIDEffort, "low"
		}
		return base, map[string]string{optKey: optVal}
	case "agy":
		optKey, optVal, isBool, ok := pickLowestThinkingOption(runner)
		if ok && isBool {
			return base, map[string]string{optKey: "false"}
		}
		if !ok {
			optKey, optVal = harness.ModelOptionIDEffort, "low"
		}
		return base + "-" + optVal, map[string]string{optKey: optVal}
	default:
		// Generic ACP harnesses (codebuddy, qoder, grok, trae, copilot, kimi, qwen, minimax, custom ACP).
		optKey, optVal, isBool, ok := pickLowestThinkingOption(runner)
		if ok && isBool {
			return base, map[string]string{optKey: "false"}
		}
		if !ok {
			optKey, optVal = harness.ModelOptionIDEffort, "low"
		}
		live := acpLiveModelsSlice(runner)
		if sep == '-' {
			dashCand := base + "-" + optVal
			if len(live) > 0 && hasCatalogModelFold(live, base) && !hasCatalogModelFold(live, dashCand) {
				return base, map[string]string{optKey: optVal}
			}
			return dashCand, map[string]string{optKey: optVal}
		}
		if len(live) > 0 {
			if colonCand := base + ":" + optVal; hasCatalogModelFold(live, colonCand) {
				return colonCand, map[string]string{optKey: optVal}
			}
			if dashCand := base + "-" + optVal; hasCatalogModelFold(live, dashCand) {
				return dashCand, map[string]string{optKey: optVal}
			}
		}
		return base, map[string]string{optKey: optVal}
	}
}

func downgradeComposerPredictionOpenAIModel(rawModel string) string {
	trimmed := strings.TrimSpace(rawModel)
	if trimmed == "" {
		return trimmed
	}
	base, _, normLevel := splitModelThinkingSuffixForDowngrade("openai", trimmed)
	if !isHighOrMediumThinkingLevel(normLevel) {
		return trimmed
	}
	return base
}
func normalizeOpenAIChatEndpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u == "" {
		return ""
	}
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	if strings.HasSuffix(u, "/v1") {
		return u + "/chat/completions"
	}
	return u + "/v1/chat/completions"
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type openAIChatRequest struct {
	Model       string              `json:"model"`
	Messages    []openAIChatMessage `json:"messages"`
	Temperature float64             `json:"temperature"`
}
type openAIChatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func parseOpenAIMessageContent(raw json.RawMessage) string {
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var asStr string
	if json.Unmarshal(raw, &asStr) == nil {
		return asStr
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			zzIf(p.Text != "", func() { b.WriteString(p.Text) })
		}
		return b.String()
	}
	return ""
}
func runBackgroundOpenAITurn(ctx context.Context, target resolvedBackgroundTarget, opts BackgroundRunOptions, timeoutSec int) (*BackgroundRunResult, error) {
	endpoint := normalizeOpenAIChatEndpoint(target.baseURL)
	if endpoint == "" {
		return nil, errors.New("background model baseUrl is empty")
	}
	if strings.TrimSpace(target.model) == "" {
		return nil, errors.New("background model name is empty")
	}
	msgs := make([]openAIChatMessage, 0, 2)
	if sp := strings.TrimSpace(opts.SystemPrompt); sp != "" {
		msgs = append(msgs, openAIChatMessage{Role: "system", Content: sp})
	}
	msgs = append(msgs, openAIChatMessage{Role: "user", Content: opts.Prompt})
	reqBody, err := json.Marshal(openAIChatRequest{Model: target.model, Messages: msgs, Temperature: 0.2})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(target.apiKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai background request failed: %w", err)
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxBackgroundOpenAIRespBytes))
	if err != nil {
		return nil, fmt.Errorf("read openai background response: %w", err)
	}
	var parsed openAIChatResponse
	if _ = json.Unmarshal(rawResp, &parsed); resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := ""
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			msg = strings.TrimSpace(parsed.Error.Message)
		} else {
			msg = truncateRunes(strings.TrimSpace(string(rawResp)), 240)
		}
		return nil, fmt.Errorf("openai background HTTP %d: %s", resp.StatusCode, msg)
	}
	if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return nil, fmt.Errorf("openai background API error: %s", strings.TrimSpace(parsed.Error.Message))
	}
	if len(parsed.Choices) == 0 {
		return nil, errors.New("openai background response contained no choices")
	}
	text, outModel := parseOpenAIMessageContent(parsed.Choices[0].Message.Content), cmp.Or(strings.TrimSpace(parsed.Model), target.model)
	return &BackgroundRunResult{Text: text, Provider: config.BackgroundModelProviderOpenAI, Model: outModel, InputTokens: parsed.Usage.PromptTokens, OutputTokens: parsed.Usage.CompletionTokens}, nil
}
