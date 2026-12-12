package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	Isolation      string `json:"isolation"` // "", "worktree", "current", "temp_dir"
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
	if ctx == nil {
		ctx = context.Background()
	}
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return nil, errors.New("taskId is required")
	}
	seg := SanitizeSegment(taskID)
	iso := strings.ToLower(strings.TrimSpace(req.Isolation))
	baseDir := strings.TrimSpace(req.BaseDir)

	if iso == "" && req.AutoWorktree && baseDir != "" {
		if repoRoot, ok := RepoTopLevel(ctx, baseDir); ok {
			if headSHA, herr := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
				iso = IsolationWorktree
			}
		}
		if iso == "" {
			iso = IsolationCurrent
		}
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
		repoRoot, ok := RepoTopLevel(ctx, baseDir)
		if !ok {
			return nil, fmt.Errorf("isolation %q requires workdir %q to be inside a git repository", IsolationWorktree, baseDir)
		}
		mainRepo, ok := MainRepoRoot(ctx, repoRoot)
		if !ok {
			mainRepo = repoRoot
		}
		res.RepoRoot = repoRoot
		res.MainRepo = mainRepo

		unlockRepo := locker.Lock(mainRepo)
		headSHA, err := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
		if err != nil || headSHA == "" {
			unlockRepo()
			return nil, fmt.Errorf("git repository %q has no HEAD commit for worktree isolation: %w", repoRoot, err)
		}
		wtRoot := filepath.Join(req.StateDir, "worktrees")
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			unlockRepo()
			return nil, err
		}
		wtPath := filepath.Join(wtRoot, seg)
		branch, berr := ChooseTaskBranch(ctx, mainRepo, BranchNameOptions{
			TaskID:         taskID,
			ExplicitBranch: req.ExplicitBranch,
			Title:          req.Title,
			RippleID:       req.RippleID,
			Alias:          req.Alias,
		})
		if berr != nil {
			unlockRepo()
			return nil, berr
		}
		baseRefName := BaseRefName(taskID)
		startSHA := headSHA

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
					headTree, _ := RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", headSHA+"^{tree}")
					if dirtyTree != headTree {
						gitEnv := []string{
							"GIT_AUTHOR_NAME=Pebble",
							"GIT_AUTHOR_EMAIL=pebble@local",
							"GIT_COMMITTER_NAME=Pebble",
							"GIT_COMMITTER_EMAIL=pebble@local",
						}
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
		res.WorktreePath = wtPath
		res.Branch = branch
		res.BaseRef = baseRefName
		unlockRepo()

		if strings.TrimSpace(req.SetupCmd) != "" {
			if err := RunSetupCmd(ctx, wtPath, req.SetupCmd); err != nil {
				_ = Cleanup(ctx, locker, CleanupRequest{
					TaskID:       taskID,
					StateDir:     req.StateDir,
					Isolation:    IsolationWorktree,
					Workdir:      baseDir,
					WorktreePath: wtPath,
					Branch:       branch,
					BaseRef:      baseRefName,
				})
				return nil, fmt.Errorf("worktree setup command failed: %w", err)
			}
		}

	case IsolationCurrent:
		if repoRoot, ok := RepoTopLevel(ctx, baseDir); ok {
			mainRepo, ok := MainRepoRoot(ctx, repoRoot)
			if !ok {
				mainRepo = repoRoot
			}
			res.RepoRoot = repoRoot
			res.MainRepo = mainRepo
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
		if !ok {
			main = root
		}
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
		if !ok {
			main = root
		}
		return root, main, nil
	default:
		return "", "", nil
	}
}

func CaptureCheckpoint(ctx context.Context, locker *Locker, req CheckpointRequest) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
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
		if baseRef != "" {
			parentSHA, _ = RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", baseRef)
		}
	}
	if parentSHA == "" {
		parentSHA, _ = RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD")
	}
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

