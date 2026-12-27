package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestColdReasonAutoCompactedExpectedFreshAndCommit(t *testing.T) {
	t.Parallel()
	if !ColdReasonAutoCompacted.IsExpectedFreshColdStart() {
		t.Fatalf("expected ColdReasonAutoCompacted.IsExpectedFreshColdStart() to be true")
	}

	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}

	// CommitTurnOutcome with SetPendingColdReason persists atomically.
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:                "coder",
		SessionID:            sess.ID,
		SetPendingColdReason: ColdReasonAutoCompacted,
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome: %v", err)
	}

	got, err := st.ConsumePendingColdReason("coder", sess.ID)
	if err != nil {
		t.Fatalf("ConsumePendingColdReason: %v", err)
	}
	if got != ColdReasonAutoCompacted {
		t.Fatalf("pending cold reason = %q, want %q", got, ColdReasonAutoCompacted)
	}
	got2, err := st.ConsumePendingColdReason("coder", sess.ID)
	if err != nil {
		t.Fatalf("ConsumePendingColdReason second call: %v", err)
	}
	if got2 != ColdReasonNone {
		t.Fatalf("expected pending cold reason consumed once, got %q", got2)
	}

	// Verify GetContextStats excludes 0% hit-rate ColdReasonAutoCompacted turns from AvgCacheHitRate.
	zero := 0.0
	warm := 0.90
	now := time.Now().UTC()
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		AppendMessages: []ChatMessage{{
			BotID: "coder", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:coder",
			Text: "rebuilt after compact", CacheWriteTokens: 20000, ContextTokens: 20000,
			CacheHitRate: &zero, ColdReason: ColdReasonAutoCompacted,
		}},
		TurnTelemetry: &TurnTelemetryRow{
			SessionID: sess.ID, Turn: 2, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-5",
			CacheWriteTokens: 20000, ContextTokens: 20000, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1,
			ColdReason: ColdReasonAutoCompacted, CreatedAt: formatFixedUTC(now.Add(-2 * time.Minute)),
		},
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome turn 2: %v", err)
	}
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		AppendMessages: []ChatMessage{{
			BotID: "coder", SessionID: sess.ID, Turn: 3, Role: "assistant", From: "bot:coder",
			Text: "warm hit", CacheReadTokens: 18000, ContextTokens: 20000, CacheHitRate: &warm,
		}},
		TurnTelemetry: &TurnTelemetryRow{
			SessionID: sess.ID, Turn: 3, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-5",
			CacheReadTokens: 18000, ContextTokens: 20000, CacheHitRate: 0.90, PassiveHit: -1, IdleSec: -1,
			CreatedAt: formatFixedUTC(now.Add(-1 * time.Minute)),
		},
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome turn 3: %v", err)
	}

	summary, err := st.GetContextStats("coder", 7, 10)
	if err != nil {
		t.Fatalf("GetContextStats: %v", err)
	}
	var claudeStat *HarnessCacheEval
	for i := range summary.HarnessEvaluations {
		if summary.HarnessEvaluations[i].Harness == "claude" {
			claudeStat = &summary.HarnessEvaluations[i]
			break
		}
	}
	if claudeStat == nil {
		t.Fatalf("expected claude stats row, got %+v", summary.HarnessEvaluations)
	}
	if claudeStat.WarmTurnCount != 1 {
		t.Fatalf("WarmTurnCount = %d, want 1 (auto_compacted 0%% turn must be excluded)", claudeStat.WarmTurnCount)
	}
	if claudeStat.AvgCacheHitRate < 0.89 || claudeStat.AvgCacheHitRate > 0.91 {
		t.Fatalf("AvgCacheHitRate = %.4f, want ~0.90", claudeStat.AvgCacheHitRate)
	}
}

