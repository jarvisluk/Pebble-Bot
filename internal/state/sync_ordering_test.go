package state

import (
	"path/filepath"
	"strings"
	"testing"
)

func msgIDsOf(msgs []ChatMessage) string {
	ids := make([]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	return strings.Join(ids, ",")
}
func syncMsgIDsOf(rows []SyncMessageRow) string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.MsgUID
	}
	return strings.Join(ids, ",")
}
func TestCrossHostImportedMessagesChronologicalOrdering(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hostA, err := NewStore(filepath.Join(dir, "hostA", "sessions.json"))
	tbMust(t, err)
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(dir, "hostB", "sessions.json"))
	tbMust(t, err)
	defer hostB.Close()
	tbMust(t, tbDrop1(hostB.AppendMessage(ChatMessage{ID: "m_t3_local", BotID: "dev", Role: "user", From: "user", Text: "local T3", OriginHost: "host-b", CreatedAt: "2026-12-01T10:00:01Z"})))
	tbMust(t, tbDrop1(hostB.AppendMessage(ChatMessage{ID: "m_t5_local", BotID: "dev", Role: "assistant", From: "bot:dev", Text: "local T5", OriginHost: "host-b", CreatedAt: "2026-12-01T10:00:03Z"})))
	_, cursorBeforeImport, err := hostB.ExportMessagesSince(0, 100)
	tbFailIf(t, err != nil || cursorBeforeImport <= 0, "ExportMessagesSince before import: cursor=%d err=%v", cursorBeforeImport, err)
	for _, m := range []ChatMessage{{ID: "m_t1_remote", BotID: "dev", Role: "user", From: "user", Text: "remote T1", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:00Z"}, {ID: "m_t2_remote", BotID: "dev", Role: "assistant", From: "bot:dev", Text: "remote T2", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:00.1Z"}, {ID: "m_t4_remote", BotID: "dev", Role: "user", From: "user", Text: "remote T4", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:02Z"}} {
		tbMust(t, tbDrop1(hostA.AppendMessage(m)))
	}
	exportedFromA, _, err := hostA.ExportMessagesSince(0, 100)
	tbFailIf(t, err != nil || len(exportedFromA) != 3, "ExportMessagesSince(hostA): len=%d err=%v", len(exportedFromA), err)
	ins, err := hostB.ImportMessages(exportedFromA)
	tbFailIf(t, err != nil || ins != 3, "ImportMessages(hostB): ins=%d err=%v", ins, err)
	var idT5, idT1 int64
	tbMust(t, hostB.DB().QueryRow(`SELECT id FROM messages WHERE msg_uid = 'm_t5_local'`).Scan(&idT5))
	tbMust(t, hostB.DB().QueryRow(`SELECT id FROM messages WHERE msg_uid = 'm_t1_remote'`).Scan(&idT1))
	tbFailIf(t, idT1 <= idT5, "expected imported older message to have larger local id (idT1=%d, idT5=%d)", idT1, idT5)
	listedAll, err := hostB.ListMessages("dev", 20)
	tbMust(t, err)
	wantAll := "m_t1_remote,m_t2_remote,m_t3_local,m_t4_remote,m_t5_local"
	if got := msgIDsOf(listedAll); got != wantAll {
		t.Fatalf("ListMessages(20) = %s, want %s", got, wantAll)
	}
	for _, m := range listedAll {
		tbLazyF(t, len(m.CreatedAt) != len(FixedWidthUTCFormat), "expected fixed-width UTC CreatedAt on %s, got %q", func() []any { return []any{m.ID, m.CreatedAt} })
	}
	listedTail, err := hostB.ListMessages("dev", 2)
	tbMust(t, err)
	tbGotEq(t, msgIDsOf(listedTail), "m_t4_remote,m_t5_local", "ListMessages(2) = %s, want m_t4_remote,m_t5_local")
	ctxTail, err := hostB.RecentContextMessages("dev", 2)
	tbMust(t, err)
	tbGotEq(t, msgIDsOf(ctxTail), "m_t4_remote,m_t5_local", "RecentContextMessages(2) = %s, want m_t4_remote,m_t5_local")
	beforeT5, err := hostB.RecentContextMessagesBefore("dev", 10, "m_t5_local")
	tbMust(t, err)
	tbGotEq(t, msgIDsOf(beforeT5), "m_t1_remote,m_t2_remote,m_t3_local,m_t4_remote", "RecentContextMessagesBefore(m_t5_local) = %s, want m_t1_remote,m_t2_remote,m_t3_local,m_t4_remote")
	beforeT4Limited := tbVal(hostB.RecentContextMessagesBefore("dev", 2, "m_t4_remote"))(t)
	tbGotEq(t, msgIDsOf(beforeT4Limited), "m_t2_remote,m_t3_local", "RecentContextMessagesBefore(2, m_t4_remote) = %s, want m_t2_remote,m_t3_local")
	beforeT3 := tbVal(hostB.RecentContextMessagesBefore("dev", 10, "m_t3_local"))(t)
	tbGotEq(t, msgIDsOf(beforeT3), "m_t1_remote,m_t2_remote", "RecentContextMessagesBefore(m_t3_local) = %s, want m_t1_remote,m_t2_remote")
	handoffAll := tbVal(hostB.RecentMessagesForHandoff("dev", 10))(t)
	if got := syncMsgIDsOf(handoffAll); got != wantAll {
		t.Fatalf("RecentMessagesForHandoff(10) = %s, want %s", got, wantAll)
	}
	handoffTail := tbVal(hostB.RecentMessagesForHandoff("dev", 3))(t)
	tbGotEq(t, syncMsgIDsOf(handoffTail), "m_t3_local,m_t4_remote,m_t5_local", "RecentMessagesForHandoff(3) = %s, want m_t3_local,m_t4_remote,m_t5_local")
	deltaFromB, nextCursor := tbVal2(hostB.ExportMessagesSince(cursorBeforeImport, 100))(t)
	tbGotEq(t, syncMsgIDsOf(deltaFromB), "m_t1_remote,m_t2_remote,m_t4_remote", "ExportMessagesSince(cursorBeforeImport) = %s, want m_t1_remote,m_t2_remote,m_t4_remote")
	tbFailIf(t, nextCursor <= cursorBeforeImport, "expected export cursor to advance: prev=%d next=%d", cursorBeforeImport, nextCursor)
	for i := 1; i < len(deltaFromB); i++ {
		tbFailIf(t, deltaFromB[i].RowID <= deltaFromB[i-1].RowID, "ExportMessagesSince not strictly ordered by local id ASC: %+v", deltaFromB)
	}
}
func TestCrossHostImportedCollabMessagesChronologicalOrdering(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	tbMust(t, err)
	defer st.Close()
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{ID: "c_t3", BotID: "dev", Role: "bot_out", From: "bot:dev", To: "bot:ops", Text: "local ping T3", CreatedAt: "2026-12-01T10:00:03Z"})))
	tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{ID: "c_t5", BotID: "dev", Role: "bot_in", From: "bot:ops", To: "bot:dev", Text: "local pong T5", CreatedAt: "2026-12-01T10:00:05Z"})))
	ins, err := st.ImportMessages([]SyncMessageRow{{MsgUID: "c_t1", BotID: "dev", Role: "bot_out", Sender: "bot:dev", Recipient: "bot:ops", Text: "remote ping T1", CreatedAt: "2026-12-01T10:00:01Z"}, {MsgUID: "c_t2", BotID: "dev", Role: "bot_in", Sender: "bot:ops", Recipient: "bot:dev", Text: "remote pong T2", CreatedAt: "2026-12-01T10:00:01.25Z"}, {MsgUID: "c_t4", BotID: "dev", Role: "bot_out", Sender: "bot:dev", Recipient: "bot:ops", Text: "remote follow-up T4", CreatedAt: "2026-12-01T10:00:04Z"}})
	tbFailIf(t, err != nil || ins != 3, "ImportMessages collab: ins=%d err=%v", ins, err)
	all := tbVal(st.ListCollabMessages("dev", "ops", 20))(t)
	tbGotEq(t, msgIDsOf(all), "c_t1,c_t2,c_t3,c_t4,c_t5", "ListCollabMessages(20) = %s, want c_t1,c_t2,c_t3,c_t4,c_t5")
	tail := tbVal(st.ListCollabMessages("dev", "ops", 2))(t)
	tbGotEq(t, msgIDsOf(tail), "c_t4,c_t5", "ListCollabMessages(2) = %s, want c_t4,c_t5")
}
func TestSubSecondAndLegacyMixedFormatTimestampOrdering(t *testing.T) {
	t.Parallel()
	t.Run("normalized_write_and_import", func(t *testing.T) {
		t.Parallel()
		st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
		tbMust(t, err)
		defer st.Close()
		tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{ID: "s_200ms", BotID: "dev", Role: "user", From: "user", Text: "searchtoken 200ms", CreatedAt: "2026-01-01T00:00:00.2Z"})))
		tbMust(t, tbDrop1(st.AppendMessage(ChatMessage{ID: "s_100ms_a", BotID: "dev", Role: "assistant", From: "bot:dev", Text: "searchtoken 100ms first", CreatedAt: "2026-01-01T00:00:00.1Z"})))
		ins, err := st.ImportMessages([]SyncMessageRow{{MsgUID: "s_0ns", BotID: "dev", Role: "user", Sender: "user", Text: "searchtoken exact zero second", CreatedAt: "2026-01-01T00:00:00Z"}, {MsgUID: "s_1ns_tz", BotID: "dev", Role: "assistant", Sender: "bot:dev", Text: "searchtoken 1ns plus 8h", CreatedAt: "2026-01-01T08:00:00.000000001+08:00"}, {MsgUID: "s_50ms", BotID: "dev", Role: "user", Sender: "user", Text: "searchtoken 50ms", CreatedAt: "2026-01-01T00:00:00.05Z"}, {MsgUID: "s_100ms_b", BotID: "dev", Role: "assistant", Sender: "bot:dev", Text: "searchtoken 100ms second tie", CreatedAt: "2026-01-01T00:00:00.100000000Z"}})
		tbFailIf(t, err != nil || ins != 4, "ImportMessages: ins=%d err=%v", ins, err)
		want, listed := "s_0ns,s_1ns_tz,s_50ms,s_100ms_a,s_100ms_b,s_200ms", tbVal(st.ListMessages("dev", 20))(t)
		if got := msgIDsOf(listed); got != want {
			t.Fatalf("ListMessages = %s, want %s", got, want)
		}
		beforeTieB := tbVal(st.RecentContextMessagesBefore("dev", 20, "s_100ms_b"))(t)
		tbGotEq(t, msgIDsOf(beforeTieB), "s_0ns,s_1ns_tz,s_50ms,s_100ms_a", "RecentContextMessagesBefore(s_100ms_b) = %s, want s_0ns,s_1ns_tz,s_50ms,s_100ms_a")
		beforeTieA := tbVal(st.RecentContextMessagesBefore("dev", 20, "s_100ms_a"))(t)
		tbGotEq(t, msgIDsOf(beforeTieA), "s_0ns,s_1ns_tz,s_50ms", "RecentContextMessagesBefore(s_100ms_a) = %s, want s_0ns,s_1ns_tz,s_50ms")
		handoff := tbVal(st.RecentMessagesForHandoff("dev", 20))(t)
		if got := syncMsgIDsOf(handoff); got != want {
			t.Fatalf("RecentMessagesForHandoff = %s, want %s", got, want)
		}
		hist := tbVal(st.SearchHistory(HistorySearchOptions{Query: "searchtoken", BotID: "dev", Limit: 10}))(t)
		tbFailIf(t, hist.Total != 6 || hist.Hits[0].MessageID != "s_200ms" || hist.Hits[5].MessageID != "s_0ns", "unexpected SearchHistory order: %+v", hist.Hits)
	})
	t.Run("legacy_unnormalized_sqlite_rows", func(t *testing.T) {
		t.Parallel()
		st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
		tbMust(t, err)
		defer st.Close()
		rawRows := []struct {
			uid, role, sender, recipient, text, ts string
		}{{"leg_200ms", "user", "user", "", "t=200ms", "2026-01-01T00:00:00.2Z"}, {"leg_100ms", "assistant", "bot:dev", "", "t=100ms", "2026-01-01T00:00:00.1Z"}, {"leg_0s", "user", "user", "", "t=0s", "2026-01-01T00:00:00Z"}, {"leg_50ms", "assistant", "bot:dev", "", "t=50ms", "2026-01-01T00:00:00.05Z"}, {"leg_10ms_tz", "user", "user", "", "t=10ms+08", "2026-01-01T08:00:00.010+08:00"}}
		for _, r := range rawRows {
			if _, err := st.DB().Exec(`
				INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, created_at)
				VALUES (?, '', 'dev', 1, ?, ?, ?, ?, ?)
			`, r.uid, r.role, r.sender, r.recipient, r.text, r.ts); err != nil {
				t.Fatal(err)
			}
		}
		want, listed := "leg_0s,leg_10ms_tz,leg_50ms,leg_100ms,leg_200ms", tbVal(st.ListMessages("dev", 10))(t)
		if got := msgIDsOf(listed); got != want {
			t.Fatalf("legacy ListMessages = %s, want %s", got, want)
		}
		listedTop1 := tbVal(st.ListMessages("dev", 1))(t)
		tbGotEq(t, msgIDsOf(listedTop1), "leg_200ms", "legacy ListMessages(1) = %s, want leg_200ms")
		before100 := tbVal(st.RecentContextMessagesBefore("dev", 10, "leg_100ms"))(t)
		tbGotEq(t, msgIDsOf(before100), "leg_0s,leg_10ms_tz,leg_50ms", "legacy RecentContextMessagesBefore(leg_100ms) = %s, want leg_0s,leg_10ms_tz,leg_50ms")
		handoff := tbVal(st.RecentMessagesForHandoff("dev", 10))(t)
		if got := syncMsgIDsOf(handoff); got != want {
			t.Fatalf("legacy RecentMessagesForHandoff = %s, want %s", got, want)
		}
		exported, _ := tbVal2(st.ExportMessagesSince(0, 10))(t)
		tbFailIf(t, len(exported) != 5, "expected 5 exported rows, got %d", len(exported))
		for _, r := range exported {
			tbLazyF(t, len(r.CreatedAt) != len(FixedWidthUTCFormat), "expected ExportMessagesSince to normalize %s timestamp, got %q", func() []any { return []any{r.MsgUID, r.CreatedAt} })
		}
	})
}
