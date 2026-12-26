package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

func isValidJoinBotID(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (h *Hub) isClosed() bool {
	if h == nil {
		return true
	}
	h.closeMu.Lock()
	closed := h.closed
	h.closeMu.Unlock()
	return closed
}
func boolPtrEqualHub(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
func intPtrEqualHub(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
func stringSliceStrictEqualHub(a, b []string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return slices.Equal(a, b)
}
func mapStringStringStrictEqualHub(a, b map[string]string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return maps.Equal(a, b)
}
func mapStringBoolStrictEqualHub(a, b map[string]bool) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return maps.Equal(a, b)
}
func mapStringIntStrictEqualHub(a, b map[string]int) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return maps.Equal(a, b)
}
func customHarnessesEqualHub(a, b []config.CustomHarnessConfig) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID || x.Label != y.Label || x.Command != y.Command ||
			x.ConfigDirFlag != y.ConfigDirFlag || x.ConfigDir != y.ConfigDir || x.Summary != y.Summary ||
			!stringSliceStrictEqualHub(x.Args, y.Args) ||
			!mapStringStringStrictEqualHub(x.Env, y.Env) ||
			!stringSliceStrictEqualHub(x.DefaultModels, y.DefaultModels) {
			return false
		}
	}
	return true
}
func sessionContextEqualHub(a, b *config.SessionContextConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return boolPtrEqualHub(a.AutoRotate, b.AutoRotate) &&
		mapStringBoolStrictEqualHub(a.HarnessAutoRotate, b.HarnessAutoRotate) &&
		a.ClearHarnessAutoRotate == b.ClearHarnessAutoRotate &&
		boolPtrEqualHub(a.PreExpiryWarmCompact, b.PreExpiryWarmCompact) &&
		stringSliceStrictEqualHub(a.PreExpiryWarmHarnesses, b.PreExpiryWarmHarnesses) &&
		intPtrEqualHub(a.RecentMessages, b.RecentMessages) &&
		a.MinRotateTokens == b.MinRotateTokens &&
		a.SeedMaxChars == b.SeedMaxChars &&
		a.FallbackTTLSec == b.FallbackTTLSec &&
		mapStringIntStrictEqualHub(a.HarnessDefaultTTLSec, b.HarnessDefaultTTLSec) &&
		a.ClearHarnessDefaultTTL == b.ClearHarnessDefaultTTL &&
		boolPtrEqualHub(a.ShowContextStats, b.ShowContextStats) &&
		a.ContextWindowTokens == b.ContextWindowTokens &&
		a.ClearContextWindow == b.ClearContextWindow &&
		a.AutoCompactThresholdPct == b.AutoCompactThresholdPct &&
		a.CompactionMode == b.CompactionMode &&
		a.MinCompactGrowthTokens == b.MinCompactGrowthTokens &&
		a.SoftCompactThresholdPct == b.SoftCompactThresholdPct &&
		a.IdleCompactGraceSec == b.IdleCompactGraceSec &&
		a.UpdatedAt == b.UpdatedAt
}
func backgroundModelEqualHub(a, b *config.BackgroundModelConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
func voiceASREqualHub(a, b *config.VoiceASRConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
func upstreamConfigEqualHub(a, b *project.UpstreamConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.URL == b.URL &&
		boolPtrEqualHub(a.MirrorFetch, b.MirrorFetch) &&
		a.IntervalSec == b.IntervalSec &&
		a.CredEnvVar == b.CredEnvVar
}
func syncPolicyEqualHub(a, b project.SyncPolicy) bool {
	return boolPtrEqualHub(a.AutoPush, b.AutoPush) &&
		boolPtrEqualHub(a.AutoFetch, b.AutoFetch) &&
		a.IntervalSec == b.IntervalSec &&
		a.ShadowWIP == b.ShadowWIP &&
		boolPtrEqualHub(a.ShadowWIPUntracked, b.ShadowWIPUntracked) &&
		a.AutoFastForward == b.AutoFastForward
}
func projectsSliceEqualHub(a, b []project.ProjectConfig) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID || x.Name != y.Name || x.Description != y.Description ||
			x.DefaultBranch != y.DefaultBranch || x.RootCommit != y.RootCommit ||
			x.CanonicalOrigin != y.CanonicalOrigin || x.Relay != y.Relay ||
			x.CreatedAt != y.CreatedAt || x.UpdatedAt != y.UpdatedAt ||
			!stringSliceStrictEqualHub(x.BackupPeers, y.BackupPeers) ||
			!upstreamConfigEqualHub(x.Upstream, y.Upstream) ||
			!syncPolicyEqualHub(x.Sync, y.Sync) {
			return false
		}
	}
	return true
}
func meshConfigEqualHub(a, b *config.MeshConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return boolPtrEqualHub(a.Enabled, b.Enabled) &&
		a.ListenAddr == b.ListenAddr &&
		a.RelayAddr == b.RelayAddr &&
		a.RelayToken == b.RelayToken &&
		stringSliceStrictEqualHub(a.DeviceOrder, b.DeviceOrder) &&
		stringSliceStrictEqualHub(a.OnDemandDevices, b.OnDemandDevices) &&
		a.DeviceOrderUpdatedAt == b.DeviceOrderUpdatedAt
}
func scheduleConfigsEqualHub(a, b []config.ScheduleConfig) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID || x.Name != y.Name || x.EveryMinutes != y.EveryMinutes ||
			x.DailyAt != y.DailyAt || x.Cron != y.Cron || x.RunAt != y.RunAt ||
			x.WebhookTrigger != y.WebhookTrigger || x.WebhookSecret != y.WebhookSecret ||
			x.WebhookURL != y.WebhookURL || x.WatchCommand != y.WatchCommand ||
			x.WatchTimeoutSec != y.WatchTimeoutSec || x.Prompt != y.Prompt ||
			x.Harness != y.Harness || x.Model != y.Model ||
			x.MainDelivery != y.MainDelivery || x.TargetDevice != y.TargetDevice ||
			x.FailoverPolicy != y.FailoverPolicy || x.OfflinePolicy != y.OfflinePolicy ||
			x.OnError != y.OnError || x.Timezone != y.Timezone ||
			x.PermissionMode != y.PermissionMode || x.SetupCommand != y.SetupCommand ||
			x.WorkloadKey != y.WorkloadKey ||
			!boolPtrEqualHub(x.Enabled, y.Enabled) ||
			!stringSliceStrictEqualHub(x.EnvRefs, y.EnvRefs) ||
			!stringSliceStrictEqualHub(x.RequiresBins, y.RequiresBins) {
			return false
		}
	}
	return true
}
func memoryDreamEqualHub(a, b *config.MemoryDreamConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return boolPtrEqualHub(a.Enabled, b.Enabled) &&
		a.DailyAt == b.DailyAt &&
		a.Model == b.Model &&
		a.MinNewMessages == b.MinNewMessages
}
func memoryEmbedEqualHub(a, b *config.MemoryEmbedConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
func memoryConfigEqualHub(a, b *config.MemoryConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return boolPtrEqualHub(a.Enabled, b.Enabled) &&
		a.Coexistence == b.Coexistence &&
		a.SnapshotMaxChars == b.SnapshotMaxChars &&
		boolPtrEqualHub(a.DisableClaudeAutoMemory, b.DisableClaudeAutoMemory) &&
		memoryDreamEqualHub(a.Dream, b.Dream) &&
		memoryEmbedEqualHub(a.Embedding, b.Embedding) &&
		a.UpdatedAt == b.UpdatedAt
}
func cloneBotsSlice(bots []config.BotConfig) []config.BotConfig {
	if bots == nil {
		return nil
	}
	out := make([]config.BotConfig, len(bots))
	for i, b := range bots {
		cp := b
		if b.Schedules != nil {
			cp.Schedules = make([]config.ScheduleConfig, len(b.Schedules))
			copy(cp.Schedules, b.Schedules)
		}
		cp.Env = maps.Clone(b.Env)
		if b.CoordinatorCanApprove != nil {
			v := *b.CoordinatorCanApprove
			cp.CoordinatorCanApprove = &v
		}
		if b.AutoApprove != nil {
			v := *b.AutoApprove
			cp.AutoApprove = &v
		}
		cp.ModelOptions = config.CloneModelOptions(b.ModelOptions)
		cp.AllowedProjects = config.CloneAllowedProjects(b.AllowedProjects)
		cp.EnvRefs = config.CloneEnvRefs(b.EnvRefs)
		cp.RequiresBins = config.CloneStringSlice(b.RequiresBins)
		cp.SessionContext = cloneSessionContextConfig(b.SessionContext)
		out[i] = cp
	}
	return out
}
func cloneSyncConfig(sc *config.SyncConfig) *config.SyncConfig {
	if sc == nil {
		return nil
	}
	cp := *sc
	if sc.AutoSync != nil {
		v := *sc.AutoSync
		cp.AutoSync = &v
	}
	if sc.Peers != nil {
		cp.Peers = make([]config.SyncPeerConfig, len(sc.Peers))
		copy(cp.Peers, sc.Peers)
	}
	if sc.Git != nil {
		g := *sc.Git
		cp.Git = &g
	}
	if sc.WebDAV != nil {
		w := *sc.WebDAV
		cp.WebDAV = &w
	}
	return &cp
}
func stateMetaToConfigMeta(st state.PortableMetaState) map[string]config.PortableBotMeta {
	if len(st.Bots) == 0 {
		return nil
	}
	out := make(map[string]config.PortableBotMeta, len(st.Bots))
	for botID, bm := range st.Bots {
		cm := config.PortableBotMeta{UpdatedAt: bm.UpdatedAt, UpdatedBy: bm.UpdatedBy, Deleted: bm.Deleted}
		if len(bm.Schedules) > 0 {
			var delAt map[string]string
			var delIDs []string
			for sid, sm := range bm.Schedules {
				if sm.Deleted {
					delIDs = append(delIDs, sid)
					if delAt == nil {
						delAt = make(map[string]string, 2)
					}
					if sm.DeletedAt != "" {
						delAt[sid] = sm.DeletedAt
					} else if sm.UpdatedAt != "" {
						delAt[sid] = sm.UpdatedAt
					}
				}
			}
			if len(delIDs) > 0 {
				slices.Sort(delIDs)
				cm.DeletedSchedules, cm.DeletedScheduleAt = delIDs, delAt
			}
		}
		out[botID] = cm
	}
	return out
}
func stateProjectMetaToConfigMeta(st state.PortableMetaState) map[string]config.PortableProjectMeta {
	if len(st.Projects) == 0 {
		return nil
	}
	out := make(map[string]config.PortableProjectMeta, len(st.Projects))
	for pid, pm := range st.Projects {
		out[pid] = config.PortableProjectMeta{UpdatedAt: pm.UpdatedAt, UpdatedBy: pm.UpdatedBy, Deleted: pm.Deleted}
	}
	return out
}
type precomputedScheduleDigest struct {
	id     string
	digest string
}
type precomputedBotDigest struct {
	id        string
	digest    string
	schedules []precomputedScheduleDigest
}
type precomputedProjectDigest struct {
	id        string
	digest    string
	updatedAt string
}

func precomputePortableReconcileDigests(bots []config.BotConfig, projects []project.ProjectConfig) ([]precomputedBotDigest, []precomputedProjectDigest) {
	botDigests := make([]precomputedBotDigest, 0, len(bots))
	for _, b := range bots {
		id := strings.TrimSpace(b.ID)
		if id == "" {
			continue
		}
		var scheds []precomputedScheduleDigest
		if len(b.Schedules) > 0 {
			scheds = make([]precomputedScheduleDigest, 0, len(b.Schedules))
			for _, sc := range b.Schedules {
				sid := sc.EffectiveID()
				if sid == "" {
					continue
				}
				scheds = append(scheds, precomputedScheduleDigest{id: sid, digest: config.PortableScheduleDigest(sc)})
			}
		}
		botDigests = append(botDigests, precomputedBotDigest{
			id:        id,
			digest:    config.PortableBotDigest(b),
			schedules: scheds,
		})
	}
	projDigests := make([]precomputedProjectDigest, 0, len(projects))
	for _, p := range projects {
		pid := strings.TrimSpace(p.ID)
		if pid == "" {
			continue
		}
		projDigests = append(projDigests, precomputedProjectDigest{
			id:        pid,
			digest:    config.PortableProjectDigest(p),
			updatedAt: state.NormalizeTimestampUTC(p.UpdatedAt),
		})
	}
	return botDigests, projDigests
}

type portableResurrectScope struct {
	bots      map[string]bool
	projects  map[string]bool
	schedules map[string]map[string]bool
}

func (s portableResurrectScope) allowBot(id string) bool {
	return s.bots != nil && s.bots[id]
}

func (s portableResurrectScope) allowProject(id string) bool {
	return s.projects != nil && s.projects[id]
}

func (s portableResurrectScope) allowSchedule(botID, schedID string) bool {
	return s.schedules != nil && s.schedules[botID] != nil && s.schedules[botID][schedID]
}

func reconcilePortableMetaInStore(store *state.Store, bots []config.BotConfig, projects []project.ProjectConfig, hostID string, now time.Time) state.PortableMetaState {
	return reconcilePortableMetaInStoreScoped(store, bots, projects, hostID, now, portableResurrectScope{})
}

func reconcilePortableMetaInStoreScoped(store *state.Store, bots []config.BotConfig, projects []project.ProjectConfig, hostID string, now time.Time, scope portableResurrectScope) state.PortableMetaState {
	if store == nil {
		return state.PortableMetaState{}
	}
	botDigests, projDigests := precomputePortableReconcileDigests(bots, projects)
	return reconcilePortableMetaInStoreWithDigestsScoped(store, botDigests, projDigests, hostID, now, scope)
}

func reconcilePortableMetaInStoreWithDigests(store *state.Store, botDigests []precomputedBotDigest, projDigests []precomputedProjectDigest, hostID string, now time.Time) state.PortableMetaState {
	return reconcilePortableMetaInStoreWithDigestsScoped(store, botDigests, projDigests, hostID, now, portableResurrectScope{})
}

func reconcilePortableMetaInStoreWithDigestsScoped(store *state.Store, botDigests []precomputedBotDigest, projDigests []precomputedProjectDigest, hostID string, now time.Time, scope portableResurrectScope) state.PortableMetaState {
	if store == nil {
		return state.PortableMetaState{}
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowStr := now.UTC().Format(state.FixedWidthUTCFormat)
	hostID = strings.TrimSpace(hostID)
	st, err := store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
		activeBots := make(map[string]bool, len(botDigests))
		for _, bd := range botDigests {
			activeBots[bd.id] = true
			prev, existed := meta.Bots[bd.id]
			if existed && prev.Deleted && !scope.allowBot(bd.id) {
				continue
			}
			if prev.Schedules == nil {
				prev.Schedules = make(map[string]state.PortableScheduleMeta, len(bd.schedules))
			}
			activeScheds, schedChanged := make(map[string]bool, len(bd.schedules)), false
			for _, sd := range bd.schedules {
				activeScheds[sd.id] = true
				prevS, sExisted := prev.Schedules[sd.id]
				if sExisted && prevS.Deleted && !scope.allowSchedule(bd.id, sd.id) {
					continue
				}
				if !sExisted || prevS.Deleted || prevS.Digest != sd.digest {
					schedTS := nowStr
					if !sExisted && !existed && !scope.allowSchedule(bd.id, sd.id) && !scope.allowBot(bd.id) {
						schedTS = ""
					}
					prev.Schedules[sd.id] = state.PortableScheduleMeta{UpdatedAt: schedTS, UpdatedBy: hostID, Deleted: false, Digest: sd.digest}
					if sExisted {
						schedChanged = true
					}
				}
			}
			for sid, prevS := range prev.Schedules {
				if !activeScheds[sid] && !prevS.Deleted {
					prevS.Deleted, prevS.DeletedAt, prevS.UpdatedAt, prevS.UpdatedBy, prevS.Digest = true, nowStr, nowStr, hostID, ""
					prev.Schedules[sid] = prevS
					schedChanged = true
				}
			}
			if !existed || prev.Deleted || prev.Digest != bd.digest || schedChanged {
				botTS := nowStr
				if !existed && !scope.allowBot(bd.id) {
					botTS = ""
				}
				prev.Deleted, prev.DeletedAt, prev.Digest, prev.UpdatedAt, prev.UpdatedBy = false, "", bd.digest, botTS, hostID
			}
			meta.Bots[bd.id] = prev
		}
		for id, prev := range meta.Bots {
			if !activeBots[id] && !prev.Deleted {
				prev.Deleted, prev.DeletedAt, prev.UpdatedAt, prev.UpdatedBy, prev.Digest = true, nowStr, nowStr, hostID, ""
				meta.Bots[id] = prev
			}
		}
		activeProjects := make(map[string]bool, len(projDigests))
		for _, pd := range projDigests {
			activeProjects[pd.id] = true
			prev, existed := meta.Projects[pd.id]
			if existed && prev.Deleted && !scope.allowProject(pd.id) {
				continue
			}
			if !existed || prev.Deleted || prev.Digest != pd.digest {
				ts := cmp.Or(pd.updatedAt, nowStr)
				prev.Deleted, prev.DeletedAt, prev.Digest = false, "", pd.digest
				prev.UpdatedAt, prev.UpdatedBy = ts, hostID
			}
			meta.Projects[pd.id] = prev
		}
		for pid, prev := range meta.Projects {
			if !activeProjects[pid] && !prev.Deleted {
				prev.Deleted, prev.DeletedAt, prev.UpdatedAt, prev.UpdatedBy, prev.Digest = true, nowStr, nowStr, hostID, ""
				meta.Projects[pid] = prev
			}
		}
		return nil
	})
	if err != nil {
		return state.PortableMetaState{}
	}
	return st
}

