package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func runChannelGit(t *testing.T, dir string, extraEnv []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=ChanTest",
		"GIT_AUTHOR_EMAIL=chan@example.com",
		"GIT_COMMITTER_NAME=ChanTest",
		"GIT_COMMITTER_EMAIL=chan@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func mustChannelGit(t *testing.T, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	out, err := runChannelGit(t, dir, extraEnv, args...)
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return out
}

func initChannelRepo(t *testing.T, dir, file, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustChannelGit(t, dir, nil, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	mustChannelGit(t, dir, nil, "add", ".")
	mustChannelGit(t, dir, nil, "commit", "-m", "init")
	return mustChannelGit(t, dir, nil, "rev-parse", "HEAD")
}

func gitBearerEnv(tok string) []string {
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Bearer " + tok,
	}
}

func newProjectTestHTTPServer(t *testing.T) (*hub.Hub, *HTTPServer, *httptest.Server, string) {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&taskHTTPHarness{})

	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	httpCfg := config.HTTPConfig{
		Host:     "127.0.0.1",
		Port:     3799,
		APIToken: "master-secret",
		DeviceTokens: []config.DeviceTokenConfig{
			{
				ID:     "dt-node-a",
				NodeID: "node-a",
				Token:  "dev-token-a",
				Scopes: []string{"node"},
			},
			{
				ID:     "dt-node-b",
				NodeID: "node-b",
				Token:  "dev-token-b",
				Scopes: []string{"node:ws"},
			},
			{
				ID:     "dt-unbound",
				NodeID: "",
				Token:  "dev-token-unbound",
				Scopes: []string{"node"},
			},
			{
				ID:     "dt-wildcard",
				NodeID: "",
				Token:  "dev-token-wild",
				Scopes: []string{"*"},
			},
		},
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		ConfigPath:  cfgPath,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "sessions.json"),
		MessagesDir: filepath.Join(tmp, "state", "messages"),
		HTTP:        httpCfg,
		Node:        &config.NodeConfig{ID: "hub-local", Name: "Hub Local"},
		Bots: []config.BotConfig{
			{
				ID:        "coder",
				Name:      "Coder",
				Workspace: filepath.Join(tmp, "workspaces", "coder"),
				Harness:   "opencode",
			},
		},
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	if err != nil {
		t.Fatal(err)
	}
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(h.Close)
	s := NewHTTPServer(h, httpCfg)
	ts := httptest.NewServer(s.srv.Handler)
	t.Cleanup(ts.Close)
	return h, s, ts, tmp
}

func doProjectReq(t *testing.T, ts *httptest.Server, method, path, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, raw
}

