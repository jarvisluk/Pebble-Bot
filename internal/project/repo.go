package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RepoProbe summarizes the Git identity, working-tree state, and lock state of a local directory.
type RepoProbe struct {
	IsGit           bool   `json:"isGit"`
	RepoRoot        string `json:"repoRoot,omitempty"`
	CommonDir       string `json:"commonDir,omitempty"`
	GitDir          string `json:"gitDir,omitempty"`
	RootCommit      string `json:"rootCommit,omitempty"`
	CanonicalOrigin string `json:"canonicalOrigin,omitempty"`
	OriginURL       string `json:"originUrl,omitempty"`
	DefaultBranch   string `json:"defaultBranch,omitempty"`
	CurrentBranch   string `json:"currentBranch,omitempty"`
	HeadSHA         string `json:"headSha,omitempty"`
	Dirty           bool   `json:"dirty"`
	BusyOp          string `json:"busyOp,omitempty"`
}

// ProbeRepo inspects dir as a Git working tree without mutating repository state or taking optional locks.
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

	repoRoot := evalCleanPath(strings.TrimSpace(lines[0]))
	commonDir := resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[1]))
	gitDir := resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[2]))

	probe := &RepoProbe{
		IsGit:     true,
		RepoRoot:  repoRoot,
		CommonDir: commonDir,
		GitDir:    gitDir,
	}

	if _, busyOp := isGitDirBusy(gitDir, commonDir); busyOp != "" {
		probe.BusyOp = busyOp
	}

	if originURL, err := runGitReadOnly(ctx, repoRoot, "config", "--get", "remote.origin.url"); err == nil && strings.TrimSpace(originURL) != "" {
		rawOrigin := strings.TrimSpace(originURL)
		probe.OriginURL = SanitizeURL(rawOrigin)
		probe.CanonicalOrigin = CanonicalOriginURL(rawOrigin)
	}

	if headSHA, err := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD"); err == nil {
		probe.HeadSHA = strings.TrimSpace(headSHA)
	}
	if branch, err := runGitReadOnly(ctx, repoRoot, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		probe.CurrentBranch = strings.TrimSpace(branch)
	}

	probe.DefaultBranch = detectLocalDefaultBranch(ctx, repoRoot, probe.CurrentBranch)

	if probe.HeadSHA != "" {
		if roots, err := runGitReadOnly(ctx, repoRoot, "rev-list", "--max-parents=0", "--first-parent", "HEAD", "--"); err == nil {
			probe.RootCommit = lastNonEmptyLine(roots)
		}
		if probe.RootCommit == "" {
			if roots, err := runGitReadOnly(ctx, repoRoot, "rev-list", "--max-parents=0", "HEAD", "--"); err == nil {
				probe.RootCommit = lastNonEmptyLine(roots)
			}
		}
	}

	if st, err := runGitReadOnly(ctx, repoRoot, "status", "--porcelain", "--untracked-files=normal"); err == nil {
		probe.Dirty = strings.TrimSpace(st) != ""
	}

	return probe, nil
}

func resolveRelativeGitPath(baseDir, raw string) string {
	if raw == "" {
		return ""
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(baseDir, raw)
	}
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

// ComputeRefsDigest computes a deterministic SHA-256 digest of all local branches and tags
// (refs/heads and refs/tags). Returns empty string when the repository has no refs/commits yet.
func ComputeRefsDigest(ctx context.Context, dir string) (string, error) {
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

// IsRepoBusy detects active Git locks or in-progress interactive operations
// (index.lock, rebase, merge, cherry-pick, revert, bisect, packed-refs.lock)
// using the repository's resolved --git-dir (supporting linked worktrees).
func IsRepoBusy(dir string) (bool, string) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return false, ""
	}
	out, err := runGitReadOnly(context.Background(), cleanDir, "rev-parse", "--git-dir", "--git-common-dir")
	if err != nil {
		return false, ""
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 2 {
		return false, ""
	}
	gitDir := resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[0]))
	commonDir := resolveRelativeGitPath(cleanDir, strings.TrimSpace(lines[1]))
	return isGitDirBusy(gitDir, commonDir)
}

