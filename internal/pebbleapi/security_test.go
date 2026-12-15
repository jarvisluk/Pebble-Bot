package pebbleapi

import (
	"context"
	"encoding/json"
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
