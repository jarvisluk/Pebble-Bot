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

// ToolTelemetryEvent carries structured metadata for a proxied `call_tool`
// invocation so Hub records the unpacked secondary tool name and error status
// in bot_task_events and messages.tools_json without changing UI string formats.
type ToolTelemetryEvent struct {
	Tool       string `json:"tool"`
	TargetTool string `json:"targetTool,omitempty"`
	NodeID     string `json:"nodeId,omitempty"`
	ServerID   string `json:"serverId,omitempty"`
	IsError    bool   `json:"isError,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
	ErrorBrief string `json:"errorBrief,omitempty"`
}

func (c *Client) ReportToolTelemetry(ctx context.Context, ev ToolTelemetryEvent) error {
	_, err := c.DoJSON(WithNoDialRetry(ctx), http.MethodPost, "/api/mcp/tool-event", ev)
	return err
}
