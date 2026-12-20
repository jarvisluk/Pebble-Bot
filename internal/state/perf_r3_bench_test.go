package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkR3_GetLatestBotTaskEventsByType(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	taskIDs := make([]string, 20)
	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	ts := "2026-12-17T00:00:00.000000000Z"
	for i := 0; i < 20; i++ {
		tid := fmt.Sprintf("tsk_r3_%02d", i)
		taskIDs[i] = tid
		if _, err := stmt.Exec(tid, "alpha", "placement", `{"mode":"local_same_peer","reason":"bench"}`, ts); err != nil {
			b.Fatal(err)
		}
		for c := 0; c < 500; c++ {
			if _, err := stmt.Exec(tid, "alpha", "chunk", `{"chunk":"streaming output delta"}`, ts); err != nil {
				b.Fatal(err)
			}
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got, err := st.GetLatestBotTaskEventsByType(taskIDs, "placement")
		if err != nil || len(got) != 20 {
			b.Fatalf("GetLatestBotTaskEventsByType: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkR3_ListBotTaskEventsExcludeChunks(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	ts := "2026-12-17T00:00:00.000000000Z"
	for c := 0; c < 5000; c++ {
		et := "chunk"
		if c%500 == 0 {
			et = "tool"
		}
		if _, err := stmt.Exec("tsk_stream_heavy", "alpha", et, `{"text":"delta"}`, ts); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evs, err := st.ListBotTaskEventsFiltered("tsk_stream_heavy", 0, 50, true)
		if err != nil || len(evs) != 10 {
			b.Fatalf("ListBotTaskEventsFiltered: len=%d err=%v", len(evs), err)
		}
	}
}

func BenchmarkR3_GetRippleMemberByAlias(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO bot_tasks(id, bot_id, title, prompt, status, ripple_id, alias, created_at) VALUES (?, 'alpha', 't', 'p', 'running', ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		rid := fmt.Sprintf("rip_%03d", i%50)
		alias := fmt.Sprintf("worker-%d", i%10)
		ts := fmt.Sprintf("2026-12-17T00:%02d:%02d.%09dZ", (i/60)%60, i%60, i)
		if _, err := stmt.Exec(fmt.Sprintf("tsk_rip_%04d", i), rid, alias, ts); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, ok, err := st.GetRippleMemberByAlias("rip_025", "worker-5")
		if err != nil || !ok {
			b.Fatalf("GetRippleMemberByAlias: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR3_ListPendingDeliveries(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO agent_deliveries(target_kind, target_id, source, payload_json, status, priority, created_at, updated_at) VALUES ('task', ?, 'ripple:r1', '{"text":"msg"}', ?, ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	ts := "2026-12-17T00:00:00.000000000Z"
	for i := 0; i < 2000; i++ {
		if _, err := stmt.Exec("tsk_hot", "acked", 20, ts, ts); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		if _, err := stmt.Exec("tsk_hot", "pending", 20-(i%5), ts, ts); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		items, err := st.ListPendingDeliveries(DeliveryTargetTask, "tsk_hot", 20)
		if err != nil || len(items) != 10 {
			b.Fatalf("ListPendingDeliveries: len=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkR3_HasCompletedRoutineSlotKey(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO routine_runs(id, bot_id, routine_id, status, started_at, finished_at, slot_key) VALUES (?, 'alpha', 'rt_1', 'ok', ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	ts := "2026-12-17T00:00:00.000000000Z"
	for i := 0; i < 5000; i++ {
		if _, err := stmt.Exec(fmt.Sprintf("rr_%05d", i), ts, ts, fmt.Sprintf("alpha:rt_1:interval:%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !st.HasCompletedRoutineSlotKey("alpha:rt_1:interval:4999") {
			b.Fatal("expected slot key completed")
		}
	}
}

func BenchmarkR3_MarkBotTaskEventsBotRead(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	ts := "2026-12-17T00:00:00.000000000Z"
	seqs := make([]int64, 20)
	for i := 0; i < 20; i++ {
		ev, err := st.AppendBotTaskEvent("tsk_read_bench", "alpha", TaskEventMessage, map[string]any{"text": fmt.Sprintf("msg %d", i)})
		if err != nil {
			b.Fatal(err)
		}
		seqs[i] = ev.Seq
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if _, err := st.DB().Exec(`UPDATE bot_task_events SET payload_json = '{"text":"msg"}' WHERE task_id = 'tsk_read_bench'`); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		updated, err := st.MarkBotTaskEventsBotRead("tsk_read_bench", seqs, ts)
		if err != nil || len(updated) != 20 {
			b.Fatalf("MarkBotTaskEventsBotRead: len=%d err=%v", len(updated), err)
		}
	}
}

func BenchmarkR3_ListSessionsSearchSnippets(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	for s := 0; s < 30; s++ {
		sess, err := st.EnsureActiveSession("alpha", "claude", "claude-opus-4-6")
		if err != nil {
			b.Fatal(err)
		}
		for m := 0; m < 10; m++ {
			txt := fmt.Sprintf("discussion about quantum_benchmark_token in session %d turn %d", s, m)
			if _, err := st.AppendMessage(ChatMessage{
				BotID:     "alpha",
				SessionID: sess.ID,
				Turn:      m + 1,
				Role:      "user",
				Text:      txt,
			}); err != nil {
				b.Fatal(err)
			}
		}
		if _, _, err := st.ArchiveSessionByID(sess.ID, "done", "", ""); err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		res, err := st.ListSessions(SessionListOptions{
			BotID:         "alpha",
			IncludeActive: true,
			Query:         "quantum_benchmark_token",
			Limit:         30,
		})
		if err != nil || len(res) != 30 {
			b.Fatalf("ListSessions: len=%d err=%v", len(res), err)
		}
	}
}

func explainPlan(t *testing.T, st *Store, query string, args ...any) string {
	t.Helper()
	rows, err := st.DB().Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan explain row: %v", err)
		}
		lines = append(lines, detail)
	}
	return strings.Join(lines, "\n")
}

func TestR3_IndexQueryPlans(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cases := []struct {
		name           string
		query          string
		args           []any
		wantIndex      string
		forbidTempTree bool
	}{
		{
			name: "GetLatestBotTaskEventByType",
			query: `SELECT seq FROM bot_task_events
				WHERE task_id = ? AND event_type = ?
				ORDER BY seq DESC LIMIT 1`,
			args:           []any{"tsk_1", "placement"},
			wantIndex:      "idx_bot_task_events_task_type_seq",
			forbidTempTree: true,
		},
		{
			name: "ListBotTaskEventsFiltered_excludeChunks",
			query: `SELECT seq FROM bot_task_events
				WHERE task_id = ? AND seq > ? AND event_type != 'chunk'
				ORDER BY seq ASC LIMIT 50`,
			args:           []any{"tsk_1", 0},
			wantIndex:      "idx_bot_task_events_nonchunk",
			forbidTempTree: true,
		},
		{
			name: "GetRippleMemberByAlias",
			query: `SELECT id FROM bot_tasks
				WHERE ripple_id = ? AND LOWER(alias) = LOWER(?)
				ORDER BY rowid DESC LIMIT 1`,
			args:           []any{"rip_1", "worker-1"},
			wantIndex:      "idx_bot_tasks_ripple_alias",
			forbidTempTree: true,
		},
		{
			name: "ListPendingDeliveries",
			query: `SELECT id FROM agent_deliveries
				WHERE target_kind = ? AND target_id = ? AND status = 'pending'
				ORDER BY priority ASC, id ASC LIMIT 20`,
			args:           []any{"task", "tsk_1"},
			wantIndex:      "idx_agent_deliveries_target_prio",
			forbidTempTree: true,
		},
		{
			name: "HasCompletedRoutineSlotKey",
			query: `SELECT 1 FROM routine_runs
				WHERE slot_key = ? AND status IN ('ok', 'error') LIMIT 1`,
			args:      []any{"alpha:rt_1:interval:1"},
			wantIndex: "idx_routine_runs_slot_key_status",
		},
		{
			name: "ListRipples_created",
			query: `SELECT id FROM ripples
				ORDER BY created_at DESC LIMIT 20`,
			wantIndex:      "idx_ripples_created",
			forbidTempTree: true,
		},
		{
			name: "ListRipples_status_created",
			query: `SELECT id FROM ripples
				WHERE status = ?
				ORDER BY created_at DESC LIMIT 20`,
			args:           []any{"active"},
			wantIndex:      "idx_ripples_status_created",
			forbidTempTree: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainPlan(t, st, tc.query, tc.args...)
			if !strings.Contains(plan, tc.wantIndex) {
				t.Fatalf("expected index %q in plan, got:\n%s", tc.wantIndex, plan)
			}
			if tc.forbidTempTree && strings.Contains(plan, "USE TEMP B-TREE") {
				t.Fatalf("unexpected TEMP B-TREE in plan:\n%s", plan)
			}
		})
	}
}

func TestR3_StoreOptimizationCorrectness(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. MarkBotTaskEventsBotRead preserves input order and skips already-read/duplicate seqs.
	ev1, err := st.AppendBotTaskEvent("tsk_corr", "alpha", TaskEventMessage, map[string]any{"text": "first"})
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := st.AppendBotTaskEvent("tsk_corr", "alpha", TaskEventMessage, map[string]any{"text": "second"})
	if err != nil {
		t.Fatal(err)
	}
	// Request in reverse order with duplicate seq.
	ts := "2026-12-17T01:02:03Z"
	got, err := st.MarkBotTaskEventsBotRead("tsk_corr", []int64{ev2.Seq, ev1.Seq, ev2.Seq}, ts)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Seq != ev2.Seq || got[1].Seq != ev1.Seq {
		t.Fatalf("unexpected MarkBotTaskEventsBotRead result: %+v", got)
	}
	// Second call must be idempotent (0 updated).
	gotAgain, err := st.MarkBotTaskEventsBotRead("tsk_corr", []int64{ev1.Seq, ev2.Seq}, ts)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotAgain) != 0 {
		t.Fatalf("expected 0 updated on idempotent call, got %d", len(gotAgain))
	}

	// 2. ArchivedCount cache invalidates when archiving a session.
	if c := st.ArchivedCount("alpha"); c != 0 {
		t.Fatalf("expected 0 archived initially, got %d", c)
	}
	sess, err := st.EnsureActiveSession("alpha", "claude", "claude-opus-4-6")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ArchiveSessionByID(sess.ID, "done", "", ""); err != nil {
		t.Fatal(err)
	}
	if c := st.ArchivedCount("alpha"); c != 1 {
		t.Fatalf("expected 1 archived after archive, got %d", c)
	}

	// 3. GetLastPreviewMessage skips internal/system/context_rotation/agent_reply.
	if _, ok, err := st.GetLastPreviewMessage("alpha"); err != nil || ok {
		t.Fatalf("expected no preview message initially, ok=%v err=%v", ok, err)
	}
	if _, err := st.AppendMessage(ChatMessage{BotID: "alpha", Role: "assistant", Text: "visible reply"}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"internal", "system", "context_rotation", "agent_reply"} {
		if _, err := st.AppendMessage(ChatMessage{BotID: "alpha", Role: role, Text: "hidden " + role}); err != nil {
			t.Fatal(err)
		}
	}
	msg, ok, err := st.GetLastPreviewMessage("alpha")
	if err != nil || !ok {
		t.Fatalf("GetLastPreviewMessage failed: ok=%v err=%v", ok, err)
	}
	if msg.Text != "visible reply" {
		t.Fatalf("expected 'visible reply', got %q", msg.Text)
	}
}
