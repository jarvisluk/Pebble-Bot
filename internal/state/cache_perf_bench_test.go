package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func seedCachePerfStore(b *testing.B) *Store {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "cache_perf.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()

	// Seed profiles
	for _, h := range []string{"claude", "codex", "agy", "opencode"} {
		_ = st.UpsertCacheWindowProfile(CacheWindowProfile{
			ProfileKey:      h + "::default::default",
			Harness:         h,
			Provider:        "default",
			Model:           "default",
			Status:          "learned",
			EstimatedTTLSec: 300,
			LowerBoundSec:   240,
			UpperBoundSec:   360,
			SampleCount:     20,
			UpdatedAt:       formatFixedUTC(now),
		})
	}

	// Seed sessions + messages
	harnesses := []string{"claude", "codex", "agy", "opencode"}
	for sIdx := 0; sIdx < 20; sIdx++ {
		botID := fmt.Sprintf("bot-%d", sIdx%4)
		hName := harnesses[sIdx%len(harnesses)]
		sess, err := st.EnsureActiveSession(botID, hName, "model-x")
		if err != nil {
			b.Fatal(err)
		}
		for turn := 1; turn <= 10; turn++ {
			hitRate := 0.82
			_, err := st.AppendMessage(ChatMessage{
				BotID:                  botID,
				SessionID:              sess.ID,
				Turn:                   turn,
				Role:                   "assistant",
				From:                   "bot:" + botID,
				Text:                   "reply text",
				DurationMs:             1200 + int64(turn*50),
				InputTokens:            20000,
				OutputTokens:           500,
				CacheReadTokens:        16000,
				CacheWriteTokens:       2000,
				ContextTokens:          22000,
				FirstStepContextTokens: 18000,
				CacheHitRate:           &hitRate,
				OriginHost:             "mac-mini",
				CreatedAt:              formatFixedUTC(now.Add(-time.Duration(sIdx*60+turn) * time.Minute)),
			})
			if err != nil {
				b.Fatal(err)
			}
			passiveHit := -1
			if turn > 1 {
				if (sIdx+turn)%3 != 0 {
					passiveHit = 1
				} else {
					passiveHit = 0
				}
			}
			if err := st.UpsertTurnTelemetry(TurnTelemetryRow{
				SessionID:              sess.ID,
				Turn:                   turn,
				BotID:                  botID,
				Harness:                hName,
				Provider:               "default",
				Model:                  "model-x",
				InputTokens:            20000,
				OutputTokens:           500,
				CacheReadTokens:        16000,
				CacheWriteTokens:       2000,
				ContextTokens:          22000,
				FirstStepContextTokens: 18000,
				CacheHitRate:           hitRate,
				PassiveHit:             passiveHit,
				IdleSec:                180 + (turn%5)*60,
				EffectiveTTLSec:        300,
				DurationMs:             1200 + int64(turn*50),
				OriginHost:             "mac-mini",
				CreatedAt:              formatFixedUTC(now.Add(-time.Duration(sIdx*60+turn) * time.Minute)),
			}); err != nil {
				b.Fatal(err)
			}
		}
		if sIdx < 16 {
			_, _, _ = st.ArchiveActive(botID, "rotated", "", "")
		}
	}

	// Seed observations & rotations
	for i := 0; i < 300; i++ {
		hName := harnesses[i%len(harnesses)]
		_, err := st.AppendCacheWindowObservation(CacheWindowObservation{
			ProfileKey:      hName + "::default::default",
			BotID:           fmt.Sprintf("bot-%d", i%4),
			Harness:         hName,
			Provider:        "default",
			Model:           "default",
			Source:          "passive",
			IdleSec:         180 + (i%5)*60,
			Hit:             i%3 != 0,
			ContextTokens:   28000,
			CacheReadTokens: 21000,
			CreatedAt:       formatFixedUTC(now.Add(-time.Duration(i) * time.Hour)),
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 120; i++ {
		hName := harnesses[i%len(harnesses)]
		_, err := st.InsertContextRotation(ContextRotationRecord{
			BotID:                       fmt.Sprintf("bot-%d", i%4),
			OldSessionID:                fmt.Sprintf("old-%d", i),
			NewSessionID:                fmt.Sprintf("new-%d", i),
			Harness:                     hName,
			Provider:                    "default",
			Model:                       "default",
			Reason:                      "cache_expired",
			IdleSec:                     200 + (i%4)*100,
			PrevContextTokens:           45000,
			ActualFirstTurnContextTokens: 14000,
			SavedTokens:                 31000,
			CompletedAt:                 formatFixedUTC(now.Add(-time.Duration(i) * time.Hour)),
			CreatedAt:                   formatFixedUTC(now.Add(-time.Duration(i) * time.Hour)),
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	return st
}

func BenchmarkCachePerf_GetContextStats(b *testing.B) {
	st := seedCachePerfStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sum, err := st.GetContextStats("", 30, 20)
		if err != nil || sum == nil || len(sum.HarnessEvaluations) == 0 {
			b.Fatalf("GetContextStats: %v", err)
		}
	}
}

func BenchmarkCachePerf_ReconcileActiveSessionsTx_SingleActive(b *testing.B) {
	st := seedCachePerfStore(b)
	nowStr := formatFixedUTC(time.Now().UTC())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tx, err := st.db.Begin()
		if err != nil {
			b.Fatal(err)
		}
		_, err = reconcileActiveSessionsTx(tx, "bot-0", nowStr)
		_ = tx.Rollback()
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCachePerf_ReconcileActiveSessionsTx_MultiActive(b *testing.B) {
	st := seedCachePerfStore(b)
	now := time.Now().UTC()
	nowStr := formatFixedUTC(now)
	// Insert a second active session for bot-0 to benchmark conflict reconciliation.
	_, err := st.db.Exec(`
		INSERT INTO sessions (id, bot_id, runtime_session_id, harness, provider, model, status, created_at, last_active_at, turn_count)
		VALUES ('sess_dup_conflict', 'bot-0', '', 'claude', 'anthropic', 'claude-sonnet-4-6', 'active', ?, ?, 2)
	`, nowStr, nowStr)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tx, err := st.db.Begin()
		if err != nil {
			b.Fatal(err)
		}
		n, err := reconcileActiveSessionsTx(tx, "bot-0", nowStr)
		_ = tx.Rollback()
		if err != nil || n != 1 {
			b.Fatalf("reconcileActiveSessionsTx: n=%d err=%v", n, err)
		}
	}
}
