package hub

import (
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	WorktreeStateActive        = "active"
	WorktreeStateWaiting       = "waiting"
	WorktreeStateTerminalClean = "terminal_clean"
	WorktreeStateTerminalDirty = "terminal_dirty"
	WorktreeStateOrphan        = "orphan"
)

// ErrWorktreeNotFound indicates that the requested worktree entry does not exist.
var ErrWorktreeNotFound = errors.New("worktree not found")

// WorktreeEntry describes a managed worktree, temp_dir, or orphan branch/directory tracked by Pebble.
type WorktreeEntry struct {
	ID           string `json:"id"`
	TaskID       string `json:"taskId,omitempty"`
	BotID        string `json:"botId,omitempty"`
	RippleID     string `json:"rippleId,omitempty"`
	Alias        string `json:"alias,omitempty"`
	RepoRoot     string `json:"repoRoot,omitempty"`
	WorktreePath string `json:"worktreePath,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Isolation    string `json:"isolation,omitempty"`
	TaskStatus   string `json:"taskStatus,omitempty"`
	State        string `json:"state"` // active | waiting | terminal_clean | terminal_dirty | orphan
	DirtyFiles   int    `json:"dirtyFiles"`
	CreatedAt    string `json:"createdAt,omitempty"`
}

// WorktreePruneRequest configures selective or bulk worktree garbage collection.
type WorktreePruneRequest struct {
	BotID          string   `json:"botId,omitempty"`
	RepoRoot       string   `json:"repoRoot,omitempty"`
	DryRun         bool     `json:"dryRun,omitempty"`
	IncludeDirty   bool     `json:"includeDirty,omitempty"`
	OlderThanHours int      `json:"olderThanHours,omitempty"`
	TaskIDs        []string `json:"taskIds,omitempty"`
	OrphanOnly     bool     `json:"orphanOnly,omitempty"`
}

// WorktreePruneResult summarizes entries removed, skipped, and any errors encountered during pruning.
type WorktreePruneResult struct {
	Removed []WorktreeEntry `json:"removed"`
	Skipped []WorktreeEntry `json:"skipped"`
	Errors  []string        `json:"errors,omitempty"`
}

// ListWorktrees inventories managed worktrees, temp_dirs, and crash-orphans by cross-referencing
// SQLite bot_tasks, <stateDir>/worktrees/*, <stateDir>/task-dirs/*, and git branches/refs.
func (h *Hub) ListWorktrees(ctx context.Context, botID, repoRoot, statusFilter string) ([]WorktreeEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	botFilter := strings.TrimSpace(botID)
	repoFilter := strings.TrimSpace(repoRoot)
	if repoFilter != "" {
		if mr, ok := gitMainRepoRoot(ctx, repoFilter); ok {
			repoFilter = mr
		} else {
			repoFilter = evalCleanPath(repoFilter)
		}
	}
	stFilter := strings.ToLower(strings.TrimSpace(statusFilter))

	knownTaskPaths := make(map[string]bool)
	knownTaskBranches := make(map[string]bool)
	knownRepos := make(map[string]bool)
	rippleTargetPaths := make(map[string]bool)
	rippleTargetBranches := make(map[string]bool)
	activeTaskSegs := h.snapshotActiveTaskSegments()

	if h.store != nil {
		if ripples, err := h.store.ListRipplesWithTargetWorktree(); err == nil {
			for _, r := range ripples {
				if p := strings.TrimSpace(r.TargetWorktreePath); p != "" {
					rippleTargetPaths[evalCleanPath(p)] = true
				}
				if b := strings.TrimSpace(r.TargetBranch); b != "" {
					rippleTargetBranches[b] = true
				}
				if rr := strings.TrimSpace(r.RepoRoot); rr != "" {
					if mr, ok := gitMainRepoRoot(ctx, rr); ok {
						knownRepos[mr] = true
					}
				}
			}
		}
	}

	h.lanesMu.RLock()
	if h.cfg != nil {
		for _, b := range h.cfg.Bots {
			if ws := strings.TrimSpace(b.Workspace); ws != "" {
				if mr, ok := gitMainRepoRoot(ctx, ws); ok {
					knownRepos[mr] = true
				}
			}
		}
	}
	h.lanesMu.RUnlock()
	if repoFilter != "" {
		if mr, ok := gitMainRepoRoot(ctx, repoFilter); ok {
			knownRepos[mr] = true
		}
	}

	var entries []WorktreeEntry

	// 1. Collect all DB-backed tasks that hold worktree/temp_dir metadata.
	if h.store != nil {
		allTasks, err := h.store.ListBotTasksWithWorktree("")
		if err != nil {
			return nil, err
		}
		for _, t := range allTasks {
			if t.WorktreePath != "" {
				knownTaskPaths[evalCleanPath(t.WorktreePath)] = true
			}
			if t.WorktreeBranch != "" {
				knownTaskBranches[t.WorktreeBranch] = true
			}
			// Skip pure current-isolation tasks that only carry a hidden checkpoint ref.
			if t.WorktreePath == "" && t.WorktreeBranch == "" &&
				t.Isolation != state.TaskIsolationWorktree && t.Isolation != state.TaskIsolationTempDir {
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
			if t.WorktreePath != "" {
				if info, serr := os.Stat(t.WorktreePath); serr == nil && info.IsDir() {
					if t.Isolation == state.TaskIsolationTempDir {
						dirty = countTempDirFiles(t.WorktreePath)
					} else {
						dirty = countGitWorktreeDirtyFiles(ctx, t.WorktreePath, t.BaseRef, taskBaseRefName(t.ID))
					}
				}
			}

			wtState := h.classifyTaskWorktreeState(t, dirty)
			entry := WorktreeEntry{
				ID:           t.ID,
				TaskID:       t.ID,
				BotID:        t.BotID,
				RippleID:     t.RippleID,
				Alias:        t.Alias,
				RepoRoot:     taskRepo,
				WorktreePath: t.WorktreePath,
				Branch:       t.WorktreeBranch,
				Isolation:    t.Isolation,
				TaskStatus:   t.Status,
				State:        wtState,
				DirtyFiles:   dirty,
				CreatedAt:    t.CreatedAt,
			}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}

	// 2. Scan <stateDir>/worktrees/* for orphan directories with no matching DB task or Ripple target worktree.
	wtRoot := filepath.Join(h.stateDir(), "worktrees")
	if dirEntries, err := os.ReadDir(wtRoot); err == nil {
		for _, de := range dirEntries {
			if !de.IsDir() {
				continue
			}
			name := de.Name()
			fullPath := filepath.Join(wtRoot, name)
			cleanPath := evalCleanPath(fullPath)
			if knownTaskPaths[cleanPath] || rippleTargetPaths[cleanPath] || activeTaskSegs[name] || h.isInFlightManagedDir(name) {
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
				branch = strings.TrimSpace(b)
				if branch != "" {
					knownTaskBranches[branch] = true
				}
			}
			dirty := countGitWorktreeDirtyFiles(ctx, fullPath, "", "refs/pebble/base/"+sanitizeTaskPathSegment(name))
			createdAt := dirModTimeUTC(de)

			entry := WorktreeEntry{
				ID:           "orphan:worktree:" + name,
				RepoRoot:     orphanRepo,
				WorktreePath: fullPath,
				Branch:       branch,
				Isolation:    state.TaskIsolationWorktree,
				State:        WorktreeStateOrphan,
				DirtyFiles:   dirty,
				CreatedAt:    createdAt,
			}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}

	// 3. Scan <stateDir>/task-dirs/* for orphan temp_dir directories.
	tdRoot := filepath.Join(h.stateDir(), "task-dirs")
	if dirEntries, err := os.ReadDir(tdRoot); err == nil {
		for _, de := range dirEntries {
			if !de.IsDir() {
				continue
			}
			name := de.Name()
			fullPath := filepath.Join(tdRoot, name)
			cleanPath := evalCleanPath(fullPath)
			if knownTaskPaths[cleanPath] || activeTaskSegs[name] || h.isInFlightManagedDir(name) {
				continue
			}
			dirty := countTempDirFiles(fullPath)
			entry := WorktreeEntry{
				ID:           "orphan:tempdir:" + name,
				WorktreePath: fullPath,
				Isolation:    state.TaskIsolationTempDir,
				State:        WorktreeStateOrphan,
				DirtyFiles:   dirty,
				CreatedAt:    dirModTimeUTC(de),
			}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}

	// 4. Scan known git repos for dangling pebble/* branches not checked out in any worktree
	//    and not belonging to any DB task or Ripple targetBranch.
	repoList := make([]string, 0, len(knownRepos))
	for rr := range knownRepos {
		repoList = append(repoList, rr)
	}
	sort.Strings(repoList)
	for _, rr := range repoList {
		checkedOut := make(map[string]bool)
		if porc, perr := runGit(ctx, rr, nil, "worktree", "list", "--porcelain"); perr == nil {
			for _, wt := range parseGitWorktreeListPorcelain(porc) {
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
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			branch := strings.TrimSpace(parts[0])
			created := ""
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
			}
			entry := WorktreeEntry{
				ID:         "orphan:branch:" + repoTag + ":" + branch,
				RepoRoot:   rr,
				Branch:     branch,
				Isolation:  state.TaskIsolationWorktree,
				State:      WorktreeStateOrphan,
				DirtyFiles: dirty,
				CreatedAt:  created,
			}
			if matchesWorktreeFilters(entry, botFilter, repoFilter, stFilter) {
				entries = append(entries, entry)
			}
		}
	}

	if entries == nil {
		entries = []WorktreeEntry{}
	}
	return entries, nil
}

// PruneWorktrees removes eligible terminal or orphan worktrees according to req.
// Active/waiting worktrees are never pruned; dirty worktrees are preserved unless IncludeDirty is true.
func (h *Hub) PruneWorktrees(ctx context.Context, req WorktreePruneRequest) (*WorktreePruneResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res := &WorktreePruneResult{
		Removed: []WorktreeEntry{},
		Skipped: []WorktreeEntry{},
	}

	entries, err := h.ListWorktrees(ctx, req.BotID, req.RepoRoot, "")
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

	var cutoff time.Time
	if req.OlderThanHours > 0 {
		cutoff = time.Now().UTC().Add(-time.Duration(req.OlderThanHours) * time.Hour)
	}

	touchedRepos := make(map[string]bool)
	for _, entry := range entries {
		if len(idFilter) > 0 && !idFilter[entry.ID] && !idFilter[entry.TaskID] {
			continue
		}
		if entry.State == WorktreeStateActive || entry.State == WorktreeStateWaiting {
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		if req.OrphanOnly && entry.State != WorktreeStateOrphan {
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		if !cutoff.IsZero() && entry.CreatedAt != "" {
			if ts, ok := parseWorktreeTimestamp(entry.CreatedAt); ok && ts.After(cutoff) {
				res.Skipped = append(res.Skipped, entry)
				continue
			}
		}
		if entry.DirtyFiles > 0 && !req.IncludeDirty {
			res.Skipped = append(res.Skipped, entry)
			continue
		}

		if req.DryRun {
			res.Removed = append(res.Removed, entry)
			continue
		}

		if rerr := h.removeWorktreeEntry(ctx, entry); rerr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", entry.ID, rerr))
			res.Skipped = append(res.Skipped, entry)
			continue
		}
		res.Removed = append(res.Removed, entry)
		if entry.RepoRoot != "" {
			touchedRepos[entry.RepoRoot] = true
		}
	}

	if !req.DryRun {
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

// RemoveWorktree removes a single worktree entry identified by entry.ID or entry.TaskID.
// Active tasks are always rejected; waiting or dirty entries require force=true.
func (h *Hub) RemoveWorktree(ctx context.Context, id string, force bool) (*WorktreeEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrWorktreeNotFound
	}
	entries, err := h.ListWorktrees(ctx, "", "", "")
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
	if target.State == WorktreeStateWaiting && !force {
		return nil, errors.New("cannot remove worktree of a waiting task without force=true")
	}
	if target.DirtyFiles > 0 && !force {
		return nil, fmt.Errorf("worktree %q has %d dirty file(s); pass force=true to remove anyway", id, target.DirtyFiles)
	}
	if err := h.removeWorktreeEntry(ctx, *target); err != nil {
		return nil, err
	}
	return target, nil
}

func (h *Hub) removeWorktreeEntry(ctx context.Context, entry WorktreeEntry) error {
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()

	// DB-backed task worktree/temp_dir removal: coordinate via taskOps and field-scoped DB update.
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
				if branch == "" {
					branch = task.WorktreeBranch
				}
				if branch != "" && strings.HasPrefix(branch, "pebble/") {
					_, _ = runGit(cleanCtx, mainRepo, nil, "branch", "-D", branch)
				}
				if task.ID == "" {
					task.ID = entry.TaskID
				}
				deleteTaskRefs(cleanCtx, mainRepo, task)
			}
			unlockRepo()
		}

		if h.store != nil {
			if err := h.store.UpdateBotTaskWorktree(entry.TaskID, "", "", "", ""); err != nil && !errors.Is(err, state.ErrTaskNotFound) {
				return err
			}
		}
		return nil
	}

	// Orphan directory or branch removal.
	// Re-check that no in-flight task/ripple claimed this directory since ListWorktrees ran.
	if entry.WorktreePath != "" {
		dirName := filepath.Base(entry.WorktreePath)
		if h.snapshotActiveTaskSegments()[dirName] || h.isInFlightManagedDir(dirName) {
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
		if entry.Branch != "" && strings.HasPrefix(entry.Branch, "pebble/") {
			_, _ = runGit(cleanCtx, mainRepo, nil, "branch", "-D", entry.Branch)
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

func (h *Hub) snapshotActiveTaskSegments() map[string]bool {
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	segs := make(map[string]bool, len(h.taskRuns))
	for id := range h.taskRuns {
		segs[sanitizeTaskPathSegment(id)] = true
	}
	return segs
}

func (h *Hub) isInFlightManagedDir(dirName string) bool {
	if h.store == nil || dirName == "" {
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
	h.tasksMu.Lock()
	_, activeRun := h.taskRuns[t.ID]
	h.tasksMu.Unlock()
	if activeRun {
		return WorktreeStateActive
	}
	switch t.Status {
	case state.TaskStatusWaiting, state.TaskStatusPausedQuota:
		return WorktreeStateWaiting
	case state.TaskStatusCompleted, state.TaskStatusFailed, state.TaskStatusCancelled:
		if dirtyFiles > 0 {
			return WorktreeStateTerminalDirty
		}
		return WorktreeStateTerminalClean
	default:
		return WorktreeStateActive
	}
}

func matchesWorktreeFilters(entry WorktreeEntry, botFilter, repoFilter, statusFilter string) bool {
	if botFilter != "" && entry.BotID != botFilter {
		return false
	}
	if repoFilter != "" && evalCleanPath(entry.RepoRoot) != repoFilter {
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
	if _, ok := gitRepoTopLevel(ctx, wtPath); !ok {
		// Directory exists on disk but is no longer a valid git worktree; treat non-empty contents as dirty.
		return countTempDirFiles(wtPath)
	}
	headSHA, herr := runGit(ctx, wtPath, nil, "rev-parse", "--verify", "HEAD")
	var baseSHA string
	if strings.TrimSpace(taskBaseRef) != "" {
		baseSHA, _ = runGit(ctx, wtPath, nil, "rev-parse", "--verify", strings.TrimSpace(taskBaseRef))
	}
	if baseSHA == "" && strings.TrimSpace(fallbackBaseRef) != "" {
		baseSHA, _ = runGit(ctx, wtPath, nil, "rev-parse", "--verify", strings.TrimSpace(fallbackBaseRef))
	}

	// Fast path: HEAD == baseSHA (no agent commits in worktree); porcelain -unormal -z needs no temp index.
	if herr == nil && headSHA != "" && (baseSHA == "" || baseSHA == headSHA) {
		raw, _, err := runGitRaw(ctx, wtPath, nil, 0, "status", "--porcelain", "-unormal", "-z")
		if err != nil {
			return 0
		}
		return countPorcelainZDirtyPaths(raw)
	}

	// Worktree HEAD moved ahead of baseRef (or incremental baseRef exists): exact diff via temp intent-to-add index.
	if baseSHA == "" {
		baseSHA = headSHA
	}
	if baseSHA == "" {
		return 0
	}
	tmpDir, idxPath, err := prepareIntentToAddIndex(ctx, wtPath)
	if err != nil {
		return 0
	}
	defer os.RemoveAll(tmpDir)
	gitEnv := []string{"GIT_INDEX_FILE=" + idxPath}
	diffArgs := append(
		deterministicGitDiffArgs("--name-only", "-z", baseSHA, "--", "."),
		pebbleGitExcludePathspecs()...,
	)
	raw, _, err := runGitRaw(ctx, wtPath, gitEnv, 0, diffArgs...)
	if err != nil {
		return 0
	}
	seen := make(map[string]bool)
	for _, tok := range bytes.Split(raw, []byte{0}) {
		p := string(tok)
		if p != "" && !isPebbleExcludedPath(p) {
			seen[p] = true
		}
	}
	return len(seen)
}

func countPorcelainZDirtyPaths(raw []byte) int {
	if len(raw) == 0 {
		return 0
	}
	tokens := bytes.Split(raw, []byte{0})
	seen := make(map[string]bool)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) < 4 {
			continue
		}
		x, y := tok[0], tok[1]
		p := string(tok[3:])
		if p != "" && !isPebbleExcludedPath(p) {
			seen[p] = true
		}
		// Renames/copies in porcelain v1 -z emit an extra NUL-terminated orig_path token.
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++
		}
	}
	return len(seen)
}

func countTempDirFiles(dir string) int {
	count := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == dir {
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
		if !d.IsDir() {
			count++
		}
		return nil
	})
	return count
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
