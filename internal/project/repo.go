package project

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var (
	gitCommonDirLocksMu sync.Mutex
	gitCommonDirLocks   = make(map[string]*sync.Mutex)
)

func normalizeGitCommonDirLockKey(dir string) string {
	cleanDir := strings.TrimSpace(dir)
	if _, commonDir, ok := resolveGitDirsFast(cleanDir); ok && commonDir != "" {
		if eval := evalCleanPath(commonDir); eval != "" {
			return eval
		}
		return filepath.Clean(commonDir)
	}
	if eval := evalCleanPath(cleanDir); eval != "" {
		return eval
	}
	return filepath.Clean(cleanDir)
}

// lockGitCommonDir serializes in-process git fetch/push operations that share
// the same normalized git common directory (including linked worktrees).
func lockGitCommonDir(dir string) func() {
	key := normalizeGitCommonDirLockKey(dir)
	gitCommonDirLocksMu.Lock()
	mu, ok := gitCommonDirLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		gitCommonDirLocks[key] = mu
	}
	gitCommonDirLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func tryCleanStaleLocksForRetry(ctx context.Context, dir string) bool {
	cleaned, _, err := CleanStaleGitCrashLocks(ctx, dir, GitLockCheckOptions{})
	return err == nil && len(cleaned) > 0
}

type RepoProbe struct {
	IsGit           bool     `json:"isGit"`
	RepoRoot        string   `json:"repoRoot,omitempty"`
	CommonDir       string   `json:"commonDir,omitempty"`
	GitDir          string   `json:"gitDir,omitempty"`
	RootCommit      string   `json:"rootCommit,omitempty"`
	RootCommits     []string `json:"rootCommits,omitempty"`
	CanonicalOrigin string   `json:"canonicalOrigin,omitempty"`
	OriginURL       string   `json:"originUrl,omitempty"`
	DefaultBranch   string   `json:"defaultBranch,omitempty"`
	CurrentBranch   string   `json:"currentBranch,omitempty"`
	HeadSHA         string        `json:"headSha,omitempty"`
	Dirty           bool          `json:"dirty"`
	BusyOp          string        `json:"busyOp,omitempty"`
	CrashLocks      []GitLockInfo `json:"crashLocks,omitempty"`
}

func (p *RepoProbe) HasRootCommits() bool {
	if p == nil {
		return false
	}
	if strings.TrimSpace(p.RootCommit) != "" {
		return true
	}
	for _, r := range p.RootCommits {
		if strings.TrimSpace(r) != "" {
			return true
		}
	}
	return false
}

func (p *RepoProbe) MatchesRootCommit(expected string) bool {
	want := strings.TrimSpace(expected)
	if p == nil || want == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(p.RootCommit), want) {
		return true
	}
	for _, r := range p.RootCommits {
		if strings.EqualFold(strings.TrimSpace(r), want) {
			return true
		}
	}
	return false
}

func ProbeRepo(ctx context.Context, dir string) (*RepoProbe, error) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return nil, newError(ErrCodeInvalidConfig, "directory path is required", nil)
	}
	info, err := os.Stat(cleanDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return &RepoProbe{IsGit: false}, nil
	}
	var repoRoot, commonDir, gitDir string
	if fastRoot, fastGitDir, fastCommonDir, insideWT, ok := resolveWorktreeFast(cleanDir); ok {
		if !insideWT {
			return &RepoProbe{IsGit: false}, nil
		}
		repoRoot, gitDir, commonDir = fastRoot, fastGitDir, fastCommonDir
	} else {
		inside, err := runGitReadOnly(ctx, cleanDir, "rev-parse", "--is-inside-work-tree")
		if err != nil || strings.TrimSpace(inside) != "true" {
			return &RepoProbe{IsGit: false}, nil
		}
		out, err := runGitReadOnly(ctx, cleanDir, "rev-parse", "--show-toplevel", "--git-common-dir", "--git-dir")
		if err != nil {
			return &RepoProbe{IsGit: false}, nil
		}
		lines := strings.Split(out, "\n")
		if len(lines) < 3 {
			return &RepoProbe{IsGit: false}, nil
		}
		repoRoot, commonDir, gitDir = evalCleanPath(strings.TrimSpace(lines[0])), resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[1])), resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[2]))
	}
	probe := &RepoProbe{IsGit: true, RepoRoot: repoRoot, CommonDir: commonDir, GitDir: gitDir}
	if _, busyOp := isGitDirBusy(gitDir, commonDir); busyOp != "" {
		probe.BusyOp = busyOp
	}
	if lockReport, lerr := DetectGitCrashLocks(ctx, repoRoot, GitLockCheckOptions{}); lerr == nil && lockReport != nil && len(lockReport.StaleCrashLocks) > 0 {
		probe.CrashLocks = lockReport.StaleCrashLocks
	}
	if rawOrigin, found, ok := readRemoteURLFromCommonDir(commonDir, "origin"); ok {
		if found && rawOrigin != "" {
			probe.OriginURL = SanitizeURL(rawOrigin)
			probe.CanonicalOrigin = CanonicalOriginURL(rawOrigin)
		}
	} else if originURL, err := runGitReadOnly(ctx, repoRoot, "config", "--get", "remote.origin.url"); err == nil && strings.TrimSpace(originURL) != "" {
		rawOrigin := strings.TrimSpace(originURL)
		probe.OriginURL = SanitizeURL(rawOrigin)
		probe.CanonicalOrigin = CanonicalOriginURL(rawOrigin)
	}
	if branch, headSHA, ok := readHeadStateFast(gitDir, commonDir); ok {
		probe.CurrentBranch = branch
		probe.HeadSHA = headSHA
	} else {
		if headSHA, err := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD"); err == nil {
			probe.HeadSHA = strings.TrimSpace(headSHA)
		}
		if branch, err := runGitReadOnly(ctx, repoRoot, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
			probe.CurrentBranch = strings.TrimSpace(branch)
		}
	}
	if defBranch, ok := detectLocalDefaultBranchFast(commonDir, probe.CurrentBranch); ok {
		probe.DefaultBranch = defBranch
	} else {
		probe.DefaultBranch = detectLocalDefaultBranch(ctx, repoRoot, probe.CurrentBranch)
	}
	probe.RootCommit, probe.RootCommits = resolveRootCommitsCached(ctx, repoRoot, commonDir, probe.HeadSHA)
	if st, err := runGitReadOnly(ctx, repoRoot, "status", "--porcelain", "--untracked-files=normal"); err == nil {
		probe.Dirty = strings.TrimSpace(st) != ""
	}
	return probe, nil
}
func resolveRelativeGitPath(baseDir, raw string) string {
	if raw == "" {
		return ""
	}
	zzIf(!filepath.IsAbs(raw), func() { raw = filepath.Join(baseDir, raw) })
	return evalCleanPath(raw)
}
func detectLocalDefaultBranch(ctx context.Context, repoRoot, currentBranch string) string {
	if sym, err := runGitReadOnly(ctx, repoRoot, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"); err == nil {
		if b := strings.TrimPrefix(strings.TrimSpace(sym), "origin/"); b != "" {
			return b
		}
	}
	if sym, err := runGitReadOnly(ctx, repoRoot, "symbolic-ref", "-q", LocalUpstreamTrackingBase+"/HEAD"); err == nil {
		if b := strings.TrimPrefix(strings.TrimSpace(sym), LocalUpstreamTrackingBase+"/heads/"); b != "" {
			return b
		}
	}
	for _, cand := range []string{"main", "master"} {
		if _, err := runGitReadOnly(ctx, repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+cand); err == nil {
			return cand
		}
	}
	return currentBranch
}
func ComputeRefsDigest(ctx context.Context, dir string) (string, error) {
	if digest, ok := computeRefsDigestFast(dir, []string{"refs/heads", "refs/tags"}); ok {
		return digest, nil
	}
	if _, err := runGitReadOnly(ctx, dir, "rev-parse", "--git-dir"); err != nil {
		return "", newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", dir), ErrNotGitRepo)
	}
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/tags")
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return "", nil
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:]), nil
}
func IsRepoBusy(dir string) (bool, string) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return false, ""
	}
	if gitDir, commonDir, ok := resolveGitDirsFast(cleanDir); ok {
		return isGitDirBusy(gitDir, commonDir)
	}
	out, err := runGitReadOnly(context.Background(), cleanDir, "rev-parse", "--git-dir", "--git-common-dir")
	if err != nil {
		return false, ""
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 2 {
		return false, ""
	}
	gitDir, commonDir := resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[0])), resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[1]))
	return isGitDirBusy(gitDir, commonDir)
}
func isGitDirBusy(gitDir, commonDir string) (bool, string) {
	checks := [][2]string{{"index.lock", "index_lock"}, {"HEAD.lock", "head_lock"}, {"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherry_pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"}}
	for _, chk := range checks {
		if _, err := os.Stat(filepath.Join(gitDir, chk[0])); err == nil {
			return true, chk[1]
		}
	}
	if commonChecks := [][2]string{{"packed-refs.lock", "packed_refs_lock"}, {"shallow.lock", "shallow_lock"}, {"config.lock", "config_lock"}, {"HEAD.lock", "head_lock"}}; commonDir != "" {
		for _, chk := range commonChecks {
			if _, err := os.Stat(filepath.Join(commonDir, chk[0])); err == nil {
				return true, chk[1]
			}
		}
	}
	return false, ""
}
func EnsureSyncRemote(ctx context.Context, dir, remoteName, remoteURL string) error {
	name := cmp.Or(strings.TrimSpace(remoteName), DefaultRemoteName)
	if err := ValidateRemoteName(name); err != nil {
		return err
	}
	remoteURL = strings.TrimSpace(remoteURL)
	if err := ValidateRemoteURL(remoteURL); err != nil {
		return err
	}
	if cur, ok := readRemoteURLFast(dir, name); ok && cur == remoteURL {
		return nil
	}
	if _, _, ok := resolveGitDirsFast(dir); !ok {
		if _, err := runGitReadOnly(ctx, dir, "rev-parse", "--git-dir"); err != nil {
			return newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", dir), ErrNotGitRepo)
		}
	}
	cur, err := runGitReadOnly(ctx, dir, "config", "--get", "remote."+name+".url")
	if err != nil {
		if _, addErr := runGit(ctx, dir, nil, nil, "remote", "add", name, remoteURL); addErr != nil {
			// Handle concurrent EnsureSyncRemote calls racing on `git remote add`.
			if cur2, getErr := runGitReadOnly(ctx, dir, "config", "--get", "remote."+name+".url"); getErr == nil {
				if strings.TrimSpace(cur2) == remoteURL {
					return nil
				}
				_, setErr := runGit(ctx, dir, nil, nil, "remote", "set-url", name, remoteURL)
				return setErr
			}
			return addErr
		}
		return nil
	}
	if strings.TrimSpace(cur) == remoteURL {
		return nil
	}
	_, err = runGit(ctx, dir, nil, nil, "remote", "set-url", name, remoteURL)
	return err
}

