package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initTestRepo(t *testing.T, files map[string][]byte) string {
	t.Helper()
	repo, ctx := t.TempDir(), context.Background()
	if _, err := RunGit(ctx, repo, nil, "init", "-b", "main"); err != nil {
		tbMust(t, tbDrop1(RunGit(ctx, repo, nil, "init")))
	}
	tbMust(t, tbDrop1(RunGit(ctx, repo, nil, "config", "user.name", "Test User")))
	tbMust(t, tbDrop1(RunGit(ctx, repo, nil, "config", "user.email", "test@example.com")))
	tbIf(len(files) == 0, func() { files = map[string][]byte{"README.md": []byte("hello\n")} })
	for rel, content := range files {
		full := filepath.Join(repo, rel)
		tbMust(t, os.MkdirAll(filepath.Dir(full), 0o755))
		tbMust(t, os.WriteFile(full, content, 0o644))
	}
	tbMust(t, tbDrop1(RunGit(ctx, repo, nil, "add", "-A")))
	tbMust(t, tbDrop1(RunGit(ctx, repo, nil, "-c", "commit.gpgsign=false", "commit", "-m", "chore: initial")))
	return repo
}
func TestPrepareAutoWorktreeReadableBranchCleanHeadAndKeepBranchLand(t *testing.T) {
	t.Parallel()
	ctx, repo := context.Background(), initTestRepo(t, map[string][]byte{"README.md": []byte("base\n")})
	tbMust(t, os.WriteFile(filepath.Join(repo, "wip.txt"), []byte("user wip\n"), 0o644))
	stateDir, locker := t.TempDir(), NewLocker()
	prep, err := Prepare(ctx, locker, PrepareRequest{TaskID: "tsk_12345678abcd", StateDir: stateDir, BaseDir: repo, AutoWorktree: true, Title: "Fix OAuth Login Flow"})
	tbFailIf(t, err != nil, "Prepare: %v", err)
	tbFailIf(t, prep.Isolation != IsolationWorktree, "expected auto isolation=worktree, got %q", prep.Isolation)
	tbLazyF(t, !strings.HasPrefix(prep.Branch, "pebble/fix-oauth-login-flow-"), "expected readable pebble/<slug> branch, got %q", func() []any { return []any{prep.Branch} })
	if _, err := os.Stat(filepath.Join(prep.WorktreePath, "wip.txt")); !os.IsNotExist(err) {
		t.Fatal("expected clean HEAD worktree without user's uncommitted wip.txt")
	}
	tbMust(t, os.WriteFile(filepath.Join(prep.WorktreePath, "oauth.go"), []byte("package auth\n"), 0o644))
	diff, err := Diff(ctx, DiffRequest{TaskID: "tsk_12345678abcd", Isolation: prep.Isolation, Workdir: repo, WorktreePath: prep.WorktreePath, Branch: prep.Branch, BaseRef: prep.BaseRef})
	tbFailIf(t, err != nil, "Diff: %v", err)
	tbLazyF(t, len(diff.Files) != 1 || diff.Files[0].Path != "oauth.go", "unexpected diff files: %+v", func() []any { return []any{diff.Files} })
	landRes, upd, err := Land(ctx, locker, LandRequest{TaskID: "tsk_12345678abcd", StateDir: stateDir, Isolation: prep.Isolation, Workdir: repo, WorktreePath: prep.WorktreePath, Branch: prep.Branch, BaseRef: prep.BaseRef, CommitMessage: "feat(auth): fix oauth login flow", RemoveWorktree: true})
	tbFailIf(t, err != nil, "Land: %v", err)
	tbFailIf(t, !landRes.Landed || !landRes.RemovedWorktree || !landRes.PreservedBranch || landRes.TargetBranch != prep.Branch || landRes.CommitSHA == "", "unexpected keep-branch land result: %+v", landRes)
	tbFailIf(t, upd.WorktreePath != "" || upd.Branch != prep.Branch, "expected worktreePath cleared and branch preserved in state update: %+v", upd)
	if _, err := os.Stat(prep.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("temporary worktree dir should have been removed")
	}
	if _, err := os.Stat(filepath.Join(repo, "oauth.go")); !os.IsNotExist(err) {
		t.Fatal("main repo root must NOT be modified by default branch delivery")
	}
	if got, err := RunGit(ctx, repo, nil, "show", prep.Branch+":oauth.go"); err != nil || got != "package auth" {
		t.Fatalf("expected oauth.go committed on preserved branch %s, got %q err=%v", prep.Branch, got, err)
	}
}
func TestEnsureTargetWorktreeAutoBranchAndWorkerLand(t *testing.T) {
	t.Parallel()
	ctx, repo, stateDir, locker := context.Background(), initTestRepo(t, map[string][]byte{"app.go": []byte("package app\n")}), t.TempDir(), NewLocker()
	tgt, err := EnsureTargetWorktree(ctx, locker, EnsureTargetRequest{StateDir: stateDir, RepoDir: repo, RippleID: "rpl_99887766", TitleOrGoal: "Add Dark Mode Theme", AutoBranch: true})
	tbFailIf(t, err != nil, "EnsureTargetWorktree: %v", err)
	tbFailIf(t, !strings.HasPrefix(tgt.TargetBranch, "pebble/add-dark-mode-theme-") || tgt.TargetWorktreePath == "", "unexpected target result: %+v", tgt)
	prep, err := Prepare(ctx, locker, PrepareRequest{TaskID: "tsk_worker_1", StateDir: stateDir, BaseDir: repo, Isolation: IsolationWorktree, RippleID: "rpl_99887766", Alias: "ui"})
	tbFailIf(t, err != nil, "Prepare worker: %v", err)
	tbMust(t, os.WriteFile(filepath.Join(prep.WorktreePath, "theme.go"), []byte("package app\nconst Dark = true\n"), 0o644))
	landRes, _, err := Land(ctx, locker, LandRequest{TaskID: "tsk_worker_1", StateDir: stateDir, Isolation: IsolationWorktree, Workdir: repo, WorktreePath: prep.WorktreePath, Branch: prep.Branch, BaseRef: prep.BaseRef, TargetDir: tgt.TargetWorktreePath, CommitMessage: "ripple: land @ui", RemoveWorktree: true})
	tbFailIf(t, err != nil, "Land to target worktree: %v", err)
	tbFailIf(t, !landRes.Landed || !landRes.RemovedWorktree || landRes.TargetBranch != tgt.TargetBranch || landRes.CommitSHA == "", "unexpected target land result: %+v", landRes)
	tbMustf(t, CleanupTargetWorktree(ctx, locker, CleanupTargetRequest{StateDir: stateDir, RepoRoot: repo, TargetWorktreePath: tgt.TargetWorktreePath, TargetBranch: tgt.TargetBranch, DeleteBranch: false}), "CleanupTargetWorktree: %v")
	if _, err := os.Stat(filepath.Join(repo, "theme.go")); !os.IsNotExist(err) {
		t.Fatal("main repo root must remain untouched")
	}
	if got, err := RunGit(ctx, repo, nil, "show", tgt.TargetBranch+":theme.go"); err != nil || !strings.Contains(got, "Dark = true") {
		t.Fatalf("expected theme.go committed on %s, got %q err=%v", tgt.TargetBranch, got, err)
	}
}

