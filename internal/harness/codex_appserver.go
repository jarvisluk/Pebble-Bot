package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var errCodexAppServerInit = errors.New("codex app-server initialize failed")

func isCodexAppServerUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, needle := range []string{"unknown subcommand", "unrecognized subcommand", "no such subcommand", "unknown command", "unexpected argument", "unknown option", "unknown flag", "found argument '--stdio' which wasn't expected"} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func isCodexThreadUnavailableErrorText(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false
	}
	return containsAny(lower,
		"thread not found",
		"no thread found",
		"could not find thread",
		"unknown thread",
		"invalid thread",
		"thread does not exist",
		"no such thread",
		"no rollout found",
		"rollout not found",
		"session not found",
		"no session found",
		"could not find session",
		"unknown session",
		"invalid session",
		"session does not exist",
		"no such session",
		"conversation not found",
		"no conversation found",
		"cannot resume",
		"failed to resume",
		"failed to load thread",
		"failed to load session",
	)
}

func isCodexThreadUnavailableRPCError(rpcErr *acpRPCError) bool {
	if rpcErr == nil {
		return false
	}
	if isCodexThreadUnavailableErrorText(rpcErr.message) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(rpcErr.message))
	if lower == "" {
		return false
	}
	return containsAny(lower, "not found", "does not exist", "invalid threadid", "invalid thread id", "invalid session id")
}

func classifyCodexThreadResumeError(sessionID string, err error, stderr string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch ClassifyError(err, stderr).Kind {
	case ErrorKindAuthRequired, ErrorKindUsageLimit, ErrorKindTransient, ErrorKindTimeout, ErrorKindCancelled:
		return err
	}
	var rpcErr *acpRPCError
	if errors.As(err, &rpcErr) {
		if isCodexThreadUnavailableRPCError(rpcErr) {
			return WrapSessionResumeUnavailable("codex", sessionID, "thread_resume_failed", err)
		}
		return err
	}
	if isCodexThreadUnavailableErrorText(err.Error()) {
		return WrapSessionResumeUnavailable("codex", sessionID, "thread_resume_failed", err)
	}
	return err
}

type codexAppProc struct {
	*lineProc
	acpTurnState
	binary, workspace, threadID, model, effort, agent, appliedModel, provider, serverName, serverVersion, permissionMode, hostAuthFP string
	workspaceSandbox, fastMode, windowConverged                                                                          bool
	contextWindowTokens                                                                                                  int
	envFP                                                                                                                poolEnvFingerprint
	readOnlyPaths                                                                                                        map[string]struct{}
	needsInstructions, hasTotalBaseline                                                                          bool
	prevTotalInput, prevTotalOutput, prevTotalCacheRead                                                          int
	prevTotalCostUSD                                                                                             float64
	nextID                                                                                                       atomic.Int64
	tempDir                                                                                                      string
	cleanOnce                                                                                                    sync.Once
	lastHandshakeMs, lastSessionOpenMs                                                                           int64
}

