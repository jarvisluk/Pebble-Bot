package project

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

// DefaultGitCrashLockThreshold is the minimum age a Git lock file without a
// live owning process must reach before Pebble treats it as a stale crash lock
// eligible for controlled cleanup.
const DefaultGitCrashLockThreshold = 5 * time.Minute

// GitLockInfo describes a single Git lock file discovered in a repository or
// any of its linked worktrees.
type GitLockInfo struct {
	Path         string        `json:"path"`
	RelPath      string        `json:"relPath"`
	Kind         string        `json:"kind"`
	WorktreeName string        `json:"worktreeName,omitempty"`
	ModTime      time.Time     `json:"modTime"`
	Age          time.Duration `json:"age"`
	LiveHolder   bool          `json:"liveHolder"`
	HolderPIDs   []int         `json:"holderPids,omitempty"`
	StaleCrash   bool          `json:"staleCrash"`
}

// GitLockReport summarizes lock files found across a Git repository and its
// linked worktrees.
type GitLockReport struct {
	RepoRoot        string        `json:"repoRoot,omitempty"`
	GitDir          string        `json:"gitDir,omitempty"`
	CommonDir       string        `json:"commonDir,omitempty"`
	Locks           []GitLockInfo `json:"locks,omitempty"`
	StaleCrashLocks []GitLockInfo `json:"staleCrashLocks,omitempty"`
	ActiveLocks     []GitLockInfo `json:"activeLocks,omitempty"`
}

// GitLockCheckOptions tunes Git crash lock detection and controlled cleanup.
type GitLockCheckOptions struct {
	StaleThreshold  time.Duration
	Now             func() time.Time
	LiveHolderCheck func(ctx context.Context, lockPath string) (bool, []int)
}

func (o GitLockCheckOptions) effectiveThreshold() time.Duration {
	if o.StaleThreshold > 0 {
		return o.StaleThreshold
	}
	return DefaultGitCrashLockThreshold
}

func (o GitLockCheckOptions) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

type lockCandidate struct {
	path         string
	relPath      string
	kind         string
	worktreeName string
}

// DetectGitCrashLocks inspects a Git repository (or worktree) and its linked
// worktrees for residual Git lock files such as index.lock, HEAD.lock,
// config.lock, packed-refs.lock, refs/**/*.lock, and worktrees/*/index.lock.
// It distinguishes live locks held by active processes from stale crash locks.
func DetectGitCrashLocks(ctx context.Context, dir string, opts GitLockCheckOptions) (*GitLockReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return nil, newError(ErrCodeInvalidConfig, "directory path is required", nil)
	}
	gitDir, commonDir, ok := resolveGitDirsFast(cleanDir)
	repoRoot := ""
	if ok {
		if root, _, _, inside, fastOK := resolveWorktreeFast(cleanDir); fastOK && inside {
			repoRoot = root
		}
	} else {
		out, err := runGitReadOnly(ctx, cleanDir, "rev-parse", "--git-dir", "--git-common-dir")
		if err != nil {
			return &GitLockReport{}, nil
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) < 2 {
			return &GitLockReport{}, nil
		}
		gitDir = resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[0]))
		commonDir = resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[1]))
		if top, terr := runGitReadOnly(ctx, cleanDir, "rev-parse", "--show-toplevel"); terr == nil {
			repoRoot = evalCleanPath(strings.TrimSpace(top))
		}
	}
	if gitDir == "" && commonDir == "" {
		return &GitLockReport{}, nil
	}
	if commonDir == "" {
		commonDir = gitDir
	}
	if gitDir == "" {
		gitDir = commonDir
	}

	report := &GitLockReport{
		RepoRoot:  repoRoot,
		GitDir:    gitDir,
		CommonDir: commonDir,
	}
	candidates := collectGitLockCandidates(gitDir, commonDir)
	if len(candidates) == 0 {
		return report, nil
	}

	now := opts.now()
	threshold := opts.effectiveThreshold()
	checkHolder := opts.LiveHolderCheck
	if checkHolder == nil {
		checkHolder = hasLiveLockHolder
	}

	for _, cand := range candidates {
		info, err := os.Stat(cand.path)
		if err != nil || info.IsDir() {
			continue
		}
		age := now.Sub(info.ModTime())
		if age < 0 {
			age = 0
		}
		live, pids := checkHolder(ctx, cand.path)
		entry := GitLockInfo{
			Path:         cand.path,
			RelPath:      cand.relPath,
			Kind:         cand.kind,
			WorktreeName: cand.worktreeName,
			ModTime:      info.ModTime().UTC(),
			Age:          age,
			LiveHolder:   live,
			HolderPIDs:   pids,
			StaleCrash:   !live && age >= threshold,
		}
		report.Locks = append(report.Locks, entry)
		if entry.StaleCrash {
			report.StaleCrashLocks = append(report.StaleCrashLocks, entry)
		} else {
			report.ActiveLocks = append(report.ActiveLocks, entry)
		}
	}
	return report, nil
}

