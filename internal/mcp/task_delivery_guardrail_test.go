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

	// Verify tool schemas describe default 'wake' (not 'receipt'), anti-drop real task dispatch,
	// dependsOn relay, and default land-to-main + worktree cleanup guidance.
	defs := toolDefinitions()
	defsByName := map[string]map[string]any{}
	for _, d := range defs {
		if name, ok := d["name"].(string); ok {
			defsByName[name] = d
		}
	}
	taskSpawnDef := defsByName["task_spawn"]
	if taskSpawnDef == nil {
		t.Fatal("task_spawn tool definition not found")
	}
	taskSpawnDesc, _ := taskSpawnDef["description"].(string)
	for _, want := range []string{
		"1 feature/fix = 1 task (no layer split)",
		">=3 parallel -> ripple_start",
		"spawn parallel tasks now (not memo/verbal Waves)",
		"chain via dependsOn",
		"return task IDs",
		"Land to main+cleanup via task_diff/task_land",
	} {
		if !strings.Contains(taskSpawnDesc, want) {
			t.Fatalf("task_spawn description missing %q: %q", want, taskSpawnDesc)
		}
	}
	schema, _ := taskSpawnDef["inputSchema"].(map[string]any)
	taskSpawnProps, _ := schema["properties"].(map[string]any)
	delivProp, _ := taskSpawnProps["delivery"].(map[string]any)
	delivDesc, _ := delivProp["description"].(string)
	if !strings.Contains(delivDesc, "default 'wake'") || strings.Contains(delivDesc, "default 'receipt'") {
		t.Fatalf("expected task_spawn delivery description to advertise default 'wake', got %q", delivDesc)
	}
	if _, ok := taskSpawnProps["allowNonWake"]; !ok {
		t.Fatalf("expected task_spawn schema to expose allowNonWake property, got %#v", taskSpawnProps)
	}
	dependsProp, _ := taskSpawnProps["dependsOn"].(map[string]any)
	dependsDesc, _ := dependsProp["description"].(string)
	if !strings.Contains(dependsDesc, "auto-relay") || !strings.Contains(dependsDesc, "verbal Waves") {
		t.Fatalf("expected task_spawn dependsOn description to explain automatic relay vs verbal Waves, got %q", dependsDesc)
	}
	taskLandDesc, _ := defsByName["task_land"]["description"].(string)
	if !strings.Contains(taskLandDesc, "landToMain=true and removeWorktree=true") {
		t.Fatalf("expected task_land description to guide default landToMain=true and removeWorktree=true, got %q", taskLandDesc)
	}
	rippleStartDesc, _ := defsByName["ripple_start"]["description"].(string)
	for _, want := range []string{
		"landToMain=true",
		">=3 parallel independent/epic tasks",
		"keep 1 feature in 1 task_spawn",
	} {
		if !strings.Contains(rippleStartDesc, want) {
			t.Fatalf("expected ripple_start description to contain %q, got %q", want, rippleStartDesc)
		}
	}
	rippleAddDesc, _ := defsByName["ripple_add"]["description"].(string)
	if !strings.Contains(rippleAddDesc, "avoid splitting 1 normal feature by client/layer") {
		t.Fatalf("expected ripple_add description to include min-granularity guard, got %q", rippleAddDesc)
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
