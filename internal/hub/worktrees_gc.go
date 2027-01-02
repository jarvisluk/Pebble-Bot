package hub

import (
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const WorktreeStateActive, WorktreeStateWaiting, WorktreeStateTerminalClean, WorktreeStateTerminalDirty, WorktreeStateOrphan, defaultWorktreeGCInterval, defaultWorktreeGCGracePeriod, defaultWorktreeGCOrphanGrace, defaultWorktreeGCTempDirTTL, defaultWorktreeGCCurrentRefTTL = "active", "waiting", "terminal_clean", "terminal_dirty", "orphan", 30 * time.Minute, 1 * time.Hour, 15 * time.Minute, 24 * time.Hour, 24 * time.Hour

var ErrWorktreeNotFound = errors.New("worktree not found")

type WorktreeEntry struct {
	ID           string `json:"id"`
	TaskID       string `json:"taskId,omitempty"`
	BotID        string `json:"botId,omitempty"`
	DeviceID     string `json:"deviceId,omitempty"`
	RippleID     string `json:"rippleId,omitempty"`
	Alias        string `json:"alias,omitempty"`
	RepoRoot     string `json:"repoRoot,omitempty"`
	WorktreePath string `json:"worktreePath,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Isolation    string `json:"isolation,omitempty"`
	TaskStatus   string `json:"taskStatus,omitempty"`
	State        string `json:"state"`
	DirtyFiles   int    `json:"dirtyFiles"`
	CreatedAt    string `json:"createdAt,omitempty"`
	FinishedAt   string `json:"finishedAt,omitempty"`
}
type WorktreePruneRequest struct {
	BotID          string   `json:"botId,omitempty"`
	RepoRoot       string   `json:"repoRoot,omitempty"`
	DryRun         bool     `json:"dryRun,omitempty"`
	IncludeDirty   bool     `json:"includeDirty,omitempty"`
	OlderThanHours int      `json:"olderThanHours,omitempty"`
	TaskIDs        []string `json:"taskIds,omitempty"`
	OrphanOnly     bool     `json:"orphanOnly,omitempty"`
}
type WorktreePruneResult struct {
	Removed     []WorktreeEntry `json:"removed"`
	Skipped     []WorktreeEntry `json:"skipped"`
	CleanedRefs int             `json:"cleanedRefs,omitempty"`
	Errors      []string        `json:"errors,omitempty"`
}
type worktreeInventoryMeta struct {
	knownRepos, prunableRepos, rippleTargetBranches map[string]bool
	terminalTargetRipples                           []state.Ripple
}
type worktreePruneOpts struct {
	now                                                time.Time
	extraRepos                                         []string
	backgroundGC, startup                              bool
	cleanGrace, orphanGrace, tempDirTTL, currentRefTTL time.Duration
}

func (h *Hub) startWorktreeGC() {
	if h == nil || h.store == nil {
		if h != nil && h.startupGCDone != nil {
			close(h.startupGCDone)
		}
		return
	}
	started := h.GoBackground(func() {
		// Wait for initial cluster sync convergence before running startup GC
		// so synced/remote or paused_offline worktrees are never misclassified
		// as orphans right after reboot.
		h.WaitClusterSyncReady(h.bgCtx)
		if h.bgCtx.Err() == nil && !h.isClosed() {
			startupCtx, cancel := context.WithTimeout(h.bgCtx, 30*time.Second)
			res, err := h.runWorktreeGCPassAt(startupCtx, h.now().UTC(), true)
			cancel()
			h.logWorktreeGCOutcome("startup", res, err)
		}
		if h.startupGCDone != nil {
			close(h.startupGCDone)
		}
		ticker := time.NewTicker(defaultWorktreeGCInterval)
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case <-ticker.C:
				if h.isClosed() || h.IsDraining() {
					continue
				}
				gcCtx, gcCancel := context.WithTimeout(h.bgCtx, 60*time.Second)
				res, err := h.runWorktreeGCPassAt(gcCtx, h.now().UTC(), false)
				gcCancel()
				h.logWorktreeGCOutcome("periodic", res, err)
			}
		}
	})
	if !started && h.startupGCDone != nil {
		close(h.startupGCDone)
	}
}
func (h *Hub) logWorktreeGCOutcome(phase string, res *WorktreePruneResult, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("[worktree-gc] %s pass failed: %v", phase, err)
		h.LogDiag("warn", "worktree", fmt.Sprintf("worktree GC %s pass failed: %v", phase, err), map[string]string{
			"phase": phase,
			"err":   err.Error(),
		})
	}
	if res != nil && len(res.Errors) > 0 {
		joined := strings.Join(res.Errors, "; ")
		log.Printf("[worktree-gc] %s pass reported %d error(s): %s", phase, len(res.Errors), joined)
		h.LogDiag("warn", "worktree", fmt.Sprintf("worktree GC %s pass had %d error(s)", phase, len(res.Errors)), map[string]string{
			"phase":  phase,
			"errors": joined,
		})
	}
}
func (h *Hub) waitStartupGC() {
	if h == nil || h.startupGCDone == nil {
		return
	}
	<-h.startupGCDone
}
func (h *Hub) runWorktreeGCPassAt(ctx context.Context, now time.Time, startup bool) (*WorktreePruneResult, error) {
	if h == nil || h.isClosed() || h.store == nil {
		return &WorktreePruneResult{Removed: []WorktreeEntry{}, Skipped: []WorktreeEntry{}}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if now.IsZero() {
		now = h.now().UTC()
	}
	if startup && !h.IsClusterSyncReady() {
		return &WorktreePruneResult{Removed: []WorktreeEntry{}, Skipped: []WorktreeEntry{}}, nil
	}
	return h.pruneWorktreesInternal(ctx, WorktreePruneRequest{IncludeDirty: false}, worktreePruneOpts{now: now.UTC(), backgroundGC: true, startup: startup, cleanGrace: defaultWorktreeGCGracePeriod, orphanGrace: defaultWorktreeGCOrphanGrace, tempDirTTL: defaultWorktreeGCTempDirTTL, currentRefTTL: defaultWorktreeGCCurrentRefTTL})
}
func (h *Hub) ListWorktrees(ctx context.Context, botID, repoRoot, statusFilter string) ([]WorktreeEntry, error) {
	entries, _, err := h.listWorktreesWithMeta(ctx, botID, repoRoot, statusFilter, nil)
	return entries, err
}
func (h *Hub) listWorktreesWithMeta(ctx context.Context, botID, repoRoot, statusFilter string, extraRepos []string) ([]WorktreeEntry, worktreeInventoryMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	botFilter, repoFilter := strings.TrimSpace(botID), strings.TrimSpace(repoRoot)
	if repoFilter != "" {
		if mr, ok := gitMainRepoRoot(ctx, repoFilter); ok {
			repoFilter = mr
		} else {
			repoFilter = evalCleanPath(repoFilter)
		}
	}
	stFilter, knownTaskPaths, knownTaskBranches, knownRepos, prunableRepos, rippleTargetPaths, remoteRippleTargetPaths, rippleTargetBranches := strings.ToLower(strings.TrimSpace(statusFilter)), make(map[string]bool), make(map[string]bool), make(map[string]bool), make(map[string]bool), make(map[string]bool), make(map[string][]string), make(map[string]bool)
	var terminalTargetRipples []state.Ripple
	activeTaskSegs, inFlightDirs := h.snapshotActiveTaskSegments(), h.snapshotInFlightManagedDirs()
	addKnownRepo := func(dir string) {
		if dir = strings.TrimSpace(dir); dir == "" {
			return
		}
		if mr, ok := gitMainRepoRoot(ctx, dir); ok {
			knownRepos[mr] = true
		}
	}
	if h.store != nil {
		if ripples, err := h.store.ListRipplesWithTargetWorktree(); err == nil {
			for _, r := range ripples {
				isRemoteRip := isRemoteAgentTask(state.TaskKindWorker, r.DeviceID)
				if p := strings.TrimSpace(r.TargetWorktreePath); p != "" {
					if isRemoteRip {
						remoteRippleTargetPaths[r.DeviceID] = append(remoteRippleTargetPaths[r.DeviceID], p)
					} else {
						rippleTargetPaths[evalCleanPath(p)] = true
					}
					if state.IsRippleTerminalStatus(r.Status) {
						terminalTargetRipples = append(terminalTargetRipples, r)
					}
				}
				if b := strings.TrimSpace(r.TargetBranch); b != "" {
					rippleTargetBranches[b] = true
				}
				if !isRemoteRip {
					addKnownRepo(r.RepoRoot)
					addKnownRepo(r.Workdir)
				}
			}
		}
		if dirs, err := h.store.ListDistinctKnownRepoDirs(200); err == nil {
			for _, d := range dirs {
				addKnownRepo(d)
			}
		}
	}
	h.lanesMu.RLock()
	var botWorkspaces []string
	if h.cfg != nil {
		for _, b := range h.cfg.Bots {
			if ws := strings.TrimSpace(b.Workspace); ws != "" {
				botWorkspaces = append(botWorkspaces, ws)
			}
		}
	}
	h.lanesMu.RUnlock()
	for _, ws := range botWorkspaces {
		addKnownRepo(ws)
	}
	for _, er := range extraRepos {
		addKnownRepo(er)
	}
	if repoFilter != "" {
		addKnownRepo(repoFilter)
	}
	var entries []WorktreeEntry
	remoteTasksByDevice := make(map[string][]state.BotTask)
	if h.store != nil {
		allTasks, err := h.store.ListBotTasksWithWorktree("")
		if err != nil {
			return nil, worktreeInventoryMeta{}, err
		}
		for _, t := range allTasks {
			isRemoteTask := isRemoteAgentTask(t.Kind, t.DeviceID)
			if t.Status == state.TaskStatusPausedOffline || !state.IsTaskTerminalStatus(t.Status) {
				if seg := sanitizeTaskPathSegment(t.ID); seg != "" {
					activeTaskSegs[seg] = true
				}
			}
			if t.WorktreePath != "" && !isRemoteTask {
				knownTaskPaths[evalCleanPath(t.WorktreePath)] = true
			}
			if t.WorktreeBranch != "" {
				knownTaskBranches[t.WorktreeBranch] = true
			}
			if tb := strings.TrimSpace(t.TargetBranch); tb != "" {
				rippleTargetBranches[tb] = true
			}
			if t.WorktreePath == "" && t.WorktreeBranch != "" && t.BaseRef == "" && t.CheckpointRef == "" {
				if rippleTargetBranches[t.WorktreeBranch] = true; t.Workdir != "" && !isRemoteTask {
					addKnownRepo(t.Workdir)
				}
				continue
			}
			if isPureCurrentRefTask(t) {
				if t.Workdir != "" && !isRemoteTask {
					addKnownRepo(t.Workdir)
				}
				continue
			}
			if isRemoteTask {
				remoteTasksByDevice[t.DeviceID] = append(remoteTasksByDevice[t.DeviceID], t)
				continue
			}
			var taskRepo string
			if t.Workdir != "" {
				taskRepo, _ = gitMainRepoRoot(ctx, t.Workdir)
			}
			if taskRepo == "" && t.WorktreePath != "" && t.Isolation != state.TaskIsolationTempDir {
				taskRepo, _ = gitMainRepoRoot(ctx, t.WorktreePath)
			}
			if taskRepo != "" {
				knownRepos[taskRepo] = true
			}
			dirty := 0
			if t.Isolation == state.TaskIsolationTempDir {
				dirty = 0
			} else if t.WorktreePath != "" {
				if info, serr := os.Stat(t.WorktreePath); serr == nil && info.IsDir() {
					n, derr := countGitWorktreeDirtyFilesStrict(ctx, t.WorktreePath, t.BaseRef, taskBaseRefName(t.ID))
					if derr != nil && n == 0 {
						n = 1
					}
					dirty = n
				} else if t.WorktreeBranch != "" && taskRepo != "" {
					n, derr := countBranchUnlandedCommitsStrict(ctx, taskRepo, t.WorktreeBranch, t.BaseRef, taskBaseRefName(t.ID))
					if derr != nil && n == 0 {
						n = 1
					}
					dirty = n
				}
			} else if t.WorktreeBranch != "" && taskRepo != "" {
				n, derr := countBranchUnlandedCommitsStrict(ctx, taskRepo, t.WorktreeBranch, t.BaseRef, taskBaseRefName(t.ID))
				if derr != nil && n == 0 {
					n = 1
				}
				dirty = n
			}
			wtState := h.classifyTaskWorktreeState(t, dirty)
			entry := WorktreeEntry{ID: t.ID, TaskID: t.ID, BotID: t.BotID, RippleID: t.RippleID, Alias: t.Alias, RepoRoot: taskRepo, WorktreePath: t.WorktreePath, Branch: t.WorktreeBranch, Isolation: t.Isolation, TaskStatus: t.Status, State: wtState, DirtyFiles: dirty, CreatedAt: t.CreatedAt, FinishedAt: t.FinishedAt}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}
	if len(remoteTasksByDevice) > 0 {
		devIDs := make([]string, 0, len(remoteTasksByDevice))
		for devID := range remoteTasksByDevice {
			devIDs = append(devIDs, devID)
		}
		sort.Strings(devIDs)
		for _, devID := range devIDs {
			tasks := remoteTasksByDevice[devID]
			specs := make([]node.WorktreeInspectSpec, 0, len(tasks))
			for _, t := range tasks {
				specs = append(specs, node.WorktreeInspectSpec{TaskID: t.ID, Isolation: t.Isolation, WorkspaceID: t.WorkspaceID, Workdir: t.Workdir, WorktreePath: t.WorktreePath, Branch: t.WorktreeBranch, BaseRef: t.BaseRef, CheckpointRef: t.CheckpointRef})
			}
			statusByTask := make(map[string]node.WorktreeStatusItem, len(tasks))
			remoteList, lerr := h.listRemoteWorktrees(ctx, devID, specs, remoteRippleTargetPaths[devID])
			if lerr == nil && remoteList != nil {
				for _, item := range remoteList.Items {
					if item.TaskID != "" {
						statusByTask[item.TaskID] = item
					}
				}
			}
			for _, t := range tasks {
				dirty, taskRepo := 0, t.Workdir
				if st, ok := statusByTask[t.ID]; ok {
					if dirty = st.DirtyFiles; st.RepoRoot != "" {
						taskRepo = st.RepoRoot
					}
				} else if t.Isolation == state.TaskIsolationWorktree && t.WorktreePath != "" {
					dirty = 1
				}
				wtState := h.classifyTaskWorktreeState(t, dirty)
				entry := WorktreeEntry{ID: t.ID, TaskID: t.ID, BotID: t.BotID, DeviceID: devID, RippleID: t.RippleID, Alias: t.Alias, RepoRoot: taskRepo, WorktreePath: t.WorktreePath, Branch: t.WorktreeBranch, Isolation: t.Isolation, TaskStatus: t.Status, State: wtState, DirtyFiles: dirty, CreatedAt: t.CreatedAt, FinishedAt: t.FinishedAt}
				if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
					entries = append(entries, entry)
				}
			}
			if lerr == nil && remoteList != nil && botFilter == "" {
				for _, o := range remoteList.Orphans {
					entry := WorktreeEntry{ID: "orphan:" + devID + ":" + filepath.Base(o.Path), DeviceID: devID, RepoRoot: o.RepoRoot, WorktreePath: o.Path, Branch: o.Branch, Isolation: o.Kind, State: WorktreeStateOrphan, DirtyFiles: o.DirtyFiles, CreatedAt: o.UpdatedAt}
					if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
						entries = append(entries, entry)
					}
				}
			}
		}
	}
	wtRoot := filepath.Join(h.stateDir(), "worktrees")
	if dirEntries, err := os.ReadDir(wtRoot); err == nil {
		for _, de := range dirEntries {
			if !de.IsDir() {
				continue
			}
			name := de.Name()
			fullPath := filepath.Join(wtRoot, name)
			if cleanPath := evalCleanPath(fullPath); knownTaskPaths[cleanPath] || rippleTargetPaths[cleanPath] || activeTaskSegs[name] || inFlightDirs[name] || h.isInFlightManagedDir(name) {
				if b, berr := runGit(ctx, fullPath, nil, "symbolic-ref", "--short", "HEAD"); berr == nil && strings.TrimSpace(b) != "" {
					knownTaskBranches[strings.TrimSpace(b)] = true
				}
				continue
			}
			orphanRepo, _ := gitMainRepoRoot(ctx, fullPath)
			if orphanRepo != "" {
				knownRepos[orphanRepo] = true
			}
			branch := ""
			if b, berr := runGit(ctx, fullPath, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
				if branch = strings.TrimSpace(b); branch != "" {
					knownTaskBranches[branch] = true
				}
			}
			dirty, derr := countGitWorktreeDirtyFilesStrict(ctx, fullPath, "", "refs/pebble/base/"+sanitizeTaskPathSegment(name))
			if derr != nil && dirty == 0 {
				dirty = 1
			}
			if dirty == 0 && orphanRepo != "" {
				if branch != "" && hasUnmergedOrReferencedBranch(ctx, orphanRepo, branch, name) {
					dirty = 1
				} else if wtHead, werr := runGit(ctx, fullPath, nil, "rev-parse", "--verify", "HEAD"); werr == nil && strings.TrimSpace(wtHead) != "" {
					if cntOut, cerr := runGit(ctx, orphanRepo, nil, "rev-list", "--count", "HEAD.."+strings.TrimSpace(wtHead)); cerr == nil {
						if n, nerr := strconv.Atoi(strings.TrimSpace(cntOut)); nerr == nil && n > 0 {
							dirty = n
						}
					}
				}
			}
			createdAt := dirModTimeUTC(de)
			entry := WorktreeEntry{ID: "orphan:worktree:" + name, RepoRoot: orphanRepo, WorktreePath: fullPath, Branch: branch, Isolation: state.TaskIsolationWorktree, State: WorktreeStateOrphan, DirtyFiles: dirty, CreatedAt: createdAt}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}
	tdRoot := filepath.Join(h.stateDir(), "task-dirs")
	if dirEntries, err := os.ReadDir(tdRoot); err == nil {
		for _, de := range dirEntries {
			if !de.IsDir() {
				continue
			}
			name := de.Name()
			fullPath := filepath.Join(tdRoot, name)
			if cleanPath := evalCleanPath(fullPath); knownTaskPaths[cleanPath] || activeTaskSegs[name] || inFlightDirs[name] || h.isInFlightManagedDir(name) {
				continue
			}
			entry := WorktreeEntry{ID: "orphan:tempdir:" + name, WorktreePath: fullPath, Isolation: state.TaskIsolationTempDir, State: WorktreeStateOrphan, DirtyFiles: 0, CreatedAt: dirModTimeUTC(de)}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}
	repoList := make([]string, 0, len(knownRepos))
	for rr := range knownRepos {
		repoList = append(repoList, rr)
	}
	sort.Strings(repoList)
	for _, rr := range repoList {
		checkedOut := make(map[string]bool)
		if porc, perr := runGit(ctx, rr, nil, "worktree", "list", "--porcelain"); perr == nil {
			for _, wt := range parseGitWorktreeListPorcelain(porc) {
				if wt.Prunable {
					prunableRepos[rr] = true
					continue
				}
				if strings.HasPrefix(wt.BranchRef, "refs/heads/") {
					checkedOut[strings.TrimPrefix(wt.BranchRef, "refs/heads/")] = true
				}
			}
		}
		out, berr := runGit(ctx, rr, nil, "for-each-ref", "--format=%(refname:short)\t%(committerdate:iso-strict)", "refs/heads/pebble/")
		if berr != nil || strings.TrimSpace(out) == "" {
			continue
		}
		repoTag := shortRepoTag(rr)
		for _, line := range strings.Split(out, "\n") {
			if line = strings.TrimSpace(line); line == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			branch, created := strings.TrimSpace(parts[0]), ""
			if len(parts) == 2 {
				created = strings.TrimSpace(parts[1])
			}
			if branch == "" || knownTaskBranches[branch] || rippleTargetBranches[branch] || checkedOut[branch] {
				continue
			}
			dirty := 0
			if cntOut, cerr := runGit(ctx, rr, nil, "rev-list", "--count", "HEAD.."+branch); cerr == nil {
				if n, nerr := strconv.Atoi(strings.TrimSpace(cntOut)); nerr == nil && n > 0 {
					dirty = n
				}
			} else {
				dirty = 1
			}
			if dirty == 0 && hasRemoteOrClusterRefForBranch(ctx, rr, branch) {
				dirty = 1
			}
			entry := WorktreeEntry{ID: "orphan:branch:" + repoTag + ":" + branch, RepoRoot: rr, Branch: branch, Isolation: state.TaskIsolationWorktree, State: WorktreeStateOrphan, DirtyFiles: dirty, CreatedAt: created}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}
	if entries == nil {
		entries = []WorktreeEntry{}
	}
	meta := worktreeInventoryMeta{knownRepos: knownRepos, prunableRepos: prunableRepos, rippleTargetBranches: rippleTargetBranches, terminalTargetRipples: terminalTargetRipples}
	return entries, meta, nil
}
func (h *Hub) PruneWorktrees(ctx context.Context, req WorktreePruneRequest) (*WorktreePruneResult, error) {
	return h.pruneWorktreesInternal(ctx, req, worktreePruneOpts{now: h.now().UTC()})
}
func (h *Hub) pruneWorktreesInternal(ctx context.Context, req WorktreePruneRequest, opts worktreePruneOpts) (*WorktreePruneResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	now := opts.now
	if now.IsZero() {
		now = h.now().UTC()
	}
	now = now.UTC()
	res := &WorktreePruneResult{Removed: []WorktreeEntry{}, Skipped: []WorktreeEntry{}}
	entries, meta, err := h.listWorktreesWithMeta(ctx, req.BotID, req.RepoRoot, "", opts.extraRepos)
	if err != nil {
		return nil, err
	}
	var idFilter map[string]bool
	if len(req.TaskIDs) > 0 {
		idFilter = make(map[string]bool, len(req.TaskIDs))
		for _, raw := range req.TaskIDs {
			if id := strings.TrimSpace(raw); id != "" {
				idFilter[id] = true
			}
		}
	}
	repoFilter := strings.TrimSpace(req.RepoRoot)
	if repoFilter != "" {
		if mr, ok := gitMainRepoRoot(ctx, repoFilter); ok {
			repoFilter = mr
		} else {
			repoFilter = evalCleanPath(repoFilter)
		}
	}
	botFilter := strings.TrimSpace(req.BotID)
	var explicitCutoff time.Time
	if req.OlderThanHours > 0 {
		explicitCutoff = now.Add(-time.Duration(req.OlderThanHours) * time.Hour)
	}
	if !req.DryRun && len(meta.prunableRepos) > 0 {
		cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
		for rr := range meta.prunableRepos {
			if repoFilter != "" && evalCleanPath(rr) != repoFilter {
				continue
			}
			unlockRepo := h.lockRepos(rr)
			_, _ = runGit(cleanCtx, rr, nil, "worktree", "prune")
			unlockRepo()
		}
		cancel()
	}
	touchedRepos := make(map[string]bool)
	for _, entry := range entries {
		if len(idFilter) > 0 && !idFilter[entry.ID] && !idFilter[entry.TaskID] {
			continue
		}
		if entry.State == WorktreeStateActive || entry.State == WorktreeStateWaiting || entry.TaskStatus == state.TaskStatusPausedOffline {
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		if req.OrphanOnly && entry.State != WorktreeStateOrphan {
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		if entry.DirtyFiles > 0 && !req.IncludeDirty {
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		if !h.worktreeEntryEligibleByAge(entry, now, explicitCutoff, opts) {
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		if req.DryRun {
			res.Removed = append(res.Removed, entry)
			continue
		}
		if rerr := h.removeWorktreeEntry(ctx, entry, meta.rippleTargetBranches); rerr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", entry.ID, rerr))
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		if res.Removed = append(res.Removed, entry); entry.RepoRoot != "" && !isRemoteAgentTask(state.TaskKindWorker, entry.DeviceID) {
			touchedRepos[entry.RepoRoot] = true
		}
	}
	if !req.OrphanOnly && len(idFilter) == 0 && len(meta.terminalTargetRipples) > 0 {
		for _, r := range meta.terminalTargetRipples {
			if botFilter != "" && r.BotID != botFilter {
				continue
			}
			isRemoteRip, rr := isRemoteAgentTask(state.TaskKindWorker, r.DeviceID), strings.TrimSpace(r.RepoRoot)
			if rr != "" && !isRemoteRip {
				if mr, ok := gitMainRepoRoot(ctx, rr); ok {
					rr = mr
				} else {
					rr = evalCleanPath(rr)
				}
			}
			if repoFilter != "" && rr != repoFilter {
				continue
			}
			ageRef := firstNonEmpty(r.FinishedAt, r.UpdatedAt, r.CreatedAt)
			if opts.backgroundGC {
				if ts, ok := parseWorktreeTimestamp(ageRef); ok && now.Sub(ts) < opts.cleanGrace {
					continue
				}
			} else if !explicitCutoff.IsZero() {
				if ts, ok := parseWorktreeTimestamp(ageRef); ok && ts.After(explicitCutoff) {
					continue
				}
			}
			wtPath := strings.TrimSpace(r.TargetWorktreePath)
			if wtPath == "" {
				continue
			}
			if isRemoteRip {
				if !req.IncludeDirty {
					if rl, lerr := h.listRemoteWorktrees(ctx, r.DeviceID, []node.WorktreeInspectSpec{{TaskID: r.ID, Isolation: state.TaskIsolationWorktree, WorkspaceID: r.WorkspaceID, Workdir: firstNonEmpty(r.RepoRoot, r.Workdir), WorktreePath: wtPath, Branch: r.TargetBranch}}, nil); lerr != nil || rl == nil || len(rl.Items) == 0 || rl.Items[0].DirtyFiles > 0 {
						continue
					}
				}
				if req.DryRun {
					continue
				}
				if cerr := h.CleanupRippleTargetWorktreeForDevice(ctx, r.DeviceID, r.WorkspaceID, firstNonEmpty(r.RepoRoot, r.Workdir), wtPath, r.TargetBranch, false); cerr != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("ripple:%s target worktree: %v", r.ID, cerr))
					continue
				}
				if fresh, found, gerr := h.store.GetRipple(r.ID); gerr == nil && found && state.IsRippleTerminalStatus(fresh.Status) {
					fresh.TargetWorktreePath = ""
					_ = h.store.UpdateRipple(fresh)
				}
				continue
			}
			dirExists := false
			if info, serr := os.Stat(wtPath); serr == nil && info.IsDir() {
				dirExists = true
				dirty, derr := countGitWorktreeDirtyFilesStrict(ctx, wtPath, "", "")
				if derr != nil && dirty == 0 {
					dirty = 1
				}
				if dirty > 0 && !req.IncludeDirty {
					continue
				}
			}
			if req.DryRun {
				continue
			}
			if dirExists {
				if cerr := h.CleanupRippleTargetWorktree(ctx, r.RepoRoot, wtPath); cerr != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("ripple:%s target worktree: %v", r.ID, cerr))
					continue
				}
			}
			if fresh, found, gerr := h.store.GetRipple(r.ID); gerr == nil && found && state.IsRippleTerminalStatus(fresh.Status) {
				fresh.TargetWorktreePath = ""
				_ = h.store.UpdateRipple(fresh)
			}
			if rr != "" {
				touchedRepos[rr] = true
			}
		}
	}
	cleanedRefs, refRepos, refErrs := h.pruneCurrentAndOrphanTaskRefs(ctx, req, opts, botFilter, repoFilter, idFilter, explicitCutoff, meta.knownRepos)
	res.CleanedRefs = cleanedRefs
	res.Errors = append(res.Errors, refErrs...)
	for rr := range refRepos {
		touchedRepos[rr] = true
	}
	if !req.DryRun && len(touchedRepos) > 0 {
		cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
		for rr := range touchedRepos {
			unlockRepo := h.lockRepos(rr)
			_, _ = runGit(cleanCtx, rr, nil, "worktree", "prune")
			unlockRepo()
		}
		cancel()
	}
	return res, nil
}
func (h *Hub) worktreeEntryEligibleByAge(entry WorktreeEntry, now, explicitCutoff time.Time, opts worktreePruneOpts) bool {
	if !opts.backgroundGC {
		if explicitCutoff.IsZero() {
			return true
		}
		ageStr := entryAgeTimestampString(entry)
		if ageStr == "" {
			return true
		}
		ts, ok := parseWorktreeTimestamp(ageStr)
		return !ok || !ts.After(explicitCutoff)
	}
	baseTS, hasBaseTS := parseWorktreeTimestamp(entryAgeTimestampString(entry))
	if entry.Isolation == state.TaskIsolationTempDir {
		lastMod, fileCount := tempDirLastActivityUTC(entry.WorktreePath)
		effectiveTS, hasTS := baseTS, hasBaseTS
		if !lastMod.IsZero() && (!hasTS || lastMod.After(effectiveTS)) {
			effectiveTS, hasTS = lastMod, true
		}
		if fileCount > 0 {
			return !hasTS || now.Sub(effectiveTS) >= opts.tempDirTTL
		}
		if entry.State == WorktreeStateOrphan {
			if opts.startup {
				return true
			}
			return !hasTS || now.Sub(effectiveTS) >= opts.orphanGrace
		}
		return !hasTS || now.Sub(effectiveTS) >= opts.cleanGrace
	}
	if entry.State == WorktreeStateOrphan {
		if opts.startup {
			return true
		}
		return !hasBaseTS || now.Sub(baseTS) >= opts.orphanGrace
	}
	return !hasBaseTS || now.Sub(baseTS) >= opts.cleanGrace
}
func (h *Hub) pruneCurrentAndOrphanTaskRefs(ctx context.Context, req WorktreePruneRequest, opts worktreePruneOpts, botFilter, repoFilter string, idFilter map[string]bool, explicitCutoff time.Time, knownRepos map[string]bool) (int, map[string]bool, []string) {
	cleaned, touchedRepos := 0, make(map[string]bool)
	var errs []string
	now := opts.now
	if now.IsZero() {
		now = h.now().UTC()
	}
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()
	if h.store != nil && !req.OrphanOnly {
		if tasks, err := h.store.ListBotTasksWithWorktree(botFilter); err != nil {
			errs = append(errs, fmt.Sprintf("list tasks for ref cleanup: %v", err))
		} else {
			for _, t := range tasks {
				if !isPureCurrentRefTask(t) {
					continue
				}
				if t.CheckpointRef == "" && t.BaseRef == "" {
					continue
				}
				if len(idFilter) > 0 && !idFilter[t.ID] {
					continue
				}
				if !state.IsTaskTerminalStatus(t.Status) || h.isTaskRunActive(t.ID) {
					continue
				}
				if isRemoteAgentTask(t.Kind, t.DeviceID) {
					continue
				}
				ageRef := firstNonEmpty(t.FinishedAt, t.CreatedAt)
				if opts.backgroundGC {
					if ts, ok := parseWorktreeTimestamp(ageRef); ok && now.Sub(ts) < opts.currentRefTTL {
						continue
					}
				} else if !explicitCutoff.IsZero() {
					if ts, ok := parseWorktreeTimestamp(ageRef); ok && ts.After(explicitCutoff) {
						continue
					}
				}
				mainRepo := h.resolveCurrentTaskMainRepo(cleanCtx, t, opts.extraRepos)
				if repoFilter != "" && evalCleanPath(mainRepo) != repoFilter {
					continue
				}
				if req.DryRun {
					cleaned++
					continue
				}
				releaseOp, opErr := h.AcquireTaskOp(t.ID, "prune", true)
				if opErr != nil {
					continue
				}
				fresh, found, gerr := h.store.GetBotTask(t.ID)
				if gerr != nil || !found || !state.IsTaskTerminalStatus(fresh.Status) || !isPureCurrentRefTask(fresh) || (fresh.CheckpointRef == "" && fresh.BaseRef == "") {
					releaseOp()
					continue
				}
				if mainRepo != "" {
					unlockRepo := h.lockRepos(mainRepo)
					deleteTaskRefs(cleanCtx, mainRepo, fresh)
					unlockRepo()
					touchedRepos[mainRepo] = true
				}
				if uerr := h.store.UpdateBotTaskWorktree(fresh.ID, "", "", "", ""); uerr != nil && !errors.Is(uerr, state.ErrTaskNotFound) {
					errs = append(errs, fmt.Sprintf("%s: clear refs metadata: %v", fresh.ID, uerr))
					releaseOp()
					continue
				}
				releaseOp()
				cleaned++
			}
		}
	}
	if botFilter == "" && len(idFilter) == 0 && len(knownRepos) > 0 {
		protectedSegs := h.snapshotActiveTaskSegments()
		for seg := range h.snapshotInFlightManagedDirs() {
			protectedSegs[seg] = true
		}
		if h.store != nil {
			if remTasks, err := h.store.ListBotTasksWithWorktree(""); err == nil {
				for _, t := range remTasks {
					protectedSegs[sanitizeTaskPathSegment(t.ID)] = true
				}
			}
			if pausedTasks, err := h.store.ListBotTasks("", state.TaskListFilter{Status: state.TaskStatusPausedOffline, Limit: 500}); err == nil {
				for _, t := range pausedTasks {
					protectedSegs[sanitizeTaskPathSegment(t.ID)] = true
				}
			}
		}
		if wtEntries, rerr := os.ReadDir(filepath.Join(h.stateDir(), "worktrees")); rerr == nil {
			for _, de := range wtEntries {
				if de.IsDir() {
					protectedSegs[sanitizeTaskPathSegment(de.Name())] = true
				}
			}
		}
		repoList := make([]string, 0, len(knownRepos))
		for rr := range knownRepos {
			if repoFilter != "" && evalCleanPath(rr) != repoFilter {
				continue
			}
			repoList = append(repoList, rr)
		}
		sort.Strings(repoList)
		for _, rr := range repoList {
			out, rerr := runGit(cleanCtx, rr, nil, "for-each-ref", "--format=%(refname)\t%(committerdate:iso-strict)", "refs/pebble/")
			if rerr != nil || strings.TrimSpace(out) == "" {
				continue
			}
			var staleRefs []string
			for _, line := range strings.Split(out, "\n") {
				if line = strings.TrimSpace(line); line == "" {
					continue
				}
				parts := strings.SplitN(line, "\t", 2)
				refName, refDate := strings.TrimSpace(parts[0]), ""
				if len(parts) == 2 {
					refDate = strings.TrimSpace(parts[1])
				}
				seg, ok := parsePebbleHiddenRefSegment(refName)
				if !ok {
					continue
				}
				if protectedSegs[seg] || h.isInFlightManagedDir(seg) {
					continue
				}
				if opts.backgroundGC {
					if !opts.startup {
						if ts, ok := parseWorktreeTimestamp(refDate); ok && now.Sub(ts) < opts.orphanGrace {
							continue
						}
					}
				} else if !explicitCutoff.IsZero() {
					if ts, ok := parseWorktreeTimestamp(refDate); ok && ts.After(explicitCutoff) {
						continue
					}
				}
				staleRefs = append(staleRefs, refName)
			}
			if len(staleRefs) == 0 {
				continue
			}
			if req.DryRun {
				cleaned += len(staleRefs)
				continue
			}
			unlockRepo := h.lockRepos(rr)
			for _, refName := range staleRefs {
				if seg, ok := parsePebbleHiddenRefSegment(refName); ok && (h.snapshotActiveTaskSegments()[seg] || h.isInFlightManagedDir(seg)) {
					continue
				}
				if _, derr := runGit(cleanCtx, rr, nil, "update-ref", "-d", refName); derr == nil {
					cleaned++
				}
			}
			unlockRepo()
			touchedRepos[rr] = true
		}
	}
	return cleaned, touchedRepos, errs
}
func parsePebbleHiddenRefSegment(refName string) (string, bool) {
	for _, prefix := range []string{"refs/pebble/base/", "refs/pebble/bases/", "refs/pebble/checkpoints/"} {
		if strings.HasPrefix(refName, prefix) {
			if seg := strings.TrimPrefix(refName, prefix); seg != "" && !strings.Contains(seg, "/") {
				return seg, true
			}
		}
	}
	return "", false
}
func isPureCurrentRefTask(t state.BotTask) bool {
	return t.WorktreePath == "" && t.WorktreeBranch == "" && t.Isolation != state.TaskIsolationWorktree && t.Isolation != state.TaskIsolationTempDir
}
func (h *Hub) resolveCurrentTaskMainRepo(ctx context.Context, t state.BotTask, extraRepos []string) string {
	if strings.TrimSpace(t.Workdir) != "" {
		if mr, ok := gitMainRepoRoot(ctx, t.Workdir); ok {
			return mr
		}
	}
	if strings.TrimSpace(t.BotID) != "" {
		if bot, ok := h.GetBot(t.BotID); ok && strings.TrimSpace(bot.Workspace) != "" {
			if mr, ok := gitMainRepoRoot(ctx, bot.Workspace); ok {
				return mr
			}
		}
	}
	for _, candidate := range extraRepos {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if mr, ok := gitMainRepoRoot(ctx, candidate); ok {
			return mr
		}
	}
	return ""
}
func (h *Hub) RemoveWorktree(ctx context.Context, id string, force bool) (*WorktreeEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if id = strings.TrimSpace(id); id == "" {
		return nil, ErrWorktreeNotFound
	}
	entries, meta, err := h.listWorktreesWithMeta(ctx, "", "", "", nil)
	if err != nil {
		return nil, err
	}
	var target *WorktreeEntry
	for i := range entries {
		if entries[i].ID == id || (entries[i].TaskID != "" && entries[i].TaskID == id) {
			cp := entries[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("worktree %q not found: %w", id, ErrWorktreeNotFound)
	}
	if target.State == WorktreeStateActive {
		return nil, errors.New("cannot remove worktree of an active task; cancel it first")
	}
	if target.TaskStatus == state.TaskStatusPausedOffline && !force {
		return nil, errors.New("cannot remove worktree of an offline-paused task waiting for failover without force=true")
	}
	if target.State == WorktreeStateWaiting && !force {
		return nil, errors.New("cannot remove worktree of a waiting task without force=true")
	}
	if target.DirtyFiles > 0 && !force {
		return nil, fmt.Errorf("worktree %q has %d dirty file(s); pass force=true to remove anyway", id, target.DirtyFiles)
	}
	if err := h.removeWorktreeEntry(ctx, *target, meta.rippleTargetBranches); err != nil {
		return nil, err
	}
	return target, nil
}
func (h *Hub) removeWorktreeEntry(ctx context.Context, entry WorktreeEntry, protectedBranches map[string]bool) error {
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()
	if isRemoteAgentTask(state.TaskKindWorker, entry.DeviceID) {
		if entry.TaskID != "" {
			releaseOp, err := h.AcquireTaskOp(entry.TaskID, "prune", true)
			if err != nil {
				return err
			}
			defer releaseOp()
			task := state.BotTask{ID: entry.TaskID, DeviceID: entry.DeviceID, Isolation: entry.Isolation, WorktreePath: entry.WorktreePath, WorktreeBranch: entry.Branch}
			if h.store != nil {
				t, ok, gerr := h.store.GetBotTask(entry.TaskID)
				if gerr != nil {
					return gerr
				}
				if ok {
					task = t
				}
			}
			branch := entry.Branch
			branch = cmp.Or(branch, task.WorktreeBranch)
			keepBranch := branch != "" && (!strings.HasPrefix(branch, "pebble/") || protectedBranches[branch])
			if err := h.cleanupRemoteTaskIsolation(cleanCtx, task, keepBranch); err != nil {
				return err
			}
			if h.store != nil {
				if err := h.store.UpdateBotTaskWorktree(entry.TaskID, "", "", "", ""); err != nil && !errors.Is(err, state.ErrTaskNotFound) {
					return err
				}
			}
			releaseOp()
			if h.store != nil {
				if latest, ok, gerr := h.store.GetBotTask(entry.TaskID); gerr == nil && ok {
					h.broadcast(Event{Type: "task_updated", BotID: latest.BotID, Payload: latest})
				}
			}
			return nil
		}
		isRippleOrphanDir := entry.WorktreePath != "" && strings.HasPrefix(filepath.Base(entry.WorktreePath), "ripple-")
		keepBranch := isRippleOrphanDir || (entry.Branch != "" && (!strings.HasPrefix(entry.Branch, "pebble/") || protectedBranches[entry.Branch]))
		return h.callNodeWorktreeRPC(cleanCtx, entry.DeviceID, "worktree_remove", node.WorktreeRemoveArgs{Isolation: entry.Isolation, WorktreePath: entry.WorktreePath, Branch: entry.Branch, KeepBranch: keepBranch}, nil, taskCleanupTimeout)
	}
	if entry.TaskID != "" {
		releaseOp, err := h.AcquireTaskOp(entry.TaskID, "prune", true)
		if err != nil {
			return err
		}
		defer releaseOp()
		var task state.BotTask
		if h.store != nil {
			t, ok, gerr := h.store.GetBotTask(entry.TaskID)
			if gerr != nil {
				return gerr
			}
			if ok {
				task = t
			}
		}
		switch entry.Isolation {
		case state.TaskIsolationTempDir:
			if entry.WorktreePath != "" {
				if err := h.safeRemoveManagedDir(entry.WorktreePath); err != nil {
					return err
				}
			}
		default:
			mainRepo := entry.RepoRoot
			if mainRepo == "" && task.Workdir != "" {
				mainRepo, _ = gitMainRepoRoot(cleanCtx, task.Workdir)
			}
			if mainRepo == "" && entry.WorktreePath != "" {
				mainRepo, _ = gitMainRepoRoot(cleanCtx, entry.WorktreePath)
			}
			unlockRepo := h.lockRepos(mainRepo)
			if entry.WorktreePath != "" {
				if mainRepo != "" {
					if _, err := runGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", entry.WorktreePath); err != nil {
						if rerr := h.safeRemoveManagedDir(entry.WorktreePath); rerr != nil {
							unlockRepo()
							return rerr
						}
						_, _ = runGit(cleanCtx, mainRepo, nil, "worktree", "prune")
					}
				} else if rerr := h.safeRemoveManagedDir(entry.WorktreePath); rerr != nil {
					unlockRepo()
					return rerr
				}
			}
			if mainRepo != "" {
				branch := entry.Branch
				if branch = cmp.Or(branch, task.WorktreeBranch); branch != "" && strings.HasPrefix(branch, "pebble/") && !protectedBranches[branch] {
					deleteGitBranchForce(cleanCtx, mainRepo, branch)
				}
				task.ID = cmp.Or(task.ID, entry.TaskID)
				deleteTaskRefs(cleanCtx, mainRepo, task)
			}
			unlockRepo()
		}
		if h.store != nil {
			if err := h.store.UpdateBotTaskWorktree(entry.TaskID, "", "", "", ""); err != nil && !errors.Is(err, state.ErrTaskNotFound) {
				return err
			}
		}
		releaseOp()
		if h.store != nil {
			if latest, ok, gerr := h.store.GetBotTask(entry.TaskID); gerr == nil && ok {
				h.broadcast(Event{Type: "task_updated", BotID: latest.BotID, Payload: latest})
			}
		}
		return nil
	}
	isRippleOrphanDir := false
	if entry.WorktreePath != "" {
		dirName := filepath.Base(entry.WorktreePath)
		if isRippleOrphanDir = strings.HasPrefix(dirName, "ripple-"); h.snapshotActiveTaskSegments()[dirName] || h.isInFlightManagedDir(dirName) {
			return fmt.Errorf("worktree directory %q is now owned by an active task or ripple", dirName)
		}
	}
	if entry.Isolation == state.TaskIsolationTempDir {
		return h.safeRemoveManagedDir(entry.WorktreePath)
	}
	mainRepo := entry.RepoRoot
	if mainRepo == "" && entry.WorktreePath != "" {
		mainRepo, _ = gitMainRepoRoot(cleanCtx, entry.WorktreePath)
	}
	unlockRepo := h.lockRepos(mainRepo)
	defer unlockRepo()
	if entry.WorktreePath != "" {
		if mainRepo != "" {
			if _, err := runGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", entry.WorktreePath); err != nil {
				if rerr := h.safeRemoveManagedDir(entry.WorktreePath); rerr != nil {
					return rerr
				}
				_, _ = runGit(cleanCtx, mainRepo, nil, "worktree", "prune")
			}
		} else if rerr := h.safeRemoveManagedDir(entry.WorktreePath); rerr != nil {
			return rerr
		}
	}
	if mainRepo != "" {
		if !isRippleOrphanDir && entry.Branch != "" && strings.HasPrefix(entry.Branch, "pebble/") && !protectedBranches[entry.Branch] {
			deleteGitBranchForce(cleanCtx, mainRepo, entry.Branch)
		}
		if entry.WorktreePath != "" {
			seg := sanitizeTaskPathSegment(filepath.Base(entry.WorktreePath))
			_, _ = runGit(cleanCtx, mainRepo, nil, "update-ref", "-d", "refs/pebble/base/"+seg)
			_, _ = runGit(cleanCtx, mainRepo, nil, "update-ref", "-d", "refs/pebble/bases/"+seg)
			_, _ = runGit(cleanCtx, mainRepo, nil, "update-ref", "-d", "refs/pebble/checkpoints/"+seg)
		}
	}
	return nil
}
func (h *Hub) acquireInFlightManagedDir(dirName string) func() {
	if dirName = strings.TrimSpace(dirName); h == nil || dirName == "" {
		return func() {}
	}
	h.tasksMu.Lock()
	if h.inFlightWorktreeDirs == nil {
		h.inFlightWorktreeDirs = make(map[string]int)
	}
	h.inFlightWorktreeDirs[dirName]++
	h.tasksMu.Unlock()
	released := false
	return func() {
		h.tasksMu.Lock()
		if !released {
			released = true
			if n := h.inFlightWorktreeDirs[dirName] - 1; n <= 0 {
				delete(h.inFlightWorktreeDirs, dirName)
			} else {
				h.inFlightWorktreeDirs[dirName] = n
			}
		}
		h.tasksMu.Unlock()
	}
}
func (h *Hub) snapshotInFlightManagedDirs() map[string]bool {
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	out := make(map[string]bool, len(h.inFlightWorktreeDirs))
	for k, n := range h.inFlightWorktreeDirs {
		if n > 0 {
			out[k] = true
		}
	}
	return out
}
func (h *Hub) isTaskRunActive(taskID string) bool {
	h.tasksMu.Lock()
	active := h.activeTaskRunLocked(taskID) != nil
	h.tasksMu.Unlock()
	return active
}
func (h *Hub) snapshotActiveTaskSegments() map[string]bool {
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	segs := make(map[string]bool, len(h.tasks))
	for id, st := range h.tasks {
		if st != nil && st.run != nil {
			segs[sanitizeTaskPathSegment(id)] = true
		}
	}
	return segs
}
func (h *Hub) isInFlightManagedDir(dirName string) bool {
	if dirName == "" {
		return false
	}
	h.tasksMu.Lock()
	inFlight := h.inFlightWorktreeDirs[dirName] > 0
	h.tasksMu.Unlock()
	if inFlight {
		return true
	}
	if h.store == nil {
		return false
	}
	if t, ok, err := h.store.GetBotTask(dirName); err == nil && ok {
		if !state.IsTaskTerminalStatus(t.Status) || strings.TrimSpace(t.WorktreePath) != "" {
			return true
		}
	}
	if strings.HasPrefix(dirName, "ripple-") {
		rid := strings.TrimPrefix(dirName, "ripple-")
		if r, ok, err := h.store.GetRipple(rid); err == nil && ok {
			if !state.IsRippleTerminalStatus(r.Status) || strings.TrimSpace(r.TargetWorktreePath) != "" {
				return true
			}
		}
	}
	return false
}
func (h *Hub) classifyTaskWorktreeState(t state.BotTask, dirtyFiles int) string {
	if h.isTaskRunActive(t.ID) {
		return WorktreeStateActive
	}
	switch t.Status {
	case state.TaskStatusWaiting, state.TaskStatusPausedQuota, state.TaskStatusPausedOffline:
		return WorktreeStateWaiting
	case state.TaskStatusCompleted:
		if strings.TrimSpace(t.RippleID) != "" && h.store != nil {
			if r, ok, err := h.store.GetRipple(t.RippleID); err == nil && ok && !state.IsRippleTerminalStatus(r.Status) {
				return WorktreeStateWaiting
			}
		}
		if dirtyFiles > 0 {
			return WorktreeStateTerminalDirty
		}
		return WorktreeStateTerminalClean
	case state.TaskStatusFailed, state.TaskStatusCancelled:
		if dirtyFiles > 0 {
			return WorktreeStateTerminalDirty
		}
		return WorktreeStateTerminalClean
	default:
		return WorktreeStateActive
	}
}
func matchesWorktreeFilters(entry WorktreeEntry, botFilter, repoFilter, statusFilter string) bool {
	if botFilter != "" && entry.BotID != botFilter || repoFilter != "" && evalCleanPath(entry.RepoRoot) != repoFilter {
		return false
	}
	if statusFilter != "" {
		switch statusFilter {
		case "terminal":
			if entry.State != WorktreeStateTerminalClean && entry.State != WorktreeStateTerminalDirty {
				return false
			}
		case "dirty":
			if entry.DirtyFiles == 0 {
				return false
			}
		default:
			if entry.State != statusFilter {
				return false
			}
		}
	}
	return true
}
func countGitWorktreeDirtyFiles(ctx context.Context, wtPath, taskBaseRef, fallbackBaseRef string) int {
	n, err := countGitWorktreeDirtyFilesStrict(ctx, wtPath, taskBaseRef, fallbackBaseRef)
	if err != nil && n == 0 {
		return 1
	}
	return n
}
func countGitWorktreeDirtyFilesStrict(ctx context.Context, wtPath, taskBaseRef, fallbackBaseRef string) (int, error) {
	if _, ok := gitRepoTopLevel(ctx, wtPath); !ok {
		return countTempDirFiles(wtPath), nil
	}
	headSHA, herr := runGit(ctx, wtPath, nil, "rev-parse", "--verify", "HEAD")
	var baseSHA string
	if strings.TrimSpace(taskBaseRef) != "" {
		baseSHA, _ = runGit(ctx, wtPath, nil, "rev-parse", "--verify", strings.TrimSpace(taskBaseRef))
	}
	if baseSHA == "" && strings.TrimSpace(fallbackBaseRef) != "" {
		baseSHA, _ = runGit(ctx, wtPath, nil, "rev-parse", "--verify", strings.TrimSpace(fallbackBaseRef))
	}
	if herr == nil && headSHA != "" && (baseSHA == "" || baseSHA == headSHA) {
		raw, _, err := runGitRaw(ctx, wtPath, nil, 0, "status", "--porcelain", "-unormal", "-z")
		if err != nil {
			return 1, err
		}
		return countPorcelainZDirtyPaths(raw), nil
	}
	if baseSHA = cmp.Or(baseSHA, headSHA); baseSHA == "" {
		if herr != nil {
			return 1, herr
		}
		return 0, nil
	}
	tmpDir, idxPath, err := prepareIntentToAddIndex(ctx, wtPath)
	if err != nil {
		return 1, err
	}
	defer os.RemoveAll(tmpDir)
	gitEnv, diffArgs := []string{"GIT_INDEX_FILE=" + idxPath}, append(deterministicGitDiffArgs("--name-only", "-z", baseSHA, "--", "."), pebbleGitExcludePathspecs()...)
	raw, _, err := runGitRaw(ctx, wtPath, gitEnv, 0, diffArgs...)
	if err != nil {
		return 1, err
	}
	seen := make(map[string]bool)
	for _, tok := range bytes.Split(raw, []byte{0}) {
		p := string(tok)
		if p != "" && !isPebbleExcludedPath(p) {
			seen[p] = true
		}
	}
	return len(seen), nil
}
func countBranchUnlandedCommitsStrict(ctx context.Context, mainRepo, branch, taskBaseRef, fallbackBaseRef string) (int, error) {
	mainRepo, branch = strings.TrimSpace(mainRepo), strings.TrimSpace(branch)
	if mainRepo == "" || branch == "" {
		return 0, nil
	}
	if _, err := runGit(ctx, mainRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		return 0, nil
	}
	var baseSHA string
	if strings.TrimSpace(taskBaseRef) != "" {
		baseSHA, _ = runGit(ctx, mainRepo, nil, "rev-parse", "--verify", strings.TrimSpace(taskBaseRef))
	}
	if baseSHA == "" && strings.TrimSpace(fallbackBaseRef) != "" {
		baseSHA, _ = runGit(ctx, mainRepo, nil, "rev-parse", "--verify", strings.TrimSpace(fallbackBaseRef))
	}
	baseSHA = cmp.Or(baseSHA, "HEAD")
	diffArgs := append(deterministicGitDiffArgs("--name-only", "-z", baseSHA, branch, "--", "."), pebbleGitExcludePathspecs()...)
	if raw, _, derr := runGitRaw(ctx, mainRepo, nil, 0, diffArgs...); derr == nil {
		seen := make(map[string]bool)
		for _, tok := range bytes.Split(raw, []byte{0}) {
			p := string(tok)
			if p != "" && !isPebbleExcludedPath(p) {
				seen[p] = true
			}
		}
		return len(seen), nil
	}
	cntOut, err := runGit(ctx, mainRepo, nil, "rev-list", "--count", baseSHA+".."+branch)
	if err != nil {
		return 1, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(cntOut))
	if err != nil {
		return 1, err
	}
	n = max(n, 0)
	return n, nil
}
func countPorcelainZDirtyPaths(raw []byte) int {
	if len(raw) == 0 {
		return 0
	}
	tokens, seen := bytes.Split(raw, []byte{0}), make(map[string]bool)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) < 4 {
			continue
		}
		x, y, p := tok[0], tok[1], string(tok[3:])
		if p != "" && !isPebbleExcludedPath(p) {
			seen[p] = true
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++
		}
	}
	return len(seen)
}
func countTempDirFiles(dir string) int {
	_, count := tempDirLastActivityUTC(dir)
	return count
}
func tempDirLastActivityUTC(dir string) (time.Time, int) {
	if dir = strings.TrimSpace(dir); dir == "" {
		return time.Time{}, 0
	}
	var newest time.Time
	if info, err := os.Stat(dir); err == nil {
		newest = info.ModTime().UTC()
	} else {
		return time.Time{}, 0
	}
	count := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if isPebbleExcludedPath(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			if mt := info.ModTime().UTC(); mt.After(newest) {
				newest = mt
			}
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	return newest, count
}
func entryAgeTimestampString(entry WorktreeEntry) string {
	return firstNonEmpty(entry.FinishedAt, entry.CreatedAt)
}
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
func dirModTimeUTC(de os.DirEntry) string {
	info, err := de.Info()
	if err != nil {
		return ""
	}
	return info.ModTime().UTC().Format(time.RFC3339Nano)
}
func parseWorktreeTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}
func shortRepoTag(repoRoot string) string {
	sum := sha256.Sum256([]byte(evalCleanPath(repoRoot)))
	return hex.EncodeToString(sum[:4])
}

// hasUnmergedOrReferencedBranch returns true if branch has commits not merged
// into mainRepo HEAD, or is referenced by local/remote cluster tracking refs.
func hasUnmergedOrReferencedBranch(ctx context.Context, mainRepo, branch, dirName string) bool {
	if strings.TrimSpace(mainRepo) == "" {
		return false
	}
	if b := strings.TrimSpace(branch); b != "" {
		if cntOut, err := runGit(ctx, mainRepo, nil, "rev-list", "--count", "HEAD.."+b); err == nil {
			if n, nerr := strconv.Atoi(strings.TrimSpace(cntOut)); nerr == nil && n > 0 {
				return true
			}
		}
		if hasRemoteOrClusterRefForBranch(ctx, mainRepo, b) {
			return true
		}
	}
	if seg := sanitizeTaskPathSegment(strings.TrimSpace(dirName)); seg != "" {
		for _, ref := range []string{"refs/pebble/checkpoints/" + seg, "refs/pebble/base/" + seg} {
			if sha, err := runGit(ctx, mainRepo, nil, "rev-parse", "--verify", "--quiet", ref); err == nil && strings.TrimSpace(sha) != "" {
				if cntOut, cerr := runGit(ctx, mainRepo, nil, "rev-list", "--count", "HEAD.."+strings.TrimSpace(sha)); cerr == nil {
					if n, nerr := strconv.Atoi(strings.TrimSpace(cntOut)); nerr == nil && n > 0 {
						return true
					}
				}
			}
		}
	}
	return false
}

// hasRemoteOrClusterRefForBranch reports whether any remote tracking ref
// (origin or cluster peer pebble remotes) still references branch.
func hasRemoteOrClusterRefForBranch(ctx context.Context, mainRepo, branch string) bool {
	b := strings.TrimSpace(branch)
	if strings.TrimSpace(mainRepo) == "" || b == "" {
		return false
	}
	if _, err := runGit(ctx, mainRepo, nil, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+b); err == nil {
		return true
	}
	out, err := runGit(ctx, mainRepo, nil, "for-each-ref", "--format=%(refname)", "refs/remotes/pebble/")
	if err != nil || strings.TrimSpace(out) == "" {
		return false
	}
	headSuffix := "/heads/" + b
	wipSuffix := "/wip/" + b
	for _, line := range strings.Split(out, "\n") {
		ref := strings.TrimSpace(line)
		if ref == "" {
			continue
		}
		if strings.HasSuffix(ref, headSuffix) || strings.HasSuffix(ref, wipSuffix) {
			return true
		}
	}
	return false
}
