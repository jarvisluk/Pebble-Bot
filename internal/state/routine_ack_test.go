package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRoutineErrorAckWatermarkAndAutoRearm(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	t1 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	run1, err := st.RecordRoutineRun(RoutineRun{
		ID:        "tsk_fail_1",
		BotID:     "pebble",
		RoutineID: "morning-inspection",
		Status:    "error",
		Error:     "timed out after 600s",
		StartedAt: t1.Format(FixedWidthUTCFormat),
	})
	if err != nil {
		t.Fatalf("RecordRoutineRun: %v", err)
	}
	if err := st.UpsertRoutineWatchState(RoutineWatchState{
		BotID:         "pebble",
		RoutineID:     "disk-watch",
		LastExitCode:  2,
		LastCheckedAt: t1.Format(FixedWidthUTCFormat),
	}); err != nil {
		t.Fatalf("UpsertRoutineWatchState: %v", err)
	}

	if got := st.CountRoutineErrors("pebble", []string{"morning-inspection", "disk-watch"}, []string{"disk-watch"}); got != 2 {
		t.Fatalf("initial CountRoutineErrors = %d, want 2", got)
	}

	// Ack run1 -> count drops to 1, while routine_runs history stays intact.
	if _, err := st.AckRoutineError("pebble", "morning-inspection", run1.ID, ""); err != nil {
		t.Fatalf("AckRoutineError(run): %v", err)
	}
	if got := st.CountRoutineErrors("pebble", []string{"morning-inspection", "disk-watch"}, []string{"disk-watch"}); got != 1 {
		t.Fatalf("after run ack CountRoutineErrors = %d, want 1", got)
	}
	latest, ok := st.LatestRoutineRun("pebble", "morning-inspection")
	if !ok || latest.Status != "error" || latest.ID != run1.ID {
		t.Fatalf("expected run history preserved, got %+v (ok=%v)", latest, ok)
	}

	// Ack watch error -> count drops to 0.
	if _, err := st.AckRoutineError("pebble", "disk-watch", "", t1.Format(FixedWidthUTCFormat)); err != nil {
		t.Fatalf("AckRoutineError(watch): %v", err)
	}
	if got := st.CountRoutineErrors("pebble", []string{"morning-inspection", "disk-watch"}, []string{"disk-watch"}); got != 0 {
		t.Fatalf("after watch ack CountRoutineErrors = %d, want 0", got)
	}

	// New failure on morning-inspection automatically re-arms the red dot.
	t2 := t1.Add(time.Hour)
	if _, err := st.RecordRoutineRun(RoutineRun{
		ID:        "tsk_fail_2",
		BotID:     "pebble",
		RoutineID: "morning-inspection",
		Status:    "error",
		Error:     "network reset",
		StartedAt: t2.Format(FixedWidthUTCFormat),
	}); err != nil {
		t.Fatalf("RecordRoutineRun 2: %v", err)
	}
	if got := st.CountRoutineErrors("pebble", []string{"morning-inspection", "disk-watch"}, []string{"disk-watch"}); got != 1 {
		t.Fatalf("after new failure CountRoutineErrors = %d, want 1 (auto-rearm)", got)
	}

	// Newer watch failure also re-arms.
	if err := st.UpsertRoutineWatchState(RoutineWatchState{
		BotID:         "pebble",
		RoutineID:     "disk-watch",
		LastExitCode:  2,
		LastCheckedAt: t2.Format(FixedWidthUTCFormat),
	}); err != nil {
		t.Fatalf("UpsertRoutineWatchState 2: %v", err)
	}
	if got := st.CountRoutineErrors("pebble", []string{"morning-inspection", "disk-watch"}, []string{"disk-watch"}); got != 2 {
		t.Fatalf("after newer watch failure CountRoutineErrors = %d, want 2", got)
	}
}

func TestRoutineErrorAckSyncLWW(t *testing.T) {
	s1, err := NewStore(filepath.Join(t.TempDir(), "s1.db"))
	if err != nil {
		t.Fatalf("NewStore s1: %v", err)
	}
	defer func() { _ = s1.Close() }()

	s2, err := NewStore(filepath.Join(t.TempDir(), "s2.db"))
	if err != nil {
		t.Fatalf("NewStore s2: %v", err)
	}
	defer func() { _ = s2.Close() }()

	ack, err := s1.AckRoutineError("pebble", "morning-inspection", "tsk_1", "")
	if err != nil {
		t.Fatalf("AckRoutineError: %v", err)
	}
	exported, next, err := s1.ExportRoutineErrorAcksSince("", 100)
	if err != nil {
		t.Fatalf("ExportRoutineErrorAcksSince: %v", err)
	}
	if len(exported) != 1 || next == "" {
		t.Fatalf("exported=%d next=%q, want 1 and non-empty", len(exported), next)
	}
	if n, err := s2.ImportRoutineErrorAcks(exported); err != nil || n != 1 {
		t.Fatalf("ImportRoutineErrorAcks = %d, %v; want 1, nil", n, err)
	}

	// Older ack must not overwrite newer ack (LWW).
	stale := ack
	stale.AckedRunID = "tsk_old"
	stale.AckedAt = "2020-01-01T00:00:00.000000000Z"
	if n, err := s2.ImportRoutineErrorAcks([]RoutineErrorAck{stale}); err != nil || n != 0 {
		t.Fatalf("stale import = %d, %v; want 0, nil", n, err)
	}
	got, ok := s2.GetRoutineErrorAck("pebble", "morning-inspection")
	if !ok || got.AckedRunID != "tsk_1" {
		t.Fatalf("got ack %+v, want AckedRunID=tsk_1", got)
	}
}
