package mcp

import (
	"bot-hub/internal/protocol"
	"bufio"
	"bytes"
	"cmp"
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
	tbFailIf(t, len(got) != len(want), "expected %d tools (%v), got %d (%v)", len(want), want, len(got), got)
	wantSet := make(map[string]bool, len(want))
	for _, n := range want {
		wantSet[n] = true
	}
	for _, n := range got {
		tbFailIf(t, !wantSet[n], "unexpected tool %q in %v (want %v)", n, got, want)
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
	input := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"researcher","message":"hi"}}}`, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"node_exec","arguments":{"command":"uname"}}}`, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"check repo"}}}`, ""}, "\n")
	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetCore})
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	byID, _ := responsesByID(t, out.String())
	tbLazyF(t, len(byID) != 5, "expected 5 JSON-RPC responses, got %d:\n%s", func() []any { return []any{len(byID), out.String()} })
	tbLazyF(t, !strings.Contains(byID["1"], `"name":"pebble"`), "expected serverInfo.name=pebble in initialize response:\n%s", func() []any { return []any{byID["1"]} })
	got := parseListedToolNames(t, byID["2"])
	assertToolSetEquals(t, got, CoreToolNames())
	tbLazyF(t, !strings.Contains(byID["3"], "Reply from bot:researcher"), "expected message_bot reply, got %s", func() []any { return []any{byID["3"]} })
	tbLazyF(t, !strings.Contains(byID["4"], "compat-exec") || strings.Contains(byID["4"], `"isError":true`), "expected hidden node_exec callable in core mode, got %s", func() []any { return []any{byID["4"]} })
	tbLazyF(t, !strings.Contains(byID["5"], "tsk_compat") || strings.Contains(byID["5"], `"isError":true`), "expected hidden task_spawn callable in core mode, got %s", func() []any { return []any{byID["5"]} })
}
func TestMCPFullToolsetEnvAndOption(t *testing.T) {
	listReq := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}` + "\n"
	t.Setenv("PEBBLE_MCP_TOOLSET", "full")
	var outEnv bytes.Buffer
	tbMust(t, NewServer("http://127.0.0.1:1", "assistant").ServeStdio(context.Background(), strings.NewReader(listReq), &outEnv))
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outEnv.String())), FullToolNames())
	var outOverride bytes.Buffer
	srvCore := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "assistant", Toolset: ToolsetCore})
	tbMust(t, srvCore.ServeStdio(context.Background(), strings.NewReader(listReq), &outOverride))
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outOverride.String())), CoreToolNames())
	t.Setenv("PEBBLE_MCP_TOOLSET", "")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	var outFullApprove bytes.Buffer
	srvFull := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "assistant", Toolset: "FULL"})
	tbMust(t, srvFull.ServeStdio(context.Background(), strings.NewReader(listReq), &outFullApprove))
	want19 := append(FullToolNames(), "task_approve")
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outFullApprove.String())), want19)
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	var outEmptyBot bytes.Buffer
	srvEmptyBot := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", Toolset: ToolsetFull})
	tbMust(t, srvEmptyBot.ServeStdio(context.Background(), strings.NewReader(listReq), &outEmptyBot))
	assertToolSetEquals(t, parseListedToolNames(t, strings.TrimSpace(outEmptyBot.String())), FullToolNames())
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	var outCU bytes.Buffer
	srvCU := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "assistant", Toolset: ToolsetFull})
	tbMust(t, srvCU.ServeStdio(context.Background(), strings.NewReader(listReq), &outCU))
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
	tbMust(t, os.MkdirAll(ctxDir, 0o700))
	ctxJSON := tbVal(json.Marshal(map[string]any{"version": 1, "hubUrl": api.URL, "botId": "ws-bot", "configPath": filepath.Join(wsDir, "bots.json"), "apiToken": "ws-secret-tok"}))(t)
	tbMust(t, os.WriteFile(filepath.Join(ctxDir, "context.json"), ctxJSON, 0o600))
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
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	tbLazyF(t, !strings.Contains(out.String(), "Message sent to user (id=msg_ws, attachments=0)"), "expected send_message via .pebble/context.json to succeed, got:\n%s", func() []any { return []any{out.String()} })
	tbFailIf(t, gotAuth != "Bearer ws-secret-tok" || gotPath != "/api/bots/ws-bot/outbound", "unexpected request from workspace context: auth=%q path=%q", gotAuth, gotPath)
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
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	tbLazyF(t, !strings.Contains(out.String(), "old context"), "unexpected recall_session output:\n%s", func() []any { return []any{out.String()} })
}
func TestMCPSearchHistoryTool(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/assistant/history":
			if q := r.URL.Query(); q.Get("query") != "cache ttl" || q.Get("callerBotId") != "assistant" || q.Get("limit") != "5" || q.Get("sessionId") != "ses_1" {
				http.Error(w, `{"error":"bad bot history query"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"query":"cache ttl","total":1,"returned":1,"hits":[{"messageId":"m1","sessionId":"ses_1","excerpt":"discussed cache ttl"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/history":
			if q := r.URL.Query(); q.Get("botId") != "*" || q.Get("query") != "deploy" || q.Get("callerBotId") != "assistant" {
				http.Error(w, `{"error":"bad wildcard history query"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"query":"deploy","total":1,"returned":1,"hits":[{"messageId":"m2","sessionId":"ses_2","botId":"ops","excerpt":"deploy done"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	input := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_history","arguments":{"query":"cache ttl","limit":5,"sessionId":"ses_1"}}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_history","arguments":{"query":"deploy","botId":"*"}}}`, ""}, "\n")
	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	byID, _ := responsesByID(t, out.String())
	tbLazyF(t, len(byID) != 2, "expected 2 responses, got %d:\n%s", func() []any { return []any{len(byID), out.String()} })
	tbLazyF(t, !strings.Contains(byID["1"], "discussed cache ttl"), "unexpected bot search_history output:\n%s", func() []any { return []any{byID["1"]} })
	tbLazyF(t, !strings.Contains(byID["2"], "deploy done"), "unexpected wildcard search_history output:\n%s", func() []any { return []any{byID["2"]} })
}
func TestMCPNodeToolsAndTokenRotation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"tok-v2"},"bots":[{"id":"assistant"}]}`), 0o600))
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
	srv, errCh := NewServerWithConfig(api.URL, "assistant", cfgPath), make(chan error, 1)
	go func() {
		errCh <- srv.ServeStdio(context.Background(), inR, outW)
		_ = outW.Close()
	}()
	br := bufio.NewReader(outR)
	tbMust(t, tbDrop1(io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"node_exec","arguments":{"command":"uname"}}}`+"\n")))
	line1 := tbVal(br.ReadString('\n'))(t, "read first response: %v")
	tbMust(t, tbDrop1(io.WriteString(inW, strings.Join([]string{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"node_file","arguments":{"op":"read","path":"~/a.txt"}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"request_takeover","arguments":{"reason":"Please scan QR login"}}}`, ""}, "\n"))))
	_ = inW.Close()
	rest := tbVal(io.ReadAll(br))(t, "read remaining responses: %v")
	tbMustf(t, <-errCh, "ServeStdio failed: %v")
	allOut := line1 + string(rest)
	byID, _ := responsesByID(t, allOut)
	tbFailIf(t, len(byID) != 3, "expected 3 responses, got %d:\n%s", len(byID), allOut)
	tbLazyF(t, authCalls.Load() != 1, "expected exactly 1 401 retry before caching fresh token, got %d", func() []any { return []any{authCalls.Load()} })
	tbFailIf(t, !strings.Contains(byID["1"], "ok-exec") || !strings.Contains(byID["2"], "file-body") || !strings.Contains(byID["3"], "Human completed QR login"), "unexpected node/takeover tool outputs:\n%s", allOut)
	takeoverMu.Lock()
	defer takeoverMu.Unlock()
	tbFailIf(t, gotTakeover["taskId"] != "tsk_desk" || gotTakeover["deviceId"] != "mac-mini", "expected takeover to propagate taskId and deviceId, got %#v", gotTakeover)
}
func TestMCPDesktopTaskAndStrictComputerUseAllowlist(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"desktopModel":"anthropic/claude-haiku-4-5","bots":[{"id":"assistant"}]}`), 0o600))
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
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/cards":
			_, _ = w.Write([]byte(`{"card":{"id":"card_cu","title":"Confirm submit","status":"pending"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/vault/items":
			_, _ = w.Write([]byte(`{"items":[{"id":"vlt_1","title":"GitHub","kind":"website_login"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/vault/checkout":
			_, _ = w.Write([]byte(`{"status":"checked_out","secretId":"sec_1","files":{"password":"/tmp/sec_1/password"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/vault/passkey/assert":
			_, _ = w.Write([]byte(`{"itemId":"vlt_pk1","rpId":"github.com","credentialId":"cred_1","signature":"sigB64"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/vault/otp":
			_, _ = w.Write([]byte(`{"itemId":"vlt_1","otpType":"totp","code":"123456","remainingSec":20,"period":30}`))
		default:
			unexpectedHit.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	mainInput := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"open Safari","mode":"browser"}}}`, ""}, "\n")
	var mainOut bytes.Buffer
	mainSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", ConfigPath: cfgPath, Toolset: ToolsetCore})
	tbMust(t, mainSrv.ServeStdio(context.Background(), strings.NewReader(mainInput), &mainOut))
	mainByID, _ := responsesByID(t, mainOut.String())
	tbLazyF(t, !strings.Contains(mainByID["1"], `"desktop_task"`) || !strings.Contains(mainByID["1"], `"browser"`), "expected desktop_task with mode=browser visible:\n%s", func() []any { return []any{mainByID["1"]} })
	tbLazyF(t, !strings.Contains(mainByID["2"], "opened Safari and logged in") || gotDesktopMode != "browser", "expected desktop_task output and mode=browser, got mode=%q line=%s", func() []any { return []any{gotDesktopMode, mainByID["2"]} })
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	blockedCalls := []string{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"hi"}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"ops","message":"hi"}}}`, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"p"}}}`, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task_status","arguments":{"taskId":"tsk_1"}}}`, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"task_read","arguments":{"taskId":"tsk_1"}}}`, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"task_send","arguments":{"taskId":"tsk_1","message":"m"}}}`, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"task_cancel","arguments":{"taskId":"tsk_1"}}}`, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_1","decision":"allow_once"}}}`, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"open_stage","arguments":{"kind":"desktop"}}}`, `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"recall_session","arguments":{"tail":5}}}`, `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"search_history","arguments":{"query":"x"}}}`, `{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"x"}}}`, `{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"read_memory","arguments":{"id":"mem_1"}}}`, `{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"save_memory","arguments":{"text":"x"}}}`, `{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"forget_memory","arguments":{"id":"mem_1"}}}`, `{"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"nested"}}}`}
	allowedCalls, cuInputs := []string{
		`{"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"name":"node_exec","arguments":{"command":"echo ok"}}}`,
		`{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"node_file","arguments":{"op":"read","path":"~/a.txt"}}}`,
		`{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"request_takeover","arguments":{"reason":"scan qr"}}}`,
		`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"send_card","arguments":{"title":"Confirm submit"}}}`,
		`{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"list_vault_items","arguments":{"query":"github"}}}`,
		`{"jsonrpc":"2.0","id":23,"method":"tools/call","params":{"name":"use_vault_item","arguments":{"itemId":"vlt_1"}}}`,
		`{"jsonrpc":"2.0","id":24,"method":"tools/call","params":{"name":"use_vault_passkey","arguments":{"rpId":"github.com","origin":"https://github.com","challenge":"Y2hhbGxlbmdl"}}}`,
		`{"jsonrpc":"2.0","id":25,"method":"tools/call","params":{"name":"get_vault_otp","arguments":{"domain":"github.com"}}}`,
	}, append([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`}, blockedCalls...)
	cuInputs = append(cuInputs, allowedCalls...)
	cuInputs = append(cuInputs, "")
	var cuOut bytes.Buffer
	cuSrv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	tbMust(t, cuSrv.ServeStdio(context.Background(), strings.NewReader(strings.Join(cuInputs, "\n")), &cuOut))
	cuByID, _ := responsesByID(t, cuOut.String())
	tbLazyF(t, len(cuByID) != 1+len(blockedCalls)+len(allowedCalls), "unexpected response count %d:\n%s", func() []any { return []any{len(cuByID), cuOut.String()} })
	assertToolSetEquals(t, parseListedToolNames(t, cuByID["1"]), ComputerUseToolNames())
	for id := 2; id <= 1+len(blockedCalls); id++ {
		line := cuByID[strconv.Itoa(id)]
		tbFailIf(t, !strings.Contains(line, `"isError":true`) || !strings.Contains(line, "computer-use worker"), "expected computer_use to reject call id=%d, got: %s", id, line)
	}
	tbLazyF(t, unexpectedHit.Load() != 0, "blocked computer_use calls must not hit Hub HTTP API, got %d hits", func() []any { return []any{unexpectedHit.Load()} })
	for id := 2 + len(blockedCalls); id < 2+len(blockedCalls)+len(allowedCalls); id++ {
		line := cuByID[strconv.Itoa(id)]
		tbFailIf(t, strings.Contains(line, `"isError":true`), "expected allowed computer_use call id=%d to succeed, got: %s", id, line)
	}
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("BOT_HUB_MCP_ROLE", "computer_use")
	legacySrv := NewServerWithConfig(api.URL, "assistant", cfgPath)
	tbFailIf(t, !legacySrv.client.Policy().IsComputerUse(), "expected legacy BOT_HUB_MCP_ROLE fallback to activate computer_use policy")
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
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	tbLazyF(t, !strings.Contains(out.String(), "Message sent to user (id=msg_1, attachments=2)"), "unexpected send_message output:\n%s", func() []any { return []any{out.String()} })
	if imgs, ok := gotBody["images"].([]any); !ok || len(imgs) != 2 {
		t.Fatalf("expected 2 images forwarded, got %#v", gotBody["images"])
	}
	if files, ok := gotBody["files"].([]any); !ok || len(files) != 2 {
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
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	tbLazyF(t, !strings.Contains(out.String(), "card_1"), "unexpected send_card output:\n%s", func() []any { return []any{out.String()} })
	tbFailIf(t, gotBody["title"] != "Pick model" || gotBody["kind"] != "config", "unexpected send_card payload: %#v", gotBody)
	gotBody = nil
	out.Reset()
	settingsInput := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_card","arguments":{"kind":"settings","title":"Browser submodel","settings":[{"key":"desktop.harness","value":"agy"},{"key":"desktop.model","value":"gemini-flash"}]}}}` + "\n"
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(settingsInput), &out), "ServeStdio settings card failed: %v")
	rawSettings, ok := gotBody["settings"].([]any)
	tbFailIf(t, !ok || len(rawSettings) != 2 || gotBody["kind"] != "settings", "unexpected settings send_card payload: %#v", gotBody)
}
func TestMCPMemoryToolsAndComputerUseBlock(t *testing.T) {
	var memMu sync.Mutex
	var gotRecallQuery, gotReadPath, gotReadQuery string
	var gotSavePayload map[string]any
	var gotDeletePath, gotDeleteQuery string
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
			gotReadPath, gotReadQuery = r.URL.Path, r.URL.RawQuery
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
			gotDeletePath, gotDeleteQuery = r.URL.Path, r.URL.RawQuery
			memMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"id":"mem_1","action":"deleted"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	input := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"deploy","tags":["ops","prod"],"includeSessions":true,"limit":10}}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_memory","arguments":{"path":"MEMORY.md","startLine":1,"endLine":20}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"save_memory","arguments":{"text":"Use blue-green deploys","title":"Deploy policy","kind":"rule","tags":["ops"],"pin":true,"supersedes":"mem_1"}}}`, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"forget_memory","arguments":{"id":"mem_1","reason":"superseded","hardDelete":true}}}`, ""}, "\n")
	var out bytes.Buffer
	srv := NewServer(api.URL, "assistant")
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %d:\n%s", len(lines), out.String())
	}
	tbFailIf(t, !strings.Contains(gotRecallQuery, "compact=1") || !strings.Contains(gotRecallQuery, "callerBotId=assistant") || !strings.Contains(gotRecallQuery, "includeSessions=1") || !strings.Contains(gotRecallQuery, "tags=ops%2Cprod"), "unexpected recall_memory query: %q", gotRecallQuery)
	tbFailIf(t, gotReadPath != "/api/memory/_" || !strings.Contains(gotReadQuery, "path=MEMORY.md") || !strings.Contains(gotReadQuery, "botId=assistant") || !strings.Contains(gotReadQuery, "startLine=1"), "unexpected read_memory request: path=%q query=%q", gotReadPath, gotReadQuery)
	tbFailIf(t, gotSavePayload["scope"] != "bot" || gotSavePayload["botId"] != "assistant" || gotSavePayload["callerBotId"] != "assistant" || gotSavePayload["supersedes"] != "mem_1" || gotSavePayload["sourceAuthor"] != "agent" || gotSavePayload["pin"] != true, "unexpected save_memory payload: %#v", gotSavePayload)
	tbFailIf(t, gotDeletePath != "/api/memory/mem_1" || !strings.Contains(gotDeleteQuery, "hard=1") || !strings.Contains(gotDeleteQuery, "callerBotId=assistant"), "unexpected forget_memory request: path=%q query=%q", gotDeletePath, gotDeleteQuery)
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	cuSrv, cuInput := NewServer(api.URL, "assistant"), strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"x"}}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"save_memory","arguments":{"text":"x"}}}`, ""}, "\n")
	var cuOut bytes.Buffer
	tbMust(t, cuSrv.ServeStdio(context.Background(), strings.NewReader(cuInput), &cuOut))
	for _, line := range strings.Split(strings.TrimSpace(cuOut.String()), "\n") {
		tbFailIf(t, !strings.Contains(line, `"isError":true`), "expected computer_use to reject memory tool, got: %s", line)
	}
}
func TestMCPTaskToolsAndCoordinatorApproval(t *testing.T) {
	var taskMu sync.Mutex
	var gotSpawn, gotSend, gotApprove, gotAsyncMsg map[string]any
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
	tbMustf(t, NewServer(api.URL, "assistant").ServeStdio(context.Background(), strings.NewReader(denyInput), &denyOut), "ServeStdio deny failed: %v")
	tbLazyF(t, !strings.Contains(denyOut.String(), `"isError":true`) || !strings.Contains(denyOut.String(), "PEBBLE_COORDINATOR_CAN_APPROVE=1"), "expected task_approve rejected without PEBBLE_COORDINATOR_CAN_APPROVE=1, got: %s", func() []any { return []any{denyOut.String()} })
	tbFailIf(t, approveCalls.Load() != 0, "rejected task_approve must not reach HTTP endpoint")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	t.Setenv("PEBBLE_TASK_ID", "")
	input := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"audit repo","delivery":"wake","deviceId":"mac-mini","workspaceId":"repo","isolation":"worktree","includeDirty":false,"setupCmd":"go mod download"}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_status","arguments":{"taskId":"tsk_1"}}}`, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_read","arguments":{"taskId":"tsk_1","afterSeq":0}}}`, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task_send","arguments":{"taskId":"tsk_1","message":"more detail"}}}`, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"task_cancel","arguments":{"taskId":"tsk_1"}}}`, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_1","decision":"allow_once"}}}`, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"researcher","message":"bg check","async":true}}}`, ""}, "\n")
	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	byID, _ := responsesByID(t, out.String())
	tbLazyF(t, len(byID) != 8, "expected 8 responses, got %d:\n%s", func() []any { return []any{len(byID), out.String()} })
	tbLazyF(t, !strings.Contains(byID["1"], `"task_approve"`), "expected task_approve exposed when PEBBLE_COORDINATOR_CAN_APPROVE=1:\n%s", func() []any { return []any{byID["1"]} })
	tbFailIf(t, gotSpawn["prompt"] != "audit repo" || gotSpawn["delivery"] != "wake" || gotSpawn["deviceId"] != "mac-mini" || gotSpawn["workspaceId"] != "repo" || gotSpawn["isolation"] != "worktree" || gotSpawn["includeDirty"] != false || gotSpawn["setupCmd"] != "go mod download", "unexpected task_spawn payload: %#v", gotSpawn)
	var readResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID["4"]), &readResp); err != nil || len(readResp.Result.Content) == 0 || !strings.Contains(readResp.Result.Content[0].Text, `"events"`) || !strings.Contains(readResp.Result.Content[0].Text, `"tsk_1"`) {
		t.Fatalf("unexpected task_read output: %s", byID["4"])
	}
	tbFailIf(t, gotSend["message"] != "more detail", "unexpected task_send payload: %#v", gotSend)
	tbLazyF(t, !strings.Contains(byID["6"], "cancelled"), "unexpected task_cancel output: %s", func() []any { return []any{byID["6"]} })
	tbFailIf(t, gotApprove["decision"] != "allow_once" || gotApprove["callerBotId"] != "assistant", "unexpected task_approve payload: %#v", gotApprove)
	tbFailIf(t, gotAsyncMsg["async"] != true, "unexpected async message_bot payload: %#v", gotAsyncMsg)
	t.Setenv("PEBBLE_TASK_ID", "tsk_parent")
	gotSpawn = nil
	var subOut bytes.Buffer
	subSrv, subIn := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull}), `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"child work"}}}`+"\n"
	tbMustf(t, subSrv.ServeStdio(context.Background(), strings.NewReader(subIn), &subOut), "ServeStdio sub-bot failed: %v")
	tbFailIf(t, gotSpawn["parentTaskId"] != "tsk_parent", "expected parentTaskId=tsk_parent in sub-bot task_spawn, got %#v", gotSpawn)
}
func TestMCPPanicRecoveryAndOversizedFrameHandling(t *testing.T) {
	srv := NewServer("http://127.0.0.1:1", "assistant")
	srv.toolHandler = func(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
		if name == "boom_tool" {
			panic("unexpected nil deref")
		}
		return "ok:" + name, false
	}
	oversized := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ok_tool","arguments":{"pad":"` + strings.Repeat("x", defaultMaxRPCFrameBytes+128) + `"}}}`
	input := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"boom_tool","arguments":{}}}`, oversized, `{invalid json`, `{"jsonrpc":"2.0","id":4,"method":"initialize","params":{}}`, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ok_tool","arguments":{}}}`, ""}, "\n")
	var out bytes.Buffer
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed instead of recovering: %v")
	byID, nullLines := responsesByID(t, out.String())
	tbLazyF(t, len(byID) != 3 || len(nullLines) != 2, "expected 3 keyed + 2 null responses, got %d+%d:\n%s", func() []any { return []any{len(byID), len(nullLines), out.String()} })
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
	tbMustf(t, json.Unmarshal([]byte(byID["4"]), &initResp), "decode initialize response: %v")
	wantVer := cmp.Or(strings.TrimSpace(protocol.AppVersion), "0.1.0")
	tbFailIf(t, initResp.Result.ServerInfo.Version != wantVer, "serverInfo.version = %q, want %q", initResp.Result.ServerInfo.Version, wantVer)
	tbLazyF(t, !strings.Contains(byID["5"], `"ok:ok_tool"`) || strings.Contains(byID["5"], `"isError":true`), "expected subsequent tool call to succeed after panic & oversized frame, got: %s", func() []any { return []any{byID["5"]} })
}
func TestMCPLiveCoordinatorApproveToggleWithoutRestart(t *testing.T) {
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	var canApprove atomic.Bool
	var botHits, approveCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/coord-bot":
			botHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "coord-bot", "coordinatorCanApprove": canApprove.Load()})
		case r.Method == http.MethodPost && r.URL.Path == "/api/approvals/apr_dyn/reply":
			approveCalls.Add(1)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "coord-bot", Toolset: ToolsetFull})
	runRPC := func(line string) string {
		var out bytes.Buffer
		tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(line+"\n"), &out), "ServeStdio failed: %v")
		return strings.TrimSpace(out.String())
	}
	// tools/list must stay immutable for the session lifetime and make zero live HTTP RPCs.
	listOff := runRPC(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	tbFailIf(t, strings.Contains(listOff, `"task_approve"`), "expected task_approve hidden when frozen coordinatorCanApprove=false:\n%s", listOff)
	tbFailIf(t, botHits.Load() != 0, "tools/list must not call live /api/bots RPC, got %d hits", botHits.Load())
	if callOff := runRPC(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_dyn","decision":"allow_once"}}}`); !strings.Contains(callOff, `"isError":true`) || approveCalls.Load() != 0 {
		t.Fatalf("expected task_approve blocked when Hub coordinatorCanApprove=false, got %s (calls=%d)", callOff, approveCalls.Load())
	}
	canApprove.Store(true)
	hitsBeforeList := botHits.Load()
	listOn := runRPC(`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`)
	tbFailIf(t, botHits.Load() != hitsBeforeList, "tools/list must not call live /api/bots RPC after Hub toggle, hits=%d->%d", hitsBeforeList, botHits.Load())
	tbFailIf(t, strings.Contains(listOn, `"task_approve"`), "tools/list must remain immutable mid-session to preserve KV cache:\n%s", listOn)
	if callOn := runRPC(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_dyn","decision":"allow_once"}}}`); strings.Contains(callOn, `"isError":true`) || approveCalls.Load() != 1 {
		t.Fatalf("expected task_approve to succeed after Hub enables coordinatorCanApprove, got %s (calls=%d)", callOn, approveCalls.Load())
	}
	canApprove.Store(false)
	hitsBeforeList2 := botHits.Load()
	listOffAgain := runRPC(`{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{}}`)
	tbFailIf(t, botHits.Load() != hitsBeforeList2, "tools/list must not call live /api/bots RPC on second Hub toggle")
	tbFailIf(t, strings.Contains(listOffAgain, `"task_approve"`), "expected task_approve still hidden in immutable tools/list:\n%s", listOffAgain)
	if callOffAgain := runRPC(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"task_approve","arguments":{"approvalId":"apr_dyn","decision":"allow_once"}}}`); !strings.Contains(callOffAgain, `"isError":true`) || approveCalls.Load() != 1 {
		t.Fatalf("expected task_approve blocked again after Hub disables coordinatorCanApprove, got %s (calls=%d)", callOffAgain, approveCalls.Load())
	}
}
func TestMCPToolsListImmutableAcrossEnvMutation(t *testing.T) {
	t.Setenv("PEBBLE_MCP_TOOLSET", "full")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	t.Setenv("PEBBLE_RIPPLE_ID", "")
	srvFull := NewServer("http://127.0.0.1:1", "coord-bot")
	ctx := context.Background()
	first := srvFull.visibleToolsJSON(ctx)
	tbFailIf(t, !strings.Contains(string(first), `"task_approve"`), "expected task_approve frozen at startup when PEBBLE_COORDINATOR_CAN_APPROVE=1")
	// Mutating env mid-session must not change the frozen tool schema.
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_MCP_TOOLSET", "core")
	t.Setenv("PEBBLE_RIPPLE_ID", "rip_late")
	second := srvFull.visibleToolsJSON(ctx)
	tbFailIf(t, !bytes.Equal(first, second), "visibleToolsJSON mutated after mid-session env change")
	var foundApprove bool
	for _, def := range srvFull.visibleTools(ctx) {
		if def["name"] == "task_approve" {
			foundApprove = true
			break
		}
	}
	tbFailIf(t, !foundApprove, "visibleTools must match frozen visibleToolsJSON with task_approve")

	// Core toolset with PEBBLE_RIPPLE_ID frozen at startup stays stable even if env is cleared later.
	t.Setenv("PEBBLE_MCP_TOOLSET", "core")
	t.Setenv("PEBBLE_RIPPLE_ID", "rip_123")
	srvRipple := NewServer("http://127.0.0.1:1", "worker-bot")
	r1 := srvRipple.visibleToolsJSON(ctx)
	tbFailIf(t, !strings.Contains(string(r1), `"ripple_post"`) || !strings.Contains(string(r1), `"ripple_read"`), "expected ripple tools frozen in core ripple session")
	t.Setenv("PEBBLE_RIPPLE_ID", "")
	r2 := srvRipple.visibleToolsJSON(ctx)
	tbFailIf(t, !bytes.Equal(r1, r2), "visibleToolsJSON mutated after PEBBLE_RIPPLE_ID cleared mid-session")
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
		srv, errCh := NewServer("http://127.0.0.1:1", "assistant"), make(chan error, 1)
		go func() { errCh <- srv.ServeStdio(ctx, inR, outW) }()
		tbMustf(t, tbDrop1(io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")), "write ping: %v")
		line, err := bufio.NewReader(outR).ReadString('\n')
		tbFailIf(t, err != nil || !strings.Contains(line, `"id":1`), "ping response = %q err=%v", line, err)
		cancel()
		select {
		case err := <-errCh:
			tbFailIf(t, !errors.Is(err, context.Canceled), "ServeStdio err = %v, want context.Canceled", err)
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
		started, toolCanceled, srv := make(chan struct{}), make(chan error, 1), NewServer("http://127.0.0.1:1", "assistant")
		srv.toolHandler = func(ctx context.Context, name string, _ json.RawMessage) (string, bool) {
			close(started)
			<-ctx.Done()
			toolCanceled <- ctx.Err()
			return "canceled", true
		}
		ctx, cancel := context.WithCancel(context.Background())
		var out bytes.Buffer
		errCh := make(chan error, 1)
		go func() { errCh <- srv.ServeStdio(ctx, inR, &out) }()
		tbMustf(t, tbDrop1(io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slow_tool","arguments":{}}}`+"\n")), "write tool call: %v")
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("tool handler did not start")
		}
		cancel()
		select {
		case terr := <-toolCanceled:
			tbFailIf(t, !errors.Is(terr, context.Canceled), "tool ctx err = %v, want context.Canceled", terr)
		case <-time.After(2 * time.Second):
			t.Fatal("tool handler did not receive cancellation")
		}
		select {
		case err := <-errCh:
			tbFailIf(t, !errors.Is(err, context.Canceled), "ServeStdio err = %v, want context.Canceled", err)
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
	run := func(t *testing.T, taskID, taskKind, toolset, input string) map[string]string {
		t.Helper()
		t.Setenv("PEBBLE_TASK_ID", taskID)
		t.Setenv("PEBBLE_TASK_KIND", taskKind)
		var out bytes.Buffer
		srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: toolset})
		tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
		byID, _ := responsesByID(t, out.String())
		return byID
	}
	req := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"hi user"}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"message_bot","arguments":{"botId":"researcher","message":"ping"}}}`, ""}, "\n")
	byID := run(t, "tsk_sub_1", "worker", ToolsetCore, req)
	listed := parseListedToolNames(t, byID["1"])
	for _, name := range listed {
		tbFailIf(t, name == "send_message", "expected send_message hidden for interactive sub-bot, got %v", listed)
	}
	tbLazyF(t, !strings.Contains(byID["2"], `"isError":true`) || !strings.Contains(byID["2"], "unavailable in sub-bot sessions"), "expected send_message rejected for sub-bot, got: %s", func() []any { return []any{byID["2"]} })
	tbFailIf(t, outboundCalls.Load() != 0, "rejected send_message must not call outbound endpoint")
	tbLazyF(t, strings.Contains(byID["3"], `"isError":true`) || !strings.Contains(byID["3"], "Reply from bot:researcher"), "expected non-send_message tool to remain callable for sub-bot, got: %s", func() []any { return []any{byID["3"]} })
	fullByID := run(t, "tsk_sub_2", "worker", ToolsetFull, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n")
	for _, name := range parseListedToolNames(t, fullByID["1"]) {
		tbFailIf(t, name == "send_message", "expected send_message hidden in full toolset for sub-bot")
	}
	rtByID, foundSend := run(t, "tsk_rt_1", "routine", ToolsetCore, req), false
	for _, name := range parseListedToolNames(t, rtByID["1"]) {
		tbIf(name == "send_message", func() { foundSend = true })
	}
	tbFailIf(t, !foundSend, "expected send_message visible for routine task")
	tbLazyF(t, strings.Contains(rtByID["2"], `"isError":true`) || outboundCalls.Load() != 1, "expected send_message allowed for routine task, got: %s (calls=%d)", func() []any { return []any{rtByID["2"], outboundCalls.Load()} })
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
	coordInput := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_diff","arguments":{"taskId":"tsk_1"}}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_land","arguments":{"taskId":"tsk_1","removeWorktree":true}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_rollback","arguments":{"taskId":"tsk_1","removeWorktree":true}}}`, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task_update","arguments":{"taskId":"tsk_1","harness":"codex","model":"gpt-5","permissionMode":"ask"}}}`, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ripple_start","arguments":{"title":"Title Only","workdir":"/repo","targetBranch":"feat/int","setupCmd":"npm ci"}}}`, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"ripple_add","arguments":{"rippleId":"rip_1","alias":"fix","tasks":["pkg/a","pkg/b"],"setupCmd":"go mod download"}}}`, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"ripple_close","arguments":{"rippleId":"rip_1","summary":"done"}}}`, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"ripple_close","arguments":{"rippleId":"rip_1","summary":"no-clean","cleanupWorktrees":false}}}`, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"ripple_close","arguments":{"rippleId":"rip_1","summary":"force-clean","forceCleanupWorktrees":true}}}`, ""}, "\n")
	var out bytes.Buffer
	coordSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
	tbMustf(t, coordSrv.ServeStdio(context.Background(), strings.NewReader(coordInput), &out), "ServeStdio coordinator failed: %v")
	byID, _ := responsesByID(t, out.String())
	tbLazyF(t, len(byID) != 9, "expected 9 responses, got %d:\n%s", func() []any { return []any{len(byID), out.String()} })
	tbLazyF(t, strings.Contains(byID["1"], `"isError":true`) || !strings.Contains(byID["1"], "a.go"), "unexpected task_diff output: %s", func() []any { return []any{byID["1"]} })
	tbLazyF(t, !strings.Contains(byID["2"], `"isError":true`) || !strings.Contains(byID["2"], "land_conflict") || !strings.Contains(byID["2"], "conflicts"), "expected structured 409 JSON from task_land, got: %s", func() []any { return []any{byID["2"]} })
	tbLazyF(t, strings.Contains(byID["3"], `"isError":true`) || !strings.Contains(byID["3"], "rolledBack"), "unexpected task_rollback output: %s", func() []any { return []any{byID["3"]} })
	tbLazyF(t, strings.Contains(byID["4"], `"isError":true`) || gotTaskUpdate["harness"] != "codex" || gotTaskUpdate["permissionMode"] != "ask", "unexpected task_update output=%s payload=%#v", func() []any { return []any{byID["4"], gotTaskUpdate} })
	tbLazyF(t, strings.Contains(byID["5"], `"isError":true`) || gotRippleStart["title"] != "Title Only" || gotRippleStart["workdir"] != "/repo" || gotRippleStart["targetBranch"] != "feat/int" || gotRippleStart["setupCmd"] != "npm ci", "unexpected ripple_start output=%s payload=%#v", func() []any { return []any{byID["5"], gotRippleStart} })
	tbLazyF(t, strings.Contains(byID["6"], `"isError":true`) || gotRippleAdd["alias"] != "fix" || gotRippleAdd["setupCmd"] != "go mod download", "unexpected ripple_add output=%s payload=%#v", func() []any { return []any{byID["6"], gotRippleAdd} })
	closesBySummary := make(map[string]map[string]any, len(gotRippleCloses))
	for _, c := range gotRippleCloses {
		if s, ok := c["summary"].(string); ok {
			closesBySummary[s] = c
		}
	}
	tbFailIf(t, len(closesBySummary) != 3 || closesBySummary["done"]["cleanupWorktrees"] != true || closesBySummary["done"]["forceCleanupWorktrees"] != nil || closesBySummary["no-clean"]["cleanupWorktrees"] != nil || closesBySummary["force-clean"]["cleanupWorktrees"] != true || closesBySummary["force-clean"]["forceCleanupWorktrees"] != true, "unexpected ripple_close payloads: %#v", gotRippleCloses)
	t.Setenv("PEBBLE_TASK_ID", "tsk_worker_1")
	hitsBefore, coordOnlyTools, reqs := hitCount.Load(), []string{"ripple_start", "ripple_add", "ripple_model", "ripple_land", "ripple_retire", "ripple_close", "task_land", "task_rollback", "task_cancel", "task_update"}, []string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`}
	for idx, name := range coordOnlyTools {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": idx + 2, "method": "tools/call", "params": map[string]any{"name": name, "arguments": map[string]any{}}})
		reqs = append(reqs, string(raw))
	}
	var subOut bytes.Buffer
	subSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
	tbMustf(t, subSrv.ServeStdio(context.Background(), strings.NewReader(strings.Join(reqs, "\n")+"\n"), &subOut), "ServeStdio sub-bot failed: %v")
	subByID, _ := responsesByID(t, subOut.String())
	listed := parseListedToolNames(t, subByID["1"])
	listedSet := make(map[string]bool, len(listed))
	for _, n := range listed {
		listedSet[n] = true
	}
	for i, name := range coordOnlyTools {
		tbFailIf(t, listedSet[name], "expected coordinator-only tool %q hidden from sub-bot tools/list", name)
		line := subByID[strconv.Itoa(i+2)]
		tbFailIf(t, !strings.Contains(line, `"isError":true`) || !strings.Contains(line, "requires coordinator scope"), "expected sub-bot call to %q rejected, got: %s", name, line)
	}
	tbLazyF(t, hitCount.Load() != hitsBefore, "rejected coordinator-only sub-bot calls must not reach HTTP hub (hits increased by %d)", func() []any { return []any{hitCount.Load() - hitsBefore} })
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
	started, release, canceled := make(chan string, 4), make(chan struct{}), make(chan string, 4)
	var inFlight, maxInFlight atomic.Int32
	srv := NewServer("http://127.0.0.1:1", "assistant")
	srv.toolHandler = func(ctx context.Context, name string, _ json.RawMessage) (string, bool) {
		cur := inFlight.Add(1)
		for {
			if prev := maxInFlight.Load(); cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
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
		tbMustf(t, tbDrop1(io.WriteString(inW, s+"\n")), "write stdin: %v")
	}
	br := bufio.NewReader(outR)
	readLine := func() string {
		t.Helper()
		ch, rerrCh := make(chan string, 1), make(chan error, 1)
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
	tbLazyF(t, maxInFlight.Load() < 3, "expected >=3 concurrent tool executions, got %d", func() []any { return []any{maxInFlight.Load()} })
	writeLine(`{"jsonrpc":"2.0","id":"ping-1","method":"ping"}`)
	if pingLine := readLine(); !strings.Contains(pingLine, `"id":"ping-1"`) || !strings.Contains(pingLine, `"result":{}`) {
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
	tbFailIf(t, !gotCanceled["slow_a"] || !gotCanceled["slow_c"], "expected slow_a and slow_c cancelled, got %v", gotCanceled)
	close(release)
	_ = inW.Close()
	respB := readLine()
	tbFailIf(t, !strings.Contains(respB, `"id":"req-b"`) || !strings.Contains(respB, `"done:slow_b"`), "expected slow_b response after release, got: %s", respB)
	tbMustf(t, <-errCh, "ServeStdio returned error on clean EOF: %v")
}
func TestServeStdioBoundedConcurrencyAndSerializedWriter(t *testing.T) {
	const limit = 3
	const total = 18
	var inFlight, maxInFlight atomic.Int32
	gate, filled, srv := make(chan struct{}), make(chan struct{}), NewServer("http://127.0.0.1:1", "assistant")
	srv.maxConcurrent = limit
	srv.toolHandler = func(ctx context.Context, name string, _ json.RawMessage) (string, bool) {
		cur := inFlight.Add(1)
		for {
			if prev := maxInFlight.Load(); cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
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
	go func() { errCh <- srv.ServeStdio(context.Background(), inR, &outBuf) }()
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
	tbMustf(t, tbDrop1(io.WriteString(inW, `{"jsonrpc":"2.0","id":"ping-busy","method":"ping"}`+"\n")), "write ping: %v")
	_ = inW.Close()
	close(gate)
	tbMustf(t, <-errCh, "ServeStdio failed: %v")
	if got := maxInFlight.Load(); got > limit {
		t.Fatalf("max concurrent tool calls = %d, exceeds bound %d", got, limit)
	}
	byID, nullLines := responsesByID(t, outBuf.String())
	tbFailIf(t, len(nullLines) != 0 || len(byID) != total+1, "expected %d clean JSON-RPC responses, got %d (null=%d)", total+1, len(byID), len(nullLines))
	tbLazyF(t, !strings.Contains(byID[`"ping-busy"`], `"result":{}`), "expected ping-busy response, got: %s", func() []any { return []any{byID[`"ping-busy"`]} })
	for i := 1; i <= total; i++ {
		line := byID[strconv.Itoa(i)]
		tbFailIf(t, !strings.Contains(line, fmt.Sprintf(`"t%d:`, i)), "missing or corrupted response for id=%d: %s", i, line)
	}
}
func TestMCPDesktopTaskAsyncParameterAndResponse(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"desktopModel":"anthropic/claude-haiku-4-5","bots":[{"id":"assistant"}]}`), 0o600))
	var mu sync.Mutex
	var gotByGoal = make(map[string]map[string]any)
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
				deliv = cmp.Or(deliv, "wake")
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
	input := strings.Join([]string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"export report","mode":"desktop","nodeId":"local","async":true}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"quick check","mode":"browser","async":false}}}`, ""}, "\n")
	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", ConfigPath: cfgPath, Toolset: ToolsetCore})
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out), "ServeStdio failed: %v")
	byID, _ := responsesByID(t, out.String())
	tbLazyF(t, !strings.Contains(byID["1"], `"desktop_task"`) || !strings.Contains(byID["1"], `"async"`) || !strings.Contains(byID["1"], `"delivery"`), "expected desktop_task schema to expose async and delivery parameters:\n%s", func() []any { return []any{byID["1"]} })
	assertToolSetEquals(t, parseListedToolNames(t, byID["1"]), CoreToolNames())
	var asyncCallResp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	tbMustf(t, json.Unmarshal([]byte(byID["2"]), &asyncCallResp), "unmarshal async call resp: %v")
	tbLazyF(t, asyncCallResp.Result.IsError || len(asyncCallResp.Result.Content) == 0, "expected async desktop_task to succeed, got: %s", func() []any { return []any{byID["2"]} })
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
	tbFailIf(t, payload.TaskID != "tsk_desk_async_1" || payload.Status != "queued" || payload.Target != "local" || payload.Mode != "desktop" || payload.Delivery != "wake" || payload.Message == "", "unexpected async desktop_task payload: %+v", payload)
	tbLazyF(t, !strings.Contains(byID["3"], "sync completed"), "expected sync desktop_task to return text directly, got: %s", func() []any { return []any{byID["3"]} })
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(gotByGoal) != 2, "expected 2 HTTP desktop_task calls, got %d (%#v)", len(gotByGoal), gotByGoal)
	asyncReq := gotByGoal["export report"]
	if gotAsync, _ := asyncReq["async"].(bool); !gotAsync || asyncReq["botId"] != "assistant" {
		t.Fatalf("expected async request to carry async=true and botId=assistant, got %#v", asyncReq)
	}
	syncReq := gotByGoal["quick check"]
	if gotAsync, _ := syncReq["async"].(bool); gotAsync {
		t.Fatalf("expected sync request not to carry async=true, got %#v", syncReq)
	}
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	var cuOut bytes.Buffer
	cuSrv, cuIn := NewServerWithConfig(api.URL, "assistant", cfgPath), `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"nested","async":true}}}`+"\n"
	tbMustf(t, cuSrv.ServeStdio(context.Background(), strings.NewReader(cuIn), &cuOut), "ServeStdio(computer_use) failed: %v")
	tbLazyF(t, !strings.Contains(cuOut.String(), `"isError":true`) || !strings.Contains(cuOut.String(), "computer-use worker"), "expected computer_use to reject async desktop_task, got: %s", func() []any { return []any{cuOut.String()} })
}
func TestOpenStageAndSendCardSchemaSync(t *testing.T) {
	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "assistant", Toolset: ToolsetCore})
	var out bytes.Buffer
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &out), "ServeStdio: %v")
	var resp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	tbMustf(t, json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp), "unmarshal tools/list: %v")
	foundStage, foundCard, foundSecret, foundTakeover, foundRecallMem, foundSaveMem, totalDescChars := false, false, false, false, false, false, 0
	for _, tool := range resp.Result.Tools {
		totalDescChars += len(tool.Description)
		switch tool.Name {
		case "request_secret":
			foundSecret = true
			tbLazyF(t, !strings.Contains(tool.Description, "Call this whenever a step needs credentials"), "request_secret description missing proactive guidance: %q", func() []any { return []any{tool.Description} })
		case "request_takeover":
			foundTakeover = true
			tbLazyF(t, !strings.Contains(tool.Description, "call request_secret first"), "request_takeover description should steer username/password and OTP to request_secret first: %q", func() []any { return []any{tool.Description} })
		case "recall_memory":
			foundRecallMem = true
			tbLazyF(t, !strings.Contains(tool.Description, "Proactively check"), "recall_memory description missing proactive guidance: %q", func() []any { return []any{tool.Description} })
		case "save_memory":
			foundSaveMem = true
			tbLazyF(t, !strings.Contains(tool.Description, "Call immediately"), "save_memory description missing proactive guidance: %q", func() []any { return []any{tool.Description} })
		case "open_stage":
			foundStage = true
			props, _ := tool.InputSchema["properties"].(map[string]any)
			if _, ok := props["terminalId"]; !ok {
				t.Fatalf("open_stage missing terminalId property")
			}
			kindObj, _ := props["kind"].(map[string]any)
			rawEnum, _ := kindObj["enum"].([]any)
			want := protocol.StageKinds()
			tbFailIf(t, len(rawEnum) != len(want), "open_stage kind enum = %v, want %v", rawEnum, want)
			for i, w := range want {
				tbFailIf(t, rawEnum[i] != w, "open_stage kind enum[%d] = %v, want %q", i, rawEnum[i], w)
			}
		case "send_card":
			foundCard = true
			tbLazyF(t, !strings.Contains(tool.Description, "kind='choice' or 'confirm'"), "send_card description missing choice/confirm guidance: %q", func() []any { return []any{tool.Description} })
			props, _ := tool.InputSchema["properties"].(map[string]any)
			settingsObj, _ := props["settings"].(map[string]any)
			desc, _ := settingsObj["description"].(string)
			tbFailIf(t, !strings.Contains(desc, protocol.CardSettingKeysDescription()), "send_card settings description drifted from protocol.CardSettingKeysDescription(): %q", desc)
		}
	}
	tbFailIf(t, !foundStage || !foundCard || !foundSecret || !foundTakeover || !foundRecallMem || !foundSaveMem, "expected core tools in tools/list (stage=%v card=%v secret=%v takeover=%v recallMem=%v saveMem=%v)", foundStage, foundCard, foundSecret, foundTakeover, foundRecallMem, foundSaveMem)
	const maxCoreToolDescChars = 5500
	tbFailIf(t, totalDescChars > maxCoreToolDescChars, "core MCP tool descriptions grew to %d chars (budget <= %d); keep detailed guidance in progressive skills", totalDescChars, maxCoreToolDescChars)
}
func TestMCPDesktopAndTaskToolsOmitAndIgnoreTimeoutSec(t *testing.T) {
	var mu sync.Mutex
	var gotPaths = map[string]map[string]any{}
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
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &listOut), "tools/list: %v")
	var listResp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	tbMustf(t, json.Unmarshal(bytes.TrimSpace(listOut.Bytes()), &listResp), "unmarshal tools/list: %v")
	for _, tool := range listResp.Result.Tools {
		switch tool.Name {
		case "desktop_task", "task_spawn", "ripple_add_members":
			props, _ := tool.InputSchema["properties"].(map[string]any)
			if _, has := props["timeoutSec"]; has {
				t.Fatalf("tool %q must not advertise timeoutSec in MCP schema", tool.Name)
			}
		}
	}
	calls := strings.Join([]string{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desktop_task","arguments":{"goal":"open app","async":true,"timeoutSec":300}}}`, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_spawn","arguments":{"prompt":"run tests","timeoutSec":300}}}`}, "\n") + "\n"
	var callOut bytes.Buffer
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(calls), &callOut), "tools/call: %v")
	mu.Lock()
	defer mu.Unlock()
	if got := gotPaths["/api/desktop/task"]["timeoutSec"]; got != nil && got != float64(0) {
		t.Fatalf("expected desktop_task MCP call to omit/zero timeoutSec, got %#v", got)
	}
	if got := gotPaths["/api/tasks"]["timeoutSec"]; got != nil && got != float64(0) {
		t.Fatalf("expected task_spawn MCP call to omit/zero timeoutSec, got %#v", got)
	}
}

func TestNoProactiveRefusalToolDescriptions(t *testing.T) {
	defs := toolDefinitions()
	byName := make(map[string]string, len(defs))
	for _, d := range defs {
		name, _ := d["name"].(string)
		desc, _ := d["description"].(string)
		byName[name] = desc
	}
	checks := map[string][]string{
		"task_approve": {
			"Escalate risky or uncertain requests",
			"send_card(kind='confirm')",
			"use decision='reject' only after explicit user rejection",
		},
		"desktop_task": {
			"State the full end-to-end goal directly",
			"request_secret, request_takeover, and send_card",
		},
		"request_takeover": {
			"any visual, hardware, or interactive screen blocker",
			"SSO/push verification",
			"OS prompts",
			"End your turn right after calling this",
		},
		"send_card": {
			"kind='settings'",
			"kind='choice' or 'confirm'",
		},
		"task_spawn": {
			"full end-to-end objective",
			"request_secret, request_takeover, and send_card",
		},
		"list_vault_items": {
			"no plaintext secrets",
			"call request_secret",
		},
		"use_vault_item": {
			"without exposing plaintext in LLM context",
			"Revoke the returned secretId when finished",
			"call request_secret",
			"forcePrompt=true",
		},
	}
	for toolName, wants := range checks {
		desc, ok := byName[toolName]
		tbFailIf(t, !ok, "missing tool definition for %q", toolName)
		for _, want := range wants {
			tbFailIf(t, !strings.Contains(desc, want), "tool %q description missing %q:\n%s", toolName, want, desc)
		}
		for _, banned := range []string{"NEVER", "Never refuse", "rather than refusing", "defensive stop clauses"} {
			tbFailIf(t, strings.Contains(desc, banned), "tool %q description should not contain defensive phrasing %q:\n%s", toolName, banned, desc)
		}
	}
}

func TestMCPSlimToolsetDefaultAndDiscovery(t *testing.T) {
	t.Setenv("PEBBLE_MCP_TOOLSET", "")
	t.Setenv("BOT_HUB_MCP_TOOLSET", "")
	if got := resolveToolset(""); got != ToolsetSlim {
		t.Fatalf("resolveToolset(\"\") = %q, want %q", got, ToolsetSlim)
	}
	hubStub := httptest.NewServer(http.NotFoundHandler())
	defer hubStub.Close()
	noHostMCP := filepath.Join(t.TempDir(), "no-host-mcp.json")
	srv := NewServerWithOptions(ServerOptions{HubURL: hubStub.URL, SelfBotID: "assistant", HostMCPConfigPath: noHostMCP, DisableRemoteMCP: true})
	var out bytes.Buffer
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"desktop_task","deferredOnly":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"send_card","deferredOnly":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"compact_context","deferredOnly":true}}}`,
		"",
	}, "\n")
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(reqs), &out), "ServeStdio: %v")
	byID, _ := responsesByID(t, out.String())
	listed := parseListedToolNames(t, byID["1"])
	assertToolSetEquals(t, listed, SlimToolNames())
	if !strings.Contains(byID["1"], `"name":"task_spawn"`) || !strings.Contains(byID["1"], `"name":"ripple_start"`) || !strings.Contains(byID["1"], `"name":"ripple_status"`) || !strings.Contains(byID["1"], `"name":"ripple_land"`) || !strings.Contains(byID["1"], `"name":"ripple_close"`) || !strings.Contains(byID["1"], `"name":"compact_context"`) || !strings.Contains(byID["1"], `"name":"expand_compact"`) {
		t.Fatalf("slim tools/list must expose task_spawn, ripple_start/status/land/close, compact_context and expand_compact directly, got: %s", byID["1"])
	}
	if len(byID["1"]) > 14500 {
		t.Fatalf("slim tools/list JSON = %d bytes, want <= 14500 bytes", len(byID["1"]))
	}
	// Sub-bot in default slim mode must not see coordinator-only ripple tools.
	t.Setenv("PEBBLE_TASK_ID", "tsk_slim_sub")
	subSrv := NewServerWithOptions(ServerOptions{HubURL: hubStub.URL, SelfBotID: "assistant", HostMCPConfigPath: noHostMCP, DisableRemoteMCP: true})
	var subOut bytes.Buffer
	tbMustf(t, subSrv.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &subOut), "sub ServeStdio: %v")
	subByID, _ := responsesByID(t, subOut.String())
	for _, forbidden := range []string{`"name":"ripple_start"`, `"name":"ripple_land"`, `"name":"ripple_close"`, `"name":"send_message"`} {
		if strings.Contains(subByID["1"], forbidden) {
			t.Fatalf("slim sub-bot tools/list must hide %s, got: %s", forbidden, subByID["1"])
		}
	}
	t.Setenv("PEBBLE_TASK_ID", "")
	if !strings.Contains(byID["2"], "desktop_task") || !strings.Contains(byID["2"], `\"scope\":\"deferred\"`) {
		t.Fatalf("expected desktop_task as deferred in slim mode, got: %s", byID["2"])
	}
	if !strings.Contains(byID["3"], "send_card") || !strings.Contains(byID["3"], `\"scope\":\"deferred\"`) {
		t.Fatalf("expected send_card as deferred in slim mode, got: %s", byID["3"])
	}
	if strings.Contains(byID["4"], `"compact_context"`) {
		t.Fatalf("compact_context must not be deferred in slim mode, got: %s", byID["4"])
	}
}

