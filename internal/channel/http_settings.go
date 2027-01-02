package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type settingsSessionContextPatch struct {
	config.SessionContextConfig
}

func (p *settingsSessionContextPatch) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &p.SessionContextConfig); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		if _, exists := raw["contextWindowTokens"]; exists && p.SessionContextConfig.ContextWindowTokens == 0 {
			p.SessionContextConfig.ClearContextWindow = true
		}
		if _, exists := raw["harnessDefaultTtlSec"]; exists && len(p.SessionContextConfig.HarnessDefaultTTLSec) == 0 {
			p.SessionContextConfig.ClearHarnessDefaultTTL = true
		}
		if _, exists := raw["harnessAutoRotate"]; exists && len(p.SessionContextConfig.HarnessAutoRotate) == 0 {
			p.SessionContextConfig.ClearHarnessAutoRotate = true
		}
	}
	return nil
}

type settingsNodePatch struct {
	Name              *string   `json:"name,omitempty"`
	PriorityTier      *string   `json:"priorityTier,omitempty"`
	PriorityWeight    *int      `json:"priorityWeight,omitempty"`
	Permissions       *[]string `json:"permissions,omitempty"`
	MaxPermissionMode *string   `json:"maxPermissionMode,omitempty"`
}
type settingsDesktopPatch struct {
	AllowPeerView    *bool `json:"allowPeerView,omitempty"`
	AllowPeerControl *bool `json:"allowPeerControl,omitempty"`
}
type settingsIntranetPatch struct {
	AllowPeerAccess *bool `json:"allowPeerAccess,omitempty"`
}
type settingsBody struct {
	PrimaryBotID           *string                         `json:"primaryBotId,omitempty"`
	PinnedBots             *[]string                       `json:"pinnedBots,omitempty"`
	DefaultHarness         *string                         `json:"defaultHarness,omitempty"`
	CustomHarnesses        *[]config.CustomHarnessConfig   `json:"customHarnesses,omitempty"`
	DefaultPermissionMode      *string                         `json:"defaultPermissionMode,omitempty"`
	DefaultRunningSendMode     *string                         `json:"defaultRunningSendMode,omitempty"`
	CoordinatorCanApprove      *bool                           `json:"coordinatorCanApprove,omitempty"`
	DefaultTimezone            *string                         `json:"defaultTimezone,omitempty"`
	MigrateFromTimezone        *string                         `json:"migrateFromTimezone,omitempty"`
	SyncPinnedRoutines         *string                         `json:"syncPinnedRoutines,omitempty"`
	StrictHarnessIsolation     *bool                           `json:"strictHarnessIsolation,omitempty"`
	ComposerPredictionsEnabled *bool                           `json:"composerPredictionsEnabled,omitempty"`
	UIMode                 *config.UIModeConfig            `json:"uiMode,omitempty"`
	DefaultModel           *string                         `json:"defaultModel,omitempty"`
	DefaultModels          map[string]string               `json:"defaultModels,omitempty"`
	DefaultModelsPatch     map[string]string               `json:"defaultModelsPatch,omitempty"`
	DesktopHarness         *string                         `json:"desktopHarness,omitempty"`
	DesktopModel           *string                         `json:"desktopModel,omitempty"`
	SubagentHarness        *string                         `json:"subagentHarness,omitempty"`
	SubagentModel          *string                         `json:"subagentModel,omitempty"`
	BackgroundModel        *hub.BackgroundModelConfigPatch `json:"backgroundModel,omitempty"`
	VoicePolishModel       *hub.BackgroundModelConfigPatch `json:"voicePolishModel,omitempty"`
	VoiceASR               *hub.VoiceASRConfigPatch        `json:"voiceAsr,omitempty"`
	VoicePrefs             *hub.VoicePrefsConfigPatch      `json:"voicePrefs,omitempty"`
	SharedUserMD           *string                         `json:"sharedUserMd,omitempty"`
	OnboardingCompleted    *bool                           `json:"onboardingCompleted,omitempty"`
	LocalSetupCompleted    *bool                           `json:"localSetupCompleted,omitempty"`
	Memory                 *hub.MemoryConfigPatch          `json:"memory,omitempty"`
	SessionContext         *settingsSessionContextPatch    `json:"sessionContext,omitempty"`
	ShowContextStats       *bool                           `json:"showContextStats,omitempty"`
	Node                   *settingsNodePatch              `json:"node,omitempty"`
	Desktop                *settingsDesktopPatch           `json:"desktop,omitempty"`
	Intranet               *settingsIntranetPatch          `json:"intranet,omitempty"`
}

var DesktopResetFunc func()
var OnAPITokenChanged func(token string)

func (s *HTTPServer) handleDesktopReset(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if DesktopResetFunc == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "desktop host unavailable"})
		return
	}
	allowedForwarded := isPeerForwardedRequest(r) && canPrincipalProxyPeer(authPrincipalFromRequest(r))
	if !isLoopbackDirectRequest(r) && !allowedForwarded {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "loopback only"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	DesktopResetFunc()
}
const (
	settingsTopoFreshTTL       = 10 * time.Second
	settingsTopoStaleTTL       = 10 * time.Minute
	settingsTopoRefreshTimeout = 15 * time.Second

	modelsCacheFreshTTL       = 120 * time.Second
	modelsCacheStaleTTL       = 10 * time.Minute
	modelsCacheRefreshTimeout = 15 * time.Second
)

type modelsCacheKey struct {
	peerID        string
	kind          string
	peerForwarded bool
}

type modelsCacheValue struct {
	models []string
	names  map[string]string
}

type modelsCacheEntry struct {
	val      modelsCacheValue
	cachedAt time.Time
}

type modelsCacheState struct {
	mu         sync.Mutex
	gen        uint64
	entries    map[modelsCacheKey]modelsCacheEntry
	refreshing map[modelsCacheKey]bool
	sf         singleflightGroup[modelsCacheKey, modelsCacheValue]
}

func cloneModelsCacheValue(v modelsCacheValue) modelsCacheValue {
	var models []string
	if v.models != nil {
		models = make([]string, len(v.models))
		copy(models, v.models)
	}
	var names map[string]string
	if len(v.names) > 0 {
		names = make(map[string]string, len(v.names))
		for k, val := range v.names {
			names[k] = val
		}
	}
	return modelsCacheValue{models: models, names: names}
}

func (s *HTTPServer) invalidateModelsCache() {
	if s == nil {
		return
	}
	s.modelsCache.mu.Lock()
	s.modelsCache.gen++
	s.modelsCache.entries = nil
	s.modelsCache.refreshing = nil
	s.modelsCache.mu.Unlock()
}

func (s *HTTPServer) storeModelsCache(key modelsCacheKey, gen uint64, val modelsCacheValue) {
	s.modelsCache.mu.Lock()
	if s.modelsCache.gen == gen {
		if s.modelsCache.entries == nil {
			s.modelsCache.entries = make(map[modelsCacheKey]modelsCacheEntry)
		}
		s.modelsCache.entries[key] = modelsCacheEntry{
			val:      cloneModelsCacheValue(val),
			cachedAt: time.Now(),
		}
	}
	s.modelsCache.mu.Unlock()
}

