package harness

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
)

type StepUsage struct {
	InputTokens        int `json:"inputTokens,omitempty"`
	OutputTokens       int `json:"outputTokens,omitempty"`
	CacheReadTokens    int `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens   int `json:"cacheWriteTokens,omitempty"`
	CacheWrite1hTokens int `json:"cacheWrite1hTokens,omitempty"`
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
	CostUSD                float64    `json:"costUsd,omitempty"`
	InputTokens            int        `json:"inputTokens,omitempty"`
	OutputTokens           int        `json:"outputTokens,omitempty"`
	CacheReadTokens        int        `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens       int        `json:"cacheWriteTokens,omitempty"`
	CacheWrite1hTokens     int        `json:"cacheWrite1hTokens,omitempty"`
	InputIncludesCache     bool       `json:"inputIncludesCache,omitempty"`
	Steps                  int        `json:"steps,omitempty"`
	FirstStep              *StepUsage `json:"firstStep,omitempty"`
	LastStep               *StepUsage `json:"lastStep,omitempty"`
	AggregatedOnly         bool       `json:"aggregatedOnly,omitempty"`
	FirstContextUsedTokens int        `json:"firstContextUsedTokens,omitempty"`
	ContextUsedTokens      int        `json:"contextUsedTokens,omitempty"`
	ContextWindowTokens    int        `json:"contextWindowTokens,omitempty"`
}

func (u *Usage) RecordStep(in, out, cacheRead, cacheWrite int) {
	u.RecordStepWithCacheTTL(in, out, cacheRead, cacheWrite, 0)
}
func (u *Usage) RecordStepWithCacheTTL(in, out, cacheRead, cacheWrite, cacheWrite1h int) {
	u.Steps++
	step := StepUsage{InputTokens: in, OutputTokens: out, CacheReadTokens: cacheRead, CacheWriteTokens: cacheWrite, CacheWrite1hTokens: cacheWrite1h}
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
	u.CacheWrite1hTokens += cacheWrite1h
}
func (u Usage) EffectiveCacheWrite1hTokens() int {
	if u.LastStep != nil && u.LastStep.CacheWrite1hTokens > 0 {
		return u.LastStep.CacheWrite1hTokens
	}
	return u.CacheWrite1hTokens
}
func (u Usage) TotalInputTokens() int {
	if u.InputIncludesCache {
		if u.CacheReadTokens > u.InputTokens {
			return u.CacheReadTokens
		}
		return u.InputTokens
	}
	return u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
}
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
func (u Usage) FirstStepTelemetry() (totalInput, cacheRead, cacheWrite int, exact bool) {
	if u.FirstStep != nil {
		return u.FirstStep.totalInputTokens(u.InputIncludesCache), u.FirstStep.CacheReadTokens, u.FirstStep.CacheWriteTokens, true
	}
	if u.AggregatedOnly {
		return 0, 0, 0, false
	}
	return u.TotalInputTokens(), u.CacheReadTokens, u.CacheWriteTokens, true
}
func (u Usage) FirstStepContextTokens() int {
	if u.FirstStep != nil {
		return u.FirstStep.totalInputTokens(u.InputIncludesCache)
	}
	if u.FirstContextUsedTokens > 0 {
		return u.FirstContextUsedTokens
	}
	if u.AggregatedOnly {
		return 0
	}
	return u.ContextTokens()
}

type TurnTiming struct {
	PoolReused     bool  `json:"poolReused,omitempty"`
	AcquireSpawnMs int64 `json:"acquireSpawnMs,omitempty"`
	HandshakeMs    int64 `json:"handshakeMs,omitempty"`
	SessionOpenMs  int64 `json:"sessionOpenMs,omitempty"`
	FirstEventMs   int64 `json:"firstEventMs,omitempty"`
	ToolCalls      int   `json:"toolCalls,omitempty"`
	ToolMs         int64 `json:"toolMs,omitempty"`
	PauseWaitMs    int64 `json:"pauseWaitMs,omitempty"`
}

type TurnNotice struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

