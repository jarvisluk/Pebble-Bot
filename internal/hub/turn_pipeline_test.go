package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutoCompactBackfillsDividerAfterHubRestart(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "pebble.db")
	wsDir := filepath.Join(tmpDir, "ws")
	sharedDir := filepath.Join(tmpDir, "shared")
	botCfg := config.BotConfig{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro", Workspace: wsDir}
	sc := &config.SessionContextConfig{ContextWindowTokens: 300000, AutoCompactThresholdPct: 75}

	// Phase 1: Hub #1 runs turn 1 + silent auto_compact returning zero usage (pending divider).
	store1, err := state.NewStore(dbPath)
	tbMust(t, err)
	th1 := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{provider: "antigravity", model: "gemini-3-pro", text: "turn 1", usage: harness.Usage{ContextUsedTokens: 240000, ContextWindowTokens: 1000000}},
			{provider: "antigravity", model: "gemini-3-pro", text: "compacted", usage: harness.Usage{}},
		},
	}
	reg1 := harness.NewRegistry()
	reg1.Register(th1)
	cfg1 := &config.HubConfig{ProjectRoot: tmpDir, SharedDir: sharedDir, SessionContext: sc, Bots: []config.BotConfig{botCfg}}
	h1 := New(cfg1, store1, nil, reg1)

	tbMust(t, tbDrop1(h1.HandleInput(context.Background(), "coder", "hello before restart", SendOptions{Source: "web"})))
	waitForCondition(t, 3*time.Second, func() bool {
		if len(th1.getCalls()) < 2 {
			return false
		}
		sts, _ := h1.Status("coder")
		return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
	}, "auto_compact completion before restart")

	msgsBefore, err := h1.Messages("coder", 20)
	tbMust(t, err)
	var pendingDivID string
	for _, m := range msgsBefore {
		if m.Role == "context_rotation" && m.Rotation != nil && m.Rotation.Reason == "auto_compact" {
			tbFailIf(t, m.Rotation.PrevContextTokens != 240000 || m.Rotation.ActualFirstTurnContextTokens != 0 || m.Rotation.CompletedAt != "",
				"expected pending auto_compact divider before restart, got %+v", m.Rotation)
			pendingDivID = m.ID
		}
	}
	tbFailNowIf(t, pendingDivID == "", "missing pending auto_compact divider before restart")

	// Shut down Hub #1 and close SQLite store completely (wipes all in-memory lane state).
	h1.Close()
	tbMust(t, store1.Close())

	// Phase 2: Reopen SQLite store and start fresh Hub #2.
	store2, err := state.NewStore(dbPath)
	tbMust(t, err)
	defer store2.Close()

	th2 := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{provider: "antigravity", model: "gemini-3-pro", text: "turn 2 after restart", usage: harness.Usage{ContextUsedTokens: 52000, ContextWindowTokens: 1000000}},
		},
	}
	reg2 := harness.NewRegistry()
	reg2.Register(th2)
	cfg2 := &config.HubConfig{ProjectRoot: tmpDir, SharedDir: sharedDir, SessionContext: sc, Bots: []config.BotConfig{botCfg}}
	h2 := New(cfg2, store2, nil, reg2)
	defer h2.Close()

	subID, evCh := h2.Subscribe()
	var updatedMu sync.Mutex
	var updatedDiv *state.ChatMessage
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		for ev := range evCh {
			if ev.Type == "message_updated" {
				if msg, ok := ev.Payload.(state.ChatMessage); ok && msg.ID == pendingDivID {
					msgCopy := msg
					updatedMu.Lock()
					updatedDiv = &msgCopy
					updatedMu.Unlock()
				}
			}
		}
	}()

	tbMust(t, tbDrop1(h2.HandleInput(context.Background(), "coder", "follow up after restart", SendOptions{Source: "web"})))
	waitForCondition(t, 3*time.Second, func() bool {
		updatedMu.Lock()
		defer updatedMu.Unlock()
		return updatedDiv != nil
	}, "message_updated SSE for backfilled auto_compact divider after restart")

	h2.Unsubscribe(subID)
	<-watchDone

	updatedMu.Lock()
	gotSSE := updatedDiv
	updatedMu.Unlock()
	tbFailIf(t, gotSSE == nil || gotSSE.Rotation == nil || gotSSE.Rotation.ActualFirstTurnContextTokens != 52000 || gotSSE.Rotation.SavedTokens != 188000 || gotSSE.Rotation.CompletedAt == "",
		"unexpected SSE backfilled auto_compact divider after restart: %+v", gotSSE)

	// Verify persisted messages, context_rotations, and harness binding all backfilled.
	msgsAfter, err := h2.Messages("coder", 20)
	tbMust(t, err)
	foundPersisted := false
	for _, m := range msgsAfter {
		if m.ID == pendingDivID {
			tbFailIf(t, m.Rotation == nil || m.Rotation.ActualFirstTurnContextTokens != 52000 || m.Rotation.SavedTokens != 188000 || m.Rotation.CompletedAt == "",
				"unexpected persisted auto_compact divider after restart: %+v", m.Rotation)
			foundPersisted = true
		}
	}
	tbFailIf(t, !foundPersisted, "missing persisted auto_compact divider after restart")

	stats := tbVal(store2.GetContextStats("coder", 30, 10))(t)
	tbFailIf(t, len(stats.RecentRotations) != 1 || stats.RecentRotations[0].ActualFirstTurnContextTokens != 52000 || stats.RecentRotations[0].SavedTokens != 188000 || stats.RecentRotations[0].CompletedAt == "",
		"unexpected context_rotations stats after restart backfill: %+v", stats.RecentRotations)

	activeSess, ok := store2.Get("coder")
	tbFailNowIf(t, !ok, "expected active session after restart")
	binding, hasBinding, bErr := store2.GetHarnessBinding(state.HarnessBindingOwnerSession, activeSess.ID, "agy")
	tbMust(t, bErr)
	tbFailIf(t, !hasBinding || binding.LastCompactAfterTokens != 52000, "expected harness binding LastCompactAfterTokens=52000 after restart backfill, got %+v", binding)
}

