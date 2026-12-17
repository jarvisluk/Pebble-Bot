package project

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestProbeRepoFastPathEdgeCasesAndConcurrency(t *testing.T) {
	ctx := context.Background()

	// 1. Bare repo must report IsGit=false (matching git rev-parse --is-inside-work-tree).
	bareDir := filepath.Join(t.TempDir(), "bare.git")
	if _, err := runGit(ctx, "", nil, nil, "init", "--bare", bareDir); err != nil {
		t.Fatalf("init bare: %v", err)
	}
	if p, err := ProbeRepo(ctx, bareDir); err != nil || p.IsGit {
		t.Fatalf("ProbeRepo(bare) = (%+v, %v), want IsGit=false", p, err)
	}

	// 2. Unborn repo: IsGit=true, CurrentBranch="main", HeadSHA="", RootCommit="".
	unborn := t.TempDir()
	if _, err := runGit(ctx, unborn, nil, nil, "init", "-b", "main"); err != nil {
		t.Fatalf("init unborn: %v", err)
	}
	if p, err := ProbeRepo(ctx, unborn); err != nil || !p.IsGit || p.CurrentBranch != "main" || p.HeadSHA != "" || p.RootCommit != "" {
		t.Fatalf("ProbeRepo(unborn) = (%+v, %v)", p, err)
	}

	// 3. Normal repo + concurrent ProbeRepo (exercises rootCommitCache singleflight).
	repo := initTestRepo(t, map[string]string{"a.txt": "hello\n"})
	wantRoot := testRunGit(t, repo, "rev-parse", "HEAD")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := ProbeRepo(ctx, repo)
			if err != nil {
				errs <- err
				return
			}
			if !p.IsGit || p.RootCommit != wantRoot || p.HeadSHA != wantRoot || p.CurrentBranch != "main" || p.Dirty {
				errs <- os.ErrInvalid
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent ProbeRepo error: %v", err)
	}

	// 4. Detached HEAD: CurrentBranch="", HeadSHA=wantRoot, RootCommit=wantRoot.
	if _, err := runGit(ctx, repo, nil, nil, "checkout", "--detach", wantRoot); err != nil {
		t.Fatalf("checkout detach: %v", err)
	}
	if p, err := ProbeRepo(ctx, repo); err != nil || !p.IsGit || p.CurrentBranch != "" || p.HeadSHA != wantRoot || p.RootCommit != wantRoot {
		t.Fatalf("ProbeRepo(detached) = (%+v, %v)", p, err)
	}

	// 5. Dirty detection remains live-accurate after mutating worktree without touching index.
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err := ProbeRepo(ctx, repo); err != nil || !p.Dirty {
		t.Fatalf("ProbeRepo(dirty) = (%+v, %v), want Dirty=true", p, err)
	}
}

func setupContextBenchRepo(b *testing.B) string {
	b.Helper()
	ctx := context.Background()
	dir := b.TempDir()
	run := func(args ...string) {
		b.Helper()
		if _, err := runGit(ctx, dir, nil, nil, args...); err != nil {
			b.Fatalf("git %v: %v", args, err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Bench User")
	run("config", "user.email", "bench@example.com")
	run("remote", "add", "origin", "https://github.com/example/bench-repo.git")
	files := map[string]string{
		"README.md":                  "# Bench Repo\n\nOverview of the benchmark repository.\n",
		"AGENTS.md":                  "# Agent Rules\n\nFollow engineering standards.\n",
		".claude/rules/style.md":     "---\nname: style\ndescription: Style rules\nalwaysApply: true\n---\nUse gofmt.\n",
		".claude/rules/testing.md":   "---\nname: testing\ndescription: Testing rules\nalwaysApply: true\n---\nRun go test -race.\n",
		".cursor/rules/perf.mdc":     "---\ndescription: Perf rules\nalwaysApply: true\n---\nAvoid unnecessary subprocesses.\n",
		"docs/architecture.md":       "# Architecture\n\nModular design.\n",
		"main.go":                    "package main\n\nfunc main() {}\n",
	}
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-m", "initial commit")
	return dir
}

func BenchmarkProbeRepo(b *testing.B) {
	ctx := context.Background()
	dir := setupContextBenchRepo(b)
	// Warm once
	if _, err := ProbeRepo(ctx, dir); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := ProbeRepo(ctx, dir)
		if err != nil || !p.IsGit || p.RootCommit == "" {
			b.Fatalf("ProbeRepo failed: %+v err=%v", p, err)
		}
	}
}

func BenchmarkCollectProjectContext(b *testing.B) {
	ctx := context.Background()
	dir := setupContextBenchRepo(b)
	if _, err := CollectProjectContext(ctx, dir, ContextOptions{}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pc, err := CollectProjectContext(ctx, dir, ContextOptions{})
		if err != nil || pc.CurrentBranch != "main" {
			b.Fatalf("CollectProjectContext failed: %+v err=%v", pc, err)
		}
	}
}

func BenchmarkCollectProjectContextFromMirror(b *testing.B) {
	ctx := context.Background()
	srcDir := setupContextBenchRepo(b)
	mgr := NewMirrorManager(filepath.Join(b.TempDir(), "mirrors"))
	mirrorPath, err := mgr.EnsureMirror(ctx, "bench-proj")
	if err != nil {
		b.Fatal(err)
	}
	if _, err := runGit(ctx, srcDir, nil, nil, "push", mirrorPath, "refs/heads/main:refs/pebble/nodes/node-a/heads/main"); err != nil {
		b.Fatal(err)
	}
	if _, err := mgr.CollectProjectContextFromMirror(ctx, "bench-proj", "", ContextOptions{}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pc, err := mgr.CollectProjectContextFromMirror(ctx, "bench-proj", "", ContextOptions{})
		if err != nil || pc.CurrentBranch != "main" {
			b.Fatalf("CollectProjectContextFromMirror failed: %+v err=%v", pc, err)
		}
	}
}
