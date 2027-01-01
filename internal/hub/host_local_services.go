package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/secretstore"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type RedactedHostLocalASRConfig struct {
	Enabled          bool   `json:"enabled"`
	BaseURL          string `json:"baseUrl,omitempty"`
	Model            string `json:"model,omitempty"`
	HasAPIKey        bool   `json:"hasApiKey,omitempty"`
	APIKeyConfigured bool   `json:"apiKeyConfigured,omitempty"`
	APIKeyVaultRef   string `json:"apiKeyVaultRef,omitempty"`
	APIKeySynced     bool   `json:"apiKeySynced,omitempty"`
	APIKeySyncMode   string `json:"apiKeySyncMode,omitempty"`
	APIKeyEnvRef     string `json:"apiKeyEnvRef,omitempty"`
	IdleTimeoutSec   int    `json:"idleTimeoutSec"`
	MirrorURL        string `json:"mirrorUrl,omitempty"`
	Configured       bool   `json:"configured"`
	EffectiveLabel   string `json:"effectiveLabel,omitempty"`
}

type HostLocalASRConfigPatch struct {
	Enabled        *bool   `json:"enabled,omitempty"`
	BaseURL        *string `json:"baseUrl,omitempty"`
	Model          *string `json:"model,omitempty"`
	APIKey         *string `json:"apiKey,omitempty"`
	APIKeyVaultRef *string `json:"apiKeyVaultRef,omitempty"`
	ClearAPIKey    *bool   `json:"clearApiKey,omitempty"`
	IdleTimeoutSec *int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      *string `json:"mirrorUrl,omitempty"`
}

type RedactedHostLocalEmbedConfig struct {
	Enabled          bool   `json:"enabled"`
	BaseURL          string `json:"baseUrl,omitempty"`
	Model            string `json:"model,omitempty"`
	HasAPIKey        bool   `json:"hasApiKey,omitempty"`
	APIKeyConfigured bool   `json:"apiKeyConfigured,omitempty"`
	APIKeyVaultRef   string `json:"apiKeyVaultRef,omitempty"`
	APIKeySynced     bool   `json:"apiKeySynced,omitempty"`
	APIKeySyncMode   string `json:"apiKeySyncMode,omitempty"`
	APIKeyEnvRef     string `json:"apiKeyEnvRef,omitempty"`
	IdleTimeoutSec   int    `json:"idleTimeoutSec"`
	MirrorURL        string `json:"mirrorUrl,omitempty"`
	Configured       bool   `json:"configured"`
}

type HostLocalEmbedConfigPatch struct {
	Enabled        *bool   `json:"enabled,omitempty"`
	BaseURL        *string `json:"baseUrl,omitempty"`
	Model          *string `json:"model,omitempty"`
	APIKey         *string `json:"apiKey,omitempty"`
	APIKeyVaultRef *string `json:"apiKeyVaultRef,omitempty"`
	ClearAPIKey    *bool   `json:"clearApiKey,omitempty"`
	IdleTimeoutSec *int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      *string `json:"mirrorUrl,omitempty"`
}

func formatHostLocalASREffectiveLabel(c *config.HostLocalASRConfig) string {
	if c == nil || !c.IsActive() {
		return ""
	}
	model := strings.TrimSpace(c.Model)
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(c.BaseURL)); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	if model != "" && host != "" {
		return host + " · " + model
	}
	return cmp.Or(model, host)
}

func rejectHostLocalASRPatchEnvRefs(patch HostLocalASRConfigPatch) error {
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(rawKey) && config.ContainsEnvRef(rawKey) {
			return errors.New("localAsr.apiKey cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly")
		}
	}
	return nil
}

func rejectHostLocalEmbedPatchEnvRefs(patch HostLocalEmbedConfigPatch) error {
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(rawKey) && config.ContainsEnvRef(rawKey) {
			return errors.New("localEmbed.apiKey cannot contain ${VAR} environment references via API; edit config/bots.json or .env directly")
		}
	}
	return nil
}

