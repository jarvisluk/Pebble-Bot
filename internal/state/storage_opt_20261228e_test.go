package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func seedCollabMessagesBenchDB(b *testing.B, total int) *Store {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	tx, err := st.DB().Begin()
	if err != nil {
		st.Close()
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(msg_uid, bot_id, session_id, role, sender, recipient, text, created_at)
		VALUES (?, 'alpha', 'sess_collab', ?, ?, ?, 'hello message body', ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		st.Close()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < total; i++ {
		role, sender, recipient := "user", "human", "bot:alpha"
		if i%10 == 0 {
			role, sender, recipient = "assistant", "bot:alpha", "human"
		}
		if i%200 == 0 {
			role, sender, recipient = "bot_in", "bot:beta", "bot:alpha"
		} else if i%200 == 100 {
			role, sender, recipient = "bot_out", "bot:alpha", "bot:beta"
		} else if i%200 == 50 {
			role, sender, recipient = "bot_in", "bot:gamma", "bot:alpha"
		}
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		if _, err := stmt.Exec(fmt.Sprintf("cm_%06d", i), role, sender, recipient, ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			st.Close()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		st.Close()
		b.Fatal(err)
	}
	return st
}

func BenchmarkStorageOpt20261228e_ListCollabMessages(b *testing.B) {
	st := seedCollabMessagesBenchDB(b, 10000)
	defer st.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msgs, err := st.ListCollabMessages("alpha", "beta", 50)
		if err != nil || len(msgs) != 50 {
			b.Fatalf("ListCollabMessages: len=%d err=%v", len(msgs), err)
		}
	}
}

func TestListCollabMessages_EdgeCasesAndPlan(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	insert := func(uid, botID, role, sender, recipient string, sec int) {
		t.Helper()
		_, err := st.DB().Exec(`
			INSERT INTO messages(msg_uid, bot_id, session_id, role, sender, recipient, text, created_at)
			VALUES (?, ?, 's1', ?, ?, ?, ?, ?)
		`, uid, botID, role, sender, recipient, "text-"+uid, formatFixedUTC(base.Add(time.Duration(sec)*time.Second)))
		if err != nil {
			t.Fatal(err)
		}
	}

	// Matching incoming, outgoing, and self-loop (both sender and recipient == peerTag)
	insert("m1", "alpha", "bot_in", "bot:beta", "bot:alpha", 1)
	insert("m2", "alpha", "bot_out", "bot:alpha", "bot:beta", 2)
	insert("m3", "alpha", "bot_out", "bot:beta", "bot:beta", 3) // must appear once, not duplicated
	// Same timestamp tie-break by id DESC/ASC
	insert("m4", "alpha", "bot_in", "bot:beta", "bot:alpha", 4)
	insert("m5", "alpha", "bot_out", "bot:alpha", "bot:beta", 4)
	// Non-matching noise
	insert("m_user", "alpha", "user", "bot:beta", "bot:alpha", 5)
	insert("m_internal", "alpha", "internal", "bot:beta", "bot:alpha", 6)
	insert("m_other_peer", "alpha", "bot_in", "bot:gamma", "bot:alpha", 7)
	insert("m_other_bot", "gamma", "bot_in", "bot:beta", "bot:gamma", 8)

	all, err := st.ListCollabMessages("alpha", "beta", 20)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := msgIDsOf(all), "m1,m2,m3,m4,m5"; got != want {
		t.Fatalf("ListCollabMessages(20) = %s, want %s", got, want)
	}

	tail, err := st.ListCollabMessages("alpha", "beta", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := msgIDsOf(tail), "m4,m5"; got != want {
		t.Fatalf("ListCollabMessages(2) = %s, want %s", got, want)
	}

	empty, err := st.ListCollabMessages("alpha", "nobody", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected empty slice, got %d items", len(empty))
	}
}
