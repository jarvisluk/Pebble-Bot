package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/mcp"
	"bot-hub/internal/node"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	ActionMCPCatalog         = "mcp.catalog"
	ActionMCPCall            = "mcp.call"
	defaultMCPCatalogTimeout = 8 * time.Second
	defaultMCPCallTimeout    = 30 * time.Second
	mcpCatalogCacheTTL       = 60 * time.Second
	mcpCatalogCacheStaleTTL  = 5 * time.Minute
)

type mcpCatalogRequest struct {
	SummaryOnly bool `json:"summaryOnly,omitempty"`
}

type mcpCatalogCacheEntry struct {
	entries   []mcp.RemoteMCPToolEntry
	fetchedAt time.Time
	policyKey string
}

type mcpCatalogCacheStore struct {
	mu             sync.Mutex
	local          mcpCatalogCacheEntry
	remote         map[string]mcpCatalogCacheEntry
	inflight       map[string]chan struct{}
	localSrv       *mcp.Server
	localSrvPolicy string
}

// hubMCPCatalogCaches stores per-Hub catalog caches without bloating the Hub struct
// across unrelated packages or test fixtures.
var hubMCPCatalogCaches sync.Map // *Hub -> *mcpCatalogCacheStore

func (h *Hub) mcpCatalogCache() *mcpCatalogCacheStore {
	if h == nil {
		return nil
	}
	if v, ok := hubMCPCatalogCaches.Load(h); ok {
		return v.(*mcpCatalogCacheStore)
	}
	st := &mcpCatalogCacheStore{
		remote:   make(map[string]mcpCatalogCacheEntry),
		inflight: make(map[string]chan struct{}),
	}
	actual, _ := hubMCPCatalogCaches.LoadOrStore(h, st)
	return actual.(*mcpCatalogCacheStore)
}

// InvalidateMCPCatalogCache clears cached local and remote MCP catalog entries
// for this Hub (e.g. after global allow/deny policy changes) and closes the
// reusable local catalog server so policy changes take effect immediately.
func (h *Hub) InvalidateMCPCatalogCache() {
	if c := h.mcpCatalogCache(); c != nil {
		c.mu.Lock()
		c.local = mcpCatalogCacheEntry{}
		clear(c.remote)
		srv := c.localSrv
		c.localSrv = nil
		c.localSrvPolicy = ""
		c.mu.Unlock()
		if srv != nil {
			_ = srv.Close()
		}
	}
}

func (h *Hub) closeMCPCatalogCache() {
	if h == nil {
		return
	}
	v, ok := hubMCPCatalogCaches.LoadAndDelete(h)
	if !ok {
		return
	}
	c := v.(*mcpCatalogCacheStore)
	c.mu.Lock()
	srv := c.localSrv
	c.localSrv = nil
	c.localSrvPolicy = ""
	c.local = mcpCatalogCacheEntry{}
	clear(c.remote)
	c.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

func (h *Hub) getOrCreateLocalCatalogServer(allow, deny []string, policyKey string) *mcp.Server {
	c := h.mcpCatalogCache()
	if c == nil {
		return h.newLocalMCPGatewayServer(allow, deny, "", 0)
	}
	c.mu.Lock()
	if c.localSrv != nil && c.localSrvPolicy == policyKey {
		srv := c.localSrv
		c.mu.Unlock()
		return srv
	}
	old := c.localSrv
	srv := h.newLocalMCPGatewayServer(allow, deny, "", 0)
	c.localSrv = srv
	c.localSrvPolicy = policyKey
	c.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return srv
}

func mcpPolicyCacheKey(allow, deny []string) string {
	a := slices.Clone(allow)
	d := slices.Clone(deny)
	slices.Sort(a)
	slices.Sort(d)
	return strings.Join(a, ",") + "|" + strings.Join(d, ",")
}

func cloneMCPCatalogEntries(in []mcp.RemoteMCPToolEntry) []mcp.RemoteMCPToolEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]mcp.RemoteMCPToolEntry, len(in))
	copy(out, in)
	return out
}

func stripMCPCatalogSchemas(in []mcp.RemoteMCPToolEntry) []mcp.RemoteMCPToolEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]mcp.RemoteMCPToolEntry, len(in))
	for i, e := range in {
		e.InputSchema = nil
		e.Description = ""
		out[i] = e
	}
	return out
}