func mergeHostLocalASRExpanded(cur *config.HostLocalASRConfig, patch HostLocalASRConfigPatch) *config.HostLocalASRConfig {
	next := config.CloneHostLocalASRConfig(cur)
	if next == nil {
		next = &config.HostLocalASRConfig{}
	}
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	if patch.BaseURL != nil {
		next.BaseURL = strings.TrimSpace(*patch.BaseURL)
	}
	if patch.Model != nil {
		next.Model = strings.TrimSpace(*patch.Model)
	}
	if patch.IdleTimeoutSec != nil {
		next.IdleTimeoutSec = *patch.IdleTimeoutSec
	}
	if patch.MirrorURL != nil {
		next.MirrorURL = strings.TrimSpace(*patch.MirrorURL)
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		next.APIKey = ""
		next.APIKeyVaultRef = ""
	} else if patch.APIKeyVaultRef != nil {
		ref := strings.TrimSpace(*patch.APIKeyVaultRef)
		next.APIKeyVaultRef = ref
		if ref != "" {
			next.APIKey = ""
		}
	} else if patch.APIKey != nil {
		rawKey := strings.TrimSpace(*patch.APIKey)
		if !isRedactedPlaceholder(rawKey) {
			next.APIKey = rawKey
			if rawKey != "" {
				next.APIKeyVaultRef = ""
			}
		}
	}
	return next
}

func mergeHostLocalASROnDisk(curDisk, prevExpanded, nextExpanded *config.HostLocalASRConfig, patch HostLocalASRConfigPatch) *config.HostLocalASRConfig {
	out := config.CloneHostLocalASRConfig(curDisk)
	if out == nil {
		out = &config.HostLocalASRConfig{}
	}
	out.Enabled = nextExpanded.Enabled
	if patch.IdleTimeoutSec != nil || nextExpanded.IdleTimeoutSec > 0 {
		out.IdleTimeoutSec = nextExpanded.IdleTimeoutSec
	}
	if patch.MirrorURL != nil {
		out.MirrorURL = strings.TrimSpace(*patch.MirrorURL)
	}
	out.APIKeyVaultRef = strings.TrimSpace(nextExpanded.APIKeyVaultRef)
	prevBase, prevModel, prevKey := "", "", ""
	if prevExpanded != nil {
		prevBase = strings.TrimSpace(prevExpanded.BaseURL)
		prevModel = strings.TrimSpace(prevExpanded.Model)
		prevKey = strings.TrimSpace(prevExpanded.APIKey)
	}
	if patch.BaseURL != nil {
		submitted := strings.TrimSpace(*patch.BaseURL)
		if !(submitted == prevBase && config.ContainsEnvRef(out.BaseURL)) {
			out.BaseURL = submitted
		}
	}
	if patch.Model != nil {
		submitted := strings.TrimSpace(*patch.Model)
		if !(submitted == prevModel && config.ContainsEnvRef(out.Model)) {
			out.Model = submitted
		}
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		out.APIKey = ""
		out.APIKeyVaultRef = ""
	} else if out.APIKeyVaultRef != "" {
		if !config.ContainsEnvRef(out.APIKey) {
			out.APIKey = ""
		}
	} else if patch.APIKey != nil {
		if submitted := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(submitted) {
			if !(submitted == prevKey && config.ContainsEnvRef(out.APIKey)) {
				out.APIKey = submitted
			}
		}
	}
	return out
}

