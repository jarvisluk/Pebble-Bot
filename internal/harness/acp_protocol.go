package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bot-hub/internal/config"
)

const (
	acpControlRPCTimeout  = 30 * time.Second
	acpSessionOpenTimeout = 60 * time.Second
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

func sendRPCMethodNotSupported(p *lineProc, rawID json.RawMessage) {
	if !p.alive() {
		return
	}
	_ = p.send(map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"error": map[string]any{
			"code":    -32601,
			"message": "method not supported",
		},
	})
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
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    config.MCPServerName,
			"version": "1.0.0",
		},
	}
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
	var blocks []map[string]any
	if caps.ImageDelivery == ImageDeliveryInlineBase64 {
		for _, img := range readImageAttachmentsWithCaps(opts.Attachments, caps) {
			blocks = append(blocks, map[string]any{
				"type":     "image",
				"data":     img.DataB64,
				"mimeType": img.MimeType,
			})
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

type acpSessionUpdateMeta struct {
	Antigravity *struct {
		TurnUsage *acpUsagePayload `json:"turnUsage"`
	} `json:"antigravity"`
}

type acpSessionUpdate struct {
	SessionUpdate     string                `json:"sessionUpdate"`
	MessageID         string                `json:"messageId"`
	ToolCallID        string                `json:"toolCallId"`
	Status            string                `json:"status"`
	Title             string                `json:"title"`
	Kind              string                `json:"kind"`
	ToolName          string                `json:"toolName"`
	Content           json.RawMessage       `json:"content"`
	Entries           []acpPlanEntry        `json:"entries"`
	Used              int                   `json:"used"`
	Size              int                   `json:"size"`
	Meta              *acpSessionUpdateMeta `json:"_meta"`
	AvailableCommands []acpAvailableCommand `json:"availableCommands"`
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
	tu := u.turnUsage()
	if tu == nil {
		return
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
		usage.InputIncludesCache = acpInputIncludesCache(
			t.prevTurnUsage.TotalTokens,
			usage.InputTokens,
			usage.OutputTokens,
			usage.CacheReadTokens,
			usage.CacheWriteTokens,
			t.prevTurnUsage.ThoughtTokens,
		)
	}
	if !usage.InputIncludesCache && t.sawInputInclCache && usage.CacheReadTokens == 0 && usage.CacheWriteTokens == 0 {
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
	opts        RunOptions
	onCommands  func([]SlashCommand)
	textTracker stepTextTracker
	tools       []string
	seenToolIDs map[string]bool
	usage       acpUsageTracker
}

func (a *acpTurnAccumulator) handleNotification(msg rpcMessage) {
	params, ok := parseACPSessionUpdate(msg)
	if !ok {
		return
	}
	a.applyUpdate(params.Update)
}

func (a *acpTurnAccumulator) applyUpdate(u acpSessionUpdate) {
	switch u.SessionUpdate {
	case "available_commands_update":
		if a.onCommands != nil {
			a.onCommands(parseACPCommands(u.AvailableCommands))
		}
	case "usage_update":
		a.usage.applyUsageUpdate(u)
	case "agent_message_chunk":
		if chunk := extractACPChunkText(u.Content); chunk != "" {
			if a.textTracker.appendChunk(u.MessageID, chunk) && a.opts.OnTextBreak != nil {
				a.opts.OnTextBreak()
			}
			if a.opts.OnText != nil {
				a.opts.OnText(chunk)
			}
		}
	case "agent_thought_chunk":
		if chunk := extractACPChunkText(u.Content); chunk != "" {
			if a.textTracker.hasCurrentText() && (u.MessageID == "" || a.textTracker.curID == "" || u.MessageID != a.textTracker.curID) {
				a.textTracker.markBoundary()
			}
			if a.opts.OnThought != nil {
				a.opts.OnThought(chunk)
			}
		}
	case "plan":
		if a.opts.OnPlan != nil && len(u.Entries) > 0 {
			done := 0
			current := ""
			firstPending := ""
			for _, e := range u.Entries {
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
				current = strings.TrimSpace(u.Entries[len(u.Entries)-1].Content)
			}
			a.opts.OnPlan(PlanProgress{
				Done:    done,
				Total:   len(u.Entries),
				Current: current,
			})
		}
	case "tool_call", "tool_call_update":
		if u.SessionUpdate == "tool_call" || (isACPTerminalToolStatus(u.Status) && a.textTracker.hasCurrentText()) {
			a.textTracker.markBoundary()
		}
		if toolName := u.toolDisplayName(); toolName != "" {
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
	TotalTokens         int `json:"totalTokens"`
	InputTokens         int `json:"inputTokens"`
	OutputTokens        int `json:"outputTokens"`
	ThoughtTokens       int `json:"thoughtTokens"`
	CachedReadTokens    int `json:"cachedReadTokens"`
	CachedWriteTokens   int `json:"cachedWriteTokens"`
	CacheCreationTokens int `json:"cacheCreationTokens"`
}

type acpPromptResult struct {
	StopReason string           `json:"stopReason"`
	Usage      *acpUsagePayload `json:"usage"`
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
		usage.InputIncludesCache = acpInputIncludesCache(
			r.Usage.TotalTokens,
			usage.InputTokens,
			usage.OutputTokens,
			usage.CacheReadTokens,
			usage.CacheWriteTokens,
			r.Usage.ThoughtTokens,
		)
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
		return &cp
	}
	dst.TotalTokens += src.TotalTokens
	dst.InputTokens += src.InputTokens
	dst.OutputTokens += src.OutputTokens
	dst.ThoughtTokens += src.ThoughtTokens
	dst.CachedReadTokens += src.CachedReadTokens
	dst.CachedWriteTokens += src.CachedWriteTokens
	dst.CacheCreationTokens += src.CacheCreationTokens
	return dst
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
	SessionID      string
	AvailableModes map[string]bool
	CurrentMode    string
	CurrentModel   string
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
	availableModes     map[string]bool
	appliedMode        string
	bypassSession      bool
	sessionOpenTimeout time.Duration
	controlRPCTimeout  time.Duration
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
				go c.handleServerRequest(msg)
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
	if msg.Method == "session/request_permission" {
		_, req, acpOpts := buildACPPermissionRequest(msg.Params)
		resp := c.resolvePermission(strings.TrimSpace(string(rawID)), req)
		sendACPPermissionResult(c.lineProc, rawID, buildACPPermissionOutcome(resp, acpOpts))
		return
	}
	sendRPCMethodNotSupported(c.lineProc, rawID)
}

func (c *acpClient) initialize(ctx context.Context) error {
	timeout := c.effectiveSessionOpenTimeout()
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err := c.call(initCtx, "initialize", acpInitializeParams(), nil)
	if err != nil && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return formatACPTimeoutError(c.logPrefix, "initialize", timeout, c.stderrDetail(), err)
	}
	return err
}

func (c *acpClient) openSession(ctx context.Context, workspace string, opts RunOptions, tryResume bool, fallbackPrefix string, onMsg func(rpcMessage)) (acpSessionInfo, error) {
	timeout := c.effectiveSessionOpenTimeout()
	cwd := workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	mcpServers := acpMCPServers(opts)

	var (
		res json.RawMessage
		err error
		sid string
	)
	if tryResume && !opts.Ephemeral && opts.SessionID != "" {
		resumeCtx, resumeCancel := context.WithTimeout(ctx, timeout)
		res, err = c.call(resumeCtx, "session/resume", map[string]any{
			"sessionId":  opts.SessionID,
			"cwd":        cwd,
			"mcpServers": mcpServers,
		}, onMsg)
		resumeCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				err = formatACPTimeoutError(c.logPrefix, "session/resume", timeout, c.stderrDetail(), err)
			}
			fallback, retErr := classifyACPResumeError(opts.SessionID, err)
			if !fallback {
				return acpSessionInfo{}, retErr
			}
			log.Printf("[%s] session/resume unsupported for %s, creating new session: %v", c.logPrefix, opts.SessionID, err)
			res = nil
		} else {
			sid = opts.SessionID
		}
	}
	if res == nil {
		newCtx, newCancel := context.WithTimeout(ctx, timeout)
		res, err = c.call(newCtx, "session/new", map[string]any{
			"cwd":        cwd,
			"mcpServers": mcpServers,
		}, onMsg)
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
			CurrentModelID string `json:"currentModelId"`
		} `json:"models"`
		ConfigOptions []struct {
			ID           string `json:"id"`
			CurrentValue string `json:"currentValue"`
		} `json:"configOptions"`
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
	if out.Models != nil {
		currentModel = strings.TrimSpace(out.Models.CurrentModelID)
	}
	for _, opt := range out.ConfigOptions {
		val := strings.TrimSpace(opt.CurrentValue)
		if val == "" {
			continue
		}
		if opt.ID == "model" && currentModel == "" {
			currentModel = val
		}
		if opt.ID == "mode" && currentMode == "" {
			currentMode = val
		}
	}
	c.sessionID = sid
	c.availableModes = modes
	c.appliedMode = currentMode
	if isACPBypassMode(currentMode) {
		c.bypassSession = true
	}
	return acpSessionInfo{
		SessionID:      sid,
		AvailableModes: modes,
		CurrentMode:    currentMode,
		CurrentModel:   currentModel,
	}, nil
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

func (c *acpClient) runPrompt(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator) (acpPromptResult, error) {
	rawRes, err := c.call(ctx, "session/prompt", map[string]any{
		"sessionId": c.sessionID,
		"prompt":    promptBlocks,
	}, acc.handleNotification)
	if err != nil {
		return acpPromptResult{}, err
	}
	return parseACPPromptResult(rawRes), nil
}

func (c *acpClient) runPromptWithSteer(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator, steerCh <-chan SteerRequest, caps MediaCapabilities) (acpPromptResult, error) {
	if steerCh == nil {
		return c.runPrompt(ctx, promptBlocks, acc)
	}
	id := c.nextID.Add(1)
	if err := sendRPCRequest(c.lineProc, id, "session/prompt", map[string]any{
		"sessionId": c.sessionID,
		"prompt":    promptBlocks,
	}); err != nil {
		return acpPromptResult{}, err
	}
	firstID := fmt.Sprintf("%d", id)
	pending := map[string]bool{firstID: true}
	latestID := firstID
	var combined acpPromptResult

	for len(pending) > 0 {
		select {
		case <-ctx.Done():
			c.cancelAllPerms()
			if c.sessionID != "" && c.alive() {
				sendACPCancel(c.lineProc, c.sessionID)
				drainCancelAcks(c.lines, pending, 150*time.Millisecond)
			}
			return acpPromptResult{}, ctx.Err()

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
			steerBlocks := acpPromptBlocksWithCaps(RunOptions{
				Prompt:      req.Prompt,
				Attachments: req.Attachments,
			}, caps)
			steerID := c.nextID.Add(1)
			sendErr := sendRPCRequest(c.lineProc, steerID, "session/prompt", map[string]any{
				"sessionId": c.sessionID,
				"prompt":    steerBlocks,
			})
			if sendErr == nil {
				sidStr := fmt.Sprintf("%d", steerID)
				pending[sidStr] = true
				latestID = sidStr
				if acc != nil {
					acc.markBoundary()
				}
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
				go c.handleServerRequest(msg)
				continue
			}
			if msg.Method != "" {
				if acc != nil {
					acc.handleNotification(msg)
				}
				continue
			}
			respID := strings.TrimSpace(string(msg.ID))
			if !pending[respID] {
				continue
			}
			delete(pending, respID)
			if msg.Error != nil {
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
			if respID == latestID || len(pending) == 0 {
				combined.StopReason = pr.StopReason
			}
		}
	}
	return combined, nil
}
