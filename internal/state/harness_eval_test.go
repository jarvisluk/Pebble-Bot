package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHarnessCacheEvaluationsAggregationAndHealth(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)

	claudeSess, err := store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	r85 := 0.85
	r90 := 0.90
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "coder",
		SessionID:     claudeSess.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:coder",
		Text:          "first msg",
		ContextTokens: 14000,
		DurationMs:    1800,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}
	claudeSess2, err := store.EnsureActiveSession("coder2", "claude", "claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "coder2",
		SessionID:     claudeSess2.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:coder2",
		Text:          "second cold start",
		ContextTokens: 20000,
		DurationMs:    2000,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "coder",
		SessionID:     claudeSess.ID,
		Turn:          1,
		Role:          "agent_reply",
		From:          "bot:coder",
		Text:          "dup same turn",
		ContextTokens: 14000,
		DurationMs:    1800,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:            "coder",
		SessionID:        claudeSess.ID,
		Turn:             2,
		Role:             "assistant",
		From:             "bot:coder",
		Text:             "warm 1",
		ContextTokens:    20000,
		CacheReadTokens:  17000,
		CacheWriteTokens: 2000,
		CacheHitRate:     &r85,
		CreatedAt:        now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:            "coder",
		SessionID:        claudeSess.ID,
		Turn:             3,
		Role:             "assistant",
		From:             "bot:coder",
		Text:             "warm 2",
		ContextTokens:    22000,
		CacheReadTokens:  19800,
		CacheWriteTokens: 1200,
		CacheHitRate:     &r90,
		CreatedAt:        now,
	}); err != nil {
		t.Fatal(err)
	}

	ocSess, err := store.EnsureActiveSession("ops", "opencode", "gpt-5")
	if err != nil {
		t.Fatal(err)
	}
	r55 := 0.55
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "ops",
		SessionID:     ocSess.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:ops",
		Text:          "heavy cold start",
		ContextTokens: 32000,
		DurationMs:    4100,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:            "ops",
		SessionID:        ocSess.ID,
		Turn:             2,
		Role:             "assistant",
		From:             "bot:ops",
		Text:             "low hit",
		ContextTokens:    36000,
		CacheReadTokens:  19800,
		CacheWriteTokens: 16200,
		CacheHitRate:     &r55,
		CreatedAt:        now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InsertContextRotation(ContextRotationRecord{
		BotID:                        "ops",
		OldSessionID:                 "old_oc",
		NewSessionID:                 ocSess.ID,
		Harness:                      "opencode",
		Reason:                       "cache_expired",
		PrevContextTokens:            90000,
		SeedChars:                    9000,
		MemorySnapshotChars:          3000,
		ActualFirstTurnContextTokens: 32000,
		SavedTokens:                  58000,
		CreatedAt:                    now,
		CompletedAt:                  now,
	}); err != nil {
		t.Fatal(err)
	}

	codexSess, err := store.EnsureActiveSession("lab", "codex", "o3")
	if err != nil {
		t.Fatal(err)
	}
	r20 := 0.20
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "lab",
		SessionID:     codexSess.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:lab",
		Text:          "very heavy cold start",
		ContextTokens: 52000,
		DurationMs:    6200,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:            "lab",
		SessionID:        codexSess.ID,
		Turn:             2,
		Role:             "assistant",
		From:             "bot:lab",
		Text:             "critical low hit",
		ContextTokens:    56000,
		CacheReadTokens:  11200,
		CacheWriteTokens: 44800,
		CacheHitRate:     &r20,
		CreatedAt:        now,
	}); err != nil {
		t.Fatal(err)
	}

	summary, err := store.GetContextStats("", 30, 20)
	if err != nil {
		t.Fatalf("GetContextStats: %v", err)
	}
	if len(summary.HarnessEvaluations) != 3 {
		t.Fatalf("expected 3 harness evaluations, got %+v", summary.HarnessEvaluations)
	}

	if summary.HarnessEvaluations[0].Harness != "codex" ||
		summary.HarnessEvaluations[0].OverallHealth != "critical" ||
		summary.HarnessEvaluations[0].StartupHealth != "critical" ||
		summary.HarnessEvaluations[0].CacheHealth != "critical" {
		t.Fatalf("expected codex critical first, got %+v", summary.HarnessEvaluations[0])
	}

	oc := summary.HarnessEvaluations[1]
	if oc.Harness != "opencode" || oc.OverallHealth != "warn" || oc.StartupHealth != "heavy" || oc.CacheHealth != "low" {
		t.Fatalf("expected opencode warn second, got %+v", oc)
	}
	if oc.FirstTurnCount != 1 {
		t.Fatalf("expected deduplicated first turn count=1 for opencode, got %d", oc.FirstTurnCount)
	}
	if oc.EstBasePromptTokens != 28000 {
		t.Fatalf("expected opencode est base prompt tokens=28000, got %d", oc.EstBasePromptTokens)
	}

	cl := summary.HarnessEvaluations[2]
	if cl.Harness != "claude" || cl.OverallHealth != "good" || cl.StartupHealth != "good" || cl.CacheHealth != "good" {
		t.Fatalf("expected claude good third, got %+v", cl)
	}
	if cl.FirstTurnCount != 2 || cl.AvgFirstTurnTokens != 17000 || cl.P90FirstTurnTokens != 20000 || cl.WarmTurnCount != 2 {
		t.Fatalf("unexpected claude metrics: %+v", cl)
	}
	if cl.AvgCacheHitRate < 0.87 || cl.AvgCacheHitRate > 0.88 {
		t.Fatalf("expected claude avgCacheHitRate ~0.875, got %v", cl.AvgCacheHitRate)
	}

	botOnly, err := store.GetContextStats("coder", 30, 20)
	if err != nil {
		t.Fatalf("GetContextStats(coder): %v", err)
	}
	if len(botOnly.HarnessEvaluations) != 1 || botOnly.HarnessEvaluations[0].Harness != "claude" {
		t.Fatalf("expected only claude for bot coder, got %+v", botOnly.HarnessEvaluations)
	}
}

