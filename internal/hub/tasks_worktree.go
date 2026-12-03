package hub

import (
	"bot-hub/internal/state"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	emptyGitTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	taskDiffTimeout = 30 * time.Second
)

// maxTaskDiffBytes caps git diff patch output to protect Hub memory against giant diffs.
// Declared as a var so tests can verify truncation/rollback limits deterministically.
var maxTaskDiffBytes = 4 << 20

// TaskDiffFile summarizes a single file changed in a BotTask workspace/checkpoint.
type TaskDiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
}

// TaskDiffResult describes the git diff and hidden checkpoint state for a BotTask.
type TaskDiffResult struct {
	TaskID        string         `json:"taskId"`
	Branch        string         `json:"branch,omitempty"`
	WorktreePath  string         `json:"worktreePath,omitempty"`
	CheckpointRef string         `json:"checkpointRef,omitempty"`
	Files         []TaskDiffFile `json:"files"`
	Patch         string         `json:"patch"`
	Truncated     bool           `json:"truncated,omitempty"`
}

// TaskRollbackResult describes the outcome of rolling back a BotTask's isolated changes.
type TaskRollbackResult struct {
	TaskID          string `json:"taskId"`
	RolledBack      bool   `json:"rolledBack"`
	RemovedWorktree bool   `json:"removedWorktree,omitempty"`
	Branch          string `json:"branch,omitempty"`
	WorktreePath    string `json:"worktreePath,omitempty"`
}

// ErrLandConflict indicates a worktree patch cannot be cleanly applied onto the main workspace.
var ErrLandConflict = errors.New("worktree changes conflict with main workspace")

// TaskLandResult describes the outcome of landing a BotTask's isolated worktree changes into the main workspace.
type TaskLandResult struct {
	TaskID          string   `json:"taskId"`
	Landed          bool     `json:"landed"`
	Clean           bool     `json:"clean,omitempty"`
	Branch          string   `json:"branch,omitempty"`
	AppliedFiles    []string `json:"appliedFiles,omitempty"`
	Conflicts       []string `json:"conflicts,omitempty"`
	RemovedWorktree bool     `json:"removedWorktree,omitempty"`
	Error           string   `json:"error,omitempty"`
}

func (h *Hub) stateDir() string {
	if h.store != nil && h.store.DBPath() != "" && h.store.DBPath() != ":memory:" {
		return filepath.Dir(h.store.DBPath())
	}
	if h.cfg != nil && h.cfg.StateFile != "" {
		return filepath.Dir(h.cfg.StateFile)
	}
	if h.cfg != nil && h.cfg.MessagesDir != "" {
		return filepath.Dir(h.cfg.MessagesDir)
	}
	if h.cfg != nil && h.cfg.ProjectRoot != "" {
		return filepath.Join(h.cfg.ProjectRoot, "state")
	}
	return filepath.Join(os.TempDir(), "pebble-state")
}

func sanitizeTaskPathSegment(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), ".")
	if s == "" {
		return "task"
	}
	return s
}

func taskBaseRefName(taskID string) string {
	return "refs/pebble/base/" + sanitizeTaskPathSegment(taskID)
}

func normalizeTaskIsolation(raw string) (string, error) {
	iso := strings.ToLower(strings.TrimSpace(raw))
	switch iso {
	case "", state.TaskIsolationCurrent, state.TaskIsolationWorktree, state.TaskIsolationTempDir:
		return iso, nil
	default:
		return "", fmt.Errorf("invalid isolation %q (expected current, worktree, or temp_dir)", raw)
	}
}

func evalCleanPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(abs)
}

func buildGitArgs(dir string, args ...string) []string {
	fullArgs := make([]string, 0, len(args)+4)
	fullArgs = append(fullArgs, "-c", "core.quotepath=false")
	if strings.TrimSpace(dir) != "" {
		fullArgs = append(fullArgs, "-C", dir)
	}
	fullArgs = append(fullArgs, args...)
	return fullArgs
}

func runGit(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, "git", buildGitArgs(dir, args...)...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimRight(stdout.String(), "\r\n"), nil
}

