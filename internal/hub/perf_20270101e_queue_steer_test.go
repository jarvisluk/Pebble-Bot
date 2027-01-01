package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newPerf20270101eBenchStore(b *testing.B) *state.Store {
	b.Helper()
	st, err := state.NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("state.NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	return st
}

func TestPerf20270101eTaskWakeCoalesceShortWindowNoStaleRow(t *testing.T) {
	th := &steerTestHarness{kind: "wakerace", supportsSteer: false}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	// Short window maximizes overlap between timer flush and concurrent persistPendingTaskWake.
	h.setTaskWakeCoalesceWindow(2 * time.Millisecond)
	h.setTaskWakeStuckNoticeDelay(0)

	const rounds = 6
	const perRound = 8
	for r := 0; r < rounds; r++ {
		var wg sync.WaitGroup
		for i := 0; i < perRound; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				tid := fmt.Sprintf("tsk_race_%d_%d", r, idx)
				task := state.BotTask{
					ID:     tid,
					BotID:  "alpha",
					Title:  fmt.Sprintf("Race %d-%d", r, idx),
					Kind:   state.TaskKindWorker,
					Status: state.TaskStatusCompleted,
				}
				_, _ = store.CreateBotTask(task)
				h.enqueueTaskWakeCoalesced(task, fmt.Sprintf("done-%d-%d", r, idx), 1)
			}(i)
		}
		wg.Wait()
	}

	waitCondition(t, 8*time.Second, "all short-window task wakes drained from sqlite", func() bool {
		rows, err := store.ListAllPendingTaskWakes()
		if err != nil {
			return false
		}
		if len(rows) != 0 {
			return false
		}
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.prompts) >= 1
	})

	// Give any in-flight persist/flush goroutines a brief settle window and re-check for late write-backs.
	var lastRows []state.PendingTaskWakeRow
	waitCondition(t, 2*time.Second, "pending_task_wakes remains empty", func() bool {
		rows, err := store.ListAllPendingTaskWakes()
		lastRows = rows
		return err == nil && len(rows) == 0
	})
	if len(lastRows) != 0 {
		t.Fatalf("stale pending_task_wakes remained after flush: %+v", lastRows)
	}
}

func TestPerf20270101eFlushVsRecoverNoDoubleDelivery(t *testing.T) {
	started := make(chan string, 4)
	release := make(chan struct{})
	th := &steerTestHarness{kind: "wakerecoverrace", supportsSteer: false, startedCh: started, releaseCh: release}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	h.setTaskWakeCoalesceWindow(40 * time.Millisecond)
	h.setTaskWakeStuckNoticeDelay(0)

	t1 := state.BotTask{ID: "tsk_rec_1", BotID: "alpha", Title: "Rec 1", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}
	t2 := state.BotTask{ID: "tsk_rec_2", BotID: "alpha", Title: "Rec 2", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}
	t3 := state.BotTask{ID: "tsk_rec_3", BotID: "alpha", Title: "Rec 3", Kind: state.TaskKindWorker, Status: state.TaskStatusCompleted}
	h.enqueueTaskWakeCoalesced(t1, "done-1", 1)
	h.enqueueTaskWakeCoalesced(t2, "done-2", 1)
	h.enqueueTaskWakeCoalesced(t3, "done-3", 1)

	select {
	case <-started:
	case <-time.After(6 * time.Second):
		t.Fatal("timed out waiting for coalesced wake turn to start")
	}

	reg := h.taskWakeReg(false)
	if reg == nil {
		t.Fatal("expected taskWakeCoalescer to be initialized")
	}
	reg.mu.Lock()
	_, inPending := reg.pending["alpha"]
	flushingCount := reg.flushing["alpha"]
	reg.mu.Unlock()
	if inPending {
		t.Fatal("expected batch to have left reg.pending once flush turn started")
	}
	if flushingCount <= 0 {
		t.Fatalf("expected reg.flushing[alpha] > 0 during in-flight flush, got %d", flushingCount)
	}

	// Repeatedly trigger recovery while the flush turn is in flight and rows are still in SQLite.
	h.recoverPendingTaskWakes()
	h.recoverPendingTaskWakes()

	close(release)

	waitCondition(t, 6*time.Second, "pending_task_wakes drained and flushing cleared", func() bool {
		rows, err := store.ListAllPendingTaskWakes()
		if err != nil || len(rows) != 0 {
			return false
		}
		reg.mu.Lock()
		n := reg.flushing["alpha"]
		reg.mu.Unlock()
		return n == 0
	})

	th.mu.Lock()
	prompts := append([]string(nil), th.prompts...)
	th.mu.Unlock()
	if len(prompts) != 1 {
		t.Fatalf("expected exactly 1 coalesced wake turn with no double delivery, got %d: %v", len(prompts), prompts)
	}
	for _, want := range []string{"done-1", "done-2", "done-3"} {
		if !strings.Contains(prompts[0], want) {
			t.Fatalf("coalesced wake prompt missing %q: %s", want, prompts[0])
		}
	}
}

