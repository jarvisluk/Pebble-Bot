package cachewindow

import "testing"

func TestNormalizeTargetAndProfileKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, harness, runtimeProvider, runtimeModel, configuredModel string
		wantTarget                                                    Target
		wantKey                                                       string
	}{
		{name: "pi openrouter via configured model", harness: "pi", configuredModel: "openrouter/anthropic/claude-sonnet-4-5", wantTarget: Target{Harness: "pi", Provider: "openrouter", Model: "anthropic/claude-sonnet-4-5"}, wantKey: "pi::openrouter::anthropic/claude-sonnet-4-5"},
		{name: "pi openrouter via runtime provider override matches configured", harness: "pi", runtimeProvider: "OpenRouter", runtimeModel: "anthropic/claude-sonnet-4-5", configuredModel: "openrouter/anthropic/claude-sonnet-4-5", wantTarget: Target{Harness: "pi", Provider: "openrouter", Model: "anthropic/claude-sonnet-4-5"}, wantKey: "pi::openrouter::anthropic/claude-sonnet-4-5"}, {name: "pi direct anthropic via configured model", harness: "pi", configuredModel: "anthropic/claude-sonnet-4-5", wantTarget: Target{Harness: "pi", Provider: "anthropic", Model: "claude-sonnet-4-5"}, wantKey: "pi::anthropic::claude-sonnet-4-5"},
		{name: "pi same model different provider produces distinct keys", harness: "pi", runtimeProvider: "vertex", runtimeModel: "claude-sonnet-4-5", configuredModel: "anthropic/claude-sonnet-4-5", wantTarget: Target{Harness: "pi", Provider: "vertex", Model: "claude-sonnet-4-5"}, wantKey: "pi::vertex::claude-sonnet-4-5"}, {name: "pi runtime provider strips redundant prefix on model", harness: "pi", runtimeProvider: "openrouter", configuredModel: "openrouter/anthropic/claude-sonnet-4-5", wantTarget: Target{Harness: "pi", Provider: "openrouter", Model: "anthropic/claude-sonnet-4-5"}, wantKey: "pi::openrouter::anthropic/claude-sonnet-4-5"},
		{name: "pi runtime bare alias preserves configured provider", harness: "pi", runtimeModel: "claude-sonnet-4-5-20250929", configuredModel: "openrouter/anthropic/claude-sonnet-4-5", wantTarget: Target{Harness: "pi", Provider: "openrouter", Model: "claude-sonnet-4-5-20250929"}, wantKey: "pi::openrouter::claude-sonnet-4-5-20250929"}, {name: "opencode provider slash model", harness: "opencode", configuredModel: "anthropic/claude-opus-4-6", wantTarget: Target{Harness: "opencode", Provider: "anthropic", Model: "claude-opus-4-6"}, wantKey: "opencode::anthropic::claude-opus-4-6"},
		{name: "opencode bare model falls back to default provider", harness: "opencode", configuredModel: "custom-local-model", wantTarget: Target{Harness: "opencode", Provider: "default", Model: "custom-local-model"}, wantKey: "opencode::default::custom-local-model"}, {name: "claude default provider inference", harness: "Claude", configuredModel: " Claude-Sonnet-4-5 ", wantTarget: Target{Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5"}, wantKey: "claude::anthropic::claude-sonnet-4-5"},
		{name: "codex default provider inference", harness: "codex", configuredModel: "gpt-5.3-codex", wantTarget: Target{Harness: "codex", Provider: "openai", Model: "gpt-5.3-codex"}, wantKey: "codex::openai::gpt-5.3-codex"}, {name: "dsh default provider inference", harness: "dsh", configuredModel: "deepseek-reasoner", wantTarget: Target{Harness: "dsh", Provider: "deepseek", Model: "deepseek-reasoner"}, wantKey: "dsh::deepseek::deepseek-reasoner"}, {name: "grok default provider inference", harness: "grok", configuredModel: "grok-4", wantTarget: Target{Harness: "grok", Provider: "xai", Model: "grok-4"}, wantKey: "grok::xai::grok-4"},
		{name: "agy gemini defaults to google", harness: "agy", configuredModel: "gemini-2.5-pro", wantTarget: Target{Harness: "agy", Provider: "google", Model: "gemini-2.5-pro"}, wantKey: "agy::google::gemini-2.5-pro"}, {name: "agy claude model prefix infers anthropic", harness: "agy", configuredModel: "claude-opus-4-6", wantTarget: Target{Harness: "agy", Provider: "anthropic", Model: "claude-opus-4-6"}, wantKey: "agy::anthropic::claude-opus-4-6"},
		{name: "agy unknown model falls back to google", harness: "agy", configuredModel: "custom-preview", wantTarget: Target{Harness: "agy", Provider: "google", Model: "custom-preview"}, wantKey: "agy::google::custom-preview"}, {name: "empty inputs normalize cleanly", harness: "", runtimeProvider: "", runtimeModel: "", configuredModel: "", wantTarget: Target{Harness: "unknown", Provider: "default", Model: "default"}, wantKey: "unknown::default::default"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeTarget(tc.harness, tc.runtimeProvider, tc.runtimeModel, tc.configuredModel)
			tbFailIf(t, got != tc.wantTarget, "NormalizeTarget() = %+v, want %+v", got, tc.wantTarget)
			if key := got.Key(); key != tc.wantKey {
				t.Fatalf("Target.Key() = %q, want %q", key, tc.wantKey)
			}
			if key := ProfileKey(got.Harness, got.Provider, got.Model); key != tc.wantKey {
				t.Fatalf("ProfileKey() = %q, want %q", key, tc.wantKey)
			}
		})
	}
}
func TestProfileKeySanitizesDoubleColon(t *testing.T) {
	t.Parallel()
	got, want := ProfileKey("PI", "custom::proxy", "model::v1"), "pi::custom:proxy::model:v1"
	tbFailIf(t, got != want, "ProfileKey() = %q, want %q", got, want)
}

func TestInferProviderFromClaudeAliases(t *testing.T) {
	t.Parallel()
	for _, alias := range []string{"sonnet", "opus", "haiku", "sonnet-4-6", "opus[1m]", "haiku:low"} {
		if got := inferProviderFromModelPrefix(alias); got != "anthropic" {
			t.Fatalf("inferProviderFromModelPrefix(%q) = %q, want anthropic", alias, got)
		}
	}
	for _, nonAlias := range []string{"sonneteer", "opuscule", "haikus"} {
		if got := inferProviderFromModelPrefix(nonAlias); got != "" {
			t.Fatalf("inferProviderFromModelPrefix(%q) = %q, want empty", nonAlias, got)
		}
	}
}
