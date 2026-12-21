package mcp

import (
	"bot-hub/internal/config"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	externalToolPrefix         = "ext__"
	defaultUpstreamTimeout     = 30 * time.Second
	defaultUpstreamInitTimeout = 15 * time.Second
	maxUpstreamResponseBytes   = 8 * 1024 * 1024
	pebbleMCPExternalAllowEnv  = "PEBBLE_MCP_EXTERNAL_ALLOW"
	pebbleMCPExternalDenyEnv   = "PEBBLE_MCP_EXTERNAL_DENY"
	pebbleMCPHostConfigEnv     = "PEBBLE_MCP_HOST_CONFIG"
	pebbleMCPExternalEagerEnv  = "PEBBLE_MCP_EXTERNAL_EAGER"
)

// HostMCPServerConfig defines a single user-configured MCP tool server loaded
// strictly from the canonical host boundary inside `pebble mcp`.
//
// Architectural boundary: this gateway ONLY speaks MCP tool JSON-RPC
// (`initialize`, `tools/list`, `tools/call`). It never proxies, pools, extracts,
// or relays provider LLM traffic or provider OAuth tokens.
type HostMCPServerConfig struct {
	Command  string            `json:"command,omitempty"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Type     string            `json:"type,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
}

func (c HostMCPServerConfig) isStdio() bool {
	return strings.TrimSpace(c.Command) != ""
}

func (c HostMCPServerConfig) isHTTP() bool {
	return strings.TrimSpace(c.URL) != ""
}

// AggregatorPolicy enforces least-privilege allow/deny filtering for aggregated
// external MCP servers and tools. An empty Allow list denies all external tools
// by default. Deny rules always win over Allow rules.
type AggregatorPolicy struct {
	Allow    []string
	Deny     []string
	compiled *compiledAggregatorPolicy
}

type compiledAggregatorPolicy struct {
	denyAll        bool
	allowAll       bool
	denyServers    map[string]struct{}
	allowServers   map[string]struct{}
	denyTools      map[string]struct{}
	allowTools     map[string]struct{}
	denyExtTools   map[string]struct{}
	allowExtTools  map[string]struct{}
	hasDynamicDeny bool
	hasDynamicAllow bool
}

func isLowerIdentASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return s[0] != '_' && s[len(s)-1] != '_'
}

func compilePolicyPatterns(patterns []string) (all bool, servers, tools, extTools map[string]struct{}, hasDynamic bool) {
	if len(patterns) == 0 {
		return false, nil, nil, nil, false
	}
	for _, pat := range patterns {
		switch {
		case pat == "*":
			return true, nil, nil, nil, false
		case strings.HasSuffix(pat, ":*"):
			pfx := strings.TrimSuffix(pat, ":*")
			if isLowerIdentASCII(pfx) {
				if servers == nil {
					servers = make(map[string]struct{}, 4)
				}
				servers[pfx] = struct{}{}
			} else {
				hasDynamic = true
			}
		case strings.HasSuffix(pat, "__*"):
			pfx := strings.TrimSuffix(pat, "__*")
			pfx = strings.TrimPrefix(pfx, externalToolPrefix)
			if isLowerIdentASCII(pfx) {
				if servers == nil {
					servers = make(map[string]struct{}, 4)
				}
				servers[pfx] = struct{}{}
			} else {
				hasDynamic = true
			}
		case strings.HasPrefix(pat, externalToolPrefix):
			if extTools == nil {
				extTools = make(map[string]struct{}, 8)
			}
			extTools[pat] = struct{}{}
		case strings.ContainsRune(pat, ':'):
			idx := strings.IndexByte(pat, ':')
			srv, tool := pat[:idx], pat[idx+1:]
			if isLowerIdentASCII(srv) && isLowerIdentASCII(tool) {
				if tools == nil {
					tools = make(map[string]struct{}, 8)
				}
				tools[pat] = struct{}{}
			} else {
				hasDynamic = true
			}
		case strings.Contains(pat, "__"):
			idx := strings.Index(pat, "__")
			srv, tool := pat[:idx], pat[idx+2:]
			if isLowerIdentASCII(srv) && isLowerIdentASCII(tool) {
				if tools == nil {
					tools = make(map[string]struct{}, 8)
				}
				tools[srv+":"+tool] = struct{}{}
			} else {
				hasDynamic = true
			}
		default:
			if isLowerIdentASCII(pat) {
				if servers == nil {
					servers = make(map[string]struct{}, 4)
				}
				servers[pat] = struct{}{}
			} else {
				hasDynamic = true
			}
		}
	}
	return false, servers, tools, extTools, hasDynamic
}

