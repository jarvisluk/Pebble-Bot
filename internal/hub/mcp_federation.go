package hub

import (
	"bot-hub/internal/mcp"
	"bot-hub/internal/node"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	ActionMCPCatalog          = "mcp.catalog"
	ActionMCPCall             = "mcp.call"
	defaultMCPCatalogTimeout  = 15 * time.Second
	defaultMCPCallTimeout     = 30 * time.Second
)

// MCPServerSummary is the redacted, secret-free server entry exposed to
// Settings UI across Web, Apple, and Android via GET /api/mcp/servers.
type MCPServerSummary struct {
	ID                  string   `json:"id"`
	NodeID              string   `json:"nodeId"`
	SourceNode          string   `json:"sourceNode"`
	ServerID            string   `json:"serverId"`
	ServerName          string   `json:"serverName"`
	SourceHarness       string   `json:"sourceHarness,omitempty"`
	IdentityID          string   `json:"identityId,omitempty"`
	IdentityLabel       string   `json:"identityLabel,omitempty"`
	HasExplicitIdentity bool     `json:"hasExplicitIdentity,omitempty"`
	Fingerprint         string   `json:"fingerprint,omitempty"`
	ToolCount           int      `json:"toolCount"`
	Status              string   `json:"status"`
	Allowed             bool     `json:"allowed"`
	Denied              bool     `json:"denied"`
	AvailableNodes      []string `json:"availableNodes,omitempty"`
	RemoteBlocked       bool     `json:"remoteBlocked,omitempty"`
}

func (h *Hub) localMCPNodeID() string {
	if h != nil {
		if id := strings.TrimSpace(h.localProjectNodeID()); id != "" {
			return id
		}
	}
	return "local"
}

func (h *Hub) globalMCPPolicy() (allow, deny []string) {
	if h == nil || h.cfg == nil {
		return nil, nil
	}
	h.reloadMu.Lock()
	allow = slices.Clone(h.cfg.MCPAllow)
	deny = slices.Clone(h.cfg.MCPDeny)
	h.reloadMu.Unlock()
	return allow, deny
}

func mergeMCPPolicyLists(globalList, botList []string) []string {
	if len(globalList) == 0 && len(botList) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(globalList)+len(botList))
	out := make([]string, 0, len(globalList)+len(botList))
	for _, src := range [][]string{globalList, botList} {
		for _, item := range src {
			clean := strings.TrimSpace(item)
			if clean == "" {
				continue
			}
			low := strings.ToLower(clean)
			if _, ok := seen[low]; ok {
				continue
			}
			seen[low] = struct{}{}
			out = append(out, clean)
		}
	}
	return out
}

func (h *Hub) GlobalMCPPolicy() (allow, deny []string) {
	return h.globalMCPPolicy()
}

func (h *Hub) newLocalMCPGatewayServer(allow, deny []string, nonce string, hop int) *mcp.Server {
	return mcp.NewServerWithOptions(mcp.ServerOptions{
		LocalNodeID:      h.localMCPNodeID(),
		ExternalMCPAllow: allow,
		ExternalMCPDeny:  deny,
		DisableRemoteMCP: true,
		CallNonce:        nonce,
		HopCount:         hop,
	})
}

func isRemoteHighRiskServer(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "computer-use", "computer_use", "node_repl", "node-repl", "shell", "terminal":
		return true
	default:
		return false
	}
}

