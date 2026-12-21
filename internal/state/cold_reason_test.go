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

	// Verify getHarnessCacheEvaluations excludes 0% hit-rate ColdReasonAutoCompacted turns from AvgCacheHitRate.
	zero := 0.0
	warm := 0.90
	cutoff := time.Now().UTC().Add(-time.Hour).Format(FixedWidthUTCFormat)
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		AppendMessages: []ChatMessage{
			{
				BotID:            "coder",
				SessionID:        sess.ID,
				Turn:             2,
				Role:             "assistant",
				From:             "bot:coder",
				Text:             "rebuilt after compact",
				CacheWriteTokens: 20000,
				ContextTokens:    20000,
				CacheHitRate:     &zero,
				ColdReason:       ColdReasonAutoCompacted,
			},
			{
				BotID:           "coder",
				SessionID:       sess.ID,
				Turn:            3,
				Role:            "assistant",
				From:            "bot:coder",
				Text:            "warm hit",
				CacheReadTokens: 18000,
				ContextTokens:   20000,
				CacheHitRate:    &warm,
			},
		},
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome messages: %v", err)
	}

	stats, err := st.getHarnessCacheEvaluations("coder", cutoff)
	if err != nil {
		t.Fatalf("getHarnessCacheEvaluations: %v", err)
	}
	var claudeStat *HarnessCacheEval
	for i := range stats {
		if stats[i].Harness == "claude" {
			claudeStat = &stats[i]
			break
		}
	}
	if claudeStat == nil {
		t.Fatalf("expected claude stats row, got %+v", stats)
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
	zero, warm := 0.0, 0.90
	cutoff := time.Now().UTC().Add(-time.Hour).Format(FixedWidthUTCFormat)
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		AppendMessages: []ChatMessage{
			{BotID: "coder", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:coder", Text: "resume failed", CacheWriteTokens: 20000, ContextTokens: 20000, CacheHitRate: &zero, ColdReason: ColdReasonResumeFailedFallback},
			{BotID: "coder", SessionID: sess.ID, Turn: 3, Role: "assistant", From: "bot:coder", Text: "missing runtime", CacheWriteTokens: 20000, ContextTokens: 20000, CacheHitRate: &zero, ColdReason: ColdReasonMissingRuntimeSession},
			{BotID: "coder", SessionID: sess.ID, Turn: 4, Role: "assistant", From: "bot:coder", Text: "warm hit", CacheReadTokens: 18000, ContextTokens: 20000, CacheHitRate: &warm},
		},
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome: %v", err)
	}
	stats, err := st.getHarnessCacheEvaluations("coder", cutoff)
	if err != nil || len(stats) != 1 {
		t.Fatalf("getHarnessCacheEvaluations = %+v err=%v", stats, err)
	}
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
	zero, warm := 0.0, 0.90
	cutoff := time.Now().UTC().Add(-time.Hour).Format(FixedWidthUTCFormat)
	_, err = st.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		AppendMessages: []ChatMessage{
			{BotID: "coder", SessionID: sess.ID, Turn: 2, Role: "assistant", From: "bot:coder", Text: "rebuilt after AGENTS.md edit", CacheWriteTokens: 20000, ContextTokens: 20000, CacheHitRate: &zero, ColdReason: ColdReasonInstructionsUpdated},
			{BotID: "coder", SessionID: sess.ID, Turn: 3, Role: "assistant", From: "bot:coder", Text: "warm hit", CacheReadTokens: 18000, ContextTokens: 20000, CacheHitRate: &warm},
		},
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome: %v", err)
	}
	stats, err := st.getHarnessCacheEvaluations("coder", cutoff)
	if err != nil || len(stats) != 1 {
		t.Fatalf("getHarnessCacheEvaluations = %+v err=%v", stats, err)
	}
	if stats[0].WarmTurnCount != 1 {
		t.Fatalf("WarmTurnCount = %d, want 1 (instructions_updated 0%% turn must be excluded)", stats[0].WarmTurnCount)
	}
	if stats[0].AvgCacheHitRate < 0.89 || stats[0].AvgCacheHitRate > 0.91 {
		t.Fatalf("AvgCacheHitRate = %.4f, want ~0.90", stats[0].AvgCacheHitRate)
	}
}