func TestEnsureTargetWorktreeIdempotentAndRejectsDifferentCheckout(t *testing.T) {
	t.Parallel()
	ctx, repo, stateDir, locker := context.Background(), initTestRepo(t, nil), t.TempDir(), NewLocker()
	first, err := EnsureTargetWorktree(ctx, locker, EnsureTargetRequest{StateDir: stateDir, RepoDir: repo, RippleID: "rpl_idem_1", TargetBranch: "feat/remote-idem"})
	tbFailIf(t, err != nil || !first.CreatedBranch || first.TargetWorktreePath == "", "first EnsureTargetWorktree failed: res=%+v err=%v", first, err)

	second, err := EnsureTargetWorktree(ctx, locker, EnsureTargetRequest{StateDir: stateDir, RepoDir: repo, RippleID: "rpl_idem_1", TargetBranch: "feat/remote-idem"})
	tbFailIf(t, err != nil || second.CreatedBranch || EvalCleanPath(second.TargetWorktreePath) != EvalCleanPath(first.TargetWorktreePath), "idempotent EnsureTargetWorktree failed: res=%+v err=%v", second, err)

	if _, err := EnsureTargetWorktree(ctx, locker, EnsureTargetRequest{StateDir: stateDir, RepoDir: repo, RippleID: "rpl_other_2", TargetBranch: "feat/remote-idem"}); err == nil || !strings.Contains(err.Error(), "already checked out at") {
		t.Fatalf("expected conflict when targetBranch is checked out at a different ripple worktree, got %v", err)
	}
	tbMustf(t, CleanupTargetWorktree(ctx, locker, CleanupTargetRequest{StateDir: stateDir, RepoRoot: repo, TargetWorktreePath: first.TargetWorktreePath, TargetBranch: first.TargetBranch, DeleteBranch: false}), "CleanupTargetWorktree: %v")
}