func TestHarnessCacheEvalUsesFirstStepContextAndExcludesLegacyToolBloat(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)

	s1, err := store.EnsureActiveSession("agy-bot", "agy", "gemini-3-pro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:                  "agy-bot",
		SessionID:              s1.ID,
		Turn:                   1,
		Role:                   "assistant",
		From:                   "bot:agy-bot",
		Text:                   "multi-step turn 1",
		Tools:                  []string{"read_file", "grep"},
		ContextTokens:          108000,
		FirstStepContextTokens: 19500,
		DurationMs:             2400,
		CreatedAt:              now,
	}); err != nil {
		t.Fatal(err)
	}

	s2, err := store.EnsureActiveSession("agy-bot-2", "agy", "gemini-3-pro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "agy-bot-2",
		SessionID:     s2.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:agy-bot-2",
		Text:          "legacy rotated multi-step turn 1",
		Tools:         []string{"read_file"},
		ContextTokens: 96000,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InsertContextRotation(ContextRotationRecord{
		BotID:                        "agy-bot-2",
		OldSessionID:                 "old_agy",
		NewSessionID:                 s2.ID,
		Harness:                      "agy",
		Reason:                       "cache_expired",
		PrevContextTokens:            180000,
		SeedChars:                    6000,
		MemorySnapshotChars:          3000,
		ActualFirstTurnContextTokens: 21500,
		SavedTokens:                  158500,
		CreatedAt:                    now,
		CompletedAt:                  now,
	}); err != nil {
		t.Fatal(err)
	}

	s3, err := store.EnsureActiveSession("agy-bot-3", "agy", "gemini-3-pro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "agy-bot-3",
		SessionID:     s3.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:agy-bot-3",
		Text:          "legacy unrotated tool bloat turn 1",
		Tools:         []string{"bash"},
		ContextTokens: 120000,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}

	s4, err := store.EnsureActiveSession("agy-bot-4", "agy", "gemini-3-pro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:         "agy-bot-4",
		SessionID:     s4.ID,
		Turn:          1,
		Role:          "assistant",
		From:          "bot:agy-bot-4",
		Text:          "legacy single-step turn 1",
		ContextTokens: 19000,
		CreatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}

	summary, err := store.GetContextStats("", 30, 20)
	if err != nil {
		t.Fatalf("GetContextStats: %v", err)
	}
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	if ev.Harness != "agy" || ev.FirstTurnCount != 3 || ev.AvgFirstTurnTokens != 20000 || ev.P90FirstTurnTokens != 21500 || ev.StartupHealth != "good" {
		t.Fatalf("expected agy cold start from first-step/rotation/single-step samples (count=3 avg=20000 p90=21500 good), got %+v", ev)
	}

	exported, _, err := store.ExportMessagesSince(0, 20)
	if err != nil {
		t.Fatalf("ExportMessagesSince: %v", err)
	}
	dst, err := NewStore(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatalf("NewStore dst: %v", err)
	}
	defer dst.Close()
	if _, err := dst.ImportMessages(exported); err != nil {
		t.Fatalf("ImportMessages: %v", err)
	}
	reloaded, err := dst.ListMessages("agy-bot", 10)
	if err != nil || len(reloaded) != 1 {
		t.Fatalf("ListMessages dst = %+v err=%v", reloaded, err)
	}
	if reloaded[0].FirstStepContextTokens != 19500 || reloaded[0].ContextTokens != 108000 {
		t.Fatalf("expected synced message to preserve FirstStepContextTokens=19500 and ContextTokens=108000, got %+v", reloaded[0])
	}
}

