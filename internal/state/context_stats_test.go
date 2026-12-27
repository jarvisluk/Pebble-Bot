package state

import (
	"encoding/json"
	"math"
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
		ts := now.Add(-time.Duration(i) * time.Minute).Format(FixedWidthUTCFormat)
		tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{ProfileKey: "claude::anthropic::claude-sonnet-4-5", BotID: sp.botID, Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", Source: "passive", IdleSec: 60 * (i + 1), Hit: sp.hit, CreatedAt: ts})))
		tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: "ses_obs_" + sp.botID, Turn: i + 2, BotID: sp.botID, Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", CacheHitRate: -1, PassiveHit: zzPick(sp.hit, 1, 0), IdleSec: 60 * (i + 1), CreatedAt: ts}))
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
		ts := now.Add(-time.Duration(i+1) * time.Minute).Format(FixedWidthUTCFormat)
		tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{ProfileKey: "claude::anthropic::claude-sonnet-4-6", BotID: "coder", SessionID: "s1", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6", Source: "passive", IdleSec: 700, Hit: false, ContextTokens: 60000, CacheWriteTokens: 60000, CreatedAt: ts})))
		tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: "s1", Turn: i + 2, BotID: "coder", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6", ContextTokens: 60000, CacheWriteTokens: 60000, CacheHitRate: 0.0, PassiveHit: 0, IdleSec: 700, CreatedAt: ts}))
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
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "s1", Turn: 2, BotID: "bot-hot-miss", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		IdleSec: 68, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 60000, CreatedAt: now.Add(-4 * time.Minute).Format(FixedWidthUTCFormat),
	}))
	// 2. idle_sec (300) >= lower_bound_sec (296): counted.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "s2", Turn: 2, BotID: "bot-mixed", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		IdleSec: 300, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 50000, CreatedAt: now.Add(-3 * time.Minute).Format(FixedWidthUTCFormat),
	}))
	// 3. No profile row (p.lower_bound_sec IS NULL): counted.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "s3", Turn: 2, BotID: "bot-mixed", Harness: "codex", Provider: "openai", Model: "gpt-5.4",
		IdleSec: 120, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 40000, CreatedAt: now.Add(-2 * time.Minute).Format(FixedWidthUTCFormat),
	}))
	// 4. Profile with lower_bound_sec <= 0: counted.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "s4", Turn: 2, BotID: "bot-mixed", Harness: "agy", Provider: "google", Model: "gemini-4-hydrogen-medium",
		IdleSec: 100, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 30000, CreatedAt: now.Add(-1 * time.Minute).Format(FixedWidthUTCFormat),
	}))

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
	// 1 warm hit + 4 warm misses (e.g. synced from legacy peer without passive_hit -> passive_hit=-1).
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 2, BotID: "remote-bot", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium", ContextTokens: 30000, CacheReadTokens: 29000, CacheHitRate: 1.0, PassiveHit: -1, IdleSec: -1, OriginHost: "host-local", CreatedAt: now.Add(-5 * time.Minute).Format(FixedWidthUTCFormat)}))
	for turn := 3; turn <= 6; turn++ {
		tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: turn, BotID: "remote-bot", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium", ContextTokens: 30000, CacheWriteTokens: 30000, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, OriginHost: "host-remote", CreatedAt: now.Add(-time.Duration(7-turn) * time.Minute).Format(FixedWidthUTCFormat)}))
	}

	// Case 1: no passive_hit populated -> falls back to warm turns in turn_telemetry (0.20).
	statsEmpty := tbVal(store.GetContextStats("remote-bot", 7, 10))(t)
	tbFailIf(t, statsEmpty.CacheEvalCount != 5 || statsEmpty.TotalCacheHitRate != 0.2,
		"expected fallback to 5 warm turns @ 0.20 hit rate, got %+v", statsEmpty)

	// Case 2: turn 2 has passive_hit=1 while turns 3..6 remain remote warm misses (passive_hit=-1) -> still 0.20 across 5 turns.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 2, BotID: "remote-bot", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium", ContextTokens: 30000, CacheReadTokens: 29000, CacheHitRate: 1.0, PassiveHit: 1, IdleSec: 60, OriginHost: "host-local", CreatedAt: now.Add(-5 * time.Minute).Format(FixedWidthUTCFormat)}))
	statsPartial := tbVal(store.GetContextStats("remote-bot", 7, 10))(t)
	tbFailIf(t, statsPartial.CacheEvalCount != 5 || statsPartial.TotalCacheHitRate != 0.2,
		"expected partial passive_hit evaluated consistently at 0.20 across 5 turns, got %+v", statsPartial)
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

func assertNearUSD(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("%s = %.6f, want %.6f", label, got, want)
	}
}

