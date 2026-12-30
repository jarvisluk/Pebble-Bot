package harness

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const defaultOpenCodeSteerTimeout = 3 * time.Second

func (h *OpenCodeHarness) effectiveSteerTimeout() time.Duration {
	if h != nil && h.steerTimeout > 0 {
		return h.steerTimeout
	}
	return defaultOpenCodeSteerTimeout
}

type ocDeltaEvent struct {
	ExecutionID string `json:"executionID"`
	Delta       string `json:"delta"`
}

func decodeOpenCodeDelta(raw json.RawMessage) ocDeltaEvent {
	if d, ok := decodeOpenCodeDeltaFast(raw); ok {
		return d
	}
	var d ocDeltaEvent
	_ = json.Unmarshal(raw, &d)
	return d
}

func (h *OpenCodeHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot := opts.Bot
	var srv *ocServer
	var acqInfo poolAcquireInfo
	var err error
	if h.needsIsolatedServer(opts) {
		var releaseServer func()
		if srv, releaseServer, acqInfo, err = h.acquireIsolatedServer(ctx, opts); err != nil {
			return nil, err
		}
		defer releaseServer()
	} else {
		opts = prependFirstTurnSystemPrompt(opts)
		if srv, acqInfo, err = h.ensureObserved(ctx); err != nil {
			return nil, err
		}
	}
	if bot.Model != "" {
		cached, ok := h.modelsCache.peek()
		if !ok || len(cached) == 0 {
			mctx, mcancel := context.WithTimeout(ctx, 2*time.Second)
			if fetched, ferr := h.fetchServerModels(mctx, srv); ferr == nil && len(fetched) > 0 {
				h.modelsCache.set(fetched)
				cached, ok = fetched, true
			}
			mcancel()
		}
		if ok && len(cached) > 0 {
			if resolved := ResolveModel(bot.Model, ResolveModelOptions{
				Available:         cached,
				ThoughtSeparators: "-:",
				Fallback:          ModelFallbackSameFamilyOrKeepCurrent,
				LogPrefix:         "opencode",
			}).ModelID; resolved != "" && resolved != bot.Model {
				bot.Model = resolved
				opts.Bot.Model = resolved
			}
		}
	}
	api, model, mode, targetAgent := h.apiClient(srv.baseURL, srv.password), modelRef(bot.Model), EffectivePermissionMode(opts), strings.TrimSpace(bot.Agent)
	zzSet(mode == config.PermissionModePlan, &targetAgent, "plan")
	createSession := func() (string, error) {
		title := "bot:" + bot.ID
		if opts.Ephemeral {
			title = "routine:" + bot.ID
		}
		body := map[string]any{"title": title, "location": map[string]string{"directory": bot.Workspace}}
		if model != nil {
			body["model"] = model
		}
		if targetAgent != "" {
			body["agent"] = targetAgent
		}
		var out struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if _, err := api.do(ctx, http.MethodPost, "/api/session", body, &out); err != nil {
			return "", fmt.Errorf("create opencode session: %w", err)
		}
		h.applied.Store(out.Data.ID, bot.Model)
		h.appliedAgent.Store(out.Data.ID, targetAgent)
		return out.Data.ID, nil
	}
	sessionOpenStart := time.Now()
	isCompactPrompt, sid := IsCompactCommand(opts.Prompt), opts.SessionID
	if opts.Ephemeral {
		sid = ""
	} else if sid != "" {
		if _, known := h.applied.Load(sid); !known {
			code, raw, err := api.doRaw(ctx, http.MethodGet, "/api/session/"+sid, nil)
			if code == http.StatusNotFound {
				h.applied.Delete(sid)
				h.appliedAgent.Delete(sid)
				h.sessionSrv.Delete(sid)
				if isCompactPrompt {
					return nil, fmt.Errorf("opencode compact for bot %q: %w", bot.ID, WrapSessionResumeUnavailable("opencode", sid, "http_404", err))
				}
				return nil, WrapSessionResumeUnavailable("opencode", sid, "http_404", err)
			}
			if err == nil && len(raw) > 0 {
				curModel, curAgent := parseOpenCodeSessionConfig(raw)
				if curModel != "" {
					if sameOpenCodeModelSpec(curModel, bot.Model) {
						h.applied.Store(sid, bot.Model)
					} else {
						h.applied.Store(sid, curModel)
					}
				}
				if curAgent != "" {
					if strings.EqualFold(curAgent, targetAgent) || (targetAgent == "" && strings.EqualFold(curAgent, "build")) {
						h.appliedAgent.Store(sid, targetAgent)
					} else {
						h.appliedAgent.Store(sid, curAgent)
					}
				}
			}
		}
	}
	if isCompactPrompt && sid == "" {
		return nil, fmt.Errorf("opencode compact for bot %q: no active session to compact", bot.ID)
	}
	if sid != "" {
		if prev, _ := h.applied.Load(sid); model != nil && prev != bot.Model {
			if code, err := api.do(ctx, http.MethodPost, "/api/session/"+sid+"/model", map[string]any{"model": model}, nil); err != nil {
				if code == http.StatusNotFound {
					h.applied.Delete(sid)
					h.appliedAgent.Delete(sid)
					h.sessionSrv.Delete(sid)
					if isCompactPrompt {
						return nil, fmt.Errorf("opencode compact for bot %q: %w", bot.ID, WrapSessionResumeUnavailable("opencode", sid, "http_404", err))
					}
					return nil, WrapSessionResumeUnavailable("opencode", sid, "http_404", err)
				}
				return nil, fmt.Errorf("switch model: %w", err)
			}
			h.applied.Store(sid, bot.Model)
		}
	}
	if sid != "" {
		prevAgentRaw, hasPrevAgent := h.appliedAgent.Load(sid)
		if prevAgent, _ := prevAgentRaw.(string); (hasPrevAgent && prevAgent != targetAgent) || (!hasPrevAgent && targetAgent != "") {
			agentToApply := targetAgent
			zzSet(agentToApply == "" && prevAgent == "plan", &agentToApply, "build")
			if agentToApply != "" {
				if code, err := api.do(ctx, http.MethodPost, "/api/session/"+sid+"/agent", map[string]any{"agent": agentToApply}, nil); err != nil {
					if code == http.StatusNotFound {
						h.applied.Delete(sid)
						h.appliedAgent.Delete(sid)
						h.sessionSrv.Delete(sid)
						if isCompactPrompt {
							return nil, fmt.Errorf("opencode compact for bot %q: %w", bot.ID, WrapSessionResumeUnavailable("opencode", sid, "http_404", err))
						}
						return nil, WrapSessionResumeUnavailable("opencode", sid, "http_404", err)
					}
					return nil, fmt.Errorf("switch agent: %w", err)
				}
				h.appliedAgent.Store(sid, targetAgent)
			} else {
				h.appliedAgent.Store(sid, targetAgent)
			}
		}
	}
	if sid == "" {
		var cerr error
		if sid, cerr = createSession(); cerr != nil {
			return nil, cerr
		}
	}
	if !opts.Ephemeral && sid != "" {
		h.sessionSrv.Store(sid, srv)
	}
	if opts.Ephemeral && sid != "" {
		defer func(ephemeralSID string) {
			h.applied.Delete(ephemeralSID)
			h.appliedAgent.Delete(ephemeralSID)
			h.sessionSrv.Delete(ephemeralSID)
			dctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = api.do(dctx, http.MethodDelete, "/api/session/"+ephemeralSID, nil, nil)
		}(sid)
	}
	sessionOpenMs := time.Since(sessionOpenStart).Milliseconds()
	anthropicProviderOverride := resolveOpenCodeAnthropicProvider(bot.Workspace, opts.ConfigWorkspace, opts.ExtraEnv, bot.Env)
	rewriteOpenCodeProvider := func(p string) string {
		p = strings.TrimSpace(p)
		if strings.EqualFold(p, "anthropic") && anthropicProviderOverride != "" {
			return anthropicProviderOverride
		}
		return p
	}
	initProv, initModel := splitProviderModel(bot.Model)
	partial, sub := &TurnResult{BotID: bot.ID, SessionID: sid, Provider: rewriteOpenCodeProvider(initProv), Model: initModel}, srv.subscribe(sid)
	applyPoolAcquireInfo(partial, opts.SessionID, acqInfo)
	if sessionOpenMs > 0 {
		ensureTurnTiming(partial).SessionOpenMs = sessionOpenMs
	}
	timing := newTurnTimingTracker(started)
	timing.setOnToolState(opts.OnToolState)
	defer func() { srv.unsubscribe(partial.SessionID, sub) }()
	sseResync, caps := srv.resyncChan(), h.MediaCapabilities()
	var ocFiles []map[string]any
	imgCount := 0
	for _, att := range opts.Attachments {
		if att.Path != "" {
			filePath := att.Path
			if att.Kind == "image" {
				imgCount++
				if imgCount <= caps.effectiveMaxImages() {
					filePath = prepareLocalImagePath(att, caps)
				}
			}
			ocFiles = append(ocFiles, map[string]any{"uri": "file://" + filePath, "name": att.Name})
		}
	}
	sendTurn := func(targetSID string) (bool, int, string, error) {
		if cmdName, cmdArgs, ok := ParseSlashCommand(opts.Prompt); ok {
			if strings.EqualFold(cmdName, "compact") {
				code, raw, err := api.doRaw(ctx, http.MethodPost, "/api/session/"+targetSID+"/compact", map[string]any{})
				if err != nil {
					return true, code, "", fmt.Errorf("compact session: %w", err)
				}
				return true, code, extractOpenCodeExecutionID(raw), nil
			}
			cmdBody := map[string]any{"name": cmdName, "text": cmdArgs}
			if len(ocFiles) > 0 {
				cmdBody["files"] = ocFiles
			}
			code, raw, err := api.doRaw(ctx, http.MethodPost, "/api/session/"+targetSID+"/command", cmdBody)
			if err != nil {
				if code == http.StatusBadRequest || code == http.StatusNotFound {
					promptBody := map[string]any{"text": AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps)}
					applyOpenCodeVariant(promptBody, bot)
					if len(ocFiles) > 0 {
						promptBody["files"] = ocFiles
					}
					pcode, praw, perr := api.doRaw(ctx, http.MethodPost, "/api/session/"+targetSID+"/prompt", promptBody)
					if perr != nil {
						return false, pcode, "", fmt.Errorf("send prompt: %w", perr)
					}
					return false, pcode, extractOpenCodeExecutionID(praw), nil
				}
				return false, code, "", fmt.Errorf("send command: %w", err)
			}
			return false, code, extractOpenCodeExecutionID(raw), nil
		}
		promptBody := map[string]any{"text": AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps)}
		applyOpenCodeVariant(promptBody, bot)
		if len(ocFiles) > 0 {
			promptBody["files"] = ocFiles
		}
		code, raw, err := api.doRaw(ctx, http.MethodPost, "/api/session/"+targetSID+"/prompt", promptBody)
		if err != nil {
			return false, code, "", fmt.Errorf("send prompt: %w", err)
		}
		return false, code, extractOpenCodeExecutionID(raw), nil
	}
	isCompact, code, turnExecID, err := sendTurn(sid)
	if err != nil && code == http.StatusNotFound {
		h.applied.Delete(sid)
		h.appliedAgent.Delete(sid)
		h.sessionSrv.Delete(sid)
		if opts.SessionID != "" && !opts.Ephemeral {
			return partial, WrapSessionResumeUnavailable("opencode", sid, "http_404", err)
		}
	}
	if err != nil {
		return partial, err
	}
	var texts, tools []string
	var lastStepText string
	var stepSealed, streamedText, needTextBreak bool
	var usage Usage
	var steerTracker steerReadTracker
	sawTurnActivity, sawToolUse := false, false
	finalText := func() string {
		if cur := strings.TrimSpace(strings.Join(texts, "\n")); cur != "" {
			return cur
		}
		return lastStepText
	}
	markStepBoundary := func() {
		if cur := strings.TrimSpace(strings.Join(texts, "\n")); cur != "" {
			lastStepText, stepSealed, needTextBreak = cur, true, true
		}
	}
	var formMu sync.Mutex
	activeForms := make(map[string]*activePermEntry)
	cancelAllForms := func() {
		formMu.Lock()
		for id, entry := range activeForms {
			entry.cancel()
			delete(activeForms, id)
		}
		formMu.Unlock()
	}
	defer cancelAllForms()
	var permMu sync.Mutex
	activePerms := make(map[string]*activePermEntry)
	cancelAllPerms := func() {
		permMu.Lock()
		for id, entry := range activePerms {
			entry.cancel()
			delete(activePerms, id)
		}
		permMu.Unlock()
	}
	defer cancelAllPerms()
	cancelForm := func(formID, msg string) {
		path := "/api/session/" + sid + "/form/" + url.PathEscape(formID)
		if msg != "" {
			path += "?message=" + url.QueryEscape(msg)
		}
		cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ccancel()
		_, _ = api.do(cctx, http.MethodDelete, path, nil, nil)
	}
	finishSuccess := func() *TurnResult {
		dur, text := time.Since(started), finalText()
		zzSet(isCompact && text == "", &text, "Session context compacted.")
		if usage.ContextWindowTokens == 0 {
			if cw := h.lookupModelContextWindow(partial.Provider, partial.Model, bot.Model); cw > 0 {
				usage.ContextWindowTokens = cw
			}
		}
		timing.applyTo(ctx, partial)
		return &TurnResult{BotID: bot.ID, SessionID: sid, Provider: rewriteOpenCodeProvider(partial.Provider), Model: partial.Model, Text: text, Tools: tools, DurationMs: dur.Milliseconds(), Duration: dur, Usage: usage, PoolReused: partial.PoolReused, PoolColdReason: partial.PoolColdReason, PoolEvictDetail: partial.PoolEvictDetail, Timing: partial.Timing}
	}
	handleEvent := func(evt ocEvent) (*TurnResult, error, bool) {
		if evt.Type == "session.text.delta" || evt.Type == "session.reasoning.delta" {
			delta := decodeOpenCodeDelta(evt.Data)
			if turnExecID != "" && delta.ExecutionID != "" && delta.ExecutionID != turnExecID {
				return nil, nil, false
			}
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			if delta.Delta != "" {
				timing.markFirstEvent()
				steerTracker.onAgentActivity("", opts.OnSteerConsumed)
				if evt.Type == "session.text.delta" {
					if streamedText = true; needTextBreak {
						if needTextBreak = false; opts.OnTextBreak != nil {
							opts.OnTextBreak()
						}
					}
					if opts.OnText != nil {
						opts.OnText(delta.Delta)
					}
				} else if opts.OnThought != nil {
					opts.OnThought(delta.Delta)
				}
			}
			return nil, nil, false
		}
		var d struct {
			ID            string         `json:"id"`
			RequestID     string         `json:"requestID"`
			ExecutionID   string         `json:"executionID"`
			Action        string         `json:"action"`
			Permission    string         `json:"permission"`
			Resources     []string       `json:"resources"`
			Patterns      []string       `json:"patterns"`
			Metadata      map[string]any `json:"metadata"`
			Message       string         `json:"message"`
			Title         string         `json:"title"`
			Delta         string         `json:"delta"`
			Text          string         `json:"text"`
			Name          string         `json:"name"`
			ProviderID    string         `json:"providerID"`
			ModelID       string         `json:"modelID"`
			ContextWindow int            `json:"contextWindow"`
			Todos         []ocTodoItem   `json:"todos"`
			Model         *struct {
				ProviderID    string `json:"providerID"`
				ID            string `json:"id"`
				ModelID       string `json:"modelID"`
				ContextWindow int    `json:"contextWindow"`
				Limit         *struct {
					Context int `json:"context"`
				} `json:"limit"`
			} `json:"model"`
			Cost   float64 `json:"cost"`
			Tokens *struct {
				Total     int `json:"total"`
				Input     int `json:"input"`
				Output    int `json:"output"`
				Reasoning int `json:"reasoning"`
				Cache     struct {
					Read        int `json:"read"`
					Write       int `json:"write"`
					Write1h     int `json:"write1h"`
					Write1H     int `json:"write_1h"`
					Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
				} `json:"cache"`
			} `json:"tokens"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Form *struct {
				ID     string `json:"id"`
				Title  string `json:"title"`
				Fields []struct {
					Key         string           `json:"key"`
					Title       string           `json:"title"`
					Description string           `json:"description"`
					Type        string           `json:"type"`
					Required    bool             `json:"required"`
					Hidden      bool             `json:"hidden"`
					Placeholder string           `json:"placeholder"`
					Default     any              `json:"default"`
					Options     []QuestionOption `json:"options"`
					Custom      bool             `json:"custom"`
				} `json:"fields"`
			} `json:"form"`
		}
		if _ = json.Unmarshal(evt.Data, &d); turnExecID != "" && d.ExecutionID != "" && d.ExecutionID != turnExecID {
			return nil, nil, false
		}
		switch evt.Type {
		case "session.text.delta":
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			if d.Delta != "" {
				timing.markFirstEvent()
				steerTracker.onAgentActivity("", opts.OnSteerConsumed)
				if streamedText = true; needTextBreak {
					if needTextBreak = false; opts.OnTextBreak != nil {
						opts.OnTextBreak()
					}
				}
				if opts.OnText != nil {
					opts.OnText(d.Delta)
				}
			}
		case "session.reasoning.delta":
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			if d.Delta != "" {
				timing.markFirstEvent()
				steerTracker.onAgentActivity("", opts.OnSteerConsumed)
				if opts.OnThought != nil {
					opts.OnThought(d.Delta)
				}
			}
		case "session.text.ended":
			TouchTurnTimeout(ctx)
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			steerTracker.markStepBoundary()
			if t := strings.TrimSpace(d.Text); t != "" {
				timing.markFirstEvent()
				if stepSealed {
					texts, stepSealed = nil, false
				}
				texts = append(texts, t)
			}
		case "session.tool.input.started":
			sawTurnActivity, sawToolUse = true, true
			h.clearPendingInterrupt(sid)
			name := NormalizeToolDisplayName(d.Name)
			timing.onToolStartNamed(cmp.Or(strings.TrimSpace(d.ID), strings.TrimSpace(d.RequestID)), name)
			steerTracker.onAgentActivity("", opts.OnSteerConsumed)
			markStepBoundary()
			if name != "" {
				tools = append(tools, name)
				partial.Tools = tools
				if opts.OnToolUse != nil {
					opts.OnToolUse(name)
				}
			}
		case "session.tool.output", "session.tool.completed", "session.tool.success", "session.tool.failed":
			TouchTurnTimeout(ctx)
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			timing.onToolEnd(cmp.Or(strings.TrimSpace(d.ID), strings.TrimSpace(d.RequestID)))
			steerTracker.markToolClosed("")
		case "todo.updated", "session.todo.updated":
			sawTurnActivity = true
			emitOpenCodeTodos(d.Todos, opts.OnPlan)
		case "session.step.ended":
			TouchTurnTimeout(ctx)
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			markStepBoundary()
			steerTracker.markStepBoundary()
			usage.CostUSD += d.Cost
			if d.ContextWindow > 0 {
				usage.ContextWindowTokens = d.ContextWindow
			}
			if p := strings.TrimSpace(d.ProviderID); p != "" {
				partial.Provider = rewriteOpenCodeProvider(p)
			}
			if m := strings.TrimSpace(d.ModelID); m != "" {
				partial.Model = m
			}
			if d.Model != nil {
				if p := strings.TrimSpace(d.Model.ProviderID); p != "" {
					partial.Provider = rewriteOpenCodeProvider(p)
				}
				if m := strings.TrimSpace(d.Model.ModelID); m != "" {
					partial.Model = m
				} else if m := strings.TrimSpace(d.Model.ID); m != "" {
					partial.Model = m
				}
				if d.Model.ContextWindow > 0 {
					usage.ContextWindowTokens = d.Model.ContextWindow
				} else if d.Model.Limit != nil && d.Model.Limit.Context > 0 {
					usage.ContextWindowTokens = d.Model.Limit.Context
				}
			}
			if d.Tokens != nil && (d.Tokens.Input > 0 || d.Tokens.Cache.Read > 0 || d.Tokens.Cache.Write > 0) {
				if openCodeTokensInputIncludesCache(partial.Provider, partial.Model, d.Tokens.Total, d.Tokens.Input, d.Tokens.Output, d.Tokens.Cache.Read, d.Tokens.Cache.Write, d.Tokens.Reasoning) {
					usage.InputIncludesCache = true
				}
				w1h := clampCacheWrite1h(d.Tokens.Cache.Write, d.Tokens.Cache.Write1h, d.Tokens.Cache.Write1H, d.Tokens.Cache.Ephemeral1h)
				usage.RecordStepWithCacheTTL(d.Tokens.Input, d.Tokens.Output, d.Tokens.Cache.Read, d.Tokens.Cache.Write, w1h)
				if opts.OnUsage != nil {
					if ctxTok := usage.ContextTokens(); ctxTok > 0 {
						opts.OnUsage(ctxTok, usage.ContextWindowTokens)
					}
				}
			}
		case "permission.asked":
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			permID := d.ID
			if permID == "" {
				return nil, nil, false
			}
			action := strings.TrimSpace(d.Action)
			zzSet(action == "", &action, strings.TrimSpace(d.Permission))
			resources := d.Resources
			if len(resources) == 0 {
				resources = d.Patterns
			}
			rawInput := make(map[string]any, len(d.Metadata)+2)
			for k, v := range d.Metadata {
				rawInput[k] = v
			}
			if len(resources) > 0 {
				rawInput["resources"] = resources
			}
			if strings.TrimSpace(d.Message) != "" {
				rawInput["message"] = d.Message
			}
			toolName := action
			toolName = cmp.Or(toolName, "tool")
			summary := strings.TrimSpace(strings.Join(resources, ", "))
			zzSet(summary == "", &summary, strings.TrimSpace(d.Message))
			zzSet(summary == "", &summary, strings.TrimSpace(d.Title))
			title := strings.TrimSpace(d.Title)
			zzSet(title == "", &title, strings.TrimSpace(d.Message))
			title = cmp.Or(title, toolName)
			req := PermissionRequest{ID: permID, ToolName: toolName, Kind: NormalizeToolKind(action, toolName), Title: title, Summary: summary, RawInput: rawInput, Options: StandardPermissionOptions(true)}
			pCtx, pCancel := context.WithCancel(ctx)
			permEntry := &activePermEntry{cancel: pCancel}
			permMu.Lock()
			if prev, exists := activePerms[permID]; exists {
				prev.cancel()
			}
			activePerms[permID] = permEntry
			permMu.Unlock()
			go func() {
				defer pCancel()
				resp := ResolveApprovalDecision(pCtx, opts, req)
				permMu.Lock()
				if activePerms[permID] == permEntry {
					delete(activePerms, permID)
				}
				permMu.Unlock()
				if pCtx.Err() != nil && ctx.Err() == nil {
					return
				}
				decision := "reject"
				var msg string
				switch resp.Decision {
				case "allow_once":
					decision = "once"
				case "allow_always":
					decision = "always"
				case "cancelled":
					decision = "reject"
					msg = "Approval prompt was interrupted transiently (not denied by the user); retry the action or ask the user via a card if confirmation is still needed"
					if r := strings.TrimSpace(resp.Reason); r != "" {
						msg = r + " (transient interruption, not denied by user; retry or ask the user via a card)"
					}
				default:
					msg = strings.TrimSpace(resp.Reason)
				}
				body := map[string]any{"decision": decision}
				if decision == "reject" && msg != "" {
					body["message"] = msg
				}
				rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, _ = api.do(rctx, http.MethodPost, "/api/session/"+sid+"/permission/"+url.PathEscape(permID)+"/reply", body, nil)
				rcancel()
			}()
		case "permission.replied":
			targetID := strings.TrimSpace(d.RequestID)
			zzSet(targetID == "", &targetID, strings.TrimSpace(d.ID))
			if targetID != "" {
				permMu.Lock()
				if entry, ok := activePerms[targetID]; ok {
					entry.cancel()
					delete(activePerms, targetID)
				}
				permMu.Unlock()
			}
		case "form.created":
			sawTurnActivity = true
			h.clearPendingInterrupt(sid)
			if d.Form == nil || d.Form.ID == "" {
				return nil, nil, false
			}
			fields := make([]QuestionField, 0, len(d.Form.Fields))
			for _, f := range d.Form.Fields {
				if f.Hidden || f.Type == "external" {
					continue
				}
				fields = append(fields, QuestionField{Key: f.Key, Title: f.Title, Description: f.Description, Type: f.Type, Required: f.Required, Placeholder: f.Placeholder, Default: f.Default, Options: f.Options, Custom: f.Custom})
			}
			if opts.OnQuestion == nil {
				go cancelForm(d.Form.ID, "non-interactive")
				return nil, nil, false
			}
			if len(fields) == 0 {
				title := cmp.Or(strings.TrimSpace(d.Form.Title), "Additional information needed")
				fields = []QuestionField{{Key: "answer", Title: title, Type: "text", Required: true, Custom: true}}
			}
			qCtx, qCancel := context.WithCancel(ctx)
			formID, formTitle, formEntry := d.Form.ID, d.Form.Title, &activePermEntry{cancel: qCancel}
			formMu.Lock()
			if prev, ok := activeForms[formID]; ok {
				prev.cancel()
			}
			activeForms[formID] = formEntry
			formMu.Unlock()
			go func() {
				defer qCancel()
				resp, err := opts.OnQuestion(qCtx, QuestionRequest{ID: formID, Title: formTitle, Fields: fields})
				formMu.Lock()
				if activeForms[formID] == formEntry {
					delete(activeForms, formID)
				}
				formMu.Unlock()
				if qCtx.Err() != nil {
					if ctx.Err() != nil {
						cancelForm(formID, "interrupted")
					}
					return
				}
				if err != nil || resp.Cancelled {
					cancelForm(formID, resp.Message)
					return
				}
				_, _ = api.do(ctx, http.MethodPost, "/api/session/"+sid+"/form/"+url.PathEscape(formID)+"/reply", map[string]any{"answer": resp.Answers}, nil)
			}()
		case "form.replied", "form.cancelled":
			targetFormID := strings.TrimSpace(d.ID)
			if targetFormID == "" && d.Form != nil {
				targetFormID = strings.TrimSpace(d.Form.ID)
			}
			zzSet(targetFormID == "", &targetFormID, strings.TrimSpace(d.RequestID))
			if targetFormID != "" {
				formMu.Lock()
				if entry, ok := activeForms[targetFormID]; ok {
					entry.cancel()
					delete(activeForms, targetFormID)
				}
				formMu.Unlock()
			}
		case "session.execution.failed":
			h.clearPendingInterrupt(sid)
			partial.Text = finalText()
			timing.applyTo(ctx, partial)
			msg := "unknown error"
			if d.Error != nil && d.Error.Message != "" {
				msg = d.Error.Message
			}
			return partial, fmt.Errorf("opencode failed for bot %q: %s", bot.ID, msg), true
		case "session.execution.interrupted":
			if ctx.Err() == nil && !sawTurnActivity && h.consumePendingInterrupt(sid) {
				return nil, nil, false
			}
			partial.Text = finalText()
			timing.applyTo(ctx, partial)
			return partial, fmt.Errorf("bot %q interrupted", bot.ID), true
		case "session.execution.succeeded":
			h.clearPendingInterrupt(sid)
			return finishSuccess(), nil, true
		}
		return nil, nil, false
	}
	drainBuffered := func() (*TurnResult, error, bool) {
		for {
			select {
			case evt := <-sub.events:
				if r, e, done := handleEvent(evt); done {
					return r, e, true
				}
			default:
				return nil, nil, false
			}
		}
	}
	checkStatusOnResync := func() (*TurnResult, error, bool) {
		if r, e, done := drainBuffered(); done {
			return r, e, true
		}
		if srv.isDown() {
			partial.Text = finalText()
			return partial, fmt.Errorf("opencode server stopped for bot %q", bot.ID), true
		}
		statusCtx, statusCancel := context.WithTimeout(ctx, 5*time.Second)
		code, raw, err := api.doRaw(statusCtx, http.MethodGet, "/api/session/"+sid, nil)
		statusCancel()
		if ctx.Err() != nil {
			return nil, nil, false
		}
		if code == http.StatusNotFound {
			partial.Text = finalText()
			return partial, fmt.Errorf("opencode session %q lost after event stream disconnect", sid), true
		}
		if err != nil && code == 0 {
			partial.Text = finalText()
			return partial, fmt.Errorf("opencode server unreachable for bot %q: %w", bot.ID, err), true
		}
		if err != nil || len(raw) == 0 {
			return nil, nil, false
		}
		state, errMsg := parseOpenCodeSessionStatus(raw)
		switch state {
		case "failed":
			h.clearPendingInterrupt(sid)
			partial.Text = finalText()
			errMsg = cmp.Or(errMsg, "unknown error")
			return partial, fmt.Errorf("opencode failed for bot %q: %s", bot.ID, errMsg), true
		case "interrupted":
			if ctx.Err() == nil && !sawTurnActivity && h.consumePendingInterrupt(sid) {
				return nil, nil, false
			}
			partial.Text = finalText()
			return partial, fmt.Errorf("bot %q interrupted", bot.ID), true
		case "idle":
			if r, e, done := drainBuffered(); done {
				return r, e, true
			}
			if isCompact {
				h.clearPendingInterrupt(sid)
				return finishSuccess(), nil, true
			}
			msgCtx, msgCancel := context.WithTimeout(ctx, 5*time.Second)
			fetched, fetchedOK := fetchLatestOpenCodeAssistantMessage(msgCtx, api, sid, turnExecID, started)
			msgCancel()
			if ctx.Err() != nil {
				return nil, nil, false
			}
			if !sawTurnActivity {
				if !fetchedOK || !fetched.verifiedForTurn || fetched.text == "" {
					return nil, nil, false
				}
				texts, stepSealed = []string{fetched.text}, false
				applyFetchedOpenCodeMeta(partial, &usage, fetched, sawToolUse)
				h.clearPendingInterrupt(sid)
				return finishSuccess(), nil, true
			}
			if fetchedOK && fetched.text != "" {
				texts, stepSealed = []string{fetched.text}, false
				applyFetchedOpenCodeMeta(partial, &usage, fetched, sawToolUse)
				h.clearPendingInterrupt(sid)
				return finishSuccess(), nil, true
			}
			if finalText() != "" {
				h.clearPendingInterrupt(sid)
				return finishSuccess(), nil, true
			}
			partial.Text = finalText()
			return partial, fmt.Errorf("opencode turn for bot %q lost final output after event stream disconnect", bot.ID), true
		default:
			return nil, nil, false
		}
	}
	turnLoopCtx, cancelTurnLoop := context.WithCancel(ctx)
	defer cancelTurnLoop()
	steerDoneCh := make(chan bool)
	inFlightSteers := 0
	steerCh := opts.SteerCh
	zzSet(isCompact || opts.isTextOnly(), &steerCh, nil)
	for {
		select {
		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			inFlightSteers++
			steerTracker.begin(nil, "")
			markStepBoundary()
			zzSet(streamedText || len(texts) > 0 || lastStepText != "", &needTextBreak, true)
			go func(r SteerRequest) {
				var sFiles []map[string]any
				sImgCount := 0
				for _, att := range r.Attachments {
					if att.Path != "" {
						filePath := att.Path
						if att.Kind == "image" {
							sImgCount++
							if sImgCount <= caps.effectiveMaxImages() {
								filePath = prepareLocalImagePath(att, caps)
							}
						}
						sFiles = append(sFiles, map[string]any{"uri": "file://" + filePath, "name": att.Name})
					}
				}
				steerBody := map[string]any{"text": AppendAttachmentContextWithCaps(r.Prompt, r.Attachments, caps)}
				applyOpenCodeVariant(steerBody, bot)
				if len(sFiles) > 0 {
					steerBody["files"] = sFiles
				}
				sctx, scancel := context.WithTimeout(ctx, h.effectiveSteerTimeout())
				_, _, steerErr := api.doRaw(sctx, http.MethodPost, "/api/session/"+sid+"/prompt", steerBody)
				scancel()
				resErr := steerErr
				if resErr != nil && ctx.Err() == nil && (sctx.Err() == context.DeadlineExceeded || turnLoopCtx.Err() != nil) {
					resErr = ErrSteerTurnInactive
				}
				select {
				case steerDoneCh <- (resErr == nil):
				case <-turnLoopCtx.Done():
				}
				if r.ResultCh != nil {
					select {
					case r.ResultCh <- resErr:
					default:
					}
				}
			}(req)
		case ok := <-steerDoneCh:
			if inFlightSteers > 0 {
				inFlightSteers--
			}
			if !ok && inFlightSteers == 0 {
				steerTracker.reset()
			}
		case <-srv.down:
			cancelTurnLoop()
			cancelAllForms()
			cancelAllPerms()
			partial.Text = finalText()
			timing.applyTo(ctx, partial)
			return partial, fmt.Errorf("opencode server stopped for bot %q", bot.ID)
		case <-ctx.Done():
			cancelTurnLoop()
			cancelAllForms()
			cancelAllPerms()
			partial.Text = finalText()
			timing.applyTo(ctx, partial)
			ictx, icancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = api.do(ictx, http.MethodPost, "/api/session/"+sid+"/interrupt", nil, nil)
			icancel()
			sawTerminal, ackTimer := false, time.NewTimer(h.effectiveInterruptWait())
		waitAck:
			for {
				select {
				case evt := <-sub.events:
					if evt.Type == "session.execution.interrupted" || evt.Type == "session.execution.succeeded" || evt.Type == "session.execution.failed" {
						var d struct {
							ExecutionID string `json:"executionID"`
						}
						if _ = json.Unmarshal(evt.Data, &d); turnExecID != "" && d.ExecutionID != "" && d.ExecutionID != turnExecID {
							continue
						}
						sawTerminal = true
						break waitAck
					}
				case <-srv.down:
					sawTerminal = true
					break waitAck
				case <-ackTimer.C:
					break waitAck
				}
			}
			ackTimer.Stop()
			if sawTerminal {
				h.clearPendingInterrupt(sid)
			} else {
				h.markPendingInterrupt(sid)
			}
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		case <-sseResync:
			sseResync = srv.resyncChan()
			if r, e, done := checkStatusOnResync(); done {
				return r, e
			}
		case <-sub.resync:
			if r, e, done := checkStatusOnResync(); done {
				return r, e
			}
		case evt := <-sub.events:
			if r, e, done := handleEvent(evt); done {
				return r, e
			}
		}
	}
}
func extractOpenCodeExecutionID(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var doc struct {
		ExecutionID string `json:"executionID"`
		Data        *struct {
			ExecutionID string `json:"executionID"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	if s := strings.TrimSpace(doc.ExecutionID); s != "" {
		return s
	}
	if doc.Data != nil {
		return strings.TrimSpace(doc.Data.ExecutionID)
	}
	return ""
}
func applyOpenCodeVariant(body map[string]any, bot config.BotConfig) {
	if body == nil {
		return
	}
	if effort := strings.ToLower(modelOptionValue(bot.ModelOptions, ModelOptionIDEffort, ModelOptionIDThoughtLevel)); effort != "" {
		body["variant"] = effort
	}
}
func parseOpenCodeSessionConfig(raw []byte) (modelSpec, agent string) {
	type sessionPayload struct {
		Model      json.RawMessage `json:"model"`
		ProviderID string          `json:"providerID"`
		ModelID    string          `json:"modelID"`
		Agent      string          `json:"agent"`
		AgentID    string          `json:"agentID"`
	}
	var doc struct {
		sessionPayload
		Data *sessionPayload `json:"data"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return "", ""
	}
	p := doc.sessionPayload
	if doc.Data != nil {
		p = *doc.Data
	}
	agent = strings.TrimSpace(p.Agent)
	if agent == "" {
		agent = strings.TrimSpace(p.AgentID)
	}
	if len(p.Model) > 0 {
		var s string
		if json.Unmarshal(p.Model, &s) == nil && strings.TrimSpace(s) != "" {
			modelSpec = strings.TrimSpace(s)
		} else {
			var obj struct {
				ProviderID      string `json:"providerID"`
				ProviderIDSnake string `json:"provider_id"`
				ModelID         string `json:"modelID"`
				ModelIDSnake    string `json:"model_id"`
			}
			if json.Unmarshal(p.Model, &obj) == nil {
				prov := cmp.Or(strings.TrimSpace(obj.ProviderID), strings.TrimSpace(obj.ProviderIDSnake))
				mod := cmp.Or(strings.TrimSpace(obj.ModelID), strings.TrimSpace(obj.ModelIDSnake))
				if prov != "" && mod != "" {
					modelSpec = prov + "/" + mod
				} else if mod != "" {
					modelSpec = mod
				}
			}
		}
	}
	if modelSpec == "" {
		prov, mod := strings.TrimSpace(p.ProviderID), strings.TrimSpace(p.ModelID)
		if prov != "" && mod != "" {
			modelSpec = prov + "/" + mod
		} else if mod != "" {
			modelSpec = mod
		}
	}
	return modelSpec, agent
}
func sameOpenCodeModelSpec(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	if strings.EqualFold(a, b) {
		return true
	}
	ra, rb := modelRef(a), modelRef(b)
	if ra == nil || rb == nil {
		return false
	}
	pa, ma := strings.TrimSpace(ra["providerID"]), strings.TrimSpace(ra["modelID"])
	pb, mb := strings.TrimSpace(rb["providerID"]), strings.TrimSpace(rb["modelID"])
	if !strings.EqualFold(ma, mb) {
		return false
	}
	if pa != "" && pb != "" {
		return strings.EqualFold(pa, pb)
	}
	return true
}
func parseOpenCodeSessionStatus(raw []byte) (state string, errMsg string) {
	type payload struct {
		Status          string `json:"status"`
		State           string `json:"state"`
		ExecutionStatus string `json:"executionStatus"`
		Busy            *bool  `json:"busy"`
		Running         *bool  `json:"running"`
		Error           *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	var doc struct {
		payload
		Data *payload `json:"data"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return "", ""
	}
	p := doc.payload
	if doc.Data != nil {
		p = *doc.Data
	}
	if p.Error != nil {
		errMsg = strings.TrimSpace(p.Error.Message)
	}
	rawState := strings.ToLower(strings.TrimSpace(p.ExecutionStatus))
	zzSet(rawState == "", &rawState, strings.ToLower(strings.TrimSpace(p.Status)))
	zzSet(rawState == "", &rawState, strings.ToLower(strings.TrimSpace(p.State)))
	switch rawState {
	case "idle", "completed", "succeeded", "done", "ready":
		return "idle", errMsg
	case "failed", "error":
		return "failed", errMsg
	case "interrupted", "cancelled", "canceled":
		return "interrupted", errMsg
	case "running", "busy", "in_progress", "pending":
		return "running", errMsg
	}
	if p.Busy != nil {
		if *p.Busy {
			return "running", errMsg
		}
		return "idle", errMsg
	}
	if p.Running != nil {
		if *p.Running {
			return "running", errMsg
		}
		return "idle", errMsg
	}
	return "", errMsg
}

func clampCacheWrite1h(cacheWrite int, candidates ...int) int {
	w := 0
	for _, c := range candidates {
		if c > 0 {
			w = c
			break
		}
	}
	if w <= 0 {
		return 0
	}
	if cacheWrite > 0 && w > cacheWrite {
		return cacheWrite
	}
	return w
}

func isCleanLowerASCII(s string) bool {
	n := len(s)
	if n == 0 {
		return true
	}
	if s[0] <= ' ' || s[n-1] <= ' ' {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 0x80 || (c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func openCodeProviderInputIncludesCache(provider, model string) bool {
	p := provider
	if !isCleanLowerASCII(p) {
		p = strings.ToLower(strings.TrimSpace(p))
	}
	m := model
	if !isCleanLowerASCII(m) {
		m = strings.ToLower(strings.TrimSpace(m))
	}
	if p == "anthropic" || strings.Contains(p, "anthropic") || strings.Contains(m, "claude") {
		return false
	}
	switch p {
	case "openai", "codex", "google", "gemini", "deepseek", "xai", "grok", "azure":
		return true
	}
	switch {
	case strings.Contains(p, "openai"), strings.Contains(p, "codex"), strings.Contains(p, "google"), strings.Contains(p, "gemini"), strings.Contains(p, "deepseek"), strings.Contains(p, "xai"), strings.Contains(p, "grok"), strings.Contains(p, "azure"):
		return true
	case strings.HasPrefix(m, "gpt-"), strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"), strings.Contains(m, "gemini"), strings.Contains(m, "deepseek"), strings.Contains(m, "grok"):
		return true
	default:
		return false
	}
}

func openCodeTokensInputIncludesCache(provider, model string, total, input, output, cacheRead, cacheWrite, reasoning int) bool {
	if cacheRead <= 0 && cacheWrite <= 0 {
		return false
	}
	if total > 0 {
		return acpInputIncludesCache(total, input, output, cacheRead, cacheWrite, reasoning)
	}
	if cacheRead > 0 && input < cacheRead {
		return false
	}
	if openCodeProviderInputIncludesCache(provider, model) && input >= cacheRead+cacheWrite {
		return true
	}
	return false
}

type ocFetchedMessage struct {
	text, providerID, modelID                                                    string
	cost                                                                         float64
	hasTokens                                                                    bool
	totalTokens, inputTokens, outputTokens, reasoningTokens                      int
	cacheRead, cacheWrite, cacheWrite1h                                          int
	verifiedForTurn                                                              bool
}

func applyFetchedOpenCodeMeta(partial *TurnResult, usage *Usage, m ocFetchedMessage, sawToolUse bool) {
	if partial != nil {
		if m.providerID != "" {
			partial.Provider = m.providerID
		}
		if m.modelID != "" {
			partial.Model = m.modelID
		}
	}
	if usage != nil && usage.Steps == 0 {
		if m.cost > 0 && usage.CostUSD == 0 {
			usage.CostUSD = m.cost
		}
		if m.hasTokens && (m.inputTokens > 0 || m.cacheRead > 0 || m.cacheWrite > 0) {
			prov, mod := m.providerID, m.modelID
			if partial != nil {
				if prov == "" {
					prov = partial.Provider
				}
				if mod == "" {
					mod = partial.Model
				}
			}
			if openCodeTokensInputIncludesCache(prov, mod, m.totalTokens, m.inputTokens, m.outputTokens, m.cacheRead, m.cacheWrite, m.reasoningTokens) {
				usage.InputIncludesCache = true
			}
			if sawToolUse {
				usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens, usage.CacheWrite1hTokens, usage.AggregatedOnly = m.inputTokens, m.outputTokens, m.cacheRead, m.cacheWrite, m.cacheWrite1h, true
			} else {
				usage.RecordStepWithCacheTTL(m.inputTokens, m.outputTokens, m.cacheRead, m.cacheWrite, m.cacheWrite1h)
			}
		}
	}
}
func fetchLatestOpenCodeAssistantMessage(ctx context.Context, api *ocAPI, sid, turnExecID string, started time.Time) (ocFetchedMessage, bool) {
	code, raw, err := api.doRaw(ctx, http.MethodGet, "/api/session/"+url.PathEscape(sid)+"/message", nil)
	if err != nil || code < 200 || code >= 300 || len(raw) == 0 {
		return ocFetchedMessage{}, false
	}
	return parseLatestOpenCodeAssistantMessage(raw, turnExecID, started)
}
func parseLatestOpenCodeAssistantMessage(raw []byte, turnExecID string, started time.Time) (ocFetchedMessage, bool) {
	type ocTokens struct {
		Total     int `json:"total"`
		Input     int `json:"input"`
		Output    int `json:"output"`
		Reasoning int `json:"reasoning"`
		Cache     struct {
			Read        int `json:"read"`
			Write       int `json:"write"`
			Write1h     int `json:"write1h"`
			Write1H     int `json:"write_1h"`
			Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
		} `json:"cache"`
	}
	type ocPart struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	type ocMsgMeta struct {
		Role        string    `json:"role"`
		ExecutionID string    `json:"executionID"`
		ProviderID  string    `json:"providerID"`
		ModelID     string    `json:"modelID"`
		Cost        float64   `json:"cost"`
		Tokens      *ocTokens `json:"tokens"`
		CreatedAt   any       `json:"createdAt"`
		Time        *struct {
			Created   any `json:"created"`
			Completed any `json:"completed"`
		} `json:"time"`
	}
	type ocMsgEntry struct {
		ocMsgMeta
		Info    *ocMsgMeta `json:"info"`
		Text    string     `json:"text"`
		Content string     `json:"content"`
		Parts   []ocPart   `json:"parts"`
	}
	items, ok := decodeOpenCodeDataList[ocMsgEntry](raw)
	if !ok || len(items) == 0 {
		return ocFetchedMessage{}, false
	}
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		meta := it.ocMsgMeta
		if it.Info != nil {
			meta = *it.Info
		}
		if !strings.EqualFold(strings.TrimSpace(meta.Role), "assistant") {
			continue
		}
		execID := strings.TrimSpace(meta.ExecutionID)
		if turnExecID != "" && execID != "" && execID != turnExecID {
			continue
		}
		var textParts []string
		for _, p := range it.Parts {
			if (p.Type == "" || p.Type == "text") && strings.TrimSpace(p.Text) != "" {
				textParts = append(textParts, strings.TrimSpace(p.Text))
			}
		}
		text := strings.Join(textParts, "\n")
		zzSet(text == "", &text, strings.TrimSpace(it.Text))
		zzSet(text == "", &text, strings.TrimSpace(it.Content))
		verified := false
		if turnExecID != "" && execID == turnExecID {
			verified = true
		} else {
			var tsVal any = meta.CreatedAt
			if meta.Time != nil {
				if meta.Time.Completed != nil {
					tsVal = meta.Time.Completed
				} else if meta.Time.Created != nil {
					tsVal = meta.Time.Created
				}
			}
			if msgTime, ok := parseOpenCodeTimestamp(tsVal); ok && !started.IsZero() && !msgTime.Before(started.Add(-250*time.Millisecond)) {
				verified = true
			}
		}
		out := ocFetchedMessage{text: text, providerID: strings.TrimSpace(meta.ProviderID), modelID: strings.TrimSpace(meta.ModelID), cost: meta.Cost, verifiedForTurn: verified}
		if meta.Tokens != nil {
			out.hasTokens = true
			out.totalTokens = meta.Tokens.Total
			out.inputTokens = meta.Tokens.Input
			out.outputTokens = meta.Tokens.Output
			out.reasoningTokens = meta.Tokens.Reasoning
			out.cacheRead = meta.Tokens.Cache.Read
			out.cacheWrite = meta.Tokens.Cache.Write
			out.cacheWrite1h = clampCacheWrite1h(meta.Tokens.Cache.Write, meta.Tokens.Cache.Write1h, meta.Tokens.Cache.Write1H, meta.Tokens.Cache.Ephemeral1h)
		}
		return out, true
	}
	return ocFetchedMessage{}, false
}
func parseOpenCodeTimestamp(v any) (time.Time, bool) {
	switch x := v.(type) {
	case float64:
		if x <= 0 {
			return time.Time{}, false
		}
		if x > 1e12 {
			return time.UnixMilli(int64(x)), true
		}
		return time.Unix(int64(x), 0), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return time.Time{}, false
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, true
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

type ocTodoItem struct {
	Content    string `json:"content"`
	Title      string `json:"title"`
	ActiveForm string `json:"activeForm"`
	Status     string `json:"status"`
	Completed  bool   `json:"completed"`
}

func emitOpenCodeTodos(todos []ocTodoItem, onPlan func(PlanProgress)) {
	if onPlan == nil || len(todos) == 0 {
		return
	}
	var done int
	var current string
	for _, item := range todos {
		status := strings.ToLower(strings.TrimSpace(item.Status))
		if item.Completed || status == "completed" || status == "done" {
			done++
			continue
		}
		if current == "" && (status == "in_progress" || status == "in-progress" || status == "running" || status == "active") {
			for _, cand := range []string{item.ActiveForm, item.Content, item.Title} {
				if s := strings.TrimSpace(cand); s != "" {
					current = s
					break
				}
			}
		}
	}
	onPlan(PlanProgress{Done: done, Total: len(todos), Current: current})
}
func (h *OpenCodeHarness) CleanupSession(ctx context.Context, sessionID string) error {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return nil
	}
	h.applied.Delete(sessionID)
	h.appliedAgent.Delete(sessionID)
	if rawSrv, ok := h.sessionSrv.LoadAndDelete(sessionID); ok {
		if srv, ok := rawSrv.(*ocServer); ok && srv != nil && !srv.isDown() {
			api := h.apiClient(srv.baseURL, srv.password)
			_, err := api.do(ctx, http.MethodDelete, "/api/session/"+sessionID, nil, nil)
			return err
		}
	}
	h.mu.Lock()
	ready := h.server != nil || h.external != ""
	h.mu.Unlock()
	if !ready {
		return nil
	}
	srv, err := h.ensure(ctx)
	if err != nil {
		return err
	}
	api := h.apiClient(srv.baseURL, srv.password)
	_, err = api.do(ctx, http.MethodDelete, "/api/session/"+sessionID, nil, nil)
	return err
}
func modelRef(model string) map[string]string {
	provider, id, ok := strings.Cut(model, "/")
	if !ok || provider == "" || id == "" {
		return nil
	}
	return map[string]string{"providerID": provider, "id": id}
}
func readOpenCodeAnthropicBaseURL(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	var doc struct {
		Provider map[string]struct {
			Options struct {
				BaseURL string `json:"baseURL"`
			} `json:"options"`
		} `json:"provider"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Provider) == 0 {
		return ""
	}
	for k, cfg := range doc.Provider {
		if strings.EqualFold(strings.TrimSpace(k), "anthropic") {
			if base := strings.TrimSpace(cfg.Options.BaseURL); base != "" {
				return base
			}
		}
	}
	return ""
}
func resolveOpenCodeAnthropicProvider(workspace, configWorkspace string, envMaps ...map[string]string) string {
	candidates := make([]string, 0, 3)
	if ws := strings.TrimSpace(workspace); ws != "" {
		candidates = append(candidates, filepath.Join(ws, "opencode.json"))
	}
	if cws := strings.TrimSpace(configWorkspace); cws != "" && cws != strings.TrimSpace(workspace) {
		candidates = append(candidates, filepath.Join(cws, "opencode.json"))
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		candidates = append(candidates, filepath.Join(xdg, "opencode", "opencode.json"))
	} else if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		candidates = append(candidates, filepath.Join(home, ".config", "opencode", "opencode.json"))
	}
	for _, p := range candidates {
		if base := readOpenCodeAnthropicBaseURL(p); base != "" {
			return providerFromURLValue(base, "anthropic", "anthropic.com")
		}
	}
	if raw := lookupEnvMaps("ANTHROPIC_BASE_URL", envMaps...); raw != "" {
		return providerFromURLValue(raw, "anthropic", "anthropic.com")
	}
	return "anthropic"
}
