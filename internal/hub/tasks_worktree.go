package hub

import (
	"bot-hub/internal/state"
	"bytes"
	"context"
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
)

const (
	emptyGitTreeSHA    = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	taskDiffTimeout    = 30 * time.Second
	defaultGitTimeout  = 30 * time.Second
	taskCleanupTimeout = 15 * time.Second
)

// maxTaskDiffBytes caps git diff patch output for UI previews to protect Hub memory against giant diffs.
// Declared as a var so tests can verify truncation limits deterministically.
var maxTaskDiffBytes = 4 << 20

// taskWorktreeSetupTimeout bounds optional setup_cmd execution inside newly created worktrees.
var taskWorktreeSetupTimeout = 120 * time.Second

// TaskDiffFile summarizes a single file changed in a BotTask workspace/checkpoint.
type TaskDiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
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

// ErrLandConflict indicates a worktree patch cannot be cleanly applied onto the target workspace.
var ErrLandConflict = errors.New("worktree changes conflict with main workspace")

// TaskLandResult describes the outcome of landing a BotTask's isolated worktree changes.
type TaskLandResult struct {
	TaskID          string   `json:"taskId"`
	Landed          bool     `json:"landed"`
	Clean           bool     `json:"clean,omitempty"`
	Branch          string   `json:"branch,omitempty"`
	TargetBranch    string   `json:"targetBranch,omitempty"`
	CommitSHA       string   `json:"commitSha,omitempty"`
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
	if s == "" {
		return "task"
	}
	return s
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

// evalCleanPath returns an absolute, cleaned path with symlinks resolved for the
// deepest existing ancestor (e.g. /var -> /private/var on macOS) and the remaining
// non-existent components appended verbatim, so paths that do not exist yet still
// normalize the same way as their existing parents.
func evalCleanPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real)
	}
	// Resolve the deepest existing ancestor so partially materialized paths stay comparable
	// (e.g. /var -> /private/var on macOS while <state>/worktrees/tsk_1 does not exist yet).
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
	pClean := evalCleanPath(parent)
	cClean := evalCleanPath(child)
	if pClean == "" || cClean == "" {
		return false
	}
	rel, err := filepath.Rel(pClean, cClean)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// isWithinManagedTaskDir reports whether path lies strictly inside Pebble's managed
// <stateDir>/worktrees or <stateDir>/task-dirs directory.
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
	if ctx == nil {
		ctx = context.Background()
	}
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
		case "GIT_DIR",
			"GIT_WORK_TREE",
			"GIT_INDEX_FILE",
			"GIT_OBJECT_DIRECTORY",
			"GIT_ALTERNATE_OBJECT_DIRECTORIES",
			"GIT_COMMON_DIR",
			"GIT_TERMINAL_PROMPT",
			"GIT_CONFIG":
			continue
		}
		if strings.HasPrefix(upper, "GIT_CONFIG_") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_TERMINAL_PROMPT=0")
	out = append(out, extraEnv...)
	return out
}

func buildGitArgs(dir string, args ...string) []string {
	fullArgs := make([]string, 0, len(args)+6)
	fullArgs = append(fullArgs, "-c", "core.quotepath=false", "-c", "core.hooksPath=/dev/null")
	if strings.TrimSpace(dir) != "" {
		fullArgs = append(fullArgs, "-C", dir)
	}
	fullArgs = append(fullArgs, args...)
	return fullArgs
}

func newGitCmd(ctx context.Context, dir string, extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", buildGitArgs(dir, args...)...)
	cmd.Env = cleanGitEnv(extraEnv)
	return cmd
}

func pebbleGitExcludePathspecs() []string {
	return []string{
		":(exclude).pebble",
		":(exclude,glob)**/.pebble",
		":(exclude,glob)**/.pebble/**",
		":(exclude)opencode.json",
		":(exclude,glob)**/opencode.json",
		":(exclude).agents/mcp_config.json",
		":(exclude,glob)**/.agents/mcp_config.json",
		":(exclude).pi/mcp.json",
		":(exclude,glob)**/.pi/mcp.json",
		":(exclude)_shared",
		":(exclude,glob)**/_shared",
		":(exclude,glob)**/_shared/**",
		":(exclude).agents/skills/pebble-setup",
		":(exclude,glob)**/.agents/skills/pebble-setup",
		":(exclude,glob)**/.agents/skills/pebble-setup/**",
		":(exclude).claude/skills/pebble-setup",
		":(exclude,glob)**/.claude/skills/pebble-setup",
		":(exclude,glob)**/.claude/skills/pebble-setup/**",
		":(exclude).claude/skills/pebble-ripple",
		":(exclude,glob)**/.claude/skills/pebble-ripple",
		":(exclude,glob)**/.claude/skills/pebble-ripple/**",
		":(exclude).agents/rules/pebble.md",
		":(exclude,glob)**/.agents/rules/pebble.md",
	}
}

