package mcp

import (
	"bot-hub/internal/config"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/protocol"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const ToolsetSlim, ToolsetCore, ToolsetFull, defaultMaxRPCFrameBytes, defaultMaxConcurrentRPC = "slim", "core", "full", 8 * 1024 * 1024, 32

var errRPCFrameTooLarge = errors.New("JSON-RPC frame exceeds maximum size")

type ServerOptions struct {
	HubURL, SelfBotID, ConfigPath, Token, Cwd, Toolset string
	HostMCPConfigPath                                  string
	ExternalMCPAllow, ExternalMCPDeny                  []string
	ExternalMCPEager                                   bool
	// StrictExternalAllowOnly switches external MCP aggregation to strict
	// allow-only mode (NewStrictDenyAggregatorPolicy). Defaults to false
	// (default-allow via NewDefaultAllowAggregatorPolicy).
	StrictExternalAllowOnly bool
	DisableRemoteMCP                                   bool
	TextOnly                                           bool
	LocalNodeID                                        string
	RemoteMCP                                          RemoteMCPProvider
	CallNonce                                          string
	HopCount                                           int
}
type Server struct {
	client                       *pebbleapi.Client
	toolset                      string
	workspaceDir                 string
	localNodeID                  string
	textOnly                     bool
	visibleToolsKey              uint8
	visibleToolsFrozen           bool
	maxFrameBytes, maxConcurrent int
	toolHandler                  func(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool)
	aggregator                   *Aggregator
	remoteMCP                    RemoteMCPProvider
	catalogCache                 *CatalogCache
	externalEager                bool
	callNonce                    string
	hopCount                     int
	seenNonces                   *sync.Map
}

func NewServer(hubURL, selfBotID string) *Server {
	return NewServerWithOptions(ServerOptions{HubURL: hubURL, SelfBotID: selfBotID})
}
func NewServerWithConfig(hubURL, selfBotID, configPath string) *Server {
	return NewServerWithOptions(ServerOptions{HubURL: hubURL, SelfBotID: selfBotID, ConfigPath: configPath})
}
func isTextOnlyMCPRole(opts ServerOptions) bool {
	if opts.TextOnly {
		return true
	}
	r := strings.ToLower(strings.TrimSpace(config.LookupEnv("PEBBLE_MCP_ROLE", "BOT_HUB_MCP_ROLE")))
	return r == "text_only" || r == "textonly"
}

func NewServerWithOptions(opts ServerOptions) *Server {
	apiOpts := pebbleapi.Options{HubURL: opts.HubURL, BotID: opts.SelfBotID, ConfigPath: opts.ConfigPath, Token: opts.Token}
	// Persistent main-bot MCP servers span multiple turns (including new user
	// turns and /new resets) and must never freeze a startup PEBBLE_HOP env
	// value; Hub resolves the active turn's hop authoritatively server-side.
	if strings.TrimSpace(config.LookupEnv("PEBBLE_TASK_ID", "")) == "" {
		zeroHop := 0
		apiOpts.Hop = &zeroHop
	}
	client := pebbleapi.NewClientFromWorkspace(apiOpts, opts.Cwd)
	toolset := resolveToolset(opts.Toolset)
	textOnly := isTextOnlyMCPRole(opts)
	localNodeID := strings.TrimSpace(opts.LocalNodeID)
	if localNodeID == "" {
		localNodeID = localDefaultNodeName()
	}
	hop := opts.HopCount
	if hop == 0 {
		if raw := strings.TrimSpace(config.LookupEnv(pebbleMCPHopCountEnv, "")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				hop = n
			}
		}
	}
	nonce := strings.TrimSpace(opts.CallNonce)
	if nonce == "" {
		nonce = strings.TrimSpace(config.LookupEnv(pebbleMCPCallNonceEnv, ""))
	}
	srv := &Server{
		client:             client,
		toolset:            toolset,
		workspaceDir:       strings.TrimSpace(opts.Cwd),
		localNodeID:        localNodeID,
		textOnly:           textOnly,
		visibleToolsKey:    computeVisibleToolsKey(client, toolset),
		visibleToolsFrozen: true,
		catalogCache:       NewCatalogCache(defaultCatalogCacheTTL),
		callNonce:          nonce,
		hopCount:           hop,
		seenNonces:         &sync.Map{},
	}
	if !client.Policy().IsComputerUse() && toolset != ToolsetVault && !textOnly {
		allow := opts.ExternalMCPAllow
		if len(allow) == 0 {
			allow = parsePolicyList(config.LookupEnv(pebbleMCPExternalAllowEnv, ""))
		}
		deny := opts.ExternalMCPDeny
		if len(deny) == 0 {
			deny = parsePolicyList(config.LookupEnv(pebbleMCPExternalDenyEnv, ""))
		}
		strictOnly := opts.StrictExternalAllowOnly || config.LookupEnv(pebbleMCPExternalStrictEnv, "") == "1"
		var policy AggregatorPolicy
		if strictOnly {
			policy = NewStrictDenyAggregatorPolicy(allow, deny)
		} else {
			policy = NewDefaultAllowAggregatorPolicy(allow, deny)
		}
		srv.remoteMCP = opts.RemoteMCP
		if srv.remoteMCP == nil && !opts.DisableRemoteMCP && (strings.TrimSpace(opts.HubURL) != "" || strings.TrimSpace(config.LookupEnv("PEBBLE_HUB_URL", "BOT_HUB_URL")) != "") {
			srv.remoteMCP = NewHTTPRemoteMCPProvider(client)
		}
		if policy.HasRules() {
			hostCfg := strings.TrimSpace(opts.HostMCPConfigPath)
			if hostCfg == "" {
				hostCfg = strings.TrimSpace(config.LookupEnv(pebbleMCPHostConfigEnv, ""))
			}
			if servers, _, err := LoadHostMCPServers(hostCfg); err == nil && len(servers) > 0 {
				srv.aggregator = NewAggregator(servers, policy)
			}
		}
		srv.externalEager = opts.ExternalMCPEager || config.LookupEnv(pebbleMCPExternalEagerEnv, "") == "1"
	}
	return srv
}
func (s *Server) Close() error {
	if s == nil || s.aggregator == nil {
		return nil
	}
	return s.aggregator.Close()
}
func (s *Server) externalToolsAllowed() bool {
	if s == nil || s.textOnly {
		return false
	}
	if s.aggregator == nil && s.remoteMCP == nil {
		return false
	}
	if s.client != nil && s.client.Policy().IsComputerUse() {
		return false
	}
	return s.toolset != ToolsetVault
}
func resolveToolset(explicit string) string {
	v := strings.ToLower(strings.TrimSpace(explicit))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(config.LookupEnv("PEBBLE_MCP_TOOLSET", "BOT_HUB_MCP_TOOLSET")))
	}
	switch v {
	case ToolsetFull:
		return ToolsetFull
	case ToolsetVault:
		return ToolsetVault
	case ToolsetCore:
		return ToolsetCore
	case ToolsetSlim:
		return ToolsetSlim
	default:
		return ToolsetSlim
	}
}
func SlimToolNames() []string {
	return []string{"discover_tools", "call_tool", "send_message", "task_spawn", "ripple_start", "ripple_status", "ripple_land", "ripple_close", "recall_memory", "save_memory", "recall_session", "compact_context", "expand_compact"}
}
func CoreToolNames() []string {
	return []string{"send_message", "list_bots", "list_devices", "message_bot", "task_spawn", "ripple_start", "ripple_status", "ripple_land", "ripple_close", "recall_memory", "read_memory", "save_memory", "search_history", "recall_session", "compact_context", "expand_compact", "list_sessions", "list_attachments", "materialize_attachment", "open_stage", "send_card", "desktop_task", "request_takeover", "revoke_takeover", "request_secret", "list_vault_items", "propose_vault_save", "wakeup_schedule", "wakeup_list", "wakeup_cancel", "doc_search", "discover_tools", "call_tool"}
}
func FullToolNames() []string {
	return []string{"send_message", "list_bots", "list_devices", "message_bot", "recall_memory", "read_memory", "save_memory", "forget_memory", "search_history", "recall_session", "compact_context", "context_status", "expand_compact", "list_sessions", "list_attachments", "materialize_attachment", "open_stage", "pin_artifact", "send_card", "desktop_task", "request_takeover", "revoke_takeover", "request_secret", "node_exec", "node_file", "task_spawn", "task_status", "task_read", "task_send", "task_cancel", "task_keep_waiting", "task_diff", "task_land", "task_rollback", "task_update", "ripple_start", "ripple_status", "ripple_add", "ripple_post", "ripple_read", "ripple_model", "ripple_land", "ripple_retire", "ripple_close", "list_vault_items", "use_vault_item", "propose_vault_save", "wakeup_schedule", "wakeup_list", "wakeup_cancel", "workload_list", "workload_claim", "workload_heartbeat", "workload_release", "doc_search", "discover_tools", "call_tool"}
}
func ComputerUseToolNames() []string {
	return []string{"node_exec", "node_file", "request_takeover", "request_secret", "send_card", "list_vault_items", "use_vault_item", "use_vault_passkey", "get_vault_otp", "propose_vault_save"}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
type mcpEmptyObject struct{}
type mcpServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}
type mcpCapabilities struct {
	Tools mcpEmptyObject `json:"tools"`
}
type mcpInitializeResult struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Capabilities    mcpCapabilities `json:"capabilities"`
	ServerInfo      mcpServerInfo   `json:"serverInfo"`
}
type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}
type mcpToolCallResult struct {
	Content [1]mcpTextContent `json:"content"`
	IsError bool              `json:"isError"`
}

var mcpRespBufPool = sync.Pool{New: func() any { return bytes.NewBuffer(make([]byte, 0, 512)) }}

const mcpHexDigits = "0123456789abcdef"

func writeMCPJSONString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c < 0x80 && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
			i++
			continue
		}
		if c >= 0x80 {
			if c == 0xe2 && i+2 < len(s) && s[i+1] == 0x80 && (s[i+2] == 0xa8 || s[i+2] == 0xa9) {
				if start < i {
					buf.WriteString(s[start:i])
				}
				if s[i+2] == 0xa8 {
					buf.WriteString(`\u2028`)
				} else {
					buf.WriteString(`\u2029`)
				}
				i += 3
				start = i
				continue
			}
			i++
			continue
		}
		if start < i {
			buf.WriteString(s[start:i])
		}
		switch c {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			var esc [6]byte
			esc[0], esc[1], esc[2], esc[3] = '\\', 'u', '0', '0'
			esc[4], esc[5] = mcpHexDigits[c>>4], mcpHexDigits[c&0x0f]
			buf.Write(esc[:])
		}
		i++
		start = i
	}
	if start < len(s) {
		buf.WriteString(s[start:])
	}
	buf.WriteByte('"')
}

func skipMCPJSONSpace(data []byte, i int) int {
	for i < len(data) {
		c := data[i]
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			break
		}
		i++
	}
	return i
}

// scanMCPJSONStringEnd scans from just after the opening '"' to the index
// immediately after the closing '"', using SIMD bytes.IndexByte for runs
// without escapes.
func scanMCPJSONStringEnd(data []byte, i int) (int, bool) {
	for i < len(data) {
		q := bytes.IndexByte(data[i:], '"')
		if q < 0 {
			return 0, false
		}
		seg := data[i : i+q]
		if bs := bytes.IndexByte(seg, '\\'); bs < 0 {
			for _, c := range seg {
				if c < 0x20 {
					return 0, false
				}
			}
			return i + q + 1, true
		} else {
			for _, c := range seg[:bs] {
				if c < 0x20 {
					return 0, false
				}
			}
			i += bs + 2
			if i > len(data) {
				return 0, false
			}
		}
	}
	return 0, false
}

