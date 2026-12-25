package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStorageOpt20261225dQueryPlans(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	tbMust(t, err)
	defer st.Close()

	explain := func(name, query string, args ...any) string {
		t.Helper()
		rows, qErr := st.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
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

	explain("ListContextReceiptsByBot",
		`SELECT id, owner_kind, owner_id, bot_id, session_id, turn, harness, prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at FROM context_receipts WHERE bot_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
		"bot-a", 50)
	explain("ListContextReceiptsByBotAndSession",
		`SELECT id, owner_kind, owner_id, bot_id, session_id, turn, harness, prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at FROM context_receipts WHERE bot_id = ? AND session_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
		"bot-a", "sess-01", 50)
	explain("GetLatestContextReceipt",
		`SELECT id, owner_kind, owner_id, bot_id, session_id, turn, harness, prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at FROM context_receipts WHERE owner_kind = ? AND owner_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`,
		"session", "sess-01")
	explain("CacheWindowObsCount",
		`SELECT COUNT(1) FROM cache_window_observations WHERE profile_key = ?`,
		"claude|anthropic|sonnet")
	explain("HasAnyConversation",
		`SELECT EXISTS(SELECT 1 FROM messages WHERE role != 'internal' LIMIT 1) OR EXISTS(SELECT 1 FROM sessions WHERE turn_count > 0 OR status != 'active' LIMIT 1)`)
}

func seedROPoolBench(b *testing.B) (*Store, int) {
	b.Helper()
	dbPath := filepath.Join(b.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	tx, err := st.DB().Begin()
	if err != nil {
		_ = st.Close()
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, text, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		_ = st.Close()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const total = 1000
	for i := 0; i < total; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		if _, err := stmt.Exec(fmt.Sprintf("msg_%06d", i), "sess_01", "bot-a", i+1, "user", "user", "concurrent read bench payload", ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			_ = st.Close()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		_ = st.Close()
		b.Fatal(err)
	}
	return st, total
}

func BenchmarkReadOnlyPoolConcurrent(b *testing.B) {
	st, total := seedROPoolBench(b)
	defer st.Close()

	ro := st.reader()
	beforeClosed := ro.Stats().MaxIdleClosed
	var seq atomic.Int64

	b.SetParallelism(6)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := int(seq.Add(1)) % total
			uid := fmt.Sprintf("msg_%06d", n)
			var text string
			if err := ro.QueryRow(`SELECT text FROM messages WHERE msg_uid = ? LIMIT 1`, uid).Scan(&text); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.StopTimer()
	afterClosed := ro.Stats().MaxIdleClosed
	b.ReportMetric(float64(afterClosed-beforeClosed), "idle_closed")
}

func BenchmarkReadOnlyPoolBursty(b *testing.B) {
	st, total := seedROPoolBench(b)
	defer st.Close()

	ro := st.reader()
	beforeClosed := ro.Stats().MaxIdleClosed
	const wave = 4

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		wg.Add(wave)
		for w := 0; w < wave; w++ {
			uid := fmt.Sprintf("msg_%06d", (i*wave+w)%total)
			go func() {
				defer wg.Done()
				var text string
				if err := ro.QueryRow(`SELECT text FROM messages WHERE msg_uid = ? LIMIT 1`, uid).Scan(&text); err != nil {
					b.Error(err)
				}
			}()
		}
		wg.Wait()
	}
	b.StopTimer()
	afterClosed := ro.Stats().MaxIdleClosed
	b.ReportMetric(float64(afterClosed-beforeClosed), "idle_closed")
}
