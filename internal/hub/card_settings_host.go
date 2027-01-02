package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

const remoteHostSettingsSlowFetchThreshold = time.Second

// CardSettingsHostCacheStats captures lock-free cache metrics for remote host settings snapshots.
type CardSettingsHostCacheStats struct {
	CacheHits            int64
	CacheMisses          int64
	FetchErrors          int64
	TotalFetchDurationNs int64
	LastFetchDurationNs  int64
}

var (
	cardSettingsHostCacheHits   atomic.Int64
	cardSettingsHostCacheMisses atomic.Int64
	cardSettingsHostFetchErrors atomic.Int64
	cardSettingsHostFetchDurNs  atomic.Int64
	cardSettingsHostLastDurNs   atomic.Int64
)

func GetCardSettingsHostCacheStats() CardSettingsHostCacheStats {
	return CardSettingsHostCacheStats{
		CacheHits:            cardSettingsHostCacheHits.Load(),
		CacheMisses:          cardSettingsHostCacheMisses.Load(),
		FetchErrors:          cardSettingsHostFetchErrors.Load(),
		TotalFetchDurationNs: cardSettingsHostFetchDurNs.Load(),
		LastFetchDurationNs:  cardSettingsHostLastDurNs.Load(),
	}
}

func ResetCardSettingsHostCacheStats() {
	cardSettingsHostCacheHits.Store(0)
	cardSettingsHostCacheMisses.Store(0)
	cardSettingsHostFetchErrors.Store(0)
	cardSettingsHostFetchDurNs.Store(0)
	cardSettingsHostLastDurNs.Store(0)
}

type RemoteHostSettingsSnapshot struct {
	HostID                  string
	Name                    string
	Node                    NodeSettingsSnapshot
	Desktop                 DesktopSharingSettings
	IntranetAllowPeerAccess bool
	LocalAsr                RedactedHostLocalASRConfig
	LocalEmbed              RedactedHostLocalEmbedConfig
	Update                  *update.Status
}

type RemoteHostSettingsPatch struct {
	NodeName          *string
	PriorityTier      *string
	PriorityWeight    *int
	Permissions       *[]string
	MaxPermissionMode *string
	AllowPeerView     *bool
	AllowPeerControl  *bool
	AllowPeerIntranet *bool
	LocalAsr          *HostLocalASRConfigPatch
	LocalEmbed        *HostLocalEmbedConfigPatch
	Update            *update.ConfigPatch
}

func (p RemoteHostSettingsPatch) HasHostSettingsFields() bool {
	return p.NodeName != nil || p.PriorityTier != nil || p.PriorityWeight != nil ||
		p.Permissions != nil || p.MaxPermissionMode != nil ||
		p.AllowPeerView != nil || p.AllowPeerControl != nil || p.AllowPeerIntranet != nil ||
		p.LocalAsr != nil || p.LocalEmbed != nil
}

func (h *Hub) SetLocalUpdateStatusHook(fn func() *update.Status) {
	if h == nil {
		return
	}
	h.cardHooksMu.Lock()
	h.localUpdateStatusHook = fn
	h.cardHooksMu.Unlock()
}

func (h *Hub) SetRemoteUpdateConfigHook(fn func(ctx context.Context, hostID string, patch update.ConfigPatch) error) {
	if h == nil {
		return
	}
	h.cardHooksMu.Lock()
	h.remoteUpdateConfigHook = fn
	h.cardHooksMu.Unlock()
}

func (h *Hub) SetRemoteHostSettingsHooks(
	readFn func(ctx context.Context, hostID string) (*RemoteHostSettingsSnapshot, error),
	applyFn func(ctx context.Context, hostID string, patch RemoteHostSettingsPatch) error,
) {
	if h == nil {
		return
	}
	h.cardHooksMu.Lock()
	h.remoteHostSettingsReadHook = readFn
	h.remoteHostSettingsApplyHook = applyFn
	h.cardHooksMu.Unlock()
}