type portableMetaConverted struct {
	state               state.PortableMetaState
	botMeta             map[string]config.PortableBotMeta
	projMeta            map[string]config.PortableProjectMeta
	primaryBotUpdatedAt string
}

type portableMetaReconcileFlight struct {
	done chan struct{}
	snap portableMetaConverted
}

// portableMetaMatchesDigests reports whether st already matches the exact set
// of active bots, schedules, and projects in (botDigests, projDigests) with no
// additions, digest changes, or deletions. When true, reconciliation can skip
// SQLite UpdatePortableMeta (and its full-state JSON marshal) completely.
func portableMetaMatchesDigests(st state.PortableMetaState, botDigests []precomputedBotDigest, projDigests []precomputedProjectDigest) bool {
	activeBotCount := 0
	for _, prev := range st.Bots {
		if !prev.Deleted {
			activeBotCount++
		}
	}
	if activeBotCount != len(botDigests) {
		return false
	}
	for _, bd := range botDigests {
		prev, existed := st.Bots[bd.id]
		if !existed || prev.Deleted || prev.Digest != bd.digest {
			return false
		}
		activeSchedCount := 0
		for _, prevS := range prev.Schedules {
			if !prevS.Deleted {
				activeSchedCount++
			}
		}
		if activeSchedCount != len(bd.schedules) {
			return false
		}
		for _, sd := range bd.schedules {
			prevS, sExisted := prev.Schedules[sd.id]
			if !sExisted || prevS.Deleted || prevS.Digest != sd.digest {
				return false
			}
		}
	}
	activeProjCount := 0
	for _, prev := range st.Projects {
		if !prev.Deleted {
			activeProjCount++
		}
	}
	if activeProjCount != len(projDigests) {
		return false
	}
	for _, pd := range projDigests {
		prev, existed := st.Projects[pd.id]
		if !existed || prev.Deleted || prev.Digest != pd.digest {
			return false
		}
	}
	return true
}

func (h *Hub) setPortableMetaCacheLocked(st state.PortableMetaState) portableMetaConverted {
	botMeta := stateMetaToConfigMeta(st)
	projMeta := stateProjectMetaToConfigMeta(st)
	h.portableMetaCached = st
	h.portableBotMetaCached = botMeta
	h.portableProjMetaCached = projMeta
	h.portableMetaValid = true
	h.portableMetaHasBase = true
	h.portableMetaGen++
	h.portableEntitiesDirty.Store(false)
	return portableMetaConverted{
		state:               st,
		botMeta:             botMeta,
		projMeta:            projMeta,
		primaryBotUpdatedAt: strings.TrimSpace(st.PrimaryBotUpdatedAt),
	}
}

func (h *Hub) getOrReconcilePortableMetaConverted(bots []config.BotConfig, projects []project.ProjectConfig, hostID string, now time.Time) portableMetaConverted {
	if h == nil || h.store == nil {
		return portableMetaConverted{}
	}
	if !h.portableEntitiesDirty.Load() {
		h.portableMetaMu.RLock()
		if h.portableMetaValid {
			snap := portableMetaConverted{
				state:               h.portableMetaCached,
				botMeta:             h.portableBotMetaCached,
				projMeta:            h.portableProjMetaCached,
				primaryBotUpdatedAt: strings.TrimSpace(h.portableMetaCached.PrimaryBotUpdatedAt),
			}
			h.portableMetaMu.RUnlock()
			return snap
		}
		h.portableMetaMu.RUnlock()
	}

	h.portableReconcileMu.Lock()
	if inFlight := h.portableReconcileFlight; inFlight != nil {
		h.portableReconcileMu.Unlock()
		<-inFlight.done
		return inFlight.snap
	}
	// Re-check warm cache after acquiring reconcile mutex.
	if !h.portableEntitiesDirty.Load() {
		h.portableMetaMu.RLock()
		if h.portableMetaValid {
			snap := portableMetaConverted{
				state:               h.portableMetaCached,
				botMeta:             h.portableBotMetaCached,
				projMeta:            h.portableProjMetaCached,
				primaryBotUpdatedAt: strings.TrimSpace(h.portableMetaCached.PrimaryBotUpdatedAt),
			}
			h.portableMetaMu.RUnlock()
			h.portableReconcileMu.Unlock()
			return snap
		}
		h.portableMetaMu.RUnlock()
	}
	call := &portableMetaReconcileFlight{done: make(chan struct{})}
	h.portableReconcileFlight = call
	h.portableReconcileMu.Unlock()

	botDigests, projDigests := precomputePortableReconcileDigests(bots, projects)

	// Fast-path: if we already hold a verified in-memory base state and every
	// active bot/schedule/project digest still matches, skip SQLite completely.
	// Evaluate portableMetaMatchesDigests under RLock so concurrent in-place map
	// updates in syncSingleBotPortableMetaWithNotify cannot race on Bots/Projects.
	h.portableMetaMu.RLock()
	matchesBase := h.portableMetaHasBase && portableMetaMatchesDigests(h.portableMetaCached, botDigests, projDigests)
	h.portableMetaMu.RUnlock()

	var snap portableMetaConverted
	if matchesBase {
		h.portableMetaMu.Lock()
		if h.portableMetaHasBase {
			h.portableMetaValid = true
			h.portableEntitiesDirty.Store(false)
			snap = portableMetaConverted{
				state:               h.portableMetaCached,
				botMeta:             h.portableBotMetaCached,
				projMeta:            h.portableProjMetaCached,
				primaryBotUpdatedAt: strings.TrimSpace(h.portableMetaCached.PrimaryBotUpdatedAt),
			}
			h.portableMetaMu.Unlock()
		} else {
			h.portableMetaMu.Unlock()
			st := reconcilePortableMetaInStoreWithDigests(h.store, botDigests, projDigests, hostID, now)
			h.portableMetaMu.Lock()
			snap = h.setPortableMetaCacheLocked(st)
			h.portableMetaMu.Unlock()
		}
	} else {
		st := reconcilePortableMetaInStoreWithDigests(h.store, botDigests, projDigests, hostID, now)
		h.portableMetaMu.Lock()
		snap = h.setPortableMetaCacheLocked(st)
		h.portableMetaMu.Unlock()
	}

	call.snap = snap
	h.portableReconcileMu.Lock()
	if h.portableReconcileFlight == call {
		h.portableReconcileFlight = nil
	}
	h.portableReconcileMu.Unlock()
	close(call.done)
	return snap
}

func (h *Hub) getOrReconcilePortableMeta(bots []config.BotConfig, projects []project.ProjectConfig, hostID string, now time.Time) state.PortableMetaState {
	return h.getOrReconcilePortableMetaConverted(bots, projects, hostID, now).state
}
func (h *Hub) invalidatePortableMetaCache() {
	if h == nil {
		return
	}
	h.portableMetaMu.Lock()
	h.portableMetaValid = false
	h.portableMetaHasBase = false
	h.portableMetaGen++
	h.portableBotMetaCached = nil
	h.portableProjMetaCached = nil
	h.portableEntitiesDirty.Store(true)
	h.portableMetaMu.Unlock()
	h.InvalidateAppliedPortableHashes()
}
func (h *Hub) isPendingInitialMeshSync() bool {
	if h == nil || h.store == nil {
		return false
	}
	return strings.TrimSpace(h.store.GetMeta("pending_initial_mesh_sync")) == "1"
}

func (h *Hub) clearPendingInitialMeshSync() {
	if h == nil || h.store == nil {
		return
	}
	if strings.TrimSpace(h.store.GetMeta("pending_initial_mesh_sync")) == "1" {
		_ = h.store.SetMeta("pending_initial_mesh_sync", "0")
	}
}

func (h *Hub) botHasNoUserActivity(botID string) bool {
	if h == nil || h.store == nil {
		return true
	}
	sessions, err := h.store.ListSessions(state.SessionListOptions{BotID: botID, Limit: 1})
	return err == nil && len(sessions) == 0
}

func (h *Hub) SyncPortableMetaSnapshot() {
	h.syncPortableMetaSnapshotWithScope(portableResurrectScope{})
	h.ScheduleConfigSnapshot("bootstrap", h.HostID(), "initial portable config snapshot")
}

