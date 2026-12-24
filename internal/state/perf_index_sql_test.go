package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedBenchMessages(tb testing.TB, st *Store, total int, botID string) {
	tb.Helper()
	tx, err := st.DB().Begin()
	if err != nil {
		tb.Fatalf("begin seed tx: %v", err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(
			msg_uid, session_id, bot_id, turn, role, sender, text,
			input_tokens, output_tokens, duration_ms, origin_host, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare seed stmt: %v", err)
	}
	defer stmt.Close()

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < total; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		role := "user"
		sender := "web"
		originHost := ""
		inTok, outTok, dur := 0, 0, 0
		switch i % 4 {
		case 1:
			role = "assistant"
			sender = "assistant"
			if i == total/2+1 {
				originHost = "host-mac-mini"
				inTok = 1200
				outTok = 300
				dur = 850
			} else if i%20 == 1 {
				sender = "routine:daily"
				originHost = "host-mac-mini"
				inTok = 500
				outTok = 100
				dur = 400
			}
		case 2:
			role = "internal"
			sender = "task:bg"
			originHost = "host-worker"
			inTok = 800
			outTok = 200
			dur = 600
		case 3:
			role = "assistant"
			sender = "assistant"
			// No origin_host or tokens on most recent assistant rows forces deeper scan
		}
		if _, err := stmt.Exec(
			fmt.Sprintf("msg_bench_%06d", i),
			"sess_bench",
			botID,
			i/2+1,
			role,
			sender,
			"benchmark payload text",
			inTok,
			outTok,
			dur,
			originHost,
			ts,
		); err != nil {
			_ = tx.Rollback()
			tb.Fatalf("seed row %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatalf("commit seed tx: %v", err)
	}
}

func TestLatestBotExecutionHostAndOutboxIndexPlans(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	tbMust(t, err)
	seedBenchMessages(t, st, 200, "alpha")
	_ = st.Close()

	// Reopen to verify schema migration idempotency.
	st2, err := NewStore(dbPath)
	tbMust(t, err)
	defer st2.Close()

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

	planHost := explain("LatestBotExecutionHost", `
		SELECT origin_host, created_at
		FROM messages
		WHERE bot_id = ?
		  AND origin_host != ''
		  AND role IN ('assistant', 'internal')
		  AND sender NOT LIKE 'routine:%'
		  AND sender NOT LIKE 'task:%'
		  AND (input_tokens > 0 OR output_tokens > 0 OR cache_read_tokens > 0 OR cache_write_tokens > 0 OR context_tokens > 0 OR duration_ms > 0)
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, "alpha")
	tbFailIf(t, !strings.Contains(planHost, "idx_messages_bot_exec_host"), "LatestBotExecutionHost plan did not use idx_messages_bot_exec_host: %s", planHost)
	tbFailIf(t, strings.Contains(strings.ToUpper(planHost), "USE TEMP B-TREE FOR ORDER BY"), "LatestBotExecutionHost used TEMP B-TREE FOR ORDER BY: %s", planHost)

	planOutbox := explain("PruneTurnOutboxByAge", `DELETE FROM turn_outbox WHERE created_at < ?`, "2026-12-01T00:00:00.000000000Z")
	tbFailIf(t, !strings.Contains(planOutbox, "idx_turn_outbox_created"), "PruneTurnOutboxByAge plan did not use idx_turn_outbox_created: %s", planOutbox)
	tbFailIf(t, strings.Contains(strings.ToUpper(planOutbox), "SCAN TURN_OUTBOX"), "PruneTurnOutboxByAge performed full table scan: %s", planOutbox)
}

func BenchmarkLatestBotExecutionHost(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	tbMust(b, err)
	defer st.Close()
	seedBenchMessages(b, st, 20000, "bench_bot")
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		host, _, ok := st.LatestBotExecutionHost("bench_bot")
		if !ok || host != "host-mac-mini" {
			b.Fatalf("unexpected LatestBotExecutionHost result: host=%q ok=%v", host, ok)
		}
	}
}
