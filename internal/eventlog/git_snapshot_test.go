package eventlog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func initTestGitRepo(t *testing.T, dir string) string {
	t.Helper()
	ctx := context.Background()
	env := sanitizeGitEnv(
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	if _, err := runGit(ctx, dir, env, nil, "init", "--quiet"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log\nbuild/\n"), 0o644); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatalf("write tracked.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "to_delete.txt"), []byte("remove me\n"), 0o644); err != nil {
		t.Fatalf("write to_delete.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "staged.txt"), []byte("initial\n"), 0o644); err != nil {
		t.Fatalf("write staged.txt: %v", err)
	}
	if _, err := runGit(ctx, dir, env, nil, "add", "-A"); err != nil {
		t.Fatalf("git add: %v", err)
	}
	if _, err := runGit(ctx, dir, env, nil, "commit", "--no-verify", "-m", "chore: initial commit"); err != nil {
		t.Fatalf("git commit: %v", err)
	}
	head, err := runGit(ctx, dir, env, nil, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}
	return head
}

func fileSHA256(t *testing.T, path string) [32]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return sha256.Sum256(raw)
}

func TestAnonymousGitSnapshotDoesNotDirtyHeadOrIndexAndRestoresLosslessly(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	headBefore := initTestGitRepo(t, repoDir)

	// Make a rich mix of workspace modifications:
	// 1. Staged change in real index (must stay staged in real index after snapshot!)
	if err := os.WriteFile(filepath.Join(repoDir, "staged.txt"), []byte("staged-v2\n"), 0o644); err != nil {
		t.Fatalf("write staged.txt: %v", err)
	}
	if _, err := runGit(ctx, repoDir, nil, nil, "add", "staged.txt"); err != nil {
		t.Fatalf("git add staged.txt: %v", err)
	}
	// Plus an unstaged working-tree edit on top of staged.txt!
	if err := os.WriteFile(filepath.Join(repoDir, "staged.txt"), []byte("working-tree-v3\n"), 0o644); err != nil {
		t.Fatalf("write staged.txt v3: %v", err)
	}
	// 2. Unstaged modification of tracked file.
	if err := os.WriteFile(filepath.Join(repoDir, "tracked.txt"), []byte("v2-modified\n"), 0o644); err != nil {
		t.Fatalf("write tracked.txt: %v", err)
	}
	// 3. Deleted tracked file.
	if err := os.Remove(filepath.Join(repoDir, "to_delete.txt")); err != nil {
		t.Fatalf("remove to_delete.txt: %v", err)
	}
	// 4. Untracked file in nested directory + executable script.
	if err := os.MkdirAll(filepath.Join(repoDir, "sub", "nested"), 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "sub", "nested", "new.go"), []byte("package nested\n"), 0o644); err != nil {
		t.Fatalf("write new.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "run.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatalf("write run.sh: %v", err)
	}
	// 5. Gitignored files (must NOT be included in snapshot).
	if err := os.WriteFile(filepath.Join(repoDir, "debug.log"), []byte("secret log\n"), 0o644); err != nil {
		t.Fatalf("write debug.log: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "build"), 0o755); err != nil {
		t.Fatalf("mkdir build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "build", "artifact.bin"), []byte{1, 2, 3}, 0o644); err != nil {
		t.Fatalf("write build artifact: %v", err)
	}

	indexPath := filepath.Join(repoDir, ".git", "index")
	indexHashBefore := fileSHA256(t, indexPath)
	statusBefore, err := runGit(ctx, repoDir, nil, nil, "status", "--porcelain")
	if err != nil {
		t.Fatalf("status before: %v", err)
	}
	refsBefore, err := runGit(ctx, repoDir, nil, nil, "show-ref")
	if err != nil {
		t.Fatalf("show-ref before: %v", err)
	}

	snap, err := CreateGitSnapshot(ctx, repoDir, "sync checkpoint")
	if err != nil {
		t.Fatalf("CreateGitSnapshot: %v", err)
	}
	if snap.CommitSHA == "" || snap.CommitSHA == headBefore {
		t.Fatalf("expected new anonymous commit SHA, got %+v", snap)
	}
	if snap.ParentSHA != headBefore || snap.RootCommit != headBefore {
		t.Fatalf("unexpected parent/root: got %+v, want %s", snap, headBefore)
	}

	// Verify ZERO mutation to HEAD, refs, status, or real .git/index!
	headAfter, _ := runGit(ctx, repoDir, nil, nil, "rev-parse", "HEAD")
	if headAfter != headBefore {
		t.Fatalf("HEAD mutated: before=%s after=%s", headBefore, headAfter)
	}
	indexHashAfter := fileSHA256(t, indexPath)
	if indexHashAfter != indexHashBefore {
		t.Fatal("real .git/index was modified by CreateGitSnapshot")
	}
	statusAfter, _ := runGit(ctx, repoDir, nil, nil, "status", "--porcelain")
	if statusAfter != statusBefore {
		t.Fatalf("git status mutated:\nbefore:\n%s\nafter:\n%s", statusBefore, statusAfter)
	}
	refsAfter, _ := runGit(ctx, repoDir, nil, nil, "show-ref")
	if refsAfter != refsBefore {
		t.Fatalf("git refs mutated:\nbefore:\n%s\nafter:\n%s", refsBefore, refsAfter)
	}

	// Export full pack and restore into a brand new directory.
	var fullPack bytes.Buffer
	if err := ExportGitPack(ctx, repoDir, snap.CommitSHA, "", &fullPack); err != nil {
		t.Fatalf("ExportGitPack full: %v", err)
	}
	// Verify ExportGitPack also did not mutate refs.
	refsAfterPack, _ := runGit(ctx, repoDir, nil, nil, "show-ref")
	if refsAfterPack != refsBefore {
		t.Fatalf("ExportGitPack mutated refs")
	}

	restoreDir := filepath.Join(t.TempDir(), "restored")
	restoredSnap, err := RestoreGitPackToDir(ctx, &fullPack, restoreDir)
	if err != nil {
		t.Fatalf("RestoreGitPackToDir: %v", err)
	}
	if restoredSnap.CommitSHA != snap.CommitSHA || restoredSnap.RootCommit != headBefore {
		t.Fatalf("unexpected restored snapshot metadata: %+v", restoredSnap)
	}

	assertFileContent := func(dir, rel, want string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if string(raw) != want {
			t.Fatalf("%s content = %q, want %q", rel, string(raw), want)
		}
	}
	assertFileContent(restoreDir, "tracked.txt", "v2-modified\n")
	assertFileContent(restoreDir, "staged.txt", "working-tree-v3\n")
	assertFileContent(restoreDir, filepath.Join("sub", "nested", "new.go"), "package nested\n")
	assertFileContent(restoreDir, "run.sh", "#!/bin/sh\necho ok\n")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(restoreDir, "run.sh"))
		if err != nil || info.Mode()&0o111 == 0 {
			t.Fatalf("expected executable bit preserved on run.sh, mode=%v err=%v", info.Mode(), err)
		}
	}
	for _, absent := range []string{"to_delete.txt", "debug.log", filepath.Join("build", "artifact.bin")} {
		if _, err := os.Stat(filepath.Join(restoreDir, absent)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be absent in restored snapshot, stat err=%v", absent, err)
		}
	}

	// Test incremental pack restore into an isolated worktree of a clone that only has headBefore.
	cloneDir := filepath.Join(t.TempDir(), "clone")
	if _, err := runGit(ctx, filepath.Dir(cloneDir), nil, nil, "clone", "--quiet", repoDir, cloneDir); err != nil {
		t.Fatalf("git clone: %v", err)
	}
	cloneHeadBefore, _ := runGit(ctx, cloneDir, nil, nil, "rev-parse", "HEAD")
	cloneIdxBefore := fileSHA256(t, filepath.Join(cloneDir, ".git", "index"))

	var incPack bytes.Buffer
	if err := ExportGitPack(ctx, repoDir, snap.CommitSHA, headBefore, &incPack); err != nil {
		t.Fatalf("ExportGitPack incremental: %v", err)
	}

	wtDir := filepath.Join(t.TempDir(), "wt-snap")
	wtSnap, err := RestoreGitPackToWorktree(ctx, cloneDir, &incPack, wtDir)
	if err != nil {
		t.Fatalf("RestoreGitPackToWorktree: %v", err)
	}
	if wtSnap.CommitSHA != snap.CommitSHA {
		t.Fatalf("worktree commit mismatch: got %s want %s", wtSnap.CommitSHA, snap.CommitSHA)
	}
	assertFileContent(wtDir, "tracked.txt", "v2-modified\n")
	assertFileContent(wtDir, filepath.Join("sub", "nested", "new.go"), "package nested\n")

	// Clone repo's own HEAD and index must remain untouched!
	cloneHeadAfter, _ := runGit(ctx, cloneDir, nil, nil, "rev-parse", "HEAD")
	cloneIdxAfter := fileSHA256(t, filepath.Join(cloneDir, ".git", "index"))
	if cloneHeadAfter != cloneHeadBefore || cloneIdxAfter != cloneIdxBefore {
		t.Fatal("RestoreGitPackToWorktree mutated target repo HEAD or index")
	}
}

