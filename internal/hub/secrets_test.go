package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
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
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
waitLoop:
	for {
		if items := h.ListSecrets("ops"); len(items) == 1 {
			pending = items[0]
			break
		}
		select {
		case <-timer.C:
			break waitLoop
		case <-ticker.C:
		}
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
	resolvedKey := h.ResolveConfigAPIKey(h.cfg.Memory.Embedding.APIKey, h.cfg.Memory.Embedding.APIKeyVaultRef)
	tbFailIf(t, resolvedKey != "sk-embed-test-123", "expected secretRef resolved into embedding apiKey, got %q", resolvedKey)
	tbFailIf(t, h.cfg.Memory.Embedding.APIKey != "" || h.cfg.Memory.Embedding.APIKeyVaultRef == "", "expected embedding apiKey hosted in Vault ref without plaintext, got raw=%q ref=%q", h.cfg.Memory.Embedding.APIKey, h.cfg.Memory.Embedding.APIKeyVaultRef)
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
	turnCtx, cancelTurn := harness.NewPausableTimeout(baseCtx, 5*time.Second)
	defer cancelTurn()
	_, hasDL := turnCtx.Deadline()
	tbFailNowIf(t, !hasDL, "expected active deadline before secret wait")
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
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListSecrets("ops"); len(items) == 1 {
			secretID = items[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, secretID == "", "expected pending secret")
	_, hasDL = turnCtx.Deadline()
	tbFailNowIf(t, hasDL, "expected main-session turn timeout to be paused while waiting on secret card")
	tbMustf(t, turnCtx.Err(), "expected main-session turn timeout to stay paused while waiting on secret card, got %v")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), secretID, SecretRespondParams{Action: "submit", Values: map[string]string{"username": "alice", "password": "pw-ok"}})), "RespondSecret: %v")
	res := <-done
	tbFailIf(t, res.Status != SecretStatusSaved, "expected saved status, got %+v", res)
	_, hasDL = turnCtx.Deadline()
	tbFailNowIf(t, !hasDL, "expected main-session turn timeout to resume after secret response")
	tbMustf(t, turnCtx.Err(), "expected main-session turn timeout not to expire after secret response, got %v")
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

	// 1. Default auto (default_on) + toggle ON -> saved to Vault
	trueVal, falseVal := true, false
	done1, err1 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Vercel API Token", Preset: SecretPresetAPIToken})
		done1 <- res
		err1 <- err
	}()
	p1 := waitPending("Vercel API Token")
	tbFailIf(t, p1.VaultSave != VaultSavePolicyDefaultOn || !p1.DefaultSaveToVault, "expected vaultSave=default_on, got %+v", p1)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p1.ID, SecretRespondParams{Action: "submit", Value: "tok_saved_123", SaveToVault: &trueVal})), "RespondSecret save=true: %v")
	r1 := <-done1
	tbMustf(t, <-err1, "RequestSecret save=true err: %v")
	if r1.Vault == nil {
		t.Fatalf("expected vault outcome, got %+v", r1)
	}
	tbFailIf(t, r1.Vault.Policy != VaultSavePolicyDefaultOn || r1.Vault.Toggle == nil || !*r1.Vault.Toggle, "expected policy=default_on toggle=true, got %+v", r1.Vault)
	tbFailIf(t, r1.Vault.Outcome != VaultOutcomeSaved || r1.Vault.ItemID == "" || r1.VaultItemID != r1.Vault.ItemID || r1.Vault.Error != "", "expected outcome=saved with itemId, got %+v", r1.Vault)

	// 2. Policy default_off + user leaves toggle untouched (nil) -> not_saved
	done2, err2 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Ephemeral Token", Preset: SecretPresetAPIToken, VaultSave: VaultSavePolicyDefaultOff})
		done2 <- res
		err2 <- err
	}()
	p2 := waitPending("Ephemeral Token")
	tbFailIf(t, p2.VaultSave != VaultSavePolicyDefaultOff || p2.DefaultSaveToVault, "expected vaultSave=default_off, got %+v", p2)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p2.ID, SecretRespondParams{Action: "submit", Value: "tok_temp_456"})), "RespondSecret default_off: %v")
	r2 := <-done2
	tbMustf(t, <-err2, "RequestSecret default_off err: %v")
	if r2.Vault == nil {
		t.Fatalf("expected vault outcome, got %+v", r2)
	}
	tbFailIf(t, r2.Vault.Policy != VaultSavePolicyDefaultOff || r2.Vault.Toggle == nil || *r2.Vault.Toggle, "expected policy=default_off toggle=false, got %+v", r2.Vault)
	tbFailIf(t, r2.Vault.Outcome != VaultOutcomeNotSaved || r2.Vault.ItemID != "" || r2.VaultItemID != "", "expected outcome=not_saved without itemId, got %+v", r2.Vault)

	// 2b. Policy default_off + user explicitly turns toggle ON -> saved
	done2b, err2b := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "OptIn Token", Preset: SecretPresetAPIToken, VaultSave: VaultSavePolicyDefaultOff})
		done2b <- res
		err2b <- err
	}()
	p2b := waitPending("OptIn Token")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p2b.ID, SecretRespondParams{Action: "submit", Value: "tok_optin_789", SaveToVault: &trueVal})), "RespondSecret default_off opt-in: %v")
	r2b := <-done2b
	tbMustf(t, <-err2b, "RequestSecret default_off opt-in err: %v")
	if r2b.Vault == nil {
		t.Fatalf("expected vault outcome, got %+v", r2b)
	}
	tbFailIf(t, r2b.Vault.Policy != VaultSavePolicyDefaultOff || r2b.Vault.Toggle == nil || !*r2b.Vault.Toggle || r2b.Vault.Outcome != VaultOutcomeSaved || r2b.Vault.ItemID == "", "expected default_off opt-in saved, got %+v", r2b.Vault)

	// 3. Policy off (or OTP) cannot be saved even if saveToVault=true is passed
	done3, err3 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Login OTP", Preset: SecretPresetOTP})
		done3 <- res
		err3 <- err
	}()
	p3 := waitPending("Login OTP")
	tbFailIf(t, p3.VaultSave != VaultSavePolicyOff, "expected vaultSave=off for otp, got %+v", p3)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p3.ID, SecretRespondParams{Action: "submit", Value: "123456", SaveToVault: &trueVal})), "RespondSecret otp: %v")
	r3 := <-done3
	tbMustf(t, <-err3, "RequestSecret otp err: %v")
	if r3.Vault == nil {
		t.Fatalf("expected vault outcome, got %+v", r3)
	}
	tbFailIf(t, r3.Vault.Policy != VaultSavePolicyOff || r3.Vault.Toggle == nil || *r3.Vault.Toggle || r3.Vault.Outcome != VaultOutcomeNotSaved, "expected policy=off toggle=false outcome=not_saved, got %+v", r3.Vault)

	// 3b. Invalid vaultSave policy is rejected
	if _, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Bad Policy", VaultSave: "force_on"}); err == nil {
		t.Fatalf("expected invalid vaultSave error")
	}

	// 4. Direct value escape hatch -> policy=off, toggle=false, outcome=not_saved
	r4, err4 := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Chat Pasted", Value: "raw_secret_789"})
	tbMustf(t, err4, "RequestSecret value escape hatch err: %v")
	if r4.Vault == nil {
		t.Fatalf("expected vault outcome, got %+v", r4)
	}
	tbFailIf(t, r4.Vault.Policy != VaultSavePolicyOff || r4.Vault.Toggle == nil || *r4.Vault.Toggle || r4.Vault.Outcome != VaultOutcomeNotSaved, "expected not_saved for direct value, got %+v", r4.Vault)
	_ = falseVal

	// 5. Pick existing Vault item via provider="vault" -> outcome=reused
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
	if r5.Vault == nil {
		t.Fatalf("expected vault outcome, got %+v", r5)
	}
	tbFailIf(t, r5.Vault.Outcome != VaultOutcomeReused || r5.Vault.ItemID != r1.VaultItemID || r5.VaultItemID != r1.VaultItemID, "expected outcome=reused with matching itemId, got %+v", r5.Vault)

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

