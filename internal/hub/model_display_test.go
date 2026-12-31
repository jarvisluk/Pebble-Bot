package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

type displayNameTestHarness struct {
	kind, label string
	names       map[string]string
}

func (d *displayNameTestHarness) Kind() string                                     { return d.kind }
func (d *displayNameTestHarness) Label() string                                    { return d.label }
func (d *displayNameTestHarness) Close()                                           {}
func (d *displayNameTestHarness) Models(context.Context) ([]string, error)         { return nil, nil }
func (d *displayNameTestHarness) ModelDisplayNames(context.Context) map[string]string { return d.names }
func (d *displayNameTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
}

func TestHumanizeModelSlugAndResolveModelFallbackInfo(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw  string
		want string
	}{
		{"pi/magpie/auto/deepseek-v4.1-flash:high", "DeepSeek V4.1 Flash"},
		{"magpie/auto/deepseek-v4.1-flash:high", "DeepSeek V4.1 Flash"},
		{"claude-sonnet-4-6", "Claude Sonnet 4.6"},
		{"claude-opus-4-5-20251101", "Claude Opus 4.5"},
		{"gpt-5.3-codex", "GPT-5.3 Codex"},
		{"gpt-oss-120b:medium", "GPT-OSS 120B"},
		{"magpie/acer/grok/grok-4.7@500k", "Grok 4.7 (500K)"},
		{"o3-mini", "o3-Mini"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := HumanizeModelSlug(tc.raw); got != tc.want {
			t.Errorf("HumanizeModelSlug(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&displayNameTestHarness{
		kind:  "agy",
		label: "Antigravity",
		names: map[string]string{
			"gemini-4-neon-high":   "Gemini 4 Neon (High)",
			"gemini-4-neon-medium": "Gemini 4 Neon (Medium)",
		},
	})
	reg.Register(&displayNameTestHarness{
		kind:  "pi",
		label: "Pi",
		names: map[string]string{
			"magpie/auto/deepseek-v4.1-flash": "DeepSeek V4.1 Flash",
		},
	})
	reg.Register(&displayNameTestHarness{
		kind:  "dsh",
		label: "DeepSeek",
		names: map[string]string{
			"deepseek-v4.1-flash": "DeepSeek V4.1 Flash",
		},
	})
	reg.Register(&displayNameTestHarness{
		kind:  "claude",
		label: "Claude Code",
	})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "claude"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// 1. Catalog lookup with :high suffix -> clean friendly name; fallback to claude-sonnet-4-6.
	fb := h.ResolveModelFallbackInfo(context.Background(), "pi", "magpie/auto/deepseek-v4.1-flash:high", "claude", "claude-sonnet-4-6", "global_default", "Morning Check")
	tbFailIf(t, fb == nil || fb.FromDisplayName != "DeepSeek V4.1 Flash" || fb.ToDisplayName != "Claude Sonnet 4.6" || fb.FromModel != "magpie/auto/deepseek-v4.1-flash:high" || fb.ToModel != "claude-sonnet-4-6",
		"unexpected ResolveModelFallbackInfo: %+v", fb)

	// 2. Same base display name with different thinking levels -> disambiguated by level.
	fbLevel := h.ResolveModelFallbackInfo(context.Background(), "agy", "gemini-4-neon-high", "agy", "gemini-4-neon-medium", "bot_default", "Check")
	tbFailIf(t, fbLevel == nil || fbLevel.FromDisplayName != "Gemini 4 Neon (High)" || fbLevel.ToDisplayName != "Gemini 4 Neon (Medium)",
		"expected level disambiguation, got %+v", fbLevel)

	// 3. Same display name across different harnesses -> disambiguated by harness label.
	fbHarness := h.ResolveModelFallbackInfo(context.Background(), "pi", "magpie/auto/deepseek-v4.1-flash", "dsh", "deepseek-v4.1-flash", "global_default", "Check")
	tbFailIf(t, fbHarness == nil || fbHarness.FromDisplayName != "DeepSeek V4.1 Flash (Pi)" || fbHarness.ToDisplayName != "DeepSeek V4.1 Flash (DeepSeek)",
		"expected harness disambiguation, got %+v", fbHarness)

	// 4. Receipt and standalone fallback notice preserve clean body + structured ModelFallback.
	receipt := h.AppendRoutineReceiptWithMeta("ops", "Morning Check", "All systems nominal.", 120, 0.01, 100, 50, nil, fb)
	tbFailIf(t, receipt.Text != "All systems nominal." || strings.Contains(receipt.Text, "[Model fallback:") || receipt.ModelFallback == nil || receipt.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash",
		"unexpected receipt: %+v", receipt)

	sysNotice := h.AppendRoutineModelFallbackNotice("ops", "Morning Check", fb, "tsk_123")
	tbFailIf(t, sysNotice.Role != "system" || sysNotice.From != "system" || strings.Contains(sysNotice.Text, "[Model fallback:") || sysNotice.ModelFallback == nil || sysNotice.ModelFallback.RoutineName != "Morning Check" || sysNotice.Stage == nil || sysNotice.Stage.TaskID != "tsk_123",
		"unexpected sysNotice: %+v", sysNotice)
}
