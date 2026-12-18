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
			"description": "Schedule a deferred or dependency-triggered wakeup for a bot or sub-bot task. Fires after a delay/fireAt time and/or once specified waitTargets (bot, session, or task) settle. Non-blocking; if dependencies are already satisfied on register, fires immediately.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"targetKind": map[string]any{
						"type":        "string",
						"enum":        []string{"bot", "task"},
						"description": "Target kind to wake ('bot' or 'task'; defaults to 'bot').",
					},
					"targetId": map[string]any{
						"type":        "string",
						"description": "Target bot ID or task ID (defaults to this bot when targetKind is 'bot').",
					},
					"waitTargets": map[string]any{
						"type":        "array",
						"description": "Optional list of upstream dependencies to wait for before firing.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"kind": map[string]any{
									"type":        "string",
									"enum":        []string{"bot", "session", "task"},
									"description": "Dependency kind: 'bot', 'session', or 'task'.",
								},
								"id": map[string]any{
									"type":        "string",
									"description": "Bot ID, session ID, or task ID to wait for.",
								},
								"label": map[string]any{
									"type":        "string",
									"description": "Optional human-readable label for the dependency.",
								},
								"minTurn": map[string]any{
									"type":        "integer",
									"description": "Optional minimum session turn count required for bot/session dependencies.",
								},
							},
							"required": []string{"kind", "id"},
						},
					},
					"waitMode": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "any"},
						"description": "Whether to wait for 'all' or 'any' waitTargets (default 'all').",
					},
					"delaySec": map[string]any{
						"type":        "integer",
						"description": "Optional delay in seconds before firing.",
					},
					"fireAt": map[string]any{
						"type":        "string",
						"description": "Optional RFC3339 timestamp to fire at.",
					},
					"timeoutSec": map[string]any{
						"type":        "integer",
						"description": "Optional timeout in seconds when waiting on dependencies.",
					},
					"timeoutAt": map[string]any{
						"type":        "string",
						"description": "Optional RFC3339 timeout timestamp when waiting on dependencies.",
					},
					"prompt": map[string]any{
						"type":        "string",
						"description": "Instruction prompt delivered to the target when the wakeup fires.",
					},
					"passSummary": map[string]any{
						"type":        "boolean",
						"description": "Include bounded upstream output summaries when firing (default true).",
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
						"enum":        []string{"pending", "fired", "cancelled", "expired"},
						"description": "Optional status filter (e.g. 'pending').",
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
