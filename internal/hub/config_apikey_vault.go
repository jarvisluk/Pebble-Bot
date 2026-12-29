package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/vault"
	"errors"
	"fmt"
	"strings"
)

const (
	ConfigAPIKeyVaultPrefix = config.ConfigAPIKeyVaultPrefix

	configVaultSlotBackgroundModel = "pebble.config.background_model.api_key"
	configVaultSlotVoicePolish     = "pebble.config.voice_polish.api_key"
	configVaultSlotVoiceASR        = "pebble.config.voice_asr.api_key"
	configVaultSlotMemoryEmbed     = "pebble.config.memory_embedding.api_key"
	configVaultManagedTag          = "system-config"
)

// SetOnVaultChanged registers a callback invoked whenever Hub stores or updates
// a managed encrypted Vault item (such as an OpenAI-compatible config API key)
// so the HTTP server can trigger asynchronous E2EE Vault sync across the Mesh.
func (h *Hub) SetOnVaultChanged(fn func()) {
	if h == nil {
		return
	}
	h.onVaultChangedMu.Lock()
	h.onVaultChanged = fn
	h.onVaultChangedMu.Unlock()
}

func (h *Hub) notifyLocalVaultSync() {
	if h == nil {
		return
	}
	h.onVaultChangedMu.RLock()
	fn := h.onVaultChanged
	h.onVaultChangedMu.RUnlock()
	if fn != nil {
		fn()
	}
}

func parseConfigVaultItemID(vaultRef string) string {
	ref := strings.TrimSpace(vaultRef)
	if !config.IsValidConfigVaultRef(ref) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(ref, ConfigAPIKeyVaultPrefix))
}

func extractAPIKeyFromVaultRecord(rec vault.StoredRecord, sec vault.SecretPayload) string {
	if rec.Kind == vault.KindSystemKey && rec.Subkind == vault.SubkindAPIEnv {
		for _, k := range []string{"API_KEY", "OPENAI_API_KEY", "api_key"} {
			if v := strings.TrimSpace(sec.Env[k]); v != "" {
				return v
			}
		}
		for _, v := range sec.Env {
			if clean := strings.TrimSpace(v); clean != "" {
				return clean
			}
		}
	}
	if p := strings.TrimSpace(sec.Password); p != "" {
		return p
	}
	for _, v := range sec.CustomFields {
		if clean := strings.TrimSpace(v); clean != "" {
			return clean
		}
	}
	return ""
}

// ResolveConfigAPIKey resolves an OpenAI-compatible API key from its cluster-synced
// Vault reference first, falling back to the local rawKey if no Vault ref is set
// or the Vault record is not yet decrypted locally.
func (h *Hub) ResolveConfigAPIKey(rawKey, vaultRef string) string {
	if itemID := parseConfigVaultItemID(vaultRef); itemID != "" && h != nil && h.store != nil {
		rec, found, err := h.store.GetVaultRecord(itemID, false)
		if err != nil || !found {
			if canon := h.ResolveCanonicalVaultID(itemID); canon != "" && canon != itemID {
				rec, found, err = h.store.GetVaultRecord(canon, false)
			}
		}
		if err == nil && found {
			if svc, verr := h.EnsureVault(); verr == nil && svc != nil {
				if sec, derr := svc.DecryptRecord(rec); derr == nil {
					if key := extractAPIKeyFromVaultRecord(rec, sec); key != "" {
						return key
					}
				}
			}
		}
	}
	return strings.TrimSpace(rawKey)
}

// HasVaultAPIKey reports whether vaultRef points to an existing active Vault item.
func (h *Hub) HasVaultAPIKey(vaultRef string) bool {
	itemID := parseConfigVaultItemID(vaultRef)
	if itemID == "" || h == nil || h.store == nil {
		return false
	}
	if _, found, err := h.store.GetVaultRecord(itemID, false); err == nil && found {
		return true
	}
	if canon := h.ResolveCanonicalVaultID(itemID); canon != "" && canon != itemID {
		_, found, err := h.store.GetVaultRecord(canon, false)
		return err == nil && found
	}
	return false
}

