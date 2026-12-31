package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateVoiceASRConfig(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		cfg     *VoiceASRConfig
		wantErr bool
	}{
		{name: "nil config", cfg: nil},
		{name: "empty config", cfg: &VoiceASRConfig{}},
		{
			name: "local baseUrl without model or key",
			cfg:  &VoiceASRConfig{BaseURL: "http://127.0.0.1:8000"},
		},
		{
			name: "full endpoint with model",
			cfg:  &VoiceASRConfig{BaseURL: "http://127.0.0.1:8000/v1/audio/transcriptions", Model: "large-v3"},
		},
		{
			name: "cloud https with model",
			cfg:  &VoiceASRConfig{BaseURL: "https://api.siliconflow.cn/v1", Model: "FunAudioLLM/SenseVoiceSmall"},
		},
		{
			name: "env refs allowed",
			cfg:  &VoiceASRConfig{BaseURL: "${ASR_BASE_URL}", Model: "${ASR_MODEL}"},
		},
		{
			name:    "invalid scheme ftp",
			cfg:     &VoiceASRConfig{BaseURL: "ftp://example.com/v1"},
			wantErr: true,
		},
		{
			name:    "invalid scheme file",
			cfg:     &VoiceASRConfig{BaseURL: "file:///etc/passwd"},
			wantErr: true,
		},
		{
			name:    "missing host",
			cfg:     &VoiceASRConfig{BaseURL: "https:///v1"},
			wantErr: true,
		},
		{
			name:    "model with spaces",
			cfg:     &VoiceASRConfig{BaseURL: "https://api.openai.com/v1", Model: "whisper 1"},
			wantErr: true,
		},
		{
			name:    "model too long",
			cfg:     &VoiceASRConfig{BaseURL: "https://api.openai.com/v1", Model: strings.Repeat("a", 257)},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateVoiceASRConfig(tc.cfg)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %+v, got nil", tc.cfg)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %+v: %v", tc.cfg, err)
			}
		})
	}
}

