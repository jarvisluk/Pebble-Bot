package mcp

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
	"strings"
)

func contextToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "compact_context",
			"description": "Fold completed work into a reversible block. Use timing='after_turn' only at >=50% context or long sessions; at <50% use 'on_cold' to keep warm cache.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Target bot ID (default self).",
					},
					"topic": map[string]any{
						"type":        "string",
						"description": "Short milestone title.",
					},
					"goal": map[string]any{
						"type":        "string",
						"description": "Core user goal and constraints.",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "Key decisions, paths, errors, next steps.",
					},
					"confirmedDecisions": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Confirmed architectural or scope decisions.",
					},
					"keyFiles": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Key file paths.",
					},
					"activeErrors": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Exact unresolved errors.",
					},
					"openTasks": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Remaining open tasks.",
					},
					"timing": map[string]any{
						"type":        "string",
						"enum":        []string{"after_turn", "on_cold", "now"},
						"description": "'after_turn' (default, >=50%/long), 'on_cold' (<50%/keep warm cache), or 'now'.",
					},
					"defer": map[string]any{
						"type":        "boolean",
						"description": "Legacy alias for timing.",
					},
				},
			},
		},
		{
			"name":        "context_status",
			"description": "Inspect session token usage, compaction thresholds, and compacted blocks.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Target bot ID (default self).",
					},
				},
			},
		},
		{
			"name":        "expand_compact",
			"description": "Expand a compacted block (cmp_xxxx) back into lossless original messages.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"blockId": map[string]any{
						"type":        "string",
						"description": "Block ID (cmp_xxxx).",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Target bot ID (default self).",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"file", "inline"},
						"description": "'file' (default; .pebble/expanded/<id>.md) or 'inline'.",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Message offset (0-based).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Max messages.",
					},
					"maxChars": map[string]any{
						"type":        "integer",
						"description": "Optional maximum character budget for inline mode.",
					},
				},
				"required": []string{"blockId"},
			},
		},
		{
			"name":        "list_sessions",
			"description": "List active sessions across all accessible non-private bots (when botId is omitted), or recent active and archived sessions for a specific bot.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID (omit to list active sessions across all non-private bots).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Optional maximum number of sessions to return.",
					},
				},
			},
		},
	}
}

func (s *Server) callContextTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, bool) {
	switch name {
	case "compact_context", "checkpoint_session":
		var args struct {
			BotID              string   `json:"botId"`
			Topic              string   `json:"topic"`
			Goal               string   `json:"goal"`
			Summary            string   `json:"summary"`
			ConfirmedDecisions []string `json:"confirmedDecisions"`
			KeyFiles           []string `json:"keyFiles"`
			ActiveErrors       []string `json:"activeErrors"`
			OpenTasks          []string `json:"openTasks"`
			Timing             string   `json:"timing"`
			Defer              *bool    `json:"defer"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		timing := strings.TrimSpace(args.Timing)
		if name == "compact_context" && timing == "" && args.Defer == nil {
			timing = "after_turn"
		}
		body, err := s.client.CheckpointSession(ctx, pebbleapi.CheckpointSessionRequest{
			BotID:              args.BotID,
			Topic:              args.Topic,
			Goal:               args.Goal,
			Summary:            args.Summary,
			ConfirmedDecisions: args.ConfirmedDecisions,
			KeyFiles:           args.KeyFiles,
			ActiveErrors:       args.ActiveErrors,
			OpenTasks:          args.OpenTasks,
			Timing:             timing,
			Defer:              args.Defer,
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "context_status":
		var args struct {
			BotID string `json:"botId"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		body, err := s.client.ContextStatus(ctx, args.BotID)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "expand_compact", "expand_compacted_block":
		var args struct {
			BlockID  string `json:"blockId"`
			BotID    string `json:"botId"`
			Mode     string `json:"mode"`
			Offset   int    `json:"offset"`
			Limit    int    `json:"limit"`
			MaxChars int    `json:"maxChars"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		if strings.TrimSpace(args.BlockID) == "" {
			return "blockId is required", true, true
		}
		body, err := s.client.ExpandCompactedBlock(ctx, pebbleapi.ExpandCompactedBlockRequest{
			BotID:    args.BotID,
			BlockID:  args.BlockID,
			Mode:     args.Mode,
			Offset:   args.Offset,
			Limit:    args.Limit,
			MaxChars: args.MaxChars,
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "list_sessions":
		var args struct {
			BotID string `json:"botId"`
			Limit int    `json:"limit"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		body, err := s.client.ListSessions(ctx, pebbleapi.SessionListRequest{
			BotID: args.BotID,
			Limit: args.Limit,
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	default:
		return "", false, false
	}
}
