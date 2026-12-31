package harness

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func (h *AgyHarness) drop(botID string, p *agyProc) { h.pool.drop(botID, p) }
func (h *AgyHarness) proc(bin string, opts RunOptions) (*agyProc, func(), poolAcquireInfo, error) {
	bot, mode, effort := opts.Bot, EffectivePermissionMode(opts), agyStreamEffortArg(opts.Bot.ModelOptions)
	resolvedModel := h.resolveStreamModel(bot.Model)
	envFP := computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)
	hostAuthFP := agyHostAuthFingerprint(opts)
	rulesDigest := agyWorkspaceRulesDigest(opts)
	return h.pool.acquireObserved(bot.ID, func(p *agyProc) (bool, string, string) {
		if p.binary != bin {
			return false, "binary_changed", ""
		}
		if p.workspace != bot.Workspace {
			return false, "workspace_changed", ""
		}
		if p.model != resolvedModel {
			return false, "model_changed", ""
		}
		if p.effort != effort {
			return false, "effort_changed", ""
		}
		if opts.SessionID == "" || p.sessionID != opts.SessionID {
			return false, "session_changed", ""
		}
		if p.permissionMode != mode {
			return false, "permission_mode_changed", ""
		}
		if p.hostAuthFP != hostAuthFP {
			return false, "host_auth_changed", ""
		}
		if rulesDigest != "" && p.rulesDigest != rulesDigest {
			return false, "instructions_updated", ""
		}
		if p.envFP.Digest != envFP.Digest {
			return false, "pool_env_digest_changed", strings.Join(diffPoolEnvFingerprint(p.envFP, envFP), ",")
		}
		return true, "", ""
	},
		func() (*agyProc, error) { return h.startProc(bin, opts, false) },
	)
}
func agyStreamEffortArg(modelOptions map[string]string) string {
	val := strings.TrimSpace(modelOptionValue(modelOptions, ModelOptionIDEffort, ModelOptionIDThoughtLevel))
	switch len(val) {
	case 3:
		if strings.EqualFold(val, "low") {
			return "low"
		}
		if strings.EqualFold(val, "max") {
			return "max"
		}
	case 4:
		if strings.EqualFold(val, "none") {
			return "none"
		}
		if strings.EqualFold(val, "high") {
			return "high"
		}
	case 5:
		if strings.EqualFold(val, "xhigh") {
			return "xhigh"
		}
	case 6:
		if strings.EqualFold(val, "medium") {
			return "medium"
		}
	}
	return ""
}
func agyStreamModeArgs(mode string) ([]string, error) {
	if norm, err := config.NormalizePermissionMode(mode); err == nil && norm != "" {
		mode = norm
	}
	switch mode {
	case config.PermissionModePlan, config.PermissionModeAsk:
		return []string{"--mode", "plan"}, nil
	default:
		return []string{"--dangerously-skip-permissions"}, nil
	}
}
func (h *AgyHarness) startProc(bin string, opts RunOptions, ephemeral bool) (*agyProc, error) {
	zzIf(opts.isTextOnly(), func() { opts.MCPCommand, opts.MCPEnv = nil, nil })
	bot, mode, effort := opts.Bot, EffectivePermissionMode(opts), agyStreamEffortArg(opts.Bot.ModelOptions)
	modeArgs, err := agyStreamModeArgs(mode)
	if err != nil {
		return nil, err
	}
	if err := writeAgyWorkspaceFiles(bot.Workspace, opts); err != nil {
		return nil, err
	}
	args := []string{"--input-format", "stream-json", "--output-format", "stream-json"}
	resolvedModel := h.resolveStreamModel(bot.Model)
	zzIf(resolvedModel != "", func() { args = append(args, "--model", resolvedModel) })
	zzIf(effort != "", func() { args = append(args, "--effort", effort) })
	zzIf(!ephemeral && opts.SessionID != "", func() { args = append(args, "--conversation", opts.SessionID) })
	args = append(args, modeArgs...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = bot.Workspace
	cmd.Env = procEnv(cmd, opts)
	lp, err := startLineProc(cmd)
	if err != nil {
		return nil, err
	}
	return &agyProc{lineProc: lp, binary: bin, workspace: bot.Workspace, model: resolvedModel, effort: effort, sessionID: opts.SessionID, permissionMode: mode, hostAuthFP: agyHostAuthFingerprint(opts), rulesDigest: agyWorkspaceRulesDigest(opts), envFP: computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)}, nil
}
func (h *AgyHarness) runStreamTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (*TurnResult, error) {
	bot := opts.Bot
	if _, err := agyStreamModeArgs(EffectivePermissionMode(opts)); err != nil {
		return nil, err
	}
	var p *agyProc
	var release func()
	var acqInfo poolAcquireInfo
	var err error
	var unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	if unpooled {
		if p, release, acqInfo, err = h.pool.acquireUnpooledObserved(func() (*agyProc, error) { return h.startProc(bin, opts, opts.Ephemeral) }); err != nil {
			return nil, err
		}
		defer release()
	} else {
		if p, release, acqInfo, err = h.proc(bin, opts); err != nil {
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
	msgPayload := map[string]any{"content": AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps)}
	var agyImages []map[string]any
	for _, img := range readImageAttachmentsWithCaps(opts.Attachments, caps) {
		agyImages = append(agyImages, map[string]any{"type": "image", "data": img.DataB64, "mimeType": img.MimeType})
	}
	zzIf(len(agyImages) > 0, func() { msgPayload["images"] = agyImages })
	if err = p.send(map[string]any{"event": "user", "message": msgPayload}); err != nil {
		dropProc()
		return nil, fmt.Errorf("agy process: %w", err)
	}
	partial := &TurnResult{BotID: bot.ID, SessionID: opts.SessionID, Provider: inferAgyProvider(bot.Model), Model: strings.TrimSpace(bot.Model)}
	applyPoolAcquireInfo(partial, opts.SessionID, acqInfo)
	timing := newTurnTimingTracker(started)
	timing.setOnToolState(opts.OnToolState)
	var textTracker stepTextTracker
	var lastStepIdx int
	var lastStepID string
	seenToolSteps, sawTool, resumedWithoutBaseline, steerCh := make(map[int]bool), false, strings.TrimSpace(opts.SessionID) != "" && !p.hasUsageBaseline && p.prevInput == 0 && p.prevOutput == 0 && p.prevCacheRead == 0 && p.prevCacheWrite == 0, opts.SteerCh
	for {
		select {
		case <-ctx.Done():
			partial.Text = textTracker.finalText()
			dropProc()
			timing.applyTo(ctx, partial)
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			if req.ResultCh != nil {
				select {
				case req.ResultCh <- ErrSteerNotSupported:
				default:
				}
			}
		case line, ok := <-p.lines:
			if !ok {
				partial.Text = textTracker.finalText()
				dropProc()
				timing.applyTo(ctx, partial)
				return partial, fmt.Errorf("agy failed for bot %q: %s", bot.ID, p.exitDetail())
			}
			fastDelta, isFastDelta, evt, okDecode := decodeAgyEventLine(line)
			if !okDecode {
				continue
			}
			if isFastDelta {
				zzIf(fastDelta.ConversationID != "", func() { partial.SessionID, p.sessionID = fastDelta.ConversationID, fastDelta.ConversationID })
				zzIf(fastDelta.StepConversationID != "", func() { partial.SessionID, p.sessionID = fastDelta.StepConversationID, fastDelta.StepConversationID })
				if fastDelta.TextDelta != "" {
					timing.markFirstEvent()
					stepID := ""
					if fastDelta.StepIndex > 0 {
						if fastDelta.StepIndex != lastStepIdx {
							lastStepIdx = fastDelta.StepIndex
							lastStepID = "step-" + strconv.Itoa(fastDelta.StepIndex)
						}
						stepID = lastStepID
					}
					zzIf(textTracker.appendChunk(stepID, fastDelta.TextDelta) && opts.OnTextBreak != nil, func() { opts.OnTextBreak() })
					zzIf(opts.OnText != nil, func() { opts.OnText(fastDelta.TextDelta) })
				}
				continue
			}
			zzIf(evt.ConversationID != "", func() { partial.SessionID, p.sessionID = evt.ConversationID, evt.ConversationID })
			switch evt.Event {
			case "step_update":
				su := evt.StepUpdate
				if su == nil {
					continue
				}
				TouchTurnTimeout(ctx)
				zzIf(su.ConversationID != "", func() { partial.SessionID, p.sessionID = su.ConversationID, su.ConversationID })
				switch su.StepType {
				case "agent_response":
					if su.TextDelta != "" {
						timing.closeAllOpenTools()
						timing.markFirstEvent()
						stepID := ""
						if su.StepIndex > 0 {
							if su.StepIndex != lastStepIdx {
								lastStepIdx = su.StepIndex
								lastStepID = "step-" + strconv.Itoa(su.StepIndex)
							}
							stepID = lastStepID
						}
						zzIf(textTracker.appendChunk(stepID, su.TextDelta) && opts.OnTextBreak != nil, func() { opts.OnTextBreak() })
						zzIf(opts.OnText != nil, func() { opts.OnText(su.TextDelta) })
					}
				case "tool":
					sawTool = true
					textTracker.markBoundary()
					if name := NormalizeToolDisplayName(su.ToolName); name != "" {
						if !seenToolSteps[su.StepIndex] {
							seenToolSteps[su.StepIndex] = true
							timing.onToolStartNamed("step-"+strconv.Itoa(su.StepIndex), name)
							zzIf(opts.OnToolUse != nil, func() { opts.OnToolUse(name) })
						} else {
							timing.onToolUpdate(name)
						}
					}
				}
			case "result":
				res := evt.Result
				if res == nil {
					continue
				}
				zzIf(res.ConversationID != "", func() { partial.SessionID, p.sessionID = res.ConversationID, res.ConversationID })
				if res.Status != "" && res.Status != "SUCCESS" {
					msg := cmp.Or(strings.TrimSpace(res.Error), res.Status)
					partial.Text = textTracker.finalText()
					dropProc()
					timing.applyTo(ctx, partial)
					return partial, fmt.Errorf("agy failed for bot %q: %s", bot.ID, msg)
				}
				text := strings.TrimSpace(res.Response)
				zzIf(text == "", func() { text = textTracker.finalText() })
				if m := strings.TrimSpace(res.Model); m != "" {
					partial.Model = m
					partial.Provider = inferAgyProvider(m)
				}
				var usage Usage
				if res.Usage != nil {
					if resumedWithoutBaseline {
						p.prevInput = res.Usage.InputTokens
						p.prevOutput = res.Usage.OutputTokens
						p.prevCacheRead = res.Usage.CacheReadTokens
						p.prevCacheWrite = res.Usage.CacheWriteTokens
						p.hasUsageBaseline = true
						usage.AggregatedOnly = true
					} else {
						usage.InputTokens = deltaCounter(res.Usage.InputTokens, &p.prevInput)
						usage.OutputTokens = deltaCounter(res.Usage.OutputTokens, &p.prevOutput)
						usage.CacheReadTokens = deltaCounter(res.Usage.CacheReadTokens, &p.prevCacheRead)
						usage.CacheWriteTokens = deltaCounter(res.Usage.CacheWriteTokens, &p.prevCacheWrite)
						p.hasUsageBaseline = true
						prov := partial.Provider
						if prov == "" {
							prov = inferAgyProvider(partial.Model)
						}
						if openCodeTokensInputIncludesCache(prov, partial.Model, 0, usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens, 0) {
							usage.InputIncludesCache = true
						}
					}
				}
				zzIf((sawTool || len(seenToolSteps) > 0 || resumedWithoutBaseline) && usage.FirstStep == nil, func() { usage.AggregatedOnly = true })
				timing.applyTo(ctx, partial)
				return finish(partial, text, usage, started), nil
			}
		}
	}
}
func deltaCounter(cum int, prev *int) int {
	if cum < *prev {
		*prev = cum
		return cum
	}
	d := cum - *prev
	*prev = cum
	return d
}
