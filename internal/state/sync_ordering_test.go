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
	if err != nil {
		t.Fatal(err)
	}
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(dir, "hostB", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostB.Close()

	if _, err := hostB.AppendMessage(ChatMessage{
		ID:         "m_t3_local",
		BotID:      "dev",
		Role:       "user",
		From:       "user",
		Text:       "local T3",
		OriginHost: "host-b",
		CreatedAt:  "2026-12-01T10:00:01Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := hostB.AppendMessage(ChatMessage{
		ID:         "m_t5_local",
		BotID:      "dev",
		Role:       "assistant",
		From:       "bot:dev",
		Text:       "local T5",
		OriginHost: "host-b",
		CreatedAt:  "2026-12-01T10:00:03Z",
	}); err != nil {
		t.Fatal(err)
	}

	_, cursorBeforeImport, err := hostB.ExportMessagesSince(0, 100)
	if err != nil || cursorBeforeImport <= 0 {
		t.Fatalf("ExportMessagesSince before import: cursor=%d err=%v", cursorBeforeImport, err)
	}

	for _, m := range []ChatMessage{
		{
			ID:         "m_t1_remote",
			BotID:      "dev",
			Role:       "user",
			From:       "user",
			Text:       "remote T1",
			OriginHost: "host-a",
			CreatedAt:  "2026-12-01T10:00:00Z",
		},
		{
			ID:         "m_t2_remote",
			BotID:      "dev",
			Role:       "assistant",
			From:       "bot:dev",
			Text:       "remote T2",
			OriginHost: "host-a",
			CreatedAt:  "2026-12-01T10:00:00.1Z",
		},
		{
			ID:         "m_t4_remote",
			BotID:      "dev",
			Role:       "user",
			From:       "user",
			Text:       "remote T4",
			OriginHost: "host-a",
			CreatedAt:  "2026-12-01T10:00:02Z",
		},
	} {
		if _, err := hostA.AppendMessage(m); err != nil {
			t.Fatal(err)
		}
	}

	exportedFromA, _, err := hostA.ExportMessagesSince(0, 100)
	if err != nil || len(exportedFromA) != 3 {
		t.Fatalf("ExportMessagesSince(hostA): len=%d err=%v", len(exportedFromA), err)
	}
	ins, err := hostB.ImportMessages(exportedFromA)
	if err != nil || ins != 3 {
		t.Fatalf("ImportMessages(hostB): ins=%d err=%v", ins, err)
	}

	var idT5, idT1 int64
	if err := hostB.DB().QueryRow(`SELECT id FROM messages WHERE msg_uid = 'm_t5_local'`).Scan(&idT5); err != nil {
		t.Fatal(err)
	}
	if err := hostB.DB().QueryRow(`SELECT id FROM messages WHERE msg_uid = 'm_t1_remote'`).Scan(&idT1); err != nil {
		t.Fatal(err)
	}
	if idT1 <= idT5 {
		t.Fatalf("expected imported older message to have larger local id (idT1=%d, idT5=%d)", idT1, idT5)
	}

	listedAll, err := hostB.ListMessages("dev", 20)
	if err != nil {
		t.Fatal(err)
	}
	wantAll := "m_t1_remote,m_t2_remote,m_t3_local,m_t4_remote,m_t5_local"
	if got := msgIDsOf(listedAll); got != wantAll {
		t.Fatalf("ListMessages(20) = %s, want %s", got, wantAll)
	}
	for _, m := range listedAll {
		if len(m.CreatedAt) != len(FixedWidthUTCFormat) {
			t.Fatalf("expected fixed-width UTC CreatedAt on %s, got %q", m.ID, m.CreatedAt)
		}
	}

	listedTail, err := hostB.ListMessages("dev", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(listedTail); got != "m_t4_remote,m_t5_local" {
		t.Fatalf("ListMessages(2) = %s, want m_t4_remote,m_t5_local", got)
	}

	ctxTail, err := hostB.RecentContextMessages("dev", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(ctxTail); got != "m_t4_remote,m_t5_local" {
		t.Fatalf("RecentContextMessages(2) = %s, want m_t4_remote,m_t5_local", got)
	}

	beforeT5, err := hostB.RecentContextMessagesBefore("dev", 10, "m_t5_local")
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(beforeT5); got != "m_t1_remote,m_t2_remote,m_t3_local,m_t4_remote" {
		t.Fatalf("RecentContextMessagesBefore(m_t5_local) = %s, want m_t1_remote,m_t2_remote,m_t3_local,m_t4_remote", got)
	}

	beforeT4Limited, err := hostB.RecentContextMessagesBefore("dev", 2, "m_t4_remote")
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(beforeT4Limited); got != "m_t2_remote,m_t3_local" {
		t.Fatalf("RecentContextMessagesBefore(2, m_t4_remote) = %s, want m_t2_remote,m_t3_local", got)
	}

	beforeT3, err := hostB.RecentContextMessagesBefore("dev", 10, "m_t3_local")
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(beforeT3); got != "m_t1_remote,m_t2_remote" {
		t.Fatalf("RecentContextMessagesBefore(m_t3_local) = %s, want m_t1_remote,m_t2_remote", got)
	}

	handoffAll, err := hostB.RecentMessagesForHandoff("dev", 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := syncMsgIDsOf(handoffAll); got != wantAll {
		t.Fatalf("RecentMessagesForHandoff(10) = %s, want %s", got, wantAll)
	}

	handoffTail, err := hostB.RecentMessagesForHandoff("dev", 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := syncMsgIDsOf(handoffTail); got != "m_t3_local,m_t4_remote,m_t5_local" {
		t.Fatalf("RecentMessagesForHandoff(3) = %s, want m_t3_local,m_t4_remote,m_t5_local", got)
	}

	deltaFromB, nextCursor, err := hostB.ExportMessagesSince(cursorBeforeImport, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := syncMsgIDsOf(deltaFromB); got != "m_t1_remote,m_t2_remote,m_t4_remote" {
		t.Fatalf("ExportMessagesSince(cursorBeforeImport) = %s, want m_t1_remote,m_t2_remote,m_t4_remote", got)
	}
	if nextCursor <= cursorBeforeImport {
		t.Fatalf("expected export cursor to advance: prev=%d next=%d", cursorBeforeImport, nextCursor)
	}
	for i := 1; i < len(deltaFromB); i++ {
		if deltaFromB[i].RowID <= deltaFromB[i-1].RowID {
			t.Fatalf("ExportMessagesSince not strictly ordered by local id ASC: %+v", deltaFromB)
		}
	}
}

func TestCrossHostImportedCollabMessagesChronologicalOrdering(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.AppendMessage(ChatMessage{
		ID:        "c_t3",
		BotID:     "dev",
		Role:      "bot_out",
		From:      "bot:dev",
		To:        "bot:ops",
		Text:      "local ping T3",
		CreatedAt: "2026-12-01T10:00:03Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendMessage(ChatMessage{
		ID:        "c_t5",
		BotID:     "dev",
		Role:      "bot_in",
		From:      "bot:ops",
		To:        "bot:dev",
		Text:      "local pong T5",
		CreatedAt: "2026-12-01T10:00:05Z",
	}); err != nil {
		t.Fatal(err)
	}

	ins, err := st.ImportMessages([]SyncMessageRow{
		{
			MsgUID:    "c_t1",
			BotID:     "dev",
			Role:      "bot_out",
			Sender:    "bot:dev",
			Recipient: "bot:ops",
			Text:      "remote ping T1",
			CreatedAt: "2026-12-01T10:00:01Z",
		},
		{
			MsgUID:    "c_t2",
			BotID:     "dev",
			Role:      "bot_in",
			Sender:    "bot:ops",
			Recipient: "bot:dev",
			Text:      "remote pong T2",
			CreatedAt: "2026-12-01T10:00:01.25Z",
		},
		{
			MsgUID:    "c_t4",
			BotID:     "dev",
			Role:      "bot_out",
			Sender:    "bot:dev",
			Recipient: "bot:ops",
			Text:      "remote follow-up T4",
			CreatedAt: "2026-12-01T10:00:04Z",
		},
	})
	if err != nil || ins != 3 {
		t.Fatalf("ImportMessages collab: ins=%d err=%v", ins, err)
	}

	all, err := st.ListCollabMessages("dev", "ops", 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(all); got != "c_t1,c_t2,c_t3,c_t4,c_t5" {
		t.Fatalf("ListCollabMessages(20) = %s, want c_t1,c_t2,c_t3,c_t4,c_t5", got)
	}

	tail, err := st.ListCollabMessages("dev", "ops", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(tail); got != "c_t4,c_t5" {
		t.Fatalf("ListCollabMessages(2) = %s, want c_t4,c_t5", got)
	}
}

func TestSubSecondAndLegacyMixedFormatTimestampOrdering(t *testing.T) {
	t.Parallel()
	t.Run("normalized_write_and_import", func(t *testing.T) {
		t.Parallel()
		st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		if _, err := st.AppendMessage(ChatMessage{
			ID:        "s_200ms",
			BotID:     "dev",
			Role:      "user",
			From:      "user",
			Text:      "searchtoken 200ms",
			CreatedAt: "2026-01-01T00:00:00.2Z",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AppendMessage(ChatMessage{
			ID:        "s_100ms_a",
			BotID:     "dev",
			Role:      "assistant",
			From:      "bot:dev",
			Text:      "searchtoken 100ms first",
			CreatedAt: "2026-01-01T00:00:00.1Z",
		}); err != nil {
			t.Fatal(err)
		}

		ins, err := st.ImportMessages([]SyncMessageRow{
			{
				MsgUID:    "s_0ns",
				BotID:     "dev",
				Role:      "user",
				Sender:    "user",
				Text:      "searchtoken exact zero second",
				CreatedAt: "2026-01-01T00:00:00Z",
			},
			{
				MsgUID:    "s_1ns_tz",
				BotID:     "dev",
				Role:      "assistant",
				Sender:    "bot:dev",
				Text:      "searchtoken 1ns plus 8h",
				CreatedAt: "2026-01-01T08:00:00.000000001+08:00",
			},
			{
				MsgUID:    "s_50ms",
				BotID:     "dev",
				Role:      "user",
				Sender:    "user",
				Text:      "searchtoken 50ms",
				CreatedAt: "2026-01-01T00:00:00.05Z",
			},
			{
				MsgUID:    "s_100ms_b",
				BotID:     "dev",
				Role:      "assistant",
				Sender:    "bot:dev",
				Text:      "searchtoken 100ms second tie",
				CreatedAt: "2026-01-01T00:00:00.100000000Z",
			},
		})
		if err != nil || ins != 4 {
			t.Fatalf("ImportMessages: ins=%d err=%v", ins, err)
		}

		want := "s_0ns,s_1ns_tz,s_50ms,s_100ms_a,s_100ms_b,s_200ms"
		listed, err := st.ListMessages("dev", 20)
		if err != nil {
			t.Fatal(err)
		}
		if got := msgIDsOf(listed); got != want {
			t.Fatalf("ListMessages = %s, want %s", got, want)
		}

		beforeTieB, err := st.RecentContextMessagesBefore("dev", 20, "s_100ms_b")
		if err != nil {
			t.Fatal(err)
		}
		if got := msgIDsOf(beforeTieB); got != "s_0ns,s_1ns_tz,s_50ms,s_100ms_a" {
			t.Fatalf("RecentContextMessagesBefore(s_100ms_b) = %s, want s_0ns,s_1ns_tz,s_50ms,s_100ms_a", got)
		}

		beforeTieA, err := st.RecentContextMessagesBefore("dev", 20, "s_100ms_a")
		if err != nil {
			t.Fatal(err)
		}
		if got := msgIDsOf(beforeTieA); got != "s_0ns,s_1ns_tz,s_50ms" {
			t.Fatalf("RecentContextMessagesBefore(s_100ms_a) = %s, want s_0ns,s_1ns_tz,s_50ms", got)
		}

		handoff, err := st.RecentMessagesForHandoff("dev", 20)
		if err != nil {
			t.Fatal(err)
		}
		if got := syncMsgIDsOf(handoff); got != want {
			t.Fatalf("RecentMessagesForHandoff = %s, want %s", got, want)
		}

		hist, err := st.SearchHistory(HistorySearchOptions{Query: "searchtoken", BotID: "dev", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if hist.Total != 6 || hist.Hits[0].MessageID != "s_200ms" || hist.Hits[5].MessageID != "s_0ns" {
			t.Fatalf("unexpected SearchHistory order: %+v", hist.Hits)
		}
	})

	t.Run("legacy_unnormalized_sqlite_rows", func(t *testing.T) {
		t.Parallel()
		st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		rawRows := []struct {
			uid       string
			role      string
			sender    string
			recipient string
			text      string
			ts        string
		}{
			{"leg_200ms", "user", "user", "", "t=200ms", "2026-01-01T00:00:00.2Z"},
			{"leg_100ms", "assistant", "bot:dev", "", "t=100ms", "2026-01-01T00:00:00.1Z"},
			{"leg_0s", "user", "user", "", "t=0s", "2026-01-01T00:00:00Z"},
			{"leg_50ms", "assistant", "bot:dev", "", "t=50ms", "2026-01-01T00:00:00.05Z"},
			{"leg_10ms_tz", "user", "user", "", "t=10ms+08", "2026-01-01T08:00:00.010+08:00"},
		}
		for _, r := range rawRows {
			if _, err := st.DB().Exec(`
				INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, created_at)
				VALUES (?, '', 'dev', 1, ?, ?, ?, ?, ?)
			`, r.uid, r.role, r.sender, r.recipient, r.text, r.ts); err != nil {
				t.Fatal(err)
			}
		}

		want := "leg_0s,leg_10ms_tz,leg_50ms,leg_100ms,leg_200ms"
		listed, err := st.ListMessages("dev", 10)
		if err != nil {
			t.Fatal(err)
		}
		if got := msgIDsOf(listed); got != want {
			t.Fatalf("legacy ListMessages = %s, want %s", got, want)
		}

		listedTop1, err := st.ListMessages("dev", 1)
		if err != nil {
			t.Fatal(err)
		}
		if got := msgIDsOf(listedTop1); got != "leg_200ms" {
			t.Fatalf("legacy ListMessages(1) = %s, want leg_200ms", got)
		}

		before100, err := st.RecentContextMessagesBefore("dev", 10, "leg_100ms")
		if err != nil {
			t.Fatal(err)
		}
		if got := msgIDsOf(before100); got != "leg_0s,leg_10ms_tz,leg_50ms" {
			t.Fatalf("legacy RecentContextMessagesBefore(leg_100ms) = %s, want leg_0s,leg_10ms_tz,leg_50ms", got)
		}

		handoff, err := st.RecentMessagesForHandoff("dev", 10)
		if err != nil {
			t.Fatal(err)
		}
		if got := syncMsgIDsOf(handoff); got != want {
			t.Fatalf("legacy RecentMessagesForHandoff = %s, want %s", got, want)
		}

		exported, _, err := st.ExportMessagesSince(0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(exported) != 5 {
			t.Fatalf("expected 5 exported rows, got %d", len(exported))
		}
		for _, r := range exported {
			if len(r.CreatedAt) != len(FixedWidthUTCFormat) {
				t.Fatalf("expected ExportMessagesSince to normalize %s timestamp, got %q", r.MsgUID, r.CreatedAt)
			}
		}
	})
}
