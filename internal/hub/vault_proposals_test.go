package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type vaultProposalTestHarness struct {
	mu      sync.Mutex
	prompts []string
	wakeCh  chan string
}

func (f *vaultProposalTestHarness) Kind() string  { return "agy" }
func (f *vaultProposalTestHarness) Label() string { return "agy" }
func (f *vaultProposalTestHarness) Models(context.Context) ([]string, error) {
	return []string{"gemini-pro"}, nil
}
func (f *vaultProposalTestHarness) Close() {}
func (f *vaultProposalTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.prompts = append(f.prompts, opts.Prompt)
	ch := f.wakeCh
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- opts.Prompt:
		default:
		}
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_vsp", Provider: "agy", Model: opts.Bot.Model, Text: "done"}, nil
}

func newVaultProposalTestHub(t *testing.T) (*Hub, *state.Store, *vaultProposalTestHarness) {
	t.Helper()
	tmp := t.TempDir()
	wsAmber := filepath.Join(tmp, "workspaces", "amber")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsAmber, sharedDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	fh := &vaultProposalTestHarness{wakeCh: make(chan string, 16)}
	reg := harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      sharedDir,
		StateFile:      filepath.Join(tmp, "sessions.json"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		ConfigPath:     filepath.Join(tmp, "bots.json"),
		DefaultHarness: "agy",
		DefaultModel:   "gemini-pro",
		Bots: []config.BotConfig{
			{ID: "amber", Name: "Amber", Workspace: wsAmber, Harness: "agy", Model: "gemini-pro"},
		},
	}
	tbMust(t, tbDrop1(config.SaveLocal(cfg)))
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h, store, fh
}

func generateTestEd25519PEM(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	tbMust(t, err)
	block, err := ssh.MarshalPrivateKey(priv, "test-vault-proposal")
	tbMust(t, err)
	return string(pem.EncodeToMemory(block))
}

func waitForVaultProposalCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if cond() {
				return
			}
		case <-timer.C:
			if cond() {
				return
			}
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func TestVaultProposalZeroPlaintextAndApproveCreate(t *testing.T) {
	t.Parallel()
	h, store, fh := newVaultProposalTestHub(t)

	subID, eventsCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	var sseMu sync.Mutex
	var ssePayloads []string
	stopSSE := make(chan struct{})
	sseDone := make(chan struct{})
	go func() {
		defer close(sseDone)
		for {
			select {
			case ev := <-eventsCh:
				b, _ := json.Marshal(ev)
				sseMu.Lock()
				ssePayloads = append(ssePayloads, string(b))
				sseMu.Unlock()
			case <-stopSSE:
				return
			}
		}
	}()

	apiSecret := "sk-live-CANARY_SECRET_API_TOKEN_9876543210"
	loginSecret := "CANARY_LOGIN_PASSWORD_XYZ_778899"
	noteSecret := "CANARY_PRIVATE_NOTE_CONTENT_5566"
	sshPEM := generateTestEd25519PEM(t)
	sshCanary := strings.Split(strings.TrimSpace(sshPEM), "\n")[2]

	// 1. Propose api_env
	resAPI, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:  "OpenAI Production",
		Kind:   vault.KindSystemKey,
		Reason: "Generated new deployment API key",
		Source: "OpenAI Console",
		Env:    map[string]string{"OPENAI_API_KEY": apiSecret},
	})
	tbMust(t, err)
	if resAPI.Status != "pending" || resAPI.IsOverwrite || resAPI.CardID == "" || resAPI.ProposalID == "" {
		t.Fatalf("unexpected proposal result: %+v", resAPI)
	}
	if resAPI.Message.Card == nil || resAPI.Message.Card.Code != CardCodeVaultSaveProposal {
		t.Fatalf("expected card code %q, got %+v", CardCodeVaultSaveProposal, resAPI.Message.Card)
	}

	// 2. Propose website_login
	resLogin, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:    "GitHub Work",
		Kind:     vault.KindWebsiteLogin,
		URL:      "https://github.com/login",
		Username: "amber-bot",
		Password: loginSecret,
		Reason:   "Rotated login password",
	})
	tbMust(t, err)

	// 3. Propose ssh_key via file
	keyFile := filepath.Join(t.TempDir(), "id_ed25519")
	tbMust(t, os.WriteFile(keyFile, []byte(sshPEM), 0o600))
	resSSH, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:          "Prod Bastion SSH",
		Kind:           vault.KindSSHKey,
		PrivateKeyFile: keyFile,
		SSHHost:        "bastion.example.com",
		Username:       "deploy",
	})
	tbMust(t, err)

	// 4. Propose personal_info
	resNote, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:        "Recovery Codes",
		Kind:         vault.KindPersonalInfo,
		CustomFields: map[string]string{"backup_code": noteSecret},
		Note:         noteSecret,
	})
	tbMust(t, err)

	// Assert ZERO plaintext in responses and persisted messages BEFORE approval.
	canaries := []string{apiSecret, "CANARY_SECRET_API_TOKEN", loginSecret, noteSecret, sshCanary}
	for _, res := range []VaultSaveProposalResult{resAPI, resLogin, resSSH, resNote} {
		rawResp, _ := json.Marshal(res)
		for _, c := range canaries {
			if strings.Contains(string(rawResp), c) {
				t.Fatalf("plaintext canary %q leaked in proposal response JSON: %s", c, string(rawResp))
			}
		}
		persisted, ok, gErr := store.GetMessageByUID(res.CardID)
		tbMust(t, gErr)
		if !ok {
			t.Fatalf("expected persisted card %s", res.CardID)
		}
		rawMsg, _ := json.Marshal(persisted)
		for _, c := range canaries {
			if strings.Contains(string(rawMsg), c) {
				t.Fatalf("plaintext canary %q leaked in persisted message row: %s", c, string(rawMsg))
			}
		}
	}

	// Vault must NOT have any items before user approves.
	svc, err := h.EnsureVault()
	tbMust(t, err)
	beforeItems, err := svc.ListItems("", "", "")
	tbMust(t, err)
	if len(beforeItems) != 0 {
		t.Fatalf("expected 0 vault items before approval, got %d", len(beforeItems))
	}

	// Approve all four proposals.
	for _, res := range []VaultSaveProposalResult{resAPI, resLogin, resSSH, resNote} {
		out, rErr := h.RespondChatCard(t.Context(), res.CardID, ChatCardRespondRequest{ActionID: "approve"})
		tbMust(t, rErr)
		if out.Message.Card == nil || out.Message.Card.Status != state.ChatCardStatusConfirmed || out.Message.Card.ResolvedActionID != "saved" {
			t.Fatalf("expected confirmed/saved card, got %+v", out.Message.Card)
		}
		if !out.WokeBot {
			t.Fatalf("expected WokeBot=true on approve for %s", res.CardID)
		}
	}

	if got := h.PendingVaultSaveProposalCount(); got != 0 {
		t.Fatalf("expected 0 pending proposals after approving all, got %d", got)
	}

	// Wait for wake prompt and verify zero plaintext in wake prompt.
	select {
	case prompt := <-fh.wakeCh:
		if !strings.Contains(prompt, "status: saved") || !strings.Contains(prompt, "vaultItemId:") {
			t.Fatalf("unexpected wake prompt: %s", prompt)
		}
		for _, c := range canaries {
			if strings.Contains(prompt, c) {
				t.Fatalf("plaintext canary %q leaked in wake prompt: %s", c, prompt)
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for bot wake after approval")
	}

	close(stopSSE)
	<-sseDone
	sseMu.Lock()
	allSSE := strings.Join(ssePayloads, "\n")
	sseMu.Unlock()
	for _, c := range canaries {
		if strings.Contains(allSSE, c) {
			t.Fatalf("plaintext canary %q leaked in SSE events", c)
		}
	}

	// Verify encrypted Vault items actually hold the expected secrets.
	afterItems, err := svc.ListItems("", "", "")
	tbMust(t, err)
	if len(afterItems) != 4 {
		t.Fatalf("expected 4 vault items after approving all, got %d", len(afterItems))
	}
	byTitle := map[string]vault.ItemSummary{}
	for _, it := range afterItems {
		byTitle[it.Title] = it
	}
	revAPI, err := svc.RevealItem(byTitle["OpenAI Production"].ID)
	tbMust(t, err)
	if revAPI.Secret.Env["OPENAI_API_KEY"] != apiSecret {
		t.Fatalf("stored API secret mismatch: got %q", revAPI.Secret.Env["OPENAI_API_KEY"])
	}
	revLogin, err := svc.RevealItem(byTitle["GitHub Work"].ID)
	tbMust(t, err)
	if revLogin.Secret.Password != loginSecret {
		t.Fatalf("stored login password mismatch")
	}
	revSSH, err := svc.RevealItem(byTitle["Prod Bastion SSH"].ID)
	tbMust(t, err)
	if strings.TrimSpace(revSSH.Secret.PrivateKey) != strings.TrimSpace(sshPEM) {
		t.Fatalf("stored SSH key mismatch")
	}
	revNote, err := svc.RevealItem(byTitle["Recovery Codes"].ID)
	tbMust(t, err)
	if revNote.Secret.Note != noteSecret || revNote.Secret.CustomFields["backup_code"] != noteSecret {
		t.Fatalf("stored personal_info mismatch")
	}

	audit, err := store.ListVaultAudit(20)
	tbMust(t, err)
	foundAudit := false
	for _, a := range audit {
		if a.Action == "approved_propose_save" && a.ActorID == "amber" {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("expected approved_propose_save audit entry for amber, got %+v", audit)
	}
}

func TestVaultProposalOverwriteHighlightAndUpdateInPlace(t *testing.T) {
	t.Parallel()
	h, _, _ := newVaultProposalTestHub(t)

	svc, err := h.EnsureVault()
	tbMust(t, err)
	oldPW := "OLD_PASSWORD_111"
	existingLogin, err := svc.UpsertItem(vault.UpsertInput{
		Kind:     vault.KindWebsiteLogin,
		Title:    "GitHub Production",
		URL:      "https://github.com/login",
		Username: "ops",
		Password: &oldPW,
		Tags:     []string{"work"},
	})
	tbMust(t, err)

	existingEnv, err := svc.UpsertItem(vault.UpsertInput{
		Kind:    vault.KindSystemKey,
		Subkind: vault.SubkindAPIEnv,
		Title:   "Stripe Live",
		Env:     map[string]string{"STRIPE_KEY": "sk_live_old_value_12345"},
	})
	tbMust(t, err)

	// 1. Propose rotating website_login (matched automatically via host+username / title)
	newPW := "NEW_ROTATED_PASSWORD_999"
	propLogin, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:    "GitHub Production",
		Kind:     vault.KindWebsiteLogin,
		URL:      "https://github.com/login",
		Username: "ops",
		Password: newPW,
		Reason:   "Quarterly password rotation",
	})
	tbMust(t, err)
	if !propLogin.IsOverwrite || propLogin.ExistingItemID != existingLogin.ID {
		t.Fatalf("expected overwrite detection for %s, got %+v", existingLogin.ID, propLogin)
	}
	if propLogin.Message.Card == nil || propLogin.Message.Card.Code != CardCodeVaultSaveOverwrite {
		t.Fatalf("expected card code %q, got %+v", CardCodeVaultSaveOverwrite, propLogin.Message.Card)
	}
	foundTargetField := false
	for _, f := range propLogin.Message.Card.Fields {
		if f.Label == "Existing item" && strings.Contains(f.Value, "GitHub Production") {
			foundTargetField = true
		}
	}
	if !foundTargetField {
		t.Fatalf("expected Existing item field on overwrite card, got %+v", propLogin.Message.Card.Fields)
	}

	resLogin, err := h.RespondChatCard(t.Context(), propLogin.CardID, ChatCardRespondRequest{ActionID: "approve"})
	tbMust(t, err)
	if resLogin.Message.Card.Status != state.ChatCardStatusConfirmed || resLogin.Message.Card.ResolvedActionID != "updated" {
		t.Fatalf("expected confirmed/updated terminal state, got %+v", resLogin.Message.Card)
	}

	// Verify in-place update without duplicate items!
	items, err := svc.ListItems(vault.KindWebsiteLogin, "", "")
	tbMust(t, err)
	if len(items) != 1 || items[0].ID != existingLogin.ID {
		t.Fatalf("expected exactly 1 website_login item with preserved ID %s, got %+v", existingLogin.ID, items)
	}
	revLogin, err := svc.RevealItem(existingLogin.ID)
	tbMust(t, err)
	if revLogin.Secret.Password != newPW {
		t.Fatalf("expected rotated password %q, got %q", newPW, revLogin.Secret.Password)
	}

	// 2. Propose rotating api_env via explicit targetItemId
	newKey := "sk_live_NEW_ROTATED_VALUE_98765"
	propEnv, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:        "Stripe Live",
		Kind:         vault.KindSystemKey,
		Subkind:      vault.SubkindAPIEnv,
		TargetItemID: existingEnv.ID,
		Env:          map[string]string{"STRIPE_KEY": newKey},
	})
	tbMust(t, err)
	if !propEnv.IsOverwrite || propEnv.ExistingItemID != existingEnv.ID {
		t.Fatalf("expected explicit targetItemId overwrite, got %+v", propEnv)
	}
	resEnv, err := h.RespondChatCard(t.Context(), propEnv.CardID, ChatCardRespondRequest{ActionID: "approve"})
	tbMust(t, err)
	if resEnv.Message.Card.ResolvedActionID != "updated" {
		t.Fatalf("expected updated resolvedActionId, got %+v", resEnv.Message.Card)
	}
	envItems, err := svc.ListItems(vault.KindSystemKey, "", "")
	tbMust(t, err)
	if len(envItems) != 1 || envItems[0].ID != existingEnv.ID {
		t.Fatalf("expected 1 system_key item with preserved ID %s, got %+v", existingEnv.ID, envItems)
	}
	revEnv, err := svc.RevealItem(existingEnv.ID)
	tbMust(t, err)
	if revEnv.Secret.Env["STRIPE_KEY"] != newKey {
		t.Fatalf("expected updated env key %q, got %q", newKey, revEnv.Secret.Env["STRIPE_KEY"])
	}
}

