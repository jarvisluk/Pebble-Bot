package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocSearchRankingAndBudgeting(t *testing.T) {
	ws := t.TempDir()
	rulesDir := filepath.Join(ws, "docs", "rules")
	tbMust(t, os.MkdirAll(rulesDir, 0o755))

	// Doc A: heading matches exact query phrase directly.
	docA := strings.Join([]string{
		"# Orchestration Guide",
		"",
		"## Token Budget Rules",
		"Cross-agent handoff must enforce explicit token budget limits and cursor safety.",
		"```bash",
		"# This comment inside a fence must not split the section",
		"echo budget",
		"```",
		"Always include an expand pointer when truncating output.",
		"",
		"## Unrelated Section",
		"General setup notes without matching terms.",
	}, "\n")
	// Doc B: mentions "token" in passing body with lots of filler text to verify budget truncation.
	var filler strings.Builder
	filler.WriteString("# Misc Rules\n\n## Background\n")
	for i := 0; i < 60; i++ {
		filler.WriteString("Filler line mentioning token once in passing for budgeting tests.\n")
	}
	tbMust(t, os.WriteFile(filepath.Join(rulesDir, "orchestration.md"), []byte(docA), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(rulesDir, "misc.md"), []byte(filler.String()), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("# Workspace\n\n## Alpha Rule\nTop-level workspace marker alpha-unique-term.\n"), 0o644))

	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot", Cwd: ws})
	ctx := context.Background()

	// 1. Heading match ranks first; fenced `#` comment doesn't split the section.
	out, isErr := srv.callTool(ctx, "doc_search", json.RawMessage(`{"query":"token budget","maxTokens":500,"limit":5}`))
	tbFailIf(t, isErr, "doc_search failed: %s", out)
	idxA := strings.Index(out, "docs/rules/orchestration.md")
	idxB := strings.Index(out, "docs/rules/misc.md")
	tbFailIf(t, idxA < 0, "expected orchestration.md in results, got:\n%s", out)
	tbFailIf(t, idxB >= 0 && idxA > idxB, "expected heading match orchestration.md before body-only misc.md, got:\n%s", out)
	tbFailIf(t, !strings.Contains(out, "expand pointer"), "expected content after fenced '#' comment in same section, got:\n%s", out)
	tbFailIf(t, estimateDocTokens(out) > 600, "output blew budget: %d tokens", estimateDocTokens(out))

	// 2. Strict tight budget (min clamped 200) truncates long filler content.
	tightOut, isErr := srv.callTool(ctx, "doc_search", json.RawMessage(`{"query":"token","doc":"misc.md","maxTokens":200}`))
	tbFailIf(t, isErr, "doc_search tight failed: %s", tightOut)
	tbFailIf(t, !strings.Contains(tightOut, "[truncated"), "expected truncation marker on long section, got:\n%s", tightOut)
	tbFailIf(t, estimateDocTokens(tightOut) > 250, "tight output exceeded 250 tok margin: %d", estimateDocTokens(tightOut))

	// 3. Default scope="rules" skips AGENTS.md; scope="all" includes it.
	rulesOnly, isErr := srv.callTool(ctx, "doc_search", json.RawMessage(`{"query":"alpha-unique-term"}`))
	tbFailIf(t, isErr, "doc_search rules scope failed: %s", rulesOnly)
	tbFailIf(t, !strings.Contains(rulesOnly, "No matching sections"), "expected AGENTS.md excluded in rules scope, got:\n%s", rulesOnly)

	allOut, isErr := srv.callTool(ctx, "doc_search", json.RawMessage(`{"query":"alpha-unique-term","scope":"all"}`))
	tbFailIf(t, isErr, "doc_search all scope failed: %s", allOut)
	tbFailIf(t, !strings.Contains(allOut, "AGENTS.md"), "expected AGENTS.md in all scope, got:\n%s", allOut)
}

func TestDocSearchCJKAndRepoSavings(t *testing.T) {
	// Run against real repo docs/rules/ to verify CJK ranking and baseline savings.
	root := resolveDocSearchRoot("")
	if root == "" {
		t.Fatal("expected repo root with docs/rules")
	}

	entries, err := os.ReadDir(filepath.Join(root, "docs", "rules"))
	tbMust(t, err)
	totalBytes := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			b, rerr := os.ReadFile(filepath.Join(root, "docs", "rules", e.Name()))
			tbMust(t, rerr)
			totalBytes += len(b)
		}
	}
	totalTokens := (totalBytes + 3) / 4

	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot", Cwd: root})
	out, isErr := srv.callTool(context.Background(), "doc_search", json.RawMessage(`{"query":"Harness 能力契约"}`))
	tbFailIf(t, isErr, "doc_search CJK failed: %s", out)
	tbFailIf(t, !strings.Contains(out, "orchestration-and-context.md"), "expected orchestration-and-context.md hit, got:\n%s", out)

	returnedTokens := estimateDocTokens(out)
	tbFailIf(t, returnedTokens > 1200, "expected ~1k token response, got %d tokens", returnedTokens)
	tbFailIf(t, totalTokens < 10000, "unexpectedly small docs/rules baseline: %d tokens", totalTokens)
	t.Logf("docs/rules baseline=%d bytes (~%d tok), doc_search snippet=%d bytes (~%d tok, %.1f%% saved)",
		totalBytes, totalTokens, len(out), returnedTokens, (1.0-float64(returnedTokens)/float64(totalTokens))*100)
}

