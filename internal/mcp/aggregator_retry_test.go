package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAggregatorRecordsFailureReasonAndRetriesInSameSession(t *testing.T) {
	t.Parallel()
	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		id := req["id"]
		w.Header().Set("Content-Type", "application/json")
		switch method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  map[string]any{"protocolVersion": "2024-11-05"},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if listCalls.Add(1) == 1 {
				http.Error(w, "upstream backend warming up", http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": "echo", "description": "Echo text", "inputSchema": map[string]any{"type": "object"}},
					},
				},
			})
		case "tools/call":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": "pong-ok"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var clockMu sync.Mutex
	curTime := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	agg := NewAggregator(map[string]HostMCPServerConfig{
		"flaky": {URL: srv.URL},
	}, NewDefaultAllowAggregatorPolicy(nil, nil))
	if agg == nil {
		t.Fatal("expected non-nil Aggregator")
	}
	defer agg.Close()
	agg.retryBaseDelay = 5 * time.Second
	agg.retryMaxDelay = 30 * time.Second
	agg.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}

	ctx := context.Background()
	// 1. First ListTools fails: must record visible error status instead of silent 0 tools.
	tools1 := agg.ListTools(ctx)
	if len(tools1) != 0 {
		t.Fatalf("expected 0 tools on first failure, got %d", len(tools1))
	}
	failed := agg.FailedServers()
	if len(failed) != 1 || failed[0].ServerID != "flaky" || failed[0].State != "error" || !strings.Contains(failed[0].Error, "503") {
		t.Fatalf("expected visible failure status for flaky server, got %+v", failed)
	}
	// Calling the tool during cooldown reports the real discovery failure reason.
	errText, isErr := agg.CallTool(ctx, "ext__flaky__echo", json.RawMessage(`{}`))
	if !isErr || !strings.Contains(errText, "failed tool discovery") || !strings.Contains(errText, "503") {
		t.Fatalf("expected failure reason in CallTool error, got isErr=%v text=%q", isErr, errText)
	}
	// Verify discover_tools surfaces externalServerErrors.
	mcpSrv := NewServer("", "")
	mcpSrv.aggregator = agg
	discOut, discErr := mcpSrv.handleDiscoverTools(ctx, json.RawMessage(`{"query":"echo"}`))
	if discErr || !strings.Contains(discOut, `"externalServerErrors"`) || !strings.Contains(discOut, `"flaky"`) {
		t.Fatalf("expected discover_tools to report externalServerErrors, got isErr=%v out=%s", discErr, discOut)
	}

	// 2. Advance clock past retry window: same session retries and recovers!
	clockMu.Lock()
	curTime = curTime.Add(6 * time.Second)
	clockMu.Unlock()

	tools2 := agg.ListTools(ctx)
	if len(tools2) != 1 {
		t.Fatalf("expected 1 recovered tool after retry, got %d (statuses=%+v)", len(tools2), agg.ServerStatuses())
	}
	if len(agg.FailedServers()) != 0 {
		t.Fatalf("expected 0 failed servers after recovery, got %+v", agg.FailedServers())
	}
	out, isErr := agg.CallTool(ctx, "ext__flaky__echo", json.RawMessage(`{}`))
	if isErr || out != "pong-ok" {
		t.Fatalf("expected CallTool to succeed after recovery, got isErr=%v out=%q", isErr, out)
	}
}
