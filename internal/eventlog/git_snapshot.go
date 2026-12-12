package eventlog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	gitPackMagic        = "PBLG"
	gitPackFormatVer    = uint8(1)
	defaultSnapshotMsg  = "pebble anonymous workspace snapshot"
	snapshotAuthorName  = "Pebble Snapshot"
	snapshotAuthorEmail = "snapshot@pebble.local"
)

var (
	// ErrInvalidGitSHA indicates a malformed Git object SHA string.
	ErrInvalidGitSHA = errors.New("invalid git object sha")

	// ErrInvalidGitPack indicates a corrupt or unrecognized snapshot pack header.
	ErrInvalidGitPack = errors.New("invalid git snapshot pack")
)

// GitSnapshot describes an anonymous Git commit snapshot captured without
// mutating HEAD, branches, or the repository's real .git/index.
type GitSnapshot struct {
	CommitSHA  string    `json:"commitSha"`
	TreeSHA    string    `json:"treeSha"`
	ParentSHA  string    `json:"parentSha,omitempty"`
	RootCommit string    `json:"rootCommit,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
}

type gitPackHeader struct {
	Version    uint8  `cbor:"1,keyasint"`
	CommitSHA  string `cbor:"2,keyasint"`
	TreeSHA    string `cbor:"3,keyasint"`
	ParentSHA  string `cbor:"4,keyasint,omitempty"`
	BaseSHA    string `cbor:"5,keyasint,omitempty"`
	RootCommit string `cbor:"6,keyasint,omitempty"`
}

func isValidGitSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func safeGitArgs(args ...string) []string {
	full := make([]string, 0, len(args)+8)
	full = append(full,
		"-c", "core.quotepath=false",
		"-c", "core.hooksPath="+os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
	)
	full = append(full, args...)
	return full
}

func sanitizeGitEnv(extra ...string) []string {
	drop := map[string]bool{
		"GIT_DIR":                          true,
		"GIT_WORK_TREE":                    true,
		"GIT_INDEX_FILE":                   true,
		"GIT_OBJECT_DIRECTORY":             true,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_COMMON_DIR":                   true,
		"GIT_TERMINAL_PROMPT":              true,
		"GIT_CONFIG_COUNT":                 true,
		"GIT_CONFIG_PARAMETERS":            true,
		"GIT_EXTERNAL_DIFF":                true,
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extra)+1)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && (drop[k] || strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_")) {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_TERMINAL_PROMPT=0")
	return append(out, extra...)
}

func runGit(ctx context.Context, dir string, env []string, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", safeGitArgs(args...)...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	} else {
		cmd.Env = sanitizeGitEnv()
	}
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s: %w", strings.Join(args, " "), msg, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func resolveGitTopLevel(ctx context.Context, repoDir string) (string, error) {
	if strings.TrimSpace(repoDir) == "" {
		return "", errors.New("repository directory is empty")
	}
	top, err := runGit(ctx, repoDir, nil, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("resolve git repository root: %w", err)
	}
	return top, nil
}

func copyFileReadOnly(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func findRootCommit(ctx context.Context, topLevel, commitSHA string) string {
	out, err := runGit(ctx, topLevel, nil, nil, "rev-list", "--max-parents=0", commitSHA)
	if err != nil || out == "" {
		return ""
	}
	lines := strings.Split(out, "\n")
	cand := strings.TrimSpace(lines[0])
	if isValidGitSHA(cand) {
		return strings.ToLower(cand)
	}
	return ""
}

// CreateGitSnapshot captures a lossless anonymous Git commit snapshot of the
// workspace (including modified, deleted, and untracked files while respecting
// .gitignore) using an isolated temporary GIT_INDEX_FILE.
// It never modifies HEAD, branches, refs, or the user's real .git/index.
func CreateGitSnapshot(ctx context.Context, repoDir, message string) (GitSnapshot, error) {
	topLevel, err := resolveGitTopLevel(ctx, repoDir)
	if err != nil {
		return GitSnapshot{}, err
	}
	if strings.TrimSpace(message) == "" {
		message = defaultSnapshotMsg
	}

	parentSHA, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", "HEAD")
	if err != nil {
		// Unborn HEAD (repository has no commits yet) is supported cleanly.
		parentSHA = ""
	}

	realIndexRel, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--git-path", "index")
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("locate git index: %w", err)
	}
	realIndexPath := realIndexRel
	if !filepath.IsAbs(realIndexPath) {
		realIndexPath = filepath.Join(topLevel, realIndexPath)
	}

	tmpDir, err := os.MkdirTemp("", "pebble-git-idx-*")
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("create temp index dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Important: tmpIndex must not exist as an empty 0-byte file before git add -A.
	// If the real index exists, copy it read-only so tracked-but-gitignored files are preserved.
	tmpIndex := filepath.Join(tmpDir, "index")
	if info, statErr := os.Stat(realIndexPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
		if err := copyFileReadOnly(realIndexPath, tmpIndex); err != nil {
			return GitSnapshot{}, fmt.Errorf("copy git index to temporary path: %w", err)
		}
	}

	snapEnv := sanitizeGitEnv(
		"GIT_INDEX_FILE="+tmpIndex,
		"GIT_AUTHOR_NAME="+snapshotAuthorName,
		"GIT_AUTHOR_EMAIL="+snapshotAuthorEmail,
		"GIT_COMMITTER_NAME="+snapshotAuthorName,
		"GIT_COMMITTER_EMAIL="+snapshotAuthorEmail,
	)

	if _, err := runGit(ctx, topLevel, snapEnv, nil, "add", "-A"); err != nil {
		return GitSnapshot{}, fmt.Errorf("stage snapshot into temp index: %w", err)
	}

	treeSHA, err := runGit(ctx, topLevel, snapEnv, nil, "write-tree")
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("write snapshot tree: %w", err)
	}
	if !isValidGitSHA(treeSHA) {
		return GitSnapshot{}, fmt.Errorf("%w: unexpected tree sha %q", ErrInvalidGitSHA, treeSHA)
	}

	commitArgs := []string{"commit-tree", treeSHA, "-m", message}
	if parentSHA != "" {
		if !isValidGitSHA(parentSHA) {
			return GitSnapshot{}, fmt.Errorf("%w: unexpected parent sha %q", ErrInvalidGitSHA, parentSHA)
		}
		commitArgs = append(commitArgs, "-p", parentSHA)
	}
	commitSHA, err := runGit(ctx, topLevel, snapEnv, nil, commitArgs...)
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("create anonymous snapshot commit: %w", err)
	}
	if !isValidGitSHA(commitSHA) {
		return GitSnapshot{}, fmt.Errorf("%w: unexpected commit sha %q", ErrInvalidGitSHA, commitSHA)
	}

	rootCommit := findRootCommit(ctx, topLevel, commitSHA)
	if rootCommit == "" {
		rootCommit = strings.ToLower(commitSHA)
	}

	return GitSnapshot{
		CommitSHA:  strings.ToLower(commitSHA),
		TreeSHA:    strings.ToLower(treeSHA),
		ParentSHA:  strings.ToLower(parentSHA),
		RootCommit: rootCommit,
		CreatedAt:  time.Now().UTC(),
	}, nil
}

// ExportGitPack exports commitSHA (either full history when baseCommit is empty,
// or incremental range baseCommit..commitSHA) as a self-describing Git pack stream
// without creating or modifying any Git refs.
func ExportGitPack(ctx context.Context, repoDir, commitSHA, baseCommit string, w io.Writer) error {
	if w == nil {
		return errors.New("pack output writer is nil")
	}
	topLevel, err := resolveGitTopLevel(ctx, repoDir)
	if err != nil {
		return err
	}
	commitSHA = strings.TrimSpace(commitSHA)
	if !isValidGitSHA(commitSHA) {
		return fmt.Errorf("%w: commit %q", ErrInvalidGitSHA, commitSHA)
	}
	resolvedCommit, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", commitSHA+"^{commit}")
	if err != nil {
		return fmt.Errorf("verify snapshot commit: %w", err)
	}
	treeSHA, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", resolvedCommit+"^{tree}")
	if err != nil {
		return fmt.Errorf("resolve snapshot tree: %w", err)
	}
	parentSHA, _ := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", resolvedCommit+"^1")
	rootCommit := findRootCommit(ctx, topLevel, resolvedCommit)

	revRange := resolvedCommit
	baseCommit = strings.TrimSpace(baseCommit)
	if baseCommit != "" {
		if !isValidGitSHA(baseCommit) {
			return fmt.Errorf("%w: base commit %q", ErrInvalidGitSHA, baseCommit)
		}
		resolvedBase, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", baseCommit+"^{commit}")
		if err != nil {
			return fmt.Errorf("verify base commit: %w", err)
		}
		baseCommit = strings.ToLower(resolvedBase)
		revRange = resolvedBase + ".." + resolvedCommit
	}

	hdr := gitPackHeader{
		Version:    gitPackFormatVer,
		CommitSHA:  strings.ToLower(resolvedCommit),
		TreeSHA:    strings.ToLower(treeSHA),
		ParentSHA:  strings.ToLower(parentSHA),
		BaseSHA:    baseCommit,
		RootCommit: rootCommit,
	}
	if _, err := w.Write([]byte(gitPackMagic)); err != nil {
		return fmt.Errorf("write pack magic: %w", err)
	}
	if err := writeFramedCBOR(w, hdr); err != nil {
		return fmt.Errorf("write pack header: %w", err)
	}

	env := sanitizeGitEnv()
	revList := exec.CommandContext(ctx, "git", safeGitArgs("rev-list", "--objects", revRange)...)
	revList.Dir = topLevel
	revList.Env = env
	var revStderr bytes.Buffer
	revList.Stderr = &revStderr

	packObj := exec.CommandContext(ctx, "git", safeGitArgs("pack-objects", "--stdout", "--quiet")...)
	packObj.Dir = topLevel
	packObj.Env = env
	packObj.Stdout = w
	var packStderr bytes.Buffer
	packObj.Stderr = &packStderr

	pipeR, pipeW := io.Pipe()
	revList.Stdout = pipeW
	packObj.Stdin = pipeR

	if err := revList.Start(); err != nil {
		_ = pipeR.Close()
		_ = pipeW.Close()
		return fmt.Errorf("start git rev-list: %w", err)
	}
	if err := packObj.Start(); err != nil {
		_ = pipeW.Close()
		_ = pipeR.Close()
		_ = revList.Wait()
		return fmt.Errorf("start git pack-objects: %w", err)
	}

	revErrCh := make(chan error, 1)
	go func() {
		err := revList.Wait()
		_ = pipeW.Close()
		revErrCh <- err
	}()

	packErr := packObj.Wait()
	_ = pipeR.Close()
	revErr := <-revErrCh

	if revErr != nil {
		return fmt.Errorf("git rev-list --objects: %s: %w", strings.TrimSpace(revStderr.String()), revErr)
	}
	if packErr != nil {
		return fmt.Errorf("git pack-objects: %s: %w", strings.TrimSpace(packStderr.String()), packErr)
	}
	return nil
}

func readGitPackHeader(r io.Reader) (gitPackHeader, error) {
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return gitPackHeader{}, fmt.Errorf("%w: read magic: %v", ErrInvalidGitPack, err)
	}
	if string(magic[:]) != gitPackMagic {
		return gitPackHeader{}, fmt.Errorf("%w: unexpected magic %q", ErrInvalidGitPack, string(magic[:]))
	}
	var hdr gitPackHeader
	if err := readFramedCBOR(r, &hdr); err != nil {
		return gitPackHeader{}, fmt.Errorf("%w: read header: %v", ErrInvalidGitPack, err)
	}
	if hdr.Version != gitPackFormatVer {
		return gitPackHeader{}, fmt.Errorf("%w: unsupported version %d", ErrInvalidGitPack, hdr.Version)
	}
	if !isValidGitSHA(hdr.CommitSHA) {
		return gitPackHeader{}, fmt.Errorf("%w: commit %q", ErrInvalidGitSHA, hdr.CommitSHA)
	}
	if hdr.TreeSHA != "" && !isValidGitSHA(hdr.TreeSHA) {
		return gitPackHeader{}, fmt.Errorf("%w: tree %q", ErrInvalidGitSHA, hdr.TreeSHA)
	}
	if hdr.BaseSHA != "" && !isValidGitSHA(hdr.BaseSHA) {
		return gitPackHeader{}, fmt.Errorf("%w: base %q", ErrInvalidGitSHA, hdr.BaseSHA)
	}
	return hdr, nil
}

func unpackGitStream(ctx context.Context, repoDir string, packStream io.Reader) error {
	_, err := runGit(ctx, repoDir, nil, packStream, "unpack-objects", "-q")
	return err
}

// RestoreGitPackToDir unpacks a snapshot pack stream into targetDir (initializing
// a Git repository if one does not already exist) and checks out the snapshot
// commit in detached HEAD state so every file in the snapshot is materialized.
func RestoreGitPackToDir(ctx context.Context, r io.Reader, targetDir string) (GitSnapshot, error) {
	if r == nil {
		return GitSnapshot{}, errors.New("pack reader is nil")
	}
	if strings.TrimSpace(targetDir) == "" {
		return GitSnapshot{}, errors.New("target directory is empty")
	}
	hdr, err := readGitPackHeader(r)
	if err != nil {
		return GitSnapshot{}, err
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return GitSnapshot{}, fmt.Errorf("create target dir: %w", err)
	}
	if _, err := os.Stat(filepath.Join(targetDir, ".git")); os.IsNotExist(err) {
		if _, err := runGit(ctx, targetDir, nil, nil, "init", "--quiet"); err != nil {
			return GitSnapshot{}, fmt.Errorf("init target git repo: %w", err)
		}
	}
	if err := unpackGitStream(ctx, targetDir, r); err != nil {
		return GitSnapshot{}, fmt.Errorf("unpack snapshot objects: %w", err)
	}
	if _, err := runGit(ctx, targetDir, nil, nil, "checkout", "--force", "--detach", hdr.CommitSHA); err != nil {
		return GitSnapshot{}, fmt.Errorf("checkout snapshot commit: %w", err)
	}
	return GitSnapshot{
		CommitSHA:  hdr.CommitSHA,
		TreeSHA:    hdr.TreeSHA,
		ParentSHA:  hdr.ParentSHA,
		RootCommit: hdr.RootCommit,
		CreatedAt:  time.Now().UTC(),
	}, nil
}

// RestoreGitPackToWorktree imports a full or incremental snapshot pack into an
// existing repository's object database without modifying its HEAD or index, and
// materializes the snapshot in an isolated detached worktree at worktreeDir.
func RestoreGitPackToWorktree(ctx context.Context, repoDir string, r io.Reader, worktreeDir string) (GitSnapshot, error) {
	if r == nil {
		return GitSnapshot{}, errors.New("pack reader is nil")
	}
	if strings.TrimSpace(worktreeDir) == "" {
		return GitSnapshot{}, errors.New("worktree directory is empty")
	}
	topLevel, err := resolveGitTopLevel(ctx, repoDir)
	if err != nil {
		return GitSnapshot{}, err
	}
	hdr, err := readGitPackHeader(r)
	if err != nil {
		return GitSnapshot{}, err
	}
	if hdr.BaseSHA != "" {
		if _, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", hdr.BaseSHA+"^{commit}"); err != nil {
			return GitSnapshot{}, fmt.Errorf("repository missing base commit %s: %w", hdr.BaseSHA, err)
		}
	}
	if err := unpackGitStream(ctx, topLevel, r); err != nil {
		return GitSnapshot{}, fmt.Errorf("unpack snapshot objects into repo: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(worktreeDir), 0o755); err != nil {
		return GitSnapshot{}, fmt.Errorf("create worktree parent dir: %w", err)
	}
	if _, err := runGit(ctx, topLevel, nil, nil, "worktree", "add", "--detach", worktreeDir, hdr.CommitSHA); err != nil {
		return GitSnapshot{}, fmt.Errorf("add snapshot worktree: %w", err)
	}
	return GitSnapshot{
		CommitSHA:  hdr.CommitSHA,
		TreeSHA:    hdr.TreeSHA,
		ParentSHA:  hdr.ParentSHA,
		RootCommit: hdr.RootCommit,
		CreatedAt:  time.Now().UTC(),
	}, nil
}
