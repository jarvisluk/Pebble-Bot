package worktree

import (
	"bot-hub/internal/project"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	EmptyGitTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	DiffTimeout     = 30 * time.Second
	DefaultTimeout  = 30 * time.Second
	CleanupTimeout  = 15 * time.Second
	SetupTimeout    = 120 * time.Second

	IsolationCurrent  = "current"
	IsolationWorktree = "worktree"
	IsolationTempDir  = "temp_dir"
)

var MaxDiffBytes = 4 << 20

var ErrLandConflict = errors.New("worktree changes conflict with target workspace")

// Locker serializes concurrent Git mutations targeting the same repository path.
type Locker struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewLocker() *Locker {
	return &Locker{locks: make(map[string]*sync.Mutex)}
}

func (l *Locker) Lock(paths ...string) func() {
	if l == nil {
		return func() {}
	}
	seen := make(map[string]bool, len(paths))
	keys := make([]string, 0, len(paths))
	for _, p := range paths {
		clean := EvalCleanPath(p)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		keys = append(keys, clean)
	}
	if len(keys) == 0 {
		return func() {}
	}
	sort.Strings(keys)

	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[string]*sync.Mutex)
	}
	mus := make([]*sync.Mutex, 0, len(keys))
	for _, k := range keys {
		m := l.locks[k]
		if m == nil {
			m = &sync.Mutex{}
			l.locks[k] = m
		}
		mus = append(mus, m)
	}
	l.mu.Unlock()

	for _, m := range mus {
		m.Lock()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(mus) - 1; i >= 0; i-- {
				mus[i].Unlock()
			}
		})
	}
}

func SanitizeSegment(id string) string {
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

func BaseRefName(taskID string) string {
	return "refs/pebble/base/" + SanitizeSegment(taskID)
}

func LegacyDirtyBaseRefName(taskID string) string {
	return "refs/pebble/bases/" + SanitizeSegment(taskID)
}

func CheckpointRefName(taskID string) string {
	return "refs/pebble/checkpoints/" + SanitizeSegment(taskID)
}

func EvalCleanPath(p string) string {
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

func IsPathWithinDir(parent, child string) bool {
	pClean := EvalCleanPath(parent)
	cClean := EvalCleanPath(child)
	if pClean == "" || cClean == "" {
		return false
	}
	rel, err := filepath.Rel(pClean, cClean)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func DetachedGitContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(parent), timeout)
}

func CleanGitEnv(extra []string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
			"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
			"GIT_PREFIX", "GIT_SUPER_PREFIX", "GIT_CONFIG_PARAMETERS",
			"GIT_CONFIG_COUNT", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM",
			"GIT_EXTERNAL_DIFF", "GIT_DIFF_OPTS":
			continue
		}
		if strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	env = append(env, extra...)
	return env
}

func BuildGitArgs(dir string, args ...string) []string {
	fullArgs := make([]string, 0, len(args)+6)
	fullArgs = append(fullArgs, "-c", "core.quotepath=false", "-c", "core.hooksPath=/dev/null")
	if strings.TrimSpace(dir) != "" {
		fullArgs = append(fullArgs, "-C", dir)
	}
	fullArgs = append(fullArgs, args...)
	return fullArgs
}

func NewGitCmd(ctx context.Context, dir string, extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", BuildGitArgs(dir, args...)...)
	cmd.Env = CleanGitEnv(extraEnv)
	return cmd
}