func mergeHostLocalEmbedExpanded(cur *config.HostLocalEmbedConfig, patch HostLocalEmbedConfigPatch) *config.HostLocalEmbedConfig {
	next := config.CloneHostLocalEmbedConfig(cur)
	if next == nil {
		next = &config.HostLocalEmbedConfig{}
	}
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	if patch.BaseURL != nil {
		next.BaseURL = strings.TrimSpace(*patch.BaseURL)
	}
	if patch.Model != nil {
		next.Model = strings.TrimSpace(*patch.Model)
	}
	if patch.IdleTimeoutSec != nil {
		next.IdleTimeoutSec = *patch.IdleTimeoutSec
	}
	if patch.MirrorURL != nil {
		next.MirrorURL = strings.TrimSpace(*patch.MirrorURL)
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		next.APIKey = ""
		next.APIKeyVaultRef = ""
	} else if patch.APIKeyVaultRef != nil {
		ref := strings.TrimSpace(*patch.APIKeyVaultRef)
		next.APIKeyVaultRef = ref
		if ref != "" {
			next.APIKey = ""
		}
	} else if patch.APIKey != nil {
		rawKey := strings.TrimSpace(*patch.APIKey)
		if !isRedactedPlaceholder(rawKey) {
			next.APIKey = rawKey
			if rawKey != "" {
				next.APIKeyVaultRef = ""
			}
		}
	}
	return next
}

func mergeHostLocalEmbedOnDisk(curDisk, prevExpanded, nextExpanded *config.HostLocalEmbedConfig, patch HostLocalEmbedConfigPatch) *config.HostLocalEmbedConfig {
	out := config.CloneHostLocalEmbedConfig(curDisk)
	if out == nil {
		out = &config.HostLocalEmbedConfig{}
	}
	out.Enabled = nextExpanded.Enabled
	if patch.IdleTimeoutSec != nil || nextExpanded.IdleTimeoutSec > 0 {
		out.IdleTimeoutSec = nextExpanded.IdleTimeoutSec
	}
	if patch.MirrorURL != nil {
		out.MirrorURL = strings.TrimSpace(*patch.MirrorURL)
	}
	out.APIKeyVaultRef = strings.TrimSpace(nextExpanded.APIKeyVaultRef)
	prevBase, prevModel, prevKey := "", "", ""
	if prevExpanded != nil {
		prevBase = strings.TrimSpace(prevExpanded.BaseURL)
		prevModel = strings.TrimSpace(prevExpanded.Model)
		prevKey = strings.TrimSpace(prevExpanded.APIKey)
	}
	if patch.BaseURL != nil {
		submitted := strings.TrimSpace(*patch.BaseURL)
		if !(submitted == prevBase && config.ContainsEnvRef(out.BaseURL)) {
			out.BaseURL = submitted
		}
	}
	if patch.Model != nil {
		submitted := strings.TrimSpace(*patch.Model)
		if !(submitted == prevModel && config.ContainsEnvRef(out.Model)) {
			out.Model = submitted
		}
	}
	if patch.ClearAPIKey != nil && *patch.ClearAPIKey {
		out.APIKey = ""
		out.APIKeyVaultRef = ""
	} else if out.APIKeyVaultRef != "" {
		if !config.ContainsEnvRef(out.APIKey) {
			out.APIKey = ""
		}
	} else if patch.APIKey != nil {
		if submitted := strings.TrimSpace(*patch.APIKey); !isRedactedPlaceholder(submitted) {
			if !(submitted == prevKey && config.ContainsEnvRef(out.APIKey)) {
				out.APIKey = submitted
			}
		}
	}
	return out
}

