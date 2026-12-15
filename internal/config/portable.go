package config

import (
	"bot-hub/internal/project"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
)

type PortableBotConfig struct {
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	Tag              string           `json:"tag,omitempty"`
	Description      string           `json:"description,omitempty"`
	Avatar           string           `json:"avatar,omitempty"`
	Color            string           `json:"color,omitempty"`
	PrivateSessions  bool             `json:"privateSessions,omitempty"`
	WorkspaceSandbox bool             `json:"workspaceSandbox,omitempty"`
	ProjectTarget    string           `json:"projectTarget,omitempty"`
	AllowedProjects  []string         `json:"allowedProjects,omitempty"`
	EnvRefs          []string         `json:"envRefs,omitempty"`
	RequiresBins     []string         `json:"requiresBins,omitempty"`
	SetupCommand     string           `json:"setupCommand,omitempty"`
	Schedules        []ScheduleConfig `json:"schedules,omitempty"`
	Deleted          bool             `json:"deleted,omitempty"`
	DeletedSchedules []string         `json:"deletedSchedules,omitempty"`
	UpdatedAt        string           `json:"updatedAt,omitempty"`
	UpdatedBy        string           `json:"updatedBy,omitempty"`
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
	SkipBots, ForceRemoteBots, MergeBots, SkipProjects map[string]bool
}
type PortableApplyResult struct {
	Changed           bool               `json:"changed"`
	Added             []string           `json:"added,omitempty"`
	Updated           []string           `json:"updated,omitempty"`
	Deleted           []string           `json:"deleted,omitempty"`
	SkippedBots       []string           `json:"skippedBots,omitempty"`
	ProjectCollisions []ProjectCollision `json:"projectCollisions,omitempty"`
}
type PortableMemoryConfig struct {
	Enabled                 *bool              `json:"enabled,omitempty"`
	Coexistence             string             `json:"coexistence,omitempty"`
	SnapshotMaxChars        int                `json:"snapshotMaxChars,omitempty"`
	DisableClaudeAutoMemory *bool              `json:"disableClaudeAutoMemory,omitempty"`
	Dream                   *MemoryDreamConfig `json:"dream,omitempty"`
	Embedding               *MemoryEmbedConfig `json:"embedding,omitempty"`
}
type PortableMeshSchedule struct {
	DeviceOrder     []string `json:"deviceOrder,omitempty"`
	OnDemandDevices []string `json:"onDemandDevices,omitempty"`
	UpdatedAt       string   `json:"updatedAt,omitempty"`
}
type PortableBundle struct {
	Version             int                      `json:"version"`
	UpdatedAt           string                   `json:"updatedAt"`
	SourceHost          string                   `json:"sourceHost,omitempty"`
	PrimaryBotID        string                   `json:"primaryBotId,omitempty"`
	PrimaryBotUpdatedAt string                   `json:"primaryBotUpdatedAt,omitempty"`
	PinnedBots          []string                 `json:"pinnedBots,omitempty"`
	PinnedBotsUpdatedAt string                   `json:"pinnedBotsUpdatedAt,omitempty"`
	Memory              *PortableMemoryConfig    `json:"memory,omitempty"`
	BackgroundModel     *BackgroundModelConfig   `json:"backgroundModel,omitempty"`
	MeshSchedule        *PortableMeshSchedule    `json:"meshSchedule,omitempty"`
	Projects            []project.ProjectConfig  `json:"projects,omitempty"`
	DeletedProjects     []PortableDeletedProject `json:"deletedProjects,omitempty"`
	Bots                []PortableBotConfig      `json:"bots"`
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
func SanitizePortableAllowedProjects(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || project.ValidateProjectID(id) != nil {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id], out = struct{}{}, append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func mergePortableAllowedProjects(local, remote []string) []string {
	if len(local) == 0 && len(remote) == 0 {
		return nil
	}
	combined := make([]string, 0, len(local)+len(remote))
	combined = append(combined, local...)
	combined = append(combined, remote...)
	return SanitizePortableAllowedProjects(combined)
}
func SanitizePortableEnvRefs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		ref := strings.TrimSpace(raw)
		if ref == "" || !IsValidVaultEnvRef(ref) {
			continue
		}
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref], out = struct{}{}, append(out, ref)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func mergePortableEnvRefs(local, remote []string) []string {
	if len(local) == 0 && len(remote) == 0 {
		return nil
	}
	combined := make([]string, 0, len(local)+len(remote))
	combined = append(combined, local...)
	combined = append(combined, remote...)
	return SanitizePortableEnvRefs(combined)
}
func SanitizePortableBins(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out, err := NormalizeBinList(in)
	if err == nil {
		return out
	}
	seen, clean := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		b := strings.TrimSpace(raw)
		if !IsValidBinName(b) {
			continue
		}
		if _, dup := seen[b]; dup {
			continue
		}
		seen[b], clean = struct{}{}, append(clean, b)
		if len(clean) >= 32 {
			break
		}
	}
	if len(clean) == 0 {
		return nil
	}
	return clean
}
func mergePortableBins(local, remote []string) []string {
	if len(local) == 0 && len(remote) == 0 {
		return nil
	}
	combined := make([]string, 0, len(local)+len(remote))
	combined = append(combined, local...)
	combined = append(combined, remote...)
	return SanitizePortableBins(combined)
}
func PortableScheduleDigest(sc ScheduleConfig) string {
	sc.WebhookSecret, sc.WebhookURL = "", ""
	raw, _ := json.Marshal(sc)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}