func normalizeCodexModel(m string) string {
	m = strings.TrimSpace(m)
	return zzPick(strings.EqualFold(m, "default"), "", m)
}
func (p *codexAppProc) coversReadOnlyPaths(paths []string) bool {
	for _, dir := range paths {
		if dir = strings.TrimSpace(dir); dir == "" {
			continue
		}
		if _, ok := p.readOnlyPaths[dir]; !ok {
			return false
		}
	}
	return true
}
func (p *codexAppProc) kill() {
	p.lineProc.kill()
	p.cleanOnce.Do(func() {
		if p.tempDir != "" {
			_ = os.RemoveAll(p.tempDir)
		}
	})
}
func (h *CodexHarness) appProcFor(ctx context.Context, bin string, opts RunOptions) (*codexAppProc, func(), poolAcquireInfo, error) {
	bot, mode := opts.Bot, EffectivePermissionMode(opts)
	envFP := computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	_, effort, fastMode := h.resolveModelOptions(bot)
	agent, explicitDefault := strings.TrimSpace(bot.Agent), strings.EqualFold(strings.TrimSpace(bot.Model), "default")
	hostAuthFP := codexHostAuthFingerprint(opts)
	return h.pool.acquireObserved(bot.ID, func(p *codexAppProc) (bool, string, string) {
		if explicitDefault && p.model != "" {
			return false, "model_reset", ""
		}
		if p.binary != bin {
			return false, "binary_changed", ""
		}
		if p.workspace != bot.Workspace {
			return false, "workspace_changed", ""
		}
		if effort == "" && p.effort != "" {
			return false, "effort_changed", ""
		}
		if p.fastMode != fastMode {
			return false, "fast_mode_changed", ""
		}
		if p.agent != agent {
			return false, "agent_changed", ""
		}
		if p.hostAuthFP != hostAuthFP {
			return false, "host_auth_changed", ""
		}
		if opts.SessionID == "" || p.threadID != opts.SessionID {
			return false, "session_changed", ""
		}
		if p.permissionMode != mode {
			return false, "permission_mode_changed", ""
		}
		if p.workspaceSandbox != opts.WorkspaceSandbox {
			return false, "workspace_sandbox_changed", ""
		}
		if !p.coversReadOnlyPaths(opts.ReadOnlyPaths) {
			return false, "read_only_paths_changed", ""
		}
		if p.envFP.Digest != envFP.Digest {
			ok, diff := isDefaultContextWindowConvergence(p.envFP, envFP, p.contextWindowTokens, opts.ContextWindowTokens, p.windowConverged)
			if !ok {
				return false, "pool_env_digest_changed", strings.Join(diff, ",")
			}
			p.envFP = envFP
			p.contextWindowTokens = opts.ContextWindowTokens
			p.windowConverged = true
		}
		return true, "", ""
	},
		func() (*codexAppProc, error) { return h.startAppServerProc(ctx, bin, opts, false) },
	)
}
func (h *CodexHarness) startAppServerProc(ctx context.Context, bin string, opts RunOptions, ephemeral bool) (*codexAppProc, error) {
	bot := opts.Bot
	baseModel, effort, fastMode := h.resolveModelOptions(bot)
	iso, err := prepareCodexHome(h.stateDir, opts)
	if err != nil {
		return nil, err
	}
	args, roDirs := []string{"app-server", "--stdio"}, normalizedReadOnlyPaths(opts.ReadOnlyPaths)
	args = append(args, codexAutoCompactConfigArgs(opts)...)
	if effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+effort)
	}
	if fastMode {
		args = append(args, "-c", "service_tier=fast")
	}
	var readOnlySet map[string]struct{}
	if len(roDirs) > 0 {
		readOnlySet = make(map[string]struct{}, len(roDirs))
		for _, dir := range roDirs {
			readOnlySet[dir] = struct{}{}
		}
	}
	mcpArgs, mcpEnvKeys := codexMCPConfigArgs(opts)
	args = append(args, mcpArgs...)
	cmd := exec.Command(bin, args...)
	if bot.Workspace != "" {
		cmd.Dir = bot.Workspace
	}
	env := procEnv(cmd, opts)
	for _, k := range mcpEnvKeys {
		env = setEnvVar(env, k, opts.MCPEnv[k])
	}
	if iso.dir != "" {
		env = setEnvVar(env, "CODEX_HOME", iso.dir)
	}
	cmd.Env = env
	lp, err := startLineProc(cmd)
	if err != nil {
		iso.cleanup()
		return nil, err
	}
	ap := &codexAppProc{lineProc: lp, binary: bin, workspace: bot.Workspace, model: baseModel, effort: effort, fastMode: fastMode, agent: strings.TrimSpace(bot.Agent), permissionMode: EffectivePermissionMode(opts), hostAuthFP: codexHostAuthFingerprint(opts), workspaceSandbox: opts.WorkspaceSandbox, contextWindowTokens: opts.ContextWindowTokens, envFP: computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP), readOnlyPaths: readOnlySet, tempDir: iso.tempDir}
	initStart := time.Now()
	if err := ap.initialize(ctx, h.effectiveInitTimeout()); err != nil {
		ap.kill()
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if !h.isAppServerConfirmed(bin) && isCodexAppServerUnsupportedErr(err) {
			h.setAppServerSupported(bin, false)
			return nil, fmt.Errorf("%w: %w", errCodexAppServerInit, err)
		}
		return nil, err
	}
	ap.lastHandshakeMs = time.Since(initStart).Milliseconds()
	h.setAppServerSupported(bin, true)
	openStart := time.Now()
	if err := ap.openThread(ctx, opts, ephemeral); err != nil {
		ap.kill()
		return nil, err
	}
	ap.lastSessionOpenMs = time.Since(openStart).Milliseconds()
	return ap, nil
}
func (p *codexAppProc) initialize(ctx context.Context, timeout time.Duration) error {
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := p.call(initCtx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "pebble", "version": "1.0.0"}}, nil)
	if err != nil {
		return err
	}
	var initOut struct {
		ServerInfo *struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if json.Unmarshal(raw, &initOut) == nil && initOut.ServerInfo != nil {
		p.serverName, p.serverVersion = strings.TrimSpace(initOut.ServerInfo.Name), strings.TrimSpace(initOut.ServerInfo.Version)
	}
	return p.send(map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}})
}
func (p *codexAppProc) openThread(ctx context.Context, opts RunOptions, ephemeral bool) error {
	const codexSessionOpenTimeout = 60 * time.Second
	bot, mode := opts.Bot, EffectivePermissionMode(opts)
	approvalPolicy, sandboxMode, _ := codexPoliciesWithSandbox(mode, opts.WorkspaceSandbox)
	if mode == config.PermissionModeAuto && opts.WorkspaceSandbox && opts.OnPermission == nil {
		approvalPolicy = "never"
	}
	cwd := bot.Workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	model, _, fastMode := resolveCodexModelOptions(bot)
	if p.model != "" {
		model = p.model
	}
	agent := strings.TrimSpace(bot.Agent)
	var res json.RawMessage
	var err error
	if !ephemeral && opts.SessionID != "" {
		params := map[string]any{"threadId": opts.SessionID, "cwd": cwd, "approvalPolicy": approvalPolicy, "sandbox": sandboxMode, "excludeTurns": true}
		if model != "" {
			params["model"] = model
		}
		if fastMode {
			params["serviceTier"] = "fast"
		}
		if agent != "" {
			params["agent"] = agent
		}
		resumeCtx, resumeCancel := context.WithTimeout(ctx, codexSessionOpenTimeout)
		res, err = p.call(resumeCtx, "thread/resume", params, func(msg rpcMessage) {
			if msg.Method != "thread/tokenUsage/updated" {
				return
			}
			var tu struct {
				ThreadID   string `json:"threadId"`
				TokenUsage *struct {
					CostUSD float64 `json:"costUsd"`
					Total   *struct {
						InputTokens       int     `json:"inputTokens"`
						CachedInputTokens int     `json:"cachedInputTokens"`
						OutputTokens      int     `json:"outputTokens"`
						CostUSD           float64 `json:"costUsd"`
					} `json:"total"`
				} `json:"tokenUsage"`
			}
			if json.Unmarshal(msg.Params, &tu) == nil && tu.TokenUsage != nil && (tu.ThreadID == "" || tu.ThreadID == opts.SessionID) {
				if tu.TokenUsage.Total != nil {
					p.prevTotalInput = tu.TokenUsage.Total.InputTokens
					p.prevTotalOutput = tu.TokenUsage.Total.OutputTokens
					p.prevTotalCacheRead = tu.TokenUsage.Total.CachedInputTokens
					p.hasTotalBaseline = true
				}
				if tu.TokenUsage.CostUSD > 0 {
					p.prevTotalCostUSD = tu.TokenUsage.CostUSD
				} else if tu.TokenUsage.Total != nil && tu.TokenUsage.Total.CostUSD > 0 {
					p.prevTotalCostUSD = tu.TokenUsage.Total.CostUSD
				}
			}
		})
		resumeCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				err = formatACPTimeoutError("codex app-server", "thread/resume", codexSessionOpenTimeout, p.stderr.String(), err)
			}
			return classifyCodexThreadResumeError(opts.SessionID, err, p.stderr.String())
		} else {
			p.threadID = opts.SessionID
		}
	}
	if res == nil {
		params := map[string]any{"cwd": cwd, "approvalPolicy": approvalPolicy, "sandbox": sandboxMode, "ephemeral": ephemeral}
		if model != "" {
			params["model"] = model
		}
		if fastMode {
			params["serviceTier"] = "fast"
		}
		if agent != "" {
			params["agent"] = agent
		}
		startCtx, startCancel := context.WithTimeout(ctx, codexSessionOpenTimeout)
		res, err = p.call(startCtx, "thread/start", params, nil)
		startCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return formatACPTimeoutError("codex app-server", "thread/start", codexSessionOpenTimeout, p.stderr.String(), err)
			}
			return fmt.Errorf("codex thread/start: %w", err)
		}
		p.needsInstructions = true
	}
	var out struct {
		Thread *struct {
			ID            string `json:"id"`
			Model         string `json:"model"`
			ModelProvider string `json:"modelProvider"`
		} `json:"thread"`
		ThreadID      string `json:"threadId"`
		Model         string `json:"model"`
		ModelProvider string `json:"modelProvider"`
	}
	if _ = json.Unmarshal(res, &out); out.Thread != nil && out.Thread.ID != "" {
		p.threadID = out.Thread.ID
	} else if out.ThreadID != "" {
		p.threadID = out.ThreadID
	}
	if m := strings.TrimSpace(out.Model); m != "" {
		p.appliedModel = m
	} else if out.Thread != nil && strings.TrimSpace(out.Thread.Model) != "" {
		p.appliedModel = strings.TrimSpace(out.Thread.Model)
	}
	if prov := strings.TrimSpace(out.ModelProvider); prov != "" {
		p.provider = prov
	} else if out.Thread != nil && strings.TrimSpace(out.Thread.ModelProvider) != "" {
		p.provider = strings.TrimSpace(out.Thread.ModelProvider)
	}
	if p.threadID == "" {
		p.threadID = fmt.Sprintf("codex-%d", time.Now().UnixNano())
	}
	return nil
}
func (p *codexAppProc) call(ctx context.Context, method string, params any, onNotify func(rpcMessage)) (json.RawMessage, error) {
	id := p.nextID.Add(1)
	req := codexOutRequest{ID: id, JSONRPC: "2.0", Method: method, Params: params}
	if err := p.send(req); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			p.cancelAllPerms()
			return nil, ctx.Err()
		case line, ok := <-p.lines:
			if !ok {
				p.cancelAllPerms()
				return nil, fmt.Errorf("codex app-server exited: %s", p.exitDetail())
			}
			var msg rpcMessage
			if json.Unmarshal(line, &msg) != nil {
				continue
			}
			if msg.Method != "" && len(msg.ID) > 0 && !bytes.Equal(msg.ID, acpJSONNullBytes) {
				go p.handleServerRequest(msg)
				continue
			}
			if msg.Method != "" {
				if onNotify != nil {
					onNotify(msg)
				}
				continue
			}
			if gotID, ok := parseFastRPCID(msg.ID); ok && gotID == id {
				if msg.Error != nil {
					return nil, &acpRPCError{prefix: "codex", method: method, code: msg.Error.Code, message: msg.Error.Message}
				}
				return msg.Result, nil
			}
		}
	}
}
func (p *codexAppProc) sendInterrupt(turnID string) error {
	if !p.alive() || p.threadID == "" || turnID == "" {
		return errors.New("codex interrupt unavailable")
	}
	return p.send(codexOutRequest{ID: p.nextID.Add(1), JSONRPC: "2.0", Method: "turn/interrupt", Params: codexInterruptParams{ThreadID: p.threadID, TurnID: turnID}})
}
func (p *codexAppProc) drainBrieflyOnInterrupt(onNotify func(rpcMessage), isDone func() bool) {
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	for !isDone() {
		select {
		case <-timer.C:
			return
		case line, ok := <-p.lines:
			if !ok {
				return
			}
			var msg rpcMessage
			if json.Unmarshal(line, &msg) != nil {
				continue
			}
			if msg.Method != "" && (len(msg.ID) == 0 || bytes.Equal(msg.ID, acpJSONNullBytes)) {
				if onNotify != nil {
					onNotify(msg)
				}
			}
		}
	}
}
func (p *codexAppProc) handleServerRequest(msg rpcMessage) {
	rawID := append(json.RawMessage(nil), msg.ID...)
	reply := func(result any) {
		if p.alive() {
			_ = p.send(codexOutResult{ID: rawID, JSONRPC: "2.0", Result: result})
		}
	}
	resolvePerm := func(req PermissionRequest) PermissionResponse {
		hasTurn, turnOpts := p.turnSnapshot()
		if hasTurn && turnOpts.WorkspaceSandbox && EffectivePermissionMode(turnOpts) == config.PermissionModeAuto && turnOpts.OnPermission != nil {
			reqCopy := req
			p.turnMu.Lock()
			turnCtx := p.turnCtx
			if turnCtx == nil {
				turnCtx = context.Background()
			}
			pCtx, pCancel := context.WithCancel(turnCtx)
			key := strings.TrimSpace(string(rawID))
			entry := &activePermEntry{cancel: pCancel}
			if p.activePerms == nil {
				p.activePerms = make(map[string]*activePermEntry)
			}
			if prev, ok := p.activePerms[key]; ok {
				prev.cancel()
			}
			p.activePerms[key] = entry
			p.turnMu.Unlock()
			askOpts := turnOpts
			askOpts.PermissionMode = config.PermissionModeAsk
			resp := ResolveApprovalDecision(pCtx, askOpts, reqCopy)
			pCancel()
			p.turnMu.Lock()
			if p.activePerms[key] == entry {
				delete(p.activePerms, key)
			}
			p.turnMu.Unlock()
			return resp
		}
		return p.resolvePermission(strings.TrimSpace(string(rawID)), req)
	}
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		var params struct {
			ItemID  string `json:"itemId"`
			Command string `json:"command"`
			Cwd     string `json:"cwd"`
			Reason  string `json:"reason"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		summary := strings.TrimSpace(params.Command)
		zzSet(summary == "", &summary, strings.TrimSpace(params.Reason))
		rawInput := map[string]any{}
		if params.Command != "" {
			rawInput["command"] = params.Command
		}
		if params.Cwd != "" {
			rawInput["cwd"] = params.Cwd
		}
		if params.Reason != "" {
			rawInput["reason"] = params.Reason
		}
		resp := resolvePerm(PermissionRequest{ID: params.ItemID, ToolName: "command_execution", Kind: "shell", Title: "command_execution", Summary: truncatePermString(summary, 1000), RawInput: rawInput, Options: StandardPermissionOptions(true)})
		reply(map[string]any{"decision": codexApprovalDecision(resp.Decision)})
	case "item/fileChange/requestApproval":
		var params struct {
			ItemID    string `json:"itemId"`
			GrantRoot string `json:"grantRoot"`
			Reason    string `json:"reason"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		summary := strings.TrimSpace(params.Reason)
		zzSet(summary == "", &summary, strings.TrimSpace(params.GrantRoot))
		rawInput := map[string]any{}
		if params.ItemID != "" {
			rawInput["itemId"] = params.ItemID
		}
		if params.GrantRoot != "" {
			rawInput["grantRoot"] = params.GrantRoot
		}
		if params.Reason != "" {
			rawInput["reason"] = params.Reason
		}
		resp := resolvePerm(PermissionRequest{ID: params.ItemID, ToolName: "file_change", Kind: "write", Title: "file_change", Summary: truncatePermString(summary, 1000), RawInput: rawInput, Options: StandardPermissionOptions(true)})
		reply(map[string]any{"decision": codexApprovalDecision(resp.Decision)})
	case "item/permissions/requestApproval":
		var params struct {
			ItemID      string         `json:"itemId"`
			Cwd         string         `json:"cwd"`
			Reason      string         `json:"reason"`
			Permissions map[string]any `json:"permissions"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		rawInput := map[string]any{}
		if params.Cwd != "" {
			rawInput["cwd"] = params.Cwd
		}
		if params.Reason != "" {
			rawInput["reason"] = params.Reason
		}
		if len(params.Permissions) > 0 {
			rawInput["permissions"] = params.Permissions
		}
		summary := strings.TrimSpace(params.Reason)
		zzSet(summary == "", &summary, strings.TrimSpace(params.Cwd))
		resp := resolvePerm(PermissionRequest{ID: params.ItemID, ToolName: "permissions", Kind: "other", Title: "permissions", Summary: truncatePermString(summary, 1000), RawInput: rawInput, Options: StandardPermissionOptions(true)})
		switch resp.Decision {
		case "allow_always":
			granted := params.Permissions
			zzSet(granted == nil, &granted, map[string]any{})
			reply(map[string]any{"permissions": granted, "scope": "session"})
		case "allow_once":
			granted := params.Permissions
			zzSet(granted == nil, &granted, map[string]any{})
			reply(map[string]any{"permissions": granted, "scope": "turn"})
		default:
			reply(map[string]any{"permissions": map[string]any{}, "scope": "turn"})
		}
	case "item/tool/requestUserInput":
		var params struct {
			Questions []struct {
				ID       string `json:"id"`
				Header   string `json:"header"`
				Question string `json:"question"`
				IsOther  bool   `json:"isOther"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		qKey := "q:" + strings.TrimSpace(string(rawID))
		p.turnMu.Lock()
		hasTurn, turnCtx, onQuestion := p.hasTurn, p.turnCtx, p.turnOpts.OnQuestion
		if !hasTurn || onQuestion == nil || len(params.Questions) == 0 {
			p.turnMu.Unlock()
			reply(map[string]any{"answers": map[string]any{}})
			return
		}
		if turnCtx == nil {
			turnCtx = context.Background()
		}
		qCtx, qCancel := context.WithCancel(turnCtx)
		qEntry := &activePermEntry{cancel: qCancel}
		if p.activePerms == nil {
			p.activePerms = make(map[string]*activePermEntry)
		}
		if prev, exists := p.activePerms[qKey]; exists {
			prev.cancel()
		}
		p.activePerms[qKey] = qEntry
		p.turnMu.Unlock()
		defer func() {
			qCancel()
			p.turnMu.Lock()
			if p.activePerms[qKey] == qEntry {
				delete(p.activePerms, qKey)
			}
			p.turnMu.Unlock()
		}()
		fields := make([]QuestionField, 0, len(params.Questions))
		for _, q := range params.Questions {
			var qOpts []QuestionOption
			for _, o := range q.Options {
				qOpts = append(qOpts, QuestionOption{Value: o.Label, Label: o.Label, Description: o.Description})
			}
			fType, title, desc := zzPick(len(qOpts) > 0, "single", "text"), strings.TrimSpace(q.Header), strings.TrimSpace(q.Question)
			if title == "" {
				title, desc = desc, ""
			}
			fields = append(fields, QuestionField{Key: q.ID, Title: title, Description: desc, Type: fType, Required: true, Options: qOpts, Custom: q.IsOther})
		}
		resp, err := onQuestion(qCtx, QuestionRequest{ID: strings.TrimSpace(string(rawID)), Fields: fields})
		if err != nil || resp.Cancelled {
			reply(map[string]any{"answers": map[string]any{}})
			return
		}
		outAnswers := make(map[string]any, len(params.Questions))
		for _, q := range params.Questions {
			vals := toStringList(resp.Answers[q.ID])
			outAnswers[q.ID] = map[string]any{"answers": vals}
		}
		reply(map[string]any{"answers": outAnswers})
	case "mcpServer/elicitation/request":
		p.handleMCPElicitationRequest(rawID, msg.Params, reply)
	default:
		if p.alive() {
			_ = p.send(map[string]any{"jsonrpc": "2.0", "id": rawID, "error": map[string]any{"code": -32601, "message": "method not supported"}})
		}
	}
}
func (p *codexAppProc) handleMCPElicitationRequest(rawID json.RawMessage, rawParams json.RawMessage, reply func(any)) {
	var params struct {
		ServerName      string          `json:"serverName"`
		Mode            string          `json:"mode"`
		Message         string          `json:"message"`
		URL             string          `json:"url"`
		ElicitationID   string          `json:"elicitationId"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
	}
	_ = json.Unmarshal(rawParams, &params)
	qKey := "elicit:" + strings.TrimSpace(string(rawID))
	p.turnMu.Lock()
	hasTurn, turnCtx, onQuestion := p.hasTurn, p.turnCtx, p.turnOpts.OnQuestion
	if !hasTurn || onQuestion == nil {
		p.turnMu.Unlock()
		reply(map[string]any{"action": "decline", "content": nil})
		return
	}
	if turnCtx == nil {
		turnCtx = context.Background()
	}
	qCtx, qCancel := context.WithCancel(turnCtx)
	qEntry := &activePermEntry{cancel: qCancel}
	if p.activePerms == nil {
		p.activePerms = make(map[string]*activePermEntry)
	}
	if prev, exists := p.activePerms[qKey]; exists {
		prev.cancel()
	}
	p.activePerms[qKey] = qEntry
	p.turnMu.Unlock()
	defer func() {
		qCancel()
		p.turnMu.Lock()
		if p.activePerms[qKey] == qEntry {
			delete(p.activePerms, qKey)
		}
		p.turnMu.Unlock()
	}()

	title := strings.TrimSpace(params.ServerName)
	if title == "" {
		title = "MCP Elicitation"
	}
	mode := strings.TrimSpace(params.Mode)
	if mode == "url" {
		desc := strings.TrimSpace(params.Message)
		if u := strings.TrimSpace(params.URL); u != "" {
			if desc != "" {
				desc += "\n" + u
			} else {
				desc = u
			}
		}
		fields := []QuestionField{{
			Key:         "action",
			Title:       title,
			Description: desc,
			Type:        "single",
			Required:    true,
			Options: []QuestionOption{
				{Value: "accept", Label: "Accept"},
				{Value: "decline", Label: "Decline"},
			},
		}}
		resp, err := onQuestion(qCtx, QuestionRequest{ID: strings.TrimSpace(string(rawID)), Title: title, Fields: fields})
		if err != nil {
			reply(map[string]any{"action": "decline", "content": nil})
			return
		}
		if resp.Cancelled {
			reply(map[string]any{"action": "cancel", "content": nil})
			return
		}
		choice := strings.ToLower(strings.TrimSpace(fmt.Sprint(resp.Answers["action"])))
		if choice == "accept" {
			reply(map[string]any{"action": "accept", "content": nil})
			return
		}
		reply(map[string]any{"action": "decline", "content": nil})
		return
	}

	var schema struct {
		Properties map[string]struct {
			Type        string   `json:"type"`
			Title       string   `json:"title"`
			Description string   `json:"description"`
			Default     any      `json:"default"`
			Enum        []string `json:"enum"`
			EnumNames   []string `json:"enumNames"`
			OneOf       []struct {
				Const string `json:"const"`
				Title string `json:"title"`
			} `json:"oneOf"`
			Items *struct {
				Enum  []string `json:"enum"`
				AnyOf []struct {
					Const string `json:"const"`
					Title string `json:"title"`
				} `json:"anyOf"`
			} `json:"items"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	_ = json.Unmarshal(params.RequestedSchema, &schema)
	reqSet := make(map[string]bool, len(schema.Required))
	for _, r := range schema.Required {
		reqSet[r] = true
	}
	keys := make([]string, 0, len(schema.Properties))
	for k := range schema.Properties {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	fields := make([]QuestionField, 0, len(keys))
	propTypes := make(map[string]string, len(keys))
	for _, k := range keys {
		prop := schema.Properties[k]
		propTypes[k] = strings.ToLower(strings.TrimSpace(prop.Type))
		fTitle := strings.TrimSpace(prop.Title)
		if fTitle == "" {
			fTitle = k
		}
		fDesc := strings.TrimSpace(prop.Description)
		fType := "text"
		var opts []QuestionOption
		switch propTypes[k] {
		case "boolean":
			fType = "single"
			opts = []QuestionOption{{Value: "true", Label: "Yes"}, {Value: "false", Label: "No"}}
		case "array":
			fType = "multi"
			if prop.Items != nil {
				for _, opt := range prop.Items.AnyOf {
					lbl := strings.TrimSpace(opt.Title)
					if lbl == "" {
						lbl = opt.Const
					}
					opts = append(opts, QuestionOption{Value: opt.Const, Label: lbl})
				}
				if len(opts) == 0 {
					for _, val := range prop.Items.Enum {
						opts = append(opts, QuestionOption{Value: val, Label: val})
					}
				}
			}
		default:
			if len(prop.OneOf) > 0 {
				fType = "single"
				for _, opt := range prop.OneOf {
					lbl := strings.TrimSpace(opt.Title)
					if lbl == "" {
						lbl = opt.Const
					}
					opts = append(opts, QuestionOption{Value: opt.Const, Label: lbl})
				}
			} else if len(prop.Enum) > 0 {
				fType = "single"
				for i, val := range prop.Enum {
					lbl := val
					if i < len(prop.EnumNames) && strings.TrimSpace(prop.EnumNames[i]) != "" {
						lbl = prop.EnumNames[i]
					}
					opts = append(opts, QuestionOption{Value: val, Label: lbl})
				}
			}
		}
		fields = append(fields, QuestionField{
			Key:         k,
			Title:       fTitle,
			Description: fDesc,
			Type:        fType,
			Required:    reqSet[k],
			Default:     prop.Default,
			Options:     opts,
			Custom:      len(opts) == 0,
		})
	}
	if len(fields) == 0 {
		fTitle := strings.TrimSpace(params.Message)
		if fTitle == "" {
			fTitle = "Additional information needed"
		}
		fields = []QuestionField{{Key: "response", Title: fTitle, Type: "text", Required: true, Custom: true}}
	}
	resp, err := onQuestion(qCtx, QuestionRequest{ID: strings.TrimSpace(string(rawID)), Title: title, Fields: fields})
	if err != nil {
		reply(map[string]any{"action": "decline", "content": nil})
		return
	}
	if resp.Cancelled {
		reply(map[string]any{"action": "cancel", "content": nil})
		return
	}
	content := make(map[string]any, len(resp.Answers))
	for k, v := range resp.Answers {
		content[k] = coerceElicitationAnswer(propTypes[k], v)
	}
	reply(map[string]any{"action": "accept", "content": content})
}

func coerceElicitationAnswer(schemaType string, v any) any {
	switch schemaType {
	case "boolean":
		switch x := v.(type) {
		case bool:
			return x
		case string:
			if b, err := strconv.ParseBool(strings.TrimSpace(x)); err == nil {
				return b
			}
		}
	case "integer":
		if s, ok := v.(string); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				return n
			}
		}
	case "number":
		if s, ok := v.(string); ok {
			if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
				return f
			}
		}
	case "array":
		return toStringList(v)
	}
	return v
}

func codexApprovalDecision(decision string) string {
	switch decision {
	case "allow_once":
		return "accept"
	case "allow_always":
		return "acceptForSession"
	case "cancelled":
		return "cancel"
	default:
		return "decline"
	}
}
func toStringList(v any) []string {
	switch x := v.(type) {
	case nil:
		return []string{}
	case string:
		if strings.TrimSpace(x) == "" {
			return []string{}
		}
		return []string{x}
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		if s := strings.TrimSpace(fmt.Sprint(x)); s != "" {
			return []string{s}
		}
		return []string{}
	}
}