type PushOptions struct {
	Dir, NodeID, RemoteName, RemoteURL, RefNamespace, BearerToken, CredEnvVar string
	ShadowWIP                                                                 bool
	IncludeUntracked                                                          bool
	SyncWorktrees                                                             bool
	MaxWIPFileBytes                                                           int64
	MaxWIPUntrackedFiles                                                      int
	ExpectedRoot                                                              string
}
type PushResult struct {
	Pushed             bool     `json:"pushed"`
	Deferred           bool     `json:"deferred,omitempty"`
	BusyOp             string   `json:"busyOp,omitempty"`
	RefsDigest         string   `json:"refsDigest,omitempty"`
	PushedRefs         []string `json:"pushedRefs,omitempty"`
	WIPRef             string   `json:"wipRef,omitempty"`
	WorktreeWIPRefs    []string `json:"worktreeWipRefs,omitempty"`
	TaskBaseRefs       []string `json:"taskBaseRefs,omitempty"`
	TaskCheckpointRefs []string `json:"taskCheckpointRefs,omitempty"`
	WIPSkipped         int      `json:"wipSkippedSensitive,omitempty"`
	WIPUntrackedCount  int      `json:"wipUntrackedCount,omitempty"`
	WIPSkippedLarge    int      `json:"wipSkippedLarge,omitempty"`
	RootCommit         string   `json:"rootCommit,omitempty"`
}

