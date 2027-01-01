package hub

import (
	"bot-hub/internal/state"
	"bot-hub/internal/worktree"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const emptyGitTreeSHA, taskDiffTimeout, defaultGitTimeout, taskCleanupTimeout = "4b825dc642cb6eb9a060e54bf8d69288fbee4904", 30 * time.Second, 30 * time.Second, 15 * time.Second

var maxTaskDiffBytes = 4 << 20
var taskWorktreeSetupTimeout = 120 * time.Second

type TaskDiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}
type TaskDiffResult struct {
	TaskID        string                    `json:"taskId"`
	Branch        string                    `json:"branch,omitempty"`
	WorktreePath  string                    `json:"worktreePath,omitempty"`
	CheckpointRef string                    `json:"checkpointRef,omitempty"`
	Files         []TaskDiffFile            `json:"files"`
	Patch         string                    `json:"patch"`
	Truncated     bool                      `json:"truncated,omitempty"`
	WorktreeSync  *state.WorktreeSyncStatus `json:"worktreeSync,omitempty"`
}
type TaskRollbackResult struct {
	TaskID          string `json:"taskId"`
	RolledBack      bool   `json:"rolledBack"`
	RemovedWorktree bool   `json:"removedWorktree,omitempty"`
	Branch          string `json:"branch,omitempty"`
	WorktreePath    string `json:"worktreePath,omitempty"`
}

var ErrLandConflict = errors.New("worktree changes conflict with main workspace")

