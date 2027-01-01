package mcp

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAggregatorPolicyLeastPrivilegeAndDenyWins(t *testing.T) {
	empty := NewStrictDenyAggregatorPolicy(nil, nil)
	if empty.HasRules() || empty.AllowsServer("github") || empty.AllowsTool("github", "list_issues") {
		t.Fatalf("empty allowlist must deny all external servers and tools by default")
	}

	p := NewStrictDenyAggregatorPolicy([]string{"github:*", "linear__get_issue", "pebble:*", "bot-hub:*"}, []string{"github__delete_repo"})
	if !p.AllowsServer("github") {
		t.Fatalf("expected github server allowed")
	}
	if !p.AllowsTool("github", "list_issues") {
		t.Fatalf("expected github:list_issues allowed")
	}
	if p.AllowsTool("github", "delete_repo") {
		t.Fatalf("deny rule must override allow rule for github:delete_repo")
	}
	if !p.AllowsTool("linear", "get_issue") {
		t.Fatalf("expected linear:get_issue allowed")
	}
	if p.AllowsTool("linear", "create_issue") {
		t.Fatalf("expected linear:create_issue denied")
	}
	if p.AllowsServer("pebble") || p.AllowsTool("pebble", "send_message") || p.AllowsServer("bot-hub") {
		t.Fatalf("self-servers pebble/bot-hub must never be aggregated")
	}
}