func (h *Hub) effectiveHostLocalASRLocked() *config.HostLocalASRConfig {
	if h == nil || h.cfg == nil {
		return nil
	}
	var out *config.HostLocalASRConfig
	if h.cfg.Node != nil && h.cfg.Node.LocalASR != nil {
		out = config.CloneHostLocalASRConfig(h.cfg.Node.LocalASR)
	}
	if out == nil {
		out = &config.HostLocalASRConfig{}
	}
	// Legacy fallback if unmigrated in-memory HubConfig still carries host-local fields on VoiceASR.
	if h.cfg.VoiceASR != nil {
		if out.IdleTimeoutSec == 0 && h.cfg.VoiceASR.IdleTimeoutSec > 0 {
			out.IdleTimeoutSec = h.cfg.VoiceASR.IdleTimeoutSec
		}
		if out.MirrorURL == "" && strings.TrimSpace(h.cfg.VoiceASR.MirrorURL) != "" {
			out.MirrorURL = strings.TrimSpace(h.cfg.VoiceASR.MirrorURL)
		}
		if strings.TrimSpace(out.BaseURL) == "" && config.IsLoopbackURL(strings.TrimSpace(h.cfg.VoiceASR.BaseURL)) {
			out.Enabled = true
			out.BaseURL = strings.TrimSpace(h.cfg.VoiceASR.BaseURL)
			out.Model = strings.TrimSpace(h.cfg.VoiceASR.Model)
			out.APIKey = strings.TrimSpace(h.cfg.VoiceASR.APIKey)
			out.APIKeyVaultRef = strings.TrimSpace(h.cfg.VoiceASR.APIKeyVaultRef)
		}
	}
	return out
}

func (h *Hub) effectiveHostLocalEmbedLocked() *config.HostLocalEmbedConfig {
	if h == nil || h.cfg == nil {
		return nil
	}
	var out *config.HostLocalEmbedConfig
	if h.cfg.Node != nil && h.cfg.Node.LocalEmbed != nil {
		out = config.CloneHostLocalEmbedConfig(h.cfg.Node.LocalEmbed)
	}
	if out == nil {
		out = &config.HostLocalEmbedConfig{}
	}
	if h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil {
		e := h.cfg.Memory.Embedding
		if out.IdleTimeoutSec == 0 && e.IdleTimeoutSec > 0 {
			out.IdleTimeoutSec = e.IdleTimeoutSec
		}
		if out.MirrorURL == "" && strings.TrimSpace(e.MirrorURL) != "" {
			out.MirrorURL = strings.TrimSpace(e.MirrorURL)
		}
		if strings.TrimSpace(out.BaseURL) == "" && config.IsLoopbackURL(strings.TrimSpace(e.BaseURL)) {
			out.Enabled = e.Enabled
			out.BaseURL = strings.TrimSpace(e.BaseURL)
			out.Model = strings.TrimSpace(e.Model)
			out.APIKey = strings.TrimSpace(e.APIKey)
			out.APIKeyVaultRef = strings.TrimSpace(e.APIKeyVaultRef)
		}
	}
	return out
}

func (h *Hub) HostLocalASRConfig() RedactedHostLocalASRConfig {
	if h == nil {
		return RedactedHostLocalASRConfig{IdleTimeoutSec: config.DefaultVoiceASRIdleSec}
	}
	h.lanesMu.RLock()
	la := h.effectiveHostLocalASRLocked()
	cfgPath := ""
	if h.cfg != nil {
		cfgPath = h.cfg.ConfigPath
	}
	h.lanesMu.RUnlock()

	envRef := cmp.Or(config.RawHostLocalASRAPIKeyEnvRef(cfgPath), config.RawVoiceASRAPIKeyEnvRef(cfgPath))
	idleSec := config.DefaultVoiceASRIdleSec
	if la != nil && la.IdleTimeoutSec > 0 {
		idleSec = la.IdleTimeoutSec
	}
	out := RedactedHostLocalASRConfig{
		IdleTimeoutSec: idleSec,
		APIKeyEnvRef:   envRef,
	}
	rawKey, vaultRef := "", ""
	if la != nil {
		out.Enabled = la.Enabled
		out.BaseURL = strings.TrimSpace(la.BaseURL)
		out.Model = strings.TrimSpace(la.Model)
		out.MirrorURL = strings.TrimSpace(la.MirrorURL)
		out.Configured = la.IsActive()
		out.EffectiveLabel = formatHostLocalASREffectiveLabel(la)
		rawKey, vaultRef = strings.TrimSpace(la.APIKey), strings.TrimSpace(la.APIKeyVaultRef)
	}
	configured, synced, syncMode := computeAPIKeySyncMeta(rawKey, vaultRef, envRef, h.HasVaultAPIKey(vaultRef))
	out.HasAPIKey = configured
	out.APIKeyConfigured = configured
	out.APIKeyVaultRef = vaultRef
	out.APIKeySynced = synced
	out.APIKeySyncMode = syncMode
	return out
}

