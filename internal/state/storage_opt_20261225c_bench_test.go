package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageOpt20261225cQueryPlans(t *testing.T) {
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

	explain("FirstUserMessageInSession",
		`SELECT text, media_json FROM messages WHERE bot_id = ? AND session_id = ? AND role = 'user' ORDER BY id ASC LIMIT 1`,
		"bot-a", "sess-01")
	explain("ContextReceiptRingBufferDelete",
		`DELETE FROM context_receipts WHERE owner_kind = ? AND owner_id = ? AND id NOT IN (SELECT id FROM context_receipts WHERE owner_kind = ? AND owner_id = ? ORDER BY id DESC LIMIT ?)`,
		"session", "sess-01", "session", "sess-01", 50)
	explain("ContextReceiptExpiryDelete",
		`DELETE FROM context_receipts WHERE created_at < ?`,
		"2026-12-01T00:00:00.000000000Z")
}

func BenchmarkEmpiricalColdStartFirstUserMsg(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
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
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const total = 4000
	const sessions = 20
	for i := 0; i < total; i++ {
		sessID := fmt.Sprintf("sess_%02d", i/(total/sessions))
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		if _, err := stmt.Exec(fmt.Sprintf("msg_%06d", i), sessID, "bot-a", i/2+1, role, role, "hello world prompt text", ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sessID := fmt.Sprintf("sess_%02d", i%5)
		var text, mediaJSON string
		if err := st.reader().QueryRow(
			`SELECT text, media_json FROM messages WHERE bot_id = ? AND session_id = ? AND role = 'user' ORDER BY id ASC LIMIT 1`,
			"bot-a", sessID,
		).Scan(&text, &mediaJSON); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRecordContextReceipt(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	// Seed 20 owners x 50 receipts = 1000 rows so expiry and ring-buffer deletes have real work.
	now := time.Now().UTC()
	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO context_receipts (
			owner_kind, owner_id, bot_id, session_id, turn, harness,
			prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	for o := 0; o < 20; o++ {
		ownerID := fmt.Sprintf("sess_%02d", o)
		for j := 0; j < 50; j++ {
			ts := formatFixedUTC(now.Add(-time.Duration(j) * time.Minute))
			if _, err := stmt.Exec("session", ownerID, "bot-a", ownerID, j+1, "claude", "abc123", 1, "", "{}", ts); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				b.Fatal(err)
			}
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ownerID := fmt.Sprintf("sess_%02d", i%20)
		if err := st.InsertContextReceipt(ContextReceipt{
			OwnerKind:    "session",
			OwnerID:      ownerID,
			BotID:        "bot-a",
			SessionID:    ownerID,
			Turn:         100 + i,
			Harness:      "claude",
			PrefixHash:   "abc123",
			WarmCacheHit: 1,
			ReceiptJSON:  "{}",
			CreatedAt:    formatFixedUTC(now.Add(time.Duration(i) * time.Millisecond)),
		}); err != nil {
			b.Fatal(err)
		}
	}
}
