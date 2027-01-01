package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"testing"
	"time"
)

func TestQuotaAlertsAndPushCategoriesAndUIModeSyncAcrossNodes(t *testing.T) {
	t.Parallel()

	hubFollower, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "follower-host", Name: "Follower"}
	})
	hubLeader, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-host", Name: "Leader"}
	})
	hubLeader.push = push.NewManager(hubLeader.Config(), hubLeader.Store())

	// 1. Non-leader edits QuotaAlertsConfig -> exports settings bundle -> Leader applies and immediately sees it.
	qa := state.DefaultQuotaAlertsConfig()
	qa.Enabled = true
	qa.WarnPercent = 30
	qa.CriticalPercent = 10
	qa.DailyCap = 7
	qa.AccountAliases = map[string]string{"codex:u1": "Primary"}
	if err := hubFollower.SetQuotaAlertsConfig(qa); err != nil {
		t.Fatalf("follower SetQuotaAlertsConfig: %v", err)
	}

	// 2. Non-leader disables PushCategories.Quota and ProjectSync.
	if _, err := hubFollower.SetPushCategories(PushCategoriesView{
		Bot:                  true,
		ApprovalsAndTakeover: true,
		ProjectSync:          false,
		Quota:                false,
		SystemAndMesh:        true,
	}); err != nil {
		t.Fatalf("follower SetPushCategories: %v", err)
	}

	// 3. Non-leader sets UIMode with ChatDetail + ChatFlags.
	if err := hubFollower.SetUIMode(&config.UIModeConfig{
		Mode:             config.UIModeDeveloper,
		ChatDetail:       config.ChatDetailDetailed,
		ChatFlags:        map[string]bool{config.ChatFlagTools: true, config.ChatFlagThinking: true, config.ChatFlagDevChips: true},
		ExplicitlyChosen: true,
	}); err != nil {
		t.Fatalf("follower SetUIMode: %v", err)
	}

	// 4. Non-leader disables an external MCP endpoint.
	if err := hubFollower.SetGlobalMCPServerEnabled("http:0123456789abcdef", false); err != nil {
		t.Fatalf("follower SetGlobalMCPServerEnabled: %v", err)
	}

	// Export settings-only bundle (fast path used by notifyLocalSettingsSync) and apply on leader.
	settingsBundle := hubFollower.ExportPortableSettingsBundle("follower-host")
	changed, _, _, _, err := hubLeader.ApplyPortableBundle(settingsBundle)
	if err != nil {
		t.Fatalf("leader ApplyPortableBundle: %v", err)
	}
	if !changed {
		t.Fatal("expected leader portable bundle apply to report changed=true")
	}

	gotQA := hubLeader.GetQuotaAlertsConfig()
	if !gotQA.Enabled || gotQA.WarnPercent != 30 || gotQA.CriticalPercent != 10 || gotQA.DailyCap != 7 || gotQA.AccountAliases["codex:u1"] != "Primary" {
		t.Fatalf("leader did not receive synced QuotaAlertsConfig: %+v", gotQA)
	}
	gotPush := hubLeader.GetPushCategories()
	if gotPush.Quota || gotPush.ProjectSync || !gotPush.Bot || !gotPush.ApprovalsAndTakeover || !gotPush.SystemAndMesh {
		t.Fatalf("leader did not receive synced PushCategories: %+v", gotPush)
	}
	gotUI := hubLeader.UIMode()
	if gotUI == nil || gotUI.ChatDetail != config.ChatDetailDetailed || !gotUI.ChatFlags[config.ChatFlagDevChips] {
		t.Fatalf("leader did not preserve UIMode ChatDetail/ChatFlags: %+v", gotUI)
	}
	_, gotDeny := hubLeader.GlobalMCPPolicy()
	if len(gotDeny) != 1 || gotDeny[0] != "http:0123456789abcdef" {
		t.Fatalf("leader did not receive synced MCPDeny: %v", gotDeny)
	}
}

