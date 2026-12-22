package archcheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsExecUsesProcutilHideWindow(t *testing.T) {
	root := repoRoot(t)
	files := []string{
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
	for _, rel := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		file, err := parser.ParseFile(fset, full, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		usesProcutil := false
		for _, imp := range file.Imports {
			if strings.Trim(imp.Path.Value, `"`) == "github.com/jarvisluk/pebble-kit/procutil" {
				usesProcutil = true
				break
			}
		}
		if !usesProcutil {
			t.Errorf("%s must import github.com/jarvisluk/pebble-kit/procutil to prevent Windows CMD flashes", rel)
			continue
		}
		hasCall := false
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "procutil" && (sel.Sel.Name == "HideWindow" || sel.Sel.Name == "HideWindowNoConsole") {
				hasCall = true
				return false
			}
			return true
		})
		if !hasCall {
			t.Errorf("%s imports procutil but does not call HideWindow or HideWindowNoConsole", rel)
		}
	}
}
