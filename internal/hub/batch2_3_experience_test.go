package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/mcp"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOfflineConvergenceClearsGhostCardsAndDesktopLocksAndProtectsVaultProposals(t *testing.T) {
	t.Parallel()
	h, store, _ := newVaultProposalTestHub(t)

	// Enable Vault so encrypted vault_save_proposal persistence is exercised.
	vSvc, err := h.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault: %v", err)
	}

	const offlineHost = "predator"
	task := state.BotTask{
		ID:         "tsk_ghost_1",
		BotID:      "amber",
		Kind:       state.TaskKindWorker,
		Title:      "Remote job",
		Prompt:     "run remote work",
		Status:     state.TaskStatusRunning,
		DeviceID:   offlineHost,
		OriginHost: offlineHost,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	if _, err := store.CreateBotTask(task); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	// 1. Register pending approval, question, and secret request bound to offline host.
	approvalResCh := make(chan harness.PermissionResponse, 1)
	h.approvalsMu.Lock()
	h.approvals["appr_ghost_1"] = &pendingApprovalEntry{
		item: PendingApproval{
			ID:       "appr_ghost_1",
			BotID:    "amber",
			TaskID:   task.ID,
			DeviceID: offlineHost,
			ToolName: "bash",
		},
		ch: approvalResCh,
	}
	h.approvalsMu.Unlock()

	questionResCh := make(chan harness.QuestionResponse, 1)
	h.questionsMu.Lock()
	h.questions["q_ghost_1"] = &pendingQuestionEntry{
		item: PendingQuestion{
			ID:       "q_ghost_1",
			BotID:    "amber",
			TaskID:   task.ID,
			DeviceID: offlineHost,
			Title:    "Proceed?",
		},
		ch: questionResCh,
	}
	h.questionsMu.Unlock()

	secretResCh := make(chan SecretRequestResult, 1)
	h.secretsMu.Lock()
	h.secrets["sec_ghost_1"] = &pendingSecretEntry{
		item: PendingSecretRequest{
			ID:     "sec_ghost_1",
			BotID:  "amber",
			TaskID: task.ID,
			NodeID: offlineHost,
			Label:  "API Key",
		},
		waiters: []chan SecretRequestResult{secretResCh},
	}
	h.secretsMu.Unlock()

	// 2. Register hung desktop occupation lock & takeover on offline host.
	desktopTarget := "host:" + offlineHost
	h.desktop.BeginAITask(desktopTarget, "amber", "Amber", task.ID, offlineHost)
	h.desktopTaskMu.Lock()
	h.activeDesktopTasks[desktopTarget] = "amber"
	h.desktopTaskMu.Unlock()
	takeoverCtx, cancelTakeover := context.WithCancel(context.Background())
	t.Cleanup(cancelTakeover)
	takeoverDone := make(chan error, 1)
	go func() {
		_, err := h.desktop.RequestTakeover(takeoverCtx, desktopTarget, "amber", "Amber", "CAPTCHA", "Chrome")
		takeoverDone <- err
	}()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for len(h.desktop.ListTakeovers()) == 0 {
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for takeover request registration")
		case <-poll.C:
		}
	}

	// 3. Create one ghost interactive chat card AND one vault_save_proposal card for the same offline task.
	ghostCardMsg, err := h.CreateChatCard("amber", ChatCardCreateRequest{
		TaskID: task.ID,
		Kind:   "confirm",
		Code:   "generic_confirm",
		Title:  "Run deployment?",
		Actions: []state.ChatCardAction{
			{ID: "confirm", Label: "Confirm", Kind: "confirm"},
		},
	})
	if err != nil {
		t.Fatalf("CreateChatCard ghost: %v", err)
	}

	proposalRes, err := h.ProposeVaultSave(context.Background(), "amber", VaultSaveProposalRequest{
		TaskID: task.ID,
		Kind:   vault.KindSystemKey,
		Title:  "Surviving API Key",
		Env:    map[string]string{"SURVIVING_API_KEY": "sk-surviving-secret-value"},
		Reason: "Save key across hosts",
	})
	if err != nil {
		t.Fatalf("ProposeVaultSave: %v", err)
	}

	// Trigger offline host convergence!
	res := h.HandlePeerHostOffline(offlineHost)
	if len(res.PausedTaskIDs) != 1 {
		t.Fatalf("expected 1 paused task, got %+v", res)
	}
	if len(res.ClearedGhostCards) < 1 {
		t.Fatalf("expected ghost card to be cleared, got %+v", res)
	}
	if res.ClearedDesktopLocks < 1 {
		t.Fatalf("expected hung desktop lock to be cleared, got %+v", res)
	}

	// Verify approval, question, secret request were all cancelled.
	if len(h.ListApprovals("")) != 0 {
		t.Fatalf("expected 0 pending approvals after host offline, got %d", len(h.ListApprovals("")))
	}
	if len(h.ListQuestions("")) != 0 {
		t.Fatalf("expected 0 pending questions after host offline, got %d", len(h.ListQuestions("")))
	}
	if len(h.ListSecrets("")) != 0 {
		t.Fatalf("expected 0 pending secrets after host offline, got %d", len(h.ListSecrets("")))
	}

	// Verify hung desktop lock and takeover were cleared.
	if scr := h.desktop.ScreenState(desktopTarget); scr.Owner != desktop.OwnerIdle {
		t.Fatalf("expected desktop owner idle after offline cleanup, got %+v", scr)
	}
	if len(h.desktop.ListTakeovers()) != 0 {
		t.Fatalf("expected 0 takeovers after offline cleanup, got %d", len(h.desktop.ListTakeovers()))
	}
	select {
	case <-takeoverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected hung takeover waiter to be unblocked on offline host cleanup")
	}

	// Verify ghost interactive card was dismissed and vault_save_proposal card is STILL pending!
	msgsAfter, err := store.ListMessages("amber", 50)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var ghostCardAfter, propCardAfter *state.ChatCard
	for i := range msgsAfter {
		if msgsAfter[i].Card == nil {
			continue
		}
		switch msgsAfter[i].Card.ID {
		case ghostCardMsg.Card.ID:
			ghostCardAfter = msgsAfter[i].Card
		case proposalRes.CardID:
			propCardAfter = msgsAfter[i].Card
		}
	}
	if ghostCardAfter == nil || ghostCardAfter.Status != state.ChatCardStatusDismissed {
		t.Fatalf("expected ghost card dismissed, got %+v", ghostCardAfter)
	}
	if propCardAfter == nil || propCardAfter.Status != state.ChatCardStatusPending {
		t.Fatalf("expected vault_save_proposal card to remain pending after host offline, got %+v", propCardAfter)
	}

	// Simulate confirming on ANOTHER surviving online host (in-memory pending map empty; loads encrypted envelope from SQLite).
	h.vaultSaveMu.Lock()
	h.vaultSaveProposals = make(map[string]*pendingVaultSaveEntry)
	h.vaultSaveMu.Unlock()

	updatedCard, err := h.RespondChatCard(context.Background(), proposalRes.CardID, ChatCardRespondRequest{
		ActionID: "approve",
	})
	if err != nil {
		t.Fatalf("RespondChatCard(approve) on surviving host failed: %v", err)
	}
	if updatedCard.Message.Card == nil || updatedCard.Message.Card.Status != state.ChatCardStatusConfirmed {
		t.Fatalf("expected vault_save_proposal confirmed on surviving host, got %+v", updatedCard.Message.Card)
	}

	// Verify the secret was actually saved into the Vault and tombstone wiped ciphertext!
	items, err := vSvc.ListItems(vault.KindSystemKey, "", "")
	if err != nil || len(items) == 0 {
		t.Fatalf("expected saved vault item, err=%v items=%+v", err, items)
	}
	rec, found, err := store.GetSyncedVaultSaveProposal(proposalRes.ProposalID)
	if err != nil || !found {
		t.Fatalf("GetSyncedVaultSaveProposal: found=%v err=%v", found, err)
	}
	if rec.Status != "resolved" || rec.CiphertextB64 != "" {
		t.Fatalf("expected resolved tombstone with wiped ciphertext, got status=%q ctLen=%d", rec.Status, len(rec.CiphertextB64))
	}
}

func TestVaultProposalHeterogeneousOldNewMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	// Node A (new node) & Node C (new node) share the same Vault keyring,
	// while Node B simulates an older peer that ignores unknown stream "mesh:ledger:vault_proposals".
	tmpA := t.TempDir()
	tmpB := t.TempDir()
	tmpC := t.TempDir()

	storeA, err := state.NewStore(filepath.Join(tmpA, "state.db"))
	if err != nil {
		t.Fatalf("storeA: %v", err)
	}
	t.Cleanup(func() { _ = storeA.Close() })
	storeB, err := state.NewStore(filepath.Join(tmpB, "state.db"))
	if err != nil {
		t.Fatalf("storeB: %v", err)
	}
	t.Cleanup(func() { _ = storeB.Close() })
	storeC, err := state.NewStore(filepath.Join(tmpC, "state.db"))
	if err != nil {
		t.Fatalf("storeC: %v", err)
	}
	t.Cleanup(func() { _ = storeC.Close() })

	t0 := time.Now().UTC().Format(time.RFC3339Nano)
	t1 := time.Now().UTC().Add(1 * time.Second).Format(time.RFC3339Nano)
	pendingRec := state.SyncedVaultSaveProposal{
		ProposalID:    "vsp_conv_1",
		CardID:        "card_conv_1",
		BotID:         "amber",
		TaskID:        "tsk_conv_1",
		Title:         "Cluster Token",
		Kind:          "api_key",
		KeyID:         "k1",
		SaltHex:       "001122",
		NonceHex:      "334455",
		CiphertextB64: "ZW5jcnlwdGVkLXBheWxvYWQ=",
		Status:        "pending",
		OriginHost:    "node-a",
		CreatedAt:     t0,
		ExpiresAt:     time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
		UpdatedAt:     t0,
	}

	// Round 1: Node A persists pending proposal, syncs to Node C (new); old Node B ignores unknown stream.
	changedA1, err := storeA.UpsertSyncedVaultSaveProposal(pendingRec)
	if err != nil || !changedA1 {
		t.Fatalf("Round 1 storeA upsert: changed=%v err=%v", changedA1, err)
	}
	if _, foundB, errB := storeB.GetSyncedVaultSaveProposal(pendingRec.ProposalID); errB != nil || foundB {
		t.Fatalf("expected legacy storeB without stream replay to have no proposal, found=%v err=%v", foundB, errB)
	}
	changedC1, err := storeC.UpsertSyncedVaultSaveProposal(pendingRec)
	if err != nil || !changedC1 {
		t.Fatalf("Round 1 storeC upsert: changed=%v err=%v", changedC1, err)
	}

	// Round 2: Node C approves and writes terminal tombstone; syncs back to Node A and upgraded Node B.
	resolvedRec := pendingRec
	resolvedRec.Status = "resolved"
	resolvedRec.UpdatedAt = t1
	changedC2, err := storeC.UpsertSyncedVaultSaveProposal(resolvedRec)
	if err != nil || !changedC2 {
		t.Fatalf("Round 2 storeC resolve: changed=%v err=%v", changedC2, err)
	}
	changedA2, err := storeA.UpsertSyncedVaultSaveProposal(resolvedRec)
	if err != nil || !changedA2 {
		t.Fatalf("Round 2 storeA apply tombstone: changed=%v err=%v", changedA2, err)
	}
	changedB2, err := storeB.UpsertSyncedVaultSaveProposal(resolvedRec)
	if err != nil || !changedB2 {
		t.Fatalf("Round 2 upgraded storeB apply tombstone: changed=%v err=%v", changedB2, err)
	}

	// Round 3 & 4: Stale pending replay from A or duplicate tombstone replay across A/B/C MUST converge with 0 changes!
	for round := 3; round <= 4; round++ {
		for name, st := range map[string]*state.Store{"A": storeA, "B": storeB, "C": storeC} {
			chPending, err := st.UpsertSyncedVaultSaveProposal(pendingRec)
			if err != nil || chPending {
				t.Fatalf("Round %d stale pending must not revive tombstone on %s: changed=%v err=%v", round, name, chPending, err)
			}
			chResolved, err := st.UpsertSyncedVaultSaveProposal(resolvedRec)
			if err != nil || chResolved {
				t.Fatalf("Round %d duplicate tombstone must be idempotent on %s: changed=%v err=%v", round, name, chResolved, err)
			}
			got, ok, err := st.GetSyncedVaultSaveProposal(pendingRec.ProposalID)
			if err != nil || !ok {
				t.Fatalf("Round %d Get on %s: ok=%v err=%v", round, name, ok, err)
			}
			if got.Status != "resolved" || got.CiphertextB64 != "" {
				t.Fatalf("Round %d %s did not converge to wiped tombstone: %+v", round, name, got)
			}
		}
	}
}

