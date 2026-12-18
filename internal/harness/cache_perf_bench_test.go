package harness

import (
	"bot-hub/internal/config"
	"testing"
)

func BenchmarkCachePerf_ComputePoolEnvFingerprint(b *testing.B) {
	opts := RunOptions{
		Bot: config.BotConfig{
			ID:        "coder",
			Harness:   "claude",
			Workspace: "/Users/zippy/codespace/bot-hub",
			Env: map[string]string{
				"ANTHROPIC_BASE_URL": "https://api.anthropic.com",
				"CLAUDE_CODE_EFFORT": "high",
				"NODE_ENV":           "production",
				"TZ":                 "Asia/Shanghai",
			},
		},
		ExtraEnv: map[string]string{
			"PEBBLE_HOP":            "1",
			"PEBBLE_PROJECT_TARGET": "alpha",
			"PEBBLE_BOT_ID":         "coder",
			"PEBBLE_SESSION_ID":     "sess_123456",
		},
		MCPEnv: map[string]string{
			"PEBBLE_HUB_URL":  "http://127.0.0.1:18789",
			"PEBBLE_MCP_ROLE": "coordinator",
			"PEBBLE_TOOLSET":  "full",
		},
		WorkspaceSandbox:        true,
		ContextWindowTokens:     200000,
		AutoCompactThresholdPct: 80,
	}
	scope := poolDigestBase | poolDigestIncludeWindow | poolDigestIncludeMCP
	b.ReportAllocs()
	b.ResetTimer()
	var sink poolEnvFingerprint
	for i := 0; i < b.N; i++ {
		sink = computePoolEnvFingerprint(opts, scope)
	}
	_ = sink
}

func BenchmarkCachePerf_OpenCodeDeterministicIsoConfigDir(b *testing.B) {
	opts := RunOptions{
		Bot: config.BotConfig{
			ID:        "coder",
			Workspace: "/Users/zippy/codespace/bot-hub",
		},
		ConfigWorkspace:    "/Users/zippy/.pebble/bots/coder",
		SystemPromptAppend: "Follow strict prompt cache stability rules.",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = openCodeDeterministicIsoConfigDir(opts)
	}
	_ = sink
}

func BenchmarkCachePerf_PiDeterministicIsoAgentDir(b *testing.B) {
	opts := RunOptions{
		Bot: config.BotConfig{
			ID:        "coder",
			Workspace: "/Users/zippy/codespace/bot-hub",
		},
		MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "coordinator"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = piDeterministicIsoAgentDir(opts, false, "/Users/zippy/.pebble/state", "/Users/zippy/.pi/agent")
	}
	_ = sink
}

func BenchmarkCachePerf_AcpInputIncludesCacheWithModel(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = acpInputIncludesCacheWithModel("google", "gemini-4-hydrogen-medium", 0, 24000, 1200, 18000, 0, 500)
	}
	_ = sink
}

func BenchmarkCachePerf_EstimateUsageCostUSD(b *testing.B) {
	models := []string{
		"claude-opus-4-6",
		"anthropic/claude-sonnet-4-6",
		"openai/gpt-5.4",
		"gemini-2.5-pro",
		"deepseek-chat",
	}
	u := Usage{
		InputTokens:        45000,
		OutputTokens:       2200,
		CacheReadTokens:    38000,
		CacheWriteTokens:   5000,
		CacheWrite1hTokens: 2000,
		InputIncludesCache: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for i := 0; i < b.N; i++ {
		sink = EstimateUsageCostUSD(models[i%len(models)], u)
	}
	_ = sink
}