type TaskLandResult struct {
	TaskID          string                    `json:"taskId"`
	Landed          bool                      `json:"landed"`
	Clean           bool                      `json:"clean,omitempty"`
	Branch          string                    `json:"branch,omitempty"`
	TargetBranch    string                    `json:"targetBranch,omitempty"`
	CommitSHA       string                    `json:"commitSha,omitempty"`
	AppliedFiles    []string                  `json:"appliedFiles,omitempty"`
	Conflicts       []string                  `json:"conflicts,omitempty"`
	RemovedWorktree bool                      `json:"removedWorktree,omitempty"`
	PreservedBranch bool                      `json:"preservedBranch,omitempty"`
	Error           string                    `json:"error,omitempty"`
	WorktreeSync    *state.WorktreeSyncStatus `json:"worktreeSync,omitempty"`
}
type TaskLandOptions struct {
	RemoveWorktree bool   `json:"removeWorktree,omitempty"`
	LandToMain     bool   `json:"landToMain,omitempty"`
	CommitMessage  string `json:"commitMessage,omitempty"`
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
	s := b.String()
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", "_")
	}
	for strings.HasSuffix(strings.ToLower(s), ".lock") {
		s = s[:len(s)-5]
	}
	s = strings.Trim(s, ".")
	s = strings.TrimLeft(s, "-")
	for strings.HasSuffix(strings.ToLower(s), ".lock") {
		s = strings.TrimRight(s[:len(s)-5], ".")
	}
	return cmp.Or(s, "task")
}
func taskBaseRefName(taskID string) string {
	return "refs/pebble/base/" + sanitizeTaskPathSegment(taskID)
}
func legacyTaskDirtyBaseRefName(taskID string) string {
	return "refs/pebble/bases/" + sanitizeTaskPathSegment(taskID)
}
func taskCheckpointRefName(taskID string) string {
	return "refs/pebble/checkpoints/" + sanitizeTaskPathSegment(taskID)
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
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real)
	}
	rest := ""
	for cur := abs; ; {
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs)
		}
		if rest == "" {
			rest = filepath.Base(cur)
		} else {
			rest = filepath.Join(filepath.Base(cur), rest)
		}
		cur = parent
		if realParent, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Clean(filepath.Join(realParent, rest))
		}
	}
}
func isPathWithinDir(parent, child string) bool {
	pClean, cClean := evalCleanPath(parent), evalCleanPath(child)
	if pClean == "" || cClean == "" {
		return false
	}
	rel, err := filepath.Rel(pClean, cClean)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func isWithinManagedTaskDir(stateDir, path string) bool {
	if strings.TrimSpace(stateDir) == "" || strings.TrimSpace(path) == "" {
		return false
	}
	cClean := evalCleanPath(path)
	if cClean == "" {
		return false
	}
	for _, sub := range []string{"worktrees", "task-dirs"} {
		root := evalCleanPath(filepath.Join(stateDir, sub))
		if root == "" || cClean == root {
			continue
		}
		if isPathWithinDir(root, cClean) {
			return true
		}
	}
	return false
}
func (h *Hub) safeRemoveManagedDir(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if !isWithinManagedTaskDir(h.stateDir(), path) {
		return fmt.Errorf("refusing to remove unmanaged path %q", path)
	}
	return os.RemoveAll(path)
}
func detachedGitContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}
func cleanGitEnv(extraEnv []string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extraEnv)+1)
	for _, kv := range base {
		k := kv
		if idx := strings.IndexByte(kv, '='); idx >= 0 {
			k = kv[:idx]
		}
		upper := strings.ToUpper(k)
		switch upper {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_TERMINAL_PROMPT", "GIT_CONFIG":
			continue
		}
		if strings.HasPrefix(upper, "GIT_CONFIG_") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	out = append(out, extraEnv...)
	return out
}
func buildGitArgs(dir string, args ...string) []string {
	fullArgs := make([]string, 0, len(args)+6)
	fullArgs = append(fullArgs, "-c", "core.quotepath=false", "-c", "core.hooksPath=/dev/null")
	zzIf(strings.TrimSpace(dir) != "", func() { fullArgs = append(fullArgs, "-C", dir) })
	fullArgs = append(fullArgs, args...)
	return fullArgs
}
func newGitCmd(ctx context.Context, dir string, extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", buildGitArgs(dir, args...)...)
	cmd.Env = cleanGitEnv(extraEnv)
	return cmd
}
func pebbleGitExcludePathspecs() []string {
	return []string{":(exclude).pebble", ":(exclude,glob)**/.pebble", ":(exclude,glob)**/.pebble/**", ":(exclude)opencode.json", ":(exclude,glob)**/opencode.json", ":(exclude).agents/mcp_config.json", ":(exclude,glob)**/.agents/mcp_config.json", ":(exclude).pi/mcp.json", ":(exclude,glob)**/.pi/mcp.json", ":(exclude)_shared", ":(exclude,glob)**/_shared", ":(exclude,glob)**/_shared/**", ":(exclude).agents/skills/pebble-setup", ":(exclude,glob)**/.agents/skills/pebble-setup", ":(exclude,glob)**/.agents/skills/pebble-setup/**", ":(exclude).claude/skills/pebble-setup", ":(exclude,glob)**/.claude/skills/pebble-setup", ":(exclude,glob)**/.claude/skills/pebble-setup/**", ":(exclude).claude/skills/pebble-ripple", ":(exclude,glob)**/.claude/skills/pebble-ripple", ":(exclude,glob)**/.claude/skills/pebble-ripple/**", ":(exclude).agents/rules/pebble.md", ":(exclude,glob)**/.agents/rules/pebble.md"}
}
func isPebbleExcludedPath(rel string) bool {
	p := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "./")
	if p = strings.TrimSuffix(p, "/"); p == "" {
		return false
	}
	lower := strings.ToLower(p)
	parts := strings.Split(lower, "/")
	for _, seg := range parts {
		if seg == ".pebble" || seg == "_shared" {
			return true
		}
	}
	if parts[len(parts)-1] == "opencode.json" {
		return true
	}
	for _, suffix := range []string{".agents/mcp_config.json", ".pi/mcp.json", ".agents/rules/pebble.md"} {
		if lower == suffix || strings.HasSuffix(lower, "/"+suffix) {
			return true
		}
	}
	for _, dirMarker := range []string{".agents/skills/pebble-setup", ".claude/skills/pebble-setup", ".claude/skills/pebble-ripple"} {
		if lower == dirMarker || strings.HasPrefix(lower, dirMarker+"/") || strings.HasSuffix(lower, "/"+dirMarker) || strings.Contains(lower, "/"+dirMarker+"/") {
			return true
		}
	}
	return false
}
func deterministicGitDiffArgs(extra ...string) []string {
	base := []string{"diff", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "--submodule=short", "--no-renames"}
	return append(base, extra...)
}
func runGit(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultGitTimeout)
		defer cancel()
	}
	cmd := newGitCmd(ctx, dir, extraEnv, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		zzIf(msg == "", func() { msg = strings.TrimSpace(stdout.String()) })
		zzIf(msg == "", func() { msg = err.Error() })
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
	if rem := w.limit - w.buf.Len(); rem > 0 {
		if len(p) <= rem {
			_, _ = w.buf.Write(p)
			return len(p), nil
		}
		_, _ = w.buf.Write(p[:rem])
	}
	if !w.truncated {
		w.truncated = true
		zzIf(w.onExceed != nil, func() { w.onExceed() })
	}
	return len(p), nil
}
func trimIncompleteUTF8(b []byte) []byte {
	n := len(b)
	if n == 0 {
		return b
	}
	i := n - 1
	for i >= 0 && n-i <= 3 && (b[i]&0xC0) == 0x80 {
		i--
	}
	if i < 0 || utf8.FullRune(b[i:]) {
		return b
	}
	return b[:i]
}
func runGitRaw(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultGitTimeout)
		defer cancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, out := newGitCmd(runCtx, dir, extraEnv, args...), &boundedGitWriter{limit: maxBytes, onExceed: cancel}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &stderr
	err := cmd.Run()
	out.mu.Lock()
	data, truncated := append([]byte(nil), out.buf.Bytes()...), out.truncated
	out.mu.Unlock()
	if truncated {
		return trimIncompleteUTF8(data), true, nil
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		zzIf(msg == "", func() { msg = strings.TrimSpace(string(data)) })
		zzIf(msg == "", func() { msg = err.Error() })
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
func gitMainRepoRoot(ctx context.Context, dir string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	if commonDir, err := runGit(ctx, dir, nil, "rev-parse", "--git-common-dir"); err == nil && strings.TrimSpace(commonDir) != "" {
		zzIf(!filepath.IsAbs(commonDir), func() { commonDir = filepath.Join(dir, commonDir) })
		if commonDir = evalCleanPath(commonDir); filepath.Base(commonDir) == ".git" {
			return filepath.Dir(commonDir), true
		}
		return commonDir, true
	}
	return gitRepoTopLevel(ctx, dir)
}
func snapshotWorkingTreeTree(ctx context.Context, repoRoot, readTreeRef string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "pebble-tree-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	idxPath := filepath.Join(tmpDir, "index")
	gitEnv := []string{"GIT_INDEX_FILE=" + idxPath}
	if strings.TrimSpace(readTreeRef) != "" {
		if _, err := runGit(ctx, repoRoot, gitEnv, "read-tree", strings.TrimSpace(readTreeRef)); err != nil {
			return "", err
		}
	} else if headSHA, headErr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); headErr == nil && headSHA != "" {
		if _, err := runGit(ctx, repoRoot, gitEnv, "read-tree", headSHA); err != nil {
			return "", err
		}
	}
	addArgs := append([]string{"add", "-A", "--", "."}, pebbleGitExcludePathspecs()...)
	if _, err := runGit(ctx, repoRoot, gitEnv, addArgs...); err != nil {
		return "", err
	}
	return runGit(ctx, repoRoot, gitEnv, "write-tree")
}
func snapshotWorkingTreeRef(ctx context.Context, repoRoot, refName, parentSHA, commitMsg string) (string, error) {
	treeSHA, err := snapshotWorkingTreeTree(ctx, repoRoot, "")
	if err != nil {
		return "", err
	}
	gitEnv, commitArgs := []string{"GIT_AUTHOR_NAME=Pebble", "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_NAME=Pebble", "GIT_COMMITTER_EMAIL=pebble@local"}, []string{"commit-tree", treeSHA, "-m", commitMsg}
	zzIf(strings.TrimSpace(parentSHA) != "", func() { commitArgs = append(commitArgs, "-p", strings.TrimSpace(parentSHA)) })
	commitSHA, err := runGit(ctx, repoRoot, gitEnv, commitArgs...)
	if err != nil {
		return "", err
	}
	if _, err := runGit(ctx, repoRoot, nil, "update-ref", refName, commitSHA); err != nil {
		return "", err
	}
	return commitSHA, nil
}
func chooseTaskWorktreeBranch(ctx context.Context, repoRoot string, task state.BotTask, explicitBranch string) (string, error) {
	return worktree.ChooseTaskBranch(ctx, repoRoot, worktree.BranchNameOptions{TaskID: task.ID, ExplicitBranch: explicitBranch, Title: task.Title, RippleID: task.RippleID, Alias: task.Alias})
}
func runWorktreeSetupCmd(ctx context.Context, wtPath, setupCmd string) error {
	if strings.TrimSpace(setupCmd) == "" {
		return nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	setupCtx, cancel := context.WithTimeout(ctx, taskWorktreeSetupTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(setupCtx, "cmd", "/C", setupCmd)
		procutil.HideWindowNoConsole(cmd)
	} else {
		cmd = exec.CommandContext(setupCtx, "sh", "-c", setupCmd)
	}
	cmd.Dir = wtPath
	cmd.Env = cleanGitEnv(nil)
	var combined bytes.Buffer
	cmd.Stdout, cmd.Stderr = &combined, &combined
	if err := cmd.Run(); err != nil {
		out := strings.TrimSpace(combined.String())
		zzIf(len(out) > 2048, func() { out = out[:2048] + "... (truncated)" })
		if out != "" {
			return fmt.Errorf("%w: %s", err, out)
		}
		return err
	}
	return nil
}
func (h *Hub) prepareTaskIsolation(ctx context.Context, task *state.BotTask, autoWorktree, includeDirty bool, setupCmd, projectID, fromRef, explicitBranch string) error {
	if task == nil {
		return nil
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		return h.prepareRemoteTaskIsolation(ctx, task, autoWorktree, includeDirty, setupCmd, projectID, fromRef, explicitBranch)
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
		mainRepo, ok := gitMainRepoRoot(ctx, repoRoot)
		zzIf(!ok, func() { mainRepo = repoRoot })
		h.checkAndAlertGitCrashLocks(ctx, mainRepo, firstNonEmptyTrimmed(task.ProjectID, projectID), "worktree_prepare")
		unlockRepo := h.lockRepos(mainRepo)
		defer unlockRepo()
		headSHA, err := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
		if err != nil || headSHA == "" {
			return fmt.Errorf("git repository %q has no HEAD commit for worktree isolation: %w", repoRoot, err)
		}
		wtRoot := filepath.Join(h.stateDir(), "worktrees")
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			unlockRepo()
			return err
		}
		wtPath := filepath.Join(wtRoot, seg)
		branch, berr := chooseTaskWorktreeBranch(ctx, mainRepo, *task, explicitBranch)
		if berr != nil {
			unlockRepo()
			return berr
		}
		baseRefName, startSHA := taskBaseRefName(task.ID), headSHA
		if trimmedFrom := strings.TrimSpace(fromRef); trimmedFrom != "" {
			resolvedSHA, err := resolveTaskFromRef(ctx, repoRoot, trimmedFrom, h.ProjectRefNamespace(projectID))
			if err != nil {
				return err
			}
			startSHA = resolvedSHA
		} else if includeDirty {
			if statusOut, serr := runGit(ctx, repoRoot, nil, "status", "--porcelain", "-unormal"); serr == nil && strings.TrimSpace(statusOut) != "" {
				if dirtyTree, terr := snapshotWorkingTreeTree(ctx, repoRoot, headSHA); terr == nil && dirtyTree != "" {
					if headTree, _ := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", headSHA+"^{tree}"); dirtyTree != headTree {
						gitEnv := []string{"GIT_AUTHOR_NAME=Pebble", "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_NAME=Pebble", "GIT_COMMITTER_EMAIL=pebble@local"}
						if commitSHA, cerr := runGit(ctx, repoRoot, gitEnv, "commit-tree", dirtyTree, "-p", headSHA, "-m", "pebble dirty base "+seg); cerr == nil && commitSHA != "" {
							startSHA = commitSHA
						}
					}
				}
			}
		}
		if _, err := runGit(ctx, mainRepo, nil, "update-ref", baseRefName, startSHA); err != nil {
			unlockRepo()
			return err
		}
		if _, err := runGit(ctx, mainRepo, nil, "worktree", "add", "-b", branch, wtPath, startSHA); err != nil {
			cleanCtx, cleanCancel := detachedGitContext(ctx, taskCleanupTimeout)
			_, _ = runGit(cleanCtx, mainRepo, nil, "update-ref", "-d", baseRefName)
			cleanCancel()
			unlockRepo()
			return err
		}
		task.WorktreePath, task.WorktreeBranch, task.BaseRef = wtPath, branch, baseRefName
		unlockRepo()
		if strings.TrimSpace(setupCmd) != "" {
			if err := runWorktreeSetupCmd(ctx, wtPath, setupCmd); err != nil {
				h.cleanupTaskIsolation(ctx, *task)
				task.WorktreePath, task.WorktreeBranch, task.BaseRef = "", "", ""
				return fmt.Errorf("worktree setup command failed: %w", err)
			}
		}
		h.triggerBestEffortProjectPush(firstNonEmptyTrimmed(task.ProjectID, projectID), task.DeviceID, task.WorkspaceID, task.Workdir)
	case state.TaskIsolationCurrent:
		baseDir := strings.TrimSpace(task.Workdir)
		if repoRoot, ok := gitRepoTopLevel(ctx, baseDir); ok {
			mainRepo, ok := gitMainRepoRoot(ctx, repoRoot)
			zzIf(!ok, func() { mainRepo = repoRoot })
			unlockRepo := h.lockRepos(mainRepo)
			headSHA, _ := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
			if _, err := snapshotWorkingTreeRef(ctx, repoRoot, taskBaseRefName(task.ID), headSHA, "pebble baseline "+task.ID); err == nil {
				task.BaseRef = taskBaseRefName(task.ID)
			}
			unlockRepo()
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
func (h *Hub) cleanupTaskIsolation(ctx context.Context, task state.BotTask) {
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		_ = h.cleanupRemoteTaskIsolation(ctx, task, false)
		return
	}
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()
	switch task.Isolation {
	case state.TaskIsolationTempDir:
		zzIf(task.WorktreePath != "", func() { _ = h.safeRemoveManagedDir(task.WorktreePath) })
	case state.TaskIsolationWorktree:
		var mainRepo string
		zzIf(task.Workdir != "", func() { mainRepo, _ = gitMainRepoRoot(cleanCtx, task.Workdir) })
		zzIf(mainRepo == "" && task.WorktreePath != "", func() { mainRepo, _ = gitMainRepoRoot(cleanCtx, task.WorktreePath) })
		if mainRepo != "" {
			unlockRepo := h.lockRepos(mainRepo)
			defer unlockRepo()
		}
		if task.WorktreePath != "" {
			if mainRepo != "" {
				if _, err := runGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", task.WorktreePath); err != nil {
					_ = h.safeRemoveManagedDir(task.WorktreePath)
					_, _ = runGit(cleanCtx, mainRepo, nil, "worktree", "prune")
				}
			} else {
				_ = h.safeRemoveManagedDir(task.WorktreePath)
			}
		}
		if mainRepo != "" {
			zzIf(task.WorktreeBranch != "", func() { deleteGitBranchForce(cleanCtx, mainRepo, task.WorktreeBranch) })
			deleteTaskRefs(cleanCtx, mainRepo, task)
		}
	case state.TaskIsolationCurrent:
		if task.Workdir != "" {
			if mainRepo, ok := gitMainRepoRoot(cleanCtx, task.Workdir); ok {
				unlockRepo := h.lockRepos(mainRepo)
				deleteTaskRefs(cleanCtx, mainRepo, task)
				unlockRepo()
			}
		}
	}
}
func deleteGitBranchForce(ctx context.Context, mainRepo, branch string) {
	mainRepo, branch = strings.TrimSpace(mainRepo), strings.TrimSpace(branch)
	if mainRepo == "" || branch == "" {
		return
	}
	if _, err := runGit(ctx, mainRepo, nil, "branch", "-D", branch); err != nil {
		_, _ = runGit(ctx, mainRepo, nil, "worktree", "prune")
		_, _ = runGit(ctx, mainRepo, nil, "branch", "-D", branch)
	}
}
func deleteTaskRefs(ctx context.Context, mainRepo string, task state.BotTask) {
	if mainRepo == "" {
		return
	}
	zzIf(strings.HasPrefix(task.CheckpointRef, "refs/pebble/"), func() { _, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.CheckpointRef) })
	_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", taskCheckpointRefName(task.ID))
	_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", taskBaseRefName(task.ID))
	_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", legacyTaskDirtyBaseRefName(task.ID))
	zzIf(strings.HasPrefix(task.BaseRef, "refs/pebble/"), func() { _, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.BaseRef) })
}
func (h *Hub) effectiveTaskExecDir(task state.BotTask, botWorkspace string) string {
	if strings.TrimSpace(task.WorktreePath) != "" {
		if task.Isolation == state.TaskIsolationWorktree && strings.TrimSpace(task.Workdir) != "" {
			if repoRoot, ok := gitRepoTopLevel(context.Background(), task.Workdir); ok {
				if cleanWorkdir := evalCleanPath(task.Workdir); isPathWithinDir(repoRoot, cleanWorkdir) {
					if rel, err := filepath.Rel(repoRoot, cleanWorkdir); err == nil && rel != "." && rel != "" {
						if sub := filepath.Join(task.WorktreePath, rel); isPathWithinDir(task.WorktreePath, sub) {
							if info, err := os.Stat(sub); err == nil && info.IsDir() {
								return sub
							}
							if err := os.MkdirAll(sub, 0o755); err == nil {
								return sub
							}
						}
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
	if task == nil {
		return nil
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		return h.captureRemoteTaskCheckpoint(ctx, task)
	}
	if task.Isolation != state.TaskIsolationWorktree && task.Isolation != state.TaskIsolationCurrent {
		return nil
	}
	repoRoot, mainRepo, err := resolveCheckpointTargetRepo(ctx, *task)
	if err != nil {
		return err
	}
	if repoRoot == "" {
		return nil
	}
	unlockRepo := h.lockRepos(mainRepo)
	err = h.captureTaskCheckpointLockedRepo(ctx, task, repoRoot)
	unlockRepo()
	if err == nil {
		h.triggerBestEffortProjectPush(task.ProjectID, task.DeviceID, task.WorkspaceID, task.Workdir)
	}
	return err
}
func resolveCheckpointTargetRepo(ctx context.Context, task state.BotTask) (repoRoot, mainRepo string, err error) {
	switch task.Isolation {
	case state.TaskIsolationWorktree:
		wtPath := strings.TrimSpace(task.WorktreePath)
		if wtPath == "" {
			return "", "", errors.New("isolated worktree path is empty")
		}
		root, ok := gitRepoTopLevel(ctx, wtPath)
		if !ok {
			return "", "", fmt.Errorf("isolated worktree %q is not an accessible git repository", wtPath)
		}
		main, ok := gitMainRepoRoot(ctx, root)
		zzIf(!ok, func() { main = root })
		return root, main, nil
	case state.TaskIsolationCurrent:
		dir := strings.TrimSpace(task.Workdir)
		if dir == "" {
			return "", "", nil
		}
		root, ok := gitRepoTopLevel(ctx, dir)
		if !ok {
			return "", "", nil
		}
		main, ok := gitMainRepoRoot(ctx, root)
		zzIf(!ok, func() { main = root })
		return root, main, nil
	default:
		return "", "", nil
	}
}
func (h *Hub) captureTaskCheckpointLockedRepo(ctx context.Context, task *state.BotTask, repoRoot string) error {
	parentSHA, baseErr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", taskBaseRefName(task.ID))
	if baseErr != nil || parentSHA == "" {
		zzIf(task.BaseRef != "", func() { parentSHA, _ = runGit(ctx, repoRoot, nil, "rev-parse", "--verify", task.BaseRef) })
	}
	zzIf(parentSHA == "", func() { parentSHA, _ = runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD") })
	refName := taskCheckpointRefName(task.ID)
	if _, err := snapshotWorkingTreeRef(ctx, repoRoot, refName, parentSHA, "pebble checkpoint "+task.ID); err != nil {
		return err
	}
	if h.store != nil {
		if err := h.store.UpdateBotTaskCheckpoint(task.ID, refName); err != nil && !errors.Is(err, state.ErrTaskNotFound) {
			return err
		}
	}
	task.CheckpointRef = refName
	return nil
}
func (h *Hub) resolveTaskGitRepo(ctx context.Context, task state.BotTask) (string, error) {
	switch task.Isolation {
	case state.TaskIsolationTempDir:
		return "", errors.New("temp_dir tasks do not have a git workspace")
	case state.TaskIsolationWorktree:
		if strings.TrimSpace(task.WorktreePath) == "" {
			return "", errors.New("isolated task worktree has been removed")
		}
		if root, ok := gitRepoTopLevel(ctx, task.WorktreePath); ok {
			return root, nil
		}
		return "", errors.New("isolated task worktree is not an accessible git repository")
	default:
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
}
func parseRawNumstatZ(data []byte) ([]TaskDiffFile, []string) {
	if len(data) == 0 {
		return []TaskDiffFile{}, nil
	}
	tokens, statusByPath := bytes.Split(data, []byte{0}), make(map[string]string)
	var rawOrder, gitlinks []string
	gitlinkSeen := make(map[string]bool)
	type numEntry struct {
		adds, dels int
		binary     bool
	}
	numByPath := make(map[string]numEntry)
	var numOrder []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) == 0 {
			continue
		}
		if tok[0] == ':' {
			fields := strings.Fields(string(tok[1:]))
			if i+1 >= len(tokens) {
				break
			}
			i++
			p := string(tokens[i])
			if p == "" {
				continue
			}
			if len(fields) >= 5 {
				oldMode, newMode, st := fields[0], fields[1], fields[4]
				zzIf(len(st) > 1, func() { st = st[:1] })
				if _, exists := statusByPath[p]; !exists {
					rawOrder = append(rawOrder, p)
				}
				if statusByPath[p] = st; (oldMode == "160000" || newMode == "160000") && !gitlinkSeen[p] {
					gitlinkSeen[p], gitlinks = true, append(gitlinks, p)
				}
			}
			continue
		}
		parts := strings.SplitN(string(tok), "\t", 3)
		if len(parts) != 3 {
			continue
		}
		p := parts[2]
		if p == "" {
			continue
		}
		isBin := parts[0] == "-" && parts[1] == "-"
		adds, _ := strconv.Atoi(parts[0])
		dels, _ := strconv.Atoi(parts[1])
		if _, exists := numByPath[p]; !exists {
			numOrder = append(numOrder, p)
		}
		numByPath[p] = numEntry{adds: adds, dels: dels, binary: isBin}
	}
	order := rawOrder
	if len(order) == 0 {
		order = numOrder
	} else {
		seen := make(map[string]bool, len(order))
		for _, p := range order {
			seen[p] = true
		}
		for _, p := range numOrder {
			zzIf(!seen[p], func() { order = append(order, p) })
		}
	}
	files := make([]TaskDiffFile, 0, len(order))
	for _, p := range order {
		ne := numByPath[p]
		files = append(files, TaskDiffFile{Path: p, Status: statusByPath[p], Additions: ne.adds, Deletions: ne.dels, Binary: ne.binary})
	}
	return files, gitlinks
}
func prepareIntentToAddIndex(ctx context.Context, repoDir string) (tmpDir, idxPath string, err error) {
	if tmpDir, err = os.MkdirTemp("", "pebble-diff-*"); err != nil {
		return "", "", err
	}
	idxPath = filepath.Join(tmpDir, "index")
	copied := false
	if relIdx, gerr := runGit(ctx, repoDir, nil, "rev-parse", "--git-path", "index"); gerr == nil && strings.TrimSpace(relIdx) != "" {
		srcIdx := strings.TrimSpace(relIdx)
		zzIf(!filepath.IsAbs(srcIdx), func() { srcIdx = filepath.Join(repoDir, srcIdx) })
		if raw, rerr := os.ReadFile(srcIdx); rerr == nil {
			if werr := os.WriteFile(idxPath, raw, 0o600); werr == nil {
				copied = true
			}
		}
	}
	gitEnv := []string{"GIT_INDEX_FILE=" + idxPath}
	if !copied {
		if headSHA, herr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
			_, _ = runGit(ctx, repoDir, gitEnv, "read-tree", headSHA)
		}
	}
	addArgs := append([]string{"add", "-N", "-A", "--", "."}, pebbleGitExcludePathspecs()...)
	if _, err := runGit(ctx, repoDir, gitEnv, addArgs...); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", err
	}
	return tmpDir, idxPath, nil
}
func (h *Hub) GetTaskDiff(ctx context.Context, taskID string) (*TaskDiffResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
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
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		hasWorktree := task.Isolation == state.TaskIsolationWorktree || strings.TrimSpace(task.WorktreeBranch) != ""
		if hasWorktree && (task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline) && !h.isPeerHostOnline(task.DeviceID) {
			if syncedDiff, serr := h.getSyncedTaskDiff(ctx, task); serr == nil {
				return syncedDiff, nil
			}
		}
		diffRes, derr := h.getRemoteTaskDiff(ctx, task)
		if derr == nil {
			return diffRes, nil
		}
		if (isOfflineNodeError(derr) || task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline) && hasWorktree {
			if syncedDiff, serr := h.getSyncedTaskDiff(ctx, task); serr == nil {
				return syncedDiff, nil
			}
		}
		return nil, derr
	}
	res := &TaskDiffResult{TaskID: task.ID, Branch: task.WorktreeBranch, WorktreePath: task.WorktreePath, CheckpointRef: task.CheckpointRef, Files: []TaskDiffFile{}}
	if (task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline) &&
		(task.Isolation == state.TaskIsolationWorktree || strings.TrimSpace(task.WorktreeBranch) != "") {
		if info, statErr := os.Stat(task.WorktreePath); strings.TrimSpace(task.WorktreePath) == "" || statErr != nil || !info.IsDir() {
			if syncedDiff, serr := h.getSyncedTaskDiff(ctx, task); serr == nil {
				return syncedDiff, nil
			}
		}
	}
	repoDir, err := h.resolveTaskGitRepo(ctx, task)
	if err != nil {
		if task.Isolation == state.TaskIsolationWorktree || strings.TrimSpace(task.WorktreeBranch) != "" {
			if syncedDiff, serr := h.getSyncedTaskDiff(ctx, task); serr == nil {
				return syncedDiff, nil
			}
		}
		return res, err
	}
	baseRefName := taskBaseRefName(task.ID)
	recordedBaseSHA, _ := runGit(ctx, repoDir, nil, "rev-parse", "--verify", baseRefName)
	var baseRef, targetRef string
	if task.BaseRef != "" {
		if verified, verr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", task.BaseRef); verr == nil && verified != "" {
			baseRef = verified
		}
	}
	if task.CheckpointRef != "" {
		if _, verr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", task.CheckpointRef); verr == nil {
			if targetRef = task.CheckpointRef; baseRef == "" {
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
	var metaRaw, patchRaw []byte
	var truncated bool
	if excludes := append([]string{"--", "."}, pebbleGitExcludePathspecs()...); targetRef != "" {
		metaArgs := append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, targetRef), excludes...)
		if metaRaw, _, err = runGitRaw(ctx, repoDir, nil, 0, metaArgs...); err != nil {
			return nil, err
		}
		patchArgs := append(deterministicGitDiffArgs("--binary", "--no-color", baseRef, targetRef), excludes...)
		if patchRaw, truncated, err = runGitRaw(ctx, repoDir, nil, maxTaskDiffBytes, patchArgs...); err != nil {
			return nil, err
		}
	} else {
		if baseRef = cmp.Or(baseRef, recordedBaseSHA); baseRef == "" {
			headSHA, herr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", "HEAD")
			if herr != nil || headSHA == "" {
				return res, nil
			}
			baseRef = headSHA
		}
		tmpDir, idxPath, ierr := prepareIntentToAddIndex(ctx, repoDir)
		if ierr != nil {
			return nil, ierr
		}
		defer os.RemoveAll(tmpDir)
		gitEnv, metaArgs := []string{"GIT_INDEX_FILE=" + idxPath}, append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef), excludes...)
		if metaRaw, _, err = runGitRaw(ctx, repoDir, gitEnv, 0, metaArgs...); err != nil {
			return nil, err
		}
		patchArgs := append(deterministicGitDiffArgs("--binary", "--no-color", baseRef), excludes...)
		if patchRaw, truncated, err = runGitRaw(ctx, repoDir, gitEnv, maxTaskDiffBytes, patchArgs...); err != nil {
			return nil, err
		}
	}
	files, _ := parseRawNumstatZ(metaRaw)
	res.Files, res.Patch, res.Truncated = files, string(patchRaw), truncated
	return res, nil
}
func streamGitDiffApply(ctx context.Context, diffRepo, fromRef, toRef, targetDir string, reverse, checkOnly bool) (string, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	pipeCtx, pipeCancel := context.WithCancel(ctx)
	defer pipeCancel()
	diffArgs, applyArgs := append(deterministicGitDiffArgs("--binary", "--no-color", fromRef, toRef, "--", "."), pebbleGitExcludePathspecs()...), []string{"apply", "--whitespace=nowarn"}
	zzIf(reverse, func() { applyArgs = append(applyArgs, "-R") })
	zzIf(checkOnly, func() { applyArgs = append(applyArgs, "--check") })
	applyArgs = append(applyArgs, "-")
	pr, pw := io.Pipe()
	diffCmd := newGitCmd(pipeCtx, diffRepo, nil, diffArgs...)
	diffCmd.Stdout = pw
	var diffStderr bytes.Buffer
	diffCmd.Stderr = &diffStderr
	applyCmd := newGitCmd(pipeCtx, targetDir, nil, applyArgs...)
	applyCmd.Stdin = pr
	var applyStderr bytes.Buffer
	applyCmd.Stderr = &applyStderr
	if err := diffCmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return "", fmt.Errorf("start git diff: %w", err)
	}
	if err := applyCmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		pipeCancel()
		_ = diffCmd.Wait()
		return "", fmt.Errorf("start git apply: %w", err)
	}
	diffDone := make(chan error, 1)
	go func() {
		err := diffCmd.Wait()
		if err != nil {
			_ = pw.CloseWithError(err)
		} else {
			_ = pw.Close()
		}
		diffDone <- err
	}()
	applyErr := applyCmd.Wait()
	_ = pr.Close()
	zzIf(applyErr != nil, func() { pipeCancel() })
	diffErr := <-diffDone
	if applyErr != nil {
		msg := strings.TrimSpace(applyStderr.String())
		zzIf(msg == "", func() { msg = applyErr.Error() })
		return msg, fmt.Errorf("git %s: %s", strings.Join(applyArgs, " "), msg)
	}
	if diffErr != nil {
		msg := strings.TrimSpace(diffStderr.String())
		zzIf(msg == "", func() { msg = diffErr.Error() })
		return msg, fmt.Errorf("git diff: %s", msg)
	}
	return "", nil
}
func (h *Hub) RollbackTask(ctx context.Context, taskID string, removeWorktree bool) (*TaskRollbackResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	releaseOp, err := h.AcquireTaskOp(taskID, "rollback", true)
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
	if !state.IsTaskTerminalStatus(task.Status) {
		return nil, errors.New("cannot rollback active task; cancel it first")
	}
	rbCtx, rbCancel := detachedGitContext(ctx, 60*time.Second)
	defer rbCancel()
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		res, stateUpd, rerr := h.rollbackRemoteTask(rbCtx, task, removeWorktree)
		if rerr != nil {
			return nil, rerr
		}
		if err := h.store.UpdateBotTaskWorktree(task.ID, stateUpd.WorktreePath, stateUpd.Branch, stateUpd.BaseRef, stateUpd.CheckpointRef); err != nil {
			return nil, err
		}
		releaseOp()
		if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
			task = latest
		}
		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": task.Status, "rolledBack": true, "removedWorktree": res.RemovedWorktree, "ts": time.Now().UTC().Format(time.RFC3339Nano)})
		h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
		return res, nil
	}
	res, baseRefName := &TaskRollbackResult{TaskID: task.ID, RolledBack: true, Branch: task.WorktreeBranch, WorktreePath: task.WorktreePath}, taskBaseRefName(task.ID)
	switch {
	case task.Isolation == state.TaskIsolationWorktree || task.WorktreeBranch != "":
		var mainRepo string
		zzIf(task.Workdir != "", func() { mainRepo, _ = gitMainRepoRoot(rbCtx, task.Workdir) })
		zzIf(mainRepo == "" && task.WorktreePath != "", func() { mainRepo, _ = gitMainRepoRoot(rbCtx, task.WorktreePath) })
		if unlockRepo := h.lockRepos(mainRepo); removeWorktree {
			if task.WorktreePath != "" {
				if mainRepo != "" {
					if _, err := runGit(rbCtx, mainRepo, nil, "worktree", "remove", "--force", task.WorktreePath); err != nil {
						if rerr := h.safeRemoveManagedDir(task.WorktreePath); rerr != nil {
							unlockRepo()
							return nil, rerr
						}
						_, _ = runGit(rbCtx, mainRepo, nil, "worktree", "prune")
					}
				} else {
					if rerr := h.safeRemoveManagedDir(task.WorktreePath); rerr != nil {
						unlockRepo()
						return nil, rerr
					}
				}
				res.RemovedWorktree = true
			}
			if mainRepo != "" {
				zzIf(task.WorktreeBranch != "", func() { deleteGitBranchForce(rbCtx, mainRepo, task.WorktreeBranch) })
				deleteTaskRefs(rbCtx, mainRepo, task)
			}
			unlockRepo()
			task.WorktreePath, task.WorktreeBranch, task.CheckpointRef, task.BaseRef = "", "", "", ""
		} else {
			if strings.TrimSpace(task.WorktreePath) == "" {
				unlockRepo()
				return nil, errors.New("cannot rollback worktree in place: isolated worktree has been removed")
			}
			if info, statErr := os.Stat(task.WorktreePath); statErr != nil || !info.IsDir() {
				unlockRepo()
				return nil, fmt.Errorf("cannot rollback worktree in place: directory %q is missing", task.WorktreePath)
			}
			resetTarget := "HEAD"
			if task.BaseRef != "" {
				if baseSHA, berr := runGit(rbCtx, task.WorktreePath, nil, "rev-parse", "--verify", task.BaseRef); berr == nil && baseSHA != "" {
					resetTarget = baseSHA
				}
			}
			if resetTarget == "HEAD" {
				if baseSHA, berr := runGit(rbCtx, task.WorktreePath, nil, "rev-parse", "--verify", baseRefName); berr == nil && baseSHA != "" {
					resetTarget = baseSHA
				} else if task.CheckpointRef != "" {
					if parent, perr := runGit(rbCtx, task.WorktreePath, nil, "rev-parse", "--verify", task.CheckpointRef+"^"); perr == nil && parent != "" {
						resetTarget = parent
					}
				}
			}
			if _, err := runGit(rbCtx, task.WorktreePath, nil, "reset", "--hard", resetTarget); err != nil {
				unlockRepo()
				return nil, err
			}
			if _, err := runGit(rbCtx, task.WorktreePath, nil, "clean", "-ffd"); err != nil {
				unlockRepo()
				return nil, err
			}
			zzIf(mainRepo != "" && task.CheckpointRef != "", func() { _, _ = runGit(rbCtx, mainRepo, nil, "update-ref", "-d", task.CheckpointRef) })
			unlockRepo()
			task.CheckpointRef = ""
		}
	case task.Isolation == state.TaskIsolationTempDir:
		if !removeWorktree {
			return nil, errors.New("temp_dir tasks do not support in-place rollback; pass removeWorktree=true to remove the temporary directory")
		}
		if task.WorktreePath != "" {
			if err := h.safeRemoveManagedDir(task.WorktreePath); err != nil {
				return nil, err
			}
			res.RemovedWorktree, task.WorktreePath = true, ""
		}
	default:
		if task.CheckpointRef != "" && task.Workdir != "" {
			repoRoot, ok := gitRepoTopLevel(rbCtx, task.Workdir)
			if !ok {
				return nil, errors.New("task workspace is not an accessible git repository")
			}
			mainRepo, ok := gitMainRepoRoot(rbCtx, repoRoot)
			zzIf(!ok, func() { mainRepo = repoRoot })
			unlockRepo := h.lockRepos(mainRepo)
			if _, verr := runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", task.CheckpointRef); verr != nil {
				unlockRepo()
				return nil, fmt.Errorf("verify checkpoint ref %q: %w", task.CheckpointRef, verr)
			}
			var baseRef string
			zzIf(task.BaseRef != "", func() { baseRef, _ = runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", task.BaseRef) })
			zzIf(baseRef == "", func() { baseRef, _ = runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", baseRefName) })
			if baseRef == "" {
				if parent, perr := runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", task.CheckpointRef+"^"); perr == nil && parent != "" {
					baseRef = parent
				} else {
					baseRef = emptyGitTreeSHA
				}
			}
			metaArgs := append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, task.CheckpointRef, "--", "."), pebbleGitExcludePathspecs()...)
			metaRaw, _, merr := runGitRaw(rbCtx, repoRoot, nil, 0, metaArgs...)
			if merr != nil {
				unlockRepo()
				return nil, fmt.Errorf("compute rollback diff: %w", merr)
			}
			files, gitlinks := parseRawNumstatZ(metaRaw)
			if len(gitlinks) > 0 {
				unlockRepo()
				return nil, fmt.Errorf("cannot automatically rollback submodule/gitlink change (%s)", strings.Join(gitlinks, ", "))
			}
			if len(files) > 0 {
				if _, cerr := streamGitDiffApply(rbCtx, repoRoot, baseRef, task.CheckpointRef, repoRoot, true, true); cerr != nil {
					unlockRepo()
					return nil, cerr
				}
				if _, aerr := streamGitDiffApply(rbCtx, repoRoot, baseRef, task.CheckpointRef, repoRoot, true, false); aerr != nil {
					unlockRepo()
					return nil, aerr
				}
			}
			deleteTaskRefs(rbCtx, mainRepo, task)
			unlockRepo()
			task.CheckpointRef, task.BaseRef = "", ""
		}
	}
	if err := h.store.UpdateBotTaskWorktree(task.ID, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef); err != nil {
		return nil, err
	}
	releaseOp()
	if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
		task = latest
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": task.Status, "rolledBack": true, "removedWorktree": res.RemovedWorktree, "ts": time.Now().UTC().Format(time.RFC3339Nano)})
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	return res, nil
}
func rippleTargetWorktreeSuffix(repoRoot, targetBranch string) string {
	sum := sha256.Sum256([]byte(evalCleanPath(repoRoot) + "\x00" + strings.TrimSpace(targetBranch)))
	return hex.EncodeToString(sum[:4])
}

