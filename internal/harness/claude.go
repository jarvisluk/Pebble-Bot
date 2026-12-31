package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

type ClaudeHarness struct {
	binary               string
	interruptWait        time.Duration
	mu                   sync.Mutex
	pool                 procPool[*claudeProc]
	cmdCache             map[string][]SlashCommand
	probeSessions        map[string]string
	autoCompactFlagCache map[string]bool
}
type claudeProc struct {
	*lineProc
	binary, workspace, model, effort, agent, sessionID, permissionMode string
	appendSystemPromptDigest                                           string
	hasPromptTool, workspaceSandbox, fastMode, windowConverged         bool
	contextWindowTokens                                                int
	envFP                                                              poolEnvFingerprint
	readOnlyPaths                                                      map[string]struct{}
}

func stringDigest(s string) string {
	if s == "" {
		return ""
	}
	h := sha256.New()
	writeHashString(h, s)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	var out [sha256.Size * 2]byte
	hex.Encode(out[:], sum[:])
	return string(out[:])
}

func writeHashString(h interface{ Write([]byte) (int, error) }, s string) {
	if len(s) == 0 {
		return
	}
	var buf [1024]byte
	for len(s) > 0 {
		n := copy(buf[:], s)
		_, _ = h.Write(buf[:n])
		s = s[n:]
	}
}

func lookupEnvSlice(env []string, key string) (string, bool) {
	prefix := key + "="
	val, found := "", false
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			val, found = kv[len(prefix):], true
		}
	}
	return val, found
}

func effectiveClaudeAppendSystemPrompt(opts RunOptions) string {
	if opts.isTextOnly() {
		return ""
	}
	appendPrompt := strings.TrimSpace(opts.SystemPromptAppend)
	if appendPrompt == "" && shouldAvoidWorkspaceMutation(opts) && !opts.isComputerUseRole() {
		appendPrompt = readPlatformInstructions(opts.PlatformInstructionsPath)
	}
	return appendPrompt
}

func readClaudeSettingsEnvKey(path, key string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return "", false
	}
	var doc struct {
		Env map[string]string `json:"env"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Env) == 0 {
		return "", false
	}
	v, ok := doc.Env[key]
	return v, ok
}

func shouldOverrideClaudeToolSearchAuto(opts RunOptions, env []string) bool {
	if v, ok := lookupEnvSlice(env, "ENABLE_TOOL_SEARCH"); ok {
		return strings.EqualFold(strings.TrimSpace(v), "auto")
	}
	val, found := "", false
	if cfgDir := claudeConfigDir(opts.ExtraEnv, opts.Bot.Env); cfgDir != "" {
		if v, ok := readClaudeSettingsEnvKey(filepath.Join(cfgDir, "settings.json"), "ENABLE_TOOL_SEARCH"); ok {
			val, found = v, true
		}
		if v, ok := readClaudeSettingsEnvKey(filepath.Join(cfgDir, "settings.local.json"), "ENABLE_TOOL_SEARCH"); ok {
			val, found = v, true
		}
	}
	if ws := strings.TrimSpace(opts.Bot.Workspace); ws != "" {
		if v, ok := readClaudeSettingsEnvKey(filepath.Join(ws, ".claude", "settings.json"), "ENABLE_TOOL_SEARCH"); ok {
			val, found = v, true
		}
		if v, ok := readClaudeSettingsEnvKey(filepath.Join(ws, ".claude", "settings.local.json"), "ENABLE_TOOL_SEARCH"); ok {
			val, found = v, true
		}
	}
	return found && strings.EqualFold(strings.TrimSpace(val), "auto")
}

func (h *ClaudeHarness) effectiveInterruptWait() time.Duration {
	if h.interruptWait > 0 {
		return h.interruptWait
	}
	return 500 * time.Millisecond
}

type claudeUsage struct {
	InputTokens   int `json:"input_tokens"`
	OutputTokens  int `json:"output_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	CacheWrite    int `json:"cache_creation_input_tokens"`
	CacheCreation *struct {
		Ephemeral5m int `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation,omitempty"`
}

func (u *claudeUsage) cacheWrite1h() int {
	if u == nil || u.CacheCreation == nil || u.CacheCreation.Ephemeral1h <= 0 {
		return 0
	}
	w := u.CacheCreation.Ephemeral1h
	if u.CacheWrite > 0 && w > u.CacheWrite {
		return u.CacheWrite
	}
	return w
}

type claudeEvent struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	SessionID       string          `json:"session_id"`
	Model           string          `json:"model"`
	ParentToolUseID string          `json:"parent_tool_use_id"`
	IsSidechain     bool            `json:"isSidechain"`
	RateLimitInfo   json.RawMessage `json:"rate_limit_info"`
	SlashCommands   []string        `json:"slash_commands"`
	Skills          []string        `json:"skills"`
	RequestID       string          `json:"request_id"`
	Request         *struct {
		Subtype               string         `json:"subtype"`
		ToolName              string         `json:"tool_name"`
		Input                 map[string]any `json:"input"`
		PermissionSuggestions []any          `json:"permission_suggestions"`
		DecisionReason        string         `json:"decision_reason"`
		BlockedPath           string         `json:"blocked_path"`
	} `json:"request"`
	Event *struct {
		Type    string `json:"type"`
		Message *struct {
			ID    string `json:"id"`
			Model string `json:"model"`
		} `json:"message"`
		ContentBlock *struct {
			Type     string `json:"type"`
			ID       string `json:"id"`
			Name     string `json:"name"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"content_block"`
		Delta *struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	} `json:"event"`
	Message *struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Content []struct {
			Type      string         `json:"type"`
			ID        string         `json:"id"`
			ToolUseID string         `json:"tool_use_id"`
			Text      string         `json:"text"`
			Name      string         `json:"name"`
			Input     map[string]any `json:"input"`
		} `json:"content"`
		Usage *claudeUsage `json:"usage"`
	} `json:"message"`
	Result     string         `json:"result"`
	IsError    bool           `json:"is_error"`
	TotalCost  float64        `json:"total_cost_usd"`
	ModelUsage map[string]any `json:"modelUsage"`
	Usage      *claudeUsage   `json:"usage"`
}

type claudeStreamDeltaFast struct {
	Type            string `json:"type"`
	SessionID       string `json:"session_id"`
	ParentToolUseID string `json:"parent_tool_use_id"`
	IsSidechain     bool   `json:"isSidechain"`
	Event           struct {
		Type  string `json:"type"`
		Delta struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	} `json:"event"`
}

var (
	claudeStreamEventToken       = []byte(`"stream_event"`)
	claudeContentBlockDeltaToken = []byte(`"content_block_delta"`)
)

func decodeClaudeStreamDelta(line []byte) (claudeStreamDeltaFast, bool) {
	if !bytes.Contains(line, claudeStreamEventToken) || !bytes.Contains(line, claudeContentBlockDeltaToken) {
		return claudeStreamDeltaFast{}, false
	}
	if fast, handled := decodeClaudeStreamDeltaFast(line); handled {
		if fast.Type != "stream_event" || fast.Event.Type != "content_block_delta" {
			return claudeStreamDeltaFast{}, false
		}
		return fast, true
	}
	var fast claudeStreamDeltaFast
	if json.Unmarshal(line, &fast) != nil {
		return claudeStreamDeltaFast{}, false
	}
	if fast.Type != "stream_event" || fast.Event.Type != "content_block_delta" {
		return claudeStreamDeltaFast{}, false
	}
	return fast, true
}

func NewClaudeHarness() *ClaudeHarness {
	return &ClaudeHarness{binary: envOr("CLAUDE_BIN", "claude"), cmdCache: make(map[string][]SlashCommand)}
}
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
func (h *ClaudeHarness) Kind() string  { return "claude" }
func (h *ClaudeHarness) Label() string { return "Claude Code" }
func (h *ClaudeHarness) PermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true, SupportsNativeSandbox: true}
}
func (h *ClaudeHarness) SupportsCompact() bool { return true }

const claudeMinAutoCompactWindowTokens = 100000

