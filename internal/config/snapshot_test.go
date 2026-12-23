package config

import (
	"strings"
	"testing"
	"time"
)

func TestSanitizePortableBundleForSnapshotStripsSecretsAndIsDeterministic(t *testing.T) {
	t.Parallel()
	cfg := &HubConfig{
		PrimaryBotID:   "pebble",
		DefaultHarness: "agy",
		HTTP: HTTPConfig{
			APIToken: "super-secret-http-token-12345",
		},
		Sync: &SyncConfig{
			Peers: []SyncPeerConfig{
				{URL: "http://10.0.0.2:3789", Token: "super-secret-peer-token-67890"},
			},
		},
		Mesh: &MeshConfig{
			DeviceOrder: []string{"predator", "macbook", "mac-mini", "windows"},
		},
		Memory: &MemoryConfig{
			Embedding: &MemoryEmbedConfig{
				Enabled:  true,
				Provider: "openai",
				BaseURL:  "https://api.example.com/v1",
				APIKey:   "sk-secret-embed-key-99999",
				Model:    "text-embedding-3-small",
			},
		},
		BackgroundModel: &BackgroundModelConfig{
			Provider: "openai",
			BaseURL:  "https://api.example.com/v1",
			APIKey:   "sk-secret-bg-key-88888",
			Model:    "gpt-4o-mini",
		},
		CustomHarnesses: []CustomHarnessConfig{
			{
				ID:      "my-harness",
				Label:   "My Harness",
				Command: "my-cli",
				Env: map[string]string{
					"MY_API_KEY":   "sk-secret-custom-harness-key",
					"AUTH_TOKEN":   "tok-secret-custom-harness",
					"PUBLIC_MODE":  "fast",
				},
			},
		},
		Bots: []BotConfig{
			{
				ID:      "pebble",
				Name:    "Pebble",
				Harness: "agy",
				Model:   "gemini-4-neon-medium",
				Schedules: []ScheduleConfig{
					{
						ID:            "daily-wrap",
						Name:          "Daily Wrap",
						Cron:          "0 19 * * *",
						Prompt:        "summarize",
						WebhookSecret: "whsec-super-secret-webhook",
						WebhookURL:    "https://hooks.example.com/secret-path",
					},
				},
			},
		},
	}

	b1 := ExportPortableWithOptions(cfg, "macbook", PortableExportOptions{Now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)})
	b2 := ExportPortableWithOptions(cfg, "predator", PortableExportOptions{Now: time.Date(2026, 12, 23, 11, 30, 0, 0, time.UTC)})

	files1, hash1, err := RenderSnapshotFiles(b1)
	if err != nil {
		t.Fatalf("RenderSnapshotFiles(b1): %v", err)
	}
	files2, hash2, err := RenderSnapshotFiles(b2)
	if err != nil {
		t.Fatalf("RenderSnapshotFiles(b2): %v", err)
	}
	if hash1 == "" || hash1 != hash2 {
		t.Fatalf("expected deterministic snapshot hash across timestamps/hosts, got %q vs %q", hash1, hash2)
	}
	if len(files1) != len(files2) {
		t.Fatalf("expected same file set, got %d vs %d", len(files1), len(files2))
	}

	forbiddenSecrets := []string{
		"super-secret-http-token-12345",
		"super-secret-peer-token-67890",
		"sk-secret-embed-key-99999",
		"sk-secret-bg-key-88888",
		"sk-secret-custom-harness-key",
		"tok-secret-custom-harness",
		"whsec-super-secret-webhook",
		"hooks.example.com/secret-path",
	}
	for name, content := range files1 {
		text := string(content)
		for _, secret := range forbiddenSecrets {
			if strings.Contains(text, secret) {
				t.Fatalf("snapshot file %q leaked secret %q", name, secret)
			}
		}
	}

	bundleText := string(files1["bundle.json"])
	if !strings.Contains(bundleText, `"PUBLIC_MODE": "fast"`) {
		t.Fatalf("expected non-secret custom harness env var to be preserved, got:\n%s", bundleText)
	}
	if !strings.Contains(bundleText, `"predator"`) {
		t.Fatalf("expected mesh deviceOrder to be preserved, got:\n%s", bundleText)
	}
	if _, ok := files1["bots/pebble.json"]; !ok {
		t.Fatalf("expected per-bot snapshot file bots/pebble.json")
	}
}
