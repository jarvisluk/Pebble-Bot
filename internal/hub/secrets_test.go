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
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("new message store: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(&questionTestHarness{
		run: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(h.Close)
	return h, store, tmp
}

func TestHubSecretFileLifecycleAndReceipt(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)

	falseVal := false
	trueVal := true
	done := make(chan SecretRequestResult, 1)
	errCh := make(chan error, 1)
	go func() {
		res, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:  "Acme Console",
			Reason: "Sign in to download invoices",
			Preset: SecretPresetWebsiteLogin,
			URL:    "https://console.acme.com/login",
			Fields: []SecretFieldInput{
				{Name: "email", Label: "Email", Kind: "email", Secret: &falseVal, Required: &trueVal},
				{Name: "password", Label: "Password", Kind: "password", Secret: &trueVal, Required: &trueVal},
			},
		})
		done <- res
		errCh <- err
	}()

	var pending PendingSecretRequest
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		items := h.ListSecrets("ops")
		if len(items) == 1 {
			pending = items[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if pending.ID == "" {
		t.Fatal("expected pending secret request")
	}
	if pending.Host != "console.acme.com" {
		t.Fatalf("expected host console.acme.com, got %q", pending.Host)
	}

	items, err := h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{
		Action: "submit",
		Values: map[string]string{
			"email":    "alice@acme.com",
			"password": "s3cr3t-value-xyz",
		},
	})
	if err != nil {
		t.Fatalf("RespondSecret: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("expected 0 remaining secrets, got %d", len(items))
	}
	if _, err := h.RespondSecret(context.Background(), pending.ID, SecretRespondParams{Action: "decline"}); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound on duplicate respond, got %v", err)
	}

	res := <-done
	if err := <-errCh; err != nil {
		t.Fatalf("RequestSecret err: %v", err)
	}
	if res.Status != SecretStatusSaved {
		t.Fatalf("expected saved status, got %+v", res)
	}
	rawPass, err := os.ReadFile(res.Files["password"])
	if err != nil {
		t.Fatalf("read password file: %v", err)
	}
	if string(rawPass) != "s3cr3t-value-xyz" {
		t.Fatalf("unexpected secret file contents")
	}

	msgs, _ := h.Messages("ops", 20)
	foundReceipt := false
	for _, m := range msgs {
		if strings.Contains(m.Text, "s3cr3t-value-xyz") {
			t.Fatalf("secret leaked into message text: %+v", m)
		}
		if m.Card != nil && m.Card.Kind == "secret_receipt" && m.Card.ResolvedActionID == SecretStatusSaved {
			foundReceipt = true
		}
	}
	if !foundReceipt {
		t.Fatalf("expected non-secret receipt card in chat history, got %+v", msgs)
	}

	removed, err := h.RevokeSecret(context.Background(), res.SecretID)
	if err != nil || removed != 2 {
		t.Fatalf("expected revoke to remove 2 files, got removed=%d err=%v", removed, err)
	}
	if _, err := os.Stat(res.Files["password"]); !os.IsNotExist(err) {
		t.Fatalf("expected revoked secret file removed, err=%v", err)
	}
}

func TestHubSecretRefConsumedByMemoryConfig(t *testing.T) {
	t.Parallel()
	h, _, _ := newSecretTestHub(t)

	done := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:    "Embedding API Key",
			Delivery: SecretDeliveryRef,
			Preset:   SecretPresetAPIToken,
		})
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
	if id == "" {
		t.Fatal("expected pending secretRef request")
	}

	if _, err := h.RespondSecret(context.Background(), id, SecretRespondParams{
		Action: "submit",
		Value:  "sk-embed-test-123",
	}); err != nil {
		t.Fatalf("RespondSecret: %v", err)
	}

	res := <-done
	if res.SecretRef == "" {
		t.Fatalf("expected secretRef, got %+v", res)
	}
	ref := res.SecretRef
	enabled := true
	baseURL := "http://127.0.0.1:1/v1"
	model := "emb-1"
	if err := h.SetMemoryConfig(MemoryConfigPatch{
		Embedding: &MemoryEmbedConfigPatch{
			Enabled: &enabled,
			BaseURL: &baseURL,
			Model:   &model,
			APIKey:  &ref,
		},
	}); err != nil {
		t.Fatalf("SetMemoryConfig with secretRef: %v", err)
	}
	if h.cfg.Memory.Embedding.APIKey != "sk-embed-test-123" {
		t.Fatalf("expected secretRef resolved into embedding apiKey, got %q", h.cfg.Memory.Embedding.APIKey)
	}
	if err := h.SetMemoryConfig(MemoryConfigPatch{
		Embedding: &MemoryEmbedConfigPatch{APIKey: &ref},
	}); err == nil {
		t.Fatalf("expected second consumption of one-time secretRef to fail")
	}
}

