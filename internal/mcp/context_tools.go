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
			"description": "Compact/checkpoint current session context at a milestone into a reversible block. All fields are optional; defaults to timing='on_cold' so warm prompt cache is preserved.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID (defaults to this bot).",
					},
					"topic": map[string]any{
						"type":        "string",
						"description": "Optional short milestone or topic title for this checkpoint.",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "Optional structured summary of key decisions, file paths, symbol names, errors, and next steps.",
					},
					"keyFiles": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional list of important file paths touched or referenced in this milestone.",
					},
					"openTasks": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional list of remaining open tasks or follow-up items.",
					},
					"timing": map[string]any{
						"type":        "string",
						"enum":        []string{"on_cold", "after_turn", "now"},
						"description": "Optional rollover timing ('on_cold' default preserves warm prompt cache until cache cools, 'after_turn' rolls over right after this turn, 'now' rolls over immediately).",
					},
					"defer": map[string]any{
						"type":        "boolean",
						"description": "Optional legacy alias for timing.",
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
						"description": "Optional target bot ID (defaults to this bot).",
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
						"description": "Compacted block ID (e.g. cmp_xxxx) returned by context_status or compaction summaries.",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID (defaults to this bot).",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"file", "inline"},
						"description": "Expansion mode ('file' default — materializes the untruncated transcript to .pebble/expanded/<blockId>.md and returns path + line index to avoid bloating context; 'inline' returns messages directly).",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Optional zero-based message offset for pagination.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Optional maximum number of messages to return.",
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
			BotID     string   `json:"botId"`
			Topic     string   `json:"topic"`
			Summary   string   `json:"summary"`
			KeyFiles  []string `json:"keyFiles"`
			OpenTasks []string `json:"openTasks"`
			Timing    string   `json:"timing"`
			Defer     *bool    `json:"defer"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		timing := strings.TrimSpace(args.Timing)
		if name == "compact_context" && timing == "" && args.Defer == nil {
			timing = "on_cold"
		}
		body, err := s.client.CheckpointSession(ctx, pebbleapi.CheckpointSessionRequest{
			BotID:     args.BotID,
			Topic:     args.Topic,
			Summary:   args.Summary,
			KeyFiles:  args.KeyFiles,
			OpenTasks: args.OpenTasks,
			Timing:    timing,
			Defer:     args.Defer,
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
