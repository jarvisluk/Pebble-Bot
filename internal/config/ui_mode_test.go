package config

import (
	"slices"
	"testing"
)

func TestUIModeFreshDefaultsToFocus(t *testing.T) {
	cfg := &HubConfig{}
	res := ResolveEffectiveUIMode(cfg, "macbook-pro")
	if res.Mode != UIModeFocus {
		t.Fatalf("expected focus mode for fresh config, got %q", res.Mode)
	}
	if res.LegacyAutoDetected {
		t.Fatalf("expected LegacyAutoDetected=false for fresh config")
	}
	if res.ChatDetail != ChatDetailCompact || res.ChatCustom || res.ShowDeveloperSettings {
		t.Fatalf("expected compact non-custom chatDetail and ShowDeveloperSettings=false, got %+v", res)
	}
	if !res.ChatFlags[ChatFlagTools] || !res.ChatFlags[ChatFlagSubagents] || res.ChatFlags[ChatFlagUsageMetrics] || res.ChatFlags[ChatFlagContextCache] {
		t.Fatalf("unexpected default compact chatFlags: %+v", res.ChatFlags)
	}
	for _, k := range AllUIModeCategories {
		if res.Categories[k] {
			t.Fatalf("expected category %q to be false in focus mode", k)
		}
	}
}

func TestUIModeTwoAxisChatDetailPresetsAndCustom(t *testing.T) {
	cfg := &HubConfig{
		UIMode: &UIModeConfig{
			Mode:             UIModeFocus,
			ChatDetail:       ChatDetailStandard,
			ExplicitlyChosen: true,
		},
	}
	res := ResolveEffectiveUIMode(cfg, "mbp")
	if res.ShowDeveloperSettings {
		t.Fatalf("expected ShowDeveloperSettings=false while ChatDetail=standard")
	}
	if res.ChatDetail != ChatDetailStandard || res.ChatCustom {
		t.Fatalf("expected standard non-custom chat detail, got %+v", res)
	}
	if !res.ChatFlags[ChatFlagUsageMetrics] || !res.ChatFlags[ChatFlagContextCache] || res.ChatFlags[ChatFlagDevChips] {
		t.Fatalf("unexpected standard chatFlags: %+v", res.ChatFlags)
	}
	if !res.Categories[UIModeCatUsageCost] || res.Categories[UIModeCatChat] {
		t.Fatalf("expected usageCost mirrored true and chat false, got %+v", res.Categories)
	}

	// Custom flag override marks ChatCustom=true
	cfg.UIMode.ChatFlags = map[string]bool{ChatFlagUsageMetrics: false}
	custom := ResolveEffectiveUIMode(cfg, "mbp")
	if !custom.ChatCustom || custom.ChatFlags[ChatFlagUsageMetrics] || !custom.ChatFlags[ChatFlagContextCache] {
		t.Fatalf("expected ChatCustom=true with usageMetrics=false, got %+v", custom)
	}

	// Minimal preset hides everything in chat
	cfg.UIMode.ChatDetail = ChatDetailMinimal
	cfg.UIMode.ChatFlags = nil
	minRes := ResolveEffectiveUIMode(cfg, "mbp")
	for _, k := range AllChatDetailFlags {
		if minRes.ChatFlags[k] {
			t.Fatalf("expected flag %q false in minimal preset", k)
		}
	}
}

func TestUIModeLegacyPerCategoryAutoReveal(t *testing.T) {
	autoRotateOff := false
	cfg := &HubConfig{
		SessionContext: &SessionContextConfig{AutoRotate: &autoRotateOff},
		Bots: []BotConfig{
			{ID: "b1", Name: "Worker", Workspace: "/tmp/w", Schedules: []ScheduleConfig{{Name: "daily", DailyAt: "09:00", Prompt: "hi"}}},
		},
	}
	detected := DetectLegacyAdvancedCategories(cfg)
	want := []string{UIModeCatDevDiag, UIModeCatToolsRoutines}
	if !slices.Equal(detected, want) {
		t.Fatalf("detected = %v, want %v", detected, want)
	}
	res := ResolveEffectiveUIMode(cfg, "predator")
	if !res.LegacyAutoDetected {
		t.Fatalf("expected LegacyAutoDetected=true")
	}
	if !res.Categories[UIModeCatDevDiag] || !res.Categories[UIModeCatToolsRoutines] {
		t.Fatalf("expected devDiag and toolsRoutines auto-revealed, got %v", res.Categories)
	}
	if res.Categories[UIModeCatMemoryEngine] || res.Categories[UIModeCatDevicesNet] {
		t.Fatalf("did not expect unrelated categories revealed, got %v", res.Categories)
	}
}

