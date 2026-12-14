package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/secretstore"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultBackgroundModelTimeoutSec = 90
	maxBackgroundOpenAIRespBytes     = 4 << 20
)

var ErrBackgroundModelNotConfigured = errors.New("background model is not configured")

type BackgroundTaskKind string

const (
	BgTaskMemoryDream  BackgroundTaskKind = "memory_dream"
	BgTaskSessionFlush BackgroundTaskKind = "session_flush"
	BgTaskTest         BackgroundTaskKind = "test"
)

type RedactedBackgroundModelConfig struct {
	Provider         string `json:"provider"`
	Harness          string `json:"harness,omitempty"`
	Model            string `json:"model,omitempty"`
	BaseURL          string `json:"baseUrl,omitempty"`
	HasAPIKey        bool   `json:"hasApiKey,omitempty"`
	APIKeyEnvRef     string `json:"apiKeyEnvRef,omitempty"`
	Configured       bool   `json:"configured"`
	EffectiveLabel   string `json:"effectiveLabel,omitempty"`
	LegacyDreamModel string `json:"legacyDreamModel,omitempty"`
}

type BackgroundModelConfigPatch struct {
	Provider    *string `json:"provider,omitempty"`
	Harness     *string `json:"harness,omitempty"`
	Model       *string `json:"model,omitempty"`
	BaseURL     *string `json:"baseUrl,omitempty"`
	APIKey      *string `json:"apiKey,omitempty"`
	ClearAPIKey *bool   `json:"clearApiKey,omitempty"`
}

type BackgroundRunOptions struct {
	Kind         BackgroundTaskKind
	BotID        string
	SystemPrompt string
	Prompt       string
	TimeoutSec   int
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
	provider   string
	harness    string
	model      string
	baseURL    string
	apiKey     string
	configured bool
	legacy     bool
}

func (h *Hub) resolveBackgroundTargetLocked(override *config.BackgroundModelConfig) resolvedBackgroundTarget {
	bg := override
	if bg == nil && h.cfg != nil {
		bg = h.cfg.BackgroundModel
	}
	if bg != nil && bg.IsConfigured() {
		prov := bg.EffectiveProvider()
		if prov == config.BackgroundModelProviderOpenAI {
			return resolvedBackgroundTarget{
				provider:   prov,
				model:      strings.TrimSpace(bg.Model),
				baseURL:    strings.TrimSpace(bg.BaseURL),
				apiKey:     strings.TrimSpace(bg.APIKey),
				configured: true,
			}
		}
		hk := strings.TrimSpace(bg.Harness)
		m := strings.TrimSpace(bg.Model)
		if hk == "" {
			hk = h.defaultHarnessLocked()
		}
		if m == "" && h.cfg != nil {
			m = strings.TrimSpace(h.cfg.DefaultModelFor(hk))
		}
		return resolvedBackgroundTarget{
			provider:   config.BackgroundModelProviderHarness,
			harness:    hk,
			model:      m,
			configured: true,
		}
	}

	if override == nil && h.cfg != nil && h.cfg.Memory != nil {
		if legacy := h.cfg.Memory.EffectiveDreamModel(); legacy != "" {
			return resolvedBackgroundTarget{
				provider:   config.BackgroundModelProviderHarness,
				model:      legacy,
				configured: true,
				legacy:     true,
			}
		}
	}
	return resolvedBackgroundTarget{
		provider: config.BackgroundModelProviderHarness,
	}
}

