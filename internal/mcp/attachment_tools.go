package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

func attachmentToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_attachments",
			"description": "List historical attachments previously uploaded to this bot (or a specific session), including IDs, filenames, MIME types, sizes, and inspected metadata summaries.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID (defaults to this bot).",
					},
					"sessionId": map[string]any{
						"type":        "string",
						"description": "Optional session ID filter.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Max attachments to return (default 20, max 100).",
					},
				},
			},
		},
		{
			"name":        "materialize_attachment",
			"description": "Materialize a historical attachment by ID into a read-only local path so you can inspect or process it after session handoff, compaction, or harness switching.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"attachmentId": map[string]any{
						"type":        "string",
						"description": "Attachment ID returned by list_attachments or referenced in chat history.",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID (defaults to this bot).",
					},
				},
				"required": []string{"attachmentId"},
			},
		},
	}
}

func (s *Server) callAttachmentTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, bool) {
	switch name {
	case "list_attachments":
		var args struct {
			BotID     string `json:"botId"`
			SessionID string `json:"sessionId"`
			Limit     int    `json:"limit"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > 100 {
			limit = 100
		}
		items, err := s.client.ListAttachments(ctx, args.BotID, args.SessionID, limit)
		if err != nil {
			return err.Error(), true, true
		}
		if len(items) == 0 {
			return "No attachments found.", false, true
		}
		var lines []string
		for _, it := range items {
			var parts []string
			parts = append(parts, it.MimeType)
			if it.Meta.Width > 0 && it.Meta.Height > 0 {
				parts = append(parts, fmt.Sprintf("%dx%d", it.Meta.Width, it.Meta.Height))
			}
			parts = append(parts, fmt.Sprintf("%d bytes", it.Size))
			if it.Meta.Summary != "" {
				parts = append(parts, it.Meta.Summary)
			}
			if it.SessionID != "" {
				parts = append(parts, "session: "+it.SessionID)
			}
			lines = append(lines, fmt.Sprintf("- %s | %s (%s) [%s]", it.ID, it.Filename, strings.Join(parts, ", "), it.CreatedAt))
		}
		return strings.Join(lines, "\n"), false, true

	case "materialize_attachment":
		var args struct {
			AttachmentID string `json:"attachmentId"`
			BotID        string `json:"botId"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		if strings.TrimSpace(args.AttachmentID) == "" {
			return "attachmentId is required", true, true
		}
		res, err := s.client.MaterializeAttachment(ctx, args.BotID, args.AttachmentID)
		if err != nil {
			return err.Error(), true, true
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return string(b), false, true

	default:
		return "", false, false
	}
}