func TestUIModeExplicitChoiceAndPerNodeOverride(t *testing.T) {
	cfg := &HubConfig{
		UIMode: &UIModeConfig{
			Mode:             UIModeDeveloper,
			ExplicitlyChosen: true,
			Categories: map[string]bool{
				UIModeCatMemoryEngine: false,
			},
			NodeOverrides: map[string]UIModeNodeOverride{
				"iphone": {
					Mode: UIModeFocus,
					Categories: map[string]bool{
						UIModeCatUsageCost: true,
					},
				},
			},
		},
	}

	mac := ResolveEffectiveUIMode(cfg, "macbook-pro")
	if mac.Mode != UIModeDeveloper || mac.IsOverridden {
		t.Fatalf("unexpected mac mode: %+v", mac)
	}
	if mac.Categories[UIModeCatMemoryEngine] {
		t.Fatalf("expected memoryEngine overridden to false globally")
	}
	if !mac.Categories[UIModeCatDevDiag] {
		t.Fatalf("expected devDiag true in developer mode")
	}

	iphone := ResolveEffectiveUIMode(cfg, "iphone")
	if iphone.Mode != UIModeFocus || !iphone.IsOverridden {
		t.Fatalf("unexpected iphone mode: %+v", iphone)
	}
	if !iphone.Categories[UIModeCatUsageCost] {
		t.Fatalf("expected usageCost true on iphone override")
	}
	if iphone.Categories[UIModeCatDevDiag] {
		t.Fatalf("expected devDiag false on iphone focus override")
	}
}

func TestNormalizeUIModeConfigDropsInvalidKeys(t *testing.T) {
	raw := &UIModeConfig{
		Mode: "invalid",
		Categories: map[string]bool{
			UIModeCatChat: true,
			"bogus":       true,
		},
		NodeOverrides: map[string]UIModeNodeOverride{
			" ":      {Mode: UIModeDeveloper},
			"iphone": {Mode: "BAD", Categories: map[string]bool{UIModeCatAISafety: true, "nope": true}},
		},
	}
	norm := NormalizeUIModeConfig(raw)
	if norm.Mode != "" {
		t.Fatalf("expected invalid mode stripped, got %q", norm.Mode)
	}
	if len(norm.Categories) != 1 || !norm.Categories[UIModeCatChat] {
		t.Fatalf("unexpected categories: %+v", norm.Categories)
	}
	if len(norm.NodeOverrides) != 1 || !norm.NodeOverrides["iphone"].Categories[UIModeCatAISafety] {
		t.Fatalf("unexpected overrides: %+v", norm.NodeOverrides)
	}
}

func TestUIModePlanAGlobalUpdatedAtAndChatDetailDecoupling(t *testing.T) {
	cfg := &HubConfig{
		UIMode: &UIModeConfig{
			ChatDetail:       ChatDetailMinimal,
			ExplicitlyChosen: true,
			UpdatedAt:        "2027-01-01T02:00:00Z",
		},
	}
	res := ResolveEffectiveUIMode(cfg, "macbook-pro")
	if res.ChatDetail != ChatDetailMinimal {
		t.Fatalf("expected minimal chatDetail, got %q", res.ChatDetail)
	}
	if res.GlobalUpdatedAt != "2027-01-01T02:00:00Z" {
		t.Fatalf("expected GlobalUpdatedAt propagated, got %q", res.GlobalUpdatedAt)
	}
	if res.LegacyAutoDetected {
		t.Fatalf("expected LegacyAutoDetected=false when ExplicitlyChosen=true")
	}
	if res.Mode != UIModeFocus {
		t.Fatalf("expected default focus mode preserved when omitted, got %q", res.Mode)
	}

	// Invalid chatDetail falls back safely to compact preset without crashing.
	bad := NormalizeUIModeConfig(&UIModeConfig{
		ChatDetail: "nonexistent",
		ChatFlags:  map[string]bool{ChatFlagThinking: true, "invalid_flag": true},
	})
	if bad.ChatDetail != "" {
		t.Fatalf("expected invalid chatDetail stripped, got %q", bad.ChatDetail)
	}
	if len(bad.ChatFlags) != 1 || !bad.ChatFlags[ChatFlagThinking] {
		t.Fatalf("expected only valid chatFlags preserved, got %+v", bad.ChatFlags)
	}
	fallbackRes := ResolveEffectiveUIMode(&HubConfig{UIMode: bad}, "macbook-pro")
	if fallbackRes.ChatDetail != ChatDetailCompact || !fallbackRes.ChatCustom || !fallbackRes.ChatFlags[ChatFlagThinking] {
		t.Fatalf("unexpected fallback resolution: %+v", fallbackRes)
	}
}
