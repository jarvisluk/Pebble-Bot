package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/config"
)

type ACPOptions struct {
	Kind            string
	Label           string
	Binaries        []string
	Args            []string
	EnvPrefix       string
	ConfigDir       string
	StateDir        string
	ConfigDirFlag   string
	DefaultModels   []string
	BuiltinCommands []SlashCommand
}

type ACPHarness struct {
	opts     ACPOptions
	pool     procPool[*acpProc]
	commands acpCommandCache
}

type acpProc struct {
	*acpClient
	appliedModel      string
	advertisesModels  bool
	availableModels   map[string]bool
	modelConfigID     string
	needsInstructions bool
	tempDir           string
	cleanOnce         sync.Once
}

func (p *acpProc) kill() {
	p.acpClient.kill()
	p.cleanOnce.Do(func() {
		if p.tempDir != "" {
			_ = os.RemoveAll(p.tempDir)
		}
	})
}

func NewCodeBuddyHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "codebuddy",
		Label:         "CodeBuddy CLI",
		Binaries:      []string{"codebuddy"},
		Args:          []string{"--acp"},
		EnvPrefix:     "CODEBUDDY",
		ConfigDir:     ".codebuddy",
		DefaultModels: []string{"deepseek-v3", "deepseek-r1", "hunyuan-turbos"},
	})
}

func NewQoderHarness() *ACPHarness {
	return NewQoderHarnessWithStateDir("")
}

func NewQoderHarnessWithStateDir(stateDir string) *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "qoder",
		Label:         "Qoder CLI",
		Binaries:      []string{"qoderclicn", "qoder"},
		Args:          []string{"acp"},
		EnvPrefix:     "QODER",
		ConfigDir:     ".qoder",
		StateDir:      strings.TrimSpace(stateDir),
		ConfigDirFlag: "--config-dir",
		DefaultModels: []string{"auto", "qwen3-coder-plus"},
	})
}

func NewTraeHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "trae",
		Label:         "Trae CLI",
		Binaries:      []string{"traecli"},
		Args:          []string{"acp", "serve"},
		EnvPrefix:     "TRAE",
		ConfigDir:     ".trae",
		DefaultModels: []string{"auto"},
	})
}

func NewGrokHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "grok",
		Label:         "Grok CLI",
		Binaries:      []string{"grok"},
		Args:          []string{"agent", "stdio"},
		EnvPrefix:     "GROK",
		ConfigDir:     ".grok",
		DefaultModels: []string{"grok-4", "grok-code-fast-1"},
	})
}

func NewACPHarness(opts ACPOptions) *ACPHarness {
	return &ACPHarness{opts: opts}
}

func (h *ACPHarness) Kind() string  { return h.opts.Kind }
func (h *ACPHarness) Label() string { return h.opts.Label }

func (h *ACPHarness) PermissionCapabilities() PermissionCapabilities {
	return acpPermissionCapabilities()
}

func (h *ACPHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{
		ImageDelivery:       ImageDeliveryInlineBase64,
		MaxInlineImageBytes: 4 << 20,
		MaxImageDimension:   2048,
		MaxImagesPerTurn:    20,
	}
}

func (h *ACPHarness) ListCommands(_ context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := h.opts.BuiltinCommands
	if len(builtins) == 0 {
		builtins = []SlashCommand{
			{Name: "clear", Description: "Clear session history", Source: "harness"},
			{Name: "plan", Description: "Switch to plan mode", Source: "harness"},
			{Name: "review", Description: "Review code changes", Source: "harness"},
			{Name: "init", Description: "Initialize project config", Source: "harness"},
			{Name: "help", Description: "Show available commands", Source: "harness"},
		}
	}

	cached := h.commands.get(bot.ID)

	var local []SlashCommand
	if dir := strings.TrimSpace(h.opts.ConfigDir); dir != "" {
		if bot.Workspace != "" {
			local = append(local, scanMarkdownCommands(filepath.Join(bot.Workspace, dir, "commands"), "harness")...)
			local = append(local, scanSkillDirs(filepath.Join(bot.Workspace, dir, "skills"))...)
		}
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanMarkdownCommands(filepath.Join(home, dir, "commands"), "harness")...)
			local = append(local, scanSkillDirs(filepath.Join(home, dir, "skills"))...)
		}
	}
	local = append(local, scanSharedSkills(bot.Workspace)...)
	return mergeSlashCommands(cached, builtins, local), nil
}

