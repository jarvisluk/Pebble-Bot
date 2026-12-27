package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHarnessCacheEvaluationsAggregationAndHealth(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer store.Close()
	now := time.Now().UTC().Format(FixedWidthUTCFormat)
	claudeSess := tbVal(store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5"))(t)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: claudeSess.ID, Turn: 1, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-5", ContextTokens: 14000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, DurationMs: 1800, CreatedAt: now}))
	claudeSess2 := tbVal(store.EnsureActiveSession("coder2", "claude", "claude-sonnet-4-5"))(t)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: claudeSess2.ID, Turn: 1, BotID: "coder2", Harness: "claude", Model: "claude-sonnet-4-5", ContextTokens: 20000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, DurationMs: 2000, CreatedAt: now}))
	// Duplicate write for the same (session_id, turn) overwrites cleanly via PK instead of duplicating.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: claudeSess.ID, Turn: 1, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-5", ContextTokens: 14000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, DurationMs: 1800, CreatedAt: now}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: claudeSess.ID, Turn: 2, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-5", ContextTokens: 20000, CacheReadTokens: 17000, CacheWriteTokens: 2000, CacheHitRate: 0.85, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: claudeSess.ID, Turn: 3, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-5", ContextTokens: 22000, CacheReadTokens: 19800, CacheWriteTokens: 1200, CacheHitRate: 0.90, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))

	ocSess := tbVal(store.EnsureActiveSession("ops", "opencode", "gpt-5"))(t)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: ocSess.ID, Turn: 1, BotID: "ops", Harness: "opencode", Model: "gpt-5", ContextTokens: 32000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, DurationMs: 4100, CreatedAt: now}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: ocSess.ID, Turn: 2, BotID: "ops", Harness: "opencode", Model: "gpt-5", ContextTokens: 36000, CacheReadTokens: 19800, CacheWriteTokens: 16200, CacheHitRate: 0.55, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{BotID: "ops", OldSessionID: "old_oc", NewSessionID: ocSess.ID, Harness: "opencode", Reason: "cache_expired", PrevContextTokens: 90000, SeedChars: 9000, MemorySnapshotChars: 3000, ActualFirstTurnContextTokens: 32000, SavedTokens: 58000, CreatedAt: now, CompletedAt: now})))

	codexSess := tbVal(store.EnsureActiveSession("lab", "codex", "o3"))(t)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: codexSess.ID, Turn: 1, BotID: "lab", Harness: "codex", Model: "o3", ContextTokens: 52000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, DurationMs: 6200, CreatedAt: now}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: codexSess.ID, Turn: 2, BotID: "lab", Harness: "codex", Model: "o3", ContextTokens: 56000, CacheReadTokens: 11200, CacheWriteTokens: 44800, CacheHitRate: 0.20, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))

	summary := tbVal(store.GetContextStats("", 30, 20))(t, "GetContextStats: %v")
	if len(summary.HarnessEvaluations) != 3 {
		t.Fatalf("expected 3 harness evaluations, got %+v", summary.HarnessEvaluations)
	}
	tbFailIf(t, summary.HarnessEvaluations[0].Harness != "codex" || summary.HarnessEvaluations[0].OverallHealth != "critical" || summary.HarnessEvaluations[0].StartupHealth != "critical" || summary.HarnessEvaluations[0].CacheHealth != "critical", "expected codex critical first, got %+v", summary.HarnessEvaluations[0])
	oc := summary.HarnessEvaluations[1]
	tbFailIf(t, oc.Harness != "opencode" || oc.OverallHealth != "warn" || oc.StartupHealth != "heavy" || oc.CacheHealth != "low", "expected opencode warn second, got %+v", oc)
	tbFailIf(t, oc.FirstTurnCount != 1, "expected deduplicated first turn count=1 for opencode, got %d", oc.FirstTurnCount)
	tbFailIf(t, oc.EstBasePromptTokens != 28000, "expected opencode est base prompt tokens=28000, got %d", oc.EstBasePromptTokens)
	cl := summary.HarnessEvaluations[2]
	tbFailIf(t, cl.Harness != "claude" || cl.OverallHealth != "good" || cl.StartupHealth != "good" || cl.CacheHealth != "good", "expected claude good third, got %+v", cl)
	tbFailIf(t, cl.FirstTurnCount != 2 || cl.AvgFirstTurnTokens != 17000 || cl.P90FirstTurnTokens != 20000 || cl.WarmTurnCount != 2, "unexpected claude metrics: %+v", cl)
	tbFailIf(t, cl.AvgCacheHitRate < 0.87 || cl.AvgCacheHitRate > 0.88, "expected claude avgCacheHitRate ~0.875, got %v", cl.AvgCacheHitRate)
	if botOnly := tbVal(store.GetContextStats("coder", 30, 20))(t, "GetContextStats(coder): %v"); len(botOnly.HarnessEvaluations) != 1 || botOnly.HarnessEvaluations[0].Harness != "claude" {
		t.Fatalf("expected only claude for bot coder, got %+v", botOnly.HarnessEvaluations)
	}
}

