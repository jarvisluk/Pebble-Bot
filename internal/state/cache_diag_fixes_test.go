package state

import (
	"path/filepath"
	"testing"
)

func TestTaskReceiptMessagesExcludedFromContextAndHostQueries(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()
	if err := st.SetMeta("sync_host_id", "host-local"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	sess, err := st.EnsureActiveSession("bot-a", "agy", "gemini-4-hydrogen-medium")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}

	userMsg, err := st.AppendMessage(ChatMessage{
		BotID:      "bot-a",
		SessionID:  sess.ID,
		Turn:       1,
		Role:       "user",
		From:       "web",
		Text:       "hello from user",
		OriginHost: "host-local",
		CreatedAt:  "2026-12-16T10:00:00.000000000Z",
	})
	if err != nil {
		t.Fatalf("AppendMessage user: %v", err)
	}
	asstMsg, err := st.AppendMessage(ChatMessage{
		BotID:       "bot-a",
		SessionID:   sess.ID,
		Turn:        1,
		Role:        "assistant",
		From:        "bot:bot-a",
		Text:        "hello from assistant",
		InputTokens: 12000,
		DurationMs:  800,
		OriginHost:  "host-local",
		CreatedAt:   "2026-12-16T10:00:05.000000000Z",
	})
	if err != nil {
		t.Fatalf("AppendMessage assistant: %v", err)
	}
	// Task receipt and routine receipt messages from a remote host must not leak
	// into session handoff context or override warm/execution host queries.
	_, err = st.AppendMessage(ChatMessage{
		BotID:       "bot-a",
		SessionID:   sess.ID,
		Turn:        1,
		Role:        "assistant",
		From:        "task:tsk_remote_1",
		Text:        "background task receipt",
		InputTokens: 5000,
		DurationMs:  300,
		OriginHost:  "host-remote-worker",
		CreatedAt:   "2026-12-16T10:01:00.000000000Z",
	})
	if err != nil {
		t.Fatalf("AppendMessage task receipt: %v", err)
	}
	_, err = st.AppendMessage(ChatMessage{
		BotID:       "bot-a",
		SessionID:   sess.ID,
		Turn:        1,
		Role:        "internal",
		From:        "task:tsk_remote_2",
		Text:        "internal task wake receipt",
		InputTokens: 6000,
		DurationMs:  400,
		OriginHost:  "host-remote-worker-2",
		CreatedAt:   "2026-12-16T10:02:00.000000000Z",
	})
	if err != nil {
		t.Fatalf("AppendMessage internal task receipt: %v", err)
	}
	_, err = st.AppendMessage(ChatMessage{
		BotID:       "bot-a",
		SessionID:   sess.ID,
		Turn:        1,
		Role:        "assistant",
		From:        "routine:rtn_1",
		Text:        "routine receipt",
		InputTokens: 4000,
		DurationMs:  200,
		OriginHost:  "host-remote-routine",
		CreatedAt:   "2026-12-16T10:03:00.000000000Z",
	})
	if err != nil {
		t.Fatalf("AppendMessage routine receipt: %v", err)
	}

	afterMsgs, err := st.SessionContextMessagesAfterSeq(sess.ID, 0, "")
	if err != nil {
		t.Fatalf("SessionContextMessagesAfterSeq: %v", err)
	}
	if len(afterMsgs) != 2 || afterMsgs[0].ID != userMsg.ID || afterMsgs[1].ID != asstMsg.ID {
		t.Fatalf("expected only user+assistant messages from SessionContextMessagesAfterSeq, got %+v", afterMsgs)
	}

	recentMsgs, err := st.RecentSessionContextMessagesBefore(sess.ID, 10, "")
	if err != nil {
		t.Fatalf("RecentSessionContextMessagesBefore: %v", err)
	}
	if len(recentMsgs) != 2 || recentMsgs[0].ID != userMsg.ID || recentMsgs[1].ID != asstMsg.ID {
		t.Fatalf("expected only user+assistant messages from RecentSessionContextMessagesBefore, got %+v", recentMsgs)
	}

	warmHost, _, ok := st.LatestSessionWarmHost(sess.ID)
	if !ok || warmHost != "host-local" {
		t.Fatalf("expected LatestSessionWarmHost=host-local (ignoring task:%% and routine:%%), got host=%q ok=%v", warmHost, ok)
	}

	execHost, _, ok := st.LatestBotExecutionHost("bot-a")
	if !ok || execHost != "host-local" {
		t.Fatalf("expected LatestBotExecutionHost=host-local (ignoring task:%% and routine:%%), got host=%q ok=%v", execHost, ok)
	}
}
