package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestContextRotationsStatsAndMessageFields(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer store.Close()
	sess, err := store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5")
	tbMust(t, err)
	zeroRate := 0.0
	m0, err := store.AppendMessage(ChatMessage{BotID: "coder", SessionID: sess.ID, Turn: 1, Role: "assistant", From: "bot:coder", Text: "cold turn", DurationMs: 12000, GenerationDurationMs: 3200, ContextTokens: 12000, CacheHitRate: &zeroRate})
	tbMust(t, err)
	mNil, err := store.AppendMessage(ChatMessage{BotID: "coder", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:coder", Text: "unknown telemetry turn", ContextTokens: 15000})
	tbMust(t, err)
	hitRate := 0.875
	uMsg, ok, err := store.UpdateMessageTurnMeta(mNil.ID, MessageTurnMeta{Tools: []string{"Read"}, DurationMs: 4500, GenerationDurationMs: 1250, CostUSD: 0.02, InputTokens: 2000, OutputTokens: 120, CacheReadTokens: 14000, CacheWriteTokens: 1000, ContextTokens: 16500, CacheHitRate: &hitRate})
	tbFailIf(t, err != nil || !ok, "UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
	tbFailIf(t, uMsg.ContextTokens != 16500 || uMsg.GenerationDurationMs != 1250 || uMsg.CacheHitRate == nil || *uMsg.CacheHitRate != 0.875, "unexpected updated turn meta: %+v", uMsg)
	rot1 := ContextRotationRecord{ID: NewContextRotationID(), BotID: "coder", OldSessionID: sess.ID, NewSessionID: "ses_new_1", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", Reason: "cache_expired", IdleSec: 420, EffectiveTTLSec: 300, HitProb: 0.12, PrevContextTokens: 50000, SeedMessages: 8, SeedChars: 6000, MemorySnapshotChars: 3000, EstSeedTokens: 13000, CreatedAt: time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)}
	divider, err := store.AppendMessage(ChatMessage{BotID: "coder", SessionID: "ses_new_1", Turn: 0, Role: "context_rotation", From: "system", Text: "rotation marker needle", Rotation: &rot1})
	tbMust(t, err)
	rot1.DividerMsgUID = divider.ID
	tbMust(t, tbDrop1(store.InsertContextRotation(rot1)))
	searchRes, err := store.SearchHistory(HistorySearchOptions{Query: "rotation marker needle", BotID: "coder"})
	tbMust(t, err)
	tbFailIf(t, searchRes.Total != 0 || len(searchRes.Hits) != 0, "expected SearchHistory to exclude context_rotation messages, got %+v", searchRes)
	completed, err := store.CompleteContextRotationByNewSession("ses_new_1", 14500)
	tbFailIf(t, err != nil || completed == nil, "CompleteContextRotationByNewSession: rec=%v err=%v", completed, err)
	tbFailIf(t, completed.ActualFirstTurnContextTokens != 14500 || completed.SavedTokens != 35500 || completed.CompletedAt == "" || completed.DividerMsgUID != divider.ID, "unexpected completed rotation: %+v", completed)
	updatedDivider, ok, err := store.UpdateMessageRotation(divider.ID, *completed)
	tbFailIf(t, err != nil || !ok, "UpdateMessageRotation: ok=%v err=%v", ok, err)
	tbFailIf(t, updatedDivider.Rotation == nil || updatedDivider.Rotation.SavedTokens != 35500 || updatedDivider.Rotation.ActualFirstTurnContextTokens != 14500, "unexpected updated divider rotation: %+v", updatedDivider.Rotation)
	msgs, err := store.ListMessages("coder", 20)
	tbMust(t, err)
	var foundM0, foundDivider bool
	for _, m := range msgs {
		if m.ID == m0.ID {
			foundM0 = true
			tbFailIf(t, m.CacheHitRate == nil || *m.CacheHitRate != 0.0 || m.ContextTokens != 12000 || m.GenerationDurationMs != 3200, "expected m0 cacheHitRate=0.0 contextTokens=12000 generationDurationMs=3200, got %+v", m)
		}
		if m.ID == divider.ID {
			foundDivider = true
			tbFailIf(t, m.Role != "context_rotation" || m.Rotation == nil || m.Rotation.SavedTokens != 35500, "unexpected divider in ListMessages: %+v", m)
		}
	}
	tbFailIf(t, !foundM0 || !foundDivider, "missing expected messages in ListMessages: m0=%v divider=%v", foundM0, foundDivider)
	rot2 := ContextRotationRecord{BotID: "helper", OldSessionID: "ses_h1", NewSessionID: "ses_h2", PrevContextTokens: 20000, CreatedAt: time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339Nano)}
	tbMust(t, tbDrop1(store.InsertContextRotation(rot2)))
	comp2, err := store.CompleteContextRotationByNewSession("ses_h2", 22000)
	tbFailIf(t, err != nil || comp2 == nil || comp2.SavedTokens != -2000, "expected honest negative saved_tokens=-2000 when actual > prev, got %+v err=%v", comp2, err)
	now := time.Now().UTC()
	obsSpecs := []struct {
		botID string
		hit   bool
	}{{"coder", true}, {"coder", true}, {"helper", true}, {"helper", false}}
	for i, sp := range obsSpecs {
		tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{ProfileKey: "claude::anthropic::claude-sonnet-4-5", BotID: sp.botID, Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", Source: "passive", IdleSec: 60 * (i + 1), Hit: sp.hit, CreatedAt: now.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339Nano)})))
	}
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{ProfileKey: "claude::anthropic::claude-sonnet-4-5", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", Source: "probe", IdleSec: 600, Hit: false, CreatedAt: now.Format(time.RFC3339Nano)})))
	allStats := tbVal(store.GetContextStats("", 30, 10))(t)
	tbFailIf(t, allStats.CacheEvalCount != 4 || allStats.CacheHitCount != 3 || allStats.TotalCacheHitRate != 0.75, "unexpected cache hit rate stats: %+v", allStats)
	tbFailIf(t, allStats.RotationCount != 2 || allStats.CompletedRotationCount != 2 || allStats.TotalSavedTokens != 33500 || allStats.AvgFirstTurnContextTokens != 18250, "unexpected rotation aggregate stats: %+v", allStats)
	tbLazyF(t, len(allStats.RecentRotations) != 2 || allStats.RecentRotations[0].BotID != "helper" || allStats.RecentRotations[1].BotID != "coder", "expected newest-first recentRotations [helper, coder], got %+v", func() []any { return []any{allStats.RecentRotations} })
	coderStats := tbVal(store.GetContextStats("coder", 30, 10))(t)
	tbFailIf(t, coderStats.RotationCount != 1 || coderStats.TotalSavedTokens != 35500 || len(coderStats.RecentRotations) != 1 || coderStats.CacheEvalCount != 2 || coderStats.CacheHitCount != 2 || coderStats.TotalCacheHitRate != 1.0, "unexpected bot-filtered stats: %+v", coderStats)
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("coder", "claude"), 11500, "EmpiricalColdStartBaseTokens(coder) = %d, want 11500 (14500 - (6000+3000)/3)")
}
func TestRecentContextMessagesBeforeAndDividerOrdering(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()
	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s1", Turn: 1, Role: "user", From: "user", Text: "msg 1"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s1", Turn: 1, Role: "assistant", From: "routine:daily", Text: "routine output"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s1", Turn: 1, Role: "assistant", From: "bot:b1", Text: "reply 1"})
	userA, _ := store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s2", Turn: 1, Role: "user", From: "user", Text: "msg A"})
	_, _ = store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s2", Turn: 2, Role: "user", From: "user", Text: "queued future msg B"})
	divider, _ := store.AppendMessage(ChatMessage{BotID: "b1", SessionID: "s2", Turn: 0, Role: "context_rotation", From: "system", Text: ""})
	seedMsgs := tbVal(store.RecentContextMessagesBefore("b1", 10, userA.ID))(t)
	tbFailIf(t, len(seedMsgs) != 2 || seedMsgs[0].Text != "msg 1" || seedMsgs[1].Text != "reply 1", "expected only [msg 1, reply 1] (excluding routine and future msg B), got %+v", seedMsgs)
	listed, divIdx, userAIdx := tbVal(store.ListMessages("b1", 20))(t), -1, -1
	for i, m := range listed {
		tbIf(m.ID == divider.ID, func() { divIdx = i })
		tbIf(m.ID == userA.ID, func() { userAIdx = i })
	}
	tbFailIf(t, divIdx < 0 || userAIdx < 0 || divIdx >= userAIdx, "expected rotation divider (idx=%d) before userA (idx=%d)", divIdx, userAIdx)
}
func TestContextStatsEffectivenessDiagnostics(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()
	now, warmFalse, warmTrue := time.Now().UTC(), false, true
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{BotID: "coder", OldSessionID: "s1", NewSessionID: "s1", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6", Reason: "auto_compact", PrevContextTokens: 150000, ActualFirstTurnContextTokens: 45000, SavedTokens: 105000, WarmHit: &warmFalse, CreatedAt: now.Add(-5 * time.Minute).Format(time.RFC3339Nano), CompletedAt: now.Add(-4 * time.Minute).Format(time.RFC3339Nano)})))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{BotID: "coder", OldSessionID: "s1", NewSessionID: "s1", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6", Reason: "auto_compact", PrevContextTokens: 140000, ActualFirstTurnContextTokens: 40000, SavedTokens: 100000, WarmHit: &warmTrue, CreatedAt: now.Add(-3 * time.Minute).Format(time.RFC3339Nano), CompletedAt: now.Add(-2 * time.Minute).Format(time.RFC3339Nano)})))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{BotID: "coder", OldSessionID: "s1", NewSessionID: "s2", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6", Reason: "cache_expired", TTLSource: "fallback", IdleSec: 350, EffectiveTTLSec: 300, PrevContextTokens: 80000, ActualFirstTurnContextTokens: 16000, SavedTokens: 64000, CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339Nano), CompletedAt: now.Add(-1 * time.Minute).Format(time.RFC3339Nano)})))
	tbMust(t, store.MarkRecentRotationRecalled("coder", "s2"))
	tbMust(t, store.UpsertCacheWindowProfile(CacheWindowProfile{ProfileKey: "claude::anthropic::claude-sonnet-4-6", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6", Status: "probed", LowerBoundSec: 600, UpperBoundSec: 900, EstimatedTTLSec: 600}))
	for i := 0; i < 2; i++ {
		tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{ProfileKey: "claude::anthropic::claude-sonnet-4-6", BotID: "coder", SessionID: "s1", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6", Source: "passive", IdleSec: 700, Hit: false, ContextTokens: 60000, CacheWriteTokens: 60000, CreatedAt: now.Add(-time.Duration(i+1) * time.Minute).Format(time.RFC3339Nano)})))
	}
	stats := tbVal(store.GetContextStats("coder", 7, 10))(t)
	tbFailIf(t, stats.WarmActionCount != 2 || stats.WarmTooLateCount != 1 || stats.WarmHitRate != 0.5, "unexpected warm stats: actions=%d tooLate=%d hitRate=%v", stats.WarmActionCount, stats.WarmTooLateCount, stats.WarmHitRate)
	tbFailIf(t, stats.PrematureRotationCount != 1, "expected PrematureRotationCount=1 (idle=350 < lowerBound=600), got %d", stats.PrematureRotationCount)
	tbFailIf(t, stats.MissedColdTurns != 2 || stats.MissedColdTokens != 120000, "expected MissedColdTurns=2 MissedColdTokens=120000, got %d / %d", stats.MissedColdTurns, stats.MissedColdTokens)
	tbFailIf(t, stats.PostRotationRecallCount != 1, "expected PostRotationRecallCount=1, got %d", stats.PostRotationRecallCount)
	codes := map[string]bool{}
	for _, d := range stats.Diagnostics {
		codes[d.Code] = true
	}
	for _, want := range []string{"warm_too_late", "premature_rotations", "missed_cold_turns"} {
		tbLazyF(t, !codes[want], "expected diagnostic %q in %+v", func() []any { return []any{want, stats.Diagnostics} })
	}
}

func TestContextStatsMissedColdTurnsRespectsProfileLowerBound(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	now := time.Now().UTC()
	neonKey := "agy::google::gemini-4-neon-medium"
	hydroKey := "agy::google::gemini-4-hydrogen-medium"
	codexKey := "codex::openai::gpt-5.4"

	tbMust(t, store.UpsertCacheWindowProfile(CacheWindowProfile{
		ProfileKey:      neonKey,
		Harness:         "agy",
		Provider:        "google",
		Model:           "gemini-4-neon-medium",
		Status:          "learning",
		LowerBoundSec:   296,
		EstimatedTTLSec: 3600,
	}))
	tbMust(t, store.UpsertCacheWindowProfile(CacheWindowProfile{
		ProfileKey:      hydroKey,
		Harness:         "agy",
		Provider:        "google",
		Model:           "gemini-4-hydrogen-medium",
		Status:          "learning",
		LowerBoundSec:   0,
		EstimatedTTLSec: 300,
	}))

	// 1. idle_sec (68) < lower_bound_sec (296): excluded from MissedColdTurns / MissedColdTokens.
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: neonKey, BotID: "bot-hot-miss", SessionID: "s1", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		Source: "passive", IdleSec: 68, Hit: false, ContextTokens: 60000, CreatedAt: now.Add(-4 * time.Minute).Format(time.RFC3339Nano),
	})))
	// 2. idle_sec (300) >= lower_bound_sec (296): counted.
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: neonKey, BotID: "bot-mixed", SessionID: "s2", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		Source: "passive", IdleSec: 300, Hit: false, ContextTokens: 50000, CreatedAt: now.Add(-3 * time.Minute).Format(time.RFC3339Nano),
	})))
	// 3. No profile row (p.lower_bound_sec IS NULL): counted.
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: codexKey, BotID: "bot-mixed", SessionID: "s3", Harness: "codex", Provider: "openai", Model: "gpt-5.4",
		Source: "passive", IdleSec: 120, Hit: false, ContextTokens: 40000, CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339Nano),
	})))
	// 4. Profile with lower_bound_sec <= 0: counted.
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: hydroKey, BotID: "bot-mixed", SessionID: "s4", Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-medium",
		Source: "passive", IdleSec: 100, Hit: false, ContextTokens: 30000, CreatedAt: now.Add(-1 * time.Minute).Format(time.RFC3339Nano),
	})))

	hotOnly := tbVal(store.GetContextStats("bot-hot-miss", 7, 10))(t)
	tbFailIf(t, hotOnly.CacheEvalCount != 1 || hotOnly.MissedColdTurns != 0 || hotOnly.MissedColdTokens != 0,
		"expected miss below profile lower_bound_sec to be excluded from missed cold stats, got %+v", hotOnly)
	for _, d := range hotOnly.Diagnostics {
		tbFailIf(t, d.Code == "missed_cold_turns", "unexpected missed_cold_turns diagnostic: %+v", hotOnly.Diagnostics)
	}

	all := tbVal(store.GetContextStats("", 7, 10))(t)
	tbFailIf(t, all.CacheEvalCount != 4 || all.MissedColdTurns != 3 || all.MissedColdTokens != 120000,
		"expected CacheEvalCount=4 MissedColdTurns=3 MissedColdTokens=120000, got %+v", all)
}

