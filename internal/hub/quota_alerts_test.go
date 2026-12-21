package hub

import (
	"bot-hub/internal/state"
	"testing"
	"time"
)

func TestEvaluateQuotaBucketAlert_Table(t *testing.T) {
	t.Parallel()
	baseNow := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)
	reset1 := "2026-12-21T18:00:00Z"
	reset1Jitter := "2026-12-21T18:03:00Z" // within 5m jitter -> same cycle
	reset2 := "2026-12-21T23:00:00Z"       // > 5m -> rolled over

	baseCfg := state.DefaultQuotaAlertsConfig()
	baseCfg.Enabled = true
	baseCfg.WarnPercent = 20
	baseCfg.CriticalPercent = 5
	baseCfg.HysteresisPercent = 5
	baseCfg.ResetNotify = true

	sample := func(harnessID string, rem float64, resetAt string, synth bool) QuotaAlertSample {
		return QuotaAlertSample{
			AccountKey:       "acct:" + harnessID + ":id:0123456789abcdef",
			DisplayLabel:     "user@example.com",
			HarnessID:        harnessID,
			HarnessLabel:     harnessID,
			BucketID:         "primary_5h",
			BucketLabel:      "5-hour",
			Window:           "5h",
			RemainingPercent: rem,
			HasRemaining:     true,
			ResetAt:          resetAt,
			SyntheticReset:   synth,
		}
	}

	t.Run("credit-only grok and dsh are excluded", func(t *testing.T) {
		for _, hID := range []string{"grok", "dsh"} {
			_, evs := EvaluateQuotaBucketAlert(baseCfg, nil, sample(hID, 1, reset1, false), baseNow)
			if len(evs) != 0 {
				t.Fatalf("%s must not emit alerts, got %+v", hID, evs)
			}
		}
	})

	t.Run("warn critical and hysteresis prevent flapping", func(t *testing.T) {
		// Drop to 18% -> warn
		st, evs := EvaluateQuotaBucketAlert(baseCfg, nil, sample("codex", 18, reset1, false), baseNow)
		if len(evs) != 1 || evs[0].Kind != "quota_warn" {
			t.Fatalf("expected single quota_warn, got %+v", evs)
		}
		// Bounce to 23% (<= 20+5) -> stays warn, no duplicate
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, sample("codex", 23, reset1, false), baseNow.Add(time.Minute))
		if len(evs) != 0 || st.LastLevel != quotaLevelWarn {
			t.Fatalf("expected no event and stay warn, got level=%s evs=%+v", st.LastLevel, evs)
		}
		// Drop to 5% -> critical
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, sample("codex", 5, reset1, false), baseNow.Add(2*time.Minute))
		if len(evs) != 1 || evs[0].Kind != "quota_critical" {
			t.Fatalf("expected single quota_critical, got %+v", evs)
		}
		// Bounce to 8% (<= 5+5) -> stays critical
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, sample("codex", 8, reset1, false), baseNow.Add(3*time.Minute))
		if len(evs) != 0 || st.LastLevel != quotaLevelCritical {
			t.Fatalf("expected stay critical, got level=%s evs=%+v", st.LastLevel, evs)
		}
		// Drop back to 4% -> no duplicate critical in same cycle
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, sample("codex", 4, reset1, false), baseNow.Add(4*time.Minute))
		if len(evs) != 0 {
			t.Fatalf("expected no duplicate critical, got %+v", evs)
		}
	})

	t.Run("resetAt jitter <= 5m stays in same cycle; > 5m rolls over and emits reset", func(t *testing.T) {
		st, _ := EvaluateQuotaBucketAlert(baseCfg, nil, sample("codex", 15, reset1, false), baseNow)
		oldCycle := st.CycleKey
		// 3m jitter -> NOT a rollover
		st, evs := EvaluateQuotaBucketAlert(baseCfg, &st, sample("codex", 14, reset1Jitter, false), baseNow.Add(5*time.Minute))
		if len(evs) != 0 || st.CycleKey != oldCycle {
			t.Fatalf("3m jitter must keep same cycle, got old=%s new=%s evs=%+v", oldCycle, st.CycleKey, evs)
		}
		// 5h rollover -> quota_reset emitted, level resets to ok
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, sample("codex", 100, reset2, false), baseNow.Add(4*time.Hour))
		if len(evs) != 1 || evs[0].Kind != "quota_reset" {
			t.Fatalf("expected quota_reset on rollover, got %+v", evs)
		}
		if st.LastLevel != quotaLevelOK || st.WarnSentAt != "" || st.CriticalSentAt != "" {
			t.Fatalf("expected cleared alert markers after rollover, got %+v", st)
		}
	})

	t.Run("agy empty resetAt uses stable no-reset cycle across hours", func(t *testing.T) {
		st, evs := EvaluateQuotaBucketAlert(baseCfg, nil, sample("agy", 15, "", false), baseNow)
		if len(evs) != 1 || evs[0].Kind != "quota_warn" {
			t.Fatalf("expected initial warn, got %+v", evs)
		}
		cycle1 := st.CycleKey
		// 3 hours later with empty resetAt -> must NOT generate a new hourly cycle or re-warn
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, sample("agy", 14, "", false), baseNow.Add(3*time.Hour))
		if len(evs) != 0 || st.CycleKey != cycle1 {
			t.Fatalf("empty resetAt must remain in same cycle, got %s vs %s evs=%+v", cycle1, st.CycleKey, evs)
		}
	})

	t.Run("claude synthetic 100% never triggers quota_reset", func(t *testing.T) {
		st, _ := EvaluateQuotaBucketAlert(baseCfg, nil, sample("claude", 12, reset1, false), baseNow)
		st, evs := EvaluateQuotaBucketAlert(baseCfg, &st, sample("claude", 100, "", true), baseNow.Add(5*time.Hour))
		if len(evs) != 0 {
			t.Fatalf("synthetic reset must NEVER emit alerts, got %+v", evs)
		}
		if !st.LastSyntheticReset {
			t.Fatalf("expected LastSyntheticReset=true")
		}
	})

	t.Run("quiet hours suppresses warn and allows critical bypass", func(t *testing.T) {
		dndCfg := baseCfg
		dndCfg.QuietHoursEnabled = true
		dndCfg.QuietHoursStart = "23:00"
		dndCfg.QuietHoursEnd = "08:00"
		dndCfg.CriticalBypassDND = true
		night := time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC)

		st, evs := EvaluateQuotaBucketAlert(dndCfg, nil, sample("codex", 15, reset1, false), night)
		if len(evs) != 1 || evs[0].Kind != "quota_warn" || !evs[0].Suppressed {
			t.Fatalf("expected suppressed warn during quiet hours, got %+v", evs)
		}
		_, evs = EvaluateQuotaBucketAlert(dndCfg, &st, sample("codex", 3, reset1, false), night.Add(time.Minute))
		if len(evs) != 1 || evs[0].Kind != "quota_critical" || evs[0].Suppressed || evs[0].Level != "time-sensitive" {
			t.Fatalf("expected time-sensitive unsuppressed critical bypass, got %+v", evs)
		}
	})

	t.Run("reset soon only triggers when low by default", func(t *testing.T) {
		rsCfg := baseCfg
		rsCfg.ResetSoonMinutes = 30
		rsCfg.ResetSoonOnlyWhenLow = true
		soonReset := baseNow.Add(20 * time.Minute).Format(time.RFC3339)

		// At 90% remaining -> no reset_soon noise
		_, evs := EvaluateQuotaBucketAlert(rsCfg, nil, sample("codex", 90, soonReset, false), baseNow)
		if len(evs) != 0 {
			t.Fatalf("expected no reset_soon at 90%% remaining, got %+v", evs)
		}
		// At 15% remaining (warn) -> emits warn + reset_soon
		_, evs = EvaluateQuotaBucketAlert(rsCfg, nil, sample("codex", 15, soonReset, false), baseNow)
		var sawSoon bool
		for _, ev := range evs {
			if ev.Kind == "quota_reset_soon" {
				sawSoon = true
			}
		}
		if !sawSoon {
			t.Fatalf("expected quota_reset_soon when low, got %+v", evs)
		}
	})
}
