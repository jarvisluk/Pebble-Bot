package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCLITaskSpawnAllowNonWakeFlag(t *testing.T) {
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/tasks" {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"tsk_cli_1","botId":"assistant","status":"queued","delivery":"silent"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	ws := t.TempDir()
	ocDoc := map[string]any{
		"mcp": map[string]any{
			"servers": map[string]any{
				"pebble": map[string]any{
					"type":        "local",
					"command":     []string{"/usr/local/bin/pebble", "mcp", "--hub-url", api.URL, "--bot-id", "assistant"},
					"environment": map[string]string{"PEBBLE_API_TOKEN": "tok-cli"},
				},
			},
		},
	}
	ocBytes, _ := json.Marshal(ocDoc)
	tbMust(t, os.WriteFile(filepath.Join(ws, "opencode.json"), ocBytes, 0o600))

	var out, errBuf bytes.Buffer
	code := runCommand(context.Background(), []string{
		"task", "spawn",
		"--title", "Silent override test",
		"--workdir", ws,
		"--delivery", "silent",
		"--allow-non-wake",
		"--prompt", "run audit",
	}, ws, &out, &errBuf)
	if code != 0 {
		t.Fatalf("task spawn failed: code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if gotBody["delivery"] != "silent" || gotBody["allowNonWake"] != true {
		t.Fatalf("expected delivery=silent and allowNonWake=true, got %#v", gotBody)
	}
}