func isGitDirBusy(gitDir, commonDir string) (bool, string) {
	checks := [][2]string{
		{"index.lock", "index_lock"},
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"MERGE_HEAD", "merge"},
		{"CHERRY_PICK_HEAD", "cherry_pick"},
		{"REVERT_HEAD", "revert"},
		{"BISECT_LOG", "bisect"},
	}
	for _, chk := range checks {
		if _, err := os.Stat(filepath.Join(gitDir, chk[0])); err == nil {
			return true, chk[1]
		}
	}
	commonChecks := [][2]string{
		{"packed-refs.lock", "packed_refs_lock"},
		{"shallow.lock", "shallow_lock"},
	}
	if commonDir != "" {
		for _, chk := range commonChecks {
			if _, err := os.Stat(filepath.Join(commonDir, chk[0])); err == nil {
				return true, chk[1]
			}
		}
	}
	return false, ""
}

// EnsureSyncRemote creates or updates remoteName (default "pebble") to remoteURL
// without ever modifying or overwriting the repository's "origin" remote.
func EnsureSyncRemote(ctx context.Context, dir, remoteName, remoteURL string) error {
	name := strings.TrimSpace(remoteName)
	if name == "" {
		name = DefaultRemoteName
	}
	if err := ValidateRemoteName(name); err != nil {
		return err
	}
	remoteURL = strings.TrimSpace(remoteURL)
	if err := ValidateRemoteURL(remoteURL); err != nil {
		return err
	}
	if _, err := runGitReadOnly(ctx, dir, "rev-parse", "--git-dir"); err != nil {
		return newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", dir), ErrNotGitRepo)
	}

	cur, err := runGitReadOnly(ctx, dir, "config", "--get", "remote."+name+".url")
	if err != nil {
		_, err = runGit(ctx, dir, nil, nil, "remote", "add", name, remoteURL)
		return err
	}
	if strings.TrimSpace(cur) == remoteURL {
		return nil
	}
	_, err = runGit(ctx, dir, nil, nil, "remote", "set-url", name, remoteURL)
	return err
}

// PushOptions configures PushNodeRefs.
type PushOptions struct {
	Dir          string
	NodeID       string
	RemoteName   string // default: "pebble" (must never be "origin")
	RemoteURL    string // optional: ensures sync remote before pushing
	RefNamespace string // default: "refs/nodes"
	BearerToken  string // ephemeral HTTP Bearer token (never persisted to .git/config)
	CredEnvVar   string // optional env var name for external Git relay auth
	ShadowWIP    bool   // optional tracked-file dirty snapshot pushed to <ns>/<nodeID>/wip/<branch>
	ExpectedRoot string // optional: reject push if local repo root commit mismatches
}

// PushResult summarizes the result of PushNodeRefs.
type PushResult struct {
	Pushed     bool     `json:"pushed"`
	Deferred   bool     `json:"deferred,omitempty"`
	BusyOp     string   `json:"busyOp,omitempty"`
	RefsDigest string   `json:"refsDigest,omitempty"`
	PushedRefs []string `json:"pushedRefs,omitempty"`
	WIPRef     string   `json:"wipRef,omitempty"`
	WIPSkipped int      `json:"wipSkippedSensitive,omitempty"`
	RootCommit string   `json:"rootCommit,omitempty"`
}

