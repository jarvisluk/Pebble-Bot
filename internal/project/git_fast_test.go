package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gitForEachRefDigest(t *testing.T, dir string, prefixes ...string) string {
	t.Helper()
	args := append([]string{"for-each-ref", "--format=%(refname) %(objectname)"}, prefixes...)
	out, err := runGitReadOnly(context.Background(), dir, args...)
	if err != nil {
		t.Fatalf("git for-each-ref failed: %v", err)
	}
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}

func TestComputeRefsDigestFastMatchesGitExactly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	if _, err := runGit(ctx, repo, nil, nil, "init", "-b", "main"); err != nil {
		if _, err2 := runGit(ctx, repo, nil, nil, "init"); err2 != nil {
			t.Fatal(err2)
		}
	}
	_, _ = runGit(ctx, repo, nil, nil, "config", "user.name", "Test")
	_, _ = runGit(ctx, repo, nil, nil, "config", "user.email", "test@example.com")

	if d, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"}); !ok || d != "" {
		t.Fatalf("unborn repo: got (%q, %v), want (\"\", true)", d, ok)
	}

	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _ = runGit(ctx, repo, nil, nil, "add", ".")
	_, _ = runGit(ctx, repo, nil, nil, "commit", "-m", "c1")
	_, _ = runGit(ctx, repo, nil, nil, "branch", "feat/one")
	_, _ = runGit(ctx, repo, nil, nil, "tag", "v1.0.0")
	_, _ = runGit(ctx, repo, nil, nil, "tag", "-a", "v1.0.1", "-m", "annotated")

	wantLoose := gitForEachRefDigest(t, repo, "refs/heads", "refs/tags")
	gotLoose, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"})
	if !ok || gotLoose != wantLoose {
		t.Fatalf("loose refs mismatch: got (%q, %v), want %q", gotLoose, ok, wantLoose)
	}

	if _, err := runGit(ctx, repo, nil, nil, "pack-refs", "--all"); err != nil {
		t.Fatalf("pack-refs: %v", err)
	}
	wantPacked := gitForEachRefDigest(t, repo, "refs/heads", "refs/tags")
	gotPacked, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"})
	if !ok || gotPacked != wantPacked {
		t.Fatalf("packed refs mismatch: got (%q, %v), want %q", gotPacked, ok, wantPacked)
	}

	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _ = runGit(ctx, repo, nil, nil, "add", ".")
	_, _ = runGit(ctx, repo, nil, nil, "commit", "-m", "c2")

	wantMixed := gitForEachRefDigest(t, repo, "refs/heads", "refs/tags")
	gotMixed, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"})
	if !ok || gotMixed != wantMixed {
		t.Fatalf("mixed packed+loose mismatch: got (%q, %v), want %q", gotMixed, ok, wantMixed)
	}

	wtDir := filepath.Join(t.TempDir(), "wt")
	if _, err := runGit(ctx, repo, nil, nil, "worktree", "add", wtDir, "feat/one"); err != nil {
		t.Fatalf("worktree add: %v", err)
	}
	wantWT := gitForEachRefDigest(t, wtDir, "refs/heads", "refs/tags")
	gotWT, ok := computeRefsDigestFast(wtDir, []string{"refs/heads", "refs/tags"})
	if !ok || gotWT != wantWT {
		t.Fatalf("worktree mismatch: got (%q, %v), want %q", gotWT, ok, wantWT)
	}
}
