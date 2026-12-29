package node

import (
	"bot-hub/internal/worktree"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initNodeWorktreeTestRepo(t *testing.T) string {
	t.Helper()
	dir, ctx := t.TempDir(), context.Background()
	run := func(args ...string) {
		t.Helper()
		if _, err := worktree.RunGit(ctx, dir, []string{"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com"}, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	run("init", "-b", "main")
	tbMust(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644))
	run("add", ".")
	run("commit", "-m", "initial")
	return dir
}
func callAgentRPC(t *testing.T, a *Agent, action string, args any) Result {
	t.Helper()
	raw := tbVal(json.Marshal(args))(t)
	return a.execute(context.Background(), Command{CallID: "call-1", Action: action, Args: raw})
}
func TestNodeWorktreeRPCLifecycleAndSecurity(t *testing.T) {
	t.Parallel()
	repoDir, outsideRepo, stateDir := initNodeWorktreeTestRepo(t), initNodeWorktreeTestRepo(t), t.TempDir()
	noPermAgent := NewAgent(AgentOptions{NodeID: "no-agent-perm", Permissions: []string{PermFiles}, StateDir: stateDir, Workspaces: []NodeWorkspace{{ID: "ws-demo", Name: "Demo", Path: repoDir}}})
	defer noPermAgent.Close()
	if res := callAgentRPC(t, noPermAgent, "worktree_prepare", WorktreePrepareArgs{TaskID: "tsk_1", WorkspaceID: "ws-demo", AutoWorktree: true}); res.OK || !strings.Contains(res.Error, "not enabled") {
		t.Fatalf("expected permission denial without PermAgent, got %+v", res)
	}
	agent := NewAgent(AgentOptions{NodeID: "macbook-pro", Permissions: []string{PermAgent, PermFiles}, StateDir: stateDir, Workspaces: []NodeWorkspace{{ID: "ws-demo", Name: "Demo", Path: repoDir}}, RestrictWorkspaces: true})
	defer agent.Close()
	if res := callAgentRPC(t, agent, "worktree_prepare", WorktreePrepareArgs{TaskID: "tsk_outside", Workdir: outsideRepo, AutoWorktree: true}); res.OK || !strings.Contains(res.Error, "outside authorized workspaces") {
		t.Fatalf("expected workspace allowlist rejection, got %+v", res)
	}
	// When RestrictWorkspaces is false: ask mode still rejects outside repo, auto mode allows it.
	unrestricted := NewAgent(AgentOptions{NodeID: "macbook-open", Permissions: []string{PermAgent, PermFiles}, StateDir: stateDir, Workspaces: []NodeWorkspace{{ID: "ws-demo", Name: "Demo", Path: repoDir}}, RestrictWorkspaces: false})
	defer unrestricted.Close()
	if res := callAgentRPC(t, unrestricted, "worktree_prepare", WorktreePrepareArgs{TaskID: "tsk_outside_ask", Workdir: outsideRepo, PermissionMode: "ask", AutoWorktree: true}); res.OK || !strings.Contains(res.Error, "outside authorized workspaces") {
		t.Fatalf("expected ask mode workspace allowlist rejection, got %+v", res)
	}
	if res := callAgentRPC(t, unrestricted, "worktree_prepare", WorktreePrepareArgs{TaskID: "tsk_outside_auto", Workdir: outsideRepo, PermissionMode: "auto", AutoWorktree: true}); !res.OK {
		t.Fatalf("expected unrestricted auto worktree_prepare to succeed, got %+v", res)
	}
	if res := callAgentRPC(t, agent, "worktree_remove", WorktreeRemoveArgs{TaskID: "tsk_evil", Isolation: worktree.IsolationWorktree, WorktreePath: outsideRepo}); res.OK || !strings.Contains(res.Error, "outside node managed worktree directory") {
		t.Fatalf("expected managed path rejection, got %+v", res)
	}
	prepRes := callAgentRPC(t, agent, "worktree_prepare", WorktreePrepareArgs{TaskID: "tsk_abcdef1234", WorkspaceID: "ws-demo", AutoWorktree: true, Title: "Fix login timeout"})
	tbFailIf(t, !prepRes.OK, "worktree_prepare failed: %s", prepRes.Error)
	var prep WorktreePrepareResult
	tbMust(t, json.Unmarshal([]byte(prepRes.Output), &prep))
	tbFailIf(t, prep.Isolation != worktree.IsolationWorktree, "expected worktree isolation, got %+v", prep)
	tbLazyF(t, !strings.HasPrefix(prep.Branch, "pebble/fix-login-timeout-"), "expected readable branch name, got %q", func() []any { return []any{prep.Branch} })
	tbLazyF(t, !worktree.IsManagedWorktreePath(stateDir, prep.WorktreePath), "expected worktree under node stateDir, got %q", func() []any { return []any{prep.WorktreePath} })
	tbMust(t, os.WriteFile(filepath.Join(prep.WorktreePath, "login.txt"), []byte("fixed\n"), 0o644))
	ckptRes := callAgentRPC(t, agent, "worktree_checkpoint", WorktreeCheckpointArgs{TaskID: "tsk_abcdef1234", Isolation: prep.Isolation, WorkspaceID: "ws-demo", WorktreePath: prep.WorktreePath, BaseRef: prep.BaseRef})
	tbFailIf(t, !ckptRes.OK, "worktree_checkpoint failed: %s", ckptRes.Error)
	var ckpt WorktreeCheckpointResult
	tbMust(t, json.Unmarshal([]byte(ckptRes.Output), &ckpt))
	tbFailIf(t, ckpt.CheckpointRef == "", "expected non-empty checkpointRef")
	diffRes := callAgentRPC(t, agent, "worktree_diff", WorktreeDiffArgs{TaskID: "tsk_abcdef1234", Isolation: prep.Isolation, WorkspaceID: "ws-demo", WorktreePath: prep.WorktreePath, Branch: prep.Branch, BaseRef: prep.BaseRef, CheckpointRef: ckpt.CheckpointRef})
	tbFailIf(t, !diffRes.OK, "worktree_diff failed: %s", diffRes.Error)
	var diff worktree.DiffResult
	tbMust(t, json.Unmarshal([]byte(diffRes.Output), &diff))
	tbLazyF(t, len(diff.Files) != 1 || diff.Files[0].Path != "login.txt", "unexpected diff files: %+v", func() []any { return []any{diff.Files} })
	listRes := callAgentRPC(t, agent, "worktree_list", WorktreeListArgs{Items: []WorktreeInspectSpec{{TaskID: "tsk_abcdef1234", Isolation: prep.Isolation, WorkspaceID: "ws-demo", WorktreePath: prep.WorktreePath, Branch: prep.Branch, BaseRef: prep.BaseRef}}})
	tbFailIf(t, !listRes.OK, "worktree_list failed: %s", listRes.Error)
	var listed WorktreeListRPCResult
	tbMust(t, json.Unmarshal([]byte(listRes.Output), &listed))
	tbFailIf(t, len(listed.Items) != 1 || !listed.Items[0].Exists || listed.Items[0].DirtyFiles != 1, "expected 1 dirty file in worktree_list, got %+v", listed)
	landRes := callAgentRPC(t, agent, "worktree_land", WorktreeLandArgs{TaskID: "tsk_abcdef1234", Isolation: prep.Isolation, WorkspaceID: "ws-demo", WorktreePath: prep.WorktreePath, Branch: prep.Branch, BaseRef: prep.BaseRef, CheckpointRef: ckpt.CheckpointRef, CommitMessage: "fix login timeout", RemoveWorktree: true})
	tbFailIf(t, !landRes.OK, "worktree_land failed: %s", landRes.Error)
	var landRPC WorktreeLandRPCResult
	tbMust(t, json.Unmarshal([]byte(landRes.Output), &landRPC))
	tbFailIf(t, landRPC.Error != "" || landRPC.Result == nil || !landRPC.Result.Landed || !landRPC.Result.PreservedBranch || !landRPC.Result.RemovedWorktree, "unexpected land RPC result: %+v", landRPC)
	tbFailIf(t, landRPC.State.WorktreePath != "" || landRPC.State.Branch != prep.Branch, "expected cleared path and preserved branch, got %+v", landRPC.State)
	if _, err := os.Stat(prep.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "login.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected main repo working tree untouched, stat err=%v", err)
	}
	if out, err := worktree.RunGit(context.Background(), repoDir, nil, "show", prep.Branch+":login.txt"); err != nil || out != "fixed" {
		t.Fatalf("expected committed login.txt on preserved branch %q, out=%q err=%v", prep.Branch, out, err)
	}
	targetRes := callAgentRPC(t, agent, "worktree_ensure_target", WorktreeEnsureTargetArgs{RippleID: "rpl_99887766", WorkspaceID: "ws-demo", TitleOrGoal: "Refactor billing", AutoBranch: true})
	tbFailIf(t, !targetRes.OK, "worktree_ensure_target failed: %s", targetRes.Error)
	var target worktree.EnsureTargetResult
	tbMust(t, json.Unmarshal([]byte(targetRes.Output), &target))
	tbFailIf(t, !strings.HasPrefix(target.TargetBranch, "pebble/refactor-billing-") || target.TargetWorktreePath == "", "unexpected target worktree result: %+v", target)
	cleanupRes := callAgentRPC(t, agent, "worktree_cleanup_target", WorktreeCleanupTargetArgs{WorkspaceID: "ws-demo", TargetWorktreePath: target.TargetWorktreePath, TargetBranch: target.TargetBranch, DeleteBranch: false})
	tbFailIf(t, !cleanupRes.OK, "worktree_cleanup_target failed: %s", cleanupRes.Error)
	if _, err := os.Stat(target.TargetWorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected target worktree removed, err=%v", err)
	}
	tbMustf(t, tbDrop1(worktree.RunGit(context.Background(), repoDir, nil, "show-ref", "--verify", "refs/heads/"+target.TargetBranch)), "expected ripple target branch preserved, err=%v")
}
