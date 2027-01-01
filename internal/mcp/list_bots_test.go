package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestListBotsToolDiscoveryExecutionAndBoundaries(t *testing.T) {
	tbFailIf(t, slices.Contains(SlimToolNames(), "list_bots"), "list_bots must stay deferred (not in SlimToolNames) to save default context")
	tbFailIf(t, !slices.Contains(CoreToolNames(), "list_bots"), "list_bots must be in CoreToolNames")
	tbFailIf(t, !slices.Contains(FullToolNames(), "list_bots"), "list_bots must be in FullToolNames")

	var gotPath, gotQuery string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/mcp/tool-event" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"bots":[{"id":"pebble","name":"Pebble","tag":"Chief","description":"Coordinator","isPrimary":true},{"id":"secret","name":"Secret","tag":"Priv","description":"Private helper","privateSessions":true}],"count":2,"selfBotId":"pebble"}`))
	}))
	defer api.Close()

	// 1. Slim mode discovers list_bots on demand and invokes it via call_tool.
	slimSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "pebble", Toolset: ToolsetSlim})
	ctx := context.Background()
	for _, query := range []string{"list_bots", "roster"} {
		out, isErr := slimSrv.callTool(ctx, "discover_tools", json.RawMessage(`{"query":"`+query+`"}`))
		tbFailIf(t, isErr, "discover_tools(%q) failed: %s", query, out)
		tbFailIf(t, !strings.Contains(out, `"list_bots"`), "discover_tools(%q) did not return list_bots: %s", query, out)
	}
	proxyOut, isErr := slimSrv.callTool(ctx, "call_tool", json.RawMessage(`{"name":"list_bots"}`))
	tbFailIf(t, isErr, "call_tool(list_bots) failed: %s", proxyOut)
	tbFailIf(t, gotPath != "/api/bots" || gotQuery != "view=roster", "unexpected roster request: path=%q query=%q", gotPath, gotQuery)
	tbFailIf(t, !strings.Contains(proxyOut, `"pebble"`) || !strings.Contains(proxyOut, `"secret"`), "unexpected list_bots payload: %s", proxyOut)

	// 2. Direct call works in core/full mode.
	coreSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "pebble", Toolset: ToolsetCore})
	directOut, isErr := coreSrv.callTool(ctx, "list_bots", json.RawMessage(`{}`))
	tbFailIf(t, isErr, "direct list_bots failed: %s", directOut)
	tbFailIf(t, !strings.Contains(directOut, `"selfBotId": "pebble"`), "unexpected direct list_bots output: %s", directOut)

	// 3. computer_use workers cannot discover or call list_bots.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	cuSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "pebble", Toolset: ToolsetCore})
	if out, isErr := cuSrv.callTool(ctx, "list_bots", json.RawMessage(`{}`)); !isErr || !strings.Contains(out, "computer-use") {
		t.Fatalf("expected computer_use list_bots rejection, got isErr=%v out=%q", isErr, out)
	}
}