func (s *HTTPServer) loadModelsCached(ctx context.Context, key modelsCacheKey, fresh bool, cacheEmpty bool, fetchFn func(context.Context) (modelsCacheValue, error)) (modelsCacheValue, error) {
	if fresh {
		s.modelsCache.mu.Lock()
		gen := s.modelsCache.gen
		s.modelsCache.mu.Unlock()
		val, err := fetchFn(ctx)
		if err == nil && (cacheEmpty || len(val.models) > 0) {
			s.storeModelsCache(key, gen, val)
		}
		return cloneModelsCacheValue(val), err
	}

	now := time.Now()
	s.modelsCache.mu.Lock()
	if entry, ok := s.modelsCache.entries[key]; ok && !entry.cachedAt.IsZero() && now.Sub(entry.cachedAt) < modelsCacheStaleTTL {
		val := cloneModelsCacheValue(entry.val)
		if now.Sub(entry.cachedAt) >= modelsCacheFreshTTL && !s.modelsCache.refreshing[key] {
			if s.modelsCache.refreshing == nil {
				s.modelsCache.refreshing = make(map[modelsCacheKey]bool)
			}
			s.modelsCache.refreshing[key] = true
			gen := s.modelsCache.gen
			s.modelsCache.mu.Unlock()
			go func() {
				bgCtx, bgCancel := context.WithTimeout(s.serverBaseContext(), modelsCacheRefreshTimeout)
				defer bgCancel()
				defer func() {
					s.modelsCache.mu.Lock()
					delete(s.modelsCache.refreshing, key)
					s.modelsCache.mu.Unlock()
				}()
				freshVal, err := fetchFn(bgCtx)
				if err == nil && (cacheEmpty || len(freshVal.models) > 0) {
					s.storeModelsCache(key, gen, freshVal)
				}
			}()
			return val, nil
		}
		s.modelsCache.mu.Unlock()
		return val, nil
	}
	gen := s.modelsCache.gen
	s.modelsCache.mu.Unlock()

	val, err, _ := s.modelsCache.sf.Do(ctx, key, func() (modelsCacheValue, error) {
		s.modelsCache.mu.Lock()
		if entry, ok := s.modelsCache.entries[key]; ok && !entry.cachedAt.IsZero() && time.Since(entry.cachedAt) < modelsCacheStaleTTL {
			cached := cloneModelsCacheValue(entry.val)
			s.modelsCache.mu.Unlock()
			return cached, nil
		}
		s.modelsCache.mu.Unlock()

		sfCtx, sfCancel := context.WithTimeout(s.serverBaseContext(), modelsCacheRefreshTimeout)
		defer sfCancel()
		fetched, ferr := fetchFn(sfCtx)
		if ferr == nil && (cacheEmpty || len(fetched.models) > 0) {
			s.storeModelsCache(key, gen, fetched)
		}
		return fetched, ferr
	})
	if err != nil {
		return modelsCacheValue{}, err
	}
	return cloneModelsCacheValue(val), nil
}

// PrewarmSettingsTopo warms the settings topology snapshot asynchronously
// so the first client GET /api/settings request does not block on probes.
func (s *HTTPServer) PrewarmSettingsTopo() {
	if s == nil {
		return
	}
	go func() {
		bgCtx, bgCancel := context.WithTimeout(s.serverBaseContext(), settingsTopoRefreshTimeout)
		defer bgCancel()
		_, _, _ = s.loadSettingsTopoSnapshot(bgCtx, true)
	}()
}

func (s *HTTPServer) invalidateSettingsTopoCache() {
	if s == nil {
		return
	}
	s.settingsTopoCacheMu.Lock()
	s.settingsTopoGen++
	s.settingsTopoCachedAt = time.Time{}
	s.settingsTopoCacheMu.Unlock()
}

type settingsTopoSnapshot struct {
	harnesses    []hub.HarnessInfo
	meshPeers    []meshPeerView
	localCap     execplane.PeerCapability
	capsByPeerID map[string]execplane.PeerCapability
	extraCaps    []execplane.PeerCapability
}

func (s *HTTPServer) computeSettingsTopo(ctx context.Context) (settingsTopoSnapshot, int64, int64) {
	if s.settingsTopoComputeOverride != nil {
		return s.settingsTopoComputeOverride(ctx)
	}
	var (
		snap        settingsTopoSnapshot
		harnessesMs int64
		peerCapsMs  int64
		wg          sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		t := time.Now()
		snap.harnesses = s.hub.Harnesses(ctx)
		harnessesMs = time.Since(t).Milliseconds()
	}()
	go func() {
		defer wg.Done()
		t := time.Now()
		snap.meshPeers, snap.localCap, snap.capsByPeerID, snap.extraCaps = s.currentMeshPeersSnapshotWithAllCaps(ctx)
		peerCapsMs = time.Since(t).Milliseconds()
	}()
	wg.Wait()
	snap.harnesses = s.enrichHarnessesWithMeshSnapshot(snap.harnesses, snap.meshPeers, snap.capsByPeerID)
	return snap, harnessesMs, peerCapsMs
}

func (s *HTTPServer) loadSettingsTopoSnapshot(ctx context.Context, allowCached bool) (settingsTopoSnapshot, int64, int64) {
	if !allowCached {
		s.settingsTopoCacheMu.Lock()
		gen := s.settingsTopoGen
		s.settingsTopoCacheMu.Unlock()
		snap, harnessesMs, peerCapsMs := s.computeSettingsTopo(ctx)
		s.settingsTopoCacheMu.Lock()
		if s.settingsTopoGen == gen {
			s.settingsTopoHarnesses = snap.harnesses
			s.settingsTopoMeshPeers = snap.meshPeers
			s.settingsTopoLocalCap = snap.localCap
			s.settingsTopoCapsByID = snap.capsByPeerID
			s.settingsTopoExtraCaps = snap.extraCaps
			s.settingsTopoCachedAt = time.Now()
		}
		s.settingsTopoCacheMu.Unlock()
		return snap, harnessesMs, peerCapsMs
	}
	for {
		now := time.Now()
		s.settingsTopoCacheMu.Lock()
		if !s.settingsTopoCachedAt.IsZero() && now.Sub(s.settingsTopoCachedAt) < settingsTopoStaleTTL {
			snap := settingsTopoSnapshot{
				harnesses:    s.settingsTopoHarnesses,
				meshPeers:    s.settingsTopoMeshPeers,
				localCap:     s.settingsTopoLocalCap,
				capsByPeerID: s.settingsTopoCapsByID,
				extraCaps:    s.settingsTopoExtraCaps,
			}
			if now.Sub(s.settingsTopoCachedAt) >= settingsTopoFreshTTL && !s.settingsTopoRefreshing {
				s.settingsTopoRefreshing = true
				gen := s.settingsTopoGen
				s.settingsTopoCacheMu.Unlock()
				go func() {
					bgCtx, bgCancel := context.WithTimeout(s.serverBaseContext(), settingsTopoRefreshTimeout)
					defer bgCancel()
					fresh, _, _ := s.computeSettingsTopo(bgCtx)
					s.settingsTopoCacheMu.Lock()
					if s.settingsTopoGen == gen {
						s.settingsTopoHarnesses = fresh.harnesses
						s.settingsTopoMeshPeers = fresh.meshPeers
						s.settingsTopoLocalCap = fresh.localCap
						s.settingsTopoCapsByID = fresh.capsByPeerID
						s.settingsTopoExtraCaps = fresh.extraCaps
						s.settingsTopoCachedAt = time.Now()
					}
					s.settingsTopoRefreshing = false
					if s.settingsTopoWaitCh != nil {
						close(s.settingsTopoWaitCh)
						s.settingsTopoWaitCh = nil
					}
					s.settingsTopoCacheMu.Unlock()
				}()
				return snap, 0, 0
			}
			s.settingsTopoCacheMu.Unlock()
			return snap, 0, 0
		}
		if s.settingsTopoRefreshing {
			if s.settingsTopoWaitCh == nil {
				s.settingsTopoWaitCh = make(chan struct{})
			}
			waitCh := s.settingsTopoWaitCh
			s.settingsTopoCacheMu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return s.computeSettingsTopo(ctx)
			}
		}
		s.settingsTopoRefreshing = true
		waitCh := make(chan struct{})
		s.settingsTopoWaitCh = waitCh
		gen := s.settingsTopoGen
		s.settingsTopoCacheMu.Unlock()

		snap, harnessesMs, peerCapsMs := s.computeSettingsTopo(ctx)
		s.settingsTopoCacheMu.Lock()
		if s.settingsTopoGen == gen && ctx.Err() == nil {
			s.settingsTopoHarnesses = snap.harnesses
			s.settingsTopoMeshPeers = snap.meshPeers
			s.settingsTopoLocalCap = snap.localCap
			s.settingsTopoCapsByID = snap.capsByPeerID
			s.settingsTopoExtraCaps = snap.extraCaps
			s.settingsTopoCachedAt = time.Now()
		}
		s.settingsTopoRefreshing = false
		if s.settingsTopoWaitCh == waitCh {
			close(waitCh)
			s.settingsTopoWaitCh = nil
		}
		s.settingsTopoCacheMu.Unlock()
		return snap, harnessesMs, peerCapsMs
	}
}