func (h *Hub) localUpdateStatus() *update.Status {
	if h == nil {
		return nil
	}
	h.cardHooksMu.RLock()
	fn := h.localUpdateStatusHook
	h.cardHooksMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func (h *Hub) readRemoteHostSettings(ctx context.Context, hostID string) (*RemoteHostSettingsSnapshot, error) {
	if h == nil {
		return nil, fmt.Errorf("hub unavailable")
	}
	h.cardHooksMu.RLock()
	fn := h.remoteHostSettingsReadHook
	h.cardHooksMu.RUnlock()
	if fn == nil {
		return nil, fmt.Errorf("remote host settings read unavailable")
	}
	return fn(ctx, hostID)
}

func (h *Hub) applyRemoteHostSettings(ctx context.Context, hostID string, patch RemoteHostSettingsPatch) error {
	if h == nil {
		return fmt.Errorf("hub unavailable")
	}
	h.cardHooksMu.RLock()
	applyFn := h.remoteHostSettingsApplyHook
	updFn := h.remoteUpdateConfigHook
	prioFn := h.remoteNodePriorityHook
	h.cardHooksMu.RUnlock()

	if patch.HasHostSettingsFields() {
		if applyFn != nil {
			if err := applyFn(ctx, hostID, patch); err != nil {
				return err
			}
		} else if prioFn != nil && patch.NodeName == nil && patch.Permissions == nil && patch.MaxPermissionMode == nil &&
			patch.AllowPeerView == nil && patch.AllowPeerControl == nil && patch.AllowPeerIntranet == nil &&
			patch.LocalAsr == nil && patch.LocalEmbed == nil && (patch.PriorityTier != nil || patch.PriorityWeight != nil) {
			if err := prioFn(hostID, patch.PriorityTier, patch.PriorityWeight); err != nil {
				return err
			}
		} else {
			return fmt.Errorf("remote host settings unavailable for host %q", hostID)
		}
	}
	if patch.Update != nil {
		if updFn == nil {
			return fmt.Errorf("remote host update settings unavailable for host %q", hostID)
		}
		if err := updFn(ctx, hostID, *patch.Update); err != nil {
			return err
		}
	}
	return nil
}

// resolveCardTargetHost resolves a host/node identifier or display name (such as
// "", "local", "mac-mini", or "Mac mini") into canonical host ID, human-readable
// display name, and whether it targets the local Hub host.
func (h *Hub) resolveCardTargetHost(raw string) (canonicalID, displayName string, isLocal bool) {
	want := strings.TrimSpace(raw)
	if h == nil {
		if want == "" || strings.EqualFold(want, "local") {
			return "", "local", true
		}
		return want, want, false
	}
	nodeSnap := h.NodeSettings()
	selfID := cmp.Or(strings.TrimSpace(nodeSnap.ID), strings.TrimSpace(h.HostID()))
	selfName := cmp.Or(strings.TrimSpace(nodeSnap.Name), selfID, "local")
	if want == "" || strings.EqualFold(want, "local") ||
		(selfID != "" && strings.EqualFold(want, selfID)) ||
		(selfName != "" && strings.EqualFold(want, selfName)) {
		return selfID, selfName, true
	}
	// Strip optional "host:" prefix from desktop target IDs.
	normWant := strings.TrimPrefix(strings.TrimSpace(want), "host:")
	if selfID != "" && strings.EqualFold(normWant, selfID) {
		return selfID, selfName, true
	}
	// Search Mesh peers & execplane capabilities by ID or display name.
	peers := h.buildExecPlanePeers(context.Background(), "")
	for _, p := range peers {
		if p.IsLocal {
			continue
		}
		pid := strings.TrimSpace(p.PeerID)
		pname := strings.TrimSpace(p.DisplayName())
		if strings.EqualFold(pid, normWant) || (pname != "" && strings.EqualFold(pname, normWant)) {
			return pid, cmp.Or(pname, pid), false
		}
	}
	// Search configured Sync peers.
	h.lanesMu.RLock()
	var syncPeers []config.SyncPeerConfig
	if h.cfg != nil && h.cfg.Sync != nil {
		syncPeers = append([]config.SyncPeerConfig(nil), h.cfg.Sync.Peers...)
	}
	h.lanesMu.RUnlock()
	for _, sp := range syncPeers {
		pid := strings.TrimSpace(sp.ID)
		lbl := strings.TrimSpace(sp.Label)
		if (pid != "" && strings.EqualFold(pid, normWant)) || (lbl != "" && strings.EqualFold(lbl, normWant)) {
			return cmp.Or(pid, normWant), cmp.Or(lbl, pid, normWant), false
		}
	}
	// Search connected thin nodes.
	if h.nodes != nil {
		for _, n := range h.nodes.List() {
			nid := strings.TrimSpace(n.ID)
			nname := strings.TrimSpace(n.Name)
			if strings.EqualFold(nid, normWant) || (nname != "" && strings.EqualFold(nname, normWant)) {
				return nid, cmp.Or(nname, nid), false
			}
		}
	}
	return normWant, normWant, false
}

func (h *Hub) isLocalCardHostTarget(target string) bool {
	t := strings.TrimSpace(target)
	if t == "" || strings.EqualFold(t, "local") {
		return true
	}
	_, _, isLocal := h.resolveCardTargetHost(t)
	return isLocal
}

func (h *Hub) fetchRemoteHostSnapshotCached(hostID string, cache map[string]*RemoteHostSettingsSnapshot) *RemoteHostSettingsSnapshot {
	key := strings.ToLower(strings.TrimSpace(hostID))
	if key == "" {
		return nil
	}
	if snap, ok := cache[key]; ok {
		cardSettingsHostCacheHits.Add(1)
		return snap
	}
	cardSettingsHostCacheMisses.Add(1)
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	snap, err := h.readRemoteHostSettings(ctx, hostID)
	dur := time.Since(start)
	cardSettingsHostFetchDurNs.Add(dur.Nanoseconds())
	cardSettingsHostLastDurNs.Store(dur.Nanoseconds())
	if err != nil {
		cardSettingsHostFetchErrors.Add(1)
		if h != nil {
			h.LogDiag(diaglog.LevelWarn, diaglog.CategoryRuntime, "remote host settings snapshot fetch failed", map[string]string{
				"hostId": hostID,
				"error":  err.Error(),
			})
		}
		cache[key] = nil
		return nil
	}
	if h != nil && dur >= remoteHostSettingsSlowFetchThreshold {
		h.LogDiag(diaglog.LevelWarn, diaglog.CategoryRuntime, "slow remote host settings snapshot fetch", map[string]string{
			"hostId":     hostID,
			"durationMs": fmt.Sprintf("%d", dur.Milliseconds()),
		})
	}
	cache[key] = snap
	return snap
}

func readSessionContextFieldValue(sc *config.SessionContextConfig, field string) (any, bool) {
	switch field {
	case "autoRotate":
		return sc.IsAutoRotate(), true
	case "showContextStats":
		return sc.ShouldShowContextStats(), true
	case "recentMessages":
		return sc.EffectiveRecentMessages(), true
	case "minRotateTokens":
		return sc.EffectiveMinRotateTokens(), true
	case "seedMaxChars":
		return sc.EffectiveSeedMaxChars(), true
	case "fallbackTtlSec":
		return sc.EffectiveFallbackTTLSec(), true
	case "contextWindowTokens":
		if sc != nil && sc.ContextWindowTokens > 0 {
			return sc.ContextWindowTokens, true
		}
		return 0, true
	case "autoCompactThresholdPct":
		return sc.EffectiveAutoCompactThresholdPct(), true
	case "compactionMode":
		return sc.EffectiveCompactionMode(), true
	case "minCompactGrowthTokens":
		return sc.EffectiveMinCompactGrowthTokens(), true
	case "softCompactThresholdPct":
		return sc.EffectiveSoftCompactThresholdPct(), true
	case "idleCompactGraceSec":
		return sc.EffectiveIdleCompactGraceSec(), true
	default:
		return nil, false
	}
}

func readHostSnapshotSettingValue(key string, snap *RemoteHostSettingsSnapshot) (any, bool) {
	if snap == nil {
		return nil, false
	}
	switch key {
	case "node.name":
		return cmp.Or(strings.TrimSpace(snap.Node.Name), strings.TrimSpace(snap.Name)), true
	case "node.priorityTier":
		return snap.Node.PriorityTier, true
	case "node.priorityWeight":
		return snap.Node.PriorityWeight, true
	case "node.maxPermissionMode":
		return snap.Node.MaxPermissionMode, true
	case "node.permissions":
		return append([]string(nil), snap.Node.Permissions...), true
	case "desktop.allowPeerView":
		return snap.Desktop.AllowPeerView, true
	case "desktop.allowPeerControl":
		return snap.Desktop.AllowPeerControl, true
	case "intranet.allowPeerAccess":
		return snap.IntranetAllowPeerAccess, true
	case "host.localAsr.enabled":
		return snap.LocalAsr.Enabled, true
	case "host.localAsr.baseUrl":
		return snap.LocalAsr.BaseURL, true
	case "host.localAsr.model":
		return snap.LocalAsr.Model, true
	case "host.localAsr.idleTimeoutSec":
		return snap.LocalAsr.IdleTimeoutSec, true
	case "host.localAsr.mirrorUrl":
		return snap.LocalAsr.MirrorURL, true
	case "host.localEmbed.enabled":
		return snap.LocalEmbed.Enabled, true
	case "host.localEmbed.baseUrl":
		return snap.LocalEmbed.BaseURL, true
	case "host.localEmbed.model":
		return snap.LocalEmbed.Model, true
	case "host.localEmbed.idleTimeoutSec", "memory.embedding.idleTimeoutSec":
		return snap.LocalEmbed.IdleTimeoutSec, true
	case "host.localEmbed.mirrorUrl", "memory.embedding.mirrorUrl":
		return snap.LocalEmbed.MirrorURL, true
	case "update.autoCheck":
		if snap.Update != nil {
			return snap.Update.Config.AutoCheck, true
		}
		return nil, false
	case "update.autoApply":
		if snap.Update != nil {
			return snap.Update.Config.AutoApply, true
		}
		return nil, false
	case "update.autoFollowPeers":
		if snap.Update != nil {
			return snap.Update.Config.AutoFollowPeers, true
		}
		return nil, false
	case "update.interval":
		if snap.Update != nil {
			return snap.Update.Config.Interval, true
		}
		return nil, false
	case "update.channel":
		if snap.Update != nil {
			return snap.Update.Config.Channel, true
		}
		return nil, false
	case "update.proxy":
		if snap.Update != nil {
			return snap.Update.Config.Proxy, true
		}
		return nil, false
	default:
		return nil, false
	}
}

func (h *Hub) readCardSettingCurrentValue(item state.ChatCardSetting, spec cardSettingSpec, remoteCache map[string]*RemoteHostSettingsSnapshot) (any, bool) {
	if h == nil {
		return nil, false
	}
	key := item.Key
	if spec.isNodeScoped {
		if h.isLocalCardHostTarget(item.Target) {
			localSnap := &RemoteHostSettingsSnapshot{
				HostID:                  h.HostID(),
				Node:                    h.NodeSettings(),
				Desktop:                 h.DesktopSharingSnapshot(),
				IntranetAllowPeerAccess: h.IntranetPeerAccessAllowed(),
				LocalAsr:                h.HostLocalASRConfig(),
				LocalEmbed:              h.HostLocalEmbedConfig(),
				Update:                  h.localUpdateStatus(),
			}
			return readHostSnapshotSettingValue(key, localSnap)
		}
		snap := h.fetchRemoteHostSnapshotCached(item.Target, remoteCache)
		return readHostSnapshotSettingValue(key, snap)
	}
	if spec.isBotScoped {
		b, ok := h.GetBot(item.Target)
		if !ok {
			return nil, false
		}
		if strings.HasPrefix(key, "bot.sessionContext.") {
			return readSessionContextFieldValue(b.EffectiveSessionContext(h.cfg), strings.TrimPrefix(key, "bot.sessionContext."))
		}
		switch key {
		case "bot.harness":
			if b.HarnessInherited {
				return "", true
			}
			return b.Harness, true
		case "bot.model":
			if b.ModelInherited {
				return "", true
			}
			return b.Model, true
		case "bot.subagentHarness":
			return b.SubagentHarness, true
		case "bot.subagentModel":
			return b.SubagentModel, true
		case "bot.permissionMode":
			if b.PermissionModeInherited {
				return "", true
			}
			return b.PermissionMode, true
		case "bot.browserMode":
			return b.EffectiveBrowserMode(), true
		case "bot.desktopTarget":
			return b.DesktopTarget, true
		case "bot.projectTarget":
			return b.ProjectTarget, true
		case "bot.workspaceSandbox":
			return b.WorkspaceSandbox, true
		case "bot.privateSessions":
			return b.PrivateSessions, true
		case "bot.coordinatorCanApprove":
			return b.CanCoordinatorApprove(h.cfg), true
		case "bot.name":
			return b.Name, true
		case "bot.tag":
			return b.Tag, true
		case "bot.description":
			return b.Description, true
		case "bot.instructions":
			if d, err := h.GetBotDetail(item.Target); err == nil {
				return d.Instructions, true
			}
			return "", true
		case "bot.avatar":
			return b.Avatar, true
		case "bot.color":
			return b.Color, true
		case "bot.allowedProjects":
			if b.AllowedProjects == nil {
				return []string{}, true
			}
			return append([]string(nil), b.AllowedProjects...), true
		}
		return nil, false
	}
	if strings.HasPrefix(key, "defaults.models.") {
		hKey := strings.TrimPrefix(key, "defaults.models.")
		_, perH := h.DefaultModelsSnapshot()
		return perH[hKey], true
	}
	if strings.HasPrefix(key, "sessionContext.") {
		return readSessionContextFieldValue(h.SessionContextConfig(), strings.TrimPrefix(key, "sessionContext."))
	}
	switch key {
	case "desktop.harness":
		dh, _ := h.DesktopWorkerSnapshot()
		return dh, true
	case "desktop.model":
		_, dm := h.DesktopWorkerSnapshot()
		return dm, true
	case "subagent.harness":
		sh, _ := h.SubagentWorkerSnapshot()
		return sh, true
	case "subagent.model":
		_, sm := h.SubagentWorkerSnapshot()
		return sm, true
	case "defaults.harness":
		return h.DefaultHarness(), true
	case "defaults.model":
		dm, _ := h.DefaultModelsSnapshot()
		return dm, true
	case "defaults.permissionMode":
		return h.DefaultPermissionMode(), true
	case "defaults.runningSendMode":
		return h.DefaultRunningSendMode(), true
	case "defaults.coordinatorCanApprove":
		return h.CoordinatorCanApprove(), true
	case "defaults.composerPredictionsEnabled":
		return h.ComposerPredictionsEnabled(), true
	case "defaults.timezone":
		return h.DefaultTimezone(), true
	case "defaults.strictHarnessIsolation":
		return h.StrictHarnessIsolation(), true
	case "defaults.primaryBotId":
		return h.PrimaryBotID(), true
	case "backgroundModel.provider":
		return h.BackgroundModelConfig().Provider, true
	case "backgroundModel.harness":
		return h.BackgroundModelConfig().Harness, true
	case "backgroundModel.model":
		return h.BackgroundModelConfig().Model, true
	case "backgroundModel.baseUrl":
		return h.BackgroundModelConfig().BaseURL, true
	case "voicePolishModel.provider":
		return h.VoicePolishModelConfig().Provider, true
	case "voicePolishModel.harness":
		return h.VoicePolishModelConfig().Harness, true
	case "voicePolishModel.model":
		return h.VoicePolishModelConfig().Model, true
	case "voicePolishModel.baseUrl":
		return h.VoicePolishModelConfig().BaseURL, true
	case "voice.language":
		return h.VoicePrefsConfig().Language, true
	case "voice.polishEnabled":
		return h.VoicePrefsConfig().PolishEnabled, true
	case "voice.customVocabulary":
		return strings.Join(h.VoicePrefsConfig().CustomVocabulary, "\n"), true
	case "voice.asr.provider":
		return h.VoiceASRConfig().Provider, true
	case "voice.asr.localModel":
		return h.VoiceASRConfig().LocalModel, true
	case "voice.asr.preferredHost":
		return h.VoiceASRConfig().PreferredHost, true
	case "voice.asr.baseUrl":
		return h.VoiceASRConfig().BaseURL, true
	case "voice.asr.model":
		return h.VoiceASRConfig().Model, true
	case "memory.enabled":
		return h.MemoryConfig().Enabled, true
	case "memory.coexistence":
		return h.MemoryConfig().Coexistence, true
	case "memory.snapshotMaxChars":
		return h.MemoryConfig().SnapshotMaxChars, true
	case "memory.disableClaudeAutoMemory":
		return h.MemoryConfig().DisableClaudeAutoMemory, true
	case "memory.dream.enabled":
		return h.MemoryConfig().Dream.Enabled, true
	case "memory.dream.dailyAt":
		return h.MemoryConfig().Dream.DailyAt, true
	case "memory.dream.model":
		return h.MemoryConfig().Dream.Model, true
	case "memory.dream.minNewMessages":
		return h.MemoryConfig().Dream.MinNewMessages, true
	case "memory.embedding.mode":
		mc := h.MemoryConfig()
		if !mc.Embedding.Enabled {
			return "off", true
		}
		return mc.Embedding.Provider, true
	case "memory.embedding.enabled":
		return h.MemoryConfig().Embedding.Enabled, true
	case "memory.embedding.provider":
		return h.MemoryConfig().Embedding.Provider, true
	case "memory.embedding.localModel":
		return h.MemoryConfig().Embedding.LocalModel, true
	case "memory.embedding.preferredHost":
		return h.MemoryConfig().Embedding.PreferredHost, true
	case "memory.embedding.baseUrl":
		return h.MemoryConfig().Embedding.BaseURL, true
	case "memory.embedding.model":
		return h.MemoryConfig().Embedding.Model, true
	case "general.sharedUserMd":
		return h.SharedUserMD(), true
	case "push.categories.bot":
		return h.GetPushCategories().Bot, true
	case "push.categories.approvalsAndTakeover":
		return h.GetPushCategories().ApprovalsAndTakeover, true
	case "push.categories.projectSync":
		return h.GetPushCategories().ProjectSync, true
	case "push.categories.quota":
		return h.GetPushCategories().Quota, true
	case "push.categories.systemAndMesh":
		return h.GetPushCategories().SystemAndMesh, true
	case "quotaAlerts.enabled":
		return h.GetQuotaAlertsConfig().Enabled, true
	case "quotaAlerts.warnPercent":
		return h.GetQuotaAlertsConfig().WarnPercent, true
	case "quotaAlerts.criticalPercent":
		return h.GetQuotaAlertsConfig().CriticalPercent, true
	case "quotaAlerts.dailyCap":
		return h.GetQuotaAlertsConfig().DailyCap, true
	case "quotaAlerts.quietHoursEnabled":
		return h.GetQuotaAlertsConfig().QuietHoursEnabled, true
	case "quotaAlerts.quietHoursStart":
		return h.GetQuotaAlertsConfig().QuietHoursStart, true
	case "quotaAlerts.quietHoursEnd":
		return h.GetQuotaAlertsConfig().QuietHoursEnd, true
	}
	return nil, false
}
