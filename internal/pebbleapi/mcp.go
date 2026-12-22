package pebbleapi

import (
	"context"
	"net/http"
)

func (c *Client) ListMCPCatalog(ctx context.Context) ([]byte, error) {
	return c.DoJSON(WithNoDialRetry(ctx), http.MethodGet, "/api/mcp/catalog", nil)
}

func (c *Client) CallMCPTool(ctx context.Context, payload any) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/mcp/call", payload)
}

func (c *Client) ListMCPServers(ctx context.Context) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodGet, "/api/mcp/servers", nil)
}

func (c *Client) UpdateMCPServer(ctx context.Context, payload any) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPatch, "/api/mcp/servers", payload)
}
