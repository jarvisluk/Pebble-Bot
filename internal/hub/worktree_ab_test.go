package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPlanALocalStandaloneAutoWorktreeAndPreservedBranchDelivery(t *testing.T) {
	t.Parallel()
	extRepo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("# table\n")})
	tbMust(t, os.WriteFile(filepath.Join(extRepo, "local-wip.txt"), []byte("user draft\n"), 0o644))
	var mu sync.Mutex
	var seenDir string
	th := &taskTestHarness{
		kind: "planafake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenDir = opts.Bot.Workspace
			mu.Unlock()
			if _, err := os.Stat(filepath.Join(opts.Bot.Workspace, "local-wip.txt")); !os.IsNotExist(err) {
				return nil, errors.New("dirty local-wip.txt leaked into clean HEAD worktree")
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "feature.go"), []byte("package table\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "implemented"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Add table sorting", Prompt: "Add table sorting support", Workdir: extRepo, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask auto-worktree failed: %v", err)
	tbFailIf(t, tk.Isolation != state.TaskIsolationWorktree || tk.WorktreePath == "", "expected auto worktree isolation, got %+v", tk)
	tbLazyF(t, !strings.HasPrefix(tk.WorktreeBranch, "pebble/add-table-sorting-"), "expected readable branch name, got %q", func() []any { return []any{tk.WorktreeBranch} })
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk.ID)))
	mu.Lock()
	execDir := seenDir
	mu.Unlock()
	tbFailIf(t, evalCleanPath(execDir) == evalCleanPath(extRepo), "worker ran in project root %q instead of isolated worktree", extRepo)
	landRes, err := h.LandTask(ctx, tk.ID, true)
	tbFailIf(t, err != nil, "default LandTask failed: %v", err)
	tbFailIf(t, !landRes.Landed || !landRes.PreservedBranch || !landRes.RemovedWorktree || landRes.TargetBranch != tk.WorktreeBranch || landRes.CommitSHA == "", "unexpected default standalone land result: %+v", landRes)
	if _, err := os.Stat(tk.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected temp worktree dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(extRepo, "feature.go")); !os.IsNotExist(err) {
		t.Fatalf("expected project root untouched, stat err=%v", err)
	}
	if got, err := runGit(ctx, extRepo, nil, "show", tk.WorktreeBranch+":feature.go"); err != nil || got != "package table" {
		t.Fatalf("expected committed feature.go on preserved branch %q, got %q err=%v", tk.WorktreeBranch, got, err)
	}
	tbMustf(t, tbDrop1(h.PruneWorktrees(ctx, WorktreePruneRequest{IncludeDirty: true})), "PruneWorktrees failed: %v")
	if _, err := runGit(ctx, extRepo, nil, "show-ref", "--verify", "refs/heads/"+tk.WorktreeBranch); err != nil {
		t.Fatalf("expected delivered branch %q protected from prune, err=%v", tk.WorktreeBranch, err)
	}
	tkCustom, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "custom branch edit", Workdir: extRepo, Branch: "feat/custom-sort", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask explicit branch failed: %v", err)
	tbFailIf(t, tkCustom.WorktreeBranch != "feat/custom-sort", "expected branch feat/custom-sort, got %q", tkCustom.WorktreeBranch)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tkCustom.ID)))
	if _, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "duplicate branch", Workdir: extRepo, Branch: "feat/custom-sort", Delivery: state.TaskDeliverySilent, AllowNonWake: true}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected duplicate branch error, got %v", err)
	}
}
func TestPlanALocalRippleAutoTargetBranchAndCleanHead(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"main.go": []byte("package main\n")})
	tbMust(t, os.WriteFile(filepath.Join(repo, "uncommitted.txt"), []byte("root wip\n"), 0o644))
	th := &taskTestHarness{
		kind: "planaripple",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if _, err := os.Stat(filepath.Join(opts.Bot.Workspace, "uncommitted.txt")); !os.IsNotExist(err) {
				return nil, errors.New("uncommitted.txt leaked into ripple worker worktree")
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "billing.go"), []byte("package main\n// billing\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sr1", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	ctx, openStage := context.Background(), false
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Billing overhaul", Goal: "Implement billing v2", Workdir: repo, OpenStage: &openStage})
	tbFailIf(t, err != nil, "CreateRipple failed: %v", err)
	tbFailIf(t, !strings.HasPrefix(r.TargetBranch, "pebble/billing-overhaul-") || r.TargetWorktreePath == "", "expected auto-created targetBranch and targetWorktreePath, got %+v", r)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "dev", Role: state.TaskRoleWorker, Brief: "add billing.go"})
	tbFailIf(t, err != nil, "AddRippleMembers failed: %v", err)
	waitCondition(t, 4*time.Second, "dev completed", func() bool {
		tk, gerr := h.GetTask(members[0].ID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted
	})
	landRes, err := h.LandRippleMember(ctx, r.ID, "dev", true)
	tbFailIf(t, err != nil, "LandRippleMember failed: %v", err)
	tbLazyF(t, !landRes.Landed || landRes.TargetBranch != r.TargetBranch || landRes.CommitSHA == "", "expected landing onto auto targetBranch %q, got %+v", func() []any { return []any{r.TargetBranch, landRes} })
	if _, err := os.Stat(filepath.Join(repo, "billing.go")); !os.IsNotExist(err) {
		t.Fatalf("expected main repo working tree untouched, stat err=%v", err)
	}
	completed := state.RippleStatusCompleted
	tbMustf(t, tbDrop1(h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{Status: &completed, Summary: "All done", CleanupWorktrees: true})), "UpdateRipple close failed: %v")
	if _, err := os.Stat(r.TargetWorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected target worktree removed on close, stat err=%v", err)
	}
	if got, err := runGit(ctx, repo, nil, "show", r.TargetBranch+":billing.go"); err != nil || !strings.Contains(got, "// billing") {
		t.Fatalf("expected billing.go preserved on targetBranch %q, got %q err=%v", r.TargetBranch, got, err)
	}
}
func TestPlanBRemoteNodeWorktreeAndRippleEndToEnd(t *testing.T) {
	t.Parallel()
	remoteRepo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("# remote table\n")})
	tbMust(t, os.WriteFile(filepath.Join(remoteRepo, "root-draft.txt"), []byte("do not touch\n"), 0o644))
	localHarness := &taskTestHarness{
		kind: "planb",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "loc", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localHarness, func(cfg *config.HubConfig) { cfg.Bots[0].Harness = "planb" })
	srv := startTestNodeWSServer(t, h, nil)
	var mu sync.Mutex
	var seenRemoteDirs []string
	remoteReg := harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "planb",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenRemoteDirs = append(seenRemoteDirs, opts.Bot.Workspace)
			mu.Unlock()
			if _, err := os.Stat(filepath.Join(opts.Bot.Workspace, "root-draft.txt")); !os.IsNotExist(err) {
				return nil, errors.New("root-draft.txt leaked into remote clean-HEAD worktree")
			}
			fname := zzPick(opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "dev", "remote_ripple.go", "parser.go")
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, fname), []byte("package remote\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rem-s1", Text: "edited " + fname}, nil
		},
	})
	nodeStateDir := t.TempDir()
	agent := node.NewAgent(node.AgentOptions{NodeID: "macbook-pro", Name: "MacBook Pro", BaseURL: srv.URL, Permissions: []string{node.PermAgent, node.PermFiles}, Enabled: true, StateDir: nodeStateDir, HarnessRegistry: remoteReg, Workspaces: []node.NodeWorkspace{{ID: "ws-table", Name: "table", Path: remoteRepo, IsGit: true}}})
	defer agent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("macbook-pro")
		return ok && info.Connected
	}, "macbook-pro connected")
	ctx := context.Background()
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Refactor table parser", Prompt: "Refactor table parser", DeviceID: "macbook-pro", WorkspaceID: "ws-table", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask remote auto-worktree failed: %v", err)
	tbFailIf(t, tk.Isolation != state.TaskIsolationWorktree || tk.WorktreePath == "", "expected remote worktree isolation, got %+v", tk)
	tbLazyF(t, !strings.HasPrefix(tk.WorktreeBranch, "pebble/refactor-table-parser-"), "expected readable remote branch, got %q", func() []any { return []any{tk.WorktreeBranch} })
	doneTk, err := h.WaitTask(ctx, tk.ID)
	tbLazyF(t, err != nil || doneTk.Status != state.TaskStatusCompleted, "remote task failed: status=%v err=%v taskErr=%q", func() []any { return []any{doneTk.Status, err, doneTk.Error} })
	tbFailIf(t, doneTk.CheckpointRef == "", "expected auto-captured CheckpointRef from remote AgentEventDone, got %+v", doneTk)
	mu.Lock()
	firstRemoteDir := seenRemoteDirs[0]
	mu.Unlock()
	tbFailIf(t, evalCleanPath(firstRemoteDir) == evalCleanPath(remoteRepo), "remote harness ran in project root %q instead of remote worktree", remoteRepo)
	diff, err := h.GetTaskDiff(ctx, tk.ID)
	tbFailIf(t, err != nil, "remote GetTaskDiff failed: %v", err)
	tbLazyF(t, len(diff.Files) != 1 || diff.Files[0].Path != "parser.go", "unexpected remote diff files: %+v", func() []any { return []any{diff.Files} })
	wts, err := h.ListWorktrees(ctx, "ops", "", "")
	tbFailIf(t, err != nil, "ListWorktrees failed: %v", err)
	foundRemoteWT := false
	for _, w := range wts {
		if w.TaskID == tk.ID {
			foundRemoteWT = true
			tbFailIf(t, w.DeviceID != "macbook-pro" || w.DirtyFiles != 1, "unexpected remote worktree entry: %+v", w)
		}
	}
	tbLazyF(t, !foundRemoteWT, "expected remote task %s in ListWorktrees, got %+v", func() []any { return []any{tk.ID, wts} })
	landRes, err := h.LandTask(ctx, tk.ID, true)
	tbFailIf(t, err != nil, "remote LandTask failed: %v", err)
	tbFailIf(t, !landRes.Landed || !landRes.PreservedBranch || !landRes.RemovedWorktree || landRes.TargetBranch != tk.WorktreeBranch || landRes.CommitSHA == "", "unexpected remote land result: %+v", landRes)
	if _, err := os.Stat(tk.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected remote worktree dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(remoteRepo, "parser.go")); !os.IsNotExist(err) {
		t.Fatalf("expected remote project root untouched, stat err=%v", err)
	}
	if got, err := runGit(ctx, remoteRepo, nil, "show", tk.WorktreeBranch+":parser.go"); err != nil || got != "package remote" {
		t.Fatalf("expected parser.go committed on remote preserved branch %q, got %q err=%v", tk.WorktreeBranch, got, err)
	}
	tkRB, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Discardable remote experiment", Prompt: "edit then rollback", DeviceID: "macbook-pro", WorkspaceID: "ws-table", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask rollback candidate failed: %v", err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tkRB.ID)))
	if rbRes, err := h.RollbackTask(ctx, tkRB.ID, true); err != nil || !rbRes.RolledBack || !rbRes.RemovedWorktree {
		t.Fatalf("remote RollbackTask(remove=true) failed: res=%+v err=%v", rbRes, err)
	}
	if _, err := os.Stat(tkRB.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected rolled back remote worktree removed, err=%v", err)
	}
	if _, err := runGit(ctx, remoteRepo, nil, "show-ref", "--verify", "refs/heads/"+tkRB.WorktreeBranch); err == nil {
		t.Fatalf("expected rolled back remote branch %q deleted", tkRB.WorktreeBranch)
	}
	openStage := false
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Remote billing", Goal: "Build remote billing module", DeviceID: "macbook-pro", WorkspaceID: "ws-table", OpenStage: &openStage})
	tbFailIf(t, err != nil, "CreateRipple remote failed: %v", err)
	tbFailIf(t, !strings.HasPrefix(r.TargetBranch, "pebble/remote-billing-") || r.TargetWorktreePath == "", "expected auto remote targetBranch and targetWorktreePath, got %+v", r)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "dev", Role: state.TaskRoleWorker, Brief: "write remote_ripple.go"})
	tbFailIf(t, err != nil, "AddRippleMembers remote failed: %v", err)
	tbFailIf(t, len(members) != 1 || members[0].Isolation != state.TaskIsolationWorktree || members[0].WorktreePath == "", "expected remote ripple worker in isolated worktree, got %+v", members)
	waitCondition(t, 5*time.Second, "remote ripple dev completed", func() bool {
		cur, gerr := h.GetTask(members[0].ID)
		return gerr == nil && cur.Status == state.TaskStatusCompleted
	})
	tbFailIf(t, tbDrop1(h.RetireRippleMember(ctx, r.ID, "dev", false)) == nil, "expected remote RetireRippleMember(force=false) to block unlanded changes")
	ripLand, err := h.LandRippleMember(ctx, r.ID, "dev", true)
	tbFailIf(t, err != nil, "remote LandRippleMember failed: %v", err)
	tbFailIf(t, !ripLand.Landed || ripLand.TargetBranch != r.TargetBranch || ripLand.CommitSHA == "" || !ripLand.RemovedWorktree, "unexpected remote LandRippleMember result: %+v", ripLand)
	if _, err := os.Stat(filepath.Join(remoteRepo, "remote_ripple.go")); !os.IsNotExist(err) {
		t.Fatalf("expected remote main repo working tree untouched, stat err=%v", err)
	}
	completed := state.RippleStatusCompleted
	tbMustf(t, tbDrop1(h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{Status: &completed, Summary: "Remote feature delivered", CleanupWorktrees: true})), "remote UpdateRipple close failed: %v")
	if _, err := os.Stat(r.TargetWorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected remote target worktree removed on close, stat err=%v", err)
	}
	if got, err := runGit(ctx, remoteRepo, nil, "show", r.TargetBranch+":remote_ripple.go"); err != nil || got != "package remote" {
		t.Fatalf("expected remote_ripple.go preserved on remote targetBranch %q, got %q err=%v", r.TargetBranch, got, err)
	}
}

