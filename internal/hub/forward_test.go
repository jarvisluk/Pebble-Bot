package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type forwardCaptureHarness struct {
	mu          sync.Mutex
	prompts     []string
	attachments [][]harness.Attachment
}

func (f *forwardCaptureHarness) Kind() string { return "fake-forward" }
func (f *forwardCaptureHarness) Label() string { return "Fake Forward" }
func (f *forwardCaptureHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *forwardCaptureHarness) Close() {}
func (f *forwardCaptureHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.prompts = append(f.prompts, opts.Prompt)
	f.attachments = append(f.attachments, append([]harness.Attachment(nil), opts.Attachments...))
	f.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID, Text: "received"}, nil
}
func (f *forwardCaptureHarness) snapshot() ([]string, [][]harness.Attachment) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := append([]string(nil), f.prompts...)
	a := make([][]harness.Attachment, len(f.attachments))
	for i := range f.attachments {
		a[i] = append([]harness.Attachment(nil), f.attachments[i]...)
	}
	return p, a
}

func newForwardTestHub(t *testing.T, runner harness.Harness) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	reg.Register(runner)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha Analyst", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: runner.Kind()},
			{ID: "beta", Name: "Beta Writer", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: runner.Kind()},
			{ID: "gamma", Name: "Gamma Private", Workspace: filepath.Join(tmp, "workspaces", "gamma"), Harness: runner.Kind(), PrivateSessions: true},
		},
	}
	h := New(cfg, st, nil, reg)
	t.Cleanup(h.Close)
	return h, st
}

func TestForwardMessagePlainTextAndWithNote(t *testing.T) {
	t.Parallel()
	runner := &forwardCaptureHarness{}
	h, st := newForwardTestHub(t, runner)

	srcAssistant, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "Quarterly revenue grew 18% YoY.",
	})
	tbMust(t, err)
	srcUser, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "user",
		Text:  "Draft the executive summary from this.",
	})
	tbMust(t, err)

	// 1. Plain text assistant message without note
	prep1, _, err := h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcAssistant.ID,
		TargetBotID: "beta",
		Source:      "web",
	})
	tbMust(t, err)
	tbFailIf(t, prep1.ForwardedFrom == nil || prep1.ForwardedFrom.BotID != "alpha" || prep1.ForwardedFrom.BotName != "Alpha Analyst" || prep1.ForwardedFrom.MessageID != srcAssistant.ID || prep1.ForwardedFrom.Role != "assistant" || !prep1.ForwardedFrom.HasPayload || prep1.ForwardedFrom.Text != "Quarterly revenue grew 18% YoY." || prep1.ForwardedFrom.Comment != "" || prep1.ForwardedFrom.CreatedAt != srcAssistant.CreatedAt, "unexpected forwardedFrom: %+v", prep1.ForwardedFrom)

	// 2. User message with optional note (single turn)
	prep2, _, err := h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcUser.ID,
		TargetBotID: "beta",
		Note:        "Please refine the tone.",
		Source:      "web",
	})
	tbMust(t, err)
	tbFailIf(t, prep2.ForwardedFrom == nil || !prep2.ForwardedFrom.HasPayload || prep2.ForwardedFrom.Text != "Draft the executive summary from this." || prep2.ForwardedFrom.Comment != "Please refine the tone." || prep2.ForwardedFrom.CreatedAt != srcUser.CreatedAt, "unexpected prep2 forwardedFrom: %+v", prep2.ForwardedFrom)

	prompts, _ := runner.snapshot()
	tbFailIf(t, len(prompts) != 2, "expected strictly 2 harness prompts (1 per forward), got %d", len(prompts))
	wantHeader0 := `[Forwarded from bot "Alpha Analyst" (id: alpha), original assistant message ` + srcAssistant.ID + `, at ` + srcAssistant.CreatedAt + `]`
	wantHeader1 := `[Forwarded from bot "Alpha Analyst" (id: alpha), original user message ` + srcUser.ID + `, at ` + srcUser.CreatedAt + `]`
	tbFailIf(t, !strings.Contains(prompts[0], wantHeader0) || !strings.Contains(prompts[0], "Forwarded content:\nQuarterly revenue grew 18% YoY.") || strings.Contains(prompts[0], "User comment:"), "prompt[0] missing forward context:\n%s", prompts[0])
	tbFailIf(t, !strings.Contains(prompts[1], wantHeader1) || !strings.Contains(prompts[1], "Forwarded content:\nDraft the executive summary from this.") || !strings.Contains(prompts[1], "User comment:\nPlease refine the tone."), "prompt[1] missing comment/content:\n%s", prompts[1])

	msgs, err := st.ListMessages("beta", 20)
	tbMust(t, err)
	var userMsgs []state.ChatMessage
	for _, m := range msgs {
		if m.Role == "user" {
			userMsgs = append(userMsgs, m)
		}
	}
	tbFailIf(t, len(userMsgs) != 2, "expected 2 user messages on beta, got %d", len(userMsgs))
	tbFailIf(t, userMsgs[0].Text != "Quarterly revenue grew 18% YoY." || userMsgs[0].ForwardedFrom == nil || userMsgs[0].ForwardedFrom.BotID != "alpha" || !userMsgs[0].ForwardedFrom.HasPayload || userMsgs[0].ForwardedFrom.Text != "Quarterly revenue grew 18% YoY." || userMsgs[0].ForwardedFrom.Comment != "", "unexpected first persisted message: %+v", userMsgs[0])
	tbFailIf(t, userMsgs[1].Text != "Please refine the tone.\n\nDraft the executive summary from this." || userMsgs[1].ForwardedFrom == nil || userMsgs[1].ForwardedFrom.Role != "user" || !userMsgs[1].ForwardedFrom.HasPayload || userMsgs[1].ForwardedFrom.Text != "Draft the executive summary from this." || userMsgs[1].ForwardedFrom.Comment != "Please refine the tone.", "unexpected second persisted message: %+v", userMsgs[1])
}

