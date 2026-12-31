package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func initRippleTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	tbMust(t, os.MkdirAll(dir, 0o755))
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@local", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@local")
		out, err := cmd.CombinedOutput()
		tbFailIf(t, err != nil, "git %v: %v\n%s", args, err, string(out))
	}
	run("init", "-b", "main")
	tbMust(t, os.WriteFile(filepath.Join(dir, "base.txt"), []byte("line1\nline2\n"), 0o644))
	run("add", "base.txt")
	run("commit", "--no-verify", "-m", "chore: init")
}
func waitCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}
func TestRippleBoardWakeupWaitingAndClose(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var coordWoken bool
	th := &taskTestHarness{
		kind: "ripplefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			mu.Lock()
			if alias == "" {
				coordWoken = true
				calls = append(calls, "coordinator:"+firstLineSummary(opts.Prompt, 40))
			} else {
				calls = append(calls, alias+":"+opts.SessionID)
			}
			mu.Unlock()
			if alias == "parser" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_parser_1", Text: "@verifier parser implementation ready", Usage: harness.Usage{CostUSD: 0.01}}, nil
			}
			if alias == "verifier" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_verifier_1", Text: "@coordinator verified parser cleanly", Usage: harness.Usage{CostUSD: 0.02}}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_coord", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Parser Upgrade", Goal: "Implement parser and verify"})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	tbFailIf(t, r.Status != state.RippleStatusActive, "expected active ripple, got %s", r.Status)
	msgs, _ := h.Messages("ops", 10)
	foundStage := false
	for _, m := range msgs {
		zzSet(m.Stage != nil && m.Stage.Kind == "ripple" && m.Stage.RippleID == r.ID, &foundStage, true)
	}
	tbFailIf(t, !foundStage, "expected ripple Stage jump card in bot timeline")
	vMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "verifier", Role: state.TaskRoleVerifier, Brief: "Stand by to verify parser work."})
	tbFailIf(t, err != nil || len(vMembers) != 1, "AddRippleMembers verifier: %v len=%d", err, len(vMembers))
	waitCondition(t, 3*time.Second, "verifier completed", func() bool {
		tk, err := h.GetTask(vMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	pMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "parser", Role: state.TaskRoleWorker, Brief: "Build parser and notify @verifier."})
	tbFailIf(t, err != nil || len(pMembers) != 1, "AddRippleMembers parser: %v len=%d", err, len(pMembers))
	waitCondition(t, 4*time.Second, "verifier woken and coordinator notified", func() bool {
		mu.Lock()
		defer mu.Unlock()
		vTurns := 0
		for _, c := range calls {
			if strings.HasPrefix(c, "verifier:") {
				vTurns++
			}
		}
		return vTurns >= 2 && coordWoken
	})
	mu.Lock()
	reused := false
	for _, c := range calls {
		zzSet(c == "verifier:rt_verifier_1", &reused, true)
	}
	mu.Unlock()
	tbFailIf(t, !reused, "expected verifier to reuse runtimeSessionId rt_verifier_1, calls=%v", calls)
	mentions, hasVerifierMention := tbVal(h.ListBotMentions(ctx, "ops", "ver", 10))(t, "ListBotMentions: %v"), false
	for _, mc := range mentions {
		zzSet(mc.Kind == "member" && mc.Value == "verifier", &hasVerifierMention, true)
	}
	tbFailIf(t, !hasVerifierMention, "expected active ripple member @verifier in mentions, got %+v", mentions)
	closedStatus := state.RippleStatusCompleted
	closed := tbVal(h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{Status: &closedStatus, Summary: "All verified and done."}))(t, "UpdateRipple close: %v")
	tbFailIf(t, closed.Status != state.RippleStatusCompleted || closed.RetiredCount != 2, "unexpected closed ripple state: %+v", closed)
}
func TestRippleQuotaPauseAndCrossHarnessModelSwitch(t *testing.T) {
	var primaryAttempts atomic.Int32
	var secondHarnessUsed bool
	var secondPrompt string
	var mu sync.Mutex
	h1 := &taskTestHarness{
		kind: "primary",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "builder" {
				primaryAttempts.Add(1)
				return nil, errors.New("HTTP 429 resource_exhausted: quota limit reached")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "ok"}, nil
		},
	}
	h2 := &taskTestHarness{
		kind: "backup",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			secondHarnessUsed, secondPrompt = true, opts.Prompt
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_backup_1", Text: "@coordinator resumed on backup harness"}, nil
		},
	}
	h, _ := newTaskTestHub(t, h1, nil)
	h.registry.Register(h2)
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Failover", Goal: "Test quota pause"})
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "builder", Brief: "Build module A"})
	tbMust(t, err)
	waitCondition(t, 3*time.Second, "builder paused_quota", func() bool {
		tk, err := h.GetTask(members[0].ID)
		return err == nil && tk.Status == state.TaskStatusPausedQuota
	})
	if got := primaryAttempts.Load(); got != maxTransientTurnRetries+1 {
		t.Fatalf("expected %d attempts on primary quota error before paused_quota, got %d", maxTransientTurnRetries+1, got)
	}
	switched := tbVal(h.SwitchRippleMemberModel(ctx, r.ID, "builder", RippleModelSwitchRequest{Harness: "backup", Model: "backup-pro", Reason: "quota failover"}))(t, "SwitchRippleMemberModel: %v")
	tbFailIf(t, switched.Harness != "backup" || switched.Model != "backup-pro", "unexpected switched member: %+v", switched)
	waitCondition(t, 3*time.Second, "backup harness resumed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return secondHarnessUsed
	})
	mu.Lock()
	gotPrompt := secondPrompt
	mu.Unlock()
	tbFailIf(t, !strings.Contains(gotPrompt, "Continued on harness backup"), "expected cross-harness handoff brief in prompt, got: %s", gotPrompt)
}
func TestRippleWorktreeDirtyInheritLandConflictAndRetireGuard(t *testing.T) {
	t.Parallel()
	var repoDir string
	th := &taskTestHarness{
		kind: "wtfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]; alias == "editor" {
				dirtyBytes, err := os.ReadFile(filepath.Join(opts.Bot.Workspace, "dirty.txt"))
				if err != nil || string(dirtyBytes) != "uncommitted-before-spawn\n" {
					return nil, errors.New("dirty file not inherited into worktree")
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "feature.txt"), []byte("hello from worker\n"), 0o644); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "wt_s1", Text: "wrote feature.txt"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "wt_main", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { repoDir = cfg.Bots[0].Workspace })
	initRippleTestGitRepo(t, repoDir)
	tbMust(t, os.WriteFile(filepath.Join(repoDir, "dirty.txt"), []byte("uncommitted-before-spawn\n"), 0o644))
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "WT Test", Goal: "Test dirty worktree + land", LandToMain: true})
	tbMust(t, err)
	includeDirty := true
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "editor", Role: state.TaskRoleWorker, Isolation: state.TaskIsolationWorktree, IncludeDirty: &includeDirty, Brief: "Create feature.txt"})
	tbFailIf(t, err != nil, "AddRippleMembers: %v", err)
	waitCondition(t, 4*time.Second, "editor completed", func() bool {
		tk, err := h.GetTask(members[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	diff, err := h.GetTaskDiff(ctx, members[0].ID)
	tbFailIf(t, err != nil, "GetTaskDiff: %v", err)
	if len(diff.Files) != 1 || diff.Files[0].Path != "feature.txt" {
		t.Fatalf("expected only feature.txt in worker incremental diff, got %+v", diff.Files)
	}
	tbFailIf(t, tbDrop1(h.RetireRippleMember(ctx, r.ID, "editor", false)) == nil, "expected retire guard to block unlanded worktree edits")
	landRes, err := h.LandRippleMember(ctx, r.ID, "editor", true)
	tbFailIf(t, err != nil, "LandRippleMember: %v", err)
	tbFailIf(t, !landRes.Landed || !landRes.RemovedWorktree || len(landRes.AppliedFiles) != 1 || landRes.AppliedFiles[0] != "feature.txt", "unexpected land result: %+v", landRes)
	gotFeature, err := os.ReadFile(filepath.Join(repoDir, "feature.txt"))
	tbFailIf(t, err != nil || string(gotFeature) != "hello from worker\n", "expected feature.txt landed into main repo, got %q err=%v", string(gotFeature), err)
	retired, err := h.RetireRippleMember(ctx, r.ID, "editor", false)
	tbFailIf(t, err != nil || retired.Status != state.TaskStatusCompleted, "expected clean retire after land, got %+v err=%v", retired, err)
}
func TestRippleWatchdogAndSlashCommand(t *testing.T) {
	var coordPrompts []string
	var mu sync.Mutex
	th := &taskTestHarness{
		kind: "cmdfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordPrompts = append(coordPrompts, opts.Prompt)
			}
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_cmd", Text: "ack"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()
	tbMustf(t, tbDrop1(h.HandleInput(ctx, "ops", "/ripple Refactor auth and billing in parallel", SendOptions{})), "HandleInput /ripple: %v")
	ripples, err := h.ListRipples("ops", state.RippleListFilter{Status: state.RippleStatusActive})
	tbFailIf(t, err != nil || len(ripples) != 1, "expected 1 active ripple from /ripple, got %d err=%v", len(ripples), err)
	mu.Lock()
	tbFailIf(t, len(coordPrompts) == 0 || !strings.Contains(coordPrompts[0], "Ripple Coordinator Mode Active"), "expected coordinator directive in prompt, got %v", coordPrompts)
	mu.Unlock()
	members, err := h.AddRippleMembers(ctx, ripples[0].ID, RippleAddMembersRequest{Alias: "fix", Brief: "Fix package tests", Tasks: []string{"pkg/auth", "pkg/billing"}})
	tbFailIf(t, err != nil || len(members) != 2 || members[0].Alias != "fix-1" || members[1].Alias != "fix-2", "unexpected sharded group: %+v err=%v", members, err)
	waitCondition(t, 3*time.Second, "group completed and coordinator idle", func() bool {
		t1, _ := h.GetTask(members[0].ID)
		t2, _ := h.GetTask(members[1].ID)
		h.lanesMu.RLock()
		lane := h.lanes["ops"]
		h.lanesMu.RUnlock()
		coordIdle := lane == nil || (!lane.busy.Load() && lane.queued.Load() == 0)
		return t1 != nil && t2 != nil && t1.Status == state.TaskStatusCompleted && t2.Status == state.TaskStatusCompleted && coordIdle
	})
	countWatchdog := func() int {
		posts, _ := h.ListRipplePosts(ripples[0].ID, state.RipplePostFilter{})
		n := 0
		for _, p := range posts {
			if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "Watchdog notice") {
				n++
			}
		}
		return n
	}
	future := time.Now().UTC().Add(5 * time.Minute)
	h.checkStalledRipplesAt(future)
	tbGotEq(t, countWatchdog(), 0, "expected 0 watchdog notices when all members are cleanly completed, got %d")
	if cur, ok, err := h.store.GetBotTask(members[0].ID); err == nil && ok {
		cur.Status = state.TaskStatusPausedQuota
		tbMustf(t, h.store.UpdateBotTask(cur), "mark paused_quota: %v")
	}
	h.checkStalledRipplesAt(future.Add(5 * time.Minute))
	tbGotEq(t, countWatchdog(), 1, "expected exactly 1 watchdog notice when a member is paused_quota, got %d")
	h.checkStalledRipplesAt(future.Add(10 * time.Minute))
	tbGotEq(t, countWatchdog(), 1, "expected watchdog runaway guard to prevent duplicate notice, got %d")
}
func TestRippleProjectScopedWorkdirTargetBranchSetupCmdAndCleanup(t *testing.T) {
	t.Parallel()
	extRepo := filepath.Join(t.TempDir(), "ext-project")
	initRippleTestGitRepo(t, extRepo)
	tbMust(t, os.WriteFile(filepath.Join(extRepo, ".gitignore"), []byte(".setup_ran\n"), 0o644))
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "--no-verify", "-m", "chore: gitignore"}} {
		cmd := exec.Command("git", append([]string{"-C", extRepo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@local", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@local")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	var mu sync.Mutex
	var builderConfigWS, builderExecWS, verifierPrompt, botWS string
	th := &taskTestHarness{
		kind: "projfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			switch alias {
			case "builder":
				mu.Lock()
				builderConfigWS, builderExecWS = opts.ConfigWorkspace, opts.Bot.Workspace
				mu.Unlock()
				if _, err := os.Stat(filepath.Join(opts.Bot.Workspace, ".setup_ran")); err != nil {
					return nil, errors.New("setupCmd did not run in worker worktree: " + err.Error())
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "module.go"), []byte("package ext\n"), 0o644); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_builder", Text: "implemented module.go"}, nil
			case "qa":
				mu.Lock()
				verifierPrompt = opts.Prompt
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_qa", Text: "verified"}, nil
			case "leftover":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "scratch.txt"), []byte("leftover\n"), 0o644); err != nil {
					return nil, err
				}
				return nil, errors.New("simulated failure")
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_coord", Text: "ok"}, nil
			}
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { botWS = cfg.Bots[0].Workspace })
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "External Project", Goal: "Build module on integration branch", Workdir: extRepo, TargetBranch: "feat/ripple-int", SetupCmd: "echo ready > .setup_ran"})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	tbFailIf(t, r.RepoRoot == "" || r.TargetBranch != "feat/ripple-int" || r.TargetWorktreePath == "", "unexpected project-scoped ripple fields: %+v", r)
	tbMustf(t, tbDrop1(os.Stat(r.TargetWorktreePath)), "expected target worktree directory on disk: %v")
	bMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "builder", Role: state.TaskRoleWorker, Brief: "Write module.go"})
	tbFailIf(t, err != nil || len(bMembers) != 1, "AddRippleMembers builder: %v len=%d", err, len(bMembers))
	tbFailIf(t, bMembers[0].Isolation != state.TaskIsolationWorktree, "expected worker to default to worktree in git repo, got %q", bMembers[0].Isolation)
	waitCondition(t, 4*time.Second, "builder completed", func() bool {
		tk, err := h.GetTask(bMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	mu.Lock()
	gotConfigWS, gotExecWS := builderConfigWS, builderExecWS
	mu.Unlock()
	tbFailIf(t, gotConfigWS != botWS, "ConfigWorkspace = %q, want original bot workspace %q", gotConfigWS, botWS)
	tbFailIf(t, gotExecWS == "" || gotExecWS == botWS || gotExecWS == extRepo, "expected isolated worktree exec workspace, got %q", gotExecWS)
	vMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "qa", Role: state.TaskRoleVerifier, Brief: "Verify builder changes"})
	tbFailIf(t, err != nil || len(vMembers) != 1, "AddRippleMembers qa: %v", err)
	tbFailIf(t, vMembers[0].Isolation != state.TaskIsolationCurrent, "expected verifier to default to current isolation, got %q", vMembers[0].Isolation)
	waitCondition(t, 4*time.Second, "qa completed", func() bool {
		tk, err := h.GetTask(vMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	mu.Lock()
	gotVPrompt := verifierPrompt
	mu.Unlock()
	tbFailIf(t, !strings.Contains(gotVPrompt, "pebble ripple diff") || !strings.Contains(gotVPrompt, "worktreePath") || !strings.Contains(gotVPrompt, "feat/ripple-int"), "expected verifier prompt to guide diff & worktree verification, got:\n%s", gotVPrompt)
	diff, err := h.GetRippleMemberDiff(ctx, r.ID, "builder")
	tbFailIf(t, err != nil || len(diff.Files) != 1 || diff.Files[0].Path != "module.go", "unexpected GetRippleMemberDiff: %+v err=%v", diff, err)
	landRes, err := h.LandRippleMember(ctx, r.ID, "builder", true)
	tbFailIf(t, err != nil, "LandRippleMember: %v", err)
	tbFailIf(t, !landRes.Landed || !landRes.RemovedWorktree || landRes.TargetBranch != "feat/ripple-int" || landRes.CommitSHA == "", "unexpected target-branch land result: %+v", landRes)
	if _, err := os.Stat(filepath.Join(extRepo, "module.go")); !os.IsNotExist(err) {
		t.Fatalf("expected main extRepo working tree to stay untouched, stat err=%v", err)
	}
	builderAfter, err := h.GetTask(bMembers[0].ID)
	tbFailIf(t, err != nil || builderAfter.Status != state.TaskStatusCompleted || builderAfter.FinishedAt == "", "expected builder transitioned to completed with FinishedAt after land+removeWorktree, got %+v err=%v", builderAfter, err)
	posts, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	foundTargetPost := false
	for _, p := range posts {
		zzSet(p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "feat/ripple-int") && strings.Contains(p.Body, landRes.CommitSHA[:7]), &foundTargetPost, true)
	}
	tbFailIf(t, !foundTargetPost, "expected system board post with targetBranch and commit SHA, posts=%+v", posts)
	cMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "cleanw", Role: state.TaskRoleWorker, Brief: "Inspect without editing"})
	tbFailIf(t, err != nil || len(cMembers) != 1, "AddRippleMembers cleanw: %v", err)
	waitCondition(t, 4*time.Second, "cleanw completed", func() bool {
		tk, err := h.GetTask(cMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	cleanWTPath := cMembers[0].WorktreePath
	tbFailIf(t, cleanWTPath == "", "expected cleanw to have worktree path")
	fMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "leftover", Role: state.TaskRoleWorker, Brief: "Fail with leftover worktree"})
	tbFailIf(t, err != nil || len(fMembers) != 1, "AddRippleMembers leftover: %v", err)
	waitCondition(t, 4*time.Second, "leftover failed", func() bool {
		tk, err := h.GetTask(fMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusFailed
	})
	failedBefore, _ := h.GetTask(fMembers[0].ID)
	tbFailIf(t, failedBefore.WorktreePath == "", "expected failed member to still have leftover worktree before cleanup")
	leftoverWTPath, targetWTPath, completedStatus := failedBefore.WorktreePath, r.TargetWorktreePath, state.RippleStatusCompleted
	closed, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{Status: &completedStatus, Summary: "Done on feat/ripple-int"})
	tbFailIf(t, err != nil, "UpdateRipple close: %v", err)
	tbFailIf(t, closed.TargetWorktreePath != "" || closed.TargetBranch != "feat/ripple-int", "expected TargetWorktreePath cleared and TargetBranch preserved on close, got %+v", closed)
	if _, err := os.Stat(targetWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected temporary target worktree directory removed on close, stat err=%v", err)
	}
	tbMustf(t, tbDrop1(h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{CleanupWorktrees: true})), "idempotent post-close UpdateRipple(cleanupWorktrees=true): %v")
	if _, err := os.Stat(cleanWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected clean member worktree cleaned up, stat err=%v", err)
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(leftoverWTPath, "scratch.txt"))), "dirty leftover worktree must be preserved without ForceCleanupWorktrees: %v")
	qaAfter, _ := h.GetTask(vMembers[0].ID)
	tbFailIf(t, qaAfter.BaseRef != "" || qaAfter.CheckpointRef != "", "expected current-isolation qa hidden refs cleared on cleanup, got %+v", qaAfter)
	postsAfterClean, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	sawPreservedNotice := false
	for _, p := range postsAfterClean {
		if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "@leftover") && strings.Contains(p.Body, "--force") {
			sawPreservedNotice = true
			break
		}
	}
	tbFailIf(t, !sawPreservedNotice, "expected system notice about preserved dirty @leftover worktree, posts=%+v", postsAfterClean)
	tbMustf(t, tbDrop1(h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{CleanupWorktrees: true, ForceCleanupWorktrees: true})), "post-close UpdateRipple(ForceCleanupWorktrees=true): %v")
	if _, err := os.Stat(leftoverWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected dirty leftover member worktree cleaned up with ForceCleanupWorktrees=true, stat err=%v", err)
	}
	failedAfter, _ := h.GetTask(fMembers[0].ID)
	tbFailIf(t, failedAfter.WorktreePath != "" || failedAfter.WorktreeBranch != "", "expected failed member worktree metadata cleared, got %+v", failedAfter)
	out, err := exec.Command("git", "-C", extRepo, "show", "feat/ripple-int:module.go").CombinedOutput()
	tbFailIf(t, err != nil || strings.TrimSpace(string(out)) != "package ext", "expected feat/ripple-int branch preserved with module.go, out=%q err=%v", string(out), err)
}
func TestRippleAddMembersPreValidationAndNonGitFallback(t *testing.T) {
	nonGitDir := t.TempDir()
	th := &taskTestHarness{
		kind: "valfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()
	tbFailNowIf(t, tbDrop1(h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Bad Target", Workdir: nonGitDir, TargetBranch: "feat/no-git"})) == nil, "expected CreateRipple with targetBranch in non-git dir to fail")
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "NonGit", Goal: "Check pre-validation", Workdir: nonGitDir})
	tbFailIf(t, err != nil, "CreateRipple non-git: %v", err)
	postsBefore, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	tbFailNowIf(t, tbDrop1(h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "badwt", Role: state.TaskRoleWorker, Isolation: state.TaskIsolationWorktree, Brief: "Should never appear on board"})) == nil, "expected explicit isolation=worktree in non-git dir to fail")
	postsAfter, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	tbFailIf(t, len(postsAfter) != len(postsBefore), "failed AddRippleMembers leaked %d board posts", len(postsAfter)-len(postsBefore))
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "plain", Role: state.TaskRoleWorker, Brief: "Work in non-git dir"})
	tbFailIf(t, err != nil || len(members) != 1 || members[0].Isolation != state.TaskIsolationCurrent, "expected non-git worker fallback to current, got %+v err=%v", members, err)
}
func TestRippleRetireStopsActiveWorkerAndFailsClosed(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	var repoDir string
	th := &taskTestHarness{
		kind: "retirefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "busy" {
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "unlanded.txt"), []byte("wip\n"), 0o644); err != nil {
					return nil, err
				}
				select {
				case <-started:
				default:
					close(started)
				}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_ok", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { repoDir = cfg.Bots[0].Workspace })
	initRippleTestGitRepo(t, repoDir)
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Retire Guard", Goal: "Test active retire"})
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "busy", Role: state.TaskRoleWorker, Isolation: state.TaskIsolationWorktree, Brief: "Write unlanded.txt and stay active"})
	tbMust(t, err)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for busy worker to start")
	}
	_, err = h.RetireRippleMember(ctx, r.ID, "busy", false)
	var unlanded *UnlandedWorktreeChangesError
	tbFailIf(t, !errors.Is(err, ErrUnlandedWorktreeChanges) || !errors.As(err, &unlanded), "expected UnlandedWorktreeChangesError, got %v", err)
	tbFailIf(t, unlanded.Alias != "busy" || len(unlanded.Files) != 1 || unlanded.Files[0] != "unlanded.txt", "unexpected UnlandedWorktreeChangesError payload: %+v", unlanded)
	tk, _ := h.GetTask(members[0].ID)
	tbMust(t, os.RemoveAll(tk.WorktreePath))
	tbFailNowIf(t, tbDrop1(h.RetireRippleMember(ctx, r.ID, "busy", false)) == nil, "expected RetireRippleMember(force=false) to fail closed when worktree diff inspection fails")
	retired, err := h.RetireRippleMember(ctx, r.ID, "busy", true)
	tbFailIf(t, err != nil || (retired.Status != state.TaskStatusCompleted && retired.Status != state.TaskStatusCancelled && retired.Status != state.TaskStatusFailed), "expected force retire to succeed, got %+v err=%v", retired, err)
}
func TestRippleSwitchHarnessClearsStaleModelAndRemoteUpdateTask(t *testing.T) {
	h1 := &taskTestHarness{
		kind: "primary",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "done"}, nil
		},
	}
	h2 := &taskTestHarness{
		kind: "secondary",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s2", Text: "done"}, nil
		},
	}
	h, store := newTaskTestHub(t, h1, func(cfg *config.HubConfig) {
		cfg.DefaultModels = map[string]string{"secondary": "sec-default"}
	})
	h.registry.Register(h2)
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Model Switch", Goal: "Clear stale model"})
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "coder", Model: "primary-only-model", Brief: "Do work"})
	tbMust(t, err)
	waitCondition(t, 3*time.Second, "coder completed", func() bool {
		tk, err := h.GetTask(members[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	noResume := false
	switched := tbVal(h.SwitchRippleMemberModel(ctx, r.ID, "coder", RippleModelSwitchRequest{Harness: "secondary", Model: "", Resume: &noResume}))(t, "SwitchRippleMemberModel: %v")
	tbFailIf(t, switched.Harness != "secondary" || switched.Model != "sec-default", "expected harness=secondary model=sec-default, got harness=%q model=%q", switched.Harness, switched.Model)
	remoteTask := state.BotTask{ID: "tsk_remote_upd", BotID: "ops", Kind: state.TaskKindWorker, Status: state.TaskStatusWaiting, DeviceID: "remote-node-1", Harness: "claude", Model: "sonnet"}
	tbMust(t, tbDrop1(store.CreateBotTask(remoteTask)))
	h.tasksMu.Lock()
	h.taskStateLocked(remoteTask.ID).remoteBridge = &remoteTaskBridge{taskID: remoteTask.ID}
	h.tasksMu.Unlock()
	remoteOnlyHarness, remoteNewModel := "remote-only-harness", "remote-v2"
	updated := tbVal(h.UpdateTask(ctx, remoteTask.ID, TaskUpdate{Harness: &remoteOnlyHarness, Model: &remoteNewModel}))(t, "UpdateTask on remote task failed (should skip local registry check): %v")
	tbFailIf(t, updated.Harness != remoteOnlyHarness || updated.Model != remoteNewModel, "unexpected updated remote task: %+v", updated)
	h.tasksMu.Lock()
	st := h.getTaskStateLocked(remoteTask.ID)
	stillCached := st != nil && st.remoteBridge != nil
	h.tasksMu.Unlock()
	tbFailNowIf(t, stillCached, "expected cached remoteTaskBridge to be evicted on harness/model update")
}
func TestRippleLastReadSeqPostConsumptionAndRapidMentionCoalescing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var verifierPrompts []string
	var failNext, blockTurn bool
	var turnEntered, releaseTurn chan struct{}
	primary := &taskTestHarness{
		kind: "rcursorprimary",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "verifier" {
				mu.Lock()
				verifierPrompts = append(verifierPrompts, opts.Prompt)
				shouldFail, shouldBlock := failNext, blockTurn
				blockTurn = false
				entered, release := turnEntered, releaseTurn
				mu.Unlock()
				if shouldFail {
					return nil, errors.New("HTTP 429 quota limit reached")
				}
				if shouldBlock {
					close(entered)
					<-release
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "v_primary_1", Text: ""}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_1", Text: "ok"}, nil
		},
	}
	backup := &taskTestHarness{
		kind: "rcursorbackup",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "verifier" {
				mu.Lock()
				verifierPrompts = append(verifierPrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "v_backup_1", Text: ""}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_2", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, primary, nil)
	h.registry.Register(backup)
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Cursor Durability", Goal: "No swallowed mentions"})
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "verifier", Role: state.TaskRoleVerifier, Brief: "Verify work"})
	tbMust(t, err)
	verifierID := members[0].ID
	waitCondition(t, 4*time.Second, "verifier initial completed", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted
	})
	initialTk, _ := h.GetTask(verifierID)
	initialCursor := initialTk.LastReadSeq
	mu.Lock()
	failNext = true
	mu.Unlock()
	p1, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Body: "@verifier please inspect patch one"})
	tbMust(t, err)
	waitCondition(t, 4*time.Second, "verifier paused_quota", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusPausedQuota
	})
	mu.Lock()
	failNext = false
	mu.Unlock()
	if pausedTk, _ := h.GetTask(verifierID); pausedTk.LastReadSeq != initialCursor {
		t.Fatalf("LastReadSeq must NOT advance on failed/paused wakeup: got %d, want %d (post seq=%d)", pausedTk.LastReadSeq, initialCursor, p1.Seq)
	}
	pendAfterFail, _ := store.ListPendingDeliveries(state.DeliveryTargetTask, verifierID, 20)
	tbFailIf(t, len(pendAfterFail) != 1 || pendAfterFail[0].BoardSeq != p1.Seq, "expected unconsumed ripple delivery preserved in pending, got %+v", pendAfterFail)
	p2, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Body: "@verifier also inspect patch two"})
	tbMust(t, err)
	tbMustf(t, tbDrop1(h.SwitchRippleMemberModel(ctx, r.ID, "verifier", RippleModelSwitchRequest{Harness: "rcursorbackup", Model: "backup-1"})), "SwitchRippleMemberModel: %v")
	waitCondition(t, 4*time.Second, "verifier completed after backup consumption", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.LastReadSeq == p2.Seq
	})
	if pendNow, _ := store.ListPendingDeliveries(state.DeliveryTargetTask, verifierID, 10); len(pendNow) != 0 {
		t.Fatalf("expected 0 pending deliveries after consumption, got %+v", pendNow)
	}
	mu.Lock()
	recoveredPrompt := verifierPrompts[len(verifierPrompts)-1]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(recoveredPrompt, "please inspect patch one") || !strings.Contains(recoveredPrompt, "also inspect patch two"), "expected coalesced unread digest containing both posts, got:\n%s", recoveredPrompt)
	resumeFalse := false
	tbMustf(t, tbDrop1(h.SwitchRippleMemberModel(ctx, r.ID, "verifier", RippleModelSwitchRequest{Harness: "rcursorprimary", Model: "primary-1", Resume: &resumeFalse})), "SwitchRippleMemberModel back to primary: %v")
	turnEntered, releaseTurn = make(chan struct{}), make(chan struct{})
	mu.Lock()
	blockTurn = true
	promptsBeforeStorm := len(verifierPrompts)
	mu.Unlock()
	pBlock, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Body: "@verifier start blocking turn"})
	tbMust(t, err)
	<-turnEntered
	pStorm1, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Body: "@verifier storm item one"})
	tbMust(t, err)
	_, err = h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Body: "intermediate context note", SuppressWake: true})
	tbMust(t, err)
	pStorm2, pStorm3 := tbVal(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Body: "@verifier storm item two"}))(t), tbVal(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Body: "@verifier storm item three"}))(t)
	_ = pBlock
	_ = pStorm1
	_ = pStorm2
	midTk, _ := h.GetTask(verifierID)
	tbFailIf(t, midTk.LastReadSeq >= pStorm3.Seq, "LastReadSeq prematurely advanced to %d before consumption of %d", midTk.LastReadSeq, pStorm3.Seq)
	close(releaseTurn)
	waitCondition(t, 4*time.Second, "verifier consumed coalesced storm", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.LastReadSeq == pStorm3.Seq
	})
	mu.Lock()
	stormPrompts := append([]string(nil), verifierPrompts[promptsBeforeStorm:]...)
	mu.Unlock()
	tbFailIf(t, len(stormPrompts) != 2, "expected 2 turns (1 blocked + 1 coalesced storm), got %d", len(stormPrompts))
	coalesced := stormPrompts[1]
	for _, want := range []string{"storm item one", "intermediate context note", "storm item two", "storm item three"} {
		tbFailIf(t, !strings.Contains(coalesced, want), "expected coalesced digest to include %q, got:\n%s", want, coalesced)
		if strings.Count(coalesced, want) != 1 {
			t.Fatalf("expected %q exactly once (deduplicated), got %d in:\n%s", want, strings.Count(coalesced, want), coalesced)
		}
	}
	beforeCoord, _ := h.GetRipple(r.ID)
	bogusRipple := *beforeCoord
	bogusRipple.BotID = "missing-bot"
	h.wakeRippleCoordinator(bogusRipple, *pStorm3)
	afterFailedCoord, _ := h.GetRipple(r.ID)
	tbFailIf(t, afterFailedCoord.CoordinatorReadSeq != beforeCoord.CoordinatorReadSeq, "CoordinatorReadSeq advanced despite failed SendAsync: before=%d after=%d", beforeCoord.CoordinatorReadSeq, afterFailedCoord.CoordinatorReadSeq)
}
func TestRippleCrossHarnessRoundTripResumesOriginalSessionWithDelta(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	type rec struct {
		harness, sessionID, prompt string
	}
	var mu sync.Mutex
	var calls []rec
	hA := &taskTestHarness{
		kind: "rha",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "coder" {
				mu.Lock()
				calls = append(calls, rec{harness: "rha", sessionID: opts.SessionID, prompt: opts.Prompt})
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_rha_1", Text: "rha-done"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_rha", Text: "ok"}, nil
		},
	}
	hB := &taskTestHarness{
		kind: "rhb",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "coder" {
				mu.Lock()
				calls = append(calls, rec{harness: "rhb", sessionID: opts.SessionID, prompt: opts.Prompt})
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_rhb_1", Text: "rhb-fixed-tests"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_rhb", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, hA, nil)
	h.registry.Register(hB)
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "RoundTrip", Goal: "A->B->A"})
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "coder", Harness: "rha", Model: "a-pro", Brief: "Initial implementation on A"})
	tbMust(t, err)
	coderID := members[0].ID
	waitCondition(t, 4*time.Second, "coder completed after turn 1 on A", func() bool {
		tk, gerr := h.GetTask(coderID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.RuntimeSessionID == "rt_rha_1"
	})
	resumeFalse := false
	tbMust(t, tbDrop1(h.SwitchRippleMemberModel(ctx, r.ID, "coder", RippleModelSwitchRequest{Harness: "rhb", Model: "b-pro", Resume: &resumeFalse})))
	tbMust(t, tbDrop1(h.SendToTask(ctx, coderID, "fix failing unit tests on B")))
	waitCondition(t, 4*time.Second, "coder completed after turn 2 on B", func() bool {
		tk, gerr := h.GetTask(coderID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.RuntimeSessionID == "rt_rhb_1"
	})
	switchedBack, err := h.SwitchRippleMemberModel(ctx, r.ID, "coder", RippleModelSwitchRequest{Harness: "rha", Model: "a-pro", Resume: &resumeFalse})
	tbFailIf(t, err != nil || switchedBack.RuntimeSessionID != "rt_rha_1", "expected rt_rha_1 restored on switch back to A, got %+v err=%v", switchedBack, err)
	tbMust(t, tbDrop1(h.SendToTask(ctx, coderID, "wrap up on A")))
	waitCondition(t, 4*time.Second, "coder waiting after turn 3 back on A", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(calls) >= 3
	})
	mu.Lock()
	c2, c3 := calls[1], calls[2]
	mu.Unlock()
	tbFailIf(t, c2.harness != "rhb" || c2.sessionID != "" || !strings.Contains(c2.prompt, "Continued on harness rhb"), "unexpected Turn 2 on B: %+v", c2)
	tbFailIf(t, c3.harness != "rha" || c3.sessionID != "rt_rha_1", "expected Turn 3 back on A to resume rt_rha_1, got %+v", c3)
	if !strings.Contains(c3.prompt, "Delta turns since your last turn") || !strings.Contains(c3.prompt, "rhb-fixed-tests") {
		t.Fatalf("expected Turn 3 delta handoff with B's reply, got:\n%s", c3.prompt)
	}
}
func TestRipplePromptsUseCLIToolsNotNonCoreMCP(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "promptfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()
	r := tbVal(h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Prompt Check", Goal: "Verify toolset alignment"}))(t)
	p := tbVal(store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: "ops", AuthorKind: state.RippleAuthorWorker, AuthorID: "tsk_1", AuthorAlias: "worker", Mentions: []string{"coordinator"}, Kind: state.RipplePostKindUpdate, Body: "@coordinator status update"}))(t)
	prompts := map[string]string{"initial": formatRippleMemberInitialPrompt(*r, "worker", state.TaskRoleWorker, "Do work", ""), "digest": h.buildRippleUnreadDigest(*r, 0, p.Seq), "emptyDigest": h.buildRippleUnreadDigest(*r, p.Seq, p.Seq), "coordinator": buildCoordinatorDirectivePrompt(*r, "Ship feature")}
	for name, text := range prompts {
		tbFailIf(t, strings.Contains(text, "`ripple_post`") || strings.Contains(text, "`ripple_read`"), "prompt %s must not reference non-core MCP tool ripple_post/ripple_read:\n%s", name, text)
		tbFailIf(t, !strings.Contains(text, "pebble ripple post"), "prompt %s should instruct accurate CLI `pebble ripple post`, got:\n%s", name, text)
	}
	for _, want := range []string{"Never stop at a memory memo or verbal Wave plan", "1 normal feature/fix = 1 worker", "never split a single routine feature by backend/Web/Apple/Android + batch merge", "`dependsOn`", "--remove-worktree", "--cleanup-worktrees", "--land-to-main"} {
		tbFailIf(t, !strings.Contains(prompts["coordinator"], want), "coordinator directive prompt missing %q:\n%s", want, prompts["coordinator"])
	}
}
func TestRippleCloseSafeCleanupAndCoordinatorReminder(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"base.txt": []byte("v1\n")})
	var mu sync.Mutex
	var coordPrompts []string
	th := &taskTestHarness{
		kind: "safeclose",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] {
			case "landedw":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "landed.txt"), []byte("ok\n"), 0o644)
			case "dirtyw":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "unlanded.txt"), []byte("keep\n"), 0o644)
			case "tempw":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "tmp.txt"), []byte("scratch\n"), 0o644)
			case "":
				mu.Lock()
				coordPrompts = append(coordPrompts, opts.Prompt)
				mu.Unlock()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Safe Close", Goal: "Verify clean vs dirty cleanup on close", Workdir: repo, LandToMain: true})
	tbMust(t, err)
	mLanded, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "landedw", Role: state.TaskRoleWorker, Brief: "edit landed.txt"})
	tbMust(t, err)
	mDirty, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "dirtyw", Role: state.TaskRoleWorker, Brief: "edit unlanded.txt"})
	tbMust(t, err)
	mTemp, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "tempw", Role: state.TaskRoleWorker, Isolation: state.TaskIsolationTempDir, Brief: "write temp"})
	tbMust(t, err)
	mCur, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "qa", Role: state.TaskRoleVerifier, Brief: "verify"})
	tbMust(t, err)
	for _, id := range []string{mLanded[0].ID, mDirty[0].ID, mTemp[0].ID, mCur[0].ID} {
		waitCondition(t, 4*time.Second, "member completed: "+id, func() bool {
			tk, gerr := h.GetTask(id)
			return gerr == nil && tk.Status == state.TaskStatusCompleted
		})
	}
	tbMust(t, tbDrop1(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: mCur[0].ID, AuthorAlias: "qa", Body: "@coordinator ready to land"})))
	waitCondition(t, 4*time.Second, "coordinator woken with reminder", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(coordPrompts) > 0
	})
	mu.Lock()
	gotCoordPrompt := coordPrompts[len(coordPrompts)-1]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(gotCoordPrompt, "--remove-worktree") || !strings.Contains(gotCoordPrompt, "--cleanup-worktrees") || !strings.Contains(gotCoordPrompt, "--land-to-main") || !strings.Contains(gotCoordPrompt, "plain language"), "expected Coordinator Reminder to include --remove-worktree, --cleanup-worktrees, --land-to-main, and plain language guidance, got:\n%s", gotCoordPrompt)
	if res, err := h.LandRippleMember(ctx, r.ID, "landedw", false); err != nil || !res.Landed || res.RemovedWorktree {
		t.Fatalf("LandRippleMember(removeWorktree=false): res=%+v err=%v", res, err)
	}
	completed := state.RippleStatusCompleted
	tbMustf(t, tbDrop1(h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{Status: &completed, Summary: "Wrapped up", CleanupWorktrees: true})), "UpdateRipple close with safe cleanup: %v")
	if _, err := os.Stat(mLanded[0].WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected clean landed member worktree removed on close, stat err=%v", err)
	}
	if _, err := os.Stat(mTemp[0].WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected temp_dir member removed on close, stat err=%v", err)
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(mDirty[0].WorktreePath, "unlanded.txt"))), "expected dirty member worktree preserved on safe close: %v")
	qaAfter, _ := h.GetTask(mCur[0].ID)
	tbFailIf(t, qaAfter.BaseRef != "" || qaAfter.CheckpointRef != "", "expected current verifier hidden refs cleared on close, got %+v", qaAfter)
	if got, _ := os.ReadFile(filepath.Join(repo, "landed.txt")); string(got) != "ok\n" {
		t.Fatalf("expected landed.txt in main repo intact, got %q", string(got))
	}
}
func TestRippleAutoPostDoesNotDuplicateBeyond200Posts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var hRef *Hub
	var rippleIDRef string
	var explicitPost atomic.Bool
	explicitPost.Store(true)
	th := &taskTestHarness{
		kind: "r200fake",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "worker" {
				if explicitPost.Load() {
					if _, err := hRef.PostRippleBoard(tctx, rippleIDRef, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: opts.ExtraEnv["PEBBLE_TASK_ID"], AuthorAlias: "worker", Kind: state.RipplePostKindUpdate, Body: "@coordinator explicit update beyond 200 posts", SuppressWake: true}); err != nil {
						return nil, err
					}
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_r200", Text: "final turn summary text"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_r200", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	hRef = h
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Long Board Ripple", Goal: "Verify >200 board posts do not trigger auto-post duplicates"})
	tbMust(t, err)
	rippleIDRef = r.ID
	for i := 0; i < 215; i++ {
		if _, err := store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: "ops", AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Kind: state.RipplePostKindSystem, Body: fmt.Sprintf("historical post #%d", i+1)}); err != nil {
			t.Fatalf("seed post %d: %v", i, err)
		}
	}
	beforeCount, err := store.CountRipplePosts(r.ID)
	tbFailIf(t, err != nil || beforeCount <= 200, "expected >200 seeded posts, got %d err=%v", beforeCount, err)
	members := tbVal(h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "worker", Brief: "Post update explicitly"}))(t)
	workerID := members[0].ID
	waitCondition(t, 4*time.Second, "worker completed after explicit post", func() bool {
		tk, gErr := h.GetTask(workerID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted
	})
	postsAfterExplicit, workerPosts := tbVal(store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: int64(beforeCount), Limit: 50}))(t), 0
	for _, p := range postsAfterExplicit {
		if p.AuthorID == workerID {
			workerPosts++
			tbFailIf(t, strings.Contains(p.Body, "final turn summary text"), "unexpected auto-posted duplicate when worker already posted beyond 200 posts: %+v", postsAfterExplicit)
		}
	}
	tbFailIf(t, workerPosts != 1, "expected exactly 1 explicit worker post beyond #200, got %d: %+v", workerPosts, postsAfterExplicit)
	explicitPost.Store(false)
	beforeSecond, _ := store.LatestRipplePost(r.ID)
	tbMust(t, tbDrop1(h.SendToTask(ctx, workerID, "now reply without posting explicitly")))
	waitCondition(t, 4*time.Second, "worker auto-posted when silent on board", func() bool {
		tail, _ := store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: beforeSecond.Seq, Limit: 20})
		for _, p := range tail {
			if p.AuthorID == workerID && strings.Contains(p.Body, "final turn summary text") {
				return true
			}
		}
		return false
	})
}
func TestRippleCoordinatorWakeCoalescesConcurrentBurst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var coordPrompts []string
	var blockNextCoord bool
	var coordEntered, releaseCoord chan struct{}
	th := &taskTestHarness{
		kind: "rcoalesce",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				mu.Lock()
				shouldBlock := blockNextCoord
				blockNextCoord = false
				entered, release := coordEntered, releaseCoord
				if !shouldBlock {
					coordPrompts = append(coordPrompts, opts.Prompt)
				}
				mu.Unlock()
				if shouldBlock {
					close(entered)
					<-release
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_coalesce", Text: "ok"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "worker_coalesce", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	h.setRippleCoordWakeWindow(500 * time.Millisecond)
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Burst Coalescing", Goal: "Verify concurrent @coordinator posts coalesce into one coordinator turn"})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	startBarrier := make(chan struct{})
	var wg sync.WaitGroup
	var seqMu sync.Mutex
	var maxBurstSeq int64
	errs := make(chan error, 4)
	for i := 1; i <= 4; i++ {
		wg.Add(1)
		idx := i
		go func() {
			defer wg.Done()
			<-startBarrier
			p, pErr := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: fmt.Sprintf("tsk_w%d", idx), AuthorAlias: fmt.Sprintf("worker-%d", idx), Kind: state.RipplePostKindUpdate, Body: fmt.Sprintf("@coordinator worker-%d finished slice #%d cleanly", idx, idx)})
			if pErr != nil {
				errs <- pErr
				return
			}
			seqMu.Lock()
			zzSet(p.Seq > maxBurstSeq, &maxBurstSeq, p.Seq)
			seqMu.Unlock()
		}()
	}
	close(startBarrier)
	wg.Wait()
	close(errs)
	for pErr := range errs {
		t.Fatalf("concurrent PostRippleBoard failed: %v", pErr)
	}
	waitCondition(t, 4*time.Second, "consolidated coordinator turn ran", func() bool {
		cur, gErr := h.GetRipple(r.ID)
		mu.Lock()
		n := len(coordPrompts)
		mu.Unlock()
		return gErr == nil && cur.CoordinatorReadSeq == maxBurstSeq && n >= 1
	})
	time.Sleep(250 * time.Millisecond)
	mu.Lock()
	burstPrompts := append([]string(nil), coordPrompts...)
	mu.Unlock()
	tbFailIf(t, len(burstPrompts) != 1, "expected exactly 1 consolidated coordinator turn for 4 concurrent posts, got %d", len(burstPrompts))
	for i := 1; i <= 4; i++ {
		want := fmt.Sprintf("worker-%d finished slice #%d cleanly", i, i)
		if !strings.Contains(burstPrompts[0], want) {
			t.Fatalf("consolidated coordinator digest missing %q:\n%s", want, burstPrompts[0])
		}
		if strings.Count(burstPrompts[0], want) != 1 {
			t.Fatalf("expected %q once in consolidated digest, got %d:\n%s", want, strings.Count(burstPrompts[0], want), burstPrompts[0])
		}
	}
	h.setRippleCoordWakeWindow(45 * time.Millisecond)
	coordEntered, releaseCoord = make(chan struct{}), make(chan struct{})
	mu.Lock()
	blockNextCoord = true
	promptsBeforeBusy := len(coordPrompts)
	mu.Unlock()
	busyDone := make(chan error, 1)
	go func() {
		_, sErr := h.Send(ctx, "ops", "user blocking turn", SendOptions{Source: "web"})
		busyDone <- sErr
	}()
	<-coordEntered
	tbMust(t, tbDrop1(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: "tsk_w1", AuthorAlias: "worker-1", Kind: state.RipplePostKindUpdate, Body: "@coordinator busy-wave update A"})))
	time.Sleep(70 * time.Millisecond)
	tbMust(t, tbDrop1(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: "tsk_w2", AuthorAlias: "worker-2", Kind: state.RipplePostKindUpdate, Body: "@coordinator busy-wave update B"})))
	time.Sleep(70 * time.Millisecond)
	h.notifyRippleWorkerFailed(state.BotTask{RippleID: r.ID, Alias: "worker-3"}, "simulated worker crash")
	lastBusyPost, err := h.store.LatestRipplePost(r.ID)
	tbFailIf(t, err != nil || lastBusyPost == nil, "LatestRipplePost: %v", err)
	close(releaseCoord)
	tbMustf(t, <-busyDone, "blocking Send failed: %v")
	waitCondition(t, 4*time.Second, "single follow-up coordinator turn after busy lane cleared", func() bool {
		cur, gErr := h.GetRipple(r.ID)
		mu.Lock()
		n := len(coordPrompts)
		mu.Unlock()
		return gErr == nil && cur.CoordinatorReadSeq == lastBusyPost.Seq && n > promptsBeforeBusy
	})
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	busyFollowUps := append([]string(nil), coordPrompts[promptsBeforeBusy:]...)
	mu.Unlock()
	tbFailIf(t, len(busyFollowUps) != 1, "expected 1 consolidated follow-up turn after busy lane, got %d", len(busyFollowUps))
	for _, want := range []string{"busy-wave update A", "busy-wave update B", "Member @worker-3 failed: simulated worker crash"} {
		if !strings.Contains(busyFollowUps[0], want) {
			t.Fatalf("expected busy-lane follow-up digest to include %q, got:\n%s", want, busyFollowUps[0])
		}
	}
	extraPost := tbVal(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: "tsk_w4", AuthorAlias: "worker-4", Kind: state.RipplePostKindUpdate, Body: "@coordinator unread post for failed-send test", SuppressWake: true}))(t)
	beforeFail, _ := h.GetRipple(r.ID)
	badRipple := *beforeFail
	badRipple.BotID = "nonexistent-bot"
	h.wakeRippleCoordinator(badRipple, *extraPost)
	time.Sleep(120 * time.Millisecond)
	afterFail, _ := h.GetRipple(r.ID)
	tbFailIf(t, afterFail.CoordinatorReadSeq != beforeFail.CoordinatorReadSeq, "CoordinatorReadSeq advanced on failed coalesced SendAsync: before=%d after=%d", beforeFail.CoordinatorReadSeq, afterFail.CoordinatorReadSeq)
}
func TestRippleCoordinatorWakeCancelledCleanlyOnHubClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var coordCalls atomic.Int32
	th := &taskTestHarness{
		kind: "rclosewake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordCalls.Add(1)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_close", Text: "ok"}, nil
		},
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: th.Kind()}}}
	h := New(cfg, store, msgStore, reg)
	h.setRippleCoordWakeWindow(5 * time.Second)
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Shutdown Cancel", Goal: "Verify pending wake timer stops promptly on Hub.Close"})
	if err != nil {
		h.Close()
		t.Fatal(err)
	}
	if _, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: "tsk_shutdown", AuthorAlias: "w1", Kind: state.RipplePostKindUpdate, Body: "@coordinator pending wake before shutdown"}); err != nil {
		h.Close()
		t.Fatal(err)
	}
	if regState := h.rippleCoordWakeReg(false); regState == nil {
		h.Close()
		t.Fatal("expected pending coordinator wake registry entry before Close")
	}
	closeStart := time.Now()
	h.Close()
	tbDurLe(t, time.Since(closeStart), 2*time.Second, "Hub.Close waited too long (%v); pending wake timer was not cancelled promptly")
	tbGotEq(t, coordCalls.Load(), 0, "expected 0 coordinator turns dispatched after Close cancelled pending wake, got %d")
	tbFailIf(t, (h.rippleCoordWakeReg(false)) != nil, "expected coordinator wake registry entry removed on Hub.Close")
}
func TestRippleCoordinatorSummaryChangedFilesAndOverlapAlert(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"shared.go": []byte("package app\n"), "auth.go": []byte("package app\n")})
	var mu sync.Mutex
	var coordPrompts []string
	th := &taskTestHarness{
		kind: "overlapfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] {
			case "auth":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "shared.go"), []byte("package app\n// auth\n"), 0o644)
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "auth.go"), []byte("package app\n// rbac\n"), 0o644)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_auth", Text: "Refactored RBAC and shared helper."}, nil
			case "billing":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "shared.go"), []byte("package app\n// billing\n"), 0o644)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_bill", Text: "Updated billing helper."}, nil
			case "review-auth":
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_rev", Text: "Review passed: no privilege escalation found."}, nil
			case "":
				mu.Lock()
				coordPrompts = append(coordPrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_coord", Text: "ack"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_other", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Auth & Billing", Goal: "Refactor auth and billing concurrently", Workdir: repo})
	tbMust(t, err)
	mAuth, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "auth", Role: state.TaskRoleWorker, Brief: "Refactor auth"})
	tbMust(t, err)
	mBill := tbVal(h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "billing", Role: state.TaskRoleWorker, Brief: "Update billing"}))(t)
	for _, id := range []string{mAuth[0].ID, mBill[0].ID} {
		waitCondition(t, 5*time.Second, "worker completed: "+id, func() bool {
			tk, gErr := h.GetTask(id)
			return gErr == nil && tk.Status == state.TaskStatusCompleted
		})
	}
	waitCondition(t, 5*time.Second, "coordinator woken with overlap summary", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range coordPrompts {
			if strings.Contains(p, "Overlapping modified files across members") && strings.Contains(p, "shared.go") && strings.Contains(p, "auth.go") {
				return true
			}
		}
		return false
	})
	mRev := tbVal(h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "review-auth", Role: state.TaskRoleReviewer, Brief: "Review @auth diff"}))(t)
	waitCondition(t, 5*time.Second, "on-demand reviewer completed", func() bool {
		tk, gErr := h.GetTask(mRev[0].ID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted
	})
	waitCondition(t, 5*time.Second, "coordinator received reviewer summary", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range coordPrompts {
			if strings.Contains(p, "Review passed: no privilege escalation found.") {
				return true
			}
		}
		return false
	})
}

