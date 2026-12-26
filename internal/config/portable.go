package config

import (
	"bot-hub/internal/project"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type PortableBotConfig struct {
	ID                    string                `json:"id"`
	Name                  string                `json:"name"`
	Tag                   string                `json:"tag,omitempty"`
	Description           string                `json:"description,omitempty"`
	Avatar                string                `json:"avatar,omitempty"`
	Color                 string                `json:"color,omitempty"`
	Harness               *string               `json:"harness,omitempty"`
	Model                 *string               `json:"model,omitempty"`
	ModelOptions          *map[string]string    `json:"modelOptions,omitempty"`
	SubagentHarness       *string               `json:"subagentHarness,omitempty"`
	SubagentModel         *string               `json:"subagentModel,omitempty"`
	PrivateSessions       bool                  `json:"privateSessions,omitempty"`
	WorkspaceSandbox      bool                  `json:"workspaceSandbox,omitempty"`
	DesktopTarget         *string               `json:"desktopTarget,omitempty"`
	ProjectTarget         string                `json:"projectTarget,omitempty"`
	AllowedProjects       []string              `json:"allowedProjects,omitempty"`
	EnvRefs               []string              `json:"envRefs,omitempty"`
	RequiresBins          []string              `json:"requiresBins,omitempty"`
	SetupCommand          string                `json:"setupCommand,omitempty"`
	AutoApprove           *bool                 `json:"autoApprove,omitempty"`
	PermissionMode        string                `json:"permissionMode,omitempty"`
	TimeoutSec            int                   `json:"timeoutSec,omitempty"`
	BrowserMode           string                `json:"browserMode,omitempty"`
	CoordinatorCanApprove *bool                 `json:"coordinatorCanApprove,omitempty"`
	SessionContext        *SessionContextConfig `json:"sessionContext,omitempty"`
	Schedules             []ScheduleConfig      `json:"schedules,omitempty"`
	Deleted               bool                  `json:"deleted,omitempty"`
	DeletedSchedules      []string              `json:"deletedSchedules,omitempty"`
	UpdatedAt             string                `json:"updatedAt,omitempty"`
	UpdatedBy             string                `json:"updatedBy,omitempty"`
}
type PortableBotMeta struct {
	UpdatedAt         string            `json:"updatedAt,omitempty"`
	UpdatedBy         string            `json:"updatedBy,omitempty"`
	Deleted           bool              `json:"deleted,omitempty"`
	DeletedSchedules  []string          `json:"deletedSchedules,omitempty"`
	DeletedScheduleAt map[string]string `json:"deletedScheduleAt,omitempty"`
}
type PortableProjectMeta struct {
	UpdatedAt string `json:"updatedAt,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
	Deleted   bool   `json:"deleted,omitempty"`
}
type PortableDeletedProject struct {
	ID        string `json:"id"`
	DeletedAt string `json:"deletedAt,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
}
type PortableExportOptions struct {
	BotMeta             map[string]PortableBotMeta
	ProjectMeta         map[string]PortableProjectMeta
	PrimaryBotUpdatedAt string
	Now                 time.Time
}
type ProjectCollision struct {
	ProjectID        string `json:"projectId"`
	LocalRootCommit  string `json:"localRootCommit"`
	RemoteRootCommit string `json:"remoteRootCommit"`
	Reason           string `json:"reason"`
}
type PortableApplyOptions struct {
	LocalBotMeta                                       map[string]PortableBotMeta
	LocalProjectMeta                                   map[string]PortableProjectMeta
	LocalPrimaryBotUpdatedAt                           string
	LocalHost                                          string
	SkipDiskPersist                                    bool
	SkipBots, ForceRemoteBots, MergeBots, SkipProjects map[string]bool
}
type PortableApplyResult struct {
	Changed            bool               `json:"changed"`
	NeedsWorkspaceGlue bool               `json:"-"`
	MeshIDConverged    bool               `json:"-"`
	Added              []string           `json:"added,omitempty"`
	Updated            []string           `json:"updated,omitempty"`
	Deleted            []string           `json:"deleted,omitempty"`
	SkippedBots        []string           `json:"skippedBots,omitempty"`
	ProjectCollisions  []ProjectCollision `json:"projectCollisions,omitempty"`
}
type PortableMemoryConfig struct {
	Enabled                 *bool              `json:"enabled,omitempty"`
	Coexistence             string             `json:"coexistence,omitempty"`
	SnapshotMaxChars        int                `json:"snapshotMaxChars,omitempty"`
	DisableClaudeAutoMemory *bool              `json:"disableClaudeAutoMemory,omitempty"`
	Dream                   *MemoryDreamConfig `json:"dream,omitempty"`
	Embedding               *MemoryEmbedConfig `json:"embedding,omitempty"`
	UpdatedAt               string             `json:"updatedAt,omitempty"`
}
type PortableMeshSchedule struct {
	DeviceOrder     []string `json:"deviceOrder,omitempty"`
	OnDemandDevices []string `json:"onDemandDevices,omitempty"`
	UpdatedAt       string   `json:"updatedAt,omitempty"`
}
type PortableVaultSecurity struct {
	VaultAutoLockSeconds     int    `json:"vaultAutoLockSeconds"`
	VaultLockOnSleep         *bool  `json:"vaultLockOnSleep,omitempty"`
	ClipboardClearSeconds    int    `json:"clipboardClearSeconds"`
	RequireBiometricAutofill *bool  `json:"requireBiometricAutofill,omitempty"`
	UpdatedAt                string `json:"updatedAt,omitempty"`
	UpdatedBy                string `json:"updatedBy,omitempty"`
}
type PortableUIMode struct {
	Mode               string                        `json:"mode,omitempty"`
	Categories         map[string]bool               `json:"categories,omitempty"`
	NodeOverrides      map[string]UIModeNodeOverride `json:"nodeOverrides,omitempty"`
	ExplicitlyChosen   bool                          `json:"explicitlyChosen,omitempty"`
	LegacyAutoDetected bool                          `json:"legacyAutoDetected,omitempty"`
	UpdatedAt          string                        `json:"updatedAt,omitempty"`
	UpdatedBy          string                        `json:"updatedBy,omitempty"`
}
type PortableMeshIdentity struct {
	MeshID   string `json:"meshId,omitempty"`
	Explicit bool   `json:"explicit,omitempty"`
}

type PortableBundle struct {
	Version                         int                      `json:"version"`
	SettingsOnly                    bool                     `json:"settingsOnly,omitempty"`
	ContentHash                     string                   `json:"contentHash,omitempty"`
	UpdatedAt                       string                   `json:"updatedAt"`
	SourceHost                      string                   `json:"sourceHost,omitempty"`
	MeshIdentity                    *PortableMeshIdentity    `json:"meshIdentity,omitempty"`
	DeviceTokens                    []DeviceTokenConfig      `json:"deviceTokens,omitempty"`
	PrimaryBotID                    string                   `json:"primaryBotId,omitempty"`
	PrimaryBotUpdatedAt             string                   `json:"primaryBotUpdatedAt,omitempty"`
	PinnedBots                      []string                 `json:"pinnedBots,omitempty"`
	PinnedBotsUpdatedAt             string                   `json:"pinnedBotsUpdatedAt,omitempty"`
	DefaultHarness                  *string                  `json:"defaultHarness,omitempty"`
	DefaultHarnessUpdatedAt         string                   `json:"defaultHarnessUpdatedAt,omitempty"`
	CustomHarnesses                 *[]CustomHarnessConfig   `json:"customHarnesses,omitempty"`
	CustomHarnessesUpdatedAt        string                   `json:"customHarnessesUpdatedAt,omitempty"`
	DefaultModel                    *string                  `json:"defaultModel,omitempty"`
	DefaultModels                   *map[string]string       `json:"defaultModels,omitempty"`
	DefaultModelsUpdatedAt          string                   `json:"defaultModelsUpdatedAt,omitempty"`
	DesktopHarness                  *string                  `json:"desktopHarness,omitempty"`
	DesktopModel                    *string                  `json:"desktopModel,omitempty"`
	DesktopWorkerUpdatedAt          string                   `json:"desktopWorkerUpdatedAt,omitempty"`
	SubagentHarness                 *string                  `json:"subagentHarness,omitempty"`
	SubagentModel                   *string                  `json:"subagentModel,omitempty"`
	SubagentWorkerUpdatedAt         string                   `json:"subagentWorkerUpdatedAt,omitempty"`
	DefaultPermissionMode           string                   `json:"defaultPermissionMode,omitempty"`
	DefaultPermissionModeUpdatedAt  string                   `json:"defaultPermissionModeUpdatedAt,omitempty"`
	DefaultRunningSendMode          string                   `json:"defaultRunningSendMode,omitempty"`
	DefaultRunningSendModeUpdatedAt string                   `json:"defaultRunningSendModeUpdatedAt,omitempty"`
	CoordinatorCanApprove           *bool                    `json:"coordinatorCanApprove,omitempty"`
	CoordinatorCanApproveUpdatedAt  string                   `json:"coordinatorCanApproveUpdatedAt,omitempty"`
	SessionContext                  *SessionContextConfig    `json:"sessionContext,omitempty"`
	Memory                          *PortableMemoryConfig    `json:"memory,omitempty"`
	BackgroundModel                 *BackgroundModelConfig   `json:"backgroundModel,omitempty"`
	VoicePolishModel                *BackgroundModelConfig   `json:"voicePolishModel,omitempty"`
	VoiceASR                        *VoiceASRConfig          `json:"voiceAsr,omitempty"`
	MeshSchedule                    *PortableMeshSchedule    `json:"meshSchedule,omitempty"`
	VaultSecurity                   *PortableVaultSecurity   `json:"vaultSecurity,omitempty"`
	UIMode                          *PortableUIMode          `json:"uiMode,omitempty"`
	Projects                        []project.ProjectConfig  `json:"projects,omitempty"`
	DeletedProjects                 []PortableDeletedProject `json:"deletedProjects,omitempty"`
	Bots                            []PortableBotConfig      `json:"bots,omitempty"`
}

func SanitizePortableSchedules(in []ScheduleConfig) []ScheduleConfig {
	if len(in) == 0 {
		return nil
	}
	scheds := make([]ScheduleConfig, len(in))
	for i, sc := range in {
		sc.WebhookSecret, sc.WebhookURL = "", ""
		scheds[i] = sc
	}
	return scheds
}
func sanitizePortableStringList(in []string, valid func(string) bool, maxLen int) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	if len(in) <= 8 {
		// Small-slice fast path: linear dedup avoids heap-allocating a map.
		for _, raw := range in {
			v := strings.TrimSpace(raw)
			if v == "" || !valid(v) || slices.Contains(out, v) {
				continue
			}
			out = append(out, v)
			if maxLen > 0 && len(out) >= maxLen {
				break
			}
		}
	} else {
		seen := make(map[string]struct{}, len(in))
		for _, raw := range in {
			v := strings.TrimSpace(raw)
			if v == "" || !valid(v) {
				continue
			}
			if _, dup := seen[v]; dup {
				continue
			}
			seen[v], out = struct{}{}, append(out, v)
			if maxLen > 0 && len(out) >= maxLen {
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func mergePortableStringList(local, remote []string, sanitize func([]string) []string) []string {
	if len(local) == 0 && len(remote) == 0 {
		return nil
	}
	combined := make([]string, 0, len(local)+len(remote))
	combined = append(combined, local...)
	combined = append(combined, remote...)
	return sanitize(combined)
}
func SanitizePortableAllowedProjects(in []string) []string {
	return sanitizePortableStringList(in, func(id string) bool { return project.ValidateProjectID(id) == nil }, 0)
}
func mergePortableAllowedProjects(local, remote []string) []string {
	return mergePortableStringList(local, remote, SanitizePortableAllowedProjects)
}
func SanitizePortableEnvRefs(in []string) []string {
	return sanitizePortableStringList(in, IsValidVaultEnvRef, 0)
}
func mergePortableEnvRefs(local, remote []string) []string {
	return mergePortableStringList(local, remote, SanitizePortableEnvRefs)
}
func SanitizePortableBins(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	if out, err := NormalizeBinList(in); err == nil {
		return out
	}
	return sanitizePortableStringList(in, IsValidBinName, 32)
}
func mergePortableBins(local, remote []string) []string {
	return mergePortableStringList(local, remote, SanitizePortableBins)
}
func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
func memoryDreamEqual(a, b *MemoryDreamConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return boolPtrEqual(a.Enabled, b.Enabled) &&
		a.DailyAt == b.DailyAt &&
		a.Model == b.Model &&
		a.MinNewMessages == b.MinNewMessages
}
func memoryEmbedEqual(a, b *MemoryEmbedConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
func memoryConfigEqual(a, b *MemoryConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return boolPtrEqual(a.Enabled, b.Enabled) &&
		a.Coexistence == b.Coexistence &&
		a.SnapshotMaxChars == b.SnapshotMaxChars &&
		boolPtrEqual(a.DisableClaudeAutoMemory, b.DisableClaudeAutoMemory) &&
		memoryDreamEqual(a.Dream, b.Dream) &&
		memoryEmbedEqual(a.Embedding, b.Embedding) &&
		a.UpdatedAt == b.UpdatedAt
}
func sessionContextEqual(a, b *SessionContextConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	if !boolPtrEqual(a.AutoRotate, b.AutoRotate) ||
		a.ClearHarnessAutoRotate != b.ClearHarnessAutoRotate ||
		!boolPtrEqual(a.PreExpiryWarmCompact, b.PreExpiryWarmCompact) ||
		!intPtrEqual(a.RecentMessages, b.RecentMessages) ||
		a.MinRotateTokens != b.MinRotateTokens ||
		a.SeedMaxChars != b.SeedMaxChars ||
		a.FallbackTTLSec != b.FallbackTTLSec ||
		a.ClearHarnessDefaultTTL != b.ClearHarnessDefaultTTL ||
		!boolPtrEqual(a.ShowContextStats, b.ShowContextStats) ||
		a.ContextWindowTokens != b.ContextWindowTokens ||
		a.ClearContextWindow != b.ClearContextWindow ||
		a.AutoCompactThresholdPct != b.AutoCompactThresholdPct ||
		a.CompactionMode != b.CompactionMode ||
		a.MinCompactGrowthTokens != b.MinCompactGrowthTokens ||
		a.SoftCompactThresholdPct != b.SoftCompactThresholdPct ||
		a.IdleCompactGraceSec != b.IdleCompactGraceSec ||
		a.UpdatedAt != b.UpdatedAt {
		return false
	}
	if !slices.Equal(a.PreExpiryWarmHarnesses, b.PreExpiryWarmHarnesses) {
		return false
	}
	if (a.HarnessAutoRotate == nil) != (b.HarnessAutoRotate == nil) || !maps.Equal(a.HarnessAutoRotate, b.HarnessAutoRotate) {
		return false
	}
	if (a.HarnessDefaultTTLSec == nil) != (b.HarnessDefaultTTLSec == nil) || !maps.Equal(a.HarnessDefaultTTLSec, b.HarnessDefaultTTLSec) {
		return false
	}
	return true
}
func customHarnessesEqual(a, b []CustomHarnessConfig) bool {
	if len(a) != len(b) {
		return false
	}
	if (a == nil) != (b == nil) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Label != b[i].Label ||
			a[i].Command != b[i].Command ||
			a[i].ConfigDirFlag != b[i].ConfigDirFlag ||
			a[i].ConfigDir != b[i].ConfigDir ||
			a[i].Summary != b[i].Summary ||
			(a[i].Args == nil) != (b[i].Args == nil) ||
			!slices.Equal(a[i].Args, b[i].Args) ||
			(a[i].DefaultModels == nil) != (b[i].DefaultModels == nil) ||
			!slices.Equal(a[i].DefaultModels, b[i].DefaultModels) ||
			(a[i].Env == nil) != (b[i].Env == nil) ||
			!maps.Equal(a[i].Env, b[i].Env) {
			return false
		}
	}
	return true
}
func schedulesEqual(a, b []ScheduleConfig) bool {
	if len(a) != len(b) {
		return false
	}
	if (a == nil) != (b == nil) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.ID != y.ID ||
			x.Name != y.Name ||
			x.EveryMinutes != y.EveryMinutes ||
			x.DailyAt != y.DailyAt ||
			x.Cron != y.Cron ||
			x.RunAt != y.RunAt ||
			x.WebhookTrigger != y.WebhookTrigger ||
			x.WebhookSecret != y.WebhookSecret ||
			x.WebhookURL != y.WebhookURL ||
			x.WatchCommand != y.WatchCommand ||
			x.WatchTimeoutSec != y.WatchTimeoutSec ||
			x.Prompt != y.Prompt ||
			x.Harness != y.Harness ||
			x.Model != y.Model ||
			x.MainDelivery != y.MainDelivery ||
			x.TargetDevice != y.TargetDevice ||
			x.FailoverPolicy != y.FailoverPolicy ||
			x.OfflinePolicy != y.OfflinePolicy ||
			x.OnError != y.OnError ||
			x.Timezone != y.Timezone ||
			x.PermissionMode != y.PermissionMode ||
			x.SetupCommand != y.SetupCommand ||
			x.WorkloadKey != y.WorkloadKey ||
			!boolPtrEqual(x.Enabled, y.Enabled) ||
			(x.EnvRefs == nil) != (y.EnvRefs == nil) ||
			!slices.Equal(x.EnvRefs, y.EnvRefs) ||
			(x.RequiresBins == nil) != (y.RequiresBins == nil) ||
			!slices.Equal(x.RequiresBins, y.RequiresBins) {
			return false
		}
	}
	return true
}
func projectConfigEqual(a, b project.ProjectConfig) bool {
	if a.ID != b.ID ||
		a.Name != b.Name ||
		a.Description != b.Description ||
		a.DefaultBranch != b.DefaultBranch ||
		a.RootCommit != b.RootCommit ||
		a.CanonicalOrigin != b.CanonicalOrigin ||
		a.Relay != b.Relay ||
		a.CreatedAt != b.CreatedAt ||
		a.UpdatedAt != b.UpdatedAt ||
		(a.BackupPeers == nil) != (b.BackupPeers == nil) ||
		!slices.Equal(a.BackupPeers, b.BackupPeers) {
		return false
	}
	if (a.Upstream == nil) != (b.Upstream == nil) {
		return false
	}
	if a.Upstream != nil {
		if a.Upstream.URL != b.Upstream.URL ||
			!boolPtrEqual(a.Upstream.MirrorFetch, b.Upstream.MirrorFetch) ||
			a.Upstream.IntervalSec != b.Upstream.IntervalSec ||
			a.Upstream.CredEnvVar != b.Upstream.CredEnvVar {
			return false
		}
	}
	if !boolPtrEqual(a.Sync.AutoPush, b.Sync.AutoPush) ||
		!boolPtrEqual(a.Sync.AutoFetch, b.Sync.AutoFetch) ||
		a.Sync.IntervalSec != b.Sync.IntervalSec ||
		a.Sync.ShadowWIP != b.Sync.ShadowWIP ||
		!boolPtrEqual(a.Sync.ShadowWIPUntracked, b.Sync.ShadowWIPUntracked) ||
		a.Sync.AutoFastForward != b.Sync.AutoFastForward {
		return false
	}
	return true
}
func portableBotTimeoutSec(b BotConfig) int {
	if b.TimeoutInherited || b.TimeoutSec <= 0 {
		return 0
	}
	return b.TimeoutSec
}
func sanitizePortablePermissionMode(raw string) string {
	pm, err := NormalizePermissionMode(raw)
	if err != nil {
		return ""
	}
	return pm
}
func sanitizePortableBrowserMode(raw string) string {
	switch m := strings.ToLower(strings.TrimSpace(raw)); m {
	case "auto", "isolated", "attach":
		return m
	default:
		return ""
	}
}
func ExportPortableSessionContext(s *SessionContextConfig) *SessionContextConfig {
	if s == nil {
		return nil
	}
	out := &SessionContextConfig{
		AutoRotate:              cloneBoolPtr(s.AutoRotate),
		PreExpiryWarmCompact:    cloneBoolPtr(s.PreExpiryWarmCompact),
		MinRotateTokens:         s.MinRotateTokens,
		SeedMaxChars:            s.SeedMaxChars,
		FallbackTTLSec:          s.FallbackTTLSec,
		ShowContextStats:        cloneBoolPtr(s.ShowContextStats),
		ContextWindowTokens:     s.ContextWindowTokens,
		AutoCompactThresholdPct: s.AutoCompactThresholdPct,
		CompactionMode:          strings.TrimSpace(s.CompactionMode),
		MinCompactGrowthTokens:  s.MinCompactGrowthTokens,
		SoftCompactThresholdPct: s.SoftCompactThresholdPct,
		IdleCompactGraceSec:     s.IdleCompactGraceSec,
		UpdatedAt:               strings.TrimSpace(s.UpdatedAt),
	}
	if s.RecentMessages != nil {
		v := *s.RecentMessages
		out.RecentMessages = &v
	}
	if len(s.HarnessAutoRotate) > 0 {
		cloned := make(map[string]bool, len(s.HarnessAutoRotate))
		for k, v := range s.HarnessAutoRotate {
			if nk := strings.ToLower(strings.TrimSpace(k)); nk != "" {
				cloned[nk] = v
			}
		}
		if len(cloned) > 0 {
			out.HarnessAutoRotate = cloned
		}
	}
	if len(s.HarnessDefaultTTLSec) > 0 {
		cloned := make(map[string]int, len(s.HarnessDefaultTTLSec))
		for k, v := range s.HarnessDefaultTTLSec {
			if nk := strings.ToLower(strings.TrimSpace(k)); nk != "" && v > 0 {
				cloned[nk] = v
			}
		}
		if len(cloned) > 0 {
			out.HarnessDefaultTTLSec = cloned
		}
	}
	if out.AutoRotate == nil && len(out.HarnessAutoRotate) == 0 && out.PreExpiryWarmCompact == nil && out.RecentMessages == nil && out.ShowContextStats == nil && out.MinRotateTokens == 0 && out.SeedMaxChars == 0 && out.FallbackTTLSec == 0 && len(out.HarnessDefaultTTLSec) == 0 && out.ContextWindowTokens == 0 && out.AutoCompactThresholdPct == 0 && out.CompactionMode == "" && out.MinCompactGrowthTokens == 0 && out.SoftCompactThresholdPct == 0 && out.IdleCompactGraceSec == 0 && out.UpdatedAt == "" {
		return nil
	}
	return out
}
func portableStrPtr(v string) *string { return &v }
func portableBotHarness(b BotConfig) string {
	if b.HarnessInherited {
		return ""
	}
	h := strings.TrimSpace(b.Harness)
	if ContainsEnvRef(h) {
		return ""
	}
	return h
}
func portableBotModel(b BotConfig) string {
	if b.ModelInherited {
		return ""
	}
	m := strings.TrimSpace(b.Model)
	if ContainsEnvRef(m) {
		return ""
	}
	return m
}
func SanitizePortableModelOptions(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	var out map[string]string
	for k, v := range in {
		nk, nv := strings.TrimSpace(k), strings.TrimSpace(v)
		if nk == "" || nv == "" || validateModelOptionEntry(nk, nv) != nil {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(in))
		}
		out[nk] = nv
	}
	return out
}
func exportPortableModelOptions(in map[string]string) *map[string]string {
	sanitized := SanitizePortableModelOptions(in)
	if sanitized == nil {
		empty := map[string]string{}
		return &empty
	}
	return &sanitized
}
func mergePortableModelOptions(local, remote map[string]string) map[string]string {
	if len(local) == 0 && len(remote) == 0 {
		return nil
	}
	out := make(map[string]string, len(local)+len(remote))
	for k, v := range remote {
		out[k] = v
	}
	for k, v := range local {
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func ExportPortableDesktopTarget(raw, sourceHost string) string {
	dt, err := NormalizeDesktopTarget(raw)
	if err != nil || dt == "" {
		return ""
	}
	host := strings.TrimSpace(sourceHost)
	if host != "" && !strings.EqualFold(host, "local") && isNodeIDValid(host) {
		if dt == "local" {
			return "host:" + host
		}
		if strings.HasPrefix(dt, "virtual:") {
			return "host:" + host + ":" + dt
		}
	}
	return dt
}
func SanitizePortableDefaultModels(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		nk, nv := strings.TrimSpace(k), strings.TrimSpace(v)
		if nk == "" || nv == "" || ContainsEnvRef(nv) || ValidateModelID(nv) != nil {
			continue
		}
		out[nk] = nv
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func exportPortableDefaultHarness(cfg *HubConfig) (*string, string) {
	if cfg == nil {
		return nil, ""
	}
	h := strings.TrimSpace(cfg.DefaultHarness)
	at := strings.TrimSpace(cfg.DefaultHarnessUpdatedAt)
	if ContainsEnvRef(h) {
		return nil, ""
	}
	if h == "" && at == "" {
		return nil, ""
	}
	return portableStrPtr(h), at
}
func exportPortableCustomHarnesses(cfg *HubConfig) (*[]CustomHarnessConfig, string) {
	if cfg == nil {
		return nil, ""
	}
	at := strings.TrimSpace(cfg.CustomHarnessesUpdatedAt)
	list := CloneCustomHarnesses(cfg.CustomHarnesses)
	if norm, err := NormalizeCustomHarnesses(list, nil); err == nil {
		list = norm
	}
	if len(list) == 0 && at == "" {
		return nil, ""
	}
	if list == nil {
		list = []CustomHarnessConfig{}
	}
	return &list, at
}
func exportPortableDefaultModels(cfg *HubConfig) (*string, *map[string]string, string) {
	if cfg == nil {
		return nil, nil, ""
	}
	rawModel := strings.TrimSpace(cfg.DefaultModel)
	modelHasEnv := ContainsEnvRef(rawModel)
	m := rawModel
	if modelHasEnv {
		m = ""
	}
	ms := SanitizePortableDefaultModels(cfg.DefaultModels)
	at := strings.TrimSpace(cfg.DefaultModelsUpdatedAt)
	if m == "" && len(ms) == 0 && at == "" {
		return nil, nil, ""
	}
	var mPtr *string
	if !modelHasEnv {
		mPtr = portableStrPtr(m)
	}
	msMap := ms
	if msMap == nil {
		msMap = map[string]string{}
	}
	return mPtr, &msMap, at
}
func exportPortableDesktopWorker(cfg *HubConfig) (*string, *string, string) {
	if cfg == nil {
		return nil, nil, ""
	}
	rawH, rawM := strings.TrimSpace(cfg.DesktopHarness), strings.TrimSpace(cfg.DesktopModel)
	hHasEnv, mHasEnv := ContainsEnvRef(rawH), ContainsEnvRef(rawM)
	dh, dm := rawH, rawM
	if hHasEnv {
		dh = ""
	}
	if mHasEnv {
		dm = ""
	}
	at := strings.TrimSpace(cfg.DesktopWorkerUpdatedAt)
	if dh == "" && dm == "" && at == "" {
		return nil, nil, ""
	}
	var dhPtr, dmPtr *string
	if !hHasEnv {
		dhPtr = portableStrPtr(dh)
	}
	if !mHasEnv {
		dmPtr = portableStrPtr(dm)
	}
	return dhPtr, dmPtr, at
}
func exportPortableSubagentWorker(cfg *HubConfig) (*string, *string, string) {
	if cfg == nil {
		return nil, nil, ""
	}
	rawH, rawM := strings.TrimSpace(cfg.SubagentHarness), strings.TrimSpace(cfg.SubagentModel)
	hHasEnv, mHasEnv := ContainsEnvRef(rawH), ContainsEnvRef(rawM)
	sh, sm := rawH, rawM
	if hHasEnv {
		sh = ""
	}
	if mHasEnv {
		sm = ""
	}
	at := strings.TrimSpace(cfg.SubagentWorkerUpdatedAt)
	if sh == "" && sm == "" && at == "" {
		return nil, nil, ""
	}
	var shPtr, smPtr *string
	if !hHasEnv {
		shPtr = portableStrPtr(sh)
	}
	if !mHasEnv {
		smPtr = portableStrPtr(sm)
	}
	return shPtr, smPtr, at
}
func exportPortableBotSnapshotWithSchedules(b BotConfig, scheds []ScheduleConfig, sourceHost string, normalizeIdentity bool) PortableBotConfig {
	id, name, tag, projTarget := b.ID, b.Name, b.Tag, b.ProjectTarget
	if normalizeIdentity {
		id = strings.TrimSpace(b.ID)
		name = strings.TrimSpace(b.Name)
		tag = strings.TrimSpace(b.Tag)
		var ptErr error
		projTarget, ptErr = NormalizeProjectTarget(b.ProjectTarget)
		zzSet(ptErr != nil, &projTarget, "")
	}
	return PortableBotConfig{
		ID:                    id,
		Name:                  name,
		Tag:                   tag,
		Description:           b.Description,
		Avatar:                b.Avatar,
		Color:                 b.Color,
		Harness:               portableStrPtr(portableBotHarness(b)),
		Model:                 portableStrPtr(portableBotModel(b)),
		ModelOptions:          exportPortableModelOptions(b.ModelOptions),
		SubagentHarness:       portableStrPtr(strings.TrimSpace(b.SubagentHarness)),
		SubagentModel:         portableStrPtr(strings.TrimSpace(b.SubagentModel)),
		PrivateSessions:       b.PrivateSessions,
		WorkspaceSandbox:      b.WorkspaceSandbox,
		DesktopTarget:         portableStrPtr(ExportPortableDesktopTarget(b.DesktopTarget, sourceHost)),
		ProjectTarget:         projTarget,
		AllowedProjects:       SanitizePortableAllowedProjects(b.AllowedProjects),
		EnvRefs:               SanitizePortableEnvRefs(b.EnvRefs),
		RequiresBins:          SanitizePortableBins(b.RequiresBins),
		SetupCommand:          strings.TrimSpace(b.SetupCommand),
		AutoApprove:           cloneBoolPtr(b.AutoApprove),
		PermissionMode:        sanitizePortablePermissionMode(b.PermissionMode),
		TimeoutSec:            portableBotTimeoutSec(b),
		BrowserMode:           sanitizePortableBrowserMode(b.BrowserMode),
		CoordinatorCanApprove: cloneBoolPtr(b.CoordinatorCanApprove),
		SessionContext:        ExportPortableSessionContext(b.SessionContext),
		Schedules:             scheds,
	}
}
func ExportPortableBotSnapshot(b BotConfig) PortableBotConfig {
	return exportPortableBotSnapshotWithSchedules(b, SanitizePortableSchedules(b.Schedules), "", true)
}
func PortableScheduleDigest(sc ScheduleConfig) string {
	sc.WebhookSecret, sc.WebhookURL = "", ""
	return portableDigestHex(&sc, 12)
}
func PortableBotDigest(b BotConfig) string {
	snap := ExportPortableBotSnapshot(b)
	return portableDigestHex(&snap, 12)
}
func PortableProjectDigest(p project.ProjectConfig) string {
	cp := sanitizeSinglePortableProject(p)
	cp.CreatedAt, cp.UpdatedAt = "", ""
	return portableDigestHex(&cp, 12)
}
func isSameWidthUTCTimestamp(s string) bool {
	n := len(s)
	if n != 20 && n != 30 {
		return false
	}
	if s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' || s[n-1] != 'Z' {
		return false
	}
	if n == 30 && s[19] != '.' {
		return false
	}
	for i := 0; i < n-1; i++ {
		if i == 4 || i == 7 || i == 10 || i == 13 || i == 16 || (n == 30 && i == 19) {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	month := (s[5]-'0')*10 + (s[6] - '0')
	day := (s[8]-'0')*10 + (s[9] - '0')
	hour := (s[11]-'0')*10 + (s[12] - '0')
	minute := (s[14]-'0')*10 + (s[15] - '0')
	sec := (s[17]-'0')*10 + (s[18] - '0')
	return month >= 1 && month <= 12 && day >= 1 && day <= 31 && hour <= 23 && minute <= 59 && sec <= 59
}
func comparePortableTimes(a, b string) (int, bool) {
	sa, sb := strings.TrimSpace(a), strings.TrimSpace(b)
	if sa == "" || sb == "" {
		return 0, false
	}
	if len(sa) == len(sb) && isSameWidthUTCTimestamp(sa) && isSameWidthUTCTimestamp(sb) {
		if sa < sb {
			return -1, true
		}
		if sa > sb {
			return 1, true
		}
		return 0, true
	}
	ta, aok := parsePortableTime(sa)
	tb, bok := parsePortableTime(sb)
	if !aok || !bok {
		return 0, false
	}
	if ta.Before(tb) {
		return -1, true
	}
	if ta.After(tb) {
		return 1, true
	}
	return 0, true
}
func parsePortableTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}
func isLocalNewerThanRemote(localUpdatedAt, remoteUpdatedAt string) bool {
	if c, ok := comparePortableTimes(localUpdatedAt, remoteUpdatedAt); ok {
		return c > 0
	}
	_, localOK := parsePortableTime(localUpdatedAt)
	_, remoteOK := parsePortableTime(remoteUpdatedAt)
	return localOK && !remoteOK
}
func isRemoteStrictlyNewer(localUpdatedAt, remoteUpdatedAt string) bool {
	if c, ok := comparePortableTimes(remoteUpdatedAt, localUpdatedAt); ok {
		return c > 0
	}
	_, localOK := parsePortableTime(localUpdatedAt)
	_, remoteOK := parsePortableTime(remoteUpdatedAt)
	return remoteOK && !localOK
}

// isRemoteNewer compares remoteTS vs localTS with a deterministic same-nanosecond
// tie-breaker: hostID lexicographical order when both hostIDs are known and distinct,
// falling back to canonical value tie-break when hostID is unavailable.
func isRemoteNewer(remoteTS, localTS, remoteHost, localHost string) bool {
	return isRemoteNewerWithTie(remoteTS, localTS, remoteHost, localHost, "", "")
}

func isRemoteNewerWithTie(remoteTS, localTS, remoteHost, localHost, remoteTie, localTie string) bool {
	c, ok := comparePortableTimes(remoteTS, localTS)
	if !ok {
		return false
	}
	if c > 0 {
		return true
	}
	if c == 0 {
		rh := strings.TrimSpace(remoteHost)
		lh := strings.TrimSpace(localHost)
		if rh != "" && lh != "" && rh != lh {
			return rh > lh
		}
		if remoteTie != localTie {
			return remoteTie > localTie
		}
	}
	return false
}

func canonicalTieValue(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(raw)
}

type portableJSONEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var portableJSONEncPool = sync.Pool{
	New: func() any {
		p := &portableJSONEncoder{}
		p.buf.Grow(8192)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

func portableDigestHex(v any, nBytes int) string {
	p := portableJSONEncPool.Get().(*portableJSONEncoder)
	p.buf.Reset()
	if err := p.enc.Encode(v); err != nil {
		// json.Encoder retains sticky error state; do not return to pool.
		return ""
	}
	raw := p.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	sum := sha256.Sum256(raw)
	if p.buf.Cap() <= 256<<10 {
		p.buf.Reset()
		portableJSONEncPool.Put(p)
	}
	var hexBuf [sha256.Size * 2]byte
	hex.Encode(hexBuf[:nBytes*2], sum[:nBytes])
	return string(hexBuf[:nBytes*2])
}

// ComputePortableContentHash computes a stable content digest for a PortableBundle,
// ignoring volatile transport metadata (UpdatedAt and ContentHash itself).
func ComputePortableContentHash(b *PortableBundle) string {
	if b == nil {
		return ""
	}
	cp := *b
	cp.UpdatedAt = ""
	cp.ContentHash = ""
	return portableDigestHex(&cp, 8)
}

// ExportPortableSettings exports a lightweight settings-only PortableBundle (< 500 B)
// containing only top-level global settings and omitting Bots/Projects.
func ExportPortableSettings(cfg *HubConfig, sourceHost string) PortableBundle {
	nowStr, host := time.Now().UTC().Format(time.RFC3339), strings.TrimSpace(sourceHost)
	if cfg == nil {
		b := PortableBundle{Version: 1, SettingsOnly: true, UpdatedAt: nowStr, SourceHost: host}
		b.ContentHash = ComputePortableContentHash(&b)
		return b
	}
	defRunSend := ""
	if m, err := NormalizeRunningSendMode(cfg.DefaultRunningSendMode); err == nil && strings.TrimSpace(cfg.DefaultRunningSendMode) != "" {
		defRunSend = m
	}
	defHarness, defHarnessAt := exportPortableDefaultHarness(cfg)
	customHarnesses, customHarnessesAt := exportPortableCustomHarnesses(cfg)
	defModel, defModels, defModelsAt := exportPortableDefaultModels(cfg)
	deskHarness, deskModel, deskWorkerAt := exportPortableDesktopWorker(cfg)
	subHarness, subModel, subWorkerAt := exportPortableSubagentWorker(cfg)
	b := PortableBundle{
		Version:                         1,
		SettingsOnly:                    true,
		UpdatedAt:                       nowStr,
		SourceHost:                      host,
		PinnedBots:                      SanitizePinnedBots(cfg.PinnedBots),
		PinnedBotsUpdatedAt:             strings.TrimSpace(cfg.PinnedBotsUpdatedAt),
		DefaultHarness:                  defHarness,
		DefaultHarnessUpdatedAt:         defHarnessAt,
		CustomHarnesses:                 customHarnesses,
		CustomHarnessesUpdatedAt:        customHarnessesAt,
		DefaultModel:                    defModel,
		DefaultModels:                   defModels,
		DefaultModelsUpdatedAt:          defModelsAt,
		DesktopHarness:                  deskHarness,
		DesktopModel:                    deskModel,
		DesktopWorkerUpdatedAt:          deskWorkerAt,
		SubagentHarness:                 subHarness,
		SubagentModel:                   subModel,
		SubagentWorkerUpdatedAt:         subWorkerAt,
		DefaultPermissionMode:           sanitizePortablePermissionMode(cfg.DefaultPermissionMode),
		DefaultPermissionModeUpdatedAt:  strings.TrimSpace(cfg.DefaultPermissionModeUpdatedAt),
		DefaultRunningSendMode:          defRunSend,
		DefaultRunningSendModeUpdatedAt: strings.TrimSpace(cfg.DefaultRunningSendModeUpdatedAt),
		CoordinatorCanApprove:           cloneBoolPtr(cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:  strings.TrimSpace(cfg.CoordinatorCanApproveUpdatedAt),
		SessionContext:                  ExportPortableSessionContext(cfg.SessionContext),
		Memory:                          exportPortableMemory(cfg.Memory),
		BackgroundModel:                 exportPortableBackgroundModel(cfg.BackgroundModel),
		VoicePolishModel:                exportPortableBackgroundModel(cfg.VoicePolishModel),
		VoiceASR:                        exportPortableVoiceASR(cfg.VoiceASR),
		MeshSchedule:                    exportPortableMeshSchedule(cfg.Mesh),
		DeviceTokens:                    ExportPortableDeviceTokens(cfg.HTTP.DeviceTokens),
		VaultSecurity:                   exportPortableVaultSecurity(cfg.VaultSecurity),
		UIMode:                          exportPortableUIMode(cfg.UIMode),
	}
	b.ContentHash = ComputePortableContentHash(&b)
	return b
}

// ExportPortableBotsSubset exports a lightweight PortableBundle containing only
// the specified bots (no projects, no global settings, no untouched bots).
// Receiving peers merge only the included bots and leave all other entities intact.
func ExportPortableBotsSubset(bots []BotConfig, sourceHost string, opts PortableExportOptions) PortableBundle {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	nowStr, host := now.UTC().Format(time.RFC3339), strings.TrimSpace(sourceHost)
	out := PortableBundle{
		Version:    1,
		SourceHost: host,
		Bots:       make([]PortableBotConfig, 0, len(bots)),
	}
	for _, b := range bots {
		scheds := SanitizePortableSchedules(b.Schedules)
		meta, hasMeta := opts.BotMeta[b.ID]
		updatedAt := strings.TrimSpace(meta.UpdatedAt)
		if !hasMeta && updatedAt == "" {
			updatedAt = nowStr
		}
		updatedBy := cmp.Or(strings.TrimSpace(meta.UpdatedBy), host)
		var delScheds []string
		if len(meta.DeletedSchedules) > 0 || len(meta.DeletedScheduleAt) > 0 {
			activeScheds := make(map[string]bool, len(scheds))
			for _, sc := range scheds {
				activeScheds[sc.EffectiveID()] = true
			}
			delSchedSet := make(map[string]bool, len(meta.DeletedSchedules)+len(meta.DeletedScheduleAt))
			for _, sid := range meta.DeletedSchedules {
				if sid = strings.TrimSpace(sid); sid != "" && !activeScheds[sid] {
					delSchedSet[sid] = true
				}
			}
			for sid := range meta.DeletedScheduleAt {
				if sid = strings.TrimSpace(sid); sid != "" && !activeScheds[sid] {
					delSchedSet[sid] = true
				}
			}
			if len(delSchedSet) > 0 {
				delScheds = make([]string, 0, len(delSchedSet))
				for sid := range delSchedSet {
					delScheds = append(delScheds, sid)
				}
				sort.Strings(delScheds)
			}
		}
		snap := exportPortableBotSnapshotWithSchedules(b, scheds, host, false)
		snap.DeletedSchedules, snap.UpdatedAt, snap.UpdatedBy = delScheds, updatedAt, updatedBy
		out.Bots = append(out.Bots, snap)
	}
	out.ContentHash = ComputePortableContentHash(&out)
	return out
}

func ExportPortable(cfg *HubConfig, sourceHost string) PortableBundle {
	return ExportPortableWithOptions(cfg, sourceHost, PortableExportOptions{})
}
func ExportPortableWithOptions(cfg *HubConfig, sourceHost string, opts PortableExportOptions) PortableBundle {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	nowStr, host := now.UTC().Format(time.RFC3339), strings.TrimSpace(sourceHost)
	if cfg == nil {
		b := PortableBundle{Version: 1, UpdatedAt: nowStr, SourceHost: host, Bots: []PortableBotConfig{}}
		b.ContentHash = ComputePortableContentHash(&b)
		return b
	}
	defRunSend := ""
	if m, err := NormalizeRunningSendMode(cfg.DefaultRunningSendMode); err == nil && strings.TrimSpace(cfg.DefaultRunningSendMode) != "" {
		defRunSend = m
	}
	defHarness, defHarnessAt := exportPortableDefaultHarness(cfg)
	customHarnesses, customHarnessesAt := exportPortableCustomHarnesses(cfg)
	defModel, defModels, defModelsAt := exportPortableDefaultModels(cfg)
	deskHarness, deskModel, deskWorkerAt := exportPortableDesktopWorker(cfg)
	subHarness, subModel, subWorkerAt := exportPortableSubagentWorker(cfg)
	out := PortableBundle{
		Version:                         1,
		UpdatedAt:                       nowStr,
		SourceHost:                      host,
		PrimaryBotID:                    strings.TrimSpace(cfg.PrimaryBotID),
		PrimaryBotUpdatedAt:             strings.TrimSpace(opts.PrimaryBotUpdatedAt),
		PinnedBots:                      SanitizePinnedBots(cfg.PinnedBots),
		PinnedBotsUpdatedAt:             strings.TrimSpace(cfg.PinnedBotsUpdatedAt),
		DefaultHarness:                  defHarness,
		DefaultHarnessUpdatedAt:         defHarnessAt,
		CustomHarnesses:                 customHarnesses,
		CustomHarnessesUpdatedAt:        customHarnessesAt,
		DefaultModel:                    defModel,
		DefaultModels:                   defModels,
		DefaultModelsUpdatedAt:          defModelsAt,
		DesktopHarness:                  deskHarness,
		DesktopModel:                    deskModel,
		DesktopWorkerUpdatedAt:          deskWorkerAt,
		SubagentHarness:                 subHarness,
		SubagentModel:                   subModel,
		SubagentWorkerUpdatedAt:         subWorkerAt,
		DefaultPermissionMode:           sanitizePortablePermissionMode(cfg.DefaultPermissionMode),
		DefaultPermissionModeUpdatedAt:  strings.TrimSpace(cfg.DefaultPermissionModeUpdatedAt),
		DefaultRunningSendMode:          defRunSend,
		DefaultRunningSendModeUpdatedAt: strings.TrimSpace(cfg.DefaultRunningSendModeUpdatedAt),
		CoordinatorCanApprove:           cloneBoolPtr(cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:  strings.TrimSpace(cfg.CoordinatorCanApproveUpdatedAt),
		SessionContext:                  ExportPortableSessionContext(cfg.SessionContext),
		Memory:                          exportPortableMemory(cfg.Memory),
		BackgroundModel:                 exportPortableBackgroundModel(cfg.BackgroundModel),
		VoicePolishModel:                exportPortableBackgroundModel(cfg.VoicePolishModel),
		VoiceASR:                        exportPortableVoiceASR(cfg.VoiceASR),
		MeshSchedule:                    exportPortableMeshSchedule(cfg.Mesh),
		DeviceTokens:                    ExportPortableDeviceTokens(cfg.HTTP.DeviceTokens),
		VaultSecurity:                   exportPortableVaultSecurity(cfg.VaultSecurity),
		UIMode:                          exportPortableUIMode(cfg.UIMode),
		Projects:                        exportPortableProjects(cfg.Projects),
		Bots:                            make([]PortableBotConfig, 0, len(cfg.Bots)),
	}
	var activeBots map[string]bool
	if len(opts.BotMeta) > 0 {
		activeBots = make(map[string]bool, len(cfg.Bots))
	}
	for _, b := range cfg.Bots {
		if activeBots != nil {
			activeBots[b.ID] = true
		}
		scheds := SanitizePortableSchedules(b.Schedules)
		meta, hasMeta := opts.BotMeta[b.ID]
		updatedAt := strings.TrimSpace(meta.UpdatedAt)
		if !hasMeta && updatedAt == "" {
			updatedAt = nowStr
		}
		updatedBy := cmp.Or(strings.TrimSpace(meta.UpdatedBy), host)
		var delScheds []string
		if len(meta.DeletedSchedules) > 0 || len(meta.DeletedScheduleAt) > 0 {
			activeScheds := make(map[string]bool, len(scheds))
			for _, sc := range scheds {
				activeScheds[sc.EffectiveID()] = true
			}
			delSchedSet := make(map[string]bool, len(meta.DeletedSchedules)+len(meta.DeletedScheduleAt))
			for _, sid := range meta.DeletedSchedules {
				if sid = strings.TrimSpace(sid); sid != "" && !activeScheds[sid] {
					delSchedSet[sid] = true
				}
			}
			for sid := range meta.DeletedScheduleAt {
				if sid = strings.TrimSpace(sid); sid != "" && !activeScheds[sid] {
					delSchedSet[sid] = true
				}
			}
			if len(delSchedSet) > 0 {
				delScheds = make([]string, 0, len(delSchedSet))
				for sid := range delSchedSet {
					delScheds = append(delScheds, sid)
				}
				sort.Strings(delScheds)
			}
		}
		snap := exportPortableBotSnapshotWithSchedules(b, scheds, host, false)
		snap.DeletedSchedules, snap.UpdatedAt, snap.UpdatedBy = delScheds, updatedAt, updatedBy
		out.Bots = append(out.Bots, snap)
	}
	if len(opts.BotMeta) > 0 {
		tombstoneIDs := make([]string, 0, len(opts.BotMeta))
		for id, meta := range opts.BotMeta {
			if id = strings.TrimSpace(id); id == "" || activeBots[id] || !meta.Deleted || !isBotIDValid(id) {
				continue
			}
			tombstoneIDs = append(tombstoneIDs, id)
		}
		sort.Strings(tombstoneIDs)
		for _, id := range tombstoneIDs {
			meta := opts.BotMeta[id]
			updatedAt, updatedBy := cmp.Or(strings.TrimSpace(meta.UpdatedAt), nowStr), cmp.Or(strings.TrimSpace(meta.UpdatedBy), host)
			out.Bots = append(out.Bots, PortableBotConfig{ID: id, Deleted: true, UpdatedAt: updatedAt, UpdatedBy: updatedBy})
		}
	}
	if len(opts.ProjectMeta) > 0 {
		activeProjs := make(map[string]bool, len(out.Projects))
		for i := range out.Projects {
			pid := strings.TrimSpace(out.Projects[i].ID)
			if activeProjs[pid] = true; strings.TrimSpace(out.Projects[i].UpdatedAt) == "" {
				if meta, ok := opts.ProjectMeta[pid]; ok && strings.TrimSpace(meta.UpdatedAt) != "" {
					out.Projects[i].UpdatedAt = strings.TrimSpace(meta.UpdatedAt)
				}
			}
		}
		delProjIDs := make([]string, 0, len(opts.ProjectMeta))
		for id, meta := range opts.ProjectMeta {
			if id = strings.TrimSpace(id); id == "" || activeProjs[id] || !meta.Deleted {
				continue
			}
			delProjIDs = append(delProjIDs, id)
		}
		sort.Strings(delProjIDs)
		for _, id := range delProjIDs {
			meta := opts.ProjectMeta[id]
			deletedAt, updatedBy := cmp.Or(strings.TrimSpace(meta.UpdatedAt), nowStr), cmp.Or(strings.TrimSpace(meta.UpdatedBy), host)
			out.DeletedProjects = append(out.DeletedProjects, PortableDeletedProject{ID: id, DeletedAt: deletedAt, UpdatedBy: updatedBy})
		}
	}
	out.ContentHash = ComputePortableContentHash(&out)
	return out
}
func sanitizeScheduleDeviceIDs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	if len(in) <= 8 {
		for _, raw := range in {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			dup := false
			for _, prev := range out {
				if strings.EqualFold(prev, id) {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, id)
			}
		}
	} else {
		seen := make(map[string]struct{}, len(in))
		for _, raw := range in {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			key := strings.ToLower(id)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key], out = struct{}{}, append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func SanitizePinnedBots(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	if len(in) <= 8 {
		for _, raw := range in {
			id := strings.TrimSpace(raw)
			if id == "" || slices.Contains(out, id) {
				continue
			}
			out = append(out, id)
		}
	} else {
		seen := make(map[string]struct{}, len(in))
		for _, raw := range in {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id], out = struct{}{}, append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func FilterPinnedBots(in []string, activeBots []BotConfig) []string {
	if len(in) == 0 || len(activeBots) == 0 {
		return nil
	}
	if len(in) <= 8 && len(activeBots) <= 16 {
		var out []string
		for _, raw := range in {
			id := strings.TrimSpace(raw)
			if id == "" || slices.Contains(out, id) {
				continue
			}
			for i := range activeBots {
				if strings.TrimSpace(activeBots[i].ID) == id {
					if out == nil {
						out = make([]string, 0, len(in))
					}
					out = append(out, id)
					break
				}
			}
		}
		return out
	}
	sanitized := SanitizePinnedBots(in)
	if len(sanitized) == 0 {
		return nil
	}
	active := make(map[string]struct{}, len(activeBots))
	for i := range activeBots {
		if id := strings.TrimSpace(activeBots[i].ID); id != "" {
			active[id] = struct{}{}
		}
	}
	out := make([]string, 0, len(sanitized))
	for _, id := range sanitized {
		if _, ok := active[id]; ok {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func applyPortablePinnedBots(localIDs []string, localUpdatedAt string, remoteIDs []string, remoteUpdatedAt string, activeBots []BotConfig, remoteHost, localHost string) ([]string, string, bool) {
	curIDs, inIDs, curAt, remAt := FilterPinnedBots(localIDs, activeBots), FilterPinnedBots(remoteIDs, activeBots), strings.TrimSpace(localUpdatedAt), strings.TrimSpace(remoteUpdatedAt)
	prunedLocal := !stringSlicesEqual(localIDs, curIDs)
	if remAt == "" && len(inIDs) == 0 {
		if prunedLocal {
			return curIDs, curAt, true
		}
		return localIDs, curAt, false
	}
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, strings.Join(inIDs, ","), strings.Join(curIDs, ",")) {
			if prunedLocal {
				return curIDs, curAt, true
			}
			return localIDs, curAt, false
		}
	} else if len(curIDs) > 0 && remAt == "" {
		if prunedLocal {
			return curIDs, curAt, true
		}
		return localIDs, curAt, false
	}
	changed := !stringSlicesEqual(localIDs, inIDs) || curAt != remAt
	return inIDs, remAt, changed
}
func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
func applyPortablePrimaryBot(localID, localUpdatedAt, remoteID, remoteUpdatedAt string, activeBots []BotConfig, remoteHost, localHost string) (string, bool) {
	rem := strings.TrimSpace(remoteID)
	if rem == "" {
		return strings.TrimSpace(localID), false
	}
	exists := false
	for _, b := range activeBots {
		if strings.TrimSpace(b.ID) == rem {
			exists = true
			break
		}
	}
	if !exists {
		return strings.TrimSpace(localID), false
	}
	loc, locAt, remAt := strings.TrimSpace(localID), strings.TrimSpace(localUpdatedAt), strings.TrimSpace(remoteUpdatedAt)
	if locAt != "" {
		if !isRemoteNewerWithTie(remAt, locAt, remoteHost, localHost, rem, loc) {
			return loc, false
		}
	} else if loc != "" && remAt == "" && loc != StarterBotID {
		return loc, false
	}
	if loc == rem {
		return loc, false
	}
	return rem, true
}
func exportPortableMeshSchedule(m *MeshConfig) *PortableMeshSchedule {
	if m == nil {
		return nil
	}
	order, onDemand, updatedAt := sanitizeScheduleDeviceIDs(m.DeviceOrder), sanitizeScheduleDeviceIDs(m.OnDemandDevices), strings.TrimSpace(m.DeviceOrderUpdatedAt)
	if len(order) == 0 && len(onDemand) == 0 && updatedAt == "" {
		return nil
	}
	return &PortableMeshSchedule{DeviceOrder: order, OnDemandDevices: onDemand, UpdatedAt: updatedAt}
}
func exportPortableUIMode(u *UIModeConfig) *PortableUIMode {
	norm := NormalizeUIModeConfig(u)
	if norm == nil {
		return nil
	}
	return &PortableUIMode{
		Mode:               norm.Mode,
		Categories:         norm.Categories,
		NodeOverrides:      norm.NodeOverrides,
		ExplicitlyChosen:   norm.ExplicitlyChosen,
		LegacyAutoDetected: norm.LegacyAutoDetected,
		UpdatedAt:          norm.UpdatedAt,
		UpdatedBy:          norm.UpdatedBy,
	}
}
func applyPortableUIMode(dst *UIModeConfig, src *PortableUIMode, remoteHost, localHost string) (*UIModeConfig, bool) {
	if src == nil {
		return dst, false
	}
	in := NormalizeUIModeConfig(&UIModeConfig{
		Mode:               src.Mode,
		Categories:         src.Categories,
		NodeOverrides:      src.NodeOverrides,
		ExplicitlyChosen:   src.ExplicitlyChosen,
		LegacyAutoDetected: src.LegacyAutoDetected,
		UpdatedAt:          src.UpdatedAt,
		UpdatedBy:          src.UpdatedBy,
	})
	if in == nil {
		return dst, false
	}
	if in.UpdatedBy == "" {
		in.UpdatedBy = strings.TrimSpace(remoteHost)
	}
	if dst != nil {
		curAt := strings.TrimSpace(dst.UpdatedAt)
		inAt := strings.TrimSpace(in.UpdatedAt)
		if curAt != "" && inAt != "" && inAt < curAt {
			return dst, false
		}
		if curAt == inAt && portableDigestHex(dst, 8) == portableDigestHex(in, 8) {
			return dst, false
		}
	}
	return CloneUIModeConfig(in), true
}
func exportPortableVaultSecurity(v *VaultSecurityConfig) *PortableVaultSecurity {
	if v == nil {
		return nil
	}
	lockOnSleep := v.EffectiveVaultLockOnSleep()
	requireBio := v.EffectiveRequireBiometricAutofill()
	return &PortableVaultSecurity{
		VaultAutoLockSeconds:     v.VaultAutoLockSeconds,
		VaultLockOnSleep:         &lockOnSleep,
		ClipboardClearSeconds:    v.ClipboardClearSeconds,
		RequireBiometricAutofill: &requireBio,
		UpdatedAt:                strings.TrimSpace(v.UpdatedAt),
		UpdatedBy:                strings.TrimSpace(v.UpdatedBy),
	}
}
func sanitizePortableVaultSecurity(src *PortableVaultSecurity) (*VaultSecurityConfig, bool) {
	if src == nil {
		return nil, false
	}
	if src.VaultAutoLockSeconds < 0 || src.VaultAutoLockSeconds > MaxVaultAutoLockSeconds {
		return nil, false
	}
	if src.ClipboardClearSeconds < 0 || src.ClipboardClearSeconds > MaxClipboardClearSeconds {
		return nil, false
	}
	lockOnSleep := true
	if src.VaultLockOnSleep != nil {
		lockOnSleep = *src.VaultLockOnSleep
	}
	requireBio := true
	if src.RequireBiometricAutofill != nil {
		requireBio = *src.RequireBiometricAutofill
	}
	return &VaultSecurityConfig{
		VaultAutoLockSeconds:     src.VaultAutoLockSeconds,
		VaultLockOnSleep:         &lockOnSleep,
		ClipboardClearSeconds:    src.ClipboardClearSeconds,
		RequireBiometricAutofill: &requireBio,
		UpdatedAt:                strings.TrimSpace(src.UpdatedAt),
		UpdatedBy:                strings.TrimSpace(src.UpdatedBy),
	}, true
}
func applyPortableVaultSecurity(dst *VaultSecurityConfig, src *PortableVaultSecurity, remoteHost, localHost string) (*VaultSecurityConfig, bool) {
	in, ok := sanitizePortableVaultSecurity(src)
	if !ok {
		return dst, false
	}
	if in.UpdatedBy == "" {
		in.UpdatedBy = strings.TrimSpace(remoteHost)
	}
	if dst != nil {
		curAt := strings.TrimSpace(dst.UpdatedAt)
		inAt := strings.TrimSpace(in.UpdatedAt)
		inVal := portableDigestHex(in, 8)
		curVal := portableDigestHex(dst, 8)
		remTie := cmp.Or(in.UpdatedBy, strings.TrimSpace(remoteHost))
		locTie := cmp.Or(strings.TrimSpace(dst.UpdatedBy), strings.TrimSpace(localHost))
		if curAt != "" {
			if !isRemoteNewerWithTie(inAt, curAt, remTie, locTie, inVal, curVal) {
				return dst, false
			}
		} else if inAt == "" {
			return dst, false
		}
		if dst.VaultAutoLockSeconds == in.VaultAutoLockSeconds &&
			dst.EffectiveVaultLockOnSleep() == in.EffectiveVaultLockOnSleep() &&
			dst.ClipboardClearSeconds == in.ClipboardClearSeconds &&
			dst.EffectiveRequireBiometricAutofill() == in.EffectiveRequireBiometricAutofill() &&
			curAt == inAt &&
			strings.TrimSpace(dst.UpdatedBy) == in.UpdatedBy {
			return dst, false
		}
	}
	return in, true
}
func applyPortableMeshSchedule(dst *MeshConfig, src *PortableMeshSchedule, remoteHost, localHost string) (*MeshConfig, bool) {
	if src == nil {
		return dst, false
	}
	inOrder, inOnDemand, inUpdated := sanitizeScheduleDeviceIDs(src.DeviceOrder), sanitizeScheduleDeviceIDs(src.OnDemandDevices), strings.TrimSpace(src.UpdatedAt)
	if len(inOrder) == 0 && len(inOnDemand) == 0 && inUpdated == "" {
		return dst, false
	}
	var curOrder, curOnDemand []string
	var curUpdated string
	if dst != nil {
		curOrder = sanitizeScheduleDeviceIDs(dst.DeviceOrder)
		curOnDemand = sanitizeScheduleDeviceIDs(dst.OnDemandDevices)
		curUpdated = strings.TrimSpace(dst.DeviceOrderUpdatedAt)
	}
	if curUpdated != "" {
		if !isRemoteNewerWithTie(inUpdated, curUpdated, remoteHost, localHost, strings.Join(inOrder, ",")+"|"+strings.Join(inOnDemand, ","), strings.Join(curOrder, ",")+"|"+strings.Join(curOnDemand, ",")) {
			return dst, false
		}
	} else if (len(curOrder) > 0 || len(curOnDemand) > 0) && inUpdated == "" {
		return dst, false
	}
	next := CloneMeshConfig(dst)
	zzSet(next == nil, &next, &MeshConfig{})
	changed := !stringSlicesEqual(curOrder, inOrder) || !stringSlicesEqual(curOnDemand, inOnDemand) || curUpdated != inUpdated
	next.DeviceOrder, next.OnDemandDevices, next.DeviceOrderUpdatedAt = inOrder, inOnDemand, inUpdated
	return next, changed
}
func exportPortableMemory(m *MemoryConfig) *PortableMemoryConfig {
	if m == nil {
		return nil
	}
	pm := &PortableMemoryConfig{Coexistence: m.EffectiveCoexistence(), SnapshotMaxChars: m.SnapshotMaxChars, UpdatedAt: strings.TrimSpace(m.UpdatedAt)}
	if m.Enabled != nil {
		v := *m.Enabled
		pm.Enabled = &v
	}
	if m.DisableClaudeAutoMemory != nil {
		v := *m.DisableClaudeAutoMemory
		pm.DisableClaudeAutoMemory = &v
	}
	if m.Dream != nil {
		d := *m.Dream
		if m.Dream.Enabled != nil {
			v := *m.Dream.Enabled
			d.Enabled = &v
		}
		pm.Dream = &d
	}
	if m.Embedding != nil {
		pm.Embedding = &MemoryEmbedConfig{Enabled: m.Embedding.Enabled, Provider: strings.TrimSpace(m.Embedding.Provider), LocalModel: strings.TrimSpace(m.Embedding.LocalModel), BaseURL: strings.TrimSpace(m.Embedding.BaseURL), Model: strings.TrimSpace(m.Embedding.Model), UpdatedAt: strings.TrimSpace(m.Embedding.UpdatedAt)}
	}
	return pm
}
func exportPortableBackgroundModel(b *BackgroundModelConfig) *BackgroundModelConfig {
	if b == nil {
		return nil
	}
	return &BackgroundModelConfig{Provider: b.EffectiveProvider(), Harness: strings.TrimSpace(b.Harness), Model: strings.TrimSpace(b.Model), BaseURL: strings.TrimSpace(b.BaseURL), UpdatedAt: strings.TrimSpace(b.UpdatedAt)}
}
func exportPortableVoiceASR(v *VoiceASRConfig) *VoiceASRConfig {
	if v == nil {
		return nil
	}
	return &VoiceASRConfig{BaseURL: strings.TrimSpace(v.BaseURL), Model: strings.TrimSpace(v.Model), UpdatedAt: strings.TrimSpace(v.UpdatedAt)}
}
func applyPortableVoiceASR(dst, src *VoiceASRConfig, remoteHost, localHost string) (*VoiceASRConfig, bool) {
	if src == nil {
		return dst, false
	}
	var existingKey, existingBase, existingModel, curAt string
	if dst != nil {
		existingKey, existingBase, existingModel, curAt = dst.APIKey, dst.BaseURL, dst.Model, strings.TrimSpace(dst.UpdatedAt)
	}
	remAt := strings.TrimSpace(src.UpdatedAt)
	if curAt != "" && !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, canonicalTieValue(src), canonicalTieValue(dst)) {
		return dst, false
	}
	next := &VoiceASRConfig{BaseURL: strings.TrimSpace(src.BaseURL), Model: strings.TrimSpace(src.Model), APIKey: existingKey, UpdatedAt: cmp.Or(remAt, curAt)}
	if ContainsEnvRef(existingBase) {
		next.BaseURL = existingBase
	}
	if ContainsEnvRef(existingModel) {
		next.Model = existingModel
	}
	if dst != nil && *dst == *next {
		return dst, false
	}
	return next, true
}
func applyPortableBackgroundModel(dst, src *BackgroundModelConfig, remoteHost, localHost string) (*BackgroundModelConfig, bool) {
	if src == nil {
		return dst, false
	}
	var existingKey, existingBase, existingModel, curAt string
	if dst != nil {
		existingKey, existingBase, existingModel, curAt = dst.APIKey, dst.BaseURL, dst.Model, strings.TrimSpace(dst.UpdatedAt)
	}
	remAt := strings.TrimSpace(src.UpdatedAt)
	if curAt != "" && !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, canonicalTieValue(src), canonicalTieValue(dst)) {
		return dst, false
	}
	next := &BackgroundModelConfig{Provider: src.EffectiveProvider(), Harness: strings.TrimSpace(src.Harness), Model: strings.TrimSpace(src.Model), BaseURL: strings.TrimSpace(src.BaseURL), APIKey: existingKey, UpdatedAt: cmp.Or(remAt, curAt)}
	if ContainsEnvRef(existingBase) {
		next.BaseURL = existingBase
	}
	if ContainsEnvRef(existingModel) {
		next.Model = existingModel
	}
	if dst != nil && *dst == *next {
		return dst, false
	}
	return next, true
}
func applyPortableMemory(dst *MemoryConfig, src *PortableMemoryConfig, remoteHost, localHost string) (*MemoryConfig, bool) {
	if src == nil {
		return dst, false
	}
	next := &MemoryConfig{}
	if dst != nil {
		if *next = *dst; dst.Enabled != nil {
			v := *dst.Enabled
			next.Enabled = &v
		}
		if dst.DisableClaudeAutoMemory != nil {
			v := *dst.DisableClaudeAutoMemory
			next.DisableClaudeAutoMemory = &v
		}
		if dst.Dream != nil {
			d := *dst.Dream
			if dst.Dream.Enabled != nil {
				v := *dst.Dream.Enabled
				d.Enabled = &v
			}
			next.Dream = &d
		}
		if dst.Embedding != nil {
			e := *dst.Embedding
			next.Embedding = &e
		}
	}
	curAt := strings.TrimSpace(next.UpdatedAt)
	remAt := strings.TrimSpace(src.UpdatedAt)
	if curAt == "" || isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, canonicalTieValue(src), canonicalTieValue(exportPortableMemory(dst))) {
		if src.Enabled != nil {
			v := *src.Enabled
			next.Enabled = &v
		}
		if c, err := NormalizeMemoryCoexistence(src.Coexistence); err == nil && src.Coexistence != "" {
			next.Coexistence = c
		}
		if src.SnapshotMaxChars > 0 {
			next.SnapshotMaxChars = src.SnapshotMaxChars
		}
		if src.DisableClaudeAutoMemory != nil {
			v := *src.DisableClaudeAutoMemory
			next.DisableClaudeAutoMemory = &v
		}
		if src.Dream != nil {
			d := *src.Dream
			if src.Dream.Enabled != nil {
				v := *src.Dream.Enabled
				d.Enabled = &v
			}
			if next.Dream != nil && ContainsEnvRef(next.Dream.Model) {
				d.Model = next.Dream.Model
			}
			next.Dream = &d
		}
		next.UpdatedAt = cmp.Or(remAt, curAt)
	}
	if src.Embedding != nil {
		var existingKey, existingMirror, existingBase, existingModel, existingUpdatedAt string
		var existingIdle int
		if next.Embedding != nil {
			existingKey, existingIdle, existingMirror, existingBase, existingModel, existingUpdatedAt = next.Embedding.APIKey, next.Embedding.IdleTimeoutSec, next.Embedding.MirrorURL, next.Embedding.BaseURL, next.Embedding.Model, strings.TrimSpace(next.Embedding.UpdatedAt)
		}
		if srcUpdatedAt := strings.TrimSpace(src.Embedding.UpdatedAt); !(existingUpdatedAt != "" && (srcUpdatedAt == "" || isLocalNewerThanRemote(existingUpdatedAt, srcUpdatedAt))) {
			baseURL := strings.TrimSpace(src.Embedding.BaseURL)
			zzSet(ContainsEnvRef(existingBase), &baseURL, existingBase)
			model := strings.TrimSpace(src.Embedding.Model)
			zzSet(ContainsEnvRef(existingModel), &model, existingModel)
			updatedAt := srcUpdatedAt
			updatedAt = cmp.Or(updatedAt, existingUpdatedAt)
			next.Embedding = &MemoryEmbedConfig{Enabled: src.Embedding.Enabled, Provider: strings.TrimSpace(src.Embedding.Provider), LocalModel: strings.TrimSpace(src.Embedding.LocalModel), IdleTimeoutSec: existingIdle, MirrorURL: existingMirror, BaseURL: baseURL, APIKey: existingKey, Model: model, UpdatedAt: updatedAt}
		}
	}
	if memoryConfigEqual(dst, next) {
		return dst, false
	}
	return next, true
}
func applyPortableSessionContext(dst, src *SessionContextConfig, remoteHost, localHost string) (*SessionContextConfig, bool) {
	cleanSrc := ExportPortableSessionContext(src)
	if cleanSrc == nil {
		return dst, false
	}
	if err := ValidateSessionContextConfig(cleanSrc); err != nil {
		return dst, false
	}
	cur := ExportPortableSessionContext(dst)
	curAt := ""
	if cur != nil {
		curAt = strings.TrimSpace(cur.UpdatedAt)
	}
	remAt := strings.TrimSpace(cleanSrc.UpdatedAt)
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, canonicalTieValue(cleanSrc), canonicalTieValue(cur)) {
			return dst, false
		}
	} else if cur != nil && remAt == "" {
		return dst, false
	}
	if sessionContextEqual(cur, cleanSrc) {
		return dst, false
	}
	return cleanSrc, true
}
func applyPortableDefaultPermissionMode(localVal, localAt, remoteVal, remoteAt, remoteHost, localHost string) (string, string, bool) {
	curVal, curAt := sanitizePortablePermissionMode(localVal), strings.TrimSpace(localAt)
	remAt := strings.TrimSpace(remoteAt)
	remVal := ""
	if strings.TrimSpace(remoteVal) != "" {
		norm, err := NormalizePermissionMode(remoteVal)
		if err != nil {
			return localVal, curAt, false
		}
		remVal = norm
	}
	if remVal == "" && remAt == "" {
		return localVal, curAt, false
	}
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, remVal, curVal) {
			return localVal, curAt, false
		}
	} else if curVal != "" && remAt == "" {
		return localVal, curAt, false
	}
	changed := curVal != remVal || curAt != remAt
	return remVal, remAt, changed
}
func applyPortableDefaultRunningSendMode(localVal, localAt, remoteVal, remoteAt, remoteHost, localHost string) (string, string, bool) {
	curVal := ""
	if strings.TrimSpace(localVal) != "" {
		if norm, err := NormalizeRunningSendMode(localVal); err == nil {
			curVal = norm
		}
	}
	curAt, remAt := strings.TrimSpace(localAt), strings.TrimSpace(remoteAt)
	remVal := ""
	if strings.TrimSpace(remoteVal) != "" {
		norm, err := NormalizeRunningSendMode(remoteVal)
		if err != nil {
			return localVal, curAt, false
		}
		remVal = norm
	}
	if remVal == "" && remAt == "" {
		return localVal, curAt, false
	}
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, remVal, curVal) {
			return localVal, curAt, false
		}
	} else if curVal != "" && remAt == "" {
		return localVal, curAt, false
	}
	changed := curVal != remVal || curAt != remAt
	return remVal, remAt, changed
}
func applyPortableCoordinatorCanApprove(localVal *bool, localAt string, remoteVal *bool, remoteAt, remoteHost, localHost string) (*bool, string, bool) {
	curAt, remAt := strings.TrimSpace(localAt), strings.TrimSpace(remoteAt)
	if remoteVal == nil && remAt == "" {
		return localVal, curAt, false
	}
	if curAt != "" {
		remTie, locTie := "0", "0"
		if remoteVal != nil && *remoteVal {
			remTie = "1"
		}
		if localVal != nil && *localVal {
			locTie = "1"
		}
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, remTie, locTie) {
			return localVal, curAt, false
		}
	} else if localVal != nil && remAt == "" {
		return localVal, curAt, false
	}
	nextVal := cloneBoolPtr(remoteVal)
	changed := !boolPtrEqual(localVal, nextVal) || curAt != remAt
	return nextVal, remAt, changed
}
func applyPortableDefaultHarness(localVal, localAt string, remoteVal *string, remoteAt, remoteHost, localHost string) (string, string, bool) {
	curVal, curAt := strings.TrimSpace(localVal), strings.TrimSpace(localAt)
	remAt := strings.TrimSpace(remoteAt)
	if remoteVal == nil {
		return localVal, curAt, false
	}
	remVal := strings.TrimSpace(*remoteVal)
	if ContainsEnvRef(remVal) || ContainsEnvRef(localVal) {
		return localVal, curAt, false
	}
	if remVal == "" && remAt == "" {
		return localVal, curAt, false
	}
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, remVal, curVal) {
			return localVal, curAt, false
		}
	} else if curVal != "" && remAt == "" {
		return localVal, curAt, false
	}
	changed := curVal != remVal || curAt != remAt
	return remVal, remAt, changed
}
func applyPortableCustomHarnesses(localList []CustomHarnessConfig, localAt string, remoteList *[]CustomHarnessConfig, remoteAt, remoteHost, localHost string) ([]CustomHarnessConfig, string, bool) {
	curAt, remAt := strings.TrimSpace(localAt), strings.TrimSpace(remoteAt)
	if remoteList == nil {
		return localList, curAt, false
	}
	remNorm, err := NormalizeCustomHarnesses(*remoteList, nil)
	if err != nil {
		return localList, curAt, false
	}
	curNorm := CloneCustomHarnesses(localList)
	if len(remNorm) == 0 && remAt == "" {
		return localList, curAt, false
	}
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, canonicalTieValue(remNorm), canonicalTieValue(curNorm)) {
			return localList, curAt, false
		}
	} else if len(curNorm) > 0 && remAt == "" {
		return localList, curAt, false
	}
	changed := !customHarnessesEqual(curNorm, remNorm) || curAt != remAt
	return remNorm, remAt, changed
}
func applyPortableDefaultModels(localModel string, localModels map[string]string, localAt string, remoteModel *string, remoteModels *map[string]string, remoteAt, remoteHost, localHost string) (string, map[string]string, string, bool) {
	curAt, remAt := strings.TrimSpace(localAt), strings.TrimSpace(remoteAt)
	if remoteModel == nil && remoteModels == nil {
		return localModel, localModels, curAt, false
	}
	curModel := strings.TrimSpace(localModel)
	curModels := make(map[string]string, len(localModels))
	for k, v := range localModels {
		if nk, nv := strings.TrimSpace(k), strings.TrimSpace(v); nk != "" && nv != "" {
			curModels[nk] = nv
		}
	}
	if len(curModels) == 0 {
		curModels = nil
	}
	remModel := curModel
	if remoteModel != nil {
		rm := strings.TrimSpace(*remoteModel)
		if ValidateModelID(rm) != nil {
			return localModel, localModels, curAt, false
		}
		if !ContainsEnvRef(rm) && !ContainsEnvRef(localModel) {
			remModel = rm
		}
	}
	var remModels map[string]string
	if remoteModels != nil {
		san := SanitizePortableDefaultModels(*remoteModels)
		if len(san) > 0 {
			remModels = san
		}
		// Preserve local env-ref entries if the remote does not override them.
		for k, v := range curModels {
			if ContainsEnvRef(v) {
				if remModels == nil {
					remModels = make(map[string]string)
				}
				remModels[k] = v
			}
		}
	} else {
		remModels = curModels
	}
	if remModel == "" && len(remModels) == 0 && remAt == "" {
		return localModel, localModels, curAt, false
	}
	remTie := canonicalTieValue(struct {
		M  string            `json:"m"`
		Ms map[string]string `json:"ms"`
	}{M: remModel, Ms: remModels})
	locTie := canonicalTieValue(struct {
		M  string            `json:"m"`
		Ms map[string]string `json:"ms"`
	}{M: curModel, Ms: curModels})
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, remTie, locTie) {
			return localModel, localModels, curAt, false
		}
	} else if (curModel != "" || len(curModels) > 0) && remAt == "" {
		return localModel, localModels, curAt, false
	}
	changed := curModel != remModel || !maps.Equal(curModels, remModels) || curAt != remAt
	return remModel, remModels, remAt, changed
}
func applyPortableDesktopWorker(localHarness, localModel, localAt string, remoteHarness, remoteModel *string, remoteAt, remoteHost, localHost string) (string, string, string, bool) {
	curAt, remAt := strings.TrimSpace(localAt), strings.TrimSpace(remoteAt)
	if remoteHarness == nil && remoteModel == nil {
		return localHarness, localModel, curAt, false
	}
	curH, curM := strings.TrimSpace(localHarness), strings.TrimSpace(localModel)
	remH, remM := curH, curM
	if remoteHarness != nil {
		rh := strings.TrimSpace(*remoteHarness)
		if !ContainsEnvRef(rh) && !ContainsEnvRef(localHarness) {
			remH = rh
		}
	}
	if remoteModel != nil {
		rm := strings.TrimSpace(*remoteModel)
		if ValidateModelID(rm) != nil {
			return localHarness, localModel, curAt, false
		}
		if !ContainsEnvRef(rm) && !ContainsEnvRef(localModel) {
			remM = rm
		}
	}
	if remH == "" && remM == "" && remAt == "" {
		return localHarness, localModel, curAt, false
	}
	remTie, locTie := remH+"\x00"+remM, curH+"\x00"+curM
	if curAt != "" {
		if !isRemoteNewerWithTie(remAt, curAt, remoteHost, localHost, remTie, locTie) {
			return localHarness, localModel, curAt, false
		}
	} else if (curH != "" || curM != "") && remAt == "" {
		return localHarness, localModel, curAt, false
	}
	changed := curH != remH || curM != remM || curAt != remAt
	return remH, remM, remAt, changed
}
func applyPortableSubagentWorker(localHarness, localModel, localAt string, remoteHarness, remoteModel *string, remoteAt, remoteHost, localHost string) (string, string, string, bool) {
	return applyPortableDesktopWorker(localHarness, localModel, localAt, remoteHarness, remoteModel, remoteAt, remoteHost, localHost)
}
func ApplyPortable(cfg *HubConfig, bundle PortableBundle) (changed bool, added []string, updated []string, err error) {
	res, err := ApplyPortableWithOptions(cfg, bundle, PortableApplyOptions{})
	return res.Changed, res.Added, res.Updated, err
}
func ApplyPortableWithOptions(cfg *HubConfig, bundle PortableBundle, opts PortableApplyOptions) (PortableApplyResult, error) {
	var res PortableApplyResult
	if cfg == nil {
		return res, nil
	}
	remoteHost := strings.TrimSpace(bundle.SourceHost)
	localHost := strings.TrimSpace(opts.LocalHost)
	if localHost == "" && cfg.Node != nil {
		localHost = strings.TrimSpace(cfg.Node.ID)
	}
	nextDefHarness, nextDefHarnessAt, defHarnessChanged := applyPortableDefaultHarness(cfg.DefaultHarness, cfg.DefaultHarnessUpdatedAt, bundle.DefaultHarness, bundle.DefaultHarnessUpdatedAt, remoteHost, localHost)
	if defHarnessChanged {
		cfg.DefaultHarness, cfg.DefaultHarnessUpdatedAt, res.Changed = nextDefHarness, nextDefHarnessAt, true
	}
	nextCustomHarnesses, nextCustomHarnessesAt, customHarnessesChanged := applyPortableCustomHarnesses(cfg.CustomHarnesses, cfg.CustomHarnessesUpdatedAt, bundle.CustomHarnesses, bundle.CustomHarnessesUpdatedAt, remoteHost, localHost)
	if customHarnessesChanged {
		cfg.CustomHarnesses, cfg.CustomHarnessesUpdatedAt, res.Changed = nextCustomHarnesses, nextCustomHarnessesAt, true
	}
	nextDefModel, nextDefModels, nextDefModelsAt, defModelsChanged := applyPortableDefaultModels(cfg.DefaultModel, cfg.DefaultModels, cfg.DefaultModelsUpdatedAt, bundle.DefaultModel, bundle.DefaultModels, bundle.DefaultModelsUpdatedAt, remoteHost, localHost)
	if defModelsChanged {
		cfg.DefaultModel, cfg.DefaultModels, cfg.DefaultModelsUpdatedAt, res.Changed = nextDefModel, nextDefModels, nextDefModelsAt, true
	}
	nextDeskHarness, nextDeskModel, nextDeskWorkerAt, deskWorkerChanged := applyPortableDesktopWorker(cfg.DesktopHarness, cfg.DesktopModel, cfg.DesktopWorkerUpdatedAt, bundle.DesktopHarness, bundle.DesktopModel, bundle.DesktopWorkerUpdatedAt, remoteHost, localHost)
	if deskWorkerChanged {
		cfg.DesktopHarness, cfg.DesktopModel, cfg.DesktopWorkerUpdatedAt, res.Changed = nextDeskHarness, nextDeskModel, nextDeskWorkerAt, true
	}
	nextSubHarness, nextSubModel, nextSubWorkerAt, subWorkerChanged := applyPortableSubagentWorker(cfg.SubagentHarness, cfg.SubagentModel, cfg.SubagentWorkerUpdatedAt, bundle.SubagentHarness, bundle.SubagentModel, bundle.SubagentWorkerUpdatedAt, remoteHost, localHost)
	if subWorkerChanged {
		cfg.SubagentHarness, cfg.SubagentModel, cfg.SubagentWorkerUpdatedAt, res.Changed = nextSubHarness, nextSubModel, nextSubWorkerAt, true
	}
	if defHarnessChanged || defModelsChanged {
		effHarness := cfg.EffectiveDefaultHarness()
		for i := range cfg.Bots {
			if cfg.Bots[i].HarnessInherited {
				cfg.Bots[i].Harness = effHarness
			}
			if cfg.Bots[i].ModelInherited {
				cfg.Bots[i].Model = cfg.DefaultModelFor(cfg.Bots[i].Harness)
			}
		}
	}
	var (
		skippedBots       map[string]bool
		deletedBots       map[string]bool
		resolvedBots      map[string]BotConfig
		appliedRemoteBots map[string]PortableBotConfig
	)
	if !bundle.SettingsOnly && len(bundle.Bots) > 0 {
		byID := make(map[string]int, len(cfg.Bots))
		for i, b := range cfg.Bots {
			byID[b.ID] = i
		}
		defHarness := cmp.Or(strings.TrimSpace(cfg.DefaultHarness), "opencode")
		for _, pb := range bundle.Bots {
			id := strings.TrimSpace(pb.ID)
			if id == "" || !isBotIDValid(id) {
				continue
			}
			if opts.SkipBots[id] {
				if skippedBots == nil {
					skippedBots = make(map[string]bool)
				}
				skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
				continue
			}
			localMeta, forceRemote, mergeMode := opts.LocalBotMeta[id], opts.ForceRemoteBots[id], opts.MergeBots[id]
			if pb.Deleted {
				if idx, exists := byID[id]; exists {
					if !forceRemote && isLocalNewerThanRemote(localMeta.UpdatedAt, pb.UpdatedAt) {
						if skippedBots == nil {
							skippedBots = make(map[string]bool)
						}
						skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
						continue
					}
					cfg.Bots = append(cfg.Bots[:idx], cfg.Bots[idx+1:]...)
					delete(byID, id)
					for i, b := range cfg.Bots {
						byID[b.ID] = i
					}
					if deletedBots == nil {
						deletedBots = make(map[string]bool)
					}
					deletedBots[id] = true
					res.Changed = true
					res.Deleted = append(res.Deleted, id)
					res.Updated = append(res.Updated, id)
					res.NeedsWorkspaceGlue = true
				}
				continue
			}
			name := cmp.Or(strings.TrimSpace(pb.Name), id)
			projTarget, ptErr := NormalizeProjectTarget(pb.ProjectTarget)
			zzSet(ptErr != nil, &projTarget, "")
			remoteAllowed := SanitizePortableAllowedProjects(pb.AllowedProjects)
			remoteEnvRefs := SanitizePortableEnvRefs(pb.EnvRefs)
			remoteBins := SanitizePortableBins(pb.RequiresBins)
			remoteSetupCmd := strings.TrimSpace(pb.SetupCommand)
			remoteAutoApprove := cloneBoolPtr(pb.AutoApprove)
			remotePermMode := sanitizePortablePermissionMode(pb.PermissionMode)
			remoteTimeoutSec := pb.TimeoutSec
			if remoteTimeoutSec < 0 {
				remoteTimeoutSec = 0
			}
			remoteBrowserMode := sanitizePortableBrowserMode(pb.BrowserMode)
			remoteCoordApprove := cloneBoolPtr(pb.CoordinatorCanApprove)
			remoteSessionCtx := ExportPortableSessionContext(pb.SessionContext)
			if remoteSessionCtx != nil && ValidateSessionContextConfig(remoteSessionCtx) != nil {
				remoteSessionCtx = nil
			}
			if idx, exists := byID[id]; exists {
				if !forceRemote && !mergeMode && isLocalNewerThanRemote(localMeta.UpdatedAt, pb.UpdatedAt) {
					if skippedBots == nil {
						skippedBots = make(map[string]bool)
					}
					skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
					continue
				}
				cur := cfg.Bots[idx]
				mergedScheds, curAllowed, curEnvRefs, curBins, curSetupCmd, nextName := mergeSchedulesWithTombstones(cur.Schedules, pb.Schedules, pb.DeletedSchedules, localMeta, pb.UpdatedAt, forceRemote), SanitizePortableAllowedProjects(cur.AllowedProjects), SanitizePortableEnvRefs(cur.EnvRefs), SanitizePortableBins(cur.RequiresBins), strings.TrimSpace(cur.SetupCommand), name
				curPermMode, curTimeoutSec, curBrowserMode, curSessionCtx := sanitizePortablePermissionMode(cur.PermissionMode), portableBotTimeoutSec(cur), sanitizePortableBrowserMode(cur.BrowserMode), ExportPortableSessionContext(cur.SessionContext)
				curRawHarness, curRawModel, curModelOpts := portableBotHarness(cur), portableBotModel(cur), SanitizePortableModelOptions(cur.ModelOptions)
				curHarnessWasInherited := cur.HarnessInherited || strings.TrimSpace(cur.Harness) == ""
				curModelWasInherited := cur.ModelInherited || strings.TrimSpace(cur.Model) == ""
				nextHarness, nextHarnessInherited := cur.Harness, cur.HarnessInherited
				if pb.Harness != nil {
					if rh := strings.TrimSpace(*pb.Harness); !ContainsEnvRef(rh) {
						if !mergeMode || curRawHarness == "" {
							if rh == "" {
								if !curHarnessWasInherited {
									nextHarness, nextHarnessInherited = defHarness, true
								}
							} else {
								nextHarness, nextHarnessInherited = rh, false
							}
						}
					}
				}
				nextModel, nextModelInherited := cur.Model, cur.ModelInherited
				if pb.Model != nil {
					if rm := strings.TrimSpace(*pb.Model); !ContainsEnvRef(rm) && !ContainsEnvRef(cur.Model) {
						if !mergeMode || curRawModel == "" {
							if rm == "" {
								if !curModelWasInherited || nextHarness != cur.Harness {
									nextModel, nextModelInherited = cfg.DefaultModelFor(nextHarness), true
								}
							} else {
								nextModel, nextModelInherited = rm, false
							}
						}
					}
				} else if nextHarness != cur.Harness && curModelWasInherited {
					nextModel = cfg.DefaultModelFor(nextHarness)
				}
				nextModelOpts := curModelOpts
				if pb.ModelOptions != nil {
					remOpts := SanitizePortableModelOptions(*pb.ModelOptions)
					if mergeMode {
						nextModelOpts = mergePortableModelOptions(curModelOpts, remOpts)
					} else {
						nextModelOpts = remOpts
					}
				}
				curSubHarness, curSubModel := strings.TrimSpace(cur.SubagentHarness), strings.TrimSpace(cur.SubagentModel)
				nextSubHarness, nextSubModel := curSubHarness, curSubModel
				if pb.SubagentHarness != nil {
					if rh := strings.TrimSpace(*pb.SubagentHarness); !ContainsEnvRef(rh) && !ContainsEnvRef(cur.SubagentHarness) {
						if !mergeMode || curSubHarness == "" {
							nextSubHarness = rh
						}
					}
				}
				if pb.SubagentModel != nil {
					if rm := strings.TrimSpace(*pb.SubagentModel); ValidateModelID(rm) == nil && !ContainsEnvRef(rm) && !ContainsEnvRef(cur.SubagentModel) {
						if !mergeMode || curSubModel == "" {
							nextSubModel = rm
						}
					}
				}
				curDeskTarget, _ := NormalizeDesktopTarget(cur.DesktopTarget)
				nextDeskTarget := curDeskTarget
				if pb.DesktopTarget != nil {
					if normDT, dtErr := NormalizeDesktopTarget(*pb.DesktopTarget); dtErr == nil {
						if !mergeMode || curDeskTarget == "" {
							nextDeskTarget = normDT
						}
					}
				}
				nextRawHarness := portableBotHarness(BotConfig{Harness: nextHarness, HarnessInherited: nextHarnessInherited})
				nextRawModel := portableBotModel(BotConfig{Model: nextModel, ModelInherited: nextModelInherited})
				nextTag, _ := NormalizeBotTag(pb.Tag)
				nextDesc, nextAvatar, nextColor, nextPrivate, nextWorkspaceSandbox, nextProjTarget, nextAllowed, nextEnvRefs, nextBins, nextSetupCmd := pb.Description, pb.Avatar, pb.Color, pb.PrivateSessions, pb.WorkspaceSandbox, projTarget, remoteAllowed, remoteEnvRefs, remoteBins, remoteSetupCmd
				nextAutoApprove, nextPermMode, nextTimeoutSec, nextBrowserMode, nextCoordApprove, nextSessionCtx := remoteAutoApprove, remotePermMode, remoteTimeoutSec, remoteBrowserMode, remoteCoordApprove, remoteSessionCtx
				if mergeMode {
					zzSet(strings.TrimSpace(cur.Name) != "", &nextName, cur.Name)
					zzSet(strings.TrimSpace(cur.Tag) != "", &nextTag, cur.Tag)
					zzSet(strings.TrimSpace(cur.Description) != "", &nextDesc, cur.Description)
					zzSet(strings.TrimSpace(cur.Avatar) != "", &nextAvatar, cur.Avatar)
					zzSet(strings.TrimSpace(cur.Color) != "", &nextColor, cur.Color)
					nextPrivate, nextWorkspaceSandbox = cur.PrivateSessions || pb.PrivateSessions, cur.WorkspaceSandbox || pb.WorkspaceSandbox
					zzSet(strings.TrimSpace(cur.ProjectTarget) != "", &nextProjTarget, cur.ProjectTarget)
					nextAllowed = mergePortableAllowedProjects(curAllowed, remoteAllowed)
					nextEnvRefs = mergePortableEnvRefs(curEnvRefs, remoteEnvRefs)
					nextBins = mergePortableBins(curBins, remoteBins)
					zzSet(curSetupCmd != "", &nextSetupCmd, curSetupCmd)
					if cur.AutoApprove != nil {
						nextAutoApprove = cloneBoolPtr(cur.AutoApprove)
					}
					zzSet(curPermMode != "", &nextPermMode, curPermMode)
					zzSet(curTimeoutSec > 0, &nextTimeoutSec, curTimeoutSec)
					zzSet(curBrowserMode != "", &nextBrowserMode, curBrowserMode)
					if cur.CoordinatorCanApprove != nil {
						nextCoordApprove = cloneBoolPtr(cur.CoordinatorCanApprove)
					}
					if curSessionCtx != nil {
						nextSessionCtx = curSessionCtx
					}
				}
				runtimeChanged := curRawHarness != nextRawHarness || cur.Harness != nextHarness || cur.HarnessInherited != nextHarnessInherited || curRawModel != nextRawModel || cur.Model != nextModel || cur.ModelInherited != nextModelInherited || !maps.Equal(curModelOpts, nextModelOpts) || curSubHarness != nextSubHarness || curSubModel != nextSubModel || curDeskTarget != nextDeskTarget
				if runtimeChanged || cur.Name != nextName || cur.Tag != nextTag || cur.Description != nextDesc || cur.Avatar != nextAvatar || cur.Color != nextColor || cur.PrivateSessions != nextPrivate || cur.WorkspaceSandbox != nextWorkspaceSandbox || cur.ProjectTarget != nextProjTarget || !slices.Equal(curAllowed, nextAllowed) || !slices.Equal(curEnvRefs, nextEnvRefs) || !slices.Equal(curBins, nextBins) || curSetupCmd != nextSetupCmd || !boolPtrEqual(cur.AutoApprove, nextAutoApprove) || curPermMode != nextPermMode || curTimeoutSec != nextTimeoutSec || curBrowserMode != nextBrowserMode || !boolPtrEqual(cur.CoordinatorCanApprove, nextCoordApprove) || !sessionContextEqual(curSessionCtx, nextSessionCtx) || !schedulesEqual(cur.Schedules, mergedScheds) {
					if cur.Harness != nextHarness {
						res.NeedsWorkspaceGlue = true
					}
					cur.Name, cur.Tag, cur.Description, cur.Avatar, cur.Color, cur.PrivateSessions, cur.WorkspaceSandbox, cur.DesktopTarget, cur.ProjectTarget = nextName, nextTag, nextDesc, nextAvatar, nextColor, nextPrivate, nextWorkspaceSandbox, nextDeskTarget, nextProjTarget
					cur.Harness, cur.HarnessInherited = nextHarness, nextHarnessInherited
					cur.Model, cur.ModelInherited = nextModel, nextModelInherited
					cur.ModelOptions = CloneModelOptions(nextModelOpts)
					cur.SubagentHarness, cur.SubagentModel = nextSubHarness, nextSubModel
					cur.AllowedProjects = CloneAllowedProjects(nextAllowed)
					cur.EnvRefs = CloneEnvRefs(nextEnvRefs)
					cur.RequiresBins = CloneStringSlice(nextBins)
					cur.SetupCommand = nextSetupCmd
					cur.AutoApprove = cloneBoolPtr(nextAutoApprove)
					cur.PermissionMode = nextPermMode
					if nextTimeoutSec > 0 {
						cur.TimeoutSec, cur.TimeoutInherited = nextTimeoutSec, false
					} else {
						cur.TimeoutSec, cur.TimeoutInherited = DefaultBotTimeoutSec, true
					}
					cur.BrowserMode = nextBrowserMode
					cur.CoordinatorCanApprove = cloneBoolPtr(nextCoordApprove)
					cur.SessionContext = ExportPortableSessionContext(nextSessionCtx)
					cur.Schedules = mergedScheds
					cfg.Bots[idx] = cur
					if resolvedBots == nil {
						resolvedBots = make(map[string]BotConfig)
						appliedRemoteBots = make(map[string]PortableBotConfig)
					}
					resolvedBots[id] = cur
					appliedRemoteBots[id] = pb
					res.Changed = true
					res.Updated = append(res.Updated, id)
				}
				continue
			}
			if !forceRemote && localMeta.Deleted && !isRemoteStrictlyNewer(localMeta.UpdatedAt, pb.UpdatedAt) {
				if skippedBots == nil {
					skippedBots = make(map[string]bool)
				}
				skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
				continue
			}
			scheds, ws := mergeSchedulesWithTombstones(nil, pb.Schedules, pb.DeletedSchedules, localMeta, pb.UpdatedAt, forceRemote), "./workspaces/"+id
			zzSet(cfg.ProjectRoot != "", &ws, filepath.Join(cfg.ProjectRoot, "workspaces", id))
			nbHarness, nbHarnessInherited := defHarness, true
			if pb.Harness != nil {
				if rh := strings.TrimSpace(*pb.Harness); rh != "" && !ContainsEnvRef(rh) {
					nbHarness, nbHarnessInherited = rh, false
				}
			}
			nbModel, nbModelInherited := cfg.DefaultModelFor(nbHarness), true
			if pb.Model != nil {
				if rm := strings.TrimSpace(*pb.Model); rm != "" && !ContainsEnvRef(rm) {
					nbModel, nbModelInherited = rm, false
				}
			}
			var nbModelOpts map[string]string
			if pb.ModelOptions != nil {
				nbModelOpts = SanitizePortableModelOptions(*pb.ModelOptions)
			}
			nbDeskTarget := ""
			if pb.DesktopTarget != nil {
				if normDT, dtErr := NormalizeDesktopTarget(*pb.DesktopTarget); dtErr == nil {
					nbDeskTarget = normDT
				}
			}
			nbTag, _ := NormalizeBotTag(pb.Tag)
			nbTimeout, nbTimeoutInherited := remoteTimeoutSec, remoteTimeoutSec <= 0
			if nbTimeoutInherited {
				nbTimeout = DefaultBotTimeoutSec
			}
			var nbSubHarness, nbSubModel string
			if pb.SubagentHarness != nil {
				if rh := strings.TrimSpace(*pb.SubagentHarness); !ContainsEnvRef(rh) {
					nbSubHarness = rh
				}
			}
			if pb.SubagentModel != nil {
				if rm := strings.TrimSpace(*pb.SubagentModel); ValidateModelID(rm) == nil && !ContainsEnvRef(rm) {
					nbSubModel = rm
				}
			}
			nb := BotConfig{ID: id, Name: name, Tag: nbTag, Description: pb.Description, Avatar: pb.Avatar, Color: pb.Color, Workspace: ws, Harness: nbHarness, HarnessInherited: nbHarnessInherited, Model: nbModel, ModelInherited: nbModelInherited, ModelOptions: nbModelOpts, SubagentHarness: nbSubHarness, SubagentModel: nbSubModel, PrivateSessions: pb.PrivateSessions, WorkspaceSandbox: pb.WorkspaceSandbox, DesktopTarget: nbDeskTarget, ProjectTarget: projTarget, AllowedProjects: CloneAllowedProjects(remoteAllowed), EnvRefs: CloneEnvRefs(remoteEnvRefs), RequiresBins: CloneStringSlice(remoteBins), SetupCommand: remoteSetupCmd, AutoApprove: cloneBoolPtr(remoteAutoApprove), PermissionMode: remotePermMode, TimeoutSec: nbTimeout, TimeoutInherited: nbTimeoutInherited, BrowserMode: remoteBrowserMode, CoordinatorCanApprove: cloneBoolPtr(remoteCoordApprove), SessionContext: ExportPortableSessionContext(remoteSessionCtx), Schedules: scheds}
			byID[id] = len(cfg.Bots)
			cfg.Bots = append(cfg.Bots, nb)
			if resolvedBots == nil {
				resolvedBots = make(map[string]BotConfig)
				appliedRemoteBots = make(map[string]PortableBotConfig)
			}
			resolvedBots[id] = nb
			appliedRemoteBots[id] = pb
			res.Changed = true
			res.NeedsWorkspaceGlue = true
			res.Added = append(res.Added, id)
		}
	}
	if bundle.SessionContext != nil {
		if nextSC, scChanged := applyPortableSessionContext(cfg.SessionContext, bundle.SessionContext, remoteHost, localHost); scChanged {
			cfg.SessionContext, res.Changed = nextSC, true
		}
	}
	nextDefPerm, nextDefPermAt, defPermChanged := applyPortableDefaultPermissionMode(cfg.DefaultPermissionMode, cfg.DefaultPermissionModeUpdatedAt, bundle.DefaultPermissionMode, bundle.DefaultPermissionModeUpdatedAt, remoteHost, localHost)
	if defPermChanged {
		cfg.DefaultPermissionMode, cfg.DefaultPermissionModeUpdatedAt, res.Changed = nextDefPerm, nextDefPermAt, true
	}
	nextDefRunSend, nextDefRunSendAt, defRunSendChanged := applyPortableDefaultRunningSendMode(cfg.DefaultRunningSendMode, cfg.DefaultRunningSendModeUpdatedAt, bundle.DefaultRunningSendMode, bundle.DefaultRunningSendModeUpdatedAt, remoteHost, localHost)
	if defRunSendChanged {
		cfg.DefaultRunningSendMode, cfg.DefaultRunningSendModeUpdatedAt, res.Changed = nextDefRunSend, nextDefRunSendAt, true
	}
	nextCoordApprove, nextCoordApproveAt, coordApproveChanged := applyPortableCoordinatorCanApprove(cfg.CoordinatorCanApprove, cfg.CoordinatorCanApproveUpdatedAt, bundle.CoordinatorCanApprove, bundle.CoordinatorCanApproveUpdatedAt, remoteHost, localHost)
	if coordApproveChanged {
		cfg.CoordinatorCanApprove, cfg.CoordinatorCanApproveUpdatedAt, res.Changed = nextCoordApprove, nextCoordApproveAt, true
	}
	if bundle.Memory != nil {
		if nextMem, memChanged := applyPortableMemory(cfg.Memory, bundle.Memory, remoteHost, localHost); memChanged {
			cfg.Memory, res.Changed = nextMem, true
		}
	}
	if bundle.BackgroundModel != nil {
		if nextBG, bgChanged := applyPortableBackgroundModel(cfg.BackgroundModel, bundle.BackgroundModel, remoteHost, localHost); bgChanged {
			cfg.BackgroundModel, res.Changed = nextBG, true
		}
	}
	if bundle.VoicePolishModel != nil {
		if nextVP, vpChanged := applyPortableBackgroundModel(cfg.VoicePolishModel, bundle.VoicePolishModel, remoteHost, localHost); vpChanged {
			cfg.VoicePolishModel, res.Changed = nextVP, true
		}
	}
	if bundle.VoiceASR != nil {
		if nextASR, asrChanged := applyPortableVoiceASR(cfg.VoiceASR, bundle.VoiceASR, remoteHost, localHost); asrChanged {
			cfg.VoiceASR, res.Changed = nextASR, true
		}
	}
	if bundle.MeshSchedule != nil {
		if nextMesh, meshChanged := applyPortableMeshSchedule(cfg.Mesh, bundle.MeshSchedule, remoteHost, localHost); meshChanged {
			cfg.Mesh, res.Changed = nextMesh, true
		}
	}
	if len(bundle.DeviceTokens) > 0 {
		if nextTokens, tokensChanged := MergePortableDeviceTokens(cfg.HTTP.DeviceTokens, bundle.DeviceTokens); tokensChanged {
			cfg.HTTP.DeviceTokens, res.Changed = nextTokens, true
		}
	}
	if bundle.VaultSecurity != nil {
		if nextVS, vsChanged := applyPortableVaultSecurity(cfg.VaultSecurity, bundle.VaultSecurity, remoteHost, localHost); vsChanged {
			cfg.VaultSecurity, res.Changed = nextVS, true
		}
	}
	if bundle.UIMode != nil {
		if nextUM, umChanged := applyPortableUIMode(cfg.UIMode, bundle.UIMode, remoteHost, localHost); umChanged {
			cfg.UIMode, res.Changed = nextUM, true
		}
	}
	if !bundle.SettingsOnly && (len(bundle.Projects) > 0 || len(bundle.DeletedProjects) > 0) {
		nextProjs, projChanged, collisions := mergePortableProjectsWithOptions(cfg.Projects, bundle.Projects, bundle.DeletedProjects, opts.LocalProjectMeta, opts.SkipProjects)
		if res.ProjectCollisions = collisions; projChanged {
			cfg.Projects, res.Changed = nextProjs, true
		}
	}
	nextPrimary, primaryChanged := applyPortablePrimaryBot(cfg.PrimaryBotID, opts.LocalPrimaryBotUpdatedAt, bundle.PrimaryBotID, bundle.PrimaryBotUpdatedAt, cfg.Bots, remoteHost, localHost)
	if primaryChanged {
		cfg.PrimaryBotID, res.Changed = nextPrimary, true
	}
	nextPinned, nextPinnedAt, pinnedChanged := applyPortablePinnedBots(cfg.PinnedBots, cfg.PinnedBotsUpdatedAt, bundle.PinnedBots, bundle.PinnedBotsUpdatedAt, cfg.Bots, remoteHost, localHost)
	if pinnedChanged {
		cfg.PinnedBots, cfg.PinnedBotsUpdatedAt, res.Changed = nextPinned, nextPinnedAt, true
	}
	if !res.Changed || opts.SkipDiskPersist || strings.TrimSpace(cfg.ConfigPath) == "" {
		return res, nil
	}
	err := UpdateRaw(cfg, func(raw *HubConfig) error {
		if primaryChanged {
			raw.PrimaryBotID = nextPrimary
		}
		if pinnedChanged {
			if len(nextPinned) > 0 {
				raw.PinnedBots = append([]string(nil), nextPinned...)
			} else {
				raw.PinnedBots = nil
			}
			raw.PinnedBotsUpdatedAt = nextPinnedAt
		}
		if bundle.SessionContext != nil {
			if nextSC, scChanged := applyPortableSessionContext(raw.SessionContext, bundle.SessionContext, remoteHost, localHost); scChanged {
				raw.SessionContext = nextSC
			}
		}
		if defPermChanged {
			raw.DefaultPermissionMode, raw.DefaultPermissionModeUpdatedAt = nextDefPerm, nextDefPermAt
		}
		if defHarnessChanged {
			if !ContainsEnvRef(raw.DefaultHarness) {
				raw.DefaultHarness = nextDefHarness
			}
			raw.DefaultHarnessUpdatedAt = nextDefHarnessAt
		}
		if defModelsChanged {
			if !ContainsEnvRef(raw.DefaultModel) {
				raw.DefaultModel = nextDefModel
			}
			if len(nextDefModels) == 0 {
				var keptEnv map[string]string
				for k, v := range raw.DefaultModels {
					if ContainsEnvRef(v) {
						if keptEnv == nil {
							keptEnv = make(map[string]string)
						}
						keptEnv[k] = v
					}
				}
				raw.DefaultModels = keptEnv
			} else {
				merged := make(map[string]string, len(nextDefModels))
				for k, v := range nextDefModels {
					merged[k] = v
				}
				for k, v := range raw.DefaultModels {
					if ContainsEnvRef(v) {
						merged[k] = v
					}
				}
				raw.DefaultModels = merged
			}
			raw.DefaultModelsUpdatedAt = nextDefModelsAt
		}
		if deskWorkerChanged {
			if !ContainsEnvRef(raw.DesktopHarness) {
				raw.DesktopHarness = nextDeskHarness
			}
			if !ContainsEnvRef(raw.DesktopModel) {
				raw.DesktopModel = nextDeskModel
			}
			raw.DesktopWorkerUpdatedAt = nextDeskWorkerAt
		}
		if subWorkerChanged {
			if !ContainsEnvRef(raw.SubagentHarness) {
				raw.SubagentHarness = nextSubHarness
			}
			if !ContainsEnvRef(raw.SubagentModel) {
				raw.SubagentModel = nextSubModel
			}
			raw.SubagentWorkerUpdatedAt = nextSubWorkerAt
		}
		if defRunSendChanged {
			raw.DefaultRunningSendMode, raw.DefaultRunningSendModeUpdatedAt = nextDefRunSend, nextDefRunSendAt
		}
		if coordApproveChanged {
			raw.CoordinatorCanApprove, raw.CoordinatorCanApproveUpdatedAt = cloneBoolPtr(nextCoordApprove), nextCoordApproveAt
		}
		if bundle.Memory != nil {
			if nextMem, _ := applyPortableMemory(raw.Memory, bundle.Memory, remoteHost, localHost); nextMem != nil {
				raw.Memory = nextMem
			}
		}
		if bundle.BackgroundModel != nil {
			if nextBG, _ := applyPortableBackgroundModel(raw.BackgroundModel, bundle.BackgroundModel, remoteHost, localHost); nextBG != nil {
				raw.BackgroundModel = nextBG
			}
		}
		if bundle.VoicePolishModel != nil {
			if nextVP, _ := applyPortableBackgroundModel(raw.VoicePolishModel, bundle.VoicePolishModel, remoteHost, localHost); nextVP != nil {
				raw.VoicePolishModel = nextVP
			}
		}
		if bundle.VoiceASR != nil {
			if nextASR, _ := applyPortableVoiceASR(raw.VoiceASR, bundle.VoiceASR, remoteHost, localHost); nextASR != nil {
				raw.VoiceASR = nextASR
			}
		}
		if bundle.MeshSchedule != nil {
			if nextMesh, meshChanged := applyPortableMeshSchedule(raw.Mesh, bundle.MeshSchedule, remoteHost, localHost); meshChanged {
				raw.Mesh = nextMesh
			}
		}
		if len(bundle.DeviceTokens) > 0 {
			if nextTokens, tokensChanged := MergePortableDeviceTokens(raw.HTTP.DeviceTokens, bundle.DeviceTokens); tokensChanged {
				raw.HTTP.DeviceTokens = nextTokens
			}
		}
		if bundle.VaultSecurity != nil {
			if nextVS, vsChanged := applyPortableVaultSecurity(raw.VaultSecurity, bundle.VaultSecurity, remoteHost, localHost); vsChanged {
				raw.VaultSecurity = nextVS
			}
		}
		if bundle.UIMode != nil {
			if nextUM, umChanged := applyPortableUIMode(raw.UIMode, bundle.UIMode, remoteHost, localHost); umChanged {
				raw.UIMode = nextUM
			}
		}
		if !bundle.SettingsOnly && (len(bundle.Projects) > 0 || len(bundle.DeletedProjects) > 0) {
			if nextProjs, projChanged, _ := mergePortableProjectsWithOptions(raw.Projects, bundle.Projects, bundle.DeletedProjects, opts.LocalProjectMeta, opts.SkipProjects); projChanged {
				raw.Projects = nextProjs
			}
		}
		if !bundle.SettingsOnly && len(bundle.Bots) > 0 {
			rawIdx := make(map[string]int, len(raw.Bots))
			for i, b := range raw.Bots {
				rawIdx[b.ID] = i
			}
			for _, pb := range bundle.Bots {
				id := strings.TrimSpace(pb.ID)
				if id == "" || !isBotIDValid(id) || skippedBots[id] {
					continue
				}
				if deletedBots[id] {
					if idx, ok := rawIdx[id]; ok {
						raw.Bots = append(raw.Bots[:idx], raw.Bots[idx+1:]...)
						delete(rawIdx, id)
						for i, b := range raw.Bots {
							rawIdx[b.ID] = i
						}
					}
					continue
				}
				resolved, wasApplied := resolvedBots[id]
				if !wasApplied {
					continue
				}
				appliedPB, localMeta, forceRemote := appliedRemoteBots[id], opts.LocalBotMeta[id], opts.ForceRemoteBots[id]
				if idx, ok := rawIdx[id]; ok {
					cur := raw.Bots[idx]
					cur.Name, cur.Tag, cur.Description, cur.Avatar, cur.Color, cur.PrivateSessions, cur.WorkspaceSandbox, cur.ProjectTarget = resolved.Name, resolved.Tag, resolved.Description, resolved.Avatar, resolved.Color, resolved.PrivateSessions, resolved.WorkspaceSandbox, resolved.ProjectTarget
					if appliedPB.Harness != nil {
						cur.Harness = portableBotHarness(resolved)
					}
					if appliedPB.Model != nil && !ContainsEnvRef(cur.Model) {
						cur.Model = portableBotModel(resolved)
					}
					if appliedPB.ModelOptions != nil {
						cur.ModelOptions = CloneModelOptions(resolved.ModelOptions)
					}
					if appliedPB.SubagentHarness != nil && !ContainsEnvRef(cur.SubagentHarness) {
						cur.SubagentHarness = strings.TrimSpace(resolved.SubagentHarness)
					}
					if appliedPB.SubagentModel != nil && !ContainsEnvRef(cur.SubagentModel) {
						cur.SubagentModel = strings.TrimSpace(resolved.SubagentModel)
					}
					if appliedPB.DesktopTarget != nil {
						cur.DesktopTarget = resolved.DesktopTarget
					}
					cur.AllowedProjects = CloneAllowedProjects(resolved.AllowedProjects)
					cur.EnvRefs = CloneEnvRefs(resolved.EnvRefs)
					cur.RequiresBins = CloneStringSlice(resolved.RequiresBins)
					cur.SetupCommand = strings.TrimSpace(resolved.SetupCommand)
					cur.AutoApprove = cloneBoolPtr(resolved.AutoApprove)
					cur.PermissionMode = resolved.PermissionMode
					cur.TimeoutSec = portableBotTimeoutSec(resolved)
					cur.BrowserMode = resolved.BrowserMode
					cur.CoordinatorCanApprove = cloneBoolPtr(resolved.CoordinatorCanApprove)
					cur.SessionContext = ExportPortableSessionContext(resolved.SessionContext)
					cur.Schedules = mergeSchedulesWithTombstones(cur.Schedules, appliedPB.Schedules, appliedPB.DeletedSchedules, localMeta, appliedPB.UpdatedAt, forceRemote)
					raw.Bots[idx] = cur
				} else {
					rawIdx[id] = len(raw.Bots)
					raw.Bots = append(raw.Bots, BotConfig{ID: id, Name: resolved.Name, Tag: resolved.Tag, Description: resolved.Description, Avatar: resolved.Avatar, Color: resolved.Color, Workspace: "./workspaces/" + id, Harness: portableBotHarness(resolved), Model: portableBotModel(resolved), ModelOptions: CloneModelOptions(resolved.ModelOptions), SubagentHarness: strings.TrimSpace(resolved.SubagentHarness), SubagentModel: strings.TrimSpace(resolved.SubagentModel), PrivateSessions: resolved.PrivateSessions, WorkspaceSandbox: resolved.WorkspaceSandbox, DesktopTarget: resolved.DesktopTarget, ProjectTarget: resolved.ProjectTarget, AllowedProjects: CloneAllowedProjects(resolved.AllowedProjects), EnvRefs: CloneEnvRefs(resolved.EnvRefs), RequiresBins: CloneStringSlice(resolved.RequiresBins), SetupCommand: strings.TrimSpace(resolved.SetupCommand), AutoApprove: cloneBoolPtr(resolved.AutoApprove), PermissionMode: resolved.PermissionMode, TimeoutSec: portableBotTimeoutSec(resolved), BrowserMode: resolved.BrowserMode, CoordinatorCanApprove: cloneBoolPtr(resolved.CoordinatorCanApprove), SessionContext: ExportPortableSessionContext(resolved.SessionContext), Schedules: mergeSchedulesWithTombstones(nil, appliedPB.Schedules, appliedPB.DeletedSchedules, localMeta, appliedPB.UpdatedAt, forceRemote)})
				}
			}
		}
		return nil
	})
	return res, err
}

