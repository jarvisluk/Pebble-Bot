package config

import (
	"bot-hub/internal/project"
	"fmt"
	"strings"
	"time"
)

const (
	RoutineDeliveryReceipt = "receipt"
	RoutineDeliveryNotify  = "notify"
	RoutineDeliveryNone    = "none"

	RoutineFailoverAuto        = "auto"
	RoutineFailoverPrimaryOnly = "primary_only"
	RoutineFailoverManual      = "manual"

	RoutineOfflineDefer    = "defer"
	RoutineOfflineRunLocal = "run_local"

	PermissionModeAuto = "auto"
	PermissionModeAsk  = "ask"
	PermissionModePlan = "plan"

	MemoryCoexistenceAuto     = "auto"
	MemoryCoexistenceIsolated = "isolated"

	MemoryEmbedProviderCustom = "custom"
	MemoryEmbedProviderLocal  = "local"

	DefaultMemorySnapshotMaxChars = 12000
	DefaultMemoryDreamDailyAt     = "03:30"
	DefaultMemoryDreamMinMessages = 4
	DefaultMemoryEmbedLocalModel  = "embeddinggemma-300m"
	DefaultMemoryEmbedIdleSec     = 300
	MaxMemoryEmbedIdleSec         = 3600

	DefaultSessionRecentMessages       = 16
	MaxSessionRecentMessages           = 100
	DefaultSessionMinRotateTokens      = 24000
	MaxSessionMinRotateTokens          = 2000000
	DefaultSessionSeedMaxChars         = 28000
	MaxSessionSeedMaxChars             = 200000
	DefaultSessionFallbackTTLSec       = 300
	MaxSessionFallbackTTLSec           = 86400
	DefaultSessionContextWindowTokens  = 300000
	MinSessionContextWindowTokens      = 16000
	MaxSessionContextWindowTokens      = 4000000
	DefaultSessionAutoCompactThreshold = 75
	MinSessionAutoCompactThreshold     = 50
	MaxSessionAutoCompactThreshold     = 95

	DefaultRoutineWatchTimeoutSec = 30
	MinRoutineWatchTimeoutSec     = 1
	MaxRoutineWatchTimeoutSec     = 300
)

type ScheduleConfig struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	EveryMinutes    int    `json:"everyMinutes,omitempty"`
	DailyAt         string `json:"dailyAt,omitempty"`         // "HH:MM" in Timezone (or local time)
	Cron            string `json:"cron,omitempty"`            // 5-field, 6-field (with seconds), or @every/@daily
	RunAt           string `json:"runAt,omitempty"`           // one-shot RFC3339 or local-in-timezone "YYYY-MM-DD HH:MM"
	WebhookTrigger  bool   `json:"webhookTrigger,omitempty"`
	WebhookSecret   string `json:"webhookSecret,omitempty"`
	WebhookURL      string `json:"webhookUrl,omitempty"`
	WatchCommand    string `json:"watchCommand,omitempty"`    // optional shell probe command for zero-token change detection
	WatchTimeoutSec int    `json:"watchTimeoutSec,omitempty"` // default 30, valid 1..300
	Prompt          string `json:"prompt"`
	Model           string `json:"model,omitempty"`
	MainDelivery    string `json:"mainDelivery,omitempty"`   // "receipt" (default) | "notify" | "none"
	FailoverPolicy  string `json:"failoverPolicy,omitempty"` // "auto" (default) | "primary_only" | "manual"
	OfflinePolicy   string `json:"offlinePolicy,omitempty"`  // "defer" (default) | "run_local"
	Timezone        string `json:"timezone,omitempty"`       // optional IANA timezone
	PermissionMode  string `json:"permissionMode,omitempty"` // "" (follow bot) | "auto" | "plan"
	Enabled         *bool  `json:"enabled,omitempty"`
}

// EffectiveWatchTimeoutSec returns the normalized watch probe timeout in seconds (default 30, clamped 1..300).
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