func TestPebbleCompactMidFlightResetSkipsSideEffects(t *testing.T) {
	t.Parallel()

	compactStarted := make(chan struct{})
	releaseCompact := make(chan struct{})
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 1 done",
				usage:    harness.Usage{ContextUsedTokens: 165000, ContextWindowTokens: 200000},
			},
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "<pebble_compact_summary>{\"topic\":\"Late summary\",\"goal\":\"Should be discarded\",\"summary\":\"Mid-flight reset happened\"}</pebble_compact_summary>",
				usage:    harness.Usage{ContextUsedTokens: 15000, ContextWindowTokens: 200000},
				onRun: func(harness.RunOptions) {
					close(compactStarted)
					<-releaseCompact
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		CompactionMode:          config.CompactionModePebbleRollover,
		ContextWindowTokens:     200000,
		AutoCompactThresholdPct: 75,
		MinCompactGrowthTokens:  50000,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, sc)
	defer h.Close()

	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "start work", SendOptions{Source: "web"})))
	select {
	case <-compactStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pebble_compact turn to start")
	}

	// Simulate mid-flight session reset while pebble_compact is running.
	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()
	lane.sessionGen.Add(1)
	tbMust(t, tbDrop2(h.store.Reset("coder")))
	close(releaseCompact)

	waitForCondition(t, 3*time.Second, func() bool {
		sts, _ := h.Status("coder")
		return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
	}, "mid-flight reset pebble_compact exit")

	msgs, err := h.Messages("coder", 50)
	tbMust(t, err)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "context_rotation", "mid-flight reset pebble_compact must not emit divider: %+v", m)
	}
	stats := tbVal(h.store.GetContextStats("coder", 30, 10))(t)
	tbFailIf(t, len(stats.RecentRotations) != 0, "mid-flight reset pebble_compact must not insert context_rotations: %+v", stats.RecentRotations)
	blocks, err := h.store.ListCompactionBlocks("coder", false, 50)
	tbMust(t, err)
	tbFailIf(t, len(blocks) != 0, "mid-flight reset pebble_compact must not persist compaction blocks: %+v", blocks)
}

