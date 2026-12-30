package harness

import (
	"bot-hub/internal/config"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var errLegacyStreamJSON = errors.New("agy emitted legacy stream-json instead of acp")

type AgyHarness struct {
	binary, stateDir string
	pool             procPool[*agyProc]
	acpPool          procPool[*agyACPProc]
	modelsMu          sync.Mutex
	modelsFetchMu     sync.Mutex
	models            []string
	modelNames        map[string]string
	modelsMeta        binaryProbeMeta
	optionsMu         sync.Mutex
	optionDescriptors []ModelOptionDescriptor
	acpProbeMu          sync.Mutex
	acpSupported        map[string]bool
	acpSupportedMeta    map[string]binaryProbeMeta
	probeTimeout        time.Duration
	catalogMaxRetries   int
	catalogRetryBackoff func(attempt int) time.Duration
	commands            acpCommandCache
}
type agyProc struct {
	*lineProc
	binary, workspace, model, effort, sessionID, permissionMode, hostAuthFP, rulesDigest string
	envFP                                                       poolEnvFingerprint
	prevInput, prevOutput, prevCacheRead, prevCacheWrite        int
	hasUsageBaseline                                            bool
}
type agyEvent struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	StepUpdate     *struct {
		ConversationID string `json:"conversation_id"`
		StepIndex      int    `json:"step_index"`
		State          string `json:"state"`
		StepType       string `json:"step_type"`
		ToolName       string `json:"tool_name"`
		TextDelta      string `json:"text_delta"`
	} `json:"step_update"`
	Result *struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Model          string `json:"model"`
		Response       string `json:"response"`
		Error          string `json:"error"`
		Usage          *struct {
			InputTokens      int `json:"input_tokens"`
			OutputTokens     int `json:"output_tokens"`
			CacheReadTokens  int `json:"cache_read_tokens"`
			CacheWriteTokens int `json:"cache_write_tokens"`
		} `json:"usage"`
	} `json:"result"`
}

