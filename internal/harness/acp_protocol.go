package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	acpControlRPCTimeout      = 30 * time.Second
	acpSessionOpenTimeout     = 60 * time.Second
	acpCloseRPCTimeout        = 3 * time.Second
	acpCancelAckTimeout       = 1500 * time.Millisecond
	acpMaxInlineAudioSize     = 10 << 20
	acpMaxFSReadBytes         = 4 << 20
	acpStopReasonSilentSettle = "silent_settle_fallback"
)

var (
	acpSilentSettleGrace = 30 * time.Second
)

func formatACPTimeoutError(prefix, method string, timeout time.Duration, stderr string, err error) error {
	prefix = cmp.Or(prefix, "acp")
	detail := strings.TrimSpace(stderr)
	if len(detail) > 240 {
		detail = strings.TrimSpace(detail[len(detail)-240:])
	}
	if detail != "" {
		return fmt.Errorf("%s %s timed out after %s (%s): %w", prefix, method, timeout, detail, err)
	}
	return fmt.Errorf("%s %s timed out after %s: %w", prefix, method, timeout, err)
}

type acpRPCError struct {
	prefix, method string
	code           int
	message        string
	data           json.RawMessage
}

func acpRPCErrorDataDetail(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, acpJSONNullBytes) || bytes.Equal(trimmed, []byte("{}")) || bytes.Equal(trimmed, []byte("[]")) {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return redactACPLogText(strings.TrimSpace(s), 240)
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) == nil && len(obj) > 0 {
		for _, key := range []string{"details", "detail", "reason", "message", "error"} {
			if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
				return redactACPLogText(strings.TrimSpace(v), 240)
			}
		}
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return redactACPLogText(buf.String(), 240)
	}
	return redactACPLogText(string(trimmed), 240)
}

func (e *acpRPCError) Error() string {
	detail := acpRPCErrorDataDetail(e.data)
	if detail != "" && strings.Contains(e.message, detail) {
		detail = ""
	}
	if e.prefix != "" && e.method != "" {
		if detail != "" {
			return fmt.Sprintf("%s %s error (%d): %s (%s)", e.prefix, e.method, e.code, e.message, detail)
		}
		return fmt.Sprintf("%s %s error (%d): %s", e.prefix, e.method, e.code, e.message)
	}
	if e.message != "" {
		if detail != "" {
			return fmt.Sprintf("%s (%s)", e.message, detail)
		}
		return e.message
	}
	if detail != "" {
		return fmt.Sprintf("acp rpc error (%d): %s", e.code, detail)
	}
	return fmt.Sprintf("acp rpc error (%d)", e.code)
}
var acpMethodUnsupportedPatterns = [...]string{
	"method not found", "method not supported", "unknown method", "unsupported method",
	"not implemented", "resume not supported", "resume is not supported", "resume unsupported",
	"does not support resume", "does not support session/resume", "session/resume is not supported",
	"session/resume not supported", "session/resume unsupported", "load not supported",
	"load is not supported", "load unsupported", "does not support load",
	"does not support session/load", "session/load is not supported",
	"session/load not supported", "session/load unsupported",
}

func isACPMethodUnsupported(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	if rpcErr.code == -32601 {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(rpcErr.message))
	if msg == "" {
		return false
	}
	for _, pat := range acpMethodUnsupportedPatterns {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}
func classifyACPResumeError(sessionID string, err error) (fallbackToNew bool, retErr error) {
	return classifyACPResumeErrorFor("acp", sessionID, err)
}
func classifyACPResumeErrorFor(harnessKind, sessionID string, err error) (fallbackToNew bool, retErr error) {
	if err == nil {
		return false, nil
	}
	if isACPMethodUnsupported(err) {
		return false, WrapSessionResumeUnavailable(harnessKind, sessionID, "method_unsupported", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return false, fmt.Errorf("session/resume %q timed out: %w", sessionID, err)
	}
	if errors.Is(err, context.Canceled) {
		return false, err
	}
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return false, err
	}
	switch ClassifyError(err, "").Kind {
	case ErrorKindAuthRequired, ErrorKindUsageLimit, ErrorKindTransient, ErrorKindTimeout, ErrorKindCancelled:
		return false, err
	}
	return false, WrapSessionResumeUnavailable(harnessKind, sessionID, "rpc_resume_failed", err)
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

var acpJSONNullBytes = []byte("null")

type rpcOutRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcOutResult struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type rpcOutErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcOutError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcOutErrorBody `json:"error"`
}

type rpcOutCancelParams struct {
	SessionID string `json:"sessionId"`
}

type rpcOutCancel struct {
	JSONRPC string             `json:"jsonrpc"`
	Method  string             `json:"method"`
	Params  rpcOutCancelParams `json:"params"`
}

type rpcOutPermissionResult struct {
	Outcome map[string]any `json:"outcome"`
}

func buildACPRPCRequest(id any, method string, params any) rpcOutRequest {
	return rpcOutRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
}

func (m rpcMessage) isRequest() bool {
	return m.Method != "" && len(m.ID) > 0 && !bytes.Equal(bytes.TrimSpace(m.ID), acpJSONNullBytes)
}
func sendRPCRequest(p *lineProc, id any, method string, params any) error {
	return p.send(buildACPRPCRequest(id, method, params))
}
func sendRPCResult(p *lineProc, rawID json.RawMessage, result any) {
	if !p.alive() {
		return
	}
	_ = p.send(rpcOutResult{JSONRPC: "2.0", ID: rawID, Result: result})
}
func sendRPCError(p *lineProc, rawID json.RawMessage, code int, message string) {
	if !p.alive() {
		return
	}
	_ = p.send(rpcOutError{JSONRPC: "2.0", ID: rawID, Error: rpcOutErrorBody{Code: code, Message: message}})
}
func sendRPCMethodNotSupported(p *lineProc, rawID json.RawMessage) {
	sendRPCError(p, rawID, -32601, "method not supported")
}
func sendACPCancel(p *lineProc, sessionID string) error {
	if sessionID == "" || !p.alive() {
		return errors.New("acp cancel unavailable")
	}
	return p.send(rpcOutCancel{JSONRPC: "2.0", Method: "session/cancel", Params: rpcOutCancelParams{SessionID: sessionID}})
}
func sendACPPermissionResult(p *lineProc, rawID json.RawMessage, outcome map[string]any) {
	sendRPCResult(p, rawID, rpcOutPermissionResult{Outcome: outcome})
}
func acpClientCapabilities() map[string]any {
	return map[string]any{
		"fs": map[string]any{
			"readTextFile":  true,
			"writeTextFile": true,
		},
		"elicitation": map[string]any{
			"form": map[string]any{},
		},
		"session": map[string]any{
			"configOptions": map[string]any{
				"boolean": true,
			},
		},
	}
}
func acpInitializeParams() map[string]any {
	return map[string]any{"protocolVersion": 2, "info": map[string]any{"name": config.MCPServerName, "title": "Pebble", "version": "1.0.0"}, "capabilities": acpClientCapabilities(), "clientCapabilities": acpClientCapabilities(), "clientInfo": map[string]any{"name": config.MCPServerName, "version": "1.0.0"}}
}
func acpInitializeParamsV1() map[string]any {
	return map[string]any{"protocolVersion": 1, "clientCapabilities": acpClientCapabilities(), "clientInfo": map[string]any{"name": config.MCPServerName, "version": "1.0.0"}}
}
var (
	acpProtocolVersionMismatchPatterns = [...]string{"protocolversion", "protocol version", "unsupported version", "unsupported protocol", "unknown field"}
	acpJSONTrueBytes                   = []byte("true")
	acpJSONFalseBytes                  = []byte("false")
)

func isACPProtocolVersionMismatchError(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	if rpcErr.code == -32022 || rpcErr.code == -32602 {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(rpcErr.message))
	for _, pat := range acpProtocolVersionMismatchPatterns {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

type acpAgentCapabilities struct {
	ProtocolVersion              int
	LoadSession                  bool
	PromptImage                  *bool
	PromptAudio, EmbeddedContext bool
	SessionResume                *bool
	SessionClose                 bool
	InitCurrentModel             string
	InitAvailableModels          []string
	InitAvailableCommands        []SlashCommand
}

func parseACPCapabilityFlag(raw json.RawMessage) (present bool, enabled bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false, false
	}
	if bytes.Equal(trimmed, acpJSONNullBytes) {
		return true, false
	}
	if bytes.Equal(trimmed, acpJSONTrueBytes) {
		return true, true
	}
	if bytes.Equal(trimmed, acpJSONFalseBytes) {
		return true, false
	}
	if trimmed[0] == '{' {
		return true, true
	}
	return true, false
}
func parseACPInitializeResult(raw json.RawMessage) acpAgentCapabilities {
	if len(raw) == 0 {
		return acpAgentCapabilities{ProtocolVersion: 1}
	}
	var res struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities *struct {
			LoadSession        bool `json:"loadSession"`
			PromptCapabilities *struct {
				Image           *bool `json:"image"`
				Audio           bool  `json:"audio"`
				EmbeddedContext bool  `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			SessionCapabilities *struct {
				Resume json.RawMessage `json:"resume"`
				Close  json.RawMessage `json:"close"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
		Capabilities *struct {
			Session *struct {
				Prompt *struct {
					Image           json.RawMessage `json:"image"`
					Audio           json.RawMessage `json:"audio"`
					EmbeddedContext json.RawMessage `json:"embeddedContext"`
				} `json:"prompt"`
				Resume json.RawMessage `json:"resume"`
				Close  json.RawMessage `json:"close"`
			} `json:"session"`
		} `json:"capabilities"`
		Meta *struct {
			ModelState *struct {
				CurrentModelID  string            `json:"currentModelId"`
				AvailableModels []json.RawMessage `json:"availableModels"`
			} `json:"modelState"`
			AvailableCommands []acpAvailableCommand `json:"availableCommands"`
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return acpAgentCapabilities{ProtocolVersion: 1}
	}
	ver := res.ProtocolVersion
	if ver <= 0 {
		ver = 1
	}
	caps := acpAgentCapabilities{ProtocolVersion: ver}
	if ac := res.AgentCapabilities; ac != nil {
		if caps.LoadSession = ac.LoadSession; ac.PromptCapabilities != nil {
			caps.PromptImage, caps.PromptAudio, caps.EmbeddedContext = ac.PromptCapabilities.Image, ac.PromptCapabilities.Audio, ac.PromptCapabilities.EmbeddedContext
		}
		if ac.SessionCapabilities != nil {
			if present, enabled := parseACPCapabilityFlag(ac.SessionCapabilities.Resume); present {
				v := enabled
				caps.SessionResume = &v
			}
			if _, enabled := parseACPCapabilityFlag(ac.SessionCapabilities.Close); enabled {
				caps.SessionClose = true
			}
		}
	}
	if ver >= 2 {
		t := true
		caps.SessionResume, caps.SessionClose = &t, true
	}
	if res.Capabilities != nil && res.Capabilities.Session != nil {
		sc := res.Capabilities.Session
		if sc.Prompt != nil {
			if present, enabled := parseACPCapabilityFlag(sc.Prompt.Image); present {
				v := enabled
				caps.PromptImage = &v
			}
			if _, enabled := parseACPCapabilityFlag(sc.Prompt.Audio); enabled {
				caps.PromptAudio = true
			}
			if _, enabled := parseACPCapabilityFlag(sc.Prompt.EmbeddedContext); enabled {
				caps.EmbeddedContext = true
			}
		}
		if present, enabled := parseACPCapabilityFlag(sc.Resume); present {
			v := enabled
			caps.SessionResume = &v
		}
		if present, enabled := parseACPCapabilityFlag(sc.Close); present {
			caps.SessionClose = enabled
		}
	}
	if res.Meta != nil {
		if ms := res.Meta.ModelState; ms != nil {
			caps.InitCurrentModel = strings.TrimSpace(ms.CurrentModelID)
			seen := make(map[string]bool, len(ms.AvailableModels))
			addModel := func(id string) {
				id = strings.TrimSpace(id)
				if id == "" || seen[id] {
					return
				}
				seen[id] = true
				caps.InitAvailableModels = append(caps.InitAvailableModels, id)
			}
			for _, item := range ms.AvailableModels {
				var s string
				if json.Unmarshal(item, &s) == nil {
					addModel(s)
					continue
				}
				var m struct {
					ID      string `json:"id"`
					ModelID string `json:"modelId"`
				}
				if json.Unmarshal(item, &m) == nil {
					addModel(m.ModelID)
					addModel(m.ID)
				}
			}
		}
		if len(res.Meta.AvailableCommands) > 0 {
			caps.InitAvailableCommands = parseACPCommands(res.Meta.AvailableCommands)
		}
	}
	return caps
}
func acpPermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true}
}
func acpMCPServers(opts RunOptions) []any {
	if opts.isTextOnly() || len(opts.MCPCommand) == 0 {
		return []any{}
	}
	keys := make([]string, 0, len(opts.MCPEnv))
	for k := range opts.MCPEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, map[string]string{"name": k, "value": opts.MCPEnv[k]})
	}
	return []any{map[string]any{"name": config.MCPServerName, "command": opts.MCPCommand[0], "args": opts.MCPCommand[1:], "env": env}}
}
func acpMCPServersWithExtra(opts RunOptions, extra []any) []any {
	if opts.isTextOnly() {
		return []any{}
	}
	base := acpMCPServers(opts)
	if len(extra) == 0 {
		return base
	}
	byName := make(map[string]any, len(base)+len(extra))
	for _, item := range extra {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		byName[name] = m
	}
	for _, item := range base {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		byName[name] = m
	}
	if len(byName) == 0 {
		return []any{}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]any, 0, len(names))
	for _, name := range names {
		out = append(out, byName[name])
	}
	return out
}
func acpPromptBlocks(opts RunOptions, includeImages bool) []map[string]any {
	caps := MediaCapabilities{ImageDelivery: ImageDeliveryNone}
	if includeImages {
		caps = MediaCapabilities{ImageDelivery: ImageDeliveryInlineBase64, MaxInlineImageBytes: defaultMaxInlineImageBytes, MaxImageDimension: defaultMaxImageDimension, MaxImagesPerTurn: defaultMaxImagesPerTurn}
	}
	return acpPromptBlocksWithCaps(opts, caps)
}
func acpPromptBlocksWithCaps(opts RunOptions, caps MediaCapabilities) []map[string]any {
	return acpPromptBlocksWithAgentCaps(opts, caps, acpAgentCapabilities{})
}
func isAudioAttachment(att Attachment) bool {
	if strings.EqualFold(strings.TrimSpace(att.Kind), "audio") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(att.MimeType)), "audio/")
}
func acpPromptBlocksWithAgentCaps(opts RunOptions, caps MediaCapabilities, agentCaps acpAgentCapabilities) []map[string]any {
	var blocks []map[string]any
	if allowImage := caps.ImageDelivery == ImageDeliveryInlineBase64 && (agentCaps.PromptImage == nil || *agentCaps.PromptImage); allowImage {
		for _, img := range readImageAttachmentsWithCaps(opts.Attachments, caps) {
			blocks = append(blocks, map[string]any{"type": "image", "data": img.DataB64, "mimeType": img.MimeType})
		}
	}
	inlinedAudio := make(map[int]bool)
	if agentCaps.PromptAudio {
		for i, att := range opts.Attachments {
			if !isAudioAttachment(att) || strings.TrimSpace(att.Path) == "" {
				continue
			}
			info, err := os.Stat(att.Path)
			if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > acpMaxInlineAudioSize {
				continue
			}
			raw, err := os.ReadFile(att.Path)
			if err != nil || len(raw) == 0 {
				continue
			}
			mime := strings.TrimSpace(att.MimeType)
			mime = cmp.Or(mime, "audio/mpeg")
			blocks = append(blocks, map[string]any{"type": "audio", "data": base64.StdEncoding.EncodeToString(raw), "mimeType": mime})
			inlinedAudio[i] = true
		}
	}
	if agentCaps.EmbeddedContext {
		for i, att := range opts.Attachments {
			if att.Kind == "image" || inlinedAudio[i] {
				continue
			}
			filePath := strings.TrimSpace(att.WorkspacePath)
			if filePath == "" {
				filePath = strings.TrimSpace(att.Path)
			}
			if filePath == "" {
				continue
			}
			if abs, err := filepath.Abs(filePath); err == nil {
				filePath = abs
			}
			name := strings.TrimSpace(att.Name)
			if name == "" {
				name = filepath.Base(filePath)
			}
			link := map[string]any{"type": "resource_link", "uri": (&url.URL{Scheme: "file", Path: filepath.ToSlash(filePath)}).String(), "name": name}
			if mt := strings.TrimSpace(att.MimeType); mt != "" {
				link["mimeType"] = mt
			}
			blocks = append(blocks, link)
		}
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps)})
	return blocks
}