func TestIsSameRemoteRippleRepo(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name              string
		rRepoRoot         string
		rWorkdir          string
		rWorkspaceID      string
		rProjectID        string
		memberWorkdir     string
		memberWorkspaceID string
		memberProjectID   string
		want              bool
	}{
		{
			name:              "macos_private_var_symlink_parity",
			rRepoRoot:         "/private/var/folders/ct/abc/T/repo",
			rWorkspaceID:      "ws-table",
			memberWorkdir:     "/var/folders/ct/abc/T/repo",
			memberWorkspaceID: "ws-table",
			want:              true,
		},
		{
			name:              "macos_private_tmp_symlink_parity",
			rRepoRoot:         "/private/tmp/pebble-repo",
			rWorkdir:          "/tmp/pebble-repo",
			memberWorkdir:     "/tmp/pebble-repo",
			memberWorkspaceID: "ws-tmp",
			want:              true,
		},
		{
			name:          "custom_symlink_workdir_matches_ripple_workdir",
			rRepoRoot:     "/mnt/ssd/real-repo",
			rWorkdir:      "/home/dev/link-repo",
			memberWorkdir: "/home/dev/link-repo",
			want:          true,
		},
		{
			name:              "workspace_subdir_inside_repo_root",
			rRepoRoot:         "/mnt/ssd/monorepo",
			rWorkspaceID:      "ws-sub",
			memberWorkdir:     "/mnt/ssd/monorepo/packages/web",
			memberWorkspaceID: "ws-sub",
			want:              true,
		},
		{
			name:              "different_remote_repos_same_workspace_parent",
			rRepoRoot:         "/mnt/projects/alpha",
			rWorkdir:          "/mnt/projects/alpha",
			rWorkspaceID:      "ws-projects",
			memberWorkdir:     "/mnt/projects/beta",
			memberWorkspaceID: "ws-projects",
			want:              false,
		},
		{
			name:              "different_remote_workspaces",
			rRepoRoot:         "/mnt/projects/alpha",
			rWorkspaceID:      "ws-alpha",
			memberWorkdir:     "/mnt/projects/beta",
			memberWorkspaceID: "ws-beta",
			want:              false,
		},
		{
			name:              "pre_isolation_empty_workdir_same_workspace",
			rRepoRoot:         "/mnt/projects/alpha",
			rWorkspaceID:      "ws-alpha",
			memberWorkdir:     "",
			memberWorkspaceID: "ws-alpha",
			want:              true,
		},
		{
			name:              "pre_isolation_empty_workdir_different_workspace",
			rRepoRoot:         "/mnt/projects/alpha",
			rWorkspaceID:      "ws-alpha",
			memberWorkdir:     "",
			memberWorkspaceID: "ws-beta",
			want:              false,
		},
	}
	for _, tc := range cases {
		if got := isSameRemoteRippleRepo(tc.rRepoRoot, tc.rWorkdir, tc.rWorkspaceID, tc.rProjectID, tc.memberWorkdir, tc.memberWorkspaceID, tc.memberProjectID); got != tc.want {
			t.Errorf("%s: isSameRemoteRippleRepo() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