func TestHarnessCacheEvalSkipsInflatedAggregatedWarmHitFallback(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	sess, err := store.EnsureActiveSession("agy-warm", "agy", "gemini-3-pro")
	if err != nil {
		t.Fatal(err)
	}
	r50 := 0.50
	if _, err := store.AppendMessage(ChatMessage{
		BotID:            "agy-warm",
		SessionID:        sess.ID,
		Turn:             2,
		Role:             "assistant",
		From:             "bot:agy-warm",
		Text:             "exact warm turn",
		ContextTokens:    20000,
		CacheReadTokens:  10000,
		CacheHitRate:     &r50,
		CreatedAt:        now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:            "agy-warm",
		SessionID:        sess.ID,
		Turn:             3,
		Role:             "assistant",
		From:             "bot:agy-warm",
		Text:             "aggregated multi-step miss with huge cumulative cache read",
		Tools:            []string{"read_file", "grep"},
		ContextTokens:    60000,
		CacheReadTokens:  240000,
		CacheHitRate:     nil,
		CreatedAt:        now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID:            "agy-warm",
		SessionID:        sess.ID,
		Turn:             4,
		Role:             "assistant",
		From:             "bot:agy-warm",
		Text:             "legacy single-step without cache_hit_rate column",
		ContextTokens:    20000,
		CacheReadTokens:  16000,
		CacheHitRate:     nil,
		CreatedAt:        now,
	}); err != nil {
		t.Fatal(err)
	}

	summary, err := store.GetContextStats("agy-warm", 30, 20)
	if err != nil {
		t.Fatalf("GetContextStats: %v", err)
	}
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	if ev.WarmTurnCount != 2 {
		t.Fatalf("expected WarmTurnCount=2 (excluding tool-aggregated nil hit rate turn), got %+v", ev)
	}
	if ev.AvgCacheHitRate != 0.65 {
		t.Fatalf("expected AvgCacheHitRate=0.65 (mean of 0.50 and 0.80), got %v", ev.AvgCacheHitRate)
	}
	if ev.TotalCacheReadTokens != 266000 {
		t.Fatalf("expected TotalCacheReadTokens=266000 (still accumulating all turns), got %d", ev.TotalCacheReadTokens)
	}
}

