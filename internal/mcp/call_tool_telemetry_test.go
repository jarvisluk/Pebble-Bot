package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"bot-hub/internal/pebbleapi"
)

func TestCallToolProxyReportsStructuredTelemetry(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var got []pebbleapi.ToolTelemetryEvent
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/mcp/tool-event" {
			var ev pebbleapi.ToolTelemetryEvent
			if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			got = append(got, ev)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "forge", Toolset: ToolsetSlim})
	srv.toolHandler = func(_ context.Context, name string, _ json.RawMessage) (string, bool) {
		if name == "ripple_start" {
			return `{"code":"coordinator_only","error":"creating ripples is restricted to coordinator"}`, true
		}
		return `{"ok":true}`, false
	}

	if _, isErr := srv.handleCallToolProxy(context.Background(), json.RawMessage(`{"name":"list_bots","arguments":{}}`)); isErr {
		t.Fatal("expected list_bots proxy call to succeed")
	}
	if _, isErr := srv.handleCallToolProxy(context.Background(), json.RawMessage(`{"name":"ripple_start","arguments":{"goal":"x"}}`)); !isErr {
		t.Fatal("expected ripple_start proxy call to fail")
	}
	if _, isErr := srv.handleCallToolProxy(context.Background(), json.RawMessage(`{"name":"no_such_tool","arguments":{}}`)); !isErr {
		t.Fatal("expected unknown tool proxy call to fail")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("expected 3 telemetry events, got %d: %+v", len(got), got)
	}
	if got[0].Tool != "call_tool" || got[0].TargetTool != "list_bots" || got[0].IsError {
		t.Fatalf("unexpected success event: %+v", got[0])
	}
	if got[1].TargetTool != "ripple_start" || !got[1].IsError || got[1].ErrorCode != "coordinator_only" {
		t.Fatalf("unexpected coordinator_only error event: %+v", got[1])
	}
	if got[2].TargetTool != "no_such_tool" || !got[2].IsError || got[2].ErrorBrief == "" {
		t.Fatalf("unexpected unknown tool error event: %+v", got[2])
	}
}
