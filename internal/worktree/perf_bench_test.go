package worktree

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestRepoTopLevelCacheInvalidatesWhenGitRemoved(t *testing.T) {
	repoDir := t.TempDir()
	ctx := context.Background()
	if _, err := RunGit(ctx, repoDir, nil, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			top, ok := RepoTopLevel(ctx, repoDir)
			if !ok || top == "" {
				t.Errorf("expected repo top level")
			}
			mainRoot, ok := MainRepoRoot(ctx, repoDir)
			if !ok || mainRoot == "" {
				t.Errorf("expected main repo root")
			}
		}()
	}
	wg.Wait()
	if err := os.RemoveAll(filepath.Join(repoDir, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, ok := RepoTopLevel(ctx, repoDir); ok {
		t.Fatalf("expected RepoTopLevel to return false after .git removal")
	}
	if _, ok := MainRepoRoot(ctx, repoDir); ok {
		t.Fatalf("expected MainRepoRoot to return false after .git removal")
	}
}

func initBenchGitRepo(b *testing.B) (repoDir, subDir string) {
	b.Helper()
	repoDir = b.TempDir()
	ctx := context.Background()
	if _, err := RunGit(ctx, repoDir, nil, "init", "-b", "main"); err != nil {
		b.Fatal(err)
	}
	subDir = filepath.Join(repoDir, "pkg", "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "README.md"), []byte("bench\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	if _, err := RunGit(ctx, repoDir, nil, "add", "."); err != nil {
		b.Fatal(err)
	}
	env := []string{"GIT_AUTHOR_NAME=Bench", "GIT_AUTHOR_EMAIL=bench@local", "GIT_COMMITTER_NAME=Bench", "GIT_COMMITTER_EMAIL=bench@local"}
	if _, err := RunGit(ctx, repoDir, env, "-c", "commit.gpgsign=false", "commit", "-m", "init"); err != nil {
		b.Fatal(err)
	}
	return repoDir, subDir
}

func BenchmarkRepoTopLevelAndMainRepoRoot(b *testing.B) {
	_, subDir := initBenchGitRepo(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		top, ok := RepoTopLevel(ctx, subDir)
		if !ok || top == "" {
			b.Fatal("expected repo top level")
		}
		mainRoot, ok := MainRepoRoot(ctx, top)
		if !ok || mainRoot == "" {
			b.Fatal("expected main repo root")
		}
	}
}

func BenchmarkEffectiveExecDir(b *testing.B) {
	_, subDir := initBenchGitRepo(b)
	wtDir := b.TempDir()
	if err := os.MkdirAll(filepath.Join(wtDir, "pkg", "sub"), 0o755); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := EffectiveExecDir(wtDir, IsolationWorktree, subDir, "")
		if got == "" {
			b.Fatal("expected effective exec dir")
		}
	}
}
