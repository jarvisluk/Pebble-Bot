package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/secretstore"
	"fmt"
	"strings"
)

type RedactedMemoryDreamConfig struct {
	Enabled        bool   `json:"enabled"`
	DailyAt        string `json:"dailyAt"`
	Model          string `json:"model,omitempty"`
	MinNewMessages int    `json:"minNewMessages"`
}

type RedactedMemoryEmbedConfig struct {
	Enabled        bool   `json:"enabled"`
	Provider       string `json:"provider"`
	LocalModel     string `json:"localModel,omitempty"`
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	Model          string `json:"model,omitempty"`
	HasAPIKey      bool   `json:"hasApiKey,omitempty"`
	APIKeyEnvRef   string `json:"apiKeyEnvRef,omitempty"`
}

type RedactedMemoryConfig struct {
	Enabled                 bool                      `json:"enabled"`
	Coexistence             string                    `json:"coexistence"`
	SnapshotMaxChars        int                       `json:"snapshotMaxChars"`
	DisableClaudeAutoMemory bool                      `json:"disableClaudeAutoMemory"`
	Dream                   RedactedMemoryDreamConfig `json:"dream"`
	Embedding               RedactedMemoryEmbedConfig `json:"embedding"`
}

type MemoryDreamConfigPatch struct {
	Enabled        *bool   `json:"enabled,omitempty"`
	DailyAt        *string `json:"dailyAt,omitempty"`
	Model          *string `json:"model,omitempty"`
	MinNewMessages *int    `json:"minNewMessages,omitempty"`
}

type MemoryEmbedConfigPatch struct {
	Enabled        *bool   `json:"enabled,omitempty"`
	Provider       *string `json:"provider,omitempty"`
	LocalModel     *string `json:"localModel,omitempty"`
	IdleTimeoutSec *int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      *string `json:"mirrorUrl,omitempty"`
	BaseURL        *string `json:"baseUrl,omitempty"`
	APIKey         *string `json:"apiKey,omitempty"`
	ClearAPIKey    *bool   `json:"clearApiKey,omitempty"`
	Model          *string `json:"model,omitempty"`
}

type MemoryConfigPatch struct {
	Enabled                 *bool                   `json:"enabled,omitempty"`
	Coexistence             *string                 `json:"coexistence,omitempty"`
	SnapshotMaxChars        *int                    `json:"snapshotMaxChars,omitempty"`
	DisableClaudeAutoMemory *bool                   `json:"disableClaudeAutoMemory,omitempty"`
	Dream                   *MemoryDreamConfigPatch `json:"dream,omitempty"`
	Embedding               *MemoryEmbedConfigPatch `json:"embedding,omitempty"`
}

func (h *Hub) MemoryConfig() RedactedMemoryConfig {
	h.ReconcileMeshEmbeddingPolicy()
	h.lanesMu.RLock()
	m := h.cfg.Memory
	cfgPath := h.cfg.ConfigPath
	h.lanesMu.RUnlock()
	return redactMemoryConfig(m, cfgPath)
}

func redactMemoryConfig(m *config.MemoryConfig, cfgPath string) RedactedMemoryConfig {
	emb := m.EffectiveEmbedding()
	envRef := config.RawMemoryEmbedAPIKeyEnvRef(cfgPath)
	return RedactedMemoryConfig{
		Enabled:                 m.IsEnabled(),
		Coexistence:             m.EffectiveCoexistence(),
		SnapshotMaxChars:        m.EffectiveSnapshotMaxChars(),
		DisableClaudeAutoMemory: m.ShouldDisableClaudeAutoMemory(),
		Dream: RedactedMemoryDreamConfig{
			Enabled:        m.DreamEnabled(),
			DailyAt:        m.EffectiveDreamDailyAt(),
			Model:          m.EffectiveDreamModel(),
			MinNewMessages: m.EffectiveDreamMinNewMessages(),
		},
		Embedding: RedactedMemoryEmbedConfig{
			Enabled:        emb.Enabled,
			Provider:       emb.Provider,
			LocalModel:     emb.LocalModel,
			IdleTimeoutSec: emb.IdleTimeoutSec,
			MirrorURL:      emb.MirrorURL,
			BaseURL:        emb.BaseURL,
			Model:          emb.Model,
			HasAPIKey:      emb.APIKey != "" || envRef != "",
			APIKeyEnvRef:   envRef,
		},
	}
}

