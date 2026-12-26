package archcheck

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	reForbiddenMediaEngineAPIs = regexp.MustCompile(`\b(SCStream|VTCompressionSession|AVSampleBufferDisplayLayer)\b`)

	// Existing approved low-level media engine wrapper files; all new media/capture
	// implementations must reuse pebble-kit or these wrappers rather than duplicating APIs.
	allowedMediaEngineWrapperPaths = map[string]bool{
		"apps/apple/Pebble/H264StreamView.swift":       true,
		"apps/apple/Pebble/DesktopStreamPrewarm.swift": true,
	}
)

func checkNoUnapprovedMediaEngineDuplication(rel, src string) []string {
	rel = filepath.ToSlash(rel)
	if allowedMediaEngineWrapperPaths[rel] {
		return nil
	}
	if !strings.Contains(src, "SCStream") &&
		!strings.Contains(src, "VTCompressionSession") &&
		!strings.Contains(src, "AVSampleBufferDisplayLayer") {
		return nil
	}
	var violations []string
	lines := strings.Split(src, "\n")
	inBlockComment := false
	for idx, rawLine := range lines {
		line := rawLine
		if strings.Contains(line, "archcheck:allow") {
			continue
		}
		if inBlockComment {
			if end := strings.Index(line, "*/"); end >= 0 {
				inBlockComment = false
				line = line[end+2:]
			} else {
				continue
			}
		}
		for {
			start := strings.Index(line, "/*")
			if start < 0 {
				break
			}
			end := strings.Index(line[start+2:], "*/")
			if end < 0 {
				line = line[:start]
				inBlockComment = true
				break
			}
			line = line[:start] + line[start+2+end+2:]
		}
		if slash := strings.Index(line, "//"); slash >= 0 {
			line = line[:slash]
		}
		if m := reForbiddenMediaEngineAPIs.FindString(line); m != "" {
			violations = append(violations, fmt.Sprintf(
				"%s:%d: unapproved direct use of %s outside allowed media wrappers (reuse pebble-kit or approved wrappers, or annotate with archcheck:allow): %s",
				rel, idx+1, m, strings.TrimSpace(rawLine),
			))
		}
	}
	return violations
}

func TestNoUnapprovedMediaEngineDuplication(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	scanDirs := []string{"apps", "internal"}
	exts := map[string]bool{".go": true, ".m": true, ".mm": true, ".swift": true, ".kt": true}

	var violations []string
	for _, relDir := range scanDirs {
		absDir := filepath.Join(root, relDir)
		if _, err := os.Stat(absDir); os.IsNotExist(err) {
			continue
		}
		if err := filepath.WalkDir(absDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				base := d.Name()
				if base == ".git" || base == "vendor" || base == "build" || base == ".build" || base == "DerivedData" || base == ".gradle" || base == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !exts[filepath.Ext(path)] {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, "internal/archcheck/") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Contains(raw, []byte("SCStream")) &&
				!bytes.Contains(raw, []byte("VTCompressionSession")) &&
				!bytes.Contains(raw, []byte("AVSampleBufferDisplayLayer")) {
				return nil
			}
			violations = append(violations, checkNoUnapprovedMediaEngineDuplication(rel, string(raw))...)
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", relDir, err)
		}
	}
	if len(violations) > 0 {
		t.Fatalf("found unapproved media engine API duplication (pebble-kit deduplication guard):\n%s", strings.Join(violations, "\n"))
	}
}

