package hub

import (
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bot-hub/internal/worktree"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

type WorktreeTakeoverResult struct {
	TaskID          string                    `json:"taskId"`
	WorktreePath    string                    `json:"worktreePath"`
	Branch          string                    `json:"branch"`
	BaseRef         string                    `json:"baseRef"`
	HeadSHA         string                    `json:"headSha,omitempty"`
	SnapshotSHA     string                    `json:"snapshotSha,omitempty"`
	RestoredDirtyWT bool                      `json:"restoredDirtyWt,omitempty"`
	WorktreeSync    *state.WorktreeSyncStatus `json:"worktreeSync,omitempty"`
}

// hubWorktreeTakeoverRegistry stores per-hub takeover metadata keyed by taskID
// without modifying the core Hub struct (minimizing merge surface).
var hubWorktreeTakeoverMeta sync.Map // map[*Hub]*sync.Map (taskID -> *state.WorktreeSyncStatus)

func (h *Hub) worktreeTakeoverStore() *sync.Map {
	if h == nil {
		return nil
	}
	if v, ok := hubWorktreeTakeoverMeta.Load(h); ok {
		return v.(*sync.Map)
	}
	m := &sync.Map{}
	actual, _ := hubWorktreeTakeoverMeta.LoadOrStore(h, m)
	return actual.(*sync.Map)
}

func (h *Hub) recordWorktreeTakeoverStatus(taskID string, st *state.WorktreeSyncStatus) {
	store := h.worktreeTakeoverStore()
	if store == nil || strings.TrimSpace(taskID) == "" || st == nil {
		return
	}
	store.Store(strings.TrimSpace(taskID), state.CloneWorktreeSyncStatus(st))
}

func (h *Hub) lookupWorktreeTakeoverStatus(taskID string) *state.WorktreeSyncStatus {
	store := h.worktreeTakeoverStore()
	if store == nil || strings.TrimSpace(taskID) == "" {
		return nil
	}
	if v, ok := store.Load(strings.TrimSpace(taskID)); ok {
		if st, ok := v.(*state.WorktreeSyncStatus); ok {
			return state.CloneWorktreeSyncStatus(st)
		}
	}
	return nil
}

func (h *Hub) clearWorktreeTakeoverStatus(taskID string) {
	store := h.worktreeTakeoverStore()
	if store == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	store.Delete(strings.TrimSpace(taskID))
}

func isOfflineNodeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNodeOffline) {
		return true
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "revoked") || strings.Contains(lower, "permission") || strings.Contains(lower, "prioritytier") {
		return false
	}
	return strings.Contains(lower, "is offline") ||
		strings.Contains(lower, "is unavailable") ||
		strings.Contains(lower, "not connected") ||
		strings.Contains(lower, "unreachable") ||
		strings.Contains(lower, "device offline") ||
		strings.Contains(lower, "node not found") ||
		(strings.Contains(lower, "remote device") && strings.Contains(lower, "not found")) ||
		strings.Contains(lower, "unknown node") ||
		strings.Contains(lower, "not registered")
}

func (h *Hub) displayHostName(hostID string) string {
	id := strings.TrimSpace(hostID)
	if id == "" || strings.EqualFold(id, "local") {
		if h != nil {
			if localID := strings.TrimSpace(h.localProjectNodeID()); localID != "" {
				return localID
			}
		}
		return "local"
	}
	if h != nil && h.nodes != nil {
		if info, ok := h.nodes.Get(id); ok && strings.TrimSpace(info.Name) != "" {
			return strings.TrimSpace(info.Name)
		}
	}
	return id
}

func formatOfflineUnsyncedTailWarning(originHostLabel, syncedAt string) string {
	host := cmp.Or(strings.TrimSpace(originHostLabel), "origin host")
	if ts := strings.TrimSpace(syncedAt); ts != "" {
		return fmt.Sprintf("Origin host %s is offline; using last synced worktree copy from %s. Final-second uncommitted changes before disconnect may remain unsynced on %s.", host, ts, host)
	}
	return fmt.Sprintf("Origin host %s is offline; using synced worktree copy. Final-second uncommitted changes before disconnect may remain unsynced on %s.", host, host)
}