func (h *Hub) EnsureRippleTargetWorktree(ctx context.Context, repoRoot, rippleID, targetBranch string) (wtPath string, createdBranch bool, err error) {
	return h.EnsureRippleTargetWorktreeForRepo(ctx, repoRoot, rippleID, targetBranch, "")
}

func (h *Hub) EnsureRippleTargetWorktreeForRepo(ctx context.Context, repoRoot, rippleID, targetBranch, dirSuffix string) (wtPath string, createdBranch bool, err error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	rippleID, targetBranch = strings.TrimSpace(rippleID), strings.TrimSpace(targetBranch)
	if rippleID == "" {
		return "", false, errors.New("rippleId is required")
	}
	if targetBranch == "" {
		return "", false, errors.New("targetBranch is required")
	}
	mainRepo, ok := gitMainRepoRoot(ctx, repoRoot)
	if !ok {
		return "", false, fmt.Errorf("repoRoot %q is not a git repository", repoRoot)
	}
	if _, err := runGit(ctx, mainRepo, nil, "check-ref-format", "--branch", targetBranch); err != nil {
		return "", false, fmt.Errorf("invalid target branch %q: %w", targetBranch, err)
	}
	unlockRepo := h.lockRepos(mainRepo)
	defer unlockRepo()
	wtRoot := filepath.Join(h.stateDir(), "worktrees")
	if err := os.MkdirAll(wtRoot, 0o755); err != nil {
		return "", false, err
	}
	dirName := "ripple-" + sanitizeTaskPathSegment(rippleID)
	if suffix := sanitizeTaskPathSegment(strings.TrimSpace(dirSuffix)); strings.TrimSpace(dirSuffix) != "" && suffix != "" {
		dirName += "-" + suffix
	}
	wtPath = filepath.Join(wtRoot, dirName)
	wantWT, wantBranchRef := evalCleanPath(wtPath), "refs/heads/"+targetBranch
	porcelain, err := runGit(ctx, mainRepo, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false, err
	}
	for _, entry := range parseGitWorktreeListPorcelain(porcelain) {
		if entryPath := evalCleanPath(entry.Path); entry.BranchRef == wantBranchRef {
			if entryPath == wantWT {
				if info, serr := os.Stat(wtPath); serr == nil && info.IsDir() {
					return wtPath, false, nil
				}
			} else {
				return "", false, fmt.Errorf("target branch %q is already checked out at %s; switch branches or choose another target branch", targetBranch, entry.Path)
			}
		}
	}
	if _, err := runGit(ctx, mainRepo, nil, "show-ref", "--verify", "--quiet", wantBranchRef); err == nil {
		if _, err := runGit(ctx, mainRepo, nil, "worktree", "add", wtPath, targetBranch); err != nil {
			return "", false, err
		}
		return wtPath, false, nil
	}
	headSHA, err := runGit(ctx, mainRepo, nil, "rev-parse", "--verify", "HEAD")
	if err != nil || headSHA == "" {
		return "", false, fmt.Errorf("git repository %q has no HEAD commit to create target branch %q: %w", mainRepo, targetBranch, err)
	}
	if _, err := runGit(ctx, mainRepo, nil, "worktree", "add", "-b", targetBranch, wtPath, headSHA); err != nil {
		return "", false, err
	}
	return wtPath, true, nil
}
func (h *Hub) CleanupRippleTargetWorktree(ctx context.Context, repoRoot, wtPath string) error {
	return h.CleanupRippleTargetWorktreeForDevice(ctx, "local", "", repoRoot, wtPath, "", false)
}
func (h *Hub) CleanupRippleTargetWorktreeForDevice(ctx context.Context, deviceID, workspaceID, repoRoot, wtPath, targetBranch string, deleteBranch bool) error {
	if wtPath = strings.TrimSpace(wtPath); wtPath == "" {
		return nil
	}
	if isRemoteAgentTask(state.TaskKindWorker, deviceID) {
		return h.cleanupRemoteRippleTargetWorktree(ctx, deviceID, workspaceID, repoRoot, wtPath, targetBranch, deleteBranch)
	}
	if !isWithinManagedTaskDir(h.stateDir(), wtPath) {
		return fmt.Errorf("refusing to remove unmanaged path %q", wtPath)
	}
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()
	var mainRepo string
	zzIf(strings.TrimSpace(repoRoot) != "", func() { mainRepo, _ = gitMainRepoRoot(cleanCtx, repoRoot) })
	zzIf(mainRepo == "", func() { mainRepo, _ = gitMainRepoRoot(cleanCtx, wtPath) })
	if mainRepo != "" {
		unlockRepo := h.lockRepos(mainRepo)
		defer unlockRepo()
		if _, err := runGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", wtPath); err != nil {
			if rerr := h.safeRemoveManagedDir(wtPath); rerr != nil {
				return rerr
			}
			_, _ = runGit(cleanCtx, mainRepo, nil, "worktree", "prune")
		}
		zzIf(deleteBranch && strings.TrimSpace(targetBranch) != "", func() { deleteGitBranchForce(cleanCtx, mainRepo, targetBranch) })
		return nil
	}
	return h.safeRemoveManagedDir(wtPath)
}

