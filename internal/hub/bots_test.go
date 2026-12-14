package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestUpdateDeleteBotAndSharedUserMD(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	initialCfg := `{
  "defaultModel": "global-m",
  "bots": [
    {"id": "a", "name": "Bot A", "description": "Old", "harness": "fake"},
    {"id": "b", "name": "Bot B", "harness": "fake"}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(initialCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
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
	reg.Register(&fakeHarness{})

	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	empty := "   "
	if _, err := h.UpdateBot("a", BotUpdate{Name: &empty}); err == nil {
		t.Fatal("expected error for empty bot name")
	}

	newName := "Bot Alpha"
	newDesc := "Updated description"
	newInst := "# Alpha\nFollow strict rules."
	st, err := h.UpdateBot("a", BotUpdate{Name: &newName, Description: &newDesc, Instructions: &newInst})
	if err != nil {
		t.Fatalf("UpdateBot failed: %v", err)
	}
	if st.Name != "Bot Alpha" || st.Description != "Updated description" {
		t.Fatalf("unexpected updated status: %+v", st)
	}
	detail, err := h.GetBotDetail("a")
	if err != nil || detail.Instructions != "# Alpha\nFollow strict rules.\n" {
		t.Fatalf("unexpected instructions: %q, err=%v", detail.Instructions, err)
	}

	if err := h.SetSharedUserMD("Prefer concise Chinese replies."); err != nil {
		t.Fatalf("SetSharedUserMD failed: %v", err)
	}
	if got := h.SharedUserMD(); got != "Prefer concise Chinese replies.\n" {
		t.Fatalf("SharedUserMD = %q", got)
	}

	wsB := h.BotWorkspace("b")
	if err := h.DeleteBot("b"); err != nil {
		t.Fatalf("DeleteBot(b) failed: %v", err)
	}
	if _, ok := h.GetBot("b"); ok {
		t.Fatal("bot b still present after delete")
	}
	if _, err := os.Stat(wsB); err != nil {
		t.Fatalf("expected workspace %s to remain on disk: %v", wsB, err)
	}
	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var diskCfg config.HubConfig
	if err := json.Unmarshal(rawBytes, &diskCfg); err != nil {
		t.Fatal(err)
	}
	if len(diskCfg.Bots) != 1 || diskCfg.Bots[0].ID != "a" {
		t.Fatalf("unexpected bots on disk after delete: %+v", diskCfg.Bots)
	}

	if err := h.DeleteBot("a"); err == nil {
		t.Fatal("expected error when deleting the last bot")
	}
}

func TestBotAvatarAndColorCreateUpdatePersist(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"alpha","name":"Alpha"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&desktopWorkerFakeHarness{kind: "opencode"})
	h := New(cfg, store, nil, reg)
	defer h.Close()

	st, err := h.CreateBot(CreateBotRequest{
		ID:     "beta",
		Name:   "Beta",
		Tag:    "  Architect  ",
		Avatar: "Cat",
		Color:  "#3B82F6",
	})
	if err != nil {
		t.Fatalf("CreateBot failed: %v", err)
	}
	if st.Tag != "Architect" || st.Avatar != "pebble-2" || st.Color != "#3b82f6" {
		t.Fatalf("unexpected created tag/avatar/color: %+v", st)
	}

	if _, err := h.CreateBot(CreateBotRequest{ID: "bad-tag", Name: "BadTag", Tag: "12345678901234567"}); err == nil {
		t.Fatal("expected overly long tag on CreateBot to fail")
	}
	if _, err := h.CreateBot(CreateBotRequest{ID: "bad", Name: "Bad", Avatar: "alien"}); err == nil {
		t.Fatal("expected invalid avatar on CreateBot to fail")
	}
	if _, err := h.UpdateBot("beta", BotUpdate{Tag: ptr("line1\nline2")}); err == nil {
		t.Fatal("expected multiline tag on UpdateBot to fail")
	}
	if _, err := h.UpdateBot("beta", BotUpdate{Color: ptr("not-hex")}); err == nil {
		t.Fatal("expected invalid color on UpdateBot to fail")
	}

	upd, err := h.UpdateBot("beta", BotUpdate{Tag: ptr("DevOps"), Avatar: ptr("pebble-7"), Color: ptr("#10B981")})
	if err != nil {
		t.Fatalf("UpdateBot failed: %v", err)
	}
	if upd.Tag != "DevOps" || upd.Avatar != "pebble-7" || upd.Color != "#10b981" {
		t.Fatalf("unexpected updated tag/avatar/color: %+v", upd)
	}

	reloaded, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var found *config.BotConfig
	for i := range reloaded.Bots {
		if reloaded.Bots[i].ID == "beta" {
			found = &reloaded.Bots[i]
			break
		}
	}
	if found == nil || found.Tag != "DevOps" || found.Avatar != "pebble-7" || found.Color != "#10b981" {
		t.Fatalf("expected persisted tag/avatar/color in bots.json, got %+v", found)
	}

	cleared, err := h.UpdateBot("beta", BotUpdate{Tag: ptr(""), Avatar: ptr(""), Color: ptr("")})
	if err != nil {
		t.Fatalf("UpdateBot clear failed: %v", err)
	}
	if cleared.Tag != "" || cleared.Avatar != "" || cleared.Color != "" {
		t.Fatalf("expected empty tag/avatar/color after reset, got %+v", cleared)
	}
}

func ptr(s string) *string { return &s }

func TestDeleteBotCleansRipplesTargetWorktreeAndCleanWorktrees(t *testing.T) {
	tmp := t.TempDir()
	extRepo := filepath.Join(tmp, "ext-repo")
	initRippleTestGitRepo(t, extRepo)

	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"keep","name":"Keep","harness":"delbot"},{"id":"drop","name":"Drop","harness":"delbot"}]}`), 0o600); err != nil {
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
	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{
		kind: "delbot",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "dirty-worker" {
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "unsaved.txt"), []byte("keep me\n"), 0o644)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	})
	h := New(cfg, store, nil, reg)
	defer h.Close()

	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:        "drop",
		Title:        "Drop Bot Ripple",
		Goal:         "Verify DeleteBot cleanup",
		Workdir:      extRepo,
		TargetBranch: "feat/keep-after-delete",
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	cleanM, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "clean-worker",
		Role:  state.TaskRoleWorker,
		Brief: "Leave worktree clean",
	})
	if err != nil {
		t.Fatal(err)
	}
	dirtyM, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "dirty-worker",
		Role:  state.TaskRoleWorker,
		Brief: "Write unsaved.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "workers waiting", func() bool {
		t1, _ := h.GetTask(cleanM[0].ID)
		t2, _ := h.GetTask(dirtyM[0].ID)
		return t1 != nil && t2 != nil && t1.Status == state.TaskStatusWaiting && t2.Status == state.TaskStatusWaiting
	})
	cleanTaskBefore, _ := h.GetTask(cleanM[0].ID)
	dirtyTaskBefore, _ := h.GetTask(dirtyM[0].ID)
	targetWTPath := r.TargetWorktreePath

	if err := h.DeleteBot("drop"); err != nil {
		t.Fatalf("DeleteBot(drop): %v", err)
	}

	rAfter, err := h.GetRipple(r.ID)
	if err != nil || rAfter.Status != state.RippleStatusCancelled || rAfter.TargetWorktreePath != "" || rAfter.TargetBranch != "feat/keep-after-delete" {
		t.Fatalf("unexpected ripple after DeleteBot: %+v err=%v", rAfter, err)
	}
	if _, err := os.Stat(targetWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected target worktree directory removed on DeleteBot, err=%v", err)
	}
	if out, err := exec.Command("git", "-C", extRepo, "rev-parse", "--verify", "refs/heads/feat/keep-after-delete").CombinedOutput(); err != nil {
		t.Fatalf("expected TargetBranch preserved after DeleteBot: %v (%s)", err, string(out))
	}

	cleanAfter, _ := h.GetTask(cleanM[0].ID)
	dirtyAfter, _ := h.GetTask(dirtyM[0].ID)
	if cleanAfter.Status != state.TaskStatusCancelled || dirtyAfter.Status != state.TaskStatusCancelled {
		t.Fatalf("expected waiting tasks cancelled on DeleteBot, got clean=%s dirty=%s", cleanAfter.Status, dirtyAfter.Status)
	}
	if _, err := os.Stat(cleanTaskBefore.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected clean worktree pruned on DeleteBot, err=%v", err)
	}
	if _, err := os.Stat(dirtyTaskBefore.WorktreePath); err != nil {
		t.Fatalf("expected dirty worktree preserved on DeleteBot (IncludeDirty=false), err=%v", err)
	}
}