func (h *Hub) buildOfflineReplicaSyncStatus(originHostID, stateKind, sourceKind string, snap *project.SyncedTaskWorktreeState) *state.WorktreeSyncStatus {
	originID := strings.TrimSpace(originHostID)
	if originID == "" && snap != nil {
		originID = strings.TrimSpace(snap.SourceNodeID)
	}
	hostName := h.displayHostName(originID)
	st := &state.WorktreeSyncStatus{
		State:               stateKind,
		Source:              sourceKind,
		OriginHostID:        originID,
		OriginHostName:      hostName,
		OriginOffline:       true,
		MayHaveUnsyncedTail: true,
		WarningCode:         state.WorktreeSyncWarningOfflineUnsyncedTail,
	}
	if snap != nil {
		st.SyncedAt = snap.SyncedAt
		st.HeadSHA = snap.HeadSHA
		st.SnapshotSHA = snap.SnapshotSHA
		st.HasUncommittedWIP = snap.HasUncommittedWIP
	}
	st.Warning = formatOfflineUnsyncedTailWarning(hostName, st.SyncedAt)
	return st
}

func (h *Hub) resolveProjectAndLocalMountForTask(task state.BotTask) (proj project.ProjectConfig, localMountDir string, ok bool) {
	if h == nil {
		return project.ProjectConfig{}, "", false
	}
	if pid := strings.TrimSpace(task.ProjectID); pid != "" {
		if p, found := h.findProjectConfig(pid); found {
			proj = p
			ok = true
		}
	}
	if !ok {
		if p, _, found := h.resolveProjectForMount(task.DeviceID, task.WorkspaceID, task.Workdir); found {
			proj = p
			ok = true
		}
	}
	if !ok && strings.TrimSpace(task.RippleID) != "" && h.store != nil {
		if r, rFound, _ := h.store.GetRipple(task.RippleID); rFound {
			if pid := strings.TrimSpace(r.ProjectID); pid != "" {
				if p, found := h.findProjectConfig(pid); found {
					proj = p
					ok = true
				}
			}
		}
	}
	if !ok {
		// Last-resort match against local mounted project workspaces by workspace ID or path.
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) == "" {
				continue
			}
			if (task.WorkspaceID != "" && ws.ID == task.WorkspaceID) ||
				(task.Workdir != "" && evalCleanPath(ws.Path) == evalCleanPath(task.Workdir)) {
				if p, found := h.findProjectConfig(ws.ProjectID); found {
					proj = p
					localMountDir = ws.Path
					ok = true
					break
				}
			}
		}
	}
	if !ok {
		return project.ProjectConfig{}, "", false
	}
	if localMountDir == "" {
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) == proj.ID && strings.TrimSpace(ws.Path) != "" {
				if info, serr := os.Stat(ws.Path); serr == nil && info.IsDir() {
					localMountDir = ws.Path
					break
				}
			}
		}
	}
	return proj, localMountDir, true
}

func (h *Hub) taskOriginNodeHint(task state.BotTask) string {
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		return strings.TrimSpace(task.DeviceID)
	}
	if origin := strings.TrimSpace(task.OriginHost); origin != "" &&
		!strings.EqualFold(origin, "local") &&
		!strings.EqualFold(origin, h.selfCanonicalScheduleID()) &&
		!strings.EqualFold(origin, h.localProjectNodeID()) {
		return origin
	}
	if task.Placement != nil {
		if id := strings.TrimSpace(task.Placement.TargetDeviceID); id != "" && !strings.EqualFold(id, "local") && id != h.localProjectNodeID() {
			return id
		}
		if id := strings.TrimSpace(task.Placement.AgentHostID); id != "" && !strings.EqualFold(id, "local") && id != h.localProjectNodeID() {
			return id
		}
	}
	return ""
}

