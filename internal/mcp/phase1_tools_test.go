package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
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
	// Return 404 immediately so LiveCoordinatorCanApprove falls back without a 1.5s dead-port retry timeout.
	hubStub := httptest.NewServer(http.NotFoundHandler())
	defer hubStub.Close()
	noHostMCP := filepath.Join(t.TempDir(), "no-host-mcp.json")
	srv := NewServerWithOptions(ServerOptions{HubURL: hubStub.URL, SelfBotID: "coord", Toolset: ToolsetCore, HostMCPConfigPath: noHostMCP, DisableRemoteMCP: true})

	// 1. Deferred-only omits core/eager tools (such as ripple_start) and excludes full inputSchema by default.
	raw, isErr := srv.callTool(ctx, "discover_tools", json.RawMessage(`{"query":"ripple_retire","deferredOnly":true}`))
	tbFailIf(t, isErr, "discover_tools failed: %s", raw)
	var resp struct {
		Total int                  `json:"total"`
		Shown int                  `json:"shown"`
		Tools []discoveredToolInfo `json:"tools"`
	}
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Shown == 0 || resp.Tools[0].Name != "ripple_retire", "expected ripple_retire ranked #1, got %+v", resp.Tools)
	tbFailIf(t, resp.Tools[0].Scope != "deferred", "expected deferred scope, got %s", resp.Tools[0].Scope)
	tbFailIf(t, resp.Tools[0].InputSchema != nil, "expected inputSchema omitted by default")

	// 2. includeSchema=true returns full inputSchema.
	rawSchema, isErr := srv.callTool(ctx, "discover_tools", json.RawMessage(`{"query":"ripple_retire","includeSchema":true,"limit":1}`))
	tbFailIf(t, isErr, "discover_tools includeSchema failed: %s", rawSchema)
	tbMust(t, json.Unmarshal([]byte(rawSchema), &resp))
	tbFailIf(t, resp.Shown != 1 || resp.Tools[0].InputSchema == nil, "expected full inputSchema when includeSchema=true, got %+v", resp)

	// 3. Invalid arguments return isError=true.
	badOut, isErr := srv.callTool(ctx, "discover_tools", json.RawMessage(`{bad`))
	tbFailIf(t, !isErr, "expected error on bad JSON, got: %s", badOut)

	// 4. computer_use role blocks discover_tools at dispatch and filters discovery allowlist strictly.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	cuSrv := NewServerWithOptions(ServerOptions{HubURL: hubStub.URL, SelfBotID: "worker", Toolset: ToolsetCore, HostMCPConfigPath: noHostMCP, DisableRemoteMCP: true})
	cuBlocked, isErr := cuSrv.callTool(ctx, "discover_tools", json.RawMessage(`{"limit":50}`))
	tbFailIf(t, !isErr || !strings.Contains(cuBlocked, "computer-use worker"), "expected computer_use block on discover_tools, got (%v) %s", isErr, cuBlocked)
	cuRaw, cuIsErr := cuSrv.handleDiscoverTools(ctx, json.RawMessage(`{"limit":50}`))
	tbFailIf(t, cuIsErr, "cu handleDiscoverTools failed: %s", cuRaw)
	tbMust(t, json.Unmarshal([]byte(cuRaw), &resp))
	tbFailIf(t, resp.Total != len(ComputerUseToolNames()), "expected only computer_use tools (%d), got %d: %+v", len(ComputerUseToolNames()), resp.Total, resp.Tools)
	for _, tool := range resp.Tools {
		tbFailIf(t, !isComputerUseTool(tool.Name), "unexpected non-computer_use tool %q", tool.Name)
	}
	t.Setenv("PEBBLE_MCP_ROLE", "")

	// 5. Sub-bot task hides coordinator-only tools and send_message.
	t.Setenv("PEBBLE_TASK_ID", "tsk_sub_99")
	subSrv := NewServerWithOptions(ServerOptions{HubURL: hubStub.URL, SelfBotID: "worker", Toolset: ToolsetCore, HostMCPConfigPath: noHostMCP, DisableRemoteMCP: true})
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

