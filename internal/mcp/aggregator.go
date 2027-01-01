package mcp

import (
	"bot-hub/internal/config"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	externalToolPrefix          = "ext__"
	defaultUpstreamTimeout      = 30 * time.Second
	defaultUpstreamInitTimeout  = 15 * time.Second
	maxUpstreamResponseBytes    = 8 * 1024 * 1024
	maxExternalDescRunes        = 280
	pebbleMCPExternalAllowEnv   = "PEBBLE_MCP_EXTERNAL_ALLOW"
	pebbleMCPExternalDenyEnv    = "PEBBLE_MCP_EXTERNAL_DENY"
	pebbleMCPExternalStrictEnv  = "PEBBLE_MCP_EXTERNAL_STRICT"
	pebbleMCPHostConfigEnv      = "PEBBLE_MCP_HOST_CONFIG"
	pebbleMCPExternalEagerEnv   = "PEBBLE_MCP_EXTERNAL_EAGER"
)

// HostMCPServerConfig defines a single user-configured MCP tool server loaded
// strictly from canonical host config sources inside `pebble mcp`.
//
// Architectural boundary: this gateway ONLY speaks MCP tool JSON-RPC
// (`initialize`, `tools/list`, `tools/call`). It never reads provider OAuth
// credential files and never relays provider LLM traffic or OAuth tokens.
type HostMCPServerConfig struct {
	Command             string            `json:"command,omitempty"`
	Args                []string          `json:"args,omitempty"`
	Env                 map[string]string `json:"env,omitempty"`
	URL                 string            `json:"url,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	Type                string            `json:"type,omitempty"`
	Disabled            bool              `json:"disabled,omitempty"`
	ServerID            string            `json:"serverId,omitempty"`
	ServerName          string            `json:"serverName,omitempty"`
	SourceHarness       string            `json:"sourceHarness,omitempty"`
	SourceNode          string            `json:"sourceNode,omitempty"`
	IdentityID          string            `json:"identityId,omitempty"`
	IdentityLabel       string            `json:"identityLabel,omitempty"`
	HasExplicitIdentity bool              `json:"hasExplicitIdentity,omitempty"`
	Fingerprint         string            `json:"fingerprint,omitempty"`
	TargetFingerprint   string            `json:"targetFingerprint,omitempty"`
	EndpointKey         string            `json:"endpointKey,omitempty"`
	CanonicalEndpoint   string            `json:"canonicalEndpoint,omitempty"`
}

func (c HostMCPServerConfig) isStdio() bool {
	return strings.TrimSpace(c.Command) != ""
}

func (c HostMCPServerConfig) isHTTP() bool {
	return strings.TrimSpace(c.URL) != ""
}

// AggregatorPolicy enforces allow/deny filtering for aggregated external MCP
// servers and tools. Deny rules always win over Allow rules.
// The canonical default is NewDefaultAllowAggregatorPolicy (DefaultAllow: true
// when allow is empty, allowing discovered non-self external MCP servers unless
// blocked by Deny). Note that passing any non-empty allow list flips
// DefaultAllow to false (allowlist mode). For strict least-privilege mode where
// an empty Allow list denies all external tools, use NewStrictDenyAggregatorPolicy.
type AggregatorPolicy struct {
	Allow        []string
	Deny         []string
	DefaultAllow bool
	compiled     *compiledAggregatorPolicy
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

func isMCPEndpointKey(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if !strings.HasPrefix(low, "http:") && !strings.HasPrefix(low, "stdio:") {
		return false
	}
	idx := strings.IndexByte(low, ':')
	rest := low[idx+1:]
	if len(rest) < 8 || len(rest) > 64 {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func compilePolicyPatterns(patterns []string) (all bool, servers, tools, extTools map[string]struct{}, hasDynamic bool) {
	if len(patterns) == 0 {
		return false, nil, nil, nil, false
	}
	for _, pat := range patterns {
		switch {
		case pat == "*":
			return true, nil, nil, nil, false
		case isMCPEndpointKey(pat):
			if servers == nil {
				servers = make(map[string]struct{}, 4)
			}
			servers[pat] = struct{}{}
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

// NewStrictDenyAggregatorPolicy creates a strict least-privilege policy where
// an empty allow list denies all external MCP servers and tools.
// Prefer NewDefaultAllowAggregatorPolicy as the canonical default unless
// explicit strict allow-only mode (e.g., PEBBLE_MCP_EXTERNAL_STRICT=1) is required.
func NewStrictDenyAggregatorPolicy(allow, deny []string) AggregatorPolicy {
	normAllow := normalizePolicyPatterns(allow)
	normDeny := normalizePolicyPatterns(deny)
	return AggregatorPolicy{
		Allow:        normAllow,
		Deny:         normDeny,
		DefaultAllow: false,
		compiled:     compileAggregatorPolicy(normAllow, normDeny),
	}
}

// NewDefaultAllowAggregatorPolicy is the canonical default policy constructor:
// discovered non-self external MCP servers are allowed by default when allow is
// empty, while deny rules always win.
// Warning: passing any non-empty allow list flips DefaultAllow to false
// (strict allowlist mode).
func NewDefaultAllowAggregatorPolicy(allow, deny []string) AggregatorPolicy {
	normAllow := normalizePolicyPatterns(allow)
	normDeny := normalizePolicyPatterns(deny)
	return AggregatorPolicy{
		Allow:        normAllow,
		Deny:         normDeny,
		DefaultAllow: len(normAllow) == 0,
		compiled:     compileAggregatorPolicy(normAllow, normDeny),
	}
}

func (p AggregatorPolicy) HasRules() bool {
	return p.DefaultAllow || len(p.Allow) > 0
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

func isSelfServerName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	switch low {
	case "", config.MCPServerName, config.LegacyMCPServerName, "pebble-bot", "pebble_mcp", "bot_hub":
		return true
	}
	return false
}

func isSelfMCPServer(name string, cfg HostMCPServerConfig) bool {
	if isSelfServerName(name) || (cfg.ServerName != "" && isSelfServerName(cfg.ServerName)) {
		return true
	}
	cmd := strings.TrimSpace(cfg.Command)
	if cmd == "" {
		return false
	}
	checkBase := func(p string) bool {
		base := strings.ToLower(filepath.Base(p))
		return base == config.MCPServerName || base == config.MCPServerName+".exe" ||
			base == config.LegacyMCPServerName || base == config.LegacyMCPServerName+".exe" ||
			base == "pebble-bot" || base == "pebble-bot.exe"
	}
	isSelfBin := checkBase(cmd)
	if !isSelfBin {
		if resolved, err := filepath.EvalSymlinks(cmd); err == nil {
			isSelfBin = checkBase(resolved)
		}
	}
	if !isSelfBin {
		return false
	}
	for _, a := range cfg.Args {
		al := strings.ToLower(strings.TrimSpace(a))
		if al == "mcp" || al == "mcp-server" {
			return true
		}
	}
	return false
}

func (p AggregatorPolicy) AllowsServer(serverName string) bool {
	srv := strings.ToLower(strings.TrimSpace(serverName))
	if isSelfServerName(srv) {
		return false
	}
	if !p.DefaultAllow && len(p.Allow) == 0 {
		return false
	}
	for _, pat := range p.Deny {
		if pat == "*" || pat == srv || pat == srv+":*" || pat == srv+"__*" || pat == externalToolPrefix+strings.ToLower(sanitizeMCPIdent(serverName))+"__*" {
			return false
		}
	}
	if p.DefaultAllow && len(p.Allow) == 0 {
		return true
	}
	for _, pat := range p.Allow {
		if pat == "*" || pat == srv || strings.HasPrefix(pat, srv+":") || strings.HasPrefix(pat, srv+"__") || strings.HasPrefix(pat, externalToolPrefix+strings.ToLower(sanitizeMCPIdent(serverName))+"__") {
			return true
		}
	}
	return false
}

// AllowsServerConfig checks allow/deny rules across all canonical identifiers of a
// server (serverID, serverName, and endpointKey). Any deny match wins globally.
func (p AggregatorPolicy) AllowsServerConfig(serverID, serverName, endpointKey string) bool {
	var idBuf [3]string
	idLen := 0
	for i := 0; i < 3; i++ {
		var raw string
		switch i {
		case 0:
			raw = serverID
		case 1:
			raw = serverName
		default:
			raw = endpointKey
		}
		clean := strings.ToLower(strings.TrimSpace(raw))
		if clean == "" {
			continue
		}
		if isSelfServerName(clean) {
			return false
		}
		dup := false
		for j := 0; j < idLen; j++ {
			if idBuf[j] == clean {
				dup = true
				break
			}
		}
		if !dup {
			idBuf[idLen] = clean
			idLen++
		}
	}
	if idLen == 0 {
		return false
	}
	ids := idBuf[:idLen]
	if !p.DefaultAllow && len(p.Allow) == 0 {
		return false
	}
	if cp := p.compiled; cp != nil && p.DefaultAllow && len(p.Allow) == 0 && !cp.hasDynamicDeny {
		if cp.denyAll {
			return false
		}
		if cp.denyServers != nil {
			for _, id := range ids {
				if _, ok := cp.denyServers[id]; ok {
					return false
				}
				if !isLowerIdentASCII(id) && !isMCPEndpointKey(id) {
					san := strings.ToLower(sanitizeMCPIdent(id))
					if _, ok := cp.denyServers[san]; ok {
						return false
					}
				}
			}
		}
		return true
	}
	for _, id := range ids {
		san := id
		if !isLowerIdentASCII(id) {
			san = strings.ToLower(sanitizeMCPIdent(id))
		}
		for _, pat := range p.Deny {
			if pat == "*" || pat == id || pat == id+":*" || pat == id+"__*" || pat == externalToolPrefix+san+"__*" {
				return false
			}
		}
	}
	if p.DefaultAllow && len(p.Allow) == 0 {
		return true
	}
	for _, id := range ids {
		san := id
		if !isLowerIdentASCII(id) {
			san = strings.ToLower(sanitizeMCPIdent(id))
		}
		for _, pat := range p.Allow {
			if pat == "*" || pat == id || strings.HasPrefix(pat, id+":") || strings.HasPrefix(pat, id+"__") || strings.HasPrefix(pat, externalToolPrefix+san+"__") {
				return true
			}
		}
	}
	return false
}

func (p AggregatorPolicy) AllowsTool(serverName, toolName string) bool {
	if !p.DefaultAllow && len(p.Allow) == 0 {
		return false
	}
	if cp := p.compiled; cp != nil && isLowerIdentASCII(serverName) && isLowerIdentASCII(toolName) {
		if isSelfServerName(serverName) {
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
		if p.DefaultAllow && len(p.Allow) == 0 {
			return true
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
	if isSelfServerName(srv) {
		return false
	}
	for _, pat := range p.Deny {
		if matchPolicyPattern(pat, serverName, toolName) {
			return false
		}
	}
	if p.DefaultAllow && len(p.Allow) == 0 {
		return true
	}
	for _, pat := range p.Allow {
		if matchPolicyPattern(pat, serverName, toolName) {
			return true
		}
	}
	return false
}

type hostMCPSource struct {
	path    string
	harness string
}

// canonicalHostMCPConfigSources returns the ordered canonical host MCP config
// sources. It strictly NEVER reads Claude/Pi OAuth credential files.
func canonicalHostMCPConfigSources() []hostMCPSource {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil
	}
	return []hostMCPSource{
		{path: filepath.Join(home, ".config", "pebble", "mcp_servers.json"), harness: "pebble"},
		{path: filepath.Join(home, ".gemini", "config", "mcp_config.json"), harness: "gemini"},
		{path: filepath.Join(home, ".claude.json"), harness: "claude"},
		{path: filepath.Join(home, ".codex", "config.toml"), harness: "codex"},
		{path: filepath.Join(home, ".config", "opencode", "opencode.json"), harness: "opencode"},
		{path: filepath.Join(home, ".config", "opencode", "opencode.jsonc"), harness: "opencode"},
	}
}

func isVolatileEnvKey(k string) bool {
	u := strings.ToUpper(strings.TrimSpace(k))
	switch u {
	case "PATH", "HOME", "TMPDIR", "TMP", "TEMP", "PWD", "OLDPWD", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "TERM", "COLORTERM", "NODE_PATH", "PYTHONPATH":
		return true
	}
	return strings.HasPrefix(u, "XDG_") || strings.HasPrefix(u, "LC_") || strings.HasPrefix(u, "PEBBLE_") || strings.HasPrefix(u, "BOT_HUB_")
}

func isSafeIdentityEnvKey(k string) bool {
	u := strings.ToUpper(strings.TrimSpace(k))
	switch u {
	case "PROFILE", "ACCOUNT", "ACCOUNT_ID", "ORG", "ORG_ID", "WORKSPACE", "WORKSPACE_ID", "TENANT", "TENANT_ID", "REGION", "MCP_PROFILE", "MCP_IDENTITY":
		return true
	}
	return false
}

func looksLikeSecretValue(v string) bool {
	lv := strings.ToLower(strings.TrimSpace(v))
	if len(lv) > 48 || strings.ContainsAny(lv, " \t\r\n") {
		return true
	}
	for _, pfx := range []string{"sk-", "ghp_", "gho_", "glpat-", "xox", "bearer ", "pbl_s_", "aiza", "eyj"} {
		if strings.HasPrefix(lv, pfx) {
			return true
		}
	}
	return false
}

func isKnownHarnessPathSlug(seg, sourceHarness string) bool {
	s := strings.ToLower(strings.TrimSpace(seg))
	if s == "" {
		return false
	}
	if sh := strings.ToLower(strings.TrimSpace(sourceHarness)); sh != "" && s == sh {
		return true
	}
	switch s {
	case "agy", "gemini", "claude", "codex", "opencode", "pi", "grok", "dsh", "codebuddy", "qoder", "trae", "pebble", "cursor", "windsurf", "vscode", "cline":
		return true
	}
	return false
}

func isSecretQueryParam(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	switch lk {
	case "token", "access_token", "api_key", "apikey", "key", "secret", "sig", "signature", "auth", "authorization", "password", "pass":
		return true
	}
	return strings.Contains(lk, "token") || strings.Contains(lk, "secret") || strings.Contains(lk, "apikey") || strings.Contains(lk, "api_key")
}

func normalizeMCPHTTPURL(rawURL, sourceHarness string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return strings.ToLower(trimmed)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	port := strings.TrimSpace(u.Port())
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if port != "" {
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			hostPort = "[" + host + "]:" + port
		} else {
			hostPort = host + ":" + port
		}
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	if cleanPath != "" {
		segs := strings.Split(strings.TrimPrefix(cleanPath, "/"), "/")
		if len(segs) >= 2 && isKnownHarnessPathSlug(segs[len(segs)-1], sourceHarness) {
			cleanPath = "/" + strings.Join(segs[:len(segs)-1], "/")
		}
	}
	var queryPart string
	if rawQ := u.Query(); len(rawQ) > 0 {
		filtered := url.Values{}
		for k, vals := range rawQ {
			if isSecretQueryParam(k) {
				continue
			}
			cp := slices.Clone(vals)
			slices.Sort(cp)
			filtered[k] = cp
		}
		if enc := filtered.Encode(); enc != "" {
			queryPart = "?" + enc
		}
	}
	return scheme + "://" + hostPort + cleanPath + queryPart
}

func extractStdioRemoteProxyURL(cfg HostMCPServerConfig) string {
	if !cfg.isStdio() || len(cfg.Args) == 0 {
		return ""
	}
	isProxy := false
	base := strings.ToLower(filepath.Base(strings.TrimSpace(cfg.Command)))
	if strings.Contains(base, "mcp-remote") || strings.Contains(base, "mcp-proxy") || strings.Contains(base, "supergateway") {
		isProxy = true
	}
	for _, a := range cfg.Args {
		la := strings.ToLower(strings.TrimSpace(a))
		if strings.Contains(la, "mcp-remote") || strings.Contains(la, "mcp-proxy") || strings.Contains(la, "supergateway") {
			isProxy = true
			continue
		}
		if isProxy && (strings.HasPrefix(la, "http://") || strings.HasPrefix(la, "https://")) {
			return strings.TrimSpace(a)
		}
	}
	return ""
}

func normalizeTransportTarget(cfg HostMCPServerConfig) string {
	if cfg.isHTTP() {
		return normalizeMCPHTTPURL(cfg.URL, cfg.SourceHarness)
	}
	if proxyURL := extractStdioRemoteProxyURL(cfg); proxyURL != "" {
		return normalizeMCPHTTPURL(proxyURL, cfg.SourceHarness)
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(cfg.Command)))
	if len(cfg.Args) == 0 {
		return base
	}
	return base + " " + strings.Join(cfg.Args, " ")
}

// normalizeHomePathToken rewrites OS-specific user home directory prefixes
// (/Users/<name>/..., /home/<name>/..., C:\Users\<name>\..., $HOME/...) to ~/...
// so identical stdio MCP servers installed on macOS, Linux, and Windows produce
// the same canonical endpoint fingerprint.
func normalizeHomePathToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "$HOME/") {
		return "~/" + strings.TrimPrefix(s, "$HOME/")
	}
	if strings.HasPrefix(s, "${HOME}/") {
		return "~/" + strings.TrimPrefix(s, "${HOME}/")
	}
	if s == "$HOME" || s == "${HOME}" {
		return "~"
	}
	for _, prefix := range []string{"/Users/", "/home/"} {
		if strings.HasPrefix(s, prefix) {
			rest := strings.TrimPrefix(s, prefix)
			if slash := strings.IndexByte(rest, '/'); slash > 0 {
				return "~/" + rest[slash+1:]
			}
			if rest != "" {
				return "~"
			}
		}
	}
	// Windows path: C:\Users\<user>\... or C:/Users/<user>/...
	if len(s) >= 10 && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		norm := strings.ReplaceAll(s[3:], "\\", "/")
		if len(norm) >= 6 && strings.EqualFold(norm[:6], "users/") {
			rest := norm[6:]
			if slash := strings.IndexByte(rest, '/'); slash > 0 {
				return "~/" + rest[slash+1:]
			}
			if rest != "" {
				return "~"
			}
		}
	}
	return s
}

func normalizeStdioCanonicalTarget(cfg HostMCPServerConfig) string {
	cmdRaw := strings.TrimSpace(cfg.Command)
	if cmdRaw == "" {
		return ""
	}
	cmdNorm := normalizeHomePathToken(cmdRaw)
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(cmdRaw, "\\", "/")))
	base = strings.TrimSuffix(base, ".exe")

	// Strip standard system bin directory prefixes so /opt/homebrew/bin/npx == /usr/bin/npx == npx.
	for _, sysDir := range []string{"/opt/homebrew/bin/", "/usr/local/bin/", "/usr/bin/", "/bin/"} {
		if strings.HasPrefix(cmdRaw, sysDir) {
			cmdNorm = base
			break
		}
	}
	if cmdNorm == cmdRaw && !strings.ContainsAny(cmdRaw, `/\`) {
		cmdNorm = base
	}

	args := make([]string, 0, len(cfg.Args))
	for _, a := range cfg.Args {
		if t := strings.TrimSpace(a); t != "" {
			args = append(args, normalizeHomePathToken(t))
		}
	}

	// Normalize common package runners across hosts (npx/bunx/uvx/pnpm dlx/npm exec/docker run).
	switch base {
	case "npx", "bunx", "uvx", "pnpx":
		filtered := make([]string, 0, len(args))
		for _, a := range args {
			switch a {
			case "-y", "--yes", "-q", "--quiet", "--no-install":
				continue
			}
			filtered = append(filtered, a)
		}
		if len(filtered) == 0 {
			return base
		}
		return base + " " + strings.Join(filtered, " ")
	case "pnpm":
		if len(args) > 0 && args[0] == "dlx" {
			filtered := make([]string, 0, len(args)-1)
			for _, a := range args[1:] {
				switch a {
				case "-q", "--quiet":
					continue
				}
				filtered = append(filtered, a)
			}
			if len(filtered) > 0 {
				return "npx " + strings.Join(filtered, " ")
			}
		}
	case "npm":
		if len(args) > 0 && args[0] == "exec" {
			filtered := make([]string, 0, len(args)-1)
			for _, a := range args[1:] {
				switch a {
				case "-y", "--yes", "--", "-q", "--quiet":
					continue
				}
				filtered = append(filtered, a)
			}
			if len(filtered) > 0 {
				return "npx " + strings.Join(filtered, " ")
			}
		}
	case "docker":
		if len(args) > 0 && args[0] == "run" {
			filtered := make([]string, 0, len(args)-1)
			for _, a := range args[1:] {
				switch a {
				case "--rm", "-i", "-t", "-it", "-ti", "--interactive", "--tty":
					continue
				}
				filtered = append(filtered, a)
			}
			return "docker run " + strings.Join(filtered, " ")
		}
	}

	if len(args) == 0 {
		return cmdNorm
	}
	return cmdNorm + " " + strings.Join(args, " ")
}

// ComputeMCPCanonicalEndpointKey computes a cross-host canonical endpoint key
// and human-readable endpoint description for both HTTP/proxy and stdio MCP servers.
// It strips host-local serverName aliases and OS home directory differences while
// preserving IdentityID so distinct accounts/tokens never collide.
func ComputeMCPCanonicalEndpointKey(cfg HostMCPServerConfig) (endpointKey, displayEndpoint string) {
	idID := strings.ToLower(strings.TrimSpace(cfg.IdentityID))
	if idID == "" {
		idID = "default"
	}
	if cfg.isHTTP() || extractStdioRemoteProxyURL(cfg) != "" {
		target := normalizeTransportTarget(cfg)
		if target == "" {
			return "", ""
		}
		seed := "pebble-mcp-ep-v1|http|" + target + "|" + idID
		sum := sha256.Sum256([]byte(seed))
		return "http:" + hex.EncodeToString(sum[:8]), target
	}
	if cfg.isStdio() {
		target := normalizeStdioCanonicalTarget(cfg)
		if target == "" {
			return "", ""
		}
		seed := "pebble-mcp-ep-v1|stdio|" + target + "|" + idID
		sum := sha256.Sum256([]byte(seed))
		return "stdio:" + hex.EncodeToString(sum[:8]), target
	}
	return "", ""
}

// computeMCPTargetFingerprint computes a redacted, deterministic cross-host
// upstream fingerprint for HTTP MCP servers and stdio remote-URL wrappers.
// Bare stdio servers without explicit identity return "" so Keychain-backed
// local CLIs remain separated per node.
func computeMCPTargetFingerprint(serverName string, cfg HostMCPServerConfig) string {
	if !cfg.isHTTP() && extractStdioRemoteProxyURL(cfg) == "" {
		return ""
	}
	target := normalizeTransportTarget(cfg)
	if target == "" {
		return ""
	}
	idID := strings.ToLower(strings.TrimSpace(cfg.IdentityID))
	if idID == "" {
		idID = "default"
	}
	seed := "pebble-mcp-target-v1|" + strings.ToLower(strings.TrimSpace(serverName)) + "|" + target + "|" + idID
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:8])
}

func mergeHarnessLabels(existing, added string) string {
	var parts []string
	seen := make(map[string]struct{}, 4)
	add := func(raw string) {
		for _, tok := range strings.Split(raw, ",") {
			t := strings.TrimSpace(tok)
			if t == "" {
				continue
			}
			low := strings.ToLower(t)
			if _, ok := seen[low]; ok {
				continue
			}
			seen[low] = struct{}{}
			parts = append(parts, t)
		}
	}
	add(existing)
	add(added)
	return strings.Join(parts, ", ")
}

func computeMCPIdentity(serverName string, cfg HostMCPServerConfig) (identityID, identityLabel, fingerprint string, hasExplicit bool) {
	explicitLabel := strings.TrimSpace(cfg.IdentityLabel)
	var idPairs []string
	safeLabel := ""
	collect := func(m map[string]string, prefix string) {
		if len(m) == 0 {
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			if strings.TrimSpace(k) == "" || isVolatileEnvKey(k) {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := strings.TrimSpace(m[k])
			idPairs = append(idPairs, prefix+strings.ToUpper(k)+"="+v)
			if safeLabel == "" && isSafeIdentityEnvKey(k) && v != "" && !looksLikeSecretValue(v) {
				safeLabel = strings.ToLower(sanitizeMCPIdent(v))
			}
		}
	}
	collect(cfg.Env, "env:")
	collect(cfg.Headers, "hdr:")

	hasExplicit = explicitLabel != "" || len(idPairs) > 0
	var idHash string
	if len(idPairs) > 0 {
		h := sha256.Sum256([]byte(strings.Join(idPairs, "\x00")))
		idHash = hex.EncodeToString(h[:4])
	}
	switch {
	case explicitLabel != "":
		identityLabel = sanitizeMCPIdent(explicitLabel)
		identityID = strings.ToLower(identityLabel)
	case safeLabel != "" && idHash != "":
		identityLabel = safeLabel
		identityID = safeLabel + "-" + idHash[:4]
	case idHash != "":
		identityLabel = "acct-" + idHash[:4]
		identityID = idHash
	default:
		identityLabel = "default"
		identityID = "default"
	}

	if hasExplicit {
		fpSeed := strings.ToLower(strings.TrimSpace(serverName)) + "|" + normalizeTransportTarget(cfg) + "|" + identityID + "|" + idHash
		sum := sha256.Sum256([]byte(fpSeed))
		fingerprint = hex.EncodeToString(sum[:8])
	}
	return identityID, identityLabel, fingerprint, hasExplicit
}

func formatExternalDescription(nodeName, serverName, desc string) string {
	node := cmp.Or(strings.TrimSpace(nodeName), localNodeIDDefault)
	srv := strings.TrimSpace(serverName)
	prefix := "[" + node + "/" + srv + "] "
	clean := strings.TrimSpace(desc)
	if clean == "" {
		clean = "external MCP tool"
	}
	if strings.HasPrefix(clean, prefix) {
		clean = strings.TrimSpace(strings.TrimPrefix(clean, prefix))
	} else if strings.HasPrefix(clean, "["+srv+"] ") {
		clean = strings.TrimSpace(strings.TrimPrefix(clean, "["+srv+"] "))
	}
	full := prefix + clean
	runes := []rune(full)
	if len(runes) > maxExternalDescRunes {
		return string(runes[:maxExternalDescRunes-3]) + "..."
	}
	return full
}

func decorateHostMCPConfig(name string, cfg HostMCPServerConfig, harness, nodeName string) HostMCPServerConfig {
	cfg.ServerName = cmp.Or(strings.TrimSpace(cfg.ServerName), strings.TrimSpace(name))
	cfg.SourceHarness = cmp.Or(strings.TrimSpace(cfg.SourceHarness), harness)
	cfg.SourceNode = cmp.Or(strings.TrimSpace(cfg.SourceNode), cmp.Or(strings.TrimSpace(nodeName), localNodeIDDefault))
	idID, idLabel, fp, hasExp := computeMCPIdentity(cfg.ServerName, cfg)
	cfg.IdentityID = idID
	cfg.IdentityLabel = idLabel
	cfg.Fingerprint = fp
	cfg.HasExplicitIdentity = hasExp
	cfg.TargetFingerprint = computeMCPTargetFingerprint(cfg.ServerName, cfg)
	cfg.EndpointKey, cfg.CanonicalEndpoint = ComputeMCPCanonicalEndpointKey(cfg)
	return cfg
}

func localDefaultNodeName() string {
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h)
	}
	return localNodeIDDefault
}

func LoadHostMCPServers(explicitPath string) (map[string]HostMCPServerConfig, string, error) {
	localNode := localDefaultNodeName()
	if p := strings.TrimSpace(explicitPath); p != "" {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, p, err
		}
		servers, err := parseHostMCPConfigByPath(p, raw, "explicit", localNode)
		if err != nil {
			return nil, p, fmt.Errorf("parse host MCP config %s: %w", p, err)
		}
		return servers, p, nil
	}

	merged := make(map[string]HostMCPServerConfig)
	seenExplicitFP := make(map[string]string)
	var firstLoaded string
	for _, src := range canonicalHostMCPConfigSources() {
		raw, err := os.ReadFile(src.path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				log.Printf("mcp aggregator: skipping unreadable host config %s (%s): %v", src.path, src.harness, err)
			}
			continue
		}
		parsed, err := parseHostMCPConfigByPath(src.path, raw, src.harness, localNode)
		if err != nil {
			log.Printf("mcp aggregator: skipping invalid host config %s (%s): %v", src.path, src.harness, err)
			continue
		}
		if firstLoaded == "" && len(parsed) > 0 {
			firstLoaded = src.path
		}
		for name, cfg := range parsed {
			if cfg.HasExplicitIdentity && cfg.Fingerprint != "" {
				if prevID, exists := seenExplicitFP[cfg.Fingerprint]; exists {
					if prev, ok := merged[prevID]; ok {
						prev.SourceHarness = mergeHarnessLabels(prev.SourceHarness, cfg.SourceHarness)
						merged[prevID] = prev
					}
					continue
				}
				seenExplicitFP[cfg.Fingerprint] = name
			}
			serverID := name
			if existing, exists := merged[serverID]; exists {
				// Same server name with same explicit identity is deduplicated (higher priority source wins).
				if existing.HasExplicitIdentity && cfg.HasExplicitIdentity && existing.Fingerprint == cfg.Fingerprint {
					existing.SourceHarness = mergeHarnessLabels(existing.SourceHarness, cfg.SourceHarness)
					merged[serverID] = existing
					continue
				}
				// Same server name with no explicit identity from lower priority source: skip duplicate definition from same host.
				if !existing.HasExplicitIdentity && !cfg.HasExplicitIdentity && normalizeTransportTarget(existing) == normalizeTransportTarget(cfg) {
					existing.SourceHarness = mergeHarnessLabels(existing.SourceHarness, cfg.SourceHarness)
					merged[serverID] = existing
					continue
				}
				// Distinct identity or distinct transport: keep BOTH as independently addressable entries.
				suffix := cfg.IdentityID
				if suffix == "" || suffix == "default" {
					suffix = cfg.SourceHarness
				}
				serverID = sanitizeMCPIdent(name) + "__" + sanitizeMCPIdent(suffix)
				if _, dup := merged[serverID]; dup {
					serverID = sanitizeMCPIdent(name) + "__" + sanitizeMCPIdent(cfg.SourceHarness) + "__" + sanitizeMCPIdent(suffix)
				}
			}
			cfg.ServerID = serverID
			merged[serverID] = cfg
		}
	}
	if len(merged) == 0 {
		return nil, "", nil
	}
	return merged, firstLoaded, nil
}

func parseHostMCPConfigByPath(path string, raw []byte, harness, nodeName string) (map[string]HostMCPServerConfig, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case ext == ".toml":
		return parseCodexMCPConfigTOML(raw, harness, nodeName)
	case harness == "opencode" || strings.HasSuffix(strings.ToLower(filepath.Base(path)), "opencode.json") || strings.HasSuffix(strings.ToLower(filepath.Base(path)), "opencode.jsonc"):
		clean := raw
		if ext == ".jsonc" {
			clean = stripJSONCComments(raw)
		}
		return parseOpenCodeMCPConfigJSON(clean, harness, nodeName)
	default:
		return parseHostMCPConfigJSONWithMeta(raw, harness, nodeName)
	}
}

func stripJSONCComments(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw))
	inStr := false
	escaped := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inStr {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '/' {
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			if i < len(raw) {
				out.WriteByte('\n')
			}
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '*' {
			i += 2
			for i+1 < len(raw) && !(raw[i] == '*' && raw[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}

func parseHostMCPConfigJSON(raw []byte) (map[string]HostMCPServerConfig, error) {
	return parseHostMCPConfigJSONWithMeta(raw, "explicit", localDefaultNodeName())
}

func parseHostMCPConfigJSONWithMeta(raw []byte, harness, nodeName string) (map[string]HostMCPServerConfig, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var doc struct {
		MCPServers map[string]struct {
			Command       string            `json:"command"`
			Args          []string          `json:"args"`
			Env           map[string]string `json:"env"`
			URL           string            `json:"url"`
			ServerURL     string            `json:"serverUrl"`
			Headers       map[string]string `json:"headers"`
			Type          string            `json:"type"`
			Disabled      bool              `json:"disabled"`
			Enabled       *bool             `json:"enabled"`
			IdentityLabel string            `json:"identityLabel"`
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
		if cleanName == "" || entry.Disabled || (entry.Enabled != nil && !*entry.Enabled) {
			continue
		}
		u := strings.TrimSpace(entry.URL)
		if u == "" {
			u = strings.TrimSpace(entry.ServerURL)
		}
		cfg := HostMCPServerConfig{
			Command:       strings.TrimSpace(entry.Command),
			Args:          entry.Args,
			Env:           entry.Env,
			URL:           u,
			Headers:       entry.Headers,
			Type:          strings.TrimSpace(entry.Type),
			Disabled:      entry.Disabled,
			ServerID:      cleanName,
			ServerName:    cleanName,
			IdentityLabel: strings.TrimSpace(entry.IdentityLabel),
		}
		if (!cfg.isStdio() && !cfg.isHTTP()) || isSelfMCPServer(cleanName, cfg) {
			continue
		}
		out[cleanName] = decorateHostMCPConfig(cleanName, cfg, harness, nodeName)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func parseOpenCodeMCPConfigJSON(raw []byte, harness, nodeName string) (map[string]HostMCPServerConfig, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	mcpMap, _ := doc["mcp"].(map[string]any)
	if len(mcpMap) == 0 {
		return parseHostMCPConfigJSONWithMeta(raw, harness, nodeName)
	}
	out := make(map[string]HostMCPServerConfig)
	addEntry := func(name string, m map[string]any) {
		cleanName := strings.TrimSpace(name)
		if cleanName == "" {
			return
		}
		if disabled, _ := m["disabled"].(bool); disabled {
			return
		}
		if en, ok := m["enabled"].(bool); ok && !en {
			return
		}
		var cfg HostMCPServerConfig
		cfg.ServerID = cleanName
		cfg.ServerName = cleanName
		if t, _ := m["type"].(string); t != "" {
			cfg.Type = strings.TrimSpace(t)
		}
		if il, _ := m["identityLabel"].(string); il != "" {
			cfg.IdentityLabel = strings.TrimSpace(il)
		}
		if u, _ := m["url"].(string); strings.TrimSpace(u) != "" {
			cfg.URL = strings.TrimSpace(u)
		} else if u, _ := m["serverUrl"].(string); strings.TrimSpace(u) != "" {
			cfg.URL = strings.TrimSpace(u)
		}
		switch cmdVal := m["command"].(type) {
		case string:
			cfg.Command = strings.TrimSpace(cmdVal)
			if rawArgs, ok := m["args"].([]any); ok {
				for _, a := range rawArgs {
					if s, ok := a.(string); ok {
						cfg.Args = append(cfg.Args, s)
					}
				}
			}
		case []any:
			var parts []string
			for _, a := range cmdVal {
				if s, ok := a.(string); ok {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				cfg.Command = strings.TrimSpace(parts[0])
				if len(parts) > 1 {
					cfg.Args = parts[1:]
				}
			}
		}
		readStringMap := func(keys ...string) map[string]string {
			for _, k := range keys {
				if rawMap, ok := m[k].(map[string]any); ok && len(rawMap) > 0 {
					res := make(map[string]string, len(rawMap))
					for ek, ev := range rawMap {
						if s, ok := ev.(string); ok {
							res[ek] = s
						}
					}
					if len(res) > 0 {
						return res
					}
				}
			}
			return nil
		}
		cfg.Env = readStringMap("environment", "env")
		cfg.Headers = readStringMap("headers")
		if (!cfg.isStdio() && !cfg.isHTTP()) || isSelfMCPServer(cleanName, cfg) {
			return
		}
		out[cleanName] = decorateHostMCPConfig(cleanName, cfg, harness, nodeName)
	}
	for k, v := range mcpMap {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if k == "servers" {
			// Support nested {"mcp":{"servers":{...}}} layout.
			for sk, sv := range m {
				if sm, ok := sv.(map[string]any); ok {
					addEntry(sk, sm)
				}
			}
			continue
		}
		addEntry(k, m)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func parseTOMLSectionHeader(trimmed string) ([]string, bool) {
	if !strings.HasPrefix(trimmed, "[") {
		return nil, false
	}
	end := strings.LastIndex(trimmed, "]")
	if end <= 0 {
		return nil, false
	}
	if after := strings.TrimSpace(trimmed[end+1:]); after != "" && !strings.HasPrefix(after, "#") {
		return nil, false
	}
	inner := strings.TrimSpace(trimmed[1:end])
	if inner == "" {
		return nil, false
	}
	var parts []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '.' {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	return parts, len(parts) > 0 && parts[0] != ""
}

func unquoteTOMLString(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1]
	}
	return s
}

func parseTOMLStringArray(raw string) []string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	var out []string
	var cur strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if quote != 0 {
			cur.WriteByte(c)
			if quote == '"' {
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			cur.WriteByte(c)
			continue
		}
		if c == ',' {
			if tok := strings.TrimSpace(cur.String()); tok != "" {
				out = append(out, unquoteTOMLString(tok))
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if tok := strings.TrimSpace(cur.String()); tok != "" {
		out = append(out, unquoteTOMLString(tok))
	}
	return out
}

func parseCodexMCPConfigTOML(raw []byte, harness, nodeName string) (map[string]HostMCPServerConfig, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	builders := make(map[string]*HostMCPServerConfig)
	ensure := func(name string) *HostMCPServerConfig {
		if b, ok := builders[name]; ok {
			return b
		}
		b := &HostMCPServerConfig{ServerID: name, ServerName: name}
		builders[name] = b
		return b
	}
	var curServer, curSub string
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if parts, ok := parseTOMLSectionHeader(line); ok {
			curServer, curSub = "", ""
			if len(parts) >= 2 && strings.EqualFold(parts[0], "mcp_servers") {
				curServer = strings.TrimSpace(parts[1])
				if len(parts) >= 3 {
					curSub = strings.ToLower(strings.TrimSpace(parts[2]))
				}
				if curServer != "" {
					_ = ensure(curServer)
				}
			}
			continue
		}
		if curServer == "" {
			continue
		}
		kRaw, vRaw, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		// Strip trailing inline comment outside quotes.
		v := strings.TrimSpace(vRaw)
		if !strings.HasPrefix(v, "\"") && !strings.HasPrefix(v, "'") && !strings.HasPrefix(v, "[") {
			if idx := strings.IndexByte(v, '#'); idx >= 0 {
				v = strings.TrimSpace(v[:idx])
			}
		}
		key := strings.Trim(strings.TrimSpace(kRaw), `"'`)
		b := ensure(curServer)
		switch curSub {
		case "env":
			if b.Env == nil {
				b.Env = make(map[string]string)
			}
			b.Env[key] = unquoteTOMLString(v)
		case "headers", "http_headers":
			if b.Headers == nil {
				b.Headers = make(map[string]string)
			}
			b.Headers[key] = unquoteTOMLString(v)
		case "":
			switch strings.ToLower(key) {
			case "command":
				b.Command = unquoteTOMLString(v)
			case "args":
				b.Args = parseTOMLStringArray(v)
			case "url":
				b.URL = unquoteTOMLString(v)
			case "type":
				b.Type = unquoteTOMLString(v)
			case "enabled":
				if strings.EqualFold(v, "false") {
					b.Disabled = true
				}
			case "disabled":
				if strings.EqualFold(v, "true") {
					b.Disabled = true
				}
			case "identity_label", "identitylabel":
				b.IdentityLabel = unquoteTOMLString(v)
			}
		}
	}
	out := make(map[string]HostMCPServerConfig, len(builders))
	for name, b := range builders {
		if b.Disabled || (!b.isStdio() && !b.isHTTP()) || isSelfMCPServer(name, *b) {
			continue
		}
		out[name] = decorateHostMCPConfig(name, *b, harness, nodeName)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

const (
	defaultExternalListRetryBase = 5 * time.Second
	defaultExternalListRetryMax  = 30 * time.Second
)

// ExternalServerStatus reports the live discovery status of a configured
// external MCP server, including any connection or tools/list failure reason.
type ExternalServerStatus struct {
	ServerID    string `json:"serverId"`
	ServerName  string `json:"serverName"`
	SourceNode  string `json:"sourceNode,omitempty"`
	State       string `json:"state"`
	ToolCount   int    `json:"toolCount"`
	Error       string `json:"error,omitempty"`
	LastAttempt string `json:"lastAttempt,omitempty"`
	NextRetryAt string `json:"nextRetryAt,omitempty"`
	Attempts    int    `json:"attempts,omitempty"`
}

type externalServerState struct {
	ready       bool
	lastErr     string
	lastAttempt time.Time
	nextRetryAt time.Time
	attempts    int
	entries     []externalToolEntry
}

// Aggregator multiplexes permitted user-configured host MCP tool servers behind
// the single `pebble mcp` stdio gateway. Each upstream server runs lazily with
// isolated errors so one broken server never disrupts Pebble core tools or siblings.
type Aggregator struct {
	servers        map[string]HostMCPServerConfig
	policy         AggregatorPolicy
	timeout        time.Duration
	retryBaseDelay time.Duration
	retryMaxDelay  time.Duration
	nowFn          func() time.Time

	listMu       sync.Mutex
	mu           sync.RWMutex
	clients      map[string]upstreamMCPClient
	serverStates map[string]*externalServerState
	routes       map[string]externalToolRoute
	cached       []externalToolEntry
	listed       bool
	closed       bool
}

type externalToolRoute struct {
	serverName string
	remoteName string
}

type externalToolEntry struct {
	namespacedName      string
	serverID            string
	serverName          string
	sourceHarness       string
	sourceNode          string
	identityID          string
	identityLabel       string
	hasExplicitIdentity bool
	fingerprint         string
	targetFingerprint   string
	endpointKey         string
	canonicalEndpoint   string
	schemaHash          string
	remoteName          string
	def                 map[string]any
}

type upstreamMCPClient interface {
	ListTools(ctx context.Context) ([]map[string]any, error)
	CallTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, error)
	Close() error
}