func TestDocSearchValidationErrors(t *testing.T) {
	ws := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(ws, "docs", "rules"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(ws, "docs", "rules", "sample.md"), []byte("# Sample\nbody"), 0o644))
	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot", Cwd: ws})
	ctx := context.Background()

	cases := []string{
		`{}`,
		`{"query":"   "}`,
		`{"query":"ok","scope":"invalid"}`,
		`{"query":"ok","doc":"../AGENTS.md"}`,
		`{"query":"ok","doc":"/etc/passwd"}`,
		`{"query":"ok","doc":"sample.txt"}`,
		`{"query":"ok","doc":"missing.md"}`,
		`{not-json`,
	}
	for _, raw := range cases {
		out, isErr := srv.callTool(ctx, "doc_search", json.RawMessage(raw))
		tbFailIf(t, !isErr, "expected error for %s, got: %s", raw, out)
	}

	emptyWS := t.TempDir()
	// Save cwd and temporarily chdir so fallback cwd also has no docs/rules.
	origWD, err := os.Getwd()
	tbMust(t, err)
	tbMust(t, os.Chdir(emptyWS))
	defer func() { _ = os.Chdir(origWD) }()

	missingSrv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "bot", Cwd: emptyWS})
	out, isErr := missingSrv.callTool(ctx, "doc_search", json.RawMessage(`{"query":"anything"}`))
	tbFailIf(t, !isErr || !strings.Contains(out, "no docs/rules"), "expected missing docs/rules error, got (%v) %s", isErr, out)
}

func TestDiscoverToolsFilteringAndSchemaOnDemand(t *testing.T) {
	ctx := context.Background()
	srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "coord", Toolset: ToolsetCore})

	// 1. Deferred-only omits core tools and excludes full inputSchema by default.
	raw, isErr := srv.callTool(ctx, "discover_tools", json.RawMessage(`{"query":"task_spawn","deferredOnly":true}`))
	tbFailIf(t, isErr, "discover_tools failed: %s", raw)
	var resp struct {
		Total int                  `json:"total"`
		Shown int                  `json:"shown"`
		Tools []discoveredToolInfo `json:"tools"`
	}
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Shown == 0 || resp.Tools[0].Name != "task_spawn", "expected task_spawn ranked #1, got %+v", resp.Tools)
	tbFailIf(t, resp.Tools[0].Scope != "deferred", "expected deferred scope, got %s", resp.Tools[0].Scope)
	tbFailIf(t, resp.Tools[0].InputSchema != nil, "expected inputSchema omitted by default")

	// 2. includeSchema=true returns full inputSchema.
	rawSchema, isErr := srv.callTool(ctx, "discover_tools", json.RawMessage(`{"query":"task_spawn","includeSchema":true,"limit":1}`))
	tbFailIf(t, isErr, "discover_tools includeSchema failed: %s", rawSchema)
	tbMust(t, json.Unmarshal([]byte(rawSchema), &resp))
	tbFailIf(t, resp.Shown != 1 || resp.Tools[0].InputSchema == nil, "expected full inputSchema when includeSchema=true, got %+v", resp)

	// 3. Invalid arguments return isError=true.
	badOut, isErr := srv.callTool(ctx, "discover_tools", json.RawMessage(`{bad`))
	tbFailIf(t, !isErr, "expected error on bad JSON, got: %s", badOut)

	// 4. computer_use role blocks discover_tools at dispatch and filters discovery allowlist strictly.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	cuSrv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "worker", Toolset: ToolsetCore})
	cuBlocked, isErr := cuSrv.callTool(ctx, "discover_tools", json.RawMessage(`{"limit":50}`))
	tbFailIf(t, !isErr || !strings.Contains(cuBlocked, "computer-use worker"), "expected computer_use block on discover_tools, got (%v) %s", isErr, cuBlocked)
	cuRaw, cuIsErr := cuSrv.handleDiscoverTools(json.RawMessage(`{"limit":50}`))
	tbFailIf(t, cuIsErr, "cu handleDiscoverTools failed: %s", cuRaw)
	tbMust(t, json.Unmarshal([]byte(cuRaw), &resp))
	tbFailIf(t, resp.Total != len(ComputerUseToolNames()), "expected only computer_use tools (%d), got %d: %+v", len(ComputerUseToolNames()), resp.Total, resp.Tools)
	for _, tool := range resp.Tools {
		tbFailIf(t, !isComputerUseTool(tool.Name), "unexpected non-computer_use tool %q", tool.Name)
	}
	t.Setenv("PEBBLE_MCP_ROLE", "")

	// 5. Sub-bot task hides coordinator-only tools and send_message.
	t.Setenv("PEBBLE_TASK_ID", "tsk_sub_99")
	subSrv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "worker", Toolset: ToolsetCore})
	subRaw, isErr := subSrv.callTool(ctx, "discover_tools", json.RawMessage(`{"limit":50}`))
	tbFailIf(t, isErr, "sub discover_tools failed: %s", subRaw)
	tbMust(t, json.Unmarshal([]byte(subRaw), &resp))
	for _, tool := range resp.Tools {
		tbFailIf(t, isCoordinatorOnlyTool(tool.Name), "sub-bot should not discover coordinator tool %q", tool.Name)
		tbFailIf(t, tool.Name == "send_message", "sub-bot should not discover send_message")
		tbFailIf(t, tool.Name == "task_approve", "sub-bot should not discover task_approve")
	}
}

