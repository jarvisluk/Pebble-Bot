package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestPerf20261229f_ClaimAndFailWakeup(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	w, err := st.CreateDeferredWakeup(DeferredWakeup{
		TargetKind: WakeupTargetBot,
		TargetID:   "bot_w",
		WaitMode:   WakeupWaitModeAny,
		FireAt:     formatFixedUTC(now.Add(-time.Second)),
		Prompt:     "check status",
	})
	if err != nil {
		t.Fatalf("CreateWakeup: %v", err)
	}

	claimed, ok, attempt, err := st.ClaimWakeupForDelivery(w.ID, 30*time.Second, "timer", now)
	if err != nil || !ok || attempt != 1 || claimed.Status != WakeupStatusDelivering || claimed.TriggerReason != "timer" {
		t.Fatalf("ClaimWakeupForDelivery: ok=%v attempt=%d status=%q reason=%q err=%v", ok, attempt, claimed.Status, claimed.TriggerReason, err)
	}

	// Second claim while delivering must return ok=false.
	if _, ok2, _, err2 := st.ClaimWakeupForDelivery(w.ID, 30*time.Second, "timer", now); err2 != nil || ok2 {
		t.Fatalf("double claim should fail: ok=%v err=%v", ok2, err2)
	}

	// Fail once with maxAttempts=2 -> returns to pending with next_retry_at.
	terminal, nextRetry, err := st.MarkWakeupDeliveryFailed(w.ID, "transient err", 2, now)
	if err != nil || terminal || nextRetry == "" {
		t.Fatalf("MarkWakeupDeliveryFailed retry: terminal=%v nextRetry=%q err=%v", terminal, nextRetry, err)
	}
	pendingList, err := st.ListDeferredWakeups(WakeupListFilter{Status: WakeupStatusPending})
	if err != nil || len(pendingList) != 1 || pendingList[0].ID != w.ID {
		t.Fatalf("expected wakeup back in pending index/list: len=%d err=%v", len(pendingList), err)
	}

	// Re-claim after retry window and fail terminally.
	afterRetry := now.Add(10 * time.Minute)
	if _, ok3, attempt3, err3 := st.ClaimWakeupForDelivery(w.ID, 30*time.Second, "retry", afterRetry); err3 != nil || !ok3 || attempt3 != 2 {
		t.Fatalf("re-claim: ok=%v attempt=%d err=%v", ok3, attempt3, err3)
	}
	terminal2, nextRetry2, err := st.MarkWakeupDeliveryFailed(w.ID, "fatal err", 2, afterRetry)
	if err != nil || !terminal2 || nextRetry2 != "" {
		t.Fatalf("MarkWakeupDeliveryFailed terminal: terminal=%v nextRetry=%q err=%v", terminal2, nextRetry2, err)
	}
	// Failing again when no longer 'delivering' must not re-add to pending index.
	if terminal3, _, err3 := st.MarkWakeupDeliveryFailed(w.ID, "late err", 5, afterRetry); err3 != nil || terminal3 {
		t.Fatalf("MarkWakeupDeliveryFailed non-delivering: terminal=%v err=%v", terminal3, err3)
	}
	if pendingAfter, _ := st.ListDeferredWakeups(WakeupListFilter{Status: WakeupStatusPending}); len(pendingAfter) != 0 {
		t.Fatalf("failed wakeup must not reappear in pending list: got %d", len(pendingAfter))
	}
}

func TestPerf20261229f_CompleteContextRotation(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_r", "claude", "claude-sonnet-4")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_r",
		Turn:      1,
		Role:      "context_rotation",
		Text:      "rotation divider",
		CreatedAt: formatFixedUTC(time.Now().UTC()),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := ContextRotationRecord{
		ID:                "rot_perf_1",
		BotID:             "bot_r",
		OldSessionID:      "ses_old",
		NewSessionID:      sess.SessionID,
		Reason:            "ttl_expired",
		PrevContextTokens: 50000,
		DividerMsgUID:     msg.ID,
		CreatedAt:         formatFixedUTC(time.Now().UTC()),
	}
	if _, err := st.InsertContextRotation(rec); err != nil {
		t.Fatalf("RecordContextRotation: %v", err)
	}

	got, err := st.CompleteContextRotationByNewSession(sess.SessionID, 12000)
	if err != nil || got == nil || got.SavedTokens != 38000 || got.ActualFirstTurnContextTokens != 12000 || got.CompletedAt == "" {
		t.Fatalf("CompleteContextRotationByNewSession: got=%+v err=%v", got, err)
	}
	// Already completed -> returns nil, nil.
	if again, err := st.CompleteContextRotationByNewSession(sess.SessionID, 10000); err != nil || again != nil {
		t.Fatalf("second CompleteContextRotationByNewSession should return nil: got=%+v err=%v", again, err)
	}

	got.SavedTokens = 39000
	updatedMsg, ok, err := st.CompleteContextRotationAndDivider(got.ID, msg.ID, *got)
	if err != nil || !ok || updatedMsg.Rotation == nil || updatedMsg.Rotation.SavedTokens != 39000 {
		t.Fatalf("CompleteContextRotationAndDivider: ok=%v msg=%+v err=%v", ok, updatedMsg.Rotation, err)
	}
	if _, ok2, err2 := st.CompleteContextRotationAndDivider(got.ID, "missing_uid", *got); err2 != nil || ok2 {
		t.Fatalf("CompleteContextRotationAndDivider missing uid: ok=%v err=%v", ok2, err2)
	}
}

