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

func TestWakeupMCPTools(t *testing.T) {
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
		case r.Method == http.MethodPost && r.URL.Path == "/api/wakeups":
			_, _ = w.Write([]byte(`{"wakeup":{"id":"wkp_1","targetKind":"bot","targetId":"ops","status":"pending","prompt":"check"},"firedImmediately":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/wakeups":
			_, _ = w.Write([]byte(`{"wakeups":[{"id":"wkp_1","targetKind":"bot","targetId":"ops","status":"pending","prompt":"check"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/wakeups/wkp_1":
			_, _ = w.Write([]byte(`{"ok":true,"id":"wkp_1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"wakeup_schedule","arguments":{"delaySec":60,"prompt":"check build"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"wakeup_list","arguments":{"status":"pending"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"wakeup_cancel","arguments":{"id":"wkp_1"}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetCore})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	byID, _ := responsesByID(t, out.String())
	listed := parseListedToolNames(t, byID["1"])
	assertToolSetEquals(t, listed, CoreToolNames())

	for _, id := range []string{"2", "3", "4"} {
		if strings.Contains(byID[id], `"isError":true`) {
			t.Fatalf("expected request %s to succeed, got: %s", id, byID[id])
		}
	}
	if !strings.Contains(byID["2"], "wkp_1") || !strings.Contains(byID["3"], "wkp_1") || !strings.Contains(byID["4"], "wkp_1") {
		t.Fatalf("unexpected wakeup MCP responses: 2=%s 3=%s 4=%s", byID["2"], byID["3"], byID["4"])
	}

	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 3 {
		t.Fatalf("expected 3 API requests, got %d: %+v", len(captured), captured)
	}
	var sawSchedule, sawList, sawCancel bool
	for _, req := range captured {
		switch {
		case req.method == http.MethodPost && req.path == "/api/wakeups" && req.body["targetId"] == "ops":
			sawSchedule = true
		case req.method == http.MethodGet && req.path == "/api/wakeups" && strings.Contains(req.query, "status=pending"):
			sawList = true
		case req.method == http.MethodDelete && req.path == "/api/wakeups/wkp_1":
			sawCancel = true
		}
	}
	if !sawSchedule || !sawList || !sawCancel {
		t.Fatalf("missing expected API requests: schedule=%v list=%v cancel=%v captured=%+v", sawSchedule, sawList, sawCancel, captured)
	}
}
