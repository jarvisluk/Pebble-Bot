package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func newDedupTestHub(t *testing.T) (*Hub, *vault.Service, string) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("new msg store: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})

	cfg := &config.HubConfig{
		ConfigPath:  cfgPath,
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{
				ID:        "ops",
				Name:      "Ops Bot",
				Workspace: filepath.Join(tmp, "workspaces", "ops"),
				Harness:   "fake",
				Schedules: []config.ScheduleConfig{
					{ID: "daily-check", Name: "Daily Check", Cron: "0 9 * * *", Prompt: "check"},
				},
			},
		},
		CustomHarnesses: []config.CustomHarnessConfig{
			{ID: "custom-cli", Label: "Custom CLI", Command: "/bin/echo"},
		},
	}
	rawCfg, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal initial config: %v", err)
	}
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatalf("save initial config: %v", err)
	}

	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	svc, err := h.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault: %v", err)
	}
	return h, svc, tmp
}

func TestVaultDedupAtomicRefMigrationAllSourcesAndAutoApprove(t *testing.T) {
	t.Parallel()
	h, svc, _ := newDedupTestHub(t)

	// Subscribe to Hub events to verify broadcasts.
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Create two identical api_env items (no system-config tag so we can freely pick winner/loser).
	autoTrue := true
	winnerItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindSystemKey,
		Subkind:     vault.SubkindAPIEnv,
		Title:       "OpenAI Primary",
		Env:         map[string]string{"OPENAI_API_KEY": "sk-shared-key-123"},
		AutoApprove: &autoTrue,
	})
	if err != nil {
		t.Fatalf("create winner api_env: %v", err)
	}
	loserItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindSystemKey,
		Subkind:     vault.SubkindAPIEnv,
		Title:       "OpenAI Duplicate",
		Env:         map[string]string{"OPENAI_API_KEY": "sk-shared-key-123"},
		AutoApprove: &autoTrue,
	})
	if err != nil {
		t.Fatalf("create loser api_env: %v", err)
	}

	// Bind loserItem across ALL external reference locations:
	// 1) Bot EnvRefs (including winnerItem already present to test dedup)
	// 2) Routine EnvRefs
	// 3) CustomHarness EnvRefs
	h.lanesMu.Lock()
	h.cfg.Bots[0].EnvRefs = []string{winnerItem.ID, loserItem.ID, "EXTRA_ENV_NAME"}
	h.cfg.Bots[0].Schedules[0].EnvRefs = []string{loserItem.ID}
	h.lanes["ops"].bot.EnvRefs = config.CloneEnvRefs(h.cfg.Bots[0].EnvRefs)
	h.lanes["ops"].bot.Schedules = cloneScheduleConfigSlice(h.cfg.Bots[0].Schedules)
	h.cfg.CustomHarnesses[0].EnvRefs = []string{loserItem.ID}
	h.lanesMu.Unlock()

	// 4) Trashed bot in SQLite trashed_bots table.
	trashedBot := config.BotConfig{
		ID:      "retired",
		Name:    "Retired Bot",
		EnvRefs: []string{loserItem.ID},
		Schedules: []config.ScheduleConfig{
			{ID: "old-sched", Name: "Old Sched", EnvRefs: []string{loserItem.ID}},
		},
	}
	trashedJSON, _ := json.Marshal(trashedBot)
	if err := h.store.PutTrashedBot(state.TrashedBotRecord{ID: "retired", BotJSON: string(trashedJSON)}); err != nil {
		t.Fatalf("PutTrashedBot: %v", err)
	}

	// 5) In-memory pending secret holding loserItem in updateVaultItemID and ProviderMatches.
	h.secretsMu.Lock()
	h.secrets["sec_test_pending"] = &pendingSecretEntry{
		updateVaultItemID: loserItem.ID,
		item: PendingSecretRequest{
			ID:    "sec_test_pending",
			BotID: "ops",
			ProviderMatches: []secretstore.ProviderMatch{
				{Provider: "vault", ItemID: winnerItem.ID, Title: winnerItem.Title},
				{Provider: "vault", ItemID: loserItem.ID, Title: loserItem.Title},
			},
		},
	}
	h.secretsMu.Unlock()

	// Scan reports the duplicate group and accurate reference counts.
	scan, err := h.ScanVaultDuplicates(VaultDedupScanRequest{})
	if err != nil {
		t.Fatalf("ScanVaultDuplicates: %v", err)
	}
	if scan.Summary.SafeGroups != 1 || scan.Summary.ReducibleItems != 1 {
		t.Fatalf("expected 1 safe group with 1 reducible item, got %+v", scan.Summary)
	}
	grp := scan.SafeGroups[0]
	if grp.RefUsageByItemID[loserItem.ID] == 0 {
		t.Fatalf("expected non-zero external ref count for loser, got %+v", grp.RefUsageByItemID)
	}

	// Preview manual merge with winnerItem explicitly kept -> verify refMigrations preview.
	prev, err := h.PreviewVaultMerge(VaultDedupPreviewRequest{
		Mode:     "manual",
		KeepID:   winnerItem.ID,
		MergeIDs: []string{loserItem.ID},
	})
	if err != nil {
		t.Fatalf("PreviewVaultMerge: %v", err)
	}
	if prev.TotalMergedGroups != 1 || prev.TotalRemovedItems != 1 {
		t.Fatalf("unexpected preview totals: %+v", prev)
	}
	if len(prev.RefMigrations.Bots) != 1 || len(prev.RefMigrations.Routines) != 1 || len(prev.RefMigrations.CustomHarnesses) != 1 || prev.RefMigrations.TrashedBots != 2 || prev.RefMigrations.PendingSecrets != 1 {
		t.Fatalf("unexpected preview ref migrations: %+v", prev.RefMigrations)
	}

	// Execute merge!
	mergeRes, err := h.MergeVaultItems(VaultDedupMergeRequest{
		Mode:     "manual",
		KeepID:   winnerItem.ID,
		MergeIDs: []string{loserItem.ID},
	}, "owner", "owner")
	if err != nil {
		t.Fatalf("MergeVaultItems: %v", err)
	}
	if mergeRes.MergedGroups != 1 || mergeRes.EliminatedItems != 1 || mergeRes.ReplacedMap[loserItem.ID] != winnerItem.ID {
		t.Fatalf("unexpected merge result: %+v", mergeRes)
	}

	// Verify loser tombstoned, winner active.
	if _, found, _ := h.store.GetVaultRecord(loserItem.ID, false); found {
		t.Fatalf("loser %s should be tombstoned", loserItem.ID)
	}
	if rec, found, _ := h.store.GetVaultRecord(loserItem.ID, true); !found || rec.DeletedAt == "" {
		t.Fatalf("expected tombstone record for loser %s, got found=%v rec=%+v", loserItem.ID, found, rec)
	}

	// Verify canonical redirect resolution.
	if got := h.ResolveCanonicalVaultID(loserItem.ID); got != winnerItem.ID {
		t.Fatalf("ResolveCanonicalVaultID(%s) = %q, want %q", loserItem.ID, got, winnerItem.ID)
	}

	// Verify Bot EnvRefs deduped to [winnerItem.ID, "EXTRA_ENV_NAME"].
	h.lanesMu.RLock()
	botRefs := config.CloneEnvRefs(h.cfg.Bots[0].EnvRefs)
	routineRefs := config.CloneEnvRefs(h.cfg.Bots[0].Schedules[0].EnvRefs)
	harnessRefs := config.CloneEnvRefs(h.cfg.CustomHarnesses[0].EnvRefs)
	h.lanesMu.RUnlock()
	if !slices.Equal(botRefs, []string{winnerItem.ID, "EXTRA_ENV_NAME"}) {
		t.Fatalf("bot EnvRefs not rebound/deduped: %v", botRefs)
	}
	if !slices.Equal(routineRefs, []string{winnerItem.ID}) {
		t.Fatalf("routine EnvRefs not rebound: %v", routineRefs)
	}
	if !slices.Equal(harnessRefs, []string{winnerItem.ID}) {
		t.Fatalf("customHarness EnvRefs not rebound: %v", harnessRefs)
	}

	// Verify trashed_bots rebound in SQLite.
	tbRec, ok, err := h.store.GetTrashedBot("retired")
	if err != nil || !ok {
		t.Fatalf("GetTrashedBot: ok=%v err=%v", ok, err)
	}
	var gotTrashed config.BotConfig
	if err := json.Unmarshal([]byte(tbRec.BotJSON), &gotTrashed); err != nil {
		t.Fatalf("unmarshal trashed bot: %v", err)
	}
	if !slices.Equal(gotTrashed.EnvRefs, []string{winnerItem.ID}) || !slices.Equal(gotTrashed.Schedules[0].EnvRefs, []string{winnerItem.ID}) {
		t.Fatalf("trashed bot EnvRefs not rebound: bot=%v sched=%v", gotTrashed.EnvRefs, gotTrashed.Schedules[0].EnvRefs)
	}

	// Verify pending secret rebound and ProviderMatches deduped.
	h.secretsMu.Lock()
	ps := h.secrets["sec_test_pending"]
	psUpdateID := ps.updateVaultItemID
	psMatches := append([]secretstore.ProviderMatch(nil), ps.item.ProviderMatches...)
	h.secretsMu.Unlock()
	if psUpdateID != winnerItem.ID || len(psMatches) != 1 || psMatches[0].ItemID != winnerItem.ID {
		t.Fatalf("pending secret not rebound/deduped: updateID=%q matches=%+v", psUpdateID, psMatches)
	}

	// Verify runtime env resolution works even if called with old loserID via ResolveCanonicalVaultID!
	envMap, missing := h.ResolveExecutionVaultEnv(config.BotConfig{ID: "ops", EnvRefs: []string{loserItem.ID}}, nil, "")
	if len(missing) != 0 || envMap["OPENAI_API_KEY"] != "sk-shared-key-123" {
		t.Fatalf("ResolveExecutionVaultEnv via canonical redirect failed: env=%v missing=%v", envMap, missing)
	}

	// Verify RebindVaultReferences migrates all 4 global system config APIKeyVaultRef slots atomically.
	h.lanesMu.Lock()
	h.cfg.BackgroundModel = &config.BackgroundModelConfig{APIKeyVaultRef: ConfigAPIKeyVaultPrefix + loserItem.ID}
	h.cfg.VoicePolishModel = &config.BackgroundModelConfig{APIKeyVaultRef: ConfigAPIKeyVaultPrefix + loserItem.ID}
	h.cfg.VoiceASR = &config.VoiceASRConfig{APIKeyVaultRef: ConfigAPIKeyVaultPrefix + loserItem.ID}
	h.cfg.Memory = &config.MemoryConfig{Embedding: &config.MemoryEmbedConfig{APIKeyVaultRef: ConfigAPIKeyVaultPrefix + loserItem.ID}}
	h.lanesMu.Unlock()

	sysMig, err := h.RebindVaultReferences(map[string]string{loserItem.ID: winnerItem.ID})
	if err != nil {
		t.Fatalf("RebindVaultReferences for 4 system config slots: %v", err)
	}
	if len(sysMig.SystemConfigs) != 4 {
		t.Fatalf("expected 4 system config migrations, got %+v", sysMig.SystemConfigs)
	}
	wantRef := ConfigAPIKeyVaultPrefix + winnerItem.ID
	h.lanesMu.RLock()
	if h.cfg.BackgroundModel.APIKeyVaultRef != wantRef ||
		h.cfg.VoicePolishModel.APIKeyVaultRef != wantRef ||
		h.cfg.VoiceASR.APIKeyVaultRef != wantRef ||
		h.cfg.Memory.Embedding.APIKeyVaultRef != wantRef {
		t.Fatalf("not all 4 system config refs rebound to %s", wantRef)
	}
	h.lanesMu.RUnlock()

	// Verify expected broadcasts arrived (settings_changed, bot_status, routine_updated, vault_updated).
	seenTypes := map[string]bool{}
	deadline := time.After(500 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-subCh:
			seenTypes[ev.Type] = true
			if seenTypes["settings_changed"] && seenTypes["bot_status"] && seenTypes["routine_updated"] && seenTypes["vault_updated"] {
				break drain
			}
		case <-deadline:
			break drain
		}
	}
	for _, wantEvt := range []string{"settings_changed", "bot_status", "routine_updated", "vault_updated"} {
		if !seenTypes[wantEvt] {
			t.Fatalf("expected broadcast event %q, got %v", wantEvt, seenTypes)
		}
	}
}

