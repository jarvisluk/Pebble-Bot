package project

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wtTestInitBare(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	testRunGit(t, dir, "init", "--bare", "-b", "main")
}

func wtTestInitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	testRunGit(t, dir, "init", "-b", "main")
	testRunGit(t, dir, "config", "user.name", "Test")
	testRunGit(t, dir, "config", "user.email", "test@example.com")
	wtTestWriteFile(t, dir, "init.txt", "init\n")
	testRunGit(t, dir, "add", "init.txt")
	testRunGit(t, dir, "commit", "-m", "initial commit")
}

func wtTestWriteFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWorktreeAutoSyncCapturesLinkedWorktreeDirtyCommitsAndTaskRefs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	bare := filepath.Join(tmp, "mirror.git")
	wtTestInitBare(t, bare)

	repo := filepath.Join(tmp, "repo")
	wtTestInitRepo(t, repo)
	wtTestWriteFile(t, repo, ".gitignore", "ignored.log\nbuild/\n")
	wtTestWriteFile(t, repo, "legacy.txt", "to be deleted\n")
	wtTestWriteFile(t, repo, "README.md", "v1\n")
	testRunGit(t, repo, "add", ".gitignore", "legacy.txt", "README.md")
	testRunGit(t, repo, "commit", "-m", "add base files")
	baseSHA := testRunGit(t, repo, "rev-parse", "HEAD")

	// Create a linked worktree for a task branch.
	wtDir := filepath.Join(tmp, "wt-task1")
	taskBranch := "pebble/feat-wt-sync"
	testRunGit(t, repo, "update-ref", "refs/pebble/base/tsk_1", baseSHA)
	testRunGit(t, repo, "worktree", "add", "-b", taskBranch, wtDir, baseSHA)

	// Commit one change on the task branch.
	wtTestWriteFile(t, wtDir, "committed.go", "package app\n// committed in worktree\n")
	testRunGit(t, wtDir, "add", "committed.go")
	testRunGit(t, wtDir, "commit", "-m", "worktree commit 1")
	headSHA := testRunGit(t, wtDir, "rev-parse", "HEAD")

	// Create uncommitted changes: add, modify, delete, plus ignored/sensitive/internal/oversized files.
	wtTestWriteFile(t, wtDir, "added.go", "package app\n// uncommitted addition\n")
	wtTestWriteFile(t, wtDir, "README.md", "v2 dirty\n")
	if err := os.Remove(filepath.Join(wtDir, "legacy.txt")); err != nil {
		t.Fatalf("remove legacy.txt: %v", err)
	}
	wtTestWriteFile(t, wtDir, "ignored.log", "should not sync\n")
	wtTestWriteFile(t, wtDir, "build/out.bin", "ignored dir\n")
	wtTestWriteFile(t, wtDir, ".env", "API_KEY=secret\n")
	wtTestWriteFile(t, wtDir, ".pebble/tool-outputs/out.txt", "internal tool output\n")
	wtTestWriteFile(t, wtDir, "huge.bin", string(bytes.Repeat([]byte("A"), 4096)))

	// Main workspace stays clean and ShadowWIP=false; SyncWorktrees=true must still sync linked worktree!
	pushRes, err := PushNodeRefs(ctx, PushOptions{
		Dir:             repo,
		NodeID:          "host-a",
		RemoteURL:       bare,
		ShadowWIP:       false,
		SyncWorktrees:   true,
		MaxWIPFileBytes: 1024,
	})
	if err != nil {
		t.Fatalf("PushNodeRefs(SyncWorktrees=true): %v", err)
	}
	if !pushRes.Pushed {
		t.Fatalf("expected pushed=true, got %+v", pushRes)
	}
	if pushRes.WIPRef != "" {
		t.Fatalf("expected main WIPRef empty when ShadowWIP=false, got %q", pushRes.WIPRef)
	}
	if len(pushRes.WorktreeWIPRefs) != 1 || pushRes.WorktreeWIPRefs[0] != "refs/pebble/wip/"+taskBranch {
		t.Fatalf("expected linked worktree WIP ref, got %+v", pushRes.WorktreeWIPRefs)
	}
	if pushRes.WIPSkipped < 1 || pushRes.WIPSkippedLarge < 1 {
		t.Fatalf("expected sensitive & oversized files skipped, got skipped=%d large=%d", pushRes.WIPSkipped, pushRes.WIPSkippedLarge)
	}

	// Verify synced refs in bare mirror.
	wipMirrorRef := "refs/nodes/host-a/wip/" + taskBranch
	if got := testRunGit(t, bare, "show", wipMirrorRef+":committed.go"); !strings.Contains(got, "committed in worktree") {
		t.Fatalf("missing committed.go in mirror WIP: %q", got)
	}
	if got := testRunGit(t, bare, "show", wipMirrorRef+":added.go"); !strings.Contains(got, "uncommitted addition") {
		t.Fatalf("missing added.go in mirror WIP: %q", got)
	}
	if got := testRunGit(t, bare, "show", wipMirrorRef+":README.md"); strings.TrimSpace(got) != "v2 dirty" {
		t.Fatalf("missing modified README.md in mirror WIP: %q", got)
	}
	if _, err := runGitReadOnly(ctx, bare, "cat-file", "-e", wipMirrorRef+":legacy.txt"); err == nil {
		t.Fatalf("deleted legacy.txt should not exist in mirror WIP")
	}
	for _, forbidden := range []string{"ignored.log", "build/out.bin", ".env", ".pebble/tool-outputs/out.txt", "huge.bin"} {
		if _, err := runGitReadOnly(ctx, bare, "cat-file", "-e", wipMirrorRef+":"+forbidden); err == nil {
			t.Fatalf("forbidden/ignored/large file %q leaked into worktree WIP", forbidden)
		}
	}

	// Verify ResolveSyncedTaskWorktree against bare mirror.
	snap, err := ResolveSyncedTaskWorktree(ctx, ResolveSyncedTaskWorktreeOptions{
		RepoDir:      bare,
		IsBareMirror: true,
		SourceNodeID: "host-a",
		TaskID:       "tsk_1",
		Branch:       taskBranch,
	})
	if err != nil {
		t.Fatalf("ResolveSyncedTaskWorktree: %v", err)
	}
	if !snap.Found || snap.BaseSHA != baseSHA || snap.HeadSHA != headSHA || !snap.HasUncommittedWIP || snap.SnapshotSHA == headSHA {
		t.Fatalf("unexpected resolved synced worktree state: %+v", snap)
	}

	// Verify idempotent WIP commit reuse: second push without edits keeps exact same WIP commit SHA.
	wipSHABefore := testRunGit(t, bare, "rev-parse", wipMirrorRef)
	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:             repo,
		NodeID:          "host-a",
		RemoteURL:       bare,
		ShadowWIP:       false,
		SyncWorktrees:   true,
		MaxWIPFileBytes: 1024,
	}); err != nil {
		t.Fatalf("second PushNodeRefs: %v", err)
	}
	wipSHAAfter := testRunGit(t, bare, "rev-parse", wipMirrorRef)
	if wipSHABefore != wipSHAAfter {
		t.Fatalf("expected idempotent WIP SHA reuse on unchanged tree, got %s -> %s", wipSHABefore, wipSHAAfter)
	}
}

