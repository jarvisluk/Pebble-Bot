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
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	initialCfg := `{
  "defaultModel": "global-m",
  "bots": [
    {"id": "a", "name": "Bot A", "description": "Old", "harness": "fake"},
    {"id": "b", "name": "Bot B", "harness": "fake"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(initialCfg), 0o600))
	cfg, _, err := config.Load(tmp, cfgPath)
	tbFailIf(t, err != nil, "load config: %v", err)
	store, err := state.NewStore(cfg.StateFile)
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	empty := "   "
	tbFailNowIf(t, tbDrop1(h.UpdateBot("a", BotUpdate{Name: &empty})) == nil, "expected error for empty bot name")
	newName, newDesc, newInst := "Bot Alpha", "Updated description", "# Alpha\nFollow strict rules."
	st, err := h.UpdateBot("a", BotUpdate{Name: &newName, Description: &newDesc, Instructions: &newInst})
	tbFailIf(t, err != nil, "UpdateBot failed: %v", err)
	tbFailIf(t, st.Name != "Bot Alpha" || st.Description != "Updated description", "unexpected updated status: %+v", st)
	detail, err := h.GetBotDetail("a")
	tbLazyF(t, err != nil || detail.Instructions != "# Alpha\nFollow strict rules.\n", "unexpected instructions: %q, err=%v", func() []any { return []any{detail.Instructions, err} })
	tbMustf(t, h.SetSharedUserMD("Prefer concise Chinese replies."), "SetSharedUserMD failed: %v")
	tbGotEq(t, h.SharedUserMD(), "Prefer concise Chinese replies.\n", "SharedUserMD = %q")
	wsB := h.BotWorkspace("b")
	tbMustf(t, h.DeleteBot("b"), "DeleteBot(b) failed: %v")
	if _, ok := h.GetBot("b"); ok {
		t.Fatal("bot b still present after delete")
	}
	if _, err := os.Stat(wsB); err != nil {
		t.Fatalf("expected workspace %s to remain on disk: %v", wsB, err)
	}
	rawBytes := tbVal(os.ReadFile(cfgPath))(t)
	var diskCfg config.HubConfig
	tbMust(t, json.Unmarshal(rawBytes, &diskCfg))
	tbLazyF(t, len(diskCfg.Bots) != 1 || diskCfg.Bots[0].ID != "a", "unexpected bots on disk after delete: %+v", func() []any { return []any{diskCfg.Bots} })
	tbFailNowIf(t, h.DeleteBot("a") == nil, "expected error when deleting the last bot")
}
func TestBotAvatarAndColorCreateUpdatePersist(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"alpha","name":"Alpha"}]}`), 0o600))
	cfg, _ := tbVal2(config.Load(tmp, cfgPath))(t)
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&desktopWorkerFakeHarness{kind: "opencode"})
	h := New(cfg, store, nil, reg)
	defer h.Close()
	st := tbVal(h.CreateBot(CreateBotRequest{ID: "beta", Name: "Beta", Tag: "  Architect  ", Avatar: "Cat", Color: "#3B82F6"}))(t, "CreateBot failed: %v")
	tbFailIf(t, st.Tag != "Architect" || st.Avatar != "pebble-2" || st.Color != "#3b82f6", "unexpected created tag/avatar/color: %+v", st)
	tbFailNowIf(t, tbDrop1(h.CreateBot(CreateBotRequest{ID: "bad-tag", Name: "BadTag", Tag: "12345678901234567"})) == nil, "expected overly long tag on CreateBot to fail")
	tbFailNowIf(t, tbDrop1(h.CreateBot(CreateBotRequest{ID: "bad", Name: "Bad", Avatar: "alien"})) == nil, "expected invalid avatar on CreateBot to fail")
	tbFailNowIf(t, tbDrop1(h.UpdateBot("beta", BotUpdate{Tag: ptr("line1\nline2")})) == nil, "expected multiline tag on UpdateBot to fail")
	tbFailNowIf(t, tbDrop1(h.UpdateBot("beta", BotUpdate{Color: ptr("not-hex")})) == nil, "expected invalid color on UpdateBot to fail")
	upd := tbVal(h.UpdateBot("beta", BotUpdate{Tag: ptr("DevOps"), Avatar: ptr("pebble-7"), Color: ptr("#10B981")}))(t, "UpdateBot failed: %v")
	tbFailIf(t, upd.Tag != "DevOps" || upd.Avatar != "pebble-7" || upd.Color != "#10b981", "unexpected updated tag/avatar/color: %+v", upd)
	tbMust(t, h.FlushConfigPersist())
	reloaded, _ := tbVal2(config.Load(tmp, cfgPath))(t)
	var found *config.BotConfig
	for i := range reloaded.Bots {
		if reloaded.Bots[i].ID == "beta" {
			found = &reloaded.Bots[i]
			break
		}
	}
	tbFailIf(t, found == nil || found.Tag != "DevOps" || found.Avatar != "pebble-7" || found.Color != "#10b981", "expected persisted tag/avatar/color in bots.json, got %+v", found)
	cleared := tbVal(h.UpdateBot("beta", BotUpdate{Tag: ptr(""), Avatar: ptr(""), Color: ptr("")}))(t, "UpdateBot clear failed: %v")
	tbFailIf(t, cleared.Tag != "" || cleared.Avatar != "" || cleared.Color != "", "expected empty tag/avatar/color after reset, got %+v", cleared)
}
func ptr(s string) *string { return &s }
func TestDeleteBotCleansRipplesTargetWorktreeAndCleanWorktrees(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRepo := filepath.Join(tmp, "ext-repo")
	initRippleTestGitRepo(t, extRepo)
	cfgDir := filepath.Join(tmp, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"keep","name":"Keep","harness":"delbot"},{"id":"drop","name":"Drop","harness":"delbot"}]}`), 0o600))
	cfg, _, err := config.Load(tmp, cfgPath)
	tbMust(t, err)
	store, err := state.NewStore(cfg.StateFile)
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{
		kind: "delbot",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "dirty-worker", func() { _ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "unsaved.txt"), []byte("keep me\n"), 0o644) })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	})
	h := New(cfg, store, nil, reg)
	defer h.Close()
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "drop", Title: "Drop Bot Ripple", Goal: "Verify DeleteBot cleanup", Workdir: extRepo, TargetBranch: "feat/keep-after-delete"})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	cleanM, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "clean-worker", Role: state.TaskRoleWorker, Brief: "Leave worktree clean"})
	tbMust(t, err)
	dirtyM, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "dirty-worker", Role: state.TaskRoleWorker, Brief: "Write unsaved.txt"})
	tbMust(t, err)
	waitCondition(t, 4*time.Second, "workers completed", func() bool {
		t1, _ := h.GetTask(cleanM[0].ID)
		t2, _ := h.GetTask(dirtyM[0].ID)
		return t1 != nil && t2 != nil && t1.Status == state.TaskStatusCompleted && t2.Status == state.TaskStatusCompleted
	})
	cleanTaskBefore, _ := h.GetTask(cleanM[0].ID)
	dirtyTaskBefore, _ := h.GetTask(dirtyM[0].ID)
	targetWTPath := r.TargetWorktreePath
	tbMustf(t, h.DeleteBot("drop"), "DeleteBot(drop): %v")
	rAfter, err := h.GetRipple(r.ID)
	tbFailIf(t, err != nil || rAfter.Status != state.RippleStatusCancelled || rAfter.TargetWorktreePath != "" || rAfter.TargetBranch != "feat/keep-after-delete", "unexpected ripple after DeleteBot: %+v err=%v", rAfter, err)
	if _, err := os.Stat(targetWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected target worktree directory removed on DeleteBot, err=%v", err)
	}
	if out, err := exec.Command("git", "-C", extRepo, "rev-parse", "--verify", "refs/heads/feat/keep-after-delete").CombinedOutput(); err != nil {
		t.Fatalf("expected TargetBranch preserved after DeleteBot: %v (%s)", err, string(out))
	}
	cleanAfter, _ := h.GetTask(cleanM[0].ID)
	if dirtyAfter, _ := h.GetTask(dirtyM[0].ID); !state.IsTaskTerminalStatus(cleanAfter.Status) || !state.IsTaskTerminalStatus(dirtyAfter.Status) {
		t.Fatalf("expected tasks terminal after DeleteBot, got clean=%s dirty=%s", cleanAfter.Status, dirtyAfter.Status)
	}
	if _, err := os.Stat(cleanTaskBefore.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected clean worktree pruned on DeleteBot, err=%v", err)
	}
	tbMustf(t, tbDrop1(os.Stat(dirtyTaskBefore.WorktreePath)), "expected dirty worktree preserved on DeleteBot (IncludeDirty=false), err=%v")
}
func TestBotAllowedProjectsCRUDTokensAndPreviewSessionPreserved(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"alpha","name":"Alpha","harness":"opencode"}]}`), 0o600))
	cfg, _ := tbVal2(config.Load(tmp, cfgPath))(t)
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&desktopWorkerFakeHarness{kind: "opencode"})
	reg.Register(&desktopWorkerFakeHarness{kind: "claude"})
	h := New(cfg, store, nil, reg)
	defer h.Close()
	tbFailNowIf(t, h.ValidateCreateBot(context.Background(), CreateBotRequest{ID: "bad-proj", Name: "Bad", AllowedProjects: []string{"../evil"}}, false) == nil, "expected ValidateCreateBot to reject invalid allowedProjects")
	tbFailNowIf(t, tbDrop1(h.CreateBot(CreateBotRequest{ID: "bad-proj", Name: "Bad", AllowedProjects: []string{"bad id"}})) == nil, "expected CreateBot to reject invalid allowedProjects")
	created := tbVal(h.CreateBot(CreateBotRequest{ID: "qa", Name: "QA Bot", Harness: "opencode", AllowedProjects: []string{" proj-a ", "proj-b", "proj-a"}}))(t, "CreateBot failed: %v")
	tbLazyF(t, !slices.Equal(created.AllowedProjects, []string{"proj-a", "proj-b"}), "created AllowedProjects = %v, want [proj-a proj-b]", func() []any { return []any{created.AllowedProjects} })
	botTok := h.GetOrIssueBotToken("qa")
	claims, ok := h.LookupScopedToken(botTok)
	tbLazyF(t, !ok || !slices.Equal(claims.AllowedProjects, []string{"proj-a", "proj-b"}), "bot token claims AllowedProjects = %v (ok=%v), want [proj-a proj-b]", func() []any { return []any{claims.AllowedProjects, ok} })
	subTok := h.IssueScopedToken(ScopedTokenClaims{BotID: "qa", TaskID: "tsk_sub_1"})
	subClaims, ok := h.LookupScopedToken(subTok)
	tbLazyF(t, !ok || !slices.Equal(subClaims.AllowedProjects, []string{"proj-a", "proj-b"}), "sub-bot token claims AllowedProjects = %v (ok=%v), want [proj-a proj-b]", func() []any { return []any{subClaims.AllowedProjects, ok} })
	updDesc := "Updated QA"
	stPreserved := tbVal(h.UpdateBot("qa", BotUpdate{Description: &updDesc}))(t, "UpdateBot description failed: %v")
	tbLazyF(t, !slices.Equal(stPreserved.AllowedProjects, []string{"proj-a", "proj-b"}), "omitted AllowedProjects clobbered allowlist: %v", func() []any { return []any{stPreserved.AllowedProjects} })
	tbFailNowIf(t, tbDrop1(h.UpdateBot("qa", BotUpdate{AllowedProjects: []string{"bad.git"}})) == nil, "expected UpdateBot to reject invalid allowedProjects")
	if stUpdated := tbVal(h.UpdateBot("qa", BotUpdate{AllowedProjects: []string{" proj-c "}}))(t, "UpdateBot allowedProjects failed: %v"); !slices.Equal(stUpdated.AllowedProjects, []string{"proj-c"}) {
		t.Fatalf("updated AllowedProjects = %v, want [proj-c]", stUpdated.AllowedProjects)
	}
	claimsAfter, ok := h.LookupScopedToken(botTok)
	tbLazyF(t, !ok || !slices.Equal(claimsAfter.AllowedProjects, []string{"proj-c"}), "expected live bot token claims updated to [proj-c], got %v", func() []any { return []any{claimsAfter.AllowedProjects} })
	tbMust(t, h.FlushConfigPersist())
	reloaded, _ := tbVal2(config.Load(tmp, cfgPath))(t)
	var found *config.BotConfig
	for i := range reloaded.Bots {
		if reloaded.Bots[i].ID == "qa" {
			found = &reloaded.Bots[i]
			break
		}
	}
	tbFailIf(t, found == nil || !slices.Equal(found.AllowedProjects, []string{"proj-c"}), "expected persisted allowedProjects=[proj-c], got %+v", found)
	if stCleared := tbVal(h.UpdateBot("qa", BotUpdate{AllowedProjects: []string{}}))(t, "UpdateBot clear allowedProjects failed: %v"); len(stCleared.AllowedProjects) != 0 {
		t.Fatalf("expected cleared AllowedProjects to be empty, got %v", stCleared.AllowedProjects)
	}
	if claimsCleared, ok := h.LookupScopedToken(botTok); !ok || len(claimsCleared.AllowedProjects) != 0 {
		t.Fatalf("expected cleared live bot token claims to be unrestricted, got %v", claimsCleared.AllowedProjects)
	}
	nextH := "claude"
	preview := tbVal(h.ValidateBotUpdate(context.Background(), "qa", BotUpdate{Harness: &nextH}, false))(t, "ValidateBotUpdate failed: %v")
	tbFailIf(t, !preview.HarnessChanged || preview.SessionWillArchive, "expected HarnessChanged=true and SessionWillArchive=false, got %+v", preview)
}

