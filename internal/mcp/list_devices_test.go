package mcp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestMCPListDevicesSlimCoreFullAndComputerUse(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/devices" {
			_, _ = w.Write([]byte(`{"devices":[{"id":"mac-studio","name":"Mac Studio","isSelf":false,"online":true,"os":"darwin","arch":"arm64","scheduleMode":"auto","permissions":["files","exec","agent"],"harnesses":["claude"],"restrictWorkspaces":true,"workspaces":[{"id":"codespace","name":"Codespace","path":"/Users/dev/codespace","isGit":false}]}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	// 1. Core toolset: list_devices is directly visible and callable.
	{
		input := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_devices","arguments":{}}}`,
			"",
		}, "\n")
		var out bytes.Buffer
		srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetCore})
		tbMust(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out))
		byID, _ := responsesByID(t, out.String())
		listed := parseListedToolNames(t, byID["1"])
		tbFailIf(t, !slices.Contains(listed, "list_devices"), "core toolset must include list_devices, got %v", listed)
		tbFailIf(t, strings.Contains(byID["2"], `"isError":true`) || !strings.Contains(byID["2"], "Mac Studio") || !strings.Contains(byID["2"], "/Users/dev/codespace") || !strings.Contains(byID["2"], "restrictWorkspaces"),
			"core list_devices call failed: %s", byID["2"])
	}

	// 2. Full toolset: list_devices is directly visible.
	{
		input := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}` + "\n"
		var out bytes.Buffer
		srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetFull})
		tbMust(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out))
		listed := parseListedToolNames(t, strings.TrimSpace(out.String()))
		tbFailIf(t, !slices.Contains(listed, "list_devices"), "full toolset must include list_devices, got %v", listed)
	}

	// 3. Slim toolset: list_devices is NOT in initial tools/list, IS discoverable via discover_tools, and IS callable via call_tool.
	{
		input := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"discover_tools","arguments":{"query":"devices"}}}`,
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"list_devices","arguments":{}}}}`,
			"",
		}, "\n")
		var out bytes.Buffer
		srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetSlim})
		tbMust(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out))
		byID, _ := responsesByID(t, out.String())
		listed := parseListedToolNames(t, byID["1"])
		tbFailIf(t, slices.Contains(listed, "list_devices"), "slim toolset must defer list_devices, got %v", listed)
		tbFailIf(t, !strings.Contains(byID["2"], "list_devices"), "discover_tools(query='devices') must find list_devices: %s", byID["2"])
		tbFailIf(t, strings.Contains(byID["3"], `"isError":true`) || !strings.Contains(byID["3"], "Mac Studio"),
			"call_tool(list_devices) in slim mode failed: %s", byID["3"])
	}

	// 4. computer_use role: list_devices is hidden AND blocked from direct invocation.
	{
		t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
		input := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_devices","arguments":{}}}`,
			"",
		}, "\n")
		var out bytes.Buffer
		srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetCore})
		tbMust(t, srv.ServeStdio(context.Background(), strings.NewReader(input), &out))
		byID, _ := responsesByID(t, out.String())
		listed := parseListedToolNames(t, byID["1"])
		tbFailIf(t, slices.Contains(listed, "list_devices"), "computer_use must not expose list_devices, got %v", listed)
		tbFailIf(t, !strings.Contains(byID["2"], `"isError":true`) || !strings.Contains(byID["2"], "computer-use worker"),
			"computer_use must block list_devices call: %s", byID["2"])
	}
}