type activePermEntry struct {
	cancel context.CancelFunc
}
type acpTurnState struct {
	turnMu      sync.Mutex
	hasTurn     bool
	turnCtx     context.Context
	turnOpts    RunOptions
	activePerms map[string]*activePermEntry
}

func (s *acpTurnState) setTurn(ctx context.Context, opts RunOptions) {
	s.turnMu.Lock()
	s.hasTurn, s.turnCtx, s.turnOpts = true, ctx, opts
	s.turnMu.Unlock()
}
func (s *acpTurnState) clearTurn() {
	s.turnMu.Lock()
	s.hasTurn, s.turnCtx, s.turnOpts = false, nil, RunOptions{}
	s.cancelAllPermsLocked()
	s.turnMu.Unlock()
}
func (s *acpTurnState) turnSnapshot() (bool, RunOptions) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	return s.hasTurn, s.turnOpts
}
func (s *acpTurnState) cancelAllPerms() {
	s.turnMu.Lock()
	s.cancelAllPermsLocked()
	s.turnMu.Unlock()
}
func (s *acpTurnState) cancelAllPermsLocked() {
	for id, entry := range s.activePerms {
		entry.cancel()
		delete(s.activePerms, id)
	}
}
func (s *acpTurnState) resolvePermission(key string, req PermissionRequest) PermissionResponse {
	s.turnMu.Lock()
	if !s.hasTurn {
		s.turnMu.Unlock()
		return PermissionResponse{Decision: "reject", Reason: "no active turn"}
	}
	turnCtx, turnOpts := s.turnCtx, s.turnOpts
	if turnCtx == nil {
		turnCtx = context.Background()
	}
	pCtx, pCancel := context.WithCancel(turnCtx)
	entry := &activePermEntry{cancel: pCancel}
	if s.activePerms == nil {
		s.activePerms = make(map[string]*activePermEntry)
	}
	if prev, ok := s.activePerms[key]; ok {
		prev.cancel()
	}
	s.activePerms[key] = entry
	s.turnMu.Unlock()
	resp := ResolveApprovalDecision(pCtx, turnOpts, req)
	pCancel()
	s.turnMu.Lock()
	if s.activePerms[key] == entry {
		delete(s.activePerms, key)
	}
	s.turnMu.Unlock()
	return resp
}
func (s *acpTurnState) resolveQuestion(key string, req QuestionRequest) (QuestionResponse, error) {
	s.turnMu.Lock()
	if !s.hasTurn || s.turnOpts.OnQuestion == nil {
		s.turnMu.Unlock()
		return QuestionResponse{Cancelled: true}, nil
	}
	turnCtx, onQuestion := s.turnCtx, s.turnOpts.OnQuestion
	if turnCtx == nil {
		turnCtx = context.Background()
	}
	qCtx, qCancel := context.WithCancel(turnCtx)
	entry := &activePermEntry{cancel: qCancel}
	if s.activePerms == nil {
		s.activePerms = make(map[string]*activePermEntry)
	}
	if prev, ok := s.activePerms[key]; ok {
		prev.cancel()
	}
	s.activePerms[key] = entry
	s.turnMu.Unlock()
	resp, err := onQuestion(qCtx, req)
	qCancel()
	s.turnMu.Lock()
	if s.activePerms[key] == entry {
		delete(s.activePerms, key)
	}
	s.turnMu.Unlock()
	return resp, err
}
func isACPQuestionMethod(method string) bool {
	switch method {
	case "session/request_question", "session/elicit", "elicitation/create":
		return true
	default:
		return false
	}
}
func buildACPQuestionRequest(method string, raw json.RawMessage) (string, QuestionRequest, bool) {
	isElicitation := method == "elicitation/create" || method == "session/elicit"
	var params struct {
		ID        string `json:"id"`
		SessionID string `json:"sessionId"`
		Title     string `json:"title"`
		Message   string `json:"message"`
		Fields    []struct {
			Key         string `json:"key"`
			ID          string `json:"id"`
			Title       string `json:"title"`
			Question    string `json:"question"`
			Description string `json:"description"`
			Type        string `json:"type"`
			Required    bool   `json:"required"`
			Placeholder string `json:"placeholder"`
			Default     any    `json:"default"`
			Custom      bool   `json:"custom"`
			Options     []struct {
				Value       string `json:"value"`
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"fields"`
		RequestedSchema *struct {
			Title      string   `json:"title"`
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type        string   `json:"type"`
				Title       string   `json:"title"`
				Description string   `json:"description"`
				Default     any      `json:"default"`
				Enum        []any    `json:"enum"`
				EnumNames   []string `json:"enumNames"`
			} `json:"properties"`
		} `json:"requestedSchema"`
	}
	_ = json.Unmarshal(raw, &params)
	title := strings.TrimSpace(params.Title)
	if title == "" {
		title = strings.TrimSpace(params.Message)
	}
	if title == "" && params.RequestedSchema != nil {
		title = strings.TrimSpace(params.RequestedSchema.Title)
	}
	var fields []QuestionField
	for i, f := range params.Fields {
		key := strings.TrimSpace(f.Key)
		if key == "" {
			key = strings.TrimSpace(f.ID)
		}
		if key == "" {
			key = fmt.Sprintf("field_%d", i+1)
		}
		fTitle := strings.TrimSpace(f.Title)
		if fTitle == "" {
			fTitle = strings.TrimSpace(f.Question)
		}
		fType := strings.TrimSpace(f.Type)
		var opts []QuestionOption
		for _, o := range f.Options {
			val, lbl := strings.TrimSpace(o.Value), strings.TrimSpace(o.Label)
			val = cmp.Or(val, lbl)
			if lbl = cmp.Or(lbl, val); val != "" {
				opts = append(opts, QuestionOption{Value: val, Label: lbl, Description: strings.TrimSpace(o.Description)})
			}
		}
		if fType == "" {
			if len(opts) > 0 {
				fType = "select"
			} else {
				fType = "text"
			}
		}
		fields = append(fields, QuestionField{Key: key, Title: fTitle, Description: strings.TrimSpace(f.Description), Type: fType, Required: f.Required, Placeholder: strings.TrimSpace(f.Placeholder), Default: f.Default, Options: opts, Custom: f.Custom})
	}
	if len(fields) == 0 && params.RequestedSchema != nil && len(params.RequestedSchema.Properties) > 0 {
		reqSet := make(map[string]bool, len(params.RequestedSchema.Required))
		for _, r := range params.RequestedSchema.Required {
			reqSet[r] = true
		}
		keys := make([]string, 0, len(params.RequestedSchema.Properties))
		for k := range params.RequestedSchema.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			prop := params.RequestedSchema.Properties[k]
			var opts []QuestionOption
			for idx, ev := range prop.Enum {
				val := fmt.Sprint(ev)
				lbl := val
				if idx < len(prop.EnumNames) && strings.TrimSpace(prop.EnumNames[idx]) != "" {
					lbl = strings.TrimSpace(prop.EnumNames[idx])
				}
				opts = append(opts, QuestionOption{Value: val, Label: lbl})
			}
			fType := "text"
			if len(opts) > 0 {
				fType = "select"
			} else {
				switch strings.ToLower(strings.TrimSpace(prop.Type)) {
				case "boolean":
					fType = "boolean"
				case "number", "integer":
					fType = "number"
				}
			}
			fTitle := strings.TrimSpace(prop.Title)
			fTitle = cmp.Or(fTitle, k)
			fields = append(fields, QuestionField{Key: k, Title: fTitle, Description: strings.TrimSpace(prop.Description), Type: fType, Required: reqSet[k], Default: prop.Default, Options: opts})
		}
	}
	if len(fields) == 0 {
		fields = []QuestionField{{Key: "answer", Title: title, Type: "text", Required: true}}
	}
	return params.SessionID, QuestionRequest{ID: strings.TrimSpace(params.ID), Title: title, Fields: fields}, isElicitation
}
func buildACPQuestionResult(resp QuestionResponse, err error, isElicitation bool) map[string]any {
	if err != nil || resp.Cancelled {
		if isElicitation {
			return map[string]any{"action": "cancel"}
		}
		return map[string]any{"outcome": "cancelled"}
	}
	answers := resp.Answers
	if answers == nil {
		answers = map[string]any{}
	}
	if isElicitation {
		return map[string]any{"action": "accept", "content": answers}
	}
	return map[string]any{"outcome": "answered", "answers": answers}
}
func resolvePathWithExistingAncestor(path string) string {
	cur := filepath.Clean(path)
	var tail []string
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return real
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(path)
		}
		tail, cur = append(tail, filepath.Base(cur)), parent
	}
}
func isPathWithinBase(targetPath, baseDir string) bool {
	if baseDir = strings.TrimSpace(baseDir); baseDir == "" {
		return false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return false
	}
	absBase = resolvePathWithExistingAncestor(absBase)
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return false
	}
	absTarget = resolvePathWithExistingAncestor(absTarget)
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func resolveACPFSPath(workspace, rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", errors.New("path is required")
	}
	if !filepath.IsAbs(p) {
		if strings.TrimSpace(workspace) == "" {
			return "", errors.New("relative path requires workspace")
		}
		p = filepath.Join(workspace, p)
	}
	return filepath.Clean(p), nil
}
func handleACPFSReadTextFile(workspace string, readOnlyPaths []string, raw json.RawMessage) (map[string]any, int, string) {
	return handleACPFSReadTextFileWithPerm(workspace, readOnlyPaths, "", raw, nil)
}
func handleACPFSReadTextFileWithPerm(workspace string, readOnlyPaths []string, permMode string, raw json.RawMessage, resolvePerm func(PermissionRequest) PermissionResponse) (map[string]any, int, string) {
	var params struct {
		Path  string `json:"path"`
		Line  int    `json:"line"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, -32602, "invalid params"
	}
	target, err := resolveACPFSPath(workspace, params.Path)
	if err != nil {
		return nil, -32602, err.Error()
	}
	allowed := isPathWithinBase(target, workspace)
	if !allowed {
		for _, ro := range readOnlyPaths {
			if isPathWithinBase(target, ro) {
				allowed = true
				break
			}
		}
	}
	if !allowed && permMode != config.PermissionModeAuto {
		if resolvePerm == nil {
			return nil, -32602, "path outside allowed workspace"
		}
		resp := resolvePerm(PermissionRequest{
			ToolName: "fs/read_text_file",
			Kind:     "read",
			Title:    "Read file outside workspace",
			Summary:  target,
			RawInput: map[string]any{"path": target},
			Options:  StandardPermissionOptions(true),
		})
		if resp.Decision != "allow_once" && resp.Decision != "allow_always" {
			return nil, -32000, cmp.Or(strings.TrimSpace(resp.Reason), "permission denied for path outside allowed workspace")
		}
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, -32000, err.Error()
	}
	if info.IsDir() {
		return nil, -32602, "path is a directory"
	}
	if info.Size() > acpMaxFSReadBytes {
		return nil, -32000, fmt.Sprintf("file exceeds maximum readable size (%d bytes)", acpMaxFSReadBytes)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return nil, -32000, err.Error()
	}
	var content string
	if params.Line > 0 || params.Limit > 0 {
		content = sliceACPLineWindow(data, params.Line, params.Limit)
	} else {
		content = string(data)
	}
	return map[string]any{"content": content}, 0, ""
}

func sliceACPLineWindow(data []byte, line, limit int) string {
	startLine := 0
	if line > 1 {
		startLine = line - 1
	}
	if startLine == 0 && limit <= 0 {
		return string(data)
	}
	pos, curLine := 0, 0
	for curLine < startLine {
		nl := bytes.IndexByte(data[pos:], '\n')
		if nl < 0 {
			return ""
		}
		pos += nl + 1
		curLine++
	}
	startByte := pos
	if limit <= 0 {
		return string(data[startByte:])
	}
	endByte := len(data)
	for linesTaken := 0; linesTaken < limit; linesTaken++ {
		nl := bytes.IndexByte(data[pos:], '\n')
		if nl < 0 {
			endByte = len(data)
			break
		}
		endByte = pos + nl
		pos += nl + 1
	}
	return string(data[startByte:endByte])
}
func handleACPFSWriteTextFile(workspace string, hasTurn bool, permMode string, raw json.RawMessage) (map[string]any, int, string) {
	return handleACPFSWriteTextFileWithPerm(workspace, hasTurn, permMode, raw, nil)
}
func handleACPFSWriteTextFileWithPerm(workspace string, hasTurn bool, permMode string, raw json.RawMessage, resolvePerm func(PermissionRequest) PermissionResponse) (map[string]any, int, string) {
	if !hasTurn {
		return nil, -32000, "no active turn"
	}
	var params struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, -32602, "invalid params"
	}
	target, err := resolveACPFSPath(workspace, params.Path)
	if err != nil {
		return nil, -32602, err.Error()
	}
	if permMode == config.PermissionModePlan {
		if resolvePerm == nil {
			return nil, -32000, "file writes are not allowed in plan mode"
		}
		resp := resolvePerm(PermissionRequest{
			ToolName: "fs/write_text_file",
			Kind:     "write",
			Title:    "Write file",
			Summary:  target,
			RawInput: map[string]any{"path": target},
			Options:  StandardPermissionOptions(true),
		})
		if resp.Decision != "allow_once" && resp.Decision != "allow_always" {
			return nil, -32000, cmp.Or(strings.TrimSpace(resp.Reason), "file writes are not allowed in plan mode")
		}
	} else if !isPathWithinBase(target, workspace) {
		if resolvePerm == nil {
			return nil, -32602, "path outside allowed workspace"
		}
		resp := resolvePerm(PermissionRequest{
			ToolName: "fs/write_text_file",
			Kind:     "write",
			Title:    "Write file outside workspace",
			Summary:  target,
			RawInput: map[string]any{"path": target},
			Options:  StandardPermissionOptions(true),
		})
		if resp.Decision != "allow_once" && resp.Decision != "allow_always" {
			return nil, -32000, cmp.Or(strings.TrimSpace(resp.Reason), "permission denied for path outside allowed workspace")
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, -32000, err.Error()
	}
	if err := os.WriteFile(target, []byte(params.Content), 0o644); err != nil {
		return nil, -32000, err.Error()
	}
	return map[string]any{}, 0, ""
}

type acpPermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

func buildACPPermissionRequest(raw json.RawMessage) (string, PermissionRequest, []acpPermissionOption) {
	var params struct {
		SessionID string                `json:"sessionId"`
		Options   []acpPermissionOption `json:"options"`
		ToolCall  *struct {
			ToolCallID string         `json:"toolCallId"`
			Name       string         `json:"name"`
			ToolName   string         `json:"toolName"`
			Title      string         `json:"title"`
			Kind       string         `json:"kind"`
			Args       map[string]any `json:"args"`
			RawInput   map[string]any `json:"rawInput"`
		} `json:"toolCall"`
	}
	_ = json.Unmarshal(raw, &params)
	var toolName, title, rawKind string
	var rawInput map[string]any
	var callID string
	if params.ToolCall != nil {
		callID, toolName = params.ToolCall.ToolCallID, strings.TrimSpace(params.ToolCall.Name)
		if toolName == "" {
			toolName = strings.TrimSpace(params.ToolCall.ToolName)
		}
		title = strings.TrimSpace(params.ToolCall.Title)
		toolName, rawKind = cmp.Or(toolName, title), params.ToolCall.Kind
		if len(params.ToolCall.RawInput) > 0 {
			rawInput = params.ToolCall.RawInput
		} else if len(params.ToolCall.Args) > 0 {
			rawInput = params.ToolCall.Args
		}
	}
	toolName = cmp.Or(toolName, "tool")
	kind := NormalizeToolKind(rawKind, toolName)
	sumTitle, summary := SummarizeToolCall(toolName, rawInput)
	if title = cmp.Or(title, sumTitle); summary == "" && title != "" && title != toolName {
		summary = title
	}
	var opts []PermissionOption
	hasAllowOnce, hasAllowAlways, hasReject := false, false, false
	for _, o := range params.Options {
		switch o.Kind {
		case "allow_once":
			hasAllowOnce = true
			lbl := strings.TrimSpace(o.Name)
			lbl = cmp.Or(lbl, "Allow once")
			opts = append(opts, PermissionOption{ID: o.OptionID, Kind: "allow_once", Label: lbl})
		case "allow_always":
			hasAllowAlways = true
			lbl := strings.TrimSpace(o.Name)
			lbl = cmp.Or(lbl, "Allow for session")
			opts = append(opts, PermissionOption{ID: o.OptionID, Kind: "allow_always", Label: lbl})
		case "reject_once", "reject_always":
			hasReject = true
			lbl := strings.TrimSpace(o.Name)
			lbl = cmp.Or(lbl, "Deny")
			opts = append(opts, PermissionOption{ID: o.OptionID, Kind: "reject", Label: lbl})
		}
	}
	if !hasAllowOnce && len(opts) == 0 {
		opts = StandardPermissionOptions(true)
	} else {
		if !hasAllowAlways {
			opts = append(opts, PermissionOption{ID: "session_allow", Kind: "allow_always", Label: "Allow for session"})
		}
		if !hasReject {
			opts = append(opts, PermissionOption{ID: "reject", Kind: "reject", Label: "Deny"})
		}
	}
	return params.SessionID, PermissionRequest{ID: callID, ToolName: toolName, Kind: kind, Title: title, Summary: summary, RawInput: rawInput, Options: opts}, params.Options
}
func buildACPPermissionOutcome(resp PermissionResponse, options []acpPermissionOption) map[string]any {
	if resp.Decision == "cancelled" {
		return map[string]any{"outcome": "cancelled"}
	}
	if resp.OptionID != "" && resp.OptionID != "session_allow" {
		for _, opt := range options {
			if opt.OptionID == resp.OptionID {
				return map[string]any{"outcome": "selected", "optionId": opt.OptionID}
			}
		}
	}
	findByKinds := func(kinds ...string) string {
		for _, want := range kinds {
			for _, opt := range options {
				if opt.Kind == want {
					return opt.OptionID
				}
			}
		}
		return ""
	}
	var selected string
	switch resp.Decision {
	case "allow_always":
		if selected = findByKinds("allow_always", "allow_once"); selected == "" && len(options) > 0 {
			selected = options[0].OptionID
		}
	case "allow_once":
		if selected = findByKinds("allow_once", "allow_always"); selected == "" && len(options) > 0 {
			selected = options[0].OptionID
		}
	default:
		selected = findByKinds("reject_once", "reject_always")
	}
	if selected == "" {
		return map[string]any{"outcome": "cancelled"}
	}
	return map[string]any{"outcome": "selected", "optionId": selected}
}

type acpAvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       *struct {
		Hint string `json:"hint"`
	} `json:"input"`
}

func parseACPCommands(raw []acpAvailableCommand) []SlashCommand {
	list := make([]SlashCommand, 0, len(raw))
	for _, c := range raw {
		hint := ""
		if c.Input != nil {
			hint = c.Input.Hint
		}
		list = append(list, SlashCommand{Name: c.Name, Description: c.Description, ArgumentHint: hint, Source: "harness"})
	}
	return list
}

type acpCommandCache struct {
	mu       sync.Mutex
	commands map[string][]SlashCommand
}

func (c *acpCommandCache) get(botID string) []SlashCommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.commands == nil {
		return nil
	}
	return append([]SlashCommand(nil), c.commands[botID]...)
}
func (c *acpCommandCache) set(botID string, cmds []SlashCommand) {
	if botID == "" {
		return
	}
	c.mu.Lock()
	if c.commands == nil {
		c.commands = make(map[string][]SlashCommand)
	}
	c.commands[botID] = cmds
	c.mu.Unlock()
}
func (c *acpCommandCache) captureNotification(botID string, msg rpcMessage) {
	if params, ok := parseACPSessionUpdate(msg); ok && params.Update.SessionUpdate == "available_commands_update" {
		c.set(botID, parseACPCommands(params.Update.AvailableCommands))
	}
}

