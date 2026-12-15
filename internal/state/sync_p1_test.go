package state

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportMessagesExcludingOriginNoEchoAndPagination(t *testing.T) {
	t.Parallel()
	st := tbVal(NewStore(filepath.Join(t.TempDir(), "hub.db")))(t)
	defer st.Close()
	fixtures := []ChatMessage{{ID: "m1", BotID: "dev", Role: "user", Text: "from A #1", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:01Z"}, {ID: "m2", BotID: "dev", Role: "user", Text: "from B #1", OriginHost: "host-b", CreatedAt: "2026-12-01T10:00:02Z"}, {ID: "m3", BotID: "dev", Role: "user", Text: "from A #2", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:03Z"}, {ID: "m4", BotID: "dev", Role: "user", Text: "from C #1", OriginHost: "host-c", CreatedAt: "2026-12-01T10:00:04Z"}, {ID: "m5", BotID: "dev", Role: "user", Text: "from A #3", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:05Z"}}
	for _, m := range fixtures {
		tbMust(t, tbDrop1(st.AppendMessage(m)))
	}
	rows, next := tbVal2(st.ExportMessagesSinceExcludingOrigin(0, 100, "host-a"))(t)
	tbGotEq(t, syncMsgIDsOf(rows), "m2,m4", "ExportMessagesSinceExcludingOrigin(host-a) = %q, want m2,m4")
	var maxID int64
	tbMust(t, st.DB().QueryRow(`SELECT MAX(id) FROM messages`).Scan(&maxID))
	tbFailIf(t, next != maxID, "expected cursor to advance to maxID=%d past trailing echo, got %d", maxID, next)
	var cursor int64
	var paged []string
	for round := 0; round < 10; round++ {
		batch, nc := tbVal2(st.ExportMessagesSinceExcludingOrigin(cursor, 1, "host-a"))(t)
		for _, r := range batch {
			paged = append(paged, r.MsgUID)
		}
		if nc <= cursor {
			break
		}
		cursor = nc
		if len(batch) < 1 {
			break
		}
	}
	tbFailIf(t, strings.Join(paged, ",") != "m2,m4" || cursor != maxID, "paginated excludeOrigin got ids=%v cursor=%d want [m2 m4] maxID=%d", paged, cursor, maxID)
}
func TestLogicalSessionsSyncPreservesLocalRuntimeSessionID(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hostA, err := NewStore(filepath.Join(dir, "a", "hub.db"))
	tbMust(t, err)
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(dir, "b", "hub.db"))
	tbMust(t, err)
	defer hostB.Close()
	s1, err := hostA.EnsureActiveSession("dev", "opencode", "sonnet")
	tbMust(t, err)
	tbMust(t, tbDrop1(hostA.AppendMessage(ChatMessage{ID: "m_s1_1", BotID: "dev", SessionID: s1.ID, Turn: 1, Role: "user", From: "web", Text: "Investigate replication lag", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:00Z"})))
	tbMust(t, tbDrop1(hostA.RecordTurnDetail(s1.ID, TurnRecordUpdate{RuntimeSessionID: "rt_hostA_secret_handle", Harness: "opencode", Model: "sonnet", PromptTitle: "Investigate replication lag", CostUSD: 0.12, TouchAt: "2026-12-01T10:05:00Z", IncrementTurn: true})))
	tbMust(t, tbDrop2(hostA.ArchiveSessionByID(s1.ID, "rotated", "", "Continue checking WAL checkpoints")))
	exportedSessions, nextSessCur, err := hostA.ExportSessionsSince("", 100)
	tbFailIf(t, err != nil || len(exportedSessions) != 1 || nextSessCur == "", "ExportSessionsSince failed: len=%d cur=%q err=%v", len(exportedSessions), nextSessCur, err)
	wireBytes, err := json.Marshal(exportedSessions[0])
	tbMust(t, err)
	tbFailIf(t, strings.Contains(string(wireBytes), "runtimeSessionId") || strings.Contains(string(wireBytes), "rt_hostA_secret_handle"), "runtime_session_id leaked into sync payload: %s", string(wireBytes))
	exportedMsgs, _, err := hostA.ExportMessagesSince(0, 100)
	tbMust(t, err)
	if n, err := hostB.ImportSessions(exportedSessions); err != nil || n != 1 {
		t.Fatalf("ImportSessions(hostB): n=%d err=%v", n, err)
	}
	if n, err := hostB.ImportMessages(exportedMsgs); err != nil || n != 1 {
		t.Fatalf("ImportMessages(hostB): n=%d err=%v", n, err)
	}
	gotB, ok := hostB.GetSessionByID(s1.ID)
	tbLazyF(t, !ok, "expected imported session %q on hostB", func() []any { return []any{s1.ID} })
	tbFailIf(t, gotB.RuntimeSessionID != "", "imported session must have empty runtime_session_id, got %q", gotB.RuntimeSessionID)
	tbFailIf(t, gotB.Title != "Investigate replication lag" || gotB.Status != "rotated" || gotB.HandoffNote != "Continue checking WAL checkpoints" || gotB.TurnCount != 1, "imported session metadata mismatch: %+v", gotB)
	recalled, err := hostB.RecallSession(RecallOptions{BotID: "dev", SessionID: s1.ID})
	tbFailIf(t, err != nil || recalled.TotalCount != 1 || recalled.Session.Title != "Investigate replication lag", "RecallSession failed on imported session: %+v err=%v", recalled, err)
	if _, err := hostB.DB().Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, handoff_note, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
		VALUES ('ses_shared', 'dev', 'rt_hostB_local_claude', 'claude', 'opus', 'active', 'Local title', '', 2, 0.20, '2026-12-01T11:00:00Z', '2026-12-01T11:05:00Z', '')
	`); err != nil {
		t.Fatal(err)
	}
	updated, err := hostB.ImportSessions([]SyncSessionRow{{ID: "ses_shared", BotID: "dev", Title: "Remote newer title", Status: "active", HandoffNote: "Remote note", CreatedAt: "2026-12-01T11:00:00Z", LastActiveAt: "2026-12-01T11:10:00Z", TurnCount: 5, CostUSD: 0.55, Harness: "opencode", Model: "sonnet"}})
	tbFailIf(t, err != nil || updated != 1, "ImportSessions upsert: updated=%d err=%v", updated, err)
	mergedB, ok := hostB.GetSessionByID("ses_shared")
	tbFailNowIf(t, !ok, "ses_shared missing after upsert")
	tbFailIf(t, mergedB.RuntimeSessionID != "rt_hostB_local_claude" || mergedB.Harness != "claude" || mergedB.Model != "opus", "local runtime binding was overwritten by remote session sync: %+v", mergedB)
	tbFailIf(t, mergedB.Title != "Remote newer title" || mergedB.HandoffNote != "Remote note" || mergedB.TurnCount != 5 || mergedB.TotalCostUSD != 0.55, "logical metadata failed to merge on upsert: %+v", mergedB)
	tbMust(t, tbDrop1(hostB.ImportSessions([]SyncSessionRow{{ID: s1.ID, BotID: "dev", Status: "active", CreatedAt: "2026-12-01T10:00:00Z", LastActiveAt: "2026-12-01T12:00:00Z"}})))
	stillArchived, _ := hostB.GetSessionByID(s1.ID)
	tbFailIf(t, stillArchived.Status != "rotated", "archived session reverted to %q", stillArchived.Status)
}
func TestRecallAndHarnessBindingsChronologicalOrderWithImportedHistory(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer st.Close()
	sess, err := st.EnsureActiveSession("dev", "codex", "gpt-5.4")
	tbMust(t, err)
	mT3, err := st.AppendMessage(ChatMessage{ID: "rec_t3", BotID: "dev", SessionID: sess.ID, Turn: 2, Role: "user", From: "web", Text: "needle T3 local", CreatedAt: "2026-12-01T10:00:03Z"})
	tbMust(t, err)
	mT5, err := st.AppendMessage(ChatMessage{ID: "rec_t5", BotID: "dev", SessionID: sess.ID, Turn: 3, Role: "user", From: "web", Text: "needle T5 local current", CreatedAt: "2026-12-01T10:00:05Z"})
	tbMust(t, err)
	seqBeforeImport, err := st.LatestSessionMessageSeq(sess.ID)
	tbMust(t, err)
	tbMust(t, tbDrop1(st.ImportMessages([]SyncMessageRow{{MsgUID: "rec_t1", SessionID: sess.ID, BotID: "dev", Turn: 1, Role: "user", Sender: "web", Text: "needle T1 remote", CreatedAt: "2026-12-01T10:00:01Z"}, {MsgUID: "rec_t2", SessionID: sess.ID, BotID: "dev", Turn: 1, Role: "agent_reply", Sender: "bot:dev", Text: "needle T2 remote", CreatedAt: "2026-12-01T10:00:02Z"}, {MsgUID: "rec_t4", SessionID: sess.ID, BotID: "dev", Turn: 2, Role: "agent_reply", Sender: "bot:dev", Text: "needle T4 remote", CreatedAt: "2026-12-01T10:00:04Z"}})))
	tailRes, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: sess.ID, Tail: 2})
	tbMust(t, err)
	tbGotEq(t, msgIDsOf(tailRes.Messages), "rec_t4,rec_t5", "RecallSession(Tail=2) = %s, want rec_t4,rec_t5")
	pageRes, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: sess.ID, Offset: 0, Limit: 3})
	tbMust(t, err)
	tbGotEq(t, msgIDsOf(pageRes.Messages), "rec_t1,rec_t2,rec_t3", "RecallSession(Offset=0,Limit=3) = %s, want rec_t1,rec_t2,rec_t3")
	qRes, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: sess.ID, Query: "needle", Tail: 10})
	tbMust(t, err)
	tbGotEq(t, msgIDsOf(qRes.Messages), "rec_t1,rec_t2,rec_t3,rec_t4,rec_t5", "RecallSession(Query) = %s, want rec_t1,rec_t2,rec_t3,rec_t4,rec_t5")
	sessions, err := st.ListSessions(SessionListOptions{BotID: "dev", Query: "needle", IncludeActive: true})
	tbFailIf(t, err != nil || len(sessions) != 1 || len(sessions[0].Snippets) != 3, "unexpected ListSessions snippets: %+v err=%v", sessions, err)
	snipIDs := []string{sessions[0].Snippets[0].MessageID, sessions[0].Snippets[1].MessageID, sessions[0].Snippets[2].MessageID}
	tbFailIf(t, strings.Join(snipIDs, ",") != "rec_t3,rec_t4,rec_t5", "sessionSnippets = %v, want [rec_t3 rec_t4 rec_t5]", snipIDs)
	recentBeforeT5 := tbVal(st.RecentSessionContextMessagesBefore(sess.ID, 2, mT5.ID))(t)
	tbGotEq(t, msgIDsOf(recentBeforeT5), "rec_t3,rec_t4", "RecentSessionContextMessagesBefore(2, T5) = %s, want rec_t3,rec_t4")
	recentBeforeT3 := tbVal(st.RecentSessionContextMessagesBefore(sess.ID, 10, mT3.ID))(t)
	for _, m := range recentBeforeT3 {
		tbFailIf(t, m.ID == mT5.ID || m.ID == mT3.ID, "unexpected message %s in RecentSessionContextMessagesBefore(T3): %+v", m.ID, recentBeforeT3)
	}
	tbLazyF(t, len(recentBeforeT3) < 2 || recentBeforeT3[0].ID != "rec_t1" || recentBeforeT3[1].ID != "rec_t2", "expected T1, T2 first in RecentSessionContextMessagesBefore(T3), got %s", func() []any { return []any{msgIDsOf(recentBeforeT3)} })
	afterSeq := tbVal(st.SessionContextMessagesAfterSeq(sess.ID, seqBeforeImport, mT5.ID))(t)
	tbGotEq(t, msgIDsOf(afterSeq), "rec_t1,rec_t2,rec_t4", "SessionContextMessagesAfterSeq = %s, want rec_t1,rec_t2,rec_t4")
}
func TestPortableMetaTombstonesAndReassignBotData(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer st.Close()
	t1 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	tbMust(t, st.RecordBotTombstone("retired", "host-a", t1))
	tbMust(t, st.RecordScheduleTombstone("assistant", "daily", "host-a", t1))
	loaded, err := st.LoadPortableMeta()
	tbMust(t, err)
	tbFailIf(t, !loaded.Bots["retired"].Deleted || loaded.Bots["retired"].UpdatedBy != "host-a", "missing bot tombstone: %+v", loaded.Bots["retired"])
	tbLazyF(t, !loaded.Bots["assistant"].Schedules["daily"].Deleted, "missing schedule tombstone: %+v", func() []any { return []any{loaded.Bots["assistant"]} })
	sess, _ := st.EnsureActiveSession("assistant", "claude", "sonnet")
	_, _ = st.AppendMessage(ChatMessage{ID: "m_move", BotID: "assistant", SessionID: sess.ID, Role: "user", Text: "hello"})
	_ = st.UpsertSyncFile(SyncFileRecord{Path: "workspaces/assistant/AGENTS.md", SHA256: "abc"})
	tbMust(t, st.ReassignBotData("assistant", "assistant-local"))
	msgs, err := st.ListMessages("assistant-local", 10)
	tbFailIf(t, err != nil || len(msgs) != 1 || msgs[0].ID != "m_move", "expected message reassigned to assistant-local, got %+v err=%v", msgs, err)
	if _, ok, _ := st.GetSyncFile("workspaces/assistant/AGENTS.md"); ok {
		t.Fatal("expected stale sync_files record cleared for renamed bot workspace")
	}
}
