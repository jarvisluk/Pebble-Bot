package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateVoicePolishModelConfig(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		cfg     *BackgroundModelConfig
		wantErr string
	}{
		{name: "nil config", cfg: nil},
		{name: "empty config", cfg: &BackgroundModelConfig{}},
		{
			name: "valid harness",
			cfg:  &BackgroundModelConfig{Provider: BackgroundModelProviderHarness, Harness: "claude", Model: "haiku"},
		},
		{
			name: "valid openai https",
			cfg:  &BackgroundModelConfig{Provider: BackgroundModelProviderOpenAI, BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini"},
		},
		{
			name: "valid openai http localhost",
			cfg:  &BackgroundModelConfig{Provider: BackgroundModelProviderOpenAI, BaseURL: "http://127.0.0.1:8080/v1", Model: "qwen-turbo"},
		},
		{
			name: "valid envref baseUrl and model",
			cfg:  &BackgroundModelConfig{Provider: BackgroundModelProviderOpenAI, BaseURL: "${VP_BASE_URL}", Model: "${VP_MODEL}"},
		},
		{
			name:    "invalid provider",
			cfg:     &BackgroundModelConfig{Provider: "anthropic"},
			wantErr: "voicePolishModel provider",
		},
		{
			name:    "non-http baseUrl ftp",
			cfg:     &BackgroundModelConfig{Provider: BackgroundModelProviderOpenAI, BaseURL: "ftp://example.com/v1", Model: "gpt-4o-mini"},
			wantErr: "voicePolishModel baseUrl",
		},
		{
			name:    "non-http baseUrl file",
			cfg:     &BackgroundModelConfig{Provider: BackgroundModelProviderOpenAI, BaseURL: "file:///etc/passwd", Model: "gpt-4o-mini"},
			wantErr: "voicePolishModel baseUrl",
		},
		{
			name:    "baseUrl missing host",
			cfg:     &BackgroundModelConfig{Provider: BackgroundModelProviderOpenAI, BaseURL: "https:///v1", Model: "gpt-4o-mini"},
			wantErr: "voicePolishModel baseUrl",
		},
		{
			name:    "invalid model id with space",
			cfg:     &BackgroundModelConfig{Provider: BackgroundModelProviderOpenAI, BaseURL: "https://api.openai.com/v1", Model: "gpt 4o"},
			wantErr: "voicePolishModel model",
		},
		{
			name:    "invalid model id with control char",
			cfg:     &BackgroundModelConfig{Provider: BackgroundModelProviderHarness, Harness: "claude", Model: "hai\x00ku"},
			wantErr: "voicePolishModel model",
		},
		{
			name:    "invalid model id too long",
			cfg:     &BackgroundModelConfig{Provider: BackgroundModelProviderHarness, Harness: "claude", Model: strings.Repeat("a", 257)},
			wantErr: "voicePolishModel model",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateVoicePolishModelConfig(tc.cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
			if strings.Contains(err.Error(), "backgroundModel") {
				t.Fatalf("expected voicePolishModel prefix (not backgroundModel), got %q", err.Error())
			}
		})
	}
}