type meshReadyHarnessEntry struct {
	ID    string               `json:"id"`
	Label string               `json:"label"`
	Peers []hub.HarnessPeerRef `json:"peers"`
}

type settingsIntranetDTO struct {
	AllowPeerAccess bool `json:"allowPeerAccess"`
}

type settingsOnboardingDTO struct {
	Completed           bool                    `json:"completed"`
	NeedsSetup          bool                    `json:"needsSetup"`
	MeshInitialized     bool                    `json:"meshInitialized"`
	LocalSetupCompleted bool                    `json:"localSetupCompleted"`
	NeedsLocalSetup     bool                    `json:"needsLocalSetup"`
	InstalledHarnesses  []string                `json:"installedHarnesses"`
	MeshReadyHarnesses  []meshReadyHarnessEntry `json:"meshReadyHarnesses"`
	RecommendedTier     string                  `json:"recommendedTier"`
	DeviceName          string                  `json:"deviceName"`
	PriorityTier        string                  `json:"priorityTier"`
	MeshID              string                  `json:"meshId"`
}

type settingsResponseDTO struct {
	PrimaryBotID           string                            `json:"primaryBotId"`
	PinnedBots             []string                          `json:"pinnedBots"`
	PinnedBotsUpdatedAt    string                            `json:"pinnedBotsUpdatedAt"`
	DesktopHarness         string                            `json:"desktopHarness"`
	DesktopModel           string                            `json:"desktopModel"`
	SubagentHarness        string                            `json:"subagentHarness"`
	SubagentModel          string                            `json:"subagentModel"`
	BackgroundModel        hub.RedactedBackgroundModelConfig `json:"backgroundModel"`
	VoicePolishModel       hub.RedactedVoicePolishModelConfig `json:"voicePolishModel"`
	VoiceASR               hub.RedactedVoiceASRConfig         `json:"voiceAsr"`
	VoicePrefs             hub.RedactedVoicePrefsConfig       `json:"voicePrefs"`
	DefaultHarness         string                            `json:"defaultHarness"`
	CustomHarnesses        []config.CustomHarnessConfig      `json:"customHarnesses"`
	DefaultPermissionMode      string                            `json:"defaultPermissionMode"`
	DefaultRunningSendMode     string                            `json:"defaultRunningSendMode"`
	CoordinatorCanApprove      bool                              `json:"coordinatorCanApprove"`
	DefaultTimezone            string                            `json:"defaultTimezone"`
	DefaultTimezoneUpdatedAt   string                            `json:"defaultTimezoneUpdatedAt,omitempty"`
	RoutineTimezones           hub.RoutineTimezoneSummary        `json:"routineTimezones"`
	StrictHarnessIsolation     bool                              `json:"strictHarnessIsolation"`
	ComposerPredictionsEnabled bool                              `json:"composerPredictionsEnabled"`
	UIMode                 *config.UIModeConfig              `json:"uiMode"`
	ResolvedUIMode         config.ResolvedUIMode             `json:"resolvedUiMode"`
	DefaultModel           string                            `json:"defaultModel"`
	DefaultModels          map[string]string                 `json:"defaultModels"`
	SharedUserMD           string                            `json:"sharedUserMd"`
	SharedUserMDStats      hub.SharedUserMDStats             `json:"sharedUserMdStats"`
	Memory                 hub.RedactedMemoryConfig          `json:"memory"`
	SessionContext         *config.SessionContextConfig      `json:"sessionContext"`
	ShowContextStats       bool                              `json:"showContextStats"`
	Node                   hub.NodeSettingsSnapshot          `json:"node"`
	Desktop                hub.DesktopSharingSettings        `json:"desktop"`
	Intranet               settingsIntranetDTO               `json:"intranet"`
	Mesh                   hub.MeshStatus                    `json:"mesh"`
	Harnesses              []hub.HarnessInfo                 `json:"harnesses"`
	CanResetDesktopMode    bool                              `json:"canResetDesktopMode"`
	Onboarding             settingsOnboardingDTO             `json:"onboarding"`
}