func TestMCPToolsListPrefixByteExactAndDeterminism(t *testing.T) {
	ctx := context.Background()
	const coreSchemaCeilingBytes = 34000
	const coreSchemaCeilingTokens = 8500
	const coreSingleToolCeilingBytes = 3800

	// Regexes to catch accidental volatile timestamps or UUIDs in cached tool prefix.
	volatilePatterns := []*regexp.Regexp{
		regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})`),
		regexp.MustCompile(`\b1\d{12}\b`),
		regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\b`),
	}

	toolsets := []struct {
		name    string
		toolset string
		role    string
		taskID  string
	}{
		{name: "core", toolset: ToolsetCore},
		{name: "full", toolset: ToolsetFull},
		{name: "vault", toolset: ToolsetVault},
		{name: "core_subbot", toolset: ToolsetCore, taskID: "tsk_eval_sub"},
		{name: "computer_use", toolset: ToolsetCore, role: "computer_use"},
	}

	for _, tc := range toolsets {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PEBBLE_MCP_ROLE", tc.role)
			t.Setenv("PEBBLE_TASK_ID", tc.taskID)
			srv := NewServerWithOptions(ServerOptions{HubURL: "http://127.0.0.1:1", SelfBotID: "eval-bot", Toolset: tc.toolset})
			base := []byte(srv.visibleToolsJSON(ctx))
			if len(base) == 0 {
				t.Fatalf("empty visibleToolsJSON for %s", tc.name)
			}
			for i := 0; i < 5; i++ {
				again := []byte(srv.visibleToolsJSON(ctx))
				if !bytes.Equal(base, again) {
					t.Fatalf("visibleToolsJSON not byte-exact across repeated run %d for %s", i+1, tc.name)
				}
			}

			// Simulate randomized tool registration order: shuffle a copy of toolDefinitions()
			// and rebuild the per-tool JSON map, then emit using canonical visibleToolNamesForKey.
			key := srv.frozenVisibleToolsKey()
			names := visibleToolNamesForKey(key)
			rng := rand.New(rand.NewSource(42))
			for run := 0; run < 5; run++ {
				all := append([]map[string]any(nil), toolDefinitions()...)
				rng.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
				shuffledJSON := make(map[string][]byte, len(all))
				for _, def := range all {
					if n, ok := def["name"].(string); ok {
						raw, err := json.Marshal(def)
						tbMust(t, err)
						shuffledJSON[n] = raw
					}
				}
				var buf bytes.Buffer
				buf.WriteString(`{"tools":[`)
				wrote := false
				for _, n := range names {
					raw, ok := shuffledJSON[n]
					if !ok {
						continue
					}
					if wrote {
						buf.WriteByte(',')
					}
					buf.Write(raw)
					wrote = true
				}
				buf.WriteString(`]}`)
				if !bytes.Equal(base, buf.Bytes()) {
					t.Fatalf("shuffled registration order produced different tools prefix for %s (run %d)", tc.name, run)
				}
			}

			// Zero volatile timestamps or UUIDs in the cached tools prefix.
			rawStr := string(base)
			for _, re := range volatilePatterns {
				if match := re.FindString(rawStr); match != "" {
					t.Fatalf("volatile token %q found in %s tools prefix (pattern %s)", match, tc.name, re.String())
				}
			}

			tokens := estimateDocTokens(rawStr)
			t.Logf("toolset=%s tools_bytes=%d est_tokens=%d", tc.name, len(base), tokens)
			if tc.name == "core" {
				tbFailIf(t, len(base) > coreSchemaCeilingBytes, "core schema bytes %d exceeded pinned ceiling %d", len(base), coreSchemaCeilingBytes)
				tbFailIf(t, tokens > coreSchemaCeilingTokens, "core schema est tokens %d exceeded pinned ceiling %d", tokens, coreSchemaCeilingTokens)
				byName := cachedToolDefinitionsByName()
				for _, name := range CoreToolNames() {
					b, mErr := json.Marshal(byName[name])
					tbMust(t, mErr)
					tbFailIf(t, len(b) > coreSingleToolCeilingBytes, "core tool %q schema bytes %d exceeded single-tool cap %d", name, len(b), coreSingleToolCeilingBytes)
				}
			}
		})
	}
}

