package mcp

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
	"strings"
)

func wakeupToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "wakeup_schedule",
			"description": "Schedule a non-blocking deferred or dependency-triggered wakeup for a bot or task, then yield your turn until it fires; fires immediately if waitTargets are already settled.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"targetKind": map[string]any{
						"type":        "string",
						"enum":        []string{"bot", "task"},
						"description": "Target kind (default 'bot').",
					},
					"targetId": map[string]any{
						"type":        "string",
						"description": "Bot or task ID (default self).",
					},
					"waitTargets": map[string]any{
						"type":        "array",
						"description": "Upstream deps to wait for.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"kind": map[string]any{
									"type":        "string",
									"enum":        []string{"bot", "session", "task"},
									"description": "Dep kind.",
								},
								"id": map[string]any{
									"type":        "string",
									"description": "Dep ID.",
								},
								"label": map[string]any{
									"type":        "string",
									"description": "Label.",
								},
								"minTurn": map[string]any{
									"type":        "integer",
									"description": "Min turn count.",
								},
							},
							"required": []string{"kind", "id"},
						},
					},
					"waitMode": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "any"},
						"description": "Wait mode (default 'all').",
					},
					"delaySec": map[string]any{
						"type":        "integer",
						"description": "Delay seconds.",
					},
					"fireAt": map[string]any{
						"type":        "string",
						"description": "RFC3339 fire time.",
					},
					"timeoutSec": map[string]any{
						"type":        "integer",
						"description": "Wait timeout seconds.",
					},
					"timeoutAt": map[string]any{
						"type":        "string",
						"description": "RFC3339 wait timeout.",
					},
					"prompt": map[string]any{
						"type":        "string",
						"description": "Prompt delivered on wakeup.",
					},
					"passSummary": map[string]any{
						"type":        "boolean",
						"description": "Include upstream summary (default true).",
					},
				},
				"required": []string{"prompt"},
			},
		},
		{
			"name":        "wakeup_list",
			"description": "List deferred/dependency wakeups filtered by targetKind, targetId, or status.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"targetKind": map[string]any{
						"type":        "string",
						"enum":        []string{"bot", "task"},
						"description": "Optional target kind filter.",
					},
					"targetId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID or task ID filter.",
					},
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "pending", "delivering", "fired", "failed", "cancelled", "expired"},
						"description": "Optional status filter (omit or pass 'all' to include terminal states).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Optional maximum number of wakeups to return.",
					},
				},
			},
		},
		{
			"name":        "wakeup_cancel",
			"description": "Cancel a pending deferred/dependency wakeup by ID.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "The wakeup ID to cancel.",
					},
				},
				"required": []string{"id"},
			},
		},
	}
}

func (s *Server) callWakeupTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, bool) {
	switch name {
	case "wakeup_schedule":
		var args pebbleapi.ScheduleWakeupRequest
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		if strings.TrimSpace(args.Prompt) == "" {
			return "prompt is required", true, true
		}
		body, err := s.client.ScheduleWakeup(ctx, args)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "wakeup_list":
		var args struct {
			TargetKind string `json:"targetKind"`
			TargetID   string `json:"targetId"`
			Status     string `json:"status"`
			Limit      int    `json:"limit"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		body, err := s.client.ListWakeups(ctx, pebbleapi.ListWakeupsRequest{
			TargetKind: args.TargetKind,
			TargetID:   args.TargetID,
			Status:     args.Status,
			Limit:      args.Limit,
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "wakeup_cancel":
		var args struct {
			ID string `json:"id"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		if strings.TrimSpace(args.ID) == "" {
			return "id is required", true, true
		}
		body, err := s.client.CancelWakeup(ctx, args.ID)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	default:
		return "", false, false
	}
}
