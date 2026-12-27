package hub

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWakeOrDeliverFinishingHandoffNoLostWake(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var prompts []string
	var activeTurns atomic.Int32
	var maxConcurrent atomic.Int32

	th := &taskTestHarness{
		kind: "wakehandoff",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			cur := activeTurns.Add(1)
			defer activeTurns.Add(-1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			mu.Lock()
			prompts = append(prompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-handoff", Text: "ack:" + opts.Prompt}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	tk := tbVal(store.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "handoff-worker",
		Prompt:   "init",
		Status:   state.TaskStatusCompleted,
		Harness:  "wakehandoff",
		Delivery: state.TaskDeliverySilent,
	}))(t)

	// Simulate an active run that has just entered the finishing handoff window.
	finishingRun := &activeTaskRun{
		taskID:    tk.ID,
		botID:     tk.BotID,
		kind:      tk.Kind,
		done:      make(chan struct{}),
		finishing: true,
	}
	h.tasksMu.Lock()
	h.taskStateLocked(tk.ID).run = finishingRun
	h.tasksMu.Unlock()

	errCh := make(chan error, 3)
	go func() {
		_, _, err := h.SendToTaskWithReceipt(ctx, tk.ID, "from-send", TaskSendOptions{Mode: DeliveryModeQueue})
		errCh <- err
	}()
	go func() {
		_, err := h.store.EnqueueAgentDelivery(state.AgentDelivery{
			TargetKind:  state.DeliveryTargetTask,
			TargetID:    tk.ID,
			Source:      "manual-wake",
			Mode:        state.DeliveryModeQueue,
			PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "from-delivery-wake"}),
		})
		if err != nil {
			errCh <- err
			return
		}
		_, err = h.wakeTaskForDeliveries(ctx, tk.ID)
		errCh <- err
	}()

	// Release the finishing run handoff window.
	h.tasksMu.Lock()
	h.clearTaskRunLocked(tk.ID, finishingRun)
	h.tasksMu.Unlock()
	close(finishingRun.done)

	for i := 0; i < 2; i++ {
		select {
		case err := <-errCh:
			tbMustf(t, err, "concurrent wake caller %d failed: %v", i)
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for wake caller %d", i)
		}
	}

	doneTk := tbVal(h.WaitTask(ctx, tk.ID))(t)
	tbFailIf(t, doneTk.Status != state.TaskStatusCompleted, "expected completed status, got %q", doneTk.Status)
	tbFailIf(t, maxConcurrent.Load() != 1, "expected zero double-run (maxConcurrent=1), got %d", maxConcurrent.Load())

	mu.Lock()
	joined := strings.Join(prompts, "\n")
	mu.Unlock()
	tbFailIf(t, !strings.Contains(joined, "from-send") || !strings.Contains(joined, "from-delivery-wake"),
		"expected both deliveries to be processed without lost wakeup, got prompts=%q", joined)
}

func TestWakeOrDeliverClientMsgIDConcurrentDedup(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	th := &taskTestHarness{
		kind: "wakededup",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			calls.Add(1)
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-dedup", Text: "ok:" + opts.Prompt}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	tk := tbVal(store.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "dedup-worker",
		Prompt:   "init",
		Status:   state.TaskStatusCompleted,
		Harness:  "wakededup",
		Delivery: state.TaskDeliverySilent,
	}))(t)

	const concurrency = 8
	startCh := make(chan struct{})
	type result struct {
		rec SendReceipt
		err error
	}
	resCh := make(chan result, concurrency)
	for i := 0; i < concurrency; i++ {
		go func() {
			<-startCh
			_, rec, err := h.SendToTaskWithReceipt(ctx, tk.ID, "same-message", TaskSendOptions{
				Mode:        DeliveryModeQueue,
				ClientMsgID: "cmsg_concurrent_wake_1",
			})
			resCh <- result{rec: rec, err: err}
		}()
	}
	close(startCh)

	nonDedup, dedup := 0, 0
	for i := 0; i < concurrency; i++ {
		select {
		case r := <-resCh:
			tbMustf(t, r.err, "SendToTaskWithReceipt %d: %v", i)
			if r.rec.Deduplicated {
				dedup++
			} else {
				nonDedup++
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for concurrent SendToTaskWithReceipt %d", i)
		}
	}
	tbFailIf(t, nonDedup != 1 || dedup != concurrency-1, "expected 1 non-dedup and %d dedup receipts, got %d/%d", concurrency-1, nonDedup, dedup)

	doneTk := tbVal(h.WaitTask(ctx, tk.ID))(t)
	tbFailIf(t, doneTk.Status != state.TaskStatusCompleted, "expected completed task, got %q", doneTk.Status)
	tbFailIf(t, calls.Load() != 1, "expected harness called exactly once, got %d", calls.Load())

	h.tasksMu.Lock()
	st := h.getTaskStateLocked(tk.ID)
	leakedInFlight := st != nil && len(st.clientMsgInFlight) > 0
	h.tasksMu.Unlock()
	tbFailIf(t, leakedInFlight, "expected clientMsgInFlight to be cleaned up after completion")
}

