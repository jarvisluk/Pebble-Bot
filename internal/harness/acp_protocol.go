package harness

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bot-hub/internal/config"
)

const (
	acpControlRPCTimeout      = 30 * time.Second
	acpSessionOpenTimeout     = 60 * time.Second
	acpCloseRPCTimeout        = 3 * time.Second
	acpMaxInlineAudioSize     = 10 << 20
	acpMaxFSReadBytes         = 4 << 20
	acpStopReasonSilentSettle = "silent_settle_fallback"
)

var (
	acpSilentSettleGrace = 30 * time.Second
	acpSecretRedactRE    = regexp.MustCompile(`(?i)(bearer\s+[A-Za-z0-9._~+/=-]+|(?:api[_-]?key|token|secret|password|authorization)\s*[:=]\s*[^\s,;'"}\]]+)`)
)

func formatACPTimeoutError(prefix, method string, timeout time.Duration, stderr string, err error) error {
	if prefix == "" {
		prefix = "acp"
	}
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
	prefix  string
	method  string
	code    int
	message string
}

func (e *acpRPCError) Error() string {
	if e.prefix != "" && e.method != "" {
		return fmt.Sprintf("%s %s error (%d): %s", e.prefix, e.method, e.code, e.message)
	}
	if e.message != "" {
		return e.message
	}
	return fmt.Sprintf("acp rpc error (%d)", e.code)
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
	for _, pat := range []string{
		"method not found",
		"method not supported",
		"unknown method",
		"unsupported method",
		"not implemented",
		"resume not supported",
		"resume is not supported",
		"resume unsupported",
		"does not support resume",
		"does not support session/resume",
		"session/resume is not supported",
		"session/resume not supported",
		"session/resume unsupported",
		"load not supported",
		"load is not supported",
		"load unsupported",
		"does not support load",
		"does not support session/load",
		"session/load is not supported",
		"session/load not supported",
		"session/load unsupported",
	} {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

func classifyACPResumeError(sessionID string, err error) (fallbackToNew bool, retErr error) {
	if err == nil {
		return false, nil
	}
	if isACPMethodUnsupported(err) {
		return true, nil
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
	return false, fmt.Errorf("failed to resume session %q: %w", sessionID, err)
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
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (m rpcMessage) isRequest() bool {
	return m.Method != "" && len(m.ID) > 0 && strings.TrimSpace(string(m.ID)) != "null"
}

func sendRPCRequest(p *lineProc, id any, method string, params any) error {
	return p.send(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
}

func sendRPCResult(p *lineProc, rawID json.RawMessage, result any) {
	if !p.alive() {
		return
	}
	_ = p.send(map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"result":  result,
	})
}

func sendRPCError(p *lineProc, rawID json.RawMessage, code int, message string) {
	if !p.alive() {
		return
	}
	_ = p.send(map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}

func sendRPCMethodNotSupported(p *lineProc, rawID json.RawMessage) {
	sendRPCError(p, rawID, -32601, "method not supported")
}

func sendACPCancel(p *lineProc, sessionID string) {
	if sessionID == "" || !p.alive() {
		return
	}
	_ = p.send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/cancel",
		"params":  map[string]any{"sessionId": sessionID},
	})
}

func sendACPPermissionResult(p *lineProc, rawID json.RawMessage, outcome map[string]any) {
	sendRPCResult(p, rawID, map[string]any{"outcome": outcome})
}

func acpInitializeParams() map[string]any {
	return map[string]any{
		"protocolVersion": 2,
		"info": map[string]any{
			"name":    config.MCPServerName,
			"title":   "Pebble",
			"version": "1.0.0",
		},
		"capabilities":       map[string]any{},
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    config.MCPServerName,
			"version": "1.0.0",
		},
	}
}

func acpInitializeParamsV1() map[string]any {
	return map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    config.MCPServerName,
			"version": "1.0.0",
		},
	}
}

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
	for _, pat := range []string{
		"protocolversion",
		"protocol version",
		"unsupported version",
		"unsupported protocol",
		"unknown field",
	} {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

type acpAgentCapabilities struct {
	ProtocolVersion int
	LoadSession     bool
	PromptImage     *bool
	PromptAudio     bool
	EmbeddedContext bool
	SessionResume   *bool
	SessionClose    bool
}

func parseACPCapabilityFlag(raw json.RawMessage) (present bool, enabled bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return false, false
	}
	if trimmed == "null" {
		return true, false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return true, b
	}
	if strings.HasPrefix(trimmed, "{") {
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
	}
	if json.Unmarshal(raw, &res) != nil {
		return acpAgentCapabilities{ProtocolVersion: 1}
	}
	ver := res.ProtocolVersion
	if ver <= 0 {
		ver = 1
	}
	caps := acpAgentCapabilities{
		ProtocolVersion: ver,
	}
	if ac := res.AgentCapabilities; ac != nil {
		caps.LoadSession = ac.LoadSession
		if ac.PromptCapabilities != nil {
			caps.PromptImage = ac.PromptCapabilities.Image
			caps.PromptAudio = ac.PromptCapabilities.Audio
			caps.EmbeddedContext = ac.PromptCapabilities.EmbeddedContext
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
		// ACP v2 baseline session methods include session/resume and session/close.
		t := true
		caps.SessionResume = &t
		caps.SessionClose = true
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
	return caps
}

func acpPermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{
		Modes: []string{
			config.PermissionModeAuto,
			config.PermissionModeAsk,
			config.PermissionModePlan,
		},
		InteractiveApproval: true,
		SupportsAllowAlways: true,
	}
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
	return []any{map[string]any{
		"name":    config.MCPServerName,
		"command": opts.MCPCommand[0],
		"args":    opts.MCPCommand[1:],
		"env":     env,
	}}
}

func acpPromptBlocks(opts RunOptions, includeImages bool) []map[string]any {
	caps := MediaCapabilities{ImageDelivery: ImageDeliveryNone}
	if includeImages {
		caps = MediaCapabilities{
			ImageDelivery:       ImageDeliveryInlineBase64,
			MaxInlineImageBytes: defaultMaxInlineImageBytes,
			MaxImageDimension:   defaultMaxImageDimension,
			MaxImagesPerTurn:    defaultMaxImagesPerTurn,
		}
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
	allowImage := caps.ImageDelivery == ImageDeliveryInlineBase64 && (agentCaps.PromptImage == nil || *agentCaps.PromptImage)
	if allowImage {
		for _, img := range readImageAttachmentsWithCaps(opts.Attachments, caps) {
			blocks = append(blocks, map[string]any{
				"type":     "image",
				"data":     img.DataB64,
				"mimeType": img.MimeType,
			})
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
			if mime == "" {
				mime = "audio/mpeg"
			}
			blocks = append(blocks, map[string]any{
				"type":     "audio",
				"data":     base64.StdEncoding.EncodeToString(raw),
				"mimeType": mime,
			})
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
			link := map[string]any{
				"type": "resource_link",
				"uri":  (&url.URL{Scheme: "file", Path: filepath.ToSlash(filePath)}).String(),
				"name": name,
			}
			if mt := strings.TrimSpace(att.MimeType); mt != "" {
				link["mimeType"] = mt
			}
			blocks = append(blocks, link)
		}
	}
	blocks = append(blocks, map[string]any{
		"type": "text",
		"text": AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps),
	})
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
	s.hasTurn = true
	s.turnCtx = ctx
	s.turnOpts = opts
	s.turnMu.Unlock()
}

func (s *acpTurnState) clearTurn() {
	s.turnMu.Lock()
	s.hasTurn = false
	s.turnCtx = nil
	s.turnOpts = RunOptions{}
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
		return PermissionResponse{
			Decision: "reject",
			Reason:   "no active turn",
		}
	}
	turnCtx := s.turnCtx
	turnOpts := s.turnOpts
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
	turnCtx := s.turnCtx
	onQuestion := s.turnOpts.OnQuestion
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
			val := strings.TrimSpace(o.Value)
			lbl := strings.TrimSpace(o.Label)
			if val == "" {
				val = lbl
			}
			if lbl == "" {
				lbl = val
			}
			if val != "" {
				opts = append(opts, QuestionOption{
					Value:       val,
					Label:       lbl,
					Description: strings.TrimSpace(o.Description),
				})
			}
		}
		if fType == "" {
			if len(opts) > 0 {
				fType = "select"
			} else {
				fType = "text"
			}
		}
		fields = append(fields, QuestionField{
			Key:         key,
			Title:       fTitle,
			Description: strings.TrimSpace(f.Description),
			Type:        fType,
			Required:    f.Required,
			Placeholder: strings.TrimSpace(f.Placeholder),
			Default:     f.Default,
			Options:     opts,
			Custom:      f.Custom,
		})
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
			if fTitle == "" {
				fTitle = k
			}
			fields = append(fields, QuestionField{
				Key:         k,
				Title:       fTitle,
				Description: strings.TrimSpace(prop.Description),
				Type:        fType,
				Required:    reqSet[k],
				Default:     prop.Default,
				Options:     opts,
			})
		}
	}

	if len(fields) == 0 {
		fields = []QuestionField{{
			Key:      "answer",
			Title:    title,
			Type:     "text",
			Required: true,
		}}
	}

	return params.SessionID, QuestionRequest{
		ID:     strings.TrimSpace(params.ID),
		Title:  title,
		Fields: fields,
	}, isElicitation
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
		return map[string]any{
			"action":  "accept",
			"content": answers,
		}
	}
	return map[string]any{
		"outcome": "answered",
		"answers": answers,
	}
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
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func isPathWithinBase(targetPath, baseDir string) bool {
	baseDir = strings.TrimSpace(baseDir)
	if baseDir == "" {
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
	if !allowed {
		return nil, -32602, "path outside allowed workspace"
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
	content := string(data)
	if params.Line > 0 || params.Limit > 0 {
		lines := strings.Split(content, "\n")
		start := 0
		if params.Line > 1 {
			start = params.Line - 1
		}
		if start >= len(lines) {
			content = ""
		} else {
			end := len(lines)
			if params.Limit > 0 && start+params.Limit < end {
				end = start + params.Limit
			}
			content = strings.Join(lines[start:end], "\n")
		}
	}
	return map[string]any{"content": content}, 0, ""
}

func handleACPFSWriteTextFile(workspace string, hasTurn bool, permMode string, raw json.RawMessage) (map[string]any, int, string) {
	if !hasTurn {
		return nil, -32000, "no active turn"
	}
	if permMode == config.PermissionModePlan {
		return nil, -32000, "file writes are not allowed in plan mode"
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
	if !isPathWithinBase(target, workspace) {
		return nil, -32602, "path outside allowed workspace"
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
		callID = params.ToolCall.ToolCallID
		toolName = strings.TrimSpace(params.ToolCall.Name)
		if toolName == "" {
			toolName = strings.TrimSpace(params.ToolCall.ToolName)
		}
		title = strings.TrimSpace(params.ToolCall.Title)
		if toolName == "" {
			toolName = title
		}
		rawKind = params.ToolCall.Kind
		if len(params.ToolCall.RawInput) > 0 {
			rawInput = params.ToolCall.RawInput
		} else if len(params.ToolCall.Args) > 0 {
			rawInput = params.ToolCall.Args
		}
	}
	if toolName == "" {
		toolName = "tool"
	}

	kind := NormalizeToolKind(rawKind, toolName)
	sumTitle, summary := SummarizeToolCall(toolName, rawInput)
	if title == "" {
		title = sumTitle
	}
	if summary == "" && title != "" && title != toolName {
		summary = title
	}

	var opts []PermissionOption
	hasAllowOnce := false
	hasAllowAlways := false
	hasReject := false
	for _, o := range params.Options {
		switch o.Kind {
		case "allow_once":
			hasAllowOnce = true
			lbl := strings.TrimSpace(o.Name)
			if lbl == "" {
				lbl = "Allow once"
			}
			opts = append(opts, PermissionOption{ID: o.OptionID, Kind: "allow_once", Label: lbl})
		case "allow_always":
			hasAllowAlways = true
			lbl := strings.TrimSpace(o.Name)
			if lbl == "" {
				lbl = "Allow for session"
			}
			opts = append(opts, PermissionOption{ID: o.OptionID, Kind: "allow_always", Label: lbl})
		case "reject_once", "reject_always":
			hasReject = true
			lbl := strings.TrimSpace(o.Name)
			if lbl == "" {
				lbl = "Deny"
			}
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

	return params.SessionID, PermissionRequest{
		ID:       callID,
		ToolName: toolName,
		Kind:     kind,
		Title:    title,
		Summary:  summary,
		RawInput: rawInput,
		Options:  opts,
	}, params.Options
}

func buildACPPermissionOutcome(resp PermissionResponse, options []acpPermissionOption) map[string]any {
	if resp.Decision == "cancelled" {
		return map[string]any{"outcome": "cancelled"}
	}

	if resp.OptionID != "" && resp.OptionID != "session_allow" {
		for _, opt := range options {
			if opt.OptionID == resp.OptionID {
				return map[string]any{
					"outcome":  "selected",
					"optionId": opt.OptionID,
				}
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
		selected = findByKinds("allow_always", "allow_once")
		if selected == "" && len(options) > 0 {
			selected = options[0].OptionID
		}
	case "allow_once":
		selected = findByKinds("allow_once", "allow_always")
		if selected == "" && len(options) > 0 {
			selected = options[0].OptionID
		}
	default:
		selected = findByKinds("reject_once", "reject_always")
	}
	if selected == "" {
		return map[string]any{"outcome": "cancelled"}
	}
	return map[string]any{
		"outcome":  "selected",
		"optionId": selected,
	}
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
		list = append(list, SlashCommand{
			Name:         c.Name,
			Description:  c.Description,
			ArgumentHint: hint,
			Source:       "harness",
		})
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
	cur := strings.TrimSpace(c.Currency)
	if cur != "" && !strings.EqualFold(cur, "USD") {
		return 0
	}
	return c.Amount
}

type acpConfigOptionEntry struct {
	ID           string `json:"id"`
	Category     string `json:"category"`
	CurrentValue string `json:"currentValue"`
	Options      []struct {
		Value   string `json:"value"`
		Options []struct {
			Value string `json:"value"`
		} `json:"options"`
	} `json:"options"`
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
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "failed", "error", "cancelled", "canceled", "done":
		return true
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

func (u acpSessionUpdate) toolDisplayName() string {
	for _, raw := range []string{u.Title, u.ToolName, u.Kind} {
		if fields := strings.Fields(raw); len(fields) > 0 {
			return strings.Join(fields, " ")
		}
	}
	return ""
}

func buildACPPlanProgress(entries []acpPlanEntry) (PlanProgress, bool) {
	if len(entries) == 0 {
		return PlanProgress{}, false
	}
	done := 0
	current := ""
	firstPending := ""
	for _, e := range entries {
		st := strings.ToLower(strings.TrimSpace(e.Status))
		label := strings.TrimSpace(e.Content)
		switch st {
		case "completed", "done":
			done++
		case "in_progress", "inprogress", "active":
			if current == "" && label != "" {
				current = label
			}
		default:
			if firstPending == "" && label != "" {
				firstPending = label
			}
		}
	}
	if current == "" {
		current = firstPending
	}
	if current == "" {
		current = strings.TrimSpace(entries[len(entries)-1].Content)
	}
	return PlanProgress{
		Done:    done,
		Total:   len(entries),
		Current: current,
	}, true
}

func extractACPChunkText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var single struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &single) == nil && single.Text != "" {
		if single.Type == "" || single.Type == "text" {
			return single.Text
		}
		return ""
	}
	var list []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &list) == nil {
		var sb strings.Builder
		for _, item := range list {
			if item.Text != "" && (item.Type == "" || item.Type == "text") {
				sb.WriteString(item.Text)
			}
		}
		return sb.String()
	}
	return ""
}

type acpUsageTracker struct {
	firstContextUsed  int
	contextUsed       int
	contextSize       int
	costUSD           float64
	prevTurnUsage     *acpUsagePayload
	firstStep         *StepUsage
	lastStep          *StepUsage
	steps             int
	sawInputInclCache bool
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
	if acpInputIncludesCache(tu.TotalTokens, tu.InputTokens, tu.OutputTokens, tu.CachedReadTokens, cacheWrite, tu.ThoughtTokens) {
		t.sawInputInclCache = true
	}

	dIn := tu.InputTokens
	dOut := tu.OutputTokens
	dRead := tu.CachedReadTokens
	dWrite := cacheWrite
	if prev := t.prevTurnUsage; prev != nil {
		prevWrite := prev.CachedWriteTokens
		if prevWrite == 0 && prev.CacheCreationTokens > 0 {
			prevWrite = prev.CacheCreationTokens
		}
		if tu.InputTokens >= prev.InputTokens &&
			tu.OutputTokens >= prev.OutputTokens &&
			tu.CachedReadTokens >= prev.CachedReadTokens &&
			cacheWrite >= prevWrite {
			dIn = tu.InputTokens - prev.InputTokens
			dOut = tu.OutputTokens - prev.OutputTokens
			dRead = tu.CachedReadTokens - prev.CachedReadTokens
			dWrite = cacheWrite - prevWrite
		}
	}
	cp := *tu
	t.prevTurnUsage = &cp
	if dIn <= 0 && dRead <= 0 && dWrite <= 0 {
		return
	}
	step := StepUsage{
		InputTokens:      dIn,
		OutputTokens:     dOut,
		CacheReadTokens:  dRead,
		CacheWriteTokens: dWrite,
	}
	if t.firstStep == nil {
		first := step
		t.firstStep = &first
	}
	last := step
	t.lastStep = &last
	t.steps++
}

func (t *acpUsageTracker) toUsage(r acpPromptResult, sawTools bool) Usage {
	usage := r.toUsage(t.contextUsed, t.contextSize, sawTools)
	if usage.CostUSD == 0 && t.costUSD > 0 {
		usage.CostUSD = t.costUSD
	}
	if t.firstContextUsed > 0 {
		usage.FirstContextUsedTokens = t.firstContextUsed
	}
	if r.Usage == nil && t.prevTurnUsage != nil {
		usage.InputTokens = t.prevTurnUsage.InputTokens
		usage.OutputTokens = t.prevTurnUsage.OutputTokens
		usage.CacheReadTokens = t.prevTurnUsage.CachedReadTokens
		usage.CacheWriteTokens = t.prevTurnUsage.CachedWriteTokens
		if usage.CacheWriteTokens == 0 && t.prevTurnUsage.CacheCreationTokens > 0 {
			usage.CacheWriteTokens = t.prevTurnUsage.CacheCreationTokens
		}
		if usage.CostUSD == 0 {
			usage.CostUSD = t.prevTurnUsage.effectiveCostUSD()
		}
		usage.InputIncludesCache = acpInputIncludesCache(
			t.prevTurnUsage.TotalTokens,
			usage.InputTokens,
			usage.OutputTokens,
			usage.CacheReadTokens,
			usage.CacheWriteTokens,
			t.prevTurnUsage.ThoughtTokens,
		)
	}
	if !usage.InputIncludesCache && t.sawInputInclCache &&
		(r.Usage == nil || r.Usage.TotalTokens <= 0 || (usage.CacheReadTokens == 0 && usage.CacheWriteTokens == 0)) {
		usage.InputIncludesCache = true
	}
	if t.firstStep != nil {
		first := *t.firstStep
		usage.FirstStep = &first
		last := *t.lastStep
		usage.LastStep = &last
		usage.Steps = t.steps
		usage.AggregatedOnly = false
	}
	return usage
}

type acpTurnAccumulator struct {
	opts            RunOptions
	onCommands      func([]SlashCommand)
	onModeChange    func(modeID string)
	onConfigOptions func(opts []acpConfigOptionEntry)
	onSessionInfo   func(title string)
	textTracker     stepTextTracker
	tools           []string
	seenToolIDs     map[string]bool
	openTools       map[string]string
	lastUpdateKind  string
	lastEventAt     time.Time
	eventCount      int
	usage           acpUsageTracker
	v2State         string
	v2SawActive     bool
	v2Settled       bool
	v2StopReason    string
	v2Err           *rpcError
}

func (a *acpTurnAccumulator) handleNotification(msg rpcMessage) {
	params, ok := parseACPSessionUpdate(msg)
	if !ok {
		return
	}
	a.applyUpdate(params.Update)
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
		if chunk := extractACPChunkText(u.Content); chunk != "" {
			if a.textTracker.appendChunk(u.MessageID, chunk) && a.opts.OnTextBreak != nil {
				a.opts.OnTextBreak()
			}
			if a.opts.OnText != nil {
				a.opts.OnText(chunk)
			}
		}
	case "agent_thought_chunk", "agent_thought":
		if chunk := extractACPChunkText(u.Content); chunk != "" {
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
		if u.ToolCallID != "" {
			if isACPTerminalToolStatus(u.Status) {
				delete(a.openTools, u.ToolCallID)
			} else if u.SessionUpdate == "tool_call" || u.Status != "" {
				if a.openTools == nil {
					a.openTools = make(map[string]string)
				}
				label := toolName
				if label == "" {
					label = u.ToolCallID
				}
				a.openTools[u.ToolCallID] = label
			}
		}
		if toolName != "" {
			if u.ToolCallID != "" {
				if a.seenToolIDs == nil {
					a.seenToolIDs = make(map[string]bool)
				}
				if a.seenToolIDs[u.ToolCallID] {
					return
				}
				a.seenToolIDs[u.ToolCallID] = true
			}
			a.textTracker.markBoundary()
			a.tools = append(a.tools, toolName)
			if a.opts.OnToolUse != nil {
				a.opts.OnToolUse(toolName)
			}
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
	if lastKind == "" {
		lastKind = "none"
	}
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
	return fmt.Sprintf("events=%d lastUpdate=%s lastEventAge=%s openTools=[%s] tools=%d textBytes=%d textTail=%q",
		a.eventCount, lastKind, ageStr, a.openToolSummary(), len(a.tools), len(txt), tail)
}

func redactACPLogText(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = acpSecretRedactRE.ReplaceAllString(s, "[REDACTED]")
	if maxBytes > 0 && len(s) > maxBytes {
		s = "..." + s[len(s)-maxBytes:]
	}
	return s
}

func logACPPromptDiagnostic(prefix, reason, botID, sessionID string, started time.Time, acc *acpTurnAccumulator, stderrDetail, extraLogTail string) {
	if prefix == "" {
		prefix = "acp"
	}
	now := time.Now()
	elapsed := now.Sub(started).Round(time.Millisecond)
	diag := acc.diagnosticSummary(now)
	stderr := redactACPLogText(strings.Join(strings.Fields(stderrDetail), " "), 400)
	extra := redactACPLogText(extraLogTail, 1500)
	switch {
	case stderr != "" && extra != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s stderr=%q agyLogTail=%q",
			prefix, reason, botID, sessionID, elapsed, diag, stderr, extra)
	case stderr != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s stderr=%q",
			prefix, reason, botID, sessionID, elapsed, diag, stderr)
	case extra != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s agyLogTail=%q",
			prefix, reason, botID, sessionID, elapsed, diag, extra)
	default:
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s",
			prefix, reason, botID, sessionID, elapsed, diag)
	}
}

func (a *acpTurnAccumulator) markBoundary() {
	a.textTracker.markBoundary()
}

func (a *acpTurnAccumulator) text() string {
	return a.textTracker.finalText()
}

func (a *acpTurnAccumulator) partialResult(botID, sessionID string) *TurnResult {
	return &TurnResult{
		BotID:     botID,
		SessionID: sessionID,
		Text:      a.text(),
		Tools:     a.tools,
	}
}

type acpUsagePayload struct {
	TotalTokens         int             `json:"totalTokens"`
	InputTokens         int             `json:"inputTokens"`
	OutputTokens        int             `json:"outputTokens"`
	ThoughtTokens       int             `json:"thoughtTokens"`
	CachedReadTokens    int             `json:"cachedReadTokens"`
	CachedWriteTokens   int             `json:"cachedWriteTokens"`
	CacheCreationTokens int             `json:"cacheCreationTokens"`
	CostUSD             float64         `json:"costUsd"`
	Cost                *acpCostPayload `json:"cost"`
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
	var usage Usage
	if r.Usage != nil {
		usage.InputTokens = r.Usage.InputTokens
		usage.OutputTokens = r.Usage.OutputTokens
		usage.CacheReadTokens = r.Usage.CachedReadTokens
		usage.CacheWriteTokens = r.Usage.CachedWriteTokens
		if usage.CacheWriteTokens == 0 && r.Usage.CacheCreationTokens > 0 {
			usage.CacheWriteTokens = r.Usage.CacheCreationTokens
		}
		usage.CostUSD = r.Usage.effectiveCostUSD()
		usage.InputIncludesCache = acpInputIncludesCache(
			r.Usage.TotalTokens,
			usage.InputTokens,
			usage.OutputTokens,
			usage.CacheReadTokens,
			usage.CacheWriteTokens,
			r.Usage.ThoughtTokens,
		)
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
	case "bypasspermissions", "bypass", "yolo", "auto":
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
		candidates = []string{"bypassPermissions", "bypass", "yolo", "auto"}
	case config.PermissionModeAsk:
		candidates = []string{"default", "ask", "manual"}
	case config.PermissionModePlan:
		candidates = []string{"plan"}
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
	dstCost := dst.effectiveCostUSD()
	srcCost := src.effectiveCostUSD()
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
	return &acpCostPayload{
		Amount:   dstUSD + srcUSD,
		Currency: "USD",
	}
}

func drainCancelAck(lines <-chan []byte, wantID string, maxWait time.Duration) {
	drainCancelAcks(lines, map[string]bool{wantID: true}, maxWait)
}

func drainCancelAcks(lines <-chan []byte, pending map[string]bool, maxWait time.Duration) {
	if len(pending) == 0 {
		return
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
			return
		case line, ok := <-lines:
			if !ok {
				return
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
}

type acpSessionInfo struct {
	SessionID        string
	Resumed          bool
	AvailableModes   map[string]bool
	CurrentMode      string
	CurrentModel     string
	AdvertisesModels bool
	AvailableModels  map[string]bool
	ModelConfigID    string
	AgentConfigID    string
	CurrentAgent     string
}

type acpClient struct {
	*lineProc
	acpTurnState
	logPrefix          string
	onInitLine         func([]byte) error
	workspace          string
	sessionID          string
	envDigest          string
	nextID             atomic.Int64
	protocolVersion    int
	agentCaps          acpAgentCapabilities
	availableModes     map[string]bool
	appliedMode        string
	bypassSession      bool
	appliedModel        string
	appliedThoughtLevel string
	advertisesModels    bool
	availableModels    map[string]bool
	modelConfigID      string
	agentConfigID      string
	appliedAgent       string
	sessionTitle       string
	sessionOpenTimeout time.Duration
	controlRPCTimeout  time.Duration
	activeReqs         atomic.Int32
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
	if logPrefix == "" {
		logPrefix = "acp"
	}
	return &acpClient{
		lineProc:       lp,
		logPrefix:      logPrefix,
		onInitLine:     onInitLine,
		workspace:      workspace,
		availableModes: make(map[string]bool),
	}
}

func (c *acpClient) applyModeUpdate(modeID string) {
	modeID = strings.TrimSpace(modeID)
	if modeID == "" {
		return
	}
	c.appliedMode = modeID
	if isACPBypassMode(modeID) {
		c.bypassSession = true
	}
}

func matchAvailableACPModel(available map[string]bool, candidate string) (string, bool) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" || len(available) == 0 {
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
	currentModel = strings.TrimSpace(currentModel)
	modelVal = strings.TrimSpace(modelVal)
	thoughtVal = strings.TrimSpace(thoughtVal)
	if modelVal != "" {
		if thoughtVal != "" {
			if m, ok := matchAvailableACPModel(available, modelVal+"-"+thoughtVal); ok {
				return m
			}
			if currentModel != "" && strings.HasPrefix(strings.ToLower(currentModel), strings.ToLower(modelVal)+"-") {
				return modelVal + "-" + thoughtVal
			}
		}
		if thoughtVal == "" && currentModel != "" &&
			strings.HasPrefix(strings.ToLower(currentModel), strings.ToLower(modelVal)+"-") {
			if m, ok := matchAvailableACPModel(available, currentModel); ok {
				return m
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

func (c *acpClient) applyConfigOptions(opts []acpConfigOptionEntry) {
	var modelVal string
	var thoughtVal string
	for _, opt := range opts {
		id := strings.TrimSpace(opt.ID)
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		val := strings.TrimSpace(opt.CurrentValue)
		if id == "model" || cat == "model" {
			if c.modelConfigID == "" && id != "" {
				c.modelConfigID = id
			}
			if val != "" {
				modelVal = val
			}
			for _, o := range opt.Options {
				if v := strings.TrimSpace(o.Value); v != "" {
					if c.availableModels == nil {
						c.availableModels = make(map[string]bool)
					}
					c.availableModels[v] = true
				}
				for _, sub := range o.Options {
					if v := strings.TrimSpace(sub.Value); v != "" {
						if c.availableModels == nil {
							c.availableModels = make(map[string]bool)
						}
						c.availableModels[v] = true
					}
				}
			}
		}
		if id == "thought_level" || cat == "thought_level" {
			if val != "" {
				thoughtVal = val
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
	}
	if thoughtVal != "" {
		c.appliedThoughtLevel = thoughtVal
	}
	if modelVal != "" || thoughtVal != "" {
		effectiveThought := thoughtVal
		if effectiveThought == "" && modelVal != "" &&
			!strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.appliedModel)), strings.ToLower(modelVal)+"-") {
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
					return nil, &acpRPCError{
						prefix:  c.logPrefix,
						method:  method,
						code:    msg.Error.Code,
						message: msg.Error.Message,
					}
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
		res, code, errMsg := handleACPFSReadTextFile(c.workspace, turnOpts.ReadOnlyPaths, msg.Params)
		if code != 0 {
			sendRPCError(c.lineProc, rawID, code, errMsg)
		} else {
			sendRPCResult(c.lineProc, rawID, res)
		}
	case msg.Method == "fs/write_text_file":
		hasTurn, turnOpts := c.turnSnapshot()
		res, code, errMsg := handleACPFSWriteTextFile(c.workspace, hasTurn, EffectivePermissionMode(turnOpts), msg.Params)
		if code != 0 {
			sendRPCError(c.lineProc, rawID, code, errMsg)
		} else {
			sendRPCResult(c.lineProc, rawID, res)
		}
	default:
		sendRPCMethodNotSupported(c.lineProc, rawID)
	}
}

func (c *acpClient) initialize(ctx context.Context) error {
	timeout := c.effectiveSessionOpenTimeout()
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := c.call(initCtx, "initialize", acpInitializeParams(), nil)
	if err != nil && isACPProtocolVersionMismatchError(err) && ctx.Err() == nil {
		raw, err = c.call(initCtx, "initialize", acpInitializeParamsV1(), nil)
	}
	if err != nil && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return formatACPTimeoutError(c.logPrefix, "initialize", timeout, c.stderrDetail(), err)
	}
	if err != nil {
		return err
	}
	c.agentCaps = parseACPInitializeResult(raw)
	c.protocolVersion = c.agentCaps.ProtocolVersion
	if c.protocolVersion <= 0 {
		c.protocolVersion = 1
	}
	return nil
}

func (c *acpClient) openSession(ctx context.Context, workspace string, opts RunOptions, tryResume bool, fallbackPrefix string, onMsg func(rpcMessage)) (acpSessionInfo, error) {
	timeout := c.effectiveSessionOpenTimeout()
	cwd := workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	mcpServers := acpMCPServers(opts)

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
		skipResume := c.agentCaps.SessionResume != nil && !*c.agentCaps.SessionResume && c.agentCaps.LoadSession
		if !skipResume {
			resumeCtx, resumeCancel := context.WithTimeout(ctx, timeout)
			res, err = c.call(resumeCtx, "session/resume", map[string]any{
				"sessionId":  opts.SessionID,
				"cwd":        cwd,
				"mcpServers": mcpServers,
			}, wrapOnMsg)
			resumeCancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					err = formatACPTimeoutError(c.logPrefix, "session/resume", timeout, c.stderrDetail(), err)
				}
				fallback, retErr := classifyACPResumeError(opts.SessionID, err)
				if !fallback {
					return acpSessionInfo{}, retErr
				}
				res = nil
			} else {
				sid = opts.SessionID
				resumed = true
			}
		}
		if res == nil && c.agentCaps.LoadSession {
			loadCtx, loadCancel := context.WithTimeout(ctx, timeout)
			res, err = c.call(loadCtx, "session/load", map[string]any{
				"sessionId":  opts.SessionID,
				"cwd":        cwd,
				"mcpServers": mcpServers,
			}, wrapOnMsg)
			loadCancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					err = formatACPTimeoutError(c.logPrefix, "session/load", timeout, c.stderrDetail(), err)
				}
				fallback, retErr := classifyACPResumeError(opts.SessionID, err)
				if !fallback {
					return acpSessionInfo{}, retErr
				}
				log.Printf("[%s] session/load unsupported for %s, creating new session: %v", c.logPrefix, opts.SessionID, err)
				res = nil
			} else {
				sid = opts.SessionID
				resumed = true
			}
		} else if res == nil && err != nil {
			log.Printf("[%s] session/resume unsupported for %s, creating new session: %v", c.logPrefix, opts.SessionID, err)
		}
	}
	if res == nil {
		newCtx, newCancel := context.WithTimeout(ctx, timeout)
		res, err = c.call(newCtx, "session/new", map[string]any{
			"cwd":        cwd,
			"mcpServers": mcpServers,
		}, wrapOnMsg)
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
			} `json:"availableModels"`
		} `json:"models"`
		ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
	}
	_ = json.Unmarshal(res, &out)
	if out.SessionID != "" {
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
	advertisesModels := false
	if out.Models != nil {
		advertisesModels = true
		currentModel = strings.TrimSpace(out.Models.CurrentModelID)
		if len(out.Models.AvailableModels) > 0 {
			availModels = make(map[string]bool, len(out.Models.AvailableModels))
			for _, m := range out.Models.AvailableModels {
				if id := strings.TrimSpace(m.ModelID); id != "" {
					availModels[id] = true
				}
				if id := strings.TrimSpace(m.ID); id != "" {
					availModels[id] = true
				}
			}
		}
	}
	var modelConfigID string
	var agentConfigID string
	var currentAgent string
	var configModelVal string
	var currentThoughtLevel string
	for _, opt := range out.ConfigOptions {
		id := strings.TrimSpace(opt.ID)
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		val := strings.TrimSpace(opt.CurrentValue)
		if id == "model" || cat == "model" {
			if modelConfigID == "" && id != "" {
				modelConfigID = id
			}
			if val != "" {
				configModelVal = val
			}
			for _, o := range opt.Options {
				if v := strings.TrimSpace(o.Value); v != "" {
					if availModels == nil {
						availModels = make(map[string]bool)
					}
					availModels[v] = true
				}
				for _, sub := range o.Options {
					if v := strings.TrimSpace(sub.Value); v != "" {
						if availModels == nil {
							availModels = make(map[string]bool)
						}
						availModels[v] = true
					}
				}
			}
		}
		if id == "thought_level" || cat == "thought_level" {
			if val != "" {
				currentThoughtLevel = val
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
	c.sessionID = sid
	c.availableModes = modes
	if currentMode != "" {
		c.appliedMode = currentMode
		if isACPBypassMode(currentMode) {
			c.bypassSession = true
		}
	}
	if currentModel != "" {
		c.appliedModel = currentModel
	}
	if currentThoughtLevel != "" {
		c.appliedThoughtLevel = currentThoughtLevel
	}
	c.advertisesModels = advertisesModels
	if len(availModels) > 0 {
		c.availableModels = availModels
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
	return acpSessionInfo{
		SessionID:        sid,
		Resumed:          resumed,
		AvailableModes:   modes,
		CurrentMode:      c.appliedMode,
		CurrentModel:     c.appliedModel,
		AdvertisesModels: advertisesModels,
		AvailableModels:  c.availableModels,
		ModelConfigID:    c.modelConfigID,
		AgentConfigID:    c.agentConfigID,
		CurrentAgent:     c.appliedAgent,
	}, nil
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
	_, err := c.call(closeCtx, "session/close", map[string]any{
		"sessionId": c.sessionID,
	}, nil)
	return err
}

func (c *acpClient) setMode(ctx context.Context, modeID string) error {
	if modeID == "" || c.appliedMode == modeID {
		return nil
	}
	timeout := c.effectiveControlRPCTimeout()
	mCtx, mCancel := context.WithTimeout(ctx, timeout)
	defer mCancel()
	if _, err := c.call(mCtx, "session/set_mode", map[string]any{
		"sessionId": c.sessionID,
		"modeId":    modeID,
	}, nil); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_mode", timeout, c.stderrDetail(), err)
		}
		return err
	}
	c.appliedMode = modeID
	if isACPBypassMode(modeID) {
		c.bypassSession = true
	}
	return nil
}

func (c *acpClient) setConfigOption(ctx context.Context, configID, value string) error {
	configID = strings.TrimSpace(configID)
	value = strings.TrimSpace(value)
	if configID == "" || value == "" {
		return nil
	}
	timeout := c.effectiveControlRPCTimeout()
	cCtx, cCancel := context.WithTimeout(ctx, timeout)
	defer cCancel()
	if _, err := c.call(cCtx, "session/set_config_option", map[string]any{
		"sessionId": c.sessionID,
		"configId":  configID,
		"value":     value,
	}, nil); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_config_option", timeout, c.stderrDetail(), err)
		}
		return err
	}
	return nil
}

func (c *acpClient) runPrompt(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator) (acpPromptResult, error) {
	return c.runPromptWithSteer(ctx, promptBlocks, acc, nil, MediaCapabilities{})
}

func (c *acpClient) runPromptWithSteer(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator, steerCh <-chan SteerRequest, caps MediaCapabilities) (acpPromptResult, error) {
	isV2 := c.protocolVersion >= 2
	id := c.nextID.Add(1)
	promptParams := map[string]any{
		"sessionId": c.sessionID,
		"prompt":    promptBlocks,
	}
	if isV2 {
		promptParams["idempotencyKey"] = newUUID()
	}
	if err := sendRPCRequest(c.lineProc, id, "session/prompt", promptParams); err != nil {
		return acpPromptResult{}, err
	}
	firstID := fmt.Sprintf("%d", id)
	pending := map[string]bool{firstID: true}
	latestID := firstID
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
			settleTimer = nil
			settleCh = nil
		}
	}
	defer stopSettle()
	refreshSettle := func() {
		canSettle := (!isV2 && len(pending) == 1) || (isV2 && len(pending) == 0 && (acc == nil || !acc.v2Settled))
		if acpSilentSettleGrace <= 0 || !canSettle || c.activeReqs.Load() > 0 || !acc.isSettledSilentReply() {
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
			if c.sessionID != "" && c.alive() {
				sendACPCancel(c.lineProc, c.sessionID)
				drainCancelAcks(c.lines, pending, 150*time.Millisecond)
			}
			return acpPromptResult{}, ctx.Err()

		case <-settleCh:
			settleTimer = nil
			settleCh = nil
			canSettle := (!isV2 && len(pending) == 1) || (isV2 && len(pending) == 0 && (acc == nil || !acc.v2Settled))
			if canSettle && c.activeReqs.Load() == 0 && acc.isSettledSilentReply() {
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
			steerBlocks := acpPromptBlocksWithAgentCaps(RunOptions{
				Prompt:      req.Prompt,
				Attachments: req.Attachments,
			}, caps, c.agentCaps)
			steerID := c.nextID.Add(1)
			steerParams := map[string]any{
				"sessionId": c.sessionID,
				"prompt":    steerBlocks,
			}
			if isV2 {
				steerParams["idempotencyKey"] = newUUID()
			}
			sendErr := sendRPCRequest(c.lineProc, steerID, "session/prompt", steerParams)
			if sendErr == nil {
				sidStr := fmt.Sprintf("%d", steerID)
				pending[sidStr] = true
				latestID = sidStr
				if acc != nil {
					acc.markBoundary()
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
					return acpPromptResult{}, &acpRPCError{
						prefix:  c.logPrefix,
						method:  "session/prompt",
						code:    msg.Error.Code,
						message: msg.Error.Message,
					}
				}
				continue
			}
			pr := parseACPPromptResult(msg.Result)
			combined.Usage = mergeACPUsage(combined.Usage, pr.Usage)
			combined.Cost = mergeACPCost(combined.Cost, pr.Cost)
			if !isV2 {
				stopSettle()
				if respID == latestID || len(pending) == 0 {
					combined.StopReason = pr.StopReason
				}
			} else {
				refreshSettle()
			}
		}
	}
	if isV2 && acc != nil {
		if acc.v2Err != nil {
			return acpPromptResult{}, &acpRPCError{
				prefix:  c.logPrefix,
				method:  "session/prompt",
				code:    acc.v2Err.Code,
				message: acc.v2Err.Message,
			}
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