type lockAssertTimer struct {
	state   *laneCompactState
	stopped atomic.Bool
	lockHit atomic.Bool
}

func (lt *lockAssertTimer) Stop() bool {
	// laneCompactState.mu MUST NOT be held when timer.Stop() is called.
	if lt.state.mu.TryLock() {
		lt.state.mu.Unlock()
	} else {
		// Another goroutine may legitimately hold mu concurrently; wait briefly via Lock/Unlock
		// which would deadlock immediately if the SAME goroutine held mu during Stop().
		lt.state.mu.Lock()
		lt.state.mu.Unlock()
	}
	return lt.stopped.CompareAndSwap(false, true)
}

func TestLaneCompactStateConcurrentTimerCancelAndFire(t *testing.T) {
	t.Parallel()

	var cs laneCompactState
	var gen atomic.Uint64
	gen.Store(1)

	const iterations = 150
	var wg sync.WaitGroup
	var doubleHandled atomic.Int64

	// Goroutine 1: repeatedly arm timers and race fire vs cancel.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			curGen := gen.Load()
			seq := cs.beginArmIdleTimer()
			lt := &lockAssertTimer{state: &cs}
			if cs.commitArmIdleTimer(seq, lt, "ses_race", &gen, curGen) {
				var claimed atomic.Int32
				var inner sync.WaitGroup
				inner.Add(2)
				go func(s uint64) {
					defer inner.Done()
					if cs.claimIdleTimerFire(s) {
						if claimed.Add(1) > 1 {
							doubleHandled.Add(1)
						}
					}
				}(seq)
				go func() {
					defer inner.Done()
					if _, cancelled := cs.cancelIdleTimer(); cancelled {
						// cancelIdleTimer may cancel this timer or a subsequent one,
						// but must never deadlock on lt.Stop() and never allow claim(seq) afterward.
					}
				}()
				inner.Wait()
				if cs.claimIdleTimerFire(seq) {
					doubleHandled.Add(1)
				}
			}
		}
	}()

	// Goroutine 2: concurrent cancellations & generation bumps.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			if i%7 == 0 {
				gen.Add(1)
			}
			_, _ = cs.cancelIdleTimer()
		}
	}()

	// Goroutine 3: concurrent rotation and compact outcome updates on the same leaf lock.
	wg.Add(1)
	go func() {
		defer wg.Done()
		now := time.Now().UTC()
		for i := 0; i < iterations; i++ {
			cs.setPendingRotate("handoff", "compacted", 100000)
			_, _, _, _ = cs.takePendingRotate()
			cs.setOnColdHandoff("cold-note")
			_ = cs.takeOnColdHandoff()
			cs.recordFailure("ses_race", "agy", i, now)
			_ = cs.isCooldownBlocked("ses_race", "agy", i+1, 120000, now)
			cs.recordSuccess("ses_race", "agy", i, now, 30000, i%5 == 0)
			_ = cs.isLowGainBlocked("ses_race", "agy")
			_ = cs.lastAfterTokensFor("ses_race", "agy")
			_ = cs.updateCompactBackfill("ses_race", "agy", 28000, false)
		}
	}()

	wg.Wait()
	tbFailIf(t, doubleHandled.Load() != 0, "expected zero double-claimed idle timer fires, got %d", doubleHandled.Load())
}