func TestWakeOrDeliverOpConflictRejectVsWait(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "wakeop",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-op", Text: "done"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	tk := tbVal(store.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "op-worker",
		Prompt:   "init",
		Status:   state.TaskStatusCompleted,
		Harness:  "wakeop",
		Delivery: state.TaskDeliverySilent,
	}))(t)

	releaseOp, err := h.AcquireTaskOp(tk.ID, "rollback", false)
	tbMust(t, err)

	// SendToTask uses taskOpReject and must fail immediately.
	_, _, sendErr := h.SendToTaskWithReceipt(ctx, tk.ID, "blocked-send", TaskSendOptions{})
	tbFailIf(t, sendErr == nil || !strings.Contains(sendErr.Error(), "rollback is in progress"),
		"expected immediate op-conflict error from SendToTaskWithReceipt, got %v", sendErr)

	// wakeTaskForDeliveries uses taskOpWait and must wait until releaseOp is called.
	_, err = store.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind:  state.DeliveryTargetTask,
		TargetID:    tk.ID,
		Source:      "test-op-wait",
		Mode:        state.DeliveryModeQueue,
		PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "after-op"}),
	})
	tbMust(t, err)

	wakeDone := make(chan error, 1)
	go func() {
		_, wErr := h.wakeTaskForDeliveries(ctx, tk.ID)
		wakeDone <- wErr
	}()

	select {
	case wErr := <-wakeDone:
		t.Fatalf("wakeTaskForDeliveries should wait while op is active, returned early: %v", wErr)
	case <-time.After(80 * time.Millisecond):
	}

	releaseOp()

	select {
	case wErr := <-wakeDone:
		tbMustf(t, wErr, "wakeTaskForDeliveries after op release: %v")
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for wakeTaskForDeliveries after op release")
	}

	doneTk := tbVal(h.WaitTask(ctx, tk.ID))(t)
	tbFailIf(t, doneTk.Status != state.TaskStatusCompleted, "expected completed task after op release, got %q", doneTk.Status)
}

func TestWakeOrDeliverClearsQueueHeldAllPaths(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "wakeheld",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-held", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	// 1. SendToTaskWithReceipt clears queueHeld.
	tk1 := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "held-send", Prompt: "init",
		Status: state.TaskStatusCompleted, Harness: "wakeheld", Delivery: state.TaskDeliverySilent,
	}))(t)
	h.setTaskQueueHeld(tk1.ID, true)
	tbFailIf(t, !h.isTaskQueueHeld(tk1.ID), "expected queueHeld=true before SendToTask")
	_, _, err := h.SendToTaskWithReceipt(ctx, tk1.ID, "resume", TaskSendOptions{})
	tbMust(t, err)
	tbFailIf(t, h.isTaskQueueHeld(tk1.ID), "expected SendToTaskWithReceipt to clear queueHeld")
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk1.ID)))

	// 2. wakeTaskForDeliveries clears queueHeld.
	tk2 := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "held-delivery", Prompt: "init",
		Status: state.TaskStatusCompleted, Harness: "wakeheld", Delivery: state.TaskDeliverySilent,
	}))(t)
	_, err = store.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind:  state.DeliveryTargetTask,
		TargetID:    tk2.ID,
		Source:      "test-held",
		Mode:        state.DeliveryModeQueue,
		PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "wake-held"}),
	})
	tbMust(t, err)
	h.setTaskQueueHeld(tk2.ID, true)
	_, err = h.wakeTaskForDeliveries(ctx, tk2.ID)
	tbMust(t, err)
	tbFailIf(t, h.isTaskQueueHeld(tk2.ID), "expected wakeTaskForDeliveries to clear queueHeld")
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk2.ID)))

	// 3. enqueueRippleTaskDeliveryAndWake clears queueHeld.
	rip := tbVal(store.CreateRipple(state.Ripple{
		Title: "held-ripple", Goal: "test", Status: state.RippleStatusActive, BotID: "ops",
	}))(t)
	tk3 := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "held-ripple-member", Prompt: "init",
		Status: state.TaskStatusWaiting, Harness: "wakeheld", RippleID: rip.ID, Alias: "w1", Delivery: state.TaskDeliverySilent,
	}))(t)
	post := tbVal(store.AppendRipplePost(state.RipplePost{
		RippleID: rip.ID, AuthorKind: state.RippleAuthorCoordinator, AuthorID: "ops", AuthorAlias: "coordinator",
		Body: "@w1 wake up", Mentions: []string{"w1"},
	}))(t)
	h.setTaskQueueHeld(tk3.ID, true)
	tbMust(t, h.enqueueRippleTaskDeliveryAndWake(ctx, tk3.ID, rip.ID, post.Seq))
	tbFailIf(t, h.isTaskQueueHeld(tk3.ID), "expected enqueueRippleTaskDeliveryAndWake to clear queueHeld")
	waitForHubCondition(t, 3*time.Second, func() bool {
		h.tasksMu.Lock()
		active := h.activeTaskRunLocked(tk3.ID) != nil
		h.tasksMu.Unlock()
		return !active
	}, "ripple worker run to settle")
}

