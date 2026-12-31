package project

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDetectAndCleanStaleGitCrashLocks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir := initTestRepo(t, map[string]string{"README.md": "hello\n"})

	// Create a linked worktree to verify worktrees/<name>/*.lock detection too.
	wtDir := filepath.Join(t.TempDir(), "wt-linked")
	testRunGit(t, repoDir, "worktree", "add", "-b", "pebble/lock-check", wtDir, "HEAD")

	now := time.Now().UTC()
	oldTime := now.Add(-15 * time.Minute)
	freshTime := now.Add(-30 * time.Second)

	staleIndexLock := filepath.Join(repoDir, ".git", "index.lock")
	tbMust(t, os.WriteFile(staleIndexLock, []byte("stale"), 0o600))
	tbMust(t, os.Chtimes(staleIndexLock, oldTime, oldTime))

	staleWtHeadLock := filepath.Join(repoDir, ".git", "worktrees", "wt-linked", "HEAD.lock")
	tbMust(t, os.WriteFile(staleWtHeadLock, []byte("stale-wt"), 0o600))
	tbMust(t, os.Chtimes(staleWtHeadLock, oldTime, oldTime))

	freshHeadLock := filepath.Join(repoDir, ".git", "HEAD.lock")
	tbMust(t, os.WriteFile(freshHeadLock, []byte("fresh"), 0o600))
	tbMust(t, os.Chtimes(freshHeadLock, freshTime, freshTime))

	// Hold an active lock open in-process AND verify via live-holder check.
	liveConfigLock := filepath.Join(repoDir, ".git", "config.lock")
	liveFile, err := os.OpenFile(liveConfigLock, os.O_CREATE|os.O_RDWR, 0o600)
	tbMust(t, err)
	defer liveFile.Close()
	tbMust(t, os.Chtimes(liveConfigLock, oldTime, oldTime))

	// 1. Verify default OS live-holder detection protects the open liveConfigLock
	//    and detects stale closed locks cleanly.
	report, err := DetectGitCrashLocks(ctx, repoDir, GitLockCheckOptions{
		StaleThreshold: 5 * time.Minute,
		Now:            func() time.Time { return now },
	})
	tbMust(t, err)
	tbFailIf(t, len(report.Locks) != 4, "expected 4 locks detected, got %d (%+v)", len(report.Locks), report.Locks)
	tbFailIf(t, len(report.StaleCrashLocks) != 2, "expected 2 stale crash locks, got %d (%+v)", len(report.StaleCrashLocks), report.StaleCrashLocks)
	tbFailIf(t, len(report.ActiveLocks) != 2, "expected 2 active/fresh locks, got %d (%+v)", len(report.ActiveLocks), report.ActiveLocks)

	// Verify ProbeRepo surfaces stale crash locks.
	probe, err := ProbeRepo(ctx, repoDir)
	tbMust(t, err)
	tbFailIf(t, len(probe.CrashLocks) != 2, "ProbeRepo.CrashLocks = %d, want 2", len(probe.CrashLocks))

	// 2. CleanStaleGitCrashLocks removes ONLY verified stale crash locks.
	cleaned, _, err := CleanStaleGitCrashLocks(ctx, repoDir, GitLockCheckOptions{
		StaleThreshold: 5 * time.Minute,
		Now:            func() time.Time { return now },
	})
	tbMust(t, err)
	tbFailIf(t, len(cleaned) != 2, "expected 2 stale crash locks cleaned, got %d", len(cleaned))

	if _, statErr := os.Stat(staleIndexLock); !os.IsNotExist(statErr) {
		t.Fatalf("expected stale index.lock to be removed")
	}
	if _, statErr := os.Stat(staleWtHeadLock); !os.IsNotExist(statErr) {
		t.Fatalf("expected stale worktree HEAD.lock to be removed")
	}
	if _, statErr := os.Stat(freshHeadLock); statErr != nil {
		t.Fatalf("fresh HEAD.lock must NOT be removed: %v", statErr)
	}
	if _, statErr := os.Stat(liveConfigLock); statErr != nil {
		t.Fatalf("live-held config.lock must NOT be removed: %v", statErr)
	}
}

func TestSmartHTTPReceivePackRejectsStaleAncestorBackfill(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "backfill-guard")
	tbMust(t, err)

	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:    mgr,
		PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (SmartHTTPAuth, error) {
			return SmartHTTPAuth{AuthorizedNodeID: "node-a", RefNamespace: DefaultRefNamespace, AllowWrite: true}, nil
		},
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	repoURL := srv.URL + "/api/git/backfill-guard.git"

	repoA := initTestRepo(t, map[string]string{"app.txt": "v1\n"})
	c1 := strings.TrimSpace(testRunGit(t, repoA, "rev-parse", "HEAD"))
	writeAndCommit(t, repoA, "app.txt", "v2\n", "v2 commit")
	c2 := strings.TrimSpace(testRunGit(t, repoA, "rev-parse", "HEAD"))

	// Push C2 first (online cluster state).
	res, err := PushNodeRefs(ctx, PushOptions{Dir: repoA, NodeID: "node-a", RemoteURL: repoURL})
	tbMust(t, err)
	tbFailIf(t, !res.Pushed, "expected initial push of C2 to succeed")

	// Simulate stale offline clone stuck at ancestor C1 trying to push back.
	staleRepo := filepath.Join(t.TempDir(), "stale-clone")
	testRunGit(t, "", "clone", repoA, staleRepo)
	testRunGit(t, staleRepo, "reset", "--hard", c1)

	_, err = PushNodeRefs(ctx, PushOptions{Dir: staleRepo, NodeID: "node-a", RemoteURL: repoURL})
	tbFailNowIf(t, err == nil, "expected SmartHTTP receive-pack to reject stale ancestor backfill C1 -> C2")

	// Mirror must still point at C2.
	mirrorHead, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", "refs/nodes/node-a/heads/main")
	tbMust(t, err)
	tbFailIf(t, strings.TrimSpace(mirrorHead) != c2, "mirror head = %s, want untouched C2 (%s)", strings.TrimSpace(mirrorHead), c2)

	// A genuinely diverged new commit C3 (not an ancestor of C2) must still be accepted.
	writeAndCommit(t, staleRepo, "app.txt", "v3-diverged\n", "diverged amend commit")
	c3 := strings.TrimSpace(testRunGit(t, staleRepo, "rev-parse", "HEAD"))
	res3, err := PushNodeRefs(ctx, PushOptions{Dir: staleRepo, NodeID: "node-a", RemoteURL: repoURL})
	tbMust(t, err)
	tbFailIf(t, !res3.Pushed, "expected diverged C3 push to succeed")
	mirrorHead3, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", "refs/nodes/node-a/heads/main")
	tbMust(t, err)
	tbFailIf(t, strings.TrimSpace(mirrorHead3) != c3, "mirror head = %s, want C3 (%s)", strings.TrimSpace(mirrorHead3), c3)
}
