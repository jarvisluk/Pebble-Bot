package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bot-hub/internal/config"
)

// StepUsage captures single LLM API step token usage inside a multi-step agent turn.
type StepUsage struct {
	InputTokens      int `json:"inputTokens,omitempty"`
	OutputTokens     int `json:"outputTokens,omitempty"`
	CacheReadTokens  int `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
}

func (s StepUsage) totalInputTokens(includesCache bool) int {
	if includesCache {
		if s.CacheReadTokens > s.InputTokens {
			return s.CacheReadTokens
		}
		return s.InputTokens
	}
	return s.InputTokens + s.CacheReadTokens + s.CacheWriteTokens
}

type Usage struct {
	CostUSD             float64    `json:"costUsd,omitempty"`
	InputTokens         int        `json:"inputTokens,omitempty"`
	OutputTokens        int        `json:"outputTokens,omitempty"`
	CacheReadTokens     int        `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens    int        `json:"cacheWriteTokens,omitempty"`
	InputIncludesCache  bool       `json:"inputIncludesCache,omitempty"`
	Steps               int        `json:"steps,omitempty"`
	FirstStep           *StepUsage `json:"firstStep,omitempty"`
	LastStep            *StepUsage `json:"lastStep,omitempty"`
	AggregatedOnly      bool       `json:"aggregatedOnly,omitempty"`
	ContextUsedTokens   int        `json:"contextUsedTokens,omitempty"`
	ContextWindowTokens int        `json:"contextWindowTokens,omitempty"`
}

// RecordStep records a single LLM step's token counts into the cumulative turn
// totals while preserving FirstStep (for prompt-cache hit/miss classification)
// and LastStep (for true single-step context size).
func (u *Usage) RecordStep(in, out, cacheRead, cacheWrite int) {
	u.Steps++
	step := StepUsage{
		InputTokens:      in,
		OutputTokens:     out,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
	}
	if u.FirstStep == nil {
		first := step
		u.FirstStep = &first
	}
	last := step
	u.LastStep = &last
	u.InputTokens += in
	u.OutputTokens += out
	u.CacheReadTokens += cacheRead
	u.CacheWriteTokens += cacheWrite
}

// TotalInputTokens returns the cumulative input tokens across the turn
// regardless of whether the underlying harness reports InputTokens inclusive of
// cached input (e.g. Codex/OpenAI) or exclusive of cached input (e.g. Claude/Pi/OpenCode).
func (u Usage) TotalInputTokens() int {
	if u.InputIncludesCache {
		if u.CacheReadTokens > u.InputTokens {
			return u.CacheReadTokens
		}
		return u.InputTokens
	}
	return u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

// ContextTokens returns the true single-step prompt size at the end of the turn
// (LastStep when per-step usage was captured, falling back to TotalInputTokens
// only when the usage is NOT a multi-step aggregated sum). Returning 0 for
// AggregatedOnly turns without per-step usage prevents multi-step cumulative
// sums from inflating context size by 2x-15x and triggering false rotations.
func (u Usage) ContextTokens() int {
	if u.ContextUsedTokens > 0 {
		return u.ContextUsedTokens
	}
	if u.LastStep != nil {
		return u.LastStep.totalInputTokens(u.InputIncludesCache)
	}
	if u.AggregatedOnly {
		return 0
	}
	return u.TotalInputTokens()
}

// FirstStepTelemetry returns Step 1 input/cache token counts for prompt-cache
// classification. When a harness only emits a cumulative multi-step sum
// (AggregatedOnly == true without FirstStep), exact is false so passive
// learning skips potentially contaminated intra-turn tool-loop cache hits.
func (u Usage) FirstStepTelemetry() (totalInput, cacheRead, cacheWrite int, exact bool) {
	if u.FirstStep != nil {
		return u.FirstStep.totalInputTokens(u.InputIncludesCache), u.FirstStep.CacheReadTokens, u.FirstStep.CacheWriteTokens, true
	}
	if u.AggregatedOnly {
		return 0, 0, 0, false
	}
	return u.TotalInputTokens(), u.CacheReadTokens, u.CacheWriteTokens, true
}

type TurnResult struct {
	BotID      string        `json:"botId"`
	SessionID  string        `json:"sessionId"`
	Provider   string        `json:"provider,omitempty"`
	Model      string        `json:"model,omitempty"`
	Text       string        `json:"text"`
	Tools      []string      `json:"tools,omitempty"`
	DurationMs int64         `json:"durationMs"`
	Duration   time.Duration `json:"-"`
	Usage      Usage         `json:"usage,omitempty"`
}

type QuestionOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type QuestionField struct {
	Key         string           `json:"key"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Type        string           `json:"type"`
	Required    bool             `json:"required,omitempty"`
	Placeholder string           `json:"placeholder,omitempty"`
	Default     any              `json:"default,omitempty"`
	Options     []QuestionOption `json:"options,omitempty"`
	Custom      bool             `json:"custom,omitempty"`
}

type QuestionRequest struct {
	ID     string          `json:"id"`
	Title  string          `json:"title,omitempty"`
	Fields []QuestionField `json:"fields"`
}

type QuestionResponse struct {
	Answers   map[string]any `json:"answers,omitempty"`
	Cancelled bool           `json:"cancelled,omitempty"`
	Message   string         `json:"message,omitempty"`
}

type SlashCommand struct {
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argumentHint,omitempty"`
	Source       string `json:"source"` // "harness" | "skill" | "workflow" | "hub"
}

type AgentInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type Attachment struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"` // "image" | "file"
	Name          string `json:"name"`
	MimeType      string `json:"mimeType,omitempty"`
	Path          string `json:"path"`
	WorkspacePath string `json:"workspacePath,omitempty"`
}