func (h *Hub) SyncPortableMetaSnapshotForBot(botID string) {
	id := strings.TrimSpace(botID)
	if id == "" {
		h.SyncPortableMetaSnapshot()
		return
	}
	h.clearPendingInitialMeshSync()
	h.syncPortableMetaSnapshotWithScope(portableResurrectScope{bots: map[string]bool{id: true}})
}

func (h *Hub) SyncPortableMetaSnapshotForProject(projectID string) {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		h.SyncPortableMetaSnapshot()
		return
	}
	h.syncPortableMetaSnapshotWithScope(portableResurrectScope{projects: map[string]bool{pid: true}})
}

func (h *Hub) SyncPortableMetaSnapshotForSchedule(botID, routineID string) {
	bid, sid := strings.TrimSpace(botID), strings.TrimSpace(routineID)
	if bid == "" || sid == "" {
		h.SyncPortableMetaSnapshot()
		return
	}
	h.syncPortableMetaSnapshotWithScope(portableResurrectScope{schedules: map[string]map[string]bool{bid: {sid: true}}})
}

func (h *Hub) syncPortableMetaSnapshotWithScope(scope portableResurrectScope) {
	if h == nil || h.store == nil {
		return
	}
	h.lanesMu.RLock()
	var (
		bots     []config.BotConfig
		projects []project.ProjectConfig
	)
	if h.cfg != nil {
		bots = cloneBotsSlice(h.cfg.Bots)
		projects = config.CloneProjects(h.cfg.Projects)
	}
	h.lanesMu.RUnlock()
	reconcileBots := bots
	if h.isPendingInitialMeshSync() && len(bots) == 1 && config.IsUnmodifiedStarterBot(bots[0]) && !scope.allowBot(bots[0].ID) {
		reconcileBots = nil
	}
	st := reconcilePortableMetaInStoreScoped(h.store, reconcileBots, projects, h.HostID(), time.Now(), scope)
	h.portableMetaMu.Lock()
	h.setPortableMetaCacheLocked(st)
	h.portableMetaMu.Unlock()
	h.InvalidateAppliedPortableHashes()
	h.recordPortableEntitiesToEventLogWithScope(reconcileBots, projects, scope)
}

// SyncSingleBotPortableMeta updates portable metadata in-memory immediately
// (so fast peer push sees the fresh timestamp without waiting for SQLite),
// invokes onCacheReady if non-nil, and persists the single-bot delta to SQLite
// and the event log without cloning or hashing the rest of the fleet.
func (h *Hub) SyncSingleBotPortableMeta(botID string) {
	h.syncSingleBotPortableMetaWithNotify(botID, nil)
}

func (h *Hub) syncSingleBotPortableMetaWithNotify(botID string, onCacheReady func()) {
	if h == nil || h.store == nil {
		if onCacheReady != nil {
			onCacheReady()
		}
		return
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		if onCacheReady != nil {
			onCacheReady()
		}
		return
	}
	h.lanesMu.RLock()
	var (
		found bool
		bot   config.BotConfig
	)
	if h.cfg != nil {
		for _, b := range h.cfg.Bots {
			if b.ID == id {
				bot = cloneBotsSlice([]config.BotConfig{b})[0]
				found = true
				break
			}
		}
	}
	h.lanesMu.RUnlock()
	if !found {
		h.SyncPortableMetaSnapshot()
		if onCacheReady != nil {
			onCacheReady()
		}
		return
	}
	hostID := strings.TrimSpace(h.HostID())
	digest := config.PortableBotDigest(bot)

	applyToMeta := func(meta *state.PortableMetaState, nowStr string) {
		if meta.Bots == nil {
			meta.Bots = make(map[string]state.PortableBotMeta)
		}
		prev, existed := meta.Bots[id]
		if existed && prev.Deleted {
			return
		}
		// Never let a slower, older concurrent update regress a newer metadata revision.
		if existed && prev.UpdatedAt != "" && prev.UpdatedAt > nowStr {
			return
		}
		if prev.Schedules == nil {
			prev.Schedules = make(map[string]state.PortableScheduleMeta)
		}
		activeScheds, schedChanged := make(map[string]bool, len(bot.Schedules)), false
		for _, sc := range bot.Schedules {
			sid := sc.EffectiveID()
			if sid == "" {
				continue
			}
			activeScheds[sid] = true
			sDigest := config.PortableScheduleDigest(sc)
			prevS, sExisted := prev.Schedules[sid]
			if sExisted && prevS.Deleted {
				continue
			}
			if !sExisted || prevS.Digest != sDigest {
				prev.Schedules[sid] = state.PortableScheduleMeta{UpdatedAt: nowStr, UpdatedBy: hostID, Deleted: false, Digest: sDigest}
				if sExisted {
					schedChanged = true
				}
			}
		}
		for sid, prevS := range prev.Schedules {
			if !activeScheds[sid] && !prevS.Deleted {
				prevS.Deleted, prevS.DeletedAt, prevS.UpdatedAt, prevS.UpdatedBy, prevS.Digest = true, nowStr, nowStr, hostID, ""
				prev.Schedules[sid] = prevS
				schedChanged = true
			}
		}
		if !existed || prev.Deleted || prev.Digest != digest || schedChanged {
			prev.Deleted, prev.DeletedAt, prev.Digest, prev.UpdatedAt, prev.UpdatedBy = false, "", digest, nowStr, hostID
		}
		meta.Bots[id] = prev
	}

	// Update in-memory portableMeta cache first so fast peer push starts immediately.
	// Generate a strictly monotonic timestamp under portableMetaMu so rapid back-to-back
	// updates on the same host never collide or invert LWW ordering on peers.
	h.portableMetaMu.Lock()
	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	if prev, ok := h.portableMetaCached.Bots[id]; ok && prev.UpdatedAt != "" && nowStr <= prev.UpdatedAt {
		if prevT, err := time.Parse(state.FixedWidthUTCFormat, prev.UpdatedAt); err == nil {
			nowStr = prevT.Add(time.Nanosecond).UTC().Format(state.FixedWidthUTCFormat)
		}
	}
	applyToMeta(&h.portableMetaCached, nowStr)
	h.setPortableMetaCacheLocked(h.portableMetaCached)
	expectedGen := h.portableMetaGen
	h.portableMetaMu.Unlock()
	h.InvalidateAppliedPortableHashes()

	if onCacheReady != nil {
		onCacheReady()
	}

	st, err := h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
		applyToMeta(meta, nowStr)
		return nil
	})
	if err == nil {
		h.portableMetaMu.Lock()
		if h.portableMetaGen == expectedGen {
			h.setPortableMetaCacheLocked(st)
		}
		h.portableMetaMu.Unlock()
	}
	h.recordPortableEntitiesToEventLog([]config.BotConfig{bot}, nil)
}
func (h *Hub) RecordProjectDeletionTombstone(projectID string) {
	if h == nil || h.store == nil {
		return
	}
	hostID := h.HostID()
	_ = h.store.RecordProjectTombstone(projectID, hostID, time.Now())
	h.invalidatePortableMetaCache()
	id := strings.TrimSpace(projectID)
	if id == "" {
		return
	}
	if evLog := h.EventLog(); evLog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if cur, ok, err := evLog.GetEntity(ctx, eventlog.EntityTypeProject, id); err == nil && ok && cur.Deleted {
			return
		}
		if payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: id, OriginHost: hostID, Deleted: true}); perr == nil {
			_, _ = evLog.AppendLocal(ctx, "project:"+id, "project.deleted", payload)
		}
	}
}
func (h *Hub) RecordBotDeletionTombstone(botID string) {
	if h == nil || h.store == nil {
		return
	}
	hostID := h.HostID()
	_ = h.store.RecordBotTombstone(botID, hostID, time.Now())
	h.invalidatePortableMetaCache()
	id := strings.TrimSpace(botID)
	if id == "" {
		return
	}
	if evLog := h.EventLog(); evLog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if cur, ok, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, id); err == nil && ok && cur.Deleted {
			return
		}
		if payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: id, OriginHost: hostID, Deleted: true}); perr == nil {
			_, _ = evLog.AppendLocal(ctx, "bot:"+id, "bot.deleted", payload)
		}
	}
}
func (h *Hub) recordPortableEntitiesToEventLog(bots []config.BotConfig, projects []project.ProjectConfig) {
	h.recordPortableEntitiesToEventLogWithScope(bots, projects, portableResurrectScope{})
}

