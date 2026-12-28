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
	tbFailIf(t, prep1.ForwardedFrom == nil || prep1.ForwardedFrom.BotID != "alpha" || prep1.ForwardedFrom.BotName != "Alpha Analyst" || prep1.ForwardedFrom.MessageID != srcAssistant.ID || prep1.ForwardedFrom.Role != "assistant", "unexpected forwardedFrom: %+v", prep1.ForwardedFrom)

	// 2. User message with optional note
	_, _, err = h.ForwardMessage(context.Background(), ForwardMessageRequest{
		SourceBotID: "alpha",
		MessageID:   srcUser.ID,
		TargetBotID: "beta",
		Note:        "Please refine the tone.",
		Source:      "web",
	})
	tbMust(t, err)

	prompts, _ := runner.snapshot()
	tbFailIf(t, len(prompts) != 2, "expected 2 harness prompts, got %d", len(prompts))
	tbFailIf(t, !strings.Contains(prompts[0], `[Forwarded from bot "Alpha Analyst" (id: alpha), original assistant message `+srcAssistant.ID+`]`) || !strings.Contains(prompts[0], "Quarterly revenue grew 18% YoY."), "prompt[0] missing forward context:\n%s", prompts[0])
	tbFailIf(t, !strings.Contains(prompts[1], `[Forwarded from bot "Alpha Analyst" (id: alpha), original user message `+srcUser.ID+`]`) || !strings.Contains(prompts[1], "User note:\nPlease refine the tone.") || !strings.Contains(prompts[1], "Forwarded content:\nDraft the executive summary from this."), "prompt[1] missing note/content:\n%s", prompts[1])

	msgs, err := st.ListMessages("beta", 20)
	tbMust(t, err)
	var userMsgs []state.ChatMessage
	for _, m := range msgs {
		if m.Role == "user" {
			userMsgs = append(userMsgs, m)
		}
	}
	tbFailIf(t, len(userMsgs) != 2, "expected 2 user messages on beta, got %d", len(userMsgs))
	tbFailIf(t, userMsgs[0].Text != "Quarterly revenue grew 18% YoY." || userMsgs[0].ForwardedFrom == nil || userMsgs[0].ForwardedFrom.BotID != "alpha", "unexpected first persisted message: %+v", userMsgs[0])
	tbFailIf(t, userMsgs[1].Text != "Please refine the tone.\n\nDraft the executive summary from this." || userMsgs[1].ForwardedFrom == nil || userMsgs[1].ForwardedFrom.Role != "user", "unexpected second persisted message: %+v", userMsgs[1])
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
