package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageOpt20261227c_ContextReceiptRetentionAndEQP(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := time.Now().UTC().Add(-1 * time.Hour)
	for i := 0; i < contextReceiptMaxPerOwner+15; i++ {
		err := st.InsertContextReceipt(ContextReceipt{
			OwnerKind:   "session",
			OwnerID:     "sess_1",
			BotID:       "alpha",
			SessionID:   "sess_1",
			Turn:        i + 1,
			Harness:     "claude",
			ReceiptJSON: "{}",
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Second)),
		})
		if err != nil {
			t.Fatalf("InsertContextReceipt(%d): %v", i, err)
		}
	}

	var cnt, minTurn, maxTurn int
	if err := st.reader().QueryRow(`SELECT COUNT(1), MIN(turn), MAX(turn) FROM context_receipts WHERE owner_kind = 'session' AND owner_id = 'sess_1'`).Scan(&cnt, &minTurn, &maxTurn); err != nil {
		t.Fatal(err)
	}
	if cnt != contextReceiptMaxPerOwner || minTurn != 16 || maxTurn != 65 {
		t.Fatalf("expected %d newest receipts (turns 16..65), got count=%d turns=%d..%d", contextReceiptMaxPerOwner, cnt, minTurn, maxTurn)
	}

	pRows, err := st.reader().Query(`EXPLAIN QUERY PLAN DELETE FROM context_receipts WHERE owner_kind = 'session' AND owner_id = 'sess_1' AND id <= (SELECT id FROM context_receipts WHERE owner_kind = 'session' AND owner_id = 'sess_1' ORDER BY id DESC LIMIT 1 OFFSET 50)`)
	if err != nil {
		t.Fatal(err)
	}
	defer pRows.Close()
	var pParts []string
	for pRows.Next() {
		var id, parent, notused int
		var detail string
		if err := pRows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		pParts = append(pParts, detail)
	}
	prunePlan := strings.Join(pParts, " | ")
	t.Logf("EQP[context_receipts_prune]: %s", prunePlan)
	if strings.Contains(strings.ToUpper(prunePlan), "BLOOM FILTER") || !strings.Contains(prunePlan, "idx_context_receipts_owner_id") {
		t.Fatalf("unexpected context_receipts prune plan: %s", prunePlan)
	}

	rows, err := st.reader().Query(`EXPLAIN QUERY PLAN SELECT EXISTS(SELECT 1 FROM agent_deliveries WHERE target_kind = 'task' AND status = 'pending' LIMIT 1)`)
	if err != nil {
		t.Fatal(err)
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
	t.Logf("EQP[deliveries_pending_exists]: %s", plan)
}

func BenchmarkStorageOpt20261227c_InsertContextReceipt(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	base := time.Now().UTC().Add(-2 * time.Hour)
	for i := 0; i < contextReceiptMaxPerOwner; i++ {
		if err := st.InsertContextReceipt(ContextReceipt{
			OwnerKind:   "session",
			OwnerID:     "sess_bench",
			BotID:       "alpha",
			SessionID:   "sess_bench",
			Turn:        i + 1,
			Harness:     "claude",
			ReceiptJSON: `{"ok":true}`,
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Second)),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := st.InsertContextReceipt(ContextReceipt{
			OwnerKind:   "session",
			OwnerID:     "sess_bench",
			BotID:       "alpha",
			SessionID:   "sess_bench",
			Turn:        contextReceiptMaxPerOwner + i + 1,
			Harness:     "claude",
			ReceiptJSON: `{"ok":true}`,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStorageOpt20261227c_ClaimWakeupForDelivery(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	ids := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		id := fmt.Sprintf("wkp_bench_%d", i)
		ids[i] = id
		if _, err := st.CreateDeferredWakeup(DeferredWakeup{
			ID:         id,
			TargetKind: "bot",
			TargetID:   "alpha",
			WaitMode:   "all",
			FireAt:     formatFixedUTC(now.Add(-time.Minute)),
			Prompt:     "wake up",
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		w, ok, attempt, err := st.ClaimWakeupForDelivery(ids[i], 30*time.Second, "timer", now)
		if err != nil || !ok || attempt != 1 || w.ID != ids[i] {
			b.Fatalf("ClaimWakeupForDelivery failed: ok=%v attempt=%d err=%v", ok, attempt, err)
		}
	}
}