// handleRPCMCPCatalog serves the peer/node RPC action "mcp.catalog".
// It returns only redacted external MCP tool metadata & schemaHash (no env/secrets)
// and excludes high-risk local execution servers.
func (h *Hub) handleRPCMCPCatalog(ctx context.Context, _ json.RawMessage) node.Result {
	allow, deny := h.globalMCPPolicy()
	srv := h.newLocalMCPGatewayServer(allow, deny, "", 0)
	defer func() { _ = srv.Close() }()
	entries := srv.ExportLocalCatalog(ctx)
	b, err := json.Marshal(entries)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

// handleRPCMCPCall serves the peer/node RPC action "mcp.call".
// Enforces high-risk exclusion, deny-wins policy, loop guard, and no blind retry on timeout.
func (h *Hub) handleRPCMCPCall(ctx context.Context, rawArgs json.RawMessage) node.Result {
	var req mcp.RemoteMCPCallRequest
	if err := json.Unmarshal(rawArgs, &req); err != nil {
		return node.Result{OK: false, Error: "invalid mcp.call arguments"}
	}
	srvID := strings.TrimSpace(req.ServerID)
	toolName := strings.TrimSpace(req.ToolName)
	if srvID == "" || toolName == "" {
		return node.Result{OK: false, Error: "serverId and toolName are required"}
	}
	if isRemoteHighRiskServer(srvID) {
		return node.Result{OK: false, Error: fmt.Sprintf("MCP server %q is blocked from remote execution", srvID)}
	}
	if req.HopCount >= 4 {
		return node.Result{OK: false, Error: fmt.Sprintf("recursive MCP call rejected: hop_count %d exceeded max 4", req.HopCount)}
	}
	allow, deny := h.globalMCPPolicy()
	policy := mcp.NewDefaultAllowAggregatorPolicy(allow, deny)
	if !policy.AllowsServer(srvID) || !policy.AllowsTool(srvID, toolName) {
		return node.Result{OK: false, Error: fmt.Sprintf("external MCP tool %s:%s is denied by policy", srvID, toolName)}
	}
	srv := h.newLocalMCPGatewayServer(allow, deny, req.CallNonce, req.HopCount)
	defer func() { _ = srv.Close() }()

	callCtx := ctx
	if callCtx == nil {
		callCtx = context.Background()
	}
	var cancel context.CancelFunc
	callCtx, cancel = context.WithTimeout(callCtx, defaultMCPCallTimeout)
	defer cancel()

	payload, _ := json.Marshal(map[string]any{
		"name":       toolName,
		"serverId":   srvID,
		"identityId": strings.TrimSpace(req.IdentityID),
		"arguments":  req.Arguments,
		"idempotent": req.Idempotent,
	})
	text, isErr := srv.CallToolDirect(callCtx, "call_tool", payload)
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) && !req.Idempotent {
		return node.Result{OK: false, Error: fmt.Sprintf("UNKNOWN_OUTCOME: mcp.call %s:%s timed out on node %q; not auto-retried", srvID, toolName, h.localMCPNodeID())}
	}
	if isErr {
		return node.Result{OK: false, Error: text}
	}
	return node.Result{OK: true, Output: text}
}