func TestHubSecretVaultItemIDFallbackForcePromptAndMissing(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	trueVal := true

	// Seed a local Vault item (website login with AutoApprove enabled).
	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	oldPass := "old-pass-1"
	item, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Naver Login",
		URL:         "https://nid.naver.com/nidlogin.login",
		Username:    "alice",
		Password:    &oldPass,
		AutoApprove: &trueVal,
	})
	tbMustf(t, err, "UpsertItem: %v")
	if !strings.HasPrefix(item.ID, "vlt_") {
		t.Fatalf("expected vlt_ item ID, got %q", item.ID)
	}

	// 1. Explicit VaultItemID auto-reuses the item without prompting and returns paired username+password files.
	r1, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		Label:       "Naver Login",
		VaultItemID: item.ID,
		Preset:      SecretPresetWebsiteLogin,
		URL:         "https://nid.naver.com/nidlogin.login",
	})
	tbMustf(t, err, "RequestSecret explicit VaultItemID: %v")
	tbFailIf(t, r1.Status != SecretStatusSaved || r1.VaultItemID != item.ID || r1.Vault == nil || r1.Vault.Outcome != VaultOutcomeReused, "expected auto-reused item %q, got %+v", item.ID, r1)
	rawUser1, err := os.ReadFile(r1.Files["username"])
	tbMustf(t, err, "read auto-reused username file: %v")
	rawPass1, err := os.ReadFile(r1.Files["password"])
	tbMustf(t, err, "read auto-reused password file: %v")
	tbFailIf(t, string(rawUser1) != "alice" || string(rawPass1) != "old-pass-1", "expected paired username/password files, got user=%q pass=%q", string(rawUser1), string(rawPass1))
	tbFailIf(t, len(h.ListSecrets("ops")) != 0, "expected no pending secret on auto-reuse")

	// 2. Passing vlt_... in Label (with VaultItemID empty) resolves as VaultItemID and auto-reuses (fresh taskID avoids 90s cache).
	r2, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		TaskID: "tsk_label_vlt_reuse",
		Label:  item.ID,
		Preset: SecretPresetWebsiteLogin,
		URL:    "https://nid.naver.com/nidlogin.login",
	})
	tbMustf(t, err, "RequestSecret vlt_ label fallback: %v")
	tbFailIf(t, r2.Status != SecretStatusSaved || r2.VaultItemID != item.ID || r2.Vault == nil || r2.Vault.Outcome != VaultOutcomeReused, "expected vlt_ label fallback to auto-reuse %q, got %+v", item.ID, r2)

	// 3. ForcePrompt=true bypasses both AutoApprove and 90s recent-serve cache, upgrades raw vlt_ label to item title, and updates the existing Vault item.
	done, errCh := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, reqErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			TaskID:      "tsk_label_vlt_reuse",
			Label:       item.ID,
			ForcePrompt: true,
			Preset:      SecretPresetWebsiteLogin,
			URL:         "https://nid.naver.com/nidlogin.login",
		})
		done <- res
		errCh <- reqErr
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
	tbFailNowIf(t, pending.ID == "", "expected pending secret with ForcePrompt=true")
	tbFailIf(t, pending.Mode != SecretModeCollect, "expected ForcePrompt mode=collect, got %q", pending.Mode)
	tbFailIf(t, pending.Label != "Naver Login", "expected raw vlt_ label replaced with item title %q, got %q", "Naver Login", pending.Label)
	tbFailIf(t, len(pending.Fields) != 2 || pending.Fields[0].Value != "alice" || pending.Fields[1].Value != "", "expected auto-populated paired fields with prefilled username, got %+v", pending.Fields)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{Action: "submit", Values: map[string]string{"password": "new-pass-2"}, SaveToVault: &trueVal})), "RespondSecret update: %v")
	r3 := <-done
	tbMustf(t, <-errCh, "RequestSecret ForcePrompt err: %v")
	tbFailIf(t, r3.Status != SecretStatusSaved || r3.VaultItemID != item.ID || r3.Vault == nil || r3.Vault.Outcome != VaultOutcomeSaved, "expected ForcePrompt submit to update existing item %q, got %+v", item.ID, r3)
	rev3, err := svc.RevealItem(item.ID)
	tbMustf(t, err, "RevealItem after ForcePrompt update: %v")
	tbFailIf(t, rev3.Item.Username != "alice" || rev3.Secret.Password != "new-pass-2", "expected ForcePrompt update to preserve username and update password, got user=%q pass=%q", rev3.Item.Username, rev3.Secret.Password)

	// 4. Missing local vlt_... item returns clear ErrItemNotFound error instead of spawning a raw-ID prompt card.
	missingID := "vlt_c6fcde1feb4b9d88ceaf"
	if _, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: "Naver", VaultItemID: missingID}); !errors.Is(err, vault.ErrItemNotFound) || !strings.Contains(err.Error(), "host-local") {
		t.Fatalf("expected ErrItemNotFound mentioning host-local for missing VaultItemID, got %v", err)
	}
	if _, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{Label: missingID}); !errors.Is(err, vault.ErrItemNotFound) || !strings.Contains(err.Error(), "host-local") {
		t.Fatalf("expected ErrItemNotFound mentioning host-local for missing vlt_ label, got %v", err)
	}
	tbFailIf(t, len(h.ListSecrets("ops")) != 0, "expected no pending secret prompt card for missing local vlt_ item")
	_ = store
}

func waitPendingSecretForTest(t *testing.T, h *Hub, botID, label string) PendingSecretRequest {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		for _, it := range h.ListSecrets(botID) {
			if it.Label == label {
				return it
			}
		}
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for pending secret %q", label)
		case <-ticker.C:
		}
	}
}

func TestCancelSecretsByTaskRevokesIssuedFiles(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	tk1 := state.BotTask{ID: "tsk_sec_term_1", BotID: "ops", Kind: state.TaskKindDesktop, Title: "Login A", Prompt: "login", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tk2 := state.BotTask{ID: "tsk_sec_term_2", BotID: "ops", Kind: state.TaskKindDesktop, Title: "Login B", Prompt: "login", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk1)), "create tk1: %v")
	tbMustf(t, tbDrop1(store.CreateBotTask(tk2)), "create tk2: %v")

	res1, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{TaskID: tk1.ID, Label: "Issued A", Value: "secret-a"})
	tbMustf(t, err, "issue secret A: %v")
	res2, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{TaskID: tk2.ID, Label: "Issued B", Value: "secret-b"})
	tbMustf(t, err, "issue secret B: %v")

	if info, err := os.Stat(res1.File); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 temp file for task 1, err=%v mode=%v", err, info)
	}
	if _, err := os.Stat(res2.File); err != nil {
		t.Fatalf("expected temp file for task 2 to exist, err=%v", err)
	}

	h.CancelSecretsByTask(tk1.ID)

	if _, err := os.Stat(res1.File); !os.IsNotExist(err) {
		t.Fatalf("expected issued secret file for cancelled task 1 removed, err=%v", err)
	}
	if _, err := os.Stat(res2.File); err != nil {
		t.Fatalf("expected task 2 secret file untouched, err=%v", err)
	}

	// Verify finalizeTaskCancelled and finalizeTaskFailed also revoke issued files.
	resFail, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{TaskID: tk2.ID, Label: "Issued Fail", Value: "secret-fail"})
	tbMustf(t, err, "issue fail secret: %v")
	if ok := h.finalizeTaskFailed(&tk2, "boom", nil, TaskSpawnRequest{}, 0, tk2.DispatchSeq, 0); !ok {
		t.Fatalf("expected finalizeTaskFailed to succeed")
	}
	if _, err := os.Stat(resFail.File); !os.IsNotExist(err) {
		t.Fatalf("expected issued secret file removed on task failure, err=%v", err)
	}
	if _, err := os.Stat(res2.File); !os.IsNotExist(err) {
		t.Fatalf("expected earlier task 2 secret file removed on task failure, err=%v", err)
	}

	tk3 := state.BotTask{ID: "tsk_sec_term_3", BotID: "ops", Kind: state.TaskKindDesktop, Title: "Login C", Prompt: "login", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk3)), "create tk3: %v")
	resCancel, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{TaskID: tk3.ID, Label: "Issued Cancel", Value: "secret-cancel"})
	tbMustf(t, err, "issue cancel secret: %v")
	h.finalizeTaskCancelled(&tk3, nil, TaskSpawnRequest{}, tk3.DispatchSeq)
	if _, err := os.Stat(resCancel.File); !os.IsNotExist(err) {
		t.Fatalf("expected issued secret file removed on finalizeTaskCancelled, err=%v", err)
	}
}

func TestRequestSecretDedupeAndParentChain(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	tk := state.BotTask{ID: "tsk_sec_chain_1", BotID: "ops", Kind: state.TaskKindDesktop, Title: "2FA Flow", Prompt: "login", Status: state.TaskStatusRunning, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk)), "create task: %v")

	// 1. Concurrent identical request without clientRequestId dedupes onto existing pending entry with a note.
	done1, err1 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			TaskID: tk.ID,
			Label:  "Portal Password 1",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://portal.example.com/login",
		})
		done1 <- res
		err1 <- err
	}()
	p1 := waitPendingSecretForTest(t, h, "ops", "Portal Password 1")

	done2, err2 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			TaskID: tk.ID,
			Label:  "Portal Password 2",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://portal.example.com/login",
		})
		done2 <- res
		err2 <- err
	}()

	// Wait deterministically until the second goroutine attaches as a waiter on p1.
	waiterDeadline := time.NewTimer(2 * time.Second)
	waiterTicker := time.NewTicker(10 * time.Millisecond)
	defer waiterDeadline.Stop()
	defer waiterTicker.Stop()
	for {
		h.secretsMu.Lock()
		nWaiters := 0
		if entry := h.secrets[p1.ID]; entry != nil {
			nWaiters = len(entry.waiters)
		}
		h.secretsMu.Unlock()
		if nWaiters == 2 {
			break
		}
		select {
		case <-waiterDeadline.C:
			t.Fatalf("timed out waiting for duplicate request to coalesce onto pending %s", p1.ID)
		case <-waiterTicker.C:
		}
	}
	if len(h.ListSecrets("ops")) != 1 {
		t.Fatalf("expected identical pending request to coalesce into 1 pending item, got %d", len(h.ListSecrets("ops")))
	}
	falseSave := false
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p1.ID, SecretRespondParams{Action: "submit", Values: map[string]string{"username": "alice", "password": "pw-step-1"}, SaveToVault: &falseSave})), "respond p1: %v")
	r1 := <-done1
	tbMustf(t, <-err1, "r1 err: %v")
	r2 := <-done2
	tbMustf(t, <-err2, "r2 err: %v")
	if r2.SecretID != r1.SecretID || !strings.Contains(r2.Note, "deduped") {
		t.Fatalf("expected coalesced duplicate result with dedupe note, got r1=%+v r2=%+v", r1, r2)
	}

	// 2. Sequential identical request without clientRequestId within window is allowed with warning note.
	done3, err3 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			TaskID: tk.ID,
			Label:  "Portal Password Retry",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://portal.example.com/login",
		})
		done3 <- res
		err3 <- err
	}()
	p3 := waitPendingSecretForTest(t, h, "ops", "Portal Password Retry")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p3.ID, SecretRespondParams{Action: "submit", Values: map[string]string{"username": "alice", "password": "pw-step-1-retry"}, SaveToVault: &falseSave})), "respond p3: %v")
	r3 := <-done3
	tbMustf(t, <-err3, "r3 err: %v")
	if !strings.Contains(r3.Note, "recent identical secret request") {
		t.Fatalf("expected warning note on sequential duplicate within window, got %+v", r3)
	}

	// 3. Chained 2FA/OTP step using parentSecretId propagates ParentSecretID and does not dedupe or warn.
	doneOTP, errOTP := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			TaskID:         tk.ID,
			Label:          "Portal OTP",
			Preset:         SecretPresetOTP,
			URL:            "https://portal.example.com/login",
			ParentSecretID: r1.SecretID,
		})
		doneOTP <- res
		errOTP <- err
	}()
	pOTP := waitPendingSecretForTest(t, h, "ops", "Portal OTP")
	if pOTP.ParentSecretID != r1.SecretID {
		t.Fatalf("expected ParentSecretID=%q, got %q", r1.SecretID, pOTP.ParentSecretID)
	}
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pOTP.ID, SecretRespondParams{Action: "submit", Value: "123456"})), "respond pOTP: %v")
	rOTP := <-doneOTP
	tbMustf(t, <-errOTP, "rOTP err: %v")
	if rOTP.Status != SecretStatusSaved || strings.Contains(rOTP.Note, "deduped") || strings.Contains(rOTP.Note, "recent identical") {
		t.Fatalf("expected clean chained OTP result without dedupe warning, got %+v", rOTP)
	}

	// Cleanup issued task secrets on task cancellation.
	h.CancelSecretsByTask(tk.ID)
	for _, f := range []string{r1.Files["username"], r1.Files["password"], r3.Files["username"], r3.Files["password"], rOTP.File} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("expected chained secret file %q removed, err=%v", f, err)
		}
	}
}