type RunOptions struct {
	Bot                      config.BotConfig
	Prompt                   string
	Attachments              []Attachment
	SessionID                string
	Ephemeral                bool
	// NoPool runs the turn in a dedicated unpooled process (terminated when the
	// turn returns) while still honoring SessionID persistence/resume. Used by
	// multi-turn isolated probes so they never leak idle processes or pollute a
	// real bot's process pool.
	NoPool bool
	// ProbeMode marks an isolated active prompt-cache probe turn. Harnesses use
	// this to disable built-in tools/MCP servers, skip workspace skill bridging,
	// and isolate temporary session storage so probes stay minimal and clean.
	ProbeMode bool
	// TextOnly marks a lightweight single-turn text-only call (such as memory
	// consolidation or session flush) that needs no tools, no MCP servers, and
	// no workspace instruction/skill bridging, while keeping ProbeMode's probe
	// session tracking untouched.
	TextOnly bool
	// SkipWorkspaceWrites instructs harnesses not to create or mutate bridge,
	// skill, or rule files (e.g. CLAUDE.md, .claude/skills, .agents/rules)
	// inside Bot.Workspace so isolated worktrees/temp dirs and external repos
	// stay clean.
	SkipWorkspaceWrites      bool
	PermissionMode           string
	PlatformInstructionsPath string
	// ConfigWorkspace optionally holds the bot's home workspace when Bot.Workspace
	// points to an external project repo or isolated worktree. When non-empty and
	// different from Bot.Workspace, harnesses read base config from ConfigWorkspace
	// without mutating Bot.Workspace.
	ConfigWorkspace string
	// SystemPromptAppend provides inline platform instructions appended via
	// non-file harness flags (e.g. --append-system-prompt) instead of writing
	// files into Bot.Workspace.
	SystemPromptAppend string
	// MCPCommand/MCPEnv describe the bot-hub MCP server for harnesses that
	// take MCP config per process rather than from the workspace.
	MCPCommand   []string
	MCPEnv       map[string]string
	ExtraEnv     map[string]string
	OnText       func(chunk string)
	OnToolUse    func(toolName string)
	OnQuestion   func(ctx context.Context, req QuestionRequest) (QuestionResponse, error)
	OnPermission func(ctx context.Context, req PermissionRequest) (PermissionResponse, error)
}

func (o RunOptions) isTextOnly() bool {
	return o.ProbeMode || o.TextOnly
}

func (o RunOptions) mcpRole() string {
	if r := strings.TrimSpace(o.MCPEnv["PEBBLE_MCP_ROLE"]); r != "" {
		return r
	}
	return strings.TrimSpace(o.ExtraEnv["PEBBLE_MCP_ROLE"])
}

