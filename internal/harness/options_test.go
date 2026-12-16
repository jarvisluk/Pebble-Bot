package harness

import (
	"bot-hub/internal/config"
	"testing"
)

func TestResolveClaudeModelOptions(t *testing.T) {
	m, eff, fast := resolveClaudeModelOptions(config.BotConfig{
		Model:        "opus:xhigh",
		ModelOptions: map[string]string{"fastMode": "true"},
	})
	if m != "opus" || eff != "xhigh" || !fast {
		t.Fatalf("got (%q, %q, %v), want (opus, xhigh, true)", m, eff, fast)
	}
	// Explicit modelOptions.effort overrides suffix.
	m2, eff2, fast2 := resolveClaudeModelOptions(config.BotConfig{
		Model:        "sonnet-low",
		ModelOptions: map[string]string{"effort": "max", "fastMode": "false"},
	})
	if m2 != "sonnet" || eff2 != "max" || fast2 {
		t.Fatalf("got (%q, %q, %v), want (sonnet, max, false)", m2, eff2, fast2)
	}
	// Unknown effort is ignored cleanly.
	m3, eff3, _ := resolveClaudeModelOptions(config.BotConfig{
		Model:        "claude-sonnet-4-6",
		ModelOptions: map[string]string{"effort": "bogus"},
	})
	if m3 != "claude-sonnet-4-6" || eff3 != "" {
		t.Fatalf("got (%q, %q), want (claude-sonnet-4-6, empty)", m3, eff3)
	}
}

func TestResolveCodexModelOptions(t *testing.T) {
	m, eff, fast := resolveCodexModelOptions(config.BotConfig{
		Model:        "gpt-5.4",
		ModelOptions: map[string]string{"effort": "xhigh", "fastMode": "true"},
	})
	if m != "gpt-5.4" || eff != "xhigh" || !fast {
		t.Fatalf("got (%q, %q, %v), want (gpt-5.4, xhigh, true)", m, eff, fast)
	}
	m2, eff2, fast2 := resolveCodexModelOptions(config.BotConfig{
		Model: "gpt-5.3-codex:minimal",
	})
	if m2 != "gpt-5.3-codex" || eff2 != "minimal" || fast2 {
		t.Fatalf("got (%q, %q, %v), want (gpt-5.3-codex, minimal, false)", m2, eff2, fast2)
	}
}

func TestExtractACPOptionDescriptorsIntensityOrder(t *testing.T) {
	entries := []acpConfigOptionEntry{
		{ID: "model", Category: "model", Options: []struct {
			Value   string `json:"value"`
			Name    string `json:"name"`
			Options []struct {
				Value string `json:"value"`
				Name  string `json:"name"`
			} `json:"options"`
		}{{Value: "m1", Name: "M1"}}},
		{
			ID:       "thought_level",
			Name:     "Reasoning Effort",
			Category: "thought_level",
			Options: []struct {
				Value   string `json:"value"`
				Name    string `json:"name"`
				Options []struct {
					Value string `json:"value"`
					Name  string `json:"name"`
				} `json:"options"`
			}{
				{Value: "xhigh", Name: "Extra High"},
				{Value: "high", Name: "High"},
				{Value: "low", Name: "Low"},
				{Value: "max", Name: "Max"},
				{Value: "medium", Name: "Medium"},
			},
		},
	}
	descs, thoughtID := extractACPOptionDescriptors(entries)
	if thoughtID != "thought_level" {
		t.Fatalf("thoughtID=%q, want thought_level", thoughtID)
	}
	if len(descs) != 1 || descs[0].ID != "thought_level" {
		t.Fatalf("unexpected descriptors: %+v", descs)
	}
	want := []string{"low", "medium", "high", "xhigh", "max"}
	if len(descs[0].Options) != len(want) {
		t.Fatalf("got %d options, want %d", len(descs[0].Options), len(want))
	}
	for i, w := range want {
		if descs[0].Options[i].Value != w {
			t.Fatalf("option[%d]=%q, want %q (all=%+v)", i, descs[0].Options[i].Value, w, descs[0].Options)
		}
	}
}

func TestModelOptionDescriptorsOfBuiltins(t *testing.T) {
	cl := ModelOptionDescriptorsOf(NewClaudeHarness())
	if len(cl) != 2 || cl[0].ID != ModelOptionIDEffort || cl[1].ID != ModelOptionIDFastMode {
		t.Fatalf("unexpected claude descriptors: %+v", cl)
	}
	cx := ModelOptionDescriptorsOf(NewCodexHarness())
	if len(cx) != 2 || cx[0].ID != ModelOptionIDEffort || cx[1].ID != ModelOptionIDFastMode {
		t.Fatalf("unexpected codex descriptors: %+v", cx)
	}
	oc := ModelOptionDescriptorsOf(NewOpenCodeHarness(""))
	if len(oc) != 1 || oc[0].ID != ModelOptionIDEffort {
		t.Fatalf("unexpected opencode descriptors: %+v", oc)
	}
}

func TestSessionContextHarnessAutoRotate(t *testing.T) {
	var nilSC *config.SessionContextConfig
	if nilSC.IsAutoRotateForHarness("claude") {
		t.Fatal("nil SessionContextConfig should default autoRotate=false")
	}
	base := &config.SessionContextConfig{
		HarnessAutoRotate: map[string]bool{"claude": false, "codex": true},
	}
	if base.IsAutoRotateForHarness("claude") {
		t.Fatal("expected claude autoRotate=false")
	}
	if !base.IsAutoRotateForHarness("codex") || base.IsAutoRotateForHarness("pi") {
		t.Fatal("expected codex=true and unspecified pi=false")
	}
	merged := base.Merge(&config.SessionContextConfig{
		HarnessAutoRotate: map[string]bool{"pi": true},
	})
	if merged.IsAutoRotateForHarness("claude") || !merged.IsAutoRotateForHarness("pi") || !merged.IsAutoRotateForHarness("codex") {
		t.Fatalf("unexpected merged HarnessAutoRotate: %+v", merged.HarnessAutoRotate)
	}
	cleared := merged.Merge(&config.SessionContextConfig{ClearHarnessAutoRotate: true})
	if len(cleared.HarnessAutoRotate) != 0 || cleared.IsAutoRotateForHarness("codex") {
		t.Fatalf("expected ClearHarnessAutoRotate to reset map, got %+v", cleared.HarnessAutoRotate)
	}
}

func TestClaudeProviderFromEnvProcessFallback(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "")
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "")
	t.Setenv("ANTHROPIC_BASE_URL", "https://open.bigmodel.cn/api/anthropic")
	if got := claudeProviderFromEnv(); got != "open.bigmodel.cn" {
		t.Fatalf("claudeProviderFromEnv() = %q, want open.bigmodel.cn", got)
	}
	if got := claudeProviderFromEnv(map[string]string{"ANTHROPIC_BASE_URL": "https://api.anthropic.com"}); got != "anthropic" {
		t.Fatalf("explicit bot env should override process env, got %q", got)
	}
}