func PushNodeRefs(ctx context.Context, opts PushOptions) (*PushResult, error) {
	if err := ValidateNodeID(opts.NodeID); err != nil {
		return nil, err
	}
	ns, err := NormalizeRefNamespace(opts.RefNamespace)
	if err != nil {
		return nil, err
	}
	remoteName := cmp.Or(strings.TrimSpace(opts.RemoteName), DefaultRemoteName)
	if err := ValidateRemoteName(remoteName); err != nil {
		return nil, err
	}
	if err := ValidateCredEnvVar(opts.CredEnvVar); err != nil {
		return nil, err
	}
	if opts.ExpectedRoot != "" {
		if err := ValidateRootCommit(opts.ExpectedRoot); err != nil {
			return nil, err
		}
	}
	if _, _, ok := resolveGitDirsFast(opts.Dir); !ok {
		if _, err := runGitReadOnly(ctx, opts.Dir, "rev-parse", "--git-dir"); err != nil {
			return nil, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", opts.Dir), ErrNotGitRepo)
		}
	}
	unlock := lockGitCommonDir(opts.Dir)
	defer unlock()
	if busy, op := IsRepoBusy(opts.Dir); busy {
		if strings.HasSuffix(op, "_lock") && tryCleanStaleLocksForRetry(ctx, opts.Dir) {
			busy, op = IsRepoBusy(opts.Dir)
		}
		if busy {
			return &PushResult{Pushed: false, Deferred: true, BusyOp: op}, nil
		}
	}
	if opts.ExpectedRoot != "" {
		if err := verifyLocalRootCommit(ctx, opts.Dir, opts.ExpectedRoot); err != nil {
			return nil, err
		}
	}
	digest, err := ComputeSyncRefsDigest(ctx, opts.Dir, opts.SyncWorktrees)
	if err != nil {
		return nil, err
	}
	if digest == "" {
		return &PushResult{Pushed: false}, nil
	}
	if strings.TrimSpace(opts.RemoteURL) != "" {
		if err := EnsureSyncRemote(ctx, opts.Dir, remoteName, opts.RemoteURL); err != nil {
			return nil, err
		}
	}
	refspecs, res := []string{fmt.Sprintf("+refs/heads/*:%s/%s/heads/*", ns, opts.NodeID), fmt.Sprintf("+refs/tags/*:%s/%s/tags/*", ns, opts.NodeID)}, &PushResult{RefsDigest: digest}
	if expected := strings.TrimSpace(opts.ExpectedRoot); expected != "" {
		res.RootCommit = expected
	} else if roots, rErr := runGitReadOnly(ctx, opts.Dir, "rev-list", "--max-parents=0", "--first-parent", "HEAD", "--"); rErr == nil {
		res.RootCommit = lastNonEmptyLine(roots)
	}
	if opts.ShadowWIP || opts.SyncWorktrees {
		wipCap, wipErr := captureWorktreesShadowWIP(ctx, opts.Dir, opts.NodeID, worktreeWIPCaptureOptions{
			IncludeMain:            opts.ShadowWIP,
			IncludeMainUntracked:   opts.IncludeUntracked,
			IncludeLinked:          opts.SyncWorktrees,
			IncludeLinkedUntracked: true,
			MaxFileBytes:           opts.MaxWIPFileBytes,
			MaxUntrackedFiles:      opts.MaxWIPUntrackedFiles,
		})
		if wipErr != nil {
			return nil, wipErr
		}
		res.WIPSkipped = wipCap.SkippedSensitive
		res.WIPUntrackedCount = wipCap.UntrackedCount
		res.WIPSkippedLarge = wipCap.SkippedLarge
		res.WIPRef = wipCap.MainWIPRef
		res.WorktreeWIPRefs = wipCap.WorktreeWIPRefs
		refspecs = append(refspecs, fmt.Sprintf("+%s/*:%s/%s/wip/*", LocalWIPRefPrefix, ns, opts.NodeID))
	}
	if opts.SyncWorktrees {
		refspecs = append(refspecs,
			fmt.Sprintf("+%s/*:%s/%s/%s/*", LocalTaskBaseRefPrefix, ns, opts.NodeID, MirrorTaskBaseSubPrefix),
			fmt.Sprintf("+%s/*:%s/%s/%s/*", LocalTaskCheckpointRefPrefix, ns, opts.NodeID, MirrorTaskCheckpointSubPrefix),
		)
	}
	authEnv, err := prepareGitAuth(gitAuthConfig{BearerToken: opts.BearerToken, CredEnvVar: opts.CredEnvVar})
	if err != nil {
		return nil, err
	}
	defer authEnv.cleanup()
	pushArgs := append([]string{"push", "--prune", remoteName}, refspecs...)
	if _, err := runGit(ctx, opts.Dir, authEnv.extraEnv, authEnv.secrets, pushArgs...); err != nil {
		if isGitLockError(err) && tryCleanStaleLocksForRetry(ctx, opts.Dir) {
			if _, retryErr := runGit(ctx, opts.Dir, authEnv.extraEnv, authEnv.secrets, pushArgs...); retryErr != nil {
				return nil, retryErr
			}
		} else {
			return nil, err
		}
	}
	res.Pushed = true
	res.PushedRefs, res.TaskBaseRefs, res.TaskCheckpointRefs = collectLocalNodePushTargetsWithWorktrees(ctx, opts.Dir, ns, opts.NodeID, opts.ShadowWIP || opts.SyncWorktrees, opts.SyncWorktrees)
	snapshotAndPersistLocalBranchState(ctx, opts.Dir)
	return res, nil
}
func VerifyLocalRootCommit(ctx context.Context, dir, expectedRoot string) error {
	expected := strings.TrimSpace(expectedRoot)
	if expected == "" {
		return nil
	}
	if err := ValidateRootCommit(expected); err != nil {
		return err
	}
	return verifyLocalRootCommit(ctx, dir, expected)
}
func verifyLocalRootCommit(ctx context.Context, dir, expectedRoot string) error {
	out, err := runGitReadOnly(ctx, dir, "rev-list", "--max-parents=0", "--all")
	if err != nil {
		return err
	}
	roots := strings.Fields(out)
	if len(roots) == 0 {
		return nil
	}
	for _, r := range roots {
		if strings.EqualFold(strings.TrimSpace(r), strings.TrimSpace(expectedRoot)) {
			return nil
		}
	}
	return newError(ErrCodeRootCommitMismatch, fmt.Sprintf("local repository root commit does not match expected %s", expectedRoot), ErrRootCommitMismatch)
}
func collectLocalNodePushTargets(ctx context.Context, dir, ns, nodeID string, includeWIP bool) []string {
	targets, _, _ := collectLocalNodePushTargetsWithWorktrees(ctx, dir, ns, nodeID, includeWIP, false)
	return targets
}
func collectLocalNodePushTargetsWithWorktrees(ctx context.Context, dir, ns, nodeID string, includeWIP, includeTaskRefs bool) (targets, taskBases, taskCheckpoints []string) {
	if out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			ref := strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(ref, "refs/heads/"):
				targets = append(targets, fmt.Sprintf("%s/%s/heads/%s", ns, nodeID, strings.TrimPrefix(ref, "refs/heads/")))
			case strings.HasPrefix(ref, "refs/tags/"):
				targets = append(targets, fmt.Sprintf("%s/%s/tags/%s", ns, nodeID, strings.TrimPrefix(ref, "refs/tags/")))
			}
		}
	}
	if includeWIP {
		if out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname)", LocalWIPRefPrefix); err == nil {
			strip := LocalWIPRefPrefix + "/"
			for _, line := range strings.Split(out, "\n") {
				if ref := strings.TrimSpace(line); strings.HasPrefix(ref, strip) {
					targets = append(targets, fmt.Sprintf("%s/%s/wip/%s", ns, nodeID, strings.TrimPrefix(ref, strip)))
				}
			}
		}
	}
	if includeTaskRefs {
		if out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname)", LocalTaskBaseRefPrefix, LocalTaskCheckpointRefPrefix); err == nil {
			baseStrip := LocalTaskBaseRefPrefix + "/"
			ckptStrip := LocalTaskCheckpointRefPrefix + "/"
			for _, line := range strings.Split(out, "\n") {
				ref := strings.TrimSpace(line)
				switch {
				case strings.HasPrefix(ref, baseStrip):
					target := fmt.Sprintf("%s/%s/%s/%s", ns, nodeID, MirrorTaskBaseSubPrefix, strings.TrimPrefix(ref, baseStrip))
					targets = append(targets, target)
					taskBases = append(taskBases, target)
				case strings.HasPrefix(ref, ckptStrip):
					target := fmt.Sprintf("%s/%s/%s/%s", ns, nodeID, MirrorTaskCheckpointSubPrefix, strings.TrimPrefix(ref, ckptStrip))
					targets = append(targets, target)
					taskCheckpoints = append(taskCheckpoints, target)
				}
			}
		}
	}
	return targets, taskBases, taskCheckpoints
}

type shadowWIPOptions struct {
	IncludeUntracked  bool
	MaxFileBytes      int64
	MaxUntrackedFiles int
}

type shadowWIPResult struct {
	WIPRef           string
	SkippedSensitive int
	UntrackedCount   int
	SkippedLarge     int
	Created          bool
}