type boundedGitWriter struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
	onExceed  func()
}

func (w *boundedGitWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.limit <= 0 {
		return w.buf.Write(p)
	}
	rem := w.limit - w.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = w.buf.Write(p)
			return len(p), nil
		}
		_, _ = w.buf.Write(p[:rem])
	}
	if !w.truncated {
		w.truncated = true
		if w.onExceed != nil {
			w.onExceed()
		}
	}
	return len(p), nil
}

// runGitRaw executes git without stripping trailing newlines or CRLF, bounding
// stdout to maxBytes so huge binary diffs cannot exhaust Hub memory.
func runGitRaw(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "git", buildGitArgs(dir, args...)...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	out := &boundedGitWriter{
		limit:    maxBytes,
		onExceed: cancel,
	}
	var stderr bytes.Buffer
	cmd.Stdout = out
	cmd.Stderr = &stderr
	err := cmd.Run()

	out.mu.Lock()
	data := append([]byte(nil), out.buf.Bytes()...)
	truncated := out.truncated
	out.mu.Unlock()

	if truncated {
		return data, true, nil
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, false, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return data, false, nil
}

func gitRepoTopLevel(ctx context.Context, dir string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	top, err := runGit(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(top) == "" {
		return "", false
	}
	return evalCleanPath(top), true
}

// gitMainRepoRoot resolves the primary repository root (via --git-common-dir)
// so worktree cleanup commands remain valid even after a linked worktree directory
// has been deleted.
func gitMainRepoRoot(ctx context.Context, dir string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	commonDir, err := runGit(ctx, dir, nil, "rev-parse", "--git-common-dir")
	if err == nil && strings.TrimSpace(commonDir) != "" {
		if !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(dir, commonDir)
		}
		commonDir = evalCleanPath(commonDir)
		if filepath.Base(commonDir) == ".git" {
			return filepath.Dir(commonDir), true
		}
		return commonDir, true
	}
	return gitRepoTopLevel(ctx, dir)
}

func snapshotWorkingTreeRef(ctx context.Context, repoRoot, refName, parentSHA, commitMsg string) error {
	tmpDir, err := os.MkdirTemp("", "pebble-ckpt-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	idxPath := filepath.Join(tmpDir, "index")
	gitEnv := []string{
		"GIT_INDEX_FILE=" + idxPath,
		"GIT_AUTHOR_NAME=Pebble",
		"GIT_AUTHOR_EMAIL=pebble@local",
		"GIT_COMMITTER_NAME=Pebble",
		"GIT_COMMITTER_EMAIL=pebble@local",
	}

	if headSHA, headErr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); headErr == nil && headSHA != "" {
		if _, err := runGit(ctx, repoRoot, gitEnv, "read-tree", "HEAD"); err != nil {
			return err
		}
	}
	if _, err := runGit(ctx, repoRoot, gitEnv, "add", "-A"); err != nil {
		return err
	}
	treeSHA, err := runGit(ctx, repoRoot, gitEnv, "write-tree")
	if err != nil {
		return err
	}

	commitArgs := []string{"commit-tree", treeSHA, "-m", commitMsg}
	if strings.TrimSpace(parentSHA) != "" {
		commitArgs = append(commitArgs, "-p", strings.TrimSpace(parentSHA))
	}
	commitSHA, err := runGit(ctx, repoRoot, gitEnv, commitArgs...)
	if err != nil {
		return err
	}
	if _, err := runGit(ctx, repoRoot, nil, "update-ref", refName, commitSHA); err != nil {
		return err
	}
	return nil
}

func (h *Hub) prepareTaskIsolation(ctx context.Context, task *state.BotTask, includeDirty bool, projectID, fromRef string) error {
	if task == nil || isRemoteAgentTask(task.Kind, task.DeviceID) {
		return nil
	}
	seg := sanitizeTaskPathSegment(task.ID)
	switch task.Isolation {
	case state.TaskIsolationWorktree:
		baseDir := strings.TrimSpace(task.Workdir)
		if baseDir == "" {
			return errors.New("workdir is required for worktree isolation")
		}
		repoRoot, ok := gitRepoTopLevel(ctx, baseDir)
		if !ok {
			return fmt.Errorf("isolation %q requires workdir %q to be inside a git repository", state.TaskIsolationWorktree, baseDir)
		}
		wtRoot := filepath.Join(h.stateDir(), "worktrees")
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			return err
		}
		wtPath := filepath.Join(wtRoot, seg)
		branch := "pebble/task-" + seg
		var startRef, baseRef string
		if trimmedFrom := strings.TrimSpace(fromRef); trimmedFrom != "" {
			resolvedSHA, err := resolveTaskFromRef(ctx, repoRoot, trimmedFrom, h.ProjectRefNamespace(projectID))
			if err != nil {
				return err
			}
			startRef = resolvedSHA
			baseRef = resolvedSHA
		} else {
			headSHA, err := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
			if err != nil || headSHA == "" {
				return fmt.Errorf("git repository %q has no HEAD commit for worktree isolation: %w", repoRoot, err)
			}
			startRef = headSHA
			baseRef = headSHA

			if includeDirty {
				if statusOut, serr := runGit(ctx, repoRoot, nil, "status", "--porcelain"); serr == nil && strings.TrimSpace(statusOut) != "" {
					if snapRef, snapErr := captureDirtyBaseRef(ctx, repoRoot, headSHA, seg); snapErr == nil && snapRef != "" {
						startRef = snapRef
						baseRef = snapRef
					}
				}
			}
		}

		if _, err := runGit(ctx, repoRoot, nil, "worktree", "add", "-b", branch, wtPath, startRef); err != nil {
			if strings.HasPrefix(baseRef, "refs/pebble/bases/") {
				_, _ = runGit(ctx, repoRoot, nil, "update-ref", "-d", baseRef)
			}
			return err
		}
		// Pin the pre-task baseline commit ref so agent commits inside the worktree
		// remain visible in GetTaskDiff and revertible via RollbackTask.
		if _, err := runGit(ctx, repoRoot, nil, "update-ref", taskBaseRefName(task.ID), startRef); err != nil {
			_, _ = runGit(ctx, repoRoot, nil, "worktree", "remove", "--force", wtPath)
			_, _ = runGit(ctx, repoRoot, nil, "branch", "-D", branch)
			if strings.HasPrefix(baseRef, "refs/pebble/bases/") {
				_, _ = runGit(ctx, repoRoot, nil, "update-ref", "-d", baseRef)
			}
			return err
		}
		task.WorktreePath = wtPath
		task.WorktreeBranch = branch
		task.BaseRef = baseRef

	case state.TaskIsolationCurrent:
		baseDir := strings.TrimSpace(task.Workdir)
		if repoRoot, ok := gitRepoTopLevel(ctx, baseDir); ok {
			// Snapshot the pre-task working tree (including any pre-existing uncommitted
			// user changes) into a hidden baseline ref so diff/rollback only covers edits
			// made by this task and never clobbers pre-existing dirty user files.
			headSHA, _ := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
			_ = snapshotWorkingTreeRef(ctx, repoRoot, taskBaseRefName(task.ID), headSHA, "pebble baseline "+task.ID)
		}

	case state.TaskIsolationTempDir:
		dir := filepath.Join(h.stateDir(), "task-dirs", seg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		task.WorktreePath = dir
	}
	return nil
}

func captureDirtyBaseRef(ctx context.Context, repoRoot, headSHA, seg string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "pebble-base-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	gitEnv := []string{
		"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index"),
		"GIT_AUTHOR_NAME=Pebble",
		"GIT_AUTHOR_EMAIL=pebble@local",
		"GIT_COMMITTER_NAME=Pebble",
		"GIT_COMMITTER_EMAIL=pebble@local",
	}
	if headSHA != "" {
		if _, err := runGit(ctx, repoRoot, gitEnv, "read-tree", headSHA); err != nil {
			return "", err
		}
	}
	if _, err := runGit(ctx, repoRoot, gitEnv, "add", "-A"); err != nil {
		return "", err
	}
	treeSHA, err := runGit(ctx, repoRoot, gitEnv, "write-tree")
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", treeSHA, "-m", "pebble dirty base " + seg}
	if headSHA != "" {
		args = append(args, "-p", headSHA)
	}
	commitSHA, err := runGit(ctx, repoRoot, gitEnv, args...)
	if err != nil {
		return "", err
	}
	refName := "refs/pebble/bases/" + seg
	if _, err := runGit(ctx, repoRoot, nil, "update-ref", refName, commitSHA); err != nil {
		return "", err
	}
	return refName, nil
}