func TestHarnessCacheEvalUsesFirstStepContextAndExcludesLegacyToolBloat(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer store.Close()
	now := time.Now().UTC().Format(FixedWidthUTCFormat)
	s1, err := store.EnsureActiveSession("agy-bot", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-bot", SessionID: s1.ID, Turn: 1, Role: "assistant", From: "bot:agy-bot", Text: "multi-step turn 1", Tools: []string{"read_file", "grep"}, ContextTokens: 108000, FirstStepContextTokens: 19500, DurationMs: 2400, CreatedAt: now})))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: s1.ID, Turn: 1, BotID: "agy-bot", Harness: "agy", Model: "gemini-3-pro", HasTools: true, ContextTokens: 108000, FirstStepContextTokens: 19500, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, DurationMs: 2400, CreatedAt: now}))
	s2, err := store.EnsureActiveSession("agy-bot-2", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: s2.ID, Turn: 1, BotID: "agy-bot-2", Harness: "agy", Model: "gemini-3-pro", HasTools: true, ContextTokens: 96000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{BotID: "agy-bot-2", OldSessionID: "old_agy", NewSessionID: s2.ID, Harness: "agy", Reason: "cache_expired", PrevContextTokens: 180000, SeedChars: 6000, MemorySnapshotChars: 3000, ActualFirstTurnContextTokens: 21500, SavedTokens: 158500, CreatedAt: now, CompletedAt: now})))
	s3, err := store.EnsureActiveSession("agy-bot-3", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: s3.ID, Turn: 1, BotID: "agy-bot-3", Harness: "agy", Model: "gemini-3-pro", HasTools: true, ContextTokens: 120000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	s4, err := store.EnsureActiveSession("agy-bot-4", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: s4.ID, Turn: 1, BotID: "agy-bot-4", Harness: "agy", Model: "gemini-3-pro", HasTools: false, ContextTokens: 19000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))

	summary, err := store.GetContextStats("", 30, 20)
	tbFailIf(t, err != nil, "GetContextStats: %v", err)
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	tbFailIf(t, ev.Harness != "agy" || ev.FirstTurnCount != 3 || ev.AvgFirstTurnTokens != 20000 || ev.P90FirstTurnTokens != 21500 || ev.StartupHealth != "good", "expected agy cold start from first-step/rotation/single-step samples (count=3 avg=20000 p90=21500 good), got %+v", ev)
	exported, _, err := store.ExportMessagesSince(0, 20)
	tbFailIf(t, err != nil, "ExportMessagesSince: %v", err)
	dst, err := NewStore(filepath.Join(t.TempDir(), "dst.db"))
	tbFailIf(t, err != nil, "NewStore dst: %v", err)
	defer dst.Close()
	tbMustf(t, tbDrop1(dst.ImportMessages(exported)), "ImportMessages: %v")
	reloaded, err := dst.ListMessages("agy-bot", 10)
	tbFailIf(t, err != nil || len(reloaded) != 1, "ListMessages dst = %+v err=%v", reloaded, err)
	tbFailIf(t, reloaded[0].FirstStepContextTokens != 19500 || reloaded[0].ContextTokens != 108000, "expected synced message to preserve FirstStepContextTokens=19500 and ContextTokens=108000, got %+v", reloaded[0])
}

