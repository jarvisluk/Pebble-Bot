package mcp

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
	"strings"
)

func workloadToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "workload_list",
			"description": "List active mesh workload leases, optionally filtered by botId.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional bot ID filter.",
					},
				},
			},
		},
		{
			"name":        "workload_claim",
			"description": "Claim or renew a mesh workload lease on the current host so routines bound to that workloadKey run here.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "string",
						"description": "Unique workload key to claim (e.g. 'live-recorder').",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional bot ID owning the workload (defaults to this bot).",
					},
					"pid": map[string]any{
						"type":        "integer",
						"description": "Optional local process PID associated with this workload.",
					},
					"ttlSec": map[string]any{
						"type":        "integer",
						"description": "Optional lease TTL in seconds.",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "Optional short status summary for the workload.",
					},
					"metadata": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
						"description":          "Optional string key-value metadata attached to the lease.",
					},
				},
				"required": []string{"key"},
			},
		},
		{
			"name":        "workload_heartbeat",
			"description": "Refresh the TTL and optional summary of an active mesh workload lease.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "string",
						"description": "Workload key to renew.",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional bot ID owning the workload (defaults to this bot).",
					},
					"ttlSec": map[string]any{
						"type":        "integer",
						"description": "Optional updated TTL in seconds.",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "Optional updated status summary.",
					},
				},
				"required": []string{"key"},
			},
		},
		{
			"name":        "workload_release",
			"description": "Release a mesh workload lease owned by this host.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "string",
						"description": "Workload key to release.",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional bot ID owning the workload (defaults to this bot).",
					},
				},
				"required": []string{"key"},
			},
		},
	}
}

func (s *Server) callWorkloadTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, bool) {
	switch name {
	case "workload_list":
		var args struct {
			BotID string `json:"botId"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		body, err := s.client.ListWorkloads(ctx, args.BotID)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "workload_claim":
		var args pebbleapi.ClaimWorkloadRequest
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		if strings.TrimSpace(args.Key) == "" {
			return "key is required", true, true
		}
		body, err := s.client.ClaimWorkload(ctx, args)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "workload_heartbeat":
		var args pebbleapi.HeartbeatWorkloadRequest
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		if strings.TrimSpace(args.Key) == "" {
			return "key is required", true, true
		}
		body, err := s.client.HeartbeatWorkload(ctx, args)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "workload_release":
		var args struct {
			Key   string `json:"key"`
			BotID string `json:"botId"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		if strings.TrimSpace(args.Key) == "" {
			return "key is required", true, true
		}
		body, err := s.client.ReleaseWorkload(ctx, args.Key, args.BotID)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	default:
		return "", false, false
	}
}
