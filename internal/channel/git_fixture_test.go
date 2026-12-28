package channel

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

var (
	gitFixtureMu          sync.Mutex
	gitFixtureBaseDir     string
	gitEmptyTemplateDir   string
	gitBareTemplateDir    string
	gitEmptyGitDirErr     error
	gitBareGitDirErr      error
	gitFileTemplates      = map[string]string{}
	gitFileTemplateSHAs   = map[string]string{}
	gitTemplateInitOnce   sync.Once
	gitBareInitOnce       sync.Once
	gitEmptyTemplateReady string
)

func initGitFixtureEnv() {
	base, err := os.MkdirTemp("", "pebble-chan-git-fixture-*")
	if err != nil {
		return
	}
	emptyTpl := filepath.Join(base, "empty-tpl")
	if err := os.MkdirAll(emptyTpl, 0o755); err != nil {
		_ = os.RemoveAll(base)
		return
	}
	gitFixtureMu.Lock()
	gitFixtureBaseDir = base
	gitEmptyTemplateReady = emptyTpl
	gitFixtureMu.Unlock()

	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	_ = os.Setenv("GIT_TERMINAL_PROMPT", "0")
	_ = os.Setenv("GIT_TEMPLATE_DIR", emptyTpl)
}

func cleanupGitFixtures() {
	gitFixtureMu.Lock()
	base := gitFixtureBaseDir
	gitFixtureBaseDir = ""
	gitEmptyTemplateDir = ""
	gitBareTemplateDir = ""
	gitFileTemplates = map[string]string{}
	gitFileTemplateSHAs = map[string]string{}
	gitFixtureMu.Unlock()
	if base != "" {
		_ = os.RemoveAll(base)
	}
}

func runFixtureGit(dir string, args ...string) ([]byte, error) {
	full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", dir}, args...)
	cmd := exec.Command("git", full...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=ChanTest",
		"GIT_AUTHOR_EMAIL=chan@example.com",
		"GIT_COMMITTER_NAME=ChanTest",
		"GIT_COMMITTER_EMAIL=chan@example.com",
	)
	return cmd.CombinedOutput()
}

func copyDirRecursive(src, dst string) error {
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

func ensureEmptyGitTemplate(tb testing.TB) string {
	tb.Helper()
	gitTemplateInitOnce.Do(func() {
		gitFixtureMu.Lock()
		base := gitFixtureBaseDir
		gitFixtureMu.Unlock()
		if base == "" {
			var err error
			base, err = os.MkdirTemp("", "pebble-chan-git-fixture-*")
			if err != nil {
				gitEmptyGitDirErr = err
				return
			}
			gitFixtureMu.Lock()
			gitFixtureBaseDir = base
			gitFixtureMu.Unlock()
		}
		dir := filepath.Join(base, "repo-empty")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			gitEmptyGitDirErr = err
			return
		}
		if out, err := runFixtureGit(dir, "init", "-b", "main"); err != nil {
			gitEmptyGitDirErr = os.ErrInvalid
			tb.Logf("empty git template init failed: %v\n%s", err, string(out))
			return
		}
		gitEmptyTemplateDir = dir
	})
	if gitEmptyGitDirErr != nil || gitEmptyTemplateDir == "" {
		return ""
	}
	return gitEmptyTemplateDir
}

func ensureBareGitTemplate(tb testing.TB) string {
	tb.Helper()
	gitBareInitOnce.Do(func() {
		gitFixtureMu.Lock()
		base := gitFixtureBaseDir
		gitFixtureMu.Unlock()
		if base == "" {
			var err error
			base, err = os.MkdirTemp("", "pebble-chan-git-fixture-*")
			if err != nil {
				gitBareGitDirErr = err
				return
			}
			gitFixtureMu.Lock()
			gitFixtureBaseDir = base
			gitFixtureMu.Unlock()
		}
		dir := filepath.Join(base, "repo-bare.git")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			gitBareGitDirErr = err
			return
		}
		if out, err := runFixtureGit(dir, "init", "--bare", "-b", "main"); err != nil {
			gitBareGitDirErr = os.ErrInvalid
			tb.Logf("bare git template init failed: %v\n%s", err, string(out))
			return
		}
		gitBareTemplateDir = dir
	})
	if gitBareGitDirErr != nil || gitBareTemplateDir == "" {
		return ""
	}
	return gitBareTemplateDir
}

