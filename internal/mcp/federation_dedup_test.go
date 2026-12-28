package mcp

import (
	"testing"
)

func TestComputeMCPCanonicalEndpointKeyDedupesHTTPAndStdioAcrossHosts(t *testing.T) {
	t.Parallel()

	// 1. HTTP MCP servers with different aliases on two hosts pointing to the same URL + same identity must share EndpointKey.
	hostA := decorateHostMCPConfig("linear", HostMCPServerConfig{
		URL: "https://mcp.linear.app/sse",
	}, "claude", "macbook")
	hostB := decorateHostMCPConfig("linear-work-alias", HostMCPServerConfig{
		URL: "https://mcp.linear.app/sse?token=secret-ignored",
	}, "codex", "predator")
	if hostA.EndpointKey == "" || hostA.EndpointKey != hostB.EndpointKey {
		t.Fatalf("expected identical HTTP EndpointKey across aliases, got A=%q B=%q", hostA.EndpointKey, hostB.EndpointKey)
	}
	if hostA.CanonicalEndpoint != "https://mcp.linear.app/sse" {
		t.Fatalf("unexpected CanonicalEndpoint: %q", hostA.CanonicalEndpoint)
	}

	// 2. Same HTTP URL with DIFFERENT credentials / identity must NOT collapse into one EndpointKey.
	acct1 := decorateHostMCPConfig("linear", HostMCPServerConfig{
		URL:     "https://mcp.linear.app/sse",
		Headers: map[string]string{"Authorization": "Bearer token-alice"},
	}, "claude", "macbook")
	acct2 := decorateHostMCPConfig("linear", HostMCPServerConfig{
		URL:     "https://mcp.linear.app/sse",
		Headers: map[string]string{"Authorization": "Bearer token-bob"},
	}, "claude", "predator")
	if acct1.EndpointKey == "" || acct2.EndpointKey == "" || acct1.EndpointKey == acct2.EndpointKey {
		t.Fatalf("distinct identities on same URL must have distinct EndpointKey: acct1=%q acct2=%q", acct1.EndpointKey, acct2.EndpointKey)
	}

	// 3. Stdio MCP servers across macOS (/Users/alice) and Linux (/home/bob) with same relative script path must share EndpointKey.
	macStdio := decorateHostMCPConfig("my-local-mcp", HostMCPServerConfig{
		Command: "/opt/homebrew/bin/node",
		Args:    []string{"/Users/alice/mcp/server.js", "--port", "0"},
	}, "claude", "macbook")
	linuxStdio := decorateHostMCPConfig("local_mcp_alias", HostMCPServerConfig{
		Command: "/usr/bin/node",
		Args:    []string{"/home/bob/mcp/server.js", "--port", "0"},
	}, "codex", "predator")
	if macStdio.EndpointKey == "" || macStdio.EndpointKey != linuxStdio.EndpointKey {
		t.Fatalf("expected identical stdio EndpointKey across macOS/Linux home paths, got mac=%q (%q) linux=%q (%q)",
			macStdio.EndpointKey, macStdio.CanonicalEndpoint, linuxStdio.EndpointKey, linuxStdio.CanonicalEndpoint)
	}

	// 4. Package runner flags (npx -y vs /opt/homebrew/bin/npx vs pnpm dlx) normalize to the same EndpointKey.
	npxA := decorateHostMCPConfig("filesystem", HostMCPServerConfig{
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", "$HOME/docs"},
	}, "claude", "macbook")
	npxB := decorateHostMCPConfig("fs", HostMCPServerConfig{
		Command: "/opt/homebrew/bin/npx",
		Args:    []string{"--yes", "@modelcontextprotocol/server-filesystem", "/Users/alice/docs"},
	}, "codex", "mac-mini")
	pnpmC := decorateHostMCPConfig("fs-linux", HostMCPServerConfig{
		Command: "pnpm",
		Args:    []string{"dlx", "@modelcontextprotocol/server-filesystem", "/home/acer/docs"},
	}, "opencode", "predator")
	if npxA.EndpointKey == "" || npxA.EndpointKey != npxB.EndpointKey || npxA.EndpointKey != pnpmC.EndpointKey {
		t.Fatalf("expected identical package-runner EndpointKey: A=%q (%q) B=%q (%q) C=%q (%q)",
			npxA.EndpointKey, npxA.CanonicalEndpoint, npxB.EndpointKey, npxB.CanonicalEndpoint, pnpmC.EndpointKey, pnpmC.CanonicalEndpoint)
	}

	// 5. AggregatorPolicy.AllowsServerConfig denies by EndpointKey across all aliases.
	policy := NewDefaultAllowAggregatorPolicy(nil, []string{hostA.EndpointKey})
	if policy.AllowsServerConfig("linear", "linear", hostA.EndpointKey) {
		t.Fatal("expected EndpointKey deny rule to block hostA")
	}
	if policy.AllowsServerConfig("linear-work-alias", "linear-work-alias", hostB.EndpointKey) {
		t.Fatal("expected EndpointKey deny rule to block hostB alias")
	}
	if !policy.AllowsServerConfig("linear", "linear", acct1.EndpointKey) {
		t.Fatal("expected distinct-identity EndpointKey to remain allowed")
	}
}
