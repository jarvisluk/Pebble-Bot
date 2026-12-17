package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkR9RepoTopLevelAndMainRootCold(b *testing.B) {
	ctx := context.Background()
	tmp := b.TempDir()
	repoDir := filepath.Join(tmp, "repo")
	subDir := filepath.Join(repoDir, "a", "b", "c")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if _, err := RunGit(ctx, repoDir, nil, "init", "-b", "main"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		gitTopLevelMu.Lock()
		clear(gitTopLevelCache)
		gitTopLevelMu.Unlock()
		gitMainRootMu.Lock()
		clear(gitMainRootCache)
		gitMainRootMu.Unlock()

		top, ok1 := RepoTopLevel(ctx, subDir)
		mainRoot, ok2 := MainRepoRoot(ctx, subDir)
		if !ok1 || !ok2 || top == "" || mainRoot == "" {
			b.Fatalf("expected repo roots, got top=%q(%v) main=%q(%v)", top, ok1, mainRoot, ok2)
		}
	}
}
