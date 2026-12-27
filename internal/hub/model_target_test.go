package hub

import (
	"bot-hub/internal/config"
	"testing"
)

func TestResolveHarnessAndModel(t *testing.T) {
	t.Parallel()

	cfg := &config.HubConfig{
		DefaultHarness: "opencode",
		DefaultModel:   "opencode/default-m",
		DefaultModels: map[string]string{
			"codex":  "gpt-5.4",
			"claude": "claude-sonnet-4-6",
			"agy":    "gemini-4-neon-high",
		},
		SubagentHarness: "claude",
		SubagentModel:   "claude-opus-4-6",
	}
	bot := &config.BotConfig{
		ID:      "bot-1",
		Harness: "agy",
		Model:   "gemini-4-neon-medium",
	}

	cases := []struct {
		name          string
		opts          ModelTargetOptions
		wantHarness   string
		wantModel     string
		wantInherited bool
	}{
		{
			name:          "worker_uses_subagent_defaults",
			opts:          ModelTargetOptions{Bot: bot, UseSubagentDefaults: true},
			wantHarness:   "claude",
			wantModel:     "claude-opus-4-6",
			wantInherited: true,
		},
		{
			name:          "worker_explicit_override",
			opts:          ModelTargetOptions{Bot: bot, RequestedHarness: "codex", RequestedModel: "gpt-6.3-astra", UseSubagentDefaults: true},
			wantHarness:   "codex",
			wantModel:     "gpt-6.3-astra",
			wantInherited: false,
		},
		{
			name:          "non_worker_inherits_bot_model",
			opts:          ModelTargetOptions{Bot: bot},
			wantHarness:   "agy",
			wantModel:     "gemini-4-neon-medium",
			wantInherited: false,
		},
		{
			name:          "non_worker_cross_harness_uses_default_model_for",
			opts:          ModelTargetOptions{Bot: bot, RequestedHarness: "codex"},
			wantHarness:   "codex",
			wantModel:     "gpt-5.4",
			wantInherited: true,
		},
		{
			name:          "background_fallback_harness_uses_default_model",
			opts:          ModelTargetOptions{FallbackHarness: "claude"},
			wantHarness:   "claude",
			wantModel:     "claude-sonnet-4-6",
			wantInherited: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ResolveHarnessAndModel(cfg, tc.opts)
			if got.Harness != tc.wantHarness || got.Model != tc.wantModel || got.ModelInherited != tc.wantInherited {
				t.Fatalf("ResolveHarnessAndModel() = %+v, want harness=%q model=%q inherited=%v", got, tc.wantHarness, tc.wantModel, tc.wantInherited)
			}
		})
	}
}