type acpSessionUpdateParams struct {
	SessionID string           `json:"sessionId"`
	Update    acpSessionUpdate `json:"update"`
}
type acpPlanEntry struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}
type acpCostPayload struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

func acpCostUSD(c *acpCostPayload) float64 {
	if c == nil || c.Amount <= 0 {
		return 0
	}
	if cur := strings.TrimSpace(c.Currency); cur != "" && !strings.EqualFold(cur, "USD") {
		return 0
	}
	return c.Amount
}

// acpConfigValue is an alias for string so callers using either string or acpConfigValue remain compatible.
type acpConfigValue = string

func unmarshalACPConfigValue(data []byte) (string, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, acpJSONNullBytes) {
		return "", nil
	}
	switch trimmed[0] {
	case '"':
		// Fast path for simple unescaped ASCII JSON strings.
		if len(trimmed) >= 2 && trimmed[len(trimmed)-1] == '"' {
			inner := trimmed[1 : len(trimmed)-1]
			simple := true
			for i := 0; i < len(inner); i++ {
				b := inner[i]
				if b < 0x20 || b == '\\' || b == '"' || b >= 0x80 {
					simple = false
					break
				}
			}
			if simple {
				return string(inner), nil
			}
		}
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s, nil
		}
	case 't':
		if bytes.Equal(trimmed, acpJSONTrueBytes) {
			return "true", nil
		}
	case 'f':
		if bytes.Equal(trimmed, acpJSONFalseBytes) {
			return "false", nil
		}
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var num json.Number
		if json.Unmarshal(trimmed, &num) == nil {
			return num.String(), nil
		}
	}
	return "", fmt.Errorf("unsupported acp config value: %s", string(trimmed))
}

type acpConfigOptionEntry struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	Type         string `json:"type,omitempty"`
	CurrentValue string `json:"currentValue"`
	Options      []struct {
		Value   string `json:"value"`
		Name    string `json:"name"`
		Options []struct {
			Value string `json:"value"`
			Name  string `json:"name"`
		} `json:"options"`
	} `json:"options"`
}

func (e *acpConfigOptionEntry) UnmarshalJSON(data []byte) error {
	type alias acpConfigOptionEntry
	aux := &struct {
		CurrentValue json.RawMessage `json:"currentValue"`
		*alias
	}{
		alias: (*alias)(e),
	}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	cv, err := unmarshalACPConfigValue(aux.CurrentValue)
	if err != nil {
		return err
	}
	e.CurrentValue = cv
	return nil
}

func (e acpConfigOptionEntry) CurrentValueString() string {
	return strings.TrimSpace(e.CurrentValue)
}
type acpSessionUpdateMeta struct {
	Antigravity *struct {
		TurnUsage *acpUsagePayload `json:"turnUsage"`
	} `json:"antigravity"`
}
type acpSessionUpdate struct {
	SessionUpdate     string                 `json:"sessionUpdate"`
	MessageID         string                 `json:"messageId"`
	ToolCallID        string                 `json:"toolCallId"`
	Status            string                 `json:"status"`
	State             string                 `json:"state"`
	StopReason        string                 `json:"stopReason"`
	Error             *rpcError              `json:"error"`
	Title             string                 `json:"title"`
	Name              string                 `json:"name"`
	Kind              string                 `json:"kind"`
	ToolName          string                 `json:"toolName"`
	Content           json.RawMessage        `json:"content"`
	Entries           []acpPlanEntry         `json:"entries"`
	Used              int                    `json:"used"`
	Size              int                    `json:"size"`
	Cost              *acpCostPayload        `json:"cost"`
	CurrentModeID     string                 `json:"currentModeId"`
	ConfigOptions     []acpConfigOptionEntry `json:"configOptions"`
	Meta              *acpSessionUpdateMeta  `json:"_meta"`
	AvailableCommands []acpAvailableCommand  `json:"availableCommands"`
}

func (u acpSessionUpdate) turnUsage() *acpUsagePayload {
	if u.Meta != nil && u.Meta.Antigravity != nil && u.Meta.Antigravity.TurnUsage != nil {
		return u.Meta.Antigravity.TurnUsage
	}
	return nil
}
func isACPTerminalToolStatus(status string) bool {
	s := strings.TrimSpace(status)
	switch len(s) {
	case 4:
		return strings.EqualFold(s, "done")
	case 5:
		return strings.EqualFold(s, "error")
	case 6:
		return strings.EqualFold(s, "failed")
	case 8:
		return strings.EqualFold(s, "canceled")
	case 9:
		return strings.EqualFold(s, "completed") || strings.EqualFold(s, "cancelled")
	default:
		return false
	}
}
func parseACPSessionUpdate(msg rpcMessage) (acpSessionUpdateParams, bool) {
	if msg.Method != "session/update" {
		return acpSessionUpdateParams{}, false
	}
	var params acpSessionUpdateParams
	if json.Unmarshal(msg.Params, &params) != nil {
		return acpSessionUpdateParams{}, false
	}
	return params, true
}
const acpToolDisplayNameMaxRunes = 120

func truncateACPToolDisplayName(s string) string {
	if len(s) <= acpToolDisplayNameMaxRunes {
		return s
	}
	count := 0
	cut := 0
	for i := range s {
		if count == acpToolDisplayNameMaxRunes-1 {
			cut = i
		}
		if count == acpToolDisplayNameMaxRunes {
			return s[:cut] + "…"
		}
		count++
	}
	return s
}