func (h *Hub) cachedLocalMCPCatalog(ctx context.Context, allow, deny []string) []mcp.RemoteMCPToolEntry {
	c := h.mcpCatalogCache()
	policyKey := mcpPolicyCacheKey(allow, deny)
	now := time.Now()
	if c != nil {
		c.mu.Lock()
		if c.local.policyKey == policyKey && !c.local.fetchedAt.IsZero() {
			age := now.Sub(c.local.fetchedAt)
			if age < mcpCatalogCacheTTL {
				out := cloneMCPCatalogEntries(c.local.entries)
				c.mu.Unlock()
				return out
			}
			if age < mcpCatalogCacheStaleTTL {
				out := cloneMCPCatalogEntries(c.local.entries)
				if _, running := c.inflight["local"]; !running {
					done := make(chan struct{})
					c.inflight["local"] = done
					go func() {
						defer func() {
							c.mu.Lock()
							delete(c.inflight, "local")
							close(done)
							c.mu.Unlock()
						}()
						bgCtx, cancel := context.WithTimeout(context.Background(), defaultMCPCatalogTimeout)
						defer cancel()
						srv := h.getOrCreateLocalCatalogServer(allow, deny, policyKey)
						entries := srv.ExportLocalCatalog(bgCtx)
						c.mu.Lock()
						c.local = mcpCatalogCacheEntry{entries: entries, fetchedAt: time.Now(), policyKey: policyKey}
						c.mu.Unlock()
					}()
				}
				c.mu.Unlock()
				return out
			}
		}
		if done, running := c.inflight["local"]; running {
			c.mu.Unlock()
			select {
			case <-done:
			case <-ctx.Done():
				return nil
			}
			c.mu.Lock()
			out := cloneMCPCatalogEntries(c.local.entries)
			c.mu.Unlock()
			return out
		}
		done := make(chan struct{})
		c.inflight["local"] = done
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.inflight, "local")
			close(done)
			c.mu.Unlock()
		}()
	}

	srv := h.getOrCreateLocalCatalogServer(allow, deny, policyKey)
	entries := srv.ExportLocalCatalog(ctx)
	if c != nil && entries != nil {
		c.mu.Lock()
		c.local = mcpCatalogCacheEntry{entries: entries, fetchedAt: time.Now(), policyKey: policyKey}
		c.mu.Unlock()
	}
	return cloneMCPCatalogEntries(entries)
}

// peekCachedLocalMCPCatalog returns already-cached local MCP catalog entries
// without triggering cold stdio server spawns on Settings page load.
func (h *Hub) peekCachedLocalMCPCatalog(allow, deny []string) []mcp.RemoteMCPToolEntry {
	c := h.mcpCatalogCache()
	if c == nil {
		return nil
	}
	policyKey := mcpPolicyCacheKey(allow, deny)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.local.policyKey != policyKey || c.local.fetchedAt.IsZero() {
		return nil
	}
	if time.Since(c.local.fetchedAt) >= mcpCatalogCacheStaleTTL {
		return nil
	}
	return cloneMCPCatalogEntries(c.local.entries)
}