func (h *Hub) fastFetchLocalMountFromMirror(ctx context.Context, proj project.ProjectConfig, localMountDir string) {
	if h == nil || h.mirrors == nil || strings.TrimSpace(localMountDir) == "" {
		return
	}
	if !h.mirrors.MirrorExists(proj.ID) {
		return
	}
	mirrorPath, err := h.mirrors.MirrorPath(proj.ID)
	if err != nil || mirrorPath == "" {
		return
	}
	if busy, _ := project.IsRepoBusy(localMountDir); busy {
		return
	}
	fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, _ = project.FetchNodeRefs(fctx, project.FetchOptions{
		Dir:             localMountDir,
		SelfNodeID:      h.localProjectNodeID(),
		RemoteName:      project.DefaultRemoteName,
		RemoteURL:       mirrorPath,
		RefNamespace:    proj.Relay.EffectiveRefNamespace(),
		AutoFastForward: project.AutoFFOff,
	})
}

func (h *Hub) resolveSyncedTaskWorktreeForHub(ctx context.Context, task state.BotTask, needLocalCheckout bool) (proj project.ProjectConfig, repoDir string, isBare bool, snap *project.SyncedTaskWorktreeState, err error) {
	proj, localMountDir, ok := h.resolveProjectAndLocalMountForTask(task)
	if !ok {
		return project.ProjectConfig{}, "", false, nil, fmt.Errorf("project for task %q is not mounted or configured on this host", task.ID)
	}
	originHint := h.taskOriginNodeHint(task)
	ns := proj.Relay.EffectiveRefNamespace()

	if localMountDir != "" {
		h.fastFetchLocalMountFromMirror(ctx, proj, localMountDir)
		s, serr := project.ResolveSyncedTaskWorktree(ctx, project.ResolveSyncedTaskWorktreeOptions{
			RepoDir:      localMountDir,
			IsBareMirror: false,
			RefNamespace: ns,
			SourceNodeID: originHint,
			TaskID:       task.ID,
			Branch:       task.WorktreeBranch,
			WorktreePath: task.WorktreePath,
		})
		if serr == nil && s != nil && s.Found {
			return proj, localMountDir, false, s, nil
		}
		if originHint != "" {
			// Retry without restricting nodeID in case peer ID alias differs from device ID.
			s2, serr2 := project.ResolveSyncedTaskWorktree(ctx, project.ResolveSyncedTaskWorktreeOptions{
				RepoDir:      localMountDir,
				IsBareMirror: false,
				RefNamespace: ns,
				TaskID:       task.ID,
				Branch:       task.WorktreeBranch,
				WorktreePath: task.WorktreePath,
			})
			if serr2 == nil && s2 != nil && s2.Found {
				return proj, localMountDir, false, s2, nil
			}
		}
	}

	if !needLocalCheckout && h.mirrors != nil && h.mirrors.MirrorExists(proj.ID) {
		if mirrorPath, merr := h.mirrors.MirrorPath(proj.ID); merr == nil && mirrorPath != "" {
			s, serr := project.ResolveSyncedTaskWorktree(ctx, project.ResolveSyncedTaskWorktreeOptions{
				RepoDir:      mirrorPath,
				IsBareMirror: true,
				RefNamespace: ns,
				SourceNodeID: originHint,
				TaskID:       task.ID,
				Branch:       task.WorktreeBranch,
				WorktreePath: task.WorktreePath,
			})
			if serr == nil && s != nil && s.Found {
				return proj, mirrorPath, true, s, nil
			}
			if originHint != "" {
				s2, serr2 := project.ResolveSyncedTaskWorktree(ctx, project.ResolveSyncedTaskWorktreeOptions{
					RepoDir:      mirrorPath,
					IsBareMirror: true,
					RefNamespace: ns,
					TaskID:       task.ID,
					Branch:       task.WorktreeBranch,
					WorktreePath: task.WorktreePath,
				})
				if serr2 == nil && s2 != nil && s2.Found {
					return proj, mirrorPath, true, s2, nil
				}
			}
		}
	}

	if needLocalCheckout && localMountDir == "" {
		return proj, "", false, nil, fmt.Errorf("project %q is not mounted locally on this host for worktree takeover", proj.ID)
	}
	return proj, localMountDir, false, nil, fmt.Errorf("no synced worktree copy found on this host for task %q (branch %q)", task.ID, task.WorktreeBranch)
}

