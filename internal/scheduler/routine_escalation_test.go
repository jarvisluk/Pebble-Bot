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

	listJobAWakes := func() []string {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		var out []string
		for _, c := range fh.calls {
			if !c.Ephemeral && strings.Contains(c.Prompt, "[Background Failure Alert: Job A]") {
				out = append(out, c.Prompt)
			}
		}
		return out
	}
	listRawErrorBars := func() []state.ChatMessage {
		msgs, _ := store.ListMessages("ops", 100)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, `Routine "Job A" failed:`) {
				out = append(out, m)
			}
		}
		return out
	}
	waitForWakes := func(want int) []string {
		t.Helper()
		s.Wait()
		waitForCondition(t, 10*time.Second, "Job A main bot wakes", func() bool {
			return len(listJobAWakes()) >= want
		})
		return listJobAWakes()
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

	// Failure #1 (single transient 503): completely silent (no raw chat error bar, no wake), first_failed_at persisted.
	failA(0, "upstream 503 unavailable")
	tbGotEq(t, len(listRawErrorBars()), 0, "expected 0 raw chat error bars after transient failure #1, got %d")
	tbGotEq(t, len(listJobAWakes()), 0, "expected 0 wakes after transient failure #1, got %d")
	persisted, ok := store.GetRoutineFailureState("ops", schedA.EffectiveID())
	tbFailIf(t, !ok || persisted.ConsecutiveFailures != 1 || persisted.FirstFailedAt == "", "expected persisted failure state, got ok=%v st=%+v", ok, persisted)
	firstTS := persisted.FirstFailedAt

	// Failure #2 (identical transient error, +10m): still silent, counter advances to 2.
	failA(10*time.Minute, "upstream 503 unavailable")
	tbGotEq(t, len(listRawErrorBars()), 0, "expected 0 raw chat error bars after failure #2, got %d")
	tbGotEq(t, len(listJobAWakes()), 0, "expected 0 wakes after failure #2, got %d")

	// Simulate watch backoff active before failure #3.
	s.recordWatchFailure("ops", schedA.EffectiveID(), "hash-1")
	s.recordWatchFailure("ops", schedA.EffectiveID(), "hash-1") // 2nd failure triggers 15m backoff

	// Failure #3 (+10m, total failing 20m): escalates via silent triage -> main bot wake with full context!
	failA(10*time.Minute, "upstream 503 unavailable")
	wakes := waitForWakes(1)
	tbGotEq(t, len(wakes), 1, "expected 1 main bot wake at failure #3, got %d")
	tbGotEq(t, len(listRawErrorBars()), 0, "expected 0 raw system error bars even on escalation, got %d")
	for _, want := range []string{
		"Escalation: 3 consecutive failures",
		"Consecutive failures: 3 (failing for 20m",
		"Backoff: active (until",
		"Same-host failing routines: 1 other (2 total on this host)",
	} {
		tbFailIf(t, !strings.Contains(wakes[0], want), "failure #3 wake missing %q in:\n%s", want, wakes[0])
	}
	// Ensure first_failed_at was NEVER cleared by alert or backoff.
	persisted, ok = store.GetRoutineFailureState("ops", schedA.EffectiveID())
	tbFailIf(t, !ok || persisted.FirstFailedAt != firstTS || persisted.ConsecutiveFailures != 3, "expected preserved firstFailedAt=%s count=3, got %+v", firstTS, persisted)

	// Failures #4..#10 (+5m each -> within 6h fold window): strongly folded (no repeat wake spam).
	for i := 4; i <= 10; i++ {
		failA(5*time.Minute, "upstream 503 unavailable")
	}
	s.Wait()
	tbGotEq(t, len(listJobAWakes()), 1, "expected failures #4..#10 folded within 6h cooldown, got %d")

	// Failure #11 (+6h15m -> past 6h fold window and >= 2h repeat gap): wakes again cleanly!
	failA(6*time.Hour+15*time.Minute, "upstream 503 unavailable")
	wakes = waitForWakes(2)
	tbGotEq(t, len(wakes), 2, "expected repeat wake after 6h fold cooldown, got %d")
	tbFailIf(t, !strings.Contains(wakes[1], "Consecutive failures: 11"), "expected consecutive=11 in repeat wake, got:\n%s", wakes[1])

	// Recovery clears persisted failure state and wake fold state completely.
	s.clearRoutineFailureState("ops", schedA.EffectiveID())
	_, stillExists := store.GetRoutineFailureState("ops", schedA.EffectiveID())
	tbFailIf(t, stillExists, "expected recovery to delete persisted routine failure state")

	// Next single transient failure starts cleanly from #1 and stays silent again.
	failA(10*time.Minute, "upstream 503 unavailable")
	persisted, ok = store.GetRoutineFailureState("ops", schedA.EffectiveID())
	tbFailIf(t, !ok || persisted.ConsecutiveFailures != 1, "expected reset consecutive count=1, got ok=%v st=%+v", ok, persisted)
	tbGotEq(t, len(listJobAWakes()), 2, "expected fresh transient failure #1 after recovery to stay silent, got %d")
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