func (h *ACPHarness) ListAgents(_ context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	var local []AgentInfo
	if dir := strings.TrimSpace(h.opts.ConfigDir); dir != "" {
		if bot.Workspace != "" {
			local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, dir, "agents"))...)
		}
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanAgentsDir(filepath.Join(home, dir, "agents"))...)
		}
	}
	return mergeAgents(local), nil
}

func (h *ACPHarness) Models(context.Context) ([]string, error) {
	return append([]string(nil), h.opts.DefaultModels...), nil
}

func (h *ACPHarness) Close() {
	h.pool.close()
}

func (h *ACPHarness) Reload() {
	h.pool.clear()
}

func (h *ACPHarness) resolveBinary() (string, error) {
	if h.opts.EnvPrefix != "" {
		if v := strings.TrimSpace(os.Getenv(h.opts.EnvPrefix + "_BIN")); v != "" {
			return v, nil
		}
	}
	for _, bin := range h.opts.Binaries {
		if p, ok := findBinary(bin); ok {
			return p, nil
		}
	}
	if len(h.opts.Binaries) > 0 {
		return h.opts.Binaries[0], nil
	}
	return "", fmt.Errorf("no binary configured for harness %q", h.opts.Kind)
}

func (h *ACPHarness) getOrStartProc(ctx context.Context, opts RunOptions) (*acpProc, func(), error) {
	bot := opts.Bot
	wantAuto := EffectivePermissionMode(opts) == config.PermissionModeAuto
	envDigest := poolEnvDigest(opts)
	return h.pool.acquire(
		bot.ID,
		func(p *acpProc) bool {
			if p.workspace != bot.Workspace || opts.SessionID == "" || p.sessionID != opts.SessionID || p.envDigest != envDigest {
				return false
			}
			if p.bypassSession != wantAuto {
				return false
			}
			if !wantAuto && isACPBypassMode(p.appliedMode) {
				return false
			}
			return true
		},
		func() (*acpProc, error) {
			return h.startProc(ctx, opts)
		},
	)
}

func (h *ACPHarness) startProc(ctx context.Context, opts RunOptions) (*acpProc, error) {
	bot := opts.Bot
	bin, err := h.resolveBinary()
	if err != nil {
		return nil, err
	}
	var iso isolatedDirHandle
	args := append([]string(nil), h.opts.Args...)
	if flag := strings.TrimSpace(h.opts.ConfigDirFlag); flag != "" && h.opts.Kind == "qoder" {
		iso, err = prepareQoderConfigDir(h.opts.StateDir, opts)
		if err != nil {
			return nil, err
		}
		if iso.dir != "" {
			args = append([]string{flag, iso.dir}, args...)
		}
	}
	cmd := exec.Command(bin, args...)
	if bot.Workspace != "" {
		cmd.Dir = bot.Workspace
	}
	cmd.Env = procEnv(cmd, opts)

	lp, err := startLineProc(cmd)
	if err != nil {
		iso.cleanup()
		return nil, err
	}
	ap := &acpProc{
		acpClient: newACPClient(lp, bot.Workspace, "acp", nil),
		tempDir:   iso.tempDir,
	}
	ap.envDigest = poolEnvDigest(opts)
	if EffectivePermissionMode(opts) == config.PermissionModeAuto {
		ap.bypassSession = true
	}

	if err := ap.initialize(ctx); err != nil {
		ap.kill()
		return nil, err
	}
	if err := ap.openGenericSession(ctx, bot.Workspace, opts, func(msg rpcMessage) {
		h.captureUpdateCommands(bot.ID, msg)
	}); err != nil {
		ap.kill()
		return nil, err
	}
	return ap, nil
}

