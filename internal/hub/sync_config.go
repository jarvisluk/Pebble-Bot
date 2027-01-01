package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/mesh"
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
			!stringSliceStrictEqualHub(x.EnvRefs, y.EnvRefs) ||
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
		cm := config.PortableBotMeta{
			UpdatedAt:      bm.UpdatedAt,
			UpdatedBy:      bm.UpdatedBy,
			Deleted:        bm.Deleted,
			FieldUpdatedAt: maps.Clone(bm.FieldUpdatedAt),
		}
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
	id           string
	digest       string
	fieldDigests map[string]string
	schedules    []precomputedScheduleDigest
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
			id:           id,
			digest:       config.PortableBotDigest(b),
			fieldDigests: config.PortableBotFieldDigests(b),
			schedules:    scheds,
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
			// Never let a slower, older concurrent snapshot regress a newer metadata revision.
			if existed && !prev.Deleted && prev.UpdatedAt != "" && prev.UpdatedAt > nowStr {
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
				baseTS := prev.UpdatedAt
				if !existed || prev.Deleted {
					baseTS = botTS
				}
				prev.FieldDigests, prev.FieldUpdatedAt, _ = config.ReconcileFieldMeta(prev.FieldDigests, prev.FieldUpdatedAt, bd.fieldDigests, baseTS, botTS)
				prev.Deleted, prev.DeletedAt, prev.Digest, prev.UpdatedAt, prev.UpdatedBy = false, "", bd.digest, botTS, hostID
			} else if len(prev.FieldDigests) == 0 && len(bd.fieldDigests) > 0 {
				prev.FieldDigests, prev.FieldUpdatedAt, _ = config.ReconcileFieldMeta(prev.FieldDigests, prev.FieldUpdatedAt, bd.fieldDigests, prev.UpdatedAt, prev.UpdatedAt)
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
			if existed && !prev.Deleted && prev.UpdatedAt != "" && prev.UpdatedAt > nowStr {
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
		if !existed || prev.Deleted || prev.Digest != bd.digest || (len(prev.FieldDigests) == 0 && len(bd.fieldDigests) > 0) {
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
	h.portableMetaGen.Add(1)
	h.portableEntitiesDirty.Store(false)
	return portableMetaConverted{
		state:               st,
		botMeta:             botMeta,
		projMeta:            projMeta,
		primaryBotUpdatedAt: strings.TrimSpace(st.PrimaryBotUpdatedAt),
	}
}

func (h *Hub) getOrReconcilePortableMetaConverted(bots []config.BotConfig, projects []project.ProjectConfig, hostID string, now time.Time) portableMetaConverted {
	return h.getOrReconcilePortableMetaConvertedWithGen(bots, projects, hostID, now, h.portableMetaGen.Load())
}

func (h *Hub) getOrReconcilePortableMetaConvertedWithGen(bots []config.BotConfig, projects []project.ProjectConfig, hostID string, now time.Time, snapGen uint64) portableMetaConverted {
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
			if !h.portableMetaHasBase || h.portableMetaGen.Load() == snapGen {
				snap = h.setPortableMetaCacheLocked(st)
			} else {
				snap = portableMetaConverted{
					state:               st,
					botMeta:             stateMetaToConfigMeta(st),
					projMeta:            stateProjectMetaToConfigMeta(st),
					primaryBotUpdatedAt: strings.TrimSpace(st.PrimaryBotUpdatedAt),
				}
			}
			h.portableMetaMu.Unlock()
		}
	} else {
		st := reconcilePortableMetaInStoreWithDigests(h.store, botDigests, projDigests, hostID, now)
		h.portableMetaMu.Lock()
		if !h.portableMetaHasBase || h.portableMetaGen.Load() == snapGen {
			snap = h.setPortableMetaCacheLocked(st)
		} else {
			snap = portableMetaConverted{
				state:               st,
				botMeta:             stateMetaToConfigMeta(st),
				projMeta:            stateProjectMetaToConfigMeta(st),
				primaryBotUpdatedAt: strings.TrimSpace(st.PrimaryBotUpdatedAt),
			}
		}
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
	h.portableMetaGen.Add(1)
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
	snapGen := h.portableMetaGen.Load()
	now := time.Now()
	h.lanesMu.RUnlock()
	reconcileBots := bots
	if h.isPendingInitialMeshSync() && len(bots) == 1 && config.IsUnmodifiedStarterBot(bots[0]) && !scope.allowBot(bots[0].ID) {
		reconcileBots = nil
	}
	st := reconcilePortableMetaInStoreScoped(h.store, reconcileBots, projects, h.HostID(), now, scope)
	h.portableMetaMu.Lock()
	if !h.portableMetaHasBase || h.portableMetaGen.Load() == snapGen {
		h.setPortableMetaCacheLocked(st)
	}
	h.portableMetaMu.Unlock()
	h.reconcileCurrentSettingsFieldMeta(time.Now())
	h.InvalidateAppliedPortableHashes()
}

// SyncSingleBotPortableMeta updates portable metadata in-memory immediately
// (so fast peer push sees the fresh timestamp without waiting for SQLite),
// invokes onCacheReady if non-nil, and persists the single-bot delta to SQLite
// without cloning or hashing the rest of the fleet.
func (h *Hub) SyncSingleBotPortableMeta(botID string) {
	h.syncSingleBotPortableMetaWithNotify(botID, nil)
}

func (h *Hub) syncSingleBotPortableMetaWithNotify(botID string, onCacheReady func()) {
	h.syncSingleBotPortableMetaMode(botID, onCacheReady, false)
}

func (h *Hub) syncSingleBotPortableMetaInMemoryAndPersistAsync(botID string, onCacheReady func()) {
	h.syncSingleBotPortableMetaMode(botID, onCacheReady, true)
}

func (h *Hub) syncSingleBotPortableMetaMode(botID string, onCacheReady func(), asyncPersist bool) {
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
		if asyncPersist {
			h.markPortableEntitiesDirty()
			h.GoBackground(func() {
				h.SyncPortableMetaSnapshot()
				if onCacheReady != nil {
					onCacheReady()
				}
			})
			return
		}
		h.SyncPortableMetaSnapshot()
		if onCacheReady != nil {
			onCacheReady()
		}
		return
	}
	hostID := strings.TrimSpace(h.HostID())
	digest := config.PortableBotDigest(bot)
	fieldDigests := config.PortableBotFieldDigests(bot)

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
			baseTS := prev.UpdatedAt
			if !existed || prev.Deleted {
				baseTS = nowStr
			}
			prev.FieldDigests, prev.FieldUpdatedAt, _ = config.ReconcileFieldMeta(prev.FieldDigests, prev.FieldUpdatedAt, fieldDigests, baseTS, nowStr)
			prev.Deleted, prev.DeletedAt, prev.Digest, prev.UpdatedAt, prev.UpdatedBy = false, "", digest, nowStr, hostID
		} else if len(prev.FieldDigests) == 0 && len(fieldDigests) > 0 {
			prev.FieldDigests, prev.FieldUpdatedAt, _ = config.ReconcileFieldMeta(prev.FieldDigests, prev.FieldUpdatedAt, fieldDigests, prev.UpdatedAt, nowStr)
		}
		meta.Bots[id] = prev
	}

	// Update in-memory portableMeta cache synchronously so any immediate export
	// or fast peer push observes fresh per-field timestamps without race windows.
	h.portableMetaMu.Lock()
	canFastApply := h.portableMetaHasBase
	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	if prev, ok := h.portableMetaCached.Bots[id]; ok && prev.UpdatedAt != "" && nowStr <= prev.UpdatedAt {
		if prevT, err := time.Parse(state.FixedWidthUTCFormat, prev.UpdatedAt); err == nil {
			nowStr = prevT.Add(time.Nanosecond).UTC().Format(state.FixedWidthUTCFormat)
		}
	}
	applyToMeta(&h.portableMetaCached, nowStr)
	var snapBot state.PortableBotMeta
	if canFastApply {
		curBot := h.portableMetaCached.Bots[id]
		snapBot = curBot
		snapBot.Schedules = maps.Clone(curBot.Schedules)
		snapBot.FieldDigests = maps.Clone(curBot.FieldDigests)
		snapBot.FieldUpdatedAt = maps.Clone(curBot.FieldUpdatedAt)
	}
	h.setPortableMetaCacheLocked(h.portableMetaCached)
	expectedGen := h.portableMetaGen.Load()
	h.portableMetaMu.Unlock()
	h.InvalidateAppliedPortableHashes()

	persistFn := func() {
		if onCacheReady != nil {
			onCacheReady()
		}
		st, err := h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			if canFastApply {
				if meta.Bots == nil {
					meta.Bots = make(map[string]state.PortableBotMeta)
				}
				if cur, ok := meta.Bots[id]; ok && !cur.Deleted && cur.UpdatedAt != "" && cur.UpdatedAt > snapBot.UpdatedAt {
					return nil
				}
				cp := snapBot
				cp.Schedules = maps.Clone(snapBot.Schedules)
				cp.FieldDigests = maps.Clone(snapBot.FieldDigests)
				cp.FieldUpdatedAt = maps.Clone(snapBot.FieldUpdatedAt)
				meta.Bots[id] = cp
				return nil
			}
			applyToMeta(meta, nowStr)
			return nil
		})
		if err == nil && !canFastApply {
			h.portableMetaMu.Lock()
			if h.portableMetaGen.Load() == expectedGen {
				h.setPortableMetaCacheLocked(st)
			}
			h.portableMetaMu.Unlock()
		}
	}
	if asyncPersist {
		h.GoBackground(persistFn)
		return
	}
	persistFn()
}
func (h *Hub) RecordProjectDeletionTombstone(projectID string) {
	if h == nil || h.store == nil {
		return
	}
	_ = h.store.RecordProjectTombstone(projectID, h.HostID(), time.Now())
	h.invalidatePortableMetaCache()
}
func (h *Hub) RecordBotDeletionTombstone(botID string) {
	if h == nil || h.store == nil {
		return
	}
	_ = h.store.RecordBotTombstone(botID, h.HostID(), time.Now())
	h.invalidatePortableMetaCache()
}
func (h *Hub) RecordScheduleDeletionTombstone(botID, routineID string) {
	if h == nil || h.store == nil {
		return
	}
	_ = h.store.RecordScheduleTombstone(botID, routineID, h.HostID(), time.Now())
	h.invalidatePortableMetaCache()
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
		DefaultHarnessUpdatedAt:         h.cfg.DefaultHarnessUpdatedAt,
		CustomHarnesses:                 config.CloneCustomHarnesses(h.cfg.CustomHarnesses),
		CustomHarnessesUpdatedAt:        h.cfg.CustomHarnessesUpdatedAt,
		DefaultModel:                    h.cfg.DefaultModel,
		DefaultModels:                   maps.Clone(h.cfg.DefaultModels),
		DefaultModelsUpdatedAt:          h.cfg.DefaultModelsUpdatedAt,
		DefaultPermissionMode:           h.cfg.DefaultPermissionMode,
		DefaultPermissionModeUpdatedAt:  h.cfg.DefaultPermissionModeUpdatedAt,
		DefaultRunningSendMode:          h.cfg.DefaultRunningSendMode,
		DefaultRunningSendModeUpdatedAt: h.cfg.DefaultRunningSendModeUpdatedAt,
		DefaultTimezone:                     h.cfg.DefaultTimezone,
		DefaultTimezoneUpdatedAt:            h.cfg.DefaultTimezoneUpdatedAt,
		CoordinatorCanApprove:               cloneBoolPtrHub(h.cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:      h.cfg.CoordinatorCanApproveUpdatedAt,
		ComposerPredictionsEnabled:          cloneBoolPtrHub(h.cfg.ComposerPredictionsEnabled),
		ComposerPredictionsEnabledUpdatedAt: h.cfg.ComposerPredictionsEnabledUpdatedAt,
		SessionContext:                  cloneSessionContextConfig(h.cfg.SessionContext),
		Memory:                          cloneMemoryConfig(h.cfg.Memory),
		BackgroundModel:                 config.CloneBackgroundModelConfig(h.cfg.BackgroundModel),
		VoicePolishModel:                config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel),
		VoiceASR:                        config.CloneVoiceASRConfig(h.cfg.VoiceASR),
		VoicePrefs:                      config.CloneVoicePrefsConfig(h.cfg.VoicePrefs),
		VaultSecurity:                   config.CloneVaultSecurityConfig(h.cfg.VaultSecurity),
		UIMode:                          config.CloneUIModeConfig(h.cfg.UIMode),
		QuotaAlerts:                     config.CloneQuotaAlertsConfig(h.cfg.QuotaAlerts),
		Push:                            config.PushConfig{Categories: config.ClonePushCategoriesConfig(h.cfg.Push.Categories)},
		PushCategoriesUpdatedAt:         h.cfg.PushCategoriesUpdatedAt,
		PushCategoriesUpdatedBy:         h.cfg.PushCategoriesUpdatedBy,
		MCPAllow:                        slices.Clone(h.cfg.MCPAllow),
		MCPDeny:                         slices.Clone(h.cfg.MCPDeny),
		MCPPolicyUpdatedAt:              h.cfg.MCPPolicyUpdatedAt,
		Projects:                        config.CloneProjects(h.cfg.Projects),
		Bots:                            cloneBotsSlice(h.cfg.Bots),
		Sync:                            cloneSyncConfig(h.cfg.Sync),
	}
}

