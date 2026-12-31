package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runMatTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=WTTest", "GIT_AUTHOR_EMAIL=wt@example.com", "GIT_COMMITTER_NAME=WTTest", "GIT_COMMITTER_EMAIL=wt@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestMaterializeSyncedWorktreeRestoresCommitsAndUncommittedChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runMatTestGit(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "keep.txt"), []byte("base keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "drop.txt"), []byte("will delete\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runMatTestGit(t, repo, "add", ".")
	runMatTestGit(t, repo, "commit", "-m", "initial")
	baseSHA := runMatTestGit(t, repo, "rev-parse", "HEAD")

	// Simulate synced branch commit + uncommitted WIP commit fetched into this repo.
	runMatTestGit(t, repo, "checkout", "-b", "pebble/synced-feat")
	if err := os.WriteFile(filepath.Join(repo, "committed.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runMatTestGit(t, repo, "add", "committed.go")
	runMatTestGit(t, repo, "commit", "-m", "task commit 1")
	headSHA := runMatTestGit(t, repo, "rev-parse", "HEAD")

	// Build a WIP commit on top of headSHA with added, modified, and deleted files.
	if err := os.WriteFile(filepath.Join(repo, "keep.txt"), []byte("modified uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new_uncommitted.go"), []byte("package demo\n// wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "drop.txt")); err != nil {
		t.Fatal(err)
	}
	snapSHA, err := SnapshotWorkingTreeRef(ctx, repo, "refs/remotes/pebble/host-a/wip/pebble/synced-feat", headSHA, "pebble wip snapshot")
	if err != nil {
		t.Fatalf("SnapshotWorkingTreeRef: %v", err)
	}

	// Return main repo back to clean main branch (as a surviving host would be).
	runMatTestGit(t, repo, "reset", "--hard", headSHA)
	runMatTestGit(t, repo, "clean", "-ffd")
	runMatTestGit(t, repo, "checkout", "main")
	runMatTestGit(t, repo, "branch", "-D", "pebble/synced-feat")

	stateDir := filepath.Join(tmp, "state")
	locker := NewLocker()
	res, err := MaterializeSyncedWorktree(ctx, locker, MaterializeSyncedRequest{
		TaskID:      "tsk_takeover_1",
		StateDir:    stateDir,
		BaseDir:     repo,
		Branch:      "pebble/synced-feat",
		BaseSHA:     baseSHA,
		HeadSHA:     headSHA,
		SnapshotSHA: snapSHA,
	})
	if err != nil {
		t.Fatalf("MaterializeSyncedWorktree: %v", err)
	}
	if !res.RestoredDirtyWT {
		t.Fatalf("expected RestoredDirtyWT=true, got %+v", res)
	}
	if res.Branch != "pebble/synced-feat" {
		t.Fatalf("expected branch pebble/synced-feat, got %q", res.Branch)
	}
	if gotHead := runMatTestGit(t, res.WorktreePath, "rev-parse", "HEAD"); gotHead != headSHA {
		t.Fatalf("expected worktree HEAD=%s, got %s", headSHA, gotHead)
	}
	if gotBase := runMatTestGit(t, res.WorktreePath, "rev-parse", res.BaseRef); gotBase != baseSHA {
		t.Fatalf("expected BaseRef=%s, got %s", baseSHA, gotBase)
	}
	if raw, err := os.ReadFile(filepath.Join(res.WorktreePath, "committed.go")); err != nil || string(raw) != "package demo\n" {
		t.Fatalf("missing committed.go: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(res.WorktreePath, "keep.txt")); err != nil || string(raw) != "modified uncommitted\n" {
		t.Fatalf("keep.txt mismatch: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(res.WorktreePath, "new_uncommitted.go")); err != nil || !strings.Contains(string(raw), "// wip") {
		t.Fatalf("new_uncommitted.go mismatch: %q err=%v", string(raw), err)
	}
	if _, err := os.Stat(filepath.Join(res.WorktreePath, "drop.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected drop.txt deleted in materialized worktree, stat err=%v", err)
	}

	// Diff from BaseRef must report all 4 changes (committed + uncommitted add/mod/del).
	diff, err := Diff(ctx, DiffRequest{
		TaskID:       "tsk_takeover_1",
		Isolation:    IsolationWorktree,
		Workdir:      repo,
		WorktreePath: res.WorktreePath,
		Branch:       res.Branch,
		BaseRef:      res.BaseRef,
	})
	if err != nil {
		t.Fatalf("Diff after materialize: %v", err)
	}
	byPath := make(map[string]string, len(diff.Files))
	for _, f := range diff.Files {
		byPath[f.Path] = f.Status
	}
	for path, want := range map[string]string{
		"committed.go":       "A",
		"new_uncommitted.go": "A",
		"keep.txt":           "M",
		"drop.txt":           "D",
	} {
		if byPath[path] != want {
			t.Fatalf("expected %s status %q in diff, got %+v", path, want, byPath)
		}
	}

	// Materializing a second task requesting the already-checked-out branch must not collide.
	res2, err := MaterializeSyncedWorktree(ctx, locker, MaterializeSyncedRequest{
		TaskID:      "tsk_takeover_2",
		StateDir:    stateDir,
		BaseDir:     repo,
		Branch:      "pebble/synced-feat",
		BaseSHA:     baseSHA,
		HeadSHA:     headSHA,
		SnapshotSHA: snapSHA,
	})
	if err != nil {
		t.Fatalf("second MaterializeSyncedWorktree on checked-out branch failed: %v", err)
	}
	if res2.Branch == res.Branch {
		t.Fatalf("expected collision-free takeover branch, got duplicate %q", res2.Branch)
	}
}