func TestAnonymousGitSnapshotUnbornHead(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	if _, err := runGit(ctx, repoDir, nil, nil, "init", "--quiet"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "hello.txt"), []byte("unborn\n"), 0o644); err != nil {
		t.Fatalf("write hello.txt: %v", err)
	}

	snap, err := CreateGitSnapshot(ctx, repoDir, "unborn snapshot")
	if err != nil {
		t.Fatalf("CreateGitSnapshot unborn: %v", err)
	}
	if snap.ParentSHA != "" || snap.CommitSHA == "" || snap.RootCommit != snap.CommitSHA {
		t.Fatalf("unexpected unborn snapshot: %+v", snap)
	}

	var pack bytes.Buffer
	if err := ExportGitPack(ctx, repoDir, snap.CommitSHA, "", &pack); err != nil {
		t.Fatalf("ExportGitPack unborn: %v", err)
	}
	target := filepath.Join(t.TempDir(), "restored-unborn")
	if _, err := RestoreGitPackToDir(ctx, &pack, target); err != nil {
		t.Fatalf("RestoreGitPackToDir unborn: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(target, "hello.txt"))
	if err != nil || string(got) != "unborn\n" {
		t.Fatalf("restored unborn file mismatch: got %q err=%v", string(got), err)
	}
}

func TestRestoreGitPackBlocksPostCheckoutHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell hook test")
	}
	ctx := context.Background()
	srcRepo := t.TempDir()
	baseSHA := initTestGitRepo(t, srcRepo)

	if err := os.WriteFile(filepath.Join(srcRepo, "feature.txt"), []byte("hook-safety\n"), 0o644); err != nil {
		t.Fatalf("write feature.txt: %v", err)
	}
	snap, err := CreateGitSnapshot(ctx, srcRepo, "snapshot with feature")
	if err != nil {
		t.Fatalf("CreateGitSnapshot: %v", err)
	}

	var fullPack bytes.Buffer
	if err := ExportGitPack(ctx, srcRepo, snap.CommitSHA, "", &fullPack); err != nil {
		t.Fatalf("ExportGitPack full: %v", err)
	}
	var incPack bytes.Buffer
	if err := ExportGitPack(ctx, srcRepo, snap.CommitSHA, baseSHA, &incPack); err != nil {
		t.Fatalf("ExportGitPack incremental: %v", err)
	}

	installPostCheckoutHook := func(repoDir, markerPath string) {
		t.Helper()
		hookDir := filepath.Join(repoDir, ".git", "hooks")
		if err := os.MkdirAll(hookDir, 0o755); err != nil {
			t.Fatalf("mkdir hooks: %v", err)
		}
		script := "#!/bin/sh\necho pwned > " + markerPath + "\n"
		if err := os.WriteFile(filepath.Join(hookDir, "post-checkout"), []byte(script), 0o755); err != nil {
			t.Fatalf("write post-checkout hook: %v", err)
		}
	}

	// 1. RestoreGitPackToDir into an existing repo with an executable post-checkout hook.
	dirTarget := t.TempDir()
	if _, err := runGit(ctx, dirTarget, nil, nil, "init", "--quiet"); err != nil {
		t.Fatalf("git init dirTarget: %v", err)
	}
	markerDir := filepath.Join(t.TempDir(), "dir-hook-ran")
	installPostCheckoutHook(dirTarget, markerDir)

	if _, err := RestoreGitPackToDir(ctx, bytes.NewReader(fullPack.Bytes()), dirTarget); err != nil {
		t.Fatalf("RestoreGitPackToDir: %v", err)
	}
	if _, err := os.Stat(markerDir); !os.IsNotExist(err) {
		t.Fatal("post-checkout hook executed during RestoreGitPackToDir")
	}

	// 2. RestoreGitPackToWorktree into a cloned repo with an executable post-checkout hook.
	cloneRepo := filepath.Join(t.TempDir(), "clone")
	if _, err := runGit(ctx, filepath.Dir(cloneRepo), nil, nil, "clone", "--quiet", srcRepo, cloneRepo); err != nil {
		t.Fatalf("git clone: %v", err)
	}
	markerWT := filepath.Join(t.TempDir(), "wt-hook-ran")
	installPostCheckoutHook(cloneRepo, markerWT)

	wtTarget := filepath.Join(t.TempDir(), "wt-out")
	if _, err := RestoreGitPackToWorktree(ctx, cloneRepo, bytes.NewReader(incPack.Bytes()), wtTarget); err != nil {
		t.Fatalf("RestoreGitPackToWorktree: %v", err)
	}
	if _, err := os.Stat(markerWT); !os.IsNotExist(err) {
		t.Fatal("post-checkout hook executed during RestoreGitPackToWorktree")
	}
}
