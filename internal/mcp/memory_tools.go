package mcp

import (
	"context"
	"encoding/json"

	"bot-hub/internal/pebbleapi"
)

func memoryToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "recall_memory",
			"description": "Search Pebble's persistent memory (compact L1 hits; supports scope, botId, kind, tags, includeSessions=true). Proactively check before asking the user to repeat preferences, host details, rules, or past decisions.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search keywords or natural-language query. Omit to browse recent items.",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"global", "bot", "project", "all"},
						"description": "Memory scope to search ('all' by default).",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID when scope is 'bot'. Defaults to this bot when scope='bot'.",
					},
					"projectId": map[string]any{
						"type":        "string",
						"description": "Optional target project ID when scope is 'project' (defaults to PEBBLE_PROJECT_ID inside project workers).",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"profile", "preference", "rule", "fact", "decision", "procedure", "reference", "episode"},
						"description": "Optional memory kind filter.",
					},
					"tags": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional tag filters (all listed tags must match).",
					},
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"active", "candidate", "superseded", "archived", "all"},
						"description": "Optional item status filter (default 'active').",
					},
					"includeSessions": map[string]any{
						"type":        "boolean",
						"description": "When true, also fuse matching snippets from past chat sessions.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Max items to return (default 20, max 100).",
					},
				},
			},
		},
		{
			"name":        "read_memory",
			"description": "Read the full L2 content of a Pebble memory item by id, or read a line-sliced workspace memory file by path (jailed to _shared/USER.md and memory/ directories).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "Memory item ID (e.g. mem_abcd1234).",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Workspace-relative memory file path (e.g. '_shared/USER.md', 'MEMORY.md', 'daily/2026-11-27.md').",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"global", "bot", "project"},
						"description": "Optional scope when reading a relative path ('global', 'bot', or 'project').",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional bot ID when reading a bot-relative path (defaults to this bot).",
					},
					"projectId": map[string]any{
						"type":        "string",
						"description": "Optional project ID when reading a project-relative path.",
					},
					"startLine": map[string]any{
						"type":        "integer",
						"description": "Optional 1-based start line for line-sliced reads.",
					},
					"endLine": map[string]any{
						"type":        "integer",
						"description": "Optional 1-based inclusive end line.",
					},
				},
			},
		},
		{
			"name":        "save_memory",
			"description": "Create or update a durable memory item in Pebble's Markdown store (or append today's log with daily=true). Call directly when the user states a standing preference, rule, correction, or says 'remember' — don't just promise verbally. Rejects plaintext secrets.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{
						"type":        "string",
						"description": "Durable memory content to store (Markdown).",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Short concise title (derived from text if omitted).",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"bot", "project", "global"},
						"description": "Target scope ('project' by default inside project workers, 'bot' for bot-local notes, 'global' for hub-wide user preferences).",
					},
					"projectId": map[string]any{
						"type":        "string",
						"description": "Target project ID when scope is 'project' (defaults to PEBBLE_PROJECT_ID inside project workers).",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"profile", "preference", "rule", "fact", "decision", "procedure", "reference", "episode"},
						"description": "Memory category (default 'fact').",
					},
					"tags": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional tags for retrieval and grouping.",
					},
					"why": map[string]any{
						"type":        "string",
						"description": "Optional rationale or source context.",
					},
					"id": map[string]any{
						"type":        "string",
						"description": "Existing memory ID to update in place.",
					},
					"pin": map[string]any{
						"type":        "boolean",
						"description": "Pin this memory so it stays prioritized and protected from Dream mutations.",
					},
					"validFrom": map[string]any{
						"type":        "string",
						"description": "Optional RFC3339 timestamp when this fact became valid.",
					},
					"supersedes": map[string]any{
						"type":        "string",
						"description": "Optional existing memory ID that this new memory replaces.",
					},
					"daily": map[string]any{
						"type":        "boolean",
						"description": "When true, append as a working log entry under memory/daily/YYYY-MM-DD.md.",
					},
				},
				"required": []string{"text"},
			},
		},
		{
			"name":        "forget_memory",
			"description": "Archive (default) or hard-delete an obsolete or incorrect Pebble memory item by ID.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "Memory item ID to forget.",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "Optional reason why this memory is being retired.",
					},
					"hardDelete": map[string]any{
						"type":        "boolean",
						"description": "When true, permanently delete the Markdown file instead of soft-archiving.",
					},
				},
				"required": []string{"id"},
			},
		},
	}
}

func (s *Server) callMemoryTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, bool) {
	switch name {
	case "recall_memory", "read_memory", "save_memory", "forget_memory":
	default:
		return "", false, false
	}

	switch name {
	case "recall_memory":
		var args struct {
			Query           string   `json:"query"`
			Scope           string   `json:"scope"`
			BotID           string   `json:"botId"`
			ProjectID       string   `json:"projectId"`
			Kind            string   `json:"kind"`
			Tags            []string `json:"tags"`
			Status          string   `json:"status"`
			IncludeSessions bool     `json:"includeSessions"`
			Limit           int      `json:"limit"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		body, err := s.client.SearchMemory(ctx, pebbleapi.MemorySearchRequest{
			Query:           args.Query,
			Scope:           args.Scope,
			BotID:           args.BotID,
			ProjectID:       args.ProjectID,
			Kind:            args.Kind,
			Tags:            args.Tags,
			Status:          args.Status,
			IncludeSessions: args.IncludeSessions,
			Compact:         true,
			Limit:           args.Limit,
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true

	case "read_memory":
		var args struct {
			ID        string `json:"id"`
			Path      string `json:"path"`
			Scope     string `json:"scope"`
			BotID     string `json:"botId"`
			ProjectID string `json:"projectId"`
			StartLine int    `json:"startLine"`
			EndLine   int    `json:"endLine"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true, true
			}
		}
		body, err := s.client.ReadMemory(ctx, pebbleapi.MemoryReadRequest{
			ID:        args.ID,
			Path:      args.Path,
			Scope:     args.Scope,
			BotID:     args.BotID,
			ProjectID: args.ProjectID,
			StartLine: args.StartLine,
			EndLine:   args.EndLine,
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true

	case "save_memory":
		var args struct {
			Text       string   `json:"text"`
			Title      string   `json:"title"`
			Scope      string   `json:"scope"`
			ProjectID  string   `json:"projectId"`
			Kind       string   `json:"kind"`
			Tags       []string `json:"tags"`
			Why        string   `json:"why"`
			ID         string   `json:"id"`
			Pin        *bool    `json:"pin"`
			ValidFrom  string   `json:"validFrom"`
			Supersedes string   `json:"supersedes"`
			Daily      bool     `json:"daily"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "text is required", true, true
		}
		body, err := s.client.SaveMemory(ctx, pebbleapi.MemorySaveRequest{
			Text:         args.Text,
			Title:        args.Title,
			Scope:        args.Scope,
			ProjectID:    args.ProjectID,
			Kind:         args.Kind,
			Tags:         args.Tags,
			Why:          args.Why,
			ID:           args.ID,
			Pin:          args.Pin,
			ValidFrom:    args.ValidFrom,
			Supersedes:   args.Supersedes,
			Daily:        args.Daily,
			SourceAuthor: "agent",
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true

	case "forget_memory":
		var args struct {
			ID         string `json:"id"`
			Reason     string `json:"reason"`
			HardDelete bool   `json:"hardDelete"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "id is required", true, true
		}
		body, err := s.client.ForgetMemory(ctx, pebbleapi.MemoryForgetRequest{
			ID:         args.ID,
			Reason:     args.Reason,
			HardDelete: args.HardDelete,
		})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	}
	return "", false, false
}
