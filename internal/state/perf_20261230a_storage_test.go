package state

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestPerf20261230a_MarkMessagesBotRead(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_a", "claude", "claude-sonnet-4")
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := st.EnsureActiveSession("bot_b", "claude", "claude-sonnet-4")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	m1, err := st.AppendMessage(ChatMessage{SessionID: sess.SessionID, BotID: "bot_a", Turn: 1, Role: "user", Text: "one", CreatedAt: formatFixedUTC(now)})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := st.AppendMessage(ChatMessage{SessionID: sessB.SessionID, BotID: "bot_b", Turn: 1, Role: "user", Text: "two", CreatedAt: formatFixedUTC(now.Add(time.Second))})
	if err != nil {
		t.Fatal(err)
	}
	m3, err := st.AppendMessage(ChatMessage{SessionID: sess.SessionID, BotID: "bot_a", Turn: 2, Role: "user", Text: "three", CreatedAt: formatFixedUTC(now.Add(2 * time.Second))})
	if err != nil {
		t.Fatal(err)
	}

	// Single-ID path marks m1 and returns the full updated message.
	_, vABefore := st.BotMessageVersion("bot_a")
	readAt1 := formatFixedUTC(now.Add(10 * time.Second))
	gotSingle, err := st.MarkMessagesBotRead([]string{m1.ID}, readAt1)
	if err != nil {
		t.Fatalf("MarkMessagesBotRead single: %v", err)
	}
	if len(gotSingle) != 1 || gotSingle[0].ID != m1.ID || gotSingle[0].BotReadAt != readAt1 || gotSingle[0].Text != "one" {
		t.Fatalf("unexpected single result: %+v", gotSingle)
	}
	if _, vAAfter := st.BotMessageVersion("bot_a"); vAAfter <= vABefore {
		t.Fatalf("expected bot_a message version bump")
	}

	// Re-marking already-read single ID returns empty slice without error.
	gotAgain, err := st.MarkMessagesBotRead([]string{m1.ID}, formatFixedUTC(now.Add(20*time.Second)))
	if err != nil || len(gotAgain) != 0 {
		t.Fatalf("expected no update on already-read single ID: got=%+v err=%v", gotAgain, err)
	}

	// Batch path preserves input order [m3, m2], skips already-read m1, deduplicates m3,
	// ignores missing ID, and bumps both bot_a and bot_b message versions.
	_, vABefore = st.BotMessageVersion("bot_a")
	_, vBBefore := st.BotMessageVersion("bot_b")
	readAt2 := formatFixedUTC(now.Add(30 * time.Second))
	gotBatch, err := st.MarkMessagesBotRead([]string{m3.ID, m1.ID, "missing_uid", m2.ID, m3.ID}, readAt2)
	if err != nil {
		t.Fatalf("MarkMessagesBotRead batch: %v", err)
	}
	if len(gotBatch) != 2 {
		t.Fatalf("expected 2 updated messages, got %d: %+v", len(gotBatch), gotBatch)
	}
	if gotBatch[0].ID != m3.ID || gotBatch[0].BotReadAt != readAt2 || gotBatch[0].Text != "three" {
		t.Fatalf("batch[0] mismatch: %+v", gotBatch[0])
	}
	if gotBatch[1].ID != m2.ID || gotBatch[1].BotReadAt != readAt2 || gotBatch[1].Text != "two" {
		t.Fatalf("batch[1] mismatch: %+v", gotBatch[1])
	}
	_, vAAfter := st.BotMessageVersion("bot_a")
	_, vBAfter := st.BotMessageVersion("bot_b")
	if vAAfter <= vABefore || vBAfter <= vBBefore {
		t.Fatalf("expected version bumps for both bot_a and bot_b")
	}

	// Batch where all IDs are already read returns empty slice.
	gotNone, err := st.MarkMessagesBotRead([]string{m1.ID, m2.ID, m3.ID}, formatFixedUTC(now.Add(40*time.Second)))
	if err != nil || len(gotNone) != 0 {
		t.Fatalf("expected no updates when all read: got=%+v err=%v", gotNone, err)
	}
}