func TestVaultDedupSystemManagedProtectionAndSameSlotConsolidation(t *testing.T) {
	t.Parallel()
	h, svc, _ := newDedupTestHub(t)

	// Store two distinct system-managed config keys via StoreConfigAPIKeyInVault.
	bgRef, _, err := h.StoreConfigAPIKeyInVault(configVaultSlotBackgroundModel, "", "sk-shared-openai")
	if err != nil {
		t.Fatalf("store bg key: %v", err)
	}
	vpRef, _, err := h.StoreConfigAPIKeyInVault(configVaultSlotVoicePolish, "", "sk-shared-openai")
	if err != nil {
		t.Fatalf("store vp key: %v", err)
	}
	bgID := parseConfigVaultItemID(bgRef)
	vpID := parseConfigVaultItemID(vpRef)

	h.lanesMu.Lock()
	h.cfg.BackgroundModel = &config.BackgroundModelConfig{APIKeyVaultRef: bgRef}
	h.cfg.VoicePolishModel = &config.BackgroundModelConfig{APIKeyVaultRef: vpRef}
	h.lanesMu.Unlock()

	// 1. Cross-slot manual merge MUST be rejected with ErrVaultSystemManagedProtected.
	if _, err := h.MergeVaultItems(VaultDedupMergeRequest{
		Mode:                         "manual",
		ItemIDs:                      []string{bgID, vpID},
		WinnerID:                     bgID,
		ConfirmSystemManagedSameSlot: true,
	}, "owner", "owner"); !errors.Is(err, ErrVaultSystemManagedProtected) {
		t.Fatalf("expected ErrVaultSystemManagedProtected for cross-slot merge, got %v", err)
	}

	// 2. Merging a regular item with a system-managed item forcing regular as winner MUST fail.
	regItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:    vault.KindSystemKey,
		Subkind: vault.SubkindAPIEnv,
		Title:   "User API Key",
		Env:     map[string]string{"API_KEY": "sk-shared-openai"},
	})
	if err != nil {
		t.Fatalf("create regular item: %v", err)
	}
	if _, err := h.MergeVaultItems(VaultDedupMergeRequest{
		Mode:     "manual",
		ItemIDs:  []string{bgID, regItem.ID},
		WinnerID: regItem.ID,
	}, "owner", "owner"); !errors.Is(err, ErrVaultSystemManagedProtected) {
		t.Fatalf("expected ErrVaultSystemManagedProtected when deleting managed item as loser, got %v", err)
	}

	// 3. Same-slot offline duplicate (second item with identical slot title pebble.config.background_model.api_key).
	bgDup, err := svc.UpsertItem(vault.UpsertInput{
		Kind:    vault.KindSystemKey,
		Subkind: vault.SubkindAPIEnv,
		Title:   configVaultSlotBackgroundModel,
		Tags:    []string{configVaultManagedTag},
		Env:     map[string]string{"API_KEY": "sk-shared-openai"},
	})
	if err != nil {
		t.Fatalf("create duplicate bg slot item: %v", err)
	}

	// Without confirmation -> rejected.
	if _, err := h.MergeVaultItems(VaultDedupMergeRequest{
		Mode:     "manual",
		ItemIDs:  []string{bgID, bgDup.ID},
		WinnerID: bgID,
	}, "owner", "owner"); !errors.Is(err, ErrVaultSystemManagedProtected) {
		t.Fatalf("expected ErrVaultSystemManagedProtected without confirmSystemManagedSameSlot, got %v", err)
	}

	// Trying to keep non-active duplicate instead of active bgID -> rejected even with confirm.
	if _, err := h.MergeVaultItems(VaultDedupMergeRequest{
		Mode:                         "manual",
		ItemIDs:                      []string{bgID, bgDup.ID},
		WinnerID:                     bgDup.ID,
		ConfirmSystemManagedSameSlot: true,
	}, "owner", "owner"); !errors.Is(err, ErrVaultSystemManagedProtected) {
		t.Fatalf("expected ErrVaultSystemManagedProtected when non-active item forced as winner, got %v", err)
	}

	// With confirmSystemManagedSameSlot=true and active bgID as winner -> succeeds!
	res, err := h.MergeVaultItems(VaultDedupMergeRequest{
		Mode:                         "manual",
		ItemIDs:                      []string{bgID, bgDup.ID},
		WinnerID:                     bgID,
		ConfirmSystemManagedSameSlot: true,
	}, "owner", "owner")
	if err != nil {
		t.Fatalf("expected same-slot consolidation to succeed, got %v", err)
	}
	if res.MergedGroups != 1 || res.ReplacedMap[bgDup.ID] != bgID {
		t.Fatalf("unexpected same-slot consolidation result: %+v", res)
	}
}