func TestCreateBotInheritsDefaultHarnessAndModelWithoutCustomFallback(t *testing.T) {
	origDetect := detectHarnessFunc
	t.Cleanup(func() { detectHarnessFunc = origDetect })
	detectHarnessFunc = func(kind string) (bool, string) {
		return kind == "claude", "/usr/bin/" + kind
	}

	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"parent","name":"Parent","harness":"custom-ready","model":"custom-model"}]}`), 0o600))
	cfg, _ := tbVal2(config.Load(tmp, cfgPath))(t)
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&customDetectHarness{kind: "custom-ready", installed: true, binPath: "/usr/local/bin/custom-acp"})
	reg.Register(&modelCatalogHarness{kind: "opencode", models: []string{"anthropic/claude-sonnet-4-5"}})
	reg.Register(&modelCatalogHarness{kind: "claude", models: []string{"sonnet", "opus"}})
	reg.Register(&modelCatalogHarness{kind: "agy", models: []string{"gemini-4-neon-medium"}})

	h := New(cfg, store, nil, reg)
	defer h.Close()

	if got := h.DefaultHarness(); got != "claude" {
		t.Fatalf("DefaultHarness() = %q, want built-in claude (must not auto-pick custom-ready)", got)
	}

	// 1. Omitting harness/model when global DefaultHarness is unset picks built-in default and marks inherited.
	stUnset := tbVal(h.CreateBot(CreateBotRequest{ID: "child-unset", Name: "Child Unset"}))(t, "CreateBot child-unset failed: %v")
	if stUnset.Harness != "claude" || !stUnset.ModelInherited {
		t.Fatalf("child-unset got harness=%q model=%q modelInherited=%v, want claude/modelInherited=true", stUnset.Harness, stUnset.Model, stUnset.ModelInherited)
	}
	bUnset, ok := h.GetBot("child-unset")
	if !ok || !bUnset.HarnessInherited || !bUnset.ModelInherited {
		t.Fatalf("child-unset config got %+v (ok=%v), want HarnessInherited=true ModelInherited=true", bUnset, ok)
	}

	// 2. Explicit global DefaultHarness + DefaultModel are inherited, persisted as empty, and track later changes.
	tbMustf(t, h.SetDefaultHarness("agy"), "SetDefaultHarness(agy): %v")
	tbMustf(t, h.SetDefaultModels("gemini-4-neon-medium", nil), "SetDefaultModels: %v")
	stDef := tbVal(h.CreateBot(CreateBotRequest{ID: "child-def", Name: "Child Def"}))(t, "CreateBot child-def failed: %v")
	if stDef.Harness != "agy" || stDef.Model != "gemini-4-neon-medium" || !stDef.ModelInherited {
		t.Fatalf("child-def got harness=%q model=%q modelInherited=%v, want agy/gemini-4-neon-medium/true", stDef.Harness, stDef.Model, stDef.ModelInherited)
	}

	// 3. Explicit harness/model overrides (including explicit custom harness) are preserved.
	stExp := tbVal(h.CreateBot(CreateBotRequest{ID: "child-custom", Name: "Child Custom", Harness: "custom-ready", Model: "custom-model"}))(t, "CreateBot child-custom failed: %v")
	if stExp.Harness != "custom-ready" || stExp.Model != "custom-model" || stExp.ModelInherited {
		t.Fatalf("child-custom got harness=%q model=%q modelInherited=%v, want custom-ready/custom-model/false", stExp.Harness, stExp.Model, stExp.ModelInherited)
	}

	tbMust(t, h.FlushConfigPersist())
	reloaded, _ := tbVal2(config.Load(tmp, cfgPath))(t)
	byID := map[string]config.BotConfig{}
	for _, b := range reloaded.Bots {
		byID[b.ID] = b
	}
	if !byID["child-def"].HarnessInherited || !byID["child-def"].ModelInherited {
		t.Fatalf("reloaded child-def lost inherited flags: %+v", byID["child-def"])
	}
	if byID["child-custom"].Harness != "custom-ready" || byID["child-custom"].HarnessInherited || byID["child-custom"].Model != "custom-model" || byID["child-custom"].ModelInherited {
		t.Fatalf("reloaded child-custom unexpected: %+v", byID["child-custom"])
	}

	// Changing global default harness updates inherited bots only, leaving explicit custom bot pinned.
	tbMustf(t, h.SetDefaultHarness("opencode"), "SetDefaultHarness(opencode): %v")
	if b, _ := h.GetBot("child-def"); b.Harness != "opencode" {
		t.Fatalf("child-def did not follow SetDefaultHarness(opencode), got %q", b.Harness)
	}
	if b, _ := h.GetBot("child-custom"); b.Harness != "custom-ready" || b.Model != "custom-model" {
		t.Fatalf("child-custom should stay pinned to explicit custom harness/model, got %+v", b)
	}
}