func (h *Hub) effectiveTaskExecDir(task state.BotTask, botWorkspace string) string {
	if strings.TrimSpace(task.WorktreePath) != "" {
		if task.Isolation == state.TaskIsolationWorktree && strings.TrimSpace(task.Workdir) != "" {
			if repoRoot, ok := gitRepoTopLevel(context.Background(), task.Workdir); ok {
				if rel, err := filepath.Rel(repoRoot, evalCleanPath(task.Workdir)); err == nil && rel != "." && rel != "" && !strings.HasPrefix(rel, "..") {
					sub := filepath.Join(task.WorktreePath, rel)
					if info, err := os.Stat(sub); err == nil && info.IsDir() {
						return sub
					}
				}
			}
		}
		return task.WorktreePath
	}
	if strings.TrimSpace(task.Workdir) != "" {
		return task.Workdir
	}
	return botWorkspace
}

func (h *Hub) captureTaskCheckpoint(ctx context.Context, task *state.BotTask) error {
	if task == nil || isRemoteAgentTask(task.Kind, task.DeviceID) {
		return nil
	}
	if task.Isolation != state.TaskIsolationWorktree && task.Isolation != state.TaskIsolationCurrent {
		return nil
	}
	targetDir := strings.TrimSpace(task.WorktreePath)
	if targetDir == "" {
		targetDir = strings.TrimSpace(task.Workdir)
	}
	repoRoot, ok := gitRepoTopLevel(ctx, targetDir)
	if !ok {
		return nil
	}

	parentSHA, baseErr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", taskBaseRefName(task.ID))
	if baseErr != nil || parentSHA == "" {
		parentSHA, _ = runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
	}

	refName := "refs/pebble/checkpoints/" + sanitizeTaskPathSegment(task.ID)
	if err := snapshotWorkingTreeRef(ctx, repoRoot, refName, parentSHA, "pebble checkpoint "+task.ID); err != nil {
		return err
	}

	if h.store != nil {
		h.tasksMu.Lock()
		if cur, ok, gErr := h.store.GetBotTask(task.ID); gErr == nil && ok {
			if cur.Status != state.TaskStatusCancelled {
				cur.CheckpointRef = refName
				_ = h.store.UpdateBotTask(cur)
				task.CheckpointRef = refName
			}
		}
		h.tasksMu.Unlock()
	} else {
		task.CheckpointRef = refName
	}
	return nil
}