func TestPerf20261230a_UpdateMessageCardAndNextStepsCacheMiss(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_c", "claude", "claude-sonnet-4")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_c",
		Turn:      1,
		Role:      "assistant",
		Text:      "card host",
		CreatedAt: formatFixedUTC(time.Now().UTC()),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Ensure cache miss.
	st.interactiveMsgMu.Lock()
	delete(st.interactiveMsgCache, msg.ID)
	st.interactiveMsgMu.Unlock()

	card := ChatCard{Kind: "approval", Title: "Approve deploy"}
	updated, ok, err := st.UpdateMessageCard(msg.ID, card)
	if err != nil || !ok {
		t.Fatalf("UpdateMessageCard cache miss: ok=%v err=%v", ok, err)
	}
	if updated.ID != msg.ID || updated.Text != "card host" || updated.Card == nil || updated.Card.Title != "Approve deploy" {
		t.Fatalf("unexpected UpdateMessageCard result: %+v", updated)
	}
	if _, okMissing, errMissing := st.UpdateMessageCard("missing_uid", card); errMissing != nil || okMissing {
		t.Fatalf("UpdateMessageCard missing: ok=%v err=%v", okMissing, errMissing)
	}

	// Clear cache again for UpdateMessageNextSteps miss.
	st.interactiveMsgMu.Lock()
	delete(st.interactiveMsgCache, msg.ID)
	st.interactiveMsgMu.Unlock()

	ns := &NextStepCard{
		Title: "Follow up",
		Options: []NextStepOption{
			{ID: "opt_1", Label: "Continue", Prompt: "Go ahead"},
		},
	}
	updatedNS, err := st.UpdateMessageNextSteps(msg.ID, ns)
	if err != nil {
		t.Fatalf("UpdateMessageNextSteps cache miss: %v", err)
	}
	if updatedNS.ID != msg.ID || updatedNS.Card == nil || updatedNS.NextSteps == nil || updatedNS.NextSteps.Title != "Follow up" {
		t.Fatalf("unexpected UpdateMessageNextSteps result: %+v", updatedNS)
	}
	if _, errMissing := st.UpdateMessageNextSteps("missing_uid", ns); !errors.Is(errMissing, sql.ErrNoRows) {
		t.Fatalf("UpdateMessageNextSteps missing: expected ErrNoRows, got %v", errMissing)
	}
}

