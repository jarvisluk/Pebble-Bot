package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newSecretTestHub(t *testing.T) (*Hub, *state.Store, string) {
	t.Helper()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t, "new store: %v"), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t, "new message store: %v"), harness.NewRegistry()
	reg.Register(&questionTestHarness{
		run: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(h.Close)
	return h, store, tmp
}
func TestHubSecretFileLifecycleAndReceipt(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	falseVal, trueVal, done, errCh := false, true, make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Acme Console", Reason: "Sign in to download invoices", Preset: SecretPresetWebsiteLogin, URL: "https://console.acme.com/login", Fields: []SecretFieldInput{{Name: "email", Label: "Email", Kind: "email", Secret: &falseVal, Required: &trueVal}, {Name: "password", Label: "Password", Kind: "password", Secret: &trueVal, Required: &trueVal}}})
		done <- res
		errCh <- err
	}()
	var pending PendingSecretRequest
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListSecrets("ops"); len(items) == 1 {
			pending = items[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, pending.ID == "", "expected pending secret request")
	tbFailIf(t, pending.Host != "console.acme.com", "expected host console.acme.com, got %q", pending.Host)
	items, err := h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{Action: "submit", Values: map[string]string{"email": "alice@acme.com", "password": "s3cr3t-value-xyz"}})
	tbFailIf(t, err != nil, "RespondSecret: %v", err)
	tbFailIf(t, len(items) != 0, "expected 0 remaining secrets, got %d", len(items))
	if _, err := h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{Action: "decline"}); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound on duplicate respond, got %v", err)
	}
	res := <-done
	tbMustf(t, <-errCh, "RequestSecret err: %v")
	tbFailIf(t, res.Status != SecretStatusSaved, "expected saved status, got %+v", res)
	rawPass, err := os.ReadFile(res.Files["password"])
	tbFailIf(t, err != nil, "read password file: %v", err)
	tbFailIf(t, string(rawPass) != "s3cr3t-value-xyz", "unexpected secret file contents")
	msgs, _ := h.Messages("ops", 20)
	foundReceipt := false
	for _, m := range msgs {
		tbFailIf(t, strings.Contains(m.Text, "s3cr3t-value-xyz"), "secret leaked into message text: %+v", m)
		if m.Card != nil && m.Card.Kind == "secret_receipt" && m.Card.ResolvedActionID == SecretStatusSaved {
			foundReceipt = true
		}
	}
	tbFailIf(t, !foundReceipt, "expected non-secret receipt card in chat history, got %+v", msgs)
	removed, err := h.RevokeSecret(context.Background(), res.SecretID)
	tbFailIf(t, err != nil || removed != 2, "expected revoke to remove 2 files, got removed=%d err=%v", removed, err)
	if _, err := os.Stat(res.Files["password"]); !os.IsNotExist(err) {
		t.Fatalf("expected revoked secret file removed, err=%v", err)
	}
}
func TestHubSecretRefConsumedByMemoryConfig(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	done := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Embedding API Key", Delivery: SecretDeliveryRef, Preset: SecretPresetAPIToken})
		done <- res
	}()
	var id string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListSecrets("ops"); len(items) == 1 {
			id = items[0].ID
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, id == "", "expected pending secretRef request")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), id, SecretRespondParams{Action: "submit", Value: "sk-embed-test-123"})), "RespondSecret: %v")
	res := <-done
	tbFailIf(t, res.SecretRef == "", "expected secretRef, got %+v", res)
	ref, enabled, baseURL, model := res.SecretRef, true, "http://127.0.0.1:1/v1", "emb-1"
	tbMustf(t, h.SetMemoryConfig(MemoryConfigPatch{Embedding: &MemoryEmbedConfigPatch{Enabled: &enabled, BaseURL: &baseURL, Model: &model, APIKey: &ref}}), "SetMemoryConfig with secretRef: %v")
	tbFailIf(t, h.cfg.Memory.Embedding.APIKey != "sk-embed-test-123", "expected secretRef resolved into embedding apiKey, got %q", h.cfg.Memory.Embedding.APIKey)
	tbFailIf(t, h.SetMemoryConfig(MemoryConfigPatch{Embedding: &MemoryEmbedConfigPatch{APIKey: &ref}}) == nil, "expected second consumption of one-time secretRef to fail")
}
func TestHubSecretSubBotWaitingAndInterruptIsolation(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	tk := state.BotTask{ID: "tsk_sec_1", BotID: "ops", Kind: state.TaskKindWorker, Title: "Deploy", Alias: "deployer", Prompt: "deploy", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk)), "create task: %v")
	subDone := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{TaskID: tk.ID, Label: "Server sudo password", Preset: SecretPresetTerminal})
		subDone <- res
	}()
	mainDone := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Main session token", Preset: SecretPresetAPIToken})
		mainDone <- res
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, _ := h.GetTask(tk.ID); len(h.ListSecrets("ops")) == 2 && cur != nil && cur.Status == state.TaskStatusWaitingSecret {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(h.ListSecrets("ops")) != 2 {
		t.Fatalf("expected 2 pending secrets, got %d", len(h.ListSecrets("ops")))
	}
	if cur, _ := h.GetTask(tk.ID); cur == nil || cur.Status != state.TaskStatusWaitingSecret {
		t.Fatalf("expected task status waiting_secret, got %+v", cur)
	}
	if cancelled := h.cancelMainSessionSecretsByBot("ops"); cancelled != 1 {
		t.Fatalf("expected only main session secret cancelled, got %d", cancelled)
	}
	mainRes := <-mainDone
	tbFailIf(t, mainRes.Status != SecretStatusCancelled, "expected main secret cancelled, got %+v", mainRes)
	rem := h.ListSecrets("ops")
	tbFailIf(t, len(rem) != 1 || rem[0].TaskID != tk.ID, "sub-bot secret must survive main session interrupt, got %+v", rem)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), rem[0].ID, SecretRespondParams{Action: "takeover"})), "takeover respond: %v")
	subRes := <-subDone
	tbFailIf(t, subRes.Status != SecretStatusTakeoverRequested, "expected takeover_requested, got %+v", subRes)
	if cur, _ := h.GetTask(tk.ID); cur == nil || cur.Status != state.TaskStatusRunning {
		t.Fatalf("expected task status restored to running, got %+v", cur)
	}
}
func TestHubSecretResolveTargetNormalizesVirtualAndHostTargets(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	selfID := h.HostID()
	for _, raw := range []string{"", "local", "virtual:1", "local:virtual:2", "host:" + selfID, "host:" + selfID + ":virtual:1"} {
		nodeID, nodeName, err := h.resolveSecretNodeTarget(raw, "")
		tbFailIf(t, err != nil || nodeID != "local" || nodeName != "", "resolveSecretNodeTarget(%q) = (%q, %q, %v), want (local, \"\", nil)", raw, nodeID, nodeName, err)
	}
	tk := state.BotTask{ID: "tsk_virt_1", BotID: "ops", Kind: state.TaskKindDesktop, Title: "Virtual browser", Prompt: "login", DeviceID: "virtual:1", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk)), "create task: %v")
	if nodeID, _, err := h.resolveSecretNodeTarget("", tk.ID); err != nil || nodeID != "local" {
		t.Fatalf("resolveSecretNodeTarget from virtual task = (%q, %v), want (local, nil)", nodeID, err)
	}
}
func TestHubSecretWaitPausesMainSessionTurnTimeout(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	h.lanesMu.RLock()
	lane := h.lanes["ops"]
	h.lanesMu.RUnlock()
	tbFailNowIf(t, lane == nil, "expected ops lane")
	baseCtx, group := harness.WithTurnTimeoutPauseGroup(context.Background())
	turnCtx, cancelTurn := harness.NewPausableTimeout(baseCtx, 800*time.Millisecond)
	defer cancelTurn()
	lane.cancelMu.Lock()
	lane.activePauseGroup = group
	lane.cancelMu.Unlock()
	defer func() {
		lane.cancelMu.Lock()
		lane.activePauseGroup = nil
		lane.cancelMu.Unlock()
	}()
	done := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Portal Login", Preset: SecretPresetWebsiteLogin})
		done <- res
	}()
	var secretID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListSecrets("ops"); len(items) == 1 {
			secretID = items[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, secretID == "", "expected pending secret")
	time.Sleep(1000 * time.Millisecond)
	tbMustf(t, turnCtx.Err(), "expected main-session turn timeout to stay paused while waiting on secret card, got %v")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), secretID, SecretRespondParams{Action: "submit", Value: "pw-ok"})), "RespondSecret: %v")
	res := <-done
	tbFailIf(t, res.Status != SecretStatusSaved, "expected saved status, got %+v", res)
}