func TestForwardMessageWithInboundAndOutboundAttachments(t *testing.T) {
	t.Parallel()
	runner := &forwardCaptureHarness{}
	h, st := newForwardTestHub(t, runner)

	// 1. User message with inbound file attachment
	inAtt, err := h.SaveInboundAttachment("alpha", "report.txt", []byte("alpha-report-body"))
	tbMust(t, err)
	srcUser, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "user",
		Text:  "See attached report",
		Media: []state.MessageMedia{inAtt.Media},
	})
	tbMust(t, err)

	// 2. Assistant message with outbound PNG attachment (no attachments table row originally)
	const png1x1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	outImg, err := h.SaveOutboundImage(filepath.Join(h.cfg.ProjectRoot, "workspaces", "alpha"), OutboundImage{
		DataBase64: png1x1,
		Filename:   "chart.png",
	})
	tbMust(t, err)
	srcAssistant, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "Generated chart",
		Media: []state.MessageMedia{outImg},
	})
	tbMust(t, err)

	// Forward both to beta
	_, _, err = h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcUser.ID,
		TargetBotID: "beta",
	})
	tbMust(t, err)
	_, _, err = h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcAssistant.ID,
		TargetBotID: "beta",
		Note:        "Check this chart",
	})
	tbMust(t, err)

	_, attsList := runner.snapshot()
	tbFailIf(t, len(attsList) != 2 || len(attsList[0]) != 1 || len(attsList[1]) != 1, "expected 1 attachment per forwarded turn, got %+v", attsList)
	tbFailIf(t, attsList[0][0].ID == inAtt.Media.ID, "expected new target-bot attachment ID, got same %q", attsList[0][0].ID)
	tbFailIf(t, attsList[1][0].ID == outImg.ID, "expected new target-bot attachment ID for outbound image, got same %q", attsList[1][0].ID)

	// Verify target bot owns both attachments and can materialize them cleanly without cross-bot errors
	for i, att := range []harness.Attachment{attsList[0][0], attsList[1][0]} {
		rec, ok, gerr := st.GetAttachment(att.ID)
		tbFailIf(t, gerr != nil || !ok || rec.BotID != "beta" || rec.Status != state.AttachmentStatusCommitted, "att[%d] unexpected record: ok=%v err=%v rec=%+v", i, ok, gerr, rec)
		mat, merr := h.MaterializeAttachmentByID(context.Background(), "beta", att.ID)
		tbFailIf(t, merr != nil || mat == nil || mat.Path == "", "att[%d] MaterializeAttachmentByID failed: %v", i, merr)
		raw, rerr := os.ReadFile(mat.Path)
		tbFailIf(t, rerr != nil || len(raw) == 0, "att[%d] materialized file unreadable: %v", i, rerr)
		if i == 0 {
			tbFailIf(t, string(raw) != "alpha-report-body", "unexpected text attachment content: %q", string(raw))
		} else {
			wantPNG, _ := base64.StdEncoding.DecodeString(png1x1)
			tbFailIf(t, len(raw) != len(wantPNG), "unexpected png attachment size: got %d want %d", len(raw), len(wantPNG))
		}
		// Ensure file exists in shared mediaDir (synced by syncer)
		resolvedPath, _, rerr := h.ResolveMediaFile(att.ID)
		tbFailIf(t, rerr != nil || !strings.HasPrefix(resolvedPath, h.MediaDir()), "att[%d] not in mediaDir: path=%q err=%v", i, resolvedPath, rerr)
	}
}

