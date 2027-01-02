package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const gitIgnoreBegin, gitIgnoreEnd, legacyGitIgnoreBegin, legacyGitIgnoreEnd = "# pebble-sync:begin", "# pebble-sync:end", "# bot-hub-sync:begin", "# bot-hub-sync:end"

var managedIgnoreLines = []string{".env", ".env.*", "config/bots.json", "state/", "*.db", "*.db-wal", "*.db-shm", "*.db-journal", "*.sqlite", "*.sqlite-wal", "*.sqlite-shm", "*.sqlite-journal", "*.sqlite3", "*.sqlite3-wal", "*.sqlite3-shm", "*.sqlite3-journal", "*.tmp", "*.part", "*.swp", "*.swo", "*.lock", "*.session", "*.session-journal", "*.session-wal", "*.session-shm", ".sync-*", "media/", "bin/", "build/", "*.dSYM/", "*.xcresult/", "*.debug.dylib", "*.dylib", "*.a", "*.o", "CompilationCache.noindex/", "bot-hub-desktop", "**/.pebble/", "**/.venv/", "**/venv/", "**/__pycache__/", "**/.mypy_cache/", "**/.pytest_cache/", "*.pyc", "*.pyo", "**/opencode.json", "**/.agents/mcp_config.json", "**/.pi/mcp.json", "**/PEBBLE.md", "**/BOT_HUB.md", "**/CLAUDE.md", "**/.agents/skills/pebble-setup/**", "**/.claude/skills/pebble-setup/**", "**/.agents/skills/pebble-ripple/**", "**/.claude/skills/pebble-ripple/**", "**/.agents/rules/pebble.md", "**/.agents/rules/bot-hub.md", "**/.agents/rules/user-prefs.md", "workspaces/*/_shared", "!workspaces/_shared/", "*.conflict-*"}

type CheckpointResult struct {
	Committed bool   `json:"committed"`
	Pushed    bool   `json:"pushed"`
	Branch    string `json:"branch"`
	CommitSHA string `json:"commitSha,omitempty"`
	Message   string `json:"message,omitempty"`
}
type PullResult struct {
	Pulled       bool     `json:"pulled"`
	Branch       string   `json:"branch"`
	ConfigChange bool     `json:"configChanged"`
	AddedBots    []string `json:"addedBots,omitempty"`
	UpdatedBots  []string `json:"updatedBots,omitempty"`
}

