package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type codexModelCatalog struct {
	ids          []string
	displayNames map[string]string
}

var (
	codexFallbackModels       = []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-sol", "gpt-5.4", "o3"}
	codexFallbackDisplayNames = map[string]string{
		"gpt-6.3-astra": "GPT-6.3 Astra",
		"gpt-6.2-sol":   "GPT-6.2 Sol",
		"gpt-6.1-sol":   "GPT-6.1 Sol",
		"gpt-5.4":       "GPT-5.4",
		"o3":            "o3",
	}
)

type CodexHarness struct {
	binary, stateDir          string
	pool                      procPool[*codexAppProc]
	probeMu                   sync.Mutex
	appServerSupported        map[string]bool
	appServerSupportedMeta    map[string]binaryProbeMeta
	modelsCache               ttlCache[codexModelCatalog]
	probeTimeout, initTimeout, steerTimeout time.Duration
}

const defaultCodexSteerTimeout = 2500 * time.Millisecond

func (h *CodexHarness) effectiveSteerTimeout() time.Duration {
	if h != nil && h.steerTimeout > 0 {
		return h.steerTimeout
	}
	return defaultCodexSteerTimeout
}

func NewCodexHarness() *CodexHarness { return NewCodexHarnessWithStateDir("") }
func NewCodexHarnessWithStateDir(stateDir string) *CodexHarness {
	return &CodexHarness{binary: envOr("CODEX_BIN", "codex"), stateDir: strings.TrimSpace(stateDir), appServerSupported: make(map[string]bool), modelsCache: ttlCache[codexModelCatalog]{ttl: 5 * time.Minute}}
}
func (h *CodexHarness) resolveBinary() (string, bool) {
	return resolveBinaryFor("CODEX_BIN", "codex", h.binary)
}
func (h *CodexHarness) effectiveBinary() string {
	if bin, ok := h.resolveBinary(); ok {
		return bin
	}
	if strings.TrimSpace(h.binary) != "" {
		return h.binary
	}
	return envOr("CODEX_BIN", "codex")
}
func (h *CodexHarness) Kind() string  { return "codex" }
func (h *CodexHarness) Label() string { return "Codex" }
func codexHasSessionInHome(home, sid string) bool {
	sessRoot := filepath.Join(home, "sessions")
	info, err := os.Stat(sessRoot)
	if err != nil || !info.IsDir() {
		return true
	}
	const maxEntries = 2000
	seen := 0
	found := false
	capped := false
	hasAnyJSONL := false
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if found || capped || depth > 4 {
			return
		}
		entries, rerr := os.ReadDir(dir)
		if rerr != nil {
			return
		}
		for _, ent := range entries {
			seen++
			if seen > maxEntries {
				capped = true
				return
			}
			name := ent.Name()
			if ent.IsDir() {
				walk(filepath.Join(dir, name), depth+1)
				if found || capped {
					return
				}
				continue
			}
			if strings.HasSuffix(name, ".jsonl") {
				hasAnyJSONL = true
				if strings.Contains(name, sid) {
					found = true
					return
				}
			}
		}
	}
	walk(sessRoot, 0)
	if found || capped {
		return true
	}
	if !hasAnyJSONL {
		// If sessions/ is empty but a SQLite store exists in CODEX_HOME, avoid false clears.
		for _, dbName := range []string{"state.sqlite", "codex.db", "threads.db"} {
			if st, serr := os.Stat(filepath.Join(home, dbName)); serr == nil && !st.IsDir() {
				return true
			}
		}
	}
	return false
}
func (h *CodexHarness) HasRuntimeSession(bot config.BotConfig, sessionID string) bool {
	if h == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if !isSafeSessionFileID(sid) {
		return false
	}
	if h.pool.has(bot.ID, func(p *codexAppProc) bool { return p.threadID == sid }) {
		return true
	}
	home := lookupConfigDirOverride([]string{"CODEX_HOME"}, RunOptions{Bot: bot})
	if home == "" && strings.TrimSpace(h.stateDir) != "" {
		home = effectiveHarnessStateDir(h.stateDir, "codex")
	}
	if home == "" {
		home = codexConfigDir()
	}
	if home == "" {
		return true
	}
	return codexHasSessionInHome(home, sid)
}
func (h *CodexHarness) HasRuntimeSessionWithOpts(opts RunOptions) bool {
	if h == nil {
		return false
	}
	sid := strings.TrimSpace(opts.SessionID)
	if !isSafeSessionFileID(sid) {
		return false
	}
	if h.pool.has(opts.Bot.ID, func(p *codexAppProc) bool { return p.threadID == sid }) {
		return true
	}
	if opts.isComputerUseRole() && !opts.Ephemeral {
		if taskID := taskIDFromOpts(opts); taskID != "" {
			if cuDir := computerUseTaskIsolatedDir("codex", h.stateDir, taskID); cuDir != "" {
				if info, err := os.Stat(cuDir); err != nil || !info.IsDir() {
					return false
				}
				return codexHasSessionInHome(cuDir, sid)
			}
		}
	}
	return h.HasRuntimeSession(opts.Bot, sid)
}
func (h *CodexHarness) PermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true, SupportsNativeSandbox: true}
}
func (h *CodexHarness) SupportsCompact() bool { return true }
func (h *CodexHarness) HandlesNativeAutoCompact(opts RunOptions) bool {
	return EffectiveAutoCompactThresholdTokens(opts) > 0
}
func codexAutoCompactConfigArgs(opts RunOptions) []string {
	if opts.isTextOnly() {
		return nil
	}
	limit := EffectiveAutoCompactThresholdTokens(opts)
	if limit <= 0 {
		return nil
	}
	return []string{"-c", "model_auto_compact_token_limit=" + strconv.Itoa(limit)}
}
func (h *CodexHarness) SupportsSteer() bool { return true }
func (h *CodexHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{ImageDelivery: ImageDeliveryLocalPath, MaxInlineImageBytes: 8 << 20, MaxImageDimension: 2048, MaxImagesPerTurn: 20}
}
var codexAllowedEffort = map[string]bool{"minimal": true, "low": true, "medium": true, "high": true, "xhigh": true}