type TurnResult struct {
	BotID           string        `json:"botId"`
	SessionID       string        `json:"sessionId"`
	Provider        string        `json:"provider,omitempty"`
	Model           string        `json:"model,omitempty"`
	Text            string        `json:"text"`
	Notice          *TurnNotice   `json:"notice,omitempty"`
	Tools           []string      `json:"tools,omitempty"`
	DurationMs      int64         `json:"durationMs"`
	Duration        time.Duration `json:"-"`
	Usage           Usage         `json:"usage,omitempty"`
	PoolReused      bool          `json:"poolReused,omitempty"`
	PoolColdReason  string        `json:"poolColdReason,omitempty"`
	PoolEvictDetail string        `json:"poolEvictDetail,omitempty"`
	Timing          *TurnTiming   `json:"timing,omitempty"`
}

const minNetGenerationDurationMs int64 = 50

// NetGenerationDurationMs computes the net model generation duration in
// milliseconds by subtracting non-generation overhead (process spawn/handshake/
// session-open wait, tool execution, and user approval/question pause wait)
// from totalMs. Returns 0 when net generation time cannot be reliably isolated
// (totalMs <= 0, overlapping parallel tool timings exceeding totalMs, or a tiny
// remainder < 50ms after overhead subtraction) so callers fall back cleanly to
// total durationMs without negative values or TPS spikes.
func NetGenerationDurationMs(totalMs int64, timing *TurnTiming) int64 {
	if totalMs <= 0 {
		return 0
	}
	if timing == nil {
		return totalMs
	}
	spawnMs := max(int64(0), timing.AcquireSpawnMs)
	handshakeMs := max(int64(0), timing.HandshakeMs)
	sessionOpenMs := max(int64(0), timing.SessionOpenMs)
	toolMs := max(int64(0), timing.ToolMs)
	pauseMs := max(int64(0), timing.PauseWaitMs)

	// AcquireSpawnMs already encompasses HandshakeMs (and cold SessionOpenMs in
	// ACP/Codex), so take max to avoid double-counting startup overhead.
	startupMs := max(spawnMs, handshakeMs+sessionOpenMs)
	overheadMs := startupMs + toolMs + pauseMs
	if overheadMs == 0 {
		return totalMs
	}
	genMs := totalMs - overheadMs
	if genMs < minNetGenerationDurationMs && toolMs > 0 && pauseMs > 0 {
		// Approval/question pauses often occur while a tool call is open, so
		// PauseWaitMs can overlap with ToolMs.
		genMs = totalMs - startupMs - max(toolMs, pauseMs)
	}
	if genMs < minNetGenerationDurationMs {
		return 0
	}
	return genMs
}

func (r *TurnResult) GenerationDurationMs() int64 {
	if r == nil {
		return 0
	}
	return NetGenerationDurationMs(r.DurationMs, r.Timing)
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
	Source       string `json:"source"`
}
type AgentInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}
type Attachment struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	MimeType      string `json:"mimeType,omitempty"`
	Path          string `json:"path"`
	WorkspacePath string `json:"workspacePath,omitempty"`
	Size          int64  `json:"size,omitempty"`
	BlobHash      string `json:"blobHash,omitempty"`
	OriginPeerID  string `json:"originPeerId,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	Summary       string `json:"summary,omitempty"`
}

var ErrSteerNotSupported, ErrSteerTurnInactive = errors.New("harness does not support mid-turn steering"), errors.New("active turn cannot accept steering")

type SteerRequest struct {
	Prompt      string
	Attachments []Attachment
	ResultCh    chan error
}
type PlanProgress struct {
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current,omitempty"`
}
type RetryNotice struct {
	Attempt int    `json:"attempt"`
	Reason  string `json:"reason,omitempty"`
	DelayMs int64  `json:"delayMs,omitempty"`
}
type RunOptions struct {
	Bot                                                                           config.BotConfig
	Prompt                                                                        string
	Attachments                                                                   []Attachment
	SessionID                                                                     string
	Ephemeral, NoPool, ProbeMode, TextOnly, SkipWorkspaceWrites, WorkspaceSandbox, InheritHostConfig bool
	ReadOnlyPaths                                                                 []string
	PermissionMode, PlatformInstructionsPath, ConfigWorkspace, SystemPromptAppend string
	MCPCommand                                                                    []string
	MCPEnv, ExtraEnv                                                              map[string]string
	RedactSecrets                                                                 []string
	ContextWindowTokens, AutoCompactThresholdPct                                  int
	OnText                                                                        func(chunk string)
	OnTextBreak                                                                   func()
	OnThought                                                                     func(chunk string)
	OnToolUse                                                                     func(toolName string)
	OnToolState                                                                   func(openCount int, activeTool string)
	OnPlan                                                                        func(plan PlanProgress)
	OnRetry                                                                       func(notice RetryNotice)
	OnUsage                                                                       func(usedTokens, windowTokens int)
	OnSteerConsumed                                                               func()
	OnQuestion                                                                    func(ctx context.Context, req QuestionRequest) (QuestionResponse, error)
	OnPermission                                                                  func(ctx context.Context, req PermissionRequest) (PermissionResponse, error)
	SteerCh                                                                       <-chan SteerRequest
}