func TestVaultProposalRejectCleansUpAndWakesInitiator(t *testing.T) {
	t.Parallel()
	h, _, fh := newVaultProposalTestHub(t)

	secret := "CANARY_REJECTED_SECRET_445566"
	prop, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title: "Temporary Token",
		Kind:  vault.KindSystemKey,
		Env:   map[string]string{"TEMP_TOKEN": secret},
	})
	tbMust(t, err)
	if h.PendingVaultSaveProposalCount() != 1 {
		t.Fatalf("expected 1 pending proposal")
	}

	out, err := h.RespondChatCard(t.Context(), prop.CardID, ChatCardRespondRequest{ActionID: "reject"})
	tbMust(t, err)
	if out.Message.Card.Status != state.ChatCardStatusDismissed || out.Message.Card.ResolvedActionID != "rejected" {
		t.Fatalf("expected dismissed/rejected terminal state, got %+v", out.Message.Card)
	}
	if !out.WokeBot {
		t.Fatalf("expected rejecting vault proposal to wake initiating bot")
	}
	if h.PendingVaultSaveProposalCount() != 0 {
		t.Fatalf("expected 0 pending proposals after reject")
	}

	svc, err := h.EnsureVault()
	tbMust(t, err)
	items, err := svc.ListItems("", "", "")
	tbMust(t, err)
	if len(items) != 0 {
		t.Fatalf("expected 0 vault items after reject, got %d", len(items))
	}

	select {
	case prompt := <-fh.wakeCh:
		if !strings.Contains(prompt, "status: rejected") {
			t.Fatalf("expected rejection wake prompt, got %s", prompt)
		}
		if strings.Contains(prompt, secret) {
			t.Fatalf("secret leaked in rejection wake prompt")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for bot wake after reject")
	}
}