func TestForwardMessageValidationErrors(t *testing.T) {
	t.Parallel()
	runner := &forwardCaptureHarness{}
	h, st := newForwardTestHub(t, runner)

	alphaMsg, err := st.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "assistant", Text: "hello"})
	tbMust(t, err)
	sysMsg, err := st.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "system", Text: "session reset"})
	tbMust(t, err)
	stageMsg, err := st.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "stage", Text: "task card", Stage: &state.StageRef{Kind: "task", TaskID: "t1"}})
	tbMust(t, err)

	// Same bot
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{SourceBotID: "alpha", MessageID: alphaMsg.ID, TargetBotID: "alpha"})
	tbFailIf(t, !errors.Is(err, ErrForwardSameBot), "expected ErrForwardSameBot, got %v", err)

	// Missing target bot
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{SourceBotID: "alpha", MessageID: alphaMsg.ID, TargetBotID: "missing"})
	tbFailIf(t, !errors.Is(err, ErrBotNotFound), "expected ErrBotNotFound, got %v", err)

	// Missing message
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{SourceBotID: "alpha", MessageID: "msg_missing", TargetBotID: "beta"})
	tbFailIf(t, !errors.Is(err, ErrMessageNotFound), "expected ErrMessageNotFound, got %v", err)

	// Cross-bot message ID spoofing (alpha's message requested under gamma)
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{SourceBotID: "gamma", MessageID: alphaMsg.ID, TargetBotID: "beta"})
	tbFailIf(t, !errors.Is(err, ErrMessageNotFound), "expected ErrMessageNotFound for cross-bot messageId, got %v", err)

	// Non-forwardable roles
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{SourceBotID: "alpha", MessageID: sysMsg.ID, TargetBotID: "beta"})
	tbFailIf(t, !errors.Is(err, ErrMessageNotForwardable), "expected ErrMessageNotForwardable for system msg, got %v", err)
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{SourceBotID: "alpha", MessageID: stageMsg.ID, TargetBotID: "beta"})
	tbFailIf(t, !errors.Is(err, ErrMessageNotForwardable), "expected ErrMessageNotForwardable for stage msg, got %v", err)
}