func BenchmarkPerf20261229f_ClaimWakeupForDelivery(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	ids := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		w, err := st.CreateDeferredWakeup(DeferredWakeup{
			TargetKind: WakeupTargetBot,
			TargetID:   fmt.Sprintf("bot_%d", i%16),
			WaitMode:   WakeupWaitModeAny,
			FireAt:     formatFixedUTC(now.Add(-time.Second)),
			Prompt:     "wake up for benchmark",
		})
		if err != nil {
			b.Fatal(err)
		}
		ids[i] = w.ID
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, _, err := st.ClaimWakeupForDelivery(ids[i], 30*time.Second, "timer", now); err != nil || !ok {
			b.Fatalf("ClaimWakeupForDelivery failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPerf20261229f_MarkWakeupDeliveryFailedRetry(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	w, err := st.CreateDeferredWakeup(DeferredWakeup{
		TargetKind: WakeupTargetBot,
		TargetID:   "bot_retry",
		WaitMode:   WakeupWaitModeAny,
		FireAt:     formatFixedUTC(now.Add(-time.Second)),
		Prompt:     "retry benchmark",
	})
	if err != nil {
		b.Fatal(err)
	}
	if _, ok, _, err := st.ClaimWakeupForDelivery(w.ID, 30*time.Second, "timer", now); err != nil || !ok {
		b.Fatalf("initial claim failed: ok=%v err=%v", ok, err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.db.Exec(`UPDATE deferred_wakeups SET status = ? WHERE id = ?`, WakeupStatusDelivering, w.ID); err != nil {
			b.Fatal(err)
		}
		if terminal, _, err := st.MarkWakeupDeliveryFailed(w.ID, "transient", 1_000_000, now); err != nil || terminal {
			b.Fatalf("MarkWakeupDeliveryFailed failed: terminal=%v err=%v", terminal, err)
		}
	}
}

func BenchmarkPerf20261229f_CompleteContextRotationByNewSession(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	now := formatFixedUTC(time.Now().UTC())
	sessionIDs := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		sid := fmt.Sprintf("ses_rot_%d", i)
		sessionIDs[i] = sid
		if _, err := st.InsertContextRotation(ContextRotationRecord{
			ID:                fmt.Sprintf("rot_%d", i),
			BotID:             "bot_rot",
			OldSessionID:      "ses_old",
			NewSessionID:      sid,
			Reason:            "ttl_expired",
			PrevContextTokens: 50000,
			CreatedAt:         now,
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec, err := st.CompleteContextRotationByNewSession(sessionIDs[i], 12000)
		if err != nil || rec == nil {
			b.Fatalf("CompleteContextRotationByNewSession failed: rec=%v err=%v", rec, err)
		}
	}
}

func BenchmarkPerf20261229f_CompleteContextRotationAndDivider(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_div", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	now := formatFixedUTC(time.Now().UTC())
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_div",
		Turn:      1,
		Role:      "context_rotation",
		Text:      "rotation divider",
		CreatedAt: now,
	})
	if err != nil {
		b.Fatal(err)
	}
	rec := ContextRotationRecord{
		ID:                           "rot_div_1",
		BotID:                        "bot_div",
		OldSessionID:                 "ses_old",
		NewSessionID:                 sess.SessionID,
		Reason:                       "ttl_expired",
		PrevContextTokens:            50000,
		ActualFirstTurnContextTokens: 12000,
		SavedTokens:                  38000,
		DividerMsgUID:                msg.ID,
		CompletedAt:                  now,
		CreatedAt:                    now,
	}
	if _, err := st.InsertContextRotation(rec); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec.SavedTokens = 30000 + i
		if _, ok, err := st.CompleteContextRotationAndDivider(rec.ID, msg.ID, rec); err != nil || !ok {
			b.Fatalf("CompleteContextRotationAndDivider failed: ok=%v err=%v", ok, err)
		}
	}
}
