package worktree

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type DiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}
type DiffResult struct {
	TaskID        string     `json:"taskId"`
	Branch        string     `json:"branch,omitempty"`
	WorktreePath  string     `json:"worktreePath,omitempty"`
	CheckpointRef string     `json:"checkpointRef,omitempty"`
	Files         []DiffFile `json:"files"`
	Patch         string     `json:"patch"`
	Truncated     bool       `json:"truncated,omitempty"`
}
type RollbackResult struct {
	TaskID          string `json:"taskId"`
	RolledBack      bool   `json:"rolledBack"`
	RemovedWorktree bool   `json:"removedWorktree,omitempty"`
	Branch          string `json:"branch,omitempty"`
	WorktreePath    string `json:"worktreePath,omitempty"`
}
type LandResult struct {
	TaskID          string   `json:"taskId"`
	Landed          bool     `json:"landed"`
	Clean           bool     `json:"clean,omitempty"`
	Branch          string   `json:"branch,omitempty"`
	TargetBranch    string   `json:"targetBranch,omitempty"`
	CommitSHA       string   `json:"commitSha,omitempty"`
	AppliedFiles    []string `json:"appliedFiles,omitempty"`
	Conflicts       []string `json:"conflicts,omitempty"`
	RemovedWorktree bool     `json:"removedWorktree,omitempty"`
	PreservedBranch bool     `json:"preservedBranch,omitempty"`
	Error           string   `json:"error,omitempty"`
}
type PrepareRequest struct {
	TaskID         string `json:"taskId"`
	StateDir       string `json:"stateDir,omitempty"`
	BaseDir        string `json:"baseDir"`
	Isolation      string `json:"isolation"`
	AutoWorktree   bool   `json:"autoWorktree,omitempty"`
	ExplicitBranch string `json:"branch,omitempty"`
	Title          string `json:"title,omitempty"`
	RippleID       string `json:"rippleId,omitempty"`
	Alias          string `json:"alias,omitempty"`
	IncludeDirty   bool   `json:"includeDirty,omitempty"`
	FromRef        string `json:"fromRef,omitempty"`
	RefNamespace   string `json:"refNamespace,omitempty"`
	SetupCmd       string `json:"setupCmd,omitempty"`
}
type PrepareResult struct {
	Isolation    string `json:"isolation"`
	WorktreePath string `json:"worktreePath,omitempty"`
	Branch       string `json:"branch,omitempty"`
	BaseRef      string `json:"baseRef,omitempty"`
	RepoRoot     string `json:"repoRoot,omitempty"`
	MainRepo     string `json:"mainRepo,omitempty"`
}

func Prepare(ctx context.Context, locker *Locker, req PrepareRequest) (*PrepareResult, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return nil, errors.New("taskId is required")
	}
	seg, iso, baseDir := SanitizeSegment(taskID), strings.ToLower(strings.TrimSpace(req.Isolation)), strings.TrimSpace(req.BaseDir)
	var preResolvedRepoRoot, preResolvedHeadSHA string
	if iso == "" && req.AutoWorktree && baseDir != "" {
		if repoRoot, ok := RepoTopLevel(ctx, baseDir); ok {
			preResolvedRepoRoot = repoRoot
			if headSHA, herr := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
				preResolvedHeadSHA = headSHA
				iso = IsolationWorktree
			}
		}
		iso = cmp.Or(iso, IsolationCurrent)
	}
	res := &PrepareResult{Isolation: iso}
	switch iso {
	case IsolationWorktree:
		if baseDir == "" {
			return nil, errors.New("workdir is required for worktree isolation")
		}
		if strings.TrimSpace(req.StateDir) == "" {
			return nil, errors.New("stateDir is required for worktree isolation")
		}
		repoRoot := preResolvedRepoRoot
		if repoRoot == "" {
			var ok bool
			repoRoot, ok = RepoTopLevel(ctx, baseDir)
			if !ok {
				return nil, fmt.Errorf("isolation %q requires workdir %q to be inside a git repository", IsolationWorktree, baseDir)
			}
		}
		mainRepo, ok := MainRepoRoot(ctx, repoRoot)
		zzIf(!ok, func() { mainRepo = repoRoot })
		res.RepoRoot, res.MainRepo = repoRoot, mainRepo
		unlockRepo := locker.Lock(mainRepo)
		headSHA := preResolvedHeadSHA
		if headSHA == "" {
			var err error
			headSHA, err = RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
			if err != nil || headSHA == "" {
				unlockRepo()
				return nil, fmt.Errorf("git repository %q has no HEAD commit for worktree isolation: %w", repoRoot, err)
			}
		}
		wtRoot := filepath.Join(req.StateDir, "worktrees")
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			unlockRepo()
			return nil, err
		}
		wtPath := filepath.Join(wtRoot, seg)
		branch, berr := ChooseTaskBranch(ctx, mainRepo, BranchNameOptions{TaskID: taskID, ExplicitBranch: req.ExplicitBranch, Title: req.Title, RippleID: req.RippleID, Alias: req.Alias})
		if berr != nil {
			unlockRepo()
			return nil, berr
		}
		baseRefName, startSHA := BaseRefName(taskID), headSHA
		if trimmedFrom := strings.TrimSpace(req.FromRef); trimmedFrom != "" {
			resolvedSHA, rerr := ResolveFromRef(ctx, repoRoot, trimmedFrom, req.RefNamespace)
			if rerr != nil {
				unlockRepo()
				return nil, rerr
			}
			startSHA = resolvedSHA
		} else if req.IncludeDirty {
			if statusOut, serr := RunGit(ctx, repoRoot, nil, "status", "--porcelain", "-unormal"); serr == nil && strings.TrimSpace(statusOut) != "" {
				if dirtyTree, terr := SnapshotWorkingTreeTree(ctx, repoRoot, headSHA); terr == nil && dirtyTree != "" {
					if headTree, _ := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", headSHA+"^{tree}"); dirtyTree != headTree {
						gitEnv := []string{"GIT_AUTHOR_NAME=Pebble", "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_NAME=Pebble", "GIT_COMMITTER_EMAIL=pebble@local"}
						if commitSHA, cerr := RunGit(ctx, repoRoot, gitEnv, "commit-tree", dirtyTree, "-p", headSHA, "-m", "pebble dirty base "+seg); cerr == nil && commitSHA != "" {
							startSHA = commitSHA
						}
					}
				}
			}
		}
		if _, err := RunGit(ctx, mainRepo, nil, "update-ref", baseRefName, startSHA); err != nil {
			unlockRepo()
			return nil, err
		}
		if _, err := RunGit(ctx, mainRepo, nil, "worktree", "add", "-b", branch, wtPath, startSHA); err != nil {
			cleanCtx, cleanCancel := DetachedGitContext(ctx, CleanupTimeout)
			_, _ = RunGit(cleanCtx, mainRepo, nil, "update-ref", "-d", baseRefName)
			cleanCancel()
			unlockRepo()
			return nil, err
		}
		res.WorktreePath, res.Branch, res.BaseRef = wtPath, branch, baseRefName
		unlockRepo()
		if strings.TrimSpace(req.SetupCmd) != "" {
			if err := RunSetupCmd(ctx, wtPath, req.SetupCmd); err != nil {
				_ = Cleanup(ctx, locker, CleanupRequest{TaskID: taskID, StateDir: req.StateDir, Isolation: IsolationWorktree, Workdir: baseDir, WorktreePath: wtPath, Branch: branch, BaseRef: baseRefName})
				return nil, fmt.Errorf("worktree setup command failed: %w", err)
			}
		}
	case IsolationCurrent:
		if repoRoot, ok := RepoTopLevel(ctx, baseDir); ok {
			mainRepo, ok := MainRepoRoot(ctx, repoRoot)
			zzIf(!ok, func() { mainRepo = repoRoot })
			res.RepoRoot, res.MainRepo = repoRoot, mainRepo
			unlockRepo := locker.Lock(mainRepo)
			headSHA, _ := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
			if _, err := SnapshotWorkingTreeRef(ctx, repoRoot, BaseRefName(taskID), headSHA, "pebble baseline "+taskID); err == nil {
				res.BaseRef = BaseRefName(taskID)
			}
			unlockRepo()
		}
	case IsolationTempDir:
		if strings.TrimSpace(req.StateDir) == "" {
			return nil, errors.New("stateDir is required for temp_dir isolation")
		}
		dir := filepath.Join(req.StateDir, "task-dirs", seg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		res.WorktreePath = dir
	}
	return res, nil
}

