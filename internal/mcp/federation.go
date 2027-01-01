package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	localNodeIDDefault     = "local"
	defaultCatalogCacheTTL      = 15 * time.Second
	defaultCatalogErrorCacheTTL = 5 * time.Second
	defaultMaxMCPHopCount  = 4
	pebbleMCPCallNonceEnv  = "PEBBLE_MCP_CALL_NONCE"
	pebbleMCPHopCountEnv   = "PEBBLE_MCP_HOP_COUNT"
	pebbleMCPCallNonceHdr  = "X-Pebble-MCP-Nonce"
	pebbleMCPHopCountHdr   = "X-Pebble-MCP-Hop"
	errCodeUnknownOutcome  = "UNKNOWN_OUTCOME"
)

// RemoteMCPToolEntry describes a redacted external MCP tool advertised by a mesh peer.
// It must never contain raw env, headers, tokens, or secrets.
type RemoteMCPToolEntry struct {
	NodeID              string         `json:"nodeId"`
	SourceNode          string         `json:"sourceNode,omitempty"`
	ServerID            string         `json:"serverId"`
	ServerName          string         `json:"serverName"`
	SourceHarness       string         `json:"sourceHarness,omitempty"`
	IdentityID          string         `json:"identityId,omitempty"`
	IdentityLabel       string         `json:"identityLabel,omitempty"`
	HasExplicitIdentity bool           `json:"hasExplicitIdentity,omitempty"`
	Fingerprint         string         `json:"fingerprint"`
	TargetFingerprint   string         `json:"targetFingerprint,omitempty"`
	EndpointKey         string         `json:"endpointKey,omitempty"`
	CanonicalEndpoint   string         `json:"canonicalEndpoint,omitempty"`
	SchemaHash          string         `json:"schemaHash,omitempty"`
	ToolName            string         `json:"toolName"`
	Description         string         `json:"description,omitempty"`
	InputSchema         map[string]any `json:"inputSchema,omitempty"`
	ReadOnly            bool           `json:"readOnly,omitempty"`
	Online              bool           `json:"online"`
}

