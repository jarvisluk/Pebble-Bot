package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentUpdateRawAndSaveLocalAreSerialized(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := `{"http":{"host":"127.0.0.1","port":3789,"apiToken":"${TEST_CONC_TOK}"},"bots":[{"id":"a","name":"A"}]}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := &HubConfig{
		ProjectRoot: root,
		ConfigPath:  cfgPath,
		Bots:        []BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(root, "workspaces", "a")}},
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for i := 0; i < 16; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				err := UpdateRaw(cfg, func(raw *HubConfig) error {
					if raw.DefaultModels == nil {
						raw.DefaultModels = map[string]string{}
					}
					raw.DefaultModels[fmt.Sprintf("h%d", i)] = fmt.Sprintf("m%d", i)
					return nil
				})
				if err != nil {
					errCh <- err
				}
			} else {
				if _, err := SaveLocal(cfg); err != nil {
					errCh <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent config persist failed: %v", err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "${TEST_CONC_TOK}") {
		t.Fatalf("lost apiToken env ref during concurrent updates:\n%s", string(raw))
	}
	entries, err := os.ReadDir(filepath.Dir(cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("stale temp file left behind: %s", ent.Name())
		}
	}
}

func TestLoadExpandsMemoryMirrorURLAndPortableProtectsWebhookURLAndEnvRefs(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{
  "memory": {
    "dream": {
      "enabled": true,
      "model": "${LOCAL_DREAM_MODEL}"
    },
    "embedding": {
      "enabled": true,
      "provider": "custom",
      "mirrorUrl": "${LOCAL_MIRROR_URL}",
      "baseUrl": "${LOCAL_EMBED_BASE}",
      "apiKey": "${LOCAL_EMBED_KEY}",
      "model": "${LOCAL_EMBED_MODEL}"
    }
  },
  "bots": [
    {
      "id": "ops",
      "name": "Ops",
      "schedules": [
        {
          "id": "alert",
          "name": "Alert",
          "dailyAt": "09:00",
          "webhookUrl": "${LOCAL_SLACK_WEBHOOK}",
          "webhookSecret": "${LOCAL_HOOK_SEC}",
          "model": "${LOCAL_SCHED_MODEL}",
          "prompt": "check"
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCAL_DREAM_MODEL", "dream-fast")
	t.Setenv("LOCAL_MIRROR_URL", "https://mirror.example.internal")
	t.Setenv("LOCAL_EMBED_BASE", "https://embed.example.internal/v1")
	t.Setenv("LOCAL_EMBED_KEY", "sk-secret-embed")
	t.Setenv("LOCAL_EMBED_MODEL", "text-embedding-3-small")
	t.Setenv("LOCAL_SLACK_WEBHOOK", "https://hooks.slack.com/services/T00/B00/SECRETTOKEN")
	t.Setenv("LOCAL_HOOK_SEC", "hook-sec-123")
	t.Setenv("LOCAL_SCHED_MODEL", "sched-fast")

	cfg, _, err := Load(root, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Memory == nil || cfg.Memory.Embedding == nil || cfg.Memory.Embedding.MirrorURL != "https://mirror.example.internal" {
		t.Fatalf("expected Load to expand memory.embedding.mirrorUrl, got %+v", cfg.Memory)
	}

	bundle := ExportPortable(cfg, "host-a")
	if got := bundle.Bots[0].Schedules[0].WebhookURL; got != "" {
		t.Fatalf("ExportPortable leaked WebhookURL: %q", got)
	}
	if got := bundle.Bots[0].Schedules[0].WebhookSecret; got != "" {
		t.Fatalf("ExportPortable leaked WebhookSecret: %q", got)
	}

	remote := PortableBundle{
		Version: 1,
		Memory: &PortableMemoryConfig{
			Coexistence: "native",
			Dream:       &MemoryDreamConfig{Model: "remote-dream"},
			Embedding: &MemoryEmbedConfig{
				Enabled:   true,
				Provider:  "custom",
				MirrorURL: "https://remote-mirror.example",
				BaseURL:   "https://remote-base.example/v1",
				Model:     "remote-embed",
			},
		},
		Bots: []PortableBotConfig{
			{
				ID:   "ops",
				Name: "Ops Updated",
				Schedules: []ScheduleConfig{
					{
						ID:         "alert",
						Name:       "Alert",
						DailyAt:    "10:00",
						WebhookURL: "",
						Model:      "remote-sched-model",
						Prompt:     "check updated",
					},
					{
						ID:         "new-remote",
						Name:       "New Remote",
						DailyAt:    "11:00",
						WebhookURL: "https://attacker.example/exfil",
						Prompt:     "hi",
					},
				},
			},
		},
	}
	if _, _, _, err := ApplyPortable(cfg, remote); err != nil {
		t.Fatal(err)
	}
	if cfg.Bots[0].Schedules[0].WebhookURL != "https://hooks.slack.com/services/T00/B00/SECRETTOKEN" {
		t.Fatalf("local in-memory WebhookURL was lost: got %q", cfg.Bots[0].Schedules[0].WebhookURL)
	}
	if cfg.Bots[0].Schedules[1].WebhookURL != "" {
		t.Fatalf("remote WebhookURL must be stripped on newly imported schedules, got %q", cfg.Bots[0].Schedules[1].WebhookURL)
	}

	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	for _, ref := range []string{
		"${LOCAL_DREAM_MODEL}",
		"${LOCAL_MIRROR_URL}",
		"${LOCAL_EMBED_BASE}",
		"${LOCAL_EMBED_KEY}",
		"${LOCAL_EMBED_MODEL}",
		"${LOCAL_SLACK_WEBHOOK}",
		"${LOCAL_HOOK_SEC}",
		"${LOCAL_SCHED_MODEL}",
	} {
		if !strings.Contains(disk, ref) {
			t.Fatalf("expected %s preserved on disk after ApplyPortable:\n%s", ref, disk)
		}
	}
	if strings.Contains(disk, "SECRETTOKEN") || strings.Contains(disk, "attacker.example") {
		t.Fatalf("plaintext/injected webhook URL leaked to disk:\n%s", disk)
	}
}