func TestForwardMessageWithCommentAttachmentsCleanupAndOwnership(t *testing.T) {
	t.Parallel()
	runner := &forwardCaptureHarness{}
	h, st := newForwardTestHub(t, runner)

	srcAtt, err := h.SaveInboundAttachment("alpha", "source.txt", []byte("source-attachment-data"))
	tbMust(t, err)
	srcMsg, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "**Markdown** summary with `code`",
		Media: []state.MessageMedia{srcAtt.Media},
	})
	tbMust(t, err)

	// User uploads a new attachment under target bot (beta) for the comment
	commentAtt, err := h.SaveInboundAttachment("beta", "extra.txt", []byte("comment-attachment-data"))
	tbMust(t, err)

	// 1. Cross-bot comment MediaID (owned by alpha) must be rejected without leaking copies
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcMsg.ID,
		TargetBotID: "beta",
		Note:        "Steal alpha attachment",
		MediaIDs:    []string{srcAtt.Media.ID},
	})
	tbFailIf(t, !errors.Is(err, ErrAttachmentExpired), "expected ErrAttachmentExpired for cross-bot mediaId, got %v", err)

	// 2. CleanupStaged must only delete copied source media and preserve user-staged comment media
	prepOnly, err := h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcMsg.ID,
		TargetBotID: "beta",
		Note:        "Temp prepare",
		MediaIDs:    []string{commentAtt.Media.ID},
	})
	tbMust(t, err)
	tbFailIf(t, len(prepOnly.MediaIDs) != 2 || len(prepOnly.ForwardedFrom.MediaIDs) != 1, "unexpected prepared media layout: all=%v fwd=%v", prepOnly.MediaIDs, prepOnly.ForwardedFrom.MediaIDs)
	copiedID := prepOnly.ForwardedFrom.MediaIDs[0]
	prepOnly.CleanupStaged(h)
	_, okCopied, _ := st.GetAttachment(copiedID)
	tbFailIf(t, okCopied, "expected copied forward attachment %q to be deleted by CleanupStaged", copiedID)
	_, okComment, _ := st.GetAttachment(commentAtt.Media.ID)
	tbFailIf(t, !okComment, "expected user-staged comment attachment %q to survive CleanupStaged", commentAtt.Media.ID)

	// 3. Full forward with source attachment + user comment + user comment attachment
	prep, _, err := h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcMsg.ID,
		TargetBotID: "beta",
		Note:        "Compare with extra.txt",
		MediaIDs:    []string{commentAtt.Media.ID, commentAtt.Media.ID}, // duplicate should be deduped
		Source:      "web",
	})
	tbMust(t, err)
	tbFailIf(t, len(prep.MediaIDs) != 2, "expected 2 combined media IDs, got %v", prep.MediaIDs)
	tbFailIf(t, len(prep.ForwardedFrom.MediaIDs) != 1 || prep.ForwardedFrom.MediaIDs[0] != prep.MediaIDs[0] || prep.MediaIDs[1] != commentAtt.Media.ID, "expected forwarded media first and comment media second: all=%v fwd=%v", prep.MediaIDs, prep.ForwardedFrom.MediaIDs)

	prompts, attsList := runner.snapshot()
	tbFailIf(t, len(prompts) != 1 || len(attsList) != 1 || len(attsList[0]) != 2, "expected single turn with 2 attachments, got prompts=%d atts=%+v", len(prompts), attsList)
	tbFailIf(t, !strings.Contains(prompts[0], "Forwarded content:\n**Markdown** summary with `code`") || !strings.Contains(prompts[0], "User comment:\nCompare with extra.txt"), "unexpected combined prompt:\n%s", prompts[0])

	msgs, err := st.ListMessages("beta", 10)
	tbMust(t, err)
	var userMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "user" {
			userMsg = &msgs[i]
			break
		}
	}
	tbFailIf(t, userMsg == nil || len(userMsg.Media) != 2 || userMsg.ForwardedFrom == nil || !userMsg.ForwardedFrom.HasPayload, "unexpected persisted forwarded message: %+v", userMsg)
	tbFailIf(t, len(userMsg.ForwardedFrom.MediaIDs) != 1 || userMsg.ForwardedFrom.MediaIDs[0] != userMsg.Media[0].ID || userMsg.Media[1].ID != commentAtt.Media.ID, "expected media ownership split via forwardedFrom.mediaIds: media=%+v fwd=%+v", userMsg.Media, userMsg.ForwardedFrom)
}

