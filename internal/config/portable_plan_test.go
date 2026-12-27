package config

import (
	"bot-hub/internal/project"
	"testing"
)

func TestPortableMergePlanPureAndEnvRefPreservation(t *testing.T) {
	t.Parallel()

	// Expanded in-memory HubConfig (secrets/env refs already resolved in memory).
	memCfg := &HubConfig{
		ProjectRoot:    t.TempDir(),
		DefaultHarness: "claude",
		DefaultModel:   "claude-sonnet-4",
		DefaultModels: map[string]string{
			"claude":   "claude-sonnet-4",
			"opencode": "gpt-5",
		},
		DesktopHarness:  "claude",
		DesktopModel:    "claude-sonnet-4",
		SubagentHarness: "claude",
		SubagentModel:   "claude-haiku",
		BackgroundModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://expanded-bg.example.com/v1",
			Model:     "expanded-bg-model",
			APIKey:    "sk-expanded-secret",
			UpdatedAt: "2026-12-20T00:00:00Z",
		},
		VoiceASR: &VoiceASRConfig{
			BaseURL:   "https://expanded-asr.example.com/v1",
			Model:     "whisper-1",
			APIKey:    "sk-asr-secret",
			UpdatedAt: "2026-12-20T00:00:00Z",
		},
		Memory: &MemoryConfig{
			UpdatedAt: "2026-12-20T00:00:00Z",
			Dream:     &MemoryDreamConfig{Model: "expanded-dream-model"},
			Embedding: &MemoryEmbedConfig{
				Enabled:        true,
				Provider:       "openai",
				BaseURL:        "https://expanded-embed.example.com/v1",
				Model:          "text-embedding-3-small",
				APIKey:         "sk-embed-secret",
				IdleTimeoutSec: 120,
				MirrorURL:      "https://local-mirror.example.com",
				UpdatedAt:      "2026-12-20T00:00:00Z",
			},
		},
		Mesh: &MeshConfig{
			ListenAddr:           ":4001",
			RelayAddr:            "relay.local:443",
			RelayToken:           "expanded-relay-secret",
			DeviceOrder:          []string{"mac"},
			DeviceOrderUpdatedAt: "2026-12-20T00:00:00Z",
		},
		CustomHarnesses: []CustomHarnessConfig{
			{
				ID:            "custom-a",
				Label:         "Custom A",
				Command:       "/usr/local/bin/custom",
				ConfigDirFlag: "--config-dir",
				ConfigDir:     "custom-dir",
				Env:           map[string]string{"API_KEY": "expanded-key"},
			},
		},
		CustomHarnessesUpdatedAt: "2026-12-20T00:00:00Z",
		Projects: []project.ProjectConfig{
			{
				ID:         "proj-1",
				Name:       "Old Project",
				RootCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Relay:      project.RelayConfig{Mode: project.RelayModeExternal, URL: "https://expanded-relay.example.com/repo.git"},
				Upstream:   &project.UpstreamConfig{URL: "https://expanded-upstream.example.com/repo.git"},
				UpdatedAt:  "2026-12-20T00:00:00Z",
			},
		},
		Bots: []BotConfig{
			{
				ID:              "alpha",
				Name:            "Alpha Old",
				Harness:         "claude",
				Model:           "claude-sonnet-4",
				SubagentHarness: "claude",
				SubagentModel:   "claude-haiku",
				Schedules: []ScheduleConfig{
					{
						ID:            "sched-1",
						Name:          "Morning",
						DailyAt:       "08:00",
						Prompt:        "old",
						Model:         "expanded-sched-model",
						WebhookSecret: "local-webhook-secret",
						WebhookURL:    "https://expanded-hook.example.com",
					},
				},
			},
		},
	}

	// Unexpanded raw on-disk HubConfig with ${ENV_VAR} placeholders.
	rawCfg := &HubConfig{
		DefaultHarness: "${LOCAL_DEFAULT_HARNESS}",
		DefaultModel:   "${LOCAL_DEFAULT_MODEL}",
		DefaultModels: map[string]string{
			"claude":   "${LOCAL_CLAUDE_MODEL}",
			"opencode": "gpt-5",
		},
		DesktopHarness:  "${LOCAL_DESK_HARNESS}",
		DesktopModel:    "${LOCAL_DESK_MODEL}",
		SubagentHarness: "${LOCAL_SUB_HARNESS}",
		SubagentModel:   "${LOCAL_SUB_MODEL}",
		BackgroundModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "${LOCAL_BG_BASE_URL}",
			Model:     "${LOCAL_BG_MODEL}",
			APIKey:    "${LOCAL_BG_API_KEY}",
			UpdatedAt: "2026-12-20T00:00:00Z",
		},
		VoiceASR: &VoiceASRConfig{
			BaseURL:   "${LOCAL_ASR_BASE_URL}",
			Model:     "${LOCAL_ASR_MODEL}",
			APIKey:    "${LOCAL_ASR_API_KEY}",
			UpdatedAt: "2026-12-20T00:00:00Z",
		},
		Memory: &MemoryConfig{
			UpdatedAt: "2026-12-20T00:00:00Z",
			Dream:     &MemoryDreamConfig{Model: "${LOCAL_DREAM_MODEL}"},
			Embedding: &MemoryEmbedConfig{
				Enabled:        true,
				Provider:       "openai",
				BaseURL:        "${LOCAL_EMBED_BASE_URL}",
				Model:          "${LOCAL_EMBED_MODEL}",
				APIKey:         "${LOCAL_EMBED_API_KEY}",
				IdleTimeoutSec: 120,
				MirrorURL:      "https://local-mirror.example.com",
				UpdatedAt:      "2026-12-20T00:00:00Z",
			},
		},
		Mesh: &MeshConfig{
			ListenAddr:           ":4001",
			RelayAddr:            "relay.local:443",
			RelayToken:           "${LOCAL_RELAY_TOKEN}",
			DeviceOrder:          []string{"mac"},
			DeviceOrderUpdatedAt: "2026-12-20T00:00:00Z",
		},
		CustomHarnesses: []CustomHarnessConfig{
			{
				ID:            "custom-a",
				Label:         "Custom A",
				Command:       "${LOCAL_CUSTOM_CMD}",
				ConfigDirFlag: "--config-dir",
				ConfigDir:     "${LOCAL_CUSTOM_DIR}",
				Env:           map[string]string{"API_KEY": "${LOCAL_CUSTOM_API_KEY}"},
			},
		},
		CustomHarnessesUpdatedAt: "2026-12-20T00:00:00Z",
		Projects: []project.ProjectConfig{
			{
				ID:         "proj-1",
				Name:       "Old Project",
				RootCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Relay:      project.RelayConfig{Mode: project.RelayModeExternal, URL: "${LOCAL_PROJECT_RELAY_URL}"},
				Upstream:   &project.UpstreamConfig{URL: "${LOCAL_PROJECT_UPSTREAM_URL}"},
				UpdatedAt:  "2026-12-20T00:00:00Z",
			},
		},
		Bots: []BotConfig{
			{
				ID:              "alpha",
				Name:            "Alpha Old",
				Harness:         "${LOCAL_BOT_HARNESS}",
				Model:           "${LOCAL_BOT_MODEL}",
				SubagentHarness: "${LOCAL_BOT_SUB_HARNESS}",
				SubagentModel:   "${LOCAL_BOT_SUB_MODEL}",
				Schedules: []ScheduleConfig{
					{
						ID:            "sched-1",
						Name:          "Morning",
						DailyAt:       "08:00",
						Prompt:        "old",
						Model:         "${LOCAL_SCHED_MODEL}",
						WebhookSecret: "${LOCAL_WEBHOOK_SECRET}",
						WebhookURL:    "${LOCAL_WEBHOOK_URL}",
					},
				},
			},
		},
	}

	remoteDefHarness := "agy"
	remoteDefModel := "gemini-4-neon-medium"
	remoteDefModels := map[string]string{"claude": "claude-opus-4", "opencode": "gpt-5.2"}
	remoteDeskH, remoteDeskM := "agy", "gemini-4-neon-low"
	remoteSubH, remoteSubM := "agy", "gemini-4-neon-low"
	remoteBotH, remoteBotM := "agy", "gemini-4-neon-high"
	remoteBotSubH, remoteBotSubM := "agy", "gemini-4-neon-low"
	remoteCustom := []CustomHarnessConfig{
		{
			ID:            "custom-a",
			Label:         "Custom A Updated",
			Command:       "/remote/bin/custom",
			ConfigDirFlag: "--config-dir",
			ConfigDir:     "remote-custom-dir",
			Env:           map[string]string{"API_KEY": "remote-plain"},
		},
	}
	bundle := PortableBundle{
		Version:                  1,
		SourceHost:               "peer-a",
		DefaultHarness:           &remoteDefHarness,
		DefaultHarnessUpdatedAt:  "2026-12-25T10:00:00Z",
		DefaultModel:             &remoteDefModel,
		DefaultModels:            &remoteDefModels,
		DefaultModelsUpdatedAt:   "2026-12-25T10:00:00Z",
		DesktopHarness:           &remoteDeskH,
		DesktopModel:             &remoteDeskM,
		DesktopWorkerUpdatedAt:   "2026-12-25T10:00:00Z",
		SubagentHarness:          &remoteSubH,
		SubagentModel:            &remoteSubM,
		SubagentWorkerUpdatedAt:  "2026-12-25T10:00:00Z",
		CustomHarnesses:          &remoteCustom,
		CustomHarnessesUpdatedAt: "2026-12-25T10:00:00Z",
		BackgroundModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://remote-bg.example.com/v1",
			Model:     "remote-bg-model",
			UpdatedAt: "2026-12-25T10:00:00Z",
		},
		VoiceASR: &VoiceASRConfig{
			BaseURL:   "https://remote-asr.example.com/v1",
			Model:     "whisper-large",
			UpdatedAt: "2026-12-25T10:00:00Z",
		},
		Memory: &PortableMemoryConfig{
			UpdatedAt: "2026-12-25T10:00:00Z",
			Dream:     &MemoryDreamConfig{Model: "remote-dream-model"},
			Embedding: &MemoryEmbedConfig{
				Enabled:   true,
				Provider:  "openai",
				BaseURL:   "https://remote-embed.example.com/v1",
				Model:     "text-embedding-3-large",
				UpdatedAt: "2026-12-25T10:00:00Z",
			},
		},
		MeshSchedule: &PortableMeshSchedule{
			DeviceOrder:     []string{"peer-a", "mac"},
			OnDemandDevices: []string{"nas"},
			UpdatedAt:       "2026-12-25T10:00:00Z",
		},
		Projects: []project.ProjectConfig{
			{
				ID:         "proj-1",
				Name:       "Updated Project",
				RootCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Relay:      project.RelayConfig{Mode: project.RelayModeExternal, URL: "https://remote-relay.example.com/repo.git"},
				Upstream:   &project.UpstreamConfig{URL: "https://remote-upstream.example.com/repo.git"},
				UpdatedAt:  "2026-12-25T10:00:00Z",
			},
		},
		Bots: []PortableBotConfig{
			{
				ID:              "alpha",
				Name:            "Alpha New",
				Harness:         &remoteBotH,
				Model:           &remoteBotM,
				SubagentHarness: &remoteBotSubH,
				SubagentModel:   &remoteBotSubM,
				UpdatedAt:       "2026-12-25T10:00:00Z",
				Schedules: []ScheduleConfig{
					{
						ID:         "sched-1",
						Name:       "Morning Updated",
						DailyAt:    "09:00",
						Prompt:     "new prompt",
						Model:      "remote-sched-model",
						WebhookURL: "https://remote-hook.example.com",
					},
				},
			},
		},
	}

	// 1. PlanPortableMerge must be pure (zero mutation to memCfg).
	plan, err := PlanPortableMerge(memCfg, bundle, PortableApplyOptions{LocalHost: "mac"})
	if err != nil {
		t.Fatalf("PlanPortableMerge: %v", err)
	}
	if !plan.Result.Changed {
		t.Fatalf("expected plan.Result.Changed = true")
	}
	if memCfg.DefaultHarness != "claude" || memCfg.Bots[0].Name != "Alpha Old" || memCfg.Projects[0].Name != "Old Project" {
		t.Fatalf("PlanPortableMerge mutated input cfg before ApplyToMemory")
	}

	// 2. ApplyToMemory applies planned changes in-memory.
	plan.ApplyToMemory(memCfg)
	if memCfg.DefaultHarness != "agy" || memCfg.Bots[0].Name != "Alpha New" || memCfg.Projects[0].Name != "Updated Project" {
		t.Fatalf("ApplyToMemory did not apply expected changes: harness=%q bot=%q proj=%q", memCfg.DefaultHarness, memCfg.Bots[0].Name, memCfg.Projects[0].Name)
	}

	// 3. ApplyToRaw applies the SAME plan to rawCfg while preserving every ${ENV_VAR} and local secret.
	if err := plan.ApplyToRaw(rawCfg); err != nil {
		t.Fatalf("ApplyToRaw: %v", err)
	}
	if rawCfg.DefaultHarness != "${LOCAL_DEFAULT_HARNESS}" {
		t.Fatalf("DefaultHarness env ref lost: %q", rawCfg.DefaultHarness)
	}
	if rawCfg.DefaultModel != "${LOCAL_DEFAULT_MODEL}" {
		t.Fatalf("DefaultModel env ref lost: %q", rawCfg.DefaultModel)
	}
	if rawCfg.DefaultModels["claude"] != "${LOCAL_CLAUDE_MODEL}" || rawCfg.DefaultModels["opencode"] != "gpt-5.2" {
		t.Fatalf("DefaultModels env ref preservation failed: %+v", rawCfg.DefaultModels)
	}
	if rawCfg.DesktopHarness != "${LOCAL_DESK_HARNESS}" || rawCfg.DesktopModel != "${LOCAL_DESK_MODEL}" {
		t.Fatalf("DesktopWorker env refs lost: %q / %q", rawCfg.DesktopHarness, rawCfg.DesktopModel)
	}
	if rawCfg.SubagentHarness != "${LOCAL_SUB_HARNESS}" || rawCfg.SubagentModel != "${LOCAL_SUB_MODEL}" {
		t.Fatalf("SubagentWorker env refs lost: %q / %q", rawCfg.SubagentHarness, rawCfg.SubagentModel)
	}
	if rawCfg.BackgroundModel.APIKey != "${LOCAL_BG_API_KEY}" || rawCfg.BackgroundModel.BaseURL != "${LOCAL_BG_BASE_URL}" || rawCfg.BackgroundModel.Model != "${LOCAL_BG_MODEL}" {
		t.Fatalf("BackgroundModel env refs lost: %+v", rawCfg.BackgroundModel)
	}
	if rawCfg.VoiceASR.APIKey != "${LOCAL_ASR_API_KEY}" || rawCfg.VoiceASR.BaseURL != "${LOCAL_ASR_BASE_URL}" || rawCfg.VoiceASR.Model != "${LOCAL_ASR_MODEL}" {
		t.Fatalf("VoiceASR env refs lost: %+v", rawCfg.VoiceASR)
	}
	if rawCfg.Memory.Dream.Model != "${LOCAL_DREAM_MODEL}" {
		t.Fatalf("Memory.Dream.Model env ref lost: %q", rawCfg.Memory.Dream.Model)
	}
	if rawCfg.Memory.Embedding.APIKey != "${LOCAL_EMBED_API_KEY}" || rawCfg.Memory.Embedding.BaseURL != "${LOCAL_EMBED_BASE_URL}" || rawCfg.Memory.Embedding.Model != "${LOCAL_EMBED_MODEL}" || rawCfg.Memory.Embedding.IdleTimeoutSec != 120 || rawCfg.Memory.Embedding.MirrorURL != "https://local-mirror.example.com" {
		t.Fatalf("Memory.Embedding env refs/local fields lost: %+v", rawCfg.Memory.Embedding)
	}
	if rawCfg.Mesh.RelayToken != "${LOCAL_RELAY_TOKEN}" || len(rawCfg.Mesh.DeviceOrder) != 2 {
		t.Fatalf("Mesh.RelayToken env ref lost or DeviceOrder not updated: %+v", rawCfg.Mesh)
	}
	if rawCfg.CustomHarnesses[0].Label != "Custom A Updated" || rawCfg.CustomHarnesses[0].Command != "${LOCAL_CUSTOM_CMD}" || rawCfg.CustomHarnesses[0].ConfigDir != "${LOCAL_CUSTOM_DIR}" || rawCfg.CustomHarnesses[0].Env["API_KEY"] != "${LOCAL_CUSTOM_API_KEY}" {
		t.Fatalf("CustomHarnesses env refs lost: %+v", rawCfg.CustomHarnesses[0])
	}
	if rawCfg.Projects[0].Name != "Updated Project" || rawCfg.Projects[0].Relay.URL != "${LOCAL_PROJECT_RELAY_URL}" || rawCfg.Projects[0].Upstream.URL != "${LOCAL_PROJECT_UPSTREAM_URL}" {
		t.Fatalf("Project env refs lost: %+v", rawCfg.Projects[0])
	}
	b := rawCfg.Bots[0]
	if b.Name != "Alpha New" || b.Harness != "${LOCAL_BOT_HARNESS}" || b.Model != "${LOCAL_BOT_MODEL}" || b.SubagentHarness != "${LOCAL_BOT_SUB_HARNESS}" || b.SubagentModel != "${LOCAL_BOT_SUB_MODEL}" {
		t.Fatalf("Bot env refs lost: %+v", b)
	}
	sc := b.Schedules[0]
	if sc.Name != "Morning Updated" || sc.WebhookSecret != "${LOCAL_WEBHOOK_SECRET}" || sc.WebhookURL != "${LOCAL_WEBHOOK_URL}" || sc.Model != "${LOCAL_SCHED_MODEL}" {
		t.Fatalf("Schedule env refs/secret lost: %+v", sc)
	}
}