func (h *Hub) ValidateHostLocalASRPatch(patch HostLocalASRConfigPatch) error {
	if err := rejectHostLocalASRPatchEnvRefs(patch); err != nil {
		return err
	}
	h.lanesMu.RLock()
	cur := h.effectiveHostLocalASRLocked()
	merged := mergeHostLocalASRExpanded(cur, patch)
	h.lanesMu.RUnlock()
	return config.ValidateHostLocalASRConfig(merged)
}

func (h *Hub) SetHostLocalASRConfig(patch HostLocalASRConfigPatch) error {
	if err := rejectHostLocalASRPatchEnvRefs(patch); err != nil {
		return err
	}
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); strings.HasPrefix(rawKey, secretstore.RefPrefix) {
			resolved, err := h.ConsumeSecretRef(rawKey, "")
			if err != nil {
				return fmt.Errorf("resolve localAsr.apiKey secretRef: %w", err)
			}
			patch.APIKey = &resolved
		}
	}
	if patch.APIKeyVaultRef != nil && (patch.ClearAPIKey == nil || !*patch.ClearAPIKey) {
		if err := h.ValidateConfigVaultRef(*patch.APIKeyVaultRef); err != nil {
			return err
		}
	}
	h.lanesMu.Lock()
	prevExpanded := h.effectiveHostLocalASRLocked()
	nextExpanded := mergeHostLocalASRExpanded(prevExpanded, patch)
	if err := config.ValidateHostLocalASRConfig(nextExpanded); err != nil {
		h.lanesMu.Unlock()
		return err
	}
	if h.cfg.Node == nil {
		h.cfg.Node = &config.NodeConfig{}
	}
	h.cfg.Node.LocalASR = nextExpanded
	// Clear legacy host-local fields from global VoiceASR so host-local changes never leak globally.
	if h.cfg.VoiceASR != nil {
		if patch.IdleTimeoutSec != nil {
			h.cfg.VoiceASR.IdleTimeoutSec = 0
		}
		if patch.MirrorURL != nil {
			h.cfg.VoiceASR.MirrorURL = ""
		}
	}
	nextSnap := config.CloneHostLocalASRConfig(nextExpanded)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	whisperMgr := h.localWhisper
	activeWhisperModel := ""
	if h.cfg.VoiceASR != nil && h.cfg.VoiceASR.EffectiveProvider() == config.VoiceASRProviderLocal {
		activeWhisperModel = h.cfg.VoiceASR.EffectiveLocalModel()
	}
	h.lanesMu.Unlock()

	if whisperMgr != nil {
		idleSec := nextSnap.IdleTimeoutSec
		if idleSec <= 0 {
			idleSec = config.DefaultVoiceASRIdleSec
		}
		whisperMgr.SetConfig(activeWhisperModel, idleSec)
	}
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "hostLocalAsr", func(raw *config.HubConfig) error {
			if raw.Node == nil {
				raw.Node = &config.NodeConfig{}
			}
			raw.Node.LocalASR = mergeHostLocalASROnDisk(raw.Node.LocalASR, prevExpanded, nextSnap, patch)
			if raw.VoiceASR != nil {
				if patch.IdleTimeoutSec != nil {
					raw.VoiceASR.IdleTimeoutSec = 0
				}
				if patch.MirrorURL != nil {
					raw.VoiceASR.MirrorURL = ""
				}
			}
			return nil
		})
	}
	// Host-local change: broadcast locally for UI refresh + cluster capability update,
	// intentionally WITHOUT calling notifyLocalSettingsSync (never overwrites other hosts).
	h.broadcast(Event{Type: "settings_changed", Payload: map[string]any{"section": "host_local_asr"}})
	h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": h.HostID()})
	return nil
}

