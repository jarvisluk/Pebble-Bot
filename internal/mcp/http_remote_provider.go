package mcp

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// HTTPRemoteMCPProvider implements RemoteMCPProvider over a running Pebble Hub's
// /api/mcp/catalog and /api/mcp/call endpoints.
type HTTPRemoteMCPProvider struct {
	client *pebbleapi.Client
}

func NewHTTPRemoteMCPProvider(client *pebbleapi.Client) *HTTPRemoteMCPProvider {
	if client == nil {
		return nil
	}
	return &HTTPRemoteMCPProvider{client: client}
}

func (p *HTTPRemoteMCPProvider) ListRemoteTools(ctx context.Context) ([]RemoteMCPToolEntry, error) {
	if p == nil || p.client == nil {
		return nil, nil
	}
	raw, err := p.client.ListMCPCatalog(ctx)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var direct []RemoteMCPToolEntry
	if err := json.Unmarshal(raw, &direct); err == nil {
		return direct, nil
	}
	var wrapped struct {
		Tools []RemoteMCPToolEntry `json:"tools"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.Tools, nil
}

func (p *HTTPRemoteMCPProvider) CallRemoteTool(ctx context.Context, req RemoteMCPCallRequest) (string, bool, error) {
	if p == nil || p.client == nil {
		return "", true, errors.New("remote MCP client unavailable")
	}
	raw, err := p.client.CallMCPTool(ctx, req)
	if err != nil {
		return "", true, err
	}
	var resp struct {
		Output  string `json:"output"`
		IsError bool   `json:"isError"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return string(raw), false, nil
	}
	if resp.IsError {
		if msg := strings.TrimSpace(resp.Error); msg != "" {
			return msg, true, nil
		}
		return resp.Output, true, nil
	}
	return resp.Output, false, nil
}
