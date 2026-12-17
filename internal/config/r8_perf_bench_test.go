package config

import (
	"bot-hub/internal/project"
	"fmt"
	"testing"
	"time"
)

func buildR8BenchHubConfig() (*HubConfig, PortableExportOptions) {
	now := time.Date(2026, 12, 18, 4, 9, 57, 0, time.UTC)
	nowStr := now.Format(time.RFC3339)
	cfg := &HubConfig{
		PrimaryBotID:          "bot-00",
		PinnedBots:            []string{"bot-00", "bot-01", "bot-02"},
		PinnedBotsUpdatedAt:   nowStr,
		DefaultPermissionMode: PermissionModeAuto,
		Bots:                  make([]BotConfig, 20),
		Projects:              make([]project.ProjectConfig, 6),
	}
	opts := PortableExportOptions{
		Now:                 now,
		PrimaryBotUpdatedAt: nowStr,
		BotMeta:             make(map[string]PortableBotMeta, 24),
		ProjectMeta:         make(map[string]PortableProjectMeta, 8),
	}
	for i := range cfg.Projects {
		pid := fmt.Sprintf("proj-%02d", i)
		cfg.Projects[i] = project.ProjectConfig{
			ID:        pid,
			Name:      "Project " + pid,
			CreatedAt: nowStr,
			UpdatedAt: nowStr,
		}
		opts.ProjectMeta[pid] = PortableProjectMeta{UpdatedAt: nowStr, UpdatedBy: "mac-mini"}
	}
	for i := range cfg.Bots {
		bid := fmt.Sprintf("bot-%02d", i)
		cfg.Bots[i] = BotConfig{
			ID:              bid,
			Name:            "Bot " + bid,
			Tag:             "worker",
			Avatar:          "pebble:abcd1234",
			Color:           "#3a86ff",
			Harness:         "codex",
			Model:           "gpt-5.4",
			ModelOptions:    map[string]string{"reasoningEffort": "medium", "verbosity": "concise", "serviceTier": "fast"},
			AllowedProjects: []string{"proj-00", "proj-01"},
			EnvRefs:         []string{"OPENAI_API_KEY", "GITHUB_TOKEN"},
			RequiresBins:    []string{"git", "python3", "node"},
			PermissionMode:  PermissionModeAuto,
			BrowserMode:     "auto",
			Schedules: []ScheduleConfig{
				{ID: "daily", Name: "Daily", Cron: "0 9 * * *", Prompt: "Check status"},
				{ID: "hourly", Name: "Hourly", Cron: "0 * * * *", Prompt: "Sync"},
			},
		}
		opts.BotMeta[bid] = PortableBotMeta{UpdatedAt: nowStr, UpdatedBy: "mac-mini"}
	}
	opts.BotMeta["deleted-bot-1"] = PortableBotMeta{UpdatedAt: nowStr, UpdatedBy: "mac-mini", Deleted: true}
	opts.BotMeta["deleted-bot-2"] = PortableBotMeta{UpdatedAt: nowStr, UpdatedBy: "mac-mini", Deleted: true}
	return cfg, opts
}

func BenchmarkR8_ExportPortableWithOptions(b *testing.B) {
	cfg, opts := buildR8BenchHubConfig()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bundle := ExportPortableWithOptions(cfg, "mac-mini", opts)
		if len(bundle.Bots) != 22 || bundle.ContentHash == "" {
			b.Fatalf("unexpected bundle: bots=%d hash=%q", len(bundle.Bots), bundle.ContentHash)
		}
	}
}

func BenchmarkR8_SanitizePortableModelOptions(b *testing.B) {
	in := map[string]string{
		"reasoningEffort": "high",
		"verbosity":       "concise",
		"serviceTier":     "default",
		"temperature":     "0.2",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := SanitizePortableModelOptions(in)
		if len(out) != 4 {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}

func BenchmarkR8_ValidateIDsAndEnvRef(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ValidateBotID("bot_worker-01"); err != nil {
			b.Fatal(err)
		}
		if _, err := NormalizeBotColor("#3A86FF"); err != nil {
			b.Fatal(err)
		}
		if _, err := NormalizeBotAvatar("pebble:a1b2c3d4"); err != nil {
			b.Fatal(err)
		}
		if _, err := NormalizeDesktopTarget("mac-mini.local:virtual:slot_1"); err != nil {
			b.Fatal(err)
		}
		if ContainsEnvRef("https://api.example.com/v1/chat/completions") {
			b.Fatal("unexpected env ref")
		}
		if !ContainsEnvRef("${OPENAI_API_KEY}") {
			b.Fatal("expected env ref")
		}
	}
}

func BenchmarkR8_ComparePortableTimestamps(b *testing.B) {
	tsA := "2026-12-18T04:09:57.123456789Z"
	tsB := "2026-12-18T04:09:58.000000000Z"
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = isRemoteNewer(tsB, tsA, "mac-mini", "predator")
		sink = sink && isLocalNewerThanRemote(tsB, tsA)
	}
	if !sink {
		b.Fatal("expected true")
	}
}