func TestNormalizeSecretFieldsDefaultsByKind(t *testing.T) {
	t.Parallel()
	trueVal, falseVal := true, false
	fields, err := normalizeSecretFields([]SecretFieldInput{
		{Name: "email", Label: "Google Email", Kind: "email"},
		{Name: "username", Label: "Account", Kind: "username"},
		{Name: "note", Label: "Note", Kind: "text"},
		{Name: "password", Label: "Password", Kind: "password"},
		{Name: "otp", Label: "OTP", Kind: "otp"},
		{Name: "token", Label: "Token", Kind: "token"},
		{Name: "unknown", Label: "Custom"},
	})
	tbMustf(t, err, "normalizeSecretFields defaults: %v")
	overrideFields, err := normalizeSecretFields([]SecretFieldInput{
		{Name: "email_forced", Label: "Hidden Email", Kind: "email", Secret: &trueVal},
		{Name: "pw_plain", Label: "Visible PW", Kind: "password", Secret: &falseVal},
	})
	tbMustf(t, err, "normalizeSecretFields overrides: %v")
	fields = append(fields, overrideFields...)
	want := []struct {
		name   string
		kind   string
		secret bool
	}{
		{"email", "email", false},
		{"username", "username", false},
		{"note", "text", false},
		{"password", "password", true},
		{"otp", "otp", true},
		{"token", "token", true},
		{"unknown", "password", true},
		{"email_forced", "email", true},
		{"pw_plain", "password", false},
	}
	if len(fields) != len(want) {
		t.Fatalf("got %d fields, want %d", len(fields), len(want))
	}
	for i, w := range want {
		if fields[i].Name != w.name || fields[i].Kind != w.kind || fields[i].Secret != w.secret {
			t.Fatalf("field[%d] = {name:%q kind:%q secret:%v}, want {name:%q kind:%q secret:%v}", i, fields[i].Name, fields[i].Kind, fields[i].Secret, w.name, w.kind, w.secret)
		}
	}

	// End-to-end website_login pending card check: email defaults plaintext, password defaults masked.
	h, _, _ := newSecretTestHub(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = h.RequestSecret(ctx, "ops", SecretRequestParams{
			Label:  "Google Account Login",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://accounts.google.com",
			Fields: []SecretFieldInput{
				{Name: "email", Label: "Google Email", Kind: "email"},
				{Name: "password", Label: "Password", Kind: "password"},
			},
		})
	}()
	pending := waitPendingSecretForTest(t, h, "ops", "Google Account Login")
	if len(pending.Fields) != 2 {
		t.Fatalf("expected 2 fields, got %+v", pending.Fields)
	}
	if pending.Fields[0].Kind != "email" || pending.Fields[0].Secret {
		t.Fatalf("expected email field unmasked by default, got %+v", pending.Fields[0])
	}
	if pending.Fields[1].Kind != "password" || !pending.Fields[1].Secret {
		t.Fatalf("expected password field masked by default, got %+v", pending.Fields[1])
	}
	cancel()
}

func TestHubSecretAsyncMainBotSurvivesCallerCancelAndWakesWithoutSecretLeak(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t, "new store: %v")
	msgStore := tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t, "new message store: %v")
	wokeCh := make(chan string, 1)
	reg := harness.NewRegistry()
	reg.Register(&questionTestHarness{
		run: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			select {
			case wokeCh <- opts.Prompt:
			default:
			}
			return &harness.TurnResult{Text: "resumed ok"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	reqCtx, cancelReq := context.WithCancel(context.Background())
	res, err := h.RequestSecret(reqCtx, "ops", SecretRequestParams{
		Label:      "X (Twitter) Login",
		Reason:     "Sign in to X",
		Preset:     SecretPresetWebsiteLogin,
		URL:        "https://x.com/i/flow/login",
		TimeoutSec: 10,
		Async:      true,
		Fields: []SecretFieldInput{
			{Name: "username", Label: "Username", Kind: "username"},
			{Name: "password", Label: "Password", Kind: "password"},
		},
	})
	tbMustf(t, err, "async RequestSecret failed: %v")
	tbFailIf(t, res.Status != SecretStatusPending || !res.Async || res.SecretID == "", "expected async pending result, got %+v", res)

	// Immediately cancel caller HTTP/MCP context (simulating harness 3-min MCP timeout).
	// Pending secret card must survive untouched and must never have an expiry timer.
	cancelReq()
	items := h.ListSecrets("ops")
	if len(items) != 1 || items[0].ID != res.SecretID {
		t.Fatalf("expected pending secret to survive caller cancel, got %+v", items)
	}
	tbFailIf(t, items[0].TimeoutSec != 0 || items[0].ExpiresAt != "", "async secret must have no timeout, got timeoutSec=%d expiresAt=%q", items[0].TimeoutSec, items[0].ExpiresAt)

	const secretVal = "x-super-secret-password-98765"
	rem, err := h.RespondSecret(context.Background(), res.SecretID, SecretRespondParams{
		Action: "submit",
		Values: map[string]string{"username": "alice", "password": secretVal},
	})
	tbMustf(t, err, "RespondSecret failed: %v")
	tbFailIf(t, len(rem) != 0, "expected 0 pending secrets after respond, got %d", len(rem))

	var wakePrompt string
	select {
	case wakePrompt = <-wokeCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main bot wakeup after async secret submit")
	}
	tbFailIf(t, !strings.Contains(wakePrompt, "[Secret Request Resolved]") || !strings.Contains(wakePrompt, res.SecretID) || !strings.Contains(wakePrompt, "Status: saved"), "unexpected wake prompt:\n%s", wakePrompt)
	tbFailIf(t, strings.Contains(wakePrompt, secretVal), "plaintext secret leaked into wake prompt")
	tbFailIf(t, !strings.Contains(wakePrompt, "File (password):"), "expected password file path in wake prompt:\n%s", wakePrompt)

	msgs, _ := h.Messages("ops", 20)
	for _, m := range msgs {
		tbFailIf(t, strings.Contains(m.Text, secretVal), "plaintext secret leaked into chat message: %+v", m)
	}
}

func TestHubSecretAsyncSubBotTaskSuspendResumePastTimeout(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum int
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	turn2PromptCh := make(chan string, 1)
	th := &taskTestHarness{
		kind: "secasync",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			turnNum++
			if turnNum == 1 {
				taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
				reqCtx, cancelReq := context.WithCancel(ctx)
				res, err := h.RequestSecret(reqCtx, opts.Bot.ID, SecretRequestParams{
					TaskID: taskID,
					Label:  "Portal API Key",
					Preset: SecretPresetAPIToken,
					Async:  true,
				})
				cancelReq()
				if err != nil {
					return nil, err
				}
				if res.Status != SecretStatusPending || !res.Async {
					return nil, errors.New("expected pending async secret result")
				}
				close(turn1Entered)
				<-releaseTurn1
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Requested Portal API Key"}, nil
			}
			turn2PromptCh <- opts.Prompt
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Used API key successfully"}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, nil)
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:      "ops",
		Kind:       state.TaskKindWorker,
		Title:      "API sync",
		Prompt:     "Sync portal data",
		Harness:    "secasync",
		TimeoutSec: 1,
		Delivery:   state.TaskDeliverySilent,
	})
	tbMustf(t, err, "SpawnTask: %v")

	select {
	case <-turn1Entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 to request secret")
	}
	close(releaseTurn1)

	waitForHubCondition(t, 3*time.Second, func() bool {
		cur, gErr := h.GetTask(task.ID)
		return gErr == nil && cur != nil && cur.Status == state.TaskStatusWaitingSecret
	}, "task parked in waiting_secret")

	// Wait longer than TimeoutSec=1 to verify waiting_secret never times out.
	time.Sleep(1250 * time.Millisecond)
	cur, err := h.GetTask(task.ID)
	tbMustf(t, err, "GetTask: %v")
	tbFailIf(t, cur.Status != state.TaskStatusWaitingSecret, "expected task to stay waiting_secret past TimeoutSec=1, got %s (%q)", cur.Status, cur.Error)

	items := h.ListSecrets("ops")
	if len(items) != 1 || items[0].TaskID != task.ID {
		t.Fatalf("expected 1 pending task secret, got %+v", items)
	}
	const secretToken = "tok-async-task-secret-42"
	_, err = h.RespondSecret(context.Background(), items[0].ID, SecretRespondParams{Action: "submit", Value: secretToken})
	tbMustf(t, err, "RespondSecret: %v")

	var p2 string
	select {
	case p2 = <-turn2PromptCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 2 resume after secret submit")
	}
	tbFailIf(t, !strings.Contains(p2, "[Secret Request Resolved]") || !strings.Contains(p2, items[0].ID), "unexpected turn 2 prompt:\n%s", p2)
	tbFailIf(t, strings.Contains(p2, secretToken), "plaintext secret leaked into task resume prompt")

	finished, err := h.WaitTask(context.Background(), task.ID)
	tbMustf(t, err, "WaitTask: %v")
	tbFailIf(t, finished.Status != state.TaskStatusCompleted || finished.Output != "Used API key successfully", "unexpected finished task: %+v", finished)
}

func TestHubSecretAsyncSubBotEarlyResolveBeforeTurn1Ends(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum int
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	th := &taskTestHarness{
		kind: "secearly",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			turnNum++
			if turnNum == 1 {
				taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, err := h.RequestSecret(ctx, opts.Bot.ID, SecretRequestParams{TaskID: taskID, Label: "Early Secret", Async: true}); err != nil {
					return nil, err
				}
				close(turn1Entered)
				<-releaseTurn1
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "turn 1 done"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "turn 2 done"}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, nil)
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Early", Prompt: "run", Harness: "secearly", Delivery: state.TaskDeliverySilent})
	tbMustf(t, err, "SpawnTask: %v")

	select {
	case <-turn1Entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1")
	}
	items := h.ListSecrets("ops")
	if len(items) != 1 {
		t.Fatalf("expected 1 pending secret, got %+v", items)
	}
	_, err = h.RespondSecret(context.Background(), items[0].ID, SecretRespondParams{Action: "submit", Value: "early-val"})
	tbMustf(t, err, "RespondSecret early: %v")
	close(releaseTurn1)

	finished, err := h.WaitTask(context.Background(), task.ID)
	tbMustf(t, err, "WaitTask: %v")
	tbFailIf(t, finished.Status != state.TaskStatusCompleted || finished.Output != "turn 2 done", "expected turn 2 done after early resolve, got %+v", finished)
}

func TestHubSecretAsyncVaultCheckoutAutoApproveAndPrompt(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	pwAuto, pwPrompt, trueVal, falseVal := "auto-pass-1", "prompt-pass-2", true, false
	autoItem, err := svc.UpsertItem(vault.UpsertInput{Title: "Auto Login", Kind: vault.KindWebsiteLogin, URL: "https://auto.example.com", Username: "u1", Password: &pwAuto, AutoApprove: &trueVal})
	tbMustf(t, err, "upsert auto item: %v")
	promptItem, err := svc.UpsertItem(vault.UpsertInput{Title: "Prompt Login", Kind: vault.KindWebsiteLogin, URL: "https://prompt.example.com", Username: "u2", Password: &pwPrompt, AutoApprove: &falseVal})
	tbMustf(t, err, "upsert prompt item: %v")

	// Auto-approved vault item returns saved immediately even when Async=true.
	autoRes, err := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{ItemID: autoItem.ID, BotID: "ops", Async: true})
	tbMustf(t, err, "CheckoutVault auto: %v")
	tbFailIf(t, autoRes.Status != SecretStatusSaved || autoRes.Async || len(autoRes.Files) == 0, "expected immediate saved checkout for auto-approve item, got %+v", autoRes)

	// Non-auto-approved vault item with Async=true returns pending in vault_approve mode without forcing blank password inputs.
	reqCtx, cancelReq := context.WithCancel(context.Background())
	promptRes, err := h.CheckoutVault(reqCtx, "bot", VaultCheckoutParams{ItemID: promptItem.ID, BotID: "ops", Async: true, TimeoutSec: 15})
	cancelReq()
	tbMustf(t, err, "CheckoutVault prompt: %v")
	tbFailIf(t, promptRes.Status != SecretStatusPending || !promptRes.Async || promptRes.SecretID == "", "expected async pending vault checkout, got %+v", promptRes)
	items := h.ListSecrets("ops")
	tbFailIf(t, len(items) != 1 || items[0].ID != promptRes.SecretID || items[0].TimeoutSec != 0, "expected persistent pending vault secret with no timeout, got %+v", items)
	tbFailIf(t, items[0].Mode != SecretModeVaultApprove || items[0].VaultSave != VaultSavePolicyOff, "expected vault_approve mode with vaultSave=off, got mode=%q vaultSave=%q", items[0].Mode, items[0].VaultSave)
	tbFailIf(t, len(items[0].Fields) != 0, "expected no forced blank password inputs in vault_approve mode, got %+v", items[0].Fields)
	tbFailIf(t, len(items[0].VaultCandidates) != 1 || items[0].VaultCandidates[0].ItemID != promptItem.ID || items[0].VaultCandidates[0].Username != "u2" || items[0].VaultCandidates[0].Host != "prompt.example.com", "expected vaultCandidates populated with host/username, got %+v", items[0].VaultCandidates)
}

