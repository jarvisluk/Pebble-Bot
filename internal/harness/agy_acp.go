package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type agyACPProc struct {
	*acpClient
	binary    string
	skipPerms bool
	agent     string
	tempDir   string
	cleanOnce sync.Once
}

func (p *agyACPProc) kill() {
	p.acpClient.kill()
	p.cleanOnce.Do(func() {
		if p.tempDir != "" {
			_ = os.RemoveAll(p.tempDir)
		}
	})
}

func probeLegacyStreamJSON(line []byte) error {
	var probe struct {
		Event string `json:"event"`
	}
	if json.Unmarshal(line, &probe) == nil && probe.Event != "" {
		return errLegacyStreamJSON
	}
	return nil
}

func (h *AgyHarness) acpProcFor(ctx context.Context, bin string, opts RunOptions, skipPerms bool) (*agyACPProc, func(), error) {
	bot := opts.Bot
	agent := strings.TrimSpace(bot.Agent)
	envDigest := poolEnvDigest(opts)
	return h.acpPool.acquire(
		bot.ID,
		func(p *agyACPProc) bool {
			return p.binary == bin &&
				p.workspace == bot.Workspace &&
				p.skipPerms == skipPerms &&
				p.agent == agent &&
				p.envDigest == envDigest &&
				opts.SessionID != "" &&
				p.sessionID == opts.SessionID
		},
		func() (*agyACPProc, error) {
			return h.startACPProc(ctx, bin, opts, skipPerms)
		},
	)
}

func (h *AgyHarness) startACPProc(ctx context.Context, bin string, opts RunOptions, skipPerms bool) (*agyACPProc, error) {
	if opts.isTextOnly() {
		opts.MCPCommand = nil
		opts.MCPEnv = nil
	}
	bot := opts.Bot
	agent := strings.TrimSpace(bot.Agent)
	if err := writeAgyWorkspaceFiles(bot.Workspace, opts); err != nil {
		return nil, err
	}

	iso, err := prepareAgyGeminiDir(h.stateDir, opts)
	if err != nil {
		return nil, err
	}

	args := []string{"acp"}
	if skipPerms {
		args = append(args, "--dangerously-skip-permissions")
	}
	if agent != "" {
		args = append(args, "--agent", agent)
	}
	if iso.dir != "" {
		args = append(args, "--gemini-dir", iso.dir, "--app-data-dir", agyAppDataDir)
	}

	cmd := exec.Command(bin, args...)
	cmd.Dir = bot.Workspace
	cmd.Env = procEnv(cmd, opts)

	lp, err := startLineProc(cmd)
	if err != nil {
		iso.cleanup()
		return nil, err
	}
	ap := &agyACPProc{
		acpClient: newACPClient(lp, bot.Workspace, "agy acp", probeLegacyStreamJSON),
		binary:    bin,
		skipPerms: skipPerms,
		agent:     agent,
		tempDir:   iso.tempDir,
	}
	ap.envDigest = poolEnvDigest(opts)

	if err := ap.initialize(ctx); err != nil {
		ap.kill()
		if errors.Is(err, errLegacyStreamJSON) {
			h.setACPSupported(bin, false)
		}
		return nil, err
	}
	h.setACPSupported(bin, true)
	if _, err := ap.openSession(ctx, bot.Workspace, opts, true, "agy-acp", func(msg rpcMessage) {
		h.commands.captureNotification(bot.ID, msg)
	}); err != nil {
		ap.kill()
		return nil, err
	}
	return ap, nil
}

func sameACPModelID(applied, requested string) bool {
	applied = strings.TrimSpace(applied)
	requested = strings.TrimSpace(requested)
	if applied == "" || requested == "" {
		return false
	}
	if strings.EqualFold(applied, requested) {
		return true
	}
	_, appliedBare := splitProviderModel(applied)
	_, reqBare := splitProviderModel(requested)
	return appliedBare != "" && reqBare != "" && strings.EqualFold(appliedBare, reqBare)
}

func (p *agyACPProc) setModel(ctx context.Context, modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" || strings.EqualFold(modelID, "default") {
		return nil
	}
	if len(p.availableModels) > 0 && !p.availableModels[modelID] {
		if _, bare := splitProviderModel(modelID); bare != "" && p.availableModels[bare] {
			modelID = bare
		}
	}
	if sameACPModelID(p.appliedModel, modelID) {
		return nil
	}
	timeout := p.effectiveControlRPCTimeout()
	mCtx, mCancel := context.WithTimeout(ctx, timeout)
	_, mErr := p.call(mCtx, "session/set_model", map[string]any{
		"sessionId": p.sessionID,
		"modelId":   modelID,
	}, nil)
	mCancel()
	if mErr != nil {
		if errors.Is(mErr, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(p.logPrefix, "session/set_model", timeout, p.stderrDetail(), mErr)
		}
		if ctx.Err() != nil || !p.alive() {
			return mErr
		}
		cfgID := p.modelConfigID
		if cfgID == "" {
			cfgID = "model"
		}
		cCtx, cCancel := context.WithTimeout(ctx, timeout)
		_, cErr := p.call(cCtx, "session/set_config_option", map[string]any{
			"sessionId": p.sessionID,
			"configId":  cfgID,
			"value":     modelID,
		}, nil)
		cCancel()
		if cErr != nil {
			if errors.Is(cErr, context.DeadlineExceeded) && ctx.Err() == nil {
				return formatACPTimeoutError(p.logPrefix, "session/set_config_option", timeout, p.stderrDetail(), cErr)
			}
			if ctx.Err() != nil || !p.alive() {
				return cErr
			}
			mUnsupported := isACPMethodUnsupported(mErr)
			cUnsupported := isACPMethodUnsupported(cErr)
			if !cUnsupported {
				return cErr
			}
			if !mUnsupported {
				return mErr
			}
			return nil
		}
	}
	p.appliedModel = modelID
	return nil
}