func (p *acpProc) openGenericSession(ctx context.Context, workspace string, opts RunOptions, onMsg func(rpcMessage)) error {
	timeout := p.effectiveSessionOpenTimeout()
	cwd := workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	mcpServers := acpMCPServers(opts)

	var (
		res     json.RawMessage
		err     error
		sid     string
		resumed bool
	)
	if !opts.Ephemeral && opts.SessionID != "" {
		resumeCtx, resumeCancel := context.WithTimeout(ctx, timeout)
		res, err = p.call(resumeCtx, "session/resume", map[string]any{
			"sessionId":  opts.SessionID,
			"cwd":        cwd,
			"mcpServers": mcpServers,
		}, onMsg)
		resumeCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				err = formatACPTimeoutError(p.logPrefix, "session/resume", timeout, p.stderrDetail(), err)
			}
			fallback, retErr := classifyACPResumeError(opts.SessionID, err)
			if !fallback {
				return retErr
			}
			log.Printf("[%s] session/resume unsupported for %s, creating new session: %v", p.logPrefix, opts.SessionID, err)
			res = nil
		} else {
			sid = opts.SessionID
			resumed = true
		}
	}
	if res == nil {
		newCtx, newCancel := context.WithTimeout(ctx, timeout)
		res, err = p.call(newCtx, "session/new", map[string]any{
			"cwd":        cwd,
			"mcpServers": mcpServers,
		}, onMsg)
		newCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return formatACPTimeoutError(p.logPrefix, "session/new", timeout, p.stderrDetail(), err)
			}
			return err
		}
	}

	var out struct {
		SessionID string `json:"sessionId"`
		Modes     *struct {
			CurrentModeID  string `json:"currentModeId"`
			AvailableModes []struct {
				ID string `json:"id"`
			} `json:"availableModes"`
		} `json:"modes"`
		Models *struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ID      string `json:"id"`
				ModelID string `json:"modelId"`
			} `json:"availableModels"`
		} `json:"models"`
		ConfigOptions []struct {
			ID           string `json:"id"`
			Category     string `json:"category"`
			CurrentValue string `json:"currentValue"`
		} `json:"configOptions"`
	}
	_ = json.Unmarshal(res, &out)
	if out.SessionID != "" {
		sid = out.SessionID
	}
	if sid == "" {
		sid = fmt.Sprintf("acp-%d", time.Now().UnixNano())
	}
	modes := make(map[string]bool)
	var currentMode string
	if out.Modes != nil {
		currentMode = strings.TrimSpace(out.Modes.CurrentModeID)
		for _, m := range out.Modes.AvailableModes {
			if m.ID != "" {
				modes[m.ID] = true
			}
		}
	}
	var currentModel string
	var availModels map[string]bool
	if out.Models != nil {
		p.advertisesModels = true
		currentModel = strings.TrimSpace(out.Models.CurrentModelID)
		if len(out.Models.AvailableModels) > 0 {
			availModels = make(map[string]bool, len(out.Models.AvailableModels))
			for _, m := range out.Models.AvailableModels {
				if id := strings.TrimSpace(m.ModelID); id != "" {
					availModels[id] = true
				}
				if id := strings.TrimSpace(m.ID); id != "" {
					availModels[id] = true
				}
			}
		}
	}
	var modelConfigID string
	for _, opt := range out.ConfigOptions {
		id := strings.TrimSpace(opt.ID)
		val := strings.TrimSpace(opt.CurrentValue)
		if id == "model" || strings.EqualFold(strings.TrimSpace(opt.Category), "model") {
			if modelConfigID == "" && id != "" {
				modelConfigID = id
			}
			if currentModel == "" && val != "" {
				currentModel = val
			}
		}
		if id == "mode" && currentMode == "" && val != "" {
			currentMode = val
		}
	}
	p.sessionID = sid
	p.availableModes = modes
	p.appliedMode = currentMode
	if isACPBypassMode(currentMode) {
		p.bypassSession = true
	}
	p.appliedModel = currentModel
	p.availableModels = availModels
	p.modelConfigID = modelConfigID
	p.needsInstructions = !resumed
	return nil
}

