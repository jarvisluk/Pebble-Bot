package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageOpt20261228c_CompactionBlockRowValueBoundary(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sid := "sess_rv_1"
	tsSame := formatFixedUTC(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	tsLater := formatFixedUTC(time.Date(2026, 12, 10, 12, 0, 1, 0, time.UTC))

	insert := func(uid, role, text, ts string) {
		t.Helper()
		if _, err := st.DB().Exec(`
			INSERT INTO messages(msg_uid, bot_id, session_id, role, text, created_at)
			VALUES (?, 'alpha', ?, ?, ?, ?)
		`, uid, sid, role, text, ts); err != nil {
			t.Fatal(err)
		}
	}
	insert("m_01", "user", "before", tsSame)
	insert("m_02", "assistant", "from", tsSame)
	insert("m_03", "user", "mid", tsSame)
	insert("m_04", "assistant", "to", tsLater)
	insert("m_05", "user", "after", tsLater)

	msgs, err := st.loadCompactionBlockMessagesCold(CompactionBlock{
		SessionID: sid,
		FromMsgID: "m_02",
		ToMsgID:   "m_04",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (m_02..m_04), got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].ID != "m_02" || msgs[1].ID != "m_03" || msgs[2].ID != "m_04" {
		t.Fatalf("unexpected IDs: %s, %s, %s", msgs[0].ID, msgs[1].ID, msgs[2].ID)
	}
}

func TestStorageOpt20261228c_CompactionBlockExplainQueryPlan(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rows, err := st.DB().Query(`
		EXPLAIN QUERY PLAN
		SELECT id FROM messages
		WHERE role NOT IN ('internal', 'context_rotation')
		  AND session_id = ?
		  AND (created_at, id) >= (?, ?)
		  AND (created_at, id) <= (?, ?)
		ORDER BY created_at ASC, id ASC
	`, "sess_1", "2026-12-01T00:00:00Z", 10, "2026-12-01T00:10:00Z", 99)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	plan := strings.Join(details, " | ")
	if !strings.Contains(plan, "idx_messages_session_created") {
		t.Fatalf("expected idx_messages_session_created in plan, got: %s", plan)
	}
}

func BenchmarkStorageOpt20261228c_CompactionBlockRowValueSeek(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(msg_uid, bot_id, session_id, role, text, created_at)
		VALUES (?, 'alpha', 'sess_bench', 'user', 'hello', ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const total = 4000
	var fromID, toID string
	for i := 0; i < total; i++ {
		uid := fmt.Sprintf("m_%05d", i)
		ts := formatFixedUTC(base.Add(time.Duration(i/2) * time.Second))
		if i == 2000 {
			fromID = uid
		}
		if i == 2019 {
			toID = uid
		}
		if _, err := stmt.Exec(uid, ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	block := CompactionBlock{
		SessionID: "sess_bench",
		FromMsgID: fromID,
		ToMsgID:   toID,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msgs, err := st.loadCompactionBlockMessagesCold(block)
		if err != nil || len(msgs) != 20 {
			b.Fatalf("loadCompactionBlockMessagesCold: len=%d err=%v", len(msgs), err)
		}
	}
}