func captureShadowWIP(ctx context.Context, dir, nodeID string, opts shadowWIPOptions) (shadowWIPResult, error) {
	var res shadowWIPResult
	repoRoot, err := runGitReadOnly(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(repoRoot) == "" {
		return res, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not inside a git work tree", dir), ErrNotGitRepo)
	}
	repoRoot = evalCleanPath(strings.TrimSpace(repoRoot))
	headSHA, headErr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD")
	if headErr != nil || strings.TrimSpace(headSHA) == "" {
		return res, nil
	}
	headSHA = strings.TrimSpace(headSHA)
	branch, bErr := runGitReadOnly(ctx, repoRoot, "symbolic-ref", "--short", "-q", "HEAD")
	branch = strings.TrimSpace(branch)
	zzIf(bErr != nil || branch == "" || ValidateRefName(LocalWIPRefPrefix+"/"+branch) != nil, func() { branch = "detached" })
	res.WIPRef = LocalWIPRefPrefix + "/" + branch
	pruneStaleAndConflictingWIPRefs(ctx, repoRoot, branch)
	tmpDir, err := os.MkdirTemp("", "pebble-wip-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmpDir)
	_ = os.Chmod(tmpDir, 0o700)
	gitEnv := []string{"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index"), "GIT_LITERAL_PATHSPECS=1", "GIT_AUTHOR_NAME=Pebble WIP", "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_NAME=Pebble WIP", "GIT_COMMITTER_EMAIL=pebble@local"}
	if _, err := runGit(ctx, repoRoot, gitEnv, nil, "read-tree", headSHA); err != nil {
		return res, err
	}
	if _, err := runGit(ctx, repoRoot, gitEnv, nil, "add", "-u"); err != nil {
		return res, err
	}
	if opts.IncludeUntracked {
		maxBytes := opts.MaxFileBytes
		if maxBytes <= 0 {
			maxBytes = DefaultMaxWIPFileBytes
		}
		maxFiles := opts.MaxUntrackedFiles
		if maxFiles <= 0 {
			maxFiles = DefaultMaxWIPUntrackedFiles
		}
		lsEnv := append(append([]string(nil), gitEnv...), "GIT_OPTIONAL_LOCKS=0")
		untrackedOut, untrackedTrunc, uErr := runGitRaw(ctx, repoRoot, lsEnv, 4<<20, "ls-files", "--others", "--exclude-standard", "-z")
		if uErr != nil {
			return res, uErr
		}
		if untrackedTrunc {
			if lastNull := bytes.LastIndexByte(untrackedOut, 0); lastNull >= 0 {
				untrackedOut = untrackedOut[:lastNull]
			} else {
				untrackedOut = nil
			}
		}
		var safeUntracked []string
		for _, raw := range bytes.Split(untrackedOut, []byte{0}) {
			if len(raw) == 0 {
				continue
			}
			rel := string(raw)
			if IsSensitiveGitPath(rel) || IsExcludedBuildArtifactPath(rel) {
				res.SkippedSensitive++
				continue
			}
			fullPath := filepath.Join(repoRoot, filepath.FromSlash(rel))
			info, lerr := os.Lstat(fullPath)
			if lerr != nil || info.Mode()&os.ModeSymlink != 0 || info.IsDir() || !info.Mode().IsRegular() {
				continue
			}
			if info.Size() > maxBytes {
				res.SkippedLarge++
				continue
			}
			if len(safeUntracked) >= maxFiles {
				break
			}
			safeUntracked = append(safeUntracked, rel)
		}
		const addBatchSize = 100
		for i := 0; i < len(safeUntracked); i += addBatchSize {
			end := i + addBatchSize
			if end > len(safeUntracked) {
				end = len(safeUntracked)
			}
			addArgs := append([]string{"add", "--"}, safeUntracked[i:end]...)
			if _, err := runGit(ctx, repoRoot, gitEnv, nil, addArgs...); err != nil {
				return res, err
			}
		}
		res.UntrackedCount = len(safeUntracked)
	}
	diffOut, truncated, err := runGitRaw(ctx, repoRoot, gitEnv, 4<<20, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--name-only", "-z", headSHA)
	if err != nil {
		return res, err
	}
	if truncated {
		return res, newError(ErrCodePayloadTooLarge, "shadow wip changed file list exceeded safety cap; refusing snapshot", ErrPayloadTooLarge)
	}
	var blocked []string
	for _, raw := range bytes.Split(diffOut, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		rel := string(raw)
		zzIf(IsSensitiveGitPath(rel) || IsExcludedBuildArtifactPath(rel), func() { blocked = append(blocked, rel) })
	}
	if len(blocked) > 0 {
		res.SkippedSensitive += len(blocked)
		resetArgs := append([]string{"reset", "-q", headSHA, "--"}, blocked...)
		if _, err := runGit(ctx, repoRoot, gitEnv, nil, resetArgs...); err != nil {
			return res, err
		}
	}
	remOut, _, err := runGitRaw(ctx, repoRoot, gitEnv, 1<<20, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--name-only", headSHA)
	if err != nil {
		return res, err
	}
	if curHead, curErr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD"); curErr != nil || strings.TrimSpace(curHead) != headSHA {
		return res, nil
	}
	if len(bytes.TrimSpace(remOut)) == 0 {
		_, _ = runGit(ctx, repoRoot, nil, nil, "update-ref", "-d", res.WIPRef)
		return res, nil
	}
	treeSHA, err := runGit(ctx, repoRoot, gitEnv, nil, "write-tree")
	if err != nil {
		return res, err
	}
	commitMsg := fmt.Sprintf("pebble wip snapshot (%s)", nodeID)
	commitSHA, err := runGit(ctx, repoRoot, gitEnv, nil, "commit-tree", treeSHA, "-p", headSHA, "-m", commitMsg)
	if err != nil {
		return res, err
	}
	if curHead, curErr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD"); curErr != nil || strings.TrimSpace(curHead) != headSHA {
		return res, nil
	}
	if _, err := runGit(ctx, repoRoot, nil, nil, "update-ref", res.WIPRef, commitSHA); err != nil {
		return res, err
	}
	res.Created = true
	return res, nil
}
func pruneStaleAndConflictingWIPRefs(ctx context.Context, repoRoot, activeBranch string) {
	activeBranches := listAllCheckedOutWorktreeBranches(ctx, repoRoot)
	activeBranches[activeBranch] = true
	out, err := runGitReadOnly(ctx, repoRoot, "for-each-ref", "--format=%(refname)", LocalWIPRefPrefix)
	if err != nil || strings.TrimSpace(out) == "" {
		return
	}
	strip := LocalWIPRefPrefix + "/"
	for _, line := range strings.Split(out, "\n") {
		ref := strings.TrimSpace(line)
		if !strings.HasPrefix(ref, strip) {
			continue
		}
		b := strings.TrimPrefix(ref, strip)
		if b == activeBranch {
			continue
		}
		dfConflict := strings.HasPrefix(b, activeBranch+"/") || strings.HasPrefix(activeBranch, b+"/")
		zzIf(dfConflict || !activeBranches[b], func() { _, _ = runGit(ctx, repoRoot, nil, nil, "update-ref", "-d", ref) })
	}
}
func listAllCheckedOutWorktreeBranches(ctx context.Context, dir string) map[string]bool {
	res := make(map[string]bool)
	out, err := runGitReadOnly(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return res
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "branch refs/heads/"):
			if b := strings.TrimPrefix(line, "branch refs/heads/"); b != "" {
				res[b] = true
			}
		case line == "detached":
			res["detached"] = true
		}
	}
	return res
}

type FetchOptions struct {
	Dir, SelfNodeID, RemoteName, RemoteURL, RefNamespace, BearerToken, CredEnvVar string
	SkipUpstream                                                                  bool
	AutoFastForward, AutoFFSource                                                 string
}
type FastForwardAction struct {
	Branch  string `json:"branch"`
	FromSHA string `json:"fromSha"`
	ToSHA   string `json:"toSha"`
	Source  string `json:"source"`
}
type FetchResult struct {
	Fetched       bool                `json:"fetched"`
	Deferred      bool                `json:"deferred,omitempty"`
	BusyOp        string              `json:"busyOp,omitempty"`
	UpdatedRefs   []string            `json:"updatedRefs,omitempty"`
	FastForwarded []FastForwardAction `json:"fastForwarded,omitempty"`
	SkippedFF     []string            `json:"skippedFf,omitempty"`
}

func FetchNodeRefs(ctx context.Context, opts FetchOptions) (*FetchResult, error) {
	if opts.SelfNodeID != "" {
		if err := ValidateNodeID(opts.SelfNodeID); err != nil {
			return nil, err
		}
	}
	ns, err := NormalizeRefNamespace(opts.RefNamespace)
	if err != nil {
		return nil, err
	}
	remoteName := cmp.Or(strings.TrimSpace(opts.RemoteName), DefaultRemoteName)
	if err := ValidateRemoteName(remoteName); err != nil {
		return nil, err
	}
	if err := ValidateAutoFastForward(opts.AutoFastForward); err != nil {
		return nil, err
	}
	if err := ValidateCredEnvVar(opts.CredEnvVar); err != nil {
		return nil, err
	}
	if _, _, ok := resolveGitDirsFast(opts.Dir); !ok {
		if _, err := runGitReadOnly(ctx, opts.Dir, "rev-parse", "--git-dir"); err != nil {
			return nil, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", opts.Dir), ErrNotGitRepo)
		}
	}
	unlock := lockGitCommonDir(opts.Dir)
	defer unlock()
	if busy, op := IsRepoBusy(opts.Dir); busy {
		if strings.HasSuffix(op, "_lock") && tryCleanStaleLocksForRetry(ctx, opts.Dir) {
			busy, op = IsRepoBusy(opts.Dir)
		}
		if busy {
			return &FetchResult{Fetched: false, Deferred: true, BusyOp: op}, nil
		}
	}
	if strings.TrimSpace(opts.RemoteURL) != "" {
		if err := EnsureSyncRemote(ctx, opts.Dir, remoteName, opts.RemoteURL); err != nil {
			return nil, err
		}
	}
	beforeRefs := snapshotTrackingRefs(ctx, opts.Dir)
	authEnv, err := prepareGitAuth(gitAuthConfig{BearerToken: opts.BearerToken, CredEnvVar: opts.CredEnvVar})
	if err != nil {
		return nil, err
	}
	defer authEnv.cleanup()
	fetchArgs := []string{"fetch", "--prune", "--no-tags", remoteName, fmt.Sprintf("+%s/*:%s/*", ns, LocalNodeTrackingBase)}
	zzIf(opts.SelfNodeID != "", func() { fetchArgs = append(fetchArgs, fmt.Sprintf("^%s/%s/*", ns, opts.SelfNodeID)) })
	if !opts.SkipUpstream {
		fetchArgs = append(fetchArgs, fmt.Sprintf("+%s/*:%s/*", UpstreamRefsPrefix, LocalUpstreamTrackingBase))
	}
	if _, err := runGit(ctx, opts.Dir, authEnv.extraEnv, authEnv.secrets, fetchArgs...); err != nil {
		if isGitLockError(err) && tryCleanStaleLocksForRetry(ctx, opts.Dir) {
			if _, retryErr := runGit(ctx, opts.Dir, authEnv.extraEnv, authEnv.secrets, fetchArgs...); retryErr != nil {
				return nil, retryErr
			}
		} else {
			return nil, err
		}
	}
	zzIf(opts.SelfNodeID != "", func() { pruneLocalRefPrefix(ctx, opts.Dir, LocalNodeTrackingBase+"/"+opts.SelfNodeID) })
	afterRefs := snapshotTrackingRefs(ctx, opts.Dir)
	var updated []string
	for ref, sha := range afterRefs {
		if prev, ok := beforeRefs[ref]; !ok || prev != sha {
			updated = append(updated, ref)
		}
	}
	sort.Strings(updated)
	res, ffMode := &FetchResult{Fetched: true, UpdatedRefs: updated}, strings.ToLower(strings.TrimSpace(opts.AutoFastForward))
	if ffMode == AutoFFNonCurrent || ffMode == AutoFFCleanCurrent {
		ff, skipped := applyAutoFastForward(ctx, opts.Dir, ffMode, strings.TrimSpace(opts.AutoFFSource))
		res.FastForwarded, res.SkippedFF = ff, skipped
	} else {
		snapshotAndPersistLocalBranchState(ctx, opts.Dir)
	}
	return res, nil
}
func snapshotTrackingRefs(ctx context.Context, dir string) map[string]string {
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", LocalNodeTrackingBase, LocalUpstreamTrackingBase)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	m := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		zzIf(len(fields) == 2, func() { m[fields[0]] = fields[1] })
	}
	return m
}
func pruneLocalRefPrefix(ctx context.Context, dir, prefix string) {
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil || strings.TrimSpace(out) == "" {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		if ref := strings.TrimSpace(line); ref != "" {
			_, _ = runGit(ctx, dir, nil, nil, "update-ref", "-d", ref)
		}
	}
}