func (h *ClaudeHarness) supportsAutoCompactFlag(bin string) bool {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		return false
	}
	cacheKey := binaryStatCacheKey(bin)
	h.mu.Lock()
	if cached, ok := h.autoCompactFlagCache[cacheKey]; ok {
		h.mu.Unlock()
		return cached
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := combinedOutputRetryBusy(ctx, func() *exec.Cmd {
		probeCmd := exec.CommandContext(ctx, bin, "--help")
		procutil.HideWindowNoConsole(probeCmd)
		return probeCmd
	})
	if err != nil {
		return false
	}
	supported := strings.Contains(string(out), "--autocompact")
	h.mu.Lock()
	if h.autoCompactFlagCache == nil {
		h.autoCompactFlagCache = make(map[string]bool)
	}
	h.autoCompactFlagCache[cacheKey] = supported
	h.mu.Unlock()
	return supported
}
func (h *ClaudeHarness) HandlesNativeAutoCompact(opts RunOptions) bool {
	if opts.ContextWindowTokens < claudeMinAutoCompactWindowTokens || opts.AutoCompactThresholdPct <= 0 {
		return false
	}
	bin, _ := h.resolveBinary()
	return h.supportsAutoCompactFlag(bin)
}
func (h *ClaudeHarness) SupportsSteer() bool { return true }
func (h *ClaudeHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{ImageDelivery: ImageDeliveryInlineBase64, MaxInlineImageBytes: 4 << 20, MaxImageDimension: 1568, MaxImagesPerTurn: 20, NativeDocumentMIMEs: []string{"application/pdf"}, MaxNativeDocumentBytes: 10 << 20}
}

const claudeWorkspaceSandboxSettingsJSON = `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true}}`

func applyClaudeWorkspaceSandboxArgs(args []string, enabled bool) []string {
	if !enabled {
		return args
	}
	out := append([]string(nil), args...)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == "--settings" && i+1 < len(out):
			if merged, ok := mergeClaudeSandboxSettingsValue(out[i+1]); ok {
				out[i+1] = merged
				return out
			}
		case strings.HasPrefix(out[i], "--settings="):
			raw := strings.TrimPrefix(out[i], "--settings=")
			if merged, ok := mergeClaudeSandboxSettingsValue(raw); ok {
				out[i] = "--settings=" + merged
				return out
			}
		}
	}
	return append(out, "--settings", claudeWorkspaceSandboxSettingsJSON)
}
func mergeClaudeSandboxSettingsValue(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return claudeWorkspaceSandboxSettingsJSON, true
	}
	data := []byte(trimmed)
	if !strings.HasPrefix(trimmed, "{") {
		fileBytes, err := os.ReadFile(trimmed)
		if err != nil {
			return "", false
		}
		data = fileBytes
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
		return "", false
	}
	sandbox, _ := doc["sandbox"].(map[string]any)
	if sandbox == nil {
		sandbox = make(map[string]any)
	}
	sandbox["enabled"], sandbox["autoAllowBashIfSandboxed"] = true, true
	doc["sandbox"] = sandbox
	merged, err := json.Marshal(doc)
	if err != nil {
		return "", false
	}
	return string(merged), true
}
func claudeCLIPermMode(mode string) string {
	switch mode {
	case config.PermissionModeAsk:
		return "default"
	case config.PermissionModePlan:
		return "plan"
	default:
		return "bypassPermissions"
	}
}

var (
	claudeAllowedEffort = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}
	claudeStaticModels  = []string{"sonnet", "opus", "haiku", "fable"}
	claudeDisplayNames  = map[string]string{
		"sonnet": "Claude Sonnet",
		"opus":   "Claude Opus",
		"haiku":  "Claude Haiku",
		"fable":  "Claude Fable",
	}
	claudeReverseDisplayNames = map[string]string{
		"claude sonnet": "sonnet",
		"claude opus":   "opus",
		"claude haiku":  "haiku",
		"claude fable":  "fable",
	}
)

func resolveClaudeModelOptions(bot config.BotConfig) (string, string, bool) {
	raw := strings.TrimSpace(bot.Model)
	var baseModel, suffixEffort string
	if raw != "" {
		direct := ResolveModel(raw, ResolveModelOptions{
			Available:          claudeStaticModels,
			DisplayNames:       claudeReverseDisplayNames,
			AllowProviderStrip: true,
			Fallback:           ModelFallbackPassThrough,
		})
		if direct.Matched {
			baseModel = direct.ModelID
		}
	}
	if baseModel == "" {
		splitBase, splitEffort := splitModelThoughtSuffix(raw, "-:", claudeAllowedEffort)
		suffixEffort = splitEffort
		if splitBase != "" {
			res := ResolveModel(splitBase, ResolveModelOptions{
				Available:          claudeStaticModels,
				DisplayNames:       claudeReverseDisplayNames,
				AllowProviderStrip: true,
				Fallback:           ModelFallbackPassThrough,
			})
			baseModel = res.ModelID
		}
	}
	effort := strings.ToLower(modelOptionValue(bot.ModelOptions, ModelOptionIDEffort, ModelOptionIDThoughtLevel))
	if effort == "" {
		effort = suffixEffort
	}
	if !claudeAllowedEffort[effort] {
		effort = ""
	}
	return baseModel, effort, modelOptionBool(bot.ModelOptions, ModelOptionIDFastMode)
}

