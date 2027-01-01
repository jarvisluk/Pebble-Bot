package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"sync"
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

type quotaRecordingPushSender struct {
	mu   sync.Mutex
	reqs []push.SendRequest
}

func (s *quotaRecordingPushSender) Send(_ context.Context, req push.SendRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	return nil
}

func (s *quotaRecordingPushSender) Mode() string {
	return "test"
}

func (s *quotaRecordingPushSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
}

func (s *quotaRecordingPushSender) list() []push.SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]push.SendRequest, len(s.reqs))
	copy(out, s.reqs)
	return out
}

func TestEvaluateQuotaBucketAlert_IdleFullSlidingResetNeverFalsePositives(t *testing.T) {
	t.Parallel()

	baseCfg := state.DefaultQuotaAlertsConfig()
	baseCfg.Enabled = true
	baseCfg.ResetNotify = true
	baseCfg.WarnPercent = 20
	baseCfg.CriticalPercent = 5

	baseNow := time.Date(2027, 1, 1, 0, 25, 0, 0, time.UTC)

	engines := []struct {
		name     string
		harness  string
		bucketID string
		window   string
	}{
		{name: "codex-5h", harness: "codex", bucketID: "codex-primary-5h", window: "5h"},
		{name: "codex-weekly", harness: "codex", bucketID: "codex-secondary-weekly", window: "weekly"},
		{name: "agy-gemini-5h", harness: "agy", bucketID: "gemini-5h", window: "5h"},
		{name: "claude-5h", harness: "claude", bucketID: "five_hour", window: "5h"},
	}

	for _, eng := range engines {
		t.Run(eng.name+" full idle sliding resetAt zero false resets", func(t *testing.T) {
			var prev *state.QuotaAlertState
			// Simulate 24 consecutive 5-minute polls (2 hours) where remaining stays 100%
			// and upstream returns a sliding resetAt = now + 5h (>5m every 2 polls).
			for i := 0; i < 24; i++ {
				now := baseNow.Add(time.Duration(i*5) * time.Minute)
				resetAt := now.Add(5 * time.Hour).Format(time.RFC3339)
				next, evs := EvaluateQuotaBucketAlert(baseCfg, prev, QuotaAlertSample{
					AccountKey:       "acct:" + eng.harness + ":id:0123456789abcdef",
					DisplayLabel:     "user@example.com",
					HarnessID:        eng.harness,
					HarnessLabel:     eng.harness,
					BucketID:         eng.bucketID,
					BucketLabel:      eng.bucketID,
					Window:           eng.window,
					RemainingPercent: 100,
					HasRemaining:     true,
					ResetAt:          resetAt,
				}, now)
				if len(evs) != 0 {
					t.Fatalf("poll %d (%s): idle full bucket must emit 0 alerts, got %+v", i, eng.name, evs)
				}
				if next.ResetSentAt != "" || next.ResetSentCycle != "" {
					t.Fatalf("poll %d (%s): idle full bucket must not stamp ResetSent*, got %+v", i, eng.name, next)
				}
				cp := next
				prev = &cp
			}
		})
	}

	t.Run("rounding jitter and edge boundaries never trigger false reset", func(t *testing.T) {
		mkSample := func(rem float64, resetAt string) QuotaAlertSample {
			return QuotaAlertSample{
				AccountKey:       "acct:codex:id:0123456789abcdef",
				DisplayLabel:     "user@example.com",
				HarnessID:        "codex",
				HarnessLabel:     "Codex",
				BucketID:         "codex-primary-5h",
				BucketLabel:      "5-Hour",
				Window:           "5h",
				RemainingPercent: rem,
				HasRemaining:     true,
				ResetAt:          resetAt,
			}
		}

		// 1. Float/rounding jitter near 100% (99.6% -> 100.0%, 99.0% -> 100.0%) with sliding resetAt.
		for _, prevRem := range []float64{100.0, 99.9, 99.6, 99.0} {
			st, _ := EvaluateQuotaBucketAlert(baseCfg, nil, mkSample(prevRem, baseNow.Add(5*time.Hour).Format(time.RFC3339)), baseNow)
			_, evs := EvaluateQuotaBucketAlert(baseCfg, &st, mkSample(100.0, baseNow.Add(5*time.Hour+15*time.Minute).Format(time.RFC3339)), baseNow.Add(15*time.Minute))
			if len(evs) != 0 {
				t.Fatalf("jitter %.1f%% -> 100%% must not trigger quota_reset, got %+v", prevRem, evs)
			}
		}

		// 2. Missing historical observation (uninitialized prev with zero LastRemainingPct and empty timestamps).
		missingPrev := &state.QuotaAlertState{
			AccountKey:       "acct:codex:id:0123456789abcdef",
			HarnessID:        "codex",
			BucketID:         "codex-primary-5h",
			LastResetAt:      baseNow.Add(5 * time.Hour).Format(time.RFC3339),
			CycleKey:         "acct:codex:id:0123456789abcdef:codex-primary-5h:old",
			LastLevel:        quotaLevelOK,
			LastRemainingPct: 0, // zero value without LastObservedAt/UpdatedAt
		}
		_, evs := EvaluateQuotaBucketAlert(baseCfg, missingPrev, mkSample(100.0, baseNow.Add(10*time.Hour).Format(time.RFC3339)), baseNow.Add(5*time.Hour))
		if len(evs) != 0 {
			t.Fatalf("missing historical observation must not trigger quota_reset, got %+v", evs)
		}

		// 3. Stale backwards resetAt jump must not trigger quota_reset even if remaining is higher.
		st, _ := EvaluateQuotaBucketAlert(baseCfg, nil, mkSample(20.0, baseNow.Add(5*time.Hour).Format(time.RFC3339)), baseNow)
		stBack, evs := EvaluateQuotaBucketAlert(baseCfg, &st, mkSample(80.0, baseNow.Add(1*time.Hour).Format(time.RFC3339)), baseNow.Add(5*time.Minute))
		if len(evs) != 0 {
			t.Fatalf("stale backwards resetAt must not emit quota_reset, got %+v", evs)
		}
		if stBack.LastResetAt != st.LastResetAt {
			t.Fatalf("stale backwards resetAt must not regress LastResetAt: got %q want %q", stBack.LastResetAt, st.LastResetAt)
		}

		// 4. Unchanged or draining low quota with drifting resetAt (>5m) emits neither quota_reset nor duplicate warn.
		stWarn, evsWarn := EvaluateQuotaBucketAlert(baseCfg, nil, mkSample(15.0, baseNow.Add(5*time.Hour).Format(time.RFC3339)), baseNow)
		if len(evsWarn) != 1 || evsWarn[0].Kind != "quota_warn" {
			t.Fatalf("expected initial warn, got %+v", evsWarn)
		}
		stDrift, evsDrift := EvaluateQuotaBucketAlert(baseCfg, &stWarn, mkSample(14.0, baseNow.Add(5*time.Hour+12*time.Minute).Format(time.RFC3339)), baseNow.Add(12*time.Minute))
		if len(evsDrift) != 0 {
			t.Fatalf("draining quota with shifted resetAt must not emit reset or duplicate warn, got %+v", evsDrift)
		}
		if stDrift.LastLevel != quotaLevelWarn || stDrift.WarnSentAt == "" {
			t.Fatalf("expected warn state preserved on non-reset shift, got %+v", stDrift)
		}
	})
}