func TestForwardMessageAttachmentOnlySecondaryAndSlashText(t *testing.T) {
	t.Parallel()
	runner := &forwardCaptureHarness{}
	h, st := newForwardTestHub(t, runner)

	// 1. Attachment-only message (empty text)
	inAtt, err := h.SaveInboundAttachment("alpha", "diagram.txt", []byte("diagram-bytes"))
	tbMust(t, err)
	attOnlyMsg, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "",
		Media: []state.MessageMedia{inAtt.Media},
	})
	tbMust(t, err)

	// Forward attachment-only without comment
	prepNoComment, _, err := h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   attOnlyMsg.ID,
		TargetBotID: "beta",
	})
	tbMust(t, err)
	tbFailIf(t, prepNoComment.DisplayText != "" || len(prepNoComment.ForwardedFrom.MediaIDs) != 1, "unexpected attachment-only prep: %+v", prepNoComment)

	// Forward attachment-only with comment
	_, _, err = h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   attOnlyMsg.ID,
		TargetBotID: "beta",
		Note:        "Explain this diagram",
	})
	tbMust(t, err)

	// 2. Source message starting with '/' must NOT be hijacked as a slash command
	slashMsg, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "/compact is mentioned in the runbook",
	})
	tbMust(t, err)
	_, _, err = h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   slashMsg.ID,
		TargetBotID: "beta",
	})
	tbMust(t, err)

	// 3. Secondary forwarding: forward beta's already-forwarded attachment+comment message to gamma
	betaMsgs, err := st.ListMessages("beta", 20)
	tbMust(t, err)
	var betaFwdWithComment *state.ChatMessage
	for i := range betaMsgs {
		if betaMsgs[i].Role == "user" && betaMsgs[i].ForwardedFrom != nil && betaMsgs[i].ForwardedFrom.Comment == "Explain this diagram" {
			betaFwdWithComment = &betaMsgs[i]
			break
		}
	}
	tbFailIf(t, betaFwdWithComment == nil, "expected beta forwarded message with comment")
	_, _, err = h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "beta",
		MessageID:   betaFwdWithComment.ID,
		TargetBotID: "gamma",
		Note:        "Second hop review",
	})
	tbMust(t, err)

	prompts, attsList := runner.snapshot()
	tbFailIf(t, len(prompts) != 4, "expected 4 harness turns, got %d", len(prompts))
	tbFailIf(t, !strings.Contains(prompts[0], harness.DefaultAttachmentOnlyPrompt), "attachment-only prompt should retain default attachment prompt:\n%s", prompts[0])
	tbFailIf(t, !strings.Contains(prompts[1], "User comment:\nExplain this diagram") || strings.Contains(prompts[1], "Forwarded content:"), "attachment-only with comment prompt unexpected:\n%s", prompts[1])
	tbFailIf(t, !strings.Contains(prompts[2], "Forwarded content:\n/compact is mentioned in the runbook"), "slash-prefixed forwarded text must reach harness with forward wrapper:\n%s", prompts[2])
	tbFailIf(t, !strings.Contains(prompts[3], `original user message `+betaFwdWithComment.ID) || !strings.Contains(prompts[3], "Forwarded content:\nExplain this diagram") || !strings.Contains(prompts[3], "User comment:\nSecond hop review") || len(attsList[3]) != 1, "secondary forward lost content or attachment: prompt=%s atts=%+v", prompts[3], attsList[3])

	// 4. Backward compatibility: v1 MessageForwardedFrom (HasPayload == false)
	legacyOut := formatPromptWithForwardedFrom("Legacy note\n\nLegacy body", &state.MessageForwardedFrom{
		BotID:     "alpha",
		BotName:   "Alpha Analyst",
		MessageID: "msg_legacy_1",
		Role:      "assistant",
		CreatedAt: "2026-12-20T00:00:00Z",
	})
	tbFailIf(t, legacyOut != "[Forwarded from bot \"Alpha Analyst\" (id: alpha), original assistant message msg_legacy_1, at 2026-12-20T00:00:00Z]\n\nLegacy note\n\nLegacy body", "unexpected legacy v1 formatted prompt:\n%s", legacyOut)
}

