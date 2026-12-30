package harness

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultPiFirstResponseTimeout = 90 * time.Second
	defaultPiSteerTimeout         = 2500 * time.Millisecond
)

type PiHarness struct {
	binary, stateDir     string
	firstResponseTimeout time.Duration
	steerTimeout         time.Duration
	mu                   sync.Mutex
	pool                 procPool[*piProc]
	commands             map[string][]SlashCommand
	modelsMu             sync.Mutex
	models               []string
	modelNames           map[string]string
	modelsMeta           binaryProbeMeta
}

func (h *PiHarness) effectiveSteerTimeout() time.Duration {
	if h != nil && h.steerTimeout > 0 {
		return h.steerTimeout
	}
	return defaultPiSteerTimeout
}

func (h *PiHarness) effectiveFirstResponseTimeout(ctx context.Context) time.Duration {
	d := h.firstResponseTimeout
	if d <= 0 {
		d = defaultPiFirstResponseTimeout
	}
	if deadline, ok := ctx.Deadline(); ok {
		if rem := time.Until(deadline); rem > 0 && rem <= d {
			return 0
		}
	}
	return d
}

func piFirstResponseTimeoutErr(botID string, d time.Duration, phase, model, lastErr, stderr string, redactSecrets []string) error {
	cleanLast := redactACPLogText(strings.Join(strings.Fields(RedactString(lastErr, redactSecrets)), " "), 240)
	cleanStderr := redactACPLogText(strings.Join(strings.Fields(RedactString(stderr, redactSecrets)), " "), 320)
	var details []string
	if phase = strings.TrimSpace(phase); phase != "" {
		details = append(details, "phase="+phase)
	}
	if model = strings.TrimSpace(model); model != "" {
		details = append(details, "model="+model)
	}
	if cleanLast != "" {
		details = append(details, "lastErr="+cleanLast)
	}
	if cleanStderr != "" && (cleanLast == "" || !strings.Contains(cleanLast, cleanStderr)) {
		details = append(details, "stderr="+cleanStderr)
	}
	base := fmt.Sprintf("pi first-response timed out after %s for bot %q (0 steps, 0 tool calls, 0 tokens)", d.Round(time.Millisecond), botID)
	if len(details) == 0 {
		return errors.New(base)
	}
	return fmt.Errorf("%s [%s]", base, strings.Join(details, "; "))
}

func logPiFirstResponseTimeoutDiagnostic(botID, sessionID, phase, model string, started time.Time, lastErr, stderr string, redactSecrets []string) {
	elapsed := time.Since(started).Round(time.Millisecond)
	cleanLast := redactACPLogText(strings.Join(strings.Fields(RedactString(lastErr, redactSecrets)), " "), 240)
	cleanStderr := redactACPLogText(strings.Join(strings.Fields(RedactString(stderr, redactSecrets)), " "), 400)
	switch {
	case cleanLast != "" && cleanStderr != "":
		log.Printf("[pi] first-response timeout bot=%q session=%q phase=%s model=%q elapsed=%s lastErr=%q stderr=%q", botID, sessionID, phase, model, elapsed, cleanLast, cleanStderr)
	case cleanLast != "":
		log.Printf("[pi] first-response timeout bot=%q session=%q phase=%s model=%q elapsed=%s lastErr=%q", botID, sessionID, phase, model, elapsed, cleanLast)
	case cleanStderr != "":
		log.Printf("[pi] first-response timeout bot=%q session=%q phase=%s model=%q elapsed=%s stderr=%q", botID, sessionID, phase, model, elapsed, cleanStderr)
	default:
		log.Printf("[pi] first-response timeout bot=%q session=%q phase=%s model=%q elapsed=%s", botID, sessionID, phase, model, elapsed)
	}
}
type piProc struct {
	*lineProc
	binary, workspace, model, thinkingLevel, agent, sessionID, permissionMode string
	appendSystemPromptDigest, hostAuthFP                                      string
	envFP                                                                     poolEnvFingerprint
	seq, contextWindow                                                        int
	stateChecked                                                              bool
	tempDir                                                                   string
	cleanOnce                                                                 sync.Once
	permMu                                                                    sync.Mutex
	allowedTools                                                              map[string]bool
}

func stripMarkdownFrontmatter(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return strings.TrimSpace(s)
	}
	rest := s[4:]
	if idx := strings.Index(rest, "\n---"); idx >= 0 {
		after := rest[idx+4:]
		if after == "" || strings.HasPrefix(after, "\n") {
			return strings.TrimSpace(after)
		}
	}
	return strings.TrimSpace(s)
}