func TestComputeTurnCostBreakdownModelsAndLongContext(t *testing.T) {
	t.Parallel()

	// Fable 5.2: input=$8, output=$40, cacheRead=$0.20 (0.025x), write5m=$10 (1.25x), write1h=$16 (2.0x)
	fable := ComputeTurnCostBreakdown("claude-fable-5.2", TurnCostInput{
		InputTokens:        100_000,
		OutputTokens:       10_000,
		CacheReadTokens:    1_000_000,
		CacheWriteTokens:   300_000,
		CacheWrite1hTokens: 100_000, // 200k 5m + 100k 1h
	})
	assertNearUSD(t, "fable uncached", fable.UncachedInputUSD, 0.80)
	assertNearUSD(t, "fable output", fable.OutputUSD, 0.40)
	assertNearUSD(t, "fable cacheRead", fable.CacheReadUSD, 0.20)
	assertNearUSD(t, "fable write5m", fable.CacheWrite5mUSD, 2.00)
	assertNearUSD(t, "fable write1h", fable.CacheWrite1hUSD, 1.60)
	assertNearUSD(t, "fable surcharge", fable.LongContextSurchargeUSD, 0)
	assertNearUSD(t, "fable total", fable.TotalUSD, 5.00)
	assertNearUSD(t, "fable savings", fable.EstimatedCacheSavingsUSD, 7.80)

	// Mythos 5.2 matches Fable 5.2 (0.025x cache read)
	mythos := ComputeTurnCostBreakdown("claude-mythos-5.2", TurnCostInput{
		CacheReadTokens: 1_000_000,
	})
	assertNearUSD(t, "mythos cacheRead", mythos.CacheReadUSD, 0.20)
	assertNearUSD(t, "mythos savings", mythos.EstimatedCacheSavingsUSD, 7.80)

	// Sonnet 5.5: input=$2, output=$10, cacheRead=$0.10 (0.05x), write5m=$2.50, write1h=$4.00
	sonnet := ComputeTurnCostBreakdown("claude-sonnet-5.5", TurnCostInput{
		InputTokens:        500_000,
		OutputTokens:       100_000,
		CacheReadTokens:    1_000_000,
		CacheWriteTokens:   1_000_000,
		CacheWrite1hTokens: 400_000, // 600k 5m + 400k 1h
	})
	assertNearUSD(t, "sonnet uncached", sonnet.UncachedInputUSD, 1.00)
	assertNearUSD(t, "sonnet output", sonnet.OutputUSD, 1.00)
	assertNearUSD(t, "sonnet cacheRead", sonnet.CacheReadUSD, 0.10)
	assertNearUSD(t, "sonnet write5m", sonnet.CacheWrite5mUSD, 1.50)
	assertNearUSD(t, "sonnet write1h", sonnet.CacheWrite1hUSD, 1.60)
	assertNearUSD(t, "sonnet total", sonnet.TotalUSD, 5.20)
	assertNearUSD(t, "sonnet savings", sonnet.EstimatedCacheSavingsUSD, 1.90)

	// Haiku 5.5 standard tier (<= 100K): input=$0.10, output=$0.50, cacheRead=$0.01 (0.10x), write5m=$0.125
	haikuStd := ComputeTurnCostBreakdown("claude-haiku-5.5", TurnCostInput{
		InputTokens:      20_000,
		OutputTokens:     10_000,
		CacheReadTokens:  80_000,
		ContextTokens:    100_000,
		CacheWriteTokens: 0,
	})
	assertNearUSD(t, "haikuStd uncached", haikuStd.UncachedInputUSD, 0.002)
	assertNearUSD(t, "haikuStd output", haikuStd.OutputUSD, 0.005)
	assertNearUSD(t, "haikuStd cacheRead", haikuStd.CacheReadUSD, 0.0008)
	assertNearUSD(t, "haikuStd surcharge", haikuStd.LongContextSurchargeUSD, 0)
	assertNearUSD(t, "haikuStd total", haikuStd.TotalUSD, 0.0078)
	assertNearUSD(t, "haikuStd savings", haikuStd.EstimatedCacheSavingsUSD, 0.0072)

	// Haiku 5.5 long-context cliff (> 100K -> 5x): input=$0.50, output=$2.50, cacheRead=$0.05, write5m=$0.625, write1h=$1.00
	haikuLong := ComputeTurnCostBreakdown("claude-haiku-5.5", TurnCostInput{
		InputTokens:        20_000,
		OutputTokens:       10_000,
		CacheReadTokens:    100_000,
		CacheWriteTokens:   20_000,
		CacheWrite1hTokens: 10_000, // 10k 5m + 10k 1h
		ContextTokens:      140_000,
	})
	// Base cost would be: 20k*0.10 + 10k*0.50 + 100k*0.01 + 10k*0.125 + 10k*0.20 = 0.002+0.005+0.001+0.00125+0.002 = 0.01125
	// Long cost (5x) is: 0.05625; surcharge = 0.045
	assertNearUSD(t, "haikuLong uncached", haikuLong.UncachedInputUSD, 0.010)
	assertNearUSD(t, "haikuLong output", haikuLong.OutputUSD, 0.025)
	assertNearUSD(t, "haikuLong cacheRead", haikuLong.CacheReadUSD, 0.005)
	assertNearUSD(t, "haikuLong write5m", haikuLong.CacheWrite5mUSD, 0.00625)
	assertNearUSD(t, "haikuLong write1h", haikuLong.CacheWrite1hUSD, 0.010)
	assertNearUSD(t, "haikuLong total", haikuLong.TotalUSD, 0.05625)
	assertNearUSD(t, "haikuLong surcharge", haikuLong.LongContextSurchargeUSD, 0.045)
	assertNearUSD(t, "haikuLong savings", haikuLong.EstimatedCacheSavingsUSD, 0.045)

	// InputIncludesCache deducts cached tokens from uncached input.
	incl := ComputeTurnCostBreakdown("claude-sonnet-5.5", TurnCostInput{
		InputTokens:        100_000,
		CacheReadTokens:    80_000,
		CacheWriteTokens:   20_000,
		InputIncludesCache: true,
	})
	assertNearUSD(t, "incl uncached", incl.UncachedInputUSD, 0)
	assertNearUSD(t, "incl cacheRead", incl.CacheReadUSD, 0.008)
	assertNearUSD(t, "incl write5m", incl.CacheWrite5mUSD, 0.05)

	// Unknown model returns zero without panic.
	unknown := ComputeTurnCostBreakdown("nonexistent-model-xyz", TurnCostInput{InputTokens: 1000, OutputTokens: 500})
	if unknown.TotalUSD != 0 || unknown.EstimatedCacheSavingsUSD != 0 {
		t.Fatalf("expected zero breakdown for unknown model, got %+v", unknown)
	}
}