func TestHubSecretRoutineTaskAllowedAndNoDefaultTimeout(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	tk := state.BotTask{ID: "tsk_routine_sec", BotID: "ops", Kind: state.TaskKindRoutine, Title: "Nightly Sync", Prompt: "sync", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk)), "create routine task: %v")
	done, errCh := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{TaskID: tk.ID, Label: "Sync Token", Preset: SecretPresetAPIToken})
		done <- res
		errCh <- err
	}()
	var pending PendingSecretRequest
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, _ := h.GetTask(tk.ID); len(h.ListSecrets("ops")) == 1 && cur != nil && cur.Status == state.TaskStatusWaitingSecret {
			pending = h.ListSecrets("ops")[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, pending.ID == "", "expected routine task to surface pending secret request")
	tbFailIf(t, pending.TimeoutSec != 0 || pending.ExpiresAt != "", "expected no default auto-expiry timeout, got timeoutSec=%d expiresAt=%q", pending.TimeoutSec, pending.ExpiresAt)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{Action: "submit", Value: "tok-routine-1"})), "RespondSecret: %v")
	res := <-done
	tbMustf(t, <-errCh, "RequestSecret err: %v")
	tbFailIf(t, res.Status != SecretStatusSaved, "expected saved status, got %+v", res)
	if cur, _ := h.GetTask(tk.ID); cur == nil || cur.Status != state.TaskStatusRunning {
		t.Fatalf("expected routine task status restored to running, got %+v", cur)
	}
}