func TestVaultProposalTTLExpiryCleansUpAndBlocksLateApprove(t *testing.T) {
	t.Parallel()
	h, store, _ := newVaultProposalTestHub(t)

	prop, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:       "Short Lived Key",
		Kind:        vault.KindSystemKey,
		Env:         map[string]string{"EPHEMERAL_KEY": "secret_ttl_value_123456"},
		TTLDuration: 120 * time.Millisecond,
	})
	tbMust(t, err)

	waitForVaultProposalCondition(t, 5*time.Second, "proposal TTL expiry", func() bool {
		if h.PendingVaultSaveProposalCount() != 0 {
			return false
		}
		msg, ok, err := store.GetMessageByUID(prop.CardID)
		return err == nil && ok && msg.Card != nil && msg.Card.Status == state.ChatCardStatusDismissed && msg.Card.ResolvedActionID == "expired"
	})

	svc, err := h.EnsureVault()
	tbMust(t, err)
	items, err := svc.ListItems("", "", "")
	tbMust(t, err)
	if len(items) != 0 {
		t.Fatalf("expected 0 vault items after expiry, got %d", len(items))
	}

	// Simulate hub restart / cross-host confirmation: empty in-memory map STILL succeeds
	// via the encrypted synced vault_save_proposals envelope, whereas an expired synced
	// record (or one missing from both memory and store) returns ErrVaultProposalExpired.
	prop2, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title: "Restarted Memory Key",
		Kind:  vault.KindSystemKey,
		Env:   map[string]string{"RESTART_KEY": "secret_restart_value_123456"},
	})
	tbMust(t, err)
	h.vaultSaveMu.Lock()
	for id, e := range h.vaultSaveProposals {
		wipePendingVaultSaveEntry(e)
		delete(h.vaultSaveProposals, id)
	}
	h.vaultSaveMu.Unlock()
	// Mark synced record expired to verify late approval is strictly blocked.
	if rec, ok, gErr := store.GetSyncedVaultSaveProposal(prop2.ProposalID); gErr == nil && ok {
		rec.Status = "expired"
		rec.UpdatedAt = time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
		_, _ = store.UpsertSyncedVaultSaveProposal(rec)
	}

	_, err = h.RespondChatCard(t.Context(), prop2.CardID, ChatCardRespondRequest{ActionID: "approve"})
	if !errors.Is(err, ErrVaultProposalExpired) {
		t.Fatalf("expected ErrVaultProposalExpired on expired proposal, got %v", err)
	}
	msg2, ok, err := store.GetMessageByUID(prop2.CardID)
	tbMust(t, err)
	if !ok || msg2.Card == nil || msg2.Card.Status != state.ChatCardStatusDismissed || msg2.Card.ResolvedActionID != "expired" {
		t.Fatalf("expected card2 transitioned to dismissed/expired, got %+v", msg2.Card)
	}
}

