package config

import (
	"maps"
	"sort"
	"strings"
)

const (
	UIModeFocus     = "focus"
	UIModeDeveloper = "developer"

	UIModeCatChat          = "chat"
	UIModeCatAISafety      = "aiSafety"
	UIModeCatUsageCost     = "usageCost"
	UIModeCatMemoryEngine  = "memoryEngine"
	UIModeCatDevicesNet    = "devicesNet"
	UIModeCatToolsRoutines = "toolsRoutines"
	UIModeCatDevDiag       = "devDiag"
)

// AllUIModeCategories lists the 7 risk-aligned fine-grained UI visibility categories.
var AllUIModeCategories = []string{
	UIModeCatChat,
	UIModeCatAISafety,
	UIModeCatUsageCost,
	UIModeCatMemoryEngine,
	UIModeCatDevicesNet,
	UIModeCatToolsRoutines,
	UIModeCatDevDiag,
}

func isValidUIMode(mode string) bool {
	return mode == UIModeFocus || mode == UIModeDeveloper
}

func isValidUIModeCategory(cat string) bool {
	for _, k := range AllUIModeCategories {
		if k == cat {
			return true
		}
	}
	return false
}

// UIModeNodeOverride holds optional per-node display density overrides.
type UIModeNodeOverride struct {
	Mode       string          `json:"mode,omitempty"`
	Categories map[string]bool `json:"categories,omitempty"`
	UpdatedAt  string          `json:"updatedAt,omitempty"`
}

// UIModeConfig stores global UI mode preset ("focus" | "developer"),
// fine-grained category toggles, and per-node overrides synced across the Mesh.
type UIModeConfig struct {
	Mode               string                        `json:"mode,omitempty"`
	Categories         map[string]bool               `json:"categories,omitempty"`
	NodeOverrides      map[string]UIModeNodeOverride `json:"nodeOverrides,omitempty"`
	ExplicitlyChosen   bool                          `json:"explicitlyChosen,omitempty"`
	LegacyAutoDetected bool                          `json:"legacyAutoDetected,omitempty"`
	UpdatedAt          string                        `json:"updatedAt,omitempty"`
	UpdatedBy          string                        `json:"updatedBy,omitempty"`
}

// CloneUIModeConfig returns a deep copy of u, or nil when u is nil.
func CloneUIModeConfig(u *UIModeConfig) *UIModeConfig {
	if u == nil {
		return nil
	}
	cp := *u
	if len(u.Categories) > 0 {
		cp.Categories = maps.Clone(u.Categories)
	}
	if len(u.NodeOverrides) > 0 {
		cp.NodeOverrides = make(map[string]UIModeNodeOverride, len(u.NodeOverrides))
		for k, ov := range u.NodeOverrides {
			ocp := ov
			if len(ov.Categories) > 0 {
				ocp.Categories = maps.Clone(ov.Categories)
			}
			cp.NodeOverrides[k] = ocp
		}
	}
	return &cp
}

// NormalizeUIModeConfig strips invalid mode/category keys and returns a clean copy.
func NormalizeUIModeConfig(u *UIModeConfig) *UIModeConfig {
	if u == nil {
		return nil
	}
	out := &UIModeConfig{
		ExplicitlyChosen:   u.ExplicitlyChosen,
		LegacyAutoDetected: u.LegacyAutoDetected,
		UpdatedAt:          strings.TrimSpace(u.UpdatedAt),
		UpdatedBy:          strings.TrimSpace(u.UpdatedBy),
	}
	m := strings.ToLower(strings.TrimSpace(u.Mode))
	if isValidUIMode(m) {
		out.Mode = m
	}
	if len(u.Categories) > 0 {
		cats := make(map[string]bool)
		for k, v := range u.Categories {
			if isValidUIModeCategory(k) {
				cats[k] = v
			}
		}
		if len(cats) > 0 {
			out.Categories = cats
		}
	}
	if len(u.NodeOverrides) > 0 {
		ovs := make(map[string]UIModeNodeOverride)
		for hostID, ov := range u.NodeOverrides {
			id := strings.TrimSpace(hostID)
			if id == "" {
				continue
			}
			var cleanOv UIModeNodeOverride
			om := strings.ToLower(strings.TrimSpace(ov.Mode))
			if isValidUIMode(om) {
				cleanOv.Mode = om
			}
			if len(ov.Categories) > 0 {
				cats := make(map[string]bool)
				for k, v := range ov.Categories {
					if isValidUIModeCategory(k) {
						cats[k] = v
					}
				}
				if len(cats) > 0 {
					cleanOv.Categories = cats
				}
			}
			cleanOv.UpdatedAt = strings.TrimSpace(ov.UpdatedAt)
			if cleanOv.Mode != "" || len(cleanOv.Categories) > 0 {
				ovs[id] = cleanOv
			}
		}
		if len(ovs) > 0 {
			out.NodeOverrides = ovs
		}
	}
	return out
}