func TestQuotaAlertStateEventLogFailoverPreventsDuplicateAlert(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-a"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-b"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	now := time.Now().UTC()
	st := state.QuotaAlertState{
		AccountKey:       "codex:acct-1",
		HarnessID:        "codex",
		BucketID:         "5h",
		CycleKey:         "2026-12-28T15:00:00Z",
		LastLevel:        "warn",
		LastRemainingPct: 18,
		WarnSentAt:       formatFixedUTCString(now),
		LastObservedAt:   formatFixedUTCString(now),
		UpdatedAt:        formatFixedUTCString(now),
	}
	hubA.publishMeshQuotaAlertState(st)

	// Replicate eventlog events from A to B.
	evLogA, evLogB := hubA.EventLog(), hubB.EventLog()
	if evLogA == nil || evLogB == nil {
		t.Fatal("expected event logs on both mesh hubs")
	}
	evs, err := evLogA.QueryStream(ctx, meshQuotaAlertStateStreamID, eventlog.HLC{}, 0)
	if err != nil || len(evs) == 0 {
		t.Fatalf("expected published mesh:quota_alert_state event, got len=%d err=%v", len(evs), err)
	}
	for _, ev := range evs {
		if _, err := evLogB.Append(ctx, ev); err != nil {
			t.Fatalf("Append on hubB: %v", err)
		}
	}

	hubB.SyncMeshQuotaAlertState(ctx)

	got, err := hubB.Store().GetQuotaAlertState("codex:acct-1", "5h")
	if err != nil || got == nil {
		t.Fatalf("expected hubB to sync quota alert state, got=%+v err=%v", got, err)
	}
	if got.LastLevel != "warn" || got.WarnSentAt == "" {
		t.Fatalf("unexpected synced alert state on hubB: %+v", got)
	}
	// Evaluating the same 17% remaining sample on new Leader B must NOT emit another warn alert!
	qaCfg := state.DefaultQuotaAlertsConfig()
	qaCfg.Enabled = true
	_, events := EvaluateQuotaBucketAlert(qaCfg, got, QuotaAlertSample{
		AccountKey:       "codex:acct-1",
		DisplayLabel:     "Codex",
		HarnessID:        "codex",
		HarnessLabel:     "Codex",
		BucketID:         "5h",
		BucketLabel:      "5h",
		RemainingPercent: 17,
		HasRemaining:     true,
		ResetAt:          "2026-12-28T15:00:00Z",
	}, now.Add(time.Minute))
	for _, ev := range events {
		if ev.Kind == "quota_warn" {
			t.Fatalf("leader failover emitted duplicate quota_warn event: %+v", ev)
		}
	}
}