func compileAggregatorPolicy(allow, deny []string) *compiledAggregatorPolicy {
	cp := &compiledAggregatorPolicy{}
	cp.denyAll, cp.denyServers, cp.denyTools, cp.denyExtTools, cp.hasDynamicDeny = compilePolicyPatterns(deny)
	cp.allowAll, cp.allowServers, cp.allowTools, cp.allowExtTools, cp.hasDynamicAllow = compilePolicyPatterns(allow)
	return cp
}

func parsePolicyList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func normalizePolicyPatterns(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		for _, part := range strings.Split(raw, ",") {
			p := strings.ToLower(strings.TrimSpace(part))
			if p == "" {
				continue
			}
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func NewAggregatorPolicy(allow, deny []string) AggregatorPolicy {
	normAllow := normalizePolicyPatterns(allow)
	normDeny := normalizePolicyPatterns(deny)
	return AggregatorPolicy{
		Allow:    normAllow,
		Deny:     normDeny,
		compiled: compileAggregatorPolicy(normAllow, normDeny),
	}
}

func (p AggregatorPolicy) HasRules() bool {
	return len(p.Allow) > 0
}

func sanitizeMCPIdent(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func formatExternalToolName(serverName, toolName string) string {
	return externalToolPrefix + sanitizeMCPIdent(serverName) + "__" + sanitizeMCPIdent(toolName)
}

func isExternalToolName(name string) bool {
	return strings.HasPrefix(name, externalToolPrefix)
}

func matchPolicyPattern(pattern, serverName, toolName string) bool {
	srv := strings.ToLower(strings.TrimSpace(serverName))
	srvSan := strings.ToLower(sanitizeMCPIdent(serverName))
	tool := strings.ToLower(strings.TrimSpace(toolName))
	ext := strings.ToLower(formatExternalToolName(serverName, toolName))

	if pattern == "*" {
		return true
	}
	if pattern == srv || pattern == srvSan {
		return true
	}
	if strings.HasSuffix(pattern, ":*") {
		prefix := strings.TrimSuffix(pattern, ":*")
		return prefix == srv || prefix == srvSan
	}
	if strings.HasSuffix(pattern, "__*") {
		prefix := strings.TrimSuffix(pattern, "__*")
		return prefix == srv || prefix == srvSan || prefix == externalToolPrefix+srvSan
	}
	if pattern == ext || pattern == srv+":"+tool || pattern == srv+"__"+tool || pattern == srvSan+"__"+tool {
		return true
	}
	return false
}

func (p AggregatorPolicy) AllowsServer(serverName string) bool {
	srv := strings.ToLower(strings.TrimSpace(serverName))
	if srv == "" || srv == config.MCPServerName || srv == config.LegacyMCPServerName {
		return false
	}
	if len(p.Allow) == 0 {
		return false
	}
	for _, pat := range p.Deny {
		if pat == "*" || pat == srv || pat == srv+":*" || pat == srv+"__*" || pat == externalToolPrefix+strings.ToLower(sanitizeMCPIdent(serverName))+"__*" {
			return false
		}
	}
	for _, pat := range p.Allow {
		if pat == "*" || pat == srv || strings.HasPrefix(pat, srv+":") || strings.HasPrefix(pat, srv+"__") || strings.HasPrefix(pat, externalToolPrefix+strings.ToLower(sanitizeMCPIdent(serverName))+"__") {
			return true
		}
	}
	return false
}

func (p AggregatorPolicy) AllowsTool(serverName, toolName string) bool {
	if len(p.Allow) == 0 {
		return false
	}
	if cp := p.compiled; cp != nil && isLowerIdentASCII(serverName) && isLowerIdentASCII(toolName) {
		if serverName == config.MCPServerName || serverName == config.LegacyMCPServerName {
			return false
		}
		if cp.denyAll {
			return false
		}
		if cp.denyServers != nil {
			if _, ok := cp.denyServers[serverName]; ok {
				return false
			}
		}
		var pairBuf [128]byte
		var pair string
		if len(serverName)+1+len(toolName) <= len(pairBuf) {
			n := copy(pairBuf[:], serverName)
			pairBuf[n] = ':'
			n += 1 + copy(pairBuf[n+1:], toolName)
			pair = string(pairBuf[:n])
		} else {
			pair = serverName + ":" + toolName
		}
		if cp.denyTools != nil {
			if _, ok := cp.denyTools[pair]; ok {
				return false
			}
		}
		var ext string
		if cp.denyExtTools != nil || cp.allowExtTools != nil {
			ext = externalToolPrefix + serverName + "__" + toolName
			if cp.denyExtTools != nil {
				if _, ok := cp.denyExtTools[ext]; ok {
					return false
				}
			}
		}
		if cp.hasDynamicDeny {
			for _, pat := range p.Deny {
				if matchPolicyPattern(pat, serverName, toolName) {
					return false
				}
			}
		}
		if cp.allowAll {
			return true
		}
		if cp.allowServers != nil {
			if _, ok := cp.allowServers[serverName]; ok {
				return true
			}
		}
		if cp.allowTools != nil {
			if _, ok := cp.allowTools[pair]; ok {
				return true
			}
		}
		if cp.allowExtTools != nil {
			if _, ok := cp.allowExtTools[ext]; ok {
				return true
			}
		}
		if cp.hasDynamicAllow {
			for _, pat := range p.Allow {
				if matchPolicyPattern(pat, serverName, toolName) {
					return true
				}
			}
		}
		return false
	}
	srv := strings.ToLower(strings.TrimSpace(serverName))
	if srv == "" || srv == config.MCPServerName || srv == config.LegacyMCPServerName {
		return false
	}
	for _, pat := range p.Deny {
		if matchPolicyPattern(pat, serverName, toolName) {
			return false
		}
	}
	for _, pat := range p.Allow {
		if matchPolicyPattern(pat, serverName, toolName) {
			return true
		}
	}
	return false
}

// canonicalHostMCPConfigPaths returns the ordered canonical host paths to check
// when no explicit path is specified. It intentionally does NOT scan unrelated
// vendor credential stores or copy configs into per-harness temp dirs.
func canonicalHostMCPConfigPaths() []string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".config", "pebble", "mcp_servers.json"),
		filepath.Join(home, ".gemini", "config", "mcp_config.json"),
	}
}