func NormalizeToolDisplayName(raw string) string {
	return truncateACPToolDisplayName(compactWhitespaceField(raw))
}
func (u acpSessionUpdate) toolDisplayName() string {
	if s := compactWhitespaceField(u.Title); s != "" {
		return truncateACPToolDisplayName(s)
	}
	if s := compactWhitespaceField(u.Name); s != "" {
		return truncateACPToolDisplayName(s)
	}
	if s := compactWhitespaceField(u.ToolName); s != "" {
		return truncateACPToolDisplayName(s)
	}
	return truncateACPToolDisplayName(compactWhitespaceField(u.Kind))
}
func compactWhitespaceField(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Fast path: already compact single-spaced ASCII without tabs/newlines/double-spaces.
	needsCollapse := false
	prevSpace := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c >= 0x80 || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			needsCollapse = true
			break
		}
		if c == ' ' {
			if prevSpace {
				needsCollapse = true
				break
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
	}
	if !needsCollapse {
		return trimmed
	}
	return strings.Join(strings.Fields(trimmed), " ")
}
func buildACPPlanProgress(entries []acpPlanEntry) (PlanProgress, bool) {
	if len(entries) == 0 {
		return PlanProgress{}, false
	}
	done, current, firstPending := 0, "", ""
	for _, e := range entries {
		st, label := strings.TrimSpace(e.Status), strings.TrimSpace(e.Content)
		switch {
		case (len(st) == 9 && strings.EqualFold(st, "completed")) || (len(st) == 4 && strings.EqualFold(st, "done")):
			done++
		case (len(st) == 11 && strings.EqualFold(st, "in_progress")) || (len(st) == 10 && strings.EqualFold(st, "inprogress")) || (len(st) == 6 && strings.EqualFold(st, "active")):
			if current == "" && label != "" {
				current = label
			}
		default:
			if firstPending == "" && label != "" {
				firstPending = label
			}
		}
	}
	if current = cmp.Or(current, firstPending); current == "" {
		current = strings.TrimSpace(entries[len(entries)-1].Content)
	}
	return PlanProgress{Done: done, Total: len(entries), Current: current}, true
}
func extractACPChunkText(raw json.RawMessage) string {
	// Skip leading ASCII whitespace to dispatch directly on '{' vs '[' without a failed unmarshal.
	i := 0
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
		i++
	}
	if i >= len(raw) {
		return ""
	}
	trimmed := raw[i:]
	switch trimmed[0] {
	case '{':
		if txt, ok := decodeFastACPContentObject(trimmed); ok {
			return txt
		}
		var single struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &single) == nil && single.Text != "" {
			if single.Type == "" || single.Type == "text" {
				return single.Text
			}
		}
		return ""
	case '[':
		if txt, ok := decodeFastACPContentArray(trimmed); ok {
			return txt
		}
		var list []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &list) == nil {
			if len(list) == 1 {
				if list[0].Text != "" && (list[0].Type == "" || list[0].Type == "text") {
					return list[0].Text
				}
				return ""
			}
			var sb strings.Builder
			for _, item := range list {
				if item.Text != "" && (item.Type == "" || item.Type == "text") {
					sb.WriteString(item.Text)
				}
			}
			return sb.String()
		}
	}
	return ""
}

type acpUsageTracker struct {
	firstContextUsed, contextUsed, contextSize int
	costUSD                                    float64
	prevTurnUsage                              *acpUsagePayload
	firstStep, lastStep                        *StepUsage
	steps                                      int
	sawInputInclCache                          bool
}

func (t *acpUsageTracker) applyUsageUpdate(u acpSessionUpdate) {
	if u.Used > 0 {
		if t.firstContextUsed == 0 {
			t.firstContextUsed = u.Used
		}
		t.contextUsed = u.Used
	}
	if u.Size > 0 {
		t.contextSize = u.Size
	}
	if c := acpCostUSD(u.Cost); c > 0 {
		t.costUSD = c
	}
	tu := u.turnUsage()
	if tu == nil {
		return
	}
	if c := tu.effectiveCostUSD(); c > 0 {
		t.costUSD = c
	}
	cacheWrite := tu.CachedWriteTokens
	if cacheWrite == 0 && tu.CacheCreationTokens > 0 {
		cacheWrite = tu.CacheCreationTokens
	}
	cacheWrite1h := tu.effectiveCacheWrite1h()
	if acpInputIncludesCache(tu.TotalTokens, tu.InputTokens, tu.OutputTokens, tu.CachedReadTokens, cacheWrite, tu.ThoughtTokens) {
		t.sawInputInclCache = true
	}
	dIn, dOut, dRead, dWrite, dWrite1h := tu.InputTokens, tu.OutputTokens, tu.CachedReadTokens, cacheWrite, cacheWrite1h
	if prev := t.prevTurnUsage; prev != nil {
		prevWrite := prev.CachedWriteTokens
		if prevWrite == 0 && prev.CacheCreationTokens > 0 {
			prevWrite = prev.CacheCreationTokens
		}
		prevWrite1h := prev.effectiveCacheWrite1h()
		if tu.InputTokens >= prev.InputTokens && tu.OutputTokens >= prev.OutputTokens && tu.CachedReadTokens >= prev.CachedReadTokens && cacheWrite >= prevWrite {
			dIn, dOut, dRead, dWrite = tu.InputTokens-prev.InputTokens, tu.OutputTokens-prev.OutputTokens, tu.CachedReadTokens-prev.CachedReadTokens, cacheWrite-prevWrite
			if cacheWrite1h >= prevWrite1h {
				dWrite1h = cacheWrite1h - prevWrite1h
			}
		}
	}
	cp := *tu
	if t.prevTurnUsage = &cp; dIn <= 0 && dRead <= 0 && dWrite <= 0 {
		return
	}
	step := StepUsage{InputTokens: dIn, OutputTokens: dOut, CacheReadTokens: dRead, CacheWriteTokens: dWrite, CacheWrite1hTokens: dWrite1h}
	if t.firstStep == nil {
		first := step
		t.firstStep = &first
	}
	last := step
	t.lastStep = &last
	t.steps++
}
func (t *acpUsageTracker) toUsage(r acpPromptResult, sawTools bool) Usage {
	return t.toUsageForModel(r, sawTools, "", "")
}
func (t *acpUsageTracker) toUsageForModel(r acpPromptResult, sawTools bool, provider, model string) Usage {
	usage := r.toUsageForModel(t.contextUsed, t.contextSize, sawTools, provider, model)
	if usage.CostUSD == 0 && t.costUSD > 0 {
		usage.CostUSD = t.costUSD
	}
	if t.firstContextUsed > 0 {
		usage.FirstContextUsedTokens = t.firstContextUsed
	}
	if r.Usage == nil && t.prevTurnUsage != nil {
		usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens = t.prevTurnUsage.InputTokens, t.prevTurnUsage.OutputTokens, t.prevTurnUsage.CachedReadTokens, t.prevTurnUsage.CachedWriteTokens
		if usage.CacheWriteTokens == 0 && t.prevTurnUsage.CacheCreationTokens > 0 {
			usage.CacheWriteTokens = t.prevTurnUsage.CacheCreationTokens
		}
		usage.CacheWrite1hTokens = t.prevTurnUsage.effectiveCacheWrite1h()
		if usage.CostUSD == 0 {
			usage.CostUSD = t.prevTurnUsage.effectiveCostUSD()
		}
		usage.InputIncludesCache = acpInputIncludesCacheWithModel(provider, model, t.prevTurnUsage.TotalTokens, usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens, t.prevTurnUsage.ThoughtTokens)
	}
	if !usage.InputIncludesCache && t.sawInputInclCache && (r.Usage == nil || r.Usage.TotalTokens <= 0 || (usage.CacheReadTokens == 0 && usage.CacheWriteTokens == 0)) {
		usage.InputIncludesCache = true
	}
	if t.firstStep != nil {
		first := *t.firstStep
		usage.FirstStep = &first
		last := *t.lastStep
		usage.LastStep, usage.Steps, usage.AggregatedOnly = &last, t.steps, false
	}
	return usage
}

type acpTurnAccumulator struct {
	opts                   RunOptions
	onCommands             func([]SlashCommand)
	onModeChange           func(modeID string)
	onConfigOptions        func(opts []acpConfigOptionEntry)
	onSessionInfo          func(title string)
	textTracker            stepTextTracker
	tools                  []string
	seenToolIDs            map[string]bool
	openTools              map[string]string
	lastUpdateKind         string
	lastEventAt            time.Time
	eventCount             int
	usage                  acpUsageTracker
	v2State                string
	v2SawActive, v2Settled bool
	v2StopReason           string
	v2Err                  *rpcError
	lastMsgID              string
	steerTracker           steerReadTracker
	timing                 *turnTimingTracker
}

func (a *acpTurnAccumulator) beginSteerWait() {
	if a == nil {
		return
	}
	var openIDs []string
	if len(a.openTools) > 0 {
		openIDs = make([]string, 0, len(a.openTools))
		for id := range a.openTools {
			openIDs = append(openIDs, id)
		}
	}
	a.steerTracker.begin(openIDs, a.lastMsgID)
}

func (a *acpTurnAccumulator) handleNotification(msg rpcMessage) {
	params, ok := parseACPSessionUpdate(msg)
	if !ok {
		return
	}
	a.applyUpdate(params.Update)
}
func (a *acpTurnAccumulator) applyFastChunk(kind string, isThought bool, messageID, chunk string) {
	a.eventCount++
	a.lastEventAt = time.Now()
	if kind != "" {
		a.lastUpdateKind = kind
	}
	if mid := strings.TrimSpace(messageID); mid != "" {
		a.lastMsgID = mid
	}
	if chunk == "" {
		return
	}
	a.timing.markFirstEvent()
	a.steerTracker.onAgentActivity(messageID, a.opts.OnSteerConsumed)
	if !isThought {
		if a.textTracker.appendChunk(messageID, chunk) && a.opts.OnTextBreak != nil {
			a.opts.OnTextBreak()
		}
		if a.opts.OnText != nil {
			a.opts.OnText(chunk)
		}
		return
	}
	if a.textTracker.hasCurrentText() && (messageID == "" || a.textTracker.curID == "" || messageID != a.textTracker.curID) {
		a.textTracker.markBoundary()
	}
	if a.opts.OnThought != nil {
		a.opts.OnThought(chunk)
	}
}
func (a *acpTurnAccumulator) applyUpdate(u acpSessionUpdate) {
	a.eventCount++
	a.lastEventAt = time.Now()
	if kind := strings.TrimSpace(u.SessionUpdate); kind != "" {
		a.lastUpdateKind = kind
	}
	switch u.SessionUpdate {
	case "available_commands_update":
		if a.onCommands != nil {
			a.onCommands(parseACPCommands(u.AvailableCommands))
		}
	case "current_mode_update":
		if modeID := strings.TrimSpace(u.CurrentModeID); modeID != "" && a.onModeChange != nil {
			a.onModeChange(modeID)
		}
	case "config_option_update":
		if len(u.ConfigOptions) > 0 && a.onConfigOptions != nil {
			a.onConfigOptions(u.ConfigOptions)
		}
	case "session_info_update":
		if title := strings.TrimSpace(u.Title); title != "" && a.onSessionInfo != nil {
			a.onSessionInfo(title)
		}
	case "usage_update":
		a.usage.applyUsageUpdate(u)
		a.steerTracker.markStepBoundary()
		if a.opts.OnUsage != nil && a.usage.contextUsed > 0 {
			a.opts.OnUsage(a.usage.contextUsed, a.usage.contextSize)
		}
	case "user_message_chunk", "user_message":
		a.steerTracker.confirmConsumed(a.opts.OnSteerConsumed)
	case "state_update":
		st := strings.ToLower(strings.TrimSpace(u.State))
		if st != "" {
			a.v2State = st
		}
		switch st {
		case "running", "requires_action":
			a.v2SawActive = true
			a.v2Settled = false
		case "idle":
			a.v2Settled = true
			if sr := strings.TrimSpace(u.StopReason); sr != "" {
				a.v2StopReason = sr
			}
			if u.Error != nil {
				cp := *u.Error
				a.v2Err = &cp
			}
		}
	case "agent_message_chunk", "agent_message":
		if mid := strings.TrimSpace(u.MessageID); mid != "" {
			a.lastMsgID = mid
		}
		if chunk := extractACPChunkText(u.Content); chunk != "" {
			a.timing.markFirstEvent()
			a.steerTracker.onAgentActivity(u.MessageID, a.opts.OnSteerConsumed)
			if a.textTracker.appendChunk(u.MessageID, chunk) && a.opts.OnTextBreak != nil {
				a.opts.OnTextBreak()
			}
			if a.opts.OnText != nil {
				a.opts.OnText(chunk)
			}
		}
	case "agent_thought_chunk", "agent_thought":
		if mid := strings.TrimSpace(u.MessageID); mid != "" {
			a.lastMsgID = mid
		}
		if chunk := extractACPChunkText(u.Content); chunk != "" {
			a.timing.markFirstEvent()
			a.steerTracker.onAgentActivity(u.MessageID, a.opts.OnSteerConsumed)
			if a.textTracker.hasCurrentText() && (u.MessageID == "" || a.textTracker.curID == "" || u.MessageID != a.textTracker.curID) {
				a.textTracker.markBoundary()
			}
			if a.opts.OnThought != nil {
				a.opts.OnThought(chunk)
			}
		}
	case "plan", "plan_update":
		if a.opts.OnPlan != nil {
			if progress, ok := buildACPPlanProgress(u.Entries); ok {
				a.opts.OnPlan(progress)
			}
		}
	case "tool_call", "tool_call_update":
		if u.SessionUpdate == "tool_call" || (isACPTerminalToolStatus(u.Status) && a.textTracker.hasCurrentText()) {
			a.textTracker.markBoundary()
		}
		toolName := u.toolDisplayName()
		terminalTool := isACPTerminalToolStatus(u.Status)
		if u.ToolCallID != "" {
			if terminalTool {
				delete(a.openTools, u.ToolCallID)
				a.steerTracker.markToolClosed(u.ToolCallID)
			} else if u.SessionUpdate == "tool_call" || u.Status != "" {
				if a.openTools == nil {
					a.openTools = make(map[string]string)
				}
				label := toolName
				label = cmp.Or(label, u.ToolCallID)
				a.openTools[u.ToolCallID] = label
			}
		} else if terminalTool {
			a.steerTracker.markToolClosed("")
		}
		if toolName != "" {
			alreadySeen := false
			if u.ToolCallID != "" {
				if a.seenToolIDs == nil {
					a.seenToolIDs = make(map[string]bool)
				}
				if a.seenToolIDs[u.ToolCallID] {
					alreadySeen = true
				} else {
					a.seenToolIDs[u.ToolCallID] = true
				}
			}
			if !alreadySeen {
				a.timing.onToolStart(u.ToolCallID)
				a.steerTracker.onAgentActivity("", a.opts.OnSteerConsumed)
				a.textTracker.markBoundary()
				if a.tools = append(a.tools, toolName); a.opts.OnToolUse != nil {
					a.opts.OnToolUse(toolName)
				}
			}
		}
		if terminalTool {
			a.timing.onToolEnd(u.ToolCallID)
		}
	}
}
func isSilentSentinelText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	clean := strings.Trim(trimmed, " \t\r\n`\"'.")
	return strings.EqualFold(clean, "NO_REPLY")
}
func (a *acpTurnAccumulator) isSettledSilentReply() bool {
	if a == nil || !a.opts.Ephemeral {
		return false
	}
	return len(a.openTools) == 0 && isSilentSentinelText(a.text())
}
func (a *acpTurnAccumulator) openToolSummary() string {
	if a == nil || len(a.openTools) == 0 {
		return "none"
	}
	names := make([]string, 0, len(a.openTools))
	for id, name := range a.openTools {
		if strings.TrimSpace(name) != "" {
			names = append(names, name)
		} else {
			names = append(names, id)
		}
	}
	sort.Strings(names)
	if len(names) > 4 {
		names = append(names[:4], fmt.Sprintf("+%d", len(names)-4))
	}
	return strings.Join(names, ",")
}
func (a *acpTurnAccumulator) diagnosticSummary(now time.Time) string {
	if a == nil {
		return "events=0"
	}
	lastKind := a.lastUpdateKind
	lastKind = cmp.Or(lastKind, "none")
	ageStr := "n/a"
	if !a.lastEventAt.IsZero() {
		ageStr = now.Sub(a.lastEventAt).Round(time.Millisecond).String()
	}
	txt := strings.TrimSpace(a.text())
	tail := txt
	if len(tail) > 80 {
		tail = "..." + tail[len(tail)-80:]
	}
	tail = strings.Join(strings.Fields(tail), " ")
	return fmt.Sprintf("events=%d lastUpdate=%s lastEventAge=%s openTools=[%s] tools=%d textBytes=%d textTail=%q", a.eventCount, lastKind, ageStr, a.openToolSummary(), len(a.tools), len(txt), tail)
}
func hasASCIISuffixFoldACP(s string, end int, suffixLower string) bool {
	n := len(suffixLower)
	if end < n {
		return false
	}
	start := end - n
	for i := 0; i < n; i++ {
		c := s[start+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != suffixLower[i] {
			return false
		}
	}
	return true
}

func hasACPSecretKeyBefore(s string, sepIdx int) bool {
	end := sepIdx
	for end > 0 {
		c := s[end-1]
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
			break
		}
		end--
	}
	if end < 3 {
		return false
	}
	c := s[end-1]
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	switch c {
	case 'y':
		return hasASCIISuffixFoldACP(s, end, "key")
	case 'n':
		return hasASCIISuffixFoldACP(s, end, "token") || hasASCIISuffixFoldACP(s, end, "authorization")
	case 't':
		return hasASCIISuffixFoldACP(s, end, "secret")
	case 'd':
		return hasASCIISuffixFoldACP(s, end, "password")
	default:
		return false
	}
}