func ParseRawNumstatZ(data []byte) ([]DiffFile, []string) {
	if len(data) == 0 {
		return []DiffFile{}, nil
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

	files := make([]DiffFile, 0, len(order))
	for _, p := range order {
		ne := numByPath[p]
		files = append(files, DiffFile{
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
	if relIdx, gerr := RunGit(ctx, repoDir, nil, "rev-parse", "--git-path", "index"); gerr == nil && strings.TrimSpace(relIdx) != "" {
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
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DiffTimeout)
		defer cancel()
	}

	res := &DiffResult{
		TaskID:        req.TaskID,
		Branch:        req.Branch,
		WorktreePath:  req.WorktreePath,
		CheckpointRef: req.CheckpointRef,
		Files:         []DiffFile{},
	}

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
			targetRef = req.CheckpointRef
			if baseRef == "" {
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

	var (
		metaRaw   []byte
		patchRaw  []byte
		truncated bool
	)
	excludes := append([]string{"--", "."}, PebbleExcludePathspecs()...)

	if targetRef != "" {
		metaArgs := append(DeterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, targetRef), excludes...)
		metaRaw, _, err = RunGitRaw(ctx, repoDir, nil, 0, metaArgs...)
		if err != nil {
			return nil, err
		}
		patchArgs := append(DeterministicGitDiffArgs("--binary", "--no-color", baseRef, targetRef), excludes...)
		patchRaw, truncated, err = RunGitRaw(ctx, repoDir, nil, MaxDiffBytes, patchArgs...)
		if err != nil {
			return nil, err
		}
	} else {
		if baseRef == "" {
			baseRef = recordedBaseSHA
		}
		if baseRef == "" {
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
		metaRaw, _, err = RunGitRaw(ctx, repoDir, gitEnv, 0, metaArgs...)
		if err != nil {
			return nil, err
		}
		patchArgs := append(DeterministicGitDiffArgs("--binary", "--no-color", baseRef), excludes...)
		patchRaw, truncated, err = RunGitRaw(ctx, repoDir, gitEnv, MaxDiffBytes, patchArgs...)
		if err != nil {
			return nil, err
		}
	}

	files, _ := ParseRawNumstatZ(metaRaw)
	res.Files = files
	res.Patch = string(patchRaw)
	res.Truncated = truncated
	return res, nil
}

func StreamGitDiffApply(ctx context.Context, diffRepo, fromRef, toRef, targetDir string, reverse, checkOnly bool) (string, error) {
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
		DeterministicGitDiffArgs("--binary", "--no-color", fromRef, toRef, "--", "."),
		PebbleExcludePathspecs()...,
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
	cmd := NewGitCmd(mtCtx, destDir, nil,
		"merge-tree", "--write-tree", "--name-only", "-z",
		"--merge-base="+baseRef, targetTree, checkpointRef,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	outBytes := stdout.Bytes()
	if runErr != nil {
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
		p := string(tokens[i])
		if p != "" && !seen[p] {
			seen[p] = true
			conflicts = append(conflicts, p)
		}
	}
	return conflicts
}

func ParseGitApplyConflicts(stderr string) []string {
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
	msg := strings.TrimSpace(commitMessage)
	if msg == "" {
		msg = "pebble: commit task changes"
	}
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
	if ctx == nil {
		ctx = context.Background()
	}
	stateUpd := LandStateUpdate{
		WorktreePath:  req.WorktreePath,
		Branch:        req.Branch,
		BaseRef:       req.BaseRef,
		CheckpointRef: req.CheckpointRef,
	}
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
		mainRepo, ok = MainRepoRoot(ctx, wtRepo)
		if !ok {
			return nil, stateUpd, fmt.Errorf("main workspace %q is not a git repository", req.Workdir)
		}
	}
	canonicalMain, ok := MainRepoRoot(ctx, mainRepo)
	if !ok {
		canonicalMain = mainRepo
	}

	targetDir := strings.TrimSpace(req.TargetDir)
	isTargetBranchMode := targetDir != ""
	isKeepBranchMode := !isTargetBranchMode && !req.LandToMain

	destDir := mainRepo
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
		destDir = wtRepo
		targetBranch = strings.TrimSpace(req.Branch)
		if targetBranch == "" {
			if b, berr := RunGit(ctx, wtRepo, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
				targetBranch = strings.TrimSpace(b)
			}
		}
	}

	if !isKeepBranchMode && EvalCleanPath(req.WorktreePath) == EvalCleanPath(destDir) {
		return nil, stateUpd, errors.New("cannot land worktree onto itself")
	}

	res := &LandResult{
		TaskID:       req.TaskID,
		Branch:       req.Branch,
		TargetBranch: targetBranch,
		AppliedFiles: []string{},
	}

	unlockRepos := locker.Lock(canonicalMain, mainRepo, destDir)
	defer unlockRepos()

	ckptRef, err := captureCheckpointLocked(ctx, wtRepo, req.TaskID, req.BaseRef)
	if err != nil {
		return nil, stateUpd, fmt.Errorf("capture worktree checkpoint before land: %w", err)
	}
	stateUpd.CheckpointRef = ckptRef

	baseRefName := BaseRefName(req.TaskID)
	var baseRef string
	if req.BaseRef != "" {
		baseRef, _ = RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", req.BaseRef)
	}
	if baseRef == "" {
		baseRef, _ = RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", baseRefName)
	}
	if baseRef == "" {
		if parent, perr := RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", ckptRef+"^"); perr == nil && parent != "" {
			baseRef = parent
		} else {
			baseRef = EmptyGitTreeSHA
		}
	}

	metaArgs := append(
		DeterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, ckptRef, "--", "."),
		PebbleExcludePathspecs()...,
	)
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
			res.Landed = true
			res.Clean = true
			headSHA, _ := RunGit(ctx, wtRepo, nil, "rev-parse", "--verify", "HEAD")
			if headSHA != "" && baseRef != "" && headSHA != baseRef {
				res.CommitSHA = headSHA
				preserveDeliveredBranch = true
			}
		} else {
			sha, cerr := CommitDirChanges(ctx, wtRepo, req.CommitMessage)
			if cerr != nil {
				return nil, stateUpd, fmt.Errorf("commit task changes on %s: %w", targetBranch, cerr)
			}
			res.CommitSHA = sha
			res.Landed = true
			preserveDeliveredBranch = true
			for _, f := range files {
				if f.Path != "" {
					res.AppliedFiles = append(res.AppliedFiles, f.Path)
				}
			}
			if _, uerr := RunGit(ctx, canonicalMain, nil, "update-ref", baseRefName, sha); uerr == nil {
				if strings.HasPrefix(req.BaseRef, "refs/pebble/bases/") {
					_, _ = RunGit(ctx, canonicalMain, nil, "update-ref", "-d", req.BaseRef)
				}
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
		res.Landed = true
		res.Clean = true
	} else {
		checkStderr, checkErr := StreamGitDiffApply(ctx, wtRepo, baseRef, ckptRef, destDir, false, true)
		if checkErr == nil {
			if applyStderr, applyErr := StreamGitDiffApply(ctx, wtRepo, baseRef, ckptRef, destDir, false, false); applyErr != nil {
				res.Landed = false
				res.Error = applyStderr
				res.Conflicts = ParseGitApplyConflicts(applyStderr)
				return res, stateUpd, applyErr
			}
		} else {
			merged, conflicts, mergeMsg, mergeErr := TryThreeWayLand(ctx, wtRepo, baseRef, ckptRef, destDir)
			if !merged {
				if len(conflicts) == 0 {
					conflicts = ParseGitApplyConflicts(checkStderr)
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
			if f.Path != "" {
				res.AppliedFiles = append(res.AppliedFiles, f.Path)
			}
		}
		if ckptSHA, rerr := RunGit(ctx, canonicalMain, nil, "rev-parse", "--verify", ckptRef); rerr == nil && ckptSHA != "" {
			if _, uerr := RunGit(ctx, canonicalMain, nil, "update-ref", baseRefName, ckptSHA); uerr == nil {
				if strings.HasPrefix(req.BaseRef, "refs/pebble/bases/") {
					_, _ = RunGit(ctx, canonicalMain, nil, "update-ref", "-d", req.BaseRef)
				}
				_, _ = RunGit(ctx, canonicalMain, nil, "update-ref", "-d", LegacyDirtyBaseRefName(req.TaskID))
				stateUpd.BaseRef = baseRefName
			}
		}
	}

	if req.RemoveWorktree {
		cleanCtx, cleanCancel := DetachedGitContext(ctx, CleanupTimeout)
		if req.WorktreePath != "" {
			if _, err := RunGit(cleanCtx, canonicalMain, nil, "worktree", "remove", "--force", req.WorktreePath); err != nil {
				if req.StateDir != "" {
					_ = SafeRemoveManagedDir(req.StateDir, req.WorktreePath)
				}
				_, _ = RunGit(cleanCtx, canonicalMain, nil, "worktree", "prune")
			}
			res.RemovedWorktree = true
		}
		if req.Branch != "" && !preserveDeliveredBranch {
			DeleteBranchForce(cleanCtx, canonicalMain, req.Branch)
		}
		DeleteTaskRefs(cleanCtx, canonicalMain, req.TaskID, stateUpd.BaseRef, stateUpd.CheckpointRef)
		cleanCancel()
		stateUpd.WorktreePath = ""
		if !preserveDeliveredBranch {
			stateUpd.Branch = ""
		}
		stateUpd.CheckpointRef = ""
		stateUpd.BaseRef = ""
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
	if ctx == nil {
		ctx = context.Background()
	}
	rbCtx, cancel := DetachedGitContext(ctx, 30*time.Second)
	defer cancel()

	res := &RollbackResult{
		TaskID:       req.TaskID,
		RolledBack:   true,
		Branch:       req.Branch,
		WorktreePath: req.WorktreePath,
	}
	stateUpd := LandStateUpdate{
		WorktreePath:  req.WorktreePath,
		Branch:        req.Branch,
		BaseRef:       req.BaseRef,
		CheckpointRef: req.CheckpointRef,
	}
	baseRefName := BaseRefName(req.TaskID)

	switch {
	case req.Isolation == IsolationWorktree:
		var mainRepo string
		if req.Workdir != "" {
			mainRepo, _ = MainRepoRoot(rbCtx, req.Workdir)
		}
		if mainRepo == "" && req.WorktreePath != "" {
			mainRepo, _ = MainRepoRoot(rbCtx, req.WorktreePath)
		}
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
				if req.Branch != "" {
					DeleteBranchForce(rbCtx, mainRepo, req.Branch)
				}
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
			if mainRepo != "" && req.CheckpointRef != "" {
				_, _ = RunGit(rbCtx, mainRepo, nil, "update-ref", "-d", req.CheckpointRef)
			}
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
			res.RemovedWorktree = true
			stateUpd.WorktreePath = ""
		}

	default:
		if req.CheckpointRef != "" && req.Workdir != "" {
			repoRoot, ok := RepoTopLevel(rbCtx, req.Workdir)
			if !ok {
				return nil, stateUpd, errors.New("task workspace is not an accessible git repository")
			}
			mainRepo, ok := MainRepoRoot(rbCtx, repoRoot)
			if !ok {
				mainRepo = repoRoot
			}
			unlockRepo := locker.Lock(mainRepo)
			defer unlockRepo()

			if _, verr := RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", req.CheckpointRef); verr != nil {
				return nil, stateUpd, fmt.Errorf("verify checkpoint ref %q: %w", req.CheckpointRef, verr)
			}
			var baseRef string
			if req.BaseRef != "" {
				baseRef, _ = RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", req.BaseRef)
			}
			if baseRef == "" {
				baseRef, _ = RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", baseRefName)
			}
			if baseRef == "" {
				if parent, perr := RunGit(rbCtx, repoRoot, nil, "rev-parse", "--verify", req.CheckpointRef+"^"); perr == nil && parent != "" {
					baseRef = parent
				} else {
					baseRef = EmptyGitTreeSHA
				}
			}
			metaArgs := append(
				DeterministicGitDiffArgs("--raw", "--numstat", "-z", baseRef, req.CheckpointRef, "--", "."),
				PebbleExcludePathspecs()...,
			)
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
			stateUpd.CheckpointRef = ""
			stateUpd.BaseRef = ""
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
	if ctx == nil {
		ctx = context.Background()
	}
	rippleID := strings.TrimSpace(req.RippleID)
	targetBranch := strings.TrimSpace(req.TargetBranch)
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
	if !ok {
		mainRepo = repoRoot
	}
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
	if out, err := RunGit(ctx, mainRepo, nil, "worktree", "list", "--porcelain"); err == nil {
		wantRef := "refs/heads/" + targetBranch
		for _, ent := range ParseWorktreeListPorcelain(out) {
			if ent.BranchRef == wantRef {
				unlockRepo()
				return nil, fmt.Errorf("target branch %q is already checked out at %s; pick another branch or close the existing worktree first", targetBranch, ent.Path)
			}
		}
	}

	wtPath := filepath.Join(wtRoot, "ripple-"+SanitizeSegment(rippleID))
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
			_ = CleanupTargetWorktree(ctx, locker, CleanupTargetRequest{
				StateDir:           req.StateDir,
				RepoRoot:           mainRepo,
				TargetWorktreePath: wtPath,
				TargetBranch:       targetBranch,
				DeleteBranch:       createdBranch,
			})
			return nil, fmt.Errorf("target worktree setup command failed: %w", err)
		}
	}

	return &EnsureTargetResult{
		RepoRoot:           repoRoot,
		MainRepo:           mainRepo,
		TargetBranch:       targetBranch,
		TargetWorktreePath: wtPath,
		CreatedBranch:      createdBranch,
	}, nil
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
	if strings.TrimSpace(req.RepoRoot) != "" {
		mainRepo, _ = MainRepoRoot(cleanCtx, req.RepoRoot)
	}
	if mainRepo == "" {
		mainRepo, _ = MainRepoRoot(cleanCtx, wtPath)
	}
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
		if req.DeleteBranch && strings.TrimSpace(req.TargetBranch) != "" {
			DeleteBranchForce(cleanCtx, mainRepo, req.TargetBranch)
		}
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
		if req.Workdir != "" {
			mainRepo, _ = MainRepoRoot(cleanCtx, req.Workdir)
		}
		if mainRepo == "" && req.WorktreePath != "" {
			mainRepo, _ = MainRepoRoot(cleanCtx, req.WorktreePath)
		}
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
			if req.Branch != "" && !req.KeepBranch {
				DeleteBranchForce(cleanCtx, mainRepo, req.Branch)
			}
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
		if pathPart != "" && !IsPebbleExcludedPath(pathPart) {
			seen[pathPart] = true
		}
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
		raw, _, derr := RunGitRaw(ctx, wtPath, nil, 0, diffArgs...)
		if derr == nil {
			for _, tok := range bytes.Split(raw, []byte{0}) {
				p := string(tok)
				if p != "" && !IsPebbleExcludedPath(p) {
					seen[p] = true
				}
			}
		}
	}
	return len(seen), nil
}

func CountBranchUnlandedCommitsStrict(ctx context.Context, mainRepo, branch, baseRef, fallbackBaseRef string) (int, error) {
	if strings.TrimSpace(mainRepo) == "" || strings.TrimSpace(branch) == "" {
		return 0, nil
	}
	if !branchExists(ctx, mainRepo, branch) {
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
		if p != "" && !IsPebbleExcludedPath(p) {
			count++
		}
	}
	return count, nil
}
