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
	now, claudeSess, r85, r90 := time.Now().UTC().Format(time.RFC3339Nano), tbVal(store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5"))(t), 0.85, 0.90
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "coder", SessionID: claudeSess.ID, Turn: 1, Role: "assistant", From: "bot:coder", Text: "first msg", ContextTokens: 14000, DurationMs: 1800, CreatedAt: now})))
	claudeSess2 := tbVal(store.EnsureActiveSession("coder2", "claude", "claude-sonnet-4-5"))(t)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "coder2", SessionID: claudeSess2.ID, Turn: 1, Role: "assistant", From: "bot:coder2", Text: "second cold start", ContextTokens: 20000, DurationMs: 2000, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "coder", SessionID: claudeSess.ID, Turn: 1, Role: "agent_reply", From: "bot:coder", Text: "dup same turn", ContextTokens: 14000, DurationMs: 1800, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "coder", SessionID: claudeSess.ID, Turn: 2, Role: "assistant", From: "bot:coder", Text: "warm 1", ContextTokens: 20000, CacheReadTokens: 17000, CacheWriteTokens: 2000, CacheHitRate: &r85, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "coder", SessionID: claudeSess.ID, Turn: 3, Role: "assistant", From: "bot:coder", Text: "warm 2", ContextTokens: 22000, CacheReadTokens: 19800, CacheWriteTokens: 1200, CacheHitRate: &r90, CreatedAt: now})))
	ocSess, r55 := tbVal(store.EnsureActiveSession("ops", "opencode", "gpt-5"))(t), 0.55
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "ops", SessionID: ocSess.ID, Turn: 1, Role: "assistant", From: "bot:ops", Text: "heavy cold start", ContextTokens: 32000, DurationMs: 4100, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "ops", SessionID: ocSess.ID, Turn: 2, Role: "assistant", From: "bot:ops", Text: "low hit", ContextTokens: 36000, CacheReadTokens: 19800, CacheWriteTokens: 16200, CacheHitRate: &r55, CreatedAt: now})))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{BotID: "ops", OldSessionID: "old_oc", NewSessionID: ocSess.ID, Harness: "opencode", Reason: "cache_expired", PrevContextTokens: 90000, SeedChars: 9000, MemorySnapshotChars: 3000, ActualFirstTurnContextTokens: 32000, SavedTokens: 58000, CreatedAt: now, CompletedAt: now})))
	codexSess, r20 := tbVal(store.EnsureActiveSession("lab", "codex", "o3"))(t), 0.20
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "lab", SessionID: codexSess.ID, Turn: 1, Role: "assistant", From: "bot:lab", Text: "very heavy cold start", ContextTokens: 52000, DurationMs: 6200, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "lab", SessionID: codexSess.ID, Turn: 2, Role: "assistant", From: "bot:lab", Text: "critical low hit", ContextTokens: 56000, CacheReadTokens: 11200, CacheWriteTokens: 44800, CacheHitRate: &r20, CreatedAt: now})))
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
	now := time.Now().UTC().Format(time.RFC3339Nano)
	s1, err := store.EnsureActiveSession("agy-bot", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-bot", SessionID: s1.ID, Turn: 1, Role: "assistant", From: "bot:agy-bot", Text: "multi-step turn 1", Tools: []string{"read_file", "grep"}, ContextTokens: 108000, FirstStepContextTokens: 19500, DurationMs: 2400, CreatedAt: now})))
	s2, err := store.EnsureActiveSession("agy-bot-2", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-bot-2", SessionID: s2.ID, Turn: 1, Role: "assistant", From: "bot:agy-bot-2", Text: "legacy rotated multi-step turn 1", Tools: []string{"read_file"}, ContextTokens: 96000, CreatedAt: now})))
	tbMust(t, tbDrop1(store.InsertContextRotation(ContextRotationRecord{BotID: "agy-bot-2", OldSessionID: "old_agy", NewSessionID: s2.ID, Harness: "agy", Reason: "cache_expired", PrevContextTokens: 180000, SeedChars: 6000, MemorySnapshotChars: 3000, ActualFirstTurnContextTokens: 21500, SavedTokens: 158500, CreatedAt: now, CompletedAt: now})))
	s3, err := store.EnsureActiveSession("agy-bot-3", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-bot-3", SessionID: s3.ID, Turn: 1, Role: "assistant", From: "bot:agy-bot-3", Text: "legacy unrotated tool bloat turn 1", Tools: []string{"bash"}, ContextTokens: 120000, CreatedAt: now})))
	s4, err := store.EnsureActiveSession("agy-bot-4", "agy", "gemini-3-pro")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-bot-4", SessionID: s4.ID, Turn: 1, Role: "assistant", From: "bot:agy-bot-4", Text: "legacy single-step turn 1", ContextTokens: 19000, CreatedAt: now})))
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
	now, sess, r50 := time.Now().UTC().Format(time.RFC3339Nano), tbVal(store.EnsureActiveSession("agy-warm", "agy", "gemini-3-pro"))(t), 0.50
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-warm", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:agy-warm", Text: "exact warm turn", ContextTokens: 20000, CacheReadTokens: 10000, CacheHitRate: &r50, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-warm", SessionID: sess.ID, Turn: 3, Role: "assistant", From: "bot:agy-warm", Text: "aggregated multi-step miss with huge cumulative cache read", Tools: []string{"read_file", "grep"}, ContextTokens: 60000, CacheReadTokens: 240000, CacheHitRate: nil, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-warm", SessionID: sess.ID, Turn: 4, Role: "assistant", From: "bot:agy-warm", Text: "legacy single-step without cache_hit_rate column", ContextTokens: 20000, CacheReadTokens: 16000, CacheHitRate: nil, CreatedAt: now})))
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
	now := time.Now().UTC().Format(time.RFC3339Nano)
	sess, err := store.EnsureActiveSession("agy-guard", "agy", "gemini-4-neon-high")
	tbMust(t, err)
	r90 := 0.90
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-guard", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:agy-guard", Text: "warm hit", ContextTokens: 50000, CacheReadTokens: 45000, CacheHitRate: &r90, CreatedAt: now})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-guard", SessionID: sess.ID, Turn: 3, Role: "assistant", From: "bot:agy-guard", Text: "no cache telemetry", CreatedAt: now})))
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
	now := time.Now().UTC().Format(time.RFC3339Nano)
	sess, err := store.EnsureActiveSession("agy-legacy-sync", "agy", "gemini-4-neon-high")
	tbMust(t, err)
	r96 := 0.96
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-legacy-sync", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:agy-legacy-sync", Text: "warm hit", ContextTokens: 50000, FirstStepContextTokens: 50000, CacheReadTokens: 48000, CacheHitRate: &r96, CreatedAt: now})))
	if _, err := store.DB().Exec(
		`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, created_at)
		VALUES
			('m_legacy_asst_t3', ?, 'agy-legacy-sync', 3, 'assistant', 'synced without telemetry', 29436, 2187, 0, 0, 0, 0, 0.0, ?),
			('m_legacy_reply_t4', ?, 'agy-legacy-sync', 4, 'agent_reply', 'synced reply', 0, 0, 0, 0, 0, 0, 0.0, ?)
	`,
		sess.ID, now, sess.ID, now,
	); err != nil {
		t.Fatal(err)
	}
	r0 := 0.0
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "agy-legacy-sync", SessionID: sess.ID, Turn: 5, Role: "assistant", From: "bot:agy-legacy-sync", Text: "real cold miss", InputTokens: 40000, ContextTokens: 40000, FirstStepContextTokens: 40000, CacheHitRate: &r0, CreatedAt: now})))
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

	now := time.Now().UTC().Format(time.RFC3339Nano)
	sess, err := store.EnsureActiveSession("dup-bot", "agy", "gemini-4-neon-medium")
	tbMust(t, err)
	r95, r0 := 0.95, 0.0
	// Stale/duplicate row without origin_host has 0.95; authoritative row with origin_host has 0.0 + provider_ttl_expired.
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{
		BotID: "dup-bot", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:dup-bot",
		Text: "stale dup", ContextTokens: 40000, CacheReadTokens: 38000, CacheHitRate: &r95, OriginHost: "", CreatedAt: now,
	})))
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{
		BotID: "dup-bot", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:dup-bot",
		Text: "authoritative miss", ContextTokens: 40000, CacheWriteTokens: 40000, CacheHitRate: &r0, ColdReason: ColdReasonProviderTTLExpired, OriginHost: "host-mini", CreatedAt: now,
	})))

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

	now := time.Now().UTC().Format(time.RFC3339Nano)
	r0 := 0.0

	sFresh, err := store.EnsureActiveSession("bot-fresh", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{
		BotID: "bot-fresh", SessionID: sFresh.ID, Turn: 1, Role: "assistant", From: "bot:bot-fresh",
		Text: "normal cold start", ContextTokens: 20535, FirstStepContextTokens: 20535,
		CacheWriteTokens: 20535, CacheHitRate: &r0, ColdReason: ColdReasonNewSession, CreatedAt: now,
	})))

	sResumedTTL, err := store.EnsureActiveSession("bot-ttl", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{
		BotID: "bot-ttl", SessionID: sResumedTTL.ID, Turn: 1, Role: "assistant", From: "bot:bot-ttl",
		Text: "resumed after timeout", ContextTokens: 62259, FirstStepContextTokens: 62259,
		CacheWriteTokens: 62259, CacheHitRate: &r0, ColdReason: ColdReasonProviderTTLExpired, CreatedAt: now,
	})))

	sResumedImp, err := store.EnsureActiveSession("bot-imp", "agy", "gemini-helium-high")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.AppendMessage(ChatMessage{
		BotID: "bot-imp", SessionID: sResumedImp.ID, Turn: 1, Role: "assistant", From: "bot:bot-imp",
		Text: "resumed implicit miss", ContextTokens: 55000, FirstStepContextTokens: 55000,
		CacheWriteTokens: 55000, CacheHitRate: &r0, ColdReason: ColdReasonImplicitCacheMiss, CreatedAt: now,
	})))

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