func LoadHostMCPServers(explicitPath string) (map[string]HostMCPServerConfig, string, error) {
	candidates := canonicalHostMCPConfigPaths()
	if p := strings.TrimSpace(explicitPath); p != "" {
		candidates = []string{p}
	}
	for _, path := range candidates {
		raw, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && strings.TrimSpace(explicitPath) == "" {
				continue
			}
			return nil, path, err
		}
		servers, err := parseHostMCPConfigJSON(raw)
		if err != nil {
			return nil, path, fmt.Errorf("parse host MCP config %s: %w", path, err)
		}
		return servers, path, nil
	}
	return nil, "", nil
}

func parseHostMCPConfigJSON(raw []byte) (map[string]HostMCPServerConfig, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var doc struct {
		MCPServers map[string]struct {
			Command   string            `json:"command"`
			Args      []string          `json:"args"`
			Env       map[string]string `json:"env"`
			URL       string            `json:"url"`
			ServerURL string            `json:"serverUrl"`
			Headers   map[string]string `json:"headers"`
			Type      string            `json:"type"`
			Disabled  bool              `json:"disabled"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if len(doc.MCPServers) == 0 {
		return nil, nil
	}
	out := make(map[string]HostMCPServerConfig, len(doc.MCPServers))
	for name, entry := range doc.MCPServers {
		cleanName := strings.TrimSpace(name)
		if cleanName == "" || entry.Disabled {
			continue
		}
		low := strings.ToLower(cleanName)
		if low == config.MCPServerName || low == config.LegacyMCPServerName {
			continue
		}
		u := strings.TrimSpace(entry.URL)
		if u == "" {
			u = strings.TrimSpace(entry.ServerURL)
		}
		cfg := HostMCPServerConfig{
			Command:  strings.TrimSpace(entry.Command),
			Args:     entry.Args,
			Env:      entry.Env,
			URL:      u,
			Headers:  entry.Headers,
			Type:     strings.TrimSpace(entry.Type),
			Disabled: entry.Disabled,
		}
		if !cfg.isStdio() && !cfg.isHTTP() {
			continue
		}
		out[cleanName] = cfg
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// Aggregator multiplexes permitted user-configured host MCP tool servers behind
// the single `pebble mcp` stdio gateway. Each upstream server runs lazily with
// isolated errors so one broken server never disrupts Pebble core tools or siblings.
type Aggregator struct {
	servers map[string]HostMCPServerConfig
	policy  AggregatorPolicy
	timeout time.Duration

	listMu  sync.Mutex
	mu      sync.Mutex
	clients map[string]upstreamMCPClient
	routes  map[string]externalToolRoute
	cached  []externalToolEntry
	listed  bool
	closed  bool
}

type externalToolRoute struct {
	serverName string
	remoteName string
}

type externalToolEntry struct {
	namespacedName string
	serverName     string
	remoteName     string
	def            map[string]any
}

type upstreamMCPClient interface {
	ListTools(ctx context.Context) ([]map[string]any, error)
	CallTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, error)
	Close() error
}

func NewAggregator(servers map[string]HostMCPServerConfig, policy AggregatorPolicy) *Aggregator {
	filtered := make(map[string]HostMCPServerConfig)
	for name, cfg := range servers {
		if !policy.AllowsServer(name) {
			continue
		}
		if !cfg.isStdio() && !cfg.isHTTP() {
			continue
		}
		filtered[name] = cfg
	}
	if len(filtered) == 0 {
		return nil
	}
	return &Aggregator{
		servers: filtered,
		policy:  policy,
		timeout: defaultUpstreamTimeout,
		clients: make(map[string]upstreamMCPClient, len(filtered)),
		routes:  make(map[string]externalToolRoute),
	}
}

func (a *Aggregator) ServerNames() []string {
	if a == nil {
		return nil
	}
	names := make([]string, 0, len(a.servers))
	for n := range a.servers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (a *Aggregator) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	clients := make([]upstreamMCPClient, 0, len(a.clients))
	for _, c := range a.clients {
		clients = append(clients, c)
	}
	a.clients = make(map[string]upstreamMCPClient)
	a.mu.Unlock()

	if len(clients) <= 1 {
		for _, c := range clients {
			if err := c.Close(); err != nil {
				return err
			}
		}
		return nil
	}
	errs := make([]error, len(clients))
	var wg sync.WaitGroup
	for i, c := range clients {
		wg.Add(1)
		go func(idx int, client upstreamMCPClient) {
			defer wg.Done()
			errs[idx] = client.Close()
		}(i, c)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *Aggregator) getOrConnect(ctx context.Context, serverName string) (upstreamMCPClient, error) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil, errors.New("mcp aggregator is closed")
	}
	if c, ok := a.clients[serverName]; ok {
		a.mu.Unlock()
		return c, nil
	}
	cfg, ok := a.servers[serverName]
	a.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("external MCP server %q is not configured or not allowed", serverName)
	}

	initCtx, cancel := context.WithTimeout(ctx, defaultUpstreamInitTimeout)
	defer cancel()

	var (
		client upstreamMCPClient
		err    error
	)
	if cfg.isStdio() {
		client, err = newStdioUpstreamClient(initCtx, serverName, cfg)
	} else {
		client, err = newHTTPUpstreamClient(initCtx, serverName, cfg)
	}
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		_ = client.Close()
		return nil, errors.New("mcp aggregator is closed")
	}
	if existing, ok := a.clients[serverName]; ok {
		a.mu.Unlock()
		_ = client.Close()
		return existing, nil
	}
	a.clients[serverName] = client
	a.mu.Unlock()
	return client, nil
}

func (a *Aggregator) evictClient(serverName string, target upstreamMCPClient) {
	a.mu.Lock()
	if cur, ok := a.clients[serverName]; ok && cur == target {
		delete(a.clients, serverName)
	}
	a.mu.Unlock()
	_ = target.Close()
}

func (a *Aggregator) ensureListed(ctx context.Context) []externalToolEntry {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	if a.listed {
		out := slices.Clone(a.cached)
		a.mu.Unlock()
		return out
	}
	a.mu.Unlock()

	a.listMu.Lock()
	defer a.listMu.Unlock()

	a.mu.Lock()
	if a.listed || a.closed {
		out := slices.Clone(a.cached)
		a.mu.Unlock()
		return out
	}
	a.mu.Unlock()

	names := a.ServerNames()
	perServer := make([][]externalToolEntry, len(names))
	var wg sync.WaitGroup
	for i, srv := range names {
		wg.Add(1)
		go func(idx int, serverName string) {
			defer wg.Done()
			listCtx, cancel := context.WithTimeout(ctx, a.timeout)
			defer cancel()
			client, err := a.getOrConnect(listCtx, serverName)
			if err != nil {
				return
			}
			tools, err := client.ListTools(listCtx)
			if err != nil {
				a.evictClient(serverName, client)
				return
			}
			var found []externalToolEntry
			for _, t := range tools {
				remoteName, _ := t["name"].(string)
				remoteName = strings.TrimSpace(remoteName)
				if remoteName == "" || !a.policy.AllowsTool(serverName, remoteName) {
					continue
				}
				nsName := formatExternalToolName(serverName, remoteName)
				def := make(map[string]any, len(t)+1)
				for k, v := range t {
					def[k] = v
				}
				def["name"] = nsName
				if desc, ok := def["description"].(string); ok && strings.TrimSpace(desc) != "" {
					def["description"] = "[" + serverName + "] " + desc
				} else {
					def["description"] = "[" + serverName + "] external MCP tool " + remoteName
				}
				found = append(found, externalToolEntry{
					namespacedName: nsName,
					serverName:     serverName,
					remoteName:     remoteName,
					def:            def,
				})
			}
			perServer[idx] = found
		}(i, srv)
	}
	wg.Wait()

	var entries []externalToolEntry
	routes := make(map[string]externalToolRoute)
	for _, list := range perServer {
		for _, e := range list {
			routes[e.namespacedName] = externalToolRoute{serverName: e.serverName, remoteName: e.remoteName}
			entries = append(entries, e)
		}
	}
	slices.SortFunc(entries, func(x, y externalToolEntry) int {
		return cmp.Compare(x.namespacedName, y.namespacedName)
	})

	a.mu.Lock()
	a.routes = routes
	a.cached = entries
	a.listed = true
	out := slices.Clone(a.cached)
	a.mu.Unlock()
	return out
}

func (a *Aggregator) ListTools(ctx context.Context) []map[string]any {
	entries := a.ensureListed(ctx)
	if len(entries) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.def)
	}
	return out
}

func (a *Aggregator) HasTool(ctx context.Context, name string) bool {
	if a == nil || !isExternalToolName(name) {
		return false
	}
	a.mu.Lock()
	_, ok := a.routes[name]
	listed := a.listed
	a.mu.Unlock()
	if ok {
		return true
	}
	if !listed {
		_ = a.ensureListed(ctx)
		a.mu.Lock()
		_, ok = a.routes[name]
		a.mu.Unlock()
	}
	return ok
}

func (a *Aggregator) CallTool(ctx context.Context, namespacedName string, rawArgs json.RawMessage) (string, bool) {
	if a == nil {
		return "no external MCP servers are configured or permitted", true
	}
	a.mu.Lock()
	route, ok := a.routes[namespacedName]
	listed := a.listed
	a.mu.Unlock()
	if !ok && !listed {
		_ = a.ensureListed(ctx)
		a.mu.Lock()
		route, ok = a.routes[namespacedName]
		a.mu.Unlock()
	}
	if !ok {
		return fmt.Sprintf("unknown or disallowed external tool %q", namespacedName), true
	}
	if !a.policy.AllowsTool(route.serverName, route.remoteName) {
		return fmt.Sprintf("external tool %q is denied by policy", namespacedName), true
	}

	callCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	client, err := a.getOrConnect(callCtx, route.serverName)
	if err != nil {
		return fmt.Sprintf("external MCP server %q unavailable: %v", route.serverName, err), true
	}
	text, isErr, err := client.CallTool(callCtx, route.remoteName, rawArgs)
	if err != nil {
		a.evictClient(route.serverName, client)
		return fmt.Sprintf("external MCP server %q call failed: %v", route.serverName, err), true
	}
	return text, isErr
}

// --- Upstream stdio MCP client ---

type stdioUpstreamClient struct {
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	reader *bufio.Reader
	mu     sync.Mutex
	nextID atomic.Int64
	closed bool
}

var strippedUpstreamEnvKeys = map[string]struct{}{
	"PEBBLE_API_TOKEN":      {},
	"BOT_HUB_API_TOKEN":     {},
	"PEBBLE_API_TOKEN_FILE": {},
}

func buildUpstreamEnv(extra map[string]string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, strip := strippedUpstreamEnvKeys[k]; strip {
			continue
		}
		if _, overridden := extra[k]; overridden {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range extra {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if _, strip := strippedUpstreamEnvKeys[k]; strip {
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

func newStdioUpstreamClient(ctx context.Context, name string, cfg HostMCPServerConfig) (*stdioUpstreamClient, error) {
	cmd := exec.Command(cfg.Command, cfg.Args...)
	cmd.Env = buildUpstreamEnv(cfg.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe for %q: %w", name, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("stdout pipe for %q: %w", name, err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start %q: %w", name, err)
	}
	c := &stdioUpstreamClient{
		name:   name,
		cmd:    cmd,
		stdin:  stdin,
		reader: bufio.NewReaderSize(stdout, 64*1024),
	}
	if _, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "pebble-mcp-aggregator", "version": "1.0.0"},
	}); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("initialize %q: %w", name, err)
	}
	_ = c.notify("notifications/initialized")
	return c, nil
}

func (c *stdioUpstreamClient) notify(method string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("upstream closed")
	}
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	_, err = c.stdin.Write(raw)
	return err
}

func (c *stdioUpstreamClient) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')

	type result struct {
		raw json.RawMessage
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			ch <- result{err: errors.New("upstream closed")}
			return
		}
		if _, err := c.stdin.Write(payload); err != nil {
			ch <- result{err: err}
			return
		}
		for {
			line, err := readRPCFrame(c.reader, maxUpstreamResponseBytes)
			if err != nil {
				ch <- result{err: err}
				return
			}
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var resp struct {
				ID     json.RawMessage `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *rpcError       `json:"error"`
			}
			if err := json.Unmarshal(line, &resp); err != nil {
				continue
			}
			if len(bytes.TrimSpace(resp.ID)) == 0 {
				// Ignore server-initiated notifications.
				continue
			}
			var gotID int64
			if json.Unmarshal(resp.ID, &gotID) != nil || gotID != id {
				continue
			}
			if resp.Error != nil {
				ch <- result{err: fmt.Errorf("rpc error %d: %s", resp.Error.Code, resp.Error.Message)}
				return
			}
			ch <- result{raw: resp.Result}
			return
		}
	}()

	select {
	case res := <-ch:
		return res.raw, res.err
	case <-ctx.Done():
		_ = c.Close()
		return nil, ctx.Err()
	}
}