func (o RunOptions) isComputerUseRole() bool {
	return strings.EqualFold(o.mcpRole(), "computer_use")
}

type PermissionCapabilities struct {
	Modes               []string `json:"modes"`
	InteractiveApproval bool     `json:"interactiveApproval"`
	SupportsAllowAlways bool     `json:"supportsAllowAlways"`
}

// CompactCapable is optionally implemented by harnesses that support explicit
// /compact session compaction (either via a dedicated RPC/HTTP API or a
// verified native slash command).
type CompactCapable interface {
	SupportsCompact() bool
}

// SupportsCompact reports whether h supports explicit /compact compaction.
func SupportsCompact(h Harness) bool {
	if cc, ok := h.(CompactCapable); ok {
		return cc.SupportsCompact()
	}
	return false
}

// PermissionCapable is optionally implemented by harnesses that support
// non-auto permission modes or interactive tool approvals.
type PermissionCapable interface {
	PermissionCapabilities() PermissionCapabilities
}

// CapabilitiesOf returns the permission capabilities of h, defaulting to auto-only.
func CapabilitiesOf(h Harness) PermissionCapabilities {
	if pc, ok := h.(PermissionCapable); ok {
		caps := pc.PermissionCapabilities()
		if len(caps.Modes) == 0 {
			caps.Modes = []string{config.PermissionModeAuto}
		}
		return caps
	}
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto}}
}

type PermissionOption struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // "allow_once" | "allow_always" | "reject"
	Label string `json:"label"`
}

type PermissionRequest struct {
	ID       string             `json:"id"`
	ToolName string             `json:"toolName"`
	Kind     string             `json:"kind"` // "shell" | "write" | "read" | "mcp" | "network" | "other"
	Title    string             `json:"title,omitempty"`
	Summary  string             `json:"summary,omitempty"`
	RawInput map[string]any     `json:"rawInput,omitempty"`
	Options  []PermissionOption `json:"options,omitempty"`
}

