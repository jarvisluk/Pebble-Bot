package pebbleapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestScopedTokenPolicyAndNoMasterFallback(t *testing.T) {
	t.Parallel()
	p := Policy{ScopedToken: true, SelfBotID: "", CoordinatorCanApprove: false}
	tbFailNowIf(t, p.CanApproveTasks(), "expected ScopedToken policy without CoordinatorCanApprove to forbid task approval")
	cfgPath := filepath.Join(t.TempDir(), "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"master-secret"}}`), 0o600))
	var attempts atomic.Int32
	var sawMaster atomic.Bool
	var sawFromTaskID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/target/message" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			sawFromTaskID, _ = body["fromTaskId"].(string)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		attempts.Add(1)
		if r.Header.Get("Authorization") == "Bearer master-secret" {
			sawMaster.Store(true)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()
	cli := NewClient(Options{HubURL: srv.URL, BotID: "alpha", TaskID: "task-42", Token: ScopedTokenPrefix + "revoked", ConfigPath: cfgPath})
	tbFailNowIf(t, !cli.Policy().ScopedToken, "expected Client Policy.ScopedToken to be true")
	tbFailNowIf(t, tbDrop1(cli.DoJSON(context.Background(), http.MethodGet, "/api/settings", nil)) == nil, "expected 401 error for revoked scoped token")
	tbLazyF(t, attempts.Load() != 1 || sawMaster.Load(), "scoped token client retried or fell back to master token: attempts=%d sawMaster=%v", func() []any { return []any{attempts.Load(), sawMaster.Load()} })
	tbMustf(t, tbDrop1(cli.MessageBot(context.Background(), BotMessageRequest{BotID: "target", Message: "hi"})), "MessageBot failed: %v")
	tbFailIf(t, sawFromTaskID != "task-42", "fromTaskId = %q, want task-42", sawFromTaskID)
}
func TestBotAndWorkerClientsNeverFallbackToMasterConfigToken(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"master-secret-xyz"}}`), 0o600))
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".pebble"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".pebble", "context.json"), []byte(`{"version":1,"hubUrl":"http://127.0.0.1:9999","botId":"alpha","configPath":"`+filepath.ToSlash(cfgPath)+`"}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(`{"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"pbl_s_bot_tok"}}}}}`), 0o600))
	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	t.Setenv("PEBBLE_CONFIG", "")
	t.Setenv("BOT_HUB_CONFIG", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_TASK_ID", "")
	cuOpts := ResolveOptions(Options{Role: RoleComputerUse}, ws)
	tbFailIf(t, cuOpts.Token != "" || cuOpts.ConfigPath != "", "computer_use inherited workspace credentials: %+v", cuOpts)
	taskOpts := ResolveOptions(Options{TaskID: "tsk_1"}, ws)
	tbFailIf(t, taskOpts.Token != "", "task worker inherited workspace token: %+v", taskOpts)
	var sawAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()
	botClient := NewClient(Options{HubURL: srv.URL, BotID: "alpha", ConfigPath: cfgPath})
	tbFailNowIf(t, tbDrop1(botClient.DoJSON(context.Background(), http.MethodGet, "/api/bots", nil)) == nil, "expected 401 for bot client without token")
	if got, _ := sawAuth.Load().(string); got != "" {
		t.Fatalf("bot client fell back to master config token: got Authorization=%q", got)
	}
}

