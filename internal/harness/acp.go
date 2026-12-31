package harness

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type ACPOptions struct {
	Kind, Label                                   string
	Binaries, Args                                []string
	EnvPrefix, ConfigDir, StateDir, ConfigDirFlag string
	Env                                           map[string]string
	DefaultModels                                 []string
	BuiltinCommands                               []SlashCommand
	Summary                                       string
	Custom                                        bool
}
type ACPHarness struct {
	opts              ACPOptions
	pool              procPool[*acpProc]
	commands          acpCommandCache
	modelsMu          sync.Mutex
	liveModels        []string
	liveModelNames    map[string]string
	optionsMu         sync.Mutex
	optionDescriptors []ModelOptionDescriptor
}
type acpProc struct {
	*acpClient
	binary            string
	hostAuthFP        string
	needsInstructions bool
	readOnlyPaths     map[string]struct{}
	tempDir           string
	cleanOnce         sync.Once
}

func (p *acpProc) coversReadOnlyPaths(paths []string) bool {
	for _, dir := range normalizedReadOnlyPaths(paths) {
		if _, ok := p.readOnlyPaths[dir]; !ok {
			return false
		}
	}
	return true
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
	return NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy CLI", Binaries: []string{"codebuddy", "cbc"}, Args: []string{"--acp"}, EnvPrefix: "CODEBUDDY", ConfigDir: ".codebuddy", DefaultModels: []string{"deepseek-v4-pro", "deepseek-v4-flash", "hunyuan-turbos"}})
}
func NewQoderHarness() *ACPHarness { return NewQoderHarnessWithStateDir("") }
func NewQoderHarnessWithStateDir(stateDir string) *ACPHarness {
	return NewACPHarness(ACPOptions{Kind: "qoder", Label: "Qoder CLI", Binaries: []string{"qodercli", "qoderclicn", "qoder", "qodercn"}, Args: []string{"--acp"}, EnvPrefix: "QODER", ConfigDir: ".qoder", StateDir: strings.TrimSpace(stateDir), ConfigDirFlag: "--config-dir", DefaultModels: []string{"auto", "qwen3-coder-plus"}})
}
func NewTraeHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{Kind: "trae", Label: "Trae CLI", Binaries: []string{"traecli"}, Args: []string{"acp", "serve"}, EnvPrefix: "TRAE", ConfigDir: ".trae", DefaultModels: []string{"auto"}})
}
func NewGrokHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{Kind: "grok", Label: "Grok CLI", Binaries: []string{"grok"}, Args: []string{"agent", "stdio"}, EnvPrefix: "GROK", ConfigDir: ".grok", DefaultModels: []string{"grok-4.7", "grok-4.6", "grok-4.5"}})
}
func NewCopilotHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{Kind: "copilot", Label: "GitHub Copilot CLI", Binaries: []string{"copilot"}, Args: []string{"--acp"}, EnvPrefix: "COPILOT", ConfigDir: ".copilot", DefaultModels: []string{"claude-sonnet-5.6", "gpt-6.3-astra", "gpt-6.2-sol", "gemini-helium"}})
}
func NewKimiHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{Kind: "kimi", Label: "Kimi Code CLI", Binaries: []string{"kimi"}, Args: []string{"acp"}, EnvPrefix: "KIMI", ConfigDir: ".kimi", DefaultModels: []string{"kimi-k3.1-pro", "k3.2-flash", "kimi-k2.7-code", "kimi-for-coding"}})
}
func NewQwenHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{Kind: "qwen", Label: "Qwen Code", Binaries: []string{"qwen"}, Args: []string{"--acp"}, EnvPrefix: "QWEN", ConfigDir: ".qwen", DefaultModels: []string{"qwen4-max", "qwen3-coder-plus", "qwen3-coder-flash"}})
}
func NewMinimaxHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{Kind: "minimax", Label: "MiniMax Code", Binaries: []string{"mcode", "minimax-code", "minimax"}, Args: []string{"acp"}, EnvPrefix: "MINIMAX", ConfigDir: ".minimax", DefaultModels: []string{"MiniMax-M4", "MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.5", "MiniMax-M2.5-highspeed"}})
}
func NewCustomACPHarness(cfg config.CustomHarnessConfig, stateDir string) *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          strings.TrimSpace(cfg.ID),
		Label:         cmp.Or(strings.TrimSpace(cfg.Label), strings.TrimSpace(cfg.ID)),
		Binaries:      []string{strings.TrimSpace(cfg.Command)},
		Args:          append([]string(nil), cfg.Args...),
		Env:           maps.Clone(cfg.Env),
		ConfigDirFlag: strings.TrimSpace(cfg.ConfigDirFlag),
		ConfigDir:     strings.TrimSpace(cfg.ConfigDir),
		StateDir:      strings.TrimSpace(stateDir),
		DefaultModels: append([]string(nil), cfg.DefaultModels...),
		Summary:       strings.TrimSpace(cfg.Summary),
		Custom:        true,
	})
}
func NewACPHarness(opts ACPOptions) *ACPHarness { return &ACPHarness{opts: opts} }
func (h *ACPHarness) Kind() string              { return h.opts.Kind }
func (h *ACPHarness) Label() string             { return h.opts.Label }
func (h *ACPHarness) IsCustom() bool            { return h.opts.Custom }
func (h *ACPHarness) Summary() string           { return h.opts.Summary }
func (h *ACPHarness) SupportsSteer() bool       { return true }
func (h *ACPHarness) PermissionCapabilities() PermissionCapabilities {
	return acpPermissionCapabilities()
}
func (h *ACPHarness) ModelOptionDescriptors() []ModelOptionDescriptor {
	h.optionsMu.Lock()
	defer h.optionsMu.Unlock()
	if len(h.optionDescriptors) == 0 {
		return nil
	}
	return append([]ModelOptionDescriptor(nil), h.optionDescriptors...)
}
func (h *ACPHarness) setOptionDescriptors(descs []ModelOptionDescriptor) {
	if len(descs) == 0 {
		return
	}
	h.optionsMu.Lock()
	h.optionDescriptors = append([]ModelOptionDescriptor(nil), descs...)
	h.optionsMu.Unlock()
}
func (h *ACPHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{ImageDelivery: ImageDeliveryInlineBase64, MaxInlineImageBytes: 4 << 20, MaxImageDimension: 2048, MaxImagesPerTurn: 20}
}
func (h *ACPHarness) ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := h.opts.BuiltinCommands
	zzSet(len(builtins) == 0, &builtins, []SlashCommand{{Name: "clear", Description: "Clear session history", Source: "harness"}, {Name: "plan", Description: "Switch to plan mode", Source: "harness"}, {Name: "review", Description: "Review code changes", Source: "harness"}, {Name: "init", Description: "Initialize project config", Source: "harness"}, {Name: "help", Description: "Show available commands", Source: "harness"}})
	inheritHost := contextInheritsHostConfig(ctx)
	cached := h.commands.get(bot.ID)
	var local []SlashCommand
	if dir := strings.TrimSpace(h.opts.ConfigDir); dir != "" {
		if bot.Workspace != "" {
			local = append(local, scanMarkdownCommands(filepath.Join(bot.Workspace, dir, "commands"), "harness")...)
			local = append(local, scanSkillDirs(filepath.Join(bot.Workspace, dir, "skills"))...)
		}
		if inheritHost {
			if home, err := os.UserHomeDir(); err == nil {
				local = append(local, scanMarkdownCommands(filepath.Join(home, dir, "commands"), "harness")...)
				local = append(local, scanSkillDirs(filepath.Join(home, dir, "skills"))...)
			}
		}
	}
	local = append(local, scanSharedSkills(bot.Workspace, inheritHost)...)
	return mergeSlashCommands(cached, builtins, local), nil
}
func (h *ACPHarness) ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	inheritHost := contextInheritsHostConfig(ctx)
	var local []AgentInfo
	if dir := strings.TrimSpace(h.opts.ConfigDir); dir != "" {
		if bot.Workspace != "" {
			local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, dir, "agents"))...)
		}
		if inheritHost {
			if home, err := os.UserHomeDir(); err == nil {
				local = append(local, scanAgentsDir(filepath.Join(home, dir, "agents"))...)
			}
		}
	}
	return mergeAgents(local), nil
}
func (h *ACPHarness) recordSessionModels(avail map[string]bool, labels map[string]string) {
	if h == nil || len(avail) == 0 {
		return
	}
	list := mapKeysSlice(avail)
	if len(list) == 0 {
		return
	}
	h.modelsMu.Lock()
	h.liveModels = list
	if len(labels) > 0 {
		if h.liveModelNames == nil {
			h.liveModelNames = make(map[string]string, len(labels))
		}
		for id, label := range labels {
			if id != "" && label != "" {
				h.liveModelNames[id] = label
			}
		}
	}
	h.modelsMu.Unlock()
}
func (h *ACPHarness) knowsModel(modelID string) bool {
	if h == nil {
		return false
	}
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return false
	}
	h.modelsMu.Lock()
	models := append([]string(nil), h.liveModels...)
	var names map[string]string
	if len(h.liveModelNames) > 0 {
		names = make(map[string]string, len(h.liveModelNames))
		for id, label := range h.liveModelNames {
			names[id] = label
		}
	}
	h.modelsMu.Unlock()
	if len(models) == 0 {
		return false
	}
	return ValidateModelInCatalogWithOptions(h.opts.Kind, modelID, models, ValidateModelOptions{
		DisplayNames:        names,
		ConfigThoughtValues: ThoughtOptionValuesFromDescriptors(h.ModelOptionDescriptors()),
	})
}
func (h *ACPHarness) LiveModels(context.Context) ([]string, bool, error) {
	h.modelsMu.Lock()
	defer h.modelsMu.Unlock()
	if len(h.liveModels) > 0 {
		return append([]string(nil), h.liveModels...), true, nil
	}
	return nil, false, nil
}
func (h *ACPHarness) Models(context.Context) ([]string, error) {
	if live, ok, _ := h.LiveModels(context.Background()); ok {
		return live, nil
	}
	return append([]string(nil), h.opts.DefaultModels...), nil
}
func (h *ACPHarness) ModelDisplayNames(context.Context) map[string]string {
	h.modelsMu.Lock()
	defer h.modelsMu.Unlock()
	if len(h.liveModelNames) == 0 {
		return nil
	}
	out := make(map[string]string, len(h.liveModelNames))
	for k, v := range h.liveModelNames {
		out[k] = v
	}
	return out
}
func (h *ACPHarness) Close() { h.pool.close() }
func (h *ACPHarness) Reload() {
	h.pool.clear()
	h.modelsMu.Lock()
	h.liveModels = nil
	h.liveModelNames = nil
	h.modelsMu.Unlock()
}
func (h *ACPHarness) CleanupSession(ctx context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	for _, p := range h.pool.popMatching(func(p *acpProc) bool { return p.sessionID == sid }) {
		_ = p.closeSession(ctx)
		p.kill()
	}
	return nil
}
func (h *ACPHarness) DetectBinary() (bool, string) {
	if h.opts.EnvPrefix != "" {
		if v := strings.TrimSpace(os.Getenv(h.opts.EnvPrefix + "_BIN")); v != "" {
			if info, err := os.Stat(v); err == nil && !info.IsDir() {
				return true, v
			}
			if p, ok := findBinary(v); ok {
				return true, p
			}
			return false, ""
		}
	}
	for _, bin := range h.opts.Binaries {
		bin = strings.TrimSpace(bin)
		if bin == "" {
			continue
		}
		if filepath.IsAbs(bin) {
			if info, err := os.Stat(bin); err == nil && !info.IsDir() {
				return true, bin
			}
			continue
		}
		if p, ok := findBinary(bin); ok {
			return true, p
		}
	}
	return false, ""
}
func (h *ACPHarness) resolveBinary() (string, error) {
	if h.opts.EnvPrefix != "" {
		if v := strings.TrimSpace(os.Getenv(h.opts.EnvPrefix + "_BIN")); v != "" {
			if info, err := os.Stat(v); err == nil && !info.IsDir() {
				return v, nil
			}
			if p, ok := findBinary(v); ok {
				return p, nil
			}
			return v, nil
		}
	}
	for _, bin := range h.opts.Binaries {
		bin = strings.TrimSpace(bin)
		if bin == "" {
			continue
		}
		if filepath.IsAbs(bin) {
			if info, err := os.Stat(bin); err == nil && !info.IsDir() {
				return bin, nil
			}
			continue
		}
		if p, ok := findBinary(bin); ok {
			return p, nil
		}
	}
	if len(h.opts.Binaries) > 0 {
		return h.opts.Binaries[0], nil
	}
	return "", fmt.Errorf("no binary configured for harness %q", h.opts.Kind)
}
func (h *ACPHarness) withHarnessEnv(opts RunOptions) RunOptions {
	if len(h.opts.Env) == 0 {
		return opts
	}
	merged := make(map[string]string, len(h.opts.Env)+len(opts.Bot.Env))
	for k, v := range h.opts.Env {
		merged[k] = v
	}
	for k, v := range opts.Bot.Env {
		merged[k] = v
	}
	opts.Bot.Env = merged
	return opts
}
func (h *ACPHarness) hostAuthFingerprint(bin string, opts RunOptions) string {
	if strings.TrimSpace(h.opts.ConfigDirFlag) == "" {
		return ""
	}
	if h.opts.Kind == "qoder" {
		return qoderHostAuthFingerprint(bin, opts)
	}
	return customACPHostAuthFingerprint(h.opts.ConfigDir)
}
func (h *ACPHarness) getOrStartProc(ctx context.Context, opts RunOptions) (*acpProc, func(), poolAcquireInfo, error) {
	opts = h.withHarnessEnv(opts)
	bot, wantAuto := opts.Bot, EffectivePermissionMode(opts) == config.PermissionModeAuto
	bin, _ := h.resolveBinary()
	envFP := computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)
	hostAuthFP := h.hostAuthFingerprint(bin, opts)
	return h.pool.acquireObserved(bot.ID, func(p *acpProc) (bool, string, string) {
		if bin != "" && p.binary != bin {
			return false, "binary_changed", ""
		}
		if p.workspace != bot.Workspace {
			return false, "workspace_changed", ""
		}
		if p.hostAuthFP != hostAuthFP {
			return false, "host_auth_changed", ""
		}
		if opts.SessionID == "" || p.sessionID != opts.SessionID {
			return false, "session_changed", ""
		}
		if !p.coversReadOnlyPaths(opts.ReadOnlyPaths) {
			return false, "read_only_paths_changed", ""
		}
		if p.envFP.Digest != envFP.Digest {
			diff := diffPoolEnvFingerprint(p.envFP, envFP)
			if !isMCPOnlyPoolEnvDiff(diff) {
				return false, "pool_env_digest_changed", strings.Join(diff, ",")
			}
		}
		if p.bypassSession != wantAuto {
			return false, "permission_mode_changed", ""
		}
		if !wantAuto && isACPBypassMode(p.appliedMode) {
			return false, "permission_mode_changed", ""
		}
		return true, "", ""
	},
		func() (*acpProc, error) { return h.startProc(ctx, opts) },
	)
}
func (h *ACPHarness) startProc(ctx context.Context, opts RunOptions) (*acpProc, error) {
	opts = h.withHarnessEnv(opts)
	bot := opts.Bot
	bin, err := h.resolveBinary()
	if err != nil {
		return nil, err
	}
	var iso isolatedDirHandle
	args := append([]string(nil), h.opts.Args...)
	if flag := strings.TrimSpace(h.opts.ConfigDirFlag); flag != "" {
		if h.opts.Kind == "qoder" {
			if iso, err = prepareQoderConfigDirForBinary(h.opts.StateDir, bin, opts); err != nil {
				return nil, err
			}
		} else {
			if iso, err = prepareCustomACPConfigDir(h.opts.Kind, h.opts.StateDir, h.opts.ConfigDir, opts); err != nil {
				return nil, err
			}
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
	roDirs := normalizedReadOnlyPaths(opts.ReadOnlyPaths)
	var readOnlySet map[string]struct{}
	if len(roDirs) > 0 {
		readOnlySet = make(map[string]struct{}, len(roDirs))
		for _, dir := range roDirs {
			readOnlySet[dir] = struct{}{}
		}
	}
	ap := &acpProc{acpClient: newACPClient(lp, bot.Workspace, "acp", nil), binary: bin, hostAuthFP: h.hostAuthFingerprint(bin, opts), readOnlyPaths: readOnlySet, tempDir: iso.tempDir}
	ap.onModelsUpdate = h.recordSessionModels
	if ap.envFP = computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP); EffectivePermissionMode(opts) == config.PermissionModeAuto {
		ap.bypassSession = true
	}
	if err := ap.initialize(ctx); err != nil {
		ap.kill()
		return nil, err
	}
	info, err := ap.openSession(ctx, bot.Workspace, opts, true, "acp", func(msg rpcMessage) { h.captureUpdateCommands(bot.ID, msg) })
	if err != nil {
		ap.kill()
		ap.waitDone(200 * time.Millisecond)
		stderr := ap.stderrDetail()
		return nil, enrichACPOpenSessionError(h.opts.Kind+" acp", bot.ID, err, stderr, "", opts.RedactSecrets)
	}
	if len(ap.availableModels) == 0 && ap.modelConfigID == "" {
		if degradedErr := checkACPEmptyCatalogDegraded(h.opts.Kind+" acp", bot.ID, strings.TrimSpace(bot.Model), true, ap.stderrDetail(), "", opts.RedactSecrets); degradedErr != nil {
			ap.kill()
			ap.waitDone(200 * time.Millisecond)
			return nil, degradedErr
		}
	}
	if len(h.commands.get(bot.ID)) == 0 && len(ap.agentCaps.InitAvailableCommands) > 0 {
		h.commands.set(bot.ID, ap.agentCaps.InitAvailableCommands)
	}
	ap.onOptionDescriptors = h.setOptionDescriptors
	h.setOptionDescriptors(ap.optionDescriptors)
	ap.needsInstructions = !info.Resumed
	return ap, nil
}
func (p *acpProc) setAgentBestEffort(ctx context.Context, agent string) error {
	if agent = strings.TrimSpace(agent); agent == "" || p.agentConfigID == "" || strings.EqualFold(p.appliedAgent, agent) {
		return nil
	}
	if err := p.setConfigOption(ctx, p.agentConfigID, agent); err != nil {
		if ctx.Err() != nil || !p.alive() {
			return err
		}
		if !isACPMethodUnsupported(err) {
			return fmt.Errorf("switch agent to %q failed: %w", agent, err)
		}
		log.Printf("[%s] session/set_config_option(%s=%q) unsupported (%v); keeping server default", p.logPrefix, p.agentConfigID, agent, err)
		return nil
	}
	p.appliedAgent = agent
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
func (h *ACPHarness) dropProc(botID string, p *acpProc) { h.pool.drop(botID, p) }
func (h *ACPHarness) captureUpdateCommands(botID string, msg rpcMessage) {
	h.commands.captureNotification(botID, msg)
}
func (h *ACPHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	opts = prependFirstTurnSystemPrompt(opts)
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot := opts.Bot
	var p *acpProc
	var release func()
	var acqInfo poolAcquireInfo
	var err error
	var unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	if unpooled {
		if p, release, acqInfo, err = h.pool.acquireUnpooledObserved(func() (*acpProc, error) { return h.startProc(ctx, opts) }); err != nil {
			return nil, err
		}
		defer release()
	} else {
		if p, release, acqInfo, err = h.getOrStartProc(ctx, opts); err != nil {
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
	if acqInfo.Reused {
		curEnvFP := computePoolEnvFingerprint(h.withHarnessEnv(opts), poolDigestBase|poolDigestIncludeMCP)
		if p.envFP.Digest != curEnvFP.Digest {
			if len(opts.MCPCommand) > 0 && !opts.isTextOnly() {
				if _, err := p.openSession(ctx, bot.Workspace, opts, true, "acp", func(msg rpcMessage) { h.captureUpdateCommands(bot.ID, msg) }); err != nil {
					dropProc()
					p.waitDone(200 * time.Millisecond)
					stderr := p.stderrDetail()
					if ctx.Err() != nil {
						return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
					}
					return nil, fmt.Errorf("%s refresh session mcp for bot %q: %w", h.opts.Kind, bot.ID, enrichACPOpenSessionError(h.opts.Kind+" acp", bot.ID, err, stderr, "", opts.RedactSecrets))
				}
			}
			p.envFP = curEnvFP
		}
	}
	mode := EffectivePermissionMode(opts)
	p.setTurn(ctx, opts)
	defer p.clearTurn()
	cfgStart := time.Now()
	if targetMode := pickACPMode(p.availableModes, mode); mode != config.PermissionModeAuto {
		if targetMode == "" {
			if isACPBypassMode(p.appliedMode) {
				dropProc()
				return nil, fmt.Errorf("%s does not support permission mode %q", h.opts.Kind, mode)
			}
		} else if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			p.waitDone(200 * time.Millisecond)
			enriched := enrichACPControlError(h.opts.Kind+" acp", "setMode", bot.ID, err, p.stderrDetail(), "", opts.RedactSecrets)
			return nil, fmt.Errorf("%s set mode %q: %w", h.opts.Kind, targetMode, enriched)
		}
	} else if targetMode != "" {
		if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			p.waitDone(200 * time.Millisecond)
			enriched := enrichACPControlError(h.opts.Kind+" acp", "setMode", bot.ID, err, p.stderrDetail(), "", opts.RedactSecrets)
			return nil, fmt.Errorf("%s set mode %q: %w", h.opts.Kind, targetMode, enriched)
		}
	}
	if err := p.setModel(ctx, bot.Model); err != nil {
		catalogEmpty := len(p.availableModels) == 0
		dropProc()
		p.waitDone(200 * time.Millisecond)
		modelID := strings.TrimSpace(bot.Model)
		enriched := enrichACPSetModelError(h.opts.Kind+" acp", bot.ID, modelID, err, catalogEmpty, h.knowsModel(modelID), p.stderrDetail(), "", opts.RedactSecrets)
		var catErr *acpTransientCatalogError
		if errors.As(enriched, &catErr) {
			return nil, enriched
		}
		return nil, fmt.Errorf("%s set model %q: %w", h.opts.Kind, modelID, enriched)
	}
	if err := p.setAgentBestEffort(ctx, bot.Agent); err != nil {
		dropProc()
		return nil, fmt.Errorf("%s set agent %q: %w", h.opts.Kind, strings.TrimSpace(bot.Agent), err)
	}
	if err := p.setModelOptionsBestEffort(ctx, bot.ModelOptions); err != nil {
		dropProc()
		return nil, fmt.Errorf("%s set model options: %w", h.opts.Kind, err)
	}
	cfgMs := time.Since(cfgStart).Milliseconds()
	applyACPTiming := func(r *TurnResult, acc *acpTurnAccumulator) {
		applyPoolAcquireInfo(r, opts.SessionID, acqInfo)
		tm := ensureTurnTiming(r)
		if !acqInfo.Reused {
			tm.HandshakeMs = p.lastHandshakeMs
			tm.SessionOpenMs = p.lastSessionOpenMs + cfgMs
		} else if cfgMs > 0 {
			tm.SessionOpenMs = cfgMs
		}
		if acc != nil {
			acc.timing.applyTo(ctx, r)
		}
	}
	promptOpts := opts
	if p.needsInstructions {
		if !strings.Contains(promptOpts.Prompt, "[Pebble Platform Instructions]\n") {
			if inst := resolveACPInstructions(opts); inst != "" {
				promptOpts.Prompt = prependPlatformInstructions(promptOpts.Prompt, inst)
			}
		}
		p.needsInstructions = false
	}
	acc, steerCh := &acpTurnAccumulator{opts: opts, onCommands: func(cmds []SlashCommand) { h.commands.set(bot.ID, cmds) }, onModeChange: p.applyModeUpdate, onConfigOptions: p.applyConfigOptions, onSessionInfo: p.applySessionInfo, timing: newTurnTimingTracker(started)}, opts.SteerCh
	zzSet(opts.isTextOnly() || IsCompactCommand(opts.Prompt), &steerCh, nil)
	caps := h.MediaCapabilities()
	promptOut, err := p.runPromptWithSteer(ctx, acpPromptBlocksWithAgentCaps(promptOpts, caps, p.agentCaps), acc, steerCh, caps)
	if err != nil {
		partial := acc.partialResult(bot.ID, p.sessionID)
		applyACPTiming(partial, acc)
		if ctx.Err() != nil {
			reason := "interrupted"
			zzSet(errors.Is(ctx.Err(), context.DeadlineExceeded), &reason, "timeout")
			logACPPromptDiagnostic(p.logPrefix, reason, bot.ID, p.sessionID, started, acc, p.stderrDetail(), "")
		}
		if !(ctx.Err() != nil && promptOut.StopReason == "cancelled" && p.alive()) {
			dropProc()
		}
		if ctx.Err() != nil {
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return partial, fmt.Errorf("%s failed for bot %q: %w", h.opts.Kind, bot.ID, err)
	}
	if promptOut.StopReason == acpStopReasonSilentSettle {
		logACPPromptDiagnostic(p.logPrefix, acpStopReasonSilentSettle, bot.ID, p.sessionID, started, acc, p.stderrDetail(), "")
		dropProc()
	}
	text := acc.text()
	if promptOut.StopReason == "cancelled" {
		partial := acc.partialResult(bot.ID, p.sessionID)
		applyACPTiming(partial, acc)
		return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	if promptOut.StopReason == "refusal" && text == "" {
		partial := acc.partialResult(bot.ID, p.sessionID)
		applyACPTiming(partial, acc)
		return partial, fmt.Errorf("%s refused the prompt for bot %q", h.opts.Kind, bot.ID)
	}
	resolvedModel := strings.TrimSpace(p.appliedModel)
	zzSet(resolvedModel == "", &resolvedModel, strings.TrimSpace(bot.Model))
	prov, mod := splitProviderModel(resolvedModel)
	usage := acc.usage.toUsageForModel(promptOut, len(acc.tools) > 0, prov, mod)
	res := finish(&TurnResult{BotID: bot.ID, SessionID: p.sessionID, Provider: prov, Model: mod}, text, usage, started)
	res.Tools = acc.tools
	applyACPTiming(res, acc)
	return res, nil
}

var _ Harness = (*ACPHarness)(nil)
var _ SteerCapable = (*ACPHarness)(nil)
var _ SessionCleaner = (*ACPHarness)(nil)