func (s ScheduleConfig) IsEnabled() bool {
	return s.Enabled == nil || *s.Enabled
}

// EffectiveID returns the routine's ID, or a normalized slug derived from Name.
func (s ScheduleConfig) EffectiveID() string {
	if id := strings.TrimSpace(s.ID); id != "" {
		return id
	}
	return slugifyRoutineID(s.Name)
}

// EffectiveMainDelivery returns the normalized main-session delivery mode ("receipt", "notify", or "none").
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

// EffectiveFailoverPolicy returns the normalized failover policy ("auto", "primary_only", or "manual").
func (s ScheduleConfig) EffectiveFailoverPolicy() string {
	switch strings.ToLower(strings.TrimSpace(s.FailoverPolicy)) {
	case "", RoutineFailoverAuto:
		return RoutineFailoverAuto
	case RoutineFailoverPrimaryOnly:
		return RoutineFailoverPrimaryOnly
	case RoutineFailoverManual:
		return RoutineFailoverManual
	default:
		return strings.ToLower(strings.TrimSpace(s.FailoverPolicy))
	}
}

// EffectiveOfflinePolicy returns the normalized offline policy ("defer" default, or "run_local").
func (s ScheduleConfig) EffectiveOfflinePolicy() string {
	switch strings.ToLower(strings.TrimSpace(s.OfflinePolicy)) {
	case RoutineOfflineRunLocal:
		return RoutineOfflineRunLocal
	default:
		return RoutineOfflineDefer
	}
}

type BotConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	Color       string `json:"color,omitempty"`
	Workspace   string `json:"workspace"`
	Harness     string `json:"harness,omitempty"` // default: "opencode"
	Model       string `json:"model,omitempty"`
	// ModelInherited is true when Model came from the hub default rather
	// than the bot's own config.
	ModelInherited  bool              `json:"-"`
	Agent           string            `json:"agent,omitempty"`
	AutoApprove     *bool             `json:"autoApprove,omitempty"`    // legacy fallback: false -> "ask"
	PermissionMode  string            `json:"permissionMode,omitempty"` // "auto" (default) | "ask" | "plan" (legacy "edit" -> "ask")
	TimeoutSec      int               `json:"timeoutSec,omitempty"`     // default: 300
	PrivateSessions bool              `json:"privateSessions,omitempty"`
	DesktopTarget         string                `json:"desktopTarget,omitempty"`
	BrowserMode           string                `json:"browserMode,omitempty"` // "" | "auto" | "isolated" | "attach"
	CoordinatorCanApprove *bool                 `json:"coordinatorCanApprove,omitempty"`
	SessionContext        *SessionContextConfig `json:"sessionContext,omitempty"`
	Env                   map[string]string     `json:"env,omitempty"`
	Schedules             []ScheduleConfig      `json:"schedules,omitempty"`
}

// EffectiveSessionContext resolves the bot's session rotation and seeding config
// by merging any per-bot overrides over the hub-level defaults.
func (b BotConfig) EffectiveSessionContext(hubCfg *HubConfig) *SessionContextConfig {
	var base *SessionContextConfig
	if hubCfg != nil {
		base = hubCfg.SessionContext
	}
	return base.Merge(b.SessionContext)
}

// CanCoordinatorApprove reports whether the bot may approve/reject its own worker tasks' permission prompts.
func (b BotConfig) CanCoordinatorApprove(hubCfg *HubConfig) bool {
	if b.CoordinatorCanApprove != nil {
		return *b.CoordinatorCanApprove
	}
	if hubCfg != nil && hubCfg.CoordinatorCanApprove != nil {
		return *hubCfg.CoordinatorCanApprove
	}
	return false
}

// EffectivePermissionMode returns the normalized permission mode ("auto", "ask", or "plan"; legacy "edit" maps to "ask").
func (b BotConfig) EffectivePermissionMode() string {
	if pm, err := NormalizePermissionMode(b.PermissionMode); err == nil && pm != "" {
		return pm
	}
	if b.AutoApprove != nil && !*b.AutoApprove {
		return PermissionModeAsk
	}
	return PermissionModeAuto
}