func resolveCodexModelOptions(bot config.BotConfig) (string, string, bool) {
	return resolveCodexModelOptionsWithCatalog(bot, codexModelCatalog{})
}

func (h *CodexHarness) resolveModelOptions(bot config.BotConfig) (string, string, bool) {
	var cat codexModelCatalog
	if h != nil {
		if cached, ok := h.modelsCache.peek(); ok {
			cat = cached
		}
	}
	return resolveCodexModelOptionsWithCatalog(bot, cat)
}

func resolveCodexModelOptionsWithCatalog(bot config.BotConfig, cat codexModelCatalog) (string, string, bool) {
	raw := normalizeCodexModel(bot.Model)
	var revNames map[string]string
	if len(cat.displayNames) > 0 {
		revNames = make(map[string]string, len(cat.displayNames))
		for id, label := range cat.displayNames {
			if label = strings.TrimSpace(label); label != "" {
				revNames[strings.ToLower(label)] = id
			}
		}
	}
	var baseModel, suffixEffort string
	if len(cat.ids) > 0 && raw != "" {
		direct := ResolveModel(raw, ResolveModelOptions{
			Available:          cat.ids,
			DisplayNames:       revNames,
			AllowProviderStrip: true,
			Fallback:           ModelFallbackPassThrough,
			LogPrefix:          "codex",
		})
		if direct.Matched {
			baseModel = direct.ModelID
		}
	}
	if baseModel == "" {
		splitBase, splitEffort := splitModelThoughtSuffix(raw, "-:", codexAllowedEffort)
		suffixEffort = splitEffort
		if len(cat.ids) > 0 && splitBase != "" {
			res := ResolveModel(splitBase, ResolveModelOptions{
				Available:          cat.ids,
				DisplayNames:       revNames,
				AllowProviderStrip: true,
				Fallback:           ModelFallbackPassThrough,
				LogPrefix:          "codex",
			})
			baseModel = res.ModelID
		} else {
			baseModel = splitBase
		}
	}
	effort := strings.ToLower(modelOptionValue(bot.ModelOptions, ModelOptionIDEffort, ModelOptionIDThoughtLevel))
	if effort == "" {
		effort = suffixEffort
	}
	if !codexAllowedEffort[effort] {
		effort = ""
	}
	return baseModel, effort, modelOptionBool(bot.ModelOptions, ModelOptionIDFastMode)
}