// ApplyPortableToRawConfig applies a PortableBundle directly to an on-disk HubConfig
// inside a config.UpdateRaw callback (preserving local env-refs and non-portable fields).
// Used by Hub's asynchronous coalesced config persist flusher when SkipDiskPersist is true.
func ApplyPortableToRawConfig(raw *HubConfig, bundle PortableBundle, opts PortableApplyOptions) error {
	if raw == nil {
		return nil
	}
	opts.SkipDiskPersist = true
	res, err := ApplyPortableWithOptions(raw, bundle, opts)
	if err != nil {
		return err
	}
	if len(res.Added) > 0 || len(res.Updated) > 0 {
		touched := make(map[string]bool, len(res.Added)+len(res.Updated))
		for _, id := range res.Added {
			touched[id] = true
		}
		for _, id := range res.Updated {
			touched[id] = true
		}
		for i := range raw.Bots {
			if !touched[raw.Bots[i].ID] {
				continue
			}
			if raw.Bots[i].HarnessInherited {
				raw.Bots[i].Harness = ""
			}
			if raw.Bots[i].ModelInherited && !ContainsEnvRef(raw.Bots[i].Model) {
				raw.Bots[i].Model = ""
			}
			if raw.Bots[i].TimeoutInherited {
				raw.Bots[i].TimeoutSec = 0
			}
		}
	}
	return nil
}
func mergeSchedulesWithTombstones(local, remote []ScheduleConfig, deletedIDs []string, localMeta PortableBotMeta, remoteBotUpdatedAt string, forceRemote bool) []ScheduleConfig {
	deleted := make(map[string]bool, len(deletedIDs))
	for _, id := range deletedIDs {
		if id = strings.TrimSpace(id); id != "" {
			deleted[id] = true
		}
	}
	localBlocked := make(map[string]bool)
	if !forceRemote {
		for _, id := range localMeta.DeletedSchedules {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			delAt := localMeta.DeletedScheduleAt[id]
			if delAt = cmp.Or(delAt, localMeta.UpdatedAt); !isRemoteStrictlyNewer(delAt, remoteBotUpdatedAt) {
				localBlocked[id] = true
			}
		}
		for id, delAt := range localMeta.DeletedScheduleAt {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			if !isRemoteStrictlyNewer(delAt, remoteBotUpdatedAt) {
				localBlocked[id] = true
			}
		}
	}
	var out []ScheduleConfig
	idxByID := make(map[string]int)
	for _, s := range local {
		id := s.EffectiveID()
		if deleted[id] {
			continue
		}
		idxByID[id], out = len(out), append(out, s)
	}
	for _, s := range remote {
		id := s.EffectiveID()
		if deleted[id] || localBlocked[id] {
			continue
		}
		if idx, exists := idxByID[id]; exists {
			if s.WebhookSecret = out[idx].WebhookSecret; strings.TrimSpace(s.WebhookURL) == "" || ContainsEnvRef(out[idx].WebhookURL) {
				s.WebhookURL = out[idx].WebhookURL
			}
			if ContainsEnvRef(out[idx].Model) {
				s.Model = out[idx].Model
			}
			out[idx] = s
		} else {
			s.WebhookSecret, s.WebhookURL, idxByID[id] = "", "", len(out)
			out = append(out, s)
		}
	}
	return out
}
func sanitizePortableProjectURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || ContainsEnvRef(s) {
		return s
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") {
		return ""
	}
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) {
		return ""
	}
	return project.SanitizeURL(s)
}
func sanitizeSinglePortableProject(p project.ProjectConfig) project.ProjectConfig {
	cp := CloneProjectConfig(p)
	if cp.Relay.URL = sanitizePortableProjectURL(cp.Relay.URL); cp.Relay.EffectiveMode() == project.RelayModeExternal && cp.Relay.URL == "" {
		cp.Relay.Mode = project.RelayModeHubMirror
	}
	if cp.Upstream != nil {
		cp.Upstream.URL = sanitizePortableProjectURL(cp.Upstream.URL)
		zzSet(cp.Upstream.URL == "" && cp.Upstream.CredEnvVar == "", &cp.Upstream, nil)
	}
	return cp
}
func exportPortableProjects(in []project.ProjectConfig) []project.ProjectConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]project.ProjectConfig, 0, len(in))
	for _, p := range in {
		out = append(out, sanitizeSinglePortableProject(p))
	}
	return out
}
func mergePortableProjectsWithOptions(local, remote []project.ProjectConfig, remoteDeleted []PortableDeletedProject, localMeta map[string]PortableProjectMeta, skipProjects map[string]bool) ([]project.ProjectConfig, bool, []ProjectCollision) {
	out := CloneProjects(local)
	idxByID := make(map[string]int, len(out))
	for i, p := range out {
		idxByID[p.ID] = i
	}
	changed := false
	var collisions []ProjectCollision
	for _, rp := range remote {
		cand := CloneProjectConfig(rp)
		if cand.ID = strings.TrimSpace(cand.ID); skipProjects[cand.ID] {
			continue
		}
		if err := ValidateProjectConfig(cand); err != nil {
			continue
		}
		cand.Name = cmp.Or(cand.Name, cand.ID)
		if idx, exists := idxByID[cand.ID]; exists {
			cur := out[idx]
			localRoot := strings.TrimSpace(cur.RootCommit)
			if remoteRoot := strings.TrimSpace(cand.RootCommit); localRoot != "" && remoteRoot != "" && !strings.EqualFold(localRoot, remoteRoot) {
				collisions = append(collisions, ProjectCollision{ProjectID: cand.ID, LocalRootCommit: localRoot, RemoteRootCommit: remoteRoot, Reason: "root_commit_mismatch"})
				continue
			}
			localUpdatedAt := cur.UpdatedAt
			if strings.TrimSpace(localUpdatedAt) == "" && localMeta != nil {
				localUpdatedAt = localMeta[cand.ID].UpdatedAt
			}
			if isLocalNewerThanRemote(localUpdatedAt, cand.UpdatedAt) {
				continue
			}
			if ContainsEnvRef(cur.Relay.URL) {
				cand.Relay.URL = cur.Relay.URL
			}
			if cur.Upstream != nil && ContainsEnvRef(cur.Upstream.URL) {
				if cand.Upstream == nil {
					u := *cur.Upstream
					cand.Upstream = &u
				} else {
					cand.Upstream.URL = cur.Upstream.URL
				}
			}
			cand.CreatedAt = cmp.Or(cand.CreatedAt, cur.CreatedAt)
			cand.RootCommit = cmp.Or(cand.RootCommit, cur.RootCommit)
			if cand.CanonicalOrigin = cmp.Or(cand.CanonicalOrigin, cur.CanonicalOrigin); !projectConfigEqual(cur, cand) {
				out[idx], changed = cand, true
			}
		} else {
			if localMeta != nil {
				if lm, ok := localMeta[cand.ID]; ok && lm.Deleted && !isRemoteStrictlyNewer(lm.UpdatedAt, cand.UpdatedAt) {
					continue
				}
			}
			idxByID[cand.ID], out, changed = len(out), append(out, cand), true
		}
	}
	for _, dp := range remoteDeleted {
		pid := strings.TrimSpace(dp.ID)
		if pid == "" || skipProjects[pid] {
			continue
		}
		idx, exists := idxByID[pid]
		if !exists {
			continue
		}
		localUpdatedAt := out[idx].UpdatedAt
		if strings.TrimSpace(localUpdatedAt) == "" && localMeta != nil {
			localUpdatedAt = localMeta[pid].UpdatedAt
		}
		if isLocalNewerThanRemote(localUpdatedAt, dp.DeletedAt) {
			continue
		}
		out = append(out[:idx], out[idx+1:]...)
		delete(idxByID, pid)
		for i, p := range out {
			idxByID[p.ID] = i
		}
		changed = true
	}
	if !changed {
		return local, false, collisions
	}
	return out, true, collisions
}