func (p *acpProc) setModelBestEffort(ctx context.Context, modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" || strings.EqualFold(modelID, "default") {
		return nil
	}
	if !p.advertisesModels && p.modelConfigID == "" {
		return nil
	}
	if len(p.availableModels) > 0 && !p.availableModels[modelID] {
		if _, bare := splitProviderModel(modelID); bare != "" && p.availableModels[bare] {
			modelID = bare
		}
	}
	if p.appliedModel == modelID {
		return nil
	}
	if p.advertisesModels {
		mCtx, mCancel := context.WithTimeout(ctx, acpControlRPCTimeout)
		_, mErr := p.call(mCtx, "session/set_model", map[string]any{
			"sessionId": p.sessionID,
			"modelId":   modelID,
		}, nil)
		mCancel()
		if mErr == nil {
			p.appliedModel = modelID
			return nil
		}
		if ctx.Err() != nil || !p.alive() {
			return mErr
		}
		if p.modelConfigID != "" || isACPMethodUnsupported(mErr) {
			cfgID := p.modelConfigID
			if cfgID == "" {
				cfgID = "model"
			}
			cCtx, cCancel := context.WithTimeout(ctx, acpControlRPCTimeout)
			_, cErr := p.call(cCtx, "session/set_config_option", map[string]any{
				"sessionId": p.sessionID,
				"configId":  cfgID,
				"value":     modelID,
			}, nil)
			cCancel()
			if cErr == nil {
				p.appliedModel = modelID
				return nil
			}
			if ctx.Err() != nil || !p.alive() {
				return cErr
			}
			mUnsupported := isACPMethodUnsupported(mErr)
			cUnsupported := isACPMethodUnsupported(cErr)
			if !cUnsupported {
				return fmt.Errorf("switch model to %q failed: %w", modelID, cErr)
			}
			if !mUnsupported {
				return fmt.Errorf("switch model to %q failed: %w", modelID, mErr)
			}
			log.Printf("[%s] model switch RPC unsupported for %q (set_model=%v, set_config_option=%v); keeping server default", p.logPrefix, modelID, mErr, cErr)
			return nil
		}
		if !isACPMethodUnsupported(mErr) {
			return fmt.Errorf("switch model to %q failed: %w", modelID, mErr)
		}
		log.Printf("[%s] session/set_model unsupported for %q (%v); keeping server default", p.logPrefix, modelID, mErr)
		return nil
	}

	cCtx, cCancel := context.WithTimeout(ctx, acpControlRPCTimeout)
	_, cErr := p.call(cCtx, "session/set_config_option", map[string]any{
		"sessionId": p.sessionID,
		"configId":  p.modelConfigID,
		"value":     modelID,
	}, nil)
	cCancel()
	if cErr == nil {
		p.appliedModel = modelID
		return nil
	}
	if ctx.Err() != nil || !p.alive() {
		return cErr
	}
	if !isACPMethodUnsupported(cErr) {
		return fmt.Errorf("switch model to %q failed: %w", modelID, cErr)
	}
	log.Printf("[%s] session/set_config_option(%s=%q) unsupported (%v); keeping server default", p.logPrefix, p.modelConfigID, modelID, cErr)
	return nil
}

func resolveACPInstructions(opts RunOptions) string {
	if opts.isTextOnly() {
		return ""
	}
	if _, _, isSlash := ParseSlashCommand(opts.Prompt); isSlash {
		return ""
	}
	inst := strings.TrimSpace(opts.SystemPromptAppend)
	if inst == "" && !opts.isComputerUseRole() {
		inst = readPlatformInstructions(opts.PlatformInstructionsPath)
	}
	return inst
}

