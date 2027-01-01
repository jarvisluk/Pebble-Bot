package harness

import (
	"bot-hub/internal/config"
	"bot-hub/internal/runtimeenv"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

type codexPlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}
type codexEvent struct {
	Type           string          `json:"type"`
	ThreadID       string          `json:"thread_id"`
	Model          string          `json:"model"`
	Message        string          `json:"message"`
	WillRetry      bool            `json:"willRetry"`
	WillRetrySnake bool            `json:"will_retry"`
	Plan           []codexPlanStep `json:"plan"`
	Error          *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item *struct {
		ID      string          `json:"id"`
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Command string          `json:"command"`
		Tool    string          `json:"tool"`
		Plan    []codexPlanStep `json:"plan"`
	} `json:"item"`
	Usage *struct {
		InputTokens       int     `json:"input_tokens"`
		OutputTokens      int     `json:"output_tokens"`
		CachedInputTokens int     `json:"cached_input_tokens"`
		CostUSD           float64 `json:"cost_usd"`
	} `json:"usage"`
}

func (h *CodexHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	opts = prependFirstTurnSystemPrompt(opts)
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot, bin := opts.Bot, h.effectiveBinary()
	supported, probeErr := h.supportsAppServer(ctx, bin)
	if probeErr != nil {
		if ctx.Err() != nil {
			return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return nil, probeErr
	}
	if supported {
		if res, fallback, err := h.runAppServerTurn(ctx, bin, opts, started); !fallback {
			return res, err
		}
	}
	if ctx.Err() != nil {
		return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	if IsCompactCommand(opts.Prompt) {
		return nil, fmt.Errorf("codex compact for bot %q: requires codex app-server mode", bot.ID)
	}
	return h.runExecTurn(ctx, bin, opts, started)
}
func resolveCodexInstructions(opts RunOptions) string {
	if opts.isTextOnly() {
		return ""
	}
	if _, _, isSlash := ParseSlashCommand(opts.Prompt); isSlash {
		return ""
	}
	inst := strings.TrimSpace(opts.SystemPromptAppend)
	if inst == "" && !opts.isComputerUseRole() {
		inst = readPlatformInstructions(opts.PlatformInstructionsPath)
	}
	return inst
}
func prependPlatformInstructions(prompt, inst string) string {
	if inst = strings.TrimSpace(inst); inst == "" {
		return prompt
	}
	const prefix = "[Pebble Platform Instructions]\n"
	const suffix = "\n[/Pebble Platform Instructions]"
	if strings.Contains(prompt, prefix) {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return prefix + inst + suffix
	}
	return prefix + inst + suffix + "\n\n" + prompt
}
func (h *CodexHarness) runAppServerTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (res *TurnResult, fallback bool, err error) {
	bot := opts.Bot
	var p *codexAppProc
	var release func()
	var acqInfo poolAcquireInfo
	var unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	if unpooled {
		if p, release, acqInfo, err = h.pool.acquireUnpooledObserved(func() (*codexAppProc, error) { return h.startAppServerProc(ctx, bin, opts, opts.Ephemeral) }); err != nil {
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			if errors.Is(err, errCodexAppServerInit) {
				return nil, true, nil
			}
			return nil, false, err
		}
		defer release()
	} else {
		if p, release, acqInfo, err = h.appProcFor(ctx, bin, opts); err != nil {
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			if errors.Is(err, errCodexAppServerInit) {
				return nil, true, nil
			}
			return nil, false, err
		}
		defer release()
	}
	dropProc := func() {
		if unpooled {
			release()
		} else {
			h.pool.drop(bot.ID, p)
		}
	}
	p.setTurn(ctx, opts)
	defer p.clearTurn()
	mode := EffectivePermissionMode(opts)
	approvalPolicy, _, sandboxPolicyType := codexPoliciesWithSandbox(mode, opts.WorkspaceSandbox)
	cwd := bot.Workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	isCompact, turnPrompt := IsCompactCommand(opts.Prompt), opts.Prompt
	if p.needsInstructions && !isCompact {
		if inst := resolveCodexInstructions(opts); inst != "" {
			turnPrompt = prependPlatformInstructions(turnPrompt, inst)
		}
		p.needsInstructions = false
	}
	caps := h.MediaCapabilities()
	inputItems, sandboxPolicy := buildCodexTurnInput(turnPrompt, opts.Attachments, caps), codexTurnSandboxPolicy(sandboxPolicyType, opts.ReadOnlyPaths)
	turnStartParams := map[string]any{"threadId": p.threadID, "input": inputItems, "cwd": cwd, "approvalPolicy": approvalPolicy, "sandboxPolicy": sandboxPolicy}
	codexModel, codexEffort, codexFast := h.resolveModelOptions(bot)
	if codexModel != "" {
		turnStartParams["model"] = codexModel
	}
	if codexEffort != "" {
		turnStartParams["effort"] = codexEffort
	}
	if codexFast {
		turnStartParams["serviceTier"] = "fast"
	}
	if agent := strings.TrimSpace(bot.Agent); agent != "" {
		turnStartParams["agent"] = agent
	}
	resolvedProvider := p.provider
	if resolvedProvider == "" {
		resolvedProvider = codexProviderFromEnv(opts.ExtraEnv, bot.Env)
	}
	resolvedModel := p.appliedModel
	if m := normalizeCodexModel(bot.Model); m != "" {
		resolvedModel = m
	}
	partial, baseTotalIn, baseTotalOut, baseTotalCached, baseTotalCostUSD, hasTotalBaseline := &TurnResult{BotID: bot.ID, SessionID: p.threadID, Provider: resolvedProvider, Model: resolvedModel}, p.prevTotalInput, p.prevTotalOutput, p.prevTotalCacheRead, p.prevTotalCostUSD, p.hasTotalBaseline || opts.SessionID == ""
	applyPoolAcquireInfo(partial, opts.SessionID, acqInfo)
	if !acqInfo.Reused {
		tm := ensureTurnTiming(partial)
		tm.HandshakeMs = p.lastHandshakeMs
		tm.SessionOpenMs = p.lastSessionOpenMs
	}
	timing := newTurnTimingTracker(started)
	timing.setOnToolState(opts.OnToolState)
	var textTracker stepTextTracker
	var fallbackMsg string
	var tools []string
	var usage = Usage{InputIncludesCache: true}
	var stepSumIn, stepSumOut, stepSumCached int
	var stepSumCostUSD float64
	var hasLatestTotal bool
	var latestTotalIn, latestTotalOut, latestTotalCached int
	var hasLatestTotalCost bool
	var latestTotalCostUSD float64
	var turnID string
	var turnDone bool
	var turnFailed string
	var interrupted bool
	var lastItemID string
	openTools := make(map[string]bool)
	var steerTracker steerReadTracker
	onNotify := func(msg rpcMessage) {
		switch msg.Method {
		case "turn/started":
			var ts struct {
				ThreadID string `json:"threadId"`
				Turn     *struct {
					ID    string `json:"id"`
					Model string `json:"model"`
				} `json:"turn"`
			}
			if json.Unmarshal(msg.Params, &ts) == nil && ts.Turn != nil && (ts.ThreadID == "" || ts.ThreadID == p.threadID) {
				if ts.Turn.ID != "" && turnID == "" {
					turnID = ts.Turn.ID
				}
				if m := strings.TrimSpace(ts.Turn.Model); m != "" {
					partial.Model, p.appliedModel = m, m
				}
			}
		case "item/agentMessage/delta":
			threadID, itemID, delta, ok := decodeCodexDeltaParams(msg.Params)
			if !ok {
				var d struct {
					ThreadID string `json:"threadId"`
					ItemID   string `json:"itemId"`
					Delta    string `json:"delta"`
				}
				if json.Unmarshal(msg.Params, &d) == nil {
					threadID, itemID, delta, ok = d.ThreadID, d.ItemID, d.Delta, true
				}
			}
			if ok && delta != "" && (threadID == "" || threadID == p.threadID) {
				timing.markFirstEvent()
				if id := strings.TrimSpace(itemID); id != "" {
					lastItemID = id
				}
				steerTracker.onAgentActivity(itemID, opts.OnSteerConsumed)
				if textTracker.appendChunk(itemID, delta) && opts.OnTextBreak != nil {
					opts.OnTextBreak()
				}
				if opts.OnText != nil {
					opts.OnText(delta)
				}
			}
		case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
			threadID, _, delta, ok := decodeCodexDeltaParams(msg.Params)
			if !ok {
				var d struct {
					ThreadID string `json:"threadId"`
					Delta    string `json:"delta"`
				}
				if json.Unmarshal(msg.Params, &d) == nil {
					threadID, delta, ok = d.ThreadID, d.Delta, true
				}
			}
			if ok && delta != "" && (threadID == "" || threadID == p.threadID) {
				timing.markFirstEvent()
				steerTracker.onAgentActivity("", opts.OnSteerConsumed)
				if opts.OnThought != nil {
					opts.OnThought(delta)
				}
			}
		case "turn/plan/updated":
			var pl struct {
				ThreadID string `json:"threadId"`
				Plan     []struct {
					Step   string `json:"step"`
					Status string `json:"status"`
				} `json:"plan"`
			}
			if opts.OnPlan != nil && json.Unmarshal(msg.Params, &pl) == nil && len(pl.Plan) > 0 && (pl.ThreadID == "" || pl.ThreadID == p.threadID) {
				done, current, firstPending := 0, "", ""
				for _, step := range pl.Plan {
					st, label := strings.ToLower(strings.TrimSpace(step.Status)), strings.TrimSpace(step.Step)
					switch st {
					case "completed", "done":
						done++
					case "inprogress", "in_progress", "active":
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
					current = strings.TrimSpace(pl.Plan[len(pl.Plan)-1].Step)
				}
				opts.OnPlan(PlanProgress{Done: done, Total: len(pl.Plan), Current: current})
			}
		case "item/started":
			var pld struct {
				ThreadID string `json:"threadId"`
				Item     *struct {
					ID   string `json:"id"`
					Type string `json:"type"`
					Tool string `json:"tool"`
				} `json:"item"`
			}
			if json.Unmarshal(msg.Params, &pld) == nil && pld.Item != nil && (pld.ThreadID == "" || pld.ThreadID == p.threadID) {
				itemID := strings.TrimSpace(pld.Item.ID)
				switch pld.Item.Type {
				case "userMessage", "user_message":
					steerTracker.confirmConsumed(opts.OnSteerConsumed)
				case "commandExecution":
					timing.onToolStartNamed(itemID, "shell")
					steerTracker.onAgentActivity("", opts.OnSteerConsumed)
					if itemID != "" {
						openTools[itemID] = true
					}
					textTracker.markBoundary()
					if tools = append(tools, "shell"); opts.OnToolUse != nil {
						opts.OnToolUse("shell")
					}
				case "fileChange":
					timing.onToolStartNamed(itemID, "file_change")
					steerTracker.onAgentActivity("", opts.OnSteerConsumed)
					if itemID != "" {
						openTools[itemID] = true
					}
					textTracker.markBoundary()
					if tools = append(tools, "file_change"); opts.OnToolUse != nil {
						opts.OnToolUse("file_change")
					}
				case "mcpToolCall":
					name := NormalizeToolDisplayName(pld.Item.Tool)
					if name == "" {
						name = "mcp"
					}
					timing.onToolStartNamed(itemID, name)
					steerTracker.onAgentActivity("", opts.OnSteerConsumed)
					if itemID != "" {
						openTools[itemID] = true
					}
					textTracker.markBoundary()
					if tools = append(tools, name); opts.OnToolUse != nil {
						opts.OnToolUse(name)
					}
				case "collabAgentToolCall", "collab_agent_tool_call", "subagent":
					name := NormalizeToolDisplayName(pld.Item.Tool)
					if name == "" {
						name = "subagent"
					}
					timing.onToolStartNamed(itemID, name)
					steerTracker.onAgentActivity("", opts.OnSteerConsumed)
					if itemID != "" {
						openTools[itemID] = true
					}
					textTracker.markBoundary()
					if tools = append(tools, name); opts.OnToolUse != nil {
						opts.OnToolUse(name)
					}
				}
			}
		case "item/commandExecution/outputDelta", "item/fileChange/outputDelta":
			TouchTurnTimeout(ctx)
			timing.onToolUpdate("")
		case "item/completed":
			TouchTurnTimeout(ctx)
			var pld struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
				Item     *struct {
					ID   string `json:"id"`
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"item"`
			}
			if json.Unmarshal(msg.Params, &pld) == nil && pld.Item != nil && (pld.ThreadID == "" || pld.ThreadID == p.threadID) {
				switch pld.Item.Type {
				case "agentMessage":
					if t := strings.TrimSpace(pld.Item.Text); t != "" {
						timing.markFirstEvent()
						fallbackMsg = t
						textTracker.markBoundary()
					}
					steerTracker.markStepBoundary()
				case "commandExecution", "fileChange", "mcpToolCall", "collabAgentToolCall", "collab_agent_tool_call", "subagent":
					itemID := strings.TrimSpace(pld.Item.ID)
					delete(openTools, itemID)
					timing.onToolEnd(itemID)
					steerTracker.markToolClosed(itemID)
				}
			}
		case "thread/tokenUsage/updated":
			var tu struct {
				ThreadID   string `json:"threadId"`
				TokenUsage *struct {
					ModelContextWindow *int    `json:"modelContextWindow"`
					CostUSD            float64 `json:"costUsd"`
					Total              *struct {
						InputTokens       int     `json:"inputTokens"`
						CachedInputTokens int     `json:"cachedInputTokens"`
						OutputTokens      int     `json:"outputTokens"`
						CostUSD           float64 `json:"costUsd"`
					} `json:"total"`
					Last *struct {
						InputTokens       int     `json:"inputTokens"`
						CachedInputTokens int     `json:"cachedInputTokens"`
						OutputTokens      int     `json:"outputTokens"`
						CostUSD           float64 `json:"costUsd"`
					} `json:"last"`
				} `json:"tokenUsage"`
			}
			if json.Unmarshal(msg.Params, &tu) == nil && tu.TokenUsage != nil && (tu.ThreadID == "" || tu.ThreadID == p.threadID) {
				steerTracker.markStepBoundary()
				if w := tu.TokenUsage.ModelContextWindow; w != nil && *w > 0 {
					usage.ContextWindowTokens = *w
				}
				if tot := tu.TokenUsage.Total; tot != nil {
					if hasLatestTotal && tot.InputTokens == latestTotalIn && tot.OutputTokens == latestTotalOut && tot.CachedInputTokens == latestTotalCached {
						break
					}
					if !hasLatestTotal && hasTotalBaseline && (baseTotalIn > 0 || baseTotalOut > 0 || baseTotalCached > 0) && tot.InputTokens == baseTotalIn && tot.OutputTokens == baseTotalOut && tot.CachedInputTokens == baseTotalCached {
						break
					}
				}
				if tu.TokenUsage.Last != nil {
					if last := tu.TokenUsage.Last; last.InputTokens > 0 || last.CachedInputTokens > 0 {
						step := StepUsage{InputTokens: last.InputTokens, OutputTokens: last.OutputTokens, CacheReadTokens: last.CachedInputTokens}
						usage.Steps++
						if usage.FirstStep == nil {
							firstCopy := step
							usage.FirstStep = &firstCopy
						}
						lastCopy := step
						usage.LastStep = &lastCopy
						stepSumIn += last.InputTokens
						stepSumOut += last.OutputTokens
						stepSumCached += last.CachedInputTokens
						if opts.OnUsage != nil {
							if ctxTok := usage.ContextTokens(); ctxTok > 0 {
								opts.OnUsage(ctxTok, usage.ContextWindowTokens)
							}
						}
					}
					if tu.TokenUsage.Last.CostUSD > 0 {
						stepSumCostUSD += tu.TokenUsage.Last.CostUSD
					}
				}
				totalCost := tu.TokenUsage.CostUSD
				if totalCost <= 0 && tu.TokenUsage.Total != nil && tu.TokenUsage.Total.CostUSD > 0 {
					totalCost = tu.TokenUsage.Total.CostUSD
				}
				if totalCost > 0 {
					hasLatestTotalCost, latestTotalCostUSD = true, totalCost
					if hasTotalBaseline {
						if delta := totalCost - baseTotalCostUSD; delta > 0 {
							usage.CostUSD = delta
						} else {
							usage.CostUSD = 0
						}
					} else if stepSumCostUSD > 0 {
						usage.CostUSD = stepSumCostUSD
					}
				} else if stepSumCostUSD > 0 {
					usage.CostUSD = stepSumCostUSD
				}
				if tu.TokenUsage.Total != nil {
					prevHasLatest, prevIn, prevOut, prevCached := hasLatestTotal, latestTotalIn, latestTotalOut, latestTotalCached
					hasLatestTotal, latestTotalIn, latestTotalOut, latestTotalCached = true, tu.TokenUsage.Total.InputTokens, tu.TokenUsage.Total.OutputTokens, tu.TokenUsage.Total.CachedInputTokens
					if hasTotalBaseline {
						usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens = max(0, latestTotalIn-baseTotalIn), max(0, latestTotalOut-baseTotalOut), max(0, latestTotalCached-baseTotalCached)
					} else if usage.Steps > 0 {
						usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens = stepSumIn, stepSumOut, stepSumCached
					} else if prevHasLatest && latestTotalIn >= prevIn && latestTotalOut >= prevOut && latestTotalCached >= prevCached {
						usage.InputTokens += max(0, latestTotalIn-prevIn)
						usage.OutputTokens += max(0, latestTotalOut-prevOut)
						usage.CacheReadTokens += max(0, latestTotalCached-prevCached)
						usage.AggregatedOnly = true
					} else {
						usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.AggregatedOnly = 0, 0, 0, true
					}
				} else if usage.Steps > 0 {
					usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens = stepSumIn, stepSumOut, stepSumCached
				}
			}
		case "turn/completed":
			var tc struct {
				ThreadID string `json:"threadId"`
				Turn     struct {
					ID     string `json:"id"`
					Status string `json:"status"`
					Error  *struct {
						Message string `json:"message"`
					} `json:"error"`
				} `json:"turn"`
			}
			if json.Unmarshal(msg.Params, &tc) == nil && (tc.ThreadID == "" || tc.ThreadID == p.threadID) {
				if turnID == "" || tc.Turn.ID == "" || tc.Turn.ID == turnID {
					turnDone = true
					switch tc.Turn.Status {
					case "completed":
						turnFailed = ""
					case "interrupted":
						interrupted = true
					case "failed":
						if tc.Turn.Error != nil && tc.Turn.Error.Message != "" {
							turnFailed = tc.Turn.Error.Message
						} else if turnFailed == "" {
							turnFailed = "turn failed"
						}
					}
				}
			}
		case "error":
			var e struct {
				ThreadID       string `json:"threadId"`
				Message        string `json:"message"`
				WillRetry      bool   `json:"willRetry"`
				WillRetrySnake bool   `json:"will_retry"`
				Error          *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(msg.Params, &e) == nil && (e.ThreadID == "" || e.ThreadID == p.threadID) {
				if e.WillRetry || e.WillRetrySnake {
					break
				}
				errText := strings.TrimSpace(e.Message)
				if errText == "" && e.Error != nil {
					errText = strings.TrimSpace(e.Error.Message)
				}
				if errText != "" {
					turnFailed = errText
				}
			}
		}
	}
	var rawStart json.RawMessage
	if isCompact {
		if rawStart, err = p.call(ctx, "thread/compact/start", map[string]any{"threadId": p.threadID}, onNotify); err != nil {
			partial.Text = textTracker.finalText()
			partial.Tools = tools
			dropProc()
			if ctx.Err() != nil {
				return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			return partial, false, fmt.Errorf("codex compact for bot %q: %w", bot.ID, err)
		}
	} else {
		if rawStart, err = p.call(ctx, "turn/start", turnStartParams, onNotify); err != nil {
			partial.Text = textTracker.finalText()
			partial.Tools = tools
			dropProc()
			if ctx.Err() != nil {
				return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			return partial, false, fmt.Errorf("codex failed for bot %q: %w", bot.ID, err)
		}
	}
	if codexModel != "" {
		p.model, p.appliedModel = codexModel, codexModel
	}
	if !isCompact {
		p.effort = codexEffort
	}
	var startOut struct {
		Turn *struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if _ = json.Unmarshal(rawStart, &startOut); startOut.Turn != nil {
		turnID = startOut.Turn.ID
	}
	steerCh := opts.SteerCh
	if isCompact || opts.isTextOnly() {
		steerCh = nil
	}
	for !turnDone {
		select {
		case <-ctx.Done():
			p.cancelAllPerms()
			intErr := p.sendInterrupt(turnID)
			if intErr == nil {
				p.drainBrieflyOnInterrupt(onNotify, func() bool { return turnDone })
			}
			if hasLatestTotal {
				p.prevTotalInput, p.prevTotalOutput, p.prevTotalCacheRead, p.hasTotalBaseline = latestTotalIn, latestTotalOut, latestTotalCached, true
			}
			if hasLatestTotalCost {
				p.prevTotalCostUSD = latestTotalCostUSD
			}
			if partial.Text = textTracker.finalText(); partial.Text == "" {
				partial.Text = fallbackMsg
			}
			partial.Tools = tools
			if intErr != nil || !turnDone || !p.alive() {
				dropProc()
			}
			timing.applyTo(ctx, partial)
			return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			if interrupted || turnDone || turnID == "" || p.threadID == "" {
				if req.ResultCh != nil {
					select {
					case req.ResultCh <- ErrSteerTurnInactive:
					default:
					}
				}
				continue
			}
			steerCtx, steerCancel := context.WithTimeout(ctx, h.effectiveSteerTimeout())
			_, steerErr := p.call(steerCtx, "turn/steer", map[string]any{"threadId": p.threadID, "expectedTurnId": turnID, "input": buildCodexTurnInput(req.Prompt, req.Attachments, caps)}, onNotify)
			steerTimedOut := steerErr != nil && ctx.Err() == nil && steerCtx.Err() == context.DeadlineExceeded
			steerCancel()
			if steerTimedOut {
				steerErr = ErrSteerTurnInactive
			}
			if steerErr == nil {
				var openIDs []string
				for id := range openTools {
					openIDs = append(openIDs, id)
				}
				steerTracker.begin(openIDs, lastItemID)
			}
			if req.ResultCh != nil {
				select {
				case req.ResultCh <- steerErr:
				default:
				}
			}
		case line, ok := <-p.lines:
			if !ok {
				p.cancelAllPerms()
				if partial.Text = textTracker.finalText(); partial.Text == "" {
					partial.Text = fallbackMsg
				}
				partial.Tools = tools
				dropProc()
				timing.applyTo(ctx, partial)
				return partial, false, fmt.Errorf("codex failed for bot %q: %s", bot.ID, p.exitDetail())
			}
			if method, threadID, itemID, delta, fastOK := decodeCodexStreamLineFast(line); fastOK {
				if delta != "" && (threadID == "" || threadID == p.threadID) {
					if method == "item/agentMessage/delta" {
						timing.markFirstEvent()
						if id := strings.TrimSpace(itemID); id != "" {
							lastItemID = id
						}
						steerTracker.onAgentActivity(itemID, opts.OnSteerConsumed)
						if textTracker.appendChunk(itemID, delta) && opts.OnTextBreak != nil {
							opts.OnTextBreak()
						}
						if opts.OnText != nil {
							opts.OnText(delta)
						}
					} else {
						timing.markFirstEvent()
						steerTracker.onAgentActivity("", opts.OnSteerConsumed)
						if opts.OnThought != nil {
							opts.OnThought(delta)
						}
					}
				}
				continue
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
				onNotify(msg)
			}
		}
	}
	finalText := textTracker.finalText()
	if finalText == "" {
		finalText = fallbackMsg
	} else if opts.OnText == nil && fallbackMsg != "" && len(fallbackMsg) > len(finalText) {
		finalText = fallbackMsg
	}
	if finalText == "" && isCompact && !interrupted && turnFailed == "" {
		finalText = "Session context compacted."
	}
	if hasLatestTotal {
		p.prevTotalInput, p.prevTotalOutput, p.prevTotalCacheRead, p.hasTotalBaseline = latestTotalIn, latestTotalOut, latestTotalCached, true
	}
	if hasLatestTotalCost {
		p.prevTotalCostUSD = latestTotalCostUSD
	}
	if partial.Tools = tools; interrupted {
		partial.Text = finalText
		timing.applyTo(ctx, partial)
		return partial, false, fmt.Errorf("bot %q interrupted", bot.ID)
	}
	if turnFailed != "" {
		partial.Text = finalText
		dropProc()
		timing.applyTo(ctx, partial)
		return partial, false, fmt.Errorf("codex failed for bot %q: %s", bot.ID, turnFailed)
	}
	if usage.FirstStep == nil && len(tools) > 0 {
		usage.AggregatedOnly = true
	}
	timing.applyTo(ctx, partial)
	res = finish(partial, finalText, usage, started)
	res.Tools = tools
	return res, false, nil
}
func buildCodexTurnInput(prompt string, attachments []Attachment, caps MediaCapabilities) []map[string]any {
	inputItems, imgCount := []map[string]any{{"type": "text", "text": AppendAttachmentContextWithCaps(prompt, attachments, caps)}}, 0
	for _, att := range attachments {
		if att.Kind == "image" && att.Path != "" && imgCount < caps.effectiveMaxImages() {
			imgCount++
			inputItems = append(inputItems, map[string]any{"type": "localImage", "path": prepareLocalImagePath(att, caps)})
		}
	}
	return inputItems
}
func codexTurnSandboxPolicy(sandboxPolicyType string, extraDirs []string) map[string]any {
	sandboxPolicy := map[string]any{"type": sandboxPolicyType}
	if dirs := normalizedReadOnlyPaths(extraDirs); len(dirs) > 0 {
		switch sandboxPolicyType {
		case "workspaceWrite":
			sandboxPolicy["writableRoots"] = dirs
		case "readOnly":
			sandboxPolicy["readOnlyAccess"] = map[string]any{"type": "restricted", "readableRoots": dirs}
		}
	}
	return sandboxPolicy
}
func codexExecModeArgs(mode string) []string { return codexExecModeArgsWithSandbox(mode, false) }
func codexExecModeArgsWithSandbox(mode string, workspaceSandbox bool) []string {
	switch mode {
	case config.PermissionModeAsk:
		return []string{"--sandbox", "workspace-write"}
	case config.PermissionModePlan:
		return []string{"--sandbox", "read-only"}
	default:
		return []string{"--sandbox", "workspace-write"}
	}
}
func (h *CodexHarness) runExecTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (*TurnResult, error) {
	bot, mode := opts.Bot, EffectivePermissionMode(opts)
	iso, err := prepareCodexHome(h.stateDir, opts)
	if err != nil {
		return nil, err
	}
	defer iso.cleanup()
	args := []string{"exec"}
	if !opts.Ephemeral && opts.SessionID != "" {
		args = append(args, "resume", opts.SessionID)
	}
	args = append(args, "--json")
	args = append(args, codexExecModeArgsWithSandbox(mode, opts.WorkspaceSandbox)...)
	args = append(args, codexAutoCompactConfigArgs(opts)...)
	for _, dir := range normalizedReadOnlyPaths(opts.ReadOnlyPaths) {
		args = append(args, "--add-dir", dir)
	}
	mcpArgs, mcpEnvKeys := codexMCPConfigArgs(opts)
	args = append(args, mcpArgs...)
	execModel, execEffort, execFast := h.resolveModelOptions(bot)
	if execModel != "" {
		args = append(args, "--model", execModel)
	}
	if execEffort != "" {
		args = append(args, "-c", "model_reasoning_effort="+execEffort)
	}
	if execFast {
		args = append(args, "-c", "service_tier=fast")
	}
	if agent := strings.TrimSpace(bot.Agent); agent != "" {
		args = append(args, "-c", "agent="+strconv.Quote(agent))
	}
	caps, imgCount := h.MediaCapabilities(), 0
	for _, att := range opts.Attachments {
		if att.Kind == "image" && att.Path != "" && imgCount < caps.effectiveMaxImages() {
			imgCount++
			args = append(args, "--image", prepareLocalImagePath(att, caps))
		}
	}
	args = append(args, "-")
	turnPrompt := opts.Prompt
	if opts.Ephemeral || strings.TrimSpace(opts.SessionID) == "" {
		if inst := resolveCodexInstructions(opts); inst != "" {
			turnPrompt = prependPlatformInstructions(turnPrompt, inst)
		}
	}
	stdinText := AppendAttachmentContextWithCaps(turnPrompt, opts.Attachments, caps)
	stderr := &tailWriter{}
	if err := validateCmdDir(bot.Workspace); err != nil {
		return nil, fmt.Errorf("start codex: %w", err)
	}
	spawnStart := time.Now()
	var (
		cmd    *exec.Cmd
		stdout io.ReadCloser
	)
	for attempt := 0; ; attempt++ {
		cmd = exec.Command(bin, args...)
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
		cmd.Stdin = strings.NewReader(stdinText)
		configureProcessGroup(cmd)
		stdout, err = cmd.StdoutPipe()
		if err != nil {
			return nil, fmt.Errorf("codex stdout pipe: %w", err)
		}
		cmd.Stderr = stderr
		if err = cmd.Start(); err == nil {
			break
		}
		_ = stdout.Close()
		if isTextFileBusy(err) && attempt < 5 {
			time.Sleep(time.Duration(10*(1<<attempt)) * time.Millisecond)
			continue
		}
		return nil, fmt.Errorf("start codex: %w", err)
	}
	spawnMs := time.Since(spawnStart).Milliseconds()
	doneProc := func(error) {}
	if cmd != nil && cmd.Process != nil {
		doneProc = runtimeenv.RegisterManagedProcess("harness", "codex", cmd.Process.Pid)
	}
	var killMu sync.Mutex
	reaped, doneWatch := false, make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killMu.Lock()
			if !reaped && cmd.Process != nil {
				_ = killProcessGroup(cmd)
			}
			killMu.Unlock()
		case <-doneWatch:
		}
	}()
	initModel := normalizeCodexModel(bot.Model)
	partial := &TurnResult{BotID: bot.ID, SessionID: opts.SessionID, Provider: codexProviderFromEnv(opts.ExtraEnv, bot.Env), Model: initModel}
	ensureTurnTiming(partial).AcquireSpawnMs = spawnMs
	timing := newTurnTimingTracker(started)
	timing.setOnToolState(opts.OnToolState)
	var lastText string
	var texts, tools []string
	seenToolIDs, usage := make(map[string]bool), Usage{InputIncludesCache: true}
	var errMsg string
	r := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, readErr := readBoundedLine(r, maxLineProcBytes)
		if errors.Is(readErr, errLineTooLong) {
			errMsg = fmt.Sprintf("stdout line exceeded %d bytes limit", maxLineProcBytes)
			killMu.Lock()
			if !reaped && cmd.Process != nil {
				_ = killProcessGroup(cmd)
			}
			killMu.Unlock()
			break
		}
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var evt codexEvent
			if json.Unmarshal(trimmed, &evt) == nil {
				if evt.ThreadID != "" {
					partial.SessionID = evt.ThreadID
				}
				if m := strings.TrimSpace(evt.Model); m != "" {
					partial.Model = m
				}
				switch evt.Type {
				case "item.updated", "item.completed":
					TouchTurnTimeout(ctx)
					if evt.Item != nil {
						switch evt.Item.Type {
						case "agent_message":
							if t := strings.TrimSpace(evt.Item.Text); t != "" {
								timing.markFirstEvent()
								if evt.Type == "item.completed" {
									texts = append(texts, t)
								}
								if strings.HasPrefix(evt.Item.Text, lastText) {
									if delta := strings.TrimPrefix(evt.Item.Text, lastText); delta != "" && opts.OnText != nil {
										opts.OnText(delta)
									}
								} else {
									if lastText != "" && opts.OnTextBreak != nil {
										opts.OnTextBreak()
									}
									if opts.OnText != nil {
										opts.OnText(evt.Item.Text)
									}
								}
								lastText = evt.Item.Text
							}
						case "reasoning":
							if t := strings.TrimSpace(evt.Item.Text); t != "" {
								timing.markFirstEvent()
								if opts.OnThought != nil {
									opts.OnThought(t + "\n\n")
								}
							}
						case "command_execution":
							if evt.Item.ID != "" {
								if !seenToolIDs[evt.Item.ID] {
									seenToolIDs[evt.Item.ID] = true
									timing.onToolStartNamed(evt.Item.ID, "shell")
									if tools = append(tools, "shell"); opts.OnToolUse != nil {
										opts.OnToolUse("shell")
									}
								} else if evt.Type == "item.updated" {
									timing.onToolUpdate("shell")
								}
								if evt.Type == "item.completed" {
									timing.onToolEnd(evt.Item.ID)
								}
								break
							}
							timing.onToolStartNamed("", "shell")
							if evt.Type == "item.completed" {
								timing.onToolEnd("")
							}
							if tools = append(tools, "shell"); opts.OnToolUse != nil {
								opts.OnToolUse("shell")
							}
						case "file_change":
							if evt.Item.ID != "" {
								if !seenToolIDs[evt.Item.ID] {
									seenToolIDs[evt.Item.ID] = true
									timing.onToolStartNamed(evt.Item.ID, "file_change")
									if tools = append(tools, "file_change"); opts.OnToolUse != nil {
										opts.OnToolUse("file_change")
									}
								} else if evt.Type == "item.updated" {
									timing.onToolUpdate("file_change")
								}
								if evt.Type == "item.completed" {
									timing.onToolEnd(evt.Item.ID)
								}
								break
							}
							timing.onToolStartNamed("", "file_change")
							if evt.Type == "item.completed" {
								timing.onToolEnd("")
							}
							if tools = append(tools, "file_change"); opts.OnToolUse != nil {
								opts.OnToolUse("file_change")
							}
						case "mcp_tool_call", "collab_agent_tool_call", "collabAgentToolCall", "subagent":
							name := NormalizeToolDisplayName(evt.Item.Tool)
							if name == "" {
								if evt.Item.Type == "mcp_tool_call" {
									name = "mcp"
								} else {
									name = "subagent"
								}
							}
							if evt.Item.ID != "" {
								if !seenToolIDs[evt.Item.ID] {
									seenToolIDs[evt.Item.ID] = true
									timing.onToolStartNamed(evt.Item.ID, name)
									if tools = append(tools, name); opts.OnToolUse != nil {
										opts.OnToolUse(name)
									}
								} else if evt.Type == "item.updated" {
									timing.onToolUpdate(name)
								}
								if evt.Type == "item.completed" {
									timing.onToolEnd(evt.Item.ID)
								}
								break
							}
							timing.onToolStartNamed("", name)
							if evt.Type == "item.completed" {
								timing.onToolEnd("")
							}
							if tools = append(tools, name); opts.OnToolUse != nil {
								opts.OnToolUse(name)
							}
						case "plan":
							emitCodexPlan(evt.Item.Plan, opts.OnPlan)
						}
					}
				case "turn.plan.updated":
					emitCodexPlan(evt.Plan, opts.OnPlan)
				case "turn.completed":
					if errMsg = ""; evt.Usage != nil {
						usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens = evt.Usage.InputTokens, evt.Usage.OutputTokens, evt.Usage.CachedInputTokens
						if evt.Usage.CostUSD > 0 {
							usage.CostUSD = evt.Usage.CostUSD
						}
					}
					if len(tools) > 0 {
						usage.AggregatedOnly = true
					}
				case "error":
					if evt.WillRetry || evt.WillRetrySnake {
						break
					}
					if evt.Message != "" {
						errMsg = evt.Message
					} else if evt.Error != nil && evt.Error.Message != "" {
						errMsg = evt.Error.Message
					}
				case "turn.failed":
					if evt.Error != nil && evt.Error.Message != "" {
						errMsg = evt.Error.Message
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	var waitErr error
	var reapedNow bool
	if ctx.Err() != nil {
		waitErr, reapedNow = waitCmdBounded(cmd, lineProcKillWait)
	} else {
		if waitErr, reapedNow = waitCmdBounded(cmd, lineProcPostEOFWait); !reapedNow {
			_ = killProcessGroup(cmd)
			waitErr, reapedNow = waitCmdBounded(cmd, lineProcKillWait)
		}
	}
	killMu.Lock()
	reaped = reapedNow
	killMu.Unlock()
	if ctx.Err() != nil {
		doneProc(nil)
	} else {
		doneProc(waitErr)
	}
	close(doneWatch)
	timing.applyTo(ctx, partial)
	if ctx.Err() != nil {
		partial.Text = lastNonEmptyText(texts)
		partial.Tools = tools
		return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	if errMsg != "" {
		partial.Text = lastNonEmptyText(texts)
		partial.Tools = tools
		baseErr := fmt.Errorf("codex failed for bot %q: %s", bot.ID, errMsg)
		if !opts.Ephemeral && opts.SessionID != "" && partial.Text == "" && ClassifyError(baseErr, errMsg).Kind == ErrorKindRuntime && isCodexThreadUnavailableErrorText(errMsg) {
			return partial, WrapSessionResumeUnavailable("codex", opts.SessionID, "thread_resume_failed", baseErr)
		}
		return partial, baseErr
	}
	if waitErr != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = waitErr.Error()
		}
		partial.Text = lastNonEmptyText(texts)
		partial.Tools = tools
		baseErr := fmt.Errorf("codex failed for bot %q: %s", bot.ID, detail)
		if !opts.Ephemeral && opts.SessionID != "" && partial.Text == "" && ClassifyError(baseErr, detail).Kind == ErrorKindRuntime && isCodexThreadUnavailableErrorText(detail) {
			return partial, WrapSessionResumeUnavailable("codex", opts.SessionID, "thread_resume_failed", baseErr)
		}
		return partial, baseErr
	}
	finalText := lastNonEmptyText(texts)
	if finalText == "" {
		finalText = strings.TrimSpace(lastText)
	}
	res := finish(partial, finalText, usage, started)
	res.Tools = tools
	return res, nil
}
func emitCodexPlan(steps []codexPlanStep, onPlan func(PlanProgress)) {
	if onPlan == nil || len(steps) == 0 {
		return
	}
	done, current, firstPending := 0, "", ""
	for _, step := range steps {
		st, label := strings.ToLower(strings.TrimSpace(step.Status)), strings.TrimSpace(step.Step)
		switch st {
		case "completed", "done":
			done++
		case "inprogress", "in_progress", "active":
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
		current = strings.TrimSpace(steps[len(steps)-1].Step)
	}
	onPlan(PlanProgress{Done: done, Total: len(steps), Current: current})
}
