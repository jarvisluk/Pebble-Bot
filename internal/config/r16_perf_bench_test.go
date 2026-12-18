package config

import (
	"bot-hub/internal/project"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"testing"
)

func makeR16BenchHubConfig(nBots int) *HubConfig {
	autoApprove := true
	bots := make([]BotConfig, nBots)
	for i := 0; i < nBots; i++ {
		id := "bot-" + strconv.Itoa(i)
		bots[i] = BotConfig{
			ID:               id,
			Name:             "Bot " + strconv.Itoa(i),
			Tag:              "eng",
			Description:      "Benchmark bot description for portable sync",
			Harness:          "claude",
			Model:            "claude-sonnet-4-5",
			ModelOptions:     map[string]string{"reasoning": "high"},
			DesktopTarget:    "local",
			ProjectTarget:    "pebble-app",
			AllowedProjects:  []string{"pebble-app", "pebble-kit"},
			EnvRefs:          []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY"},
			RequiresBins:     []string{"git", "go"},
			AutoApprove:      &autoApprove,
			PermissionMode:   "auto",
			BrowserMode:      "isolated",
			TimeoutSec:       300,
			Schedules: []ScheduleConfig{
				{
					ID:           "sched-1",
					Name:         "Daily Digest",
					DailyAt:      "09:00",
					Prompt:       "Summarize open PRs",
					MainDelivery: "summary",
				},
			},
		}
	}
	return &HubConfig{
		PrimaryBotID:          "bot-0",
		DefaultHarness:        "claude",
		DefaultModel:          "claude-sonnet-4-5",
		DefaultPermissionMode: "auto",
		Projects: []project.ProjectConfig{
			{
				ID:            "pebble-app",
				Name:          "Pebble App",
				DefaultBranch: "main",
				Relay:         project.RelayConfig{Mode: project.RelayModeHubMirror},
			},
		},
		Bots: bots,
	}
}

func TestR16_PortableDigestsMatchJSONMarshalBaseline(t *testing.T) {
	cfg := makeR16BenchHubConfig(2)
	b := cfg.Bots[0]
	sc := b.Schedules[0]
	p := cfg.Projects[0]

	// Schedule digest
	scCopy := sc
	scCopy.WebhookSecret, scCopy.WebhookURL = "", ""
	rawSC, _ := json.Marshal(scCopy)
	sumSC := sha256.Sum256(rawSC)
	wantSC := hex.EncodeToString(sumSC[:12])
	if got := PortableScheduleDigest(sc); got != wantSC {
		t.Fatalf("PortableScheduleDigest = %q, want %q", got, wantSC)
	}

	// Bot digest
	snap := ExportPortableBotSnapshot(b)
	rawBot, _ := json.Marshal(snap)
	sumBot := sha256.Sum256(rawBot)
	wantBot := hex.EncodeToString(sumBot[:12])
	if got := PortableBotDigest(b); got != wantBot {
		t.Fatalf("PortableBotDigest = %q, want %q", got, wantBot)
	}

	// Project digest
	sanitized := exportPortableProjects([]project.ProjectConfig{p})
	cp := sanitized[0]
	cp.CreatedAt, cp.UpdatedAt = "", ""
	rawProj, _ := json.Marshal(cp)
	sumProj := sha256.Sum256(rawProj)
	wantProj := hex.EncodeToString(sumProj[:12])
	if got := PortableProjectDigest(p); got != wantProj {
		t.Fatalf("PortableProjectDigest = %q, want %q", got, wantProj)
	}

	// Bundle content hash
	bundle := ExportPortable(cfg, "mac-mini")
	bCopy := bundle
	bCopy.UpdatedAt = ""
	bCopy.ContentHash = ""
	rawBundle, _ := json.Marshal(bCopy)
	sumBundle := sha256.Sum256(rawBundle)
	wantBundle := hex.EncodeToString(sumBundle[:8])
	if got := ComputePortableContentHash(&bundle); got != wantBundle {
		t.Fatalf("ComputePortableContentHash = %q, want %q", got, wantBundle)
	}
}

func BenchmarkR16_PortableBotDigest_Before(b *testing.B) {
	bot := makeR16BenchHubConfig(1).Bots[0]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap := ExportPortableBotSnapshot(bot)
		raw, _ := json.Marshal(snap)
		sum := sha256.Sum256(raw)
		_ = hex.EncodeToString(sum[:12])
	}
}

func BenchmarkR16_PortableBotDigest_After(b *testing.B) {
	bot := makeR16BenchHubConfig(1).Bots[0]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = PortableBotDigest(bot)
	}
}

func BenchmarkR16_PortableProjectDigest_Before(b *testing.B) {
	p := makeR16BenchHubConfig(1).Projects[0]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sanitized := exportPortableProjects([]project.ProjectConfig{p})
		cp := sanitized[0]
		cp.CreatedAt, cp.UpdatedAt = "", ""
		raw, _ := json.Marshal(cp)
		sum := sha256.Sum256(raw)
		_ = hex.EncodeToString(sum[:12])
	}
}

func BenchmarkR16_PortableProjectDigest_After(b *testing.B) {
	p := makeR16BenchHubConfig(1).Projects[0]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = PortableProjectDigest(p)
	}
}

func BenchmarkR16_ComputePortableContentHash_Before(b *testing.B) {
	cfg := makeR16BenchHubConfig(16)
	bundle := ExportPortable(cfg, "mac-mini")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cp := bundle
		cp.UpdatedAt = ""
		cp.ContentHash = ""
		var buf bytes.Buffer
		buf.Grow(8192)
		enc := json.NewEncoder(&buf)
		_ = enc.Encode(&cp)
		raw := buf.Bytes()
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
			raw = raw[:len(raw)-1]
		}
		sum := sha256.Sum256(raw)
		_ = hex.EncodeToString(sum[:8])
	}
}

func BenchmarkR16_ComputePortableContentHash_After(b *testing.B) {
	cfg := makeR16BenchHubConfig(16)
	bundle := ExportPortable(cfg, "mac-mini")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ComputePortableContentHash(&bundle)
	}
}