func (h *ACPHarness) dropProc(botID string, p *acpProc) {
	h.pool.drop(botID, p)
}

func (h *ACPHarness) captureUpdateCommands(botID string, msg rpcMessage) {
	h.commands.captureNotification(botID, msg)
}

func (h *ACPHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	opts = prependFirstTurnSystemPrompt(opts)
	bot := opts.Bot
	ctx, cancel := withTurnTimeout(ctx, bot.TimeoutSec, opts)
	defer cancel()

	var (
		p        *acpProc
		release  func()
		err      error
		unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	)
	if unpooled {
		p, release, err = h.pool.acquireUnpooled(func() (*acpProc, error) {
			return h.startProc(ctx, opts)
		})
		if err != nil {
			return nil, err
		}
		defer release()
	} else {
		p, release, err = h.getOrStartProc(ctx, opts)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	dropProc := func() {
		if unpooled {
			release()
		} else {
			h.dropProc(bot.ID, p)
		}
	}

	mode := EffectivePermissionMode(opts)
	p.setTurn(ctx, opts)
	defer p.clearTurn()

	targetMode := pickACPMode(p.availableModes, mode)
	if mode != config.PermissionModeAuto {
		if targetMode == "" {
			if len(p.availableModes) > 0 || isACPBypassMode(p.appliedMode) {
				dropProc()
				return nil, fmt.Errorf("%s does not support permission mode %q", h.opts.Kind, mode)
			}
		} else if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			return nil, fmt.Errorf("%s set mode %q: %w", h.opts.Kind, targetMode, err)
		}
	} else if targetMode != "" {
		if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			return nil, fmt.Errorf("%s set mode %q: %w", h.opts.Kind, targetMode, err)
		}
	}

	if err := p.setModelBestEffort(ctx, bot.Model); err != nil {
		dropProc()
		return nil, fmt.Errorf("%s set model %q: %w", h.opts.Kind, strings.TrimSpace(bot.Model), err)
	}

	promptOpts := opts
	if p.needsInstructions {
		if inst := resolveACPInstructions(opts); inst != "" {
			promptOpts.Prompt = prependPlatformInstructions(promptOpts.Prompt, inst)
		}
		p.needsInstructions = false
	}

	acc := &acpTurnAccumulator{
		opts: opts,
		onCommands: func(cmds []SlashCommand) {
			h.commands.set(bot.ID, cmds)
		},
	}
	promptOut, err := p.runPrompt(ctx, acpPromptBlocksWithCaps(promptOpts, h.MediaCapabilities()), acc)
	if err != nil {
		partial := acc.partialResult(bot.ID, p.sessionID)
		dropProc()
		if ctx.Err() != nil {
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return partial, fmt.Errorf("%s failed for bot %q: %w", h.opts.Kind, bot.ID, err)
	}

	text := acc.text()
	if promptOut.StopReason == "cancelled" {
		return acc.partialResult(bot.ID, p.sessionID), ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	if promptOut.StopReason == "refusal" && text == "" {
		return acc.partialResult(bot.ID, p.sessionID), fmt.Errorf("%s refused the prompt for bot %q", h.opts.Kind, bot.ID)
	}
	usage := promptOut.toUsage(acc.contextUsed, acc.contextSize, len(acc.tools) > 0)
	resolvedModel := strings.TrimSpace(p.appliedModel)
	if resolvedModel == "" {
		resolvedModel = strings.TrimSpace(bot.Model)
	}
	prov, mod := splitProviderModel(resolvedModel)
	res := finish(&TurnResult{
		BotID:     bot.ID,
		SessionID: p.sessionID,
		Provider:  prov,
		Model:     mod,
	}, text, usage, started)
	res.Tools = acc.tools
	return res, nil
}

var _ Harness = (*ACPHarness)(nil)