func TestPureMeshQuotaAlertsCollect(t *testing.T) {
	t.Parallel()
	var peerQuotaHits atomic.Int32
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	// Use an empty harness registry so collectAllClusterQuotas does not invoke
	// real local CLI/network quota probes (e.g. "agy") during this mesh test.
	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
	}, store, nil, harness.NewRegistry())
	t.Cleanup(func() { h.Close() })
	h.SetPeerQuotaFetcher(func(ctx context.Context, peerID string) ([]harness.HarnessQuota, error) {
		if peerID != "mesh-peer-1" {
			return nil, nil
		}
		peerQuotaHits.Add(1)
		return []harness.HarnessQuota{
			{
				HarnessID: "codex",
				Label:     "Codex",
				Installed: true,
				Status:    "ok",
				Account:   "user@example.com",
				Groups: []harness.QuotaGroup{{
					ID:   "main",
					Name: "Main",
					Buckets: []harness.QuotaBucket{{
						ID:               "5h",
						Label:            "5-hour",
						RemainingPercent: floatPtr(12),
					}},
				}},
			},
		}, nil
	})
	// Mark peer online via pure Mesh peer capability (no legacy WS node in h.nodes).
	h.SetDeviceMeshCapability("mesh-peer-1", execplane.PeerCapability{
		PeerID:       "mesh-peer-1",
		Name:         "Mesh Peer 1",
		Online:       true,
		PriorityTier: execplane.PriorityStandard,
	})

	results := h.collectAllClusterQuotas(context.Background())
	if peerQuotaHits.Load() == 0 {
		t.Fatalf("expected pure Mesh peer quota fetcher to be invoked")
	}
	foundPeer := false
	for _, item := range results {
		if item.PeerID == "mesh-peer-1" && item.HarnessID == "codex" {
			foundPeer = true
		}
	}
	if !foundPeer {
		t.Fatalf("expected pure Mesh peer quota in collected results, got %+v", results)
	}
}