type ffCandidate struct {
	ref, sha string
}

func applyAutoFastForward(ctx context.Context, dir, mode, sourcePrefix string) ([]FastForwardAction, []string) {
	currentBranch, _ := runGitReadOnly(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD")
	currentBranch = strings.TrimSpace(currentBranch)
	checkedOutElsewhere, localBranches := listWorktreeBranches(ctx, dir, currentBranch), readLocalHeadBranches(ctx, dir)
	branchState, branchStatePath := loadLocalBranchSyncState(ctx, dir)
	stateDirty, candidatesByBranch, names := reconcileLocalBranchState(branchState, localBranches), collectFFCandidates(ctx, dir, sourcePrefix), make([]string, 0, len(localBranches))
	for b := range localBranches {
		names = append(names, b)
	}
	sort.Strings(names)
	var actions []FastForwardAction
	var skipped []string
	for _, b := range names {
		localSHA, cands := localBranches[b], candidatesByBranch[b]
		if len(cands) == 0 {
			continue
		}
		best, hasCandidate, diverged := pickUniqueFFTarget(ctx, dir, localSHA, cands)
		if diverged {
			skipped = append(skipped, b)
			continue
		}
		if !hasCandidate {
			continue
		}
		if b == currentBranch {
			if mode != AutoFFCleanCurrent {
				skipped = append(skipped, b)
				continue
			}
			if busy, _ := IsRepoBusy(dir); busy {
				skipped = append(skipped, b)
				continue
			}
			if st, stErr := runGitReadOnly(ctx, dir, "status", "--porcelain"); stErr != nil || strings.TrimSpace(st) != "" {
				skipped = append(skipped, b)
				continue
			}
			if _, err := runGit(ctx, dir, nil, nil, "merge", "--ff-only", best.sha); err != nil {
				skipped = append(skipped, b)
				continue
			}
			actions, branchState.KnownBranches[b] = append(actions, FastForwardAction{Branch: b, FromSHA: localSHA, ToSHA: best.sha, Source: best.ref}), best.sha
			delete(branchState.DeletedBranches, b)
			stateDirty = true
			continue
		}
		if checkedOutElsewhere[b] {
			skipped = append(skipped, b)
			continue
		}
		if _, err := runGit(ctx, dir, nil, nil, "update-ref", "refs/heads/"+b, best.sha, localSHA); err != nil {
			skipped = append(skipped, b)
			continue
		}
		actions, branchState.KnownBranches[b] = append(actions, FastForwardAction{Branch: b, FromSHA: localSHA, ToSHA: best.sha, Source: best.ref}), best.sha
		delete(branchState.DeletedBranches, b)
		stateDirty = true
	}
	if len(candidatesByBranch) > 0 {
		newNames := make([]string, 0, len(candidatesByBranch))
		for b := range candidatesByBranch {
			if _, exists := localBranches[b]; !exists {
				newNames = append(newNames, b)
			}
		}
		sort.Strings(newNames)
		const zeroOID = "0000000000000000000000000000000000000000"
		for _, b := range newNames {
			if b == "" || b == currentBranch || checkedOutElsewhere[b] {
				continue
			}
			if ValidateRefName("refs/heads/"+b) != nil {
				continue
			}
			best, hasCandidate, diverged := pickUniqueCreateTarget(ctx, dir, candidatesByBranch[b])
			if diverged {
				skipped = append(skipped, b)
				continue
			}
			if !hasCandidate {
				continue
			}
			if isBranchResurrectionSuppressed(ctx, dir, b, best.sha, branchState) {
				skipped = append(skipped, b)
				continue
			}
			if _, err := runGit(ctx, dir, nil, nil, "update-ref", "refs/heads/"+b, best.sha, zeroOID); err != nil {
				skipped = append(skipped, b)
				continue
			}
			actions, branchState.KnownBranches[b] = append(actions, FastForwardAction{Branch: b, FromSHA: "", ToSHA: best.sha, Source: best.ref}), best.sha
			delete(branchState.DeletedBranches, b)
			stateDirty = true
		}
	}
	zzIf(stateDirty, func() { saveLocalBranchSyncState(branchStatePath, branchState) })
	return actions, skipped
}
func listWorktreeBranches(ctx context.Context, dir, currentBranch string) map[string]bool {
	out, err := runGitReadOnly(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	res := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "branch refs/heads/") {
			b := strings.TrimPrefix(line, "branch refs/heads/")
			zzIf(b != "" && b != currentBranch, func() { res[b] = true })
		}
	}
	return res
}
func collectFFCandidates(ctx context.Context, dir, sourcePrefix string) map[string][]ffCandidate {
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", LocalUpstreamTrackingBase+"/heads", LocalNodeTrackingBase)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	normSource, res := strings.TrimRight(sourcePrefix, "/"), make(map[string][]ffCandidate)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		ref, sha := fields[0], fields[1]
		if normSource != "" && !strings.HasPrefix(ref, normSource+"/") {
			continue
		}
		var branch string
		switch {
		case strings.HasPrefix(ref, LocalUpstreamTrackingBase+"/heads/"):
			branch = strings.TrimPrefix(ref, LocalUpstreamTrackingBase+"/heads/")
		case strings.HasPrefix(ref, LocalNodeTrackingBase+"/"):
			rest := strings.TrimPrefix(ref, LocalNodeTrackingBase+"/")
			_, sub, ok := strings.Cut(rest, "/")
			zzIf(ok && strings.HasPrefix(sub, "heads/"), func() { branch = strings.TrimPrefix(sub, "heads/") })
		}
		zzIf(branch != "", func() { res[branch] = append(res[branch], ffCandidate{ref: ref, sha: sha}) })
	}
	return res
}
func pickUniqueFFTarget(ctx context.Context, dir, localSHA string, cands []ffCandidate) (best ffCandidate, ok bool, diverged bool) {
	bySHA := make(map[string]ffCandidate, len(cands))
	for _, c := range cands {
		prev, exists := bySHA[c.sha]
		zzIf(!exists || (strings.HasPrefix(c.ref, LocalUpstreamTrackingBase+"/") && !strings.HasPrefix(prev.ref, LocalUpstreamTrackingBase+"/")), func() { bySHA[c.sha] = c })
	}
	unique := make([]ffCandidate, 0, len(bySHA))
	for _, c := range bySHA {
		unique = append(unique, c)
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i].ref < unique[j].ref })
	var dominator *ffCandidate
	for i := range unique {
		cand := unique[i]
		if cand.sha == localSHA {
			continue
		}
		if !isAncestor(ctx, dir, localSHA, cand.sha) {
			continue
		}
		dominatesAll := true
		for j := range unique {
			if i == j {
				continue
			}
			if !isAncestor(ctx, dir, unique[j].sha, cand.sha) {
				dominatesAll = false
				break
			}
		}
		if dominatesAll {
			dominator = &cand
			break
		}
	}
	if dominator != nil {
		return *dominator, true, false
	}
	for _, c := range unique {
		if c.sha == localSHA {
			continue
		}
		if !isAncestor(ctx, dir, c.sha, localSHA) {
			return ffCandidate{}, false, true
		}
	}
	return ffCandidate{}, false, false
}
func pickUniqueCreateTarget(ctx context.Context, dir string, cands []ffCandidate) (best ffCandidate, ok bool, diverged bool) {
	bySHA := make(map[string]ffCandidate, len(cands))
	for _, c := range cands {
		prev, exists := bySHA[c.sha]
		zzIf(!exists || (strings.HasPrefix(c.ref, LocalUpstreamTrackingBase+"/") && !strings.HasPrefix(prev.ref, LocalUpstreamTrackingBase+"/")), func() { bySHA[c.sha] = c })
	}
	if len(bySHA) == 0 {
		return ffCandidate{}, false, false
	}
	if len(bySHA) == 1 {
		for _, c := range bySHA {
			return c, true, false
		}
	}
	unique := make([]ffCandidate, 0, len(bySHA))
	for _, c := range bySHA {
		unique = append(unique, c)
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i].ref < unique[j].ref })
	for i := range unique {
		cand, dominatesAll := unique[i], true
		for j := range unique {
			if i == j {
				continue
			}
			if !isAncestor(ctx, dir, unique[j].sha, cand.sha) {
				dominatesAll = false
				break
			}
		}
		if dominatesAll {
			return cand, true, false
		}
	}
	return ffCandidate{}, false, true
}
func isAncestor(ctx context.Context, dir, ancestor, descendant string) bool {
	if ancestor == descendant {
		return true
	}
	_, err := runGitReadOnly(ctx, dir, "merge-base", "--is-ancestor", ancestor, descendant)
	return err == nil
}