// PushNodeRefs pushes all local branches and tags into the node's isolated ref namespace
// (<refNamespace>/<nodeID>/heads/* and <refNamespace>/<nodeID>/tags/*), optionally
// capturing a Shadow WIP commit of tracked modified files (excluding sensitive paths).
// If the repository is busy (e.g. rebase or index.lock), PushNodeRefs returns a structured
// Deferred result instead of failing or contending on locks.
func PushNodeRefs(ctx context.Context, opts PushOptions) (*PushResult, error) {
	if err := ValidateNodeID(opts.NodeID); err != nil {
		return nil, err
	}
	ns, err := NormalizeRefNamespace(opts.RefNamespace)
	if err != nil {
		return nil, err
	}
	remoteName := strings.TrimSpace(opts.RemoteName)
	if remoteName == "" {
		remoteName = DefaultRemoteName
	}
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

	if _, err := runGitReadOnly(ctx, opts.Dir, "rev-parse", "--git-dir"); err != nil {
		return nil, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", opts.Dir), ErrNotGitRepo)
	}

	if busy, op := IsRepoBusy(opts.Dir); busy {
		return &PushResult{
			Pushed:   false,
			Deferred: true,
			BusyOp:   op,
		}, nil
	}

	if opts.ExpectedRoot != "" {
		if err := verifyLocalRootCommit(ctx, opts.Dir, opts.ExpectedRoot); err != nil {
			return nil, err
		}
	}

	digest, err := ComputeRefsDigest(ctx, opts.Dir)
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

	refspecs := []string{
		fmt.Sprintf("+refs/heads/*:%s/%s/heads/*", ns, opts.NodeID),
		fmt.Sprintf("+refs/tags/*:%s/%s/tags/*", ns, opts.NodeID),
	}

	res := &PushResult{
		RefsDigest: digest,
	}
	if roots, rErr := runGitReadOnly(ctx, opts.Dir, "rev-list", "--max-parents=0", "--first-parent", "HEAD", "--"); rErr == nil {
		res.RootCommit = lastNonEmptyLine(roots)
	}

	if opts.ShadowWIP {
		wipRef, skipped, created, wipErr := captureShadowWIP(ctx, opts.Dir, opts.NodeID)
		if wipErr != nil {
			return nil, wipErr
		}
		res.WIPSkipped = skipped
		if created {
			res.WIPRef = wipRef
		}
		refspecs = append(refspecs, fmt.Sprintf("+%s/*:%s/%s/wip/*", LocalWIPRefPrefix, ns, opts.NodeID))
	}

	authEnv, err := prepareGitAuth(gitAuthConfig{
		BearerToken: opts.BearerToken,
		CredEnvVar:  opts.CredEnvVar,
	})
	if err != nil {
		return nil, err
	}
	defer authEnv.cleanup()

	pushArgs := append([]string{"push", "--prune", remoteName}, refspecs...)
	if _, err := runGit(ctx, opts.Dir, authEnv.extraEnv, authEnv.secrets, pushArgs...); err != nil {
		return nil, err
	}

	res.Pushed = true
	res.PushedRefs = collectLocalNodePushTargets(ctx, opts.Dir, ns, opts.NodeID, opts.ShadowWIP)
	return res, nil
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
	return newError(
		ErrCodeRootCommitMismatch,
		fmt.Sprintf("local repository root commit does not match expected %s", expectedRoot),
		ErrRootCommitMismatch,
	)
}

func collectLocalNodePushTargets(ctx context.Context, dir, ns, nodeID string, includeWIP bool) []string {
	var targets []string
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
				ref := strings.TrimSpace(line)
				if strings.HasPrefix(ref, strip) {
					targets = append(targets, fmt.Sprintf("%s/%s/wip/%s", ns, nodeID, strings.TrimPrefix(ref, strip)))
				}
			}
		}
	}
	return targets
}