// CleanStaleGitCrashLocks removes ONLY verified stale crash lock files (older
// than StaleThreshold and with no live process holding the file). Fresh locks
// and live-held locks are never removed.
func CleanStaleGitCrashLocks(ctx context.Context, dir string, opts GitLockCheckOptions) ([]GitLockInfo, *GitLockReport, error) {
	report, err := DetectGitCrashLocks(ctx, dir, opts)
	if err != nil || report == nil || len(report.StaleCrashLocks) == 0 {
		return nil, report, err
	}
	checkHolder := opts.LiveHolderCheck
	if checkHolder == nil {
		checkHolder = hasLiveLockHolder
	}
	threshold := opts.effectiveThreshold()
	now := opts.now()
	var cleaned []GitLockInfo
	for _, lock := range report.StaleCrashLocks {
		// Re-stat and re-verify holder immediately before unlink to avoid TOCTOU races.
		st, statErr := os.Stat(lock.Path)
		if statErr != nil || st.IsDir() {
			continue
		}
		if !st.ModTime().UTC().Equal(lock.ModTime) {
			continue
		}
		if now.Sub(st.ModTime()) < threshold {
			continue
		}
		if live, _ := checkHolder(ctx, lock.Path); live {
			continue
		}
		if rmErr := os.Remove(lock.Path); rmErr == nil {
			cleaned = append(cleaned, lock)
		}
	}
	return cleaned, report, nil
}

func collectGitLockCandidates(gitDir, commonDir string) []lockCandidate {
	seen := make(map[string]struct{})
	var out []lockCandidate
	add := func(fullPath, relPath, kind, wtName string) {
		clean := evalCleanPath(fullPath)
		if clean == "" {
			clean = filepath.Clean(fullPath)
		}
		if _, dup := seen[clean]; dup {
			return
		}
		seen[clean] = struct{}{}
		out = append(out, lockCandidate{
			path:         clean,
			relPath:      relPath,
			kind:         kind,
			worktreeName: wtName,
		})
	}

	// Primary gitDir locks (may be a linked worktree gitdir or the main .git dir).
	gitDirLocks := [][2]string{
		{"index.lock", "index_lock"},
		{"HEAD.lock", "head_lock"},
		{"MERGE_HEAD.lock", "merge_head_lock"},
		{"CHERRY_PICK_HEAD.lock", "cherry_pick_head_lock"},
		{"REVERT_HEAD.lock", "revert_head_lock"},
		{"BISECT_LOG.lock", "bisect_log_lock"},
	}
	for _, item := range gitDirLocks {
		p := filepath.Join(gitDir, item[0])
		if _, err := os.Stat(p); err == nil {
			add(p, item[0], item[1], "")
		}
	}

	// Common dir locks (shared across main repo + linked worktrees).
	commonLocks := [][2]string{
		{"index.lock", "index_lock"},
		{"HEAD.lock", "head_lock"},
		{"config.lock", "config_lock"},
		{"packed-refs.lock", "packed_refs_lock"},
		{"shallow.lock", "shallow_lock"},
	}
	for _, item := range commonLocks {
		p := filepath.Join(commonDir, item[0])
		if _, err := os.Stat(p); err == nil {
			add(p, item[0], item[1], "")
		}
	}

	// Linked worktree admin directories under <commonDir>/worktrees/<name>/*.lock.
	wtAdminRoot := filepath.Join(commonDir, "worktrees")
	if entries, err := os.ReadDir(wtAdminRoot); err == nil {
		for _, de := range entries {
			if !de.IsDir() {
				continue
			}
			wtName := de.Name()
			wtDir := filepath.Join(wtAdminRoot, wtName)
			wtLocks := [][2]string{
				{"index.lock", "worktree_index_lock"},
				{"HEAD.lock", "worktree_head_lock"},
				{"gitdir.lock", "worktree_gitdir_lock"},
				{"commondir.lock", "worktree_commondir_lock"},
			}
			for _, item := range wtLocks {
				p := filepath.Join(wtDir, item[0])
				if _, err := os.Stat(p); err == nil {
					add(p, filepath.ToSlash(filepath.Join("worktrees", wtName, item[0])), item[1], wtName)
				}
			}
		}
	}

	// Ref locks under <commonDir>/refs/**/*.lock (bounded walk).
	refsRoot := filepath.Join(commonDir, "refs")
	if st, err := os.Stat(refsRoot); err == nil && st.IsDir() {
		visited := 0
		const maxVisited = 2000
		_ = filepath.WalkDir(refsRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			visited++
			if visited > maxVisited {
				return fs.SkipAll
			}
			if d.IsDir() {
				rel, _ := filepath.Rel(refsRoot, path)
				if rel != "." && strings.Count(rel, string(filepath.Separator)) >= 8 {
					return fs.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(d.Name(), ".lock") {
				rel, err := filepath.Rel(commonDir, path)
				if err != nil {
					rel = d.Name()
				}
				add(path, filepath.ToSlash(rel), "ref_lock", "")
			}
			return nil
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].relPath < out[j].relPath })
	return out
}

// hasLiveLockHolder returns (true, pids) if an active OS process currently has
// lockPath open. On failure to inspect processes safely, it fails closed
// (returns true) so Pebble never deletes an active lock.
func hasLiveLockHolder(ctx context.Context, lockPath string) (bool, []int) {
	target := evalCleanPath(lockPath)
	if target == "" {
		target = filepath.Clean(lockPath)
	}
	if runtime.GOOS == "linux" {
		if live, pids, ok := checkProcFDsLinux(target); ok {
			return live, pids
		}
	}
	return checkLockHolderViaLsof(ctx, target)
}

func checkProcFDsLinux(target string) (bool, []int, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, nil, false
	}
	var pids []int
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(de.Name())
		if err != nil || pid <= 0 {
			continue
		}
		fdDir := filepath.Join("/proc", de.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, rerr := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if rerr != nil {
				continue
			}
			linkClean := strings.TrimSuffix(link, " (deleted)")
			if evalCleanPath(linkClean) == target || filepath.Clean(linkClean) == target {
				pids = append(pids, pid)
				break
			}
		}
	}
	sort.Ints(pids)
	return len(pids) > 0, pids, true
}

