package archcheck

import (
	"bytes"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// windowsExecAllowlist documents existing Windows-reachable files that call
// exec.Command/exec.CommandContext without calling procutil.HideWindow directly.
// Any NEW Windows-reachable file calling exec.Command* will fail this guard
// unless it calls procutil.HideWindow or procutil.HideWindowNoConsole.
var windowsExecAllowlist = map[string]string{
	// Package-local Windows helpers that configure SysProcAttr / HideWindow.
	"internal/browser/app_window.go":   "delegates to setDetachedProcAttr",
	"internal/browser/launch.go":       "delegates to setDetachedProcAttr",
	"internal/harness/codex_turn.go":   "delegates to harness proc helper",
	"internal/harness/opencode.go":     "delegates to harness proc helper",
	"internal/harness/proc.go":         "delegates to harness proc helper",
	"internal/update/swap.go":          "delegates to configureDetachedProcess",

	// Interactive CLI commands that intentionally inherit user console stdio.
	"internal/cli/cmd_secret.go":        "interactive CLI command forwarding stdio",
	"internal/cli/cmd_vault.go":         "interactive CLI command forwarding stdio",
	"internal/cli/cmd_vault_ssh_env.go": "interactive CLI command forwarding stdio",

	// Non-Windows runtime branches guarded at call sites.
	"internal/desktophost/env.go":      "login-shell / plutil branch only runs on unix/darwin",
	"internal/memory/local_llama.go":   "xattr quarantine removal is darwin-only; llama spawn pending migration",
	"internal/node/battery.go":         "pmset battery probe is darwin-only",
	"internal/update/stage.go":         "ditto / codesign branches are darwin-only; version probe tracked",

	// Legacy background git / harness / mcp call sites pending gradual migration.
	"internal/eventlog/git_snapshot.go":  "legacy git helper; migrate to procutil.HideWindow",
	"internal/harness/acp.go":            "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/agy.go":            "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/agy_acp.go":        "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/agy_stream.go":     "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/codex.go":          "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/codex_appserver.go": "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/detect.go":         "legacy harness probe; migrate to procutil.HideWindow",
	"internal/harness/dsh.go":            "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/opencode_api.go":   "legacy harness probe; migrate to procutil.HideWindow",
	"internal/harness/pi.go":             "legacy harness spawn; migrate to procutil.HideWindow",
	"internal/harness/quota.go":          "legacy harness probe; migrate to procutil.HideWindow",
	"internal/mcp/aggregator.go":         "legacy mcp spawn; migrate to procutil.HideWindow",
	"internal/node/project_sync.go":      "legacy git helper; migrate to procutil.HideWindow",
	"internal/project/context.go":        "legacy git helper; migrate to procutil.HideWindow",
	"internal/project/smart_http.go":     "legacy git helper; migrate to procutil.HideWindow",
	"internal/syncer/git_checkpoint.go":  "legacy git helper; migrate to procutil.HideWindow",
	"internal/update/sources.go":         "legacy gh token probe; migrate to procutil.HideWindow",
}

func isNonWindowsFilename(name string) bool {
	for _, suf := range []string{
		"_darwin.go",
		"_linux.go",
		"_unix.go",
		"_freebsd.go",
		"_openbsd.go",
		"_netbsd.go",
		"_dragonfly.go",
		"_solaris.go",
		"_plan9.go",
	} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return false
}

func buildTagAllowsWindows(src []byte) bool {
	for _, line := range strings.Split(string(src), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "package ") {
			break
		}
		if strings.HasPrefix(trim, "//go:build ") {
			expr, err := constraint.Parse(trim)
			if err != nil {
				return true
			}
			return expr.Eval(func(tag string) bool {
				return tag == "windows"
			})
		}
	}
	return true
}

func fileCallsExecCommand(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "exec" && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
			found = true
			return false
		}
		return true
	})
	return found
}

func fileCallsProcutilHideWindow(file *ast.File) (bool, bool) {
	importsProcutil := false
	for _, imp := range file.Imports {
		if strings.Trim(imp.Path.Value, `"`) == "github.com/jarvisluk/pebble-kit/procutil" {
			importsProcutil = true
			break
		}
	}
	callsHide := false
	ast.Inspect(file, func(n ast.Node) bool {
		if callsHide {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "procutil" && (sel.Sel.Name == "HideWindow" || sel.Sel.Name == "HideWindowNoConsole") {
			callsHide = true
			return false
		}
		return true
	})
	return importsProcutil, callsHide
}

func TestWindowsExecUsesProcutilHideWindow(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	required := []string{
		"internal/intranet/discover_windows.go",
		"internal/scheduler/watch_windows.go",
		"internal/browser/proc_windows.go",
		"internal/runnerd/spawn_windows.go",
		"internal/execplane/executor.go",
		"internal/node/exec_desktop.go",
		"internal/node/exec_shell.go",
		"internal/hub/tasks_worktree.go",
		"internal/runtimeenv/runtimeenv.go",
		"internal/worktree/git.go",
		"internal/project/git.go",
		"internal/hub/turn.go",
		"internal/harness/proc_windows.go",
		"internal/harness/setup.go",
		"internal/harness/claude.go",
		"internal/mcp/proc_other.go",
	}

	fset := token.NewFileSet()
	for _, rel := range required {
		full := filepath.Join(root, filepath.FromSlash(rel))
		file, err := parser.ParseFile(fset, full, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		usesProcutil, hasCall := fileCallsProcutilHideWindow(file)
		if !usesProcutil {
			t.Errorf("%s must import github.com/jarvisluk/pebble-kit/procutil to prevent Windows CMD flashes", rel)
			continue
		}
		if !hasCall {
			t.Errorf("%s imports procutil but does not call HideWindow or HideWindowNoConsole", rel)
		}
	}

	seenAllowlisted := make(map[string]bool, len(windowsExecAllowlist))
	for _, dir := range []string{"cmd", "internal"} {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if base := d.Name(); base == ".git" || base == "vendor" || base == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || isNonWindowsFilename(name) {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Contains(src, []byte("Command")) || !bytes.Contains(src, []byte("exec")) {
				return nil
			}
			if !buildTagAllowsWindows(src) {
				return nil
			}
			file, err := parser.ParseFile(fset, path, src, 0)
			if err != nil {
				return err
			}
			if !fileCallsExecCommand(file) {
				return nil
			}
			relPath, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(relPath)
			usesProcutil, hasCall := fileCallsProcutilHideWindow(file)
			if usesProcutil && hasCall {
				if _, ok := windowsExecAllowlist[rel]; ok {
					t.Errorf("%s now calls procutil.HideWindow; remove it from windowsExecAllowlist", rel)
				}
				return nil
			}
			if _, ok := windowsExecAllowlist[rel]; ok {
				seenAllowlisted[rel] = true
				return nil
			}
			t.Errorf("%s calls exec.Command* on Windows without procutil.HideWindow or procutil.HideWindowNoConsole", rel)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	for rel := range windowsExecAllowlist {
		if !seenAllowlisted[rel] {
			t.Errorf("stale windowsExecAllowlist entry %s: file no longer calls exec.Command* on Windows", rel)
		}
	}
}