func (h *Hub) cachedRemoteMCPCatalog(ctx context.Context, nodeID string, summaryOnly bool) []mcp.RemoteMCPToolEntry {
	c := h.mcpCatalogCache()
	key := "remote:" + strings.ToLower(strings.TrimSpace(nodeID))
	now := time.Now()
	fetchRemote := func(fctx context.Context) []mcp.RemoteMCPToolEntry {
		var rawArgs json.RawMessage
		if summaryOnly {
			rawArgs, _ = json.Marshal(mcpCatalogRequest{SummaryOnly: true})
		}
		res, err := h.callRemoteNodeRPC(fctx, nodeID, "", ActionMCPCatalog, rawArgs, defaultMCPCatalogTimeout)
		if err != nil || res == nil || !res.OK || strings.TrimSpace(res.Output) == "" {
			return nil
		}
		var items []mcp.RemoteMCPToolEntry
		if json.Unmarshal([]byte(res.Output), &items) != nil {
			return nil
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
		return items
	}
	if c != nil {
		c.mu.Lock()
		cached, hasCached := c.remote[key]
		if hasCached && !cached.fetchedAt.IsZero() {
			age := now.Sub(cached.fetchedAt)
			if age < mcpCatalogCacheTTL && (!summaryOnly || len(cached.entries) >= 0) {
				// Full cache entries satisfy both full and summary callers.
				if !summaryOnly && cached.policyKey != "full" {
					// Need full schemas; fall through to fetch full.
				} else {
					out := cloneMCPCatalogEntries(cached.entries)
					c.mu.Unlock()
					if summaryOnly {
						return stripMCPCatalogSchemas(out)
					}
					return out
				}
			}
			if age < mcpCatalogCacheStaleTTL && (summaryOnly || cached.policyKey == "full") {
				out := cloneMCPCatalogEntries(cached.entries)
				inflightKey := key + ":full"
				if _, running := c.inflight[inflightKey]; !running {
					done := make(chan struct{})
					c.inflight[inflightKey] = done
					go func() {
						defer func() {
							c.mu.Lock()
							delete(c.inflight, inflightKey)
							close(done)
							c.mu.Unlock()
						}()
						bgCtx, cancel := context.WithTimeout(context.Background(), defaultMCPCatalogTimeout)
						defer cancel()
						if items := fetchRemote(bgCtx); items != nil {
							mode := "full"
							if summaryOnly {
								mode = "summary"
							}
							c.mu.Lock()
							// Never downgrade a full cache entry with a summary entry.
							if prev, ok := c.remote[key]; ok && prev.policyKey == "full" && mode == "summary" {
								c.mu.Unlock()
								return
							}
							c.remote[key] = mcpCatalogCacheEntry{entries: items, fetchedAt: time.Now(), policyKey: mode}
							c.mu.Unlock()
						}
					}()
				}
				c.mu.Unlock()
				if summaryOnly {
					return stripMCPCatalogSchemas(out)
				}
				return out
			}
		}
		inflightKey := key + ":full"
		if summaryOnly {
			inflightKey = key + ":summary"
		}
		if done, running := c.inflight[inflightKey]; running {
			c.mu.Unlock()
			select {
			case <-done:
			case <-ctx.Done():
				return nil
			}
			c.mu.Lock()
			out := cloneMCPCatalogEntries(c.remote[key].entries)
			c.mu.Unlock()
			if summaryOnly {
				return stripMCPCatalogSchemas(out)
			}
			return out
		}
		done := make(chan struct{})
		c.inflight[inflightKey] = done
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.inflight, inflightKey)
			close(done)
			c.mu.Unlock()
		}()
	}

	items := fetchRemote(ctx)
	if c != nil && items != nil {
		mode := "full"
		if summaryOnly {
			mode = "summary"
		}
		c.mu.Lock()
		if prev, ok := c.remote[key]; !(ok && prev.policyKey == "full" && mode == "summary") {
			c.remote[key] = mcpCatalogCacheEntry{entries: items, fetchedAt: time.Now(), policyKey: mode}
		}
		c.mu.Unlock()
	}
	if summaryOnly {
		return stripMCPCatalogSchemas(items)
	}
	return cloneMCPCatalogEntries(items)
}

// MCPServerHostEntry describes per-host discovery status for a canonical external MCP endpoint.
type MCPServerHostEntry struct {
	NodeID        string `json:"nodeId"`
	SourceNode    string `json:"sourceNode"`
	ServerID      string `json:"serverId"`
	ServerName    string `json:"serverName"`
	SourceHarness string `json:"sourceHarness,omitempty"`
	ToolCount     int    `json:"toolCount"`
	Allowed       bool   `json:"allowed"`
	RemoteBlocked bool   `json:"remoteBlocked,omitempty"`
	Online        bool   `json:"online"`
}

