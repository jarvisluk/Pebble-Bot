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
	turnCtx, cancelTurn := harness.NewPausableTimeout(baseCtx, 120*time.Millisecond)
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
	time.Sleep(200 * time.Millisecond)
	tbMustf(t, turnCtx.Err(), "expected main-session turn timeout to stay paused while waiting on secret card, got %v")
	tbMustf(t, tbDrop1(h.RespondSecret(context.Background(), secretID, SecretRespondParams{Action: "submit", Value: "pw-ok"})), "RespondSecret: %v")
	res := <-done
	tbFailIf(t, res.Status != SecretStatusSaved, "expected saved status, got %+v", res)
}