func TestHarnessCacheEvalIgnoresNonModelZeroCacheHitRate(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	sess, err := store.EnsureActiveSession("agy-guard", "agy", "gemini-4-neon-high")
	if err != nil {
		t.Fatal(err)
	}

	r90 := 0.90
	if _, err := store.AppendMessage(ChatMessage{
		BotID:           "agy-guard",
		SessionID:       sess.ID,
		Turn:            2,
		Role:            "assistant",
		From:            "bot:agy-guard",
		Text:            "warm hit",
		ContextTokens:   50000,
		CacheReadTokens: 45000,
		CacheHitRate:    &r90,
		CreatedAt:       now,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := store.AppendMessage(ChatMessage{
		BotID:     "agy-guard",
		SessionID: sess.ID,
		Turn:      3,
		Role:      "assistant",
		From:      "bot:agy-guard",
		Text:      "no cache telemetry",
		CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, cache_hit_rate, created_at)
		VALUES ('m_corrupt_user_t3', ?, 'agy-guard', 3, 'user', 'prompt', 0.0, ?)
	`, sess.ID, now); err != nil {
		t.Fatal(err)
	}

	summary, err := store.GetContextStats("agy-guard", 30, 20)
	if err != nil {
		t.Fatalf("GetContextStats: %v", err)
	}
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	if ev.WarmTurnCount != 1 || ev.AvgCacheHitRate != 0.90 {
		t.Fatalf("expected non-model 0.0 row ignored (WarmTurnCount=1, AvgCacheHitRate=0.90), got %+v", ev)
	}
}

func TestHarnessCacheEvalIgnoresUnmeasuredZeroTelemetryModelRows(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	sess, err := store.EnsureActiveSession("agy-legacy-sync", "agy", "gemini-4-neon-high")
	if err != nil {
		t.Fatal(err)
	}

	r96 := 0.96
	if _, err := store.AppendMessage(ChatMessage{
		BotID:                  "agy-legacy-sync",
		SessionID:              sess.ID,
		Turn:                   2,
		Role:                   "assistant",
		From:                   "bot:agy-legacy-sync",
		Text:                   "warm hit",
		ContextTokens:          50000,
		FirstStepContextTokens: 50000,
		CacheReadTokens:        48000,
		CacheHitRate:           &r96,
		CreatedAt:              now,
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate legacy synced assistant row with input_tokens > 0, zero context/cache telemetry, and defaulted cache_hit_rate = 0.0.
	if _, err := store.DB().Exec(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, created_at)
		VALUES
			('m_legacy_asst_t3', ?, 'agy-legacy-sync', 3, 'assistant', 'synced without telemetry', 29436, 2187, 0, 0, 0, 0, 0.0, ?),
			('m_legacy_reply_t4', ?, 'agy-legacy-sync', 4, 'agent_reply', 'synced reply', 0, 0, 0, 0, 0, 0, 0.0, ?)
	`, sess.ID, now, sess.ID, now); err != nil {
		t.Fatal(err)
	}

	// Real 0.0% cache miss with context_tokens > 0 must still be counted.
	r0 := 0.0
	if _, err := store.AppendMessage(ChatMessage{
		BotID:                  "agy-legacy-sync",
		SessionID:              sess.ID,
		Turn:                   5,
		Role:                   "assistant",
		From:                   "bot:agy-legacy-sync",
		Text:                   "real cold miss",
		InputTokens:            40000,
		ContextTokens:          40000,
		FirstStepContextTokens: 40000,
		CacheHitRate:           &r0,
		CreatedAt:              now,
	}); err != nil {
		t.Fatal(err)
	}

	summary, err := store.GetContextStats("agy-legacy-sync", 30, 20)
	if err != nil {
		t.Fatalf("GetContextStats: %v", err)
	}
	if len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("expected 1 harness evaluation, got %+v", summary.HarnessEvaluations)
	}
	ev := summary.HarnessEvaluations[0]
	if ev.WarmTurnCount != 2 || ev.AvgCacheHitRate != 0.48 {
		t.Fatalf("expected WarmTurnCount=2 and AvgCacheHitRate=0.48 (ignoring legacy unmeasured 0.0 rows), got %+v", ev)
	}
}