func (h *Hub) TestHostLocalASR(ctx context.Context, override *HostLocalASRConfigPatch) VoiceASRTestResult {
	h.lanesMu.RLock()
	cur := h.effectiveHostLocalASRLocked()
	var merged *config.HostLocalASRConfig
	if override != nil {
		if err := rejectHostLocalASRPatchEnvRefs(*override); err != nil {
			h.lanesMu.RUnlock()
			return VoiceASRTestResult{OK: false, Error: err.Error()}
		}
		merged = mergeHostLocalASRExpanded(cur, *override)
		if err := config.ValidateHostLocalASRConfig(merged); err != nil {
			h.lanesMu.RUnlock()
			return VoiceASRTestResult{OK: false, Error: err.Error()}
		}
	} else {
		merged = cur
	}
	h.lanesMu.RUnlock()

	if merged == nil || strings.TrimSpace(merged.BaseURL) == "" {
		return VoiceASRTestResult{OK: false, Error: ErrVoiceASRNotConfigured.Error()}
	}
	started := time.Now()
	testCtx, cancel := context.WithTimeout(ctx, testVoiceASRTimeoutSec*time.Second)
	defer cancel()
	asrCfg := &config.VoiceASRConfig{
		Provider: config.VoiceASRProviderCustom,
		BaseURL:  strings.TrimSpace(merged.BaseURL),
		Model:    strings.TrimSpace(merged.Model),
		APIKey:   h.ResolveConfigAPIKey(merged.APIKey, merged.APIKeyVaultRef),
	}
	endpoint := NormalizeOpenAITranscriptionEndpoint(asrCfg.BaseURL)
	silentWav := buildSilentWav16kHz(8000)
	_, err := callOpenAITranscription(testCtx, asrCfg, VoiceTranscribeRequest{
		Audio:       silentWav,
		Filename:    "pebble-test.wav",
		ContentType: "audio/wav",
	}, testVoiceASRTimeoutSec)
	latencyMs := time.Since(started).Milliseconds()
	if err != nil {
		return VoiceASRTestResult{
			OK:        false,
			Endpoint:  endpoint,
			Model:     strings.TrimSpace(merged.Model),
			LatencyMs: latencyMs,
			Error:     err.Error(),
		}
	}
	return VoiceASRTestResult{
		OK:        true,
		Endpoint:  endpoint,
		Model:     strings.TrimSpace(merged.Model),
		LatencyMs: latencyMs,
	}
}

func (h *Hub) HostLocalEmbedConfig() RedactedHostLocalEmbedConfig {
	if h == nil {
		return RedactedHostLocalEmbedConfig{IdleTimeoutSec: config.DefaultMemoryEmbedIdleSec}
	}
	h.lanesMu.RLock()
	le := h.effectiveHostLocalEmbedLocked()
	cfgPath := ""
	if h.cfg != nil {
		cfgPath = h.cfg.ConfigPath
	}
	h.lanesMu.RUnlock()

	envRef := cmp.Or(config.RawHostLocalEmbedAPIKeyEnvRef(cfgPath), config.RawMemoryEmbedAPIKeyEnvRef(cfgPath))
	idleSec := config.DefaultMemoryEmbedIdleSec
	if le != nil && le.IdleTimeoutSec > 0 {
		idleSec = le.IdleTimeoutSec
	}
	out := RedactedHostLocalEmbedConfig{
		IdleTimeoutSec: idleSec,
		APIKeyEnvRef:   envRef,
	}
	rawKey, vaultRef := "", ""
	if le != nil {
		out.Enabled = le.Enabled
		out.BaseURL = strings.TrimSpace(le.BaseURL)
		out.Model = strings.TrimSpace(le.Model)
		out.MirrorURL = strings.TrimSpace(le.MirrorURL)
		out.Configured = le.IsActive()
		rawKey, vaultRef = strings.TrimSpace(le.APIKey), strings.TrimSpace(le.APIKeyVaultRef)
	}
	configured, synced, syncMode := computeAPIKeySyncMeta(rawKey, vaultRef, envRef, h.HasVaultAPIKey(vaultRef))
	out.HasAPIKey = configured
	out.APIKeyConfigured = configured
	out.APIKeyVaultRef = vaultRef
	out.APIKeySynced = synced
	out.APIKeySyncMode = syncMode
	return out
}