func TestSecretFieldPrefillPassthroughAndSensitiveStripping(t *testing.T) {
	t.Parallel()
	trueVal, falseVal := true, false

	// 1. normalizeSecretFields passes through non-sensitive value/defaultValue and strips all sensitive fields.
	plainFields, err := normalizeSecretFields([]SecretFieldInput{
		{Name: "username", Label: "Username", Kind: "username", Value: "  octocat  "},
		{Name: "email", Label: "Email", Kind: "email", DefaultValue: "alice@example.com"},
		{Name: "host", Label: "Host", Kind: "text", Value: "prod.example.com", DefaultValue: "fallback.example.com"},
		{Name: "account", Label: "Account", Value: "inferred-acct"},
	})
	tbMustf(t, err, "normalizeSecretFields plain: %v")
	sensitiveFields, err := normalizeSecretFields([]SecretFieldInput{
		{Name: "password", Label: "Password", Kind: "password", Value: "MUST-NOT-PREFILL"},
		{Name: "password_plain", Label: "Password Plain", Kind: "password", Secret: &falseVal, Value: "MUST-NOT-PREFILL-2"},
		{Name: "otp", Label: "OTP", Kind: "otp", DefaultValue: "123456"},
		{Name: "token", Label: "Token", Kind: "token", Value: "tok_secret"},
		{Name: "api_key", Label: "API Key", Secret: &falseVal, Value: "sk_secret"},
		{Name: "hidden_email", Label: "Hidden Email", Kind: "email", Secret: &trueVal, Value: "hidden@example.com"},
		{Name: "unknown_custom", Label: "Custom", Value: "unknown-secret"},
	})
	tbMustf(t, err, "normalizeSecretFields sensitive: %v")
	fields := append(plainFields, sensitiveFields...)
	byName := make(map[string]SecretFieldSpec, len(fields))
	for _, f := range fields {
		byName[f.Name] = f
	}
	tbFailIf(t, byName["username"].Value != "octocat" || byName["username"].Secret, "expected username prefilled unmasked, got %+v", byName["username"])
	tbFailIf(t, byName["email"].Value != "alice@example.com" || byName["email"].Secret, "expected email defaultValue prefilled, got %+v", byName["email"])
	tbFailIf(t, byName["host"].Value != "prod.example.com" || byName["host"].Secret, "expected value to take precedence over defaultValue, got %+v", byName["host"])
	tbFailIf(t, byName["account"].Kind != "username" || byName["account"].Secret || byName["account"].Value != "inferred-acct", "expected omitted-kind account field inferred non-sensitive and prefilled, got %+v", byName["account"])
	for _, sensitiveName := range []string{"password", "password_plain", "otp", "token", "api_key", "hidden_email", "unknown_custom"} {
		f := byName[sensitiveName]
		tbFailIf(t, f.Value != "" || f.DefaultValue != "", "sensitive field %q must NEVER carry prefilled value, got %+v", sensitiveName, f)
	}

	// 2. Vault match (both AutoApprove=false providerMatches and ForcePrompt=true update) prefills username without overwriting explicit caller prefill or leaking password.
	h, _, _ := newSecretTestHub(t)
	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	pw := "vault-pass-secret"
	item, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Acme Portal",
		URL:         "https://portal.acme.test/login",
		Username:    "vault-user@acme.test",
		Password:    &pw,
		AutoApprove: &falseVal,
	})
	tbMustf(t, err, "UpsertItem: %v")

	// 2a. AutoApprove=false -> vaultMatches present AND username field prefilled from Vault match.
	resA, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		Label:  "Acme Portal",
		Preset: SecretPresetWebsiteLogin,
		URL:    "https://portal.acme.test/login",
		Async:  true,
		Fields: []SecretFieldInput{
			{Name: "email", Label: "Email", Kind: "email"},
			{Name: "password", Label: "Password", Kind: "password"},
		},
	})
	tbMustf(t, err, "RequestSecret vault match: %v")
	pendingA := waitPendingSecretForTest(t, h, "ops", "Acme Portal")
	tbFailIf(t, len(pendingA.Fields) != 2, "expected 2 fields, got %+v", pendingA.Fields)
	tbFailIf(t, pendingA.Fields[0].Value != "vault-user@acme.test", "expected email prefilled from Vault match, got %+v", pendingA.Fields[0])
	tbFailIf(t, pendingA.Fields[1].Value != "", "expected password field blank, got %+v", pendingA.Fields[1])
	tbFailIf(t, len(pendingA.ProviderMatches) != 1 || pendingA.ProviderMatches[0].Username != "vault-user@acme.test", "expected providerMatches populated, got %+v", pendingA.ProviderMatches)

	// Submit omitting prefilled non-sensitive email key (e.g. older client) still succeeds via non-sensitive fallback, while password is required.
	if _, err := h.RespondSecret(context.Background(), resA.SecretID, SecretRespondParams{Action: "submit", Values: map[string]string{}}); err == nil {
		t.Fatal("expected missing required password to fail")
	}
	_, err = h.RespondSecret(context.Background(), resA.SecretID, SecretRespondParams{Action: "submit", Values: map[string]string{"password": "new-typed-password"}, SaveToVault: &falseVal})
	tbMustf(t, err, "RespondSecret with prefilled email fallback: %v")

	// 2b. ForcePrompt=true on explicit VaultItemID still prefills known Vault username, and explicit caller value wins over Vault username.
	resB, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		Label:       "Acme Retry",
		VaultItemID: item.ID,
		ForcePrompt: true,
		Preset:      SecretPresetWebsiteLogin,
		URL:         "https://portal.acme.test/login",
		Async:       true,
		Fields: []SecretFieldInput{
			{Name: "username", Label: "Username", Kind: "username"},
			{Name: "password", Label: "Password", Kind: "password"},
		},
	})
	tbMustf(t, err, "RequestSecret ForcePrompt: %v")
	pendingB := waitPendingSecretForTest(t, h, "ops", "Acme Retry")
	tbFailIf(t, pendingB.Fields[0].Value != "vault-user@acme.test" || pendingB.Fields[1].Value != "", "expected ForcePrompt to prefill Vault username only, got %+v", pendingB.Fields)
	_, err = h.RespondSecret(context.Background(), resB.SecretID, SecretRespondParams{Action: "decline"})
	tbMustf(t, err, "decline B: %v")

	resC, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		Label:           "Acme Explicit Override",
		ClientRequestID: "explicit-override",
		VaultItemID:     item.ID,
		ForcePrompt:     true,
		Preset:          SecretPresetWebsiteLogin,
		URL:             "https://portal.acme.test/login",
		Async:           true,
		Fields: []SecretFieldInput{
			{Name: "username", Label: "Username", Kind: "username", Value: "explicit@acme.test"},
			{Name: "password", Label: "Password", Kind: "password", Value: "blocked-secret"},
		},
	})
	tbMustf(t, err, "RequestSecret explicit override: %v")
	pendingC := waitPendingSecretForTest(t, h, "ops", "Acme Explicit Override")
	tbFailIf(t, pendingC.Fields[0].Value != "explicit@acme.test", "expected explicit caller value preserved over Vault username, got %+v", pendingC.Fields[0])
	tbFailIf(t, pendingC.Fields[1].Value != "", "expected password prefill stripped, got %+v", pendingC.Fields[1])
	_, err = h.RespondSecret(context.Background(), resC.SecretID, SecretRespondParams{Action: "decline"})
	tbMustf(t, err, "decline C: %v")
}

