package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/worktree"
)

func initNodeWorktreeTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	run := func(args ...string) {
		t.Helper()
		if _, err := worktree.RunGit(ctx, dir, []string{
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		}, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "initial")
	return dir
}

func callAgentRPC(t *testing.T, a *Agent, action string, args any) Result {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return a.execute(context.Background(), Command{
		CallID: "call-1",
		Action: action,
		Args:   raw,
	})
}

func TestNodeWorktreeRPCLifecycleAndSecurity(t *testing.T) {
	repoDir := initNodeWorktreeTestRepo(t)
	outsideRepo := initNodeWorktreeTestRepo(t)
	stateDir := t.TempDir()

	// Without PermAgent, worktree RPCs must be rejected.
	noPermAgent := NewAgent(AgentOptions{
		NodeID:      "no-agent-perm",
		Permissions: []string{PermFiles},
		StateDir:    stateDir,
		Workspaces:  []NodeWorkspace{{ID: "ws-demo", Name: "Demo", Path: repoDir}},
	})
	defer noPermAgent.Close()
	if res := callAgentRPC(t, noPermAgent, "worktree_prepare", WorktreePrepareArgs{
		TaskID:       "tsk_1",
		WorkspaceID:  "ws-demo",
		AutoWorktree: true,
	}); res.OK || !strings.Contains(res.Error, "not enabled") {
		t.Fatalf("expected permission denial without PermAgent, got %+v", res)
	}

	agent := NewAgent(AgentOptions{
		NodeID:      "macbook-pro",
		Permissions: []string{PermAgent, PermFiles},
		StateDir:    stateDir,
		Workspaces:  []NodeWorkspace{{ID: "ws-demo", Name: "Demo", Path: repoDir}},
	})
	defer agent.Close()

	// Security: outside authorized workspace must be rejected.
	if res := callAgentRPC(t, agent, "worktree_prepare", WorktreePrepareArgs{
		TaskID:       "tsk_outside",
		Workdir:      outsideRepo,
		AutoWorktree: true,
	}); res.OK || !strings.Contains(res.Error, "outside authorized workspaces") {
		t.Fatalf("expected workspace allowlist rejection, got %+v", res)
	}

	// Security: arbitrary path outside stateDir/worktrees must be rejected by diff/remove/land.
	if res := callAgentRPC(t, agent, "worktree_remove", WorktreeRemoveArgs{
		TaskID:       "tsk_evil",
		Isolation:    worktree.IsolationWorktree,
		WorktreePath: outsideRepo,
	}); res.OK || !strings.Contains(res.Error, "outside node managed worktree directory") {
		t.Fatalf("expected managed path rejection, got %+v", res)
	}

	// Prepare auto-worktree with readable branch name.
	prepRes := callAgentRPC(t, agent, "worktree_prepare", WorktreePrepareArgs{
		TaskID:       "tsk_abcdef1234",
		WorkspaceID:  "ws-demo",
		AutoWorktree: true,
		Title:        "Fix login timeout",
	})
	if !prepRes.OK {
		t.Fatalf("worktree_prepare failed: %s", prepRes.Error)
	}
	var prep WorktreePrepareResult
	if err := json.Unmarshal([]byte(prepRes.Output), &prep); err != nil {
		t.Fatal(err)
	}
	if prep.Isolation != worktree.IsolationWorktree {
		t.Fatalf("expected worktree isolation, got %+v", prep)
	}
	if !strings.HasPrefix(prep.Branch, "pebble/fix-login-timeout-") {
		t.Fatalf("expected readable branch name, got %q", prep.Branch)
	}
	if !worktree.IsManagedWorktreePath(stateDir, prep.WorktreePath) {
		t.Fatalf("expected worktree under node stateDir, got %q", prep.WorktreePath)
	}

	// Edit inside the remote worktree, never touching repoDir.
	if err := os.WriteFile(filepath.Join(prep.WorktreePath, "login.txt"), []byte("fixed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Capture checkpoint via RPC.
	ckptRes := callAgentRPC(t, agent, "worktree_checkpoint", WorktreeCheckpointArgs{
		TaskID:       "tsk_abcdef1234",
		Isolation:    prep.Isolation,
		WorkspaceID:  "ws-demo",
		WorktreePath: prep.WorktreePath,
		BaseRef:      prep.BaseRef,
	})
	if !ckptRes.OK {
		t.Fatalf("worktree_checkpoint failed: %s", ckptRes.Error)
	}
	var ckpt WorktreeCheckpointResult
	if err := json.Unmarshal([]byte(ckptRes.Output), &ckpt); err != nil {
		t.Fatal(err)
	}
	if ckpt.CheckpointRef == "" {
		t.Fatalf("expected non-empty checkpointRef")
	}

	// Diff via RPC.
	diffRes := callAgentRPC(t, agent, "worktree_diff", WorktreeDiffArgs{
		TaskID:        "tsk_abcdef1234",
		Isolation:     prep.Isolation,
		WorkspaceID:   "ws-demo",
		WorktreePath:  prep.WorktreePath,
		Branch:        prep.Branch,
		BaseRef:       prep.BaseRef,
		CheckpointRef: ckpt.CheckpointRef,
	})
	if !diffRes.OK {
		t.Fatalf("worktree_diff failed: %s", diffRes.Error)
	}
	var diff worktree.DiffResult
	if err := json.Unmarshal([]byte(diffRes.Output), &diff); err != nil {
		t.Fatal(err)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "login.txt" {
		t.Fatalf("unexpected diff files: %+v", diff.Files)
	}

	// List via RPC shows dirty file count = 1.
	listRes := callAgentRPC(t, agent, "worktree_list", WorktreeListArgs{
		Items: []WorktreeInspectSpec{{
			TaskID:       "tsk_abcdef1234",
			Isolation:    prep.Isolation,
			WorkspaceID:  "ws-demo",
			WorktreePath: prep.WorktreePath,
			Branch:       prep.Branch,
			BaseRef:      prep.BaseRef,
		}},
	})
	if !listRes.OK {
		t.Fatalf("worktree_list failed: %s", listRes.Error)
	}
	var listed WorktreeListRPCResult
	if err := json.Unmarshal([]byte(listRes.Output), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || !listed.Items[0].Exists || listed.Items[0].DirtyFiles != 1 {
		t.Fatalf("expected 1 dirty file in worktree_list, got %+v", listed)
	}

	// Default standalone land (LandToMain=false, RemoveWorktree=true) commits onto prep.Branch,
	// removes worktree dir, preserves prep.Branch, and leaves repoDir clean!
	landRes := callAgentRPC(t, agent, "worktree_land", WorktreeLandArgs{
		TaskID:         "tsk_abcdef1234",
		Isolation:      prep.Isolation,
		WorkspaceID:    "ws-demo",
		WorktreePath:   prep.WorktreePath,
		Branch:         prep.Branch,
		BaseRef:        prep.BaseRef,
		CheckpointRef:  ckpt.CheckpointRef,
		CommitMessage:  "fix login timeout",
		RemoveWorktree: true,
	})
	if !landRes.OK {
		t.Fatalf("worktree_land failed: %s", landRes.Error)
	}
	var landRPC WorktreeLandRPCResult
	if err := json.Unmarshal([]byte(landRes.Output), &landRPC); err != nil {
		t.Fatal(err)
	}
	if landRPC.Error != "" || landRPC.Result == nil || !landRPC.Result.Landed || !landRPC.Result.PreservedBranch || !landRPC.Result.RemovedWorktree {
		t.Fatalf("unexpected land RPC result: %+v", landRPC)
	}
	if landRPC.State.WorktreePath != "" || landRPC.State.Branch != prep.Branch {
		t.Fatalf("expected cleared path and preserved branch, got %+v", landRPC.State)
	}
	if _, err := os.Stat(prep.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "login.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected main repo working tree untouched, stat err=%v", err)
	}
	if out, err := worktree.RunGit(context.Background(), repoDir, nil, "show", prep.Branch+":login.txt"); err != nil || out != "fixed" {
		t.Fatalf("expected committed login.txt on preserved branch %q, out=%q err=%v", prep.Branch, out, err)
	}

	// Remote Ripple target branch ensure + cleanup RPC.
	targetRes := callAgentRPC(t, agent, "worktree_ensure_target", WorktreeEnsureTargetArgs{
		RippleID:    "rpl_99887766",
		WorkspaceID: "ws-demo",
		TitleOrGoal: "Refactor billing",
		AutoBranch:  true,
	})
	if !targetRes.OK {
		t.Fatalf("worktree_ensure_target failed: %s", targetRes.Error)
	}
	var target worktree.EnsureTargetResult
	if err := json.Unmarshal([]byte(targetRes.Output), &target); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(target.TargetBranch, "pebble/refactor-billing-") || target.TargetWorktreePath == "" {
		t.Fatalf("unexpected target worktree result: %+v", target)
	}

	cleanupRes := callAgentRPC(t, agent, "worktree_cleanup_target", WorktreeCleanupTargetArgs{
		WorkspaceID:        "ws-demo",
		TargetWorktreePath: target.TargetWorktreePath,
		TargetBranch:       target.TargetBranch,
		DeleteBranch:       false,
	})
	if !cleanupRes.OK {
		t.Fatalf("worktree_cleanup_target failed: %s", cleanupRes.Error)
	}
	if _, err := os.Stat(target.TargetWorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected target worktree removed, err=%v", err)
	}
	if _, err := worktree.RunGit(context.Background(), repoDir, nil, "show-ref", "--verify", "refs/heads/"+target.TargetBranch); err != nil {
		t.Fatalf("expected ripple target branch preserved, err=%v", err)
	}
}