func (h *Hub) resolveTaskGitRepo(ctx context.Context, task state.BotTask) (string, error) {
	for _, cand := range []string{task.WorktreePath, task.Workdir} {
		if strings.TrimSpace(cand) == "" {
			continue
		}
		if root, ok := gitRepoTopLevel(ctx, cand); ok {
			return root, nil
		}
	}
	return "", errors.New("task does not have an accessible git workspace")
}

// GetTaskDiff computes the git diff files and patch for a BotTask against its pre-task baseline and hidden checkpoint.
func (h *Hub) GetTaskDiff(ctx context.Context, taskID string) (*TaskDiffResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, taskDiffTimeout)
		defer cancel()
	}

	task, ok, err := h.store.GetBotTask(strings.TrimSpace(taskID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}

	res := &TaskDiffResult{
		TaskID:        task.ID,
		Branch:        task.WorktreeBranch,
		WorktreePath:  task.WorktreePath,
		CheckpointRef: task.CheckpointRef,
		Files:         []TaskDiffFile{},
	}

	repoDir, err := h.resolveTaskGitRepo(ctx, task)
	if err != nil {
		return res, err
	}

	baseRefName := taskBaseRefName(task.ID)
	recordedBaseSHA, _ := runGit(ctx, repoDir, nil, "rev-parse", "--verify", baseRefName)

	var (
		statusOut string
		numOut    string
		patchRaw  []byte
		truncated bool
	)

	var baseRef, targetRef string
	if task.BaseRef != "" {
		if verified, err := runGit(ctx, repoDir, nil, "rev-parse", "--verify", task.BaseRef); err == nil && verified != "" {
			baseRef = verified
		}
	}
	if task.CheckpointRef != "" {
		if _, err := runGit(ctx, repoDir, nil, "rev-parse", "--verify", task.CheckpointRef); err == nil {
			targetRef = task.CheckpointRef
			if baseRef == "" {
				if recordedBaseSHA != "" {
					baseRef = recordedBaseSHA
				} else if parent, perr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", task.CheckpointRef+"^"); perr == nil && parent != "" {
					baseRef = parent
				} else {
					baseRef = emptyGitTreeSHA
				}
			}
		}
	}

	if targetRef != "" {
		statusOut, err = runGit(ctx, repoDir, nil, "diff", "--name-status", "--no-renames", baseRef, targetRef)
		if err != nil {
			return nil, err
		}
		numOut, err = runGit(ctx, repoDir, nil, "diff", "--numstat", "--no-renames", baseRef, targetRef)
		if err != nil {
			return nil, err
		}
		patchRaw, truncated, err = runGitRaw(ctx, repoDir, nil, maxTaskDiffBytes, "diff", "--binary", "--no-color", baseRef, targetRef)
		if err != nil {
			return nil, err
		}
	} else {
		// Active/uncheckpointed workspace: compare temp index via `git diff --cached`
		// to avoid creating loose git objects on every diff poll.
		if baseRef == "" {
			baseRef = recordedBaseSHA
		}
		if baseRef == "" {
			headSHA, herr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", "HEAD")
			if herr != nil || headSHA == "" {
				return res, nil
			}
			baseRef = headSHA
		}
		tmpDir, merr := os.MkdirTemp("", "pebble-diff-*")
		if merr != nil {
			return nil, merr
		}
		defer os.RemoveAll(tmpDir)
		gitEnv := []string{"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index")}
		if headSHA, herr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
			_, _ = runGit(ctx, repoDir, gitEnv, "read-tree", "HEAD")
		}
		if _, err := runGit(ctx, repoDir, gitEnv, "add", "-A"); err != nil {
			return nil, err
		}
		statusOut, err = runGit(ctx, repoDir, gitEnv, "diff", "--cached", "--name-status", "--no-renames", baseRef)
		if err != nil {
			return nil, err
		}
		numOut, err = runGit(ctx, repoDir, gitEnv, "diff", "--cached", "--numstat", "--no-renames", baseRef)
		if err != nil {
			return nil, err
		}
		patchRaw, truncated, err = runGitRaw(ctx, repoDir, gitEnv, maxTaskDiffBytes, "diff", "--cached", "--binary", "--no-color", baseRef)
		if err != nil {
			return nil, err
		}
	}

	statusByPath := make(map[string]string)
	for _, line := range strings.Split(statusOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) == 2 {
			statusByPath[parts[1]] = parts[0]
		}
	}

	var files []TaskDiffFile
	for _, line := range strings.Split(numOut, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		addN, _ := strconv.Atoi(parts[0])
		delN, _ := strconv.Atoi(parts[1])
		p := parts[2]
		files = append(files, TaskDiffFile{
			Path:      p,
			Status:    statusByPath[p],
			Additions: addN,
			Deletions: delN,
		})
	}
	if files == nil {
		files = []TaskDiffFile{}
	}
	res.Files = files
	res.Patch = string(patchRaw)
	res.Truncated = truncated
	return res, nil
}

