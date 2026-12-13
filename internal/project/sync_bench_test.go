package project

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func setupBenchRepo(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	ctx := context.Background()
	if _, err := runGit(ctx, dir, nil, nil, "init", "-b", "main"); err != nil {
		if _, err2 := runGit(ctx, dir, nil, nil, "init"); err2 != nil {
			b.Fatalf("git init: %v", err2)
		}
	}
	if _, err := runGit(ctx, dir, nil, nil, "config", "user.name", "Bench"); err != nil {
		b.Fatal(err)
	}
	if _, err := runGit(ctx, dir, nil, nil, "config", "user.email", "bench@example.com"); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	if _, err := runGit(ctx, dir, nil, nil, "add", "."); err != nil {
		b.Fatal(err)
	}
	if _, err := runGit(ctx, dir, nil, nil, "commit", "-m", "init"); err != nil {
		b.Fatal(err)
	}
	if _, err := runGit(ctx, dir, nil, nil, "branch", "feature/alpha"); err != nil {
		b.Fatal(err)
	}
	if _, err := runGit(ctx, dir, nil, nil, "tag", "v0.1.0"); err != nil {
		b.Fatal(err)
	}
	return dir
}

func BenchmarkComputeRefsDigest(b *testing.B) {
	dir := setupBenchRepo(b)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ComputeRefsDigest(ctx, dir); err != nil {
			b.Fatal(err)
		}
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
	mm := NewMirrorManager(b.TempDir())
	ctx := context.Background()
	if _, err := mm.EnsureMirror(ctx, "bench-proj"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mm.EnsureMirror(ctx, "bench-proj"); err != nil {
			b.Fatal(err)
		}
	}
}