func PortableBotDigest(b BotConfig) string {
	snap := PortableBotConfig{ID: strings.TrimSpace(b.ID), Name: strings.TrimSpace(b.Name), Tag: strings.TrimSpace(b.Tag), Description: b.Description, Avatar: b.Avatar, Color: b.Color, PrivateSessions: b.PrivateSessions, WorkspaceSandbox: b.WorkspaceSandbox, AllowedProjects: SanitizePortableAllowedProjects(b.AllowedProjects), EnvRefs: SanitizePortableEnvRefs(b.EnvRefs), RequiresBins: SanitizePortableBins(b.RequiresBins), SetupCommand: strings.TrimSpace(b.SetupCommand), Schedules: SanitizePortableSchedules(b.Schedules)}
	raw, _ := json.Marshal(snap)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}
func PortableProjectDigest(p project.ProjectConfig) string {
	sanitized := exportPortableProjects([]project.ProjectConfig{p})
	if len(sanitized) == 0 {
		return ""
	}
	cp := sanitized[0]
	cp.CreatedAt, cp.UpdatedAt = "", ""
	raw, _ := json.Marshal(cp)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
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
	lt, lok := parsePortableTime(localUpdatedAt)
	rt, rok := parsePortableTime(remoteUpdatedAt)
	return lok && rok && lt.After(rt)
}
func isRemoteStrictlyNewer(localUpdatedAt, remoteUpdatedAt string) bool {
	lt, lok := parsePortableTime(localUpdatedAt)
	rt, rok := parsePortableTime(remoteUpdatedAt)
	return lok && rok && rt.After(lt)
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
		return PortableBundle{Version: 1, UpdatedAt: nowStr, SourceHost: host, Bots: []PortableBotConfig{}}
	}
	out, activeBots := PortableBundle{Version: 1, UpdatedAt: nowStr, SourceHost: host, PrimaryBotID: strings.TrimSpace(cfg.PrimaryBotID), PrimaryBotUpdatedAt: strings.TrimSpace(opts.PrimaryBotUpdatedAt), PinnedBots: SanitizePinnedBots(cfg.PinnedBots), PinnedBotsUpdatedAt: strings.TrimSpace(cfg.PinnedBotsUpdatedAt), Memory: exportPortableMemory(cfg.Memory), BackgroundModel: exportPortableBackgroundModel(cfg.BackgroundModel), MeshSchedule: exportPortableMeshSchedule(cfg.Mesh), Projects: exportPortableProjects(cfg.Projects), Bots: make([]PortableBotConfig, 0, len(cfg.Bots))}, make(map[string]bool, len(cfg.Bots))
	for _, b := range cfg.Bots {
		activeBots[b.ID] = true
		scheds := SanitizePortableSchedules(b.Schedules)
		activeScheds := make(map[string]bool, len(scheds))
		for _, sc := range scheds {
			activeScheds[sc.EffectiveID()] = true
		}
		meta := opts.BotMeta[b.ID]
		updatedAt, updatedBy, delSchedSet := cmp.Or(strings.TrimSpace(meta.UpdatedAt), nowStr), cmp.Or(strings.TrimSpace(meta.UpdatedBy), host), make(map[string]bool)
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
		var delScheds []string
		if len(delSchedSet) > 0 {
			delScheds = make([]string, 0, len(delSchedSet))
			for sid := range delSchedSet {
				delScheds = append(delScheds, sid)
			}
			sort.Strings(delScheds)
		}
		out.Bots = append(out.Bots, PortableBotConfig{ID: b.ID, Name: b.Name, Tag: b.Tag, Description: b.Description, Avatar: b.Avatar, Color: b.Color, PrivateSessions: b.PrivateSessions, WorkspaceSandbox: b.WorkspaceSandbox, ProjectTarget: b.ProjectTarget, AllowedProjects: SanitizePortableAllowedProjects(b.AllowedProjects), EnvRefs: SanitizePortableEnvRefs(b.EnvRefs), RequiresBins: SanitizePortableBins(b.RequiresBins), SetupCommand: strings.TrimSpace(b.SetupCommand), Schedules: scheds, DeletedSchedules: delScheds, UpdatedAt: updatedAt, UpdatedBy: updatedBy})
	}
	if len(opts.BotMeta) > 0 {
		tombstoneIDs := make([]string, 0, len(opts.BotMeta))
		for id, meta := range opts.BotMeta {
			if id = strings.TrimSpace(id); id == "" || activeBots[id] || !meta.Deleted || !botIDRe.MatchString(id) {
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
	return out
}
func sanitizeScheduleDeviceIDs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen, out := make(map[string]bool, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if seen[key] {
			continue
		}
		seen[key], out = true, append(out, id)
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
	seen, out := make(map[string]bool, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id], out = true, append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func FilterPinnedBots(in []string, activeBots []BotConfig) []string {
	sanitized := SanitizePinnedBots(in)
	if len(sanitized) == 0 {
		return nil
	}
	active := make(map[string]bool, len(activeBots))
	for _, b := range activeBots {
		if id := strings.TrimSpace(b.ID); id != "" {
			active[id] = true
		}
	}
	out := make([]string, 0, len(sanitized))
	for _, id := range sanitized {
		if active[id] {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func applyPortablePinnedBots(localIDs []string, localUpdatedAt string, remoteIDs []string, remoteUpdatedAt string, activeBots []BotConfig) ([]string, string, bool) {
	curIDs, inIDs, curAt, remAt := FilterPinnedBots(localIDs, activeBots), FilterPinnedBots(remoteIDs, activeBots), strings.TrimSpace(localUpdatedAt), strings.TrimSpace(remoteUpdatedAt)
	prunedLocal := !stringSlicesEqual(localIDs, curIDs)
	if remAt == "" && len(inIDs) == 0 {
		if prunedLocal {
			return curIDs, curAt, true
		}
		return localIDs, curAt, false
	}
	if curAt != "" {
		if !isRemoteStrictlyNewer(curAt, remAt) {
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
func applyPortablePrimaryBot(localID, localUpdatedAt, remoteID, remoteUpdatedAt string, activeBots []BotConfig) (string, bool) {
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
		if !isRemoteStrictlyNewer(locAt, remAt) {
			return loc, false
		}
	} else if loc != "" && remAt == "" {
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
func applyPortableMeshSchedule(dst *MeshConfig, src *PortableMeshSchedule) (*MeshConfig, bool) {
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
		if !isRemoteStrictlyNewer(curUpdated, inUpdated) {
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
	pm := &PortableMemoryConfig{Coexistence: m.EffectiveCoexistence(), SnapshotMaxChars: m.SnapshotMaxChars}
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
	return &BackgroundModelConfig{Provider: b.EffectiveProvider(), Harness: strings.TrimSpace(b.Harness), Model: strings.TrimSpace(b.Model), BaseURL: strings.TrimSpace(b.BaseURL)}
}
func applyPortableBackgroundModel(dst, src *BackgroundModelConfig) (*BackgroundModelConfig, bool) {
	if src == nil {
		return dst, false
	}
	var existingKey, existingBase, existingModel string
	if dst != nil {
		existingKey, existingBase, existingModel = dst.APIKey, dst.BaseURL, dst.Model
	}
	next := &BackgroundModelConfig{Provider: src.EffectiveProvider(), Harness: strings.TrimSpace(src.Harness), Model: strings.TrimSpace(src.Model), BaseURL: strings.TrimSpace(src.BaseURL), APIKey: existingKey}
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
func applyPortableMemory(dst *MemoryConfig, src *PortableMemoryConfig) (*MemoryConfig, bool) {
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
	if reflect.DeepEqual(dst, next) {
		return dst, false
	}
	return next, true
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
	byID := make(map[string]int, len(cfg.Bots))
	for i, b := range cfg.Bots {
		byID[b.ID] = i
	}
	defHarness, skippedBots, deletedBots, resolvedBots, appliedRemoteBots := cmp.Or(strings.TrimSpace(cfg.DefaultHarness), "opencode"), make(map[string]bool), make(map[string]bool), make(map[string]BotConfig), make(map[string]PortableBotConfig)
	for _, pb := range bundle.Bots {
		id := strings.TrimSpace(pb.ID)
		if id == "" || !botIDRe.MatchString(id) {
			continue
		}
		if opts.SkipBots[id] {
			skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
			continue
		}
		localMeta, forceRemote, mergeMode := opts.LocalBotMeta[id], opts.ForceRemoteBots[id], opts.MergeBots[id]
		if pb.Deleted {
			if idx, exists := byID[id]; exists {
				if !forceRemote && isLocalNewerThanRemote(localMeta.UpdatedAt, pb.UpdatedAt) {
					skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
					continue
				}
				cfg.Bots = append(cfg.Bots[:idx], cfg.Bots[idx+1:]...)
				delete(byID, id)
				for i, b := range cfg.Bots {
					byID[b.ID] = i
				}
				deletedBots[id] = true
				res.Changed = true
				res.Deleted = append(res.Deleted, id)
				res.Updated = append(res.Updated, id)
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
		if idx, exists := byID[id]; exists {
			if !forceRemote && !mergeMode && isLocalNewerThanRemote(localMeta.UpdatedAt, pb.UpdatedAt) {
				skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
				continue
			}
			cur := cfg.Bots[idx]
			mergedScheds, curAllowed, curEnvRefs, curBins, curSetupCmd, nextName := mergeSchedulesWithTombstones(cur.Schedules, pb.Schedules, pb.DeletedSchedules, localMeta, pb.UpdatedAt, forceRemote), SanitizePortableAllowedProjects(cur.AllowedProjects), SanitizePortableEnvRefs(cur.EnvRefs), SanitizePortableBins(cur.RequiresBins), strings.TrimSpace(cur.SetupCommand), name
			nextTag, _ := NormalizeBotTag(pb.Tag)
			nextDesc, nextAvatar, nextColor, nextPrivate, nextWorkspaceSandbox, nextProjTarget, nextAllowed, nextEnvRefs, nextBins, nextSetupCmd := pb.Description, pb.Avatar, pb.Color, pb.PrivateSessions, pb.WorkspaceSandbox, projTarget, remoteAllowed, remoteEnvRefs, remoteBins, remoteSetupCmd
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
			}
			if cur.Name != nextName || cur.Tag != nextTag || cur.Description != nextDesc || cur.Avatar != nextAvatar || cur.Color != nextColor || cur.PrivateSessions != nextPrivate || cur.WorkspaceSandbox != nextWorkspaceSandbox || cur.ProjectTarget != nextProjTarget || !slices.Equal(curAllowed, nextAllowed) || !slices.Equal(curEnvRefs, nextEnvRefs) || !slices.Equal(curBins, nextBins) || curSetupCmd != nextSetupCmd || !reflect.DeepEqual(cur.Schedules, mergedScheds) {
				cur.Name, cur.Tag, cur.Description, cur.Avatar, cur.Color, cur.PrivateSessions, cur.WorkspaceSandbox, cur.ProjectTarget = nextName, nextTag, nextDesc, nextAvatar, nextColor, nextPrivate, nextWorkspaceSandbox, nextProjTarget
				cur.AllowedProjects = CloneAllowedProjects(nextAllowed)
				cur.EnvRefs = CloneEnvRefs(nextEnvRefs)
				cur.RequiresBins = CloneStringSlice(nextBins)
				cur.SetupCommand = nextSetupCmd
				cur.Schedules = mergedScheds
				cfg.Bots[idx] = cur
				resolvedBots[id] = cur
				appliedRemoteBots[id] = pb
				res.Changed = true
				res.Updated = append(res.Updated, id)
			}
			continue
		}
		if !forceRemote && localMeta.Deleted && !isRemoteStrictlyNewer(localMeta.UpdatedAt, pb.UpdatedAt) {
			skippedBots[id], res.SkippedBots = true, append(res.SkippedBots, id)
			continue
		}
		scheds, ws := mergeSchedulesWithTombstones(nil, pb.Schedules, pb.DeletedSchedules, localMeta, pb.UpdatedAt, forceRemote), "./workspaces/"+id
		zzSet(cfg.ProjectRoot != "", &ws, filepath.Join(cfg.ProjectRoot, "workspaces", id))
		defModel := cfg.DefaultModelFor(defHarness)
		nbTag, _ := NormalizeBotTag(pb.Tag)
		nb := BotConfig{ID: id, Name: name, Tag: nbTag, Description: pb.Description, Avatar: pb.Avatar, Color: pb.Color, Workspace: ws, Harness: defHarness, HarnessInherited: true, Model: defModel, ModelInherited: true, PrivateSessions: pb.PrivateSessions, WorkspaceSandbox: pb.WorkspaceSandbox, ProjectTarget: projTarget, AllowedProjects: CloneAllowedProjects(remoteAllowed), EnvRefs: CloneEnvRefs(remoteEnvRefs), RequiresBins: CloneStringSlice(remoteBins), SetupCommand: remoteSetupCmd, Schedules: scheds}
		byID[id] = len(cfg.Bots)
		cfg.Bots = append(cfg.Bots, nb)
		resolvedBots[id] = nb
		appliedRemoteBots[id] = pb
		res.Changed = true
		res.Added = append(res.Added, id)
	}
	if bundle.Memory != nil {
		if nextMem, memChanged := applyPortableMemory(cfg.Memory, bundle.Memory); memChanged {
			cfg.Memory, res.Changed = nextMem, true
		}
	}
	if bundle.BackgroundModel != nil {
		if nextBG, bgChanged := applyPortableBackgroundModel(cfg.BackgroundModel, bundle.BackgroundModel); bgChanged {
			cfg.BackgroundModel, res.Changed = nextBG, true
		}
	}
	if bundle.MeshSchedule != nil {
		if nextMesh, meshChanged := applyPortableMeshSchedule(cfg.Mesh, bundle.MeshSchedule); meshChanged {
			cfg.Mesh, res.Changed = nextMesh, true
		}
	}
	if len(bundle.Projects) > 0 || len(bundle.DeletedProjects) > 0 {
		nextProjs, projChanged, collisions := mergePortableProjectsWithOptions(cfg.Projects, bundle.Projects, bundle.DeletedProjects, opts.LocalProjectMeta, opts.SkipProjects)
		if res.ProjectCollisions = collisions; projChanged {
			cfg.Projects, res.Changed = nextProjs, true
		}
	}
	nextPrimary, primaryChanged := applyPortablePrimaryBot(cfg.PrimaryBotID, opts.LocalPrimaryBotUpdatedAt, bundle.PrimaryBotID, bundle.PrimaryBotUpdatedAt, cfg.Bots)
	if primaryChanged {
		cfg.PrimaryBotID, res.Changed = nextPrimary, true
	}
	nextPinned, nextPinnedAt, pinnedChanged := applyPortablePinnedBots(cfg.PinnedBots, cfg.PinnedBotsUpdatedAt, bundle.PinnedBots, bundle.PinnedBotsUpdatedAt, cfg.Bots)
	if pinnedChanged {
		cfg.PinnedBots, cfg.PinnedBotsUpdatedAt, res.Changed = nextPinned, nextPinnedAt, true
	}
	if !res.Changed || strings.TrimSpace(cfg.ConfigPath) == "" {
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
		if bundle.Memory != nil {
			if nextMem, _ := applyPortableMemory(raw.Memory, bundle.Memory); nextMem != nil {
				raw.Memory = nextMem
			}
		}
		if bundle.BackgroundModel != nil {
			if nextBG, _ := applyPortableBackgroundModel(raw.BackgroundModel, bundle.BackgroundModel); nextBG != nil {
				raw.BackgroundModel = nextBG
			}
		}
		if bundle.MeshSchedule != nil {
			if nextMesh, meshChanged := applyPortableMeshSchedule(raw.Mesh, bundle.MeshSchedule); meshChanged {
				raw.Mesh = nextMesh
			}
		}
		if len(bundle.Projects) > 0 || len(bundle.DeletedProjects) > 0 {
			if nextProjs, projChanged, _ := mergePortableProjectsWithOptions(raw.Projects, bundle.Projects, bundle.DeletedProjects, opts.LocalProjectMeta, opts.SkipProjects); projChanged {
				raw.Projects = nextProjs
			}
		}
		rawIdx := make(map[string]int, len(raw.Bots))
		for i, b := range raw.Bots {
			rawIdx[b.ID] = i
		}
		for _, pb := range bundle.Bots {
			id := strings.TrimSpace(pb.ID)
			if id == "" || !botIDRe.MatchString(id) || skippedBots[id] {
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
				cur.AllowedProjects = CloneAllowedProjects(resolved.AllowedProjects)
				cur.EnvRefs = CloneEnvRefs(resolved.EnvRefs)
				cur.RequiresBins = CloneStringSlice(resolved.RequiresBins)
				cur.SetupCommand = strings.TrimSpace(resolved.SetupCommand)
				cur.Schedules = mergeSchedulesWithTombstones(cur.Schedules, appliedPB.Schedules, appliedPB.DeletedSchedules, localMeta, appliedPB.UpdatedAt, forceRemote)
				raw.Bots[idx] = cur
			} else {
				rawIdx[id] = len(raw.Bots)
				raw.Bots = append(raw.Bots, BotConfig{ID: id, Name: resolved.Name, Tag: resolved.Tag, Description: resolved.Description, Avatar: resolved.Avatar, Color: resolved.Color, Workspace: "./workspaces/" + id, PrivateSessions: resolved.PrivateSessions, WorkspaceSandbox: resolved.WorkspaceSandbox, ProjectTarget: resolved.ProjectTarget, AllowedProjects: CloneAllowedProjects(resolved.AllowedProjects), EnvRefs: CloneEnvRefs(resolved.EnvRefs), RequiresBins: CloneStringSlice(resolved.RequiresBins), SetupCommand: strings.TrimSpace(resolved.SetupCommand), Schedules: mergeSchedulesWithTombstones(nil, appliedPB.Schedules, appliedPB.DeletedSchedules, localMeta, appliedPB.UpdatedAt, forceRemote)})
			}
		}
		return nil
	})
	return res, err
}
func mergeSchedules(local, remote []ScheduleConfig, deletedIDs []string) []ScheduleConfig {
	return mergeSchedulesWithTombstones(local, remote, deletedIDs, PortableBotMeta{}, "", false)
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
func exportPortableProjects(in []project.ProjectConfig) []project.ProjectConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]project.ProjectConfig, 0, len(in))
	for _, p := range in {
		cp := CloneProjectConfig(p)
		if cp.Relay.URL = sanitizePortableProjectURL(cp.Relay.URL); cp.Relay.EffectiveMode() == project.RelayModeExternal && cp.Relay.URL == "" {
			cp.Relay.Mode = project.RelayModeHubMirror
		}
		if cp.Upstream != nil {
			cp.Upstream.URL = sanitizePortableProjectURL(cp.Upstream.URL)
			zzSet(cp.Upstream.URL == "" && cp.Upstream.CredEnvVar == "", &cp.Upstream, nil)
		}
		out = append(out, cp)
	}
	return out
}
func mergePortableProjects(local, remote []project.ProjectConfig) ([]project.ProjectConfig, bool) {
	out, changed, _ := mergePortableProjectsWithOptions(local, remote, nil, nil, nil)
	return out, changed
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
			if cand.CanonicalOrigin = cmp.Or(cand.CanonicalOrigin, cur.CanonicalOrigin); !reflect.DeepEqual(cur, cand) {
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
