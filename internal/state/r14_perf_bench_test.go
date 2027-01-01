package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func seedR14RippleTaskStore(tb testing.TB, totalTasks, rippleMembers int) (*Store, string, BotTask) {
	tb.Helper()
	st, err := NewStore(filepath.Join(tb.TempDir(), "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })

	rp, err := st.CreateRipple(Ripple{
		ID:    "rpl_target",
		BotID: "bot-a",
		Title: "Target Ripple",
		Goal:  "Benchmark ripple hot paths",
	})
	if err != nil {
		tb.Fatalf("CreateRipple: %v", err)
	}

	tx, err := st.db.Begin()
	if err != nil {
		tb.Fatalf("Begin: %v", err)
	}
	ins, err := tx.Prepare(`
		INSERT INTO bot_tasks(` + botTaskSelectCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("Prepare: %v", err)
	}
	for i := 0; i < totalTasks; i++ {
		rid := ""
		alias := ""
		if i < rippleMembers {
			rid = rp.ID
			alias = fmt.Sprintf("worker-%d", i)
		}
		ts := fmt.Sprintf("2026-12-18T00:%02d:%02d.000000000Z", (i/60)%60, i%60)
		_, err := ins.Exec(
			fmt.Sprintf("tsk_%05d", i), "bot-a", TaskKindWorker, "Task", "Prompt", TaskStatusRunning,
			"local", "codex", "gpt-5", "auto", "", "", "", "", "", "", "", "", "", 0,
			rid, alias, TaskRoleWorker, "", 0, "", 0, TaskDeliveryReceipt, "", "",
			"[]", "", "", "", "", "", "", "", "", "[]", 0, 0.0, 0, 0, 0, 0,
			ts, "", "", "", "", "", "", "", "", "", "", "", 0, "", ts, "",
		)
		if err != nil {
			_ = ins.Close()
			_ = tx.Rollback()
			tb.Fatalf("insert task %d: %v", i, err)
		}
	}
	_ = ins.Close()
	if err := tx.Commit(); err != nil {
		tb.Fatalf("Commit: %v", err)
	}

	for i := 0; i < 60; i++ {
		if _, err := st.AppendRipplePost(RipplePost{
			RippleID:    rp.ID,
			BotID:       "bot-a",
			AuthorKind:  RippleAuthorWorker,
			AuthorID:    "tsk_00000",
			AuthorAlias: "worker-0",
			Kind:        RipplePostKindUpdate,
			Body:        fmt.Sprintf("progress update %d", i),
		}); err != nil {
			tb.Fatalf("AppendRipplePost %d: %v", i, err)
		}
	}

	sampleTask, ok, err := st.GetBotTask("tsk_00000")
	if err != nil || !ok {
		tb.Fatalf("GetBotTask: ok=%v err=%v", ok, err)
	}
	return st, rp.ID, sampleTask
}

func BenchmarkR14_ListRippleMembers_Cold(b *testing.B) {
	st, rid, _ := seedR14RippleTaskStore(b, 1500, 6)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.rippleMembersCache.bump()
		members, err := st.ListRippleMembers(rid)
		if err != nil || len(members) != 6 {
			b.Fatalf("ListRippleMembers: err=%v len=%d", err, len(members))
		}
	}
}

func BenchmarkR14_GetRippleMemberByAlias(b *testing.B) {
	st, rid, _ := seedR14RippleTaskStore(b, 1500, 6)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t, ok, err := st.GetRippleMemberByAlias(rid, "WORKER-3")
		if err != nil || !ok || t.Alias != "worker-3" {
			b.Fatalf("GetRippleMemberByAlias: ok=%v err=%v alias=%q", ok, err, t.Alias)
		}
	}
}

func BenchmarkR14_AppendRipplePost(b *testing.B) {
	st, rid, _ := seedR14RippleTaskStore(b, 20, 4)
	post := RipplePost{
		RippleID:    rid,
		BotID:       "bot-a",
		AuthorKind:  RippleAuthorWorker,
		AuthorID:    "tsk_00000",
		AuthorAlias: "worker-0",
		Kind:        RipplePostKindUpdate,
		Body:        "incremental status update",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.AppendRipplePost(post); err != nil {
			b.Fatalf("AppendRipplePost: %v", err)
		}
	}
}

