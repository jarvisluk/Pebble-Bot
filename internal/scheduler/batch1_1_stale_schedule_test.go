package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestStaleOver24hOneShotRoutineEmitsConfirmationCard(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	capH := &capturePromptHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	overdueAt := now.Add(-26 * time.Hour)
	overdueRunAt := overdueAt.Format(time.RFC3339)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{{
			ID:        "ops",
			Name:      "Ops",
			Harness:   capH.Kind(),
			Workspace: filepath.Join(tmp, "ws_ops"),
			Schedules: []config.ScheduleConfig{{
				ID:     "once-overdue",
				Name:   "Overdue One-Shot",
				RunAt:  overdueRunAt,
				Prompt: "Execute overdue one-shot task",
			}},
		}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	sched := New(h)
	sched.nowFn = func() time.Time { return now }

	// Scheduled firing of >24h overdue one-shot routine must NOT auto-run harness!
	sched.handleStaleOneShotRoutine(context.Background(), "ops", cfg.Bots[0].Schedules[0], overdueAt)

	capH.mu.Lock()
	gotPrompts := len(capH.prompts)
	capH.mu.Unlock()
	tbFailIf(t, gotPrompts != 0, "overdue >24h one-shot routine must NOT auto-fire, got %d turns", gotPrompts)

	latestRun, ok := store.LatestRoutineRun("ops", "once-overdue")
	tbFailNowIf(t, !ok, "expected recorded routine run for stale confirmation")
	tbFailIf(t, latestRun.Status != "stale_confirm_pending", "latestRun.Status = %q, want stale_confirm_pending", latestRun.Status)

	// Confirmation card must be posted with stale_routine_run and stale_routine_cancel actions.
	msgs, err := store.ListMessages("ops", 20)
	tbMust(t, err)
	var cardID string
	for _, m := range msgs {
		if m.Card != nil && m.Card.Code == hub.CardCodeStaleScheduleConfirm {
			cardID = m.Card.ID
			break
		}
	}
	if cardID == "" {
		t.Fatalf("expected stale_schedule_confirm card in chat, got %+v", msgs)
	}

	// Clicking "Run now" executes the routine via scheduler hook!
	_, err = h.RespondChatCard(context.Background(), cardID, hub.ChatCardRespondRequest{ActionID: "run_now"})
	tbMust(t, err)

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	for {
		if run, ok := store.LatestRoutineRun("ops", "once-overdue"); ok && run.Status == "ok" {
			capH.mu.Lock()
			n := len(capH.prompts)
			capH.mu.Unlock()
			if n == 1 {
				return
			}
		}
		select {
		case <-deadline.C:
			t.Fatal("expected clicking Run now on stale_schedule_confirm card to complete routine")
		case <-tick.C:
		}
	}
}

func TestSchedulerWaitsForClusterSyncReadyBeforeFiring(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	capH := &capturePromptHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Sync:        &config.SyncConfig{Peers: []config.SyncPeerConfig{{URL: "http://127.0.0.1:19998"}}},
		Bots: []config.BotConfig{{
			ID:        "ops",
			Name:      "Ops",
			Harness:   capH.Kind(),
			Workspace: filepath.Join(tmp, "ws_ops"),
			Schedules: []config.ScheduleConfig{{
				ID:           "patrol",
				Name:         "Patrol",
				EveryMinutes: 10,
				Prompt:       "Check cluster",
			}},
		}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	sched := New(h)
	sched.standbyWaitFn = func(context.Context, time.Duration) bool { return true }
	sched.SetStandbyIslandCheck(func(context.Context) (bool, string) { return false, "" })
	entered := make(chan struct{})
	done := make(chan bool, 1)
	go func() {
		close(entered)
		ok := sched.shouldRunScheduled(context.Background(), cfg.Bots[0], cfg.Bots[0].Schedules[0], "ops:patrol:interval:2026-12-31T12:00", "interval")
		done <- ok
	}()

	<-entered
	select {
	case v := <-done:
		t.Fatalf("shouldRunScheduled returned before cluster sync ready: %v", v)
	case <-time.After(40 * time.Millisecond):
	}

	h.SignalClusterReconciled()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shouldRunScheduled did not unblock after SignalClusterReconciled")
	}
}