func TestContextEvalDocSearchAndDiscoverToolsRegression(t *testing.T) {
	root := resolveDocSearchRoot("")
	if root == "" {
		t.Fatal("expected repo root with docs/rules")
	}
	hubStub := httptest.NewServer(http.NotFoundHandler())
	defer hubStub.Close()
	srv := NewServerWithOptions(ServerOptions{HubURL: hubStub.URL, SelfBotID: "eval-bot", Cwd: root, Toolset: ToolsetCore, HostMCPConfigPath: filepath.Join(t.TempDir(), "no-host-mcp.json"), DisableRemoteMCP: true})
	ctx := context.Background()

	// Targeted doc_search regression table (EN + CJK, real repo docs, no brittle line numbers).
	docCases := []struct {
		name     string
		query    string
		scope    string
		wantDoc  string
		wantTerm string
	}{
		{
			name:     "cjk_harness_contract",
			query:    "Harness 能力契约",
			wantDoc:  "orchestration-and-context.md",
			wantTerm: "Harness",
		},
		{
			name:     "cjk_handoff_token_budget",
			query:    "跨 Agent 交接 Token 预算",
			wantDoc:  "orchestration-and-context.md",
			wantTerm: "Token",
		},
		{
			name:     "cjk_distributed_sync",
			query:    "跨机同步与状态合并",
			wantDoc:  "distributed-and-desktop.md",
			wantTerm: "同步",
		},
		{
			name:     "cjk_local_dev_isolated_instance",
			query:    "隔离运行实例",
			wantDoc:  "local-dev-and-release.md",
			wantTerm: "隔离",
		},
		{
			name:     "en_semver_release",
			query:    "SemVer",
			wantDoc:  "release-and-versioning.md",
			wantTerm: "SemVer",
		},
		{
			name:     "cjk_native_clients_touch",
			query:    "触控尺寸",
			wantDoc:  "native-clients.md",
			wantTerm: "触控",
		},
		{
			name:     "en_remote_regression_all_scope",
			query:    "remote regression",
			scope:    "rules",
			wantDoc:  "remote-regression.md",
			wantTerm: "regression",
		},
	}

	for _, tc := range docCases {
		t.Run("doc_"+tc.name, func(t *testing.T) {
			args := map[string]any{"query": tc.query, "maxTokens": 1000, "limit": 5}
			if tc.scope != "" {
				args["scope"] = tc.scope
			}
			rawArgs, err := json.Marshal(args)
			tbMust(t, err)
			out, isErr := srv.callTool(ctx, "doc_search", rawArgs)
			tbFailIf(t, isErr, "doc_search(%q) failed: %s", tc.query, out)
			tbFailIf(t, !strings.Contains(out, tc.wantDoc), "doc_search(%q) missing expected doc %q, got:\n%s", tc.query, tc.wantDoc, out)
			tbFailIf(t, !strings.Contains(strings.ToLower(out), strings.ToLower(tc.wantTerm)), "doc_search(%q) missing expected term %q, got:\n%s", tc.query, tc.wantTerm, out)
			tbFailIf(t, estimateDocTokens(out) > 1200, "doc_search(%q) exceeded budget ceiling: %d tokens", tc.query, estimateDocTokens(out))
		})
	}

	// Targeted discover_tools regression table (core + deferred, compact schema omitted by default).
	const maxDiscoverCompactBytes = 4096
	discoverCases := []struct {
		query     string
		wantTool  string
		wantScope string
	}{
		{query: "task_spawn", wantTool: "task_spawn", wantScope: "core"},
		{query: "node_exec", wantTool: "node_exec", wantScope: "deferred"},
		{query: "ripple_start", wantTool: "ripple_start", wantScope: "core"},
		{query: "ripple_retire", wantTool: "ripple_retire", wantScope: "deferred"},
		{query: "compact_context", wantTool: "compact_context", wantScope: "core"},
		{query: "doc_search", wantTool: "doc_search", wantScope: "core"},
		{query: "expand_compact", wantTool: "expand_compact", wantScope: "core"},
	}
	for _, tc := range discoverCases {
		t.Run("discover_"+tc.wantTool, func(t *testing.T) {
			rawArgs, err := json.Marshal(map[string]any{"query": tc.query, "limit": 5})
			tbMust(t, err)
			out, isErr := srv.callTool(ctx, "discover_tools", rawArgs)
			tbFailIf(t, isErr, "discover_tools(%q) failed: %s", tc.query, out)
			tbFailIf(t, len(out) > maxDiscoverCompactBytes, "discover_tools(%q) compact output %d bytes exceeded ceiling %d", tc.query, len(out), maxDiscoverCompactBytes)
			var resp struct {
				Shown int                  `json:"shown"`
				Tools []discoveredToolInfo `json:"tools"`
			}
			tbMust(t, json.Unmarshal([]byte(out), &resp))
			tbFailIf(t, resp.Shown == 0, "discover_tools(%q) returned 0 tools", tc.query)
			tbFailIf(t, resp.Tools[0].Name != tc.wantTool, "discover_tools(%q) top hit = %q, want %q", tc.query, resp.Tools[0].Name, tc.wantTool)
			tbFailIf(t, resp.Tools[0].Scope != tc.wantScope, "discover_tools(%q) scope = %q, want %q", tc.query, resp.Tools[0].Scope, tc.wantScope)
			tbFailIf(t, resp.Tools[0].InputSchema != nil, "discover_tools(%q) must omit inputSchema by default", tc.query)
		})
	}
}