const (
	RefRelationNoRemote    = "no_remote"
	RefRelationUpToDate    = "up_to_date"
	RefRelationFastForward = "fast_forward"
	RefRelationDiverged    = "diverged"
)

type LatestRefResolution struct {
	Branch        string   `json:"branch"`
	Relation      string   `json:"relation"`
	BestRef       string   `json:"bestRef,omitempty"`
	BestSHA       string   `json:"bestSha,omitempty"`
	SourceNodeID  string   `json:"sourceNodeId,omitempty"`
	IsWIP         bool     `json:"isWip,omitempty"`
	LocalSHA      string   `json:"localSha,omitempty"`
	DivergedPeers []string `json:"divergedPeers,omitempty"`
}

type peerBranchCandidate struct {
	ref         string
	sha         string
	nodeID      string
	isWIP       bool
	committedAt string
}

func preferPeerCandidate(a, b peerBranchCandidate) bool {
	if a.isWIP != b.isWIP {
		return !a.isWIP
	}
	if !equalTimestamp(a.committedAt, b.committedAt) {
		return isAfterTimestamp(a.committedAt, b.committedAt)
	}
	return a.nodeID < b.nodeID
}

func ResolveLatestBranchRef(ctx context.Context, dir, branch, selfNodeID string, includeWIP bool) (*LatestRefResolution, error) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return nil, newError(ErrCodeInvalidConfig, "directory path is required", nil)
	}
	fastGitDir, fastCommonDir, fastOK := resolveGitDirsFast(cleanDir)
	if !fastOK {
		if _, err := runGitReadOnly(ctx, cleanDir, "rev-parse", "--git-dir"); err != nil {
			return nil, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", cleanDir), ErrNotGitRepo)
		}
	}
	selfNodeID = strings.TrimSpace(selfNodeID)
	if selfNodeID != "" {
		if err := ValidateNodeID(selfNodeID); err != nil {
			return nil, err
		}
	}
	branch = strings.TrimSpace(branch)
	if branch != "" {
		if err := ValidateBranchName(branch); err != nil {
			return nil, err
		}
	} else if fastOK {
		if b, _, ok := readHeadStateFast(fastGitDir, fastCommonDir); ok {
			branch = b
		} else if sym, err := runGitReadOnly(ctx, cleanDir, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
			branch = strings.TrimSpace(sym)
		}
	} else {
		if sym, err := runGitReadOnly(ctx, cleanDir, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
			branch = strings.TrimSpace(sym)
		}
	}
	var localSHA string
	if branch != "" {
		if fastOK && !hasReftable(fastCommonDir) {
			if sha, ok := resolveRefSHAFast(fastCommonDir, "refs/heads/"+branch); ok {
				localSHA = sha
			}
		} else if out, err := runGitReadOnly(ctx, cleanDir, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}"); err == nil {
			localSHA = strings.TrimSpace(out)
		}
	} else if fastOK && !hasReftable(fastCommonDir) {
		if _, sha, ok := readHeadStateFast(fastGitDir, fastCommonDir); ok {
			localSHA = sha
		}
	} else if out, err := runGitReadOnly(ctx, cleanDir, "rev-parse", "--verify", "HEAD^{commit}"); err == nil {
		localSHA = strings.TrimSpace(out)
	}
	res := &LatestRefResolution{
		Branch:   branch,
		Relation: RefRelationNoRemote,
		LocalSHA: localSHA,
	}
	if branch == "" {
		return res, nil
	}
	if fastOK {
		if refNames, ok := listRefNamesUnderPrefixFast(fastCommonDir, LocalNodeTrackingBase); ok && len(refNames) == 0 {
			return res, nil
		}
	}
	out, err := runGitReadOnly(ctx, cleanDir, "for-each-ref", "--format=%(refname)%1f%(objectname)%1f%(creatordate:iso-strict)", LocalNodeTrackingBase)
	if err != nil || strings.TrimSpace(out) == "" {
		return res, nil
	}
	prefix := LocalNodeTrackingBase + "/"
	headTarget := "heads/" + branch
	wipTarget := "wip/" + branch
	var cands []peerBranchCandidate
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 3)
		if len(parts) < 2 {
			continue
		}
		fullRef, sha := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		committedAt := ""
		if len(parts) > 2 {
			committedAt = normalizeTimestampUTC(parts[2])
		}
		if !strings.HasPrefix(fullRef, prefix) || sha == "" {
			continue
		}
		rest := strings.TrimPrefix(fullRef, prefix)
		nodeID, sub, ok := strings.Cut(rest, "/")
		if !ok || nodeID == "" || (selfNodeID != "" && nodeID == selfNodeID) {
			continue
		}
		switch sub {
		case headTarget:
			cands = append(cands, peerBranchCandidate{ref: fullRef, sha: sha, nodeID: nodeID, isWIP: false, committedAt: committedAt})
		case wipTarget:
			if includeWIP {
				cands = append(cands, peerBranchCandidate{ref: fullRef, sha: sha, nodeID: nodeID, isWIP: true, committedAt: committedAt})
			}
		}
	}
	if len(cands) == 0 {
		return res, nil
	}
	bySHA := make(map[string]peerBranchCandidate, len(cands))
	for _, c := range cands {
		prev, exists := bySHA[c.sha]
		if !exists || preferPeerCandidate(c, prev) {
			bySHA[c.sha] = c
		}
	}
	unique := make([]peerBranchCandidate, 0, len(bySHA))
	for _, c := range bySHA {
		unique = append(unique, c)
	}
	sort.Slice(unique, func(i, j int) bool { return preferPeerCandidate(unique[i], unique[j]) })

	if localSHA != "" {
		allAncestorsOfLocal := true
		for _, c := range unique {
			if !isAncestor(ctx, cleanDir, c.sha, localSHA) {
				allAncestorsOfLocal = false
				break
			}
		}
		if allAncestorsOfLocal {
			res.Relation = RefRelationUpToDate
			res.BestSHA = localSHA
			if match, ok := bySHA[localSHA]; ok {
				res.BestRef = match.ref
				res.SourceNodeID = match.nodeID
				res.IsWIP = match.isWIP
			} else {
				res.BestRef = "refs/heads/" + branch
			}
			return res, nil
		}
	}

	var dominator *peerBranchCandidate
	for i := range unique {
		cand := unique[i]
		if localSHA != "" && (cand.sha == localSHA || !isAncestor(ctx, cleanDir, localSHA, cand.sha)) {
			continue
		}
		dominatesAll := true
		for j := range unique {
			if i == j {
				continue
			}
			if !isAncestor(ctx, cleanDir, unique[j].sha, cand.sha) {
				dominatesAll = false
				break
			}
		}
		if dominatesAll {
			dominator = &cand
			break
		}
	}
	if dominator != nil {
		res.Relation = RefRelationFastForward
		res.BestRef = dominator.ref
		res.BestSHA = dominator.sha
		res.SourceNodeID = dominator.nodeID
		res.IsWIP = dominator.isWIP
		return res, nil
	}

	res.Relation = RefRelationDiverged
	peerSet := make(map[string]bool)
	for _, c := range cands {
		if localSHA != "" && isAncestor(ctx, cleanDir, c.sha, localSHA) {
			continue
		}
		strictlyBehindOther := false
		for _, u := range unique {
			if u.sha != c.sha && isAncestor(ctx, cleanDir, c.sha, u.sha) {
				strictlyBehindOther = true
				break
			}
		}
		if !strictlyBehindOther {
			peerSet[c.nodeID] = true
		}
	}
	if len(peerSet) > 0 {
		peers := make([]string, 0, len(peerSet))
		for id := range peerSet {
			peers = append(peers, id)
		}
		sort.Strings(peers)
		res.DivergedPeers = peers
	}
	return res, nil
}

