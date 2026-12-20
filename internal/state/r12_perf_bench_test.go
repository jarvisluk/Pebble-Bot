package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func BenchmarkR12_AppendMessage_UserWithSession(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "r12_msg.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	sess, err := st.EnsureActiveSession("bot-1", "claude", "claude-sonnet-4-6")
	if err != nil {
		b.Fatal(err)
	}
	msg := ChatMessage{
		BotID:     "bot-1",
		SessionID: sess.SessionID,
		Turn:      1,
		Role:      "user",
		From:      "user",
		Text:      "Please run the round-12 performance audit and report before/after benchmarks.",
		Tools:     []string{"read_file", "edit_file", "run_command"},
		Media:     []MessageMedia{{Kind: "image", URL: "/api/media/med_123_abcd.png", Name: "shot.png"}},
		ReplyTo:   &MessageReplyTo{MessageID: "msg_prev_1", Role: "assistant", Excerpt: "Ready."},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m := msg
		m.Turn = i + 1
		if _, err := st.AppendMessage(m); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR12_Deliveries_EnqueueClaimAck(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "r12_deliv.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	// Seed some background historical rows so index selection matters.
	for i := 0; i < 200; i++ {
		_, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind:  DeliveryTargetBot,
			TargetID:    "bot-other",
			Source:      "ripple:r1",
			PayloadJSON: `{"text":"bg"}`,
			Status:      DeliveryStatusAcked,
			Priority:    DeliveryPriorityAgent,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 4; j++ {
			if _, err := st.EnqueueAgentDelivery(AgentDelivery{
				TargetKind:  DeliveryTargetBot,
				TargetID:    "bot-1",
				Source:      "followup",
				PayloadJSON: `{"text":"hello"}`,
				Priority:    DeliveryPriorityUser + (j % 2),
			}); err != nil {
				b.Fatal(err)
			}
		}
		seq := int64(i + 1)
		claimed, err := st.ClaimPendingDeliveries(DeliveryTargetBot, "bot-1", seq, 10)
		if err != nil || len(claimed) != 4 {
			b.Fatalf("ClaimPendingDeliveries: len=%d err=%v", len(claimed), err)
		}
		n, err := st.AckDeliveriesByDispatch(DeliveryTargetBot, "bot-1", seq)
		if err != nil || n != 4 {
			b.Fatalf("AckDeliveriesByDispatch: n=%d err=%v", n, err)
		}
	}
}

func BenchmarkR12_ListPendingDeliveries_Sorted(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "r12_deliv_list.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := 0; i < 64; i++ {
		if _, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind:  DeliveryTargetBot,
			TargetID:    "bot-1",
			Source:      "followup",
			PayloadJSON: `{"text":"item"}`,
			Priority:    10 + (i%4)*10,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := st.ListPendingDeliveries(DeliveryTargetBot, "bot-1", 50)
		if err != nil || len(items) != 50 {
			b.Fatalf("ListPendingDeliveries: len=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkR12_BotTask_EventsAndDispatch(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "r12_task_ev.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	task, err := st.CreateBotTask(BotTask{
		BotID:    "bot-1",
		Title:    "Bench task",
		Prompt:   "run bench",
		RippleID: "rip-1",
	})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if _, err := st.AppendBotTaskEvent(task.ID, "bot-1", TaskEventMessage, map[string]any{"n": i, "text": "step"}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.AppendBotTaskEvent(task.ID, "bot-1", TaskEventStatus, map[string]any{"step": i}); err != nil {
			b.Fatal(err)
		}
		if _, err := st.BumpBotTaskDispatchSeq(task.ID); err != nil {
			b.Fatal(err)
		}
		if _, ok, err := st.GetLatestBotTaskEventByType(task.ID, TaskEventStatus); err != nil || !ok {
			b.Fatalf("GetLatestBotTaskEventByType: ok=%v err=%v", ok, err)
		}
		if evs, err := st.ListBotTaskEventsFiltered(task.ID, 0, 50, true); err != nil || len(evs) == 0 {
			b.Fatalf("ListBotTaskEventsFiltered: len=%d err=%v", len(evs), err)
		}
	}
}

func BenchmarkR12_ListBotTasks_ByRippleUncached(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "r12_ripple_tasks.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := 0; i < 400; i++ {
		rid := ""
		if i%25 == 0 {
			rid = "rip-target"
		} else if i%5 == 0 {
			rid = fmt.Sprintf("rip-%d", i%10)
		}
		if _, err := st.CreateBotTask(BotTask{
			BotID:    fmt.Sprintf("bot-%d", i%4),
			Title:    "Task",
			Prompt:   "do work",
			RippleID: rid,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.bumpTaskVersion() // force SQLite query path
		tasks, err := st.ListBotTasks("", TaskListFilter{RippleID: "rip-target", Limit: 50})
		if err != nil || len(tasks) == 0 {
			b.Fatalf("ListBotTasks: len=%d err=%v", len(tasks), err)
		}
	}
}

func BenchmarkR12_IsSafeMediaBlobID(b *testing.B) {
	ids := []string{
		"med_1734500000123_deadbeef01234567.png",
		"med_1734500000456_0123456789abcdef",
		"../etc/passwd",
		"med_bad_ZZZ.png",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, id := range ids {
			_ = IsSafeMediaBlobID(id)
		}
	}
}

func TestR12_IndexQueryPlans(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "r12_idx.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	cases := []struct {
		name           string
		query          string
		args           []any
		wantIndex      string
		forbidTempTree bool
	}{
		{
			name:           "ListPendingDeliveries_PriorityOrder",
			query:          `EXPLAIN QUERY PLAN SELECT id FROM agent_deliveries WHERE target_kind = ? AND target_id = ? AND status = 'pending' ORDER BY priority ASC, id ASC LIMIT ?`,
			args:           []any{"bot", "bot-1", 50},
			wantIndex:      "idx_agent_deliveries_target_prio",
			forbidTempTree: true,
		},
		{
			name:      "AckDeliveriesByDispatch",
			query:     `EXPLAIN QUERY PLAN SELECT id FROM agent_deliveries WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?`,
			args:      []any{"bot", "bot-1", 1},
			wantIndex: "idx_agent_deliveries_dispatch",
		},
		{
			name:      "ListBotTasks_ByRipple",
			query:     `EXPLAIN QUERY PLAN SELECT id FROM bot_tasks WHERE ripple_id = ? ORDER BY created_at DESC LIMIT ?`,
			args:      []any{"rip-1", 50},
			wantIndex: "idx_bot_tasks_ripple",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := st.reader().Query(tc.query, tc.args...)
			if err != nil {
				t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
			}
			defer rows.Close()
			var details string
			for rows.Next() {
				var id, parent, notused int
				var d string
				if err := rows.Scan(&id, &parent, &notused, &d); err != nil {
					t.Fatal(err)
				}
				if details != "" {
					details += " | "
				}
				details += d
			}
			if !containsSubstr(details, tc.wantIndex) {
				t.Fatalf("expected index %q in plan, got: %s", tc.wantIndex, details)
			}
			if tc.forbidTempTree && containsSubstr(details, "TEMP B-TREE") {
				t.Fatalf("unexpected TEMP B-TREE in plan: %s", details)
			}
		})
	}
}

func containsSubstr(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestR12_IsSafeMediaBlobID_Cases(t *testing.T) {
	t.Parallel()
	cases := []struct {
		id   string
		want bool
	}{
		{"med_1734500000123_deadbeef01234567.png", true},
		{"med_0_a.jpg", true},
		{"med_42_0123456789abcdef", true},
		{"med_42_abc.123456789012", true},
		{"med_42_abc.1234567890123", false},
		{"med_42_ABC.png", false},
		{"med_42_abc.PNG", false},
		{"med__abc.png", false},
		{"med_42_.png", false},
		{"med_42_abc.", false},
		{"../med_42_abc.png", false},
		{"med_42_abc.png ", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsSafeMediaBlobID(tc.id); got != tc.want {
			t.Errorf("IsSafeMediaBlobID(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestR12_ClaimPendingDeliveries_OrderAndAtomicity(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "r12_claim.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	priorities := []int{30, 10, 20, 10}
	for i, p := range priorities {
		if _, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind:  DeliveryTargetBot,
			TargetID:    "bot-1",
			Source:      fmt.Sprintf("s%d", i),
			PayloadJSON: fmt.Sprintf(`{"i":%d}`, i),
			Priority:    p,
		}); err != nil {
			t.Fatal(err)
		}
	}
	claimed, err := st.ClaimPendingDeliveries(DeliveryTargetBot, "bot-1", 7, 3)
	if err != nil {
		t.Fatalf("ClaimPendingDeliveries: %v", err)
	}
	if len(claimed) != 3 {
		t.Fatalf("claimed len=%d, want 3", len(claimed))
	}
	if claimed[0].Priority != 10 || claimed[1].Priority != 10 || claimed[2].Priority != 20 {
		t.Fatalf("unexpected priority order: %d, %d, %d", claimed[0].Priority, claimed[1].Priority, claimed[2].Priority)
	}
	if claimed[0].ID >= claimed[1].ID {
		t.Fatalf("expected ascending ID tie-break: %d >= %d", claimed[0].ID, claimed[1].ID)
	}
	for _, d := range claimed {
		if d.Status != DeliveryStatusInFlight || d.DispatchSeq != 7 {
			t.Fatalf("unexpected claimed status/seq: %+v", d)
		}
	}
	rem, err := st.ListPendingDeliveries(DeliveryTargetBot, "bot-1", 10)
	if err != nil || len(rem) != 1 || rem[0].Priority != 30 {
		t.Fatalf("remaining pending: len=%d err=%v", len(rem), err)
	}
	acked, err := st.AckDeliveriesByDispatch(DeliveryTargetBot, "bot-1", 7)
	if err != nil || acked != 3 {
		t.Fatalf("AckDeliveriesByDispatch: acked=%d err=%v", acked, err)
	}
}