func BenchmarkR14_ListRipplePosts(b *testing.B) {
	st, rid, _ := seedR14RippleTaskStore(b, 20, 4)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		posts, err := st.ListRipplePosts(rid, RipplePostFilter{AfterSeq: 10, Limit: 50})
		if err != nil || len(posts) != 50 {
			b.Fatalf("ListRipplePosts: err=%v len=%d", err, len(posts))
		}
	}
}

func BenchmarkR14_UpdateBotTask(b *testing.B) {
	st, _, task := seedR14RippleTaskStore(b, 20, 4)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		task.InputTokens = i
		task.OutputTokens = i * 2
		if err := st.UpdateBotTask(task); err != nil {
			b.Fatalf("UpdateBotTask: %v", err)
		}
	}
}

func BenchmarkR14_RecordRoutineRun(b *testing.B) {
	st, _, _ := seedR14RippleTaskStore(b, 5, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run := RoutineRun{
			BotID:       "bot-a",
			RoutineID:   "rtn-health",
			RoutineName: "Health Check",
			Trigger:     "schedule",
			Status:      "ok",
			Delivery:    "receipt",
			Output:      "all checks green",
			DurationMs:  120,
		}
		if _, err := st.RecordRoutineRun(run); err != nil {
			b.Fatalf("RecordRoutineRun: %v", err)
		}
	}
}

func TestR14_RippleAndTaskPreparedParity(t *testing.T) {
	t.Parallel()
	st, rid, task := seedR14RippleTaskStore(t, 50, 4)

	members, err := st.ListRippleMembers(rid)
	if err != nil || len(members) != 4 {
		t.Fatalf("ListRippleMembers: err=%v len=%d", err, len(members))
	}
	m, ok, err := st.GetRippleMemberByAlias(rid, "WORKER-2")
	if err != nil || !ok || m.Alias != "worker-2" {
		t.Fatalf("GetRippleMemberByAlias: ok=%v err=%v alias=%q", ok, err, m.Alias)
	}

	p, err := st.AppendRipplePost(RipplePost{
		RippleID:    rid,
		BotID:       "bot-a",
		AuthorAlias: "worker-0",
		Body:        "hello parity",
	})
	if err != nil || p.Seq <= 0 {
		t.Fatalf("AppendRipplePost: seq=%d err=%v", p.Seq, err)
	}
	rp, ok, err := st.GetRipple(rid)
	if err != nil || !ok || rp.UpdatedAt != p.CreatedAt {
		t.Fatalf("GetRipple after post: ok=%v err=%v updatedAt=%q postCreated=%q", ok, err, rp.UpdatedAt, p.CreatedAt)
	}

	task.Status = TaskStatusCompleted
	task.Output = "done"
	if err := st.UpdateBotTask(task); err != nil {
		t.Fatalf("UpdateBotTask: %v", err)
	}
	gotTask, ok, err := st.GetBotTask(task.ID)
	if err != nil || !ok || gotTask.Status != TaskStatusCompleted || gotTask.Output != "done" {
		t.Fatalf("GetBotTask: ok=%v err=%v status=%q output=%q", ok, err, gotTask.Status, gotTask.Output)
	}

	rr, err := st.RecordRoutineRun(RoutineRun{BotID: "bot-a", RoutineID: "rtn-1", Status: "ok", Output: "ok"})
	if err != nil || rr.ID == "" {
		t.Fatalf("RecordRoutineRun: err=%v id=%q", err, rr.ID)
	}
	gotRR, ok, err := st.GetRoutineRun(rr.ID)
	if err != nil || !ok || gotRR.Output != "ok" {
		t.Fatalf("GetRoutineRun: ok=%v err=%v out=%q", ok, err, gotRR.Output)
	}
	latestRR, ok := st.LatestRoutineRun("bot-a", "rtn-1")
	if !ok || latestRR.ID != rr.ID {
		t.Fatalf("LatestRoutineRun: ok=%v id=%q want=%q", ok, latestRR.ID, rr.ID)
	}
}
