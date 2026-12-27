package state

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageOpt20261227d_EQPAndCorrectness(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	checkEQP := func(name, sqlStr string, args ...any) string {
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
		return plan
	}

	checkEQP(
		"sessions_legacy_ts",
		`SELECT 1 FROM sessions INDEXED BY idx_sessions_legacy_ts WHERE LENGTH(created_at) != 30 OR LENGTH(last_active_at) != 30 OR (ended_at != '' AND LENGTH(ended_at) != 30) LIMIT 1`,
	)
	checkEQP(
		"maint_routine_runs_per",
		`DELETE FROM routine_runs WHERE NOT (delivery = 'receipt' AND injected_at = '') AND id IN (SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY bot_id, routine_id ORDER BY started_at DESC, id DESC) AS rn FROM routine_runs) WHERE rn > ?)`,
		200,
	)

	// Verify IncrementInFlightRunRecovery correctness.
	run := InFlightRun{
		RunID:     "run_27d_1",
		OwnerKind: InFlightOwnerBot,
		OwnerID:   "alpha",
		BotID:     "alpha",
		Status:    InFlightStatusRunning,
	}
	if err := st.UpsertInFlightRun(run); err != nil {
		t.Fatal(err)
	}
	cnt, err := st.IncrementInFlightRunRecovery(run.RunID)
	if err != nil || cnt != 1 {
		t.Fatalf("first IncrementInFlightRunRecovery = (%d, %v), want (1, nil)", cnt, err)
	}
	cnt, err = st.IncrementInFlightRunRecovery(run.RunID)
	if err != nil || cnt != 2 {
		t.Fatalf("second IncrementInFlightRunRecovery = (%d, %v), want (2, nil)", cnt, err)
	}
}

func BenchmarkStorageOpt20261227d_SessionsLegacyCheck(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	base := time.Now().UTC().Add(-24 * time.Hour)
	tx, err := st.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO sessions(id, bot_id, status, title, created_at, last_active_at, ended_at) VALUES (?, ?, 'archived', 't', ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		if _, err := stmt.Exec(fmt.Sprintf("ses_%04d", i), "alpha", ts, ts, ts); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.sessionsNoLegacyTS.Store(false)
		_, _, err := st.ExportSessionsSince(formatFixedUTC(base.Add(2000*time.Second)), 50)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStorageOpt20261227d_MaintenanceRoutineRunsPer(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	base := time.Now().UTC().Add(-48 * time.Hour)
	tx, err := st.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO routine_runs(id, bot_id, routine_id, delivery, status, started_at, finished_at, injected_at) VALUES (?, 'alpha', ?, 'notify', 'completed', ?, ?, '')`)
	if err != nil {
		b.Fatal(err)
	}
	for r := 0; r < 10; r++ {
		rid := fmt.Sprintf("rt_%02d", r)
		for i := 0; i < 200; i++ {
			ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
			if _, err := stmt.Exec(fmt.Sprintf("run_%02d_%04d", r, i), rid, ts, ts); err != nil {
				b.Fatal(err)
			}
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	ctx := context.Background()
	opts := StorageMaintenanceOptions{
		MaxRoutineRunsPerRoutine: 200,
		RoutineRunsMaxAge:        365 * 24 * time.Hour,
		SkipWALCheckpoint:        true,
		SkipOptimize:             true,
		Now:                      time.Now().UTC(),
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.RunStorageMaintenance(ctx, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStorageOpt20261227d_IncrementInFlightRunRecovery(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	run := InFlightRun{
		RunID:     "run_bench_27d",
		OwnerKind: InFlightOwnerBot,
		OwnerID:   "alpha",
		BotID:     "alpha",
		Status:    InFlightStatusRunning,
	}
	if err := st.UpsertInFlightRun(run); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.IncrementInFlightRunRecovery(run.RunID); err != nil {
			b.Fatal(err)
		}
	}
}