type PermissionResponse struct {
	Decision string `json:"decision"` // "allow_once" | "allow_always" | "reject" | "cancelled"
	OptionID string `json:"optionId,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Harness runs agent turns. Implementations keep a long-lived connection to
// the agent runtime; RunTurn must honour ctx cancellation as an interrupt.
type Harness interface {
	Kind() string
	Label() string
	RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error)
	// Models lists model IDs the harness can use (best effort, may be empty).
	Models(ctx context.Context) ([]string, error)
	Close()
}

// CommandLister is optionally implemented by harnesses that expose slash commands or skills.
type CommandLister interface {
	ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error)
}

// AgentLister is optionally implemented by harnesses that expose subagents.
type AgentLister interface {
	ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error)
}

// ModelNameLister is optionally implemented by harnesses that expose
// human-readable display names alongside model IDs.
type ModelNameLister interface {
	ModelDisplayNames(ctx context.Context) map[string]string
}

// Reloader is optionally implemented by harnesses whose cached runtime process
// or catalog should be restarted after CLI model/provider changes.
type Reloader interface {
	Reload()
}

// SessionCleaner is optionally implemented by harnesses that manage remote or
// shared-process sessions and can clean up an isolated session (such as a probe).
type SessionCleaner interface {
	CleanupSession(ctx context.Context, sessionID string) error
}

// isExternalWorkspace reports whether opts points at a different execution
// workspace than the bot's home ConfigWorkspace (e.g. an external project repo
// or isolated git worktree).
func isExternalWorkspace(opts RunOptions) bool {
	cfgWS := strings.TrimSpace(opts.ConfigWorkspace)
	if cfgWS == "" {
		return false
	}
	botWS := strings.TrimSpace(opts.Bot.Workspace)
	if botWS == "" {
		return true
	}
	return filepath.Clean(cfgWS) != filepath.Clean(botWS)
}

// shouldAvoidWorkspaceMutation reports whether a harness must avoid writing
// Pebble-managed config, rule, or skill files into opts.Bot.Workspace.
func shouldAvoidWorkspaceMutation(opts RunOptions) bool {
	return opts.isTextOnly() || opts.Ephemeral || opts.NoPool || opts.SkipWorkspaceWrites || opts.isComputerUseRole() || isExternalWorkspace(opts)
}

// readPlatformInstructions reads and trims opts.PlatformInstructionsPath,
// returning "" when unset, unreadable, or empty.
func readPlatformInstructions(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// splitProviderModel extracts (provider, model) from "provider/model", or
// ("", model) when no slash is present.
func splitProviderModel(raw string) (provider, model string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if p, m, ok := strings.Cut(s, "/"); ok && strings.TrimSpace(p) != "" && strings.TrimSpace(m) != "" {
		return strings.TrimSpace(p), strings.TrimSpace(m)
	}
	return "", s
}

// providerFromBaseURL inspects envMaps (highest priority first) for envKey. If
// set to a custom endpoint outside defaultDomain, it returns the lowercased
// host (including port if specified) so proxies/relays map to distinct cache
// profiles; otherwise it returns defaultProvider.
func providerFromBaseURL(envKey, defaultProvider, defaultDomain string, envMaps ...map[string]string) string {
	return providerFromURLValue(lookupEnvMaps(envKey, envMaps...), defaultProvider, defaultDomain)
}

func providerFromURLValue(raw, defaultProvider, defaultDomain string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultProvider
	}
	u, err := url.Parse(raw)
	if err != nil || strings.TrimSpace(u.Host) == "" {
		return defaultProvider
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	if defaultDomain != "" && (host == defaultDomain || strings.HasSuffix(host, "."+defaultDomain)) {
		return defaultProvider
	}
	return host
}

func lookupEnvMaps(key string, envMaps ...map[string]string) string {
	for _, m := range envMaps {
		if m == nil {
			continue
		}
		if v := strings.TrimSpace(m[key]); v != "" {
			return v
		}
	}
	return ""
}

func isTruthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// ProviderFromEnv derives the canonical upstream provider for a harness using
// bot/extra env vars and (when unset) CLI config files (~/.claude/settings.json
// or ~/.codex/config.toml), ensuring custom gateways, Bedrock, and Vertex never
// collide with official provider cache profiles.
func ProviderFromEnv(harnessKind string, envMaps ...map[string]string) string {
	switch strings.ToLower(strings.TrimSpace(harnessKind)) {
	case "claude":
		return claudeProviderFromEnv(envMaps...)
	case "codex":
		return codexProviderFromEnv(envMaps...)
	default:
		return ""
	}
}

func claudeConfigDir(envMaps ...map[string]string) string {
	if dir := lookupEnvMaps("CLAUDE_CONFIG_DIR", envMaps...); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".claude")
	}
	return ""
}

func claudeProviderFromEnv(envMaps ...map[string]string) string {
	if isTruthyEnv(lookupEnvMaps("CLAUDE_CODE_USE_BEDROCK", envMaps...)) {
		return "bedrock"
	}
	if isTruthyEnv(lookupEnvMaps("CLAUDE_CODE_USE_VERTEX", envMaps...)) {
		return "vertex"
	}
	if raw := lookupEnvMaps("ANTHROPIC_BASE_URL", envMaps...); raw != "" {
		return providerFromURLValue(raw, "anthropic", "anthropic.com")
	}
	// Fall back to ~/.claude/settings.json (or $CLAUDE_CONFIG_DIR/settings.json) env overrides.
	if cfgDir := claudeConfigDir(envMaps...); cfgDir != "" {
		if raw, err := os.ReadFile(filepath.Join(cfgDir, "settings.json")); err == nil {
			var doc struct {
				Env map[string]string `json:"env"`
			}
			if json.Unmarshal(raw, &doc) == nil && len(doc.Env) > 0 {
				if isTruthyEnv(doc.Env["CLAUDE_CODE_USE_BEDROCK"]) {
					return "bedrock"
				}
				if isTruthyEnv(doc.Env["CLAUDE_CODE_USE_VERTEX"]) {
					return "vertex"
				}
				if base := strings.TrimSpace(doc.Env["ANTHROPIC_BASE_URL"]); base != "" {
					return providerFromURLValue(base, "anthropic", "anthropic.com")
				}
			}
		}
	}
	return "anthropic"
}

func codexConfigDir(envMaps ...map[string]string) string {
	if dir := lookupEnvMaps("CODEX_HOME", envMaps...); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(os.Getenv("CODEX_HOME")); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".codex")
	}
	return ""
}

func codexProviderFromEnv(envMaps ...map[string]string) string {
	if raw := lookupEnvMaps("OPENAI_BASE_URL", envMaps...); raw != "" {
		return providerFromURLValue(raw, "openai", "openai.com")
	}
	// Fall back to ~/.codex/config.toml (or $CODEX_HOME/config.toml) model_provider/base_url.
	if cfgDir := codexConfigDir(envMaps...); cfgDir != "" {
		if raw, err := os.ReadFile(filepath.Join(cfgDir, "config.toml")); err == nil {
			if prov := parseCodexConfigProvider(string(raw)); prov != "" {
				return prov
			}
		}
	}
	return "openai"
}

// parseCodexConfigProvider inspects Codex's config.toml for a non-default
// model_provider or [model_providers.<id>] base_url.
func parseCodexConfigProvider(content string) string {
	var (
		section       string
		modelProvider string
		baseURLs      = make(map[string]string)
	)
	for _, rawLine := range strings.Split(strings.TrimPrefix(content, "\ufeff"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if idx := strings.Index(val, "#"); idx >= 0 && !strings.HasPrefix(val, `"`) && !strings.HasPrefix(val, `'`) {
			val = strings.TrimSpace(val[:idx])
		}
		val = strings.Trim(val, `"'`)
		if section == "" && key == "model_provider" && val != "" {
			modelProvider = val
		} else if strings.HasPrefix(section, "model_providers.") && key == "base_url" && val != "" {
			provID := strings.TrimPrefix(section, "model_providers.")
			provID = strings.Trim(provID, `"'`)
			baseURLs[provID] = val
		}
	}
	if modelProvider == "" {
		return ""
	}
	if base := baseURLs[modelProvider]; base != "" {
		return providerFromURLValue(base, strings.ToLower(modelProvider), "openai.com")
	}
	return strings.ToLower(modelProvider)
}