// captureShadowWIP snapshots tracked dirty working-tree modifications into
// refs/pebble/wip/<branch> using an isolated temp GIT_INDEX_FILE rooted at the repository
// toplevel, strictly excluding untracked files and sensitive paths (IsSensitiveGitPath).
// Never touches the user's working tree or real Git index.
func captureShadowWIP(ctx context.Context, dir, nodeID string) (wipRef string, skippedSensitive int, created bool, err error) {
	repoRoot, err := runGitReadOnly(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(repoRoot) == "" {
		return "", 0, false, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not inside a git work tree", dir), ErrNotGitRepo)
	}
	repoRoot = evalCleanPath(strings.TrimSpace(repoRoot))

	headSHA, headErr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD")
	if headErr != nil || strings.TrimSpace(headSHA) == "" {
		return "", 0, false, nil
	}
	headSHA = strings.TrimSpace(headSHA)

	branch, bErr := runGitReadOnly(ctx, repoRoot, "symbolic-ref", "--short", "-q", "HEAD")
	branch = strings.TrimSpace(branch)
	if bErr != nil || branch == "" || ValidateRefName(LocalWIPRefPrefix+"/"+branch) != nil {
		branch = "detached"
	}
	wipRef = LocalWIPRefPrefix + "/" + branch

	// Prune stale WIP refs for inactive branches and any D/F-conflicting ancestor/descendant
	// refs (e.g. switching between "feat" and "feat/sub") before writing wipRef.
	pruneStaleAndConflictingWIPRefs(ctx, repoRoot, branch)

	tmpDir, err := os.MkdirTemp("", "pebble-wip-*")
	if err != nil {
		return "", 0, false, err
	}
	defer os.RemoveAll(tmpDir)
	_ = os.Chmod(tmpDir, 0o700)

	gitEnv := []string{
		"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index"),
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_AUTHOR_NAME=Pebble WIP",
		"GIT_AUTHOR_EMAIL=pebble@local",
		"GIT_COMMITTER_NAME=Pebble WIP",
		"GIT_COMMITTER_EMAIL=pebble@local",
	}

	if _, err := runGit(ctx, repoRoot, gitEnv, nil, "read-tree", headSHA); err != nil {
		return "", 0, false, err
	}
	// Stage ONLY tracked modifications/deletions (`git add -u`); untracked files are never included.
	if _, err := runGit(ctx, repoRoot, gitEnv, nil, "add", "-u"); err != nil {
		return "", 0, false, err
	}

	// Inspect modified tracked paths and fail closed if the diff list exceeds our safety cap.
	diffOut, truncated, err := runGitRaw(ctx, repoRoot, gitEnv, 4<<20, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--name-only", "-z", headSHA)
	if err != nil {
		return "", 0, false, err
	}
	if truncated {
		return "", 0, false, newError(ErrCodePayloadTooLarge, "shadow wip changed file list exceeded safety cap; refusing snapshot", ErrPayloadTooLarge)
	}
	var blocked []string
	for _, raw := range bytes.Split(diffOut, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		rel := string(raw)
		if IsSensitiveGitPath(rel) {
			blocked = append(blocked, rel)
		}
	}
	if len(blocked) > 0 {
		skippedSensitive = len(blocked)
		resetArgs := append([]string{"reset", "-q", headSHA, "--"}, blocked...)
		if _, err := runGit(ctx, repoRoot, gitEnv, nil, resetArgs...); err != nil {
			return "", skippedSensitive, false, err
		}
	}

	// Check if any non-sensitive tracked changes remain relative to HEAD.
	remOut, _, err := runGitRaw(ctx, repoRoot, gitEnv, 1<<20, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--name-only", headSHA)
	if err != nil {
		return "", skippedSensitive, false, err
	}
	if len(bytes.TrimSpace(remOut)) == 0 {
		// Working tree has no non-sensitive tracked changes; clean up any stale local WIP ref.
		_, _ = runGit(ctx, repoRoot, nil, nil, "update-ref", "-d", wipRef)
		return wipRef, skippedSensitive, false, nil
	}

	treeSHA, err := runGit(ctx, repoRoot, gitEnv, nil, "write-tree")
	if err != nil {
		return "", skippedSensitive, false, err
	}
	commitMsg := fmt.Sprintf("pebble wip snapshot (%s)", nodeID)
	commitSHA, err := runGit(ctx, repoRoot, gitEnv, nil, "commit-tree", treeSHA, "-p", headSHA, "-m", commitMsg)
	if err != nil {
		return "", skippedSensitive, false, err
	}
	if _, err := runGit(ctx, repoRoot, nil, nil, "update-ref", wipRef, commitSHA); err != nil {
		return "", skippedSensitive, false, err
	}
	return wipRef, skippedSensitive, true, nil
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
		if dfConflict || !activeBranches[b] {
			_, _ = runGit(ctx, repoRoot, nil, nil, "update-ref", "-d", ref)
		}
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

// FetchOptions configures FetchNodeRefs.
type FetchOptions struct {
	Dir             string
	SelfNodeID      string // skip self node refs when fetching into refs/remotes/pebble/*
	RemoteName      string // default: "pebble" (must never be "origin")
	RemoteURL       string // optional: ensures sync remote before fetching
	RefNamespace    string // default: "refs/nodes"
	BearerToken     string // ephemeral HTTP Bearer token (never persisted)
	CredEnvVar      string // optional env var name for external Git relay auth
	SkipUpstream    bool   // when false (default), also fetches +refs/upstream/*:refs/remotes/pebble-upstream/*
	AutoFastForward string // "off" (default) | "non_current" | "clean_current"
	AutoFFSource    string // optional ref prefix restricting AutoFF candidates (e.g. "refs/remotes/pebble-upstream/heads")
}

// FastForwardAction records a single local branch updated by AutoFastForward.
type FastForwardAction struct {
	Branch  string `json:"branch"`
	FromSHA string `json:"fromSha"`
	ToSHA   string `json:"toSha"`
	Source  string `json:"source"`
}

// FetchResult summarizes the result of FetchNodeRefs.
type FetchResult struct {
	Fetched       bool                `json:"fetched"`
	Deferred      bool                `json:"deferred,omitempty"`
	BusyOp        string              `json:"busyOp,omitempty"`
	UpdatedRefs   []string            `json:"updatedRefs,omitempty"`
	FastForwarded []FastForwardAction `json:"fastForwarded,omitempty"`
	SkippedFF     []string            `json:"skippedFf,omitempty"`
}

// FetchNodeRefs fetches peer node refs into refs/remotes/pebble/* (skipping SelfNodeID)
// and upstream mirror refs into refs/remotes/pebble-upstream/*, never modifying local
// branches or the working tree unless AutoFastForward is explicitly enabled and safe.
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
	remoteName := strings.TrimSpace(opts.RemoteName)
	if remoteName == "" {
		remoteName = DefaultRemoteName
	}
	if err := ValidateRemoteName(remoteName); err != nil {
		return nil, err
	}
	if err := ValidateAutoFastForward(opts.AutoFastForward); err != nil {
		return nil, err
	}
	if err := ValidateCredEnvVar(opts.CredEnvVar); err != nil {
		return nil, err
	}

	if _, err := runGitReadOnly(ctx, opts.Dir, "rev-parse", "--git-dir"); err != nil {
		return nil, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", opts.Dir), ErrNotGitRepo)
	}

	if busy, op := IsRepoBusy(opts.Dir); busy {
		return &FetchResult{
			Fetched:  false,
			Deferred: true,
			BusyOp:   op,
		}, nil
	}

	if strings.TrimSpace(opts.RemoteURL) != "" {
		if err := EnsureSyncRemote(ctx, opts.Dir, remoteName, opts.RemoteURL); err != nil {
			return nil, err
		}
	}

	beforeRefs := snapshotTrackingRefs(ctx, opts.Dir)

	authEnv, err := prepareGitAuth(gitAuthConfig{
		BearerToken: opts.BearerToken,
		CredEnvVar:  opts.CredEnvVar,
	})
	if err != nil {
		return nil, err
	}
	defer authEnv.cleanup()

	fetchArgs := []string{
		"fetch", "--prune", "--no-tags", remoteName,
		fmt.Sprintf("+%s/*:%s/*", ns, LocalNodeTrackingBase),
	}
	if opts.SelfNodeID != "" {
		fetchArgs = append(fetchArgs, fmt.Sprintf("^%s/%s/*", ns, opts.SelfNodeID))
	}
	if !opts.SkipUpstream {
		fetchArgs = append(fetchArgs, fmt.Sprintf("+%s/*:%s/*", UpstreamRefsPrefix, LocalUpstreamTrackingBase))
	}

	if _, err := runGit(ctx, opts.Dir, authEnv.extraEnv, authEnv.secrets, fetchArgs...); err != nil {
		return nil, err
	}

	// Ensure no stale self-node tracking refs linger under refs/remotes/pebble/<selfNodeID>/*.
	if opts.SelfNodeID != "" {
		pruneLocalRefPrefix(ctx, opts.Dir, LocalNodeTrackingBase+"/"+opts.SelfNodeID)
	}

	afterRefs := snapshotTrackingRefs(ctx, opts.Dir)
	var updated []string
	for ref, sha := range afterRefs {
		if prev, ok := beforeRefs[ref]; !ok || prev != sha {
			updated = append(updated, ref)
		}
	}
	sort.Strings(updated)

	res := &FetchResult{
		Fetched:     true,
		UpdatedRefs: updated,
	}

	ffMode := strings.ToLower(strings.TrimSpace(opts.AutoFastForward))
	if ffMode == AutoFFNonCurrent || ffMode == AutoFFCleanCurrent {
		ff, skipped := applyAutoFastForward(ctx, opts.Dir, ffMode, strings.TrimSpace(opts.AutoFFSource))
		res.FastForwarded = ff
		res.SkippedFF = skipped
	}

	return res, nil
}

func snapshotTrackingRefs(ctx context.Context, dir string) map[string]string {
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)",
		LocalNodeTrackingBase, LocalUpstreamTrackingBase)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	m := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			m[fields[0]] = fields[1]
		}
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
	ref string
	sha string
}