// DetectLegacyAdvancedCategories inspects cfg (cluster union) and returns the
// exact fine-grained UI categories that have existing non-default customizations.
// Basic preferences (theme, language, primary bot, pairing, USER.md entries)
// intentionally do NOT trigger any category.
func DetectLegacyAdvancedCategories(cfg *HubConfig) []string {
	if cfg == nil {
		return nil
	}
	found := make(map[string]bool)

	// AI & Safety
	if pm := strings.ToLower(strings.TrimSpace(cfg.DefaultPermissionMode)); pm != "" && pm != PermissionModeAsk {
		found[UIModeCatAISafety] = true
	}
	if strings.TrimSpace(cfg.DesktopHarness) != "" || strings.TrimSpace(cfg.DesktopModel) != "" {
		found[UIModeCatAISafety] = true
	}
	if cfg.BackgroundModel != nil && strings.EqualFold(strings.TrimSpace(cfg.BackgroundModel.Provider), BackgroundModelProviderOpenAI) {
		found[UIModeCatAISafety] = true
	}

	// Memory Engine
	if cfg.Memory != nil {
		if cfg.Memory.Embedding != nil {
			prov := strings.ToLower(strings.TrimSpace(cfg.Memory.Embedding.Provider))
			model := strings.TrimSpace(cfg.Memory.Embedding.LocalModel)
			if prov == MemoryEmbedProviderCustom || (model != "" && model != DefaultMemoryEmbedLocalModel) {
				found[UIModeCatMemoryEngine] = true
			}
		}
		if cfg.Memory.DisableClaudeAutoMemory != nil && *cfg.Memory.DisableClaudeAutoMemory {
			found[UIModeCatMemoryEngine] = true
		}
		if cfg.Memory.Dream != nil {
			if cfg.Memory.Dream.Enabled != nil && !*cfg.Memory.Dream.Enabled {
				found[UIModeCatMemoryEngine] = true
			}
			if at := strings.TrimSpace(cfg.Memory.Dream.DailyAt); at != "" && at != DefaultMemoryDreamDailyAt {
				found[UIModeCatMemoryEngine] = true
			}
		}
	}

	// Developer & Diagnostics (Session Context + Git Projects)
	if cfg.SessionContext != nil {
		sc := cfg.SessionContext
		if sc.ContextWindowTokens != 0 && sc.ContextWindowTokens != DefaultSessionContextWindowTokens {
			found[UIModeCatDevDiag] = true
		}
		if sc.AutoCompactThresholdPct != 0 && sc.AutoCompactThresholdPct != DefaultSessionAutoCompactThreshold {
			found[UIModeCatDevDiag] = true
		}
		if sc.AutoRotate != nil && !*sc.AutoRotate {
			found[UIModeCatDevDiag] = true
		}
		if len(sc.HarnessAutoRotate) > 0 || len(sc.HarnessDefaultTTLSec) > 0 {
			found[UIModeCatDevDiag] = true
		}
	}
	if len(cfg.Projects) > 0 {
		found[UIModeCatDevDiag] = true
	}

	// Per-bot customizations
	for _, b := range cfg.Bots {
		if len(b.Schedules) > 0 {
			found[UIModeCatToolsRoutines] = true
		}
		if len(b.EnvRefs) > 0 || len(b.RequiresBins) > 0 || strings.TrimSpace(b.SetupCommand) != "" || len(b.Env) > 0 {
			found[UIModeCatToolsRoutines] = true
		}
		if strings.TrimSpace(b.DesktopTarget) != "" || strings.TrimSpace(b.ProjectTarget) != "" {
			found[UIModeCatDevicesNet] = true
		}
		if b.WorkspaceSandbox {
			found[UIModeCatAISafety] = true
		}
		if pm := strings.ToLower(strings.TrimSpace(b.PermissionMode)); pm != "" && pm != PermissionModeAsk {
			found[UIModeCatAISafety] = true
		}
		if b.SessionContext != nil {
			found[UIModeCatDevDiag] = true
		}
	}

	if len(found) == 0 {
		return nil
	}
	out := make([]string, 0, len(found))
	for k := range found {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ResolvedUIMode is the effective UI mode and per-category visibility map for a single node.
type ResolvedUIMode struct {
	Mode               string          `json:"mode"`
	Categories         map[string]bool `json:"categories"`
	IsOverridden       bool            `json:"isOverridden"`
	LegacyAutoDetected bool            `json:"legacyAutoDetected"`
}

// ResolveEffectiveUIMode resolves the active UI mode for hostID.
// Explicit node override > global config > per-category legacy auto-reveal > default "focus".
func ResolveEffectiveUIMode(cfg *HubConfig, hostID string) ResolvedUIMode {
	cats := make(map[string]bool, len(AllUIModeCategories))
	for _, k := range AllUIModeCategories {
		cats[k] = false
	}

	mode := UIModeFocus
	legacyDetected := false
	isOverridden := false

	var u *UIModeConfig
	if cfg != nil {
		u = cfg.UIMode
	}

	if u != nil && isValidUIMode(u.Mode) {
		mode = u.Mode
		legacyDetected = u.LegacyAutoDetected
		if mode == UIModeDeveloper {
			for _, k := range AllUIModeCategories {
				cats[k] = true
			}
		}
		for k, v := range u.Categories {
			if isValidUIModeCategory(k) {
				cats[k] = v
			}
		}
	} else if u == nil || !u.ExplicitlyChosen {
		// Auto-reveal only the specific categories that already have customizations
		// instead of dumping fresh/light users into full Developer mode.
		if detected := DetectLegacyAdvancedCategories(cfg); len(detected) > 0 {
			legacyDetected = true
			for _, k := range detected {
				cats[k] = true
			}
		}
	}

	if u != nil && hostID != "" {
		if ov, ok := u.NodeOverrides[strings.TrimSpace(hostID)]; ok {
			isOverridden = true
			if isValidUIMode(ov.Mode) {
				mode = ov.Mode
				baseVal := mode == UIModeDeveloper
				for _, k := range AllUIModeCategories {
					cats[k] = baseVal
				}
			}
			for k, v := range ov.Categories {
				if isValidUIModeCategory(k) {
					cats[k] = v
				}
			}
		}
	}

	return ResolvedUIMode{
		Mode:               mode,
		Categories:         cats,
		IsOverridden:       isOverridden,
		LegacyAutoDetected: legacyDetected,
	}
}
