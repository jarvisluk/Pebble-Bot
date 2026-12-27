package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedRipples27e(tb testing.TB, st *Store, total int) {
	tb.Helper()
	tx, err := st.db.Begin()
	if err != nil {
		tb.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO ripples(
			id, bot_id, title, goal, status, workdir, device_id, project_id, workspace_id,
			repo_root, target_branch, target_worktree_path, setup_cmd, coordinator_read_seq,
			max_turns, total_turns, total_cost_usd, stall_timeout_sec, created_at, updated_at, finished_at
		) VALUES (?, ?, ?, '', ?, '', '', '', '', '', '', '', '', 0, 80, 0, 0, 60, ?, ?, '')
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatal(err)
	}
	defer stmt.Close()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	bots := []string{"alpha", "beta", "gamma", "delta"}
	statuses := []string{"active", "done"}
	for i := 0; i < total; i++ {
		// Group timestamps in buckets so rowid tiebreaker matters.
		ts := formatFixedUTC(base.Add(time.Duration(i/4) * time.Minute))
		if _, err := stmt.Exec(
			fmt.Sprintf("rpl_27e_%05d", i),
			bots[i%len(bots)],
			"ripple",
			statuses[i%len(statuses)],
			ts, ts,
		); err != nil {
			_ = tx.Rollback()
			tb.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
}

func seedRoutineErrorAcks27e(tb testing.TB, st *Store, total int) string {
	tb.Helper()
	tx, err := st.db.Begin()
	if err != nil {
		tb.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO routine_error_acks(bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host)
		VALUES (?, ?, ?, '', ?, 'host-a')
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatal(err)
	}
	defer stmt.Close()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var midTS string
	for i := 0; i < total; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i/5) * time.Second))
		if i == total/2 {
			midTS = ts
		}
		if _, err := stmt.Exec(
			fmt.Sprintf("bot_%02d", i%10),
			fmt.Sprintf("rt_%04d", i),
			fmt.Sprintf("run_%04d", i),
			ts,
		); err != nil {
			_ = tx.Rollback()
			tb.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
	return midTS
}

func BenchmarkStorageOpt20261227e_ListRipplesAll(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedRipples27e(b, st, 2000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := st.reader().Query(`SELECT id FROM ripples ORDER BY created_at DESC, rowid DESC LIMIT ?`, 20)
		if err != nil {
			b.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				b.Fatal(err)
			}
			n++
		}
		_ = rows.Close()
		if n != 20 {
			b.Fatalf("got %d rows", n)
		}
	}
}

func BenchmarkStorageOpt20261227e_ListRipplesByBotStatus(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedRipples27e(b, st, 2000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := st.reader().Query(`SELECT id FROM ripples WHERE bot_id = ? AND status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, "alpha", "active", 20)
		if err != nil {
			b.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				b.Fatal(err)
			}
			n++
		}
		_ = rows.Close()
		if n != 20 {
			b.Fatalf("got %d rows", n)
		}
	}
}

func BenchmarkStorageOpt20261227e_ExportRoutineErrorAcksAfter(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	midTS := seedRoutineErrorAcks27e(b, st, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		acks, _, err := st.ExportRoutineErrorAcksSince(midTS, 100)
		if err != nil {
			b.Fatal(err)
		}
		if len(acks) == 0 {
			b.Fatal("expected acks")
		}
	}
}

func BenchmarkStorageOpt20261227e_LatestSessionMessageSeq(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedBenchMessages(b, st, 2000, "alpha")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		seq, err := st.LatestSessionMessageSeq("sess_bench")
		if err != nil || seq == 0 {
			b.Fatalf("LatestSessionMessageSeq = (%d, %v)", seq, err)
		}
	}
}

func TestStorageOpt20261227e_EQPAndCorrectness(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	checkNoTempBTree := func(name, sqlStr string, args ...any) string {
		rows, qErr := st.reader().Query("EXPLAIN QUERY PLAN "+sqlStr, args...)
		if qErr != nil {
			t.Fatalf("EQP %s: %v", name, qErr)
		}
		defer rows.Close()
		var parts []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if sErr := rows.Scan(&id, &parent, &notused, &detail); sErr != nil {
				t.Fatal(sErr)
			}
			parts = append(parts, detail)
		}
		plan := strings.Join(parts, " | ")
		t.Logf("EQP[%s]: %s", name, plan)
		if strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("EQP[%s] unexpectedly uses TEMP B-TREE: %s", name, plan)
		}
		return plan
	}

	p := checkNoTempBTree("ripples_all", `SELECT id FROM ripples ORDER BY created_at DESC, rowid DESC LIMIT ?`, 20)
	if !strings.Contains(p, "idx_ripples_created_asc") {
		t.Fatalf("expected idx_ripples_created_asc, got %s", p)
	}
	p = checkNoTempBTree("ripples_bot", `SELECT id FROM ripples WHERE bot_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, "alpha", 20)
	if !strings.Contains(p, "idx_ripples_bot_created_asc") {
		t.Fatalf("expected idx_ripples_bot_created_asc, got %s", p)
	}
	p = checkNoTempBTree("ripples_status", `SELECT id FROM ripples WHERE status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, "active", 20)
	if !strings.Contains(p, "idx_ripples_status_created_asc") {
		t.Fatalf("expected idx_ripples_status_created_asc, got %s", p)
	}
	p = checkNoTempBTree("ripples_bot_status", `SELECT id FROM ripples WHERE bot_id = ? AND status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, "alpha", "active", 20)
	if !strings.Contains(p, "idx_ripples_bot_status_created_asc") {
		t.Fatalf("expected idx_ripples_bot_status_created_asc, got %s", p)
	}
	p = checkNoTempBTree("routine_error_acks_after", `SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host FROM routine_error_acks WHERE acked_at > ? ORDER BY acked_at ASC, bot_id ASC, routine_id ASC LIMIT ?`, "2026-12-01T00:00:00.000000000Z", 100)
	if !strings.Contains(p, "idx_routine_error_acks_acked_cursor") {
		t.Fatalf("expected idx_routine_error_acks_acked_cursor, got %s", p)
	}
	p = checkNoTempBTree("latest_session_msg_seq", `SELECT COALESCE(MAX(id), 0) FROM messages WHERE session_id = ?`, "sess_bench")
	if !strings.Contains(p, "idx_messages_session_id") {
		t.Fatalf("expected idx_messages_session_id, got %s", p)
	}
}
