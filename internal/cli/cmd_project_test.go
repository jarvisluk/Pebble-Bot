package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCLIProjectCommandsAndTaskRippleProjectFlags(t *testing.T) {
	var (
		addPayloads    []map[string]any
		gotPatch       map[string]any
		deleteQueries  []string
		attachPayloads []map[string]any
		checkoutBodies []map[string]any
		syncBodies     []map[string]any
		gotLogQuery    string
		gotDiffQuery   string
		gotTaskSpawn   map[string]any
		gotRippleAdd   map[string]any
	)

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-proj" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects":
			_, _ = w.Write([]byte(`{"projects":[{"config":{"id":"pebble-app","name":"Pebble App"}}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app":
			_, _ = w.Write([]byte(`{"config":{"id":"pebble-app","name":"Pebble App"},"mounts":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			addPayloads = append(addPayloads, body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"config":{"id":"pebble-app"},"mounts":[]}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/projects/pebble-app":
			_ = json.NewDecoder(r.Body).Decode(&gotPatch)
			_, _ = w.Write([]byte(`{"config":{"id":"pebble-app","name":"Updated"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/projects/pebble-app":
			deleteQueries = append(deleteQueries, r.URL.RawQuery)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/pebble-app/attach":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			attachPayloads = append(attachPayloads, body)
			_, _ = w.Write([]byte(`{"attached":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/pebble-app/checkout":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			checkoutBodies = append(checkoutBodies, body)
			_, _ = w.Write([]byte(`{"targetDir":"/srv/pebble-app","workspaceId":"ws-linux"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/pebble-app/sync":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			syncBodies = append(syncBodies, body)
			_, _ = w.Write([]byte(`{"projectId":"pebble-app","nodes":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app/status":
			_, _ = w.Write([]byte(`{"projectId":"pebble-app","exists":true,"nodes":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app/log":
			gotLogQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"projectId":"pebble-app","ref":"refs/nodes/macbook/heads/main","commits":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app/diff":
			gotDiffQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"from":"refs/upstream/heads/main","to":"refs/nodes/macbook/heads/main","files":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/coder/tasks":
			_ = json.NewDecoder(r.Body).Decode(&gotTaskSpawn)
			_, _ = w.Write([]byte(`{"id":"tsk_sync_1"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/ripples/rpl_sync/members":
			_ = json.NewDecoder(r.Body).Decode(&gotRippleAdd)
			_, _ = w.Write([]byte(`{"members":[{"alias":"worker"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	t.Setenv("PEBBLE_URL", api.URL)
	t.Setenv("PEBBLE_API_TOKEN", "tok-proj")
	t.Setenv("PEBBLE_BOT_ID", "coder")
	t.Setenv("PEBBLE_MCP_ROLE", "")

	cwd := t.TempDir()
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runMain(args, cwd, strings.NewReader(""), &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	if out, errOut, code := run("project", "list"); code != 0 || !strings.Contains(out, `"pebble-app"`) {
		t.Fatalf("project list failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("project", "get", "--id", "pebble-app"); code != 0 || !strings.Contains(out, `"Pebble App"`) {
		t.Fatalf("project get failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("project", "get", "pebble-app"); code != 0 || !strings.Contains(out, `"Pebble App"`) {
		t.Fatalf("project get positional failed: code=%d out=%s err=%s", code, out, errOut)
	}

	if _, errOut, code := run(
		"project", "create",
		"--id", "pebble-app",
		"--name", "Pebble App",
		"--description", "Synced repo",
		"--default-branch", "main",
		"--upstream-url", "https://github.com/org/pebble-app.git",
		"--upstream-cred-env", "GITHUB_TOKEN",
		"--upstream-interval", "600",
		"--mirror-fetch=false",
		"--relay-mode", "external",
		"--relay-url", "https://git.example.com/org/pebble.git",
		"--ref-namespace", "refs/heads/pebble",
		"--relay-cred-env", "GITEA_TOKEN",
		"--auto-push=false",
		"--auto-fetch=true",
		"--interval", "30",
		"--auto-ff", "non_current",
		"--shadow-wip",
		"--attach-path", "local-repo",
	); code != 0 {
		t.Fatalf("project create failed: code=%d err=%s", code, errOut)
	}
	if _, errOut, code := run("project", "add", "--id", "pebble-app", "--attach-node", "linux-box", "--attach-path", "remote/rel/path"); code != 0 {
		t.Fatalf("project add failed: code=%d err=%s", code, errOut)
	}
	if _, errOut, code := run("project", "init", "pebble-app"); code != 0 {
		t.Fatalf("project init failed: code=%d err=%s", code, errOut)
	}
	if len(addPayloads) != 3 {
		t.Fatalf("expected 3 POST /api/projects calls, got %d", len(addPayloads))
	}
	createBody := addPayloads[0]
	if createBody["id"] != "pebble-app" || createBody["defaultBranch"] != "main" {
		t.Fatalf("unexpected create body: %#v", createBody)
	}
	upstreamMap, _ := createBody["upstream"].(map[string]any)
	if upstreamMap["mirrorFetch"] != false || upstreamMap["intervalSec"] != float64(600) {
		t.Fatalf("unexpected create upstream: %#v", upstreamMap)
	}
	syncMap, _ := createBody["sync"].(map[string]any)
	if syncMap["autoPush"] != false || syncMap["shadowWip"] != true || syncMap["autoFastForward"] != "non_current" {
		t.Fatalf("unexpected create sync: %#v", syncMap)
	}
	localMount, _ := createBody["initialMount"].(map[string]any)
	if localMount["path"] != filepath.Join(cwd, "local-repo") {
		t.Fatalf("expected local relative --attach-path to resolve against cwd, got %#v", localMount)
	}
	remoteMount, _ := addPayloads[1]["initialMount"].(map[string]any)
	if remoteMount["nodeId"] != "linux-box" || remoteMount["path"] != "remote/rel/path" {
		t.Fatalf("expected remote --attach-path to remain verbatim, got %#v", remoteMount)
	}

	if _, errOut, code := run("project", "update", "--id", "pebble-app", "--name", "Updated", "--shadow-wip=false", "--auto-ff", "clean_current"); code != 0 {
		t.Fatalf("project update failed: code=%d err=%s", code, errOut)
	}
	if gotPatch["name"] != "Updated" {
		t.Fatalf("unexpected update patch: %#v", gotPatch)
	}
	if _, hasUpstream := gotPatch["upstream"]; hasUpstream {
		t.Fatalf("expected untouched upstream omitted from update patch: %#v", gotPatch)
	}
	patchSync, _ := gotPatch["sync"].(map[string]any)
	if patchSync["shadowWip"] != false || patchSync["autoFastForward"] != "clean_current" {
		t.Fatalf("unexpected update sync patch: %#v", patchSync)
	}

	if _, errOut, code := run("project", "delete", "--id", "pebble-app"); code != 0 {
		t.Fatalf("project delete failed: code=%d err=%s", code, errOut)
	}
	if _, errOut, code := run("project", "remove", "--id", "pebble-app", "--delete-mirror"); code != 0 {
		t.Fatalf("project remove failed: code=%d err=%s", code, errOut)
	}
	if len(deleteQueries) != 2 || deleteQueries[0] != "" || deleteQueries[1] != "deleteMirror=true" {
		t.Fatalf("unexpected delete queries: %#v", deleteQueries)
	}

	if _, errOut, code := run("project", "attach", "--id", "pebble-app", "--path", "repo-a", "--sync-enabled=false", "--shadow-wip=true"); code != 0 {
		t.Fatalf("project attach local failed: code=%d err=%s", code, errOut)
	}
	if _, errOut, code := run("project", "attach", "--id", "pebble-app", "--node", "macbook", "--workspace-id", "ws-mac", "--path", "~/code/pebble-app"); code != 0 {
		t.Fatalf("project attach remote failed: code=%d err=%s", code, errOut)
	}
	if len(attachPayloads) != 2 {
		t.Fatalf("expected 2 attach payloads, got %d", len(attachPayloads))
	}
	if attachPayloads[0]["path"] != filepath.Join(cwd, "repo-a") || attachPayloads[0]["syncEnabled"] != false || attachPayloads[0]["shadowWip"] != true {
		t.Fatalf("unexpected local attach payload: %#v", attachPayloads[0])
	}
	if attachPayloads[1]["nodeId"] != "macbook" || attachPayloads[1]["workspaceId"] != "ws-mac" || attachPayloads[1]["path"] != "~/code/pebble-app" {
		t.Fatalf("unexpected remote attach payload: %#v", attachPayloads[1])
	}

	if _, errOut, code := run("project", "checkout", "--id", "pebble-app", "--node", "linux-box", "--dir", "/srv/pebble-app", "--from-ref", "refs/nodes/macbook/heads/feat/sync", "--branch", "feat/sync", "--workspace-name", "Pebble"); code != 0 {
		t.Fatalf("project checkout default failed: code=%d err=%s", code, errOut)
	}
	if _, errOut, code := run("project", "checkout", "--id", "pebble-app", "--dir", "checkout-local", "--no-upstream", "--no-register"); code != 0 {
		t.Fatalf("project checkout flags failed: code=%d err=%s", code, errOut)
	}
	if len(checkoutBodies) != 2 {
		t.Fatalf("expected 2 checkout payloads, got %d", len(checkoutBodies))
	}
	if checkoutBodies[0]["allowUpstream"] != true || checkoutBodies[0]["registerWorkspace"] != true || checkoutBodies[0]["fromRef"] != "refs/nodes/macbook/heads/feat/sync" {
		t.Fatalf("unexpected checkout[0]: %#v", checkoutBodies[0])
	}
	if checkoutBodies[1]["allowUpstream"] != false || checkoutBodies[1]["registerWorkspace"] != false || checkoutBodies[1]["targetDir"] != filepath.Join(cwd, "checkout-local") {
		t.Fatalf("unexpected checkout[1]: %#v", checkoutBodies[1])
	}

	if _, errOut, code := run("project", "sync", "--id", "pebble-app"); code != 0 {
		t.Fatalf("project sync default failed: code=%d err=%s", code, errOut)
	}
	if _, errOut, code := run("project", "sync", "--id", "pebble-app", "--node", "macbook", "--node", "linux-box,win-pc", "--direction", "push", "--no-upstream", "--auto-ff", "non_current"); code != 0 {
		t.Fatalf("project sync flags failed: code=%d err=%s", code, errOut)
	}
	if len(syncBodies) != 2 {
		t.Fatalf("expected 2 sync payloads, got %d", len(syncBodies))
	}
	if syncBodies[0]["fetchUpstream"] != true {
		t.Fatalf("expected default sync fetchUpstream=true, got %#v", syncBodies[0])
	}
	if syncBodies[1]["fetchUpstream"] != false || syncBodies[1]["direction"] != "push" || syncBodies[1]["autoFastForward"] != "non_current" {
		t.Fatalf("unexpected sync[1]: %#v", syncBodies[1])
	}
	nodesSlice, _ := syncBodies[1]["nodeIds"].([]any)
	if len(nodesSlice) != 3 || nodesSlice[0] != "macbook" || nodesSlice[1] != "linux-box" || nodesSlice[2] != "win-pc" {
		t.Fatalf("unexpected sync nodeIds: %#v", syncBodies[1]["nodeIds"])
	}

	if out, errOut, code := run("project", "status", "--id", "pebble-app"); code != 0 || !strings.Contains(out, `"exists": true`) {
		t.Fatalf("project status failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if _, errOut, code := run("project", "log", "--id", "pebble-app", "--ref", "refs/nodes/macbook/heads/main", "--limit", "10"); code != 0 {
		t.Fatalf("project log failed: code=%d err=%s", code, errOut)
	}
	if !strings.Contains(gotLogQuery, "limit=10") || !strings.Contains(gotLogQuery, "ref=refs%2Fnodes%2Fmacbook%2Fheads%2Fmain") {
		t.Fatalf("unexpected project log query: %q", gotLogQuery)
	}
	if _, errOut, code := run("project", "diff", "--id", "pebble-app", "--from", "refs/upstream/heads/main", "--to", "refs/nodes/macbook/heads/main", "--max-bytes", "4096"); code != 0 {
		t.Fatalf("project diff failed: code=%d err=%s", code, errOut)
	}
	if !strings.Contains(gotDiffQuery, "maxBytes=4096") || !strings.Contains(gotDiffQuery, "from=refs%2Fupstream%2Fheads%2Fmain") || !strings.Contains(gotDiffQuery, "to=refs%2Fnodes%2Fmacbook%2Fheads%2Fmain") {
		t.Fatalf("unexpected project diff query: %q", gotDiffQuery)
	}

	if out, errOut, code := run("task", "spawn", "--project", "pebble-app", "--from-ref", "refs/nodes/macbook/heads/feat/sync", "--device", "linux-box", "--isolation", "worktree", "--prompt", "resume branch"); code != 0 || !strings.Contains(out, "tsk_sync_1") {
		t.Fatalf("task spawn with --project/--from-ref failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotTaskSpawn["projectId"] != "pebble-app" || gotTaskSpawn["fromRef"] != "refs/nodes/macbook/heads/feat/sync" || gotTaskSpawn["isolation"] != "worktree" {
		t.Fatalf("unexpected task spawn payload: %#v", gotTaskSpawn)
	}

	if out, errOut, code := run("ripple", "add", "--id", "rpl_sync", "--alias", "worker", "--project", "pebble-app", "--from-ref", "refs/nodes/macbook/heads/feat/sync", "--device", "linux-box", "--isolation", "worktree", "--brief", "finish tests"); code != 0 || !strings.Contains(out, "worker") {
		t.Fatalf("ripple add with --project/--from-ref failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotRippleAdd["projectId"] != "pebble-app" || gotRippleAdd["fromRef"] != "refs/nodes/macbook/heads/feat/sync" || gotRippleAdd["isolation"] != "worktree" {
		t.Fatalf("unexpected ripple add payload: %#v", gotRippleAdd)
	}
}

func TestCLIProjectComputerUseDeniedAndValidationErrors(t *testing.T) {
	var hits atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer api.Close()

	cwd := t.TempDir()

	t.Setenv("PEBBLE_URL", api.URL)
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_cu_tok")
	t.Setenv("PEBBLE_BOT_ID", "cu-worker")
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")

	cuCases := [][]string{
		{"project", "list"},
		{"project", "get", "--id", "p"},
		{"project", "create", "--id", "p"},
		{"project", "add", "--id", "p"},
		{"project", "init", "--id", "p"},
		{"project", "update", "--id", "p", "--name", "x"},
		{"project", "delete", "--id", "p"},
		{"project", "remove", "--id", "p"},
		{"project", "attach", "--id", "p", "--path", "/tmp/p"},
		{"project", "checkout", "--id", "p", "--dir", "/tmp/p"},
		{"project", "sync", "--id", "p"},
		{"project", "status", "--id", "p"},
		{"project", "log", "--id", "p", "--ref", "refs/heads/main"},
		{"project", "diff", "--id", "p", "--from", "a", "--to", "b"},
		{"project", "focus"},
		{"project", "focus", "--id", "p"},
	}
	for _, args := range cuCases {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, cwd, &out, &errBuf)
		if code == 0 || !strings.Contains(errBuf.String(), "computer-use") {
			t.Fatalf("expected computer_use denial for %v, got code=%d stderr=%q", args, code, errBuf.String())
		}
	}

	t.Setenv("PEBBLE_MCP_ROLE", "")
	badCases := [][]string{
		{"project"},
		{"project", "bogus"},
		{"project", "get"},
		{"project", "create"},
		{"project", "update", "--id", "p"},
		{"project", "delete"},
		{"project", "attach", "--id", "p"},
		{"project", "checkout", "--id", "p"},
		{"project", "sync"},
		{"project", "status"},
		{"project", "log", "--id", "p"},
		{"project", "log", "--id", "p", "--ref", "refs/heads/main", "--limit", "-1"},
		{"project", "diff", "--id", "p", "--from", "a"},
		{"project", "diff", "--id", "p", "--from", "a", "--to", "b", "--max-bytes", "-5"},
	}
	for _, args := range badCases {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, cwd, &out, &errBuf)
		if code == 0 {
			t.Fatalf("expected non-zero exit for invalid args %v, stdout=%q", args, out.String())
		}
	}

	if got := hits.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP requests for denied/invalid CLI invocations, got %d", got)
	}
}

func TestCLIProjectFocusCommands(t *testing.T) {
	var (
		gotGet  bool
		gotSets []map[string]any
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/forge/project-focus":
			gotGet = true
			_, _ = w.Write([]byte(`{"botId":"forge","effectiveTarget":"pebble","activeScope":"session"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/forge/project-focus":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotSets = append(gotSets, body)
			_, _ = w.Write([]byte(`{"botId":"forge","effectiveTarget":"pebble","activeScope":"session","contextMarkdown":"# Rules"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	cwd := t.TempDir()
	t.Setenv("PEBBLE_URL", api.URL)
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_forge")
	t.Setenv("PEBBLE_BOT_ID", "forge")

	run := func(args ...string) string {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, cwd, &out, &errBuf)
		if code != 0 {
			t.Fatalf("args %v failed: code=%d stderr=%q", args, code, errBuf.String())
		}
		return out.String()
	}

	if out := run("project", "focus"); !gotGet || !strings.Contains(out, `"effectiveTarget": "pebble"`) {
		t.Fatalf("project focus get failed: gotGet=%v out=%s", gotGet, out)
	}
	run("project", "focus", "--node", "macbook", "pebble")
	run("project", "focus", "--id", "pebble", "--persist", "--no-context")
	run("project", "focus", "--off", "--scope", "all")

	if len(gotSets) != 3 {
		t.Fatalf("expected 3 focus POSTs, got %d: %#v", len(gotSets), gotSets)
	}
	if gotSets[0]["target"] != "pebble@macbook" || gotSets[0]["scope"] != "session" || gotSets[0]["includeContext"] != true {
		t.Fatalf("unexpected focus[0]: %#v", gotSets[0])
	}
	if gotSets[1]["target"] != "pebble" || gotSets[1]["scope"] != "persistent" || gotSets[1]["includeContext"] != false {
		t.Fatalf("unexpected focus[1]: %#v", gotSets[1])
	}
	if gotSets[2]["scope"] != "all" || gotSets[2]["includeContext"] != false {
		t.Fatalf("unexpected focus[2]: %#v", gotSets[2])
	}
}