func applyAutoFastForward(ctx context.Context, dir, mode, sourcePrefix string) ([]FastForwardAction, []string) {
	currentBranch, _ := runGitReadOnly(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD")
	currentBranch = strings.TrimSpace(currentBranch)
	checkedOutElsewhere := listWorktreeBranches(ctx, dir, currentBranch)

	localBranches := make(map[string]string)
	if out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && strings.HasPrefix(fields[0], "refs/heads/") {
				localBranches[strings.TrimPrefix(fields[0], "refs/heads/")] = fields[1]
			}
		}
	}
	if len(localBranches) == 0 {
		return nil, nil
	}

	candidatesByBranch := collectFFCandidates(ctx, dir, sourcePrefix)

	names := make([]string, 0, len(localBranches))
	for b := range localBranches {
		names = append(names, b)
	}
	sort.Strings(names)

	var actions []FastForwardAction
	var skipped []string

	for _, b := range names {
		localSHA := localBranches[b]
		cands := candidatesByBranch[b]
		if len(cands) == 0 {
			continue
		}

		// Find a unique remote tip that is a strict descendant of localSHA AND an ancestor-dominating
		// descendant of all other remote tips for branch b (refusing to guess when peers diverged).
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
			st, stErr := runGitReadOnly(ctx, dir, "status", "--porcelain")
			if stErr != nil || strings.TrimSpace(st) != "" {
				skipped = append(skipped, b)
				continue
			}
			if _, err := runGit(ctx, dir, nil, nil, "merge", "--ff-only", best.sha); err != nil {
				skipped = append(skipped, b)
				continue
			}
			actions = append(actions, FastForwardAction{
				Branch:  b,
				FromSHA: localSHA,
				ToSHA:   best.sha,
				Source:  best.ref,
			})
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
		actions = append(actions, FastForwardAction{
			Branch:  b,
			FromSHA: localSHA,
			ToSHA:   best.sha,
			Source:  best.ref,
		})
	}
	return actions, skipped
}

