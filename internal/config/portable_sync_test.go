package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPortableSyncQuotaAlertsPushCategoriesUIModeAPIKeyVaultRefAndMCP(t *testing.T) {
	t.Parallel()

	boolFalse := false
	boolTrue := true

	srcCfg := &HubConfig{
		Node: &NodeConfig{ID: "node-a"},
		QuotaAlerts: &QuotaAlertsConfig{
			Enabled:                true,
			WarnPercent:            25,
			CriticalPercent:        8,
			HysteresisPercent:      4,
			BurnFastPercentPerHour: 35,
			DailyCap:               12,
			ResetNotify:            true,
			ResetSoonMinutes:       30,
			ResetSoonOnlyWhenLow:   true,
			CriticalBypassDND:      true,
			QuietHoursEnabled:      true,
			QuietHoursStart:        "22:30",
			QuietHoursEnd:          "07:30",
			AccountAliases:         map[string]string{"codex:acct1": "Work"},
			UpdatedAt:              "2026-12-28T10:00:00.000000000Z",
			UpdatedBy:              "node-a",
		},
		Push: PushConfig{
			Categories: PushCategoriesConfig{
				Bot:                  &boolTrue,
				ApprovalsAndTakeover: &boolTrue,
				ProjectSync:          &boolFalse,
				Quota:                &boolFalse,
				SystemAndMesh:        &boolTrue,
			},
		},
		PushCategoriesUpdatedAt: "2026-12-28T10:00:00.000000000Z",
		PushCategoriesUpdatedBy: "node-a",
		UIMode: &UIModeConfig{
			Mode:       UIModeDeveloper,
			ChatDetail: ChatDetailDetailed,
			ChatFlags: map[string]bool{
				ChatFlagTools:        true,
				ChatFlagThinking:     true,
				ChatFlagSubagents:    true,
				ChatFlagUsageMetrics: true,
				ChatFlagContextCache: false,
				ChatFlagDevChips:     true,
			},
			ExplicitlyChosen: true,
			UpdatedAt:        "2026-12-28T10:00:00.000000000Z",
			UpdatedBy:        "node-a",
		},
		BackgroundModel: &BackgroundModelConfig{
			Provider:       BackgroundModelProviderOpenAI,
			BaseURL:        "https://api.example.com/v1",
			Model:          "gpt-4o-mini",
			APIKey:         "sk-plaintext-must-never-export",
			APIKeyVaultRef: "vault:vlt_bg_01",
			UpdatedAt:      "2026-12-28T10:00:00.000000000Z",
		},
		VoicePolishModel: &BackgroundModelConfig{
			Provider:       BackgroundModelProviderOpenAI,
			BaseURL:        "https://api.example.com/v1",
			Model:          "gpt-4o-mini",
			APIKey:         "sk-voice-polish-secret",
			APIKeyVaultRef: "vault:vlt_vp_01",
			UpdatedAt:      "2026-12-28T10:00:00.000000000Z",
		},
		VoiceASR: &VoiceASRConfig{
			BaseURL:        "https://asr.example.com/v1",
			Model:          "whisper-large-v3",
			APIKey:         "sk-asr-secret",
			APIKeyVaultRef: "vault:vlt_asr_01",
			UpdatedAt:      "2026-12-28T10:00:00.000000000Z",
		},
		Memory: &MemoryConfig{
			Embedding: &MemoryEmbedConfig{
				Enabled:        true,
				Provider:       MemoryEmbedProviderCustom,
				BaseURL:        "https://embed.example.com/v1",
				Model:          "text-embedding-3-small",
				APIKey:         "sk-embed-secret",
				APIKeyVaultRef: "vault:vlt_emb_01",
				UpdatedAt:      "2026-12-28T10:00:00.000000000Z",
			},
			UpdatedAt: "2026-12-28T10:00:00.000000000Z",
		},
		CustomHarnesses: []CustomHarnessConfig{
			{
				ID:      "my-acp",
				Label:   "My ACP",
				Command: "my-acp-bin",
				Env: map[string]string{
					"PUBLIC_FLAG": "1",
					"API_KEY":     "sk-custom-harness-secret",
				},
				EnvRefs: []string{"OPENAI_API_KEY"},
			},
		},
		CustomHarnessesUpdatedAt: "2026-12-28T10:00:00.000000000Z",
		MCPAllow:                 []string{"http:1111222233334444"},
		MCPDeny:                  []string{"stdio:aaaabbbbccccdddd"},
		MCPPolicyUpdatedAt:       "2026-12-28T10:00:00.000000000Z",
		Bots: []BotConfig{
			{
				ID:       "assistant",
				Name:     "Assistant",
				MCPAllow: []string{"http:1111222233334444"},
				MCPDeny:  []string{"legacy-srv"},
			},
		},
	}

	bundle := ExportPortable(srcCfg, "node-a")
	rawJSON, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal portable bundle: %v", err)
	}
	for _, secret := range []string{
		"sk-plaintext-must-never-export",
		"sk-voice-polish-secret",
		"sk-asr-secret",
		"sk-embed-secret",
		"sk-custom-harness-secret",
	} {
		if strings.Contains(string(rawJSON), secret) {
			t.Fatalf("portable bundle leaked secret %q", secret)
		}
	}

	// Verify destination node receives all 5 domains cleanly.
	dstCfg := &HubConfig{
		Node: &NodeConfig{ID: "node-b"},
		BackgroundModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://old.example.com/v1",
			Model:     "old-model",
			APIKey:    "sk-old-local-key",
			UpdatedAt: "2026-12-28T09:00:00.000000000Z",
		},
	}
	res, err := ApplyPortableWithOptions(dstCfg, bundle, PortableApplyOptions{LocalHost: "node-b", SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions: %v", err)
	}
	if !res.Changed {
		t.Fatal("expected changed=true on destination")
	}

	if dstCfg.QuotaAlerts == nil || !dstCfg.QuotaAlerts.Enabled || dstCfg.QuotaAlerts.WarnPercent != 25 || dstCfg.QuotaAlerts.AccountAliases["codex:acct1"] != "Work" {
		t.Fatalf("unexpected QuotaAlerts on dst: %+v", dstCfg.QuotaAlerts)
	}
	if dstCfg.Push.Categories.ProjectSync == nil || *dstCfg.Push.Categories.ProjectSync || dstCfg.Push.Categories.Quota == nil || *dstCfg.Push.Categories.Quota {
		t.Fatalf("unexpected Push.Categories on dst: %+v", dstCfg.Push.Categories)
	}
	if dstCfg.UIMode == nil || dstCfg.UIMode.ChatDetail != ChatDetailDetailed || !dstCfg.UIMode.ChatFlags[ChatFlagDevChips] || dstCfg.UIMode.ChatFlags[ChatFlagContextCache] {
		t.Fatalf("unexpected UIMode on dst: %+v", dstCfg.UIMode)
	}
	if dstCfg.BackgroundModel == nil || dstCfg.BackgroundModel.APIKeyVaultRef != "vault:vlt_bg_01" || dstCfg.BackgroundModel.APIKey != "" {
		t.Fatalf("expected BackgroundModel vault ref synced and old local plaintext cleared, got %+v", dstCfg.BackgroundModel)
	}
	if dstCfg.VoicePolishModel == nil || dstCfg.VoicePolishModel.APIKeyVaultRef != "vault:vlt_vp_01" || dstCfg.VoicePolishModel.APIKey != "" {
		t.Fatalf("unexpected VoicePolishModel on dst: %+v", dstCfg.VoicePolishModel)
	}
	if dstCfg.VoiceASR == nil || dstCfg.VoiceASR.APIKeyVaultRef != "vault:vlt_asr_01" || dstCfg.VoiceASR.APIKey != "" {
		t.Fatalf("unexpected VoiceASR on dst: %+v", dstCfg.VoiceASR)
	}
	if dstCfg.Memory == nil || dstCfg.Memory.Embedding == nil || dstCfg.Memory.Embedding.APIKeyVaultRef != "vault:vlt_emb_01" || dstCfg.Memory.Embedding.APIKey != "" {
		t.Fatalf("unexpected Memory.Embedding on dst: %+v", dstCfg.Memory)
	}
	if len(dstCfg.MCPAllow) != 1 || dstCfg.MCPAllow[0] != "http:1111222233334444" || len(dstCfg.MCPDeny) != 1 || dstCfg.MCPDeny[0] != "stdio:aaaabbbbccccdddd" {
		t.Fatalf("unexpected MCP policy on dst: allow=%v deny=%v", dstCfg.MCPAllow, dstCfg.MCPDeny)
	}
	if len(dstCfg.CustomHarnesses) != 1 || dstCfg.CustomHarnesses[0].Env["API_KEY"] != "" || dstCfg.CustomHarnesses[0].Env["PUBLIC_FLAG"] != "1" || len(dstCfg.CustomHarnesses[0].EnvRefs) != 1 {
		t.Fatalf("unexpected CustomHarnesses on dst: %+v", dstCfg.CustomHarnesses)
	}
	if len(dstCfg.Bots) != 1 || len(dstCfg.Bots[0].MCPDeny) != 1 || dstCfg.Bots[0].MCPDeny[0] != "legacy-srv" {
		t.Fatalf("unexpected bot MCP policy on dst: %+v", dstCfg.Bots)
	}

	// Verify older/empty timestamp remote bundle CANNOT regress dstCfg.
	staleBundle := ExportPortable(&HubConfig{
		QuotaAlerts: &QuotaAlertsConfig{
			Enabled:                false,
			WarnPercent:            50,
			CriticalPercent:        10,
			HysteresisPercent:      5,
			BurnFastPercentPerHour: 30,
			DailyCap:               10,
			QuietHoursStart:        "23:00",
			QuietHoursEnd:          "08:00",
			UpdatedAt:              "2026-12-28T08:00:00.000000000Z",
		},
		UIMode: &UIModeConfig{
			Mode:       UIModeFocus,
			ChatDetail: ChatDetailMinimal,
			UpdatedAt:  "", // empty timestamp must never overwrite valid timestamp
		},
		MCPDeny:            nil,
		MCPPolicyUpdatedAt: "2026-12-28T08:00:00.000000000Z",
	}, "node-c")
	resStale, err := ApplyPortableWithOptions(dstCfg, staleBundle, PortableApplyOptions{LocalHost: "node-b", SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions stale: %v", err)
	}
	if resStale.Changed {
		t.Fatal("expected stale bundle not to overwrite newer fields")
	}
	if dstCfg.UIMode.ChatDetail != ChatDetailDetailed || !dstCfg.QuotaAlerts.Enabled || len(dstCfg.MCPDeny) != 1 {
		t.Fatalf("stale bundle regressed state: ui=%+v qa=%+v deny=%v", dstCfg.UIMode, dstCfg.QuotaAlerts, dstCfg.MCPDeny)
	}

	// Verify newer bundle clearing MCPDeny propagates empty list properly.
	clearMCPBundle := ExportPortable(&HubConfig{
		MCPAllow:           nil,
		MCPDeny:            nil,
		MCPPolicyUpdatedAt: "2026-12-28T11:00:00.000000000Z",
	}, "node-a")
	resClear, err := ApplyPortableWithOptions(dstCfg, clearMCPBundle, PortableApplyOptions{LocalHost: "node-b", SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions clear mcp: %v", err)
	}
	if !resClear.Changed || len(dstCfg.MCPDeny) != 0 || len(dstCfg.MCPAllow) != 0 {
		t.Fatalf("expected MCP policy cleared, changed=%v allow=%v deny=%v", resClear.Changed, dstCfg.MCPAllow, dstCfg.MCPDeny)
	}

	// Verify snapshot sanitization includes all new fields and zero secrets.
	snap := SanitizePortableBundleForSnapshot(bundle)
	if snap.VoicePolishModel == nil || snap.VoicePolishModel.APIKeyVaultRef != "vault:vlt_vp_01" || snap.VoicePolishModel.APIKey != "" {
		t.Fatalf("snapshot missing VoicePolishModel: %+v", snap.VoicePolishModel)
	}
	if snap.VoiceASR == nil || snap.VoiceASR.APIKeyVaultRef != "vault:vlt_asr_01" || snap.VoiceASR.APIKey != "" {
		t.Fatalf("snapshot missing VoiceASR: %+v", snap.VoiceASR)
	}
	if snap.UIMode == nil || snap.UIMode.ChatDetail != ChatDetailDetailed || !snap.UIMode.ChatFlags[ChatFlagDevChips] {
		t.Fatalf("snapshot missing UIMode ChatDetail/ChatFlags: %+v", snap.UIMode)
	}
	if snap.QuotaAlerts == nil || !snap.QuotaAlerts.Enabled || snap.QuotaAlerts.UpdatedAt != "" {
		t.Fatalf("snapshot QuotaAlerts invalid: %+v", snap.QuotaAlerts)
	}
	if snap.PushCategories == nil || *snap.PushCategories.Quota {
		t.Fatalf("snapshot PushCategories invalid: %+v", snap.PushCategories)
	}
	if len(snap.MCPDeny) != 1 || snap.MCPDeny[0] != "stdio:aaaabbbbccccdddd" {
		t.Fatalf("snapshot MCPDeny invalid: %v", snap.MCPDeny)
	}
}

func TestPortableApplyToRawPreservesEnvRefAPIKeyWhenVaultRefSynced(t *testing.T) {
	t.Parallel()

	local := &HubConfig{
		BackgroundModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://api.example.com/v1",
			Model:     "old",
			APIKey:    "sk-expanded-from-env",
			UpdatedAt: "2026-12-28T09:00:00.000000000Z",
		},
	}
	raw := &HubConfig{
		BackgroundModel: &BackgroundModelConfig{
			Provider:  BackgroundModelProviderOpenAI,
			BaseURL:   "https://api.example.com/v1",
			Model:     "old",
			APIKey:    "${LOCAL_OPENAI_KEY}",
			UpdatedAt: "2026-12-28T09:00:00.000000000Z",
		},
	}
	remote := ExportPortable(&HubConfig{
		BackgroundModel: &BackgroundModelConfig{
			Provider:       BackgroundModelProviderOpenAI,
			BaseURL:        "https://api.example.com/v1",
			Model:          "gpt-4o-mini",
			APIKeyVaultRef: "vault:vlt_bg_02",
			UpdatedAt:      "2026-12-28T10:00:00.000000000Z",
		},
	}, "node-a")
	plan, err := PlanPortableMerge(local, remote, PortableApplyOptions{LocalHost: "node-b", SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("PlanPortableMerge: %v", err)
	}
	if err := plan.ApplyToRaw(raw); err != nil {
		t.Fatalf("ApplyToRaw: %v", err)
	}
	if raw.BackgroundModel.APIKey != "${LOCAL_OPENAI_KEY}" {
		t.Fatalf("expected local ${ENV} placeholder preserved on disk, got %q", raw.BackgroundModel.APIKey)
	}
	if raw.BackgroundModel.APIKeyVaultRef != "vault:vlt_bg_02" {
		t.Fatalf("expected APIKeyVaultRef written on disk, got %q", raw.BackgroundModel.APIKeyVaultRef)
	}
}