func TestRunLanePersistsBeforeRemovingFromPendingJobs(t *testing.T) {
	t.Parallel()

	turn1Started := make(chan struct{})
	releaseTurn1 := make(chan struct{})
	turn2Started := make(chan struct{})
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{
				text: "reply 1",
				onRun: func(harness.RunOptions) {
					close(turn1Started)
					<-releaseTurn1
				},
			},
			{
				text: "reply 2",
				onRun: func(harness.RunOptions) {
					close(turn2Started)
				},
			},
		},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, nil)
	defer h.Close()

	// Start turn 1 asynchronously and wait until it is running.
	turn1Done := make(chan error, 1)
	go func() {
		_, err := h.HandleInput(context.Background(), "coder", "first prompt", SendOptions{Source: "web"})
		turn1Done <- err
	}()
	select {
	case <-turn1Started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 to start")
	}

	// Enqueue turn 2 while turn 1 is busy so it enters pendingJobs with msgPersisted=false.
	const secondText = "second queued prompt"
	const secondClientID = "cmsg-no-vanish-window"
	receipt, err := h.SendAsyncWithReceipt("coder", secondText, SendOptions{
		Source:       "web",
		DeliveryMode: DeliveryModeQueue,
		ClientMsgID:  secondClientID,
	})
	tbMust(t, err)
	tbFailIf(t, receipt.AppliedMode != AppliedDeliveryQueued, "expected queued delivery, got %+v", receipt)

	// Verify SSE ordering: durable user "message" MUST arrive before "bot_status" drops it from QueuedItems.
	subID, evCh := h.Subscribe()
	type sseOrderResult struct {
		sawDurableMsg      bool
		droppedBeforeMsg   bool
		sawQueuedAfterDrop bool
	}
	sseResCh := make(chan sseOrderResult, 1)
	go func() {
		var r sseOrderResult
		for ev := range evCh {
			switch ev.Type {
			case "message":
				if msg, ok := ev.Payload.(state.ChatMessage); ok && msg.Role == "user" && msg.ClientMsgID == secondClientID {
					r.sawDurableMsg = true
				}
			case "bot_status":
				if st, ok := ev.Payload.(BotStatus); ok && st.ID == "coder" {
					inQueued := false
					for _, qi := range st.QueuedItems {
						if qi.ClientMsgID == secondClientID {
							inQueued = true
							break
						}
					}
					if !inQueued && !r.sawDurableMsg {
						r.droppedBeforeMsg = true
					}
					if !inQueued && r.sawDurableMsg {
						r.sawQueuedAfterDrop = true
					}
				}
			}
		}
		sseResCh <- r
	}()

	// Concurrent snapshot observer: check Status().QueuedItems FIRST, then Messages().
	// Because runLane persists the user message BEFORE removing qJob from pendingJobs,
	// if QueuedItems no longer contains secondClientID, Messages() MUST ALREADY contain it.
	stopObserver := make(chan struct{})
	var vanished atomic.Bool
	var observerDone sync.WaitGroup
	observerDone.Add(1)
	go func() {
		defer observerDone.Done()
		for {
			select {
			case <-stopObserver:
				return
			default:
			}
			sts, sErr := h.Status("coder")
			if sErr != nil || len(sts) != 1 {
				continue
			}
			inQueued := false
			for _, qi := range sts[0].QueuedItems {
				if qi.ClientMsgID == secondClientID {
					inQueued = true
					break
				}
			}
			if inQueued {
				continue
			}
			msgs, mErr := h.Messages("coder", 50)
			if mErr != nil {
				continue
			}
			inMessages := false
			for _, m := range msgs {
				if m.Role == "user" && m.ClientMsgID == secondClientID {
					inMessages = true
					break
				}
			}
			if !inMessages {
				vanished.Store(true)
				return
			}
		}
	}()

	// Release turn 1 so runLane transitions turn 2 from queued -> durable -> executing.
	close(releaseTurn1)
	tbMust(t, <-turn1Done)
	select {
	case <-turn2Started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 2 to start")
	}
	waitForCondition(t, 3*time.Second, func() bool {
		sts, _ := h.Status("coder")
		return len(sts) == 1 && !sts[0].Busy && sts[0].Queued == 0
	}, "turn 2 completion")

	close(stopObserver)
	observerDone.Wait()
	h.Unsubscribe(subID)
	sseRes := <-sseResCh

	tbFailIf(t, vanished.Load(), "queued message vanished between QueuedItems removal and durable Messages persistence")
	tbFailIf(t, !sseRes.sawDurableMsg, "expected durable user message SSE event for queued turn")
	tbFailIf(t, sseRes.droppedBeforeMsg, "bot_status dropped queued item BEFORE durable user message SSE event was emitted")
}

