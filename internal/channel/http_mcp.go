package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/mcp"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func (s *HTTPServer) handleMCPCatalog(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped && strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use worker is not permitted to query external MCP catalog", "code": "forbidden"})
		return
	}
	entries := s.hub.ListFederatedMCPCatalog(r.Context())
	if entries == nil {
		entries = []mcp.RemoteMCPToolEntry{}
	}
	writeJSONWithETag(w, r, map[string]any{"tools": entries})
}

func (s *HTTPServer) handleMCPCall(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalDevice {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "device token is not permitted to invoke external MCP tools", "code": "forbidden"})
		return
	}
	if p.Kind == principalScoped && strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use worker is not permitted to invoke external MCP tools", "code": "forbidden"})
		return
	}
	var req mcp.RemoteMCPCallRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(req.ServerID) == "" || strings.TrimSpace(req.ToolName) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "serverId and toolName are required"})
		return
	}
	out, isErr, err := s.hub.CallFederatedMCP(r.Context(), req)
	if err != nil {
		status := http.StatusBadGateway
		msg := err.Error()
		outcomeUnknown := strings.Contains(msg, "UNKNOWN_OUTCOME")
		if errors.Is(err, r.Context().Err()) && !req.Idempotent && !req.ReadOnly && !outcomeUnknown {
			msg = "UNKNOWN_OUTCOME: " + msg
			outcomeUnknown = true
		}
		payload := map[string]any{"output": "", "isError": true, "error": msg}
		if outcomeUnknown {
			payload["outcomeUnknown"] = true
		}
		writeJSON(w, status, payload)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out, "isError": isErr})
}

const (
	maxMCPTelemetryToolLen       = 128
	maxMCPTelemetryTargetToolLen = 128
	maxMCPTelemetryNodeIDLen     = 128
	maxMCPTelemetryServerIDLen   = 128
	maxMCPTelemetryErrorCodeLen  = 64
	maxMCPTelemetryErrorBriefLen = 512
)

func (s *HTTPServer) handleMCPToolEvent(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	p := authPrincipalFromRequest(r)
	if p.Kind == principalDevice {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "device token is not permitted to report tool telemetry", "code": "forbidden"})
		return
	}
	var ev struct {
		Tool       string `json:"tool"`
		TargetTool string `json:"targetTool"`
		NodeID     string `json:"nodeId"`
		ServerID   string `json:"serverId"`
		IsError    bool   `json:"isError"`
		ErrorCode  string `json:"errorCode"`
		ErrorBrief string `json:"errorBrief"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&ev); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ev.Tool = strings.TrimSpace(ev.Tool)
	ev.TargetTool = strings.TrimSpace(ev.TargetTool)
	ev.NodeID = strings.TrimSpace(ev.NodeID)
	ev.ServerID = strings.TrimSpace(ev.ServerID)
	ev.ErrorCode = strings.TrimSpace(ev.ErrorCode)
	ev.ErrorBrief = strings.TrimSpace(ev.ErrorBrief)
	if ev.TargetTool == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "targetTool is required"})
		return
	}
	if len(ev.Tool) > maxMCPTelemetryToolLen {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "tool exceeds max length"})
		return
	}
	if len(ev.TargetTool) > maxMCPTelemetryTargetToolLen {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "targetTool exceeds max length"})
		return
	}
	if len(ev.NodeID) > maxMCPTelemetryNodeIDLen {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "nodeId exceeds max length"})
		return
	}
	if len(ev.ServerID) > maxMCPTelemetryServerIDLen {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "serverId exceeds max length"})
		return
	}
	if len(ev.ErrorCode) > maxMCPTelemetryErrorCodeLen {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "errorCode exceeds max length"})
		return
	}
	if len(ev.ErrorBrief) > maxMCPTelemetryErrorBriefLen {
		ev.ErrorBrief = truncateUTF8Bytes(ev.ErrorBrief, maxMCPTelemetryErrorBriefLen)
	}
	s.hub.RecordMCPToolTelemetry(hub.MCPToolTelemetry{
		BotID:      p.BotID,
		TaskID:     p.TaskID,
		Tool:       ev.Tool,
		TargetTool: ev.TargetTool,
		NodeID:     ev.NodeID,
		ServerID:   ev.ServerID,
		IsError:    ev.IsError,
		ErrorCode:  ev.ErrorCode,
		ErrorBrief: ev.ErrorBrief,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *HTTPServer) handleMCPServersList(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped && strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use worker is not permitted to list external MCP servers", "code": "forbidden"})
		return
	}
	servers := s.hub.ListMCPServersSummary(r.Context())
	if servers == nil {
		servers = []hub.MCPServerSummary{}
	}
	allow, deny := s.hub.GlobalMCPPolicy()
	writeJSONWithETag(w, r, map[string]any{
		"servers": servers,
		"allow":   allow,
		"deny":    deny,
	})
}

func (s *HTTPServer) handleMCPServersPatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EndpointKey string   `json:"endpointKey"`
		ServerName  string   `json:"serverName"`
		ServerID    string   `json:"serverId"`
		Enabled     *bool    `json:"enabled"`
		Allow       []string `json:"allow"`
		Deny        []string `json:"deny"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if req.Enabled != nil {
		target := strings.TrimSpace(req.EndpointKey)
		var aliases []string
		if target == "" {
			target = strings.TrimSpace(req.ServerName)
		}
		if target == "" {
			target = strings.TrimSpace(req.ServerID)
		}
		if target == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "endpointKey or serverName is required when enabled is set"})
			return
		}
		if req.ServerName != "" {
			aliases = append(aliases, req.ServerName)
		}
		if req.ServerID != "" {
			aliases = append(aliases, req.ServerID)
		}
		if *req.Enabled {
			// Also collect any host-local serverName/serverId aliases belonging to this endpointKey
			// so re-enabling cleanly removes legacy name-based deny entries too.
			for _, srv := range s.hub.ListMCPServersSummary(r.Context()) {
				if strings.EqualFold(srv.EndpointKey, target) || strings.EqualFold(srv.ID, target) || strings.EqualFold(srv.ServerName, target) || strings.EqualFold(srv.ServerID, target) {
					if srv.EndpointKey != "" {
						aliases = append(aliases, srv.EndpointKey)
					}
					if srv.ServerName != "" {
						aliases = append(aliases, srv.ServerName)
					}
					if srv.ServerID != "" {
						aliases = append(aliases, srv.ServerID)
					}
					for _, host := range srv.Hosts {
						if host.ServerName != "" {
							aliases = append(aliases, host.ServerName)
						}
						if host.ServerID != "" {
							aliases = append(aliases, host.ServerID)
						}
					}
				}
			}
		}
		if err := s.hub.SetGlobalMCPServerEnabled(target, *req.Enabled, aliases...); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	} else {
		if err := s.hub.UpdateGlobalMCPPolicy(req.Allow, req.Deny); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	allow, deny := s.hub.GlobalMCPPolicy()
	writeJSON(w, http.StatusOK, map[string]any{
		"servers": s.hub.ListMCPServersSummary(r.Context()),
		"allow":   allow,
		"deny":    deny,
	})
}
