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

const gitPackMagic, gitPackFormatVer, defaultSnapshotMsg, snapshotAuthorName, snapshotAuthorEmail = "PBLG", uint8(1), "pebble anonymous workspace snapshot", "Pebble Snapshot", "snapshot@pebble.local"

var ErrInvalidGitSHA, ErrInvalidGitPack = errors.New("invalid git object sha"), errors.New("invalid git snapshot pack")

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
		if c := s[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
func safeGitArgs(args ...string) []string {
	full := make([]string, 0, len(args)+8)
	full = append(full, "-c", "core.quotepath=false", "-c", "core.hooksPath="+os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never")
	full = append(full, args...)
	return full
}
func sanitizeGitEnv(extra ...string) []string {
	drop, base := map[string]bool{"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_COMMON_DIR": true, "GIT_TERMINAL_PROMPT": true, "GIT_CONFIG_COUNT": true, "GIT_CONFIG_PARAMETERS": true, "GIT_EXTERNAL_DIFF": true}, os.Environ()
	out := make([]string, 0, len(base)+len(extra)+1)
	for _, kv := range base {
		if k, _, ok := strings.Cut(kv, "="); ok && (drop[k] || strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_")) {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_TERMINAL_PROMPT=0")
	return append(out, extra...)
}
func validateGitDir(dir string) (string, error) {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return "", errors.New("git directory is empty")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", fmt.Errorf("git directory %q is not accessible: %w", clean, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("git directory %q is not a directory", clean)
	}
	return clean, nil
}
func safeGitDirArgs(dir string, args ...string) []string {
	full := make([]string, 0, len(args)+10)
	full = append(full, "-C", dir)
	full = append(full, safeGitArgs(args...)...)
	return full
}
func runGit(ctx context.Context, dir string, env []string, stdin io.Reader, args ...string) (string, error) {
	validDir, err := validateGitDir(dir)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", safeGitDirArgs(validDir, args...)...)
	if env != nil {
		cmd.Env = env
	} else {
		cmd.Env = sanitizeGitEnv()
	}
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		zzIf(msg == "", func() { msg = err.Error() })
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
	if cand := strings.TrimSpace(lines[0]); isValidGitSHA(cand) {
		return strings.ToLower(cand)
	}
	return ""
}
func CreateGitSnapshot(ctx context.Context, repoDir, message string) (GitSnapshot, error) {
	topLevel, err := resolveGitTopLevel(ctx, repoDir)
	if err != nil {
		return GitSnapshot{}, err
	}
	zzIf(strings.TrimSpace(message) == "", func() { message = defaultSnapshotMsg })
	parentSHA, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", "HEAD")
	zzIf(err != nil, func() { parentSHA = "" })
	realIndexRel, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--git-path", "index")
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("locate git index: %w", err)
	}
	realIndexPath := realIndexRel
	zzIf(!filepath.IsAbs(realIndexPath), func() { realIndexPath = filepath.Join(topLevel, realIndexPath) })
	tmpDir, err := os.MkdirTemp("", "pebble-git-idx-*")
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("create temp index dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	tmpIndex := filepath.Join(tmpDir, "index")
	if info, statErr := os.Stat(realIndexPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
		if err := copyFileReadOnly(realIndexPath, tmpIndex); err != nil {
			return GitSnapshot{}, fmt.Errorf("copy git index to temporary path: %w", err)
		}
	}
	snapEnv := sanitizeGitEnv("GIT_INDEX_FILE="+tmpIndex, "GIT_AUTHOR_NAME="+snapshotAuthorName, "GIT_AUTHOR_EMAIL="+snapshotAuthorEmail, "GIT_COMMITTER_NAME="+snapshotAuthorName, "GIT_COMMITTER_EMAIL="+snapshotAuthorEmail)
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
	zzIf(rootCommit == "", func() { rootCommit = strings.ToLower(commitSHA) })
	return GitSnapshot{CommitSHA: strings.ToLower(commitSHA), TreeSHA: strings.ToLower(treeSHA), ParentSHA: strings.ToLower(parentSHA), RootCommit: rootCommit, CreatedAt: time.Now().UTC()}, nil
}
func ExportGitPack(ctx context.Context, repoDir, commitSHA, baseCommit string, w io.Writer) error {
	if w == nil {
		return errors.New("pack output writer is nil")
	}
	topLevel, err := resolveGitTopLevel(ctx, repoDir)
	if err != nil {
		return err
	}
	if commitSHA = strings.TrimSpace(commitSHA); !isValidGitSHA(commitSHA) {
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
	rootCommit, revRange := findRootCommit(ctx, topLevel, resolvedCommit), resolvedCommit
	if baseCommit = strings.TrimSpace(baseCommit); baseCommit != "" {
		if !isValidGitSHA(baseCommit) {
			return fmt.Errorf("%w: base commit %q", ErrInvalidGitSHA, baseCommit)
		}
		resolvedBase, err := runGit(ctx, topLevel, nil, nil, "rev-parse", "--verify", baseCommit+"^{commit}")
		if err != nil {
			return fmt.Errorf("verify base commit: %w", err)
		}
		baseCommit, revRange = strings.ToLower(resolvedBase), resolvedBase+".."+resolvedCommit
	}
	hdr := gitPackHeader{Version: gitPackFormatVer, CommitSHA: strings.ToLower(resolvedCommit), TreeSHA: strings.ToLower(treeSHA), ParentSHA: strings.ToLower(parentSHA), BaseSHA: baseCommit, RootCommit: rootCommit}
	if _, err := w.Write([]byte(gitPackMagic)); err != nil {
		return fmt.Errorf("write pack magic: %w", err)
	}
	if err := writeFramedCBOR(w, hdr); err != nil {
		return fmt.Errorf("write pack header: %w", err)
	}
	validTop, err := validateGitDir(topLevel)
	if err != nil {
		return err
	}
	env, revList := sanitizeGitEnv(), exec.CommandContext(ctx, "git", safeGitDirArgs(validTop, "rev-list", "--objects", revRange)...)
	revList.Env = env
	var revStderr bytes.Buffer
	revList.Stderr = &revStderr
	packObj := exec.CommandContext(ctx, "git", safeGitDirArgs(validTop, "pack-objects", "--stdout", "--quiet")...)
	packObj.Env, packObj.Stdout = env, w
	var packStderr bytes.Buffer
	packObj.Stderr = &packStderr
	pipeR, pipeW := io.Pipe()
	revList.Stdout, packObj.Stdin = pipeW, pipeR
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
	if revErr := <-revErrCh; revErr != nil {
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
	return GitSnapshot{CommitSHA: hdr.CommitSHA, TreeSHA: hdr.TreeSHA, ParentSHA: hdr.ParentSHA, RootCommit: hdr.RootCommit, CreatedAt: time.Now().UTC()}, nil
}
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
	return GitSnapshot{CommitSHA: hdr.CommitSHA, TreeSHA: hdr.TreeSHA, ParentSHA: hdr.ParentSHA, RootCommit: hdr.RootCommit, CreatedAt: time.Now().UTC()}, nil
}