func TestRunLaneDequeuingInterruptAndDeleteNeverStickQueueHeld(t *testing.T) {
	t.Parallel()

	t.Run("interrupt_during_dequeuing_only_item_does_not_hold_queue", func(t *testing.T) {
		t.Parallel()
		th := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{text: "after interrupt ok"},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, nil)
		defer h.Close()

		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()

		// Simulate q1 currently in the runLane dequeuing window (dequeuing=true, still in pendingJobs).
		q1 := &queuedBotJob{
			id:        -100,
			priority:  state.DeliveryPriorityUser,
			mode:      state.DeliveryModeQueue,
			dequeuing: true,
			job:       turnJob{prompt: "in-flight persist", opts: SendOptions{Source: "web"}},
		}
		lane.queueMu.Lock()
		lane.pendingJobs = []*queuedBotJob{q1}
		lane.queued.Store(1)
		lane.queueMu.Unlock()

		// Interrupt while ONLY a dequeuing item is in pendingJobs must NOT set queueHeld=true.
		_, err := h.Interrupt("coder")
		tbMust(t, err)
		tbFailIf(t, lane.queueHeld.Load(), "Interrupt must not set queueHeld when only dequeuing items exist")

		// Even if queueHeld were externally set, removeQueuedLocked must clear it when no waiting items remain.
		lane.queueHeld.Store(true)
		lane.queueMu.Lock()
		q1.dequeuing = false
		removed := lane.removeQueuedLocked(q1)
		lane.queueMu.Unlock()
		tbFailIf(t, !removed, "expected removeQueuedLocked to remove q1")
		tbFailIf(t, lane.queueHeld.Load(), "removeQueuedLocked must clear queueHeld when no waiting items remain")

		// Follow-up user turn must execute immediately without getting stuck behind queueHeld.
		res, err := h.HandleInput(context.Background(), "coder", "next turn", SendOptions{Source: "web"})
		tbMust(t, err)
		tbFailIf(t, res == nil || res.Text != "after interrupt ok", "unexpected follow-up result: %+v", res)
	})

	t.Run("interrupt_then_delete_waiting_item_while_dequeuing_clears_queue_held", func(t *testing.T) {
		t.Parallel()
		th := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{text: "post delete ok"},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, nil)
		defer h.Close()

		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()

		// Simulate pendingJobs = [q1(dequeuing), q2(waiting)].
		q1 := &queuedBotJob{
			id:        -201,
			priority:  state.DeliveryPriorityUser,
			mode:      state.DeliveryModeQueue,
			dequeuing: true,
			job:       turnJob{prompt: "q1 dequeuing", opts: SendOptions{Source: "web"}},
		}
		q2 := &queuedBotJob{
			id:       -202,
			priority: state.DeliveryPriorityUser,
			mode:     state.DeliveryModeQueue,
			job:      turnJob{prompt: "q2 waiting", opts: SendOptions{Source: "web"}},
		}
		lane.queueMu.Lock()
		lane.pendingJobs = []*queuedBotJob{q1, q2}
		lane.queued.Store(2)
		lane.queueMu.Unlock()

		// Interrupt while q2 is waiting MUST hold the queue.
		_, err := h.Interrupt("coder")
		tbMust(t, err)
		tbFailIf(t, !lane.queueHeld.Load(), "Interrupt must set queueHeld=true when a waiting item q2 exists")

		// Deleting q2 while q1(dequeuing) is still present MUST clear queueHeld=false immediately.
		tbMust(t, h.DeleteBotQueueItem("coder", q2.id))
		tbFailIf(t, lane.queueHeld.Load(), "DeleteBotQueueItem must clear queueHeld when no waiting items remain (even if q1 is dequeuing)")

		// Finish removing q1 as runLane would.
		lane.queueMu.Lock()
		q1.dequeuing = false
		_ = lane.removeQueuedLocked(q1)
		lane.queueMu.Unlock()
		tbFailIf(t, lane.queueHeld.Load(), "queueHeld must remain false after q1 finishes dequeuing")

		// Subsequent turn must run normally.
		res, err := h.HandleInput(context.Background(), "coder", "subsequent turn", SendOptions{Source: "web"})
		tbMust(t, err)
		tbFailIf(t, res == nil || res.Text != "post delete ok", "unexpected subsequent turn result: %+v", res)
	})
}
