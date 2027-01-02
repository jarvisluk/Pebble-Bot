package worktree

import (
	"bot-hub/internal/project"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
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

	"github.com/jarvisluk/pebble-kit/procutil"
)

const EmptyGitTreeSHA, DiffTimeout, DefaultTimeout, CleanupTimeout, SetupTimeout, IsolationCurrent, IsolationWorktree, IsolationTempDir = "4b825dc642cb6eb9a060e54bf8d69288fbee4904", 30 * time.Second, 30 * time.Second, 15 * time.Second, 120 * time.Second, "current", "worktree", "temp_dir"

var MaxDiffBytes = 4 << 20
var ErrLandConflict = errors.New("worktree changes conflict with target workspace")

type Locker struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewLocker() *Locker { return &Locker{locks: make(map[string]*sync.Mutex)} }
func (l *Locker) Lock(paths ...string) func() {
	if l == nil {
		return func() {}
	}
	seen, keys := make(map[string]bool, len(paths)), make([]string, 0, len(paths))
	for _, p := range paths {
		clean := EvalCleanPath(p)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean], keys = true, append(keys, clean)
	}
	if len(keys) == 0 {
		return func() {}
	}
	sort.Strings(keys)
	l.mu.Lock()
	zzIf(l.locks == nil, func() { l.locks = make(map[string]*sync.Mutex) })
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
func hasSuffixFoldLock(s string) bool {
	return len(s) >= 5 && strings.EqualFold(s[len(s)-5:], ".lock")
}

func SanitizeSegment(id string) string {
	if len(id) > 0 && id[0] != '.' && id[0] != '-' && id[len(id)-1] != '.' && !hasSuffixFoldLock(id) {
		clean := true
		for i := 0; i < len(id); i++ {
			c := id[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
				clean = false
				break
			}
			if c == '.' && i+1 < len(id) && id[i+1] == '.' {
				clean = false
				break
			}
		}
		if clean {
			return id
		}
	}
	var b strings.Builder
	b.Grow(len(id))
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
	for hasSuffixFoldLock(s) {
		s = s[:len(s)-5]
	}
	s = strings.Trim(s, ".")
	s = strings.TrimLeft(s, "-")
	for hasSuffixFoldLock(s) {
		s = strings.TrimRight(s[:len(s)-5], ".")
	}
	return cmp.Or(s, "task")
}
func BaseRefName(taskID string) string { return "refs/pebble/base/" + SanitizeSegment(taskID) }
func LegacyDirtyBaseRefName(taskID string) string {
	return "refs/pebble/bases/" + SanitizeSegment(taskID)
}
func CheckpointRefName(taskID string) string {
	return "refs/pebble/checkpoints/" + SanitizeSegment(taskID)
}
func EvalCleanPath(p string) string {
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
func IsPathWithinDir(parent, child string) bool {
	pClean, cClean := EvalCleanPath(parent), EvalCleanPath(child)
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
	zzIf(parent == nil, func() { parent = context.Background() })
	return context.WithTimeout(context.WithoutCancel(parent), timeout)
}
func CleanGitEnv(extra []string) []string {
	osEnv := os.Environ()
	env := make([]string, 0, len(osEnv)+2+len(extra))
	for _, kv := range osEnv {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_PREFIX", "GIT_SUPER_PREFIX", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_EXTERNAL_DIFF", "GIT_DIFF_OPTS":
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
	zzIf(strings.TrimSpace(dir) != "", func() { fullArgs = append(fullArgs, "-C", dir) })
	fullArgs = append(fullArgs, args...)
	return fullArgs
}
func NewGitCmd(ctx context.Context, dir string, extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", BuildGitArgs(dir, args...)...)
	cmd.Env = CleanGitEnv(extraEnv)
	return cmd
}
func PebbleExcludePathspecs() []string {
	return []string{":(exclude).pebble", ":(exclude,glob)**/.pebble", ":(exclude,glob)**/.pebble/**", ":(exclude)opencode.json", ":(exclude,glob)**/opencode.json", ":(exclude).agents/mcp_config.json", ":(exclude,glob)**/.agents/mcp_config.json", ":(exclude).pi/mcp.json", ":(exclude,glob)**/.pi/mcp.json", ":(exclude)_shared", ":(exclude,glob)**/_shared", ":(exclude,glob)**/_shared/**", ":(exclude).agents/skills/pebble-setup", ":(exclude,glob)**/.agents/skills/pebble-setup", ":(exclude,glob)**/.agents/skills/pebble-setup/**", ":(exclude).claude/skills/pebble-setup", ":(exclude,glob)**/.claude/skills/pebble-setup", ":(exclude,glob)**/.claude/skills/pebble-setup/**", ":(exclude).agents/skills/pebble-ripple", ":(exclude,glob)**/.agents/skills/pebble-ripple", ":(exclude,glob)**/.agents/skills/pebble-ripple/**", ":(exclude).claude/skills/pebble-ripple", ":(exclude,glob)**/.claude/skills/pebble-ripple", ":(exclude,glob)**/.claude/skills/pebble-ripple/**", ":(exclude).agents/rules/pebble.md", ":(exclude,glob)**/.agents/rules/pebble.md", ":(exclude).agents/rules/bot-hub.md", ":(exclude,glob)**/.agents/rules/bot-hub.md", ":(exclude).agents/rules/user-prefs.md", ":(exclude,glob)**/.agents/rules/user-prefs.md"}
}
func isLowerASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			return false
		}
	}
	return true
}