func (o RunOptions) isTextOnly() bool { return o.ProbeMode || o.TextOnly }
func (o RunOptions) mcpRole() string {
	if r := strings.TrimSpace(o.MCPEnv["PEBBLE_MCP_ROLE"]); r != "" {
		return r
	}
	return strings.TrimSpace(o.ExtraEnv["PEBBLE_MCP_ROLE"])
}
func (o RunOptions) isComputerUseRole() bool { return strings.EqualFold(o.mcpRole(), "computer_use") }

type inheritHostConfigCtxKey struct{}

// WithInheritHostConfig attaches the host-config inheritance preference to ctx
// for methods like ListCommands/ListAgents that do not receive RunOptions.
func WithInheritHostConfig(ctx context.Context, inherit bool) context.Context {
	return context.WithValue(ctx, inheritHostConfigCtxKey{}, inherit)
}

func contextInheritsHostConfig(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(inheritHostConfigCtxKey{}).(bool)
	return v
}

// StrictIsolationConfigurable is optionally implemented by harnesses that manage
// a shared server process whose environment depends on strict config isolation.
type StrictIsolationConfigurable interface {
	SetStrictIsolation(strict bool)
}

type PermissionCapabilities struct {
	Modes                 []string `json:"modes"`
	InteractiveApproval   bool     `json:"interactiveApproval"`
	SupportsAllowAlways   bool     `json:"supportsAllowAlways"`
	SupportsNativeSandbox bool     `json:"supportsNativeSandbox,omitempty"`
}
type CompactCapable interface {
	SupportsCompact() bool
}

func SupportsCompact(h Harness) bool {
	if cc, ok := h.(CompactCapable); ok {
		return cc.SupportsCompact()
	}
	return false
}

type NativeAutoCompactCapable interface {
	HandlesNativeAutoCompact(opts RunOptions) bool
}

func HandlesNativeAutoCompact(h Harness, opts RunOptions) bool {
	if nc, ok := h.(NativeAutoCompactCapable); ok {
		return nc.HandlesNativeAutoCompact(opts)
	}
	return false
}
// LongContextCliffSafetyPct is the percentage of a model's long-context
// pricing cliff used as a ceiling for native auto-compact thresholds.
const LongContextCliffSafetyPct = 90

func EffectiveAutoCompactThresholdTokens(opts RunOptions) int {
	if opts.ContextWindowTokens <= 0 || opts.AutoCompactThresholdPct <= 0 {
		return 0
	}
	thresh := opts.ContextWindowTokens * opts.AutoCompactThresholdPct / 100
	if cliff := LongContextThresholdForModel(opts.Bot.Model); cliff > 0 {
		capTokens := cliff * LongContextCliffSafetyPct / 100
		if capTokens > 0 && (thresh <= 0 || thresh > capTokens) {
			thresh = capTokens
		}
	}
	return thresh
}

type SteerCapable interface {
	SupportsSteer() bool
}

func SupportsSteer(h Harness) bool {
	if sc, ok := h.(SteerCapable); ok {
		return sc.SupportsSteer()
	}
	return false
}

type PermissionCapable interface {
	PermissionCapabilities() PermissionCapabilities
}

func CapabilitiesOf(h Harness) PermissionCapabilities {
	if pc, ok := h.(PermissionCapable); ok {
		caps := pc.PermissionCapabilities()
		zzSet(len(caps.Modes) == 0, &caps.Modes, []string{config.PermissionModeAuto})
		return caps
	}
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto}}
}