func (s *HTTPServer) handleSettings(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	s.handleSettingsWithOptions(w, r, true)
}
func (s *HTTPServer) handleSettingsWithOptions(w http.ResponseWriter, r *http.Request, allowCachedTopo bool) {
	tStart := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if r.URL.Query().Get("fresh") == "1" {
		harness.InvalidateAuthCache()
		s.invalidateSettingsTopoCache()
		allowCachedTopo = false
	}
	defaultModel, defaultModels := s.hub.DefaultModelsSnapshot()
	deskHarness, deskModel := s.hub.DesktopWorkerSnapshot()
	subHarness, subModel := s.hub.SubagentWorkerSnapshot()
	topo, harnessesMs, peerCapsMs := s.loadSettingsTopoSnapshot(ctx, allowCachedTopo)
	harnesses := topo.harnesses
	localCap := topo.localCap
	extraCaps := topo.extraCaps
	installedIDs := make([]string, 0, len(harnesses))
	meshReadyHarnesses := make([]meshReadyHarnessEntry, 0)
	for _, hi := range harnesses {
		if hi.Installed || len(hi.MeshInstalledPeers) > 0 {
			installedIDs = append(installedIDs, hi.ID)
		}
		readyPeers := hi.MeshReadyPeers
		if len(readyPeers) == 0 {
			readyPeers = hi.MeshInstalledPeers
		}
		if len(readyPeers) > 0 {
			meshReadyHarnesses = append(meshReadyHarnesses, meshReadyHarnessEntry{ID: hi.ID, Label: hi.Label, Peers: append([]hub.HarnessPeerRef(nil), readyPeers...)})
		}
	}
	tMeta := time.Now()
	completed := s.hub.OnboardingCompleted()
	hasConversation := completed
	if !completed {
		hasConversation = s.hub.HasAnyConversation()
	}
	localSetupCompleted := s.hub.LocalSetupCompleted()
	_, syncPeers, _, _ := s.hub.ClusterSyncSnapshot()
	hasSyncPeers := len(syncPeers) > 0
	meshInitialized := completed || hasConversation || hasSyncPeers
	hasOtherPrimary := false
	for _, c := range extraCaps {
		if c.Online && strings.EqualFold(strings.TrimSpace(c.PriorityTier), protocol.PeerPriorityPrimary) {
			hasOtherPrimary = true
			break
		}
	}
	recommendedTier, nodeSnap, sessionCtx := s.hub.RecommendedPriorityTier(hasOtherPrimary, localCap.OnBattery), s.hub.NodeSettings(), s.hub.SessionContextConfig()
	pinnedBots, pinnedBotsUpdatedAt := s.hub.PinnedBotsSnapshot()
	metaMs := time.Since(tMeta).Milliseconds()
	tMem := time.Now()
	memCfg := s.hub.MemoryConfig()
	memMs := time.Since(tMem).Milliseconds()
	tMesh := time.Now()
	meshSt := s.meshStatus()
	meshMs := time.Since(tMesh).Milliseconds()
	if totalMs := time.Since(tStart).Milliseconds(); totalMs >= slowHTTPAPIThreshold.Milliseconds() {
		s.logDiag("warn", "perf", "settings_perf_breakdown", map[string]string{
			"totalMs":     strconv.FormatInt(totalMs, 10),
			"harnessesMs": strconv.FormatInt(harnessesMs, 10),
			"peerCapsMs":  strconv.FormatInt(peerCapsMs, 10),
			"metaMs":      strconv.FormatInt(metaMs, 10),
			"memoryMs":    strconv.FormatInt(memMs, 10),
			"meshMs":      strconv.FormatInt(meshMs, 10),
		})
	}
	writeJSON(w, http.StatusOK, settingsResponseDTO{
		PrimaryBotID:           s.hub.PrimaryBotID(),
		PinnedBots:             pinnedBots,
		PinnedBotsUpdatedAt:    pinnedBotsUpdatedAt,
		DesktopHarness:         deskHarness,
		DesktopModel:           deskModel,
		SubagentHarness:        subHarness,
		SubagentModel:          subModel,
		BackgroundModel:        s.hub.BackgroundModelConfig(),
		VoicePolishModel:       s.hub.VoicePolishModelConfig(),
		VoiceASR:               s.hub.VoiceASRConfig(),
		VoicePrefs:             s.hub.VoicePrefsConfig(),
		DefaultHarness:         s.hub.DefaultHarness(),
		CustomHarnesses:        s.hub.CustomHarnesses(),
		DefaultPermissionMode:      s.hub.DefaultPermissionMode(),
		DefaultRunningSendMode:     s.hub.DefaultRunningSendMode(),
		CoordinatorCanApprove:      s.hub.CoordinatorCanApprove(),
		DefaultTimezone:            s.hub.DefaultTimezone(),
		DefaultTimezoneUpdatedAt:   s.hub.DefaultTimezoneUpdatedAt(),
		RoutineTimezones:           s.hub.RoutineTimezoneSummary(),
		StrictHarnessIsolation:     s.hub.StrictHarnessIsolation(),
		ComposerPredictionsEnabled: s.hub.ComposerPredictionsEnabled(),
		UIMode:                 s.hub.UIMode(),
		ResolvedUIMode:         s.hub.ResolvedUIMode(""),
		DefaultModel:           defaultModel,
		DefaultModels:          defaultModels,
		SharedUserMD:           s.hub.SharedUserMD(),
		SharedUserMDStats:      s.hub.SharedUserMDStats(),
		Memory:                 memCfg,
		SessionContext:         sessionCtx,
		ShowContextStats:       sessionCtx.ShouldShowContextStats(),
		Node:                   nodeSnap,
		Desktop:                s.hub.DesktopSharingSnapshot(),
		Intranet:               settingsIntranetDTO{AllowPeerAccess: s.peerIntranetAllowed()},
		Mesh:                   meshSt,
		Harnesses:              harnesses,
		CanResetDesktopMode:    DesktopResetFunc != nil,
		Onboarding: settingsOnboardingDTO{
			Completed:           completed,
			NeedsSetup:          (!completed && !hasConversation) || !localSetupCompleted,
			MeshInitialized:     meshInitialized,
			LocalSetupCompleted: localSetupCompleted,
			NeedsLocalSetup:     !localSetupCompleted,
			InstalledHarnesses:  installedIDs,
			MeshReadyHarnesses:  meshReadyHarnesses,
			RecommendedTier:     recommendedTier,
			DeviceName:          nodeSnap.Name,
			PriorityTier:        nodeSnap.PriorityTier,
			MeshID:              s.meshFingerprint(),
		},
	})
}
func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func settingsPatchFields(body settingsBody) []string {
	var fields []string
	if body.PrimaryBotID != nil {
		fields = append(fields, "primaryBotId")
	}
	if body.PinnedBots != nil {
		fields = append(fields, "pinnedBots")
	}
	if body.DefaultHarness != nil {
		fields = append(fields, "defaultHarness")
	}
	if body.CustomHarnesses != nil {
		fields = append(fields, "customHarnesses")
	}
	if body.DefaultPermissionMode != nil {
		fields = append(fields, "defaultPermissionMode")
	}
	if body.DefaultRunningSendMode != nil {
		fields = append(fields, "defaultRunningSendMode")
	}
	if body.CoordinatorCanApprove != nil {
		fields = append(fields, "coordinatorCanApprove")
	}
	if body.DefaultTimezone != nil {
		fields = append(fields, "defaultTimezone")
	}
	if body.SyncPinnedRoutines != nil {
		fields = append(fields, "syncPinnedRoutines")
	}
	if body.StrictHarnessIsolation != nil {
		fields = append(fields, "strictHarnessIsolation")
	}
	if body.ComposerPredictionsEnabled != nil {
		fields = append(fields, "composerPredictionsEnabled")
	}
	if body.UIMode != nil {
		fields = append(fields, "uiMode")
	}
	if body.DefaultModel != nil {
		fields = append(fields, "defaultModel")
	}
	if body.DefaultModels != nil {
		fields = append(fields, "defaultModels")
	}
	if body.DefaultModelsPatch != nil {
		fields = append(fields, "defaultModelsPatch")
	}
	if body.DesktopHarness != nil {
		fields = append(fields, "desktopHarness")
	}
	if body.DesktopModel != nil {
		fields = append(fields, "desktopModel")
	}
	if body.SubagentHarness != nil {
		fields = append(fields, "subagentHarness")
	}
	if body.SubagentModel != nil {
		fields = append(fields, "subagentModel")
	}
	if body.BackgroundModel != nil {
		fields = append(fields, "backgroundModel")
	}
	if body.VoicePolishModel != nil {
		fields = append(fields, "voicePolishModel")
	}
	if body.VoiceASR != nil {
		fields = append(fields, "voiceAsr")
	}
	if body.VoicePrefs != nil {
		fields = append(fields, "voicePrefs")
	}
	if body.SharedUserMD != nil {
		fields = append(fields, "sharedUserMd")
	}
	if body.OnboardingCompleted != nil {
		fields = append(fields, "onboardingCompleted")
	}
	if body.LocalSetupCompleted != nil {
		fields = append(fields, "localSetupCompleted")
	}
	if body.Memory != nil {
		fields = append(fields, "memory")
	}
	if body.SessionContext != nil {
		fields = append(fields, "sessionContext")
	}
	if body.ShowContextStats != nil {
		fields = append(fields, "showContextStats")
	}
	if body.Node != nil {
		fields = append(fields, "node")
	}
	if body.Desktop != nil {
		fields = append(fields, "desktop")
	}
	if body.Intranet != nil {
		fields = append(fields, "intranet")
	}
	return fields
}
func (s *HTTPServer) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	isDryRun := queryBool(r, "dryRun")
	if (!isBotPrincipal(p) || isDryRun) && s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var body settingsBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if body.DefaultModels != nil && body.DefaultModelsPatch != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot specify both defaultModels and defaultModelsPatch"})
		return
	}
	curPrimaryBotID := s.hub.PrimaryBotID()
	nextPrimaryBotID := curPrimaryBotID
	if body.PrimaryBotID != nil {
		trimmed := strings.TrimSpace(*body.PrimaryBotID)
		if trimmed == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "primaryBotId cannot be empty"})
			return
		}
		if _, ok := s.hub.GetBot(trimmed); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "primaryBotId bot not found"})
			return
		}
		nextPrimaryBotID = trimmed
	}
	if body.CoordinatorCanApprove != nil && !canPrincipalProxyPeer(p) {
		writeForbidden(w, "approval_permission_required", "only an administrator or full-access device can change global coordinatorCanApprove")
		return
	}
	hasDeviceGatePatch := body.Desktop != nil || body.Intranet != nil || (body.Node != nil && (body.Node.PriorityTier != nil || body.Node.PriorityWeight != nil || body.Node.Permissions != nil || body.Node.MaxPermissionMode != nil))
	if hasDeviceGatePatch && !canPrincipalProxyPeer(p) {
		writeForbidden(w, "device_gate_admin_required", "only an administrator or full-access device can change device gates")
		return
	}
	if isBotPrincipal(p) && !isDryRun {
		writeForbidden(w, "settings_card_required", "bot tokens cannot directly modify global or host settings; propose changes via send_card(kind=\"settings\", ...) so the user can review and confirm")
		return
	}
	if body.CustomHarnesses != nil {
		if _, err := config.NormalizeCustomHarnesses(*body.CustomHarnesses, harness.BuiltinHarnessIDs()); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	curDefaultHarness := s.hub.DefaultHarness()
	nextDefaultHarness := curDefaultHarness
	if body.CustomHarnesses != nil {
		if err := s.hub.SetCustomHarnesses(*body.CustomHarnesses); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.DefaultHarness != nil {
		if trimmed := strings.TrimSpace(*body.DefaultHarness); trimmed != "" {
			if err := s.hub.ValidateHarnessKey(trimmed); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if trimmed != curDefaultHarness {
				if err := s.hub.ValidateHarnessInstalled(trimmed); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
					return
				}
			}
			nextDefaultHarness = trimmed
		} else {
			nextDefaultHarness = s.hub.EffectiveDetectedDefaultHarness()
		}
	}
	curDefaultModel, curPerHarness := s.hub.DefaultModelsSnapshot()
	nextDefaultModel := curDefaultModel
	if body.DefaultModel != nil {
		nextDefaultModel = strings.TrimSpace(*body.DefaultModel)
		if err := config.ValidateModelID(nextDefaultModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	nextPerHarness := make(map[string]string, len(curPerHarness))
	for k, v := range curPerHarness {
		nextPerHarness[k] = v
	}
	syncModelsOnHarnessSwitch := false
	if body.DefaultModels != nil {
		nextPerHarness = make(map[string]string, len(body.DefaultModels))
		for _, k := range sortedMapKeys(body.DefaultModels) {
			v := strings.TrimSpace(body.DefaultModels[k])
			if v == "" {
				continue
			}
			if err := s.hub.ValidateHarnessKey(k); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if err := config.ValidateModelID(v); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			nextPerHarness[k] = v
		}
	} else if body.DefaultModelsPatch != nil {
		for _, rawK := range sortedMapKeys(body.DefaultModelsPatch) {
			k := strings.TrimSpace(rawK)
			if err := s.hub.ValidateHarnessKey(k); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			v := strings.TrimSpace(body.DefaultModelsPatch[rawK])
			if err := config.ValidateModelID(v); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if v == "" {
				delete(nextPerHarness, k)
			} else {
				nextPerHarness[k] = v
			}
		}
		if body.DefaultModel == nil {
			if rawCur, patched := body.DefaultModelsPatch[nextDefaultHarness]; patched {
				nextDefaultModel = strings.TrimSpace(rawCur)
			} else if body.DefaultHarness != nil && !strings.EqualFold(curDefaultHarness, nextDefaultHarness) {
				nextDefaultModel = nextPerHarness[nextDefaultHarness]
			}
		}
	} else if body.DefaultHarness != nil && body.DefaultModel == nil {
		if curDefaultHarness != "" && !strings.EqualFold(curDefaultHarness, nextDefaultHarness) {
			if nextPerHarness[curDefaultHarness] == "" && curDefaultModel != "" {
				oldCfg := &config.HubConfig{DefaultHarness: curDefaultHarness, DefaultModel: curDefaultModel}
				if oldCfg.DefaultModelFor(curDefaultHarness) != "" {
					nextPerHarness[curDefaultHarness] = curDefaultModel
				}
			}
			nextDefaultModel = nextPerHarness[nextDefaultHarness]
			syncModelsOnHarnessSwitch = true
		}
	} else if body.DefaultModel != nil && body.DefaultModels == nil && body.DefaultModelsPatch == nil {
		if nextDefaultHarness != "" {
			if nextDefaultModel == "" {
				delete(nextPerHarness, nextDefaultHarness)
			} else {
				nextPerHarness[nextDefaultHarness] = nextDefaultModel
			}
		}
	}
	curDeskHarness, curDeskModel := s.hub.DesktopWorkerSnapshot()
	nextDeskHarness, nextDeskModel := curDeskHarness, curDeskModel
	if body.DesktopHarness != nil {
		if nextDeskHarness = strings.TrimSpace(*body.DesktopHarness); nextDeskHarness != "" {
			if err := s.hub.ValidateHarnessKey(nextDeskHarness); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
	}
	if body.DesktopModel != nil {
		nextDeskModel = strings.TrimSpace(*body.DesktopModel)
		if err := config.ValidateModelID(nextDeskModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	curSubHarness, curSubModel := s.hub.SubagentWorkerSnapshot()
	nextSubHarness, nextSubModel := curSubHarness, curSubModel
	if body.SubagentHarness != nil {
		if nextSubHarness = strings.TrimSpace(*body.SubagentHarness); nextSubHarness != "" {
			if err := s.hub.ValidateHarnessKey(nextSubHarness); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
	}
	if body.SubagentModel != nil {
		nextSubModel = strings.TrimSpace(*body.SubagentModel)
		if err := config.ValidateModelID(nextSubModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.BackgroundModel != nil {
		if err := s.hub.ValidateBackgroundModelPatch(*body.BackgroundModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.VoicePolishModel != nil {
		if err := s.hub.ValidateVoicePolishModelPatch(*body.VoicePolishModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.VoiceASR != nil {
		if err := s.hub.ValidateVoiceASRPatch(*body.VoiceASR); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.VoicePrefs != nil {
		if err := s.hub.ValidateVoicePrefsPatch(*body.VoicePrefs); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.Memory != nil {
		if err := s.hub.ValidateMemoryConfigPatch(*body.Memory); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	var scPatch *config.SessionContextConfig
	if body.SessionContext != nil {
		scPatch = &body.SessionContext.SessionContextConfig
	}
	if body.ShowContextStats != nil {
		zzSet(scPatch == nil, &scPatch, &config.SessionContextConfig{})
		if scPatch.ShowContextStats == nil {
			v := *body.ShowContextStats
			scPatch.ShowContextStats = &v
		}
	}
	if scPatch != nil {
		if err := config.ValidateSessionContextConfig(scPatch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.Node != nil {
		if body.Node.PriorityTier != nil {
			if _, err := protocol.NormalizePriorityTier(*body.Node.PriorityTier); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.PriorityWeight != nil {
			if err := protocol.ValidatePriorityWeight(*body.Node.PriorityWeight); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.Permissions != nil {
			if _, err := node.ValidatePermissionsList(*body.Node.Permissions); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.MaxPermissionMode != nil {
			if _, err := config.NormalizePermissionMode(*body.Node.MaxPermissionMode); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
	}
	if queryBool(r, "validate") {
		vctx, vcancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer vcancel()
		if body.DefaultHarness != nil && strings.TrimSpace(*body.DefaultHarness) != "" {
			if err := s.hub.ValidateHarnessReady(vctx, nextDefaultHarness); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.DefaultModel != nil && nextDefaultModel != "" {
			if err := s.hub.ValidateGlobalDefaultModel(vctx, nextDefaultHarness, nextDefaultModel); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.DefaultModelsPatch != nil {
			for _, rawK := range sortedMapKeys(body.DefaultModelsPatch) {
				k, v := strings.TrimSpace(rawK), strings.TrimSpace(body.DefaultModelsPatch[rawK])
				if v == "" {
					continue
				}
				if err := s.hub.ValidateHarnessReady(vctx, k); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
					return
				}
				if err := s.hub.ValidateModelForHarness(vctx, k, v); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
					return
				}
			}
		} else if body.DefaultModels != nil {
			for _, k := range sortedMapKeys(nextPerHarness) {
				v := nextPerHarness[k]
				if v == "" {
					continue
				}
				if err := s.hub.ValidateHarnessReady(vctx, k); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
					return
				}
				if err := s.hub.ValidateModelForHarness(vctx, k, v); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
					return
				}
			}
		}
		if body.DesktopHarness != nil && nextDeskHarness != "" {
			if err := s.hub.ValidateHarnessReady(vctx, nextDeskHarness); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if desktopTargetChanged := nextDeskHarness != curDeskHarness || (nextDeskHarness == "" && nextDefaultHarness != curDefaultHarness); (body.DesktopModel != nil || desktopTargetChanged) && nextDeskModel != "" {
			target := nextDeskHarness
			target = cmp.Or(target, nextDefaultHarness)
			if err := s.hub.ValidateModelForHarness(vctx, target, nextDeskModel); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.SubagentHarness != nil && nextSubHarness != "" {
			if err := s.hub.ValidateHarnessReady(vctx, nextSubHarness); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if subagentTargetChanged := nextSubHarness != curSubHarness || (nextSubHarness == "" && nextDefaultHarness != curDefaultHarness); (body.SubagentModel != nil || subagentTargetChanged) && nextSubModel != "" {
			target := cmp.Or(nextSubHarness, nextDefaultHarness)
			if err := s.hub.ValidateModelForHarness(vctx, target, nextSubModel); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
	}
	if isDryRun {
		writeJSON(w, http.StatusOK, map[string]any{"dryRun": true, "valid": true, "primaryBotId": nextPrimaryBotID, "defaultHarness": nextDefaultHarness, "defaultModel": nextDefaultModel, "defaultModels": nextPerHarness, "desktopHarness": nextDeskHarness, "desktopModel": nextDeskModel, "subagentHarness": nextSubHarness, "subagentModel": nextSubModel, "affectedBots": s.hub.PreviewDefaultModelsImpactForHarness(nextDefaultHarness, nextDefaultModel, nextPerHarness)})
		return
	}
	s.hub.BeginSettingsBatch()
	defer s.hub.EndSettingsBatch()
	if body.PrimaryBotID != nil {
		if err := s.hub.SetPrimaryBotID(nextPrimaryBotID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.PinnedBots != nil {
		if _, _, err := s.hub.SetPinnedBots(*body.PinnedBots); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.DesktopHarness != nil || body.DesktopModel != nil {
		if err := s.hub.SetDesktopWorker(nextDeskHarness, nextDeskModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.SubagentHarness != nil || body.SubagentModel != nil {
		if err := s.hub.SetSubagentWorker(nextSubHarness, nextSubModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.BackgroundModel != nil {
		if err := s.hub.SetBackgroundModelConfig(*body.BackgroundModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.VoicePolishModel != nil {
		if err := s.hub.SetVoicePolishModelConfig(*body.VoicePolishModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.VoiceASR != nil {
		if err := s.hub.SetVoiceASRConfig(*body.VoiceASR); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.VoicePrefs != nil {
		if err := s.hub.SetVoicePrefsConfig(*body.VoicePrefs); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.CustomHarnesses != nil {
		if err := s.hub.SetCustomHarnesses(*body.CustomHarnesses); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	updateModels := body.DefaultModel != nil || body.DefaultModels != nil || body.DefaultModelsPatch != nil || syncModelsOnHarnessSwitch
	if body.DefaultHarness != nil && updateModels {
		if err := s.hub.SetDefaultHarnessAndModels(*body.DefaultHarness, nextDefaultModel, nextPerHarness); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		updateModels = false
	} else if body.DefaultHarness != nil {
		if err := s.hub.SetDefaultHarness(*body.DefaultHarness); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.DefaultPermissionMode != nil {
		if err := s.hub.SetDefaultPermissionMode(*body.DefaultPermissionMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.DefaultRunningSendMode != nil {
		if err := s.hub.SetDefaultRunningSendMode(*body.DefaultRunningSendMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.CoordinatorCanApprove != nil {
		if err := s.hub.SetCoordinatorCanApprove(*body.CoordinatorCanApprove); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	var syncPinnedMode string
	if body.SyncPinnedRoutines != nil {
		var err error
		if syncPinnedMode, err = config.NormalizeRoutineTimezoneSyncMode(*body.SyncPinnedRoutines); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.DefaultTimezone != nil {
		if _, err := config.NormalizeTimezone(*body.DefaultTimezone); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.MigrateFromTimezone != nil && strings.TrimSpace(*body.MigrateFromTimezone) != "" {
		if _, err := config.NormalizeTimezone(*body.MigrateFromTimezone); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	prevDefaultTimezone := s.hub.DefaultTimezone()
	if syncPinnedMode == config.RoutineTimezoneSyncSet {
		effectiveNextTZ := prevDefaultTimezone
		if body.DefaultTimezone != nil {
			effectiveNextTZ = strings.TrimSpace(*body.DefaultTimezone)
		}
		if effectiveNextTZ == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "syncPinnedRoutines \"set\" requires a non-empty defaultTimezone"})
			return
		}
	}
	if body.DefaultTimezone != nil {
		if err := s.hub.SetDefaultTimezone(*body.DefaultTimezone); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if syncPinnedMode != "" && syncPinnedMode != config.RoutineTimezoneSyncNone {
		fromTZ := prevDefaultTimezone
		if body.MigrateFromTimezone != nil && strings.TrimSpace(*body.MigrateFromTimezone) != "" {
			fromTZ = strings.TrimSpace(*body.MigrateFromTimezone)
		}
		toTZ := s.hub.DefaultTimezone()
		if _, err := s.hub.MigratePinnedRoutineTimezones(fromTZ, toTZ, syncPinnedMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.StrictHarnessIsolation != nil {
		if err := s.hub.SetStrictHarnessIsolation(*body.StrictHarnessIsolation); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.ComposerPredictionsEnabled != nil {
		if err := s.hub.SetComposerPredictionsEnabled(*body.ComposerPredictionsEnabled); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.UIMode != nil {
		if err := s.hub.SetUIMode(body.UIMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if updateModels {
		if err := s.hub.SetDefaultModels(nextDefaultModel, nextPerHarness); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.SharedUserMD != nil {
		if err := s.hub.SetSharedUserMD(*body.SharedUserMD); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.OnboardingCompleted != nil {
		if err := s.hub.SetOnboardingCompleted(*body.OnboardingCompleted); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.LocalSetupCompleted != nil {
		if err := s.hub.SetLocalSetupCompleted(*body.LocalSetupCompleted); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.Memory != nil {
		if err := s.hub.SetMemoryConfig(*body.Memory); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if scPatch != nil {
		if err := s.hub.SetSessionContextConfig(scPatch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.Node != nil {
		if body.Node.Name != nil {
			if err := s.hub.SetNodeName(*body.Node.Name); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if err := s.hub.SetNodePriority(body.Node.PriorityTier, body.Node.PriorityWeight); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if body.Node.Permissions != nil {
			if err := s.hub.SetNodePermissions(*body.Node.Permissions); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.MaxPermissionMode != nil {
			if err := s.hub.SetNodeMaxPermissionMode(*body.Node.MaxPermissionMode); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		s.hub.BroadcastEvent("settings_changed", "", map[string]any{"section": "node"})
		s.wakeFleetHeartbeat()
	}
	if body.Desktop != nil {
		if _, err := s.hub.SetDesktopSharing(body.Desktop.AllowPeerView, body.Desktop.AllowPeerControl); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.Intranet != nil {
		snap, err := s.hub.SetIntranetAllowPeerAccess(body.Intranet.AllowPeerAccess)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if !snap.AllowPeerAccess && s.intranetMesh != nil {
			s.intranetMesh.DisconnectAllPeers()
		}
	}
	if body.DefaultHarness != nil || body.CustomHarnesses != nil || body.Node != nil || body.Intranet != nil {
		s.invalidateSettingsTopoCache()
	}
	if body.DefaultHarness != nil || body.CustomHarnesses != nil || body.DefaultModel != nil || len(body.DefaultModels) > 0 || len(body.DefaultModelsPatch) > 0 {
		s.invalidateModelsCache()
	}
	if body.Desktop != nil {
		s.invalidatePeerDesktopStateCache("")
	}
	if body.Intranet != nil {
		s.invalidateIntranetServicesCache()
	}
	s.invalidateBootstrapSubCache("settings")
	_ = s.hub.FlushConfigPersistNoSync()
	s.handleSettingsWithOptions(w, r, true)
}
func (s *HTTPServer) handleTestBackgroundModel(w http.ResponseWriter, r *http.Request) {
	var patch *hub.BackgroundModelConfigPatch
	if r.Body != nil && r.ContentLength != 0 {
		var body hub.BackgroundModelConfigPatch
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
		zzSet(body.Provider != nil || body.Harness != nil || body.Model != nil || body.BaseURL != nil || body.APIKey != nil || body.ClearAPIKey != nil, &patch, &body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	if !isPeerForwardedRequest(r) {
		if target, err := s.hub.ResolveBackgroundModelTarget("", patch); err == nil {
			if res, handled := s.tryForwardBackgroundModelTest(ctx, r, "/api/settings/background-model/test", target, patch); handled {
				writeJSON(w, http.StatusOK, res)
				return
			}
		}
	}
	res := s.hub.TestBackgroundModel(ctx, patch)
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleTestVoicePolishModel(w http.ResponseWriter, r *http.Request) {
	var patch *hub.BackgroundModelConfigPatch
	if r.Body != nil && r.ContentLength != 0 {
		var body hub.BackgroundModelConfigPatch
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
		zzSet(body.Provider != nil || body.Harness != nil || body.Model != nil || body.BaseURL != nil || body.APIKey != nil || body.ClearAPIKey != nil, &patch, &body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	if !isPeerForwardedRequest(r) {
		if target, err := s.hub.ResolveVoicePolishTarget(patch); err == nil {
			if res, handled := s.tryForwardBackgroundModelTest(ctx, r, "/api/settings/voice-polish-model/test", target, patch); handled {
				writeJSON(w, http.StatusOK, res)
				return
			}
		}
	}
	res := s.hub.TestVoicePolishModel(ctx, patch)
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleVoicePolish(w http.ResponseWriter, r *http.Request) {
	var req hub.VoicePolishRequest
	if r.Body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "text is required"})
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "text is required"})
		return
	}
	if !isPeerForwardedRequest(r) {
		if target, err := s.hub.ResolveVoicePolishTarget(nil); err == nil {
			if fwdRes, handled, fwdErr := s.tryForwardVoicePolish(r.Context(), r, target, req); handled {
				if fwdErr != nil {
					writeJSON(w, http.StatusBadGateway, map[string]any{"error": fwdErr.Error()})
					return
				}
				writeJSON(w, http.StatusOK, fwdRes)
				return
			}
		}
	}
	res, err := s.hub.PolishVoiceTranscript(r.Context(), req)
	if err != nil {
		if errors.Is(err, hub.ErrVoicePolishTextEmpty) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if errors.Is(err, hub.ErrVoicePolishModelNotConfigured) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleTestVoiceASR(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var patch *hub.VoiceASRConfigPatch
	var hostLocal bool
	var hostLocalPatch *hub.HostLocalASRConfigPatch
	if r.Body != nil && r.ContentLength != 0 {
		var body struct {
			hub.VoiceASRConfigPatch
			HostLocal bool `json:"hostLocal,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
		hostLocal = body.HostLocal
		if hostLocal {
			if body.BaseURL != nil || body.Model != nil || body.APIKey != nil || body.APIKeyVaultRef != nil || body.ClearAPIKey != nil {
				hostLocalPatch = &hub.HostLocalASRConfigPatch{
					BaseURL:        body.BaseURL,
					Model:          body.Model,
					APIKey:         body.APIKey,
					APIKeyVaultRef: body.APIKeyVaultRef,
					ClearAPIKey:    body.ClearAPIKey,
				}
			}
		} else {
			zzSet(body.Provider != nil || body.LocalModel != nil || body.PreferredHost != nil || body.OwnerHostID != nil || body.BaseURL != nil || body.Model != nil || body.APIKey != nil || body.APIKeyVaultRef != nil || body.ClearAPIKey != nil, &patch, &body.VoiceASRConfigPatch)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if hostLocal {
		res := s.hub.TestHostLocalASR(ctx, hostLocalPatch)
		writeJSON(w, http.StatusOK, res)
		return
	}
	if !isPeerForwardedRequest(r) {
		_, cands, needsMesh, err := s.hub.ResolveVoiceASRCandidatesWithPatch(ctx, patch)
		if err != nil {
			writeJSON(w, http.StatusOK, hub.VoiceASRTestResult{OK: false, Error: err.Error()})
			return
		}
		if needsMesh {
			if len(cands) == 0 {
				writeJSON(w, http.StatusOK, hub.VoiceASRTestResult{OK: false, Error: hub.ErrVoiceASRHostOffline.Error()})
				return
			}
			fwdPatch := sanitizeVoiceASRPatchForPeerForward(patch)
			var (
				lastRes *hub.VoiceASRTestResult
				lastErr error
			)
			for _, cand := range cands {
				if ctx.Err() != nil {
					writeJSON(w, http.StatusOK, hub.VoiceASRTestResult{OK: false, Error: ctx.Err().Error()})
					return
				}
				if cand.IsLocal {
					res := s.hub.TestVoiceASR(ctx, patch)
					if res.OK {
						writeJSON(w, http.StatusOK, res)
						return
					}
					rCopy := res
					lastRes = &rCopy
					continue
				}
				res, fwdErr := s.forwardVoiceASRTestToPeer(ctx, cand.PeerID, fwdPatch)
				if fwdErr == nil && res != nil {
					if res.OK {
						writeJSON(w, http.StatusOK, res)
						return
					}
					lastRes = res
					continue
				}
				lastErr = fwdErr
			}
			if lastRes != nil {
				writeJSON(w, http.StatusOK, lastRes)
				return
			}
			if lastErr != nil {
				writeJSON(w, http.StatusOK, hub.VoiceASRTestResult{OK: false, Error: lastErr.Error()})
				return
			}
			writeJSON(w, http.StatusOK, hub.VoiceASRTestResult{OK: false, Error: hub.ErrVoiceASRHostOffline.Error()})
			return
		}
	}
	res := s.hub.TestVoiceASR(ctx, patch)
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleVoiceTranscribe(w http.ResponseWriter, r *http.Request) {
	const maxRequestBytes = 26 << 20 // 25 MiB audio + multipart overhead
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": hub.ErrVoiceASRAudioTooLarge.Error(), "code": "voice_asr_audio_too_large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid multipart form", "code": "invalid_multipart"})
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "audio file is required", "code": "voice_asr_audio_empty"})
		return
	}
	defer file.Close()

	audioBytes, err := io.ReadAll(io.LimitReader(file, (25<<20)+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read audio file", "code": "voice_asr_read_failed"})
		return
	}
	if len(audioBytes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": hub.ErrVoiceASRAudioEmpty.Error(), "code": "voice_asr_audio_empty"})
		return
	}
	if len(audioBytes) > (25 << 20) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": hub.ErrVoiceASRAudioTooLarge.Error(), "code": "voice_asr_audio_too_large"})
		return
	}

	filename := ""
	contentType := ""
	if header != nil {
		filename = header.Filename
		contentType = header.Header.Get("Content-Type")
	}
	var hotwords []string
	if r.MultipartForm != nil {
		for _, raw := range r.MultipartForm.Value["hotwords"] {
			for _, part := range strings.FieldsFunc(raw, func(c rune) bool {
				return c == '\n' || c == '\r' || c == ',' || c == ';'
			}) {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					hotwords = append(hotwords, trimmed)
				}
			}
		}
	}
	res, err := s.transcribeVoiceDistributed(r.Context(), r, hub.VoiceTranscribeRequest{
		Audio:       audioBytes,
		Filename:    filename,
		ContentType: contentType,
		Language:    r.FormValue("language"),
		Prompt:      r.FormValue("prompt"),
		Hotwords:    hotwords,
	})
	if err != nil {
		if errors.Is(err, hub.ErrVoiceASRAudioEmpty) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "voice_asr_audio_empty"})
			return
		}
		if errors.Is(err, hub.ErrVoiceASRAudioTooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": err.Error(), "code": "voice_asr_audio_too_large"})
			return
		}
		if errors.Is(err, hub.ErrVoiceASRNotConfigured) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "voice_asr_not_configured"})
			return
		}
		if errors.Is(err, hub.ErrVoiceASRTimeout) {
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": err.Error(), "code": "voice_asr_timeout"})
			return
		}
		if errors.Is(err, hub.ErrVoiceASRHostOffline) || errors.Is(err, hub.ErrLocalASRNotReady) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "voice_asr_host_offline"})
			return
		}
		if errors.Is(err, hub.ErrHubDraining) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "hub_draining"})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "voice_asr_upstream_error"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleHarnessInstallStart(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.PathValue("id"))
	if kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid harness id"})
		return
	}
	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var task harness.SetupTask
		ep := "/api/harnesses/" + url.PathEscape(kind) + "/install"
		if err := s.callPeerJSON(ctx, peerID, http.MethodPost, ep, map[string]any{}, &task); err != nil {
			writePeerProxyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, task)
		return
	}
	task, err := harness.StartInstall(kind)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleHarnessInstallStatus(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.PathValue("id"))
	if kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid harness id"})
		return
	}
	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var task harness.SetupTask
		ep := "/api/harnesses/" + url.PathEscape(kind) + "/install"
		if err := s.callPeerJSON(ctx, peerID, http.MethodGet, ep, nil, &task); err != nil {
			writePeerProxyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, task)
		return
	}
	writeJSON(w, http.StatusOK, harness.GetInstallStatus(kind))
}
func (s *HTTPServer) handleHarnessLoginStart(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.PathValue("id"))
	if kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid harness id"})
		return
	}
	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var task harness.SetupTask
		ep := "/api/harnesses/" + url.PathEscape(kind) + "/login?headless=1"
		if err := s.callPeerJSON(ctx, peerID, http.MethodPost, ep, map[string]any{}, &task); err != nil {
			writePeerProxyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, task)
		return
	}
	headless := r.URL.Query().Get("headless") == "1" || isPeerForwardedRequest(r)
	task, err := harness.StartLoginWithOptions(kind, harness.LoginOptions{NoOpenBrowser: headless})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleHarnessLoginStatus(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.PathValue("id"))
	if kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid harness id"})
		return
	}
	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var task harness.SetupTask
		ep := "/api/harnesses/" + url.PathEscape(kind) + "/login"
		if err := s.callPeerJSON(ctx, peerID, http.MethodGet, ep, nil, &task); err != nil {
			writePeerProxyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, task)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, harness.GetLoginStatus(ctx, kind))
}
func (s *HTTPServer) handleModels(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	kind := strings.TrimSpace(r.URL.Query().Get("harness"))
	fresh := r.URL.Query().Get("fresh") == "1"
	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		key := modelsCacheKey{peerID: strings.ToLower(strings.TrimSpace(peerID)), kind: kind}
		val, err := s.loadModelsCached(ctx, key, fresh, true, func(fctx context.Context) (modelsCacheValue, error) {
			models, names, ferr := s.fetchPeerModels(fctx, peerID, kind)
			if ferr != nil {
				return modelsCacheValue{}, ferr
			}
			return modelsCacheValue{models: models, names: names}, nil
		})
		if err != nil {
			writePeerProxyError(w, err)
			return
		}
		resp := map[string]any{"models": val.models}
		if len(val.names) > 0 {
			resp["modelNames"] = val.names
		}
		writeJSONWithETag(w, r, resp)
		return
	}
	peerForwarded := isPeerForwardedRequest(r)
	key := modelsCacheKey{peerID: "", kind: kind, peerForwarded: peerForwarded}
	val, err := s.loadModelsCached(ctx, key, fresh, peerForwarded || kind == "", func(fctx context.Context) (modelsCacheValue, error) {
		models, ferr := s.hub.Models(fctx, kind)
		var names map[string]string
		if ferr == nil {
			names = s.hub.ModelDisplayNames(fctx, kind)
		}
		if (ferr != nil || len(models) == 0) && !peerForwarded && kind != "" {
			if peerModels, peerNames, found := s.fetchModelsFromEligiblePeer(fctx, kind); found {
				models, names, ferr = peerModels, peerNames, nil
			}
		}
		if ferr != nil {
			return modelsCacheValue{}, ferr
		}
		zzSet(models == nil, &models, []string{})
		return modelsCacheValue{models: models, names: names}, nil
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	zzSet(val.models == nil, &val.models, []string{})
	resp := map[string]any{"models": val.models}
	if len(val.names) > 0 {
		resp["modelNames"] = val.names
	}
	writeJSONWithETag(w, r, resp)
}