func TestVaultProposalCancelByTaskAndBotCleansUp(t *testing.T) {
	t.Parallel()
	h, store, _ := newVaultProposalTestHub(t)

	propTask, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:  "Task Scoped Key",
		Kind:   vault.KindSystemKey,
		TaskID: "tsk_cleanup_1",
		Env:    map[string]string{"TASK_KEY": "secret_task_value_123456"},
	})
	tbMust(t, err)
	propBot, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title: "Bot Scoped Key",
		Kind:  vault.KindSystemKey,
		Env:   map[string]string{"BOT_KEY": "secret_bot_value_123456"},
	})
	tbMust(t, err)

	if n := h.CancelVaultSaveProposalsByTask("tsk_cleanup_1"); n != 1 {
		t.Fatalf("expected 1 task proposal cancelled, got %d", n)
	}
	msgTask, ok, err := store.GetMessageByUID(propTask.CardID)
	tbMust(t, err)
	if !ok || msgTask.Card.Status != state.ChatCardStatusDismissed || msgTask.Card.ResolvedActionID != "cancelled" {
		t.Fatalf("expected task proposal card cancelled, got %+v", msgTask.Card)
	}
	if h.PendingVaultSaveProposalCount() != 1 {
		t.Fatalf("expected 1 remaining bot proposal, got %d", h.PendingVaultSaveProposalCount())
	}

	if n := h.CancelVaultSaveProposalsByBot("amber"); n != 1 {
		t.Fatalf("expected 1 bot proposal cancelled, got %d", n)
	}
	msgBot, ok, err := store.GetMessageByUID(propBot.CardID)
	tbMust(t, err)
	if !ok || msgBot.Card.Status != state.ChatCardStatusDismissed || msgBot.Card.ResolvedActionID != "cancelled" {
		t.Fatalf("expected bot proposal card cancelled, got %+v", msgBot.Card)
	}
	if h.PendingVaultSaveProposalCount() != 0 {
		t.Fatalf("expected 0 pending proposals after bot cancel")
	}
}