type PermissionOption struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
}
type PermissionRequest struct {
	ID       string             `json:"id"`
	ToolName string             `json:"toolName"`
	Kind     string             `json:"kind"`
	Title    string             `json:"title,omitempty"`
	Summary  string             `json:"summary,omitempty"`
	RawInput map[string]any     `json:"rawInput,omitempty"`
	Options  []PermissionOption `json:"options,omitempty"`
}
type PermissionResponse struct {
	Decision string `json:"decision"`
	OptionID string `json:"optionId,omitempty"`
	Reason   string `json:"reason,omitempty"`
}
type Harness interface {
	Kind() string
	Label() string
	RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error)
	Models(ctx context.Context) ([]string, error)
	Close()
}
type CommandLister interface {
	ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error)
}
type AgentLister interface {
	ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error)
}
type ModelNameLister interface {
	ModelDisplayNames(ctx context.Context) map[string]string
}

// LiveModelCatalogProvider is an optional interface for harnesses whose Models()
// method falls back to static/hardcoded defaults when no live catalog has been
// discovered (or when the harness only lists shorthand aliases). Routine
// preflight uses LiveModels so static fallback lists never falsely reject valid
// models; runtime-phase fallback remains authoritative when live is false.
type LiveModelCatalogProvider interface {
	LiveModels(ctx context.Context) ([]string, bool, error)
}
type Reloader interface {
	Reload()
}
type SessionCleaner interface {
	CleanupSession(ctx context.Context, sessionID string) error
}
type RuntimeSessionChecker interface {
	HasRuntimeSession(bot config.BotConfig, sessionID string) bool
}
type RuntimeSessionCheckerWithOpts interface {
	HasRuntimeSessionWithOpts(opts RunOptions) bool
}
type BinaryDetector interface {
	IsCustom() bool
	DetectBinary() (bool, string)
}