func TestVoicePolishModelPersistRoundTripAndEnvRef(t *testing.T) {
	// Not parallel because t.Setenv mutates process env.
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_VP_API_KEY", "sk-secret-from-env")

	rawJSON := `{
  "defaultHarness": "claude",
  "bots": [
    {"id": "assistant", "name": "Assistant", "workspace": "./workspaces/assistant", "harness": "claude"}
  ],
  "voicePolishModel": {
    "provider": "openai",
    "baseUrl": "https://api.openai.com/v1",
    "model": "gpt-4o-mini",
    "apiKey": "${TEST_VP_API_KEY}"
  }
}`
	if err := os.WriteFile(cfgPath, []byte(rawJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	// Raw env ref is detected before and after Load.
	if got := RawVoicePolishModelAPIKeyEnvRef(cfgPath); got != "${TEST_VP_API_KEY}" {
		t.Fatalf("expected RawVoicePolishModelAPIKeyEnvRef=${TEST_VP_API_KEY}, got %q", got)
	}

	loaded, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.VoicePolishModel == nil {
		t.Fatal("expected VoicePolishModel loaded, got nil")
	}
	if loaded.VoicePolishModel.Provider != BackgroundModelProviderOpenAI ||
		loaded.VoicePolishModel.BaseURL != "https://api.openai.com/v1" ||
		loaded.VoicePolishModel.Model != "gpt-4o-mini" ||
		loaded.VoicePolishModel.APIKey != "sk-secret-from-env" {
		t.Fatalf("unexpected loaded VoicePolishModel: %+v", loaded.VoicePolishModel)
	}

	// UpdateRaw round-trip preserves ${TEST_VP_API_KEY} on disk.
	if err := UpdateRaw(loaded, func(raw *HubConfig) error {
		raw.VoicePolishModel.Model = "qwen-turbo"
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw: %v", err)
	}
	disk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(disk), "${TEST_VP_API_KEY}") {
		t.Fatalf("expected ${TEST_VP_API_KEY} preserved on disk, got:\n%s", string(disk))
	}
	if strings.Contains(string(disk), "sk-secret-from-env") {
		t.Fatalf("expanded secret leaked to disk:\n%s", string(disk))
	}

	// Reload picks up new model and still resolves env ref.
	reloaded, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.VoicePolishModel == nil || reloaded.VoicePolishModel.Model != "qwen-turbo" || reloaded.VoicePolishModel.APIKey != "sk-secret-from-env" {
		t.Fatalf("unexpected reloaded VoicePolishModel: %+v", reloaded.VoicePolishModel)
	}
	if got := RawVoicePolishModelAPIKeyEnvRef(cfgPath); got != "${TEST_VP_API_KEY}" {
		t.Fatalf("expected env ref after reload, got %q", got)
	}

	// SaveLocal round-trip for a new config file with VoicePolishModel.
	saveDir := t.TempDir()
	savePath := filepath.Join(saveDir, "config", "bots.json")
	toSave := &HubConfig{
		ProjectRoot:    saveDir,
		ConfigPath:     savePath,
		DefaultHarness: "claude",
		Bots:           []BotConfig{{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(saveDir, "workspaces", "assistant"), Harness: "claude"}},
		VoicePolishModel: &BackgroundModelConfig{
			Provider: BackgroundModelProviderOpenAI,
			BaseURL:  "https://dashscope.aliyuncs.com/compatible-mode/v1",
			Model:    "qwen-turbo",
			APIKey:   "${VP_SAVE_REF}",
		},
	}
	written, err := SaveLocal(toSave)
	if err != nil {
		t.Fatalf("SaveLocal: %v", err)
	}
	if got := RawVoicePolishModelAPIKeyEnvRef(written); got != "${VP_SAVE_REF}" {
		t.Fatalf("expected RawVoicePolishModelAPIKeyEnvRef=${VP_SAVE_REF} after SaveLocal, got %q", got)
	}

	// Literal key does not report as env ref.
	literalPath := filepath.Join(saveDir, "literal.json")
	literalJSON := `{"defaultHarness":"claude","bots":[{"id":"assistant","name":"Assistant","workspace":"./w","harness":"claude"}],"voicePolishModel":{"provider":"openai","baseUrl":"https://api.openai.com/v1","model":"gpt-4o-mini","apiKey":"sk-literal"}}`
	if err := os.WriteFile(literalPath, []byte(literalJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := RawVoicePolishModelAPIKeyEnvRef(literalPath); got != "" {
		t.Fatalf("expected empty env ref for literal key, got %q", got)
	}
}

func TestVoicePolishModelPortableExportImport(t *testing.T) {
	t.Parallel()

	remote := &HubConfig{
		DefaultHarness: "claude",
		Bots:           []BotConfig{{ID: "assistant", Name: "Assistant", Harness: "claude"}},
		VoicePolishModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://dashscope.aliyuncs.com/compatible-mode/v1",
			Model:     "qwen-turbo",
			APIKey:    "sk-must-not-leak",
			UpdatedAt: "2026-12-24T12:00:00Z",
		},
	}

	bundle := ExportPortable(remote, "mac-mini")
	if bundle.VoicePolishModel == nil {
		t.Fatal("expected bundle.VoicePolishModel populated")
	}
	if bundle.VoicePolishModel.APIKey != "" {
		t.Fatalf("expected APIKey stripped on export, got %q", bundle.VoicePolishModel.APIKey)
	}
	bundleBytes, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bundleBytes), "sk-must-not-leak") {
		t.Fatalf("exported portable bundle leaked APIKey: %s", string(bundleBytes))
	}
	if bundle.VoicePolishModel.Provider != BackgroundModelProviderOpenAI ||
		bundle.VoicePolishModel.BaseURL != "https://dashscope.aliyuncs.com/compatible-mode/v1" ||
		bundle.VoicePolishModel.Model != "qwen-turbo" {
		t.Fatalf("unexpected exported VoicePolishModel: %+v", bundle.VoicePolishModel)
	}

	// ApplyPortable preserves local expanded key and applies newer remote model/baseUrl.
	local := &HubConfig{
		DefaultHarness: "claude",
		Bots:           []BotConfig{{ID: "assistant", Name: "Assistant", Harness: "claude"}},
		VoicePolishModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://old.example.com/v1",
			Model:     "old-model",
			APIKey:    "sk-local-expanded",
			UpdatedAt: "2026-12-24T10:00:00Z",
		},
	}
	res, err := ApplyPortableWithOptions(local, bundle, PortableApplyOptions{SkipDiskPersist: true, LocalHost: "macbook"})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions: %v", err)
	}
	if !res.Changed {
		t.Fatal("expected ApplyPortableWithOptions to report Changed=true")
	}
	if local.VoicePolishModel.Model != "qwen-turbo" ||
		local.VoicePolishModel.BaseURL != "https://dashscope.aliyuncs.com/compatible-mode/v1" {
		t.Fatalf("expected remote model/baseUrl applied, got %+v", local.VoicePolishModel)
	}
	if local.VoicePolishModel.APIKey != "sk-local-expanded" {
		t.Fatalf("expected local APIKey preserved, got %q", local.VoicePolishModel.APIKey)
	}

	// PortableMergePlan.ApplyToRaw preserves ${ENV} refs in apiKey, baseUrl, and model.
	raw := &HubConfig{
		DefaultHarness: "claude",
		Bots:           []BotConfig{{ID: "assistant", Name: "Assistant", Harness: "claude"}},
		VoicePolishModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "${LOCAL_VP_BASE_URL}",
			Model:     "${LOCAL_VP_MODEL}",
			APIKey:    "${LOCAL_VP_API_KEY}",
			UpdatedAt: "2026-12-24T10:00:00Z",
		},
	}
	plan, err := PlanPortableMerge(raw, bundle, PortableApplyOptions{LocalHost: "macbook"})
	if err != nil {
		t.Fatalf("PlanPortableMerge: %v", err)
	}
	if err := plan.ApplyToRaw(raw); err != nil {
		t.Fatalf("ApplyToRaw: %v", err)
	}
	if raw.VoicePolishModel.APIKey != "${LOCAL_VP_API_KEY}" {
		t.Fatalf("expected APIKey env ref preserved, got %q", raw.VoicePolishModel.APIKey)
	}
	if raw.VoicePolishModel.BaseURL != "${LOCAL_VP_BASE_URL}" {
		t.Fatalf("expected BaseURL env ref preserved, got %q", raw.VoicePolishModel.BaseURL)
	}
	if raw.VoicePolishModel.Model != "${LOCAL_VP_MODEL}" {
		t.Fatalf("expected Model env ref preserved, got %q", raw.VoicePolishModel.Model)
	}

	// PortableMergePlan.ApplyToRaw also preserves non-env-ref changes when local raw has only apiKey as env ref.
	rawKeyOnly := &HubConfig{
		DefaultHarness: "claude",
		Bots:           []BotConfig{{ID: "assistant", Name: "Assistant", Harness: "claude"}},
		VoicePolishModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://old.example.com/v1",
			Model:     "old-model",
			APIKey:    "${LOCAL_VP_API_KEY}",
			UpdatedAt: "2026-12-24T10:00:00Z",
		},
	}
	planKeyOnly, err := PlanPortableMerge(rawKeyOnly, bundle, PortableApplyOptions{LocalHost: "macbook"})
	if err != nil {
		t.Fatalf("PlanPortableMerge key-only: %v", err)
	}
	if err := planKeyOnly.ApplyToRaw(rawKeyOnly); err != nil {
		t.Fatalf("ApplyToRaw key-only: %v", err)
	}
	if rawKeyOnly.VoicePolishModel.APIKey != "${LOCAL_VP_API_KEY}" {
		t.Fatalf("expected APIKey env ref preserved, got %q", rawKeyOnly.VoicePolishModel.APIKey)
	}
	if rawKeyOnly.VoicePolishModel.Model != "qwen-turbo" || rawKeyOnly.VoicePolishModel.BaseURL != "https://dashscope.aliyuncs.com/compatible-mode/v1" {
		t.Fatalf("expected non-env-ref fields updated, got %+v", rawKeyOnly.VoicePolishModel)
	}
}