func TestVaultDedupRestoresAutoApproveAfterMerge(t *testing.T) {
	t.Parallel()
	h, svc, _ := newDedupTestHub(t)

	autoTrue := true
	pw := "ghp_secret_pass_123"
	loginA, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "GitHub A",
		URL:         "https://github.com/login",
		Username:    "alice",
		Password:    &pw,
		AutoApprove: &autoTrue,
	})
	if err != nil {
		t.Fatalf("create loginA: %v", err)
	}
	loginB, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "GitHub B",
		URL:         "https://www.github.com/signin",
		Username:    "alice",
		Password:    &pw,
		AutoApprove: &autoTrue,
	})
	if err != nil {
		t.Fatalf("create loginB: %v", err)
	}

	// Before merge: 2 matching candidates degrade autoApprove into interactive prompt!
	beforeRes, err := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
		URL:   "https://github.com/login",
		Kind:  vault.KindWebsiteLogin,
		BotID: "ops",
		Async: true,
	})
	if err != nil {
		t.Fatalf("CheckoutVault before merge: %v", err)
	}
	if beforeRes.Status != SecretStatusPending {
		t.Fatalf("expected duplicate entries to degrade CheckoutVault to pending prompt, got %+v", beforeRes)
	}
	// Cancel pending prompt before merging.
	_, _ = h.RespondSecret(context.Background(), beforeRes.SecretID, SecretRespondParams{Action: "decline"})

	// Merge the safe duplicates.
	mergeRes, err := h.MergeVaultItems(VaultDedupMergeRequest{Mode: "safe_all"}, "owner", "owner")
	if err != nil {
		t.Fatalf("MergeVaultItems safe_all: %v", err)
	}
	if mergeRes.MergedGroups != 1 || mergeRes.EliminatedItems != 1 {
		t.Fatalf("expected 1 merged group, got %+v", mergeRes)
	}
	winnerID := mergeRes.Winners[0].ID
	if winnerID != loginA.ID && winnerID != loginB.ID {
		t.Fatalf("unexpected winnerID %q", winnerID)
	}

	// After merge: CheckoutVault immediately auto-approves with zero prompt!
	afterRes, err := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
		URL:   "https://github.com/login",
		Kind:  vault.KindWebsiteLogin,
		BotID: "ops",
		Async: true,
	})
	if err != nil {
		t.Fatalf("CheckoutVault after merge: %v", err)
	}
	if afterRes.Status != SecretStatusSaved || afterRes.VaultItemID != winnerID || afterRes.Vault == nil || afterRes.Vault.Outcome != VaultOutcomeReused {
		t.Fatalf("expected autoApprove recovery after merge, got %+v", afterRes)
	}
}

