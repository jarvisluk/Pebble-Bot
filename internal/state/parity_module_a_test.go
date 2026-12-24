package state

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParitySessionResetWatermarkAndCrossPeerZero(t *testing.T) {
	t.Parallel()
	hostA, err := NewStore(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer hostB.Close()

	base := time.Now().UTC().Add(-10 * time.Minute)
	created := formatFixedUTC(base)
	warmTS := formatFixedUTC(base.Add(2 * time.Minute))

	const sid = "ses_parity_reset"
	if _, err := hostA.ImportSessions([]SyncSessionRow{{
		ID:                      sid,
		BotID:                   "bot1",
		Harness:                 "claude",
		Model:                   "claude-sonnet-4-5",
		Status:                  "active",
		LastContextTokens:       58153,
		LastContextWindowTokens: 200000,
		LastCacheTouchAt:        warmTS,
		LastCacheTTLSec:         300,
		CreatedAt:               created,
		LastActiveAt:            warmTS,
	}}); err != nil {
		t.Fatalf("ImportSessions A: %v", err)
	}
	if _, err := hostA.DB().Exec(`UPDATE sessions SET runtime_session_id = ? WHERE id = ?`, "rt-claude-1", sid); err != nil {
		t.Fatalf("set runtime_session_id A: %v", err)
	}

	expWarm, _, err := hostA.ExportSessionsSince("", 50)
	if err != nil || len(expWarm) != 1 {
		t.Fatalf("ExportSessionsSince warm: len=%d err=%v", len(expWarm), err)
	}
	if _, err := hostB.ImportSessions(expWarm); err != nil {
		t.Fatalf("ImportSessions warm B: %v", err)
	}

	// Brand-new untouched empty shell (rLast == rCreated) must NOT clobber warm telemetry.
	shellTS := formatFixedUTC(base.Add(3 * time.Minute))
	if _, err := hostB.ImportSessions([]SyncSessionRow{{
		ID:           sid,
		BotID:        "bot1",
		Harness:      "claude",
		Status:       "active",
		CreatedAt:    shellTS,
		LastActiveAt: shellTS,
	}}); err != nil {
		t.Fatalf("ImportSessions empty shell: %v", err)
	}
	gotB, ok := hostB.GetSessionByID(sid)
	if !ok {
		t.Fatalf("GetSessionByID B after shell: missing")
	}
	if gotB.LastContextTokens != 58153 {
		t.Fatalf("untouched empty shell clobbered warm telemetry: got %d, want 58153", gotB.LastContextTokens)
	}

	// Clear with mismatched harness: must still clear telemetry & advance last_active_at, keeping runtime_session_id.
	if err := hostA.ClearSessionHarnessRuntimeWithReason(sid, "codex", ColdReasonModelSwitched); err != nil {
		t.Fatalf("ClearSessionHarnessRuntimeWithReason mismatch: %v", err)
	}
	gotA, ok := hostA.GetSessionByID(sid)
	if !ok {
		t.Fatalf("GetSessionByID A after mismatch clear: missing")
	}
	if gotA.LastContextTokens != 0 || gotA.LastContextWindowTokens != 0 || gotA.LastCacheTouchAt != "" || gotA.LastCacheTTLSec != 0 {
		t.Fatalf("expected telemetry zeroed on mismatch harness clear, got %+v", gotA)
	}
	if gotA.RuntimeSessionID != "rt-claude-1" {
		t.Fatalf("expected mismatched harness clear to keep runtime_session_id, got %q", gotA.RuntimeSessionID)
	}
	if gotA.LastActiveAt <= warmTS {
		t.Fatalf("expected last_active_at strictly > %s, got %s", warmTS, gotA.LastActiveAt)
	}

	// Sync reset row to hostB -> telemetry must transition 58153 -> 0.
	expReset, _, err := hostA.ExportSessionsSince(FormatSessionSyncCursor(warmTS, sid), 50)
	if err != nil || len(expReset) != 1 {
		t.Fatalf("ExportSessionsSince reset: len=%d err=%v", len(expReset), err)
	}
	if _, err := hostB.ImportSessions(expReset); err != nil {
		t.Fatalf("ImportSessions reset B: %v", err)
	}
	gotB, ok = hostB.GetSessionByID(sid)
	if !ok {
		t.Fatalf("GetSessionByID B after reset: missing")
	}
	if gotB.LastContextTokens != 0 || gotB.LastContextWindowTokens != 0 || gotB.LastCacheTouchAt != "" || gotB.LastCacheTTLSec != 0 {
		t.Fatalf("expected hostB telemetry reset to 0, got %+v", gotB)
	}

	// Clear with matching harness: must clear runtime_session_id too.
	prevLast := gotA.LastActiveAt
	if err := hostA.ClearSessionHarnessRuntimeWithReason(sid, "claude", ColdReasonContextOverflowReset); err != nil {
		t.Fatalf("ClearSessionHarnessRuntimeWithReason match: %v", err)
	}
	gotA, ok = hostA.GetSessionByID(sid)
	if !ok {
		t.Fatalf("GetSessionByID A after match clear: missing")
	}
	if gotA.RuntimeSessionID != "" {
		t.Fatalf("expected matching harness clear to empty runtime_session_id, got %q", gotA.RuntimeSessionID)
	}
	if gotA.LastActiveAt <= prevLast {
		t.Fatalf("expected last_active_at monotonic advance > %s, got %s", prevLast, gotA.LastActiveAt)
	}
}

func TestParityMessageUpsertStageSteeredBotReadAndMonotonicMetrics(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "msg.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	ts := formatFixedUTC(time.Now().UTC().Add(-1 * time.Minute))
	hit1 := 0.50
	hit2 := 0.85
	initial := chatMessageToSyncRow(ChatMessage{
		ID:                   "m_parity_1",
		SessionID:            "ses_m1",
		BotID:                "bot1",
		Turn:                 1,
		Role:                 "assistant",
		From:                 "bot:bot1",
		Text:                 "working",
		Stage:                &StageRef{Kind: "task", TaskID: "t1", Title: "Build", Subtitle: "running"},
		Tools:                []string{"Read"},
		DurationMs:           1200,
		GenerationDurationMs: 800,
		CostUSD:              0.01,
		InputTokens:          100,
		OutputTokens:         50,
		ContextTokens:        1000,
		CacheHitRate:         &hit1,
		Steered:              false,
		BotReadAt:            "",
		CreatedAt:            ts,
	})
	if _, err := st.ImportMessages([]SyncMessageRow{initial}); err != nil {
		t.Fatalf("ImportMessages initial: %v", err)
	}

	readTS := formatFixedUTC(time.Now().UTC())
	updated := chatMessageToSyncRow(ChatMessage{
		ID:                   "m_parity_1",
		SessionID:            "ses_m1",
		BotID:                "bot1",
		Turn:                 1,
		Role:                 "assistant",
		From:                 "bot:bot1",
		Text:                 "working",
		Stage:                &StageRef{Kind: "task", TaskID: "t1", Title: "Build", Subtitle: "completed"},
		Tools:                []string{"Read", "Edit"},
		DurationMs:           2500,
		GenerationDurationMs: 1400,
		CostUSD:              0.03,
		InputTokens:          250,
		OutputTokens:         120,
		ContextTokens:        2400,
		CacheHitRate:         &hit2,
		Steered:              true,
		BotReadAt:            readTS,
		CreatedAt:            ts,
	})
	if _, err := st.ImportMessages([]SyncMessageRow{updated}); err != nil {
		t.Fatalf("ImportMessages updated: %v", err)
	}

	exported, _, err := st.ExportMessagesSince(0, 10)
	if err != nil || len(exported) != 1 {
		t.Fatalf("ExportMessagesSince: len=%d err=%v", len(exported), err)
	}
	roundTrip := exported[0].ToChatMessage()
	if !roundTrip.Steered {
		t.Fatalf("expected Steered=true after round-trip")
	}
	if roundTrip.BotReadAt != readTS {
		t.Fatalf("BotReadAt = %q, want %q", roundTrip.BotReadAt, readTS)
	}
	if roundTrip.Stage == nil || roundTrip.Stage.Subtitle != "completed" {
		t.Fatalf("Stage.Subtitle = %+v, want completed", roundTrip.Stage)
	}
	if len(roundTrip.Tools) != 2 {
		t.Fatalf("Tools = %v, want 2 items", roundTrip.Tools)
	}
	if roundTrip.DurationMs != 2500 || roundTrip.OutputTokens != 120 || roundTrip.ContextTokens != 2400 {
		t.Fatalf("monotonic metrics not updated: dur=%d out=%d ctx=%d", roundTrip.DurationMs, roundTrip.OutputTokens, roundTrip.ContextTokens)
	}
	if roundTrip.CacheHitRate == nil || *roundTrip.CacheHitRate != hit2 {
		t.Fatalf("CacheHitRate = %v, want %v", roundTrip.CacheHitRate, hit2)
	}
}

func TestParityAgentReplyDedupInContextAndRecall(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "dedup.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	const sid = "ses_dedup"
	now := formatFixedUTC(time.Now().UTC())
	if _, err := st.ImportSessions([]SyncSessionRow{{ID: sid, BotID: "bot1", Harness: "claude", Status: "active", CreatedAt: now, LastActiveAt: now}}); err != nil {
		t.Fatalf("ImportSessions: %v", err)
	}
	_, _ = st.AppendMessage(ChatMessage{BotID: "bot1", SessionID: sid, Turn: 1, Role: "user", From: "user", Text: "alpha needle"})
	_, _ = st.AppendMessage(ChatMessage{BotID: "bot1", SessionID: sid, Turn: 1, Role: "agent_reply", From: "bot:bot1", Text: "dup needle reply"})
	_, _ = st.AppendMessage(ChatMessage{BotID: "bot1", SessionID: sid, Turn: 1, Role: "assistant", From: "bot:bot1", Text: "canonical needle assistant"})
	_, _ = st.AppendMessage(ChatMessage{BotID: "bot1", SessionID: sid, Turn: 2, Role: "agent_reply", From: "bot:bot1", Text: "standalone needle reply"})

	ctxMsgs, err := st.SessionContextMessagesAfterSeq(sid, 0, "")
	if err != nil {
		t.Fatalf("SessionContextMessagesAfterSeq: %v", err)
	}
	for _, m := range ctxMsgs {
		if m.Text == "dup needle reply" {
			t.Fatalf("SessionContextMessagesAfterSeq leaked duplicate agent_reply: %+v", ctxMsgs)
		}
	}
	if len(ctxMsgs) != 3 {
		t.Fatalf("SessionContextMessagesAfterSeq len=%d, want 3: %+v", len(ctxMsgs), ctxMsgs)
	}

	recalled, err := st.RecallSession(RecallOptions{BotID: "bot1", SessionID: sid, Limit: 20})
	if err != nil {
		t.Fatalf("RecallSession: %v", err)
	}
	if recalled.TotalCount != 3 {
		t.Fatalf("RecallSession TotalCount=%d, want 3", recalled.TotalCount)
	}
	for _, m := range recalled.Messages {
		if m.Text == "dup needle reply" {
			t.Fatalf("RecallSession leaked duplicate agent_reply: %+v", recalled.Messages)
		}
	}

	snips, err := st.sessionSnippets(sid, "needle", 20)
	if err != nil {
		t.Fatalf("sessionSnippets: %v", err)
	}
	for _, sn := range snips {
		if strings.Contains(sn.Excerpt, "dup needle reply") {
			t.Fatalf("sessionSnippets leaked duplicate agent_reply: %+v", snips)
		}
	}
}

func TestParityEmpiricalColdStartBaseTokensCJKAndNoisyPrompt(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "cold.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	base := time.Now().UTC().Add(-1 * time.Hour)
	ts := func(m int) string { return formatFixedUTC(base.Add(time.Duration(m) * time.Minute)) }

	// Clean CJK rotation: seed=1000 chars of CJK -> ~800 tokens (not 333).
	_, _ = st.AppendMessage(ChatMessage{
		BotID: "cjk-bot", SessionID: "cjk_new_1", Turn: 1, Role: "user", From: "user",
		Text: strings.Repeat("你好", 50), // 100 CJK runes -> ~80 tokens
	})
	_, err = st.InsertContextRotation(ContextRotationRecord{
		BotID: "cjk-bot", OldSessionID: "cjk_old_1", NewSessionID: "cjk_new_1", Harness: "claude",
		Reason: "cache_expired", SeedChars: 1000, MemorySnapshotChars: 0,
		ActualFirstTurnContextTokens: 12880,
		CreatedAt: ts(1), CompletedAt: ts(2),
	})
	if err != nil {
		t.Fatalf("InsertContextRotation clean CJK: %v", err)
	}

	// Newer noisy rotation with huge turn-1 prompt (>6000 runes) + media should be skipped in favor of clean sample.
	_, _ = st.AppendMessage(ChatMessage{
		BotID: "cjk-bot", SessionID: "cjk_new_2", Turn: 1, Role: "user", From: "user",
		Text:  strings.Repeat("a", 7000),
		Media: []MessageMedia{{ID: "med1", URL: "https://example.com/img.png", MimeType: "image/png"}},
	})
	_, err = st.InsertContextRotation(ContextRotationRecord{
		BotID: "cjk-bot", OldSessionID: "cjk_old_2", NewSessionID: "cjk_new_2", Harness: "claude",
		Reason: "cache_expired", SeedChars: 0, MemorySnapshotChars: 0,
		ActualFirstTurnContextTokens: 45000,
		CreatedAt: ts(5), CompletedAt: ts(6),
	})
	if err != nil {
		t.Fatalf("InsertContextRotation noisy: %v", err)
	}

	got := st.EmpiricalColdStartBaseTokens("cjk-bot", "claude")
	// 12880 - 800 (CJK seed) - 80 (CJK prompt) = 12000
	if got != 12000 {
		t.Fatalf("EmpiricalColdStartBaseTokens(cjk-bot) = %d, want 12000", got)
	}
}