func NewAggregator(servers map[string]HostMCPServerConfig, policy AggregatorPolicy) *Aggregator {
	filtered := make(map[string]HostMCPServerConfig)
	localNode := localDefaultNodeName()
	for name, cfg := range servers {
		if isSelfMCPServer(name, cfg) {
			continue
		}
		if !cfg.isStdio() && !cfg.isHTTP() {
			continue
		}
		if cfg.ServerID == "" {
			cfg.ServerID = name
		}
		if cfg.ServerName == "" {
			cfg.ServerName = name
		}
		if cfg.SourceNode == "" {
			cfg.SourceNode = localNode
		}
		if cfg.IdentityID == "" && cfg.IdentityLabel == "" {
			idID, idLabel, fp, hasExp := computeMCPIdentity(cfg.ServerName, cfg)
			cfg.IdentityID = idID
			cfg.IdentityLabel = idLabel
			cfg.Fingerprint = fp
			cfg.HasExplicitIdentity = hasExp
		}
		if cfg.TargetFingerprint == "" {
			cfg.TargetFingerprint = computeMCPTargetFingerprint(cfg.ServerName, cfg)
		}
		if cfg.EndpointKey == "" {
			cfg.EndpointKey, cfg.CanonicalEndpoint = ComputeMCPCanonicalEndpointKey(cfg)
		}
		if !policy.AllowsServerConfig(name, cfg.ServerName, cfg.EndpointKey) {
			continue
		}
		filtered[name] = cfg
	}
	if len(filtered) == 0 {
		return nil
	}
	return &Aggregator{
		servers:        filtered,
		policy:         policy,
		timeout:        defaultUpstreamTimeout,
		retryBaseDelay: defaultExternalListRetryBase,
		retryMaxDelay:  defaultExternalListRetryMax,
		nowFn:          time.Now,
		clients:        make(map[string]upstreamMCPClient, len(filtered)),
		serverStates:   make(map[string]*externalServerState, len(filtered)),
		routes:         make(map[string]externalToolRoute),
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

func (a *Aggregator) now() time.Time {
	if a != nil && a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *Aggregator) retryBackoff(attempts int) time.Duration {
	base := a.retryBaseDelay
	if base <= 0 {
		base = defaultExternalListRetryBase
	}
	maxDelay := a.retryMaxDelay
	if maxDelay <= 0 {
		maxDelay = defaultExternalListRetryMax
	}
	shift := attempts - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 6 {
		shift = 6
	}
	d := base << shift
	if d <= 0 || d > maxDelay {
		d = maxDelay
	}
	return d
}

func (a *Aggregator) serversDueForDiscoveryLocked(now time.Time) []string {
	var due []string
	for name := range a.servers {
		st := a.serverStates[name]
		if st == nil {
			due = append(due, name)
			continue
		}
		if !st.ready && (st.nextRetryAt.IsZero() || !now.Before(st.nextRetryAt)) {
			due = append(due, name)
		}
	}
	sort.Strings(due)
	return due
}

func (a *Aggregator) ServerStatuses() []ExternalServerStatus {
	if a == nil {
		return nil
	}
	names := a.ServerNames()
	out := make([]ExternalServerStatus, 0, len(names))
	a.mu.RLock()
	for _, id := range names {
		cfg := a.servers[id]
		srvName := cmp.Or(strings.TrimSpace(cfg.ServerName), id)
		srvNode := cmp.Or(strings.TrimSpace(cfg.SourceNode), localNodeIDDefault)
		st := a.serverStates[id]
		status := ExternalServerStatus{
			ServerID:   id,
			ServerName: srvName,
			SourceNode: srvNode,
			State:      "pending",
		}
		if st != nil {
			status.Attempts = st.attempts
			if !st.lastAttempt.IsZero() {
				status.LastAttempt = st.lastAttempt.UTC().Format(time.RFC3339)
			}
			if st.ready {
				status.State = "ready"
				status.ToolCount = len(st.entries)
			} else {
				status.State = "error"
				status.Error = st.lastErr
				if !st.nextRetryAt.IsZero() {
					status.NextRetryAt = st.nextRetryAt.UTC().Format(time.RFC3339)
				}
			}
		}
		out = append(out, status)
	}
	a.mu.RUnlock()
	return out
}

func (a *Aggregator) FailedServers() []ExternalServerStatus {
	all := a.ServerStatuses()
	var failed []ExternalServerStatus
	for _, st := range all {
		if st.State == "error" {
			failed = append(failed, st)
		}
	}
	return failed
}

func (a *Aggregator) serverFailureReasonForTool(namespacedName string) (string, string, bool) {
	if a == nil || !isExternalToolName(namespacedName) {
		return "", "", false
	}
	rest := strings.TrimPrefix(namespacedName, externalToolPrefix)
	sanServer, _, ok := strings.Cut(rest, "__")
	if !ok || sanServer == "" {
		return "", "", false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for srvID, st := range a.serverStates {
		if st == nil || st.ready || st.lastErr == "" {
			continue
		}
		if sanitizeMCPIdent(srvID) == sanServer {
			return srvID, st.lastErr, true
		}
	}
	return "", "", false
}

func (a *Aggregator) ensureListed(ctx context.Context) []externalToolEntry {
	if a == nil {
		return nil
	}
	now := a.now()
	a.mu.RLock()
	if a.closed {
		a.mu.RUnlock()
		return nil
	}
	if a.listed && len(a.serversDueForDiscoveryLocked(now)) == 0 {
		out := a.cached
		a.mu.RUnlock()
		return out
	}
	a.mu.RUnlock()

	a.listMu.Lock()
	defer a.listMu.Unlock()

	now = a.now()
	a.mu.RLock()
	if a.closed {
		a.mu.RUnlock()
		return nil
	}
	dueNames := a.serversDueForDiscoveryLocked(now)
	if a.listed && len(dueNames) == 0 {
		out := a.cached
		a.mu.RUnlock()
		return out
	}
	a.mu.RUnlock()

	type discoverOutcome struct {
		serverName string
		entries    []externalToolEntry
		err        error
	}
	outcomes := make([]discoverOutcome, len(dueNames))
	var wg sync.WaitGroup
	for i, srv := range dueNames {
		wg.Add(1)
		go func(idx int, serverName string) {
			defer wg.Done()
			listCtx, cancel := context.WithTimeout(ctx, a.timeout)
			defer cancel()
			client, err := a.getOrConnect(listCtx, serverName)
			if err != nil {
				outcomes[idx] = discoverOutcome{serverName: serverName, err: fmt.Errorf("connect: %w", err)}
				return
			}
			tools, err := client.ListTools(listCtx)
			if err != nil {
				a.evictClient(serverName, client)
				outcomes[idx] = discoverOutcome{serverName: serverName, err: fmt.Errorf("tools/list: %w", err)}
				return
			}
			var found []externalToolEntry
			srvCfg := a.servers[serverName]
			srvName := cmp.Or(strings.TrimSpace(srvCfg.ServerName), serverName)
			srvNode := cmp.Or(strings.TrimSpace(srvCfg.SourceNode), localNodeIDDefault)
			for _, t := range tools {
				remoteName, _ := t["name"].(string)
				remoteName = strings.TrimSpace(remoteName)
				if remoteName == "" {
					continue
				}
				if !a.policy.AllowsTool(serverName, remoteName) && (srvName == serverName || !a.policy.AllowsTool(srvName, remoteName)) {
					continue
				}
				nsName := formatExternalToolName(serverName, remoteName)
				def := make(map[string]any, len(t)+1)
				for k, v := range t {
					def[k] = v
				}
				def["name"] = nsName
				rawDesc, _ := def["description"].(string)
				def["description"] = formatExternalDescription(srvNode, srvName, rawDesc)
				schema, _ := def["inputSchema"].(map[string]any)
				found = append(found, externalToolEntry{
					namespacedName:      nsName,
					serverID:            serverName,
					serverName:          srvName,
					sourceHarness:       srvCfg.SourceHarness,
					sourceNode:          srvNode,
					identityID:          srvCfg.IdentityID,
					identityLabel:       srvCfg.IdentityLabel,
					hasExplicitIdentity: srvCfg.HasExplicitIdentity,
					fingerprint:         srvCfg.Fingerprint,
					targetFingerprint:   srvCfg.TargetFingerprint,
					endpointKey:         srvCfg.EndpointKey,
					canonicalEndpoint:   srvCfg.CanonicalEndpoint,
					schemaHash:          computeSchemaHash(schema),
					remoteName:          remoteName,
					def:                 def,
				})
			}
			outcomes[idx] = discoverOutcome{serverName: serverName, entries: found}
		}(i, srv)
	}
	wg.Wait()

	doneAt := a.now()
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	if a.serverStates == nil {
		a.serverStates = make(map[string]*externalServerState, len(a.servers))
	}
	for _, out := range outcomes {
		st := a.serverStates[out.serverName]
		if st == nil {
			st = &externalServerState{}
			a.serverStates[out.serverName] = st
		}
		st.attempts++
		st.lastAttempt = doneAt
		if out.err != nil {
			st.ready = false
			st.entries = nil
			st.lastErr = out.err.Error()
			backoff := a.retryBackoff(st.attempts)
			st.nextRetryAt = doneAt.Add(backoff)
			log.Printf("mcp aggregator: external server %q tool discovery failed (attempt=%d, retry in %s): %v", out.serverName, st.attempts, backoff, out.err)
		} else {
			if st.lastErr != "" {
				log.Printf("mcp aggregator: external server %q recovered after %d attempt(s) (%d tools)", out.serverName, st.attempts, len(out.entries))
			}
			st.ready = true
			st.lastErr = ""
			st.nextRetryAt = time.Time{}
			st.entries = out.entries
		}
	}
	var entries []externalToolEntry
	routes := make(map[string]externalToolRoute)
	for _, srvID := range a.ServerNames() {
		st := a.serverStates[srvID]
		if st == nil || !st.ready {
			continue
		}
		for _, e := range st.entries {
			routes[e.namespacedName] = externalToolRoute{serverName: e.serverID, remoteName: e.remoteName}
			entries = append(entries, e)
		}
	}
	slices.SortFunc(entries, func(x, y externalToolEntry) int {
		return cmp.Compare(x.namespacedName, y.namespacedName)
	})
	a.routes = routes
	a.cached = entries
	a.listed = true
	res := a.cached
	a.mu.Unlock()
	return res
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
	a.mu.RLock()
	_, ok := a.routes[name]
	needRefresh := !a.listed || len(a.serversDueForDiscoveryLocked(a.now())) > 0
	a.mu.RUnlock()
	if ok {
		return true
	}
	if needRefresh {
		_ = a.ensureListed(ctx)
		a.mu.RLock()
		_, ok = a.routes[name]
		a.mu.RUnlock()
	}
	return ok
}

func (a *Aggregator) CallTool(ctx context.Context, namespacedName string, rawArgs json.RawMessage) (string, bool) {
	return a.CallToolWithChain(ctx, namespacedName, rawArgs, "", 0)
}

func (a *Aggregator) CallToolWithChain(ctx context.Context, namespacedName string, rawArgs json.RawMessage, nonce string, hop int) (string, bool) {
	if a == nil {
		return "no external MCP servers are configured or permitted", true
	}
	a.mu.RLock()
	route, ok := a.routes[namespacedName]
	needRefresh := !a.listed || len(a.serversDueForDiscoveryLocked(a.now())) > 0
	a.mu.RUnlock()
	if !ok && needRefresh {
		_ = a.ensureListed(ctx)
		a.mu.RLock()
		route, ok = a.routes[namespacedName]
		a.mu.RUnlock()
	}
	if !ok {
		if srvID, reason, failed := a.serverFailureReasonForTool(namespacedName); failed {
			return fmt.Sprintf("external MCP server %q failed tool discovery (%s); retry later", srvID, reason), true
		}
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
	if hc, ok := client.(*httpUpstreamClient); ok && (nonce != "" || hop > 0) {
		hc.setCallChain(nonce, hop)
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
	configureUpstreamProcessGroup(cmd)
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

type upstreamRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

func parseRPCInt64ID(raw json.RawMessage) (int64, bool) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || (len(b) == 4 && b[0] == 'n' && b[1] == 'u' && b[2] == 'l' && b[3] == 'l') {
		return 0, false
	}
	var v int64
	for _, c := range b {
		if c < '0' || c > '9' {
			var got int64
			if json.Unmarshal(b, &got) != nil {
				return 0, false
			}
			return got, true
		}
		v = v*10 + int64(c-'0')
	}
	return v, true
}

func (c *stdioUpstreamClient) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	payload, err := json.Marshal(upstreamRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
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
			if gotID, ok := parseRPCInt64ID(resp.ID); !ok || gotID != id {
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
		killUpstreamProcessGroup(c.cmd)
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
	callNonce string
	hopCount  int
	client    *http.Client
	nextID    atomic.Int64
	mu        sync.Mutex
}

func (c *httpUpstreamClient) setCallChain(nonce string, hop int) {
	c.mu.Lock()
	c.callNonce = nonce
	c.hopCount = hop
	c.mu.Unlock()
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
	body, err := json.Marshal(upstreamRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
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
	if c.callNonce != "" {
		req.Header.Set(pebbleMCPCallNonceHdr, c.callNonce)
	}
	if c.hopCount > 0 {
		req.Header.Set(pebbleMCPHopCountHdr, strconv.Itoa(c.hopCount))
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
	rem := trimmed
	for len(rem) > 0 {
		var line []byte
		if idx := bytes.IndexByte(rem, '\n'); idx >= 0 {
			line = rem[:idx]
			rem = rem[idx+1:]
		} else {
			line = rem
			rem = nil
		}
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