func TestHubSecretExplicitTimeoutSetsExpiresAtAndClamps(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(ctx, "ops", SecretRequestParams{Label: "Short OTP", Preset: SecretPresetOTP, TimeoutSec: 5})
		done <- res
	}()
	var pending PendingSecretRequest
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListSecrets("ops"); len(items) == 1 {
			pending = items[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, pending.ID == "", "expected pending secret with explicit timeout")
	tbFailIf(t, pending.TimeoutSec != minSecretTimeoutSec || pending.ExpiresAt == "", "expected clamped timeoutSec=%d and non-empty expiresAt, got timeoutSec=%d expiresAt=%q", minSecretTimeoutSec, pending.TimeoutSec, pending.ExpiresAt)
	cancel()
	res := <-done
	tbFailIf(t, res.Status != SecretStatusCancelled, "expected cancelled status, got %+v", res)
}

func TestHubSecretForceFileOnlyCoercesDelivery(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	done, errCh := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "CU Secret", Delivery: SecretDeliveryRef, ForceFileOnly: true})
		done <- res
		errCh <- err
	}()
	var pending PendingSecretRequest
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListSecrets("ops"); len(items) == 1 {
			pending = items[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, pending.ID == "", "expected pending secret after ForceFileOnly coercion")
	tbFailIf(t, pending.Delivery != SecretDeliveryFile, "expected delivery coerced to file, got %q", pending.Delivery)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{Action: "submit", Value: "cu-pass-1"})), "RespondSecret: %v")
	res := <-done
	tbMustf(t, <-errCh, "RequestSecret err: %v")
	tbFailIf(t, res.Status != SecretStatusSaved || res.File == "" || res.SecretRef != "", "expected file delivery result, got %+v", res)
}