func TestRunBotTaskFenceExitCancelledAndPostLoopDispatchSeq(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "fenceunit"}
	h, store := newTaskTestHub(t, th, nil)

	// Part A: Post-loop DispatchSeq fence catches drift before terminal commit.
	tkA := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "postloop-fence", Prompt: "init",
		Status: state.TaskStatusRunning, Harness: "fenceunit", Delivery: state.TaskDeliverySilent,
	}))(t)
	seq1 := tbVal(store.BumpBotTaskDispatchSeq(tkA.ID))(t)
	seq2 := tbVal(store.BumpBotTaskDispatchSeq(tkA.ID))(t)
	tbFailIf(t, seq1 != 1 || seq2 != 2, "unexpected dispatch seqs: %d %d", seq1, seq2)

	staleRun := &activeTaskRun{taskID: tkA.ID, botID: tkA.BotID, done: make(chan struct{})}
	staleTask := tkA
	staleTask.DispatchSeq = seq1
	fence := &taskTurnFence{h: h, run: staleRun, task: &staleTask, dispatchSeq: seq1}
	chk := fence.checkCancelOrFenced(nil, false, "before terminal commit")
	tbFailIf(t, !chk.fenced, "expected checkCancelOrFenced to detect DispatchSeq drift (1 vs 2)")
	tbFailIf(t, !staleRun.isFinishing(), "expected fenced run to be marked finishing")

	// Part B: exitCancelled on alreadyCancelled path cleans up secrets and dead-letters deliveries.
	tkB := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "exit-cancelled", Prompt: "init",
		Status: state.TaskStatusCancelled, Harness: "fenceunit", Delivery: state.TaskDeliverySilent,
	}))(t)
	_, err := store.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind: state.DeliveryTargetTask, TargetID: tkB.ID, Source: "test", PayloadJSON: "{}",
	})
	tbMust(t, err)

	// Seed a pending secret tied to tkB so we can verify CancelSecretsByTask runs in exitCancelled.
	secCh := make(chan SecretRequestResult, 1)
	h.secretsMu.Lock()
	h.secrets["sec_exit_cancel"] = &pendingSecretEntry{
		item:    PendingSecretRequest{ID: "sec_exit_cancel", BotID: "ops", TaskID: tkB.ID},
		waiters: []chan SecretRequestResult{secCh},
	}
	if h.taskSecrets[tkB.ID] == nil {
		h.taskSecrets[tkB.ID] = make(map[string]struct{})
	}
	h.taskSecrets[tkB.ID]["sec_exit_cancel"] = struct{}{}
	h.secretTasks["sec_exit_cancel"] = tkB.ID
	h.secretsMu.Unlock()

	var finishedCalled atomic.Bool
	runB := &activeTaskRun{
		taskID: tkB.ID,
		botID:  tkB.BotID,
		done:   make(chan struct{}),
		req:    TaskSpawnRequest{OnFinished: func(_ state.BotTask) { finishedCalled.Store(true) }},
	}
	fenceB := &taskTurnFence{h: h, run: runB, task: &tkB, dispatchSeq: tkB.DispatchSeq}
	chkB := fenceB.checkCancelOrFenced(nil, false, "unit alreadyCancelled")
	tbFailIf(t, !chkB.cancelled || !chkB.alreadyCancelled, "expected alreadyCancelled check result, got %+v", chkB)
	fenceB.exitCancelled(chkB, taskCancelExitOpts{})

	tbFailIf(t, !finishedCalled.Load(), "expected exitCancelled to invoke OnFinished")
	select {
	case res := <-secCh:
		tbFailIf(t, res.Status != "cancelled", "expected pending secret to be cancelled by exitCancelled, got %+v", res)
	case <-time.After(2 * time.Second):
		t.Fatal("expected pending secret to be cancelled by exitCancelled")
	}
	pending := tbVal(store.ListPendingDeliveries(state.DeliveryTargetTask, tkB.ID, 10))(t)
	tbFailIf(t, len(pending) != 0, "expected pending deliveries to be dead-lettered, got %d", len(pending))
}

