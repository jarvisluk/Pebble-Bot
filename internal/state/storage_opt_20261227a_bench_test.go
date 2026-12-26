package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageOpt20261227a_QueryPlans(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	explain := func(name, q string, args ...any) string {
		t.Helper()
		rows, err := st.reader().Query("EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatalf("EXPLAIN %s: %v", name, err)
		}
		defer rows.Close()
		var parts []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			parts = append(parts, detail)
		}
		plan := strings.Join(parts, " | ")
		t.Logf("EQP[%s]: %s", name, plan)
		return plan
	}

	pArch := explain("LatestArchivedSession", `SELECT id FROM sessions WHERE bot_id = ? AND status != 'active' ORDER BY CASE WHEN ended_at != '' THEN ended_at ELSE last_active_at END DESC, id DESC LIMIT 1`, "b1")
	pTasksAll := explain("ListBotTasks_All", `SELECT id FROM bot_tasks ORDER BY created_at DESC, rowid DESC LIMIT ?`, 50)
	pTasksBot := explain("ListBotTasks_Bot", `SELECT id FROM bot_tasks WHERE bot_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, "b1", 50)
	pTasksBotSt := explain("ListBotTasks_BotStatus", `SELECT id FROM bot_tasks WHERE bot_id = ? AND status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, "b1", "completed", 50)
	pTasksSt := explain("ListBotTasks_Status", `SELECT id FROM bot_tasks WHERE status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, "completed", 50)
	pAtt := explain("ListBotAttachments_Session", `SELECT id FROM attachments WHERE bot_id = ? AND session_id = ? AND status = ? ORDER BY created_at DESC LIMIT ?`, "b1", "s1", "committed", 50)
	pObsAll := explain("CacheObsGroupByHarness_All", `SELECT LOWER(harness), COUNT(*), COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0) FROM cache_window_observations WHERE source = 'passive' AND created_at >= ? GROUP BY LOWER(harness)`, "2026-12-01")
	pObsBot := explain("CacheObsGroupByHarness_Bot", `SELECT LOWER(harness), COUNT(*), COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0) FROM cache_window_observations WHERE source = 'passive' AND created_at >= ? AND bot_id = ? GROUP BY LOWER(harness)`, "2026-12-01", "b1")

	for _, check := range []struct {
		name string
		plan string
		want string
	}{
		{"LatestArchivedSession", pArch, "idx_sessions_bot_archived_ended"},
		{"ListBotTasks_All", pTasksAll, "idx_bot_tasks_created_asc"},
		{"ListBotTasks_Bot", pTasksBot, "idx_bot_tasks_bot_created_asc"},
		{"ListBotTasks_BotStatus", pTasksBotSt, "idx_bot_tasks_bot_status_created_asc"},
		{"ListBotTasks_Status", pTasksSt, "idx_bot_tasks_status_created_asc"},
		{"ListBotAttachments_Session", pAtt, "idx_attachments_bot_session_status"},
		{"CacheObsGroupByHarness_All", pObsAll, "COVERING INDEX idx_cache_window_obs_source_created_cover"},
		{"CacheObsGroupByHarness_Bot", pObsBot, "COVERING INDEX idx_cache_window_obs_source_bot_created_cover"},
	} {
		if !strings.Contains(check.plan, check.want) {
			t.Errorf("%s: want %q in plan, got %s", check.name, check.want, check.plan)
		}
		if strings.Contains(strings.ToUpper(check.plan), "USE TEMP B-TREE FOR ORDER BY") || strings.Contains(strings.ToUpper(check.plan), "USE TEMP B-TREE FOR LAST TERM OF ORDER BY") {
			t.Errorf("%s: unexpected TEMP B-TREE ORDER BY in plan: %s", check.name, check.plan)
		}
	}
}

func seedStorageOpt20261227a(tb testing.TB, st *Store) {
	tb.Helper()
	tx, err := st.DB().Begin()
	if err != nil {
		tb.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// 2,000 archived sessions for bench_bot
	sessStmt, err := tx.Prepare(`INSERT INTO sessions(id, bot_id, status, created_at, last_active_at, ended_at) VALUES (?, ?, 'archived', ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Minute))
		ended := ts
		if i%5 == 0 {
			ended = ""
		}
		if _, err := sessStmt.Exec(fmt.Sprintf("sess_%05d", i), "bench_bot", ts, ts, ended); err != nil {
			_ = tx.Rollback()
			tb.Fatal(err)
		}
	}
	_ = sessStmt.Close()

	// 3,000 bot_tasks
	taskStmt, err := tx.Prepare(`INSERT INTO bot_tasks(id, bot_id, title, status, created_at, started_at, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatal(err)
	}
	for i := 0; i < 3000; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		status := "completed"
		if i%10 == 0 {
			status = "running"
		}
		bot := "bench_bot"
		if i%3 == 0 {
			bot = "other_bot"
		}
		if _, err := taskStmt.Exec(fmt.Sprintf("task_%05d", i), bot, "bench task", status, ts, ts, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatal(err)
		}
	}
	_ = taskStmt.Close()

	// 2,000 attachments in the same bot/session, mostly staged/deleted so status filter matters
	attStmt, err := tx.Prepare(`INSERT INTO attachments(id, bot_id, session_id, filename, status, created_at, updated_at) VALUES (?, 'bench_bot', 'sess_att', ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		status := "deleted"
		if i%20 == 0 {
			status = "committed"
		}
		if _, err := attStmt.Exec(fmt.Sprintf("att_%05d", i), "file.txt", status, ts, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatal(err)
		}
	}
	_ = attStmt.Close()

	// 15,000 cache_window_observations
	obsStmt, err := tx.Prepare(`INSERT INTO cache_window_observations(profile_key, bot_id, session_id, harness, source, idle_sec, hit, created_at) VALUES ('p1', ?, 's1', ?, 'passive', 60, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatal(err)
	}
	harnesses := []string{"claude", "codex", "gemini", "opencode"}
	for i := 0; i < 15000; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		bot := "bench_bot"
		if i%2 == 0 {
			bot = "other_bot"
		}
		if _, err := obsStmt.Exec(bot, harnesses[i%len(harnesses)], i%2, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatal(err)
		}
	}
	_ = obsStmt.Close()

	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
}

func BenchmarkStorageOpt20261227a_LatestArchivedSession(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedStorageOpt20261227a(b, st)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rec, ok := st.LatestArchivedSession("bench_bot")
		if !ok || rec.ID == "" {
			b.Fatalf("expected archived session")
		}
	}
}

func BenchmarkStorageOpt20261227a_ListBotTasks(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedStorageOpt20261227a(b, st)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		st.bumpTaskVersion()
		rows, err := st.ListBotTasks("bench_bot", TaskListFilter{Status: "completed", Limit: 50})
		if err != nil || len(rows) == 0 {
			b.Fatalf("ListBotTasks: err=%v len=%d", err, len(rows))
		}
	}
}

func BenchmarkStorageOpt20261227a_ListBotAttachmentsSession(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedStorageOpt20261227a(b, st)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rows, err := st.ListBotAttachments("bench_bot", "sess_att", 50)
		if err != nil || len(rows) == 0 {
			b.Fatalf("ListBotAttachments: err=%v len=%d", err, len(rows))
		}
	}
}

func BenchmarkStorageOpt20261227a_CacheObsGroupByHarness(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedStorageOpt20261227a(b, st)
	cutoff := formatFixedUTC(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rows, err := st.reader().Query(`
			SELECT LOWER(harness), COUNT(*), COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0)
			FROM cache_window_observations
			WHERE source = 'passive' AND created_at >= ?
			GROUP BY LOWER(harness)
		`, cutoff)
		if err != nil {
			b.Fatal(err)
		}
		var n int
		for rows.Next() {
			var h string
			var c, hits int
			if err := rows.Scan(&h, &c, &hits); err != nil {
				_ = rows.Close()
				b.Fatal(err)
			}
			n += c
		}
		_ = rows.Close()
		if n != 15000 {
			b.Fatalf("expected 15000 obs, got %d", n)
		}
	}
}
