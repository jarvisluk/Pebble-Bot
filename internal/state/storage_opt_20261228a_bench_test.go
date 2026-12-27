package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedRoutineRuns20261228a(tb testing.TB, st *Store, bots, routinesPerBot, runsPerRoutine int) {
	tb.Helper()
	tx, err := st.DB().Begin()
	if err != nil {
		tb.Fatalf("begin seed routine_runs tx: %v", err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO routine_runs(
			id, bot_id, routine_id, routine_name, trigger, status, delivery,
			harness, model, output, error, duration_ms, cost_usd,
			input_tokens, output_tokens, started_at, finished_at, injected_at, slot_key
		) VALUES (?, ?, ?, ?, 'schedule', ?, 'receipt', 'claude', 'sonnet', 'ok', '', 120, 0.01, 100, 50, ?, ?, '', '')
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare seed routine_runs stmt: %v", err)
	}
	defer stmt.Close()

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	seq := 0
	for b := 0; b < bots; b++ {
		botID := fmt.Sprintf("bot_%02d", b)
		for r := 0; r < routinesPerBot; r++ {
			routineID := fmt.Sprintf("routine_%02d", r)
			for i := 0; i < runsPerRoutine; i++ {
				seq++
				// Deliberately create ties on started_at every 5 rows so rowid DESC tiebreaker matters.
				ts := formatFixedUTC(base.Add(time.Duration(i/5) * time.Minute))
				status := "ok"
				if i == runsPerRoutine-1 {
					status = "error"
				}
				id := fmt.Sprintf("run_%06d", seq)
				if _, err := stmt.Exec(id, botID, routineID, routineID, status, ts, ts); err != nil {
					_ = tx.Rollback()
					tb.Fatalf("seed routine_run %s: %v", id, err)
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatalf("commit seed routine_runs tx: %v", err)
	}
}

func seedHarnessBindings20261228a(tb testing.TB, st *Store, total int) string {
	tb.Helper()
	tx, err := st.DB().Begin()
	if err != nil {
		tb.Fatalf("begin seed bindings tx: %v", err)
	}
	stmtSess, err := tx.Prepare(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, status, created_at, last_active_at)
		VALUES (?, 'bot_00', '', 'claude', 'active', ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare seed sessions stmt: %v", err)
	}
	defer stmtSess.Close()

	stmtBind, err := tx.Prepare(`
		INSERT INTO harness_bindings(owner_kind, owner_id, harness, runtime_session_id, updated_at)
		VALUES ('session', ?, 'claude', ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare seed bindings stmt: %v", err)
	}
	defer stmtBind.Close()

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	targetRuntime := fmt.Sprintf("rt_target_%06d", total/2)
	for i := 0; i < total; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		sessID := fmt.Sprintf("sess_bind_%06d", i)
		rt := fmt.Sprintf("rt_bind_%06d", i)
		if i == total/2 {
			rt = targetRuntime
		} else if i%4 == 0 {
			rt = ""
		}
		if _, err := stmtSess.Exec(sessID, ts, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatalf("seed session %s: %v", sessID, err)
		}
		if _, err := stmtBind.Exec(sessID, rt, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatalf("seed binding %s: %v", sessID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatalf("commit seed bindings tx: %v", err)
	}
	return targetRuntime
}

func TestStorageOpt20261228aIndexPlansAndSemantics(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	tbMust(t, err)
	seedRoutineRuns20261228a(t, st, 2, 3, 20)
	// Insert explicit tie-breaker rows with identical started_at where lexical ID order != rowid order.
	tieTS := "2026-12-30T00:00:00.000000000Z"
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{ID: "run_z_older", BotID: "bot_00", RoutineID: "routine_00", Status: "ok", StartedAt: tieTS, FinishedAt: tieTS})))
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{ID: "run_a_newer", BotID: "bot_00", RoutineID: "routine_00", Status: "error", StartedAt: tieTS, FinishedAt: tieTS})))
	targetRT := seedHarnessBindings20261228a(t, st, 50)
	_ = st.Close()

	// Reopen to verify schema migration idempotency.
	st2, err := NewStore(dbPath)
	tbMust(t, err)
	defer st2.Close()

	// Semantic check: rowid DESC tie-breaking must return run_a_newer before run_z_older.
	latest, ok := st2.LatestRoutineRun("bot_00", "routine_00")
	tbFailIf(t, !ok || latest.ID != "run_a_newer", "LatestRoutineRun tiebreak mismatch: ok=%v id=%q", ok, latest.ID)
	listed, err := st2.ListRoutineRuns("bot_00", "routine_00", 2)
	tbMust(t, err)
	tbFailIf(t, len(listed) != 2 || listed[0].ID != "run_a_newer" || listed[1].ID != "run_z_older", "ListRoutineRuns tiebreak mismatch: %+v", listed)

	// Semantic check: GetSessionByID by binding runtime_session_id returns matching session.
	gotSess, ok := st2.GetSessionByID(targetRT)
	tbFailIf(t, !ok || gotSess.ID != "sess_bind_000025", "GetSessionByID(%q) mismatch: ok=%v id=%q", targetRT, ok, gotSess.ID)
	if _, ok := st2.GetSessionByID(""); ok {
		t.Fatalf("expected empty runtime_session_id lookup to return false")
	}

	explain := func(name, query string, args ...any) string {
		t.Helper()
		rows, qErr := st2.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
		tbFailIf(t, qErr != nil, "%s explain: %v", name, qErr)
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			tbMust(t, rows.Scan(&id, &parent, &notused, &detail))
			lines = append(lines, detail)
		}
		plan := strings.Join(lines, " | ")
		t.Logf("EQP[%s]: %s", name, plan)
		return plan
	}

	planListBot := explain("ListRoutineRuns_bot", `SELECT `+routineRunSelectCols+` FROM routine_runs WHERE bot_id = ? ORDER BY started_at DESC, rowid DESC LIMIT ?`, "bot_00", 20)
	tbFailIf(t, !strings.Contains(planListBot, "idx_routine_runs_bot_started_asc"), "ListRoutineRuns_bot did not use idx_routine_runs_bot_started_asc: %s", planListBot)
	tbFailIf(t, strings.Contains(strings.ToUpper(planListBot), "USE TEMP B-TREE"), "ListRoutineRuns_bot used TEMP B-TREE: %s", planListBot)

	planListBotRoutine := explain("ListRoutineRuns_bot_routine", `SELECT `+routineRunSelectCols+` FROM routine_runs WHERE bot_id = ? AND routine_id = ? ORDER BY started_at DESC, rowid DESC LIMIT ?`, "bot_00", "routine_00", 20)
	tbFailIf(t, !strings.Contains(planListBotRoutine, "idx_routine_runs_bot_routine_started_asc"), "ListRoutineRuns_bot_routine did not use idx_routine_runs_bot_routine_started_asc: %s", planListBotRoutine)
	tbFailIf(t, strings.Contains(strings.ToUpper(planListBotRoutine), "USE TEMP B-TREE"), "ListRoutineRuns_bot_routine used TEMP B-TREE: %s", planListBotRoutine)

	planLatest := explain("LatestRoutineRun", `SELECT `+routineRunSelectCols+` FROM routine_runs WHERE bot_id = ? AND routine_id = ? ORDER BY started_at DESC, rowid DESC LIMIT 1`, "bot_00", "routine_00")
	tbFailIf(t, !strings.Contains(planLatest, "idx_routine_runs_bot_routine_started_asc"), "LatestRoutineRun did not use idx_routine_runs_bot_routine_started_asc: %s", planLatest)
	tbFailIf(t, strings.Contains(strings.ToUpper(planLatest), "USE TEMP B-TREE"), "LatestRoutineRun used TEMP B-TREE: %s", planLatest)

	planBatch := explain("LatestRoutineRunsBatch", `
		SELECT `+routineRunSelectCols+`
		FROM (
			SELECT (
				SELECT r2.rowid
				FROM routine_runs r2
				WHERE r2.bot_id = d.bot_id AND r2.routine_id = d.routine_id
				ORDER BY r2.started_at DESC, r2.rowid DESC
				LIMIT 1
			) AS latest_rowid
			FROM (
				SELECT DISTINCT bot_id, routine_id
				FROM routine_runs
				WHERE bot_id IN (?, ?)
			) d
		) x
		JOIN routine_runs ON routine_runs.rowid = x.latest_rowid
	`, "bot_00", "bot_01")
	tbFailIf(t, !strings.Contains(planBatch, "idx_routine_runs_bot_routine_started_asc"), "LatestRoutineRunsBatch did not use idx_routine_runs_bot_routine_started_asc: %s", planBatch)
	tbFailIf(t, strings.Contains(strings.ToUpper(planBatch), "USE TEMP B-TREE"), "LatestRoutineRunsBatch used TEMP B-TREE: %s", planBatch)

	planCountErr := explain("CountRoutineErrors", `
		WITH target(rid) AS (VALUES (?), (?))
		SELECT r.routine_id, r.id, r.status
		FROM target
		JOIN routine_runs r
		  ON r.rowid = (
			SELECT r2.rowid
			FROM routine_runs r2
			WHERE r2.bot_id = ? AND r2.routine_id = target.rid
			ORDER BY r2.started_at DESC, r2.rowid DESC
			LIMIT 1
		  )
		WHERE r.status = 'error'
	`, "routine_00", "routine_01", "bot_00")
	tbFailIf(t, !strings.Contains(planCountErr, "idx_routine_runs_bot_routine_started_asc"), "CountRoutineErrors did not use idx_routine_runs_bot_routine_started_asc: %s", planCountErr)
	tbFailIf(t, strings.Contains(strings.ToUpper(planCountErr), "USE TEMP B-TREE"), "CountRoutineErrors used TEMP B-TREE: %s", planCountErr)

	planBind := explain("GetSessionByBindingRuntimeID", lazyStmtSpecs[lazyStmtGetSessionByBindingRuntimeID].query, HarnessBindingOwnerSession, targetRT)
	tbFailIf(t, !strings.Contains(planBind, "idx_harness_bindings_runtime"), "GetSessionByBindingRuntimeID did not use idx_harness_bindings_runtime: %s", planBind)
	tbFailIf(t, strings.Contains(strings.ToUpper(planBind), "USE TEMP B-TREE"), "GetSessionByBindingRuntimeID used TEMP B-TREE: %s", planBind)
}

func BenchmarkListRoutineRunsByBot20261228a(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	seedRoutineRuns20261228a(b, st, 2, 10, 500)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		runs, err := st.ListRoutineRuns("bot_00", "", 20)
		if err != nil || len(runs) != 20 {
			b.Fatalf("ListRoutineRuns failed: len=%d err=%v", len(runs), err)
		}
	}
}

func BenchmarkListRoutineRunsByBotRoutine20261228a(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	seedRoutineRuns20261228a(b, st, 2, 4, 1000)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		runs, err := st.ListRoutineRuns("bot_00", "routine_01", 20)
		if err != nil || len(runs) != 20 {
			b.Fatalf("ListRoutineRuns failed: len=%d err=%v", len(runs), err)
		}
	}
}

func BenchmarkLatestRoutineRunUncached20261228a(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	seedRoutineRuns20261228a(b, st, 2, 4, 1000)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		st.latestRoutineRunCache.bump()
		r, ok := st.LatestRoutineRun("bot_00", "routine_01")
		if !ok || r.ID == "" {
			b.Fatalf("LatestRoutineRun failed: ok=%v", ok)
		}
	}
}

func BenchmarkLatestRoutineRunsBatch20261228a(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	seedRoutineRuns20261228a(b, st, 2, 10, 500)
	bots := []string{"bot_00", "bot_01"}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got := st.LatestRoutineRunsBatch(bots)
		if len(got) != 2 {
			b.Fatalf("LatestRoutineRunsBatch failed: len=%d", len(got))
		}
	}
}

func BenchmarkCountRoutineErrorsUncached20261228a(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	seedRoutineRuns20261228a(b, st, 2, 10, 500)
	rids := []string{"routine_00", "routine_01", "routine_02", "routine_03", "routine_04", "routine_05", "routine_06", "routine_07", "routine_08", "routine_09"}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		st.routineErrCache.bump()
		n := st.CountRoutineErrors("bot_00", rids, nil)
		if n != 10 {
			b.Fatalf("CountRoutineErrors failed: n=%d", n)
		}
	}
}

func BenchmarkFindSessionByBindingRuntimeID20261228a(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	targetRT := seedHarnessBindings20261228a(b, st, 2000)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sess, ok := st.GetSessionByID(targetRT)
		if !ok || sess.ID == "" {
			b.Fatalf("GetSessionByID failed: ok=%v", ok)
		}
	}
}
