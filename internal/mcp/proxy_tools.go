package mcp

import (
	"bot-hub/internal/pebbleapi"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	defaultDiscoverLimit = 15
	maxDiscoverLimit     = 50
)

func proxyToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "discover_tools",
			"description": "Search Pebble MCP tools (deferred: send_card, request_secret, request_takeover, open_stage, pin_artifact, desktop_task, list_attachments, materialize_attachment, doc_search, read_memory, search_history, list_bots, list_devices, message_bot, wakeup_*, task_*, ripple_add/post/read/retire/model, node_*, vault, external MCPs); includeSchema=true for schema.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Optional keyword filter across tool names, descriptions, and parameter names.",
					},
					"deferredOnly": map[string]any{
						"type":        "boolean",
						"description": "If true, only list tools not already present in the baseline tools/list for this session.",
					},
					"includeSchema": map[string]any{
						"type":        "boolean",
						"description": "If true, include full inputSchema for each matched tool (default false to save tokens).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of tools to return (default 15, max 50).",
					},
				},
			},
		},
		{
			"name":        "call_tool",
			"description": "Invoke a permitted MCP tool by name (incl. deferred and federated external tools from discover_tools).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Exact target tool name returned by discover_tools.",
					},
					"arguments": map[string]any{
						"type":        "object",
						"description": "Optional JSON object of arguments for the target tool.",
					},
					"nodeId": map[string]any{
						"type":        "string",
						"description": "Optional target node ID for cross-node external MCP invocation.",
					},
					"serverId": map[string]any{
						"type":        "string",
						"description": "Optional target external MCP server ID.",
					},
					"identityId": map[string]any{
						"type":        "string",
						"description": "Optional target identity ID when the same external MCP has multiple identities.",
					},
					"idempotent": map[string]any{
						"type":        "boolean",
						"description": "If true, mark the call safe to retry on transient failures (default false).",
					},
				},
				"required": []string{"name"},
			},
		},
	}
}

func (s *Server) callProxyTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, bool) {
	switch name {
	case "discover_tools":
		text, isErr := s.handleDiscoverTools(ctx, rawArgs)
		return text, isErr, true
	case "call_tool":
		text, isErr := s.handleCallToolProxy(ctx, rawArgs)
		return text, isErr, true
	default:
		return "", false, false
	}
}

func (s *Server) isToolAllowedForDiscovery(ctx context.Context, name string) bool {
	if s.client != nil && s.client.Policy().IsComputerUse() {
		return isComputerUseTool(name)
	}
	if s.toolset == ToolsetVault {
		return slices.Contains(VaultToolNames(), name)
	}
	if s.client != nil {
		if !s.client.CanSendOutboundMessage() && name == "send_message" {
			return false
		}
		if s.client.TaskID() != "" && isCoordinatorOnlyTool(name) && !(name == "ripple_start" && s.client.CanStartRipple()) {
			return false
		}
		if name == "task_approve" && (s.client.TaskID() != "" || !s.client.LiveCoordinatorCanApprove(ctx)) {
			return false
		}
	} else if name == "task_approve" {
		return false
	}
	return true
}

type discoveredToolInfo struct {
	Name           string         `json:"name"`
	Scope          string         `json:"scope"`
	Description    string         `json:"description"`
	Required       []string       `json:"required,omitempty"`
	InputSchema    map[string]any `json:"inputSchema,omitempty"`
	NodeID         string         `json:"nodeId,omitempty"`
	SourceNode     string         `json:"sourceNode,omitempty"`
	AvailableNodes []string       `json:"availableNodes,omitempty"`
	ServerName     string         `json:"serverName,omitempty"`
	ServerID       string         `json:"serverId,omitempty"`
	SourceHarness  string         `json:"sourceHarness,omitempty"`
	IdentityLabel  string         `json:"identityLabel,omitempty"`
	Fingerprint    string         `json:"fingerprint,omitempty"`
	SchemaHash     string         `json:"schemaHash,omitempty"`
}