// Explicit per-file baseline of pre-existing time.Sleep calls in Go tests.
// New test files or additional time.Sleep calls above these counts must use channel
// synchronization or bounded condition polling (or annotate intentional timing tests with archcheck:allow).
var preexistingTestSleepAllowlist = map[string]int{
	"internal/browser/session_lifecycle_test.go":      1,
	"internal/channel/audit_r3_regression_test.go":    3,
	"internal/channel/debug_logs_test.go":             2,
	"internal/channel/desktop_mesh_fec_qos_test.go":   1,
	"internal/channel/desktop_mesh_test.go":           8,
	"internal/channel/desktop_node_video_test.go":     3,
	"internal/channel/desktop_peer_mesh_e2e_test.go":  5,
	"internal/channel/desktop_peer_mesh_perf_test.go": 1,
	"internal/channel/desktop_peer_test.go":           3,
	"internal/channel/desktop_remote_fallback_test.go": 3,
	"internal/channel/desktop_target_test.go":         2,
	"internal/channel/desktop_v2_advanced_test.go":    3,
	"internal/channel/desktop_v2_test.go":             10,
	"internal/channel/http_approvals_test.go":         2,
	"internal/channel/http_bootstrap_test.go":         2,
	"internal/channel/http_cross_bot_approval_test.go": 1,
	"internal/channel/http_desktop_test.go":           3,
	"internal/channel/http_health_test.go":            2,
	"internal/channel/http_primary_trash_test.go":     1,
	"internal/channel/http_projects_test.go":          4,
	"internal/channel/http_ripples_test.go":           1,
	"internal/channel/http_routines_test.go":          1,
	"internal/channel/http_secrets_test.go":           1,
	"internal/channel/http_tasks_events_test.go":      2,
	"internal/channel/http_tasks_test.go":             3,
	"internal/channel/http_terminal_test.go":          1,
	"internal/channel/http_test.go":                   1,
	"internal/channel/http_vault_test.go":             1,
	"internal/channel/http_worktrees_test.go":         1,
	"internal/channel/mesh_api_test.go":               3,
	"internal/channel/mesh_leave_test.go":             1,
	"internal/channel/mesh_peers_test.go":             1,
	"internal/channel/mesh_reconnect_test.go":         3,
	"internal/channel/nodes_ws_test.go":               1,
	"internal/channel/peer_update_test.go":            1,
	"internal/channel/perf_opt_test.go":               1,
	"internal/channel/protocol_compat_test.go":        1,
	"internal/channel/security_lifecycle_test.go":     4,
	"internal/channel/settings_sync_bench_test.go":    7,
	"internal/channel/stage_nav_perf_test.go":         1,
	"internal/channel/sync_live_test.go":              2,
	"internal/channel/sync_p1_test.go":                3,
	"internal/channel/tailcat_test.go":                1,
	"internal/cli/cmd_health_test.go":                 1,
	"internal/cli/serve_drain_test.go":                3,
	"internal/desktophost/host_test.go":               2,
	"internal/harness/claude_test.go":                 1,
	"internal/harness/codex_test.go":                  3,
	"internal/harness/detect_test.go":                 4,
	"internal/harness/dsh_test.go":                    3,
	"internal/harness/opencode_test.go":               8,
	"internal/harness/pausable_timeout_test.go":       7,
	"internal/harness/pi_test.go":                     4,
	"internal/harness/proc_group_test.go":             5,
	"internal/harness/proc_test.go":                   4,
	"internal/harness/setup_test.go":                  2,
	"internal/harness/timing_observability_test.go":   9,
	"internal/channel/desktop_telemetry_test.go":      2,
	"internal/hub/approvals_test.go":                  11,
	"internal/hub/audit_r3_regression_test.go":        3,
	"internal/hub/auto_compact_test.go":               4,
	"internal/hub/cache_window_test.go":               2,
	"internal/hub/cards_test.go":                      2,
	"internal/hub/deliveries_test.go":                 3,
	"internal/hub/desktop_target_test.go":             5,
	"internal/hub/desktop_test.go":                    5,
	"internal/hub/drain_test.go":                      2,
	"internal/hub/execplane_wiring_test.go":           2,
	"internal/hub/harness_handoff_test.go":            2,
	"internal/hub/hub_state_cold_fixes_test.go":       2,
	"internal/hub/hub_test.go":                        3,
	"internal/hub/live_turn_test.go":                  2,
	"internal/hub/memory_wiring_test.go":              4,
	"internal/hub/mesh_embed_test.go":                 4,
	"internal/hub/mesh_exec_e2e_test.go":              1,
	"internal/hub/mesh_schedule_leader_test.go":       1,
	"internal/hub/next_steps_test.go":                 1,
	"internal/hub/orchestration_hardening_test.go":    1,
	"internal/hub/peer_mesh_e2e_test.go":              1,
	"internal/hub/project_context_test.go":            1,
	"internal/hub/queue_steer_test.go":                2,
	"internal/hub/recovery_test.go":                   7,
	"internal/hub/ripples_test.go":                    6,
	"internal/hub/secrets_test.go":                    9,
	"internal/hub/security_lifecycle_test.go":         4,
	"internal/hub/takeover_async_test.go":             5,
	"internal/hub/tasks_fencing_test.go":              2,
	"internal/hub/tasks_remote_worktree_test.go":      3,
	"internal/hub/tasks_test.go":                      6,
	"internal/memory/local_llama_test.go":             5,
	"internal/memory/r3_regression_test.go":           1,
	"internal/node/execplane_adapter_test.go":         3,
	"internal/node/node_test.go":                      4,
	"internal/node/project_sync_test.go":              2,
	"internal/node/ws_r3_regression_test.go":          4,
	"internal/pebbleapi/client_retry_test.go":         1,
	"internal/project/git_fast_test.go":               2,
	"internal/runnerd/runnerd_test.go":                3,
	"internal/scheduler/failover_test.go":             1,
	"internal/scheduler/reliability_test.go":          6,
	"internal/stress/helpers_test.go":                 3,
	"internal/stress/http_sse_stress_test.go":         4,
	"internal/stress/hub_chaos_stress_test.go":        6,
	"internal/stress/node_ws_stress_test.go":          4,
	"internal/tunnel/adaptive_transport_test.go":      1,
	"internal/tunnel/tailscale_test.go":               1,
	"internal/update/manager_test.go":                 1,
	"internal/update/perf_fastpath_test.go":           1,
}