func listWorktreeBranches(ctx context.Context, dir, currentBranch string) map[string]bool {
	out, err := runGitReadOnly(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	res := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "branch refs/heads/") {
			b := strings.TrimPrefix(line, "branch refs/heads/")
			if b != "" && b != currentBranch {
				res[b] = true
			}
		}
	}
	return res
}

func collectFFCandidates(ctx context.Context, dir, sourcePrefix string) map[string][]ffCandidate {
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)",
		LocalUpstreamTrackingBase+"/heads", LocalNodeTrackingBase)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	normSource := strings.TrimRight(sourcePrefix, "/")
	res := make(map[string][]ffCandidate)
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
			if ok && strings.HasPrefix(sub, "heads/") {
				branch = strings.TrimPrefix(sub, "heads/")
			}
		}
		if branch != "" {
			res[branch] = append(res[branch], ffCandidate{ref: ref, sha: sha})
		}
	}
	return res
}

func pickUniqueFFTarget(ctx context.Context, dir, localSHA string, cands []ffCandidate) (best ffCandidate, ok bool, diverged bool) {
	// Deduplicate by SHA while keeping deterministic source ref preference (upstream first).
	bySHA := make(map[string]ffCandidate, len(cands))
	for _, c := range cands {
		prev, exists := bySHA[c.sha]
		if !exists || (strings.HasPrefix(c.ref, LocalUpstreamTrackingBase+"/") && !strings.HasPrefix(prev.ref, LocalUpstreamTrackingBase+"/")) {
			bySHA[c.sha] = c
		}
	}

	unique := make([]ffCandidate, 0, len(bySHA))
	for _, c := range bySHA {
		unique = append(unique, c)
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i].ref < unique[j].ref })

	// Look for a tip that dominates every other remote tip AND strictly descends from localSHA.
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

	// No single dominator: distinguish "already up-to-date/ahead locally" from true divergence.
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