// TestWorktreeAutoSyncHeterogeneousOldNewMultiRoundConvergence enforces the mandatory
// heterogeneous old/new dual-node multi-round convergence invariant:
// - node-new runs the new worktree auto-sync (branches + linked worktree WIP + tasks/base + tasks/checkpoints)
// - node-old runs legacy sync (heads + tags only, SyncWorktrees=false, ShadowWIP=false)
// Across 4 continuous sync rounds, round 2..4 must converge with ZERO redundant pushes
// and ZERO mirror digest / ref churn.
func TestWorktreeAutoSyncHeterogeneousOldNewMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	mirrors := NewMirrorManager(filepath.Join(tmp, "mirrors"))
	mirrorPath, err := mirrors.EnsureMirror(ctx, "hetero-proj")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}

	// Initialize shared repo history on node-new and clone to node-old.
	repoNew := filepath.Join(tmp, "node-new")
	wtTestInitRepo(t, repoNew)
	wtTestWriteFile(t, repoNew, ".gitignore", "*.tmp\n")
	wtTestWriteFile(t, repoNew, "shared.txt", "initial\n")
	testRunGit(t, repoNew, "add", ".gitignore", "shared.txt")
	testRunGit(t, repoNew, "commit", "-m", "shared base")
	baseSHA := testRunGit(t, repoNew, "rev-parse", "HEAD")

	repoOld := filepath.Join(tmp, "node-old")
	testRunGit(t, tmp, "clone", repoNew, repoOld)
	testRunGit(t, repoOld, "config", "user.name", "OldNode")
	testRunGit(t, repoOld, "config", "user.email", "old@example.com")

	// Create active linked worktree on node-new with commit + uncommitted edits + task base/checkpoint refs.
	wtNew := filepath.Join(tmp, "wt-new")
	wtBranch := "pebble/hetero-task"
	testRunGit(t, repoNew, "update-ref", "refs/pebble/base/tsk_hetero", baseSHA)
	testRunGit(t, repoNew, "worktree", "add", "-b", wtBranch, wtNew, baseSHA)
	wtTestWriteFile(t, wtNew, "feature.go", "package feat\n")
	testRunGit(t, wtNew, "add", "feature.go")
	testRunGit(t, wtNew, "commit", "-m", "feat commit")
	ckptSHA := testRunGit(t, wtNew, "rev-parse", "HEAD")
	testRunGit(t, repoNew, "update-ref", "refs/pebble/checkpoints/tsk_hetero", ckptSHA)
	wtTestWriteFile(t, wtNew, "uncommitted.go", "package feat\n// dirty wip\n")
	wtTestWriteFile(t, wtNew, "scratch.tmp", "ignored\n")

	type nodeTracker struct {
		lastRefsDigest string
		lastWIPDigest  string
		pushes         int
	}
	newTrk := &nodeTracker{}
	oldTrk := &nodeTracker{}

	runNewNodeRound := func() (pushed bool, updatedFetch int) {
		fres, ferr := FetchNodeRefs(ctx, FetchOptions{
			Dir:             repoNew,
			SelfNodeID:      "node-new",
			RemoteURL:       mirrorPath,
			AutoFastForward: AutoFFCleanCurrent,
		})
		if ferr != nil {
			t.Fatalf("node-new fetch: %v", ferr)
		}
		refsDigest, err := ComputeSyncRefsDigest(ctx, repoNew, true)
		if err != nil {
			t.Fatalf("node-new refs digest: %v", err)
		}
		wipDigest, err := ComputeWorktreesWIPDigest(ctx, repoNew, false, true)
		if err != nil {
			t.Fatalf("node-new wip digest: %v", err)
		}
		if refsDigest != newTrk.lastRefsDigest || wipDigest != newTrk.lastWIPDigest {
			pres, perr := PushNodeRefs(ctx, PushOptions{
				Dir:           repoNew,
				NodeID:        "node-new",
				RemoteURL:     mirrorPath,
				ShadowWIP:     false,
				SyncWorktrees: true,
			})
			if perr != nil {
				t.Fatalf("node-new push: %v", perr)
			}
			newTrk.lastRefsDigest = pres.RefsDigest
			newTrk.lastWIPDigest = wipDigest
			newTrk.pushes++
			mirrors.InvalidateInspectCache("hetero-proj")
			pushed = true
		}
		return pushed, len(fres.UpdatedRefs)
	}

	runOldNodeRound := func() (pushed bool, updatedFetch int) {
		fres, ferr := FetchNodeRefs(ctx, FetchOptions{
			Dir:             repoOld,
			SelfNodeID:      "node-old",
			RemoteURL:       mirrorPath,
			AutoFastForward: AutoFFCleanCurrent,
		})
		if ferr != nil {
			t.Fatalf("node-old fetch: %v", ferr)
		}
		// Legacy node only hashes refs/heads + refs/tags and never pushes SyncWorktrees.
		refsDigest, err := ComputeRefsDigest(ctx, repoOld)
		if err != nil {
			t.Fatalf("node-old refs digest: %v", err)
		}
		if refsDigest != oldTrk.lastRefsDigest {
			pres, perr := PushNodeRefs(ctx, PushOptions{
				Dir:           repoOld,
				NodeID:        "node-old",
				RemoteURL:     mirrorPath,
				ShadowWIP:     false,
				SyncWorktrees: false,
			})
			if perr != nil {
				t.Fatalf("node-old push: %v", perr)
			}
			oldTrk.lastRefsDigest = pres.RefsDigest
			oldTrk.pushes++
			mirrors.InvalidateInspectCache("hetero-proj")
			pushed = true
		}
		return pushed, len(fres.UpdatedRefs)
	}

	// Round 1: initial convergence (node-new pushes worktree + task refs; node-old fetches & auto-FFs branch & pushes heads; node-new fetches node-old heads).
	pNew1, _ := runNewNodeRound()
	pOld1, _ := runOldNodeRound()
	if !pNew1 || !pOld1 {
		t.Fatalf("expected round 1 pushes from both nodes, got new=%v old=%v", pNew1, pOld1)
	}
	// Complete round 1 fetch on node-new so it has node-old's newly published heads.
	pNew1b, _ := runNewNodeRound()
	if pNew1b {
		t.Fatalf("expected node-new NOT to re-push after fetching node-old's identical heads")
	}

	round1MirrorDigest, ok := mirrors.MirrorRefsDigest("hetero-proj", DefaultRefNamespace)
	if !ok || round1MirrorDigest == "" {
		t.Fatalf("expected non-empty mirror digest after round 1")
	}

	// Verify node-old received the synced worktree state in its local tracking refs without echo.
	resolvedOnOld, err := ResolveSyncedTaskWorktree(ctx, ResolveSyncedTaskWorktreeOptions{
		RepoDir:      repoOld,
		IsBareMirror: false,
		SourceNodeID: "node-new",
		TaskID:       "tsk_hetero",
		Branch:       wtBranch,
	})
	if err != nil || !resolvedOnOld.Found || !resolvedOnOld.HasUncommittedWIP || resolvedOnOld.BaseSHA != baseSHA {
		t.Fatalf("expected node-old to hold complete synced worktree replica from node-new, got %+v err=%v", resolvedOnOld, err)
	}

	// Rounds 2, 3, 4: strict zero-push, zero-fetch-update, zero-mirror-churn convergence!
	for round := 2; round <= 4; round++ {
		pNew, uNew := runNewNodeRound()
		pOld, uOld := runOldNodeRound()
		if pNew || pOld {
			t.Fatalf("round %d: expected ZERO pushes after convergence, got pNew=%v pOld=%v", round, pNew, pOld)
		}
		if uNew != 0 || uOld != 0 {
			t.Fatalf("round %d: expected ZERO updated tracking refs after convergence, got uNew=%d uOld=%d", round, uNew, uOld)
		}
		curDigest, _ := mirrors.MirrorRefsDigest("hetero-proj", DefaultRefNamespace)
		if curDigest != round1MirrorDigest {
			t.Fatalf("round %d: mirror digest drifted (%s != %s)", round, curDigest, round1MirrorDigest)
		}
	}

	// Phase 2: clean up worktree & task refs on node-new -> verify mirror prunes stale WIP/task refs and reconverges cleanly.
	testRunGit(t, repoNew, "worktree", "remove", "--force", wtNew)
	testRunGit(t, repoNew, "update-ref", "-d", "refs/pebble/base/tsk_hetero")
	testRunGit(t, repoNew, "update-ref", "-d", "refs/pebble/checkpoints/tsk_hetero")
	pNewCleanup, _ := runNewNodeRound()
	if !pNewCleanup {
		t.Fatalf("expected node-new to push cleanup prune")
	}
	if _, err := runGitReadOnly(ctx, mirrorPath, "show-ref", "--verify", "refs/nodes/node-new/wip/"+wtBranch); err == nil {
		t.Fatalf("expected stale worktree WIP ref pruned from mirror")
	}
	if _, err := runGitReadOnly(ctx, mirrorPath, "show-ref", "--verify", "refs/nodes/node-new/tasks/base/tsk_hetero"); err == nil {
		t.Fatalf("expected stale task base ref pruned from mirror")
	}
	runOldNodeRound()
	postCleanupDigest, _ := mirrors.MirrorRefsDigest("hetero-proj", DefaultRefNamespace)
	for round := 1; round <= 3; round++ {
		pNew, uNew := runNewNodeRound()
		pOld, uOld := runOldNodeRound()
		if pNew || pOld || uNew != 0 || uOld != 0 {
			t.Fatalf("post-cleanup round %d failed convergence: pNew=%v pOld=%v uNew=%d uOld=%d", round, pNew, pOld, uNew, uOld)
		}
		if d, _ := mirrors.MirrorRefsDigest("hetero-proj", DefaultRefNamespace); d != postCleanupDigest {
			t.Fatalf("post-cleanup round %d mirror digest drifted", round)
		}
	}
}