func countUnapprovedTimeSleeps(rel, src string) ([]int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	rawLines := strings.Split(src, "\n")
	var lines []int
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Sleep" {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != "time" {
			return true
		}
		startLine := fset.Position(call.Pos()).Line
		endLine := fset.Position(call.End()).Line
		if hasArchCheckAllow(rawLines, startLine, endLine) {
			return true
		}
		lines = append(lines, startLine)
		return true
	})
	return lines, nil
}

func TestAsyncTestSleepDiscipline(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var violations []string
	for _, relDir := range []string{"internal", "cmd"} {
		absDir := filepath.Join(root, relDir)
		if _, err := os.Stat(absDir); os.IsNotExist(err) {
			continue
		}
		if err := filepath.WalkDir(absDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				base := d.Name()
				if base == ".git" || base == "vendor" || base == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, "internal/archcheck/") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Contains(raw, []byte("Sleep")) {
				return nil
			}
			sleepLines, err := countUnapprovedTimeSleeps(rel, string(raw))
			if err != nil {
				return err
			}
			allowed := preexistingTestSleepAllowlist[rel]
			if len(sleepLines) > allowed {
				violations = append(violations, fmt.Sprintf(
					"%s: found %d unapproved time.Sleep calls (baseline=%d, lines=%v); use channel sync or bounded polling, or annotate intentional timing tests with archcheck:allow",
					rel, len(sleepLines), allowed, sleepLines,
				))
			}
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", relDir, err)
		}
	}
	sort.Strings(violations)
	if len(violations) > 0 {
		t.Fatalf("async test time.Sleep discipline guard failed:\n%s", strings.Join(violations, "\n"))
	}
}

