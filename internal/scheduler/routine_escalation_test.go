package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"strings"
	"testing"
	"time"
)

func TestRoutineFailureContextPersistenceEscalationAndRecovery(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "NO_REPLY"}
	h, store, _ := newControllableTestHub(t, fh, nil, "master-secret", false)

	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	s := New(h)
	s.nowFn = func() time.Time { return now }

	schedA, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "job-a",
		Name:         "Job A",
		EveryMinutes: 10,
		Prompt:       "Run A",
		MainDelivery: config.RoutineDeliveryReceipt,
	})
	tbMust(t, err)
	schedB, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "job-b",
		Name:         "Job B",
		EveryMinutes: 10,
		Prompt:       "Run B",
		MainDelivery: config.RoutineDeliveryReceipt,
	})
	tbMust(t, err)

	// Make Job B fail first so Job A sees 1 other failing routine on the same host.
	s.notifyRoutineFailure("ops", schedB.EffectiveID(), schedB, state.RoutineRun{
		ID:          "run_b1",
		BotID:       "ops",
		RoutineID:   schedB.EffectiveID(),
		RoutineName: schedB.Name,
		Status:      "error",
		Error:       "host dns timeout",
	}, "schedule")

	listJobAErrors := func() []state.ChatMessage {
		msgs, _ := store.ListMessages("ops", 100)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, `Routine "Job A" failed:`) {
				out = append(out, m)
			}
		}
		return out
	}

	failA := func(advance time.Duration, errMsg string) {
		now = now.Add(advance)
		s.notifyRoutineFailure("ops", schedA.EffectiveID(), schedA, state.RoutineRun{
			ID:          "run_a",
			BotID:       "ops",
			RoutineID:   schedA.EffectiveID(),
			RoutineName: schedA.Name,
			Status:      "error",
			Error:       errMsg,
		}, "schedule")
	}

	// Failure #1: posts initial error card with 4 context items; first_failed_at persisted.
	failA(0, "upstream 503 unavailable")
	errs := listJobAErrors()
	tbGotEq(t, len(errs), 1, "expected 1 error card after failure #1, got %d")
	for _, want := range []string{
		"Consecutive failures: 1",
		"Backoff: none",
		"Same-host failing routines: 1 other (2 total on this host)",
	} {
		tbFailIf(t, !strings.Contains(errs[0].Text, want), "failure #1 card missing %q in:\n%s", want, errs[0].Text)
	}
	persisted, ok := store.GetRoutineFailureState("ops", schedA.EffectiveID())
	tbFailIf(t, !ok || persisted.ConsecutiveFailures != 1 || persisted.FirstFailedAt == "", "expected persisted failure state, got ok=%v st=%+v", ok, persisted)
	firstTS := persisted.FirstFailedAt

	// Failure #2 (identical error, +10m): deduplicated (still 1 card), counter advances to 2.
	failA(10*time.Minute, "upstream 503 unavailable")
	tbGotEq(t, len(listJobAErrors()), 1, "expected failure #2 deduplicated, got %d")

	// Simulate watch backoff active before failure #3.
	s.recordWatchFailure("ops", schedA.EffectiveID(), "hash-1")
	s.recordWatchFailure("ops", schedA.EffectiveID(), "hash-1") // 2nd failure triggers 15m backoff

	// Failure #3 (+10m, total failing 20m): escalates!
	failA(10*time.Minute, "upstream 503 unavailable")
	errs = listJobAErrors()
	tbGotEq(t, len(errs), 2, "expected escalation card at failure #3, got %d")
	for _, want := range []string{
		"Escalation: 3 consecutive failures",
		"Consecutive failures: 3 (failing for 20m",
		"Backoff: active (until",
		"Same-host failing routines: 1 other (2 total on this host)",
	} {
		tbFailIf(t, !strings.Contains(errs[1].Text, want), "failure #3 card missing %q in:\n%s", want, errs[1].Text)
	}
	// Ensure first_failed_at was NEVER cleared by alert or backoff.
	persisted, ok = store.GetRoutineFailureState("ops", schedA.EffectiveID())
	tbFailIf(t, !ok || persisted.FirstFailedAt != firstTS || persisted.ConsecutiveFailures != 3, "expected preserved firstFailedAt=%s count=3, got %+v", firstTS, persisted)

	// Failures #4..#9 (+5m each -> +30m, total 50m): deduplicated (still 2 cards).
	for i := 4; i <= 9; i++ {
		failA(5*time.Minute, "upstream 503 unavailable")
	}
	tbGotEq(t, len(listJobAErrors()), 2, "expected failures #4..#9 deduplicated, got %d")

	// Failure #10 (+5m, total 55m): escalates!
	failA(5*time.Minute, "upstream 503 unavailable")
	errs = listJobAErrors()
	tbGotEq(t, len(errs), 3, "expected escalation card at failure #10, got %d")
	for _, want := range []string{
		"Escalation: 10 consecutive failures",
		"Consecutive failures: 10 (failing for 55m",
	} {
		tbFailIf(t, !strings.Contains(errs[2].Text, want), "failure #10 card missing %q in:\n%s", want, errs[2].Text)
	}

	// Failure #11 (+75m -> total 2h 10m >= 2h): escalates on >=2h duration milestone!
	failA(75*time.Minute, "upstream 503 unavailable")
	errs = listJobAErrors()
	tbGotEq(t, len(errs), 4, "expected escalation card at >=2h sustained failure, got %d")
	for _, want := range []string{
		">= 2h",
		"Consecutive failures: 11 (failing for 2h 10m",
	} {
		tbFailIf(t, !strings.Contains(errs[3].Text, want), ">=2h card missing %q in:\n%s", want, errs[3].Text)
	}

	// Recovery clears persisted failure state completely.
	s.clearRoutineFailureState("ops", schedA.EffectiveID())
	_, stillExists := store.GetRoutineFailureState("ops", schedA.EffectiveID())
	tbFailIf(t, stillExists, "expected recovery to delete persisted routine failure state")

	// Next failure starts cleanly from #1 with fresh timestamp.
	failA(10*time.Minute, "upstream 503 unavailable")
	errs = listJobAErrors()
	tbGotEq(t, len(errs), 5, "expected fresh failure #1 card after recovery, got %d")
	tbFailIf(t, !strings.Contains(errs[4].Text, "Consecutive failures: 1"), "expected reset consecutive count=1, got:\n%s", errs[4].Text)
}

