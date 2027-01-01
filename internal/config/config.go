package config

import (
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"cmp"
	"fmt"
	"log"
	"maps"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const RoutineDeliveryReceipt, RoutineDeliveryNotify, RoutineDeliveryNone, RoutineFailoverAuto, RoutineFailoverPrimaryOnly, RoutineFailoverManual, RoutineOfflineDefer, RoutineOfflineRunLocal, RoutineOnErrorNotify, RoutineOnErrorTriage, RoutineOnErrorAutoHeal, PermissionModeAuto = "receipt", "notify", "none", "auto", "primary_only", "manual", "defer", "run_local", "notify", "triage", "auto_heal", "auto"
const PermissionModeAsk, PermissionModePlan, PeerPriorityPrimary, PeerPriorityStandard, PeerPriorityOnDemand, PeerPriorityClientOnly, MemoryCoexistenceAuto, MemoryCoexistenceIsolated, MemoryEmbedProviderCustom, MemoryEmbedProviderLocal, BackgroundModelProviderHarness, BackgroundModelProviderOpenAI = "ask", "plan", protocol.PeerPriorityPrimary, protocol.PeerPriorityStandard, protocol.PeerPriorityOnDemand, protocol.PeerPriorityClientOnly, "auto", "isolated", "custom", "local", "harness", "openai"
const DefaultMemorySnapshotMaxChars, DefaultMemoryDreamDailyAt, DefaultMemoryDreamMinMessages, DefaultMemoryEmbedLocalModel, DefaultMemoryEmbedIdleSec, MaxMemoryEmbedIdleSec, DefaultSessionRecentMessages, MaxSessionRecentMessages, DefaultSessionMinRotateTokens, MaxSessionMinRotateTokens, DefaultSessionSeedMaxChars, MaxSessionSeedMaxChars = 12000, "03:30", 4, "embeddinggemma-300m", 300, 3600, 16, 100, 24000, 2000000, 28000, 200000
const DefaultSessionFallbackTTLSec, MaxSessionFallbackTTLSec, DefaultSessionContextWindowTokens, MinSessionContextWindowTokens, MaxSessionContextWindowTokens, DefaultSessionAutoCompactThreshold, MinSessionAutoCompactThreshold, MaxSessionAutoCompactThreshold, DefaultRoutineWatchTimeoutSec, MinRoutineWatchTimeoutSec, MaxRoutineWatchTimeoutSec, DefaultBotTimeoutSec = 300, 86400, 200000, 16000, 4000000, 75, 50, 95, 30, 1, 300, 1800
const LegacyDefaultBotTimeoutSec = 300
const (
	CompactionModeAuto                    = "auto"
	CompactionModePebbleRollover          = "pebble_rollover"
	CompactionModeNative                  = "native"
	DefaultSessionMinCompactGrowthTokens  = 50000
	MinSessionMinCompactGrowthTokens      = 10000
	MaxSessionMinCompactGrowthTokens      = 200000
	DefaultSessionSoftCompactThresholdPct = 50
	MinSessionSoftCompactThresholdPct     = 35
	MaxSessionSoftCompactThresholdPct     = 85
	DefaultSessionIdleCompactGraceSec     = 0
	MaxSessionIdleCompactGraceSec         = 300
	DefaultCompactedRecentMessages        = 4
	DefaultCompactedSeedMaxChars          = 4000
)

type ScheduleConfig struct {
	ID              string   `json:"id,omitempty"`
	Name            string   `json:"name"`
	EveryMinutes    int      `json:"everyMinutes,omitempty"`
	DailyAt         string   `json:"dailyAt,omitempty"`
	Cron            string   `json:"cron,omitempty"`
	RunAt           string   `json:"runAt,omitempty"`
	WebhookTrigger  bool     `json:"webhookTrigger,omitempty"`
	WebhookSecret   string   `json:"webhookSecret,omitempty"`
	WebhookURL      string   `json:"webhookUrl,omitempty"`
	WatchCommand    string   `json:"watchCommand,omitempty"`
	WatchTimeoutSec int      `json:"watchTimeoutSec,omitempty"`
	Prompt          string   `json:"prompt"`
	Harness         string   `json:"harness,omitempty"`
	Model           string   `json:"model,omitempty"`
	MainDelivery    string   `json:"mainDelivery,omitempty"`
	TargetDevice    string   `json:"targetDevice,omitempty"`
	FailoverPolicy  string   `json:"failoverPolicy,omitempty"`
	OfflinePolicy   string   `json:"offlinePolicy,omitempty"`
	OnError         string   `json:"onError,omitempty"`
	Timezone        string   `json:"timezone,omitempty"`
	PermissionMode  string   `json:"permissionMode,omitempty"`
	EnvRefs         []string `json:"envRefs,omitempty"`
	MCPAllow        []string `json:"mcpAllow,omitempty"`
	MCPDeny         []string `json:"mcpDeny,omitempty"`
	RequiresBins    []string `json:"requiresBins,omitempty"`
	SetupCommand    string   `json:"setupCommand,omitempty"`
	WorkloadKey     string   `json:"workloadKey,omitempty"`
	Enabled         *bool    `json:"enabled,omitempty"`
}

func (s ScheduleConfig) EffectiveWatchTimeoutSec() int {
	if s.WatchTimeoutSec <= 0 {
		return DefaultRoutineWatchTimeoutSec
	}
	if s.WatchTimeoutSec < MinRoutineWatchTimeoutSec {
		return MinRoutineWatchTimeoutSec
	}
	if s.WatchTimeoutSec > MaxRoutineWatchTimeoutSec {
		return MaxRoutineWatchTimeoutSec
	}
	return s.WatchTimeoutSec
}
func (s ScheduleConfig) IsEnabled() bool { return s.Enabled == nil || *s.Enabled }
func (s ScheduleConfig) EffectiveID() string {
	if id := strings.TrimSpace(s.ID); id != "" {
		return id
	}
	return slugifyRoutineID(s.Name)
}
func (s ScheduleConfig) EffectiveMainDelivery() string {
	switch strings.ToLower(strings.TrimSpace(s.MainDelivery)) {
	case "", RoutineDeliveryReceipt:
		return RoutineDeliveryReceipt
	case RoutineDeliveryNotify:
		return RoutineDeliveryNotify
	case RoutineDeliveryNone:
		return RoutineDeliveryNone
	default:
		return strings.ToLower(strings.TrimSpace(s.MainDelivery))
	}
}
func (s ScheduleConfig) EffectiveFailoverPolicy() string {
	switch strings.ToLower(strings.TrimSpace(s.FailoverPolicy)) {
	case RoutineFailoverAuto:
		return RoutineFailoverAuto
	case RoutineFailoverPrimaryOnly:
		return RoutineFailoverPrimaryOnly
	case RoutineFailoverManual:
		return RoutineFailoverManual
	case "":
		if td := strings.TrimSpace(s.TargetDevice); td != "" && !strings.EqualFold(td, "auto") {
			return RoutineFailoverPrimaryOnly
		}
		return RoutineFailoverAuto
	default:
		return strings.ToLower(strings.TrimSpace(s.FailoverPolicy))
	}
}
func (s ScheduleConfig) EffectiveOfflinePolicy() string {
	switch strings.ToLower(strings.TrimSpace(s.OfflinePolicy)) {
	case RoutineOfflineRunLocal:
		return RoutineOfflineRunLocal
	default:
		return RoutineOfflineDefer
	}
}
func (s ScheduleConfig) EffectiveOnError() string {
	switch strings.ToLower(strings.TrimSpace(s.OnError)) {
	case "", RoutineOnErrorNotify:
		return RoutineOnErrorNotify
	case RoutineOnErrorTriage:
		return RoutineOnErrorTriage
	case RoutineOnErrorAutoHeal:
		return RoutineOnErrorAutoHeal
	default:
		return strings.ToLower(strings.TrimSpace(s.OnError))
	}
}

type BotConfig struct {
	ID                               string                `json:"id"`
	Name                             string                `json:"name"`
	Tag                              string                `json:"tag,omitempty"`
	Description                      string                `json:"description,omitempty"`
	Avatar                           string                `json:"avatar,omitempty"`
	Color                            string                `json:"color,omitempty"`
	Workspace                        string                `json:"workspace"`
	Harness                          string                `json:"harness,omitempty"`
	Model                            string                `json:"model,omitempty"`
	ModelOptions                     map[string]string     `json:"modelOptions,omitempty"`
	SubagentHarness                  string                `json:"subagentHarness,omitempty"`
	SubagentModel                    string                `json:"subagentModel,omitempty"`
	HarnessInherited, ModelInherited, PermissionModeInherited bool `json:"-"`
	Agent                            string                `json:"agent,omitempty"`
	AutoApprove                      *bool                 `json:"autoApprove,omitempty"`
	PermissionMode                   string                `json:"permissionMode,omitempty"`
	WorkspaceSandbox                 bool                  `json:"workspaceSandbox,omitempty"`
	TimeoutSec                       int                   `json:"timeoutSec,omitempty"`
	TimeoutInherited                 bool                  `json:"-"`
	PrivateSessions                  bool                  `json:"privateSessions,omitempty"`
	DesktopTarget                    string                `json:"desktopTarget,omitempty"`
	ProjectTarget                    string                `json:"projectTarget,omitempty"`
	BrowserMode                      string                `json:"browserMode,omitempty"`
	CoordinatorCanApprove            *bool                 `json:"coordinatorCanApprove,omitempty"`
	AllowedProjects                  []string              `json:"allowedProjects,omitempty"`
	EnvRefs                          []string              `json:"envRefs,omitempty"`
	MCPAllow                         []string              `json:"mcpAllow,omitempty"`
	MCPDeny                          []string              `json:"mcpDeny,omitempty"`
	RequiresBins                     []string              `json:"requiresBins,omitempty"`
	SetupCommand                     string                `json:"setupCommand,omitempty"`
	SessionContext                   *SessionContextConfig `json:"sessionContext,omitempty"`
	Env                              map[string]string     `json:"env,omitempty"`
	Schedules                        []ScheduleConfig      `json:"schedules,omitempty"`
}

func CloneModelOptions(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		nk, nv := strings.TrimSpace(k), strings.TrimSpace(v)
		if nk == "" || nv == "" {
			continue
		}
		out[nk] = nv
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func NormalizeAllowedProjects(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if err := project.ValidateProjectID(id); err != nil {
			return nil, err
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id], out = struct{}{}, append(out, id)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
func CloneAllowedProjects(in []string) []string { return CloneStringSlice(in) }
func cleanLowerASCII(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	if s[0] > ' ' && s[n-1] > ' ' {
		ok := true
		for i := 0; i < n; i++ {
			c := s[i]
			if c >= 0x80 || (c >= 'A' && c <= 'Z') {
				ok = false
				break
			}
		}
		if ok {
			return s
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func cleanUpperASCII(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	if s[0] > ' ' && s[n-1] > ' ' {
		ok := true
		for i := 0; i < n; i++ {
			c := s[i]
			if c >= 0x80 || (c >= 'a' && c <= 'z') {
				ok = false
				break
			}
		}
		if ok {
			return s
		}
	}
	return strings.ToUpper(strings.TrimSpace(s))
}

func IsBlockedVaultEnvKey(key string) bool {
	u := cleanUpperASCII(key)
	if u == "" {
		return true
	}
	if strings.HasPrefix(u, "PEBBLE_") || strings.HasPrefix(u, "BOT_HUB_") || strings.HasPrefix(u, "LD_") || strings.HasPrefix(u, "DYLD_") {
		return true
	}
	switch u {
	case "PATH", "HOME", "USER", "SHELL", "IFS", "ENV", "BASH_ENV", "PYTHONPATH", "NODE_OPTIONS":
		return true
	}
	return false
}
func IsValidVaultEnvRef(ref string) bool {
	s := strings.TrimSpace(ref)
	if s == "" || len(s) > 128 {
		return false
	}
	if strings.HasPrefix(s, "vlt_") {
		if len(s) < 8 || len(s) > 64 {
			return false
		}
		for i := 4; i < len(s); i++ {
			c := s[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
				return false
			}
		}
		return true
	}
	if IsBlockedVaultEnvKey(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}
func NormalizeEnvRefs(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		if !IsValidVaultEnvRef(ref) {
			return nil, fmt.Errorf("invalid envRef %q (expected Vault item ID vlt_... or allowed environment variable name)", raw)
		}
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref], out = struct{}{}, append(out, ref)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
func CloneEnvRefs(in []string) []string { return CloneStringSlice(in) }
func IsValidBinName(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' || c == '+'
		if !ok {
			return false
		}
	}
	return s != "." && s != ".."
}
func NormalizeBinList(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		b := strings.TrimSpace(raw)
		if b == "" {
			continue
		}
		if !IsValidBinName(b) {
			return nil, fmt.Errorf("invalid binary name %q", raw)
		}
		if _, dup := seen[b]; dup {
			continue
		}
		seen[b], out = struct{}{}, append(out, b)
		if len(out) > 32 {
			return nil, fmt.Errorf("too many required binaries (max 32)")
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
func CloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}
func IsValidWorkloadKey(key string) bool {
	s := strings.TrimSpace(key)
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' || c == ':'
		if !ok {
			return false
		}
	}
	return true
}
func NormalizeWorkloadKey(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !IsValidWorkloadKey(s) {
		return "", fmt.Errorf("invalid workloadKey %q (use letters, digits, ., _, -, :)", raw)
	}
	return s, nil
}
func NormalizeSetupCommand(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) > 2048 {
		return "", fmt.Errorf("setupCommand exceeds 2048 characters")
	}
	return s, nil
}
func AllowedProjectsPermit(allowlist []string, projectID string) bool {
	if len(allowlist) == 0 {
		return true
	}
	target, hasConstraint := strings.TrimSpace(projectID), false
	for _, raw := range allowlist {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if hasConstraint = true; target != "" && id == target {
			return true
		}
	}
	return !hasConstraint
}
func (b BotConfig) CanAccessProject(projectID string) bool {
	return AllowedProjectsPermit(b.AllowedProjects, projectID)
}
func (b BotConfig) EffectiveSessionContext(hubCfg *HubConfig) *SessionContextConfig {
	var base *SessionContextConfig
	if hubCfg != nil {
		base = hubCfg.SessionContext
	}
	return base.Merge(b.SessionContext)
}
func (b BotConfig) CanCoordinatorApprove(hubCfg *HubConfig) bool {
	if b.CoordinatorCanApprove != nil {
		return *b.CoordinatorCanApprove
	}
	if hubCfg != nil && hubCfg.CoordinatorCanApprove != nil {
		return *hubCfg.CoordinatorCanApprove
	}
	return false
}
func (b BotConfig) ResolveSubagentTarget(hubCfg *HubConfig, reqHarness, reqModel string) (string, string) {
	reqH, reqM := strings.TrimSpace(reqHarness), strings.TrimSpace(reqModel)
	botH, botM := strings.TrimSpace(b.SubagentHarness), strings.TrimSpace(b.SubagentModel)
	var hubH, hubM string
	if hubCfg != nil {
		hubH, hubM = strings.TrimSpace(hubCfg.SubagentHarness), strings.TrimSpace(hubCfg.SubagentModel)
	}
	targetHarness := cmp.Or(reqH, botH, hubH, b.Harness)
	targetModel := reqM
	if targetModel == "" {
		if botM != "" && (botH == "" || strings.EqualFold(targetHarness, botH)) {
			targetModel = botM
		} else if hubM != "" && (hubH == "" || strings.EqualFold(targetHarness, hubH)) {
			targetModel = hubM
		}
	}
	if targetModel == "" {
		if targetHarness == b.Harness {
			targetModel = b.Model
		} else if hubCfg != nil {
			targetModel = hubCfg.DefaultModelFor(targetHarness)
		}
	}
	return targetHarness, targetModel
}
func (b BotConfig) EffectivePermissionMode() string {
	if pm, err := NormalizePermissionMode(b.PermissionMode); err == nil && pm != "" {
		return pm
	}
	if b.AutoApprove != nil && !*b.AutoApprove {
		return PermissionModeAsk
	}
	return PermissionModeAuto
}
func (b BotConfig) ShouldAutoApprove() bool { return b.EffectivePermissionMode() == PermissionModeAuto }

type DeviceTokenConfig struct {
	ID         string   `json:"id"`
	NodeID     string   `json:"nodeId,omitempty"`
	PeerID     string   `json:"peerId,omitempty"`
	Name       string   `json:"name,omitempty"`
	DeviceName string   `json:"deviceName,omitempty"`
	Platform   string   `json:"platform,omitempty"`
	Token      string   `json:"token,omitempty"`
	TokenHash  string   `json:"tokenHash,omitempty"`
	Scopes     []string `json:"scopes,omitempty"`
	CreatedAt  string   `json:"createdAt,omitempty"`
	Revoked    bool     `json:"revoked,omitempty"`
}
type NodeWorkspaceConfig struct {
	ID              string `json:"id"`
	Name            string `json:"name,omitempty"`
	Path            string `json:"path"`
	IsGit           bool   `json:"isGit,omitempty"`
	DefaultBranch   string `json:"defaultBranch,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	SyncEnabled     *bool  `json:"syncEnabled,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
	RootCommit      string `json:"rootCommit,omitempty"`
	CanonicalOrigin string `json:"canonicalOrigin,omitempty"`
	UpstreamURL     string `json:"upstreamUrl,omitempty"`
}

func (w NodeWorkspaceConfig) IsSyncEnabled() bool {
	return strings.TrimSpace(w.ProjectID) != "" && (w.SyncEnabled == nil || *w.SyncEnabled)
}
func CloneProjectConfig(p project.ProjectConfig) project.ProjectConfig {
	cp := p
	if p.Upstream != nil {
		u := *p.Upstream
		if p.Upstream.MirrorFetch != nil {
			v := *p.Upstream.MirrorFetch
			u.MirrorFetch = &v
		}
		cp.Upstream = &u
	}
	if p.Sync.AutoPush != nil {
		v := *p.Sync.AutoPush
		cp.Sync.AutoPush = &v
	}
	if p.Sync.AutoFetch != nil {
		v := *p.Sync.AutoFetch
		cp.Sync.AutoFetch = &v
	}
	return cp
}
func CloneProjects(in []project.ProjectConfig) []project.ProjectConfig {
	if in == nil {
		return nil
	}
	out := make([]project.ProjectConfig, len(in))
	for i, p := range in {
		out[i] = CloneProjectConfig(p)
	}
	return out
}

// HostLocalASRConfig stores voice recognition service configuration strictly
// scoped to a single host (e.g. a local FunASR/MLX-Whisper/faster-whisper
// endpoint, managed whisper-server idle timeout, and model download mirror).
// It lives under NodeConfig and is NEVER exported in PortableBundle.
type HostLocalASRConfig struct {
	Enabled        bool   `json:"enabled,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	Model          string `json:"model,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	APIKeyVaultRef string `json:"apiKeyVaultRef,omitempty"`
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
}

func (c *HostLocalASRConfig) IsActive() bool {
	return c != nil && c.Enabled && strings.TrimSpace(c.BaseURL) != ""
}

func CloneHostLocalASRConfig(c *HostLocalASRConfig) *HostLocalASRConfig {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

// HostLocalEmbedConfig stores local embedding service configuration strictly
// scoped to a single host (e.g. a local Ollama/vLLM embedding endpoint,
// managed llama-server idle timeout, and model download mirror).
// It lives under NodeConfig and is NEVER exported in PortableBundle.
type HostLocalEmbedConfig struct {
	Enabled        bool   `json:"enabled,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	Model          string `json:"model,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	APIKeyVaultRef string `json:"apiKeyVaultRef,omitempty"`
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
}

func (c *HostLocalEmbedConfig) IsActive() bool {
	return c != nil && c.Enabled && strings.TrimSpace(c.BaseURL) != ""
}

func CloneHostLocalEmbedConfig(c *HostLocalEmbedConfig) *HostLocalEmbedConfig {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

type NodeConfig struct {
	Enabled            bool                  `json:"enabled,omitempty"`
	ID                 string                `json:"id,omitempty"`
	Name               string                `json:"name,omitempty"`
	PriorityTier       string                `json:"priorityTier,omitempty"`
	PriorityWeight     int                   `json:"priorityWeight,omitempty"`
	AlwaysOn           *bool                 `json:"alwaysOn,omitempty"`
	Permissions        []string              `json:"permissions,omitzero"`
	Workspaces         []NodeWorkspaceConfig `json:"workspaces,omitempty"`
	RestrictWorkspaces bool                  `json:"restrictWorkspaces,omitempty"`
	MaxPermissionMode  string                `json:"maxPermissionMode,omitempty"`
	LocalASR           *HostLocalASRConfig   `json:"localAsr,omitempty"`
	LocalEmbed         *HostLocalEmbedConfig `json:"localEmbed,omitempty"`
}

func (n *NodeConfig) EffectivePriorityTier() string {
	if n == nil {
		return protocol.PeerPriorityStandard
	}
	return protocol.EffectivePriorityTier(n.PriorityTier)
}
func (n *NodeConfig) EffectivePriorityWeight() int {
	if n == nil {
		return protocol.DefaultWeightStandard
	}
	return protocol.EffectivePriorityWeight(n.PriorityTier, n.PriorityWeight)
}
func (n *NodeConfig) IsAlwaysOnPrimary() bool {
	if n == nil {
		return false
	}
	return protocol.IsAlwaysOnPrimaryHost(n.PriorityTier, n.AlwaysOn)
}

type HTTPConfig struct {
	Enabled       *bool               `json:"enabled,omitempty"`
	Host          string              `json:"host,omitempty"`
	Port          int                 `json:"port,omitempty"`
	WebhookSecret string              `json:"webhookSecret,omitempty"`
	APIToken      string              `json:"apiToken,omitempty"`
	DeviceTokens  []DeviceTokenConfig `json:"deviceTokens,omitempty"`
	Tailcat       *TailcatConfig      `json:"tailcat,omitempty"`
	Tailscale     *TailscaleConfig    `json:"tailscale,omitempty"`
}
type TailcatConfig struct {
	Enabled    bool   `json:"enabled"`
	DERPMapURL string `json:"derpMapURL,omitempty"`
}
type TailscaleConfig struct {
	Enabled    bool   `json:"enabled"`
	Hostname   string `json:"hostname,omitempty"`
	ControlURL string `json:"controlUrl,omitempty"`
	AuthKey    string `json:"authKey,omitempty"`
}

func (h HTTPConfig) TailcatEnabled() bool   { return h.Tailcat != nil && h.Tailcat.Enabled }
func (h HTTPConfig) TailscaleEnabled() bool { return h.Tailscale != nil && h.Tailscale.Enabled }
func (h HTTPConfig) IsLoopback() bool {
	switch h.Host {
	case "", "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}
func (h HTTPConfig) IsEnabled() bool { return h.Enabled == nil || *h.Enabled }
func (h HTTPConfig) BaseURL() string {
	host := h.Host
	zzSet(host == "" || host == "0.0.0.0", &host, "127.0.0.1")
	port := h.Port
	zzSet(port == 0, &port, 3789)
	return fmt.Sprintf("http://%s:%d", host, port)
}

type PortForwardConfig struct {
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	Target     string `json:"target"`
	RemotePort int    `json:"remotePort"`
	LocalPort  int    `json:"localPort"`
	Enabled    *bool  `json:"enabled,omitempty"`
}

func (p PortForwardConfig) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

type IntranetConfig struct {
	AllowPeerAccess *bool               `json:"allowPeerAccess,omitempty"`
	HiddenPorts     []int               `json:"hiddenPorts,omitempty"`
	Forwards        []PortForwardConfig `json:"forwards,omitempty"`
}

func (c *IntranetConfig) ShouldAllowPeerAccess() bool {
	return c == nil || c.AllowPeerAccess == nil || *c.AllowPeerAccess
}
func CloneIntranetConfig(c *IntranetConfig) *IntranetConfig {
	if c == nil {
		return nil
	}
	cp := IntranetConfig{}
	if c.AllowPeerAccess != nil {
		v := *c.AllowPeerAccess
		cp.AllowPeerAccess = &v
	}
	if len(c.HiddenPorts) > 0 {
		cp.HiddenPorts = append([]int(nil), c.HiddenPorts...)
	}
	if len(c.Forwards) > 0 {
		cp.Forwards = make([]PortForwardConfig, len(c.Forwards))
		for i, f := range c.Forwards {
			fc := f
			if f.Enabled != nil {
				v := *f.Enabled
				fc.Enabled = &v
			}
			cp.Forwards[i] = fc
		}
	}
	return &cp
}

type DesktopConfig struct {
	Mode                  string `json:"mode,omitempty"`
	AutoInstall           bool   `json:"autoInstall,omitempty"`
	Resolution            string `json:"resolution,omitempty"`
	IdleFreezeMinutes     int    `json:"idleFreezeMinutes,omitempty"`
	IdleStopMinutes       int    `json:"idleStopMinutes,omitempty"`
	StopOnlyWhenNoWindows *bool  `json:"stopOnlyWhenNoWindows,omitempty"`
	AllowPeerView         *bool  `json:"allowPeerView,omitempty"`
	AllowPeerControl      *bool  `json:"allowPeerControl,omitempty"`
}

func (d DesktopConfig) ShouldAllowPeerView() bool { return d.AllowPeerView == nil || *d.AllowPeerView }
func (d DesktopConfig) ShouldAllowPeerControl() bool {
	if !d.ShouldAllowPeerView() {
		return false
	}
	return d.AllowPeerControl == nil || *d.AllowPeerControl
}
func (d DesktopConfig) EffectiveMode() string {
	switch strings.ToLower(strings.TrimSpace(d.Mode)) {
	case "native", "virtual":
		return strings.ToLower(strings.TrimSpace(d.Mode))
	default:
		return "auto"
	}
}
func (d DesktopConfig) EffectiveResolution() string {
	res := strings.TrimSpace(d.Resolution)
	return cmp.Or(res, "1440x900")
}
func (d DesktopConfig) EffectiveIdleFreezeMinutes() int {
	if d.IdleFreezeMinutes < 0 {
		return 0
	}
	if d.IdleFreezeMinutes == 0 {
		return 5
	}
	return d.IdleFreezeMinutes
}
func (d DesktopConfig) EffectiveIdleStopMinutes() int {
	if d.IdleStopMinutes < 0 {
		return 0
	}
	if d.IdleStopMinutes == 0 {
		return 30
	}
	return d.IdleStopMinutes
}
func (d DesktopConfig) ShouldStopOnlyWhenNoWindows() bool {
	return d.StopOnlyWhenNoWindows == nil || *d.StopOnlyWhenNoWindows
}

type SyncGitConfig struct {
	Enabled         bool   `json:"enabled"`
	RepoURL         string `json:"repoUrl,omitempty"`
	Branch          string `json:"branch,omitempty"`
	IntervalMinutes int    `json:"intervalMinutes,omitempty"`
}

func (g SyncGitConfig) EffectiveBranch() string {
	if b := strings.TrimSpace(g.Branch); b != "" {
		return b
	}
	return "main"
}
func (g SyncGitConfig) EffectiveIntervalMinutes() int {
	if g.IntervalMinutes <= 0 {
		return 10
	}
	return g.IntervalMinutes
}

type SyncWebDAVConfig struct {
	Enabled  bool   `json:"enabled"`
	Prefix   string `json:"prefix,omitempty"`
	ReadOnly *bool  `json:"readOnly,omitempty"`
}

func (w SyncWebDAVConfig) EffectivePrefix() string {
	p := strings.TrimSpace(w.Prefix)
	if p == "" {
		return "/webdav"
	}
	zzSet(!strings.HasPrefix(p, "/"), &p, "/"+p)
	p = strings.TrimRight(p, "/")
	return cmp.Or(p, "/webdav")
}
func (w SyncWebDAVConfig) IsReadOnly() bool { return w.ReadOnly == nil || *w.ReadOnly }

type SyncPeerConfig struct {
	ID                  string `json:"id,omitempty"`
	Label               string `json:"label,omitempty"`
	URL                 string `json:"url"`
	Token               string `json:"token,omitempty"`
	Priority            int    `json:"priority,omitempty"`
	PriorityTier        string `json:"priorityTier,omitempty"`
	AlwaysOn            *bool  `json:"alwaysOn,omitempty"`
	ProtocolVersion     int    `json:"protocolVersion,omitempty"`
	MinSupportedVersion string `json:"minSupportedVersion,omitempty"`
}
type SyncConfig struct {
	Role               string            `json:"role,omitempty"`
	Priority           int               `json:"priority,omitempty"`
	ClusterName        string            `json:"clusterName,omitempty"`
	AutoSync           *bool             `json:"autoSync,omitempty"`
	IntervalSec        int               `json:"intervalSec,omitempty"`
	DebounceMs         int               `json:"debounceMs,omitempty"`
	PeerURL            string            `json:"peerUrl,omitempty"`
	PeerToken          string            `json:"peerToken,omitempty"`
	Peers              []SyncPeerConfig  `json:"peers,omitempty"`
	FailoverTimeoutSec int               `json:"failoverTimeoutSec,omitempty"`
	Git                *SyncGitConfig    `json:"git,omitempty"`
	WebDAV             *SyncWebDAVConfig `json:"webdav,omitempty"`
}

func (s *SyncConfig) AutoSyncEnabled() bool { return s == nil || s.AutoSync == nil || *s.AutoSync }
func (s *SyncConfig) EffectivePriority() int {
	if s != nil && s.Priority > 0 {
		return s.Priority
	}
	if s.EffectiveRole() == "standby" {
		return 20
	}
	return 10
}
func (s *SyncConfig) HigherPriorityPeers() []SyncPeerConfig {
	if s == nil {
		return nil
	}
	selfPrio := s.EffectivePriority()
	var out []SyncPeerConfig
	seen := make(map[string]bool)
	for _, p := range s.Peers {
		u := strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if u == "" || seen[u] {
			continue
		}
		prio := p.Priority
		zzSet(prio <= 0, &prio, 10)
		if prio < selfPrio {
			p.URL, p.Priority, seen[u] = u, prio, true
			out = append(out, p)
		}
	}
	if len(out) == 0 && s.EffectiveRole() == "standby" {
		if u := strings.TrimRight(strings.TrimSpace(s.PeerURL), "/"); u != "" {
			out = append(out, SyncPeerConfig{ID: "primary", URL: u, Token: s.PeerToken, Priority: 10})
		}
	}
	return out
}
func (s *SyncConfig) EffectiveFailoverTimeout() time.Duration {
	if s == nil || s.FailoverTimeoutSec <= 0 {
		return 90 * time.Second
	}
	return time.Duration(s.FailoverTimeoutSec) * time.Second
}
func (s *SyncConfig) EffectiveRole() string {
	if s == nil {
		return "primary"
	}
	switch strings.ToLower(strings.TrimSpace(s.Role)) {
	case "standby":
		return "standby"
	default:
		return "primary"
	}
}
func (s *SyncConfig) GitEnabled() bool    { return s != nil && s.Git != nil && s.Git.Enabled }
func (s *SyncConfig) WebDAVEnabled() bool { return s != nil && s.WebDAV != nil && s.WebDAV.Enabled }
func (s *SyncConfig) WebDAVReadOnly() bool {
	if s == nil || s.WebDAV == nil {
		return true
	}
	return s.WebDAV.IsReadOnly()
}

type APNsConfig struct {
	KeyPath    string `json:"keyPath,omitempty"`
	KeyPEM     string `json:"keyPem,omitempty"`
	KeyID      string `json:"keyId,omitempty"`
	TeamID     string `json:"teamId,omitempty"`
	BundleID   string `json:"bundleId,omitempty"`
	DefaultEnv string `json:"defaultEnv,omitempty"`
}
type PushCategoriesConfig struct {
	Bot                  *bool `json:"bot,omitempty"`
	ApprovalsAndTakeover *bool `json:"approvalsAndTakeover,omitempty"`
	ProjectSync          *bool `json:"projectSync,omitempty"`
	Quota                *bool `json:"quota,omitempty"`
	SystemAndMesh        *bool `json:"systemAndMesh,omitempty"`
}

func ClonePushCategoriesConfig(c PushCategoriesConfig) PushCategoriesConfig {
	return PushCategoriesConfig{
		Bot:                  cloneBoolPtr(c.Bot),
		ApprovalsAndTakeover: cloneBoolPtr(c.ApprovalsAndTakeover),
		ProjectSync:          cloneBoolPtr(c.ProjectSync),
		Quota:                cloneBoolPtr(c.Quota),
		SystemAndMesh:        cloneBoolPtr(c.SystemAndMesh),
	}
}

func (c PushCategoriesConfig) IsZero() bool {
	return c.Bot == nil && c.ApprovalsAndTakeover == nil && c.ProjectSync == nil && c.Quota == nil && c.SystemAndMesh == nil
}

func PushCategoriesEqual(a, b PushCategoriesConfig) bool {
	return boolPtrDefaultTrue(a.Bot) == boolPtrDefaultTrue(b.Bot) &&
		boolPtrDefaultTrue(a.ApprovalsAndTakeover) == boolPtrDefaultTrue(b.ApprovalsAndTakeover) &&
		boolPtrDefaultTrue(a.ProjectSync) == boolPtrDefaultTrue(b.ProjectSync) &&
		boolPtrDefaultTrue(a.Quota) == boolPtrDefaultTrue(b.Quota) &&
		boolPtrDefaultTrue(a.SystemAndMesh) == boolPtrDefaultTrue(b.SystemAndMesh)
}

// QuotaAlertsConfig stores cluster-synced quota alert thresholds and quiet hours.
type QuotaAlertsConfig struct {
	Enabled                bool              `json:"enabled"`
	WarnPercent            int               `json:"warnPercent"`
	CriticalPercent        int               `json:"criticalPercent"`
	HysteresisPercent      int               `json:"hysteresisPercent"`
	BurnFastPercentPerHour int               `json:"burnFastPercentPerHour"`
	DailyCap               int               `json:"dailyCap"`
	ResetNotify            bool              `json:"resetNotify"`
	ResetSoonMinutes       int               `json:"resetSoonMinutes"`
	ResetSoonOnlyWhenLow   bool              `json:"resetSoonOnlyWhenLow"`
	CriticalBypassDND      bool              `json:"criticalBypassDnd"`
	QuietHoursEnabled      bool              `json:"quietHoursEnabled"`
	QuietHoursStart        string            `json:"quietHoursStart"`
	QuietHoursEnd          string            `json:"quietHoursEnd"`
	AccountAliases         map[string]string `json:"accountAliases,omitempty"`
	UpdatedAt              string            `json:"updatedAt,omitempty"`
	UpdatedBy              string            `json:"updatedBy,omitempty"`
}

func DefaultQuotaAlertsConfig() QuotaAlertsConfig {
	return QuotaAlertsConfig{
		Enabled:                false,
		WarnPercent:            20,
		CriticalPercent:        5,
		HysteresisPercent:      5,
		BurnFastPercentPerHour: 30,
		DailyCap:               10,
		ResetNotify:            true,
		ResetSoonMinutes:       0,
		ResetSoonOnlyWhenLow:   true,
		CriticalBypassDND:      true,
		QuietHoursEnabled:      false,
		QuietHoursStart:        "23:00",
		QuietHoursEnd:          "08:00",
		AccountAliases:         map[string]string{},
	}
}

func CloneQuotaAlertsConfig(q *QuotaAlertsConfig) *QuotaAlertsConfig {
	if q == nil {
		return nil
	}
	cp := *q
	if q.AccountAliases != nil {
		cp.AccountAliases = maps.Clone(q.AccountAliases)
	}
	return &cp
}

func QuotaAlertsEqual(a, b *QuotaAlertsConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Enabled == b.Enabled &&
		a.WarnPercent == b.WarnPercent &&
		a.CriticalPercent == b.CriticalPercent &&
		a.HysteresisPercent == b.HysteresisPercent &&
		a.BurnFastPercentPerHour == b.BurnFastPercentPerHour &&
		a.DailyCap == b.DailyCap &&
		a.ResetNotify == b.ResetNotify &&
		a.ResetSoonMinutes == b.ResetSoonMinutes &&
		a.ResetSoonOnlyWhenLow == b.ResetSoonOnlyWhenLow &&
		a.CriticalBypassDND == b.CriticalBypassDND &&
		a.QuietHoursEnabled == b.QuietHoursEnabled &&
		a.QuietHoursStart == b.QuietHoursStart &&
		a.QuietHoursEnd == b.QuietHoursEnd &&
		maps.Equal(a.AccountAliases, b.AccountAliases) &&
		strings.TrimSpace(a.UpdatedAt) == strings.TrimSpace(b.UpdatedAt) &&
		strings.TrimSpace(a.UpdatedBy) == strings.TrimSpace(b.UpdatedBy)
}

func boolPtrDefaultTrue(v *bool) bool { return v == nil || *v }

// IsKindEnabled reports whether a push notification kind is allowed by the
// configured category toggles. Unset categories default to true.
func (c PushCategoriesConfig) IsKindEnabled(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch {
	case k == "quota_test":
		return true
	case k == "approval" || k == "question" || k == "secret" || k == "takeover" || k == "card":
		return boolPtrDefaultTrue(c.ApprovalsAndTakeover)
	case k == "project_diverged" || k == "project_sync_failed":
		return boolPtrDefaultTrue(c.ProjectSync)
	case strings.HasPrefix(k, "quota_") || k == "task_paused_quota":
		return boolPtrDefaultTrue(c.Quota)
	case k == "mesh_join_request" || strings.HasPrefix(k, "system_"):
		return boolPtrDefaultTrue(c.SystemAndMesh)
	default:
		return boolPtrDefaultTrue(c.Bot)
	}
}

type PushConfig struct {
	Enabled    *bool                `json:"enabled,omitempty"`
	RelayURL   string               `json:"relayUrl,omitempty"`
	APNs       APNsConfig           `json:"apns,omitempty"`
	Categories PushCategoriesConfig `json:"categories,omitempty"`
}

func (p PushConfig) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

type MemoryDreamConfig struct {
	Enabled        *bool  `json:"enabled,omitempty"`
	DailyAt        string `json:"dailyAt,omitempty"`
	Model          string `json:"model,omitempty"`
	MinNewMessages int    `json:"minNewMessages,omitempty"`
}
type MemoryEmbedConfig struct {
	Enabled        bool   `json:"enabled"`
	Provider       string `json:"provider,omitempty"`
	LocalModel     string `json:"localModel,omitempty"`
	PreferredHost  string `json:"preferredHost,omitempty"`
	OwnerHostID    string `json:"ownerHostId,omitempty"`
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	APIKeyVaultRef string `json:"apiKeyVaultRef,omitempty"`
	Model          string `json:"model,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}
type BackgroundModelConfig struct {
	Provider       string `json:"provider,omitempty"`
	Harness        string `json:"harness,omitempty"`
	Model          string `json:"model,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	APIKeyVaultRef string `json:"apiKeyVaultRef,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}

func (b *BackgroundModelConfig) EffectiveProvider() string {
	if b == nil {
		return BackgroundModelProviderHarness
	}
	if strings.EqualFold(strings.TrimSpace(b.Provider), BackgroundModelProviderOpenAI) {
		return BackgroundModelProviderOpenAI
	}
	return BackgroundModelProviderHarness
}
func (b *BackgroundModelConfig) IsConfigured() bool {
	if b == nil {
		return false
	}
	if b.EffectiveProvider() == BackgroundModelProviderOpenAI {
		return strings.TrimSpace(b.BaseURL) != "" && strings.TrimSpace(b.Model) != ""
	}
	return strings.TrimSpace(b.Harness) != "" || strings.TrimSpace(b.Model) != ""
}
func CloneBackgroundModelConfig(b *BackgroundModelConfig) *BackgroundModelConfig {
	if b == nil {
		return nil
	}
	cp := *b
	return &cp
}

const (
	VoiceASRProviderLocal  = "local"
	VoiceASRProviderCustom = "custom"
	DefaultVoiceLocalModel = "whisper-large-v3-turbo-q5"
	MaxVoiceASRIdleSec     = 86400
	DefaultVoiceASRIdleSec = 300
	MaxVoiceVocabularyLen  = 256
	MaxVoiceVocabTermRunes = 80
)

type VoiceASRConfig struct {
	Provider       string `json:"provider,omitempty"`
	LocalModel     string `json:"localModel,omitempty"`
	PreferredHost  string `json:"preferredHost,omitempty"`
	OwnerHostID    string `json:"ownerHostId,omitempty"`
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	Model          string `json:"model,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	APIKeyVaultRef string `json:"apiKeyVaultRef,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}

func (v *VoiceASRConfig) EffectiveProvider() string {
	if v == nil {
		return ""
	}
	p := strings.ToLower(strings.TrimSpace(v.Provider))
	if p == VoiceASRProviderLocal {
		return VoiceASRProviderLocal
	}
	if p == VoiceASRProviderCustom {
		return VoiceASRProviderCustom
	}
	if strings.TrimSpace(v.BaseURL) != "" || strings.TrimSpace(v.OwnerHostID) != "" {
		return VoiceASRProviderCustom
	}
	if strings.TrimSpace(v.LocalModel) != "" {
		return VoiceASRProviderLocal
	}
	return ""
}

func (v *VoiceASRConfig) EffectiveLocalModel() string {
	if v == nil {
		return DefaultVoiceLocalModel
	}
	if m := strings.ToLower(strings.TrimSpace(v.LocalModel)); m != "" {
		return m
	}
	return DefaultVoiceLocalModel
}

func (v *VoiceASRConfig) IsConfigured() bool {
	if v == nil {
		return false
	}
	switch v.EffectiveProvider() {
	case VoiceASRProviderLocal:
		return true
	case VoiceASRProviderCustom:
		return strings.TrimSpace(v.BaseURL) != "" || strings.TrimSpace(v.OwnerHostID) != ""
	default:
		return false
	}
}

func CloneVoiceASRConfig(v *VoiceASRConfig) *VoiceASRConfig {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

type VoicePrefsConfig struct {
	Language         string   `json:"language,omitempty"`
	PolishEnabled    *bool    `json:"polishEnabled,omitempty"`
	CustomVocabulary []string `json:"customVocabulary,omitempty"`
	UpdatedAt        string   `json:"updatedAt,omitempty"`
}

func (v *VoicePrefsConfig) EffectiveLanguage() string {
	if v == nil {
		return "auto"
	}
	switch strings.ToLower(strings.TrimSpace(v.Language)) {
	case "zh", "en", "auto":
		return strings.ToLower(strings.TrimSpace(v.Language))
	default:
		return "auto"
	}
}

func (v *VoicePrefsConfig) EffectivePolishEnabled() bool {
	if v == nil || v.PolishEnabled == nil {
		return true
	}
	return *v.PolishEnabled
}

func NormalizeVoiceVocabulary(terms []string) []string {
	if len(terms) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(terms))
	out := make([]string, 0, len(terms))
	for _, raw := range terms {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		runes := []rune(t)
		if len(runes) > MaxVoiceVocabTermRunes {
			t = string(runes[:MaxVoiceVocabTermRunes])
		}
		key := strings.ToLower(t)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
		if len(out) >= MaxVoiceVocabularyLen {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func CloneVoicePrefsConfig(v *VoicePrefsConfig) *VoicePrefsConfig {
	if v == nil {
		return nil
	}
	cp := *v
	if v.PolishEnabled != nil {
		b := *v.PolishEnabled
		cp.PolishEnabled = &b
	}
	if len(v.CustomVocabulary) > 0 {
		cp.CustomVocabulary = append([]string(nil), v.CustomVocabulary...)
	}
	return &cp
}

type MemoryConfig struct {
	Enabled                 *bool              `json:"enabled,omitempty"`
	Coexistence             string             `json:"coexistence,omitempty"`
	SnapshotMaxChars        int                `json:"snapshotMaxChars,omitempty"`
	DisableClaudeAutoMemory *bool              `json:"disableClaudeAutoMemory,omitempty"`
	Dream                   *MemoryDreamConfig `json:"dream,omitempty"`
	Embedding               *MemoryEmbedConfig `json:"embedding,omitempty"`
	UpdatedAt               string             `json:"updatedAt,omitempty"`
}

func (m *MemoryConfig) IsEnabled() bool { return m == nil || m.Enabled == nil || *m.Enabled }
func (m *MemoryConfig) EffectiveCoexistence() string {
	if m != nil && strings.EqualFold(strings.TrimSpace(m.Coexistence), MemoryCoexistenceIsolated) {
		return MemoryCoexistenceIsolated
	}
	return MemoryCoexistenceAuto
}
func (m *MemoryConfig) EffectiveSnapshotMaxChars() int {
	if m == nil || m.SnapshotMaxChars <= 0 {
		return DefaultMemorySnapshotMaxChars
	}
	return m.SnapshotMaxChars
}
func (m *MemoryConfig) ShouldDisableClaudeAutoMemory() bool {
	return m == nil || m.DisableClaudeAutoMemory == nil || *m.DisableClaudeAutoMemory
}
func (m *MemoryConfig) DreamEnabled() bool {
	if !m.IsEnabled() {
		return false
	}
	return m == nil || m.Dream == nil || m.Dream.Enabled == nil || *m.Dream.Enabled
}
func (m *MemoryConfig) EffectiveDreamDailyAt() string {
	if m != nil && m.Dream != nil {
		if d := strings.TrimSpace(m.Dream.DailyAt); d != "" {
			return d
		}
	}
	return DefaultMemoryDreamDailyAt
}
func (m *MemoryConfig) EffectiveDreamModel() string {
	if m != nil && m.Dream != nil {
		return strings.TrimSpace(m.Dream.Model)
	}
	return ""
}
func (m *MemoryConfig) EffectiveDreamMinNewMessages() int {
	if m != nil && m.Dream != nil && m.Dream.MinNewMessages > 0 {
		return m.Dream.MinNewMessages
	}
	return DefaultMemoryDreamMinMessages
}
func (m *MemoryConfig) EffectiveEmbedding() MemoryEmbedConfig {
	if m == nil || m.Embedding == nil {
		return MemoryEmbedConfig{Provider: MemoryEmbedProviderCustom, LocalModel: DefaultMemoryEmbedLocalModel, IdleTimeoutSec: DefaultMemoryEmbedIdleSec}
	}
	provider := strings.ToLower(strings.TrimSpace(m.Embedding.Provider))
	zzSet(provider != MemoryEmbedProviderLocal, &provider, MemoryEmbedProviderCustom)
	localModel := strings.ToLower(strings.TrimSpace(m.Embedding.LocalModel))
	localModel = cmp.Or(localModel, DefaultMemoryEmbedLocalModel)
	idleSec := m.Embedding.IdleTimeoutSec
	zzSet(idleSec <= 0, &idleSec, DefaultMemoryEmbedIdleSec)
	return MemoryEmbedConfig{Enabled: m.Embedding.Enabled, Provider: provider, LocalModel: localModel, IdleTimeoutSec: idleSec, MirrorURL: strings.TrimSpace(m.Embedding.MirrorURL), BaseURL: strings.TrimSpace(m.Embedding.BaseURL), APIKey: strings.TrimSpace(m.Embedding.APIKey), APIKeyVaultRef: strings.TrimSpace(m.Embedding.APIKeyVaultRef), Model: strings.TrimSpace(m.Embedding.Model)}
}

type SessionContextConfig struct {
	AutoRotate              *bool           `json:"autoRotate,omitempty"`
	HarnessAutoRotate       map[string]bool `json:"harnessAutoRotate,omitempty"`
	ClearHarnessAutoRotate  bool            `json:"-"`
	RecentMessages          *int            `json:"recentMessages,omitempty"`
	MinRotateTokens         int             `json:"minRotateTokens,omitempty"`
	SeedMaxChars            int             `json:"seedMaxChars,omitempty"`
	FallbackTTLSec          int             `json:"fallbackTtlSec,omitempty"`
	HarnessDefaultTTLSec    map[string]int  `json:"harnessDefaultTtlSec,omitempty"`
	ClearHarnessDefaultTTL  bool            `json:"-"`
	ShowContextStats        *bool           `json:"showContextStats,omitempty"`
	ContextWindowTokens     int             `json:"contextWindowTokens,omitempty"`
	ClearContextWindow      bool            `json:"-"`
	AutoCompactThresholdPct int             `json:"autoCompactThresholdPct,omitempty"`
	CompactionMode          string          `json:"compactionMode,omitempty"`
	MinCompactGrowthTokens  int             `json:"minCompactGrowthTokens,omitempty"`
	SoftCompactThresholdPct int             `json:"softCompactThresholdPct,omitempty"`
	IdleCompactGraceSec     int             `json:"idleCompactGraceSec,omitempty"`
	UpdatedAt               string          `json:"updatedAt,omitempty"`
}

func (s *SessionContextConfig) IsAutoRotate() bool {
	if s == nil || s.AutoRotate == nil {
		return false
	}
	return *s.AutoRotate
}
func (s *SessionContextConfig) IsAutoRotateForHarness(harnessKind string) bool {
	if s != nil && len(s.HarnessAutoRotate) > 0 {
		norm := strings.ToLower(strings.TrimSpace(harnessKind))
		if norm != "" {
			for k, v := range s.HarnessAutoRotate {
				if strings.ToLower(strings.TrimSpace(k)) == norm {
					return v
				}
			}
		}
	}
	return s.IsAutoRotate()
}
func (s *SessionContextConfig) EffectiveManualTTLForHarness(harnessKind string) int {
	if s == nil || len(s.HarnessDefaultTTLSec) == 0 {
		return 0
	}
	norm := strings.ToLower(strings.TrimSpace(harnessKind))
	if norm == "" {
		return 0
	}
	for k, v := range s.HarnessDefaultTTLSec {
		if strings.ToLower(strings.TrimSpace(k)) == norm && v > 0 {
			return v
		}
	}
	return 0
}
func (s *SessionContextConfig) ShouldShowContextStats() bool {
	return s != nil && s.ShowContextStats != nil && *s.ShowContextStats
}
func (s *SessionContextConfig) HasExplicitContextWindow() bool {
	return s != nil && s.ContextWindowTokens > 0
}
func (s *SessionContextConfig) EffectiveContextWindowTokens() int {
	if s == nil || s.ContextWindowTokens <= 0 {
		return DefaultSessionContextWindowTokens
	}
	return s.ContextWindowTokens
}
func (s *SessionContextConfig) EffectiveAutoCompactThresholdPct() int {
	if s == nil || s.AutoCompactThresholdPct <= 0 {
		return DefaultSessionAutoCompactThreshold
	}
	if s.AutoCompactThresholdPct < MinSessionAutoCompactThreshold {
		return MinSessionAutoCompactThreshold
	}
	if s.AutoCompactThresholdPct > MaxSessionAutoCompactThreshold {
		return MaxSessionAutoCompactThreshold
	}
	return s.AutoCompactThresholdPct
}
func (s *SessionContextConfig) EffectiveCompactionMode() string {
	if s == nil {
		return CompactionModeAuto
	}
	switch strings.ToLower(strings.TrimSpace(s.CompactionMode)) {
	case CompactionModePebbleRollover:
		return CompactionModePebbleRollover
	case CompactionModeNative:
		return CompactionModeNative
	default:
		return CompactionModeAuto
	}
}
func (s *SessionContextConfig) EffectiveMinCompactGrowthTokens() int {
	if s == nil || s.MinCompactGrowthTokens <= 0 {
		return DefaultSessionMinCompactGrowthTokens
	}
	if s.MinCompactGrowthTokens < MinSessionMinCompactGrowthTokens {
		return MinSessionMinCompactGrowthTokens
	}
	if s.MinCompactGrowthTokens > MaxSessionMinCompactGrowthTokens {
		return MaxSessionMinCompactGrowthTokens
	}
	return s.MinCompactGrowthTokens
}
func (s *SessionContextConfig) EffectiveSoftCompactThresholdPct() int {
	if s == nil || s.SoftCompactThresholdPct <= 0 {
		return DefaultSessionSoftCompactThresholdPct
	}
	if s.SoftCompactThresholdPct < MinSessionSoftCompactThresholdPct {
		return MinSessionSoftCompactThresholdPct
	}
	if s.SoftCompactThresholdPct > MaxSessionSoftCompactThresholdPct {
		return MaxSessionSoftCompactThresholdPct
	}
	return s.SoftCompactThresholdPct
}
func (s *SessionContextConfig) EffectiveIdleCompactGraceSec() int {
	if s == nil || s.IdleCompactGraceSec == 0 {
		return DefaultSessionIdleCompactGraceSec
	}
	if s.IdleCompactGraceSec < 0 {
		return 0
	}
	if s.IdleCompactGraceSec > MaxSessionIdleCompactGraceSec {
		return MaxSessionIdleCompactGraceSec
	}
	return s.IdleCompactGraceSec
}
func (s *SessionContextConfig) EffectiveRecentMessages() int {
	if s == nil || s.RecentMessages == nil {
		return DefaultSessionRecentMessages
	}
	n := *s.RecentMessages
	if n < 0 {
		return 0
	}
	if n > MaxSessionRecentMessages {
		return MaxSessionRecentMessages
	}
	return n
}
func (s *SessionContextConfig) EffectiveCompactedRecentMessages() int {
	n := s.EffectiveRecentMessages()
	if n > DefaultCompactedRecentMessages {
		return DefaultCompactedRecentMessages
	}
	return n
}
func (s *SessionContextConfig) EffectiveMinRotateTokens() int {
	if s == nil || s.MinRotateTokens <= 0 {
		return DefaultSessionMinRotateTokens
	}
	return s.MinRotateTokens
}
func (s *SessionContextConfig) EffectiveSeedMaxChars() int {
	if s == nil || s.SeedMaxChars <= 0 {
		return DefaultSessionSeedMaxChars
	}
	return s.SeedMaxChars
}
func (s *SessionContextConfig) EffectiveCompactedSeedMaxChars() int {
	n := s.EffectiveSeedMaxChars()
	if n > DefaultCompactedSeedMaxChars {
		return DefaultCompactedSeedMaxChars
	}
	return n
}
func (s *SessionContextConfig) EffectiveFallbackTTLSec() int {
	if s == nil || s.FallbackTTLSec <= 0 {
		return DefaultSessionFallbackTTLSec
	}
	return s.FallbackTTLSec
}
func (s *SessionContextConfig) Merge(override *SessionContextConfig) *SessionContextConfig {
	out := &SessionContextConfig{}
	if s != nil {
		if *out = *s; s.AutoRotate != nil {
			v := *s.AutoRotate
			out.AutoRotate = &v
		}
		if s.RecentMessages != nil {
			v := *s.RecentMessages
			out.RecentMessages = &v
		}
		if s.ShowContextStats != nil {
			v := *s.ShowContextStats
			out.ShowContextStats = &v
		}
		out.HarnessAutoRotate = nil
		out.HarnessDefaultTTLSec = nil
	}
	clearAutoRotate := override != nil && override.ClearHarnessAutoRotate
	if !clearAutoRotate {
		baseLen := 0
		if s != nil {
			baseLen = len(s.HarnessAutoRotate)
		}
		overLen := 0
		if override != nil {
			overLen = len(override.HarnessAutoRotate)
		}
		if baseLen > 0 || overLen > 0 {
			merged := make(map[string]bool, baseLen+overLen)
			if s != nil {
				for k, v := range s.HarnessAutoRotate {
					if nk := cleanLowerASCII(k); nk != "" {
						merged[nk] = v
					}
				}
			}
			if override != nil {
				for k, v := range override.HarnessAutoRotate {
					if nk := cleanLowerASCII(k); nk != "" {
						merged[nk] = v
					}
				}
			}
			if len(merged) > 0 {
				out.HarnessAutoRotate = merged
			}
		}
	}
	clearDefaultTTL := override != nil && override.ClearHarnessDefaultTTL
	if !clearDefaultTTL {
		baseLen := 0
		if s != nil {
			baseLen = len(s.HarnessDefaultTTLSec)
		}
		overLen := 0
		if override != nil {
			overLen = len(override.HarnessDefaultTTLSec)
		}
		if baseLen > 0 || overLen > 0 {
			merged := make(map[string]int, baseLen+overLen)
			if s != nil {
				for k, v := range s.HarnessDefaultTTLSec {
					if nk := cleanLowerASCII(k); nk != "" && v > 0 {
						merged[nk] = v
					}
				}
			}
			if override != nil {
				for k, v := range override.HarnessDefaultTTLSec {
					nk := cleanLowerASCII(k)
					if nk == "" {
						continue
					}
					if v <= 0 {
						delete(merged, nk)
					} else {
						merged[nk] = v
					}
				}
			}
			if len(merged) > 0 {
				out.HarnessDefaultTTLSec = merged
			}
		}
	}
	if override != nil {
		if override.AutoRotate != nil {
			v := *override.AutoRotate
			out.AutoRotate = &v
		}
		out.ClearHarnessAutoRotate = false
		if override.RecentMessages != nil {
			v := *override.RecentMessages
			out.RecentMessages = &v
		}
		if override.MinRotateTokens > 0 {
			out.MinRotateTokens = override.MinRotateTokens
		}
		if override.SeedMaxChars > 0 {
			out.SeedMaxChars = override.SeedMaxChars
		}
		if override.FallbackTTLSec > 0 {
			out.FallbackTTLSec = override.FallbackTTLSec
		}
		if out.ClearHarnessDefaultTTL = false; override.ShowContextStats != nil {
			v := *override.ShowContextStats
			out.ShowContextStats = &v
		}
		if override.ClearContextWindow {
			out.ContextWindowTokens = 0
		} else if override.ContextWindowTokens > 0 {
			out.ContextWindowTokens = override.ContextWindowTokens
		}
		out.ClearContextWindow = false
		if override.AutoCompactThresholdPct > 0 {
			out.AutoCompactThresholdPct = override.AutoCompactThresholdPct
		}
		if mode := strings.TrimSpace(override.CompactionMode); mode != "" {
			out.CompactionMode = mode
		}
		if override.MinCompactGrowthTokens > 0 {
			out.MinCompactGrowthTokens = override.MinCompactGrowthTokens
		}
		if override.SoftCompactThresholdPct > 0 {
			out.SoftCompactThresholdPct = override.SoftCompactThresholdPct
		}
		if override.IdleCompactGraceSec != 0 {
			out.IdleCompactGraceSec = override.IdleCompactGraceSec
		}
		if ts := strings.TrimSpace(override.UpdatedAt); ts != "" {
			out.UpdatedAt = ts
		}
	}
	out.UpdatedAt = strings.TrimSpace(out.UpdatedAt)
	return out
}

type MeshConfig struct {
	Enabled              *bool    `json:"enabled,omitempty"`
	MeshID               string   `json:"meshId,omitempty"`
	ListenAddr           string   `json:"listenAddr,omitempty"`
	RelayAddr            string   `json:"relayAddr,omitempty"`
	RelayToken           string   `json:"relayToken,omitempty"`
	LinuxFwmark          uint32   `json:"linuxFwmark,omitempty"`
	DeviceOrder          []string `json:"deviceOrder,omitempty"`
	OnDemandDevices      []string `json:"onDemandDevices,omitempty"`
	DeviceOrderUpdatedAt string   `json:"deviceOrderUpdatedAt,omitempty"`
}

func (m *MeshConfig) IsEnabled() bool { return m == nil || m.Enabled == nil || *m.Enabled }
func (m *MeshConfig) EffectiveMeshID() string {
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m.MeshID)
}
func (m *MeshConfig) EffectiveListenAddr() string {
	if m != nil {
		if addr := strings.TrimSpace(m.ListenAddr); addr != "" {
			return addr
		}
	}
	return ":4433"
}
func (m *MeshConfig) EffectiveRelayAddr() string {
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m.RelayAddr)
}
func (m *MeshConfig) EffectiveRelayToken() string {
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m.RelayToken)
}
func (m *MeshConfig) EffectiveLinuxFwmark() uint32 {
	if raw := strings.TrimSpace(os.Getenv("PEBBLE_MESH_LINUX_FWMARK")); raw != "" {
		if v, err := strconv.ParseUint(raw, 0, 32); err == nil {
			return uint32(v)
		}
	}
	if m == nil {
		return 0
	}
	return m.LinuxFwmark
}
func CloneMeshConfig(m *MeshConfig) *MeshConfig {
	if m == nil {
		return nil
	}
	cp := *m
	if m.Enabled != nil {
		v := *m.Enabled
		cp.Enabled = &v
	}
	if m.DeviceOrder != nil {
		cp.DeviceOrder = append([]string(nil), m.DeviceOrder...)
	}
	if m.OnDemandDevices != nil {
		cp.OnDemandDevices = append([]string(nil), m.OnDemandDevices...)
	}
	return &cp
}

type CustomHarnessConfig struct {
	ID            string            `json:"id"`
	Label         string            `json:"label,omitempty"`
	Command       string            `json:"command"`
	Args          []string          `json:"args,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	EnvRefs       []string          `json:"envRefs,omitempty"`
	ConfigDirFlag string            `json:"configDirFlag,omitempty"`
	ConfigDir     string            `json:"configDir,omitempty"`
	DefaultModels []string          `json:"defaultModels,omitempty"`
	Summary       string            `json:"summary,omitempty"`
}

func isCustomHarnessID(id string) bool {
	if len(id) == 0 || len(id) > 48 {
		return false
	}
	c0 := id[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isCustomHarnessEnvKey(k string) bool {
	if len(k) == 0 {
		return false
	}
	c0 := k[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(k); i++ {
		c := k[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func CloneCustomHarnesses(in []CustomHarnessConfig) []CustomHarnessConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]CustomHarnessConfig, len(in))
	for i, item := range in {
		cp := item
		if len(item.Args) > 0 {
			cp.Args = append([]string(nil), item.Args...)
		} else {
			cp.Args = nil
		}
		if len(item.Env) > 0 {
			cp.Env = maps.Clone(item.Env)
		} else {
			cp.Env = nil
		}
		if len(item.EnvRefs) > 0 {
			cp.EnvRefs = append([]string(nil), item.EnvRefs...)
		} else {
			cp.EnvRefs = nil
		}
		if len(item.DefaultModels) > 0 {
			cp.DefaultModels = append([]string(nil), item.DefaultModels...)
		} else {
			cp.DefaultModels = nil
		}
		out[i] = cp
	}
	return out
}

func NormalizeCustomHarnesses(list []CustomHarnessConfig, reserved map[string]bool) ([]CustomHarnessConfig, error) {
	if len(list) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(list))
	out := make([]CustomHarnessConfig, 0, len(list))
	for i, raw := range list {
		id := strings.ToLower(strings.TrimSpace(raw.ID))
		if !isCustomHarnessID(id) {
			return nil, fmt.Errorf("customHarnesses[%d]: invalid id %q (must match ^[a-z0-9][a-z0-9_-]{0,47}$)", i, raw.ID)
		}
		if reserved[id] {
			return nil, fmt.Errorf("customHarnesses[%d]: id %q collides with a built-in harness", i, id)
		}
		if seen[id] {
			return nil, fmt.Errorf("customHarnesses[%d]: duplicate id %q", i, id)
		}
		seen[id] = true

		label := strings.TrimSpace(raw.Label)
		if label == "" {
			label = id
		}
		if utf8.RuneCountInString(label) > 64 {
			return nil, fmt.Errorf("customHarnesses[%d] (%s): label must be at most 64 characters", i, id)
		}

		cmd := strings.TrimSpace(raw.Command)
		if cmd == "" {
			return nil, fmt.Errorf("customHarnesses[%d] (%s): command is required", i, id)
		}
		if strings.ContainsAny(cmd, "\x00\r\n") {
			return nil, fmt.Errorf("customHarnesses[%d] (%s): command contains invalid control characters", i, id)
		}

		var args []string
		for _, a := range raw.Args {
			a = strings.TrimSpace(a)
			if a == "" {
				continue
			}
			if strings.ContainsRune(a, '\x00') {
				return nil, fmt.Errorf("customHarnesses[%d] (%s): arg contains NUL byte", i, id)
			}
			args = append(args, a)
		}

		var env map[string]string
		if len(raw.Env) > 0 {
			env = make(map[string]string, len(raw.Env))
			for k, v := range raw.Env {
				nk := strings.TrimSpace(k)
				if !isCustomHarnessEnvKey(nk) {
					return nil, fmt.Errorf("customHarnesses[%d] (%s): invalid env key %q", i, id, k)
				}
				if strings.ContainsRune(v, '\x00') {
					return nil, fmt.Errorf("customHarnesses[%d] (%s): env %q contains NUL byte", i, id, nk)
				}
				env[nk] = v
			}
		}

		cfgDirFlag := strings.TrimSpace(raw.ConfigDirFlag)
		if cfgDirFlag != "" {
			if !strings.HasPrefix(cfgDirFlag, "-") || strings.ContainsRune(cfgDirFlag, '\x00') || strings.IndexFunc(cfgDirFlag, unicode.IsSpace) >= 0 {
				return nil, fmt.Errorf("customHarnesses[%d] (%s): invalid configDirFlag %q", i, id, raw.ConfigDirFlag)
			}
		}

		cfgDir := strings.TrimSpace(raw.ConfigDir)
		if cfgDir != "" {
			if cfgDir == "." || cfgDir == ".." || strings.Contains(cfgDir, "..") || strings.ContainsAny(cfgDir, "/\\\x00") {
				return nil, fmt.Errorf("customHarnesses[%d] (%s): invalid configDir %q", i, id, raw.ConfigDir)
			}
		}

		var models []string
		for _, m := range raw.DefaultModels {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			models = append(models, m)
		}

		summary := strings.TrimSpace(raw.Summary)
		if utf8.RuneCountInString(summary) > 160 {
			return nil, fmt.Errorf("customHarnesses[%d] (%s): summary must be at most 160 characters", i, id)
		}

		out = append(out, CustomHarnessConfig{
			ID:            id,
			Label:         label,
			Command:       cmd,
			Args:          args,
			Env:           env,
			EnvRefs:       SanitizePortableEnvRefs(raw.EnvRefs),
			ConfigDirFlag: cfgDirFlag,
			ConfigDir:     cfgDir,
			DefaultModels: models,
			Summary:       summary,
		})
	}
	return out, nil
}

const (
	DefaultVaultAutoLockSeconds  = 900
	MaxVaultAutoLockSeconds      = 86400
	DefaultClipboardClearSeconds = 60
	MaxClipboardClearSeconds     = 300
)

// VaultSecurityConfig stores cross-app Vault lock, clipboard auto-clear, and
// biometric reveal/autofill preferences synced across Pebble and pebble-remote-desktop.
type VaultSecurityConfig struct {
	VaultAutoLockSeconds     int    `json:"vaultAutoLockSeconds"`
	VaultLockOnSleep         *bool  `json:"vaultLockOnSleep,omitempty"`
	ClipboardClearSeconds    int    `json:"clipboardClearSeconds"`
	RequireBiometricAutofill *bool  `json:"requireBiometricAutofill,omitempty"`
	UpdatedAt                string `json:"updatedAt,omitempty"`
	UpdatedBy                string `json:"updatedBy,omitempty"`
}

// EffectiveVaultLockOnSleep returns true unless explicitly disabled.
func (v *VaultSecurityConfig) EffectiveVaultLockOnSleep() bool {
	if v == nil || v.VaultLockOnSleep == nil {
		return true
	}
	return *v.VaultLockOnSleep
}

// EffectiveRequireBiometricAutofill returns true unless explicitly disabled.
func (v *VaultSecurityConfig) EffectiveRequireBiometricAutofill() bool {
	if v == nil || v.RequireBiometricAutofill == nil {
		return true
	}
	return *v.RequireBiometricAutofill
}

// CloneVaultSecurityConfig returns a deep copy of v, or nil when v is nil.
func CloneVaultSecurityConfig(v *VaultSecurityConfig) *VaultSecurityConfig {
	if v == nil {
		return nil
	}
	cp := *v
	cp.VaultLockOnSleep = cloneBoolPtr(v.VaultLockOnSleep)
	cp.RequireBiometricAutofill = cloneBoolPtr(v.RequireBiometricAutofill)
	return &cp
}

const CurrentConfigSchemaVersion = 1

type HubConfig struct {
	ProjectRoot, ConfigPath         string                  `json:"-"`
	ConfigVetoReason                string                  `json:"-"`
	SchemaVersion                   int                     `json:"schemaVersion,omitempty"`
	PrimaryBotID                    string                  `json:"primaryBotId,omitempty"`
	PinnedBots                      []string                `json:"pinnedBots,omitempty"`
	PinnedBotsUpdatedAt             string                  `json:"pinnedBotsUpdatedAt,omitempty"`
	DefaultHarness                  string                  `json:"defaultHarness,omitempty"`
	DefaultHarnessUpdatedAt         string                  `json:"defaultHarnessUpdatedAt,omitempty"`
	CustomHarnesses                 []CustomHarnessConfig   `json:"customHarnesses,omitempty"`
	CustomHarnessesUpdatedAt        string                  `json:"customHarnessesUpdatedAt,omitempty"`
	DefaultPermissionMode           string                  `json:"defaultPermissionMode,omitempty"`
	DefaultPermissionModeUpdatedAt  string                  `json:"defaultPermissionModeUpdatedAt,omitempty"`
	GlobalPermissionModeMigrated    bool                    `json:"globalPermissionModeMigrated,omitempty"`
	GlobalModelHarnessMigrated      bool                    `json:"globalModelHarnessMigrated,omitempty"`
	HostLocalServicesMigrated       bool                    `json:"hostLocalServicesMigrated,omitempty"`
	DefaultRunningSendMode          string                  `json:"defaultRunningSendMode,omitempty"`
	DefaultRunningSendModeUpdatedAt string                  `json:"defaultRunningSendModeUpdatedAt,omitempty"`
	DefaultTimezone                 string                  `json:"defaultTimezone,omitempty"`
	DefaultTimezoneUpdatedAt        string                  `json:"defaultTimezoneUpdatedAt,omitempty"`
	CoordinatorCanApprove           *bool                   `json:"coordinatorCanApprove,omitempty"`
	CoordinatorCanApproveUpdatedAt  string                  `json:"coordinatorCanApproveUpdatedAt,omitempty"`
	StrictHarnessIsolation              *bool                   `json:"strictHarnessIsolation,omitempty"`
	StrictHarnessIsolationUpdatedAt     string                  `json:"strictHarnessIsolationUpdatedAt,omitempty"`
	ComposerPredictionsEnabled          *bool                   `json:"composerPredictionsEnabled,omitempty"`
	ComposerPredictionsEnabledUpdatedAt string                  `json:"composerPredictionsEnabledUpdatedAt,omitempty"`
	DefaultModel                    string                  `json:"defaultModel,omitempty"`
	DefaultModels                   map[string]string       `json:"defaultModels,omitempty"`
	DefaultModelsUpdatedAt          string                  `json:"defaultModelsUpdatedAt,omitempty"`
	OnboardingCompleted             bool                    `json:"onboardingCompleted,omitempty"`
	DesktopHarness                  string                  `json:"desktopHarness,omitempty"`
	DesktopModel                    string                  `json:"desktopModel,omitempty"`
	DesktopWorkerUpdatedAt          string                  `json:"desktopWorkerUpdatedAt,omitempty"`
	SubagentHarness                 string                  `json:"subagentHarness,omitempty"`
	SubagentModel                   string                  `json:"subagentModel,omitempty"`
	SubagentWorkerUpdatedAt         string                  `json:"subagentWorkerUpdatedAt,omitempty"`
	Desktop                         DesktopConfig           `json:"desktop,omitempty"`
	Intranet                        *IntranetConfig         `json:"intranet,omitempty"`
	BackgroundModel                 *BackgroundModelConfig  `json:"backgroundModel,omitempty"`
	VoicePolishModel                *BackgroundModelConfig  `json:"voicePolishModel,omitempty"`
	VoiceASR                        *VoiceASRConfig         `json:"voiceAsr,omitempty"`
	VoicePrefs                      *VoicePrefsConfig       `json:"voicePrefs,omitempty"`
	VaultSecurity                   *VaultSecurityConfig    `json:"vaultSecurity,omitempty"`
	MCPAllow                        []string                `json:"mcpAllow,omitempty"`
	MCPDeny                         []string                `json:"mcpDeny,omitempty"`
	MCPPolicyUpdatedAt              string                  `json:"mcpPolicyUpdatedAt,omitempty"`
	QuotaAlerts                     *QuotaAlertsConfig      `json:"quotaAlerts,omitempty"`
	UIMode                          *UIModeConfig           `json:"uiMode,omitempty"`
	OpenCodeServerURL               string                  `json:"opencodeServerUrl,omitempty"`
	SharedDir                       string                  `json:"sharedDir,omitempty"`
	StateFile                       string                  `json:"stateFile,omitempty"`
	MessagesDir                     string                  `json:"messagesDir,omitempty"`
	HTTP                            HTTPConfig              `json:"http,omitempty"`
	Mesh                            *MeshConfig             `json:"mesh,omitempty"`
	Node                            *NodeConfig             `json:"node,omitempty"`
	Sync                            *SyncConfig             `json:"sync,omitempty"`
	Projects                        []project.ProjectConfig `json:"projects,omitempty"`
	Push                            PushConfig              `json:"push,omitempty"`
	PushCategoriesUpdatedAt         string                  `json:"pushCategoriesUpdatedAt,omitempty"`
	PushCategoriesUpdatedBy         string                  `json:"pushCategoriesUpdatedBy,omitempty"`
	Memory                          *MemoryConfig           `json:"memory,omitempty"`
	SessionContext                  *SessionContextConfig   `json:"sessionContext,omitempty"`
	ConfigHistory                   *ConfigHistoryConfig    `json:"configHistory,omitempty"`
	Bots                            []BotConfig             `json:"bots"`
}

// ConfigHistoryConfig configures local Git-backed automatic snapshots of
// sanitized portable configuration. It is strictly local to each node and
// never exported in PortableBundle.
type ConfigHistoryConfig struct {
	Enabled *bool  `json:"enabled,omitempty"`
	RepoDir string `json:"repoDir,omitempty"`
}

func (c *ConfigHistoryConfig) IsEnabled() bool {
	return c == nil || c.Enabled == nil || *c.Enabled
}

func (b BotConfig) EffectiveBrowserMode() string {
	switch cleanLowerASCII(b.BrowserMode) {
	case "isolated":
		return "isolated"
	case "attach":
		return "attach"
	default:
		return "auto"
	}
}

const RunningSendModeSteer, RunningSendModeQueue = "steer", "queue"

func NormalizeRunningSendMode(mode string) (string, error) {
	switch cleanLowerASCII(mode) {
	case "", RunningSendModeSteer:
		return RunningSendModeSteer, nil
	case RunningSendModeQueue:
		return RunningSendModeQueue, nil
	default:
		return "", fmt.Errorf("invalid defaultRunningSendMode %q (must be \"steer\" or \"queue\")", mode)
	}
}
func (c *HubConfig) EffectiveDefaultRunningSendMode() string {
	if c != nil {
		if m, err := NormalizeRunningSendMode(c.DefaultRunningSendMode); err == nil && m != "" {
			return m
		}
	}
	return RunningSendModeSteer
}

const (
	RoutineTimezoneSyncNone    = "none"
	RoutineTimezoneSyncInherit = "inherit"
	RoutineTimezoneSyncSet     = "set"
)

func NormalizeRoutineTimezoneSyncMode(mode string) (string, error) {
	switch cleanLowerASCII(mode) {
	case "", RoutineTimezoneSyncNone:
		return RoutineTimezoneSyncNone, nil
	case RoutineTimezoneSyncInherit:
		return RoutineTimezoneSyncInherit, nil
	case RoutineTimezoneSyncSet:
		return RoutineTimezoneSyncSet, nil
	default:
		return "", fmt.Errorf("invalid syncPinnedRoutines %q (must be \"none\", \"inherit\", or \"set\")", mode)
	}
}
func NormalizeTimezone(tz string) (string, error) {
	trimmed := strings.TrimSpace(tz)
	if trimmed == "" {
		return "", nil
	}
	if strings.EqualFold(trimmed, "local") {
		return "", fmt.Errorf("invalid timezone %q: use an explicit IANA timezone name or leave empty", trimmed)
	}
	if _, err := ResolveLocation(trimmed); err != nil {
		return "", err
	}
	return trimmed, nil
}
func (s ScheduleConfig) UsesTimezone() bool {
	return strings.TrimSpace(s.DailyAt) != "" || strings.TrimSpace(s.Cron) != "" || strings.TrimSpace(s.RunAt) != ""
}
func (c *HubConfig) EffectiveDefaultTimezone() string {
	if c != nil {
		if tz := strings.TrimSpace(c.DefaultTimezone); tz != "" {
			if norm, err := NormalizeTimezone(tz); err == nil && norm != "" {
				return norm
			} else if err != nil {
				log.Printf("[config] WARN: invalid defaultTimezone %q (%v); falling back to node local timezone", tz, err)
			}
		}
	}
	return ""
}
func (c *HubConfig) EffectiveDefaultLocation() *time.Location {
	if c != nil {
		if tz := strings.TrimSpace(c.DefaultTimezone); tz != "" {
			if norm, err := NormalizeTimezone(tz); err == nil && norm != "" {
				if loc, lerr := ResolveLocation(norm); lerr == nil && loc != nil {
					return loc
				}
			} else if err != nil {
				log.Printf("[config] WARN: invalid defaultTimezone %q (%v); falling back to node local timezone", tz, err)
			}
		}
	}
	return time.Local
}
func TimezoneMatchesMigrationSource(routineTZ, fromTZ, toTZ string, ref time.Time) bool {
	rtz := strings.TrimSpace(routineTZ)
	if rtz == "" {
		return false
	}
	ftz := strings.TrimSpace(fromTZ)
	ttz := strings.TrimSpace(toTZ)
	if ftz != "" && rtz == ftz {
		return true
	}
	if ttz != "" && rtz == ttz {
		return false
	}
	if ref.IsZero() {
		ref = time.Now()
	}
	locR, err := ResolveLocation(rtz)
	if err != nil || locR == nil {
		return false
	}
	var locFrom *time.Location
	if ftz != "" {
		if lf, lerr := ResolveLocation(ftz); lerr == nil && lf != nil {
			locFrom = lf
		} else {
			return false
		}
	} else {
		locFrom = time.Local
	}
	_, offR := ref.In(locR).Zone()
	_, offFrom := ref.In(locFrom).Zone()
	if offR != offFrom {
		return false
	}
	if ttz != "" {
		if locTo, lerr := ResolveLocation(ttz); lerr == nil && locTo != nil {
			_, offTo := ref.In(locTo).Zone()
			if offTo == offFrom {
				return false
			}
		}
	}
	return true
}
func (c *HubConfig) EffectiveStrictHarnessIsolation() bool {
	if c != nil && c.StrictHarnessIsolation != nil {
		return *c.StrictHarnessIsolation
	}
	return true
}
func (c *HubConfig) EffectiveComposerPredictionsEnabled() bool {
	if c != nil && c.ComposerPredictionsEnabled != nil {
		return *c.ComposerPredictionsEnabled
	}
	return true
}
func (c *HubConfig) EffectiveDefaultPermissionMode() string {
	if c != nil {
		if pm, err := NormalizePermissionMode(c.DefaultPermissionMode); err == nil && pm != "" {
			return pm
		}
	}
	return PermissionModeAuto
}
func (c *HubConfig) EffectivePrimaryBotID() string {
	if c == nil || len(c.Bots) == 0 {
		return ""
	}
	if want := strings.TrimSpace(c.PrimaryBotID); want != "" {
		for _, b := range c.Bots {
			if strings.TrimSpace(b.ID) == want {
				return want
			}
		}
	}
	for _, b := range c.Bots {
		if strings.TrimSpace(b.ID) == "assistant" {
			return "assistant"
		}
	}
	return strings.TrimSpace(c.Bots[0].ID)
}
func (c *HubConfig) EffectiveDefaultHarness() string {
	if c != nil {
		if h := strings.TrimSpace(c.DefaultHarness); h != "" {
			return h
		}
	}
	return "opencode"
}
func (c *HubConfig) DefaultModelFor(harness string) string {
	if m := c.DefaultModels[harness]; m != "" {
		return expandEnv(m)
	}
	if c.DefaultModel == "" {
		return ""
	}
	if strings.Contains(c.DefaultModel, "/") {
		switch harness {
		case "", "opencode", "pi":
			return c.DefaultModel
		}
		return ""
	}
	if dh := strings.TrimSpace(c.DefaultHarness); dh != "" && harness != "" && !strings.EqualFold(harness, dh) {
		return ""
	}
	return c.DefaultModel
}