func TestClassifyCacheMissBuckets(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   CacheMissTurnInput
		want string
	}{
		{
			name: "hit is not a miss",
			in:   CacheMissTurnInput{CacheHitRate: 0.85, CacheReadTokens: 10000},
			want: "",
		},
		{
			name: "unknown hit rate with cache read is not a miss",
			in:   CacheMissTurnInput{CacheHitRate: -1, CacheReadTokens: 5000, CacheWriteTokens: 1000},
			want: "",
		},
		{
			name: "initial turn is not a miss",
			in:   CacheMissTurnInput{CacheHitRate: 0, CacheWriteTokens: 10000, IsFirstTurn: true},
			want: "",
		},
		{
			name: "compaction via flag",
			in:   CacheMissTurnInput{CacheHitRate: 0, AfterCompaction: true, IsFirstTurn: true},
			want: "compaction",
		},
		{
			name: "compaction via cold reason",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonAutoCompacted)},
			want: "compaction",
		},
		{
			name: "model switch via cold reason",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonModelSwitched)},
			want: "model_switch",
		},
		{
			name: "explicit model switched beats after compaction",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonModelSwitched), AfterCompaction: true, IsFirstTurn: true},
			want: "model_switch",
		},
		{
			name: "explicit harness switched beats after compaction",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonHarnessSwitched), AfterCompaction: true, IsFirstTurn: true},
			want: "model_switch",
		},
		{
			name: "explicit auto compacted stays compaction",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonAutoCompacted), Model: "claude-opus-5.5", PrevModel: "claude-sonnet-5.5"},
			want: "compaction",
		},
		{
			name: "explicit auto rotated stays compaction",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonAutoRotated), AfterCompaction: false},
			want: "compaction",
		},
		{
			name: "explicit overflow reset stays compaction",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonContextOverflowReset), AfterCompaction: false},
			want: "compaction",
		},
		{
			name: "model switch via model delta",
			in:   CacheMissTurnInput{CacheHitRate: 0, Model: "claude-opus-5.5", PrevModel: "claude-sonnet-5.5"},
			want: "model_switch",
		},
		{
			name: "ttl expired via idle gap",
			in:   CacheMissTurnInput{CacheHitRate: 0, IdleSec: 600, EffectiveTTLSec: 300, Model: "claude-sonnet-5.5", PrevModel: "claude-sonnet-5.5"},
			want: "ttl_expired",
		},
		{
			name: "ttl expired via cold reason",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonProviderTTLExpired)},
			want: "ttl_expired",
		},
		{
			name: "prefix drift within ttl same model",
			in:   CacheMissTurnInput{CacheHitRate: 0, IdleSec: 45, EffectiveTTLSec: 300, Model: "claude-sonnet-5.5", PrevModel: "claude-sonnet-5.5"},
			want: "prefix_drift",
		},
		{
			name: "prefix drift via cold reason",
			in:   CacheMissTurnInput{CacheHitRate: -1, CacheWriteTokens: 12000, ColdReason: string(ColdReasonImplicitCacheMiss)},
			want: "prefix_drift",
		},
		{
			name: "cross host superseded is expected fresh cold start even with large idle",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonCrossHostSuperseded), IdleSec: 600, EffectiveTTLSec: 300},
			want: "",
		},
		{
			name: "cross host superseded is expected fresh cold start even with short idle",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonCrossHostSuperseded), IdleSec: 30, EffectiveTTLSec: 300},
			want: "",
		},
		{
			name: "instructions updated is expected fresh cold start even with large idle",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonInstructionsUpdated), IdleSec: 600, EffectiveTTLSec: 300},
			want: "",
		},
		{
			name: "instructions updated is expected fresh cold start even with short idle",
			in:   CacheMissTurnInput{CacheHitRate: 0, ColdReason: string(ColdReasonInstructionsUpdated), IdleSec: 30, EffectiveTTLSec: 300},
			want: "",
		},
	}

	for _, tc := range cases {
		if got := ClassifyCacheMiss(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestContextStatsCostBreakdownAndMissAttributionIntegration(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-30 * time.Minute)
	r0, r90 := 0.0, 0.9

	// Session 1: claude-haiku-5.5 (tests standard + long-context cliff + ttl_expired + prefix_drift).
	s1, err := store.EnsureActiveSession("cost-bot", "claude", "claude-haiku-5.5")
	tbMust(t, err)
	// Turn 1: initial cold turn (not a miss), standard tier.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "cost-bot", SessionID: s1.ID, Turn: 1, Harness: "claude", Model: "claude-haiku-5.5",
		InputTokens: 20_000, OutputTokens: 10_000, CacheWriteTokens: 50_000, ContextTokens: 70_000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Format(FixedWidthUTCFormat),
	}))
	// Turn 2: prefix_drift (45s later, same model, within 300s TTL, 0% hit rate), long context (>100K).
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "cost-bot", SessionID: s1.ID, Turn: 2, Harness: "claude", Model: "claude-haiku-5.5",
		InputTokens: 20_000, OutputTokens: 10_000, CacheWriteTokens: 100_000, ContextTokens: 120_000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(45 * time.Second).Format(FixedWidthUTCFormat),
	}))
	// Turn 3: ttl_expired (10 min later, >300s TTL).
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "cost-bot", SessionID: s1.ID, Turn: 3, Harness: "claude", Model: "claude-haiku-5.5",
		InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 40_000, ContextTokens: 50_000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(11 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	// Session 2: model switch to claude-sonnet-5.5.
	_, _, err = store.ArchiveActive("cost-bot", "archived", "", "")
	tbMust(t, err)
	s2, err := store.EnsureActiveSession("cost-bot", "claude", "claude-sonnet-5.5")
	tbMust(t, err)
	// Turn 1: model_switch (prev model was haiku, new is sonnet).
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "cost-bot", SessionID: s2.ID, Turn: 1, Harness: "claude", Model: "claude-sonnet-5.5",
		InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 50_000, ContextTokens: 60_000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(12 * time.Minute).Format(FixedWidthUTCFormat),
	}))
	// Turn 2: warm cache hit (produces savings).
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "cost-bot", SessionID: s2.ID, Turn: 2, Harness: "claude", Model: "claude-sonnet-5.5",
		InputTokens: 5_000, OutputTokens: 5_000, CacheReadTokens: 100_000, ContextTokens: 105_000,
		CacheHitRate: r90, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(13 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	// Session 3: compaction / rotation target.
	_, _, err = store.ArchiveActive("cost-bot", "archived", "", "")
	tbMust(t, err)
	s3, err := store.EnsureActiveSession("cost-bot", "claude", "claude-sonnet-5.5")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "cost-bot", OldSessionID: s2.ID, NewSessionID: s3.ID,
		Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-5.5",
		Reason: "auto_compact", PrevContextTokens: 105_000,
		CreatedAt: base.Add(14 * time.Minute).Format(FixedWidthUTCFormat),
	})))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "cost-bot", SessionID: s3.ID, Turn: 1, Harness: "claude", Model: "claude-sonnet-5.5",
		InputTokens: 5_000, OutputTokens: 2_000, CacheWriteTokens: 20_000, ContextTokens: 25_000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(15 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	// Legacy turn with unknown model should safely contribute zero without panicking.
	_, _, err = store.ArchiveActive("cost-bot", "archived", "", "")
	tbMust(t, err)
	sLegacy, err := store.EnsureActiveSession("cost-bot", "custom", "unknown-legacy-model")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "cost-bot", SessionID: sLegacy.ID, Turn: 1, Harness: "custom", Model: "unknown-legacy-model",
		InputTokens: 5_000, OutputTokens: 1_000, ContextTokens: 6_000,
		CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(16 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	stats := tbVal(store.GetContextStats("cost-bot", 7, 10))(t)
	tbFailIf(t, stats.TotalUSD <= 0, "expected positive TotalUSD, got %+v", stats)
	tbFailIf(t, stats.CacheWrite5mUSD <= 0, "expected positive CacheWrite5mUSD, got %+v", stats)
	tbFailIf(t, stats.CacheReadUSD <= 0, "expected positive CacheReadUSD, got %+v", stats)
	tbFailIf(t, stats.UncachedInputUSD <= 0, "expected positive UncachedInputUSD, got %+v", stats)
	tbFailIf(t, stats.OutputUSD <= 0, "expected positive OutputUSD, got %+v", stats)
	tbFailIf(t, stats.LongContextSurchargeUSD <= 0, "expected positive LongContextSurchargeUSD for Haiku >100K, got %+v", stats)
	tbFailIf(t, stats.EstimatedCacheSavingsUSD <= 0, "expected positive EstimatedCacheSavingsUSD, got %+v", stats)

	tbFailIf(t, stats.CacheMissAttribution == nil, "expected non-nil CacheMissAttribution")
	gotAttr := *stats.CacheMissAttribution
	if gotAttr.PrefixDrift != 1 || gotAttr.TTLExpired != 1 || gotAttr.ModelSwitch != 1 || gotAttr.Compaction != 1 {
		t.Fatalf("unexpected CacheMissAttribution: got %+v, want {TTLExpired:1 ModelSwitch:1 PrefixDrift:1 Compaction:1}", gotAttr)
	}

	// Verify JSON serialization contains exact requested keys.
	raw, err := json.Marshal(stats)
	tbMust(t, err)
	var decoded map[string]any
	tbMust(t, json.Unmarshal(raw, &decoded))
	for _, k := range []string{
		"cacheWrite5mUsd", "cacheReadUsd", "uncachedInputUsd", "outputUsd",
		"longContextSurchargeUsd", "totalUsd", "estimatedCacheSavingsUsd", "cacheMissAttribution",
	} {
		if _, ok := decoded[k]; !ok {
			t.Fatalf("missing JSON key %q in serialized ContextStatsSummary: %s", k, string(raw))
		}
	}
	attrMap, ok := decoded["cacheMissAttribution"].(map[string]any)
	tbFailIf(t, !ok, "expected cacheMissAttribution object in JSON")
	for _, k := range []string{"ttl_expired", "model_switch", "prefix_drift", "compaction"} {
		if _, ok := attrMap[k]; !ok {
			t.Fatalf("missing JSON key %q in cacheMissAttribution: %v", k, attrMap)
		}
	}
}

func TestContextStatsTurnDedupPreservesRankBits(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-10 * time.Minute)
	r0 := 0.0
	sess, err := store.EnsureActiveSession("rank-bot", "claude", "claude-sonnet-5.5")
	tbMust(t, err)

	// Real telemetry turn with explicit cold_reason and cache hit rate = 0.0,
	// plus a non-telemetry routine message sharing (session_id, turn).
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "rank-bot", SessionID: sess.ID, Turn: 2, Harness: "claude", Model: "claude-sonnet-5.5",
		InputTokens: 10_000, OutputTokens: 5_000,
		CacheReadTokens: 100_000, CacheWriteTokens: 50_000, ContextTokens: 150_000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonModelSwitched,
		CreatedAt: base.Format(FixedWidthUTCFormat),
	}))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{
		BotID: "rank-bot", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "routine:daily",
		Text: "routine delivery", CreatedAt: base.Add(1 * time.Second).Format(time.RFC3339Nano),
	})))

	stats := tbVal(store.GetContextStats("rank-bot", 7, 10))(t)
	tbFailIf(t, stats.CacheMissAttribution == nil, "expected non-nil CacheMissAttribution")
	if got := *stats.CacheMissAttribution; got.ModelSwitch != 1 || got.Compaction != 0 || got.TTLExpired != 0 || got.PrefixDrift != 0 {
		t.Fatalf("unexpected CacheMissAttribution: got %+v, want {ModelSwitch:1}", got)
	}

	wantCB := ComputeTurnCostBreakdown("claude-sonnet-5.5", TurnCostInput{
		InputTokens: 10_000, OutputTokens: 5_000,
		CacheReadTokens: 100_000, CacheWriteTokens: 50_000, ContextTokens: 150_000,
	})
	assertNearUSD(t, "totalUsd", stats.TotalUSD, roundUSD(wantCB.TotalUSD))
	assertNearUSD(t, "cacheReadUsd", stats.CacheReadUSD, roundUSD(wantCB.CacheReadUSD))
	assertNearUSD(t, "cacheWrite5mUsd", stats.CacheWrite5mUSD, roundUSD(wantCB.CacheWrite5mUSD))
	assertNearUSD(t, "estimatedCacheSavingsUsd", stats.EstimatedCacheSavingsUSD, roundUSD(wantCB.EstimatedCacheSavingsUSD))
}