func TestMCPRevokeTakeoverCoordinatorOnlyGuardrail(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/revoke" {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			gotBody = b
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"revoked":true,"redirected":true,"taskId":"tsk_1","items":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	// 1. Main-bot coordinator sees revoke_takeover in Core and Full, and can invoke it.
	t.Setenv("PEBBLE_TASK_ID", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	mainSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetCore})
	var mainOut bytes.Buffer
	mainReqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"revoke_takeover","arguments":{"taskId":"tsk_1","instruction":"Use Vault login instead"}}}`,
		"",
	}, "\n")
	tbMustf(t, mainSrv.ServeStdio(context.Background(), strings.NewReader(mainReqs), &mainOut), "ServeStdio(main): %v")
	mainByID, _ := responsesByID(t, mainOut.String())
	if !strings.Contains(mainByID["1"], `"revoke_takeover"`) {
		t.Fatalf("expected revoke_takeover in main core tools/list, got: %s", mainByID["1"])
	}
	if strings.Contains(mainByID["2"], `"isError":true`) || !strings.Contains(mainByID["2"], `\"revoked\": true`) {
		t.Fatalf("expected main revoke_takeover call to succeed, got: %s", mainByID["2"])
	}
	mu.Lock()
	if gotBody["taskId"] != "tsk_1" || gotBody["instruction"] != "Use Vault login instead" {
		mu.Unlock()
		t.Fatalf("unexpected revoke payload forwarded to hub: %#v", gotBody)
	}
	mu.Unlock()

	// 2. Sub-task (PEBBLE_TASK_ID set) must NOT see revoke_takeover in Core, Full, or discover_tools, and direct call must fail.
	t.Setenv("PEBBLE_TASK_ID", "tsk_child_1")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	for _, ts := range []string{ToolsetCore, ToolsetFull} {
		subSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ts})
		var subOut bytes.Buffer
		subReqs := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"revoke_takeover"}}}`,
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"revoke_takeover","arguments":{"taskId":"tsk_child_1","instruction":"self-revoke"}}}`,
			"",
		}, "\n")
		tbMustf(t, subSrv.ServeStdio(context.Background(), strings.NewReader(subReqs), &subOut), "ServeStdio(sub %s): %v", ts)
		subByID, _ := responsesByID(t, subOut.String())
		if strings.Contains(subByID["1"], `"revoke_takeover"`) {
			t.Fatalf("sub-task (%s) must not see revoke_takeover in tools/list", ts)
		}
		if strings.Contains(subByID["2"], `"revoke_takeover"`) {
			t.Fatalf("sub-task (%s) must not discover revoke_takeover: %s", ts, subByID["2"])
		}
		if !strings.Contains(subByID["3"], `"isError":true`) || !strings.Contains(subByID["3"], "coordinator scope") {
			t.Fatalf("sub-task (%s) direct revoke_takeover call must fail: %s", ts, subByID["3"])
		}
	}

	// 3. computer_use worker must NOT see or invoke revoke_takeover.
	t.Setenv("PEBBLE_TASK_ID", "tsk_cu_1")
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	cuSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetCore})
	var cuOut bytes.Buffer
	cuReqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"revoke_takeover","arguments":{"instruction":"escape"}}}`,
		"",
	}, "\n")
	tbMustf(t, cuSrv.ServeStdio(context.Background(), strings.NewReader(cuReqs), &cuOut), "ServeStdio(cu): %v")
	cuByID, _ := responsesByID(t, cuOut.String())
	if strings.Contains(cuByID["1"], `"revoke_takeover"`) {
		t.Fatalf("computer_use must not see revoke_takeover in tools/list")
	}
	if !strings.Contains(cuByID["2"], `"isError":true`) {
		t.Fatalf("computer_use direct revoke_takeover call must fail: %s", cuByID["2"])
	}
}

func TestMCPRippleStartBatchMembersAndDependsOnForwarding(t *testing.T) {
	var mu sync.Mutex
	var gotCreate map[string]any
	var gotAdd map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/ripples":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotCreate = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"rpl_batch","botId":"ops","title":"Batch","status":"active","members":[{"id":"tsk_a","alias":"api"},{"id":"tsk_b","alias":"ui"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/ripples/rpl_batch/members":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotAdd = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"members":[{"id":"tsk_c","alias":"verify"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	t.Setenv("PEBBLE_MCP_TOOLSET", "")
	t.Setenv("PEBBLE_TASK_ID", "")
	srv := NewServer(api.URL, "ops")
	var out bytes.Buffer
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ripple_start","arguments":{"title":"Cross Repo","goal":"Sync repos","members":[{"alias":"api","workdir":"/repo-a","targetBranch":"feat/a","brief":"update api"},{"alias":"verify","role":"verifier","dependsOn":["api"],"workdir":"/repo-b","targetBranch":"feat/b","brief":"verify both"}]}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"ripple_add","arguments":{"rippleId":"rpl_batch","alias":"docs","brief":"update docs","dependsOn":["api","verify"],"workdir":"/repo-b","targetBranch":"feat/docs","landToMain":false}}}`,
		"",
	}, "\n")
	tbMustf(t, srv.ServeStdio(context.Background(), strings.NewReader(reqs), &out), "ServeStdio: %v")
	byID, _ := responsesByID(t, out.String())
	listed := parseListedToolNames(t, byID["1"])
	for _, eager := range []string{"ripple_start", "ripple_status", "ripple_land", "ripple_close"} {
		found := false
		for _, n := range listed {
			if n == eager {
				found = true
				break
			}
		}
		tbFailIf(t, !found, "expected %q in default eager tools/list, got %v", eager, listed)
	}
	tbFailIf(t, strings.Contains(byID["2"], `"isError":true`), "ripple_start with members failed: %s", byID["2"])
	tbFailIf(t, strings.Contains(byID["3"], `"isError":true`), "ripple_add with dependsOn failed: %s", byID["3"])

	mu.Lock()
	defer mu.Unlock()
	members, _ := gotCreate["members"].([]any)
	tbFailIf(t, len(members) != 2, "expected 2 members forwarded in ripple_start, got %#v", gotCreate)
	m0, _ := members[0].(map[string]any)
	m1, _ := members[1].(map[string]any)
	tbFailIf(t, m0["alias"] != "api" || m0["workdir"] != "/repo-a" || m0["targetBranch"] != "feat/a", "unexpected member 0: %#v", m0)
	deps1, _ := m1["dependsOn"].([]any)
	tbFailIf(t, m1["alias"] != "verify" || len(deps1) != 1 || deps1[0] != "api" || m1["targetBranch"] != "feat/b", "unexpected member 1: %#v", m1)

	addDeps, _ := gotAdd["dependsOn"].([]any)
	tbFailIf(t, len(addDeps) != 2 || addDeps[0] != "api" || addDeps[1] != "verify" || gotAdd["targetBranch"] != "feat/docs" || gotAdd["landToMain"] != false, "unexpected ripple_add payload: %#v", gotAdd)
}

