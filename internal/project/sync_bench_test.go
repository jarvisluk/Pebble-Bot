package project

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func setupBenchRepo(b *testing.B) string {
	b.Helper()
	dir, ctx := b.TempDir(), context.Background()
	if _, err := runGit(ctx, dir, nil, nil, "init", "-b", "main"); err != nil {
		tbMustf(b, tbDrop1(runGit(ctx, dir, nil, nil, "init")), "git init: %v")
	}
	tbMust(b, tbDrop1(runGit(ctx, dir, nil, nil, "config", "user.name", "Bench")))
	tbMust(b, tbDrop1(runGit(ctx, dir, nil, nil, "config", "user.email", "bench@example.com")))
	tbMust(b, os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644))
	tbMust(b, tbDrop1(runGit(ctx, dir, nil, nil, "add", ".")))
	tbMust(b, tbDrop1(runGit(ctx, dir, nil, nil, "commit", "-m", "init")))
	tbMust(b, tbDrop1(runGit(ctx, dir, nil, nil, "branch", "feature/alpha")))
	tbMust(b, tbDrop1(runGit(ctx, dir, nil, nil, "tag", "v0.1.0")))
	return dir
}
func BenchmarkComputeRefsDigest(b *testing.B) {
	dir, ctx := setupBenchRepo(b), context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tbMust(b, tbDrop1(ComputeRefsDigest(ctx, dir)))
	}
}
func BenchmarkIsRepoBusy(b *testing.B) {
	dir := setupBenchRepo(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if busy, _ := IsRepoBusy(dir); busy {
			b.Fatal("expected not busy")
		}
	}
}
func BenchmarkEnsureMirrorWarm(b *testing.B) {
	mm, ctx := NewMirrorManager(b.TempDir()), context.Background()
	tbMust(b, tbDrop1(mm.EnsureMirror(ctx, "bench-proj")))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tbMust(b, tbDrop1(mm.EnsureMirror(ctx, "bench-proj")))
	}
}
