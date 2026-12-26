package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageOpt20261227b_QueryPlansAndMigrationIdempotency(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Verify schemaMigrations idempotency.
	if err := ensureSchemaMigrations(st.DB()); err != nil {
		t.Fatalf("first ensureSchemaMigrations: %v", err)
	}
	if err := ensureSchemaMigrations(st.DB()); err != nil {
		t.Fatalf("second ensureSchemaMigrations: %v", err)
	}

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

	pWakes := explain("ListAllPendingTaskWakes",
		`SELECT bot_id, task_id, summary, stage, hop, enqueued_at FROM pending_task_wakes ORDER BY enqueued_at ASC, bot_id ASC, task_id ASC`)
	if !strings.Contains(pWakes, "idx_pending_task_wakes_enqueued") {
		t.Errorf("ListAllPendingTaskWakes: want idx_pending_task_wakes_enqueued in plan, got %s", pWakes)
	}
	if strings.Contains(strings.ToUpper(pWakes), "TEMP B-TREE") {
		t.Errorf("ListAllPendingTaskWakes: unexpected TEMP B-TREE in plan: %s", pWakes)
	}

	pLegacy := explain("RoutineRunsLegacyTSCheck",
		`SELECT 1 FROM routine_runs INDEXED BY idx_routine_runs_legacy_ts WHERE LENGTH(started_at) != 30 LIMIT 1`)
	if !strings.Contains(pLegacy, "idx_routine_runs_legacy_ts") {
		t.Errorf("RoutineRunsLegacyTSCheck: want idx_routine_runs_legacy_ts in plan, got %s", pLegacy)
	}
}

func BenchmarkStorageOpt20261227b_RoutineRunsLegacyCheck(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO routine_runs(id, bot_id, routine_id, started_at, finished_at) VALUES (?, 'b1', 'r1', ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5000; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		if _, err := stmt.Exec(fmt.Sprintf("run_%05d", i), ts, ts); err != nil {
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var legacyMarker int
		_ = st.reader().QueryRow(`SELECT 1 FROM routine_runs INDEXED BY idx_routine_runs_legacy_ts WHERE LENGTH(started_at) != 30 LIMIT 1`).Scan(&legacyMarker)
	}
}

func BenchmarkStorageOpt20261227b_ListAllPendingTaskWakes(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO pending_task_wakes(bot_id, task_id, summary, stage, hop, enqueued_at) VALUES (?, ?, 'done', 'completed', 0, ?)`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 500; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		if _, err := stmt.Exec(fmt.Sprintf("bot_%02d", i%10), fmt.Sprintf("task_%04d", i), ts); err != nil {
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rows, err := st.ListAllPendingTaskWakes()
		if err != nil || len(rows) != 500 {
			b.Fatalf("ListAllPendingTaskWakes: err=%v len=%d", err, len(rows))
		}
	}
}