// ValidateConfigVaultRef validates the format of vaultRef and confirms the
// referenced Vault item exists and is active.
func (h *Hub) ValidateConfigVaultRef(vaultRef string) error {
	ref := strings.TrimSpace(vaultRef)
	if ref == "" {
		return nil
	}
	if !config.IsValidConfigVaultRef(ref) {
		return fmt.Errorf("invalid apiKeyVaultRef %q (expected vault:<itemId>)", vaultRef)
	}
	if h == nil || h.store == nil {
		return errors.New("vault store unavailable")
	}
	itemID := parseConfigVaultItemID(ref)
	if _, found, err := h.store.GetVaultRecord(itemID, false); err != nil || !found {
		return fmt.Errorf("vault item %q not found", itemID)
	}
	return nil
}

// StoreConfigAPIKeyInVault creates or updates a managed encrypted Vault item for
// a config API key slot (e.g. background model, voice polish, voice ASR, embedding).
// On success it returns "vault:<itemId>", triggers Vault broadcast + Mesh sync,
// and callers clear plaintext APIKey from config/bots.json.
func (h *Hub) StoreConfigAPIKeyInVault(slotTitle, existingVaultRef, apiKey string) (string, bool, error) {
	cleanKey := strings.TrimSpace(apiKey)
	if cleanKey == "" {
		return "", false, errors.New("apiKey is empty")
	}
	if h == nil || h.store == nil {
		return "", false, errors.New("vault store unavailable")
	}
	svc, err := h.EnsureVault()
	if err != nil {
		return "", false, err
	}

	var targetID string
	if curID := parseConfigVaultItemID(existingVaultRef); curID != "" {
		if rec, found, gErr := h.store.GetVaultRecord(curID, false); gErr == nil && found {
			if rec.Kind == vault.KindSystemKey && rec.Subkind == vault.SubkindAPIEnv && rec.Title == slotTitle {
				targetID = rec.ID
			}
		}
	}
	if targetID == "" {
		if items, lErr := svc.ListItems(vault.KindSystemKey, slotTitle, ""); lErr == nil {
			for _, it := range items {
				if it.Subkind == vault.SubkindAPIEnv && it.Title == slotTitle {
					targetID = it.ID
					break
				}
			}
		}
	}

	autoApprove := true
	item, err := svc.UpsertItem(vault.UpsertInput{
		ID:          targetID,
		Kind:        vault.KindSystemKey,
		Subkind:     vault.SubkindAPIEnv,
		Title:       slotTitle,
		Tags:        []string{configVaultManagedTag},
		AutoApprove: &autoApprove,
		Env:         map[string]string{"API_KEY": cleanKey},
	})
	if err != nil {
		return "", false, err
	}
	h.BroadcastVaultUpdated()
	h.notifyLocalVaultSync()
	return ConfigAPIKeyVaultPrefix + item.ID, true, nil
}

func computeAPIKeySyncMeta(rawKey, vaultRef, envRef string, vaultPresent bool) (configured bool, synced bool, syncMode string) {
	cleanRef := strings.TrimSpace(vaultRef)
	cleanEnv := strings.TrimSpace(envRef)
	cleanRaw := strings.TrimSpace(rawKey)
	if cleanRef != "" && vaultPresent {
		return true, true, "vault_synced"
	}
	if cleanEnv != "" {
		return true, false, "env_ref"
	}
	if cleanRaw != "" {
		return true, false, "local_only"
	}
	if cleanRef != "" {
		// Vault reference is synced in config but item not yet replicated/unlocked locally.
		return true, true, "vault_synced"
	}
	return false, false, ""
}

// RefreshMemoryEngineAfterVaultSync reloads the memory engine embedding config
// after Vault items replicate across the Mesh so newly decrypted API keys take
// effect immediately without requiring a Hub restart.
func (h *Hub) RefreshMemoryEngineAfterVaultSync() {
	if h == nil || h.memory == nil {
		return
	}
	h.lanesMu.RLock()
	if h.cfg == nil || h.cfg.Memory == nil || h.cfg.Memory.Embedding == nil || strings.TrimSpace(h.cfg.Memory.Embedding.APIKeyVaultRef) == "" {
		h.lanesMu.RUnlock()
		return
	}
	memCfg := cloneMemoryConfig(h.cfg.Memory)
	dreamLbl := formatBackgroundEffectiveLabel(h.resolveBackgroundTargetLocked(nil))
	h.lanesMu.RUnlock()
	h.memory.UpdateConfig(h.buildMemoryEngineConfigResolved(memCfg, "", dreamLbl))
}