func checkLockHolderViaLsof(ctx context.Context, target string) (bool, []int) {
	lsofPath, err := exec.LookPath("lsof")
	if err != nil {
		// Cannot verify holder without lsof — fail closed so live locks are never deleted.
		return true, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, lsofPath, "-t", "--", target)
	procutil.HideWindowNoConsole(cmd)
	out, runErr := cmd.Output()
	if runErr != nil {
		// lsof exits with status 1 and empty stdout when no process holds the file.
		var exitErr *exec.ExitError
		if errorsAsExitError(runErr, &exitErr) && exitErr.ExitCode() == 1 && len(strings.TrimSpace(string(out))) == 0 {
			return false, nil
		}
		// Any other error (timeout, permission, signal) fails closed.
		return true, nil
	}
	var pids []int
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if pid, perr := strconv.Atoi(line); perr == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids)
	return len(pids) > 0, pids
}

func errorsAsExitError(err error, target **exec.ExitError) bool {
	if err == nil {
		return false
	}
	if ee, ok := err.(*exec.ExitError); ok {
		*target = ee
		return true
	}
	return false
}

// FormatGitLockSummary returns a concise single-line summary for diagnostic logs.
func FormatGitLockSummary(locks []GitLockInfo) string {
	if len(locks) == 0 {
		return ""
	}
	parts := make([]string, 0, len(locks))
	for _, l := range locks {
		parts = append(parts, fmt.Sprintf("%s(age=%s)", l.RelPath, l.Age.Round(time.Second)))
	}
	return strings.Join(parts, ", ")
}

// isGitLockError reports whether err looks like a Git lock contention failure
// caused by a residual or concurrent *.lock file.
func isGitLockError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, ".lock': file exists") ||
		strings.Contains(lower, ".lock\": file exists") ||
		strings.Contains(lower, ".lock: file exists") ||
		strings.Contains(lower, "another git process seems to be running") ||
		(strings.Contains(lower, "cannot lock ref") && strings.Contains(lower, ".lock")) ||
		(strings.Contains(lower, "unable to create '") && strings.Contains(lower, ".lock"))
}
