package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestCrossHostSupersededDeduplicatesPendingAndShortWindowAndGuardsBackfill(t *testing.T) {
	t.Parallel()
	autoOff := false
	mock := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			// Turn 1 fails after recording pending cross_host_superseded divider.
			{err: errors.New("transient upstream error")},
			// Turn 2 retries cross_host_superseded -> must reuse pending divider and backfill it.
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 2 recovered", usage: harness.Usage{InputTokens: 32000, OutputTokens: 120, CacheReadTokens: 0}},
			// Turn 3 after another immediate remote handoff within 60s -> must NOT emit duplicate divider.
			{provider: "google", model: "gemini-4-neon-medium", text: "turn 3 quick handoff", usage: harness.Usage{InputTokens: 34000, OutputTokens: 120, CacheReadTokens: 0}},
		},
	}
	h, now, nowMu := newCacheTestHub(t, mock, []config.BotConfig{
		{ID: "agy-dedup", Name: "Agy Dedup", Harness: "agy", Model: "gemini-4-neon-medium"},
	}, &config.SessionContextConfig{AutoRotate: &autoOff})

	baseTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	nowMu.Lock()
	*now = baseTime
	nowMu.Unlock()

	// Seed a session whose previous turn ran on remote peer with 140K context tokens.
	sess, err := h.store.EnsureActiveSession("agy-dedup", "agy", "gemini-4-neon-medium")
	tbMustf(t, err, "EnsureActiveSession: %v")
	tbMustf(t, tbDrop1(h.store.DB().Exec(`UPDATE sessions SET turn_count = 2, runtime_session_id = '', owner_host = 'host-remote-b', last_context_tokens = 140000 WHERE id = ?`, sess.ID)), "seed session: %v")
	tbMustf(t, tbDrop1(h.store.AppendMessage(state.ChatMessage{
		BotID:                  "agy-dedup",
		SessionID:              sess.ID,
		Turn:                   2,
		Role:                   "assistant",
		From:                   "bot:agy-dedup",
		Text:                   "turn 2 on remote host",
		InputTokens:            140000,
		ContextTokens:          140000,
		FirstStepContextTokens: 140000,
		OriginHost:             "host-remote-b",
		CreatedAt:              baseTime.Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
	})), "append remote turn 2: %v")

	// Attempt 1 fails after recording the pending cross_host_superseded divider.
	_, err = h.Send(context.Background(), "agy-dedup", "attempt 1 after host switch", SendOptions{Source: "web"})
	tbFailIf(t, err == nil, "expected attempt 1 to fail")

	countCrossHostRotations := func() int {
		var n int
		tbMustf(t, h.store.DB().QueryRow(`SELECT COUNT(*) FROM context_rotations WHERE bot_id = ? AND reason = 'cross_host_superseded'`, "agy-dedup").Scan(&n), "count rotations: %v")
		return n
	}
	countCrossHostDividers := func() int {
		msgs, lErr := h.store.ListMessages("agy-dedup", 50)
		tbMustf(t, lErr, "ListMessages: %v")
		n := 0
		for _, m := range msgs {
			if m.Role == "context_rotation" && m.Rotation != nil && m.Rotation.Reason == "cross_host_superseded" {
				n++
			}
		}
		return n
	}
	tbFailIf(t, countCrossHostRotations() != 1, "expected 1 pending cross_host_superseded rotation after attempt 1, got %d", countCrossHostRotations())
	tbFailIf(t, countCrossHostDividers() != 1, "expected 1 cross_host_superseded divider after attempt 1, got %d", countCrossHostDividers())

	// Simulate an unrelated/concurrent warm turn completing while the pending cross_host_superseded exists:
	// It must NOT steal or corrupt the pending cross_host_superseded row's saved_tokens!
	h.rotationLedger().BackfillOnTurn(nil, "agy-dedup", sess.ID, "agy", false, false, nil, 138000, 138000, "", false, baseTime.Add(5*time.Second))
	var actualAfterUnrelated int
	var completedAfterUnrelated string
	tbMustf(t, h.store.DB().QueryRow(`SELECT actual_first_turn_context_tokens, completed_at FROM context_rotations WHERE bot_id = ? AND reason = 'cross_host_superseded'`, "agy-dedup").Scan(&actualAfterUnrelated, &completedAfterUnrelated), "query rotation: %v")
	tbFailIf(t, actualAfterUnrelated != 0 || completedAfterUnrelated != "", "unrelated non-cross-host turn corrupted pending cross_host_superseded: actual=%d completedAt=%q", actualAfterUnrelated, completedAfterUnrelated)

	// Simulate an earlier-started concurrent cross-host turn (turnStart < rotation.CreatedAt):
	// It must also NOT steal a later rotation's backfill!
	h.rotationLedger().BackfillOnTurn(nil, "agy-dedup", sess.ID, "agy", false, false, nil, 99000, 99000, "", true, baseTime.Add(-30*time.Second))
	tbMustf(t, h.store.DB().QueryRow(`SELECT actual_first_turn_context_tokens, completed_at FROM context_rotations WHERE bot_id = ? AND reason = 'cross_host_superseded'`, "agy-dedup").Scan(&actualAfterUnrelated, &completedAfterUnrelated), "query rotation: %v")
	tbFailIf(t, actualAfterUnrelated != 0 || completedAfterUnrelated != "", "earlier turnStart corrupted later pending cross_host_superseded: actual=%d completedAt=%q", actualAfterUnrelated, completedAfterUnrelated)

	// Attempt 2 runs 10s later -> must reuse the single pending divider (no duplicate!) and backfill 32K -> saved 108K.
	nowMu.Lock()
	*now = baseTime.Add(10 * time.Second)
	nowMu.Unlock()
	tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-dedup", "attempt 2 recovers", SendOptions{Source: "web"})), "attempt 2: %v")
	tbFailIf(t, countCrossHostRotations() != 1, "expected 1 cross_host_superseded rotation after retry (reused pending), got %d", countCrossHostRotations())
	tbFailIf(t, countCrossHostDividers() != 1, "expected 1 cross_host_superseded divider after retry, got %d", countCrossHostDividers())

	stats := tbVal(h.store.GetContextStats("agy-dedup", 30, 10))(t, "GetContextStats: %v")
	tbFailIf(t, len(stats.RecentRotations) != 1, "expected 1 completed rotation, got %+v", stats.RecentRotations)
	rot := stats.RecentRotations[0]
	tbFailIf(t, rot.Reason != "cross_host_superseded", "expected reason=cross_host_superseded, got %q", rot.Reason)
	tbFailIf(t, rot.PrevContextTokens != 140000, "expected prev=140000, got %d", rot.PrevContextTokens)
	tbFailIf(t, rot.ActualFirstTurnContextTokens != 32000, "expected actual=32000, got %d", rot.ActualFirstTurnContextTokens)
	tbFailIf(t, rot.SavedTokens != 108000, "expected saved=108000, got %d", rot.SavedTokens)

	// Rapid second host handoff 20s later (within 60s dedupe window) must NOT spam a second divider.
	nowMu.Lock()
	*now = baseTime.Add(30 * time.Second)
	nowMu.Unlock()
	tbMustf(t, tbDrop1(h.store.AppendMessage(state.ChatMessage{
		BotID:                  "agy-dedup",
		SessionID:              sess.ID,
		Turn:                   4,
		Role:                   "assistant",
		From:                   "bot:agy-dedup",
		Text:                   "rapid ping-pong turn on remote host",
		InputTokens:            145000,
		ContextTokens:          145000,
		FirstStepContextTokens: 145000,
		OriginHost:             "host-remote-b",
		CreatedAt:              baseTime.Add(25 * time.Second).Format(state.FixedWidthUTCFormat),
	})), "append rapid remote turn: %v")
	tbMustf(t, tbDrop1(h.store.DB().Exec(`UPDATE sessions SET turn_count = 4, owner_host = 'host-remote-b' WHERE id = ?`, sess.ID)), "bump session: %v")

	tbMustf(t, tbDrop1(h.Send(context.Background(), "agy-dedup", "turn 5 rapid handoff back", SendOptions{Source: "web"})), "turn 5: %v")
	tbFailIf(t, countCrossHostRotations() != 1, "expected short-window dedupe to keep 1 cross_host_superseded rotation, got %d", countCrossHostRotations())
	tbFailIf(t, countCrossHostDividers() != 1, "expected short-window dedupe to keep 1 cross_host_superseded divider, got %d", countCrossHostDividers())
}

