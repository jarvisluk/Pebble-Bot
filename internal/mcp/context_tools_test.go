package mcp

import (
	"bot-hub/internal/pebbleapi"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestMCPContextToolsEndToEnd(t *testing.T) {
	t.Parallel()

	type capturedReq struct {
		method string
		path   string
		query  string
		body   map[string]any
	}
	var mu sync.Mutex
	var captured []capturedReq
	record := func(r *http.Request, body map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		captured = append(captured, capturedReq{
			method: r.Method,
			path:   r.URL.Path,
			query:  r.URL.RawQuery,
			body:   body,
		})
	}

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/checkpoint":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			record(r, body)
			_, _ = w.Write([]byte(`{"ok":true,"blockId":"cmp_0001","deferred":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/ops/context-status":
			record(r, nil)
			_, _ = w.Write([]byte(`{"botId":"ops","tokens":42000,"softThreshold":80000,"hardThreshold":120000,"blocks":[{"blockId":"cmp_0001","topic":"Wave 1","tier":"L1","msgCount":14}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/planner/context-status":
			record(r, nil)
			_, _ = w.Write([]byte(`{"botId":"planner","tokens":1200,"blocks":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/compaction-blocks/cmp_0001/expand":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			record(r, body)
			if body["mode"] == "inline" {
				_, _ = w.Write([]byte(`{"blockId":"cmp_0001","mode":"inline","messages":[{"role":"user","text":"hello"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"blockId":"cmp_0001","mode":"file","path":".pebble/expanded/cmp_0001.md","lineCount":84}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessions":
			record(r, nil)
			_, _ = w.Write([]byte(`{"sessions":[{"id":"ses_1","status":"active"},{"id":"ses_0","status":"archived"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/ops/compaction-blocks":
			record(r, nil)
			_, _ = w.Write([]byte(`{"blocks":[{"blockId":"cmp_0001","active":true}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/broken/checkpoint":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"compaction storage unavailable"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"Wave 1 complete","summary":"Implemented pebbleapi client and MCP tools.","keyFiles":["internal/pebbleapi/compaction.go"],"openTasks":["Run integration tests"]}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"Immediate rollover","summary":"Force immediate checkpoint.","defer":false}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"context_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"context_status","arguments":{"botId":"planner"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{"blockId":"cmp_0001"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{"blockId":"cmp_0001","mode":"inline","offset":5,"limit":10,"maxChars":4000}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"list_sessions","arguments":{"limit":15}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"missing summary"}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{"blockId":"cmp_0001","mode":"invalid"}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"botId":"broken","topic":"t","summary":"s"}}}`,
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

	for _, id := range []string{"2", "3", "4", "5", "6", "7", "8"} {
		if strings.Contains(byID[id], `"isError":true`) {
			t.Fatalf("expected request %s to succeed, got: %s", id, byID[id])
		}
	}
	if !strings.Contains(byID["2"], "cmp_0001") {
		t.Fatalf("unexpected checkpoint_session response: %s", byID["2"])
	}
	if !strings.Contains(byID["4"], "42000") || !strings.Contains(byID["4"], "cmp_0001") {
		t.Fatalf("unexpected context_status response: %s", byID["4"])
	}
	if !strings.Contains(byID["5"], "planner") {
		t.Fatalf("unexpected explicit botId context_status response: %s", byID["5"])
	}
	if !strings.Contains(byID["6"], ".pebble/expanded/cmp_0001.md") {
		t.Fatalf("unexpected default file expand response: %s", byID["6"])
	}
	if !strings.Contains(byID["7"], "hello") {
		t.Fatalf("unexpected inline expand response: %s", byID["7"])
	}
	if !strings.Contains(byID["8"], "ses_1") {
		t.Fatalf("unexpected list_sessions response: %s", byID["8"])
	}

	// Verify validation and HTTP error handling.
	if !strings.Contains(byID["9"], `"isError":true`) || !strings.Contains(byID["9"], "summary is required") {
		t.Fatalf("expected missing summary error, got: %s", byID["9"])
	}
	if !strings.Contains(byID["10"], `"isError":true`) || !strings.Contains(byID["10"], "blockId is required") {
		t.Fatalf("expected missing blockId error, got: %s", byID["10"])
	}
	if !strings.Contains(byID["11"], `"isError":true`) || !strings.Contains(byID["11"], "mode must be 'file' or 'inline'") {
		t.Fatalf("expected invalid mode error, got: %s", byID["11"])
	}
	if !strings.Contains(byID["12"], `"isError":true`) || !strings.Contains(byID["12"], "compaction storage unavailable") {
		t.Fatalf("expected HTTP 500 error propagation, got: %s", byID["12"])
	}

	// Verify exact HTTP requests recorded by mock server.
	var sawDefaultDefer, sawExplicitDeferFalse, sawDefaultModeFile, sawInlineExpand, sawListSessions bool
	mu.Lock()
	for _, req := range captured {
		switch {
		case req.method == http.MethodPost && req.path == "/api/bots/ops/checkpoint":
			if req.body["topic"] == "Wave 1 complete" {
				if def, ok := req.body["defer"].(bool); ok && def {
					keyFiles, _ := req.body["keyFiles"].([]any)
					openTasks, _ := req.body["openTasks"].([]any)
					if len(keyFiles) == 1 && keyFiles[0] == "internal/pebbleapi/compaction.go" && len(openTasks) == 1 && openTasks[0] == "Run integration tests" {
						sawDefaultDefer = true
					}
				}
			}
			if req.body["topic"] == "Immediate rollover" {
				if def, ok := req.body["defer"].(bool); ok && !def {
					sawExplicitDeferFalse = true
				}
			}
		case req.method == http.MethodPost && req.path == "/api/bots/ops/compaction-blocks/cmp_0001/expand":
			if req.body["mode"] == "file" && req.body["offset"] == nil && req.body["limit"] == nil {
				sawDefaultModeFile = true
			}
			if req.body["mode"] == "inline" && req.body["offset"] == float64(5) && req.body["limit"] == float64(10) && req.body["maxChars"] == float64(4000) {
				sawInlineExpand = true
			}
		case req.method == http.MethodGet && req.path == "/api/sessions":
			if strings.Contains(req.query, "botId=ops") && strings.Contains(req.query, "callerBotId=ops") && strings.Contains(req.query, "limit=15") {
				sawListSessions = true
			}
		}
	}
	mu.Unlock()

	if !sawDefaultDefer {
		t.Fatalf("expected checkpoint_session to default defer=true and forward keyFiles/openTasks")
	}
	if !sawExplicitDeferFalse {
		t.Fatalf("expected checkpoint_session to respect explicit defer=false")
	}
	if !sawDefaultModeFile {
		t.Fatalf("expected expand_compacted_block to default mode='file'")
	}
	if !sawInlineExpand {
		t.Fatalf("expected expand_compacted_block to forward mode='inline', offset, limit, maxChars")
	}
	if !sawListSessions {
		t.Fatalf("expected list_sessions to pass botId, callerBotId, and limit query params")
	}

	// Verify ListCompactionBlocks on pebbleapi.Client directly.
	client := pebbleapi.NewClient(pebbleapi.Options{HubURL: api.URL, BotID: "ops"})
	blocksBody, err := client.ListCompactionBlocks(context.Background(), "", true, 25)
	if err != nil {
		t.Fatalf("ListCompactionBlocks: %v", err)
	}
	if !strings.Contains(string(blocksBody), "cmp_0001") {
		t.Fatalf("unexpected ListCompactionBlocks body: %s", string(blocksBody))
	}
	mu.Lock()
	var sawListBlocks bool
	for _, req := range captured {
		if req.method == http.MethodGet && req.path == "/api/bots/ops/compaction-blocks" && strings.Contains(req.query, "activeOnly=true") && strings.Contains(req.query, "limit=25") {
			sawListBlocks = true
		}
	}
	mu.Unlock()
	if !sawListBlocks {
		t.Fatalf("expected ListCompactionBlocks to send activeOnly=true&limit=25")
	}
}

func TestMCPContextToolsComputerUseBlocked(t *testing.T) {
	t.Setenv("PEBBLE_MCP_ROLE", pebbleapi.RoleComputerUse)

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"t","summary":"s"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"context_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{"blockId":"cmp_1"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_sessions","arguments":{}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetFull})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	assertToolSetEquals(t, parseListedToolNames(t, byID["1"]), ComputerUseToolNames())
	for _, id := range []string{"2", "3", "4", "5"} {
		if !strings.Contains(byID[id], `"isError":true`) || !strings.Contains(byID[id], "computer-use worker") {
			t.Fatalf("expected computer-use worker to block call %s, got: %s", id, byID[id])
		}
	}
}

func BenchmarkMCPContextToolsCall(b *testing.B) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/checkpoint":
			_, _ = w.Write([]byte(`{"ok":true,"blockId":"cmp_0001","deferred":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/ops/context-status":
			_, _ = w.Write([]byte(`{"botId":"ops","tokens":12000,"blocks":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/compaction-blocks/cmp_0001/expand":
			_, _ = w.Write([]byte(`{"blockId":"cmp_0001","mode":"file","path":".pebble/expanded/cmp_0001.md"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessions":
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetCore})
	payload := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"bench","summary":"bench summary"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"context_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{"blockId":"cmp_0001"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_sessions","arguments":{"limit":5}}}`,
		"",
	}, "\n")

	ctx := context.Background()
	var out bytes.Buffer
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out.Reset()
		if err := srv.ServeStdio(ctx, strings.NewReader(payload), &out); err != nil {
			b.Fatalf("ServeStdio: %v", err)
		}
	}
}
