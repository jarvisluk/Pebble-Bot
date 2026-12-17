package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func BenchmarkR6ListMessagesColdStart(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 500; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if _, err := st.AppendMessage(ChatMessage{
			BotID:     "alpha",
			SessionID: "sess_cold",
			Turn:      i/2 + 1,
			Role:      role,
			From:      "web",
			Text:      fmt.Sprintf("cold start message #%d with realistic text body", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	_ = st.Close()

	// Reopen freshly so BotMessageVersion starts at 0.
	st2, err := NewStore(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	defer st2.Close()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		msgs, err := st2.ListMessages("alpha", 200)
		if err != nil || len(msgs) != 200 {
			b.Fatalf("ListMessages failed: len=%d err=%v", len(msgs), err)
		}
	}
}

func BenchmarkR6ListBotTasksColdStart(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := st.CreateBotTask(BotTask{
			ID:     fmt.Sprintf("task_%04d", i),
			BotID:  "alpha",
			Kind:   "worker",
			Title:  fmt.Sprintf("Worker task %d", i),
			Status: "done",
		}); err != nil {
			b.Fatal(err)
		}
	}
	_ = st.Close()

	st2, err := NewStore(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	defer st2.Close()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tasks, err := st2.ListBotTasks("alpha", TaskListFilter{Limit: 50})
		if err != nil || len(tasks) != 50 {
			b.Fatalf("ListBotTasks failed: len=%d err=%v", len(tasks), err)
		}
	}
}

func BenchmarkR6ListRippleMembers(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 800; i++ {
		rid := fmt.Sprintf("rip_%03d", i%100)
		if _, err := st.CreateBotTask(BotTask{
			ID:       fmt.Sprintf("task_r_%04d", i),
			BotID:    "alpha",
			Kind:     "worker",
			RippleID: rid,
			Alias:    fmt.Sprintf("member-%d", i%8),
			Status:   "running",
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rid := fmt.Sprintf("rip_%03d", i%100)
		members, err := st.ListRippleMembers(rid)
		if err != nil || len(members) != 8 {
			b.Fatalf("ListRippleMembers failed: len=%d err=%v", len(members), err)
		}
	}
}

func BenchmarkR6HasCompletedRoutineSlotKey(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 1500; i++ {
		if _, err := st.RecordRoutineRun(RoutineRun{
			ID:         fmt.Sprintf("rr_%04d", i),
			BotID:      "alpha",
			RoutineID:  "rt_1",
			Status:     "ok",
			SlotKey:    fmt.Sprintf("alpha:rt_1:2026-12-%02d:%04d", (i%28)+1, i),
			StartedAt:  "2026-12-18T00:00:00.000000000Z",
			FinishedAt: "2026-12-18T00:00:01.000000000Z",
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ok := st.HasCompletedRoutineSlotKey("alpha:rt_1:2026-12-01:1400")
		if !ok {
			b.Fatalf("HasCompletedRoutineSlotKey failed: ok=%v", ok)
		}
	}
}

func BenchmarkR6ClaimPendingDeliveries(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	// Pre-populate acked noise plus pending rows.
	for i := 0; i < 400; i++ {
		if _, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind:  DeliveryTargetTask,
			TargetID:    "task_hot",
			Source:      "web",
			Status:      DeliveryStatusAcked,
			Priority:    20,
			PayloadJSON: `{"text":"done"}`,
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for j := 0; j < 20; j++ {
			if _, err := st.EnqueueAgentDelivery(AgentDelivery{
				TargetKind:  DeliveryTargetTask,
				TargetID:    "task_hot",
				Source:      "web",
				Priority:    10 + (j % 3),
				PayloadJSON: `{"text":"pending"}`,
			}); err != nil {
				b.Fatal(err)
			}
		}
		b.StartTimer()
		claimed, err := st.ClaimPendingDeliveries(DeliveryTargetTask, "task_hot", int64(i+1), 20)
		if err != nil || len(claimed) != 20 {
			b.Fatalf("ClaimPendingDeliveries failed: len=%d err=%v", len(claimed), err)
		}
		b.StopTimer()
		_, _ = st.AckDeliveriesByDispatch(DeliveryTargetTask, "task_hot", int64(i+1))
	}
}