func (b BotConfig) ShouldAutoApprove() bool {
	return b.EffectivePermissionMode() == PermissionModeAuto
}

// DeviceTokenConfig defines a scoped per-device bearer credential for remote nodes.
type DeviceTokenConfig struct {
	ID        string   `json:"id"`
	NodeID    string   `json:"nodeId,omitempty"`
	Name      string   `json:"name,omitempty"`
	Token     string   `json:"token,omitempty"`
	TokenHash string   `json:"tokenHash,omitempty"`
	Scopes    []string `json:"scopes,omitempty"`
	Revoked   bool     `json:"revoked,omitempty"`
}

// NodeWorkspaceConfig defines an authorized workspace directory exposed by a node.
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

// IsSyncEnabled reports whether project Git sync is enabled for this workspace mount.
func (w NodeWorkspaceConfig) IsSyncEnabled() bool {
	return strings.TrimSpace(w.ProjectID) != "" && (w.SyncEnabled == nil || *w.SyncEnabled)
}

// CloneProjectConfig returns a deep copy of p so callers can mutate pointers safely.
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

// CloneProjects returns a deep copy of a ProjectConfig slice.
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

// NodeConfig configures local node agent capabilities when acting as a remote executor.
type NodeConfig struct {
	Enabled           bool                  `json:"enabled,omitempty"`
	ID                string                `json:"id,omitempty"`
	Name              string                `json:"name,omitempty"`
	Permissions       []string              `json:"permissions,omitempty"`
	Workspaces        []NodeWorkspaceConfig `json:"workspaces,omitempty"`
	MaxPermissionMode string                `json:"maxPermissionMode,omitempty"`
}

type HTTPConfig struct {
	Enabled       *bool  `json:"enabled,omitempty"` // default: true
	Host          string `json:"host,omitempty"`    // default: "127.0.0.1"
	Port          int    `json:"port,omitempty"`    // default: 3789
	WebhookSecret string `json:"webhookSecret,omitempty"`
	// APIToken guards the Web UI and /api/*. Required when Host is not loopback.
	APIToken string `json:"apiToken,omitempty"`
	// DeviceTokens stores optional scoped per-device credentials alongside APIToken.
	DeviceTokens []DeviceTokenConfig `json:"deviceTokens,omitempty"`
	// Tailcat exposes the same server through a Tailcat tunnel (no Tailscale account needed).
	Tailcat *TailcatConfig `json:"tailcat,omitempty"`
	// Tailscale exposes the same server inside the user's Tailscale tailnet via tsnet.
	Tailscale *TailscaleConfig `json:"tailscale,omitempty"`
}

type TailcatConfig struct {
	Enabled    bool   `json:"enabled"`
	DERPMapURL string `json:"derpMapURL,omitempty"` // optional self-hosted DERP map (https)
}

type TailscaleConfig struct {
	Enabled    bool   `json:"enabled"`
	Hostname   string `json:"hostname,omitempty"`
	ControlURL string `json:"controlUrl,omitempty"`
	AuthKey    string `json:"authKey,omitempty"`
}

func (h HTTPConfig) TailcatEnabled() bool { return h.Tailcat != nil && h.Tailcat.Enabled }

func (h HTTPConfig) TailscaleEnabled() bool { return h.Tailscale != nil && h.Tailscale.Enabled }

