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
	repo := t.TempDir()
	ctx := context.Background()
	if _, err := RunGit(ctx, repo, nil, "init", "-b", "main"); err != nil {
		if _, err2 := RunGit(ctx, repo, nil, "init"); err2 != nil {
			t.Fatal(err2)
		}
	}
	if _, err := RunGit(ctx, repo, nil, "config", "user.name", "Test User"); err != nil {
		t.Fatal(err)
	}
	if _, err := RunGit(ctx, repo, nil, "config", "user.email", "test@example.com"); err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		files = map[string][]byte{"README.md": []byte("hello\n")}
	}
	for rel, content := range files {
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RunGit(ctx, repo, nil, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := RunGit(ctx, repo, nil, "-c", "commit.gpgsign=false", "commit", "-m", "chore: initial"); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestPrepareAutoWorktreeReadableBranchCleanHeadAndKeepBranchLand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t, map[string][]byte{"README.md": []byte("base\n")})
	// Dirty uncommitted file in main repo must NOT be copied when IncludeDirty=false (default).
	if err := os.WriteFile(filepath.Join(repo, "wip.txt"), []byte("user wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	locker := NewLocker()

	prep, err := Prepare(ctx, locker, PrepareRequest{
		TaskID:       "tsk_12345678abcd",
		StateDir:     stateDir,
		BaseDir:      repo,
		AutoWorktree: true,
		Title:        "Fix OAuth Login Flow",
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if prep.Isolation != IsolationWorktree {
		t.Fatalf("expected auto isolation=worktree, got %q", prep.Isolation)
	}
	if !strings.HasPrefix(prep.Branch, "pebble/fix-oauth-login-flow-") {
		t.Fatalf("expected readable pebble/<slug> branch, got %q", prep.Branch)
	}
	if _, err := os.Stat(filepath.Join(prep.WorktreePath, "wip.txt")); !os.IsNotExist(err) {
		t.Fatal("expected clean HEAD worktree without user's uncommitted wip.txt")
	}

	// Worker makes edits inside isolated worktree.
	if err := os.WriteFile(filepath.Join(prep.WorktreePath, "oauth.go"), []byte("package auth\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	diff, err := Diff(ctx, DiffRequest{
		TaskID:       "tsk_12345678abcd",
		Isolation:    prep.Isolation,
		Workdir:      repo,
		WorktreePath: prep.WorktreePath,
		Branch:       prep.Branch,
		BaseRef:      prep.BaseRef,
	})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "oauth.go" {
		t.Fatalf("unexpected diff files: %+v", diff.Files)
	}

	// Default standalone Land commits onto the new branch, removes temporary worktree, keeps branch, and leaves main repo untouched!
	landRes, upd, err := Land(ctx, locker, LandRequest{
		TaskID:         "tsk_12345678abcd",
		StateDir:       stateDir,
		Isolation:      prep.Isolation,
		Workdir:        repo,
		WorktreePath:   prep.WorktreePath,
		Branch:         prep.Branch,
		BaseRef:        prep.BaseRef,
		CommitMessage:  "feat(auth): fix oauth login flow",
		RemoveWorktree: true,
	})
	if err != nil {
		t.Fatalf("Land: %v", err)
	}
	if !landRes.Landed || !landRes.RemovedWorktree || !landRes.PreservedBranch || landRes.TargetBranch != prep.Branch || landRes.CommitSHA == "" {
		t.Fatalf("unexpected keep-branch land result: %+v", landRes)
	}
	if upd.WorktreePath != "" || upd.Branch != prep.Branch {
		t.Fatalf("expected worktreePath cleared and branch preserved in state update: %+v", upd)
	}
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
	ctx := context.Background()
	repo := initTestRepo(t, map[string][]byte{"app.go": []byte("package app\n")})
	stateDir := t.TempDir()
	locker := NewLocker()

	tgt, err := EnsureTargetWorktree(ctx, locker, EnsureTargetRequest{
		StateDir:    stateDir,
		RepoDir:     repo,
		RippleID:    "rpl_99887766",
		TitleOrGoal: "Add Dark Mode Theme",
		AutoBranch:  true,
	})
	if err != nil {
		t.Fatalf("EnsureTargetWorktree: %v", err)
	}
	if !strings.HasPrefix(tgt.TargetBranch, "pebble/add-dark-mode-theme-") || tgt.TargetWorktreePath == "" {
		t.Fatalf("unexpected target result: %+v", tgt)
	}

	prep, err := Prepare(ctx, locker, PrepareRequest{
		TaskID:    "tsk_worker_1",
		StateDir:  stateDir,
		BaseDir:   repo,
		Isolation: IsolationWorktree,
		RippleID:  "rpl_99887766",
		Alias:     "ui",
	})
	if err != nil {
		t.Fatalf("Prepare worker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(prep.WorktreePath, "theme.go"), []byte("package app\nconst Dark = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	landRes, _, err := Land(ctx, locker, LandRequest{
		TaskID:         "tsk_worker_1",
		StateDir:       stateDir,
		Isolation:      IsolationWorktree,
		Workdir:        repo,
		WorktreePath:   prep.WorktreePath,
		Branch:         prep.Branch,
		BaseRef:        prep.BaseRef,
		TargetDir:      tgt.TargetWorktreePath,
		CommitMessage:  "ripple: land @ui",
		RemoveWorktree: true,
	})
	if err != nil {
		t.Fatalf("Land to target worktree: %v", err)
	}
	if !landRes.Landed || !landRes.RemovedWorktree || landRes.TargetBranch != tgt.TargetBranch || landRes.CommitSHA == "" {
		t.Fatalf("unexpected target land result: %+v", landRes)
	}

	if err := CleanupTargetWorktree(ctx, locker, CleanupTargetRequest{
		StateDir:           stateDir,
		RepoRoot:           repo,
		TargetWorktreePath: tgt.TargetWorktreePath,
		TargetBranch:       tgt.TargetBranch,
		DeleteBranch:       false,
	}); err != nil {
		t.Fatalf("CleanupTargetWorktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "theme.go")); !os.IsNotExist(err) {
		t.Fatal("main repo root must remain untouched")
	}
	if got, err := RunGit(ctx, repo, nil, "show", tgt.TargetBranch+":theme.go"); err != nil || !strings.Contains(got, "Dark = true") {
		t.Fatalf("expected theme.go committed on %s, got %q err=%v", tgt.TargetBranch, got, err)
	}
}