func TestCIAuditGuardMatchersCatchRegressions(t *testing.T) {
	t.Parallel()
	// 1. pebble-kit media engine deduplication guard.
	badSwift := `import ScreenCaptureKit
class CustomCapture {
	var stream: SCStream?
	var layer: AVSampleBufferDisplayLayer?
}
`
	if got := checkNoUnapprovedMediaEngineDuplication("apps/apple/Pebble/CustomCapture.swift", badSwift); len(got) != 2 {
		t.Fatalf("expected 2 media engine duplication violations, got %v", got)
	}
	goodSwiftAllow := `import ScreenCaptureKit
// SCStream mention in comment is ignored
class CustomCapture {
	var stream: SCStream? // archcheck:allow
}
`
	if got := checkNoUnapprovedMediaEngineDuplication("apps/apple/Pebble/CustomCapture.swift", goodSwiftAllow); len(got) != 0 {
		t.Fatalf("expected 0 violations with comment and archcheck:allow, got %v", got)
	}
	if got := checkNoUnapprovedMediaEngineDuplication("apps/apple/Pebble/H264StreamView.swift", badSwift); len(got) != 0 {
		t.Fatalf("expected 0 violations for approved wrapper H264StreamView.swift, got %v", got)
	}

	// 2. Async test time.Sleep discipline guard.
	sampleTest := `package foo
import (
	"testing"
	"time"
)
func TestFlaky(t *testing.T) {
	// time.Sleep(time.Second)
	time.Sleep(10 * time.Millisecond)
	time.Sleep(20 * time.Millisecond) // archcheck:allow
}
`
	gotLines, err := countUnapprovedTimeSleeps("internal/foo/flaky_test.go", sampleTest)
	if err != nil {
		t.Fatalf("countUnapprovedTimeSleeps: %v", err)
	}
	if len(gotLines) != 1 {
		t.Fatalf("expected 1 unapproved time.Sleep call, got %v", gotLines)
	}
}

func TestPebbleKitDesktopSyncHeaders(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	desktopDir := filepath.Join(root, "internal", "desktop")
	aliasPath := filepath.Join(desktopDir, "kit_alias.go")

	raw, err := os.ReadFile(aliasPath)
	if err != nil {
		t.Fatalf("internal/desktop/kit_alias.go read error: %v", err)
	}
	if !strings.Contains(string(raw), `"github.com/jarvisluk/pebble-kit/desktop"`) {
		t.Fatalf("internal/desktop/kit_alias.go must import \"github.com/jarvisluk/pebble-kit/desktop\"")
	}

	entries, err := os.ReadDir(desktopDir)
	if err != nil {
		t.Fatalf("read internal/desktop dir: %v", err)
	}
	var legacy []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "kit_alias.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		ext := filepath.Ext(name)
		if ext == ".go" || ext == ".h" || ext == ".m" {
			legacy = append(legacy, filepath.ToSlash(filepath.Join("internal/desktop", name)))
		}
	}
	if len(legacy) > 0 {
		sort.Strings(legacy)
		t.Fatalf("legacy copied mirrors remain in internal/desktop (must reuse github.com/jarvisluk/pebble-kit/desktop via kit_alias.go):\n%s", strings.Join(legacy, "\n"))
	}
}

func TestPebbleKitVaultSyncHeaders(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	vaultDir := filepath.Join(root, "internal", "vault")
	aliasPath := filepath.Join(vaultDir, "kit_alias.go")

	raw, err := os.ReadFile(aliasPath)
	if err != nil {
		t.Fatalf("internal/vault/kit_alias.go read error: %v", err)
	}
	if !strings.Contains(string(raw), `"github.com/jarvisluk/pebble-kit/vault"`) {
		t.Fatalf("internal/vault/kit_alias.go must import \"github.com/jarvisluk/pebble-kit/vault\"")
	}

	entries, err := os.ReadDir(vaultDir)
	if err != nil {
		t.Fatalf("read internal/vault dir: %v", err)
	}
	var legacy []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "kit_alias.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if filepath.Ext(name) == ".go" {
			legacy = append(legacy, filepath.ToSlash(filepath.Join("internal/vault", name)))
		}
	}
	if len(legacy) > 0 {
		sort.Strings(legacy)
		t.Fatalf("legacy copied mirrors remain in internal/vault (must reuse github.com/jarvisluk/pebble-kit/vault via kit_alias.go):\n%s", strings.Join(legacy, "\n"))
	}
}
