package project

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkR11IsSafeContextRelPath(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, ok := isSafeContextRelPath("docs/rules/orchestration-and-context.md")
		if !ok || p == "" {
			b.Fatal("expected valid path")
		}
	}
}

func BenchmarkR11ReadHeadBranchFast(b *testing.B) {
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		branch, raw := readHeadBranchFast(dir)
		if branch != "main" || raw == "" {
			b.Fatal("unexpected branch")
		}
	}
}

func BenchmarkR11ResolveRefValueFast_PackedRefs(b *testing.B) {
	dir := b.TempDir()
	var sb strings.Builder
	sb.WriteString("# pack-refs with: peeled fully-peeled sorted\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&sb, "%040x refs/heads/feature-%03d\n", i+1, i)
	}
	if err := os.WriteFile(filepath.Join(dir, "packed-refs"), []byte(sb.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sha, _, found := resolveRefValueFast(dir, "refs/heads/feature-150")
		if !found || sha == "" {
			b.Fatal("expected ref")
		}
	}
}

func BenchmarkR11FastProbeBranchAndDirty_Parallel(b *testing.B) {
	dir := b.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-b", "main").CombinedOutput(); err != nil {
		b.Fatalf("git init: %v: %s", err, out)
	}
	ctx := context.Background()
	_, _, ok := FastProbeBranchAndDirty(ctx, dir)
	if !ok {
		b.Fatal("expected git repo")
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _, ok := FastProbeBranchAndDirty(ctx, dir)
			if !ok {
				b.Fatal("expected git repo")
			}
		}
	})
}