func HasRuntimeSession(h Harness, bot config.BotConfig, sessionID string) bool {
	if h == nil || strings.TrimSpace(sessionID) == "" {
		return true
	}
	if sc, ok := h.(RuntimeSessionChecker); ok {
		return sc.HasRuntimeSession(bot, sessionID)
	}
	return true
}
func HasRuntimeSessionWithOpts(h Harness, opts RunOptions) bool {
	if h == nil || strings.TrimSpace(opts.SessionID) == "" {
		return true
	}
	if sc, ok := h.(RuntimeSessionCheckerWithOpts); ok {
		return sc.HasRuntimeSessionWithOpts(opts)
	}
	if sc, ok := h.(RuntimeSessionChecker); ok {
		return sc.HasRuntimeSession(opts.Bot, opts.SessionID)
	}
	return true
}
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
func shouldAvoidWorkspaceMutation(opts RunOptions) bool {
	return opts.isTextOnly() || opts.Ephemeral || opts.NoPool || opts.SkipWorkspaceWrites || opts.isComputerUseRole() || isExternalWorkspace(opts)
}
func readPlatformInstructions(path string) string {
	if path = strings.TrimSpace(path); path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
func prependFirstTurnSystemPrompt(opts RunOptions) RunOptions {
	if opts.isTextOnly() || !opts.Ephemeral && strings.TrimSpace(opts.SessionID) != "" {
		return opts
	}
	if _, _, isSlash := ParseSlashCommand(opts.Prompt); isSlash {
		return opts
	}
	inst := strings.TrimSpace(opts.SystemPromptAppend)
	if inst == "" {
		return opts
	}
	const prefix = "[Pebble Platform Instructions]\n"
	const suffix = "\n[/Pebble Platform Instructions]"
	if strings.Contains(opts.Prompt, prefix) {
		return opts
	}
	if strings.TrimSpace(opts.Prompt) == "" {
		opts.Prompt = prefix + inst + suffix
	} else {
		opts.Prompt = prefix + inst + suffix + "\n\n" + opts.Prompt
	}
	return opts
}
func providerFromBaseURL(envKey, defaultProvider, defaultDomain string, envMaps ...map[string]string) string {
	return providerFromURLValue(lookupEnvMaps(envKey, envMaps...), defaultProvider, defaultDomain)
}
func providerFromURLValue(raw, defaultProvider, defaultDomain string) string {
	if raw = strings.TrimSpace(raw); raw == "" {
		return defaultProvider
	}
	parseTarget := raw
	if !strings.Contains(parseTarget, "://") {
		parseTarget = "https://" + parseTarget
	}
	u, err := url.Parse(parseTarget)
	if err != nil {
		return "custom"
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "custom"
	}
	return zzPick(defaultDomain != "" && (host == defaultDomain || strings.HasSuffix(host, "."+defaultDomain)), defaultProvider, host)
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
type claudeProviderFields struct {
	bedrock, vertex, foundry, baseURL          string
	hasBedrock, hasVertex, hasFoundry, hasBase bool
}

func (f *claudeProviderFields) applyMap(m map[string]string) {
	if len(m) == 0 {
		return
	}
	if v, ok := m["CLAUDE_CODE_USE_BEDROCK"]; ok {
		f.bedrock, f.hasBedrock = v, true
	}
	if v, ok := m["CLAUDE_CODE_USE_VERTEX"]; ok {
		f.vertex, f.hasVertex = v, true
	}
	if v, ok := m["CLAUDE_CODE_USE_FOUNDRY"]; ok {
		f.foundry, f.hasFoundry = v, true
	}
	if v, ok := m["ANTHROPIC_BASE_URL"]; ok {
		f.baseURL, f.hasBase = v, true
	}
}

func (f *claudeProviderFields) applyFields(src claudeProviderFields) {
	if src.hasBedrock {
		f.bedrock, f.hasBedrock = src.bedrock, true
	}
	if src.hasVertex {
		f.vertex, f.hasVertex = src.vertex, true
	}
	if src.hasFoundry {
		f.foundry, f.hasFoundry = src.foundry, true
	}
	if src.hasBase {
		f.baseURL, f.hasBase = src.baseURL, true
	}
}

type claudeSettingsCacheEntry struct {
	modTimeNano int64
	size        int64
	fields      claudeProviderFields
}

type codexConfigCacheEntry struct {
	modTimeNano int64
	size        int64
	provider    string
}

var (
	claudeSettingsCacheMu sync.RWMutex
	claudeSettingsCache   = make(map[string]claudeSettingsCacheEntry)

	codexConfigCacheMu sync.RWMutex
	codexConfigCache   = make(map[string]codexConfigCacheEntry)
)

func readClaudeSettingsProvider(path string) claudeProviderFields {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return claudeProviderFields{}
	}
	mtime, size := info.ModTime().UnixNano(), info.Size()
	claudeSettingsCacheMu.RLock()
	if ent, ok := claudeSettingsCache[path]; ok && ent.modTimeNano == mtime && ent.size == size {
		claudeSettingsCacheMu.RUnlock()
		return ent.fields
	}
	claudeSettingsCacheMu.RUnlock()

	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return claudeProviderFields{}
	}
	var doc struct {
		Env map[string]string `json:"env"`
	}
	var fields claudeProviderFields
	if json.Unmarshal(raw, &doc) == nil && len(doc.Env) > 0 {
		fields.applyMap(doc.Env)
	}
	claudeSettingsCacheMu.Lock()
	claudeSettingsCache[path] = claudeSettingsCacheEntry{modTimeNano: mtime, size: size, fields: fields}
	claudeSettingsCacheMu.Unlock()
	return fields
}
func claudeProviderFromEnv(envMaps ...map[string]string) string {
	return claudeProviderFromEnvWithWorkspace("", envMaps...)
}
func claudeProviderFromEnvWithWorkspace(workspace string, envMaps ...map[string]string) string {
	var merged claudeProviderFields
	// Merge from lowest to highest precedence so explicit overrides (including "0" or "")
	// in higher-precedence layers shadow lower-precedence settings files.
	if cfgDir := claudeConfigDir(envMaps...); cfgDir != "" {
		merged.applyFields(readClaudeSettingsProvider(filepath.Join(cfgDir, "settings.json")))
		merged.applyFields(readClaudeSettingsProvider(filepath.Join(cfgDir, "settings.local.json")))
	}
	if ws := strings.TrimSpace(workspace); ws != "" {
		merged.applyFields(readClaudeSettingsProvider(filepath.Join(ws, ".claude", "settings.json")))
		merged.applyFields(readClaudeSettingsProvider(filepath.Join(ws, ".claude", "settings.local.json")))
	}
	for i := len(envMaps) - 1; i >= 0; i-- {
		merged.applyMap(envMaps[i])
	}
	if isTruthyEnv(merged.bedrock) {
		return "bedrock"
	}
	if isTruthyEnv(merged.vertex) {
		return "vertex"
	}
	if isTruthyEnv(merged.foundry) {
		return "foundry"
	}
	if raw := strings.TrimSpace(merged.baseURL); raw != "" {
		return providerFromURLValue(raw, "anthropic", "anthropic.com")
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
func readCodexConfigProvider(path string) string {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return ""
	}
	mtime, size := info.ModTime().UnixNano(), info.Size()
	codexConfigCacheMu.RLock()
	if ent, ok := codexConfigCache[path]; ok && ent.modTimeNano == mtime && ent.size == size {
		codexConfigCacheMu.RUnlock()
		return ent.provider
	}
	codexConfigCacheMu.RUnlock()

	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	prov := parseCodexConfigProvider(string(raw))
	codexConfigCacheMu.Lock()
	codexConfigCache[path] = codexConfigCacheEntry{modTimeNano: mtime, size: size, provider: prov}
	codexConfigCacheMu.Unlock()
	return prov
}
func codexProviderFromEnv(envMaps ...map[string]string) string {
	if raw := lookupEnvMaps("OPENAI_BASE_URL", envMaps...); raw != "" {
		return providerFromURLValue(raw, "openai", "openai.com")
	}
	if cfgDir := codexConfigDir(envMaps...); cfgDir != "" {
		if prov := readCodexConfigProvider(filepath.Join(cfgDir, "config.toml")); prov != "" {
			return prov
		}
	}
	return "openai"
}
func parseCodexConfigProvider(content string) string {
	var section, modelProvider string
	var baseURLs = make(map[string]string)
	rem := strings.TrimPrefix(content, "\ufeff")
	for rem != "" {
		rawLine, next, found := strings.Cut(rem, "\n")
		if found {
			rem = next
		} else {
			rem = ""
		}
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
		key, val := strings.TrimSpace(k), strings.TrimSpace(v)
		if idx := strings.Index(val, "#"); idx >= 0 && !strings.HasPrefix(val, `"`) && !strings.HasPrefix(val, `'`) {
			val = strings.TrimSpace(val[:idx])
		}
		if val = strings.Trim(val, `"'`); section == "" && key == "model_provider" && val != "" {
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
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
func acpInputIncludesCache(totalTokens, inputTokens, outputTokens, cachedRead, cachedWrite, thoughtTokens int) bool {
	if totalTokens <= 0 || (cachedRead <= 0 && cachedWrite <= 0) {
		return false
	}
	inclBase, exclBase := inputTokens+outputTokens, inputTokens+cachedRead+cachedWrite+outputTokens
	diffIncl, diffExcl := absInt(totalTokens-inclBase), absInt(totalTokens-exclBase)
	if thoughtTokens > 0 {
		if d := absInt(totalTokens - (inclBase + thoughtTokens)); d < diffIncl {
			diffIncl = d
		}
		if d := absInt(totalTokens - (exclBase + thoughtTokens)); d < diffExcl {
			diffExcl = d
		}
	}
	return diffIncl < diffExcl
}
func acpInputIncludesCacheWithModel(provider, model string, totalTokens, inputTokens, outputTokens, cachedRead, cachedWrite, thoughtTokens int) bool {
	if cachedRead <= 0 && cachedWrite <= 0 {
		return false
	}
	if totalTokens > 0 {
		return acpInputIncludesCache(totalTokens, inputTokens, outputTokens, cachedRead, cachedWrite, thoughtTokens)
	}
	return openCodeTokensInputIncludesCache(provider, model, 0, inputTokens, outputTokens, cachedRead, cachedWrite, thoughtTokens)
}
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
func IsCompactCommand(prompt string) bool {
	name, _, ok := ParseSlashCommand(prompt)
	return ok && strings.EqualFold(name, "compact")
}
func AppendAttachmentContext(prompt string, atts []Attachment) string {
	return AppendAttachmentContextWithCaps(prompt, atts, MediaCapabilities{})
}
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
	for block != "" {
		line, next, found := strings.Cut(block, "\n")
		if found {
			block = next
		} else {
			block = ""
		}
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, ":"); ok {
			key, val := strings.TrimSpace(k), strings.TrimSpace(v)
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
			zzSet(n != "", &base, n)
			desc = d
		}
		out = append(out, SlashCommand{Name: base, Description: desc, Source: source})
	}
	return out
}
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
		out = append(out, SlashCommand{Name: name, Description: desc, Source: "skill"})
	}
	return out
}
func scanSharedSkills(workspace string, includeGlobal ...bool) []SlashCommand {
	var out []SlashCommand
	if workspace != "" {
		out = append(out, scanSkillDirs(filepath.Join(workspace, ".agents", "skills"))...)
	}
	if len(includeGlobal) > 0 && includeGlobal[0] {
		if home, err := os.UserHomeDir(); err == nil {
			out = append(out, scanSkillDirs(filepath.Join(home, ".agents", "skills"))...)
		}
	}
	return out
}
func parseTOMLTopFields(content string) (name, desc string) {
	s := strings.TrimPrefix(content, "\ufeff")
	for s != "" {
		line, next, found := strings.Cut(s, "\n")
		if found {
			s = next
		} else {
			s = ""
		}
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			break
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			key, val := strings.TrimSpace(k), strings.TrimSpace(v)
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
			zzSet(parsedName != "", &base, parsedName)
		}
		out = append(out, AgentInfo{Name: base, Description: desc})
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
				seen[name], order = a, append(order, name)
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
				seen[name], order = c, append(order, name)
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
	mu            sync.RWMutex
	items         map[string]Harness
	customConfigs map[string]config.CustomHarnessConfig
}