func isRedactedPlaceholder(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return true
	}
	if strings.EqualFold(t, "REDACTED") {
		return true
	}
	for _, r := range t {
		if r != '*' && r != '\u2022' {
			return false
		}
	}
	return true
}

func (h *Hub) ValidateMemoryConfigPatch(patch MemoryConfigPatch) error {
	if err := rejectMemoryPatchEnvRefs(patch); err != nil {
		return err
	}
	h.lanesMu.RLock()
	merged := mergeMemoryConfigExpanded(h.cfg.Memory, patch)
	h.lanesMu.RUnlock()
	return config.ValidateMemoryConfig(merged)
}

func rejectMemoryPatchEnvRefs(patch MemoryConfigPatch) error {
	if patch.Embedding != nil && patch.Embedding.APIKey != nil {
		rawKey := strings.TrimSpace(*patch.Embedding.APIKey)
		if !isRedactedPlaceholder(rawKey) && config.ContainsEnvRef(rawKey) {
			return fmt.Errorf("memory.embedding.apiKey cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly")
		}
	}
	return nil
}

func (h *Hub) SetMemoryConfig(patch MemoryConfigPatch) error {
	if err := rejectMemoryPatchEnvRefs(patch); err != nil {
		return err
	}
	if patch.Embedding != nil && patch.Embedding.APIKey != nil {
		rawKey := strings.TrimSpace(*patch.Embedding.APIKey)
		if strings.HasPrefix(rawKey, secretstore.RefPrefix) {
			resolved, err := h.ConsumeSecretRef(rawKey, "")
			if err != nil {
				return fmt.Errorf("resolve memory.embedding.apiKey secretRef: %w", err)
			}
			embCopy := *patch.Embedding
			embCopy.APIKey = &resolved
			patch.Embedding = &embCopy
		}
	}
	h.lanesMu.Lock()
	prevExpanded := cloneMemoryConfig(h.cfg.Memory)
	nextExpanded := mergeMemoryConfigExpanded(prevExpanded, patch)
	if err := config.ValidateMemoryConfig(nextExpanded); err != nil {
		h.lanesMu.Unlock()
		return err
	}

	var publishEmb *config.MemoryEmbedConfig
	if patch.Embedding != nil {
		prevPol := meshEmbeddingPolicyFromConfig(prevExpanded)
		nextPol := meshEmbeddingPolicyFromConfig(nextExpanded)
		clusterPatched := patch.Embedding.Enabled != nil ||
			patch.Embedding.Provider != nil ||
			patch.Embedding.LocalModel != nil ||
			patch.Embedding.BaseURL != nil ||
			patch.Embedding.Model != nil
		if !meshEmbeddingPolicyFieldsEqual(prevPol, nextPol) || (clusterPatched && nextPol.UpdatedAt == "") {
			if nextExpanded.Embedding == nil {
				nextExpanded.Embedding = &config.MemoryEmbedConfig{}
			}
			nextExpanded.Embedding.UpdatedAt = nextMonotonicEmbedTimestamp(prevPol.UpdatedAt)
			cp := *nextExpanded.Embedding
			publishEmb = &cp
		}
	}

	if h.cfg.ConfigPath != "" {
		err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			raw.Memory = mergeMemoryConfigOnDisk(raw.Memory, prevExpanded, nextExpanded, patch)
			return nil
		})
		if err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}

	h.cfg.Memory = nextExpanded
	memStore := h.memory
	engineCfg := buildMemoryEngineConfigWithDreamLabel(nextExpanded, "", formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil)))
	h.lanesMu.Unlock()

	if publishEmb != nil {
		h.recordMeshEmbeddingPolicyToEventLog(publishEmb)
	}
	if memStore != nil {
		memStore.UpdateConfig(engineCfg)
		h.maybeKickMeshBackgroundEmbed()
	}
	h.notifySchedulesChanged()
	return nil
}

