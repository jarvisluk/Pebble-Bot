package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

const meshMemoryEmbedStreamID, meshMemoryEmbedEventKind = "mesh:memory_embedding", "mesh.memory_embedding.updated"

type MeshEmbeddingPolicy struct {
	Enabled        bool   `json:"enabled"`
	Provider       string `json:"provider,omitempty"`
	LocalModel     string `json:"localModel,omitempty"`
	PreferredHost  string `json:"preferredHost,omitempty"`
	OwnerHostID    string `json:"ownerHostId,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKeyVaultRef string `json:"apiKeyVaultRef,omitempty"`
	Model          string `json:"model,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}

func normalizeMeshEmbeddingPolicy(in MeshEmbeddingPolicy) MeshEmbeddingPolicy {
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider != config.MemoryEmbedProviderLocal && provider != config.MemoryEmbedProviderCustom {
		if strings.TrimSpace(in.BaseURL) != "" || strings.TrimSpace(in.OwnerHostID) != "" || strings.TrimSpace(in.Model) != "" {
			provider = config.MemoryEmbedProviderCustom
		} else {
			provider = config.MemoryEmbedProviderLocal
		}
	}
	localModel := strings.ToLower(strings.TrimSpace(in.LocalModel))
	zzIf(localModel == "" && provider == config.MemoryEmbedProviderLocal, func() { localModel = config.DefaultMemoryEmbedLocalModel })
	vaultRef := strings.TrimSpace(in.APIKeyVaultRef)
	if vaultRef != "" && !config.IsValidConfigVaultRef(vaultRef) {
		vaultRef = ""
	}
	return MeshEmbeddingPolicy{
		Enabled:        in.Enabled,
		Provider:       provider,
		LocalModel:     localModel,
		PreferredHost:  strings.TrimSpace(in.PreferredHost),
		OwnerHostID:    strings.TrimSpace(in.OwnerHostID),
		BaseURL:        strings.TrimSpace(in.BaseURL),
		APIKeyVaultRef: vaultRef,
		Model:          strings.TrimSpace(in.Model),
		UpdatedAt:      strings.TrimSpace(in.UpdatedAt),
	}
}
func meshEmbeddingPolicyFromConfig(m *config.MemoryConfig) MeshEmbeddingPolicy {
	if m == nil || m.Embedding == nil {
		return MeshEmbeddingPolicy{}
	}
	e := m.Embedding
	return normalizeMeshEmbeddingPolicy(MeshEmbeddingPolicy{
		Enabled:        e.Enabled,
		Provider:       e.Provider,
		LocalModel:     e.LocalModel,
		PreferredHost:  e.PreferredHost,
		OwnerHostID:    e.OwnerHostID,
		BaseURL:        e.BaseURL,
		APIKeyVaultRef: e.APIKeyVaultRef,
		Model:          e.Model,
		UpdatedAt:      e.UpdatedAt,
	})
}
func meshEmbeddingPolicyFieldsEqual(a, b MeshEmbeddingPolicy) bool {
	return a.Enabled == b.Enabled &&
		a.Provider == b.Provider &&
		a.LocalModel == b.LocalModel &&
		a.PreferredHost == b.PreferredHost &&
		a.OwnerHostID == b.OwnerHostID &&
		a.BaseURL == b.BaseURL &&
		a.APIKeyVaultRef == b.APIKeyVaultRef &&
		a.Model == b.Model
}
func nextMonotonicEmbedTimestamp(prev string) string {
	now := time.Now().UTC()
	if prevTime, ok := parseMeshScheduleTime(prev); ok && !now.After(prevTime) {
		now = prevTime.Add(time.Nanosecond)
	}
	return now.Format(state.FixedWidthUTCFormat)
}
func (h *Hub) recordMeshEmbeddingPolicyToEventLog(emb *config.MemoryEmbedConfig) {
	if h == nil || emb == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	baseURL := strings.TrimSpace(emb.BaseURL)
	ownerHost := strings.TrimSpace(emb.OwnerHostID)
	if config.IsLoopbackURL(baseURL) {
		baseURL = ""
		if ownerHost == "" {
			ownerHost = strings.TrimSpace(h.HostID())
		}
	}
	pol := normalizeMeshEmbeddingPolicy(MeshEmbeddingPolicy{
		Enabled:        emb.Enabled,
		Provider:       emb.Provider,
		LocalModel:     emb.LocalModel,
		PreferredHost:  emb.PreferredHost,
		OwnerHostID:    ownerHost,
		BaseURL:        baseURL,
		APIKeyVaultRef: emb.APIKeyVaultRef,
		Model:          emb.Model,
		UpdatedAt:      emb.UpdatedAt,
	})
	if pol.UpdatedAt == "" {
		return
	}
	raw, err := json.Marshal(pol)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshMemoryEmbedStreamID, meshMemoryEmbedEventKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}
type meshEmbedPolicyCursorCache struct {
	evLog    *eventlog.Log
	evGen    uint64
	hasEvGen bool
	cursor   eventlog.HLC
	best     MeshEmbeddingPolicy
	bestEv   eventlog.Event
	found    bool
}

func (h *Hub) invalidateMeshEmbedPolicyCache() {
	if h == nil {
		return
	}
	h.meshEmbedCacheMu.Lock()
	h.meshEmbedCacheGen++
	h.meshEmbedCache = meshEmbedPolicyCursorCache{}
	h.meshEmbedCacheMu.Unlock()
}

func (h *Hub) latestEventLogMeshEmbeddingPolicy() (MeshEmbeddingPolicy, bool) {
	if h == nil {
		return MeshEmbeddingPolicy{}, false
	}
	evLog := h.EventLog()
	if evLog == nil {
		return MeshEmbeddingPolicy{}, false
	}
	evGen := evLog.LocalAppendGen()
	h.meshEmbedCacheMu.Lock()
	gen := h.meshEmbedCacheGen
	cache := h.meshEmbedCache
	if cache.evLog != evLog {
		cache = meshEmbedPolicyCursorCache{evLog: evLog}
	} else if cache.hasEvGen && cache.evGen == evGen {
		best, found := cache.best, cache.found
		h.meshEmbedCacheMu.Unlock()
		return best, found
	}
	cursor := cache.cursor
	best := cache.best
	bestEv := cache.bestEv
	found := cache.found
	h.meshEmbedCacheMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(ctx, meshMemoryEmbedStreamID, cursor, 0)
	if err != nil {
		return best, found
	}
	maxHLC := cursor
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		var p MeshEmbeddingPolicy
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		norm := normalizeMeshEmbeddingPolicy(p)
		if norm.UpdatedAt == "" {
			continue
		}
		if !found {
			best, bestEv, found = norm, ev, true
			continue
		}
		newer, equal := isScheduleNewer(norm.UpdatedAt, best.UpdatedAt)
		if newer || (equal && isEventTieBreakWinner(ev, bestEv)) {
			best, bestEv = norm, ev
		}
	}
	h.meshEmbedCacheMu.Lock()
	if h.meshEmbedCacheGen == gen && (h.meshEmbedCache.evLog != evLog || maxHLC.Compare(h.meshEmbedCache.cursor) >= 0) {
		h.meshEmbedCache = meshEmbedPolicyCursorCache{
			evLog:    evLog,
			evGen:    evGen,
			hasEvGen: true,
			cursor:   maxHLC,
			best:     best,
			bestEv:   bestEv,
			found:    found,
		}
	}
	h.meshEmbedCacheMu.Unlock()
	return best, found
}
func (h *Hub) ReconcileMeshEmbeddingPolicy() bool {
	if h == nil {
		return false
	}
	evPol, hasEv := h.latestEventLogMeshEmbeddingPolicy()
	if !hasEv || evPol.UpdatedAt == "" {
		return false
	}
	h.lanesMu.Lock()
	if h.cfg == nil || h.isClosed() {
		h.lanesMu.Unlock()
		return false
	}
	curPol, adopt := meshEmbeddingPolicyFromConfig(h.cfg.Memory), false
	if curPol.UpdatedAt == "" {
		adopt = true
	} else {
		newer, equal := isScheduleNewer(evPol.UpdatedAt, curPol.UpdatedAt)
		zzIf(newer || (equal && !meshEmbeddingPolicyFieldsEqual(evPol, curPol)), func() { adopt = true })
	}
	if !adopt {
		h.lanesMu.Unlock()
		return false
	}
	zzIf(h.cfg.Memory == nil, func() { h.cfg.Memory = &config.MemoryConfig{} })
	var existingIdle int
	var existingMirror, existingKey, existingBase, existingModel string
	if h.cfg.Memory.Embedding != nil {
		existingIdle, existingMirror, existingKey, existingBase, existingModel = h.cfg.Memory.Embedding.IdleTimeoutSec, h.cfg.Memory.Embedding.MirrorURL, h.cfg.Memory.Embedding.APIKey, h.cfg.Memory.Embedding.BaseURL, h.cfg.Memory.Embedding.Model
	}
	nextBase := evPol.BaseURL
	nextOwner := strings.TrimSpace(evPol.OwnerHostID)
	localHost := strings.TrimSpace(h.HostID())
	if config.IsLoopbackURL(nextBase) {
		if nextOwner != "" && !strings.EqualFold(nextOwner, localHost) {
			nextBase = ""
		} else if nextOwner == "" && !strings.EqualFold(strings.TrimSpace(existingBase), nextBase) {
			// Guard against legacy nodes publishing raw localhost URLs.
			nextBase = ""
		}
	}
	if nextBase == "" && nextOwner != "" && strings.EqualFold(nextOwner, localHost) && config.IsLoopbackURL(existingBase) {
		nextBase = existingBase
	}
	zzIf(config.ContainsEnvRef(existingBase), func() { nextBase = existingBase })
	nextModel := evPol.Model
	zzIf(config.ContainsEnvRef(existingModel), func() { nextModel = existingModel })
	nextKey := existingKey
	if evPol.APIKeyVaultRef != "" && !config.ContainsEnvRef(existingKey) {
		nextKey = ""
	}
	h.cfg.Memory.Embedding = &config.MemoryEmbedConfig{
		Enabled:        evPol.Enabled,
		Provider:       evPol.Provider,
		LocalModel:     evPol.LocalModel,
		PreferredHost:  evPol.PreferredHost,
		OwnerHostID:    nextOwner,
		IdleTimeoutSec: existingIdle,
		MirrorURL:      existingMirror,
		BaseURL:        nextBase,
		APIKey:         nextKey,
		APIKeyVaultRef: evPol.APIKeyVaultRef,
		Model:          nextModel,
		UpdatedAt:      evPol.UpdatedAt,
	}
	if strings.TrimSpace(h.cfg.ConfigPath) != "" {
		err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
			zzIf(raw.Memory == nil, func() { raw.Memory = &config.MemoryConfig{} })
			zzIf(raw.Memory.Embedding == nil, func() { raw.Memory.Embedding = &config.MemoryEmbedConfig{} })
			raw.Memory.Embedding.Enabled, raw.Memory.Embedding.Provider, raw.Memory.Embedding.LocalModel = evPol.Enabled, evPol.Provider, evPol.LocalModel
			raw.Memory.Embedding.PreferredHost = evPol.PreferredHost
			raw.Memory.Embedding.OwnerHostID = nextOwner
			zzIf(!config.ContainsEnvRef(raw.Memory.Embedding.BaseURL), func() { raw.Memory.Embedding.BaseURL = nextBase })
			zzIf(!config.ContainsEnvRef(raw.Memory.Embedding.Model), func() { raw.Memory.Embedding.Model = evPol.Model })
			raw.Memory.Embedding.APIKeyVaultRef = evPol.APIKeyVaultRef
			if evPol.APIKeyVaultRef != "" && !config.ContainsEnvRef(raw.Memory.Embedding.APIKey) {
				raw.Memory.Embedding.APIKey = ""
			}
			raw.Memory.Embedding.UpdatedAt = evPol.UpdatedAt
			return nil
		})
		zzIf(errors.Is(err, os.ErrNotExist), func() { _, _ = config.SaveLocal(h.cfg) })
	}
	memStore, engineCfg, changedFields := h.memory, h.buildMemoryEngineConfigResolved(h.cfg.Memory, "", formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil))), !meshEmbeddingPolicyFieldsEqual(curPol, evPol)
	h.lanesMu.Unlock()
	if memStore != nil {
		memStore.UpdateConfig(engineCfg)
		h.maybeKickMeshBackgroundEmbed()
	}
	zzIf(changedFields, func() { h.broadcast(Event{Type: "settings_changed"}) })
	return changedFields
}
