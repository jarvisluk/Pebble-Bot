package hub

import (
	"bot-hub/internal/config"
	"strings"
)

type RedactedVoicePrefsConfig struct {
	Language         string   `json:"language"`
	PolishEnabled    bool     `json:"polishEnabled"`
	CustomVocabulary []string `json:"customVocabulary"`
	UpdatedAt        string   `json:"updatedAt,omitempty"`
}

type VoicePrefsConfigPatch struct {
	Language         *string   `json:"language,omitempty"`
	PolishEnabled    *bool     `json:"polishEnabled,omitempty"`
	CustomVocabulary *[]string `json:"customVocabulary,omitempty"`
}

func mergeVoicePrefs(cur *config.VoicePrefsConfig, patch VoicePrefsConfigPatch) *config.VoicePrefsConfig {
	next := config.CloneVoicePrefsConfig(cur)
	if next == nil {
		next = &config.VoicePrefsConfig{}
	}
	if patch.Language != nil {
		next.Language = strings.ToLower(strings.TrimSpace(*patch.Language))
	}
	if patch.PolishEnabled != nil {
		b := *patch.PolishEnabled
		next.PolishEnabled = &b
	}
	if patch.CustomVocabulary != nil {
		next.CustomVocabulary = config.NormalizeVoiceVocabulary(*patch.CustomVocabulary)
	}
	return next
}

func (h *Hub) VoicePrefsConfig() RedactedVoicePrefsConfig {
	h.lanesMu.RLock()
	vp := config.CloneVoicePrefsConfig(h.cfg.VoicePrefs)
	h.lanesMu.RUnlock()
	vocab := []string{}
	if vp != nil && len(vp.CustomVocabulary) > 0 {
		vocab = append([]string(nil), vp.CustomVocabulary...)
	}
	updatedAt := ""
	if vp != nil {
		updatedAt = strings.TrimSpace(vp.UpdatedAt)
	}
	return RedactedVoicePrefsConfig{
		Language:         vp.EffectiveLanguage(),
		PolishEnabled:    vp.EffectivePolishEnabled(),
		CustomVocabulary: vocab,
		UpdatedAt:        updatedAt,
	}
}

func (h *Hub) ValidateVoicePrefsPatch(patch VoicePrefsConfigPatch) error {
	h.lanesMu.RLock()
	merged := mergeVoicePrefs(h.cfg.VoicePrefs, patch)
	h.lanesMu.RUnlock()
	return config.ValidateVoicePrefsConfig(merged)
}

func (h *Hub) SetVoicePrefsConfig(patch VoicePrefsConfigPatch) error {
	h.lanesMu.Lock()
	prev := config.CloneVoicePrefsConfig(h.cfg.VoicePrefs)
	next := mergeVoicePrefs(prev, patch)
	if err := config.ValidateVoicePrefsConfig(next); err != nil {
		h.lanesMu.Unlock()
		return err
	}
	next.Language = next.EffectiveLanguage()
	next.CustomVocabulary = config.NormalizeVoiceVocabulary(next.CustomVocabulary)
	prevAt := ""
	if prev != nil {
		prevAt = strings.TrimSpace(prev.UpdatedAt)
	}
	next.UpdatedAt = nextMonotonicEmbedTimestamp(prevAt)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.VoicePrefs = next
	nextSnap := config.CloneVoicePrefsConfig(next)
	h.lanesMu.Unlock()

	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "", func(raw *config.HubConfig) error {
			raw.VoicePrefs = config.CloneVoicePrefsConfig(nextSnap)
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}

// mergeGlobalVoicePrefsIntoRequest folds global synced voice preferences
// (language + custom hotwords) into an incoming ASR or polish request.
func (h *Hub) mergeGlobalVoicePrefs(reqLang string, reqHotwords []string) (string, []string) {
	vp := h.VoicePrefsConfig()
	lang := strings.TrimSpace(reqLang)
	if lang == "" || strings.EqualFold(lang, "auto") {
		if vp.Language != "" && vp.Language != "auto" {
			lang = vp.Language
		}
	}
	combined := make([]string, 0, len(reqHotwords)+len(vp.CustomVocabulary))
	combined = append(combined, reqHotwords...)
	combined = append(combined, vp.CustomVocabulary...)
	return lang, sanitizeVoicePolishHotwords(combined)
}