func cloneMemoryConfig(m *config.MemoryConfig) *config.MemoryConfig {
	if m == nil {
		return nil
	}
	cp := *m
	if m.Enabled != nil {
		v := *m.Enabled
		cp.Enabled = &v
	}
	if m.DisableClaudeAutoMemory != nil {
		v := *m.DisableClaudeAutoMemory
		cp.DisableClaudeAutoMemory = &v
	}
	if m.Dream != nil {
		d := *m.Dream
		if m.Dream.Enabled != nil {
			v := *m.Dream.Enabled
			d.Enabled = &v
		}
		cp.Dream = &d
	}
	if m.Embedding != nil {
		e := *m.Embedding
		cp.Embedding = &e
	}
	return &cp
}

func mergeMemoryConfigExpanded(cur *config.MemoryConfig, patch MemoryConfigPatch) *config.MemoryConfig {
	next := cloneMemoryConfig(cur)
	if next == nil {
		next = &config.MemoryConfig{}
	}
	if patch.Enabled != nil {
		v := *patch.Enabled
		next.Enabled = &v
	}
	if patch.Coexistence != nil {
		next.Coexistence = strings.ToLower(strings.TrimSpace(*patch.Coexistence))
	}
	if patch.SnapshotMaxChars != nil {
		next.SnapshotMaxChars = *patch.SnapshotMaxChars
	}
	if patch.DisableClaudeAutoMemory != nil {
		v := *patch.DisableClaudeAutoMemory
		next.DisableClaudeAutoMemory = &v
	}
	if patch.Dream != nil {
		if next.Dream == nil {
			next.Dream = &config.MemoryDreamConfig{}
		}
		if patch.Dream.Enabled != nil {
			v := *patch.Dream.Enabled
			next.Dream.Enabled = &v
		}
		if patch.Dream.DailyAt != nil {
			next.Dream.DailyAt = strings.TrimSpace(*patch.Dream.DailyAt)
		}
		if patch.Dream.Model != nil {
			next.Dream.Model = strings.TrimSpace(*patch.Dream.Model)
		}
		if patch.Dream.MinNewMessages != nil {
			next.Dream.MinNewMessages = *patch.Dream.MinNewMessages
		}
	}
	if patch.Embedding != nil {
		if next.Embedding == nil {
			next.Embedding = &config.MemoryEmbedConfig{}
		}
		if patch.Embedding.Enabled != nil {
			next.Embedding.Enabled = *patch.Embedding.Enabled
		}
		if patch.Embedding.Provider != nil {
			next.Embedding.Provider = strings.ToLower(strings.TrimSpace(*patch.Embedding.Provider))
		}
		if patch.Embedding.LocalModel != nil {
			next.Embedding.LocalModel = strings.ToLower(strings.TrimSpace(*patch.Embedding.LocalModel))
		}
		if patch.Embedding.IdleTimeoutSec != nil {
			next.Embedding.IdleTimeoutSec = *patch.Embedding.IdleTimeoutSec
		}
		if patch.Embedding.MirrorURL != nil {
			next.Embedding.MirrorURL = strings.TrimSpace(*patch.Embedding.MirrorURL)
		}
		if patch.Embedding.BaseURL != nil {
			next.Embedding.BaseURL = strings.TrimSpace(*patch.Embedding.BaseURL)
		}
		if patch.Embedding.Model != nil {
			next.Embedding.Model = strings.TrimSpace(*patch.Embedding.Model)
		}
		if patch.Embedding.ClearAPIKey != nil && *patch.Embedding.ClearAPIKey {
			next.Embedding.APIKey = ""
		} else if patch.Embedding.APIKey != nil {
			rawKey := strings.TrimSpace(*patch.Embedding.APIKey)
			if !isRedactedPlaceholder(rawKey) {
				next.Embedding.APIKey = rawKey
			}
		}
	}
	return next
}