// snapshotSettingsConfig clones only portable global settings fields under lanesMu.
func (h *Hub) snapshotSettingsConfig() *config.HubConfig {
	cfgSnap, _ := h.snapshotSettingsConfigWithFieldTS()
	return cfgSnap
}

func (h *Hub) snapshotSettingsConfigWithFieldTS() (*config.HubConfig, map[string]string) {
	if h == nil {
		return nil, nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return nil, nil
	}
	return &config.HubConfig{
		PinnedBots:                          append([]string(nil), h.cfg.PinnedBots...),
		PinnedBotsUpdatedAt:                 h.cfg.PinnedBotsUpdatedAt,
		DefaultHarness:                      h.cfg.DefaultHarness,
		DefaultHarnessUpdatedAt:             h.cfg.DefaultHarnessUpdatedAt,
		CustomHarnesses:                     config.CloneCustomHarnesses(h.cfg.CustomHarnesses),
		CustomHarnessesUpdatedAt:            h.cfg.CustomHarnessesUpdatedAt,
		DefaultModel:                        h.cfg.DefaultModel,
		DefaultModels:                       maps.Clone(h.cfg.DefaultModels),
		DefaultModelsUpdatedAt:              h.cfg.DefaultModelsUpdatedAt,
		DesktopHarness:                      h.cfg.DesktopHarness,
		DesktopModel:                        h.cfg.DesktopModel,
		DesktopWorkerUpdatedAt:              h.cfg.DesktopWorkerUpdatedAt,
		SubagentHarness:                     h.cfg.SubagentHarness,
		SubagentModel:                       h.cfg.SubagentModel,
		SubagentWorkerUpdatedAt:             h.cfg.SubagentWorkerUpdatedAt,
		DefaultPermissionMode:               h.cfg.DefaultPermissionMode,
		DefaultPermissionModeUpdatedAt:      h.cfg.DefaultPermissionModeUpdatedAt,
		DefaultRunningSendMode:              h.cfg.DefaultRunningSendMode,
		DefaultRunningSendModeUpdatedAt:     h.cfg.DefaultRunningSendModeUpdatedAt,
		DefaultTimezone:                     h.cfg.DefaultTimezone,
		DefaultTimezoneUpdatedAt:            h.cfg.DefaultTimezoneUpdatedAt,
		CoordinatorCanApprove:               cloneBoolPtrHub(h.cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:      h.cfg.CoordinatorCanApproveUpdatedAt,
		ComposerPredictionsEnabled:          cloneBoolPtrHub(h.cfg.ComposerPredictionsEnabled),
		ComposerPredictionsEnabledUpdatedAt: h.cfg.ComposerPredictionsEnabledUpdatedAt,
		SessionContext:                      cloneSessionContextConfig(h.cfg.SessionContext),
		Memory:                              cloneMemoryConfig(h.cfg.Memory),
		BackgroundModel:                     config.CloneBackgroundModelConfig(h.cfg.BackgroundModel),
		VoicePolishModel:                    config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel),
		VoiceASR:                            config.CloneVoiceASRConfig(h.cfg.VoiceASR),
		VoicePrefs:                          config.CloneVoicePrefsConfig(h.cfg.VoicePrefs),
		VaultSecurity:                       config.CloneVaultSecurityConfig(h.cfg.VaultSecurity),
		UIMode:                              config.CloneUIModeConfig(h.cfg.UIMode),
		QuotaAlerts:                         config.CloneQuotaAlertsConfig(h.cfg.QuotaAlerts),
		Push:                                config.PushConfig{Categories: config.ClonePushCategoriesConfig(h.cfg.Push.Categories)},
		PushCategoriesUpdatedAt:             h.cfg.PushCategoriesUpdatedAt,
		PushCategoriesUpdatedBy:             h.cfg.PushCategoriesUpdatedBy,
		MCPAllow:                            slices.Clone(h.cfg.MCPAllow),
		MCPDeny:                             slices.Clone(h.cfg.MCPDeny),
		MCPPolicyUpdatedAt:                  h.cfg.MCPPolicyUpdatedAt,
		Mesh:                                config.CloneMeshConfig(h.cfg.Mesh),
	}, maps.Clone(h.settingsFieldTS)
}

