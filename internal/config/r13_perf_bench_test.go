package config

import (
	"bot-hub/internal/project"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
)

func buildR13SampleHubConfig() *HubConfig {
	bots := make([]BotConfig, 10)
	enabled := true
	for i := range bots {
		bots[i] = BotConfig{
			ID:              fmt.Sprintf("bot-%02d", i),
			Name:            fmt.Sprintf("Bot %d", i),
			Harness:         "codex",
			Model:           "gpt-5",
			PermissionMode:  "standard",
			AllowedProjects: []string{"proj-1", "proj-2"},
			EnvRefs:         []string{"OPENAI_API_KEY"},
			Schedules: []ScheduleConfig{
				{ID: "sched-1", Name: "Daily Check", Cron: "0 9 * * *", Prompt: "check status", Enabled: &enabled},
			},
		}
	}
	projects := make([]project.ProjectConfig, 4)
	for i := range projects {
		projects[i] = project.ProjectConfig{
			ID:   fmt.Sprintf("proj-%d", i+1),
			Name: fmt.Sprintf("Project %d", i+1),
		}
	}
	return &HubConfig{
		PrimaryBotID:          "bot-00",
		DefaultHarness:        "codex",
		DefaultModel:          "gpt-5",
		DefaultPermissionMode: "standard",
		Bots:                  bots,
		Projects:              projects,
	}
}

func BenchmarkR13_ComputePortableContentHash(b *testing.B) {
	cfg := buildR13SampleHubConfig()
	bundle := ExportPortable(cfg, "host-mac-mini")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if h := ComputePortableContentHash(&bundle); len(h) != 16 {
			b.Fatalf("unexpected hash %q", h)
		}
	}
}

func BenchmarkR13_ExportPortableWithOptions(b *testing.B) {
	cfg := buildR13SampleHubConfig()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := ExportPortableWithOptions(cfg, "host-mac-mini", PortableExportOptions{})
		if out.ContentHash == "" {
			b.Fatal("empty contentHash")
		}
	}
}

func TestR13_ComputePortableContentHash_ExactParity(t *testing.T) {
	cfg := buildR13SampleHubConfig()
	bundle := ExportPortable(cfg, "host-mac-mini")
	got := ComputePortableContentHash(&bundle)

	cp := bundle
	cp.UpdatedAt = ""
	cp.ContentHash = ""
	raw, err := json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	want := hex.EncodeToString(sum[:8])
	if got != want {
		t.Fatalf("ComputePortableContentHash = %q, want %q", got, want)
	}
}
