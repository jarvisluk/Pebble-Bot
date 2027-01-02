package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	LocalTaskBaseRefPrefix        = "refs/pebble/base"
	LocalTaskCheckpointRefPrefix  = "refs/pebble/checkpoints"
	MirrorTaskBaseSubPrefix       = "tasks/base"
	MirrorTaskCheckpointSubPrefix = "tasks/checkpoints"
	DetachedWorktreeWIPSubPrefix  = "detached"
	WIPCleanDigest                = "clean"
)

type LinkedWorktreeInfo struct {
	Path     string `json:"path"`
	HeadSHA  string `json:"headSha,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Detached bool   `json:"detached,omitempty"`
	Prunable bool   `json:"prunable,omitempty"`
	Bare     bool   `json:"bare,omitempty"`
	IsMain   bool   `json:"isMain,omitempty"`
}

// ListWorktrees returns all worktrees registered on the repository containing dir.
// The first non-bare entry (or the entry matching the main repo root) has IsMain=true.
func ListWorktrees(ctx context.Context, dir string) ([]LinkedWorktreeInfo, error) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return nil, newError(ErrCodeInvalidConfig, "directory path is required", nil)
	}
	out, err := runGitReadOnly(ctx, cleanDir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var entries []LinkedWorktreeInfo
	var cur *LinkedWorktreeInfo
	flush := func() {
		if cur != nil && cur.Path != "" {
			cur.Path = evalCleanPath(cur.Path)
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
			cur = &LinkedWorktreeInfo{Path: strings.TrimSpace(strings.TrimPrefix(line, "worktree "))}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "HEAD "):
			cur.HeadSHA = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		case strings.HasPrefix(line, "branch refs/heads/"):
			cur.Branch = strings.TrimSpace(strings.TrimPrefix(line, "branch refs/heads/"))
		case line == "detached":
			cur.Detached = true
		case line == "bare":
			cur.Bare = true
		case strings.HasPrefix(line, "prunable"):
			cur.Prunable = true
		}
	}
	flush()
	if len(entries) > 0 {
		entries[0].IsMain = true
	}
	return entries, nil
}

// ListLinkedWorktrees returns only non-main, non-bare, accessible linked worktrees.
func ListLinkedWorktrees(ctx context.Context, dir string) ([]LinkedWorktreeInfo, error) {
	all, err := ListWorktrees(ctx, dir)
	if err != nil {
		return nil, err
	}
	out := make([]LinkedWorktreeInfo, 0, max(0, len(all)-1))
	for _, wt := range all {
		if wt.IsMain || wt.Bare || wt.Prunable || wt.Path == "" {
			continue
		}
		if info, statErr := os.Stat(wt.Path); statErr != nil || !info.IsDir() {
			continue
		}
		out = append(out, wt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// ComputeSyncRefsDigest computes a deterministic digest of local refs that participate in sync.
// When includeTaskRefs is true, task baseline and checkpoint refs (refs/pebble/base, refs/pebble/checkpoints)
// are included alongside refs/heads and refs/tags.
func ComputeSyncRefsDigest(ctx context.Context, dir string, includeTaskRefs bool) (string, error) {
	if !includeTaskRefs {
		return ComputeRefsDigest(ctx, dir)
	}
	prefixes := []string{"refs/heads", "refs/tags", LocalTaskBaseRefPrefix, LocalTaskCheckpointRefPrefix}
	if digest, ok := computeRefsDigestFast(dir, prefixes); ok {
		return digest, nil
	}
	if _, err := runGitReadOnly(ctx, dir, "rev-parse", "--git-dir"); err != nil {
		return "", newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not a git repository", dir), ErrNotGitRepo)
	}
	args := append([]string{"for-each-ref", "--format=%(refname) %(objectname)"}, prefixes...)
	out, err := runGitReadOnly(ctx, dir, args...)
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

func sanitizeWIPSegment(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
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
	for len(s) >= 5 && strings.EqualFold(s[len(s)-5:], ".lock") {
		s = s[:len(s)-5]
	}
	s = strings.Trim(s, ".")
	s = strings.TrimLeft(s, "-")
	if s == "" {
		return "worktree"
	}
	return s
}

func worktreeWIPKey(wt LinkedWorktreeInfo) string {
	if !wt.Detached && wt.Branch != "" && ValidateRefName(LocalWIPRefPrefix+"/"+wt.Branch) == nil {
		return wt.Branch
	}
	if wt.IsMain {
		return DetachedWorktreeWIPSubPrefix
	}
	return DetachedWorktreeWIPSubPrefix + "/" + sanitizeWIPSegment(filepath.Base(wt.Path))
}

func isWorktreeInternalExcludedPath(rel string) bool {
	p := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return false
	}
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "" || p == "." {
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

func isWorktreeWIPSkippedPath(rel string) bool {
	return IsSensitiveGitPath(rel) || isWorktreeInternalExcludedPath(rel) || IsExcludedBuildArtifactPath(rel)
}

// ComputeWorktreesWIPDigest computes a fast change-detection digest across the main worktree
// (when includeMain is true) and all linked worktrees (when includeLinked is true).
// Returns WIPCleanDigest when all watched worktrees have no syncable uncommitted changes.
func ComputeWorktreesWIPDigest(ctx context.Context, dir string, includeMain, includeLinked bool) (string, error) {
	if !includeMain && !includeLinked {
		return WIPCleanDigest, nil
	}
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return "", newError(ErrCodeInvalidConfig, "directory path is required", nil)
	}
	if includeMain {
		if busy, op := IsRepoBusy(cleanDir); busy {
			return "", newError(ErrCodeRepoBusy, op, ErrRepoBusy)
		}
	}
	all, err := ListWorktrees(ctx, cleanDir)
	if err != nil {
		// Fallback to main dir only if worktree list fails.
		if !includeMain {
			return WIPCleanDigest, nil
		}
		all = []LinkedWorktreeInfo{{Path: evalCleanPath(cleanDir), IsMain: true}}
	}
	targets := make([]LinkedWorktreeInfo, 0, len(all))
	for _, wt := range all {
		if wt.Bare || wt.Prunable || wt.Path == "" {
			continue
		}
		if wt.IsMain && !includeMain {
			continue
		}
		if !wt.IsMain && !includeLinked {
			continue
		}
		if info, serr := os.Stat(wt.Path); serr != nil || !info.IsDir() {
			continue
		}
		targets = append(targets, wt)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Path < targets[j].Path })
	if len(targets) == 0 {
		return WIPCleanDigest, nil
	}
	h := sha256.New()
	dirtyAny := false
	for _, wt := range targets {
		if !wt.IsMain {
			if busy, _ := IsRepoBusy(wt.Path); busy {
				// Avoid triggering spurious pushes while a linked worktree has a lock/rebase active.
				h.Write([]byte("busy:"))
				h.Write([]byte(worktreeWIPKey(wt)))
				h.Write([]byte{'\n'})
				continue
			}
		}
		out, _, serr := runGitRaw(ctx, wt.Path, []string{"GIT_OPTIONAL_LOCKS=0"}, 4<<20, "status", "--porcelain=v1", "--untracked-files=normal", "-z")
		if serr != nil {
			if wt.IsMain {
				return "", serr
			}
			continue
		}
		if len(out) == 0 {
			continue
		}
		wtKey := worktreeWIPKey(wt)
		tokens := bytes.Split(out, []byte{0})
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if len(tok) < 4 {
				continue
			}
			xy := string(tok[:2])
			relPath := string(tok[3:])
			// In porcelain -z, rename/copy entries have an extra NUL-terminated original path token.
			if (xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C') && i+1 < len(tokens) {
				i++
			}
			if isWorktreeWIPSkippedPath(relPath) {
				continue
			}
			dirtyAny = true
			h.Write([]byte(wtKey))
			h.Write([]byte{0})
			h.Write([]byte(wt.HeadSHA))
			h.Write([]byte{0})
			h.Write([]byte(xy))
			h.Write([]byte{0})
			h.Write([]byte(relPath))
			h.Write([]byte{0})
			fullPath := filepath.Join(wt.Path, filepath.FromSlash(relPath))
			if info, lerr := os.Lstat(fullPath); lerr == nil {
				fmt.Fprintf(h, "%d:%d:%d", info.Mode(), info.Size(), info.ModTime().UnixNano())
			} else {
				h.Write([]byte("deleted"))
			}
			h.Write([]byte{'\n'})
		}
	}
	if !dirtyAny {
		return WIPCleanDigest, nil
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type worktreeWIPCaptureOptions struct {
	IncludeMain            bool
	IncludeMainUntracked   bool
	IncludeLinked          bool
	IncludeLinkedUntracked bool
	MaxFileBytes           int64
	MaxUntrackedFiles      int
}

type worktreeWIPCaptureResult struct {
	MainWIPRef       string
	WorktreeWIPRefs  []string
	SkippedSensitive int
	UntrackedCount   int
	SkippedLarge     int
}

func captureWorktreesShadowWIP(ctx context.Context, dir, nodeID string, opts worktreeWIPCaptureOptions) (worktreeWIPCaptureResult, error) {
	var total worktreeWIPCaptureResult
	if !opts.IncludeMain && !opts.IncludeLinked {
		return total, nil
	}
	repoRoot, err := runGitReadOnly(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(repoRoot) == "" {
		return total, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not inside a git work tree", dir), ErrNotGitRepo)
	}
	repoRoot = evalCleanPath(strings.TrimSpace(repoRoot))
	all, listErr := ListWorktrees(ctx, repoRoot)
	if listErr != nil || len(all) == 0 {
		all = []LinkedWorktreeInfo{{Path: repoRoot, IsMain: true}}
	}

	activeKeys := make(map[string]bool, len(all))
	busyKeys := make(map[string]bool)
	for _, wt := range all {
		if wt.Bare || wt.Prunable || wt.Path == "" {
			continue
		}
		if wt.IsMain && !opts.IncludeMain {
			continue
		}
		if !wt.IsMain && !opts.IncludeLinked {
			continue
		}
		if info, serr := os.Stat(wt.Path); serr != nil || !info.IsDir() {
			continue
		}
		key := worktreeWIPKey(wt)
		activeKeys[key] = true
		if !wt.IsMain {
			if busy, _ := IsRepoBusy(wt.Path); busy {
				busyKeys[key] = true
				continue
			}
		}
		includeUntracked := opts.IncludeLinkedUntracked
		if wt.IsMain {
			includeUntracked = opts.IncludeMainUntracked
		}
		singleRes, sErr := captureSingleWorktreeWIP(ctx, wt.Path, nodeID, key, shadowWIPOptions{
			IncludeUntracked:  includeUntracked,
			MaxFileBytes:      opts.MaxFileBytes,
			MaxUntrackedFiles: opts.MaxUntrackedFiles,
		}, !wt.IsMain)
		if sErr != nil {
			if wt.IsMain {
				return total, sErr
			}
			// Do not block other worktrees or branch push if one linked worktree transiently failed.
			busyKeys[key] = true
			continue
		}
		total.SkippedSensitive += singleRes.SkippedSensitive
		total.UntrackedCount += singleRes.UntrackedCount
		total.SkippedLarge += singleRes.SkippedLarge
		if singleRes.Created && singleRes.WIPRef != "" {
			if wt.IsMain {
				total.MainWIPRef = singleRes.WIPRef
			} else {
				total.WorktreeWIPRefs = append(total.WorktreeWIPRefs, singleRes.WIPRef)
			}
		}
	}
	sort.Strings(total.WorktreeWIPRefs)
	pruneWorktreeWIPRefs(ctx, repoRoot, activeKeys, busyKeys)
	return total, nil
}

func captureSingleWorktreeWIP(ctx context.Context, wtDir, nodeID, wipKey string, opts shadowWIPOptions, excludeInternal bool) (shadowWIPResult, error) {
	var res shadowWIPResult
	repoRoot, err := runGitReadOnly(ctx, wtDir, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(repoRoot) == "" {
		return res, newError(ErrCodeNotGitRepo, fmt.Sprintf("%q is not inside a git work tree", wtDir), ErrNotGitRepo)
	}
	repoRoot = evalCleanPath(strings.TrimSpace(repoRoot))
	headSHA, headErr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD")
	if headErr != nil || strings.TrimSpace(headSHA) == "" {
		return res, nil
	}
	headSHA = strings.TrimSpace(headSHA)
	if wipKey == "" {
		branch, bErr := runGitReadOnly(ctx, repoRoot, "symbolic-ref", "--short", "-q", "HEAD")
		branch = strings.TrimSpace(branch)
		if bErr != nil || branch == "" || ValidateRefName(LocalWIPRefPrefix+"/"+branch) != nil {
			wipKey = DetachedWorktreeWIPSubPrefix
		} else {
			wipKey = branch
		}
	}
	res.WIPRef = LocalWIPRefPrefix + "/" + wipKey
	pruneConflictingWIPRefsForKey(ctx, repoRoot, wipKey)

	tmpDir, err := os.MkdirTemp("", "pebble-wip-*")
	if err != nil {
		return res, err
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
		return res, err
	}
	if _, err := runGit(ctx, repoRoot, gitEnv, nil, "add", "-u"); err != nil {
		return res, err
	}
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWIPFileBytes
	}
	maxFiles := opts.MaxUntrackedFiles
	if maxFiles <= 0 {
		maxFiles = DefaultMaxWIPUntrackedFiles
	}
	if opts.IncludeUntracked {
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
			if excludeInternal && isWorktreeInternalExcludedPath(rel) {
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
			end := min(i+addBatchSize, len(safeUntracked))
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
		if IsSensitiveGitPath(rel) || IsExcludedBuildArtifactPath(rel) {
			res.SkippedSensitive++
			blocked = append(blocked, rel)
			continue
		}
		if excludeInternal && isWorktreeInternalExcludedPath(rel) {
			blocked = append(blocked, rel)
			continue
		}
		if excludeInternal {
			fullPath := filepath.Join(repoRoot, filepath.FromSlash(rel))
			if info, lerr := os.Lstat(fullPath); lerr == nil && info.Mode().IsRegular() && info.Size() > maxBytes {
				res.SkippedLarge++
				blocked = append(blocked, rel)
				continue
			}
		}
	}
	if len(blocked) > 0 {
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
	treeSHA = strings.TrimSpace(treeSHA)
	// Reuse existing WIP commit if parent HEAD and tree SHA are identical to prevent ref/timestamp churn.
	if existingSHA, verr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", res.WIPRef+"^{commit}"); verr == nil && strings.TrimSpace(existingSHA) != "" {
		existingTree, terr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", res.WIPRef+"^{tree}")
		existingParent, perr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", res.WIPRef+"^")
		if terr == nil && perr == nil && strings.TrimSpace(existingTree) == treeSHA && strings.TrimSpace(existingParent) == headSHA {
			res.Created = true
			return res, nil
		}
	}
	commitMsg := fmt.Sprintf("pebble wip snapshot (%s)", nodeID)
	commitSHA, err := runGit(ctx, repoRoot, gitEnv, nil, "commit-tree", treeSHA, "-p", headSHA, "-m", commitMsg)
	if err != nil {
		return res, err
	}
	if curHead, curErr := runGitReadOnly(ctx, repoRoot, "rev-parse", "--verify", "HEAD"); curErr != nil || strings.TrimSpace(curHead) != headSHA {
		return res, nil
	}
	if _, err := runGit(ctx, repoRoot, nil, nil, "update-ref", res.WIPRef, strings.TrimSpace(commitSHA)); err != nil {
		return res, err
	}
	res.Created = true
	return res, nil
}

func pruneConflictingWIPRefsForKey(ctx context.Context, repoRoot, activeKey string) {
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
		if b == activeKey {
			continue
		}
		if strings.HasPrefix(b, activeKey+"/") || strings.HasPrefix(activeKey, b+"/") {
			_, _ = runGit(ctx, repoRoot, nil, nil, "update-ref", "-d", ref)
		}
	}
}

func pruneWorktreeWIPRefs(ctx context.Context, repoRoot string, activeKeys, busyKeys map[string]bool) {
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
		k := strings.TrimPrefix(ref, strip)
		if activeKeys[k] || busyKeys[k] {
			continue
		}
		_, _ = runGit(ctx, repoRoot, nil, nil, "update-ref", "-d", ref)
	}
}

type SyncedTaskWorktreeState struct {
	Found             bool   `json:"found"`
	SourceNodeID      string `json:"sourceNodeId,omitempty"`
	Branch            string `json:"branch,omitempty"`
	BaseRef           string `json:"baseRef,omitempty"`
	BaseSHA           string `json:"baseSha,omitempty"`
	HeadRef           string `json:"headRef,omitempty"`
	HeadSHA           string `json:"headSha,omitempty"`
	WIPRef            string `json:"wipRef,omitempty"`
	WIPSHA            string `json:"wipSha,omitempty"`
	CheckpointRef     string `json:"checkpointRef,omitempty"`
	CheckpointSHA     string `json:"checkpointSha,omitempty"`
	SnapshotRef       string `json:"snapshotRef,omitempty"`
	SnapshotSHA       string `json:"snapshotSha,omitempty"`
	HasUncommittedWIP bool   `json:"hasUncommittedWip,omitempty"`
	SyncedAt          string `json:"syncedAt,omitempty"`
}

type ResolveSyncedTaskWorktreeOptions struct {
	RepoDir      string
	IsBareMirror bool
	RefNamespace string
	SourceNodeID string
	TaskID       string
	Branch       string
	WorktreePath string
}

type syncedRefEntry struct {
	fullRef     string
	sha         string
	committedAt string
}

// ResolveSyncedTaskWorktree locates the latest cross-host synced git refs (branch commits,
// uncommitted WIP snapshot, task base ref, and task checkpoint ref) for an isolated worktree task.
// Works both against a local project working repository (reading refs/remotes/pebble/<node>/...)
// and directly against a Hub bare mirror (reading <refNamespace>/<node>/...).
func ResolveSyncedTaskWorktree(ctx context.Context, opts ResolveSyncedTaskWorktreeOptions) (*SyncedTaskWorktreeState, error) {
	repoDir := strings.TrimSpace(opts.RepoDir)
	if repoDir == "" {
		return nil, newError(ErrCodeInvalidConfig, "repoDir is required", nil)
	}
	ns, err := NormalizeRefNamespace(opts.RefNamespace)
	if err != nil {
		ns = DefaultRefNamespace
	}
	basePrefix := LocalNodeTrackingBase
	if opts.IsBareMirror {
		basePrefix = ns
	}
	out, err := runGitReadOnly(ctx, repoDir, "for-each-ref", "--format=%(refname)%1f%(objectname)%1f%(creatordate:iso-strict)", basePrefix)
	if err != nil {
		return nil, err
	}
	taskSeg := sanitizeWIPSegment(opts.TaskID)
	branch := strings.TrimSpace(opts.Branch)
	detachedKey := ""
	if strings.TrimSpace(opts.WorktreePath) != "" {
		detachedKey = DetachedWorktreeWIPSubPrefix + "/" + sanitizeWIPSegment(filepath.Base(strings.TrimSpace(opts.WorktreePath)))
	} else if taskSeg != "" {
		detachedKey = DetachedWorktreeWIPSubPrefix + "/" + taskSeg
	}

	type perNodeRefs struct {
		nodeID     string
		base       syncedRefEntry
		head       syncedRefEntry
		wip        syncedRefEntry
		checkpoint syncedRefEntry
		latestTS   string
	}
	byNode := make(map[string]*perNodeRefs)
	getNode := func(nid string) *perNodeRefs {
		p := byNode[nid]
		if p == nil {
			p = &perNodeRefs{nodeID: nid}
			byNode[nid] = p
		}
		return p
	}
	wantNode := strings.TrimSpace(opts.SourceNodeID)
	stripPrefix := basePrefix + "/"
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 3)
		if len(parts) < 2 {
			continue
		}
		fullRef := strings.TrimSpace(parts[0])
		sha := strings.TrimSpace(parts[1])
		ts := ""
		if len(parts) > 2 {
			ts = normalizeTimestampUTC(parts[2])
		}
		if !strings.HasPrefix(fullRef, stripPrefix) || sha == "" {
			continue
		}
		rest := strings.TrimPrefix(fullRef, stripPrefix)
		nid, sub, ok := strings.Cut(rest, "/")
		if !ok || nid == "" {
			continue
		}
		if wantNode != "" && !strings.EqualFold(nid, wantNode) {
			continue
		}
		ent := syncedRefEntry{fullRef: fullRef, sha: sha, committedAt: ts}
		record := func(dst *syncedRefEntry) {
			p := getNode(nid)
			*dst = ent
			if isAfterTimestamp(ts, p.latestTS) {
				p.latestTS = ts
			}
		}
		switch {
		case taskSeg != "" && sub == MirrorTaskBaseSubPrefix+"/"+taskSeg:
			p := getNode(nid)
			p.base = ent
			if isAfterTimestamp(ts, p.latestTS) {
				p.latestTS = ts
			}
		case taskSeg != "" && sub == MirrorTaskCheckpointSubPrefix+"/"+taskSeg:
			p := getNode(nid)
			p.checkpoint = ent
			if isAfterTimestamp(ts, p.latestTS) {
				p.latestTS = ts
			}
		case branch != "" && sub == "heads/"+branch:
			p := getNode(nid)
			p.head = ent
			if isAfterTimestamp(ts, p.latestTS) {
				p.latestTS = ts
			}
		case branch != "" && sub == "wip/"+branch:
			p := getNode(nid)
			p.wip = ent
			if isAfterTimestamp(ts, p.latestTS) {
				p.latestTS = ts
			}
		case detachedKey != "" && sub == "wip/"+detachedKey:
			p := getNode(nid)
			if p.wip.sha == "" {
				record(&p.wip)
			}
		}
	}

	var best *perNodeRefs
	for _, cand := range byNode {
		if cand.head.sha == "" && cand.wip.sha == "" && cand.checkpoint.sha == "" {
			continue
		}
		if best == nil {
			best = cand
			continue
		}
		// Prefer node with WIP/checkpoint/base specificity, then latest timestamp, then lexical nodeID.
		candScore := 0
		if cand.wip.sha != "" {
			candScore += 4
		}
		if cand.checkpoint.sha != "" {
			candScore += 2
		}
		if cand.base.sha != "" {
			candScore += 1
		}
		bestScore := 0
		if best.wip.sha != "" {
			bestScore += 4
		}
		if best.checkpoint.sha != "" {
			bestScore += 2
		}
		if best.base.sha != "" {
			bestScore += 1
		}
		if !equalTimestamp(cand.latestTS, best.latestTS) {
			if isAfterTimestamp(cand.latestTS, best.latestTS) {
				best = cand
			}
			continue
		}
		if candScore != bestScore {
			if candScore > bestScore {
				best = cand
			}
			continue
		}
		if strings.ToLower(cand.nodeID) < strings.ToLower(best.nodeID) {
			best = cand
		}
	}

	res := &SyncedTaskWorktreeState{Branch: branch}
	if best == nil {
		// Fallback for non-bare repos: check if branch was already auto-fast-forwarded into refs/heads/<branch>.
		if !opts.IsBareMirror && branch != "" {
			if sha, rerr := runGitReadOnly(ctx, repoDir, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}"); rerr == nil && strings.TrimSpace(sha) != "" {
				sha = strings.TrimSpace(sha)
				res.Found = true
				res.SourceNodeID = wantNode
				res.HeadRef = "refs/heads/" + branch
				res.HeadSHA = sha
				res.SnapshotRef = res.HeadRef
				res.SnapshotSHA = sha
				if ts, terr := runGitReadOnly(ctx, repoDir, "show", "-s", "--format=%cI", sha); terr == nil {
					res.SyncedAt = normalizeTimestampUTC(ts)
				}
				return res, nil
			}
		}
		return res, nil
	}

	res.Found = true
	res.SourceNodeID = best.nodeID
	res.BaseRef, res.BaseSHA = best.base.fullRef, best.base.sha
	res.HeadRef, res.HeadSHA = best.head.fullRef, best.head.sha
	res.WIPRef, res.WIPSHA = best.wip.fullRef, best.wip.sha
	res.CheckpointRef, res.CheckpointSHA = best.checkpoint.fullRef, best.checkpoint.sha

	// Select the freshest working snapshot among WIP, branch HEAD, and explicit checkpoint.
	snapRef, snapSHA, snapTS := best.head.fullRef, best.head.sha, best.head.committedAt
	if best.wip.sha != "" {
		wipStaleBehindHead := false
		if snapSHA != "" && !isAncestor(ctx, repoDir, snapSHA, best.wip.sha) {
			if wipParent, perr := runGitReadOnly(ctx, repoDir, "rev-parse", "--verify", best.wip.sha+"^"); perr == nil {
				wipParent = strings.TrimSpace(wipParent)
				if wipParent != "" && wipParent != snapSHA && isAncestor(ctx, repoDir, wipParent, snapSHA) {
					wipStaleBehindHead = true
				}
			}
		}
		useWIP := !wipStaleBehindHead && (snapSHA == "" || isAncestor(ctx, repoDir, snapSHA, best.wip.sha) || !isAfterTimestamp(snapTS, best.wip.committedAt))
		if useWIP {
			snapRef, snapSHA, snapTS = best.wip.fullRef, best.wip.sha, best.wip.committedAt
		}
	}
	if best.checkpoint.sha != "" {
		if snapSHA == "" {
			snapRef, snapSHA, snapTS = best.checkpoint.fullRef, best.checkpoint.sha, best.checkpoint.committedAt
		} else if best.checkpoint.sha != snapSHA && !isAncestor(ctx, repoDir, best.checkpoint.sha, snapSHA) && isAfterTimestamp(best.checkpoint.committedAt, snapTS) {
			snapRef, snapSHA, snapTS = best.checkpoint.fullRef, best.checkpoint.sha, best.checkpoint.committedAt
		}
	}
	res.SnapshotRef = snapRef
	res.SnapshotSHA = snapSHA
	res.SyncedAt = best.latestTS
	if isAfterTimestamp(snapTS, res.SyncedAt) {
		res.SyncedAt = snapTS
	}
	// If HeadSHA is missing (e.g., detached worktree with WIP only), infer HeadSHA from WIP parent.
	if res.HeadSHA == "" && best.wip.sha != "" {
		if parent, perr := runGitReadOnly(ctx, repoDir, "rev-parse", "--verify", best.wip.sha+"^"); perr == nil && strings.TrimSpace(parent) != "" {
			res.HeadSHA = strings.TrimSpace(parent)
		}
	}
	// Check whether SnapshotSHA contains uncommitted tree differences beyond HeadSHA.
	if res.SnapshotSHA != "" && res.HeadSHA != "" && res.SnapshotSHA != res.HeadSHA {
		snapTree, err1 := runGitReadOnly(ctx, repoDir, "rev-parse", "--verify", res.SnapshotSHA+"^{tree}")
		headTree, err2 := runGitReadOnly(ctx, repoDir, "rev-parse", "--verify", res.HeadSHA+"^{tree}")
		if err1 == nil && err2 == nil && strings.TrimSpace(snapTree) != strings.TrimSpace(headTree) {
			res.HasUncommittedWIP = true
		}
	} else if res.SnapshotSHA != "" && res.HeadSHA == "" && res.SnapshotSHA == res.WIPSHA {
		res.HasUncommittedWIP = true
	}
	// Infer BaseSHA if not explicitly synced yet.
	if res.BaseSHA == "" {
		if res.CheckpointSHA != "" {
			if parent, perr := runGitReadOnly(ctx, repoDir, "rev-parse", "--verify", res.CheckpointSHA+"^"); perr == nil && strings.TrimSpace(parent) != "" {
				res.BaseSHA = strings.TrimSpace(parent)
			}
		}
		if res.BaseSHA == "" && res.HeadSHA != "" {
			for _, cand := range []string{
				basePrefix + "/" + best.nodeID + "/heads/main",
				basePrefix + "/" + best.nodeID + "/heads/master",
				LocalUpstreamTrackingBase + "/heads/main",
				LocalUpstreamTrackingBase + "/heads/master",
				"refs/upstream/heads/main",
				"refs/upstream/heads/master",
				"refs/heads/main",
				"refs/heads/master",
			} {
				if mb, merr := runGitReadOnly(ctx, repoDir, "merge-base", cand, res.HeadSHA); merr == nil && strings.TrimSpace(mb) != "" {
					res.BaseSHA = strings.TrimSpace(mb)
					break
				}
			}
		}
	}
	return res, nil
}
