package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/config"
)

type ClaudeHarness struct {
	binary        string
	interruptWait time.Duration
	mu            sync.Mutex
	pool          procPool[*claudeProc]
	cmdCache      map[string][]SlashCommand
	probeSessions map[string]string
}

type claudeProc struct {
	*lineProc
	binary           string
	workspace        string
	model            string
	agent            string
	sessionID        string
	permissionMode   string
	hasPromptTool    bool
	workspaceSandbox bool
	envDigest        string
	readOnlyPaths    map[string]struct{}
}

func (h *ClaudeHarness) effectiveInterruptWait() time.Duration {
	if h.interruptWait > 0 {
		return h.interruptWait
	}
	return 500 * time.Millisecond
}

type claudeUsage struct {
	InputTokens   int `json:"input_tokens"`
	OutputTokens  int `json:"output_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	CacheWrite    int `json:"cache_creation_input_tokens"`
	CacheCreation *struct {
		Ephemeral5m int `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation,omitempty"`
}

func (u *claudeUsage) cacheWrite1h() int {
	if u == nil || u.CacheCreation == nil || u.CacheCreation.Ephemeral1h <= 0 {
		return 0
	}
	w := u.CacheCreation.Ephemeral1h
	if u.CacheWrite > 0 && w > u.CacheWrite {
		return u.CacheWrite
	}
	return w
}