func TestMCPFederationOfflineReadFailoverAndWriteUnknownOutcome(t *testing.T) {
	t.Parallel()
	// 1. Verify read-only inference rules.
	if !mcp.InferMCPToolReadOnly(nil, "list_issues") {
		t.Fatalf("expected list_issues inferred read-only")
	}
	if !mcp.InferMCPToolReadOnly(map[string]any{"readOnlyHint": true}, "custom_op") {
		t.Fatalf("expected readOnlyHint=true honored")
	}
	if mcp.InferMCPToolReadOnly(nil, "list_and_delete") {
		t.Fatalf("expected mutating token to be treated as write")
	}
	if mcp.InferMCPToolReadOnly(nil, "create_issue") {
		t.Fatalf("expected create_issue treated as write")
	}
	if mcp.InferMCPToolReadOnly(map[string]any{"destructiveHint": true}, "get_status") {
		t.Fatalf("expected destructiveHint=true treated as write")
	}

	// 2. Verify CallFederatedMCP on offline host:
	//    - Write MCP tool NEVER retries/fails over and returns UNKNOWN_OUTCOME.
	//    - Read-only MCP tool targeting offline peer reports offline / attempts standby failover.
	h, _, _ := newVaultProposalTestHub(t)
	h.SetPeerProjectWorkspaces("peer-offline", "Offline Box", false, nil)

	_, _, err := h.CallFederatedMCP(context.Background(), mcp.RemoteMCPCallRequest{
		NodeID:   "peer-offline",
		ServerID: "demo",
		ToolName: "delete_item",
	})
	if err == nil {
		t.Fatal("expected write MCP call on offline peer to fail")
	}
	if !strings.Contains(err.Error(), "UNKNOWN_OUTCOME") || !strings.Contains(strings.ToLower(err.Error()), "outcome unknown") {
		t.Fatalf("expected UNKNOWN_OUTCOME error for write MCP tool, got %q", err.Error())
	}

	// Read-only tool with no online standby available should report clear offline read-only message (NOT UNKNOWN_OUTCOME).
	_, _, err = h.CallFederatedMCP(context.Background(), mcp.RemoteMCPCallRequest{
		NodeID:   "peer-offline",
		ServerID: "demo",
		ToolName: "list_items",
	})
	if err == nil {
		t.Fatal("expected read-only MCP call with no standby to return error")
	}
	if strings.Contains(err.Error(), "UNKNOWN_OUTCOME") {
		t.Fatalf("read-only MCP error must not falsely claim UNKNOWN_OUTCOME, got %q", err.Error())
	}
}

func floatPtr(v float64) *float64 { return &v }