func isPebbleExcludedPath(rel string) bool {
	p := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "./")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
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
	for _, suffix := range []string{
		".agents/mcp_config.json",
		".pi/mcp.json",
		".agents/rules/pebble.md",
	} {
		if lower == suffix || strings.HasSuffix(lower, "/"+suffix) {
			return true
		}
	}
	for _, dirMarker := range []string{
		".agents/skills/pebble-setup",
		".claude/skills/pebble-setup",
		".claude/skills/pebble-ripple",
	} {
		if lower == dirMarker ||
			strings.HasPrefix(lower, dirMarker+"/") ||
			strings.HasSuffix(lower, "/"+dirMarker) ||
			strings.Contains(lower, "/"+dirMarker+"/") {
			return true
		}
	}
	return false
}

func deterministicGitDiffArgs(extra ...string) []string {
	base := []string{
		"diff",
		"--no-ext-diff",
		"--no-textconv",
		"--src-prefix=a/",
		"--dst-prefix=b/",
		"--submodule=short",
		"--no-renames",
	}
	return append(base, extra...)
}

func runGit(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultGitTimeout)
		defer cancel()
	}
	cmd := newGitCmd(ctx, dir, extraEnv, args...)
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

// trimIncompleteUTF8 drops a trailing partial UTF-8 rune left by byte-level truncation.
func trimIncompleteUTF8(b []byte) []byte {
	n := len(b)
	if n == 0 {
		return b
	}
	// Walk back over up to 3 trailing continuation bytes (10xxxxxx).
	i := n - 1
	for i >= 0 && n-i <= 3 && (b[i]&0xC0) == 0x80 {
		i--
	}
	if i < 0 {
		return b
	}
	if utf8.FullRune(b[i:]) {
		return b
	}
	return b[:i]
}

// runGitRaw executes git without stripping trailing newlines or CRLF, bounding
// stdout to maxBytes (when > 0) so huge diffs cannot exhaust Hub memory.
func runGitRaw(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultGitTimeout)
		defer cancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := newGitCmd(runCtx, dir, extraEnv, args...)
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
		return trimIncompleteUTF8(data), true, nil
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
	gitEnv := []string{
		"GIT_AUTHOR_NAME=Pebble",
		"GIT_AUTHOR_EMAIL=pebble@local",
		"GIT_COMMITTER_NAME=Pebble",
		"GIT_COMMITTER_EMAIL=pebble@local",
	}
	commitArgs := []string{"commit-tree", treeSHA, "-m", commitMsg}
	if strings.TrimSpace(parentSHA) != "" {
		commitArgs = append(commitArgs, "-p", strings.TrimSpace(parentSHA))
	}
	commitSHA, err := runGit(ctx, repoRoot, gitEnv, commitArgs...)
	if err != nil {
		return "", err
	}
	if _, err := runGit(ctx, repoRoot, nil, "update-ref", refName, commitSHA); err != nil {
		return "", err
	}
	return commitSHA, nil
}

func chooseTaskWorktreeBranch(ctx context.Context, repoRoot string, task state.BotTask) string {
	seg := sanitizeTaskPathSegment(task.ID)
	rippleID := strings.TrimSpace(task.RippleID)
	alias := strings.TrimSpace(task.Alias)
	if rippleID != "" && alias != "" {
		shortRipple := sanitizeTaskPathSegment(strings.TrimPrefix(rippleID, "rpl_"))
		if len(shortRipple) > 8 {
			shortRipple = strings.TrimLeft(shortRipple[len(shortRipple)-8:], "._-")
		}
		if shortRipple == "" {
			shortRipple = "ripple"
		}
		sanitizedAlias := strings.ToLower(sanitizeTaskPathSegment(alias))
		base := "pebble/" + shortRipple + "-" + sanitizedAlias
		if _, err := runGit(ctx, repoRoot, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+base); err != nil {
			return base
		}
		suffix := seg
		if len(suffix) > 8 {
			suffix = strings.TrimLeft(suffix[len(suffix)-8:], "._-")
		}
		if suffix != "" {
			withSuffix := base + "-" + suffix
			if _, err := runGit(ctx, repoRoot, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+withSuffix); err != nil {
				return withSuffix
			}
		}
	}
	return "pebble/task-" + seg
}

func runWorktreeSetupCmd(ctx context.Context, wtPath, setupCmd string) error {
	if strings.TrimSpace(setupCmd) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	setupCtx, cancel := context.WithTimeout(ctx, taskWorktreeSetupTimeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(setupCtx, "cmd", "/C", setupCmd)
	} else {
		cmd = exec.CommandContext(setupCtx, "sh", "-c", setupCmd)
	}
	cmd.Dir = wtPath
	cmd.Env = cleanGitEnv(nil)
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	if err := cmd.Run(); err != nil {
		out := strings.TrimSpace(combined.String())
		if len(out) > 2048 {
			out = out[:2048] + "... (truncated)"
		}
		if out != "" {
			return fmt.Errorf("%w: %s", err, out)
		}
		return err
	}
	return nil
}