// acpInputIncludesCache infers whether an ACP usage payload's inputTokens already
// includes cachedReadTokens/cachedWriteTokens by comparing totalTokens against
// inclusive vs exclusive sums (accounting for optional thoughtTokens).
func acpInputIncludesCache(totalTokens, inputTokens, outputTokens, cachedRead, cachedWrite, thoughtTokens int) bool {
	if totalTokens <= 0 || (cachedRead <= 0 && cachedWrite <= 0) {
		return false
	}
	incl := inputTokens + outputTokens + thoughtTokens
	excl := inputTokens + cachedRead + cachedWrite + outputTokens + thoughtTokens
	diffIncl := totalTokens - incl
	if diffIncl < 0 {
		diffIncl = -diffIncl
	}
	diffExcl := totalTokens - excl
	if diffExcl < 0 {
		diffExcl = -diffExcl
	}
	return diffIncl < diffExcl
}

// ParseSlashCommand extracts a leading "/<name> [args]" from the first line of prompt.
func ParseSlashCommand(prompt string) (name, args string, ok bool) {
	trimmed := strings.TrimSpace(prompt)
	if !strings.HasPrefix(trimmed, "/") || len(trimmed) < 2 {
		return "", "", false
	}
	rest := trimmed[1:]
	if rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n' || rest[0] == '/' {
		return "", "", false
	}
	idx := strings.IndexAny(rest, " \t\r\n")
	if idx < 0 {
		return rest, "", true
	}
	return rest[:idx], strings.TrimSpace(rest[idx+1:]), true
}

// IsCompactCommand reports whether prompt invokes the /compact slash command.
func IsCompactCommand(prompt string) bool {
	name, _, ok := ParseSlashCommand(prompt)
	return ok && strings.EqualFold(name, "compact")
}