func TestBotAllowedProjectsCRUDTokensAndPreviewSessionPreserved(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"alpha","name":"Alpha","harness":"opencode"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&desktopWorkerFakeHarness{kind: "opencode"})
	reg.Register(&desktopWorkerFakeHarness{kind: "claude"})
	h := New(cfg, store, nil, reg)
	defer h.Close()

	if err := h.ValidateCreateBot(context.Background(), CreateBotRequest{
		ID:              "bad-proj",
		Name:            "Bad",
		AllowedProjects: []string{"../evil"},
	}, false); err == nil {
		t.Fatal("expected ValidateCreateBot to reject invalid allowedProjects")
	}
	if _, err := h.CreateBot(CreateBotRequest{
		ID:              "bad-proj",
		Name:            "Bad",
		AllowedProjects: []string{"bad id"},
	}); err == nil {
		t.Fatal("expected CreateBot to reject invalid allowedProjects")
	}

	created, err := h.CreateBot(CreateBotRequest{
		ID:              "qa",
		Name:            "QA Bot",
		Harness:         "opencode",
		AllowedProjects: []string{" proj-a ", "proj-b", "proj-a"},
	})
	if err != nil {
		t.Fatalf("CreateBot failed: %v", err)
	}
	if !slices.Equal(created.AllowedProjects, []string{"proj-a", "proj-b"}) {
		t.Fatalf("created AllowedProjects = %v, want [proj-a proj-b]", created.AllowedProjects)
	}

	// Verify bot token dynamically carries AllowedProjects and sub-bot token inherits them.
	botTok := h.GetOrIssueBotToken("qa")
	claims, ok := h.LookupScopedToken(botTok)
	if !ok || !slices.Equal(claims.AllowedProjects, []string{"proj-a", "proj-b"}) {
		t.Fatalf("bot token claims AllowedProjects = %v (ok=%v), want [proj-a proj-b]", claims.AllowedProjects, ok)
	}
	subTok := h.IssueScopedToken(ScopedTokenClaims{BotID: "qa", TaskID: "tsk_sub_1"})
	subClaims, ok := h.LookupScopedToken(subTok)
	if !ok || !slices.Equal(subClaims.AllowedProjects, []string{"proj-a", "proj-b"}) {
		t.Fatalf("sub-bot token claims AllowedProjects = %v (ok=%v), want [proj-a proj-b]", subClaims.AllowedProjects, ok)
	}

	// Omitting AllowedProjects on UpdateBot must preserve existing allowlist.
	updDesc := "Updated QA"
	stPreserved, err := h.UpdateBot("qa", BotUpdate{Description: &updDesc})
	if err != nil {
		t.Fatalf("UpdateBot description failed: %v", err)
	}
	if !slices.Equal(stPreserved.AllowedProjects, []string{"proj-a", "proj-b"}) {
		t.Fatalf("omitted AllowedProjects clobbered allowlist: %v", stPreserved.AllowedProjects)
	}

	// Invalid AllowedProjects update must fail without mutating state.
	if _, err := h.UpdateBot("qa", BotUpdate{AllowedProjects: []string{"bad.git"}}); err == nil {
		t.Fatal("expected UpdateBot to reject invalid allowedProjects")
	}

	// Updating AllowedProjects persists cleanly via UpdateRaw and updates live bot token claims.
	stUpdated, err := h.UpdateBot("qa", BotUpdate{AllowedProjects: []string{" proj-c "}})
	if err != nil {
		t.Fatalf("UpdateBot allowedProjects failed: %v", err)
	}
	if !slices.Equal(stUpdated.AllowedProjects, []string{"proj-c"}) {
		t.Fatalf("updated AllowedProjects = %v, want [proj-c]", stUpdated.AllowedProjects)
	}
	claimsAfter, ok := h.LookupScopedToken(botTok)
	if !ok || !slices.Equal(claimsAfter.AllowedProjects, []string{"proj-c"}) {
		t.Fatalf("expected live bot token claims updated to [proj-c], got %v", claimsAfter.AllowedProjects)
	}

	reloaded, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var found *config.BotConfig
	for i := range reloaded.Bots {
		if reloaded.Bots[i].ID == "qa" {
			found = &reloaded.Bots[i]
			break
		}
	}
	if found == nil || !slices.Equal(found.AllowedProjects, []string{"proj-c"}) {
		t.Fatalf("expected persisted allowedProjects=[proj-c], got %+v", found)
	}

	// Explicit empty slice clears back to unrestricted.
	stCleared, err := h.UpdateBot("qa", BotUpdate{AllowedProjects: []string{}})
	if err != nil {
		t.Fatalf("UpdateBot clear allowedProjects failed: %v", err)
	}
	if len(stCleared.AllowedProjects) != 0 {
		t.Fatalf("expected cleared AllowedProjects to be empty, got %v", stCleared.AllowedProjects)
	}
	claimsCleared, ok := h.LookupScopedToken(botTok)
	if !ok || len(claimsCleared.AllowedProjects) != 0 {
		t.Fatalf("expected cleared live bot token claims to be unrestricted, got %v", claimsCleared.AllowedProjects)
	}

	// ValidateBotUpdate must report SessionWillArchive=false on harness switch.
	nextH := "claude"
	preview, err := h.ValidateBotUpdate(context.Background(), "qa", BotUpdate{Harness: &nextH}, false)
	if err != nil {
		t.Fatalf("ValidateBotUpdate failed: %v", err)
	}
	if !preview.HarnessChanged || preview.SessionWillArchive {
		t.Fatalf("expected HarnessChanged=true and SessionWillArchive=false, got %+v", preview)
	}
}