func TestQuotaAlertDispatchMeshMultiRoundAndHeterogeneousConvergence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	meshEnabled := true
	hubNewA, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-new-a"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubNewB, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-new-b"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubOld, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "peer-old"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	day := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	dayStart := formatFixedUTCString(day.UTC().Truncate(24 * time.Hour))

	// New Leader A sends 2 dispatches for the SAME bucket and publishes state + dispatches.
	hubNewA.publishMeshQuotaAlertState(state.QuotaAlertState{
		AccountKey:       "acct:codex:id:0123456789abcdef",
		HarnessID:        "codex",
		BucketID:         "codex-primary-5h",
		CycleKey:         "acct:codex:id:0123456789abcdef:codex-primary-5h:c2",
		LastLevel:        quotaLevelOK,
		LastRemainingPct: 100,
		ResetSentAt:      formatFixedUTCString(day.Add(10 * time.Minute)),
		ResetSentCycle:   "c1",
		LastObservedAt:   formatFixedUTCString(day.Add(10 * time.Minute)),
		UpdatedAt:        formatFixedUTCString(day.Add(10 * time.Minute)),
	})
	for i, suffix := range []string{"c0:reset", "c1:reset"} {
		d := state.QuotaAlertDispatch{
			DispatchKey: "acct:codex:id:0123456789abcdef:codex-primary-5h:" + suffix,
			AccountKey:  "acct:codex:id:0123456789abcdef",
			HarnessID:   "codex",
			BucketID:    "codex-primary-5h",
			Kind:        "quota_reset",
			SentAt:      formatFixedUTCString(day.Add(time.Duration(i*10) * time.Minute)),
		}
		if err := hubNewA.Store().RecordQuotaAlertDispatch(d); err != nil {
			t.Fatalf("RecordQuotaAlertDispatch A[%d]: %v", i, err)
		}
		hubNewA.publishMeshQuotaAlertDispatch(d)
	}

	// Simulate 3 consecutive reconciliation rounds between New A <-> New B and New A -> Old peer.
	evLogA, evLogB, evLogOld := hubNewA.EventLog(), hubNewB.EventLog(), hubOld.EventLog()
	var cursorB, cursorOld eventlog.HLC
	for round := 1; round <= 3; round++ {
		// Replicate A -> B
		evsForB, err := evLogA.QueryStream(ctx, meshQuotaAlertStateStreamID, cursorB, 0)
		if err != nil {
			t.Fatalf("round %d QueryStream A->B: %v", round, err)
		}
		if round >= 2 && len(evsForB) != 0 {
			t.Fatalf("round %d expected 0 delta events A->B after convergence, got %d", round, len(evsForB))
		}
		for _, ev := range evsForB {
			if _, err := evLogB.Append(ctx, ev); err != nil {
				t.Fatalf("round %d Append B: %v", round, err)
			}
			if ev.HLC.Compare(cursorB) > 0 {
				cursorB = ev.HLC
			}
		}
		hubNewB.SyncMeshQuotaAlertState(ctx)

		// Heterogeneous simulation: Old peer stores events, advances HLC, ignores unknown dispatch kind.
		evsForOld, err := evLogA.QueryStream(ctx, meshQuotaAlertStateStreamID, cursorOld, 0)
		if err != nil {
			t.Fatalf("round %d QueryStream A->Old: %v", round, err)
		}
		if round >= 2 && len(evsForOld) != 0 {
			t.Fatalf("round %d expected 0 delta events A->Old after convergence, got %d", round, len(evsForOld))
		}
		for _, ev := range evsForOld {
			if _, err := evLogOld.Append(ctx, ev); err != nil {
				t.Fatalf("round %d Append Old: %v", round, err)
			}
			if ev.HLC.Compare(cursorOld) > 0 {
				cursorOld = ev.HLC
			}
		}
	}

	// Verify New Leader B converged to exact dispatch count = 2 (no double counting across 3 rounds).
	cntB, err := hubNewB.Store().CountQuotaAlertsSentSince(dayStart)
	if err != nil || cntB != 2 {
		t.Fatalf("expected hubNewB CountQuotaAlertsSentSince=2 after 3 rounds, got cnt=%d err=%v", cntB, err)
	}
}

