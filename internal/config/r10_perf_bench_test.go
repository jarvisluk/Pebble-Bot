package config

import "testing"

func BenchmarkR10_SessionContextMerge(b *testing.B) {
	tr := true
	fa := false
	rm := 24
	base := &SessionContextConfig{
		AutoRotate:           &tr,
		PreExpiryWarmCompact: &tr,
		RecentMessages:       &rm,
		ShowContextStats:     &tr,
		MinRotateTokens:      12000,
		SeedMaxChars:         24000,
		FallbackTTLSec:       300,
		HarnessAutoRotate: map[string]bool{
			"claude":   true,
			"codex":    true,
			"opencode": false,
			"pi":       true,
		},
		HarnessDefaultTTLSec: map[string]int{
			"claude":   300,
			"codex":    3600,
			"opencode": 300,
		},
		UpdatedAt: "2026-12-18T00:00:00Z",
	}
	override := &SessionContextConfig{
		PreExpiryWarmCompact: &fa,
		MinRotateTokens:      16000,
		HarnessAutoRotate: map[string]bool{
			"claude": false,
			"agy":    true,
		},
		HarnessDefaultTTLSec: map[string]int{
			"claude": 600,
			"agy":    1800,
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		merged := base.Merge(override)
		if merged == nil || merged.MinRotateTokens != 16000 {
			b.Fatalf("unexpected merged config")
		}
	}
}

func BenchmarkR10_IsBlockedVaultEnvKey(b *testing.B) {
	keys := []string{
		"OPENAI_API_KEY",
		"ANTHROPIC_API_KEY",
		"GITHUB_TOKEN",
		"PEBBLE_SECRET",
		"PATH",
		"DATABASE_URL",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = IsBlockedVaultEnvKey(keys[i%len(keys)])
	}
}

func BenchmarkR10_EffectiveBrowserAndSendMode(b *testing.B) {
	bot := BotConfig{BrowserMode: "isolated"}
	cfg := &HubConfig{DefaultRunningSendMode: "queue", DefaultPermissionMode: "auto"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if bot.EffectiveBrowserMode() != "isolated" {
			b.Fatal("unexpected browser mode")
		}
		if cfg.EffectiveDefaultRunningSendMode() != RunningSendModeQueue {
			b.Fatal("unexpected send mode")
		}
		if cfg.EffectiveDefaultPermissionMode() != PermissionModeAuto {
			b.Fatal("unexpected permission mode")
		}
	}
}
