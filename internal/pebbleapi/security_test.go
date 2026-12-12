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
	if p.CanApproveTasks() {
		t.Fatal("expected ScopedToken policy without CoordinatorCanApprove to forbid task approval")
	}

	cfgPath := filepath.Join(t.TempDir(), "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"master-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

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

	cli := NewClient(Options{
		HubURL:     srv.URL,
		BotID:      "alpha",
		TaskID:     "task-42",
		Token:      ScopedTokenPrefix + "revoked",
		ConfigPath: cfgPath,
	})
	if !cli.Policy().ScopedToken {
		t.Fatal("expected Client Policy.ScopedToken to be true")
	}
	if _, err := cli.DoJSON(context.Background(), http.MethodGet, "/api/settings", nil); err == nil {
		t.Fatal("expected 401 error for revoked scoped token")
	}
	if attempts.Load() != 1 || sawMaster.Load() {
		t.Fatalf("scoped token client retried or fell back to master token: attempts=%d sawMaster=%v", attempts.Load(), sawMaster.Load())
	}

	if _, err := cli.MessageBot(context.Background(), BotMessageRequest{BotID: "target", Message: "hi"}); err != nil {
		t.Fatalf("MessageBot failed: %v", err)
	}
	if sawFromTaskID != "task-42" {
		t.Fatalf("fromTaskId = %q, want task-42", sawFromTaskID)
	}
}

func TestBotAndWorkerClientsNeverFallbackToMasterConfigToken(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"master-secret-xyz"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(dir, "workspaces", "alpha")
	if err := os.MkdirAll(filepath.Join(ws, ".pebble"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".pebble", "context.json"), []byte(`{"version":1,"hubUrl":"http://127.0.0.1:9999","botId":"alpha","configPath":"`+filepath.ToSlash(cfgPath)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(`{"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"pbl_s_bot_tok"}}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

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
	if cuOpts.Token != "" || cuOpts.ConfigPath != "" {
		t.Fatalf("computer_use inherited workspace credentials: %+v", cuOpts)
	}

	taskOpts := ResolveOptions(Options{TaskID: "tsk_1"}, ws)
	if taskOpts.Token != "" {
		t.Fatalf("task worker inherited workspace token: %+v", taskOpts)
	}

	var sawAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()

	botClient := NewClient(Options{
		HubURL:     srv.URL,
		BotID:      "alpha",
		ConfigPath: cfgPath,
	})
	if _, err := botClient.DoJSON(context.Background(), http.MethodGet, "/api/bots", nil); err == nil {
		t.Fatal("expected 401 for bot client without token")
	}
	if got, _ := sawAuth.Load().(string); got != "" {
		t.Fatalf("bot client fell back to master config token: got Authorization=%q", got)
	}
}