func TestContextStatsInPlaceModelSwitchNotCompaction(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-10 * time.Minute)
	r0 := 0.0
	sess, err := store.EnsureActiveSession("switch-bot", "claude", "claude-opus-5.5")
	tbMust(t, err)

	// In-place model_switched rotation (old_session_id == new_session_id).
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "switch-bot", OldSessionID: sess.ID, NewSessionID: sess.ID,
		Harness: "claude", Provider: "anthropic", Model: "claude-opus-5.5",
		Reason: "model_switched", PrevContextTokens: 80_000,
		CreatedAt: base.Format(time.RFC3339Nano),
	})))

	// First turn visible in the query window is turn 5 (> 1) with model_switched cold_reason.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "switch-bot", SessionID: sess.ID, Turn: 5, Harness: "claude", Provider: "anthropic", Model: "claude-opus-5.5",
		InputTokens: 5_000, OutputTokens: 2_000,
		CacheWriteTokens: 40_000, ContextTokens: 45_000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonModelSwitched,
		CreatedAt: base.Add(1 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	stats := tbVal(store.GetContextStats("switch-bot", 7, 10))(t)
	tbFailIf(t, stats.CacheMissAttribution == nil, "expected non-nil CacheMissAttribution")
	if got := *stats.CacheMissAttribution; got.ModelSwitch != 1 || got.Compaction != 0 || got.TTLExpired != 0 || got.PrefixDrift != 0 {
		t.Fatalf("unexpected CacheMissAttribution: got %+v, want {ModelSwitch:1}", got)
	}
}

func TestClassifyCacheMissNewSessionAfterPriorSession(t *testing.T) {
	t.Parallel()
	// Unit check: new_session must never be misclassified as prefix_drift regardless of IsFirstTurn.
	for _, isFirst := range []bool{true, false} {
		got := ClassifyCacheMiss(CacheMissTurnInput{
			ColdReason:       string(ColdReasonNewSession),
			CacheHitRate:     0.0,
			CacheWriteTokens: 20_000,
			ContextTokens:    20_000,
			IdleSec:          158,
			EffectiveTTLSec:  300,
			Model:            "gemini-helium-high",
			PrevModel:        "gemini-helium-high",
			Provider:         "google",
			PrevProvider:     "google",
			IsFirstTurn:      isFirst,
		})
		if got != "" {
			t.Fatalf("ClassifyCacheMiss(new_session, isFirst=%v) = %q, want empty", isFirst, got)
		}
	}

	// Integration check: after /reset on the same model, Turn 1 of Session 2 must not increment prefix_drift,
	// while Session 3 switching models must still increment model_switch.
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-15 * time.Minute)
	r0, r90 := 0.0, 0.90

	s1, err := store.EnsureActiveSession("pebble", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "pebble", SessionID: s1.ID, Turn: 1, Harness: "agy", Model: "gemini-helium-high",
		InputTokens: 2000, CacheWriteTokens: 18000, ContextTokens: 20000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonNewSession, CreatedAt: base.Format(FixedWidthUTCFormat),
	}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "pebble", SessionID: s1.ID, Turn: 2, Harness: "agy", Model: "gemini-helium-high",
		InputTokens: 1000, CacheReadTokens: 19000, ContextTokens: 20000,
		CacheHitRate: r90, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(30 * time.Second).Format(FixedWidthUTCFormat),
	}))

	_, _, err = store.ArchiveActive("pebble", "reset", "", "")
	tbMust(t, err)
	s2, err := store.EnsureActiveSession("pebble", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "pebble", SessionID: s2.ID, Turn: 1, Harness: "agy", Model: "gemini-helium-high",
		InputTokens: 2000, CacheWriteTokens: 18000, ContextTokens: 20000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonNewSession, CreatedAt: base.Add(188 * time.Second).Format(FixedWidthUTCFormat),
	}))

	_, _, err = store.ArchiveActive("pebble", "archived", "", "")
	tbMust(t, err)
	s3, err := store.EnsureActiveSession("pebble", "agy", "claude-sonnet-4-6")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "pebble", SessionID: s3.ID, Turn: 1, Harness: "agy", Model: "claude-sonnet-4-6",
		InputTokens: 2000, CacheWriteTokens: 22000, ContextTokens: 24000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, CreatedAt: base.Add(220 * time.Second).Format(FixedWidthUTCFormat),
	}))

	stats := tbVal(store.GetContextStats("pebble", 7, 10))(t)
	tbFailIf(t, stats.CacheMissAttribution == nil, "expected non-nil CacheMissAttribution")
	if got := *stats.CacheMissAttribution; got.PrefixDrift != 0 || got.ModelSwitch != 1 || got.TTLExpired != 0 || got.Compaction != 0 {
		t.Fatalf("unexpected CacheMissAttribution: got %+v, want {ModelSwitch:1}", got)
	}
}