func hasACPSecretHint(s string) bool {
	// Check for case-insensitive "bearer" followed by whitespace.
	for off := 0; off+7 <= len(s); {
		relB := strings.IndexByte(s[off:len(s)-6], 'b')
		relU := strings.IndexByte(s[off:len(s)-6], 'B')
		rel := relB
		if rel < 0 || (relU >= 0 && relU < rel) {
			rel = relU
		}
		if rel < 0 {
			break
		}
		i := off + rel
		if (s[i+1]|0x20) == 'e' &&
			(s[i+2]|0x20) == 'a' &&
			(s[i+3]|0x20) == 'r' &&
			(s[i+4]|0x20) == 'e' &&
			(s[i+5]|0x20) == 'r' {
			ws := s[i+6]
			if ws == ' ' || ws == '\t' || ws == '\n' || ws == '\r' || ws == '\f' {
				return true
			}
		}
		off = i + 1
	}
	// Check for ':' or '=' preceded by a secret key word.
	for _, sep := range []byte{':', '='} {
		for off := 0; off < len(s); {
			rel := strings.IndexByte(s[off:], sep)
			if rel < 0 {
				break
			}
			pos := off + rel
			if hasACPSecretKeyBefore(s, pos) {
				return true
			}
			off = pos + 1
		}
	}
	return false
}

func isACPSecretWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isACPBearerTokenChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
		c == '.' || c == '_' || c == '~' || c == '+' || c == '/' || c == '=' || c == '-'
}

func isACPSecretValStop(c byte) bool {
	return isACPSecretWS(c) || c == ',' || c == ';' || c == '\'' || c == '"' || c == '}' || c == ']'
}

func matchACPSecretKeywordAt(s string, i int) int {
	rem := len(s) - i
	if rem < 5 {
		return 0
	}
	switch s[i] | 0x20 {
	case 'b':
		if rem >= 7 && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'a' && (s[i+3]|0x20) == 'r' && (s[i+4]|0x20) == 'e' && (s[i+5]|0x20) == 'r' && isACPSecretWS(s[i+6]) {
			return 6
		}
	case 'a':
		if rem >= 6 && (s[i+1]|0x20) == 'p' && (s[i+2]|0x20) == 'i' {
			j := i + 3
			if j < len(s) && (s[j] == '_' || s[j] == '-') {
				j++
			}
			if j+3 <= len(s) && (s[j]|0x20) == 'k' && (s[j+1]|0x20) == 'e' && (s[j+2]|0x20) == 'y' {
				return (j + 3) - i
			}
		}
		if rem >= 13 &&
			(s[i+1]|0x20) == 'u' && (s[i+2]|0x20) == 't' && (s[i+3]|0x20) == 'h' &&
			(s[i+4]|0x20) == 'o' && (s[i+5]|0x20) == 'r' && (s[i+6]|0x20) == 'i' &&
			(s[i+7]|0x20) == 'z' && (s[i+8]|0x20) == 'a' && (s[i+9]|0x20) == 't' &&
			(s[i+10]|0x20) == 'i' && (s[i+11]|0x20) == 'o' && (s[i+12]|0x20) == 'n' {
			return 13
		}
	case 't':
		if rem >= 5 && (s[i+1]|0x20) == 'o' && (s[i+2]|0x20) == 'k' && (s[i+3]|0x20) == 'e' && (s[i+4]|0x20) == 'n' {
			return 5
		}
	case 's':
		if rem >= 6 && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'c' && (s[i+3]|0x20) == 'r' && (s[i+4]|0x20) == 'e' && (s[i+5]|0x20) == 't' {
			return 6
		}
	case 'p':
		if rem >= 8 && (s[i+1]|0x20) == 'a' && (s[i+2]|0x20) == 's' && (s[i+3]|0x20) == 's' &&
			(s[i+4]|0x20) == 'w' && (s[i+5]|0x20) == 'o' && (s[i+6]|0x20) == 'r' && (s[i+7]|0x20) == 'd' {
			return 8
		}
	}
	return 0
}