type claudeEvent struct {
	Type            string   `json:"type"`
	Subtype         string   `json:"subtype"`
	SessionID       string   `json:"session_id"`
	Model           string   `json:"model"`
	ParentToolUseID string   `json:"parent_tool_use_id"`
	IsSidechain     bool     `json:"isSidechain"`
	SlashCommands   []string `json:"slash_commands"`
	Skills          []string `json:"skills"`
	RequestID       string   `json:"request_id"`
	Request         *struct {
		Subtype               string         `json:"subtype"`
		ToolName              string         `json:"tool_name"`
		Input                 map[string]any `json:"input"`
		PermissionSuggestions []any          `json:"permission_suggestions"`
		DecisionReason        string         `json:"decision_reason"`
		BlockedPath           string         `json:"blocked_path"`
	} `json:"request"`
	Event *struct {
		Type    string `json:"type"`
		Message *struct {
			ID    string `json:"id"`
			Model string `json:"model"`
		} `json:"message"`
		ContentBlock *struct {
			Type     string `json:"type"`
			ID       string `json:"id"`
			Name     string `json:"name"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"content_block"`
		Delta *struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	} `json:"event"`
	Message *struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Content []struct {
			Type  string         `json:"type"`
			ID    string         `json:"id"`
			Text  string         `json:"text"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		} `json:"content"`
		Usage *claudeUsage `json:"usage"`
	} `json:"message"`
	Result     string         `json:"result"`
	IsError    bool           `json:"is_error"`
	TotalCost  float64        `json:"total_cost_usd"`
	ModelUsage map[string]any `json:"modelUsage"`
	Usage      *claudeUsage   `json:"usage"`
}

func NewClaudeHarness() *ClaudeHarness {
	return &ClaudeHarness{
		binary:   envOr("CLAUDE_BIN", "claude"),
		cmdCache: make(map[string][]SlashCommand),
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func (h *ClaudeHarness) Kind() string  { return "claude" }
func (h *ClaudeHarness) Label() string { return "Claude Code" }

func (h *ClaudeHarness) PermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{
		Modes: []string{
			config.PermissionModeAuto,
			config.PermissionModeAsk,
			config.PermissionModePlan,
		},
		InteractiveApproval:   true,
		SupportsAllowAlways:   true,
		SupportsNativeSandbox: true,
	}
}

func (h *ClaudeHarness) SupportsCompact() bool { return true }

func (h *ClaudeHarness) SupportsSteer() bool { return true }

func (h *ClaudeHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{
		ImageDelivery:          ImageDeliveryInlineBase64,
		MaxInlineImageBytes:    4 << 20,
		MaxImageDimension:      1568,
		MaxImagesPerTurn:       20,
		NativeDocumentMIMEs:    []string{"application/pdf"},
		MaxNativeDocumentBytes: 10 << 20,
	}
}

const claudeWorkspaceSandboxSettingsJSON = `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true}}`

// applyClaudeWorkspaceSandboxArgs injects Claude Code's native OS sandbox
// setting via --settings JSON when enabled is true, safely merging with any
// pre-existing --settings JSON object or file argument.
func applyClaudeWorkspaceSandboxArgs(args []string, enabled bool) []string {
	if !enabled {
		return args
	}
	out := append([]string(nil), args...)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == "--settings" && i+1 < len(out):
			if merged, ok := mergeClaudeSandboxSettingsValue(out[i+1]); ok {
				out[i+1] = merged
				return out
			}
		case strings.HasPrefix(out[i], "--settings="):
			raw := strings.TrimPrefix(out[i], "--settings=")
			if merged, ok := mergeClaudeSandboxSettingsValue(raw); ok {
				out[i] = "--settings=" + merged
				return out
			}
		}
	}
	return append(out, "--settings", claudeWorkspaceSandboxSettingsJSON)
}

func mergeClaudeSandboxSettingsValue(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return claudeWorkspaceSandboxSettingsJSON, true
	}
	data := []byte(trimmed)
	if !strings.HasPrefix(trimmed, "{") {
		fileBytes, err := os.ReadFile(trimmed)
		if err != nil {
			return "", false
		}
		data = fileBytes
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
		return "", false
	}
	sandbox, _ := doc["sandbox"].(map[string]any)
	if sandbox == nil {
		sandbox = make(map[string]any)
	}
	sandbox["enabled"] = true
	sandbox["autoAllowBashIfSandboxed"] = true
	doc["sandbox"] = sandbox
	merged, err := json.Marshal(doc)
	if err != nil {
		return "", false
	}
	return string(merged), true
}

func claudeCLIPermMode(mode string) string {
	switch mode {
	case config.PermissionModeAsk:
		return "default"
	case config.PermissionModePlan:
		return "plan"
	default:
		return "bypassPermissions"
	}
}

func (h *ClaudeHarness) Models(context.Context) ([]string, error) {
	return []string{"sonnet", "opus", "haiku"}, nil
}

func (h *ClaudeHarness) ModelDisplayNames(context.Context) map[string]string {
	return map[string]string{
		"sonnet": "Claude Sonnet",
		"opus":   "Claude Opus",
		"haiku":  "Claude Haiku",
	}
}

func (h *ClaudeHarness) ListCommands(_ context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{
		{Name: "compact", Description: "Compact current session context", Source: "harness"},
		{Name: "clear", Description: "Clear session history", Source: "harness"},
		{Name: "cost", Description: "Show session cost breakdown", Source: "harness"},
		{Name: "context", Description: "Inspect current context usage", Source: "harness"},
		{Name: "memory", Description: "View or edit memory files", Source: "harness"},
		{Name: "review", Description: "Review code changes", Source: "harness"},
		{Name: "init", Description: "Initialize project CLAUDE.md", Source: "harness"},
		{Name: "plan", Description: "Enter plan mode", Source: "harness"},
		{Name: "mcp", Description: "Show MCP server status", Source: "harness"},
		{Name: "doctor", Description: "Check runtime environment health", Source: "harness"},
		{Name: "help", Description: "Show available commands", Source: "harness"},
		{Name: "model", Description: "View or switch model", Source: "harness"},
		{Name: "fast", Description: "Toggle fast output mode", Source: "harness"},
		{Name: "export", Description: "Export current session", Source: "harness"},
		{Name: "permissions", Description: "View permission settings", Source: "harness"},
		{Name: "agents", Description: "View or manage subagents", Source: "harness"},
		{Name: "skills", Description: "List installed skills", Source: "harness"},
		{Name: "hooks", Description: "View hook configuration", Source: "harness"},
		{Name: "usage", Description: "View subscription quota and usage", Source: "harness"},
		{Name: "rewind", Description: "Rewind session to an earlier point", Source: "harness"},
		{Name: "rename", Description: "Rename current session", Source: "harness"},
	}

	h.mu.Lock()
	cached := append([]SlashCommand(nil), h.cmdCache[bot.ID]...)
	h.mu.Unlock()

	var localCmds, localSkills []SlashCommand
	if bot.Workspace != "" {
		localCmds = append(localCmds, scanMarkdownCommands(filepath.Join(bot.Workspace, ".claude", "commands"), "harness")...)
		localSkills = append(localSkills, scanSkillDirs(filepath.Join(bot.Workspace, ".claude", "skills"))...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		localCmds = append(localCmds, scanMarkdownCommands(filepath.Join(home, ".claude", "commands"), "harness")...)
		localSkills = append(localSkills, scanSkillDirs(filepath.Join(home, ".claude", "skills"))...)
	}
	localSkills = append(localSkills, scanSharedSkills(bot.Workspace)...)

	return mergeSlashCommands(cached, builtins, localCmds, localSkills), nil
}

func (h *ClaudeHarness) ListAgents(_ context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	builtins := []AgentInfo{
		{Name: "Explore", Description: "Fast read-only codebase exploration"},
		{Name: "Plan", Description: "Read-only research and architecture planning"},
		{Name: "general-purpose", Description: "General multi-step research and execution agent"},
	}
	var local []AgentInfo
	if bot.Workspace != "" {
		local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, ".claude", "agents"))...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		local = append(local, scanAgentsDir(filepath.Join(home, ".claude", "agents"))...)
	}
	return mergeAgents(local, builtins), nil
}

func (h *ClaudeHarness) Close() {
	h.pool.close()
}

func (h *ClaudeHarness) Reload() {
	h.pool.clear()
}

func (h *ClaudeHarness) resolveBinary() (string, bool) {
	return resolveBinaryFor("CLAUDE_BIN", "claude", h.binary)
}

func (h *ClaudeHarness) effectiveBinary() string {
	if bin, ok := h.resolveBinary(); ok {
		return bin
	}
	if strings.TrimSpace(h.binary) != "" {
		return h.binary
	}
	return envOr("CLAUDE_BIN", "claude")
}

func normalizedReadOnlyPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, dir := range paths {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir] = struct{}{}
		out = append(out, dir)
	}
	sort.Strings(out)
	return out
}

func (p *claudeProc) coversReadOnlyPaths(paths []string) bool {
	for _, dir := range paths {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if _, ok := p.readOnlyPaths[dir]; !ok {
			return false
		}
	}
	return true
}

func (h *ClaudeHarness) proc(opts RunOptions) (*claudeProc, func(), error) {
	bot := opts.Bot
	bin := h.effectiveBinary()
	mode := EffectivePermissionMode(opts)
	agent := strings.TrimSpace(bot.Agent)
	needPromptTool := mode != config.PermissionModeAuto && !opts.isTextOnly()
	envDigest := poolEnvDigest(opts)
	return h.pool.acquire(
		bot.ID,
		func(p *claudeProc) bool {
			return p.binary == bin &&
				p.workspace == bot.Workspace &&
				p.model == bot.Model &&
				p.agent == agent &&
				opts.SessionID != "" &&
				p.sessionID == opts.SessionID &&
				p.permissionMode == mode &&
				p.hasPromptTool == needPromptTool &&
				p.workspaceSandbox == opts.WorkspaceSandbox &&
				p.envDigest == envDigest &&
				p.coversReadOnlyPaths(opts.ReadOnlyPaths)
		},
		func() (*claudeProc, error) {
			return h.startProc(bin, opts, false)
		},
	)
}

func (h *ClaudeHarness) CleanupSession(_ context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	for _, p := range h.pool.popMatching(func(p *claudeProc) bool {
		return p.sessionID == sessionID
	}) {
		p.kill()
	}
	h.mu.Lock()
	workDir := ""
	if h.probeSessions != nil {
		workDir = h.probeSessions[sessionID]
		delete(h.probeSessions, sessionID)
	}
	h.mu.Unlock()
	if workDir == "" || !strings.Contains(filepath.Base(workDir), "pebble-cache-probe-") {
		return nil
	}
	cfgDir := claudeConfigDir()
	if cfgDir == "" {
		return nil
	}
	encoded := strings.NewReplacer("/", "-", "\\", "-", ".", "-").Replace(filepath.Clean(workDir))
	if encoded == "" {
		return nil
	}
	projDir := filepath.Join(cfgDir, "projects", encoded)
	_ = os.Remove(filepath.Join(projDir, sessionID+".jsonl"))
	_ = os.Remove(projDir)
	return nil
}

func (h *ClaudeHarness) startProc(bin string, opts RunOptions, ephemeral bool) (*claudeProc, error) {
	bot := opts.Bot
	mode := EffectivePermissionMode(opts)
	textOnly := opts.isTextOnly()
	isComputerUse := opts.isComputerUseRole()
	skipWorkspaceWrites := shouldAvoidWorkspaceMutation(opts)
	needPromptTool := mode != config.PermissionModeAuto && !textOnly

	if !skipWorkspaceWrites {
		claudeMD := filepath.Join(bot.Workspace, "CLAUDE.md")
		const (
			wantClaudeMD   = "@_shared/" + config.PlatformInstructionsFilename + "\n@AGENTS.md\n"
			legacyClaudeMD = "@_shared/" + config.LegacyPlatformInstructionsFilename + "\n@AGENTS.md\n"
		)
		if cur, err := os.ReadFile(claudeMD); os.IsNotExist(err) || (err == nil && (string(cur) == "@AGENTS.md\n" || string(cur) == legacyClaudeMD)) {
			_ = os.WriteFile(claudeMD, []byte(wantClaudeMD), 0o644)
		}
		_ = config.EnsureClaudeWorkspaceSkill(bot.Workspace)
	}

	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
	if !textOnly {
		args = append(args, "--include-partial-messages")
	}
	if bot.Model != "" {
		args = append(args, "--model", bot.Model)
	}
	agent := strings.TrimSpace(bot.Agent)
	if agent != "" && !textOnly {
		args = append(args, "--agent", agent)
	}
	if ephemeral {
		args = append(args, "--no-session-persistence")
	} else if opts.SessionID != "" {
		args = append(args, "--resume", opts.SessionID)
	}
	args = append(args, "--permission-mode", claudeCLIPermMode(mode))
	if needPromptTool {
		args = append(args, "--permission-prompt-tool", "stdio")
	}
	if !textOnly {
		appendPrompt := strings.TrimSpace(opts.SystemPromptAppend)
		if appendPrompt == "" && skipWorkspaceWrites && !isComputerUse {
			appendPrompt = readPlatformInstructions(opts.PlatformInstructionsPath)
		}
		if appendPrompt != "" {
			args = append(args, "--append-system-prompt", appendPrompt)
		}
	}
	args = append(args, "--settings", `{"disableAllHooks":true}`)
	args = applyClaudeWorkspaceSandboxArgs(args, opts.WorkspaceSandbox)
	roDirs := normalizedReadOnlyPaths(opts.ReadOnlyPaths)
	var readOnlySet map[string]struct{}
	if len(roDirs) > 0 {
		readOnlySet = make(map[string]struct{}, len(roDirs))
		for _, dir := range roDirs {
			readOnlySet[dir] = struct{}{}
			args = append(args, "--add-dir", dir)
		}
	}
	if textOnly {
		args = append(args, "--mcp-config", `{"mcpServers":{}}`, "--strict-mcp-config", "--tools", "", "--disable-slash-commands")
	} else if len(opts.MCPCommand) > 0 {
		mcp, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
			config.MCPServerName: map[string]any{"command": opts.MCPCommand[0], "args": opts.MCPCommand[1:], "env": opts.MCPEnv},
		}})
		args = append(args, "--mcp-config", string(mcp))
		if isComputerUse || opts.Ephemeral {
			args = append(args, "--strict-mcp-config")
		}
	} else if isComputerUse {
		args = append(args, "--mcp-config", `{"mcpServers":{}}`, "--strict-mcp-config")
	}

	cmd := exec.Command(bin, args...)
	cmd.Dir = bot.Workspace
	cmd.Env = nil
	for _, kv := range augmentedEnv(nil) {
		if !strings.HasPrefix(kv, "ANTHROPIC_") && !strings.HasPrefix(kv, "CLAUDECODE=") &&
			!strings.HasPrefix(kv, "CLAUDE_CODE_") && !strings.HasPrefix(kv, "CLAUDE_AGENT_SDK_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = procEnv(cmd, opts)
	lp, err := startLineProc(cmd)
	if err != nil {
		return nil, err
	}
	return &claudeProc{
		lineProc:         lp,
		binary:           bin,
		workspace:        bot.Workspace,
		model:            bot.Model,
		agent:            agent,
		sessionID:        opts.SessionID,
		permissionMode:   mode,
		hasPromptTool:    needPromptTool,
		workspaceSandbox: opts.WorkspaceSandbox,
		envDigest:        poolEnvDigest(opts),
		readOnlyPaths:    readOnlySet,
	}, nil
}

func (h *ClaudeHarness) drop(botID string, p *claudeProc) {
	h.pool.drop(botID, p)
}

func (h *ClaudeHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot := opts.Bot

	var (
		p        *claudeProc
		release  func()
		err      error
		unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	)
	if unpooled {
		bin := h.effectiveBinary()
		p, release, err = h.pool.acquireUnpooled(func() (*claudeProc, error) {
			return h.startProc(bin, opts, opts.Ephemeral)
		})
		if err != nil {
			return nil, err
		}
		defer release()
	} else {
		p, release, err = h.proc(opts)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	dropProc := func() {
		if unpooled {
			release()
		} else {
			h.drop(bot.ID, p)
		}
	}

	caps := h.MediaCapabilities()
	err = p.send(buildClaudeUserMessage(opts.Prompt, opts.Attachments, caps))
	if err != nil {
		dropProc()
		return nil, fmt.Errorf("claude process: %w", err)
	}

	partial := &TurnResult{
		BotID:     bot.ID,
		SessionID: opts.SessionID,
		Provider:  claudeProviderFromEnv(opts.ExtraEnv, bot.Env),
		Model:     strings.TrimSpace(bot.Model),
	}
	var runtimeModel string
	var texts []string
	var stepOrder []string
	stepUsages := make(map[string]StepUsage)
	sawToolUse := false
	var curStreamMsgID string
	streamedTextMsgIDs := make(map[string]bool)
	var streamedTextPending bool
	var streamedTextBuf strings.Builder
	streamedToolIDs := make(map[string]bool)
	streamedToolNames := make(map[string]int)
	partialText := func() string {
		if tail := strings.TrimSpace(streamedTextBuf.String()); tail != "" {
			return tail
		}
		return lastNonEmptyText(texts)
	}
	needTextBreak := false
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

	var planTracker claudePlanTracker
	steerCh := opts.SteerCh
	if opts.isTextOnly() || IsCompactCommand(opts.Prompt) {
		steerCh = nil
	}

	for {
		select {
		case <-ctx.Done():
			cancelAllPerms()
			partial.Text = partialText()
			graceful := false
			if !unpooled && p.alive() {
				intReq := map[string]any{
					"type":       "control_request",
					"request_id": "hub-int-" + randHex(6),
					"request": map[string]any{
						"subtype": "interrupt",
					},
				}
				if p.send(intReq) == nil {
					timer := time.NewTimer(h.effectiveInterruptWait())
				waitInt:
					for {
						select {
						case line, ok := <-p.lines:
							if !ok {
								break waitInt
							}
							var ie claudeEvent
							if json.Unmarshal(line, &ie) == nil && ie.Type == "result" {
								if ie.SessionID != "" {
									partial.SessionID = ie.SessionID
									p.sessionID = ie.SessionID
								}
								graceful = true
								break waitInt
							}
						case <-timer.C:
							break waitInt
						}
					}
					timer.Stop()
				}
			}
			if !graceful {
				dropProc()
			}
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)

		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			sendErr := p.send(buildClaudeUserMessage(req.Prompt, req.Attachments, caps))
			if sendErr == nil && (len(texts) > 0 || streamedTextBuf.Len() > 0) {
				needTextBreak = true
			}
			if req.ResultCh != nil {
				select {
				case req.ResultCh <- sendErr:
				default:
				}
			}

		case line, ok := <-p.lines:
			if !ok {
				cancelAllPerms()
				partial.Text = partialText()
				dropProc()
				return partial, fmt.Errorf("claude failed for bot %q: %s", bot.ID, p.exitDetail())
			}
			var evt claudeEvent
			if json.Unmarshal(line, &evt) != nil {
				continue
			}
			if evt.SessionID != "" {
				partial.SessionID = evt.SessionID
				p.sessionID = evt.SessionID
				if opts.ProbeMode && bot.Workspace != "" {
					h.mu.Lock()
					if h.probeSessions == nil {
						h.probeSessions = make(map[string]string)
					}
					h.probeSessions[evt.SessionID] = bot.Workspace
					h.mu.Unlock()
				}
			}
			switch evt.Type {
			case "control_request":
				if evt.RequestID == "" || evt.Request == nil {
					continue
				}
				if evt.Request.Subtype != "can_use_tool" {
					_ = p.send(map[string]any{
						"type": "control_response",
						"response": map[string]any{
							"subtype":    "error",
							"request_id": evt.RequestID,
							"error":      fmt.Sprintf("unsupported control_request subtype %q", evt.Request.Subtype),
						},
					})
					continue
				}
				reqID := evt.RequestID
				toolName := strings.TrimSpace(evt.Request.ToolName)
				if toolName == "" {
					toolName = "tool"
				}
				origInput := evt.Request.Input
				suggestions := evt.Request.PermissionSuggestions
				if strings.EqualFold(toolName, "AskUserQuestion") && opts.OnQuestion != nil {
					if qReq, ok := claudeAskUserQuestionRequest(reqID, origInput); ok {
						qCtx, qCancel := context.WithCancel(ctx)
						qEntry := &activePermEntry{cancel: qCancel}
						permMu.Lock()
						if prev, exists := activePerms[reqID]; exists {
							prev.cancel()
						}
						activePerms[reqID] = qEntry
						permMu.Unlock()
						go func() {
							defer qCancel()
							resp, qErr := opts.OnQuestion(qCtx, qReq)
							permMu.Lock()
							if activePerms[reqID] == qEntry {
								delete(activePerms, reqID)
							}
							permMu.Unlock()
							if qCtx.Err() != nil && ctx.Err() == nil {
								return
							}
							if !p.alive() {
								return
							}
							if qErr != nil || resp.Cancelled {
								reason := strings.TrimSpace(resp.Message)
								if reason == "" {
									reason = "User cancelled question"
								}
								_ = p.send(map[string]any{
									"type": "control_response",
									"response": map[string]any{
										"subtype":    "success",
										"request_id": reqID,
										"response": map[string]any{
											"behavior": "deny",
											"message":  reason,
										},
									},
								})
								return
							}
							updatedInput := make(map[string]any, len(origInput)+1)
							for k, v := range origInput {
								updatedInput[k] = v
							}
							updatedInput["answers"] = claudeAskUserQuestionAnswers(origInput, resp.Answers)
							_ = p.send(map[string]any{
								"type": "control_response",
								"response": map[string]any{
									"subtype":    "success",
									"request_id": reqID,
									"response": map[string]any{
										"behavior":     "allow",
										"updatedInput": updatedInput,
									},
								},
							})
						}()
						continue
					}
				}
				title, summary := SummarizeToolCall(toolName, origInput)
				if summary == "" {
					summary = strings.TrimSpace(evt.Request.BlockedPath)
				}
				if summary == "" {
					summary = strings.TrimSpace(evt.Request.DecisionReason)
				}
				permReq := PermissionRequest{
					ID:       reqID,
					ToolName: toolName,
					Kind:     ClassifyToolKind(toolName),
					Title:    title,
					Summary:  summary,
					RawInput: origInput,
					Options:  StandardPermissionOptions(true),
				}
				pCtx, pCancel := context.WithCancel(ctx)
				permEntry := &activePermEntry{cancel: pCancel}
				permMu.Lock()
				if prev, exists := activePerms[reqID]; exists {
					prev.cancel()
				}
				activePerms[reqID] = permEntry
				permMu.Unlock()
				go func() {
					defer pCancel()
					resp := ResolveApprovalDecision(pCtx, opts, permReq)
					permMu.Lock()
					if activePerms[reqID] == permEntry {
						delete(activePerms, reqID)
					}
					permMu.Unlock()
					if pCtx.Err() != nil && ctx.Err() == nil {
						return
					}
					if !p.alive() {
						return
					}
					if resp.Decision == "allow_once" || resp.Decision == "allow_always" {
						updatedInput := origInput
						if updatedInput == nil {
							updatedInput = map[string]any{}
						}
						allowBody := map[string]any{
							"behavior":     "allow",
							"updatedInput": updatedInput,
						}
						if resp.Decision == "allow_always" && len(suggestions) > 0 {
							allowBody["updatedPermissions"] = suggestions
						}
						_ = p.send(map[string]any{
							"type": "control_response",
							"response": map[string]any{
								"subtype":    "success",
								"request_id": reqID,
								"response":   allowBody,
							},
						})
						return
					}
					reason := strings.TrimSpace(resp.Reason)
					if reason == "" {
						reason = "User denied permission"
					}
					_ = p.send(map[string]any{
						"type": "control_response",
						"response": map[string]any{
							"subtype":    "success",
							"request_id": reqID,
							"response": map[string]any{
								"behavior": "deny",
								"message":  reason,
							},
						},
					})
				}()
			case "system":
				if evt.Subtype == "init" {
					if m := strings.TrimSpace(evt.Model); m != "" {
						runtimeModel = m
						partial.Model = m
					}
					if len(evt.SlashCommands) > 0 || len(evt.Skills) > 0 {
						var list []SlashCommand
						for _, name := range evt.SlashCommands {
							list = append(list, SlashCommand{Name: name, Source: "harness"})
						}
						for _, name := range evt.Skills {
							list = append(list, SlashCommand{Name: name, Source: "skill"})
						}
						h.mu.Lock()
						if h.cmdCache == nil {
							h.cmdCache = make(map[string][]SlashCommand)
						}
						h.cmdCache[bot.ID] = list
						h.mu.Unlock()
					}
				}
			case "stream_event":
				if evt.Event == nil {
					continue
				}
				if strings.TrimSpace(evt.ParentToolUseID) != "" || evt.IsSidechain {
					continue
				}
				se := evt.Event
				switch se.Type {
				case "message_start":
					if se.Message != nil {
						nextID := strings.TrimSpace(se.Message.ID)
						if nextID != "" && curStreamMsgID != "" && nextID != curStreamMsgID && (len(texts) > 0 || streamedTextBuf.Len() > 0) {
							needTextBreak = true
						}
						curStreamMsgID = nextID
						if m := strings.TrimSpace(se.Message.Model); m != "" {
							runtimeModel = m
							partial.Model = m
						}
					}
				case "content_block_start":
					if se.ContentBlock == nil {
						continue
					}
					switch se.ContentBlock.Type {
					case "text":
						if se.ContentBlock.Text != "" {
							if needTextBreak {
								needTextBreak = false
								if opts.OnTextBreak != nil {
									opts.OnTextBreak()
								}
							}
							if curStreamMsgID != "" {
								streamedTextMsgIDs[curStreamMsgID] = true
							} else {
								streamedTextPending = true
							}
							streamedTextBuf.WriteString(se.ContentBlock.Text)
							if opts.OnText != nil {
								opts.OnText(se.ContentBlock.Text)
							}
						}
					case "thinking":
						if se.ContentBlock.Thinking != "" && opts.OnThought != nil {
							opts.OnThought(se.ContentBlock.Thinking)
						}
					case "tool_use":
						sawToolUse = true
						name := strings.TrimSpace(se.ContentBlock.Name)
						if name == "" {
							continue
						}
						id := strings.TrimSpace(se.ContentBlock.ID)
						if id != "" {
							if streamedToolIDs[id] {
								continue
							}
							streamedToolIDs[id] = true
						} else {
							streamedToolNames[name]++
						}
						partial.Tools = append(partial.Tools, name)
						if opts.OnToolUse != nil {
							opts.OnToolUse(name)
						}
					}
				case "content_block_delta":
					if se.Delta != nil && se.Delta.Type == "text_delta" && se.Delta.Text != "" {
						if needTextBreak {
							needTextBreak = false
							if opts.OnTextBreak != nil {
								opts.OnTextBreak()
							}
						}
						if curStreamMsgID != "" {
							streamedTextMsgIDs[curStreamMsgID] = true
						} else {
							streamedTextPending = true
						}
						streamedTextBuf.WriteString(se.Delta.Text)
						if opts.OnText != nil {
							opts.OnText(se.Delta.Text)
						}
					} else if se.Delta != nil && se.Delta.Type == "thinking_delta" && se.Delta.Thinking != "" {
						if opts.OnThought != nil {
							opts.OnThought(se.Delta.Thinking)
						}
					}
				}
			case "assistant":
				if evt.Message == nil {
					continue
				}
				if strings.TrimSpace(evt.ParentToolUseID) != "" || evt.IsSidechain {
					continue
				}
				if m := strings.TrimSpace(evt.Message.Model); m != "" {
					runtimeModel = m
					partial.Model = m
				}
				if u := evt.Message.Usage; u != nil && (u.InputTokens > 0 || u.CacheRead > 0 || u.CacheWrite > 0) {
					key := strings.TrimSpace(evt.Message.ID)
					if key == "" {
						key = fmt.Sprintf("__anon_%d", len(stepOrder))
					}
					if _, exists := stepUsages[key]; !exists {
						stepOrder = append(stepOrder, key)
					}
					stepUsages[key] = StepUsage{
						InputTokens:        u.InputTokens,
						OutputTokens:       u.OutputTokens,
						CacheReadTokens:    u.CacheRead,
						CacheWriteTokens:   u.CacheWrite,
						CacheWrite1hTokens: u.cacheWrite1h(),
					}
				}
				msgID := strings.TrimSpace(evt.Message.ID)
				alreadyStreamedText := streamedTextPending || (msgID != "" && streamedTextMsgIDs[msgID])
				sawAssistantText := false
				for _, c := range evt.Message.Content {
					switch c.Type {
					case "text":
						if t := strings.TrimSpace(c.Text); t != "" {
							texts = append(texts, t)
							sawAssistantText = true
							if !alreadyStreamedText {
								if needTextBreak {
									needTextBreak = false
									if opts.OnTextBreak != nil {
										opts.OnTextBreak()
									}
								}
								if opts.OnText != nil {
									opts.OnText(c.Text)
								}
							}
						}
					case "tool_use":
						sawToolUse = true
						name := strings.TrimSpace(c.Name)
						if name == "" {
							continue
						}
						if opts.OnPlan != nil && len(c.Input) > 0 {
							planTracker.handleToolUse(name, c.Input, opts.OnPlan)
						}
						id := strings.TrimSpace(c.ID)
						if id != "" {
							if streamedToolIDs[id] {
								continue
							}
							streamedToolIDs[id] = true
						} else if streamedToolNames[name] > 0 {
							streamedToolNames[name]--
							continue
						}
						partial.Tools = append(partial.Tools, name)
						if opts.OnToolUse != nil {
							opts.OnToolUse(name)
						}
					}
				}
				if sawAssistantText {
					streamedTextBuf.Reset()
					needTextBreak = true
					if streamedTextPending {
						streamedTextPending = false
						if msgID != "" {
							streamedTextMsgIDs[msgID] = true
						}
					}
				}
			case "result":
				if evt.IsError {
					cancelAllPerms()
					partial.Text = partialText()
					dropProc()
					return partial, fmt.Errorf("claude failed for bot %q: %s", bot.ID, evt.Result)
				}
				if m := strings.TrimSpace(evt.Model); m != "" {
					runtimeModel = m
				}
				if runtimeModel == "" && len(evt.ModelUsage) == 1 {
					for k := range evt.ModelUsage {
						if k = strings.TrimSpace(k); k != "" {
							runtimeModel = k
						}
					}
				}
				if runtimeModel != "" {
					partial.Model = runtimeModel
				}
				text := strings.TrimSpace(evt.Result)
				if text == "" {
					text = partialText()
				}
				usage := Usage{CostUSD: evt.TotalCost}
				for _, id := range stepOrder {
					su := stepUsages[id]
					usage.RecordStepWithCacheTTL(su.InputTokens, su.OutputTokens, su.CacheReadTokens, su.CacheWriteTokens, su.CacheWrite1hTokens)
				}
				if evt.Usage != nil {
					usage.InputTokens = evt.Usage.InputTokens
					usage.OutputTokens = evt.Usage.OutputTokens
					usage.CacheReadTokens = evt.Usage.CacheRead
					usage.CacheWriteTokens = evt.Usage.CacheWrite
					if w1h := evt.Usage.cacheWrite1h(); w1h > 0 {
						usage.CacheWrite1hTokens = w1h
					}
				}
				if w := extractClaudeContextWindow(evt.ModelUsage, runtimeModel, bot.Model); w > 0 {
					usage.ContextWindowTokens = w
				}
				if len(stepOrder) == 0 && sawToolUse {
					usage.AggregatedOnly = true
				}
				return finish(partial, text, usage, started), nil
			}
		}
	}
}

func buildClaudeUserMessage(prompt string, attachments []Attachment, caps MediaCapabilities) map[string]any {
	promptText := AppendAttachmentContextWithCaps(prompt, attachments, caps)
	var userContent any = promptText
	var blocks []map[string]any
	for _, img := range readImageAttachmentsWithCaps(attachments, caps) {
		blocks = append(blocks, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": img.MimeType,
				"data":       img.DataB64,
			},
		})
	}
	for _, doc := range readNativeDocumentAttachments(attachments, caps) {
		blocks = append(blocks, map[string]any{
			"type": "document",
			"source": map[string]any{
				"type":       "base64",
				"media_type": doc.MimeType,
				"data":       doc.DataB64,
			},
		})
	}
	if len(blocks) > 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": promptText,
		})
		userContent = blocks
	}
	return map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": userContent},
	}
}

func ctxErr(ctx context.Context, botID string, timeoutSec int) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("bot %q timed out after %ds", botID, timeoutSec)
	}
	return fmt.Errorf("bot %q interrupted", botID)
}

func finish(partial *TurnResult, text string, usage Usage, started time.Time) *TurnResult {
	dur := time.Since(started)
	return &TurnResult{
		BotID:      partial.BotID,
		SessionID:  partial.SessionID,
		Provider:   partial.Provider,
		Model:      partial.Model,
		Text:       text,
		Tools:      partial.Tools,
		DurationMs: dur.Milliseconds(),
		Duration:   dur,
		Usage:      usage,
	}
}

func claudeModelUsageWindow(v any) (window int, totalInput int) {
	mu, ok := v.(map[string]any)
	if !ok {
		return 0, 0
	}
	if w, ok := mu["contextWindow"].(float64); ok && w > 0 {
		window = int(w)
	}
	for _, k := range []string{"inputTokens", "cacheReadInputTokens", "cacheCreationInputTokens"} {
		if n, ok := mu[k].(float64); ok && n > 0 {
			totalInput += int(n)
		}
	}
	return window, totalInput
}

func normalizeClaudeModelKey(m string) string {
	s := strings.ToLower(strings.TrimSpace(m))
	if idx := strings.IndexByte(s, '['); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func extractClaudeContextWindow(modelUsage map[string]any, runtimeModel, botModel string) int {
	if len(modelUsage) == 0 {
		return 0
	}
	candidates := []string{strings.TrimSpace(runtimeModel), strings.TrimSpace(botModel)}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if v, ok := modelUsage[cand]; ok {
			if w, _ := claudeModelUsageWindow(v); w > 0 {
				return w
			}
		}
	}
	for _, cand := range candidates {
		normCand := normalizeClaudeModelKey(cand)
		if normCand == "" {
			continue
		}
		bestKey := ""
		bestWin := 0
		for k, v := range modelUsage {
			if normalizeClaudeModelKey(k) != normCand {
				continue
			}
			if w, _ := claudeModelUsageWindow(v); w > 0 {
				if bestKey == "" || k < bestKey {
					bestKey = k
					bestWin = w
				}
			}
		}
		if bestWin > 0 {
			return bestWin
		}
	}
	bestKey := ""
	bestInput := -1
	bestWin := 0
	for k, v := range modelUsage {
		w, inp := claudeModelUsageWindow(v)
		if w <= 0 {
			continue
		}
		if inp > bestInput || (inp == bestInput && (bestKey == "" || k < bestKey)) {
			bestKey = k
			bestInput = inp
			bestWin = w
		}
	}
	return bestWin
}

type claudePlanTask struct {
	id         string
	subject    string
	activeForm string
	status     string
}

type claudePlanTracker struct {
	tasks []claudePlanTask
	index map[string]int
}

func (t *claudePlanTracker) handleToolUse(name string, input map[string]any, onPlan func(PlanProgress)) {
	if onPlan == nil || len(input) == 0 {
		return
	}
	switch {
	case strings.EqualFold(name, "TodoWrite"):
		rawTodos, ok := input["todos"].([]any)
		if !ok || len(rawTodos) == 0 {
			return
		}
		done := 0
		total := 0
		current := ""
		firstPending := ""
		lastLabel := ""
		for _, item := range rawTodos {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			content, _ := m["content"].(string)
			activeForm, _ := m["activeForm"].(string)
			status, _ := m["status"].(string)
			label := strings.TrimSpace(activeForm)
			if label == "" {
				label = strings.TrimSpace(content)
			}
			if label == "" {
				continue
			}
			total++
			lastLabel = label
			switch strings.ToLower(strings.TrimSpace(status)) {
			case "completed", "done":
				done++
			case "in_progress", "inprogress", "active":
				if current == "" {
					current = label
				}
			default:
				if firstPending == "" {
					firstPending = strings.TrimSpace(content)
					if firstPending == "" {
						firstPending = label
					}
				}
			}
		}
		if total == 0 {
			return
		}
		if current == "" {
			current = firstPending
		}
		if current == "" {
			current = lastLabel
		}
		onPlan(PlanProgress{Done: done, Total: total, Current: current})

	case strings.EqualFold(name, "TaskCreate"):
		subject, _ := input["subject"].(string)
		activeForm, _ := input["activeForm"].(string)
		subject = strings.TrimSpace(subject)
		activeForm = strings.TrimSpace(activeForm)
		if subject == "" {
			return
		}
		if t.index == nil {
			t.index = make(map[string]int)
		}
		id := fmt.Sprintf("%d", len(t.tasks)+1)
		if rawID, ok := input["id"]; ok && strings.TrimSpace(fmt.Sprint(rawID)) != "" {
			id = strings.TrimSpace(fmt.Sprint(rawID))
		}
		t.index[id] = len(t.tasks)
		t.tasks = append(t.tasks, claudePlanTask{
			id:         id,
			subject:    subject,
			activeForm: activeForm,
			status:     "pending",
		})
		t.emit(onPlan)

	case strings.EqualFold(name, "TaskUpdate"):
		rawID, ok := input["taskId"]
		if !ok {
			rawID = input["id"]
		}
		id := strings.TrimSpace(fmt.Sprint(rawID))
		if id == "" || t.index == nil {
			return
		}
		idx, exists := t.index[id]
		if !exists || idx < 0 || idx >= len(t.tasks) {
			return
		}
		if st, ok := input["status"].(string); ok && strings.TrimSpace(st) != "" {
			t.tasks[idx].status = strings.ToLower(strings.TrimSpace(st))
		}
		if subj, ok := input["subject"].(string); ok && strings.TrimSpace(subj) != "" {
			t.tasks[idx].subject = strings.TrimSpace(subj)
		}
		if af, ok := input["activeForm"].(string); ok && strings.TrimSpace(af) != "" {
			t.tasks[idx].activeForm = strings.TrimSpace(af)
		}
		t.emit(onPlan)
	}
}

func (t *claudePlanTracker) emit(onPlan func(PlanProgress)) {
	done := 0
	total := 0
	current := ""
	firstPending := ""
	lastLabel := ""
	for _, task := range t.tasks {
		if task.status == "deleted" {
			continue
		}
		total++
		label := task.activeForm
		if label == "" {
			label = task.subject
		}
		lastLabel = label
		switch task.status {
		case "completed", "done":
			done++
		case "in_progress", "inprogress", "active":
			if current == "" {
				current = label
			}
		default:
			if firstPending == "" {
				firstPending = task.subject
			}
		}
	}
	if total == 0 {
		return
	}
	if current == "" {
		current = firstPending
	}
	if current == "" {
		current = lastLabel
	}
	onPlan(PlanProgress{Done: done, Total: total, Current: current})
}

func claudeAskUserQuestionRequest(reqID string, input map[string]any) (QuestionRequest, bool) {
	if len(input) == 0 {
		return QuestionRequest{}, false
	}
	rawQs, ok := input["questions"].([]any)
	if !ok || len(rawQs) == 0 {
		return QuestionRequest{}, false
	}
	fields := make([]QuestionField, 0, len(rawQs))
	for i, item := range rawQs {
		qm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		questionText, _ := qm["question"].(string)
		header, _ := qm["header"].(string)
		multiSelect, _ := qm["multiSelect"].(bool)
		questionText = strings.TrimSpace(questionText)
		header = strings.TrimSpace(header)
		if questionText == "" && header == "" {
			continue
		}
		key := questionText
		if key == "" {
			key = fmt.Sprintf("q%d", i+1)
		}
		title := header
		desc := questionText
		if title == "" {
			title = questionText
			desc = ""
		}
		var qOpts []QuestionOption
		if rawOpts, ok := qm["options"].([]any); ok {
			for _, oItem := range rawOpts {
				om, ok := oItem.(map[string]any)
				if !ok {
					continue
				}
				lbl, _ := om["label"].(string)
				optDesc, _ := om["description"].(string)
				lbl = strings.TrimSpace(lbl)
				if lbl == "" {
					continue
				}
				qOpts = append(qOpts, QuestionOption{
					Value:       lbl,
					Label:       lbl,
					Description: strings.TrimSpace(optDesc),
				})
			}
		}
		fType := "text"
		if len(qOpts) > 0 {
			if multiSelect {
				fType = "multi"
			} else {
				fType = "single"
			}
		}
		fields = append(fields, QuestionField{
			Key:         key,
			Title:       title,
			Description: desc,
			Type:        fType,
			Required:    true,
			Options:     qOpts,
			Custom:      true,
		})
	}
	if len(fields) == 0 {
		return QuestionRequest{}, false
	}
	return QuestionRequest{
		ID:     reqID,
		Fields: fields,
	}, true
}

func claudeAskUserQuestionAnswers(input map[string]any, answers map[string]any) map[string]string {
	out := make(map[string]string, len(answers))
	for k, v := range answers {
		vals := toStringList(v)
		if len(vals) > 0 {
			out[k] = strings.Join(vals, ", ")
		}
	}
	if rawQs, ok := input["questions"].([]any); ok {
		for i, item := range rawQs {
			qm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			questionText, _ := qm["question"].(string)
			questionText = strings.TrimSpace(questionText)
			if questionText == "" {
				continue
			}
			if _, exists := out[questionText]; exists {
				continue
			}
			if v, ok := answers[fmt.Sprintf("q%d", i+1)]; ok {
				if vals := toStringList(v); len(vals) > 0 {
					out[questionText] = strings.Join(vals, ", ")
				}
			}
		}
	}
	return out
}