func loadPiAgentPrompt(bot config.BotConfig, agentName string) string {
	agentName = strings.TrimSpace(agentName)
	if agentName == "" {
		return ""
	}
	var dirs []string
	if bot.Workspace != "" {
		dirs = append(dirs, filepath.Join(bot.Workspace, ".pi", "agents"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".pi", "agent", "agents"))
	}
	safeDirect := !strings.ContainsAny(agentName, `/\`) && agentName != "." && agentName != ".."
	for _, dir := range dirs {
		if safeDirect {
			if raw, err := os.ReadFile(filepath.Join(dir, agentName+".md")); err == nil {
				if body := stripMarkdownFrontmatter(string(raw)); body != "" {
					return body
				}
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || strings.ToLower(filepath.Ext(ent.Name())) != ".md" {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, ent.Name()))
			if err != nil {
				continue
			}
			content := string(raw)
			parsedName, _ := parseFrontmatter(content)
			if strings.EqualFold(strings.TrimSpace(parsedName), agentName) {
				if body := stripMarkdownFrontmatter(content); body != "" {
					return body
				}
			}
		}
	}
	return ""
}

func effectivePiAppendSystemPrompt(opts RunOptions) string {
	if opts.isTextOnly() {
		return ""
	}
	base := strings.TrimSpace(opts.SystemPromptAppend)
	if base == "" && opts.PlatformInstructionsPath != "" {
		if info, err := os.Stat(opts.PlatformInstructionsPath); err == nil && !info.IsDir() {
			if raw, err := os.ReadFile(opts.PlatformInstructionsPath); err == nil {
				base = strings.TrimSpace(string(raw))
			}
		}
	}
	agentPrompt := loadPiAgentPrompt(opts.Bot, opts.Bot.Agent)
	if agentPrompt == "" {
		return base
	}
	if base == "" {
		return agentPrompt
	}
	return base + "\n\n" + agentPrompt
}
type piPlanItem struct {
	Content    string `json:"content"`
	Step       string `json:"step"`
	Title      string `json:"title"`
	ActiveForm string `json:"activeForm"`
	Status     string `json:"status"`
	Completed  bool   `json:"completed"`
}

func (p *piProc) kill() {
	p.lineProc.kill()
	p.cleanOnce.Do(func() {
		if p.tempDir != "" {
			_ = os.RemoveAll(p.tempDir)
		}
	})
}

type piEvent struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Command string `json:"command"`
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Data    struct {
		Disposition string `json:"disposition"`
		Summary     string `json:"summary"`
		Commands    []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Source      string `json:"source"`
		} `json:"commands"`
		Raw json.RawMessage `json:"-"`
	} `json:"data"`
	Method       string          `json:"method"`
	Title        string          `json:"title"`
	Options      []string        `json:"options"`
	Placeholder  string          `json:"placeholder"`
	Prefill      string          `json:"prefill"`
	ToolName     string          `json:"toolName"`
	ToolCallID   string          `json:"toolCallId"`
	Aborted      bool            `json:"aborted"`
	ErrorMessage string          `json:"errorMessage"`
	FinalError   string          `json:"finalError"`
	Message      json.RawMessage `json:"message"`
	Plan         []piPlanItem    `json:"plan"`
	Todos        []piPlanItem    `json:"todos"`
	Steps        []piPlanItem    `json:"steps"`
	AME          *struct {
		Type  string `json:"type"`
		Delta string `json:"delta"`
	} `json:"assistantMessageEvent"`
}
type piEventMessage struct {
	Role     string          `json:"role"`
	Provider string          `json:"provider"`
	Model    string          `json:"model"`
	Content  json.RawMessage `json:"content"`
	Stop     string          `json:"stopReason"`
	ErrMsg   string          `json:"errorMessage"`
	Usage    *struct {
		Input             int `json:"input"`
		Output            int `json:"output"`
		CacheRead         int `json:"cacheRead"`
		CacheWrite        int `json:"cacheWrite"`
		CacheWrite1h      int `json:"cacheWrite1h"`
		CacheWrite1hSnake int `json:"cache_write_1h"`
		Ephemeral1h       int `json:"ephemeral_1h_input_tokens"`
		CacheCreation     *struct {
			Ephemeral5m int `json:"ephemeral_5m_input_tokens"`
			Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
		TotalTokens int `json:"totalTokens"`
		Total       int `json:"total"`
		Cost        struct {
			Total float64 `json:"total"`
		} `json:"cost"`
	} `json:"usage"`
}

var errPiCommandHandled = errors.New("prompt was handled by a pi command, no run started")

type piRPCError struct {
	msg string
}

func (e *piRPCError) Error() string { return e.msg }
func isPiRPCError(err error) bool {
	var rpcErr *piRPCError
	return errors.As(err, &rpcErr)
}
func NewPiHarness() *PiHarness { return NewPiHarnessWithStateDir("") }
func NewPiHarnessWithStateDir(stateDir string) *PiHarness {
	return &PiHarness{binary: envOr("PI_BIN", "pi"), stateDir: strings.TrimSpace(stateDir), commands: make(map[string][]SlashCommand)}
}
func (h *PiHarness) Kind() string  { return "pi" }
func (h *PiHarness) Label() string { return "Pi" }
func (h *PiHarness) PermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true}
}
func (h *PiHarness) ModelOptionDescriptors() []ModelOptionDescriptor {
	return []ModelOptionDescriptor{
		{
			ID:    ModelOptionIDEffort,
			Kind:  ModelOptionKindSelect,
			Label: "Thinking level",
			Options: []OptionChoice{
				{Value: "off", Label: "Off"},
				{Value: "minimal", Label: "Minimal"},
				{Value: "low", Label: "Low"},
				{Value: "medium", Label: "Medium"},
				{Value: "high", Label: "High"},
				{Value: "xhigh", Label: "Extra High"},
				{Value: "max", Label: "Max"},
			},
		},
	}
}
func (h *PiHarness) SupportsCompact() bool { return true }
func (h *PiHarness) SupportsSteer() bool   { return true }
func (h *PiHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{ImageDelivery: ImageDeliveryInlineBase64, MaxInlineImageBytes: 4 << 20, MaxImageDimension: 2048, MaxImagesPerTurn: 20}
}
func (h *PiHarness) ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{{Name: "compact", Description: "Compact current session context", Source: "harness"}, {Name: "new", Description: "Start a new session", Source: "harness"}, {Name: "clear", Description: "Clear current session", Source: "harness"}, {Name: "model", Description: "View or switch model", Source: "harness"}, {Name: "thinking", Description: "Adjust thinking level", Source: "harness"}, {Name: "tree", Description: "View session branch tree", Source: "harness"}, {Name: "fork", Description: "Fork a new session from current node", Source: "harness"}, {Name: "resume", Description: "Resume a previous session", Source: "harness"}, {Name: "export", Description: "Export current session", Source: "harness"}, {Name: "session", Description: "Show current session info", Source: "harness"}, {Name: "reload", Description: "Reload extensions and config", Source: "harness"}, {Name: "settings", Description: "View or update settings", Source: "harness"}, {Name: "hotkeys", Description: "Show keyboard shortcuts", Source: "harness"}, {Name: "help", Description: "Show available commands", Source: "harness"}}
	inheritHost := contextInheritsHostConfig(ctx)
	h.mu.Lock()
	cached := append([]SlashCommand(nil), h.commands[bot.ID]...)
	h.mu.Unlock()
	var local []SlashCommand
	if bot.Workspace != "" {
		local = append(local, scanMarkdownCommands(filepath.Join(bot.Workspace, ".pi", "prompts"), "harness")...)
		local = append(local, scanSkillDirs(filepath.Join(bot.Workspace, ".pi", "skills"))...)
	}
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanMarkdownCommands(filepath.Join(home, ".pi", "agent", "prompts"), "harness")...)
			local = append(local, scanSkillDirs(filepath.Join(home, ".pi", "agent", "skills"))...)
		}
	}
	local = append(local, scanSharedSkills(bot.Workspace, inheritHost)...)
	return mergeSlashCommands(cached, builtins, local), nil
}
func (h *PiHarness) ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	inheritHost := contextInheritsHostConfig(ctx)
	var local []AgentInfo
	if bot.Workspace != "" {
		local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, ".pi", "agents"))...)
	}
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanAgentsDir(filepath.Join(home, ".pi", "agent", "agents"))...)
		}
	}
	return mergeAgents(local), nil
}
func (h *PiHarness) resolveBinary() (string, bool) { return resolveBinaryFor("PI_BIN", "pi", h.binary) }
func (h *PiHarness) Models(ctx context.Context) ([]string, error) {
	bin, ok := h.resolveBinary()
	now := time.Now()
	h.modelsMu.Lock()
	defer h.modelsMu.Unlock()
	if len(h.models) > 0 && (h.modelsMeta.probedAt.IsZero() || h.modelsMeta.isFresh(bin, now, defaultBinaryCacheTTL)) {
		return append([]string(nil), h.models...), nil
	}
	if !ok {
		return nil, nil
	}
	list, names := h.runRPCModels(ctx, bin, true)
	if len(list) == 0 {
		list, names = h.runRPCModels(ctx, bin, false)
	}
	if len(list) == 0 {
		list = h.runListModels(ctx, bin, "--list-models", "--offline")
	}
	if len(list) == 0 {
		list = h.runListModels(ctx, bin, "--list-models")
	}
	if len(list) > 0 {
		h.models = list
		if len(names) > 0 {
			h.modelNames = names
		} else {
			h.modelNames = nil
		}
		h.modelsMeta = newBinaryProbeMeta(bin, time.Now())
	}
	return append([]string(nil), h.models...), nil
}
func (h *PiHarness) ModelDisplayNames(ctx context.Context) map[string]string {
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
func (h *PiHarness) runRPCModels(ctx context.Context, bin string, offline bool) ([]string, map[string]string) {
	fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := []string{"--mode", "rpc", "--no-session", "--no-tools", "--no-mcp"}
	if offline {
		args = append(args, "--offline")
	}
	cmd := exec.CommandContext(fctx, bin, args...)
	cmd.Env = augmentedEnv(nil)
	configureContextCommand(cmd)
	lp, err := startLineProc(cmd)
	if err != nil {
		return nil, nil
	}
	p := &piProc{lineProc: lp}
	defer p.kill()
	evt, err := h.call(fctx, p, map[string]any{"type": "get_available_models"})
	if err != nil {
		return nil, nil
	}
	return parsePiAvailableModels(evt.Data.Raw)
}

var piThinkingLevelOrder = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

var piThinkingLevelSet = map[string]bool{
	"off": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

const piDefaultThinkingLevel = "medium"

const piPermRequestPrefix = "__pebble_perm__:"

const piPermGateExtensionJS = `const PREFIX = "__pebble_perm__:";
export default function (pi) {
  pi.on("tool_call", async (event, ctx) => {
    const payload = JSON.stringify({
      toolName: event.toolName || "",
      toolCallId: event.toolCallId || "",
      input: event.input && typeof event.input === "object" ? event.input : {},
    });
    const decision = await ctx.ui.select(PREFIX + payload, ["allow_once", "allow_always", "reject"]);
    if (decision === "allow_once" || decision === "allow_always") {
      return undefined;
    }
    if (typeof decision === "string" && decision.startsWith("reject:")) {
      return { block: true, reason: decision.slice("reject:".length) || "Tool call denied by permission policy" };
    }
    return { block: true, reason: "Tool call denied by permission policy" };
  });
}
`

type piAvailableModel struct {
	Provider         string                     `json:"provider"`
	ID               string                     `json:"id"`
	Name             string                     `json:"name"`
	Reasoning        bool                       `json:"reasoning"`
	ThinkingLevelMap map[string]json.RawMessage `json:"thinkingLevelMap"`
}

func appendPiSupportedThinkingLevels(dst []string, m piAvailableModel) []string {
	if !m.Reasoning {
		return dst
	}
	for _, level := range piThinkingLevelOrder {
		v, ok := m.ThinkingLevelMap[level]
		if ok && (len(v) == 0 || string(v) == "null") {
			continue
		}
		if (level == "xhigh" || level == "max") && !ok {
			continue
		}
		dst = append(dst, level)
	}
	return dst
}
func piSupportedThinkingLevels(m piAvailableModel) []string {
	if !m.Reasoning {
		return nil
	}
	return appendPiSupportedThinkingLevels(nil, m)
}
func parsePiAvailableModels(raw []byte) ([]string, map[string]string) {
	var resp struct {
		Models []piAvailableModel `json:"models"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil, nil
	}
	if len(resp.Models) == 0 {
		return nil, nil
	}
	var levelBuf [8]string
	est := 0
	for i := range resp.Models {
		m := resp.Models[i]
		if strings.TrimSpace(m.Provider) == "" || strings.TrimSpace(m.ID) == "" {
			continue
		}
		levels := appendPiSupportedThinkingLevels(levelBuf[:0], m)
		if len(levels) < 2 {
			est++
		} else {
			est += len(levels)
		}
	}
	if est == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, est)
	names := make(map[string]string, est)
	list := make([]string, 0, est)
	add := func(id, name string) {
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		list = append(list, id)
		if name != "" {
			names[id] = name
		}
	}
	for i := range resp.Models {
		m := resp.Models[i]
		prov, id := strings.TrimSpace(m.Provider), strings.TrimSpace(m.ID)
		if prov == "" || id == "" {
			continue
		}
		displayName := strings.TrimSpace(m.Name)
		levels := appendPiSupportedThinkingLevels(levelBuf[:0], m)
		if len(levels) < 2 {
			add(prov+"/"+id, displayName)
			continue
		}
		for _, level := range levels {
			add(prov+"/"+id+":"+level, displayName)
		}
	}
	if len(names) == 0 {
		names = nil
	}
	return list, names
}
func splitPiModelThinking(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	i := strings.LastIndexByte(raw, ':')
	if i <= 0 || i == len(raw)-1 {
		return raw, ""
	}
	level := raw[i+1:]
	for _, known := range piThinkingLevelOrder {
		if level == known {
			return raw[:i], level
		}
	}
	return raw, ""
}
func readPiModelsJSON(agentDir string) []string {
	if agentDir = strings.TrimSpace(agentDir); agentDir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(agentDir, "models.json"))
	if err != nil || len(raw) == 0 {
		return nil
	}
	var doc struct {
		Providers map[string]struct {
			Models []struct {
				ID string `json:"id"`
			} `json:"models"`
		} `json:"providers"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Providers) == 0 {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	for prov, cfg := range doc.Providers {
		prov = strings.TrimSpace(prov)
		if prov == "" {
			continue
		}
		for _, m := range cfg.Models {
			id := strings.TrimSpace(m.ID)
			if id == "" {
				continue
			}
			full := prov + "/" + id
			if _, dup := seen[full]; !dup {
				seen[full] = struct{}{}
				out = append(out, full)
			}
		}
	}
	return out
}
func (h *PiHarness) resolveLocalModel(opts RunOptions, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var avail []string
	seen := make(map[string]struct{})
	addBase := func(m string) {
		base, _ := splitPiModelThinking(m)
		if base == "" {
			return
		}
		if _, dup := seen[base]; !dup {
			seen[base] = struct{}{}
			avail = append(avail, base)
		}
	}
	var revNames map[string]string
	h.modelsMu.Lock()
	for _, m := range h.models {
		addBase(m)
	}
	if len(h.modelNames) > 0 {
		revNames = make(map[string]string, len(h.modelNames))
		for id, label := range h.modelNames {
			if label = strings.TrimSpace(label); label != "" {
				revNames[strings.ToLower(label)] = id
			}
		}
	}
	h.modelsMu.Unlock()
	for _, m := range readPiModelsJSON(piAgentDir(opts)) {
		addBase(m)
	}
	if len(avail) == 0 {
		return trimmed
	}
	res := ResolveModel(trimmed, ResolveModelOptions{
		Available:                avail,
		DisplayNames:             revNames,
		ThoughtSeparators:        ":",
		AllowedThoughtSuffixes:   piThinkingLevelSet,
		PreserveThoughtSeparator: ":",
		Fallback:                 ModelFallbackPassThrough,
		LogPrefix:                "pi",
	})
	if res.ModelID == "" {
		return trimmed
	}
	return res.ModelID
}
func (h *PiHarness) runListModels(ctx context.Context, bin string, args ...string) []string {
	fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(fctx, bin, args...)
	cmd.Env = augmentedEnv(nil)
	configureContextCommand(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil
	}
	return parsePiModelList(string(out))
}
func firstTwoFields(s string) (string, string, bool) {
	i := 0
	for i < len(s) {
		b := s[i]
		if b >= 0x80 {
			f := strings.Fields(s[i:])
			if len(f) < 2 {
				return "", "", false
			}
			return f[0], f[1], true
		}
		if b != ' ' && b != '\t' && b != '\n' && b != '\v' && b != '\f' && b != '\r' {
			break
		}
		i++
	}
	if i >= len(s) {
		return "", "", false
	}
	f0Start := i
	for i < len(s) {
		b := s[i]
		if b >= 0x80 {
			f := strings.Fields(s[f0Start:])
			if len(f) < 2 {
				return "", "", false
			}
			return f[0], f[1], true
		}
		if b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r' {
			break
		}
		i++
	}
	f0 := s[f0Start:i]
	for i < len(s) {
		b := s[i]
		if b >= 0x80 {
			f := strings.Fields(s[i:])
			if len(f) < 1 {
				return "", "", false
			}
			return f0, f[0], true
		}
		if b != ' ' && b != '\t' && b != '\n' && b != '\v' && b != '\f' && b != '\r' {
			break
		}
		i++
	}
	if i >= len(s) {
		return "", "", false
	}
	f1Start := i
	for i < len(s) {
		b := s[i]
		if b >= 0x80 {
			f := strings.Fields(s[f1Start:])
			if len(f) < 1 {
				return "", "", false
			}
			return f0, f[0], true
		}
		if b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r' {
			break
		}
		i++
	}
	return f0, s[f1Start:i], true
}

func parsePiModelList(raw string) []string {
	cleaned := stripANSISequences(raw)
	if cleaned == "" {
		return nil
	}
	// First scan for a "provider model" header; if found, parse only rows after it.
	// Otherwise fall back to skipping the very first line.
	dataStart := -1
	offset := 0
	for rem := cleaned; ; {
		var line string
		nextOffset := len(cleaned)
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			line, rem = rem[:nl], rem[nl+1:]
			nextOffset = offset + nl + 1
		} else {
			line, rem = rem, ""
		}
		if f0, f1, ok := firstTwoFields(line); ok && strings.EqualFold(f0, "provider") && strings.EqualFold(f1, "model") {
			dataStart = nextOffset
			break
		}
		if rem == "" {
			break
		}
		offset = nextOffset
	}
	var rem string
	if dataStart >= 0 {
		if dataStart >= len(cleaned) {
			return nil
		}
		rem = cleaned[dataStart:]
	} else {
		nl := strings.IndexByte(cleaned, '\n')
		if nl < 0 || nl+1 >= len(cleaned) {
			return nil
		}
		rem = cleaned[nl+1:]
	}
	var (
		seen map[string]struct{}
		list []string
	)
	for rem != "" {
		var line string
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			line, rem = rem[:nl], rem[nl+1:]
		} else {
			line, rem = rem, ""
		}
		prov, model, ok := firstTwoFields(line)
		if !ok {
			continue
		}
		if strings.HasSuffix(prov, ":") || strings.Trim(prov, "-─═") == "" {
			continue
		}
		if strings.EqualFold(prov, "provider") && strings.EqualFold(model, "model") {
			continue
		}
		id := prov + "/" + model
		if seen == nil {
			seen = make(map[string]struct{}, 16)
			list = make([]string, 0, 16)
		} else if _, dup := seen[id]; dup {
			continue
		}
		seen[id], list = struct{}{}, append(list, id)
	}
	return list
}
func stripANSISequences(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < '@' || s[j] > '~') {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
func (h *PiHarness) Close() { h.pool.close() }
func (h *PiHarness) Reload() {
	h.pool.clear()
	h.modelsMu.Lock()
	h.models, h.modelNames, h.modelsMeta = nil, nil, binaryProbeMeta{}
	h.modelsMu.Unlock()
}
func (h *PiHarness) drop(botID string, p *piProc) { h.pool.drop(botID, p) }
func (h *PiHarness) CleanupSession(_ context.Context, sessionID string) error {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return nil
	}
	for _, p := range h.pool.popMatching(func(p *piProc) bool { return p.sessionID == sessionID }) {
		p.kill()
	}
	return nil
}
func (h *PiHarness) effectiveBinary() string {
	if bin, ok := h.resolveBinary(); ok {
		return bin
	}
	if strings.TrimSpace(h.binary) != "" {
		return h.binary
	}
	return envOr("PI_BIN", "pi")
}
func (h *PiHarness) resolveSessionDir(opts RunOptions) string {
	if opts.ProbeMode {
		return filepath.Join(opts.Bot.Workspace, ".pi-sessions")
	}
	if override := lookupConfigDirOverride([]string{"PI_CODING_AGENT_SESSION_DIR"}, opts); override != "" {
		return override
	}
	if agentOverride := lookupConfigDirOverride([]string{"PI_CODING_AGENT_DIR"}, opts); agentOverride != "" {
		return filepath.Join(agentOverride, "sessions")
	}
	return filepath.Join(effectiveHarnessStateDir(h.stateDir, "pi"), "sessions")
}

func piSessionScan(sessionDir, sid string) (hasAnyJSONL bool, foundSID bool) {
	if sessionDir == "" {
		return false, false
	}
	if sid != "" {
		if info, err := os.Stat(filepath.Join(sessionDir, sid+".jsonl")); err == nil && !info.IsDir() {
			return true, true
		}
	}
	entries, err := os.ReadDir(sessionDir)
	if err != nil {
		return false, false
	}
	checkName := func(name string) {
		if !strings.HasSuffix(name, ".jsonl") {
			return
		}
		hasAnyJSONL = true
		if sid != "" && (name == sid+".jsonl" || strings.Contains(name, sid)) {
			foundSID = true
		}
	}
	for _, ent := range entries {
		if ent.IsDir() {
			subEntries, serr := os.ReadDir(filepath.Join(sessionDir, ent.Name()))
			if serr != nil {
				continue
			}
			for _, sub := range subEntries {
				if !sub.IsDir() {
					checkName(sub.Name())
				}
				if hasAnyJSONL && (sid == "" || foundSID) {
					return hasAnyJSONL, foundSID
				}
			}
			continue
		}
		checkName(ent.Name())
		if hasAnyJSONL && (sid == "" || foundSID) {
			return hasAnyJSONL, foundSID
		}
	}
	return hasAnyJSONL, foundSID
}

func (h *PiHarness) HasRuntimeSession(bot config.BotConfig, sessionID string) bool {
	if h == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	if h.pool.has(bot.ID, func(p *piProc) bool { return p.sessionID == sid }) {
		return true
	}
	sessDir := h.resolveSessionDir(RunOptions{Bot: bot})
	if sessDir == "" {
		return true
	}
	_, found := piSessionScan(sessDir, sid)
	return found
}

func (h *PiHarness) proc(opts RunOptions, sessionID string) (*piProc, func(), poolAcquireInfo, error) {
	bot, bin, envFP := opts.Bot, h.effectiveBinary(), computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)
	reqModel, reqAgent, permMode := strings.TrimSpace(bot.Model), strings.TrimSpace(bot.Agent), EffectivePermissionMode(opts)
	appendPromptDigest := stringDigest(effectivePiAppendSystemPrompt(opts))
	hostAuthFP := piHostAuthFingerprint(piAgentDir(opts))
	return h.pool.acquireObserved(bot.ID, func(p *piProc) (bool, string, string) {
		if p.binary != bin {
			return false, "binary_changed", ""
		}
		if p.workspace != bot.Workspace {
			return false, "workspace_changed", ""
		}
		if sessionID == "" || p.sessionID != sessionID {
			return false, "session_changed", ""
		}
		if p.permissionMode != permMode {
			return false, "permission_mode_changed", ""
		}
		if p.agent != reqAgent {
			return false, "agent_changed", ""
		}
		if reqModel == "" && strings.TrimSpace(p.model) != "" {
			return false, "model_reset", ""
		}
		if p.appendSystemPromptDigest != appendPromptDigest {
			return false, "system_prompt_changed", ""
		}
		if p.hostAuthFP != hostAuthFP {
			return false, "host_auth_changed", ""
		}
		if p.envFP.Digest != envFP.Digest {
			return false, "pool_env_digest_changed", strings.Join(diffPoolEnvFingerprint(p.envFP, envFP), ",")
		}
		return true, "", ""
	},
		func() (*piProc, error) { return h.startProc(bin, opts, sessionID, false) },
	)
}
func (h *PiHarness) startProc(bin string, opts RunOptions, sessionID string, ephemeral bool) (*piProc, error) {
	bot, avoidMutation, ephemeralStrict, strict, textOnly := opts.Bot, shouldAvoidWorkspaceMutation(opts), isEphemeralStrictIsolation(opts), isStrictHarnessIsolation(opts), opts.isTextOnly()
	permMode := EffectivePermissionMode(opts)
	if !ephemeral && !opts.ProbeMode && strings.TrimSpace(opts.SessionID) != "" {
		if sessDir := h.resolveSessionDir(opts); sessDir != "" {
			if _, found := piSessionScan(sessDir, sessionID); !found {
				return nil, WrapSessionResumeUnavailable("pi", sessionID, "file_not_found", nil)
			}
		}
	}
	var isoAgentDir, isoSessionDir, tempDir string
	if ephemeralStrict || !textOnly {
		var removeIsoDir bool
		var err error
		if isoAgentDir, isoSessionDir, removeIsoDir, err = buildIsolatedPiAgentDir(opts, ephemeral, strict, h.stateDir); err != nil {
			return nil, err
		}
		if removeIsoDir {
			tempDir = isoAgentDir
		}
	} else if !avoidMutation {
		if err := h.writePiMCPConfig(bot.Workspace, opts); err != nil {
			return nil, err
		}
	}
	if !ephemeral && !opts.ProbeMode && isoSessionDir == "" && lookupConfigDirOverride([]string{"PI_CODING_AGENT_SESSION_DIR", "PI_CODING_AGENT_DIR"}, opts) == "" {
		if sessDir := h.resolveSessionDir(opts); sessDir != "" {
			if err := os.MkdirAll(sessDir, 0o700); err == nil {
				isoSessionDir = sessDir
			}
		}
	}
	role := strings.TrimSpace(opts.MCPEnv["PEBBLE_MCP_ROLE"])
	if role == "" {
		role = strings.TrimSpace(opts.ExtraEnv["PEBBLE_MCP_ROLE"])
	}
	suppressProjectApprove, args := isoAgentDir != "" && (ephemeralStrict || role == "computer_use" || piWorkspaceDefinesPebbleMCP(bot.Workspace)), []string{"--mode", "rpc"}
	if opts.ProbeMode {
		args = append(args, "--no-tools", "--no-mcp", "--session-dir", filepath.Join(bot.Workspace, ".pi-sessions"))
	} else if opts.TextOnly {
		args = append(args, "--no-tools", "--no-mcp")
	} else if suppressProjectApprove {
		args = append(args, "--no-approve")
	} else {
		args = append(args, "--approve")
	}
	if !textOnly && permMode != config.PermissionModeAuto {
		extDir := isoAgentDir
		if extDir == "" {
			if !ephemeral && !opts.ProbeMode {
				extDir = filepath.Join(effectiveHarnessStateDir(h.stateDir, "pi"), "extensions")
				if mkErr := os.MkdirAll(extDir, 0o700); mkErr != nil {
					if tempDir != "" {
						_ = os.RemoveAll(tempDir)
					}
					return nil, fmt.Errorf("create pi permission extension dir: %w", mkErr)
				}
				_ = os.Chmod(extDir, 0o700)
			} else {
				var mkErr error
				if extDir, mkErr = os.MkdirTemp("", "pebble-pi-perm-*"); mkErr != nil {
					return nil, fmt.Errorf("create pi permission extension dir: %w", mkErr)
				}
				_ = os.Chmod(extDir, 0o700)
				tempDir = extDir
			}
		}
		extPath := filepath.Join(extDir, "pebble-permission-gate.js")
		if wErr := writeFileIfChanged(extPath, []byte(piPermGateExtensionJS), 0o600); wErr != nil {
			if tempDir != "" {
				_ = os.RemoveAll(tempDir)
			}
			return nil, fmt.Errorf("write pi permission extension: %w", wErr)
		}
		args = append(args, "--extension", extPath)
	}
	if ephemeral {
		args = append(args, "--no-session")
	} else {
		if !opts.ProbeMode && isoSessionDir != "" {
			args = append(args, "--session-dir", isoSessionDir)
		}
		args = append(args, "--session-id", sessionID)
	}
	modelArg, thinkingLevel := splitPiModelThinking(bot.Model)
	if thinkingLevel == "" {
		thinkingLevel = strings.ToLower(modelOptionValue(bot.ModelOptions, ModelOptionIDEffort, ModelOptionIDThoughtLevel))
	}
	if modelArg != "" {
		args = append(args, "--model", modelArg)
	}
	if thinkingLevel != "" {
		args = append(args, "--thinking", thinkingLevel)
	}
	reqAgent := strings.TrimSpace(bot.Agent)
	appendPrompt := effectivePiAppendSystemPrompt(opts)
	if appendPrompt != "" {
		args = append(args, "--append-system-prompt", appendPrompt)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = bot.Workspace
	env := setEnvVar(procEnv(cmd, opts), "PWD", bot.Workspace)
	if isoAgentDir != "" {
		env = setEnvVar(env, "PI_CODING_AGENT_DIR", isoAgentDir)
	}
	cmd.Env = env
	lp, err := startLineProc(cmd)
	if err != nil {
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		return nil, err
	}
	return &piProc{lineProc: lp, binary: bin, workspace: bot.Workspace, model: bot.Model, thinkingLevel: thinkingLevel, agent: reqAgent, sessionID: sessionID, permissionMode: permMode, appendSystemPromptDigest: stringDigest(appendPrompt), hostAuthFP: piHostAuthFingerprint(piAgentDir(opts)), envFP: computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP), tempDir: tempDir}, nil
}
func piAgentDir(opts RunOptions) string {
	if dir := lookupEnvMaps("PI_CODING_AGENT_DIR", opts.ExtraEnv, opts.Bot.Env); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".pi", "agent")
	}
	return ""
}
func piWorkspaceDefinesPebbleMCP(workspace string) bool {
	if workspace = strings.TrimSpace(workspace); workspace == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(workspace, ".pi", "mcp.json"))
	if err != nil || len(raw) == 0 {
		return false
	}
	var doc struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	return doc.MCPServers[config.MCPServerName] != nil || doc.MCPServers[config.LegacyMCPServerName] != nil
}
type piIsoDirCacheEntry struct {
	botID, botWS, role, stateDir, baseAgentDir string
	strict                                     bool
	out                                        string
}

var piIsoDirCache [64]atomic.Pointer[piIsoDirCacheEntry]

func piDeterministicIsoAgentDir(opts RunOptions, strict bool, stateDir, baseAgentDir string) string {
	role := strings.TrimSpace(opts.MCPEnv["PEBBLE_MCP_ROLE"])
	if role == "" {
		role = strings.TrimSpace(opts.ExtraEnv["PEBBLE_MCP_ROLE"])
	}
	var kh uint32 = 2166136261
	if strict {
		kh ^= 1
		kh *= 16777619
	}
	kh = fastHashHarnessStr(kh, opts.Bot.ID)
	kh = fastHashHarnessStr(kh, opts.Bot.Workspace)
	kh = fastHashHarnessStr(kh, role)
	kh = fastHashHarnessStr(kh, stateDir)
	kh = fastHashHarnessStr(kh, baseAgentDir)
	slot := kh & 63
	if e := piIsoDirCache[slot].Load(); e != nil &&
		e.strict == strict &&
		e.botID == opts.Bot.ID &&
		e.botWS == opts.Bot.Workspace &&
		e.role == role &&
		e.stateDir == stateDir &&
		e.baseAgentDir == baseAgentDir {
		return e.out
	}
	botID := strings.TrimSpace(opts.Bot.ID)
	botWS := filepath.Clean(strings.TrimSpace(opts.Bot.Workspace))
	var stackBuf [256]byte
	buf := stackBuf[:0]
	buf = append(buf, botID...)
	buf = append(buf, 0)
	buf = append(buf, botWS...)
	buf = append(buf, 0)
	if strict {
		buf = append(buf, "true"...)
	} else {
		buf = append(buf, "false"...)
	}
	buf = append(buf, 0)
	buf = append(buf, role...)
	buf = append(buf, 0)
	buf = append(buf, baseAgentDir...)
	sum := sha256.Sum256(buf)
	var hexBuf [16]byte
	hex.Encode(hexBuf[:], sum[:8])
	out := filepath.Join(effectiveHarnessStateDir(stateDir, "pi"), "iso", string(hexBuf[:]))
	piIsoDirCache[slot].Store(&piIsoDirCacheEntry{
		botID:        opts.Bot.ID,
		botWS:        opts.Bot.Workspace,
		role:         role,
		stateDir:     stateDir,
		baseAgentDir: baseAgentDir,
		strict:       strict,
		out:          out,
	})
	return out
}
func buildIsolatedPiAgentDir(opts RunOptions, ephemeral, strict bool, stateDir string) (tmpDir, sessionDir string, removeDir bool, err error) {
	baseAgentDir, hasSessionsLink := piAgentDir(opts), false
	if !ephemeral && !opts.ProbeMode {
		removeDir = opts.NoPool
		tmpDir = piDeterministicIsoAgentDir(opts, strict, stateDir, baseAgentDir)
		if err = os.MkdirAll(tmpDir, 0o700); err != nil {
			return "", "", false, fmt.Errorf("create isolated pi agent dir: %w", err)
		}
		if chmodErr := os.Chmod(tmpDir, 0o700); chmodErr != nil {
			if removeDir {
				_ = os.RemoveAll(tmpDir)
			}
			return "", "", false, chmodErr
		}
	} else {
		removeDir = true
		if tmpDir, err = os.MkdirTemp("", "pebble-pi-iso-*"); err != nil {
			return "", "", false, fmt.Errorf("create isolated pi agent dir: %w", err)
		}
		if chmodErr := os.Chmod(tmpDir, 0o700); chmodErr != nil {
			_ = os.RemoveAll(tmpDir)
			return "", "", false, chmodErr
		}
	}
	cleanupOnErr := func() {
		if removeDir {
			_ = os.RemoveAll(tmpDir)
		}
	}
	if baseAgentDir != "" {
		isolationMu.Lock()
		if strict {
			syncAuthFile(filepath.Join(baseAgentDir, "auth.json"), filepath.Join(tmpDir, "auth.json"))
			ensureSymlinkOrCopy(filepath.Join(baseAgentDir, "models.json"), filepath.Join(tmpDir, "models.json"))
		} else if entries, rerr := os.ReadDir(baseAgentDir); rerr == nil {
			for _, ent := range entries {
				name := ent.Name()
				if name == "mcp.json" || strings.HasSuffix(strings.ToLower(name), authHostFPSidecarSuffix) {
					continue
				}
				src, dst := filepath.Join(baseAgentDir, name), filepath.Join(tmpDir, name)
				if low := strings.ToLower(name); !ent.IsDir() && (strings.Contains(low, "auth") || strings.Contains(low, "cred") || strings.Contains(low, "token")) {
					syncAuthFile(src, dst)
					continue
				}
				if existingTarget, lerr := os.Readlink(dst); lerr == nil && existingTarget == src {
					if name == "sessions" {
						hasSessionsLink = true
					}
					continue
				}
				if serr := os.Symlink(src, dst); serr == nil && name == "sessions" {
					hasSessionsLink = true
				}
			}
		}
		isolationMu.Unlock()
	}
	if !ephemeral && !opts.ProbeMode && !hasSessionsLink {
		if lookupEnvMaps("PI_CODING_AGENT_SESSION_DIR", opts.ExtraEnv, opts.Bot.Env) == "" && strings.TrimSpace(os.Getenv("PI_CODING_AGENT_SESSION_DIR")) == "" {
			if lookupEnvMaps("PI_CODING_AGENT_DIR", opts.ExtraEnv, opts.Bot.Env) == "" && strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")) == "" {
				sessDir := filepath.Join(effectiveHarnessStateDir(stateDir, "pi"), "sessions")
				if mkErr := os.MkdirAll(sessDir, 0o700); mkErr == nil {
					sessionDir = sessDir
				}
			} else if baseAgentDir != "" {
				sessionDir = filepath.Join(baseAgentDir, "sessions")
			}
		}
	}
	role := strings.TrimSpace(opts.MCPEnv["PEBBLE_MCP_ROLE"])
	if role == "" {
		role = strings.TrimSpace(opts.ExtraEnv["PEBBLE_MCP_ROLE"])
	}
	doc, servers := map[string]any{}, map[string]any{}
	if mergeMCPFile := func(path string) {
		if path == "" {
			return
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil || len(raw) == 0 {
			return
		}
		var src map[string]any
		if json.Unmarshal(raw, &src) != nil {
			return
		}
		for k, v := range src {
			if k == "mcpServers" {
				continue
			}
			if _, exists := doc[k]; !exists {
				doc[k] = v
			}
		}
		if srcServers, ok := src["mcpServers"].(map[string]any); ok {
			for k, v := range srcServers {
				if k == config.MCPServerName || k == config.LegacyMCPServerName {
					continue
				}
				servers[k] = v
			}
		}
	}; !isEphemeralStrictIsolation(opts) && role != "computer_use" {
		if !strict && baseAgentDir != "" {
			mergeMCPFile(filepath.Join(baseAgentDir, "mcp.json"))
		}
		if isExternalWorkspace(opts) {
			mergeMCPFile(filepath.Join(opts.ConfigWorkspace, ".pi", "mcp.json"))
		}
		if opts.Bot.Workspace != "" {
			mergeMCPFile(filepath.Join(opts.Bot.Workspace, ".pi", "mcp.json"))
		}
	}
	if !opts.isTextOnly() && len(opts.MCPCommand) > 0 {
		pebbleSrv := map[string]any{"command": opts.MCPCommand[0], "args": opts.MCPCommand[1:]}
		if mcpEnv := effectiveMCPEnv(opts); len(mcpEnv) > 0 {
			envCopy := make(map[string]string, len(mcpEnv))
			for k, v := range mcpEnv {
				envCopy[k] = v
			}
			pebbleSrv["env"] = envCopy
		}
		servers[config.MCPServerName] = pebbleSrv
	}
	doc["mcpServers"] = servers
	b, merr := json.MarshalIndent(doc, "", "  ")
	if merr != nil {
		cleanupOnErr()
		return "", "", false, merr
	}
	mcpPath := filepath.Join(tmpDir, "mcp.json")
	if werr := writeFileIfChanged(mcpPath, append(b, '\n'), 0o600); werr != nil {
		cleanupOnErr()
		return "", "", false, werr
	}
	if cerr := os.Chmod(mcpPath, 0o600); cerr != nil {
		cleanupOnErr()
		return "", "", false, cerr
	}
	return tmpDir, sessionDir, removeDir, nil
}
func (h *PiHarness) writePiMCPConfig(workspace string, opts RunOptions) error {
	if shouldAvoidWorkspaceMutation(opts) {
		return nil
	}
	return upsertMCPConfig(filepath.Join(workspace, ".pi", "mcp.json"), opts)
}
func (h *PiHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot := opts.Bot
	if resolved := h.resolveLocalModel(opts, bot.Model); resolved != "" && resolved != bot.Model {
		bot.Model = resolved
		opts.Bot.Model = resolved
	}
	var sessionID string
	var p *piProc
	var release func()
	var acqInfo poolAcquireInfo
	var err error
	var unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	if opts.Ephemeral {
		bin := h.effectiveBinary()
		if p, release, acqInfo, err = h.pool.acquireUnpooledObserved(func() (*piProc, error) { return h.startProc(bin, opts, "", true) }); err != nil {
			return nil, err
		}
		defer release()
	} else if opts.NoPool || opts.isTextOnly() {
		bin := h.effectiveBinary()
		if sessionID = opts.SessionID; sessionID == "" {
			sessionID = newUUID()
		}
		if p, release, acqInfo, err = h.pool.acquireUnpooledObserved(func() (*piProc, error) { return h.startProc(bin, opts, sessionID, false) }); err != nil {
			return nil, err
		}
		defer release()
	} else {
		if sessionID = opts.SessionID; sessionID == "" {
			sessionID = newUUID()
		}
		if p, release, acqInfo, err = h.proc(opts, sessionID); err != nil {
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
	initModelArg, _ := splitPiModelThinking(bot.Model)
	initProv, initModel := splitProviderModel(initModelArg)
	partial := &TurnResult{BotID: bot.ID, SessionID: sessionID, Provider: initProv, Model: initModel}
	applyPoolAcquireInfo(partial, opts.SessionID, acqInfo)
	timing := newTurnTimingTracker(started)
	timing.setOnToolState(opts.OnToolState)
	sessionOpenStart := time.Now()
	modelArg, thinkingLevel := splitPiModelThinking(bot.Model)
	if thinkingLevel == "" {
		thinkingLevel = strings.ToLower(modelOptionValue(bot.ModelOptions, ModelOptionIDEffort, ModelOptionIDThoughtLevel))
	}
	prevModelArg, prevModelThinking := splitPiModelThinking(p.model)
	prevThinking := p.thinkingLevel
	if prevThinking == "" {
		prevThinking = prevModelThinking
	}
	if thinkingLevel == "" && prevThinking != "" {
		thinkingLevel = piDefaultThinkingLevel
	}
	modelChanged := bot.Model != "" && modelArg != prevModelArg
	thinkingChanged := thinkingLevel != "" && (modelChanged || thinkingLevel != prevThinking)
	if modelChanged || thinkingChanged || (bot.Model != "" && bot.Model != p.model) {
		if modelChanged {
			provider, id := splitModel(modelArg)
			setEvt, err := h.call(ctx, p, map[string]any{"type": "set_model", "provider": provider, "modelId": id})
			if err != nil {
				dropProc()
				p.waitDone(200 * time.Millisecond)
				if ctx.Err() != nil {
					return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
				}
				var stderr string
				if p.lineProc != nil && p.lineProc.stderr != nil {
					stderr = strings.TrimSpace(p.lineProc.stderr.String())
				}
				h.modelsMu.Lock()
				catalogEmpty := len(h.models) == 0
				h.modelsMu.Unlock()
				enriched := enrichACPSetModelError("pi", bot.ID, bot.Model, err, catalogEmpty, false, stderr, "", opts.RedactSecrets)
				var catErr *acpTransientCatalogError
				if errors.As(enriched, &catErr) {
					return partial, enriched
				}
				return partial, fmt.Errorf("pi set_model %q: %w", bot.Model, enriched)
			}
			p.contextWindow, p.stateChecked = 0, false
			if setEvt != nil {
				var m struct {
					ContextWindow int `json:"contextWindow"`
				}
				if json.Unmarshal(setEvt.Data.Raw, &m) == nil && m.ContextWindow > 0 {
					p.contextWindow, p.stateChecked = m.ContextWindow, true
				}
			}
		}
		if thinkingChanged {
			if _, err := h.call(ctx, p, map[string]any{"type": "set_thinking_level", "level": thinkingLevel}); err != nil {
				dropProc()
				if ctx.Err() != nil {
					return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
				}
				return partial, fmt.Errorf("pi set_thinking_level %q for model %q: %w", thinkingLevel, bot.Model, err)
			}
			p.thinkingLevel = thinkingLevel
		}
		if bot.Model != "" {
			p.model = bot.Model
		}
	}
	h.mu.Lock()
	_, hasCachedCmds := h.commands[bot.ID]
	h.mu.Unlock()
	if !hasCachedCmds && !opts.Ephemeral {
		if evt, err := h.call(ctx, p, map[string]any{"type": "get_commands"}); err != nil {
			if !isPiRPCError(err) {
				dropProc()
				if ctx.Err() != nil {
					return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
				}
				return partial, fmt.Errorf("pi get_commands for bot %q: %w", bot.ID, err)
			}
		} else if evt != nil {
			var list []SlashCommand
			for _, c := range evt.Data.Commands {
				src := zzPick(c.Source == "skill", "skill", "harness")
				list = append(list, SlashCommand{Name: c.Name, Description: c.Description, Source: src})
			}
			h.mu.Lock()
			if h.commands == nil {
				h.commands = make(map[string][]SlashCommand)
			}
			h.commands[bot.ID] = list
			h.mu.Unlock()
		}
	}
	if !p.stateChecked && !opts.Ephemeral {
		if stateEvt, err := h.call(ctx, p, map[string]any{"type": "get_state"}); err != nil {
			if !isPiRPCError(err) {
				dropProc()
				if ctx.Err() != nil {
					return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
				}
				return partial, fmt.Errorf("pi get_state for bot %q: %w", bot.ID, err)
			}
			p.stateChecked = true
		} else {
			if p.stateChecked = true; stateEvt != nil {
				var st struct {
					Model *struct {
						ContextWindow int `json:"contextWindow"`
					} `json:"model"`
				}
				if json.Unmarshal(stateEvt.Data.Raw, &st) == nil && st.Model != nil && st.Model.ContextWindow > 0 {
					p.contextWindow = st.Model.ContextWindow
				}
			}
		}
	}
	if sessionOpenMs := time.Since(sessionOpenStart).Milliseconds(); sessionOpenMs > 0 {
		ensureTurnTiming(partial).SessionOpenMs = sessionOpenMs
	}
	if cmdName, cmdArgs, ok := ParseSlashCommand(opts.Prompt); ok && strings.EqualFold(cmdName, "compact") {
		req := map[string]any{"type": "compact"}
		if cmdArgs != "" {
			req["customInstructions"] = cmdArgs
		}
		evt, err := h.call(ctx, p, req)
		if err != nil {
			dropProc()
			if ctx.Err() != nil {
				return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			return partial, fmt.Errorf("pi compact for bot %q: %w", bot.ID, err)
		}
		text := "Session context compacted."
		if evt != nil && strings.TrimSpace(evt.Data.Summary) != "" {
			text = strings.TrimSpace(evt.Data.Summary)
		}
		usage := Usage{ContextWindowTokens: p.contextWindow}
		if usage.ContextWindowTokens == 0 {
			if stats, statsErr := h.call(ctx, p, map[string]any{"type": "get_session_stats"}); statsErr != nil {
				if !isPiRPCError(statsErr) {
					dropProc()
				}
			} else if stats != nil {
				var cu struct {
					ContextUsage *struct {
						ContextWindow *int `json:"contextWindow"`
					} `json:"contextUsage"`
				}
				if json.Unmarshal(stats.Data.Raw, &cu) == nil && cu.ContextUsage != nil && cu.ContextUsage.ContextWindow != nil && *cu.ContextUsage.ContextWindow > 0 {
					usage.ContextWindowTokens = *cu.ContextUsage.ContextWindow
					p.contextWindow = usage.ContextWindowTokens
				}
			}
		}
		timing.applyTo(ctx, partial)
		return finish(partial, text, usage, started), nil
	}
	caps := h.MediaCapabilities()
	promptText := AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps)
	promptReq := map[string]any{"type": "prompt", "message": promptText}
	var piImages []map[string]any
	for _, img := range readImageAttachmentsWithCaps(opts.Attachments, caps) {
		piImages = append(piImages, map[string]any{"type": "image", "data": img.DataB64, "mimeType": img.MimeType})
	}
	if len(piImages) > 0 {
		promptReq["images"] = piImages
	}
	firstRespDur := h.effectiveFirstResponseTimeout(ctx)
	promptCtx := ctx
	var promptCancel context.CancelFunc
	if firstRespDur > 0 {
		promptCtx, promptCancel = context.WithTimeout(ctx, firstRespDur)
	}
	_, promptErr := h.call(promptCtx, p, promptReq)
	promptTimedOut := promptErr != nil && ctx.Err() == nil && promptCtx.Err() == context.DeadlineExceeded
	if promptCancel != nil {
		promptCancel()
	}
	if promptErr != nil {
		if errors.Is(promptErr, errPiCommandHandled) {
			timing.applyTo(ctx, partial)
			return finish(partial, "Command executed.", Usage{}, started), nil
		}
		timeoutModel := cmp.Or(strings.TrimSpace(p.model), strings.TrimSpace(bot.Model))
		dropProc()
		if promptTimedOut {
			p.waitDone(200 * time.Millisecond)
			stderrSnap := p.stderr.String()
			logPiFirstResponseTimeoutDiagnostic(bot.ID, p.sessionID, "prompt_ack", timeoutModel, started, "", stderrSnap, opts.RedactSecrets)
			timing.applyTo(ctx, partial)
			return partial, piFirstResponseTimeoutErr(bot.ID, firstRespDur, "prompt_ack", timeoutModel, "", stderrSnap, opts.RedactSecrets)
		}
		if ctx.Err() != nil {
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return partial, fmt.Errorf("pi failed for bot %q: %w", bot.ID, promptErr)
	}
	var texts []string
	var streamedText, needTextBreak bool
	var usage Usage
	var lastErr string
	var openToolCount int
	var steerTracker steerReadTracker
	interrupted := false
	var abortDeadline <-chan time.Time
	var formMu sync.Mutex
	activeForms := make(map[string]*activePermEntry)
	cancelAllForms := func() {
		formMu.Lock()
		for id, entry := range activeForms {
			entry.cancel()
			delete(activeForms, id)
		}
		formMu.Unlock()
	}
	defer cancelAllForms()
	steerCh := opts.SteerCh
	if opts.isTextOnly() {
		steerCh = nil
	}
	type piPendingSteer struct {
		ch       chan error
		deadline time.Time
	}
	pendingSteers := make(map[string]piPendingSteer)
	var (
		steerTimer *time.Timer
		steerExpCh <-chan time.Time
	)
	stopSteerTimer := func() {
		if steerTimer != nil {
			if !steerTimer.Stop() {
				select {
				case <-steerTimer.C:
				default:
				}
			}
			steerTimer, steerExpCh = nil, nil
		}
	}
	defer stopSteerTimer()
	refreshSteerTimer := func() {
		var earliest time.Time
		for _, ps := range pendingSteers {
			if earliest.IsZero() || ps.deadline.Before(earliest) {
				earliest = ps.deadline
			}
		}
		if earliest.IsZero() {
			stopSteerTimer()
			return
		}
		wait := time.Until(earliest)
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		if steerTimer == nil {
			steerTimer = time.NewTimer(wait)
			steerExpCh = steerTimer.C
		} else {
			if !steerTimer.Stop() {
				select {
				case <-steerTimer.C:
				default:
				}
			}
			steerTimer.Reset(wait)
			steerExpCh = steerTimer.C
		}
	}
	failPendingSteers := func(err error) {
		for id, ps := range pendingSteers {
			if ps.ch != nil {
				select {
				case ps.ch <- err:
				default:
				}
			}
			delete(pendingSteers, id)
		}
		stopSteerTimer()
	}
	defer failPendingSteers(ErrSteerTurnInactive)
	var firstRespTimer *time.Timer
	var firstRespCh <-chan time.Time
	if firstRespDur > 0 {
		firstRespTimer = time.NewTimer(firstRespDur)
		firstRespCh = firstRespTimer.C
		defer firstRespTimer.Stop()
	}
	clearFirstRespTimer := func() {
		if firstRespTimer != nil {
			if !firstRespTimer.Stop() {
				select {
				case <-firstRespTimer.C:
				default:
				}
			}
			firstRespTimer = nil
			firstRespCh = nil
		}
	}
	for {
		select {
		case <-firstRespCh:
			clearFirstRespTimer()
			timeoutModel := cmp.Or(strings.TrimSpace(p.model), strings.TrimSpace(bot.Model))
			partial.Text = lastNonEmptyText(texts)
			dropProc()
			p.waitDone(200 * time.Millisecond)
			stderrSnap := p.stderr.String()
			logPiFirstResponseTimeoutDiagnostic(bot.ID, p.sessionID, "first_event", timeoutModel, started, lastErr, stderrSnap, opts.RedactSecrets)
			timing.applyTo(ctx, partial)
			return partial, piFirstResponseTimeoutErr(bot.ID, firstRespDur, "first_event", timeoutModel, lastErr, stderrSnap, opts.RedactSecrets)
		case <-ctxDone(ctx, interrupted):
			interrupted, steerCh = true, nil
			failPendingSteers(ErrSteerTurnInactive)
			cancelAllForms()
			if err := p.send(map[string]any{"type": "abort"}); err != nil {
				partial.Text = lastNonEmptyText(texts)
				dropProc()
				timing.applyTo(ctx, partial)
				if lastErr != "" {
					return partial, &InterruptedAfterError{Cause: fmt.Sprintf("pi interrupted after error for bot %q: %s", bot.ID, lastErr)}
				}
				return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			abortDeadline = time.After(10 * time.Second)
		case <-abortDeadline:
			partial.Text = lastNonEmptyText(texts)
			dropProc()
			timing.applyTo(ctx, partial)
			if lastErr != "" {
				return partial, &InterruptedAfterError{Cause: fmt.Sprintf("pi interrupted after error for bot %q: %s", bot.ID, lastErr)}
			}
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		case <-steerExpCh:
			steerTimer, steerExpCh = nil, nil
			now := time.Now()
			for id, ps := range pendingSteers {
				if !now.Before(ps.deadline) {
					delete(pendingSteers, id)
					if ps.ch != nil {
						select {
						case ps.ch <- ErrSteerTurnInactive:
						default:
						}
					}
				}
			}
			refreshSteerTimer()
		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			if interrupted {
				if req.ResultCh != nil {
					select {
					case req.ResultCh <- ErrSteerTurnInactive:
					default:
					}
				}
				continue
			}
			p.seq++
			reqID := fmt.Sprintf("hub-steer-%d", p.seq)
			steerMsg := map[string]any{"id": reqID, "type": "steer", "message": AppendAttachmentContextWithCaps(req.Prompt, req.Attachments, caps)}
			var sImgs []map[string]any
			for _, img := range readImageAttachmentsWithCaps(req.Attachments, caps) {
				sImgs = append(sImgs, map[string]any{"type": "image", "data": img.DataB64, "mimeType": img.MimeType})
			}
			if len(sImgs) > 0 {
				steerMsg["images"] = sImgs
			}
			if sendErr := p.send(steerMsg); sendErr != nil {
				if req.ResultCh != nil {
					select {
					case req.ResultCh <- sendErr:
					default:
					}
				}
				continue
			}
			pendingSteers[reqID] = piPendingSteer{ch: req.ResultCh, deadline: time.Now().Add(h.effectiveSteerTimeout())}
			refreshSteerTimer()
		case line, ok := <-p.lines:
			if !ok {
				partial.Text = lastNonEmptyText(texts)
				dropProc()
				timing.applyTo(ctx, partial)
				return partial, fmt.Errorf("pi failed for bot %q: %s", bot.ID, p.exitDetail())
			}
			if isThought, delta, fastOK := decodePiStreamDelta(line); fastOK {
				if delta != "" {
					clearFirstRespTimer()
					timing.markFirstEvent()
					steerTracker.onAgentActivity("", opts.OnSteerConsumed)
					if !isThought {
						if streamedText = true; needTextBreak {
							if needTextBreak = false; opts.OnTextBreak != nil {
								opts.OnTextBreak()
							}
						}
						if opts.OnText != nil {
							opts.OnText(delta)
						}
					} else if opts.OnThought != nil {
						opts.OnThought(delta)
					}
				}
				continue
			}
			var evt piEvent
			if json.Unmarshal(line, &evt) != nil {
				continue
			}
			switch evt.Type {
			case "response":
				if ps, exists := pendingSteers[evt.ID]; exists {
					delete(pendingSteers, evt.ID)
					refreshSteerTimer()
					if evt.Success {
						if len(texts) > 0 || streamedText {
							needTextBreak = true
						}
						var openIDs []string
						for i := 0; i < openToolCount; i++ {
							openIDs = append(openIDs, fmt.Sprintf("t%d", i))
						}
						steerTracker.begin(openIDs, "")
						if ps.ch != nil {
							select {
							case ps.ch <- nil:
							default:
							}
						}
					} else if ps.ch != nil {
						msg := strings.TrimSpace(evt.Error)
						if msg == "" {
							msg = "steer rejected"
						}
						select {
						case ps.ch <- fmt.Errorf("pi steer rejected: %s", msg):
						default:
						}
					}
				}
			case "message_start":
				var m piEventMessage
				if len(evt.Message) > 0 && json.Unmarshal(evt.Message, &m) == nil && m.Role == "user" {
					steerTracker.confirmConsumed(opts.OnSteerConsumed)
				}
			case "message_update":
				if evt.AME != nil && evt.AME.Delta != "" {
					switch evt.AME.Type {
					case "text_delta":
						clearFirstRespTimer()
						timing.markFirstEvent()
						steerTracker.onAgentActivity("", opts.OnSteerConsumed)
						if streamedText = true; needTextBreak {
							if needTextBreak = false; opts.OnTextBreak != nil {
								opts.OnTextBreak()
							}
						}
						if opts.OnText != nil {
							opts.OnText(evt.AME.Delta)
						}
					case "thinking_delta", "reasoning_delta":
						clearFirstRespTimer()
						timing.markFirstEvent()
						steerTracker.onAgentActivity("", opts.OnSteerConsumed)
						if opts.OnThought != nil {
							opts.OnThought(evt.AME.Delta)
						}
					}
				}
			case "tool_execution_start":
				clearFirstRespTimer()
				name := NormalizeToolDisplayName(evt.ToolName)
				timing.onToolStartNamed(evt.ToolCallID, name)
				steerTracker.onAgentActivity("", opts.OnSteerConsumed)
				openToolCount++
				if len(texts) > 0 || streamedText {
					needTextBreak = true
				}
				if name != "" {
					partial.Tools = append(partial.Tools, name)
					if opts.OnToolUse != nil {
						opts.OnToolUse(name)
					}
				}
			case "tool_execution_update":
				TouchTurnTimeout(ctx)
				timing.onToolUpdate(NormalizeToolDisplayName(evt.ToolName))
			case "tool_execution_end":
				TouchTurnTimeout(ctx)
				timing.onToolEnd(evt.ToolCallID)
				if openToolCount > 0 {
					openToolCount--
				}
				if openToolCount == 0 {
					steerTracker.markToolClosed("")
				}
			case "plan_update", "todo_update":
				emitPiPlan(evt, opts.OnPlan)
			case "auto_retry_start":
				TouchTurnTimeout(ctx)
				if msg := strings.TrimSpace(evt.ErrorMessage); msg != "" {
					lastErr = msg
				}
			case "auto_retry_end":
				TouchTurnTimeout(ctx)
				if !evt.Success {
					if msg := strings.TrimSpace(evt.FinalError); msg != "" {
						lastErr = msg
					}
				}
			case "message_end":
				TouchTurnTimeout(ctx)
				var m piEventMessage
				if len(evt.Message) == 0 || json.Unmarshal(evt.Message, &m) != nil {
					continue
				}
				if m.Role == "user" {
					steerTracker.confirmConsumed(opts.OnSteerConsumed)
					continue
				}
				if m.Role != "assistant" {
					continue
				}
				steerTracker.markStepBoundary()
				if t := strings.TrimSpace(piText(m.Content)); t != "" {
					clearFirstRespTimer()
					timing.markFirstEvent()
					texts, needTextBreak = append(texts, t), true
				}
				if m.Stop == "error" {
					if msg := strings.TrimSpace(m.ErrMsg); msg != "" {
						lastErr = msg
					} else if lastErr == "" {
						lastErr = "assistant turn failed with stopReason=error"
					}
				} else if m.Stop != "aborted" {
					lastErr = ""
				}
				if prov := strings.TrimSpace(m.Provider); prov != "" {
					partial.Provider = prov
				}
				if mod := strings.TrimSpace(m.Model); mod != "" {
					partial.Model = mod
				}
				if u := m.Usage; u != nil {
					if m.Stop != "error" && m.Stop != "aborted" && (u.Input > 0 || u.CacheRead > 0 || u.CacheWrite > 0) {
						prov, mod := strings.TrimSpace(m.Provider), strings.TrimSpace(m.Model)
						if prov == "" {
							prov = partial.Provider
						}
						if mod == "" {
							mod = partial.Model
						}
						totalTok := u.TotalTokens
						if totalTok <= 0 {
							totalTok = u.Total
						}
						if openCodeTokensInputIncludesCache(prov, mod, totalTok, u.Input, u.Output, u.CacheRead, u.CacheWrite, 0) {
							usage.InputIncludesCache = true
						}
						var cc1h int
						if u.CacheCreation != nil {
							cc1h = u.CacheCreation.Ephemeral1h
						}
						w1h := clampCacheWrite1h(u.CacheWrite, u.CacheWrite1h, u.CacheWrite1hSnake, u.Ephemeral1h, cc1h)
						usage.RecordStepWithCacheTTL(u.Input, u.Output, u.CacheRead, u.CacheWrite, w1h)
						if opts.OnUsage != nil {
							if ctxTok := usage.ContextTokens(); ctxTok > 0 {
								opts.OnUsage(ctxTok, p.contextWindow)
							}
						}
					}
					if u.Cost.Total > 0 {
						usage.CostUSD += u.Cost.Total
					}
				}
			case "extension_ui_request":
				clearFirstRespTimer()
				if evt.Method == "select" && strings.HasPrefix(evt.Title, piPermRequestPrefix) {
					permReq, ok := parsePiPermissionRequest(evt)
					if !ok {
						_ = p.send(map[string]any{"type": "extension_ui_response", "id": evt.ID, "value": "reject:invalid permission request"})
						continue
					}
					pCtx, pCancel := context.WithCancel(ctx)
					reqID, formEntry := evt.ID, &activePermEntry{cancel: pCancel}
					formMu.Lock()
					if prev, exists := activeForms[reqID]; exists {
						prev.cancel()
					}
					activeForms[reqID] = formEntry
					formMu.Unlock()
					go func() {
						defer pCancel()
						defer func() {
							formMu.Lock()
							if activeForms[reqID] == formEntry {
								delete(activeForms, reqID)
							}
							formMu.Unlock()
						}()
						mode := EffectivePermissionMode(opts)
						if mode == config.PermissionModeAuto || IsReadOnlyTool(permReq.Kind, permReq.ToolName) || (mode == config.PermissionModeAsk && p.isToolAllowed(permReq.ToolName)) {
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "value": "allow_once"})
							return
						}
						resp := ResolveApprovalDecision(pCtx, opts, permReq)
						if pCtx.Err() != nil && ctx.Err() == nil || !p.alive() {
							return
						}
						if pCtx.Err() != nil && ctx.Err() != nil {
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "cancelled": true})
							return
						}
						switch resp.Decision {
						case "allow_always":
							p.allowTool(permReq.ToolName)
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "value": "allow_always"})
						case "allow_once":
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "value": "allow_once"})
						case "cancelled":
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "cancelled": true})
						default:
							reason := strings.TrimSpace(resp.Reason)
							if reason == "" {
								reason = "Tool call denied by permission policy"
							}
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "value": "reject:" + reason})
						}
					}()
					continue
				}
				switch evt.Method {
				case "select", "confirm", "input", "editor":
					if opts.OnQuestion == nil {
						_ = p.send(map[string]any{"type": "extension_ui_response", "id": evt.ID, "cancelled": true})
						continue
					}
					req, ok := piQuestionRequest(evt)
					if !ok {
						_ = p.send(map[string]any{"type": "extension_ui_response", "id": evt.ID, "cancelled": true})
						continue
					}
					qCtx, qCancel := context.WithCancel(ctx)
					reqID, method, formEntry := evt.ID, evt.Method, &activePermEntry{cancel: qCancel}
					formMu.Lock()
					if prev, exists := activeForms[reqID]; exists {
						prev.cancel()
					}
					activeForms[reqID] = formEntry
					formMu.Unlock()
					go func() {
						defer qCancel()
						resp, err := opts.OnQuestion(qCtx, req)
						formMu.Lock()
						if activeForms[reqID] == formEntry {
							delete(activeForms, reqID)
						}
						formMu.Unlock()
						if qCtx.Err() != nil && ctx.Err() == nil || !p.alive() {
							return
						}
						if qCtx.Err() != nil && ctx.Err() != nil {
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "cancelled": true})
							return
						}
						if err != nil || resp.Cancelled {
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "cancelled": true})
							return
						}
						val := resp.Answers["value"]
						if method == "confirm" {
							b, _ := val.(bool)
							_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "confirmed": b})
							return
						}
						s := ""
						if val != nil {
							s = fmt.Sprint(val)
						}
						_ = p.send(map[string]any{"type": "extension_ui_response", "id": reqID, "value": s})
					}()
				}
			case "agent_settled":
				if p.contextWindow > 0 && usage.ContextWindowTokens == 0 {
					usage.ContextWindowTokens = p.contextWindow
				}
				timing.applyTo(ctx, partial)
				if partial.Usage = usage; interrupted || evt.Aborted {
					if partial.Text = lastNonEmptyText(texts); lastErr != "" {
						if interrupted {
							return partial, &InterruptedAfterError{Cause: fmt.Sprintf("pi interrupted after error for bot %q: %s", bot.ID, lastErr)}
						}
						return partial, fmt.Errorf("pi aborted after error for bot %q: %s", bot.ID, lastErr)
					}
					return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
				}
				if lastErr != "" {
					partial.Text = lastNonEmptyText(texts)
					return partial, fmt.Errorf("pi failed for bot %q: %s", bot.ID, lastErr)
				}
				return finish(partial, lastNonEmptyText(texts), usage, started), nil
			}
		}
	}
}
func ctxDone(ctx context.Context, sent bool) <-chan struct{} {
	if sent {
		return nil
	}
	return ctx.Done()
}
func (h *PiHarness) call(ctx context.Context, p *piProc, cmd map[string]any) (*piEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.seq++
	id := fmt.Sprintf("hub-%d", p.seq)
	cmd["id"] = id
	if err := p.send(cmd); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok := <-p.lines:
			if !ok {
				return nil, fmt.Errorf("%s", p.exitDetail())
			}
			var evt piEvent
			if json.Unmarshal(line, &evt) != nil || evt.Type != "response" || evt.ID != id {
				continue
			}
			if !evt.Success {
				return nil, &piRPCError{msg: evt.Error}
			}
			if evt.Data.Disposition == "handled" {
				return nil, errPiCommandHandled
			}
			var d struct {
				Data json.RawMessage `json:"data"`
			}
			_ = json.Unmarshal(line, &d)
			evt.Data.Raw = d.Data
			return &evt, nil
		}
	}
}
func piText(raw json.RawMessage) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "")
}
func emitPiPlan(evt piEvent, onPlan func(PlanProgress)) {
	if onPlan == nil {
		return
	}
	items := evt.Plan
	if len(items) == 0 {
		items = evt.Todos
	}
	if len(items) == 0 {
		items = evt.Steps
	}
	if len(items) == 0 {
		return
	}
	var done int
	var current string
	for _, item := range items {
		status := strings.ToLower(strings.TrimSpace(item.Status))
		if item.Completed || status == "completed" || status == "done" {
			done++
			continue
		}
		if current == "" && (status == "in_progress" || status == "in-progress" || status == "running" || status == "active") {
			for _, cand := range []string{item.ActiveForm, item.Content, item.Step, item.Title} {
				if s := strings.TrimSpace(cand); s != "" {
					current = s
					break
				}
			}
		}
	}
	onPlan(PlanProgress{Done: done, Total: len(items), Current: current})
}
func (p *piProc) isToolAllowed(toolName string) bool {
	key := strings.ToLower(strings.TrimSpace(toolName))
	if key == "" {
		return false
	}
	p.permMu.Lock()
	defer p.permMu.Unlock()
	return p.allowedTools[key]
}
func (p *piProc) allowTool(toolName string) {
	key := strings.ToLower(strings.TrimSpace(toolName))
	if key == "" {
		return
	}
	p.permMu.Lock()
	if p.allowedTools == nil {
		p.allowedTools = make(map[string]bool)
	}
	p.allowedTools[key] = true
	p.permMu.Unlock()
}
func parsePiPermissionRequest(evt piEvent) (PermissionRequest, bool) {
	if evt.ID == "" || !strings.HasPrefix(evt.Title, piPermRequestPrefix) {
		return PermissionRequest{}, false
	}
	var payload struct {
		ToolName   string         `json:"toolName"`
		ToolCallID string         `json:"toolCallId"`
		Input      map[string]any `json:"input"`
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(evt.Title, piPermRequestPrefix)), &payload) != nil {
		return PermissionRequest{}, false
	}
	toolName := strings.TrimSpace(payload.ToolName)
	if toolName == "" {
		return PermissionRequest{}, false
	}
	return PermissionRequest{
		ID:       evt.ID,
		ToolName: toolName,
		Kind:     ClassifyToolKind(toolName),
		RawInput: payload.Input,
	}, true
}
func piQuestionRequest(evt piEvent) (QuestionRequest, bool) {
	if evt.ID == "" {
		return QuestionRequest{}, false
	}
	var msg string
	if len(evt.Message) > 0 {
		_ = json.Unmarshal(evt.Message, &msg)
	}
	field := QuestionField{Key: "value", Title: evt.Title, Description: msg, Required: true}
	switch evt.Method {
	case "select":
		field.Type = "string"
		for _, opt := range evt.Options {
			field.Options = append(field.Options, QuestionOption{Value: opt, Label: opt})
		}
	case "confirm":
		field.Type = "boolean"
	case "input", "editor":
		field.Type, field.Placeholder = "string", evt.Placeholder
		if evt.Prefill != "" {
			field.Default = evt.Prefill
		}
	default:
		return QuestionRequest{}, false
	}
	return QuestionRequest{ID: evt.ID, Title: evt.Title, Fields: []QuestionField{field}}, true
}
