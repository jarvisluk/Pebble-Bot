package state

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestAgentDeliveriesLifecycleAndAtomicity(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Nil store guards.
	var nilStore *Store
	if _, err := nilStore.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "t1"}); err == nil {
		t.Fatal("expected error on nil store enqueue")
	}
	if _, err := nilStore.ClaimPendingDeliveries(DeliveryTargetTask, "t1", 1, 10); err == nil {
		t.Fatal("expected error on nil store claim")
	}
	if _, err := nilStore.AckDeliveriesByDispatch(DeliveryTargetTask, "t1", 1); err == nil {
		t.Fatal("expected error on nil store ack")
	}
	if _, err := nilStore.ReleaseInFlightDeliveries(DeliveryTargetTask, "t1", 1); err == nil {
		t.Fatal("expected error on nil store release")
	}
	if _, err := nilStore.MarkDeliveriesDead(DeliveryTargetTask, "t1"); err == nil {
		t.Fatal("expected error on nil store mark dead")
	}
	if list, err := nilStore.ListPendingDeliveries(DeliveryTargetTask, "t1", 10); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list on nil store, got %+v err=%v", list, err)
	}
	if n, err := nilStore.RecoverInFlightDeliveries(); err != nil || n != 0 {
		t.Fatalf("expected 0 recovered on nil store, got %d err=%v", n, err)
	}

	// Validation errors.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: "unknown", TargetID: "t1"}); err == nil {
		t.Fatal("expected error for invalid target_kind")
	}
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: ""}); err == nil {
		t.Fatal("expected error for empty target_id")
	}
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "t1", Status: "bogus"}); err == nil {
		t.Fatal("expected error for invalid status")
	}

	// Enqueue 3 deliveries for task t1 and 1 for task t2.
	d1, err := st.EnqueueAgentDelivery(AgentDelivery{
		TargetKind:  DeliveryTargetTask,
		TargetID:    "t1",
		Source:      "followup",
		PayloadJSON: `{"text":"first"}`,
	})
	if err != nil || d1.ID <= 0 || d1.Status != DeliveryStatusPending {
		t.Fatalf("EnqueueAgentDelivery d1: %+v err=%v", d1, err)
	}
	d2, err := st.EnqueueAgentDelivery(AgentDelivery{
		TargetKind: DeliveryTargetTask,
		TargetID:   "t1",
		Source:     "ripple:rpl_1",
		BoardSeq:   12,
	})
	if err != nil || d2.ID <= d1.ID || d2.PayloadJSON != "{}" {
		t.Fatalf("EnqueueAgentDelivery d2: %+v err=%v", d2, err)
	}
	d3, err := st.EnqueueAgentDelivery(AgentDelivery{
		TargetKind:  DeliveryTargetTask,
		TargetID:    "t1",
		Source:      "followup",
		PayloadJSON: `{"text":"third"}`,
	})
	if err != nil || d3.ID <= d2.ID {
		t.Fatalf("EnqueueAgentDelivery d3: %+v err=%v", d3, err)
	}
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{
		TargetKind: DeliveryTargetTask,
		TargetID:   "t2",
		Source:     "followup",
	}); err != nil {
		t.Fatalf("EnqueueAgentDelivery t2: %v", err)
	}

	// ListPendingDeliveries preserves FIFO id ASC order and isolates by target.
	pending, err := st.ListPendingDeliveries(DeliveryTargetTask, "t1", 10)
	if err != nil || len(pending) != 3 {
		t.Fatalf("ListPendingDeliveries t1: len=%d err=%v", len(pending), err)
	}
	if pending[0].ID != d1.ID || pending[1].ID != d2.ID || pending[2].ID != d3.ID {
		t.Fatalf("expected FIFO order [%d %d %d], got %+v", d1.ID, d2.ID, d3.ID, pending)
	}

	// ClaimPendingDeliveries with limit=2 claims only d1 and d2 under dispatch_seq=5.
	claimed, err := st.ClaimPendingDeliveries(DeliveryTargetTask, "t1", 5, 2)
	if err != nil || len(claimed) != 2 {
		t.Fatalf("ClaimPendingDeliveries limit=2: %+v err=%v", claimed, err)
	}
	if claimed[0].ID != d1.ID || claimed[1].ID != d2.ID || claimed[0].Status != DeliveryStatusInFlight || claimed[0].DispatchSeq != 5 {
		t.Fatalf("unexpected claimed rows: %+v", claimed)
	}

	// Remaining pending should only be d3.
	left, err := st.ListPendingDeliveries(DeliveryTargetTask, "t1", 10)
	if err != nil || len(left) != 1 || left[0].ID != d3.ID {
		t.Fatalf("expected only d3 pending, got %+v err=%v", left, err)
	}

	// Release dispatch_seq=5 returns d1 and d2 back to pending.
	released, err := st.ReleaseInFlightDeliveries(DeliveryTargetTask, "t1", 5)
	if err != nil || released != 2 {
		t.Fatalf("ReleaseInFlightDeliveries: released=%d err=%v, want 2", released, err)
	}
	pendingAfterRelease, err := st.ListPendingDeliveries(DeliveryTargetTask, "t1", 10)
	if err != nil || len(pendingAfterRelease) != 3 {
		t.Fatalf("expected 3 pending after release, got %+v err=%v", pendingAfterRelease, err)
	}
	if pendingAfterRelease[0].DispatchSeq != 0 || pendingAfterRelease[1].DispatchSeq != 0 {
		t.Fatalf("expected dispatch_seq reset to 0 after release, got %+v", pendingAfterRelease)
	}

	// Claim all 3 under dispatch_seq=6, ack dispatch_seq=6.
	claimedAll, err := st.ClaimPendingDeliveries(DeliveryTargetTask, "t1", 6, 100)
	if err != nil || len(claimedAll) != 3 {
		t.Fatalf("ClaimPendingDeliveries all: %+v err=%v", claimedAll, err)
	}
	// Wrong dispatch_seq ack must affect 0 rows.
	if n, err := st.AckDeliveriesByDispatch(DeliveryTargetTask, "t1", 99); err != nil || n != 0 {
		t.Fatalf("expected 0 acked for wrong dispatch_seq, got %d err=%v", n, err)
	}
	acked, err := st.AckDeliveriesByDispatch(DeliveryTargetTask, "t1", 6)
	if err != nil || acked != 3 {
		t.Fatalf("AckDeliveriesByDispatch: acked=%d err=%v, want 3", acked, err)
	}
	if rem, err := st.ListPendingDeliveries(DeliveryTargetTask, "t1", 10); err != nil || len(rem) != 0 {
		t.Fatalf("expected 0 pending after ack, got %+v err=%v", rem, err)
	}

	// Concurrent claims never double-claim the same row.
	for i := 0; i < 10; i++ {
		if _, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind: DeliveryTargetTask,
			TargetID:   "t_race",
			Source:     "followup",
		}); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := make(map[int64]int)
	for g := 1; g <= 5; g++ {
		wg.Add(1)
		seq := int64(g)
		go func() {
			defer wg.Done()
			got, cErr := st.ClaimPendingDeliveries(DeliveryTargetTask, "t_race", seq, 3)
			if cErr != nil {
				t.Errorf("concurrent claim err: %v", cErr)
				return
			}
			mu.Lock()
			for _, d := range got {
				seen[d.ID]++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(seen) != 10 {
		t.Fatalf("expected all 10 deliveries claimed across goroutines, got %d", len(seen))
	}
	for id, cnt := range seen {
		if cnt != 1 {
			t.Fatalf("delivery %d claimed %d times (expected 1)", id, cnt)
		}
	}

	// MarkDeliveriesDead marks both pending and in_flight rows dead for target only.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "t_dead", Source: "followup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "t_dead", Source: "followup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimPendingDeliveries(DeliveryTargetTask, "t_dead", 1, 1); err != nil {
		t.Fatal(err)
	}
	deadN, err := st.MarkDeliveriesDead(DeliveryTargetTask, "t_dead")
	if err != nil || deadN != 2 {
		t.Fatalf("MarkDeliveriesDead: dead=%d err=%v, want 2", deadN, err)
	}
	// Task t2's pending row must remain untouched.
	t2Pending, err := st.ListPendingDeliveries(DeliveryTargetTask, "t2", 10)
	if err != nil || len(t2Pending) != 1 {
		t.Fatalf("expected t2 pending untouched, got %+v err=%v", t2Pending, err)
	}
}

func TestRecoverInFlightDeliveriesOnStartup(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Create tasks across non-terminal and terminal statuses.
	waitingTask, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "w", Status: TaskStatusWaiting})
	if err != nil {
		t.Fatal(err)
	}
	pausedTask, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "p", Status: TaskStatusPausedQuota})
	if err != nil {
		t.Fatal(err)
	}
	failedTask, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "f", Status: TaskStatusFailed})
	if err != nil {
		t.Fatal(err)
	}
	cancelledTask, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "c", Status: TaskStatusCancelled})
	if err != nil {
		t.Fatal(err)
	}

	// Seed deliveries:
	// 1) waitingTask: 1 in_flight + 1 pending -> in_flight resets to pending, both stay pending.
	dWaitInFlight, _ := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: waitingTask.ID, Source: "ripple:r1", BoardSeq: 5})
	if _, err := st.ClaimPendingDeliveries(DeliveryTargetTask, waitingTask.ID, 3, 1); err != nil {
		t.Fatal(err)
	}
	dWaitPending, _ := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: waitingTask.ID, Source: "ripple:r1", BoardSeq: 6})

	// 2) pausedTask: 1 in_flight -> resets to pending.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: pausedTask.ID, Source: "followup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimPendingDeliveries(DeliveryTargetTask, pausedTask.ID, 2, 1); err != nil {
		t.Fatal(err)
	}

	// 3) failedTask: 1 in_flight + 1 pending -> both marked dead.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: failedTask.ID, Source: "followup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimPendingDeliveries(DeliveryTargetTask, failedTask.ID, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: failedTask.ID, Source: "followup"}); err != nil {
		t.Fatal(err)
	}

	// 4) cancelledTask: 1 pending -> marked dead.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: cancelledTask.ID, Source: "followup"}); err != nil {
		t.Fatal(err)
	}

	// 5) orphaned task ID: 1 pending -> marked dead.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: "tsk_missing", Source: "followup"}); err != nil {
		t.Fatal(err)
	}

	// 6) bot target: 1 in_flight -> resets to pending.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetBot, TargetID: "ops", Source: "bot_reply:tsk_1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimPendingDeliveries(DeliveryTargetBot, "ops", 7, 1); err != nil {
		t.Fatal(err)
	}

	// 7) already acked row on failedTask -> must stay acked.
	if _, err := st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: failedTask.ID, Source: "followup", Status: DeliveryStatusAcked}); err != nil {
		t.Fatal(err)
	}

	changed, err := st.RecoverInFlightDeliveries()
	if err != nil {
		t.Fatalf("RecoverInFlightDeliveries: %v", err)
	}
	// Dead: 2 (failedTask) + 1 (cancelledTask) + 1 (orphan) = 4
	// Reset in_flight->pending: 1 (waitingTask) + 1 (pausedTask) + 1 (bot) = 3
	// Total = 7
	if changed != 7 {
		t.Fatalf("expected 7 recovered rows, got %d", changed)
	}

	// Second call is an idempotent no-op.
	if changed2, err := st.RecoverInFlightDeliveries(); err != nil || changed2 != 0 {
		t.Fatalf("expected 0 on second recovery pass, got %d err=%v", changed2, err)
	}

	// Verify waitingTask has both deliveries pending with dispatch_seq=0.
	wPending, err := st.ListPendingDeliveries(DeliveryTargetTask, waitingTask.ID, 10)
	if err != nil || len(wPending) != 2 || wPending[0].ID != dWaitInFlight.ID || wPending[1].ID != dWaitPending.ID || wPending[0].DispatchSeq != 0 {
		t.Fatalf("unexpected waitingTask pending deliveries: %+v err=%v", wPending, err)
	}
	// Verify pausedTask has 1 pending delivery.
	pPending, err := st.ListPendingDeliveries(DeliveryTargetTask, pausedTask.ID, 10)
	if err != nil || len(pPending) != 1 || pPending[0].DispatchSeq != 0 {
		t.Fatalf("unexpected pausedTask pending deliveries: %+v err=%v", pPending, err)
	}
	// Verify bot target has 1 pending delivery.
	bPending, err := st.ListPendingDeliveries(DeliveryTargetBot, "ops", 10)
	if err != nil || len(bPending) != 1 || bPending[0].DispatchSeq != 0 {
		t.Fatalf("unexpected bot pending deliveries: %+v err=%v", bPending, err)
	}
	// Verify terminal/orphan tasks have 0 pending deliveries.
	for _, tid := range []string{failedTask.ID, cancelledTask.ID, "tsk_missing"} {
		rem, err := st.ListPendingDeliveries(DeliveryTargetTask, tid, 10)
		if err != nil || len(rem) != 0 {
			t.Fatalf("expected 0 pending for terminal/orphan task %s, got %+v err=%v", tid, rem, err)
		}
	}
}