// IsLoopback reports whether the server only listens on a loopback address.
func (h HTTPConfig) IsLoopback() bool {
	switch h.Host {
	case "", "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func (h HTTPConfig) IsEnabled() bool {
	return h.Enabled == nil || *h.Enabled
}

func (h HTTPConfig) BaseURL() string {
	host := h.Host
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	port := h.Port
	if port == 0 {
		port = 3789
	}
	return fmt.Sprintf("http://%s:%d", host, port)
}

type DesktopConfig struct {
	Mode                  string `json:"mode,omitempty"`                  // "auto" (default) | "native" | "virtual"
	AutoInstall           bool   `json:"autoInstall,omitempty"`           // auto install headless deps on startup
	Resolution            string `json:"resolution,omitempty"`            // default "1440x900"
	IdleFreezeMinutes     int    `json:"idleFreezeMinutes,omitempty"`     // default 5; <0 disables auto-freeze
	IdleStopMinutes       int    `json:"idleStopMinutes,omitempty"`       // default 30; <0 disables auto-stop
	StopOnlyWhenNoWindows *bool  `json:"stopOnlyWhenNoWindows,omitempty"` // default true
	AllowPeerView         *bool  `json:"allowPeerView,omitempty"`         // local-only ceiling, default true
	AllowPeerControl      *bool  `json:"allowPeerControl,omitempty"`      // local-only ceiling, default true
}

// ShouldAllowPeerView reports whether cluster peer hosts may view this machine's screen (default true).
func (d DesktopConfig) ShouldAllowPeerView() bool {
	return d.AllowPeerView == nil || *d.AllowPeerView
}

// ShouldAllowPeerControl reports whether cluster peer hosts may inject mouse/keyboard input (default true).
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
	if res == "" {
		return "1440x900"
	}
	return res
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
	Branch          string `json:"branch,omitempty"`          // default: "main"
	IntervalMinutes int    `json:"intervalMinutes,omitempty"` // default: 10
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
	Prefix   string `json:"prefix,omitempty"`   // default: "/webdav"
	ReadOnly *bool  `json:"readOnly,omitempty"` // default: true
}

func (w SyncWebDAVConfig) EffectivePrefix() string {
	p := strings.TrimSpace(w.Prefix)
	if p == "" {
		return "/webdav"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/webdav"
	}
	return p
}

func (w SyncWebDAVConfig) IsReadOnly() bool {
	return w.ReadOnly == nil || *w.ReadOnly
}

type SyncPeerConfig struct {
	ID       string `json:"id,omitempty"`
	Label    string `json:"label,omitempty"`
	URL      string `json:"url"`
	Token    string `json:"token,omitempty"`
	Priority int    `json:"priority,omitempty"` // smaller number = higher priority (e.g. 10 primary, 20 standby)
}

type SyncConfig struct {
	Role               string            `json:"role,omitempty"`     // "primary" (default) | "standby"
	Priority           int               `json:"priority,omitempty"` // default: primary=10, standby=20
	ClusterName        string            `json:"clusterName,omitempty"`
	AutoSync           *bool             `json:"autoSync,omitempty"` // default true when peers exist
	IntervalSec        int               `json:"intervalSec,omitempty"`
	DebounceMs         int               `json:"debounceMs,omitempty"`
	PeerURL            string            `json:"peerUrl,omitempty"`
	PeerToken          string            `json:"peerToken,omitempty"`
	Peers              []SyncPeerConfig  `json:"peers,omitempty"`
	FailoverTimeoutSec int               `json:"failoverTimeoutSec,omitempty"` // default: 90
	Git                *SyncGitConfig    `json:"git,omitempty"`
	WebDAV             *SyncWebDAVConfig `json:"webdav,omitempty"`
}

func (s *SyncConfig) AutoSyncEnabled() bool {
	return s == nil || s.AutoSync == nil || *s.AutoSync
}

func (s *SyncConfig) EffectivePriority() int {
	if s != nil && s.Priority > 0 {
		return s.Priority
	}
	if s.EffectiveRole() == "standby" {
		return 20
	}
	return 10
}