func TestContextStatsFallbackWhenObservationsEmptyOrPartial(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	now := time.Now().UTC()
	sess, err := store.EnsureActiveSession("remote-bot", "agy", "gemini-4-neon-medium")
	tbMust(t, err)
	r100, r0 := 1.0, 0.0
	// 1 warm hit + 4 warm misses in synced messages (true avg = 0.20), only 1 local passive hit (1.0).
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "remote-bot", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:remote-bot", Text: "local hit", ContextTokens: 30000, CacheReadTokens: 29000, CacheHitRate: &r100, OriginHost: "host-local", CreatedAt: now.Add(-5 * time.Minute).Format(time.RFC3339Nano)})))
	for turn := 3; turn <= 6; turn++ {
		tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "remote-bot", SessionID: sess.ID, Turn: turn, Role: "assistant", From: "bot:remote-bot", Text: "remote miss", ContextTokens: 30000, CacheWriteTokens: 30000, CacheHitRate: &r0, OriginHost: "host-remote", CreatedAt: now.Add(-time.Duration(7-turn) * time.Minute).Format(time.RFC3339Nano)})))
	}

	// Case 1: 0 local observations -> falls back to messages warm turns (0.20).
	statsEmpty := tbVal(store.GetContextStats("remote-bot", 7, 10))(t)
	tbFailIf(t, statsEmpty.CacheEvalCount != 5 || statsEmpty.TotalCacheHitRate != 0.2,
		"expected fallback to 5 warm turns @ 0.20 hit rate, got %+v", statsEmpty)

	// Case 2: 1 local passive hit (would be bogus 1.0 without cross-check) -> reconciled to 0.20 across 5 turns.
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{
		ProfileKey: "agy::google::gemini-4-neon-medium", BotID: "remote-bot", SessionID: sess.ID,
		Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		Source: "passive", IdleSec: 60, Hit: true, ContextTokens: 30000, CreatedAt: now.Add(-5 * time.Minute).Format(time.RFC3339Nano),
	})))
	statsPartial := tbVal(store.GetContextStats("remote-bot", 7, 10))(t)
	tbFailIf(t, statsPartial.CacheEvalCount != 5 || statsPartial.TotalCacheHitRate != 0.2,
		"expected partial local obs reconciled to 0.20 (not bogus 1.0), got %+v", statsPartial)
}

func TestContextStatsCanonicalProfileKeyPrematureRotation(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	now := time.Now().UTC()
	// Profile stored with canonical provider="anthropic", rotation stored with empty provider & mixed-case harness.
	tbMust(t, store.UpsertCacheWindowProfile(CacheWindowProfile{
		ProfileKey: "claude::anthropic::claude-sonnet-4-6", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		Status: "probed", LowerBoundSec: 600, UpperBoundSec: 900, EstimatedTTLSec: 600,
	}))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "coder", OldSessionID: "s1", NewSessionID: "s2",
		Harness: "Claude", Provider: "", Model: "claude-sonnet-4-6",
		Reason: "cache_expired", IdleSec: 350, EffectiveTTLSec: 300, PrevContextTokens: 80000,
		CreatedAt: now.Add(-2 * time.Minute).Format(time.RFC3339Nano), CompletedAt: now.Add(-1 * time.Minute).Format(time.RFC3339Nano),
	})))
	stats := tbVal(store.GetContextStats("coder", 7, 10))(t)
	tbFailIf(t, stats.PrematureRotationCount != 1, "expected PrematureRotationCount=1 via canonical key join, got %d", stats.PrematureRotationCount)
}
