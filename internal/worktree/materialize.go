package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type MaterializeSyncedRequest struct {
	TaskID      string `json:"taskId"`
	StateDir    string `json:"stateDir"`
	BaseDir     string `json:"baseDir"`
	Branch      string `json:"branch,omitempty"`
	BaseSHA     string `json:"baseSha,omitempty"`
	HeadSHA     string `json:"headSha,omitempty"`
	SnapshotSHA string `json:"snapshotSha,omitempty"`
}

type MaterializeSyncedResult struct {
	WorktreePath    string `json:"worktreePath"`
	Branch          string `json:"branch"`
	BaseRef         string `json:"baseRef"`
	HeadSHA         string `json:"headSha"`
	SnapshotSHA     string `json:"snapshotSha,omitempty"`
	RestoredDirtyWT bool   `json:"restoredDirtyWt,omitempty"`
	RepoRoot        string `json:"repoRoot"`
	MainRepo        string `json:"mainRepo"`
}

// MaterializeSyncedWorktree recreates an isolated worktree on a surviving host directly
// from synced git objects (branch HEAD commit, optional uncommitted WIP/checkpoint snapshot,
// and original task baseline commit), without requiring push/pull or access to the offline host.
func MaterializeSyncedWorktree(ctx context.Context, locker *Locker, req MaterializeSyncedRequest) (*MaterializeSyncedResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return nil, errors.New("taskId is required")
	}
	stateDir := strings.TrimSpace(req.StateDir)
	if stateDir == "" {
		return nil, errors.New("stateDir is required")
	}
	baseDir := strings.TrimSpace(req.BaseDir)
	if baseDir == "" {
		return nil, errors.New("baseDir is required")
	}
	repoRoot, ok := RepoTopLevel(ctx, baseDir)
	if !ok {
		return nil, fmt.Errorf("baseDir %q is not inside a git repository", baseDir)
	}
	mainRepo, ok := MainRepoRoot(ctx, repoRoot)
	if !ok {
		mainRepo = repoRoot
	}

	unlockRepo := locker.Lock(mainRepo)
	defer unlockRepo()

	headSHA := strings.TrimSpace(req.HeadSHA)
	snapSHA := strings.TrimSpace(req.SnapshotSHA)
	baseSHA := strings.TrimSpace(req.BaseSHA)

	verifyCommit := func(ref string) string {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return ""
		}
		if sha, err := RunGit(ctx, mainRepo, nil, "rev-parse", "--verify", ref+"^{commit}"); err == nil {
			return strings.TrimSpace(sha)
		}
		return ""
	}

	headSHA = verifyCommit(headSHA)
	snapSHA = verifyCommit(snapSHA)
	baseSHA = verifyCommit(baseSHA)

	if headSHA == "" && snapSHA != "" {
		if parent, err := RunGit(ctx, mainRepo, nil, "rev-parse", "--verify", snapSHA+"^"); err == nil && strings.TrimSpace(parent) != "" {
			headSHA = strings.TrimSpace(parent)
		} else {
			headSHA = snapSHA
		}
	}
	if headSHA == "" {
		return nil, errors.New("no synced commit found for worktree materialization")
	}
	if baseSHA == "" {
		baseSHA = headSHA
	}

	wtRoot := filepath.Join(stateDir, "worktrees")
	if err := os.MkdirAll(wtRoot, 0o755); err != nil {
		return nil, err
	}
	seg := SanitizeSegment(taskID)
	wtPath := filepath.Join(wtRoot, seg)
	wtClean := EvalCleanPath(wtPath)

	// Clean any stale local registration at the same worktree path before recreating.
	if _, statErr := os.Stat(wtPath); statErr == nil {
		if _, err := RunGit(ctx, mainRepo, nil, "worktree", "remove", "--force", wtPath); err != nil {
			if err := SafeRemoveManagedDir(stateDir, wtPath); err != nil {
				return nil, err
			}
			_, _ = RunGit(ctx, mainRepo, nil, "worktree", "prune")
		}
	} else {
		_, _ = RunGit(ctx, mainRepo, nil, "worktree", "prune")
	}

	branch := strings.TrimSpace(req.Branch)
	if branch == "" || ValidateBranchName(ctx, mainRepo, branch) != nil {
		var bErr error
		branch, bErr = ChooseTaskBranch(ctx, mainRepo, BranchNameOptions{TaskID: taskID})
		if bErr != nil {
			return nil, bErr
		}
	} else if out, err := RunGit(ctx, mainRepo, nil, "worktree", "list", "--porcelain"); err == nil {
		wantRef := "refs/heads/" + branch
		for _, ent := range ParseWorktreeListPorcelain(out) {
			if ent.BranchRef == wantRef && EvalCleanPath(ent.Path) != wtClean {
				// Avoid clobbering another active checkout of the same branch on this host.
				alt, bErr := ChooseTaskBranch(ctx, mainRepo, BranchNameOptions{
					TaskID: taskID,
					Title:  strings.TrimPrefix(branch, "pebble/") + "-takeover",
				})
				if bErr != nil {
					alt, bErr = ChooseTaskBranch(ctx, mainRepo, BranchNameOptions{TaskID: taskID})
				}
				if bErr != nil {
					return nil, bErr
				}
				branch = alt
				break
			}
		}
	}

	baseRefName := BaseRefName(taskID)
	if _, err := RunGit(ctx, mainRepo, nil, "update-ref", baseRefName, baseSHA); err != nil {
		return nil, fmt.Errorf("record task base ref: %w", err)
	}
	if _, err := RunGit(ctx, mainRepo, nil, "worktree", "add", "-B", branch, wtPath, headSHA); err != nil {
		cleanCtx, cancel := DetachedGitContext(ctx, CleanupTimeout)
		_, _ = RunGit(cleanCtx, mainRepo, nil, "update-ref", "-d", baseRefName)
		cancel()
		return nil, fmt.Errorf("create materialized worktree: %w", err)
	}

	restoredDirty := false
	if snapSHA != "" && snapSHA != headSHA {
		headTree, err1 := RunGit(ctx, wtPath, nil, "rev-parse", "--verify", headSHA+"^{tree}")
		snapTree, err2 := RunGit(ctx, wtPath, nil, "rev-parse", "--verify", snapSHA+"^{tree}")
		if err1 == nil && err2 == nil && strings.TrimSpace(headTree) != strings.TrimSpace(snapTree) {
			if _, err := StreamGitDiffApply(ctx, wtPath, headSHA, snapSHA, wtPath, false, false); err != nil {
				cleanCtx, cancel := DetachedGitContext(ctx, CleanupTimeout)
				_, _ = RunGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", wtPath)
				_, _ = RunGit(cleanCtx, mainRepo, nil, "update-ref", "-d", baseRefName)
				cancel()
				return nil, fmt.Errorf("restore synced uncommitted worktree changes: %w", err)
			}
			restoredDirty = true
		}
	}

	return &MaterializeSyncedResult{
		WorktreePath:    wtPath,
		Branch:          branch,
		BaseRef:         baseRefName,
		HeadSHA:         headSHA,
		SnapshotSHA:     snapSHA,
		RestoredDirtyWT: restoredDirty,
		RepoRoot:        repoRoot,
		MainRepo:        mainRepo,
	}, nil
}