func TestCallToolProxyDispatchAndErrors(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/nodes/_default/call":
			_, _ = w.Write([]byte(`{"callId":"1","nodeId":"predator","ok":true,"exitCode":0,"output":"proxy-exec-ok"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/tasks":
			_, _ = w.Write([]byte(`{"id":"tsk_proxy","botId":"assistant","kind":"worker","status":"queued"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetCore})
	ctx := context.Background()

	// 1. Dynamic invocation of deferred node_exec succeeds.
	out, isErr := srv.callTool(ctx, "call_tool", json.RawMessage(`{"name":"node_exec","arguments":{"command":"echo hi"}}`))
	tbFailIf(t, isErr || !strings.Contains(out, "proxy-exec-ok"), "expected proxied node_exec ok, got (%v) %s", isErr, out)

	// 2. Dynamic invocation of deferred task_spawn succeeds.
	out2, isErr := srv.callTool(ctx, "call_tool", json.RawMessage(`{"name":"task_spawn","arguments":{"prompt":"audit"}}`))
	tbFailIf(t, isErr || !strings.Contains(out2, "tsk_proxy"), "expected proxied task_spawn ok, got (%v) %s", isErr, out2)

	// 3. Recursion, unknown tool, missing name, non-object arguments, bad JSON all fail cleanly.
	errCases := []struct {
		raw  string
		want string
	}{
		{``, "name is required"},
		{`{}`, "name is required"},
		{`{"name":"call_tool"}`, "recursively"},
		{`{"name":"discover_tools"}`, "recursively"},
		{`{"name":"nonexistent_xyz"}`, "unknown tool"},
		{`{"name":"node_exec","arguments":[1,2]}`, "JSON object"},
		{`{bad-json`, "invalid arguments"},
	}
	for _, tc := range errCases {
		res, failed := srv.callTool(ctx, "call_tool", json.RawMessage(tc.raw))
		tbFailIf(t, !failed || !strings.Contains(res, tc.want), "call_tool(%s) = (%v, %q), want error containing %q", tc.raw, failed, res, tc.want)
	}

	// 4. Policy gate enforced through call_tool for sub-bot tasks.
	t.Setenv("PEBBLE_TASK_ID", "tsk_sub_1")
	subSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetCore})
	subOut, isErr := subSrv.callTool(ctx, "call_tool", json.RawMessage(`{"name":"ripple_start","arguments":{"goal":"nope"}}`))
	tbFailIf(t, !isErr || !strings.Contains(subOut, "coordinator scope"), "expected coordinator scope block via call_tool, got (%v) %s", isErr, subOut)
	t.Setenv("PEBBLE_TASK_ID", "")

	// 5. Policy gate enforced through call_tool for computer_use workers.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	cuSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "assistant", Toolset: ToolsetCore})
	cuOut, isErr := cuSrv.callTool(ctx, "call_tool", json.RawMessage(`{"name":"message_bot","arguments":{"botId":"other","message":"hi"}}`))
	tbFailIf(t, !isErr || !strings.Contains(cuOut, "computer-use worker"), "expected computer-use block via call_tool, got (%v) %s", isErr, cuOut)
}
