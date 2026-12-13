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