func TestHubPersonalInfoSecretSaveAndCheckout(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	trueVal := true

	res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		Label:  "Passport Profile",
		Reason: "Fill visa download form",
		Preset: SecretPresetPersonalInfo,
		Async:  true,
		Fields: []SecretFieldInput{
			{Name: "english_name", Label: "Full Name", Kind: "text"},
			{Name: "passport_no", Label: "Passport No", Kind: "text"},
			{Name: "birth_date", Label: "Birth Date", Kind: "text"},
		},
	})
	tbMustf(t, err, "RequestSecret personal_info: %v")

	pending := waitPendingSecretForTest(t, h, "ops", "Passport Profile")
	tbFailIf(t, pending.Preset != SecretPresetPersonalInfo, "expected personal_info preset, got %q", pending.Preset)

	_, err = h.RespondSecret(context.Background(), res.SecretID, SecretRespondParams{
		Action:      "submit",
		SaveToVault: &trueVal,
		Values: map[string]string{
			"english_name": "ZHANG SAN",
			"passport_no":  "E12345678",
			"birth_date":   "1995-06-15",
		},
	})
	tbMustf(t, err, "RespondSecret personal_info: %v")

	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")

	items, err := svc.ListItems(vault.KindPersonalInfo, "", "")
	tbMustf(t, err, "ListItems personal_info: %v")
	if len(items) != 1 {
		t.Fatalf("expected 1 personal_info vault item, got %d", len(items))
	}
	tbFailIf(t, items[0].Kind != vault.KindPersonalInfo, "expected kind personal_info, got %q", items[0].Kind)
	tbFailIf(t, len(items[0].CustomFieldKeys) != 3, "expected 3 customFieldKeys, got %+v", items[0].CustomFieldKeys)

	rev, err := svc.RevealItem(items[0].ID)
	tbMustf(t, err, "RevealItem personal_info: %v")
	tbFailIf(t, rev.Secret.CustomFields["Passport No"] != "E12345678", "unexpected passport custom field: %+v", rev.Secret.CustomFields)
	tbFailIf(t, rev.Secret.CustomFields["Full Name"] != "ZHANG SAN", "unexpected full name custom field: %+v", rev.Secret.CustomFields)

	// CheckoutVault should materialize custom fields to ephemeral files.
	checkout, err := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
		ItemID: items[0].ID,
		BotID:  "ops",
	})
	tbMustf(t, err, "CheckoutVault personal_info: %v")
	tbFailIf(t, checkout.Status != SecretStatusSaved, "expected saved checkout, got %+v", checkout)
	passportFile := checkout.Files["Passport No"]
	if passportFile == "" {
		t.Fatalf("expected Passport No file in checkout, got %+v", checkout.Files)
	}
	raw, err := os.ReadFile(passportFile)
	tbMustf(t, err, "read checked out personal_info file: %v")
	tbFailIf(t, string(raw) != "E12345678", "expected E12345678, got %q", string(raw))
}

func TestVaultPairedLoginAutoFieldsInferenceAndSaveRead(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	trueVal, falseVal := true, false

	// 1. normalizeSecretFields infers account and secret kinds even when Secret != nil.
	inferred, err := normalizeSecretFields([]SecretFieldInput{
		{Name: "username", Secret: &falseVal},
		{Name: "email", Secret: &falseVal},
		{Name: "login_id", Secret: &falseVal},
		{Name: "phone", Secret: &falseVal},
		{Name: "mobile", Secret: &falseVal},
		{Name: "handle", Secret: &falseVal},
		{Name: "userid", Secret: &falseVal},
		{Name: "password", Secret: &trueVal},
	})
	tbMustf(t, err, "normalizeSecretFields with explicit Secret (1): %v")
	inferredSec, err := normalizeSecretFields([]SecretFieldInput{
		{Name: "otp", Secret: &trueVal},
		{Name: "token", Secret: &trueVal},
		{Name: "note", Secret: &falseVal},
		{Name: "username", Secret: &trueVal},
	})
	tbMustf(t, err, "normalizeSecretFields with explicit Secret (2): %v")
	byName := make(map[string]SecretFieldSpec, len(inferred))
	for _, f := range inferred {
		byName[f.Name] = f
	}
	for _, acctName := range []string{"username", "login_id", "phone", "mobile", "handle", "userid"} {
		tbFailIf(t, byName[acctName].Kind != "username" || byName[acctName].Secret, "expected %q inferred as username/non-secret, got %+v", acctName, byName[acctName])
	}
	tbFailIf(t, byName["email"].Kind != "email" || byName["email"].Secret, "expected email inferred as email/non-secret, got %+v", byName["email"])
	tbFailIf(t, byName["password"].Kind != "password" || !byName["password"].Secret, "expected password inferred as password/secret, got %+v", byName["password"])
	tbFailIf(t, inferredSec[0].Kind != "otp" || !inferredSec[0].Secret, "expected otp inferred as otp/secret, got %+v", inferredSec[0])
	tbFailIf(t, inferredSec[1].Kind != "token" || !inferredSec[1].Secret, "expected token inferred as token/secret, got %+v", inferredSec[1])
	tbFailIf(t, inferredSec[2].Kind != "text" || inferredSec[2].Secret, "expected note inferred as text/non-secret, got %+v", inferredSec[2])
	tbFailIf(t, inferredSec[3].Kind != "password" || !inferredSec[3].Secret, "expected secret=true username not inferred as username, got %+v", inferredSec[3])

	// 2. website_login without fields auto-populates [username, password] in collect mode.
	done1, err1 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, reqErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:  "Portal One",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://one.example.test/login",
		})
		done1 <- res
		err1 <- reqErr
	}()
	p1 := waitPendingSecretForTest(t, h, "ops", "Portal One")
	tbFailIf(t, p1.Mode != SecretModeCollect, "expected mode=collect, got %q", p1.Mode)
	tbFailIf(t, len(p1.Fields) != 2 || p1.Fields[0].Name != "username" || p1.Fields[0].Kind != "username" || p1.Fields[0].Secret || !p1.Fields[0].Required, "expected default username field, got %+v", p1.Fields)
	tbFailIf(t, p1.Fields[1].Name != "password" || p1.Fields[1].Kind != "password" || !p1.Fields[1].Secret || !p1.Fields[1].Required, "expected default password field, got %+v", p1.Fields)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p1.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"username": "alice@one.test", "password": "pw-one-123"},
		SaveToVault: &trueVal,
	})), "respond p1: %v")
	r1 := <-done1
	tbMustf(t, <-err1, "r1 err: %v")
	tbFailIf(t, r1.VaultItemID == "", "expected vault item saved, got %+v", r1)
	rev1, err := svc.RevealItem(r1.VaultItemID)
	tbMustf(t, err, "RevealItem r1: %v")
	tbFailIf(t, rev1.Item.Username != "alice@one.test" || rev1.Secret.Password != "pw-one-123", "expected paired username/password in Vault, got user=%q pass=%q custom=%+v", rev1.Item.Username, rev1.Secret.Password, rev1.Secret.CustomFields)
	tbFailIf(t, len(rev1.Secret.CustomFields) != 0, "expected username not dropped into CustomFields, got %+v", rev1.Secret.CustomFields)

	// 3. Field with secret:false and omitted kind (name="username") saves Username properly (not in CustomFields).
	done2, err2 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, reqErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:  "Portal Two",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://two.example.test/login",
			Fields: []SecretFieldInput{
				{Name: "username", Label: "Account", Secret: &falseVal},
				{Name: "password", Label: "Password", Secret: &trueVal},
			},
		})
		done2 <- res
		err2 <- reqErr
	}()
	p2 := waitPendingSecretForTest(t, h, "ops", "Portal Two")
	tbFailIf(t, p2.Fields[0].Kind != "username" || p2.Fields[1].Kind != "password", "expected kinds inferred, got %+v", p2.Fields)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p2.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"username": "bob@two.test", "password": "pw-two-456"},
		SaveToVault: &trueVal,
	})), "respond p2: %v")
	r2 := <-done2
	tbMustf(t, <-err2, "r2 err: %v")
	rev2, err := svc.RevealItem(r2.VaultItemID)
	tbMustf(t, err, "RevealItem r2: %v")
	tbFailIf(t, rev2.Item.Username != "bob@two.test" || rev2.Secret.Password != "pw-two-456" || len(rev2.Secret.CustomFields) != 0, "expected username saved on item and not CustomFields, got user=%q pass=%q custom=%+v", rev2.Item.Username, rev2.Secret.Password, rev2.Secret.CustomFields)

	// 4. Prefilled non-secret username is preserved when saving to Vault via RespondSecret even if client omits username key.
	done3, err3 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		res, reqErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:  "Portal Three",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://three.example.test/login",
			Fields: []SecretFieldInput{
				{Name: "username", Label: "Username", Secret: &falseVal, Value: "prefilled@three.test"},
				{Name: "password", Label: "Password", Secret: &trueVal},
			},
		})
		done3 <- res
		err3 <- reqErr
	}()
	p3 := waitPendingSecretForTest(t, h, "ops", "Portal Three")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p3.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"password": "pw-three-789"},
		SaveToVault: &trueVal,
	})), "respond p3: %v")
	r3 := <-done3
	tbMustf(t, <-err3, "r3 err: %v")
	rev3, err := svc.RevealItem(r3.VaultItemID)
	tbMustf(t, err, "RevealItem r3: %v")
	tbFailIf(t, rev3.Item.Username != "prefilled@three.test" || rev3.Secret.Password != "pw-three-789", "expected prefilled username preserved in Vault, got user=%q pass=%q", rev3.Item.Username, rev3.Secret.Password)

	// 5. mapVaultRecordToFields with len(specs)==0 returns paired {username, password} and falls back to CustomFields["email"] if rec.Username is empty.
	legacyPW := "legacy-pw"
	legacyItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:         vault.KindWebsiteLogin,
		Title:        "Legacy Login",
		URL:          "https://legacy.example.test/login",
		Password:     &legacyPW,
		CustomFields: map[string]string{"email": "legacy@example.test", "region": "us-east"},
	})
	tbMustf(t, err, "upsert legacy item: %v")
	rec, ok, err := h.store.GetVaultRecord(legacyItem.ID, false)
	tbMustf(t, err, "GetVaultRecord legacy: %v")
	tbFailNowIf(t, !ok, "expected legacy record")
	dec, err := svc.DecryptRecord(rec)
	tbMustf(t, err, "DecryptRecord legacy: %v")
	single, multi, err := h.mapVaultRecordToFields(rec, dec, nil)
	tbMustf(t, err, "mapVaultRecordToFields legacy: %v")
	tbFailIf(t, single != "" || multi["username"] != "legacy@example.test" || multi["password"] != "legacy-pw" || multi["region"] != "us-east", "unexpected legacy mapVaultRecordToFields result: single=%q multi=%+v", single, multi)

	// 6. Password-only save when in.ID == "" and in.Username == "" and single existing item matches URL preserves existing Username.
	idUpdated, _, outcome, vErr := h.saveSubmittedSecretToVault(
		PendingSecretRequest{Label: "Portal One", Preset: SecretPresetWebsiteLogin, URL: "https://one.example.test/login", Host: "one.example.test"},
		SecretRespondParams{Action: "submit", Value: "pw-one-rotated"},
		"",
	)
	tbFailIf(t, outcome != VaultOutcomeSaved || vErr != "" || idUpdated != r1.VaultItemID, "expected single URL match reused, got id=%q want=%q outcome=%q err=%q", idUpdated, r1.VaultItemID, outcome, vErr)
	rev1After, err := svc.RevealItem(r1.VaultItemID)
	tbMustf(t, err, "RevealItem r1 after rotation: %v")
	tbFailIf(t, rev1After.Item.Username != "alice@one.test" || rev1After.Secret.Password != "pw-one-rotated", "expected existing username preserved on password-only save, got user=%q pass=%q", rev1After.Item.Username, rev1After.Secret.Password)
}

