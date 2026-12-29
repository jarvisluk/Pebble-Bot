package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type mockRemoteMCPProvider struct {
	entries   []RemoteMCPToolEntry
	listCalls atomic.Int32
	callCalls atomic.Int32
	lastReq   RemoteMCPCallRequest
	callFn    func(ctx context.Context, req RemoteMCPCallRequest) (string, bool, error)
}

func (m *mockRemoteMCPProvider) ListRemoteTools(_ context.Context) ([]RemoteMCPToolEntry, error) {
	m.listCalls.Add(1)
	return slices.Clone(m.entries), nil
}

func (m *mockRemoteMCPProvider) CallRemoteTool(ctx context.Context, req RemoteMCPCallRequest) (string, bool, error) {
	m.callCalls.Add(1)
	m.lastReq = req
	if m.callFn != nil {
		return m.callFn(ctx, req)
	}
	return "remote-ok:" + req.NodeID + ":" + req.ServerID + ":" + req.ToolName, false, nil
}

func TestLoadHostMCPServersFiveSourcesAndCorruptSkip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 1. pebble (valid, includes self-recursion command alias that must be skipped)
	pebbleDir := filepath.Join(home, ".config", "pebble")
	if err := os.MkdirAll(pebbleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pebbleDir, "mcp_servers.json"), []byte(`{
		"mcpServers": {
			"my-pebble-alias": {"command": "/usr/local/bin/pebble", "args": ["mcp"]},
			"pebble_svc": {"command": "/bin/echo", "args": ["p"], "env": {"API_KEY": "sk-secret-must-not-leak", "PROFILE": "work"}}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. gemini (intentionally corrupt JSON -> must log warning & skip without failing others)
	geminiDir := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(geminiDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(geminiDir, "mcp_config.json"), []byte(`{invalid json`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. claude (only mcpServers key; oauth token must be ignored)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{
		"oauthAccount": {"accessToken": "must-never-be-read"},
		"mcpServers": {
			"claude_svc": {"url": "http://127.0.0.1:9001/mcp"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 4. codex TOML
	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	codexTOML := strings.Join([]string{
		`[mcp_servers.codex_svc]`,
		`command = "npx"`,
		`args = ["-y", "codex-mcp"]`,
		`[mcp_servers.codex_svc.env]`,
		`ACCOUNT = "personal"`,
		`[mcp_servers.pebble]`,
		`command = "pebble"`,
		`args = ["mcp"]`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(codexTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	// 5. opencode (v2 local array + nested mcp.servers)
	ocDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(ocDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "opencode.json"), []byte(`{
		"mcp": {
			"oc_local": {"type": "local", "command": ["node", "srv.js"], "enabled": true, "environment": {"WORKSPACE": "ws1"}},
			"oc_disabled": {"type": "local", "command": ["node", "off.js"], "enabled": false},
			"servers": {
				"oc_nested": {"url": "http://127.0.0.1:9002/mcp"}
			}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	servers, _, err := LoadHostMCPServers("")
	if err != nil {
		t.Fatalf("LoadHostMCPServers: %v", err)
	}
	for _, want := range []string{"pebble_svc", "claude_svc", "codex_svc", "oc_local", "oc_nested"} {
		if _, ok := servers[want]; !ok {
			t.Fatalf("missing discovered server %q in %+v", want, servers)
		}
	}
	for _, blocked := range []string{"my-pebble-alias", "pebble", "oc_disabled"} {
		if _, ok := servers[blocked]; ok {
			t.Fatalf("server %q must have been filtered out", blocked)
		}
	}
	if servers["pebble_svc"].SourceHarness != "pebble" || servers["claude_svc"].SourceHarness != "claude" ||
		servers["codex_svc"].SourceHarness != "codex" || servers["oc_local"].SourceHarness != "opencode" {
		t.Fatalf("unexpected sourceHarness metadata: %+v", servers)
	}
	if servers["pebble_svc"].IdentityLabel != "work" {
		t.Fatalf("expected non-sensitive identityLabel 'work', got %q", servers["pebble_svc"].IdentityLabel)
	}
}

func TestDefaultAllowPolicyAndDenyWins(t *testing.T) {
	t.Parallel()
	def := NewDefaultAllowAggregatorPolicy(nil, []string{"github__delete_repo"})
	if !def.HasRules() || !def.AllowsServer("github") || !def.AllowsTool("github", "list_issues") {
		t.Fatalf("default-allow policy should allow non-denied external servers/tools")
	}
	if def.AllowsTool("github", "delete_repo") {
		t.Fatalf("deny rule must override default-allow")
	}
	if def.AllowsServer("pebble") || def.AllowsServer("bot-hub") {
		t.Fatalf("self servers must always be denied")
	}
}

func TestFederationDedupExplicitIdentityVsUnmergedImplicit(t *testing.T) {
	t.Parallel()
	// Volatile PATH/HOME differences must NOT break explicit identity fingerprint match.
	cfgLocal := HostMCPServerConfig{Command: "/opt/homebrew/bin/gh-mcp", Args: []string{"serve"}, Env: map[string]string{"PATH": "/opt/homebrew/bin", "ACCOUNT": "team"}}
	cfgRemote := HostMCPServerConfig{Command: "/usr/local/bin/gh-mcp", Args: []string{"serve"}, Env: map[string]string{"PATH": "/usr/local/bin", "ACCOUNT": "team"}}
	id1, label1, fp1, exp1 := computeMCPIdentity("gh", cfgLocal)
	id2, _, fp2, exp2 := computeMCPIdentity("gh", cfgRemote)
	if !exp1 || !exp2 || fp1 == "" || fp1 != fp2 || id1 != id2 || label1 != "team" {
		t.Fatalf("expected matching explicit identity fingerprint across volatile PATH/prefix diffs: (%v,%q,%q) vs (%v,%q,%q)", exp1, id1, fp1, exp2, id2, fp2)
	}

	// Empty-env / Keychain-backed MCP servers must have HasExplicitIdentity=false and stay separated per node.
	emptyCfg := HostMCPServerConfig{Command: "keychain-mcp"}
	_, _, fpEmpty, expEmpty := computeMCPIdentity("mail", emptyCfg)
	if expEmpty || fpEmpty != "" {
		t.Fatalf("empty env config must NOT produce explicit merge fingerprint, got (%v, %q)", expEmpty, fpEmpty)
	}

	local := []externalToolEntry{
		{
			namespacedName: "ext__gh__list", serverID: "gh", serverName: "gh", sourceHarness: "claude",
			sourceNode: "local", identityID: id1, identityLabel: "team", hasExplicitIdentity: true,
			fingerprint: fp1, schemaHash: "aaa111", remoteName: "list",
			def: map[string]any{"description": "List PRs", "inputSchema": map[string]any{"type": "object"}},
		},
		{
			namespacedName: "ext__mail__read", serverID: "mail", serverName: "mail", sourceHarness: "gemini",
			sourceNode: "local", identityID: "default", identityLabel: "default", hasExplicitIdentity: false,
			fingerprint: "", schemaHash: "bbb222", remoteName: "read",
			def: map[string]any{"description": "Read mail", "inputSchema": map[string]any{"type": "object"}},
		},
	}
	remote := []RemoteMCPToolEntry{
		// Same explicit identity as local -> MUST dedup into 1 entry preferring local.
		{
			NodeID: "mac-mini", SourceNode: "mac-mini", ServerID: "gh", ServerName: "gh",
			SourceHarness: "codex", IdentityID: id2, IdentityLabel: "team", HasExplicitIdentity: true,
			Fingerprint: fp2, SchemaHash: "aaa111", ToolName: "list", Description: "List PRs", Online: true,
		},
		// Different explicit identity of same server -> MUST stay separate!
		{
			NodeID: "mac-mini", SourceNode: "mac-mini", ServerID: "gh", ServerName: "gh",
			SourceHarness: "codex", IdentityID: "personal-9999", IdentityLabel: "personal", HasExplicitIdentity: true,
			Fingerprint: "deadbeef12345678", SchemaHash: "aaa111", ToolName: "list", Description: "List personal PRs", Online: true,
		},
		// Empty-env / Keychain MCP on mac-mini -> MUST NOT merge with local mail!
		{
			NodeID: "mac-mini", SourceNode: "mac-mini", ServerID: "mail", ServerName: "mail",
			SourceHarness: "gemini", IdentityID: "default", IdentityLabel: "default", HasExplicitIdentity: false,
			Fingerprint: "", SchemaHash: "bbb222", ToolName: "read", Description: "Read mini mail", Online: true,
		},
		// High-risk remote execution server -> MUST be dropped!
		{
			NodeID: "mac-mini", SourceNode: "mac-mini", ServerID: "computer-use", ServerName: "computer-use",
			ToolName: "click", Online: true,
		},
	}

	routes := resolveFederatedTools(local, remote, "local")
	if len(routes) != 4 {
		t.Fatalf("expected 4 routes (1 merged gh/team, 1 separate gh/personal, 2 separate mail), got %d: %+v", len(routes), routes)
	}
	var mergedGH *federatedToolRoute
	mailCount := 0
	for i := range routes {
		r := &routes[i]
		if r.serverName == "computer-use" {
			t.Fatalf("computer-use must never be exposed from remote catalog")
		}
		if r.serverName == "gh" && r.identityLabel == "team" {
			mergedGH = r
		}
		if r.serverName == "mail" {
			mailCount++
		}
	}
	if mergedGH == nil || !mergedGH.isLocal || !slices.Equal(mergedGH.availableNodes, []string{"local", "mac-mini"}) {
		t.Fatalf("expected merged gh/team preferring local with both nodes, got %+v", mergedGH)
	}
	if mailCount != 2 {
		t.Fatalf("expected 2 separate mail routes (no false merge for empty env), got %d", mailCount)
	}
}

func TestFederationCallRoutingOfflineFallbackTimeoutAndLoopGuard(t *testing.T) {
	t.Parallel()
	mock := &mockRemoteMCPProvider{
		entries: []RemoteMCPToolEntry{
			{
				NodeID: "mac-mini", SourceNode: "mac-mini", ServerID: "linear", ServerName: "linear",
				SourceHarness: "claude", IdentityID: "work-1", IdentityLabel: "work", HasExplicitIdentity: true,
				Fingerprint: "fp-linear-work", ToolName: "get_issue", Description: strings.Repeat("x", 400), Online: true,
			},
			{
				NodeID: "predator", SourceNode: "predator", ServerID: "linear", ServerName: "linear",
				SourceHarness: "codex", IdentityID: "work-1", IdentityLabel: "work", HasExplicitIdentity: true,
				Fingerprint: "fp-linear-work", ToolName: "get_issue", Description: "Get issue", Online: false,
			},
		},
	}

	srv := NewServerWithOptions(ServerOptions{
		HubURL:      "http://127.0.0.1:1",
		SelfBotID:   "bot1",
		LocalNodeID: "macbook-pro",
		RemoteMCP:   mock,
	})
	defer func() { _ = srv.Close() }()

	// Discover returns provenance, schemaHash, and truncated description with [node/server] prefix.
	rawOut, isErr := srv.handleDiscoverTools(context.Background(), json.RawMessage(`{"query":"linear"}`))
	if isErr {
		t.Fatalf("discover_tools failed: %s", rawOut)
	}
	if !strings.Contains(rawOut, `"nodeId":"mac-mini"`) || !strings.Contains(rawOut, `"sourceHarness":"claude"`) || !strings.Contains(rawOut, `"identityLabel":"work"`) {
		t.Fatalf("missing provenance fields in discover_tools output: %s", rawOut)
	}
	if !strings.Contains(rawOut, "[mac-mini/linear] ") || !strings.Contains(rawOut, "...") {
		t.Fatalf("expected prefixed and truncated description, got: %s", rawOut)
	}

	// Cross-node call routes to exact nodeId/serverId/toolName with nonce & hop=1.
	callOut, isErr := srv.handleCallToolProxy(context.Background(), json.RawMessage(`{"name":"ext__linear__get_issue","arguments":{"id":"LIN-1"}}`))
	if isErr || callOut != "remote-ok:mac-mini:linear:get_issue" {
		t.Fatalf("unexpected remote call result (%v): %s", isErr, callOut)
	}
	if mock.lastReq.CallNonce == "" || mock.lastReq.HopCount != 1 {
		t.Fatalf("expected call-chain nonce & hop=1, got nonce=%q hop=%d", mock.lastReq.CallNonce, mock.lastReq.HopCount)
	}
	// CatalogCache served repeat lookup without re-querying provider.
	if got := mock.listCalls.Load(); got != 1 {
		t.Fatalf("expected CatalogCache hit (1 list call), got %d", got)
	}

	// Targeting offline node returns error + online fallback suggestion (no silent drift).
	offOut, isErr := srv.handleCallToolProxy(context.Background(), json.RawMessage(`{"name":"ext__linear__get_issue","nodeId":"predator"}`))
	if !isErr || !strings.Contains(offOut, "offline") || !strings.Contains(offOut, "mac-mini") {
		t.Fatalf("expected offline error with mac-mini fallback, got (%v): %s", isErr, offOut)
	}

	// Non-idempotent timeout returns UNKNOWN_OUTCOME and does NOT auto-retry.
	mock.callCalls.Store(0)
	mock.callFn = func(_ context.Context, _ RemoteMCPCallRequest) (string, bool, error) {
		return "", true, context.DeadlineExceeded
	}
	toOut, isErr := srv.handleCallToolProxy(context.Background(), json.RawMessage(`{"name":"ext__linear__get_issue","arguments":{}}`))
	if !isErr || !strings.Contains(toOut, "UNKNOWN_OUTCOME") || mock.callCalls.Load() != 1 {
		t.Fatalf("expected single-attempt UNKNOWN_OUTCOME on timeout, got calls=%d isErr=%v out=%s", mock.callCalls.Load(), isErr, toOut)
	}

	// textOnly role strictly blocks external/remote MCP.
	textSrv := NewServerWithOptions(ServerOptions{
		HubURL:    "http://127.0.0.1:1",
		SelfBotID: "bot1",
		TextOnly:  true,
		RemoteMCP: mock,
	})
	defer func() { _ = textSrv.Close() }()
	if textSrv.externalToolsAllowed() {
		t.Fatalf("textOnly server must never allow external/remote MCP tools")
	}

	// Loop guard rejects hop_count >= defaultMaxMCPHopCount.
	loopSrv := NewServerWithOptions(ServerOptions{
		HubURL:    "http://127.0.0.1:1",
		SelfBotID: "bot1",
		RemoteMCP: mock,
		HopCount:  defaultMaxMCPHopCount,
	})
	defer func() { _ = loopSrv.Close() }()
	loopOut, isErr := loopSrv.handleCallToolProxy(context.Background(), json.RawMessage(`{"name":"ext__linear__get_issue"}`))
	if !isErr || !strings.Contains(loopOut, "hop_count") {
		t.Fatalf("expected hop_count loop rejection, got (%v): %s", isErr, loopOut)
	}

	// CatalogCache expires cleanly after TTL (injectable clock, zero sleep).
	now := time.Now()
	cc := NewCatalogCache(5 * time.Second)
	cc.nowFn = func() time.Time { return now }
	cc.Set(mock.entries)
	if _, ok := cc.Get(); !ok {
		t.Fatalf("expected immediate cache hit")
	}
	now = now.Add(6 * time.Second)
	if _, ok := cc.Get(); ok {
		t.Fatalf("expected cache expiry after TTL")
	}

	// CatalogCache.SetError negative-caches failed probes for a short TTL window.
	cc.SetError(2 * time.Second)
	if entries, ok := cc.Get(); !ok || len(entries) != 0 {
		t.Fatalf("expected empty negative-cache hit, got ok=%v len=%d", ok, len(entries))
	}
	now = now.Add(3 * time.Second)
	if _, ok := cc.Get(); ok {
		t.Fatalf("expected negative-cache expiry after error TTL")
	}
}

func TestLoadHostMCPServersGatewayHarnessDedupAndProxyURL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 4 harnesses all pointing to the same local magpie gateway with per-harness path suffix,
	// plus a distinct service on the same port (/mcp/github) that MUST NOT merge with magpie.
	geminiDir := filepath.Join(home, ".gemini", "config")
	codexDir := filepath.Join(home, ".codex")
	ocDir := filepath.Join(home, ".config", "opencode")
	for _, d := range []string{geminiDir, codexDir, ocDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(geminiDir, "mcp_config.json"), []byte(`{
		"mcpServers": {
			"magpie": {"serverUrl": "http://127.0.0.1:3425/mcp/magpie/hub/agy"},
			"github": {"serverUrl": "http://127.0.0.1:3425/mcp/github"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{
		"mcpServers": {
			"magpie": {"type": "http", "url": "http://127.0.0.1:3425/mcp/magpie/hub/claude"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(strings.Join([]string{
		`[mcp_servers.magpie]`,
		`url = "http://127.0.0.1:3425/mcp/magpie/hub/codex"`,
		`[mcp_servers.remote_via_proxy]`,
		`command = "npx"`,
		`args = ["-y", "mcp-remote", "https://mcp.example.com:443/v1/sse/?token=secret123&profile=dev"]`,
	}, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "opencode.json"), []byte(`{
		"mcp": {
			"servers": {
				"magpie": {"type": "remote", "url": "http://127.0.0.1:3425/mcp/magpie/hub/opencode"},
				"remote_via_proxy": {"type": "remote", "url": "https://mcp.example.com/v1/sse?profile=dev"}
			}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	servers, _, err := LoadHostMCPServers("")
	if err != nil {
		t.Fatalf("LoadHostMCPServers: %v", err)
	}
	if len(servers) != 3 {
		t.Fatalf("expected 3 deduplicated servers (magpie, github, remote_via_proxy), got %d: %+v", len(servers), servers)
	}
	magpie, ok := servers["magpie"]
	if !ok {
		t.Fatalf("missing magpie in %+v", servers)
	}
	if magpie.SourceHarness != "gemini, claude, codex, opencode" {
		t.Fatalf("expected merged source harnesses, got %q", magpie.SourceHarness)
	}
	if magpie.TargetFingerprint == "" {
		t.Fatalf("expected non-empty TargetFingerprint for HTTP gateway magpie")
	}
	gh, ok := servers["github"]
	if !ok || gh.TargetFingerprint == "" || gh.TargetFingerprint == magpie.TargetFingerprint {
		t.Fatalf("github on same port must stay distinct from magpie: gh=%+v magpie=%+v", gh, magpie)
	}
	rvp, ok := servers["remote_via_proxy"]
	if !ok || rvp.SourceHarness != "codex, opencode" || rvp.TargetFingerprint == "" {
		t.Fatalf("expected stdio mcp-remote and direct HTTP to deduplicate: %+v", rvp)
	}

	// Cross-node federation merges HTTP gateway entries by TargetFingerprint while preferring local.
	local := []externalToolEntry{{
		namespacedName:    "ext__magpie__search",
		serverID:          "magpie",
		serverName:        "magpie",
		sourceHarness:     magpie.SourceHarness,
		sourceNode:        "macbook",
		identityID:        "default",
		identityLabel:     "default",
		targetFingerprint: magpie.TargetFingerprint,
		remoteName:        "search",
		def:               map[string]any{"description": "Search"},
	}}
	remote := []RemoteMCPToolEntry{
		{
			NodeID:            "mac-mini",
			SourceNode:        "mac-mini",
			ServerID:          "magpie",
			ServerName:        "magpie",
			SourceHarness:     "gemini, claude",
			IdentityID:        "default",
			IdentityLabel:     "default",
			TargetFingerprint: magpie.TargetFingerprint,
			ToolName:          "search",
			Online:            true,
		},
		{
			NodeID:            "predator",
			SourceNode:        "predator",
			ServerID:          "magpie",
			ServerName:        "magpie",
			SourceHarness:     "gemini, opencode",
			IdentityID:        "default",
			IdentityLabel:     "default",
			TargetFingerprint: magpie.TargetFingerprint,
			ToolName:          "search",
			Online:            true,
		},
	}
	routes := resolveFederatedTools(local, remote, "macbook")
	if len(routes) != 1 || !routes[0].isLocal || !slices.Equal(routes[0].availableNodes, []string{"macbook", "mac-mini", "predator"}) {
		t.Fatalf("expected 1 merged magpie route across 3 nodes preferring local, got %+v", routes)
	}
}