func (h *ClaudeHarness) ModelOptionDescriptors() []ModelOptionDescriptor {
	return []ModelOptionDescriptor{
		{
			ID:    ModelOptionIDEffort,
			Kind:  ModelOptionKindSelect,
			Label: "Thinking level",
			Options: []OptionChoice{
				{Value: "low", Label: "Low"},
				{Value: "medium", Label: "Medium"},
				{Value: "high", Label: "High"},
				{Value: "xhigh", Label: "Extra High"},
				{Value: "max", Label: "Max"},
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
func (h *ClaudeHarness) LiveModels(context.Context) ([]string, bool, error) {
	// ClaudeHarness.Models() only returns static shorthand aliases (sonnet/opus/haiku/fable),
	// whereas Claude CLI also accepts full model IDs (e.g. claude-sonnet-4-6). Routine
	// preflight defers to runtime-phase model fallback so full IDs are never falsely rejected.
	return nil, false, nil
}
func (h *ClaudeHarness) Models(context.Context) ([]string, error) {
	return append([]string(nil), claudeStaticModels...), nil
}
func (h *ClaudeHarness) ModelDisplayNames(context.Context) map[string]string {
	out := make(map[string]string, len(claudeDisplayNames))
	for k, v := range claudeDisplayNames {
		out[k] = v
	}
	return out
}
func (h *ClaudeHarness) ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{{Name: "compact", Description: "Compact current session context", Source: "harness"}, {Name: "clear", Description: "Clear session history", Source: "harness"}, {Name: "cost", Description: "Show session cost breakdown", Source: "harness"}, {Name: "context", Description: "Inspect current context usage", Source: "harness"}, {Name: "memory", Description: "View or edit memory files", Source: "harness"}, {Name: "review", Description: "Review code changes", Source: "harness"}, {Name: "init", Description: "Initialize project CLAUDE.md", Source: "harness"}, {Name: "plan", Description: "Enter plan mode", Source: "harness"}, {Name: "mcp", Description: "Show MCP server status", Source: "harness"}, {Name: "doctor", Description: "Check runtime environment health", Source: "harness"}, {Name: "help", Description: "Show available commands", Source: "harness"}, {Name: "model", Description: "View or switch model", Source: "harness"}, {Name: "fast", Description: "Toggle fast output mode", Source: "harness"}, {Name: "export", Description: "Export current session", Source: "harness"}, {Name: "permissions", Description: "View permission settings", Source: "harness"}, {Name: "agents", Description: "View or manage subagents", Source: "harness"}, {Name: "skills", Description: "List installed skills", Source: "harness"}, {Name: "hooks", Description: "View hook configuration", Source: "harness"}, {Name: "usage", Description: "View subscription quota and usage", Source: "harness"}, {Name: "rewind", Description: "Rewind session to an earlier point", Source: "harness"}, {Name: "rename", Description: "Rename current session", Source: "harness"}}
	inheritHost := contextInheritsHostConfig(ctx)
	h.mu.Lock()
	cached := append([]SlashCommand(nil), h.cmdCache[bot.ID]...)
	h.mu.Unlock()
	var localCmds, localSkills []SlashCommand
	if bot.Workspace != "" {
		localCmds = append(localCmds, scanMarkdownCommands(filepath.Join(bot.Workspace, ".claude", "commands"), "harness")...)
		localSkills = append(localSkills, scanSkillDirs(filepath.Join(bot.Workspace, ".claude", "skills"))...)
	}
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			localCmds = append(localCmds, scanMarkdownCommands(filepath.Join(home, ".claude", "commands"), "harness")...)
			localSkills = append(localSkills, scanSkillDirs(filepath.Join(home, ".claude", "skills"))...)
		}
	}
	localSkills = append(localSkills, scanSharedSkills(bot.Workspace, inheritHost)...)
	return mergeSlashCommands(cached, builtins, localCmds, localSkills), nil
}
func (h *ClaudeHarness) ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	builtins := []AgentInfo{{Name: "Explore", Description: "Fast read-only codebase exploration"}, {Name: "Plan", Description: "Read-only research and architecture planning"}, {Name: "general-purpose", Description: "General multi-step research and execution agent"}}
	inheritHost := contextInheritsHostConfig(ctx)
	var local []AgentInfo
	if bot.Workspace != "" {
		local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, ".claude", "agents"))...)
	}
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanAgentsDir(filepath.Join(home, ".claude", "agents"))...)
		}
	}
	return mergeAgents(local, builtins), nil
}
func (h *ClaudeHarness) Close()  { h.pool.close() }
func (h *ClaudeHarness) Reload() {
	h.pool.clear()
	h.mu.Lock()
	h.autoCompactFlagCache = nil
	h.mu.Unlock()
}
func (h *ClaudeHarness) resolveBinary() (string, bool) {
	return resolveBinaryFor("CLAUDE_BIN", "claude", h.binary)
}
func (h *ClaudeHarness) effectiveBinary() string {
	if bin, ok := h.resolveBinary(); ok {
		return bin
	}
	if strings.TrimSpace(h.binary) != "" {
		return h.binary
	}
	return envOr("CLAUDE_BIN", "claude")
}
func normalizedReadOnlyPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	seen, out := make(map[string]struct{}, len(paths)), make([]string, 0, len(paths))
	for _, dir := range paths {
		if dir = strings.TrimSpace(dir); dir == "" {
			continue
		}
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir], out = struct{}{}, append(out, dir)
	}
	sort.Strings(out)
	return out
}
func (p *claudeProc) coversReadOnlyPaths(paths []string) bool {
	for _, dir := range paths {
		if dir = strings.TrimSpace(dir); dir == "" {
			continue
		}
		if _, ok := p.readOnlyPaths[dir]; !ok {
			return false
		}
	}
	return true
}
func (h *ClaudeHarness) proc(opts RunOptions) (*claudeProc, func(), poolAcquireInfo, error) {
	bot, bin, mode := opts.Bot, h.effectiveBinary(), EffectivePermissionMode(opts)
	baseModel, effort, fastMode := resolveClaudeModelOptions(bot)
	agent, needPromptTool := strings.TrimSpace(bot.Agent), !opts.isTextOnly()
	appendPromptDigest := stringDigest(effectiveClaudeAppendSystemPrompt(opts))
	envFP := computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	return h.pool.acquireObserved(bot.ID, func(p *claudeProc) (bool, string, string) {
		if p.binary != bin {
			return false, "binary_changed", ""
		}
		if p.workspace != bot.Workspace {
			return false, "workspace_changed", ""
		}
		if p.model != baseModel {
			return false, "model_changed", ""
		}
		if p.effort != effort {
			return false, "effort_changed", ""
		}
		if p.fastMode != fastMode {
			return false, "fast_mode_changed", ""
		}
		if p.agent != agent {
			return false, "agent_changed", ""
		}
		if opts.SessionID == "" || p.sessionID != opts.SessionID {
			return false, "session_changed", ""
		}
		if p.permissionMode != mode {
			return false, "permission_mode_changed", ""
		}
		if needPromptTool && !p.hasPromptTool {
			return false, "prompt_tool_changed", ""
		}
		if p.workspaceSandbox != opts.WorkspaceSandbox {
			return false, "workspace_sandbox_changed", ""
		}
		if !p.coversReadOnlyPaths(opts.ReadOnlyPaths) {
			return false, "read_only_paths_changed", ""
		}
		if p.appendSystemPromptDigest != appendPromptDigest {
			return false, "system_prompt_changed", ""
		}
		if p.envFP.Digest != envFP.Digest {
			ok, diff := isDefaultContextWindowConvergence(p.envFP, envFP, p.contextWindowTokens, opts.ContextWindowTokens, p.windowConverged)
			if !ok {
				return false, "pool_env_digest_changed", strings.Join(diff, ",")
			}
			p.envFP = envFP
			p.contextWindowTokens = opts.ContextWindowTokens
			p.windowConverged = true
		}
		return true, "", ""
	},
		func() (*claudeProc, error) { return h.startProc(bin, opts, false) },
	)
}
func claudeSessionFileExists(cfgDir, workDir, sid string) bool {
	if cfgDir == "" || workDir == "" || sid == "" {
		return false
	}
	checkDir := func(dir string) bool {
		encoded := strings.NewReplacer("/", "-", "\\", "-", ".", "-").Replace(filepath.Clean(dir))
		if encoded == "" {
			return false
		}
		info, err := os.Stat(filepath.Join(cfgDir, "projects", encoded, sid+".jsonl"))
		return err == nil && !info.IsDir()
	}
	if checkDir(workDir) {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(workDir); err == nil && resolved != "" && resolved != filepath.Clean(workDir) {
		return checkDir(resolved)
	}
	return false
}
func (h *ClaudeHarness) HasRuntimeSession(bot config.BotConfig, sessionID string) bool {
	if h == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if !isSafeSessionFileID(sid) {
		return false
	}
	if h.pool.has(bot.ID, func(p *claudeProc) bool { return p.sessionID == sid }) {
		return true
	}
	cfgDir := lookupConfigDirOverride([]string{"CLAUDE_CONFIG_DIR"}, RunOptions{Bot: bot})
	if cfgDir == "" {
		cfgDir = claudeConfigDir()
	}
	if cfgDir == "" || strings.TrimSpace(bot.Workspace) == "" {
		return true
	}
	return claudeSessionFileExists(cfgDir, bot.Workspace, sid)
}
func (h *ClaudeHarness) CleanupSession(_ context.Context, sessionID string) error {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return nil
	}
	for _, p := range h.pool.popMatching(func(p *claudeProc) bool { return p.sessionID == sessionID }) {
		p.kill()
	}
	h.mu.Lock()
	workDir := ""
	if h.probeSessions != nil {
		workDir = h.probeSessions[sessionID]
		delete(h.probeSessions, sessionID)
	}
	h.mu.Unlock()
	if workDir == "" || !strings.Contains(filepath.Base(workDir), "pebble-cache-probe-") {
		return nil
	}
	cfgDir := claudeConfigDir()
	if cfgDir == "" {
		return nil
	}
	encoded := strings.NewReplacer("/", "-", "\\", "-", ".", "-").Replace(filepath.Clean(workDir))
	if encoded == "" {
		return nil
	}
	projDir := filepath.Join(cfgDir, "projects", encoded)
	_ = os.Remove(filepath.Join(projDir, sessionID+".jsonl"))
	_ = os.Remove(projDir)
	return nil
}
func (h *ClaudeHarness) startProc(bin string, opts RunOptions, ephemeral bool) (*claudeProc, error) {
	bot, mode, textOnly, skipWorkspaceWrites := opts.Bot, EffectivePermissionMode(opts), opts.isTextOnly(), shouldAvoidWorkspaceMutation(opts)
	needPromptTool := !textOnly
	if !skipWorkspaceWrites {
		claudeMD := filepath.Join(bot.Workspace, "CLAUDE.md")
		const wantClaudeMD, legacyClaudeMD = "@_shared/" + config.PlatformInstructionsFilename + "\n@AGENTS.md\n", "@_shared/" + config.LegacyPlatformInstructionsFilename + "\n@AGENTS.md\n"
		if cur, err := os.ReadFile(claudeMD); os.IsNotExist(err) || (err == nil && (string(cur) == "@AGENTS.md\n" || string(cur) == legacyClaudeMD)) {
			_ = os.WriteFile(claudeMD, []byte(wantClaudeMD), 0o644)
		}
		_ = config.EnsureClaudeWorkspaceSkill(bot.Workspace)
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
	if !textOnly {
		args = append(args, "--include-partial-messages")
	}
	baseModel, effort, fastMode := resolveClaudeModelOptions(bot)
	if baseModel != "" {
		args = append(args, "--model", baseModel)
	}
	if !textOnly && effort != "" {
		args = append(args, "--effort", effort)
	}
	agent := strings.TrimSpace(bot.Agent)
	if agent != "" && !textOnly {
		args = append(args, "--agent", agent)
	}
	if ephemeral {
		args = append(args, "--no-session-persistence")
	} else if opts.SessionID != "" {
		args = append(args, "--resume", opts.SessionID)
	}
	if args = append(args, "--permission-mode", claudeCLIPermMode(mode)); needPromptTool {
		args = append(args, "--permission-prompt-tool", "stdio")
	}
	appendPrompt := effectiveClaudeAppendSystemPrompt(opts)
	if appendPrompt != "" {
		args = append(args, "--append-system-prompt", appendPrompt)
	}
	claudeSettings := `{"disableAllHooks":true}`
	if !textOnly && fastMode {
		claudeSettings = `{"disableAllHooks":true,"fastMode":true}`
	}
	args = append(args, "--settings", claudeSettings)
	if !textOnly && opts.AutoCompactThresholdPct > 0 && opts.ContextWindowTokens >= claudeMinAutoCompactWindowTokens && h.supportsAutoCompactFlag(bin) {
		args = append(args, "--autocompact", strconv.Itoa(opts.ContextWindowTokens))
	}
	args = applyClaudeWorkspaceSandboxArgs(args, opts.WorkspaceSandbox)
	roDirs := normalizedReadOnlyPaths(opts.ReadOnlyPaths)
	var readOnlySet map[string]struct{}
	if len(roDirs) > 0 {
		readOnlySet = make(map[string]struct{}, len(roDirs))
		for _, dir := range roDirs {
			readOnlySet[dir], args = struct{}{}, append(args, "--add-dir", dir)
		}
	}
	strict := isStrictHarnessIsolation(opts)
	if strict {
		args = append(args, "--setting-sources", "project,local")
	}
	if textOnly {
		args = append(args, "--mcp-config", `{"mcpServers":{}}`, "--strict-mcp-config", "--tools", "", "--disable-slash-commands")
	} else if len(opts.MCPCommand) > 0 {
		mcp, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{config.MCPServerName: map[string]any{"command": opts.MCPCommand[0], "args": opts.MCPCommand[1:], "env": effectiveMCPEnv(opts)}}})
		args = append(args, "--mcp-config", string(mcp))
		if strict {
			args = append(args, "--strict-mcp-config")
		}
	} else if strict {
		args = append(args, "--mcp-config", `{"mcpServers":{}}`, "--strict-mcp-config")
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = bot.Workspace, nil
	for _, kv := range augmentedEnv(nil) {
		if !strings.HasPrefix(kv, "ANTHROPIC_") && !strings.HasPrefix(kv, "CLAUDECODE=") && !strings.HasPrefix(kv, "CLAUDE_CODE_") && !strings.HasPrefix(kv, "CLAUDE_AGENT_SDK_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = procEnv(cmd, opts)
	if !textOnly && ((!ephemeral && opts.SessionID != "") || len(opts.MCPCommand) > 0) {
		if _, ok := lookupEnvSlice(cmd.Env, "MCP_CONNECTION_NONBLOCKING"); !ok {
			cmd.Env = setEnvVar(cmd.Env, "MCP_CONNECTION_NONBLOCKING", "0")
		}
	}
	if !textOnly && len(opts.MCPCommand) > 0 {
		if _, ok := lookupEnvSlice(cmd.Env, "MCP_TOOL_TIMEOUT"); !ok {
			cmd.Env = setEnvVar(cmd.Env, "MCP_TOOL_TIMEOUT", "86400000")
		}
	}
	if shouldOverrideClaudeToolSearchAuto(opts, cmd.Env) {
		cmd.Env = setEnvVar(cmd.Env, "ENABLE_TOOL_SEARCH", "true")
	}
	if !textOnly && opts.AutoCompactThresholdPct > 0 && lookupEnvMaps("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", opts.ExtraEnv, opts.Bot.Env) == "" {
		pct := opts.AutoCompactThresholdPct
		if opts.ContextWindowTokens > 0 {
			raw := opts.ContextWindowTokens * pct / 100
			if eff := EffectiveAutoCompactThresholdTokens(opts); eff > 0 && eff < raw {
				pct = max(1, eff*100/opts.ContextWindowTokens)
			}
		}
		cmd.Env = setEnvVar(cmd.Env, "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", strconv.Itoa(pct))
	}
	lp, err := startLineProc(cmd)
	if err != nil {
		return nil, err
	}
	return &claudeProc{lineProc: lp, binary: bin, workspace: bot.Workspace, model: baseModel, effort: effort, fastMode: fastMode, agent: agent, sessionID: opts.SessionID, permissionMode: mode, appendSystemPromptDigest: stringDigest(appendPrompt), hasPromptTool: needPromptTool, workspaceSandbox: opts.WorkspaceSandbox, contextWindowTokens: opts.ContextWindowTokens, envFP: computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP), readOnlyPaths: readOnlySet}, nil
}
func (h *ClaudeHarness) drop(botID string, p *claudeProc) { h.pool.drop(botID, p) }
func isClaudeSessionResumeError(baseErr error, detail string) bool {
	combined := strings.ToLower(strings.TrimSpace(detail))
	if baseErr != nil {
		if errText := strings.ToLower(strings.TrimSpace(baseErr.Error())); errText != "" {
			if combined == "" {
				combined = errText
			} else if !strings.Contains(combined, errText) {
				combined += "\n" + errText
			}
		}
	}
	if combined == "" {
		return false
	}
	return containsAny(combined,
		"no conversation found",
		"session not found",
		"conversation not found",
		"could not find session",
		"could not find conversation",
		"unknown session",
		"invalid session",
		"invalid conversation",
		"session does not exist",
		"conversation does not exist",
		"session expired",
		"corrupt session",
		"corrupted session",
		"cannot resume",
		"failed to resume",
		"failed to load session",
		"failed to load conversation",
	)
}
func wrapClaudeResumeError(opts RunOptions, reused bool, sawOutput bool, baseErr error, detail string) error {
	if opts.Ephemeral || strings.TrimSpace(opts.SessionID) == "" || baseErr == nil {
		return baseErr
	}
	if ClassifyError(baseErr, detail).Kind != ErrorKindRuntime {
		return baseErr
	}
	if isClaudeSessionResumeError(baseErr, detail) {
		return WrapSessionResumeUnavailable("claude", opts.SessionID, "cli_resume_failed", baseErr)
	}
	return baseErr
}
func (h *ClaudeHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot := opts.Bot
	var p *claudeProc
	var release func()
	var acqInfo poolAcquireInfo
	var err error
	var unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	if unpooled {
		bin := h.effectiveBinary()
		if p, release, acqInfo, err = h.pool.acquireUnpooledObserved(func() (*claudeProc, error) { return h.startProc(bin, opts, opts.Ephemeral) }); err != nil {
			return nil, err
		}
		defer release()
	} else {
		if p, release, acqInfo, err = h.proc(opts); err != nil {
			return nil, err
		}
		defer release()
	}
	dropProc := func() {
		if unpooled {
			release()
		} else {
			h.drop(bot.ID, p)
		}
	}
	caps := h.MediaCapabilities()
	if err = p.send(buildClaudeUserMessage(opts.Prompt, opts.Attachments, caps)); err != nil {
		// If the child exited before reading stdin (e.g. broken pipe on invalid --resume),
		// wait briefly for the reaper goroutine to drain stderr/waitErr so exitDetail()
		// reflects the actual CLI exit reason instead of a transient EPIPE.
		select {
		case <-p.done:
		case <-time.After(500 * time.Millisecond):
		}
		detail := p.exitDetail()
		dropProc()
		baseErr := fmt.Errorf("claude process: %w", err)
		if detail != "" && detail != "process exited" {
			baseErr = fmt.Errorf("claude exited: %s", detail)
		}
		return nil, wrapClaudeResumeError(opts, acqInfo.Reused, false, baseErr, detail)
	}
	partial := &TurnResult{BotID: bot.ID, SessionID: opts.SessionID, Provider: claudeProviderFromEnvWithWorkspace(bot.Workspace, opts.ExtraEnv, bot.Env), Model: strings.TrimSpace(bot.Model)}
	applyPoolAcquireInfo(partial, opts.SessionID, acqInfo)
	timing := newTurnTimingTracker(started)
	timing.setOnToolState(opts.OnToolState)
	var runtimeModel string
	var texts, stepOrder []string
	stepUsages, sawToolUse := make(map[string]StepUsage), false
	var curStreamMsgID string
	streamedTextMsgIDs := make(map[string]bool)
	var streamedTextPending bool
	var streamedTextBuf strings.Builder
	streamedToolIDs, streamedToolNames := make(map[string]bool), make(map[string]int)
	partialText := func() string {
		if tail := strings.TrimSpace(streamedTextBuf.String()); tail != "" {
			return tail
		}
		return lastNonEmptyText(texts)
	}
	needTextBreak := false
	var permMu sync.Mutex
	activePerms := make(map[string]*activePermEntry)
	cancelAllPerms := func() {
		permMu.Lock()
		for id, entry := range activePerms {
			entry.cancel()
			delete(activePerms, id)
		}
		permMu.Unlock()
	}
	defer cancelAllPerms()
	var planTracker claudePlanTracker
	var steerTracker steerReadTracker
	openTools := make(map[string]bool)
	sawTerminalAssistantNoTool := false
	hasUnconsumedSteer := false
	var steerSentMsgID, steerSentText string
	var accumulatedPriorCost float64
	sawSidechain := false
	var lastSidechainProgressAt time.Time
	noteSidechainActivity := func(force bool) {
		TouchTurnTimeout(ctx)
		if timing.openCount() == 0 {
			return
		}
		now := time.Now()
		if !force && !lastSidechainProgressAt.IsZero() && now.Sub(lastSidechainProgressAt) < 2*time.Second {
			return
		}
		lastSidechainProgressAt = now
		timing.onToolUpdate("")
	}
	steerCh := opts.SteerCh
	zzSet(opts.isTextOnly() || IsCompactCommand(opts.Prompt), &steerCh, nil)
	for {
		select {
		case <-ctx.Done():
			cancelAllPerms()
			partial.Text = partialText()
			graceful := false
			if !unpooled && p.alive() {
				if intReq := map[string]any{"type": "control_request", "request_id": "hub-int-" + randHex(6), "request": map[string]any{"subtype": "interrupt"}}; p.send(intReq) == nil {
					timer := time.NewTimer(h.effectiveInterruptWait())
				waitInt:
					for {
						select {
						case line, ok := <-p.lines:
							if !ok {
								break waitInt
							}
							var ie claudeEvent
							if json.Unmarshal(line, &ie) == nil && ie.Type == "result" {
								if ie.SessionID != "" {
									partial.SessionID, p.sessionID = ie.SessionID, ie.SessionID
								}
								graceful = true
								break waitInt
							}
						case <-timer.C:
							break waitInt
						}
					}
					timer.Stop()
				}
			}
			if !graceful {
				dropProc()
			}
			timing.applyTo(ctx, partial)
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			permMu.Lock()
			activePermCount := len(activePerms)
			permMu.Unlock()
			if sawTerminalAssistantNoTool && len(openTools) == 0 && activePermCount == 0 {
				if req.ResultCh != nil {
					select {
					case req.ResultCh <- ErrSteerTurnInactive:
					default:
					}
				}
				continue
			}
			sendErr := p.send(buildClaudeUserMessage(req.Prompt, req.Attachments, caps))
			if sendErr == nil {
				steerTracker.begin(nil, curStreamMsgID)
				hasUnconsumedSteer = true
				steerSentMsgID = curStreamMsgID
				steerSentText = partialText()
			}
			zzSet(sendErr == nil && (len(texts) > 0 || streamedTextBuf.Len() > 0), &needTextBreak, true)
			if req.ResultCh != nil {
				select {
				case req.ResultCh <- sendErr:
				default:
				}
			}
		case line, ok := <-p.lines:
			if !ok {
				cancelAllPerms()
				partial.Text = partialText()
				detail := p.exitDetail()
				dropProc()
				timing.applyTo(ctx, partial)
				baseErr := fmt.Errorf("claude failed for bot %q: %s", bot.ID, detail)
				return partial, wrapClaudeResumeError(opts, acqInfo.Reused, partial.Text != "" || sawToolUse, baseErr, detail)
			}
			if fast, ok := decodeClaudeStreamDelta(line); ok {
				if fast.SessionID != "" {
					partial.SessionID, p.sessionID = fast.SessionID, fast.SessionID
					if opts.ProbeMode && bot.Workspace != "" {
						h.mu.Lock()
						if h.probeSessions == nil {
							h.probeSessions = make(map[string]string)
						}
						h.probeSessions[fast.SessionID] = bot.Workspace
						h.mu.Unlock()
					}
				}
				if strings.TrimSpace(fast.ParentToolUseID) != "" || fast.IsSidechain {
					noteSidechainActivity(false)
					continue
				}
				if fast.Event.Delta.Type == "text_delta" && fast.Event.Delta.Text != "" {
					timing.markFirstEvent()
					if hasUnconsumedSteer && (steerSentMsgID == "" || curStreamMsgID != steerSentMsgID) {
						hasUnconsumedSteer = false
					}
					steerTracker.onAgentActivity(curStreamMsgID, opts.OnSteerConsumed)
					if needTextBreak {
						if needTextBreak = false; opts.OnTextBreak != nil {
							opts.OnTextBreak()
						}
					}
					if curStreamMsgID != "" {
						streamedTextMsgIDs[curStreamMsgID] = true
					} else {
						streamedTextPending = true
					}
					streamedTextBuf.WriteString(fast.Event.Delta.Text)
					if opts.OnText != nil {
						opts.OnText(fast.Event.Delta.Text)
					}
				} else if fast.Event.Delta.Type == "thinking_delta" && fast.Event.Delta.Thinking != "" {
					timing.markFirstEvent()
					sawTerminalAssistantNoTool = false
					if hasUnconsumedSteer && (steerSentMsgID == "" || curStreamMsgID != steerSentMsgID) {
						hasUnconsumedSteer = false
					}
					steerTracker.onAgentActivity(curStreamMsgID, opts.OnSteerConsumed)
					if opts.OnThought != nil {
						opts.OnThought(fast.Event.Delta.Thinking)
					}
				}
				continue
			}
			var evt claudeEvent
			if json.Unmarshal(line, &evt) != nil {
				continue
			}
			if evt.SessionID != "" {
				partial.SessionID, p.sessionID = evt.SessionID, evt.SessionID
				if opts.ProbeMode && bot.Workspace != "" {
					h.mu.Lock()
					if h.probeSessions == nil {
						h.probeSessions = make(map[string]string)
					}
					h.probeSessions[evt.SessionID] = bot.Workspace
					h.mu.Unlock()
				}
			}
			switch evt.Type {
			case "control_request":
				if evt.RequestID == "" || evt.Request == nil {
					continue
				}
				if evt.Request.Subtype != "can_use_tool" {
					_ = p.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": evt.RequestID, "error": fmt.Sprintf("unsupported control_request subtype %q", evt.Request.Subtype)}})
					continue
				}
				reqID, toolName := evt.RequestID, strings.TrimSpace(evt.Request.ToolName)
				toolName = cmp.Or(toolName, "tool")
				origInput, suggestions := evt.Request.Input, evt.Request.PermissionSuggestions
				if strings.EqualFold(toolName, "AskUserQuestion") {
					if opts.OnQuestion == nil {
						_ = p.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": map[string]any{"behavior": "deny", "message": "Interactive user questions are unavailable in this non-interactive turn; proceed with your best judgment or state any assumptions in your response."}}})
						continue
					}
					qReq, ok := claudeAskUserQuestionRequest(reqID, origInput)
					if !ok {
						qReq = claudeAskUserQuestionFallbackRequest(reqID, origInput)
					}
					qCtx, qCancel := context.WithCancel(ctx)
					qEntry := &activePermEntry{cancel: qCancel}
					permMu.Lock()
					if prev, exists := activePerms[reqID]; exists {
						prev.cancel()
					}
					activePerms[reqID] = qEntry
					permMu.Unlock()
					go func() {
						defer qCancel()
						resp, qErr := opts.OnQuestion(qCtx, qReq)
						permMu.Lock()
						if activePerms[reqID] == qEntry {
							delete(activePerms, reqID)
						}
						permMu.Unlock()
						if qCtx.Err() != nil && ctx.Err() == nil || !p.alive() {
							return
						}
						if qErr != nil || resp.Cancelled {
							reason := cmp.Or(strings.TrimSpace(resp.Message), "User cancelled question")
							_ = p.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": map[string]any{"behavior": "deny", "message": reason}}})
							return
						}
						updatedInput := make(map[string]any, len(origInput)+1)
						for k, v := range origInput {
							updatedInput[k] = v
						}
						updatedInput["answers"] = claudeAskUserQuestionAnswers(origInput, resp.Answers)
						_ = p.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": map[string]any{"behavior": "allow", "updatedInput": updatedInput}}})
					}()
					continue
				}
				title, summary := SummarizeToolCall(toolName, origInput)
				if summary == "" {
					summary = strings.TrimSpace(evt.Request.BlockedPath)
				}
				if summary == "" {
					summary = strings.TrimSpace(evt.Request.DecisionReason)
				}
				permReq := PermissionRequest{ID: reqID, ToolName: toolName, Kind: ClassifyToolKind(toolName), Title: title, Summary: summary, RawInput: origInput, Options: StandardPermissionOptions(true)}
				pCtx, pCancel := context.WithCancel(ctx)
				permEntry := &activePermEntry{cancel: pCancel}
				permMu.Lock()
				if prev, exists := activePerms[reqID]; exists {
					prev.cancel()
				}
				activePerms[reqID] = permEntry
				permMu.Unlock()
				go func() {
					defer pCancel()
					resp := ResolveApprovalDecision(pCtx, opts, permReq)
					permMu.Lock()
					if activePerms[reqID] == permEntry {
						delete(activePerms, reqID)
					}
					permMu.Unlock()
					if pCtx.Err() != nil && ctx.Err() == nil || !p.alive() {
						return
					}
					switch resp.Decision {
					case "allow_once", "allow_always":
						updatedInput := origInput
						zzSet(updatedInput == nil, &updatedInput, map[string]any{})
						allowBody := map[string]any{"behavior": "allow", "updatedInput": updatedInput}
						if resp.Decision == "allow_always" && len(suggestions) > 0 {
							allowBody["updatedPermissions"] = suggestions
						}
						_ = p.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": allowBody}})
					case "cancelled":
						reason := "Approval prompt was interrupted transiently (not denied by the user); retry the action or ask the user via a card if confirmation is still needed"
						if r := strings.TrimSpace(resp.Reason); r != "" {
							reason = r + " (transient interruption, not denied by user; retry or ask the user via a card)"
						}
						_ = p.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": map[string]any{"behavior": "deny", "message": reason}}})
					default:
						reason := cmp.Or(strings.TrimSpace(resp.Reason), "User denied permission")
						_ = p.send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": map[string]any{"behavior": "deny", "message": reason}}})
					}
				}()
			case "rate_limit_event":
				recordClaudeRateLimitEvent(evt.RateLimitInfo)
			case "system":
				if evt.Subtype == "init" {
					if m := strings.TrimSpace(evt.Model); m != "" {
						runtimeModel, partial.Model = m, m
					}
					if len(evt.SlashCommands) > 0 || len(evt.Skills) > 0 {
						var list []SlashCommand
						for _, name := range evt.SlashCommands {
							list = append(list, SlashCommand{Name: name, Source: "harness"})
						}
						for _, name := range evt.Skills {
							list = append(list, SlashCommand{Name: name, Source: "skill"})
						}
						h.mu.Lock()
						if h.cmdCache == nil {
							h.cmdCache = make(map[string][]SlashCommand)
						}
						h.cmdCache[bot.ID] = list
						h.mu.Unlock()
					}
				}
			case "stream_event":
				if evt.Event == nil {
					continue
				}
				if strings.TrimSpace(evt.ParentToolUseID) != "" || evt.IsSidechain {
					noteSidechainActivity(false)
					continue
				}
				se := evt.Event
				switch se.Type {
				case "message_start":
					sawTerminalAssistantNoTool = false
					if se.Message != nil {
						nextID := strings.TrimSpace(se.Message.ID)
						if hasUnconsumedSteer && nextID != "" && nextID != steerSentMsgID {
							hasUnconsumedSteer = false
						}
						steerTracker.onAgentActivity(nextID, opts.OnSteerConsumed)
						zzSet(nextID != "" && curStreamMsgID != "" && nextID != curStreamMsgID && (len(texts) > 0 || streamedTextBuf.Len() > 0), &needTextBreak, true)
						curStreamMsgID = nextID
						if m := strings.TrimSpace(se.Message.Model); m != "" {
							runtimeModel, partial.Model = m, m
						}
					}
				case "message_stop":
					TouchTurnTimeout(ctx)
					if len(openTools) == 0 && (len(texts) > 0 || streamedTextBuf.Len() > 0) {
						sawTerminalAssistantNoTool = true
					}
					steerTracker.markStepBoundary()
				case "content_block_start":
					if se.ContentBlock == nil {
						continue
					}
					switch se.ContentBlock.Type {
					case "text":
						if se.ContentBlock.Text != "" {
							timing.markFirstEvent()
							steerTracker.onAgentActivity(curStreamMsgID, opts.OnSteerConsumed)
							if needTextBreak {
								if needTextBreak = false; opts.OnTextBreak != nil {
									opts.OnTextBreak()
								}
							}
							if curStreamMsgID != "" {
								streamedTextMsgIDs[curStreamMsgID] = true
							} else {
								streamedTextPending = true
							}
							streamedTextBuf.WriteString(se.ContentBlock.Text)
							if opts.OnText != nil {
								opts.OnText(se.ContentBlock.Text)
							}
						}
					case "thinking":
						if se.ContentBlock.Thinking != "" {
							timing.markFirstEvent()
							steerTracker.onAgentActivity(curStreamMsgID, opts.OnSteerConsumed)
							if opts.OnThought != nil {
								opts.OnThought(se.ContentBlock.Thinking)
							}
						}
					case "tool_use":
						sawToolUse = true
						sawTerminalAssistantNoTool = false
						if hasUnconsumedSteer && (steerSentMsgID == "" || curStreamMsgID != steerSentMsgID) {
							hasUnconsumedSteer = false
						}
						steerTracker.onAgentActivity(curStreamMsgID, opts.OnSteerConsumed)
						name := NormalizeToolDisplayName(se.ContentBlock.Name)
						if name == "" {
							continue
						}
						id := strings.TrimSpace(se.ContentBlock.ID)
						if id != "" {
							openTools[id] = true
							if streamedToolIDs[id] {
								continue
							}
							streamedToolIDs[id] = true
						} else {
							streamedToolNames[name]++
						}
						timing.onToolStartNamed(id, name)
						if partial.Tools = append(partial.Tools, name); opts.OnToolUse != nil {
							opts.OnToolUse(name)
						}
					}
				case "content_block_delta":
					if se.Delta != nil && se.Delta.Type == "text_delta" && se.Delta.Text != "" {
						timing.markFirstEvent()
						steerTracker.onAgentActivity(curStreamMsgID, opts.OnSteerConsumed)
						if needTextBreak {
							if needTextBreak = false; opts.OnTextBreak != nil {
								opts.OnTextBreak()
							}
						}
						if curStreamMsgID != "" {
							streamedTextMsgIDs[curStreamMsgID] = true
						} else {
							streamedTextPending = true
						}
						streamedTextBuf.WriteString(se.Delta.Text)
						if opts.OnText != nil {
							opts.OnText(se.Delta.Text)
						}
					} else if se.Delta != nil && se.Delta.Type == "thinking_delta" && se.Delta.Thinking != "" {
						timing.markFirstEvent()
						steerTracker.onAgentActivity(curStreamMsgID, opts.OnSteerConsumed)
						if opts.OnThought != nil {
							opts.OnThought(se.Delta.Thinking)
						}
					}
				}
			case "user":
				if strings.TrimSpace(evt.ParentToolUseID) != "" || evt.IsSidechain {
					noteSidechainActivity(true)
					continue
				}
				isUserEcho := false
				if evt.Message != nil {
					for _, c := range evt.Message.Content {
						if c.Type == "tool_result" {
							TouchTurnTimeout(ctx)
							delete(openTools, strings.TrimSpace(c.ToolUseID))
							timing.onToolEnd(c.ToolUseID)
						}
						if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
							isUserEcho = true
						}
					}
				}
				if isUserEcho {
					hasUnconsumedSteer = false
					sawTerminalAssistantNoTool = false
					steerTracker.confirmConsumed(opts.OnSteerConsumed)
				} else {
					steerTracker.markStepBoundary()
				}
			case "assistant":
				if evt.Message == nil {
					continue
				}
				if strings.TrimSpace(evt.ParentToolUseID) != "" || evt.IsSidechain {
					sawSidechain = true
					noteSidechainActivity(true)
					continue
				}
				steerTracker.onAgentActivity(evt.Message.ID, opts.OnSteerConsumed)
				if m := strings.TrimSpace(evt.Message.Model); m != "" {
					runtimeModel, partial.Model = m, m
				}
				if u := evt.Message.Usage; u != nil && (u.InputTokens > 0 || u.CacheRead > 0 || u.CacheWrite > 0) {
					key := strings.TrimSpace(evt.Message.ID)
					zzSet(key == "", &key, fmt.Sprintf("__anon_%d", len(stepOrder)))
					if _, exists := stepUsages[key]; !exists {
						stepOrder = append(stepOrder, key)
					}
					su := StepUsage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheRead, CacheWriteTokens: u.CacheWrite, CacheWrite1hTokens: u.cacheWrite1h()}
					stepUsages[key] = su
					if opts.OnUsage != nil {
						if ctxTok := su.totalInputTokens(false); ctxTok > 0 {
							opts.OnUsage(ctxTok, 0)
						}
					}
				}
				msgID := strings.TrimSpace(evt.Message.ID)
				if hasUnconsumedSteer && msgID != "" && msgID != steerSentMsgID {
					hasUnconsumedSteer = false
				}
				alreadyStreamedText, sawAssistantText, sawAssistantToolUse := streamedTextPending || (msgID != "" && streamedTextMsgIDs[msgID]), false, false
				for _, c := range evt.Message.Content {
					switch c.Type {
					case "text":
						if t := strings.TrimSpace(c.Text); t != "" {
							timing.markFirstEvent()
							texts, sawAssistantText = append(texts, t), true
							if !alreadyStreamedText {
								if needTextBreak {
									if needTextBreak = false; opts.OnTextBreak != nil {
										opts.OnTextBreak()
									}
								}
								if opts.OnText != nil {
									opts.OnText(c.Text)
								}
							}
						}
					case "tool_use":
						sawToolUse = true
						sawAssistantToolUse = true
						sawTerminalAssistantNoTool = false
						name := NormalizeToolDisplayName(c.Name)
						if name == "" {
							continue
						}
						if opts.OnPlan != nil && len(c.Input) > 0 {
							planTracker.handleToolUse(name, c.Input, opts.OnPlan)
						}
						id := strings.TrimSpace(c.ID)
						if id != "" {
							openTools[id] = true
							if streamedToolIDs[id] {
								continue
							}
							streamedToolIDs[id] = true
						} else if streamedToolNames[name] > 0 {
							streamedToolNames[name]--
							continue
						}
						timing.onToolStartNamed(id, name)
						if partial.Tools = append(partial.Tools, name); opts.OnToolUse != nil {
							opts.OnToolUse(name)
						}
					}
				}
				if sawAssistantText && !sawAssistantToolUse && len(openTools) == 0 {
					sawTerminalAssistantNoTool = true
				}
				if sawAssistantText {
					streamedTextBuf.Reset()
					if needTextBreak = true; streamedTextPending {
						if streamedTextPending = false; msgID != "" {
							streamedTextMsgIDs[msgID] = true
						}
					}
				}
				steerTracker.markStepBoundary()
			case "result":
				if evt.IsError {
					cancelAllPerms()
					partial.Text = partialText()
					dropProc()
					timing.applyTo(ctx, partial)
					baseErr := fmt.Errorf("claude failed for bot %q: %s", bot.ID, evt.Result)
					return partial, wrapClaudeResumeError(opts, acqInfo.Reused, partial.Text != "" || sawToolUse, baseErr, evt.Result)
				}
				if hasUnconsumedSteer {
					resTrimmed := strings.TrimSpace(evt.Result)
					isPreSteerResult := steerSentMsgID != "" || (resTrimmed != "" && resTrimmed == steerSentText)
					if isPreSteerResult {
						accumulatedPriorCost += evt.TotalCost
						hasUnconsumedSteer = false
						sawTerminalAssistantNoTool = false
						steerSentMsgID, steerSentText = "", ""
						curStreamMsgID = ""
						needTextBreak = true
						continue
					}
					hasUnconsumedSteer = false
				}
				zzSet((strings.TrimSpace(evt.Model)) != "", &runtimeModel, strings.TrimSpace(evt.Model))
				if runtimeModel == "" && len(evt.ModelUsage) == 1 {
					for k := range evt.ModelUsage {
						if k = strings.TrimSpace(k); k != "" {
							runtimeModel = k
						}
					}
				}
				if runtimeModel != "" {
					partial.Model = runtimeModel
				}
				text := strings.TrimSpace(evt.Result)
				if text == "" {
					text = partialText()
				}
				usage := Usage{CostUSD: accumulatedPriorCost + evt.TotalCost}
				for _, id := range stepOrder {
					su := stepUsages[id]
					usage.RecordStepWithCacheTTL(su.InputTokens, su.OutputTokens, su.CacheReadTokens, su.CacheWriteTokens, su.CacheWrite1hTokens)
				}
				if evt.Usage != nil && (!sawSidechain || len(stepOrder) == 0) {
					usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens = evt.Usage.InputTokens, evt.Usage.OutputTokens, evt.Usage.CacheRead, evt.Usage.CacheWrite
					if w1h := evt.Usage.cacheWrite1h(); w1h > 0 {
						usage.CacheWrite1hTokens = w1h
					} else if usage.CacheWriteTokens > 0 && usage.CacheWrite1hTokens > usage.CacheWriteTokens {
						usage.CacheWrite1hTokens = usage.CacheWriteTokens
					}
				}
				if w := extractClaudeContextWindow(evt.ModelUsage, runtimeModel, bot.Model); w > 0 {
					usage.ContextWindowTokens = w
				}
				if len(stepOrder) == 0 && sawToolUse {
					usage.AggregatedOnly = true
				}
				timing.applyTo(ctx, partial)
				return finish(partial, text, usage, started), nil
			}
		}
	}
}
func buildClaudeUserMessage(prompt string, attachments []Attachment, caps MediaCapabilities) map[string]any {
	promptText := AppendAttachmentContextWithCaps(prompt, attachments, caps)
	var userContent any = promptText
	var blocks []map[string]any
	for _, img := range readImageAttachmentsWithCaps(attachments, caps) {
		blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": img.MimeType, "data": img.DataB64}})
	}
	for _, doc := range readNativeDocumentAttachments(attachments, caps) {
		blocks = append(blocks, map[string]any{"type": "document", "source": map[string]any{"type": "base64", "media_type": doc.MimeType, "data": doc.DataB64}})
	}
	if len(blocks) > 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": promptText})
		userContent = blocks
	}
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": userContent}}
}
func ctxErr(ctx context.Context, botID string, timeoutSec int) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("bot %q timed out after %ds", botID, timeoutSec)
	}
	return fmt.Errorf("bot %q interrupted", botID)
}
func finish(partial *TurnResult, text string, usage Usage, started time.Time) *TurnResult {
	dur := time.Since(started)
	return &TurnResult{BotID: partial.BotID, SessionID: partial.SessionID, Provider: partial.Provider, Model: partial.Model, Text: text, Tools: partial.Tools, DurationMs: dur.Milliseconds(), Duration: dur, Usage: usage, PoolReused: partial.PoolReused, PoolColdReason: partial.PoolColdReason, PoolEvictDetail: partial.PoolEvictDetail, Timing: partial.Timing}
}
func claudeModelUsageWindow(v any) (window int, totalInput int) {
	mu, ok := v.(map[string]any)
	if !ok {
		return 0, 0
	}
	if w, ok := mu["contextWindow"].(float64); ok && w > 0 {
		window = int(w)
	}
	for _, k := range []string{"inputTokens", "cacheReadInputTokens", "cacheCreationInputTokens"} {
		if n, ok := mu[k].(float64); ok && n > 0 {
			totalInput += int(n)
		}
	}
	return window, totalInput
}
func normalizeClaudeModelKey(m string) string {
	s := strings.ToLower(strings.TrimSpace(m))
	if idx := strings.IndexByte(s, '['); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}
