package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func seedPerf20270102eStore(tb testing.TB) *Store {
	tb.Helper()
	store, err := NewStore(filepath.Join(tb.TempDir(), "hub.db"))
	if err != nil {
		tb.Fatalf("open store: %v", err)
	}
	tb.Cleanup(func() { _ = store.Close() })

	tx, err := store.DB().Begin()
	if err != nil {
		tb.Fatalf("begin seed tx: %v", err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// 1. bot_read_state: 5000 rows
	stmtRS, err := tx.Prepare(`INSERT INTO bot_read_state(bot_id, last_read_at, last_read_msg_id, manual_unread, manual_unread_at, updated_at, origin_host) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		tb.Fatalf("prepare bot_read_state: %v", err)
	}
	for i := 0; i < 5000; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(FixedWidthUTCFormat)
		host := "host-a"
		if i%3 == 0 {
			host = "host-b"
		}
		if _, err := stmtRS.Exec(fmt.Sprintf("bot_%05d", i), ts, fmt.Sprintf("msg_%05d", i), i%7 == 0, "", ts, host); err != nil {
			tb.Fatalf("insert bot_read_state %d: %v", i, err)
		}
	}
	_ = stmtRS.Close()

	// 2. composer_predictions: 5000 rows (10% empty updated_at)
	stmtCP, err := tx.Prepare(`INSERT INTO composer_predictions(bot_id, session_id, message_id, text, epoch, created_at, updated_at, origin_host) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		tb.Fatalf("prepare composer_predictions: %v", err)
	}
	for i := 0; i < 5000; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(FixedWidthUTCFormat)
		upd := ts
		if i%10 == 0 {
			upd = ""
		}
		host := "host-a"
		if i%3 == 0 {
			host = "host-b"
		}
		if _, err := stmtCP.Exec(fmt.Sprintf("bot_%05d", i), fmt.Sprintf("sess_%05d", i), fmt.Sprintf("msg_%05d", i), "next prompt", int64(i), ts, upd, host); err != nil {
			tb.Fatalf("insert composer_predictions %d: %v", i, err)
		}
	}
	_ = stmtCP.Close()

	// 3. bot_tasks: 10000 rows (95% terminal, 0.5% non-terminal with depends_on)
	stmtBT, err := tx.Prepare(`INSERT INTO bot_tasks(id, bot_id, prompt, status, depends_on_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		tb.Fatalf("prepare bot_tasks: %v", err)
	}
	for i := 0; i < 10000; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(FixedWidthUTCFormat)
		status := "completed"
		deps := "[]"
		if i%20 == 0 {
			status = "queued"
		}
		if i%200 == 0 {
			status = "queued"
			deps = fmt.Sprintf(`["tsk_dep_%03d"]`, i%10)
		}
		if _, err := stmtBT.Exec(fmt.Sprintf("tsk_%05d", i), fmt.Sprintf("bot_%03d", i%50), "do work", status, deps, ts, ts); err != nil {
			tb.Fatalf("insert bot_tasks %d: %v", i, err)
		}
	}
	_ = stmtBT.Close()

	// 4. context_rotations: 8000 rows across 4 harnesses and 40 bots
	stmtCR, err := tx.Prepare(`INSERT INTO context_rotations(id, bot_id, old_session_id, new_session_id, harness, reason, actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars, created_at, completed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		tb.Fatalf("prepare context_rotations: %v", err)
	}
	harnesses := []string{"Claude", "Codex", "OpenCode", "Pi"}
	for i := 0; i < 8000; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(FixedWidthUTCFormat)
		h := harnesses[i%len(harnesses)]
		if _, err := stmtCR.Exec(
			fmt.Sprintf("rot_%05d", i),
			fmt.Sprintf("bot_%03d", i%40),
			fmt.Sprintf("old_%05d", i),
			fmt.Sprintf("new_%05d", i),
			h,
			"context_full",
			12000+i%5000,
			500,
			800,
			ts,
			ts,
		); err != nil {
			tb.Fatalf("insert context_rotations %d: %v", i, err)
		}
	}
	_ = stmtCR.Close()

	// 5. attachments: 10000 rows (only 1% carry mediaFileId in metadata_json, 20% deleted)
	stmtAT, err := tx.Prepare(`INSERT INTO attachments(id, bot_id, filename, status, metadata_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		tb.Fatalf("prepare attachments: %v", err)
	}
	for i := 0; i < 10000; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(FixedWidthUTCFormat)
		status := AttachmentStatusCommitted
		if i%5 == 0 {
			status = AttachmentStatusDeleted
		}
		meta := "{}"
		if i%100 == 0 {
			meta = fmt.Sprintf(`{"mediaFileId":"att_%05d"}`, i)
		}
		if _, err := stmtAT.Exec(fmt.Sprintf("att_%05d", i), fmt.Sprintf("bot_%03d", i%50), "file.bin", status, meta, ts, ts); err != nil {
			tb.Fatalf("insert attachments %d: %v", i, err)
		}
	}
	_ = stmtAT.Close()

	if err := tx.Commit(); err != nil {
		tb.Fatalf("commit seed tx: %v", err)
	}
	return store
}

func TestPerf20270102eExplainPlans(t *testing.T) {
	store := seedPerf20270102eStore(t)

	// Log plans for all 5 optimized query classes
	plans := []struct {
		name  string
		query string
		args  []any
	}{
		{
			name:  "bot_read_state_export",
			query: `SELECT bot_id, last_read_at, last_read_msg_id, manual_unread, manual_unread_at, updated_at, origin_host, MAX(updated_at, manual_unread_at, last_read_at) AS eff_ts FROM bot_read_state WHERE bot_id != '' AND (MAX(updated_at, manual_unread_at, last_read_at), bot_id) > (?, ?) AND (MAX(updated_at, manual_unread_at, last_read_at), bot_id) <= (?, ?) AND LOWER(TRIM(origin_host)) != LOWER(?) ORDER BY eff_ts ASC, bot_id ASC LIMIT ?`,
			args:  []any{"2026-12-01T01:00:00.000000000Z", "bot_00000", "2026-12-01T02:00:00.000000000Z", "bot_04999", "host-b", 100},
		},
		{
			name:  "composer_predictions_export",
			query: `SELECT bot_id, session_id, message_id, text, epoch, created_at, updated_at, origin_host FROM composer_predictions WHERE updated_at != '' AND (updated_at, bot_id) > (?, ?) AND (updated_at, bot_id) <= (?, ?) AND LOWER(TRIM(origin_host)) != LOWER(?) ORDER BY updated_at ASC, bot_id ASC LIMIT ?`,
			args:  []any{"2026-12-01T01:00:00.000000000Z", "bot_00000", "2026-12-01T02:00:00.000000000Z", "bot_04999", "host-b", 100},
		},
		{
			name:  "bot_tasks_dependent_active",
			query: `SELECT id FROM bot_tasks WHERE status NOT IN ('completed', 'failed', 'cancelled') AND depends_on_json != '[]' AND instr(depends_on_json, ?) > 0 ORDER BY created_at ASC, rowid ASC LIMIT 200`,
			args:  []any{`"tsk_dep_000"`},
		},
		{
			name:  "context_rotations_bot_harness_lower",
			query: `SELECT actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars FROM context_rotations WHERE actual_first_turn_context_tokens > 0 AND bot_id = ? AND LOWER(harness) = ? ORDER BY created_at DESC LIMIT 3`,
			args:  []any{"bot_001", "claude"},
		},
		{
			name:  "context_rotations_harness_lower",
			query: `SELECT actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars FROM context_rotations WHERE actual_first_turn_context_tokens > 0 AND LOWER(harness) = ? ORDER BY created_at DESC LIMIT 3`,
			args:  []any{"claude"},
		},
		{
			name:  "attachments_count_storage_refs_pk",
			query: `SELECT COUNT(*) FROM attachments WHERE id = ? AND status != ?`,
			args:  []any{"att_00001", AttachmentStatusDeleted},
		},
		{
			name:  "attachments_count_storage_refs_meta",
			query: `SELECT (SELECT COUNT(*) FROM attachments WHERE id = ? AND status != 'deleted') + (SELECT COUNT(*) FROM attachments WHERE status != 'deleted' AND id != ? AND instr(metadata_json, '"mediaFileId":"') > 0 AND metadata_json LIKE ?)`,
			args:  []any{"att_00001", "att_00001", `%"mediaFileId":"att_00001"%`},
		},
	}

	for _, p := range plans {
		t.Logf("%s => %s", p.name, explainPlanString(t, store, p.query, p.args...))
	}

	// Verify CountStorageMediaRefs equivalence for direct ID, metadata ref, deleted, and missing
	cases := []struct {
		id   string
		want int
	}{
		{"att_00001", 1}, // committed, no meta ref
		{"att_00005", 0}, // deleted (5%5==0)
		{"att_00100", 0}, // deleted (100%5==0) AND has meta ref pointing to itself
		{"att_00999", 1}, // committed, no meta ref
		{"att_missing", 0},
	}
	for _, tc := range cases {
		got, err := store.CountStorageMediaRefs(tc.id)
		if err != nil {
			t.Fatalf("CountStorageMediaRefs(%s): %v", tc.id, err)
		}
		if got != tc.want {
			t.Errorf("CountStorageMediaRefs(%s) = %d, want %d", tc.id, got, tc.want)
		}
	}
}

func BenchmarkPerf20270102eExportBotReadStates(b *testing.B) {
	store := seedPerf20270102eStore(b)
	after := FormatBotReadStateCursor("2026-12-01T01:00:00.000000000Z", "bot_00000")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.ExportBotReadStatesSinceExcludingOrigin(after, 100, "host-b"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20270102eExportComposerPredictions(b *testing.B) {
	store := seedPerf20270102eStore(b)
	after := FormatComposerPredictionCursor("2026-12-01T01:00:00.000000000Z", "bot_00000")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.ExportComposerPredictionsSinceExcludingOrigin(after, 100, "host-b"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20270102eListDependentBotTasks(b *testing.B) {
	store := seedPerf20270102eStore(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.ListDependentBotTasks("tsk_dep_000"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20270102eEstimateColdBaseTokens(b *testing.B) {
	store := seedPerf20270102eStore(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = store.EmpiricalColdStartBaseTokens("bot_001", "claude")
	}
}

func BenchmarkPerf20270102eCountStorageMediaRefs(b *testing.B) {
	store := seedPerf20270102eStore(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.CountStorageMediaRefs("att_00001"); err != nil {
			b.Fatal(err)
		}
	}
}