func TestResolveSyncedTaskWorktreeIgnoresStaleWIPBehindHead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	wtTestInitRepo(t, repo)
	baseSHA := testRunGit(t, repo, "rev-parse", "HEAD")

	// Create a WIP commit parented on baseSHA (simulating a WIP snapshot taken before commit1).
	if err := os.WriteFile(filepath.Join(repo, "uncommitted.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := captureSingleWorktreeWIP(ctx, repo, "host-a", "pebble/feat-race", shadowWIPOptions{IncludeUntracked: true}, true)
	if err != nil || !res.Created {
		t.Fatalf("captureSingleWorktreeWIP failed: res=%+v err=%v", res, err)
	}
	staleWIPSHA := testRunGit(t, repo, "rev-parse", res.WIPRef)

	// Now advance HEAD with a new commit (same second as staleWIPSHA).
	if err := os.WriteFile(filepath.Join(repo, "committed.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testRunGit(t, repo, "add", "committed.go")
	testRunGit(t, repo, "commit", "-m", "commit1")
	commit1SHA := testRunGit(t, repo, "rev-parse", "HEAD")

	// Populate tracking refs as if Host B received both commit1SHA and staleWIPSHA.
	testRunGit(t, repo, "update-ref", "refs/remotes/pebble/host-a/tasks/base/tsk_race", baseSHA)
	testRunGit(t, repo, "update-ref", "refs/remotes/pebble/host-a/heads/pebble/feat-race", commit1SHA)
	testRunGit(t, repo, "update-ref", "refs/remotes/pebble/host-a/wip/pebble/feat-race", staleWIPSHA)

	snap, err := ResolveSyncedTaskWorktree(ctx, ResolveSyncedTaskWorktreeOptions{
		RepoDir:      repo,
		IsBareMirror: false,
		SourceNodeID: "host-a",
		TaskID:       "tsk_race",
		Branch:       "pebble/feat-race",
	})
	if err != nil || snap == nil || !snap.Found {
		t.Fatalf("ResolveSyncedTaskWorktree failed: snap=%+v err=%v", snap, err)
	}
	if snap.SnapshotSHA != commit1SHA {
		t.Fatalf("expected ResolveSyncedTaskWorktree to ignore stale WIP %s and pick HeadSHA %s, got %s", staleWIPSHA, commit1SHA, snap.SnapshotSHA)
	}
	if snap.HasUncommittedWIP {
		t.Fatalf("expected HasUncommittedWIP=false when WIP parent is behind HeadSHA")
	}
}

func TestCaptureSingleWorktreeWIPIncludesStagedNewFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	wtTestInitRepo(t, repo)

	if err := os.WriteFile(filepath.Join(repo, "staged_new.go"), []byte("package p\n// staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testRunGit(t, repo, "add", "staged_new.go")

	res, err := captureSingleWorktreeWIP(ctx, repo, "host-a", "main", shadowWIPOptions{IncludeUntracked: true}, true)
	if err != nil || !res.Created {
		t.Fatalf("captureSingleWorktreeWIP failed: res=%+v err=%v", res, err)
	}
	got := testRunGit(t, repo, "show", res.WIPRef+":staged_new.go")
	if !strings.Contains(got, "// staged") {
		t.Fatalf("expected staged_new.go in WIP snapshot, got %q", got)
	}
}