func TestPerf20261230a_SweepExpiredWakeupLeases(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	past := formatFixedUTC(now.Add(-time.Minute))
	future := formatFixedUTC(now.Add(10 * time.Minute))

	wRetry, err := st.CreateDeferredWakeup(DeferredWakeup{
		TargetKind: WakeupTargetBot,
		TargetID:   "bot_sw",
		WaitMode:   WakeupWaitModeAny,
		FireAt:     past,
		Prompt:     "retry me",
	})
	if err != nil {
		t.Fatal(err)
	}
	wFail, err := st.CreateDeferredWakeup(DeferredWakeup{
		TargetKind: WakeupTargetBot,
		TargetID:   "bot_sw",
		WaitMode:   WakeupWaitModeAny,
		FireAt:     past,
		Prompt:     "fail me",
	})
	if err != nil {
		t.Fatal(err)
	}
	wActive, err := st.CreateDeferredWakeup(DeferredWakeup{
		TargetKind: WakeupTargetBot,
		TargetID:   "bot_sw",
		WaitMode:   WakeupWaitModeAny,
		FireAt:     past,
		Prompt:     "still leased",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, ok, _, err := st.ClaimWakeupForDelivery(wRetry.ID, 10*time.Second, "timer", now.Add(-time.Minute)); err != nil || !ok {
		t.Fatalf("claim wRetry: ok=%v err=%v", ok, err)
	}
	if _, ok, _, err := st.ClaimWakeupForDelivery(wFail.ID, 10*time.Second, "timer", now.Add(-time.Minute)); err != nil || !ok {
		t.Fatalf("claim wFail: ok=%v err=%v", ok, err)
	}
	// Bump wFail attempt_count to maxAttempts=2 so sweep marks it failed.
	if _, err := st.db.Exec(`UPDATE deferred_wakeups SET attempt_count = 2 WHERE id = ?`, wFail.ID); err != nil {
		t.Fatal(err)
	}
	// Keep wActive lease in the future.
	if _, ok, _, err := st.ClaimWakeupForDelivery(wActive.ID, 10*time.Minute, "timer", now); err != nil || !ok {
		t.Fatalf("claim wActive: ok=%v err=%v", ok, err)
	}
	if _, err := st.db.Exec(`UPDATE deferred_wakeups SET lease_until = ? WHERE id = ?`, future, wActive.ID); err != nil {
		t.Fatal(err)
	}

	n, err := st.SweepExpiredWakeupLeases(now, 2)
	if err != nil {
		t.Fatalf("SweepExpiredWakeupLeases: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 swept rows (1 failed + 1 pending), got %d", n)
	}

	statusFail, _, _, lastErr, _, err := st.GetWakeupAttemptInfo(wFail.ID)
	if err != nil || statusFail != WakeupStatusFailed || lastErr == "" {
		t.Fatalf("wFail unexpected: status=%q lastErr=%q err=%v", statusFail, lastErr, err)
	}
	statusRetry, _, leaseRetry, _, nextRetry, err := st.GetWakeupAttemptInfo(wRetry.ID)
	if err != nil || statusRetry != WakeupStatusPending || leaseRetry != "" || nextRetry == "" {
		t.Fatalf("wRetry unexpected: status=%q lease=%q nextRetry=%q err=%v", statusRetry, leaseRetry, nextRetry, err)
	}
	statusActive, _, _, _, _, err := st.GetWakeupAttemptInfo(wActive.ID)
	if err != nil || statusActive != WakeupStatusDelivering {
		t.Fatalf("wActive unexpected: status=%q err=%v", statusActive, err)
	}

	// Verify wRetry is back in the in-memory pending index and wFail is not.
	pending, err := st.ListDeferredWakeups(WakeupListFilter{Status: WakeupStatusPending})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ID != wRetry.ID {
		t.Fatalf("expected only wRetry in pending list, got %+v", pending)
	}
}

func BenchmarkPerf20261230a_MarkMessagesBotReadBatch(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	sess, err := st.EnsureActiveSession("bot_b", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	ids := make([]string, 20)
	for i := range ids {
		m, err := st.AppendMessage(ChatMessage{
			SessionID: sess.SessionID,
			BotID:     "bot_b",
			Turn:      i + 1,
			Role:      "user",
			Text:      fmt.Sprintf("benchmark message %d", i),
			CreatedAt: formatFixedUTC(now.Add(time.Duration(i) * time.Second)),
		})
		if err != nil {
			b.Fatal(err)
		}
		ids[i] = m.ID
	}
	readAt := formatFixedUTC(now.Add(time.Minute))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.db.Exec(`UPDATE messages SET bot_read_at = '' WHERE bot_id = 'bot_b'`); err != nil {
			b.Fatal(err)
		}
		got, err := st.MarkMessagesBotRead(ids, readAt)
		if err != nil || len(got) != len(ids) {
			b.Fatalf("MarkMessagesBotRead: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkPerf20261230a_MarkMessagesBotReadSingle(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	sess, err := st.EnsureActiveSession("bot_s", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	m, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_s",
		Turn:      1,
		Role:      "user",
		Text:      "single benchmark message",
		CreatedAt: formatFixedUTC(now),
	})
	if err != nil {
		b.Fatal(err)
	}
	ids := []string{m.ID}
	readAt := formatFixedUTC(now.Add(time.Minute))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.db.Exec(`UPDATE messages SET bot_read_at = '' WHERE msg_uid = ?`, m.ID); err != nil {
			b.Fatal(err)
		}
		got, err := st.MarkMessagesBotRead(ids, readAt)
		if err != nil || len(got) != 1 {
			b.Fatalf("MarkMessagesBotRead: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkPerf20261230a_UpdateMessageCardCacheMiss(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	sess, err := st.EnsureActiveSession("bot_card", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	m, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_card",
		Turn:      1,
		Role:      "assistant",
		Text:      "card message",
		CreatedAt: formatFixedUTC(time.Now().UTC()),
	})
	if err != nil {
		b.Fatal(err)
	}
	card := ChatCard{Kind: "approval", Title: "Approve deploy"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.interactiveMsgMu.Lock()
		delete(st.interactiveMsgCache, m.ID)
		st.interactiveMsgMu.Unlock()
		if _, ok, err := st.UpdateMessageCard(m.ID, card); err != nil || !ok {
			b.Fatalf("UpdateMessageCard: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPerf20261230a_SweepExpiredWakeupLeases(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC().Truncate(time.Second)
	past := formatFixedUTC(now.Add(-time.Minute))
	for i := 0; i < 200; i++ {
		if _, err := st.CreateDeferredWakeup(DeferredWakeup{
			TargetKind: WakeupTargetBot,
			TargetID:   fmt.Sprintf("bot_%d", i%10),
			WaitMode:   WakeupWaitModeAny,
			FireAt:     formatFixedUTC(now.Add(time.Duration(i+10) * time.Minute)),
			Prompt:     "pending wakeup",
		}); err != nil {
			b.Fatal(err)
		}
	}
	expiredIDs := make([]string, 3)
	for i := range expiredIDs {
		w, err := st.CreateDeferredWakeup(DeferredWakeup{
			TargetKind: WakeupTargetBot,
			TargetID:   "bot_exp",
			WaitMode:   WakeupWaitModeAny,
			FireAt:     past,
			Prompt:     "expired wakeup",
		})
		if err != nil {
			b.Fatal(err)
		}
		expiredIDs[i] = w.ID
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, id := range expiredIDs {
			if _, err := st.db.Exec(`UPDATE deferred_wakeups SET status = ?, lease_until = ?, attempt_count = 1 WHERE id = ?`, WakeupStatusDelivering, past, id); err != nil {
				b.Fatal(err)
			}
		}
		n, err := st.SweepExpiredWakeupLeases(now, 3)
		if err != nil || n != int64(len(expiredIDs)) {
			b.Fatalf("SweepExpiredWakeupLeases: n=%d err=%v", n, err)
		}
	}
}
