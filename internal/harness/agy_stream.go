package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func (h *AgyHarness) drop(botID string, p *agyProc) {
	h.pool.drop(botID, p)
}

func (h *AgyHarness) proc(bin string, opts RunOptions) (*agyProc, func(), error) {
	bot := opts.Bot
	mode := EffectivePermissionMode(opts)
	envDigest := poolEnvDigest(opts)
	return h.pool.acquire(
		bot.ID,
		func(p *agyProc) bool {
			return p.binary == bin &&
				p.workspace == bot.Workspace &&
				p.model == bot.Model &&
				opts.SessionID != "" &&
				p.sessionID == opts.SessionID &&
				p.permissionMode == mode &&
				p.envDigest == envDigest
		},
		func() (*agyProc, error) {
			return h.startProc(bin, opts, false)
		},
	)
}

func agyStreamModeArgs(mode string) ([]string, error) {
	if norm, err := config.NormalizePermissionMode(mode); err == nil && norm != "" {
		mode = norm
	}
	switch mode {
	case config.PermissionModePlan:
		return []string{"--mode", "plan"}, nil
	case config.PermissionModeAsk:
		return nil, errors.New("agy legacy stream-json does not support interactive ask permission mode; upgrade agy for ACP support or use auto/plan mode")
	default:
		return []string{"--dangerously-skip-permissions"}, nil
	}
}

func (h *AgyHarness) startProc(bin string, opts RunOptions, ephemeral bool) (*agyProc, error) {
	if opts.isTextOnly() {
		opts.MCPCommand = nil
		opts.MCPEnv = nil
	}
	bot := opts.Bot
	mode := EffectivePermissionMode(opts)
	modeArgs, err := agyStreamModeArgs(mode)
	if err != nil {
		return nil, err
	}
	if err := writeAgyWorkspaceFiles(bot.Workspace, opts); err != nil {
		return nil, err
	}

	args := []string{"--input-format", "stream-json", "--output-format", "stream-json"}
	if bot.Model != "" {
		args = append(args, "--model", bot.Model)
	}
	if !ephemeral && opts.SessionID != "" {
		args = append(args, "--conversation", opts.SessionID)
	}
	args = append(args, modeArgs...)

	cmd := exec.Command(bin, args...)
	cmd.Dir = bot.Workspace
	cmd.Env = procEnv(cmd, opts)

	lp, err := startLineProc(cmd)
	if err != nil {
		return nil, err
	}
	return &agyProc{
		lineProc:       lp,
		binary:         bin,
		workspace:      bot.Workspace,
		model:          bot.Model,
		sessionID:      opts.SessionID,
		permissionMode: mode,
		envDigest:      poolEnvDigest(opts),
	}, nil
}

func (h *AgyHarness) runStreamTurn(ctx context.Context, bin string, opts RunOptions, started time.Time) (*TurnResult, error) {
	bot := opts.Bot
	if _, err := agyStreamModeArgs(EffectivePermissionMode(opts)); err != nil {
		return nil, err
	}
	var (
		p        *agyProc
		release  func()
		err      error
		unpooled = opts.Ephemeral || opts.NoPool || opts.isTextOnly()
	)
	if unpooled {
		p, release, err = h.pool.acquireUnpooled(func() (*agyProc, error) {
			return h.startProc(bin, opts, opts.Ephemeral)
		})
		if err != nil {
			return nil, err
		}
		defer release()
	} else {
		p, release, err = h.proc(bin, opts)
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
	msgPayload := map[string]any{
		"content": AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps),
	}
	var agyImages []map[string]any
	for _, img := range readImageAttachmentsWithCaps(opts.Attachments, caps) {
		agyImages = append(agyImages, map[string]any{
			"type":     "image",
			"data":     img.DataB64,
			"mimeType": img.MimeType,
		})
	}
	if len(agyImages) > 0 {
		msgPayload["images"] = agyImages
	}
	err = p.send(map[string]any{
		"event":   "user",
		"message": msgPayload,
	})
	if err != nil {
		dropProc()
		return nil, fmt.Errorf("agy process: %w", err)
	}

	partial := &TurnResult{
		BotID:     bot.ID,
		SessionID: opts.SessionID,
		Provider:  inferAgyProvider(bot.Model),
		Model:     strings.TrimSpace(bot.Model),
	}
	var textTracker stepTextTracker
	seenToolSteps := make(map[int]bool)
	sawTool := false
	resumedWithoutBaseline := strings.TrimSpace(opts.SessionID) != "" &&
		p.prevInput == 0 && p.prevOutput == 0 && p.prevCacheRead == 0 && p.prevCacheWrite == 0

	steerCh := opts.SteerCh
	for {
		select {
		case <-ctx.Done():
			partial.Text = textTracker.finalText()
			dropProc()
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
				return partial, fmt.Errorf("agy failed for bot %q: %s", bot.ID, p.exitDetail())
			}
			var evt agyEvent
			if json.Unmarshal(line, &evt) != nil {
				continue
			}
			if evt.ConversationID != "" {
				partial.SessionID = evt.ConversationID
				p.sessionID = evt.ConversationID
			}
			switch evt.Event {
			case "step_update":
				su := evt.StepUpdate
				if su == nil {
					continue
				}
				if su.ConversationID != "" {
					partial.SessionID = su.ConversationID
					p.sessionID = su.ConversationID
				}
				switch su.StepType {
				case "agent_response":
					if su.TextDelta != "" {
						stepID := ""
						if su.StepIndex > 0 {
							stepID = fmt.Sprintf("step-%d", su.StepIndex)
						}
						if textTracker.appendChunk(stepID, su.TextDelta) && opts.OnTextBreak != nil {
							opts.OnTextBreak()
						}
						if opts.OnText != nil {
							opts.OnText(su.TextDelta)
						}
					}
				case "tool":
					sawTool = true
					textTracker.markBoundary()
					if su.ToolName != "" && !seenToolSteps[su.StepIndex] {
						seenToolSteps[su.StepIndex] = true
						if opts.OnToolUse != nil {
							opts.OnToolUse(su.ToolName)
						}
					}
				}
			case "result":
				res := evt.Result
				if res == nil {
					continue
				}
				if res.ConversationID != "" {
					partial.SessionID = res.ConversationID
					p.sessionID = res.ConversationID
				}
				if res.Status != "" && res.Status != "SUCCESS" {
					msg := strings.TrimSpace(res.Error)
					if msg == "" {
						msg = res.Status
					}
					partial.Text = textTracker.finalText()
					dropProc()
					return partial, fmt.Errorf("agy failed for bot %q: %s", bot.ID, msg)
				}
				text := strings.TrimSpace(res.Response)
				if text == "" {
					text = textTracker.finalText()
				}
				if m := strings.TrimSpace(res.Model); m != "" {
					partial.Model = m
					partial.Provider = inferAgyProvider(m)
				}
				var usage Usage
				if res.Usage != nil {
					usage.InputTokens = deltaCounter(res.Usage.InputTokens, &p.prevInput)
					usage.OutputTokens = deltaCounter(res.Usage.OutputTokens, &p.prevOutput)
					usage.CacheReadTokens = deltaCounter(res.Usage.CacheReadTokens, &p.prevCacheRead)
					usage.CacheWriteTokens = deltaCounter(res.Usage.CacheWriteTokens, &p.prevCacheWrite)
				}
				if (sawTool || len(seenToolSteps) > 0 || resumedWithoutBaseline) && usage.FirstStep == nil {
					usage.AggregatedOnly = true
				}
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