func agyTargetACPMode(available map[string]bool, permMode string) string {
	if target := pickACPMode(available, permMode); target != "" {
		return target
	}
	switch permMode {
	case config.PermissionModeAsk:
		return "default"
	case config.PermissionModePlan:
		return "plan"
	case config.PermissionModeAuto:
		return "auto"
	default:
		return ""
	}
}

func (h *AgyHarness) runACPTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (res *TurnResult, fallback bool, err error) {
	bot := opts.Bot
	mode := EffectivePermissionMode(opts)
	skipPerms := mode == config.PermissionModeAuto

	var (
		p        *agyACPProc
		release  func()
		unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	)
	if unpooled {
		p, release, err = h.acpPool.acquireUnpooled(func() (*agyACPProc, error) {
			return h.startACPProc(ctx, bin, opts, skipPerms)
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			if errors.Is(err, errLegacyStreamJSON) {
				return nil, true, nil
			}
			return nil, false, err
		}
		defer release()
	} else {
		p, release, err = h.acpProcFor(ctx, bin, opts, skipPerms)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			if errors.Is(err, errLegacyStreamJSON) {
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
			h.acpPool.drop(bot.ID, p)
		}
	}

	p.setTurn(ctx, opts)
	defer p.clearTurn()

	if !skipPerms {
		targetMode := agyTargetACPMode(p.availableModes, mode)
		if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			return nil, false, fmt.Errorf("agy set mode %q: %w", targetMode, err)
		}
	} else if p.appliedMode != "" && !isACPBypassMode(p.appliedMode) {
		targetMode := agyTargetACPMode(p.availableModes, mode)
		if err := p.setMode(ctx, targetMode); err != nil {
			dropProc()
			return nil, false, fmt.Errorf("agy set mode %q: %w", targetMode, err)
		}
	}

	modelID := strings.TrimSpace(bot.Model)
	if err := p.setModel(ctx, modelID); err != nil {
		dropProc()
		return nil, false, fmt.Errorf("agy set model %q: %w", modelID, err)
	}

	acc := &acpTurnAccumulator{
		opts: opts,
		onCommands: func(cmds []SlashCommand) {
			h.commands.set(bot.ID, cmds)
		},
		onModeChange:    p.applyModeUpdate,
		onConfigOptions: p.applyConfigOptions,
		onSessionInfo:   p.applySessionInfo,
	}
	steerCh := opts.SteerCh
	if opts.isTextOnly() || IsCompactCommand(opts.Prompt) {
		steerCh = nil
	}
	caps := h.MediaCapabilities()
	promptOut, err := p.runPromptWithSteer(ctx, acpPromptBlocksWithAgentCaps(opts, caps, p.agentCaps), acc, steerCh, caps)
	if err != nil {
		partial := acc.partialResult(bot.ID, p.sessionID)
		dropProc()
		if ctx.Err() != nil {
			return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return partial, false, fmt.Errorf("agy failed for bot %q: %w", bot.ID, err)
	}
	if promptOut.StopReason == "cancelled" {
		return acc.partialResult(bot.ID, p.sessionID), false, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	text := acc.text()
	if promptOut.StopReason == "refusal" && text == "" {
		return acc.partialResult(bot.ID, p.sessionID), false, fmt.Errorf("agy refused the prompt for bot %q", bot.ID)
	}

	usage := acc.usage.toUsage(promptOut, len(acc.tools) > 0)
	resolvedModel := strings.TrimSpace(p.appliedModel)
	if resolvedModel == "" {
		resolvedModel = strings.TrimSpace(bot.Model)
	}
	outRes := finish(&TurnResult{
		BotID:     bot.ID,
		SessionID: p.sessionID,
		Provider:  inferAgyProvider(resolvedModel),
		Model:     resolvedModel,
	}, text, usage, started)
	outRes.Tools = acc.tools
	return outRes, false, nil
}

func (h *AgyHarness) CleanupSession(ctx context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	for _, p := range h.acpPool.popMatching(func(p *agyACPProc) bool { return p.sessionID == sid }) {
		_ = p.closeSession(ctx)
		p.kill()
	}
	for _, p := range h.pool.popMatching(func(p *agyProc) bool { return p.sessionID == sid }) {
		p.kill()
	}
	return nil
}

var _ SessionCleaner = (*AgyHarness)(nil)
