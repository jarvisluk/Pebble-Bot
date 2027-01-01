package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateHostLocalServicesIdempotentAndLossless(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	rawJSON := `{
  "defaultHarness": "opencode",
  "node": {"id": "mac-mini", "name": "Mac mini"},
  "voiceAsr": {
    "provider": "custom",
    "baseUrl": "http://127.0.0.1:8787/v1",
    "model": "mlx-whisper",
    "apiKey": "sk-local-asr",
    "idleTimeoutSec": 480,
    "mirrorUrl": "https://hf-mirror.com"
  },
  "memory": {
    "embedding": {
      "enabled": true,
      "provider": "custom",
      "baseUrl": "http://localhost:11434/v1",
      "model": "nomic-embed-text",
      "idleTimeoutSec": 600,
      "mirrorUrl": "https://hf-mirror.com"
    }
  },
  "bots": [
    {"id": "assistant", "name": "Assistant", "workspace": ".", "harness": "opencode"}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(rawJSON), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, _, err := Load(dir, cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	changed, err := MigrateHostLocalServices(cfg, "mac-mini")
	if err != nil {
		t.Fatalf("MigrateHostLocalServices: %v", err)
	}
	if !changed {
		t.Fatal("expected initial migration changed=true")
	}
	if cfg.Node == nil || cfg.Node.LocalASR == nil {
		t.Fatalf("expected cfg.Node.LocalASR populated, got %+v", cfg.Node)
	}
	la := cfg.Node.LocalASR
	if !la.Enabled || la.BaseURL != "http://127.0.0.1:8787/v1" || la.Model != "mlx-whisper" || la.APIKey != "sk-local-asr" || la.IdleTimeoutSec != 480 || la.MirrorURL != "https://hf-mirror.com" {
		t.Fatalf("unexpected migrated Node.LocalASR: %+v", la)
	}
	if cfg.VoiceASR.BaseURL != "" || cfg.VoiceASR.IdleTimeoutSec != 0 || cfg.VoiceASR.MirrorURL != "" {
		t.Fatalf("expected global VoiceASR cleaned of host-local fields, got %+v", cfg.VoiceASR)
	}
	if cfg.VoiceASR.Provider != VoiceASRProviderLocal || cfg.VoiceASR.PreferredHost != "mac-mini" {
		t.Fatalf("expected global VoiceASR routing preserved to mac-mini, got %+v", cfg.VoiceASR)
	}
	if cfg.Node.LocalEmbed == nil || !cfg.Node.LocalEmbed.Enabled || cfg.Node.LocalEmbed.BaseURL != "http://localhost:11434/v1" || cfg.Node.LocalEmbed.Model != "nomic-embed-text" || cfg.Node.LocalEmbed.IdleTimeoutSec != 600 || cfg.Node.LocalEmbed.MirrorURL != "https://hf-mirror.com" {
		t.Fatalf("unexpected migrated Node.LocalEmbed: %+v", cfg.Node.LocalEmbed)
	}
	if cfg.Memory.Embedding.BaseURL != "" || cfg.Memory.Embedding.IdleTimeoutSec != 0 || cfg.Memory.Embedding.MirrorURL != "" {
		t.Fatalf("expected global Memory.Embedding cleaned of host-local fields, got %+v", cfg.Memory.Embedding)
	}

	// Second call must be strictly idempotent (changed=false) and preserve all values after reload from disk.
	changed2, err := MigrateHostLocalServices(cfg, "mac-mini")
	if err != nil {
		t.Fatalf("second MigrateHostLocalServices: %v", err)
	}
	if changed2 {
		t.Fatal("expected second migration call to be a no-op (changed=false)")
	}
	reloaded, _, err := Load(dir, cfgPath)
	if err != nil {
		t.Fatalf("reload Load: %v", err)
	}
	if !reloaded.HostLocalServicesMigrated || reloaded.Node == nil || reloaded.Node.LocalASR == nil || reloaded.Node.LocalASR.BaseURL != "http://127.0.0.1:8787/v1" {
		t.Fatalf("expected persisted migration on reload, got %+v", reloaded.Node)
	}
}

func TestHostLocalASRAndEmbedIsolatedAcrossMultiHostSync(t *testing.T) {
	t.Parallel()
	macMini := &HubConfig{
		Node: &NodeConfig{
			ID:   "mac-mini",
			Name: "Mac mini",
			LocalASR: &HostLocalASRConfig{
				Enabled:        true,
				BaseURL:        "http://127.0.0.1:8787/v1",
				Model:          "mlx-whisper",
				IdleTimeoutSec: 360,
				MirrorURL:      "https://mirror-a.example",
			},
			LocalEmbed: &HostLocalEmbedConfig{
				Enabled:        true,
				BaseURL:        "http://127.0.0.1:11434/v1",
				Model:          "bge-m3",
				IdleTimeoutSec: 240,
			},
		},
		VoiceASR: &VoiceASRConfig{
			Provider:      VoiceASRProviderLocal,
			PreferredHost: "mac-mini",
			LocalModel:    DefaultVoiceLocalModel,
			UpdatedAt:     "2027-01-01T10:00:00Z",
		},
		BackgroundModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "http://127.0.0.1:11434/v1",
			Model:     "qwen-local",
			UpdatedAt: "2027-01-01T10:00:00Z",
		},
	}
	predator := &HubConfig{
		Node: &NodeConfig{
			ID:   "predator",
			Name: "Predator",
			LocalASR: &HostLocalASRConfig{
				Enabled:        true,
				BaseURL:        "http://127.0.0.1:9000/v1",
				Model:          "faster-whisper-cuda",
				IdleTimeoutSec: 900,
			},
		},
	}

	// Multi-round bidirectional sync must converge in 1 round with zero churn on rounds 2..4
	// and NEVER clobber either host's Node.LocalASR / Node.LocalEmbed or leak loopback BackgroundModel.
	for round := 1; round <= 4; round++ {
		resP, err := ApplyPortableWithOptions(predator, ExportPortableSettings(macMini, "mac-mini"), PortableApplyOptions{LocalHost: "predator", SkipDiskPersist: true})
		if err != nil {
			t.Fatalf("round %d mac->predator: %v", round, err)
		}
		resM, err := ApplyPortableWithOptions(macMini, ExportPortableSettings(predator, "predator"), PortableApplyOptions{LocalHost: "mac-mini", SkipDiskPersist: true})
		if err != nil {
			t.Fatalf("round %d predator->mac: %v", round, err)
		}
		if round == 1 && !resP.Changed {
			t.Fatal("round 1 expected predator changed")
		}
		if round >= 2 && (resP.Changed || resM.Changed) {
			t.Fatalf("round %d expected zero churn, got resP=%v resM=%v", round, resP.Changed, resM.Changed)
		}
	}

	if predator.Node.LocalASR.BaseURL != "http://127.0.0.1:9000/v1" || predator.Node.LocalASR.Model != "faster-whisper-cuda" {
		t.Fatalf("predator host-local ASR was overwritten: %+v", predator.Node.LocalASR)
	}
	if macMini.Node.LocalASR.BaseURL != "http://127.0.0.1:8787/v1" || macMini.Node.LocalASR.Model != "mlx-whisper" {
		t.Fatalf("mac-mini host-local ASR was overwritten: %+v", macMini.Node.LocalASR)
	}
	if predator.VoiceASR == nil || predator.VoiceASR.PreferredHost != "mac-mini" || predator.VoiceASR.Provider != VoiceASRProviderLocal {
		t.Fatalf("expected global VoiceASR synced to predator, got %+v", predator.VoiceASR)
	}
	if predator.BackgroundModel != nil && IsLoopbackURL(predator.BackgroundModel.BaseURL) {
		t.Fatalf("loopback BackgroundModel BaseURL leaked to predator: %+v", predator.BackgroundModel)
	}
	if macMini.BackgroundModel.BaseURL != "http://127.0.0.1:11434/v1" {
		t.Fatalf("mac-mini loopback BackgroundModel BaseURL lost: %+v", macMini.BackgroundModel)
	}
}
