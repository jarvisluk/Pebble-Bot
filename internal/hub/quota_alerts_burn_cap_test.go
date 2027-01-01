package hub

import (
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestEvaluateQuotaBucketAlertBurnFastAndCap(t *testing.T) {
	t.Parallel()

	cfg := state.DefaultQuotaAlertsConfig()
	cfg.Enabled = true
	cfg.BurnFastPercentPerHour = 30
	cfg.DailyCap = 2

	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	resetAt := t0.Add(5 * time.Hour).Format(time.RFC3339)

	sample := QuotaAlertSample{
		AccountKey:       "claude:acct-1",
		DisplayLabel:     "Main",
		HarnessID:        "claude",
		HarnessLabel:     "Claude",
		BucketID:         "5h",
		BucketLabel:      "5h window",
		Window:           "5h",
		RemainingPercent: 90,
		HasRemaining:     true,
		ResetAt:          resetAt,
	}

	// 1. Initial observation records LastObservedAt and emits nothing.
	st1, ev1 := EvaluateQuotaBucketAlert(cfg, nil, sample, t0)
	if len(ev1) != 0 {
		t.Fatalf("expected 0 events on initial observation, got %+v", ev1)
	}
	if st1.LastObservedAt == "" {
		t.Fatal("expected LastObservedAt to be populated")
	}

	// 2. Slow drop (5% over 30m = 10%/h < 30%/h) does NOT trigger burn_fast.
	sample.RemainingPercent = 85
	st2, ev2 := EvaluateQuotaBucketAlert(cfg, &st1, sample, t0.Add(30*time.Minute))
	if len(ev2) != 0 {
		t.Fatalf("expected 0 events for slow burn, got %+v", ev2)
	}

	// 3. Fast drop (20% over 20m = 60%/h >= 30%/h) triggers quota_burn_fast once.
	sample.RemainingPercent = 65
	st3, ev3 := EvaluateQuotaBucketAlert(cfg, &st2, sample, t0.Add(50*time.Minute))
	if len(ev3) != 1 || ev3[0].Kind != "quota_burn_fast" {
		t.Fatalf("expected single quota_burn_fast event, got %+v", ev3)
	}
	if st3.BurnFastSentAt == "" {
		t.Fatal("expected BurnFastSentAt to be recorded")
	}

	// 4. Another fast drop in the same cycle does NOT re-trigger quota_burn_fast (hard cap 1/cycle).
	sample.RemainingPercent = 40
	st4, ev4 := EvaluateQuotaBucketAlert(cfg, &st3, sample, t0.Add(65*time.Minute))
	for _, ev := range ev4 {
		if ev.Kind == "quota_burn_fast" {
			t.Fatalf("expected quota_burn_fast not to repeat in same cycle, got %+v", ev4)
		}
	}

	// 5. Cycle rollover clears BurnFastSentAt and records ResetSentAt.
	sample.ResetAt = t0.Add(10 * time.Hour).Format(time.RFC3339)
	sample.RemainingPercent = 100
	st5, ev5 := EvaluateQuotaBucketAlert(cfg, &st4, sample, t0.Add(6*time.Hour))
	if st5.BurnFastSentAt != "" {
		t.Fatalf("expected BurnFastSentAt cleared on cycle rollover, got %q", st5.BurnFastSentAt)
	}
	if st5.ResetSentAt == "" {
		t.Fatal("expected ResetSentAt populated on cycle rollover")
	}
	if len(ev5) != 1 || ev5[0].Kind != "quota_reset" {
		t.Fatalf("expected quota_reset on rollover, got %+v", ev5)
	}

	// 6. Verify SQLite persistence and CountQuotaAlertsSentSince for global daily cap.
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.UpsertQuotaAlertState(st3); err != nil {
		t.Fatalf("UpsertQuotaAlertState st3: %v", err)
	}
	loaded, err := store.GetQuotaAlertState(st3.AccountKey, st3.BucketID)
	if err != nil || loaded == nil {
		t.Fatalf("GetQuotaAlertState: loaded=%+v err=%v", loaded, err)
	}
	if loaded.BurnFastSentAt != st3.BurnFastSentAt || loaded.LastObservedAt != st3.LastObservedAt {
		t.Fatalf("persisted fields mismatch: got %+v want burn=%q obs=%q", loaded, st3.BurnFastSentAt, st3.LastObservedAt)
	}
	dayStart := formatFixedUTCString(t0.UTC().Truncate(24 * time.Hour))
	cnt, err := store.CountQuotaAlertsSentSince(dayStart)
	if err != nil || cnt != 1 {
		t.Fatalf("expected CountQuotaAlertsSentSince=1, got cnt=%d err=%v", cnt, err)
	}
	// Adding a second bucket with warn + critical brings total to 3.
	if err := store.UpsertQuotaAlertState(state.QuotaAlertState{
		AccountKey:     "codex:acct-2",
		HarnessID:      "codex",
		BucketID:       "weekly",
		WarnSentAt:     formatFixedUTCString(t0.Add(time.Hour)),
		CriticalSentAt: formatFixedUTCString(t0.Add(2 * time.Hour)),
		UpdatedAt:      formatFixedUTCString(t0.Add(2 * time.Hour)),
	}); err != nil {
		t.Fatalf("UpsertQuotaAlertState acct-2: %v", err)
	}
	cnt, err = store.CountQuotaAlertsSentSince(dayStart)
	if err != nil || cnt != 3 {
		t.Fatalf("expected CountQuotaAlertsSentSince=3, got cnt=%d err=%v", cnt, err)
	}

	// 7. Verify quota_alert_dispatches accumulates repeated dispatches for the SAME bucket,
	// preserves pre-upgrade legacy timestamps (< minDispatchAt) without double counting,
	// deduplicates identical dispatch keys, and resets cleanly on the next UTC day.
	tDispatchBase := t0.Add(3 * time.Hour)
	for i := 0; i < 10; i++ {
		ts := formatFixedUTCString(tDispatchBase.Add(time.Duration(i*5) * time.Minute))
		rec := state.QuotaAlertDispatch{
			DispatchKey: "codex:acct-2:weekly:cycle-" + string(rune('a'+i)) + ":reset",
			AccountKey:  "codex:acct-2",
			HarnessID:   "codex",
			BucketID:    "weekly",
			Kind:        "quota_reset",
			SentAt:      ts,
		}
		if err := store.RecordQuotaAlertDispatch(rec); err != nil {
			t.Fatalf("RecordQuotaAlertDispatch %d: %v", i, err)
		}
		// Replaying the exact same dispatch key must remain idempotent.
		if err := store.RecordQuotaAlertDispatch(rec); err != nil {
			t.Fatalf("RecordQuotaAlertDispatch replay %d: %v", i, err)
		}
	}
	// Updating quota_alert_state with a newer reset_sent_at >= minDispatchAt must NOT add
	// an extra legacy count on top of quota_alert_dispatches.
	if err := store.UpsertQuotaAlertState(state.QuotaAlertState{
		AccountKey:     "codex:acct-2",
		HarnessID:      "codex",
		BucketID:       "weekly",
		WarnSentAt:     formatFixedUTCString(t0.Add(time.Hour)),
		CriticalSentAt: formatFixedUTCString(t0.Add(2 * time.Hour)),
		ResetSentAt:    formatFixedUTCString(tDispatchBase.Add(45 * time.Minute)),
		UpdatedAt:      formatFixedUTCString(tDispatchBase.Add(45 * time.Minute)),
	}); err != nil {
		t.Fatalf("UpsertQuotaAlertState post-dispatch: %v", err)
	}
	// Total today = 3 pre-upgrade legacy markers (< tDispatchBase) + 10 actual dispatches = 13.
	cnt, err = store.CountQuotaAlertsSentSince(dayStart)
	if err != nil || cnt != 13 {
		t.Fatalf("expected CountQuotaAlertsSentSince=13 (3 legacy + 10 dispatches), got cnt=%d err=%v", cnt, err)
	}
	// Next UTC day starts fresh at 0.
	nextDayStart := formatFixedUTCString(t0.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour))
	cnt, err = store.CountQuotaAlertsSentSince(nextDayStart)
	if err != nil || cnt != 0 {
		t.Fatalf("expected CountQuotaAlertsSentSince(nextDay)=0, got cnt=%d err=%v", cnt, err)
	}
}