func extractClaudeContextWindow(modelUsage map[string]any, runtimeModel, botModel string) int {
	if len(modelUsage) == 0 {
		return 0
	}
	candidates := []string{strings.TrimSpace(runtimeModel), strings.TrimSpace(botModel)}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if v, ok := modelUsage[cand]; ok {
			if w, _ := claudeModelUsageWindow(v); w > 0 {
				return w
			}
		}
	}
	for _, cand := range candidates {
		normCand := normalizeClaudeModelKey(cand)
		if normCand == "" {
			continue
		}
		bestKey, bestWin := "", 0
		for k, v := range modelUsage {
			if normalizeClaudeModelKey(k) != normCand {
				continue
			}
			if w, _ := claudeModelUsageWindow(v); w > 0 {
				if bestKey == "" || k < bestKey {
					bestKey, bestWin = k, w
				}
			}
		}
		if bestWin > 0 {
			return bestWin
		}
	}
	bestKey, bestInput, bestWin := "", -1, 0
	for k, v := range modelUsage {
		w, inp := claudeModelUsageWindow(v)
		if w <= 0 {
			continue
		}
		if inp > bestInput || (inp == bestInput && (bestKey == "" || k < bestKey)) {
			bestKey, bestInput, bestWin = k, inp, w
		}
	}
	return bestWin
}

