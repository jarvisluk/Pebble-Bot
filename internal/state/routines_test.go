package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRoutineWatchStatePersistence(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "sessions.json")
	st := tbVal(NewStore(dbPath))(t)
	if _, ok := st.GetRoutineWatchState("ops", "disk"); ok {
		t.Fatal("expected missing watch state before upsert")
	}
	first := RoutineWatchState{BotID: "ops", RoutineID: "disk", LastHash: "abc123", LastExitCode: 0, LastCheckedAt: "2026-12-12T01:02:03Z", LastTriggeredAt: "2026-12-12T01:02:03Z"}
	tbMustf(t, st.UpsertRoutineWatchState(first), "UpsertRoutineWatchState insert: %v")
	got, ok := st.GetRoutineWatchState("ops", "disk")
	tbFailNowIf(t, !ok, "expected watch state after insert")
	tbFailIf(t, got.LastHash != "abc123" || got.LastExitCode != 0 || got.LastCheckedAt == "" || got.LastTriggeredAt == "", "unexpected watch state: %+v", got)
	updated := RoutineWatchState{BotID: "ops", RoutineID: "disk", LastHash: "def456", LastExitCode: 2, LastCheckedAt: "2026-12-12T02:00:00Z", LastTriggeredAt: "2026-12-12T02:00:00Z"}
	tbMustf(t, st.UpsertRoutineWatchState(updated), "UpsertRoutineWatchState update: %v")
	st.Close()
	st2 := tbVal(NewStore(dbPath))(t)
	defer st2.Close()
	got2, ok := st2.GetRoutineWatchState("ops", "disk")
	tbFailIf(t, !ok || got2.LastHash != "def456" || got2.LastExitCode != 2, "unexpected watch state after reopen: ok=%v got=%+v", ok, got2)
	tbMustf(t, st2.DeleteRoutineWatchState("ops", "disk"), "DeleteRoutineWatchState: %v")
	if _, ok := st2.GetRoutineWatchState("ops", "disk"); ok {
		t.Fatal("expected watch state deleted")
	}
}
func TestHasDailyRunOnDateInLocationAndCompletedSlotKey(t *testing.T) {
	t.Parallel()
	st := tbVal(NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer st.Close()
	shLoc := tbVal(time.LoadLocation("Asia/Shanghai"))(t)
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "morning", Trigger: "schedule", Status: "ok", StartedAt: "2026-12-12T16:30:00Z", SlotKey: "ops:morning:daily:2026-12-12T16:30"})))
	tbFailNowIf(t, !st.HasDailyRunOnDateInLocation("ops", "morning", "2026-12-13", shLoc), "expected daily run on 2026-12-13 in Asia/Shanghai")
	tbFailNowIf(t, st.HasDailyRunOnDateInLocation("ops", "morning", "2026-12-12", shLoc), "did not expect daily run on 2026-12-12 in Asia/Shanghai")
	tbFailNowIf(t, !st.HasDailyRunOnDateInLocation("ops", "morning", "2026-12-12", time.UTC), "expected daily run on 2026-12-12 in UTC")
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "combo", Trigger: "schedule", Status: "ok", StartedAt: "2026-12-13T01:00:00Z", SlotKey: "ops:combo:once:2026-12-13T01:00:00"})))
	tbFailNowIf(t, st.HasDailyRunOnDateInLocation("ops", "combo", "2026-12-13", time.UTC), "once run must not suppress HasDailyRunOnDateInLocation")
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r1", Status: "error", SlotKey: "ops:r1:once:2026-12-13T02:00:00"})))
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: "r2", Status: "silent", SlotKey: "ops:r2:once:2026-12-13T02:00:00"})))
	tbFailNowIf(t, st.HasCompletedRoutineSlotKey("ops:r1:once:2026-12-13T02:00:00"), "error run must not satisfy HasCompletedRoutineSlotKey")
	tbFailNowIf(t, !st.HasCompletedRoutineSlotKey("ops:r2:once:2026-12-13T02:00:00"), "silent run must satisfy HasCompletedRoutineSlotKey")
	tbFailNowIf(t, !st.HasCompletedRoutineSlotKey("ops:combo:once:2026-12-13T01:00:00"), "ok run must satisfy HasCompletedRoutineSlotKey")
}
func TestHasDailyRunOnDateInLocationHighFrequencyMixedSchedules(t *testing.T) {
	t.Parallel()
	st := tbVal(NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer st.Close()
	shLoc := tbVal(time.LoadLocation("Asia/Shanghai"))(t)

	// 1 daily run early in the day (00:30 CST = 2026-12-12T16:30:00Z).
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{
		BotID:     "ops",
		RoutineID: "mixed",
		Trigger:   "schedule",
		Status:    "ok",
		StartedAt: "2026-12-12T16:30:00Z",
		SlotKey:   "ops:mixed:daily:2026-12-13T00:30",
	})))
	// >25 newer non-daily runs on the same day (mix of interval, cron, once).
	base := time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC)
	kinds := []string{"interval", "cron", "once"}
	for i := 0; i < 30; i++ {
		kind := kinds[i%len(kinds)]
		ts := base.Add(time.Duration(i*10) * time.Minute)
		tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{
			BotID:     "ops",
			RoutineID: "mixed",
			Trigger:   "schedule",
			Status:    "ok",
			StartedAt: ts.Format(time.RFC3339),
			SlotKey:   "ops:mixed:" + kind + ":" + ts.Format("2006-01-02T15:04"),
		})))
	}
	// Also add >25 newer daily runs on subsequent days to verify LIMIT 20 truncation is gone.
	for i := 1; i <= 25; i++ {
		ts := time.Date(2026, 12, 13+i, 1, 0, 0, 0, time.UTC)
		tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{
			BotID:     "ops",
			RoutineID: "mixed",
			Trigger:   "schedule",
			Status:    "ok",
			StartedAt: ts.Format(time.RFC3339),
			SlotKey:   "ops:mixed:daily:" + ts.Format("2006-01-02T15:04"),
		})))
	}
	tbFailNowIf(t, !st.HasDailyRunOnDateInLocation("ops", "mixed", "2026-12-13", shLoc), "expected daily run on 2026-12-13 despite >25 non-daily and newer daily runs")
	tbFailNowIf(t, st.HasDailyRunOnDateInLocation("ops", "mixed", "2026-12-11", shLoc), "did not expect daily run on 2026-12-11")
	tbFailNowIf(t, st.HasDailyRunOnDateInLocation("ops", "mixed", "not-a-date", shLoc), "invalid localDate must return false")
	// Routine with only >25 non-daily runs must still return false.
	for i := 0; i < 26; i++ {
		ts := base.Add(time.Duration(i*5) * time.Minute)
		tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{
			BotID:     "ops",
			RoutineID: "only_nondaily",
			Trigger:   "schedule",
			Status:    "ok",
			StartedAt: ts.Format(time.RFC3339),
			SlotKey:   "ops:only_nondaily:" + kinds[i%len(kinds)] + ":" + ts.Format("2006-01-02T15:04"),
		})))
	}
	tbFailNowIf(t, st.HasDailyRunOnDateInLocation("ops", "only_nondaily", "2026-12-13", shLoc), "non-daily runs must not satisfy HasDailyRunOnDateInLocation")
}
func TestCountRoutineErrorsMatchesPerRoutineQueries(t *testing.T) {
	t.Parallel()
	st := tbVal(NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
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
	tbFailIf(t, got != 3, "CountRoutineErrors = %d, want 3 (r2, r3, r4)", got)
	gotNoWatch := st.CountRoutineErrors("ops", []string{"r1", "r2", "r3", "r4", "r5"}, nil)
	tbFailIf(t, gotNoWatch != 2, "CountRoutineErrors(no watch) = %d, want 2 (r2, r4)", gotNoWatch)
}
func TestMarkMessagesBotReadBatchedPreservesOrderAndIdempotency(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	var ids []string
	for i := 0; i < 10; i++ {
		m := tbVal(st.AppendMessage(ChatMessage{BotID: "ops", Role: "user", From: "user", Text: "msg"}))(t)
		ids = append(ids, m.ID)
	}
	first, err := st.MarkMessagesBotRead(ids[:3], "2026-12-13T00:00:00Z")
	tbFailIf(t, err != nil || len(first) != 3, "first batch: len=%d err=%v", len(first), err)
	req := append([]string{"", ids[1]}, ids...)
	req = append(req, ids[9])
	second := tbVal(st.MarkMessagesBotRead(req, "2026-12-13T01:00:00Z"))(t, "second batch err: %v")
	tbFailIf(t, len(second) != 7, "second batch len=%d, want 7", len(second))
	for i, m := range second {
		tbFailIf(t, m.ID != ids[i+3], "order mismatch at %d: got %s want %s", i, m.ID, ids[i+3])
		tbFailIf(t, m.BotReadAt == "", "expected bot_read_at populated for %s", m.ID)
	}
}
func BenchmarkCountRoutineErrorsBatchedVsLoop(b *testing.B) {
	st := tbVal(NewStore(filepath.Join(b.TempDir(), "sessions.json")))(b)
	defer st.Close()
	const numRoutines = 30
	routineIDs, watchIDs := make([]string, numRoutines), make([]string, 0, numRoutines/2)
	for i := 0; i < numRoutines; i++ {
		rid := "routine_" + string(rune('a'+i%26)) + "_" + time.Duration(i).String()
		routineIDs[i] = rid
		for j := 0; j < 5; j++ {
			status := "ok"
			zzSet(i%5 == 0 && j == 4, &status, "error")
			_, _ = st.RecordRoutineRun(RoutineRun{BotID: "ops", RoutineID: rid, Status: status, StartedAt: time.Date(2026, 12, 12, 0, j, 0, 0, time.UTC).Format(time.RFC3339)})
		}
		if i%2 == 0 {
			watchIDs = append(watchIDs, rid)
			exitCode := 0
			zzSet(i%6 == 0, &exitCode, 1)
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
			tbFailNowIf(b, count == 0, "expected errors")
		}
	})
	b.Run("BatchedCountRoutineErrors", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			count := st.CountRoutineErrors("ops", routineIDs, watchIDs)
			tbFailNowIf(b, count == 0, "expected errors")
		}
	})
}
func BenchmarkMarkMessagesBotReadBatch50(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "sessions.json"))
	tbMust(b, err)
	defer st.Close()
	const batchSize = 50
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ids := make([]string, batchSize)
		for j := 0; j < batchSize; j++ {
			m := tbVal(st.AppendMessage(ChatMessage{BotID: "ops", Role: "user", From: "user", Text: "bench"}))(b)
			ids[j] = m.ID
		}
		b.StartTimer()
		updated, err := st.MarkMessagesBotRead(ids, "2026-12-13T00:00:00Z")
		tbFailIf(b, err != nil || len(updated) != batchSize, "MarkMessagesBotRead: len=%d err=%v", len(updated), err)
	}
}
func TestGetRoutineRun(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	if _, ok, err := st.GetRoutineRun("tsk_missing"); err != nil || ok {
		t.Fatalf("expected missing routine run, got ok=%v err=%v", ok, err)
	}
	want := RoutineRun{ID: "tsk_1797275423724_1_42dc8734", BotID: "ops", RoutineID: "mail-watch", RoutineName: "Mail Watch", Trigger: "schedule", Status: "error", Delivery: "notify", Harness: "gemini", Model: "gemini-2.5-pro", Error: "FAILED_PRECONDITION", DurationMs: 1234, StartedAt: "2026-12-14T03:10:00Z", FinishedAt: "2026-12-14T03:10:01Z"}
	tbMustf(t, tbDrop1(st.RecordRoutineRun(want)), "RecordRoutineRun: %v")
	got, ok, err := st.GetRoutineRun(want.ID)
	if err != nil || !ok {
		t.Fatalf("GetRoutineRun(%q): ok=%v err=%v", want.ID, ok, err)
	}
	tbFailIf(t, got.ID != want.ID || got.BotID != want.BotID || got.RoutineID != want.RoutineID || got.Error != want.Error, "GetRoutineRun mismatch: got=%+v want=%+v", got, want)
}
func TestRoutineBatchQueriesMultiBot(t *testing.T) {
	t.Parallel()
	st := tbVal(NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer st.Close()

	// Empty / whitespace input returns non-nil empty maps.
	if got := st.LatestRoutineRunsBatch(nil); got == nil || len(got) != 0 {
		t.Fatalf("LatestRoutineRunsBatch(nil) = %#v, want empty non-nil map", got)
	}
	if got := st.RoutineWatchStatesBatch([]string{"", "   "}); got == nil || len(got) != 0 {
		t.Fatalf("RoutineWatchStatesBatch(blank) = %#v, want empty non-nil map", got)
	}
	if got := st.RoutineErrorAcksBatch([]string{}); got == nil || len(got) != 0 {
		t.Fatalf("RoutineErrorAcksBatch(empty) = %#v, want empty non-nil map", got)
	}

	// Seed multiple bots and routines with multiple runs per routine.
	rOps1Old, _ := st.RecordRoutineRun(RoutineRun{ID: "run_ops1_old", BotID: "ops", RoutineID: "r1", Status: "ok", StartedAt: "2026-12-20T01:00:00Z"})
	rOps1New, _ := st.RecordRoutineRun(RoutineRun{ID: "run_ops1_new", BotID: "ops", RoutineID: "r1", Status: "error", StartedAt: "2026-12-20T02:00:00Z"})
	_ = rOps1Old
	rOps2, _ := st.RecordRoutineRun(RoutineRun{ID: "run_ops2", BotID: "ops", RoutineID: "r2", Status: "ok", StartedAt: "2026-12-20T03:00:00Z"})
	rDev1, _ := st.RecordRoutineRun(RoutineRun{ID: "run_dev1", BotID: "dev", RoutineID: "r1", Status: "error", StartedAt: "2026-12-20T04:00:00Z"})
	_, _ = st.RecordRoutineRun(RoutineRun{ID: "run_other1", BotID: "other", RoutineID: "r1", Status: "error", StartedAt: "2026-12-20T05:00:00Z"})

	tbMust(t, st.UpsertRoutineWatchState(RoutineWatchState{BotID: "ops", RoutineID: "r1", LastHash: "h1", LastExitCode: 2, LastCheckedAt: "2026-12-20T02:05:00Z"}))
	tbMust(t, st.UpsertRoutineWatchState(RoutineWatchState{BotID: "dev", RoutineID: "r1", LastHash: "h2", LastExitCode: 0, LastCheckedAt: "2026-12-20T04:05:00Z"}))
	tbMust(t, st.UpsertRoutineWatchState(RoutineWatchState{BotID: "other", RoutineID: "r1", LastHash: "h3", LastExitCode: 9, LastCheckedAt: "2026-12-20T05:05:00Z"}))

	_, err := st.AckRoutineError("ops", "r1", rOps1New.ID, "2026-12-20T02:05:00Z")
	tbMust(t, err)
	_, err = st.AckRoutineError("other", "r1", "run_other1", "")
	tbMust(t, err)

	reqBots := []string{"ops", " dev ", "ops", ""}
	runs := st.LatestRoutineRunsBatch(reqBots)
	if len(runs) != 2 {
		t.Fatalf("LatestRoutineRunsBatch bot count = %d, want 2 (%+v)", len(runs), runs)
	}
	if _, leaked := runs["other"]; leaked {
		t.Fatalf("LatestRoutineRunsBatch leaked excluded bot 'other': %+v", runs)
	}
	if got := runs["ops"]["r1"]; got.ID != rOps1New.ID || got.Status != "error" {
		t.Fatalf("runs[ops][r1] = %+v, want %s", got, rOps1New.ID)
	}
	if got := runs["ops"]["r2"]; got.ID != rOps2.ID {
		t.Fatalf("runs[ops][r2] = %+v, want %s", got, rOps2.ID)
	}
	if got := runs["dev"]["r1"]; got.ID != rDev1.ID {
		t.Fatalf("runs[dev][r1] = %+v, want %s", got, rDev1.ID)
	}

	watches := st.RoutineWatchStatesBatch(reqBots)
	if len(watches) != 2 {
		t.Fatalf("RoutineWatchStatesBatch bot count = %d, want 2 (%+v)", len(watches), watches)
	}
	if _, leaked := watches["other"]; leaked {
		t.Fatalf("RoutineWatchStatesBatch leaked excluded bot 'other': %+v", watches)
	}
	if got := watches["ops"]["r1"]; got.LastExitCode != 2 || got.LastHash != "h1" {
		t.Fatalf("watches[ops][r1] = %+v, want exit=2 hash=h1", got)
	}
	if got := watches["dev"]["r1"]; got.LastExitCode != 0 || got.LastHash != "h2" {
		t.Fatalf("watches[dev][r1] = %+v, want exit=0 hash=h2", got)
	}

	acks := st.RoutineErrorAcksBatch(reqBots)
	if len(acks) != 1 {
		t.Fatalf("RoutineErrorAcksBatch bot count = %d, want 1 (%+v)", len(acks), acks)
	}
	if _, leaked := acks["other"]; leaked {
		t.Fatalf("RoutineErrorAcksBatch leaked excluded bot 'other': %+v", acks)
	}
	if got := acks["ops"]["r1"]; got.AckedRunID != rOps1New.ID {
		t.Fatalf("acks[ops][r1] = %+v, want ackedRunId=%s", got, rOps1New.ID)
	}
}
func BenchmarkRoutineStateBatchVsLoop(b *testing.B) {
	st := tbVal(NewStore(filepath.Join(b.TempDir(), "sessions.json")))(b)
	defer st.Close()
	const numBots = 5
	const routinesPerBot = 10
	botIDs := make([]string, numBots)
	routineIDs := make([]string, routinesPerBot)
	for j := 0; j < routinesPerBot; j++ {
		routineIDs[j] = "rt_" + string(rune('a'+j))
	}
	for i := 0; i < numBots; i++ {
		bid := "bot_" + string(rune('a'+i))
		botIDs[i] = bid
		for j, rid := range routineIDs {
			r, _ := st.RecordRoutineRun(RoutineRun{BotID: bid, RoutineID: rid, Status: "error", StartedAt: "2026-12-20T01:00:00Z"})
			_ = st.UpsertRoutineWatchState(RoutineWatchState{BotID: bid, RoutineID: rid, LastExitCode: 1, LastCheckedAt: "2026-12-20T01:05:00Z"})
			if j%2 == 0 {
				_, _ = st.AckRoutineError(bid, rid, r.ID, "2026-12-20T01:05:00Z")
			}
		}
	}
	b.Run("PerRoutineLoop_Uncached", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			st.latestRoutineRunCache.bump()
			st.routineWatchCache.bump()
			st.routineAckMapCache.bump()
			for _, bid := range botIDs {
				for _, rid := range routineIDs {
					_, _ = st.LatestRoutineRun(bid, rid)
					_, _ = st.GetRoutineWatchState(bid, rid)
					_, _ = st.GetRoutineErrorAck(bid, rid)
				}
			}
		}
	})
	b.Run("Batched3Queries", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = st.LatestRoutineRunsBatch(botIDs)
			_ = st.RoutineWatchStatesBatch(botIDs)
			_ = st.RoutineErrorAcksBatch(botIDs)
		}
	})
}
