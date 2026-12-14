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

const (
	meshMemoryEmbedStreamID  = "mesh:memory_embedding"
	meshMemoryEmbedEventKind = "mesh.memory_embedding.updated"
)

type MeshEmbeddingPolicy struct {
	Enabled    bool   `json:"enabled"`
	Provider   string `json:"provider,omitempty"`
	LocalModel string `json:"localModel,omitempty"`
	BaseURL    string `json:"baseUrl,omitempty"`
	Model      string `json:"model,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

func normalizeMeshEmbeddingPolicy(in MeshEmbeddingPolicy) MeshEmbeddingPolicy {
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider != config.MemoryEmbedProviderLocal && provider != config.MemoryEmbedProviderCustom {
		if strings.TrimSpace(in.BaseURL) != "" || strings.TrimSpace(in.Model) != "" {
			provider = config.MemoryEmbedProviderCustom
		} else {
			provider = config.MemoryEmbedProviderLocal
		}
	}
	localModel := strings.ToLower(strings.TrimSpace(in.LocalModel))
	if localModel == "" && provider == config.MemoryEmbedProviderLocal {
		localModel = config.DefaultMemoryEmbedLocalModel
	}
	return MeshEmbeddingPolicy{
		Enabled:    in.Enabled,
		Provider:   provider,
		LocalModel: localModel,
		BaseURL:    strings.TrimSpace(in.BaseURL),
		Model:      strings.TrimSpace(in.Model),
		UpdatedAt:  strings.TrimSpace(in.UpdatedAt),
	}
}

func meshEmbeddingPolicyFromConfig(m *config.MemoryConfig) MeshEmbeddingPolicy {
	if m == nil || m.Embedding == nil {
		return MeshEmbeddingPolicy{}
	}
	e := m.Embedding
	return normalizeMeshEmbeddingPolicy(MeshEmbeddingPolicy{
		Enabled:    e.Enabled,
		Provider:   e.Provider,
		LocalModel: e.LocalModel,
		BaseURL:    e.BaseURL,
		Model:      e.Model,
		UpdatedAt:  e.UpdatedAt,
	})
}

func meshEmbeddingPolicyFieldsEqual(a, b MeshEmbeddingPolicy) bool {
	return a.Enabled == b.Enabled &&
		a.Provider == b.Provider &&
		a.LocalModel == b.LocalModel &&
		a.BaseURL == b.BaseURL &&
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
	pol := normalizeMeshEmbeddingPolicy(MeshEmbeddingPolicy{
		Enabled:    emb.Enabled,
		Provider:   emb.Provider,
		LocalModel: emb.LocalModel,
		BaseURL:    emb.BaseURL,
		Model:      emb.Model,
		UpdatedAt:  emb.UpdatedAt,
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
	_, _ = evLog.AppendLocal(ctx, meshMemoryEmbedStreamID, meshMemoryEmbedEventKind, raw)
}

func (h *Hub) latestEventLogMeshEmbeddingPolicy() (MeshEmbeddingPolicy, bool) {
	if h == nil {
		return MeshEmbeddingPolicy{}, false
	}
	evLog := h.EventLog()
	if evLog == nil {
		return MeshEmbeddingPolicy{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(ctx, meshMemoryEmbedStreamID, eventlog.HLC{}, 0)
	if err != nil || len(events) == 0 {
		return MeshEmbeddingPolicy{}, false
	}
	var best MeshEmbeddingPolicy
	found := false
	for _, ev := range events {
		var p MeshEmbeddingPolicy
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		norm := normalizeMeshEmbeddingPolicy(p)
		if norm.UpdatedAt == "" {
			continue
		}
		if !found {
			best = norm
			found = true
			continue
		}
		newer, equal := isScheduleNewer(norm.UpdatedAt, best.UpdatedAt)
		if newer || equal {
			best = norm
		}
	}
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
	curPol := meshEmbeddingPolicyFromConfig(h.cfg.Memory)
	adopt := false
	if curPol.UpdatedAt == "" {
		adopt = true
	} else {
		newer, equal := isScheduleNewer(evPol.UpdatedAt, curPol.UpdatedAt)
		if newer || (equal && !meshEmbeddingPolicyFieldsEqual(evPol, curPol)) {
			adopt = true
		}
	}
	if !adopt {
		h.lanesMu.Unlock()
		return false
	}

	if h.cfg.Memory == nil {
		h.cfg.Memory = &config.MemoryConfig{}
	}
	var existingIdle int
	var existingMirror, existingKey, existingBase, existingModel string
	if h.cfg.Memory.Embedding != nil {
		existingIdle = h.cfg.Memory.Embedding.IdleTimeoutSec
		existingMirror = h.cfg.Memory.Embedding.MirrorURL
		existingKey = h.cfg.Memory.Embedding.APIKey
		existingBase = h.cfg.Memory.Embedding.BaseURL
		existingModel = h.cfg.Memory.Embedding.Model
	}
	nextBase := evPol.BaseURL
	if config.ContainsEnvRef(existingBase) {
		nextBase = existingBase
	}
	nextModel := evPol.Model
	if config.ContainsEnvRef(existingModel) {
		nextModel = existingModel
	}
	h.cfg.Memory.Embedding = &config.MemoryEmbedConfig{
		Enabled:        evPol.Enabled,
		Provider:       evPol.Provider,
		LocalModel:     evPol.LocalModel,
		IdleTimeoutSec: existingIdle,
		MirrorURL:      existingMirror,
		BaseURL:        nextBase,
		APIKey:         existingKey,
		Model:          nextModel,
		UpdatedAt:      evPol.UpdatedAt,
	}

	if strings.TrimSpace(h.cfg.ConfigPath) != "" {
		err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			if raw.Memory == nil {
				raw.Memory = &config.MemoryConfig{}
			}
			if raw.Memory.Embedding == nil {
				raw.Memory.Embedding = &config.MemoryEmbedConfig{}
			}
			raw.Memory.Embedding.Enabled = evPol.Enabled
			raw.Memory.Embedding.Provider = evPol.Provider
			raw.Memory.Embedding.LocalModel = evPol.LocalModel
			if !config.ContainsEnvRef(raw.Memory.Embedding.BaseURL) {
				raw.Memory.Embedding.BaseURL = evPol.BaseURL
			}
			if !config.ContainsEnvRef(raw.Memory.Embedding.Model) {
				raw.Memory.Embedding.Model = evPol.Model
			}
			raw.Memory.Embedding.UpdatedAt = evPol.UpdatedAt
			return nil
		})
		if errors.Is(err, os.ErrNotExist) {
			_, _ = config.SaveLocal(h.cfg)
		}
	}

	memStore := h.memory
	engineCfg := buildMemoryEngineConfigWithDreamLabel(h.cfg.Memory, "", formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil)))
	changedFields := !meshEmbeddingPolicyFieldsEqual(curPol, evPol)
	h.lanesMu.Unlock()

	if memStore != nil {
		memStore.UpdateConfig(engineCfg)
		h.maybeKickMeshBackgroundEmbed()
	}
	if changedFields {
		h.broadcast(Event{Type: "settings_changed"})
	}
	return changedFields
}
