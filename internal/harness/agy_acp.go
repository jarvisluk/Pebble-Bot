package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type agyACPProc struct {
	*acpClient
	binary                                                      string
	skipPerms                                                   bool
	agent, geminiDir, tempDir, hostAuthFP, rulesDigest, logFile string
	logFileOwned                                                bool
	cleanOnce                                                   sync.Once
}

func collectAgyACPLogTail(geminiDir string) string {
	dir := strings.TrimSpace(geminiDir)
	if dir == "" {
		return ""
	}
	appDir := filepath.Join(dir, agyAppDataDir)
	var parts []string
	if tail := readNewestFileTail(filepath.Join(appDir, "log"), "acp-server-*.log", 16, 1200); tail != "" {
		parts = append(parts, "log="+tail)
	}
	if cliTail := readNewestFileTail(filepath.Join(appDir, "log"), "cli-*.log", 16, 1200); cliTail != "" {
		parts = append(parts, "cliLog="+cliTail)
	}
	if crash := readNewestFileTail(filepath.Join(appDir, "crashes"), "*.log", 8, 400); crash != "" {
		parts = append(parts, "crash="+crash)
	}
	return strings.Join(parts, " ; ")
}
func readNewestFileTail(dir, pattern string, maxLines, maxBytes int) string {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil || len(matches) == 0 {
		return ""
	}
	var newestPath string
	var newestMod time.Time
	for _, p := range matches {
		st, statErr := os.Stat(p)
		if statErr != nil || st.IsDir() {
			continue
		}
		if newestPath == "" || st.ModTime().After(newestMod) {
			newestPath = p
			newestMod = st.ModTime()
		}
	}
	if newestPath == "" {
		return ""
	}
	raw, err := os.ReadFile(newestPath)
	if err != nil || len(raw) == 0 {
		return ""
	}
	const maxReadWindow = 16 * 1024
	if len(raw) > maxReadWindow {
		raw = raw[len(raw)-maxReadWindow:]
	}
	kept := make([]string, 0, maxLines)
	rem := raw
	for len(rem) > 0 && len(kept) < maxLines {
		nl := bytes.LastIndexByte(rem, '\n')
		var line []byte
		if nl < 0 {
			line = rem
			rem = nil
		} else {
			line = rem[nl+1:]
			rem = rem[:nl]
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		kept = append(kept, string(line))
	}
	if len(kept) == 0 {
		return ""
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	joined := filepath.Base(newestPath) + ": " + strings.Join(kept, " | ")
	if maxBytes > 0 && len(joined) > maxBytes {
		joined = filepath.Base(newestPath) + ": ..." + joined[len(joined)-maxBytes:]
	}
	return joined
}
func (p *agyACPProc) kill() {
	p.acpClient.kill()
	p.cleanOnce.Do(func() {
		if p.logFileOwned && p.logFile != "" {
			_ = os.Remove(p.logFile)
		}
		if p.tempDir != "" {
			_ = os.RemoveAll(p.tempDir)
		}
	})
}
var agyLegacyEventKey = []byte(`"event"`)

func probeLegacyStreamJSON(line []byte) error {
	if !bytes.Contains(line, agyLegacyEventKey) {
		return nil
	}
	var probe struct {
		Event string `json:"event"`
	}
	if json.Unmarshal(line, &probe) == nil && probe.Event != "" {
		return errLegacyStreamJSON
	}
	return nil
}
func (h *AgyHarness) acpProcFor(ctx context.Context, bin string, opts RunOptions, skipPerms bool) (*agyACPProc, func(), poolAcquireInfo, error) {
	bot := opts.Bot
	agent := strings.TrimSpace(bot.Agent)
	envFP := computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)
	hostAuthFP := agyHostAuthFingerprint(opts)
	rulesDigest := agyWorkspaceRulesDigest(opts)
	return h.acpPool.acquireObserved(bot.ID, func(p *agyACPProc) (bool, string, string) {
		if p.binary != bin {
			return false, "binary_changed", ""
		}
		if p.workspace != bot.Workspace {
			return false, "workspace_changed", ""
		}
		if p.skipPerms != skipPerms {
			return false, "permission_mode_changed", ""
		}
		if p.agent != agent {
			return false, "agent_changed", ""
		}
		if p.hostAuthFP != hostAuthFP {
			return false, "host_auth_changed", ""
		}
		if rulesDigest != "" && p.rulesDigest != rulesDigest {
			return false, "instructions_updated", ""
		}
		if p.envFP.Digest != envFP.Digest {
			diff := diffPoolEnvFingerprint(p.envFP, envFP)
			if !isMCPOnlyPoolEnvDiff(diff) {
				return false, "pool_env_digest_changed", strings.Join(diff, ",")
			}
		}
		if opts.SessionID == "" || p.sessionID != opts.SessionID {
			return false, "session_changed", ""
		}
		return true, "", ""
	},
		func() (*agyACPProc, error) { return h.startACPProc(ctx, bin, opts, skipPerms) },
	)
}
func (h *AgyHarness) startACPProc(ctx context.Context, bin string, opts RunOptions, skipPerms bool) (*agyACPProc, error) {
	if opts.isTextOnly() {
		opts.MCPCommand, opts.MCPEnv = nil, nil
	}
	bot := opts.Bot
	agent := strings.TrimSpace(bot.Agent)
	if err := writeAgyACPWorkspaceFiles(bot.Workspace, opts); err != nil {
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
	logFile, logFileOwned := allocAgyACPLogFile(iso.dir, h.stateDir, bot.ID)
	if logFile != "" {
		args = append(args, "--log-file", logFile)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = bot.Workspace
	cmd.Env = procEnv(cmd, opts)
	lp, err := startLineProc(cmd)
	if err != nil {
		if logFileOwned && logFile != "" {
			_ = os.Remove(logFile)
		}
		iso.cleanup()
		return nil, err
	}
	ap := &agyACPProc{acpClient: newACPClient(lp, bot.Workspace, "agy acp", probeLegacyStreamJSON), binary: bin, skipPerms: skipPerms, agent: agent, geminiDir: iso.dir, tempDir: iso.tempDir, hostAuthFP: agyHostAuthFingerprint(opts), rulesDigest: agyWorkspaceRulesDigest(opts), logFile: logFile, logFileOwned: logFileOwned}
	ap.allowUnadvertisedModelSet = true
	ap.onModelsUpdate = h.recordSessionModels
	ap.envFP = computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)
	if err := ap.initialize(ctx); err != nil {
		ap.kill()
		if errors.Is(err, errLegacyStreamJSON) {
			h.setACPSupported(bin, false)
		}
		return nil, err
	}
	h.setACPSupported(bin, true)
	ap.extraMCPServers = loadAgyHostACPServers(opts)
	if _, err := ap.openSession(ctx, bot.Workspace, opts, true, "agy-acp", func(msg rpcMessage) { h.commands.captureNotification(bot.ID, msg) }); err != nil {
		logTail := collectAgyACPLogTail(ap.geminiDir)
		ap.kill()
		ap.waitDone(200 * time.Millisecond)
		stderr := ap.stderrDetail()
		return nil, enrichACPOpenSessionError("agy acp", bot.ID, err, stderr, logTail, opts.RedactSecrets)
	}
	if len(ap.availableModels) == 0 && ap.modelConfigID == "" {
		logTail := collectAgyACPLogTail(ap.geminiDir)
		stderr := ap.stderrDetail()
		if degradedErr := checkACPEmptyCatalogDegraded("agy acp", bot.ID, strings.TrimSpace(bot.Model), true, stderr, logTail, opts.RedactSecrets); degradedErr != nil {
			ap.kill()
			ap.waitDone(200 * time.Millisecond)
			return nil, degradedErr
		}
	}
	return ap, nil
}
func agyTargetACPMode(available map[string]bool, permMode string) string {
	switch permMode {
	case config.PermissionModeAuto:
		for _, c := range []string{"bypassPermissions", "bypass", "yolo"} {
			if available[c] {
				return c
			}
		}
		if target := pickACPMode(available, config.PermissionModeAsk); target != "" {
			return target
		}
		return "default"
	case config.PermissionModeAsk:
		if target := pickACPMode(available, permMode); target != "" {
			return target
		}
		return "default"
	case config.PermissionModePlan:
		if target := pickACPMode(available, permMode); target != "" {
			return target
		}
		return "plan"
	default:
		return ""
	}
}
func sleepAgyRetry(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (h *AgyHarness) runACPTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (res *TurnResult, fallback bool, err error) {
	maxRetries := h.effectiveCatalogMaxRetries()
	for attempt := 0; ; attempt++ {
		res, fallback, err, retryCatalog := h.runACPTurnAttempt(ctx, bin, opts, started)
		if !retryCatalog || attempt >= maxRetries || ctx.Err() != nil {
			return res, fallback, err
		}
		delay := h.effectiveCatalogRetryBackoff(attempt)
		log.Printf("[agy acp] transient model catalog failure for bot=%q model=%q (attempt %d/%d): %v; retrying in %s",
			opts.Bot.ID, strings.TrimSpace(opts.Bot.Model), attempt+1, maxRetries+1, RedactString(err.Error(), opts.RedactSecrets), delay)
		if opts.OnRetry != nil {
			opts.OnRetry(RetryNotice{
				Attempt: attempt + 1,
				Reason:  normalizeAgyRetryReason(RedactString(err.Error(), opts.RedactSecrets)),
				DelayMs: delay.Milliseconds(),
			})
		}
		if sleepErr := sleepAgyRetry(ctx, delay); sleepErr != nil {
			return nil, false, ctxErr(ctx, opts.Bot.ID, opts.Bot.TimeoutSec)
		}
	}
}
func (h *AgyHarness) runACPTurnAttempt(ctx context.Context, bin string, opts RunOptions, started time.Time) (res *TurnResult, fallback bool, err error, retryCatalog bool) {
	bot, mode := opts.Bot, EffectivePermissionMode(opts)
	skipPerms := mode == config.PermissionModeAuto
	var p *agyACPProc
	var release func()
	var unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	var acqInfo poolAcquireInfo
	if unpooled {
		if p, release, acqInfo, err = h.acpPool.acquireUnpooledObserved(func() (*agyACPProc, error) { return h.startACPProc(ctx, bin, opts, skipPerms) }); err != nil {
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
			}
			if errors.Is(err, errLegacyStreamJSON) {
				return nil, true, nil, false
			}
			var catErr *acpTransientCatalogError
			return nil, false, err, errors.As(err, &catErr)
		}
		defer release()
	} else {
		if p, release, acqInfo, err = h.acpProcFor(ctx, bin, opts, skipPerms); err != nil {
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
			}
			if errors.Is(err, errLegacyStreamJSON) {
				return nil, true, nil, false
			}
			var catErr *acpTransientCatalogError
			return nil, false, err, errors.As(err, &catErr)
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
	if acqInfo.Reused {
		curEnvFP := computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)
		if p.envFP.Digest != curEnvFP.Digest {
			p.extraMCPServers = loadAgyHostACPServers(opts)
			if _, err := p.openSession(ctx, bot.Workspace, opts, true, "agy-acp", func(msg rpcMessage) { h.commands.captureNotification(bot.ID, msg) }); err != nil {
				logTail := collectAgyACPLogTail(p.geminiDir)
				dropProc()
				p.waitDone(200 * time.Millisecond)
				stderr := p.stderrDetail()
				if ctx.Err() != nil {
					return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
				}
				return nil, false, fmt.Errorf("agy refresh session mcp for bot %q: %w", bot.ID, enrichACPOpenSessionError("agy acp", bot.ID, err, stderr, logTail, opts.RedactSecrets)), false
			}
			if len(p.availableModels) == 0 && p.modelConfigID == "" {
				logTail := collectAgyACPLogTail(p.geminiDir)
				stderr := p.stderrDetail()
				if degradedErr := checkACPEmptyCatalogDegraded("agy acp", bot.ID, strings.TrimSpace(bot.Model), true, stderr, logTail, opts.RedactSecrets); degradedErr != nil {
					dropProc()
					p.waitDone(200 * time.Millisecond)
					return nil, false, degradedErr, true
				}
			}
			p.envFP = curEnvFP
		}
	}
	p.setTurn(ctx, opts)
	defer p.clearTurn()
	cfgStart := time.Now()
	if !skipPerms {
		targetMode := agyTargetACPMode(p.availableModes, mode)
		if err := p.setMode(ctx, targetMode); err != nil {
			logTail := collectAgyACPLogTail(p.geminiDir)
			dropProc()
			p.waitDone(200 * time.Millisecond)
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
			}
			enriched := enrichACPControlError("agy acp", "setMode", bot.ID, err, p.stderrDetail(), logTail, opts.RedactSecrets)
			return nil, false, fmt.Errorf("agy set mode %q: %w", targetMode, enriched), false
		}
	} else if strings.EqualFold(strings.TrimSpace(p.appliedMode), config.PermissionModePlan) {
		targetMode := agyTargetACPMode(p.availableModes, mode)
		if err := p.setMode(ctx, targetMode); err != nil {
			logTail := collectAgyACPLogTail(p.geminiDir)
			dropProc()
			p.waitDone(200 * time.Millisecond)
			if ctx.Err() != nil {
				return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
			}
			enriched := enrichACPControlError("agy acp", "setMode", bot.ID, err, p.stderrDetail(), logTail, opts.RedactSecrets)
			return nil, false, fmt.Errorf("agy set mode %q: %w", targetMode, enriched), false
		}
	}
	p.onOptionDescriptors = h.setOptionDescriptors
	h.setOptionDescriptors(p.optionDescriptors)
	modelID := strings.TrimSpace(bot.Model)
	if err := p.setModel(ctx, modelID); err != nil {
		// Collect agy acp-server/cli logs BEFORE dropProc() deletes any ephemeral tempDir.
		logTail := collectAgyACPLogTail(p.geminiDir)
		catalogEmpty := len(p.availableModels) == 0
		dropProc()
		p.waitDone(200 * time.Millisecond)
		stderr := p.stderrDetail()
		if ctx.Err() != nil {
			return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
		}
		enriched := enrichACPSetModelError("agy acp", bot.ID, modelID, err, catalogEmpty, h.knowsModel(modelID), stderr, logTail, opts.RedactSecrets)
		var catErr *acpTransientCatalogError
		if errors.As(enriched, &catErr) {
			return nil, false, enriched, true
		}
		return nil, false, fmt.Errorf("agy set model %q: %w", modelID, enriched), false
	}
	if err := p.setModelOptionsBestEffort(ctx, bot.ModelOptions); err != nil {
		logTail := collectAgyACPLogTail(p.geminiDir)
		dropProc()
		p.waitDone(200 * time.Millisecond)
		if ctx.Err() != nil {
			return nil, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
		}
		enriched := enrichACPControlError("agy acp", "setModelOptions", bot.ID, err, p.stderrDetail(), logTail, opts.RedactSecrets)
		return nil, false, fmt.Errorf("agy set model options: %w", enriched), false
	}
	cfgMs := time.Since(cfgStart).Milliseconds()
	applyAgyACPTiming := func(r *TurnResult, acc *acpTurnAccumulator) {
		applyPoolAcquireInfo(r, opts.SessionID, acqInfo)
		tm := ensureTurnTiming(r)
		if !acqInfo.Reused {
			tm.HandshakeMs = p.lastHandshakeMs
			tm.SessionOpenMs = p.lastSessionOpenMs + cfgMs
		} else if cfgMs > 0 {
			tm.SessionOpenMs = cfgMs
		}
		if acc != nil {
			acc.timing.applyTo(ctx, r)
		}
	}
	acc := &acpTurnAccumulator{
		opts:         opts,
		onCommands:   func(cmds []SlashCommand) { h.commands.set(bot.ID, cmds) },
		onModeChange: p.applyModeUpdate, onConfigOptions: p.applyConfigOptions, onSessionInfo: p.applySessionInfo,
		timing: newTurnTimingTracker(started),
	}
	steerCh := opts.SteerCh
	zzSet(opts.isTextOnly() || IsCompactCommand(opts.Prompt), &steerCh, nil)
	if opts.OnRetry != nil {
		var (
			retryMu   sync.Mutex
			lastRetry RetryNotice
		)
		handleRetryLine := func(line string) {
			notice, ok := parseAgyRetryLine(line)
			if !ok {
				return
			}
			retryMu.Lock()
			if notice == lastRetry {
				retryMu.Unlock()
				return
			}
			lastRetry = notice
			retryMu.Unlock()
			opts.OnRetry(notice)
		}
		if p.lineProc != nil && p.lineProc.stderr != nil {
			p.lineProc.stderr.setOnLine(handleRetryLine)
			defer p.lineProc.stderr.setOnLine(nil)
		}
		stopLogTail := startAgyLogRetryTail(ctx, p.logFile, handleRetryLine)
		defer stopLogTail()
	}
	caps := h.MediaCapabilities()
	promptOut, err := p.runPromptWithSteer(ctx, acpPromptBlocksWithAgentCaps(opts, caps, p.agentCaps), acc, steerCh, caps)
	if err != nil {
		partial := acc.partialResult(bot.ID, p.sessionID)
		applyAgyACPTiming(partial, acc)
		if ctx.Err() != nil {
			reason := "interrupted"
			zzSet(errors.Is(ctx.Err(), context.DeadlineExceeded), &reason, "timeout")
			logACPPromptDiagnostic(p.logPrefix, reason, bot.ID, p.sessionID, started, acc, p.stderrDetail(), collectAgyACPLogTail(p.geminiDir))
		}
		dropProc()
		if ctx.Err() != nil {
			return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
		}
		return partial, false, fmt.Errorf("agy failed for bot %q: %w", bot.ID, err), false
	}
	if promptOut.StopReason == acpStopReasonSilentSettle {
		logACPPromptDiagnostic(p.logPrefix, acpStopReasonSilentSettle, bot.ID, p.sessionID, started, acc, p.stderrDetail(), collectAgyACPLogTail(p.geminiDir))
		dropProc()
	}
	if promptOut.StopReason == "cancelled" {
		partial := acc.partialResult(bot.ID, p.sessionID)
		applyAgyACPTiming(partial, acc)
		return partial, false, ctxErr(ctx, bot.ID, bot.TimeoutSec), false
	}
	text := acc.text()
	if promptOut.StopReason == "refusal" && text == "" {
		partial := acc.partialResult(bot.ID, p.sessionID)
		applyAgyACPTiming(partial, acc)
		return partial, false, fmt.Errorf("agy refused the prompt for bot %q", bot.ID), false
	}
	resolvedModel := strings.TrimSpace(p.appliedModel)
	zzSet(resolvedModel == "", &resolvedModel, strings.TrimSpace(bot.Model))
	prov := inferAgyProvider(resolvedModel)
	usage := acc.usage.toUsageForModel(promptOut, len(acc.tools) > 0, prov, resolvedModel)
	outRes := finish(&TurnResult{BotID: bot.ID, SessionID: p.sessionID, Provider: prov, Model: resolvedModel}, text, usage, started)
	outRes.Tools = acc.tools
	applyAgyACPTiming(outRes, acc)
	return outRes, false, nil, false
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
