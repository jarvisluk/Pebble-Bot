package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"fmt"
	"path/filepath"
	"testing"
)

func setupWakeupBenchHub(b *testing.B, botCount, pendingCount int) (*Hub, []string) {
	b.Helper()
	tmp := b.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "hub_bench.db"))
	if err != nil {
		b.Fatalf("state.NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		b.Fatalf("state.NewMessageStore: %v", err)
	}
	bots := make([]config.BotConfig, 0, botCount)
	botIDs := make([]string, 0, botCount)
	for i := 0; i < botCount; i++ {
		id := fmt.Sprintf("bot-%02d", i)
		botIDs = append(botIDs, id)
		bots = append(bots, config.BotConfig{
			ID:        id,
			Name:      fmt.Sprintf("Bot %02d", i),
			Harness:   "wakeupfake",
			Model:     "m1",
			Workspace: filepath.Join(tmp, "ws_"+id),
		})
	}
	cfg := &config.HubConfig{
		SharedDir: filepath.Join(tmp, "_shared"),
		Bots:      bots,
	}
	reg := harness.NewRegistry()
	reg.Register(newWakeupTestHarness())
	h := New(cfg, st, msgStore, reg)
	b.Cleanup(func() {
		h.Close()
		_ = st.Close()
	})

	for i := 0; i < pendingCount; i++ {
		targetBot := botIDs[i%botCount]
		waitBot := botIDs[(i+1)%botCount]
		if _, err := st.CreateDeferredWakeup(state.DeferredWakeup{
			TargetKind: state.WakeupTargetBot,
			TargetID:   targetBot,
			WaitTargets: []state.WakeupWaitTarget{
				{
					Kind:    state.WakeupWaitKindBot,
					ID:      waitBot,
					Label:   waitBot,
					BotID:   waitBot,
					MinTurn: 999,
				},
				{
					Kind:  state.WakeupWaitKindTask,
					ID:    fmt.Sprintf("tsk_dep_%04d", i),
					Label: fmt.Sprintf("Task %04d", i),
				},
			},
			WaitMode:    state.WakeupWaitModeAll,
			Prompt:      fmt.Sprintf("Follow up #%d", i),
			PassSummary: true,
			Status:      state.WakeupStatusPending,
		}); err != nil {
			b.Fatalf("seed wakeup %d: %v", i, err)
		}
	}
	return h, botIDs
}

func BenchmarkWakeupOnBotTurnFinishedNoPending(b *testing.B) {
	h, botIDs := setupWakeupBenchHub(b, 10, 0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.onBotTurnFinished(botIDs[0], "", nil)
	}
}

func BenchmarkWakeupOnBotTurnFinishedNoMatch200(b *testing.B) {
	h, _ := setupWakeupBenchHub(b, 20, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.onBotTurnFinished("unwatched-bot", "", nil)
	}
}

func BenchmarkWakeupOnTaskSettledNoMatch200(b *testing.B) {
	h, _ := setupWakeupBenchHub(b, 20, 200)
	task := state.BotTask{
		ID:     "tsk_unwatched_9999",
		BotID:  "bot-00",
		Status: state.TaskStatusCompleted,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.onTaskSettled(task)
	}
}

func BenchmarkWakeupListPendingByBot200(b *testing.B) {
	h, botIDs := setupWakeupBenchHub(b, 20, 200)
	filter := state.WakeupListFilter{
		TargetKind: state.WakeupTargetBot,
		TargetID:   botIDs[3],
		Status:     state.WakeupStatusPending,
		Limit:      50,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := h.ListWakeups("", filter)
		if err != nil || len(list) != 10 {
			b.Fatalf("unexpected len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkWakeupBotStatuses200(b *testing.B) {
	h, _ := setupWakeupBenchHub(b, 20, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		statuses, err := h.Status("")
		if err != nil || len(statuses) != 20 {
			b.Fatalf("unexpected len=%d err=%v", len(statuses), err)
		}
	}
}

func BenchmarkWakeupCycleDetect200(b *testing.B) {
	h, _ := setupWakeupBenchHub(b, 20, 200)
	newTargets := []state.WakeupWaitTarget{
		{Kind: state.WakeupWaitKindBot, ID: "bot-05", BotID: "bot-05"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hasCycle, err := h.hasWakeupDependencyCycle(state.WakeupTargetBot, "bot-new", newTargets)
		if err != nil || hasCycle {
			b.Fatalf("unexpected cycle=%v err=%v", hasCycle, err)
		}
	}
}

func BenchmarkWakeupParallelHotPath200(b *testing.B) {
	h, botIDs := setupWakeupBenchHub(b, 20, 200)
	task := state.BotTask{
		ID:     "tsk_unwatched_parallel",
		BotID:  "bot-00",
		Status: state.TaskStatusCompleted,
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := 0
		for pb.Next() {
			switch idx % 3 {
			case 0:
				h.onBotTurnFinished("unwatched-bot", "", nil)
			case 1:
				h.onTaskSettled(task)
			case 2:
				_, _ = h.ListWakeups("", state.WakeupListFilter{
					TargetKind: state.WakeupTargetBot,
					TargetID:   botIDs[idx%len(botIDs)],
					Status:     state.WakeupStatusPending,
					Limit:      50,
				})
			}
			idx++
		}
	})
}