func TestHarnessCacheEvalSkipsInflatedAggregatedWarmHitFallback(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t, "NewStore: %v")
	defer store.Close()
	now := time.Now().UTC().Format(FixedWidthUTCFormat)
	sess := tbVal(store.EnsureActiveSession("agy-warm", "agy", "gemini-3-pro"))(t)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 2, BotID: "agy-warm", Harness: "agy", Model: "gemini-3-pro", ContextTokens: 20000, CacheReadTokens: 10000, CacheHitRate: 0.50, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 3, BotID: "agy-warm", Harness: "agy", Model: "gemini-3-pro", HasTools: true, ContextTokens: 60000, CacheReadTokens: 240000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 4, BotID: "agy-warm", Harness: "agy", Model: "gemini-3-pro", HasTools: false, ContextTokens: 20000, CacheReadTokens: 16000, CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	summary := tbVal(store.GetContextStats("agy-warm", 30, 20))(t, "GetContextStats: %v")
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	tbFailIf(t, ev.WarmTurnCount != 2, "expected WarmTurnCount=2 (excluding tool-aggregated nil hit rate turn), got %+v", ev)
	tbFailIf(t, ev.AvgCacheHitRate != 0.65, "expected AvgCacheHitRate=0.65 (mean of 0.50 and 0.80), got %v", ev.AvgCacheHitRate)
	tbFailIf(t, ev.TotalCacheReadTokens != 266000, "expected TotalCacheReadTokens=266000 (still accumulating all turns), got %d", ev.TotalCacheReadTokens)
}