func TestVoiceASRPersistRoundTripAndEnvRef(t *testing.T) {
	t.Setenv("TEST_ASR_API_KEY", "sk-asr-env-secret")
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	rawJSON := `{
  "defaultHarness": "opencode",
  "voiceAsr": {
    "baseUrl": "https://api.openai.com/v1",
    "model": "whisper-1",
    "apiKey": "${TEST_ASR_API_KEY}"
  },
  "bots": [
    {"id": "assistant", "name": "Assistant", "workspace": ".", "harness": "opencode"}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(rawJSON), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if got := RawVoiceASRAPIKeyEnvRef(cfgPath); got != "${TEST_ASR_API_KEY}" {
		t.Fatalf("expected RawVoiceASRAPIKeyEnvRef=${TEST_ASR_API_KEY}, got %q", got)
	}

	loaded, _, err := Load(dir, cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.VoiceASR == nil {
		t.Fatal("expected VoiceASR loaded, got nil")
	}
	if loaded.VoiceASR.BaseURL != "https://api.openai.com/v1" ||
		loaded.VoiceASR.Model != "whisper-1" ||
		loaded.VoiceASR.APIKey != "sk-asr-env-secret" {
		t.Fatalf("unexpected loaded VoiceASR: %+v", loaded.VoiceASR)
	}

	if err := UpdateRaw(loaded, func(raw *HubConfig) error {
		raw.VoiceASR.Model = "large-v3"
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw: %v", err)
	}

	if got := RawVoiceASRAPIKeyEnvRef(cfgPath); got != "${TEST_ASR_API_KEY}" {
		t.Fatalf("expected env ref preserved on disk, got %q", got)
	}
}

func TestVoiceASRPortableExportImport(t *testing.T) {
	t.Parallel()
	// 1. Public HTTPS endpoint syncs baseUrl and model normally (APIKey stripped).
	src := &HubConfig{
		VoiceASR: &VoiceASRConfig{
			BaseURL:   "https://asr.example.com/v1",
			Model:     "large-v3",
			APIKey:    "sk-must-never-export",
			UpdatedAt: "2026-12-25T10:00:00Z",
		},
	}
	bundle := ExportPortableSettings(src, "host-a")
	if bundle.VoiceASR == nil {
		t.Fatal("expected bundle.VoiceASR populated")
	}
	if bundle.VoiceASR.APIKey != "" {
		t.Fatalf("expected APIKey stripped on export, got %q", bundle.VoiceASR.APIKey)
	}
	if bundle.VoiceASR.BaseURL != "https://asr.example.com/v1" || bundle.VoiceASR.Model != "large-v3" || bundle.VoiceASR.OwnerHostID != "" {
		t.Fatalf("unexpected exported VoiceASR: %+v", bundle.VoiceASR)
	}

	local := &HubConfig{
		VoiceASR: &VoiceASRConfig{
			BaseURL:   "https://old.example.com/v1",
			Model:     "old-model",
			APIKey:    "sk-local-keep",
			UpdatedAt: "2026-12-25T09:00:00Z",
		},
	}
	res, err := ApplyPortableWithOptions(local, bundle, PortableApplyOptions{LocalHost: "host-b", SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions: %v", err)
	}
	if !res.Changed {
		t.Fatal("expected res.Changed=true")
	}
	if local.VoiceASR.BaseURL != "https://asr.example.com/v1" || local.VoiceASR.Model != "large-v3" {
		t.Fatalf("expected remote baseUrl/model applied, got %+v", local.VoiceASR)
	}
	if local.VoiceASR.APIKey != "sk-local-keep" {
		t.Fatalf("expected local APIKey preserved, got %q", local.VoiceASR.APIKey)
	}
}

func TestVoiceASRAndEmbedLoopbackNeverSyncRawAndConverge(t *testing.T) {
	t.Parallel()
	hostA := &HubConfig{
		VoiceASR: &VoiceASRConfig{
			Provider:  VoiceASRProviderCustom,
			BaseURL:   "http://127.0.0.1:8000/v1",
			Model:     "large-v3",
			UpdatedAt: "2026-12-30T10:00:00Z",
		},
		Memory: &MemoryConfig{
			Embedding: &MemoryEmbedConfig{
				Enabled:   true,
				Provider:  MemoryEmbedProviderCustom,
				BaseURL:   "http://localhost:11434/v1",
				Model:     "nomic-embed-text",
				UpdatedAt: "2026-12-30T10:00:00Z",
			},
		},
		VoicePrefs: &VoicePrefsConfig{
			Language:         "zh",
			CustomVocabulary: []string{"Pebble", "Whisper"},
			UpdatedAt:        "2026-12-30T10:00:00Z",
		},
	}
	bundleA := ExportPortableSettings(hostA, "host-a")
	if bundleA.VoiceASR.BaseURL != "" {
		t.Fatalf("loopback VoiceASR baseUrl must NEVER be exported, got %q", bundleA.VoiceASR.BaseURL)
	}
	if bundleA.VoiceASR.OwnerHostID != "host-a" {
		t.Fatalf("expected OwnerHostID=host-a, got %q", bundleA.VoiceASR.OwnerHostID)
	}
	if bundleA.Memory == nil || bundleA.Memory.Embedding == nil || bundleA.Memory.Embedding.BaseURL != "" || bundleA.Memory.Embedding.OwnerHostID != "host-a" {
		t.Fatalf("loopback MemoryEmbed baseUrl must NEVER be exported, got %+v", bundleA.Memory)
	}
	if bundleA.VoicePrefs == nil || bundleA.VoicePrefs.Language != "zh" || len(bundleA.VoicePrefs.CustomVocabulary) != 2 {
		t.Fatalf("expected VoicePrefs exported, got %+v", bundleA.VoicePrefs)
	}

	hostB := &HubConfig{}
	// Multi-round bidirectional sync must converge in 1 round with zero churn on rounds 2..4.
	for round := 1; round <= 4; round++ {
		resB, err := ApplyPortableWithOptions(hostB, ExportPortableSettings(hostA, "host-a"), PortableApplyOptions{LocalHost: "host-b", SkipDiskPersist: true})
		if err != nil {
			t.Fatalf("round %d apply A->B: %v", round, err)
		}
		resA, err := ApplyPortableWithOptions(hostA, ExportPortableSettings(hostB, "host-b"), PortableApplyOptions{LocalHost: "host-a", SkipDiskPersist: true})
		if err != nil {
			t.Fatalf("round %d apply B->A: %v", round, err)
		}
		if round == 1 && !resB.Changed {
			t.Fatal("round 1 expected hostB changed")
		}
		if round >= 2 && (resB.Changed || resA.Changed) {
			t.Fatalf("round %d expected convergence (no changes), got resA=%v resB=%v", round, resA.Changed, resB.Changed)
		}
	}
	if hostB.VoiceASR.BaseURL != "" || hostB.VoiceASR.OwnerHostID != "host-a" || !hostB.VoiceASR.IsConfigured() {
		t.Fatalf("hostB should route via owner host-a without raw localhost: %+v", hostB.VoiceASR)
	}
	if hostA.VoiceASR.BaseURL != "http://127.0.0.1:8000/v1" {
		t.Fatalf("hostA must preserve its local loopback BaseURL, got %q", hostA.VoiceASR.BaseURL)
	}
	if hostB.Memory.Embedding.BaseURL != "" || hostB.Memory.Embedding.OwnerHostID != "host-a" {
		t.Fatalf("hostB embedding should route via owner host-a without raw localhost: %+v", hostB.Memory.Embedding)
	}
	if hostA.Memory.Embedding.BaseURL != "http://localhost:11434/v1" {
		t.Fatalf("hostA must preserve its local loopback embedding BaseURL, got %q", hostA.Memory.Embedding.BaseURL)
	}

	// Heterogeneous legacy node sending raw localhost without OwnerHostID must also converge cleanly.
	legacyBundle := PortableBundle{
		Version:      1,
		SettingsOnly: true,
		SourceHost:   "legacy-host",
		VoiceASR: &VoiceASRConfig{
			BaseURL:   "http://127.0.0.1:8888/v1",
			Model:     "faster-whisper",
			UpdatedAt: "2026-12-30T11:00:00Z",
		},
		Memory: &PortableMemoryConfig{
			Embedding: &MemoryEmbedConfig{
				Enabled:   true,
				Provider:  MemoryEmbedProviderCustom,
				BaseURL:   "http://[::1]:11434/v1",
				Model:     "bge-m3",
				UpdatedAt: "2026-12-30T11:00:00Z",
			},
		},
	}
	for round := 1; round <= 3; round++ {
		res, err := ApplyPortableWithOptions(hostB, legacyBundle, PortableApplyOptions{LocalHost: "host-b", SkipDiskPersist: true})
		if err != nil {
			t.Fatalf("legacy round %d: %v", round, err)
		}
		if round == 1 && !res.Changed {
			t.Fatal("legacy round 1 expected change")
		}
		if round >= 2 && res.Changed {
			t.Fatalf("legacy round %d expected zero churn", round)
		}
	}
	if hostB.VoiceASR.BaseURL != "" || hostB.VoiceASR.OwnerHostID != "legacy-host" {
		t.Fatalf("expected legacy loopback stripped & attributed to legacy-host, got %+v", hostB.VoiceASR)
	}
	if hostB.Memory.Embedding.BaseURL != "" || hostB.Memory.Embedding.OwnerHostID != "legacy-host" {
		t.Fatalf("expected legacy embed loopback stripped & attributed to legacy-host, got %+v", hostB.Memory.Embedding)
	}
}