// HigherPriorityPeers returns all configured peers whose priority is strictly
// higher (smaller number) than the local host's effective priority.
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
		if prio <= 0 {
			prio = 10
		}
		if prio < selfPrio {
			p.URL = u
			p.Priority = prio
			seen[u] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 && s.EffectiveRole() == "standby" {
		if u := strings.TrimRight(strings.TrimSpace(s.PeerURL), "/"); u != "" {
			out = append(out, SyncPeerConfig{
				ID:       "primary",
				URL:      u,
				Token:    s.PeerToken,
				Priority: 10,
			})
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

func (s *SyncConfig) GitEnabled() bool {
	return s != nil && s.Git != nil && s.Git.Enabled
}

func (s *SyncConfig) WebDAVEnabled() bool {
	return s != nil && s.WebDAV != nil && s.WebDAV.Enabled
}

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
	DefaultEnv string `json:"defaultEnv,omitempty"` // "production" | "sandbox"
}

type PushConfig struct {
	Enabled  *bool      `json:"enabled,omitempty"` // default: true
	RelayURL string     `json:"relayUrl,omitempty"`
	APNs     APNsConfig `json:"apns,omitempty"`
}

func (p PushConfig) IsEnabled() bool {
	return p.Enabled == nil || *p.Enabled
}

type MemoryDreamConfig struct {
	Enabled        *bool  `json:"enabled,omitempty"`        // default: false
	DailyAt        string `json:"dailyAt,omitempty"`        // default: "03:30"
	Model          string `json:"model,omitempty"`          // optional override model
	MinNewMessages int    `json:"minNewMessages,omitempty"` // default: 4
}

type MemoryEmbedConfig struct {
	Enabled        bool   `json:"enabled"`
	Provider       string `json:"provider,omitempty"`       // "" / "custom" | "local"
	LocalModel     string `json:"localModel,omitempty"`     // "embeddinggemma-300m" | "qwen3-embedding-0.6b"
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"` // default: 300 (auto-unload llama-server)
	MirrorURL      string `json:"mirrorUrl,omitempty"`      // optional HuggingFace mirror override
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	Model          string `json:"model,omitempty"`
}

type MemoryConfig struct {
	Enabled                 *bool              `json:"enabled,omitempty"`                 // default: true
	Coexistence             string             `json:"coexistence,omitempty"`             // "auto" (default) | "isolated"
	SnapshotMaxChars        int                `json:"snapshotMaxChars,omitempty"`        // default: 12000
	DisableClaudeAutoMemory *bool              `json:"disableClaudeAutoMemory,omitempty"` // default: true
	Dream                   *MemoryDreamConfig `json:"dream,omitempty"`
	Embedding               *MemoryEmbedConfig `json:"embedding,omitempty"`
}

func (m *MemoryConfig) IsEnabled() bool {
	return m == nil || m.Enabled == nil || *m.Enabled
}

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
	return m != nil && m.Dream != nil && m.Dream.Enabled != nil && *m.Dream.Enabled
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
		return MemoryEmbedConfig{
			Provider:       MemoryEmbedProviderCustom,
			LocalModel:     DefaultMemoryEmbedLocalModel,
			IdleTimeoutSec: DefaultMemoryEmbedIdleSec,
		}
	}
	provider := strings.ToLower(strings.TrimSpace(m.Embedding.Provider))
	if provider != MemoryEmbedProviderLocal {
		provider = MemoryEmbedProviderCustom
	}
	localModel := strings.ToLower(strings.TrimSpace(m.Embedding.LocalModel))
	if localModel == "" {
		localModel = DefaultMemoryEmbedLocalModel
	}
	idleSec := m.Embedding.IdleTimeoutSec
	if idleSec <= 0 {
		idleSec = DefaultMemoryEmbedIdleSec
	}
	return MemoryEmbedConfig{
		Enabled:        m.Embedding.Enabled,
		Provider:       provider,
		LocalModel:     localModel,
		IdleTimeoutSec: idleSec,
		MirrorURL:      strings.TrimSpace(m.Embedding.MirrorURL),
		BaseURL:        strings.TrimSpace(m.Embedding.BaseURL),
		APIKey:         strings.TrimSpace(m.Embedding.APIKey),
		Model:          strings.TrimSpace(m.Embedding.Model),
	}
}