func TestProjectUpstreamFailureBroadcastThresholdAndReset(t *testing.T) {
	t.Parallel()

	h := &Hub{
		subs: make(map[uint64]chan Event),
	}
	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	fp := "https://example.com/repo.git\x00"
	errNet := errors.New("connection refused")

	nextSyncFailedEvent := func() (Event, bool) {
		for {
			select {
			case evt := <-ch:
				if evt.Type == "system_alerts" {
					continue
				}
				return evt, true
			default:
				return Event{}, false
			}
		}
	}

	// Failures 1 & 2 do not broadcast yet.
	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0, errNet)
	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(5*time.Minute), errNet)
	if evt, ok := nextSyncFailedEvent(); ok {
		t.Fatalf("expected no alert before threshold, got %+v", evt)
	}

	// Failure 3 broadcasts project_sync_failed once.
	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(15*time.Minute), errNet)
	if evt, ok := nextSyncFailedEvent(); !ok {
		t.Fatal("expected project_sync_failed event on 3rd consecutive failure")
	} else if evt.Type != "project_sync_failed" {
		t.Fatalf("expected project_sync_failed, got %q", evt.Type)
	}

	// Failure 4 with identical error is suppressed.
	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(35*time.Minute), errNet)
	if evt, ok := nextSyncFailedEvent(); ok {
		t.Fatalf("expected duplicate error to be suppressed, got %+v", evt)
	}

	// Recovery resets state; 3 new failures alert again.
	h.recordProjectUpstreamSuccess("p1", &project.UpstreamConfig{URL: "https://example.com/repo.git"}, t0.Add(40*time.Minute))
	for {
		if _, ok := nextSyncFailedEvent(); !ok {
			break
		}
	}
	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(45*time.Minute), errNet)
	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(50*time.Minute), errNet)
	h.recordProjectUpstreamFailure("p1", fp, 5*time.Minute, t0.Add(60*time.Minute), errNet)
	if evt, ok := nextSyncFailedEvent(); !ok {
		t.Fatal("expected project_sync_failed after recovery and 3 new failures")
	} else if evt.Type != "project_sync_failed" {
		t.Fatalf("expected project_sync_failed after recovery, got %q", evt.Type)
	}
}
