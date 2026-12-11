package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bot-hub/internal/config"
)

// ACPOptions configures a generic ACP (Agent Client Protocol) stdio harness.
type ACPOptions struct {
	Kind            string
	Label           string
	Binaries        []string
	Args            []string
	EnvPrefix       string
	ConfigDir       string
	DefaultModels   []string
	BuiltinCommands []SlashCommand
}

// ACPHarness runs an Agent Client Protocol (JSON-RPC 2.0 over stdio) agent CLI.
type ACPHarness struct {
	opts     ACPOptions
	pool     procPool[*acpClient]
	commands acpCommandCache
}

func NewCodeBuddyHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "codebuddy",
		Label:         "CodeBuddy CLI",
		Binaries:      []string{"codebuddy"},
		Args:          []string{"--acp"},
		EnvPrefix:     "CODEBUDDY",
		ConfigDir:     ".codebuddy",
		DefaultModels: []string{"deepseek-v3", "deepseek-r1", "hunyuan-turbos"},
	})
}

func NewQoderHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "qoder",
		Label:         "Qoder CLI",
		Binaries:      []string{"qoderclicn", "qoder"},
		Args:          []string{"acp"},
		EnvPrefix:     "QODER",
		ConfigDir:     ".qoder",
		DefaultModels: []string{"auto", "qwen3-coder-plus"},
	})
}

func NewTraeHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "trae",
		Label:         "Trae CLI",
		Binaries:      []string{"traecli"},
		Args:          []string{"acp", "serve"},
		EnvPrefix:     "TRAE",
		ConfigDir:     ".trae",
		DefaultModels: []string{"auto"},
	})
}

func NewGrokHarness() *ACPHarness {
	return NewACPHarness(ACPOptions{
		Kind:          "grok",
		Label:         "Grok CLI",
		Binaries:      []string{"grok"},
		Args:          []string{"agent", "stdio"},
		EnvPrefix:     "GROK",
		ConfigDir:     ".grok",
		DefaultModels: []string{"grok-4", "grok-code-fast-1"},
	})
}

func NewACPHarness(opts ACPOptions) *ACPHarness {
	return &ACPHarness{opts: opts}
}

func (h *ACPHarness) Kind() string  { return h.opts.Kind }
func (h *ACPHarness) Label() string { return h.opts.Label }

func (h *ACPHarness) PermissionCapabilities() PermissionCapabilities {
	return acpPermissionCapabilities()
}

func (h *ACPHarness) ListCommands(_ context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := h.opts.BuiltinCommands
	if len(builtins) == 0 {
		builtins = []SlashCommand{
			{Name: "clear", Description: "Clear session history", Source: "harness"},
			{Name: "plan", Description: "Switch to plan mode", Source: "harness"},
			{Name: "review", Description: "Review code changes", Source: "harness"},
			{Name: "init", Description: "Initialize project config", Source: "harness"},
			{Name: "help", Description: "Show available commands", Source: "harness"},
		}
	}

	cached := h.commands.get(bot.ID)

	var local []SlashCommand
	if dir := strings.TrimSpace(h.opts.ConfigDir); dir != "" {
		if bot.Workspace != "" {
			local = append(local, scanMarkdownCommands(filepath.Join(bot.Workspace, dir, "commands"), "harness")...)
			local = append(local, scanSkillDirs(filepath.Join(bot.Workspace, dir, "skills"))...)
		}
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanMarkdownCommands(filepath.Join(home, dir, "commands"), "harness")...)
			local = append(local, scanSkillDirs(filepath.Join(home, dir, "skills"))...)
		}
	}
	local = append(local, scanSharedSkills(bot.Workspace)...)
	return mergeSlashCommands(cached, builtins, local), nil
}

func (h *ACPHarness) ListAgents(_ context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	var local []AgentInfo
	if dir := strings.TrimSpace(h.opts.ConfigDir); dir != "" {
		if bot.Workspace != "" {
			local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, dir, "agents"))...)
		}
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanAgentsDir(filepath.Join(home, dir, "agents"))...)
		}
	}
	return mergeAgents(local), nil
}

func (h *ACPHarness) Models(context.Context) ([]string, error) {
	return append([]string(nil), h.opts.DefaultModels...), nil
}

func (h *ACPHarness) Close() {
	h.pool.close()
}

// Reload terminates cached ACP processes so updated settings apply on the next turn.
func (h *ACPHarness) Reload() {
	h.pool.clear()
}

func (h *ACPHarness) resolveBinary() (string, error) {
	if h.opts.EnvPrefix != "" {
		if v := strings.TrimSpace(os.Getenv(h.opts.EnvPrefix + "_BIN")); v != "" {
			return v, nil
		}
	}
	for _, bin := range h.opts.Binaries {
		if p, ok := findBinary(bin); ok {
			return p, nil
		}
	}
	if len(h.opts.Binaries) > 0 {
		return h.opts.Binaries[0], nil
	}
	return "", fmt.Errorf("no binary configured for harness %q", h.opts.Kind)
}

