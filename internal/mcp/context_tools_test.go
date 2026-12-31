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
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"compact_context","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"compact_context","arguments":{"topic":"Wave 1 complete","summary":"Implemented pebbleapi client and MCP tools.","keyFiles":["internal/pebbleapi/compaction.go"],"openTasks":["Run integration tests"],"timing":"on_cold"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"Legacy alias","summary":"Legacy checkpoint call.","defer":false}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"context_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"context_status","arguments":{"botId":"planner"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"expand_compact","arguments":{"blockId":"cmp_0001"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{"blockId":"cmp_0001","mode":"inline","offset":5,"limit":10,"maxChars":4000}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_sessions","arguments":{"limit":15}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"expand_compact","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"expand_compact","arguments":{"blockId":"cmp_0001","mode":"invalid"}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"compact_context","arguments":{"botId":"broken","topic":"t","summary":"s"}}}`,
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
	// Core toolset must expose compact_context + expand_compact and omit context_status.
	for _, n := range listed {
		if n == "context_status" {
			t.Fatalf("expected context_status to be omitted from Core toolset")
		}
	}

	for _, id := range []string{"2", "3", "4", "5", "6", "7", "8", "9"} {
		if strings.Contains(byID[id], `"isError":true`) {
			t.Fatalf("expected request %s to succeed, got: %s", id, byID[id])
		}
	}
	if !strings.Contains(byID["2"], "cmp_0001") {
		t.Fatalf("unexpected compact_context empty-args response: %s", byID["2"])
	}
	if !strings.Contains(byID["3"], "cmp_0001") {
		t.Fatalf("unexpected compact_context response: %s", byID["3"])
	}
	if !strings.Contains(byID["5"], "42000") || !strings.Contains(byID["5"], "cmp_0001") {
		t.Fatalf("unexpected context_status response: %s", byID["5"])
	}
	if !strings.Contains(byID["6"], "planner") {
		t.Fatalf("unexpected explicit botId context_status response: %s", byID["6"])
	}
	if !strings.Contains(byID["7"], ".pebble/expanded/cmp_0001.md") {
		t.Fatalf("unexpected default file expand_compact response: %s", byID["7"])
	}
	if !strings.Contains(byID["8"], "hello") {
		t.Fatalf("unexpected inline expand_compacted_block response: %s", byID["8"])
	}
	if !strings.Contains(byID["9"], "ses_1") {
		t.Fatalf("unexpected list_sessions response: %s", byID["9"])
	}

	// Verify validation and HTTP error handling.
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
	var sawCompactAutoDefault, sawCompactExplicitOnCold, sawLegacyDeferFalse, sawDefaultModeFile, sawInlineExpand, sawListSessions bool
	mu.Lock()
	for _, req := range captured {
		switch {
		case req.method == http.MethodPost && req.path == "/api/bots/ops/checkpoint":
			if req.body["timing"] == nil && req.body["defer"] == nil && req.body["topic"] == nil && req.body["summary"] == nil {
				sawCompactAutoDefault = true
			}
			if req.body["topic"] == "Wave 1 complete" && req.body["timing"] == "on_cold" {
				keyFiles, _ := req.body["keyFiles"].([]any)
				openTasks, _ := req.body["openTasks"].([]any)
				if len(keyFiles) == 1 && keyFiles[0] == "internal/pebbleapi/compaction.go" && len(openTasks) == 1 && openTasks[0] == "Run integration tests" {
					sawCompactExplicitOnCold = true
				}
			}
			if req.body["topic"] == "Legacy alias" {
				if def, ok := req.body["defer"].(bool); ok && !def {
					sawLegacyDeferFalse = true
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
			if !strings.Contains(req.query, "botId=") && strings.Contains(req.query, "callerBotId=ops") && strings.Contains(req.query, "limit=15") {
				sawListSessions = true
			}
		}
	}
	mu.Unlock()

	if !sawCompactAutoDefault {
		t.Fatalf("expected compact_context({}) to omit timing/defer so server applies 3-tier watermark default")
	}
	if !sawCompactExplicitOnCold {
		t.Fatalf("expected compact_context to forward explicit timing='on_cold' and keyFiles/openTasks")
	}
	if !sawLegacyDeferFalse {
		t.Fatalf("expected legacy checkpoint_session alias to respect explicit defer=false")
	}
	if !sawDefaultModeFile {
		t.Fatalf("expected expand_compact to default mode='file'")
	}
	if !sawInlineExpand {
		t.Fatalf("expected legacy expand_compacted_block alias to forward mode='inline', offset, limit, maxChars")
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
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"compact_context","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"t","summary":"s"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"context_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"expand_compact","arguments":{"blockId":"cmp_1"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"expand_compacted_block","arguments":{"blockId":"cmp_1"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_sessions","arguments":{}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetFull})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	assertToolSetEquals(t, parseListedToolNames(t, byID["1"]), ComputerUseToolNames())
	for _, id := range []string{"2", "3", "4", "5", "6", "7"} {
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

func TestMCPCompactContextStructuredFields(t *testing.T) {
	t.Parallel()

	// 1. Verify schema exposes optional goal, confirmedDecisions, activeErrors.
	defs := contextToolDefinitions()
	var props map[string]any
	for _, d := range defs {
		if d["name"] == "compact_context" {
			schema, _ := d["inputSchema"].(map[string]any)
			props, _ = schema["properties"].(map[string]any)
			break
		}
	}
	if props == nil {
		t.Fatal("compact_context definition or inputSchema.properties not found")
	}
	for _, field := range []string{"goal", "confirmedDecisions", "activeErrors"} {
		if _, ok := props[field]; !ok {
			t.Fatalf("expected compact_context schema to include %q property", field)
		}
	}
	if g, _ := props["goal"].(map[string]any); g["type"] != "string" {
		t.Fatalf("expected goal schema type 'string', got %v", g["type"])
	}
	for _, arrField := range []string{"confirmedDecisions", "activeErrors"} {
		spec, _ := props[arrField].(map[string]any)
		items, _ := spec["items"].(map[string]any)
		if spec["type"] != "array" || items["type"] != "string" {
			t.Fatalf("expected %q schema type array of string, got %+v", arrField, spec)
		}
	}

	// 2. Verify forwarding when provided and omission when absent.
	var mu sync.Mutex
	var bodies []map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/checkpoint" {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			bodies = append(bodies, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"blockId":"cmp_struct"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"compact_context","arguments":{"topic":"Structured","summary":"Done.","goal":"Populate compact columns","confirmedDecisions":["Keep client API unchanged"],"activeErrors":["none"]}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"checkpoint_session","arguments":{"topic":"Omitted","summary":"Plain."}}}`,
		"",
	}, "\n")
	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetCore})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	if strings.Contains(byID["1"], `"isError":true`) || strings.Contains(byID["2"], `"isError":true`) {
		t.Fatalf("expected both calls to succeed, got 1=%s 2=%s", byID["1"], byID["2"])
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("expected 2 checkpoint requests, got %d", len(bodies))
	}
	byTopic := make(map[string]map[string]any, len(bodies))
	for _, b := range bodies {
		if topic, ok := b["topic"].(string); ok {
			byTopic[topic] = b
		}
	}
	structured := byTopic["Structured"]
	if structured == nil {
		t.Fatalf("missing Structured request in %+v", bodies)
	}
	if structured["goal"] != "Populate compact columns" {
		t.Fatalf("expected goal forwarded, got %v", structured["goal"])
	}
	decs, _ := structured["confirmedDecisions"].([]any)
	errs, _ := structured["activeErrors"].([]any)
	if len(decs) != 1 || decs[0] != "Keep client API unchanged" {
		t.Fatalf("expected confirmedDecisions forwarded, got %v", structured["confirmedDecisions"])
	}
	if len(errs) != 1 || errs[0] != "none" {
		t.Fatalf("expected activeErrors forwarded, got %v", structured["activeErrors"])
	}
	omittedReq := byTopic["Omitted"]
	if omittedReq == nil {
		t.Fatalf("missing Omitted request in %+v", bodies)
	}
	for _, omitted := range []string{"goal", "confirmedDecisions", "activeErrors"} {
		if _, exists := omittedReq[omitted]; exists {
			t.Fatalf("expected %q omitted when caller did not provide it, got %+v", omitted, omittedReq)
		}
	}
}

func TestCompactContextSchemaWarnsAgainstLowContextHotRotation(t *testing.T) {
	t.Parallel()
	var desc, timingDesc string
	for _, def := range contextToolDefinitions() {
		if def["name"] != "compact_context" {
			continue
		}
		desc, _ = def["description"].(string)
		schema, _ := def["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		timing, _ := props["timing"].(map[string]any)
		timingDesc, _ = timing["description"].(string)
	}
	if !strings.Contains(desc, ">=65%") || !strings.Contains(desc, "<65%") || !strings.Contains(desc, "on_cold") || !strings.Contains(desc, "after_turn") {
		t.Fatalf("compact_context description must document 3-tier default (<65%% on_cold, >=65%% after_turn), got %q", desc)
	}
	if !strings.Contains(timingDesc, ">=65%") || !strings.Contains(timingDesc, "<65%") || !strings.Contains(timingDesc, "on_cold") || !strings.Contains(timingDesc, "after_turn") {
		t.Fatalf("compact_context timing description must specify <65%% on_cold vs >=65%% after_turn guidance, got %q", timingDesc)
	}
}