func NewDefaultRegistry(cfg *config.HubConfig) *Registry {
	r := &Registry{
		items:         make(map[string]Harness),
		customConfigs: make(map[string]config.CustomHarnessConfig),
	}
	var ocURL string
	if cfg != nil {
		ocURL = cfg.OpenCodeServerURL
	}
	stateRoot := resolveHarnessStateRoot(cfg)
	oc := NewOpenCodeHarnessWithDB(ocURL, resolveOpenCodeDBPath(cfg))
	if cfg != nil {
		oc.SetStrictIsolation(cfg.EffectiveStrictHarnessIsolation())
	}
	r.Register(oc)
	r.Register(NewCodeBuddyHarness())
	r.Register(NewQoderHarnessWithStateDir(filepath.Join(stateRoot, "qoder")))
	r.Register(NewCodexHarnessWithStateDir(filepath.Join(stateRoot, "codex")))
	r.Register(NewClaudeHarness())
	r.Register(NewGrokHarness())
	r.Register(NewTraeHarness())
	r.Register(NewPiHarnessWithStateDir(filepath.Join(stateRoot, "pi")))
	r.Register(NewDshHarness())
	r.Register(NewAgyHarnessWithStateDir(filepath.Join(stateRoot, "agy")))
	r.Register(NewCopilotHarness())
	r.Register(NewKimiHarness())
	r.Register(NewQwenHarness())
	r.Register(NewMinimaxHarness())
	if cfg != nil && len(cfg.CustomHarnesses) > 0 {
		r.SyncCustomHarnesses(cfg.CustomHarnesses, stateRoot)
	}
	return r
}
func NewRegistry() *Registry {
	return &Registry{
		items:         make(map[string]Harness),
		customConfigs: make(map[string]config.CustomHarnessConfig),
	}
}
func (r *Registry) Register(h Harness) {
	r.mu.Lock()
	if r.items == nil {
		r.items = make(map[string]Harness)
	}
	r.items[h.Kind()] = h
	r.mu.Unlock()
}
func (r *Registry) SetStrictIsolation(strict bool) {
	if r == nil {
		return
	}
	r.mu.RLock()
	items := make([]Harness, 0, len(r.items))
	for _, h := range r.items {
		items = append(items, h)
	}
	r.mu.RUnlock()
	for _, h := range items {
		if cfg, ok := h.(StrictIsolationConfigurable); ok {
			cfg.SetStrictIsolation(strict)
		}
	}
}
func (r *Registry) Get(kind string) (Harness, error) {
	kind = cmp.Or(kind, "opencode")
	r.mu.RLock()
	h, ok := r.items[kind]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unsupported harness %q", kind)
	}
	return h, nil
}
func (r *Registry) SyncCustomHarnesses(list []config.CustomHarnessConfig, stateRoot string) {
	if r == nil {
		return
	}
	norm, err := config.NormalizeCustomHarnesses(list, BuiltinHarnessIDs())
	if err != nil {
		return
	}
	nextByID := make(map[string]config.CustomHarnessConfig, len(norm))
	for _, item := range norm {
		nextByID[item.ID] = item
	}
	var toClose []Harness
	r.mu.Lock()
	if r.items == nil {
		r.items = make(map[string]Harness)
	}
	if r.customConfigs == nil {
		r.customConfigs = make(map[string]config.CustomHarnessConfig)
	}
	for id, h := range r.items {
		bd, isCustom := h.(BinaryDetector)
		if !isCustom || !bd.IsCustom() {
			continue
		}
		nextCfg, keep := nextByID[id]
		if !keep {
			delete(r.items, id)
			delete(r.customConfigs, id)
			toClose = append(toClose, h)
			continue
		}
		if prevCfg, ok := r.customConfigs[id]; !ok || !reflect.DeepEqual(prevCfg, nextCfg) {
			r.items[id] = NewCustomACPHarness(nextCfg, filepath.Join(stateRoot, nextCfg.ID))
			r.customConfigs[id] = config.CloneCustomHarnesses([]config.CustomHarnessConfig{nextCfg})[0]
			toClose = append(toClose, h)
		}
	}
	for _, nextCfg := range norm {
		if _, exists := r.items[nextCfg.ID]; exists {
			continue
		}
		r.items[nextCfg.ID] = NewCustomACPHarness(nextCfg, filepath.Join(stateRoot, nextCfg.ID))
		r.customConfigs[nextCfg.ID] = config.CloneCustomHarnesses([]config.CustomHarnessConfig{nextCfg})[0]
	}
	r.mu.Unlock()
	for _, h := range toClose {
		h.Close()
	}
}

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
	"copilot":   11,
	"kimi":      12,
	"qwen":      13,
	"minimax":   14,
}

