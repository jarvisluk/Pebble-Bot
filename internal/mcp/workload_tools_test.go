package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestWorkloadMCPTools(t *testing.T) {
	t.Parallel()
	type capturedReq struct {
		method, path, query string
		body                map[string]any
	}
	var mu sync.Mutex
	var captured []capturedReq

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		mu.Lock()
		captured = append(captured, capturedReq{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/workloads/claim":
			_, _ = w.Write([]byte(`{"key":"live-rec","botId":"ops","ownerHostId":"host-a","status":"active"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/workloads/heartbeat":
			_, _ = w.Write([]byte(`{"key":"live-rec","botId":"ops","ownerHostId":"host-a","status":"active","summary":"running"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/workloads":
			_, _ = w.Write([]byte(`{"workloads":[{"key":"live-rec","botId":"ops","ownerHostId":"host-a","status":"active"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/workloads/release":
			_, _ = w.Write([]byte(`{"ok":true,"key":"live-rec"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workload_claim","arguments":{"key":"live-rec","pid":4321,"ttlSec":300,"summary":"recording"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"workload_heartbeat","arguments":{"key":"live-rec","ttlSec":600,"summary":"running"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"workload_list","arguments":{"botId":"ops"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"workload_release","arguments":{"key":"live-rec"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"workload_claim","arguments":{}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetFull})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	byID, _ := responsesByID(t, out.String())
	listed := parseListedToolNames(t, byID["1"])
	for _, want := range []string{"workload_list", "workload_claim", "workload_heartbeat", "workload_release"} {
		found := false
		for _, got := range listed {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected %q in full toolset, got %v", want, listed)
		}
	}
	for _, id := range []string{"2", "3", "4", "5"} {
		if strings.Contains(byID[id], `"isError":true`) {
			t.Fatalf("expected request %s to succeed, got: %s", id, byID[id])
		}
		if !strings.Contains(byID[id], "live-rec") {
			t.Fatalf("expected live-rec in response %s, got: %s", id, byID[id])
		}
	}
	if !strings.Contains(byID["6"], `"isError":true`) || !strings.Contains(byID["6"], "key is required") {
		t.Fatalf("expected validation error for empty key, got: %s", byID["6"])
	}

	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 4 {
		t.Fatalf("expected 4 API requests, got %d: %+v", len(captured), captured)
	}
	var sawClaim, sawHB, sawList, sawRelease bool
	for _, req := range captured {
		switch {
		case req.method == http.MethodPost && req.path == "/api/workloads/claim" && req.body["key"] == "live-rec" && req.body["botId"] == "ops":
			sawClaim = true
		case req.method == http.MethodPost && req.path == "/api/workloads/heartbeat" && req.body["key"] == "live-rec" && req.body["botId"] == "ops":
			sawHB = true
		case req.method == http.MethodGet && req.path == "/api/workloads" && strings.Contains(req.query, "botId=ops"):
			sawList = true
		case req.method == http.MethodPost && req.path == "/api/workloads/release" && req.body["key"] == "live-rec" && req.body["botId"] == "ops":
			sawRelease = true
		}
	}
	if !sawClaim || !sawHB || !sawList || !sawRelease {
		t.Fatalf("missing expected API calls: claim=%v hb=%v list=%v release=%v captured=%+v", sawClaim, sawHB, sawList, sawRelease, captured)
	}
}