func (h *CodexHarness) ModelOptionDescriptors() []ModelOptionDescriptor {
	return []ModelOptionDescriptor{
		{
			ID:    ModelOptionIDEffort,
			Kind:  ModelOptionKindSelect,
			Label: "Thinking level",
			Options: []OptionChoice{
				{Value: "minimal", Label: "Minimal"},
				{Value: "low", Label: "Low"},
				{Value: "medium", Label: "Medium"},
				{Value: "high", Label: "High"},
				{Value: "xhigh", Label: "Extra High"},
			},
		},
		{
			ID:           ModelOptionIDFastMode,
			Kind:         ModelOptionKindBoolean,
			Label:        "Fast mode",
			DefaultValue: "false",
		},
	}
}
func (h *CodexHarness) fetchAppServerModels(ctx context.Context) (codexModelCatalog, bool) {
	bin, ok := h.resolveBinary()
	if !ok {
		return codexModelCatalog{}, false
	}
	timeout := h.effectiveProbeTimeout()
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	mctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	supported, err := h.supportsAppServer(mctx, bin)
	if err != nil || !supported {
		return codexModelCatalog{}, false
	}
	cmd := exec.Command(bin, "app-server", "--stdio")
	cmd.Env = augmentedEnv(nil)
	lp, err := startLineProc(cmd)
	if err != nil {
		return codexModelCatalog{}, false
	}
	ap := &codexAppProc{lineProc: lp, binary: bin}
	defer ap.kill()
	if err := ap.initialize(mctx, timeout); err != nil {
		return codexModelCatalog{}, false
	}
	raw, err := ap.call(mctx, "model/list", map[string]any{}, nil)
	if err != nil {
		return codexModelCatalog{}, false
	}
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			Model       string `json:"model"`
			DisplayName string `json:"displayName"`
			Hidden      bool   `json:"hidden"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &out) != nil || len(out.Data) == 0 {
		return codexModelCatalog{}, false
	}
	ids := make([]string, 0, len(out.Data))
	names := make(map[string]string, len(out.Data))
	seen := make(map[string]struct{}, len(out.Data))
	for _, m := range out.Data {
		if m.Hidden {
			continue
		}
		id := strings.TrimSpace(m.Model)
		if id == "" {
			id = strings.TrimSpace(m.ID)
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
		if dn := strings.TrimSpace(m.DisplayName); dn != "" {
			names[id] = dn
		}
	}
	if len(ids) == 0 {
		return codexModelCatalog{}, false
	}
	return codexModelCatalog{ids: ids, displayNames: names}, true
}
func (h *CodexHarness) LiveModels(ctx context.Context) ([]string, bool, error) {
	if h.modelsCache.ttl <= 0 {
		h.modelsCache.ttl = 5 * time.Minute
	}
	cat := h.modelsCache.get(func() (codexModelCatalog, bool) {
		return h.fetchAppServerModels(ctx)
	})
	if len(cat.ids) > 0 {
		return append([]string(nil), cat.ids...), true, nil
	}
	return nil, false, nil
}
func (h *CodexHarness) Models(ctx context.Context) ([]string, error) {
	if live, ok, _ := h.LiveModels(ctx); ok {
		return live, nil
	}
	return append([]string(nil), codexFallbackModels...), nil
}
func (h *CodexHarness) ModelDisplayNames(context.Context) map[string]string {
	out := make(map[string]string, len(codexFallbackDisplayNames))
	for k, v := range codexFallbackDisplayNames {
		out[k] = v
	}
	if cat, ok := h.modelsCache.peek(); ok {
		for k, v := range cat.displayNames {
			out[k] = v
		}
	}
	return out
}
func (h *CodexHarness) Close() { h.pool.close() }
func (h *CodexHarness) Reload() {
	h.pool.clear()
	h.probeMu.Lock()
	h.appServerSupported = make(map[string]bool)
	h.appServerSupportedMeta = nil
	h.probeMu.Unlock()
	h.modelsCache.invalidate()
}
func (h *CodexHarness) CleanupSession(ctx context.Context, sessionID string) error {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return nil
	}
	procs := h.pool.popMatching(func(p *codexAppProc) bool { return p.threadID == sessionID })
	for _, p := range procs {
		if p.alive() && p.threadID != "" {
			archCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, _ = p.call(archCtx, "thread/archive", map[string]any{"threadId": p.threadID}, nil)
			cancel()
		}
		p.kill()
	}
	return nil
}
func (h *CodexHarness) ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{{Name: "compact", Description: "Compact current session context", Source: "harness"}, {Name: "new", Description: "Start a new session", Source: "harness"}, {Name: "clear", Description: "Clear session history", Source: "harness"}, {Name: "review", Description: "Review current code changes", Source: "harness"}, {Name: "plan", Description: "Enter plan mode", Source: "harness"}, {Name: "model", Description: "View or switch model", Source: "harness"}, {Name: "diff", Description: "View workspace diff", Source: "harness"}, {Name: "mention", Description: "Mention files or directories", Source: "harness"}, {Name: "mcp", Description: "Show MCP server status", Source: "harness"}, {Name: "init", Description: "Initialize project AGENTS.md", Source: "harness"}, {Name: "status", Description: "View current session status", Source: "harness"}, {Name: "help", Description: "Show available commands", Source: "harness"}}
	inheritHost := contextInheritsHostConfig(ctx)
	var local []SlashCommand
	if bot.Workspace != "" {
		local = append(local, scanMarkdownCommands(filepath.Join(bot.Workspace, ".codex", "prompts"), "harness")...)
		local = append(local, scanSkillDirs(filepath.Join(bot.Workspace, ".codex", "skills"))...)
	}
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanMarkdownCommands(filepath.Join(home, ".codex", "prompts"), "harness")...)
			local = append(local, scanSkillDirs(filepath.Join(home, ".codex", "skills"))...)
		}
	}
	local = append(local, scanSharedSkills(bot.Workspace, inheritHost)...)
	return mergeSlashCommands(builtins, local), nil
}
func (h *CodexHarness) ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	inheritHost := contextInheritsHostConfig(ctx)
	var local []AgentInfo
	zzIf(bot.Workspace != "", func() { local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, ".codex", "agents"))...) })
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanAgentsDir(filepath.Join(home, ".codex", "agents"))...)
		}
	}
	return mergeAgents(local), nil
}
func (h *CodexHarness) effectiveProbeTimeout() time.Duration {
	if h.probeTimeout > 0 {
		return h.probeTimeout
	}
	return 3 * time.Second
}
func (h *CodexHarness) effectiveInitTimeout() time.Duration {
	if h.initTimeout > 0 {
		return h.initTimeout
	}
	return 30 * time.Second
}
func (h *CodexHarness) supportsAppServer(ctx context.Context, bin string) (bool, error) {
	now := time.Now()
	h.probeMu.Lock()
	if h.appServerSupported != nil {
		if ok, cached := h.appServerSupported[bin]; cached {
			meta, hasMeta := h.appServerSupportedMeta[bin]
			if !hasMeta || meta.isFresh(bin, now, defaultBinaryCacheTTL) {
				h.probeMu.Unlock()
				return ok, nil
			}
			delete(h.appServerSupported, bin)
			delete(h.appServerSupportedMeta, bin)
		}
	}
	h.probeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	pctx, cancel := context.WithTimeout(ctx, h.effectiveProbeTimeout())
	defer cancel()
	out, err := combinedOutputRetryBusy(pctx, func() *exec.Cmd {
		probeCmd := exec.CommandContext(pctx, bin, "app-server", "--help")
		probeCmd.Env = augmentedEnv(nil)
		configureContextCommand(probeCmd)
		return probeCmd
	})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if pctx.Err() != nil {
		return true, nil
	}
	text := string(out)
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			h.setAppServerSupported(bin, false)
			return false, nil
		}
		return false, err
	}
	supported := strings.Contains(text, "--stdio") || strings.Contains(text, "Usage: codex app-server")
	h.setAppServerSupported(bin, supported)
	return supported, nil
}
func (h *CodexHarness) setAppServerSupported(bin string, supported bool) {
	h.probeMu.Lock()
	zzIf(h.appServerSupported == nil, func() { h.appServerSupported = make(map[string]bool) })
	zzIf(h.appServerSupportedMeta == nil, func() { h.appServerSupportedMeta = make(map[string]binaryProbeMeta) })
	h.appServerSupported[bin] = supported
	h.appServerSupportedMeta[bin] = newBinaryProbeMeta(bin, time.Now())
	h.probeMu.Unlock()
}
func (h *CodexHarness) isAppServerConfirmed(bin string) bool {
	h.probeMu.Lock()
	defer h.probeMu.Unlock()
	return h.appServerSupported[bin]
}
func codexPolicies(mode string) (approvalPolicy, sandboxMode, sandboxPolicyType string) {
	return codexPoliciesWithSandbox(mode, false)
}
func codexPoliciesWithSandbox(mode string, workspaceSandbox bool) (approvalPolicy, sandboxMode, sandboxPolicyType string) {
	switch mode {
	case config.PermissionModeAsk:
		return "on-request", "workspace-write", "workspaceWrite"
	case config.PermissionModePlan:
		return "never", "read-only", "readOnly"
	default:
		if workspaceSandbox {
			return "on-request", "workspace-write", "workspaceWrite"
		}
		return "never", "danger-full-access", "dangerFullAccess"
	}
}
