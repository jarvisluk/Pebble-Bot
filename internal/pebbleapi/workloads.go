package pebbleapi

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

type ClaimWorkloadRequest struct {
	Key      string            `json:"key"`
	BotID    string            `json:"botId,omitempty"`
	PID      int               `json:"pid,omitempty"`
	TTLSec   int               `json:"ttlSec,omitempty"`
	Summary  string            `json:"summary,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type HeartbeatWorkloadRequest struct {
	Key     string `json:"key"`
	BotID   string `json:"botId,omitempty"`
	TTLSec  int    `json:"ttlSec,omitempty"`
	Summary string `json:"summary,omitempty"`
}

func (c *Client) ListWorkloads(ctx context.Context, botID string) ([]byte, error) {
	path := "/api/workloads"
	if bid := strings.TrimSpace(botID); bid != "" {
		path += "?botId=" + url.QueryEscape(bid)
	}
	return c.DoJSON(ctx, http.MethodGet, path, nil)
}

func (c *Client) ClaimWorkload(ctx context.Context, req ClaimWorkloadRequest) ([]byte, error) {
	if strings.TrimSpace(req.BotID) == "" && strings.TrimSpace(c.SelfBotID()) != "" {
		req.BotID = strings.TrimSpace(c.SelfBotID())
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/workloads/claim", req)
}

func (c *Client) HeartbeatWorkload(ctx context.Context, req HeartbeatWorkloadRequest) ([]byte, error) {
	if strings.TrimSpace(req.BotID) == "" && strings.TrimSpace(c.SelfBotID()) != "" {
		req.BotID = strings.TrimSpace(c.SelfBotID())
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/workloads/heartbeat", req)
}

func (c *Client) ReleaseWorkload(ctx context.Context, key, botID string) ([]byte, error) {
	payload := map[string]any{"key": strings.TrimSpace(key)}
	if bid := strings.TrimSpace(botID); bid != "" {
		payload["botId"] = bid
	} else if strings.TrimSpace(c.SelfBotID()) != "" {
		payload["botId"] = strings.TrimSpace(c.SelfBotID())
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/workloads/release", payload)
}