func (h *Hub) ValidateHostLocalEmbedPatch(patch HostLocalEmbedConfigPatch) error {
	if err := rejectHostLocalEmbedPatchEnvRefs(patch); err != nil {
		return err
	}
	h.lanesMu.RLock()
	cur := h.effectiveHostLocalEmbedLocked()
	merged := mergeHostLocalEmbedExpanded(cur, patch)
	h.lanesMu.RUnlock()
	return config.ValidateHostLocalEmbedConfig(merged)
}

func (h *Hub) SetHostLocalEmbedConfig(patch HostLocalEmbedConfigPatch) error {
	if err := rejectHostLocalEmbedPatchEnvRefs(patch); err != nil {
		return err
	}
	if patch.APIKey != nil {
		if rawKey := strings.TrimSpace(*patch.APIKey); strings.HasPrefix(rawKey, secretstore.RefPrefix) {
			resolved, err := h.ConsumeSecretRef(rawKey, "")
			if err != nil {
				return fmt.Errorf("resolve localEmbed.apiKey secretRef: %w", err)
			}
			patch.APIKey = &resolved
		}
	}
	if patch.APIKeyVaultRef != nil && (patch.ClearAPIKey == nil || !*patch.ClearAPIKey) {
		if err := h.ValidateConfigVaultRef(*patch.APIKeyVaultRef); err != nil {
			return err
		}
	}
	h.lanesMu.Lock()
	prevExpanded := h.effectiveHostLocalEmbedLocked()
	nextExpanded := mergeHostLocalEmbedExpanded(prevExpanded, patch)
	if err := config.ValidateHostLocalEmbedConfig(nextExpanded); err != nil {
		h.lanesMu.Unlock()
		return err
	}
	if h.cfg.Node == nil {
		h.cfg.Node = &config.NodeConfig{}
	}
	h.cfg.Node.LocalEmbed = nextExpanded
	if h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil {
		if patch.IdleTimeoutSec != nil {
			h.cfg.Memory.Embedding.IdleTimeoutSec = 0
		}
		if patch.MirrorURL != nil {
			h.cfg.Memory.Embedding.MirrorURL = ""
		}
	}
	nextSnap := config.CloneHostLocalEmbedConfig(nextExpanded)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	memStore := h.memory
	engineCfg := h.buildMemoryEngineConfigResolved(h.cfg.Memory, "", formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil)))
	h.lanesMu.Unlock()

	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "hostLocalEmbed", func(raw *config.HubConfig) error {
			if raw.Node == nil {
				raw.Node = &config.NodeConfig{}
			}
			raw.Node.LocalEmbed = mergeHostLocalEmbedOnDisk(raw.Node.LocalEmbed, prevExpanded, nextSnap, patch)
			if raw.Memory != nil && raw.Memory.Embedding != nil {
				if patch.IdleTimeoutSec != nil {
					raw.Memory.Embedding.IdleTimeoutSec = 0
				}
				if patch.MirrorURL != nil {
					raw.Memory.Embedding.MirrorURL = ""
				}
			}
			return nil
		})
	}
	if memStore != nil {
		memStore.UpdateConfig(engineCfg)
		h.maybeKickMeshBackgroundEmbed()
	}
	h.broadcast(Event{Type: "settings_changed", Payload: map[string]any{"section": "host_local_embed"}})
	h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": h.HostID()})
	return nil
}