// getSyncedTaskDiff computes a TaskDiffResult directly from synced mirror or local tracking refs
// when the task's origin host is offline or its local worktree directory is on another machine.
func (h *Hub) getSyncedTaskDiff(ctx context.Context, task state.BotTask) (*TaskDiffResult, error) {
	_, repoDir, isBare, snap, err := h.resolveSyncedTaskWorktreeForHub(ctx, task, false)
	if err != nil {
		return nil, err
	}
	baseSHA := strings.TrimSpace(snap.BaseSHA)
	if baseSHA == "" {
		baseSHA = emptyGitTreeSHA
	}
	targetSHA := strings.TrimSpace(snap.SnapshotSHA)
	if targetSHA == "" {
		targetSHA = strings.TrimSpace(snap.HeadSHA)
	}
	if targetSHA == "" {
		return nil, fmt.Errorf("synced worktree state for task %q has no commit snapshot", task.ID)
	}

	excludes := append([]string{"--", "."}, pebbleGitExcludePathspecs()...)
	metaArgs := append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseSHA, targetSHA), excludes...)
	metaRaw, _, err := runGitRaw(ctx, repoDir, nil, 0, metaArgs...)
	if err != nil {
		return nil, err
	}
	patchArgs := append(deterministicGitDiffArgs("--binary", "--no-color", baseSHA, targetSHA), excludes...)
	patchRaw, truncated, err := runGitRaw(ctx, repoDir, nil, maxTaskDiffBytes, patchArgs...)
	if err != nil {
		return nil, err
	}
	files, _ := parseRawNumstatZ(metaRaw)

	sourceKind := state.WorktreeSyncSourceSyncedReplica
	if isBare {
		sourceKind = state.WorktreeSyncSourceSyncedMirror
	}
	originID := cmp.Or(h.taskOriginNodeHint(task), snap.SourceNodeID)
	syncStatus := h.buildOfflineReplicaSyncStatus(originID, state.WorktreeSyncStateOfflineReplica, sourceKind, snap)

	return &TaskDiffResult{
		TaskID:        task.ID,
		Branch:        cmp.Or(task.WorktreeBranch, snap.Branch),
		WorktreePath:  task.WorktreePath,
		CheckpointRef: cmp.Or(snap.SnapshotRef, task.CheckpointRef),
		Files:         files,
		Patch:         string(patchRaw),
		Truncated:     truncated,
		WorktreeSync:  syncStatus,
	}, nil
}

// TakeoverTaskWorktree materializes the latest synced copy of an offline host's worktree task
// directly on the current online host (zero push/pull), preserving commits, branch, uncommitted
// additions/modifications/deletions, and task baseline ref so development or landing can continue.
func (h *Hub) TakeoverTaskWorktree(ctx context.Context, taskID string) (*WorktreeTakeoverResult, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	taskID = strings.TrimSpace(taskID)
	releaseOp, err := h.AcquireTaskOp(taskID, "takeover", true)
	if err != nil {
		return nil, err
	}
	defer releaseOp()

	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	res, err := h.takeoverTaskWorktreeLocked(ctx, &task)
	if err != nil {
		return nil, err
	}
	releaseOp()
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	if strings.TrimSpace(task.RippleID) != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	return res, nil
}