func TestHubSecretCanOfferTakeoverDefaults(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	bot := config.BotConfig{ID: "ops", Name: "Ops", DesktopTarget: "local"}
	deskTask := state.BotTask{ID: "tsk_desk_takeover", BotID: "ops", Kind: state.TaskKindDesktop, Title: "Browser", Prompt: "login", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMustf(t, tbDrop1(store.CreateBotTask(deskTask)), "create desktop task: %v")
	tbFailIf(t, !h.canOfferSecretTakeover(bot, "", "local", SecretPresetWebsiteLogin, nil), "expected takeover allowed for website_login")
	tbFailIf(t, !h.canOfferSecretTakeover(bot, "", "local", SecretPresetOTP, nil), "expected takeover allowed for otp")
	tbFailIf(t, !h.canOfferSecretTakeover(bot, "", "local", SecretPresetTerminal, nil), "expected takeover allowed for terminal_secret")
	tbFailIf(t, h.canOfferSecretTakeover(bot, "", "local", SecretPresetAPIToken, nil), "expected takeover disabled by default for api_token on non-desktop task")
	tbFailIf(t, !h.canOfferSecretTakeover(bot, deskTask.ID, "local", SecretPresetAPIToken, nil), "expected takeover allowed for api_token on desktop task")
	falseVal, trueVal := false, true
	tbFailIf(t, h.canOfferSecretTakeover(bot, deskTask.ID, "local", SecretPresetWebsiteLogin, &falseVal), "expected explicit false to disable takeover")
	tbFailIf(t, !h.canOfferSecretTakeover(bot, "", "local", SecretPresetAPIToken, &trueVal), "expected explicit true to enable takeover when desktop target available")
}

func TestHubSecretVaultToggleAndSaveStatus(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	waitPending := func(label string) PendingSecretRequest {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for _, it := range h.ListSecrets("ops") {
				if it.Label == label {
					return it
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for pending secret %q", label)
		return PendingSecretRequest{}
	}

	// 1. Toggle ON -> saved to Vault
	trueVal, falseVal := true, false
	done1, err1 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Vercel API Token", Preset: SecretPresetAPIToken})
		done1 <- res
		err1 <- err
	}()
	p1 := waitPending("Vercel API Token")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p1.ID, SecretRespondParams{Action: "submit", Value: "tok_saved_123", SaveToVault: &trueVal})), "RespondSecret save=true: %v")
	r1 := <-done1
	tbMustf(t, <-err1, "RequestSecret save=true err: %v")
	tbFailIf(t, r1.SaveToVault == nil || !*r1.SaveToVault, "expected saveToVault=true, got %+v", r1)
	tbFailIf(t, r1.SavedToVault == nil || !*r1.SavedToVault, "expected savedToVault=true, got %+v", r1)
	tbFailIf(t, r1.VaultSaveStatus != VaultSaveStatusSaved || r1.VaultItemID == "" || r1.VaultSaveError != "", "expected vaultSaveStatus=saved with vaultItemId, got %+v", r1)

	// 2. Toggle OFF -> not_requested
	done2, err2 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Ephemeral Token", Preset: SecretPresetAPIToken})
		done2 <- res
		err2 <- err
	}()
	p2 := waitPending("Ephemeral Token")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p2.ID, SecretRespondParams{Action: "submit", Value: "tok_temp_456", SaveToVault: &falseVal})), "RespondSecret save=false: %v")
	r2 := <-done2
	tbMustf(t, <-err2, "RequestSecret save=false err: %v")
	tbFailIf(t, r2.SaveToVault == nil || *r2.SaveToVault, "expected saveToVault=false, got %+v", r2)
	tbFailIf(t, r2.SavedToVault == nil || *r2.SavedToVault, "expected savedToVault=false, got %+v", r2)
	tbFailIf(t, r2.VaultSaveStatus != VaultSaveStatusNotRequested || r2.VaultItemID != "", "expected vaultSaveStatus=not_requested without vaultItemId, got %+v", r2)

	// 3. OTP with explicit saveToVault=true -> skipped with reason
	done3, err3 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Login OTP", Preset: SecretPresetOTP})
		done3 <- res
		err3 <- err
	}()
	p3 := waitPending("Login OTP")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p3.ID, SecretRespondParams{Action: "submit", Value: "123456", SaveToVault: &trueVal})), "RespondSecret otp: %v")
	r3 := <-done3
	tbMustf(t, <-err3, "RequestSecret otp err: %v")
	tbFailIf(t, r3.SaveToVault == nil || !*r3.SaveToVault, "expected saveToVault=true on otp override, got %+v", r3)
	tbFailIf(t, r3.SavedToVault == nil || *r3.SavedToVault, "expected savedToVault=false on otp, got %+v", r3)
	tbFailIf(t, r3.VaultSaveStatus != VaultSaveStatusSkipped || r3.VaultSaveError == "", "expected vaultSaveStatus=skipped with error reason, got %+v", r3)

	// 4. Direct value escape hatch -> saveToVault=false, savedToVault=false, not_requested
	r4, err4 := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Chat Pasted", Value: "raw_secret_789"})
	tbMustf(t, err4, "RequestSecret value escape hatch err: %v")
	tbFailIf(t, r4.SaveToVault == nil || *r4.SaveToVault, "expected saveToVault=false for direct value, got %+v", r4)
	tbFailIf(t, r4.SavedToVault == nil || *r4.SavedToVault, "expected savedToVault=false for direct value, got %+v", r4)
	tbFailIf(t, r4.VaultSaveStatus != VaultSaveStatusNotRequested, "expected vaultSaveStatus=not_requested for direct value, got %+v", r4)

	// 5. Pick existing Vault item via provider="vault" -> savedToVault=true, vaultSaveStatus=reused
	done5, err5 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Reuse Vercel", Preset: SecretPresetAPIToken, ForcePrompt: true})
		done5 <- res
		err5 <- err
	}()
	p5 := waitPending("Reuse Vercel")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p5.ID, SecretRespondParams{Action: "provider", Provider: "vault", ItemID: r1.VaultItemID})), "RespondSecret provider=vault: %v")
	r5 := <-done5
	tbMustf(t, <-err5, "RequestSecret provider=vault err: %v")
	tbFailIf(t, r5.SavedToVault == nil || !*r5.SavedToVault, "expected savedToVault=true on vault provider, got %+v", r5)
	tbFailIf(t, r5.VaultSaveStatus != VaultSaveStatusReused || r5.VaultItemID != r1.VaultItemID, "expected vaultSaveStatus=reused with matching vaultItemId, got %+v", r5)

	// Verify receipt labels distinguish saved vs not saved
	msgs, _ := h.Messages("ops", 30)
	var sawSavedReceipt, sawNotSavedReceipt bool
	for _, m := range msgs {
		if m.Card == nil || m.Card.Kind != "secret_receipt" {
			continue
		}
		if m.Card.Title == "Vercel API Token" && strings.Contains(m.Card.ResolvedLabel, "Vault") {
			sawSavedReceipt = true
		}
		if m.Card.Title == "Ephemeral Token" && strings.Contains(m.Card.ResolvedLabel, "Not saved to Vault") {
			sawNotSavedReceipt = true
		}
	}
	tbFailIf(t, !sawSavedReceipt || !sawNotSavedReceipt, "expected receipt labels to distinguish saved (%v) vs not saved (%v)", sawSavedReceipt, sawNotSavedReceipt)
}