func TestColdReasonResumeFailuresCountAsZeroPercentHits(t *testing.T) {
	t.Parallel()
	if ColdReasonMissingRuntimeSession.IsExpectedFreshColdStart() {
		t.Fatalf("expected ColdReasonMissingRuntimeSession.IsExpectedFreshColdStart() to be false")
	}
	if ColdReasonResumeFailedFallback.IsExpectedFreshColdStart() {
		t.Fatalf("expected ColdReasonResumeFailedFallback.IsExpectedFreshColdStart() to be false")
	}

	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	now := time.Now().UTC()
	turns := []TurnTelemetryRow{
		{SessionID: sess.ID, Turn: 2, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-6", CacheWriteTokens: 20000, ContextTokens: 20000, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonResumeFailedFallback, CreatedAt: formatFixedUTC(now.Add(-3 * time.Minute))},
		{SessionID: sess.ID, Turn: 3, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-6", CacheWriteTokens: 20000, ContextTokens: 20000, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonMissingRuntimeSession, CreatedAt: formatFixedUTC(now.Add(-2 * time.Minute))},
		{SessionID: sess.ID, Turn: 4, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-6", CacheReadTokens: 18000, ContextTokens: 20000, CacheHitRate: 0.90, PassiveHit: -1, IdleSec: -1, CreatedAt: formatFixedUTC(now.Add(-1 * time.Minute))},
	}
	for i := range turns {
		if _, err := st.CommitTurnOutcome(TurnOutcomeCommit{BotID: "coder", SessionID: sess.ID, TurnTelemetry: &turns[i]}); err != nil {
			t.Fatalf("CommitTurnOutcome turn %d: %v", turns[i].Turn, err)
		}
	}
	summary, err := st.GetContextStats("coder", 7, 10)
	if err != nil || len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("GetContextStats = %+v err=%v", summary, err)
	}
	stats := summary.HarnessEvaluations
	if stats[0].WarmTurnCount != 3 {
		t.Fatalf("WarmTurnCount = %d, want 3 (resume failures must count as 0%% hits)", stats[0].WarmTurnCount)
	}
	if stats[0].AvgCacheHitRate < 0.29 || stats[0].AvgCacheHitRate > 0.31 {
		t.Fatalf("AvgCacheHitRate = %.4f, want ~0.30", stats[0].AvgCacheHitRate)
	}
	if stats[0].CacheHealth != "critical" {
		t.Fatalf("CacheHealth = %q, want critical", stats[0].CacheHealth)
	}
}

func TestColdReasonInstructionsUpdatedExpectedFresh(t *testing.T) {
	t.Parallel()
	if !ColdReasonInstructionsUpdated.IsExpectedFreshColdStart() {
		t.Fatalf("expected ColdReasonInstructionsUpdated.IsExpectedFreshColdStart() to be true")
	}

	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	now := time.Now().UTC()
	turns := []TurnTelemetryRow{
		{SessionID: sess.ID, Turn: 2, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-6", CacheWriteTokens: 20000, ContextTokens: 20000, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1, ColdReason: ColdReasonInstructionsUpdated, CreatedAt: formatFixedUTC(now.Add(-2 * time.Minute))},
		{SessionID: sess.ID, Turn: 3, BotID: "coder", Harness: "claude", Model: "claude-sonnet-4-6", CacheReadTokens: 18000, ContextTokens: 20000, CacheHitRate: 0.90, PassiveHit: -1, IdleSec: -1, CreatedAt: formatFixedUTC(now.Add(-1 * time.Minute))},
	}
	for i := range turns {
		if _, err := st.CommitTurnOutcome(TurnOutcomeCommit{BotID: "coder", SessionID: sess.ID, TurnTelemetry: &turns[i]}); err != nil {
			t.Fatalf("CommitTurnOutcome turn %d: %v", turns[i].Turn, err)
		}
	}
	summary, err := st.GetContextStats("coder", 7, 10)
	if err != nil || len(summary.HarnessEvaluations) != 1 {
		t.Fatalf("GetContextStats = %+v err=%v", summary, err)
	}
	stats := summary.HarnessEvaluations
	if stats[0].WarmTurnCount != 1 {
		t.Fatalf("WarmTurnCount = %d, want 1 (instructions_updated 0%% turn must be excluded)", stats[0].WarmTurnCount)
	}
	if stats[0].AvgCacheHitRate < 0.89 || stats[0].AvgCacheHitRate > 0.91 {
		t.Fatalf("AvgCacheHitRate = %.4f, want ~0.90", stats[0].AvgCacheHitRate)
	}
}