func (h *Hub) prepareTaskIsolation(ctx context.Context, task *state.BotTask, includeDirty bool, setupCmd, projectID, fromRef string) error {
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
		mainRepo, ok := gitMainRepoRoot(ctx, repoRoot)
		if !ok {
			mainRepo = repoRoot
		}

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
		branch := chooseTaskWorktreeBranch(ctx, mainRepo, *task)
		baseRefName := taskBaseRefName(task.ID)
		startSHA := headSHA

		if trimmedFrom := strings.TrimSpace(fromRef); trimmedFrom != "" {
			resolvedSHA, err := resolveTaskFromRef(ctx, repoRoot, trimmedFrom, h.ProjectRefNamespace(projectID))
			if err != nil {
				return err
			}
			startSHA = resolvedSHA
		} else if includeDirty {
			if statusOut, serr := runGit(ctx, repoRoot, nil, "status", "--porcelain", "-unormal"); serr == nil && strings.TrimSpace(statusOut) != "" {
				if dirtyTree, terr := snapshotWorkingTreeTree(ctx, repoRoot, headSHA); terr == nil && dirtyTree != "" {
					headTree, _ := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", headSHA+"^{tree}")
					if dirtyTree != headTree {
						gitEnv := []string{
							"GIT_AUTHOR_NAME=Pebble",
							"GIT_AUTHOR_EMAIL=pebble@local",
							"GIT_COMMITTER_NAME=Pebble",
							"GIT_COMMITTER_EMAIL=pebble@local",
						}
						if commitSHA, cerr := runGit(ctx, repoRoot, gitEnv, "commit-tree", dirtyTree, "-p", headSHA, "-m", "pebble dirty base "+seg); cerr == nil && commitSHA != "" {
							startSHA = commitSHA
						}
					}
				}
			}
		}

		// Pin baseline exclusively under refs/pebble/base/<seg> so git gc never prunes it.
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
		task.WorktreePath = wtPath
		task.WorktreeBranch = branch
		task.BaseRef = baseRefName

		// Release repo lock before running potentially slow user setup_cmd in the isolated worktree.
		unlockRepo()

		if strings.TrimSpace(setupCmd) != "" {
			if err := runWorktreeSetupCmd(ctx, wtPath, setupCmd); err != nil {
				h.cleanupTaskIsolation(ctx, *task)
				task.WorktreePath = ""
				task.WorktreeBranch = ""
				task.BaseRef = ""
				return fmt.Errorf("worktree setup command failed: %w", err)
			}
		}

	case state.TaskIsolationCurrent:
		baseDir := strings.TrimSpace(task.Workdir)
		if repoRoot, ok := gitRepoTopLevel(ctx, baseDir); ok {
			mainRepo, ok := gitMainRepoRoot(ctx, repoRoot)
			if !ok {
				mainRepo = repoRoot
			}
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

// cleanupTaskIsolation removes worktree/temp_dir directories, branches, and refs created for a task.
// Always runs with a detached timeout context so cancellation cannot leave partial state behind.
func (h *Hub) cleanupTaskIsolation(ctx context.Context, task state.BotTask) {
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()

	switch task.Isolation {
	case state.TaskIsolationTempDir:
		if task.WorktreePath != "" {
			_ = h.safeRemoveManagedDir(task.WorktreePath)
		}
	case state.TaskIsolationWorktree:
		var mainRepo string
		if task.Workdir != "" {
			mainRepo, _ = gitMainRepoRoot(cleanCtx, task.Workdir)
		}
		if mainRepo == "" && task.WorktreePath != "" {
			mainRepo, _ = gitMainRepoRoot(cleanCtx, task.WorktreePath)
		}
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
			if task.WorktreeBranch != "" {
				deleteGitBranchForce(cleanCtx, mainRepo, task.WorktreeBranch)
			}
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
	mainRepo = strings.TrimSpace(mainRepo)
	branch = strings.TrimSpace(branch)
	if mainRepo == "" || branch == "" {
		return
	}
	if _, err := runGit(ctx, mainRepo, nil, "branch", "-D", branch); err != nil {
		// If a stale prunable worktree record still pins the branch, prune and retry once.
		_, _ = runGit(ctx, mainRepo, nil, "worktree", "prune")
		_, _ = runGit(ctx, mainRepo, nil, "branch", "-D", branch)
	}
}

func deleteTaskRefs(ctx context.Context, mainRepo string, task state.BotTask) {
	if mainRepo == "" {
		return
	}
	if strings.HasPrefix(task.CheckpointRef, "refs/pebble/") {
		_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.CheckpointRef)
	}
	_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", taskCheckpointRefName(task.ID))
	_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", taskBaseRefName(task.ID))
	_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", legacyTaskDirtyBaseRefName(task.ID))
	if strings.HasPrefix(task.BaseRef, "refs/pebble/") {
		_, _ = runGit(ctx, mainRepo, nil, "update-ref", "-d", task.BaseRef)
	}
}

func (h *Hub) effectiveTaskExecDir(task state.BotTask, botWorkspace string) string {
	if strings.TrimSpace(task.WorktreePath) != "" {
		if task.Isolation == state.TaskIsolationWorktree && strings.TrimSpace(task.Workdir) != "" {
			if repoRoot, ok := gitRepoTopLevel(context.Background(), task.Workdir); ok {
				cleanWorkdir := evalCleanPath(task.Workdir)
				if isPathWithinDir(repoRoot, cleanWorkdir) {
					if rel, err := filepath.Rel(repoRoot, cleanWorkdir); err == nil && rel != "." && rel != "" {
						sub := filepath.Join(task.WorktreePath, rel)
						if isPathWithinDir(task.WorktreePath, sub) {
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
	if task == nil || isRemoteAgentTask(task.Kind, task.DeviceID) {
		return nil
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
	defer unlockRepo()
	return h.captureTaskCheckpointLockedRepo(ctx, task, repoRoot)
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
		if !ok {
			main = root
		}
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
		if !ok {
			main = root
		}
		return root, main, nil
	default:
		return "", "", nil
	}
}

func (h *Hub) captureTaskCheckpointLockedRepo(ctx context.Context, task *state.BotTask, repoRoot string) error {
	parentSHA, baseErr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", taskBaseRefName(task.ID))
	if baseErr != nil || parentSHA == "" {
		if task.BaseRef != "" {
			parentSHA, _ = runGit(ctx, repoRoot, nil, "rev-parse", "--verify", task.BaseRef)
		}
	}
	if parentSHA == "" {
		parentSHA, _ = runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
	}

	refName := taskCheckpointRefName(task.ID)
	if _, err := snapshotWorkingTreeRef(ctx, repoRoot, refName, parentSHA, "pebble checkpoint "+task.ID); err != nil {
		return err
	}

	// Use field-scoped DB update so we never clobber concurrent status (e.g. cancelled)
	// or other columns while still recording checkpoint_ref for post-cancel rollback/diff.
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
	tokens := bytes.Split(data, []byte{0})
	statusByPath := make(map[string]string)
	var rawOrder []string
	var gitlinks []string
	gitlinkSeen := make(map[string]bool)

	type numEntry struct {
		adds   int
		dels   int
		binary bool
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
				if len(st) > 1 {
					st = st[:1]
				}
				if _, exists := statusByPath[p]; !exists {
					rawOrder = append(rawOrder, p)
				}
				statusByPath[p] = st
				if (oldMode == "160000" || newMode == "160000") && !gitlinkSeen[p] {
					gitlinkSeen[p] = true
					gitlinks = append(gitlinks, p)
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
			if !seen[p] {
				order = append(order, p)
			}
		}
	}

	files := make([]TaskDiffFile, 0, len(order))
	for _, p := range order {
		ne := numByPath[p]
		files = append(files, TaskDiffFile{
			Path:      p,
			Status:    statusByPath[p],
			Additions: ne.adds,
			Deletions: ne.dels,
			Binary:    ne.binary,
		})
	}
	return files, gitlinks
}

func prepareIntentToAddIndex(ctx context.Context, repoDir string) (tmpDir, idxPath string, err error) {
	tmpDir, err = os.MkdirTemp("", "pebble-diff-*")
	if err != nil {
		return "", "", err
	}
	idxPath = filepath.Join(tmpDir, "index")

	copied := false
	if relIdx, gerr := runGit(ctx, repoDir, nil, "rev-parse", "--git-path", "index"); gerr == nil && strings.TrimSpace(relIdx) != "" {
		srcIdx := strings.TrimSpace(relIdx)
		if !filepath.IsAbs(srcIdx) {
			srcIdx = filepath.Join(repoDir, srcIdx)
		}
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
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		return nil, fmt.Errorf("task diff is not supported for remote device %q", task.DeviceID)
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

	var baseRef, targetRef string
	if task.BaseRef != "" {
		if verified, verr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", task.BaseRef); verr == nil && verified != "" {
			baseRef = verified
		}
	}
	if task.CheckpointRef != "" {
		if _, verr := runGit(ctx, repoDir, nil, "rev-parse", "--verify", task.CheckpointRef); verr == nil {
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

	var (
		metaRaw   []byte
		patchRaw  []byte
		truncated bool
	)
	excludes := append([]string{"--", "."}, pebbleGitExcludePathspecs()...)

	if targetRef != "" {
		metaArgs := append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, targetRef), excludes...)
		metaRaw, _, err = runGitRaw(ctx, repoDir, nil, 0, metaArgs...)
		if err != nil {
			return nil, err
		}
		patchArgs := append(deterministicGitDiffArgs("--binary", "--no-color", baseRef, targetRef), excludes...)
		patchRaw, truncated, err = runGitRaw(ctx, repoDir, nil, maxTaskDiffBytes, patchArgs...)
		if err != nil {
			return nil, err
		}
	} else {
		// Active/uncheckpointed workspace: copy real index + `git add -N -A` (zero loose blobs)
		// and diff working tree against baseRef in a single pass.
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
		tmpDir, idxPath, ierr := prepareIntentToAddIndex(ctx, repoDir)
		if ierr != nil {
			return nil, ierr
		}
		defer os.RemoveAll(tmpDir)
		gitEnv := []string{"GIT_INDEX_FILE=" + idxPath}

		metaArgs := append(deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef), excludes...)
		metaRaw, _, err = runGitRaw(ctx, repoDir, gitEnv, 0, metaArgs...)
		if err != nil {
			return nil, err
		}
		patchArgs := append(deterministicGitDiffArgs("--binary", "--no-color", baseRef), excludes...)
		patchRaw, truncated, err = runGitRaw(ctx, repoDir, gitEnv, maxTaskDiffBytes, patchArgs...)
		if err != nil {
			return nil, err
		}
	}

	files, _ := parseRawNumstatZ(metaRaw)
	res.Files = files
	res.Patch = string(patchRaw)
	res.Truncated = truncated
	return res, nil
}

// streamGitDiffApply streams `git diff --binary <fromRef> <toRef>` directly into
// `git apply --whitespace=nowarn [-R] [--check] -` via io.Pipe with no 4 MiB cap.
func streamGitDiffApply(ctx context.Context, diffRepo, fromRef, toRef, targetDir string, reverse, checkOnly bool) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	pipeCtx, pipeCancel := context.WithCancel(ctx)
	defer pipeCancel()

	diffArgs := append(
		deterministicGitDiffArgs("--binary", "--no-color", fromRef, toRef, "--", "."),
		pebbleGitExcludePathspecs()...,
	)
	applyArgs := []string{"apply", "--whitespace=nowarn"}
	if reverse {
		applyArgs = append(applyArgs, "-R")
	}
	if checkOnly {
		applyArgs = append(applyArgs, "--check")
	}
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
	if applyErr != nil {
		pipeCancel()
	}
	diffErr := <-diffDone

	if applyErr != nil {
		msg := strings.TrimSpace(applyStderr.String())
		if msg == "" {
			msg = applyErr.Error()
		}
		return msg, fmt.Errorf("git %s: %s", strings.Join(applyArgs, " "), msg)
	}
	if diffErr != nil {
		msg := strings.TrimSpace(diffStderr.String())
		if msg == "" {
			msg = diffErr.Error()
		}
		return msg, fmt.Errorf("git diff: %s", msg)
	}
	return "", nil
}

// RollbackTask restores the workspace changes or removes the task's isolated worktree and branch cleanly.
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
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		return nil, fmt.Errorf("task rollback is not supported for remote device %q", task.DeviceID)
	}
	if !state.IsTaskTerminalStatus(task.Status) {
		return nil, errors.New("cannot rollback active task; cancel it first")
	}

	rbCtx, rbCancel := detachedGitContext(ctx, 60*time.Second)
	defer rbCancel()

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
			mainRepo, _ = gitMainRepoRoot(rbCtx, task.Workdir)
		}
		if mainRepo == "" && task.WorktreePath != "" {
			mainRepo, _ = gitMainRepoRoot(rbCtx, task.WorktreePath)
		}
		unlockRepo := h.lockRepos(mainRepo)

		if removeWorktree {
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
				if task.WorktreeBranch != "" {
					deleteGitBranchForce(rbCtx, mainRepo, task.WorktreeBranch)
				}
				deleteTaskRefs(rbCtx, mainRepo, task)
			}
			unlockRepo()
			task.WorktreePath = ""
			task.WorktreeBranch = ""
			task.CheckpointRef = ""
			task.BaseRef = ""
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
			if mainRepo != "" && task.CheckpointRef != "" {
				_, _ = runGit(rbCtx, mainRepo, nil, "update-ref", "-d", task.CheckpointRef)
			}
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
			res.RemovedWorktree = true
			task.WorktreePath = ""
		}

	default:
		if task.CheckpointRef != "" && task.Workdir != "" {
			repoRoot, ok := gitRepoTopLevel(rbCtx, task.Workdir)
			if !ok {
				return nil, errors.New("task workspace is not an accessible git repository")
			}
			mainRepo, ok := gitMainRepoRoot(rbCtx, repoRoot)
			if !ok {
				mainRepo = repoRoot
			}
			unlockRepo := h.lockRepos(mainRepo)

			if _, verr := runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", task.CheckpointRef); verr != nil {
				unlockRepo()
				return nil, fmt.Errorf("verify checkpoint ref %q: %w", task.CheckpointRef, verr)
			}
			var baseRef string
			if task.BaseRef != "" {
				baseRef, _ = runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", task.BaseRef)
			}
			if baseRef == "" {
				baseRef, _ = runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", baseRefName)
			}
			if baseRef == "" {
				if parent, perr := runGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", task.CheckpointRef+"^"); perr == nil && parent != "" {
					baseRef = parent
				} else {
					baseRef = emptyGitTreeSHA
				}
			}

			metaArgs := append(
				deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, task.CheckpointRef, "--", "."),
				pebbleGitExcludePathspecs()...,
			)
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
			task.CheckpointRef = ""
			task.BaseRef = ""
		}
	}

	// Persist only worktree columns via field-scoped update.
	if err := h.store.UpdateBotTaskWorktree(task.ID, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef); err != nil {
		return nil, err
	}
	releaseOp()

	if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
		task = latest
	}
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