func isAncestor(ctx context.Context, dir, ancestor, descendant string) bool {
	if ancestor == descendant {
		return true
	}
	_, err := runGitReadOnly(ctx, dir, "merge-base", "--is-ancestor", ancestor, descendant)
	return err == nil
}

// CheckoutOptions configures CheckoutProject for setting up a new local working copy
// with dual-remote separation (origin = upstream, pebble = sync relay).
type CheckoutOptions struct {
	TargetDir       string
	UpstreamURL     string // optional upstream URL; becomes "origin"
	UpstreamCredEnv string // optional env var for upstream auth
	AllowUpstream   *bool  // default true: prefer cloning from upstream when reachable
	RelayURL        string // Hub mirror or external relay URL; becomes "pebble" (or RemoteName)
	RemoteName      string // default: "pebble" (must never be "origin")
	RefNamespace    string // default: "refs/nodes"
	SelfNodeID      string // optional: skip self when fetching relay refs
	BearerToken     string // ephemeral bearer token for Hub Smart HTTP relay
	RelayCredEnv    string // optional env var for external relay auth
	FromRef         string // optional ref or SHA to check out (supports mirror ref names too)
	Branch          string // optional local branch name to create at FromRef
	ExpectedRoot    string // optional: verify root commit matches project
}

// CheckoutResult summarizes a completed CheckoutProject operation.
type CheckoutResult struct {
	TargetDir     string `json:"targetDir"`
	ClonedFrom    string `json:"clonedFrom"` // "upstream" | "relay"
	OriginURL     string `json:"originUrl,omitempty"`
	RelayURL      string `json:"relayUrl,omitempty"`
	CurrentBranch string `json:"currentBranch,omitempty"`
	HeadSHA       string `json:"headSha,omitempty"`
	RootCommit    string `json:"rootCommit,omitempty"`
}