func TestVaultAPIKeyAutoHostAndCrossNodeSync(t *testing.T) {
	t.Parallel()

	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "node-a"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "node-b"}
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})

	vaultNotified := 0
	hubA.SetOnVaultChanged(func() { vaultNotified++ })

	prov := config.BackgroundModelProviderOpenAI
	baseURL := "https://api.example.com/v1"
	model := "gpt-4o-mini"
	bgKey := "sk-bg-secret-999"
	vpKey := "sk-vp-secret-888"
	asrKey := "sk-asr-secret-777"
	embKey := "sk-emb-secret-666"
	enabled := true
	embProv := config.MemoryEmbedProviderCustom

	if err := hubA.SetBackgroundModelConfig(BackgroundModelConfigPatch{Provider: &prov, BaseURL: &baseURL, Model: &model, APIKey: &bgKey}); err != nil {
		t.Fatalf("SetBackgroundModelConfig: %v", err)
	}
	if err := hubA.SetVoicePolishModelConfig(BackgroundModelConfigPatch{Provider: &prov, BaseURL: &baseURL, Model: &model, APIKey: &vpKey}); err != nil {
		t.Fatalf("SetVoicePolishModelConfig: %v", err)
	}
	if err := hubA.SetVoiceASRConfig(VoiceASRConfigPatch{BaseURL: &baseURL, Model: &model, APIKey: &asrKey}); err != nil {
		t.Fatalf("SetVoiceASRConfig: %v", err)
	}
	if err := hubA.SetMemoryConfig(MemoryConfigPatch{Embedding: &MemoryEmbedConfigPatch{Enabled: &enabled, Provider: &embProv, BaseURL: &baseURL, Model: &model, APIKey: &embKey}}); err != nil {
		t.Fatalf("SetMemoryConfig: %v", err)
	}
	if vaultNotified < 4 {
		t.Fatalf("expected onVaultChanged callback invoked for all 4 keys, got %d", vaultNotified)
	}

	// Verify redacted responses report Vault-synced state and zero plaintext stored in HubConfig.
	bgView := hubA.BackgroundModelConfig()
	if !bgView.APIKeyConfigured || !bgView.APIKeySynced || bgView.APIKeySyncMode != "vault_synced" || bgView.APIKeyVaultRef == "" {
		t.Fatalf("unexpected BackgroundModel redacted view: %+v", bgView)
	}
	if hubA.cfg.BackgroundModel.APIKey != "" || hubA.cfg.VoicePolishModel.APIKey != "" || hubA.cfg.VoiceASR.APIKey != "" || hubA.cfg.Memory.Embedding.APIKey != "" {
		t.Fatal("expected plaintext APIKey cleared in HubConfig after auto-hosting into Vault")
	}

	// Pin mutual ML-DSA-65 post-quantum keys so Vault hybrid signatures verify across peers.
	mnA, mnB := hubA.MeshNode(), hubB.MeshNode()
	if err := mnA.PinPeerPQPublicKey(mnB.PeerID(), mnB.Identity().PQPublicKey); err != nil {
		t.Fatalf("PinPeerPQPublicKey A->B: %v", err)
	}
	if err := mnB.PinPeerPQPublicKey(mnA.PeerID(), mnA.Identity().PQPublicKey); err != nil {
		t.Fatalf("PinPeerPQPublicKey B->A: %v", err)
	}

	// Sync Vault encrypted bundle from A to B (granting B's KEM public key).
	svcA, err := hubA.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault A: %v", err)
	}
	svcB, err := hubB.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault B: %v", err)
	}
	probeB, err := svcB.BuildSyncBundle("", nil, "", nil)
	if err != nil {
		t.Fatalf("BuildSyncBundle probe B: %v", err)
	}
	pubB := probeB.KEMPublic.KEMPublic
	bundleVault, err := svcA.BuildSyncBundle("", &pubB, probeB.PeerID, svcB.Keyring().KeyIDs())
	if err != nil {
		t.Fatalf("BuildSyncBundle A->B: %v", err)
	}
	if _, merged, err := svcB.ApplySyncBundle(bundleVault); err != nil || merged < 4 {
		t.Fatalf("ApplySyncBundle on B: merged=%d err=%v", merged, err)
	}

	// Sync portable settings bundle from A to B.
	portable := hubA.ExportPortableSettingsBundle("node-a")
	if _, _, _, _, err := hubB.ApplyPortableBundle(portable); err != nil {
		t.Fatalf("ApplyPortableBundle on B: %v", err)
	}

	// Node B must decrypt all 4 API keys transparently via ResolveConfigAPIKey!
	if got := hubB.ResolveConfigAPIKey(hubB.cfg.BackgroundModel.APIKey, hubB.cfg.BackgroundModel.APIKeyVaultRef); got != bgKey {
		t.Fatalf("node B background key = %q, want %q", got, bgKey)
	}
	if got := hubB.ResolveConfigAPIKey(hubB.cfg.VoicePolishModel.APIKey, hubB.cfg.VoicePolishModel.APIKeyVaultRef); got != vpKey {
		t.Fatalf("node B voice polish key = %q, want %q", got, vpKey)
	}
	if got := hubB.ResolveConfigAPIKey(hubB.cfg.VoiceASR.APIKey, hubB.cfg.VoiceASR.APIKeyVaultRef); got != asrKey {
		t.Fatalf("node B voice ASR key = %q, want %q", got, asrKey)
	}
	if got := hubB.ResolveConfigAPIKey(hubB.cfg.Memory.Embedding.APIKey, hubB.cfg.Memory.Embedding.APIKeyVaultRef); got != embKey {
		t.Fatalf("node B embedding key = %q, want %q", got, embKey)
	}

	// ClearAPIKey clears both APIKey and APIKeyVaultRef.
	clearTrue := true
	if err := hubA.SetBackgroundModelConfig(BackgroundModelConfigPatch{ClearAPIKey: &clearTrue}); err != nil {
		t.Fatalf("ClearAPIKey: %v", err)
	}
	if v := hubA.BackgroundModelConfig(); v.HasAPIKey || v.APIKeyConfigured || v.APIKeyVaultRef != "" {
		t.Fatalf("expected cleared background key, got %+v", v)
	}
}
