package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

type stubRemoteMCPProvider struct {
	catalog      []RemoteMCPToolEntry
	onCallRemote func(ctx context.Context, req RemoteMCPCallRequest) (string, bool, error)
}

func (p *stubRemoteMCPProvider) ListRemoteTools(ctx context.Context) ([]RemoteMCPToolEntry, error) {
	return p.catalog, nil
}

func (p *stubRemoteMCPProvider) CallRemoteTool(ctx context.Context, req RemoteMCPCallRequest) (string, bool, error) {
	return p.onCallRemote(ctx, req)
}

func TestRemoteMCPStandbyReadFailoverAndWriteUnknownOutcome(t *testing.T) {
	t.Parallel()
	var standbyReadCalls atomic.Int32
	var standbyWriteCalls atomic.Int32

	catalog := []RemoteMCPToolEntry{
		{
			NodeID:      "peer-offline",
			ServerID:    "github",
			ServerName:  "github",
			Fingerprint: "fp-github",
			ToolName:    "list_repos",
			Online:      false,
			ReadOnly:    true,
		},
		{
			NodeID:      "peer-standby",
			ServerID:    "github",
			ServerName:  "github",
			Fingerprint: "fp-github",
			ToolName:    "list_repos",
			Online:      true,
			ReadOnly:    true,
		},
		{
			NodeID:      "peer-offline",
			ServerID:    "github",
			ServerName:  "github",
			Fingerprint: "fp-github",
			ToolName:    "delete_repo",
			Online:      false,
			ReadOnly:    false,
		},
		{
			NodeID:      "peer-standby",
			ServerID:    "github",
			ServerName:  "github",
			Fingerprint: "fp-github",
			ToolName:    "delete_repo",
			Online:      true,
			ReadOnly:    false,
		},
	}

	provider := &stubRemoteMCPProvider{
		catalog: catalog,
		onCallRemote: func(ctx context.Context, req RemoteMCPCallRequest) (string, bool, error) {
			if req.NodeID == "peer-offline" {
				return "", true, errors.New("peer-offline is offline")
			}
			if req.NodeID == "peer-standby" && req.ToolName == "list_repos" {
				standbyReadCalls.Add(1)
				return `{"repos":["pebble"],"executedOn":"peer-standby"}`, false, nil
			}
			if req.NodeID == "peer-standby" && req.ToolName == "delete_repo" {
				standbyWriteCalls.Add(1)
				return `{"deleted":true}`, false, nil
			}
			return "", true, errors.New("unexpected route")
		},
	}

	srv := NewServerWithOptions(ServerOptions{
		HubURL:    "http://127.0.0.1:1",
		SelfBotID: "amber",
		RemoteMCP: provider,
	})

	routes := srv.listFederatedTools(context.Background())
	var readToolKey, writeToolKey string
	for _, r := range routes {
		switch r.remoteName {
		case "list_repos":
			readToolKey = r.toolKey
		case "delete_repo":
			writeToolKey = r.toolKey
		}
	}
	if readToolKey == "" || writeToolKey == "" {
		t.Fatalf("expected discovered federated tool keys, got routes=%+v", routes)
	}

	// 1. Read-only MCP tool targeting offline node MUST automatically fail over to online standby.
	readOut, isErr := srv.callFederatedTool(context.Background(), readToolKey, "peer-offline", "", "", false, json.RawMessage(`{}`))
	if isErr {
		t.Fatalf("expected read-only MCP failover to succeed, got error: %s", readOut)
	}
	if !strings.Contains(readOut, "peer-standby") || standbyReadCalls.Load() != 1 {
		t.Fatalf("expected read-only MCP routed to standby once, calls=%d out=%s", standbyReadCalls.Load(), readOut)
	}

	// 2. Write MCP tool targeting offline node MUST NOT fail over/retry and MUST report UNKNOWN_OUTCOME.
	writeOut, isErr := srv.callFederatedTool(context.Background(), writeToolKey, "peer-offline", "", "", false, json.RawMessage(`{"repo":"important"}`))
	if !isErr {
		t.Fatalf("expected write MCP call on offline host to fail, got: %s", writeOut)
	}
	if !strings.Contains(writeOut, "UNKNOWN_OUTCOME") || !strings.Contains(strings.ToLower(writeOut), "outcome unknown") {
		t.Fatalf("expected UNKNOWN_OUTCOME message for write MCP tool, got %q", writeOut)
	}
	if standbyWriteCalls.Load() != 0 {
		t.Fatalf("write MCP tool must NEVER fail over to standby, got %d calls", standbyWriteCalls.Load())
	}
}
