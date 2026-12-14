package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/protocol"
)

func responsesByID(t *testing.T, raw string) (map[string]string, []string) {
	t.Helper()
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return map[string]string{}, nil
	}
	byID := make(map[string]string)
	var nullLines []string
	for _, line := range strings.Split(trimmed, "\n") {
		var env struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			t.Fatalf("invalid JSON-RPC response line: %v\nline=%s", err, line)
		}
		id := strings.TrimSpace(string(env.ID))
		if id == "" || id == "null" {
			nullLines = append(nullLines, line)
			continue
		}
		if _, dup := byID[id]; dup {
			t.Fatalf("duplicate JSON-RPC response for id=%s:\n%s", id, raw)
		}
		byID[id] = line
	}
	return byID, nullLines
}

func parseListedToolNames(t *testing.T, line string) []string {
	t.Helper()
	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &listResp); err != nil {
		t.Fatalf("parse tools/list: %v\nline=%s", err, line)
	}
	names := make([]string, 0, len(listResp.Result.Tools))
	for _, tool := range listResp.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func assertToolSetEquals(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("expected %d tools (%v), got %d (%v)", len(want), want, len(got), got)
	}
	wantSet := make(map[string]bool, len(want))
	for _, n := range want {
		wantSet[n] = true
	}
	for _, n := range got {
		if !wantSet[n] {
			t.Fatalf("unexpected tool %q in %v (want %v)", n, got, want)
		}
	}
}

func TestMCPStdioCoreToolsetAndHiddenCallCompat(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/researcher/message":
			_, _ = w.Write([]byte(`{"botId":"researcher","sessionId":"ses_r","text":"done"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/nodes/_default/call":
			_, _ = w.Write([]byte(`{"callId":"1","nodeId":"macbook","ok":true,"exitCode":0,"output":"compat-exec"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/tasks":
			_, _ = w.Write([]byte(`{"id":"tsk_compat","botId":"assistant","kind":"worker","status":"queued"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"researcher","message":"hi"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"node_exec","arguments":{"command":"uname"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"check repo"}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}

	byID, _ := responsesByID(t, out.String())
	if len(byID) != 5 {
		t.Fatalf("expected 5 JSON-RPC responses, got %d:\n%s", len(byID), out.String())
	}
	if !strings.Contains(byID["1"], `"name":"pebble"`) {
		t.Fatalf("expected serverInfo.name=pebble in initialize response:\n%s", byID["1"])
	}

	got := parseListedToolNames(t, byID["2"])
	assertToolSetEquals(t, got, CoreToolNames())

	if !strings.Contains(byID["3"], "Reply from bot:researcher") {
		t.Fatalf("expected message_bot reply, got %s", byID["3"])
	}
	if !strings.Contains(byID["4"], "compat-exec") || strings.Contains(byID["4"], `"isError":true`) {
		t.Fatalf("expected hidden node_exec callable in core mode, got %s", byID["4"])
	}
	if !strings.Contains(byID["5"], "tsk_compat") || strings.Contains(byID["5"], `"isError":true`) {
		t.Fatalf("expected hidden task_spawn callable in core mode, got %s", byID["5"])
	}
}

func TestMCPFullToolsetEnvAndOption(t *testing.T) {
	listReq := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}` + "\n"

	t.Setenv("PEBBLE_MCP_TOOLSET", "full")
	var outEnv bytes.Buffer
	if err := NewServer("http://127.0.0.1:1", "assistant").ServeStdio(context.Background(), strings.NewReader(listReq), &outEnv); err != nil {
		t.Fatal(err)
	}
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outEnv.String())), FullToolNames())

	var outOverride bytes.Buffer
	srvCore := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "assistant", Toolset: ToolsetCore})
	if err := srvCore.ServeStdio(context.Background(), strings.NewReader(listReq), &outOverride); err != nil {
		t.Fatal(err)
	}
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outOverride.String())), CoreToolNames())

	t.Setenv("PEBBLE_MCP_TOOLSET", "")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	var outFullApprove bytes.Buffer
	srvFull := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "assistant", Toolset: "FULL"})
	if err := srvFull.ServeStdio(context.Background(), strings.NewReader(listReq), &outFullApprove); err != nil {
		t.Fatal(err)
	}
	want19 := append(FullToolNames(), "task_approve")
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outFullApprove.String())), want19)

	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	var outEmptyBot bytes.Buffer
	srvEmptyBot := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", Toolset: ToolsetFull})
	if err := srvEmptyBot.ServeStdio(context.Background(), strings.NewReader(listReq), &outEmptyBot); err != nil {
		t.Fatal(err)
	}
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outEmptyBot.String())), FullToolNames())

	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	var outCU bytes.Buffer
	srvCU := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "assistant", Toolset: ToolsetFull})
	if err := srvCU.ServeStdio(context.Background(), strings.NewReader(listReq), &outCU); err != nil {
		t.Fatal(err)
	}
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outCU.String())), ComputerUseToolNames())
}