type gitWorktreeListEntry struct {
	Path, HeadSHA, BranchRef string
	Detached, Prunable       bool
}

func parseGitWorktreeListPorcelain(out string) []gitWorktreeListEntry {
	var entries []gitWorktreeListEntry
	var cur *gitWorktreeListEntry
	flush := func() {
		zzIf(cur != nil && cur.Path != "", func() { entries = append(entries, *cur) })
		cur = nil
	}
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			flush()
			cur = &gitWorktreeListEntry{Path: strings.TrimPrefix(line, "worktree ")}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "HEAD "):
			cur.HeadSHA = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			cur.BranchRef = strings.TrimPrefix(line, "branch ")
		case line == "detached":
			cur.Detached = true
		case strings.HasPrefix(line, "prunable"):
			cur.Prunable = true
		}
	}
	flush()
	return entries
}
func defaultLandCommitMessage(task state.BotTask, ripple *state.Ripple) string {
	who := strings.TrimSpace(task.Alias)
	if who != "" {
		who = "@" + who
	} else {
		who = task.ID
	}
	title := strings.TrimSpace(task.Title)
	if ripple != nil && strings.TrimSpace(ripple.ID) != "" {
		if title != "" {
			return fmt.Sprintf("ripple(%s): land %s - %s", ripple.ID, who, title)
		}
		return fmt.Sprintf("ripple(%s): land %s", ripple.ID, who)
	}
	if title != "" {
		return fmt.Sprintf("pebble: land %s - %s", who, title)
	}
	return fmt.Sprintf("pebble: land %s", who)
}
func (h *Hub) LandTask(ctx context.Context, taskID string, removeWorktree bool) (*TaskLandResult, error) {
	return h.LandTaskWithOptions(ctx, taskID, TaskLandOptions{RemoveWorktree: removeWorktree})
}
func normalizeRippleDeviceID(deviceID string) string {
	d := strings.TrimSpace(deviceID)
	if d == "" || strings.EqualFold(d, "local") {
		return "local"
	}
	return d
}

func normalizeRemoteComparePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	for _, prefix := range []string{"/private/var", "/private/tmp", "/private/etc"} {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return strings.TrimPrefix(clean, "/private")
		}
	}
	return clean
}

func isRemoteLexicalSubpath(parent, child string) bool {
	if parent == "" || child == "" {
		return false
	}
	if parent == child {
		return true
	}
	if parent == "/" {
		return strings.HasPrefix(child, "/")
	}
	return strings.HasPrefix(child, parent+"/")
}

func isSameRemoteRippleRepo(rippleRepoRoot, rippleWorkdir, rippleWorkspaceID, rippleProjectID, memberWorkdir, memberWorkspaceID, memberProjectID string) bool {
	tDir := normalizeRemoteComparePath(memberWorkdir)
	rRoot := normalizeRemoteComparePath(rippleRepoRoot)
	rWorkdir := normalizeRemoteComparePath(rippleWorkdir)
	wsR, wsM := strings.TrimSpace(rippleWorkspaceID), strings.TrimSpace(memberWorkspaceID)
	sameWS := wsR != "" && wsM != "" && wsR == wsM
	if tDir != "" && (rRoot != "" || rWorkdir != "") {
		if (rRoot != "" && rRoot == tDir) || (rWorkdir != "" && rWorkdir == tDir) {
			return true
		}
		if sameWS && rWorkdir == "" && (tDir == "." || (rRoot != "" && isRemoteLexicalSubpath(rRoot, tDir))) {
			return true
		}
		return false
	}
	if wsR != "" && wsM != "" {
		return sameWS
	}
	if pR, pM := strings.TrimSpace(rippleProjectID), strings.TrimSpace(memberProjectID); pR != "" && pM != "" {
		return pR == pM
	}
	return false
}

