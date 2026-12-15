package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSyncCursorMessagesAndRoutineRuns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s1, err := NewStore(filepath.Join(dir, "d1", "sessions.json"))
	tbMust(t, err)
	defer s1.Close()
	s2, err := NewStore(filepath.Join(dir, "d2", "sessions.json"))
	tbMust(t, err)
	defer s2.Close()
	tbMust(t, tbDrop1(s1.AppendMessage(ChatMessage{ID: "msg_1", BotID: "assistant", Role: "user", Text: "Check server health", CreatedAt: "2026-11-24T01:00:00Z"})))
	tbMust(t, tbDrop1(s1.AppendMessage(ChatMessage{ID: "msg_2", BotID: "assistant", Role: "assistant", Text: "All services are green.", CreatedAt: "2026-11-24T01:00:05Z"})))
	tbMust(t, tbDrop1(s1.RecordRoutineRun(RoutineRun{ID: "run_1", BotID: "assistant", RoutineID: "morning", Harness: "codex", Model: "o3", StartedAt: "2026-11-24T01:01:00Z", FinishedAt: "2026-11-24T01:01:02Z", SlotKey: "assistant:morning:2026-11-24T01:01"})))
	msgs, nextMsg, err := s1.ExportMessagesSince(0, 100)
	tbMust(t, err)
	tbFailIf(t, len(msgs) != 2 || nextMsg <= 0, "expected 2 exported messages, got %d (next=%d)", len(msgs), nextMsg)
	runs, nextRun, err := s1.ExportRoutineRunsSince("", 100)
	tbMust(t, err)
	tbFailIf(t, len(runs) != 1 || nextRun == "" || runs[0].Harness != "codex" || runs[0].Model != "o3", "expected 1 exported routine run with harness/model, got %+v", runs)
	insM, err := s2.ImportMessages(msgs)
	tbFailIf(t, err != nil || insM != 2, "expected 2 imported messages, got %d (%v)", insM, err)
	insM2, err := s2.ImportMessages(msgs)
	tbFailIf(t, err != nil || insM2 != 0, "expected 0 duplicate messages on re-import, got %d (%v)", insM2, err)
	insR, err := s2.ImportRoutineRuns(runs)
	tbFailIf(t, err != nil || insR != 1, "expected 1 imported routine run, got %d (%v)", insR, err)
	importedRuns, err := s2.ListRoutineRuns("assistant", "morning", 5)
	tbFailIf(t, err != nil || len(importedRuns) != 1 || importedRuns[0].Harness != "codex" || importedRuns[0].Model != "o3", "expected imported routine run harness/model preserved, got %+v err=%v", importedRuns, err)
	dupSlotRun := runs[0]
	dupSlotRun.ID = "run_from_standby"
	insR2, err := s2.ImportRoutineRuns([]RoutineRun{dupSlotRun})
	tbFailIf(t, err != nil || insR2 != 0, "expected slot_key duplicate skipped, got %d (%v)", insR2, err)
	handoff, err := s2.RecentMessagesForHandoff("assistant", 8)
	tbFailIf(t, err != nil || len(handoff) != 2, "expected 2 handoff messages, got %d (%v)", len(handoff), err)
	tbFailIf(t, handoff[0].Role != "user" || handoff[1].Role != "assistant", "unexpected handoff order: %+v", handoff)
	tbMust(t, s2.SetMeta("sync_cursor:test", "42"))
	if got := s2.GetMeta("sync_cursor:test"); got != "42" {
		t.Fatalf("expected meta 42, got %q", got)
	}
}
func TestExportRoutineRunsSinceFixedWidthAndCompositeCursor(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "hub.db")
	st, err := NewStore(dbPath)
	tbMust(t, err)
	legacyRows := []struct {
		id, startedAt string
	}{
		{"run_a", "2026-11-24T10:00:00Z"}, {"run_b", "2026-11-24T10:00:00.12Z"}, {"run_c", "2026-11-24T10:00:00.120000000Z"}, {"run_d", "2026-11-24T10:00:00.121Z"},
	}
	for _, r := range legacyRows {
		if _, err := st.DB().Exec(`
			INSERT INTO routine_runs(id, bot_id, routine_id, routine_name, trigger, status, delivery, model, output, error, duration_ms, cost_usd, input_tokens, output_tokens, started_at, finished_at, injected_at, slot_key)
			VALUES (?, 'ops', 'r1', 'R1', 'schedule', 'ok', 'receipt', '', '', '', 0, 0, 0, 0, ?, ?, '', '')
		`, r.id, r.startedAt, r.startedAt); err != nil {
			t.Fatal(err)
		}
	}
	after12, _, err := st.ExportRoutineRunsSince("2026-11-24T10:00:00.12Z", 10)
	tbMust(t, err)
	tbFailIf(t, len(after12) != 1 || after12[0].ID != "run_d", "expected only run_d (.121Z) after legacy .12Z cursor, got %+v", after12)
	var gotIDs []string
	cursor := ""
	for i := 0; i < 10; i++ {
		batch, next := tbVal2(st.ExportRoutineRunsSince(cursor, 1))(t)
		if len(batch) == 0 {
			break
		}
		if len(batch[0].StartedAt) != len(FixedWidthUTCFormat) {
			t.Fatalf("expected fixed-width UTC timestamp on exported run, got %q", batch[0].StartedAt)
		}
		tbFailIf(t, CompareRoutineRunCursor(next, cursor) <= 0, "cursor did not advance: prev=%q next=%q", cursor, next)
		gotIDs, cursor = append(gotIDs, batch[0].ID), next
	}
	wantOrder := "run_a,run_b,run_c,run_d"
	tbFailIf(t, strings.Join(gotIDs, ",") != wantOrder, "paginated order = %v, want %s", gotIDs, wantOrder)
	_ = st.Close()
	st2, err := NewStore(dbPath)
	tbMust(t, err)
	defer st2.Close()
	var nonFixed int
	tbMust(t, st2.DB().QueryRow(`SELECT COUNT(*) FROM routine_runs WHERE LENGTH(started_at) != ?`, len(FixedWidthUTCFormat)).Scan(&nonFixed))
	tbFailIf(t, nonFixed != 0, "expected openSQLite to normalize all legacy routine_runs timestamps, found %d non-fixed rows", nonFixed)
	allAfterReopen, _, err := st2.ExportRoutineRunsSince("", 10)
	tbFailIf(t, err != nil || len(allAfterReopen) != 4 || allAfterReopen[3].ID != "run_d", "unexpected rows after reopen: %+v err=%v", allAfterReopen, err)
}
func TestSyncMessageClientMsgIDOriginHostAndRandomIDs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s1, err := NewStore(filepath.Join(dir, "s1", "sessions.json"))
	tbMust(t, err)
	defer s1.Close()
	s2, err := NewStore(filepath.Join(dir, "s2", "sessions.json"))
	tbMust(t, err)
	defer s2.Close()
	msg, err := s1.AppendMessage(ChatMessage{BotID: "dev", Role: "user", Text: "deploy build", ClientMsgID: "cli-req-99", OriginHost: "host-macbook", ReplyTo: &MessageReplyTo{MessageID: "msg_target_1", Role: "assistant", Excerpt: "previous reply", Quote: "quoted span"}})
	tbMust(t, err)
	if !strings.HasPrefix(msg.ID, "msg_") || len(strings.Split(msg.ID, "_")) < 4 {
		t.Fatalf("expected crypto/rand entropy suffix on generated msg_uid, got %q", msg.ID)
	}
	exported, _, err := s1.ExportMessagesSince(0, 10)
	tbFailIf(t, err != nil || len(exported) != 1, "ExportMessagesSince: len=%d err=%v", len(exported), err)
	tbFailIf(t, exported[0].ClientMsgID != "cli-req-99" || exported[0].OriginHost != "host-macbook" || !strings.Contains(exported[0].ReplyToJSON, "msg_target_1"), "expected client_msg_id, origin_host, and reply_to_json exported, got %+v", exported[0])
	ins, err := s2.ImportMessages(exported)
	tbFailIf(t, err != nil || ins != 1, "ImportMessages: ins=%d err=%v", ins, err)
	if foundUID, ok := s2.FindMessageByClientMsgID("dev", "cli-req-99"); !ok || foundUID != msg.ID {
		t.Fatalf("FindMessageByClientMsgID on standby failed: ok=%v uid=%q want=%q", ok, foundUID, msg.ID)
	}
	listed, err := s2.ListMessages("dev", 10)
	tbFailIf(t, err != nil || len(listed) != 1 || listed[0].ClientMsgID != "cli-req-99" || listed[0].OriginHost != "host-macbook", "ListMessages lost client_msg_id/origin_host: %+v err=%v", listed, err)
	tbFailIf(t, listed[0].ReplyTo == nil || listed[0].ReplyTo.MessageID != "msg_target_1" || listed[0].ReplyTo.Quote != "quoted span", "ListMessages lost replyTo: %+v", listed[0].ReplyTo)
	if rr := tbVal(s1.RecordRoutineRun(RoutineRun{BotID: "dev", RoutineID: "r1"}))(t); !strings.HasPrefix(rr.ID, "run_") || len(strings.Split(rr.ID, "_")) < 4 {
		t.Fatalf("expected random suffix on generated routine run ID, got %q", rr.ID)
	}
}
func TestSQLitePragmasSessionsRecallAndPushTransactions(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer st.Close()
	var busyTimeout, fk int
	var journalMode string
	if err := st.DB().QueryRow(`PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil || busyTimeout != 5000 {
		t.Fatalf("PRAGMA busy_timeout = %d (err=%v), want 5000", busyTimeout, err)
	}
	if err := st.DB().QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d (err=%v), want 1", fk, err)
	}
	if err := st.DB().QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil || !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("PRAGMA journal_mode = %q (err=%v), want wal", journalMode, err)
	}
	s1, err := st.EnsureActiveSession("dev", "codex", "o3")
	tbMust(t, err)
	upd, err := st.RecordTurnDetail(s1.ID, TurnRecordUpdate{IncrementTurn: true, InputTokens: 1000, ContextWindowTokens: 200000})
	tbMust(t, err)
	tbFailIf(t, upd.LastContextWindowTokens != 200000, "expected returned LastContextWindowTokens=200000, got %d", upd.LastContextWindowTokens)
	arch1, ok, err := st.ArchiveSessionByID(s1.ID, "error", "oom", "")
	tbFailIf(t, err != nil || !ok || arch1.Status != "error", "first ArchiveSessionByID failed: ok=%v arch=%+v err=%v", ok, arch1, err)
	if _, ok2, err := st.ArchiveSessionByID(s1.ID, "reset", "overwrite", ""); err != nil || ok2 {
		t.Fatalf("second ArchiveSessionByID on archived session should be no-op, got ok=%v err=%v", ok2, err)
	}
	recheck, _ := st.GetSessionByID(s1.ID)
	tbFailIf(t, recheck.Status != "error" || recheck.LastError != "oom", "archived session was overwritten: %+v", recheck)
	s2, err := st.EnsureActiveSession("dev", "codex", "o3")
	tbMust(t, err)
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Role: "user", Text: "visible archived message alpha"})))
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{BotID: "dev", SessionID: s2.ID, Role: "internal", Text: "secret-internal-prompt-token-xyz"})))
	archivedOnly, err := st.ListSessions(SessionListOptions{BotID: "dev", IncludeActive: false})
	tbMust(t, err)
	tbFailIf(t, len(archivedOnly) != 1 || archivedOnly[0].SessionID != s1.ID, "ListSessions(IncludeActive: false) leaked active session: %+v", archivedOnly)
	withActive, err := st.ListSessions(SessionListOptions{BotID: "dev", IncludeActive: true})
	tbFailIf(t, err != nil || len(withActive) != 2, "ListSessions(IncludeActive: true) = %d (err=%v), want 2", len(withActive), err)
	internalHits, err := st.ListSessions(SessionListOptions{BotID: "dev", Query: "secret-internal-prompt-token-xyz", IncludeActive: true})
	tbFailIf(t, err != nil || len(internalHits) != 0, "ListSessions leaked internal message in query search: %+v err=%v", internalHits, err)
	var msgIDs []string
	for i := 0; i < 6; i++ {
		m := tbVal(st.AppendMessage(ChatMessage{BotID: "dev", SessionID: s1.ID, Role: "user", Text: fmt.Sprintf("turn-%d message body", i)}))(t)
		msgIDs = append(msgIDs, m.ID)
	}
	single, err := st.RecallSession(RecallOptions{BotID: "*", MessageID: msgIDs[0]})
	tbFailIf(t, err != nil || len(single.Messages) != 1 || single.Messages[0].ID != msgIDs[0], "RecallSession(BotID=*, MessageID) failed: %+v err=%v", single, err)
	paged, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: s1.ID, Offset: 2, Limit: 2})
	tbFailIf(t, err != nil || paged.TotalCount != 7 || paged.Returned != 2 || !paged.HasMore, "RecallSession offset/limit unexpected: %+v err=%v", paged, err)
	tailed, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: s1.ID, Tail: 2})
	tbFailIf(t, err != nil || tailed.TotalCount != 7 || tailed.Returned != 2 || !tailed.HasMore || tailed.Messages[1].ID != msgIDs[5], "RecallSession tail unexpected: %+v err=%v", tailed, err)
	tbMust(t, st.UpsertPushDevice(PushDevice{DeviceID: "iphone-1", Platform: "ios", Enabled: true}))
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = st.SetPushActivityToken("iphone-1", fmt.Sprintf("bot:%d", idx), fmt.Sprintf("tok-%d", idx))
		}(i)
	}
	wg.Wait()
	if devRec, ok, err := st.GetPushDevice("iphone-1"); err != nil || !ok || len(devRec.ActivityTokens) != 10 {
		t.Fatalf("expected all 10 concurrent activity tokens preserved, got len=%d ok=%v err=%v", len(devRec.ActivityTokens), ok, err)
	}
}
func TestSyncMessagesPreservesRotationAndCacheFields(t *testing.T) {
	t.Parallel()
	s1, err := NewStore(filepath.Join(t.TempDir(), "s1.db"))
	tbMust(t, err)
	defer s1.Close()
	s2, err := NewStore(filepath.Join(t.TempDir(), "s2.db"))
	tbMust(t, err)
	defer s2.Close()
	hitRate := 0.8
	_, err = s1.AppendMessage(ChatMessage{BotID: "dev", SessionID: "sess-2", Turn: 0, Role: "context_rotation", From: "system", Text: "Rotated", CacheReadTokens: 12000, CacheWriteTokens: 400, ContextTokens: 15000, CacheHitRate: &hitRate, Rotation: &ContextRotationRecord{ID: "rot-1", BotID: "dev", OldSessionID: "sess-1", NewSessionID: "sess-2", Reason: "cache_rotated", PrevContextTokens: 80000}, OriginHost: "host-a"})
	tbMust(t, err)
	exported, _, err := s1.ExportMessagesSince(0, 10)
	tbFailIf(t, err != nil || len(exported) != 1, "ExportMessagesSince: len=%d err=%v", len(exported), err)
	tbFailIf(t, exported[0].RotationJSON == "" || exported[0].CacheReadTokens != 12000 || exported[0].ContextTokens != 15000, "expected rotation and cache fields exported, got %+v", exported[0])
	ins, err := s2.ImportMessages(exported)
	tbFailIf(t, err != nil || ins != 1, "ImportMessages: ins=%d err=%v", ins, err)
	listed, err := s2.ListMessages("dev", 10)
	tbFailIf(t, err != nil || len(listed) != 1 || listed[0].Rotation == nil || listed[0].Rotation.ID != "rot-1" || listed[0].CacheReadTokens != 12000, "ListMessages lost rotation/cache fields after sync: %+v err=%v", listed, err)
}
