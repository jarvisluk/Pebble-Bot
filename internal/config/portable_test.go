package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportAndApplyPortablePreservesLocalRuntime(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{
  "defaultHarness": "claude",
  "defaultModel": "sonnet",
  "http": { "host": "127.0.0.1", "port": 3789, "apiToken": "${BOT_HUB_API_TOKEN}" },
  "bots": [
    {
      "id": "assistant",
      "name": "Local Assistant",
      "workspace": "./workspaces/assistant",
      "harness": "claude",
      "model": "opus",
      "env": { "SECRET_KEY": "${MY_SECRET}" }
    }
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOT_HUB_API_TOKEN", "tok-123")
	t.Setenv("MY_SECRET", "sec-456")

	localCfg, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	// Build a portable bundle from a remote host with different name, schedule, and a new bot.
	remoteCfg := &HubConfig{
		Bots: []BotConfig{
			{
				ID:          "assistant",
				Name:        "Mac mini Assistant",
				Description: "Synced description",
				Avatar:      "pebble-2",
				Color:       "#7fa14a",
				Harness:     "opencode",
				Model:       "anthropic/claude-sonnet-4-5",
				Schedules: []ScheduleConfig{
					{
						ID:              "daily",
						Name:            "Daily",
						DailyAt:         "09:00",
						Timezone:        "Asia/Shanghai",
						WatchCommand:    "df -h",
						WatchTimeoutSec: 20,
						Prompt:          "Hi",
					},
					{
						ID:       "once-reminder",
						Name:     "Once",
						RunAt:    "2026-12-13T02:30:00+08:00",
						Timezone: "Asia/Shanghai",
						Prompt:   "Remind",
					},
				},
			},
			{
				ID:          "researcher",
				Name:        "Researcher",
				Description: "New synced bot",
				Harness:     "dsh",
				Model:       "deepseek-chat",
			},
		},
	}

	bundle := ExportPortable(remoteCfg, "mac-mini")
	if len(bundle.Bots) != 2 {
		t.Fatalf("expected 2 portable bots, got %d", len(bundle.Bots))
	}

	changed, added, updated, err := ApplyPortable(localCfg, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || len(added) != 1 || added[0] != "researcher" || len(updated) != 1 || updated[0] != "assistant" {
		t.Fatalf("unexpected apply result: changed=%v added=%v updated=%v", changed, added, updated)
	}

	// Verify existing bot kept its local harness, model, and env.
	if localCfg.Bots[0].Harness != "claude" || localCfg.Bots[0].Model != "opus" {
		t.Fatalf("local harness/model overwritten: %+v", localCfg.Bots[0])
	}
	if localCfg.Bots[0].Name != "Mac mini Assistant" || len(localCfg.Bots[0].Schedules) != 2 {
		t.Fatalf("portable fields not updated: %+v", localCfg.Bots[0])
	}
	if s0 := localCfg.Bots[0].Schedules[0]; s0.Timezone != "Asia/Shanghai" || s0.WatchCommand != "df -h" || s0.WatchTimeoutSec != 20 {
		t.Fatalf("portable schedule watch/timezone fields lost: %+v", s0)
	}
	if s1 := localCfg.Bots[0].Schedules[1]; s1.RunAt != "2026-12-13T02:30:00+08:00" || s1.Timezone != "Asia/Shanghai" {
		t.Fatalf("portable schedule runAt fields lost: %+v", s1)
	}

	// Verify new bot inherited local defaults instead of remote harness/model.
	if localCfg.Bots[1].Harness != "claude" || localCfg.Bots[1].Model != "sonnet" {
		t.Fatalf("new bot should inherit local defaults, got harness=%q model=%q", localCfg.Bots[1].Harness, localCfg.Bots[1].Model)
	}

	// Verify ${VAR} references on disk remained unexpanded.
	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "${BOT_HUB_API_TOKEN}") || !strings.Contains(disk, "${MY_SECRET}") {
		t.Fatalf("env var references were expanded on disk:\n%s", disk)
	}
}

func TestExportAndApplyPortableStripsAndPreservesWebhookSecret(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{
  "bots": [
    {
      "id": "assistant",
      "name": "Local Assistant",
      "schedules": [
        {
          "id": "hook-job",
          "name": "Hook Job",
          "webhookTrigger": true,
          "webhookSecret": "${LOCAL_HOOK_SECRET}",
          "prompt": "old prompt"
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCAL_HOOK_SECRET", "super-secret-value")

	localCfg, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if localCfg.Bots[0].Schedules[0].WebhookSecret != "super-secret-value" {
		t.Fatalf("expected Load to expand local webhookSecret, got %q", localCfg.Bots[0].Schedules[0].WebhookSecret)
	}

	// 1. ExportPortable must strip WebhookSecret completely.
	exported := ExportPortable(localCfg, "host-a")
	if len(exported.Bots) != 1 || len(exported.Bots[0].Schedules) != 1 {
		t.Fatalf("unexpected exported bots: %+v", exported.Bots)
	}
	if got := exported.Bots[0].Schedules[0].WebhookSecret; got != "" {
		t.Fatalf("ExportPortable leaked WebhookSecret: %q", got)
	}

	// 2. ApplyPortable must preserve local WebhookSecret and ${VAR} ref on disk,
	//    and never import a remote WebhookSecret onto a new schedule.
	remoteBundle := PortableBundle{
		Version: 1,
		Bots: []PortableBotConfig{
			{
				ID:   "assistant",
				Name: "Updated Assistant",
				Schedules: []ScheduleConfig{
					{
						ID:             "hook-job",
						Name:           "Hook Job",
						WebhookTrigger: true,
						WebhookSecret:  "remote-overwrite-attempt",
						Prompt:         "new prompt",
					},
					{
						ID:             "new-job",
						Name:           "New Job",
						WebhookTrigger: true,
						WebhookSecret:  "remote-injected-secret",
						Prompt:         "hello",
					},
				},
			},
		},
	}
	if _, _, _, err := ApplyPortable(localCfg, remoteBundle); err != nil {
		t.Fatal(err)
	}
	if got := localCfg.Bots[0].Schedules[0].WebhookSecret; got != "super-secret-value" {
		t.Fatalf("local in-memory WebhookSecret overwritten: got %q, want super-secret-value", got)
	}
	if got := localCfg.Bots[0].Schedules[1].WebhookSecret; got != "" {
		t.Fatalf("remote WebhookSecret imported on new schedule: got %q", got)
	}
	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "${LOCAL_HOOK_SECRET}") {
		t.Fatalf("expected ${LOCAL_HOOK_SECRET} preserved on disk:\n%s", disk)
	}
	if strings.Contains(disk, "remote-overwrite-attempt") || strings.Contains(disk, "remote-injected-secret") || strings.Contains(disk, "super-secret-value") {
		t.Fatalf("plaintext/remote webhook secrets leaked to disk:\n%s", disk)
	}
}