func TestPerf20270101ePopNextClearsPointer(t *testing.T) {
	lane := &botLane{}
	a := &queuedBotJob{id: 1, priority: state.DeliveryPriorityUser}
	b := &queuedBotJob{id: 2, priority: state.DeliveryPriorityUser}
	c := &queuedBotJob{id: 3, priority: state.DeliveryPriorityFront}
	lane.pushQueuedLocked(a)
	lane.pushQueuedLocked(b)
	lane.pushQueuedLocked(c)

	backing := lane.pendingJobs
	if len(backing) != 3 {
		t.Fatalf("len=%d, want 3", len(backing))
	}
	if backing[0] != c || backing[1] != a || backing[2] != b {
		t.Fatalf("unexpected order: %+v", backing)
	}
	got := lane.popNextQueuedLocked()
	if got != c {
		t.Fatalf("popped=%v, want %v", got, c)
	}
	if backing[0] != nil {
		t.Fatalf("expected backing[0] to be cleared to nil on pop, got %v", backing[0])
	}
	if lane.popNextQueuedLocked() != a || lane.popNextQueuedLocked() != b || lane.popNextQueuedLocked() != nil {
		t.Fatal("unexpected pop sequence")
	}
	if cap(lane.pendingJobs) == 0 {
		t.Fatal("expected empty queue to retain backing capacity for reuse")
	}
}

func TestPerf20270101ePushQueuedStableOrder(t *testing.T) {
	lane := &botLane{}
	j1 := &queuedBotJob{id: 10, priority: state.DeliveryPriorityUser, createdAt: "1"}
	j2 := &queuedBotJob{id: 10, priority: state.DeliveryPriorityUser, createdAt: "2"}
	j3 := &queuedBotJob{id: 5, priority: state.DeliveryPriorityUser, createdAt: "3"}
	j4 := &queuedBotJob{id: 99, priority: state.DeliveryPriorityFront, createdAt: "4"}
	j5 := &queuedBotJob{id: 1, priority: state.DeliveryPriorityMaintenance, createdAt: "5"}
	for _, j := range []*queuedBotJob{j1, j2, j3, j4, j5} {
		lane.pushQueuedLocked(j)
	}
	want := []*queuedBotJob{j4, j3, j1, j2, j5}
	if len(lane.pendingJobs) != len(want) {
		t.Fatalf("len=%d, want %d", len(lane.pendingJobs), len(want))
	}
	for i := range want {
		if lane.pendingJobs[i] != want[i] {
			t.Fatalf("index %d: got createdAt=%s (id=%d prio=%d), want createdAt=%s",
				i, lane.pendingJobs[i].createdAt, lane.pendingJobs[i].id, lane.pendingJobs[i].priority, want[i].createdAt)
		}
	}
}

func BenchmarkPerf20270101ePushPopQueuedFIFO(b *testing.B) {
	lane := &botLane{}
	const depth = 32
	for i := 0; i < depth; i++ {
		lane.pushQueuedLocked(&queuedBotJob{id: int64(i + 1), priority: state.DeliveryPriorityUser})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		item := lane.popNextQueuedLocked()
		item.id = int64(depth + i + 1)
		lane.pushQueuedLocked(item)
	}
}

func BenchmarkPerf20270101ePushPopQueuedMixedPriority(b *testing.B) {
	lane := &botLane{}
	const depth = 32
	prios := []int{
		state.DeliveryPriorityFront,
		state.DeliveryPriorityUser,
		state.DeliveryPriorityAgent,
		state.DeliveryPriorityMaintenance,
	}
	for i := 0; i < depth; i++ {
		lane.pushQueuedLocked(&queuedBotJob{id: int64(i + 1), priority: prios[i%len(prios)]})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		item := lane.popNextQueuedLocked()
		item.id = int64(depth + i + 1)
		item.priority = prios[i%len(prios)]
		lane.pushQueuedLocked(item)
	}
}

func BenchmarkPerf20270101eTaskWakeRegParallel(b *testing.B) {
	h := &Hub{}
	h.setTaskWakeStuckNoticeDelay(time.Minute)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = h.taskWakeStuckNoticeDelay()
		}
	})
}

func BenchmarkPerf20270101eEnqueueTaskWakeCoalesced(b *testing.B) {
	st := newPerf20270101eBenchStore(b)
	h := New(&config.HubConfig{}, st, nil, nil)
	b.Cleanup(func() { h.Close() })
	h.setTaskWakeCoalesceWindow(time.Hour)
	task := state.BotTask{
		ID:     "tsk_bench_wake",
		BotID:  "alpha",
		Title:  "Bench Wake",
		Kind:   state.TaskKindWorker,
		Status: state.TaskStatusCompleted,
	}
	if _, err := st.CreateBotTask(task); err != nil {
		b.Fatalf("CreateBotTask: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.enqueueTaskWakeCoalesced(task, "bench-summary", 1)
	}
}