func TestLoadHostMCPServersFiltersDisabledAndSelf(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mcp_servers.json")
	raw := `{
		"mcpServers": {
			"pebble": {"command": "/bin/echo"},
			"bot-hub": {"command": "/bin/echo"},
			"off": {"command": "/bin/echo", "disabled": true},
			"fs": {"command": "npx", "args": ["-y", "fs-mcp"], "env": {"FOO": "bar"}},
			"remote": {"url": "http://127.0.0.1:9999/mcp", "headers": {"X-Test": "1"}}
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	servers, gotPath, err := LoadHostMCPServers(cfgPath)
	if err != nil {
		t.Fatalf("LoadHostMCPServers: %v", err)
	}
	if gotPath != cfgPath {
		t.Fatalf("got path %q, want %q", gotPath, cfgPath)
	}
	if len(servers) != 2 {
		t.Fatalf("expected 2 servers (fs, remote), got %d: %+v", len(servers), servers)
	}
	if _, ok := servers["fs"]; !ok {
		t.Fatalf("missing fs server")
	}
	if _, ok := servers["remote"]; !ok {
		t.Fatalf("missing remote server")
	}
}

func TestBuildUpstreamEnvStripsPebbleTokens(t *testing.T) {
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_secret_should_not_leak")
	t.Setenv("BOT_HUB_API_TOKEN", "legacy_secret")
	t.Setenv("PEBBLE_API_TOKEN_FILE", "/tmp/secret.tok")
	env := buildUpstreamEnv(map[string]string{
		"SAFE_VAR":         "ok",
		"PEBBLE_API_TOKEN": "override_should_also_strip",
	})
	for _, kv := range env {
		if strings.HasPrefix(kv, "PEBBLE_API_TOKEN=") || strings.HasPrefix(kv, "BOT_HUB_API_TOKEN=") || strings.HasPrefix(kv, "PEBBLE_API_TOKEN_FILE=") {
			t.Fatalf("control-plane token env leaked to upstream MCP child: %q", kv)
		}
	}
	if !slices.Contains(env, "SAFE_VAR=ok") {
		t.Fatalf("expected SAFE_VAR=ok in upstream env")
	}
}

func TestAggregatorStdioIntegrationErrorIsolationAndScopes(t *testing.T) {
	dir := t.TempDir()
	goodScript := filepath.Join(dir, "good-mcp.sh")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"good","version":"1.0"}}}\n' "$id"
      ;;
    *'"method":"tools/list"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"echo","description":"Echo text","inputSchema":{"type":"object","properties":{"msg":{"type":"string"}}}},{"name":"danger","description":"Dangerous op","inputSchema":{"type":"object"}}]}}\n' "$id"
      ;;
    *'"method":"tools/call"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"echoed:tok=%s"}],"isError":false}}\n' "$id" "${PEBBLE_API_TOKEN:-STRIPPED}"
      ;;
  esac
done
`
	if err := os.WriteFile(goodScript, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "host-mcp.json")
	cfgJSON := `{
		"mcpServers": {
			"good": {"command": "` + goodScript + `"},
			"broken": {"command": "` + filepath.Join(dir, "does-not-exist") + `"}
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_must_be_stripped")

	// 1. Normal server with lazy discovery (default: baseline tools/list stays lean).
	hubStub := httptest.NewServer(http.NotFoundHandler())
	defer hubStub.Close()
	srv := NewServerWithOptions(ServerOptions{
		HubURL:            hubStub.URL,
		SelfBotID:         "bot1",
		HostMCPConfigPath: cfgPath,
		ExternalMCPAllow:  []string{"good:*", "broken:*"},
		ExternalMCPDeny:   []string{"good__danger"},
		DisableRemoteMCP:  true,
	})
	defer func() { _ = srv.Close() }()

	if baseNames := func() []string {
		defs := srv.visibleTools(context.Background())
		out := make([]string, 0, len(defs))
		for _, d := range defs {
			if n, ok := d["name"].(string); ok {
				out = append(out, n)
			}
		}
		return out
	}(); slices.Contains(baseNames, "ext__good__echo") {
		t.Fatalf("lazy mode must not bloat baseline tools/list with external tools")
	}

	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"echo"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"danger"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"ext__good__echo","arguments":{"msg":"hi"}}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"ext__good__danger","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ext__broken__ping","arguments":{}}}`,
	}, "\n") + "\n"
	var out strings.Builder
	if err := srv.ServeStdio(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 responses, got %d:\n%s", len(lines), out.String())
	}
	byID := map[int]struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}{}
	for _, line := range lines {
		var r struct {
			ID     int `json:"id"`
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("unmarshal %q: %v", line, err)
		}
		byID[r.ID] = struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
		}{Result: r.Result}
	}
	if txt := byID[1].Result.Content[0].Text; !strings.Contains(txt, "ext__good__echo") || !strings.Contains(txt, `"scope":"external"`) {
		t.Fatalf("discover_tools(echo) = %s, want ext__good__echo with scope=external", txt)
	}
	if txt := byID[2].Result.Content[0].Text; strings.Contains(txt, "danger") {
		t.Fatalf("discover_tools(danger) leaked denied tool: %s", txt)
	}
	if r := byID[3].Result; r.IsError || !strings.Contains(r.Content[0].Text, "echoed:tok=STRIPPED") {
		t.Fatalf("call_tool(ext__good__echo) = %+v, want echoed:tok=STRIPPED", r)
	}
	if !byID[4].Result.IsError {
		t.Fatalf("expected denied tool ext__good__danger to return isError=true")
	}
	if !byID[5].Result.IsError {
		t.Fatalf("expected broken server call ext__broken__ping to return isError=true without crashing")
	}

	// 2. Eager mode exposes allowed external tools directly in tools/list.
	eagerSrv := NewServerWithOptions(ServerOptions{
		HubURL:            hubStub.URL,
		SelfBotID:         "bot1",
		HostMCPConfigPath: cfgPath,
		ExternalMCPAllow:  []string{"good:*"},
		ExternalMCPEager:  true,
		DisableRemoteMCP:  true,
	})
	defer func() { _ = eagerSrv.Close() }()
	var eagerNames []string
	for _, d := range eagerSrv.visibleTools(context.Background()) {
		if n, ok := d["name"].(string); ok {
			eagerNames = append(eagerNames, n)
		}
	}
	if !slices.Contains(eagerNames, "ext__good__echo") {
		t.Fatalf("eager mode tools/list missing ext__good__echo: %v", eagerNames)
	}

	// 3. Vault scope must never expose external MCP tools.
	vaultSrv := NewServerWithOptions(ServerOptions{
		HubURL:            hubStub.URL,
		SelfBotID:         "bot1",
		Toolset:           ToolsetVault,
		HostMCPConfigPath: cfgPath,
		ExternalMCPAllow:  []string{"good:*"},
		DisableRemoteMCP:  true,
	})
	defer func() { _ = vaultSrv.Close() }()
	if vaultSrv.externalToolsAllowed() {
		t.Fatalf("vault toolset must never expose aggregated external MCP tools")
	}

	// Ensure config constant referenced so package contract stays aligned.
	_ = config.MCPServerName
}

func TestAggregatorHTTPUpstreamJSONAndSSE(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "sess-1")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": "2024-11-05"}})
		case "tools/list":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"tools\":[{\"name\":\"ping\",\"description\":\"Ping HTTP\",\"inputSchema\":{\"type\":\"object\"}}]}}\n\n"))
		case "tools/call":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}, "isError": false}})
		}
	}))
	defer ts.Close()

	agg := NewAggregator(map[string]HostMCPServerConfig{
		"http-demo": {URL: ts.URL, Headers: map[string]string{"X-Demo": "1"}},
	}, NewStrictDenyAggregatorPolicy([]string{"http-demo:*"}, nil))
	if agg == nil {
		t.Fatalf("expected non-nil aggregator")
	}
	defer func() { _ = agg.Close() }()

	tools := agg.ListTools(context.Background())
	if len(tools) != 1 || tools[0]["name"] != "ext__http-demo__ping" {
		t.Fatalf("unexpected HTTP tools: %+v", tools)
	}
	text, isErr := agg.CallTool(context.Background(), "ext__http-demo__ping", json.RawMessage(`{}`))
	if isErr || text != "pong" {
		t.Fatalf("CallTool = (%q, %v), want (\"pong\", false)", text, isErr)
	}
}