func TestContextStatsManualResetAndNonCompactionRotationsExcluded(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-15 * time.Minute)
	r0 := 0.0

	s1, err := store.EnsureActiveSession("manual-bot", "agy", "gemini-helium-medium")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "manual-bot", SessionID: s1.ID, Turn: 1, Harness: "agy", Model: "gemini-helium-medium",
		InputTokens: 2000, CacheWriteTokens: 18000, ContextTokens: 20000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonNewSession, CreatedAt: base.Format(FixedWidthUTCFormat),
	}))

	// Manual /reset creates a rotation with empty new_session_id and a divider message.
	_, _, err = store.ArchiveActive("manual-bot", "reset", "", "")
	tbMust(t, err)
	s2, err := store.EnsureActiveSession("manual-bot", "agy", "gemini-helium-medium")
	tbMust(t, err)
	divider, err := store.AppendMessage(ChatMessage{
		BotID: "manual-bot", SessionID: s2.ID, Turn: 0, Role: "context_rotation", From: "system", Text: "manual reset",
		CreatedAt: base.Add(1 * time.Minute).Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	_, err = store.InsertContextRotation(ContextRotationRecord{
		ID: NewContextRotationID(), BotID: "manual-bot", OldSessionID: s1.ID, NewSessionID: "",
		Harness: "agy", Provider: "google", Model: "gemini-helium-medium", Reason: "manual",
		PrevContextTokens: 20000, DividerMsgUID: divider.ID,
		CreatedAt: base.Add(1 * time.Minute).Format(time.RFC3339Nano),
	})
	tbMust(t, err)

	// Backfill binds new_session_id = s2.ID.
	_, ok, err := store.BackfillPendingManualRotationAndDivider("manual-bot", s2.ID, 15000)
	tbFailIf(t, err != nil || !ok, "BackfillPendingManualRotationAndDivider: ok=%v err=%v", ok, err)

	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		BotID: "manual-bot", SessionID: s2.ID, Turn: 1, Harness: "agy", Model: "gemini-helium-medium",
		InputTokens: 2000, CacheWriteTokens: 13000, ContextTokens: 15000,
		CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonNewSession, CreatedAt: base.Add(2 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	// Also verify cross_host_superseded and instructions_updated rotations do not trigger compaction attribution.
	for i, reason := range []string{"cross_host_superseded", "instructions_updated"} {
		_, _, err = store.ArchiveActive("manual-bot", "archived", "", "")
		tbMust(t, err)
		sn, err := store.EnsureActiveSession("manual-bot", "agy", "gemini-helium-medium")
		tbMust(t, err)
		_, err = store.InsertContextRotation(ContextRotationRecord{
			ID: NewContextRotationID(), BotID: "manual-bot", OldSessionID: s2.ID, NewSessionID: sn.ID,
			Harness: "agy", Provider: "google", Model: "gemini-helium-medium", Reason: reason,
			PrevContextTokens: 15000,
			CreatedAt:         base.Add(time.Duration(3+i*2) * time.Minute).Format(time.RFC3339Nano),
		})
		tbMust(t, err)
		tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
			BotID: "manual-bot", SessionID: sn.ID, Turn: 1, Harness: "agy", Model: "gemini-helium-medium",
			InputTokens: 2000, CacheWriteTokens: 13000, ContextTokens: 15000,
			CacheHitRate: r0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonNewSession, CreatedAt: base.Add(time.Duration(4+i*2) * time.Minute).Format(FixedWidthUTCFormat),
		}))
	}

	stats := tbVal(store.GetContextStats("manual-bot", 7, 10))(t)
	if stats.CacheMissAttribution != nil && *stats.CacheMissAttribution != (CacheMissAttribution{}) {
		t.Fatalf("unexpected CacheMissAttribution: got %+v, want nil or all zeros", *stats.CacheMissAttribution)
	}
}

func TestEmpiricalColdStartBaseTokensScopingReasonsAndAdaptation(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-2 * time.Hour)
	ts := func(mins int) string { return base.Add(time.Duration(mins) * time.Minute).Format(time.RFC3339Nano) }

	// 1. Harness scoping + fallback: bot "pebble" has claude rows at 28000, while another bot has agy at 18500.
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "pebble", OldSessionID: "s1", NewSessionID: "s2", Harness: "claude",
		Reason: "cache_expired", ActualFirstTurnContextTokens: 28000,
		CreatedAt: ts(1), CompletedAt: ts(2),
	})))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "other-bot", OldSessionID: "o1", NewSessionID: "o2", Harness: "AGY",
		Reason: "cache_expired", ActualFirstTurnContextTokens: 18500,
		CreatedAt: ts(3), CompletedAt: ts(4),
	})))
	// Querying ("pebble", "agy") must NOT mix in pebble's claude 28000 row; it falls back to LOWER(harness) = 'agy'.
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("pebble", "agy"), 18500, "harness fallback = %d, want 18500")
	// Querying ("pebble", "codex") has neither bot+harness nor harness rows -> 0 (must not fall back to bot-only claude row).
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("pebble", "codex"), 0, "unknown harness = %d, want 0")
	// Querying ("pebble", "") falls back to bot_id = 'pebble'.
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("pebble", ""), 28000, "empty harness bot fallback = %d, want 28000")

	// 2. Include same-session fresh-runtime cold starts (model_switched, harness_switched, cross_host_superseded, instructions_updated)
	//    and backfilled manual resets (without completed_at), while excluding in-place compactions.
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "switch-bot", OldSessionID: "same", NewSessionID: "same", Harness: "agy",
		Reason: "model_switched", ActualFirstTurnContextTokens: 17000,
		CreatedAt: ts(10), CompletedAt: ts(11),
	})))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "switch-bot", OldSessionID: "same", NewSessionID: "same", Harness: "agy",
		Reason: "cross_host_superseded", ActualFirstTurnContextTokens: 19000,
		CreatedAt: ts(12), CompletedAt: ts(13),
	})))
	// Two samples -> average (17000 + 19000) / 2 = 18000.
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("switch-bot", "agy"), 18000, "2-sample average = %d, want 18000")

	// In-place compactions (auto_compact, pebble_compact, manual_compact) and same-session cache_expired must be ignored.
	for i, reason := range []string{"auto_compact", "pebble_compact", "manual_compact"} {
		tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
			BotID: "switch-bot", OldSessionID: "c_old", NewSessionID: "c_new", Harness: "agy",
			Reason: reason, ActualFirstTurnContextTokens: 55000,
			CreatedAt: ts(20 + i), CompletedAt: ts(21 + i),
		})))
	}
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "switch-bot", OldSessionID: "same", NewSessionID: "same", Harness: "agy",
		Reason: "cache_expired", ActualFirstTurnContextTokens: 60000,
		CreatedAt: ts(25), CompletedAt: ts(26),
	})))
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("switch-bot", "agy"), 18000, "compactions excluded = %d, want 18000")

	// Backfilled manual reset (completed_at == "") is accepted.
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "manual-only", OldSessionID: "m1", NewSessionID: "m2", Harness: "agy",
		Reason: "manual", ActualFirstTurnContextTokens: 16200,
		CreatedAt: ts(30), CompletedAt: "",
	})))
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("manual-only", "agy"), 16200, "manual reset = %d, want 16200")

	// 3. Rapid adaptation after prompt slimming: 4 old 32000 rows + 2 new 18000 rows -> median of latest 3 = 18000.
	for i := 0; i < 4; i++ {
		tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
			BotID: "slim-bot", OldSessionID: "old", NewSessionID: "new", Harness: "agy",
			Reason: "cache_expired", ActualFirstTurnContextTokens: 32000,
			CreatedAt: ts(40 + i*2), CompletedAt: ts(41 + i*2),
		})))
	}
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("slim-bot", "agy"), 32000, "before slimming = %d, want 32000")
	for i := 0; i < 2; i++ {
		tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
			BotID: "slim-bot", OldSessionID: "old2", NewSessionID: "new2", Harness: "agy",
			Reason: "cache_expired", ActualFirstTurnContextTokens: 18000,
			CreatedAt: ts(60 + i*2), CompletedAt: ts(61 + i*2),
		})))
	}
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("slim-bot", "agy"), 18000, "after 2 slimmed cold starts = %d, want 18000")

	// Single-sample spike among latest 3 is rejected by median.
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "slim-bot", OldSessionID: "old3", NewSessionID: "new3", Harness: "agy",
		Reason: "instructions_updated", ActualFirstTurnContextTokens: 45000,
		CreatedAt: ts(70), CompletedAt: ts(71),
	})))
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("slim-bot", "agy"), 18000, "spike rejected by 3-sample median = %d, want 18000")
}