// RollbackTask restores the workspace changes or removes the task's isolated worktree and branch cleanly.
func (h *Hub) RollbackTask(ctx context.Context, taskID string, removeWorktree bool) (*TaskRollbackResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)

	h.tasksMu.Lock()
	if _, active := h.taskRuns[taskID]; active {
		h.tasksMu.Unlock()
		return nil, errors.New("cannot rollback active task; cancel it first")
	}
	if _, rolling := h.rollingBackTasks[taskID]; rolling {
		h.tasksMu.Unlock()
		return nil, errors.New("task rollback already in progress")
	}
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	if !ok {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if !state.IsTaskTerminalStatus(task.Status) {
		h.tasksMu.Unlock()
		return nil, errors.New("cannot rollback active task; cancel it first")
	}
	if h.rollingBackTasks == nil {
		h.rollingBackTasks = make(map[string]chan struct{})
	}
	rbDone := make(chan struct{})
	h.rollingBackTasks[taskID] = rbDone
	h.tasksMu.Unlock()

	released := false
	releaseRollback := func() {
		if released {
			return
		}
		released = true
		h.tasksMu.Lock()
		if cur, ok := h.rollingBackTasks[taskID]; ok && cur == rbDone {
			delete(h.rollingBackTasks, taskID)
		}
		h.tasksMu.Unlock()
		close(rbDone)
	}
	defer releaseRollback()

	res := &TaskRollbackResult{
		TaskID:       task.ID,
		RolledBack:   true,
		Branch:       task.WorktreeBranch,
		WorktreePath: task.WorktreePath,
	}

	baseRefName := taskBaseRefName(task.ID)

	switch {
	case task.Isolation == state.TaskIsolationWorktree || task.WorktreeBranch != "":
		var mainRepo string
		if task.Workdir != "" {
			mainRepo, _ = gitMainRepoRoot(ctx, task.Workdir)
		}
		if mainRepo == "" && task.WorktreePath != "" {
			mainRepo, _ = gitMainRepoRoot(ctx, task.WorktreePath)
		}
		if removeWorktree {
			if task.WorktreePath != "" {
				if mainRepo != "" {
					if _, err := runGit(ctx, mainRepo, nil, "worktree", "remove", "--force", task.WorktreePath); err != nil {
						_ = os.RemoveAll(task.WorktreePath)
						_, _ = runGit(ctx, mainRepo, nil, "worktree", "prune")
					}
				} else {
					_ = os.RemoveAll(task.WorktreePath)
				}
				res.RemovedWorktree = true
			}
			if mainRepo != "" && task.WorktreeBranch != "" {
				_, _ = runGit(ctx, mainRepo, nil, "branch", "-D", task.WorktreeBranch)
			}
			if mainRepo != "" && task.CheckpointRef != "" {
				_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.CheckpointRef)
			}
			if mainRepo != "" {
				_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", baseRefName)
				if strings.HasPrefix(task.BaseRef, "refs/pebble/bases/") {
					_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.BaseRef)
				}
			}
			task.WorktreePath = ""
			task.WorktreeBranch = ""
			task.CheckpointRef = ""
			task.BaseRef = ""
		} else if task.WorktreePath != "" {
			if _, err := os.Stat(task.WorktreePath); err == nil {
				resetTarget := "HEAD"
				if task.BaseRef != "" {
					if baseSHA, berr := runGit(ctx, task.WorktreePath, nil, "rev-parse", "--verify", task.BaseRef); berr == nil && baseSHA != "" {
						resetTarget = baseSHA
					}
				}
				if resetTarget == "HEAD" {
					if baseSHA, berr := runGit(ctx, task.WorktreePath, nil, "rev-parse", "--verify", baseRefName); berr == nil && baseSHA != "" {
						resetTarget = baseSHA
					} else if task.CheckpointRef != "" {
						if parent, perr := runGit(ctx, task.WorktreePath, nil, "rev-parse", "--verify", task.CheckpointRef+"^"); perr == nil && parent != "" {
							resetTarget = parent
						}
					}
				}
				if _, err := runGit(ctx, task.WorktreePath, nil, "reset", "--hard", resetTarget); err != nil {
					return nil, err
				}
				if _, err := runGit(ctx, task.WorktreePath, nil, "clean", "-fd"); err != nil {
					return nil, err
				}
			}
			if mainRepo != "" && task.CheckpointRef != "" {
				_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.CheckpointRef)
			}
			task.CheckpointRef = ""
		}

	case task.Isolation == state.TaskIsolationTempDir:
		if removeWorktree && task.WorktreePath != "" {
			if err := os.RemoveAll(task.WorktreePath); err != nil {
				return nil, err
			}
			res.RemovedWorktree = true
			task.WorktreePath = ""
		}

	default:
		if task.CheckpointRef != "" && task.Workdir != "" {
			repoRoot, ok := gitRepoTopLevel(ctx, task.Workdir)
			if !ok {
				return nil, errors.New("task workspace is not an accessible git repository")
			}
			diffRes, derr := h.GetTaskDiff(ctx, task.ID)
			if derr != nil {
				return nil, fmt.Errorf("compute rollback diff: %w", derr)
			}
			if diffRes.Truncated {
				return nil, errors.New("task diff exceeds maximum size for automatic rollback")
			}
			if len(diffRes.Patch) > 0 {
				cmd := exec.CommandContext(ctx, "git", buildGitArgs(repoRoot, "apply", "-R", "-")...)
				cmd.Stdin = bytes.NewReader([]byte(diffRes.Patch))
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				if err := cmd.Run(); err != nil {
					msg := strings.TrimSpace(stderr.String())
					if msg == "" {
						msg = err.Error()
					}
					return nil, fmt.Errorf("git apply -R: %s", msg)
				}
			}
			_, _ = runGit(ctx, repoRoot, nil, "update-ref", "-d", task.CheckpointRef)
			_, _ = runGit(ctx, repoRoot, nil, "update-ref", "-d", baseRefName)
			task.CheckpointRef = ""
		}
	}

	h.tasksMu.Lock()
	_ = h.store.UpdateBotTask(task)
	if cur, ok := h.rollingBackTasks[taskID]; ok && cur == rbDone {
		delete(h.rollingBackTasks, taskID)
	}
	released = true
	h.tasksMu.Unlock()
	close(rbDone)

	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":          task.Status,
		"rolledBack":      true,
		"removedWorktree": res.RemovedWorktree,
		"ts":              time.Now().UTC().Format(time.RFC3339Nano),
	})
	h.broadcast(Event{
		Type:    "task_updated",
		BotID:   task.BotID,
		Payload: task,
	})
	return res, nil
}