func TestRippleOneStepBatchStartDependsOnDAGAndFailurePropagation(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var execOrder []string
	promptsByAlias := make(map[string]string)
	gateA := make(chan struct{})
	gateB := make(chan struct{})
	aStarted := make(chan struct{})
	bStarted := make(chan struct{})

	th := &taskTestHarness{
		kind: "dagripple",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			if alias == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_coord", Text: "ack"}, nil
			}
			mu.Lock()
			promptsByAlias[alias] = opts.Prompt
			mu.Unlock()
			switch alias {
			case "a":
				select {
				case <-aStarted:
				default:
					close(aStarted)
				}
				select {
				case <-gateA:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			case "b":
				select {
				case <-bStarted:
				default:
					close(bStarted)
				}
				select {
				case <-gateB:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			case "failer":
				return nil, errors.New("upstream compile failed")
			case "quota-dep":
				return nil, errors.New("429 rate_limit_exceeded usage limit reached")
			}
			mu.Lock()
			execOrder = append(execOrder, alias)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + alias, Text: "result-from-" + alias}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	// 1. Pre-validation rejects self-dep, missing alias, and cycles BEFORE creating any Ripple.
	badCases := []struct {
		name    string
		members []RippleAddMembersRequest
		wantErr string
	}{
		{
			name:    "self_dep",
			members: []RippleAddMembersRequest{{Alias: "solo", Brief: "work", DependsOn: []string{"solo"}}},
			wantErr: "cannot depend on itself",
		},
		{
			name:    "missing_alias",
			members: []RippleAddMembersRequest{{Alias: "child", Brief: "work", DependsOn: []string{"ghost"}}},
			wantErr: "unknown member alias",
		},
		{
			name: "cycle_2",
			members: []RippleAddMembersRequest{
				{Alias: "x", Brief: "x", DependsOn: []string{"y"}},
				{Alias: "y", Brief: "y", DependsOn: []string{"x"}},
			},
			wantErr: "circular dependency",
		},
		{
			name: "cycle_3",
			members: []RippleAddMembersRequest{
				{Alias: "n1", Brief: "1", DependsOn: []string{"n3"}},
				{Alias: "n2", Brief: "2", DependsOn: []string{"n1"}},
				{Alias: "n3", Brief: "3", DependsOn: []string{"n2"}},
			},
			wantErr: "circular dependency",
		},
	}
	for _, tc := range badCases {
		_, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: tc.name, Goal: tc.name, Members: tc.members})
		tbFailIf(t, err == nil || !strings.Contains(err.Error(), tc.wantErr), "case %s: err=%v, want containing %q", tc.name, err, tc.wantErr)
	}
	existingRipples, err := h.ListRipples("ops", state.RippleListFilter{})
	tbMust(t, err)
	tbFailIf(t, len(existingRipples) != 0, "expected 0 half-baked ripples after pre-validation failures, got %d", len(existingRipples))

	// 2. One-step CreateRipple with fan-in + serial chain declared OUT OF ORDER:
	//    d -> c -> (a, b)
	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "FanIn Chain",
		Goal:  "Auto relay a+b -> c -> d",
		Members: []RippleAddMembersRequest{
			{Alias: "d", Role: state.TaskRoleVerifier, Brief: "final verify", DependsOn: []string{"c"}},
			{Alias: "c", Role: state.TaskRoleWorker, Brief: "integrate a and b", DependsOn: []string{"a", "b"}},
			{Alias: "a", Role: state.TaskRoleWorker, Brief: "build a"},
			{Alias: "b", Role: state.TaskRoleWorker, Brief: "build b"},
		},
	})
	tbMust(t, err)
	tbFailIf(t, len(r.Members) != 4, "expected 4 members, got %d", len(r.Members))
	tbFailIf(t, r.WaitingDepsCount != 2, "expected waitingDepsCount=2 (c and d), got %d", r.WaitingDepsCount)

	// Wait for both a and b to start running while c and d stay queued waiting_deps.
	select {
	case <-aStarted:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for @a to start")
	}
	select {
	case <-bStarted:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for @b to start")
	}
	snap, err := h.GetRipple(r.ID)
	tbMust(t, err)
	tbFailIf(t, snap.ActiveCount != 2 || snap.WaitingDepsCount != 2, "expected activeCount=2 and waitingDepsCount=2 (excluding queued waiting_deps from activeCount), got active=%d waitingDeps=%d", snap.ActiveCount, snap.WaitingDepsCount)
	byAlias := make(map[string]state.BotTask, len(snap.Members))
	for _, m := range snap.Members {
		byAlias[m.Alias] = m
	}
	tbFailIf(t, byAlias["c"].Status != state.TaskStatusQueued || byAlias["c"].CurrentAction != "waiting_deps" || len(byAlias["c"].DependsOn) != 2 || len(byAlias["c"].WaitingOnDeps) != 2, "unexpected @c waiting state: %+v", byAlias["c"])
	tbFailIf(t, byAlias["d"].Status != state.TaskStatusQueued || byAlias["d"].CurrentAction != "waiting_deps" || len(byAlias["d"].DependsOnAliases) != 1 || byAlias["d"].DependsOnAliases[0] != "c", "unexpected @d waiting state: %+v", byAlias["d"])

	// Release @a only: @c must STILL remain queued waiting on @b.
	close(gateA)
	waitCondition(t, 4*time.Second, "@a completed", func() bool {
		tk, gErr := h.GetTask(byAlias["a"].ID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted
	})
	snapAfterA, err := h.GetRipple(r.ID)
	tbMust(t, err)
	for _, m := range snapAfterA.Members {
		if m.Alias == "c" {
			tbFailIf(t, m.Status != state.TaskStatusQueued || len(m.WaitingOnDeps) != 1 || m.WaitingOnDeps[0] != "b", "expected @c still waiting only on @b, got %+v", m)
		}
	}

	// Release @b: @c runs next with upstream handoff context, then @d runs last!
	close(gateB)
	waitCondition(t, 5*time.Second, "@d completed", func() bool {
		tk, gErr := h.GetTask(byAlias["d"].ID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted
	})
	mu.Lock()
	orderCopy := append([]string(nil), execOrder...)
	promptC := promptsByAlias["c"]
	promptD := promptsByAlias["d"]
	mu.Unlock()
	tbFailIf(t, len(orderCopy) != 4 || orderCopy[2] != "c" || orderCopy[3] != "d", "expected [a/b, a/b, c, d], got %v", orderCopy)
	tbFailIf(t, !strings.Contains(promptC, "Upstream Dependencies Completed") || !strings.Contains(promptC, "result-from-a") || !strings.Contains(promptC, "result-from-b"), "expected @c prompt to receive upstream handoff from @a and @b, got:\n%s", promptC)
	tbFailIf(t, !strings.Contains(promptD, "result-from-c"), "expected @d prompt to receive upstream handoff from @c, got:\n%s", promptD)

	// 3. AddRippleMembers with dependsOn pointing to existing completed @d runs immediately,
	//    and AddRippleMembers rejects unknown/self deps cleanly.
	_, badAddErr := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "bad-add", Brief: "nope", DependsOn: []string{"nonexistent"}})
	tbFailIf(t, badAddErr == nil || !strings.Contains(badAddErr.Error(), "unknown member alias"), "expected unknown dep error, got %v", badAddErr)
	eMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "e", Brief: "follow-up after d", DependsOn: []string{"d"}})
	tbMust(t, err)
	waitCondition(t, 4*time.Second, "@e completed after completed @d", func() bool {
		tk, gErr := h.GetTask(eMembers[0].ID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted
	})

	// 4. Upstream failure propagates cleanly to downstream & notifies @coordinator on board.
	rFail, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "Upstream Failure",
		Goal:  "Verify downstream fails and notifies coordinator",
		Members: []RippleAddMembersRequest{
			{Alias: "failer", Brief: "will fail"},
			{Alias: "downstream", Brief: "depends on failer", DependsOn: []string{"failer"}},
		},
	})
	tbMust(t, err)
	var downID string
	for _, m := range rFail.Members {
		if m.Alias == "downstream" {
			downID = m.ID
		}
	}
	waitCondition(t, 4*time.Second, "downstream failed after upstream failer", func() bool {
		tk, gErr := h.GetTask(downID)
		return gErr == nil && tk.Status == state.TaskStatusFailed && strings.Contains(tk.Error, "@failer")
	})
	waitCondition(t, 4*time.Second, "coordinator notified on board about downstream failure", func() bool {
		posts, _ := h.ListRipplePosts(rFail.ID, state.RipplePostFilter{})
		for _, p := range posts {
			if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "@downstream failed") && strings.Contains(p.Body, "@failer") {
				return true
			}
		}
		return false
	})

	// 5. Retiring an upstream member paused on quota cancels it and unblocks downstream with failure (no deadlock).
	rRetire, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "Upstream Retire",
		Goal:  "Retiring paused_quota upstream unblocks downstream",
		Members: []RippleAddMembersRequest{
			{Alias: "quota-dep", Brief: "hits quota"},
			{Alias: "after-quota", Brief: "waits on quota-dep", DependsOn: []string{"quota-dep"}},
		},
	})
	tbMust(t, err)
	var quotaID, afterQuotaID string
	for _, m := range rRetire.Members {
		if m.Alias == "quota-dep" {
			quotaID = m.ID
		}
		if m.Alias == "after-quota" {
			afterQuotaID = m.ID
		}
	}
	waitCondition(t, 4*time.Second, "quota-dep paused_quota", func() bool {
		tk, gErr := h.GetTask(quotaID)
		return gErr == nil && tk.Status == state.TaskStatusPausedQuota
	})
	retiredQ, err := h.RetireRippleMember(ctx, rRetire.ID, "quota-dep", true)
	tbMust(t, err)
	tbFailIf(t, retiredQ.Status != state.TaskStatusCancelled, "expected retired paused_quota member to become cancelled, got %s", retiredQ.Status)
	waitCondition(t, 4*time.Second, "after-quota failed cleanly on upstream retire", func() bool {
		tk, gErr := h.GetTask(afterQuotaID)
		return gErr == nil && tk.Status == state.TaskStatusFailed && strings.Contains(tk.Error, "@quota-dep")
	})
}

