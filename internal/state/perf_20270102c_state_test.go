package state

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedPerf20270102cPendingCardsStore(tb testing.TB, numBots, totalMsgs int) (*Store, int) {
	tb.Helper()
	st, err := NewStore(filepath.Join(tb.TempDir(), "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	pendingCardJSON, err := json.Marshal(ChatCard{
		ID:     "crd_pending",
		Kind:   "config",
		Title:  "Pending approval card",
		Status: ChatCardStatusPending,
	})
	if err != nil {
		st.Close()
		tb.Fatal(err)
	}
	resolvedCardJSON, err := json.Marshal(ChatCard{
		ID:     "crd_resolved",
		Kind:   "config",
		Title:  "Resolved approval card",
		Status: "resolved",
	})
	if err != nil {
		st.Close()
		tb.Fatal(err)
	}

	base := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	tx, err := st.db.Begin()
	if err != nil {
		st.Close()
		tb.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(
			msg_uid, session_id, bot_id, turn, role, sender, recipient, text, card_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		st.Close()
		tb.Fatal(err)
	}

	pendingCount := 0
	for i := 0; i < totalMsgs; i++ {
		botIdx := i % numBots
		botID := fmt.Sprintf("bot_%02d", botIdx)
		sessID := fmt.Sprintf("sess_%02d", botIdx)
		uid := fmt.Sprintf("msg_%06d", i)
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))

		role := "assistant"
		cardJSON := ""
		text := "mixed payload message"
		switch {
		case i%40 == 0:
			role = "card"
			if (i/40)%3 == 0 {
				cardJSON = string(pendingCardJSON)
				pendingCount++
			} else {
				cardJSON = string(resolvedCardJSON)
			}
			text = "card message"
		case i%5 == 0:
			role = "internal"
		case i%2 == 0:
			role = "user"
		}
		if _, err := stmt.Exec(uid, sessID, botID, i/2+1, role, role, "user", text, cardJSON, ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			st.Close()
			tb.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		st.Close()
		tb.Fatal(err)
	}
	return st, pendingCount
}

func explainPerf20270102cQuery(t *testing.T, st *Store, query string, args ...any) string {
	t.Helper()
	rows, err := st.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	defer rows.Close()
	var plans []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN scan: %v", err)
		}
		plans = append(plans, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN rows: %v", err)
	}
	return strings.Join(plans, " | ")
}

func TestPerf20270102c_ListRecentPendingCardsExplain(t *testing.T) {
	st, pendingCount := seedPerf20270102cPendingCardsStore(t, 8, 12000)
	defer st.Close()

	query := `SELECT ` + messageSelectCols + ` FROM messages WHERE role = 'card' AND card_json LIKE '%"status":"pending"%' ORDER BY created_at DESC, id DESC LIMIT ?`
	plan := explainPerf20270102cQuery(t, st, query, 200)
	t.Logf("ListRecentPendingCards plan => %s", plan)
	if !strings.Contains(plan, "idx_messages_card_created") {
		t.Fatalf("expected query plan to use idx_messages_card_created, got: %s", plan)
	}
	if strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
		t.Fatalf("expected query plan to avoid TEMP B-TREE FOR ORDER BY, got: %s", plan)
	}

	cards, err := st.ListRecentPendingCards(200)
	if err != nil {
		t.Fatalf("ListRecentPendingCards: %v", err)
	}
	want := min(pendingCount, 200)
	if len(cards) != want {
		t.Fatalf("got %d pending cards, want %d", len(cards), want)
	}
	for i := 1; i < len(cards); i++ {
		if cards[i-1].CreatedAt < cards[i].CreatedAt {
			t.Fatalf("cards not ordered by created_at DESC at %d: %s < %s", i, cards[i-1].CreatedAt, cards[i].CreatedAt)
		}
	}
}

func BenchmarkPerf20270102c_ListRecentPendingCards_200(b *testing.B) {
	st, _ := seedPerf20270102cPendingCardsStore(b, 8, 12000)
	defer st.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cards, err := st.ListRecentPendingCards(200)
		if err != nil {
			b.Fatal(err)
		}
		if len(cards) == 0 {
			b.Fatal("expected pending cards")
		}
	}
}