type CheckpointRequest struct {
	TaskID       string `json:"taskId"`
	Isolation    string `json:"isolation"`
	Workdir      string `json:"workdir,omitempty"`
	WorktreePath string `json:"worktreePath,omitempty"`
	BaseRef      string `json:"baseRef,omitempty"`
}

func resolveCheckpointRepo(ctx context.Context, req CheckpointRequest) (repoRoot, mainRepo string, err error) {
	switch req.Isolation {
	case IsolationWorktree:
		wtPath := strings.TrimSpace(req.WorktreePath)
		if wtPath == "" {
			return "", "", errors.New("isolated worktree path is empty")
		}
		root, ok := RepoTopLevel(ctx, wtPath)
		if !ok {
			return "", "", fmt.Errorf("isolated worktree %q is not an accessible git repository", wtPath)
		}
		main, ok := MainRepoRoot(ctx, root)
		zzIf(!ok, func() { main = root })
		return root, main, nil
	case IsolationCurrent:
		dir := strings.TrimSpace(req.Workdir)
		if dir == "" {
			return "", "", nil
		}
		root, ok := RepoTopLevel(ctx, dir)
		if !ok {
			return "", "", nil
		}
		main, ok := MainRepoRoot(ctx, root)
		zzIf(!ok, func() { main = root })
		return root, main, nil
	default:
		return "", "", nil
	}
}
func CaptureCheckpoint(ctx context.Context, locker *Locker, req CheckpointRequest) (string, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if req.Isolation != IsolationWorktree && req.Isolation != IsolationCurrent {
		return "", nil
	}
	repoRoot, mainRepo, err := resolveCheckpointRepo(ctx, req)
	if err != nil || repoRoot == "" {
		return "", err
	}
	unlockRepo := locker.Lock(mainRepo)
	defer unlockRepo()
	return captureCheckpointLocked(ctx, repoRoot, req.TaskID, req.BaseRef)
}
func captureCheckpointLocked(ctx context.Context, repoRoot, taskID, baseRef string) (string, error) {
	parentSHA, baseErr := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", BaseRefName(taskID))
	if baseErr != nil || parentSHA == "" {
		zzIf(baseRef != "", func() { parentSHA, _ = RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", baseRef) })
	}
	zzIf(parentSHA == "", func() { parentSHA, _ = RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD") })
	refName := CheckpointRefName(taskID)
	if _, err := SnapshotWorkingTreeRef(ctx, repoRoot, refName, parentSHA, "pebble checkpoint "+taskID); err != nil {
		return "", err
	}
	return refName, nil
}

type DiffRequest struct {
	TaskID        string `json:"taskId"`
	Isolation     string `json:"isolation"`
	Workdir       string `json:"workdir,omitempty"`
	WorktreePath  string `json:"worktreePath,omitempty"`
	Branch        string `json:"branch,omitempty"`
	BaseRef       string `json:"baseRef,omitempty"`
	CheckpointRef string `json:"checkpointRef,omitempty"`
}

func resolveDiffRepo(ctx context.Context, req DiffRequest) (string, error) {
	switch req.Isolation {
	case IsolationTempDir:
		return "", errors.New("temp_dir tasks do not have a git workspace")
	case IsolationWorktree:
		if strings.TrimSpace(req.WorktreePath) == "" {
			return "", errors.New("isolated task worktree has been removed")
		}
		if root, ok := RepoTopLevel(ctx, req.WorktreePath); ok {
			return root, nil
		}
		return "", errors.New("isolated task worktree is not an accessible git repository")
	default:
		for _, cand := range []string{req.WorktreePath, req.Workdir} {
			if strings.TrimSpace(cand) == "" {
				continue
			}
			if root, ok := RepoTopLevel(ctx, cand); ok {
				return root, nil
			}
		}
		return "", errors.New("task does not have an accessible git workspace")
	}
}
func parseASCIIIntBytes(b []byte) int {
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func nextZToken(rem []byte) (tok, next []byte, ok bool) {
	if len(rem) == 0 {
		return nil, nil, false
	}
	if idx := bytes.IndexByte(rem, 0); idx >= 0 {
		return rem[:idx], rem[idx+1:], true
	}
	return rem, nil, true
}

func internDiffStatus(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	switch b[0] {
	case 'M':
		return "M"
	case 'A':
		return "A"
	case 'D':
		return "D"
	case 'R':
		return "R"
	case 'C':
		return "C"
	case 'T':
		return "T"
	case 'U':
		return "U"
	case 'X':
		return "X"
	case 'B':
		return "B"
	default:
		return string(b[:1])
	}
}

func ParseRawNumstatZ(data []byte) ([]DiffFile, []string) {
	if len(data) == 0 {
		return []DiffFile{}, nil
	}
	est := bytes.Count(data, []byte{0}) / 3
	if est < 4 {
		est = 4
	}
	files := make([]DiffFile, 0, est)
	idxByPath := make(map[string]int, est)
	var gitlinks []string
	var gitlinkSeen map[string]bool

	for rem := data; len(rem) > 0; {
		tok, next, ok := nextZToken(rem)
		if !ok {
			break
		}
		rem = next
		if len(tok) == 0 {
			continue
		}
		if tok[0] == ':' {
			// Format: ":oldMode newMode oldHash newHash status" followed by NUL-terminated path.
			pathTok, next2, ok2 := nextZToken(rem)
			if !ok2 {
				break
			}
			rem = next2
			if len(pathTok) == 0 {
				continue
			}
			// Extract 5 space-separated fields from tok[1:] without allocating []string.
			s := tok[1:]
			var f [5][]byte
			fc := 0
			for len(s) > 0 && fc < 5 {
				for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
					s = s[1:]
				}
				if len(s) == 0 {
					break
				}
				j := 0
				for j < len(s) && s[j] != ' ' && s[j] != '\t' {
					j++
				}
				f[fc] = s[:j]
				fc++
				s = s[j:]
			}
			if fc >= 5 {
				stBytes := f[4]
				if len(stBytes) > 1 {
					stBytes = stBytes[:1]
				}
				st := internDiffStatus(stBytes)
				idx, exists := idxByPath[string(pathTok)]
				var p string
				if !exists {
					p = string(pathTok)
					idx = len(files)
					idxByPath[p] = idx
					files = append(files, DiffFile{Path: p, Status: st})
				} else {
					p = files[idx].Path
					files[idx].Status = st
				}
				if (len(f[0]) == 6 && string(f[0]) == "160000") || (len(f[1]) == 6 && string(f[1]) == "160000") {
					if gitlinkSeen == nil {
						gitlinkSeen = make(map[string]bool, 2)
					}
					if !gitlinkSeen[p] {
						gitlinkSeen[p] = true
						gitlinks = append(gitlinks, p)
					}
				}
			}
			continue
		}
		t1 := bytes.IndexByte(tok, '\t')
		if t1 < 0 {
			continue
		}
		rest := tok[t1+1:]
		t2 := bytes.IndexByte(rest, '\t')
		if t2 < 0 {
			continue
		}
		pathBytes := rest[t2+1:]
		if len(pathBytes) == 0 {
			continue
		}
		addBytes, delBytes := tok[:t1], rest[:t2]
		isBin := len(addBytes) == 1 && addBytes[0] == '-' && len(delBytes) == 1 && delBytes[0] == '-'
		adds, dels := 0, 0
		if !isBin {
			adds = parseASCIIIntBytes(addBytes)
			dels = parseASCIIIntBytes(delBytes)
		}
		if idx, exists := idxByPath[string(pathBytes)]; exists {
			files[idx].Additions = adds
			files[idx].Deletions = dels
			files[idx].Binary = isBin
		} else {
			p := string(pathBytes)
			idxByPath[p] = len(files)
			files = append(files, DiffFile{Path: p, Additions: adds, Deletions: dels, Binary: isBin})
		}
	}
	return files, gitlinks
}
func prepareIntentToAddIndex(ctx context.Context, repoDir string) (tmpDir, idxPath string, err error) {
	if tmpDir, err = os.MkdirTemp("", "pebble-diff-*"); err != nil {
		return "", "", err
	}
	idxPath = filepath.Join(tmpDir, "index")
	copied := false
	srcIdx := ""
	if _, gitDir, _, ok := resolveGitDirFast(repoDir); ok && gitDir != "" {
		srcIdx = filepath.Join(gitDir, "index")
	} else if relIdx, gerr := RunGit(ctx, repoDir, nil, "rev-parse", "--git-path", "index"); gerr == nil && strings.TrimSpace(relIdx) != "" {
		srcIdx = strings.TrimSpace(relIdx)
		zzIf(!filepath.IsAbs(srcIdx), func() { srcIdx = filepath.Join(repoDir, srcIdx) })
	}
	if srcIdx != "" {
		if raw, rerr := os.ReadFile(srcIdx); rerr == nil {
			if werr := os.WriteFile(idxPath, raw, 0o600); werr == nil {
				copied = true
			}
		}
	}
	gitEnv := []string{"GIT_INDEX_FILE=" + idxPath}
	if !copied {
		if headSHA, herr := RunGit(ctx, repoDir, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
			_, _ = RunGit(ctx, repoDir, gitEnv, "read-tree", headSHA)
		}
	}
	addArgs := append([]string{"add", "-N", "-A", "--", "."}, PebbleExcludePathspecs()...)
	if _, err := RunGit(ctx, repoDir, gitEnv, addArgs...); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", err
	}
	return tmpDir, idxPath, nil
}
func Diff(ctx context.Context, req DiffRequest) (*DiffResult, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DiffTimeout)
		defer cancel()
	}
	res := &DiffResult{TaskID: req.TaskID, Branch: req.Branch, WorktreePath: req.WorktreePath, CheckpointRef: req.CheckpointRef, Files: []DiffFile{}}
	repoDir, err := resolveDiffRepo(ctx, req)
	if err != nil {
		return res, err
	}
	baseRefName := BaseRefName(req.TaskID)
	recordedBaseSHA, _ := RunGit(ctx, repoDir, nil, "rev-parse", "--verify", baseRefName)
	var baseRef, targetRef string
	if req.BaseRef != "" {
		if verified, verr := RunGit(ctx, repoDir, nil, "rev-parse", "--verify", req.BaseRef); verr == nil && verified != "" {
			baseRef = verified
		}
	}
	if req.CheckpointRef != "" {
		if _, verr := RunGit(ctx, repoDir, nil, "rev-parse", "--verify", req.CheckpointRef); verr == nil {
			if targetRef = req.CheckpointRef; baseRef == "" {
				if recordedBaseSHA != "" {
					baseRef = recordedBaseSHA
				} else if parent, perr := RunGit(ctx, repoDir, nil, "rev-parse", "--verify", req.CheckpointRef+"^"); perr == nil && parent != "" {
					baseRef = parent
				} else {
					baseRef = EmptyGitTreeSHA
				}
			}
		}
	}
	var metaRaw, patchRaw []byte
	var truncated bool
	runMetaAndPatch := func(gitEnv, metaArgs, patchArgs []string) error {
		var metaErr, patchErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			metaRaw, _, metaErr = RunGitRaw(ctx, repoDir, gitEnv, 0, metaArgs...)
		}()
		go func() {
			defer wg.Done()
			patchRaw, truncated, patchErr = RunGitRaw(ctx, repoDir, gitEnv, MaxDiffBytes, patchArgs...)
		}()
		wg.Wait()
		if metaErr != nil {
			return metaErr
		}
		return patchErr
	}
	if excludes := append([]string{"--", "."}, PebbleExcludePathspecs()...); targetRef != "" {
		metaArgs := append(DeterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, targetRef), excludes...)
		patchArgs := append(DeterministicGitDiffArgs("--binary", "--no-color", baseRef, targetRef), excludes...)
		if err = runMetaAndPatch(nil, metaArgs, patchArgs); err != nil {
			return nil, err
		}
	} else {
		if baseRef = cmp.Or(baseRef, recordedBaseSHA); baseRef == "" {
			headSHA, herr := RunGit(ctx, repoDir, nil, "rev-parse", "--verify", "HEAD")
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
		metaArgs := append(DeterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef), excludes...)
		patchArgs := append(DeterministicGitDiffArgs("--binary", "--no-color", baseRef), excludes...)
		if err = runMetaAndPatch(gitEnv, metaArgs, patchArgs); err != nil {
			return nil, err
		}
	}
	files, _ := ParseRawNumstatZ(metaRaw)
	res.Files, res.Patch, res.Truncated = files, string(patchRaw), truncated
	return res, nil
}
func StreamGitDiffApply(ctx context.Context, diffRepo, fromRef, toRef, targetDir string, reverse, checkOnly bool) (string, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	pipeCtx, pipeCancel := context.WithCancel(ctx)
	defer pipeCancel()
	diffArgs, applyArgs := append(DeterministicGitDiffArgs("--binary", "--no-color", fromRef, toRef, "--", "."), PebbleExcludePathspecs()...), []string{"apply", "--whitespace=nowarn"}
	zzIf(reverse, func() { applyArgs = append(applyArgs, "-R") })
	zzIf(checkOnly, func() { applyArgs = append(applyArgs, "--check") })
	applyArgs = append(applyArgs, "-")
	pr, pw := io.Pipe()
	diffCmd := NewGitCmd(pipeCtx, diffRepo, nil, diffArgs...)
	diffCmd.Stdout = pw
	var diffStderr bytes.Buffer
	diffCmd.Stderr = &diffStderr
	applyCmd := NewGitCmd(pipeCtx, targetDir, nil, applyArgs...)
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
func TryThreeWayLand(ctx context.Context, diffRepo, baseRef, checkpointRef, destDir string) (merged bool, conflicts []string, msg string, err error) {
	statusOut, serr := RunGit(ctx, destDir, nil, "status", "--porcelain", "-unormal")
	if serr != nil {
		return false, nil, "", serr
	}
	var targetTree string
	if strings.TrimSpace(statusOut) == "" {
		headTree, herr := RunGit(ctx, destDir, nil, "rev-parse", "--verify", "HEAD^{tree}")
		if herr != nil || headTree == "" {
			return false, nil, "", herr
		}
		targetTree = headTree
	} else {
		snapTree, terr := SnapshotWorkingTreeTree(ctx, destDir, "")
		if terr != nil || snapTree == "" {
			return false, nil, "", terr
		}
		targetTree = snapTree
	}
	mtCtx := ctx
	if _, hasDeadline := mtCtx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		mtCtx, cancel = context.WithTimeout(mtCtx, DefaultTimeout)
		defer cancel()
	}
	cmd := NewGitCmd(mtCtx, destDir, nil, "merge-tree", "--write-tree", "--name-only", "-z", "--merge-base="+baseRef, targetTree, checkpointRef)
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
	if checkStderr, checkErr := StreamGitDiffApply(ctx, diffRepo, targetTree, mergedTree, destDir, false, true); checkErr != nil {
		return false, ParseGitApplyConflicts(checkStderr), checkStderr, checkErr
	}
	if applyStderr, applyErr := StreamGitDiffApply(ctx, diffRepo, targetTree, mergedTree, destDir, false, false); applyErr != nil {
		return false, ParseGitApplyConflicts(applyStderr), applyStderr, applyErr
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
func ParseGitApplyConflicts(stderr string) []string {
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
func CommitDirChanges(ctx context.Context, targetDir, commitMessage string) (string, error) {
	addArgs := append([]string{"add", "-A", "--", "."}, PebbleExcludePathspecs()...)
	if _, err := RunGit(ctx, targetDir, nil, addArgs...); err != nil {
		return "", err
	}
	if _, err := RunGit(ctx, targetDir, nil, "diff", "--cached", "--quiet"); err == nil {
		return RunGit(ctx, targetDir, nil, "rev-parse", "HEAD")
	}
	var extraEnv []string
	if name, err := RunGit(ctx, targetDir, nil, "config", "--get", "user.name"); err != nil || strings.TrimSpace(name) == "" {
		extraEnv = append(extraEnv, "GIT_AUTHOR_NAME=Pebble", "GIT_COMMITTER_NAME=Pebble")
	}
	if email, err := RunGit(ctx, targetDir, nil, "config", "--get", "user.email"); err != nil || strings.TrimSpace(email) == "" {
		extraEnv = append(extraEnv, "GIT_AUTHOR_EMAIL=pebble@local", "GIT_COMMITTER_EMAIL=pebble@local")
	}
	msg := cmp.Or(strings.TrimSpace(commitMessage), "pebble: commit task changes")
	if _, err := RunGit(ctx, targetDir, extraEnv, "-c", "commit.gpgsign=false", "commit", "-m", msg); err != nil {
		return "", err
	}
	return RunGit(ctx, targetDir, nil, "rev-parse", "HEAD")
}

type LandRequest struct {
	TaskID         string `json:"taskId"`
	StateDir       string `json:"stateDir,omitempty"`
	Isolation      string `json:"isolation"`
	Workdir        string `json:"workdir,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	Branch         string `json:"branch,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
	CheckpointRef  string `json:"checkpointRef,omitempty"`
	TargetDir      string `json:"targetDir,omitempty"`
	CommitMessage  string `json:"commitMessage,omitempty"`
	RemoveWorktree bool   `json:"removeWorktree,omitempty"`
	LandToMain     bool   `json:"landToMain,omitempty"`
}
type LandStateUpdate struct {
	WorktreePath  string `json:"worktreePath"`
	Branch        string `json:"branch"`
	BaseRef       string `json:"baseRef"`
	CheckpointRef string `json:"checkpointRef"`
}

func Land(ctx context.Context, locker *Locker, req LandRequest) (*LandResult, LandStateUpdate, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	stateUpd := LandStateUpdate{WorktreePath: req.WorktreePath, Branch: req.Branch, BaseRef: req.BaseRef, CheckpointRef: req.CheckpointRef}
	if req.Isolation != IsolationWorktree || strings.TrimSpace(req.WorktreePath) == "" {
		return nil, stateUpd, errors.New("task does not have an isolated worktree to land")
	}
	if info, statErr := os.Stat(req.WorktreePath); statErr != nil || !info.IsDir() {
		return nil, stateUpd, fmt.Errorf("isolated worktree directory %q is missing", req.WorktreePath)
	}
	wtRepo, ok := RepoTopLevel(ctx, req.WorktreePath)
	if !ok {
		return nil, stateUpd, fmt.Errorf("isolated worktree %q is not a git repository", req.WorktreePath)
	}
	mainRepo, ok := RepoTopLevel(ctx, req.Workdir)
	if !ok {
		if mainRepo, ok = MainRepoRoot(ctx, wtRepo); !ok {
			return nil, stateUpd, fmt.Errorf("main workspace %q is not a git repository", req.Workdir)
		}
	}
	canonicalMain, ok := MainRepoRoot(ctx, mainRepo)
	zzIf(!ok, func() { canonicalMain = mainRepo })
	targetDir := strings.TrimSpace(req.TargetDir)
	isTargetBranchMode := targetDir != ""
	isKeepBranchMode, destDir := !isTargetBranchMode && !req.LandToMain, mainRepo
	var targetBranch string
	if isTargetBranchMode {
		destTop, ok := RepoTopLevel(ctx, targetDir)
		if !ok {
			return nil, stateUpd, fmt.Errorf("target integration worktree %q is not a git repository", targetDir)
		}
		destDir = destTop
		if b, berr := RunGit(ctx, destDir, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
			targetBranch = strings.TrimSpace(b)
		}
	} else if isKeepBranchMode {
		destDir, targetBranch = wtRepo, strings.TrimSpace(req.Branch)
		if targetBranch == "" {
			if b, berr := RunGit(ctx, wtRepo, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
				targetBranch = strings.TrimSpace(b)
			}
		}
	}
	if !isKeepBranchMode && EvalCleanPath(req.WorktreePath) == EvalCleanPath(destDir) {
		return nil, stateUpd, errors.New("cannot land worktree onto itself")
	}
	res, unlockRepos := &LandResult{TaskID: req.TaskID, Branch: req.Branch, TargetBranch: targetBranch, AppliedFiles: []string{}}, locker.Lock(canonicalMain, mainRepo, destDir)
	defer unlockRepos()
	ckptRef, err := captureCheckpointLocked(ctx, wtRepo, req.TaskID, req.BaseRef)
	if err != nil {
		return nil, stateUpd, fmt.Errorf("capture worktree checkpoint before land: %w", err)
	}
	stateUpd.CheckpointRef = ckptRef
	baseRefName := BaseRefName(req.TaskID)
	var baseRef string
	zzIf(req.BaseRef != "", func() { baseRef, _ = RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", req.BaseRef) })
	zzIf(baseRef == "", func() { baseRef, _ = RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", baseRefName) })
	if baseRef == "" {
		if parent, perr := RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", ckptRef+"^"); perr == nil && parent != "" {
			baseRef = parent
		} else {
			baseRef = EmptyGitTreeSHA
		}
	}
	metaArgs := append(DeterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, ckptRef, "--", "."), PebbleExcludePathspecs()...)
	metaRaw, _, err := RunGitRaw(ctx, wtRepo, nil, 0, metaArgs...)
	if err != nil {
		return nil, stateUpd, err
	}
	files, gitlinks := ParseRawNumstatZ(metaRaw)
	if len(gitlinks) > 0 {
		return nil, stateUpd, fmt.Errorf("cannot automatically land submodule/gitlink change (%s)", strings.Join(gitlinks, ", "))
	}
	preserveDeliveredBranch := false
	if isKeepBranchMode {
		if len(files) == 0 {
			res.Landed, res.Clean = true, true
			headSHA, _ := RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", "HEAD")
			zzIf(headSHA != "" && baseRef != "" && headSHA != baseRef, func() { res.CommitSHA, preserveDeliveredBranch = headSHA, true })
		} else {
			sha, cerr := CommitDirChanges(ctx, wtRepo, req.CommitMessage)
			if cerr != nil {
				return nil, stateUpd, fmt.Errorf("commit task changes on %s: %w", targetBranch, cerr)
			}
			res.CommitSHA, res.Landed, preserveDeliveredBranch = sha, true, true
			for _, f := range files {
				zzIf(f.Path != "", func() { res.AppliedFiles = append(res.AppliedFiles, f.Path) })
			}
			if _, uerr := RunGit(ctx, canonicalMain, nil, "update-ref", baseRefName, sha); uerr == nil {
				zzIf(strings.HasPrefix(req.BaseRef, "refs/pebble/bases/"), func() { _, _ = RunGit(ctx, canonicalMain, nil, "update-ref", "-d", req.BaseRef) })
				_, _ = RunGit(ctx, canonicalMain, nil, "update-ref", "-d", LegacyDirtyBaseRefName(req.TaskID))
				stateUpd.BaseRef = baseRefName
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
		if checkStderr, checkErr := StreamGitDiffApply(ctx, wtRepo, baseRef, ckptRef, destDir, false, true); checkErr == nil {
			if applyStderr, applyErr := StreamGitDiffApply(ctx, wtRepo, baseRef, ckptRef, destDir, false, false); applyErr != nil {
				res.Landed, res.Error = false, applyStderr
				res.Conflicts = ParseGitApplyConflicts(applyStderr)
				return res, stateUpd, applyErr
			}
		} else {
			if merged, conflicts, mergeMsg, mergeErr := TryThreeWayLand(ctx, wtRepo, baseRef, ckptRef, destDir); !merged {
				zzIf(len(conflicts) == 0, func() { conflicts = ParseGitApplyConflicts(checkStderr) })
				errText := strings.TrimSpace(checkStderr)
				zzIf(mergeMsg != "", func() { errText = mergeMsg })
				zzIf(errText == "" && mergeErr != nil, func() { errText = mergeErr.Error() })
				res.Landed, res.Error, res.Conflicts = false, errText, conflicts
				return res, stateUpd, fmt.Errorf("%w: %s", ErrLandConflict, errText)
			}
		}
		if isTargetBranchMode {
			sha, cerr := CommitDirChanges(ctx, destDir, req.CommitMessage)
			if cerr != nil {
				cleanCtx, cleanCancel := DetachedGitContext(ctx, CleanupTimeout)
				_, _ = RunGit(cleanCtx, destDir, nil, "reset", "--hard", "HEAD")
				_, _ = RunGit(cleanCtx, destDir, nil, "clean", "-ffd")
				cleanCancel()
				return nil, stateUpd, fmt.Errorf("commit landed changes on %s: %w", targetBranch, cerr)
			}
			res.CommitSHA = sha
		}
		res.Landed = true
		for _, f := range files {
			zzIf(f.Path != "", func() { res.AppliedFiles = append(res.AppliedFiles, f.Path) })
		}
		if ckptSHA, rerr := RunGit(ctx, canonicalMain, nil, "rev-parse", "--verify", ckptRef); rerr == nil && ckptSHA != "" {
			if _, uerr := RunGit(ctx, canonicalMain, nil, "update-ref", baseRefName, ckptSHA); uerr == nil {
				zzIf(strings.HasPrefix(req.BaseRef, "refs/pebble/bases/"), func() { _, _ = RunGit(ctx, canonicalMain, nil, "update-ref", "-d", req.BaseRef) })
				_, _ = RunGit(ctx, canonicalMain, nil, "update-ref", "-d", LegacyDirtyBaseRefName(req.TaskID))
				stateUpd.BaseRef = baseRefName
			}
		}
	}
	if req.RemoveWorktree {
		cleanCtx, cleanCancel := DetachedGitContext(ctx, CleanupTimeout)
		if req.WorktreePath != "" {
			if _, err := RunGit(cleanCtx, canonicalMain, nil, "worktree", "remove", "--force", req.WorktreePath); err != nil {
				zzIf(req.StateDir != "", func() { _ = SafeRemoveManagedDir(req.StateDir, req.WorktreePath) })
				_, _ = RunGit(cleanCtx, canonicalMain, nil, "worktree", "prune")
			}
			res.RemovedWorktree = true
		}
		zzIf(req.Branch != "" && !preserveDeliveredBranch, func() { DeleteBranchForce(cleanCtx, canonicalMain, req.Branch) })
		DeleteTaskRefs(cleanCtx, canonicalMain, req.TaskID, stateUpd.BaseRef, stateUpd.CheckpointRef)
		cleanCancel()
		stateUpd.WorktreePath = ""
		zzIf(!preserveDeliveredBranch, func() { stateUpd.Branch = "" })
		stateUpd.CheckpointRef, stateUpd.BaseRef = "", ""
	}
	return res, stateUpd, nil
}

type RollbackRequest struct {
	TaskID         string `json:"taskId"`
	StateDir       string `json:"stateDir,omitempty"`
	Isolation      string `json:"isolation"`
	Workdir        string `json:"workdir,omitempty"`
	WorktreePath   string `json:"worktreePath,omitempty"`
	Branch         string `json:"branch,omitempty"`
	BaseRef        string `json:"baseRef,omitempty"`
	CheckpointRef  string `json:"checkpointRef,omitempty"`
	RemoveWorktree bool   `json:"removeWorktree,omitempty"`
}

func Rollback(ctx context.Context, locker *Locker, req RollbackRequest) (*RollbackResult, LandStateUpdate, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	rbCtx, cancel := DetachedGitContext(ctx, 30*time.Second)
	defer cancel()
	res, stateUpd, baseRefName := &RollbackResult{TaskID: req.TaskID, RolledBack: true, Branch: req.Branch, WorktreePath: req.WorktreePath}, LandStateUpdate{WorktreePath: req.WorktreePath, Branch: req.Branch, BaseRef: req.BaseRef, CheckpointRef: req.CheckpointRef}, BaseRefName(req.TaskID)
	switch {
	case req.Isolation == IsolationWorktree:
		var mainRepo string
		zzIf(req.Workdir != "", func() { mainRepo, _ = MainRepoRoot(rbCtx, req.Workdir) })
		zzIf(mainRepo == "" && req.WorktreePath != "", func() { mainRepo, _ = MainRepoRoot(rbCtx, req.WorktreePath) })
		unlockRepo := locker.Lock(mainRepo)
		defer unlockRepo()
		if req.RemoveWorktree {
			if req.WorktreePath != "" {
				if mainRepo != "" {
					if _, err := RunGit(rbCtx, mainRepo, nil, "worktree", "remove", "--force", req.WorktreePath); err != nil {
						if req.StateDir != "" {
							if rerr := SafeRemoveManagedDir(req.StateDir, req.WorktreePath); rerr != nil {
								return nil, stateUpd, rerr
							}
						}
						_, _ = RunGit(rbCtx, mainRepo, nil, "worktree", "prune")
					}
				} else if req.StateDir != "" {
					if rerr := SafeRemoveManagedDir(req.StateDir, req.WorktreePath); rerr != nil {
						return nil, stateUpd, rerr
					}
				}
				res.RemovedWorktree = true
			}
			if mainRepo != "" {
				zzIf(req.Branch != "", func() { DeleteBranchForce(rbCtx, mainRepo, req.Branch) })
				DeleteTaskRefs(rbCtx, mainRepo, req.TaskID, req.BaseRef, req.CheckpointRef)
			}
			stateUpd = LandStateUpdate{}
		} else {
			if strings.TrimSpace(req.WorktreePath) == "" {
				return nil, stateUpd, errors.New("cannot rollback worktree in place: isolated worktree has been removed")
			}
			if info, statErr := os.Stat(req.WorktreePath); statErr != nil || !info.IsDir() {
				return nil, stateUpd, fmt.Errorf("cannot rollback worktree in place: directory %q is missing", req.WorktreePath)
			}
			resetTarget := "HEAD"
			if req.BaseRef != "" {
				if baseSHA, berr := RunGit(rbCtx, req.WorktreePath, nil, "rev-parse", "--verify", req.BaseRef); berr == nil && baseSHA != "" {
					resetTarget = baseSHA
				}
			}
			if resetTarget == "HEAD" {
				if baseSHA, berr := RunGit(rbCtx, req.WorktreePath, nil, "rev-parse", "--verify", baseRefName); berr == nil && baseSHA != "" {
					resetTarget = baseSHA
				} else if req.CheckpointRef != "" {
					if parent, perr := RunGit(rbCtx, req.WorktreePath, nil, "rev-parse", "--verify", req.CheckpointRef+"^"); perr == nil && parent != "" {
						resetTarget = parent
					}
				}
			}
			if _, err := RunGit(rbCtx, req.WorktreePath, nil, "reset", "--hard", resetTarget); err != nil {
				return nil, stateUpd, err
			}
			if _, err := RunGit(rbCtx, req.WorktreePath, nil, "clean", "-ffd"); err != nil {
				return nil, stateUpd, err
			}
			zzIf(mainRepo != "" && req.CheckpointRef != "", func() { _, _ = RunGit(rbCtx, mainRepo, nil, "update-ref", "-d", req.CheckpointRef) })
			stateUpd.CheckpointRef = ""
		}
	case req.Isolation == IsolationTempDir:
		if !req.RemoveWorktree {
			return nil, stateUpd, errors.New("temp_dir tasks do not support in-place rollback; pass removeWorktree=true to remove the temporary directory")
		}
		if req.WorktreePath != "" && req.StateDir != "" {
			if err := SafeRemoveManagedDir(req.StateDir, req.WorktreePath); err != nil {
				return nil, stateUpd, err
			}
			res.RemovedWorktree, stateUpd.WorktreePath = true, ""
		}
	default:
		if req.CheckpointRef != "" && req.Workdir != "" {
			repoRoot, ok := RepoTopLevel(rbCtx, req.Workdir)
			if !ok {
				return nil, stateUpd, errors.New("task workspace is not an accessible git repository")
			}
			mainRepo, ok := MainRepoRoot(rbCtx, repoRoot)
			zzIf(!ok, func() { mainRepo = repoRoot })
			unlockRepo := locker.Lock(mainRepo)
			defer unlockRepo()
			if _, verr := RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", req.CheckpointRef); verr != nil {
				return nil, stateUpd, fmt.Errorf("verify checkpoint ref %q: %w", req.CheckpointRef, verr)
			}
			var baseRef string
			zzIf(req.BaseRef != "", func() { baseRef, _ = RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", req.BaseRef) })
			zzIf(baseRef == "", func() { baseRef, _ = RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", baseRefName) })
			if baseRef == "" {
				if parent, perr := RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", req.CheckpointRef+"^"); perr == nil && parent != "" {
					baseRef = parent
				} else {
					baseRef = EmptyGitTreeSHA
				}
			}
			metaArgs := append(DeterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, req.CheckpointRef, "--", "."), PebbleExcludePathspecs()...)
			metaRaw, _, merr := RunGitRaw(rbCtx, repoRoot, nil, 0, metaArgs...)
			if merr != nil {
				return nil, stateUpd, fmt.Errorf("compute rollback diff: %w", merr)
			}
			files, gitlinks := ParseRawNumstatZ(metaRaw)
			if len(gitlinks) > 0 {
				return nil, stateUpd, fmt.Errorf("cannot automatically rollback submodule/gitlink change (%s)", strings.Join(gitlinks, ", "))
			}
			if len(files) > 0 {
				if _, cerr := StreamGitDiffApply(rbCtx, repoRoot, baseRef, req.CheckpointRef, repoRoot, true, true); cerr != nil {
					return nil, stateUpd, cerr
				}
				if _, aerr := StreamGitDiffApply(rbCtx, repoRoot, baseRef, req.CheckpointRef, repoRoot, true, false); aerr != nil {
					return nil, stateUpd, aerr
				}
			}
			DeleteTaskRefs(rbCtx, mainRepo, req.TaskID, req.BaseRef, req.CheckpointRef)
			stateUpd.CheckpointRef, stateUpd.BaseRef = "", ""
		}
	}
	return res, stateUpd, nil
}

type EnsureTargetRequest struct {
	StateDir     string `json:"stateDir,omitempty"`
	RepoDir      string `json:"repoDir"`
	RippleID     string `json:"rippleId"`
	TargetBranch string `json:"targetBranch,omitempty"`
	TitleOrGoal  string `json:"titleOrGoal,omitempty"`
	AutoBranch   bool   `json:"autoBranch,omitempty"`
	SetupCmd     string `json:"setupCmd,omitempty"`
}
type EnsureTargetResult struct {
	RepoRoot           string `json:"repoRoot,omitempty"`
	MainRepo           string `json:"mainRepo,omitempty"`
	TargetBranch       string `json:"targetBranch,omitempty"`
	TargetWorktreePath string `json:"targetWorktreePath,omitempty"`
	CreatedBranch      bool   `json:"createdBranch,omitempty"`
}

func EnsureTargetWorktree(ctx context.Context, locker *Locker, req EnsureTargetRequest) (*EnsureTargetResult, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	rippleID, targetBranch := strings.TrimSpace(req.RippleID), strings.TrimSpace(req.TargetBranch)
	if rippleID == "" {
		return nil, errors.New("rippleId is required")
	}
	repoRoot, ok := RepoTopLevel(ctx, req.RepoDir)
	if !ok {
		if req.AutoBranch && targetBranch == "" {
			return &EnsureTargetResult{}, nil
		}
		return nil, fmt.Errorf("workdir %q is not inside a git repository", req.RepoDir)
	}
	mainRepo, ok := MainRepoRoot(ctx, repoRoot)
	zzIf(!ok, func() { mainRepo = repoRoot })
	if headSHA, herr := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); herr != nil || headSHA == "" {
		if req.AutoBranch && targetBranch == "" {
			return &EnsureTargetResult{RepoRoot: repoRoot, MainRepo: mainRepo}, nil
		}
		return nil, fmt.Errorf("git repository %q has no HEAD commit: %w", repoRoot, herr)
	}
	unlockRepo := locker.Lock(mainRepo)
	if targetBranch == "" {
		if !req.AutoBranch {
			unlockRepo()
			return nil, errors.New("targetBranch is required")
		}
		targetBranch = ChooseRippleTargetBranch(ctx, mainRepo, rippleID, req.TitleOrGoal)
	} else {
		if err := ValidateBranchName(ctx, mainRepo, targetBranch); err != nil {
			unlockRepo()
			return nil, err
		}
	}
	wtRoot := filepath.Join(req.StateDir, "worktrees")
	if err := os.MkdirAll(wtRoot, 0o755); err != nil {
		unlockRepo()
		return nil, err
	}
	wtPath := filepath.Join(wtRoot, "ripple-"+SanitizeSegment(rippleID))
	wantWT := EvalCleanPath(wtPath)
	if out, err := RunGit(ctx, mainRepo, nil, "worktree", "list", "--porcelain"); err == nil {
		wantRef := "refs/heads/" + targetBranch
		for _, ent := range ParseWorktreeListPorcelain(out) {
			if ent.BranchRef == wantRef {
				if EvalCleanPath(ent.Path) == wantWT {
					if info, serr := os.Stat(wtPath); serr == nil && info.IsDir() {
						unlockRepo()
						return &EnsureTargetResult{RepoRoot: repoRoot, MainRepo: mainRepo, TargetBranch: targetBranch, TargetWorktreePath: wtPath, CreatedBranch: false}, nil
					}
				}
				unlockRepo()
				return nil, fmt.Errorf("target branch %q is already checked out at %s; pick another branch or close the existing worktree first", targetBranch, ent.Path)
			}
		}
	}
	var createdBranch bool
	if branchExists(ctx, mainRepo, targetBranch) {
		if _, err := RunGit(ctx, mainRepo, nil, "worktree", "add", wtPath, targetBranch); err != nil {
			unlockRepo()
			return nil, err
		}
	} else {
		headSHA, err := RunGit(ctx, mainRepo, nil, "rev-parse", "--verify", "HEAD")
		if err != nil || headSHA == "" {
			unlockRepo()
			return nil, fmt.Errorf("git repository %q has no HEAD commit to branch %q from: %w", mainRepo, targetBranch, err)
		}
		if _, err := RunGit(ctx, mainRepo, nil, "worktree", "add", "-b", targetBranch, wtPath, headSHA); err != nil {
			unlockRepo()
			return nil, err
		}
		createdBranch = true
	}
	unlockRepo()
	if strings.TrimSpace(req.SetupCmd) != "" {
		if err := RunSetupCmd(ctx, wtPath, req.SetupCmd); err != nil {
			_ = CleanupTargetWorktree(ctx, locker, CleanupTargetRequest{StateDir: req.StateDir, RepoRoot: mainRepo, TargetWorktreePath: wtPath, TargetBranch: targetBranch, DeleteBranch: createdBranch})
			return nil, fmt.Errorf("target worktree setup command failed: %w", err)
		}
	}
	return &EnsureTargetResult{RepoRoot: repoRoot, MainRepo: mainRepo, TargetBranch: targetBranch, TargetWorktreePath: wtPath, CreatedBranch: createdBranch}, nil
}

type CleanupTargetRequest struct {
	StateDir           string `json:"stateDir,omitempty"`
	RepoRoot           string `json:"repoRoot,omitempty"`
	TargetWorktreePath string `json:"targetWorktreePath"`
	TargetBranch       string `json:"targetBranch,omitempty"`
	DeleteBranch       bool   `json:"deleteBranch,omitempty"`
}

func CleanupTargetWorktree(ctx context.Context, locker *Locker, req CleanupTargetRequest) error {
	wtPath := strings.TrimSpace(req.TargetWorktreePath)
	if wtPath == "" {
		return nil
	}
	cleanCtx, cancel := DetachedGitContext(ctx, CleanupTimeout)
	defer cancel()
	var mainRepo string
	zzIf(strings.TrimSpace(req.RepoRoot) != "", func() { mainRepo, _ = MainRepoRoot(cleanCtx, req.RepoRoot) })
	zzIf(mainRepo == "", func() { mainRepo, _ = MainRepoRoot(cleanCtx, wtPath) })
	if mainRepo != "" {
		unlockRepo := locker.Lock(mainRepo)
		defer unlockRepo()
		if _, err := RunGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", wtPath); err != nil {
			if req.StateDir != "" {
				if rerr := SafeRemoveManagedDir(req.StateDir, wtPath); rerr != nil {
					return rerr
				}
			}
			_, _ = RunGit(cleanCtx, mainRepo, nil, "worktree", "prune")
		}
		zzIf(req.DeleteBranch && strings.TrimSpace(req.TargetBranch) != "", func() { DeleteBranchForce(cleanCtx, mainRepo, req.TargetBranch) })
		return nil
	}
	if req.StateDir != "" {
		return SafeRemoveManagedDir(req.StateDir, wtPath)
	}
	return nil
}

type CleanupRequest struct {
	TaskID        string `json:"taskId,omitempty"`
	StateDir      string `json:"stateDir,omitempty"`
	Isolation     string `json:"isolation"`
	Workdir       string `json:"workdir,omitempty"`
	WorktreePath  string `json:"worktreePath,omitempty"`
	Branch        string `json:"branch,omitempty"`
	BaseRef       string `json:"baseRef,omitempty"`
	CheckpointRef string `json:"checkpointRef,omitempty"`
	KeepBranch    bool   `json:"keepBranch,omitempty"`
}

func Cleanup(ctx context.Context, locker *Locker, req CleanupRequest) error {
	cleanCtx, cancel := DetachedGitContext(ctx, CleanupTimeout)
	defer cancel()
	switch req.Isolation {
	case IsolationTempDir:
		if req.WorktreePath != "" && req.StateDir != "" {
			return SafeRemoveManagedDir(req.StateDir, req.WorktreePath)
		}
	case IsolationWorktree:
		var mainRepo string
		zzIf(req.Workdir != "", func() { mainRepo, _ = MainRepoRoot(cleanCtx, req.Workdir) })
		zzIf(mainRepo == "" && req.WorktreePath != "", func() { mainRepo, _ = MainRepoRoot(cleanCtx, req.WorktreePath) })
		unlockRepo := locker.Lock(mainRepo)
		defer unlockRepo()
		if req.WorktreePath != "" {
			if mainRepo != "" {
				if _, err := RunGit(cleanCtx, mainRepo, nil, "worktree", "remove", "--force", req.WorktreePath); err != nil {
					if req.StateDir != "" {
						if rerr := SafeRemoveManagedDir(req.StateDir, req.WorktreePath); rerr != nil {
							return rerr
						}
					}
					_, _ = RunGit(cleanCtx, mainRepo, nil, "worktree", "prune")
				}
			} else if req.StateDir != "" {
				if rerr := SafeRemoveManagedDir(req.StateDir, req.WorktreePath); rerr != nil {
					return rerr
				}
			}
		}
		if mainRepo != "" {
			zzIf(req.Branch != "" && !req.KeepBranch, func() { DeleteBranchForce(cleanCtx, mainRepo, req.Branch) })
			DeleteTaskRefs(cleanCtx, mainRepo, req.TaskID, req.BaseRef, req.CheckpointRef)
		}
	case IsolationCurrent:
		if req.Workdir != "" {
			if mainRepo, ok := MainRepoRoot(cleanCtx, req.Workdir); ok {
				unlockRepo := locker.Lock(mainRepo)
				DeleteTaskRefs(cleanCtx, mainRepo, req.TaskID, req.BaseRef, req.CheckpointRef)
				unlockRepo()
			}
		}
	}
	return nil
}
func CountDirtyFilesStrict(ctx context.Context, wtPath, baseRef, fallbackBaseRef string) (int, error) {
	if strings.TrimSpace(wtPath) == "" {
		return 0, nil
	}
	if info, err := os.Stat(wtPath); err != nil || !info.IsDir() {
		return 0, fmt.Errorf("worktree %q not accessible: %w", wtPath, err)
	}
	seen := make(map[string]bool)
	statusOut, err := RunGit(ctx, wtPath, nil, "status", "--porcelain", "-unormal")
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(statusOut, "\n") {
		if len(line) < 4 {
			continue
		}
		pathPart := strings.TrimSpace(line[3:])
		if idx := strings.Index(pathPart, " -> "); idx >= 0 {
			pathPart = strings.TrimSpace(pathPart[idx+4:])
		}
		pathPart = strings.Trim(pathPart, "\"")
		zzIf(pathPart != "" && !IsPebbleExcludedPath(pathPart), func() { seen[pathPart] = true })
	}
	resolvedBase := ""
	for _, cand := range []string{baseRef, fallbackBaseRef} {
		if strings.TrimSpace(cand) == "" {
			continue
		}
		if sha, rerr := RunGit(ctx, wtPath, nil, "rev-parse", "--verify", strings.TrimSpace(cand)); rerr == nil && sha != "" {
			resolvedBase = sha
			break
		}
	}
	if resolvedBase != "" {
		diffArgs := append([]string{"diff", "--name-only", "-z", resolvedBase, "HEAD", "--", "."}, PebbleExcludePathspecs()...)
		if raw, _, derr := RunGitRaw(ctx, wtPath, nil, 0, diffArgs...); derr == nil {
			for _, tok := range bytes.Split(raw, []byte{0}) {
				p := string(tok)
				zzIf(p != "" && !IsPebbleExcludedPath(p), func() { seen[p] = true })
			}
		}
	}
	return len(seen), nil
}
func CountBranchUnlandedCommitsStrict(ctx context.Context, mainRepo, branch, baseRef, fallbackBaseRef string) (int, error) {
	if strings.TrimSpace(mainRepo) == "" || strings.TrimSpace(branch) == "" || !branchExists(ctx, mainRepo, branch) {
		return 0, nil
	}
	resolvedBase := ""
	for _, cand := range []string{baseRef, fallbackBaseRef} {
		if strings.TrimSpace(cand) == "" {
			continue
		}
		if sha, rerr := RunGit(ctx, mainRepo, nil, "rev-parse", "--verify", strings.TrimSpace(cand)); rerr == nil && sha != "" {
			resolvedBase = sha
			break
		}
	}
	if resolvedBase == "" {
		return 0, nil
	}
	diffArgs := append([]string{"diff", "--name-only", "-z", resolvedBase, "refs/heads/" + branch, "--", "."}, PebbleExcludePathspecs()...)
	raw, _, err := RunGitRaw(ctx, mainRepo, nil, 0, diffArgs...)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, tok := range bytes.Split(raw, []byte{0}) {
		p := string(tok)
		zzIf(p != "" && !IsPebbleExcludedPath(p), func() { count++ })
	}
	return count, nil
}
