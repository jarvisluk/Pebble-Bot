package project

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupAuditMirror(tb testing.TB) (*MirrorManager, string, string, string, string, string) {
	tb.Helper()
	ctx := context.Background()
	tmp := tb.TempDir()
	srcRepo := filepath.Join(tmp, "src")
	if err := os.MkdirAll(filepath.Join(srcRepo, "docs"), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcRepo, ".agents", "skills", "demo-skill"), 0o755); err != nil {
		tb.Fatal(err)
	}
	mustGit := func(dir string, args ...string) string {
		tb.Helper()
		out, err := runGit(ctx, dir, nil, nil, args...)
		if err != nil {
			tb.Fatalf("git %v in %s failed: %v", args, dir, err)
		}
		return strings.TrimSpace(out)
	}
	mustGit(srcRepo, "init", "-b", "main")
	mustGit(srcRepo, "config", "user.name", "Audit Bench")
	mustGit(srcRepo, "config", "user.email", "audit@example.com")
	if err := os.WriteFile(filepath.Join(srcRepo, "AGENTS.md"), []byte("# Agents\nFollow engineering standards.\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, "docs", "ARCHITECTURE.md"), []byte("# Architecture\nCore service layout.\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, ".agents", "skills", "demo-skill", "SKILL.md"), []byte("---\nname: demo-skill\ndescription: Demo skill\n---\nInstructions here.\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	mustGit(srcRepo, "add", ".")
	mustGit(srcRepo, "commit", "-m", "initial commit")
	rootSHA := mustGit(srcRepo, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(srcRepo, "main.go"), []byte("package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"v2\") }\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	mustGit(srcRepo, "add", ".")
	mustGit(srcRepo, "commit", "-m", "second commit")
	headSHA := mustGit(srcRepo, "rev-parse", "HEAD")

	for i := 0; i < 15; i++ {
		mustGit(srcRepo, "branch", fmt.Sprintf("feat-%02d", i))
	}

	mm := NewMirrorManager(filepath.Join(tmp, "mirrors"))
	mirrorPath, err := mm.EnsureMirror(ctx, "audit-proj")
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := mm.CloneBareFromUpstream(ctx, "audit-proj", srcRepo, ""); err != nil {
		tb.Fatal(err)
	}
	refA := "refs/upstream/heads/main"
	refB := fmt.Sprintf("%s/node-a/heads/main", DefaultRefNamespace)
	mustGit(mirrorPath, "update-ref", refB, rootSHA)
	for i := 0; i < 10; i++ {
		mustGit(mirrorPath, "update-ref", fmt.Sprintf("%s/node-a/heads/b-%02d", DefaultRefNamespace, i), headSHA)
	}
	mustGit(mirrorPath, "symbolic-ref", "refs/upstream/HEAD", refA)
	return mm, srcRepo, mirrorPath, refB, refA, rootSHA
}

func BenchmarkAuditMirrorLogRef(b *testing.B) {
	mm, _, _, _, refMain, _ := setupAuditMirror(b)
	ctx := context.Background()
	// Warm up once
	commits, err := mm.LogRef(ctx, "audit-proj", refMain, 20)
	if err != nil || len(commits) < 2 {
		b.Fatalf("LogRef failed: err=%v len=%d", err, len(commits))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := mm.LogRef(ctx, "audit-proj", refMain, 20)
		if err != nil || len(got) != len(commits) {
			b.Fatalf("LogRef mismatch: err=%v len=%d", err, len(got))
		}
	}
}

func BenchmarkAuditMirrorDiffRefs(b *testing.B) {
	mm, _, _, refOld, refNew, _ := setupAuditMirror(b)
	ctx := context.Background()
	res, err := mm.DiffRefs(ctx, "audit-proj", refOld, refNew, DefaultMaxDiffBytes)
	if err != nil || len(res.Files) == 0 {
		b.Fatalf("DiffRefs failed: err=%v files=%d", err, len(res.Files))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := mm.DiffRefs(ctx, "audit-proj", refOld, refNew, DefaultMaxDiffBytes)
		if err != nil || len(got.Files) != len(res.Files) {
			b.Fatalf("DiffRefs mismatch: err=%v files=%d", err, len(got.Files))
		}
	}
}

func BenchmarkAuditMirrorVerifyRootCommit(b *testing.B) {
	mm, _, _, _, _, rootSHA := setupAuditMirror(b)
	ctx := context.Background()
	if err := mm.VerifyRootCommit(ctx, "audit-proj", rootSHA); err != nil {
		b.Fatalf("VerifyRootCommit failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := mm.VerifyRootCommit(ctx, "audit-proj", rootSHA); err != nil {
			b.Fatalf("VerifyRootCommit failed: %v", err)
		}
	}
}

func BenchmarkAuditCollectProjectContextFromMirror(b *testing.B) {
	mm, _, _, _, refMain, _ := setupAuditMirror(b)
	ctx := context.Background()
	opts := ContextOptions{ProjectID: "audit-proj", NodeID: "node-a"}
	first, err := mm.CollectProjectContextFromMirror(ctx, "audit-proj", refMain, opts)
	if err != nil || len(first.Instructions) == 0 {
		b.Fatalf("CollectProjectContextFromMirror failed: err=%v instr=%d", err, len(first.Instructions))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := mm.CollectProjectContextFromMirror(ctx, "audit-proj", refMain, opts)
		if err != nil || got.Digest != first.Digest {
			b.Fatalf("CollectProjectContextFromMirror mismatch: err=%v digest=%q", err, got.Digest)
		}
	}
}

func BenchmarkAuditReadLocalHeadBranches(b *testing.B) {
	_, srcRepo, _, _, _, _ := setupAuditMirror(b)
	ctx := context.Background()
	first := readLocalHeadBranches(ctx, srcRepo)
	if len(first) < 15 {
		b.Fatalf("expected >=15 branches, got %d", len(first))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := readLocalHeadBranches(ctx, srcRepo)
		if len(got) != len(first) {
			b.Fatalf("branch count mismatch: got=%d want=%d", len(got), len(first))
		}
	}
}

func BenchmarkAuditMirrorPrefixDigestAndListRefs(b *testing.B) {
	_, _, mirrorPath, _, _, _ := setupAuditMirror(b)
	ctx := context.Background()
	firstDigest := mirrorPrefixDigest(ctx, mirrorPath, "refs/upstream/heads")
	firstNames := listPrefixRefNames(ctx, mirrorPath, "refs/upstream/heads")
	if firstDigest == "" || len(firstNames) < 15 {
		b.Fatalf("unexpected baseline: digest=%q names=%d", firstDigest, len(firstNames))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := mirrorPrefixDigest(ctx, mirrorPath, "refs/upstream/heads")
		names := listPrefixRefNames(ctx, mirrorPath, "refs/upstream/heads")
		if d != firstDigest || len(names) != len(firstNames) {
			b.Fatalf("mismatch: d=%q names=%d", d, len(names))
		}
	}
}
