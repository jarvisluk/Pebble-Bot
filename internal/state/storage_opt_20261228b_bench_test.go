package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkStorageOpt20261228b_ExportRoutineRunsCompositeCursor(b *testing.B) {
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
		INSERT INTO routine_runs(id, bot_id, routine_id, started_at, finished_at, status)
		VALUES (?, 'alpha', 'r1', ?, ?, 'ok')
	`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const total = 5000
	var cursorTS, cursorID string
	for i := 0; i < total; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i/2) * time.Second))
		id := fmt.Sprintf("rr_%06d", i)
		if i == total-20 {
			cursorTS = ts
			cursorID = id
		}
		if _, err := stmt.Exec(id, ts, ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	cursor := FormatRoutineRunCursor(cursorTS, cursorID)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runs, _, err := st.ExportRoutineRunsSince(cursor, 50)
		if err != nil || len(runs) != 19 {
			b.Fatalf("ExportRoutineRunsSince: len=%d err=%v", len(runs), err)
		}
	}
}

func BenchmarkStorageOpt20261228b_ExportSessionsCompositeCursor(b *testing.B) {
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
		INSERT INTO sessions(id, bot_id, status, created_at, last_active_at, ended_at)
		VALUES (?, 'alpha', 'archived', ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const total = 5000
	var cursorTS, cursorID string
	for i := 0; i < total; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i/2) * time.Second))
		id := fmt.Sprintf("sess_%06d", i)
		if i == total-20 {
			cursorTS = ts
			cursorID = id
		}
		if _, err := stmt.Exec(id, ts, ts, ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	cursor := FormatSessionSyncCursor(cursorTS, cursorID)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, _, err := st.ExportSessionsSince(cursor, 50)
		if err != nil || len(rows) != 19 {
			b.Fatalf("ExportSessionsSince: len=%d err=%v", len(rows), err)
		}
	}
}

func BenchmarkStorageOpt20261228b_RecentContextMessagesBefore(b *testing.B) {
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
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, text, created_at)
		VALUES (?, 's_ctx', 'alpha', ?, ?, 'web', 'hello world context message', ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const total = 5000
	for i := 0; i < total; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if _, err := stmt.Exec(fmt.Sprintf("m_ctx_%06d", i), i/2+1, role, ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	// Anchor near the start so the optimizer's range bound skips thousands of newer rows.
	const anchorUID = "m_ctx_000100"

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := st.RecentContextMessagesBefore("alpha", 20, anchorUID)
		if err != nil || len(got) != 20 {
			b.Fatalf("RecentContextMessagesBefore: len=%d err=%v", len(got), err)
		}
	}
}
