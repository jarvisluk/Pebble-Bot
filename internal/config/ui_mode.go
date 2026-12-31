package config

import (
	"maps"
	"sort"
	"strings"
)

const (
	UIModeFocus     = "focus"
	UIModeDeveloper = "developer"

	ChatDetailMinimal  = "minimal"
	ChatDetailCompact  = "compact"
	ChatDetailStandard = "standard"
	ChatDetailDetailed = "detailed"

	ChatFlagTools        = "tools"
	ChatFlagThinking     = "thinking"
	ChatFlagSubagents    = "subagents"
	ChatFlagUsageMetrics = "usageMetrics"
	ChatFlagContextCache = "contextCache"
	ChatFlagDevChips     = "devChips"

	UIModeCatChat          = "chat"
	UIModeCatAISafety      = "aiSafety"
	UIModeCatUsageCost     = "usageCost"
	UIModeCatMemoryEngine  = "memoryEngine"
	UIModeCatDevicesNet    = "devicesNet"
	UIModeCatToolsRoutines = "toolsRoutines"
	UIModeCatDevDiag       = "devDiag"
)

// AllChatDetailLevels lists the 4 ordered conversation timeline detail stops.
var AllChatDetailLevels = []string{
	ChatDetailMinimal,
	ChatDetailCompact,
	ChatDetailStandard,
	ChatDetailDetailed,
}

// AllChatDetailFlags lists the 6 orthogonal conversation timeline visibility flags.
var AllChatDetailFlags = []string{
	ChatFlagTools,
	ChatFlagThinking,
	ChatFlagSubagents,
	ChatFlagUsageMetrics,
	ChatFlagContextCache,
	ChatFlagDevChips,
}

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

func isValidChatDetail(level string) bool {
	for _, l := range AllChatDetailLevels {
		if l == level {
			return true
		}
	}
	return false
}

func isValidChatDetailFlag(flag string) bool {
	for _, f := range AllChatDetailFlags {
		if f == flag {
			return true
		}
	}
	return false
}

// ChatDetailPresetFlags returns the default flag map for a given ChatDetail preset.
func ChatDetailPresetFlags(level string) map[string]bool {
	switch level {
	case ChatDetailMinimal:
		return map[string]bool{
			ChatFlagTools:        false,
			ChatFlagThinking:     false,
			ChatFlagSubagents:    false,
			ChatFlagUsageMetrics: false,
			ChatFlagContextCache: false,
			ChatFlagDevChips:     false,
		}
	case ChatDetailStandard:
		return map[string]bool{
			ChatFlagTools:        true,
			ChatFlagThinking:     true,
			ChatFlagSubagents:    true,
			ChatFlagUsageMetrics: true,
			ChatFlagContextCache: true,
			ChatFlagDevChips:     false,
		}
	case ChatDetailDetailed:
		return map[string]bool{
			ChatFlagTools:        true,
			ChatFlagThinking:     true,
			ChatFlagSubagents:    true,
			ChatFlagUsageMetrics: true,
			ChatFlagContextCache: true,
			ChatFlagDevChips:     true,
		}
	default: // ChatDetailCompact
		return map[string]bool{
			ChatFlagTools:        true,
			ChatFlagThinking:     false,
			ChatFlagSubagents:    true,
			ChatFlagUsageMetrics: false,
			ChatFlagContextCache: false,
			ChatFlagDevChips:     false,
		}
	}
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
	ChatDetail string          `json:"chatDetail,omitempty"`
	ChatFlags  map[string]bool `json:"chatFlags,omitempty"`
	Categories map[string]bool `json:"categories,omitempty"`
	UpdatedAt  string          `json:"updatedAt,omitempty"`
}

// UIModeConfig stores orthogonal UI density controls synced across the Mesh:
// 1. Chat / Timeline detail preset ("minimal" | "compact" | "standard" | "detailed") + fine-grained chatFlags.
// 2. Settings exposure mode ("focus" | "developer") + legacy categories and per-node overrides.
type UIModeConfig struct {
	Mode               string                        `json:"mode,omitempty"`
	ChatDetail         string                        `json:"chatDetail,omitempty"`
	ChatFlags          map[string]bool               `json:"chatFlags,omitempty"`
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
	if len(u.ChatFlags) > 0 {
		cp.ChatFlags = maps.Clone(u.ChatFlags)
	}
	if len(u.Categories) > 0 {
		cp.Categories = maps.Clone(u.Categories)
	}
	if len(u.NodeOverrides) > 0 {
		cp.NodeOverrides = make(map[string]UIModeNodeOverride, len(u.NodeOverrides))
		for k, ov := range u.NodeOverrides {
			ocp := ov
			if len(ov.ChatFlags) > 0 {
				ocp.ChatFlags = maps.Clone(ov.ChatFlags)
			}
			if len(ov.Categories) > 0 {
				ocp.Categories = maps.Clone(ov.Categories)
			}
			cp.NodeOverrides[k] = ocp
		}
	}
	return &cp
}