func scanMCPJSONValue(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	switch data[i] {
	case '"':
		return scanMCPJSONStringEnd(data, i+1)
	case '{', '[':
		depth := 0
		for i < len(data) {
			switch data[i] {
			case '"':
				end, ok := scanMCPJSONStringEnd(data, i+1)
				if !ok {
					return 0, false
				}
				i = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return 0, false
	default:
		start := i
		for i < len(data) {
			c := data[i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				break
			}
			i++
		}
		return i, i > start
	}
}

func internMCPMethod(b []byte) string {
	switch string(b) {
	case "tools/call":
		return "tools/call"
	case "tools/list":
		return "tools/list"
	case "ping":
		return "ping"
	case "initialize":
		return "initialize"
	case "notifications/initialized":
		return "notifications/initialized"
	case "notifications/cancelled":
		return "notifications/cancelled"
	default:
		return string(b)
	}
}

func unmarshalRPCRequest(data []byte) (rpcRequest, error) {
	i := skipMCPJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var req rpcRequest
		return req, json.Unmarshal(data, &req)
	}
	i = skipMCPJSONSpace(data, i+1)
	var out rpcRequest
	if i < len(data) && data[i] == '}' {
		if skipMCPJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var req rpcRequest
		return req, json.Unmarshal(data, &req)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			var req rpcRequest
			return req, json.Unmarshal(data, &req)
		}
		keyStart := i + 1
		q := bytes.IndexByte(data[keyStart:], '"')
		if q < 0 {
			var req rpcRequest
			return req, json.Unmarshal(data, &req)
		}
		key := data[keyStart : keyStart+q]
		for _, c := range key {
			if c == '\\' || c < 0x20 {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
		}
		i = skipMCPJSONSpace(data, keyStart+q+1)
		if i >= len(data) || data[i] != ':' {
			var req rpcRequest
			return req, json.Unmarshal(data, &req)
		}
		i = skipMCPJSONSpace(data, i+1)
		switch string(key) {
		case "jsonrpc":
			if i >= len(data) || data[i] != '"' {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
			valStart := i + 1
			vq := bytes.IndexByte(data[valStart:], '"')
			if vq < 0 {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
			val := data[valStart : valStart+vq]
			for _, c := range val {
				if c == '\\' || c < 0x20 {
					var req rpcRequest
					return req, json.Unmarshal(data, &req)
				}
			}
			if len(val) == 3 && val[0] == '2' && val[1] == '.' && val[2] == '0' {
				out.JSONRPC = "2.0"
			} else {
				out.JSONRPC = string(val)
			}
			i = valStart + vq + 1
		case "method":
			if i >= len(data) || data[i] != '"' {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
			valStart := i + 1
			vq := bytes.IndexByte(data[valStart:], '"')
			if vq < 0 {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
			val := data[valStart : valStart+vq]
			for _, c := range val {
				if c == '\\' || c < 0x20 {
					var req rpcRequest
					return req, json.Unmarshal(data, &req)
				}
			}
			out.Method = internMCPMethod(val)
			i = valStart + vq + 1
		case "id":
			valStart := i
			end, ok := scanMCPJSONValue(data, i)
			if !ok {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
			out.ID = data[valStart:end]
			i = end
		case "params":
			valStart := i
			end, ok := scanMCPJSONValue(data, i)
			if !ok {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
			out.Params = data[valStart:end]
			i = end
		default:
			end, ok := scanMCPJSONValue(data, i)
			if !ok {
				var req rpcRequest
				return req, json.Unmarshal(data, &req)
			}
			i = end
		}
		i = skipMCPJSONSpace(data, i)
		if i >= len(data) {
			var req rpcRequest
			return req, json.Unmarshal(data, &req)
		}
		if data[i] == ',' {
			i = skipMCPJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipMCPJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var req rpcRequest
		return req, json.Unmarshal(data, &req)
	}
}

type mcpToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func unmarshalToolCallParams(data []byte) (mcpToolCallParams, error) {
	i := skipMCPJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var p mcpToolCallParams
		return p, json.Unmarshal(data, &p)
	}
	i = skipMCPJSONSpace(data, i+1)
	var out mcpToolCallParams
	if i < len(data) && data[i] == '}' {
		if skipMCPJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var p mcpToolCallParams
		return p, json.Unmarshal(data, &p)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			var p mcpToolCallParams
			return p, json.Unmarshal(data, &p)
		}
		keyStart := i + 1
		q := bytes.IndexByte(data[keyStart:], '"')
		if q < 0 {
			var p mcpToolCallParams
			return p, json.Unmarshal(data, &p)
		}
		key := data[keyStart : keyStart+q]
		for _, c := range key {
			if c == '\\' || c < 0x20 {
				var p mcpToolCallParams
				return p, json.Unmarshal(data, &p)
			}
		}
		i = skipMCPJSONSpace(data, keyStart+q+1)
		if i >= len(data) || data[i] != ':' {
			var p mcpToolCallParams
			return p, json.Unmarshal(data, &p)
		}
		i = skipMCPJSONSpace(data, i+1)
		switch string(key) {
		case "name":
			if i >= len(data) || data[i] != '"' {
				var p mcpToolCallParams
				return p, json.Unmarshal(data, &p)
			}
			valStart := i + 1
			vq := bytes.IndexByte(data[valStart:], '"')
			if vq < 0 {
				var p mcpToolCallParams
				return p, json.Unmarshal(data, &p)
			}
			val := data[valStart : valStart+vq]
			for _, c := range val {
				if c == '\\' || c < 0x20 {
					var p mcpToolCallParams
					return p, json.Unmarshal(data, &p)
				}
			}
			out.Name = string(val)
			i = valStart + vq + 1
		case "arguments":
			valStart := i
			end, ok := scanMCPJSONValue(data, i)
			if !ok {
				var p mcpToolCallParams
				return p, json.Unmarshal(data, &p)
			}
			out.Arguments = data[valStart:end]
			i = end
		default:
			end, ok := scanMCPJSONValue(data, i)
			if !ok {
				var p mcpToolCallParams
				return p, json.Unmarshal(data, &p)
			}
			i = end
		}
		i = skipMCPJSONSpace(data, i)
		if i >= len(data) {
			var p mcpToolCallParams
			return p, json.Unmarshal(data, &p)
		}
		if data[i] == ',' {
			i = skipMCPJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipMCPJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var p mcpToolCallParams
		return p, json.Unmarshal(data, &p)
	}
}

func encodeRPCResponseToBuf(buf *bytes.Buffer, resp rpcResponse) error {
	if resp.Error == nil {
		switch res := resp.Result.(type) {
		case json.RawMessage:
			if len(res) > 0 {
				buf.Grow(len(res) + len(resp.ID) + 40)
				buf.WriteString(`{"jsonrpc":"2.0"`)
				if id := bytes.TrimSpace(resp.ID); len(id) > 0 {
					buf.WriteString(`,"id":`)
					buf.Write(id)
				}
				buf.WriteString(`,"result":`)
				buf.Write(res)
				buf.WriteString("}\n")
				return nil
			}
		case mcpEmptyObject:
			buf.WriteString(`{"jsonrpc":"2.0"`)
			if id := bytes.TrimSpace(resp.ID); len(id) > 0 {
				buf.WriteString(`,"id":`)
				buf.Write(id)
			}
			buf.WriteString(",\"result\":{}}\n")
			return nil
		case mcpToolCallResult:
			c := res.Content[0]
			buf.Grow(len(resp.ID) + len(c.Type) + len(c.Text) + 88)
			buf.WriteString(`{"jsonrpc":"2.0"`)
			if id := bytes.TrimSpace(resp.ID); len(id) > 0 {
				buf.WriteString(`,"id":`)
				buf.Write(id)
			}
			buf.WriteString(`,"result":{"content":[{"type":`)
			writeMCPJSONString(buf, c.Type)
			buf.WriteString(`,"text":`)
			writeMCPJSONString(buf, c.Text)
			if res.IsError {
				buf.WriteString("}],\"isError\":true}}\n")
			} else {
				buf.WriteString("}],\"isError\":false}}\n")
			}
			return nil
		case mcpInitializeResult:
			buf.Grow(len(resp.ID) + len(res.ProtocolVersion) + len(res.ServerInfo.Name) + len(res.ServerInfo.Version) + 128)
			buf.WriteString(`{"jsonrpc":"2.0"`)
			if id := bytes.TrimSpace(resp.ID); len(id) > 0 {
				buf.WriteString(`,"id":`)
				buf.Write(id)
			}
			buf.WriteString(`,"result":{"protocolVersion":`)
			writeMCPJSONString(buf, res.ProtocolVersion)
			buf.WriteString(`,"capabilities":{"tools":{}},"serverInfo":{"name":`)
			writeMCPJSONString(buf, res.ServerInfo.Name)
			buf.WriteString(`,"version":`)
			writeMCPJSONString(buf, res.ServerInfo.Version)
			buf.WriteString("}}}\n")
			return nil
		}
		return json.NewEncoder(buf).Encode(resp)
	}
	var numBuf [24]byte
	buf.Grow(len(resp.ID) + len(resp.Error.Message) + 72)
	buf.WriteString(`{"jsonrpc":"2.0"`)
	if id := bytes.TrimSpace(resp.ID); len(id) > 0 {
		buf.WriteString(`,"id":`)
		buf.Write(id)
	}
	buf.WriteString(`,"error":{"code":`)
	buf.Write(strconv.AppendInt(numBuf[:0], int64(resp.Error.Code), 10))
	buf.WriteString(`,"message":`)
	writeMCPJSONString(buf, resp.Error.Message)
	buf.WriteString("}}\n")
	return nil
}

func readRPCFrame(br *bufio.Reader, maxBytes int) ([]byte, error) {
	zzSet(maxBytes <= 0, &maxBytes, defaultMaxRPCFrameBytes)
	var buf []byte
	overflow := false
	for {
		chunk, err := br.ReadSlice('\n')
		part := chunk
		if !errors.Is(err, bufio.ErrBufferFull) {
			part = bytes.TrimRight(chunk, "\r\n")
			if buf == nil && !overflow && (err == nil || errors.Is(err, io.EOF)) {
				if len(part) > maxBytes {
					return nil, errRPCFrameTooLarge
				}
				if len(part) == 0 {
					if errors.Is(err, io.EOF) {
						return nil, io.EOF
					}
					return nil, nil
				}
				out := make([]byte, len(part))
				copy(out, part)
				return out, nil
			}
		}
		if !overflow {
			if len(buf)+len(part) > maxBytes {
				overflow, buf = true, nil
			} else if len(part) > 0 {
				buf = append(buf, part...)
			}
		}
		if err == nil {
			if overflow {
				return nil, errRPCFrameTooLarge
			}
			return buf, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if overflow {
				return nil, errRPCFrameTooLarge
			}
			if len(buf) > 0 {
				return buf, nil
			}
			return nil, io.EOF
		}
		return nil, err
	}
}
var rpcIntIDTable = func() [257]string {
	var t [257]string
	for i := range t {
		t[i] = "r:" + strconv.Itoa(i)
	}
	return t
}()

func canonicalRPCID(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (len(trimmed) == 4 && trimmed[0] == 'n' && trimmed[1] == 'u' && trimmed[2] == 'l' && trimmed[3] == 'l') {
		return "", false
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		simpleASCII := true
		for i := 1; i < len(trimmed)-1; i++ {
			b := trimmed[i]
			if b < 0x20 || b >= 0x80 || b == '"' || b == '\\' {
				simpleASCII = false
				break
			}
		}
		if simpleASCII {
			return "s:" + string(trimmed[1:len(trimmed)-1]), true
		}
	} else if isCompactJSONInt(trimmed) {
		if len(trimmed) <= 3 && trimmed[0] != '-' {
			v := 0
			for _, c := range trimmed {
				v = v*10 + int(c-'0')
			}
			if v < len(rpcIntIDTable) {
				return rpcIntIDTable[v], true
			}
		}
		return "r:" + string(trimmed), true
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return "s:" + s, true
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return "r:" + buf.String(), true
	}
	return "r:" + string(trimmed), true
}

func isCompactJSONInt(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	i := 0
	if b[0] == '-' {
		i = 1
		if len(b) == 1 {
			return false
		}
	}
	if b[i] == '0' {
		return i+1 == len(b)
	}
	if b[i] < '1' || b[i] > '9' {
		return false
	}
	for i++; i < len(b); i++ {
		if b[i] < '0' || b[i] > '9' {
			return false
		}
	}
	return true
}
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	maxBytes := s.maxFrameBytes
	zzSet(maxBytes <= 0, &maxBytes, defaultMaxRPCFrameBytes)
	maxConc := s.maxConcurrent
	zzSet(maxConc <= 0, &maxConc, defaultMaxConcurrentRPC)
	serveCtx, serveCancel := context.WithCancel(ctx)
	defer serveCancel()
	defer func() { _ = s.Close() }()
	br, sem := bufio.NewReaderSize(r, 64*1024), make(chan struct{}, maxConc)
	var writeMu, writeErrMu sync.Mutex
	var writeErr error
	recordWriteErr := func(err error) {
		if err == nil {
			return
		}
		writeErrMu.Lock()
		zzSet(writeErr == nil, &writeErr, err)
		writeErrMu.Unlock()
		serveCancel()
	}
	writeResp := func(resp rpcResponse) error {
		buf := mcpRespBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		err := encodeRPCResponseToBuf(buf, resp)
		if err == nil {
			writeMu.Lock()
			_, err = w.Write(buf.Bytes())
			writeMu.Unlock()
		}
		if buf.Cap() <= 64*1024 {
			buf.Reset()
			mcpRespBufPool.Put(buf)
		}
		return err
	}
	type inFlightReq struct {
		cancel context.CancelFunc
	}
	var inFlightMu sync.Mutex
	inFlight := make(map[string][]*inFlightReq)
	registerInFlight := func(idKey string, entry *inFlightReq) {
		inFlightMu.Lock()
		inFlight[idKey] = append(inFlight[idKey], entry)
		inFlightMu.Unlock()
	}
	unregisterInFlight := func(idKey string, entry *inFlightReq) {
		inFlightMu.Lock()
		list := inFlight[idKey]
		for i, cur := range list {
			if cur == entry {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(inFlight, idKey)
		} else {
			inFlight[idKey] = list
		}
		inFlightMu.Unlock()
	}
	cancelInFlight := func(rawParams json.RawMessage) {
		var params struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(rawParams, &params) != nil {
			return
		}
		idKey, ok := canonicalRPCID(params.RequestID)
		if !ok {
			return
		}
		inFlightMu.Lock()
		entries := append([]*inFlightReq(nil), inFlight[idKey]...)
		inFlightMu.Unlock()
		for _, entry := range entries {
			entry.cancel()
		}
	}
	type frameResult struct {
		raw []byte
		err error
	}
	frameCh, done := make(chan frameResult), make(chan struct{})
	defer close(done)
	go func() {
		for {
			raw, err := readRPCFrame(br, maxBytes)
			select {
			case frameCh <- frameResult{raw: raw, err: err}:
			case <-done:
				return
			}
			if err != nil && !errors.Is(err, errRPCFrameTooLarge) {
				return
			}
		}
	}()
	var wg sync.WaitGroup
	var readErr error
readLoop:
	for {
		if serveCtx.Err() != nil {
			break
		}
		var res frameResult
		select {
		case <-serveCtx.Done():
			break readLoop
		case res = <-frameCh:
		}
		rawLine, err := res.raw, res.err
		if errors.Is(err, io.EOF) {
			break
		}
		if serveCtx.Err() != nil {
			break
		}
		if errors.Is(err, errRPCFrameTooLarge) {
			if encErr := writeResp(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32600, Message: fmt.Sprintf("request exceeds maximum frame size (%d bytes)", maxBytes)}}); encErr != nil {
				recordWriteErr(encErr)
				break
			}
			continue
		}
		if err != nil {
			readErr = err
			serveCancel()
			break
		}
		trimmed := bytes.TrimSpace(rawLine)
		if len(trimmed) == 0 {
			continue
		}
		req, err := unmarshalRPCRequest(trimmed)
		if err != nil {
			if encErr := writeResp(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}}); encErr != nil {
				recordWriteErr(encErr)
				break
			}
			continue
		}
		idKey, hasID := canonicalRPCID(req.ID)
		if !hasID {
			if req.Method == "notifications/cancelled" {
				cancelInFlight(req.Params)
			}
			continue
		}
		reqCtx, reqCancel := context.WithCancel(serveCtx)
		entry := &inFlightReq{cancel: reqCancel}
		registerInFlight(idKey, entry)
		wg.Add(1)
		go func(req rpcRequest, idKey string, entry *inFlightReq, reqCtx context.Context, reqCancel context.CancelFunc) {
			defer wg.Done()
			defer reqCancel()
			defer unregisterInFlight(idKey, entry)
			if req.Method != "ping" {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-reqCtx.Done():
					return
				}
			}
			resp := s.handle(reqCtx, req)
			if reqCtx.Err() != nil {
				return
			}
			if werr := writeResp(resp); werr != nil {
				recordWriteErr(werr)
			}
		}(req, idKey, entry, reqCtx, reqCancel)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	writeErrMu.Lock()
	werr := writeErr
	writeErrMu.Unlock()
	if werr != nil {
		return werr
	}
	return readErr
}
func (s *Server) handle(ctx context.Context, req rpcRequest) (resp rpcResponse) {
	defer func() {
		if r := recover(); r != nil {
			id := req.ID
			if len(id) == 0 {
				id = json.RawMessage("null")
			}
			resp = rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32603, Message: fmt.Sprintf("internal error: %v", r)}}
		}
	}()
	switch req.Method {
	case "initialize":
		ver := strings.TrimSpace(protocol.AppVersion)
		ver = cmp.Or(ver, "0.1.0")
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: mcpInitializeResult{ProtocolVersion: "2024-11-05", Capabilities: mcpCapabilities{}, ServerInfo: mcpServerInfo{Name: config.MCPServerName, Version: ver}}}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: mcpEmptyObject{}}
	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: s.visibleToolsJSONAny(ctx)}
	case "tools/call":
		params, err := unmarshalToolCallParams(req.Params)
		if err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid tools/call params"}}
		}
		text, isErr := s.callTool(ctx, params.Name, params.Arguments)
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: mcpToolCallResult{Content: [1]mcpTextContent{{Type: "text", Text: text}}, IsError: isErr}}
	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: fmt.Sprintf("method %q not found", req.Method)}}
	}
}
func toolDefinitions() []map[string]any {
	defs := []map[string]any{{"name": "send_message", "description": "Send a visible message (text, images, or files) to the user. Use for media or mid-turn updates; final plain text auto-delivers unless no tools ran after the last outbound (NO_REPLY = silent).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string", "description": "Markdown text for user (send local images via images param). Optional if images/files set."}, "images": map[string]any{"type": "array", "description": "Images to attach (paths or {path,alt}).", "items": map[string]any{"anyOf": []map[string]any{{"type": "string"}, {"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string", "description": "Local image path."}, "alt": map[string]any{"type": "string", "description": "Alt text."}}, "required": []string{"path"}}}}}, "files": map[string]any{"type": "array", "description": "Files to attach (paths or {path,name}).", "items": map[string]any{"anyOf": []map[string]any{{"type": "string"}, {"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string", "description": "Local file path."}, "name": map[string]any{"type": "string", "description": "Display filename."}}, "required": []string{"path"}}}}}}}}, {"name": "list_bots", "description": "List active Pebble bots (id, name, tag, description; live team roster).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}, {"name": "list_devices", "description": "List devices (online, specs, load, perms, harnesses, workspaces). restrictWorkspaces/ask enforces folders.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}, {"name": "message_bot", "description": "Send a message/task to another Pebble bot (list_bots for IDs). Use async=true for multi-step work (default replyDelivery='wake' wakes you when done; pass replyDelivery='record' to log silently); notifyUser=true if target must inform/ask the user.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"botId": map[string]any{"type": "string", "description": "Target bot ID."}, "message": map[string]any{"type": "string", "description": "Message or task text."}, "async": map[string]any{"type": "boolean", "description": "Run asynchronously as background task."}, "notifyUser": map[string]any{"type": "boolean", "description": "Deliver reply to user chat (default false)."}, "mode": map[string]any{"type": "string", "enum": []string{"queue", "steer"}, "description": "Delivery mode when busy ('queue'|'steer')."}, "replyDelivery": map[string]any{"type": "string", "enum": []string{"wake", "record"}, "description": "Async/steer reply delivery: 'wake' (default, wakes caller with reply) or 'record' (record to timeline silently without waking caller)."}}, "required": []string{"botId", "message"}}}, {"name": "node_exec", "description": "Run shell command on Mesh node ('exec' perm). Call list_devices first: auto/plan allows valid cwd unless restrictWorkspaces=true; ask/restricted requires authorized folders (prompts approval). Use desktop_task for GUI, task_spawn for coding.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"nodeId": map[string]any{"type": "string", "description": "Optional target node ID. Omit when only one remote node is connected."}, "command": map[string]any{"type": "string", "description": "Shell command to run on the remote computer."}, "cwd": map[string]any{"type": "string", "description": "Optional working directory on the remote computer (supports ~/)."}, "timeoutSec": map[string]any{"type": "integer", "description": "Optional timeout in seconds (default 60, max 300)."}}, "required": []string{"command"}}}, {"name": "node_file", "description": "Read/write/list files on remote node ('files' perm; plan blocks writes). Call list_devices: auto/plan allows valid paths unless restrictWorkspaces=true; ask/restricted requires authorized folders (prompts approval).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"nodeId": map[string]any{"type": "string", "description": "Optional target node ID. Omit when only one remote node is connected."}, "op": map[string]any{"type": "string", "enum": []string{"read", "write", "list"}, "description": "Operation: read, write, or list."}, "path": map[string]any{"type": "string", "description": "File or directory path on the remote computer (supports ~/)."}, "content": map[string]any{"type": "string", "description": "File content to write (for op='write')."}, "append": map[string]any{"type": "boolean", "description": "Append instead of overwriting (for op='write')."}}, "required": []string{"op", "path"}}}, {"name": "desktop_task", "description": "Delegate local/remote desktop GUI or browser work to a computer-use worker. State the full end-to-end goal directly; pass async=true (default delivery='wake') for multi-step/UI flows. Worker follows 3-tier login (Vault, request_secret, request_takeover only for real blockers) via request_secret, request_takeover, and send_card.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"goal": map[string]any{"type": "string", "description": "End-to-end GUI/browser goal."}, "mode": map[string]any{"type": "string", "enum": []string{"desktop", "browser"}, "description": "'desktop' (default) or 'browser'."}, "nodeId": map[string]any{"type": "string", "description": "Target desktop ('local', 'virtual:<slot>', node ID)."}, "app": map[string]any{"type": "string", "description": "Target app name."}, "async": map[string]any{"type": "boolean", "description": "Run in background and return taskId (recommended true for UI flows)."}, "delivery": map[string]any{"type": "string", "enum": []string{"wake", "receipt", "silent"}, "description": "Async delivery ('wake' default)."}}, "required": []string{"goal"}}}, {"name": "request_takeover", "description": "Tier 3 handoff in Remote Desktop only for any visual, hardware, or interactive screen blocker (QR, CAPTCHA, passkey, SSO/push verification, un-automatable OTP, OS prompts, payment) or takeover_requested. For passwords/OTP, check Vault and call request_secret first. End your turn right after calling this; resumes on 'Done & Resume AI'.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"reason": map[string]any{"type": "string", "description": "What the user should do on screen."}, "nodeId": map[string]any{"type": "string", "description": "Target desktop ('local', 'virtual:<slot>', node ID)."}, "app": map[string]any{"type": "string", "description": "App involved."}}, "required": []string{"reason"}}}, {"name": "revoke_takeover", "description": "Revoke a pending manual takeover on a child task and redirect it on its current page. Coordinator-only.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"instruction": map[string]any{"type": "string", "description": "New instruction for the resumed task."}, "taskId": map[string]any{"type": "string", "description": "Waiting task ID."}, "takeoverId": map[string]any{"type": "string", "description": "Pending takeover ID."}}, "required": []string{"instruction"}}}, {"name": "request_secret", "description": "Tier 2 credential card (check Vault first): request credentials privately out of chat/LLM context. Call this whenever a step needs credentials instead of takeover. Pass vaultItemId for Vault items, forcePrompt=true to retry wrong creds. Writes 0600 file or secretRef; revoke via `pebble secret revoke <secretId>`. If status='pending', end turn to resume.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"label": map[string]any{"type": "string", "description": "Card title (required unless value set)."}, "reason": map[string]any{"type": "string", "description": "Why needed."}, "preset": map[string]any{"type": "string", "enum": []string{"website_login", "terminal_secret", "otp", "api_token", "personal_info"}, "description": "Card preset."}, "delivery": map[string]any{"type": "string", "enum": []string{"file", "secretRef"}, "description": "'file' (0600 temp file) or 'secretRef'."}, "nodeId": map[string]any{"type": "string", "description": "Target node (default 'local')."}, "url": map[string]any{"type": "string", "description": "Login URL."}, "placeholder": map[string]any{"type": "string", "description": "Input placeholder."}, "multiline": map[string]any{"type": "boolean", "description": "Multiline input."}, "fields": map[string]any{"type": "array", "description": "1-8 fields.", "items": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"}, "kind": map[string]any{"type": "string", "enum": []string{"username", "email", "password", "otp", "token", "text"}}, "secret": map[string]any{"type": "boolean", "description": "Mask input (false for username/email/text, true for password/otp/token)."}, "placeholder": map[string]any{"type": "string"}, "value": map[string]any{"type": "string", "description": "Prefill non-secret field."}, "defaultValue": map[string]any{"type": "string"}, "required": map[string]any{"type": "boolean"}}, "required": []string{"name"}}}, "ttlSec": map[string]any{"type": "integer", "description": "TTL seconds (default 1800)."}, "value": map[string]any{"type": "string", "description": "Store pasted secret into 0600 file."}, "clientRequestId": map[string]any{"type": "string", "description": "Idempotency key."}, "allowTakeover": map[string]any{"type": "boolean", "description": "Show takeover fallback."}, "vaultSave": map[string]any{"type": "string", "enum": []string{"auto", "default_on", "default_off", "off"}, "description": "Save to Vault toggle."}, "vaultItemId": map[string]any{"type": "string", "description": "Existing Vault item ID (vlt_...)."}, "forcePrompt": map[string]any{"type": "boolean", "description": "Force user prompt for updated credentials."}}}}, {"name": "recall_session", "description": "Read sliced messages from a prior or active session (default 'previous', last 20). Call after rotation or when earlier messages are referenced.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"sessionId": map[string]any{"type": "string", "description": "Session ID, 'previous', or 'active'."}, "botId": map[string]any{"type": "string", "description": "Target bot ID."}, "tail": map[string]any{"type": "integer", "description": "Last N messages (default 20, max 100)."}, "offset": map[string]any{"type": "integer", "description": "Forward pagination offset."}, "limit": map[string]any{"type": "integer", "description": "Page size (default 20, max 100)."}, "query": map[string]any{"type": "string", "description": "Keyword filter."}, "maxChars": map[string]any{"type": "integer", "description": "Max chars per message (default 2000)."}, "messageId": map[string]any{"type": "string", "description": "Full text of clipped message ID."}}}}, {"name": "search_history", "description": "Full-text search across historical and active sessions before asking users to repeat past context; follow up with recall_session(sessionId).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string", "description": "Search query."}, "botId": map[string]any{"type": "string", "description": "Target bot ID ('*' for all)."}, "limit": map[string]any{"type": "integer", "description": "Max snippets (default 10, max 100)."}, "before": map[string]any{"type": "string", "description": "ISO-8601 upper bound."}, "after": map[string]any{"type": "string", "description": "ISO-8601 lower bound."}, "sessionId": map[string]any{"type": "string", "description": "Session ID filter."}, "maxChars": map[string]any{"type": "integer", "description": "Max chars per excerpt (default 320)."}}, "required": []string{"query"}}}, {"name": "list_intranet_services", "description": "List active local web services across this device and online Mesh peers (owner target + port), plus local port-forward rules for cross-device testing.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"force": map[string]any{"type": "boolean", "description": "If true, bypass the short discovery cache and rescan immediately."}}}}, {"name": "open_stage", "description": "Submit a Stage tab + jump card (autoOpen=false default).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", "enum": protocol.StageKinds(), "description": "Stage tab kind to submit."}, "path": map[string]any{"type": "string", "description": "Workspace-relative file path (for kind='file' or 'files')."}, "taskId": map[string]any{"type": "string", "description": "Child BotTask ID (for kind='task')."}, "rippleId": map[string]any{"type": "string", "description": "Ripple ID (for kind='ripple')."}, "terminalId": map[string]any{"type": "string", "description": "Stage terminal session ID (for kind='terminal')."}, "title": map[string]any{"type": "string", "description": "Optional custom tab title."}, "subtitle": map[string]any{"type": "string", "description": "Optional short subtitle shown on the chat jump card."}, "url": map[string]any{"type": "string", "description": "Optional URL (for kind='browser' e.g. 'http://localhost:5173', or 'artifact')."}, "target": map[string]any{"type": "string", "description": "Device ID for desktop/browser ('local', 'host:<id>')."}, "autoOpen": map[string]any{"type": "boolean", "description": "Switch to fullscreen Stage immediately (default false)."}, "pin": map[string]any{"type": "boolean", "description": "Pin file to Workspace (kind='file')."}}, "required": []string{"kind"}}}, {"name": "pin_artifact", "description": "Pin, update, unpin, or list files in this Bot's Pinned Artifacts panel (synced across devices; re-pinning updates in place).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"action": map[string]any{"type": "string", "enum": []string{"pin", "unpin", "list"}, "description": "Operation: 'pin' (default), 'unpin', or 'list'."}, "path": map[string]any{"type": "string", "description": "Workspace-relative file path (required for pin/unpin)."}, "title": map[string]any{"type": "string", "description": "Optional display title (defaults to filename)."}}}}, {"name": "send_card", "description": "Post an interactive card: kind='settings' with settings:[{key,value,target?}] (+ scope/targetHost) for Pebble settings, or kind='choice' or 'confirm' for decisions.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"settings", "confirm", "choice", "config", "info"}, "description": "Card kind (auto: 'settings' if settings[], else 'confirm')."}, "badge": map[string]any{"type": "string", "description": "Eyebrow label."}, "title": map[string]any{"type": "string", "description": "Short card headline."}, "description": map[string]any{"type": "string", "description": "Brief note."}, "scope": map[string]any{"type": "string", "enum": []string{"global", "host", "bot"}, "description": "Settings scope (auto-inferred)."}, "targetHost": map[string]any{"type": "string", "description": "Target host ID/name (e.g. mac-mini) for host settings."}, "deviceId": map[string]any{"type": "string", "description": "Alias for targetHost."}, "nodeId": map[string]any{"type": "string", "description": "Alias for targetHost."}, "settings": map[string]any{"type": "array", "description": "Pebble setting rows. Keys: " + protocol.CardSettingKeysDescription() + ".", "items": map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string", "description": "Setting key."}, "value": map[string]any{"description": "Proposed value."}, "target": map[string]any{"type": "string", "description": "Bot ID or host ID/name."}, "label": map[string]any{"type": "string", "description": "Optional row label."}, "harness": map[string]any{"type": "string", "description": "Optional harness ID."}}, "required": []string{"key", "value"}}}, "fields": map[string]any{"type": "array", "description": "Read-only metadata rows.", "items": map[string]any{"type": "object", "properties": map[string]any{"label": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}, "mono": map[string]any{"type": "boolean"}}, "required": []string{"label", "value"}}}, "options": map[string]any{"type": "array", "description": "Selectable choices.", "items": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "badge": map[string]any{"type": "string"}, "payload": map[string]any{"type": "object"}}, "required": []string{"id", "label"}}}, "selectedOption": map[string]any{"type": "string", "description": "Pre-selected option ID."}, "actions": map[string]any{"type": "array", "description": "Action buttons (default Dismiss + Apply for settings).", "items": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"}, "style": map[string]any{"type": "string", "enum": []string{"primary", "secondary", "danger"}}, "kind": map[string]any{"type": "string", "enum": []string{"apply_settings", "confirm", "dismiss", "set_desktop_worker", "update_bot_model", "set_default_models"}}, "payload": map[string]any{"type": "object"}}, "required": []string{"id", "label"}}}, "wakeOnResolve": map[string]any{"type": "boolean", "description": "Wake bot on confirm (default true)."}, "continuePrompt": map[string]any{"type": "string", "description": "Instruction appended on confirm wakeup."}}, "required": []string{"title"}}}, {"name": "task_spawn", "description": "1 feature/fix = 1 task (no layer split); >=3 parallel -> ripple_start. Approved work: spawn parallel tasks now (not memo/verbal Waves), chain via dependsOn, return task IDs. ## Cluster Nodes/list_devices for specs/load; requires=[darwin|linux|gpu] or omit deviceId to scatter. Pass full end-to-end objective, delivery='wake', yield; uses request_secret, request_takeover, and send_card. Land to main+cleanup via task_diff/task_land.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"botId": map[string]any{"type": "string", "description": "Target bot ID (default: self)."}, "title": map[string]any{"type": "string", "description": "Short task title."}, "prompt": map[string]any{"type": "string", "description": "End-to-end instructions."}, "kind": map[string]any{"type": "string", "enum": []string{"worker", "desktop"}, "description": "Task kind (default: worker)."}, "deviceId": map[string]any{"type": "string", "description": "Target device/desktop ID (default: local)."}, "workspaceId": map[string]any{"type": "string", "description": "Authorized workspace ID on remote device."}, "projectId": map[string]any{"type": "string", "description": "Synced project ID."}, "fromRef": map[string]any{"type": "string", "description": "Starting Git ref for worktree."}, "branch": map[string]any{"type": "string", "description": "Worktree Git branch (default pebble/<slug>-<id>)."}, "isolation": map[string]any{"type": "string", "enum": []string{"current", "worktree", "temp_dir"}, "description": "Code isolation (external Git repos default to worktree)."}, "includeDirty": map[string]any{"type": "boolean", "description": "Copy uncommitted changes into worktree (default false)."}, "setupCmd": map[string]any{"type": "string", "description": "Bootstrap command in new worktree."}, "harness": map[string]any{"type": "string", "description": "Harness override."}, "model": map[string]any{"type": "string", "description": "Model override."}, "permissionMode": map[string]any{"type": "string", "enum": []string{"auto", "ask", "plan"}, "description": "Permission mode override."}, "workdir": map[string]any{"type": "string", "description": "Working dir (remote whitelist only when restrictWorkspaces=true or mode=ask)."}, "delivery": map[string]any{"type": "string", "enum": []string{"wake", "receipt", "silent"}, "description": "Completion delivery (default 'wake'; dev/worktree/project tasks enforce 'wake' unless allowNonWake=true)."}, "allowNonWake": map[string]any{"type": "boolean", "description": "Explicitly allow receipt/silent delivery on dev/worktree/project tasks (default false)."}, "dependsOn": map[string]any{"type": "array", "description": "Parent task IDs to auto-relay after (not verbal Waves).", "items": map[string]any{"type": "string"}}, "requires": map[string]any{"type": "array", "description": "Optional capability tags required on target peer (e.g. ['darwin'], ['linux'], ['gpu']).", "items": map[string]any{"type": "string"}}, "parentTaskId": map[string]any{"type": "string", "description": "Parent task ID."}}, "required": []string{"prompt"}}}, {"name": "task_status", "description": "Inspect a specific BotTask on demand (or list tasks for a bot) when the user asks or after a wake callback. Rely on delivery='wake' or wakeup_schedule for completion notifications.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Task ID to inspect. If omitted, lists tasks for botId."}, "botId": map[string]any{"type": "string", "description": "Bot ID when listing tasks (defaults to this bot)."}, "kind": map[string]any{"type": "string", "description": "Optional kind filter when listing (worker|routine|desktop)."}, "status": map[string]any{"type": "string", "description": "Optional status filter when listing."}, "rippleId": map[string]any{"type": "string", "description": "Optional Ripple ID filter when listing tasks."}, "limit": map[string]any{"type": "integer", "description": "Maximum number of tasks to return (default 50)."}}}}, {"name": "task_read", "description": "Read a BotTask's details, output, and sequenced event log.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Task ID to read."}, "afterSeq": map[string]any{"type": "integer", "description": "Return events with seq > afterSeq."}, "limit": map[string]any{"type": "integer", "description": "Maximum number of events to return (default 200)."}}, "required": []string{"taskId"}}}, {"name": "task_send", "description": "Send a follow-up message to an existing BotTask, preserving its runtime session.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Target task ID."}, "message": map[string]any{"type": "string", "description": "Follow-up message for the task."}, "mode": map[string]any{"type": "string", "enum": []string{"queue", "steer"}, "description": "Optional delivery mode when the task is running. Default is 'queue'. Use 'steer' to inject at the next tool boundary (or front of queue if steering is unsupported)."}}, "required": []string{"taskId", "message"}}}, {"name": "task_cancel", "description": "Cancel an active or queued BotTask.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Task ID to cancel."}}, "required": []string{"taskId"}}}, {"name": "task_keep_waiting", "description": "Extend stall/timeout monitoring for a suspected-stalled BotTask by a fixed 15-minute window (no stepped backoff) ONLY after inspecting actual progress (task_read, logs, workspace, or host process). Requires concrete verification evidence in 'reason' (blank/generic reasons are rejected). On check #1 for a healthy long-running task, end your turn with ONLY NO_REPLY to stay silent. On consecutive check #2+ (30m+ with no new progress), do NOT blindly extend — diagnose and switch to a better approach (e.g. async wakeup_schedule instead of blocking on external CI) unless optimization is genuinely impossible.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Task ID to keep waiting on."}, "extendMinutes": map[string]any{"type": "integer", "description": "Optional minutes to extend the stall monitoring window (1-120; omit for fixed 15-minute default)."}, "reason": map[string]any{"type": "string", "description": "Required concrete verification evidence stating what you inspected (task_read output, logs, process, or workspace changes) and why the task is genuinely progressing."}}, "required": []string{"taskId", "reason"}}}, {"name": "task_diff", "description": "Inspect the git diff and changed files produced by a BotTask.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Task ID to inspect."}}, "required": []string{"taskId"}}}, {"name": "task_land", "description": "Land a BotTask's isolated worktree changes. For verified work not held for review, pass landToMain=true and removeWorktree=true to merge directly to main and remove the worktree so branches are not left dangling (default false commits onto the task's preserved branch without dirtying main).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Task ID whose worktree changes should be landed."}, "removeWorktree": map[string]any{"type": "boolean", "description": "Remove the temporary worktree directory after landing cleanly (recommended true once verified and no follow-up turns are needed; default false)."}, "landToMain": map[string]any{"type": "boolean", "description": "Apply standalone task changes directly onto the main project checkout (recommended true once verified unless explicitly held for review; default false commits onto the task's preserved branch)."}, "commitMessage": map[string]any{"type": "string", "description": "Optional commit message when committing changes onto the task or target branch."}}, "required": []string{"taskId"}}}, {"name": "task_rollback", "description": "Roll back a BotTask's changes and optionally remove its isolated worktree.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Task ID to roll back."}, "removeWorktree": map[string]any{"type": "boolean", "description": "Remove the isolated worktree and branch."}}, "required": []string{"taskId"}}}, {"name": "task_update", "description": "Update an existing BotTask's harness, model, or permissionMode override.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string", "description": "Target task ID."}, "harness": map[string]any{"type": "string", "description": "Optional new harness override."}, "model": map[string]any{"type": "string", "description": "Optional new model override."}, "permissionMode": map[string]any{"type": "string", "enum": []string{"auto", "ask", "plan"}, "description": "Optional new permission mode."}}, "required": []string{"taskId"}}}, {"name": "task_approve", "description": "Approve or reject a pending tool permission request for a child BotTask (when CoordinatorCanApprove is enabled). Escalate risky or uncertain requests to the user via send_card(kind='confirm') or leave them pending; use decision='reject' only after explicit user rejection.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"approvalId": map[string]any{"type": "string", "description": "Pending approval ID."}, "decision": map[string]any{"type": "string", "enum": []string{"allow_once", "allow_always", "reject"}, "description": "Approval decision."}, "optionId": map[string]any{"type": "string", "description": "Optional protocol option ID."}, "reason": map[string]any{"type": "string", "description": "Optional reason (especially for reject)."}}, "required": []string{"approvalId", "decision"}}}, {"name": "ripple_start", "description": "Start 1 Ripple board (members, dependsOn DAG, cross-repo) for >=3 parallel independent/epic tasks (keep 1 feature in 1 task_spawn); prefer landToMain=true.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"botId": map[string]any{"type": "string", "description": "Bot ID (default self)."}, "title": map[string]any{"type": "string", "description": "Short title (required if goal omitted)."}, "goal": map[string]any{"type": "string", "description": "Overall goal (required if title omitted)."}, "workdir": map[string]any{"type": "string", "description": "Default workdir inherited by members."}, "deviceId": map[string]any{"type": "string", "description": "Default device ID (default local)."}, "projectId": map[string]any{"type": "string", "description": "Default project ID inherited by members."}, "workspaceId": map[string]any{"type": "string", "description": "Default remote workspace ID."}, "targetBranch": map[string]any{"type": "string", "description": "Default integration branch (auto pebble/<slug>-<id> unless landToMain=true)."}, "landToMain": map[string]any{"type": "boolean", "description": "Land verified edits onto main (recommended true unless held for review; default false)."}, "setupCmd": map[string]any{"type": "string", "description": "Bootstrap command for worktrees."}, "maxTurns": map[string]any{"type": "integer", "description": "Max total turns (default 80)."}, "stallTimeoutSec": map[string]any{"type": "integer", "description": "Stall threshold sec (default 60)."}, "openStage": map[string]any{"type": "boolean", "description": "Submit Stage jump card (default true)."}, "members": map[string]any{"type": "array", "description": "Optional batch members spawned immediately (pre-validated DAG before creation).", "items": map[string]any{"type": "object", "properties": map[string]any{"alias": map[string]any{"type": "string"}, "brief": map[string]any{"type": "string"}, "role": map[string]any{"type": "string", "enum": []string{"worker", "verifier", "reviewer"}}, "count": map[string]any{"type": "integer"}, "tasks": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "dependsOn": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Same-Ripple member aliases that must complete first."}, "workdir": map[string]any{"type": "string"}, "projectId": map[string]any{"type": "string"}, "deviceId": map[string]any{"type": "string"}, "workspaceId": map[string]any{"type": "string"}, "targetBranch": map[string]any{"type": "string"}, "landToMain": map[string]any{"type": "boolean"}, "branch": map[string]any{"type": "string"}, "fromRef": map[string]any{"type": "string"}, "isolation": map[string]any{"type": "string", "enum": []string{"current", "worktree", "temp_dir"}}, "includeDirty": map[string]any{"type": "boolean"}, "setupCmd": map[string]any{"type": "string"}, "harness": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"}, "permissionMode": map[string]any{"type": "string", "enum": []string{"auto", "ask", "plan"}}, "forkFrom": map[string]any{"type": "string"}, "timeoutSec": map[string]any{"type": "integer"}}, "required": []string{"alias"}}}}}}, {"name": "ripple_post", "description": "Post a public update, question, review, or decision onto the active Ripple's shared message board. Mention teammates with @alias (or @coordinator) to wake sleeping members.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string", "description": "Ripple ID (defaults to PEBBLE_RIPPLE_ID)."}, "body": map[string]any{"type": "string", "description": "Markdown post body; include @alias or @coordinator mentions to wake recipients."}, "kind": map[string]any{"type": "string", "enum": []string{"brief", "update", "question", "review", "decision"}, "description": "Optional post kind."}, "mentions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional explicit list of @aliases to wake."}}, "required": []string{"body"}}}, {"name": "ripple_read", "description": "Read the Ripple overview, members, and shared board posts.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string", "description": "Ripple ID (defaults to PEBBLE_RIPPLE_ID)."}, "afterSeq": map[string]any{"type": "integer", "description": "Return posts with seq > afterSeq."}, "limit": map[string]any{"type": "integer", "description": "Maximum number of posts to return (default 200)."}, "member": map[string]any{"type": "string", "description": "Optional alias filter."}}}}, {"name": "ripple_status", "description": "Get one Ripple by rippleId or list Ripples for a bot.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string"}, "botId": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer"}}}}, {"name": "ripple_add", "description": "Add worker/verifier/shard group to a Ripple for independent parallel work or epic/cross-repo modules (avoid splitting 1 normal feature by client/layer; supports dependsOn aliases and per-member repo/targetBranch) and post their brief. Remote (list_devices): authorized folders enforced only when restrictWorkspaces=true or mode=ask (prompts approval).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string"}, "alias": map[string]any{"type": "string"}, "role": map[string]any{"type": "string", "enum": []string{"worker", "verifier", "reviewer"}}, "brief": map[string]any{"type": "string", "description": "Public assignment brief (optional when tasks slices are provided)."}, "count": map[string]any{"type": "integer"}, "tasks": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "dependsOn": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Same-Ripple member aliases that must complete before this member runs."}, "harness": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"}, "isolation": map[string]any{"type": "string", "enum": []string{"current", "worktree", "temp_dir"}}, "includeDirty": map[string]any{"type": "boolean", "description": "Copy uncommitted main workspace changes into worker worktree (default false: starts from clean HEAD)."}, "workdir": map[string]any{"type": "string", "description": "Working dir (remote whitelist only when restrictWorkspaces=true or mode=ask)."}, "setupCmd": map[string]any{"type": "string", "description": "Optional shell command to bootstrap fresh worktrees (defaults to Ripple setupCmd)."}, "deviceId": map[string]any{"type": "string"}, "workspaceId": map[string]any{"type": "string"}, "projectId": map[string]any{"type": "string", "description": "Optional synced project ID."}, "fromRef": map[string]any{"type": "string", "description": "Optional starting Git ref for worktree handoff."}, "branch": map[string]any{"type": "string", "description": "Optional custom Git branch name for a single worker worktree."}, "targetBranch": map[string]any{"type": "string", "description": "Optional per-member integration branch override for cross-repo landing."}, "landToMain": map[string]any{"type": "boolean", "description": "Optional override to land this member onto its repo main checkout."}, "permissionMode": map[string]any{"type": "string", "enum": []string{"auto", "ask", "plan"}}, "forkFrom": map[string]any{"type": "string"}, "timeoutSec": map[string]any{"type": "integer"}}, "required": []string{"alias"}}}, {"name": "ripple_model", "description": "Switch a waiting or quota-paused Ripple member to a different model or harness while preserving context.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string"}, "alias": map[string]any{"type": "string"}, "harness": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"}, "reason": map[string]any{"type": "string"}, "resume": map[string]any{"type": "boolean"}}, "required": []string{"alias"}}}, {"name": "ripple_land", "description": "Land a Ripple member's worktree into main (landToMain=true) or target branch (dry-run conflict safe).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string"}, "alias": map[string]any{"type": "string"}, "removeWorktree": map[string]any{"type": "boolean", "description": "Remove worktree/branch after landing and complete member (default false)."}}, "required": []string{"alias"}}}, {"name": "ripple_retire", "description": "Permanently retire a Ripple member and clean up its worktree (blocks if unlanded edits exist unless force=true).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string"}, "alias": map[string]any{"type": "string"}, "force": map[string]any{"type": "boolean"}}, "required": []string{"alias"}}}, {"name": "ripple_close", "description": "Close a Ripple, retire idle members, and clean clean/landed worktrees (keeps dirty unless forceCleanupWorktrees=true).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rippleId": map[string]any{"type": "string"}, "status": map[string]any{"type": "string", "enum": []string{"completed", "cancelled", "paused", "active"}}, "summary": map[string]any{"type": "string"}, "cleanupWorktrees": map[string]any{"type": "boolean", "description": "Clean clean/landed worktrees on close (default true)."}, "forceCleanupWorktrees": map[string]any{"type": "boolean", "description": "Also remove dirty unlanded worktrees (default false)."}}}}}
	defs = append(defs, memoryToolDefinitions()...)
	defs = append(defs, contextToolDefinitions()...)
	defs = append(defs, wakeupToolDefinitions()...)
	defs = append(defs, workloadToolDefinitions()...)
	defs = append(defs, vaultToolDefinitions()...)
	defs = append(defs, attachmentToolDefinitions()...)
	defs = append(defs, docSearchToolDefinitions()...)
	return append(defs, proxyToolDefinitions()...)
}
func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	if s.toolHandler != nil {
		return s.toolHandler(ctx, name, rawArgs)
	}
	text, isErr := s.dispatchTool(ctx, name, rawArgs)
	if !isErr {
		text = maybeOffloadToolOutput(name, text, s.workspaceDir, defaultOffloadThresholdBytes)
	}
	return text, isErr
}

