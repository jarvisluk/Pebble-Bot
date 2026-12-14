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

func TestCountRoutineErrorsMatchesPerRoutineQueries(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, _ = st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r1", Status: "error", StartedAt: "2026-12-12T01:00:00Z"})
	_, _ = st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r1", Status: "ok", StartedAt: "2026-12-12T02:00:00Z"})

	_, _ = st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r2", Status: "ok", StartedAt: "2026-12-12T01:00:00Z"})
	_, _ = st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r2", Status: "error", StartedAt: "2026-12-12T02:00:00Z"})

	_, _ = st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r3", Status: "ok", StartedAt: "2026-12-12T02:00:00Z"})
	_ = st.UpsertRoutineWatchState(RoutineWatchState{BotID: "ops", RoutineID: "r3", LastExitCode: 1})

	_, _ = st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r4", Status: "error", StartedAt: "2026-12-12T02:00:00Z"})
	_ = st.UpsertRoutineWatchState(RoutineWatchState{BotID: "ops", RoutineID: "r4", LastExitCode: 2})

	_ = st.UpsertRoutineWatchState(RoutineWatchState{BotID: "ops", RoutineID: "r5", LastExitCode: 0})

	got := st.CountRoutineErrors("ops", []string{"r1", "r2", "r3", "r4", "r5", "r2"}, []string{"r3", "r4", "r5"})
	if got != 3 {
		t.Fatalf("CountRoutineErrors = %d, want 3 (r2, r3, r4)", got)
	}
	gotNoWatch := st.CountRoutineErrors("ops", []string{"r1", "r2", "r3", "r4", "r5"}, nil)
	if gotNoWatch != 2 {
		t.Fatalf("CountRoutineErrors(no watch) = %d, want 2 (r2, r4)", gotNoWatch)
	}
}

func TestMarkMessagesBotReadBatchedPreservesOrderAndIdempotency(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var ids []string
	for i := 0; i < 10; i++ {
		m, err := st.AppendMessage(ChatMessage{BotID: "ops", Role: "user", From: "user", Text: "msg"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	first, err := st.MarkMessagesBotRead(ids[:3], "2026-12-13T00:00:00Z")
	if err != nil || len(first) != 3 {
		t.Fatalf("first batch: len=%d err=%v", len(first), err)
	}
	req := append([]string{"", ids[1]}, ids...)
	req = append(req, ids[9])
	second, err := st.MarkMessagesBotRead(req, "2026-12-13T01:00:00Z")
	if err != nil {
		t.Fatalf("second batch err: %v", err)
	}
	if len(second) != 7 {
		t.Fatalf("second batch len=%d, want 7", len(second))
	}
	for i, m := range second {
		if m.ID != ids[i+3] {
			t.Fatalf("order mismatch at %d: got %s want %s", i, m.ID, ids[i+3])
		}
		if m.BotReadAt == "" {
			t.Fatalf("expected bot_read_at populated for %s", m.ID)
		}
	}
}

func BenchmarkCountRoutineErrorsBatchedVsLoop(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "sessions.json"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	const numRoutines = 30
	routineIDs := make([]string, numRoutines)
	watchIDs := make([]string, 0, numRoutines/2)
	for i := 0; i < numRoutines; i++ {
		rid := "routine_" + string(rune('a'+i%26)) + "_" + time.Duration(i).String()
		routineIDs[i] = rid
		for j := 0; j < 5; j++ {
			status := "ok"
			if i%5 == 0 && j == 4 {
				status = "error"
			}
			_, _ = st.RecordRoutineRun(RoutineRun{
				BotID:     "ops",
				RoutineID: rid,
				Status:    status,
				StartedAt: time.Date(2026, 12, 12, 0, j, 0, 0, time.UTC).Format(time.RFC3339),
			})
		}
		if i%2 == 0 {
			watchIDs = append(watchIDs, rid)
			exitCode := 0
			if i%6 == 0 {
				exitCode = 1
			}
			_ = st.UpsertRoutineWatchState(RoutineWatchState{BotID: "ops", RoutineID: rid, LastExitCode: exitCode})
		}
	}

	b.Run("PerRoutineLoop", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			count := 0
			for idx, rid := range routineIDs {
				failed := false
				if lr, ok := st.LatestRoutineRun("ops", rid); ok && lr.Status == "error" {
					failed = true
				}
				if !failed && idx%2 == 0 {
					if ws, ok := st.GetRoutineWatchState("ops", rid); ok && ws.LastExitCode != 0 {
						failed = true
					}
				}
				if failed {
					count++
				}
			}
			if count == 0 {
				b.Fatal("expected errors")
			}
		}
	})

	b.Run("BatchedCountRoutineErrors", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			count := st.CountRoutineErrors("ops", routineIDs, watchIDs)
			if count == 0 {
				b.Fatal("expected errors")
			}
		}
	})
}

func BenchmarkMarkMessagesBotReadBatch50(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "sessions.json"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	const batchSize = 50
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ids := make([]string, batchSize)
		for j := 0; j < batchSize; j++ {
			m, err := st.AppendMessage(ChatMessage{BotID: "ops", Role: "user", From: "user", Text: "bench"})
			if err != nil {
				b.Fatal(err)
			}
			ids[j] = m.ID
		}
		b.StartTimer()
		updated, err := st.MarkMessagesBotRead(ids, "2026-12-13T00:00:00Z")
		if err != nil || len(updated) != batchSize {
			b.Fatalf("MarkMessagesBotRead: len=%d err=%v", len(updated), err)
		}
	}
}

func TestGetRoutineRun(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, ok, err := st.GetRoutineRun("tsk_missing"); err != nil || ok {
		t.Fatalf("expected missing routine run, got ok=%v err=%v", ok, err)
	}

	want := RoutineRun{
		ID:          "tsk_1797275423724_1_42dc8734",
		BotID:       "ops",
		RoutineID:   "mail-watch",
		RoutineName: "Mail Watch",
		Trigger:     "schedule",
		Status:      "error",
		Delivery:    "notify",
		Harness:     "gemini",
		Model:       "gemini-2.5-pro",
		Error:       "FAILED_PRECONDITION",
		DurationMs:  1234,
		StartedAt:   "2026-12-14T03:10:00Z",
		FinishedAt:  "2026-12-14T03:10:01Z",
	}
	if _, err := st.RecordRoutineRun(want); err != nil {
		t.Fatalf("RecordRoutineRun: %v", err)
	}

	got, ok, err := st.GetRoutineRun(want.ID)
	if err != nil || !ok {
		t.Fatalf("GetRoutineRun(%q): ok=%v err=%v", want.ID, ok, err)
	}
	if got.ID != want.ID || got.BotID != want.BotID || got.RoutineID != want.RoutineID || got.Error != want.Error {
		t.Fatalf("GetRoutineRun mismatch: got=%+v want=%+v", got, want)
	}
}
