package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"encoding/json"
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
	Name           *string `json:"name,omitempty"`
	PriorityTier   *string `json:"priorityTier,omitempty"`
	PriorityWeight *int    `json:"priorityWeight,omitempty"`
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
	DefaultPermissionMode  *string                         `json:"defaultPermissionMode,omitempty"`
	DefaultRunningSendMode *string                         `json:"defaultRunningSendMode,omitempty"`
	DefaultModel           *string                         `json:"defaultModel,omitempty"`
	DefaultModels          map[string]string               `json:"defaultModels,omitempty"`
	DefaultModelsPatch     map[string]string               `json:"defaultModelsPatch,omitempty"`
	DesktopHarness         *string                         `json:"desktopHarness,omitempty"`
	DesktopModel           *string                         `json:"desktopModel,omitempty"`
	BackgroundModel        *hub.BackgroundModelConfigPatch `json:"backgroundModel,omitempty"`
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
	if DesktopResetFunc == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "desktop host unavailable"})
		return
	}
	if !isLoopbackDirectRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "loopback only"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	DesktopResetFunc()
}
const settingsTopoCacheTTL = 5 * time.Second

func (s *HTTPServer) invalidateSettingsTopoCache() {
	if s == nil {
		return
	}
	s.settingsTopoCacheMu.Lock()
	s.settingsTopoCachedAt = time.Time{}
	s.settingsTopoCacheMu.Unlock()
}
func (s *HTTPServer) handleSettings(w http.ResponseWriter, r *http.Request) {
	s.handleSettingsWithOptions(w, r, false)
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
	var (
		harnesses    []hub.HarnessInfo
		meshPeers    []meshPeerView
		localCap     execplane.PeerCapability
		capsByPeerID map[string]execplane.PeerCapability
		extraCaps    []execplane.PeerCapability
		harnessesMs  int64
		peerCapsMs   int64
		usedCache    bool
	)
	if allowCachedTopo {
		s.settingsTopoCacheMu.RLock()
		if !s.settingsTopoCachedAt.IsZero() && time.Since(s.settingsTopoCachedAt) < settingsTopoCacheTTL {
			harnesses = s.settingsTopoHarnesses
			meshPeers = s.settingsTopoMeshPeers
			localCap = s.settingsTopoLocalCap
			capsByPeerID = s.settingsTopoCapsByID
			extraCaps = s.settingsTopoExtraCaps
			usedCache = true
		}
		s.settingsTopoCacheMu.RUnlock()
	}
	if !usedCache {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			t := time.Now()
			harnesses = s.hub.Harnesses(ctx)
			harnessesMs = time.Since(t).Milliseconds()
		}()
		go func() {
			defer wg.Done()
			t := time.Now()
			meshPeers, localCap, capsByPeerID, extraCaps = s.currentMeshPeersSnapshotWithAllCaps(ctx)
			peerCapsMs = time.Since(t).Milliseconds()
		}()
		wg.Wait()
		harnesses = s.enrichHarnessesWithMeshSnapshot(harnesses, meshPeers, capsByPeerID)
		s.settingsTopoCacheMu.Lock()
		s.settingsTopoHarnesses = harnesses
		s.settingsTopoMeshPeers = meshPeers
		s.settingsTopoLocalCap = localCap
		s.settingsTopoCapsByID = capsByPeerID
		s.settingsTopoExtraCaps = extraCaps
		s.settingsTopoCachedAt = time.Now()
		s.settingsTopoCacheMu.Unlock()
	}
	installedIDs := []string{}
	type meshReadyHarnessEntry struct {
		ID    string               `json:"id"`
		Label string               `json:"label"`
		Peers []hub.HarnessPeerRef `json:"peers"`
	}
	meshReadyHarnesses := []meshReadyHarnessEntry{}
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
	localSetupCompleted, hasSyncPeers := s.hub.LocalSetupCompleted(), false
	if cfg := s.hub.Config(); cfg != nil && cfg.Sync != nil && len(cfg.Sync.Peers) > 0 {
		hasSyncPeers = true
	}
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
	writeJSON(w, http.StatusOK, map[string]any{"primaryBotId": s.hub.PrimaryBotID(), "pinnedBots": pinnedBots, "pinnedBotsUpdatedAt": pinnedBotsUpdatedAt, "desktopHarness": deskHarness, "desktopModel": deskModel, "backgroundModel": s.hub.BackgroundModelConfig(), "defaultHarness": s.hub.DefaultHarness(), "defaultPermissionMode": s.hub.DefaultPermissionMode(), "defaultRunningSendMode": s.hub.DefaultRunningSendMode(), "defaultModel": defaultModel, "defaultModels": defaultModels, "sharedUserMd": s.hub.SharedUserMD(), "memory": memCfg, "sessionContext": sessionCtx, "showContextStats": sessionCtx.ShouldShowContextStats(), "node": nodeSnap, "desktop": s.hub.DesktopSharingSnapshot(), "intranet": map[string]any{"allowPeerAccess": s.peerIntranetAllowed()}, "mesh": meshSt, "harnesses": harnesses, "canResetDesktopMode": DesktopResetFunc != nil, "onboarding": map[string]any{"completed": completed, "needsSetup": (!completed && !hasConversation) || !localSetupCompleted, "meshInitialized": meshInitialized, "localSetupCompleted": localSetupCompleted, "needsLocalSetup": !localSetupCompleted, "installedHarnesses": installedIDs, "meshReadyHarnesses": meshReadyHarnesses, "recommendedTier": recommendedTier, "deviceName": nodeSnap.Name, "priorityTier": nodeSnap.PriorityTier, "meshId": s.meshFingerprint()}})
}
func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func (s *HTTPServer) handlePutSettings(w http.ResponseWriter, r *http.Request) {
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
	curDefaultHarness := s.hub.DefaultHarness()
	nextDefaultHarness := curDefaultHarness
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
			nextDefaultHarness = "opencode"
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
	if body.BackgroundModel != nil {
		if err := s.hub.ValidateBackgroundModelPatch(*body.BackgroundModel); err != nil {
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
	}
	if queryBool(r, "dryRun") {
		writeJSON(w, http.StatusOK, map[string]any{"dryRun": true, "valid": true, "primaryBotId": nextPrimaryBotID, "defaultHarness": nextDefaultHarness, "defaultModel": nextDefaultModel, "defaultModels": nextPerHarness, "desktopHarness": nextDeskHarness, "desktopModel": nextDeskModel, "affectedBots": s.hub.PreviewDefaultModelsImpact(nextDefaultModel, nextPerHarness)})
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
	if body.BackgroundModel != nil {
		if err := s.hub.SetBackgroundModelConfig(*body.BackgroundModel); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.DefaultHarness != nil {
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
	if body.DefaultModel != nil || body.DefaultModels != nil || body.DefaultModelsPatch != nil {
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
	if body.DefaultHarness != nil || body.Node != nil || body.Intranet != nil {
		s.invalidateSettingsTopoCache()
	}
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
	res := s.hub.TestBackgroundModel(ctx, patch)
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
	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		models, names, err := s.fetchPeerModels(ctx, peerID, kind)
		if err != nil {
			writePeerProxyError(w, err)
			return
		}
		resp := map[string]any{"models": models}
		if len(names) > 0 {
			resp["modelNames"] = names
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	models, err := s.hub.Models(ctx, kind)
	var names map[string]string
	if err == nil {
		names = s.hub.ModelDisplayNames(ctx, kind)
	}
	if (err != nil || len(models) == 0) && !isPeerForwardedRequest(r) && kind != "" {
		if peerModels, peerNames, found := s.fetchModelsFromEligiblePeer(ctx, kind); found {
			models, names, err = peerModels, peerNames, nil
		}
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	zzSet(models == nil, &models, []string{})
	resp := map[string]any{"models": models}
	if len(names) > 0 {
		resp["modelNames"] = names
	}
	writeJSON(w, http.StatusOK, resp)
}
