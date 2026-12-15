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
	out := tbVal(runGitReadOnly(context.Background(), dir, args...))(t, "git for-each-ref failed: %v")
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}
func TestComputeRefsDigestFastMatchesGitExactly(t *testing.T) {
	t.Parallel()
	ctx, repo := context.Background(), t.TempDir()
	if _, err := runGit(ctx, repo, nil, nil, "init", "-b", "main"); err != nil {
		tbMust(t, tbDrop1(runGit(ctx, repo, nil, nil, "init")))
	}
	_, _ = runGit(ctx, repo, nil, nil, "config", "user.name", "Test")
	_, _ = runGit(ctx, repo, nil, nil, "config", "user.email", "test@example.com")
	if d, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"}); !ok || d != "" {
		t.Fatalf("unborn repo: got (%q, %v), want (\"\", true)", d, ok)
	}
	tbMust(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v1\n"), 0o644))
	_, _ = runGit(ctx, repo, nil, nil, "add", ".")
	_, _ = runGit(ctx, repo, nil, nil, "commit", "-m", "c1")
	_, _ = runGit(ctx, repo, nil, nil, "branch", "feat/one")
	_, _ = runGit(ctx, repo, nil, nil, "tag", "v1.0.0")
	_, _ = runGit(ctx, repo, nil, nil, "tag", "-a", "v1.0.1", "-m", "annotated")
	wantLoose := gitForEachRefDigest(t, repo, "refs/heads", "refs/tags")
	gotLoose, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"})
	tbFailIf(t, !ok || gotLoose != wantLoose, "loose refs mismatch: got (%q, %v), want %q", gotLoose, ok, wantLoose)
	tbMustf(t, tbDrop1(runGit(ctx, repo, nil, nil, "pack-refs", "--all")), "pack-refs: %v")
	wantPacked := gitForEachRefDigest(t, repo, "refs/heads", "refs/tags")
	gotPacked, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"})
	tbFailIf(t, !ok || gotPacked != wantPacked, "packed refs mismatch: got (%q, %v), want %q", gotPacked, ok, wantPacked)
	tbMust(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v2\n"), 0o644))
	_, _ = runGit(ctx, repo, nil, nil, "add", ".")
	_, _ = runGit(ctx, repo, nil, nil, "commit", "-m", "c2")
	wantMixed := gitForEachRefDigest(t, repo, "refs/heads", "refs/tags")
	gotMixed, ok := computeRefsDigestFast(repo, []string{"refs/heads", "refs/tags"})
	tbFailIf(t, !ok || gotMixed != wantMixed, "mixed packed+loose mismatch: got (%q, %v), want %q", gotMixed, ok, wantMixed)
	wtDir := filepath.Join(t.TempDir(), "wt")
	tbMustf(t, tbDrop1(runGit(ctx, repo, nil, nil, "worktree", "add", wtDir, "feat/one")), "worktree add: %v")
	wantWT := gitForEachRefDigest(t, wtDir, "refs/heads", "refs/tags")
	gotWT, ok := computeRefsDigestFast(wtDir, []string{"refs/heads", "refs/tags"})
	tbFailIf(t, !ok || gotWT != wantWT, "worktree mismatch: got (%q, %v), want %q", gotWT, ok, wantWT)
}
