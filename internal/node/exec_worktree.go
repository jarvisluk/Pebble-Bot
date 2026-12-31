package node

import (
	"bot-hub/internal/worktree"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type WorktreePrepareArgs struct {
	TaskID         string `json:"taskId"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	Isolation      string `json:"isolation,omitempty"`
	AutoWorktree   bool   `json:"autoWorktree,omitempty"`
	ExplicitBranch string `json:"branch,omitempty"`
	Title          string `json:"title,omitempty"`
	RippleID       string `json:"rippleId,omitempty"`
	Alias          string `json:"alias,omitempty"`
	IncludeDirty   bool   `json:"includeDirty,omitempty"`
	FromRef        string `json:"fromRef,omitempty"`
	RefNamespace   string `json:"refNamespace,omitempty"`
	SetupCmd       string `json:"setupCmd,omitempty"`
}
type WorktreePrepareResult struct {
	worktree.PrepareResult
	BaseDir string `json:"baseDir,omitempty"`
}
type WorktreeCheckpointArgs struct {
	TaskID         string `json:"taskId"`
	Isolation      string `json:"isolation"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
}
type WorktreeCheckpointResult struct {
	CheckpointRef string `json:"checkpointRef,omitempty"`
}
type WorktreeDiffArgs struct {
	TaskID         string `json:"taskId"`
	Isolation      string `json:"isolation"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	Branch         string `json:"branch,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
	CheckpointRef  string `json:"checkpointRef,omitempty"`
}
type WorktreeLandArgs struct {
	TaskID         string `json:"taskId"`
	Isolation      string `json:"isolation"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	Branch         string `json:"branch,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
	CheckpointRef  string `json:"checkpointRef,omitempty"`
	TargetDir      string `json:"targetDir,omitempty"`
	CommitMessage  string `json:"commitMessage,omitempty"`
	RemoveWorktree bool   `json:"removeWorktree,omitempty"`
	LandToMain     bool   `json:"landToMain,omitempty"`
}
type WorktreeLandRPCResult struct {
	Result   *worktree.LandResult     `json:"result,omitempty"`
	State    worktree.LandStateUpdate `json:"state"`
	Conflict bool                     `json:"conflict,omitempty"`
	Error    string                   `json:"error,omitempty"`
}
type WorktreeRollbackArgs struct {
	TaskID         string `json:"taskId"`
	Isolation      string `json:"isolation"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	Branch         string `json:"branch,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
	CheckpointRef  string `json:"checkpointRef,omitempty"`
	RemoveWorktree bool   `json:"removeWorktree,omitempty"`
}
type WorktreeRollbackRPCResult struct {
	Result *worktree.RollbackResult `json:"result,omitempty"`
	State  worktree.LandStateUpdate `json:"state"`
}
type WorktreeRemoveArgs struct {
	TaskID         string `json:"taskId,omitempty"`
	Isolation      string `json:"isolation,omitempty"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	Branch         string `json:"branch,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
	CheckpointRef  string `json:"checkpointRef,omitempty"`
	KeepBranch     bool   `json:"keepBranch,omitempty"`
}
type WorktreeEnsureTargetArgs struct {
	RippleID       string `json:"rippleId"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	TargetBranch   string `json:"targetBranch,omitempty"`
	TitleOrGoal    string `json:"titleOrGoal,omitempty"`
	AutoBranch     bool   `json:"autoBranch,omitempty"`
	SetupCmd       string `json:"setupCmd,omitempty"`
}
type WorktreeCleanupTargetArgs struct {
	WorkspaceID        string `json:"workspaceId,omitempty"`
	Workdir            string `json:"workdir,omitempty"`
	PermissionMode     string `json:"permissionMode,omitempty"`
	TargetWorktreePath string `json:"targetWorktreePath"`
	TargetBranch       string `json:"targetBranch,omitempty"`
	DeleteBranch       bool   `json:"deleteBranch,omitempty"`
}
type WorktreeInspectSpec struct {
	TaskID         string `json:"taskId,omitempty"`
	Isolation      string `json:"isolation,omitempty"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Workdir        string `json:"workdir,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	Branch         string `json:"branch,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
	CheckpointRef  string `json:"checkpointRef,omitempty"`
}
type WorktreeListArgs struct {
	Items          []WorktreeInspectSpec `json:"items,omitempty"`
	ProtectedPaths []string              `json:"protectedPaths,omitempty"`
}
type WorktreeStatusItem struct {
	TaskID     string `json:"taskId,omitempty"`
	Path       string `json:"path"`
	Branch     string `json:"branch,omitempty"`
	RepoRoot   string `json:"repoRoot,omitempty"`
	Exists     bool   `json:"exists"`
	DirtyFiles int    `json:"dirtyFiles"`
	Orphan     bool   `json:"orphan,omitempty"`
	Kind       string `json:"kind,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}
type WorktreeListRPCResult struct {
	Items   []WorktreeStatusItem `json:"items"`
	Orphans []WorktreeStatusItem `json:"orphans,omitempty"`
}
type WorktreePruneArgs struct {
	ProtectedPaths    []string `json:"protectedPaths,omitempty"`
	ProtectedBranches []string `json:"protectedBranches,omitempty"`
	Force             bool     `json:"force,omitempty"`
	DryRun            bool     `json:"dryRun,omitempty"`
}
type WorktreePruneRPCResult struct {
	Removed []string `json:"removed,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	Errors  []string `json:"errors,omitempty"`
}

func (a *Agent) worktreeStateDir() (string, error) {
	if dir := strings.TrimSpace(a.stateDir); dir != "" {
		clean := filepath.Clean(dir)
		if info, lerr := os.Lstat(clean); lerr == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return "", fmt.Errorf("invalid node state dir %q", clean)
			}
		}
		if err := os.MkdirAll(clean, 0o700); err != nil {
			return "", err
		}
		_ = os.Chmod(clean, 0o700)
		return clean, nil
	}
	return nodeScratchParentDir(filepath.Join("state", sanitizeTaskSegment(a.nodeID)))
}
func (a *Agent) resolveWorktreeBaseDir(workspaceID, workdir, taskID, permMode string, required bool) (string, error) {
	wsID, rawDir := strings.TrimSpace(workspaceID), strings.TrimSpace(workdir)
	if wsID == "" && rawDir == "" {
		if required {
			return "", errors.New("workspaceId or workdir is required")
		}
		return "", nil
	}
	dir, _, err := a.resolveTaskWorkdirWithMode(wsID, rawDir, taskID, permMode)
	if err != nil {
		return "", err
	}
	return dir, nil
}
func (a *Agent) validateManagedDirPath(stateDir, p string) error {
	if p = strings.TrimSpace(p); p == "" {
		return nil
	}
	if !worktree.IsManagedDirPath(stateDir, p) {
		return fmt.Errorf("path %q is outside node managed worktree directory", p)
	}
	return nil
}
func (a *Agent) captureRemoteTaskCheckpoint(task *remoteAgentTask) string {
	if task == nil || (task.isolation != worktree.IsolationWorktree && task.isolation != worktree.IsolationCurrent) {
		return ""
	}
	ckptCtx, cancel := worktree.DetachedGitContext(a.taskBaseContext(), 20*time.Second)
	defer cancel()
	ref, err := worktree.CaptureCheckpoint(ckptCtx, a.wtLocker, worktree.CheckpointRequest{TaskID: task.taskID, Isolation: task.isolation, Workdir: task.baseWorkdir, WorktreePath: task.worktreePath, BaseRef: task.baseRef})
	return zzPick(err != nil, "", ref)
}
func jsonRPCResult(v any) Result {
	b, err := json.Marshal(v)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(b)}
}
func (a *Agent) rpcWorktreePrepare(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreePrepareArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_prepare args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	iso := strings.ToLower(strings.TrimSpace(args.Isolation))
	requireBase := iso == worktree.IsolationWorktree || (iso == "" && args.AutoWorktree)
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, requireBase)
	if err != nil {
		return nodeErrorResult(err)
	}
	prep, err := worktree.Prepare(ctx, a.wtLocker, worktree.PrepareRequest{TaskID: args.TaskID, StateDir: stateDir, BaseDir: baseDir, Isolation: iso, AutoWorktree: args.AutoWorktree, ExplicitBranch: args.ExplicitBranch, Title: args.Title, RippleID: args.RippleID, Alias: args.Alias, IncludeDirty: args.IncludeDirty, FromRef: args.FromRef, RefNamespace: args.RefNamespace, SetupCmd: args.SetupCmd})
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	canonicalBaseDir := baseDir
	if canon := worktree.EvalCleanPath(baseDir); canon != "" {
		canonicalBaseDir = canon
	}
	return jsonRPCResult(WorktreePrepareResult{PrepareResult: *prep, BaseDir: canonicalBaseDir})
}
func (a *Agent) rpcWorktreeCheckpoint(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeCheckpointArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_checkpoint args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if err := a.validateManagedDirPath(stateDir, args.WorktreePath); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return nodeErrorResult(err)
	}
	ref, err := worktree.CaptureCheckpoint(ctx, a.wtLocker, worktree.CheckpointRequest{TaskID: args.TaskID, Isolation: strings.ToLower(strings.TrimSpace(args.Isolation)), Workdir: baseDir, WorktreePath: strings.TrimSpace(args.WorktreePath), BaseRef: strings.TrimSpace(args.BaseRef)})
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return jsonRPCResult(WorktreeCheckpointResult{CheckpointRef: ref})
}
func (a *Agent) rpcWorktreeDiff(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeDiffArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_diff args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if err := a.validateManagedDirPath(stateDir, args.WorktreePath); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return nodeErrorResult(err)
	}
	res, err := worktree.Diff(ctx, worktree.DiffRequest{TaskID: args.TaskID, Isolation: strings.ToLower(strings.TrimSpace(args.Isolation)), Workdir: baseDir, WorktreePath: strings.TrimSpace(args.WorktreePath), Branch: strings.TrimSpace(args.Branch), BaseRef: strings.TrimSpace(args.BaseRef), CheckpointRef: strings.TrimSpace(args.CheckpointRef)})
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return jsonRPCResult(res)
}
func (a *Agent) rpcWorktreeLand(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeLandArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_land args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if err := a.validateManagedDirPath(stateDir, args.WorktreePath); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if strings.TrimSpace(args.TargetDir) != "" {
		if !worktree.IsManagedWorktreePath(stateDir, args.TargetDir) {
			return Result{OK: false, Error: fmt.Sprintf("targetDir %q is outside node managed worktree directory", args.TargetDir)}
		}
	}
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return nodeErrorResult(err)
	}
	res, upd, lerr := worktree.Land(ctx, a.wtLocker, worktree.LandRequest{TaskID: args.TaskID, StateDir: stateDir, Isolation: strings.ToLower(strings.TrimSpace(args.Isolation)), Workdir: baseDir, WorktreePath: strings.TrimSpace(args.WorktreePath), Branch: strings.TrimSpace(args.Branch), BaseRef: strings.TrimSpace(args.BaseRef), CheckpointRef: strings.TrimSpace(args.CheckpointRef), TargetDir: strings.TrimSpace(args.TargetDir), CommitMessage: args.CommitMessage, RemoveWorktree: args.RemoveWorktree, LandToMain: args.LandToMain})
	if lerr != nil {
		if res != nil || upd.CheckpointRef != args.CheckpointRef {
			return jsonRPCResult(WorktreeLandRPCResult{Result: res, State: upd, Conflict: errors.Is(lerr, worktree.ErrLandConflict), Error: lerr.Error()})
		}
		return Result{OK: false, Error: lerr.Error()}
	}
	return jsonRPCResult(WorktreeLandRPCResult{Result: res, State: upd})
}
func (a *Agent) rpcWorktreeRollback(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeRollbackArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_rollback args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if err := a.validateManagedDirPath(stateDir, args.WorktreePath); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return nodeErrorResult(err)
	}
	res, upd, rerr := worktree.Rollback(ctx, a.wtLocker, worktree.RollbackRequest{TaskID: args.TaskID, StateDir: stateDir, Isolation: strings.ToLower(strings.TrimSpace(args.Isolation)), Workdir: baseDir, WorktreePath: strings.TrimSpace(args.WorktreePath), Branch: strings.TrimSpace(args.Branch), BaseRef: strings.TrimSpace(args.BaseRef), CheckpointRef: strings.TrimSpace(args.CheckpointRef), RemoveWorktree: args.RemoveWorktree})
	if rerr != nil {
		return Result{OK: false, Error: rerr.Error()}
	}
	return jsonRPCResult(WorktreeRollbackRPCResult{Result: res, State: upd})
}
func (a *Agent) rpcWorktreeRemove(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeRemoveArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_remove args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if err := a.validateManagedDirPath(stateDir, args.WorktreePath); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return nodeErrorResult(err)
	}
	iso := strings.ToLower(strings.TrimSpace(args.Isolation))
	if iso == "" && strings.TrimSpace(args.WorktreePath) != "" {
		if worktree.IsManagedTaskDirPath(stateDir, args.WorktreePath) {
			iso = worktree.IsolationTempDir
		} else {
			iso = worktree.IsolationWorktree
		}
	}
	if err := worktree.Cleanup(ctx, a.wtLocker, worktree.CleanupRequest{TaskID: args.TaskID, StateDir: stateDir, Isolation: iso, Workdir: baseDir, WorktreePath: strings.TrimSpace(args.WorktreePath), Branch: strings.TrimSpace(args.Branch), BaseRef: strings.TrimSpace(args.BaseRef), CheckpointRef: strings.TrimSpace(args.CheckpointRef), KeepBranch: args.KeepBranch}); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return jsonRPCResult(map[string]any{"removed": true})
}
func (a *Agent) rpcWorktreeEnsureTarget(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeEnsureTargetArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_ensure_target args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, "", args.PermissionMode, true)
	if err != nil {
		return nodeErrorResult(err)
	}
	res, err := worktree.EnsureTargetWorktree(ctx, a.wtLocker, worktree.EnsureTargetRequest{StateDir: stateDir, RepoDir: baseDir, RippleID: args.RippleID, TargetBranch: args.TargetBranch, TitleOrGoal: args.TitleOrGoal, AutoBranch: args.AutoBranch, SetupCmd: args.SetupCmd})
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return jsonRPCResult(res)
}
func (a *Agent) rpcWorktreeCleanupTarget(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeCleanupTargetArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid worktree_cleanup_target args"}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if strings.TrimSpace(args.TargetWorktreePath) == "" {
		return jsonRPCResult(map[string]any{"removed": false})
	}
	if !worktree.IsManagedWorktreePath(stateDir, args.TargetWorktreePath) {
		return Result{OK: false, Error: fmt.Sprintf("targetWorktreePath %q is outside node managed worktree directory", args.TargetWorktreePath)}
	}
	baseDir, err := a.resolveWorktreeBaseDir(args.WorkspaceID, args.Workdir, "", args.PermissionMode, false)
	if err != nil {
		return nodeErrorResult(err)
	}
	if err := worktree.CleanupTargetWorktree(ctx, a.wtLocker, worktree.CleanupTargetRequest{StateDir: stateDir, RepoRoot: baseDir, TargetWorktreePath: strings.TrimSpace(args.TargetWorktreePath), TargetBranch: strings.TrimSpace(args.TargetBranch), DeleteBranch: args.DeleteBranch}); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return jsonRPCResult(map[string]any{"removed": true})
}
func (a *Agent) rpcWorktreeList(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreeListArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return Result{OK: false, Error: "invalid worktree_list args"}
		}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	knownPaths := make(map[string]bool)
	for _, p := range args.ProtectedPaths {
		if c := worktree.EvalCleanPath(p); c != "" {
			knownPaths[c] = true
		}
	}
	items := make([]WorktreeStatusItem, 0, len(args.Items))
	for _, spec := range args.Items {
		wtPath := strings.TrimSpace(spec.WorktreePath)
		if wtPath != "" {
			if err := a.validateManagedDirPath(stateDir, wtPath); err != nil {
				continue
			}
			knownPaths[worktree.EvalCleanPath(wtPath)] = true
		}
		baseDir, _ := a.resolveWorktreeBaseDir(spec.WorkspaceID, spec.Workdir, spec.TaskID, spec.PermissionMode, false)
		st := WorktreeStatusItem{TaskID: spec.TaskID, Path: wtPath, Branch: strings.TrimSpace(spec.Branch), Kind: strings.ToLower(strings.TrimSpace(spec.Isolation))}
		if wtPath != "" {
			if info, statErr := os.Stat(wtPath); statErr == nil && info.IsDir() {
				st.Exists = true
				if st.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339); st.Kind != worktree.IsolationTempDir {
					if mainRepo, ok := worktree.MainRepoRoot(ctx, wtPath); ok {
						st.RepoRoot = mainRepo
					}
					if n, derr := worktree.CountDirtyFilesStrict(ctx, wtPath, spec.BaseRef, worktree.BaseRefName(spec.TaskID)); derr == nil {
						st.DirtyFiles = n
					}
				}
			}
		}
		if !st.Exists && st.Branch != "" && baseDir != "" {
			if mainRepo, ok := worktree.MainRepoRoot(ctx, baseDir); ok {
				st.RepoRoot = mainRepo
				if n, cerr := worktree.CountBranchUnlandedCommitsStrict(ctx, mainRepo, st.Branch, spec.BaseRef, worktree.BaseRefName(spec.TaskID)); cerr == nil {
					st.DirtyFiles = n
				}
			}
		}
		items = append(items, st)
	}
	var orphans []WorktreeStatusItem
	scanContainer := func(sub, kind string) {
		dir := filepath.Join(stateDir, sub)
		ents, rerr := os.ReadDir(dir)
		if rerr != nil {
			return
		}
		for _, de := range ents {
			if !de.IsDir() {
				continue
			}
			full := filepath.Join(dir, de.Name())
			if clean := worktree.EvalCleanPath(full); knownPaths[clean] {
				continue
			}
			info, _ := de.Info()
			item := WorktreeStatusItem{Path: full, Exists: true, Orphan: true, Kind: kind}
			zzIf(info != nil, func() { item.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339) })
			if kind == worktree.IsolationWorktree {
				if mainRepo, ok := worktree.MainRepoRoot(ctx, full); ok {
					item.RepoRoot = mainRepo
				}
				if br, berr := worktree.RunGit(ctx, full, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
					item.Branch = strings.TrimSpace(br)
				}
				if n, derr := worktree.CountDirtyFilesStrict(ctx, full, "", ""); derr == nil {
					item.DirtyFiles = n
				}
			}
			orphans = append(orphans, item)
		}
	}
	scanContainer("worktrees", worktree.IsolationWorktree)
	scanContainer("task-dirs", worktree.IsolationTempDir)
	return jsonRPCResult(WorktreeListRPCResult{Items: items, Orphans: orphans})
}
func (a *Agent) rpcWorktreePrune(ctx context.Context, raw json.RawMessage) Result {
	var args WorktreePruneArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return Result{OK: false, Error: "invalid worktree_prune args"}
		}
	}
	stateDir, err := a.worktreeStateDir()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	protectedPaths := make(map[string]bool, len(args.ProtectedPaths))
	for _, p := range args.ProtectedPaths {
		if c := worktree.EvalCleanPath(p); c != "" {
			protectedPaths[c] = true
		}
	}
	protectedBranches := make(map[string]bool, len(args.ProtectedBranches))
	for _, b := range args.ProtectedBranches {
		if b = strings.TrimSpace(b); b != "" {
			protectedBranches[b] = true
		}
	}
	var res WorktreePruneRPCResult
	pruneContainer := func(sub, kind string) {
		dir := filepath.Join(stateDir, sub)
		ents, rerr := os.ReadDir(dir)
		if rerr != nil {
			return
		}
		for _, de := range ents {
			if !de.IsDir() {
				continue
			}
			full := filepath.Join(dir, de.Name())
			if clean := worktree.EvalCleanPath(full); protectedPaths[clean] {
				res.Skipped = append(res.Skipped, full)
				continue
			}
			var branch string
			if kind == worktree.IsolationWorktree {
				if br, berr := worktree.RunGit(ctx, full, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
					branch = strings.TrimSpace(br)
				}
				if branch != "" && protectedBranches[branch] {
					res.Skipped = append(res.Skipped, full)
					continue
				}
				if !args.Force {
					if n, derr := worktree.CountDirtyFilesStrict(ctx, full, "", ""); derr != nil || n > 0 {
						res.Skipped = append(res.Skipped, full)
						continue
					}
				}
			}
			if args.DryRun {
				res.Removed = append(res.Removed, full)
				continue
			}
			if err := worktree.Cleanup(ctx, a.wtLocker, worktree.CleanupRequest{StateDir: stateDir, Isolation: kind, WorktreePath: full, Branch: branch, KeepBranch: branch != "" && protectedBranches[branch]}); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", full, err))
			} else {
				res.Removed = append(res.Removed, full)
			}
		}
	}
	pruneContainer("worktrees", worktree.IsolationWorktree)
	pruneContainer("task-dirs", worktree.IsolationTempDir)
	return jsonRPCResult(res)
}