type claudePlanTask struct {
	id, subject, activeForm, status string
}
type claudePlanTracker struct {
	tasks []claudePlanTask
	index map[string]int
}

func (t *claudePlanTracker) handleToolUse(name string, input map[string]any, onPlan func(PlanProgress)) {
	if onPlan == nil || len(input) == 0 {
		return
	}
	switch {
	case strings.EqualFold(name, "TodoWrite"):
		rawTodos, ok := input["todos"].([]any)
		if !ok || len(rawTodos) == 0 {
			return
		}
		done, total, current, firstPending, lastLabel := 0, 0, "", "", ""
		for _, item := range rawTodos {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			content, _ := m["content"].(string)
			activeForm, _ := m["activeForm"].(string)
			status, _ := m["status"].(string)
			label := strings.TrimSpace(activeForm)
			zzSet(label == "", &label, strings.TrimSpace(content))
			if label == "" {
				continue
			}
			total++
			lastLabel = label
			switch strings.ToLower(strings.TrimSpace(status)) {
			case "completed", "done":
				done++
			case "in_progress", "inprogress", "active":
				current = cmp.Or(current, label)
			default:
				zzSet(firstPending == "", &firstPending, cmp.Or(strings.TrimSpace(content), label))
			}
		}
		if total == 0 {
			return
		}
		current = cmp.Or(current, firstPending)
		current = cmp.Or(current, lastLabel)
		onPlan(PlanProgress{Done: done, Total: total, Current: current})
	case strings.EqualFold(name, "TaskCreate"):
		subject, _ := input["subject"].(string)
		activeForm, _ := input["activeForm"].(string)
		subject, activeForm = strings.TrimSpace(subject), strings.TrimSpace(activeForm)
		if subject == "" {
			return
		}
		if t.index == nil {
			t.index = make(map[string]int)
		}
		id := fmt.Sprintf("%d", len(t.tasks)+1)
		if rawID, ok := input["id"]; ok && strings.TrimSpace(fmt.Sprint(rawID)) != "" {
			id = strings.TrimSpace(fmt.Sprint(rawID))
		}
		t.index[id] = len(t.tasks)
		t.tasks = append(t.tasks, claudePlanTask{id: id, subject: subject, activeForm: activeForm, status: "pending"})
		t.emit(onPlan)
	case strings.EqualFold(name, "TaskUpdate"):
		rawID, ok := input["taskId"]
		if !ok {
			rawID = input["id"]
		}
		id := strings.TrimSpace(fmt.Sprint(rawID))
		if id == "" || t.index == nil {
			return
		}
		idx, exists := t.index[id]
		if !exists || idx < 0 || idx >= len(t.tasks) {
			return
		}
		if st, ok := input["status"].(string); ok && strings.TrimSpace(st) != "" {
			t.tasks[idx].status = strings.ToLower(strings.TrimSpace(st))
		}
		if subj, ok := input["subject"].(string); ok && strings.TrimSpace(subj) != "" {
			t.tasks[idx].subject = strings.TrimSpace(subj)
		}
		if af, ok := input["activeForm"].(string); ok && strings.TrimSpace(af) != "" {
			t.tasks[idx].activeForm = strings.TrimSpace(af)
		}
		t.emit(onPlan)
	}
}
func (t *claudePlanTracker) emit(onPlan func(PlanProgress)) {
	done, total, current, firstPending, lastLabel := 0, 0, "", "", ""
	for _, task := range t.tasks {
		if task.status == "deleted" {
			continue
		}
		total++
		label := task.activeForm
		label = cmp.Or(label, task.subject)
		lastLabel = label
		switch task.status {
		case "completed", "done":
			done++
		case "in_progress", "inprogress", "active":
			current = cmp.Or(current, label)
		default:
			firstPending = cmp.Or(firstPending, task.subject)
		}
	}
	if total == 0 {
		return
	}
	current = cmp.Or(current, firstPending)
	current = cmp.Or(current, lastLabel)
	onPlan(PlanProgress{Done: done, Total: total, Current: current})
}
func claudeAskUserQuestionRequest(reqID string, input map[string]any) (QuestionRequest, bool) {
	if len(input) == 0 {
		return QuestionRequest{}, false
	}
	rawQs, ok := input["questions"].([]any)
	if !ok || len(rawQs) == 0 {
		return QuestionRequest{}, false
	}
	fields := make([]QuestionField, 0, len(rawQs))
	for i, item := range rawQs {
		qm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		questionText, _ := qm["question"].(string)
		header, _ := qm["header"].(string)
		multiSelect, _ := qm["multiSelect"].(bool)
		questionText, header = strings.TrimSpace(questionText), strings.TrimSpace(header)
		if questionText == "" && header == "" {
			continue
		}
		key := questionText
		zzSet(key == "", &key, fmt.Sprintf("q%d", i+1))
		title, desc := header, questionText
		if title == "" {
			title, desc = questionText, ""
		}
		var qOpts []QuestionOption
		if rawOpts, ok := qm["options"].([]any); ok {
			for _, oItem := range rawOpts {
				om, ok := oItem.(map[string]any)
				if !ok {
					continue
				}
				lbl, _ := om["label"].(string)
				optDesc, _ := om["description"].(string)
				if lbl = strings.TrimSpace(lbl); lbl == "" {
					continue
				}
				qOpts = append(qOpts, QuestionOption{Value: lbl, Label: lbl, Description: strings.TrimSpace(optDesc)})
			}
		}
		fType := "text"
		if len(qOpts) > 0 {
			fType = zzPick(multiSelect, "multi", "single")
		}
		fields = append(fields, QuestionField{Key: key, Title: title, Description: desc, Type: fType, Required: true, Options: qOpts, Custom: true})
	}
	if len(fields) == 0 {
		return QuestionRequest{}, false
	}
	return QuestionRequest{ID: reqID, Fields: fields}, true
}
func claudeAskUserQuestionFallbackRequest(reqID string, input map[string]any) QuestionRequest {
	title, desc := "Additional information needed", ""
	for _, k := range []string{"question", "prompt", "title", "message", "header"} {
		if s, ok := input[k].(string); ok && strings.TrimSpace(s) != "" {
			title = strings.TrimSpace(s)
			break
		}
	}
	if title == "Additional information needed" {
		if _, s := SummarizeToolCall("AskUserQuestion", input); strings.TrimSpace(s) != "" {
			desc = strings.TrimSpace(s)
		}
	}
	return QuestionRequest{
		ID: reqID,
		Fields: []QuestionField{{
			Key:         "answer",
			Title:       title,
			Description: desc,
			Type:        "text",
			Required:    true,
			Custom:      true,
		}},
	}
}
func claudeAskUserQuestionAnswers(input, answers map[string]any) map[string]string {
	out := make(map[string]string, len(answers))
	for k, v := range answers {
		if vals := toStringList(v); len(vals) > 0 {
			out[k] = strings.Join(vals, ", ")
		}
	}
	if rawQs, ok := input["questions"].([]any); ok {
		for i, item := range rawQs {
			qm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			questionText, _ := qm["question"].(string)
			if questionText = strings.TrimSpace(questionText); questionText == "" {
				continue
			}
			if _, exists := out[questionText]; exists {
				continue
			}
			if v, ok := answers[fmt.Sprintf("q%d", i+1)]; ok {
				if vals := toStringList(v); len(vals) > 0 {
					out[questionText] = strings.Join(vals, ", ")
				}
			}
		}
	}
	return out
}
