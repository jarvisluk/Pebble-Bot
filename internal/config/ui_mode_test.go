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
	for _, k := range AllUIModeCategories {
		if res.Categories[k] {
			t.Fatalf("expected category %q to be false in focus mode", k)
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