func NewAgyHarness() *AgyHarness { return NewAgyHarnessWithStateDir("") }
func NewAgyHarnessWithStateDir(stateDir string) *AgyHarness {
	return &AgyHarness{binary: envOr("AGY_BIN", "agy"), stateDir: strings.TrimSpace(stateDir), acpSupported: make(map[string]bool)}
}
func (h *AgyHarness) effectiveBinary() string {
	if bin, ok := h.resolveBinary(); ok {
		return bin
	}
	if strings.TrimSpace(h.binary) != "" {
		return h.binary
	}
	return envOr("AGY_BIN", "agy")
}
func (h *AgyHarness) resolveBinary() (string, bool) {
	return resolveBinaryFor("AGY_BIN", "agy", h.binary)
}
func (h *AgyHarness) Kind() string  { return "agy" }
func (h *AgyHarness) Label() string { return "Antigravity CLI" }
func inferAgyProvider(model string) string {
	if p, rest := splitProviderModel(model); p != "" {
		_ = rest
		return strings.ToLower(p)
	}
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "claude"):
		return "anthropic"
	case strings.HasPrefix(m, "gpt-"), strings.HasPrefix(m, "gpt4"), strings.HasPrefix(m, "gpt5"), strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"), strings.HasPrefix(m, "chatgpt"):
		return "openai"
	case strings.HasPrefix(m, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(m, "grok"):
		return "xai"
	case strings.HasPrefix(m, "gemini"), strings.HasPrefix(m, "hydrogen"), strings.HasPrefix(m, "neon"), strings.HasPrefix(m, "carbon"), strings.HasPrefix(m, "argon"):
		return "google"
	default:
		return "google"
	}
}
func (h *AgyHarness) PermissionCapabilities() PermissionCapabilities {
	return acpPermissionCapabilities()
}
func (h *AgyHarness) ModelOptionDescriptors() []ModelOptionDescriptor {
	h.optionsMu.Lock()
	defer h.optionsMu.Unlock()
	if len(h.optionDescriptors) == 0 {
		return nil
	}
	return append([]ModelOptionDescriptor(nil), h.optionDescriptors...)
}
func (h *AgyHarness) setOptionDescriptors(descs []ModelOptionDescriptor) {
	if len(descs) == 0 {
		return
	}
	h.optionsMu.Lock()
	h.optionDescriptors = append([]ModelOptionDescriptor(nil), descs...)
	h.optionsMu.Unlock()
}
func (h *AgyHarness) SupportsCompact() bool { return true }
func (h *AgyHarness) SupportsSteer() bool {
	if h == nil {
		return false
	}
	bin := h.effectiveBinary()
	h.acpProbeMu.Lock()
	supported, cached := h.acpSupported[bin]
	h.acpProbeMu.Unlock()
	if cached && !supported {
		return false
	}
	return true
}
func (h *AgyHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{ImageDelivery: ImageDeliveryInlineBase64, MaxInlineImageBytes: 4 << 20, MaxImageDimension: 2048, MaxImagesPerTurn: 20}
}
func (h *AgyHarness) HasRuntimeSession(bot config.BotConfig, sessionID string) bool {
	if h == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if !isSafeSessionFileID(sid) {
		return false
	}
	if h.acpPool.has(bot.ID, func(p *agyACPProc) bool { return p.sessionID == sid }) {
		return true
	}
	bin := h.effectiveBinary()
	h.acpProbeMu.Lock()
	supported, cached := h.acpSupported[bin]
	h.acpProbeMu.Unlock()
	if cached && !supported {
		return true
	}
	if override := lookupConfigDirOverride([]string{"PEBBLE_AGY_GEMINI_DIR", "AGY_GEMINI_DIR"}, RunOptions{Bot: bot}); override != "" {
		return agySessionFilesExist(filepath.Join(override, agyAppDataDir), sid) || agySessionFilesExist(filepath.Join(override, "antigravity"), sid)
	}
	geminiDir := effectiveHarnessStateDir(h.stateDir, "agy")
	if appDir := filepath.Join(geminiDir, agyAppDataDir); agySessionFilesExist(appDir, sid) {
		return true
	}
	if home := hostUserHomeDir(); home != "" && findLegacyAgySessionDir(filepath.Join(home, ".gemini"), geminiDir, sid) != "" {
		return true
	}
	return false
}
func (h *AgyHarness) HasRuntimeSessionWithOpts(opts RunOptions) bool {
	if h == nil {
		return false
	}
	sid := strings.TrimSpace(opts.SessionID)
	if !isSafeSessionFileID(sid) {
		return false
	}
	if h.acpPool.has(opts.Bot.ID, func(p *agyACPProc) bool { return p.sessionID == sid }) {
		return true
	}
	bin := h.effectiveBinary()
	h.acpProbeMu.Lock()
	supported, cached := h.acpSupported[bin]
	h.acpProbeMu.Unlock()
	if cached && !supported {
		return true
	}
	if opts.isComputerUseRole() && !opts.Ephemeral {
		if taskID := taskIDFromOpts(opts); taskID != "" {
			if cuDir := computerUseTaskIsolatedDir("agy", h.stateDir, taskID); cuDir != "" {
				return agySessionFilesExist(filepath.Join(cuDir, agyAppDataDir), sid)
			}
		}
	}
	return h.HasRuntimeSession(opts.Bot, sid)
}
func (h *AgyHarness) ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{{Name: "compact", Description: "Compact current session context", Source: "harness"}, {Name: "plan", Description: "Switch to plan mode", Source: "harness"}, {Name: "clear", Description: "Clear session context", Source: "harness"}, {Name: "goal", Description: "Start long-running goal execution", Source: "harness"}, {Name: "schedule", Description: "Create scheduled task or timer", Source: "harness"}, {Name: "browser", Description: "Run browser interaction task", Source: "harness"}, {Name: "grill-me", Description: "Align on plan via Q&A interview", Source: "harness"}, {Name: "teamwork", Description: "Start multi-agent collaboration", Source: "harness"}, {Name: "learn", Description: "Save lessons to configuration", Source: "harness"}, {Name: "boost", Description: "Enable deep thinking and verification", Source: "harness"}, {Name: "plugin", Description: "Manage or create plugins", Source: "harness"}, {Name: "automation", Description: "Configure background automation", Source: "harness"}, {Name: "usage", Description: "Show session context usage and account quota", Source: "harness"}, {Name: "help", Description: "Show available commands", Source: "harness"}}
	inheritHost := contextInheritsHostConfig(ctx)
	cached := h.commands.get(bot.ID)
	var local []SlashCommand
	if bot.Workspace != "" {
		local = append(local, scanMarkdownCommands(filepath.Join(bot.Workspace, ".agents", "workflows"), "workflow")...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if inheritHost {
			local = append(local, scanSkillDirs(filepath.Join(home, ".gemini", "config", "skills"))...)
		}
		local = append(local, scanSkillDirs(filepath.Join(home, ".gemini", "antigravity", "builtin", "skills"))...)
	}
	if stateDir := effectiveHarnessStateDir(h.stateDir, "agy"); stateDir != "" {
		if inheritHost {
			local = append(local, scanSkillDirs(filepath.Join(stateDir, "config", "skills"))...)
		}
		local = append(local, scanSkillDirs(filepath.Join(stateDir, agyAppDataDir, "builtin", "skills"))...)
	}
	local = append(local, scanSharedSkills(bot.Workspace, inheritHost)...)
	return mergeSlashCommands(cached, builtins, local), nil
}
func (h *AgyHarness) ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	inheritHost := contextInheritsHostConfig(ctx)
	var local []AgentInfo
	zzIf(bot.Workspace != "", func() { local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, ".agents", "agents"))...) })
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanAgentsDir(filepath.Join(home, ".gemini", "config", "agents"))...)
		}
		if stateDir := effectiveHarnessStateDir(h.stateDir, "agy"); stateDir != "" {
			local = append(local, scanAgentsDir(filepath.Join(stateDir, "config", "agents"))...)
		}
	}
	return mergeAgents(local), nil
}
func (h *AgyHarness) Models(ctx context.Context) ([]string, error) {
	bin, ok := h.resolveBinary()
	now := time.Now()
	h.modelsMu.Lock()
	if len(h.models) > 0 && (h.modelsMeta.probedAt.IsZero() || h.modelsMeta.isFresh(bin, now, defaultBinaryCacheTTL)) {
		cached := append([]string(nil), h.models...)
		h.modelsMu.Unlock()
		return cached, nil
	}
	h.modelsMu.Unlock()
	h.modelsFetchMu.Lock()
	defer h.modelsFetchMu.Unlock()
	now = time.Now()
	h.modelsMu.Lock()
	if len(h.models) > 0 && (h.modelsMeta.probedAt.IsZero() || h.modelsMeta.isFresh(bin, now, defaultBinaryCacheTTL)) {
		cached := append([]string(nil), h.models...)
		h.modelsMu.Unlock()
		return cached, nil
	}
	h.modelsMu.Unlock()
	if !ok {
		return nil, nil
	}
	fctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(fctx, bin, "models")
	cmd.Env = augmentedEnv(nil)
	configureContextCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, nil
	}
	list, names := parseAgyModelList(string(out))
	h.modelsMu.Lock()
	if len(list) > 0 {
		if h.models = list; len(names) > 0 {
			h.modelNames = names
		} else {
			h.modelNames = nil
		}
		h.modelsMeta = newBinaryProbeMeta(bin, time.Now())
	}
	res := append([]string(nil), h.models...)
	h.modelsMu.Unlock()
	return res, nil
}
func isAgyModelSlug(s string) bool {
	if s == "" || strings.Contains(s, ":") {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
func parseAgyModelList(raw string) ([]string, map[string]string) {
	var list []string
	seen, names := make(map[string]struct{}), make(map[string]string)
	rest := raw
	for {
		nl := strings.IndexByte(rest, '\n')
		var line string
		if nl < 0 {
			line = rest
		} else {
			line = rest[:nl]
		}
		if i := strings.LastIndexByte(line, '\r'); i >= 0 {
			line = line[i+1:]
		}
		trimmed := strings.TrimSpace(stripANSISequences(line))
		if trimmed != "" && !strings.HasPrefix(trimmed, "Fetching ") && !strings.Contains(trimmed, "Fetching available models") {
			sp := 0
			for sp < len(trimmed) && trimmed[sp] != ' ' && trimmed[sp] != '\t' && trimmed[sp] != '\r' && trimmed[sp] != '\v' && trimmed[sp] != '\f' {
				sp++
			}
			slug := trimmed[:sp]
			if slug != "" && isAgyModelSlug(slug) {
				if _, dup := seen[slug]; !dup {
					seen[slug], list = struct{}{}, append(list, slug)
					if label := strings.TrimSpace(trimmed[sp:]); label != "" && label != slug {
						names[slug] = label
					}
				}
			}
		}
		if nl < 0 {
			break
		}
		rest = rest[nl+1:]
	}
	return list, names
}
func (h *AgyHarness) effectiveCatalogMaxRetries() int {
	if h != nil {
		if h.catalogMaxRetries < 0 {
			return 0
		}
		if h.catalogMaxRetries > 0 {
			return h.catalogMaxRetries
		}
	}
	return 2
}
func (h *AgyHarness) effectiveCatalogRetryBackoff(attempt int) time.Duration {
	if h != nil && h.catalogRetryBackoff != nil {
		return h.catalogRetryBackoff(attempt)
	}
	switch attempt {
	case 0:
		return time.Second
	default:
		return 2 * time.Second
	}
}
func (h *AgyHarness) recordSessionModels(avail map[string]bool, labels map[string]string) {
	if h == nil || len(avail) == 0 {
		return
	}
	list := mapKeysSlice(avail)
	if len(list) == 0 {
		return
	}
	bin := h.effectiveBinary()
	h.modelsMu.Lock()
	h.models = list
	if len(labels) > 0 {
		if h.modelNames == nil {
			h.modelNames = make(map[string]string, len(labels))
		}
		for id, label := range labels {
			if id != "" && label != "" {
				h.modelNames[id] = label
			}
		}
	}
	h.modelsMeta = newBinaryProbeMeta(bin, time.Now())
	h.modelsMu.Unlock()
}
func (h *AgyHarness) knowsModel(modelID string) bool {
	if h == nil {
		return false
	}
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return false
	}
	h.modelsMu.Lock()
	models := append([]string(nil), h.models...)
	var revNames map[string]string
	if len(h.modelNames) > 0 {
		revNames = make(map[string]string, len(h.modelNames))
		for id, label := range h.modelNames {
			if label = strings.TrimSpace(label); label != "" {
				revNames[strings.ToLower(label)] = id
			}
		}
	}
	h.modelsMu.Unlock()
	if len(models) == 0 {
		return false
	}
	res := ResolveModel(modelID, ResolveModelOptions{
		Available:          models,
		DisplayNames:       revNames,
		AllowProviderStrip: true,
		ThoughtSeparators:  "-:",
		Fallback:           ModelFallbackPassThrough,
	})
	return res.Matched
}
func (h *AgyHarness) resolveStreamModel(raw string) string {
	raw = strings.TrimSpace(raw)
	if h == nil || raw == "" {
		return raw
	}
	h.modelsMu.Lock()
	models := append([]string(nil), h.models...)
	var revNames map[string]string
	if len(h.modelNames) > 0 {
		revNames = make(map[string]string, len(h.modelNames))
		for id, label := range h.modelNames {
			if label = strings.TrimSpace(label); label != "" {
				revNames[strings.ToLower(label)] = id
			}
		}
	}
	h.modelsMu.Unlock()
	if len(models) == 0 {
		return raw
	}
	res := ResolveModel(raw, ResolveModelOptions{
		Available:          models,
		DisplayNames:       revNames,
		AllowProviderStrip: true,
		ThoughtSeparators:  "-:",
		Fallback:           ModelFallbackSameFamilyOrKeepCurrent,
		LogPrefix:          "agy stream",
	})
	if res.ModelID != "" {
		return res.ModelID
	}
	return raw
}
func (h *AgyHarness) ModelDisplayNames(ctx context.Context) map[string]string {
	h.modelsMu.Lock()
	hasModels := len(h.models) > 0
	h.modelsMu.Unlock()
	zzIf(!hasModels, func() { _, _ = h.Models(ctx) })
	h.modelsMu.Lock()
	defer h.modelsMu.Unlock()
	if len(h.modelNames) == 0 {
		return nil
	}
	out := make(map[string]string, len(h.modelNames))
	for k, v := range h.modelNames {
		out[k] = v
	}
	return out
}
func (h *AgyHarness) Close() {
	h.pool.close()
	h.acpPool.close()
}
func (h *AgyHarness) Reload() {
	h.pool.clear()
	h.acpPool.clear()
	h.modelsMu.Lock()
	h.models, h.modelNames, h.modelsMeta = nil, nil, binaryProbeMeta{}
	h.modelsMu.Unlock()
	h.acpProbeMu.Lock()
	h.acpSupported = make(map[string]bool)
	h.acpSupportedMeta = nil
	h.acpProbeMu.Unlock()
}
func (h *AgyHarness) effectiveProbeTimeout() time.Duration {
	if h.probeTimeout > 0 {
		return h.probeTimeout
	}
	return 3 * time.Second
}
func (h *AgyHarness) supportsACP(ctx context.Context, bin string) (bool, error) {
	now := time.Now()
	h.acpProbeMu.Lock()
	if h.acpSupported != nil {
		if ok, cached := h.acpSupported[bin]; cached {
			meta, hasMeta := h.acpSupportedMeta[bin]
			if !hasMeta || meta.isFresh(bin, now, defaultBinaryCacheTTL) {
				h.acpProbeMu.Unlock()
				return ok, nil
			}
			delete(h.acpSupported, bin)
			delete(h.acpSupportedMeta, bin)
		}
	}
	h.acpProbeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	pctx, cancel := context.WithTimeout(ctx, h.effectiveProbeTimeout())
	defer cancel()
	out, err := combinedOutputRetryBusy(pctx, func() *exec.Cmd {
		probeCmd := exec.CommandContext(pctx, bin, "acp", "--help")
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
			h.setACPSupported(bin, false)
			return false, nil
		}
		return false, err
	}
	supported := strings.Contains(text, "Agent Client Protocol") || strings.Contains(text, "agy acp")
	h.setACPSupported(bin, supported)
	return supported, nil
}
func (h *AgyHarness) setACPSupported(bin string, supported bool) {
	h.acpProbeMu.Lock()
	zzIf(h.acpSupported == nil, func() { h.acpSupported = make(map[string]bool) })
	zzIf(h.acpSupportedMeta == nil, func() { h.acpSupportedMeta = make(map[string]binaryProbeMeta) })
	h.acpSupported[bin] = supported
	h.acpSupportedMeta[bin] = newBinaryProbeMeta(bin, time.Now())
	h.acpProbeMu.Unlock()
}
const agyUserPrefsRuleHeader = "---\ntrigger: always_on\ndescription: \"Shared user preferences and reply style (_shared/USER.md)\"\n---\n\n"

// SyncAgyUserPrefsRule keeps <workspace>/.agents/rules/user-prefs.md in sync with
// the full shared user rules content (or removes it when content is empty).
func SyncAgyUserPrefsRule(workspace, content string) error {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return nil
	}
	rulesDir := filepath.Join(ws, ".agents", "rules")
	userRulePath := filepath.Join(rulesDir, "user-prefs.md")
	trimmed := strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if trimmed == "" {
		if err := os.Remove(userRulePath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return err
	}
	want := agyUserPrefsRuleHeader + trimmed + "\n"
	if cur, err := os.ReadFile(userRulePath); err == nil && string(cur) == want {
		return nil
	}
	return os.WriteFile(userRulePath, []byte(want), 0o644)
}

func agyWorkspaceRulesDigest(opts RunOptions) string {
	if shouldAvoidWorkspaceMutation(opts) || strings.TrimSpace(opts.PlatformInstructionsPath) == "" {
		return ""
	}
	plat := readPlatformInstructions(opts.PlatformInstructionsPath)
	userMD := readPlatformInstructions(filepath.Join(filepath.Dir(opts.PlatformInstructionsPath), config.SharedUserMDFilename))
	sum := sha256.Sum256([]byte(plat + "\x00" + userMD))
	return hex.EncodeToString(sum[:8])
}

func writeAgyRulesFile(agentsDir string, opts RunOptions) error {
	rulesDir := filepath.Join(agentsDir, "rules")
	writeRule := func(filename, header, raw string) error {
		if err := os.MkdirAll(rulesDir, 0o755); err != nil {
			return err
		}
		content, rulePath := header+raw+"\n", filepath.Join(rulesDir, filename)
		if cur, err := os.ReadFile(rulePath); err != nil || string(cur) != content {
			if err := os.WriteFile(rulePath, []byte(content), 0o644); err != nil {
				return err
			}
		}
		return nil
	}
	if raw := readPlatformInstructions(opts.PlatformInstructionsPath); raw != "" {
		const header = "---\ntrigger: always_on\ndescription: \"Pebble workspace, MCP, and session management guide\"\n---\n\n"
		if err := writeRule("pebble.md", header, raw); err != nil {
			return err
		}
		_ = os.Remove(filepath.Join(rulesDir, "bot-hub.md"))
	}
	if opts.PlatformInstructionsPath != "" {
		userMDPath := filepath.Join(filepath.Dir(opts.PlatformInstructionsPath), config.SharedUserMDFilename)
		if err := SyncAgyUserPrefsRule(filepath.Dir(agentsDir), readPlatformInstructions(userMDPath)); err != nil {
			return err
		}
	}
	return nil
}
func writeAgyWorkspaceFiles(workspace string, opts RunOptions) error {
	if shouldAvoidWorkspaceMutation(opts) {
		return nil
	}
	agentsDir := filepath.Join(workspace, ".agents")
	if err := upsertMCPConfigWithTimeout(filepath.Join(agentsDir, "mcp_config.json"), opts, -1); err != nil {
		return err
	}
	return writeAgyRulesFile(agentsDir, opts)
}
func writeAgyACPWorkspaceFiles(workspace string, opts RunOptions) error {
	if shouldAvoidWorkspaceMutation(opts) {
		return nil
	}
	agentsDir := filepath.Join(workspace, ".agents")
	// ACP passes Pebble's MCP server per-session via session/new|resume|load mcpServers.
	// Keeping a duplicate "pebble" entry in .agents/mcp_config.json causes agy acp to
	// disambiguate the collision with a random pebble_<8hex> suffix on every reconnect,
	// invalidating the upstream prompt cache prefix.
	if err := removeMCPConfigServers(filepath.Join(agentsDir, "mcp_config.json"), config.MCPServerName, config.LegacyMCPServerName); err != nil {
		return err
	}
	return writeAgyRulesFile(agentsDir, opts)
}
func injectAgyPlatformInstructions(opts RunOptions) RunOptions {
	if opts.isTextOnly() || !opts.Ephemeral && strings.TrimSpace(opts.SessionID) != "" {
		return opts
	}
	if _, _, isSlash := ParseSlashCommand(opts.Prompt); isSlash {
		return opts
	}
	inst := strings.TrimSpace(opts.SystemPromptAppend)
	zzIf(inst == "" && shouldAvoidWorkspaceMutation(opts) && !opts.isComputerUseRole(), func() { inst = readPlatformInstructions(opts.PlatformInstructionsPath) })
	if inst == "" {
		return opts
	}
	const prefix = "[Pebble Platform Instructions]\n"
	const suffix = "\n[/Pebble Platform Instructions]"
	if strings.TrimSpace(opts.Prompt) == "" {
		opts.Prompt = prefix + inst + suffix
	} else {
		opts.Prompt = prefix + inst + suffix + "\n\n" + opts.Prompt
	}
	return opts
}
func (h *AgyHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	zzIf(opts.isTextOnly(), func() { opts.MCPCommand, opts.MCPEnv = nil, nil })
	opts = injectAgyPlatformInstructions(opts)
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot, bin := opts.Bot, h.effectiveBinary()
	supported, probeErr := h.supportsACP(ctx, bin)
	if probeErr != nil {
		if ctx.Err() != nil {
			return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return nil, probeErr
	}
	if supported {
		if res, fallback, err := h.runACPTurn(ctx, bin, opts, started); !fallback {
			return res, err
		}
	}
	if ctx.Err() != nil {
		return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	return h.runStreamTurn(ctx, bin, opts, started)
}