func (h *ACPHarness) getOrStartProc(ctx context.Context, opts RunOptions) (*acpClient, func(), error) {
	bot := opts.Bot
	wantAuto := EffectivePermissionMode(opts) == config.PermissionModeAuto
	envDigest := poolEnvDigest(opts)
	return h.pool.acquire(
		bot.ID,
		func(p *acpClient) bool {
			if p.workspace != bot.Workspace || opts.SessionID == "" || p.sessionID != opts.SessionID || p.envDigest != envDigest {
				return false
			}
			// Never reuse an auto/bypass process for a restrictive (plan/ask) turn or vice versa.
			if p.bypassSession != wantAuto {
				return false
			}
			if !wantAuto && isACPBypassMode(p.appliedMode) {
				return false
			}
			return true
		},
		func() (*acpClient, error) {
			return h.startProc(ctx, opts)
		},
	)
}

func (h *ACPHarness) startProc(ctx context.Context, opts RunOptions) (*acpClient, error) {
	bot := opts.Bot
	bin, err := h.resolveBinary()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, h.opts.Args...)
	if bot.Workspace != "" {
		cmd.Dir = bot.Workspace
	}
	cmd.Env = mergedEnv(bot.Env, opts.ExtraEnv)

	lp, err := startLineProc(cmd)
	if err != nil {
		return nil, err
	}
	ap := newACPClient(lp, bot.Workspace, "acp", nil)
	ap.envDigest = poolEnvDigest(opts)
	if EffectivePermissionMode(opts) == config.PermissionModeAuto {
		ap.bypassSession = true
	}

	if err := ap.initialize(ctx); err != nil {
		ap.kill()
		return nil, err
	}
	if _, err := ap.openSession(ctx, bot.Workspace, opts, true, "acp", func(msg rpcMessage) {
		h.captureUpdateCommands(bot.ID, msg)
	}); err != nil {
		ap.kill()
		return nil, err
	}
	return ap, nil
}

func (h *ACPHarness) dropProc(botID string, p *acpClient) {
	h.pool.drop(botID, p)
}

func (h *ACPHarness) captureUpdateCommands(botID string, msg rpcMessage) {
	h.commands.captureNotification(botID, msg)
}

func (h *ACPHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	bot := opts.Bot
	ctx, cancel := withTurnTimeout(ctx, bot.TimeoutSec, opts)
	defer cancel()

	var (
		p        *acpClient
		release  func()
		err      error
		unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	)
	if unpooled {
		p, release, err = h.pool.acquireUnpooled(func() (*acpClient, error) {
			return h.startProc(ctx, opts)
		})
		if err != nil {
			return nil, err
		}
		defer release()
	} else {
		p, release, err = h.getOrStartProc(ctx, opts)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	dropProc := func() {
		if unpooled {
			release()
		} else {
			h.dropProc(bot.ID, p)
		}
	}

	mode := EffectivePermissionMode(opts)
	p.setTurn(ctx, opts)
	defer p.clearTurn()

	targetMode := pickACPMode(p.availableModes, mode)
	if mode != config.PermissionModeAuto {
		if targetMode == "" {
			if len(p.availableModes) > 0 || isACPBypassMode(p.appliedMode) {
				dropProc()
				return nil, fmt.Errorf("%s does not support permission mode %q", h.opts.Kind, mode)
			}
		} else if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			return nil, fmt.Errorf("%s set mode %q: %w", h.opts.Kind, targetMode, err)
		}
	} else if targetMode != "" {
		if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			return nil, fmt.Errorf("%s set mode %q: %w", h.opts.Kind, targetMode, err)
		}
	}

	acc := &acpTurnAccumulator{
		opts: opts,
		onCommands: func(cmds []SlashCommand) {
			h.commands.set(bot.ID, cmds)
		},
	}
	promptOut, err := p.runPrompt(ctx, acpPromptBlocks(opts, false), acc)
	if err != nil {
		partial := acc.partialResult(bot.ID, p.sessionID)
		dropProc()
		if ctx.Err() != nil {
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return partial, fmt.Errorf("%s failed for bot %q: %w", h.opts.Kind, bot.ID, err)
	}

	text := acc.text()
	if promptOut.StopReason == "cancelled" {
		return acc.partialResult(bot.ID, p.sessionID), ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	if promptOut.StopReason == "refusal" && text == "" {
		return acc.partialResult(bot.ID, p.sessionID), fmt.Errorf("%s refused the prompt for bot %q", h.opts.Kind, bot.ID)
	}
	usage := promptOut.toUsage(acc.contextUsed, acc.contextSize, len(acc.tools) > 0)
	prov, mod := splitProviderModel(bot.Model)
	res := finish(&TurnResult{
		BotID:     bot.ID,
		SessionID: p.sessionID,
		Provider:  prov,
		Model:     mod,
	}, text, usage, started)
	res.Tools = acc.tools
	return res, nil
}

var _ Harness = (*ACPHarness)(nil)
