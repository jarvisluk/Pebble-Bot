package eventlog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func initTestGitRepo(t *testing.T, dir string) string {
	t.Helper()
	ctx, env := context.Background(), sanitizeGitEnv("GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=tester@example.com", "GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=tester@example.com")
	tbMustf(t, tbDrop1(runGit(ctx, dir, env, nil, "init", "--quiet")), "git init: %v")
	tbMustf(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log\nbuild/\n"), 0o644), "write .gitignore: %v")
	tbMustf(t, os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("v1\n"), 0o644), "write tracked.txt: %v")
	tbMustf(t, os.WriteFile(filepath.Join(dir, "to_delete.txt"), []byte("remove me\n"), 0o644), "write to_delete.txt: %v")
	tbMustf(t, os.WriteFile(filepath.Join(dir, "staged.txt"), []byte("initial\n"), 0o644), "write staged.txt: %v")
	tbMustf(t, tbDrop1(runGit(ctx, dir, env, nil, "add", "-A")), "git add: %v")
	tbMustf(t, tbDrop1(runGit(ctx, dir, env, nil, "commit", "--no-verify", "-m", "chore: initial commit")), "git commit: %v")
	head := tbVal(runGit(ctx, dir, env, nil, "rev-parse", "HEAD"))(t, "rev-parse HEAD: %v")
	return head
}
func fileSHA256(t *testing.T, path string) [32]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	tbFailIf(t, err != nil, "read %s: %v", path, err)
	return sha256.Sum256(raw)
}
func TestAnonymousGitSnapshotDoesNotDirtyHeadOrIndexAndRestoresLosslessly(t *testing.T) {
	t.Parallel()
	ctx, repoDir := context.Background(), t.TempDir()
	headBefore := initTestGitRepo(t, repoDir)
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "staged.txt"), []byte("staged-v2\n"), 0o644), "write staged.txt: %v")
	tbMustf(t, tbDrop1(runGit(ctx, repoDir, nil, nil, "add", "staged.txt")), "git add staged.txt: %v")
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "staged.txt"), []byte("working-tree-v3\n"), 0o644), "write staged.txt v3: %v")
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "tracked.txt"), []byte("v2-modified\n"), 0o644), "write tracked.txt: %v")
	tbMustf(t, os.Remove(filepath.Join(repoDir, "to_delete.txt")), "remove to_delete.txt: %v")
	tbMustf(t, os.MkdirAll(filepath.Join(repoDir, "sub", "nested"), 0o755), "mkdir nested: %v")
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "sub", "nested", "new.go"), []byte("package nested\n"), 0o644), "write new.go: %v")
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "run.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755), "write run.sh: %v")
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "debug.log"), []byte("secret log\n"), 0o644), "write debug.log: %v")
	tbMustf(t, os.MkdirAll(filepath.Join(repoDir, "build"), 0o755), "mkdir build: %v")
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "build", "artifact.bin"), []byte{1, 2, 3}, 0o644), "write build artifact: %v")
	indexPath := filepath.Join(repoDir, ".git", "index")
	indexHashBefore := fileSHA256(t, indexPath)
	statusBefore, err := runGit(ctx, repoDir, nil, nil, "status", "--porcelain")
	tbFailIf(t, err != nil, "status before: %v", err)
	refsBefore, err := runGit(ctx, repoDir, nil, nil, "show-ref")
	tbFailIf(t, err != nil, "show-ref before: %v", err)
	snap, err := CreateGitSnapshot(ctx, repoDir, "sync checkpoint")
	tbFailIf(t, err != nil, "CreateGitSnapshot: %v", err)
	tbFailIf(t, snap.CommitSHA == "" || snap.CommitSHA == headBefore, "expected new anonymous commit SHA, got %+v", snap)
	tbFailIf(t, snap.ParentSHA != headBefore || snap.RootCommit != headBefore, "unexpected parent/root: got %+v, want %s", snap, headBefore)
	headAfter, _ := runGit(ctx, repoDir, nil, nil, "rev-parse", "HEAD")
	tbFailIf(t, headAfter != headBefore, "HEAD mutated: before=%s after=%s", headBefore, headAfter)
	indexHashAfter := fileSHA256(t, indexPath)
	tbFailNowIf(t, indexHashAfter != indexHashBefore, "real .git/index was modified by CreateGitSnapshot")
	statusAfter, _ := runGit(ctx, repoDir, nil, nil, "status", "--porcelain")
	tbFailIf(t, statusAfter != statusBefore, "git status mutated:\nbefore:\n%s\nafter:\n%s", statusBefore, statusAfter)
	refsAfter, _ := runGit(ctx, repoDir, nil, nil, "show-ref")
	tbFailIf(t, refsAfter != refsBefore, "git refs mutated:\nbefore:\n%s\nafter:\n%s", refsBefore, refsAfter)
	var fullPack bytes.Buffer
	tbMustf(t, ExportGitPack(ctx, repoDir, snap.CommitSHA, "", &fullPack), "ExportGitPack full: %v")
	refsAfterPack, _ := runGit(ctx, repoDir, nil, nil, "show-ref")
	tbFailIf(t, refsAfterPack != refsBefore, "ExportGitPack mutated refs")
	restoreDir := filepath.Join(t.TempDir(), "restored")
	restoredSnap, err := RestoreGitPackToDir(ctx, &fullPack, restoreDir)
	tbFailIf(t, err != nil, "RestoreGitPackToDir: %v", err)
	tbFailIf(t, restoredSnap.CommitSHA != snap.CommitSHA || restoredSnap.RootCommit != headBefore, "unexpected restored snapshot metadata: %+v", restoredSnap)
	assertFileContent := func(dir, rel, want string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, rel))
		tbFailIf(t, err != nil, "read %s: %v", rel, err)
		tbFailIf(t, string(raw) != want, "%s content = %q, want %q", rel, string(raw), want)
	}
	assertFileContent(restoreDir, "tracked.txt", "v2-modified\n")
	assertFileContent(restoreDir, "staged.txt", "working-tree-v3\n")
	assertFileContent(restoreDir, filepath.Join("sub", "nested", "new.go"), "package nested\n")
	assertFileContent(restoreDir, "run.sh", "#!/bin/sh\necho ok\n")
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(restoreDir, "run.sh")); err != nil || info.Mode()&0o111 == 0 {
			t.Fatalf("expected executable bit preserved on run.sh, mode=%v err=%v", info.Mode(), err)
		}
	}
	for _, absent := range []string{"to_delete.txt", "debug.log", filepath.Join("build", "artifact.bin")} {
		if _, err := os.Stat(filepath.Join(restoreDir, absent)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be absent in restored snapshot, stat err=%v", absent, err)
		}
	}
	cloneDir := filepath.Join(t.TempDir(), "clone")
	tbMustf(t, tbDrop1(runGit(ctx, filepath.Dir(cloneDir), nil, nil, "clone", "--quiet", repoDir, cloneDir)), "git clone: %v")
	cloneHeadBefore, _ := runGit(ctx, cloneDir, nil, nil, "rev-parse", "HEAD")
	cloneIdxBefore := fileSHA256(t, filepath.Join(cloneDir, ".git", "index"))
	var incPack bytes.Buffer
	tbMustf(t, ExportGitPack(ctx, repoDir, snap.CommitSHA, headBefore, &incPack), "ExportGitPack incremental: %v")
	wtDir := filepath.Join(t.TempDir(), "wt-snap")
	wtSnap := tbVal(RestoreGitPackToWorktree(ctx, cloneDir, &incPack, wtDir))(t, "RestoreGitPackToWorktree: %v")
	tbFailIf(t, wtSnap.CommitSHA != snap.CommitSHA, "worktree commit mismatch: got %s want %s", wtSnap.CommitSHA, snap.CommitSHA)
	assertFileContent(wtDir, "tracked.txt", "v2-modified\n")
	assertFileContent(wtDir, filepath.Join("sub", "nested", "new.go"), "package nested\n")
	cloneHeadAfter, _ := runGit(ctx, cloneDir, nil, nil, "rev-parse", "HEAD")
	cloneIdxAfter := fileSHA256(t, filepath.Join(cloneDir, ".git", "index"))
	tbFailNowIf(t, cloneHeadAfter != cloneHeadBefore || cloneIdxAfter != cloneIdxBefore, "RestoreGitPackToWorktree mutated target repo HEAD or index")
}
func TestAnonymousGitSnapshotUnbornHead(t *testing.T) {
	t.Parallel()
	ctx, repoDir := context.Background(), t.TempDir()
	tbMustf(t, tbDrop1(runGit(ctx, repoDir, nil, nil, "init", "--quiet")), "git init: %v")
	tbMustf(t, os.WriteFile(filepath.Join(repoDir, "hello.txt"), []byte("unborn\n"), 0o644), "write hello.txt: %v")
	snap, err := CreateGitSnapshot(ctx, repoDir, "unborn snapshot")
	tbFailIf(t, err != nil, "CreateGitSnapshot unborn: %v", err)
	tbFailIf(t, snap.ParentSHA != "" || snap.CommitSHA == "" || snap.RootCommit != snap.CommitSHA, "unexpected unborn snapshot: %+v", snap)
	var pack bytes.Buffer
	tbMustf(t, ExportGitPack(ctx, repoDir, snap.CommitSHA, "", &pack), "ExportGitPack unborn: %v")
	target := filepath.Join(t.TempDir(), "restored-unborn")
	tbMustf(t, tbDrop1(RestoreGitPackToDir(ctx, &pack, target)), "RestoreGitPackToDir unborn: %v")
	got, err := os.ReadFile(filepath.Join(target, "hello.txt"))
	tbFailIf(t, err != nil || string(got) != "unborn\n", "restored unborn file mismatch: got %q err=%v", string(got), err)
}
func TestRestoreGitPackBlocksPostCheckoutHook(t *testing.T) {
	t.Parallel()
	tbIf(runtime.GOOS == "windows", func() { t.Skip("POSIX shell hook test") })
	ctx, srcRepo := context.Background(), t.TempDir()
	baseSHA := initTestGitRepo(t, srcRepo)
	tbMustf(t, os.WriteFile(filepath.Join(srcRepo, "feature.txt"), []byte("hook-safety\n"), 0o644), "write feature.txt: %v")
	snap, err := CreateGitSnapshot(ctx, srcRepo, "snapshot with feature")
	tbFailIf(t, err != nil, "CreateGitSnapshot: %v", err)
	var fullPack bytes.Buffer
	tbMustf(t, ExportGitPack(ctx, srcRepo, snap.CommitSHA, "", &fullPack), "ExportGitPack full: %v")
	var incPack bytes.Buffer
	tbMustf(t, ExportGitPack(ctx, srcRepo, snap.CommitSHA, baseSHA, &incPack), "ExportGitPack incremental: %v")
	installPostCheckoutHook := func(repoDir, markerPath string) {
		t.Helper()
		hookDir := filepath.Join(repoDir, ".git", "hooks")
		tbMustf(t, os.MkdirAll(hookDir, 0o755), "mkdir hooks: %v")
		script := "#!/bin/sh\necho pwned > " + markerPath + "\n"
		tbMustf(t, os.WriteFile(filepath.Join(hookDir, "post-checkout"), []byte(script), 0o755), "write post-checkout hook: %v")
	}
	dirTarget := t.TempDir()
	tbMustf(t, tbDrop1(runGit(ctx, dirTarget, nil, nil, "init", "--quiet")), "git init dirTarget: %v")
	markerDir := filepath.Join(t.TempDir(), "dir-hook-ran")
	installPostCheckoutHook(dirTarget, markerDir)
	tbMustf(t, tbDrop1(RestoreGitPackToDir(ctx, bytes.NewReader(fullPack.Bytes()), dirTarget)), "RestoreGitPackToDir: %v")
	if _, err := os.Stat(markerDir); !os.IsNotExist(err) {
		t.Fatal("post-checkout hook executed during RestoreGitPackToDir")
	}
	cloneRepo := filepath.Join(t.TempDir(), "clone")
	tbMustf(t, tbDrop1(runGit(ctx, filepath.Dir(cloneRepo), nil, nil, "clone", "--quiet", srcRepo, cloneRepo)), "git clone: %v")
	markerWT := filepath.Join(t.TempDir(), "wt-hook-ran")
	installPostCheckoutHook(cloneRepo, markerWT)
	wtTarget := filepath.Join(t.TempDir(), "wt-out")
	tbMustf(t, tbDrop1(RestoreGitPackToWorktree(ctx, cloneRepo, bytes.NewReader(incPack.Bytes()), wtTarget)), "RestoreGitPackToWorktree: %v")
	if _, err := os.Stat(markerWT); !os.IsNotExist(err) {
		t.Fatal("post-checkout hook executed during RestoreGitPackToWorktree")
	}
}

func TestGitSnapshotValidatesDirBeforeExec(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing-repo")
	if _, err := CreateGitSnapshot(context.Background(), missing, "msg"); err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("expected CreateGitSnapshot on missing dir to fail validation, got %v", err)
	}
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	tbMust(t, os.WriteFile(filePath, []byte("x"), 0o600))
	if _, err := CreateGitSnapshot(context.Background(), filePath, "msg"); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected CreateGitSnapshot on file path to fail validation, got %v", err)
	}
}
