package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestContextRotationsStatsAndMessageFields(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	sess, err := store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	zeroRate := 0.0
	m0, err := store.AppendMessage(ChatMessage{
		BotID:         "coder",
		SessionID:     sess.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:coder",
		Text:          "cold turn",
		ContextTokens: 12000,
		CacheHitRate:  &zeroRate,
	})
	if err != nil {
		t.Fatal(err)
	}
	mNil, err := store.AppendMessage(ChatMessage{
		BotID:         "coder",
		SessionID:     sess.ID,
		Turn:          2,
		Role:          "assistant",
		From:          "bot:coder",
		Text:          "unknown telemetry turn",
		ContextTokens: 15000,
	})
	if err != nil {
		t.Fatal(err)
	}

	hitRate := 0.875
	uMsg, ok, err := store.UpdateMessageTurnMeta(mNil.ID, MessageTurnMeta{
		Tools:            []string{"Read"},
		DurationMs:       450,
		CostUSD:          0.02,
		InputTokens:      2000,
		OutputTokens:     120,
		CacheReadTokens:  14000,
		CacheWriteTokens: 1000,
		ContextTokens:    16500,
		CacheHitRate:     &hitRate,
	})
	if err != nil || !ok {
		t.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
	}
	if uMsg.ContextTokens != 16500 || uMsg.CacheHitRate == nil || *uMsg.CacheHitRate != 0.875 {
		t.Fatalf("unexpected updated turn meta: %+v", uMsg)
	}

	rot1 := ContextRotationRecord{
		ID:                  NewContextRotationID(),
		BotID:               "coder",
		OldSessionID:        sess.ID,
		NewSessionID:        "ses_new_1",
		Harness:             "claude",
		Provider:            "anthropic",
		Model:               "claude-sonnet-4-5",
		Reason:              "cache_expired",
		IdleSec:             420,
		EffectiveTTLSec:     300,
		HitProb:             0.12,
		PrevContextTokens:   50000,
		SeedMessages:        8,
		SeedChars:           6000,
		MemorySnapshotChars: 3000,
		EstSeedTokens:       13000,
		CreatedAt:           time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano),
	}
	divider, err := store.AppendMessage(ChatMessage{
		BotID:     "coder",
		SessionID: "ses_new_1",
		Turn:      0,
		Role:      "context_rotation",
		From:      "system",
		Text:      "rotation marker needle",
		Rotation:  &rot1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rot1.DividerMsgUID = divider.ID
	if _, err := store.InsertContextRotation(rot1); err != nil {
		t.Fatal(err)
	}

	searchRes, err := store.SearchHistory(HistorySearchOptions{
		Query: "rotation marker needle",
		BotID: "coder",
	})
	if err != nil {
		t.Fatal(err)
	}
	if searchRes.Total != 0 || len(searchRes.Hits) != 0 {
		t.Fatalf("expected SearchHistory to exclude context_rotation messages, got %+v", searchRes)
	}

	completed, err := store.CompleteContextRotationByNewSession("ses_new_1", 14500)
	if err != nil || completed == nil {
		t.Fatalf("CompleteContextRotationByNewSession: rec=%v err=%v", completed, err)
	}
	if completed.ActualFirstTurnContextTokens != 14500 || completed.SavedTokens != 35500 || completed.CompletedAt == "" || completed.DividerMsgUID != divider.ID {
		t.Fatalf("unexpected completed rotation: %+v", completed)
	}
	updatedDivider, ok, err := store.UpdateMessageRotation(divider.ID, *completed)
	if err != nil || !ok {
		t.Fatalf("UpdateMessageRotation: ok=%v err=%v", ok, err)
	}
	if updatedDivider.Rotation == nil || updatedDivider.Rotation.SavedTokens != 35500 || updatedDivider.Rotation.ActualFirstTurnContextTokens != 14500 {
		t.Fatalf("unexpected updated divider rotation: %+v", updatedDivider.Rotation)
	}

	msgs, err := store.ListMessages("coder", 20)
	if err != nil {
		t.Fatal(err)
	}
	var foundM0, foundDivider bool
	for _, m := range msgs {
		if m.ID == m0.ID {
			foundM0 = true
			if m.CacheHitRate == nil || *m.CacheHitRate != 0.0 || m.ContextTokens != 12000 {
				t.Fatalf("expected m0 cacheHitRate=0.0 contextTokens=12000, got %+v", m)
			}
		}
		if m.ID == divider.ID {
			foundDivider = true
			if m.Role != "context_rotation" || m.Rotation == nil || m.Rotation.SavedTokens != 35500 {
				t.Fatalf("unexpected divider in ListMessages: %+v", m)
			}
		}
	}
	if !foundM0 || !foundDivider {
		t.Fatalf("missing expected messages in ListMessages: m0=%v divider=%v", foundM0, foundDivider)
	}

	rot2 := ContextRotationRecord{
		BotID:             "helper",
		OldSessionID:      "ses_h1",
		NewSessionID:      "ses_h2",
		PrevContextTokens: 20000,
		CreatedAt:         time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339Nano),
	}
	if _, err := store.InsertContextRotation(rot2); err != nil {
		t.Fatal(err)
	}
	comp2, err := store.CompleteContextRotationByNewSession("ses_h2", 22000)
	if err != nil || comp2 == nil || comp2.SavedTokens != -2000 {
		t.Fatalf("expected honest negative saved_tokens=-2000 when actual > prev, got %+v err=%v", comp2, err)
	}

	now := time.Now().UTC()
	obsSpecs := []struct {
		botID string
		hit   bool
	}{
		{"coder", true},
		{"coder", true},
		{"helper", true},
		{"helper", false},
	}
	for i, sp := range obsSpecs {
		if _, err := store.AppendCacheWindowObservation(CacheWindowObservation{
			ProfileKey: "claude::anthropic::claude-sonnet-4-5",
			BotID:      sp.botID,
			Harness:    "claude",
			Provider:   "anthropic",
			Model:      "claude-sonnet-4-5",
			Source:     "passive",
			IdleSec:    60 * (i + 1),
			Hit:        sp.hit,
			CreatedAt:  now.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339Nano),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: "claude::anthropic::claude-sonnet-4-5",
		Harness:    "claude",
		Provider:   "anthropic",
		Model:      "claude-sonnet-4-5",
		Source:     "probe",
		IdleSec:    600,
		Hit:        false,
		CreatedAt:  now.Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}

	allStats, err := store.GetContextStats("", 30, 10)
	if err != nil {
		t.Fatal(err)
	}
	if allStats.CacheEvalCount != 4 || allStats.CacheHitCount != 3 || allStats.TotalCacheHitRate != 0.75 {
		t.Fatalf("unexpected cache hit rate stats: %+v", allStats)
	}
	if allStats.RotationCount != 2 || allStats.CompletedRotationCount != 2 || allStats.TotalSavedTokens != 33500 || allStats.AvgFirstTurnContextTokens != 18250 {
		t.Fatalf("unexpected rotation aggregate stats: %+v", allStats)
	}
	if len(allStats.RecentRotations) != 2 || allStats.RecentRotations[0].BotID != "helper" || allStats.RecentRotations[1].BotID != "coder" {
		t.Fatalf("expected newest-first recentRotations [helper, coder], got %+v", allStats.RecentRotations)
	}

	coderStats, err := store.GetContextStats("coder", 30, 10)
	if err != nil {
		t.Fatal(err)
	}
	if coderStats.RotationCount != 1 || coderStats.TotalSavedTokens != 35500 || len(coderStats.RecentRotations) != 1 ||
		coderStats.CacheEvalCount != 2 || coderStats.CacheHitCount != 2 || coderStats.TotalCacheHitRate != 1.0 {
		t.Fatalf("unexpected bot-filtered stats: %+v", coderStats)
	}

	if base := store.EmpiricalColdStartBaseTokens("coder", "claude"); base != 11500 {
		t.Fatalf("EmpiricalColdStartBaseTokens(coder) = %d, want 11500 (14500 - (6000+3000)/3)", base)
	}
}

func TestRecentContextMessagesBeforeAndDividerOrdering(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s1", Turn: 1, Role: "user", From: "user", Text: "msg 1"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s1", Turn: 1, Role: "assistant", From: "routine:daily", Text: "routine output"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s1", Turn: 1, Role: "assistant", From: "bot:b1", Text: "reply 1"})
	userA, _ := store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s2", Turn: 1, Role: "user", From: "user", Text: "msg A"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s2", Turn: 2, Role: "user", From: "user", Text: "queued future msg B"})
	divider, _ := store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s2", Turn: 0, Role: "context_rotation", From: "system", Text: ""})

	seedMsgs, err := store.RecentContextMessagesBefore("b1", 10, userA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(seedMsgs) != 2 || seedMsgs[0].Text != "msg 1" || seedMsgs[1].Text != "reply 1" {
		t.Fatalf("expected only [msg 1, reply 1] (excluding routine and future msg B), got %+v", seedMsgs)
	}

	listed, err := store.ListMessages("b1", 20)
	if err != nil {
		t.Fatal(err)
	}
	divIdx, userAIdx := -1, -1
	for i, m := range listed {
		if m.ID == divider.ID {
			divIdx = i
		}
		if m.ID == userA.ID {
			userAIdx = i
		}
	}
	if divIdx < 0 || userAIdx < 0 || divIdx >= userAIdx {
		t.Fatalf("expected rotation divider (idx=%d) before userA (idx=%d)", divIdx, userAIdx)
	}
}

