package hub

import (
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/worktree"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func meshJSONRPCResult(v any) node.Result {
	b, err := json.Marshal(v)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) worktreeStateDir() (string, error) {
	if s == nil || s.hub == nil {
		return "", errors.New("hub unavailable")
	}
	sd := strings.TrimSpace(s.hub.stateDir())
	if sd == "" {
		return "", errors.New("managed worktree directory is unavailable")
	}
	clean := filepath.Clean(sd)
	if info, lerr := os.Lstat(clean); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("invalid node state dir %q", clean)
		}
	}
	if err := os.MkdirAll(clean, 0o700); err != nil {
		return "", err
	}
	return clean, nil
}

func (s *meshProjectRPCServer) validateManagedWorktreePath(stateDir, p string) error {
	if p = strings.TrimSpace(p); p == "" {
		return nil
	}
	if !worktree.IsManagedDirPath(stateDir, p) {
		return fmt.Errorf("path %q is outside node managed worktree directory", p)
	}
	return nil
}

func (s *meshProjectRPCServer) resolveWorktreeBaseDir(peer mesh.PeerID, workspaceID, workdir, taskID, permMode string, required bool) (string, error) {
	wsID, rawDir := strings.TrimSpace(workspaceID), strings.TrimSpace(workdir)
	if wsID == "" && rawDir == "" {
		if required {
			return "", errors.New("workspaceId or workdir is required")
		}
		return "", nil
	}
	effPerm := node.IntersectPermissionMode(strings.TrimSpace(permMode), s.hub.localNodeMaxPermissionMode())
	if wsID != "" {
		allowedRoot, workDir, _, _, err := s.hub.authorizeMeshWorkspaceWithMode(peer, wsID, taskID, effPerm, false)
		if err != nil {
			return "", err
		}
		if rawDir == "" {
			return workDir, nil
		}
		if protocol.HasDotDotSegment(rawDir) {
			return "", fmt.Errorf("workdir %q contains invalid path traversal segment", rawDir)
		}
		cand := expandMeshWorkspacePath(rawDir)
		if !filepath.IsAbs(cand) {
			cand = filepath.Join(allowedRoot, cand)
		}
		cand = filepath.Clean(cand)
		realSub, subErr := protocol.ResolvePathFollowingSymlinks(cand)
		if subErr != nil {
			return "", fmt.Errorf("workdir %q is not accessible: %w", rawDir, subErr)
		}
		if !protocol.IsSubpath(allowedRoot, realSub) {
			return "", fmt.Errorf("workdir %q escapes authorized workspace %q", rawDir, wsID)
		}
		return realSub, nil
	}
	_, workDir, _, _, err := s.hub.authorizeMeshWorkspaceWithMode(peer, rawDir, taskID, effPerm, false)
	if err != nil {
		return "", err
	}
	return workDir, nil
}

func (s *meshProjectRPCServer) rpcWorktreePrepare(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreePrepareArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_prepare args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	iso := strings.ToLower(strings.TrimSpace(args.Isolation))
	requireBase := iso == worktree.IsolationWorktree || (iso == "" && args.AutoWorktree)
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, requireBase)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	prep, err := worktree.Prepare(ctx, s.wtLocker, worktree.PrepareRequest{
		TaskID:         args.TaskID,
		StateDir:       stateDir,
		BaseDir:        baseDir,
		Isolation:      iso,
		AutoWorktree:   args.AutoWorktree,
		ExplicitBranch: args.ExplicitBranch,
		Title:          args.Title,
		RippleID:       args.RippleID,
		Alias:          args.Alias,
		IncludeDirty:   args.IncludeDirty,
		FromRef:        args.FromRef,
		RefNamespace:   args.RefNamespace,
		SetupCmd:       args.SetupCmd,
	})
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	canonicalBaseDir := baseDir
	if canon := worktree.EvalCleanPath(baseDir); canon != "" {
		canonicalBaseDir = canon
	}
	return meshJSONRPCResult(node.WorktreePrepareResult{PrepareResult: *prep, BaseDir: canonicalBaseDir})
}