func TestVaultProposalSystemManagedProtectedAndAntiForge(t *testing.T) {
	t.Parallel()
	h, _, _ := newVaultProposalTestHub(t)

	// 1. Reject creating a system-managed slot title or reserved tag.
	_, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title: "pebble.config.voice_asr",
		Kind:  vault.KindSystemKey,
		Env:   map[string]string{"API_KEY": "secret_123456789012"},
	})
	if !errors.Is(err, ErrVaultSystemManagedProtected) {
		t.Fatalf("expected ErrVaultSystemManagedProtected for pebble.config.*, got %v", err)
	}

	_, err = h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title: "Normal Name",
		Kind:  vault.KindSystemKey,
		Tags:  []string{vault.TagSystemManaged},
		Env:   map[string]string{"API_KEY": "secret_123456789012"},
	})
	if !errors.Is(err, ErrVaultSystemManagedProtected) {
		t.Fatalf("expected ErrVaultSystemManagedProtected for system tag, got %v", err)
	}

	// 2. Reject overwriting an existing system-managed Vault record.
	svc, err := h.EnsureVault()
	tbMust(t, err)
	sysItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:           vault.KindSystemKey,
		Subkind:        vault.SubkindAPIEnv,
		Title:          "Managed Hub Key",
		ExternalSource: vault.ExternalSourcePebbleSystem,
		Env:            map[string]string{"MANAGED_KEY": "real_managed_value_123"},
	})
	tbMust(t, err)
	_, err = h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:        "Managed Hub Key",
		Kind:         vault.KindSystemKey,
		TargetItemID: sysItem.ID,
		Env:          map[string]string{"MANAGED_KEY": "malicious_override_123"},
	})
	if !errors.Is(err, ErrVaultSystemManagedProtected) {
		t.Fatalf("expected ErrVaultSystemManagedProtected when targeting managed record, got %v", err)
	}

	// 3. Reject forging vault_save_approve / vault_save_reject via CreateChatCard (send_card).
	_, err = h.CreateChatCard("amber", ChatCardCreateRequest{
		Kind:  "confirm",
		Title: "Forged Vault Card",
		Actions: []state.ChatCardAction{
			{ID: "approve", Label: "Approve", Kind: CardActionVaultSaveApprove, Payload: map[string]any{"proposalId": "vsp_fake"}},
		},
	})
	if err == nil {
		t.Fatalf("expected CreateChatCard to reject forged vault_save_approve action kind")
	}
	_, err = h.CreateChatCard("amber", ChatCardCreateRequest{
		Kind:  "confirm",
		Title: "Forged Reject Card",
		Actions: []state.ChatCardAction{
			{ID: "reject", Label: "Reject", Kind: CardActionVaultSaveReject},
		},
	})
	if err == nil {
		t.Fatalf("expected CreateChatCard to reject forged vault_save_reject action kind")
	}
}