func TestTaskRuntimeStateGCNoLeak(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "stategc"}
	h, _ := newTaskTestHub(t, th, nil)

	const id = "tsk_gc_check"
	h.setTaskQueueHeld(id, true)
	h.setTaskQueueHeld(id, false)

	releaseOp, err := h.AcquireTaskOp(id, "merge", false)
	tbMust(t, err)
	releaseOp()

	releaseFlight, err := h.acquireTaskClientMsgFlight(context.Background(), id, "cmsg_1")
	tbMust(t, err)
	releaseFlight()

	h.tasksMu.Lock()
	h.setTaskFrozenSysPromptLocked(id, frozenTaskSysPrompt{harness: "stategc", sysPromptAppend: "p"})
	tbFailIf(t, h.frozenSysPromptCount != 1, "expected frozenSysPromptCount=1, got %d", h.frozenSysPromptCount)
	h.deleteTaskFrozenSysPromptLocked(id)
	tbFailIf(t, h.frozenSysPromptCount != 0, "expected frozenSysPromptCount=0, got %d", h.frozenSysPromptCount)
	_, stillPresent := h.tasks[id]
	h.tasksMu.Unlock()
	tbFailIf(t, stillPresent, "expected empty taskRuntimeState entry for %s to be garbage collected", fmt.Sprintf("%q", id))
}

func TestRunBotTaskCommitFencedRunningRejectsCancelled(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "fencerun"}
	h, store := newTaskTestHub(t, th, nil)

	// Simulate cancelTask landing in the window after BumpBotTaskDispatchSeq and before commitFenced("running"):
	// cancelTask writes TaskStatusCancelled without incrementing dispatchSeq.
	tk := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "cancel-before-running", Prompt: "init",
		Status: state.TaskStatusQueued, Harness: "fencerun", Delivery: state.TaskDeliverySilent,
	}))(t)
	seq := tbVal(store.BumpBotTaskDispatchSeq(tk.ID))(t)
	tk.DispatchSeq = seq

	cancelledCopy := tk
	cancelledCopy.Status = state.TaskStatusCancelled
	cancelledCopy.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	tbMust(t, store.UpdateBotTask(cancelledCopy))

	run := &activeTaskRun{taskID: tk.ID, botID: tk.BotID, done: make(chan struct{})}
	fence := &taskTurnFence{h: h, run: run, task: &tk, dispatchSeq: seq}

	cancelledInMutate := false
	committed, alreadyCancelled, curLatest := fence.commitFenced("running", false, false, func(cur state.BotTask, hasCur bool) bool {
		if (hasCur && cur.Status == state.TaskStatusCancelled) || run.isCancelled() {
			cancelledInMutate = true
			return false
		}
		tk.Status = state.TaskStatusRunning
		return true
	})
	tbFailIf(t, committed, "expected commitFenced(\"running\") to reject cancelled task")
	tbFailIf(t, !cancelledInMutate || !alreadyCancelled, "expected cancelledInMutate=true alreadyCancelled=true, got %v %v", cancelledInMutate, alreadyCancelled)

	fence.exitCancelled(taskFenceCheckResult{
		cancelled:        true,
		alreadyCancelled: alreadyCancelled,
		latest:           curLatest,
		hasLatest:        curLatest.ID != "",
	}, taskCancelExitOpts{})

	after, ok, err := store.GetBotTask(tk.ID)
	tbMust(t, err)
	tbFailIf(t, !ok || after.Status != state.TaskStatusCancelled, "expected task to remain cancelled, got ok=%v status=%s", ok, after.Status)
}

