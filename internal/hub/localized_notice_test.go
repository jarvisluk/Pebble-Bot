package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"testing"
)

type noticeTestHarness struct {
	kind  string
	runFn func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (n *noticeTestHarness) Kind() string                             { return n.kind }
func (n *noticeTestHarness) Label() string                            { return n.kind }
func (n *noticeTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (n *noticeTestHarness) Close()                                   {}
func (n *noticeTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return n.runFn(ctx, opts)
}

func TestResetAndClearSessionEmitStructuredLocalizedNotices(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&noticeTestHarness{
		kind: "fake",
		runFn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_ses_1", Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   filepath.Join(dir, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(dir, "workspaces", "alpha"), Harness: "fake"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// 1. /reset with no active session emits session_reset_none notice.
	resNone, err := h.HandleInput(context.Background(), "alpha", "/reset", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("/reset (none): %v", err)
	}
	if resNone.Notice == nil || resNone.Notice.Code != state.NoticeSessionResetNone {
		t.Fatalf("expected NoticeSessionResetNone, got %+v", resNone.Notice)
	}

	// 2. Run a turn so an active session exists, then /reset emits session_reset with sessionId param.
	if _, err := h.HandleInput(context.Background(), "alpha", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	resReset, err := h.HandleInput(context.Background(), "alpha", "/reset", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("/reset (active): %v", err)
	}
	if resReset.Notice == nil || resReset.Notice.Code != state.NoticeSessionReset || resReset.Notice.Params["sessionId"] == "" {
		t.Fatalf("expected NoticeSessionReset with sessionId param, got %+v", resReset.Notice)
	}

	msgs, err := store.ListMessages("alpha", 20)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	foundResetMsg := false
	for _, m := range msgs {
		if m.Role == "system" && m.Notice != nil && m.Notice.Code == state.NoticeSessionReset && m.Notice.Params["sessionId"] != "" {
			foundResetMsg = true
		}
	}
	if !foundResetMsg {
		t.Fatalf("expected persisted system ChatMessage with NoticeSessionReset, got %+v", msgs)
	}

	// 3. /clear with no active session emits session_cleared_none; with active session emits session_cleared.
	resClearNone, err := h.HandleInput(context.Background(), "alpha", "/clear", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("/clear (none): %v", err)
	}
	if resClearNone.Notice == nil || resClearNone.Notice.Code != state.NoticeSessionClearedNone {
		t.Fatalf("expected NoticeSessionClearedNone, got %+v", resClearNone.Notice)
	}
	if _, err := h.HandleInput(context.Background(), "alpha", "hello 2", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	resCleared, err := h.HandleInput(context.Background(), "alpha", "/clear", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("/clear (active): %v", err)
	}
	if resCleared.Notice == nil || resCleared.Notice.Code != state.NoticeSessionCleared || resCleared.Notice.Params["sessionId"] == "" {
		t.Fatalf("expected NoticeSessionCleared with sessionId param, got %+v", resCleared.Notice)
	}
}

func TestCancelTaskAndDirectReceiptEmitStructuredStatusReasonAndNotice(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&noticeTestHarness{
		kind: "fake",
		runFn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   filepath.Join(dir, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(dir, "workspaces", "alpha"), Harness: "fake"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	tk, err := store.CreateBotTask(state.BotTask{
		ID:     "tsk_cancel_reason_1",
		BotID:  "alpha",
		Kind:   state.TaskKindRoutine,
		Title:  "Nightly Check",
		Prompt: "check logs",
		Status: state.TaskStatusRunning,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	cancelled, err := h.CancelTask(tk.ID)
	if err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	if cancelled.StatusReason == nil || cancelled.StatusReason.Code != state.TaskReasonCancelledByUser {
		t.Fatalf("expected StatusReason cancelled_by_user, got %+v", cancelled.StatusReason)
	}

	evs, err := store.ListBotTaskEvents(tk.ID, 0, 20)
	if err != nil {
		t.Fatalf("ListBotTaskEvents: %v", err)
	}
	foundStatusReason := false
	for _, ev := range evs {
		if ev.EventType == state.TaskEventStatus {
			if m, ok := ev.Payload.(map[string]any); ok && m["reasonCode"] == state.TaskReasonCancelledByUser {
				foundStatusReason = true
			}
		}
	}
	if !foundStatusReason {
		t.Fatalf("expected TaskEventStatus payload to carry reasonCode=cancelled_by_user, got %+v", evs)
	}

	if ok := h.appendTaskDirectReceipt(*cancelled, "Nightly Check"); !ok {
		t.Fatalf("expected appendTaskDirectReceipt to append error receipt")
	}
	msgs, err := store.ListMessages("alpha", 10)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("ListMessages: len=%d err=%v", len(msgs), err)
	}
	last := msgs[len(msgs)-1]
	if last.Notice == nil || last.Notice.Code != state.NoticeTaskCancelled || last.Notice.Params["reasonCode"] != state.TaskReasonCancelledByUser {
		t.Fatalf("expected NoticeTaskCancelled with reasonCode=cancelled_by_user, got %+v", last.Notice)
	}
}
