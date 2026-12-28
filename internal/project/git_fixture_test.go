package project

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

var (
	projGitFixtureMu        sync.Mutex
	projGitFixtureBaseDir   string
	projGitEmptyTemplateDir string
	projGitBareTemplateDir  string
	projGitEmptyInitOnce    sync.Once
	projGitBareInitOnce     sync.Once
)

func initProjectGitFixtureEnv() {
	base, err := os.MkdirTemp("", "pebble-proj-git-fixture-*")
	if err != nil {
		return
	}
	emptyTpl := filepath.Join(base, "empty-tpl")
	if err := os.MkdirAll(emptyTpl, 0o755); err != nil {
		_ = os.RemoveAll(base)
		return
	}
	projGitFixtureMu.Lock()
	projGitFixtureBaseDir = base
	projGitFixtureMu.Unlock()

	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	_ = os.Setenv("GIT_TERMINAL_PROMPT", "0")
	_ = os.Setenv("GIT_TEMPLATE_DIR", emptyTpl)
}

func cleanupProjectGitFixtures() {
	projGitFixtureMu.Lock()
	base := projGitFixtureBaseDir
	projGitFixtureBaseDir = ""
	projGitEmptyTemplateDir = ""
	projGitBareTemplateDir = ""
	projGitFixtureMu.Unlock()
	if base != "" {
		_ = os.RemoveAll(base)
	}
}

func copyProjectDirRecursive(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			return os.MkdirAll(target, info.Mode().Perm())
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			_ = in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		_ = in.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

func runProjectFixtureGit(dir string, args ...string) ([]byte, error) {
	full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", dir}, args...)
	cmd := exec.Command("git", full...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
	return cmd.CombinedOutput()
}

func cloneProjectEmptyGitTemplate(tb testing.TB, dstDir string) bool {
	tb.Helper()
	projGitEmptyInitOnce.Do(func() {
		projGitFixtureMu.Lock()
		base := projGitFixtureBaseDir
		projGitFixtureMu.Unlock()
		if base == "" {
			return
		}
		dir := filepath.Join(base, "repo-empty")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return
		}
		if _, err := runProjectFixtureGit(dir, "init", "-b", "main"); err != nil {
			return
		}
		projGitEmptyTemplateDir = dir
	})
	if projGitEmptyTemplateDir == "" {
		return false
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		tb.Fatalf("mkdir %s: %v", dstDir, err)
	}
	if err := copyProjectDirRecursive(projGitEmptyTemplateDir, dstDir); err != nil {
		tb.Fatalf("copy project empty git template to %s: %v", dstDir, err)
	}
	return true
}

func cloneProjectBareGitTemplate(tb testing.TB, dstDir string) bool {
	tb.Helper()
	projGitBareInitOnce.Do(func() {
		projGitFixtureMu.Lock()
		base := projGitFixtureBaseDir
		projGitFixtureMu.Unlock()
		if base == "" {
			return
		}
		dir := filepath.Join(base, "repo-bare.git")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return
		}
		if _, err := runProjectFixtureGit(dir, "init", "--bare", "-b", "main"); err != nil {
			return
		}
		projGitBareTemplateDir = dir
	})
	if projGitBareTemplateDir == "" {
		return false
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		tb.Fatalf("mkdir %s: %v", dstDir, err)
	}
	if err := copyProjectDirRecursive(projGitBareTemplateDir, dstDir); err != nil {
		tb.Fatalf("copy project bare git template to %s: %v", dstDir, err)
	}
	return true
}