func collectRemoteWIPPeers(ctx context.Context, dir, branch, selfNodeID string) []string {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return nil
	}
	var lines []string
	fastUsed := false
	if _, commonDir, ok := resolveGitDirsFast(dir); ok {
		if refNames, fastOK := listRefNamesUnderPrefixFast(commonDir, LocalNodeTrackingBase); fastOK {
			lines = refNames
			fastUsed = true
		}
	}
	if !fastUsed {
		out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname)", LocalNodeTrackingBase)
		if err != nil || strings.TrimSpace(out) == "" {
			return nil
		}
		lines = strings.Split(out, "\n")
	}
	if len(lines) == 0 {
		return nil
	}
	prefix := LocalNodeTrackingBase + "/"
	wipTarget := "wip/" + branch
	seen := make(map[string]bool)
	for _, line := range lines {
		ref := strings.TrimSpace(line)
		if !strings.HasPrefix(ref, prefix) {
			continue
		}
		rest := strings.TrimPrefix(ref, prefix)
		nodeID, sub, ok := strings.Cut(rest, "/")
		if !ok || nodeID == "" || (selfNodeID != "" && nodeID == selfNodeID) {
			continue
		}
		if sub == wipTarget {
			seen[nodeID] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	peers := make([]string, 0, len(seen))
	for id := range seen {
		peers = append(peers, id)
	}
	sort.Strings(peers)
	return peers
}

type CheckoutOptions struct {
	TargetDir, UpstreamURL, UpstreamCredEnv                                                                  string
	AllowUpstream                                                                                            *bool
	RelayURL, RemoteName, RefNamespace, SelfNodeID, BearerToken, RelayCredEnv, FromRef, Branch, ExpectedRoot string
}
type CheckoutResult struct {
	TargetDir     string `json:"targetDir"`
	ClonedFrom    string `json:"clonedFrom"`
	OriginURL     string `json:"originUrl,omitempty"`
	RelayURL      string `json:"relayUrl,omitempty"`
	CurrentBranch string `json:"currentBranch,omitempty"`
	HeadSHA       string `json:"headSha,omitempty"`
	RootCommit    string `json:"rootCommit,omitempty"`
}

func CheckoutProject(ctx context.Context, opts CheckoutOptions) (*CheckoutResult, error) {
	targetDir := strings.TrimSpace(opts.TargetDir)
	if targetDir == "" {
		return nil, newError(ErrCodeCheckoutFailed, "targetDir is required", nil)
	}
	upstreamURL, relayURL := strings.TrimSpace(opts.UpstreamURL), strings.TrimSpace(opts.RelayURL)
	if upstreamURL == "" && relayURL == "" {
		return nil, newError(ErrCodeCheckoutFailed, "at least one of upstreamUrl or relayUrl is required", nil)
	}
	if upstreamURL != "" {
		if err := ValidateRemoteURL(upstreamURL); err != nil {
			return nil, err
		}
	}
	if relayURL != "" {
		if err := ValidateRemoteURL(relayURL); err != nil {
			return nil, err
		}
	}
	remoteName := cmp.Or(strings.TrimSpace(opts.RemoteName), DefaultRemoteName)
	if err := ValidateRemoteName(remoteName); err != nil {
		return nil, err
	}
	ns, err := NormalizeRefNamespace(opts.RefNamespace)
	if err != nil {
		return nil, err
	}
	if err := ValidateCredEnvVar(opts.UpstreamCredEnv); err != nil {
		return nil, err
	}
	if err := ValidateCredEnvVar(opts.RelayCredEnv); err != nil {
		return nil, err
	}
	if opts.SelfNodeID != "" {
		if err := ValidateNodeID(opts.SelfNodeID); err != nil {
			return nil, err
		}
	}
	if opts.FromRef != "" {
		if err := ValidateRefName(strings.TrimSpace(opts.FromRef)); err != nil {
			return nil, err
		}
	}
	if opts.Branch != "" {
		if err := ValidateBranchName(strings.TrimSpace(opts.Branch)); err != nil {
			return nil, err
		}
	}
	if opts.ExpectedRoot != "" {
		if err := ValidateRootCommit(opts.ExpectedRoot); err != nil {
			return nil, err
		}
	}
	createdTarget := false
	if st, statErr := os.Stat(targetDir); statErr == nil {
		if !st.IsDir() {
			return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("target path %q already exists and is not a directory", targetDir), nil)
		}
		entries, rErr := os.ReadDir(targetDir)
		if rErr != nil {
			return nil, rErr
		}
		if len(entries) > 0 {
			return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("target directory %q is not empty", targetDir), nil)
		}
	} else if !os.IsNotExist(statErr) {
		return nil, statErr
	} else {
		createdTarget = true
	}
	cleanupTarget := func() {
		if createdTarget {
			_ = os.RemoveAll(targetDir)
		} else {
			if entries, err := os.ReadDir(targetDir); err == nil {
				for _, e := range entries {
					_ = os.RemoveAll(filepath.Join(targetDir, e.Name()))
				}
			}
		}
	}
	allowUpstream, clonedFrom := opts.AllowUpstream == nil || *opts.AllowUpstream, ""
	if upstreamURL != "" && allowUpstream {
		upEnv, err := prepareGitAuth(gitAuthConfig{CredEnvVar: opts.UpstreamCredEnv})
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Clean(targetDir)), 0o755); err != nil {
			upEnv.cleanup()
			return nil, err
		}
		_, cloneErr := runGit(ctx, "", upEnv.extraEnv, upEnv.secrets, "clone", "--", upstreamURL, targetDir)
		upEnv.cleanup()
		if cloneErr == nil {
			clonedFrom = "upstream"
		} else {
			cleanupTarget()
			if relayURL == "" {
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("upstream clone failed: %s", cloneErr.Error()), cloneErr)
			}
		}
	}
	if clonedFrom == "" {
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return nil, err
		}
		if _, err := runGit(ctx, targetDir, nil, nil, "init", "-b", "main"); err != nil {
			if _, err2 := runGit(ctx, targetDir, nil, nil, "init"); err2 != nil {
				cleanupTarget()
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("init target repo failed: %s", err2.Error()), err2)
			}
		}
		if upstreamURL != "" {
			if _, err := runGit(ctx, targetDir, nil, nil, "remote", "add", "origin", upstreamURL); err != nil {
				cleanupTarget()
				return nil, err
			}
		}
		clonedFrom = "relay"
	}
	fetchedIncludingSelf := false
	if relayURL != "" {
		if err := EnsureSyncRemote(ctx, targetDir, remoteName, relayURL); err != nil {
			cleanupTarget()
			return nil, err
		}
		fetchSelfID := opts.SelfNodeID
		zzIf(fromRefTargetsNode(strings.TrimSpace(opts.FromRef), ns, opts.SelfNodeID), func() { fetchSelfID, fetchedIncludingSelf = "", true })
		if _, err := FetchNodeRefs(ctx, FetchOptions{Dir: targetDir, SelfNodeID: fetchSelfID, RemoteName: remoteName, RefNamespace: ns, BearerToken: opts.BearerToken, CredEnvVar: opts.RelayCredEnv}); err != nil {
			if clonedFrom == "relay" {
				cleanupTarget()
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("fetch from relay failed: %s", err.Error()), err)
			}
		}
		if clonedFrom == "relay" && strings.TrimSpace(opts.FromRef) == "" && fetchSelfID != "" {
			if _, _, ok := pickDefaultRelayCheckout(ctx, targetDir); !ok {
				if _, err := FetchNodeRefs(ctx, FetchOptions{Dir: targetDir, SelfNodeID: "", RemoteName: remoteName, RefNamespace: ns, BearerToken: opts.BearerToken, CredEnvVar: opts.RelayCredEnv}); err == nil {
					fetchedIncludingSelf = true
				}
			}
		}
	}
	if opts.ExpectedRoot != "" {
		if err := verifyLocalRootCommit(ctx, targetDir, opts.ExpectedRoot); err != nil {
			cleanupTarget()
			return nil, err
		}
	}
	if fromRef := strings.TrimSpace(opts.FromRef); fromRef != "" {
		resolvedSHA, inferredBranch, err := resolveCheckoutRef(ctx, targetDir, fromRef, ns)
		if err != nil {
			cleanupTarget()
			return nil, err
		}
		if targetBranch := cmp.Or(strings.TrimSpace(opts.Branch), inferredBranch); targetBranch != "" {
			if _, err := runGit(ctx, targetDir, nil, nil, "checkout", "-B", targetBranch, resolvedSHA, "--"); err != nil {
				cleanupTarget()
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("checkout branch %q at %s failed: %s", targetBranch, fromRef, err.Error()), err)
			}
		} else {
			if _, err := runGit(ctx, targetDir, nil, nil, "checkout", "--detach", resolvedSHA, "--"); err != nil {
				cleanupTarget()
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("checkout %s failed: %s", fromRef, err.Error()), err)
			}
		}
	} else if clonedFrom == "relay" {
		if branch, ref, ok := pickDefaultRelayCheckout(ctx, targetDir); ok {
			zzIf(opts.Branch != "", func() { branch = strings.TrimSpace(opts.Branch) })
			if _, err := runGit(ctx, targetDir, nil, nil, "checkout", "-B", branch, ref, "--"); err != nil {
				cleanupTarget()
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("initial relay checkout failed: %s", err.Error()), err)
			}
		}
	}
	zzIf(fetchedIncludingSelf && opts.SelfNodeID != "", func() { pruneLocalRefPrefix(ctx, targetDir, LocalNodeTrackingBase+"/"+opts.SelfNodeID) })
	probe, err := ProbeRepo(ctx, targetDir)
	if err != nil {
		return nil, err
	}
	rootCommit := probe.RootCommit
	if expected := strings.TrimSpace(opts.ExpectedRoot); expected != "" && probe.HasRootCommits() {
		rootCommit = expected
	}
	res := &CheckoutResult{TargetDir: probe.RepoRoot, ClonedFrom: clonedFrom, OriginURL: probe.OriginURL, RelayURL: SanitizeURL(relayURL), CurrentBranch: probe.CurrentBranch, HeadSHA: probe.HeadSHA, RootCommit: rootCommit}
	zzIf(res.TargetDir == "", func() { res.TargetDir = evalCleanPath(targetDir) })
	return res, nil
}
func resolveCheckoutRef(ctx context.Context, dir, fromRef, ns string) (sha string, inferredBranch string, err error) {
	candidates, nsPrefix := []string{fromRef}, ns+"/"
	if strings.HasPrefix(fromRef, nsPrefix) {
		mapped := LocalNodeTrackingBase + "/" + strings.TrimPrefix(fromRef, nsPrefix)
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(fromRef, UpstreamRefsPrefix+"/") {
		mapped := LocalUpstreamTrackingBase + "/" + strings.TrimPrefix(fromRef, UpstreamRefsPrefix+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(fromRef, "pebble/") {
		candidates = append(candidates, LocalNodeTrackingBase+"/"+strings.TrimPrefix(fromRef, "pebble/"))
	}
	if strings.HasPrefix(fromRef, "pebble-upstream/") {
		candidates = append(candidates, LocalUpstreamTrackingBase+"/"+strings.TrimPrefix(fromRef, "pebble-upstream/"))
	}
	if !strings.HasPrefix(fromRef, "refs/") {
		candidates = append(candidates, "refs/heads/"+fromRef, "refs/remotes/origin/"+fromRef, LocalUpstreamTrackingBase+"/heads/"+fromRef)
	}
	for _, cand := range candidates {
		if out, rErr := runGitReadOnly(ctx, dir, "rev-parse", "--verify", cand+"^{commit}"); rErr == nil && strings.TrimSpace(out) != "" {
			return strings.TrimSpace(out), inferBranchFromRef(cand), nil
		}
	}
	if !strings.HasPrefix(fromRef, "refs/") {
		if out, rErr := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", LocalNodeTrackingBase); rErr == nil {
			var matchSHA string
			for _, line := range strings.Split(out, "\n") {
				if fields := strings.Fields(line); len(fields) == 2 && inferBranchFromRef(fields[0]) == fromRef {
					if matchSHA == "" {
						matchSHA = fields[1]
					} else if matchSHA != fields[1] {
						return "", "", newError(ErrCodeInvalidRef, fmt.Sprintf("branch %q is ambiguous across multiple nodes; specify full ref", fromRef), nil)
					}
				}
			}
			if matchSHA != "" {
				return matchSHA, fromRef, nil
			}
		}
	}
	return "", "", newError(ErrCodeInvalidRef, fmt.Sprintf("ref %q could not be resolved", fromRef), errors.New("ref not found"))
}
func fromRefTargetsNode(fromRef, ns, nodeID string) bool {
	if fromRef == "" || nodeID == "" {
		return false
	}
	return strings.HasPrefix(fromRef, ns+"/"+nodeID+"/") || strings.HasPrefix(fromRef, LocalNodeTrackingBase+"/"+nodeID+"/") || strings.HasPrefix(fromRef, "pebble/"+nodeID+"/")
}
func inferBranchFromRef(ref string) string {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		return strings.TrimPrefix(ref, "refs/heads/")
	case strings.HasPrefix(ref, "refs/remotes/origin/"):
		return strings.TrimPrefix(ref, "refs/remotes/origin/")
	case strings.HasPrefix(ref, LocalUpstreamTrackingBase+"/heads/"):
		return strings.TrimPrefix(ref, LocalUpstreamTrackingBase+"/heads/")
	case strings.HasPrefix(ref, LocalNodeTrackingBase+"/"):
		rest := strings.TrimPrefix(ref, LocalNodeTrackingBase+"/")
		if _, sub, ok := strings.Cut(rest, "/"); ok && strings.HasPrefix(sub, "heads/") {
			return strings.TrimPrefix(sub, "heads/")
		}
	}
	return ""
}
func pickDefaultRelayCheckout(ctx context.Context, dir string) (branch, ref string, ok bool) {
	if sym, err := runGitReadOnly(ctx, dir, "symbolic-ref", "-q", LocalUpstreamTrackingBase+"/HEAD"); err == nil {
		target := strings.TrimSpace(sym)
		if b := strings.TrimPrefix(target, LocalUpstreamTrackingBase+"/heads/"); b != "" {
			if _, vErr := runGitReadOnly(ctx, dir, "rev-parse", "--verify", target+"^{commit}"); vErr == nil {
				return b, target, true
			}
		}
	}
	for _, want := range []string{"main", "master"} {
		cand := LocalUpstreamTrackingBase + "/heads/" + want
		if _, err := runGitReadOnly(ctx, dir, "rev-parse", "--verify", cand+"^{commit}"); err == nil {
			return want, cand, true
		}
	}
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--sort=-creatordate", "--format=%(refname)", LocalNodeTrackingBase)
	if err != nil || strings.TrimSpace(out) == "" {
		return "", "", false
	}
	var firstBranch, firstRef string
	for _, line := range strings.Split(out, "\n") {
		r := strings.TrimSpace(line)
		b := inferBranchFromRef(r)
		if b == "" {
			continue
		}
		if b == "main" || b == "master" {
			return b, r, true
		}
		zzIf(firstRef == "", func() { firstBranch, firstRef = b, r })
	}
	if firstRef != "" {
		return firstBranch, firstRef, true
	}
	return "", "", false
}