func TestEvaluateQuotaBucketAlert_RealConsumptionResetsOnceThenIdleSilent(t *testing.T) {
	t.Parallel()

	baseCfg := state.DefaultQuotaAlertsConfig()
	baseCfg.Enabled = true
	baseCfg.ResetNotify = true
	baseCfg.WarnPercent = 20
	baseCfg.CriticalPercent = 5

	t0 := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)

	t.Run("partial consumption resets once then idle sliding resetAt stays silent", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			harness  string
			consumed float64
			restored float64
		}{
			{name: "codex-small-partial", harness: "codex", consumed: 98, restored: 100},
			{name: "codex-partial", harness: "codex", consumed: 70, restored: 100},
			{name: "codex-heavy-partial-rebound", harness: "codex", consumed: 10, restored: 85},
			{name: "agy-partial", harness: "agy", consumed: 80, restored: 100},
			{name: "claude-partial", harness: "claude", consumed: 60, restored: 100},
		} {
			t.Run(tc.name, func(t *testing.T) {
				mk := func(rem float64, resetAt string) QuotaAlertSample {
					return QuotaAlertSample{
						AccountKey:       "acct:" + tc.harness + ":id:0123456789abcdef",
						DisplayLabel:     "user@example.com",
						HarnessID:        tc.harness,
						HarnessLabel:     tc.harness,
						BucketID:         "primary-5h",
						BucketLabel:      "5-Hour",
						Window:           "5h",
						RemainingPercent: rem,
						HasRemaining:     true,
						ResetAt:          resetAt,
					}
				}
				// Start at consumed state with fixed resetAt.
				st, _ := EvaluateQuotaBucketAlert(baseCfg, nil, mk(tc.consumed, t0.Add(5*time.Hour).Format(time.RFC3339)), t0)
				// Real rollover to restored remaining -> must fire exactly 1 quota_reset.
				tReset := t0.Add(5*time.Hour + 5*time.Minute)
				st, evs := EvaluateQuotaBucketAlert(baseCfg, &st, mk(tc.restored, tReset.Add(5*time.Hour).Format(time.RFC3339)), tReset)
				if len(evs) != 1 || evs[0].Kind != "quota_reset" {
					t.Fatalf("expected 1 quota_reset on real recovery (%.0f%% -> %.0f%%), got %+v", tc.consumed, tc.restored, evs)
				}
				// Subsequent 10 idle polls with sliding resetAt (+5m each) must emit 0 alerts.
				for i := 1; i <= 10; i++ {
					now := tReset.Add(time.Duration(i*5) * time.Minute)
					var nextEvs []QuotaAlertEvent
					st, nextEvs = EvaluateQuotaBucketAlert(baseCfg, &st, mk(tc.restored, now.Add(5*time.Hour).Format(time.RFC3339)), now)
					if len(nextEvs) != 0 {
						t.Fatalf("idle poll %d after reset emitted unexpected alert: %+v", i, nextEvs)
					}
				}
			})
		}
	})

	t.Run("agy omitted resetAt after real reset triggers once then stays silent", func(t *testing.T) {
		mk := func(rem float64, resetAt string) QuotaAlertSample {
			return QuotaAlertSample{
				AccountKey:       "acct:agy:id:0123456789abcdef",
				DisplayLabel:     "user@example.com",
				HarnessID:        "agy",
				HarnessLabel:     "Antigravity",
				BucketID:         "gemini-5h",
				BucketLabel:      "Gemini 5h",
				Window:           "5h",
				RemainingPercent: rem,
				HasRemaining:     true,
				ResetAt:          resetAt,
			}
		}
		st, _ := EvaluateQuotaBucketAlert(baseCfg, nil, mk(40, t0.Add(5*time.Hour).Format(time.RFC3339)), t0)
		// Cycle resets back to 100% and AGY omits reset_time.
		tReset := t0.Add(5*time.Hour + 5*time.Minute)
		st, evs := EvaluateQuotaBucketAlert(baseCfg, &st, mk(100, ""), tReset)
		if len(evs) != 1 || evs[0].Kind != "quota_reset" {
			t.Fatalf("expected 1 quota_reset when AGY resets to 100%% with empty resetAt, got %+v", evs)
		}
		// Subsequent idle polls (empty resetAt, then sliding resetAt) must stay silent.
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, mk(100, ""), tReset.Add(5*time.Minute))
		if len(evs) != 0 {
			t.Fatalf("expected 0 alerts on follow-up idle empty resetAt, got %+v", evs)
		}
		st, evs = EvaluateQuotaBucketAlert(baseCfg, &st, mk(100, tReset.Add(5*time.Hour+15*time.Minute).Format(time.RFC3339)), tReset.Add(15*time.Minute))
		if len(evs) != 0 {
			t.Fatalf("expected 0 alerts when sliding resetAt reappears at 100%%, got %+v", evs)
		}
	})

	t.Run("claude synthetic reset followed by real post-reset respects consumption", func(t *testing.T) {
		mk := func(rem float64, resetAt string, synth bool) QuotaAlertSample {
			return QuotaAlertSample{
				AccountKey:       "acct:claude:host:mbp",
				DisplayLabel:     "Claude",
				HarnessID:        "claude",
				HarnessLabel:     "Claude",
				BucketID:         "five_hour",
				BucketLabel:      "5-Hour",
				Window:           "5h",
				RemainingPercent: rem,
				HasRemaining:     true,
				ResetAt:          resetAt,
				SyntheticReset:   synth,
			}
		}
		// Idle 100% -> synthetic -> real 100% with new resetAt => 0 alerts.
		stIdle, _ := EvaluateQuotaBucketAlert(baseCfg, nil, mk(100, "", false), t0)
		stIdle, evs := EvaluateQuotaBucketAlert(baseCfg, &stIdle, mk(100, "", true), t0.Add(5*time.Hour))
		if len(evs) != 0 {
			t.Fatalf("synthetic reset must emit 0 alerts, got %+v", evs)
		}
		_, evs = EvaluateQuotaBucketAlert(baseCfg, &stIdle, mk(100, t0.Add(10*time.Hour).Format(time.RFC3339), false), t0.Add(5*time.Hour+5*time.Minute))
		if len(evs) != 0 {
			t.Fatalf("idle 100%% -> 100%% post-synthetic must emit 0 alerts, got %+v", evs)
		}

		// Consumed 60% -> synthetic -> real 100% with new resetAt => 1 quota_reset.
		stUsed, _ := EvaluateQuotaBucketAlert(baseCfg, nil, mk(60, "", false), t0)
		stUsed, _ = EvaluateQuotaBucketAlert(baseCfg, &stUsed, mk(100, "", true), t0.Add(5*time.Hour))
		_, evs = EvaluateQuotaBucketAlert(baseCfg, &stUsed, mk(100, t0.Add(10*time.Hour).Format(time.RFC3339), false), t0.Add(5*time.Hour+5*time.Minute))
		if len(evs) != 1 || evs[0].Kind != "quota_reset" {
			t.Fatalf("consumed 60%% -> 100%% post-synthetic must emit 1 quota_reset, got %+v", evs)
		}
	})
}