func TestHarnessCacheEvalIgnoresNonModelZeroCacheHitRate(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer store.Close()
	now := time.Now().UTC().Format(FixedWidthUTCFormat)
	sess, err := store.EnsureActiveSession("agy-guard", "agy", "gemini-4-neon-high")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 2, BotID: "agy-guard", Harness: "agy", Model: "gemini-4-neon-high", ContextTokens: 50000, CacheReadTokens: 45000, CacheHitRate: 0.90, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 3, BotID: "agy-guard", Harness: "agy", Model: "gemini-4-neon-high", CacheHitRate: -1, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	if _, err := store.DB().Exec(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, cache_hit_rate, created_at)
		VALUES ('m_corrupt_user_t3', ?, 'agy-guard', 3, 'user', 'prompt', 0.0, ?)
	`, sess.ID, now); err != nil {
		t.Fatal(err)
	}
	summary := tbVal(store.GetContextStats("agy-guard", 30, 20))(t, "GetContextStats: %v")
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	tbFailIf(t, ev.WarmTurnCount != 1 || ev.AvgCacheHitRate != 0.90, "expected non-model 0.0 row ignored (WarmTurnCount=1, AvgCacheHitRate=0.90), got %+v", ev)
}

func TestHarnessCacheEvalIgnoresUnmeasuredZeroTelemetryModelRows(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer store.Close()
	now := time.Now().UTC().Format(FixedWidthUTCFormat)
	sess, err := store.EnsureActiveSession("agy-legacy-sync", "agy", "gemini-4-neon-high")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 2, BotID: "agy-legacy-sync", Harness: "agy", Model: "gemini-4-neon-high", ContextTokens: 50000, FirstStepContextTokens: 50000, CacheReadTokens: 48000, CacheHitRate: 0.96, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	// Legacy synced messages without cache telemetry projected via ImportMessages must normalize cache_hit_rate=0 -> -1.
	tbMust(t, tbDrop1(store.ImportMessages([]SyncMessageRow{
		{MsgUID: "m_legacy_asst_t3", SessionID: sess.ID, BotID: "agy-legacy-sync", Turn: 3, Role: "assistant", Text: "synced without telemetry", InputTokens: 29436, OutputTokens: 2187, CacheHitRate: 0.0, CreatedAt: now},
		{MsgUID: "m_legacy_reply_t4", SessionID: sess.ID, BotID: "agy-legacy-sync", Turn: 4, Role: "agent_reply", Text: "synced reply", CacheHitRate: 0.0, CreatedAt: now},
	})))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{SessionID: sess.ID, Turn: 5, BotID: "agy-legacy-sync", Harness: "agy", Model: "gemini-4-neon-high", InputTokens: 40000, ContextTokens: 40000, FirstStepContextTokens: 40000, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, CreatedAt: now}))
	summary := tbVal(store.GetContextStats("agy-legacy-sync", 30, 20))(t, "GetContextStats: %v")
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	tbFailIf(t, ev.WarmTurnCount != 2 || ev.AvgCacheHitRate != 0.48, "expected WarmTurnCount=2 and AvgCacheHitRate=0.48 (ignoring legacy unmeasured 0.0 rows), got %+v", ev)
}

func TestHarnessCacheEvalDeduplicatesAuthoritativeRowInsteadOfColumnMax(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer store.Close()

	now := time.Now().UTC().Format(FixedWidthUTCFormat)
	sess, err := store.EnsureActiveSession("dup-bot", "agy", "gemini-4-neon-medium")
	tbMust(t, err)
	// Stale row without origin_host is upgraded by authoritative row with origin_host.
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: sess.ID, Turn: 2, BotID: "dup-bot", Harness: "agy", Model: "gemini-4-neon-medium",
		ContextTokens: 40000, CacheReadTokens: 38000, CacheHitRate: 0.95, PassiveHit: -1, IdleSec: -1, OriginHost: "", CreatedAt: now,
	}))
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: sess.ID, Turn: 2, BotID: "dup-bot", Harness: "agy", Model: "gemini-4-neon-medium",
		ContextTokens: 40000, CacheWriteTokens: 40000, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonProviderTTLExpired, OriginHost: "host-mini", CreatedAt: now,
	}))

	summary := tbVal(store.GetContextStats("dup-bot", 30, 20))(t, "GetContextStats: %v")
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	tbFailIf(t, ev.WarmTurnCount != 1 || ev.AvgCacheHitRate != 0.0,
		"expected authoritative row (origin_host=host-mini, hitRate=0.0) instead of column-wise MAX(0.95), got %+v", ev)
}

func TestHarnessCacheEvalExcludesResumedFailedTurnOneFromStartupHealth(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer store.Close()

	now := time.Now().UTC().Format(FixedWidthUTCFormat)

	sFresh, err := store.EnsureActiveSession("bot-fresh", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: sFresh.ID, Turn: 1, BotID: "bot-fresh", Harness: "agy", Model: "gemini-helium-high",
		ContextTokens: 20535, FirstStepContextTokens: 20535, CacheWriteTokens: 20535,
		CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonNewSession, CreatedAt: now,
	}))

	sResumedTTL, err := store.EnsureActiveSession("bot-ttl", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: sResumedTTL.ID, Turn: 1, BotID: "bot-ttl", Harness: "agy", Model: "gemini-helium-high",
		ContextTokens: 62259, FirstStepContextTokens: 62259, CacheWriteTokens: 62259,
		CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonProviderTTLExpired, CreatedAt: now,
	}))

	sResumedImp, err := store.EnsureActiveSession("bot-imp", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, store.UpsertTurnTelemetry(TurnTelemetryRow{
		SessionID: sResumedImp.ID, Turn: 1, BotID: "bot-imp", Harness: "agy", Model: "gemini-helium-high",
		ContextTokens: 55000, FirstStepContextTokens: 55000, CacheWriteTokens: 55000,
		CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonImplicitCacheMiss, CreatedAt: now,
	}))

	summary := tbVal(store.GetContextStats("", 30, 20))(t, "GetContextStats: %v")
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	tbFailIf(t, ev.FirstTurnCount != 1 || ev.AvgFirstTurnTokens != 20535 || ev.P90FirstTurnTokens != 20535 || ev.StartupHealth != "good",
		"expected resumed Turn 1 excluded from StartupHealth (count=1 avg=20535 p90=20535 good), got %+v", ev)
	tbFailIf(t, ev.WarmTurnCount != 2 || ev.AvgCacheHitRate != 0.0,
		"expected resumed Turn 1 misses to flow into warm evaluation (warmCount=2 avgHit=0.0), got %+v", ev)
}