func TestVaultOneClickApprovalCardAndForcePromptContract(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	trueVal, falseVal := true, false
	const rawPass = "vault-super-secret-pass-999"
	const rawTOTP = "JBSWY3DPEHPK3PXP"
	passCopy, totpCopy := rawPass, rawTOTP

	item, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Prod Console",
		URL:         "https://console.prod.test/login",
		Username:    "ops@prod.test",
		Password:    &passCopy,
		TOTPSecret:  &totpCopy,
		AutoApprove: &falseVal,
	})
	tbMustf(t, err, "UpsertItem Prod Console: %v")

	// 1. CheckoutVault with AutoApprove=false returns mode="vault_approve" + vaultCandidates (no plaintext password),
	//    and approving via action="provider", provider="vault", itemId=... returns complete {username, password, otp}.
	runApprovalRound := func(tag string) {
		t.Helper()
		done, errCh := make(chan VaultCheckoutResult, 1), make(chan error, 1)
		go func() {
			res, cErr := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
				ItemID: item.ID,
				BotID:  "ops",
				TaskID: "tsk_approve_round",
			})
			done <- res
			errCh <- cErr
		}()
		pending := waitPendingSecretForTest(t, h, "ops", "Prod Console")
		tbFailIf(t, pending.Mode != SecretModeVaultApprove, "%s: expected mode=vault_approve, got %q", tag, pending.Mode)
		tbFailIf(t, pending.VaultSave != VaultSavePolicyOff || pending.DefaultSaveToVault, "%s: expected vaultSave=off, got %q default=%v", tag, pending.VaultSave, pending.DefaultSaveToVault)
		tbFailIf(t, len(pending.Fields) != 0, "%s: expected no forced blank form fields in vault_approve mode, got %+v", tag, pending.Fields)
		tbFailIf(t, pending.URL != "https://console.prod.test/login" || pending.Host != "console.prod.test", "%s: expected backfilled url/host, got url=%q host=%q", tag, pending.URL, pending.Host)
		if len(pending.VaultCandidates) != 1 {
			t.Fatalf("%s: expected 1 vaultCandidate, got %+v", tag, pending.VaultCandidates)
		}
		cand := pending.VaultCandidates[0]
		tbFailIf(t, cand.ItemID != item.ID || cand.Title != "Prod Console" || cand.Kind != vault.KindWebsiteLogin || cand.Host != "console.prod.test" || cand.URL != "https://console.prod.test/login" || cand.Username != "ops@prod.test" || !cand.HasOTP, "%s: unexpected vaultCandidate: %+v", tag, cand)
		tbFailIf(t, len(pending.ProviderMatches) != 1 || pending.ProviderMatches[0].ItemID != item.ID, "%s: expected backward-compatible providerMatches, got %+v", tag, pending.ProviderMatches)

		tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{
			Action:   "provider",
			Provider: "vault",
			ItemID:   item.ID,
		})), "%s: RespondSecret provider=vault: %v", tag)
		res := <-done
		tbMustf(t, <-errCh, "%s: CheckoutVault err: %v", tag)
		tbFailIf(t, res.Status != SecretStatusSaved || res.VaultItemID != item.ID, "%s: unexpected checkout result: %+v", tag, res)
		uBytes, err := os.ReadFile(res.Files["username"])
		tbMustf(t, err, "%s: read username file: %v", tag)
		pBytes, err := os.ReadFile(res.Files["password"])
		tbMustf(t, err, "%s: read password file: %v", tag)
		oBytes, err := os.ReadFile(res.Files["otp"])
		tbMustf(t, err, "%s: read otp file: %v", tag)
		tbFailIf(t, string(uBytes) != "ops@prod.test" || string(pBytes) != rawPass || len(strings.TrimSpace(string(oBytes))) != 6, "%s: expected complete {username,password,otp}, got user=%q pass=%q otp=%q", tag, string(uBytes), string(pBytes), string(oBytes))
	}

	runApprovalRound("first_checkout")
	// 2. Second checkout immediately within the 90s recently-served window MUST still show vault_approve + vaultCandidates (not blank out matches).
	runApprovalRound("within_90s_window")

	// 3. AutoApprove=true item requested twice within 90s: first auto-serves paired files, second shows vault_approve (NOT blank update form).
	autoPW := "auto-pw-123"
	autoItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Fast Site",
		URL:         "https://fast.prod.test/login",
		Username:    "fast@prod.test",
		Password:    &autoPW,
		AutoApprove: &trueVal,
	})
	tbMustf(t, err, "UpsertItem Fast Site: %v")
	firstAuto, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		TaskID: "tsk_fast_90s",
		Label:  "Fast Site",
		Preset: SecretPresetWebsiteLogin,
		URL:    "https://fast.prod.test/login",
	})
	tbMustf(t, err, "first auto RequestSecret: %v")
	tbFailIf(t, firstAuto.Status != SecretStatusSaved || firstAuto.Files["username"] == "" || firstAuto.Files["password"] == "", "expected immediate auto-served paired files, got %+v", firstAuto)
	secondAuto, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		TaskID:          "tsk_fast_90s",
		Label:           "Fast Site",
		Preset:          SecretPresetWebsiteLogin,
		URL:             "https://fast.prod.test/login",
		ClientRequestID: "fast-second-within-90s",
		Async:           true,
	})
	tbMustf(t, err, "second RequestSecret within 90s: %v")
	tbFailIf(t, secondAuto.Status != SecretStatusPending, "expected pending on 90s repeat, got %+v", secondAuto)
	pFast := waitPendingSecretForTest(t, h, "ops", "Fast Site")
	tbFailIf(t, pFast.Mode != SecretModeVaultApprove || len(pFast.VaultCandidates) != 1 || pFast.VaultCandidates[0].ItemID != autoItem.ID, "expected 90s repeat to stay in vault_approve with candidate, got mode=%q cands=%+v", pFast.Mode, pFast.VaultCandidates)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pFast.ID, SecretRespondParams{Action: "decline"})), "decline pFast: %v")

	// 4. ForcePrompt=true returns mode="collect" for manual credential update and updates the existing Vault item.
	doneForce, errForce := make(chan VaultCheckoutResult, 1), make(chan error, 1)
	go func() {
		res, cErr := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
			ItemID:      item.ID,
			BotID:       "ops",
			ForcePrompt: true,
		})
		doneForce <- res
		errForce <- cErr
	}()
	pForce := waitPendingSecretForTest(t, h, "ops", "Prod Console")
	tbFailIf(t, pForce.Mode != SecretModeCollect, "expected ForcePrompt mode=collect, got %q", pForce.Mode)
	tbFailIf(t, len(pForce.VaultCandidates) != 0, "expected no vaultCandidates in ForcePrompt collect mode, got %+v", pForce.VaultCandidates)
	tbFailIf(t, pForce.VaultSave != VaultSavePolicyDefaultOn, "expected ForcePrompt vaultSave=default_on, got %q", pForce.VaultSave)
	tbFailIf(t, len(pForce.Fields) != 2 || pForce.Fields[0].Value != "ops@prod.test" || pForce.Fields[1].Value != "", "expected ForcePrompt paired fields with prefilled username and blank password, got %+v", pForce.Fields)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pForce.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"password": "rotated-pass-2026"},
		SaveToVault: &trueVal,
	})), "respond ForcePrompt: %v")
	rForce := <-doneForce
	tbMustf(t, <-errForce, "CheckoutVault ForcePrompt err: %v")
	tbFailIf(t, rForce.Status != SecretStatusSaved || rForce.VaultItemID != item.ID, "expected ForcePrompt checkout to update item %q, got %+v", item.ID, rForce)
	revUpdated, err := svc.RevealItem(item.ID)
	tbMustf(t, err, "RevealItem updated: %v")
	tbFailIf(t, revUpdated.Item.Username != "ops@prod.test" || revUpdated.Secret.Password != "rotated-pass-2026", "expected ForcePrompt update to preserve username and save new password, got user=%q pass=%q", revUpdated.Item.Username, revUpdated.Secret.Password)
}