func cloneEmptyGitTemplate(tb testing.TB, dstDir string) bool {
	tb.Helper()
	tpl := ensureEmptyGitTemplate(tb)
	if tpl == "" {
		return false
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		tb.Fatalf("mkdir %s: %v", dstDir, err)
	}
	if err := copyDirRecursive(tpl, dstDir); err != nil {
		tb.Fatalf("copy empty git template to %s: %v", dstDir, err)
	}
	return true
}

func cloneBareGitTemplate(tb testing.TB, dstDir string) bool {
	tb.Helper()
	tpl := ensureBareGitTemplate(tb)
	if tpl == "" {
		return false
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		tb.Fatalf("mkdir %s: %v", dstDir, err)
	}
	if err := copyDirRecursive(tpl, dstDir); err != nil {
		tb.Fatalf("copy bare git template to %s: %v", dstDir, err)
	}
	return true
}

func cloneCommittedSingleFileTemplate(tb testing.TB, dstDir, file, content string) (string, bool) {
	tb.Helper()
	key := file + "\x00" + content
	gitFixtureMu.Lock()
	tpl, ok := gitFileTemplates[key]
	cachedSHA := gitFileTemplateSHAs[key]
	base := gitFixtureBaseDir
	gitFixtureMu.Unlock()

	if !ok {
		if !cloneEmptyGitTemplate(tb, dstDir) {
			return "", false
		}
		full := filepath.Join(dstDir, file)
		tbMust(tb, os.MkdirAll(filepath.Dir(full), 0o755))
		tbMust(tb, os.WriteFile(full, []byte(content), 0o644))
		if out, err := runFixtureGit(dstDir, "add", file); err != nil {
			tb.Fatalf("git add %s: %v\n%s", file, err, string(out))
		}
		if out, err := runFixtureGit(dstDir, "commit", "--no-verify", "-m", "init"); err != nil {
			tb.Fatalf("git commit: %v\n%s", err, string(out))
		}
		out, err := runFixtureGit(dstDir, "rev-parse", "HEAD")
		if err != nil {
			tb.Fatalf("git rev-parse HEAD: %v\n%s", err, string(out))
		}
		sha := string(trimBytes(out))
		if base != "" {
			tplDir := filepath.Join(base, "file-tpl-"+sha)
			gitFixtureMu.Lock()
			if existing, exists := gitFileTemplates[key]; exists {
				existingSHA := gitFileTemplateSHAs[key]
				gitFixtureMu.Unlock()
				_ = existing
				if existingSHA != "" {
					return existingSHA, true
				}
				return sha, true
			}
			if err := os.MkdirAll(tplDir, 0o755); err == nil {
				if err := copyDirRecursive(dstDir, tplDir); err == nil {
					gitFileTemplates[key] = tplDir
					gitFileTemplateSHAs[key] = sha
				}
			}
			gitFixtureMu.Unlock()
		}
		return sha, true
	}

	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		tb.Fatalf("mkdir %s: %v", dstDir, err)
	}
	if err := copyDirRecursive(tpl, dstDir); err != nil {
		tb.Fatalf("copy committed git template to %s: %v", dstDir, err)
	}
	if cachedSHA != "" {
		return cachedSHA, true
	}
	out, err := runFixtureGit(dstDir, "rev-parse", "HEAD")
	if err != nil {
		tb.Fatalf("git rev-parse HEAD: %v\n%s", err, string(out))
	}
	sha := string(trimBytes(out))
	gitFixtureMu.Lock()
	gitFileTemplateSHAs[key] = sha
	gitFixtureMu.Unlock()
	return sha, true
}

func trimBytes(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	return b
}