func TestContextStatsMissedColdTurnsUsesEmpiricalRotatableFloor(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	now := time.Now().UTC()
	agyKey := "agy::google::gemini-4-neon-medium"
	tbMust(t, store.UpsertCacheWindowProfile(CacheWindowProfile{
		ProfileKey:      agyKey,
		Harness:         "agy",
		Provider:        "google",
		Model:           "gemini-4-neon-medium",
		Status:          "probed",
		LowerBoundSec:   300,
		UpperBoundSec:   600,
		EstimatedTTLSec: 450,
	}))

	// Bot "forge" has empirical cold-start base = 18400 -> rotatable floor = ceil(18400 * 1.6) = 29440.
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "forge", OldSessionID: "f1", NewSessionID: "f2", Harness: "agy",
		Reason: "cache_expired", ActualFirstTurnContextTokens: 18400,
		CreatedAt:   now.Add(-20 * time.Minute).Format(time.RFC3339Nano),
		CompletedAt: now.Add(-19 * time.Minute).Format(time.RFC3339Nano),
	})))

	// 1. Unrotatable cold miss at 28271 (< 29440): counted in CacheEvalCount, excluded from MissedColdTurns/Tokens.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "f2", Turn: 2, BotID: "forge", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		IdleSec: 900, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 28271,
		CreatedAt: now.Add(-10 * time.Minute).Format(FixedWidthUTCFormat),
	}))
	// 2. Warm hit to verify CacheHitCount stays intact.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "f2", Turn: 3, BotID: "forge", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		IdleSec: 60, PassiveHit: 1, CacheHitRate: 0.95, ContextTokens: 29000,
		CreatedAt: now.Add(-9 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	forgeBefore := tbVal(store.GetContextStats("forge", 7, 10))(t)
	tbFailIf(t, forgeBefore.CacheEvalCount != 2 || forgeBefore.CacheHitCount != 1,
		"expected CacheEvalCount=2 CacheHitCount=1, got %+v", forgeBefore)
	tbFailIf(t, forgeBefore.MissedColdTurns != 0 || forgeBefore.MissedColdTokens != 0,
		"expected unrotatable cold miss (28271 < 29440) excluded, got turns=%d tokens=%d", forgeBefore.MissedColdTurns, forgeBefore.MissedColdTokens)

	// 3. Genuinely bloated cold miss at 59800 (>= 29440): counted in MissedColdTurns/Tokens.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "f2", Turn: 4, BotID: "forge", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		IdleSec: 1200, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 59800,
		CreatedAt: now.Add(-5 * time.Minute).Format(FixedWidthUTCFormat),
	}))

	forgeAfter := tbVal(store.GetContextStats("forge", 7, 10))(t)
	tbFailIf(t, forgeAfter.CacheEvalCount != 3 || forgeAfter.CacheHitCount != 1,
		"expected CacheEvalCount=3 CacheHitCount=1, got %+v", forgeAfter)
	tbFailIf(t, forgeAfter.MissedColdTurns != 1 || forgeAfter.MissedColdTokens != 59800,
		"expected 1 bloated cold miss of 59800 tokens, got turns=%d tokens=%d", forgeAfter.MissedColdTurns, forgeAfter.MissedColdTokens)

	// 4. Bot with no empirical cold-start history on a separate harness preserves the 24000 default floor.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "c1", Turn: 2, BotID: "fresh-bot", Harness: "codex", Provider: "openai", Model: "gpt-5.4",
		IdleSec: 900, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 23999,
		CreatedAt: now.Add(-4 * time.Minute).Format(FixedWidthUTCFormat),
	}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: "c1", Turn: 3, BotID: "fresh-bot", Harness: "codex", Provider: "openai", Model: "gpt-5.4",
		IdleSec: 900, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 24000,
		CreatedAt: now.Add(-3 * time.Minute).Format(FixedWidthUTCFormat),
	}))
	freshStats := tbVal(store.GetContextStats("fresh-bot", 7, 10))(t)
	tbFailIf(t, freshStats.CacheEvalCount != 2 || freshStats.MissedColdTurns != 1 || freshStats.MissedColdTokens != 24000,
		"expected default 24000 floor for bot without empirical history, got %+v", freshStats)
}

func TestBackfillPendingRotationAndDividerForCheckpointAndPebbleCompact(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-10 * time.Minute)

	// 1. Legacy unattached bogus checkpoint_session (new_session_id = "", actual = 373) must NOT poison EmpiricalColdStartBaseTokens.
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		ID: NewContextRotationID(), BotID: "forge", OldSessionID: "ses_legacy", NewSessionID: "",
		Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium", Reason: "checkpoint_session",
		PrevContextTokens: 140000, ActualFirstTurnContextTokens: 373, SavedTokens: 139627,
		CreatedAt: base.Format(time.RFC3339Nano), CompletedAt: base.Format(time.RFC3339Nano),
	})))
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("forge", "agy"), 0, "legacy unattached checkpoint_session must not poison empirical base: got %d")

	// 2. Pending checkpoint_session rotation -> stats stay unskewed before turn 1, then backfill updates both tables + divider.
	s1 := tbVal(store.EnsureActiveSession("cp-bot", "agy", "gemini-4-neon-medium"))(t)
	_, _, err := store.ArchiveActive("cp-bot", "compacted", "", "summary")
	tbMust(t, err)
	cpRot := ContextRotationRecord{
		ID: NewContextRotationID(), BotID: "cp-bot", OldSessionID: s1.ID, NewSessionID: "",
		Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium", Reason: "checkpoint_session",
		PrevContextTokens: 140000,
		CreatedAt:         base.Add(1 * time.Minute).Format(time.RFC3339Nano),
	}
	cpDivider := tbVal(store.AppendMessage(ChatMessage{
		BotID: "cp-bot", SessionID: s1.ID, Turn: 4, Role: "context_rotation", From: "system",
		Rotation: &cpRot, CreatedAt: base.Add(1 * time.Minute).Format(time.RFC3339Nano),
	}))(t)
	cpRot.DividerMsgUID = cpDivider.ID
	tbMust(t, tbDrop1(store.InsertContextRotation(cpRot)))

	statsBefore := tbVal(store.GetContextStats("cp-bot", 7, 10))(t)
	tbFailIf(t, statsBefore.RotationCount != 1 || statsBefore.CompletedRotationCount != 0 || statsBefore.TotalSavedTokens != 0 || statsBefore.AvgFirstTurnContextTokens != 0,
		"pending checkpoint_session must not count as completed before first turn: %+v", statsBefore)

	s2 := tbVal(store.EnsureActiveSession("cp-bot", "agy", "gemini-4-neon-medium"))(t)
	updated, ok, err := store.BackfillPendingRotationAndDivider("cp-bot", s2.ID, 22000)
	tbFailIf(t, err != nil || !ok || updated.Rotation == nil, "BackfillPendingRotationAndDivider(checkpoint_session): ok=%v err=%v msg=%+v", ok, err, updated)
	tbFailIf(t, updated.Rotation.NewSessionID != s2.ID || updated.Rotation.ActualFirstTurnContextTokens != 22000 || updated.Rotation.SavedTokens != 118000 || updated.Rotation.CompletedAt == "",
		"unexpected backfilled checkpoint_session divider: %+v", updated.Rotation)

	statsAfter := tbVal(store.GetContextStats("cp-bot", 7, 10))(t)
	tbFailIf(t, statsAfter.CompletedRotationCount != 1 || statsAfter.TotalSavedTokens != 118000 || statsAfter.AvgFirstTurnContextTokens != 22000,
		"unexpected stats after checkpoint_session backfill: %+v", statsAfter)
	// Completed checkpoint_session with valid new_session_id contributes a genuine cold-start sample.
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("cp-bot", "agy"), 22000, "completed checkpoint_session empirical base = %d, want 22000")

	// 3. Pending pebble_compact rotation also backfills NewSessionID, ActualFirstTurnContextTokens, SavedTokens, CompletedAt.
	_, _, err = store.ArchiveActive("cp-bot", "compacted", "", "pebble summary")
	tbMust(t, err)
	pcRot := ContextRotationRecord{
		ID: NewContextRotationID(), BotID: "cp-bot", OldSessionID: s2.ID, NewSessionID: "",
		Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium", Reason: "pebble_compact",
		PrevContextTokens: 135000,
		CreatedAt:         base.Add(3 * time.Minute).Format(time.RFC3339Nano),
	}
	pcDivider := tbVal(store.AppendMessage(ChatMessage{
		BotID: "cp-bot", SessionID: s2.ID, Turn: 6, Role: "context_rotation", From: "system",
		Rotation: &pcRot, CreatedAt: base.Add(3 * time.Minute).Format(time.RFC3339Nano),
	}))(t)
	pcRot.DividerMsgUID = pcDivider.ID
	tbMust(t, tbDrop1(store.InsertContextRotation(pcRot)))

	s3 := tbVal(store.EnsureActiveSession("cp-bot", "agy", "gemini-4-neon-medium"))(t)
	updatedPC, ok, err := store.BackfillPendingRotationAndDivider("cp-bot", s3.ID, 25000)
	tbFailIf(t, err != nil || !ok || updatedPC.Rotation == nil, "BackfillPendingRotationAndDivider(pebble_compact): ok=%v err=%v", ok, err)
	tbFailIf(t, updatedPC.Rotation.NewSessionID != s3.ID || updatedPC.Rotation.ActualFirstTurnContextTokens != 25000 || updatedPC.Rotation.SavedTokens != 110000 || updatedPC.Rotation.CompletedAt == "",
		"unexpected backfilled pebble_compact divider: %+v", updatedPC.Rotation)
}

