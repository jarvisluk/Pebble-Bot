package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type blockingTurnHarness struct {
	kind    string
	started chan struct{}
	release chan struct{}
}

func (b *blockingTurnHarness) Kind() string                          { return b.kind }
func (b *blockingTurnHarness) Label() string                         { return b.kind }
func (b *blockingTurnHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (b *blockingTurnHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if b.started != nil {
		select {
		case b.started <- struct{}{}:
		default:
		}
	}
	if b.release != nil {
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &harness.TurnResult{SessionID: "sess-1", Text: "ok"}, nil
}
func (b *blockingTurnHarness) Close() {}

func TestPrimaryBotSelectionAndTrashLifecycle(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_FORGE_SECRET", "top-secret-val")
	rawJSON := `{
  "http": {"host": "127.0.0.1", "port": 3789},
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate", "harness": "opencode"},
    {"id": "assistant", "name": "Pebble", "tag": "Chief", "workspace": "./workspaces/assistant", "harness": "opencode"},
    {"id": "forge", "name": "Forge", "tag": "Dev", "workspace": "./workspaces/forge", "harness": "opencode", "env": {"API_KEY": "${TEST_FORGE_SECRET}"}}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(rawJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&blockingTurnHarness{kind: "opencode"})
	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	if got := h.PrimaryBotID(); got != "assistant" {
		t.Fatalf("expected default primary bot assistant, got %q", got)
	}
	sts, err := h.Status("")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sts {
		wantPrimary := st.ID == "assistant"
		if st.IsPrimary != wantPrimary {
			t.Fatalf("bot %q IsPrimary=%v, want %v", st.ID, st.IsPrimary, wantPrimary)
		}
	}

	if err := h.DeleteBot("assistant"); !errors.Is(err, ErrCannotDeletePrimaryBot) {
		t.Fatalf("expected ErrCannotDeletePrimaryBot, got %v", err)
	}

	forgeWS := filepath.Join(tmp, "workspaces", "forge")
	if err := os.MkdirAll(forgeWS, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(forgeWS, "AGENTS.md"), []byte("# Forge Rules\nBuild Pebble.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(forgeWS, "notes.txt"), []byte("keep-during-trash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(state.ChatMessage{BotID: "forge", SessionID: "s1", Role: "user", Text: "hello forge"}); err != nil {
		t.Fatal(err)
	}

	if err := h.DeleteBotWithActor("forge", "bot:assistant"); err != nil {
		t.Fatalf("DeleteBotWithActor(forge): %v", err)
	}
	if _, ok := h.GetBot("forge"); ok {
		t.Fatal("expected forge removed from active bots")
	}
	if got, err := os.ReadFile(filepath.Join(forgeWS, "notes.txt")); err != nil || string(got) != "keep-during-trash\n" {
		t.Fatalf("expected workspace preserved in trash, got %q err=%v", string(got), err)
	}

	trash, err := h.ListTrashedBots()
	if err != nil {
		t.Fatal(err)
	}
	if len(trash) != 1 || trash[0].ID != "forge" || trash[0].DeletedBy != "bot:assistant" || trash[0].RemainingSec <= 0 {
		t.Fatalf("unexpected trash list: %+v", trash)
	}

	restored, err := h.RestoreTrashedBot("forge")
	if err != nil {
		t.Fatalf("RestoreTrashedBot(forge): %v", err)
	}
	if restored.ID != "forge" || restored.Tag != "Dev" {
		t.Fatalf("unexpected restored bot: %+v", restored)
	}
	rawDisk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !containsSubstr(string(rawDisk), "${TEST_FORGE_SECRET}") {
		t.Fatalf("expected restored bot config to preserve ${TEST_FORGE_SECRET}, got:\n%s", string(rawDisk))
	}
	msgs, err := h.Messages("forge", 20)
	if err != nil || len(msgs) != 1 || msgs[0].Text != "hello forge" {
		t.Fatalf("expected restored messages preserved, got %+v err=%v", msgs, err)
	}
	trashAfterRestore, err := h.ListTrashedBots()
	if err != nil || len(trashAfterRestore) != 0 {
		t.Fatalf("expected empty trash after restore, got %+v err=%v", trashAfterRestore, err)
	}

	if err := h.DeleteBot("forge"); err != nil {
		t.Fatalf("second DeleteBot(forge): %v", err)
	}
	if err := h.PurgeTrashedBot("forge"); err != nil {
		t.Fatalf("PurgeTrashedBot(forge): %v", err)
	}
	if _, err := os.Stat(forgeWS); !os.IsNotExist(err) {
		t.Fatalf("expected managed workspace removed on permanent purge, err=%v", err)
	}
	msgsAfterPurge, err := store.ListMessages("forge", 20)
	if err != nil || len(msgsAfterPurge) != 0 {
		t.Fatalf("expected messages purged, got %+v err=%v", msgsAfterPurge, err)
	}

	if err := h.SetPrimaryBotID("slate"); err != nil {
		t.Fatalf("SetPrimaryBotID(slate): %v", err)
	}
	if h.PrimaryBotID() != "slate" {
		t.Fatalf("expected primary bot slate, got %q", h.PrimaryBotID())
	}
	if err := h.DeleteBot("assistant"); err != nil {
		t.Fatalf("expected former primary assistant deletable after switching primary, got %v", err)
	}
	if purged := h.PurgeExpiredTrashedBots(time.Now().UTC().Add(8 * 24 * time.Hour)); purged != 1 {
		t.Fatalf("expected 1 expired bot purged, got %d", purged)
	}
}

func TestPurgeTrashedBotPreservesExternalWorkspace(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extDir := t.TempDir()
	keepFile := filepath.Join(extDir, "important.txt")
	if err := os.WriteFile(keepFile, []byte("do-not-delete\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(&blockingTurnHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot:  tmp,
		SharedDir:    filepath.Join(tmp, "workspaces", "_shared"),
		PrimaryBotID: "assistant",
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Pebble", Workspace: filepath.Join(tmp, "workspaces", "assistant"), Harness: "opencode"},
			{ID: "ext", Name: "External", Workspace: extDir, Harness: "opencode"},
		},
	}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	if err := h.DeleteBot("ext"); err != nil {
		t.Fatalf("DeleteBot(ext): %v", err)
	}
	if err := h.PurgeTrashedBot("ext"); err != nil {
		t.Fatalf("PurgeTrashedBot(ext): %v", err)
	}
	if got, err := os.ReadFile(keepFile); err != nil || string(got) != "do-not-delete\n" {
		t.Fatalf("external workspace file must never be deleted on purge, got %q err=%v", string(got), err)
	}
}

func TestPrimaryBotScopedManagePermissionOnlyDuringDirectUserTurn(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	reg := harness.NewRegistry()
	reg.Register(&blockingTurnHarness{kind: "opencode", started: started, release: release})

	cfg := &config.HubConfig{
		ProjectRoot:  tmp,
		SharedDir:    filepath.Join(tmp, "workspaces", "_shared"),
		PrimaryBotID: "assistant",
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Pebble", Workspace: filepath.Join(tmp, "workspaces", "assistant"), Harness: "opencode"},
			{ID: "worker", Name: "Worker", Workspace: filepath.Join(tmp, "workspaces", "worker"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	primaryTok := h.GetOrIssueBotToken("assistant")
	workerTok := h.GetOrIssueBotToken("worker")

	if claims, ok := h.LookupScopedToken(primaryTok); !ok || claims.CanManageBots {
		t.Fatalf("expected CanManageBots=false when primary bot is idle, got ok=%v claims=%+v", ok, claims)
	}

	done := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "assistant", "create forge", SendOptions{Source: "web"})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for direct user turn to start")
	}

	if claims, ok := h.LookupScopedToken(primaryTok); !ok || !claims.CanManageBots {
		t.Fatalf("expected CanManageBots=true during active direct user turn, got ok=%v claims=%+v", ok, claims)
	}
	if claims, ok := h.LookupScopedToken(workerTok); !ok || claims.CanManageBots {
		t.Fatalf("expected CanManageBots=false for non-primary bot, got ok=%v claims=%+v", ok, claims)
	}
	subTok := h.IssueScopedToken(ScopedTokenClaims{BotID: "assistant", TaskID: "tsk_1", DynamicApprove: true})
	if claims, ok := h.LookupScopedToken(subTok); !ok || claims.CanManageBots {
		t.Fatalf("expected CanManageBots=false for primary bot sub-task, got ok=%v claims=%+v", ok, claims)
	}
	cuTok := h.IssueScopedToken(ScopedTokenClaims{BotID: "assistant", Role: "computer_use", DynamicApprove: true})
	if claims, ok := h.LookupScopedToken(cuTok); !ok || claims.CanManageBots {
		t.Fatalf("expected CanManageBots=false for computer_use worker, got ok=%v claims=%+v", ok, claims)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("direct user turn failed: %v", err)
	}

	if claims, ok := h.LookupScopedToken(primaryTok); !ok || claims.CanManageBots {
		t.Fatalf("expected CanManageBots=false after direct user turn ends, got ok=%v claims=%+v", ok, claims)
	}

	releaseRoutine := make(chan struct{})
	reg.Register(&blockingTurnHarness{kind: "claude", started: started, release: releaseRoutine})
	if _, err := h.UpdateBot("assistant", BotUpdate{Harness: strPtr("claude")}); err != nil {
		t.Fatal(err)
	}
	routineDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "assistant", "nightly check", SendOptions{Source: "routine:nightly"})
		routineDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for routine turn to start")
	}
	if claims, ok := h.LookupScopedToken(primaryTok); !ok || claims.CanManageBots {
		t.Fatalf("expected CanManageBots=false during routine turn, got ok=%v claims=%+v", ok, claims)
	}
	close(releaseRoutine)
	if err := <-routineDone; err != nil {
		t.Fatalf("routine turn failed: %v", err)
	}
}

func containsSubstr(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