func TestForwardMergedMessagesChronologicalAttachmentsAndPrompt(t *testing.T) {
	t.Parallel()
	runner := &forwardCaptureHarness{}
	h, st := newForwardTestHub(t, runner)

	att1, err := h.SaveInboundAttachment("alpha", "metrics.csv", []byte("q4,18%"))
	tbMust(t, err)
	const png1x1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	outImg, err := h.SaveOutboundImage(filepath.Join(h.cfg.ProjectRoot, "workspaces", "alpha"), OutboundImage{
		DataBase64: png1x1,
		Filename:   "trend.png",
	})
	tbMust(t, err)

	m1, err := st.AppendMessage(state.ChatMessage{
		BotID:     "alpha",
		Role:      "user",
		Text:      "First: check Q4 metrics",
		Media:     []state.MessageMedia{att1.Media},
		CreatedAt: "2026-12-30T10:00:00Z",
	})
	tbMust(t, err)
	m2, err := st.AppendMessage(state.ChatMessage{
		BotID:     "alpha",
		Role:      "assistant",
		Text:      "Second: revenue grew 18% YoY.",
		Media:     []state.MessageMedia{outImg},
		CreatedAt: "2026-12-30T10:01:00Z",
	})
	tbMust(t, err)
	m3, err := st.AppendMessage(state.ChatMessage{
		BotID:     "alpha",
		Role:      "user",
		Text:      "Third: draft the summary.",
		CreatedAt: "2026-12-30T10:02:00Z",
	})
	tbMust(t, err)

	commentAtt, err := h.SaveInboundAttachment("beta", "template.md", []byte("# Template"))
	tbMust(t, err)

	// Pass IDs deliberately out of chronological order and with a duplicate; backend must dedupe and sort chronologically.
	prep, _, err := h.ForwardMessages(context.Background(), ForwardMessagesRequest{
		SourceBotID: "alpha",
		MessageIDs:  []string{m3.ID, m1.ID, m2.ID, m1.ID},
		TargetBotID: "beta",
		Note:        "Synthesize all 3 messages with the template.",
		MediaIDs:    []string{commentAtt.Media.ID},
		Source:      "web",
	})
	tbMust(t, err)
	tbFailIf(t, prep.ForwardedFrom == nil || !prep.ForwardedFrom.Merged || !prep.ForwardedFrom.HasPayload || len(prep.ForwardedFrom.Items) != 3, "unexpected merged forwardedFrom: %+v", prep.ForwardedFrom)
	tbFailIf(t, prep.ForwardedFrom.Items[0].MessageID != m1.ID || prep.ForwardedFrom.Items[1].MessageID != m2.ID || prep.ForwardedFrom.Items[2].MessageID != m3.ID, "merged items not sorted chronologically: %+v", prep.ForwardedFrom.Items)
	tbFailIf(t, len(prep.ForwardedFrom.Items[0].MediaIDs) != 1 || len(prep.ForwardedFrom.Items[1].MediaIDs) != 1 || len(prep.ForwardedFrom.Items[2].MediaIDs) != 0, "unexpected per-item mediaIds: %+v", prep.ForwardedFrom.Items)
	tbFailIf(t, len(prep.ForwardedFrom.MediaIDs) != 2 || len(prep.MediaIDs) != 3, "expected 2 forwarded media + 1 comment media = 3 total, got fwd=%v all=%v", prep.ForwardedFrom.MediaIDs, prep.MediaIDs)

	prompts, attsList := runner.snapshot()
	tbFailIf(t, len(prompts) != 1 || len(attsList) != 1 || len(attsList[0]) != 3, "expected strictly 1 turn with 3 attachments, got prompts=%d atts=%+v", len(prompts), attsList)
	p0 := prompts[0]
	idx1 := strings.Index(p0, "First: check Q4 metrics")
	idx2 := strings.Index(p0, "Second: revenue grew 18% YoY.")
	idx3 := strings.Index(p0, "Third: draft the summary.")
	idxNote := strings.Index(p0, "Synthesize all 3 messages with the template.")
	tbFailIf(t, idx1 < 0 || idx2 < 0 || idx3 < 0 || idxNote < 0 || !(idx1 < idx2 && idx2 < idx3 && idx3 < idxNote), "merged prompt missing or out-of-order sections:\n%s", p0)
	tbFailIf(t, !strings.Contains(p0, `[Forwarded chat history from bot "Alpha Analyst" (id: alpha), 3 message(s)]`), "missing merged header:\n%s", p0)

	// Verify persisted message on beta
	betaMsgs, err := st.ListMessages("beta", 10)
	tbMust(t, err)
	var persisted *state.ChatMessage
	for i := range betaMsgs {
		if betaMsgs[i].Role == "user" {
			persisted = &betaMsgs[i]
			break
		}
	}
	tbFailIf(t, persisted == nil || persisted.ForwardedFrom == nil || !persisted.ForwardedFrom.IsMerged() || len(persisted.ForwardedFrom.Items) != 3 || len(persisted.Media) != 3, "unexpected persisted merged forward: %+v", persisted)

	// Verify nested re-forwarding of merged forward card is strictly rejected by BOTH single and merged endpoints!
	_, err = h.PrepareForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "beta",
		MessageID:   persisted.ID,
		TargetBotID: "gamma",
	})
	tbFailIf(t, !errors.Is(err, ErrMessageNotForwardable), "expected ErrMessageNotForwardable when single-forwarding a merged card, got %v", err)

	_, err = h.PrepareMergedForwardMessage(context.Background(), ForwardMessagesRequest{
		SourceBotID: "beta",
		MessageIDs:  []string{persisted.ID},
		TargetBotID: "gamma",
	})
	tbFailIf(t, !errors.Is(err, ErrMessageNotForwardable), "expected ErrMessageNotForwardable when merged-forwarding a merged card, got %v", err)
}