func TestCrossHostRotationLedgerConcurrentBackfillRaceFree(t *testing.T) {
	t.Parallel()
	autoOff := false
	mock := &cacheTestHarness{kind: "agy"}
	h, _, _ := newCacheTestHub(t, mock, []config.BotConfig{
		{ID: "agy-race-bf", Name: "Agy Race BF", Harness: "agy", Model: "gemini-4-neon-medium"},
	}, &config.SessionContextConfig{AutoRotate: &autoOff})

	sess, err := h.store.EnsureActiveSession("agy-race-bf", "agy", "gemini-4-neon-medium")
	tbMustf(t, err, "EnsureActiveSession: %v")
	t0 := time.Now().UTC().Add(-10 * time.Second)
	rec, ok := h.rotationLedger().RecordOrReusePreTurnColdResetRotation(state.ContextRotationRecord{
		ID:                state.NewContextRotationID(),
		BotID:             "agy-race-bf",
		OldSessionID:      sess.ID,
		NewSessionID:      sess.ID,
		Reason:            "cross_host_superseded",
		PrevContextTokens: 150000,
		CreatedAt:         t0.Format(time.RFC3339Nano),
	}, sess.ID, 1, "", t0)
	tbFailIf(t, !ok || rec.ID == "", "expected recorded rotation")

	var wg sync.WaitGroup
	// 4 unrelated concurrent warm turns + 1 owning cross-host turn racing to backfill.
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.rotationLedger().BackfillOnTurn(nil, "agy-race-bf", sess.ID, "agy", false, false, nil, 149000, 149000, "", false, t0.Add(time.Second))
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.rotationLedger().BackfillOnTurn(nil, "agy-race-bf", sess.ID, "agy", false, false, nil, 30000, 30000, rec.ID, true, t0)
	}()
	wg.Wait()

	var actual, saved int
	tbMustf(t, h.store.DB().QueryRow(`SELECT actual_first_turn_context_tokens, saved_tokens FROM context_rotations WHERE id = ?`, rec.ID).Scan(&actual, &saved), "query backfilled row: %v")
	tbFailIf(t, actual != 30000 || saved != 120000, "expected owning turn backfill actual=30000 saved=120000, got actual=%d saved=%d", actual, saved)
}