// CheckoutProject clones a project into TargetDir (preferring UpstreamURL when reachable
// and permitted, else falling back to RelayURL), preserves dual remotes (origin = UpstreamURL,
// pebble = RelayURL without writing tokens to .git/config), fetches relay refs, and checks out
// FromRef when specified.
func CheckoutProject(ctx context.Context, opts CheckoutOptions) (*CheckoutResult, error) {
	targetDir := strings.TrimSpace(opts.TargetDir)
	if targetDir == "" {
		return nil, newError(ErrCodeCheckoutFailed, "targetDir is required", nil)
	}
	upstreamURL := strings.TrimSpace(opts.UpstreamURL)
	relayURL := strings.TrimSpace(opts.RelayURL)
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
	remoteName := strings.TrimSpace(opts.RemoteName)
	if remoteName == "" {
		remoteName = DefaultRemoteName
	}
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

	// Ensure TargetDir does not already contain files.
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

	allowUpstream := opts.AllowUpstream == nil || *opts.AllowUpstream
	clonedFrom := ""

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
		if fromRefTargetsNode(strings.TrimSpace(opts.FromRef), ns, opts.SelfNodeID) {
			fetchSelfID = ""
			fetchedIncludingSelf = true
		}
		if _, err := FetchNodeRefs(ctx, FetchOptions{
			Dir:          targetDir,
			SelfNodeID:   fetchSelfID,
			RemoteName:   remoteName,
			RefNamespace: ns,
			BearerToken:  opts.BearerToken,
			CredEnvVar:   opts.RelayCredEnv,
		}); err != nil {
			if clonedFrom == "relay" {
				cleanupTarget()
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("fetch from relay failed: %s", err.Error()), err)
			}
		}
		// If cloning from relay with no explicit FromRef and only SelfNodeID has refs on the relay,
		// fetch including SelfNodeID temporarily so the initial checkout can succeed.
		if clonedFrom == "relay" && strings.TrimSpace(opts.FromRef) == "" && fetchSelfID != "" {
			if _, _, ok := pickDefaultRelayCheckout(ctx, targetDir); !ok {
				if _, err := FetchNodeRefs(ctx, FetchOptions{
					Dir:          targetDir,
					SelfNodeID:   "",
					RemoteName:   remoteName,
					RefNamespace: ns,
					BearerToken:  opts.BearerToken,
					CredEnvVar:   opts.RelayCredEnv,
				}); err == nil {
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
		targetBranch := strings.TrimSpace(opts.Branch)
		if targetBranch == "" {
			targetBranch = inferredBranch
		}
		if targetBranch != "" {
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
			if opts.Branch != "" {
				branch = strings.TrimSpace(opts.Branch)
			}
			if _, err := runGit(ctx, targetDir, nil, nil, "checkout", "-B", branch, ref, "--"); err != nil {
				cleanupTarget()
				return nil, newError(ErrCodeCheckoutFailed, fmt.Sprintf("initial relay checkout failed: %s", err.Error()), err)
			}
		}
	}

	if fetchedIncludingSelf && opts.SelfNodeID != "" {
		pruneLocalRefPrefix(ctx, targetDir, LocalNodeTrackingBase+"/"+opts.SelfNodeID)
	}

	probe, err := ProbeRepo(ctx, targetDir)
	if err != nil {
		return nil, err
	}
	res := &CheckoutResult{
		TargetDir:     probe.RepoRoot,
		ClonedFrom:    clonedFrom,
		OriginURL:     probe.OriginURL,
		RelayURL:      SanitizeURL(relayURL),
		CurrentBranch: probe.CurrentBranch,
		HeadSHA:       probe.HeadSHA,
		RootCommit:    probe.RootCommit,
	}
	if res.TargetDir == "" {
		res.TargetDir = evalCleanPath(targetDir)
	}
	return res, nil
}

func resolveCheckoutRef(ctx context.Context, dir, fromRef, ns string) (sha string, inferredBranch string, err error) {
	candidates := []string{fromRef}

	// Map mirror-side refs cleanly onto local tracking refs.
	nsPrefix := ns + "/"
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
	// Bare branch name fallbacks.
	if !strings.HasPrefix(fromRef, "refs/") {
		candidates = append(candidates,
			"refs/heads/"+fromRef,
			"refs/remotes/origin/"+fromRef,
			LocalUpstreamTrackingBase+"/heads/"+fromRef,
		)
	}

	for _, cand := range candidates {
		if out, rErr := runGitReadOnly(ctx, dir, "rev-parse", "--verify", cand+"^{commit}"); rErr == nil && strings.TrimSpace(out) != "" {
			return strings.TrimSpace(out), inferBranchFromRef(cand), nil
		}
	}

	// Fallback: search refs/remotes/pebble/*/heads/<fromRef> using exact branch name match.
	if !strings.HasPrefix(fromRef, "refs/") {
		if out, rErr := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", LocalNodeTrackingBase); rErr == nil {
			var matchSHA string
			for _, line := range strings.Split(out, "\n") {
				fields := strings.Fields(line)
				if len(fields) == 2 && inferBranchFromRef(fields[0]) == fromRef {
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
	return strings.HasPrefix(fromRef, ns+"/"+nodeID+"/") ||
		strings.HasPrefix(fromRef, LocalNodeTrackingBase+"/"+nodeID+"/") ||
		strings.HasPrefix(fromRef, "pebble/"+nodeID+"/")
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
		if firstRef == "" {
			firstBranch = b
			firstRef = r
		}
	}
	if firstRef != "" {
		return firstBranch, firstRef, true
	}
	return "", "", false
}