// NormalizeUIModeConfig strips invalid mode/chatDetail/flag/category keys and returns a clean copy.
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
	cd := strings.ToLower(strings.TrimSpace(u.ChatDetail))
	if isValidChatDetail(cd) {
		out.ChatDetail = cd
	}
	if len(u.ChatFlags) > 0 {
		flags := make(map[string]bool)
		for k, v := range u.ChatFlags {
			if isValidChatDetailFlag(k) {
				flags[k] = v
			}
		}
		if len(flags) > 0 {
			out.ChatFlags = flags
		}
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
			ocd := strings.ToLower(strings.TrimSpace(ov.ChatDetail))
			if isValidChatDetail(ocd) {
				cleanOv.ChatDetail = ocd
			}
			if len(ov.ChatFlags) > 0 {
				flags := make(map[string]bool)
				for k, v := range ov.ChatFlags {
					if isValidChatDetailFlag(k) {
						flags[k] = v
					}
				}
				if len(flags) > 0 {
					cleanOv.ChatFlags = flags
				}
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
			if cleanOv.Mode != "" || cleanOv.ChatDetail != "" || len(cleanOv.ChatFlags) > 0 || len(cleanOv.Categories) > 0 {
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

// ResolvedUIMode is the effective UI density state for a single node:
// - Chat / Timeline Detail: ChatDetail preset + resolved ChatFlags + ChatCustom indicator.
// - Legacy Settings Exposure: ShowDeveloperSettings + backward-compatible Mode and Categories.
// - GlobalUpdatedAt carries the server-issued sync timestamp for per-device convergence.
type ResolvedUIMode struct {
	Mode                  string          `json:"mode"`
	ShowDeveloperSettings bool            `json:"showDeveloperSettings"`
	ChatDetail            string          `json:"chatDetail"`
	ChatFlags             map[string]bool `json:"chatFlags"`
	ChatCustom            bool            `json:"chatCustom"`
	Categories            map[string]bool `json:"categories"`
	IsOverridden          bool            `json:"isOverridden"`
	LegacyAutoDetected    bool            `json:"legacyAutoDetected"`
	GlobalUpdatedAt       string          `json:"globalUpdatedAt,omitempty"`
}

func chatFlagsDifferFromPreset(level string, flags map[string]bool) bool {
	preset := ChatDetailPresetFlags(level)
	for _, k := range AllChatDetailFlags {
		if flags[k] != preset[k] {
			return true
		}
	}
	return false
}

// ResolveEffectiveUIMode resolves the active two-axis UI density state for hostID.
// Explicit node override > global config > per-category legacy auto-reveal > default ("focus" / "compact").
func ResolveEffectiveUIMode(cfg *HubConfig, hostID string) ResolvedUIMode {
	cats := make(map[string]bool, len(AllUIModeCategories))
	for _, k := range AllUIModeCategories {
		cats[k] = false
	}

	mode := UIModeFocus
	chatDetail := ChatDetailCompact
	chatFlags := ChatDetailPresetFlags(chatDetail)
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
			chatDetail = ChatDetailDetailed
			chatFlags = ChatDetailPresetFlags(chatDetail)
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

	// Apply explicit global chatDetail & chatFlags (or bridge legacy usageCost/chat overrides).
	if u != nil {
		if isValidChatDetail(u.ChatDetail) {
			chatDetail = u.ChatDetail
			chatFlags = ChatDetailPresetFlags(chatDetail)
		} else if len(u.ChatFlags) == 0 {
			if v, ok := u.Categories[UIModeCatUsageCost]; ok {
				chatFlags[ChatFlagUsageMetrics] = v
				chatFlags[ChatFlagContextCache] = v
			}
			if v, ok := u.Categories[UIModeCatChat]; ok {
				chatFlags[ChatFlagDevChips] = v
			}
		}
		for k, v := range u.ChatFlags {
			if isValidChatDetailFlag(k) {
				chatFlags[k] = v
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
				if !isValidChatDetail(ov.ChatDetail) {
					if mode == UIModeDeveloper {
						chatDetail = ChatDetailDetailed
					} else {
						chatDetail = ChatDetailCompact
					}
					chatFlags = ChatDetailPresetFlags(chatDetail)
				}
			}
			for k, v := range ov.Categories {
				if isValidUIModeCategory(k) {
					cats[k] = v
				}
			}
			if isValidChatDetail(ov.ChatDetail) {
				chatDetail = ov.ChatDetail
				chatFlags = ChatDetailPresetFlags(chatDetail)
			} else if len(ov.ChatFlags) == 0 {
				if v, ok := ov.Categories[UIModeCatUsageCost]; ok {
					chatFlags[ChatFlagUsageMetrics] = v
					chatFlags[ChatFlagContextCache] = v
				}
				if v, ok := ov.Categories[UIModeCatChat]; ok {
					chatFlags[ChatFlagDevChips] = v
				}
			}
			for k, v := range ov.ChatFlags {
				if isValidChatDetailFlag(k) {
					chatFlags[k] = v
				}
			}
		}
	}

	// Keep legacy usageCost / chat category mirrors in sync with resolved ChatFlags.
	cats[UIModeCatUsageCost] = chatFlags[ChatFlagUsageMetrics] || chatFlags[ChatFlagContextCache]
	cats[UIModeCatChat] = chatFlags[ChatFlagDevChips]
	showDevSettings := mode == UIModeDeveloper || cats[UIModeCatDevDiag]
	globalUpdatedAt := ""
	if u != nil {
		globalUpdatedAt = strings.TrimSpace(u.UpdatedAt)
	}

	return ResolvedUIMode{
		Mode:                  mode,
		ShowDeveloperSettings: showDevSettings,
		ChatDetail:            chatDetail,
		ChatFlags:             chatFlags,
		ChatCustom:            chatFlagsDifferFromPreset(chatDetail, chatFlags),
		Categories:            cats,
		IsOverridden:          isOverridden,
		LegacyAutoDetected:    legacyDetected,
		GlobalUpdatedAt:       globalUpdatedAt,
	}
}
