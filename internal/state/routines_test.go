package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRoutineWatchStatePersistence(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "sessions.json")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := st.GetRoutineWatchState("ops", "disk"); ok {
		t.Fatal("expected missing watch state before upsert")
	}

	first := RoutineWatchState{
		BotID:           "ops",
		RoutineID:       "disk",
		LastHash:        "abc123",
		LastExitCode:    0,
		LastCheckedAt:   "2026-12-12T01:02:03Z",
		LastTriggeredAt: "2026-12-12T01:02:03Z",
	}
	if err := st.UpsertRoutineWatchState(first); err != nil {
		t.Fatalf("UpsertRoutineWatchState insert: %v", err)
	}

	got, ok := st.GetRoutineWatchState("ops", "disk")
	if !ok {
		t.Fatal("expected watch state after insert")
	}
	if got.LastHash != "abc123" || got.LastExitCode != 0 || got.LastCheckedAt == "" || got.LastTriggeredAt == "" {
		t.Fatalf("unexpected watch state: %+v", got)
	}

	updated := RoutineWatchState{
		BotID:           "ops",
		RoutineID:       "disk",
		LastHash:        "def456",
		LastExitCode:    2,
		LastCheckedAt:   "2026-12-12T02:00:00Z",
		LastTriggeredAt: "2026-12-12T02:00:00Z",
	}
	if err := st.UpsertRoutineWatchState(updated); err != nil {
		t.Fatalf("UpsertRoutineWatchState update: %v", err)
	}
	st.Close()

	// Reopen SQLite database to confirm durability.
	st2, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	got2, ok := st2.GetRoutineWatchState("ops", "disk")
	if !ok || got2.LastHash != "def456" || got2.LastExitCode != 2 {
		t.Fatalf("unexpected watch state after reopen: ok=%v got=%+v", ok, got2)
	}

	if err := st2.DeleteRoutineWatchState("ops", "disk"); err != nil {
		t.Fatalf("DeleteRoutineWatchState: %v", err)
	}
	if _, ok := st2.GetRoutineWatchState("ops", "disk"); ok {
		t.Fatal("expected watch state deleted")
	}
}

func TestHasDailyRunOnDateInLocationAndCompletedSlotKey(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	shLoc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	// 2026-12-12T16:30:00Z is 2026-12-13 00:30 in Asia/Shanghai, but 2026-12-12 in UTC.
	if _, err := st.RecordRoutineRun(RoutineRun{
		BotID:     "ops",
		RoutineID: "morning",
		Trigger:   "schedule",
		Status:    "ok",
		StartedAt: "2026-12-12T16:30:00Z",
		SlotKey:   "ops:morning:daily:2026-12-12T16:30",
	}); err != nil {
		t.Fatal(err)
	}
	if !st.HasDailyRunOnDateInLocation("ops", "morning", "2026-12-13", shLoc) {
		t.Fatal("expected daily run on 2026-12-13 in Asia/Shanghai")
	}
	if st.HasDailyRunOnDateInLocation("ops", "morning", "2026-12-12", shLoc) {
		t.Fatal("did not expect daily run on 2026-12-12 in Asia/Shanghai")
	}
	if !st.HasDailyRunOnDateInLocation("ops", "morning", "2026-12-12", time.UTC) {
		t.Fatal("expected daily run on 2026-12-12 in UTC")
	}

	// A :once: run must not suppress DailyAt.
	if _, err := st.RecordRoutineRun(RoutineRun{
		BotID:     "ops",
		RoutineID: "combo",
		Trigger:   "schedule",
		Status:    "ok",
		StartedAt: "2026-12-13T01:00:00Z",
		SlotKey:   "ops:combo:once:2026-12-13T01:00:00",
	}); err != nil {
		t.Fatal(err)
	}
	if st.HasDailyRunOnDateInLocation("ops", "combo", "2026-12-13", time.UTC) {
		t.Fatal("once run must not suppress HasDailyRunOnDateInLocation")
	}

	// HasCompletedRoutineSlotKey distinguishes ok/silent from error/cancelled.
	if _, err := st.RecordRoutineRun(RoutineRun{
		BotID:     "ops",
		RoutineID: "r1",
		Status:    "error",
		SlotKey:   "ops:r1:once:2026-12-13T02:00:00",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordRoutineRun(RoutineRun{
		BotID:     "ops",
		RoutineID: "r2",
		Status:    "silent",
		SlotKey:   "ops:r2:once:2026-12-13T02:00:00",
	}); err != nil {
		t.Fatal(err)
	}
	if st.HasCompletedRoutineSlotKey("ops:r1:once:2026-12-13T02:00:00") {
		t.Fatal("error run must not satisfy HasCompletedRoutineSlotKey")
	}
	if !st.HasCompletedRoutineSlotKey("ops:r2:once:2026-12-13T02:00:00") {
		t.Fatal("silent run must satisfy HasCompletedRoutineSlotKey")
	}
	if !st.HasCompletedRoutineSlotKey("ops:combo:once:2026-12-13T01:00:00") {
		t.Fatal("ok run must satisfy HasCompletedRoutineSlotKey")
	}
}