func (h *Hub) isSameRippleTargetRepo(ctx context.Context, task state.BotTask, r state.Ripple) bool {
	taskDev := normalizeRippleDeviceID(task.DeviceID)
	rippleDev := normalizeRippleDeviceID(r.DeviceID)
	if taskDev != rippleDev {
		return false
	}
	if isRemoteAgentTask(task.Kind, taskDev) {
		return isSameRemoteRippleRepo(r.RepoRoot, r.Workdir, r.WorkspaceID, r.ProjectID, task.Workdir, task.WorkspaceID, task.ProjectID)
	}
	var rippleMain string
	if strings.TrimSpace(r.TargetWorktreePath) != "" {
		rippleMain, _ = gitMainRepoRoot(ctx, r.TargetWorktreePath)
	}
	if rippleMain == "" && strings.TrimSpace(r.RepoRoot) != "" {
		rippleMain, _ = gitMainRepoRoot(ctx, r.RepoRoot)
	}
	if rippleMain == "" && strings.TrimSpace(r.Workdir) != "" {
		rippleMain, _ = gitMainRepoRoot(ctx, r.Workdir)
	}
	var taskMain string
	if strings.TrimSpace(task.Workdir) != "" {
		taskMain, _ = gitMainRepoRoot(ctx, task.Workdir)
	}
	if taskMain == "" && strings.TrimSpace(task.WorktreePath) != "" {
		taskMain, _ = gitMainRepoRoot(ctx, task.WorktreePath)
	}
	if rippleMain == "" || taskMain == "" {
		return false
	}
	return evalCleanPath(rippleMain) == evalCleanPath(taskMain)
}