func TestRoutineTriagePromptIncludesFourContextFields(t *testing.T) {
	t.Parallel()
	sched := config.ScheduleConfig{ID: "health-check", Name: "Health Check", OnError: config.RoutineOnErrorTriage}
	run := state.RoutineRun{ID: "tsk_rt_99", Error: "HTTP 429 rate limited"}
	failCtx := &hub.RoutineFailureContext{
		ConsecutiveFailures:  4,
		FirstFailedAt:        time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC),
		FailingDuration:      45 * time.Minute,
		InBackoff:            true,
		BackoffUntil:         time.Date(2027, 1, 1, 9, 15, 0, 0, time.UTC),
		SameHostOtherFailing: 2,
		SameHostTotalFailing: 3,
		EscalationReason:     "3 consecutive failures",
	}
	prompt := buildRoutineTriagePromptWithContext(sched, run, config.RoutineOnErrorTriage, failCtx)
	for _, want := range []string{
		"Escalation: 3 consecutive failures",
		"Consecutive failures: 4 (failing for 45m",
		"Backoff: active (until 2027-01-01T09:15:00Z)",
		"Same-host failing routines: 2 other (3 total on this host)",
	} {
		tbFailIf(t, !strings.Contains(prompt, want), "triage prompt missing %q in:\n%s", want, prompt)
	}
}