func TestEvaluateClusterQuotasForAlerts_EndToEndIdleSlidingZeroPushes(t *testing.T) {
	t.Parallel()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-1", Name: "Leader"}
	})
	sender := &quotaRecordingPushSender{}
	h.push = push.NewManagerWithSender(h.Store(), sender)
	if err := h.Store().UpsertPushDevice(state.PushDevice{
		DeviceID:  "dev-ios-1",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "ai.pebble.ios",
		PushToken: "tok-quota-idle-1",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}

	cfg := state.DefaultQuotaAlertsConfig()
	cfg.Enabled = true
	cfg.ResetNotify = true
	cfg.DailyCap = 10

	f := func(v float64) *float64 { return &v }
	baseNow := time.Date(2027, 1, 1, 0, 29, 0, 0, time.UTC)

	// Run 20 ticks across Codex + AGY idle at 100% with sliding resetAt (+5m per tick).
	for i := 0; i < 20; i++ {
		now := baseNow.Add(time.Duration(i*5) * time.Minute)
		resetAt := now.Add(5 * time.Hour).Format(time.RFC3339)
		quotas := []harness.HarnessQuota{
			{
				HarnessID: "codex",
				Label:     "Codex",
				Installed: true,
				Status:    "ok",
				Account:   "user@example.com",
				PeerID:    "leader-1",
				FetchedAt: now.Format(time.RFC3339),
				Groups: []harness.QuotaGroup{{
					ID:   "codex",
					Name: "Codex",
					Buckets: []harness.QuotaBucket{{
						ID:               "codex-primary-5h",
						Label:            "5-Hour Limit",
						Window:           "5h",
						UsedPercent:      f(0),
						RemainingPercent: f(100),
						ResetAt:          resetAt,
					}},
				}},
			},
			{
				HarnessID: "agy",
				Label:     "Antigravity",
				Installed: true,
				Status:    "ok",
				Account:   "user@example.com",
				PeerID:    "leader-1",
				FetchedAt: now.Format(time.RFC3339),
				Groups: []harness.QuotaGroup{{
					ID:   "gemini",
					Name: "Gemini",
					Buckets: []harness.QuotaBucket{{
						ID:               "gemini-5h",
						Label:            "Gemini 5h",
						Window:           "5h",
						UsedPercent:      f(0),
						RemainingPercent: f(100),
						ResetAt:          resetAt,
					}},
				}},
			},
		}
		h.evaluateClusterQuotasForAlerts(cfg, quotas, now)
	}

	if got := sender.count(); got != 0 {
		t.Fatalf("expected 0 push notifications for idle full sliding resetAt, got %d (%+v)", got, sender.list())
	}
	dayStart := formatFixedUTCString(baseNow.UTC().Truncate(24 * time.Hour))
	if cnt, err := h.Store().CountQuotaAlertsSentSince(dayStart); err != nil || cnt != 0 {
		t.Fatalf("expected CountQuotaAlertsSentSince=0, got cnt=%d err=%v", cnt, err)
	}
}