func mergeMemoryConfigOnDisk(curDisk, prevExpanded, nextExpanded *config.MemoryConfig, patch MemoryConfigPatch) *config.MemoryConfig {
	out := cloneMemoryConfig(curDisk)
	if out == nil {
		out = &config.MemoryConfig{}
	}
	if nextExpanded.Enabled != nil {
		v := *nextExpanded.Enabled
		out.Enabled = &v
	}
	if nextExpanded.Coexistence != "" {
		out.Coexistence = nextExpanded.Coexistence
	}
	if nextExpanded.SnapshotMaxChars > 0 || patch.SnapshotMaxChars != nil {
		out.SnapshotMaxChars = nextExpanded.SnapshotMaxChars
	}
	if nextExpanded.DisableClaudeAutoMemory != nil {
		v := *nextExpanded.DisableClaudeAutoMemory
		out.DisableClaudeAutoMemory = &v
	}
	if nextExpanded.Dream != nil {
		if out.Dream == nil {
			out.Dream = &config.MemoryDreamConfig{}
		}
		if nextExpanded.Dream.Enabled != nil {
			v := *nextExpanded.Dream.Enabled
			out.Dream.Enabled = &v
		}
		out.Dream.DailyAt = nextExpanded.Dream.DailyAt
		out.Dream.MinNewMessages = nextExpanded.Dream.MinNewMessages
		if patch.Dream != nil && patch.Dream.Model != nil {
			submitted := strings.TrimSpace(*patch.Dream.Model)
			prevModel := prevExpanded.EffectiveDreamModel()
			if !(submitted == prevModel && config.ContainsEnvRef(out.Dream.Model)) {
				out.Dream.Model = submitted
			}
		}
	}
	if nextExpanded.Embedding != nil {
		if out.Embedding == nil {
			out.Embedding = &config.MemoryEmbedConfig{}
		}
		out.Embedding.Enabled = nextExpanded.Embedding.Enabled
		if nextExpanded.Embedding.Provider != "" {
			out.Embedding.Provider = nextExpanded.Embedding.Provider
		}
		if nextExpanded.Embedding.LocalModel != "" {
			out.Embedding.LocalModel = nextExpanded.Embedding.LocalModel
		}
		if nextExpanded.Embedding.UpdatedAt != "" {
			out.Embedding.UpdatedAt = nextExpanded.Embedding.UpdatedAt
		}
		if nextExpanded.Embedding.IdleTimeoutSec > 0 || (patch.Embedding != nil && patch.Embedding.IdleTimeoutSec != nil) {
			out.Embedding.IdleTimeoutSec = nextExpanded.Embedding.IdleTimeoutSec
		}
		prevEmb := prevExpanded.EffectiveEmbedding()
		if patch.Embedding != nil && patch.Embedding.MirrorURL != nil {
			submitted := strings.TrimSpace(*patch.Embedding.MirrorURL)
			if !(submitted == prevEmb.MirrorURL && config.ContainsEnvRef(out.Embedding.MirrorURL)) {
				out.Embedding.MirrorURL = submitted
			}
		}
		if patch.Embedding != nil && patch.Embedding.BaseURL != nil {
			submitted := strings.TrimSpace(*patch.Embedding.BaseURL)
			if !(submitted == prevEmb.BaseURL && config.ContainsEnvRef(out.Embedding.BaseURL)) {
				out.Embedding.BaseURL = submitted
			}
		}
		if patch.Embedding != nil && patch.Embedding.Model != nil {
			submitted := strings.TrimSpace(*patch.Embedding.Model)
			if !(submitted == prevEmb.Model && config.ContainsEnvRef(out.Embedding.Model)) {
				out.Embedding.Model = submitted
			}
		}
		if patch.Embedding != nil {
			if patch.Embedding.ClearAPIKey != nil && *patch.Embedding.ClearAPIKey {
				out.Embedding.APIKey = ""
			} else if patch.Embedding.APIKey != nil {
				submitted := strings.TrimSpace(*patch.Embedding.APIKey)
				if !isRedactedPlaceholder(submitted) {
					if !(submitted == prevEmb.APIKey && config.ContainsEnvRef(out.Embedding.APIKey)) {
						out.Embedding.APIKey = submitted
					}
				}
			}
		}
	}
	return out
}