func (h *Hub) recordPortableEntitiesToEventLogWithScope(bots []config.BotConfig, projects []project.ProjectConfig, scope portableResurrectScope) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	hostID := h.HostID()
	pendingInit := h.isPendingInitialMeshSync()
	var existingBots map[string]eventlog.EntityState
	if len(bots) > 1 {
		if rows, lerr := evLog.ListEntities(ctx, eventlog.EntityTypeBot, true); lerr == nil {
			existingBots = make(map[string]eventlog.EntityState, len(rows))
			for _, r := range rows {
				existingBots[r.EntityID] = r
			}
		}
	}
	for _, b := range bots {
		id := strings.TrimSpace(b.ID)
		if id == "" {
			continue
		}
		if config.IsUnmodifiedStarterBot(b) && !scope.allowBot(id) && (pendingInit || (len(bots) > 1 && h.botHasNoUserActivity(id))) {
			continue
		}
		snap := config.ExportPortableBotSnapshot(b)
		data, err := json.Marshal(snap)
		if err != nil {
			continue
		}
		if existingBots != nil {
			if cur, ok := existingBots[id]; ok {
				if cur.Deleted && !scope.allowBot(id) {
					continue
				}
				if !cur.Deleted && bytes.Equal(cur.Data, data) {
					continue
				}
			}
		} else if cur, ok, gerr := evLog.GetEntity(ctx, eventlog.EntityTypeBot, id); gerr == nil && ok {
			if cur.Deleted && !scope.allowBot(id) {
				continue
			}
			if !cur.Deleted && bytes.Equal(cur.Data, data) {
				continue
			}
		}
		if payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: id, OriginHost: hostID, Data: data}); perr == nil {
			_, _ = evLog.AppendLocal(ctx, "bot:"+id, "bot.updated", payload)
		}
	}
	if len(projects) == 0 {
		return
	}
	sanitizedProjects := config.ExportPortableWithOptions(&config.HubConfig{Projects: projects}, hostID, config.PortableExportOptions{}).Projects
	var existingProjects map[string]eventlog.EntityState
	if len(sanitizedProjects) > 1 {
		if rows, lerr := evLog.ListEntities(ctx, eventlog.EntityTypeProject, true); lerr == nil {
			existingProjects = make(map[string]eventlog.EntityState, len(rows))
			for _, r := range rows {
				existingProjects[r.EntityID] = r
			}
		}
	}
	for _, proj := range sanitizedProjects {
		pid := strings.TrimSpace(proj.ID)
		if pid == "" {
			continue
		}
		data, err := json.Marshal(proj)
		if err != nil {
			continue
		}
		rootCommit := strings.ToLower(strings.TrimSpace(proj.RootCommit))
		if existingProjects != nil {
			if cur, ok := existingProjects[pid]; ok {
				if cur.Deleted && !scope.allowProject(pid) {
					continue
				}
				if !cur.Deleted && bytes.Equal(cur.Data, data) && strings.EqualFold(strings.TrimSpace(cur.RootCommit), rootCommit) {
					continue
				}
			}
		} else if cur, ok, gerr := evLog.GetEntity(ctx, eventlog.EntityTypeProject, pid); gerr == nil && ok {
			if cur.Deleted && !scope.allowProject(pid) {
				continue
			}
			if !cur.Deleted && bytes.Equal(cur.Data, data) && strings.EqualFold(strings.TrimSpace(cur.RootCommit), rootCommit) {
				continue
			}
		}
		if payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: pid, OriginHost: hostID, RootCommit: rootCommit, Data: data}); perr == nil {
			_, _ = evLog.AppendLocal(ctx, "project:"+pid, "project.updated", payload)
		}
	}
}
func (h *Hub) RecordScheduleDeletionTombstone(botID, routineID string) {
	if h == nil || h.store == nil {
		return
	}
	_ = h.store.RecordScheduleTombstone(botID, routineID, h.HostID(), time.Now())
	h.invalidatePortableMetaCache()
	id := strings.TrimSpace(botID)
	if id == "" {
		return
	}
	h.lanesMu.RLock()
	var (
		found bool
		bot   config.BotConfig
	)
	if h.cfg != nil {
		for _, b := range h.cfg.Bots {
			if b.ID == id {
				bot = cloneBotsSlice([]config.BotConfig{b})[0]
				found = true
				break
			}
		}
	}
	h.lanesMu.RUnlock()
	if found {
		h.recordPortableEntitiesToEventLog([]config.BotConfig{bot}, nil)
	}
}
func (h *Hub) ConfigSnapshotForJoin() *config.HubConfig {
	if h == nil {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return nil
	}
	return &config.HubConfig{
		ProjectRoot:                     h.cfg.ProjectRoot,
		SharedDir:                       h.cfg.SharedDir,
		PrimaryBotID:                    h.cfg.PrimaryBotID,
		PinnedBots:                      append([]string(nil), h.cfg.PinnedBots...),
		PinnedBotsUpdatedAt:             h.cfg.PinnedBotsUpdatedAt,
		DefaultHarness:                  h.cfg.DefaultHarness,
		CustomHarnesses:                 config.CloneCustomHarnesses(h.cfg.CustomHarnesses),
		CustomHarnessesUpdatedAt:        h.cfg.CustomHarnessesUpdatedAt,
		DefaultModel:                    h.cfg.DefaultModel,
		DefaultPermissionMode:           h.cfg.DefaultPermissionMode,
		DefaultPermissionModeUpdatedAt:  h.cfg.DefaultPermissionModeUpdatedAt,
		DefaultRunningSendMode:          h.cfg.DefaultRunningSendMode,
		DefaultRunningSendModeUpdatedAt: h.cfg.DefaultRunningSendModeUpdatedAt,
		CoordinatorCanApprove:           cloneBoolPtrHub(h.cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:  h.cfg.CoordinatorCanApproveUpdatedAt,
		SessionContext:                  cloneSessionContextConfig(h.cfg.SessionContext),
		Memory:                          cloneMemoryConfig(h.cfg.Memory),
		BackgroundModel:                 config.CloneBackgroundModelConfig(h.cfg.BackgroundModel),
		VoicePolishModel:                config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel),
		VoiceASR:                        config.CloneVoiceASRConfig(h.cfg.VoiceASR),
		Projects:                        config.CloneProjects(h.cfg.Projects),
		Bots:                            cloneBotsSlice(h.cfg.Bots),
		Sync:                            cloneSyncConfig(h.cfg.Sync),
	}
}
// ExportPortableSettingsBundle exports a lightweight settings-only PortableBundle
// (< 500 B) without touching SQLite portableMeta or hashing bots/projects.
func (h *Hub) ExportPortableSettingsBundle(sourceHost string) config.PortableBundle {
	if h == nil {
		return config.PortableBundle{Version: 1, SettingsOnly: true}
	}
	h.lanesMu.RLock()
	if h.cfg == nil {
		h.lanesMu.RUnlock()
		return config.PortableBundle{Version: 1, SettingsOnly: true}
	}
	cfgSnap := &config.HubConfig{
		PinnedBots:                      append([]string(nil), h.cfg.PinnedBots...),
		PinnedBotsUpdatedAt:             h.cfg.PinnedBotsUpdatedAt,
		DefaultHarness:                  h.cfg.DefaultHarness,
		DefaultHarnessUpdatedAt:         h.cfg.DefaultHarnessUpdatedAt,
		CustomHarnesses:                 config.CloneCustomHarnesses(h.cfg.CustomHarnesses),
		CustomHarnessesUpdatedAt:        h.cfg.CustomHarnessesUpdatedAt,
		DefaultModel:                    h.cfg.DefaultModel,
		DefaultModels:                   maps.Clone(h.cfg.DefaultModels),
		DefaultModelsUpdatedAt:          h.cfg.DefaultModelsUpdatedAt,
		DesktopHarness:                  h.cfg.DesktopHarness,
		DesktopModel:                    h.cfg.DesktopModel,
		DesktopWorkerUpdatedAt:          h.cfg.DesktopWorkerUpdatedAt,
		SubagentHarness:                 h.cfg.SubagentHarness,
		SubagentModel:                   h.cfg.SubagentModel,
		SubagentWorkerUpdatedAt:         h.cfg.SubagentWorkerUpdatedAt,
		DefaultPermissionMode:           h.cfg.DefaultPermissionMode,
		DefaultPermissionModeUpdatedAt:  h.cfg.DefaultPermissionModeUpdatedAt,
		DefaultRunningSendMode:          h.cfg.DefaultRunningSendMode,
		DefaultRunningSendModeUpdatedAt: h.cfg.DefaultRunningSendModeUpdatedAt,
		CoordinatorCanApprove:           cloneBoolPtrHub(h.cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:  h.cfg.CoordinatorCanApproveUpdatedAt,
		SessionContext:                  cloneSessionContextConfig(h.cfg.SessionContext),
		Memory:                          cloneMemoryConfig(h.cfg.Memory),
		BackgroundModel:                 config.CloneBackgroundModelConfig(h.cfg.BackgroundModel),
		VoicePolishModel:                config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel),
		VoiceASR:                        config.CloneVoiceASRConfig(h.cfg.VoiceASR),
		Mesh:                            config.CloneMeshConfig(h.cfg.Mesh),
	}
	h.lanesMu.RUnlock()
	host := strings.TrimSpace(sourceHost)
	if host == "" {
		host = h.HostID()
	}
	return config.ExportPortableSettings(cfgSnap, host)
}

// ExportPortableBotsBundle exports a lightweight PortableBundle containing only
// the specified bot IDs without cloning or hashing the rest of the fleet.
func (h *Hub) ExportPortableBotsBundle(sourceHost string, botIDs []string) config.PortableBundle {
	if h == nil || len(botIDs) == 0 {
		return config.PortableBundle{Version: 1}
	}
	want := make(map[string]struct{}, len(botIDs))
	for _, id := range botIDs {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = struct{}{}
		}
	}
	if len(want) == 0 {
		return config.PortableBundle{Version: 1}
	}
	h.lanesMu.RLock()
	if h.cfg == nil {
		h.lanesMu.RUnlock()
		return config.PortableBundle{Version: 1}
	}
	matched := make([]config.BotConfig, 0, len(want))
	for _, b := range h.cfg.Bots {
		if _, ok := want[b.ID]; ok {
			matched = append(matched, b)
		}
	}
	bots := cloneBotsSlice(matched)
	h.lanesMu.RUnlock()
	if len(bots) == 0 {
		return config.PortableBundle{Version: 1}
	}
	host := strings.TrimSpace(sourceHost)
	if host == "" {
		host = h.HostID()
	}
	var botMeta map[string]config.PortableBotMeta
	h.portableMetaMu.RLock()
	if h.portableMetaValid {
		st := h.portableMetaCached
		h.portableMetaMu.RUnlock()
		botMeta = make(map[string]config.PortableBotMeta, len(bots))
		for _, b := range bots {
			if bm, ok := st.Bots[b.ID]; ok {
				cm := config.PortableBotMeta{UpdatedAt: bm.UpdatedAt, UpdatedBy: bm.UpdatedBy, Deleted: bm.Deleted}
				if len(bm.Schedules) > 0 {
					var delIDs []string
					delAt := make(map[string]string)
					for sid, sm := range bm.Schedules {
						if sm.Deleted {
							delIDs = append(delIDs, sid)
							if sm.DeletedAt != "" {
								delAt[sid] = sm.DeletedAt
							} else if sm.UpdatedAt != "" {
								delAt[sid] = sm.UpdatedAt
							}
						}
					}
					if len(delIDs) > 0 {
						sort.Strings(delIDs)
						cm.DeletedSchedules, cm.DeletedScheduleAt = delIDs, delAt
					}
				}
				botMeta[b.ID] = cm
			}
		}
	} else {
		h.portableMetaMu.RUnlock()
	}
	return config.ExportPortableBotsSubset(bots, host, config.PortableExportOptions{BotMeta: botMeta})
}

func (h *Hub) ExportPortableBundle(sourceHost string) config.PortableBundle {
	if h == nil {
		return config.PortableBundle{}
	}
	h.lanesMu.RLock()
	if h.cfg == nil {
		h.lanesMu.RUnlock()
		return config.PortableBundle{}
	}
	cfgSnap := &config.HubConfig{
		PrimaryBotID:                    h.cfg.PrimaryBotID,
		PinnedBots:                      append([]string(nil), h.cfg.PinnedBots...),
		PinnedBotsUpdatedAt:             h.cfg.PinnedBotsUpdatedAt,
		DefaultHarness:                  h.cfg.DefaultHarness,
		DefaultHarnessUpdatedAt:         h.cfg.DefaultHarnessUpdatedAt,
		CustomHarnesses:                 config.CloneCustomHarnesses(h.cfg.CustomHarnesses),
		CustomHarnessesUpdatedAt:        h.cfg.CustomHarnessesUpdatedAt,
		DefaultModel:                    h.cfg.DefaultModel,
		DefaultModels:                   maps.Clone(h.cfg.DefaultModels),
		DefaultModelsUpdatedAt:          h.cfg.DefaultModelsUpdatedAt,
		DesktopHarness:                  h.cfg.DesktopHarness,
		DesktopModel:                    h.cfg.DesktopModel,
		DesktopWorkerUpdatedAt:          h.cfg.DesktopWorkerUpdatedAt,
		SubagentHarness:                 h.cfg.SubagentHarness,
		SubagentModel:                   h.cfg.SubagentModel,
		SubagentWorkerUpdatedAt:         h.cfg.SubagentWorkerUpdatedAt,
		DefaultPermissionMode:           h.cfg.DefaultPermissionMode,
		DefaultPermissionModeUpdatedAt:  h.cfg.DefaultPermissionModeUpdatedAt,
		DefaultRunningSendMode:          h.cfg.DefaultRunningSendMode,
		DefaultRunningSendModeUpdatedAt: h.cfg.DefaultRunningSendModeUpdatedAt,
		CoordinatorCanApprove:           cloneBoolPtrHub(h.cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:  h.cfg.CoordinatorCanApproveUpdatedAt,
		SessionContext:                  cloneSessionContextConfig(h.cfg.SessionContext),
		Memory:                          cloneMemoryConfig(h.cfg.Memory),
		BackgroundModel:                 config.CloneBackgroundModelConfig(h.cfg.BackgroundModel),
		VoicePolishModel:                config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel),
		VoiceASR:                        config.CloneVoiceASRConfig(h.cfg.VoiceASR),
		Mesh:                            config.CloneMeshConfig(h.cfg.Mesh),
		HTTP:                            config.HTTPConfig{DeviceTokens: append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...)},
		Projects:                        config.CloneProjects(h.cfg.Projects),
		Bots:                            cloneBotsSlice(h.cfg.Bots),
	}
	h.lanesMu.RUnlock()
	host := strings.TrimSpace(sourceHost)
	if host == "" {
		host = h.HostID()
	}
	var (
		botMeta             map[string]config.PortableBotMeta
		projectMeta         map[string]config.PortableProjectMeta
		primaryBotUpdatedAt string
	)
	if h.store != nil {
		conv := h.getOrReconcilePortableMetaConverted(cfgSnap.Bots, cfgSnap.Projects, host, time.Now())
		botMeta = conv.botMeta
		projectMeta = conv.projMeta
		primaryBotUpdatedAt = conv.primaryBotUpdatedAt
	}
	b := config.ExportPortableWithOptions(cfgSnap, host, config.PortableExportOptions{BotMeta: botMeta, ProjectMeta: projectMeta, PrimaryBotUpdatedAt: primaryBotUpdatedAt})
	if meshID, explicit := h.GenesisMeshIDWithAuthority(); meshID != "" {
		b.MeshIdentity = &config.PortableMeshIdentity{MeshID: meshID, Explicit: explicit}
		b.ContentHash = config.ComputePortableContentHash(&b)
	}
	return b
}
func (h *Hub) ApplyPortableBundle(bundle config.PortableBundle) (changed bool, added []string, updated []string, cfgSnap *config.HubConfig, err error) {
	res, snap, err := h.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
	return res.Changed, res.Added, res.Updated, snap, err
}
// ensurePortableMetaWarmOutsideLock reconciles portableMeta in SQLite before
// acquiring h.lanesMu.Lock(), preventing slow SQLite transactions from blocking
// concurrent h.lanesMu.RLock() readers (GET /api/sync/portable, cluster status).
func (h *Hub) ensurePortableMetaWarmOutsideLock(hostID string, now time.Time) {
	if h == nil || h.store == nil {
		return
	}
	if !h.portableEntitiesDirty.Load() {
		h.portableMetaMu.RLock()
		valid := h.portableMetaValid
		h.portableMetaMu.RUnlock()
		if valid {
			return
		}
	}
	h.lanesMu.RLock()
	if h.cfg == nil || h.isClosed() {
		h.lanesMu.RUnlock()
		return
	}
	bots := cloneBotsSlice(h.cfg.Bots)
	projects := config.CloneProjects(h.cfg.Projects)
	h.lanesMu.RUnlock()
	_ = h.getOrReconcilePortableMeta(bots, projects, hostID, now)
}

func (h *Hub) ApplyPortableBundleWithOptions(bundle config.PortableBundle, opts config.PortableApplyOptions) (res config.PortableApplyResult, cfgSnap *config.HubConfig, err error) {
	return h.applyPortableBundleInternal(bundle, opts, false)
}