func TestEvaluateClusterQuotasForAlerts_SameBucketDailyCapAndDayRollover(t *testing.T) {
	t.Parallel()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "leader-1", Name: "Leader"}
	})
	sender := &quotaRecordingPushSender{}
	h.push = push.NewManagerWithSender(h.Store(), sender)
	if err := h.Store().UpsertPushDevice(state.PushDevice{
		DeviceID:  "dev-ios-1",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "ai.pebble.ios",
		PushToken: "tok-quota-cap-1",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}

	cfg := state.DefaultQuotaAlertsConfig()
	cfg.Enabled = true
	cfg.ResetNotify = true
	cfg.WarnPercent = 20
	cfg.CriticalPercent = 5
	cfg.DailyCap = 4

	f := func(v float64) *float64 { return &v }
	makeCodex := func(rem float64, resetAt, fetchedAt string) []harness.HarnessQuota {
		return []harness.HarnessQuota{{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "cap-user@example.com",
			PeerID:    "leader-1",
			FetchedAt: fetchedAt,
			Groups: []harness.QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []harness.QuotaBucket{{
					ID:               "codex-primary-5h",
					Label:            "5-Hour Limit",
					Window:           "5h",
					UsedPercent:      f(100 - rem),
					RemainingPercent: f(rem),
					ResetAt:          resetAt,
				}},
			}},
		}}
	}

	day1 := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)

	// Drive the SAME bucket through 6 genuine consume -> reset cycles on the same UTC day.
	// Each cycle consumes to 50% then resets to 100% (1 quota_reset per cycle -> 6 attempts).
	// DailyCap=4 must deliver exactly 4 pushes and suppress the remaining 2.
	for cycle := 0; cycle < 6; cycle++ {
		tConsume := day1.Add(time.Duration(cycle*3) * time.Hour)
		rOld := tConsume.Add(2 * time.Hour).Format(time.RFC3339)
		h.evaluateClusterQuotasForAlerts(cfg, makeCodex(50, rOld, tConsume.Format(time.RFC3339)), tConsume)

		tReset := tConsume.Add(2*time.Hour + 10*time.Minute)
		rNew := tReset.Add(2 * time.Hour).Format(time.RFC3339)
		h.evaluateClusterQuotasForAlerts(cfg, makeCodex(100, rNew, tReset.Format(time.RFC3339)), tReset)
	}

	if got := sender.count(); got != 4 {
		t.Fatalf("expected dailyCap=4 to cap same-bucket alerts at 4, got %d", got)
	}
	day1Start := formatFixedUTCString(day1.UTC().Truncate(24 * time.Hour))
	if cnt, err := h.Store().CountQuotaAlertsSentSince(day1Start); err != nil || cnt != 4 {
		t.Fatalf("expected CountQuotaAlertsSentSince(day1)=4, got cnt=%d err=%v", cnt, err)
	}

	// Cross into next natural UTC day -> counter resets to 0 and alerts resume delivering.
	day2 := time.Date(2027, 1, 2, 0, 15, 0, 0, time.UTC)
	day2Start := formatFixedUTCString(day2.UTC().Truncate(24 * time.Hour))
	if cnt, err := h.Store().CountQuotaAlertsSentSince(day2Start); err != nil || cnt != 0 {
		t.Fatalf("expected CountQuotaAlertsSentSince(day2)=0 before new alerts, got cnt=%d err=%v", cnt, err)
	}

	rDay2Old := day2.Add(2 * time.Hour).Format(time.RFC3339)
	h.evaluateClusterQuotasForAlerts(cfg, makeCodex(50, rDay2Old, day2.Format(time.RFC3339)), day2)
	tDay2Reset := day2.Add(2*time.Hour + 10*time.Minute)
	rDay2New := tDay2Reset.Add(2 * time.Hour).Format(time.RFC3339)
	h.evaluateClusterQuotasForAlerts(cfg, makeCodex(100, rDay2New, tDay2Reset.Format(time.RFC3339)), tDay2Reset)

	if got := sender.count(); got != 5 {
		t.Fatalf("expected alert delivery to resume after UTC day rollover (total 5), got %d", got)
	}
	if cnt, err := h.Store().CountQuotaAlertsSentSince(day2Start); err != nil || cnt != 1 {
		t.Fatalf("expected CountQuotaAlertsSentSince(day2)=1, got cnt=%d err=%v", cnt, err)
	}
}