func TestRippleCrossRepoEndToEndCommitLandAndCleanClose(t *testing.T) {
	t.Parallel()
	rootTmp := t.TempDir()
	repoA := filepath.Join(rootTmp, "repo-alpha")
	repoB := filepath.Join(rootTmp, "repo-beta")
	initRippleTestGitRepo(t, repoA)
	initRippleTestGitRepo(t, repoB)

	runGitIn := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@local",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@local",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git -C %s %v failed: %v\n%s", dir, args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	var mu sync.Mutex
	var coordPrompts []string
	workerPrompts := make(map[string]string)

	th := &taskTestHarness{
		kind: "crossrepo",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			if alias == "" {
				mu.Lock()
				coordPrompts = append(coordPrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_coord", Text: "ack"}, nil
			}
			mu.Lock()
			workerPrompts[alias] = opts.Prompt
			mu.Unlock()
			switch alias {
			case "alpha-api":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "api.go"), []byte("package alpha\nconst Version = 2\n"), 0o644); err != nil {
					return nil, err
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "SHARED.md"), []byte("alpha shared\n"), 0o644); err != nil {
					return nil, err
				}
				runGitIn(opts.Bot.Workspace, "add", "api.go", "SHARED.md")
				runGitIn(opts.Bot.Workspace, "commit", "--no-verify", "-m", "feat(alpha): add api.go")
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_a1", Text: "committed api.go in repo-alpha"}, nil
			case "alpha-extra":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "extra.go"), []byte("package alpha\nconst Extra = true\n"), 0o644); err != nil {
					return nil, err
				}
				runGitIn(opts.Bot.Workspace, "add", "extra.go")
				runGitIn(opts.Bot.Workspace, "commit", "--no-verify", "-m", "feat(alpha): add extra.go")
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_a2", Text: "committed extra.go in repo-alpha"}, nil
			case "beta-cli":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "cli.go"), []byte("package beta\nconst Flag = \"v2\"\n"), 0o644); err != nil {
					return nil, err
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "SHARED.md"), []byte("beta shared\n"), 0o644); err != nil {
					return nil, err
				}
				runGitIn(opts.Bot.Workspace, "add", "cli.go", "SHARED.md")
				runGitIn(opts.Bot.Workspace, "commit", "--no-verify", "-m", "feat(beta): add cli.go")
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_b1", Text: "committed cli.go in repo-beta"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_other", Text: "ok"}, nil
			}
		},
	}

	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	// Create one-step cross-repo Ripple:
	// - Ripple defaults to repoA with targetBranch="feat/alpha-sync"
	// - alpha-api inherits repoA + feat/alpha-sync
	// - alpha-extra explicitly targets repoA + feat/alpha-sync
	// - beta-cli overrides workdir=repoB + targetBranch="feat/beta-sync" (and dependsOn alpha-api!)
	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:        "ops",
		Title:        "Cross-Repo Sync",
		Goal:         "Coordinate changes across repo-alpha and repo-beta",
		Workdir:      repoA,
		TargetBranch: "feat/alpha-sync",
		Members: []RippleAddMembersRequest{
			{Alias: "alpha-api", Role: state.TaskRoleWorker, Brief: "Update alpha API"},
			{Alias: "alpha-extra", Role: state.TaskRoleWorker, Workdir: repoA, Brief: "Add extra helper in alpha"},
			{Alias: "beta-cli", Role: state.TaskRoleWorker, Workdir: repoB, TargetBranch: "feat/beta-sync", DependsOn: []string{"alpha-api"}, Brief: "Update beta CLI after alpha API"},
		},
	})
	tbFailIf(t, err != nil, "CreateRipple cross-repo: %v", err)
	tbFailIf(t, len(r.Members) != 3, "expected 3 members, got %d", len(r.Members))

	byAlias := make(map[string]state.BotTask, len(r.Members))
	for _, m := range r.Members {
		byAlias[m.Alias] = m
	}
	tbFailIf(t, byAlias["beta-cli"].TargetBranch != "feat/beta-sync", "expected beta-cli targetBranch=feat/beta-sync, got %q", byAlias["beta-cli"].TargetBranch)
	tbFailIf(t, evalCleanPath(byAlias["beta-cli"].Workdir) != evalCleanPath(repoB), "expected beta-cli workdir=%s, got %s", repoB, byAlias["beta-cli"].Workdir)

	for _, alias := range []string{"alpha-api", "alpha-extra", "beta-cli"} {
		id := byAlias[alias].ID
		waitCondition(t, 5*time.Second, alias+" completed", func() bool {
			tk, gErr := h.GetTask(id)
			return gErr == nil && tk.Status == state.TaskStatusCompleted
		})
	}

	// Verify beta-cli prompt received its own repoB workdir & feat/beta-sync header (not repoA / feat/alpha-sync),
	// while also receiving @alpha-api's upstream completion summary.
	mu.Lock()
	betaPrompt := workerPrompts["beta-cli"]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(betaPrompt, "Target integration branch: feat/beta-sync") || strings.Contains(betaPrompt, "Target integration branch: feat/alpha-sync"), "beta-cli prompt header had wrong targetBranch:\n%s", betaPrompt)
	tbFailIf(t, !strings.Contains(betaPrompt, "Project workdir: "+evalCleanPath(repoB)), "beta-cli prompt missing repoB workdir:\n%s", betaPrompt)
	tbFailIf(t, !strings.Contains(betaPrompt, "[Upstream Dependencies Completed]") || !strings.Contains(betaPrompt, "@alpha-api"), "beta-cli prompt missing upstream @alpha-api handoff:\n%s", betaPrompt)

	// Verify coordinator summary does NOT report false file overlap for SHARED.md across repoA and repoB.
	summary := h.buildRippleCoordinatorMemberSummary(*r)
	tbFailIf(t, strings.Contains(summary, "Overlapping modified files"), "expected no false cross-repo overlap alert for SHARED.md across repoA/repoB, got:\n%s", summary)

	// Verify GetRippleMemberDiff works independently for each repo.
	diffA, err := h.GetRippleMemberDiff(ctx, r.ID, "alpha-api")
	tbFailIf(t, err != nil || len(diffA.Files) != 2, "unexpected diffA: %+v err=%v", diffA, err)
	diffB, err := h.GetRippleMemberDiff(ctx, r.ID, "beta-cli")
	tbFailIf(t, err != nil || len(diffB.Files) != 2, "unexpected diffB: %+v err=%v", diffB, err)

	// Land alpha-api (removeWorktree=true), alpha-extra (removeWorktree=false to also test post-land close cleanup!), and beta-cli (removeWorktree=true).
	landA1, err := h.LandRippleMember(ctx, r.ID, "alpha-api", true)
	tbFailIf(t, err != nil || !landA1.Landed || !landA1.RemovedWorktree || landA1.TargetBranch != "feat/alpha-sync", "land alpha-api failed: res=%+v err=%v", landA1, err)

	landA2, err := h.LandRippleMember(ctx, r.ID, "alpha-extra", false)
	tbFailIf(t, err != nil || !landA2.Landed || landA2.RemovedWorktree || landA2.TargetBranch != "feat/alpha-sync", "land alpha-extra failed: res=%+v err=%v", landA2, err)

	landB, err := h.LandRippleMember(ctx, r.ID, "beta-cli", true)
	tbFailIf(t, err != nil || !landB.Landed || !landB.RemovedWorktree || landB.TargetBranch != "feat/beta-sync" || landB.CommitSHA == "", "land beta-cli failed: res=%+v err=%v", landB, err)

	// Close Ripple with --cleanup-worktrees (without force): must remove all clean/landed worktrees and report ZERO dirty warnings.
	completedStatus := state.RippleStatusCompleted
	closed, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{Status: &completedStatus, Summary: "Cross-repo sync landed", CleanupWorktrees: true})
	tbFailIf(t, err != nil || closed.Status != state.RippleStatusCompleted, "close cross-repo ripple: %v %+v", err, closed)

	// 1. Verify each repo's target branch has ONLY its own landed files.
	gotAlphaAPI := runGitIn(repoA, "show", "feat/alpha-sync:api.go")
	tbFailIf(t, !strings.Contains(gotAlphaAPI, "Version = 2"), "repoA feat/alpha-sync missing api.go: %q", gotAlphaAPI)
	gotAlphaExtra := runGitIn(repoA, "show", "feat/alpha-sync:extra.go")
	tbFailIf(t, !strings.Contains(gotAlphaExtra, "Extra = true"), "repoA feat/alpha-sync missing extra.go: %q", gotAlphaExtra)
	if out, err := exec.Command("git", "-C", repoA, "show", "feat/alpha-sync:cli.go").CombinedOutput(); err == nil {
		t.Fatalf("repoA unexpectedly contains repoB file cli.go: %s", string(out))
	}

	gotBetaCLI := runGitIn(repoB, "show", "feat/beta-sync:cli.go")
	tbFailIf(t, !strings.Contains(gotBetaCLI, `Flag = "v2"`), "repoB feat/beta-sync missing cli.go: %q", gotBetaCLI)
	if out, err := exec.Command("git", "-C", repoB, "show", "feat/beta-sync:api.go").CombinedOutput(); err == nil {
		t.Fatalf("repoB unexpectedly contains repoA file api.go: %s", string(out))
	}

	// 2. Verify main checkouts in both repos stayed clean & untouched.
	tbFailIf(t, runGitIn(repoA, "status", "--porcelain") != "", "repoA main checkout became dirty")
	tbFailIf(t, runGitIn(repoB, "status", "--porcelain") != "", "repoB main checkout became dirty")

	// 3. Verify ZERO leftover worktrees in both repos.
	wtA := parseGitWorktreeListPorcelain(runGitIn(repoA, "worktree", "list", "--porcelain"))
	wtB := parseGitWorktreeListPorcelain(runGitIn(repoB, "worktree", "list", "--porcelain"))
	tbFailIf(t, len(wtA) != 1, "repoA has leftover worktrees: %+v", wtA)
	tbFailIf(t, len(wtB) != 1, "repoB has leftover worktrees: %+v", wtB)

	// 4. Verify ZERO dirty-worktree preservation warnings on the Ripple board.
	posts, err := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	tbMust(t, err)
	for _, p := range posts {
		if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "Preserved") && strings.Contains(p.Body, "dirty member worktree") {
			t.Fatalf("unexpected dirty worktree preservation warning on clean cross-repo close: %s", p.Body)
		}
	}
}