func TestEstimateDocTokensCJKDriftAwareness(t *testing.T) {
	// Documents and guards the current byte-based heuristic in estimateDocTokens: (len(s)+3)/4.
	// Because UTF-8 CJK characters are 3 bytes each vs 1 byte for ASCII, the estimator reports
	// ~3x higher token counts for CJK text than equal-rune ASCII text. If estimateDocTokens is
	// ever upgraded to a rune-aware or tokenizer-based estimator, update this guard intentionally.
	ascii := strings.Repeat("a", 120) // 120 runes, 120 UTF-8 bytes
	cjk := strings.Repeat("汉", 120)   // 120 runes, 360 UTF-8 bytes

	tbFailIf(t, utf8.RuneCountInString(ascii) != utf8.RuneCountInString(cjk), "expected equal rune count: ascii=%d cjk=%d", utf8.RuneCountInString(ascii), utf8.RuneCountInString(cjk))
	asciiEst := estimateDocTokens(ascii)
	cjkEst := estimateDocTokens(cjk)
	tbFailIf(t, asciiEst != (len(ascii)+3)/4, "ascii estimate = %d, want %d", asciiEst, (len(ascii)+3)/4)
	tbFailIf(t, cjkEst != (len(cjk)+3)/4, "cjk estimate = %d, want %d", cjkEst, (len(cjk)+3)/4)

	ratio := float64(cjkEst) / float64(asciiEst)
	if ratio < 2.9 || ratio > 3.1 {
		t.Fatalf("expected ~3x UTF-8 byte-based CJK drift ratio from estimateDocTokens, got %.2f (ascii=%d, cjk=%d)", ratio, asciiEst, cjkEst)
	}
	t.Logf("estimateDocTokens drift check: 120 ASCII runes=%d bytes (%d est tok), 120 CJK runes=%d bytes (%d est tok), ratio=%.2fx",
		len(ascii), asciiEst, len(cjk), cjkEst, ratio)
}
