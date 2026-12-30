package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/worktree"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (h *Hub) remoteNodeSupportsWorktrees(ctx context.Context, deviceID string) (node.NodeInfo, bool, error) {
	info, err := h.validateRemoteAgentNodeWithContext(ctx, deviceID)
	if err != nil {
		return node.NodeInfo{}, false, err
	}
	return info, info.HasCapability(protocol.CapNodeWorktrees), nil
}
func (h *Hub) callNodeWorktreeRPC(ctx context.Context, deviceID, action string, args, out any, timeout time.Duration) error {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	zzIf(timeout <= 0, func() { timeout = 45 * time.Second })
	res, err := h.callRemoteNodeRPC(ctx, deviceID, node.PermAgent, action, args, timeout)
	if err != nil {
		return err
	}
	if res == nil {
		return fmt.Errorf("remote node %q returned empty result for %s", deviceID, action)
	}
	if !res.OK {
		msg := strings.TrimSpace(res.Error)
		zzIf(msg == "", func() { msg = fmt.Sprintf("remote %s failed on device %q", action, deviceID) })
		if strings.TrimSpace(res.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized {
			return &protocol.WorkspaceNotAuthorizedError{Path: strings.TrimSpace(res.ErrorPath), Message: msg}
		}
		return errors.New(msg)
	}
	if out != nil && strings.TrimSpace(res.Output) != "" {
		if err := json.Unmarshal([]byte(res.Output), out); err != nil {
			return fmt.Errorf("decode remote %s output: %w", action, err)
		}
	}
	return nil
}
func (h *Hub) effectiveTaskPermissionMode(task state.BotTask) string {
	if norm, err := config.NormalizePermissionMode(task.PermissionMode); err == nil && norm != "" {
		return norm
	}
	if bid := strings.TrimSpace(task.BotID); bid != "" {
		if bot, ok := h.GetBot(bid); ok {
			return bot.EffectivePermissionMode()
		}
	}
	return h.DefaultPermissionMode()
}

func (h *Hub) prepareRemoteTaskIsolation(ctx context.Context, task *state.BotTask, autoWorktree, includeDirty bool, setupCmd, projectID, fromRef, explicitBranch string) error {
	if task == nil {
		return nil
	}
	iso := strings.ToLower(strings.TrimSpace(task.Isolation))
	if iso == "" && !autoWorktree {
		return nil
	}
	_, supported, err := h.remoteNodeSupportsWorktrees(ctx, task.DeviceID)
	if err != nil {
		return err
	}
	if !supported {
		if iso == state.TaskIsolationWorktree || iso == state.TaskIsolationTempDir {
			return &protocol.UpgradeError{Code: protocol.ErrCodeNodeUpgradeRequired, RequiredCapability: protocol.CapNodeWorktrees, Message: fmt.Sprintf("remote node %q is outdated and does not support isolated worktrees; upgrade the node or pass isolation=current", task.DeviceID)}
		}
		zzIf(autoWorktree, func() { task.Isolation = state.TaskIsolationCurrent })
		return nil
	}
	timeout := 60 * time.Second
	zzIf(strings.TrimSpace(setupCmd) != "", func() { timeout = taskWorktreeSetupTimeout + 30*time.Second })
	var out node.WorktreePrepareResult
	prepArgs := node.WorktreePrepareArgs{TaskID: task.ID, WorkspaceID: task.WorkspaceID, Workdir: task.Workdir, PermissionMode: h.effectiveTaskPermissionMode(*task), Isolation: iso, AutoWorktree: autoWorktree, ExplicitBranch: strings.TrimSpace(explicitBranch), Title: task.Title, RippleID: task.RippleID, Alias: task.Alias, IncludeDirty: includeDirty, FromRef: strings.TrimSpace(fromRef), RefNamespace: h.ProjectRefNamespace(projectID), SetupCmd: strings.TrimSpace(setupCmd)}
	if err := h.callNodeWorktreeRPC(ctx, task.DeviceID, "worktree_prepare", prepArgs, &out, timeout); err != nil {
		if werr, isWSUnauth := protocol.AsWorkspaceNotAuthorized(err); isWSUnauth {
			if iso == "" && autoWorktree {
				// Opportunistic auto-worktree probe must not synchronously block SpawnTask
				// waiting for human folder approval; let the background task turn handle
				// workspace authorization asynchronously.
				task.Isolation = state.TaskIsolationCurrent
				return nil
			}
			targetPath := strings.TrimSpace(werr.Path)
			if targetPath == "" {
				targetPath = strings.TrimSpace(task.Workdir)
			}
			if targetPath == "" {
				targetPath = strings.TrimSpace(task.WorkspaceID)
			}
			if authErr := h.HandleWorkspaceNotAuthorized(ctx, WorkspaceAuthPromptRequest{
				BotID:       task.BotID,
				TaskID:      task.ID,
				TaskKind:    task.Kind,
				Trigger:     task.Trigger,
				TaskTitle:   task.Title,
				TaskSummary: task.Prompt,
				DeviceID:    task.DeviceID,
				Path:        targetPath,
			}, err); authErr != nil {
				return authErr
			}
			if retryErr := h.callNodeWorktreeRPC(ctx, task.DeviceID, "worktree_prepare", prepArgs, &out, timeout); retryErr != nil {
				return retryErr
			}
		} else {
			return err
		}
	}
	zzIf(out.Isolation != "", func() { task.Isolation = out.Isolation })
	task.WorktreePath, task.WorktreeBranch, task.BaseRef = out.WorktreePath, out.Branch, out.BaseRef
	zzIf(strings.TrimSpace(task.Workdir) == "" && strings.TrimSpace(out.BaseDir) != "", func() { task.Workdir = strings.TrimSpace(out.BaseDir) })
	return nil
}
func (h *Hub) cleanupRemoteTaskIsolation(ctx context.Context, task state.BotTask, keepBranch bool) error {
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()
	_, supported, err := h.remoteNodeSupportsWorktrees(cleanCtx, task.DeviceID)
	if err != nil {
		return err
	}
	if !supported {
		return nil
	}
	return h.callNodeWorktreeRPC(cleanCtx, task.DeviceID, "worktree_remove", node.WorktreeRemoveArgs{TaskID: task.ID, Isolation: task.Isolation, WorkspaceID: task.WorkspaceID, Workdir: task.Workdir, PermissionMode: h.effectiveTaskPermissionMode(task), WorktreePath: task.WorktreePath, Branch: task.WorktreeBranch, BaseRef: task.BaseRef, CheckpointRef: task.CheckpointRef, KeepBranch: keepBranch}, nil, taskCleanupTimeout)
}
func (h *Hub) captureRemoteTaskCheckpoint(ctx context.Context, task *state.BotTask) error {
	if task == nil || task.Isolation != state.TaskIsolationWorktree && task.Isolation != state.TaskIsolationCurrent {
		return nil
	}
	_, supported, err := h.remoteNodeSupportsWorktrees(ctx, task.DeviceID)
	if err != nil {
		return err
	}
	if !supported {
		return nil
	}
	var out node.WorktreeCheckpointResult
	if err := h.callNodeWorktreeRPC(ctx, task.DeviceID, "worktree_checkpoint", node.WorktreeCheckpointArgs{TaskID: task.ID, Isolation: task.Isolation, WorkspaceID: task.WorkspaceID, Workdir: task.Workdir, PermissionMode: h.effectiveTaskPermissionMode(*task), WorktreePath: task.WorktreePath, BaseRef: task.BaseRef}, &out, 30*time.Second); err != nil {
		return err
	}
	if out.CheckpointRef != "" {
		if h.store != nil {
			if err := h.store.UpdateBotTaskCheckpoint(task.ID, out.CheckpointRef); err != nil && !errors.Is(err, state.ErrTaskNotFound) {
				return err
			}
		}
		task.CheckpointRef = out.CheckpointRef
	}
	return nil
}
func (h *Hub) getRemoteTaskDiff(ctx context.Context, task state.BotTask) (*TaskDiffResult, error) {
	_, supported, err := h.remoteNodeSupportsWorktrees(ctx, task.DeviceID)
	if err != nil {
		return nil, err
	}
	if !supported {
		return nil, &protocol.UpgradeError{Code: protocol.ErrCodeNodeUpgradeRequired, RequiredCapability: protocol.CapNodeWorktrees, Message: fmt.Sprintf("remote node %q is outdated and does not support worktree diff", task.DeviceID)}
	}
	var wtDiff worktree.DiffResult
	if err := h.callNodeWorktreeRPC(ctx, task.DeviceID, "worktree_diff", node.WorktreeDiffArgs{TaskID: task.ID, Isolation: task.Isolation, WorkspaceID: task.WorkspaceID, Workdir: task.Workdir, PermissionMode: h.effectiveTaskPermissionMode(task), WorktreePath: task.WorktreePath, Branch: task.WorktreeBranch, BaseRef: task.BaseRef, CheckpointRef: task.CheckpointRef}, &wtDiff, taskDiffTimeout); err != nil {
		return nil, err
	}
	files := make([]TaskDiffFile, 0, len(wtDiff.Files))
	for _, f := range wtDiff.Files {
		files = append(files, TaskDiffFile{Path: f.Path, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Binary: f.Binary})
	}
	return &TaskDiffResult{TaskID: wtDiff.TaskID, Branch: wtDiff.Branch, WorktreePath: wtDiff.WorktreePath, CheckpointRef: wtDiff.CheckpointRef, Files: files, Patch: wtDiff.Patch, Truncated: wtDiff.Truncated}, nil
}
func convertWorktreeLandResult(in *worktree.LandResult) *TaskLandResult {
	if in == nil {
		return nil
	}
	return &TaskLandResult{TaskID: in.TaskID, Landed: in.Landed, Clean: in.Clean, Branch: in.Branch, TargetBranch: in.TargetBranch, CommitSHA: in.CommitSHA, AppliedFiles: append([]string{}, in.AppliedFiles...), Conflicts: append([]string{}, in.Conflicts...), RemovedWorktree: in.RemovedWorktree, PreservedBranch: in.PreservedBranch, Error: in.Error}
}
func (h *Hub) landRemoteTask(ctx context.Context, task state.BotTask, removeWorktree bool, targetDir, commitMessage string, landToMain bool) (*TaskLandResult, worktree.LandStateUpdate, error) {
	upd := worktree.LandStateUpdate{WorktreePath: task.WorktreePath, Branch: task.WorktreeBranch, BaseRef: task.BaseRef, CheckpointRef: task.CheckpointRef}
	_, supported, err := h.remoteNodeSupportsWorktrees(ctx, task.DeviceID)
	if err != nil {
		return nil, upd, err
	}
	if !supported {
		return nil, upd, &protocol.UpgradeError{Code: protocol.ErrCodeNodeUpgradeRequired, RequiredCapability: protocol.CapNodeWorktrees, Message: fmt.Sprintf("remote node %q is outdated and does not support worktree landing", task.DeviceID)}
	}
	var rpcRes node.WorktreeLandRPCResult
	if err := h.callNodeWorktreeRPC(ctx, task.DeviceID, "worktree_land", node.WorktreeLandArgs{TaskID: task.ID, Isolation: task.Isolation, WorkspaceID: task.WorkspaceID, Workdir: task.Workdir, PermissionMode: h.effectiveTaskPermissionMode(task), WorktreePath: task.WorktreePath, Branch: task.WorktreeBranch, BaseRef: task.BaseRef, CheckpointRef: task.CheckpointRef, TargetDir: strings.TrimSpace(targetDir), CommitMessage: strings.TrimSpace(commitMessage), RemoveWorktree: removeWorktree, LandToMain: landToMain}, &rpcRes, 90*time.Second); err != nil {
		return nil, upd, err
	}
	res := convertWorktreeLandResult(rpcRes.Result)
	if rpcRes.Conflict {
		msg := strings.TrimSpace(rpcRes.Error)
		zzIf(msg == "" && res != nil, func() { msg = res.Error })
		return res, rpcRes.State, fmt.Errorf("%w: %s", ErrLandConflict, msg)
	}
	if strings.TrimSpace(rpcRes.Error) != "" {
		return res, rpcRes.State, errors.New(rpcRes.Error)
	}
	if res == nil {
		return nil, rpcRes.State, errors.New("remote worktree_land returned empty result")
	}
	return res, rpcRes.State, nil
}
func (h *Hub) rollbackRemoteTask(ctx context.Context, task state.BotTask, removeWorktree bool) (*TaskRollbackResult, worktree.LandStateUpdate, error) {
	upd := worktree.LandStateUpdate{WorktreePath: task.WorktreePath, Branch: task.WorktreeBranch, BaseRef: task.BaseRef, CheckpointRef: task.CheckpointRef}
	_, supported, err := h.remoteNodeSupportsWorktrees(ctx, task.DeviceID)
	if err != nil {
		return nil, upd, err
	}
	if !supported {
		return nil, upd, &protocol.UpgradeError{Code: protocol.ErrCodeNodeUpgradeRequired, RequiredCapability: protocol.CapNodeWorktrees, Message: fmt.Sprintf("remote node %q is outdated and does not support worktree rollback", task.DeviceID)}
	}
	var rpcRes node.WorktreeRollbackRPCResult
	if err := h.callNodeWorktreeRPC(ctx, task.DeviceID, "worktree_rollback", node.WorktreeRollbackArgs{TaskID: task.ID, Isolation: task.Isolation, WorkspaceID: task.WorkspaceID, Workdir: task.Workdir, PermissionMode: h.effectiveTaskPermissionMode(task), WorktreePath: task.WorktreePath, Branch: task.WorktreeBranch, BaseRef: task.BaseRef, CheckpointRef: task.CheckpointRef, RemoveWorktree: removeWorktree}, &rpcRes, 60*time.Second); err != nil {
		return nil, upd, err
	}
	var res *TaskRollbackResult
	if rpcRes.Result != nil {
		res = &TaskRollbackResult{TaskID: rpcRes.Result.TaskID, RolledBack: rpcRes.Result.RolledBack, RemovedWorktree: rpcRes.Result.RemovedWorktree, Branch: rpcRes.Result.Branch, WorktreePath: rpcRes.Result.WorktreePath}
	} else {
		res = &TaskRollbackResult{TaskID: task.ID, RolledBack: true, Branch: task.WorktreeBranch, WorktreePath: task.WorktreePath}
	}
	return res, rpcRes.State, nil
}
func (h *Hub) ensureRemoteRippleTargetWorktree(ctx context.Context, deviceID, workspaceID, workdir, permMode, rippleID, targetBranch, titleOrGoal string, autoBranch bool, setupCmd string) (*worktree.EnsureTargetResult, error) {
	_, supported, err := h.remoteNodeSupportsWorktrees(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	if !supported {
		if strings.TrimSpace(targetBranch) == "" && autoBranch {
			return &worktree.EnsureTargetResult{}, nil
		}
		return nil, &protocol.UpgradeError{Code: protocol.ErrCodeNodeUpgradeRequired, RequiredCapability: protocol.CapNodeWorktrees, Message: fmt.Sprintf("remote node %q is outdated and does not support target branch worktrees; upgrade the node or pass landToMain=true", deviceID)}
	}
	timeout := 60 * time.Second
	zzIf(strings.TrimSpace(setupCmd) != "", func() { timeout = taskWorktreeSetupTimeout + 30*time.Second })
	var out worktree.EnsureTargetResult
	if err := h.callNodeWorktreeRPC(ctx, deviceID, "worktree_ensure_target", node.WorktreeEnsureTargetArgs{RippleID: rippleID, WorkspaceID: workspaceID, Workdir: workdir, PermissionMode: strings.TrimSpace(permMode), TargetBranch: strings.TrimSpace(targetBranch), TitleOrGoal: strings.TrimSpace(titleOrGoal), AutoBranch: autoBranch, SetupCmd: strings.TrimSpace(setupCmd)}, &out, timeout); err != nil {
		return nil, err
	}
	return &out, nil
}
func (h *Hub) cleanupRemoteRippleTargetWorktree(ctx context.Context, deviceID, workspaceID, workdir, wtPath, targetBranch string, deleteBranch bool) error {
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()
	_, supported, err := h.remoteNodeSupportsWorktrees(cleanCtx, deviceID)
	if err != nil {
		return err
	}
	if !supported {
		return nil
	}
	return h.callNodeWorktreeRPC(cleanCtx, deviceID, "worktree_cleanup_target", node.WorktreeCleanupTargetArgs{WorkspaceID: workspaceID, Workdir: workdir, PermissionMode: h.DefaultPermissionMode(), TargetWorktreePath: strings.TrimSpace(wtPath), TargetBranch: strings.TrimSpace(targetBranch), DeleteBranch: deleteBranch}, nil, taskCleanupTimeout)
}
func (h *Hub) listRemoteWorktrees(ctx context.Context, deviceID string, items []node.WorktreeInspectSpec, protectedPaths []string) (*node.WorktreeListRPCResult, error) {
	_, supported, err := h.remoteNodeSupportsWorktrees(ctx, deviceID)
	if err != nil || !supported {
		return nil, err
	}
	var out node.WorktreeListRPCResult
	if err := h.callNodeWorktreeRPC(ctx, deviceID, "worktree_list", node.WorktreeListArgs{Items: items, ProtectedPaths: protectedPaths}, &out, 20*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}