func (h *Hub) defaultHarnessLocked() string {
	if h.cfg != nil {
		if explicit := strings.TrimSpace(h.cfg.DefaultHarness); explicit != "" {
			return explicit
		}
	}
	if installed, _ := detectHarnessFunc("opencode"); installed {
		return "opencode"
	}
	if h.registry != nil {
		for _, r := range h.registry.All() {
			if installed, _ := detectHarnessFunc(r.Kind()); installed {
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
	bg := config.CloneBackgroundModelConfig(h.cfg.BackgroundModel)
	cfgPath := h.cfg.ConfigPath
	resolved := h.resolveBackgroundTargetLocked(nil)
	h.lanesMu.RUnlock()

	envRef := config.RawBackgroundModelAPIKeyEnvRef(cfgPath)
	out := RedactedBackgroundModelConfig{
		Provider:       config.BackgroundModelProviderHarness,
		Configured:     resolved.configured,
		EffectiveLabel: formatBackgroundEffectiveLabel(resolved),
		APIKeyEnvRef:   envRef,
	}
	if bg != nil {
		out.Provider = bg.EffectiveProvider()
		out.Harness = strings.TrimSpace(bg.Harness)
		out.Model = strings.TrimSpace(bg.Model)
		out.BaseURL = strings.TrimSpace(bg.BaseURL)
		out.HasAPIKey = strings.TrimSpace(bg.APIKey) != "" || envRef != ""
	} else {
		out.HasAPIKey = envRef != ""
	}
	if resolved.legacy {
		out.LegacyDreamModel = resolved.model
		if out.Model == "" {
			out.Model = resolved.model
		}
	}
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
		rawKey := strings.TrimSpace(*patch.APIKey)
		if !isRedactedPlaceholder(rawKey) && config.ContainsEnvRef(rawKey) {
			return fmt.Errorf("backgroundModel.apiKey cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly")
		}
	}
	return nil
}

func mergeBackgroundModelExpanded(cur *config.BackgroundModelConfig, patch BackgroundModelConfigPatch) *config.BackgroundModelConfig {
	next := config.CloneBackgroundModelConfig(cur)
	if next == nil {
		next = &config.BackgroundModelConfig{}
	}
	if patch.Provider != nil {
		next.Provider = strings.ToLower(strings.TrimSpace(*patch.Provider))
	}
	if patch.Harness != nil {
		next.Harness = strings.TrimSpace(*patch.Harness)
	}
	if patch.Model != nil {
		next.Model = strings.TrimSpace(*patch.Model)
	}
	if patch.BaseURL != nil {
		next.BaseURL = strings.TrimSpace(*patch.BaseURL)
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		next.APIKey = ""
	} else if patch.APIKey != nil {
		rawKey := strings.TrimSpace(*patch.APIKey)
		if !isRedactedPlaceholder(rawKey) {
			next.APIKey = rawKey
		}
	}
	next.Provider = next.EffectiveProvider()
	return next
}

func mergeBackgroundModelOnDisk(curDisk, prevExpanded, nextExpanded *config.BackgroundModelConfig, patch BackgroundModelConfigPatch) *config.BackgroundModelConfig {
	out := config.CloneBackgroundModelConfig(curDisk)
	if out == nil {
		out = &config.BackgroundModelConfig{}
	}
	out.Provider = nextExpanded.EffectiveProvider()
	out.Harness = nextExpanded.Harness
	prevBase := ""
	prevModel := ""
	prevKey := ""
	if prevExpanded != nil {
		prevBase = strings.TrimSpace(prevExpanded.BaseURL)
		prevModel = strings.TrimSpace(prevExpanded.Model)
		prevKey = strings.TrimSpace(prevExpanded.APIKey)
	}
	if patch.BaseURL != nil {
		submitted := strings.TrimSpace(*patch.BaseURL)
		if !(submitted == prevBase && config.ContainsEnvRef(out.BaseURL)) {
			out.BaseURL = submitted
		}
	}
	if patch.Model != nil {
		submitted := strings.TrimSpace(*patch.Model)
		if !(submitted == prevModel && config.ContainsEnvRef(out.Model)) {
			out.Model = submitted
		}
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		out.APIKey = ""
	} else if patch.APIKey != nil {
		submitted := strings.TrimSpace(*patch.APIKey)
		if !isRedactedPlaceholder(submitted) {
			if !(submitted == prevKey && config.ContainsEnvRef(out.APIKey)) {
				out.APIKey = submitted
			}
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
		hasModel := strings.TrimSpace(merged.Model) != ""
		if hasBase != hasModel {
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
		rawKey := strings.TrimSpace(*patch.APIKey)
		if strings.HasPrefix(rawKey, secretstore.RefPrefix) {
			resolved, err := h.ConsumeSecretRef(rawKey, "")
			if err != nil {
				return fmt.Errorf("resolve backgroundModel.apiKey secretRef: %w", err)
			}
			patch.APIKey = &resolved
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
		hasModel := strings.TrimSpace(nextExpanded.Model) != ""
		if hasBase != hasModel {
			h.lanesMu.Unlock()
			return errors.New("backgroundModel openai provider requires both baseUrl and model (or leave both empty to disable)")
		}
	}

	if h.cfg.ConfigPath != "" {
		err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			raw.BackgroundModel = mergeBackgroundModelOnDisk(raw.BackgroundModel, prevExpanded, nextExpanded, patch)
			if raw.Memory != nil && raw.Memory.Dream != nil && raw.Memory.Dream.Model != "" {
				raw.Memory.Dream.Model = ""
			}
			return nil
		})
		if err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}

	h.cfg.BackgroundModel = nextExpanded
	if h.cfg.Memory != nil && h.cfg.Memory.Dream != nil && h.cfg.Memory.Dream.Model != "" {
		h.cfg.Memory.Dream.Model = ""
	}
	memStore := h.memory
	engineCfg := buildMemoryEngineConfig(h.cfg.Memory, "")
	if lbl := formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil)); lbl != "" {
		engineCfg.DreamModel = lbl
	}
	h.lanesMu.Unlock()

	if memStore != nil {
		memStore.UpdateConfig(engineCfg)
	}
	h.notifySchedulesChanged()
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

	res, err := h.runBackgroundTaskWithTarget(testCtx, target, BackgroundRunOptions{
		Kind:         BgTaskTest,
		SystemPrompt: "Reply with OK only.",
		Prompt:       "ping",
		TimeoutSec:   30,
	})
	if err != nil {
		return BackgroundModelTestResult{
			OK:       false,
			Provider: target.provider,
			Harness:  target.harness,
			Model:    target.model,
			Error:    err.Error(),
		}
	}
	return BackgroundModelTestResult{
		OK:        true,
		Provider:  res.Provider,
		Harness:   res.Harness,
		Model:     res.Model,
		Reply:     truncateRunes(strings.TrimSpace(res.Text), 120),
		LatencyMs: res.DurationMs,
	}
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
	if timeoutSec <= 0 {
		timeoutSec = defaultBackgroundModelTimeoutSec
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	started := time.Now()
	var res *BackgroundRunResult
	if target.provider == config.BackgroundModelProviderOpenAI {
		res, err = runBackgroundOpenAITurn(runCtx, target, opts, timeoutSec)
	} else {
		res, err = h.runBackgroundHarnessTurn(runCtx, target, opts, timeoutSec)
	}
	durMs := time.Since(started).Milliseconds()
	if err != nil {
		if runCtx.Err() == nil {
			log.Printf("[bg-model] kind=%s provider=%s harness=%s model=%s bot=%s failed in %dms: %v",
				opts.Kind, target.provider, target.harness, target.model, opts.BotID, durMs, err)
		}
		return nil, err
	}
	res.DurationMs = durMs
	log.Printf("[bg-model] kind=%s provider=%s harness=%s model=%s bot=%s ok in %dms (in=%d out=%d)",
		opts.Kind, res.Provider, res.Harness, res.Model, opts.BotID, durMs, res.InputTokens, res.OutputTokens)
	return res, nil
}

func (h *Hub) runBackgroundHarnessTurn(ctx context.Context, target resolvedBackgroundTarget, opts BackgroundRunOptions, timeoutSec int) (*BackgroundRunResult, error) {
	targetHarness := strings.TrimSpace(target.harness)
	targetModel := strings.TrimSpace(target.model)

	var botEnv map[string]string
	h.lanesMu.RLock()
	if targetHarness == "" && target.legacy && opts.BotID != "" {
		if lane := h.lanes[opts.BotID]; lane != nil {
			targetHarness = strings.TrimSpace(lane.bot.Harness)
			if len(lane.bot.Env) > 0 {
				botEnv = make(map[string]string, len(lane.bot.Env))
				for k, v := range lane.bot.Env {
					botEnv[k] = v
				}
			}
		}
	}
	if targetHarness == "" {
		targetHarness = h.defaultHarnessLocked()
	}
	if targetModel == "" && h.cfg != nil {
		targetModel = strings.TrimSpace(h.cfg.DefaultModelFor(targetHarness))
	}
	disableClaudeAutoMem := h.cfg == nil || h.cfg.Memory.ShouldDisableClaudeAutoMemory()
	h.lanesMu.RUnlock()

	runner, err := h.registry.Get(targetHarness)
	if err != nil {
		return nil, err
	}

	h.activeEphemeralMu.Lock()
	h.activeEphemeral[targetHarness]++
	h.activeEphemeralMu.Unlock()
	defer func() {
		h.activeEphemeralMu.Lock()
		if h.activeEphemeral[targetHarness] > 0 {
			h.activeEphemeral[targetHarness]--
		}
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

	synthBot := config.BotConfig{
		ID:             "_bg_" + string(opts.Kind),
		Name:           "Background Task",
		Workspace:      tmpDir,
		Harness:        targetHarness,
		Model:          targetModel,
		PermissionMode: config.PermissionModePlan,
		TimeoutSec:     timeoutSec,
		Env:            botEnv,
	}

	turnRes, err := runner.RunTurn(ctx, harness.RunOptions{
		Bot:                 synthBot,
		Prompt:              prompt,
		SessionID:           "",
		Ephemeral:           true,
		NoPool:              true,
		TextOnly:            true,
		SkipWorkspaceWrites: true,
		PermissionMode:      config.PermissionModePlan,
		ExtraEnv:            extraEnv,
	})
	if err != nil {
		return nil, err
	}
	res := &BackgroundRunResult{
		Provider: config.BackgroundModelProviderHarness,
		Harness:  targetHarness,
		Model:    targetModel,
	}
	if turnRes != nil {
		res.Text = turnRes.Text
		if turnRes.Model != "" {
			res.Model = turnRes.Model
		}
		res.InputTokens = turnRes.Usage.InputTokens
		res.OutputTokens = turnRes.Usage.OutputTokens
	}
	return res, nil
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
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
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
			if p.Text != "" {
				b.WriteString(p.Text)
			}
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

	reqBody, err := json.Marshal(openAIChatRequest{
		Model:       target.model,
		Messages:    msgs,
		Temperature: 0.2,
	})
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
	_ = json.Unmarshal(rawResp, &parsed)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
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

	text := parseOpenAIMessageContent(parsed.Choices[0].Message.Content)
	outModel := strings.TrimSpace(parsed.Model)
	if outModel == "" {
		outModel = target.model
	}
	return &BackgroundRunResult{
		Text:         text,
		Provider:     config.BackgroundModelProviderOpenAI,
		Model:        outModel,
		InputTokens:  parsed.Usage.PromptTokens,
		OutputTokens: parsed.Usage.CompletionTokens,
	}, nil
}