func TestContextStatsEffectivenessDiagnostics(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now().UTC()
	warmFalse := false
	warmTrue := true

	if _, err := store.InsertContextRotation(ContextRotationRecord{
		BotID:                        "coder",
		OldSessionID:                 "s1",
		NewSessionID:                 "s1",
		Harness:                      "claude",
		Provider:                     "anthropic",
		Model:                        "claude-sonnet-4-6",
		Reason:                       "auto_compact",
		PrevContextTokens:            150000,
		ActualFirstTurnContextTokens: 45000,
		SavedTokens:                  105000,
		WarmHit:                      &warmFalse,
		CreatedAt:                    now.Add(-5 * time.Minute).Format(time.RFC3339Nano),
		CompletedAt:                  now.Add(-4 * time.Minute).Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InsertContextRotation(ContextRotationRecord{
		BotID:                        "coder",
		OldSessionID:                 "s1",
		NewSessionID:                 "s1",
		Harness:                      "claude",
		Provider:                     "anthropic",
		Model:                        "claude-sonnet-4-6",
		Reason:                       "auto_compact",
		PrevContextTokens:            140000,
		ActualFirstTurnContextTokens: 40000,
		SavedTokens:                  100000,
		WarmHit:                      &warmTrue,
		CreatedAt:                    now.Add(-3 * time.Minute).Format(time.RFC3339Nano),
		CompletedAt:                  now.Add(-2 * time.Minute).Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InsertContextRotation(ContextRotationRecord{
		BotID:                        "coder",
		OldSessionID:                 "s1",
		NewSessionID:                 "s2",
		Harness:                      "claude",
		Provider:                     "anthropic",
		Model:                        "claude-sonnet-4-6",
		Reason:                       "cache_expired",
		TTLSource:                    "fallback",
		IdleSec:                      350,
		EffectiveTTLSec:              300,
		PrevContextTokens:            80000,
		ActualFirstTurnContextTokens: 16000,
		SavedTokens:                  64000,
		CreatedAt:                    now.Add(-2 * time.Minute).Format(time.RFC3339Nano),
		CompletedAt:                  now.Add(-1 * time.Minute).Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRecentRotationRecalled("coder", "s2"); err != nil {
		t.Fatal(err)
	}

	if err := store.UpsertCacheWindowProfile(CacheWindowProfile{
		ProfileKey:      "claude::anthropic::claude-sonnet-4-6",
		Harness:         "claude",
		Provider:        "anthropic",
		Model:           "claude-sonnet-4-6",
		Status:          "probed",
		LowerBoundSec:   600,
		UpperBoundSec:   900,
		EstimatedTTLSec: 600,
	}); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		if _, err := store.AppendCacheWindowObservation(CacheWindowObservation{
			ProfileKey:       "claude::anthropic::claude-sonnet-4-6",
			BotID:            "coder",
			SessionID:        "s1",
			Harness:          "claude",
			Provider:         "anthropic",
			Model:            "claude-sonnet-4-6",
			Source:           "passive",
			IdleSec:          700,
			Hit:              false,
			ContextTokens:    60000,
			CacheWriteTokens: 60000,
			CreatedAt:        now.Add(-time.Duration(i+1) * time.Minute).Format(time.RFC3339Nano),
		}); err != nil {
			t.Fatal(err)
		}
	}

	stats, err := store.GetContextStats("coder", 7, 10)
	if err != nil {
		t.Fatal(err)
	}
	if stats.WarmActionCount != 2 || stats.WarmTooLateCount != 1 || stats.WarmHitRate != 0.5 {
		t.Fatalf("unexpected warm stats: actions=%d tooLate=%d hitRate=%v", stats.WarmActionCount, stats.WarmTooLateCount, stats.WarmHitRate)
	}
	if stats.PrematureRotationCount != 1 {
		t.Fatalf("expected PrematureRotationCount=1 (idle=350 < lowerBound=600), got %d", stats.PrematureRotationCount)
	}
	if stats.MissedColdTurns != 2 || stats.MissedColdTokens != 120000 {
		t.Fatalf("expected MissedColdTurns=2 MissedColdTokens=120000, got %d / %d", stats.MissedColdTurns, stats.MissedColdTokens)
	}
	if stats.PostRotationRecallCount != 1 {
		t.Fatalf("expected PostRotationRecallCount=1, got %d", stats.PostRotationRecallCount)
	}
	codes := map[string]bool{}
	for _, d := range stats.Diagnostics {
		codes[d.Code] = true
	}
	for _, want := range []string{"warm_too_late", "premature_rotations", "missed_cold_turns"} {
		if !codes[want] {
			t.Fatalf("expected diagnostic %q in %+v", want, stats.Diagnostics)
		}
	}
}