// EnsureRippleTargetWorktree creates or reuses a temporary integration worktree at
// <stateDir>/worktrees/ripple-<seg> checked out on targetBranch.
// Fails clearly if targetBranch is already checked out in the main repo or another worktree.
func (h *Hub) EnsureRippleTargetWorktree(ctx context.Context, repoRoot, rippleID, targetBranch string) (wtPath string, createdBranch bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rippleID = strings.TrimSpace(rippleID)
	targetBranch = strings.TrimSpace(targetBranch)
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
	wtPath = filepath.Join(wtRoot, "ripple-"+sanitizeTaskPathSegment(rippleID))
	wantWT := evalCleanPath(wtPath)
	wantBranchRef := "refs/heads/" + targetBranch

	porcelain, err := runGit(ctx, mainRepo, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false, err
	}
	for _, entry := range parseGitWorktreeListPorcelain(porcelain) {
		entryPath := evalCleanPath(entry.Path)
		if entry.BranchRef == wantBranchRef {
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

// CleanupRippleTargetWorktree removes ONLY the temporary integration worktree directory
// while preserving the target branch in the repository for the user to review/merge/PR.
func (h *Hub) CleanupRippleTargetWorktree(ctx context.Context, repoRoot, wtPath string) error {
	wtPath = strings.TrimSpace(wtPath)
	if wtPath == "" {
		return nil
	}
	if !isWithinManagedTaskDir(h.stateDir(), wtPath) {
		return fmt.Errorf("refusing to remove unmanaged path %q", wtPath)
	}
	cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
	defer cancel()

	var mainRepo string
	if strings.TrimSpace(repoRoot) != "" {
		mainRepo, _ = gitMainRepoRoot(cleanCtx, repoRoot)
	}
	if mainRepo == "" {
		mainRepo, _ = gitMainRepoRoot(cleanCtx, wtPath)
	}
	if mainRepo != "" {
		unlockRepo := h.lockRepos(mainRepo)
		defer unlockRepo()
		if _, err := runGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", wtPath); err != nil {
			if rerr := h.safeRemoveManagedDir(wtPath); rerr != nil {
				return rerr
			}
			_, _ = runGit(cleanCtx, mainRepo, nil, "worktree", "prune")
		}
		return nil
	}
	return h.safeRemoveManagedDir(wtPath)
}

type gitWorktreeListEntry struct {
	Path      string
	HeadSHA   string
	BranchRef string
	Detached  bool
	Prunable  bool
}

func parseGitWorktreeListPorcelain(out string) []gitWorktreeListEntry {
	var entries []gitWorktreeListEntry
	var cur *gitWorktreeListEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			entries = append(entries, *cur)
		}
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

// LandTask applies a BotTask's isolated worktree incremental diff onto the main workspace repository
// (or automatically onto the Ripple's target-branch integration worktree if configured on the Ripple).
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
	var targetDir, commitMsg string
	if strings.TrimSpace(task.RippleID) != "" {
		if r, rOk, rErr := h.store.GetRipple(task.RippleID); rErr == nil && rOk {
			if strings.TrimSpace(r.TargetBranch) != "" && strings.TrimSpace(r.TargetWorktreePath) != "" {
				targetDir = strings.TrimSpace(r.TargetWorktreePath)
				commitMsg = defaultLandCommitMessage(task, &r)
			}
		}
	}
	return h.LandTaskToTarget(ctx, taskID, removeWorktree, targetDir, commitMsg)
}

// LandTaskToTarget applies a BotTask's isolated worktree incremental diff onto targetDir
// (or the main repository when targetDir is empty). When targetDir is set (Mode B integration worktree),
// applied changes are cleanly committed on the target branch without modifying the user's main workspace.
func (h *Hub) LandTaskToTarget(ctx context.Context, taskID string, removeWorktree bool, targetDir, commitMessage string) (*TaskLandResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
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
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		return nil, fmt.Errorf("task landing is not supported for remote device %q", task.DeviceID)
	}
	switch task.Status {
	case state.TaskStatusWaiting, state.TaskStatusCompleted, state.TaskStatusPausedQuota:
	default:
		return nil, fmt.Errorf("cannot land task in status %q (must be waiting, paused_quota, or completed)", task.Status)
	}
	if task.Isolation != state.TaskIsolationWorktree || strings.TrimSpace(task.WorktreePath) == "" {
		return nil, errors.New("task does not have an isolated worktree to land")
	}
	if info, statErr := os.Stat(task.WorktreePath); statErr != nil || !info.IsDir() {
		return nil, fmt.Errorf("isolated worktree directory %q is missing", task.WorktreePath)
	}

	wtRepo, ok := gitRepoTopLevel(ctx, task.WorktreePath)
	if !ok {
		return nil, fmt.Errorf("isolated worktree %q is not a git repository", task.WorktreePath)
	}
	mainRepo, ok := gitRepoTopLevel(ctx, task.Workdir)
	if !ok {
		mainRepo, ok = gitMainRepoRoot(ctx, wtRepo)
		if !ok {
			return nil, fmt.Errorf("main workspace %q is not a git repository", task.Workdir)
		}
	}
	canonicalMain, ok := gitMainRepoRoot(ctx, mainRepo)
	if !ok {
		canonicalMain = mainRepo
	}

	targetDir = strings.TrimSpace(targetDir)
	isTargetBranchMode := targetDir != ""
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
	}
	if evalCleanPath(task.WorktreePath) == evalCleanPath(destDir) {
		return nil, errors.New("cannot land worktree onto itself")
	}

	res := &TaskLandResult{
		TaskID:       task.ID,
		Branch:       task.WorktreeBranch,
		TargetBranch: targetBranch,
		AppliedFiles: []string{},
	}

	// Lock canonical repo and target worktree in deterministic sorted order.
	unlockRepos := h.lockRepos(canonicalMain, mainRepo, destDir)

	if err := h.captureTaskCheckpointLockedRepo(ctx, &task, wtRepo); err != nil {
		unlockRepos()
		return nil, fmt.Errorf("capture worktree checkpoint before land: %w", err)
	}

	baseRefName := taskBaseRefName(task.ID)
	var baseRef string
	if task.BaseRef != "" {
		baseRef, _ = runGit(ctx, wtRepo, nil, "rev-parse", "--verify", task.BaseRef)
	}
	if baseRef == "" {
		baseRef, _ = runGit(ctx, wtRepo, nil, "rev-parse", "--verify", baseRefName)
	}
	if baseRef == "" {
		if parent, perr := runGit(ctx, wtRepo, nil, "rev-parse", "--verify", task.CheckpointRef+"^"); perr == nil && parent != "" {
			baseRef = parent
		} else {
			baseRef = emptyGitTreeSHA
		}
	}

	metaArgs := append(
		deterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, task.CheckpointRef, "--", "."),
		pebbleGitExcludePathspecs()...,
	)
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

	if len(files) == 0 {
		res.Landed = true
		res.Clean = true
	} else {
		checkStderr, checkErr := streamGitDiffApply(ctx, wtRepo, baseRef, task.CheckpointRef, destDir, false, true)
		if checkErr == nil {
			if applyStderr, applyErr := streamGitDiffApply(ctx, wtRepo, baseRef, task.CheckpointRef, destDir, false, false); applyErr != nil {
				unlockRepos()
				res.Landed = false
				res.Error = applyStderr
				res.Conflicts = parseGitApplyConflicts(applyStderr)
				return res, applyErr
			}
		} else {
			// Exact apply conflicted: try safe 3-way merge without mutating destDir.
			merged, conflicts, mergeMsg, mergeErr := tryThreeWayLand(ctx, wtRepo, baseRef, task.CheckpointRef, destDir)
			if !merged {
				unlockRepos()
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
				res.Landed = false
				res.Error = errText
				res.Conflicts = conflicts
				return res, fmt.Errorf("%w: %s", ErrLandConflict, errText)
			}
		}

		if isTargetBranchMode {
			sha, cerr := commitLandedTargetWorktree(ctx, destDir, commitMessage, task)
			if cerr != nil {
				// Revert uncommitted applied files in target worktree so it stays clean.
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
			if f.Path != "" {
				res.AppliedFiles = append(res.AppliedFiles, f.Path)
			}
		}
		// Advance pinned refs/pebble/base/<seg> so incremental multi-turn lands survive git gc.
		if ckptSHA, rerr := runGit(ctx, canonicalMain, nil, "rev-parse", "--verify", task.CheckpointRef); rerr == nil && ckptSHA != "" {
			if _, uerr := runGit(ctx, canonicalMain, nil, "update-ref", baseRefName, ckptSHA); uerr == nil {
				if strings.HasPrefix(task.BaseRef, "refs/pebble/bases/") {
					_, _ = runGit(ctx, canonicalMain, nil, "update-ref", "-d", task.BaseRef)
				}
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
		if task.WorktreeBranch != "" {
			deleteGitBranchForce(cleanCtx, canonicalMain, task.WorktreeBranch)
		}
		deleteTaskRefs(cleanCtx, canonicalMain, task)
		cleanCancel()
		task.WorktreePath = ""
		task.WorktreeBranch = ""
		task.CheckpointRef = ""
		task.BaseRef = ""
	}

	unlockRepos()

	// Persist worktree fields via field-scoped update so concurrent status/read-seq changes survive.
	if err := h.store.UpdateBotTaskWorktree(task.ID, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef); err != nil {
		return nil, err
	}
	releaseOp()

	// When landing succeeded and removed a Ripple member's worktree, transition idle/paused
	// members to completed so no zombie waiting member lingers without a workspace.
	if removeWorktree && res.Landed && strings.TrimSpace(task.RippleID) != "" {
		h.completeRippleMemberAfterWorktreeRemoval(task.ID, task.RippleID)
	}

	if latest, ok, gerr := h.store.GetBotTask(task.ID); gerr == nil && ok {
		task = latest
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":          task.Status,
		"landed":          true,
		"appliedFiles":    res.AppliedFiles,
		"targetBranch":    res.TargetBranch,
		"commitSha":       res.CommitSHA,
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

// tryThreeWayLand computes an in-memory 3-way merge via `git merge-tree --write-tree`
// against destDir's current working tree without mutating destDir. Only when the 3-way merge
// succeeds cleanly (exit code 0, zero conflicts) does it stream the exact diff from destDir's
// snapshot to the merged tree into `git apply`.
func tryThreeWayLand(ctx context.Context, diffRepo, baseRef, checkpointRef, destDir string) (merged bool, conflicts []string, msg string, err error) {
	statusOut, serr := runGit(ctx, destDir, nil, "status", "--porcelain", "-unormal")
	if serr != nil {
		return false, nil, "", serr
	}
	var targetTree string
	if strings.TrimSpace(statusOut) == "" {
		headTree, herr := runGit(ctx, destDir, nil, "rev-parse", "--verify", "HEAD^{tree}")
		if herr != nil || headTree == "" {
			return false, nil, "", herr
		}
		targetTree = headTree
	} else {
		snapTree, terr := snapshotWorkingTreeTree(ctx, destDir, "")
		if terr != nil || snapTree == "" {
			return false, nil, "", terr
		}
		targetTree = snapTree
	}

	mtCtx := ctx
	if _, hasDeadline := mtCtx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		mtCtx, cancel = context.WithTimeout(mtCtx, defaultGitTimeout)
		defer cancel()
	}
	cmd := newGitCmd(mtCtx, destDir, nil,
		"merge-tree", "--write-tree", "--name-only", "-z",
		"--merge-base="+baseRef, targetTree, checkpointRef,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	outBytes := stdout.Bytes()
	if runErr != nil {
		// Exit status 1 from merge-tree indicates genuine merge conflicts; parse -z conflict paths.
		conflicts = parseMergeTreeConflictsZ(outBytes)
		infoMsg := strings.TrimSpace(stderr.String())
		if infoMsg == "" && len(conflicts) > 0 {
			infoMsg = "3-way merge conflict in: " + strings.Join(conflicts, ", ")
		}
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
	// Token 0 is the tree OID; tokens 1..k until the first empty token are conflicted file paths.
	for i := 1; i < len(tokens); i++ {
		if len(tokens[i]) == 0 {
			break
		}
		p := string(tokens[i])
		if p != "" && !seen[p] {
			seen[p] = true
			conflicts = append(conflicts, p)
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
		// Nothing staged after applying changes (e.g. only ignored/excluded paths).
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
	if msg == "" {
		msg = defaultLandCommitMessage(task, nil)
	}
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
		cand = strings.Trim(cand, "'\"")
		if cand == "" || seen[cand] {
			return
		}
		seen[cand] = true
		out = append(out, cand)
	}

	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "error: ") {
			continue
		}
		rest := strings.TrimPrefix(line, "error: ")

		// Format 1: "error: patch failed: <path with possible spaces>:<line>"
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

		// Format 2: binary patch errors quoting the path in single quotes.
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

		// Format 3: "error: <path with possible spaces>: <reason>"
		if idx := strings.LastIndex(rest, ": "); idx > 0 {
			cand := strings.TrimSpace(rest[:idx])
			lowerCand := strings.ToLower(cand)
			if lowerCand == "" ||
				strings.HasPrefix(lowerCand, "corrupt patch") ||
				strings.HasPrefix(lowerCand, "unrecognized input") ||
				strings.HasPrefix(lowerCand, "patch fragment") ||
				strings.HasPrefix(lowerCand, "cannot apply") ||
				strings.HasPrefix(lowerCand, "binary patch") {
				continue
			}
			add(cand)
		}
	}
	return out
}