func TestMCPWorkspaceContextDiscovery(t *testing.T) {
	var gotAuth, gotPath string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/bots/ws-bot/outbound" {
			_, _ = w.Write([]byte(`{"id":"msg_ws","media":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	wsDir := t.TempDir()
	ctxDir := filepath.Join(wsDir, ".pebble")
	if err := os.MkdirAll(ctxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctxJSON, err := json.Marshal(map[string]any{
		"version":    1,
		"hubUrl":     api.URL,
		"botId":      "ws-bot",
		"configPath": filepath.Join(wsDir, "bots.json"),
		"apiToken":   "ws-secret-tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ctxDir, "context.json"), ctxJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	t.Setenv("PEBBLE_CONFIG", "")
	t.Setenv("BOT_HUB_CONFIG", "")

	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"hello from workspace"}}}` + "\n"
	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{Cwd: wsDir})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if !strings.Contains(out.String(), "Message sent to user (id=msg_ws, attachments=0)") {
		t.Fatalf("expected send_message via .pebble/context.json to succeed, got:\n%s", out.String())
	}
	if gotAuth != "Bearer ws-secret-tok" || gotPath != "/api/bots/ws-bot/outbound" {
		t.Fatalf("unexpected request from workspace context: auth=%q path=%q", gotAuth, gotPath)
	}
}

func TestMCPRecallSessionTool(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/sessions/previous" {
			if r.URL.Query().Get("callerBotId") != "assistant" || r.URL.Query().Get("botId") != "assistant" || r.URL.Query().Get("tail") != "5" {
				http.Error(w, `{"error":"bad recall_session query"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"session":{"sessionId":"ses_prev"},"messages":[{"id":"m1","text":"old context"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"recall_session","arguments":{"tail":5}}}` + "\n"

	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if !strings.Contains(out.String(), "old context") {
		t.Fatalf("unexpected recall_session output:\n%s", out.String())
	}
}

func TestMCPSearchHistoryTool(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/assistant/history":
			q := r.URL.Query()
			if q.Get("query") != "cache ttl" || q.Get("callerBotId") != "assistant" || q.Get("limit") != "5" || q.Get("sessionId") != "ses_1" {
				http.Error(w, `{"error":"bad bot history query"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"query":"cache ttl","total":1,"returned":1,"hits":[{"messageId":"m1","sessionId":"ses_1","excerpt":"discussed cache ttl"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/history":
			q := r.URL.Query()
			if q.Get("botId") != "*" || q.Get("query") != "deploy" || q.Get("callerBotId") != "assistant" {
				http.Error(w, `{"error":"bad wildcard history query"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"query":"deploy","total":1,"returned":1,"hits":[{"messageId":"m2","sessionId":"ses_2","botId":"ops","excerpt":"deploy done"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_history","arguments":{"query":"cache ttl","limit":5,"sessionId":"ses_1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_history","arguments":{"query":"deploy","botId":"*"}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	if len(byID) != 2 {
		t.Fatalf("expected 2 responses, got %d:\n%s", len(byID), out.String())
	}
	if !strings.Contains(byID["1"], "discussed cache ttl") {
		t.Fatalf("unexpected bot search_history output:\n%s", byID["1"])
	}
	if !strings.Contains(byID["2"], "deploy done") {
		t.Fatalf("unexpected wildcard search_history output:\n%s", byID["2"])
	}
}

func TestMCPNodeToolsAndTokenRotation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"tok-v2"},"bots":[{"id":"assistant"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var authCalls atomic.Int32
	var takeoverMu sync.Mutex
	var gotTakeover map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-v2" {
			authCalls.Add(1)
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/nodes/_default/call":
			var body struct {
				Action string `json:"action"`
				BotID  string `json:"botId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch body.Action {
			case "exec":
				_, _ = w.Write([]byte(`{"callId":"1","nodeId":"macbook","ok":true,"exitCode":0,"output":"ok-exec"}`))
			case "file_read":
				_, _ = w.Write([]byte(`{"callId":"2","nodeId":"macbook","ok":true,"output":"file-body"}`))
			default:
				http.NotFound(w, r)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/request":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			takeoverMu.Lock()
			gotTakeover = body
			takeoverMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"note":"Human completed QR login"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	t.Setenv("PEBBLE_API_TOKEN", "tok-v1")
	t.Setenv("PEBBLE_TASK_ID", "tsk_desk")
	t.Setenv("PEBBLE_DEVICE_ID", "mac-mini")

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ServeStdio(context.Background(), inR, outW)
		_ = outW.Close()
	}()
	br := bufio.NewReader(outR)
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"node_exec","arguments":{"command":"uname"}}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	line1, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read first response: %v", err)
	}
	if _, err := io.WriteString(inW, strings.Join([]string{
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"node_file","arguments":{"op":"read","path":"~/a.txt"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"request_takeover","arguments":{"reason":"Please scan QR login"}}}`,
		"",
	}, "\n")); err != nil {
		t.Fatal(err)
	}
	_ = inW.Close()
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read remaining responses: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	allOut := line1 + string(rest)
	byID, _ := responsesByID(t, allOut)
	if len(byID) != 3 {
		t.Fatalf("expected 3 responses, got %d:\n%s", len(byID), allOut)
	}
	if authCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 401 retry before caching fresh token, got %d", authCalls.Load())
	}
	if !strings.Contains(byID["1"], "ok-exec") ||
		!strings.Contains(byID["2"], "file-body") || !strings.Contains(byID["3"], "Human completed QR login") {
		t.Fatalf("unexpected node/takeover tool outputs:\n%s", allOut)
	}
	takeoverMu.Lock()
	defer takeoverMu.Unlock()
	if gotTakeover["taskId"] != "tsk_desk" || gotTakeover["deviceId"] != "mac-mini" {
		t.Fatalf("expected takeover to propagate taskId and deviceId, got %#v", gotTakeover)
	}
}

func TestMCPDesktopTaskAndStrictComputerUseAllowlist(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"desktopModel":"anthropic/claude-haiku-4-5","bots":[{"id":"assistant"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var unexpectedHit atomic.Int32
	var gotDesktopMode string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/desktop/task":
			var body struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotDesktopMode = body.Mode
			_, _ = w.Write([]byte(`{"ok":true,"text":"opened Safari and logged in"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/nodes/_default/call":
			_, _ = w.Write([]byte(`{"callId":"1","nodeId":"macbook","ok":true,"exitCode":0,"output":"cu-exec-ok"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/request":
			_, _ = w.Write([]byte(`{"ok":true,"note":"resumed"}`))
		default:
			unexpectedHit.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	mainInput := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"open Safari","mode":"browser"}}}`,
		"",
	}, "\n")
	var mainOut bytes.Buffer
	mainSrv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	if err := mainSrv.ServeStdio(context.Background(), strings.NewReader(mainInput), &mainOut); err != nil {
		t.Fatal(err)
	}
	mainByID, _ := responsesByID(t, mainOut.String())
	if !strings.Contains(mainByID["1"], `"desktop_task"`) || !strings.Contains(mainByID["1"], `"browser"`) {
		t.Fatalf("expected desktop_task with mode=browser visible:\n%s", mainByID["1"])
	}
	if !strings.Contains(mainByID["2"], "opened Safari and logged in") || gotDesktopMode != "browser" {
		t.Fatalf("expected desktop_task output and mode=browser, got mode=%q line=%s", gotDesktopMode, mainByID["2"])
	}

	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	blockedCalls := []string{
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"hi"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"ops","message":"hi"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"p"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task_status","arguments":{"taskId":"tsk_1"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"task_read","arguments":{"taskId":"tsk_1"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"task_send","arguments":{"taskId":"tsk_1","message":"m"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"task_cancel","arguments":{"taskId":"tsk_1"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_1","decision":"allow_once"}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"open_stage","arguments":{"kind":"desktop"}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"recall_session","arguments":{"tail":5}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"search_history","arguments":{"query":"x"}}}`,
		`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"x"}}}`,
		`{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"read_memory","arguments":{"id":"mem_1"}}}`,
		`{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"save_memory","arguments":{"text":"x"}}}`,
		`{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"forget_memory","arguments":{"id":"mem_1"}}}`,
		`{"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"nested"}}}`,
		`{"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"name":"send_card","arguments":{"title":"Blocked"}}}`,
	}
	allowedCalls := []string{
		`{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"node_exec","arguments":{"command":"echo ok"}}}`,
		`{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"node_file","arguments":{"op":"read","path":"~/a.txt"}}}`,
		`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"request_takeover","arguments":{"reason":"scan qr"}}}`,
	}
	cuInputs := append([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`}, blockedCalls...)
	cuInputs = append(cuInputs, allowedCalls...)
	cuInputs = append(cuInputs, "")

	var cuOut bytes.Buffer
	cuSrv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	if err := cuSrv.ServeStdio(context.Background(), strings.NewReader(strings.Join(cuInputs, "\n")), &cuOut); err != nil {
		t.Fatal(err)
	}
	cuByID, _ := responsesByID(t, cuOut.String())
	if len(cuByID) != 1+len(blockedCalls)+len(allowedCalls) {
		t.Fatalf("unexpected response count %d:\n%s", len(cuByID), cuOut.String())
	}
	assertToolSetEquals(t, parseListedToolNames(t, cuByID["1"]), ComputerUseToolNames())
	for id := 2; id <= 1+len(blockedCalls); id++ {
		line := cuByID[strconv.Itoa(id)]
		if !strings.Contains(line, `"isError":true`) || !strings.Contains(line, "computer-use worker") {
			t.Fatalf("expected computer_use to reject call id=%d, got: %s", id, line)
		}
	}
	if unexpectedHit.Load() != 0 {
		t.Fatalf("blocked computer_use calls must not hit Hub HTTP API, got %d hits", unexpectedHit.Load())
	}
	for id := 2 + len(blockedCalls); id < 2+len(blockedCalls)+len(allowedCalls); id++ {
		line := cuByID[strconv.Itoa(id)]
		if strings.Contains(line, `"isError":true`) {
			t.Fatalf("expected allowed computer_use call id=%d to succeed, got: %s", id, line)
		}
	}

	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("BOT_HUB_MCP_ROLE", "computer_use")
	legacySrv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	if !legacySrv.client.Policy().IsComputerUse() {
		t.Fatalf("expected legacy BOT_HUB_MCP_ROLE fallback to activate computer_use policy")
	}
}

func TestMCPSendMessageTool(t *testing.T) {
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/outbound" {
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"id":"msg_1","media":[{"id":"m1"},{"id":"m2"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"hello","images":["a.png",{"path":"b.png","alt":"diagram"}],"files":["report.pdf",{"path":"data.csv","name":"metrics.csv"}]}}}` + "\n"
	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if !strings.Contains(out.String(), "Message sent to user (id=msg_1, attachments=2)") {
		t.Fatalf("unexpected send_message output:\n%s", out.String())
	}
	if imgs, ok := gotBody["images"].([]any); !ok || len(imgs) != 2 {
		t.Fatalf("expected 2 images forwarded, got %#v", gotBody["images"])
	}
	files, ok := gotBody["files"].([]any)
	if !ok || len(files) != 2 {
		t.Fatalf("expected 2 files forwarded, got %#v", gotBody["files"])
	}
}

func TestMCPSendCardTool(t *testing.T) {
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/cards" {
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"card":{"id":"card_1","title":"Pick model","status":"pending"}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_card","arguments":{"kind":"config","badge":"Browser","title":"Pick model","options":[{"id":"flash","label":"gemini-flash","payload":{"harness":"agy","model":"gemini-flash"}}],"actions":[{"id":"confirm","label":"Confirm","style":"primary","kind":"set_desktop_worker"}]}}}` + "\n"
	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if !strings.Contains(out.String(), "card_1") {
		t.Fatalf("unexpected send_card output:\n%s", out.String())
	}
	if gotBody["title"] != "Pick model" || gotBody["kind"] != "config" {
		t.Fatalf("unexpected send_card payload: %#v", gotBody)
	}

	gotBody = nil
	out.Reset()
	settingsInput := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_card","arguments":{"kind":"settings","title":"Browser submodel","settings":[{"key":"desktop.harness","value":"agy"},{"key":"desktop.model","value":"gemini-flash"}]}}}` + "\n"
	if err := srv.ServeStdio(context.Background(), strings.NewReader(settingsInput), &out); err != nil {
		t.Fatalf("ServeStdio settings card failed: %v", err)
	}
	rawSettings, ok := gotBody["settings"].([]any)
	if !ok || len(rawSettings) != 2 || gotBody["kind"] != "settings" {
		t.Fatalf("unexpected settings send_card payload: %#v", gotBody)
	}
}

func TestMCPMemoryToolsAndComputerUseBlock(t *testing.T) {
	var (
		memMu          sync.Mutex
		gotRecallQuery string
		gotReadPath    string
		gotReadQuery   string
		gotSavePayload map[string]any
		gotDeletePath  string
		gotDeleteQuery string
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/memory":
			memMu.Lock()
			gotRecallQuery = r.URL.RawQuery
			memMu.Unlock()
			_, _ = w.Write([]byte(`{"backend":"pebble","installed":true,"available":true,"items":[{"id":"mem_1","title":"Rule","snippet":"always test"}]}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/memory/"):
			memMu.Lock()
			gotReadPath = r.URL.Path
			gotReadQuery = r.URL.RawQuery
			memMu.Unlock()
			_, _ = w.Write([]byte(`{"path":"assistant/memory/items/rule-1.md","content":"always test","startLine":1,"endLine":1,"totalLines":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/memory":
			payload := map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			memMu.Lock()
			gotSavePayload = payload
			memMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"id":"mem_2","item":{"id":"mem_2","text":"saved"}}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/memory/"):
			memMu.Lock()
			gotDeletePath = r.URL.Path
			gotDeleteQuery = r.URL.RawQuery
			memMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"id":"mem_1","action":"deleted"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"deploy","tags":["ops","prod"],"includeSessions":true,"limit":10}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_memory","arguments":{"path":"MEMORY.md","startLine":1,"endLine":20}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"save_memory","arguments":{"text":"Use blue-green deploys","title":"Deploy policy","kind":"rule","tags":["ops"],"pin":true,"supersedes":"mem_1"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"forget_memory","arguments":{"id":"mem_1","reason":"superseded","hardDelete":true}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(gotRecallQuery, "compact=1") || !strings.Contains(gotRecallQuery, "callerBotId=assistant") ||
		!strings.Contains(gotRecallQuery, "includeSessions=1") || !strings.Contains(gotRecallQuery, "tags=ops%2Cprod") {
		t.Fatalf("unexpected recall_memory query: %q", gotRecallQuery)
	}
	if gotReadPath != "/api/memory/_" || !strings.Contains(gotReadQuery, "path=MEMORY.md") ||
		!strings.Contains(gotReadQuery, "botId=assistant") || !strings.Contains(gotReadQuery, "startLine=1") {
		t.Fatalf("unexpected read_memory request: path=%q query=%q", gotReadPath, gotReadQuery)
	}
	if gotSavePayload["scope"] != "bot" || gotSavePayload["botId"] != "assistant" ||
		gotSavePayload["callerBotId"] != "assistant" || gotSavePayload["supersedes"] != "mem_1" ||
		gotSavePayload["sourceAuthor"] != "agent" || gotSavePayload["pin"] != true {
		t.Fatalf("unexpected save_memory payload: %#v", gotSavePayload)
	}
	if gotDeletePath != "/api/memory/mem_1" || !strings.Contains(gotDeleteQuery, "hard=1") || !strings.Contains(gotDeleteQuery, "callerBotId=assistant") {
		t.Fatalf("unexpected forget_memory request: path=%q query=%q", gotDeletePath, gotDeleteQuery)
	}

	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	cuSrv := NewServer(api.URL, "assistant")
	cuInput := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"x"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"save_memory","arguments":{"text":"x"}}}`,
		"",
	}, "\n")
	var cuOut bytes.Buffer
	if err := cuSrv.ServeStdio(context.Background(), strings.NewReader(cuInput), &cuOut); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(cuOut.String()), "\n") {
		if !strings.Contains(line, `"isError":true`) {
			t.Fatalf("expected computer_use to reject memory tool, got: %s", line)
		}
	}
}

func TestMCPTaskToolsAndCoordinatorApproval(t *testing.T) {
	var taskMu sync.Mutex
	var gotSpawn, gotSend, gotApprove map[string]any
	var gotAsyncMsg map[string]any
	var approveCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/tasks":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			taskMu.Lock()
			gotSpawn = body
			taskMu.Unlock()
			_, _ = w.Write([]byte(`{"id":"tsk_1","botId":"assistant","kind":"worker","status":"queued"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/tsk_1":
			_, _ = w.Write([]byte(`{"id":"tsk_1","botId":"assistant","status":"completed","output":"done"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/tsk_1/events":
			_, _ = w.Write([]byte(`{"events":[{"seq":1,"taskId":"tsk_1","eventType":"status"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/assistant/tasks":
			_, _ = w.Write([]byte(`{"tasks":[{"id":"tsk_1","status":"completed"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_1/send":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			taskMu.Lock()
			gotSend = body
			taskMu.Unlock()
			_, _ = w.Write([]byte(`{"id":"tsk_1","status":"queued"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_1/cancel":
			_, _ = w.Write([]byte(`{"id":"tsk_1","status":"cancelled"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/approvals/apr_1/reply":
			approveCalls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			taskMu.Lock()
			gotApprove = body
			taskMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"items":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/researcher/message":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			taskMu.Lock()
			gotAsyncMsg = body
			taskMu.Unlock()
			_, _ = w.Write([]byte(`{"async":true,"task":{"id":"tsk_msg_1","status":"queued"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	denyInput := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_1","decision":"allow_once"}}}` + "\n"
	var denyOut bytes.Buffer
	if err := NewServer(api.URL, "assistant").ServeStdio(context.Background(), strings.NewReader(denyInput), &denyOut); err != nil {
		t.Fatalf("ServeStdio deny failed: %v", err)
	}
	if !strings.Contains(denyOut.String(), `"isError":true`) || !strings.Contains(denyOut.String(), "PEBBLE_COORDINATOR_CAN_APPROVE=1") {
		t.Fatalf("expected task_approve rejected without PEBBLE_COORDINATOR_CAN_APPROVE=1, got: %s", denyOut.String())
	}
	if approveCalls.Load() != 0 {
		t.Fatalf("rejected task_approve must not reach HTTP endpoint")
	}

	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	t.Setenv("PEBBLE_TASK_ID", "")
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"audit repo","delivery":"wake","deviceId":"mac-mini","workspaceId":"repo","isolation":"worktree","includeDirty":false,"setupCmd":"go mod download"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_status","arguments":{"taskId":"tsk_1"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_read","arguments":{"taskId":"tsk_1","afterSeq":0}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task_send","arguments":{"taskId":"tsk_1","message":"more detail"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"task_cancel","arguments":{"taskId":"tsk_1"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_1","decision":"allow_once"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"researcher","message":"bg check","async":true}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	if len(byID) != 8 {
		t.Fatalf("expected 8 responses, got %d:\n%s", len(byID), out.String())
	}
	if !strings.Contains(byID["1"], `"task_approve"`) {
		t.Fatalf("expected task_approve exposed when PEBBLE_COORDINATOR_CAN_APPROVE=1:\n%s", byID["1"])
	}
	if gotSpawn["prompt"] != "audit repo" || gotSpawn["delivery"] != "wake" ||
		gotSpawn["deviceId"] != "mac-mini" || gotSpawn["workspaceId"] != "repo" || gotSpawn["isolation"] != "worktree" ||
		gotSpawn["includeDirty"] != false || gotSpawn["setupCmd"] != "go mod download" {
		t.Fatalf("unexpected task_spawn payload: %#v", gotSpawn)
	}
	var readResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID["4"]), &readResp); err != nil || len(readResp.Result.Content) == 0 ||
		!strings.Contains(readResp.Result.Content[0].Text, `"events"`) || !strings.Contains(readResp.Result.Content[0].Text, `"tsk_1"`) {
		t.Fatalf("unexpected task_read output: %s", byID["4"])
	}
	if gotSend["message"] != "more detail" {
		t.Fatalf("unexpected task_send payload: %#v", gotSend)
	}
	if !strings.Contains(byID["6"], "cancelled") {
		t.Fatalf("unexpected task_cancel output: %s", byID["6"])
	}
	if gotApprove["decision"] != "allow_once" || gotApprove["callerBotId"] != "assistant" {
		t.Fatalf("unexpected task_approve payload: %#v", gotApprove)
	}
	if gotAsyncMsg["async"] != true {
		t.Fatalf("unexpected async message_bot payload: %#v", gotAsyncMsg)
	}

	t.Setenv("PEBBLE_TASK_ID", "tsk_parent")
	gotSpawn = nil
	var subOut bytes.Buffer
	subSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
	subIn := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"child work"}}}` + "\n"
	if err := subSrv.ServeStdio(context.Background(), strings.NewReader(subIn), &subOut); err != nil {
		t.Fatalf("ServeStdio sub-bot failed: %v", err)
	}
	if gotSpawn["parentTaskId"] != "tsk_parent" {
		t.Fatalf("expected parentTaskId=tsk_parent in sub-bot task_spawn, got %#v", gotSpawn)
	}
}

func TestMCPPanicRecoveryAndOversizedFrameHandling(t *testing.T) {
	srv := NewServer("http://127.0.0.1:1", "assistant")
	srv.toolHandler = func(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
		if name == "boom_tool" {
			panic("unexpected nil deref")
		}
		return "ok:" + name, false
	}

	oversized := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ok_tool","arguments":{"pad":"` +
		strings.Repeat("x", defaultMaxRPCFrameBytes+128) + `"}}}`

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"boom_tool","arguments":{}}}`,
		oversized,
		`{invalid json`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ok_tool","arguments":{}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed instead of recovering: %v", err)
	}
	byID, nullLines := responsesByID(t, out.String())
	if len(byID) != 3 || len(nullLines) != 2 {
		t.Fatalf("expected 3 keyed + 2 null responses, got %d+%d:\n%s", len(byID), len(nullLines), out.String())
	}

	var r1, r2, r3 struct {
		ID    json.RawMessage `json:"id"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(byID["1"]), &r1); err != nil || r1.Error == nil || r1.Error.Code != -32603 || string(r1.ID) != "1" || !strings.Contains(r1.Error.Message, "unexpected nil deref") {
		t.Fatalf("expected -32603 panic recovery for id=1, got: %s", byID["1"])
	}
	if err := json.Unmarshal([]byte(nullLines[0]), &r2); err != nil || r2.Error == nil || r2.Error.Code != -32600 || string(r2.ID) != "null" || !strings.Contains(r2.Error.Message, "maximum frame size") {
		t.Fatalf("expected -32600 oversized frame error with id:null, got: %s", nullLines[0])
	}
	if err := json.Unmarshal([]byte(nullLines[1]), &r3); err != nil || r3.Error == nil || r3.Error.Code != -32700 || string(r3.ID) != "null" {
		t.Fatalf("expected -32700 parse error with id:null, got: %s", nullLines[1])
	}

	var initResp struct {
		Result struct {
			ServerInfo struct {
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID["4"]), &initResp); err != nil {
		t.Fatalf("decode initialize response: %v", err)
	}
	wantVer := strings.TrimSpace(protocol.AppVersion)
	if wantVer == "" {
		wantVer = "0.1.0"
	}
	if initResp.Result.ServerInfo.Version != wantVer {
		t.Fatalf("serverInfo.version = %q, want %q", initResp.Result.ServerInfo.Version, wantVer)
	}
	if !strings.Contains(byID["5"], `"ok:ok_tool"`) || strings.Contains(byID["5"], `"isError":true`) {
		t.Fatalf("expected subsequent tool call to succeed after panic & oversized frame, got: %s", byID["5"])
	}
}

func TestMCPLiveCoordinatorApproveToggleWithoutRestart(t *testing.T) {
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")

	var canApprove atomic.Bool
	var approveCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/coord-bot":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                    "coord-bot",
				"coordinatorCanApprove": canApprove.Load(),
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/approvals/apr_dyn/reply":
			approveCalls.Add(1)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	srv := NewServerWithOptions(ServerOptions{
		HubURL:    api.URL,
		SelfBotID: "coord-bot",
		Toolset:   ToolsetFull,
	})

	runRPC := func(line string) string {
		var out bytes.Buffer
		if err := srv.ServeStdio(context.Background(), strings.NewReader(line+"\n"), &out); err != nil {
			t.Fatalf("ServeStdio failed: %v", err)
		}
		return strings.TrimSpace(out.String())
	}

	listOff := runRPC(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	if strings.Contains(listOff, `"task_approve"`) {
		t.Fatalf("expected task_approve hidden when Hub coordinatorCanApprove=false:\n%s", listOff)
	}
	callOff := runRPC(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_dyn","decision":"allow_once"}}}`)
	if !strings.Contains(callOff, `"isError":true`) || approveCalls.Load() != 0 {
		t.Fatalf("expected task_approve blocked when Hub coordinatorCanApprove=false, got %s (calls=%d)", callOff, approveCalls.Load())
	}

	canApprove.Store(true)
	listOn := runRPC(`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`)
	if !strings.Contains(listOn, `"task_approve"`) {
		t.Fatalf("expected task_approve exposed after Hub enables coordinatorCanApprove:\n%s", listOn)
	}
	callOn := runRPC(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_dyn","decision":"allow_once"}}}`)
	if strings.Contains(callOn, `"isError":true`) || approveCalls.Load() != 1 {
		t.Fatalf("expected task_approve to succeed after Hub enables coordinatorCanApprove, got %s (calls=%d)", callOn, approveCalls.Load())
	}

	canApprove.Store(false)
	listOffAgain := runRPC(`{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{}}`)
	if strings.Contains(listOffAgain, `"task_approve"`) {
		t.Fatalf("expected task_approve hidden again after Hub disables coordinatorCanApprove:\n%s", listOffAgain)
	}
	callOffAgain := runRPC(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_dyn","decision":"allow_once"}}}`)
	if !strings.Contains(callOffAgain, `"isError":true`) || approveCalls.Load() != 1 {
		t.Fatalf("expected task_approve blocked again after Hub disables coordinatorCanApprove, got %s (calls=%d)", callOffAgain, approveCalls.Load())
	}
}

func TestServeStdioContextCancelWhileIdleAndDuringToolCall(t *testing.T) {
	t.Run("idle_blocking_reader", func(t *testing.T) {
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		t.Cleanup(func() {
			_ = inW.Close()
			_ = inR.Close()
			_ = outW.Close()
			_ = outR.Close()
		})

		ctx, cancel := context.WithCancel(context.Background())
		srv := NewServer("http://127.0.0.1:1", "assistant")
		errCh := make(chan error, 1)
		go func() {
			errCh <- srv.ServeStdio(ctx, inR, outW)
		}()

		if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"); err != nil {
			t.Fatalf("write ping: %v", err)
		}
		line, err := bufio.NewReader(outR).ReadString('\n')
		if err != nil || !strings.Contains(line, `"id":1`) {
			t.Fatalf("ping response = %q err=%v", line, err)
		}

		cancel()
		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("ServeStdio err = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("ServeStdio blocked on idle reader after context cancel")
		}
	})

	t.Run("during_tool_call", func(t *testing.T) {
		inR, inW := io.Pipe()
		t.Cleanup(func() {
			_ = inW.Close()
			_ = inR.Close()
		})

		started := make(chan struct{})
		toolCanceled := make(chan error, 1)
		srv := NewServer("http://127.0.0.1:1", "assistant")
		srv.toolHandler = func(ctx context.Context, name string, _ json.RawMessage) (string, bool) {
			close(started)
			<-ctx.Done()
			toolCanceled <- ctx.Err()
			return "canceled", true
		}

		ctx, cancel := context.WithCancel(context.Background())
		var out bytes.Buffer
		errCh := make(chan error, 1)
		go func() {
			errCh <- srv.ServeStdio(ctx, inR, &out)
		}()

		if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slow_tool","arguments":{}}}`+"\n"); err != nil {
			t.Fatalf("write tool call: %v", err)
		}
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("tool handler did not start")
		}

		cancel()
		select {
		case terr := <-toolCanceled:
			if !errors.Is(terr, context.Canceled) {
				t.Fatalf("tool ctx err = %v, want context.Canceled", terr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("tool handler did not receive cancellation")
		}
		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("ServeStdio err = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("ServeStdio did not return after tool call cancel")
		}
	})
}

func TestMCPSubBotHidesAndRejectsSendMessage(t *testing.T) {
	var outboundCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/outbound":
			outboundCalls.Add(1)
			_, _ = w.Write([]byte(`{"id":"msg_1","media":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/researcher/message":
			_, _ = w.Write([]byte(`{"botId":"researcher","sessionId":"ses_r","text":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	run := func(t *testing.T, taskID, taskKind, toolset string, input string) map[string]string {
		t.Helper()
		t.Setenv("PEBBLE_TASK_ID", taskID)
		t.Setenv("PEBBLE_TASK_KIND", taskKind)
		var out bytes.Buffer
		srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: toolset})
		if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
			t.Fatalf("ServeStdio failed: %v", err)
		}
		byID, _ := responsesByID(t, out.String())
		return byID
	}

	req := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"hi user"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"researcher","message":"ping"}}}`,
		"",
	}, "\n")

	byID := run(t, "tsk_sub_1", "worker", ToolsetCore, req)
	listed := parseListedToolNames(t, byID["1"])
	for _, name := range listed {
		if name == "send_message" {
			t.Fatalf("expected send_message hidden for interactive sub-bot, got %v", listed)
		}
	}
	if !strings.Contains(byID["2"], `"isError":true`) || !strings.Contains(byID["2"], "unavailable in sub-bot sessions") {
		t.Fatalf("expected send_message rejected for sub-bot, got: %s", byID["2"])
	}
	if outboundCalls.Load() != 0 {
		t.Fatalf("rejected send_message must not call outbound endpoint")
	}
	if strings.Contains(byID["3"], `"isError":true`) || !strings.Contains(byID["3"], "Reply from bot:researcher") {
		t.Fatalf("expected non-send_message tool to remain callable for sub-bot, got: %s", byID["3"])
	}

	fullByID := run(t, "tsk_sub_2", "worker", ToolsetFull, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n")
	for _, name := range parseListedToolNames(t, fullByID["1"]) {
		if name == "send_message" {
			t.Fatalf("expected send_message hidden in full toolset for sub-bot")
		}
	}

	rtByID := run(t, "tsk_rt_1", "routine", ToolsetCore, req)
	foundSend := false
	for _, name := range parseListedToolNames(t, rtByID["1"]) {
		if name == "send_message" {
			foundSend = true
		}
	}
	if !foundSend {
		t.Fatalf("expected send_message visible for routine task")
	}
	if strings.Contains(rtByID["2"], `"isError":true`) || outboundCalls.Load() != 1 {
		t.Fatalf("expected send_message allowed for routine task, got: %s (calls=%d)", rtByID["2"], outboundCalls.Load())
	}
}

func TestMCPWave2TaskToolsSubBotGuardAndStructured409(t *testing.T) {
	var apiMu sync.Mutex
	var gotRippleStart, gotRippleAdd, gotTaskUpdate map[string]any
	var gotRippleCloses []map[string]any
	var hitCount atomic.Int32

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/tsk_1/diff":
			_, _ = w.Write([]byte(`{"taskId":"tsk_1","files":[{"path":"a.go"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_1/land":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"land_conflict","error":"conflict","conflicts":["a.go"]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_1/rollback":
			_, _ = w.Write([]byte(`{"taskId":"tsk_1","rolledBack":true}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/tasks/tsk_1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			apiMu.Lock()
			gotTaskUpdate = body
			apiMu.Unlock()
			_, _ = w.Write([]byte(`{"id":"tsk_1","harness":"codex","model":"gpt-5"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/ripples":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			apiMu.Lock()
			gotRippleStart = body
			apiMu.Unlock()
			_, _ = w.Write([]byte(`{"id":"rip_1","title":"Title Only"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/ripples/rip_1/members":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			apiMu.Lock()
			gotRippleAdd = body
			apiMu.Unlock()
			_, _ = w.Write([]byte(`{"members":[{"id":"tsk_m1","alias":"fix-1"}]}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/ripples/rip_1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			apiMu.Lock()
			gotRippleCloses = append(gotRippleCloses, body)
			apiMu.Unlock()
			_, _ = w.Write([]byte(`{"id":"rip_1","status":"completed"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	t.Setenv("PEBBLE_TASK_ID", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	coordInput := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_diff","arguments":{"taskId":"tsk_1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_land","arguments":{"taskId":"tsk_1","removeWorktree":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_rollback","arguments":{"taskId":"tsk_1","removeWorktree":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_update","arguments":{"taskId":"tsk_1","harness":"codex","model":"gpt-5","permissionMode":"ask"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ripple_start","arguments":{"title":"Title Only","workdir":"/repo","targetBranch":"feat/int","setupCmd":"npm ci"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"ripple_add","arguments":{"rippleId":"rip_1","alias":"fix","tasks":["pkg/a","pkg/b"],"setupCmd":"go mod download"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"ripple_close","arguments":{"rippleId":"rip_1","summary":"done"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"ripple_close","arguments":{"rippleId":"rip_1","summary":"no-clean","cleanupWorktrees":false}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"ripple_close","arguments":{"rippleId":"rip_1","summary":"force-clean","forceCleanupWorktrees":true}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	coordSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
	if err := coordSrv.ServeStdio(context.Background(), strings.NewReader(coordInput), &out); err != nil {
		t.Fatalf("ServeStdio coordinator failed: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	if len(byID) != 9 {
		t.Fatalf("expected 9 responses, got %d:\n%s", len(byID), out.String())
	}
	if strings.Contains(byID["1"], `"isError":true`) || !strings.Contains(byID["1"], "a.go") {
		t.Fatalf("unexpected task_diff output: %s", byID["1"])
	}
	if !strings.Contains(byID["2"], `"isError":true`) || !strings.Contains(byID["2"], "land_conflict") || !strings.Contains(byID["2"], "conflicts") {
		t.Fatalf("expected structured 409 JSON from task_land, got: %s", byID["2"])
	}
	if strings.Contains(byID["3"], `"isError":true`) || !strings.Contains(byID["3"], "rolledBack") {
		t.Fatalf("unexpected task_rollback output: %s", byID["3"])
	}
	if strings.Contains(byID["4"], `"isError":true`) || gotTaskUpdate["harness"] != "codex" || gotTaskUpdate["permissionMode"] != "ask" {
		t.Fatalf("unexpected task_update output=%s payload=%#v", byID["4"], gotTaskUpdate)
	}
	if strings.Contains(byID["5"], `"isError":true`) || gotRippleStart["title"] != "Title Only" || gotRippleStart["workdir"] != "/repo" ||
		gotRippleStart["targetBranch"] != "feat/int" || gotRippleStart["setupCmd"] != "npm ci" {
		t.Fatalf("unexpected ripple_start output=%s payload=%#v", byID["5"], gotRippleStart)
	}
	if strings.Contains(byID["6"], `"isError":true`) || gotRippleAdd["alias"] != "fix" || gotRippleAdd["setupCmd"] != "go mod download" {
		t.Fatalf("unexpected ripple_add output=%s payload=%#v", byID["6"], gotRippleAdd)
	}
	closesBySummary := make(map[string]map[string]any, len(gotRippleCloses))
	for _, c := range gotRippleCloses {
		if s, ok := c["summary"].(string); ok {
			closesBySummary[s] = c
		}
	}
	if len(closesBySummary) != 3 ||
		closesBySummary["done"]["cleanupWorktrees"] != true || closesBySummary["done"]["forceCleanupWorktrees"] != nil ||
		closesBySummary["no-clean"]["cleanupWorktrees"] != nil ||
		closesBySummary["force-clean"]["cleanupWorktrees"] != true || closesBySummary["force-clean"]["forceCleanupWorktrees"] != true {
		t.Fatalf("unexpected ripple_close payloads: %#v", gotRippleCloses)
	}

	t.Setenv("PEBBLE_TASK_ID", "tsk_worker_1")
	hitsBefore := hitCount.Load()
	coordOnlyTools := []string{
		"ripple_start", "ripple_add", "ripple_model", "ripple_land", "ripple_retire", "ripple_close",
		"task_land", "task_rollback", "task_cancel", "task_update",
	}
	reqs := []string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`}
	for idx, name := range coordOnlyTools {
		raw, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      idx + 2,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      name,
				"arguments": map[string]any{},
			},
		})
		reqs = append(reqs, string(raw))
	}

	var subOut bytes.Buffer
	subSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
	if err := subSrv.ServeStdio(context.Background(), strings.NewReader(strings.Join(reqs, "\n")+"\n"), &subOut); err != nil {
		t.Fatalf("ServeStdio sub-bot failed: %v", err)
	}
	subByID, _ := responsesByID(t, subOut.String())
	listed := parseListedToolNames(t, subByID["1"])
	listedSet := make(map[string]bool, len(listed))
	for _, n := range listed {
		listedSet[n] = true
	}
	for i, name := range coordOnlyTools {
		if listedSet[name] {
			t.Fatalf("expected coordinator-only tool %q hidden from sub-bot tools/list", name)
		}
		line := subByID[strconv.Itoa(i+2)]
		if !strings.Contains(line, `"isError":true`) || !strings.Contains(line, "requires coordinator scope") {
			t.Fatalf("expected sub-bot call to %q rejected, got: %s", name, line)
		}
	}
	if hitCount.Load() != hitsBefore {
		t.Fatalf("rejected coordinator-only sub-bot calls must not reach HTTP hub (hits increased by %d)", hitCount.Load()-hitsBefore)
	}
}

func TestServeStdioConcurrentDispatchPingAndNotificationsCancelled(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = inR.Close()
		_ = outW.Close()
		_ = outR.Close()
	})

	started := make(chan string, 4)
	release := make(chan struct{})
	canceled := make(chan string, 4)
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	srv := NewServer("http://127.0.0.1:1", "assistant")
	srv.toolHandler = func(ctx context.Context, name string, _ json.RawMessage) (string, bool) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		started <- name
		select {
		case <-release:
			return "done:" + name, false
		case <-ctx.Done():
			canceled <- name
			return "canceled:" + name, true
		}
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ServeStdio(context.Background(), inR, outW)
		_ = outW.Close()
	}()

	writeLine := func(s string) {
		t.Helper()
		if _, err := io.WriteString(inW, s+"\n"); err != nil {
			t.Fatalf("write stdin: %v", err)
		}
	}

	br := bufio.NewReader(outR)
	readLine := func() string {
		t.Helper()
		ch := make(chan string, 1)
		rerrCh := make(chan error, 1)
		go func() {
			l, err := br.ReadString('\n')
			if err != nil {
				rerrCh <- err
				return
			}
			ch <- l
		}()
		select {
		case l := <-ch:
			return l
		case err := <-rerrCh:
			t.Fatalf("read stdout: %v", err)
			return ""
		case <-time.After(3 * time.Second):
			t.Fatal("timed out reading stdout response")
			return ""
		}
	}

	writeLine(`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"slow_a","arguments":{}}}`)
	writeLine(`{"jsonrpc":"2.0","id":"req-b","method":"tools/call","params":{"name":"slow_b","arguments":{}}}`)
	writeLine(`{"jsonrpc":"2.0","id":"req-c","method":"tools/call","params":{"name":"slow_c","arguments":{}}}`)

	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("expected all three slow tools to start concurrently (started %d/3)", i)
		}
	}
	if maxInFlight.Load() < 3 {
		t.Fatalf("expected >=3 concurrent tool executions, got %d", maxInFlight.Load())
	}

	writeLine(`{"jsonrpc":"2.0","id":"ping-1","method":"ping"}`)
	pingLine := readLine()
	if !strings.Contains(pingLine, `"id":"ping-1"`) || !strings.Contains(pingLine, `"result":{}`) {
		t.Fatalf("expected immediate ping response while slow tools run, got: %s", pingLine)
	}

	writeLine(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":10,"reason":"user abort"}}`)
	writeLine(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"req-c","reason":"user abort"}}`)
	gotCanceled := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case name := <-canceled:
			gotCanceled[name] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for notifications/cancelled (%d/2 canceled: %v)", i, gotCanceled)
		}
	}
	if !gotCanceled["slow_a"] || !gotCanceled["slow_c"] {
		t.Fatalf("expected slow_a and slow_c cancelled, got %v", gotCanceled)
	}

	close(release)
	_ = inW.Close()

	respB := readLine()
	if !strings.Contains(respB, `"id":"req-b"`) || !strings.Contains(respB, `"done:slow_b"`) {
		t.Fatalf("expected slow_b response after release, got: %s", respB)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("ServeStdio returned error on clean EOF: %v", err)
	}
}

func TestServeStdioBoundedConcurrencyAndSerializedWriter(t *testing.T) {
	const limit = 3
	const total = 18

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	gate := make(chan struct{})
	filled := make(chan struct{})

	srv := NewServer("http://127.0.0.1:1", "assistant")
	srv.maxConcurrent = limit
	srv.toolHandler = func(ctx context.Context, name string, _ json.RawMessage) (string, bool) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		if cur == limit {
			select {
			case <-filled:
			default:
				close(filled)
			}
		}
		defer inFlight.Add(-1)
		select {
		case <-gate:
		case <-ctx.Done():
			return "canceled", true
		}
		return fmt.Sprintf("%s:%s", name, strings.Repeat("Z", 2048)), false
	}

	inR, inW := io.Pipe()
	var outBuf bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ServeStdio(context.Background(), inR, &outBuf)
	}()

	for i := 1; i <= total; i++ {
		req := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"t%d","arguments":{}}}`+"\n", i, i)
		if _, err := io.WriteString(inW, req); err != nil {
			t.Fatalf("write req %d: %v", i, err)
		}
	}

	select {
	case <-filled:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for concurrency semaphore to fill")
	}

	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":"ping-busy","method":"ping"}`+"\n"); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	_ = inW.Close()
	close(gate)

	if err := <-errCh; err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if got := maxInFlight.Load(); got > limit {
		t.Fatalf("max concurrent tool calls = %d, exceeds bound %d", got, limit)
	}
	byID, nullLines := responsesByID(t, outBuf.String())
	if len(nullLines) != 0 || len(byID) != total+1 {
		t.Fatalf("expected %d clean JSON-RPC responses, got %d (null=%d)", total+1, len(byID), len(nullLines))
	}
	if !strings.Contains(byID[`"ping-busy"`], `"result":{}`) {
		t.Fatalf("expected ping-busy response, got: %s", byID[`"ping-busy"`])
	}
	for i := 1; i <= total; i++ {
		line := byID[strconv.Itoa(i)]
		if !strings.Contains(line, fmt.Sprintf(`"t%d:`, i)) {
			t.Fatalf("missing or corrupted response for id=%d: %s", i, line)
		}
	}
}

func TestMCPDesktopTaskAsyncParameterAndResponse(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"desktopModel":"anthropic/claude-haiku-4-5","bots":[{"id":"assistant"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu        sync.Mutex
		gotByGoal = make(map[string]map[string]any)
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/desktop/task" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			goal, _ := body["goal"].(string)
			mu.Lock()
			gotByGoal[goal] = body
			mu.Unlock()
			if asyncFlag, _ := body["async"].(bool); asyncFlag {
				deliv, _ := body["delivery"].(string)
				if deliv == "" {
					deliv = "wake"
				}
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"ok":true,"async":true,"taskId":"tsk_desk_async_1","status":"queued","target":"local","mode":"desktop","delivery":"` + deliv + `","message":"Desktop task started in background."}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"text":"sync completed"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"export report","mode":"desktop","nodeId":"local","async":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"quick check","mode":"browser","async":false}}}`,
		"",
	}, "\n")
	var out bytes.Buffer
	srv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	if !strings.Contains(byID["1"], `"desktop_task"`) || !strings.Contains(byID["1"], `"async"`) || !strings.Contains(byID["1"], `"delivery"`) {
		t.Fatalf("expected desktop_task schema to expose async and delivery parameters:\n%s", byID["1"])
	}
	assertToolSetEquals(t, parseListedToolNames(t, byID["1"]), CoreToolNames())

	var asyncCallResp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID["2"]), &asyncCallResp); err != nil {
		t.Fatalf("unmarshal async call resp: %v", err)
	}
	if asyncCallResp.Result.IsError || len(asyncCallResp.Result.Content) == 0 {
		t.Fatalf("expected async desktop_task to succeed, got: %s", byID["2"])
	}
	var payload struct {
		TaskID   string `json:"taskId"`
		Status   string `json:"status"`
		Target   string `json:"target"`
		Mode     string `json:"mode"`
		Delivery string `json:"delivery"`
		Message  string `json:"message"`
	}
	if err := json.Unmarshal([]byte(asyncCallResp.Result.Content[0].Text), &payload); err != nil {
		t.Fatalf("expected structured JSON in async desktop_task response, got %q: %v", asyncCallResp.Result.Content[0].Text, err)
	}
	if payload.TaskID != "tsk_desk_async_1" || payload.Status != "queued" || payload.Target != "local" || payload.Mode != "desktop" || payload.Delivery != "wake" || payload.Message == "" {
		t.Fatalf("unexpected async desktop_task payload: %+v", payload)
	}
	if !strings.Contains(byID["3"], "sync completed") {
		t.Fatalf("expected sync desktop_task to return text directly, got: %s", byID["3"])
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotByGoal) != 2 {
		t.Fatalf("expected 2 HTTP desktop_task calls, got %d (%#v)", len(gotByGoal), gotByGoal)
	}
	asyncReq := gotByGoal["export report"]
	if gotAsync, _ := asyncReq["async"].(bool); !gotAsync || asyncReq["botId"] != "assistant" {
		t.Fatalf("expected async request to carry async=true and botId=assistant, got %#v", asyncReq)
	}
	syncReq := gotByGoal["quick check"]
	if gotAsync, _ := syncReq["async"].(bool); gotAsync {
		t.Fatalf("expected sync request not to carry async=true, got %#v", syncReq)
	}

	// computer_use workers must still be blocked from calling desktop_task even with async=true.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	var cuOut bytes.Buffer
	cuSrv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	cuIn := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"nested","async":true}}}` + "\n"
	if err := cuSrv.ServeStdio(context.Background(), strings.NewReader(cuIn), &cuOut); err != nil {
		t.Fatalf("ServeStdio(computer_use) failed: %v", err)
	}
	if !strings.Contains(cuOut.String(), `"isError":true`) || !strings.Contains(cuOut.String(), "computer-use worker") {
		t.Fatalf("expected computer_use to reject async desktop_task, got: %s", cuOut.String())
	}
}

func TestOpenStageAndSendCardSchemaSync(t *testing.T) {
	srv := NewServer("http://127.0.0.1:1", "assistant")
	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	var resp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	foundStage := false
	foundCard := false
	foundSecret := false
	foundTakeover := false
	foundRecallMem := false
	foundSaveMem := false
	totalDescChars := 0
	for _, tool := range resp.Result.Tools {
		totalDescChars += len(tool.Description)
		switch tool.Name {
		case "request_secret":
			foundSecret = true
			if !strings.Contains(tool.Description, "CALL THIS PROACTIVELY AND DIRECTLY") {
				t.Fatalf("request_secret description missing proactive guidance: %q", tool.Description)
			}
		case "request_takeover":
			foundTakeover = true
			if !strings.Contains(tool.Description, "call request_secret first") {
				t.Fatalf("request_takeover description should steer username/password and OTP to request_secret first: %q", tool.Description)
			}
		case "recall_memory":
			foundRecallMem = true
			if !strings.Contains(tool.Description, "Proactively check") {
				t.Fatalf("recall_memory description missing proactive guidance: %q", tool.Description)
			}
		case "save_memory":
			foundSaveMem = true
			if !strings.Contains(tool.Description, "Call directly") {
				t.Fatalf("save_memory description missing proactive guidance: %q", tool.Description)
			}
		case "open_stage":
			foundStage = true
			props, _ := tool.InputSchema["properties"].(map[string]any)
			if _, ok := props["terminalId"]; !ok {
				t.Fatalf("open_stage missing terminalId property")
			}
			kindObj, _ := props["kind"].(map[string]any)
			rawEnum, _ := kindObj["enum"].([]any)
			want := protocol.StageKinds()
			if len(rawEnum) != len(want) {
				t.Fatalf("open_stage kind enum = %v, want %v", rawEnum, want)
			}
			for i, w := range want {
				if rawEnum[i] != w {
					t.Fatalf("open_stage kind enum[%d] = %v, want %q", i, rawEnum[i], w)
				}
			}
		case "send_card":
			foundCard = true
			if !strings.Contains(tool.Description, "kind='choice' or 'confirm'") {
				t.Fatalf("send_card description missing choice/confirm guidance: %q", tool.Description)
			}
			props, _ := tool.InputSchema["properties"].(map[string]any)
			settingsObj, _ := props["settings"].(map[string]any)
			desc, _ := settingsObj["description"].(string)
			if !strings.Contains(desc, protocol.CardSettingKeysDescription()) {
				t.Fatalf("send_card settings description drifted from protocol.CardSettingKeysDescription(): %q", desc)
			}
		}
	}
	if !foundStage || !foundCard || !foundSecret || !foundTakeover || !foundRecallMem || !foundSaveMem {
		t.Fatalf("expected core tools in tools/list (stage=%v card=%v secret=%v takeover=%v recallMem=%v saveMem=%v)", foundStage, foundCard, foundSecret, foundTakeover, foundRecallMem, foundSaveMem)
	}
	const maxCoreToolDescChars = 5500
	if totalDescChars > maxCoreToolDescChars {
		t.Fatalf("core MCP tool descriptions grew to %d chars (budget <= %d); keep detailed guidance in progressive skills", totalDescChars, maxCoreToolDescChars)
	}
}

func TestMCPDesktopAndTaskToolsOmitAndIgnoreTimeoutSec(t *testing.T) {
	var (
		mu       sync.Mutex
		gotPaths = map[string]map[string]any{}
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		gotPaths[r.URL.Path] = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"taskId":"tsk_1","status":"queued","target":"local","mode":"desktop","delivery":"wake","message":"started"}`))
	}))
	defer api.Close()

	srv := NewServer(api.URL, "assistant")
	var listOut bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &listOut); err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(listOut.Bytes()), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	for _, tool := range listResp.Result.Tools {
		switch tool.Name {
		case "desktop_task", "task_spawn", "ripple_add_members":
			props, _ := tool.InputSchema["properties"].(map[string]any)
			if _, has := props["timeoutSec"]; has {
				t.Fatalf("tool %q must not advertise timeoutSec in MCP schema", tool.Name)
			}
		}
	}

	calls := strings.Join([]string{
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"open app","async":true,"timeoutSec":300}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"run tests","timeoutSec":300}}}`,
	}, "\n") + "\n"
	var callOut bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(calls), &callOut); err != nil {
		t.Fatalf("tools/call: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if got := gotPaths["/api/desktop/task"]["timeoutSec"]; got != nil && got != float64(0) {
		t.Fatalf("expected desktop_task MCP call to omit/zero timeoutSec, got %#v", got)
	}
	if got := gotPaths["/api/tasks"]["timeoutSec"]; got != nil && got != float64(0) {
		t.Fatalf("expected task_spawn MCP call to omit/zero timeoutSec, got %#v", got)
	}
}