func (h *Hub) onlineRemoteNodeIDs() []string {
	selfID := h.localMCPNodeID()
	seen := map[string]struct{}{}
	var out []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || strings.EqualFold(id, selfID) || strings.EqualFold(id, "local") {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if h.nodes != nil {
		for _, info := range h.nodes.List() {
			if info.Connected && !info.Reconnecting {
				add(info.ID)
			}
		}
	}
	if h.MeshNode() != nil {
		h.projectsMu.Lock()
		for id, st := range h.meshPeerWorkspaces {
			if st.Online {
				add(id)
			}
		}
		h.projectsMu.Unlock()
	}
	slices.Sort(out)
	return out
}

// ListFederatedMCPCatalog collects redacted external MCP tools from the local node
// and all online remote nodes/mesh peers concurrently.
func (h *Hub) ListFederatedMCPCatalog(ctx context.Context) []mcp.RemoteMCPToolEntry {
	if h == nil {
		return nil
	}
	allow, deny := h.globalMCPPolicy()
	srv := h.newLocalMCPGatewayServer(allow, deny, "", 0)
	defer func() { _ = srv.Close() }()
	localEntries := srv.ExportLocalCatalog(ctx)

	remoteIDs := h.onlineRemoteNodeIDs()
	if len(remoteIDs) == 0 {
		return localEntries
	}
	perNode := make([][]mcp.RemoteMCPToolEntry, len(remoteIDs))
	var wg sync.WaitGroup
	for i, nid := range remoteIDs {
		wg.Add(1)
		go func(idx int, nodeID string) {
			defer wg.Done()
			res, err := h.callRemoteProjectRPC(ctx, nodeID, ActionMCPCatalog, nil, defaultMCPCatalogTimeout)
			if err != nil || res == nil || !res.OK || strings.TrimSpace(res.Output) == "" {
				return
			}
			var items []mcp.RemoteMCPToolEntry
			if json.Unmarshal([]byte(res.Output), &items) != nil {
				return
			}
			for j := range items {
				if strings.TrimSpace(items[j].NodeID) == "" {
					items[j].NodeID = nodeID
				}
				if strings.TrimSpace(items[j].SourceNode) == "" {
					items[j].SourceNode = nodeID
				}
				items[j].Online = true
			}
			perNode[idx] = items
		}(i, nid)
	}
	wg.Wait()

	total := len(localEntries)
	for _, list := range perNode {
		total += len(list)
	}
	out := make([]mcp.RemoteMCPToolEntry, 0, total)
	out = append(out, localEntries...)
	for _, list := range perNode {
		out = append(out, list...)
	}
	return out
}

// CallFederatedMCP routes an mcp.call request locally or over existing node/Mesh RPC.
// Non-idempotent timeouts return UNKNOWN_OUTCOME without automatic retry.
func (h *Hub) CallFederatedMCP(ctx context.Context, req mcp.RemoteMCPCallRequest) (string, bool, error) {
	if h == nil {
		return "", true, errors.New("hub unavailable")
	}
	target := strings.TrimSpace(req.NodeID)
	selfID := h.localMCPNodeID()
	if target == "" || strings.EqualFold(target, "local") || strings.EqualFold(target, selfID) {
		raw, _ := json.Marshal(req)
		res := h.handleRPCMCPCall(ctx, raw)
		if !res.OK {
			return res.Error, true, nil
		}
		return res.Output, false, nil
	}
	if isRemoteHighRiskServer(req.ServerID) {
		return fmt.Sprintf("MCP server %q is blocked from remote execution", req.ServerID), true, nil
	}
	callCtx := ctx
	if callCtx == nil {
		callCtx = context.Background()
	}
	res, err := h.callRemoteProjectRPC(callCtx, target, ActionMCPCall, req, defaultMCPCallTimeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && !req.Idempotent {
			return "", true, context.DeadlineExceeded
		}
		return "", true, err
	}
	if res == nil {
		return "", true, errors.New("empty response from remote node")
	}
	if !res.OK {
		return res.Error, true, nil
	}
	return res.Output, false, nil
}

// ListMCPServersSummary returns the redacted, deduplicated multi-node MCP server list
// suitable for Settings UI across all clients. Secrets/env/headers are never included.
func (h *Hub) ListMCPServersSummary(ctx context.Context) []MCPServerSummary {
	if h == nil {
		return nil
	}
	allow, deny := h.globalMCPPolicy()
	policy := mcp.NewDefaultAllowAggregatorPolicy(allow, deny)
	selfID := h.localMCPNodeID()

	// Collect local discovered configs without forcing every stdio server to spawn on Settings page load.
	localCfgs := mcp.ExportLocalServerConfigs("", selfID, allow, deny)
	// Also inspect remote online nodes' advertised catalog entries (tools grouped into servers).
	remoteIDs := h.onlineRemoteNodeIDs()
	var remoteTools []mcp.RemoteMCPToolEntry
	if len(remoteIDs) > 0 {
		perNode := make([][]mcp.RemoteMCPToolEntry, len(remoteIDs))
		var wg sync.WaitGroup
		for i, nid := range remoteIDs {
			wg.Add(1)
			go func(idx int, nodeID string) {
				defer wg.Done()
				res, err := h.callRemoteProjectRPC(ctx, nodeID, ActionMCPCatalog, nil, defaultMCPCatalogTimeout)
				if err != nil || res == nil || !res.OK || strings.TrimSpace(res.Output) == "" {
					return
				}
				var items []mcp.RemoteMCPToolEntry
				if json.Unmarshal([]byte(res.Output), &items) == nil {
					for j := range items {
						if items[j].NodeID == "" {
							items[j].NodeID = nodeID
						}
						if items[j].SourceNode == "" {
							items[j].SourceNode = nodeID
						}
						items[j].Online = true
					}
					perNode[idx] = items
				}
			}(i, nid)
		}
		wg.Wait()
		for _, list := range perNode {
			remoteTools = append(remoteTools, list...)
		}
	}

	type group struct {
		sum      MCPServerSummary
		nodeSet  map[string]struct{}
		toolSet  map[string]struct{}
	}
	groups := make(map[string]*group)
	var order []string
	groupKey := func(e mcp.RemoteMCPToolEntry) string {
		if e.HasExplicitIdentity && strings.TrimSpace(e.Fingerprint) != "" {
			return "fp:" + strings.TrimSpace(e.Fingerprint)
		}
		return "node:" + strings.ToLower(e.NodeID) + "::" + strings.ToLower(e.ServerID)
	}
	addEntry := func(e mcp.RemoteMCPToolEntry, isLocal bool) {
		k := groupKey(e)
		g, ok := groups[k]
		if !ok {
			srvName := cmp.Or(strings.TrimSpace(e.ServerName), strings.TrimSpace(e.ServerID))
			allowed := policy.AllowsServer(e.ServerID) && policy.AllowsServer(srvName)
			g = &group{
				sum: MCPServerSummary{
					ID:                  k,
					NodeID:              e.NodeID,
					SourceNode:          cmp.Or(strings.TrimSpace(e.SourceNode), e.NodeID),
					ServerID:            e.ServerID,
					ServerName:          srvName,
					SourceHarness:       e.SourceHarness,
					IdentityID:          cmp.Or(e.IdentityID, "default"),
					IdentityLabel:       cmp.Or(e.IdentityLabel, "default"),
					HasExplicitIdentity: e.HasExplicitIdentity,
					Fingerprint:         e.Fingerprint,
					Status:              "online",
					Allowed:             allowed,
					Denied:              !allowed,
					RemoteBlocked:       isRemoteHighRiskServer(srvName) || isRemoteHighRiskServer(e.ServerID),
				},
				nodeSet: map[string]struct{}{},
				toolSet: map[string]struct{}{},
			}
			if !allowed {
				g.sum.Status = "disabled"
			}
			groups[k] = g
			order = append(order, k)
		} else if isLocal && !strings.EqualFold(g.sum.NodeID, selfID) {
			g.sum.NodeID = e.NodeID
			g.sum.SourceNode = cmp.Or(strings.TrimSpace(e.SourceNode), e.NodeID)
		}
		if e.NodeID != "" {
			g.nodeSet[e.NodeID] = struct{}{}
		}
		if t := strings.TrimSpace(e.ToolName); t != "" {
			g.toolSet[t] = struct{}{}
		}
	}

	for _, e := range localCfgs {
		addEntry(e, true)
	}
	for _, e := range remoteTools {
		addEntry(e, false)
	}

	out := make([]MCPServerSummary, 0, len(order))
	for _, k := range order {
		g := groups[k]
		g.sum.ToolCount = len(g.toolSet)
		nodes := make([]string, 0, len(g.nodeSet))
		for n := range g.nodeSet {
			nodes = append(nodes, n)
		}
		slices.SortFunc(nodes, func(a, b string) int {
			aLocal := strings.EqualFold(a, selfID)
			bLocal := strings.EqualFold(b, selfID)
			if aLocal != bLocal {
				if aLocal {
					return -1
				}
				return 1
			}
			return cmp.Compare(a, b)
		})
		g.sum.AvailableNodes = nodes
		out = append(out, g.sum)
	}
	slices.SortFunc(out, func(a, b MCPServerSummary) int {
		if c := cmp.Compare(strings.ToLower(a.ServerName), strings.ToLower(b.ServerName)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.NodeID, b.NodeID); c != 0 {
			return c
		}
		return cmp.Compare(a.IdentityLabel, b.IdentityLabel)
	})
	return out
}

// UpdateGlobalMCPPolicy updates the Hub-wide MCP allow/deny lists (deny always wins),
// persists to config if configured, and broadcasts settings_changed.
func (h *Hub) UpdateGlobalMCPPolicy(allow, deny []string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	h.reloadMu.Lock()
	h.cfg.MCPAllow = slices.Clone(allow)
	h.cfg.MCPDeny = slices.Clone(deny)
	updatedAt := time.Now().UTC().Format(time.RFC3339Nano)
	h.cfg.MCPPolicyUpdatedAt = updatedAt
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.reloadMu.Unlock()
	if strings.TrimSpace(cfgPath) != "" {
		if err := h.persistGlobalMCPPolicyLocked(projectRoot, cfgPath, allow, deny, updatedAt); err != nil {
			return err
		}
	}
	h.broadcast(Event{Type: "settings_changed", Payload: map[string]any{"section": "mcp"}})
	return nil
}

// SetGlobalMCPServerEnabled enables or disables an external MCP server by name/ID
// by updating the global MCPDeny list (default-allow semantics).
func (h *Hub) SetGlobalMCPServerEnabled(serverName string, enabled bool) error {
	target := strings.ToLower(strings.TrimSpace(serverName))
	if target == "" {
		return errors.New("serverName is required")
	}
	allow, deny := h.globalMCPPolicy()
	nextDeny := make([]string, 0, len(deny)+1)
	for _, item := range deny {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			continue
		}
		nextDeny = append(nextDeny, item)
	}
	if !enabled {
		nextDeny = append(nextDeny, target)
	}
	return h.UpdateGlobalMCPPolicy(allow, nextDeny)
}

func (h *Hub) persistGlobalMCPPolicyLocked(projectRoot, cfgPath string, allow, deny []string, updatedAt string) error {
	doc := map[string]any{}
	_ = projectRoot
	raw, err := os.ReadFile(cfgPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return err
		}
	}
	if len(allow) > 0 {
		doc["mcpAllow"] = allow
	} else {
		delete(doc, "mcpAllow")
	}
	if len(deny) > 0 {
		doc["mcpDeny"] = deny
	} else {
		delete(doc, "mcpDeny")
	}
	doc["mcpPolicyUpdatedAt"] = updatedAt
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		return err
	}
	tmp := cfgPath + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, cfgPath)
}
