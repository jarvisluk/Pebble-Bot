package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/mcp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMCPFederationPolicyAndTogglePersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port":3789}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &Hub{
		cfg: &config.HubConfig{
			ConfigPath:  cfgPath,
			ProjectRoot: dir,
		},
	}

	if err := h.SetGlobalMCPServerEnabled("Magpie", false); err != nil {
		t.Fatalf("SetGlobalMCPServerEnabled(false): %v", err)
	}
	allow, deny := h.GlobalMCPPolicy()
	if len(allow) != 0 || len(deny) != 1 || deny[0] != "magpie" {
		t.Fatalf("unexpected policy after disable: allow=%v deny=%v", allow, deny)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["mcpDeny"]; !ok {
		t.Fatalf("expected persisted mcpDeny in %s", string(raw))
	}

	if err := h.SetGlobalMCPServerEnabled("magpie", true); err != nil {
		t.Fatalf("SetGlobalMCPServerEnabled(true): %v", err)
	}
	_, deny = h.GlobalMCPPolicy()
	if len(deny) != 0 {
		t.Fatalf("expected empty deny after re-enable, got %v", deny)
	}
}

func TestHandleRPCMCPCallGuardrails(t *testing.T) {
	h := &Hub{
		cfg: &config.HubConfig{
			MCPDeny: []string{"blocked-srv"},
		},
	}

	// High-risk local execution server must be blocked from remote execution.
	for _, srv := range []string{"computer-use", "computer_use", "node_repl", "shell", "terminal"} {
		args, _ := json.Marshal(mcp.RemoteMCPCallRequest{
			ServerID: srv,
			ToolName: "run",
		})
		res := h.handleRPCMCPCall(context.Background(), args)
		if res.OK || !strings.Contains(res.Error, "blocked from remote execution") {
			t.Fatalf("expected %s to be blocked, got ok=%v err=%q", srv, res.OK, res.Error)
		}
	}

	// Hop count >= 4 must be rejected to prevent recursion loops.
	loopArgs, _ := json.Marshal(mcp.RemoteMCPCallRequest{
		ServerID: "safe-srv",
		ToolName: "ping",
		HopCount: 4,
	})
	res := h.handleRPCMCPCall(context.Background(), loopArgs)
	if res.OK || !strings.Contains(res.Error, "hop_count") {
		t.Fatalf("expected hop_count rejection, got ok=%v err=%q", res.OK, res.Error)
	}

	// Explicit Deny must always win over default-allow.
	denyArgs, _ := json.Marshal(mcp.RemoteMCPCallRequest{
		ServerID: "blocked-srv",
		ToolName: "list",
	})
	res = h.handleRPCMCPCall(context.Background(), denyArgs)
	if res.OK || !strings.Contains(res.Error, "denied by policy") {
		t.Fatalf("expected deny rejection, got ok=%v err=%q", res.OK, res.Error)
	}
}

func TestMergeMCPPolicyLists(t *testing.T) {
	got := mergeMCPPolicyLists([]string{"a", "B"}, []string{"b", "c", " "})
	if len(got) != 3 || got[0] != "a" || got[1] != "B" || got[2] != "c" {
		t.Fatalf("unexpected merged policy: %v", got)
	}
	if mergeMCPPolicyLists(nil, nil) != nil {
		t.Fatalf("expected nil when both lists empty")
	}
}

func TestIsRemoteHighRiskServer(t *testing.T) {
	if !isRemoteHighRiskServer("computer-use") || !isRemoteHighRiskServer("NODE_REPL") {
		t.Fatal("expected high-risk servers to be flagged")
	}
	if isRemoteHighRiskServer("magpie") || isRemoteHighRiskServer("github") {
		t.Fatal("expected normal MCP servers not to be flagged")
	}
}

func TestMCPCatalogCacheHelpersAndInvalidation(t *testing.T) {
	h := &Hub{}
	c := h.mcpCatalogCache()
	if c == nil {
		t.Fatal("expected non-nil catalog cache")
	}
	sample := []mcp.RemoteMCPToolEntry{{
		NodeID:      "node-a",
		ServerID:    "magpie",
		ToolName:    "ping",
		Description: "desc",
		InputSchema: map[string]any{"type": "object"},
	}}
	stripped := stripMCPCatalogSchemas(sample)
	if len(stripped) != 1 || stripped[0].InputSchema != nil || stripped[0].Description != "" {
		t.Fatalf("expected stripped schema/description, got %+v", stripped)
	}
	if sample[0].InputSchema == nil || sample[0].Description == "" {
		t.Fatal("stripMCPCatalogSchemas mutated input slice")
	}
	c.mu.Lock()
	c.local = mcpCatalogCacheEntry{entries: sample, fetchedAt: time.Now(), policyKey: mcpPolicyCacheKey(nil, nil)}
	c.remote["remote:node-a"] = mcpCatalogCacheEntry{entries: sample, fetchedAt: time.Now(), policyKey: "full"}
	c.mu.Unlock()
	h.InvalidateMCPCatalogCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.local.entries) != 0 || len(c.remote) != 0 {
		t.Fatalf("expected cache cleared after invalidation, local=%d remote=%d", len(c.local.entries), len(c.remote))
	}
}