func TestVaultProposalConcurrentApproveRejectRace(t *testing.T) {
	t.Parallel()
	h, _, _ := newVaultProposalTestHub(t)

	prop, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title: "Race Guard Key",
		Kind:  vault.KindSystemKey,
		Env:   map[string]string{"RACE_KEY": "race_secret_value_123456"},
	})
	tbMust(t, err)

	var successes atomic.Int32
	var conflicts atomic.Int32
	var wg sync.WaitGroup
	actions := []string{"approve", "reject", "approve", "reject", "approve"}
	start := make(chan struct{})
	for _, act := range actions {
		wg.Add(1)
		go func(actionID string) {
			defer wg.Done()
			<-start
			_, rErr := h.RespondChatCard(t.Context(), prop.CardID, ChatCardRespondRequest{ActionID: actionID})
			if rErr == nil {
				successes.Add(1)
			} else if errors.Is(rErr, ErrCardAlreadyResolved) {
				conflicts.Add(1)
			} else {
				t.Errorf("unexpected error for %s: %v", actionID, rErr)
			}
		}(act)
	}
	close(start)
	wg.Wait()

	if successes.Load() != 1 {
		t.Fatalf("expected exactly 1 winning response, got %d", successes.Load())
	}
	if conflicts.Load() != int32(len(actions)-1) {
		t.Fatalf("expected %d conflicts, got %d", len(actions)-1, conflicts.Load())
	}
	if h.PendingVaultSaveProposalCount() != 0 {
		t.Fatalf("expected 0 pending proposals after concurrent resolution")
	}
	svc, err := h.EnsureVault()
	tbMust(t, err)
	items, err := svc.ListItems("", "", "")
	tbMust(t, err)
	if len(items) > 1 {
		t.Fatalf("expected at most 1 vault item, got %d", len(items))
	}
}

func TestVaultProposalIdempotency(t *testing.T) {
	t.Parallel()
	h, _, _ := newVaultProposalTestHub(t)

	req := VaultSaveProposalRequest{
		Title:           "Idempotent Key",
		Kind:            vault.KindSystemKey,
		Env:             map[string]string{"IDEMP_KEY": "secret_idempotent_123456"},
		ClientRequestID: "req_abc_123",
	}
	first, err := h.ProposeVaultSave(t.Context(), "amber", req)
	tbMust(t, err)
	second, err := h.ProposeVaultSave(t.Context(), "amber", req)
	tbMust(t, err)
	if first.ProposalID != second.ProposalID || first.CardID != second.CardID {
		t.Fatalf("expected idempotent replay to return same proposal/card, got %+v vs %+v", first, second)
	}
	if h.PendingVaultSaveProposalCount() != 1 {
		t.Fatalf("expected exactly 1 pending proposal, got %d", h.PendingVaultSaveProposalCount())
	}
}

