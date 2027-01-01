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
	Enabled          bool   `json:"enabled"`
	Provider         string `json:"provider"`
	LocalModel       string `json:"localModel,omitempty"`
	PreferredHost    string `json:"preferredHost,omitempty"`
	OwnerHostID      string `json:"ownerHostId,omitempty"`
	OwnerHostName    string `json:"ownerHostName,omitempty"`
	IdleTimeoutSec   int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL        string `json:"mirrorUrl,omitempty"`
	BaseURL          string `json:"baseUrl,omitempty"`
	Model            string `json:"model,omitempty"`
	HasAPIKey        bool   `json:"hasApiKey,omitempty"`
	APIKeyConfigured bool   `json:"apiKeyConfigured,omitempty"`
	APIKeyVaultRef   string `json:"apiKeyVaultRef,omitempty"`
	APIKeySynced     bool   `json:"apiKeySynced,omitempty"`
	APIKeySyncMode   string `json:"apiKeySyncMode,omitempty"`
	APIKeyEnvRef     string `json:"apiKeyEnvRef,omitempty"`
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
	PreferredHost  *string `json:"preferredHost,omitempty"`
	OwnerHostID    *string `json:"ownerHostId,omitempty"`
	IdleTimeoutSec *int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      *string `json:"mirrorUrl,omitempty"`
	BaseURL        *string `json:"baseUrl,omitempty"`
	APIKey         *string `json:"apiKey,omitempty"`
	APIKeyVaultRef *string `json:"apiKeyVaultRef,omitempty"`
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
	m, cfgPath := cloneMemoryConfig(h.cfg.Memory), h.cfg.ConfigPath
	hostLocalEmbed := h.effectiveHostLocalEmbedLocked()
	h.lanesMu.RUnlock()
	out := redactMemoryConfig(m, cfgPath)
	rawKey := ""
	if m != nil && m.Embedding != nil {
		rawKey = m.Embedding.APIKey
	}
	if hostLocalEmbed != nil {
		if hostLocalEmbed.IdleTimeoutSec > 0 {
			out.Embedding.IdleTimeoutSec = hostLocalEmbed.IdleTimeoutSec
		}
		if strings.TrimSpace(hostLocalEmbed.MirrorURL) != "" {
			out.Embedding.MirrorURL = strings.TrimSpace(hostLocalEmbed.MirrorURL)
		}
		if strings.TrimSpace(out.Embedding.BaseURL) == "" && hostLocalEmbed.IsActive() {
			if rawKey == "" && strings.TrimSpace(hostLocalEmbed.APIKey) != "" {
				rawKey = hostLocalEmbed.APIKey
			}
			if out.Embedding.APIKeyVaultRef == "" && strings.TrimSpace(hostLocalEmbed.APIKeyVaultRef) != "" {
				out.Embedding.APIKeyVaultRef = strings.TrimSpace(hostLocalEmbed.APIKeyVaultRef)
			}
			if out.Embedding.APIKeyEnvRef == "" {
				out.Embedding.APIKeyEnvRef = config.RawHostLocalEmbedAPIKeyEnvRef(cfgPath)
			}
		}
	}
	vaultRef := strings.TrimSpace(out.Embedding.APIKeyVaultRef)
	configured, synced, syncMode := computeAPIKeySyncMeta(rawKey, vaultRef, out.Embedding.APIKeyEnvRef, h.HasVaultAPIKey(vaultRef))
	out.Embedding.HasAPIKey = configured
	out.Embedding.APIKeyConfigured = configured
	out.Embedding.APIKeySynced = synced
	out.Embedding.APIKeySyncMode = syncMode
	if ownerID := strings.TrimSpace(out.Embedding.OwnerHostID); ownerID != "" {
		out.Embedding.OwnerHostName = h.resolveHostDisplayName(ownerID)
	}
	return out
}
func redactMemoryConfig(m *config.MemoryConfig, cfgPath string) RedactedMemoryConfig {
	emb, envRef := m.EffectiveEmbedding(), config.RawMemoryEmbedAPIKeyEnvRef(cfgPath)
	configured, synced, syncMode := computeAPIKeySyncMeta(emb.APIKey, emb.APIKeyVaultRef, envRef, emb.APIKeyVaultRef != "")
	return RedactedMemoryConfig{Enabled: m.IsEnabled(), Coexistence: m.EffectiveCoexistence(), SnapshotMaxChars: m.EffectiveSnapshotMaxChars(), DisableClaudeAutoMemory: m.ShouldDisableClaudeAutoMemory(), Dream: RedactedMemoryDreamConfig{Enabled: m.DreamEnabled(), DailyAt: m.EffectiveDreamDailyAt(), Model: m.EffectiveDreamModel(), MinNewMessages: m.EffectiveDreamMinNewMessages()}, Embedding: RedactedMemoryEmbedConfig{Enabled: emb.Enabled, Provider: emb.Provider, LocalModel: emb.LocalModel, PreferredHost: strings.TrimSpace(emb.PreferredHost), OwnerHostID: strings.TrimSpace(emb.OwnerHostID), IdleTimeoutSec: emb.IdleTimeoutSec, MirrorURL: emb.MirrorURL, BaseURL: emb.BaseURL, Model: emb.Model, HasAPIKey: configured, APIKeyConfigured: configured, APIKeyVaultRef: emb.APIKeyVaultRef, APIKeySynced: synced, APIKeySyncMode: syncMode, APIKeyEnvRef: envRef}}
}
func isRedactedPlaceholder(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || strings.EqualFold(t, "REDACTED") {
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
		if rawKey := strings.TrimSpace(*patch.Embedding.APIKey); !isRedactedPlaceholder(rawKey) && config.ContainsEnvRef(rawKey) {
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
		if rawKey := strings.TrimSpace(*patch.Embedding.APIKey); strings.HasPrefix(rawKey, secretstore.RefPrefix) {
			resolved, err := h.ConsumeSecretRef(rawKey, "")
			if err != nil {
				return fmt.Errorf("resolve memory.embedding.apiKey secretRef: %w", err)
			}
			embCopy := *patch.Embedding
			embCopy.APIKey = &resolved
			patch.Embedding = &embCopy
		}
	}
	if patch.Embedding != nil && (patch.Embedding.ClearAPIKey == nil || !*patch.Embedding.ClearAPIKey) {
		if patch.Embedding.APIKeyVaultRef != nil {
			if err := h.ValidateConfigVaultRef(*patch.Embedding.APIKeyVaultRef); err != nil {
				return err
			}
		} else if patch.Embedding.APIKey != nil {
			if rawKey := strings.TrimSpace(*patch.Embedding.APIKey); !isRedactedPlaceholder(rawKey) {
				h.lanesMu.RLock()
				curRef := ""
				if h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil {
					curRef = h.cfg.Memory.Embedding.APIKeyVaultRef
				}
				h.lanesMu.RUnlock()
				if ref, ok, vErr := h.StoreConfigAPIKeyInVault(configVaultSlotMemoryEmbed, curRef, rawKey); vErr == nil && ok {
					embCopy := *patch.Embedding
					embCopy.APIKeyVaultRef = &ref
					embCopy.APIKey = nil
					patch.Embedding = &embCopy
				}
			}
		}
	}
	var hostLocalEmbedPatch *HostLocalEmbedConfigPatch
	if patch.Embedding != nil && (patch.Embedding.IdleTimeoutSec != nil || patch.Embedding.MirrorURL != nil) {
		hostLocalEmbedPatch = &HostLocalEmbedConfigPatch{
			IdleTimeoutSec: patch.Embedding.IdleTimeoutSec,
			MirrorURL:      patch.Embedding.MirrorURL,
		}
	}
	h.lanesMu.Lock()
	prevExpanded := cloneMemoryConfig(h.cfg.Memory)
	nextExpanded := mergeMemoryConfigExpanded(prevExpanded, patch)
	if patch.Embedding != nil && nextExpanded.Embedding != nil {
		// Auto-attribute loopback custom embedding endpoints to this host so
		// localhost URLs are never synced raw to peers and instead forward via Mesh.
		if patch.Embedding.BaseURL != nil {
			base := strings.TrimSpace(nextExpanded.Embedding.BaseURL)
			if config.IsLoopbackURL(base) {
				if patch.Embedding.OwnerHostID == nil || strings.TrimSpace(*patch.Embedding.OwnerHostID) == "" {
					nextExpanded.Embedding.OwnerHostID = strings.TrimSpace(h.HostID())
				}
				en := nextExpanded.Embedding.Enabled
				bu := base
				md := strings.TrimSpace(nextExpanded.Embedding.Model)
				if hostLocalEmbedPatch == nil {
					hostLocalEmbedPatch = &HostLocalEmbedConfigPatch{}
				}
				hostLocalEmbedPatch.Enabled = &en
				hostLocalEmbedPatch.BaseURL = &bu
				hostLocalEmbedPatch.Model = &md
				if nextExpanded.Embedding.APIKeyVaultRef != "" {
					vr := nextExpanded.Embedding.APIKeyVaultRef
					hostLocalEmbedPatch.APIKeyVaultRef = &vr
				} else if nextExpanded.Embedding.APIKey != "" {
					ak := nextExpanded.Embedding.APIKey
					hostLocalEmbedPatch.APIKey = &ak
				}
			} else if patch.Embedding.OwnerHostID == nil {
				nextExpanded.Embedding.OwnerHostID = ""
			}
		} else if patch.Embedding.Provider != nil && strings.EqualFold(strings.TrimSpace(*patch.Embedding.Provider), config.MemoryEmbedProviderLocal) && patch.Embedding.OwnerHostID == nil {
			nextExpanded.Embedding.OwnerHostID = ""
		}
	}
	if err := config.ValidateMemoryConfig(nextExpanded); err != nil {
		h.lanesMu.Unlock()
		return err
	}
	var hostLocalEmbedSnap *config.HostLocalEmbedConfig
	if hostLocalEmbedPatch != nil {
		if h.cfg.Node == nil {
			h.cfg.Node = &config.NodeConfig{}
		}
		h.cfg.Node.LocalEmbed = mergeHostLocalEmbedExpanded(h.effectiveHostLocalEmbedLocked(), *hostLocalEmbedPatch)
		hostLocalEmbedSnap = config.CloneHostLocalEmbedConfig(h.cfg.Node.LocalEmbed)
		if nextExpanded.Embedding != nil {
			nextExpanded.Embedding.IdleTimeoutSec = 0
			nextExpanded.Embedding.MirrorURL = ""
		}
	}
	topLevelPatched := patch.Enabled != nil || patch.Coexistence != nil || patch.SnapshotMaxChars != nil || patch.DisableClaudeAutoMemory != nil || patch.Dream != nil
	if topLevelPatched || strings.TrimSpace(nextExpanded.UpdatedAt) == "" {
		prevAt := ""
		if prevExpanded != nil {
			prevAt = strings.TrimSpace(prevExpanded.UpdatedAt)
		}
		nextExpanded.UpdatedAt = nextMonotonicEmbedTimestamp(prevAt)
	}
	var publishEmb *config.MemoryEmbedConfig
	if patch.Embedding != nil {
		prevPol, nextPol, clusterPatched := meshEmbeddingPolicyFromConfig(prevExpanded), meshEmbeddingPolicyFromConfig(nextExpanded), patch.Embedding.Enabled != nil || patch.Embedding.Provider != nil || patch.Embedding.LocalModel != nil || patch.Embedding.PreferredHost != nil || patch.Embedding.OwnerHostID != nil || patch.Embedding.BaseURL != nil || patch.Embedding.Model != nil || patch.Embedding.APIKeyVaultRef != nil || (patch.Embedding.ClearAPIKey != nil && *patch.Embedding.ClearAPIKey)
		if !meshEmbeddingPolicyFieldsEqual(prevPol, nextPol) || (clusterPatched && nextPol.UpdatedAt == "") {
			zzIf(nextExpanded.Embedding == nil, func() { nextExpanded.Embedding = &config.MemoryEmbedConfig{} })
			nextExpanded.Embedding.UpdatedAt = nextMonotonicEmbedTimestamp(prevPol.UpdatedAt)
			cp := *nextExpanded.Embedding
			publishEmb = &cp
		}
	}
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.Memory = nextExpanded
	nextExpandedSnap := cloneMemoryConfig(nextExpanded)
	memStore, engineCfg := h.memory, h.buildMemoryEngineConfigResolved(nextExpanded, "", formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil)))
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "", func(raw *config.HubConfig) error {
			raw.Memory = mergeMemoryConfigOnDisk(raw.Memory, prevExpanded, nextExpandedSnap, patch)
			if hostLocalEmbedPatch != nil {
				if raw.Node == nil {
					raw.Node = &config.NodeConfig{}
				}
				raw.Node.LocalEmbed = mergeHostLocalEmbedOnDisk(raw.Node.LocalEmbed, nil, hostLocalEmbedSnap, *hostLocalEmbedPatch)
				if raw.Memory != nil && raw.Memory.Embedding != nil {
					raw.Memory.Embedding.IdleTimeoutSec = 0
					raw.Memory.Embedding.MirrorURL = ""
				}
			}
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	zzIf(publishEmb != nil, func() { h.recordMeshEmbeddingPolicyToEventLog(publishEmb) })
	if memStore != nil {
		memStore.UpdateConfig(engineCfg)
		h.maybeKickMeshBackgroundEmbed()
	}
	h.notifySchedulesChanged()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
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
	zzIf(next == nil, func() { next = &config.MemoryConfig{} })
	if patch.Enabled != nil {
		v := *patch.Enabled
		next.Enabled = &v
	}
	zzIf(patch.Coexistence != nil, func() { next.Coexistence = strings.ToLower(strings.TrimSpace(*patch.Coexistence)) })
	zzIf(patch.SnapshotMaxChars != nil, func() { next.SnapshotMaxChars = *patch.SnapshotMaxChars })
	if patch.DisableClaudeAutoMemory != nil {
		v := *patch.DisableClaudeAutoMemory
		next.DisableClaudeAutoMemory = &v
	}
	if patch.Dream != nil {
		zzIf(next.Dream == nil, func() { next.Dream = &config.MemoryDreamConfig{} })
		if patch.Dream.Enabled != nil {
			v := *patch.Dream.Enabled
			next.Dream.Enabled = &v
		}
		zzIf(patch.Dream.DailyAt != nil, func() { next.Dream.DailyAt = strings.TrimSpace(*patch.Dream.DailyAt) })
		zzIf(patch.Dream.Model != nil, func() { next.Dream.Model = strings.TrimSpace(*patch.Dream.Model) })
		zzIf(patch.Dream.MinNewMessages != nil, func() { next.Dream.MinNewMessages = *patch.Dream.MinNewMessages })
	}
	if patch.Embedding != nil {
		zzIf(next.Embedding == nil, func() { next.Embedding = &config.MemoryEmbedConfig{} })
		zzIf(patch.Embedding.Enabled != nil, func() { next.Embedding.Enabled = *patch.Embedding.Enabled })
		zzIf(patch.Embedding.Provider != nil, func() { next.Embedding.Provider = strings.ToLower(strings.TrimSpace(*patch.Embedding.Provider)) })
		zzIf(patch.Embedding.LocalModel != nil, func() { next.Embedding.LocalModel = strings.ToLower(strings.TrimSpace(*patch.Embedding.LocalModel)) })
		zzIf(patch.Embedding.PreferredHost != nil, func() { next.Embedding.PreferredHost = strings.TrimSpace(*patch.Embedding.PreferredHost) })
		zzIf(patch.Embedding.OwnerHostID != nil, func() { next.Embedding.OwnerHostID = strings.TrimSpace(*patch.Embedding.OwnerHostID) })
		zzIf(patch.Embedding.IdleTimeoutSec != nil, func() { next.Embedding.IdleTimeoutSec = *patch.Embedding.IdleTimeoutSec })
		zzIf(patch.Embedding.MirrorURL != nil, func() { next.Embedding.MirrorURL = strings.TrimSpace(*patch.Embedding.MirrorURL) })
		zzIf(patch.Embedding.BaseURL != nil, func() { next.Embedding.BaseURL = strings.TrimSpace(*patch.Embedding.BaseURL) })
		zzIf(patch.Embedding.Model != nil, func() { next.Embedding.Model = strings.TrimSpace(*patch.Embedding.Model) })
		if patch.Embedding.ClearAPIKey != nil && *patch.Embedding.ClearAPIKey {
			next.Embedding.APIKey = ""
			next.Embedding.APIKeyVaultRef = ""
		} else if patch.Embedding.APIKeyVaultRef != nil {
			ref := strings.TrimSpace(*patch.Embedding.APIKeyVaultRef)
			next.Embedding.APIKeyVaultRef = ref
			if ref != "" {
				next.Embedding.APIKey = ""
			}
		} else if patch.Embedding.APIKey != nil {
			rawKey := strings.TrimSpace(*patch.Embedding.APIKey)
			zzIf(!isRedactedPlaceholder(rawKey), func() { next.Embedding.APIKey = rawKey })
		}
	}
	return next
}
func mergeMemoryConfigOnDisk(curDisk, prevExpanded, nextExpanded *config.MemoryConfig, patch MemoryConfigPatch) *config.MemoryConfig {
	out := cloneMemoryConfig(curDisk)
	zzIf(out == nil, func() { out = &config.MemoryConfig{} })
	if nextExpanded.Enabled != nil {
		v := *nextExpanded.Enabled
		out.Enabled = &v
	}
	zzIf(nextExpanded.Coexistence != "", func() { out.Coexistence = nextExpanded.Coexistence })
	zzIf(nextExpanded.SnapshotMaxChars > 0 || patch.SnapshotMaxChars != nil, func() { out.SnapshotMaxChars = nextExpanded.SnapshotMaxChars })
	if nextExpanded.DisableClaudeAutoMemory != nil {
		v := *nextExpanded.DisableClaudeAutoMemory
		out.DisableClaudeAutoMemory = &v
	}
	zzIf(nextExpanded.UpdatedAt != "", func() { out.UpdatedAt = nextExpanded.UpdatedAt })
	if nextExpanded.Dream != nil {
		zzIf(out.Dream == nil, func() { out.Dream = &config.MemoryDreamConfig{} })
		if nextExpanded.Dream.Enabled != nil {
			v := *nextExpanded.Dream.Enabled
			out.Dream.Enabled = &v
		}
		out.Dream.DailyAt, out.Dream.MinNewMessages = nextExpanded.Dream.DailyAt, nextExpanded.Dream.MinNewMessages
		if patch.Dream != nil && patch.Dream.Model != nil {
			submitted, prevModel := strings.TrimSpace(*patch.Dream.Model), prevExpanded.EffectiveDreamModel()
			zzIf(!(submitted == prevModel && config.ContainsEnvRef(out.Dream.Model)), func() { out.Dream.Model = submitted })
		}
	}
	if nextExpanded.Embedding != nil {
		zzIf(out.Embedding == nil, func() { out.Embedding = &config.MemoryEmbedConfig{} })
		out.Embedding.Enabled = nextExpanded.Embedding.Enabled
		zzIf(nextExpanded.Embedding.Provider != "", func() { out.Embedding.Provider = nextExpanded.Embedding.Provider })
		zzIf(nextExpanded.Embedding.LocalModel != "", func() { out.Embedding.LocalModel = nextExpanded.Embedding.LocalModel })
		out.Embedding.PreferredHost = strings.TrimSpace(nextExpanded.Embedding.PreferredHost)
		out.Embedding.OwnerHostID = strings.TrimSpace(nextExpanded.Embedding.OwnerHostID)
		zzIf(nextExpanded.Embedding.UpdatedAt != "", func() { out.Embedding.UpdatedAt = nextExpanded.Embedding.UpdatedAt })
		zzIf(nextExpanded.Embedding.IdleTimeoutSec > 0 || (patch.Embedding != nil && patch.Embedding.IdleTimeoutSec != nil), func() { out.Embedding.IdleTimeoutSec = nextExpanded.Embedding.IdleTimeoutSec })
		prevEmb := prevExpanded.EffectiveEmbedding()
		if patch.Embedding != nil && patch.Embedding.MirrorURL != nil {
			submitted := strings.TrimSpace(*patch.Embedding.MirrorURL)
			zzIf(!(submitted == prevEmb.MirrorURL && config.ContainsEnvRef(out.Embedding.MirrorURL)), func() { out.Embedding.MirrorURL = submitted })
		}
		if patch.Embedding != nil && patch.Embedding.BaseURL != nil {
			submitted := strings.TrimSpace(*patch.Embedding.BaseURL)
			zzIf(!(submitted == prevEmb.BaseURL && config.ContainsEnvRef(out.Embedding.BaseURL)), func() { out.Embedding.BaseURL = submitted })
		}
		if patch.Embedding != nil && patch.Embedding.Model != nil {
			submitted := strings.TrimSpace(*patch.Embedding.Model)
			zzIf(!(submitted == prevEmb.Model && config.ContainsEnvRef(out.Embedding.Model)), func() { out.Embedding.Model = submitted })
		}
		out.Embedding.APIKeyVaultRef = strings.TrimSpace(nextExpanded.Embedding.APIKeyVaultRef)
		if patch.Embedding != nil {
			if patch.Embedding.ClearAPIKey != nil && *patch.Embedding.ClearAPIKey {
				out.Embedding.APIKey = ""
				out.Embedding.APIKeyVaultRef = ""
			} else if out.Embedding.APIKeyVaultRef != "" {
				if !config.ContainsEnvRef(out.Embedding.APIKey) {
					out.Embedding.APIKey = ""
				}
			} else if patch.Embedding.APIKey != nil {
				if submitted := strings.TrimSpace(*patch.Embedding.APIKey); !isRedactedPlaceholder(submitted) {
					zzIf(!(submitted == prevEmb.APIKey && config.ContainsEnvRef(out.Embedding.APIKey)), func() { out.Embedding.APIKey = submitted })
				}
			}
		}
	}
	return out
}