// RemoteMCPCallRequest carries a cross-node mcp.call invocation.
// Idempotent and ReadOnly default to false: write tools never auto-retry on
// offline/timeout and report UNKNOWN_OUTCOME.
type RemoteMCPCallRequest struct {
	NodeID     string          `json:"nodeId"`
	ServerID   string          `json:"serverId"`
	IdentityID string          `json:"identityId,omitempty"`
	ToolName   string          `json:"toolName"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	Idempotent bool            `json:"idempotent,omitempty"`
	ReadOnly   bool            `json:"readOnly,omitempty"`
	CallNonce  string          `json:"callNonce,omitempty"`
	HopCount   int             `json:"hopCount,omitempty"`
}

var mcpMutatingTokens = []string{
	"create", "write", "update", "delete", "remove", "set", "put", "post", "patch",
	"send", "exec", "run", "apply", "commit", "push", "deploy", "transfer", "pay",
	"order", "book", "cancel", "revoke", "drop", "reset", "purge", "modify", "mutate",
	"edit", "insert", "upsert", "append", "save", "submit", "approve", "reject",
	"start", "stop", "restart", "kill", "close", "merge", "publish", "add",
}

var mcpReadOnlyPrefixes = []string{
	"get_", "list_", "read_", "search_", "query_", "find_", "fetch_", "describe_",
	"inspect_", "lookup_", "show_", "view_", "stat_", "check_", "count_", "resolve_",
	"get-", "list-", "read-", "search-", "query-", "find-", "fetch-", "describe-",
}

// InferMCPToolReadOnly reports whether an external MCP tool is strictly read-only.
// Explicit MCP ToolAnnotations (readOnlyHint / destructiveHint) always take
// precedence; unannotated tools default conservatively to false (write) unless
// their name matches a strict read-only prefix with no mutating verbs.
func InferMCPToolReadOnly(def map[string]any, toolName string) bool {
	if def != nil {
		if ann, ok := def["annotations"].(map[string]any); ok {
			if dest, ok := ann["destructiveHint"].(bool); ok && dest {
				return false
			}
			if ro, ok := ann["readOnlyHint"].(bool); ok {
				return ro
			}
		}
		if dest, ok := def["destructiveHint"].(bool); ok && dest {
			return false
		}
		if ro, ok := def["readOnlyHint"].(bool); ok {
			return ro
		}
		if ro, ok := def["readOnly"].(bool); ok {
			return ro
		}
	}
	name := strings.ToLower(strings.TrimSpace(toolName))
	if idx := strings.LastIndex(name, "__"); idx >= 0 {
		name = name[idx+2:]
	}
	if name == "" {
		return false
	}
	if name == "ping" || name == "health" || name == "status" || name == "version" {
		return true
	}
	matchedPrefix := false
	for _, p := range mcpReadOnlyPrefixes {
		if strings.HasPrefix(name, p) {
			matchedPrefix = true
			break
		}
	}
	if !matchedPrefix {
		return false
	}
	for _, tok := range strings.FieldsFunc(name, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == '/' || r == ':'
	}) {
		if slices.Contains(mcpMutatingTokens, tok) {
			return false
		}
	}
	return true
}

func isOfflineOrTransportMCPError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "offline") ||
		strings.Contains(low, "unreachable") ||
		strings.Contains(low, "not connected") ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "connection reset") ||
		strings.Contains(low, "broken pipe") ||
		strings.Contains(low, "eof") ||
		strings.Contains(low, "timeout") ||
		strings.Contains(low, "timed out") ||
		strings.Contains(low, "unknown_outcome")
}

func formatWriteUnknownOutcomeError(nodeID, toolName string, err error) string {
	detail := ""
	if err != nil {
		detail = ": " + err.Error()
	}
	return fmt.Sprintf("%s: write MCP tool %q on offline/unreachable node %q was NOT retried to avoid duplicate side effects (outcome unknown)%s",
		errCodeUnknownOutcome, toolName, nodeID, detail)
}

// RemoteMCPProvider abstracts cross-node mcp.catalog discovery and mcp.call execution
// (e.g. thin adapter over Hub callRemoteProjectRPC / CallMeshProjectRPC) without
// coupling internal/mcp to internal/hub.
type RemoteMCPProvider interface {
	ListRemoteTools(ctx context.Context) ([]RemoteMCPToolEntry, error)
	CallRemoteTool(ctx context.Context, req RemoteMCPCallRequest) (string, bool, error)
}

// CatalogCache caches mcp.catalog responses for a lightweight TTL window.
type CatalogCache struct {
	ttl       time.Duration
	mu        sync.RWMutex
	entries   []RemoteMCPToolEntry
	fetched   time.Time
	expiresAt time.Time
	nowFn     func() time.Time
}

func NewCatalogCache(ttl time.Duration) *CatalogCache {
	if ttl <= 0 {
		ttl = defaultCatalogCacheTTL
	}
	return &CatalogCache{ttl: ttl, nowFn: time.Now}
}

func (c *CatalogCache) getReadOnly() ([]RemoteMCPToolEntry, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.fetched.IsZero() {
		return nil, false
	}
	now := c.nowFn()
	if !c.expiresAt.IsZero() {
		if now.After(c.expiresAt) {
			return nil, false
		}
	} else if now.Sub(c.fetched) > c.ttl {
		return nil, false
	}
	return c.entries, true
}

func (c *CatalogCache) Get() ([]RemoteMCPToolEntry, bool) {
	entries, ok := c.getReadOnly()
	if !ok {
		return nil, false
	}
	return slices.Clone(entries), true
}

func (c *CatalogCache) Set(entries []RemoteMCPToolEntry) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries = slices.Clone(entries)
	now := c.nowFn()
	c.fetched = now
	c.expiresAt = now.Add(c.ttl)
	c.mu.Unlock()
}

// SetError briefly caches an empty catalog after a failed remote probe so
// repeated discover_tools / tools/list calls do not stall against an unreachable Hub.
func (c *CatalogCache) SetError(ttl time.Duration) {
	if c == nil {
		return
	}
	if ttl <= 0 {
		ttl = defaultCatalogErrorCacheTTL
	}
	c.mu.Lock()
	c.entries = nil
	now := c.nowFn()
	c.fetched = now
	c.expiresAt = now.Add(ttl)
	c.mu.Unlock()
}

func (c *CatalogCache) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.fetched = time.Time{}
	c.expiresAt = time.Time{}
	c.entries = nil
	c.mu.Unlock()
}

func computeSchemaHash(schema map[string]any) string {
	if len(schema) == 0 {
		return ""
	}
	b, err := json.Marshal(schema)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func generateCallNonce() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("n-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func isRemoteBlockedMCPServer(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "computer-use", "computer_use", "node_repl", "node-repl", "shell", "terminal":
		return true
	default:
		return false
	}
}

type federatedToolRoute struct {
	toolKey             string
	isLocal             bool
	nodeID              string
	sourceNode          string
	serverID            string
	serverName          string
	sourceHarness       string
	identityID          string
	identityLabel       string
	hasExplicitIdentity bool
	fingerprint         string
	targetFingerprint   string
	schemaHash          string
	remoteName          string
	readOnly            bool
	online              bool
	availableNodes      []string
	onlineNodes         []string
	description         string
	inputSchema         map[string]any
}

type federatedCandidate struct {
	isLocal             bool
	nodeID              string
	sourceNode          string
	serverID            string
	serverName          string
	sourceHarness       string
	identityID          string
	identityLabel       string
	hasExplicitIdentity bool
	fingerprint         string
	targetFingerprint   string
	schemaHash          string
	remoteName          string
	readOnly            bool
	description         string
	inputSchema         map[string]any
	online              bool
}

// dedupKey merges across nodes when HasExplicitIdentity+Fingerprint matches OR
// when a deterministic HTTP/proxy TargetFingerprint matches.
// Empty-env / Keychain-backed stdio MCP servers have neither and stay separated per node.
func (c federatedCandidate) dedupKey() string {
	if c.hasExplicitIdentity && strings.TrimSpace(c.fingerprint) != "" {
		return "fp:" + strings.TrimSpace(c.fingerprint) + "::" + strings.TrimSpace(c.remoteName)
	}
	if strings.TrimSpace(c.targetFingerprint) != "" {
		return "target:" + strings.TrimSpace(c.targetFingerprint) + "::" + strings.TrimSpace(c.remoteName)
	}
	return "node:" + strings.ToLower(strings.TrimSpace(c.nodeID)) + "::" + strings.ToLower(strings.TrimSpace(c.serverID)) + "::" + strings.TrimSpace(c.remoteName)
}

func formatFederatedToolKey(nodeID, serverID, identityID, remoteName string, includeNode, multiIdentity bool) string {
	srv := sanitizeMCPIdent(strings.TrimSpace(serverID))
	if multiIdentity && strings.TrimSpace(identityID) != "" && !strings.Contains(srv, "__"+sanitizeMCPIdent(identityID)) {
		srv = srv + "__" + sanitizeMCPIdent(identityID)
	}
	if includeNode && strings.TrimSpace(nodeID) != "" {
		srv = sanitizeMCPIdent(nodeID) + "__" + srv
	}
	return formatExternalToolName(srv, remoteName)
}

func resolveFederatedTools(localEntries []externalToolEntry, remoteEntries []RemoteMCPToolEntry, localNodeID string) []federatedToolRoute {
	if strings.TrimSpace(localNodeID) == "" {
		localNodeID = localNodeIDDefault
	}
	capHint := len(localEntries) + len(remoteEntries)
	groupIndex := make(map[string]int, capHint)
	groupCands := make([][]federatedCandidate, 0, capHint)
	add := func(c federatedCandidate) {
		if strings.TrimSpace(c.remoteName) == "" {
			return
		}
		k := c.dedupKey()
		if idx, exists := groupIndex[k]; exists {
			groupCands[idx] = append(groupCands[idx], c)
			return
		}
		groupIndex[k] = len(groupCands)
		groupCands = append(groupCands, []federatedCandidate{c})
	}

	for _, e := range localEntries {
		nid := cmp.Or(strings.TrimSpace(e.sourceNode), localNodeID)
		desc, _ := e.def["description"].(string)
		schema, _ := e.def["inputSchema"].(map[string]any)
		sh := e.schemaHash
		if sh == "" {
			sh = computeSchemaHash(schema)
		}
		add(federatedCandidate{
			isLocal:             true,
			nodeID:              nid,
			sourceNode:          nid,
			serverID:            cmp.Or(strings.TrimSpace(e.serverID), e.serverName),
			serverName:          e.serverName,
			sourceHarness:       e.sourceHarness,
			identityID:          e.identityID,
			identityLabel:       e.identityLabel,
			hasExplicitIdentity: e.hasExplicitIdentity,
			fingerprint:         e.fingerprint,
			targetFingerprint:   e.targetFingerprint,
			schemaHash:          sh,
			remoteName:          e.remoteName,
			readOnly:            InferMCPToolReadOnly(e.def, e.remoteName),
			description:         formatExternalDescription(nid, e.serverName, desc),
			inputSchema:         schema,
			online:              true,
		})
	}
	for _, r := range remoteEntries {
		nid := strings.TrimSpace(r.NodeID)
		if nid == "" {
			continue
		}
		if isRemoteBlockedMCPServer(r.ServerName) || isRemoteBlockedMCPServer(r.ServerID) {
			continue
		}
		srcNode := cmp.Or(strings.TrimSpace(r.SourceNode), nid)
		srvName := cmp.Or(strings.TrimSpace(r.ServerName), strings.TrimSpace(r.ServerID))
		srvID := cmp.Or(strings.TrimSpace(r.ServerID), srvName)
		idID := cmp.Or(strings.TrimSpace(r.IdentityID), "default")
		idLabel := cmp.Or(strings.TrimSpace(r.IdentityLabel), idID)
		sh := strings.TrimSpace(r.SchemaHash)
		if sh == "" {
			sh = computeSchemaHash(r.InputSchema)
		}
		add(federatedCandidate{
			isLocal:             false,
			nodeID:              nid,
			sourceNode:          srcNode,
			serverID:            srvID,
			serverName:          srvName,
			sourceHarness:       strings.TrimSpace(r.SourceHarness),
			identityID:          idID,
			identityLabel:       idLabel,
			hasExplicitIdentity: r.HasExplicitIdentity,
			fingerprint:         strings.TrimSpace(r.Fingerprint),
			targetFingerprint:   strings.TrimSpace(r.TargetFingerprint),
			schemaHash:          sh,
			remoteName:          strings.TrimSpace(r.ToolName),
			readOnly:            r.ReadOnly || InferMCPToolReadOnly(nil, r.ToolName),
			description:         formatExternalDescription(srcNode, srvName, r.Description),
			inputSchema:         r.InputSchema,
			online:              r.Online,
		})
	}

	// Count distinct entries per (serverName, remoteName) to detect multi-identity or per-node collisions.
	srKeys := make([]string, len(groupCands))
	collisionCounts := make(map[string]int, len(groupCands))
	hasUnmergedImplicit := make(map[string]bool)
	for i, cands := range groupCands {
		if len(cands) == 0 {
			continue
		}
		srKey := strings.ToLower(cands[0].serverName) + "::" + strings.ToLower(cands[0].remoteName)
		srKeys[i] = srKey
		collisionCounts[srKey]++
		if !cands[0].hasExplicitIdentity {
			hasUnmergedImplicit[srKey] = true
		}
	}

	routes := make([]federatedToolRoute, 0, len(groupCands))
	usedKeys := make(map[string]struct{}, len(groupCands))
	for i, cands := range groupCands {
		if len(cands) == 0 {
			continue
		}
		var availNodes []string
		var onlineNodes []string
		if len(cands) == 1 {
			availNodes = []string{cands[0].nodeID}
			if cands[0].online {
				onlineNodes = availNodes
			}
		} else {
			slices.SortFunc(cands, func(a, b federatedCandidate) int {
				if a.isLocal != b.isLocal {
					if a.isLocal {
						return -1
					}
					return 1
				}
				if a.online != b.online {
					if a.online {
						return -1
					}
					return 1
				}
				return cmp.Compare(a.nodeID, b.nodeID)
			})
			availSet := make(map[string]struct{}, len(cands))
			onlineSet := make(map[string]struct{}, len(cands))
			for _, c := range cands {
				if _, seen := availSet[c.nodeID]; !seen {
					availSet[c.nodeID] = struct{}{}
					availNodes = append(availNodes, c.nodeID)
				}
				if c.online {
					if _, seen := onlineSet[c.nodeID]; !seen {
						onlineSet[c.nodeID] = struct{}{}
						onlineNodes = append(onlineNodes, c.nodeID)
					}
				}
			}
		}

		primary := cands[0]
		srKey := srKeys[i]
		isMulti := collisionCounts[srKey] > 1
		includeNode := isMulti && hasUnmergedImplicit[srKey] && !primary.hasExplicitIdentity
		multiID := isMulti && primary.hasExplicitIdentity

		toolKey := formatFederatedToolKey(primary.nodeID, primary.serverID, primary.identityID, primary.remoteName, includeNode, multiID)
		if _, dup := usedKeys[toolKey]; dup {
			toolKey = formatFederatedToolKey(primary.nodeID, primary.serverID, primary.identityID, primary.remoteName, true, true)
		}
		usedKeys[toolKey] = struct{}{}

		routes = append(routes, federatedToolRoute{
			toolKey:             toolKey,
			isLocal:             primary.isLocal,
			nodeID:              primary.nodeID,
			sourceNode:          primary.sourceNode,
			serverID:            primary.serverID,
			serverName:          primary.serverName,
			sourceHarness:       primary.sourceHarness,
			identityID:          primary.identityID,
			identityLabel:       primary.identityLabel,
			hasExplicitIdentity: primary.hasExplicitIdentity,
			fingerprint:         primary.fingerprint,
			targetFingerprint:   primary.targetFingerprint,
			schemaHash:          primary.schemaHash,
			remoteName:          primary.remoteName,
			readOnly:            primary.readOnly,
			online:              primary.online,
			availableNodes:      availNodes,
			onlineNodes:         onlineNodes,
			description:         primary.description,
			inputSchema:         primary.inputSchema,
		})
	}
	return routes
}

// ExportLocalCatalog returns the redacted local external MCP tool catalog safe for remote
// mesh mcp.catalog exposure. High-risk local execution servers (computer-use, node_repl, etc.)
// are excluded by default.
func (s *Server) ExportLocalCatalog(ctx context.Context) []RemoteMCPToolEntry {
	if !s.externalToolsAllowed() || s.aggregator == nil {
		return nil
	}
	entries := s.aggregator.ensureListed(ctx)
	out := make([]RemoteMCPToolEntry, 0, len(entries))
	for _, e := range entries {
		if isRemoteBlockedMCPServer(e.serverName) || isRemoteBlockedMCPServer(e.serverID) {
			continue
		}
		desc, _ := e.def["description"].(string)
		schema, _ := e.def["inputSchema"].(map[string]any)
		sh := e.schemaHash
		if sh == "" {
			sh = computeSchemaHash(schema)
		}
		nid := cmp.Or(strings.TrimSpace(e.sourceNode), s.localNodeID, localNodeIDDefault)
		out = append(out, RemoteMCPToolEntry{
			NodeID:              nid,
			SourceNode:          nid,
			ServerID:            cmp.Or(strings.TrimSpace(e.serverID), e.serverName),
			ServerName:          e.serverName,
			SourceHarness:       e.sourceHarness,
			IdentityID:          e.identityID,
			IdentityLabel:       e.identityLabel,
			HasExplicitIdentity: e.hasExplicitIdentity,
			Fingerprint:         e.fingerprint,
			TargetFingerprint:   e.targetFingerprint,
			EndpointKey:         e.endpointKey,
			CanonicalEndpoint:   e.canonicalEndpoint,
			SchemaHash:          sh,
			ToolName:            e.remoteName,
			Description:         desc,
			InputSchema:         schema,
			ReadOnly:            InferMCPToolReadOnly(e.def, e.remoteName),
			Online:              true,
		})
	}
	return out
}

// ExportLocalServerConfigs returns redacted server metadata discovered on the local host
// without launching child processes. High-risk servers and secrets are never included.
func ExportLocalServerConfigs(explicitPath, localNodeID string, allow, deny []string) []RemoteMCPToolEntry {
	servers, _, err := LoadHostMCPServers(explicitPath)
	if err != nil || len(servers) == 0 {
		return nil
	}
	policy := NewDefaultAllowAggregatorPolicy(allow, deny)
	if strings.TrimSpace(localNodeID) == "" {
		localNodeID = localDefaultNodeName()
	}
	out := make([]RemoteMCPToolEntry, 0, len(servers))
	for serverID, cfg := range servers {
		if isSelfMCPServer(serverID, cfg) {
			continue
		}
		srvName := cmp.Or(strings.TrimSpace(cfg.ServerName), serverID)
		allowed := policy.AllowsServerConfig(serverID, srvName, cfg.EndpointKey)
		out = append(out, RemoteMCPToolEntry{
			NodeID:              localNodeID,
			SourceNode:          cmp.Or(strings.TrimSpace(cfg.SourceNode), localNodeID),
			ServerID:            serverID,
			ServerName:          srvName,
			SourceHarness:       cfg.SourceHarness,
			IdentityID:          cfg.IdentityID,
			IdentityLabel:       cfg.IdentityLabel,
			HasExplicitIdentity: cfg.HasExplicitIdentity,
			Fingerprint:         cfg.Fingerprint,
			TargetFingerprint:   cfg.TargetFingerprint,
			EndpointKey:         cfg.EndpointKey,
			CanonicalEndpoint:   cfg.CanonicalEndpoint,
			ToolName:            "",
			Online:              allowed,
		})
	}
	slices.SortFunc(out, func(a, b RemoteMCPToolEntry) int {
		if c := cmp.Compare(a.ServerName, b.ServerName); c != 0 {
			return c
		}
		return cmp.Compare(a.ServerID, b.ServerID)
	})
	return out
}

func (s *Server) listFederatedTools(ctx context.Context) []federatedToolRoute {
	var local []externalToolEntry
	if s.aggregator != nil {
		local = s.aggregator.ensureListed(ctx)
	}
	var remote []RemoteMCPToolEntry
	if s.remoteMCP != nil {
		if cached, ok := s.catalogCache.getReadOnly(); ok {
			remote = cached
		} else if r, err := s.remoteMCP.ListRemoteTools(ctx); err == nil {
			remote = r
			s.catalogCache.Set(r)
		} else {
			s.catalogCache.SetError(defaultCatalogErrorCacheTTL)
		}
	}
	if len(local) == 0 && len(remote) == 0 {
		return nil
	}
	return resolveFederatedTools(local, remote, s.localNodeID)
}

func (s *Server) recordAndCheckCallChain(nonce string, hop int) (nextNonce string, nextHop int, err error) {
	if hop >= defaultMaxMCPHopCount {
		return "", 0, fmt.Errorf("recursive MCP call rejected: hop_count %d exceeded max %d", hop, defaultMaxMCPHopCount)
	}
	n := strings.TrimSpace(nonce)
	if n == "" {
		return generateCallNonce(), hop + 1, nil
	}
	if s.seenNonces != nil {
		if _, loaded := s.seenNonces.LoadOrStore(n, struct{}{}); loaded {
			return "", 0, fmt.Errorf("recursive MCP call rejected: duplicate call-chain nonce")
		}
	}
	return n, hop + 1, nil
}

func formatRemoteCallError(nodeID, target string, err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("%s: remote MCP call to node %q tool %q timed out; not auto-retried because idempotent=false", errCodeUnknownOutcome, nodeID, target)
	}
	return fmt.Sprintf("remote MCP call to node %q tool %q failed: %v", nodeID, target, err)
}

func (s *Server) callFederatedTool(ctx context.Context, target, targetNodeID, targetServerID, targetIdentityID string, idempotent bool, rawArgs json.RawMessage) (string, bool) {
	targetNodeID = strings.TrimSpace(targetNodeID)
	targetServerID = strings.TrimSpace(targetServerID)
	targetIdentityID = strings.TrimSpace(targetIdentityID)

	// Guard against recursive call-chain loops across wrappers/symlinks/A->B->A.
	nextNonce, nextHop, loopErr := s.recordAndCheckCallChain(s.callNonce, s.hopCount)
	if loopErr != nil {
		return loopErr.Error(), true
	}

	// Fast path: exact local aggregator route with no remote override.
	if targetNodeID == "" && targetIdentityID == "" && s.aggregator != nil && s.aggregator.HasTool(ctx, target) {
		return s.aggregator.CallToolWithChain(ctx, target, rawArgs, nextNonce, nextHop)
	}

	routes := s.listFederatedTools(ctx)
	var matched *federatedToolRoute
	for i := range routes {
		r := &routes[i]
		if targetIdentityID != "" && !strings.EqualFold(r.identityID, targetIdentityID) {
			continue
		}
		if targetServerID != "" && !strings.EqualFold(r.serverID, targetServerID) && !strings.EqualFold(r.serverName, targetServerID) {
			continue
		}
		if r.toolKey == target || (targetServerID != "" && r.remoteName == target) {
			matched = r
			break
		}
	}

	if matched == nil {
		if targetNodeID != "" && targetServerID != "" && s.remoteMCP != nil {
			if isRemoteBlockedMCPServer(targetServerID) {
				return fmt.Sprintf("remote MCP server %q is blocked from cross-node execution", targetServerID), true
			}
			remoteTool := target
			if isExternalToolName(target) {
				if idx := strings.LastIndex(target, "__"); idx >= 0 {
					remoteTool = target[idx+2:]
				}
			}
			out, isErr, err := s.remoteMCP.CallRemoteTool(ctx, RemoteMCPCallRequest{
				NodeID:     targetNodeID,
				ServerID:   targetServerID,
				IdentityID: targetIdentityID,
				ToolName:   remoteTool,
				Arguments:  rawArgs,
				Idempotent: idempotent,
				CallNonce:  nextNonce,
				HopCount:   nextHop,
			})
			if err != nil {
				return formatRemoteCallError(targetNodeID, target, err), true
			}
			return out, isErr
		}
		return fmt.Sprintf("unknown or disallowed external tool %q", target), true
	}

	// Explicit nodeId override.
	if targetNodeID != "" && !strings.EqualFold(targetNodeID, matched.nodeID) {
		if s.remoteMCP != nil {
			var remoteEntries []RemoteMCPToolEntry
			if cached, ok := s.catalogCache.getReadOnly(); ok {
				remoteEntries = cached
			} else {
				remoteEntries, _ = s.remoteMCP.ListRemoteTools(ctx)
			}
			for _, re := range remoteEntries {
				sameUpstream := (matched.fingerprint != "" && re.Fingerprint == matched.fingerprint) ||
					(matched.targetFingerprint != "" && re.TargetFingerprint == matched.targetFingerprint)
				if sameUpstream && re.ToolName == matched.remoteName && strings.EqualFold(re.NodeID, targetNodeID) {
					effectiveReadOnly := matched.readOnly || re.ReadOnly
					if !re.Online {
						if effectiveReadOnly {
							// Read-only MCP tool: automatically fail over to an online standby node.
							if out, isErr, handled := s.tryReadOnlyStandbyFallback(ctx, matched, targetNodeID, rawArgs, idempotent, nextNonce, nextHop, remoteEntries); handled {
								return out, isErr
							}
							return fmt.Sprintf("node %q is offline for read-only external tool %q; no online standby nodes available", targetNodeID, target), true
						}
						return formatWriteUnknownOutcomeError(targetNodeID, target, errors.New("target node is offline")), true
					}
					if isRemoteBlockedMCPServer(re.ServerName) || isRemoteBlockedMCPServer(re.ServerID) {
						return fmt.Sprintf("remote MCP server %q is blocked from cross-node execution", re.ServerName), true
					}
					out, isErr, err := s.remoteMCP.CallRemoteTool(ctx, RemoteMCPCallRequest{
						NodeID:     re.NodeID,
						ServerID:   re.ServerID,
						IdentityID: re.IdentityID,
						ToolName:   re.ToolName,
						Arguments:  rawArgs,
						Idempotent: idempotent,
						ReadOnly:   effectiveReadOnly,
						CallNonce:  nextNonce,
						HopCount:   nextHop,
					})
					if err != nil {
						if effectiveReadOnly && isOfflineOrTransportMCPError(err) {
							if fbOut, fbErr, handled := s.tryReadOnlyStandbyFallback(ctx, matched, re.NodeID, rawArgs, idempotent, nextNonce, nextHop, remoteEntries); handled {
								return fbOut, fbErr
							}
						}
						if !effectiveReadOnly && isOfflineOrTransportMCPError(err) {
							return formatWriteUnknownOutcomeError(re.NodeID, target, err), true
						}
						return formatRemoteCallError(re.NodeID, target, err), true
					}
					return out, isErr
				}
			}
		}
		return fmt.Sprintf("external tool %q is not available on node %q (available nodes: %s)", target, targetNodeID, strings.Join(matched.availableNodes, ", ")), true
	}

	if !matched.online {
		if matched.readOnly {
			var remoteEntries []RemoteMCPToolEntry
			if s.remoteMCP != nil {
				if cached, ok := s.catalogCache.getReadOnly(); ok {
					remoteEntries = cached
				} else {
					remoteEntries, _ = s.remoteMCP.ListRemoteTools(ctx)
				}
			}
			if out, isErr, handled := s.tryReadOnlyStandbyFallback(ctx, matched, matched.nodeID, rawArgs, idempotent, nextNonce, nextHop, remoteEntries); handled {
				return out, isErr
			}
			return fmt.Sprintf("node %q is offline for read-only external tool %q; no online standby nodes available", matched.nodeID, target), true
		}
		return formatWriteUnknownOutcomeError(matched.nodeID, target, errors.New("target node is offline")), true
	}

	if matched.isLocal {
		if s.aggregator == nil {
			return fmt.Sprintf("local external MCP aggregator unavailable for %q", target), true
		}
		localName := formatExternalToolName(matched.serverID, matched.remoteName)
		return s.aggregator.CallToolWithChain(ctx, localName, rawArgs, nextNonce, nextHop)
	}
	if s.remoteMCP == nil {
		return fmt.Sprintf("remote MCP provider unavailable for node %q tool %q", matched.nodeID, target), true
	}
	if isRemoteBlockedMCPServer(matched.serverName) || isRemoteBlockedMCPServer(matched.serverID) {
		return fmt.Sprintf("remote MCP server %q is blocked from cross-node execution", matched.serverName), true
	}
	out, isErr, err := s.remoteMCP.CallRemoteTool(ctx, RemoteMCPCallRequest{
		NodeID:     matched.nodeID,
		ServerID:   matched.serverID,
		IdentityID: matched.identityID,
		ToolName:   matched.remoteName,
		Arguments:  rawArgs,
		Idempotent: idempotent,
		ReadOnly:   matched.readOnly,
		CallNonce:  nextNonce,
		HopCount:   nextHop,
	})
	if err != nil {
		if matched.readOnly && isOfflineOrTransportMCPError(err) {
			var remoteEntries []RemoteMCPToolEntry
			if cached, ok := s.catalogCache.getReadOnly(); ok {
				remoteEntries = cached
			} else {
				remoteEntries, _ = s.remoteMCP.ListRemoteTools(ctx)
			}
			if fbOut, fbErr, handled := s.tryReadOnlyStandbyFallback(ctx, matched, matched.nodeID, rawArgs, idempotent, nextNonce, nextHop, remoteEntries); handled {
				return fbOut, fbErr
			}
		}
		if !matched.readOnly && isOfflineOrTransportMCPError(err) {
			return formatWriteUnknownOutcomeError(matched.nodeID, target, err), true
		}
		return formatRemoteCallError(matched.nodeID, target, err), true
	}
	return out, isErr
}

// tryReadOnlyStandbyFallback automatically routes a read-only external MCP tool
// to an online standby peer (or local aggregator) hosting the same upstream
// server/tool when the preferred/target node is offline.
func (s *Server) tryReadOnlyStandbyFallback(
	ctx context.Context,
	matched *federatedToolRoute,
	failedNodeID string,
	rawArgs json.RawMessage,
	idempotent bool,
	callNonce string,
	hopCount int,
	remoteEntries []RemoteMCPToolEntry,
) (string, bool, bool) {
	if matched == nil {
		return "", false, false
	}
	// Prefer local execution first if the local host also serves this upstream tool.
	if s.aggregator != nil && !strings.EqualFold(s.localNodeID, failedNodeID) {
		for _, le := range s.aggregator.ensureListed(ctx) {
			sameUpstream := (matched.fingerprint != "" && le.fingerprint == matched.fingerprint) ||
				(matched.targetFingerprint != "" && le.targetFingerprint == matched.targetFingerprint) ||
				(strings.EqualFold(le.serverName, matched.serverName) && strings.EqualFold(le.identityID, matched.identityID))
			if sameUpstream && le.remoteName == matched.remoteName {
				localName := formatExternalToolName(cmp.Or(strings.TrimSpace(le.serverID), le.serverName), le.remoteName)
				out, isErr := s.aggregator.CallToolWithChain(ctx, localName, rawArgs, callNonce, hopCount)
				return out, isErr, true
			}
		}
	}
	if s.remoteMCP == nil {
		return "", false, false
	}
	for _, re := range remoteEntries {
		if !re.Online || strings.EqualFold(re.NodeID, failedNodeID) {
			continue
		}
		sameUpstream := (matched.fingerprint != "" && re.Fingerprint == matched.fingerprint) ||
			(matched.targetFingerprint != "" && re.TargetFingerprint == matched.targetFingerprint)
		if !sameUpstream || re.ToolName != matched.remoteName {
			continue
		}
		if isRemoteBlockedMCPServer(re.ServerName) || isRemoteBlockedMCPServer(re.ServerID) {
			continue
		}
		out, isErr, err := s.remoteMCP.CallRemoteTool(ctx, RemoteMCPCallRequest{
			NodeID:     re.NodeID,
			ServerID:   re.ServerID,
			IdentityID: re.IdentityID,
			ToolName:   re.ToolName,
			Arguments:  rawArgs,
			Idempotent: idempotent,
			ReadOnly:   true,
			CallNonce:  callNonce,
			HopCount:   hopCount,
		})
		if err == nil {
			return out, isErr, true
		}
	}
	return "", false, false
}