func PebbleExcludePathspecs() []string {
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

func IsPebbleExcludedPath(rel string) bool {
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

func DeterministicGitDiffArgs(extra ...string) []string {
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

func RunGit(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	cmd := NewGitCmd(ctx, dir, extraEnv, args...)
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

type boundedWriter struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
	onExceed  func()
}

func (w *boundedWriter) Write(p []byte) (int, error) {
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

func trimIncompleteUTF8(b []byte) []byte {
	n := len(b)
	if n == 0 {
		return b
	}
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

func RunGitRaw(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := NewGitCmd(runCtx, dir, extraEnv, args...)
	out := &boundedWriter{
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

func RepoTopLevel(ctx context.Context, dir string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	top, err := RunGit(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(top) == "" {
		return "", false
	}
	return EvalCleanPath(top), true
}

func MainRepoRoot(ctx context.Context, dir string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	commonDir, err := RunGit(ctx, dir, nil, "rev-parse", "--git-common-dir")
	if err == nil && strings.TrimSpace(commonDir) != "" {
		if !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(dir, commonDir)
		}
		commonDir = EvalCleanPath(commonDir)
		if filepath.Base(commonDir) == ".git" {
			return filepath.Dir(commonDir), true
		}
		return commonDir, true
	}
	return RepoTopLevel(ctx, dir)
}

func SnapshotWorkingTreeTree(ctx context.Context, repoRoot, readTreeRef string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "pebble-tree-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	idxPath := filepath.Join(tmpDir, "index")
	gitEnv := []string{"GIT_INDEX_FILE=" + idxPath}
	if strings.TrimSpace(readTreeRef) != "" {
		if _, err := RunGit(ctx, repoRoot, gitEnv, "read-tree", strings.TrimSpace(readTreeRef)); err != nil {
			return "", err
		}
	} else if headSHA, headErr := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); headErr == nil && headSHA != "" {
		if _, err := RunGit(ctx, repoRoot, gitEnv, "read-tree", headSHA); err != nil {
			return "", err
		}
	}
	addArgs := append([]string{"add", "-A", "--", "."}, PebbleExcludePathspecs()...)
	if _, err := RunGit(ctx, repoRoot, gitEnv, addArgs...); err != nil {
		return "", err
	}
	return RunGit(ctx, repoRoot, gitEnv, "write-tree")
}

func SnapshotWorkingTreeRef(ctx context.Context, repoRoot, refName, parentSHA, commitMsg string) (string, error) {
	treeSHA, err := SnapshotWorkingTreeTree(ctx, repoRoot, "")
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
	commitSHA, err := RunGit(ctx, repoRoot, gitEnv, commitArgs...)
	if err != nil {
		return "", err
	}
	if _, err := RunGit(ctx, repoRoot, nil, "update-ref", refName, commitSHA); err != nil {
		return "", err
	}
	return commitSHA, nil
}

// BuildReadableSlug converts free-form text (a task title or Ripple goal) into
// a concise, Git-safe ASCII kebab-case slug suitable for branch names.
func BuildReadableSlug(raw string, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 32
	}
	lower := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(lower, '\n'); idx >= 0 {
		lower = lower[:idx]
	}
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= maxLen {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	for strings.HasSuffix(s, ".lock") {
		s = strings.TrimRight(strings.TrimSuffix(s, ".lock"), "-.")
	}
	return s
}

func shortSuffix(id string, n int) string {
	seg := SanitizeSegment(id)
	for _, pfx := range []string{"tsk_", "rpl_", "task_", "ripple_"} {
		seg = strings.TrimPrefix(seg, pfx)
	}
	seg = strings.ToLower(seg)
	if len(seg) > n {
		seg = strings.TrimLeft(seg[len(seg)-n:], "._-")
	}
	if seg == "" {
		return "wt"
	}
	return seg
}

func branchExists(ctx context.Context, repoRoot, branch string) bool {
	_, err := RunGit(ctx, repoRoot, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

func ValidateBranchName(ctx context.Context, repoRoot, branch string) error {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return errors.New("branch name is empty")
	}
	if _, err := RunGit(ctx, repoRoot, nil, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid branch name %q: %w", branch, err)
	}
	return nil
}

type BranchNameOptions struct {
	TaskID         string
	ExplicitBranch string
	Title          string
	RippleID       string
	Alias          string
}

func ChooseTaskBranch(ctx context.Context, repoRoot string, opts BranchNameOptions) (string, error) {
	if explicit := strings.TrimSpace(opts.ExplicitBranch); explicit != "" {
		if err := ValidateBranchName(ctx, repoRoot, explicit); err != nil {
			return "", err
		}
		if branchExists(ctx, repoRoot, explicit) {
			return "", fmt.Errorf("branch %q already exists", explicit)
		}
		return explicit, nil
	}

	seg := SanitizeSegment(opts.TaskID)
	suffix := shortSuffix(opts.TaskID, 8)
	rippleID := strings.TrimSpace(opts.RippleID)
	alias := strings.TrimSpace(opts.Alias)
	if rippleID != "" && alias != "" {
		shortRipple := shortSuffix(rippleID, 8)
		sanitizedAlias := strings.ToLower(SanitizeSegment(alias))
		base := "pebble/" + shortRipple + "-" + sanitizedAlias
		if !branchExists(ctx, repoRoot, base) {
			return base, nil
		}
		withSuffix := base + "-" + suffix
		if !branchExists(ctx, repoRoot, withSuffix) {
			return withSuffix, nil
		}
	}

	if slug := BuildReadableSlug(opts.Title, 32); slug != "" && slug != "ripple" && slug != "task" {
		cand := "pebble/" + slug + "-" + suffix
		if !branchExists(ctx, repoRoot, cand) {
			return cand, nil
		}
	}
	base := "pebble/task-" + seg
	if !branchExists(ctx, repoRoot, base) {
		return base, nil
	}
	for i := 2; i <= 50; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !branchExists(ctx, repoRoot, cand) {
			return cand, nil
		}
	}
	return base, nil
}

func ChooseRippleTargetBranch(ctx context.Context, repoRoot, rippleID, titleOrGoal string) string {
	shortRipple := shortSuffix(rippleID, 8)
	slug := BuildReadableSlug(titleOrGoal, 32)
	var base string
	if slug != "" && slug != "ripple" {
		base = "pebble/" + slug + "-" + shortRipple
	} else {
		base = "pebble/ripple-" + shortRipple
	}
	if !branchExists(ctx, repoRoot, base) {
		return base
	}
	for i := 2; i <= 50; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !branchExists(ctx, repoRoot, cand) {
			return cand
		}
	}
	return base
}

func ResolveFromRef(ctx context.Context, repoRoot, fromRef, refNamespace string) (string, error) {
	ref := strings.TrimSpace(fromRef)
	if ref == "" {
		return "", nil
	}
	if err := project.ValidateRefName(ref); err != nil {
		return "", err
	}
	ns := strings.TrimRight(strings.TrimSpace(refNamespace), "/")
	if ns == "" {
		ns = project.DefaultRefNamespace
	}

	candidates := []string{ref}
	if strings.HasPrefix(ref, ns+"/") {
		mapped := project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, ns+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if ns != project.DefaultRefNamespace && strings.HasPrefix(ref, project.DefaultRefNamespace+"/") {
		mapped := project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, project.DefaultRefNamespace+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(ref, project.UpstreamRefsPrefix+"/") {
		mapped := project.LocalUpstreamTrackingBase + "/" + strings.TrimPrefix(ref, project.UpstreamRefsPrefix+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(ref, "pebble/") {
		candidates = append([]string{project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, "pebble/")}, candidates...)
	}
	if strings.HasPrefix(ref, "pebble-upstream/") {
		candidates = append([]string{project.LocalUpstreamTrackingBase + "/" + strings.TrimPrefix(ref, "pebble-upstream/")}, candidates...)
	}
	if strings.HasPrefix(ref, "upstream/") {
		branch := strings.TrimPrefix(ref, "upstream/")
		candidates = append([]string{
			project.LocalUpstreamTrackingBase + "/heads/" + branch,
			project.LocalUpstreamTrackingBase + "/" + branch,
		}, candidates...)
	}
	if !strings.HasPrefix(ref, "refs/") {
		if nodeSeg, branchSeg, ok := strings.Cut(ref, "/"); ok && nodeSeg != "" && branchSeg != "" {
			candidates = append([]string{
				project.LocalNodeTrackingBase + "/" + nodeSeg + "/heads/" + branchSeg,
				project.LocalNodeTrackingBase + "/" + nodeSeg + "/" + branchSeg,
			}, candidates...)
		}
		candidates = append(candidates,
			"refs/heads/"+ref,
			"refs/remotes/origin/"+ref,
			project.LocalUpstreamTrackingBase+"/heads/"+ref,
		)
	}

	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		if cand == "" || seen[cand] {
			continue
		}
		seen[cand] = true
		if sha, err := RunGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", cand+"^{commit}"); err == nil && strings.TrimSpace(sha) != "" {
			return strings.TrimSpace(sha), nil
		}
	}

	if !strings.HasPrefix(ref, "refs/") {
		if out, err := RunGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "for-each-ref", "--format=%(refname) %(objectname)", project.LocalNodeTrackingBase); err == nil {
			prefix := project.LocalNodeTrackingBase + "/"
			var matches []string
			for _, line := range strings.Split(out, "\n") {
				fields := strings.Fields(line)
				if len(fields) != 2 || !strings.HasPrefix(fields[0], prefix) {
					continue
				}
				rest := strings.TrimPrefix(fields[0], prefix)
				if _, sub, ok := strings.Cut(rest, "/"); ok && strings.HasPrefix(sub, "heads/") && strings.TrimPrefix(sub, "heads/") == ref {
					matches = append(matches, fields[1])
				}
			}
			sort.Strings(matches)
			if len(matches) == 1 || (len(matches) > 1 && matches[0] == matches[len(matches)-1]) {
				return matches[0], nil
			}
			if len(matches) > 1 {
				return "", &project.Error{
					Code:    project.ErrCodeInvalidRef,
					Message: fmt.Sprintf("fromRef %q is ambiguous across multiple nodes; specify <nodeId>/%s or full ref", ref, ref),
				}
			}
		}
	}

	return "", &project.Error{
		Code:    project.ErrCodeInvalidRef,
		Message: fmt.Sprintf("fromRef %q could not be resolved in %q", ref, repoRoot),
	}
}

func RunSetupCmd(ctx context.Context, wtPath, setupCmd string) error {
	if strings.TrimSpace(setupCmd) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	setupCtx, cancel := context.WithTimeout(ctx, SetupTimeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(setupCtx, "cmd", "/C", setupCmd)
	} else {
		cmd = exec.CommandContext(setupCtx, "sh", "-c", setupCmd)
	}
	cmd.Dir = wtPath
	cmd.Env = CleanGitEnv(nil)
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

func DeleteBranchForce(ctx context.Context, mainRepo, branch string) {
	mainRepo = strings.TrimSpace(mainRepo)
	branch = strings.TrimSpace(branch)
	if mainRepo == "" || branch == "" {
		return
	}
	if _, err := RunGit(ctx, mainRepo, nil, "branch", "-D", branch); err != nil {
		_, _ = RunGit(ctx, mainRepo, nil, "worktree", "prune")
		_, _ = RunGit(ctx, mainRepo, nil, "branch", "-D", branch)
	}
}

func DeleteTaskRefs(ctx context.Context, mainRepo, taskID, baseRef, checkpointRef string) {
	if strings.TrimSpace(mainRepo) == "" {
		return
	}
	if strings.HasPrefix(checkpointRef, "refs/pebble/") {
		_, _ = RunGit(ctx, mainRepo, nil, "update-ref", "-d", checkpointRef)
	}
	if taskID != "" {
		_, _ = RunGit(ctx, mainRepo, nil, "update-ref", "-d", CheckpointRefName(taskID))
		_, _ = RunGit(ctx, mainRepo, nil, "update-ref", "-d", BaseRefName(taskID))
		_, _ = RunGit(ctx, mainRepo, nil, "update-ref", "-d", LegacyDirtyBaseRefName(taskID))
	}
	if strings.HasPrefix(baseRef, "refs/pebble/") {
		_, _ = RunGit(ctx, mainRepo, nil, "update-ref", "-d", baseRef)
	}
}

func SafeRemoveManagedDir(stateDir, path string) error {
	clean := EvalCleanPath(path)
	if clean == "" {
		return nil
	}
	wtRoot := EvalCleanPath(filepath.Join(stateDir, "worktrees"))
	tmpRoot := EvalCleanPath(filepath.Join(stateDir, "task-dirs"))
	if !(IsPathWithinDir(wtRoot, clean) && clean != wtRoot) &&
		!(IsPathWithinDir(tmpRoot, clean) && clean != tmpRoot) {
		return fmt.Errorf("refusing to remove non-managed directory %q", path)
	}
	return os.RemoveAll(clean)
}

func EffectiveExecDir(wtPath, isolation, origWorkdir, fallback string) string {
	if strings.TrimSpace(wtPath) != "" {
		if isolation == IsolationWorktree && strings.TrimSpace(origWorkdir) != "" {
			if repoRoot, ok := RepoTopLevel(context.Background(), origWorkdir); ok {
				cleanWorkdir := EvalCleanPath(origWorkdir)
				if IsPathWithinDir(repoRoot, cleanWorkdir) {
					if rel, err := filepath.Rel(repoRoot, cleanWorkdir); err == nil && rel != "." && rel != "" {
						sub := filepath.Join(wtPath, rel)
						if IsPathWithinDir(wtPath, sub) {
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
		return wtPath
	}
	if strings.TrimSpace(origWorkdir) != "" {
		return origWorkdir
	}
	return fallback
}

type GitWorktreeEntry struct {
	Path      string
	HeadSHA   string
	BranchRef string
	Detached  bool
	Prunable  bool
}

func ParseWorktreeListPorcelain(out string) []GitWorktreeEntry {
	var entries []GitWorktreeEntry
	var cur *GitWorktreeEntry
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
			cur = &GitWorktreeEntry{Path: strings.TrimPrefix(line, "worktree ")}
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

func IsManagedWorktreePath(stateDir, wtPath string) bool {
	if strings.TrimSpace(stateDir) == "" || strings.TrimSpace(wtPath) == "" {
		return false
	}
	wtRoot := EvalCleanPath(filepath.Join(stateDir, "worktrees"))
	clean := EvalCleanPath(wtPath)
	return IsPathWithinDir(wtRoot, clean) && clean != wtRoot
}

func IsManagedTaskDirPath(stateDir, dirPath string) bool {
	if strings.TrimSpace(stateDir) == "" || strings.TrimSpace(dirPath) == "" {
		return false
	}
	tmpRoot := EvalCleanPath(filepath.Join(stateDir, "task-dirs"))
	clean := EvalCleanPath(dirPath)
	return IsPathWithinDir(tmpRoot, clean) && clean != tmpRoot
}

func IsManagedDirPath(stateDir, dirPath string) bool {
	return IsManagedWorktreePath(stateDir, dirPath) || IsManagedTaskDirPath(stateDir, dirPath)
}

func UniqueStrings(in []string) []string {
	var out []string
	for _, s := range in {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