func TestLocalCatalogServerReuseAndCleanup(t *testing.T) {
	h := &Hub{}
	defer h.closeMCPCatalogCache()

	pk1 := mcpPolicyCacheKey(nil, nil)
	s1 := h.getOrCreateLocalCatalogServer(nil, nil, pk1)
	if s1 == nil {
		t.Fatal("expected non-nil local catalog server")
	}
	s2 := h.getOrCreateLocalCatalogServer(nil, nil, pk1)
	if s1 != s2 {
		t.Fatal("expected local catalog server to be reused for same policyKey")
	}

	pk2 := mcpPolicyCacheKey(nil, []string{"magpie"})
	s3 := h.getOrCreateLocalCatalogServer(nil, []string{"magpie"}, pk2)
	if s3 == nil || s3 == s1 {
		t.Fatal("expected new local catalog server when policyKey changes")
	}

	h.InvalidateMCPCatalogCache()
	c := h.mcpCatalogCache()
	c.mu.Lock()
	if c.localSrv != nil || c.localSrvPolicy != "" {
		c.mu.Unlock()
		t.Fatal("expected localSrv cleared on InvalidateMCPCatalogCache")
	}
	c.mu.Unlock()

	h.closeMCPCatalogCache()
	if _, ok := hubMCPCatalogCaches.Load(h); ok {
		t.Fatal("expected hubMCPCatalogCaches entry removed on closeMCPCatalogCache")
	}
}

func TestListMCPServersSummaryDedupesGatewayAcrossHarnessesAndNodes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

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
			"magpie": {"serverUrl": "http://127.0.0.1:3425/mcp/magpie/hub/agy"}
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
		`[mcp_servers.node_repl]`,
		`command = "/usr/local/bin/node_repl"`,
		`[mcp_servers.node_repl.env]`,
		`ACCOUNT = "codex-acct"`,
	}, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "opencode.json"), []byte(`{
		"mcp": {
			"node_repl": {"type": "local", "command": ["/usr/local/bin/node_repl"], "environment": {"ACCOUNT": "oc-acct"}},
			"servers": {
				"magpie": {"type": "remote", "url": "http://127.0.0.1:3425/mcp/magpie/hub/opencode"}
			}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	h := &Hub{
		cfg: &config.HubConfig{},
	}
	defer h.closeMCPCatalogCache()

	// Warm local catalog cache with 2 tools for magpie so local toolCount is populated without spawning.
	localCfgs := mcp.ExportLocalServerConfigs("", h.localMCPNodeID(), nil, nil)
	var magpieTargetFP string
	for _, cfg := range localCfgs {
		if cfg.ServerName == "magpie" {
			magpieTargetFP = cfg.TargetFingerprint
		}
	}
	if magpieTargetFP == "" {
		t.Fatalf("expected non-empty TargetFingerprint for local magpie, got %+v", localCfgs)
	}

	c := h.mcpCatalogCache()
	c.mu.Lock()
	c.local = mcpCatalogCacheEntry{
		policyKey: mcpPolicyCacheKey(nil, nil),
		fetchedAt: time.Now(),
		entries: []mcp.RemoteMCPToolEntry{
			{
				NodeID:            h.localMCPNodeID(),
				SourceNode:        h.localMCPNodeID(),
				ServerID:          "magpie",
				ServerName:        "magpie",
				SourceHarness:     "gemini",
				IdentityID:        "default",
				IdentityLabel:     "default",
				TargetFingerprint: magpieTargetFP,
				ToolName:          "tool_a",
				Online:            true,
			},
			{
				NodeID:            h.localMCPNodeID(),
				SourceNode:        h.localMCPNodeID(),
				ServerID:          "magpie",
				ServerName:        "magpie",
				SourceHarness:     "gemini",
				IdentityID:        "default",
				IdentityLabel:     "default",
				TargetFingerprint: magpieTargetFP,
				ToolName:          "tool_b",
				Online:            true,
			},
		},
	}
	c.mu.Unlock()

	got := h.ListMCPServersSummary(context.Background())
	// Expect 1 merged magpie + 2 distinct local-only node_repl identities = 3 rows.
	if len(got) != 3 {
		t.Fatalf("expected 3 summary rows (1 magpie + 2 node_repl), got %d: %+v", len(got), got)
	}
	var magpieRow *MCPServerSummary
	nodeReplCount := 0
	for i := range got {
		if got[i].ServerName == "magpie" {
			magpieRow = &got[i]
		}
		if got[i].ServerName == "node_repl" {
			nodeReplCount++
			if !got[i].RemoteBlocked {
				t.Fatalf("expected node_repl to be marked RemoteBlocked/Local only: %+v", got[i])
			}
		}
	}
	if magpieRow == nil {
		t.Fatalf("missing magpie row in %+v", got)
	}
	if magpieRow.ToolCount != 2 {
		t.Fatalf("expected local cached toolCount=2 for magpie, got %d", magpieRow.ToolCount)
	}
	if magpieRow.SourceHarness != "gemini, claude, codex, opencode" {
		t.Fatalf("expected merged harnesses on magpie row, got %q", magpieRow.SourceHarness)
	}
	if nodeReplCount != 2 {
		t.Fatalf("expected 2 distinct node_repl rows for different identities, got %d", nodeReplCount)
	}
}