func TestCancelTaskMarksReservedTerminalRunAndPreventsQueuedOverwrite(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "cancelrace",
		fn: func(ctx context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(15 * time.Millisecond):
				return &harness.TurnResult{Text: "done"}, nil
			}
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	// Part A: Direct window check — task is terminal (Completed) in DB, run slot reserved in h.tasks.
	tk := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "terminal-reserved-cancel", Prompt: "init",
		Status: state.TaskStatusCompleted, Harness: "cancelrace", Delivery: state.TaskDeliverySilent,
	}))(t)
	h.tasksMu.Lock()
	run := h.registerTaskRunLocked(tk, 0, buildWakeTaskSpawnRequest(tk, "follow-up"))
	h.tasksMu.Unlock()

	cancelled, err := h.CancelTask(tk.ID)
	tbMust(t, err)
	tbFailIf(t, cancelled.Status != state.TaskStatusCancelled, "expected CancelTask to cancel terminal task with reserved run, got %s", cancelled.Status)
	tbFailIf(t, !run.isCancelled(), "expected reserved run to be marked cancelled")

	// Conditional SQL update must refuse to overwrite cancelled back to queued.
	tk.Status = state.TaskStatusQueued
	updated, err := store.UpdateBotTaskIfNotCancelled(tk)
	tbMust(t, err)
	tbFailIf(t, updated, "expected UpdateBotTaskIfNotCancelled to refuse overwriting cancelled task")

	h.tasksMu.Lock()
	h.clearTaskRunLocked(tk.ID, run)
	h.tasksMu.Unlock()
	close(run.done)

	// Part B: Concurrent race between waking a Completed task, CancelTask, and lock-free reads of run.req.ManagedDelivery.
	for i := 0; i < 20; i++ {
		item := tbVal(store.CreateBotTask(state.BotTask{
			BotID: "ops", Kind: state.TaskKindWorker, Title: fmt.Sprintf("wake-cancel-race-%d", i), Prompt: "init",
			Status: state.TaskStatusCompleted, Harness: "cancelrace", Delivery: state.TaskDeliverySilent,
		}))(t)
		startCh := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			<-startCh
			_, _, _ = h.SendToTaskWithReceipt(ctx, item.ID, "wake-msg", TaskSendOptions{})
		}()
		go func() {
			defer wg.Done()
			<-startCh
			_, _ = h.CancelTask(item.ID)
		}()
		go func() {
			defer wg.Done()
			<-startCh
			// Mirrors lock-free reads of run.req.ManagedDelivery in takeover_async.go / tasks.go.
			for j := 0; j < 20; j++ {
				h.tasksMu.Lock()
				r := h.activeTaskRunLocked(item.ID)
				h.tasksMu.Unlock()
				if r != nil {
					_ = r.req.ManagedDelivery
				}
			}
		}()
		close(startCh)
		wg.Wait()

		waitForHubCondition(t, 3*time.Second, func() bool {
			h.tasksMu.Lock()
			active := h.activeTaskRunLocked(item.ID) != nil
			h.tasksMu.Unlock()
			return !active
		}, "wake/cancel race task to settle")

		finalTask, ok, gErr := store.GetBotTask(item.ID)
		tbMust(t, gErr)
		tbFailIf(t, !ok, "expected task %s to exist", item.ID)
		if finalTask.Status == state.TaskStatusCancelled {
			pending := tbVal(store.ListPendingDeliveries(state.DeliveryTargetTask, item.ID, 10))(t)
			tbFailIf(t, len(pending) != 0, "expected 0 pending deliveries on cancelled task %s, got %d", item.ID, len(pending))
		}
	}
}

