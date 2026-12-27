package harness

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

func acpPermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true}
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

// acpServerReqTarget describes the turn/session context resolved for an
// incoming server-initiated JSON-RPC request (permission, question, or fs/*).
type acpServerReqTarget struct {
	State       *acpTurnState
	Workspace   string
	ActiveReqs  *atomic.Int32
	OnReqChange func()
}

// dispatchACPServerRequest handles server-initiated ACP JSON-RPC requests
// (session/request_permission, question/elicitation, fs/read_text_file,
// fs/write_text_file) for both single-session acpClient and multi-session dshConn.
func dispatchACPServerRequest(proc *lineProc, msg rpcMessage, resolveTarget func(sessionID string) (acpServerReqTarget, bool)) {
	rawID := append(json.RawMessage(nil), msg.ID...)
	trackActive := func(t acpServerReqTarget) func() {
		if t.ActiveReqs != nil {
			t.ActiveReqs.Add(1)
		}
		if t.OnReqChange != nil {
			t.OnReqChange()
		}
		return func() {
			if t.ActiveReqs != nil {
				t.ActiveReqs.Add(-1)
			}
			if t.OnReqChange != nil {
				t.OnReqChange()
			}
		}
	}
	switch {
	case msg.Method == "session/request_permission":
		sessID, req, acpOpts := buildACPPermissionRequest(msg.Params)
		target, ok := resolveTarget(sessID)
		var resp PermissionResponse
		if !ok || target.State == nil {
			resp = PermissionResponse{Decision: "reject"}
		} else {
			done := trackActive(target)
			resp = target.State.resolvePermission(strings.TrimSpace(string(rawID)), req)
			done()
		}
		sendACPPermissionResult(proc, rawID, buildACPPermissionOutcome(resp, acpOpts))
	case isACPQuestionMethod(msg.Method):
		sessID, req, isElicitation := buildACPQuestionRequest(msg.Method, msg.Params)
		target, ok := resolveTarget(sessID)
		var (
			resp QuestionResponse
			err  error
		)
		if !ok || target.State == nil {
			resp = QuestionResponse{Cancelled: true}
		} else {
			done := trackActive(target)
			resp, err = target.State.resolveQuestion(strings.TrimSpace(string(rawID)), req)
			done()
		}
		sendRPCResult(proc, rawID, buildACPQuestionResult(resp, err, isElicitation))
	case msg.Method == "fs/read_text_file" || msg.Method == "fs/write_text_file":
		var meta struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(msg.Params, &meta)
		target, ok := resolveTarget(meta.SessionID)
		if !ok || target.State == nil {
			sendRPCError(proc, rawID, -32000, "unknown session")
			return
		}
		hasTurn, turnOpts := target.State.turnSnapshot()
		workspace := target.Workspace
		if workspace == "" {
			workspace = turnOpts.Bot.Workspace
		}
		permMode := EffectivePermissionMode(turnOpts)
		reqKey := "fs:" + strings.TrimSpace(string(rawID))
		resolvePerm := func(req PermissionRequest) PermissionResponse {
			req.ID = reqKey
			done := trackActive(target)
			defer done()
			return target.State.resolvePermission(reqKey, req)
		}
		if msg.Method == "fs/read_text_file" {
			if res, code, errMsg := handleACPFSReadTextFileWithPerm(workspace, turnOpts.ReadOnlyPaths, permMode, msg.Params, resolvePerm); code != 0 {
				sendRPCError(proc, rawID, code, errMsg)
			} else {
				sendRPCResult(proc, rawID, res)
			}
			return
		}
		if res, code, errMsg := handleACPFSWriteTextFileWithPerm(workspace, hasTurn, permMode, msg.Params, resolvePerm); code != 0 {
			sendRPCError(proc, rawID, code, errMsg)
		} else {
			sendRPCResult(proc, rawID, res)
		}
	default:
		sendRPCMethodNotSupported(proc, rawID)
	}
}