func TestSecretVaultAutoReceiptAndApprovedDistinction(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	tk := state.BotTask{
		ID:        "tsk_vlt_auto_1",
		BotID:     "ops",
		Kind:      state.TaskKindDesktop,
		Title:     "Download Acme Invoices",
		Alias:     "billing",
		Prompt:    "download invoices",
		Status:    state.TaskStatusRunning,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk)), "create task: %v")

	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	trueVal, falseVal := true, false
	passAuto := "auto-secret-123"
	autoItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Acme Prod Login",
		URL:         "https://billing.acme.test/login",
		Username:    "billing@acme.test",
		Password:    &passAuto,
		AutoApprove: &trueVal,
	})
	tbMustf(t, err, "UpsertItem auto: %v")

	autoRes, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		TaskID: tk.ID,
		Label:  "Billing Login",
		Preset: SecretPresetWebsiteLogin,
		URL:    "https://billing.acme.test/login",
	})
	tbMustf(t, err, "RequestSecret auto: %v")
	tbFailIf(t, autoRes.Status != SecretStatusSaved || autoRes.VaultItemID != autoItem.ID, "expected auto-reused vault result, got %+v", autoRes)

	msgs, _ := h.Messages("ops", 30)
	var autoReceipts []state.ChatCard
	for _, m := range msgs {
		if m.Card != nil && m.Card.Kind == "secret_receipt" && m.Card.Code == CardCodeVaultAutoReused {
			autoReceipts = append(autoReceipts, *m.Card)
		}
	}
	if len(autoReceipts) != 1 {
		t.Fatalf("expected 1 vault_auto_reused receipt, got %+v", autoReceipts)
	}
	rc := autoReceipts[0]
	tbFailIf(t, rc.ResolvedActionID != SecretStatusSaved, "expected resolvedActionId=saved, got %q", rc.ResolvedActionID)
	tbFailIf(t, rc.Title != "Acme Prod Login", "expected Title='Acme Prod Login', got %q", rc.Title)
	tbFailIf(t, rc.ResultSummary != "Acme Prod Login", "expected ResultSummary='Acme Prod Login', got %q", rc.ResultSummary)
	tbFailIf(t, rc.ResolvedLabel != "Auto-reused Vault · Acme Prod Login", "expected ResolvedLabel='Auto-reused Vault · Acme Prod Login', got %q", rc.ResolvedLabel)
	tbFailIf(t, rc.TaskID != tk.ID || rc.TaskAlias != "billing" || rc.TaskTitle != "Download Acme Invoices", "expected task attribution on auto-reuse receipt, got %+v", rc)

	// User-approved Vault item must emit Code == vault_approved with ResultSummary == rec.Title and zero double-emit.
	passManual := "manual-approve-456"
	manualItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Stripe Admin",
		URL:         "https://dashboard.stripe.test/login",
		Username:    "admin@stripe.test",
		Password:    &passManual,
		AutoApprove: &falseVal,
	})
	tbMustf(t, err, "UpsertItem manual: %v")

	doneCh, errCh := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		r, rErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			TaskID: tk.ID,
			Label:  "Stripe Dashboard",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://dashboard.stripe.test/login",
		})
		doneCh <- r
		errCh <- rErr
	}()
	pending := waitPendingSecretForTest(t, h, "ops", "Stripe Dashboard")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{
		Action:   "provider",
		Provider: "vault",
		ItemID:   manualItem.ID,
	})), "RespondSecret vault approve: %v")
	approvedRes := <-doneCh
	tbMustf(t, <-errCh, "RequestSecret approved err: %v")
	tbFailIf(t, approvedRes.Status != SecretStatusSaved || approvedRes.VaultItemID != manualItem.ID, "unexpected approved result: %+v", approvedRes)

	msgsAfter, _ := h.Messages("ops", 50)
	var approvedReceipts []state.ChatCard
	for _, m := range msgsAfter {
		if m.Card != nil && m.Card.Kind == "secret_receipt" && m.Card.Code == CardCodeVaultApproved {
			approvedReceipts = append(approvedReceipts, *m.Card)
		}
	}
	if len(approvedReceipts) != 1 {
		t.Fatalf("expected exactly 1 vault_approved receipt, got %+v", approvedReceipts)
	}
	tbFailIf(t, approvedReceipts[0].ResultSummary != "Stripe Admin" || approvedReceipts[0].ResolvedActionID != SecretStatusSaved || approvedReceipts[0].TaskID != tk.ID, "unexpected vault_approved receipt: %+v", approvedReceipts[0])
}

func TestCheckoutVaultAutoReceiptAndNoDoubleReceiptOnApproval(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)
	tk := state.BotTask{
		ID:        "tsk_vlt_co_1",
		BotID:     "ops",
		Kind:      state.TaskKindDesktop,
		Title:     "Deploy Console",
		Alias:     "deployer",
		Prompt:    "deploy",
		Status:    state.TaskStatusRunning,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	tbMustf(t, tbDrop1(store.CreateBotTask(tk)), "create task: %v")

	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	trueVal, falseVal := true, false
	passAuto := "co-auto-pass"
	autoItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Cloudflare Prod",
		URL:         "https://dash.cloudflare.test/login",
		Username:    "ops@cf.test",
		Password:    &passAuto,
		AutoApprove: &trueVal,
	})
	tbMustf(t, err, "UpsertItem auto: %v")

	coRes, err := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
		ItemID: autoItem.ID,
		BotID:  "ops",
		TaskID: tk.ID,
	})
	tbMustf(t, err, "CheckoutVault auto bot: %v")
	tbFailIf(t, coRes.Status != SecretStatusSaved || coRes.VaultItemID != autoItem.ID, "unexpected auto checkout result: %+v", coRes)

	// External agent checkout must NOT emit a bot chat receipt.
	_, err = h.CheckoutVault(context.Background(), "external_agent", VaultCheckoutParams{
		ItemID: autoItem.ID,
		BotID:  ExternalAgentVirtualBotID,
	})
	// External agent may be disabled by default; either way no extra receipt should appear on ops.
	_ = err

	msgs, _ := h.Messages("ops", 30)
	var autoReceipts []state.ChatCard
	for _, m := range msgs {
		if m.Card != nil && m.Card.Kind == "secret_receipt" && m.Card.Code == CardCodeVaultAutoReused {
			autoReceipts = append(autoReceipts, *m.Card)
		}
	}
	if len(autoReceipts) != 1 {
		t.Fatalf("expected exactly 1 vault_auto_reused receipt from CheckoutVault, got %+v", autoReceipts)
	}
	rc := autoReceipts[0]
	tbFailIf(t, rc.Title != "Cloudflare Prod" || rc.ResultSummary != "Cloudflare Prod" || rc.ResolvedLabel != "Auto-reused Vault · Cloudflare Prod" || rc.ResolvedActionID != SecretStatusSaved, "unexpected checkout auto-reuse receipt: %+v", rc)
	tbFailIf(t, rc.TaskID != tk.ID || rc.TaskAlias != "deployer" || rc.TaskTitle != "Deploy Console", "missing task attribution on checkout auto-reuse receipt: %+v", rc)

	// Non-auto-approve CheckoutVault -> user approves via RespondSecret -> exactly ONE receipt (no double emit).
	passManual := "co-manual-pass"
	manualItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "AWS Root Console",
		URL:         "https://signin.aws.test/login",
		Username:    "root@aws.test",
		Password:    &passManual,
		AutoApprove: &falseVal,
	})
	tbMustf(t, err, "UpsertItem manual: %v")

	doneCh, errCh := make(chan VaultCheckoutResult, 1), make(chan error, 1)
	go func() {
		r, cErr := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
			ItemID: manualItem.ID,
			BotID:  "ops",
			TaskID: tk.ID,
		})
		doneCh <- r
		errCh <- cErr
	}()
	pending := waitPendingSecretForTest(t, h, "ops", "AWS Root Console")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{
		Action:   "provider",
		Provider: "vault",
		ItemID:   manualItem.ID,
	})), "RespondSecret checkout approve: %v")
	coManual := <-doneCh
	tbMustf(t, <-errCh, "CheckoutVault manual err: %v")
	tbFailIf(t, coManual.Status != SecretStatusSaved || coManual.VaultItemID != manualItem.ID, "unexpected manual checkout result: %+v", coManual)

	msgsAfter, _ := h.Messages("ops", 50)
	var manualReceipts []state.ChatCard
	for _, m := range msgsAfter {
		if m.Card != nil && m.Card.Kind == "secret_receipt" && (m.Card.Title == "AWS Root Console" || m.Card.ResultSummary == "AWS Root Console") {
			manualReceipts = append(manualReceipts, *m.Card)
		}
	}
	if len(manualReceipts) != 1 {
		t.Fatalf("expected exactly 1 receipt (no double-emit) on approved CheckoutVault, got %d: %+v", len(manualReceipts), manualReceipts)
	}
	tbFailIf(t, manualReceipts[0].Code != CardCodeVaultApproved || manualReceipts[0].ResultSummary != "AWS Root Console", "expected vault_approved receipt, got %+v", manualReceipts[0])
}

