package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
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

func TestFastProbeBranchAndDirtySWRAndDedup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t, map[string]string{"a.txt": "v1\n"})
	cacheKey := filepath.Clean(repo)
	t.Cleanup(func() {
		// Wait for any in-flight background refresh before TempDir cleanup.
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			fastDirtyCacheMu.Lock()
			inFlight := fastDirtyRefreshInFlight[cacheKey]
			fastDirtyCacheMu.Unlock()
			if !inFlight {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		fastDirtyCacheMu.Lock()
		delete(fastDirtyCache, cacheKey)
		fastDirtyCacheMu.Unlock()
	})

	// 1. Cold probe populates cache accurately.
	branch, dirty, isGit := FastProbeBranchAndDirty(ctx, repo)
	tbFailIf(t, !isGit || branch != "main" || dirty, "cold probe: got (%q, %v, %v), want (main, false, true)", branch, dirty, isGit)

	// 2. Fresh hit returns cached dirty value without re-running git status.
	tbMust(t, os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("hello\n"), 0o644))
	branch2, dirty2, isGit2 := FastProbeBranchAndDirty(ctx, repo)
	tbFailIf(t, !isGit2 || branch2 != "main" || dirty2, "fresh hit should return cached dirty=false: got (%q, %v, %v)", branch2, dirty2, isGit2)

	// 3. Stale hit (backdated beyond fresh TTL, within stale TTL) returns stale dirty + fresh branch immediately and triggers async refresh.
	testRunGit(t, repo, "checkout", "-b", "feat/swr")
	fastDirtyCacheMu.Lock()
	ent := fastDirtyCache[cacheKey]
	ent.checkedAt = time.Now().Add(-(fastDirtyCacheFreshTTL + time.Second))
	fastDirtyCache[cacheKey] = ent
	fastDirtyCacheMu.Unlock()

	// Concurrent stale hits should return immediately with fresh branch and deduplicate background refresh.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, d, ok := FastProbeBranchAndDirty(ctx, repo)
			if !ok || b != "feat/swr" {
				t.Errorf("concurrent stale hit: got (%q, %v, %v), want branch=feat/swr ok=true", b, d, ok)
			}
		}()
	}
	wg.Wait()

	// Wait for background SWR refresh to pick up the dirty untracked file.
	deadline := time.Now().Add(5 * time.Second)
	var refreshedDirty bool
	for time.Now().Before(deadline) {
		b, d, ok := FastProbeBranchAndDirty(ctx, repo)
		if ok && b == "feat/swr" && d {
			refreshedDirty = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	tbFailIf(t, !refreshedDirty, "expected SWR background refresh to update dirty=true for untracked file")
}