func BuiltinHarnessIDs() map[string]bool {
	out := make(map[string]bool, len(harnessOrder))
	for k := range harnessOrder {
		out[k] = true
	}
	return out
}

func IsBuiltinHarness(kind string) bool {
	_, ok := harnessOrder[strings.ToLower(strings.TrimSpace(kind))]
	return ok
}

func (r *Registry) All() []Harness {
	r.mu.RLock()
	out := make([]Harness, 0, len(r.items))
	for _, h := range r.items {
		out = append(out, h)
	}
	r.mu.RUnlock()
	rank := func(k string) int {
		if n, ok := harnessOrder[k]; ok {
			return n
		}
		return len(harnessOrder) + 1
	}
	sort.Slice(out, func(i, j int) bool {
		if ri, rj := rank(out[i].Kind()), rank(out[j].Kind()); ri != rj {
			return ri < rj
		}
		return out[i].Kind() < out[j].Kind()
	})
	return out
}
func (r *Registry) Close() {
	r.mu.RLock()
	items := make([]Harness, 0, len(r.items))
	for _, h := range r.items {
		items = append(items, h)
	}
	r.mu.RUnlock()
	for _, h := range items {
		h.Close()
	}
}

const defaultBinaryCacheTTL = 5 * time.Minute

type binaryStatKey struct {
	path    string
	modTime int64
	size    int64
}