func TestSecretRequestMultiAccountSameDomainPreservesExistingVaultItems(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")

	trueVal := true
	alphaPW := "alpha-pw-1"
	alphaItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Google Account A",
		URL:         "https://accounts.google.com/",
		Username:    "alpha@example.com",
		Password:    &alphaPW,
		AutoApprove: &trueVal,
	})
	tbMustf(t, err, "UpsertItem alpha: %v")

	// 1. ForcePrompt=true with URL only (no VaultItemID) + different username MUST create a new item and leave alpha untouched.
	done1, err1 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		r, rErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:       "Google Login (beta@example.com)",
			Preset:      SecretPresetWebsiteLogin,
			URL:         "https://accounts.google.com/",
			ForcePrompt: true,
		})
		done1 <- r
		err1 <- rErr
	}()
	p1 := waitPendingSecretForTest(t, h, "ops", "Google Login (beta@example.com)")
	tbFailIf(t, p1.Mode != SecretModeCollect, "expected collect mode, got %q", p1.Mode)
	tbFailIf(t, len(p1.Fields) != 2 || p1.Fields[0].Value != "", "expected blank username field when ForcePrompt has no explicit VaultItemID, got %+v", p1.Fields)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p1.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"username": "beta@example.com", "password": "beta-pw-2"},
		SaveToVault: &trueVal,
	})), "RespondSecret beta: %v")
	r1 := <-done1
	tbMustf(t, <-err1, "RequestSecret beta err: %v")
	tbFailIf(t, r1.VaultItemID == "" || r1.VaultItemID == alphaItem.ID, "expected new VaultItemID != %s, got %+v", alphaItem.ID, r1)

	revAlpha, err := svc.RevealItem(alphaItem.ID)
	tbMustf(t, err, "RevealItem alpha: %v")
	tbFailIf(t, revAlpha.Item.Title != "Google Account A" || revAlpha.Item.Username != "alpha@example.com" || revAlpha.Secret.Password != "alpha-pw-1", "alpha item was unexpectedly modified: %+v", revAlpha)
	revBeta, err := svc.RevealItem(r1.VaultItemID)
	tbMustf(t, err, "RevealItem beta: %v")
	tbFailIf(t, revBeta.Item.Username != "beta@example.com" || revBeta.Secret.Password != "beta-pw-2", "unexpected beta item: %+v", revBeta)

	// 2. ForcePrompt=true without VaultItemID + same username (case/whitespace variant) + new password triggers VaultDuplicateDetectedError instead of silent overwrite.
	done2, err2 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		r, rErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:           "Google Account A Rotation",
			Preset:          SecretPresetWebsiteLogin,
			URL:             "https://accounts.google.com/",
			ForcePrompt:     true,
			ClientRequestID: "dup-alpha-case",
		})
		done2 <- r
		err2 <- rErr
	}()
	p2 := waitPendingSecretForTest(t, h, "ops", "Google Account A Rotation")
	_, dupErr := h.RespondSecret(context.Background(), p2.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"username": "  ALPHA@EXAMPLE.COM  ", "password": "alpha-pw-rotated"},
		SaveToVault: &trueVal,
	})
	var dupDetected *VaultDuplicateDetectedError
	if !errors.As(dupErr, &dupDetected) || len(dupDetected.Candidates) == 0 || dupDetected.Candidates[0].Existing.ID != alphaItem.ID {
		t.Fatalf("expected VaultDuplicateDetectedError for %s, got %v", alphaItem.ID, dupErr)
	}
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p2.ID, SecretRespondParams{
		Action:                "submit",
		Values:                map[string]string{"username": "  ALPHA@EXAMPLE.COM  ", "password": "alpha-pw-rotated"},
		SaveToVault:           &trueVal,
		VaultConflictAction:   "overwrite",
		VaultConflictTargetID: alphaItem.ID,
	})), "RespondSecret overwrite alpha: %v")
	r2 := <-done2
	tbMustf(t, <-err2, "RequestSecret overwrite alpha err: %v")
	tbFailIf(t, r2.VaultItemID != alphaItem.ID, "expected overwrite to update %s, got %+v", alphaItem.ID, r2)
	revAlphaAfter, err := svc.RevealItem(alphaItem.ID)
	tbMustf(t, err, "RevealItem alpha after overwrite: %v")
	tbFailIf(t, revAlphaAfter.Secret.Password != "alpha-pw-rotated", "expected rotated password on alpha, got %q", revAlphaAfter.Secret.Password)

	// 3. Explicit VaultItemID + ForcePrompt=true, but user edits username to a DIFFERENT account (gamma@example.com) -> creates new item instead of overwriting alpha.
	done3, err3 := make(chan SecretRequestResult, 1), make(chan error, 1)
	go func() {
		r, rErr := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:           "Google Explicit Target Switch",
			VaultItemID:     alphaItem.ID,
			Preset:          SecretPresetWebsiteLogin,
			URL:             "https://accounts.google.com/",
			ForcePrompt:     true,
			ClientRequestID: "explicit-switch-gamma",
		})
		done3 <- r
		err3 <- rErr
	}()
	p3 := waitPendingSecretForTest(t, h, "ops", "Google Explicit Target Switch")
	tbFailIf(t, len(p3.Fields) != 2 || p3.Fields[0].Value != "alpha@example.com", "expected explicit VaultItemID ForcePrompt to prefill alpha username, got %+v", p3.Fields)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), p3.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"username": "gamma@example.com", "password": "gamma-pw-3"},
		SaveToVault: &trueVal,
	})), "RespondSecret gamma: %v")
	r3 := <-done3
	tbMustf(t, <-err3, "RequestSecret gamma err: %v")
	tbFailIf(t, r3.VaultItemID == "" || r3.VaultItemID == alphaItem.ID || r3.VaultItemID == r1.VaultItemID, "expected distinct new item for gamma, got %+v", r3)
	revAlphaStill, err := svc.RevealItem(alphaItem.ID)
	tbMustf(t, err, "RevealItem alpha still intact: %v")
	tbFailIf(t, revAlphaStill.Item.Username != "alpha@example.com" || revAlphaStill.Secret.Password != "alpha-pw-rotated", "alpha item overwritten when user changed username: %+v", revAlphaStill)

	// 4. saveSubmittedSecretToVault boundary cases:
	//    4a. Empty username with different title on same domain MUST create a new item (not overwrite alpha).
	//    4b. Same username on different subdomain MUST create a new item (not overwrite accounts.google.com).
	subHub, _, _ := newSecretTestHub(t)
	subSvc, err := subHub.EnsureVault()
	tbMustf(t, err, "EnsureVault subHub: %v")
	origPW := "orig-pw"
	origItem, err := subSvc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Google Primary",
		URL:         "https://accounts.google.com/",
		Username:    "alpha@example.com",
		Password:    &origPW,
		AutoApprove: &trueVal,
	})
	tbMustf(t, err, "UpsertItem orig: %v")

	anonID, _, anonOutcome, anonErr := subHub.saveSubmittedSecretToVault(
		PendingSecretRequest{Label: "Google Secondary", Preset: SecretPresetWebsiteLogin, URL: "https://accounts.google.com/", Host: "accounts.google.com"},
		SecretRespondParams{Action: "submit", Value: "secondary-pw"},
		"",
	)
	tbFailIf(t, anonOutcome != VaultOutcomeSaved || anonErr != "" || anonID == "" || anonID == origItem.ID, "expected empty-username different-title save to create new item, got id=%q orig=%q err=%q", anonID, origItem.ID, anonErr)

	subDomainID, _, subOutcome, subErr := subHub.saveSubmittedSecretToVault(
		PendingSecretRequest{
			Label:  "Google Parent Domain",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://google.com/login",
			Host:   "google.com",
			Fields: []SecretFieldSpec{{Name: "username", Kind: "username"}, {Name: "password", Kind: "password", Secret: true}},
		},
		SecretRespondParams{Action: "submit", Values: map[string]string{"username": "alpha@example.com", "password": "parent-pw"}},
		"",
	)
	tbFailIf(t, subOutcome != VaultOutcomeSaved || subErr != "" || subDomainID == "" || subDomainID == origItem.ID, "expected different host/subdomain save to create new item, got id=%q orig=%q err=%q", subDomainID, origItem.ID, subErr)

	revOrig, err := subSvc.RevealItem(origItem.ID)
	tbMustf(t, err, "RevealItem orig: %v")
	tbFailIf(t, revOrig.Item.Title != "Google Primary" || revOrig.Item.Username != "alpha@example.com" || revOrig.Secret.Password != "orig-pw", "orig item unexpectedly modified: %+v", revOrig)
}

func TestCheckoutVaultURLForcePromptAndPrefilledUsernameMultiAccount(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)
	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	trueVal, falseVal := true, false

	onePW := "one-pw-111"
	oneItem, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Portal One Account",
		URL:         "https://portal.site.test/login",
		Username:    "one@site.test",
		Password:    &onePW,
		AutoApprove: &trueVal,
	})
	tbMustf(t, err, "UpsertItem one: %v")

	// 1. CheckoutVault with URL + ForcePrompt=true (no ItemID) MUST NOT bind to oneItem or prefill one@site.test.
	doneCo, errCo := make(chan VaultCheckoutResult, 1), make(chan error, 1)
	go func() {
		r, cErr := h.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
			URL:         "https://portal.site.test/login",
			ForcePrompt: true,
			BotID:       "ops",
		})
		doneCo <- r
		errCo <- cErr
	}()
	pCo := waitPendingSecretForTest(t, h, "ops", "https://portal.site.test/login")
	tbFailIf(t, pCo.Mode != SecretModeCollect, "expected collect mode, got %q", pCo.Mode)
	tbFailIf(t, len(pCo.Fields) != 2 || pCo.Fields[0].Value != "", "expected blank username field for URL-only ForcePrompt checkout, got %+v", pCo.Fields)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pCo.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"username": "two@site.test", "password": "two-pw-222"},
		SaveToVault: &trueVal,
	})), "RespondSecret two: %v")
	rCo := <-doneCo
	tbMustf(t, <-errCo, "CheckoutVault err: %v")
	tbFailIf(t, rCo.VaultItemID == "" || rCo.VaultItemID == oneItem.ID, "expected new Vault item for two@site.test, got %+v", rCo)
	revOne, err := svc.RevealItem(oneItem.ID)
	tbMustf(t, err, "RevealItem one: %v")
	tbFailIf(t, revOne.Item.Username != "one@site.test" || revOne.Secret.Password != "one-pw-111", "one@site.test unexpectedly modified: %+v", revOne)

	// 2. RequestSecret with prefilled username for a brand-new account MUST NOT auto-reuse existing AutoApprove item on the same domain.
	resThree, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		Label:  "Portal Three Account",
		Preset: SecretPresetWebsiteLogin,
		URL:    "https://portal.site.test/login",
		Async:  true,
		Fields: []SecretFieldInput{
			{Name: "username", Label: "Username", Kind: "username", Secret: &falseVal, Value: "three@site.test"},
			{Name: "password", Label: "Password", Kind: "password", Secret: &trueVal},
		},
	})
	tbMustf(t, err, "RequestSecret three: %v")
	tbFailIf(t, resThree.Status != SecretStatusPending, "expected pending collect for unmatched prefilled username, got %+v", resThree)
	pThree := waitPendingSecretForTest(t, h, "ops", "Portal Three Account")
	tbFailIf(t, pThree.Mode != SecretModeCollect || pThree.Fields[0].Value != "three@site.test", "expected collect mode with three@site.test prefilled, got %+v", pThree)
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), pThree.ID, SecretRespondParams{
		Action:      "submit",
		Values:      map[string]string{"password": "three-pw-333"},
		SaveToVault: &trueVal,
	})), "RespondSecret three: %v")

	allLogins, err := svc.ListItems(vault.KindWebsiteLogin, "", "")
	tbMustf(t, err, "ListItems website_login: %v")
	tbFailIf(t, len(allLogins) != 3, "expected 3 distinct website_login items, got %d: %+v", len(allLogins), allLogins)
}
