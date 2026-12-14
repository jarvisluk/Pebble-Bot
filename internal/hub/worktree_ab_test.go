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
	extRepo := initWorktreeTestRepo(t, map[string][]byte{
		"README.md": []byte("# table\n"),
	})
	// Dirty uncommitted file in project root must NOT leak into auto-worktree (clean HEAD default).
	if err := os.WriteFile(filepath.Join(extRepo, "local-wip.txt"), []byte("user draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		mu      sync.Mutex
		seenDir string
	)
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

	// 1. SpawnTask targeting external Git repo without Isolation -> auto worktree + readable branch.
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Add table sorting",
		Prompt:   "Add table sorting support",
		Workdir:  extRepo,
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask auto-worktree failed: %v", err)
	}
	if tk.Isolation != state.TaskIsolationWorktree || tk.WorktreePath == "" {
		t.Fatalf("expected auto worktree isolation, got %+v", tk)
	}
	if !strings.HasPrefix(tk.WorktreeBranch, "pebble/add-table-sorting-") {
		t.Fatalf("expected readable branch name, got %q", tk.WorktreeBranch)
	}
	if _, err := h.WaitTask(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	execDir := seenDir
	mu.Unlock()
	if evalCleanPath(execDir) == evalCleanPath(extRepo) {
		t.Fatalf("worker ran in project root %q instead of isolated worktree", extRepo)
	}

	// 2. Default standalone LandTask commits onto tk.WorktreeBranch, removes temp worktree,
	//    preserves branch, and keeps project root untouched.
	landRes, err := h.LandTask(ctx, tk.ID, true)
	if err != nil {
		t.Fatalf("default LandTask failed: %v", err)
	}
	if !landRes.Landed || !landRes.PreservedBranch || !landRes.RemovedWorktree || landRes.TargetBranch != tk.WorktreeBranch || landRes.CommitSHA == "" {
		t.Fatalf("unexpected default standalone land result: %+v", landRes)
	}
	if _, err := os.Stat(tk.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected temp worktree dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(extRepo, "feature.go")); !os.IsNotExist(err) {
		t.Fatalf("expected project root untouched, stat err=%v", err)
	}
	if got, err := runGit(ctx, extRepo, nil, "show", tk.WorktreeBranch+":feature.go"); err != nil || got != "package table" {
		t.Fatalf("expected committed feature.go on preserved branch %q, got %q err=%v", tk.WorktreeBranch, got, err)
	}

	// 3. Worktree GC / prune (even IncludeDirty=true) MUST preserve the delivered standalone branch!
	if _, err := h.PruneWorktrees(ctx, WorktreePruneRequest{IncludeDirty: true}); err != nil {
		t.Fatalf("PruneWorktrees failed: %v", err)
	}
	if _, err := runGit(ctx, extRepo, nil, "show-ref", "--verify", "refs/heads/"+tk.WorktreeBranch); err != nil {
		t.Fatalf("expected delivered branch %q protected from prune, err=%v", tk.WorktreeBranch, err)
	}

	// 4. Explicit custom branch works and duplicate branch is rejected.
	tkCustom, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "custom branch edit",
		Workdir:  extRepo,
		Branch:   "feat/custom-sort",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask explicit branch failed: %v", err)
	}
	if tkCustom.WorktreeBranch != "feat/custom-sort" {
		t.Fatalf("expected branch feat/custom-sort, got %q", tkCustom.WorktreeBranch)
	}
	if _, err := h.WaitTask(ctx, tkCustom.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "duplicate branch",
		Workdir:  extRepo,
		Branch:   "feat/custom-sort",
		Delivery: state.TaskDeliverySilent,
	}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected duplicate branch error, got %v", err)
	}
}

func TestPlanALocalRippleAutoTargetBranchAndCleanHead(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"main.go": []byte("package main\n"),
	})
	if err := os.WriteFile(filepath.Join(repo, "uncommitted.txt"), []byte("root wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}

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
	ctx := context.Background()

	openStage := false
	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:     "ops",
		Title:     "Billing overhaul",
		Goal:      "Implement billing v2",
		Workdir:   repo,
		OpenStage: &openStage,
	})
	if err != nil {
		t.Fatalf("CreateRipple failed: %v", err)
	}
	if !strings.HasPrefix(r.TargetBranch, "pebble/billing-overhaul-") || r.TargetWorktreePath == "" {
		t.Fatalf("expected auto-created targetBranch and targetWorktreePath, got %+v", r)
	}

	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "dev",
		Role:  state.TaskRoleWorker,
		Brief: "add billing.go",
	})
	if err != nil {
		t.Fatalf("AddRippleMembers failed: %v", err)
	}
	waitCondition(t, 4*time.Second, "dev completed", func() bool {
		tk, gerr := h.GetTask(members[0].ID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted
	})

	landRes, err := h.LandRippleMember(ctx, r.ID, "dev", true)
	if err != nil {
		t.Fatalf("LandRippleMember failed: %v", err)
	}
	if !landRes.Landed || landRes.TargetBranch != r.TargetBranch || landRes.CommitSHA == "" {
		t.Fatalf("expected landing onto auto targetBranch %q, got %+v", r.TargetBranch, landRes)
	}
	if _, err := os.Stat(filepath.Join(repo, "billing.go")); !os.IsNotExist(err) {
		t.Fatalf("expected main repo working tree untouched, stat err=%v", err)
	}

	completed := state.RippleStatusCompleted
	if _, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{
		Status:           &completed,
		Summary:          "All done",
		CleanupWorktrees: true,
	}); err != nil {
		t.Fatalf("UpdateRipple close failed: %v", err)
	}
	if _, err := os.Stat(r.TargetWorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected target worktree removed on close, stat err=%v", err)
	}
	if got, err := runGit(ctx, repo, nil, "show", r.TargetBranch+":billing.go"); err != nil || !strings.Contains(got, "// billing") {
		t.Fatalf("expected billing.go preserved on targetBranch %q, got %q err=%v", r.TargetBranch, got, err)
	}
}