func TestForwardMergedMessagesValidationAndCleanup(t *testing.T) {
	t.Parallel()
	runner := &forwardCaptureHarness{}
	h, st := newForwardTestHub(t, runner)

	m1, err := st.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "user", Text: "hello"})
	tbMust(t, err)
	sysMsg, err := st.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "system", Text: "sys"})
	tbMust(t, err)

	// Same bot
	_, err = h.PrepareMergedForwardMessage(context.Background(), ForwardMessagesRequest{SourceBotID: "alpha", MessageIDs: []string{m1.ID}, TargetBotID: "alpha"})
	tbFailIf(t, !errors.Is(err, ErrForwardSameBot), "expected ErrForwardSameBot, got %v", err)

	// Non-forwardable system message in batch
	_, err = h.PrepareMergedForwardMessage(context.Background(), ForwardMessagesRequest{SourceBotID: "alpha", MessageIDs: []string{m1.ID, sysMsg.ID}, TargetBotID: "beta"})
	tbFailIf(t, !errors.Is(err, ErrMessageNotForwardable), "expected ErrMessageNotForwardable, got %v", err)

	// Exceeding limit (> maxMergedForwardMessages)
	tooMany := make([]string, maxMergedForwardMessages+1)
	for i := range tooMany {
		tooMany[i] = "msg_limit_" + strings.Repeat("x", 1) + string(rune('a'+(i%26))) + string(rune('0'+(i/26)))
	}
	_, err = h.PrepareMergedForwardMessage(context.Background(), ForwardMessagesRequest{SourceBotID: "alpha", MessageIDs: tooMany, TargetBotID: "beta"})
	tbFailIf(t, !errors.Is(err, ErrMergedForwardLimit), "expected ErrMergedForwardLimit, got %v", err)

	// Missing message in batch
	_, err = h.PrepareMergedForwardMessage(context.Background(), ForwardMessagesRequest{SourceBotID: "alpha", MessageIDs: []string{m1.ID, "msg_does_not_exist"}, TargetBotID: "beta"})
	tbFailIf(t, !errors.Is(err, ErrMessageNotFound), "expected ErrMessageNotFound, got %v", err)
}