// CallToolDirect invokes a tool on this Server instance in-process (used by Hub mcp.call RPC).
func (s *Server) CallToolDirect(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	return s.callTool(ctx, name, rawArgs)
}

func (s *Server) dispatchTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	if s.client.Policy().IsComputerUse() && !isComputerUseTool(name) {
		return name + " cannot be called from inside a computer-use worker", true
	}
	if s.client.TaskID() != "" && isCoordinatorOnlyTool(name) && !(name == "ripple_start" && s.client.CanStartRipple()) {
		return name + " requires coordinator scope and cannot be called from inside a sub-bot task", true
	}
	if isExternalToolName(name) {
		if !s.externalToolsAllowed() {
			return name + " is not permitted in this scope", true
		}
		return s.callFederatedTool(ctx, name, "", "", "", false, rawArgs)
	}
	if text, isErr, handled := s.callMemoryTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	if text, isErr, handled := s.callContextTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	if text, isErr, handled := s.callWakeupTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	if text, isErr, handled := s.callWorkloadTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	if text, isErr, handled := s.handleVaultTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	if text, isErr, handled := s.callAttachmentTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	if text, isErr, handled := s.callDocSearchTool(name, rawArgs); handled {
		return text, isErr
	}
	if text, isErr, handled := s.callProxyTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	switch name {
	case "send_message":
		if !s.client.CanSendOutboundMessage() {
			return "send_message is unavailable in sub-bot sessions; reply directly in ordinary text or post updates via ripple_post", true
		}
		var args struct {
			Text   string            `json:"text"`
			Images []json.RawMessage `json:"images"`
			Files  []json.RawMessage `json:"files"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
		}
		var images []pebbleapi.OutboundImage
		for _, rawImg := range args.Images {
			var strPath string
			if err := json.Unmarshal(rawImg, &strPath); err == nil {
				if strings.TrimSpace(strPath) != "" {
					images = append(images, pebbleapi.OutboundImage{Path: strings.TrimSpace(strPath)})
				}
				continue
			}
			var obj pebbleapi.OutboundImage
			if err := json.Unmarshal(rawImg, &obj); err == nil && strings.TrimSpace(obj.Path) != "" {
				obj.Path = strings.TrimSpace(obj.Path)
				images = append(images, obj)
				continue
			}
			return "each image must be a file path string or {path, alt} object", true
		}
		var files []pebbleapi.OutboundFile
		for _, rawFile := range args.Files {
			var strPath string
			if err := json.Unmarshal(rawFile, &strPath); err == nil {
				if strings.TrimSpace(strPath) != "" {
					files = append(files, pebbleapi.OutboundFile{Path: strings.TrimSpace(strPath)})
				}
				continue
			}
			var obj pebbleapi.OutboundFile
			if err := json.Unmarshal(rawFile, &obj); err == nil && strings.TrimSpace(obj.Path) != "" {
				obj.Path = strings.TrimSpace(obj.Path)
				files = append(files, obj)
				continue
			}
			return "each file must be a file path string or {path, name} object", true
		}
		body, err := s.client.SendMessage(ctx, pebbleapi.SendMessageRequest{Text: args.Text, Images: images, Files: files})
		if err != nil {
			return err.Error(), true
		}
		var resp struct {
			ID    string `json:"id"`
			Media []any  `json:"media"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.ID != "" {
			return fmt.Sprintf("Message sent to user (id=%s, attachments=%d).", resp.ID, len(resp.Media)), false
		}
		return pebbleapi.PrettyJSON(body), false
	case "list_bots":
		body, err := s.client.ListBotRoster(ctx)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "list_devices":
		body, err := s.client.ListDevices(ctx)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "message_bot":
		var args struct {
			BotID         string `json:"botId"`
			Message       string `json:"message"`
			Async         bool   `json:"async"`
			NotifyUser    bool   `json:"notifyUser"`
			Audience      string `json:"audience"`
			Mode          string `json:"mode"`
			ReplyDelivery string `json:"replyDelivery"`
			ClientMsgID   string `json:"clientMsgId"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "botId and message are required", true
		}
		body, err := s.client.MessageBot(ctx, pebbleapi.BotMessageRequest{BotID: args.BotID, Message: args.Message, Async: args.Async, NotifyUser: args.NotifyUser, Audience: args.Audience, Mode: args.Mode, ReplyDelivery: args.ReplyDelivery, ClientMsgID: args.ClientMsgID})
		if err != nil {
			return err.Error(), true
		}
		if args.Async || strings.EqualFold(strings.TrimSpace(args.Mode), "steer") {
			return pebbleapi.PrettyJSON(body), false
		}
		var resp struct {
			Text      string `json:"text"`
			SessionID string `json:"sessionId"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal(body, &resp); err == nil && resp.Text != "" {
			return fmt.Sprintf("[Reply from bot:%s (session=%s)]\n%s", args.BotID, resp.SessionID, resp.Text), false
		}
		return pebbleapi.PrettyJSON(body), false
	case "node_exec":
		var args struct {
			NodeID     string `json:"nodeId"`
			Command    string `json:"command"`
			Cwd        string `json:"cwd"`
			TimeoutSec int    `json:"timeoutSec"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "command is required", true
		}
		return s.client.NodeExec(ctx, pebbleapi.NodeExecRequest{NodeID: args.NodeID, Command: args.Command, Cwd: args.Cwd, TimeoutSec: args.TimeoutSec})
	case "node_file":
		var args struct {
			NodeID  string `json:"nodeId"`
			Op      string `json:"op"`
			Path    string `json:"path"`
			Content string `json:"content"`
			Append  bool   `json:"append"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "op and path are required", true
		}
		return s.client.NodeFile(ctx, pebbleapi.NodeFileRequest{NodeID: args.NodeID, Op: args.Op, Path: args.Path, Content: args.Content, Append: args.Append})
	case "desktop_task":
		var args struct {
			Goal     string `json:"goal"`
			Mode     string `json:"mode"`
			NodeID   string `json:"nodeId"`
			App      string `json:"app"`
			Async    bool   `json:"async"`
			Delivery string `json:"delivery"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "goal is required", true
		}
		body, err := s.client.DesktopTask(ctx, pebbleapi.DesktopTaskRequest{Goal: args.Goal, Mode: args.Mode, NodeID: args.NodeID, App: args.App, Async: args.Async, Delivery: args.Delivery})
		if err != nil {
			return err.Error(), true
		}
		if args.Async {
			var asyncResp struct {
				TaskID   string `json:"taskId"`
				Status   string `json:"status"`
				Target   string `json:"target"`
				Mode     string `json:"mode"`
				Delivery string `json:"delivery"`
				Message  string `json:"message"`
			}
			if json.Unmarshal(body, &asyncResp) == nil && asyncResp.TaskID != "" {
				resObj := map[string]any{"taskId": asyncResp.TaskID, "status": asyncResp.Status, "target": asyncResp.Target, "mode": asyncResp.Mode, "message": asyncResp.Message}
				if asyncResp.Delivery != "" {
					resObj["delivery"] = asyncResp.Delivery
				}
				if out, merr := json.MarshalIndent(resObj, "", "  "); merr == nil {
					return string(out), false
				}
			}
			return pebbleapi.PrettyJSON(body), false
		}
		var resp struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.Text != "" {
			return resp.Text, false
		}
		return pebbleapi.PrettyJSON(body), false
	case "request_takeover":
		var args struct {
			Reason string `json:"reason"`
			NodeID string `json:"nodeId"`
			App    string `json:"app"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "reason is required", true
		}
		body, err := s.client.DesktopTakeover(ctx, pebbleapi.DesktopTakeoverRequest{Reason: args.Reason, NodeID: args.NodeID, App: args.App, Async: true})
		if err != nil {
			return err.Error(), true
		}
		var resp struct {
			Note string `json:"note"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.Note != "" {
			return resp.Note, false
		}
		return "Manual takeover completed; you may continue.", false
	case "revoke_takeover":
		var args struct {
			Instruction string `json:"instruction"`
			TaskID      string `json:"taskId"`
			TakeoverID  string `json:"takeoverId"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "instruction is required", true
		}
		if strings.TrimSpace(args.Instruction) == "" {
			return "instruction is required", true
		}
		body, err := s.client.DesktopTakeoverRevoke(ctx, pebbleapi.DesktopTakeoverRevokeRequest{Instruction: args.Instruction, TaskID: args.TaskID, TakeoverID: args.TakeoverID})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "request_secret":
		var args pebbleapi.SecretRequest
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid request_secret arguments: " + err.Error(), true
		}
		// Never allow LLM tool calls to set short human-wait timeouts; run
		// async suspend-resume so harness MCP tool timeouts cannot cancel pending cards.
		args.TimeoutSec = 0
		args.Async = true
		if args.TaskID == "" {
			args.TaskID = strings.TrimSpace(config.LookupEnv("PEBBLE_TASK_ID", ""))
		}
		body, err := s.client.RequestSecret(ctx, args)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "recall_session":
		var args struct {
			SessionID string `json:"sessionId"`
			BotID     string `json:"botId"`
			Tail      int    `json:"tail"`
			Offset    int    `json:"offset"`
			Limit     int    `json:"limit"`
			Query     string `json:"query"`
			MaxChars  int    `json:"maxChars"`
			MessageID string `json:"messageId"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
		}
		body, err := s.client.RecallSession(ctx, pebbleapi.SessionRecallRequest{SessionID: args.SessionID, BotID: args.BotID, Tail: args.Tail, Offset: args.Offset, Limit: args.Limit, Query: args.Query, MaxChars: args.MaxChars, MessageID: args.MessageID})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "search_history":
		var args struct {
			Query     string `json:"query"`
			BotID     string `json:"botId"`
			Limit     int    `json:"limit"`
			Before    string `json:"before"`
			After     string `json:"after"`
			SessionID string `json:"sessionId"`
			MaxChars  int    `json:"maxChars"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "query is required", true
		}
		body, err := s.client.SearchHistory(ctx, pebbleapi.HistorySearchRequest{Query: args.Query, BotID: args.BotID, Limit: args.Limit, Before: args.Before, After: args.After, SessionID: args.SessionID, MaxChars: args.MaxChars})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "list_intranet_services":
		var args struct {
			Force bool `json:"force"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		body, err := s.client.ListIntranetServices(ctx, args.Force)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "open_stage":
		var args struct {
			Kind       string `json:"kind"`
			Path       string `json:"path"`
			TaskID     string `json:"taskId"`
			RippleID   string `json:"rippleId"`
			TerminalID string `json:"terminalId"`
			Title      string `json:"title"`
			Subtitle   string `json:"subtitle"`
			URL        string `json:"url"`
			Target     string `json:"target"`
			AutoOpen   bool   `json:"autoOpen"`
			Pin        bool   `json:"pin"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "kind is required", true
		}
		body, err := s.client.OpenStage(ctx, pebbleapi.StageOpenRequest{Kind: args.Kind, Path: args.Path, TaskID: args.TaskID, RippleID: args.RippleID, TerminalID: args.TerminalID, Title: args.Title, Subtitle: args.Subtitle, URL: args.URL, Target: args.Target, AutoOpen: args.AutoOpen, Pin: args.Pin})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "pin_artifact":
		var args struct {
			Action string `json:"action"`
			Path   string `json:"path"`
			Title  string `json:"title"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid pin_artifact arguments", true
			}
		}
		action := strings.ToLower(strings.TrimSpace(args.Action))
		if action == "" {
			action = "pin"
		}
		var (
			body []byte
			err  error
		)
		switch action {
		case "pin":
			body, err = s.client.PinArtifact(ctx, "", args.Path, args.Title)
		case "unpin":
			body, err = s.client.UnpinArtifact(ctx, "", args.Path)
		case "list":
			body, err = s.client.ListPinnedArtifacts(ctx, "")
		default:
			return "action must be 'pin', 'unpin', or 'list'", true
		}
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "send_card":
		var args pebbleapi.SendCardRequest
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid send_card arguments", true
		}
		if strings.TrimSpace(args.TaskID) == "" {
			args.TaskID = strings.TrimSpace(config.LookupEnv("PEBBLE_TASK_ID", ""))
		}
		body, err := s.client.SendCard(ctx, args)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_spawn":
		var args struct {
			BotID          string   `json:"botId"`
			Title          string   `json:"title"`
			Prompt         string   `json:"prompt"`
			Kind           string   `json:"kind"`
			DeviceID       string   `json:"deviceId"`
			WorkspaceID    string   `json:"workspaceId"`
			ProjectID      string   `json:"projectId"`
			FromRef        string   `json:"fromRef"`
			Branch         string   `json:"branch"`
			Isolation      string   `json:"isolation"`
			IncludeDirty   *bool    `json:"includeDirty"`
			SetupCmd       string   `json:"setupCmd"`
			Harness        string   `json:"harness"`
			Model          string   `json:"model"`
			PermissionMode string   `json:"permissionMode"`
			Workdir        string   `json:"workdir"`
			Delivery       string   `json:"delivery"`
			AllowNonWake   bool     `json:"allowNonWake"`
			DependsOn      []string `json:"dependsOn"`
			Requires       []string `json:"requires"`
			ParentTaskID   string   `json:"parentTaskId"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "prompt is required", true
		}
		body, err := s.client.SpawnTask(ctx, pebbleapi.TaskSpawnRequest{BotID: args.BotID, Title: args.Title, Prompt: args.Prompt, Kind: args.Kind, DeviceID: args.DeviceID, WorkspaceID: args.WorkspaceID, ProjectID: args.ProjectID, FromRef: args.FromRef, Branch: args.Branch, Isolation: args.Isolation, IncludeDirty: args.IncludeDirty, SetupCmd: args.SetupCmd, Harness: args.Harness, Model: args.Model, PermissionMode: args.PermissionMode, Workdir: args.Workdir, Delivery: args.Delivery, AllowNonWake: args.AllowNonWake, DependsOn: args.DependsOn, Requires: args.Requires, ParentTaskID: args.ParentTaskID})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_status":
		var args struct {
			TaskID   string `json:"taskId"`
			BotID    string `json:"botId"`
			Kind     string `json:"kind"`
			Status   string `json:"status"`
			RippleID string `json:"rippleId"`
			Limit    int    `json:"limit"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
		}
		if tid := strings.TrimSpace(args.TaskID); tid != "" {
			body, err := s.client.GetTask(ctx, tid)
			if err != nil {
				return formatToolError(err), true
			}
			return pebbleapi.PrettyJSON(body), false
		}
		body, err := s.client.ListTasks(ctx, pebbleapi.TaskListRequest{BotID: args.BotID, Kind: args.Kind, Status: args.Status, RippleID: args.RippleID, Limit: args.Limit})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_read":
		var args struct {
			TaskID   string `json:"taskId"`
			AfterSeq int64  `json:"afterSeq"`
			Limit    int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.ReadTask(ctx, pebbleapi.TaskReadRequest{TaskID: args.TaskID, AfterSeq: args.AfterSeq, Limit: args.Limit})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_send":
		var args struct {
			TaskID  string `json:"taskId"`
			Message string `json:"message"`
			Mode    string `json:"mode"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId and message are required", true
		}
		mode := strings.ToLower(strings.TrimSpace(args.Mode))
		mode = cmp.Or(mode, "queue")
		body, err := s.client.SendTaskWithMode(ctx, args.TaskID, args.Message, mode)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_cancel":
		var args struct {
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.CancelTask(ctx, args.TaskID)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_keep_waiting":
		var args struct {
			TaskID        string `json:"taskId"`
			ExtendMinutes int    `json:"extendMinutes"`
			Reason        string `json:"reason"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId and reason are required", true
		}
		if strings.TrimSpace(args.TaskID) == "" {
			return "taskId is required", true
		}
		if strings.TrimSpace(args.Reason) == "" {
			return "reason is required: inspect task progress first (e.g. task_read, logs, workspace, or host process) and provide concrete verification evidence", true
		}
		body, err := s.client.KeepWaitingTaskWithOptions(ctx, pebbleapi.TaskKeepWaitingRequest{
			TaskID:        args.TaskID,
			ExtendMinutes: args.ExtendMinutes,
			Reason:        args.Reason,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_diff":
		var args struct {
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.TaskDiff(ctx, args.TaskID)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_land":
		var args struct {
			TaskID         string `json:"taskId"`
			RemoveWorktree bool   `json:"removeWorktree"`
			LandToMain     bool   `json:"landToMain"`
			CommitMessage  string `json:"commitMessage"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.TaskLandWithOptions(ctx, args.TaskID, pebbleapi.TaskLandOptions{RemoveWorktree: args.RemoveWorktree, LandToMain: args.LandToMain, CommitMessage: args.CommitMessage})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_rollback":
		var args struct {
			TaskID         string `json:"taskId"`
			RemoveWorktree bool   `json:"removeWorktree"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.TaskRollback(ctx, args.TaskID, args.RemoveWorktree)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_update":
		var args struct {
			TaskID         string  `json:"taskId"`
			Harness        *string `json:"harness"`
			Model          *string `json:"model"`
			PermissionMode *string `json:"permissionMode"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		body, err := s.client.TaskUpdate(ctx, pebbleapi.TaskUpdateRequest{TaskID: args.TaskID, Harness: args.Harness, Model: args.Model, PermissionMode: args.PermissionMode})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "task_approve":
		if err := s.client.CheckLive(ctx, pebbleapi.CapTaskApprove, "task_approve"); err != nil {
			return err.Error(), true
		}
		if s.client.SelfBotID() == "" {
			return "caller bot ID is unknown", true
		}
		var args struct {
			ApprovalID string `json:"approvalId"`
			Decision   string `json:"decision"`
			OptionID   string `json:"optionId"`
			Reason     string `json:"reason"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "approvalId and decision are required", true
		}
		body, err := s.client.ApproveTask(ctx, pebbleapi.TaskApproveRequest{ApprovalID: args.ApprovalID, Decision: args.Decision, OptionID: args.OptionID, Reason: args.Reason})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_start":
		var args struct {
			BotID           string                              `json:"botId"`
			Title           string                              `json:"title"`
			Goal            string                              `json:"goal"`
			Workdir         string                              `json:"workdir"`
			DeviceID        string                              `json:"deviceId"`
			ProjectID       string                              `json:"projectId"`
			WorkspaceID     string                              `json:"workspaceId"`
			TargetBranch    string                              `json:"targetBranch"`
			LandToMain      bool                                `json:"landToMain"`
			SetupCmd        string                              `json:"setupCmd"`
			MaxTurns        int                                 `json:"maxTurns"`
			StallTimeoutSec int                                 `json:"stallTimeoutSec"`
			OpenStage       *bool                               `json:"openStage"`
			Members         []pebbleapi.RippleAddMembersRequest `json:"members"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if strings.TrimSpace(args.Goal) == "" && strings.TrimSpace(args.Title) == "" {
			return "goal or title is required", true
		}
		body, err := s.client.CreateRipple(ctx, pebbleapi.RippleCreateRequest{BotID: args.BotID, Title: args.Title, Goal: args.Goal, Workdir: args.Workdir, DeviceID: args.DeviceID, ProjectID: args.ProjectID, WorkspaceID: args.WorkspaceID, TargetBranch: args.TargetBranch, LandToMain: args.LandToMain, SetupCmd: args.SetupCmd, MaxTurns: args.MaxTurns, StallTimeoutSec: args.StallTimeoutSec, OpenStage: args.OpenStage, Members: args.Members})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_post":
		var args struct {
			RippleID string   `json:"rippleId"`
			Body     string   `json:"body"`
			Kind     string   `json:"kind"`
			Mentions []string `json:"mentions"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "body is required", true
		}
		body, err := s.client.PostRippleBoard(ctx, pebbleapi.RipplePostRequest{RippleID: args.RippleID, Body: args.Body, Kind: args.Kind, Mentions: args.Mentions})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_read":
		var args struct {
			RippleID string `json:"rippleId"`
			AfterSeq int64  `json:"afterSeq"`
			Limit    int    `json:"limit"`
			Member   string `json:"member"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			_ = json.Unmarshal(rawArgs, &args)
		}
		body, err := s.client.ReadRipple(ctx, pebbleapi.RippleReadRequest{RippleID: args.RippleID, AfterSeq: args.AfterSeq, Limit: args.Limit, Member: args.Member})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_status":
		var args struct {
			RippleID string `json:"rippleId"`
			BotID    string `json:"botId"`
			Status   string `json:"status"`
			Limit    int    `json:"limit"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			_ = json.Unmarshal(rawArgs, &args)
		}
		if rid := s.client.ResolveRippleID(args.RippleID); rid != "" && strings.TrimSpace(args.BotID) == "" && strings.TrimSpace(args.Status) == "" {
			body, err := s.client.GetRipple(ctx, rid)
			if err != nil {
				return err.Error(), true
			}
			return pebbleapi.PrettyJSON(body), false
		}
		body, err := s.client.ListRipples(ctx, pebbleapi.RippleListRequest{BotID: args.BotID, Status: args.Status, Limit: args.Limit})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_add":
		var args struct {
			RippleID       string   `json:"rippleId"`
			Alias          string   `json:"alias"`
			Role           string   `json:"role"`
			Brief          string   `json:"brief"`
			Count          int      `json:"count"`
			Tasks          []string `json:"tasks"`
			DependsOn      []string `json:"dependsOn"`
			Harness        string   `json:"harness"`
			Model          string   `json:"model"`
			Isolation      string   `json:"isolation"`
			IncludeDirty   *bool    `json:"includeDirty"`
			Workdir        string   `json:"workdir"`
			SetupCmd       string   `json:"setupCmd"`
			DeviceID       string   `json:"deviceId"`
			WorkspaceID    string   `json:"workspaceId"`
			ProjectID      string   `json:"projectId"`
			FromRef        string   `json:"fromRef"`
			Branch         string   `json:"branch"`
			TargetBranch   string   `json:"targetBranch"`
			LandToMain     *bool    `json:"landToMain"`
			PermissionMode string   `json:"permissionMode"`
			ForkFrom       string   `json:"forkFrom"`
			TimeoutSec     int      `json:"timeoutSec"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.AddRippleMembers(ctx, pebbleapi.RippleAddMembersRequest{RippleID: args.RippleID, Alias: args.Alias, Role: args.Role, Brief: args.Brief, Count: args.Count, Tasks: args.Tasks, DependsOn: args.DependsOn, Harness: args.Harness, Model: args.Model, Isolation: args.Isolation, IncludeDirty: args.IncludeDirty, Workdir: args.Workdir, SetupCmd: args.SetupCmd, DeviceID: args.DeviceID, WorkspaceID: args.WorkspaceID, ProjectID: args.ProjectID, FromRef: args.FromRef, Branch: args.Branch, TargetBranch: args.TargetBranch, LandToMain: args.LandToMain, PermissionMode: args.PermissionMode, ForkFrom: args.ForkFrom, TimeoutSec: args.TimeoutSec})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_model":
		var args struct {
			RippleID string `json:"rippleId"`
			Alias    string `json:"alias"`
			Harness  string `json:"harness"`
			Model    string `json:"model"`
			Reason   string `json:"reason"`
			Resume   *bool  `json:"resume"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.SwitchRippleMemberModel(ctx, pebbleapi.RippleModelSwitchRequest{RippleID: args.RippleID, Alias: args.Alias, Harness: args.Harness, Model: args.Model, Reason: args.Reason, Resume: args.Resume})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_land":
		var args struct {
			RippleID       string `json:"rippleId"`
			Alias          string `json:"alias"`
			RemoveWorktree bool   `json:"removeWorktree"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.LandRippleMember(ctx, args.RippleID, args.Alias, args.RemoveWorktree)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_retire":
		var args struct {
			RippleID string `json:"rippleId"`
			Alias    string `json:"alias"`
			Force    bool   `json:"force"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.RetireRippleMember(ctx, args.RippleID, args.Alias, args.Force)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	case "ripple_close":
		var args struct {
			RippleID              string `json:"rippleId"`
			Status                string `json:"status"`
			Summary               string `json:"summary"`
			CleanupWorktrees      *bool  `json:"cleanupWorktrees"`
			ForceCleanupWorktrees bool   `json:"forceCleanupWorktrees"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			_ = json.Unmarshal(rawArgs, &args)
		}
		st := strings.TrimSpace(args.Status)
		st = cmp.Or(st, "completed")
		cleanup := st == "completed" || st == "cancelled"
		if args.CleanupWorktrees != nil {
			cleanup = *args.CleanupWorktrees
		}
		zzSet(args.ForceCleanupWorktrees, &cleanup, true)
		body, err := s.client.UpdateRipple(ctx, pebbleapi.RippleUpdateRequest{RippleID: args.RippleID, Status: &st, Summary: args.Summary, CleanupWorktrees: cleanup, ForceCleanupWorktrees: args.ForceCleanupWorktrees})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false
	default:
		return fmt.Sprintf("unknown tool %q", name), true
	}
}
func formatToolError(err error) string {
	var httpErr *pebbleapi.HTTPStatusError
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusConflict && len(httpErr.RawBody) > 0 {
		return pebbleapi.PrettyJSON(httpErr.RawBody)
	}
	return err.Error()
}
func isCoordinatorOnlyTool(name string) bool {
	switch name {
	case "ripple_start", "ripple_add", "ripple_model", "ripple_land", "ripple_retire", "ripple_close", "task_land", "task_rollback", "task_cancel", "task_keep_waiting", "task_update", "revoke_takeover":
		return true
	default:
		return false
	}
}
func isComputerUseTool(name string) bool {
	switch name {
	case "node_exec", "node_file", "request_takeover", "request_secret", "send_card", "list_vault_items", "use_vault_item", "use_vault_passkey", "get_vault_otp", "propose_vault_save":
		return true
	default:
		return false
	}
}
var (
	toolDefsOnce          sync.Once
	cachedToolDefs        []map[string]any
	cachedToolMap         map[string]map[string]any
	cachedToolJSONMap        map[string][]byte
	visibleToolsJSONTable    [256]atomic.Pointer[json.RawMessage]
	visibleToolsJSONAnyTable [256]atomic.Pointer[any]
)

func cachedToolDefinitionsByName() map[string]map[string]any {
	toolDefsOnce.Do(func() {
		all := toolDefinitions()
		cachedToolDefs = all
		byName := make(map[string]map[string]any, len(all))
		jsonByName := make(map[string][]byte, len(all))
		for _, t := range all {
			if n, ok := t["name"].(string); ok {
				byName[n] = t
				if raw, err := json.Marshal(t); err == nil {
					jsonByName[n] = raw
				}
			}
		}
		cachedToolMap = byName
		cachedToolJSONMap = jsonByName
	})
	return cachedToolMap
}

func computeVisibleToolsKey(client *pebbleapi.Client, toolset string) uint8 {
	if client == nil {
		if toolset == ToolsetVault {
			return 1 << 1
		}
		if toolset == ToolsetFull {
			return 1 << 2
		}
		if toolset == ToolsetSlim {
			return 1 << 7
		}
		return 0
	}
	var key uint8
	switch {
	case client.Policy().IsComputerUse():
		key = 1 << 0
	case toolset == ToolsetVault:
		key = 1 << 1
	default:
		if !client.CanSendOutboundMessage() {
			key |= 1 << 3
		}
		if toolset == ToolsetFull {
			key |= 1 << 2
			if client.TaskID() != "" {
				key |= 1 << 4
			} else if client.Policy().CoordinatorCanApprove {
				key |= 1 << 5
			}
		} else if toolset == ToolsetSlim {
			key |= 1 << 7
			if client.TaskID() != "" {
				key |= 1 << 4
			}
			if client.RippleID() != "" {
				key |= 1 << 6
			}
		} else {
			if client.TaskID() != "" {
				key |= 1 << 4
			}
			if client.RippleID() != "" {
				key |= 1 << 6
			}
		}
	}
	return key
}

func (s *Server) frozenVisibleToolsKey() uint8 {
	if s.visibleToolsFrozen {
		return s.visibleToolsKey
	}
	return computeVisibleToolsKey(s.client, s.toolset)
}

func visibleToolNamesForKey(key uint8) []string {
	switch {
	case key&(1<<0) != 0:
		return ComputerUseToolNames()
	case key&(1<<1) != 0:
		return VaultToolNames()
	case key&(1<<2) != 0:
		isSubBot := key&(1<<3) != 0
		hasTaskScope := key&(1<<4) != 0
		canApprove := key&(1<<5) != 0
		base := FullToolNames()
		names := make([]string, 0, len(base)+1)
		for _, n := range base {
			if isSubBot && n == "send_message" {
				continue
			}
			if hasTaskScope && isCoordinatorOnlyTool(n) {
				continue
			}
			names = append(names, n)
		}
		if !hasTaskScope && canApprove {
			names = append(names, "task_approve")
		}
		return names
	case key&(1<<7) != 0:
		isSubBot := key&(1<<3) != 0
		hasTaskScope := key&(1<<4) != 0
		hasRipple := key&(1<<6) != 0
		base := SlimToolNames()
		names := make([]string, 0, len(base)+2)
		for _, n := range base {
			if isSubBot && n == "send_message" {
				continue
			}
			if hasTaskScope && isCoordinatorOnlyTool(n) {
				continue
			}
			names = append(names, n)
		}
		if hasRipple {
			names = append(names, "ripple_post", "ripple_read")
		}
		return names
	default:
		isSubBot := key&(1<<3) != 0
		hasTaskScope := key&(1<<4) != 0
		hasRipple := key&(1<<6) != 0
		base := CoreToolNames()
		names := make([]string, 0, len(base)+2)
		for _, n := range base {
			if isSubBot && n == "send_message" {
				continue
			}
			if hasTaskScope && isCoordinatorOnlyTool(n) {
				continue
			}
			names = append(names, n)
		}
		if hasRipple {
			names = append(names, "ripple_post", "ripple_read")
		}
		return names
	}
}

func (s *Server) visibleToolsJSONAny(ctx context.Context) any {
	if s.externalEager && s.externalToolsAllowed() {
		return map[string]any{"tools": s.visibleTools(ctx)}
	}
	key := s.frozenVisibleToolsKey()
	if p := visibleToolsJSONAnyTable[key].Load(); p != nil {
		return *p
	}
	out := s.visibleToolsJSON(ctx)
	var boxed any = out
	visibleToolsJSONAnyTable[key].Store(&boxed)
	return boxed
}

func (s *Server) visibleToolsJSON(_ context.Context) json.RawMessage {
	key := s.frozenVisibleToolsKey()
	if p := visibleToolsJSONTable[key].Load(); p != nil {
		return *p
	}
	_ = cachedToolDefinitionsByName()
	names := visibleToolNamesForKey(key)

	var buf bytes.Buffer
	buf.Grow(len(names) * 900)
	buf.WriteString(`{"tools":[`)
	wrote := false
	for _, n := range names {
		raw, ok := cachedToolJSONMap[n]
		if !ok {
			continue
		}
		if wrote {
			buf.WriteByte(',')
		}
		buf.Write(raw)
		wrote = true
	}
	buf.WriteString(`]}`)
	out := json.RawMessage(buf.Bytes())
	var boxed any = out
	visibleToolsJSONTable[key].Store(&out)
	visibleToolsJSONAnyTable[key].Store(&boxed)
	return out
}

func (s *Server) visibleTools(ctx context.Context) []map[string]any {
	byName := cachedToolDefinitionsByName()
	names := visibleToolNamesForKey(s.frozenVisibleToolsKey())
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		if def, ok := byName[n]; ok {
			out = append(out, def)
		}
	}
	if s.externalEager && s.externalToolsAllowed() {
		out = append(out, s.aggregator.ListTools(ctx)...)
	}
	return out
}