func (h *Hub) LandTaskWithOptions(ctx context.Context, taskID string, opts TaskLandOptions) (*TaskLandResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	task, ok, err := h.store.GetBotTask(strings.TrimSpace(taskID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	var targetDir, commitMsg string
	commitMsg = strings.TrimSpace(opts.CommitMessage)
	landToMain := opts.LandToMain || task.LandToMain
	var cleanupEphemeralTarget func()
	if strings.TrimSpace(task.RippleID) != "" {
		if r, rOk, rErr := h.store.GetRipple(task.RippleID); rErr == nil && rOk {
			zzIf(commitMsg == "", func() { commitMsg = defaultLandCommitMessage(task, &r) })
			effTargetBranch := ""
			if !landToMain {
				effTargetBranch = strings.TrimSpace(task.TargetBranch)
				if effTargetBranch == "" && !r.LandToMain {
					effTargetBranch = strings.TrimSpace(r.TargetBranch)
				}
			}
			if effTargetBranch == "" {
				landToMain = true
			} else if strings.TrimSpace(r.TargetWorktreePath) != "" && strings.TrimSpace(r.TargetBranch) == effTargetBranch && h.isSameRippleTargetRepo(ctx, task, r) {
				targetDir = strings.TrimSpace(r.TargetWorktreePath)
			} else if task.Isolation == state.TaskIsolationWorktree && (strings.TrimSpace(task.WorktreePath) != "" || strings.TrimSpace(task.WorktreeBranch) != "") {
				ensureLocalEphemeralTarget := func() error {
					var memberRepo string
					if strings.TrimSpace(task.Workdir) != "" {
						memberRepo, _ = gitMainRepoRoot(ctx, task.Workdir)
					}
					if memberRepo == "" && strings.TrimSpace(task.WorktreePath) != "" {
						memberRepo, _ = gitMainRepoRoot(ctx, task.WorktreePath)
					}
					if memberRepo == "" {
						if _, localMount, ok := h.resolveProjectAndLocalMountForTask(task); ok && localMount != "" {
							memberRepo, _ = gitMainRepoRoot(ctx, localMount)
						}
					}
					if memberRepo == "" {
						return fmt.Errorf("member workdir %q is not a git repository", task.Workdir)
					}
					suffix := rippleTargetWorktreeSuffix(memberRepo, effTargetBranch)
					releaseInFlight := h.acquireInFlightManagedDir("ripple-" + sanitizeTaskPathSegment(r.ID) + "-" + suffix)
					wtPath, _, wtErr := h.EnsureRippleTargetWorktreeForRepo(ctx, memberRepo, r.ID, effTargetBranch, suffix)
					if wtErr != nil {
						releaseInFlight()
						return wtErr
					}
					targetDir = wtPath
					cleanupEphemeralTarget = func() {
						defer releaseInFlight()
						_ = h.CleanupRippleTargetWorktreeForDevice(ctx, "local", "", memberRepo, wtPath, effTargetBranch, false)
					}
					return nil
				}
				if isRemoteAgentTask(task.Kind, task.DeviceID) {
					if (task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline) && !h.isPeerHostOnline(task.DeviceID) {
						if localErr := ensureLocalEphemeralTarget(); localErr != nil {
							return nil, localErr
						}
					} else {
						suffix := rippleTargetWorktreeSuffix(firstNonEmpty(task.Workdir, task.WorkspaceID, task.ID), effTargetBranch)
						ensured, wtErr := h.ensureRemoteRippleTargetWorktree(ctx, task.DeviceID, task.WorkspaceID, task.Workdir, h.effectiveTaskPermissionMode(task), r.ID+"-"+suffix, effTargetBranch, r.Title, false, "")
						if wtErr != nil {
							if isOfflineNodeError(wtErr) || task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline {
								if localErr := ensureLocalEphemeralTarget(); localErr != nil {
									return nil, wtErr
								}
							} else {
								return nil, wtErr
							}
						} else if ensured != nil && strings.TrimSpace(ensured.TargetWorktreePath) != "" {
							targetDir = strings.TrimSpace(ensured.TargetWorktreePath)
							repoHint := firstNonEmpty(ensured.RepoRoot, task.Workdir)
							cleanupEphemeralTarget = func() {
								_ = h.cleanupRemoteRippleTargetWorktree(ctx, task.DeviceID, task.WorkspaceID, repoHint, targetDir, effTargetBranch, false)
							}
						}
					}
				} else {
					if err := ensureLocalEphemeralTarget(); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	if cleanupEphemeralTarget != nil {
		defer cleanupEphemeralTarget()
	}
	zzIf(commitMsg == "", func() { commitMsg = defaultLandCommitMessage(task, nil) })
	return h.landTaskToTargetOpts(ctx, taskID, opts.RemoveWorktree, targetDir, commitMsg, landToMain)
}
func (h *Hub) LandTaskToTarget(ctx context.Context, taskID string, removeWorktree bool, targetDir, commitMessage string) (*TaskLandResult, error) {
	return h.landTaskToTargetOpts(ctx, taskID, removeWorktree, targetDir, commitMessage, strings.TrimSpace(targetDir) == "")
}
func (h *Hub) landTaskToTargetOpts(ctx context.Context, taskID string, removeWorktree bool, targetDir, commitMessage string, landToMain bool) (*TaskLandResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	taskID = strings.TrimSpace(taskID)
	releaseOp, err := h.AcquireTaskOp(taskID, "land", true)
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
	switch task.Status {
	case state.TaskStatusWaiting, state.TaskStatusCompleted, state.TaskStatusPausedQuota, state.TaskStatusPausedOffline:
	case state.TaskStatusWaitingConfirm, state.TaskStatusFailed:
		if task.RecoveryState != state.TaskRecoveryDeviceOffline {
			return nil, fmt.Errorf("cannot land task in status %q (must be waiting, paused_quota, paused_offline, or completed)", task.Status)
		}
	default:
		return nil, fmt.Errorf("cannot land task in status %q (must be waiting, paused_quota, paused_offline, or completed)", task.Status)
	}
	if task.Isolation != state.TaskIsolationWorktree || (strings.TrimSpace(task.WorktreePath) == "" && strings.TrimSpace(task.WorktreeBranch) == "") {
		return nil, errors.New("task does not have an isolated worktree to land")
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		landFromReplica := func(origErr error) (*TaskLandResult, error) {
			repRes, repErr := h.landTaskFromSyncedReplica(ctx, &task, removeWorktree, targetDir, commitMessage, landToMain)
			if repErr != nil {
				if errors.Is(repErr, ErrLandConflict) && repRes != nil {
					return repRes, repErr
				}
				if origErr != nil {
					return repRes, fmt.Errorf("%v (synced replica failover: %w)", origErr, repErr)
				}
				return repRes, repErr
			}
			releaseOp()
			zzIf(removeWorktree && repRes.Landed && strings.TrimSpace(task.RippleID) != "", func() { h.completeRippleMemberAfterWorktreeRemoval(task.ID, task.RippleID) })
			if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
				task = latest
			}
			h.hydrateTaskLiveState(&task)
			h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
			return repRes, nil
		}
		if (task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline) && !h.isPeerHostOnline(task.DeviceID) {
			return landFromReplica(nil)
		}
		res, stateUpd, lerr := h.landRemoteTask(ctx, task, removeWorktree, targetDir, commitMessage, landToMain)
		if lerr != nil && (isOfflineNodeError(lerr) || task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline) {
			return landFromReplica(lerr)
		}
		zzIf(stateUpd.CheckpointRef != "" && stateUpd.CheckpointRef != task.CheckpointRef, func() { _ = h.store.UpdateBotTaskCheckpoint(task.ID, stateUpd.CheckpointRef) })
		if lerr != nil {
			return res, lerr
		}
		if err := h.store.UpdateBotTaskWorktree(task.ID, stateUpd.WorktreePath, stateUpd.Branch, stateUpd.BaseRef, stateUpd.CheckpointRef); err != nil {
			return nil, err
		}
		releaseOp()
		zzIf(removeWorktree && res.Landed && strings.TrimSpace(task.RippleID) != "", func() { h.completeRippleMemberAfterWorktreeRemoval(task.ID, task.RippleID) })
		if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
			task = latest
		}
		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": task.Status, "landed": true, "appliedFiles": res.AppliedFiles, "targetBranch": res.TargetBranch, "commitSha": res.CommitSHA, "removedWorktree": res.RemovedWorktree, "ts": time.Now().UTC().Format(time.RFC3339Nano)})
		h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
		zzIf(res.Landed, func() { h.triggerBestEffortProjectPush("", task.DeviceID, task.WorkspaceID, task.Workdir) })
		return res, nil
	}
	if info, statErr := os.Stat(task.WorktreePath); task.WorktreePath == "" || statErr != nil || !info.IsDir() {
		if repRes, repErr := h.landTaskFromSyncedReplica(ctx, &task, removeWorktree, targetDir, commitMessage, landToMain); repErr == nil || (errors.Is(repErr, ErrLandConflict) && repRes != nil) {
			if repErr != nil {
				return repRes, repErr
			}
			releaseOp()
			zzIf(removeWorktree && repRes.Landed && strings.TrimSpace(task.RippleID) != "", func() { h.completeRippleMemberAfterWorktreeRemoval(task.ID, task.RippleID) })
			if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
				task = latest
			}
			h.hydrateTaskLiveState(&task)
			h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
			return repRes, nil
		}
		return nil, fmt.Errorf("isolated worktree directory %q is missing", task.WorktreePath)
	}
	wtRepo, ok := gitRepoTopLevel(ctx, task.WorktreePath)
	if !ok {
		return nil, fmt.Errorf("isolated worktree %q is not a git repository", task.WorktreePath)
	}
	mainRepo, ok := gitRepoTopLevel(ctx, task.Workdir)
	if !ok {
		if mainRepo, ok = gitMainRepoRoot(ctx, wtRepo); !ok {
			return nil, fmt.Errorf("main workspace %q is not a git repository", task.Workdir)
		}
	}
	canonicalMain, ok := gitMainRepoRoot(ctx, mainRepo)
	zzIf(!ok, func() { canonicalMain = mainRepo })
	targetDir = strings.TrimSpace(targetDir)
	isTargetBranchMode := targetDir != ""
	isKeepBranchMode, destDir := !isTargetBranchMode && !landToMain, mainRepo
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
		destDir, targetBranch = wtRepo, strings.TrimSpace(task.WorktreeBranch)
		if targetBranch == "" {
			if b, berr := runGit(ctx, wtRepo, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
				targetBranch = strings.TrimSpace(b)
			}
		}
	}
	if !isKeepBranchMode && evalCleanPath(task.WorktreePath) == evalCleanPath(destDir) {
		return nil, errors.New("cannot land worktree onto itself")
	}
	res, unlockRepos := &TaskLandResult{TaskID: task.ID, Branch: task.WorktreeBranch, TargetBranch: targetBranch, AppliedFiles: []string{}}, h.lockRepos(canonicalMain, mainRepo, destDir)
	if err := h.captureTaskCheckpointLockedRepo(ctx, &task, wtRepo); err != nil {
		unlockRepos()
		return nil, fmt.Errorf("capture worktree checkpoint before land: %w", err)
	}
	baseRefName := taskBaseRefName(task.ID)
	var baseRef string
	zzIf(task.BaseRef != "", func() { baseRef, _ = runGit(ctx, wtRepo, nil, "rev-parse", "--verify", task.BaseRef) })
	zzIf(baseRef == "", func() { baseRef, _ = runGit(ctx, wtRepo, nil, "rev-parse", "--verify", baseRefName) })
	if baseRef == "" {
		if parent, perr := runGit(ctx, wtRepo, nil, "rev-parse", "--verify", task.CheckpointRef+"^"); perr == nil && parent != "" {
			baseRef = parent
		} else {
			baseRef = emptyGitTreeSHA
		}
	}
	metaArgs := append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, task.CheckpointRef, "--", "."), pebbleGitExcludePathspecs()...)
	metaRaw, _, err := runGitRaw(ctx, wtRepo, nil, 0, metaArgs...)
	if err != nil {
		unlockRepos()
		return nil, err
	}
	files, gitlinks := parseRawNumstatZ(metaRaw)
	if len(gitlinks) > 0 {
		unlockRepos()
		return nil, fmt.Errorf("cannot automatically land submodule/gitlink change (%s)", strings.Join(gitlinks, ", "))
	}
	preserveDeliveredBranch := false
	if isKeepBranchMode {
		if len(files) == 0 {
			res.Landed, res.Clean = true, true
			headSHA, _ := runGit(ctx, wtRepo, nil, "rev-parse", "--verify", "HEAD")
			zzIf(headSHA != "" && baseRef != "" && headSHA != baseRef, func() { res.CommitSHA, preserveDeliveredBranch = headSHA, true })
		} else {
			sha, cerr := commitLandedTargetWorktree(ctx, wtRepo, commitMessage, task)
			if cerr != nil {
				unlockRepos()
				return nil, fmt.Errorf("commit task changes on %s: %w", targetBranch, cerr)
			}
			res.CommitSHA, res.Landed, preserveDeliveredBranch = sha, true, true
			for _, f := range files {
				zzIf(f.Path != "", func() { res.AppliedFiles = append(res.AppliedFiles, f.Path) })
			}
			if _, uerr := runGit(ctx, canonicalMain, nil, "update-ref", baseRefName, sha); uerr == nil {
				zzIf(strings.HasPrefix(task.BaseRef, "refs/pebble/bases/"), func() { _, _ = runGit(ctx, canonicalMain, nil, "update-ref", "-d", task.BaseRef) })
				_, _ = runGit(ctx, canonicalMain, nil, "update-ref", "-d", legacyTaskDirtyBaseRefName(task.ID))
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
		if checkStderr, checkErr := streamGitDiffApply(ctx, wtRepo, baseRef, task.CheckpointRef, destDir, false, true); checkErr == nil {
			if applyStderr, applyErr := streamGitDiffApply(ctx, wtRepo, baseRef, task.CheckpointRef, destDir, false, false); applyErr != nil {
				unlockRepos()
				res.Landed, res.Error = false, applyStderr
				res.Conflicts = parseGitApplyConflicts(applyStderr)
				return res, applyErr
			}
		} else {
			if merged, conflicts, mergeMsg, mergeErr := tryThreeWayLand(ctx, wtRepo, baseRef, task.CheckpointRef, destDir); !merged {
				unlockRepos()
				zzIf(len(conflicts) == 0, func() { conflicts = parseGitApplyConflicts(checkStderr) })
				errText := strings.TrimSpace(checkStderr)
				zzIf(mergeMsg != "", func() { errText = mergeMsg })
				zzIf(errText == "" && mergeErr != nil, func() { errText = mergeErr.Error() })
				res.Landed, res.Error, res.Conflicts = false, errText, conflicts
				return res, fmt.Errorf("%w: %s", ErrLandConflict, errText)
			}
		}
		if isTargetBranchMode {
			sha, cerr := commitLandedTargetWorktree(ctx, destDir, commitMessage, task)
			if cerr != nil {
				cleanCtx, cleanCancel := detachedGitContext(ctx, taskCleanupTimeout)
				_, _ = runGit(cleanCtx, destDir, nil, "reset", "--hard", "HEAD")
				_, _ = runGit(cleanCtx, destDir, nil, "clean", "-ffd")
				cleanCancel()
				unlockRepos()
				return nil, fmt.Errorf("commit landed changes on %s: %w", targetBranch, cerr)
			}
			res.CommitSHA = sha
		}
		res.Landed = true
		for _, f := range files {
			zzIf(f.Path != "", func() { res.AppliedFiles = append(res.AppliedFiles, f.Path) })
		}
		if ckptSHA, rerr := runGit(ctx, canonicalMain, nil, "rev-parse", "--verify", task.CheckpointRef); rerr == nil && ckptSHA != "" {
			if _, uerr := runGit(ctx, canonicalMain, nil, "update-ref", baseRefName, ckptSHA); uerr == nil {
				zzIf(strings.HasPrefix(task.BaseRef, "refs/pebble/bases/"), func() { _, _ = runGit(ctx, canonicalMain, nil, "update-ref", "-d", task.BaseRef) })
				_, _ = runGit(ctx, canonicalMain, nil, "update-ref", "-d", legacyTaskDirtyBaseRefName(task.ID))
				task.BaseRef = baseRefName
			}
		}
	}
	if removeWorktree {
		cleanCtx, cleanCancel := detachedGitContext(ctx, taskCleanupTimeout)
		if task.WorktreePath != "" {
			if _, err := runGit(cleanCtx, canonicalMain, nil, "worktree", "remove", "--force", task.WorktreePath); err != nil {
				_ = h.safeRemoveManagedDir(task.WorktreePath)
				_, _ = runGit(cleanCtx, canonicalMain, nil, "worktree", "prune")
			}
			res.RemovedWorktree = true
		}
		zzIf(task.WorktreeBranch != "" && !preserveDeliveredBranch, func() { deleteGitBranchForce(cleanCtx, canonicalMain, task.WorktreeBranch) })
		deleteTaskRefs(cleanCtx, canonicalMain, task)
		cleanCancel()
		task.WorktreePath = ""
		zzIf(!preserveDeliveredBranch, func() { task.WorktreeBranch = "" })
		task.CheckpointRef, task.BaseRef = "", ""
	}
	unlockRepos()
	if err := h.store.UpdateBotTaskWorktree(task.ID, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef); err != nil {
		return nil, err
	}
	releaseOp()
	zzIf(removeWorktree && res.Landed && strings.TrimSpace(task.RippleID) != "", func() { h.completeRippleMemberAfterWorktreeRemoval(task.ID, task.RippleID) })
	if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
		task = latest
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": task.Status, "landed": true, "appliedFiles": res.AppliedFiles, "targetBranch": res.TargetBranch, "commitSha": res.CommitSHA, "removedWorktree": res.RemovedWorktree, "ts": time.Now().UTC().Format(time.RFC3339Nano)})
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	zzIf(res.Landed, func() { h.triggerBestEffortProjectPush("", task.DeviceID, task.WorkspaceID, task.Workdir) })
	return res, nil
}
func tryThreeWayLand(ctx context.Context, diffRepo, baseRef, checkpointRef, destDir string) (merged bool, conflicts []string, msg string, err error) {
	statusOut, serr := runGit(ctx, destDir, nil, "status", "--porcelain", "-unormal")
	if serr != nil {
		return false, nil, "", serr
	}
	var targetTree, targetRef string
	if strings.TrimSpace(statusOut) == "" {
		headTree, herr := runGit(ctx, destDir, nil, "rev-parse", "--verify", "HEAD^{tree}")
		if herr != nil || headTree == "" {
			return false, nil, "", herr
		}
		targetTree, targetRef = headTree, "HEAD"
	} else {
		snapTree, terr := snapshotWorkingTreeTree(ctx, destDir, "")
		if terr != nil || snapTree == "" {
			return false, nil, "", terr
		}
		commitEnv := []string{"GIT_AUTHOR_NAME=pebble", "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_NAME=pebble", "GIT_COMMITTER_EMAIL=pebble@local"}
		snapCommit, cerr := runGit(ctx, destDir, commitEnv, "commit-tree", snapTree, "-m", "pebble merge-tree snapshot")
		if cerr != nil || snapCommit == "" {
			return false, nil, "", cerr
		}
		targetTree, targetRef = snapTree, snapCommit
	}
	mtCtx := ctx
	if _, hasDeadline := mtCtx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		mtCtx, cancel = context.WithTimeout(mtCtx, defaultGitTimeout)
		defer cancel()
	}
	cmd := newGitCmd(mtCtx, destDir, nil, "merge-tree", "--write-tree", "--name-only", "-z", "--merge-base="+baseRef, targetRef, checkpointRef)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr, outBytes := cmd.Run(), stdout.Bytes()
	if runErr != nil {
		conflicts = parseMergeTreeConflictsZ(outBytes)
		infoMsg := strings.TrimSpace(stderr.String())
		zzIf(infoMsg == "" && len(conflicts) > 0, func() { infoMsg = "3-way merge conflict in: " + strings.Join(conflicts, ", ") })
		return false, conflicts, infoMsg, runErr
	}
	tokens := bytes.Split(outBytes, []byte{0})
	if len(tokens) == 0 || len(bytes.TrimSpace(tokens[0])) == 0 {
		return false, nil, "", errors.New("git merge-tree returned empty tree SHA")
	}
	mergedTree := strings.TrimSpace(string(tokens[0]))
	if mergedTree == targetTree {
		return true, nil, "", nil
	}
	if checkStderr, checkErr := streamGitDiffApply(ctx, diffRepo, targetTree, mergedTree, destDir, false, true); checkErr != nil {
		return false, parseGitApplyConflicts(checkStderr), checkStderr, checkErr
	}
	if applyStderr, applyErr := streamGitDiffApply(ctx, diffRepo, targetTree, mergedTree, destDir, false, false); applyErr != nil {
		return false, parseGitApplyConflicts(applyStderr), applyStderr, applyErr
	}
	return true, nil, "", nil
}
func parseMergeTreeConflictsZ(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	tokens := bytes.Split(out, []byte{0})
	if len(tokens) <= 1 {
		return nil
	}
	seen := make(map[string]bool)
	var conflicts []string
	for i := 1; i < len(tokens); i++ {
		if len(tokens[i]) == 0 {
			break
		}
		if p := string(tokens[i]); p != "" && !seen[p] {
			seen[p], conflicts = true, append(conflicts, p)
		}
	}
	return conflicts
}
func commitLandedTargetWorktree(ctx context.Context, targetDir, commitMessage string, task state.BotTask) (string, error) {
	addArgs := append([]string{"add", "-A", "--", "."}, pebbleGitExcludePathspecs()...)
	if _, err := runGit(ctx, targetDir, nil, addArgs...); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, targetDir, nil, "diff", "--cached", "--quiet"); err == nil {
		return runGit(ctx, targetDir, nil, "rev-parse", "HEAD")
	}
	var extraEnv []string
	if name, err := runGit(ctx, targetDir, nil, "config", "--get", "user.name"); err != nil || strings.TrimSpace(name) == "" {
		extraEnv = append(extraEnv, "GIT_AUTHOR_NAME=Pebble", "GIT_COMMITTER_NAME=Pebble")
	}
	if email, err := runGit(ctx, targetDir, nil, "config", "--get", "user.email"); err != nil || strings.TrimSpace(email) == "" {
		extraEnv = append(extraEnv, "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_EMAIL=pebble@local")
	}
	msg := strings.TrimSpace(commitMessage)
	zzIf(msg == "", func() { msg = defaultLandCommitMessage(task, nil) })
	if _, err := runGit(ctx, targetDir, extraEnv, "-c", "commit.gpgsign=false", "commit", "-m", msg); err != nil {
		return "", err
	}
	return runGit(ctx, targetDir, nil, "rev-parse", "HEAD")
}
func parseGitApplyConflicts(stderr string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(cand string) {
		cand = strings.TrimSpace(cand)
		if cand = strings.Trim(cand, "'\""); cand == "" || seen[cand] {
			return
		}
		seen[cand], out = true, append(out, cand)
	}
	for _, line := range strings.Split(stderr, "\n") {
		if line = strings.TrimSpace(line); !strings.HasPrefix(line, "error: ") {
			continue
		}
		rest := strings.TrimPrefix(line, "error: ")
		if strings.HasPrefix(rest, "patch failed: ") {
			tail := strings.TrimPrefix(rest, "patch failed: ")
			if idx := strings.LastIndex(tail, ":"); idx > 0 {
				if _, err := strconv.Atoi(strings.TrimSpace(tail[idx+1:])); err == nil {
					tail = tail[:idx]
				}
			}
			add(tail)
			continue
		}
		if idx := strings.Index(rest, "binary patch does not apply to '"); idx >= 0 {
			tail := rest[idx+len("binary patch does not apply to '"):]
			if end := strings.IndexByte(tail, '\''); end > 0 {
				add(tail[:end])
				continue
			}
		}
		if idx := strings.Index(rest, "cannot apply binary patch to '"); idx >= 0 {
			tail := rest[idx+len("cannot apply binary patch to '"):]
			if end := strings.IndexByte(tail, '\''); end > 0 {
				add(tail[:end])
				continue
			}
		}
		if idx := strings.LastIndex(rest, ": "); idx > 0 {
			cand := strings.TrimSpace(rest[:idx])
			if lowerCand := strings.ToLower(cand); lowerCand == "" || strings.HasPrefix(lowerCand, "corrupt patch") || strings.HasPrefix(lowerCand, "unrecognized input") || strings.HasPrefix(lowerCand, "patch fragment") || strings.HasPrefix(lowerCand, "cannot apply") || strings.HasPrefix(lowerCand, "binary patch") {
				continue
			}
			add(cand)
		}
	}
	return out
}