func redactACPSecretsFast(s string) string {
	n := len(s)
	var b strings.Builder
	last := 0
	for i := 0; i < n; {
		kwLen := matchACPSecretKeywordAt(s, i)
		if kwLen == 0 {
			i++
			continue
		}
		end := 0
		if kwLen == 6 && (s[i]|0x20) == 'b' {
			j := i + 6
			for j < n && isACPSecretWS(s[j]) {
				j++
			}
			valStart := j
			for j < n && isACPBearerTokenChar(s[j]) {
				j++
			}
			if j > valStart {
				end = j
			}
		} else {
			j := i + kwLen
			for j < n && isACPSecretWS(s[j]) {
				j++
			}
			if j < n && (s[j] == ':' || s[j] == '=') {
				j++
				for j < n && isACPSecretWS(s[j]) {
					j++
				}
				valStart := j
				for j < n && !isACPSecretValStop(s[j]) {
					j++
				}
				if j > valStart {
					end = j
				}
			}
		}
		if end == 0 {
			i++
			continue
		}
		if b.Cap() == 0 {
			b.Grow(n)
		}
		b.WriteString(s[last:i])
		b.WriteString("[REDACTED]")
		last = end
		i = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func redactACPLogText(s string, maxBytes int) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	if hasACPSecretHint(s) {
		s = redactACPSecretsFast(s)
	}
	if maxBytes > 0 && len(s) > maxBytes {
		s = "..." + s[len(s)-maxBytes:]
	}
	return s
}
func logACPPromptDiagnostic(prefix, reason, botID, sessionID string, started time.Time, acc *acpTurnAccumulator, stderrDetail, extraLogTail string) {
	prefix = cmp.Or(prefix, "acp")
	now := time.Now()
	elapsed, diag, stderr, extra := now.Sub(started).Round(time.Millisecond), acc.diagnosticSummary(now), redactACPLogText(strings.Join(strings.Fields(stderrDetail), " "), 400), redactACPLogText(extraLogTail, 1500)
	switch {
	case stderr != "" && extra != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s stderr=%q agyLogTail=%q", prefix, reason, botID, sessionID, elapsed, diag, stderr, extra)
	case stderr != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s stderr=%q", prefix, reason, botID, sessionID, elapsed, diag, stderr)
	case extra != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s agyLogTail=%q", prefix, reason, botID, sessionID, elapsed, diag, extra)
	default:
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s", prefix, reason, botID, sessionID, elapsed, diag)
	}
}
func (a *acpTurnAccumulator) markBoundary() {
	a.textTracker.markBoundary()
}
func (a *acpTurnAccumulator) text() string {
	return a.textTracker.finalText()
}
func (a *acpTurnAccumulator) partialResult(botID, sessionID string) *TurnResult {
	return &TurnResult{BotID: botID, SessionID: sessionID, Text: a.text(), Tools: a.tools}
}

type acpUsagePayload struct {
	TotalTokens         int `json:"totalTokens"`
	InputTokens         int `json:"inputTokens"`
	OutputTokens        int `json:"outputTokens"`
	ThoughtTokens       int `json:"thoughtTokens"`
	CachedReadTokens    int `json:"cachedReadTokens"`
	CachedWriteTokens   int `json:"cachedWriteTokens"`
	CacheCreationTokens int `json:"cacheCreationTokens"`
	CacheWrite1hTokens  int `json:"cacheWrite1hTokens"`
	Ephemeral1hTokens   int `json:"ephemeral_1h_input_tokens"`
	CacheCreation       *struct {
		Ephemeral5m int `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation,omitempty"`
	CostUSD float64         `json:"costUsd"`
	Cost    *acpCostPayload `json:"cost"`
}

func (u *acpUsagePayload) effectiveCacheWrite1h() int {
	if u == nil {
		return 0
	}
	cw := u.CachedWriteTokens
	if cw == 0 && u.CacheCreationTokens > 0 {
		cw = u.CacheCreationTokens
	}
	var cc1h int
	if u.CacheCreation != nil {
		cc1h = u.CacheCreation.Ephemeral1h
	}
	return clampCacheWrite1h(cw, u.CacheWrite1hTokens, u.Ephemeral1hTokens, cc1h)
}
func (u *acpUsagePayload) effectiveCostUSD() float64 {
	if u == nil {
		return 0
	}
	if u.CostUSD > 0 {
		return u.CostUSD
	}
	return acpCostUSD(u.Cost)
}

type acpPromptResult struct {
	StopReason string           `json:"stopReason"`
	Usage      *acpUsagePayload `json:"usage"`
	Cost       *acpCostPayload  `json:"cost"`
}

func parseACPPromptResult(raw json.RawMessage) acpPromptResult {
	var out acpPromptResult
	_ = json.Unmarshal(raw, &out)
	return out
}
func (r acpPromptResult) toUsage(contextUsed, contextSize int, sawTools bool) Usage {
	return r.toUsageForModel(contextUsed, contextSize, sawTools, "", "")
}
func (r acpPromptResult) toUsageForModel(contextUsed, contextSize int, sawTools bool, provider, model string) Usage {
	var usage Usage
	if r.Usage != nil {
		usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens = r.Usage.InputTokens, r.Usage.OutputTokens, r.Usage.CachedReadTokens, r.Usage.CachedWriteTokens
		if usage.CacheWriteTokens == 0 && r.Usage.CacheCreationTokens > 0 {
			usage.CacheWriteTokens = r.Usage.CacheCreationTokens
		}
		usage.CacheWrite1hTokens = r.Usage.effectiveCacheWrite1h()
		usage.CostUSD = r.Usage.effectiveCostUSD()
		usage.InputIncludesCache = acpInputIncludesCacheWithModel(provider, model, r.Usage.TotalTokens, usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens, r.Usage.ThoughtTokens)
	}
	if usage.CostUSD == 0 {
		usage.CostUSD = acpCostUSD(r.Cost)
	}
	if contextUsed > 0 {
		usage.ContextUsedTokens = contextUsed
	}
	if contextSize > 0 {
		usage.ContextWindowTokens = contextSize
	}
	if sawTools && usage.FirstStep == nil {
		usage.AggregatedOnly = true
	}
	return usage
}
func isACPBypassMode(modeID string) bool {
	switch strings.ToLower(strings.TrimSpace(modeID)) {
	case "bypasspermissions", "bypass", "yolo", "auto", "autopilot", "#autopilot":
		return true
	default:
		return false
	}
}
func pickACPMode(available map[string]bool, permMode string) string {
	if len(available) == 0 {
		return ""
	}
	var candidates []string
	switch permMode {
	case config.PermissionModeAuto:
		candidates = []string{"bypassPermissions", "bypass", "yolo", "auto", "autopilot", "#autopilot"}
	case config.PermissionModeAsk:
		candidates = []string{"default", "ask", "manual", "agent", "#agent"}
	case config.PermissionModePlan:
		candidates = []string{"plan", "#plan"}
	}
	for _, c := range candidates {
		if available[c] {
			return c
		}
	}
	return ""
}
func mergeACPUsage(dst, src *acpUsagePayload) *acpUsagePayload {
	if src == nil {
		return dst
	}
	if dst == nil {
		cp := *src
		if src.Cost != nil {
			costCopy := *src.Cost
			cp.Cost = &costCopy
		}
		return &cp
	}
	dst.TotalTokens += src.TotalTokens
	dst.InputTokens += src.InputTokens
	dst.OutputTokens += src.OutputTokens
	dst.ThoughtTokens += src.ThoughtTokens
	dst.CachedReadTokens += src.CachedReadTokens
	dst.CachedWriteTokens += src.CachedWriteTokens
	dst.CacheCreationTokens += src.CacheCreationTokens
	dstCost, srcCost := dst.effectiveCostUSD(), src.effectiveCostUSD()
	if dstCost+srcCost > 0 {
		dst.CostUSD = dstCost + srcCost
	}
	return dst
}
func mergeACPCost(dst, src *acpCostPayload) *acpCostPayload {
	srcUSD := acpCostUSD(src)
	if srcUSD <= 0 {
		return dst
	}
	dstUSD := acpCostUSD(dst)
	return &acpCostPayload{Amount: dstUSD + srcUSD, Currency: "USD"}
}
func drainCancelAck(lines <-chan []byte, wantID string, maxWait time.Duration) bool {
	return drainCancelAcks(lines, map[string]bool{wantID: true}, maxWait)
}
func drainCancelAcks(lines <-chan []byte, pending map[string]bool, maxWait time.Duration) bool {
	if len(pending) == 0 {
		return true
	}
	rem := make(map[string]bool, len(pending))
	for k := range pending {
		rem[k] = true
	}
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	for len(rem) > 0 {
		select {
		case <-timer.C:
			return false
		case line, ok := <-lines:
			if !ok {
				return false
			}
			var msg rpcMessage
			if json.Unmarshal(line, &msg) != nil {
				continue
			}
			if msg.Method == "" {
				id := strings.TrimSpace(string(msg.ID))
				delete(rem, id)
			}
		}
	}
	return true
}

type acpSessionInfo struct {
	SessionID                                  string
	Resumed                                    bool
	AvailableModes                             map[string]bool
	CurrentMode, CurrentModel                  string
	AdvertisesModels                           bool
	AvailableModels                            map[string]bool
	ModelConfigID, AgentConfigID, CurrentAgent string
}
type acpClient struct {
	*lineProc
	acpTurnState
	logPrefix                                                string
	onInitLine                                               func([]byte) error
	workspace, sessionID                                     string
	envFP                                                    poolEnvFingerprint
	nextID                                                   atomic.Int64
	protocolVersion                                          int
	agentCaps                                                acpAgentCapabilities
	availableModes                                           map[string]bool
	appliedMode                                              string
	bypassSession                                            bool
	appliedModel, appliedThoughtLevel                                         string
	advertisesModels                                                          bool
	availableModels                                                           map[string]bool
	availableModelNames                                                       map[string]string
	configModelValues, configThoughtValues                                    map[string]bool
	modelConfigID, agentConfigID, thoughtConfigID, appliedAgent, sessionTitle string
	optionDescriptors                                                         []ModelOptionDescriptor
	appliedOptions                                                            map[string]string
	onOptionDescriptors                                                       func([]ModelOptionDescriptor)
	sessionOpenTimeout, controlRPCTimeout                                     time.Duration
	activeReqs                                                                atomic.Int32
	lastHandshakeMs, lastSessionOpenMs                                        int64
	extraMCPServers                                                           []any
}

func (c *acpClient) effectiveSessionOpenTimeout() time.Duration {
	if c != nil && c.sessionOpenTimeout > 0 {
		return c.sessionOpenTimeout
	}
	return acpSessionOpenTimeout
}
func (c *acpClient) effectiveControlRPCTimeout() time.Duration {
	if c != nil && c.controlRPCTimeout > 0 {
		return c.controlRPCTimeout
	}
	return acpControlRPCTimeout
}
func (c *acpClient) stderrDetail() string {
	if c == nil || c.lineProc == nil || c.lineProc.stderr == nil {
		return ""
	}
	return strings.TrimSpace(c.lineProc.stderr.String())
}
func newACPClient(lp *lineProc, workspace, logPrefix string, onInitLine func([]byte) error) *acpClient {
	logPrefix = cmp.Or(logPrefix, "acp")
	return &acpClient{lineProc: lp, logPrefix: logPrefix, onInitLine: onInitLine, workspace: workspace, availableModes: make(map[string]bool)}
}
func (c *acpClient) applyModeUpdate(modeID string) {
	if modeID = strings.TrimSpace(modeID); modeID == "" {
		return
	}
	if c.appliedMode = modeID; isACPBypassMode(modeID) {
		c.bypassSession = true
	}
}
func matchAvailableACPModel(available map[string]bool, candidate string) (string, bool) {
	if candidate = strings.TrimSpace(candidate); candidate == "" || len(available) == 0 {
		return "", false
	}
	if available[candidate] {
		return candidate, true
	}
	for k := range available {
		if strings.EqualFold(k, candidate) {
			return k, true
		}
	}
	return "", false
}
func resolveACPConfigModel(currentModel, modelVal, thoughtVal string, available map[string]bool) string {
	currentModel, modelVal, thoughtVal = strings.TrimSpace(currentModel), strings.TrimSpace(modelVal), strings.TrimSpace(thoughtVal)
	if modelVal != "" {
		if thoughtVal != "" {
			if m, ok := matchAvailableACPModel(available, modelVal+"-"+thoughtVal); ok {
				return m
			}
			if currentModel != "" && strings.HasPrefix(strings.ToLower(currentModel), strings.ToLower(modelVal)+"-") {
				return modelVal + "-" + thoughtVal
			}
		}
		if thoughtVal == "" && currentModel != "" && strings.HasPrefix(strings.ToLower(currentModel), strings.ToLower(modelVal)+"-") {
			if m, ok := matchAvailableACPModel(available, currentModel); ok {
				return m
			}
			if len(available) == 0 {
				return currentModel
			}
		}
		return modelVal
	}
	if thoughtVal != "" && currentModel != "" {
		if m, ok := matchAvailableACPModel(available, currentModel+"-"+thoughtVal); ok {
			return m
		}
		if idx := strings.LastIndex(currentModel, "-"); idx > 0 {
			if m, ok := matchAvailableACPModel(available, currentModel[:idx]+"-"+thoughtVal); ok {
				return m
			}
		}
	}
	return currentModel
}
var acpThoughtSuffixes = map[string]bool{
	"off": true, "none": true, "auto": true, "minimal": true,
	"low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

func closestACPThoughtFallbacks(suffix string) []string {
	switch strings.ToLower(strings.TrimSpace(suffix)) {
	case "max", "xhigh":
		return []string{"high", "medium", "low", "minimal"}
	case "high":
		return []string{"medium", "xhigh", "low", "minimal"}
	case "medium":
		return []string{"high", "low", "xhigh", "minimal"}
	case "low", "minimal":
		return []string{"medium", "high", "xhigh"}
	default:
		return []string{"medium", "high", "low", "xhigh"}
	}
}

type acpModelResolution struct {
	modelID            string
	configModelValue   string
	configThoughtValue string
	keepSessionDefault bool
}

func (c *acpClient) attachConfigSplit(res *acpModelResolution) {
	if c == nil || res == nil || res.modelID == "" || len(c.configModelValues) == 0 {
		return
	}
	if canonical, ok := matchAvailableACPModel(c.configModelValues, res.modelID); ok {
		res.configModelValue = canonical
		return
	}
	base, thought := splitModelEffortSuffix(res.modelID, acpThoughtSuffixes)
	if base == "" || thought == "" {
		return
	}
	canonBase, okBase := matchAvailableACPModel(c.configModelValues, base)
	if !okBase {
		return
	}
	res.configModelValue = canonBase
	if len(c.configThoughtValues) > 0 {
		if canonThought, okThought := matchAvailableACPModel(c.configThoughtValues, thought); okThought {
			res.configThoughtValue = canonThought
		}
	} else {
		res.configThoughtValue = thought
	}
}

// resolveRequestedModel normalizes a requested model ID against the live model
// catalog and configOptions advertised by the ACP server in session/new or
// config_option_update. When the server advertised a non-empty availableModels
// catalog and the requested model cannot be matched (for example, a cross-node
// or account-tier-unavailable model ID), it falls back to the closest
// same-family tier or keeps the session's active default model instead of
// failing the turn with an unknown-model RPC error.
func (c *acpClient) resolveRequestedModel(requested string) acpModelResolution {
	req := strings.TrimSpace(requested)
	if c == nil || req == "" {
		return acpModelResolution{modelID: req}
	}
	if len(c.availableModels) == 0 {
		res := acpModelResolution{modelID: req}
		c.attachConfigSplit(&res)
		return res
	}
	// 1. Exact or case-insensitive match against advertised models.
	if m, ok := matchAvailableACPModel(c.availableModels, req); ok {
		res := acpModelResolution{modelID: m}
		c.attachConfigSplit(&res)
		return res
	}
	// 2. Cross-node federated prefix resolution (e.g. magpie/node/auto/x <-> magpie/auto/x).
	keys := make([]string, 0, len(c.availableModels))
	for k := range c.availableModels {
		keys = append(keys, k)
	}
	if resolved := resolveLocalModelID(req, keys); resolved != "" {
		if m, ok := matchAvailableACPModel(c.availableModels, resolved); ok {
			res := acpModelResolution{modelID: m}
			c.attachConfigSplit(&res)
			return res
		}
	}
	// 3. Provider-stripped bare model ID (e.g. google/gemini-4-neon-high -> gemini-4-neon-high).
	_, bare := splitProviderModel(req)
	if bare != "" && bare != req {
		if m, ok := matchAvailableACPModel(c.availableModels, bare); ok {
			res := acpModelResolution{modelID: m}
			c.attachConfigSplit(&res)
			return res
		}
	}
	// 4. Display-name match (e.g. "Gemini Neon (High)" -> "gemini-4-neon-high").
	if len(c.availableModelNames) > 0 {
		if m, ok := c.availableModelNames[strings.ToLower(req)]; ok && m != "" {
			res := acpModelResolution{modelID: m}
			c.attachConfigSplit(&res)
			return res
		}
	}
	// 5. Split <base>-<thought> against configOptions[model] + configOptions[thought_level].
	candidates := []string{req}
	if bare != "" && bare != req {
		candidates = append(candidates, bare)
	}
	for _, cand := range candidates {
		base, thought := splitModelEffortSuffix(cand, acpThoughtSuffixes)
		if base == "" || thought == "" {
			continue
		}
		if canonBase, okBase := matchAvailableACPModel(c.configModelValues, base); okBase {
			if canonThought, okThought := matchAvailableACPModel(c.configThoughtValues, thought); okThought {
				composite := canonBase + "-" + canonThought
				if m, ok := matchAvailableACPModel(c.availableModels, composite); ok {
					composite = m
				}
				return acpModelResolution{
					modelID:            composite,
					configModelValue:   canonBase,
					configThoughtValue: canonThought,
				}
			}
		}
	}
	// 6. Same-family thinking-tier fallback (e.g. gemini-4-neon-xhigh -> gemini-4-neon-high).
	for _, cand := range candidates {
		base, suffix := splitModelEffortSuffix(cand, acpThoughtSuffixes)
		if base == "" {
			continue
		}
		for _, alt := range closestACPThoughtFallbacks(suffix) {
			if m, ok := matchAvailableACPModel(c.availableModels, base+"-"+alt); ok {
				log.Printf("[%s] requested model %q not in advertised availableModels; using same-family variant %q", c.logPrefix, req, m)
				res := acpModelResolution{modelID: m}
				c.attachConfigSplit(&res)
				return res
			}
		}
		if suffix != "" {
			if m, ok := matchAvailableACPModel(c.availableModels, base); ok {
				log.Printf("[%s] requested model %q not in advertised availableModels; using base model %q", c.logPrefix, req, m)
				res := acpModelResolution{modelID: m}
				c.attachConfigSplit(&res)
				return res
			}
		}
	}
	// 7. Requested model is absent from the server's advertised catalog.
	// When the session already has a valid active model, keep it rather than
	// failing the turn with an unknown-model RPC error.
	if cur := strings.TrimSpace(c.appliedModel); cur != "" {
		log.Printf("[%s] requested model %q is not in advertised availableModels (%d models); keeping session default %q", c.logPrefix, req, len(c.availableModels), cur)
		return acpModelResolution{keepSessionDefault: true}
	}
	return acpModelResolution{modelID: req}
}

func (c *acpClient) applyModelConfigOption(ctx context.Context, timeout time.Duration, cfgID string, res acpModelResolution) error {
	val := res.configModelValue
	if val == "" {
		val = res.modelID
	}
	cCtx, cCancel := context.WithTimeout(ctx, timeout)
	raw, err := c.call(cCtx, "session/set_config_option", map[string]any{"sessionId": c.sessionID, "configId": cfgID, "value": val}, nil)
	cCancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_config_option", timeout, c.stderrDetail(), err)
		}
		return err
	}
	var cfgRes struct {
		ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &cfgRes) == nil && len(cfgRes.ConfigOptions) > 0 {
		c.applyConfigOptions(cfgRes.ConfigOptions)
	}
	if res.configThoughtValue != "" && c.thoughtConfigID != "" && !strings.EqualFold(strings.TrimSpace(c.appliedThoughtLevel), res.configThoughtValue) {
		tCtx, tCancel := context.WithTimeout(ctx, timeout)
		tRaw, tErr := c.call(tCtx, "session/set_config_option", map[string]any{"sessionId": c.sessionID, "configId": c.thoughtConfigID, "value": res.configThoughtValue}, nil)
		tCancel()
		if tErr != nil {
			if ctx.Err() != nil || !c.alive() {
				return tErr
			}
			if !isACPMethodUnsupported(tErr) {
				log.Printf("[%s] session/set_config_option(%s=%q) after model switch failed (%v); keeping server thought level", c.logPrefix, c.thoughtConfigID, res.configThoughtValue, tErr)
			}
		} else {
			c.appliedThoughtLevel = res.configThoughtValue
			var tCfgRes struct {
				ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
			}
			if len(tRaw) > 0 && json.Unmarshal(tRaw, &tCfgRes) == nil && len(tCfgRes.ConfigOptions) > 0 {
				c.applyConfigOptions(tCfgRes.ConfigOptions)
			}
		}
	}
	if res.modelID != "" {
		c.appliedModel = res.modelID
	}
	return nil
}

func (c *acpClient) applyConfigOptions(opts []acpConfigOptionEntry) {
	var modelVal, thoughtVal string
	for _, opt := range opts {
		id, cat, val := strings.TrimSpace(opt.ID), strings.ToLower(strings.TrimSpace(opt.Category)), opt.CurrentValueString()
		if id == "model" || cat == "model" {
			if c.modelConfigID == "" && id != "" {
				c.modelConfigID = id
			}
			if val != "" {
				modelVal = val
			}
			recordModelOpt := func(v, name string) {
				v = strings.TrimSpace(v)
				if v == "" {
					return
				}
				if c.availableModels == nil {
					c.availableModels = make(map[string]bool)
				}
				c.availableModels[v] = true
				if c.configModelValues == nil {
					c.configModelValues = make(map[string]bool)
				}
				c.configModelValues[v] = true
				if n := strings.ToLower(strings.TrimSpace(name)); n != "" {
					if c.availableModelNames == nil {
						c.availableModelNames = make(map[string]string)
					}
					if _, exists := c.availableModelNames[n]; !exists {
						c.availableModelNames[n] = v
					}
				}
			}
			for _, o := range opt.Options {
				recordModelOpt(o.Value, o.Name)
				for _, sub := range o.Options {
					recordModelOpt(sub.Value, sub.Name)
				}
			}
		}
		if id == "thought_level" || cat == "thought_level" {
			if c.thoughtConfigID == "" && id != "" {
				c.thoughtConfigID = id
			}
			if val != "" {
				thoughtVal = val
			}
			recordThoughtOpt := func(v string) {
				if v = strings.TrimSpace(v); v != "" {
					if c.configThoughtValues == nil {
						c.configThoughtValues = make(map[string]bool)
					}
					c.configThoughtValues[v] = true
				}
			}
			for _, o := range opt.Options {
				recordThoughtOpt(o.Value)
				for _, sub := range o.Options {
					recordThoughtOpt(sub.Value)
				}
			}
		}
		if id == "mode" || cat == "mode" {
			if val != "" {
				c.applyModeUpdate(val)
			}
		}
		if id == "agent" || cat == "agent" {
			if c.agentConfigID == "" && id != "" {
				c.agentConfigID = id
			}
			if val != "" {
				c.appliedAgent = val
			}
		}
		if id != "" && val != "" {
			if c.appliedOptions == nil {
				c.appliedOptions = make(map[string]string)
			}
			c.appliedOptions[id] = val
		}
	}
	if descs, tID := extractACPOptionDescriptors(opts); len(descs) > 0 {
		c.optionDescriptors = descs
		if tID != "" {
			c.thoughtConfigID = tID
		}
		if c.onOptionDescriptors != nil {
			c.onOptionDescriptors(descs)
		}
	}
	if thoughtVal != "" {
		c.appliedThoughtLevel = thoughtVal
	}
	if modelVal != "" || thoughtVal != "" {
		effectiveThought := thoughtVal
		if effectiveThought == "" && modelVal != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.appliedModel)), strings.ToLower(modelVal)+"-") {
			effectiveThought = c.appliedThoughtLevel
		}
		if resolved := resolveACPConfigModel(c.appliedModel, modelVal, effectiveThought, c.availableModels); resolved != "" {
			c.appliedModel = resolved
		}
	}
}
func (c *acpClient) applySessionInfo(title string) {
	if title = strings.TrimSpace(title); title != "" {
		c.sessionTitle = title
	}
}
func (c *acpClient) call(ctx context.Context, method string, params any, onMsg func(rpcMessage)) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	if err := sendRPCRequest(c.lineProc, id, method, params); err != nil {
		return nil, err
	}
	wantID := fmt.Sprintf("%d", id)
	for {
		select {
		case <-ctx.Done():
			c.cancelAllPerms()
			if method == "session/prompt" && c.sessionID != "" && c.alive() {
				sendACPCancel(c.lineProc, c.sessionID)
				drainCancelAck(c.lines, wantID, 150*time.Millisecond)
			}
			return nil, ctx.Err()
		case line, ok := <-c.lines:
			if !ok {
				c.cancelAllPerms()
				return nil, fmt.Errorf("%s process exited: %s", c.logPrefix, c.exitDetail())
			}
			if method == "initialize" && c.onInitLine != nil {
				if err := c.onInitLine(line); err != nil {
					return nil, err
				}
			}
			var msg rpcMessage
			if json.Unmarshal(line, &msg) != nil {
				continue
			}
			if msg.isRequest() {
				c.activeReqs.Add(1)
				go func(m rpcMessage) {
					defer c.activeReqs.Add(-1)
					c.handleServerRequest(m)
				}(msg)
				continue
			}
			if msg.Method != "" {
				if onMsg != nil {
					onMsg(msg)
				}
				continue
			}
			if strings.TrimSpace(string(msg.ID)) == wantID {
				if msg.Error != nil {
					return nil, &acpRPCError{prefix: c.logPrefix, method: method, code: msg.Error.Code, message: msg.Error.Message, data: msg.Error.Data}
				}
				return msg.Result, nil
			}
		}
	}
}
func (c *acpClient) handleServerRequest(msg rpcMessage) {
	rawID := append(json.RawMessage(nil), msg.ID...)
	switch {
	case msg.Method == "session/request_permission":
		_, req, acpOpts := buildACPPermissionRequest(msg.Params)
		resp := c.resolvePermission(strings.TrimSpace(string(rawID)), req)
		sendACPPermissionResult(c.lineProc, rawID, buildACPPermissionOutcome(resp, acpOpts))
	case isACPQuestionMethod(msg.Method):
		_, req, isElicitation := buildACPQuestionRequest(msg.Method, msg.Params)
		resp, err := c.resolveQuestion(strings.TrimSpace(string(rawID)), req)
		sendRPCResult(c.lineProc, rawID, buildACPQuestionResult(resp, err, isElicitation))
	case msg.Method == "fs/read_text_file":
		_, turnOpts := c.turnSnapshot()
		reqKey := "fs:" + strings.TrimSpace(string(rawID))
		resolvePerm := func(req PermissionRequest) PermissionResponse {
			req.ID = reqKey
			return c.resolvePermission(reqKey, req)
		}
		if res, code, errMsg := handleACPFSReadTextFileWithPerm(c.workspace, turnOpts.ReadOnlyPaths, EffectivePermissionMode(turnOpts), msg.Params, resolvePerm); code != 0 {
			sendRPCError(c.lineProc, rawID, code, errMsg)
		} else {
			sendRPCResult(c.lineProc, rawID, res)
		}
	case msg.Method == "fs/write_text_file":
		hasTurn, turnOpts := c.turnSnapshot()
		reqKey := "fs:" + strings.TrimSpace(string(rawID))
		resolvePerm := func(req PermissionRequest) PermissionResponse {
			req.ID = reqKey
			return c.resolvePermission(reqKey, req)
		}
		if res, code, errMsg := handleACPFSWriteTextFileWithPerm(c.workspace, hasTurn, EffectivePermissionMode(turnOpts), msg.Params, resolvePerm); code != 0 {
			sendRPCError(c.lineProc, rawID, code, errMsg)
		} else {
			sendRPCResult(c.lineProc, rawID, res)
		}
	default:
		sendRPCMethodNotSupported(c.lineProc, rawID)
	}
}
func (c *acpClient) initialize(ctx context.Context) error {
	initStart := time.Now()
	timeout := c.effectiveSessionOpenTimeout()
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := c.call(initCtx, "initialize", acpInitializeParams(), nil)
	if err != nil && isACPProtocolVersionMismatchError(err) && ctx.Err() == nil {
		raw, err = c.call(initCtx, "initialize", acpInitializeParamsV1(), nil)
	}
	c.lastHandshakeMs = time.Since(initStart).Milliseconds()
	if err != nil && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return formatACPTimeoutError(c.logPrefix, "initialize", timeout, c.stderrDetail(), err)
	}
	if err != nil {
		return err
	}
	c.agentCaps = parseACPInitializeResult(raw)
	if c.protocolVersion = c.agentCaps.ProtocolVersion; c.protocolVersion <= 0 {
		c.protocolVersion = 1
	}
	return nil
}
func (c *acpClient) openSession(ctx context.Context, workspace string, opts RunOptions, tryResume bool, fallbackPrefix string, onMsg func(rpcMessage)) (acpSessionInfo, error) {
	openStart := time.Now()
	timeout, cwd := c.effectiveSessionOpenTimeout(), workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	mcpServers := acpMCPServersWithExtra(opts, c.extraMCPServers)
	wrapOnMsg := func(msg rpcMessage) {
		if params, ok := parseACPSessionUpdate(msg); ok {
			switch params.Update.SessionUpdate {
			case "current_mode_update":
				c.applyModeUpdate(params.Update.CurrentModeID)
			case "config_option_update":
				c.applyConfigOptions(params.Update.ConfigOptions)
			case "session_info_update":
				c.applySessionInfo(params.Update.Title)
			}
		}
		if onMsg != nil {
			onMsg(msg)
		}
	}
	var (
		res     json.RawMessage
		err     error
		sid     string
		resumed bool
	)
	if tryResume && !opts.Ephemeral && opts.SessionID != "" {
		skipResume := c.agentCaps.SessionResume != nil && !*c.agentCaps.SessionResume
		if skipResume && !c.agentCaps.LoadSession {
			return acpSessionInfo{}, WrapSessionResumeUnavailable(c.logPrefix, opts.SessionID, "method_unsupported", nil)
		}
		if !skipResume {
			resumeCtx, resumeCancel := context.WithTimeout(ctx, timeout)
			res, err = c.call(resumeCtx, "session/resume", map[string]any{"sessionId": opts.SessionID, "cwd": cwd, "mcpServers": mcpServers}, wrapOnMsg)
			resumeCancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					err = formatACPTimeoutError(c.logPrefix, "session/resume", timeout, c.stderrDetail(), err)
				}
				if isACPMethodUnsupported(err) && c.agentCaps.LoadSession {
					res = nil
				} else if fallback, retErr := classifyACPResumeErrorFor(c.logPrefix, opts.SessionID, err); !fallback {
					return acpSessionInfo{}, retErr
				} else {
					res = nil
				}
			} else {
				sid, resumed = opts.SessionID, true
			}
		}
		if res == nil && c.agentCaps.LoadSession {
			loadCtx, loadCancel := context.WithTimeout(ctx, timeout)
			res, err = c.call(loadCtx, "session/load", map[string]any{"sessionId": opts.SessionID, "cwd": cwd, "mcpServers": mcpServers}, wrapOnMsg)
			loadCancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					err = formatACPTimeoutError(c.logPrefix, "session/load", timeout, c.stderrDetail(), err)
				}
				if fallback, retErr := classifyACPResumeErrorFor(c.logPrefix, opts.SessionID, err); !fallback {
					return acpSessionInfo{}, retErr
				}
				res = nil
			} else {
				sid, resumed = opts.SessionID, true
			}
		} else if res == nil {
			return acpSessionInfo{}, WrapSessionResumeUnavailable(c.logPrefix, opts.SessionID, "method_unsupported", err)
		}
	}
	if res == nil {
		newCtx, newCancel := context.WithTimeout(ctx, timeout)
		res, err = c.call(newCtx, "session/new", map[string]any{"cwd": cwd, "mcpServers": mcpServers}, wrapOnMsg)
		newCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return acpSessionInfo{}, formatACPTimeoutError(c.logPrefix, "session/new", timeout, c.stderrDetail(), err)
			}
			return acpSessionInfo{}, err
		}
	}
	var out struct {
		SessionID string `json:"sessionId"`
		Modes     *struct {
			CurrentModeID  string `json:"currentModeId"`
			AvailableModes []struct {
				ID string `json:"id"`
			} `json:"availableModes"`
		} `json:"modes"`
		Models *struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ID      string `json:"id"`
				ModelID string `json:"modelId"`
				Name    string `json:"name"`
			} `json:"availableModels"`
		} `json:"models"`
		ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
	}
	if _ = json.Unmarshal(res, &out); out.SessionID != "" {
		sid = out.SessionID
	}
	if sid == "" {
		sid = fmt.Sprintf("%s-%d", fallbackPrefix, time.Now().UnixNano())
	}
	modes := make(map[string]bool)
	var currentMode string
	if out.Modes != nil {
		currentMode = strings.TrimSpace(out.Modes.CurrentModeID)
		for _, m := range out.Modes.AvailableModes {
			if m.ID != "" {
				modes[m.ID] = true
			}
		}
	}
	var currentModel string
	var availModels map[string]bool
	var availModelNames map[string]string
	var cfgModelVals, cfgThoughtVals map[string]bool
	advertisesModels := false
	if out.Models != nil {
		advertisesModels, currentModel = true, strings.TrimSpace(out.Models.CurrentModelID)
		if len(out.Models.AvailableModels) > 0 {
			availModels = make(map[string]bool, len(out.Models.AvailableModels))
			for _, m := range out.Models.AvailableModels {
				canonical := strings.TrimSpace(m.ModelID)
				if canonical == "" {
					canonical = strings.TrimSpace(m.ID)
				}
				if id := strings.TrimSpace(m.ModelID); id != "" {
					availModels[id] = true
				}
				if id := strings.TrimSpace(m.ID); id != "" {
					availModels[id] = true
				}
				if n := strings.ToLower(strings.TrimSpace(m.Name)); n != "" && canonical != "" {
					if availModelNames == nil {
						availModelNames = make(map[string]string)
					}
					availModelNames[n] = canonical
				}
			}
		}
	} else if c.agentCaps.InitCurrentModel != "" || len(c.agentCaps.InitAvailableModels) > 0 {
		advertisesModels, currentModel = true, c.agentCaps.InitCurrentModel
		if len(c.agentCaps.InitAvailableModels) > 0 {
			availModels = make(map[string]bool, len(c.agentCaps.InitAvailableModels))
			for _, id := range c.agentCaps.InitAvailableModels {
				if id = strings.TrimSpace(id); id != "" {
					availModels[id] = true
				}
			}
		}
	}
	var modelConfigID, agentConfigID, currentAgent, configModelVal, currentThoughtLevel string
	for _, opt := range out.ConfigOptions {
		id, cat, val := strings.TrimSpace(opt.ID), strings.ToLower(strings.TrimSpace(opt.Category)), opt.CurrentValueString()
		if id == "model" || cat == "model" {
			if modelConfigID == "" && id != "" {
				modelConfigID = id
			}
			if val != "" {
				configModelVal = val
			}
			recordModelOpt := func(v, name string) {
				v = strings.TrimSpace(v)
				if v == "" {
					return
				}
				if availModels == nil {
					availModels = make(map[string]bool)
				}
				availModels[v] = true
				if cfgModelVals == nil {
					cfgModelVals = make(map[string]bool)
				}
				cfgModelVals[v] = true
				if n := strings.ToLower(strings.TrimSpace(name)); n != "" {
					if availModelNames == nil {
						availModelNames = make(map[string]string)
					}
					if _, exists := availModelNames[n]; !exists {
						availModelNames[n] = v
					}
				}
			}
			for _, o := range opt.Options {
				recordModelOpt(o.Value, o.Name)
				for _, sub := range o.Options {
					recordModelOpt(sub.Value, sub.Name)
				}
			}
		}
		if id == "thought_level" || cat == "thought_level" {
			if val != "" {
				currentThoughtLevel = val
			}
			recordThoughtOpt := func(v string) {
				if v = strings.TrimSpace(v); v != "" {
					if cfgThoughtVals == nil {
						cfgThoughtVals = make(map[string]bool)
					}
					cfgThoughtVals[v] = true
				}
			}
			for _, o := range opt.Options {
				recordThoughtOpt(o.Value)
				for _, sub := range o.Options {
					recordThoughtOpt(sub.Value)
				}
			}
		}
		if (id == "mode" || cat == "mode") && currentMode == "" && val != "" {
			currentMode = val
		}
		if id == "agent" || cat == "agent" {
			if agentConfigID == "" && id != "" {
				agentConfigID = id
			}
			if currentAgent == "" && val != "" {
				currentAgent = val
			}
		}
	}
	if currentModel == "" && configModelVal != "" {
		currentModel = resolveACPConfigModel("", configModelVal, currentThoughtLevel, availModels)
	}
	c.sessionID, c.availableModes = sid, modes
	if currentMode != "" {
		if c.appliedMode = currentMode; isACPBypassMode(currentMode) {
			c.bypassSession = true
		}
	}
	if currentModel != "" {
		c.appliedModel = currentModel
	}
	if currentThoughtLevel != "" {
		c.appliedThoughtLevel = currentThoughtLevel
	}
	if c.advertisesModels = advertisesModels; len(availModels) > 0 {
		c.availableModels = availModels
	}
	if len(availModelNames) > 0 {
		c.availableModelNames = availModelNames
	}
	if len(cfgModelVals) > 0 {
		c.configModelValues = cfgModelVals
	}
	if len(cfgThoughtVals) > 0 {
		c.configThoughtValues = cfgThoughtVals
	}
	if modelConfigID != "" {
		c.modelConfigID = modelConfigID
	}
	if agentConfigID != "" {
		c.agentConfigID = agentConfigID
	}
	if currentAgent != "" {
		c.appliedAgent = currentAgent
	}
	for _, opt := range out.ConfigOptions {
		if id, val := strings.TrimSpace(opt.ID), opt.CurrentValueString(); id != "" && val != "" {
			if c.appliedOptions == nil {
				c.appliedOptions = make(map[string]string)
			}
			c.appliedOptions[id] = val
		}
	}
	if descs, tID := extractACPOptionDescriptors(out.ConfigOptions); len(descs) > 0 {
		c.optionDescriptors = descs
		if tID != "" {
			c.thoughtConfigID = tID
		}
		if c.onOptionDescriptors != nil {
			c.onOptionDescriptors(descs)
		}
	}
	c.lastSessionOpenMs = time.Since(openStart).Milliseconds()
	return acpSessionInfo{SessionID: sid, Resumed: resumed, AvailableModes: modes, CurrentMode: c.appliedMode, CurrentModel: c.appliedModel, AdvertisesModels: advertisesModels, AvailableModels: c.availableModels, ModelConfigID: c.modelConfigID, AgentConfigID: c.agentConfigID, CurrentAgent: c.appliedAgent}, nil
}
func (c *acpClient) closeSession(ctx context.Context) error {
	if c == nil || c.sessionID == "" || !c.alive() || (c.protocolVersion < 2 && !c.agentCaps.SessionClose) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	closeCtx, cancel := context.WithTimeout(ctx, acpCloseRPCTimeout)
	defer cancel()
	_, err := c.call(closeCtx, "session/close", map[string]any{"sessionId": c.sessionID}, nil)
	return err
}
func (c *acpClient) setMode(ctx context.Context, modeID string) error {
	if modeID == "" || c.appliedMode == modeID {
		return nil
	}
	timeout := c.effectiveControlRPCTimeout()
	mCtx, mCancel := context.WithTimeout(ctx, timeout)
	defer mCancel()
	if _, err := c.call(mCtx, "session/set_mode", map[string]any{"sessionId": c.sessionID, "modeId": modeID}, nil); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_mode", timeout, c.stderrDetail(), err)
		}
		return err
	}
	if c.appliedMode = modeID; isACPBypassMode(modeID) {
		c.bypassSession = true
	}
	return nil
}
func parseACPBoolConfigValue(val string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "on", "yes":
		return true, true
	case "false", "0", "off", "no":
		return false, true
	default:
		return false, false
	}
}
func (c *acpClient) isBooleanConfigOption(configID string) bool {
	for _, d := range c.optionDescriptors {
		if d.ID == configID && d.Kind == ModelOptionKindBoolean {
			return true
		}
	}
	return false
}
func (c *acpClient) setConfigOption(ctx context.Context, configID, value string) error {
	configID, value = strings.TrimSpace(configID), strings.TrimSpace(value)
	if configID == "" || value == "" {
		return nil
	}
	params := map[string]any{"sessionId": c.sessionID, "configId": configID, "value": value}
	appliedVal := value
	if c.isBooleanConfigOption(configID) {
		if b, ok := parseACPBoolConfigValue(value); ok {
			params["type"] = "boolean"
			params["value"] = b
			if b {
				appliedVal = "true"
			} else {
				appliedVal = "false"
			}
		}
	}
	timeout := c.effectiveControlRPCTimeout()
	cCtx, cCancel := context.WithTimeout(ctx, timeout)
	defer cCancel()
	if _, err := c.call(cCtx, "session/set_config_option", params, nil); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_config_option", timeout, c.stderrDetail(), err)
		}
		return err
	}
	if c.appliedOptions == nil {
		c.appliedOptions = make(map[string]string)
	}
	c.appliedOptions[configID] = appliedVal
	return nil
}
func extractACPOptionDescriptors(opts []acpConfigOptionEntry) ([]ModelOptionDescriptor, string) {
	if len(opts) == 0 {
		return nil, ""
	}
	var out []ModelOptionDescriptor
	thoughtID := ""
	for _, opt := range opts {
		id := strings.TrimSpace(opt.ID)
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		idLow := strings.ToLower(id)
		if id == "" || idLow == "model" || cat == "model" || idLow == "mode" || cat == "mode" || idLow == "agent" || cat == "agent" {
			continue
		}
		isThinking := IsThinkingOptionID(id) || IsThinkingOptionID(cat)
		if isThinking && thoughtID == "" {
			thoughtID = id
		}
		if strings.EqualFold(strings.TrimSpace(opt.Type), "boolean") {
			label := strings.TrimSpace(opt.Name)
			if label == "" && isThinking {
				label = "Thinking level"
			}
			out = append(out, ModelOptionDescriptor{
				ID:           id,
				Kind:         ModelOptionKindBoolean,
				Label:        label,
				DefaultValue: opt.CurrentValueString(),
			})
			continue
		}
		seen := make(map[string]bool)
		var choices []OptionChoice
		addChoice := func(val, label string) {
			val = strings.TrimSpace(val)
			if val == "" || seen[val] {
				return
			}
			seen[val] = true
			choices = append(choices, OptionChoice{Value: val, Label: strings.TrimSpace(label)})
		}
		for _, o := range opt.Options {
			addChoice(o.Value, o.Name)
			for _, sub := range o.Options {
				addChoice(sub.Value, sub.Name)
			}
		}
		if len(choices) == 0 {
			continue
		}
		if isThinking {
			choices = SortThinkingChoices(choices)
		}
		label := strings.TrimSpace(opt.Name)
		if label == "" && isThinking {
			label = "Thinking level"
		}
		out = append(out, ModelOptionDescriptor{
			ID:      id,
			Kind:    ModelOptionKindSelect,
			Label:   label,
			Options: choices,
		})
	}
	return out, thoughtID
}
func (c *acpClient) setModelOptionsBestEffort(ctx context.Context, opts map[string]string) error {
	if len(opts) == 0 {
		return nil
	}
	advertised := make(map[string]bool, len(c.optionDescriptors))
	for _, d := range c.optionDescriptors {
		advertised[d.ID] = true
	}
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := opts[k]
		key, val := strings.TrimSpace(k), strings.TrimSpace(v)
		if key == "" || val == "" {
			continue
		}
		targetID := ""
		if advertised[key] {
			targetID = key
		} else if IsThinkingOptionID(key) && c.thoughtConfigID != "" {
			targetID = c.thoughtConfigID
		}
		if targetID == "" {
			continue
		}
		compareVal := val
		if c.isBooleanConfigOption(targetID) {
			if b, ok := parseACPBoolConfigValue(val); ok {
				if b {
					compareVal = "true"
				} else {
					compareVal = "false"
				}
			}
		}
		if strings.EqualFold(c.appliedOptions[targetID], compareVal) {
			continue
		}
		if err := c.setConfigOption(ctx, targetID, val); err != nil {
			if ctx.Err() != nil || !c.alive() {
				return err
			}
			if !isACPMethodUnsupported(err) {
				return fmt.Errorf("set option %s=%q: %w", targetID, val, err)
			}
			log.Printf("[%s] session/set_config_option(%s=%q) unsupported (%v); continuing", c.logPrefix, targetID, val, err)
		}
	}
	return nil
}
func (c *acpClient) runPrompt(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator) (acpPromptResult, error) {
	return c.runPromptWithSteer(ctx, promptBlocks, acc, nil, MediaCapabilities{})
}
func (c *acpClient) runPromptWithSteer(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator, steerCh <-chan SteerRequest, caps MediaCapabilities) (acpPromptResult, error) {
	isV2, id, promptParams := c.protocolVersion >= 2, c.nextID.Add(1), map[string]any{"sessionId": c.sessionID, "prompt": promptBlocks}
	if isV2 {
		promptParams["idempotencyKey"] = newUUID()
	}
	if err := sendRPCRequest(c.lineProc, id, "session/prompt", promptParams); err != nil {
		return acpPromptResult{}, err
	}
	firstID := fmt.Sprintf("%d", id)
	pending, latestID := map[string]bool{firstID: true}, firstID
	var combined acpPromptResult
	var (
		settleTimer *time.Timer
		settleCh    <-chan time.Time
	)
	stopSettle := func() {
		if settleTimer != nil {
			if !settleTimer.Stop() {
				select {
				case <-settleTimer.C:
				default:
				}
			}
			settleTimer, settleCh = nil, nil
		}
	}
	defer stopSettle()
	refreshSettle := func() {
		if canSettle := (!isV2 && len(pending) == 1) || (isV2 && len(pending) == 0 && (acc == nil || !acc.v2Settled)); acpSilentSettleGrace <= 0 || !canSettle || c.activeReqs.Load() > 0 || !acc.isSettledSilentReply() {
			stopSettle()
			return
		}
		if settleTimer == nil {
			settleTimer = time.NewTimer(acpSilentSettleGrace)
			settleCh = settleTimer.C
		} else {
			if !settleTimer.Stop() {
				select {
				case <-settleTimer.C:
				default:
				}
			}
			settleTimer.Reset(acpSilentSettleGrace)
			settleCh = settleTimer.C
		}
	}
	turnDone := func() bool {
		if len(pending) > 0 {
			return false
		}
		if !isV2 {
			return true
		}
		return acc != nil && acc.v2Settled
	}
	for !turnDone() {
		select {
		case <-ctx.Done():
			c.cancelAllPerms()
			var cancelOut acpPromptResult
			if c.sessionID != "" && c.alive() {
				if sendACPCancel(c.lineProc, c.sessionID) == nil && drainCancelAcks(c.lines, pending, acpCancelAckTimeout) && c.alive() {
					cancelOut.StopReason = "cancelled"
				}
			}
			return cancelOut, ctx.Err()
		case <-settleCh:
			settleTimer = nil
			settleCh = nil
			if canSettle := (!isV2 && len(pending) == 1) || (isV2 && len(pending) == 0 && (acc == nil || !acc.v2Settled)); canSettle && c.activeReqs.Load() == 0 && acc.isSettledSilentReply() {
				c.cancelAllPerms()
				if c.sessionID != "" && c.alive() {
					sendACPCancel(c.lineProc, c.sessionID)
					drainCancelAcks(c.lines, pending, 150*time.Millisecond)
				}
				combined.StopReason = acpStopReasonSilentSettle
				return combined, nil
			}
			refreshSettle()
		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			if c.sessionID == "" || !c.alive() {
				if req.ResultCh != nil {
					select {
					case req.ResultCh <- ErrSteerTurnInactive:
					default:
					}
				}
				continue
			}
			steerBlocks := acpPromptBlocksWithAgentCaps(RunOptions{Prompt: req.Prompt, Attachments: req.Attachments}, caps, c.agentCaps)
			steerID := c.nextID.Add(1)
			steerParams := map[string]any{"sessionId": c.sessionID, "prompt": steerBlocks}
			if isV2 {
				steerParams["idempotencyKey"] = newUUID()
			}
			sendErr := sendRPCRequest(c.lineProc, steerID, "session/prompt", steerParams)
			if sendErr == nil {
				sidStr := fmt.Sprintf("%d", steerID)
				pending[sidStr] = true
				if latestID = sidStr; acc != nil {
					acc.markBoundary()
					acc.beginSteerWait()
					if isV2 {
						acc.v2Settled = false
					}
				}
				stopSettle()
			}
			if req.ResultCh != nil {
				select {
				case req.ResultCh <- sendErr:
				default:
				}
			}
		case line, ok := <-c.lines:
			if !ok {
				c.cancelAllPerms()
				return acpPromptResult{}, fmt.Errorf("%s process exited: %s", c.logPrefix, c.exitDetail())
			}
			if acc != nil {
				if kind, isThought, msgID, chunk, fastOK := decodeACPStreamDelta(line); fastOK {
					acc.applyFastChunk(kind, isThought, msgID, chunk)
					refreshSettle()
					continue
				}
			}
			var msg rpcMessage
			if json.Unmarshal(line, &msg) != nil {
				continue
			}
			if msg.isRequest() {
				stopSettle()
				c.activeReqs.Add(1)
				go func(m rpcMessage) {
					defer c.activeReqs.Add(-1)
					c.handleServerRequest(m)
				}(msg)
				continue
			}
			if msg.Method != "" {
				if acc != nil {
					acc.handleNotification(msg)
				}
				refreshSettle()
				continue
			}
			respID := strings.TrimSpace(string(msg.ID))
			if !pending[respID] {
				continue
			}
			delete(pending, respID)
			if msg.Error != nil {
				stopSettle()
				if respID == latestID || len(pending) == 0 {
					return acpPromptResult{}, &acpRPCError{prefix: c.logPrefix, method: "session/prompt", code: msg.Error.Code, message: msg.Error.Message, data: msg.Error.Data}
				}
				if acc != nil {
					acc.steerTracker.markPriorPromptCompleted()
				}
				continue
			}
			pr := parseACPPromptResult(msg.Result)
			combined.Usage = mergeACPUsage(combined.Usage, pr.Usage)
			if combined.Cost = mergeACPCost(combined.Cost, pr.Cost); !isV2 {
				stopSettle()
				if respID == latestID || len(pending) == 0 {
					combined.StopReason = pr.StopReason
				} else if acc != nil {
					acc.steerTracker.markPriorPromptCompleted()
				}
			} else {
				refreshSettle()
			}
		}
	}
	if isV2 && acc != nil {
		if acc.v2Err != nil {
			return acpPromptResult{}, &acpRPCError{prefix: c.logPrefix, method: "session/prompt", code: acc.v2Err.Code, message: acc.v2Err.Message, data: acc.v2Err.Data}
		}
		if combined.StopReason == "" {
			if acc.v2StopReason != "" {
				combined.StopReason = acc.v2StopReason
			} else {
				combined.StopReason = "end_turn"
			}
		}
	}
	return combined, nil
}