func (s *meshProjectRPCServer) rpcWorktreeCheckpoint(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeCheckpointArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_checkpoint args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	if err := s.validateManagedWorktreePath(stateDir, args.WorktreePath); err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	ref, err := worktree.CaptureCheckpoint(ctx, s.wtLocker, worktree.CheckpointRequest{
		TaskID:       args.TaskID,
		Isolation:    strings.ToLower(strings.TrimSpace(args.Isolation)),
		Workdir:      baseDir,
		WorktreePath: strings.TrimSpace(args.WorktreePath),
		BaseRef:      strings.TrimSpace(args.BaseRef),
	})
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return meshJSONRPCResult(node.WorktreeCheckpointResult{CheckpointRef: ref})
}

func (s *meshProjectRPCServer) rpcWorktreeDiff(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeDiffArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_diff args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	if err := s.validateManagedWorktreePath(stateDir, args.WorktreePath); err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	res, err := worktree.Diff(ctx, worktree.DiffRequest{
		TaskID:        args.TaskID,
		Isolation:     strings.ToLower(strings.TrimSpace(args.Isolation)),
		Workdir:       baseDir,
		WorktreePath:  strings.TrimSpace(args.WorktreePath),
		Branch:        strings.TrimSpace(args.Branch),
		BaseRef:       strings.TrimSpace(args.BaseRef),
		CheckpointRef: strings.TrimSpace(args.CheckpointRef),
	})
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return meshJSONRPCResult(res)
}

func (s *meshProjectRPCServer) rpcWorktreeLand(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeLandArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_land args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	if err := s.validateManagedWorktreePath(stateDir, args.WorktreePath); err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	if strings.TrimSpace(args.TargetDir) != "" && !worktree.IsManagedWorktreePath(stateDir, args.TargetDir) {
		return node.Result{OK: false, Error: fmt.Sprintf("targetDir %q is outside node managed worktree directory", args.TargetDir)}
	}
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	res, upd, lerr := worktree.Land(ctx, s.wtLocker, worktree.LandRequest{
		TaskID:         args.TaskID,
		StateDir:       stateDir,
		Isolation:      strings.ToLower(strings.TrimSpace(args.Isolation)),
		Workdir:        baseDir,
		WorktreePath:   strings.TrimSpace(args.WorktreePath),
		Branch:         strings.TrimSpace(args.Branch),
		BaseRef:        strings.TrimSpace(args.BaseRef),
		CheckpointRef:  strings.TrimSpace(args.CheckpointRef),
		TargetDir:      strings.TrimSpace(args.TargetDir),
		CommitMessage:  args.CommitMessage,
		RemoveWorktree: args.RemoveWorktree,
		LandToMain:     args.LandToMain,
	})
	if lerr != nil {
		if res != nil || upd.CheckpointRef != args.CheckpointRef {
			return meshJSONRPCResult(node.WorktreeLandRPCResult{Result: res, State: upd, Conflict: errors.Is(lerr, worktree.ErrLandConflict), Error: lerr.Error()})
		}
		return node.Result{OK: false, Error: lerr.Error()}
	}
	return meshJSONRPCResult(node.WorktreeLandRPCResult{Result: res, State: upd})
}

func (s *meshProjectRPCServer) rpcWorktreeRollback(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeRollbackArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_rollback args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	if err := s.validateManagedWorktreePath(stateDir, args.WorktreePath); err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	res, upd, rerr := worktree.Rollback(ctx, s.wtLocker, worktree.RollbackRequest{
		TaskID:         args.TaskID,
		StateDir:       stateDir,
		Isolation:      strings.ToLower(strings.TrimSpace(args.Isolation)),
		Workdir:        baseDir,
		WorktreePath:   strings.TrimSpace(args.WorktreePath),
		Branch:         strings.TrimSpace(args.Branch),
		BaseRef:        strings.TrimSpace(args.BaseRef),
		CheckpointRef:  strings.TrimSpace(args.CheckpointRef),
		RemoveWorktree: args.RemoveWorktree,
	})
	if rerr != nil {
		return node.Result{OK: false, Error: rerr.Error()}
	}
	return meshJSONRPCResult(node.WorktreeRollbackRPCResult{Result: res, State: upd})
}