func TestVaultDedupSSHConfigManagedSyncAndStalePubCleanup(t *testing.T) {
	t.Parallel()
	h, svc, tmp := newDedupTestHub(t)

	sshDir := filepath.Join(tmp, "ssh-test")
	outPath := filepath.Join(sshDir, "pebble-vault.conf")
	pubDir := filepath.Join(sshDir, "keys")
	sockPath := filepath.Join(sshDir, "vault-ssh.sock")
	h.sshConfigSyncPathsFn = func() (string, string, string, bool) {
		return outPath, pubDir, sockPath, true
	}

	privPEM, _, _, _, err := vault.GenerateEd25519SSHKey("test-key")
	if err != nil {
		t.Fatalf("GenerateEd25519SSHKey: %v", err)
	}
	createSSH := func(title string) vault.ItemSummary {
		it, uErr := svc.UpsertItem(vault.UpsertInput{
			Kind:       vault.KindSSHKey,
			Title:      title,
			Username:   "ubuntu",
			SSHHost:    "10.0.0.42",
			SSHPort:    22,
			PrivateKey: &privPEM,
		})
		if uErr != nil {
			t.Fatalf("create ssh %s: %v", title, uErr)
		}
		return it
	}

	// Case 1: Managed file does NOT exist -> merge does not create it.
	k1 := createSSH("Prod Box 1")
	k2 := createSSH("Prod Box 2")
	res1, err := h.MergeVaultItems(VaultDedupMergeRequest{Mode: "manual", KeepID: k1.ID, MergeIDs: []string{k2.ID}}, "owner", "owner")
	if err != nil {
		t.Fatalf("merge ssh case 1: %v", err)
	}
	if res1.SSHConfigSynced || !res1.SSHConfigSyncAvailable {
		t.Fatalf("expected sshConfigSynced=false, available=true when conf absent, got %+v", res1)
	}
	if _, statErr := os.Stat(outPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected conf not to be created when user did not opt in, statErr=%v", statErr)
	}

	// Case 2: User already enabled managed conf + stale .pub stub exists -> merge refreshes conf and prunes stale .pub.
	k3 := createSSH("Prod Box 3")
	if err := os.MkdirAll(pubDir, 0o700); err != nil {
		t.Fatalf("mkdir pubDir: %v", err)
	}
	if err := os.WriteFile(outPath, []byte("# existing managed conf\n"), 0o600); err != nil {
		t.Fatalf("seed conf: %v", err)
	}
	stalePub := filepath.Join(pubDir, "stale-loser.pub")
	if err := os.WriteFile(stalePub, []byte("ssh-ed25519 AAAAC3Nza stale\n"), 0o600); err != nil {
		t.Fatalf("seed stale pub: %v", err)
	}

	res2, err := h.MergeVaultItems(VaultDedupMergeRequest{Mode: "manual", KeepID: k1.ID, MergeIDs: []string{k3.ID}}, "owner", "owner")
	if err != nil {
		t.Fatalf("merge ssh case 2: %v", err)
	}
	if !res2.SSHConfigSynced || !res2.SSHConfigSyncAvailable {
		t.Fatalf("expected sshConfigSynced=true when conf exists, got %+v", res2)
	}
	rawConf, err := os.ReadFile(outPath)
	if err != nil || !strings.Contains(string(rawConf), "10.0.0.42") {
		t.Fatalf("expected refreshed ssh config containing host, got err=%v content=%q", err, string(rawConf))
	}
	if _, statErr := os.Stat(stalePub); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected stale .pub file to be pruned, statErr=%v", statErr)
	}
}
