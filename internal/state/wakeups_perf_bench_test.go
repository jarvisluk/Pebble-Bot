package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func openWakeupBenchStore(b *testing.B) *Store {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	return st
}

func seedPendingWakeups(b *testing.B, st *Store, count int) []DeferredWakeup {
	b.Helper()
	out := make([]DeferredWakeup, 0, count)
	for i := 0; i < count; i++ {
		botIdx := i % 20
		w, err := st.CreateDeferredWakeup(DeferredWakeup{
			TargetKind: WakeupTargetBot,
			TargetID:   fmt.Sprintf("bot-%02d", botIdx),
			WaitTargets: []WakeupWaitTarget{
				{
					Kind:    WakeupWaitKindBot,
					ID:      fmt.Sprintf("worker-%03d", i%50),
					Label:   fmt.Sprintf("Worker %03d", i%50),
					BotID:   fmt.Sprintf("worker-%03d", i%50),
					MinTurn: 2,
				},
				{
					Kind:  WakeupWaitKindTask,
					ID:    fmt.Sprintf("tsk_%04d", i),
					Label: fmt.Sprintf("Task %04d", i),
				},
			},
			WaitMode:    WakeupWaitModeAll,
			Prompt:      fmt.Sprintf("Resume after dependency %d finishes", i),
			PassSummary: true,
			Status:      WakeupStatusPending,
		})
		if err != nil {
			b.Fatalf("seed CreateDeferredWakeup(%d): %v", i, err)
		}
		out = append(out, w)
	}
	return out
}

func BenchmarkWakeupStoreListPendingEmpty(b *testing.B) {
	st := openWakeupBenchStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListDeferredWakeups(WakeupListFilter{
			Status: WakeupStatusPending,
			Limit:  500,
		})
		if err != nil || len(list) != 0 {
			b.Fatalf("unexpected len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkWakeupStoreListPending200(b *testing.B) {
	st := openWakeupBenchStore(b)
	seedPendingWakeups(b, st, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListDeferredWakeups(WakeupListFilter{
			Status: WakeupStatusPending,
			Limit:  500,
		})
		if err != nil || len(list) != 200 {
			b.Fatalf("unexpected len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkWakeupStoreListPendingByTarget200(b *testing.B) {
	st := openWakeupBenchStore(b)
	seedPendingWakeups(b, st, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListDeferredWakeups(WakeupListFilter{
			TargetKind: WakeupTargetBot,
			TargetID:   "bot-03",
			Status:     WakeupStatusPending,
			Limit:      50,
		})
		if err != nil || len(list) != 10 {
			b.Fatalf("unexpected len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkWakeupStoreGetPending200(b *testing.B) {
	st := openWakeupBenchStore(b)
	seeded := seedPendingWakeups(b, st, 200)
	targetID := seeded[100].ID
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w, ok, err := st.GetDeferredWakeup(targetID)
		if err != nil || !ok || w.ID != targetID {
			b.Fatalf("unexpected ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkWakeupStoreCreateAndCancel(b *testing.B) {
	st := openWakeupBenchStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w, err := st.CreateDeferredWakeup(DeferredWakeup{
			TargetKind: WakeupTargetBot,
			TargetID:   "bot-01",
			WaitTargets: []WakeupWaitTarget{
				{Kind: WakeupWaitKindBot, ID: "worker-1", Label: "Worker 1"},
			},
			WaitMode:    WakeupWaitModeAll,
			Prompt:      "ping",
			PassSummary: true,
			Status:      WakeupStatusPending,
		})
		if err != nil {
			b.Fatalf("CreateDeferredWakeup: %v", err)
		}
		if _, cancelled, err := st.CancelDeferredWakeup(w.ID); err != nil || !cancelled {
			b.Fatalf("CancelDeferredWakeup: cancelled=%v err=%v", cancelled, err)
		}
	}
}