func TestWakeOrDeliverTaskNoZombieDeliveryOnCancelOrFinishedDesktop(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "zombiefree"}
	h, store := newTaskTestHub(t, th, nil)

	// Part A: Running desktop task finishes while a follow-up is enqueuing -> must roll back its delivery.
	desktopTask := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindDesktop, Title: "desktop-zombie", Prompt: "init",
		Status: state.TaskStatusCompleted, Harness: "zombiefree", Delivery: state.TaskDeliverySilent,
	}))(t)
	h.tasksMu.Lock()
	dRun := h.registerTaskRunLocked(desktopTask, 0, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop})
	h.tasksMu.Unlock()

	// Use wakeOrDeliverTask's enqueueRunning->!stillRunning->idle path by marking dRun finishing right after enqueue.
	var enqueuedID int64
	_, _, err := h.wakeOrDeliverTask(context.Background(), desktopTask.ID, taskWakeSpec{
		opPolicy:            taskOpReject,
		allowDesktopRunning: true,
		cancelledRunningErr: "cancelled",
		cancelledIdleErr:    "cancelled",
		enqueueRunning: func(targetID string) (SendReceipt, bool, error) {
			d, enqErr := store.EnqueueAgentDelivery(state.AgentDelivery{
				TargetKind:  state.DeliveryTargetTask,
				TargetID:    targetID,
				Source:      "followup",
				Mode:        state.DeliveryModeQueue,
				PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "late desktop msg"}),
			})
			if enqErr != nil {
				return SendReceipt{}, false, enqErr
			}
			enqueuedID = d.ID
			// Simulate desktop run finishing before enqueue-then-recheck.
			_ = dRun.markFinishing()
			h.tasksMu.Lock()
			h.clearTaskRunLocked(desktopTask.ID, dRun)
			h.tasksMu.Unlock()
			close(dRun.done)
			return SendReceipt{AppliedMode: AppliedDeliveryQueued, QueueItemID: d.ID}, true, nil
		},
		rollbackEnqueued: func() {
			if enqueuedID > 0 {
				_, _, _ = store.DeletePendingDelivery(state.DeliveryTargetTask, desktopTask.ID, enqueuedID)
				enqueuedID = 0
			}
		},
	})
	tbFailIf(t, err == nil, "expected finished desktop task wake to return error")
	pendingDesktop := tbVal(store.ListPendingDeliveries(state.DeliveryTargetTask, desktopTask.ID, 10))(t)
	tbFailIf(t, len(pendingDesktop) != 0, "expected 0 zombie pending deliveries on finished desktop task, got %d", len(pendingDesktop))

	// Part B: Running worker task is cancelled during enqueueRunning -> must clean up zombie delivery.
	workerTask := tbVal(store.CreateBotTask(state.BotTask{
		BotID: "ops", Kind: state.TaskKindWorker, Title: "worker-cancel-zombie", Prompt: "init",
		Status: state.TaskStatusRunning, Harness: "zombiefree", Delivery: state.TaskDeliverySilent,
	}))(t)
	h.tasksMu.Lock()
	wRun := h.registerTaskRunLocked(workerTask, 0, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker})
	h.tasksMu.Unlock()

	var workerEnqID int64
	_, _, err = h.wakeOrDeliverTask(context.Background(), workerTask.ID, taskWakeSpec{
		opPolicy:            taskOpReject,
		cancelledRunningErr: "cannot send message to cancelled task",
		cancelledIdleErr:    "cannot send message to cancelled task",
		enqueueRunning: func(targetID string) (SendReceipt, bool, error) {
			// CancelTask runs BEFORE our EnqueueAgentDelivery so its MarkDeliveriesDead misses our row.
			_, cErr := h.CancelTask(targetID)
			if cErr != nil {
				return SendReceipt{}, false, cErr
			}
			d, enqErr := store.EnqueueAgentDelivery(state.AgentDelivery{
				TargetKind:  state.DeliveryTargetTask,
				TargetID:    targetID,
				Source:      "followup",
				Mode:        state.DeliveryModeQueue,
				PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "post-cancel zombie"}),
			})
			if enqErr != nil {
				return SendReceipt{}, false, enqErr
			}
			workerEnqID = d.ID
			return SendReceipt{AppliedMode: AppliedDeliveryQueued, QueueItemID: d.ID}, true, nil
		},
		rollbackEnqueued: func() {
			if workerEnqID > 0 {
				_, _, _ = store.DeletePendingDelivery(state.DeliveryTargetTask, workerTask.ID, workerEnqID)
				workerEnqID = 0
			}
		},
	})
	tbFailIf(t, err == nil, "expected cancelled worker wake to return error")
	h.tasksMu.Lock()
	h.clearTaskRunLocked(workerTask.ID, wRun)
	h.tasksMu.Unlock()
	close(wRun.done)
	pendingWorker := tbVal(store.ListPendingDeliveries(state.DeliveryTargetTask, workerTask.ID, 10))(t)
	tbFailIf(t, len(pendingWorker) != 0, "expected 0 zombie pending deliveries on cancelled worker task, got %d", len(pendingWorker))
}
