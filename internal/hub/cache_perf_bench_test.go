package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkCachePerf_NormalizeModelIdentityName(b *testing.B) {
	models := []string{
		"claude-sonnet-4-6[1m]",
		"gemini-4-hydrogen-medium",
		"gpt-5.4:high",
		"claude-opus-4-6-max[1m]",
		"deepseek-reasoner",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = normalizeModelIdentityName(models[i%len(models)])
	}
	_ = sink
}

func BenchmarkCachePerf_SameModelIdentity(b *testing.B) {
	prev := cachewindow.Target{Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-medium"}
	next := cachewindow.Target{Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-high"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = sameModelIdentity("agy", prev, next, "gemini-4-hydrogen-high")
	}
	_ = sink
}

func BenchmarkCachePerf_EvaluateModelSwitch(b *testing.B) {
	prev := cachewindow.Target{Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6"}
	sc := &config.SessionContextConfig{}
	b.ReportAllocs()
	b.ResetTimer()
	var sink modelSwitchDecision
	for i := 0; i < b.N; i++ {
		sink = evaluateModelSwitch("claude", prev, true, "claude-sonnet-4-6", 42000, sc)
	}
	_ = sink
}

func BenchmarkCachePerf_BuildMainTurnSystemPromptAppend(b *testing.B) {
	tmp := b.TempDir()
	platPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(platPath, []byte("# Platform Instructions\nKeep prompt prefixes stable across turns.\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	h := &Hub{}
	bot := config.BotConfig{ID: "coder", Harness: "codex"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, false)
	}
	_ = sink
}

func BenchmarkCachePerf_FormatRippleMemberInitialPrompt(b *testing.B) {
	r := state.Ripple{
		ID:                 "rpl_bench_001",
		Title:              "Prompt Cache Overhaul",
		Goal:               "Fix KV cache stability and optimize hot paths",
		ProjectID:          "bot-hub",
		DeviceID:           "mac-mini",
		Workdir:            "/Users/zippy/codespace/bot-hub",
		TargetBranch:       "feat/prompt-cache-overhaul",
		TargetWorktreePath: "/Users/zippy/codespace/bot-hub-worktrees/cache-fix-integration",
	}
	brief := "Audit and optimize prompt caching hot paths across all touched packages."
	forkCtx := "[Forked context from @coordinator]\nRecent discussion summary."
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = formatRippleMemberInitialPrompt(r, "perf-100x", state.TaskRoleVerifier, brief, forkCtx)
	}
	_ = sink
}

func BenchmarkCachePerf_BuildBotProjectsContext(b *testing.B) {
	cfg := &config.HubConfig{
		Node: &config.NodeConfig{
			ID:   "mac-mini",
			Name: "Mac Mini",
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-bh", ProjectID: "bot-hub", Path: "/Users/zippy/codespace/bot-hub"},
				{ID: "ws-pk", ProjectID: "pebble-kit", Path: "/Users/zippy/codespace/pebble-kit"},
				{ID: "ws-pr", ProjectID: "pebble-remote", Path: "/Users/zippy/codespace/pebble-remote"},
			},
		},
		Projects: []project.ProjectConfig{
			{ID: "bot-hub", Name: "Pebble Bot Hub", DefaultBranch: "main"},
			{ID: "pebble-kit", Name: "Pebble Kit", DefaultBranch: "main"},
			{ID: "pebble-remote", Name: "Pebble Remote", DefaultBranch: "main"},
		},
		Bots: []config.BotConfig{
			{ID: "coder", Harness: "claude"},
		},
	}
	h := &Hub{cfg: cfg}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = h.BuildBotProjectsContext("coder")
	}
	_ = sink
}
