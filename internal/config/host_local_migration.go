package config

import (
	"cmp"
	"strings"
)

// MigrateHostLocalServices idempotently extracts host-local service parameters
// that were previously mixed inside global VoiceASR or Memory.Embedding configs
// (idleTimeoutSec, mirrorUrl, and loopback localhost/127.0.0.1 endpoints) into
// the strictly host-local NodeConfig.LocalASR and NodeConfig.LocalEmbed structs.
//
// It never loses existing configuration and never overwrites explicit host-local
// values that have already been configured on NodeConfig.
func MigrateHostLocalServices(cfg *HubConfig, localHostID string) (bool, error) {
	if cfg == nil {
		return false, nil
	}
	hostID := cmp.Or(strings.TrimSpace(localHostID), func() string {
		if cfg.Node != nil {
			return strings.TrimSpace(cfg.Node.ID)
		}
		return ""
	}())
	changed := migrateHostLocalServicesInMemory(cfg, hostID)
	if !changed && cfg.HostLocalServicesMigrated {
		return false, nil
	}
	cfg.HostLocalServicesMigrated = true
	if cfgPath := strings.TrimSpace(cfg.ConfigPath); cfgPath != "" && !strings.HasSuffix(cfgPath, "bots.example.json") {
		if changed {
			if err := UpdateRaw(cfg, func(raw *HubConfig) error {
				migrateHostLocalServicesInMemory(raw, hostID)
				raw.HostLocalServicesMigrated = true
				return nil
			}); err != nil {
				return true, err
			}
		}
	}
	return changed, nil
}

func migrateHostLocalServicesInMemory(cfg *HubConfig, hostID string) bool {
	if cfg == nil {
		return false
	}
	changed := false

	// 1. VoiceASR: extract host-local idleTimeoutSec, mirrorUrl, and loopback BaseURL.
	if v := cfg.VoiceASR; v != nil {
		hasLoopback := IsLoopbackURL(strings.TrimSpace(v.BaseURL))
		hasHostLocalFields := v.IdleTimeoutSec > 0 || strings.TrimSpace(v.MirrorURL) != "" || hasLoopback
		if hasHostLocalFields {
			if cfg.Node == nil {
				cfg.Node = &NodeConfig{}
			}
			if cfg.Node.LocalASR == nil {
				cfg.Node.LocalASR = &HostLocalASRConfig{}
			}
			la := cfg.Node.LocalASR
			if v.IdleTimeoutSec > 0 {
				if la.IdleTimeoutSec == 0 {
					la.IdleTimeoutSec = v.IdleTimeoutSec
				}
				v.IdleTimeoutSec = 0
				changed = true
			}
			if m := strings.TrimSpace(v.MirrorURL); m != "" {
				if strings.TrimSpace(la.MirrorURL) == "" {
					la.MirrorURL = m
				}
				v.MirrorURL = ""
				changed = true
			}
			if hasLoopback {
				if strings.TrimSpace(la.BaseURL) == "" {
					la.Enabled = true
					la.BaseURL = strings.TrimSpace(v.BaseURL)
					if strings.TrimSpace(la.Model) == "" {
						la.Model = strings.TrimSpace(v.Model)
					}
					if strings.TrimSpace(la.APIKey) == "" && strings.TrimSpace(la.APIKeyVaultRef) == "" {
						la.APIKey = strings.TrimSpace(v.APIKey)
						la.APIKeyVaultRef = strings.TrimSpace(v.APIKeyVaultRef)
					}
				}
				// Global VoiceASR keeps cluster-wide routing preference without leaking loopback URL.
				owner := cmp.Or(strings.TrimSpace(v.OwnerHostID), hostID)
				if strings.TrimSpace(v.PreferredHost) == "" && owner != "" {
					v.PreferredHost = owner
				}
				v.Provider = VoiceASRProviderLocal
				v.BaseURL = ""
				v.APIKey = ""
				v.APIKeyVaultRef = ""
				v.OwnerHostID = ""
				changed = true
			}
		} else if v.EffectiveProvider() == VoiceASRProviderCustom && strings.TrimSpace(v.BaseURL) == "" && strings.TrimSpace(v.OwnerHostID) != "" {
			// Legacy non-owner host synced from an old owner peer: preserve routing target
			// in PreferredHost so Mesh routing finds the owner's host-local ASR cleanly.
			if strings.TrimSpace(v.PreferredHost) == "" {
				v.PreferredHost = strings.TrimSpace(v.OwnerHostID)
				changed = true
			}
		}
	}

	// 2. Memory.Embedding: extract host-local idleTimeoutSec, mirrorUrl, and loopback BaseURL.
	if cfg.Memory != nil && cfg.Memory.Embedding != nil {
		e := cfg.Memory.Embedding
		hasLoopback := IsLoopbackURL(strings.TrimSpace(e.BaseURL))
		hasHostLocalFields := e.IdleTimeoutSec > 0 || strings.TrimSpace(e.MirrorURL) != "" || hasLoopback
		if hasHostLocalFields {
			if cfg.Node == nil {
				cfg.Node = &NodeConfig{}
			}
			if cfg.Node.LocalEmbed == nil {
				cfg.Node.LocalEmbed = &HostLocalEmbedConfig{}
			}
			le := cfg.Node.LocalEmbed
			if e.IdleTimeoutSec > 0 {
				if le.IdleTimeoutSec == 0 {
					le.IdleTimeoutSec = e.IdleTimeoutSec
				}
				e.IdleTimeoutSec = 0
				changed = true
			}
			if m := strings.TrimSpace(e.MirrorURL); m != "" {
				if strings.TrimSpace(le.MirrorURL) == "" {
					le.MirrorURL = m
				}
				e.MirrorURL = ""
				changed = true
			}
			if hasLoopback {
				if strings.TrimSpace(le.BaseURL) == "" {
					le.Enabled = e.Enabled
					le.BaseURL = strings.TrimSpace(e.BaseURL)
					if strings.TrimSpace(le.Model) == "" {
						le.Model = strings.TrimSpace(e.Model)
					}
					if strings.TrimSpace(le.APIKey) == "" && strings.TrimSpace(le.APIKeyVaultRef) == "" {
						le.APIKey = strings.TrimSpace(e.APIKey)
						le.APIKeyVaultRef = strings.TrimSpace(e.APIKeyVaultRef)
					}
				}
				owner := cmp.Or(strings.TrimSpace(e.OwnerHostID), hostID)
				if strings.TrimSpace(e.PreferredHost) == "" && owner != "" {
					e.PreferredHost = owner
				}
				e.OwnerHostID = owner
				e.BaseURL = ""
				e.APIKey = ""
				e.APIKeyVaultRef = ""
				changed = true
			}
		}
	}

	return changed
}