func (s *meshProjectRPCServer) rpcWorktreeRemove(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeRemoveArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_remove args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	if err := s.validateManagedWorktreePath(stateDir, args.WorktreePath); err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, args.TaskID, args.PermissionMode, false)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	iso := strings.ToLower(strings.TrimSpace(args.Isolation))
	if iso == "" && strings.TrimSpace(args.WorktreePath) != "" {
		if worktree.IsManagedTaskDirPath(stateDir, args.WorktreePath) {
			iso = worktree.IsolationTempDir
		} else {
			iso = worktree.IsolationWorktree
		}
	}
	if err := worktree.Cleanup(ctx, s.wtLocker, worktree.CleanupRequest{
		TaskID:        args.TaskID,
		StateDir:      stateDir,
		Isolation:     iso,
		Workdir:       baseDir,
		WorktreePath:  strings.TrimSpace(args.WorktreePath),
		Branch:        strings.TrimSpace(args.Branch),
		BaseRef:       strings.TrimSpace(args.BaseRef),
		CheckpointRef: strings.TrimSpace(args.CheckpointRef),
		KeepBranch:    args.KeepBranch,
	}); err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return meshJSONRPCResult(map[string]any{"removed": true})
}

func (s *meshProjectRPCServer) rpcWorktreeEnsureTarget(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeEnsureTargetArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_ensure_target args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, "", args.PermissionMode, true)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	res, err := worktree.EnsureTargetWorktree(ctx, s.wtLocker, worktree.EnsureTargetRequest{
		StateDir:     stateDir,
		RepoDir:      baseDir,
		RippleID:     args.RippleID,
		TargetBranch: args.TargetBranch,
		TitleOrGoal:  args.TitleOrGoal,
		AutoBranch:   args.AutoBranch,
		SetupCmd:     args.SetupCmd,
	})
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return meshJSONRPCResult(res)
}

func (s *meshProjectRPCServer) rpcWorktreeCleanupTarget(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeCleanupTargetArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid worktree_cleanup_target args"}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	if strings.TrimSpace(args.TargetWorktreePath) == "" {
		return meshJSONRPCResult(map[string]any{"removed": false})
	}
	if !worktree.IsManagedWorktreePath(stateDir, args.TargetWorktreePath) {
		return node.Result{OK: false, Error: fmt.Sprintf("targetWorktreePath %q is outside node managed worktree directory", args.TargetWorktreePath)}
	}
	baseDir, err := s.resolveWorktreeBaseDir(peer, args.WorkspaceID, args.Workdir, "", args.PermissionMode, false)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	if err := worktree.CleanupTargetWorktree(ctx, s.wtLocker, worktree.CleanupTargetRequest{
		StateDir:           stateDir,
		RepoRoot:           baseDir,
		TargetWorktreePath: strings.TrimSpace(args.TargetWorktreePath),
		TargetBranch:       strings.TrimSpace(args.TargetBranch),
		DeleteBranch:       args.DeleteBranch,
	}); err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return meshJSONRPCResult(map[string]any{"removed": true})
}

func (s *meshProjectRPCServer) rpcWorktreeList(ctx context.Context, peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args node.WorktreeListArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return node.Result{OK: false, Error: "invalid worktree_list args"}
		}
	}
	stateDir, err := s.worktreeStateDir()
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	knownPaths := make(map[string]bool)
	for _, p := range args.ProtectedPaths {
		if c := worktree.EvalCleanPath(p); c != "" {
			knownPaths[c] = true
		}
	}
	items := make([]node.WorktreeStatusItem, 0, len(args.Items))
	for _, spec := range args.Items {
		wtPath := strings.TrimSpace(spec.WorktreePath)
		if wtPath != "" {
			if err := s.validateManagedWorktreePath(stateDir, wtPath); err != nil {
				continue
			}
			knownPaths[worktree.EvalCleanPath(wtPath)] = true
		}
		baseDir, _ := s.resolveWorktreeBaseDir(peer, spec.WorkspaceID, spec.Workdir, spec.TaskID, spec.PermissionMode, false)
		st := node.WorktreeStatusItem{TaskID: spec.TaskID, Path: wtPath, Branch: strings.TrimSpace(spec.Branch), Kind: strings.ToLower(strings.TrimSpace(spec.Isolation))}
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
	var orphans []node.WorktreeStatusItem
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
			item := node.WorktreeStatusItem{Path: full, Exists: true, Orphan: true, Kind: kind}
			if info != nil {
				item.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339)
			}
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
	return meshJSONRPCResult(node.WorktreeListRPCResult{Items: items, Orphans: orphans})
}