func (h *Hub) applyPortableBundleInternal(bundle config.PortableBundle, opts config.PortableApplyOptions, skipAutoSnapshot bool) (res config.PortableApplyResult, cfgSnap *config.HubConfig, err error) {
	if h == nil || h.cfg == nil {
		return res, nil, errors.New("hub unavailable")
	}
	selfHost, now := h.HostID(), time.Now()
	nowStr := now.UTC().Format(state.FixedWidthUTCFormat)
	settingsOnlyFast := bundle.SettingsOnly && len(bundle.Bots) == 0 && len(bundle.Projects) == 0 && len(bundle.DeletedProjects) == 0
	if strings.TrimSpace(opts.LocalHost) == "" {
		opts.LocalHost = selfHost
	}
	opts.SkipDiskPersist = true

	if !settingsOnlyFast && h.store != nil {
		h.ensurePortableMetaWarmOutsideLock(selfHost, now)
	}

	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return res, nil, ErrHubClosed
	}
	if !settingsOnlyFast && h.store != nil {
		conv := h.getOrReconcilePortableMetaConverted(h.cfg.Bots, h.cfg.Projects, selfHost, now)
		if localMeta := conv.botMeta; opts.LocalBotMeta == nil {
			opts.LocalBotMeta = localMeta
		} else {
			mergedMeta := make(map[string]config.PortableBotMeta, len(localMeta)+len(opts.LocalBotMeta))
			for k, v := range localMeta {
				mergedMeta[k] = v
			}
			for k, v := range opts.LocalBotMeta {
				mergedMeta[k] = v
			}
			opts.LocalBotMeta = mergedMeta
		}
		if localProjMeta := conv.projMeta; opts.LocalProjectMeta == nil {
			opts.LocalProjectMeta = localProjMeta
		} else {
			mergedProjMeta := make(map[string]config.PortableProjectMeta, len(localProjMeta)+len(opts.LocalProjectMeta))
			for k, v := range localProjMeta {
				mergedProjMeta[k] = v
			}
			for k, v := range opts.LocalProjectMeta {
				mergedProjMeta[k] = v
			}
			opts.LocalProjectMeta = mergedProjMeta
		}
		if opts.LocalPrimaryBotUpdatedAt == "" {
			opts.LocalPrimaryBotUpdatedAt = conv.primaryBotUpdatedAt
		}
	}
	prevPrimary, prevPinned, prevPinnedAt, prevMem, prevMesh := h.cfg.PrimaryBotID, append([]string(nil), h.cfg.PinnedBots...), h.cfg.PinnedBotsUpdatedAt, cloneMemoryConfig(h.cfg.Memory), config.CloneMeshConfig(h.cfg.Mesh)
	prevDeviceTokens := append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...)
	prevDefHarness, prevDefHarnessAt := h.cfg.DefaultHarness, h.cfg.DefaultHarnessUpdatedAt
	prevCustomHarnesses, prevCustomHarnessesAt := config.CloneCustomHarnesses(h.cfg.CustomHarnesses), h.cfg.CustomHarnessesUpdatedAt
	prevDefModel, prevDefModels, prevDefModelsAt := h.cfg.DefaultModel, maps.Clone(h.cfg.DefaultModels), h.cfg.DefaultModelsUpdatedAt
	prevDeskHarness, prevDeskModel, prevDeskWorkerAt := h.cfg.DesktopHarness, h.cfg.DesktopModel, h.cfg.DesktopWorkerUpdatedAt
	prevSubHarness, prevSubModel, prevSubWorkerAt := h.cfg.SubagentHarness, h.cfg.SubagentModel, h.cfg.SubagentWorkerUpdatedAt
	prevBackgroundModel := config.CloneBackgroundModelConfig(h.cfg.BackgroundModel)
	prevVoicePolishModel := config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel)
	prevVoiceASR := config.CloneVoiceASRConfig(h.cfg.VoiceASR)
	prevSessionCtx := cloneSessionContextConfig(h.cfg.SessionContext)
	prevDefPerm, prevDefPermAt := h.cfg.DefaultPermissionMode, h.cfg.DefaultPermissionModeUpdatedAt
	prevDefRunSend, prevDefRunSendAt := h.cfg.DefaultRunningSendMode, h.cfg.DefaultRunningSendModeUpdatedAt
	prevCoordApprove, prevCoordApproveAt := cloneBoolPtrHub(h.cfg.CoordinatorCanApprove), h.cfg.CoordinatorCanApproveUpdatedAt
	var (
		prevBots            []config.BotConfig
		prevProjects        []project.ProjectConfig
		prevBotsByID        map[string]config.BotConfig
		prevEffectiveSCByID map[string]*config.SessionContextConfig
	)
	hasProjectUpdates := len(bundle.Projects) > 0 || len(bundle.DeletedProjects) > 0
	if !settingsOnlyFast {
		prevBots = cloneBotsSlice(h.cfg.Bots)
		if hasProjectUpdates {
			prevProjects = config.CloneProjects(h.cfg.Projects)
		}
		prevBotsByID = make(map[string]config.BotConfig, len(prevBots))
		for _, b := range prevBots {
			prevBotsByID[b.ID] = b
		}
	}
	if !settingsOnlyFast || bundle.SessionContext != nil {
		prevEffectiveSCByID = make(map[string]*config.SessionContextConfig, len(h.lanes))
		for id, lane := range h.lanes {
			if lane != nil {
				prevEffectiveSCByID[id] = lane.bot.EffectiveSessionContext(h.cfg)
			}
		}
	}
	pendingInit := h.isPendingInitialMeshSync()
	if !settingsOnlyFast && pendingInit && len(bundle.Bots) > 0 && len(h.cfg.Bots) == 1 && config.IsUnmodifiedStarterBot(h.cfg.Bots[0]) {
		hasRemoteLiveBot, hasRemoteStarter := false, false
		for _, pb := range bundle.Bots {
			id := strings.TrimSpace(pb.ID)
			if id == "" || pb.Deleted {
				continue
			}
			hasRemoteLiveBot = true
			if id == config.StarterBotID {
				hasRemoteStarter = true
			}
		}
		if hasRemoteLiveBot && !hasRemoteStarter {
			clonedBots := make([]config.PortableBotConfig, len(bundle.Bots)+1)
			copy(clonedBots, bundle.Bots)
			clonedBots[len(bundle.Bots)] = config.PortableBotConfig{ID: config.StarterBotID, Deleted: true, UpdatedAt: nowStr}
			bundle.Bots = clonedBots
			if opts.ForceRemoteBots == nil {
				opts.ForceRemoteBots = map[string]bool{config.StarterBotID: true}
			} else {
				clonedForce := maps.Clone(opts.ForceRemoteBots)
				clonedForce[config.StarterBotID] = true
				opts.ForceRemoteBots = clonedForce
			}
		}
	}
	res, err = config.ApplyPortableWithOptions(h.cfg, bundle, opts)
	if err == nil && res.Changed && strings.TrimSpace(h.cfg.ConfigPath) != "" {
		err = validateConfigFileWritable(h.cfg.ConfigPath)
	}
	if err != nil {
		h.cfg.PrimaryBotID = prevPrimary
		h.cfg.PinnedBots = prevPinned
		h.cfg.PinnedBotsUpdatedAt = prevPinnedAt
		h.cfg.DefaultHarness = prevDefHarness
		h.cfg.DefaultHarnessUpdatedAt = prevDefHarnessAt
		h.cfg.CustomHarnesses = prevCustomHarnesses
		h.cfg.CustomHarnessesUpdatedAt = prevCustomHarnessesAt
		h.cfg.DefaultModel = prevDefModel
		h.cfg.DefaultModels = prevDefModels
		h.cfg.DefaultModelsUpdatedAt = prevDefModelsAt
		h.cfg.DesktopHarness = prevDeskHarness
		h.cfg.DesktopModel = prevDeskModel
		h.cfg.DesktopWorkerUpdatedAt = prevDeskWorkerAt
		h.cfg.SubagentHarness = prevSubHarness
		h.cfg.SubagentModel = prevSubModel
		h.cfg.SubagentWorkerUpdatedAt = prevSubWorkerAt
		if !settingsOnlyFast {
			h.cfg.Bots = prevBots
			if hasProjectUpdates {
				h.cfg.Projects = prevProjects
			}
		}
		h.cfg.Memory = prevMem
		h.cfg.BackgroundModel = prevBackgroundModel
		h.cfg.VoicePolishModel = prevVoicePolishModel
		h.cfg.VoiceASR = prevVoiceASR
		h.cfg.SessionContext = prevSessionCtx
		h.cfg.DefaultPermissionMode = prevDefPerm
		h.cfg.DefaultPermissionModeUpdatedAt = prevDefPermAt
		h.cfg.DefaultRunningSendMode = prevDefRunSend
		h.cfg.DefaultRunningSendModeUpdatedAt = prevDefRunSendAt
		h.cfg.CoordinatorCanApprove = prevCoordApprove
		h.cfg.CoordinatorCanApproveUpdatedAt = prevCoordApproveAt
		h.cfg.Mesh = prevMesh
		h.cfg.HTTP.DeviceTokens = prevDeviceTokens
		h.lanesMu.Unlock()
		return config.PortableApplyResult{}, nil, err
	}
	if !res.Changed {
		if settingsOnlyFast {
			cfgSnap = &config.HubConfig{ProjectRoot: h.cfg.ProjectRoot, SharedDir: h.cfg.SharedDir, PrimaryBotID: h.cfg.PrimaryBotID}
		} else {
			// prevProjects and prevBots are already fresh deep clones of the unchanged config.
			snapProjs := prevProjects
			if snapProjs == nil && len(h.cfg.Projects) > 0 {
				snapProjs = config.CloneProjects(h.cfg.Projects)
			}
			cfgSnap = &config.HubConfig{ProjectRoot: h.cfg.ProjectRoot, SharedDir: h.cfg.SharedDir, Projects: snapProjs, Bots: prevBots, PrimaryBotID: h.cfg.PrimaryBotID}
		}
		h.lanesMu.Unlock()
		if pendingInit && len(bundle.Bots) > 0 {
			h.clearPendingInitialMeshSync()
		}
		if bundle.MeshIdentity != nil && strings.TrimSpace(bundle.MeshIdentity.MeshID) != "" {
			if _, converged := h.ConvergeLegacyMeshID(bundle.MeshIdentity.MeshID, bundle.MeshIdentity.Explicit); converged {
				res.MeshIDConverged = true
			}
		}
		return res, cfgSnap, nil
	}
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	defHarnessChanged := prevDefHarness != h.cfg.DefaultHarness || prevDefHarnessAt != h.cfg.DefaultHarnessUpdatedAt
	customHarnessesChanged := !customHarnessesEqualHub(prevCustomHarnesses, h.cfg.CustomHarnesses) || prevCustomHarnessesAt != h.cfg.CustomHarnessesUpdatedAt
	if customHarnessesChanged {
		h.syncCustomHarnessesLocked()
	}
	defModelsChanged := prevDefModel != h.cfg.DefaultModel || !maps.Equal(prevDefModels, h.cfg.DefaultModels) || prevDefModelsAt != h.cfg.DefaultModelsUpdatedAt
	deskWorkerChanged := prevDeskHarness != h.cfg.DesktopHarness || prevDeskModel != h.cfg.DesktopModel || prevDeskWorkerAt != h.cfg.DesktopWorkerUpdatedAt
	subWorkerChanged := prevSubHarness != h.cfg.SubagentHarness || prevSubModel != h.cfg.SubagentModel || prevSubWorkerAt != h.cfg.SubagentWorkerUpdatedAt
	sessionCtxChanged := !sessionContextEqualHub(prevSessionCtx, h.cfg.SessionContext)
	defPermChanged := prevDefPerm != h.cfg.DefaultPermissionMode || prevDefPermAt != h.cfg.DefaultPermissionModeUpdatedAt
	defRunSendChanged := prevDefRunSend != h.cfg.DefaultRunningSendMode || prevDefRunSendAt != h.cfg.DefaultRunningSendModeUpdatedAt
	coordApproveChanged := !boolPtrEqualHub(prevCoordApprove, h.cfg.CoordinatorCanApprove) || prevCoordApproveAt != h.cfg.CoordinatorCanApproveUpdatedAt
	bgModelChanged := !backgroundModelEqualHub(prevBackgroundModel, h.cfg.BackgroundModel)
	voicePolishModelChanged := !backgroundModelEqualHub(prevVoicePolishModel, h.cfg.VoicePolishModel)
	voiceASRChanged := !voiceASREqualHub(prevVoiceASR, h.cfg.VoiceASR)
	projectsChanged := !settingsOnlyFast && hasProjectUpdates && !projectsSliceEqualHub(prevProjects, h.cfg.Projects)
	meshScheduleChanged := !meshConfigEqualHub(prevMesh, h.cfg.Mesh)
	primaryChanged := h.cfg.PrimaryBotID != prevPrimary
	type removedLane struct {
		botID string
		lane  *botLane
	}
	type laneWarmCancel struct {
		lane   *botLane
		reason string
	}
	var (
		removed                          []removedLane
		cancelWarmLanes                  []laneWarmCancel
		schedulesChangedBots             []string
		permChangedBots                  []string
		modelChangedBots                 []string
		addedSnaps, updatedSnaps         []botLaneSnapshot
		updatedSet                       map[string]bool
		cfgByID                          map[string]config.BotConfig
	)
	if settingsOnlyFast {
		if sessionCtxChanged || primaryChanged || defHarnessChanged || defModelsChanged {
			cfgBotByID := make(map[string]config.BotConfig, len(h.cfg.Bots))
			if defHarnessChanged || defModelsChanged {
				for _, cb := range h.cfg.Bots {
					cfgBotByID[cb.ID] = cb
				}
			}
			for _, id := range h.order {
				lane := h.lanes[id]
				if lane == nil {
					continue
				}
				needSnap := false
				if defHarnessChanged || defModelsChanged {
					if cb, ok := cfgBotByID[id]; ok {
						prevH, prevM := lane.bot.Harness, lane.bot.Model
						lane.bot.Harness, lane.bot.Model = cb.Harness, cb.Model
						harnessSwitched := strings.TrimSpace(prevH) != strings.TrimSpace(cb.Harness)
						modelSwitched := !harnessSwitched && !sameConfiguredModelIdentity(cb.Harness, prevM, cb.Model, cb.Env)
						if harnessSwitched || modelSwitched {
							lane.sessionGen.Add(1)
							reason := "model_changed"
							if harnessSwitched {
								reason = "harness_changed"
							}
							cancelWarmLanes = append(cancelWarmLanes, laneWarmCancel{lane: lane, reason: reason})
							modelChangedBots = append(modelChangedBots, id)
							needSnap = true
						} else if prevH != cb.Harness || prevM != cb.Model {
							needSnap = true
						}
					}
				}
				if sessionCtxChanged {
					nextSC := lane.bot.EffectiveSessionContext(h.cfg)
					if reason := preExpiryWarmSettingsCancelReason(prevEffectiveSCByID[id], nextSC, lane.bot.Harness); reason != "" {
						cancelWarmLanes = append(cancelWarmLanes, laneWarmCancel{lane: lane, reason: reason})
					}
					needSnap = true
				} else if primaryChanged && (id == prevPrimary || id == h.cfg.PrimaryBotID) {
					needSnap = true
				}
				if needSnap {
					updatedSnaps = append(updatedSnaps, h.snapshotLaneLocked(lane))
				}
			}
		}
	} else {
		updatedSet = make(map[string]bool, len(res.Updated))
		for _, id := range res.Updated {
			updatedSet[id] = true
		}
		cfgByID = make(map[string]config.BotConfig, len(h.cfg.Bots))
		for _, b := range h.cfg.Bots {
			cfgByID[b.ID] = b
		}
		for id, lane := range h.lanes {
			if _, exists := cfgByID[id]; !exists {
				delete(h.lanes, id)
				lane.beginStop(errTurnUserStopped)
				removed = append(removed, removedLane{botID: id, lane: lane})
			}
		}
		nextOrder := make([]string, 0, len(h.cfg.Bots))
		for i := range h.cfg.Bots {
			b := h.cfg.Bots[i]
			nextOrder = append(nextOrder, b.ID)
			if lane, exists := h.lanes[b.ID]; exists {
				lane.bot = b
				lane.enabledRoutines = buildEnabledRoutines(b.Schedules)
				if sessionCtxChanged || updatedSet[b.ID] {
					nextSC := lane.bot.EffectiveSessionContext(h.cfg)
					if reason := preExpiryWarmSettingsCancelReason(prevEffectiveSCByID[b.ID], nextSC, lane.bot.Harness); reason != "" {
						cancelWarmLanes = append(cancelWarmLanes, laneWarmCancel{lane: lane, reason: reason})
					}
				}
				inheritedRuntimeChanged := false
				if updatedSet[b.ID] || defHarnessChanged || defModelsChanged {
					if prevBot, hadPrev := prevBotsByID[b.ID]; hadPrev {
						if updatedSet[b.ID] {
							if !scheduleConfigsEqualHub(prevBot.Schedules, b.Schedules) {
								schedulesChangedBots = append(schedulesChangedBots, b.ID)
							}
							if prevBot.PermissionMode != b.PermissionMode || !boolPtrEqualHub(prevBot.AutoApprove, b.AutoApprove) {
								permChangedBots = append(permChangedBots, b.ID)
							}
						}
						harnessSwitched := strings.TrimSpace(prevBot.Harness) != strings.TrimSpace(b.Harness)
						modelSwitched := !harnessSwitched && !sameConfiguredModelIdentity(b.Harness, prevBot.Model, b.Model, b.Env)
						optsSwitched := !maps.Equal(prevBot.ModelOptions, b.ModelOptions)
						if harnessSwitched || modelSwitched || optsSwitched {
							lane.sessionGen.Add(1)
							inheritedRuntimeChanged = true
						}
						if harnessSwitched {
							cancelWarmLanes = append(cancelWarmLanes, laneWarmCancel{lane: lane, reason: "harness_changed"})
							modelChangedBots = append(modelChangedBots, b.ID)
						} else if modelSwitched {
							cancelWarmLanes = append(cancelWarmLanes, laneWarmCancel{lane: lane, reason: "model_changed"})
							modelChangedBots = append(modelChangedBots, b.ID)
						}
					}
				}
				needStatus := updatedSet[b.ID] || inheritedRuntimeChanged || sessionCtxChanged || (primaryChanged && (b.ID == prevPrimary || b.ID == h.cfg.PrimaryBotID))
				if needStatus {
					updatedSnaps = append(updatedSnaps, h.snapshotLaneLocked(lane))
				}
				continue
			}
			config.NormalizeBot(&b, h.cfg)
			h.cfg.Bots[i] = b
			cfgByID[b.ID] = b
			h.startLaneLocked(b)
			h.syncBotWorkspaceTokenLocked(&b)
			if lane := h.lanes[b.ID]; lane != nil {
				addedSnaps = append(addedSnaps, h.snapshotLaneLocked(lane))
			}
		}
		h.order = nextOrder
	}
	pinnedChanged, memChanged := !slices.Equal(prevPinned, h.cfg.PinnedBots) || prevPinnedAt != h.cfg.PinnedBotsUpdatedAt, !memoryConfigEqualHub(prevMem, h.cfg.Memory)
	var nextMemEngineCfg *config.MemoryConfig
	var nextDreamLabel string
	if memChanged || bgModelChanged {
		nextMemEngineCfg = cloneMemoryConfig(h.cfg.Memory)
		nextDreamLabel = formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil))
	}
	if settingsOnlyFast {
		cfgSnap = &config.HubConfig{ProjectRoot: h.cfg.ProjectRoot, SharedDir: h.cfg.SharedDir, PrimaryBotID: h.cfg.PrimaryBotID}
	} else {
		cfgSnap = &config.HubConfig{ProjectRoot: h.cfg.ProjectRoot, SharedDir: h.cfg.SharedDir, Projects: config.CloneProjects(h.cfg.Projects), Bots: cloneBotsSlice(h.cfg.Bots), PrimaryBotID: h.cfg.PrimaryBotID}
	}
	deviceTokensChanged := !config.DeviceTokensEqual(prevDeviceTokens, h.cfg.HTTP.DeviceTokens)
	h.lanesMu.Unlock()
	if deviceTokensChanged {
		h.rebuildMeshTrustSnapshot()
	}
	if bundle.MeshIdentity != nil && strings.TrimSpace(bundle.MeshIdentity.MeshID) != "" {
		if _, converged := h.ConvergeLegacyMeshID(bundle.MeshIdentity.MeshID, bundle.MeshIdentity.Explicit); converged {
			res.MeshIDConverged = true
		}
	}
	if res.Changed && strings.TrimSpace(cfgPath) != "" {
		persistOpts := opts
		persistOpts.SkipDiskPersist = true
		h.cfgPersist.enqueue(cfgPath, projectRoot, "", func(raw *config.HubConfig) error {
			return config.ApplyPortableToRawConfig(raw, bundle, persistOpts)
		})
	}
	needMetaUpdate := res.Changed && (len(res.Added) > 0 || len(res.Updated) > 0 || len(res.Deleted) > 0 || projectsChanged || primaryChanged || len(opts.SkipBots) > 0)
	if h.store != nil && needMetaUpdate {
		skippedSet := make(map[string]bool, len(res.SkippedBots))
		for _, id := range res.SkippedBots {
			skippedSet[id] = true
		}
		addedSet := make(map[string]bool, len(res.Added))
		for _, id := range res.Added {
			addedSet[id] = true
		}
		// Precompute bot, schedule, and project digests before acquiring store.portableMetaMu.
		botDigestByID := make(map[string]string, len(bundle.Bots))
		schedDigestsByBot := make(map[string][]precomputedScheduleDigest, len(res.Added)+len(res.Updated))
		for _, pb := range bundle.Bots {
			id := strings.TrimSpace(pb.ID)
			if id == "" {
				continue
			}
			if skippedSet[id] {
				if opts.SkipBots[id] {
					if curBot, ok := cfgByID[id]; ok {
						botDigestByID[id] = config.PortableBotDigest(curBot)
					}
				}
				continue
			}
			if pb.Deleted || (!addedSet[id] && !updatedSet[id]) {
				continue
			}
			if curBot, ok := cfgByID[id]; ok {
				botDigestByID[id] = config.PortableBotDigest(curBot)
				if len(curBot.Schedules) > 0 {
					sList := make([]precomputedScheduleDigest, 0, len(curBot.Schedules))
					for _, sc := range curBot.Schedules {
						if sid := sc.EffectiveID(); sid != "" {
							sList = append(sList, precomputedScheduleDigest{id: sid, digest: config.PortableScheduleDigest(sc)})
						}
					}
					schedDigestsByBot[id] = sList
				}
			}
		}
		projByID := make(map[string]project.ProjectConfig, len(cfgSnap.Projects))
		for _, p := range cfgSnap.Projects {
			projByID[strings.TrimSpace(p.ID)] = p
		}
		projDigestByID := make(map[string]string, len(bundle.Projects))
		for _, rp := range bundle.Projects {
			pid := strings.TrimSpace(rp.ID)
			if pid == "" || opts.SkipProjects[pid] {
				continue
			}
			if curProj, ok := projByID[pid]; ok {
				projDigestByID[pid] = config.PortableProjectDigest(curProj)
			}
		}
		applyMetaDelta := func(meta *state.PortableMetaState) error {
			if meta.Bots == nil {
				meta.Bots = make(map[string]state.PortableBotMeta)
			}
			if meta.Projects == nil {
				meta.Projects = make(map[string]state.PortableProjectMeta)
			}
			if cfgSnap.PrimaryBotID != prevPrimary && cfgSnap.PrimaryBotID != "" {
				meta.PrimaryBotID = cfgSnap.PrimaryBotID
				ts := state.NormalizeTimestampUTC(bundle.PrimaryBotUpdatedAt)
				ts = cmp.Or(ts, nowStr)
				meta.PrimaryBotUpdatedAt = ts
			}
			for _, pb := range bundle.Bots {
				id := strings.TrimSpace(pb.ID)
				if id == "" || skippedSet[id] {
					if opts.SkipBots[id] {
						if digest, ok := botDigestByID[id]; ok {
							bm := meta.Bots[id]
							bm.Deleted, bm.DeletedAt = false, ""
							bm.Digest = digest
							bm.UpdatedAt, bm.UpdatedBy = nowStr, selfHost
							meta.Bots[id] = bm
						}
					}
					continue
				}
				ts := state.NormalizeTimestampUTC(pb.UpdatedAt)
				ts = cmp.Or(ts, nowStr)
				by := strings.TrimSpace(pb.UpdatedBy)
				if by == "" {
					by = strings.TrimSpace(bundle.SourceHost)
				}
				if pb.Deleted {
					bm := meta.Bots[id]
					bm.Deleted, bm.DeletedAt, bm.UpdatedAt, bm.UpdatedBy, bm.Digest = true, ts, ts, by, ""
					meta.Bots[id] = bm
					continue
				}
				if !addedSet[id] && !updatedSet[id] {
					if len(pb.DeletedSchedules) > 0 {
						bm := meta.Bots[id]
						if bm.Schedules == nil {
							bm.Schedules = make(map[string]state.PortableScheduleMeta)
						}
						for _, sid := range pb.DeletedSchedules {
							sid = strings.TrimSpace(sid)
							if sid != "" {
								bm.Schedules[sid] = state.PortableScheduleMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: true, DeletedAt: ts}
							}
						}
						meta.Bots[id] = bm
					}
					continue
				}
				if digest, ok := botDigestByID[id]; ok {
					bm := meta.Bots[id]
					if bm.Schedules == nil {
						bm.Schedules = make(map[string]state.PortableScheduleMeta)
					}
					for _, sid := range pb.DeletedSchedules {
						sid = strings.TrimSpace(sid)
						if sid != "" {
							bm.Schedules[sid] = state.PortableScheduleMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: true, DeletedAt: ts}
						}
					}
					for _, sd := range schedDigestsByBot[id] {
						bm.Schedules[sd.id] = state.PortableScheduleMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: false, Digest: sd.digest}
					}
					bm.Deleted, bm.DeletedAt = false, ""
					bm.Digest = digest
					if opts.MergeBots[id] {
						bm.UpdatedAt, bm.UpdatedBy = nowStr, selfHost
					} else {
						bm.UpdatedAt, bm.UpdatedBy = ts, by
					}
					meta.Bots[id] = bm
				}
			}
			for _, rp := range bundle.Projects {
				pid := strings.TrimSpace(rp.ID)
				if pid == "" || opts.SkipProjects[pid] {
					continue
				}
				if curProj, ok := projByID[pid]; ok {
					ts := state.NormalizeTimestampUTC(curProj.UpdatedAt)
					ts = cmp.Or(ts, nowStr)
					pm := meta.Projects[pid]
					pm.Deleted, pm.DeletedAt = false, ""
					pm.Digest = projDigestByID[pid]
					pm.UpdatedAt, pm.UpdatedBy = ts, strings.TrimSpace(bundle.SourceHost)
					pm.UpdatedBy = cmp.Or(pm.UpdatedBy, selfHost)
					meta.Projects[pid] = pm
				}
			}
			for _, dp := range bundle.DeletedProjects {
				pid := strings.TrimSpace(dp.ID)
				if pid == "" || opts.SkipProjects[pid] {
					continue
				}
				if _, stillActive := projByID[pid]; stillActive {
					continue
				}
				ts := state.NormalizeTimestampUTC(dp.DeletedAt)
				ts = cmp.Or(ts, nowStr)
				by := strings.TrimSpace(dp.UpdatedBy)
				if by == "" {
					by = strings.TrimSpace(bundle.SourceHost)
				}
				meta.Projects[pid] = state.PortableProjectMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: true, DeletedAt: ts}
			}
			return nil
		}
		h.portableMetaMu.Lock()
		canFastApply := h.portableMetaHasBase
		var expectedGen uint64
		if canFastApply {
			_ = applyMetaDelta(&h.portableMetaCached)
			h.setPortableMetaCacheLocked(h.portableMetaCached)
			expectedGen = h.portableMetaGen
		}
		h.portableMetaMu.Unlock()
		persistMeta := func() {
			if updatedMeta, merr := h.store.UpdatePortableMeta(applyMetaDelta); merr == nil {
				h.portableMetaMu.Lock()
				if !canFastApply || h.portableMetaGen == expectedGen {
					h.setPortableMetaCacheLocked(updatedMeta)
				}
				h.portableMetaMu.Unlock()
			}
		}
		if canFastApply {
			if !h.GoBackground(persistMeta) {
				persistMeta()
			}
		} else {
			persistMeta()
		}
	}
	if pendingInit && len(bundle.Bots) > 0 {
		h.clearPendingInitialMeshSync()
	}
	for _, rem := range removed {
		rem.lane.beginStop(errTurnUserStopped)
		h.cancelIsolatedByBot(rem.botID)
		h.cancelTasksByBot(rem.botID)
		if h.desktop != nil {
			h.desktop.CancelTakeoversByBot(rem.botID)
		}
		h.CancelApprovalsByBot(rem.botID)
		h.CancelQuestionsByBot(rem.botID)
		h.CancelSecretsByBot(rem.botID)
		h.clearSessionAllow(rem.botID)
		h.RevokeBotToken(rem.botID)
		if pool := h.PeekLocalDesktopPool(); pool != nil {
			pool.RemoveSlot(rem.botID)
		}
		rem.lane.waitStopped()
		h.InvalidateBotStatusCache(rem.botID)
		h.InvalidateBotCommandsCache(rem.botID)
		h.stageMu.Lock()
		delete(h.latestStages, rem.botID)
		if h.stageGen == nil {
			h.stageGen = make(map[string]uint64)
		}
		h.stageGen[rem.botID]++
		h.stageMu.Unlock()
		h.broadcast(Event{Type: "bot_deleted", BotID: rem.botID, Payload: map[string]any{"id": rem.botID}})
	}
	for _, item := range cancelWarmLanes {
		h.cancelPreExpiryWarmTimer(item.lane, item.reason)
	}
	for _, id := range permChangedBots {
		h.CancelApprovalsByBot(id)
		h.clearSessionAllow(id)
	}
	if h.store != nil && len(modelChangedBots) > 0 {
		idsCopy := modelChangedBots
		h.GoBackground(func() {
			_ = h.store.InvalidateActiveSessionModelContextBatch(idsCopy)
		})
	}
	if customHarnessesChanged {
		harness.InvalidateDetectCache()
	}
	if res.Changed && (pinnedChanged || primaryChanged || defHarnessChanged || customHarnessesChanged || defModelsChanged || deskWorkerChanged || subWorkerChanged || sessionCtxChanged || defPermChanged || defRunSendChanged || coordApproveChanged || memChanged || bgModelChanged || voicePolishModelChanged || voiceASRChanged) {
		h.broadcast(Event{Type: "settings_changed"})
	}
	hasSubs := h.hasActiveSubscribers()
	needUpdatedBroadcast := hasSubs || !settingsOnlyFast
	totalStatusBuilds := len(addedSnaps)
	if needUpdatedBroadcast {
		totalStatusBuilds += len(updatedSnaps)
	}
	var activeCounts map[string]int
	if totalStatusBuilds > 1 {
		activeCounts = h.activeTaskCountsByBot()
	}
	for _, snap := range addedSnaps {
		h.InvalidateBotStatusCache(snap.bot.ID)
		h.InvalidateBotCommandsCache(snap.bot.ID)
		var st BotStatus
		if activeCounts != nil {
			st = h.buildBotStatusWithActiveCount(snap, activeCounts[snap.bot.ID])
		} else {
			st = h.buildBotStatus(snap)
		}
		h.broadcast(Event{Type: "bot_created", BotID: st.ID, Payload: st})
	}
	for _, snap := range updatedSnaps {
		h.InvalidateBotStatusCache(snap.bot.ID)
		h.InvalidateBotCommandsCache(snap.bot.ID)
		if needUpdatedBroadcast {
			var st BotStatus
			if activeCounts != nil {
				st = h.buildBotStatusWithActiveCount(snap, activeCounts[snap.bot.ID])
			} else {
				st = h.buildBotStatus(snap)
			}
			h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
		}
	}
	for _, id := range schedulesChangedBots {
		h.broadcast(Event{Type: "routine_updated", BotID: id, Payload: map[string]any{"botId": id}})
	}
	if res.Changed {
		if memChanged || bgModelChanged {
			if h.memory != nil {
				h.memory.UpdateConfig(buildMemoryEngineConfigWithDreamLabel(nextMemEngineCfg, "", nextDreamLabel))
				if memChanged {
					h.maybeKickMeshBackgroundEmbed()
				}
			}
			if memChanged && nextMemEngineCfg != nil && nextMemEngineCfg.Embedding != nil && nextMemEngineCfg.Embedding.UpdatedAt != "" {
				embCopy := *nextMemEngineCfg.Embedding
				if !h.GoBackground(func() { h.recordMeshEmbeddingPolicyToEventLog(&embCopy) }) {
					h.recordMeshEmbeddingPolicyToEventLog(&embCopy)
				}
			}
		}
		if projectsChanged {
			h.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"action": "synced"}})
			h.wakeProjectSyncLoop()
		}
		if bundle.MeshSchedule != nil && cfgSnap != nil {
			sched := h.MeshDeviceScheduleSnapshot()
			if !h.GoBackground(func() { h.recordMeshScheduleToEventLog(sched) }) {
				h.recordMeshScheduleToEventLog(sched)
			}
			if meshScheduleChanged {
				h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": selfHost, "deviceOrder": sched.DeviceOrder, "onDemandDevices": sched.OnDemandDevices})
			}
		} else if meshScheduleChanged {
			sched := h.MeshDeviceScheduleSnapshot()
			h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": selfHost, "deviceOrder": sched.DeviceOrder, "onDemandDevices": sched.OnDemandDevices})
		}
		if len(schedulesChangedBots) > 0 || len(res.Added) > 0 || len(removed) > 0 || memChanged || bgModelChanged {
			h.notifySchedulesChanged()
		}
		if !skipAutoSnapshot {
			actor := strings.TrimSpace(bundle.SourceHost)
			if actor == "" {
				actor = "peer"
			}
			h.ScheduleConfigSnapshot("sync", actor, summarizePortableApplyResult(res))
		}
	}
	return res, cfgSnap, nil
}
func (h *Hub) SyncAutoConfig() (enabled bool, intervalSec int) {
	if h == nil {
		return false, 0
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return false, 0
	}
	if h.cfg.Sync == nil {
		return true, 0
	}
	return h.cfg.Sync.AutoSyncEnabled(), h.cfg.Sync.IntervalSec
}
func (h *Hub) ClusterSyncSnapshot() (priority int, peers []config.SyncPeerConfig, peerURL string, peerToken string) {
	priority = 10
	if h == nil {
		return priority, nil, "", ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil || h.cfg.Sync == nil {
		return priority, nil, "", ""
	}
	sc := h.cfg.Sync
	priority = sc.EffectivePriority()
	if len(sc.Peers) > 0 {
		peers = make([]config.SyncPeerConfig, len(sc.Peers))
		copy(peers, sc.Peers)
	}
	return priority, peers, sc.PeerURL, sc.PeerToken
}
func (h *Hub) persistSyncConfigLocked(cfg *config.HubConfig, mutateRaw func(sc *config.SyncConfig)) error {
	if cfg == nil || strings.TrimSpace(cfg.ConfigPath) == "" {
		return nil
	}
	err := h.cfgPersist.updateRawSync(
		cfg,
		func(raw *config.HubConfig) error {
			if raw.Sync == nil {
				raw.Sync = &config.SyncConfig{}
			}
			mutateRaw(raw.Sync)
			return nil
		},
	)
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		_, saveErr := config.SaveLocal(cfg)
		return saveErr
	}
	return err
}
func (h *Hub) UpdateClusterPeerURL(peerID, nextURL string) bool {
	if h == nil || h.cfg == nil {
		return false
	}
	peerID = strings.TrimSpace(peerID)
	nextURL = strings.TrimRight(strings.TrimSpace(nextURL), "/")
	if peerID == "" || nextURL == "" {
		return false
	}
	changed := false
	apply := func(sc *config.SyncConfig) {
		for i := range sc.Peers {
			if strings.EqualFold(strings.TrimSpace(sc.Peers[i].ID), peerID) {
				if strings.TrimRight(strings.TrimSpace(sc.Peers[i].URL), "/") != nextURL {
					sc.Peers[i].URL = nextURL
					changed = true
				}
				return
			}
		}
	}
	h.lanesMu.Lock()
	if h.cfg.Sync == nil {
		h.lanesMu.Unlock()
		return false
	}
	prevSync := cloneSyncConfig(h.cfg.Sync)
	apply(h.cfg.Sync)
	if !changed {
		h.lanesMu.Unlock()
		return false
	}
	if err := h.persistSyncConfigLocked(h.cfg, apply); err != nil {
		h.cfg.Sync = prevSync
		h.lanesMu.Unlock()
		return false
	}
	h.lanesMu.Unlock()
	return true
}
func (h *Hub) UpsertClusterPeer(peer config.SyncPeerConfig) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	peer.ID, peer.Label, peer.URL, peer.Token = strings.TrimSpace(peer.ID), strings.TrimSpace(peer.Label), strings.TrimRight(strings.TrimSpace(peer.URL), "/"), strings.TrimSpace(peer.Token)
	if peer.URL == "" {
		return errors.New("peer url is required")
	}
	peer.ID = cmp.Or(peer.ID, peer.Label)
	peer.ID = cmp.Or(peer.ID, peer.URL)
	peer.Label = cmp.Or(peer.Label, peer.ID)
	if peer.Priority <= 0 {
		peer.Priority = 20
	}
	apply := func(sc *config.SyncConfig) {
		replaced := false
		for i := range sc.Peers {
			curID := strings.TrimSpace(sc.Peers[i].ID)
			if curURL := strings.TrimRight(strings.TrimSpace(sc.Peers[i].URL), "/"); (curID != "" && curID == peer.ID) || (curURL != "" && strings.EqualFold(curURL, peer.URL)) {
				if peer.Token == "" {
					peer.Token = sc.Peers[i].Token
				}
				sc.Peers[i] = peer
				replaced = true
				break
			}
		}
		if !replaced {
			sc.Peers = append(sc.Peers, peer)
		}
	}
	h.lanesMu.Lock()
	prevSync := cloneSyncConfig(h.cfg.Sync)
	if h.cfg.Sync == nil {
		h.cfg.Sync = &config.SyncConfig{}
	}
	apply(h.cfg.Sync)
	if err := h.persistSyncConfigLocked(h.cfg, apply); err != nil {
		h.cfg.Sync = prevSync
		h.lanesMu.Unlock()
		return fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	return nil
}
func rewriteMeshPeerURLAddr(rawURL string, peerID mesh.PeerID, newAddr string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return rawURL, false
	}
	clean, frag, hasFrag := strings.Cut(trimmed, "#")
	clean = strings.TrimRight(strings.TrimSpace(clean), "/")
	if !mesh.IsMeshURL(clean) {
		return rawURL, false
	}
	parsed, err := mesh.ParsePeerTargetFull(clean)
	if err != nil || parsed.Peer == nil || *parsed.Peer != peerID {
		return rawURL, false
	}
	if strings.EqualFold(strings.TrimSpace(parsed.Addr), newAddr) {
		return rawURL, false
	}
	newHost, _, err := net.SplitHostPort(newAddr)
	if err != nil {
		return rawURL, false
	}
	newHostTrimmed := strings.Trim(newHost, "[]")
	if idx := strings.Index(newHostTrimmed, "%25"); idx >= 0 {
		newHostTrimmed = newHostTrimmed[:idx] + "%" + newHostTrimmed[idx+3:]
	}
	newIP, newIPErr := netip.ParseAddr(newHostTrimmed)
	if newIPErr == nil && (newIP.IsUnspecified() || newIP.IsLinkLocalUnicast() || newIP.IsLinkLocalMulticast()) {
		return rawURL, false
	}
	if oldHost, _, oerr := net.SplitHostPort(parsed.Addr); oerr == nil {
		oldHostTrimmed := strings.Trim(oldHost, "[]")
		if idx := strings.Index(oldHostTrimmed, "%25"); idx >= 0 {
			oldHostTrimmed = oldHostTrimmed[:idx] + "%" + oldHostTrimmed[idx+3:]
		}
		oldIP, oldIPErr := netip.ParseAddr(oldHostTrimmed)
		if newIPErr == nil && newIP.IsLoopback() && (oldIPErr != nil || !oldIP.IsLoopback()) {
			return rawURL, false
		}
	}
	rebuilt := mesh.FormatPeerLinkWithOptions(*parsed.Peer, newAddr, mesh.PeerLinkOptions{Relay: parsed.Relay, TailcatAddr: parsed.TailcatAddr})
	if hasFrag {
		rebuilt += "#" + frag
	}
	if rebuilt == trimmed {
		return rawURL, false
	}
	return rebuilt, true
}
func (h *Hub) RefreshPeerMeshEndpoint(hostID string, peerID mesh.PeerID, newAddr string) bool {
	if h == nil || h.cfg == nil || peerID.IsZero() {
		return false
	}
	addr := strings.TrimSpace(newAddr)
	if host, port, err := net.SplitHostPort(addr); err != nil || strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return false
	}
	wantHostID := strings.TrimSpace(hostID)
	apply := func(sc *config.SyncConfig) bool {
		if sc == nil {
			return false
		}
		changed := false
		for i := range sc.Peers {
			if wantHostID != "" {
				curID := strings.TrimSpace(sc.Peers[i].ID)
				if curID != "" && !strings.EqualFold(curID, wantHostID) {
					if _, ok := rewriteMeshPeerURLAddr(sc.Peers[i].URL, peerID, addr); !ok {
						continue
					}
				}
			}
			if nextURL, ok := rewriteMeshPeerURLAddr(sc.Peers[i].URL, peerID, addr); ok {
				sc.Peers[i].URL = nextURL
				changed = true
			}
		}
		if nextURL, ok := rewriteMeshPeerURLAddr(sc.PeerURL, peerID, addr); ok {
			sc.PeerURL = nextURL
			changed = true
		}
		return changed
	}
	h.lanesMu.Lock()
	if h.cfg == nil || h.cfg.Sync == nil {
		h.lanesMu.Unlock()
		return false
	}
	prevSync := cloneSyncConfig(h.cfg.Sync)
	if !apply(h.cfg.Sync) {
		h.lanesMu.Unlock()
		return false
	}
	if err := h.persistSyncConfigLocked(h.cfg, func(sc *config.SyncConfig) { _ = apply(sc) }); err != nil {
		h.cfg.Sync = prevSync
		h.lanesMu.Unlock()
		return false
	}
	h.lanesMu.Unlock()
	return true
}
func (h *Hub) RenameLocalBotForJoin(oldID, newID string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	oldID, newID = strings.TrimSpace(oldID), strings.TrimSpace(newID)
	if oldID == "" || newID == "" || oldID == newID {
		return errors.New("distinct oldId and newId are required")
	}
	if !isValidJoinBotID(newID) {
		return fmt.Errorf("invalid bot id %q", newID)
	}
	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return ErrHubClosed
	}
	oldLane, exists := h.lanes[oldID]
	if !exists {
		h.lanesMu.Unlock()
		return fmt.Errorf("bot %q not found: %w", oldID, ErrBotNotFound)
	}
	if _, conflict := h.lanes[newID]; conflict {
		h.lanesMu.Unlock()
		return fmt.Errorf("bot %q already exists", newID)
	}
	oldBot := oldLane.bot
	oldWS, newWS := oldBot.Workspace, filepath.Join(h.cfg.ProjectRoot, "workspaces", newID)
	if h.cfg.ProjectRoot == "" {
		newWS = "./workspaces/" + newID
	}
	renamed := oldBot
	renamed.ID, renamed.Workspace = newID, newWS
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				for i := range raw.Bots {
					if raw.Bots[i].ID == oldID {
						raw.Bots[i].ID = newID
						raw.Bots[i].Workspace = "./workspaces/" + newID
						return nil
					}
				}
				return fmt.Errorf("bot %q not found in config", oldID)
			},
		); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	if oldWS != "" && newWS != "" && oldWS != newWS {
		if _, err := os.Stat(oldWS); err == nil {
			if _, dstErr := os.Stat(newWS); os.IsNotExist(dstErr) {
				_ = os.MkdirAll(filepath.Dir(newWS), 0o755)
				_ = os.Rename(oldWS, newWS)
			}
		}
	}
	delete(h.lanes, oldID)
	oldLane.beginStop(errTurnUserStopped)
	for i := range h.cfg.Bots {
		if h.cfg.Bots[i].ID == oldID {
			config.NormalizeBot(&renamed, h.cfg)
			h.cfg.Bots[i] = renamed
			break
		}
	}
	for i := range h.order {
		if h.order[i] == oldID {
			h.order[i] = newID
			break
		}
	}
	h.startLaneLocked(renamed)
	h.syncBotWorkspaceTokenLocked(&renamed)
	newSnap := h.snapshotLaneLocked(h.lanes[newID])
	h.lanesMu.Unlock()
	h.RevokeBotToken(oldID)
	oldLane.waitStopped()
	if h.store != nil {
		_ = h.store.ReassignBotData(oldID, newID)
		nowStr, hostID := time.Now().UTC().Format(state.FixedWidthUTCFormat), h.HostID()
		_, _ = h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			prev := meta.Bots[oldID]
			meta.Bots[oldID] = state.PortableBotMeta{Deleted: true, DeletedAt: nowStr, UpdatedAt: nowStr, UpdatedBy: hostID}
			prev.Deleted, prev.DeletedAt = false, ""
			prev.Digest = config.PortableBotDigest(renamed)
			prev.UpdatedAt, prev.UpdatedBy = nowStr, hostID
			meta.Bots[newID] = prev
			return nil
		})
	}
	if evLog := h.EventLog(); evLog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if cur, ok, gerr := evLog.GetEntity(ctx, eventlog.EntityTypeBot, oldID); gerr == nil && ok && !cur.Deleted {
			if payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: oldID, OriginHost: h.HostID(), Deleted: true}); perr == nil {
				_, _ = evLog.AppendLocal(ctx, "bot:"+oldID, "bot.deleted", payload)
			}
		}
		cancel()
	}
	h.InvalidateBotStatusCache(oldID)
	h.InvalidateBotStatusCache(newID)
	h.InvalidateBotCommandsCache(oldID)
	h.InvalidateBotCommandsCache(newID)
	st := h.buildBotStatus(newSnap)
	h.broadcast(Event{Type: "bot_deleted", BotID: oldID, Payload: map[string]any{"id": oldID}})
	h.broadcast(Event{Type: "bot_created", BotID: newID, Payload: st})
	h.notifySchedulesChanged()
	return nil
}
func (h *Hub) RenameLocalProjectForJoin(oldID, newID string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	oldID, newID = strings.TrimSpace(oldID), strings.TrimSpace(newID)
	if oldID == "" || newID == "" || oldID == newID {
		return errors.New("distinct oldId and newId are required")
	}
	if err := project.ValidateProjectID(newID); err != nil {
		return err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	h.lanesMu.Lock()
	defer h.lanesMu.Unlock()
	if h.isClosed() {
		return ErrHubClosed
	}
	oldIdx := -1
	for i, p := range h.cfg.Projects {
		if p.ID == newID {
			return fmt.Errorf("project %q already exists", newID)
		}
		if p.ID == oldID {
			oldIdx = i
		}
	}
	if oldIdx < 0 {
		return fmt.Errorf("project %q not found", oldID)
	}
	prevProjects := config.CloneProjects(h.cfg.Projects)
	h.cfg.Projects[oldIdx].ID = newID
	h.cfg.Projects[oldIdx].UpdatedAt = nowStr
	renamed := config.CloneProjectConfig(h.cfg.Projects[oldIdx])
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				for i := range raw.Projects {
					if raw.Projects[i].ID == oldID {
						raw.Projects[i].ID = newID
						raw.Projects[i].UpdatedAt = nowStr
						return nil
					}
				}
				return nil
			},
		); err != nil {
			h.cfg.Projects = prevProjects
			return fmt.Errorf("save config: %w", err)
		}
	}
	if h.store != nil {
		hostID, ts := h.HostID(), time.Now().UTC().Format(state.FixedWidthUTCFormat)
		_, _ = h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			prev := meta.Projects[oldID]
			meta.Projects[oldID] = state.PortableProjectMeta{Deleted: true, DeletedAt: ts, UpdatedAt: ts, UpdatedBy: hostID}
			prev.Deleted, prev.DeletedAt = false, ""
			prev.Digest = config.PortableProjectDigest(renamed)
			prev.UpdatedAt, prev.UpdatedBy = ts, hostID
			meta.Projects[newID] = prev
			return nil
		})
	}
	if evLog := h.EventLog(); evLog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if cur, ok, gerr := evLog.GetEntity(ctx, eventlog.EntityTypeProject, oldID); gerr == nil && ok && !cur.Deleted {
			if payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: oldID, OriginHost: h.HostID(), Deleted: true}); perr == nil {
				_, _ = evLog.AppendLocal(ctx, "project:"+oldID, "project.deleted", payload)
			}
		}
		cancel()
	}
	return nil
}
func (h *Hub) ReorderClusterHosts(selfHostID string, hostIDs []string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	rankByID := make(map[string]int, len(hostIDs))
	for i, raw := range hostIDs {
		if id := strings.TrimSpace(raw); id != "" {
			rankByID[id] = (i + 1) * 10
		}
	}
	apply := func(sc *config.SyncConfig) {
		if prio, ok := rankByID[selfHostID]; ok {
			sc.Priority = prio
		}
		for i := range sc.Peers {
			id := strings.TrimSpace(sc.Peers[i].ID)
			if id == "" {
				id = strings.TrimSpace(sc.Peers[i].Label)
			}
			if prio, ok := rankByID[id]; ok {
				sc.Peers[i].Priority = prio
			}
		}
	}
	h.lanesMu.Lock()
	prevSync := cloneSyncConfig(h.cfg.Sync)
	if h.cfg.Sync == nil {
		h.cfg.Sync = &config.SyncConfig{}
	}
	apply(h.cfg.Sync)
	if err := h.persistSyncConfigLocked(h.cfg, apply); err != nil {
		h.cfg.Sync = prevSync
		h.lanesMu.Unlock()
		return fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	return nil
}
func (h *Hub) RemoveClusterHost(targetID string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	targetID = strings.TrimSpace(targetID)
	apply := func(sc *config.SyncConfig) {
		kept := make([]config.SyncPeerConfig, 0, len(sc.Peers))
		for _, p := range sc.Peers {
			id := strings.TrimSpace(p.ID)
			if id == "" {
				id = strings.TrimSpace(p.Label)
			}
			if id == targetID {
				continue
			}
			kept = append(kept, p)
		}
		sc.Peers = kept
		if targetID == "peer" && len(kept) == 0 {
			sc.PeerURL, sc.PeerToken = "", ""
		}
	}
	h.lanesMu.Lock()
	if h.cfg.Sync != nil {
		prevSync := cloneSyncConfig(h.cfg.Sync)
		apply(h.cfg.Sync)
		if err := h.persistSyncConfigLocked(h.cfg, apply); err != nil {
			h.cfg.Sync = prevSync
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	h.lanesMu.Unlock()
	if err := h.RemoveDeviceFromMeshSchedule(targetID); err != nil {
		return err
	}
	return nil
}
