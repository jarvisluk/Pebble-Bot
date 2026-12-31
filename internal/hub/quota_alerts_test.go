package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/push"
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

func TestEvaluateClusterQuotasForAlerts_DeduplicatesAndPrefersFreshNonSynthetic(t *testing.T) {
	t.Parallel()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-1", Name: "Leader"}
	})
	h.push = push.NewManager(h.Config(), h.Store())

	cfg := state.DefaultQuotaAlertsConfig()
	cfg.Enabled = true
	cfg.WarnPercent = 20
	cfg.CriticalPercent = 5
	cfg.AccountAliases = map[string]string{
		"mbp-1:claude":    "Team Claude",
		"mac-mini:claude": "team claude",
	}

	now := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	resetAt := "2026-12-31T18:00:00Z"
	f := func(v float64) *float64 { return &v }

	quotas := []harness.HarnessQuota{
		// Same codex email on two hosts: stale 60% vs fresh 14% -> merged alert state must reflect 14% (warn).
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "user@example.com",
			PeerID:    "mbp-1",
			FetchedAt: "2026-12-31T13:40:00Z",
			Groups: []harness.QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []harness.QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour",
					Window:           "5h",
					RemainingPercent: f(60),
					ResetAt:          resetAt,
				}},
			}},
		},
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "USER@EXAMPLE.COM",
			PeerID:    "mac-mini",
			FetchedAt: "2026-12-31T13:58:00Z",
			Groups: []harness.QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []harness.QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour",
					Window:           "5h",
					RemainingPercent: f(14),
					ResetAt:          resetAt,
				}},
			}},
		},
		// Aliased claude on two hosts: newer syntheticReset=true (100%) must NOT beat real non-synthetic 16% (warn).
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "mbp-1",
			FetchedAt: "2026-12-31T13:59:00Z",
			Groups: []harness.QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []harness.QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					RemainingPercent: f(100),
					SyntheticReset:   true,
				}},
			}},
		},
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "mac-mini",
			FetchedAt: "2026-12-31T13:55:00Z",
			Groups: []harness.QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []harness.QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					RemainingPercent: f(16),
					ResetAt:          resetAt,
					SyntheticReset:   false,
				}},
			}},
		},
		// Unaliased claude on predator stays separate.
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "predator",
			FetchedAt: "2026-12-31T13:57:00Z",
			Groups: []harness.QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []harness.QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					RemainingPercent: f(88),
					ResetAt:          resetAt,
				}},
			}},
		},
		// Credit-only grok with team:<id> and dsh must still be excluded from percentage alert state.
		{
			HarnessID: "grok",
			Label:     "Grok",
			Installed: true,
			Status:    "ok",
			Account:   "team:tm_1",
			PeerID:    "mbp-1",
			FetchedAt: "2026-12-31T13:58:00Z",
			Groups: []harness.QuotaGroup{{
				ID:   "grok",
				Name: "Grok",
				Buckets: []harness.QuotaBucket{{
					ID:               "bal",
					Label:            "Balance",
					RemainingPercent: f(1),
				}},
			}},
		},
		{
			HarnessID: "dsh",
			Label:     "DeepSeek",
			Installed: true,
			Status:    "ok",
			PeerID:    "mbp-1",
			FetchedAt: "2026-12-31T13:58:00Z",
			Groups: []harness.QuotaGroup{{
				ID:   "dsh",
				Name: "DeepSeek",
				Buckets: []harness.QuotaBucket{{
					ID:               "bal",
					Label:            "Balance",
					RemainingPercent: f(1),
				}},
			}},
		},
	}

	h.evaluateClusterQuotasForAlerts(cfg, quotas, now)

	codexKey, _ := harness.NormalizeAccountKey("codex", "mac-mini", "user@example.com", cfg.AccountAliases)
	codexSt, err := h.Store().GetQuotaAlertState(codexKey, "codex-5h")
	if err != nil || codexSt == nil {
		t.Fatalf("expected persisted codex alert state, got st=%+v err=%v", codexSt, err)
	}
	if codexSt.LastLevel != quotaLevelWarn || codexSt.LastRemainingPct != 14 {
		t.Fatalf("expected codex state level=warn rem=14, got %+v", codexSt)
	}

	claudeMergedKey, _ := harness.NormalizeAccountKey("claude", "mbp-1", "", cfg.AccountAliases)
	claudeMergedSt, err := h.Store().GetQuotaAlertState(claudeMergedKey, "five_hour")
	if err != nil || claudeMergedSt == nil {
		t.Fatalf("expected persisted merged claude alert state, got st=%+v err=%v", claudeMergedSt, err)
	}
	if claudeMergedSt.LastLevel != quotaLevelWarn || claudeMergedSt.LastRemainingPct != 16 || claudeMergedSt.LastSyntheticReset {
		t.Fatalf("expected merged claude state level=warn rem=16 synthetic=false, got %+v", claudeMergedSt)
	}

	claudeSepKey, _ := harness.NormalizeAccountKey("claude", "predator", "", cfg.AccountAliases)
	claudeSepSt, err := h.Store().GetQuotaAlertState(claudeSepKey, "five_hour")
	if err != nil || claudeSepSt == nil {
		t.Fatalf("expected separate unaliased claude state for predator, got st=%+v err=%v", claudeSepSt, err)
	}
	if claudeSepSt.LastLevel != quotaLevelOK || claudeSepSt.LastRemainingPct != 88 {
		t.Fatalf("expected predator claude state level=ok rem=88, got %+v", claudeSepSt)
	}

	grokKey, _ := harness.NormalizeAccountKey("grok", "mbp-1", "team:tm_1", cfg.AccountAliases)
	if grokSt, err := h.Store().GetQuotaAlertState(grokKey, "bal"); err != nil || grokSt != nil {
		t.Fatalf("expected grok excluded from alert state, got st=%+v err=%v", grokSt, err)
	}
	dshKey, _ := harness.NormalizeAccountKey("dsh", "mbp-1", "", cfg.AccountAliases)
	if dshSt, err := h.Store().GetQuotaAlertState(dshKey, "bal"); err != nil || dshSt != nil {
		t.Fatalf("expected dsh excluded from alert state, got st=%+v err=%v", dshSt, err)
	}
}