func (c *stdioUpstreamClient) ListTools(ctx context.Context) ([]map[string]any, error) {
	raw, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

func (c *stdioUpstreamClient) CallTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, error) {
	args := rawArgs
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	raw, err := c.rpc(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", true, err
	}
	text, isErr := extractToolCallResult(raw)
	return text, isErr, nil
}

func (c *stdioUpstreamClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	_ = c.stdin.Close()
	c.mu.Unlock()
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
	return nil
}

// --- Upstream Streamable HTTP MCP client ---

type httpUpstreamClient struct {
	name      string
	url       string
	headers   map[string]string
	sessionID string
	client    *http.Client
	nextID    atomic.Int64
	mu        sync.Mutex
}

func newHTTPUpstreamClient(ctx context.Context, name string, cfg HostMCPServerConfig) (*httpUpstreamClient, error) {
	c := &httpUpstreamClient{
		name:    name,
		url:     cfg.URL,
		headers: cfg.Headers,
		client:  &http.Client{Timeout: defaultUpstreamTimeout},
	}
	if _, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "pebble-mcp-aggregator", "version": "1.0.0"},
	}); err != nil {
		return nil, fmt.Errorf("initialize %q: %w", name, err)
	}
	return c, nil
}

func (c *httpUpstreamClient) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range c.headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	c.mu.Lock()
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	c.mu.Unlock()

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	jsonBody := extractJSONFromHTTPBody(raw, resp.Header.Get("Content-Type"))
	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(jsonBody, &rpcResp); err != nil {
		return nil, fmt.Errorf("invalid upstream JSON response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

func extractJSONFromHTTPBody(raw []byte, contentType string) []byte {
	trimmed := bytes.TrimSpace(raw)
	if !strings.Contains(strings.ToLower(contentType), "text/event-stream") && !bytes.HasPrefix(trimmed, []byte("data:")) && !bytes.HasPrefix(trimmed, []byte("event:")) {
		return trimmed
	}
	var lastData []byte
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		l := bytes.TrimSpace(line)
		if after, ok := bytes.CutPrefix(l, []byte("data:")); ok {
			d := bytes.TrimSpace(after)
			if len(d) > 0 && d[0] == '{' {
				lastData = d
			}
		}
	}
	if len(lastData) > 0 {
		return lastData
	}
	return trimmed
}

func (c *httpUpstreamClient) ListTools(ctx context.Context) ([]map[string]any, error) {
	raw, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

func (c *httpUpstreamClient) CallTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, error) {
	args := rawArgs
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	raw, err := c.rpc(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", true, err
	}
	text, isErr := extractToolCallResult(raw)
	return text, isErr, nil
}

func (c *httpUpstreamClient) Close() error {
	return nil
}

func extractToolCallResult(raw json.RawMessage) (string, bool) {
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return string(raw), false
	}
	if len(res.Content) == 0 {
		return string(raw), res.IsError
	}
	if len(res.Content) == 1 && res.Content[0].Type == "text" {
		return res.Content[0].Text, res.IsError
	}
	var parts []string
	for _, c := range res.Content {
		if c.Type == "text" {
			parts = append(parts, c.Text)
		} else {
			parts = append(parts, fmt.Sprintf("[%s]", c.Type))
		}
	}
	return strings.Join(parts, "\n"), res.IsError
}