func TestBackfillPendingRotationAndDividerSameSessionReasons(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-10 * time.Minute)
	reasons := []struct {
		reason string
		prev   int
		actual int
	}{
		{reason: "auto_compact", prev: 240000, actual: 52000},
		{reason: "model_switched", prev: 150000, actual: 30000},
		{reason: "cross_host_superseded", prev: 180000, actual: 40000},
	}

	s1 := tbVal(store.EnsureActiveSession("same-sess-bot", "agy", "gemini-4-neon-medium"))(t)
	for i, tc := range reasons {
		ts := base.Add(time.Duration(i+1) * time.Minute).Format(time.RFC3339Nano)
		rot := ContextRotationRecord{
			ID:                NewContextRotationID(),
			BotID:             "same-sess-bot",
			OldSessionID:      s1.ID,
			NewSessionID:      s1.ID,
			Harness:           "agy",
			Provider:          "google",
			Model:             "gemini-4-neon-medium",
			Reason:            tc.reason,
			PrevContextTokens: tc.prev,
			CreatedAt:         ts,
		}
		div := tbVal(store.AppendMessage(ChatMessage{
			BotID: "same-sess-bot", SessionID: s1.ID, Turn: i + 1, Role: "context_rotation", From: "system",
			Rotation: &rot, CreatedAt: ts,
		}))(t)
		rot.DividerMsgUID = div.ID
		tbMust(t, tbDrop1(store.InsertContextRotation(rot)))

		// Must NOT match a different session ID.
		_, wrongOK, err := store.BackfillPendingRotationAndDivider("same-sess-bot", "ses_other", tc.actual)
		tbFailIf(t, err != nil || wrongOK, "same-session %s must not match different session: ok=%v err=%v", tc.reason, wrongOK, err)

		// Must match the same session ID and update both context_rotations and divider message.
		updated, ok, err := store.BackfillPendingRotationAndDivider("same-sess-bot", s1.ID, tc.actual)
		tbFailIf(t, err != nil || !ok || updated.Rotation == nil, "BackfillPendingRotationAndDivider(%s): ok=%v err=%v", tc.reason, ok, err)
		wantSaved := tc.prev - tc.actual
		tbFailIf(t, updated.ID != div.ID || updated.Rotation.Reason != tc.reason || updated.Rotation.ActualFirstTurnContextTokens != tc.actual || updated.Rotation.SavedTokens != wantSaved || updated.Rotation.CompletedAt == "",
			"unexpected backfilled %s divider: %+v", tc.reason, updated.Rotation)

		// Second call must be a no-op (idempotent).
		_, dupOK, err := store.BackfillPendingRotationAndDivider("same-sess-bot", s1.ID, tc.actual+1000)
		tbFailIf(t, err != nil || dupOK, "second backfill for %s must be no-op: ok=%v err=%v", tc.reason, dupOK, err)
	}
}