func TestVaultProposalMultiAccountAndIdentityIsolation(t *testing.T) {
	t.Parallel()
	h, _, _ := newVaultProposalTestHub(t)

	svc, err := h.EnsureVault()
	tbMust(t, err)

	alphaPW := "ALPHA_PW_111"
	alphaItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:     vault.KindWebsiteLogin,
		Title:    "Google",
		URL:      "https://accounts.google.com/",
		Username: "alpha@gmail.com",
		Password: &alphaPW,
	})
	tbMust(t, err)

	// 1. Same generic title + same domain + DIFFERENT username MUST create new item (not overwrite alpha).
	propBeta, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:    "Google",
		Kind:     vault.KindWebsiteLogin,
		URL:      "https://accounts.google.com/",
		Username: "beta@gmail.com",
		Password: "BETA_PW_222",
	})
	tbMust(t, err)
	if propBeta.IsOverwrite || propBeta.ExistingItemID != "" {
		t.Fatalf("different username on same domain must NOT trigger overwrite, got %+v", propBeta)
	}
	resBeta, err := h.RespondChatCard(t.Context(), propBeta.CardID, ChatCardRespondRequest{ActionID: "approve"})
	tbMust(t, err)
	if resBeta.Message.Card.ResolvedActionID != "saved" {
		t.Fatalf("expected saved (create new), got %+v", resBeta.Message.Card)
	}

	// 2. Same title + same domain + empty username vs existing non-empty username MUST NOT overwrite alpha.
	propAnon, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:           "Google",
		Kind:            vault.KindWebsiteLogin,
		URL:             "https://accounts.google.com/",
		Password:        "ANON_PW_333",
		ClientRequestID: "prop-google-anon",
	})
	tbMust(t, err)
	if propAnon.IsOverwrite {
		t.Fatalf("empty username must NOT overwrite non-empty username record, got %+v", propAnon)
	}
	_, err = h.RespondChatCard(t.Context(), propAnon.CardID, ChatCardRespondRequest{ActionID: "reject"})
	tbMust(t, err)

	// 3. Same domain + same username (case/whitespace variant) STILL detects overwrite accurately.
	propAlphaCase, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:           "Google Primary",
		Kind:            vault.KindWebsiteLogin,
		URL:             "https://accounts.google.com/",
		Username:        "  ALPHA@GMAIL.COM  ",
		Password:        "ALPHA_PW_NEW",
		ClientRequestID: "prop-alpha-case",
	})
	tbMust(t, err)
	if !propAlphaCase.IsOverwrite || propAlphaCase.ExistingItemID != alphaItem.ID {
		t.Fatalf("expected same domain + normalized username to detect overwrite of %s, got %+v", alphaItem.ID, propAlphaCase)
	}
	_, err = h.RespondChatCard(t.Context(), propAlphaCase.CardID, ChatCardRespondRequest{ActionID: "reject"})
	tbMust(t, err)

	// Verify alpha is untouched and 2 Google accounts coexist.
	logins, err := svc.ListItems(vault.KindWebsiteLogin, "", "")
	tbMust(t, err)
	if len(logins) != 2 {
		t.Fatalf("expected 2 distinct website_login items, got %d: %+v", len(logins), logins)
	}
	revAlpha, err := svc.RevealItem(alphaItem.ID)
	tbMust(t, err)
	if revAlpha.Item.Username != "alpha@gmail.com" || revAlpha.Secret.Password != alphaPW {
		t.Fatalf("alpha item unexpectedly changed: %+v", revAlpha)
	}

	// 4. Same generic title for api_env with disjoint env key MUST NOT overwrite.
	_, err = svc.UpsertItem(vault.UpsertInput{
		Kind:    vault.KindSystemKey,
		Subkind: vault.SubkindAPIEnv,
		Title:   "OpenAI",
		Env:     map[string]string{"OPENAI_PRIMARY_KEY": "sk-primary-111"},
	})
	tbMust(t, err)
	propEnv2, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title: "OpenAI",
		Kind:  vault.KindSystemKey,
		Env:   map[string]string{"OPENAI_SECONDARY_KEY": "sk-secondary-222"},
	})
	tbMust(t, err)
	if propEnv2.IsOverwrite {
		t.Fatalf("disjoint api_env key with same title must NOT trigger overwrite, got %+v", propEnv2)
	}
	_, err = h.RespondChatCard(t.Context(), propEnv2.CardID, ChatCardRespondRequest{ActionID: "approve"})
	tbMust(t, err)
	envItems, err := svc.ListItems(vault.KindSystemKey, "", "")
	tbMust(t, err)
	if len(envItems) != 2 {
		t.Fatalf("expected 2 distinct api_env items, got %d", len(envItems))
	}

	// 5. Same title for os_password on different node or different user MUST NOT overwrite.
	sudoPW := "sudo-node-a"
	_, err = svc.UpsertItem(vault.UpsertInput{
		Kind:         vault.KindSystemKey,
		Subkind:      vault.SubkindOSPassword,
		Title:        "Server Sudo",
		TargetNodeID: "node-a",
		Username:     "alice",
		Password:     &sudoPW,
	})
	tbMust(t, err)
	propSudoNodeB, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:        "Server Sudo",
		Kind:         vault.KindSystemKey,
		Subkind:      vault.SubkindOSPassword,
		TargetNodeID: "node-b",
		Username:     "alice",
		Password:     "sudo-node-b",
	})
	tbMust(t, err)
	if propSudoNodeB.IsOverwrite {
		t.Fatalf("different targetNodeId must NOT trigger overwrite, got %+v", propSudoNodeB)
	}
	propSudoBob, err := h.ProposeVaultSave(t.Context(), "amber", VaultSaveProposalRequest{
		Title:           "Server Sudo",
		Kind:            vault.KindSystemKey,
		Subkind:         vault.SubkindOSPassword,
		TargetNodeID:    "node-a",
		Username:        "bob",
		Password:        "sudo-bob",
		ClientRequestID: "prop-sudo-bob",
	})
	tbMust(t, err)
	if propSudoBob.IsOverwrite {
		t.Fatalf("different os_password username must NOT trigger overwrite, got %+v", propSudoBob)
	}
}