func TestPlanBRemoteNodeWorktreeAndRippleEndToEnd(t *testing.T) {
	remoteRepo := initWorktreeTestRepo(t, map[string][]byte{
		"README.md": []byte("# remote table\n"),
	})
	if err := os.WriteFile(filepath.Join(remoteRepo, "root-draft.txt"), []byte("do not touch\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	localHarness := &taskTestHarness{
		kind: "planb",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "loc", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localHarness, func(cfg *config.HubConfig) {
		cfg.Bots[0].Harness = "planb"
	})
	srv := startTestNodeWSServer(t, h, nil)

	var (
		mu             sync.Mutex
		seenRemoteDirs []string
	)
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
			fname := "parser.go"
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "dev" {
				fname = "remote_ripple.go"
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, fname), []byte("package remote\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rem-s1", Text: "edited " + fname}, nil
		},
	})

	nodeStateDir := t.TempDir()
	agent := node.NewAgent(node.AgentOptions{
		NodeID:          "macbook-pro",
		Name:            "MacBook Pro",
		BaseURL:         srv.URL,
		Permissions:     []string{node.PermAgent, node.PermFiles},
		Enabled:         true,
		StateDir:        nodeStateDir,
		HarnessRegistry: remoteReg,
		Workspaces: []node.NodeWorkspace{
			{ID: "ws-table", Name: "table", Path: remoteRepo, IsGit: true},
		},
	})
	defer agent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("macbook-pro")
		return ok && info.Connected
	}, "macbook-pro connected")

	ctx := context.Background()

	// 1. Standalone remote task auto-creates isolated worktree + readable branch on macbook-pro.
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:       "ops",
		Title:       "Refactor table parser",
		Prompt:      "Refactor table parser",
		DeviceID:    "macbook-pro",
		WorkspaceID: "ws-table",
		Delivery:    state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask remote auto-worktree failed: %v", err)
	}
	if tk.Isolation != state.TaskIsolationWorktree || tk.WorktreePath == "" {
		t.Fatalf("expected remote worktree isolation, got %+v", tk)
	}
	if !strings.HasPrefix(tk.WorktreeBranch, "pebble/refactor-table-parser-") {
		t.Fatalf("expected readable remote branch, got %q", tk.WorktreeBranch)
	}
	doneTk, err := h.WaitTask(ctx, tk.ID)
	if err != nil || doneTk.Status != state.TaskStatusCompleted {
		t.Fatalf("remote task failed: status=%v err=%v taskErr=%q", doneTk.Status, err, doneTk.Error)
	}
	if doneTk.CheckpointRef == "" {
		t.Fatalf("expected auto-captured CheckpointRef from remote AgentEventDone, got %+v", doneTk)
	}
	mu.Lock()
	firstRemoteDir := seenRemoteDirs[0]
	mu.Unlock()
	if evalCleanPath(firstRemoteDir) == evalCleanPath(remoteRepo) {
		t.Fatalf("remote harness ran in project root %q instead of remote worktree", remoteRepo)
	}

	// 2. Remote GetTaskDiff and ListWorktrees work transparently via node RPC.
	diff, err := h.GetTaskDiff(ctx, tk.ID)
	if err != nil {
		t.Fatalf("remote GetTaskDiff failed: %v", err)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "parser.go" {
		t.Fatalf("unexpected remote diff files: %+v", diff.Files)
	}
	wts, err := h.ListWorktrees(ctx, "ops", "", "")
	if err != nil {
		t.Fatalf("ListWorktrees failed: %v", err)
	}
	foundRemoteWT := false
	for _, w := range wts {
		if w.TaskID == tk.ID {
			foundRemoteWT = true
			if w.DeviceID != "macbook-pro" || w.DirtyFiles != 1 {
				t.Fatalf("unexpected remote worktree entry: %+v", w)
			}
		}
	}
	if !foundRemoteWT {
		t.Fatalf("expected remote task %s in ListWorktrees, got %+v", tk.ID, wts)
	}

	// 3. Default remote LandTask commits onto tk.WorktreeBranch on macbook-pro, removes worktree dir,
	//    preserves branch, and leaves remoteRepo untouched.
	landRes, err := h.LandTask(ctx, tk.ID, true)
	if err != nil {
		t.Fatalf("remote LandTask failed: %v", err)
	}
	if !landRes.Landed || !landRes.PreservedBranch || !landRes.RemovedWorktree || landRes.TargetBranch != tk.WorktreeBranch || landRes.CommitSHA == "" {
		t.Fatalf("unexpected remote land result: %+v", landRes)
	}
	if _, err := os.Stat(tk.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected remote worktree dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(remoteRepo, "parser.go")); !os.IsNotExist(err) {
		t.Fatalf("expected remote project root untouched, stat err=%v", err)
	}
	if got, err := runGit(ctx, remoteRepo, nil, "show", tk.WorktreeBranch+":parser.go"); err != nil || got != "package remote" {
		t.Fatalf("expected parser.go committed on remote preserved branch %q, got %q err=%v", tk.WorktreeBranch, got, err)
	}

	// 4. Remote RollbackTask (in-place + remove) works end-to-end.
	tkRB, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:       "ops",
		Title:       "Discardable remote experiment",
		Prompt:      "edit then rollback",
		DeviceID:    "macbook-pro",
		WorkspaceID: "ws-table",
		Delivery:    state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask rollback candidate failed: %v", err)
	}
	if _, err := h.WaitTask(ctx, tkRB.ID); err != nil {
		t.Fatal(err)
	}
	if rbRes, err := h.RollbackTask(ctx, tkRB.ID, true); err != nil || !rbRes.RolledBack || !rbRes.RemovedWorktree {
		t.Fatalf("remote RollbackTask(remove=true) failed: res=%+v err=%v", rbRes, err)
	}
	if _, err := os.Stat(tkRB.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected rolled back remote worktree removed, err=%v", err)
	}
	if _, err := runGit(ctx, remoteRepo, nil, "show-ref", "--verify", "refs/heads/"+tkRB.WorktreeBranch); err == nil {
		t.Fatalf("expected rolled back remote branch %q deleted", tkRB.WorktreeBranch)
	}

	// 5. Remote Ripple auto-creates remote TargetBranch + worker worktree, enforces retire guard,
	//    lands onto remote TargetBranch, and cleans remote worktrees on close while preserving branch.
	openStage := false
	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:       "ops",
		Title:       "Remote billing",
		Goal:        "Build remote billing module",
		DeviceID:    "macbook-pro",
		WorkspaceID: "ws-table",
		OpenStage:   &openStage,
	})
	if err != nil {
		t.Fatalf("CreateRipple remote failed: %v", err)
	}
	if !strings.HasPrefix(r.TargetBranch, "pebble/remote-billing-") || r.TargetWorktreePath == "" {
		t.Fatalf("expected auto remote targetBranch and targetWorktreePath, got %+v", r)
	}
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "dev",
		Role:  state.TaskRoleWorker,
		Brief: "write remote_ripple.go",
	})
	if err != nil {
		t.Fatalf("AddRippleMembers remote failed: %v", err)
	}
	if len(members) != 1 || members[0].Isolation != state.TaskIsolationWorktree || members[0].WorktreePath == "" {
		t.Fatalf("expected remote ripple worker in isolated worktree, got %+v", members)
	}
	waitCondition(t, 5*time.Second, "remote ripple dev completed", func() bool {
		cur, gerr := h.GetTask(members[0].ID)
		return gerr == nil && cur.Status == state.TaskStatusCompleted
	})

	// Retire guard must block unlanded remote changes.
	if _, err := h.RetireRippleMember(ctx, r.ID, "dev", false); err == nil {
		t.Fatalf("expected remote RetireRippleMember(force=false) to block unlanded changes")
	}

	// Land remote worker onto remote Ripple targetBranch.
	ripLand, err := h.LandRippleMember(ctx, r.ID, "dev", true)
	if err != nil {
		t.Fatalf("remote LandRippleMember failed: %v", err)
	}
	if !ripLand.Landed || ripLand.TargetBranch != r.TargetBranch || ripLand.CommitSHA == "" || !ripLand.RemovedWorktree {
		t.Fatalf("unexpected remote LandRippleMember result: %+v", ripLand)
	}
	if _, err := os.Stat(filepath.Join(remoteRepo, "remote_ripple.go")); !os.IsNotExist(err) {
		t.Fatalf("expected remote main repo working tree untouched, stat err=%v", err)
	}

	// Close remote Ripple: cleans up remote target worktree while preserving remote targetBranch.
	completed := state.RippleStatusCompleted
	if _, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{
		Status:           &completed,
		Summary:          "Remote feature delivered",
		CleanupWorktrees: true,
	}); err != nil {
		t.Fatalf("remote UpdateRipple close failed: %v", err)
	}
	if _, err := os.Stat(r.TargetWorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected remote target worktree removed on close, stat err=%v", err)
	}
	if got, err := runGit(ctx, remoteRepo, nil, "show", r.TargetBranch+":remote_ripple.go"); err != nil || got != "package remote" {
		t.Fatalf("expected remote_ripple.go preserved on remote targetBranch %q, got %q err=%v", r.TargetBranch, got, err)
	}
}