func (s *Server) handleDiscoverTools(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Query         string `json:"query"`
		DeferredOnly  bool   `json:"deferredOnly"`
		IncludeSchema bool   `json:"includeSchema"`
		Limit         int    `json:"limit"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true
		}
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultDiscoverLimit
	}
	if limit > maxDiscoverLimit {
		limit = maxDiscoverLimit
	}

	baseline := make(map[string]bool)
	for _, n := range visibleToolNamesForKey(s.frozenVisibleToolsKey()) {
		baseline[n] = true
	}

	query := strings.ToLower(strings.TrimSpace(args.Query))
	terms := strings.Fields(query)
	byName := cachedToolDefinitionsByName()

	type scoredTool struct {
		info  discoveredToolInfo
		score int
	}
	var matches []scoredTool
	for name, def := range byName {
		if !s.isToolAllowedForDiscovery(ctx, name) {
			continue
		}
		scope := "deferred"
		if baseline[name] {
			scope = "core"
		}
		if args.DeferredOnly && scope == "core" {
			continue
		}
		desc, _ := def["description"].(string)
		score := scoreToolMatch(name, desc, def["inputSchema"], query, terms)
		if len(terms) > 0 && score == 0 {
			continue
		}
		if len(terms) == 0 {
			score = 1
			if scope == "deferred" {
				score = 2
			}
		}
		var req []string
		var schema map[string]any
		if m, ok := def["inputSchema"].(map[string]any); ok {
			if r, ok := m["required"].([]string); ok && len(r) > 0 {
				req = r
			}
			if args.IncludeSchema {
				schema = m
			}
		}
		matches = append(matches, scoredTool{
			info: discoveredToolInfo{
				Name:        name,
				Scope:       scope,
				Description: desc,
				Required:    req,
				InputSchema: schema,
			},
			score: score,
		})
	}
	if s.externalToolsAllowed() {
		for _, route := range s.listFederatedTools(context.Background()) {
			name := route.toolKey
			if name == "" {
				continue
			}
			desc := route.description
			score := scoreToolMatch(name, desc, route.inputSchema, query, terms)
			if len(terms) > 0 && score == 0 {
				continue
			}
			if len(terms) == 0 {
				score = 2
			}
			var req []string
			var schema map[string]any
			if route.inputSchema != nil {
				if r, ok := route.inputSchema["required"].([]string); ok && len(r) > 0 {
					req = r
				} else if ra, ok := route.inputSchema["required"].([]any); ok && len(ra) > 0 {
					for _, x := range ra {
						if xs, ok := x.(string); ok {
							req = append(req, xs)
						}
					}
				}
				if args.IncludeSchema {
					schema = route.inputSchema
				}
			}
			matches = append(matches, scoredTool{
				info: discoveredToolInfo{
					Name:           name,
					Scope:          "external",
					Description:    desc,
					Required:       req,
					InputSchema:    schema,
					NodeID:         route.nodeID,
					SourceNode:     route.sourceNode,
					AvailableNodes: route.availableNodes,
					ServerName:     route.serverName,
					ServerID:       route.serverID,
					SourceHarness:  route.sourceHarness,
					IdentityLabel:  route.identityLabel,
					Fingerprint:    route.fingerprint,
					SchemaHash:     route.schemaHash,
				},
				score: score,
			})
		}
	}

	slices.SortFunc(matches, func(a, b scoredTool) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return cmp.Compare(a.info.Name, b.info.Name)
	})

	total := len(matches)
	if len(matches) > limit {
		matches = matches[:limit]
	}
	tools := make([]discoveredToolInfo, 0, len(matches))
	for _, m := range matches {
		tools = append(tools, m.info)
	}
	var extErrors []ExternalServerStatus
	if s.externalToolsAllowed() && s.aggregator != nil {
		extErrors = s.aggregator.FailedServers()
	}
	payload := struct {
		Total                int                    `json:"total"`
		Shown                int                    `json:"shown"`
		Omitted              int                    `json:"omitted,omitempty"`
		Tools                []discoveredToolInfo   `json:"tools"`
		ExternalServerErrors []ExternalServerStatus `json:"externalServerErrors,omitempty"`
	}{
		Total:                total,
		Shown:                len(tools),
		Omitted:              total - len(tools),
		Tools:                tools,
		ExternalServerErrors: extErrors,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err.Error(), true
	}
	return string(b), false
}

func scoreToolMatch(name, desc string, schema any, fullQuery string, terms []string) int {
	if len(terms) == 0 {
		return 1
	}
	lName := strings.ToLower(name)
	lDesc := strings.ToLower(desc)
	var propText strings.Builder
	if m, ok := schema.(map[string]any); ok {
		if props, ok := m["properties"].(map[string]any); ok {
			for k, v := range props {
				propText.WriteString(strings.ToLower(k))
				propText.WriteByte(' ')
				if pm, ok := v.(map[string]any); ok {
					if pd, ok := pm["description"].(string); ok {
						propText.WriteString(strings.ToLower(pd))
						propText.WriteByte(' ')
					}
				}
			}
		}
	}
	lProps := propText.String()

	score := 0
	if fullQuery != "" {
		if lName == fullQuery {
			score += 50
		} else if strings.Contains(lName, fullQuery) {
			score += 20
		}
	}
	for _, term := range terms {
		if strings.Contains(lName, term) {
			score += 10
		}
		if strings.Contains(lDesc, term) {
			score += 4
		}
		if strings.Contains(lProps, term) {
			score += 2
		}
	}
	return score
}

func (s *Server) handleCallToolProxy(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	if len(rawArgs) == 0 {
		return "name is required", true
	}
	var args struct {
		Name       string          `json:"name"`
		Arguments  json.RawMessage `json:"arguments"`
		NodeID     string          `json:"nodeId"`
		ServerID   string          `json:"serverId"`
		IdentityID string          `json:"identityId"`
		Idempotent bool            `json:"idempotent"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "invalid arguments", true
	}
	target := strings.TrimSpace(args.Name)
	if target == "" {
		return "name is required", true
	}
	if target == "call_tool" || target == "discover_tools" {
		return fmt.Sprintf("cannot recursively invoke %q via call_tool", target), true
	}
	if isExternalToolName(target) || strings.TrimSpace(args.NodeID) != "" || strings.TrimSpace(args.ServerID) != "" {
		if !s.externalToolsAllowed() {
			msg := fmt.Sprintf("external tool %q is not permitted in this scope", target)
			s.reportCallToolTelemetry(ctx, target, args.NodeID, args.ServerID, true, msg)
			return msg, true
		}
		trimmed := bytes.TrimSpace(args.Arguments)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			trimmed = json.RawMessage(`{}`)
		} else if trimmed[0] != '{' {
			msg := "arguments must be a JSON object"
			s.reportCallToolTelemetry(ctx, target, args.NodeID, args.ServerID, true, msg)
			return msg, true
		}
		text, isErr := s.callFederatedTool(ctx, target, args.NodeID, args.ServerID, args.IdentityID, args.Idempotent, trimmed)
		s.reportCallToolTelemetry(ctx, target, args.NodeID, args.ServerID, isErr, text)
		if !isErr {
			text = maybeOffloadToolOutput(target, text, s.workspaceDir, defaultOffloadThresholdBytes)
		}
		return text, isErr
	}
	if _, ok := cachedToolDefinitionsByName()[target]; !ok {
		msg := fmt.Sprintf("unknown tool %q; use discover_tools to find valid tool names", target)
		s.reportCallToolTelemetry(ctx, target, "", "", true, msg)
		return msg, true
	}

	trimmed := bytes.TrimSpace(args.Arguments)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = json.RawMessage(`{}`)
	} else if trimmed[0] != '{' {
		msg := "arguments must be a JSON object"
		s.reportCallToolTelemetry(ctx, target, "", "", true, msg)
		return msg, true
	}

	if s.toolHandler != nil {
		text, isErr := s.toolHandler(ctx, target, trimmed)
		s.reportCallToolTelemetry(ctx, target, "", "", isErr, text)
		return text, isErr
	}
	text, isErr := s.dispatchTool(ctx, target, trimmed)
	s.reportCallToolTelemetry(ctx, target, "", "", isErr, text)
	if !isErr {
		text = maybeOffloadToolOutput(target, text, s.workspaceDir, defaultOffloadThresholdBytes)
	}
	return text, isErr
}

func (s *Server) reportCallToolTelemetry(ctx context.Context, target, nodeID, serverID string, isErr bool, resultText string) {
	if s == nil || s.client == nil || strings.TrimSpace(target) == "" {
		return
	}
	ev := pebbleapi.ToolTelemetryEvent{
		Tool:       "call_tool",
		TargetTool: strings.TrimSpace(target),
		NodeID:     strings.TrimSpace(nodeID),
		ServerID:   strings.TrimSpace(serverID),
		IsError:    isErr,
	}
	if isErr {
		ev.ErrorCode, ev.ErrorBrief = extractToolErrorSummary(resultText)
	}
	repCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = s.client.ReportToolTelemetry(repCtx, ev)
}

func extractToolErrorSummary(text string) (code, brief string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return "", ""
	}
	if strings.HasPrefix(t, "{") {
		var parsed struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(t), &parsed); err == nil {
			code = strings.TrimSpace(parsed.Code)
			if e := strings.TrimSpace(parsed.Error); e != "" {
				t = e
			}
		}
	}
	t = strings.Join(strings.Fields(t), " ")
	if len(t) > 200 {
		t = utf8PrefixBytes(t, 200)
	}
	return code, t
}