func TestExternalAgentVaultTokenScopedToVaultAndHealthEndpoints(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PEBBLE_AGENT_VAULT_TOKEN_FILE", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	t.Setenv("PEBBLE_CONFIG", "")
	t.Setenv("BOT_HUB_CONFIG", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_TASK_ID", "")

	pebbleDir := filepath.Join(home, ".pebble")
	tbMust(t, os.MkdirAll(pebbleDir, 0o700))
	const vaultTok = "pbl_vag_0123456789abcdef0123456789abcdef"
	tbMust(t, os.WriteFile(filepath.Join(pebbleDir, "agent-vault.token"), []byte(vaultTok+"\n"), 0o600))

	type seenReq struct {
		method string
		path   string
		auth   string
	}
	var seen []seenReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		seen = append(seen, seenReq{method: r.Method, path: r.URL.Path, auth: auth})
		if auth == "" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		if auth == "Bearer "+vaultTok {
			if r.URL.Path == "/api/vault/items" || r.URL.Path == "/api/health" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"ok":true}`))
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()

	cli := NewClient(Options{HubURL: srv.URL})

	// 1. Vault endpoint automatically uses ~/.pebble/agent-vault.token.
	if _, err := cli.DoJSON(context.Background(), http.MethodGet, "/api/vault/items?limit=10", nil); err != nil {
		t.Fatalf("GET /api/vault/items with local vault token failed: %v", err)
	}
	// 2. Subsequent non-vault endpoint on the SAME client must NOT reuse or attach pbl_vag_ token
	//    (must get 401 unauthorized instead of misleading 403 forbidden).
	_, err := cli.AttachProject(context.Background(), "demo", ProjectAttachRequest{Path: "/tmp/demo"})
	var httpErr *HTTPStatusError
	if err == nil || !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /api/projects/demo/attach = %v, want 401 unauthorized (not 403 forbidden)", err)
	}
	// 3. Health endpoint still uses ~/.pebble/agent-vault.token.
	if _, err := cli.DoJSON(context.Background(), http.MethodGet, "/api/health", nil); err != nil {
		t.Fatalf("GET /api/health with local vault token failed: %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("seen %d requests, want 3: %+v", len(seen), seen)
	}
	if seen[0].auth != "Bearer "+vaultTok {
		t.Fatalf("vault request auth = %q, want Bearer vault token", seen[0].auth)
	}
	if seen[1].auth != "" {
		t.Fatalf("project attach request leaked vault token: Authorization=%q", seen[1].auth)
	}
	if seen[2].auth != "Bearer "+vaultTok {
		t.Fatalf("health request auth = %q, want Bearer vault token", seen[2].auth)
	}
}

func TestStageTerminalAndSudoAdminIsolationVsBotSubprocess(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"master-admin-tok"}}`), 0o600))

	var lastAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	ws := filepath.Join(dir, "workspaces", "ops")
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".pebble"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".pebble", "context.json"), []byte(`{"version":1,"hubUrl":"`+srv.URL+`","botId":"ops","configPath":"`+filepath.ToSlash(cfgPath)+`"}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(`{"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp","--hub-url","`+srv.URL+`","--bot-id","ops"],"environment":{"PEBBLE_API_TOKEN":"pbl_s_bot_scoped_tok"}}}}}`), 0o600))

	clearEnv := func() {
		for _, k := range []string{"PEBBLE_URL", "BOT_HUB_URL", "PEBBLE_BOT_ID", "BOT_HUB_BOT_ID", "PEBBLE_CONFIG", "BOT_HUB_CONFIG", "PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_API_TOKEN_FILE", "BOT_HUB_API_TOKEN_FILE", "PEBBLE_MCP_ROLE", "BOT_HUB_MCP_ROLE", "PEBBLE_TASK_ID", "PEBBLE_STAGE_TERMINAL", "SUDO_USER"} {
			t.Setenv(k, "")
		}
	}

	// 1. Human in Stage Terminal inside bot workspace -> admin identity, ignores workspace scoped token.
	clearEnv()
	t.Setenv("PEBBLE_STAGE_TERMINAL", "1")
	t.Setenv("PEBBLE_URL", srv.URL)
	t.Setenv("PEBBLE_CONFIG", cfgPath)
	stageClient := NewClientFromWorkspace(Options{}, ws)
	tbFailIf(t, stageClient.Policy().ScopedToken || stageClient.SelfBotID() != "" || !stageClient.Policy().CanApproveTasks(), "Stage Terminal client misclassified as scoped bot: policy=%+v botID=%q", stageClient.Policy(), stageClient.SelfBotID())
	tbMust(t, tbDrop1(stageClient.DoJSON(context.Background(), http.MethodGet, "/api/status", nil)))
	if got, _ := lastAuth.Load().(string); got != "Bearer master-admin-tok" {
		t.Fatalf("Stage Terminal expected master admin token from bots.json, got %q", got)
	}

	// 2. Human running sudo inside bot workspace (PEBBLE_* stripped, SUDO_USER set, euid=0).
	clearEnv()
	t.Setenv("SUDO_USER", "junrong")
	origRoot := isEffectiveRootFunc
	isEffectiveRootFunc = func() bool { return true }
	defer func() { isEffectiveRootFunc = origRoot }()
	sudoClient := NewClientFromWorkspace(Options{}, ws)
	tbFailIf(t, sudoClient.Policy().ScopedToken || sudoClient.SelfBotID() != "" || sudoClient.ConfigPath() != filepath.ToSlash(cfgPath) || sudoClient.HubURL() != srv.URL, "sudo client in bot workspace misclassified: policy=%+v bot=%q cfg=%q url=%q", sudoClient.Policy(), sudoClient.SelfBotID(), sudoClient.ConfigPath(), sudoClient.HubURL())
	tbMust(t, tbDrop1(sudoClient.DoJSON(context.Background(), http.MethodGet, "/api/status", nil)))
	if got, _ := lastAuth.Load().(string); got != "Bearer master-admin-tok" {
		t.Fatalf("sudo client expected master admin token from bots.json, got %q", got)
	}
	isEffectiveRootFunc = origRoot

	// 3. Explicit --config flag inside bot workspace ignores workspace opencode.json scoped token.
	clearEnv()
	explicitCfgClient := NewClientFromWorkspace(Options{ConfigPath: cfgPath}, ws)
	tbFailIf(t, explicitCfgClient.Policy().ScopedToken || explicitCfgClient.SelfBotID() != "", "explicit --config client misclassified as scoped bot: policy=%+v bot=%q", explicitCfgClient.Policy(), explicitCfgClient.SelfBotID())

	// 4. Bot subprocess with PEBBLE_API_TOKEN=pbl_s_* remains strictly scoped even if PEBBLE_STAGE_TERMINAL=1 is set.
	clearEnv()
	t.Setenv("PEBBLE_STAGE_TERMINAL", "1")
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_bot_subprocess")
	t.Setenv("PEBBLE_BOT_ID", "ops")
	t.Setenv("PEBBLE_CONFIG", cfgPath)
	botClient := NewClientFromWorkspace(Options{}, ws)
	tbFailIf(t, !botClient.Policy().ScopedToken || botClient.SelfBotID() != "ops", "bot subprocess bypassed scoped token guard: policy=%+v bot=%q", botClient.Policy(), botClient.SelfBotID())
	tbMust(t, tbDrop1(botClient.DoJSON(context.Background(), http.MethodGet, "/api/status", nil)))
	if got, _ := lastAuth.Load().(string); got != "Bearer pbl_s_bot_subprocess" {
		t.Fatalf("bot subprocess leaked admin token: got %q", got)
	}

	// 5. Sub-task worker with PEBBLE_TASK_ID remains strictly scoped even if PEBBLE_STAGE_TERMINAL=1 is set.
	clearEnv()
	t.Setenv("PEBBLE_STAGE_TERMINAL", "1")
	t.Setenv("PEBBLE_TASK_ID", "tsk_worker_9")
	t.Setenv("PEBBLE_CONFIG", cfgPath)
	workerClient := NewClientFromWorkspace(Options{}, ws)
	tbFailIf(t, !workerClient.Policy().ScopedToken, "task worker bypassed scoped token guard: policy=%+v", workerClient.Policy())

	// 6. Ordinary bot workspace without Stage Terminal or sudo still discovers workspace scoped token.
	clearEnv()
	wsBotClient := NewClientFromWorkspace(Options{}, ws)
	tbFailIf(t, !wsBotClient.Policy().ScopedToken || wsBotClient.SelfBotID() != "ops", "workspace scoped bot discovery regressed: policy=%+v bot=%q", wsBotClient.Policy(), wsBotClient.SelfBotID())
}
