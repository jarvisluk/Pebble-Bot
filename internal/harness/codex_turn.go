package harness

import (
	"bot-hub/internal/config"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	bot := opts.Bot

	bin := h.effectiveBinary()
	supported, probeErr := h.supportsAppServer(ctx, bin)
	if probeErr != nil {
		if ctx.Err() != nil {
			return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return nil, probeErr
	}
	if supported {
		res, fallback, err := h.runAppServerTurn(ctx, bin, opts, started)
		if !fallback {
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
	inst = strings.TrimSpace(inst)
	if inst == "" {
		return prompt
	}
	const prefix = "[Pebble Platform Instructions]\n"
	const suffix = "\n[/Pebble Platform Instructions]"
	if strings.TrimSpace(prompt) == "" {
		return prefix + inst + suffix
	}
	return prefix + inst + suffix + "\n\n" + prompt
}

func (h *CodexHarness) runAppServerTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (res *TurnResult, fallback bool, err error) {
	bot := opts.Bot
	var (
		p        *codexAppProc
		release  func()
		unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	)
	if unpooled {
		p, release, err = h.pool.acquireUnpooled(func() (*codexAppProc, error) {
			return h.startAppServerProc(ctx, bin, opts, opts.Ephemeral)
		})
		if err != nil {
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
		p, release, err = h.appProcFor(ctx, bin, opts)
		if err != nil {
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
	isCompact := IsCompactCommand(opts.Prompt)
	turnPrompt := opts.Prompt
	if p.needsInstructions && !isCompact {
		if inst := resolveCodexInstructions(opts); inst != "" {
			turnPrompt = prependPlatformInstructions(turnPrompt, inst)
		}
		p.needsInstructions = false
	}
	caps := h.MediaCapabilities()
	inputItems := buildCodexTurnInput(turnPrompt, opts.Attachments, caps)

	sandboxPolicy := map[string]any{"type": sandboxPolicyType}
	if roDirs := normalizedReadOnlyPaths(opts.ReadOnlyPaths); len(roDirs) > 0 && (sandboxPolicyType == "workspaceWrite" || sandboxPolicyType == "readOnly") {
		sandboxPolicy["readableRoots"] = roDirs
	}
	turnStartParams := map[string]any{
		"threadId":       p.threadID,
		"input":          inputItems,
		"cwd":            cwd,
		"approvalPolicy": approvalPolicy,
		"sandboxPolicy":  sandboxPolicy,
	}
	if m := normalizeCodexModel(bot.Model); m != "" {
		turnStartParams["model"] = m
	}
	if agent := strings.TrimSpace(bot.Agent); agent != "" {
		turnStartParams["agent"] = agent
	}

	resolvedProvider := p.provider
	if resolvedProvider == "" {
		resolvedProvider = codexProviderFromEnv(opts.ExtraEnv, bot.Env)
	}
	resolvedModel := p.appliedModel
	if m := strings.TrimSpace(bot.Model); m != "" && m != "default" {
		resolvedModel = m
	}
	partial := &TurnResult{
		BotID:     bot.ID,
		SessionID: p.threadID,
		Provider:  resolvedProvider,
		Model:     resolvedModel,
	}
	baseTotalIn := p.prevTotalInput
	baseTotalOut := p.prevTotalOutput
	baseTotalCached := p.prevTotalCacheRead
	hasTotalBaseline := p.hasTotalBaseline || opts.SessionID == ""
	var (
		textTracker       stepTextTracker
		fallbackMsg       string
		tools             []string
		usage             = Usage{InputIncludesCache: true}
		stepSumIn         int
		stepSumOut        int
		stepSumCached     int
		hasLatestTotal    bool
		latestTotalIn     int
		latestTotalOut    int
		latestTotalCached int
		turnID            string
		turnDone          bool
		turnFailed        string
		interrupted       bool
	)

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
					partial.Model = m
					p.appliedModel = m
				}
			}
		case "item/agentMessage/delta":
			var d struct {
				ThreadID string `json:"threadId"`
				ItemID   string `json:"itemId"`
				Delta    string `json:"delta"`
			}
			if json.Unmarshal(msg.Params, &d) == nil && d.Delta != "" && (d.ThreadID == "" || d.ThreadID == p.threadID) {
				if textTracker.appendChunk(d.ItemID, d.Delta) && opts.OnTextBreak != nil {
					opts.OnTextBreak()
				}
				if opts.OnText != nil {
					opts.OnText(d.Delta)
				}
			}
		case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
			var d struct {
				ThreadID string `json:"threadId"`
				Delta    string `json:"delta"`
			}
			if json.Unmarshal(msg.Params, &d) == nil && d.Delta != "" && (d.ThreadID == "" || d.ThreadID == p.threadID) {
				if opts.OnThought != nil {
					opts.OnThought(d.Delta)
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
				done := 0
				current := ""
				firstPending := ""
				for _, step := range pl.Plan {
					st := strings.ToLower(strings.TrimSpace(step.Status))
					label := strings.TrimSpace(step.Step)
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
					Type string `json:"type"`
					Tool string `json:"tool"`
				} `json:"item"`
			}
			if json.Unmarshal(msg.Params, &pld) == nil && pld.Item != nil && (pld.ThreadID == "" || pld.ThreadID == p.threadID) {
				switch pld.Item.Type {
				case "commandExecution":
					textTracker.markBoundary()
					tools = append(tools, "shell")
					if opts.OnToolUse != nil {
						opts.OnToolUse("shell")
					}
				case "fileChange":
					textTracker.markBoundary()
					tools = append(tools, "file_change")
					if opts.OnToolUse != nil {
						opts.OnToolUse("file_change")
					}
				case "mcpToolCall":
					textTracker.markBoundary()
					name := strings.TrimSpace(pld.Item.Tool)
					if name == "" {
						name = "mcp"
					}
					tools = append(tools, name)
					if opts.OnToolUse != nil {
						opts.OnToolUse(name)
					}
				}
			}
		case "item/completed":
			var pld struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
				Item     *struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"item"`
			}
			if json.Unmarshal(msg.Params, &pld) == nil && pld.Item != nil && (pld.ThreadID == "" || pld.ThreadID == p.threadID) {
				if pld.Item.Type == "agentMessage" {
					if t := strings.TrimSpace(pld.Item.Text); t != "" {
						fallbackMsg = t
						textTracker.markBoundary()
					}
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
				if w := tu.TokenUsage.ModelContextWindow; w != nil && *w > 0 {
					usage.ContextWindowTokens = *w
				}
				if tu.TokenUsage.CostUSD > 0 {
					usage.CostUSD = tu.TokenUsage.CostUSD
				} else if tu.TokenUsage.Total != nil && tu.TokenUsage.Total.CostUSD > 0 {
					usage.CostUSD = tu.TokenUsage.Total.CostUSD
				} else if tu.TokenUsage.Last != nil && tu.TokenUsage.Last.CostUSD > 0 {
					usage.CostUSD += tu.TokenUsage.Last.CostUSD
				}
				if tot := tu.TokenUsage.Total; tot != nil {
					if hasLatestTotal &&
						tot.InputTokens == latestTotalIn &&
						tot.OutputTokens == latestTotalOut &&
						tot.CachedInputTokens == latestTotalCached {
						break
					}
					if !hasLatestTotal && hasTotalBaseline &&
						(baseTotalIn > 0 || baseTotalOut > 0 || baseTotalCached > 0) &&
						tot.InputTokens == baseTotalIn &&
						tot.OutputTokens == baseTotalOut &&
						tot.CachedInputTokens == baseTotalCached {
						break
					}
				}
				if tu.TokenUsage.Last != nil {
					last := tu.TokenUsage.Last
					if last.InputTokens > 0 || last.CachedInputTokens > 0 {
						step := StepUsage{
							InputTokens:     last.InputTokens,
							OutputTokens:    last.OutputTokens,
							CacheReadTokens: last.CachedInputTokens,
						}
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
					}
				}
				if tu.TokenUsage.Total != nil {
					hasLatestTotal = true
					latestTotalIn = tu.TokenUsage.Total.InputTokens
					latestTotalOut = tu.TokenUsage.Total.OutputTokens
					latestTotalCached = tu.TokenUsage.Total.CachedInputTokens
					if hasTotalBaseline {
						usage.InputTokens = max(0, latestTotalIn-baseTotalIn)
						usage.OutputTokens = max(0, latestTotalOut-baseTotalOut)
						usage.CacheReadTokens = max(0, latestTotalCached-baseTotalCached)
					} else if usage.Steps > 0 {
						usage.InputTokens = stepSumIn
						usage.OutputTokens = stepSumOut
						usage.CacheReadTokens = stepSumCached
					} else {
						usage.InputTokens = latestTotalIn
						usage.OutputTokens = latestTotalOut
						usage.CacheReadTokens = latestTotalCached
						usage.AggregatedOnly = true
					}
				} else if usage.Steps > 0 {
					usage.InputTokens = stepSumIn
					usage.OutputTokens = stepSumOut
					usage.CacheReadTokens = stepSumCached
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
		rawStart, err = p.call(ctx, "thread/compact/start", map[string]any{"threadId": p.threadID}, onNotify)
		if err != nil {
			partial.Text = textTracker.finalText()
			partial.Tools = tools
			dropProc()
			if ctx.Err() != nil {
				return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			return partial, false, fmt.Errorf("codex compact for bot %q: %w", bot.ID, err)
		}
	} else {
		rawStart, err = p.call(ctx, "turn/start", turnStartParams, onNotify)
		if err != nil {
			partial.Text = textTracker.finalText()
			partial.Tools = tools
			dropProc()
			if ctx.Err() != nil {
				return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			return partial, false, fmt.Errorf("codex failed for bot %q: %w", bot.ID, err)
		}
	}
	if m := normalizeCodexModel(bot.Model); m != "" {
		p.model = m
		p.appliedModel = m
	}
	var startOut struct {
		Turn *struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(rawStart, &startOut)
	if startOut.Turn != nil {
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
			p.sendInterrupt(turnID)
			p.drainBrieflyOnInterrupt(onNotify, func() bool { return turnDone })
			partial.Text = textTracker.finalText()
			if partial.Text == "" {
				partial.Text = fallbackMsg
			}
			partial.Tools = tools
			dropProc()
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
			steerCtx, steerCancel := context.WithTimeout(ctx, 10*time.Second)
			_, steerErr := p.call(steerCtx, "turn/steer", map[string]any{
				"threadId":       p.threadID,
				"expectedTurnId": turnID,
				"input":          buildCodexTurnInput(req.Prompt, req.Attachments, caps),
			}, onNotify)
			steerCancel()
			if req.ResultCh != nil {
				select {
				case req.ResultCh <- steerErr:
				default:
				}
			}
		case line, ok := <-p.lines:
			if !ok {
				p.cancelAllPerms()
				partial.Text = textTracker.finalText()
				if partial.Text == "" {
					partial.Text = fallbackMsg
				}
				partial.Tools = tools
				dropProc()
				return partial, false, fmt.Errorf("codex failed for bot %q: %s", bot.ID, p.exitDetail())
			}
			var msg rpcMessage
			if json.Unmarshal(line, &msg) != nil {
				continue
			}
			if msg.Method != "" && len(msg.ID) > 0 && string(msg.ID) != "null" {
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
		p.prevTotalInput = latestTotalIn
		p.prevTotalOutput = latestTotalOut
		p.prevTotalCacheRead = latestTotalCached
		p.hasTotalBaseline = true
	}
	partial.Tools = tools
	if interrupted {
		partial.Text = finalText
		return partial, false, fmt.Errorf("bot %q interrupted", bot.ID)
	}
	if turnFailed != "" {
		partial.Text = finalText
		dropProc()
		return partial, false, fmt.Errorf("codex failed for bot %q: %s", bot.ID, turnFailed)
	}
	if usage.FirstStep == nil && len(tools) > 0 {
		usage.AggregatedOnly = true
	}
	res = finish(partial, finalText, usage, started)
	res.Tools = tools
	return res, false, nil
}

func buildCodexTurnInput(prompt string, attachments []Attachment, caps MediaCapabilities) []map[string]any {
	inputItems := []map[string]any{
		{
			"type": "text",
			"text": AppendAttachmentContextWithCaps(prompt, attachments, caps),
		},
	}
	imgCount := 0
	for _, att := range attachments {
		if att.Kind == "image" && att.Path != "" && imgCount < caps.effectiveMaxImages() {
			imgCount++
			inputItems = append(inputItems, map[string]any{
				"type": "localImage",
				"path": prepareLocalImagePath(att, caps),
			})
		}
	}
	return inputItems
}

func codexExecModeArgs(mode string) []string {
	return codexExecModeArgsWithSandbox(mode, false)
}

func codexExecModeArgsWithSandbox(mode string, workspaceSandbox bool) []string {
	switch mode {
	case config.PermissionModeAsk:
		return []string{"--sandbox", "workspace-write"}
	case config.PermissionModePlan:
		return []string{"--sandbox", "read-only"}
	default:
		if workspaceSandbox {
			return []string{"--sandbox", "workspace-write"}
		}
		return []string{"--full-auto"}
	}
}

func (h *CodexHarness) runExecTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (*TurnResult, error) {
	bot := opts.Bot
	mode := EffectivePermissionMode(opts)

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
	for _, dir := range normalizedReadOnlyPaths(opts.ReadOnlyPaths) {
		args = append(args, "--add-dir", dir)
	}
	mcpArgs, mcpEnvKeys := codexMCPConfigArgs(opts)
	args = append(args, mcpArgs...)
	if m := normalizeCodexModel(bot.Model); m != "" {
		args = append(args, "--model", m)
	}
	if agent := strings.TrimSpace(bot.Agent); agent != "" {
		args = append(args, "-c", "agent="+strconv.Quote(agent))
	}
	caps := h.MediaCapabilities()
	imgCount := 0
	for _, att := range opts.Attachments {
		if att.Kind == "image" && att.Path != "" && imgCount < caps.effectiveMaxImages() {
			imgCount++
			args = append(args, "--image", prepareLocalImagePath(att, caps))
		}
	}
	args = append(args, "-")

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
	turnPrompt := opts.Prompt
	if opts.Ephemeral || strings.TrimSpace(opts.SessionID) == "" {
		if inst := resolveCodexInstructions(opts); inst != "" {
			turnPrompt = prependPlatformInstructions(turnPrompt, inst)
		}
	}
	cmd.Stdin = strings.NewReader(AppendAttachmentContextWithCaps(turnPrompt, opts.Attachments, caps))
	configureProcessGroup(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("codex stdout pipe: %w", err)
	}
	stderr := &tailWriter{}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start codex: %w", err)
	}

	var killMu sync.Mutex
	reaped := false
	doneWatch := make(chan struct{})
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

	initModel := strings.TrimSpace(bot.Model)
	if initModel == "default" {
		initModel = ""
	}
	partial := &TurnResult{
		BotID:     bot.ID,
		SessionID: opts.SessionID,
		Provider:  codexProviderFromEnv(opts.ExtraEnv, bot.Env),
		Model:     initModel,
	}
	var lastText string
	var texts []string
	var tools []string
	seenToolIDs := make(map[string]bool)
	usage := Usage{InputIncludesCache: true}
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
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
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
					if evt.Item != nil {
						switch evt.Item.Type {
						case "agent_message":
							if t := strings.TrimSpace(evt.Item.Text); t != "" {
								if evt.Type == "item.completed" {
									texts = append(texts, t)
								}
								if strings.HasPrefix(evt.Item.Text, lastText) {
									delta := strings.TrimPrefix(evt.Item.Text, lastText)
									if delta != "" && opts.OnText != nil {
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
							if t := strings.TrimSpace(evt.Item.Text); t != "" && opts.OnThought != nil {
								opts.OnThought(t + "\n\n")
							}
						case "command_execution":
							if evt.Item.ID != "" {
								if seenToolIDs[evt.Item.ID] {
									break
								}
								seenToolIDs[evt.Item.ID] = true
							}
							tools = append(tools, "shell")
							if opts.OnToolUse != nil {
								opts.OnToolUse("shell")
							}
						case "file_change":
							if evt.Item.ID != "" {
								if seenToolIDs[evt.Item.ID] {
									break
								}
								seenToolIDs[evt.Item.ID] = true
							}
							tools = append(tools, "file_change")
							if opts.OnToolUse != nil {
								opts.OnToolUse("file_change")
							}
						case "mcp_tool_call":
							if evt.Item.ID != "" {
								if seenToolIDs[evt.Item.ID] {
									break
								}
								seenToolIDs[evt.Item.ID] = true
							}
							name := evt.Item.Tool
							if name == "" {
								name = "mcp"
							}
							tools = append(tools, name)
							if opts.OnToolUse != nil {
								opts.OnToolUse(name)
							}
						case "plan":
							emitCodexPlan(evt.Item.Plan, opts.OnPlan)
						}
					}
				case "turn.plan.updated":
					emitCodexPlan(evt.Plan, opts.OnPlan)
				case "turn.completed":
					errMsg = ""
					if evt.Usage != nil {
						usage.InputTokens = evt.Usage.InputTokens
						usage.OutputTokens = evt.Usage.OutputTokens
						usage.CacheReadTokens = evt.Usage.CachedInputTokens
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
		waitErr, reapedNow = waitCmdBounded(cmd, lineProcPostEOFWait)
		if !reapedNow {
			_ = killProcessGroup(cmd)
			waitErr, reapedNow = waitCmdBounded(cmd, lineProcKillWait)
		}
	}
	killMu.Lock()
	reaped = reapedNow
	killMu.Unlock()
	close(doneWatch)

	if ctx.Err() != nil {
		partial.Text = lastNonEmptyText(texts)
		partial.Tools = tools
		return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	if errMsg != "" {
		partial.Text = lastNonEmptyText(texts)
		partial.Tools = tools
		return partial, fmt.Errorf("codex failed for bot %q: %s", bot.ID, errMsg)
	}
	if waitErr != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = waitErr.Error()
		}
		partial.Text = lastNonEmptyText(texts)
		partial.Tools = tools
		return partial, fmt.Errorf("codex failed for bot %q: %s", bot.ID, detail)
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
	done := 0
	current := ""
	firstPending := ""
	for _, step := range steps {
		st := strings.ToLower(strings.TrimSpace(step.Status))
		label := strings.TrimSpace(step.Step)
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