func (h *Hub) reconcileCurrentSettingsFieldMeta(now time.Time) {
	if h == nil || h.store == nil {
		return
	}
	if cfgSnap, inMemTS := h.snapshotSettingsConfigWithFieldTS(); cfgSnap != nil {
		_ = h.reconcileSettingsFieldMetaWithInMem(cfgSnap, inMemTS, now)
	}
}

// ExportPortableSettingsBundle exports a lightweight settings-only PortableBundle
// (< 500 B) without touching SQLite portableMeta or hashing bots/projects.
func (h *Hub) ExportPortableSettingsBundle(sourceHost string) config.PortableBundle {
	if h == nil {
		return config.PortableBundle{Version: 1, SettingsOnly: true}
	}
	cfgSnap, inMemTS := h.snapshotSettingsConfigWithFieldTS()
	if cfgSnap == nil {
		return config.PortableBundle{Version: 1, SettingsOnly: true}
	}
	host := strings.TrimSpace(sourceHost)
	if host == "" {
		host = h.HostID()
	}
	settingsFieldTS := h.reconcileSettingsFieldMetaWithInMem(cfgSnap, inMemTS, time.Now())
	return config.ExportPortableSettingsWithOptions(cfgSnap, host, config.PortableExportOptions{
		SettingsFieldUpdatedAt: settingsFieldTS,
	})
}

func sessionContextChangedFields(prev, merged *config.SessionContextConfig) []string {
	prevDigests := config.PortableSettingsFieldDigests(&config.HubConfig{SessionContext: prev})
	mergedDigests := config.PortableSettingsFieldDigests(&config.HubConfig{SessionContext: merged})
	var fields []string
	for k, cur := range mergedDigests {
		if !strings.HasPrefix(k, "sessionContext.") {
			continue
		}
		if prevVal, ok := prevDigests[k]; !ok || prevVal != cur {
			fields = append(fields, k)
		}
	}
	for k := range prevDigests {
		if !strings.HasPrefix(k, "sessionContext.") {
			continue
		}
		if _, ok := mergedDigests[k]; !ok {
			fields = append(fields, k)
		}
	}
	return fields
}

