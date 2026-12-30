package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedPerf20261231aStore(tb testing.TB, numBots, msgsPerBot int) (*Store, []string, string) {
	tb.Helper()
	st, err := NewStore(filepath.Join(tb.TempDir(), "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	base := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	tx, err := st.db.Begin()
	if err != nil {
		st.Close()
		tb.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(
			msg_uid, session_id, bot_id, turn, role, sender, recipient, text, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		st.Close()
		tb.Fatal(err)
	}
	botIDs := make([]string, numBots)
	var midUID string
	for b := 0; b < numBots; b++ {
		botID := fmt.Sprintf("bot_%02d", b)
		botIDs[b] = botID
		sessID := fmt.Sprintf("sess_%02d", b)
		for i := 0; i < msgsPerBot; i++ {
			role := "assistant"
			if i%2 == 0 {
				role = "user"
			}
			uid := fmt.Sprintf("msg_%02d_%04d", b, i)
			if b == 0 && i == msgsPerBot/2 {
				midUID = uid
			}
			ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
			text := fmt.Sprintf("perf message %d for %s payload keyword alpha beta gamma %s", i, botID, strings.Repeat("x", 120))
			if _, err := stmt.Exec(uid, sessID, botID, i/2+1, role, role, "user", text, ts); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				st.Close()
				tb.Fatal(err)
			}
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		st.Close()
		tb.Fatal(err)
	}
	if err := setMetaMarker(st.db, metaKeyMigrationBackfillBotReadState); err != nil {
		st.Close()
		tb.Fatal(err)
	}
	return st, botIDs, midUID
}

func TestPerf20261231a_ExplainQueryPlans(t *testing.T) {
	st, botIDs, midUID := seedPerf20261231aStore(t, 2, 200)
	defer st.Close()
	botID := botIDs[0]
	anchorID, anchorTS, found, err := st.lookupVisibleMessageAnchor(botID, midUID)
	if err != nil || !found {
		t.Fatalf("lookup anchor: found=%v err=%v", found, err)
	}
	queries := []struct {
		name string
		sql  string
		args []any
	}{
		{
			name: "unread_summary_with_last_read_at",
			sql: `EXPLAIN QUERY PLAN
				SELECT msg_uid, created_at
				FROM messages
				WHERE bot_id = ?
				  AND role != 'internal'
				  AND role IN ('assistant', 'stage', 'card', 'bot_in', 'bot_out')
				  AND created_at >= ?
				ORDER BY created_at ASC, id ASC
				LIMIT 108`,
			args: []any{botID, anchorTS},
		},
		{
			name: "page_before_row_value",
			sql: `EXPLAIN QUERY PLAN
				SELECT ` + messageSelectCols + `
				FROM messages
				WHERE bot_id = ? AND role != 'internal'
				  AND (created_at, id) < (?, ?)
				ORDER BY created_at DESC, id DESC
				LIMIT 51`,
			args: []any{botID, anchorTS, anchorID},
		},
		{
			name: "page_after_row_value",
			sql: `EXPLAIN QUERY PLAN
				SELECT ` + messageSelectCols + `
				FROM messages
				WHERE bot_id = ? AND role != 'internal'
				  AND (created_at, id) > (?, ?)
				ORDER BY created_at ASC, id ASC
				LIMIT 51`,
			args: []any{botID, anchorTS, anchorID},
		},
		{
			name: "lookup_anchor_by_uid",
			sql: `EXPLAIN QUERY PLAN
				SELECT id, created_at
				FROM messages
				WHERE bot_id = ? AND msg_uid = ? AND role != 'internal'
				LIMIT 1`,
			args: []any{botID, midUID},
		},
	}
	for _, q := range queries {
		rows, err := st.reader().Query(q.sql, q.args...)
		if err != nil {
			t.Fatalf("%s: %v", q.name, err)
		}
		var plans []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				_ = rows.Close()
				t.Fatalf("%s scan: %v", q.name, err)
			}
			plans = append(plans, detail)
		}
		_ = rows.Close()
		t.Logf("%s => %s", q.name, strings.Join(plans, " | "))
	}
}

func TestPerf20261231a_UnreadCacheIsolation(t *testing.T) {
	st, botIDs, _ := seedPerf20261231aStore(t, 4, 20)
	defer st.Close()
	// Warm unread summary cache for all bots.
	for _, bid := range botIDs {
		if _, err := st.GetBotUnreadSummary(bid); err != nil {
			t.Fatal(err)
		}
	}
	// Mark bot_00 as read.
	if _, changed, err := st.MarkBotRead(botIDs[0], "", "", "host-a"); err != nil || !changed {
		t.Fatalf("MarkBotRead bot_00: changed=%v err=%v", changed, err)
	}
	// bot_01..03 must still be valid in cache (no cross-bot invalidation).
	st.readStateMu.RLock()
	cachedOthers := 0
	for _, bid := range botIDs[1:] {
		globalReadVer, botReadVer := st.readStateVersionsLocked(bid)
		ent, ok := st.unreadSummaryCache[bid]
		if ok && ent.globalReadVer == globalReadVer && ent.botReadVer == botReadVer {
			cachedOthers++
		}
	}
	st.readStateMu.RUnlock()
	if cachedOthers != len(botIDs)-1 {
		t.Fatalf("expected %d unaffected bots to remain valid in unread cache, got %d", len(botIDs)-1, cachedOthers)
	}
}

func BenchmarkPerf20261231a_GetBotUnreadSummary_CrossBotInvalidation(b *testing.B) {
	st, botIDs, _ := seedPerf20261231aStore(b, 8, 200)
	defer st.Close()
	base := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	for _, bid := range botIDs {
		if _, _, err := st.MarkBotRead(bid, "", formatFixedUTC(base.Add(50*time.Second)), "host-a"); err != nil {
			b.Fatal(err)
		}
		if _, err := st.GetBotUnreadSummary(bid); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Marking bot_00 read must NOT invalidate bot_01..bot_07.
		ts := formatFixedUTC(base.Add(time.Duration(51+i) * time.Second))
		if _, _, err := st.MarkBotRead(botIDs[0], "", ts, "host-a"); err != nil {
			b.Fatal(err)
		}
		for _, bid := range botIDs[1:] {
			if _, err := st.GetBotUnreadSummary(bid); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkPerf20261231a_ListMessagesPage_BeforeAfter(b *testing.B) {
	st, botIDs, midUID := seedPerf20261231aStore(b, 2, 1000)
	defer st.Close()
	botID := botIDs[0]
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.ListMessagesPage(botID, MessagePageOptions{BeforeID: midUID, Limit: 50}); err != nil {
			b.Fatal(err)
		}
		if _, err := st.ListMessagesPage(botID, MessagePageOptions{AfterID: midUID, Direction: "after", Limit: 50}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20261231a_SearchHistory_GlobalAllowed(b *testing.B) {
	st, botIDs, _ := seedPerf20261231aStore(b, 8, 200)
	defer st.Close()
	allowed := botIDs[:4]
	excluded := botIDs[6:]
	if _, err := st.SearchHistory(HistorySearchOptions{Query: "alpha beta", AllowedBotIDs: allowed, ExcludedBotIDs: excluded, Limit: 20}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.SearchHistory(HistorySearchOptions{Query: "alpha beta", AllowedBotIDs: allowed, ExcludedBotIDs: excluded, Limit: 20}); err != nil {
			b.Fatal(err)
		}
	}
}