func (h *Hub) takeoverTaskWorktreeLocked(ctx context.Context, task *state.BotTask) (*WorktreeTakeoverResult, error) {
	if task == nil {
		return nil, errors.New("task is required")
	}
	if task.Isolation != state.TaskIsolationWorktree && strings.TrimSpace(task.WorktreeBranch) == "" {
		return nil, errors.New("task does not use worktree isolation")
	}
	proj, localMountDir, _, snap, err := h.resolveSyncedTaskWorktreeForHub(ctx, *task, true)
	if err != nil {
		return nil, err
	}
	originID := cmp.Or(h.taskOriginNodeHint(*task), snap.SourceNodeID)
	locker := worktree.NewLocker()
	unlockRepo := h.lockRepos(localMountDir)
	mat, err := worktree.MaterializeSyncedWorktree(ctx, locker, worktree.MaterializeSyncedRequest{
		TaskID:      task.ID,
		StateDir:    h.stateDir(),
		BaseDir:     localMountDir,
		Branch:      cmp.Or(task.WorktreeBranch, snap.Branch),
		BaseSHA:     snap.BaseSHA,
		HeadSHA:     snap.HeadSHA,
		SnapshotSHA: snap.SnapshotSHA,
	})
	unlockRepo()
	if err != nil {
		return nil, err
	}

	syncStatus := h.buildOfflineReplicaSyncStatus(originID, state.WorktreeSyncStateTakenOver, state.WorktreeSyncSourceMaterializedTakeover, snap)
	h.recordWorktreeTakeoverStatus(task.ID, syncStatus)

	localWSID := ""
	for _, ws := range h.snapshotLocalWorkspaces() {
		if strings.TrimSpace(ws.ProjectID) == proj.ID && evalCleanPath(ws.Path) == evalCleanPath(localMountDir) {
			localWSID = ws.ID
			break
		}
	}

	task.DeviceID = "local"
	if selfHost := strings.TrimSpace(h.selfCanonicalScheduleID()); selfHost != "" {
		task.OriginHost = selfHost
	}
	h.clearRemoteLiveTask(task.ID)
	task.ProjectID = cmp.Or(task.ProjectID, proj.ID)
	if localWSID != "" {
		task.WorkspaceID = localWSID
	}
	task.Workdir = localMountDir
	task.Isolation = state.TaskIsolationWorktree
	task.WorktreePath = mat.WorktreePath
	task.WorktreeBranch = mat.Branch
	task.BaseRef = mat.BaseRef
	task.CheckpointRef = ""
	task.RuntimeSessionID = "" // runtime session IDs are host-local per distributed-and-desktop.md
	if task.RecoverySummary == "" {
		task.RecoverySummary = syncStatus.Warning
	} else if !strings.Contains(task.RecoverySummary, "unsynced") {
		task.RecoverySummary = strings.TrimSpace(task.RecoverySummary) + "\n" + syncStatus.Warning
	}
	if task.Status == state.TaskStatusPausedOffline ||
		(task.Status == state.TaskStatusFailed && task.RecoveryState == state.TaskRecoveryDeviceOffline) ||
		(task.Status == state.TaskStatusWaitingConfirm && task.RecoveryState == state.TaskRecoveryDeviceOffline) {
		task.Status = state.TaskStatusWaiting
		task.Error = ""
		task.FinishedAt = ""
		task.CurrentAction = ""
		task.RecoveryState = ""
	}
	task.WorktreeSync = state.CloneWorktreeSyncStatus(syncStatus)

	if err := h.store.UpdateBotTask(*task); err != nil {
		return nil, err
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventNotice, map[string]any{
		"action":              "worktree_takeover",
		"originHostId":        syncStatus.OriginHostID,
		"originHostName":      syncStatus.OriginHostName,
		"syncedAt":            syncStatus.SyncedAt,
		"branch":              mat.Branch,
		"headSha":             mat.HeadSHA,
		"snapshotSha":         mat.SnapshotSHA,
		"restoredDirtyWt":     mat.RestoredDirtyWT,
		"mayHaveUnsyncedTail": true,
		"warningCode":         syncStatus.WarningCode,
		"warning":             syncStatus.Warning,
	})
	h.triggerBestEffortProjectPush(proj.ID, "local", localWSID, localMountDir)

	return &WorktreeTakeoverResult{
		TaskID:          task.ID,
		WorktreePath:    mat.WorktreePath,
		Branch:          mat.Branch,
		BaseRef:         mat.BaseRef,
		HeadSHA:         mat.HeadSHA,
		SnapshotSHA:     mat.SnapshotSHA,
		RestoredDirtyWT: mat.RestoredDirtyWT,
		WorktreeSync:    syncStatus,
	}, nil
}