func TestHTTPProjectsLifecycleSmartHTTPAndAuthMatrix(t *testing.T) {
	h, _, ts, tmp := newProjectTestHTTPServer(t)

	// 0. /api/meta advertises protocol.CapProjects.
	metaResp, metaBody := doProjectReq(t, ts, http.MethodGet, "/api/meta", "master-secret", nil)
	if metaResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/meta = %d: %s", metaResp.StatusCode, string(metaBody))
	}
	var meta protocol.ServerInfo
	if err := json.Unmarshal(metaBody, &meta); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(meta.Capabilities, protocol.CapProjects) {
		t.Fatalf("expected server capability %q in %v", protocol.CapProjects, meta.Capabilities)
	}

	// Prepare local repo + upstream bare repo.
	upstreamBare := filepath.Join(tmp, "upstream.git")
	_ = os.MkdirAll(upstreamBare, 0o755)
	mustChannelGit(t, upstreamBare, nil, "init", "--bare", "-b", "main")
	localRepo := filepath.Join(tmp, "local-app")
	rootSHA := initChannelRepo(t, localRepo, "README.md", "v1\n")
	mustChannelGit(t, localRepo, nil, "remote", "add", "origin", upstreamBare)
	mustChannelGit(t, localRepo, nil, "push", "-u", "origin", "main")

	// 1. Admin creates project with initial mount.
	resp, raw := doProjectReq(t, ts, http.MethodPost, "/api/projects", "master-secret", map[string]any{
		"id":   "alpha",
		"name": "Alpha",
		"initialMount": map[string]any{
			"nodeId": "local",
			"path":   localRepo,
		},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/projects = %d: %s", resp.StatusCode, string(raw))
	}

	// Verify GET /api/projects, GET /api/projects/alpha, status, log, diff.
	resp, raw = doProjectReq(t, ts, http.MethodGet, "/api/projects", "master-secret", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"alpha"`) {
		t.Fatalf("GET /api/projects = %d: %s", resp.StatusCode, string(raw))
	}
	resp, raw = doProjectReq(t, ts, http.MethodGet, "/api/projects/alpha/status", "master-secret", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), rootSHA) {
		t.Fatalf("GET /api/projects/alpha/status = %d: %s", resp.StatusCode, string(raw))
	}
	resp, raw = doProjectReq(t, ts, http.MethodGet, "/api/projects/alpha/log?ref=refs/nodes/hub-local/heads/main", "master-secret", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), rootSHA) {
		t.Fatalf("GET /api/projects/alpha/log = %d: %s", resp.StatusCode, string(raw))
	}

	// 2. Smart HTTP namespace isolation & auth matrix through HTTPServer.
	gitURL := ts.URL + "/api/git/alpha.git"

	// 2a. Unbound device token MUST get 403 on Smart HTTP.
	repoA := filepath.Join(tmp, "repo-a")
	mustChannelGit(t, tmp, nil, "clone", localRepo, repoA)
	if _, err := runChannelGit(t, repoA, gitBearerEnv("dev-token-unbound"), "ls-remote", gitURL); err == nil {
		t.Fatal("expected unbound device token to be rejected on /api/git/")
	}
	// Verify raw HTTP status is 403 (not 401/200) for unbound device token.
	ubResp, _ := doProjectReq(t, ts, http.MethodGet, "/api/git/alpha.git/info/refs?service=git-upload-pack", "dev-token-unbound", nil)
	if ubResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unbound device token on Smart HTTP, got %d", ubResp.StatusCode)
	}

	// 2b. Bound device token "dev-token-a" (node-a) CAN push to refs/nodes/node-a/* and fetch.
	if err := os.WriteFile(filepath.Join(repoA, "node-a.txt"), []byte("from a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustChannelGit(t, repoA, nil, "add", "node-a.txt")
	mustChannelGit(t, repoA, nil, "commit", "-m", "node-a commit")
	nodeASHA := mustChannelGit(t, repoA, nil, "rev-parse", "HEAD")

	// Subscribe SSE events to verify OnPush emits project_synced.
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Connect peer node-b over WS with bound workspace so OnPush broadcasts project_sync_notify -> auto-fetch!
	repoB := filepath.Join(tmp, "repo-b")
	mustChannelGit(t, tmp, nil, "clone", localRepo, repoB)
	agentB := node.NewAgent(node.AgentOptions{
		NodeID:                       "node-b",
		BaseURL:                      ts.URL,
		Token:                        "dev-token-b",
		Permissions:                  []string{node.PermFiles},
		Workspaces:                   []node.NodeWorkspace{{ID: "ws-b", Name: "alpha", Path: repoB, IsGit: true, ProjectID: "alpha"}},
		Enabled:                      true,
		ProjectSyncPollInterval:      40 * time.Millisecond,
		ProjectSyncDebounce:          60 * time.Millisecond,
		ProjectSyncReconcileInterval: 30 * time.Second,
	})
	defer agentB.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Nodes().Get("node-b"); ok && info.Connected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mustChannelGit(t, repoA, gitBearerEnv("dev-token-a"), "push", gitURL, "+refs/heads/main:refs/nodes/node-a/heads/main")

	// Verify SSE project_synced event fired.
	sawSynced := false
	sseDeadline := time.After(3 * time.Second)
	for !sawSynced {
		select {
		case evt := <-subCh:
			if evt.Type == "project_synced" {
				sawSynced = true
			}
		case <-sseDeadline:
			t.Fatal("timed out waiting for SSE project_synced after Smart HTTP push")
		}
	}

	// Verify peer node-b automatically fetched node-a's commit over Smart HTTP after WS notify!
	fetchDeadline := time.Now().Add(5 * time.Second)
	for {
		out, err := runChannelGit(t, repoB, nil, "rev-parse", "--verify", "refs/remotes/pebble/node-a/heads/main")
		if err == nil && out == nodeASHA {
			break
		}
		if time.Now().After(fetchDeadline) {
			t.Fatalf("node-b did not auto-fetch node-a commit %s (last=%q err=%v)", nodeASHA, out, err)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// 2c. Bound device token "dev-token-a" MUST be rejected pushing to node-b's namespace OR refs/upstream/*.
	if out, err := runChannelGit(t, repoA, gitBearerEnv("dev-token-a"), "push", gitURL, "+refs/heads/main:refs/nodes/node-b/heads/main"); err == nil {
		t.Fatalf("expected cross-namespace push rejected for node-a, got success: %s", out)
	}
	if out, err := runChannelGit(t, repoA, gitBearerEnv("dev-token-a"), "push", gitURL, "+refs/heads/main:refs/upstream/heads/main"); err == nil {
		t.Fatalf("expected refs/upstream push rejected for node-a, got success: %s", out)
	}

	// 2d. Even principalAdmin MUST be rejected pushing to refs/upstream/*.
	if out, err := runChannelGit(t, repoA, gitBearerEnv("master-secret"), "push", gitURL, "+refs/heads/main:refs/upstream/heads/main"); err == nil {
		t.Fatalf("expected refs/upstream push rejected even for admin, got success: %s", out)
	}

	// 2e. Device token with node scope is denied /api/projects*; wildcard device token is denied admin mutations.
	resp, _ = doProjectReq(t, ts, http.MethodGet, "/api/projects", "dev-token-a", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for node-scoped device token on GET /api/projects, got %d", resp.StatusCode)
	}
	resp, _ = doProjectReq(t, ts, http.MethodPost, "/api/projects", "dev-token-wild", map[string]any{"id": "beta"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for wildcard device token on POST /api/projects, got %d", resp.StatusCode)
	}

	// 3. principalScoped (normal bot token): allow read + status + log + diff + sync; deny create/update/delete/attach/checkout/git.
	botTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "coder"})
	for _, tc := range []struct {
		method string
		path   string
		body   any
		want   int
	}{
		{http.MethodGet, "/api/projects", nil, http.StatusOK},
		{http.MethodGet, "/api/projects/alpha", nil, http.StatusOK},
		{http.MethodGet, "/api/projects/alpha/status", nil, http.StatusOK},
		{http.MethodGet, "/api/projects/alpha/log?ref=refs/nodes/node-a/heads/main", nil, http.StatusOK},
		{http.MethodGet, "/api/projects/alpha/diff?from=refs/nodes/hub-local/heads/main&to=refs/nodes/node-a/heads/main", nil, http.StatusOK},
		{http.MethodPost, "/api/projects/alpha/sync", map[string]any{"direction": "fetch", "fetchUpstream": false}, http.StatusOK},
		{http.MethodPost, "/api/projects", map[string]any{"id": "forbidden-proj"}, http.StatusForbidden},
		{http.MethodPatch, "/api/projects/alpha", map[string]any{"name": "Nope"}, http.StatusForbidden},
		{http.MethodDelete, "/api/projects/alpha", nil, http.StatusForbidden},
		{http.MethodPost, "/api/projects/alpha/attach", map[string]any{"path": localRepo}, http.StatusForbidden},
		{http.MethodPost, "/api/projects/alpha/checkout", map[string]any{"targetDir": filepath.Join(tmp, "co")}, http.StatusForbidden},
		{http.MethodGet, "/api/git/alpha.git/info/refs?service=git-upload-pack", nil, http.StatusForbidden},
		{http.MethodPost, "/api/nodes/node-b/call", map[string]any{"action": "project_attach", "args": map[string]any{"projectId": "alpha", "path": repoB}}, http.StatusForbidden},
		{http.MethodPost, "/api/nodes/node-b/call", map[string]any{"action": "project_checkout", "args": map[string]any{"projectId": "alpha", "targetDir": filepath.Join(tmp, "co2")}}, http.StatusForbidden},
		{http.MethodPost, "/api/nodes/node-b/call", map[string]any{"action": "project_probe", "args": map[string]any{"workspaceId": "ws-b"}}, http.StatusOK},
	} {
		r, b := doProjectReq(t, ts, tc.method, tc.path, botTok, tc.body)
		if r.StatusCode != tc.want {
			t.Fatalf("scoped bot %s %s = %d, want %d (body=%s)", tc.method, tc.path, r.StatusCode, tc.want, string(b))
		}
	}

	// 4. computer_use scoped token: DENY all /api/projects*, /api/git/*, and project_* node calls.
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{
		BotID:    "coder",
		TaskID:   "task-cu-1",
		DeviceID: "node-b",
		Role:     "computer_use",
	})
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/projects", nil},
		{http.MethodGet, "/api/projects/alpha", nil},
		{http.MethodGet, "/api/projects/alpha/status", nil},
		{http.MethodPost, "/api/projects/alpha/sync", map[string]any{}},
		{http.MethodGet, "/api/git/alpha.git/info/refs?service=git-upload-pack", nil},
		{http.MethodPost, "/api/nodes/node-b/call", map[string]any{"action": "project_probe", "args": map[string]any{"workspaceId": "ws-b"}}},
		{http.MethodPost, "/api/nodes/node-b/call", map[string]any{"action": "project_sync", "args": map[string]any{"projectId": "alpha"}}},
	} {
		r, b := doProjectReq(t, ts, tc.method, tc.path, cuTok, tc.body)
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("computer_use %s %s = %d, want 403 (body=%s)", tc.method, tc.path, r.StatusCode, string(b))
		}
	}

	// 5. Admin checkout endpoint creates a dual-remote checkout and registers workspace.
	coDir := filepath.Join(tmp, "checked-out")
	resp, raw = doProjectReq(t, ts, http.MethodPost, "/api/projects/alpha/checkout", "master-secret", map[string]any{
		"nodeId":    "local",
		"targetDir": coDir,
		"fromRef":   "refs/nodes/node-a/heads/main",
		"branch":    "main",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/projects/alpha/checkout = %d: %s", resp.StatusCode, string(raw))
	}
	if head := mustChannelGit(t, coDir, nil, "rev-parse", "HEAD"); head != nodeASHA {
		t.Fatalf("checkout HEAD = %s, want %s", head, nodeASHA)
	}
	if origin := mustChannelGit(t, coDir, nil, "remote", "get-url", "origin"); origin != upstreamBare {
		t.Fatalf("checkout origin = %q, want %q", origin, upstreamBare)
	}
}