func TestHubSecretSubBotWaitingAndInterruptIsolation(t *testing.T) {
	t.Parallel()
	h, store, _ := newSecretTestHub(t)

	tk := state.BotTask{
		ID:        "tsk_sec_1",
		BotID:     "ops",
		Kind:      state.TaskKindWorker,
		Title:     "Deploy",
		Alias:     "deployer",
		Prompt:    "deploy",
		Status:    state.TaskStatusRunning,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if _, err := store.CreateBotTask(tk); err != nil {
		t.Fatalf("create task: %v", err)
	}

	subDone := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			TaskID: tk.ID,
			Label:  "Server sudo password",
			Preset: SecretPresetTerminal,
		})
		subDone <- res
	}()

	mainDone := make(chan SecretRequestResult, 1)
	go func() {
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:  "Main session token",
			Preset: SecretPresetAPIToken,
		})
		mainDone <- res
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := h.GetTask(tk.ID)
		if len(h.ListSecrets("ops")) == 2 && cur != nil && cur.Status == state.TaskStatusWaitingSecret {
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
	if mainRes.Status != SecretStatusCancelled {
		t.Fatalf("expected main secret cancelled, got %+v", mainRes)
	}

	rem := h.ListSecrets("ops")
	if len(rem) != 1 || rem[0].TaskID != tk.ID {
		t.Fatalf("sub-bot secret must survive main session interrupt, got %+v", rem)
	}

	if _, err := h.RespondSecret(context.Background(), rem[0].ID, SecretRespondParams{Action: "takeover"}); err != nil {
		t.Fatalf("takeover respond: %v", err)
	}
	subRes := <-subDone
	if subRes.Status != SecretStatusTakeoverRequested {
		t.Fatalf("expected takeover_requested, got %+v", subRes)
	}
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
		if err != nil || nodeID != "local" || nodeName != "" {
			t.Fatalf("resolveSecretNodeTarget(%q) = (%q, %q, %v), want (local, \"\", nil)", raw, nodeID, nodeName, err)
		}
	}

	tk := state.BotTask{
		ID:        "tsk_virt_1",
		BotID:     "ops",
		Kind:      state.TaskKindDesktop,
		Title:     "Virtual browser",
		Prompt:    "login",
		DeviceID:  "virtual:1",
		Status:    state.TaskStatusRunning,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if _, err := store.CreateBotTask(tk); err != nil {
		t.Fatalf("create task: %v", err)
	}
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
	if lane == nil {
		t.Fatal("expected ops lane")
	}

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
		res, _ := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
			Label:  "Portal Login",
			Preset: SecretPresetWebsiteLogin,
		})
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
	if secretID == "" {
		t.Fatal("expected pending secret")
	}

	time.Sleep(200 * time.Millisecond)
	if err := turnCtx.Err(); err != nil {
		t.Fatalf("expected main-session turn timeout to stay paused while waiting on secret card, got %v", err)
	}

	if _, err := h.RespondSecret(context.Background(), secretID, SecretRespondParams{
		Action: "submit",
		Value:  "pw-ok",
	}); err != nil {
		t.Fatalf("RespondSecret: %v", err)
	}
	res := <-done
	if res.Status != SecretStatusSaved {
		t.Fatalf("expected saved status, got %+v", res)
	}
}