type binaryProbeMeta struct {
	stamp    binaryStatKey
	hasStamp bool
	probedAt time.Time
}

func binaryStatStamp(bin string) (binaryStatKey, bool) {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		return binaryStatKey{}, false
	}
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() {
		return binaryStatKey{}, false
	}
	return binaryStatKey{
		path:    bin,
		modTime: info.ModTime().UnixNano(),
		size:    info.Size(),
	}, true
}

func newBinaryProbeMeta(bin string, now time.Time) binaryProbeMeta {
	stamp, ok := binaryStatStamp(bin)
	return binaryProbeMeta{stamp: stamp, hasStamp: ok, probedAt: now}
}

func (m binaryProbeMeta) isFresh(bin string, now time.Time, ttl time.Duration) bool {
	if m.probedAt.IsZero() {
		return false
	}
	if ttl > 0 && now.Sub(m.probedAt) >= ttl {
		return false
	}
	cur, ok := binaryStatStamp(bin)
	if m.hasStamp {
		if !ok || cur != m.stamp {
			return false
		}
	} else if ok {
		return false
	}
	return true
}

func binaryStatCacheKey(bin string) string {
	bin = strings.TrimSpace(bin)
	if st, ok := binaryStatStamp(bin); ok {
		return fmt.Sprintf("%s|%d|%d", st.path, st.modTime, st.size)
	}
	return bin
}
