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
	kind             string
	started, release chan struct{}
}

func (b *blockingTurnHarness) Kind() string                             { return b.kind }
func (b *blockingTurnHarness) Label() string                            { return b.kind }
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
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	t.Setenv("TEST_FORGE_SECRET", "top-secret-val")
	rawJSON := `{
  "http": {"host": "127.0.0.1", "port": 3789},
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate", "harness": "opencode"},
    {"id": "assistant", "name": "Pebble", "tag": "Chief", "workspace": "./workspaces/assistant", "harness": "opencode"},
    {"id": "forge", "name": "Forge", "tag": "Dev", "workspace": "./workspaces/forge", "harness": "opencode", "env": {"API_KEY": "${TEST_FORGE_SECRET}"}}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(rawJSON), 0o600))
	cfg, _, err := config.Load(tmp, cfgPath)
	tbMust(t, err)
	store, err := state.NewStore(cfg.StateFile)
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&blockingTurnHarness{kind: "opencode"})
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	tbGotEq(t, h.PrimaryBotID(), "assistant", "expected default primary bot assistant, got %q")
	sts, err := h.Status("")
	tbMust(t, err)
	for _, st := range sts {
		wantPrimary := st.ID == "assistant"
		tbFailIf(t, st.IsPrimary != wantPrimary, "bot %q IsPrimary=%v, want %v", st.ID, st.IsPrimary, wantPrimary)
	}
	if err := h.DeleteBot("assistant"); !errors.Is(err, ErrCannotDeletePrimaryBot) {
		t.Fatalf("expected ErrCannotDeletePrimaryBot, got %v", err)
	}
	forgeWS := filepath.Join(tmp, "workspaces", "forge")
	tbMust(t, os.MkdirAll(forgeWS, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(forgeWS, "AGENTS.md"), []byte("# Forge Rules\nBuild Pebble.\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(forgeWS, "notes.txt"), []byte("keep-during-trash\n"), 0o644))
	tbMust(t, tbDrop1(store.AppendMessage(state.ChatMessage{BotID: "forge", SessionID: "s1", Role: "user", Text: "hello forge"})))
	tbMustf(t, h.DeleteBotWithActor("forge", "bot:assistant"), "DeleteBotWithActor(forge): %v")
	if _, ok := h.GetBot("forge"); ok {
		t.Fatal("expected forge removed from active bots")
	}
	if got, err := os.ReadFile(filepath.Join(forgeWS, "notes.txt")); err != nil || string(got) != "keep-during-trash\n" {
		t.Fatalf("expected workspace preserved in trash, got %q err=%v", string(got), err)
	}
	trash, err := h.ListTrashedBots()
	tbMust(t, err)
	tbFailIf(t, len(trash) != 1 || trash[0].ID != "forge" || trash[0].DeletedBy != "bot:assistant" || trash[0].RemainingSec <= 0, "unexpected trash list: %+v", trash)
	restored, err := h.RestoreTrashedBot("forge")
	tbFailIf(t, err != nil, "RestoreTrashedBot(forge): %v", err)
	tbFailIf(t, restored.ID != "forge" || restored.Tag != "Dev", "unexpected restored bot: %+v", restored)
	rawDisk, err := os.ReadFile(cfgPath)
	tbMust(t, err)
	tbFailIf(t, !containsSubstr(string(rawDisk), "${TEST_FORGE_SECRET}"), "expected restored bot config to preserve ${TEST_FORGE_SECRET}, got:\n%s", string(rawDisk))
	msgs, err := h.Messages("forge", 20)
	tbFailIf(t, err != nil || len(msgs) != 1 || msgs[0].Text != "hello forge", "expected restored messages preserved, got %+v err=%v", msgs, err)
	trashAfterRestore, err := h.ListTrashedBots()
	tbFailIf(t, err != nil || len(trashAfterRestore) != 0, "expected empty trash after restore, got %+v err=%v", trashAfterRestore, err)
	tbMustf(t, h.DeleteBot("forge"), "second DeleteBot(forge): %v")
	tbMustf(t, h.PurgeTrashedBot("forge"), "PurgeTrashedBot(forge): %v")
	if _, err := os.Stat(forgeWS); !os.IsNotExist(err) {
		t.Fatalf("expected managed workspace removed on permanent purge, err=%v", err)
	}
	msgsAfterPurge, err := store.ListMessages("forge", 20)
	tbFailIf(t, err != nil || len(msgsAfterPurge) != 0, "expected messages purged, got %+v err=%v", msgsAfterPurge, err)
	tbMustf(t, h.SetPrimaryBotID("slate"), "SetPrimaryBotID(slate): %v")
	tbLazyF(t, h.PrimaryBotID() != "slate", "expected primary bot slate, got %q", func() []any { return []any{h.PrimaryBotID()} })
	tbMustf(t, h.DeleteBot("assistant"), "expected former primary assistant deletable after switching primary, got %v")
	tbGotEq(t, h.PurgeExpiredTrashedBots(time.Now().UTC().Add(8*24*time.Hour)), 1, "expected 1 expired bot purged, got %d")
}
func TestPurgeTrashedBotPreservesExternalWorkspace(t *testing.T) {
	t.Parallel()
	tmp, extDir := t.TempDir(), t.TempDir()
	keepFile := filepath.Join(extDir, "important.txt")
	tbMust(t, os.WriteFile(keepFile, []byte("do-not-delete\n"), 0o644))
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(&blockingTurnHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), PrimaryBotID: "assistant", Bots: []config.BotConfig{{ID: "assistant", Name: "Pebble", Workspace: filepath.Join(tmp, "workspaces", "assistant"), Harness: "opencode"}, {ID: "ext", Name: "External", Workspace: extDir, Harness: "opencode"}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	tbMustf(t, h.DeleteBot("ext"), "DeleteBot(ext): %v")
	tbMustf(t, h.PurgeTrashedBot("ext"), "PurgeTrashedBot(ext): %v")
	if got, err := os.ReadFile(keepFile); err != nil || string(got) != "do-not-delete\n" {
		t.Fatalf("external workspace file must never be deleted on purge, got %q err=%v", string(got), err)
	}
}
func TestPrimaryBotScopedChiefPermissionsAndSubtaskIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(&blockingTurnHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), PrimaryBotID: "assistant", Bots: []config.BotConfig{{ID: "assistant", Name: "Pebble", Workspace: filepath.Join(tmp, "workspaces", "assistant"), Harness: "opencode"}, {ID: "worker", Name: "Worker", Workspace: filepath.Join(tmp, "workspaces", "worker"), Harness: "opencode"}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	primaryTok, workerTok := h.GetOrIssueBotToken("assistant"), h.GetOrIssueBotToken("worker")
	if claims, ok := h.LookupScopedToken(primaryTok); !ok || !claims.IsChief || !claims.CanManageBots || claims.CanApprove {
		t.Fatalf("expected Chief/primary bot token to have IsChief=true, CanManageBots=true, CanApprove=false by default, got ok=%v claims=%+v", ok, claims)
	}
	if claims, ok := h.LookupScopedToken(workerTok); !ok || claims.IsChief || claims.CanManageBots {
		t.Fatalf("expected non-primary bot to have IsChief=false, CanManageBots=false, got ok=%v claims=%+v", ok, claims)
	}
	subTok := h.IssueScopedToken(ScopedTokenClaims{BotID: "assistant", TaskID: "tsk_1", DynamicApprove: true, IsChief: true})
	if claims, ok := h.LookupScopedToken(subTok); !ok || claims.IsChief || claims.CanManageBots {
		t.Fatalf("expected primary bot sub-task to have IsChief=false, CanManageBots=false, got ok=%v claims=%+v", ok, claims)
	}
	cuTok := h.IssueScopedToken(ScopedTokenClaims{BotID: "assistant", Role: "computer_use", DynamicApprove: true, IsChief: true})
	if claims, ok := h.LookupScopedToken(cuTok); !ok || claims.IsChief || claims.CanManageBots || claims.CanApprove {
		t.Fatalf("expected computer_use worker to have IsChief=false, CanManageBots=false, CanApprove=false, got ok=%v claims=%+v", ok, claims)
	}
	probeTok := h.IssueScopedToken(ScopedTokenClaims{BotID: "assistant", Role: "watch_probe", DynamicApprove: true, IsChief: true})
	if claims, ok := h.LookupScopedToken(probeTok); !ok || claims.IsChief || claims.CanManageBots || claims.CanApprove {
		t.Fatalf("expected watch_probe worker to have IsChief=false, CanManageBots=false, CanApprove=false, got ok=%v claims=%+v", ok, claims)
	}
	tbMustf(t, h.SetPrimaryBotID("worker"), "SetPrimaryBotID(worker): %v")
	if claims, ok := h.LookupScopedToken(primaryTok); !ok || claims.IsChief || claims.CanManageBots {
		t.Fatalf("expected former primary bot to lose Chief permissions immediately, got ok=%v claims=%+v", ok, claims)
	}
	if claims, ok := h.LookupScopedToken(workerTok); !ok || !claims.IsChief || !claims.CanManageBots || claims.CanApprove {
		t.Fatalf("expected new primary bot worker to gain Chief permissions (without implicit CanApprove), got ok=%v claims=%+v", ok, claims)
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