// AppendAttachmentContext appends workspace paths for attached files so any harness
// can read them directly from disk.
func AppendAttachmentContext(prompt string, atts []Attachment) string {
	trimmed := strings.TrimSpace(prompt)
	if len(atts) == 0 {
		return prompt
	}
	if trimmed == "" {
		trimmed = "Please check the attached file(s)."
	}
	var paths []string
	for _, a := range atts {
		p := a.WorkspacePath
		if p == "" {
			p = a.Path
		}
		if p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return trimmed
	}
	return fmt.Sprintf("%s\n\n[Attached files in workspace: %s]", trimmed, strings.Join(paths, ", "))
}

// parseFrontmatter extracts name and description from YAML frontmatter if present.
func parseFrontmatter(content string) (name, desc string) {
	s := strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(s, "---") {
		return "", ""
	}
	rest := s[3:]
	if strings.HasPrefix(rest, "\r\n") {
		rest = rest[2:]
	} else if strings.HasPrefix(rest, "\n") {
		rest = rest[1:]
	} else {
		return "", ""
	}
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", ""
	}
	block := rest[:end]
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, ":"); ok {
			key := strings.TrimSpace(k)
			val := strings.TrimSpace(v)
			val = strings.Trim(val, `"'`)
			switch key {
			case "name":
				name = val
			case "description":
				desc = val
			}
		}
	}
	return name, desc
}

const frontmatterHeadBytes = 4096

// readFrontmatterHead reads at most maxBytes from path so command/skill
// scanning never loads full markdown bodies into memory.
func readFrontmatterHead(path string, maxBytes int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)))
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

// scanMarkdownCommands scans top-level *.md files in dir as slash commands.
func scanMarkdownCommands(dir, source string) []SlashCommand {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []SlashCommand
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".md") {
			continue
		}
		base := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
		if base == "" || strings.HasPrefix(base, ".") {
			continue
		}
		var desc string
		if raw, err := readFrontmatterHead(filepath.Join(dir, ent.Name()), frontmatterHeadBytes); err == nil {
			n, d := parseFrontmatter(raw)
			if n != "" {
				base = n
			}
			desc = d
		}
		out = append(out, SlashCommand{
			Name:        base,
			Description: desc,
			Source:      source,
		})
	}
	return out
}

// scanSkillDirs scans */SKILL.md inside dir as skill commands (following symlinks to directories).
func scanSkillDirs(dir string) []SlashCommand {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []SlashCommand
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		isDir := ent.IsDir()
		if !isDir && ent.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(dir, ent.Name())); err == nil {
				isDir = info.IsDir()
			}
		}
		if !isDir {
			continue
		}
		skillPath := filepath.Join(dir, ent.Name(), "SKILL.md")
		raw, err := readFrontmatterHead(skillPath, frontmatterHeadBytes)
		if err != nil {
			continue
		}
		name, desc := parseFrontmatter(raw)
		if name == "" {
			name = ent.Name()
		}
		out = append(out, SlashCommand{
			Name:        name,
			Description: desc,
			Source:      "skill",
		})
	}
	return out
}

// scanSharedSkills scans the cross-tool .agents/skills directories in workspace and $HOME.
func scanSharedSkills(workspace string) []SlashCommand {
	var out []SlashCommand
	if workspace != "" {
		out = append(out, scanSkillDirs(filepath.Join(workspace, ".agents", "skills"))...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, scanSkillDirs(filepath.Join(home, ".agents", "skills"))...)
	}
	return out
}

// parseTOMLTopFields extracts top-level name and description string fields before any [section].
func parseTOMLTopFields(content string) (name, desc string) {
	s := strings.TrimPrefix(content, "\ufeff")
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			break
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			key := strings.TrimSpace(k)
			val := strings.TrimSpace(v)
			if i := strings.Index(val, "#"); i >= 0 && !strings.HasPrefix(val, `"`) && !strings.HasPrefix(val, `'`) {
				val = strings.TrimSpace(val[:i])
			}
			val = strings.Trim(val, `"'`)
			switch key {
			case "name":
				name = val
			case "description":
				desc = val
			}
		}
	}
	return name, desc
}