func (h *Hub) recordSettingsFieldTSLocked(fields []string, ts string) {
	ts = strings.TrimSpace(ts)
	if h == nil || ts == "" || len(fields) == 0 {
		return
	}
	if h.settingsFieldTS == nil {
		h.settingsFieldTS = make(map[string]string, len(fields))
	}
	for _, f := range fields {
		if prev := h.settingsFieldTS[f]; prev == "" || ts > prev {
			h.settingsFieldTS[f] = ts
		}
	}
}

func (h *Hub) reconcileSettingsFieldMeta(cfgSnap *config.HubConfig, now time.Time) map[string]string {
	return h.reconcileSettingsFieldMetaWithInMem(cfgSnap, nil, now)
}

func (h *Hub) reconcileSettingsFieldMetaWithInMem(cfgSnap *config.HubConfig, inMemTS map[string]string, now time.Time) map[string]string {
	if h == nil || h.store == nil || cfgSnap == nil {
		return nil
	}
	curDigests := config.PortableSettingsFieldDigests(cfgSnap)
	if len(curDigests) == 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowStr := now.UTC().Format(state.FixedWidthUTCFormat)
	seedBaseTS := func(k string) string {
		switch {
		case k == "defaultModel" || strings.HasPrefix(k, "defaultModels."):
			return strings.TrimSpace(cfgSnap.DefaultModelsUpdatedAt)
		case k == "desktopHarness" || k == "desktopModel":
			return strings.TrimSpace(cfgSnap.DesktopWorkerUpdatedAt)
		case k == "subagentHarness" || k == "subagentModel":
			return strings.TrimSpace(cfgSnap.SubagentWorkerUpdatedAt)
		case strings.HasPrefix(k, "sessionContext.") && cfgSnap.SessionContext != nil:
			return strings.TrimSpace(cfgSnap.SessionContext.UpdatedAt)
		case strings.HasPrefix(k, "memory.") && cfgSnap.Memory != nil:
			return strings.TrimSpace(cfgSnap.Memory.UpdatedAt)
		case strings.HasPrefix(k, "vaultSecurity.") && cfgSnap.VaultSecurity != nil:
			return strings.TrimSpace(cfgSnap.VaultSecurity.UpdatedAt)
		case strings.HasPrefix(k, "uiMode.") && cfgSnap.UIMode != nil:
			return strings.TrimSpace(cfgSnap.UIMode.UpdatedAt)
		case strings.HasPrefix(k, "voicePrefs.") && cfgSnap.VoicePrefs != nil:
			return strings.TrimSpace(cfgSnap.VoicePrefs.UpdatedAt)
		case k == "mcpAllow" || k == "mcpDeny":
			return strings.TrimSpace(cfgSnap.MCPPolicyUpdatedAt)
		case strings.HasPrefix(k, "meshSchedule.") && cfgSnap.Mesh != nil:
			return strings.TrimSpace(cfgSnap.Mesh.DeviceOrderUpdatedAt)
		case strings.HasPrefix(k, "pushCategories."):
			return strings.TrimSpace(cfgSnap.PushCategoriesUpdatedAt)
		default:
			return ""
		}
	}
	applySettingsReconcile := func(meta *state.PortableMetaState) bool {
		if len(meta.SettingsFieldDigests) == 0 {
			nextUpdatedAt := maps.Clone(meta.SettingsFieldUpdatedAt)
			if nextUpdatedAt == nil {
				nextUpdatedAt = make(map[string]string, len(curDigests))
			}
			for k := range curDigests {
				if strings.TrimSpace(nextUpdatedAt[k]) == "" {
					if base := seedBaseTS(k); base != "" {
						nextUpdatedAt[k] = base
					}
				}
			}
			meta.SettingsFieldDigests = maps.Clone(curDigests)
			meta.SettingsFieldUpdatedAt = nextUpdatedAt
			return true
		}
		changed := false
		if meta.SettingsFieldUpdatedAt == nil {
			meta.SettingsFieldUpdatedAt = make(map[string]string, len(curDigests))
		}
		for k, v := range curDigests {
			prevV, existed := meta.SettingsFieldDigests[k]
			if !existed || prevV != v {
				ts := cmp.Or(seedBaseTS(k), nowStr)
				meta.SettingsFieldUpdatedAt[k] = ts
				changed = true
			} else if strings.TrimSpace(meta.SettingsFieldUpdatedAt[k]) == "" {
				if base := seedBaseTS(k); base != "" {
					meta.SettingsFieldUpdatedAt[k] = base
					changed = true
				}
			}
		}
		for k := range meta.SettingsFieldDigests {
			if _, exists := curDigests[k]; !exists {
				ts := cmp.Or(seedBaseTS(k), nowStr)
				meta.SettingsFieldUpdatedAt[k] = ts
				changed = true
			}
		}
		if changed {
			meta.SettingsFieldDigests = maps.Clone(curDigests)
		}
		return changed
	}

	h.portableMetaMu.RLock()
	if h.portableMetaHasBase && len(h.portableMetaCached.SettingsFieldDigests) > 0 && maps.Equal(h.portableMetaCached.SettingsFieldDigests, curDigests) {
		out := maps.Clone(h.portableMetaCached.SettingsFieldUpdatedAt)
		h.portableMetaMu.RUnlock()
		if len(inMemTS) > 0 {
			if out == nil {
				out = make(map[string]string, len(inMemTS))
			}
			for k, ts := range inMemTS {
				if ts != "" {
					out[k] = ts
				}
			}
		}
		return out
	}
	h.portableMetaMu.RUnlock()

	var result map[string]string
	st, err := h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
		applySettingsReconcile(meta)
		if len(inMemTS) > 0 {
			if meta.SettingsFieldUpdatedAt == nil {
				meta.SettingsFieldUpdatedAt = make(map[string]string, len(inMemTS))
			}
			if meta.SettingsFieldDigests == nil {
				meta.SettingsFieldDigests = make(map[string]string, len(curDigests))
			}
			for k, pts := range inMemTS {
				if cur := strings.TrimSpace(meta.SettingsFieldUpdatedAt[k]); cur == "" || pts > cur {
					meta.SettingsFieldUpdatedAt[k] = pts
					if d, ok := curDigests[k]; ok {
						meta.SettingsFieldDigests[k] = d
					}
				}
			}
		}
		result = maps.Clone(meta.SettingsFieldUpdatedAt)
		return nil
	})
	if err == nil {
		h.portableMetaMu.Lock()
		if h.portableMetaHasBase {
			if h.portableMetaCached.SettingsFieldUpdatedAt == nil {
				h.portableMetaCached.SettingsFieldUpdatedAt = make(map[string]string, len(st.SettingsFieldUpdatedAt))
			}
			if h.portableMetaCached.SettingsFieldDigests == nil {
				h.portableMetaCached.SettingsFieldDigests = make(map[string]string, len(st.SettingsFieldDigests))
			}
			for k, v := range st.SettingsFieldUpdatedAt {
				v = strings.TrimSpace(v)
				cur := strings.TrimSpace(h.portableMetaCached.SettingsFieldUpdatedAt[k])
				if cur == "" || v >= cur {
					h.portableMetaCached.SettingsFieldUpdatedAt[k] = v
					if d, ok := st.SettingsFieldDigests[k]; ok {
						h.portableMetaCached.SettingsFieldDigests[k] = d
					}
				} else if cur > result[k] {
					result[k] = cur
				}
			}
			for k, d := range st.SettingsFieldDigests {
				if _, exists := h.portableMetaCached.SettingsFieldDigests[k]; !exists {
					h.portableMetaCached.SettingsFieldDigests[k] = d
				}
			}
		}
		h.portableMetaMu.Unlock()
	}
	if len(inMemTS) > 0 {
		if result == nil {
			result = make(map[string]string, len(inMemTS))
		}
		// Ensure the returned timestamps match the exact snapshot cfgSnap (never
		// leaking a newer concurrent write's timestamp onto an older snapshot).
		for k, ts := range inMemTS {
			if ts != "" {
				result[k] = ts
			}
		}
	}
	return result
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
				cm := config.PortableBotMeta{
					UpdatedAt:      bm.UpdatedAt,
					UpdatedBy:      bm.UpdatedBy,
					Deleted:        bm.Deleted,
					FieldUpdatedAt: maps.Clone(bm.FieldUpdatedAt),
				}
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
		DefaultTimezone:                     h.cfg.DefaultTimezone,
		DefaultTimezoneUpdatedAt:            h.cfg.DefaultTimezoneUpdatedAt,
		CoordinatorCanApprove:               cloneBoolPtrHub(h.cfg.CoordinatorCanApprove),
		CoordinatorCanApproveUpdatedAt:      h.cfg.CoordinatorCanApproveUpdatedAt,
		ComposerPredictionsEnabled:          cloneBoolPtrHub(h.cfg.ComposerPredictionsEnabled),
		ComposerPredictionsEnabledUpdatedAt: h.cfg.ComposerPredictionsEnabledUpdatedAt,
		SessionContext:                  cloneSessionContextConfig(h.cfg.SessionContext),
		Memory:                          cloneMemoryConfig(h.cfg.Memory),
		BackgroundModel:                 config.CloneBackgroundModelConfig(h.cfg.BackgroundModel),
		VoicePolishModel:                config.CloneBackgroundModelConfig(h.cfg.VoicePolishModel),
		VoiceASR:                        config.CloneVoiceASRConfig(h.cfg.VoiceASR),
		VoicePrefs:                      config.CloneVoicePrefsConfig(h.cfg.VoicePrefs),
		VaultSecurity:                   config.CloneVaultSecurityConfig(h.cfg.VaultSecurity),
		UIMode:                          config.CloneUIModeConfig(h.cfg.UIMode),
		QuotaAlerts:                     config.CloneQuotaAlertsConfig(h.cfg.QuotaAlerts),
		Push:                            config.PushConfig{Categories: config.ClonePushCategoriesConfig(h.cfg.Push.Categories)},
		PushCategoriesUpdatedAt:         h.cfg.PushCategoriesUpdatedAt,
		PushCategoriesUpdatedBy:         h.cfg.PushCategoriesUpdatedBy,
		MCPAllow:                        slices.Clone(h.cfg.MCPAllow),
		MCPDeny:                         slices.Clone(h.cfg.MCPDeny),
		MCPPolicyUpdatedAt:              h.cfg.MCPPolicyUpdatedAt,
		Mesh:                            config.CloneMeshConfig(h.cfg.Mesh),
		HTTP:                            config.HTTPConfig{DeviceTokens: append([]config.DeviceTokenConfig(nil), h.cfg.HTTP.DeviceTokens...)},
		Projects:                        config.CloneProjects(h.cfg.Projects),
		Bots:                            cloneBotsSlice(h.cfg.Bots),
	}
	inMemTS := maps.Clone(h.settingsFieldTS)
	snapGen := h.portableMetaGen.Load()
	snapNow := time.Now()
	h.lanesMu.RUnlock()
	host := strings.TrimSpace(sourceHost)
	if host == "" {
		host = h.HostID()
	}
	var (
		botMeta                map[string]config.PortableBotMeta
		projectMeta            map[string]config.PortableProjectMeta
		primaryBotUpdatedAt    string
		settingsFieldUpdatedAt map[string]string
	)
	if h.store != nil {
		conv := h.getOrReconcilePortableMetaConvertedWithGen(cfgSnap.Bots, cfgSnap.Projects, host, snapNow, snapGen)
		botMeta = conv.botMeta
		projectMeta = conv.projMeta
		primaryBotUpdatedAt = conv.primaryBotUpdatedAt
		settingsFieldUpdatedAt = h.reconcileSettingsFieldMetaWithInMem(cfgSnap, inMemTS, snapNow)
	}
	b := config.ExportPortableWithOptions(cfgSnap, host, config.PortableExportOptions{
		BotMeta:                botMeta,
		ProjectMeta:            projectMeta,
		PrimaryBotUpdatedAt:    primaryBotUpdatedAt,
		SettingsFieldUpdatedAt: settingsFieldUpdatedAt,
	})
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
	snapGen := h.portableMetaGen.Load()
	snapNow := time.Now()
	h.lanesMu.RUnlock()
	_ = h.getOrReconcilePortableMetaConvertedWithGen(bots, projects, hostID, snapNow, snapGen)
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
	if h.store != nil && len(bundle.SettingsFieldUpdatedAt) > 0 && opts.LocalSettingsFieldUpdatedAt == nil {
		opts.LocalSettingsFieldUpdatedAt = h.reconcileSettingsFieldMetaWithInMem(h.cfg, maps.Clone(h.settingsFieldTS), now)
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
	plan, err := config.PlanPortableMerge(h.cfg, bundle, opts)
	if err == nil && plan.Result.Changed && strings.TrimSpace(h.cfg.ConfigPath) != "" {
		err = validateConfigFileWritable(h.cfg.ConfigPath)
	}
	if err != nil {
		h.lanesMu.Unlock()
		return config.PortableApplyResult{}, nil, err
	}
	res = plan.Result
	if !res.Changed {
		if settingsOnlyFast {
			cfgSnap = &config.HubConfig{ProjectRoot: h.cfg.ProjectRoot, SharedDir: h.cfg.SharedDir, PrimaryBotID: h.cfg.PrimaryBotID}
		} else {
			cfgSnap = &config.HubConfig{ProjectRoot: h.cfg.ProjectRoot, SharedDir: h.cfg.SharedDir, Projects: config.CloneProjects(h.cfg.Projects), Bots: cloneBotsSlice(h.cfg.Bots), PrimaryBotID: h.cfg.PrimaryBotID}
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
	prevPrimary := h.cfg.PrimaryBotID
	var prevBotsByID map[string]config.BotConfig
	if !settingsOnlyFast {
		prevBotsByID = make(map[string]config.BotConfig, len(h.cfg.Bots))
		for _, b := range h.cfg.Bots {
			prevBotsByID[b.ID] = b
		}
	}
	plan.ApplyToMemory(h.cfg)

	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	defHarnessChanged := plan.Changes.DefaultHarness
	customHarnessesChanged := plan.Changes.CustomHarnesses
	if customHarnessesChanged {
		h.syncCustomHarnessesLocked()
	}
	defModelsChanged := plan.Changes.DefaultModels
	deskWorkerChanged := plan.Changes.DesktopWorker
	subWorkerChanged := plan.Changes.SubagentWorker
	sessionCtxChanged := plan.Changes.SessionContext
	defPermChanged := plan.Changes.DefaultPermissionMode
	defRunSendChanged := plan.Changes.DefaultRunningSendMode
	defTzChanged := plan.Changes.DefaultTimezone
	coordApproveChanged := plan.Changes.CoordinatorCanApprove
	composerPredChanged := plan.Changes.ComposerPredictionsEnabled
	bgModelChanged := plan.Changes.BackgroundModel
	voicePolishModelChanged := plan.Changes.VoicePolishModel
	voiceASRChanged := plan.Changes.VoiceASR
	voicePrefsChanged := plan.Changes.VoicePrefs
	projectsChanged := plan.Changes.Projects
	meshScheduleChanged := plan.Changes.MeshSchedule
	primaryChanged := plan.Changes.PrimaryBot
	pinnedChanged := plan.Changes.PinnedBots
	memChanged := plan.Changes.Memory
	vaultSecChanged := plan.Changes.VaultSecurity
	uiModeChanged := plan.Changes.UIMode
	quotaAlertsChanged := plan.Changes.QuotaAlerts
	pushCatsChanged := plan.Changes.PushCategories
	mcpPolicyChanged := plan.Changes.MCPPolicy
	var nextQuotaAlertsSnap *config.QuotaAlertsConfig
	if quotaAlertsChanged {
		nextQuotaAlertsSnap = config.CloneQuotaAlertsConfig(h.cfg.QuotaAlerts)
	}
	var nextPushCatsSnap config.PushCategoriesConfig
	if pushCatsChanged {
		nextPushCatsSnap = config.ClonePushCategoriesConfig(h.cfg.Push.Categories)
	}
	deviceTokensChanged := plan.Changes.DeviceTokens
	if deviceTokensChanged {
		h.deviceTokensGen++
	}
	type removedLane struct {
		botID string
		lane  *botLane
	}
	var (
		removed                  []removedLane
		schedulesChangedBots     []string
		permChangedBots          []string
		modelChangedBots         []string
		addedSnaps, updatedSnaps []botLaneSnapshot
		updatedSet               map[string]bool
		cfgByID                  map[string]config.BotConfig
	)
	if settingsOnlyFast {
		if sessionCtxChanged || primaryChanged || defHarnessChanged || defModelsChanged || defPermChanged || coordApproveChanged {
			effDefaultPM := h.cfg.EffectiveDefaultPermissionMode()
			cfgBotIdxByID := make(map[string]int, len(h.cfg.Bots))
			if defHarnessChanged || defModelsChanged || defPermChanged {
				for i, cb := range h.cfg.Bots {
					cfgBotIdxByID[cb.ID] = i
				}
			}
			for _, id := range h.order {
				lane := h.lanes[id]
				if lane == nil {
					continue
				}
				needSnap := false
				if defHarnessChanged || defModelsChanged || defPermChanged {
					if idx, ok := cfgBotIdxByID[id]; ok {
						cb := &h.cfg.Bots[idx]
						prevH, prevM, prevP := lane.bot.Harness, lane.bot.Model, lane.bot.EffectivePermissionMode()
						if defHarnessChanged || defModelsChanged {
							lane.bot.Harness, lane.bot.Model = cb.Harness, cb.Model
						}
						if cb.PermissionModeInherited {
							clamped := h.clampPermissionModeForHarness(cb.Harness, effDefaultPM)
							cb.PermissionMode = clamped
							lane.bot.PermissionMode = clamped
							lane.bot.PermissionModeInherited = true
						}
						harnessSwitched := strings.TrimSpace(prevH) != strings.TrimSpace(cb.Harness)
						modelSwitched := !harnessSwitched && !sameConfiguredModelIdentity(cb.Harness, prevM, cb.Model, cb.Env)
						permSwitched := prevP != lane.bot.EffectivePermissionMode()
						if permSwitched {
							permChangedBots = append(permChangedBots, id)
							needSnap = true
						}
						if harnessSwitched || modelSwitched {
							lane.sessionGen.Add(1)
							modelChangedBots = append(modelChangedBots, id)
							needSnap = true
						} else if prevH != cb.Harness || prevM != cb.Model {
							needSnap = true
						}
					}
				}
				if sessionCtxChanged {
					needSnap = true
				} else if coordApproveChanged && lane.bot.CoordinatorCanApprove == nil {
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
		effDefaultPM := h.cfg.EffectiveDefaultPermissionMode()
		cfgByID = make(map[string]config.BotConfig, len(h.cfg.Bots))
		for i := range h.cfg.Bots {
			if h.cfg.Bots[i].PermissionModeInherited {
				h.cfg.Bots[i].PermissionMode = h.clampPermissionModeForHarness(h.cfg.Bots[i].Harness, effDefaultPM)
			}
			cfgByID[h.cfg.Bots[i].ID] = h.cfg.Bots[i]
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
				inheritedRuntimeChanged := false
				if updatedSet[b.ID] || defHarnessChanged || defModelsChanged || defPermChanged {
					if prevBot, hadPrev := prevBotsByID[b.ID]; hadPrev {
						if updatedSet[b.ID] {
							if !scheduleConfigsEqualHub(prevBot.Schedules, b.Schedules) {
								schedulesChangedBots = append(schedulesChangedBots, b.ID)
							}
						}
						if prevBot.EffectivePermissionMode() != b.EffectivePermissionMode() || !boolPtrEqualHub(prevBot.AutoApprove, b.AutoApprove) {
							permChangedBots = append(permChangedBots, b.ID)
							inheritedRuntimeChanged = true
						} else if prevBot.PermissionModeInherited != b.PermissionModeInherited {
							inheritedRuntimeChanged = true
						}
						harnessSwitched := strings.TrimSpace(prevBot.Harness) != strings.TrimSpace(b.Harness)
						modelSwitched := !harnessSwitched && !sameConfiguredModelIdentity(b.Harness, prevBot.Model, b.Model, b.Env)
						optsSwitched := !maps.Equal(prevBot.ModelOptions, b.ModelOptions)
						if harnessSwitched || modelSwitched || optsSwitched {
							lane.sessionGen.Add(1)
							inheritedRuntimeChanged = true
						}
						if harnessSwitched || modelSwitched {
							modelChangedBots = append(modelChangedBots, b.ID)
						}
					}
				}
				needStatus := updatedSet[b.ID] || inheritedRuntimeChanged || sessionCtxChanged || (coordApproveChanged && b.CoordinatorCanApprove == nil) || (primaryChanged && (b.ID == prevPrimary || b.ID == h.cfg.PrimaryBotID))
				if needStatus {
					updatedSnaps = append(updatedSnaps, h.snapshotLaneLocked(lane))
				}
				continue
			}
			config.NormalizeBot(&b, h.cfg)
			if b.PermissionModeInherited {
				b.PermissionMode = h.clampPermissionModeForHarness(b.Harness, effDefaultPM)
			}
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
	var postSettingsDigests map[string]string
	if h.store != nil && res.Changed && len(plan.MetaDelta.SettingsFieldUpdatedAt) > 0 && h.cfg != nil {
		postSettingsDigests = config.PortableSettingsFieldDigests(h.cfg)
		if h.settingsFieldTS == nil {
			h.settingsFieldTS = make(map[string]string, len(plan.MetaDelta.SettingsFieldUpdatedAt))
		}
		for k, v := range plan.MetaDelta.SettingsFieldUpdatedAt {
			v = strings.TrimSpace(v)
			if v != "" && (h.settingsFieldTS[k] == "" || v > h.settingsFieldTS[k]) {
				h.settingsFieldTS[k] = v
			}
		}
	}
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
		h.cfgPersist.enqueue(cfgPath, projectRoot, "", plan.ApplyToRaw)
	}
	if h.store != nil && res.Changed && plan.MetaDelta.HasUpdates() {
		h.applyPortableMetaDelta(plan.MetaDelta, cfgByID, postSettingsDigests, nowStr, selfHost)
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
		h.CancelAllApprovalsByBot(rem.botID)
		h.CancelQuestionsByBot(rem.botID)
		h.CancelSecretsByBot(rem.botID)
		h.CancelVaultSaveProposalsByBot(rem.botID)
		h.clearSessionAllow(rem.botID)
		h.RevokeBotToken(rem.botID)
		if pool := h.PeekLocalDesktopPool(); pool != nil {
			pool.RemoveSlot(rem.botID)
		}
		rem.lane.waitStopped()
		h.InvalidateBotStatusCache(rem.botID)
		h.InvalidateBotCommandsCache(rem.botID)
		h.deleteComposerPredictionState(rem.botID)
		h.stageMu.Lock()
		delete(h.latestStages, rem.botID)
		if h.stageGen == nil {
			h.stageGen = make(map[string]uint64)
		}
		h.stageGen[rem.botID]++
		h.stageMu.Unlock()
		h.broadcast(Event{Type: "bot_deleted", BotID: rem.botID, Payload: BotDeletedPayload{ID: rem.botID}})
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
	if quotaAlertsChanged && nextQuotaAlertsSnap != nil && h.store != nil {
		_ = h.store.SetQuotaAlertsConfig(configQuotaAlertsToState(nextQuotaAlertsSnap))
	}
	if pushCatsChanged {
		if h.push != nil {
			h.push.SetCategories(nextPushCatsSnap)
		}
		if h.store != nil {
			if raw, mErr := json.Marshal(nextPushCatsSnap); mErr == nil {
				_ = h.store.SetMeta(pushCategoriesMetaKey, string(raw))
			}
		}
	}
	if mcpPolicyChanged {
		h.InvalidateMCPCatalogCache()
	}
	if res.Changed && (pinnedChanged || primaryChanged || defHarnessChanged || customHarnessesChanged || defModelsChanged || deskWorkerChanged || subWorkerChanged || sessionCtxChanged || defPermChanged || defRunSendChanged || defTzChanged || coordApproveChanged || composerPredChanged || memChanged || bgModelChanged || voicePolishModelChanged || voiceASRChanged || voicePrefsChanged || vaultSecChanged || uiModeChanged || quotaAlertsChanged || pushCatsChanged || mcpPolicyChanged) {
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
				h.memory.UpdateConfig(h.buildMemoryEngineConfigResolved(nextMemEngineCfg, "", nextDreamLabel))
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
			h.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{Action: "synced"}})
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
		if len(schedulesChangedBots) > 0 || len(res.Added) > 0 || len(removed) > 0 || memChanged || bgModelChanged || defTzChanged {
			h.notifySchedulesChanged()
		}
		if !skipAutoSnapshot {
			actor := strings.TrimSpace(bundle.SourceHost)
			if actor == "" {
				actor = "peer"
			}
			h.ScheduleConfigSnapshot("sync", actor, summarizePortableApplyResult(res))
		}
		if composerPredChanged && !h.ComposerPredictionsEnabled() {
			h.ClearAllComposerPredictions()
		}
	}
	return res, cfgSnap, nil
}

func (h *Hub) applyPortableMetaDelta(delta config.PortableMetaDelta, cfgByID map[string]config.BotConfig, postSettingsDigests map[string]string, nowStr, selfHost string) {
	botDigests := make(map[string]string, len(delta.Bots))
	botFieldDigests := make(map[string]map[string]string, len(delta.Bots))
	schedDigests := make(map[string][]precomputedScheduleDigest, len(delta.Bots))
	for _, bd := range delta.Bots {
		if !bd.Upsert && !bd.ResurrectLocal {
			continue
		}
		bot := bd.Bot
		if curBot, ok := cfgByID[bd.BotID]; ok {
			bot = curBot
		}
		botDigests[bd.BotID] = config.PortableBotDigest(bot)
		botFieldDigests[bd.BotID] = config.PortableBotFieldDigests(bot)
		if bd.Upsert && len(bot.Schedules) > 0 {
			sList := make([]precomputedScheduleDigest, 0, len(bot.Schedules))
			for _, sc := range bot.Schedules {
				if sid := sc.EffectiveID(); sid != "" {
					sList = append(sList, precomputedScheduleDigest{id: sid, digest: config.PortableScheduleDigest(sc)})
				}
			}
			schedDigests[bd.BotID] = sList
		}
	}
	projDigests := make(map[string]string, len(delta.Projects))
	for _, pd := range delta.Projects {
		if pd.Upsert {
			projDigests[pd.ProjectID] = config.PortableProjectDigest(pd.Project)
		}
	}

	applyFn := func(meta *state.PortableMetaState) error {
		if meta.Bots == nil {
			meta.Bots = make(map[string]state.PortableBotMeta)
		}
		if meta.Projects == nil {
			meta.Projects = make(map[string]state.PortableProjectMeta)
		}
		if delta.PrimaryBotID != "" {
			meta.PrimaryBotID = delta.PrimaryBotID
			meta.PrimaryBotUpdatedAt = cmp.Or(state.NormalizeTimestampUTC(delta.PrimaryBotUpdatedAt), nowStr)
		}
		if len(delta.SettingsFieldUpdatedAt) > 0 {
			if meta.SettingsFieldUpdatedAt == nil {
				meta.SettingsFieldUpdatedAt = make(map[string]string, len(delta.SettingsFieldUpdatedAt))
			}
			if meta.SettingsFieldDigests == nil && len(postSettingsDigests) > 0 {
				meta.SettingsFieldDigests = make(map[string]string, len(postSettingsDigests))
			}
			for k, v := range delta.SettingsFieldUpdatedAt {
				v = strings.TrimSpace(v)
				if v == "" {
					continue
				}
				cur := strings.TrimSpace(meta.SettingsFieldUpdatedAt[k])
				if cur == "" || v >= cur {
					meta.SettingsFieldUpdatedAt[k] = v
					if d, ok := postSettingsDigests[k]; ok {
						meta.SettingsFieldDigests[k] = d
					}
				}
			}
			for k, d := range postSettingsDigests {
				if _, exists := meta.SettingsFieldDigests[k]; !exists {
					meta.SettingsFieldDigests[k] = d
				}
			}
		}
		for _, bd := range delta.Bots {
			ts := cmp.Or(state.NormalizeTimestampUTC(bd.UpdatedAt), nowStr)
			by := cmp.Or(strings.TrimSpace(bd.UpdatedBy), selfHost)
			bm := meta.Bots[bd.BotID]
			switch {
			case bd.ResurrectLocal:
				bm.Deleted, bm.DeletedAt = false, ""
				bm.Digest = botDigests[bd.BotID]
				bm.FieldDigests, bm.FieldUpdatedAt, _ = config.ReconcileFieldMeta(bm.FieldDigests, bm.FieldUpdatedAt, botFieldDigests[bd.BotID], nowStr, nowStr)
				bm.UpdatedAt, bm.UpdatedBy = nowStr, selfHost
			case bd.Deleted:
				bm.Deleted, bm.DeletedAt, bm.UpdatedAt, bm.UpdatedBy, bm.Digest = true, ts, ts, by, ""
				bm.FieldDigests, bm.FieldUpdatedAt = nil, nil
			case bd.Upsert:
				nextTS := ts
				if bd.UseLocalClock {
					nextTS = nowStr
				}
				if !bm.Deleted && bm.UpdatedAt != "" && bm.UpdatedAt > nextTS {
					continue
				}
				if bm.Schedules == nil {
					bm.Schedules = make(map[string]state.PortableScheduleMeta)
				}
				for _, sid := range bd.DeletedSchedules {
					if sid = strings.TrimSpace(sid); sid != "" {
						bm.Schedules[sid] = state.PortableScheduleMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: true, DeletedAt: ts}
					}
				}
				for _, sd := range schedDigests[bd.BotID] {
					bm.Schedules[sd.id] = state.PortableScheduleMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: false, Digest: sd.digest}
				}
				bm.Deleted, bm.DeletedAt, bm.Digest = false, "", botDigests[bd.BotID]
				bm.FieldDigests = maps.Clone(botFieldDigests[bd.BotID])
				if len(bd.FieldUpdatedAt) > 0 {
					bm.FieldUpdatedAt = maps.Clone(bd.FieldUpdatedAt)
				} else {
					baseTS := ts
					if bd.UseLocalClock {
						baseTS = nowStr
					}
					_, bm.FieldUpdatedAt, _ = config.ReconcileFieldMeta(nil, nil, bm.FieldDigests, baseTS, baseTS)
				}
				if bd.UseLocalClock {
					bm.UpdatedAt, bm.UpdatedBy = nowStr, selfHost
				} else {
					bm.UpdatedAt, bm.UpdatedBy = ts, by
				}
			case len(bd.DeletedSchedules) > 0:
				if bm.Schedules == nil {
					bm.Schedules = make(map[string]state.PortableScheduleMeta)
				}
				for _, sid := range bd.DeletedSchedules {
					if sid = strings.TrimSpace(sid); sid != "" {
						bm.Schedules[sid] = state.PortableScheduleMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: true, DeletedAt: ts}
					}
				}
			}
			meta.Bots[bd.BotID] = bm
		}
		for _, pd := range delta.Projects {
			ts := cmp.Or(state.NormalizeTimestampUTC(pd.UpdatedAt), nowStr)
			by := cmp.Or(strings.TrimSpace(pd.UpdatedBy), selfHost)
			if pd.Deleted {
				meta.Projects[pd.ProjectID] = state.PortableProjectMeta{UpdatedAt: ts, UpdatedBy: by, Deleted: true, DeletedAt: ts}
				continue
			}
			pm := meta.Projects[pd.ProjectID]
			pm.Deleted, pm.DeletedAt, pm.Digest = false, "", projDigests[pd.ProjectID]
			pm.UpdatedAt, pm.UpdatedBy = ts, by
			meta.Projects[pd.ProjectID] = pm
		}
		return nil
	}

	h.portableMetaMu.Lock()
	canFastApply := h.portableMetaHasBase
	var expectedGen uint64
	if canFastApply {
		_ = applyFn(&h.portableMetaCached)
		h.setPortableMetaCacheLocked(h.portableMetaCached)
		expectedGen = h.portableMetaGen.Load()
	}
	h.portableMetaMu.Unlock()
	persistMeta := func() {
		if updatedMeta, merr := h.store.UpdatePortableMeta(applyFn); merr == nil && !canFastApply {
			h.portableMetaMu.Lock()
			if h.portableMetaGen.Load() == expectedGen {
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