type SessionContextConfig struct {
	AutoRotate              *bool    `json:"autoRotate,omitempty"`              // default: false
	RecentMessages          *int     `json:"recentMessages,omitempty"`          // default: 16, clamped 0..100
	MinRotateTokens         int      `json:"minRotateTokens,omitempty"`         // default: 24000
	SeedMaxChars            int      `json:"seedMaxChars,omitempty"`            // default: 28000
	FallbackTTLSec          int      `json:"fallbackTtlSec,omitempty"`          // default: 300
	ShowContextStats        *bool    `json:"showContextStats,omitempty"`        // default: false
	ContextWindowTokens     int      `json:"contextWindowTokens,omitempty"`     // default: 300000 (300K); 0 = auto
	ClearContextWindow      bool     `json:"-"`                                 // internal patch signal: reset ContextWindowTokens to 0 (auto)
	AutoCompact             *bool    `json:"autoCompact,omitempty"`             // default: false
	AutoCompactThresholdPct int      `json:"autoCompactThresholdPct,omitempty"` // default: 75 (50..95)
	AutoCompactHarnesses    []string `json:"autoCompactHarnesses,omitzero"`     // default: ["agy"]
}

func (s *SessionContextConfig) IsAutoRotate() bool {
	return s != nil && s.AutoRotate != nil && *s.AutoRotate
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

func (s *SessionContextConfig) IsAutoCompact() bool {
	return s != nil && s.AutoCompact != nil && *s.AutoCompact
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

// EffectiveAutoCompactHarnesses returns the normalized list of harness kinds
// eligible for hub-side post-turn /compact queuing. Nil defaults to ["agy"];
// an explicit empty slice disables all harnesses.
func (s *SessionContextConfig) EffectiveAutoCompactHarnesses() []string {
	if s == nil || s.AutoCompactHarnesses == nil {
		return []string{"agy"}
	}
	seen := make(map[string]bool, len(s.AutoCompactHarnesses))
	out := make([]string, 0, len(s.AutoCompactHarnesses))
	for _, h := range s.AutoCompactHarnesses {
		norm := strings.ToLower(strings.TrimSpace(h))
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

func (s *SessionContextConfig) ShouldAutoCompactHarness(harnessKind string) bool {
	if !s.IsAutoCompact() {
		return false
	}
	norm := strings.ToLower(strings.TrimSpace(harnessKind))
	if norm == "" {
		return false
	}
	for _, h := range s.EffectiveAutoCompactHarnesses() {
		if h == norm {
			return true
		}
	}
	return false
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

func (s *SessionContextConfig) EffectiveFallbackTTLSec() int {
	if s == nil || s.FallbackTTLSec <= 0 {
		return DefaultSessionFallbackTTLSec
	}
	return s.FallbackTTLSec
}

// Merge returns a cloned SessionContextConfig combining s (base) with override.
func (s *SessionContextConfig) Merge(override *SessionContextConfig) *SessionContextConfig {
	out := &SessionContextConfig{}
	if s != nil {
		*out = *s
		if s.AutoRotate != nil {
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
		if s.AutoCompact != nil {
			v := *s.AutoCompact
			out.AutoCompact = &v
		}
		if s.AutoCompactHarnesses != nil {
			cloned := make([]string, len(s.AutoCompactHarnesses))
			copy(cloned, s.AutoCompactHarnesses)
			out.AutoCompactHarnesses = cloned
		}
	}
	if override != nil {
		if override.AutoRotate != nil {
			v := *override.AutoRotate
			out.AutoRotate = &v
		}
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
		if override.ShowContextStats != nil {
			v := *override.ShowContextStats
			out.ShowContextStats = &v
		}
		if override.ClearContextWindow {
			out.ContextWindowTokens = 0
		} else if override.ContextWindowTokens > 0 {
			out.ContextWindowTokens = override.ContextWindowTokens
		}
		out.ClearContextWindow = false
		if override.AutoCompact != nil {
			v := *override.AutoCompact
			out.AutoCompact = &v
		}
		if override.AutoCompactThresholdPct > 0 {
			out.AutoCompactThresholdPct = override.AutoCompactThresholdPct
		}
		if override.AutoCompactHarnesses != nil {
			cloned := make([]string, len(override.AutoCompactHarnesses))
			copy(cloned, override.AutoCompactHarnesses)
			out.AutoCompactHarnesses = cloned
		}
	}
	return out
}

type HubConfig struct {
	ProjectRoot string `json:"-"`
	ConfigPath  string `json:"-"`
	// DefaultHarness selects the default backend harness when creating a bot.
	DefaultHarness        string `json:"defaultHarness,omitempty"`
	DefaultPermissionMode string `json:"defaultPermissionMode,omitempty"`
	CoordinatorCanApprove *bool  `json:"coordinatorCanApprove,omitempty"`
	// DefaultModel applies to opencode and pi bots (they share provider/model
	// IDs); DefaultModels overrides it per harness.
	DefaultModel        string                `json:"defaultModel,omitempty"`
	DefaultModels       map[string]string     `json:"defaultModels,omitempty"`
	OnboardingCompleted bool                  `json:"onboardingCompleted,omitempty"`
	DesktopHarness      string                `json:"desktopHarness,omitempty"`
	DesktopModel        string                `json:"desktopModel,omitempty"`
	Desktop             DesktopConfig         `json:"desktop,omitempty"`
	OpenCodeServerURL   string                `json:"opencodeServerUrl,omitempty"`
	SharedDir           string                `json:"sharedDir,omitempty"`
	StateFile           string                `json:"stateFile,omitempty"`
	MessagesDir         string                `json:"messagesDir,omitempty"`
	HTTP                HTTPConfig              `json:"http,omitempty"`
	Node                *NodeConfig             `json:"node,omitempty"`
	Sync                *SyncConfig             `json:"sync,omitempty"`
	Projects            []project.ProjectConfig `json:"projects,omitempty"`
	Push                PushConfig              `json:"push,omitempty"`
	Memory              *MemoryConfig         `json:"memory,omitempty"`
	SessionContext      *SessionContextConfig `json:"sessionContext,omitempty"`
	Bots                []BotConfig           `json:"bots"`
}

// EffectiveBrowserMode returns "isolated", "attach", or "auto".
func (b BotConfig) EffectiveBrowserMode() string {
	switch strings.ToLower(strings.TrimSpace(b.BrowserMode)) {
	case "isolated":
		return "isolated"
	case "attach":
		return "attach"
	default:
		return "auto"
	}
}

// EffectiveDefaultPermissionMode returns the hub-wide default permission mode (falling back to "auto").
func (c *HubConfig) EffectiveDefaultPermissionMode() string {
	if c != nil {
		if pm, err := NormalizePermissionMode(c.DefaultPermissionMode); err == nil && pm != "" {
			return pm
		}
	}
	return PermissionModeAuto
}

// EffectiveDefaultHarness returns the configured default harness, falling back to "opencode".
func (c *HubConfig) EffectiveDefaultHarness() string {
	if c != nil {
		if h := strings.TrimSpace(c.DefaultHarness); h != "" {
			return h
		}
	}
	return "opencode"
}

// DefaultModelFor returns the model a bot of this harness inherits; empty
// means the harness's own default.
func (c *HubConfig) DefaultModelFor(harness string) string {
	if m := c.DefaultModels[harness]; m != "" {
		return expandEnv(m)
	}
	if c.DefaultModel == "" {
		return ""
	}
	// A bare ID/alias works across all harnesses; provider/model only fits
	// opencode and pi.
	if !strings.Contains(c.DefaultModel, "/") {
		return c.DefaultModel
	}
	switch harness {
	case "", "opencode", "pi":
		return c.DefaultModel
	}
	return ""
}
