package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func initR7BenchGitRepo(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	ctx := context.Background()
	if _, err := RunGit(ctx, dir, nil, "init", "-b", "main"); err != nil {
		b.Fatalf("git init: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	if _, err := RunGit(ctx, dir, nil, "add", "."); err != nil {
		b.Fatalf("git add: %v", err)
	}
	env := []string{
		"GIT_AUTHOR_NAME=Bench",
		"GIT_AUTHOR_EMAIL=bench@local",
		"GIT_COMMITTER_NAME=Bench",
		"GIT_COMMITTER_EMAIL=bench@local",
	}
	if _, err := RunGit(ctx, dir, env, "-c", "commit.gpgsign=false", "commit", "-m", "init"); err != nil {
		b.Fatalf("git commit: %v", err)
	}
	return dir
}

func BenchmarkR7ChooseTaskBranch_Collisions(b *testing.B) {
	repo := initR7BenchGitRepo(b)
	ctx := context.Background()
	head, err := RunGit(ctx, repo, nil, "rev-parse", "HEAD")
	if err != nil {
		b.Fatal(err)
	}
	// Pre-populate colliding branches so ChooseTaskBranch must skip past them.
	colliding := []string{
		"pebble/fix-login-12345678",
		"pebble/task-tsk_12345678",
	}
	for i := 2; i <= 15; i++ {
		colliding = append(colliding, fmt.Sprintf("pebble/task-tsk_12345678-%d", i))
	}
	for _, br := range colliding {
		if _, err := RunGit(ctx, repo, nil, "update-ref", "refs/heads/"+br, head); err != nil {
			b.Fatal(err)
		}
	}
	opts := BranchNameOptions{TaskID: "tsk_12345678", Title: "Fix Login"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := ChooseTaskBranch(ctx, repo, opts)
		if err != nil || got != "pebble/task-tsk_12345678-16" {
			b.Fatalf("ChooseTaskBranch = %q, %v", got, err)
		}
	}
}

func BenchmarkR7ResolveFromRef(b *testing.B) {
	repo := initR7BenchGitRepo(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sha, err := ResolveFromRef(ctx, repo, "main", "")
		if err != nil || sha == "" {
			b.Fatalf("ResolveFromRef = %q, %v", sha, err)
		}
	}
}

func BenchmarkR7DeleteTaskRefs(b *testing.B) {
	repo := initR7BenchGitRepo(b)
	ctx := context.Background()
	head, err := RunGit(ctx, repo, nil, "rev-parse", "HEAD")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		taskID := fmt.Sprintf("tsk_%d", i)
		_, _ = RunGit(ctx, repo, nil, "update-ref", BaseRefName(taskID), head)
		_, _ = RunGit(ctx, repo, nil, "update-ref", CheckpointRefName(taskID), head)
		b.StartTimer()
		DeleteTaskRefs(ctx, repo, taskID, BaseRefName(taskID), CheckpointRefName(taskID))
	}
}

func BenchmarkR7ParseRawNumstatZ(b *testing.B) {
	var buf bytes.Buffer
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&buf, ":100644 100644 aaaaaaa bbbbbbb M\x00internal/pkg%d/file_%d.go\x00", i%10, i)
	}
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&buf, "%d\t%d\tinternal/pkg%d/file_%d.go\x00", i+1, i/2, i%10, i)
	}
	raw := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		files, _ := ParseRawNumstatZ(raw)
		if len(files) != 100 {
			b.Fatalf("got %d files", len(files))
		}
	}
}

func BenchmarkR7IsPebbleExcludedPath(b *testing.B) {
	paths := []string{
		"internal/worktree/ops.go",
		"apps/apple/Pebble/Views/SettingsView.swift",
		"web/src/components/VaultPanel.tsx",
		".pebble/state.json",
		"sub/dir/.agents/skills/pebble-setup/SKILL.md",
		"docs/rules/local-dev-and-release.md",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, p := range paths {
			_ = IsPebbleExcludedPath(p)
		}
	}
}