func EnsureGitIgnore(projectRoot string) error {
	if strings.TrimSpace(projectRoot) == "" {
		return errors.New("projectRoot is required")
	}
	p, existing := filepath.Join(projectRoot, ".gitignore"), ""
	if raw, err := os.ReadFile(p); err == nil {
		existing = string(raw)
	}
	block, start, end, endMarkerLen := gitIgnoreBegin+"\n"+strings.Join(managedIgnoreLines, "\n")+"\n"+gitIgnoreEnd, strings.Index(existing, gitIgnoreBegin), strings.Index(existing, gitIgnoreEnd), len(gitIgnoreEnd)
	if start < 0 || end <= start {
		start, end, endMarkerLen = strings.Index(existing, legacyGitIgnoreBegin), strings.Index(existing, legacyGitIgnoreEnd), len(legacyGitIgnoreEnd)
	}
	var updated string
	if start >= 0 && end > start {
		end += endMarkerLen
		updated = existing[:start] + block + existing[end:]
	} else {
		if trimmed := strings.TrimRight(existing, "\r\n"); trimmed == "" {
			updated = block + "\n"
		} else {
			updated = trimmed + "\n\n" + block + "\n"
		}
	}
	zzIf(!strings.HasSuffix(updated, "\n"), func() { updated += "\n" })
	if updated == existing {
		return nil
	}
	return os.WriteFile(p, []byte(updated), 0o644)
}
func CheckpointPush(ctx context.Context, cfg *config.HubConfig, hostID string) (CheckpointResult, error) {
	return CheckpointPushWithExport(ctx, cfg, hostID, nil)
}
func CheckpointPushWithExport(ctx context.Context, cfg *config.HubConfig, hostID string, exportFn ExportPortableFunc) (CheckpointResult, error) {
	if cfg == nil || strings.TrimSpace(cfg.ProjectRoot) == "" {
		return CheckpointResult{}, errors.New("hub config with projectRoot is required")
	}
	root := cfg.ProjectRoot
	if err := EnsureGitIgnore(root); err != nil {
		return CheckpointResult{}, err
	}
	portablePath := filepath.Join(root, "config", "portable.json")
	if err := os.MkdirAll(filepath.Dir(portablePath), 0o755); err != nil {
		return CheckpointResult{}, err
	}
	var bundle config.PortableBundle
	if exportFn != nil {
		bundle = exportFn(hostID)
	} else {
		bundle = config.ExportPortable(cfg, hostID)
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return CheckpointResult{}, err
	}
	raw = append(raw, '\n')
	if err := atomicWriteFile(portablePath, raw, 0o644, time.Time{}); err != nil {
		return CheckpointResult{}, err
	}
	branch, repoURL := "main", ""
	if cfg.Sync != nil && cfg.Sync.Git != nil {
		branch = cfg.Sync.Git.EffectiveBranch()
		repoURL = strings.TrimSpace(cfg.Sync.Git.RepoURL)
	}
	if err := ensureGitRepo(ctx, root, branch, repoURL); err != nil {
		return CheckpointResult{}, err
	}
	if _, err := runGit(ctx, root, "add", "-A"); err != nil {
		return CheckpointResult{}, err
	}
	if err := unstageSensitiveCheckpointPaths(ctx, root); err != nil {
		return CheckpointResult{}, err
	}
	staged, err := hasStagedChanges(ctx, root)
	if err != nil {
		return CheckpointResult{}, err
	}
	res := CheckpointResult{Branch: branch}
	if staged {
		tag := sanitizeHostTag(hostID)
		msg := fmt.Sprintf("chore(sync): checkpoint from %s", tag)
		if _, err := runGit(ctx, root, "commit", "-m", msg); err != nil {
			return CheckpointResult{}, err
		}
		res.Committed, res.Message = true, msg
		if sha, err := runGit(ctx, root, "rev-parse", "--short", "HEAD"); err == nil {
			res.CommitSHA = strings.TrimSpace(sha)
		}
	}
	if hasOriginRemote(ctx, root) {
		if _, err := runGit(ctx, root, "push", "-u", "origin", branch); err != nil {
			return res, err
		}
		res.Pushed = true
	}
	return res, nil
}
func CheckpointPull(ctx context.Context, cfg *config.HubConfig) (PullResult, error) {
	return CheckpointPullWithApply(ctx, cfg, nil)
}
func CheckpointPullWithApply(ctx context.Context, cfg *config.HubConfig, applyFn ApplyPortableFunc) (PullResult, error) {
	if cfg == nil || strings.TrimSpace(cfg.ProjectRoot) == "" {
		return PullResult{}, errors.New("hub config with projectRoot is required")
	}
	root := cfg.ProjectRoot
	if err := EnsureGitIgnore(root); err != nil {
		return PullResult{}, err
	}
	branch, repoURL := "main", ""
	if cfg.Sync != nil && cfg.Sync.Git != nil {
		branch = cfg.Sync.Git.EffectiveBranch()
		repoURL = strings.TrimSpace(cfg.Sync.Git.RepoURL)
	}
	if err := ensureGitRepo(ctx, root, branch, repoURL); err != nil {
		return PullResult{}, err
	}
	res := PullResult{Branch: branch}
	if hasOriginRemote(ctx, root) {
		if _, headErr := runGit(ctx, root, "rev-parse", "--verify", "HEAD"); headErr != nil {
			if _, err := runGit(ctx, root, "fetch", "origin", branch); err != nil {
				return res, err
			}
			if _, err := runGit(ctx, root, "checkout", "-f", "-B", branch, "FETCH_HEAD"); err != nil {
				return res, err
			}
		} else {
			_, pullErr := runGit(ctx, root, "pull", "--rebase", "--autostash", "origin", branch)
			resolvedAny, resolveErr := resolveRebaseConflicts(ctx, root)
			if resolveErr != nil {
				zzIf(isRebaseInProgress(root), func() { _, _ = runGit(ctx, root, "rebase", "--abort") })
				if pullErr != nil {
					return res, fmt.Errorf("%w (auto-resolve: %v)", pullErr, resolveErr)
				}
				return res, resolveErr
			}
			if pullErr != nil && (!resolvedAny || isRebaseInProgress(root)) {
				zzIf(isRebaseInProgress(root), func() { _, _ = runGit(ctx, root, "rebase", "--abort") })
				return res, pullErr
			}
		}
		res.Pulled = true
	}
	glueCfg, portablePath := cfg, filepath.Join(root, "config", "portable.json")
	if raw, err := os.ReadFile(portablePath); err == nil {
		var bundle config.PortableBundle
		if err := json.Unmarshal(raw, &bundle); err != nil {
			return res, fmt.Errorf("parse portable.json: %w", err)
		}
		var changed bool
		var added, updated []string
		var aErr error
		if applyFn != nil {
			var snap *config.HubConfig
			changed, added, updated, snap, aErr = applyFn(bundle)
			zzIf(snap != nil, func() { glueCfg = snap })
		} else {
			changed, added, updated, aErr = config.ApplyPortable(cfg, bundle)
		}
		if aErr != nil {
			return res, aErr
		}
		res.ConfigChange, res.AddedBots, res.UpdatedBots = changed, added, updated
	}
	if err := RebuildWorkspaceGlue(glueCfg); err != nil {
		return res, err
	}
	return res, nil
}
func ensureGitRepo(ctx context.Context, root, branch, repoURL string) error {
	if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
		if _, err := runGit(ctx, root, "init", "-b", branch); err != nil {
			if _, err2 := runGit(ctx, root, "init"); err2 != nil {
				return err2
			}
			_, _ = runGit(ctx, root, "checkout", "-B", branch)
		}
	}
	if name, err := runGit(ctx, root, "config", "--get", "user.name"); err != nil || strings.TrimSpace(name) == "" {
		_, _ = runGit(ctx, root, "config", "user.name", "Pebble Sync")
	}
	if email, err := runGit(ctx, root, "config", "--get", "user.email"); err != nil || strings.TrimSpace(email) == "" {
		_, _ = runGit(ctx, root, "config", "user.email", "sync@pebble.local")
	}
	if repoURL != "" {
		if cur, err := runGit(ctx, root, "remote", "get-url", "origin"); err != nil {
			if _, err2 := runGit(ctx, root, "remote", "add", "origin", repoURL); err2 != nil {
				return err2
			}
		} else if strings.TrimSpace(cur) != repoURL {
			if _, err2 := runGit(ctx, root, "remote", "set-url", "origin", repoURL); err2 != nil {
				return err2
			}
		}
	}
	return nil
}
func hasOriginRemote(ctx context.Context, root string) bool {
	out, err := runGit(ctx, root, "remote", "get-url", "origin")
	return err == nil && strings.TrimSpace(out) != ""
}
func isRebaseInProgress(root string) bool {
	if _, err := os.Stat(filepath.Join(root, ".git", "rebase-merge")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "rebase-apply")); err == nil {
		return true
	}
	return false
}
func hasStagedChanges(ctx context.Context, root string) (bool, error) {
	out, err := runGitBytes(ctx, root, "diff", "--cached", "--name-only")
	if err != nil {
		return false, err
	}
	return len(bytes.TrimSpace(out)) > 0, nil
}
func resolveRebaseConflicts(ctx context.Context, root string) (bool, error) {
	resolvedAny := false
	for step := 0; step < 10; step++ {
		out, err := runGit(ctx, root, "diff", "--name-only", "--diff-filter=U")
		if err != nil {
			return resolvedAny, err
		}
		var conflicted []string
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if f := strings.TrimSpace(line); f != "" {
				conflicted = append(conflicted, f)
			}
		}
		if len(conflicted) == 0 {
			if resolvedAny && isRebaseInProgress(root) {
				return resolvedAny, errors.New("rebase still in progress with no unmerged files")
			}
			return resolvedAny, nil
		}
		resolvedAny = true
		for _, rel := range conflicted {
			ours, errOurs := runGitBytes(ctx, root, "show", ":2:"+rel)
			theirs, errTheirs := runGitBytes(ctx, root, "show", ":3:"+rel)
			if errOurs == nil {
				if abs, sErr := safeJoinAllowConfig(root, rel); sErr == nil {
					if wErr := atomicWriteFile(abs, ours, 0o644, time.Time{}); wErr != nil {
						return resolvedAny, wErr
					}
				}
			} else if errTheirs == nil {
				if abs, sErr := safeJoinAllowConfig(root, rel); sErr == nil {
					if wErr := atomicWriteFile(abs, theirs, 0o644, time.Time{}); wErr != nil {
						return resolvedAny, wErr
					}
				}
			}
			if errOurs == nil && errTheirs == nil && !bytes.Equal(ours, theirs) {
				conflictRel := conflictRelPath(rel, "checkpoint")
				if cAbs, sErr := safeJoinAllowConfig(root, conflictRel); sErr == nil {
					if wErr := atomicWriteFile(cAbs, theirs, 0o644, time.Time{}); wErr != nil {
						return resolvedAny, wErr
					}
				}
			}
			if _, addErr := runGit(ctx, root, "add", rel); addErr != nil {
				return resolvedAny, addErr
			}
		}
		if !isRebaseInProgress(root) {
			_, _ = runGit(ctx, root, "reset", "HEAD")
			_, _ = runGit(ctx, root, "stash", "drop")
			return resolvedAny, nil
		}
		if staged, sErr := hasStagedChanges(ctx, root); sErr == nil && !staged {
			if _, skipErr := runGit(ctx, root, "rebase", "--skip"); skipErr == nil {
				if !isRebaseInProgress(root) {
					return resolvedAny, nil
				}
			}
			continue
		}
		validRoot, dirErr := validateCheckpointGitDir(root)
		if dirErr != nil {
			return resolvedAny, dirErr
		}
		cmd := exec.CommandContext(ctx, "git", "-C", validRoot, "rebase", "--continue")
		cmd.Env = append(os.Environ(), "GIT_EDITOR=true")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if contErr := cmd.Run(); contErr == nil {
			if !isRebaseInProgress(root) {
				return resolvedAny, nil
			}
			continue
		}
		if combined := strings.ToLower(stdout.String() + "\n" + stderr.String()); strings.Contains(combined, "nothing to commit") || strings.Contains(combined, "no changes") || strings.Contains(combined, "empty") {
			if _, skipErr := runGit(ctx, root, "rebase", "--skip"); skipErr == nil && !isRebaseInProgress(root) {
				return resolvedAny, nil
			}
		}
	}
	return resolvedAny, errors.New("exceeded max rebase conflict resolution steps")
}
func isSensitiveGitPath(rel string) bool {
	p := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "./")
	if p == "" {
		return false
	}
	lower := strings.ToLower(p)
	if lower == "config/bots.json" {
		return true
	}
	parts := strings.Split(lower, "/")
	for _, seg := range parts {
		if seg == ".pebble" || seg == ".git" || seg == ".env" || strings.HasPrefix(seg, ".env.") || seg == ".venv" || seg == "venv" || seg == "__pycache__" || seg == ".mypy_cache" || seg == ".pytest_cache" {
			return true
		}
	}
	if base := parts[len(parts)-1]; base == "opencode.json" || strings.HasSuffix(base, ".pyc") || strings.HasSuffix(base, ".pyo") {
		return true
	}
	return zzPick(lower == ".agents/mcp_config.json" || strings.HasSuffix(lower, "/.agents/mcp_config.json") || strings.Contains(lower, "/.agents/mcp_config.json/") || lower == ".pi/mcp.json" || strings.HasSuffix(lower, "/.pi/mcp.json") || strings.Contains(lower, "/.pi/mcp.json/"), true, false)
}
func unstageSensitiveCheckpointPaths(ctx context.Context, root string) error {
	out, err := runGitBytes(ctx, root, "diff", "--cached", "--name-only", "-z")
	if err != nil || len(out) == 0 {
		return nil
	}
	var blocked []string
	for _, raw := range bytes.Split(out, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		rel := string(raw)
		zzIf(isSensitiveGitPath(rel) || project.IsExcludedBuildArtifactPath(rel), func() { blocked = append(blocked, rel) })
	}
	if len(blocked) == 0 {
		return nil
	}
	args := append([]string{"rm", "--cached", "--quiet", "--ignore-unmatch", "--"}, blocked...)
	_, err = runGit(ctx, root, args...)
	return err
}
func safeJoinAllowConfig(root, rel string) (string, error) {
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rel)), "/")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("path escapes root: %q", rel)
	}
	return rejectSymlinkComponents(root, clean)
}
func validateCheckpointGitDir(dir string) (string, error) {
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
func runGitBytes(ctx context.Context, dir string, args ...string) ([]byte, error) {
	validDir, err := validateCheckpointGitDir(dir)
	if err != nil {
		return nil, err
	}
	fullArgs := append([]string{"-C", validDir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	validDir, err := validateCheckpointGitDir(dir)
	if err != nil {
		return "", err
	}
	fullArgs := append([]string{"-C", validDir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		zzIf(msg == "", func() { msg = err.Error() })
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}