func TestPortableMergePlanTombstoneAndRootCommitCollision(t *testing.T) {
	t.Parallel()

	cfg := &HubConfig{
		Bots: []BotConfig{
			{ID: "keep-newer", Name: "Keep Newer", Harness: "opencode"},
			{ID: "delete-older", Name: "Delete Older", Harness: "opencode"},
		},
		Projects: []project.ProjectConfig{
			{
				ID:         "repo-clash",
				Name:       "Local Repo",
				RootCommit: "1111111111111111111111111111111111111111",
				UpdatedAt:  "2026-12-20T00:00:00Z",
			},
			{
				ID:         "repo-del",
				Name:       "To Delete",
				RootCommit: "2222222222222222222222222222222222222222",
				UpdatedAt:  "2026-12-20T00:00:00Z",
			},
		},
	}

	bundle := PortableBundle{
		Version:    1,
		SourceHost: "peer-b",
		Bots: []PortableBotConfig{
			{ID: "keep-newer", Deleted: true, UpdatedAt: "2026-12-21T00:00:00Z"},
			{ID: "delete-older", Deleted: true, UpdatedAt: "2026-12-25T00:00:00Z"},
		},
		Projects: []project.ProjectConfig{
			{
				ID:         "repo-clash",
				Name:       "Remote Different Repo",
				RootCommit: "9999999999999999999999999999999999999999",
				UpdatedAt:  "2026-12-26T00:00:00Z",
			},
		},
		DeletedProjects: []PortableDeletedProject{
			{ID: "repo-del", DeletedAt: "2026-12-25T00:00:00Z", UpdatedBy: "peer-b"},
		},
	}

	opts := PortableApplyOptions{
		LocalHost: "local-a",
		LocalBotMeta: map[string]PortableBotMeta{
			"keep-newer":   {UpdatedAt: "2026-12-24T00:00:00Z"},
			"delete-older": {UpdatedAt: "2026-12-20T00:00:00Z"},
		},
	}

	plan, err := PlanPortableMerge(cfg, bundle, opts)
	if err != nil {
		t.Fatalf("PlanPortableMerge: %v", err)
	}
	if len(plan.Result.Deleted) != 1 || plan.Result.Deleted[0] != "delete-older" {
		t.Fatalf("expected only delete-older deleted, got %+v", plan.Result.Deleted)
	}
	if len(plan.Result.SkippedBots) != 1 || plan.Result.SkippedBots[0] != "keep-newer" {
		t.Fatalf("expected keep-newer skipped due to newer local timestamp, got %+v", plan.Result.SkippedBots)
	}
	if len(plan.Result.ProjectCollisions) != 1 || plan.Result.ProjectCollisions[0].ProjectID != "repo-clash" || plan.Result.ProjectCollisions[0].Reason != "root_commit_mismatch" {
		t.Fatalf("expected root_commit_mismatch collision on repo-clash, got %+v", plan.Result.ProjectCollisions)
	}

	plan.ApplyToMemory(cfg)
	if len(cfg.Bots) != 1 || cfg.Bots[0].ID != "keep-newer" {
		t.Fatalf("expected only keep-newer bot remaining, got %+v", cfg.Bots)
	}
	if len(cfg.Projects) != 1 || cfg.Projects[0].ID != "repo-clash" || cfg.Projects[0].Name != "Local Repo" {
		t.Fatalf("expected repo-clash preserved untouched and repo-del removed, got %+v", cfg.Projects)
	}

	// Verify MetaDelta captured both bot deletion and project deletion tombstones.
	var foundBotDel, foundProjDel bool
	for _, bd := range plan.MetaDelta.Bots {
		if bd.BotID == "delete-older" && bd.Deleted {
			foundBotDel = true
		}
	}
	for _, pd := range plan.MetaDelta.Projects {
		if pd.ProjectID == "repo-del" && pd.Deleted {
			foundProjDel = true
		}
	}
	if !foundBotDel || !foundProjDel {
		t.Fatalf("expected MetaDelta to include bot & project deletion tombstones, got %+v", plan.MetaDelta)
	}
}
