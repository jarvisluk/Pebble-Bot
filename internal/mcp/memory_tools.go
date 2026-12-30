package mcp

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
)

func memoryToolDefinitions() []map[string]any {
	return []map[string]any{{"name": "recall_memory", "description": "Search Pebble memory (L1 hits). Proactively check before asking the user to repeat preferences, rules, or past decisions.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string", "description": "Keywords/query (omit to browse)."}, "scope": map[string]any{"type": "string", "enum": []string{"global", "bot", "project", "all"}, "description": "Scope (default 'all')."}, "botId": map[string]any{"type": "string", "description": "Bot ID (default self when scope='bot')."}, "projectId": map[string]any{"type": "string", "description": "Project ID (default PEBBLE_PROJECT_ID)."}, "kind": map[string]any{"type": "string", "enum": []string{"profile", "preference", "rule", "lesson", "fact", "decision", "procedure", "reference", "episode"}, "description": "Kind filter."}, "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tag filters (all must match)."}, "status": map[string]any{"type": "string", "enum": []string{"active", "candidate", "superseded", "archived", "all"}, "description": "Status (default 'active')."}, "includeSessions": map[string]any{"type": "boolean", "description": "Fuse past session snippets."}, "limit": map[string]any{"type": "integer", "description": "Max items (default 20, max 100)."}}}}, {"name": "read_memory", "description": "Read full L2 memory item by id or workspace memory file by path.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string", "description": "Memory ID (e.g. mem_abcd1234)."}, "path": map[string]any{"type": "string", "description": "Path (e.g. '_shared/USER.md', 'MEMORY.md')."}, "scope": map[string]any{"type": "string", "enum": []string{"global", "bot", "project"}, "description": "Scope for relative path."}, "botId": map[string]any{"type": "string", "description": "Bot ID (default self)."}, "projectId": map[string]any{"type": "string", "description": "Project ID."}, "startLine": map[string]any{"type": "integer", "description": "Start line (1-based)."}, "endLine": map[string]any{"type": "integer", "description": "End line (1-based inclusive)."}}}}, {"name": "save_memory", "description": "Save a durable memory item (or daily log with daily=true). Call immediately for preferences, rules, corrections, resolved gotchas, or remember requests; keep credentials in Vault via request_secret.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string", "description": "Markdown content."}, "title": map[string]any{"type": "string", "description": "Short title (auto-derived if omitted)."}, "scope": map[string]any{"type": "string", "enum": []string{"bot", "project", "global"}, "description": "Scope ('bot', 'project', or 'global')."}, "projectId": map[string]any{"type": "string", "description": "Project ID (default PEBBLE_PROJECT_ID)."}, "kind": map[string]any{"type": "string", "enum": []string{"profile", "preference", "rule", "lesson", "fact", "decision", "procedure", "reference", "episode"}, "description": "Category (default 'fact')."}, "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags."}, "why": map[string]any{"type": "string", "description": "Rationale/source."}, "id": map[string]any{"type": "string", "description": "Existing ID to update."}, "pin": map[string]any{"type": "boolean", "description": "Pin and protect from Dream."}, "validFrom": map[string]any{"type": "string", "description": "RFC3339 valid-from time."}, "supersedes": map[string]any{"type": "string", "description": "ID replaced by this item."}, "daily": map[string]any{"type": "boolean", "description": "Append to memory/daily/YYYY-MM-DD.md."}}, "required": []string{"text"}}}, {"name": "forget_memory", "description": "Archive (default) or hard-delete a memory item by ID.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string", "description": "Memory ID."}, "reason": map[string]any{"type": "string", "description": "Retirement reason."}, "hardDelete": map[string]any{"type": "boolean", "description": "Delete file instead of archiving."}}, "required": []string{"id"}}}}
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
		body, err := s.client.SearchMemory(ctx, pebbleapi.MemorySearchRequest{Query: args.Query, Scope: args.Scope, BotID: args.BotID, ProjectID: args.ProjectID, Kind: args.Kind, Tags: args.Tags, Status: args.Status, IncludeSessions: args.IncludeSessions, Compact: true, Limit: args.Limit})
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
		body, err := s.client.ReadMemory(ctx, pebbleapi.MemoryReadRequest{ID: args.ID, Path: args.Path, Scope: args.Scope, BotID: args.BotID, ProjectID: args.ProjectID, StartLine: args.StartLine, EndLine: args.EndLine})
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
		body, err := s.client.SaveMemory(ctx, pebbleapi.MemorySaveRequest{Text: args.Text, Title: args.Title, Scope: args.Scope, ProjectID: args.ProjectID, Kind: args.Kind, Tags: args.Tags, Why: args.Why, ID: args.ID, Pin: args.Pin, ValidFrom: args.ValidFrom, Supersedes: args.Supersedes, Daily: args.Daily, SourceAuthor: "agent"})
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
		body, err := s.client.ForgetMemory(ctx, pebbleapi.MemoryForgetRequest{ID: args.ID, Reason: args.Reason, HardDelete: args.HardDelete})
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	}
	return "", false, false
}