func TestMCPTaskKeepWaitingCoordinatorOnlyAndForwarding(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any
	var gotPath string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_42/keep-waiting" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotPath = r.URL.Path
			gotBody = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"tsk_42","botId":"ops","status":"running"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	// 1. Coordinator (slim toolset): discover_tools finds task_keep_waiting, call_tool invokes it with options.
	t.Setenv("PEBBLE_TASK_ID", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	slimSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetSlim})
	var slimOut bytes.Buffer
	slimReqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"keep waiting"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"task_keep_waiting","arguments":{"taskId":"tsk_42","extendMinutes":25,"reason":"xcodebuild compiling"}}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"task_keep_waiting","arguments":{"taskId":"tsk_42","extendMinutes":25}}}}`,
		"",
	}, "\n")
	tbMustf(t, slimSrv.ServeStdio(context.Background(), strings.NewReader(slimReqs), &slimOut), "ServeStdio(slim): %v")
	slimByID, _ := responsesByID(t, slimOut.String())
	if !strings.Contains(slimByID["1"], `task_keep_waiting`) || !strings.Contains(slimByID["1"], `\"required\":[\"taskId\",\"reason\"]`) {
		t.Fatalf("discover_tools('keep waiting') must find task_keep_waiting with required reason: %s", slimByID["1"])
	}
	if strings.Contains(slimByID["2"], `"isError":true`) || !strings.Contains(slimByID["2"], `tsk_42`) {
		t.Fatalf("call_tool(task_keep_waiting) failed: %s", slimByID["2"])
	}
	if !strings.Contains(slimByID["3"], `"isError":true`) || !strings.Contains(slimByID["3"], `reason is required`) {
		t.Fatalf("call_tool(task_keep_waiting without reason) must fail: %s", slimByID["3"])
	}
	mu.Lock()
	if gotPath != "/api/tasks/tsk_42/keep-waiting" || gotBody["extendMinutes"] != float64(25) || gotBody["reason"] != "xcodebuild compiling" {
		mu.Unlock()
		t.Fatalf("unexpected forwarded keep-waiting payload: path=%q body=%#v", gotPath, gotBody)
	}
	mu.Unlock()

	// 2. Sub-task (PEBBLE_TASK_ID set) must NOT see or invoke task_keep_waiting.
	t.Setenv("PEBBLE_TASK_ID", "tsk_42")
	subSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetFull})
	var subOut bytes.Buffer
	subReqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"task_keep_waiting"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_keep_waiting","arguments":{"taskId":"tsk_42"}}}`,
		"",
	}, "\n")
	tbMustf(t, subSrv.ServeStdio(context.Background(), strings.NewReader(subReqs), &subOut), "ServeStdio(sub): %v")
	subByID, _ := responsesByID(t, subOut.String())
	if strings.Contains(subByID["1"], `task_keep_waiting`) {
		t.Fatalf("sub-task must not see task_keep_waiting in tools/list")
	}
	if strings.Contains(subByID["2"], `task_keep_waiting`) {
		t.Fatalf("sub-task must not discover task_keep_waiting: %s", subByID["2"])
	}
	if !strings.Contains(subByID["3"], `"isError":true`) || !strings.Contains(subByID["3"], "coordinator scope") {
		t.Fatalf("sub-task direct task_keep_waiting call must fail: %s", subByID["3"])
	}
}
