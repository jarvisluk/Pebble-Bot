package state

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageOpt20261228b_CursorRowValuePlans(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	explain := func(name, query string, args ...any) string {
		t.Helper()
		rows, qErr := st.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
		if qErr != nil {
			t.Fatalf("%s explain: %v", name, qErr)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatalf("%s scan: %v", name, err)
			}
			lines = append(lines, detail)
		}
		return strings.Join(lines, " | ")
	}

	planRoutine := explain("ExportRoutineRunsSinceTSID", lazyStmtSpecs[lazyStmtExportRoutineRunsSinceTSID].query, "2026-12-01T00:00:00.000000000Z", "rr_1", 50)
	if !strings.Contains(planRoutine, "SEARCH routine_runs USING INDEX idx_routine_runs_started_id ((started_at,id)>(?,?))") {
		t.Fatalf("expected composite seek on routine_runs, got: %s", planRoutine)
	}

	planSessions := explain("ExportSessionsSinceTSID", lazyStmtSpecs[lazyStmtExportSessionsSinceTSID].query, "2026-12-01T00:00:00.000000000Z", "2026-12-01T00:00:00.000000000Z", "sess_1", 50)
	if !strings.Contains(planSessions, "SEARCH sessions USING INDEX idx_sessions_sync_watermark (<expr>>?)") {
		t.Fatalf("expected expression index seek on sessions, got: %s", planSessions)
	}

	planRecent := explain("RecentContextMessagesBefore", lazyStmtSpecs[lazyStmtRecentContextMessagesBefore].query, "alpha", "2026-12-01T00:00:00.000000000Z", 100, 20)
	if !strings.Contains(planRecent, "created_at<?") {
		t.Fatalf("expected bounded created_at seek on RecentContextMessagesBefore, got: %s", planRecent)
	}

	planFirstUser := explain(
		"FirstSessionUserMessage",
		`SELECT `+messageSelectCols+` FROM messages WHERE session_id = ? AND msg_uid != ? AND role IN ('user', 'bot_in') AND sender NOT LIKE 'routine:%' AND sender NOT LIKE 'task:%' AND TRIM(text) != '' AND (created_at, id) < (?, ?) ORDER BY created_at ASC, id ASC LIMIT 1`,
		"s1", "m1", "2026-12-01T00:00:00.000000000Z", 100,
	)
	if !strings.Contains(planFirstUser, "created_at<?") {
		t.Fatalf("expected bounded created_at seek on FirstSessionUserMessage, got: %s", planFirstUser)
	}

	planPrune := explain(
		"CacheWindowPrune",
		`DELETE FROM cache_window_observations WHERE profile_key = ? AND (created_at, id) <= (?, ?)`,
		"pk", "2026-12-01T00:00:00.000000000Z", 100,
	)
	if !strings.Contains(planPrune, "created_at<?") {
		t.Fatalf("expected bounded created_at seek on CacheWindowPrune, got: %s", planPrune)
	}
}

func TestStorageOpt20261228b_SameTimestampTieBreakers(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	const ts = "2026-12-01T00:00:00.000000000Z"
	for _, id := range []string{"s_a", "s_b", "s_c"} {
		if _, err := st.DB().Exec(`INSERT INTO sessions(id, bot_id, status, created_at, last_active_at, ended_at) VALUES (?, 'alpha', 'archived', ?, ?, ?)`, id, ts, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	gotSess, _, err := st.ExportSessionsSince(FormatSessionSyncCursor(ts, "s_a"), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotSess) != 2 || gotSess[0].ID != "s_b" || gotSess[1].ID != "s_c" {
		t.Fatalf("ExportSessionsSince tie-break got %+v, want [s_b s_c]", gotSess)
	}

	for _, id := range []string{"rr_a", "rr_b", "rr_c"} {
		if _, err := st.DB().Exec(`INSERT INTO routine_runs(id, bot_id, routine_id, started_at, finished_at, status) VALUES (?, 'alpha', 'r1', ?, ?, 'ok')`, id, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	gotRR, _, err := st.ExportRoutineRunsSince(FormatRoutineRunCursor(ts, "rr_a"), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotRR) != 2 || gotRR[0].ID != "rr_b" || gotRR[1].ID != "rr_c" {
		t.Fatalf("ExportRoutineRunsSince tie-break got %+v, want [rr_b rr_c]", gotRR)
	}
}