// landTaskFromSyncedReplica lands an offline host's synced worktree changes directly
// onto the surviving online host (target branch, main workspace, or preserved task branch)
// without waiting for the offline host to come back online.
func (h *Hub) landTaskFromSyncedReplica(ctx context.Context, task *state.BotTask, removeWorktree bool, targetDir, commitMessage string, landToMain bool) (*TaskLandResult, error) {
	if task == nil {
		return nil, errors.New("task is required")
	}
	proj, localMountDir, _, snap, err := h.resolveSyncedTaskWorktreeForHub(ctx, *task, true)
	if err != nil {
		return nil, err
	}
	originID := cmp.Or(h.taskOriginNodeHint(*task), snap.SourceNodeID)
	syncStatus := h.buildOfflineReplicaSyncStatus(originID, state.WorktreeSyncStateOfflineReplica, state.WorktreeSyncSourceSyncedReplica, snap)

	mainRepo, ok := gitRepoTopLevel(ctx, localMountDir)
	if !ok {
		return nil, fmt.Errorf("local project mount %q is not a git repository", localMountDir)
	}
	canonicalMain, ok := gitMainRepoRoot(ctx, mainRepo)
	if !ok {
		canonicalMain = mainRepo
	}

	targetDir = strings.TrimSpace(targetDir)
	isTargetBranchMode := targetDir != ""
	isKeepBranchMode := !isTargetBranchMode && !landToMain
	destDir := mainRepo
	var targetBranch string

	if isTargetBranchMode {
		destTop, ok := gitRepoTopLevel(ctx, targetDir)
		if !ok {
			return nil, fmt.Errorf("target integration worktree %q is not a git repository", targetDir)
		}
		destDir = destTop
		if b, berr := runGit(ctx, destDir, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
			targetBranch = strings.TrimSpace(b)
		}
	} else if isKeepBranchMode {
		targetBranch = cmp.Or(strings.TrimSpace(task.WorktreeBranch), snap.Branch)
	}

	baseSHA := strings.TrimSpace(snap.BaseSHA)
	if baseSHA == "" {
		baseSHA = emptyGitTreeSHA
	}
	targetSHA := strings.TrimSpace(snap.SnapshotSHA)
	if targetSHA == "" {
		targetSHA = strings.TrimSpace(snap.HeadSHA)
	}
	if targetSHA == "" {
		return nil, fmt.Errorf("synced worktree state for task %q has no commit snapshot to land", task.ID)
	}

	res := &TaskLandResult{
		TaskID:       task.ID,
		Branch:       cmp.Or(task.WorktreeBranch, snap.Branch),
		TargetBranch: targetBranch,
		AppliedFiles: []string{},
		WorktreeSync: syncStatus,
	}

	unlockRepos := h.lockRepos(canonicalMain, mainRepo, destDir)
	defer unlockRepos()

	metaArgs := append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseSHA, targetSHA, "--", "."), pebbleGitExcludePathspecs()...)
	metaRaw, _, err := runGitRaw(ctx, canonicalMain, nil, 0, metaArgs...)
	if err != nil {
		return nil, err
	}
	files, gitlinks := parseRawNumstatZ(metaRaw)
	if len(gitlinks) > 0 {
		return nil, fmt.Errorf("cannot automatically land submodule/gitlink change (%s)", strings.Join(gitlinks, ", "))
	}

	preserveDeliveredBranch := false
	if isKeepBranchMode {
		branchName := cmp.Or(targetBranch, "pebble/"+sanitizeTaskPathSegment(task.ID))
		if len(files) == 0 {
			res.Landed, res.Clean = true, true
			if snap.HeadSHA != "" && snap.HeadSHA != baseSHA {
				if _, uerr := runGit(ctx, canonicalMain, nil, "update-ref", "refs/heads/"+branchName, snap.HeadSHA); uerr == nil {
					res.CommitSHA, preserveDeliveredBranch = snap.HeadSHA, true
				}
			}
		} else {
			headCommit := cmp.Or(snap.HeadSHA, targetSHA)
			finalSHA := headCommit
			if snap.HasUncommittedWIP && targetSHA != headCommit {
				snapTree, terr := runGit(ctx, canonicalMain, nil, "rev-parse", "--verify", targetSHA+"^{tree}")
				if terr != nil {
					return nil, fmt.Errorf("resolve synced snapshot tree: %w", terr)
				}
				msg := cmp.Or(strings.TrimSpace(commitMessage), defaultLandCommitMessage(*task, nil))
				gitEnv := []string{"GIT_AUTHOR_NAME=Pebble", "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_NAME=Pebble", "GIT_COMMITTER_EMAIL=pebble@local"}
				cArgs := []string{"commit-tree", strings.TrimSpace(snapTree), "-m", msg}
				if headCommit != "" {
					cArgs = append(cArgs, "-p", headCommit)
				}
				committedSHA, cerr := runGit(ctx, canonicalMain, gitEnv, cArgs...)
				if cerr != nil {
					return nil, fmt.Errorf("commit synced worktree changes on %s: %w", branchName, cerr)
				}
				finalSHA = strings.TrimSpace(committedSHA)
			}
			if _, uerr := runGit(ctx, canonicalMain, nil, "update-ref", "refs/heads/"+branchName, finalSHA); uerr != nil {
				return nil, fmt.Errorf("update delivered branch %s: %w", branchName, uerr)
			}
			res.CommitSHA, res.Landed, res.TargetBranch, preserveDeliveredBranch = finalSHA, true, branchName, true
			for _, f := range files {
				if f.Path != "" {
					res.AppliedFiles = append(res.AppliedFiles, f.Path)
				}
			}
			baseRefName := taskBaseRefName(task.ID)
			if _, uerr := runGit(ctx, canonicalMain, nil, "update-ref", baseRefName, finalSHA); uerr == nil {
				task.BaseRef = baseRefName
			}
		}
		if preserveDeliveredBranch {
			res.PreservedBranch = true
		} else {
			res.TargetBranch = ""
		}
	} else if len(files) == 0 {
		res.Landed, res.Clean = true, true
	} else {
		if checkStderr, checkErr := streamGitDiffApply(ctx, canonicalMain, baseSHA, targetSHA, destDir, false, true); checkErr == nil {
			if applyStderr, applyErr := streamGitDiffApply(ctx, canonicalMain, baseSHA, targetSHA, destDir, false, false); applyErr != nil {
				res.Landed, res.Error = false, applyStderr
				res.Conflicts = parseGitApplyConflicts(applyStderr)
				return res, applyErr
			}
		} else {
			if merged, conflicts, mergeMsg, mergeErr := tryThreeWayLand(ctx, canonicalMain, baseSHA, targetSHA, destDir); !merged {
				if len(conflicts) == 0 {
					conflicts = parseGitApplyConflicts(checkStderr)
				}
				errText := strings.TrimSpace(checkStderr)
				if mergeMsg != "" {
					errText = mergeMsg
				}
				if errText == "" && mergeErr != nil {
					errText = mergeErr.Error()
				}
				res.Landed, res.Error, res.Conflicts = false, errText, conflicts
				return res, fmt.Errorf("%w: %s", ErrLandConflict, errText)
			}
		}
		if isTargetBranchMode {
			sha, cerr := commitLandedTargetWorktree(ctx, destDir, commitMessage, *task)
			if cerr != nil {
				cleanCtx, cleanCancel := detachedGitContext(ctx, taskCleanupTimeout)
				_, _ = runGit(cleanCtx, destDir, nil, "reset", "--hard", "HEAD")
				_, _ = runGit(cleanCtx, destDir, nil, "clean", "-ffd")
				cleanCancel()
				return nil, fmt.Errorf("commit landed synced changes on %s: %w", targetBranch, cerr)
			}
			res.CommitSHA = sha
		}
		res.Landed = true
		for _, f := range files {
			if f.Path != "" {
				res.AppliedFiles = append(res.AppliedFiles, f.Path)
			}
		}
		baseRefName := taskBaseRefName(task.ID)
		if _, uerr := runGit(ctx, canonicalMain, nil, "update-ref", baseRefName, targetSHA); uerr == nil {
			task.BaseRef = baseRefName
		}
	}

	if removeWorktree {
		task.WorktreePath = ""
		if !preserveDeliveredBranch {
			task.WorktreeBranch = ""
		}
		task.CheckpointRef, task.BaseRef = "", ""
		res.RemovedWorktree = true
	}
	h.recordWorktreeTakeoverStatus(task.ID, syncStatus)
	task.WorktreeSync = state.CloneWorktreeSyncStatus(syncStatus)
	if err := h.store.UpdateBotTaskWorktree(task.ID, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef); err != nil {
		return nil, err
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":              task.Status,
		"landed":              res.Landed,
		"landedFromReplica":   true,
		"originHostId":        syncStatus.OriginHostID,
		"originHostName":      syncStatus.OriginHostName,
		"syncedAt":            syncStatus.SyncedAt,
		"mayHaveUnsyncedTail": true,
		"warningCode":         syncStatus.WarningCode,
		"warning":             syncStatus.Warning,
		"appliedFiles":        res.AppliedFiles,
		"targetBranch":        res.TargetBranch,
		"commitSha":           res.CommitSHA,
		"removedWorktree":     res.RemovedWorktree,
		"ts":                  time.Now().UTC().Format(time.RFC3339Nano),
	})
	h.triggerBestEffortProjectPush(proj.ID, "local", "", localMountDir)
	return res, nil
}

