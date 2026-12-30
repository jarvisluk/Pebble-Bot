package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPTaskSpawnSchemaAndAllowNonWakePassthrough(t *testing.T) {
	t.Parallel()
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/bots/dev/tasks" {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"tsk_1","botId":"dev","status":"queued","delivery":"silent"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	// Verify tool schema describes default 'wake' (not 'receipt') and exposes allowNonWake.
	defs := toolDefinitions()
	var taskSpawnProps map[string]any
	for _, d := range defs {
		if d["name"] == "task_spawn" {
			schema, _ := d["inputSchema"].(map[string]any)
			taskSpawnProps, _ = schema["properties"].(map[string]any)
			break
		}
	}
	if taskSpawnProps == nil {
		t.Fatal("task_spawn tool definition not found")
	}
	delivProp, _ := taskSpawnProps["delivery"].(map[string]any)
	delivDesc, _ := delivProp["description"].(string)
	if !strings.Contains(delivDesc, "default 'wake'") || strings.Contains(delivDesc, "default 'receipt'") {
		t.Fatalf("expected task_spawn delivery description to advertise default 'wake', got %q", delivDesc)
	}
	if _, ok := taskSpawnProps["allowNonWake"]; !ok {
		t.Fatalf("expected task_spawn schema to expose allowNonWake property, got %#v", taskSpawnProps)
	}

	// Verify tools/call forwards allowNonWake=true to Hub API.
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"audit","workdir":"/tmp/repo","isolation":"worktree","delivery":"silent","allowNonWake":true}}}`,
		"",
	}, "\n")
	var out bytes.Buffer
	s := NewServer(srv.URL, "dev")
	if err := s.ServeStdio(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if gotBody["delivery"] != "silent" || gotBody["allowNonWake"] != true {
		t.Fatalf("expected delivery=silent and allowNonWake=true in SpawnTask payload, got %#v", gotBody)
	}
}