// LandTask applies a BotTask's isolated worktree incremental diff onto the main workspace repository.
// It performs a dry-run check first so conflicting patches never partially mutate the main repo.
func (h *Hub) LandTask(ctx context.Context, taskID string, removeWorktree bool) (*TaskLandResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	task, ok, err := h.store.GetBotTask(strings.TrimSpace(taskID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	switch task.Status {
	case state.TaskStatusWaiting, state.TaskStatusCompleted, state.TaskStatusPausedQuota:
	default:
		return nil, fmt.Errorf("cannot land task in status %q (must be waiting, paused_quota, or completed)", task.Status)
	}
	if task.Isolation != state.TaskIsolationWorktree && task.WorktreePath == "" {
		return nil, errors.New("task does not have an isolated worktree to land")
	}

	// Ensure checkpoint reflects latest worktree state before computing diff.
	_ = h.captureTaskCheckpoint(ctx, &task)

	diffRes, err := h.GetTaskDiff(ctx, task.ID)
	if err != nil {
		return nil, err
	}

	res := &TaskLandResult{
		TaskID:       task.ID,
		Branch:       task.WorktreeBranch,
		AppliedFiles: []string{},
	}

	mainRepo, ok := gitRepoTopLevel(ctx, task.Workdir)
	if !ok {
		return nil, fmt.Errorf("main workspace %q is not a git repository", task.Workdir)
	}

	if strings.TrimSpace(diffRes.Patch) == "" {
		res.Landed = true
		res.Clean = true
	} else {
		if diffRes.Truncated {
			return nil, errors.New("task diff exceeds maximum size for automatic landing")
		}
		patchPayload := diffRes.Patch
		if !strings.HasSuffix(patchPayload, "\n") {
			patchPayload += "\n"
		}

		checkCmd := exec.CommandContext(ctx, "git", buildGitArgs(mainRepo, "apply", "--check", "-")...)
		checkCmd.Stdin = strings.NewReader(patchPayload)
		var checkErr bytes.Buffer
		checkCmd.Stderr = &checkErr
		if err := checkCmd.Run(); err != nil {
			msg := strings.TrimSpace(checkErr.String())
			if msg == "" {
				msg = err.Error()
			}
			res.Landed = false
			res.Error = msg
			res.Conflicts = parseGitApplyConflicts(msg)
			return res, fmt.Errorf("%w: %s", ErrLandConflict, msg)
		}

		applyCmd := exec.CommandContext(ctx, "git", buildGitArgs(mainRepo, "apply", "-")...)
		applyCmd.Stdin = strings.NewReader(patchPayload)
		var applyErr bytes.Buffer
		applyCmd.Stderr = &applyErr
		if err := applyCmd.Run(); err != nil {
			msg := strings.TrimSpace(applyErr.String())
			if msg == "" {
				msg = err.Error()
			}
			res.Landed = false
			res.Error = msg
			res.Conflicts = parseGitApplyConflicts(msg)
			return res, fmt.Errorf("git apply: %s", msg)
		}

		res.Landed = true
		for _, f := range diffRes.Files {
			if f.Path != "" {
				res.AppliedFiles = append(res.AppliedFiles, f.Path)
			}
		}
		if task.CheckpointRef != "" {
			if sha, err := runGit(ctx, mainRepo, nil, "rev-parse", "--verify", task.CheckpointRef); err == nil && sha != "" {
				if strings.HasPrefix(task.BaseRef, "refs/pebble/bases/") {
					_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.BaseRef)
				}
				task.BaseRef = sha
			}
		}
	}

	if removeWorktree {
		if task.WorktreePath != "" {
			if _, err := runGit(ctx, mainRepo, nil, "worktree", "remove", "--force", task.WorktreePath); err != nil {
				_ = os.RemoveAll(task.WorktreePath)
				_, _ = runGit(ctx, mainRepo, nil, "worktree", "prune")
			}
			res.RemovedWorktree = true
		}
		if task.WorktreeBranch != "" {
			_, _ = runGit(ctx, mainRepo, nil, "branch", "-D", task.WorktreeBranch)
		}
		if task.CheckpointRef != "" {
			_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.CheckpointRef)
		}
		_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", taskBaseRefName(task.ID))
		if strings.HasPrefix(task.BaseRef, "refs/pebble/bases/") {
			_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.BaseRef)
		}
		task.WorktreePath = ""
		task.WorktreeBranch = ""
		task.CheckpointRef = ""
		task.BaseRef = ""
	}

	_ = h.store.UpdateBotTask(task)
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":          task.Status,
		"landed":          true,
		"appliedFiles":    res.AppliedFiles,
		"removedWorktree": res.RemovedWorktree,
		"ts":              time.Now().UTC().Format(time.RFC3339Nano),
	})
	h.broadcast(Event{
		Type:    "task_updated",
		BotID:   task.BotID,
		Payload: task,
	})
	if res.Landed {
		h.triggerBestEffortProjectPush("", task.DeviceID, task.WorkspaceID, task.Workdir)
	}
	return res, nil
}

func parseGitApplyConflicts(stderr string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "error: ") {
			continue
		}
		rest := strings.TrimPrefix(line, "error: ")
		if idx := strings.Index(rest, ":"); idx > 0 {
			cand := strings.TrimSpace(rest[:idx])
			cand = strings.TrimPrefix(cand, "patch failed: ")
			if cand != "" && !strings.Contains(cand, " ") && !seen[cand] {
				seen[cand] = true
				out = append(out, cand)
			}
		}
	}
	return out
}