// hydrateTaskWorktreeSync populates WorktreeSync metadata and offline staleness warnings
// on task views so both Bots and UI clients see whether a worktree copy came from an
// offline host and may have final-second unsynced changes remaining on that host.
func (h *Hub) hydrateTaskWorktreeSync(t *state.BotTask) {
	if h == nil || t == nil {
		return
	}
	if t.Isolation != state.TaskIsolationWorktree && strings.TrimSpace(t.WorktreeBranch) == "" {
		return
	}
	if recorded := h.lookupWorktreeTakeoverStatus(t.ID); recorded != nil {
		t.WorktreeSync = recorded
		if recorded.MayHaveUnsyncedTail && recorded.Warning != "" && !strings.Contains(t.RecoverySummary, "unsynced") {
			if strings.TrimSpace(t.RecoverySummary) == "" {
				t.RecoverySummary = recorded.Warning
			} else {
				t.RecoverySummary = strings.TrimSpace(t.RecoverySummary) + "\n" + recorded.Warning
			}
		}
		return
	}
	remote := isRemoteAgentTask(t.Kind, t.DeviceID)
	originOffline := t.Status == state.TaskStatusPausedOffline || t.RecoveryState == state.TaskRecoveryDeviceOffline
	if remote && !originOffline {
		if _, err := h.validateRemoteAgentNode(t.DeviceID); err != nil && isOfflineNodeError(err) {
			originOffline = true
		}
	}
	if !originOffline {
		return
	}
	originID := h.taskOriginNodeHint(*t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, isBare, snap, err := h.resolveSyncedTaskWorktreeForHub(ctx, *t, false)
	if err == nil && snap != nil && snap.Found {
		sourceKind := state.WorktreeSyncSourceSyncedReplica
		if isBare {
			sourceKind = state.WorktreeSyncSourceSyncedMirror
		}
		st := h.buildOfflineReplicaSyncStatus(originID, state.WorktreeSyncStateOfflineReplica, sourceKind, snap)
		t.WorktreeSync = st
		if !strings.Contains(t.RecoverySummary, "unsynced") {
			if strings.TrimSpace(t.RecoverySummary) == "" {
				t.RecoverySummary = st.Warning
			} else {
				t.RecoverySummary = strings.TrimSpace(t.RecoverySummary) + "\n" + st.Warning
			}
		}
		return
	}
	hostName := h.displayHostName(originID)
	st := &state.WorktreeSyncStatus{
		State:               state.WorktreeSyncStateUnavailable,
		OriginHostID:        originID,
		OriginHostName:      hostName,
		OriginOffline:       true,
		MayHaveUnsyncedTail: true,
		WarningCode:         state.WorktreeSyncWarningOfflineUnsyncedTail,
		Warning:             fmt.Sprintf("Origin host %s is offline and no synced worktree copy is available on this host yet.", hostName),
	}
	t.WorktreeSync = st
}