func TestContextStatsMissedColdTurnsExcludesIntentionalSkipDecisions(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	now := time.Now().UTC()
	profileKey := "agy::google::gemini-4-neon-medium"
	tbMust(t, store.UpsertCacheWindowProfile(CacheWindowProfile{
		ProfileKey:      profileKey,
		Harness:         "agy",
		Provider:        "google",
		Model:           "gemini-4-neon-medium",
		Status:          "probed",
		LowerBoundSec:   240,
		UpperBoundSec:   600,
		EstimatedTTLSec: 420,
	}))

	// Empirical cold-start base = 18000 -> rotatable floor = ceil(18000 * 1.6) = 28800.
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
		BotID: "echo", OldSessionID: "e1", NewSessionID: "e2", Harness: "agy",
		Reason: "cache_expired", ActualFirstTurnContextTokens: 18000,
		CreatedAt:   now.Add(-2 * time.Hour).Format(time.RFC3339Nano),
		CompletedAt: now.Add(-119 * time.Minute).Format(time.RFC3339Nano),
	})))

	intentionalSkips := []string{
		"skip:insufficient_token_savings",
		"skip:below_min_rotate_tokens",
		"skip:skipped_for_ttl_exploration",
		"skip:auto_rotate_disabled",
		"skip:telemetry_unsupported",
		"skip:warm_rotation_retired",
		"skip:active_session",
	}
	for i, dec := range intentionalSkips {
		ts := now.Add(-time.Duration(30-i) * time.Minute).Format(FixedWidthUTCFormat)
		tbMust(t, tbDrop1(store.AppendCacheWindowObservation(CacheWindowObservation{
			ProfileKey: profileKey, BotID: "echo", SessionID: "e2", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			Source: "passive", IdleSec: 900, Hit: false, ContextTokens: 35000 + i*100, RotateDecision: dec,
			CreatedAt: ts,
		})))
		tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
			SessionID: "e2", Turn: i + 2, BotID: "echo", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			IdleSec: 900, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: 35000 + i*100, RotateDecision: dec,
			CreatedAt: ts,
		}))
	}

	// Verify RotateDecision round-trip through ListCacheWindowObservations.
	listed := tbVal(store.ListCacheWindowObservations(profileKey, 20))(t)
	tbFailIf(t, len(listed) != len(intentionalSkips), "expected %d listed observations, got %d", len(intentionalSkips), len(listed))
	tbFailIf(t, listed[0].RotateDecision != intentionalSkips[len(intentionalSkips)-1],
		"expected newest observation RotateDecision=%q, got %q", intentionalSkips[len(intentionalSkips)-1], listed[0].RotateDecision)
	tbFailIf(t, listed[len(listed)-1].RotateDecision != intentionalSkips[0],
		"expected oldest observation RotateDecision=%q, got %q", intentionalSkips[0], listed[len(listed)-1].RotateDecision)

	// All intentional skips stay in CacheEvalCount but are excluded from MissedColdTurns/MissedColdTokens and diagnostics.
	echoStats := tbVal(store.GetContextStats("echo", 7, 10))(t)
	tbFailIf(t, echoStats.CacheEvalCount != len(intentionalSkips) || echoStats.CacheHitCount != 0,
		"expected CacheEvalCount=%d CacheHitCount=0, got %+v", len(intentionalSkips), echoStats)
	tbFailIf(t, echoStats.MissedColdTurns != 0 || echoStats.MissedColdTokens != 0,
		"expected intentional skips excluded from MissedColdTurns/Tokens, got turns=%d tokens=%d", echoStats.MissedColdTurns, echoStats.MissedColdTokens)
	for _, d := range echoStats.Diagnostics {
		tbFailIf(t, d.Code == "missed_cold_turns", "unexpected missed_cold_turns diagnostic: %+v", echoStats.Diagnostics)
	}

	// Decisions that must still be evaluated against the empirical rotatable floor (>= 28800 counted, < 28800 excluded).
	evalDecisions := []struct {
		decision string
		tokens   int
		wantHit  bool
	}{
		{decision: "skip:cache_likely_warm", tokens: 34000, wantHit: true},
		{decision: "skip:cache_hot_lower_bound", tokens: 36000, wantHit: true},
		{decision: "skip:cache_hot_response_ttl", tokens: 38000, wantHit: true},
		{decision: "none", tokens: 40000, wantHit: true},
		{decision: "", tokens: 42000, wantHit: true},
		{decision: "skip:cache_likely_warm", tokens: 28000, wantHit: false}, // below 28800 floor
	}
	wantMissedTurns, wantMissedTokens := 0, 0
	for i, tc := range evalDecisions {
		ts := now.Add(-time.Duration(10-i) * time.Minute).Format(FixedWidthUTCFormat)
		tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
			SessionID: "e2", Turn: len(intentionalSkips) + i + 2, BotID: "echo", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
			IdleSec: 300, PassiveHit: 0, CacheHitRate: 0.0, ContextTokens: tc.tokens, RotateDecision: tc.decision,
			CreatedAt: ts,
		}))
		if tc.wantHit {
			wantMissedTurns++
			wantMissedTokens += tc.tokens
		}
	}

	afterStats := tbVal(store.GetContextStats("echo", 7, 10))(t)
	tbFailIf(t, afterStats.CacheEvalCount != len(intentionalSkips)+len(evalDecisions),
		"expected CacheEvalCount=%d, got %d", len(intentionalSkips)+len(evalDecisions), afterStats.CacheEvalCount)
	tbFailIf(t, afterStats.MissedColdTurns != wantMissedTurns || afterStats.MissedColdTokens != wantMissedTokens,
		"expected MissedColdTurns=%d MissedColdTokens=%d, got turns=%d tokens=%d",
		wantMissedTurns, wantMissedTokens, afterStats.MissedColdTurns, afterStats.MissedColdTokens)
	var hasMissedDiag bool
	for _, d := range afterStats.Diagnostics {
		if d.Code == "missed_cold_turns" {
			hasMissedDiag = true
		}
	}
	tbFailIf(t, !hasMissedDiag, "expected missed_cold_turns diagnostic in %+v", afterStats.Diagnostics)
}

func TestContextStatsNegativeSavingsExcludesForcedColdResets(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	now := time.Now().UTC()

	// Forced cold resets with negative savings must keep honest SavedTokens / TotalSavedTokens /
	// CompletedRotationCount, but NOT increment NegativeSavingsCount or emit negative_savings.
	forcedReasons := []string{
		"manual",
		"model_switched",
		"harness_switched",
		"cross_host_superseded",
		"instructions_updated",
	}
	for i, reason := range forcedReasons {
		tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
			ID:                           NewContextRotationID(),
			BotID:                        "forced-bot",
			OldSessionID:                 "s_forced",
			NewSessionID:                 "s_forced",
			Harness:                      "agy",
			Provider:                     "google",
			Model:                        "gemini-4-neon-medium",
			Reason:                       reason,
			PrevContextTokens:            29335,
			ActualFirstTurnContextTokens: 33000,
			SavedTokens:                  -3665,
			CreatedAt:                    now.Add(-time.Duration(20-i*2) * time.Minute).Format(time.RFC3339Nano),
			CompletedAt:                  now.Add(-time.Duration(19-i*2) * time.Minute).Format(time.RFC3339Nano),
		})))
	}

	forcedStats := tbVal(store.GetContextStats("forced-bot", 7, 10))(t)
	tbFailIf(t, forcedStats.CompletedRotationCount != len(forcedReasons),
		"expected CompletedRotationCount=%d, got %d", len(forcedReasons), forcedStats.CompletedRotationCount)
	tbFailIf(t, forcedStats.TotalSavedTokens != len(forcedReasons)*-3665,
		"expected honest TotalSavedTokens=%d, got %d", len(forcedReasons)*-3665, forcedStats.TotalSavedTokens)
	tbFailIf(t, forcedStats.NegativeSavingsCount != 0,
		"expected forced cold resets excluded from NegativeSavingsCount, got %d", forcedStats.NegativeSavingsCount)
	for _, d := range forcedStats.Diagnostics {
		tbFailIf(t, d.Code == "negative_savings", "unexpected negative_savings diagnostic for forced cold resets: %+v", forcedStats.Diagnostics)
	}

	// Voluntary policy rotations with SavedTokens <= 0 MUST still increment NegativeSavingsCount
	// and emit the negative_savings diagnostic.
	voluntaryReasons := []string{
		"cache_expired",
		"cost_optimal_uncertain_zone",
		"auto_compact",
	}
	for i, reason := range voluntaryReasons {
		tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{
			ID:                           NewContextRotationID(),
			BotID:                        "voluntary-bot",
			OldSessionID:                 "s_vol_old",
			NewSessionID:                 "s_vol_new",
			Harness:                      "claude",
			Provider:                     "anthropic",
			Model:                        "claude-sonnet-4-6",
			Reason:                       reason,
			PrevContextTokens:            25000,
			ActualFirstTurnContextTokens: 28000,
			SavedTokens:                  -3000,
			CreatedAt:                    now.Add(-time.Duration(10-i*2) * time.Minute).Format(time.RFC3339Nano),
			CompletedAt:                  now.Add(-time.Duration(9-i*2) * time.Minute).Format(time.RFC3339Nano),
		})))
	}

	volStats := tbVal(store.GetContextStats("voluntary-bot", 7, 10))(t)
	tbFailIf(t, volStats.NegativeSavingsCount != len(voluntaryReasons),
		"expected NegativeSavingsCount=%d for voluntary rotations, got %d", len(voluntaryReasons), volStats.NegativeSavingsCount)
	var foundNegDiag bool
	for _, d := range volStats.Diagnostics {
		if d.Code == "negative_savings" && d.Severity == "warn" && d.Count == len(voluntaryReasons) {
			foundNegDiag = true
		}
	}
	tbFailIf(t, !foundNegDiag, "expected negative_savings warn diagnostic with count=%d, got %+v", len(voluntaryReasons), volStats.Diagnostics)
}