// MCPServerSummary is the redacted, secret-free server entry exposed to
// Settings UI across Web, Apple, and Android via GET /api/mcp/servers.
type MCPServerSummary struct {
	ID                  string               `json:"id"`
	EndpointKey         string               `json:"endpointKey,omitempty"`
	CanonicalEndpoint   string               `json:"canonicalEndpoint,omitempty"`
	PerHostCredential   bool                 `json:"perHostCredential,omitempty"`
	NodeID              string               `json:"nodeId"`
	SourceNode          string               `json:"sourceNode"`
	ServerID            string               `json:"serverId"`
	ServerName          string               `json:"serverName"`
	SourceHarness       string               `json:"sourceHarness,omitempty"`
	IdentityID          string               `json:"identityId,omitempty"`
	IdentityLabel       string               `json:"identityLabel,omitempty"`
	HasExplicitIdentity bool                 `json:"hasExplicitIdentity,omitempty"`
	Fingerprint         string               `json:"fingerprint,omitempty"`
	ToolCount           int                  `json:"toolCount"`
	Status              string               `json:"status"`
	Allowed             bool                 `json:"allowed"`
	Denied              bool                 `json:"denied"`
	AvailableNodes      []string             `json:"availableNodes,omitempty"`
	Hosts               []MCPServerHostEntry `json:"hosts,omitempty"`
	RemoteBlocked       bool                 `json:"remoteBlocked,omitempty"`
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
	if h == nil {
		return nil, nil
	}
	h.lanesMu.RLock()
	if h.cfg != nil {
		allow = slices.Clone(h.cfg.MCPAllow)
		deny = slices.Clone(h.cfg.MCPDeny)
	}
	h.lanesMu.RUnlock()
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
func (h *Hub) handleRPCMCPCatalog(ctx context.Context, rawArgs json.RawMessage) node.Result {
	var req mcpCatalogRequest
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &req)
	}
	allow, deny := h.globalMCPPolicy()
	entries := h.cachedLocalMCPCatalog(ctx, allow, deny)
	if req.SummaryOnly {
		entries = stripMCPCatalogSchemas(entries)
	}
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
	for _, cap := range h.PeerCapabilities(context.Background()) {
		if cap.Online && !strings.EqualFold(strings.TrimSpace(cap.PriorityTier), "client_only") {
			add(cap.PeerID)
		}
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
	localEntries := h.cachedLocalMCPCatalog(ctx, allow, deny)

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
			perNode[idx] = h.cachedRemoteMCPCatalog(ctx, nodeID, false)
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
// Read-only MCP calls automatically fail over to an online standby host when the
// target host is offline; write MCP calls NEVER blindly retry and explicitly
// report UNKNOWN_OUTCOME to prevent duplicate side effects.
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
	isReadOnly := req.ReadOnly || mcp.InferMCPToolReadOnly(nil, req.ToolName)
	tryStandbyReadOnly := func(failedNode string) (string, bool, bool) {
		if !isReadOnly {
			return "", false, false
		}
		catalog := h.ListFederatedMCPCatalog(callCtx)
		for _, e := range catalog {
			if !e.Online || strings.EqualFold(strings.TrimSpace(e.NodeID), failedNode) {
				continue
			}
			sameServer := strings.EqualFold(strings.TrimSpace(e.ServerID), strings.TrimSpace(req.ServerID)) ||
				strings.EqualFold(strings.TrimSpace(e.ServerName), strings.TrimSpace(req.ServerID))
			if !sameServer || !strings.EqualFold(strings.TrimSpace(e.ToolName), strings.TrimSpace(req.ToolName)) {
				continue
			}
			if isRemoteHighRiskServer(e.ServerID) || isRemoteHighRiskServer(e.ServerName) {
				continue
			}
			fbReq := req
			fbReq.NodeID = e.NodeID
			fbReq.ServerID = e.ServerID
			if strings.EqualFold(strings.TrimSpace(e.NodeID), selfID) || strings.EqualFold(strings.TrimSpace(e.NodeID), "local") {
				raw, _ := json.Marshal(fbReq)
				res := h.handleRPCMCPCall(callCtx, raw)
				if !res.OK {
					return res.Error, true, true
				}
				return res.Output, false, true
			}
			res, err := h.callRemoteNodeRPC(callCtx, e.NodeID, "", ActionMCPCall, fbReq, defaultMCPCallTimeout)
			if err == nil && res != nil {
				if !res.OK {
					return res.Error, true, true
				}
				return res.Output, false, true
			}
		}
		return "", false, false
	}

	if !h.isPeerHostOnline(target) {
		if isReadOnly {
			if out, isErr, ok := tryStandbyReadOnly(target); ok {
				return out, isErr, nil
			}
			return "", true, fmt.Errorf("target node %q is offline for read-only MCP tool %q and no online standby is available", target, req.ToolName)
		}
		return "", true, fmt.Errorf("UNKNOWN_OUTCOME: write MCP tool %q on offline node %q was not retried to avoid duplicate side effects (outcome unknown)", req.ToolName, target)
	}

	res, err := h.callRemoteNodeRPC(callCtx, target, "", ActionMCPCall, req, defaultMCPCallTimeout)
	if err != nil {
		if isReadOnly {
			if out, isErr, ok := tryStandbyReadOnly(target); ok {
				return out, isErr, nil
			}
			return "", true, err
		}
		return "", true, fmt.Errorf("UNKNOWN_OUTCOME: write MCP tool %q on node %q failed with unknown outcome (not retried): %w", req.ToolName, target, err)
	}
	if res == nil {
		if !isReadOnly {
			return "", true, fmt.Errorf("UNKNOWN_OUTCOME: empty response from node %q for write MCP tool %q (outcome unknown)", target, req.ToolName)
		}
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

	// Collect local discovered configs without forcing every stdio server to spawn on Settings page load,
	// plus any already-warm local catalog entries so local tool counts stay accurate.
	localCfgs := mcp.ExportLocalServerConfigs("", selfID, allow, deny)
	localCachedTools := h.peekCachedLocalMCPCatalog(allow, deny)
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
				perNode[idx] = h.cachedRemoteMCPCatalog(ctx, nodeID, true)
			}(i, nid)
		}
		wg.Wait()
		for _, list := range perNode {
			remoteTools = append(remoteTools, list...)
		}
	}

	type hostAccum struct {
		entry        MCPServerHostEntry
		toolSet      map[string]struct{}
		harnessSet   map[string]struct{}
		harnessOrder []string
	}
	type group struct {
		sum          MCPServerSummary
		nodeSet      map[string]struct{}
		toolSet      map[string]struct{}
		harnessSet   map[string]struct{}
		harnessOrder []string
		hosts        map[string]*hostAccum
		aliases      map[string]struct{}
	}
	groups := make(map[string]*group)
	targetGroupByNameID := make(map[string]string)
	groupByTargetFP := make(map[string]string)
	groupByExplicitFP := make(map[string]string)
	var order []string
	addHarnessesTo := func(set map[string]struct{}, orderSlice *[]string, raw string) {
		for _, tok := range strings.Split(raw, ",") {
			t := strings.TrimSpace(tok)
			if t == "" {
				continue
			}
			low := strings.ToLower(t)
			if _, ok := set[low]; ok {
				continue
			}
			set[low] = struct{}{}
			*orderSlice = append(*orderSlice, t)
		}
	}
	groupKey := func(e mcp.RemoteMCPToolEntry) (string, string) {
		srvName := cmp.Or(strings.TrimSpace(e.ServerName), strings.TrimSpace(e.ServerID))
		idID := strings.ToLower(cmp.Or(strings.TrimSpace(e.IdentityID), "default"))
		highRisk := isRemoteHighRiskServer(srvName) || isRemoteHighRiskServer(e.ServerID)
		nameIDKey := strings.ToLower(srvName) + "::" + idID
		if epKey := strings.TrimSpace(e.EndpointKey); epKey != "" {
			return epKey, nameIDKey
		}
		if e.HasExplicitIdentity && strings.TrimSpace(e.Fingerprint) != "" {
			fp := strings.TrimSpace(e.Fingerprint)
			if existingKey, ok := groupByExplicitFP[fp]; ok {
				return existingKey, ""
			}
			return "fp:" + fp, ""
		}
		if !highRisk && strings.TrimSpace(e.TargetFingerprint) != "" {
			tfp := strings.TrimSpace(e.TargetFingerprint)
			if existingKey, ok := groupByTargetFP[tfp]; ok {
				return existingKey, nameIDKey
			}
			return "target:" + tfp, nameIDKey
		}
		// Rolling-upgrade fallback: fold legacy remote entries that lack EndpointKey/TargetFingerprint
		// into an already-discovered canonical group with the same (serverName, default identity).
		if !highRisk && !e.HasExplicitIdentity {
			if existingKey, ok := targetGroupByNameID[nameIDKey]; ok {
				return existingKey, ""
			}
		}
		return "node:" + strings.ToLower(e.NodeID) + "::" + strings.ToLower(e.ServerID), ""
	}
	addEntry := func(e mcp.RemoteMCPToolEntry, isLocal bool) {
		k, nameIDKey := groupKey(e)
		if nameIDKey != "" {
			if _, exists := targetGroupByNameID[nameIDKey]; !exists {
				targetGroupByNameID[nameIDKey] = k
			}
		}
		if tfp := strings.TrimSpace(e.TargetFingerprint); tfp != "" {
			if _, exists := groupByTargetFP[tfp]; !exists {
				groupByTargetFP[tfp] = k
			}
		}
		if e.HasExplicitIdentity {
			if fp := strings.TrimSpace(e.Fingerprint); fp != "" {
				if _, exists := groupByExplicitFP[fp]; !exists {
					groupByExplicitFP[fp] = k
				}
			}
		}
		srvName := cmp.Or(strings.TrimSpace(e.ServerName), strings.TrimSpace(e.ServerID))
		epKey := strings.TrimSpace(e.EndpointKey)
		highRisk := isRemoteHighRiskServer(srvName) || isRemoteHighRiskServer(e.ServerID)
		entryAllowed := policy.AllowsServerConfig(e.ServerID, srvName, epKey)
		g, ok := groups[k]
		if !ok {
			g = &group{
				sum: MCPServerSummary{
					ID:                  k,
					EndpointKey:         epKey,
					CanonicalEndpoint:   strings.TrimSpace(e.CanonicalEndpoint),
					PerHostCredential:   highRisk && !e.HasExplicitIdentity,
					NodeID:              e.NodeID,
					SourceNode:          cmp.Or(strings.TrimSpace(e.SourceNode), e.NodeID),
					ServerID:            e.ServerID,
					ServerName:          srvName,
					SourceHarness:       e.SourceHarness,
					IdentityID:          cmp.Or(e.IdentityID, "default"),
					IdentityLabel:       cmp.Or(e.IdentityLabel, "default"),
					HasExplicitIdentity: e.HasExplicitIdentity,
					Fingerprint:         cmp.Or(e.Fingerprint, e.TargetFingerprint, epKey),
					Status:              "online",
					Allowed:             entryAllowed,
					Denied:              !entryAllowed,
					RemoteBlocked:       highRisk,
				},
				nodeSet:    map[string]struct{}{},
				toolSet:    map[string]struct{}{},
				harnessSet: map[string]struct{}{},
				hosts:      map[string]*hostAccum{},
				aliases:    map[string]struct{}{},
			}
			if !entryAllowed {
				g.sum.Status = "disabled"
			}
			groups[k] = g
			order = append(order, k)
		} else {
			if g.sum.EndpointKey == "" && epKey != "" {
				g.sum.EndpointKey = epKey
			}
			if g.sum.CanonicalEndpoint == "" && strings.TrimSpace(e.CanonicalEndpoint) != "" {
				g.sum.CanonicalEndpoint = strings.TrimSpace(e.CanonicalEndpoint)
			}
			if highRisk && !e.HasExplicitIdentity {
				g.sum.PerHostCredential = true
			}
			if highRisk {
				g.sum.RemoteBlocked = true
			}
			if !entryAllowed {
				g.sum.Allowed = false
				g.sum.Denied = true
				g.sum.Status = "disabled"
			}
			if isLocal && !strings.EqualFold(g.sum.NodeID, selfID) {
				g.sum.NodeID = e.NodeID
				g.sum.SourceNode = cmp.Or(strings.TrimSpace(e.SourceNode), e.NodeID)
				g.sum.ServerID = e.ServerID
				g.sum.ServerName = srvName
			}
		}
		if srvName != "" {
			g.aliases[strings.ToLower(srvName)] = struct{}{}
		}
		if e.ServerID != "" {
			g.aliases[strings.ToLower(strings.TrimSpace(e.ServerID))] = struct{}{}
		}
		addHarnessesTo(g.harnessSet, &g.harnessOrder, e.SourceHarness)
		if e.NodeID != "" {
			g.nodeSet[e.NodeID] = struct{}{}
			hostKey := strings.ToLower(strings.TrimSpace(e.NodeID)) + "::" + strings.ToLower(strings.TrimSpace(e.ServerID))
			ha, exists := g.hosts[hostKey]
			if !exists {
				ha = &hostAccum{
					entry: MCPServerHostEntry{
						NodeID:        e.NodeID,
						SourceNode:    cmp.Or(strings.TrimSpace(e.SourceNode), e.NodeID),
						ServerID:      e.ServerID,
						ServerName:    srvName,
						Allowed:       entryAllowed,
						RemoteBlocked: highRisk,
						Online:        e.Online || isLocal,
					},
					toolSet:    map[string]struct{}{},
					harnessSet: map[string]struct{}{},
				}
				g.hosts[hostKey] = ha
			}
			addHarnessesTo(ha.harnessSet, &ha.harnessOrder, e.SourceHarness)
			if t := strings.TrimSpace(e.ToolName); t != "" {
				ha.toolSet[t] = struct{}{}
			}
			if e.Online {
				ha.entry.Online = true
			}
		}
		if t := strings.TrimSpace(e.ToolName); t != "" {
			g.toolSet[t] = struct{}{}
		}
	}

	for _, e := range localCfgs {
		addEntry(e, true)
	}
	for _, e := range localCachedTools {
		addEntry(e, true)
	}
	for _, e := range remoteTools {
		addEntry(e, false)
	}

	out := make([]MCPServerSummary, 0, len(order))
	for _, k := range order {
		g := groups[k]
		g.sum.ToolCount = len(g.toolSet)
		if len(g.harnessOrder) > 0 {
			g.sum.SourceHarness = strings.Join(g.harnessOrder, ", ")
		}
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
		hosts := make([]MCPServerHostEntry, 0, len(g.hosts))
		for _, ha := range g.hosts {
			ha.entry.ToolCount = len(ha.toolSet)
			if len(ha.harnessOrder) > 0 {
				ha.entry.SourceHarness = strings.Join(ha.harnessOrder, ", ")
			}
			hosts = append(hosts, ha.entry)
		}
		slices.SortFunc(hosts, func(a, b MCPServerHostEntry) int {
			aLocal := strings.EqualFold(a.NodeID, selfID)
			bLocal := strings.EqualFold(b.NodeID, selfID)
			if aLocal != bLocal {
				if aLocal {
					return -1
				}
				return 1
			}
			if c := cmp.Compare(a.NodeID, b.NodeID); c != 0 {
				return c
			}
			return cmp.Compare(a.ServerName, b.ServerName)
		})
		g.sum.Hosts = hosts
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
// persists via cfgPersist, broadcasts settings_changed, and triggers Mesh portable sync.
func (h *Hub) UpdateGlobalMCPPolicy(allow, deny []string) error {
	if h == nil {
		return errors.New("hub unavailable")
	}
	cleanAllow := config.SanitizePortableMCPPolicyList(allow)
	cleanDeny := config.SanitizePortableMCPPolicyList(deny)
	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return errors.New("hub unavailable")
	}
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.MCPPolicyUpdatedAt)
	h.cfg.MCPAllow = slices.Clone(cleanAllow)
	h.cfg.MCPDeny = slices.Clone(cleanDeny)
	h.cfg.MCPPolicyUpdatedAt = updatedAt
	cfgPath := strings.TrimSpace(h.cfg.ConfigPath)
	if cfgPath != "" {
		savedAllow := slices.Clone(cleanAllow)
		savedDeny := slices.Clone(cleanDeny)
		if err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
			raw.MCPAllow = slices.Clone(savedAllow)
			raw.MCPDeny = slices.Clone(savedDeny)
			raw.MCPPolicyUpdatedAt = updatedAt
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return err
		}
	}
	h.lanesMu.Unlock()
	h.InvalidateAppliedPortableHashes()
	h.InvalidateMCPCatalogCache()
	h.broadcast(Event{Type: "settings_changed", Payload: SettingsChangedPayload{Section: "mcp"}})
	h.notifyLocalSettingsSync()
	return nil
}

// SetGlobalMCPServerEnabled enables or disables an external MCP server globally by
// endpointKey (preferred for cross-host dedup) or serverName/serverID. When
// re-enabling, any matching aliases for the same endpoint are also removed from deny.
func (h *Hub) SetGlobalMCPServerEnabled(targetID string, enabled bool, extraAliases ...string) error {
	target := strings.ToLower(strings.TrimSpace(targetID))
	if target == "" {
		return errors.New("serverName or endpointKey is required")
	}
	removeSet := map[string]struct{}{target: {}}
	for _, a := range extraAliases {
		if clean := strings.ToLower(strings.TrimSpace(a)); clean != "" {
			removeSet[clean] = struct{}{}
		}
	}
	allow, deny := h.globalMCPPolicy()
	nextDeny := make([]string, 0, len(deny)+1)
	for _, item := range deny {
		clean := strings.ToLower(strings.TrimSpace(item))
		if _, match := removeSet[clean]; match {
			continue
		}
		nextDeny = append(nextDeny, item)
	}
	if !enabled {
		nextDeny = append(nextDeny, target)
	}
	return h.UpdateGlobalMCPPolicy(allow, nextDeny)
}