func IsPebbleExcludedPath(rel string) bool {
	p := strings.TrimSpace(rel)
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	p = strings.TrimPrefix(p, "./")
	if p = strings.TrimSuffix(p, "/"); p == "" {
		return false
	}
	lower := p
	if !isLowerASCII(p) {
		lower = strings.ToLower(p)
	}
	// Single pass over '/' segments without allocating a []string slice.
	lastSeg := lower
	for start := 0; start < len(lower); {
		end := strings.IndexByte(lower[start:], '/')
		var seg string
		if end < 0 {
			seg = lower[start:]
			lastSeg = seg
			start = len(lower)
		} else {
			seg = lower[start : start+end]
			start += end + 1
		}
		if seg == ".pebble" || seg == "_shared" {
			return true
		}
	}
	if lastSeg == "opencode.json" {
		return true
	}
	if strings.HasSuffix(lower, ".agents/mcp_config.json") && (len(lower) == len(".agents/mcp_config.json") || lower[len(lower)-len(".agents/mcp_config.json")-1] == '/') {
		return true
	}
	if strings.HasSuffix(lower, ".pi/mcp.json") && (len(lower) == len(".pi/mcp.json") || lower[len(lower)-len(".pi/mcp.json")-1] == '/') {
		return true
	}
	for _, ruleSuffix := range [3]string{".agents/rules/pebble.md", ".agents/rules/bot-hub.md", ".agents/rules/user-prefs.md"} {
		if strings.HasSuffix(lower, ruleSuffix) && (len(lower) == len(ruleSuffix) || lower[len(lower)-len(ruleSuffix)-1] == '/') {
			return true
		}
	}
	if strings.Contains(lower, "pebble-") {
		for _, dirMarker := range [4]string{".agents/skills/pebble-setup", ".claude/skills/pebble-setup", ".agents/skills/pebble-ripple", ".claude/skills/pebble-ripple"} {
			if idx := strings.Index(lower, dirMarker); idx >= 0 {
				if (idx == 0 || lower[idx-1] == '/') && (idx+len(dirMarker) == len(lower) || lower[idx+len(dirMarker)] == '/') {
					return true
				}
			}
		}
	}
	return false
}
func DeterministicGitDiffArgs(extra ...string) []string {
	base := []string{"diff", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "--submodule=short", "--no-renames"}
	return append(base, extra...)
}
func RunGit(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	return runGitWithStdin(ctx, dir, extraEnv, "", args...)
}
func runGitWithStdin(ctx context.Context, dir string, extraEnv []string, stdinData string, args ...string) (string, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	cmd := NewGitCmd(ctx, dir, extraEnv, args...)
	if stdinData != "" {
		cmd.Stdin = strings.NewReader(stdinData)
	}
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
func RunGitRaw(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, out := NewGitCmd(runCtx, dir, extraEnv, args...), &boundedWriter{limit: maxBytes, onExceed: cancel}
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

const (
	gitRootCacheTTL        = 10 * time.Second
	maxGitRootCacheEntries = 256
)

type gitRootCacheEntry struct {
	root    string
	gitPath string
	at      time.Time
}

type gitRootCall struct {
	wg   sync.WaitGroup
	root string
	ok   bool
}

var (
	gitTopLevelMu       sync.Mutex
	gitTopLevelCache    = make(map[string]gitRootCacheEntry)
	gitTopLevelInFlight = make(map[string]*gitRootCall)

	gitMainRootMu       sync.Mutex
	gitMainRootCache    = make(map[string]gitRootCacheEntry)
	gitMainRootInFlight = make(map[string]*gitRootCall)
)

func gitCacheLookup(mu *sync.Mutex, cache map[string]gitRootCacheEntry, key string) (string, bool) {
	mu.Lock()
	ent, ok := cache[key]
	mu.Unlock()
	if !ok || time.Since(ent.at) >= gitRootCacheTTL {
		return "", false
	}
	if ent.gitPath != "" {
		if _, err := os.Stat(ent.gitPath); err != nil {
			mu.Lock()
			delete(cache, key)
			mu.Unlock()
			return "", false
		}
	}
	return ent.root, true
}

func gitCacheStore(mu *sync.Mutex, cache map[string]gitRootCacheEntry, key, root, gitPath string) {
	now := time.Now()
	mu.Lock()
	if len(cache) >= maxGitRootCacheEntries {
		for k, v := range cache {
			if now.Sub(v.at) >= gitRootCacheTTL {
				delete(cache, k)
			}
		}
		if len(cache) >= maxGitRootCacheEntries {
			clear(cache)
		}
	}
	cache[key] = gitRootCacheEntry{root: root, gitPath: gitPath, at: now}
	mu.Unlock()
}

func resolveGitDirFast(dir string) (topLevel, gitDir, commonDir string, ok bool) {
	cur := EvalCleanPath(dir)
	if cur == "" {
		return "", "", "", false
	}
	for {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Stat(dotGit)
		if err == nil {
			if info.IsDir() {
				if _, herr := os.Stat(filepath.Join(dotGit, "HEAD")); herr == nil {
					return cur, dotGit, dotGit, true
				}
			} else if info.Mode().IsRegular() && info.Size() <= 4096 {
				raw, rerr := os.ReadFile(dotGit)
				if rerr == nil {
					line := strings.TrimSpace(string(raw))
					if strings.HasPrefix(line, "gitdir:") {
						target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
						if target != "" {
							if !filepath.IsAbs(target) {
								target = filepath.Join(cur, target)
							}
							resolvedGitDir := EvalCleanPath(target)
							if _, herr := os.Stat(filepath.Join(resolvedGitDir, "HEAD")); herr == nil {
								resolvedCommon := resolvedGitDir
								if cdRaw, cdErr := os.ReadFile(filepath.Join(resolvedGitDir, "commondir")); cdErr == nil {
									if cdLine := strings.TrimSpace(string(cdRaw)); cdLine != "" {
										if !filepath.IsAbs(cdLine) {
											cdLine = filepath.Join(resolvedGitDir, cdLine)
										}
										resolvedCommon = EvalCleanPath(cdLine)
									}
								}
								return cur, resolvedGitDir, resolvedCommon, true
							}
						}
					}
				}
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", "", false
		}
		cur = parent
	}
}

func RepoTopLevel(ctx context.Context, dir string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	key := EvalCleanPath(dir)
	if cached, ok := gitCacheLookup(&gitTopLevelMu, gitTopLevelCache, key); ok {
		return cached, true
	}
	if top, _, commonDir, ok := resolveGitDirFast(key); ok {
		gitCacheStore(&gitTopLevelMu, gitTopLevelCache, key, top, filepath.Join(top, ".git"))
		mainRoot := commonDir
		if filepath.Base(commonDir) == ".git" {
			mainRoot = filepath.Dir(commonDir)
		}
		gitCacheStore(&gitMainRootMu, gitMainRootCache, key, mainRoot, commonDir)
		return top, true
	}
	gitTopLevelMu.Lock()
	if call, ok := gitTopLevelInFlight[key]; ok {
		gitTopLevelMu.Unlock()
		call.wg.Wait()
		return call.root, call.ok
	}
	call := &gitRootCall{}
	call.wg.Add(1)
	gitTopLevelInFlight[key] = call
	gitTopLevelMu.Unlock()

	top, err := RunGit(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err == nil && strings.TrimSpace(top) != "" {
		cleanTop := EvalCleanPath(top)
		call.root, call.ok = cleanTop, true
		gitCacheStore(&gitTopLevelMu, gitTopLevelCache, key, cleanTop, filepath.Join(cleanTop, ".git"))
	}

	gitTopLevelMu.Lock()
	delete(gitTopLevelInFlight, key)
	gitTopLevelMu.Unlock()
	call.wg.Done()
	return call.root, call.ok
}
func MainRepoRoot(ctx context.Context, dir string) (string, bool) {
	if strings.TrimSpace(dir) == "" {
		return "", false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", false
	}
	key := EvalCleanPath(dir)
	if cached, ok := gitCacheLookup(&gitMainRootMu, gitMainRootCache, key); ok {
		return cached, true
	}
	if top, _, commonDir, ok := resolveGitDirFast(key); ok {
		root := commonDir
		if filepath.Base(commonDir) == ".git" {
			root = filepath.Dir(commonDir)
		}
		gitCacheStore(&gitMainRootMu, gitMainRootCache, key, root, commonDir)
		gitCacheStore(&gitTopLevelMu, gitTopLevelCache, key, top, filepath.Join(top, ".git"))
		return root, true
	}
	gitMainRootMu.Lock()
	if call, ok := gitMainRootInFlight[key]; ok {
		gitMainRootMu.Unlock()
		call.wg.Wait()
		return call.root, call.ok
	}
	call := &gitRootCall{}
	call.wg.Add(1)
	gitMainRootInFlight[key] = call
	gitMainRootMu.Unlock()

	if commonDir, err := RunGit(ctx, dir, nil, "rev-parse", "--git-common-dir"); err == nil && strings.TrimSpace(commonDir) != "" {
		zzIf(!filepath.IsAbs(commonDir), func() { commonDir = filepath.Join(dir, commonDir) })
		commonDir = EvalCleanPath(commonDir)
		root := commonDir
		if filepath.Base(commonDir) == ".git" {
			root = filepath.Dir(commonDir)
		}
		call.root, call.ok = root, true
		gitCacheStore(&gitMainRootMu, gitMainRootCache, key, root, commonDir)
	} else if top, ok := RepoTopLevel(ctx, dir); ok {
		call.root, call.ok = top, true
		gitCacheStore(&gitMainRootMu, gitMainRootCache, key, top, filepath.Join(top, ".git"))
	}

	gitMainRootMu.Lock()
	delete(gitMainRootInFlight, key)
	gitMainRootMu.Unlock()
	call.wg.Done()
	return call.root, call.ok
}
func SnapshotWorkingTreeTree(ctx context.Context, repoRoot, readTreeRef string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "pebble-tree-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	idxPath := filepath.Join(tmpDir, "index")
	gitEnv := []string{"GIT_INDEX_FILE=" + idxPath}
	baseRef := strings.TrimSpace(readTreeRef)
	if baseRef != "" {
		if _, err := RunGit(ctx, repoRoot, gitEnv, "read-tree", baseRef); err != nil {
			return "", err
		}
	} else if headSHA, headErr := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); headErr == nil && headSHA != "" {
		baseRef = strings.TrimSpace(headSHA)
		if _, err := RunGit(ctx, repoRoot, gitEnv, "read-tree", baseRef); err != nil {
			return "", err
		}
	}
	addArgs := append(append([]string{"add", "-A", "--", "."}, PebbleExcludePathspecs()...), project.BuildArtifactExcludePathspecs()...)
	if _, err := RunGit(ctx, repoRoot, gitEnv, addArgs...); err != nil {
		return "", err
	}
	unstageExcludedSnapshotPaths(ctx, repoRoot, gitEnv, baseRef, project.DefaultMaxCheckpointBinaryBytes)
	return RunGit(ctx, repoRoot, gitEnv, "write-tree")
}

func unstageExcludedSnapshotPaths(ctx context.Context, repoRoot string, gitEnv []string, baseRef string, maxBinaryBytes int64) {
	var listArgs []string
	if strings.TrimSpace(baseRef) != "" {
		listArgs = []string{"diff", "--cached", "--name-only", "-z", strings.TrimSpace(baseRef)}
	} else {
		listArgs = []string{"ls-files", "-z"}
	}
	rawOut, _, err := RunGitRaw(ctx, repoRoot, gitEnv, 4<<20, listArgs...)
	if err != nil || len(rawOut) == 0 {
		return
	}
	var blocked []string
	for _, raw := range bytes.Split(rawOut, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		rel := string(raw)
		fullPath := filepath.Join(repoRoot, filepath.FromSlash(rel))
		if skip, _ := project.ShouldSkipCheckpointFile(rel, fullPath, maxBinaryBytes); skip {
			blocked = append(blocked, rel)
		}
	}
	if len(blocked) == 0 {
		return
	}
	const batchSize = 100
	for i := 0; i < len(blocked); i += batchSize {
		end := min(i+batchSize, len(blocked))
		if strings.TrimSpace(baseRef) != "" {
			args := append([]string{"reset", "-q", strings.TrimSpace(baseRef), "--"}, blocked[i:end]...)
			_, _ = RunGit(ctx, repoRoot, gitEnv, args...)
		} else {
			args := append([]string{"rm", "--cached", "--ignore-unmatch", "-q", "--"}, blocked[i:end]...)
			_, _ = RunGit(ctx, repoRoot, gitEnv, args...)
		}
	}
	sample := blocked
	if len(sample) > 5 {
		sample = sample[:5]
	}
	log.Printf("[checkpoint] skipped %d build artifact/oversized binary file(s) in %s: %s", len(blocked), repoRoot, strings.Join(sample, ", "))
}
func SnapshotWorkingTreeRef(ctx context.Context, repoRoot, refName, parentSHA, commitMsg string) (string, error) {
	treeSHA, err := SnapshotWorkingTreeTree(ctx, repoRoot, "")
	if err != nil {
		return "", err
	}
	gitEnv, commitArgs := []string{"GIT_AUTHOR_NAME=Pebble", "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_NAME=Pebble", "GIT_COMMITTER_EMAIL=pebble@local"}, []string{"commit-tree", treeSHA, "-m", commitMsg}
	zzIf(strings.TrimSpace(parentSHA) != "", func() { commitArgs = append(commitArgs, "-p", strings.TrimSpace(parentSHA)) })
	commitSHA, err := RunGit(ctx, repoRoot, gitEnv, commitArgs...)
	if err != nil {
		return "", err
	}
	if _, err := RunGit(ctx, repoRoot, nil, "update-ref", refName, commitSHA); err != nil {
		return "", err
	}
	return commitSHA, nil
}
func BuildReadableSlug(raw string, maxLen int) string {
	zzIf(maxLen <= 0, func() { maxLen = 32 })
	line := strings.TrimSpace(raw)
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	var b strings.Builder
	b.Grow(min(len(line), maxLen))
	prevDash := false
	for _, r := range line {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteByte(byte(r))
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
	zzIf(len(seg) > n, func() { seg = strings.TrimLeft(seg[len(seg)-n:], "._-") })
	return cmp.Or(seg, "wt")
}
func branchExists(ctx context.Context, repoRoot, branch string) bool {
	_, err := RunGit(ctx, repoRoot, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}
func ValidateBranchName(ctx context.Context, repoRoot, branch string) error {
	if branch = strings.TrimSpace(branch); branch == "" {
		return errors.New("branch name is empty")
	}
	if _, err := RunGit(ctx, repoRoot, nil, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid branch name %q: %w", branch, err)
	}
	return nil
}

type BranchNameOptions struct {
	TaskID, ExplicitBranch, Title, RippleID, Alias string
}

func listPebbleBranches(ctx context.Context, repoRoot string) (map[string]struct{}, bool) {
	out, err := RunGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "for-each-ref", "--format=%(refname:short)", "refs/heads/pebble")
	if err != nil {
		return nil, false
	}
	set := make(map[string]struct{}, 16)
	for len(out) > 0 {
		line := out
		if idx := strings.IndexByte(out, '\n'); idx >= 0 {
			line, out = out[:idx], out[idx+1:]
		} else {
			out = ""
		}
		if line = strings.TrimSpace(line); line != "" {
			set[line] = struct{}{}
		}
	}
	return set, true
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
	existing, haveSet := listPebbleBranches(ctx, repoRoot)
	exists := func(cand string) bool {
		if haveSet {
			_, ok := existing[cand]
			return ok
		}
		return branchExists(ctx, repoRoot, cand)
	}
	seg, suffix, rippleID, alias := SanitizeSegment(opts.TaskID), shortSuffix(opts.TaskID, 8), strings.TrimSpace(opts.RippleID), strings.TrimSpace(opts.Alias)
	if rippleID != "" && alias != "" {
		shortRipple, sanitizedAlias := shortSuffix(rippleID, 8), strings.ToLower(SanitizeSegment(alias))
		base := "pebble/" + shortRipple + "-" + sanitizedAlias
		if !exists(base) {
			return base, nil
		}
		if withSuffix := base + "-" + suffix; !exists(withSuffix) {
			return withSuffix, nil
		}
	}
	if slug := BuildReadableSlug(opts.Title, 32); slug != "" && slug != "ripple" && slug != "task" {
		if cand := "pebble/" + slug + "-" + suffix; !exists(cand) {
			return cand, nil
		}
	}
	base := "pebble/task-" + seg
	if !exists(base) {
		return base, nil
	}
	for i := 2; i <= 50; i++ {
		if cand := fmt.Sprintf("%s-%d", base, i); !exists(cand) {
			return cand, nil
		}
	}
	return base, nil
}
func ChooseRippleTargetBranch(ctx context.Context, repoRoot, rippleID, titleOrGoal string) string {
	shortRipple, slug := shortSuffix(rippleID, 8), BuildReadableSlug(titleOrGoal, 32)
	var base string
	if slug != "" && slug != "ripple" {
		base = "pebble/" + slug + "-" + shortRipple
	} else {
		base = "pebble/ripple-" + shortRipple
	}
	existing, haveSet := listPebbleBranches(ctx, repoRoot)
	exists := func(cand string) bool {
		if haveSet {
			_, ok := existing[cand]
			return ok
		}
		return branchExists(ctx, repoRoot, cand)
	}
	if !exists(base) {
		return base
	}
	for i := 2; i <= 50; i++ {
		if cand := fmt.Sprintf("%s-%d", base, i); !exists(cand) {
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
	ns = cmp.Or(ns, project.DefaultRefNamespace)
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
		candidates = append([]string{project.LocalUpstreamTrackingBase + "/heads/" + branch, project.LocalUpstreamTrackingBase + "/" + branch}, candidates...)
	}
	if !strings.HasPrefix(ref, "refs/") {
		if nodeSeg, branchSeg, ok := strings.Cut(ref, "/"); ok && nodeSeg != "" && branchSeg != "" {
			candidates = append([]string{project.LocalNodeTrackingBase + "/" + nodeSeg + "/heads/" + branchSeg, project.LocalNodeTrackingBase + "/" + nodeSeg + "/" + branchSeg}, candidates...)
		}
		candidates = append(candidates, "refs/heads/"+ref, "refs/remotes/origin/"+ref, project.LocalUpstreamTrackingBase+"/heads/"+ref)
	}
	seen := make(map[string]bool, len(candidates))
	uniqCands := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		if cand == "" || seen[cand] {
			continue
		}
		seen[cand] = true
		uniqCands = append(uniqCands, cand)
	}
	if len(uniqCands) == 1 {
		if sha, err := RunGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", uniqCands[0]+"^{commit}"); err == nil && strings.TrimSpace(sha) != "" {
			return strings.TrimSpace(sha), nil
		}
	} else if len(uniqCands) > 1 {
		var stdinBuf strings.Builder
		for _, cand := range uniqCands {
			stdinBuf.WriteString(cand)
			stdinBuf.WriteString("^{commit}\n")
		}
		if out, err := runGitWithStdin(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, stdinBuf.String(), "cat-file", "--batch-check=%(objecttype) %(objectname)"); err == nil {
			for len(out) > 0 {
				line := out
				if idx := strings.IndexByte(out, '\n'); idx >= 0 {
					line, out = out[:idx], out[idx+1:]
				} else {
					out = ""
				}
				if strings.HasPrefix(line, "commit ") {
					if sha := strings.TrimSpace(line[len("commit "):]); sha != "" {
						return sha, nil
					}
				}
			}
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
				return "", &project.Error{Code: project.ErrCodeInvalidRef, Message: fmt.Sprintf("fromRef %q is ambiguous across multiple nodes; specify <nodeId>/%s or full ref", ref, ref)}
			}
		}
	}
	return "", &project.Error{Code: project.ErrCodeInvalidRef, Message: fmt.Sprintf("fromRef %q could not be resolved in %q", ref, repoRoot)}
}
func RunSetupCmd(ctx context.Context, wtPath, setupCmd string) error {
	if strings.TrimSpace(setupCmd) == "" {
		return nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	setupCtx, cancel := context.WithTimeout(ctx, SetupTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(setupCtx, "cmd", "/C", setupCmd)
		procutil.HideWindowNoConsole(cmd)
	} else {
		cmd = exec.CommandContext(setupCtx, "sh", "-c", setupCmd)
	}
	cmd.Dir = wtPath
	cmd.Env = CleanGitEnv(nil)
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
func DeleteBranchForce(ctx context.Context, mainRepo, branch string) {
	mainRepo, branch = strings.TrimSpace(mainRepo), strings.TrimSpace(branch)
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
	refs := make([]string, 0, 5)
	seen := make(map[string]struct{}, 5)
	addRef := func(r string) {
		if r == "" {
			return
		}
		if _, dup := seen[r]; dup {
			return
		}
		seen[r] = struct{}{}
		refs = append(refs, r)
	}
	if strings.HasPrefix(checkpointRef, "refs/pebble/") {
		addRef(checkpointRef)
	}
	if taskID != "" {
		addRef(CheckpointRefName(taskID))
		addRef(BaseRefName(taskID))
		addRef(LegacyDirtyBaseRefName(taskID))
	}
	if strings.HasPrefix(baseRef, "refs/pebble/") {
		addRef(baseRef)
	}
	if len(refs) == 0 {
		return
	}
	var stdinBuf strings.Builder
	for _, r := range refs {
		stdinBuf.WriteString("delete ")
		stdinBuf.WriteString(r)
		stdinBuf.WriteByte('\n')
	}
	if _, err := runGitWithStdin(ctx, mainRepo, nil, stdinBuf.String(), "update-ref", "--stdin"); err != nil {
		for _, r := range refs {
			_, _ = RunGit(ctx, mainRepo, nil, "update-ref", "-d", r)
		}
	}
}
func SafeRemoveManagedDir(stateDir, path string) error {
	clean := EvalCleanPath(path)
	if clean == "" {
		return nil
	}
	wtRoot := EvalCleanPath(filepath.Join(stateDir, "worktrees"))
	if tmpRoot := EvalCleanPath(filepath.Join(stateDir, "task-dirs")); !(IsPathWithinDir(wtRoot, clean) && clean != wtRoot) && !(IsPathWithinDir(tmpRoot, clean) && clean != tmpRoot) {
		return fmt.Errorf("refusing to remove non-managed directory %q", path)
	}
	return os.RemoveAll(clean)
}
func EffectiveExecDir(wtPath, isolation, origWorkdir, fallback string) string {
	if strings.TrimSpace(wtPath) != "" {
		if isolation == IsolationWorktree && strings.TrimSpace(origWorkdir) != "" {
			if repoRoot, ok := RepoTopLevel(context.Background(), origWorkdir); ok {
				if cleanWorkdir := EvalCleanPath(origWorkdir); IsPathWithinDir(repoRoot, cleanWorkdir) {
					if rel, err := filepath.Rel(repoRoot, cleanWorkdir); err == nil && rel != "." && rel != "" {
						if sub := filepath.Join(wtPath, rel); IsPathWithinDir(wtPath, sub) {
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
	return zzPick(strings.TrimSpace(origWorkdir) != "", origWorkdir, fallback)
}

type GitWorktreeEntry struct {
	Path, HeadSHA, BranchRef string
	Detached, Prunable       bool
}

func ParseWorktreeListPorcelain(out string) []GitWorktreeEntry {
	var entries []GitWorktreeEntry
	var cur *GitWorktreeEntry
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
	wtRoot, clean := EvalCleanPath(filepath.Join(stateDir, "worktrees")), EvalCleanPath(wtPath)
	return IsPathWithinDir(wtRoot, clean) && clean != wtRoot
}
func IsManagedTaskDirPath(stateDir, dirPath string) bool {
	if strings.TrimSpace(stateDir) == "" || strings.TrimSpace(dirPath) == "" {
		return false
	}
	tmpRoot, clean := EvalCleanPath(filepath.Join(stateDir, "task-dirs")), EvalCleanPath(dirPath)
	return IsPathWithinDir(tmpRoot, clean) && clean != tmpRoot
}
func IsManagedDirPath(stateDir, dirPath string) bool {
	return IsManagedWorktreePath(stateDir, dirPath) || IsManagedTaskDirPath(stateDir, dirPath)
}
func UniqueStrings(in []string) []string {
	var out []string
	for _, s := range in {
		zzIf(s != "" && !slices.Contains(out, s), func() { out = append(out, s) })
	}
	return out
}