// scanAgentsDir scans top-level *.md and *.toml agent definitions in dir.
func scanAgentsDir(dir string) []AgentInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []AgentInfo
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		isDir := ent.IsDir()
		if !isDir && ent.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
				isDir = info.IsDir()
			}
		}
		if isDir {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".md" && ext != ".toml" {
			continue
		}
		base := strings.TrimSuffix(name, filepath.Ext(name))
		if base == "" {
			continue
		}
		var parsedName, desc string
		if raw, err := readFrontmatterHead(filepath.Join(dir, name), frontmatterHeadBytes); err == nil {
			if ext == ".md" {
				parsedName, desc = parseFrontmatter(raw)
			} else {
				parsedName, desc = parseTOMLTopFields(raw)
			}
			if parsedName != "" {
				base = parsedName
			}
		}
		out = append(out, AgentInfo{
			Name:        base,
			Description: desc,
		})
	}
	return out
}

func mergeAgents(groups ...[]AgentInfo) []AgentInfo {
	seen := make(map[string]AgentInfo)
	var order []string
	for _, g := range groups {
		for _, a := range g {
			name := strings.TrimSpace(a.Name)
			if name == "" {
				continue
			}
			a.Name = name
			if prev, exists := seen[name]; !exists {
				seen[name] = a
				order = append(order, name)
			} else if prev.Description == "" && a.Description != "" {
				seen[name] = a
			}
		}
	}
	out := make([]AgentInfo, 0, len(order))
	for _, name := range order {
		out = append(out, seen[name])
	}
	return out
}

func mergeSlashCommands(groups ...[]SlashCommand) []SlashCommand {
	seen := make(map[string]SlashCommand)
	var order []string
	for _, g := range groups {
		for _, c := range g {
			name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
			if name == "" {
				continue
			}
			c.Name = name
			if prev, exists := seen[name]; !exists {
				seen[name] = c
				order = append(order, name)
			} else if prev.Description == "" && c.Description != "" {
				seen[name] = c
			}
		}
	}
	out := make([]SlashCommand, 0, len(order))
	for _, name := range order {
		out = append(out, seen[name])
	}
	return out
}

type Registry struct {
	items map[string]Harness
}

func NewDefaultRegistry(cfg *config.HubConfig) *Registry {
	r := &Registry{items: make(map[string]Harness)}
	var ocURL string
	if cfg != nil {
		ocURL = cfg.OpenCodeServerURL
	}
	r.Register(NewOpenCodeHarnessWithDB(ocURL, resolveOpenCodeDBPath(cfg)))
	r.Register(NewCodeBuddyHarness())
	r.Register(NewQoderHarness())
	r.Register(NewCodexHarness())
	r.Register(NewClaudeHarness())
	r.Register(NewGrokHarness())
	r.Register(NewTraeHarness())
	r.Register(NewPiHarness())
	r.Register(NewDshHarness())
	r.Register(NewAgyHarness())
	return r
}

func NewRegistry() *Registry {
	return &Registry{items: make(map[string]Harness)}
}

func (r *Registry) Register(h Harness) {
	r.items[h.Kind()] = h
}

func (r *Registry) Get(kind string) (Harness, error) {
	if kind == "" {
		kind = "opencode"
	}
	h, ok := r.items[kind]
	if !ok {
		return nil, fmt.Errorf("unsupported harness %q", kind)
	}
	return h, nil
}

// harnessOrder is the display order; unknown kinds sort after, by name.
var harnessOrder = map[string]int{
	"opencode":  1,
	"codebuddy": 2,
	"qoder":     3,
	"codex":     4,
	"claude":    5,
	"grok":      6,
	"trae":      7,
	"pi":        8,
	"dsh":       9,
	"agy":       10,
}

// All returns the registered harnesses in display order.
func (r *Registry) All() []Harness {
	out := make([]Harness, 0, len(r.items))
	for _, h := range r.items {
		out = append(out, h)
	}
	rank := func(k string) int {
		if n, ok := harnessOrder[k]; ok {
			return n
		}
		return len(harnessOrder) + 1
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := rank(out[i].Kind()), rank(out[j].Kind())
		if ri != rj {
			return ri < rj
		}
		return out[i].Kind() < out[j].Kind()
	})
	return out
}

func (r *Registry) Close() {
	for _, h := range r.items {
		h.Close()
	}
}
