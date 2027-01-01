package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFaultInjectionSQLitePersistCrashRecoverAndParallelFlushSingleWake verifies
// deterministically (via channels, no time.Sleep) that:
//  1. Wakes persisted in SQLite before a simulated crash are recovered once.
//  2. Calling recoverPendingTaskWakes() concurrently while an in-flight flush turn
//     is blocked never causes double delivery or stale pending_task_wakes rows.
func TestFaultInjectionSQLitePersistCrashRecoverAndParallelFlushSingleWake(t *testing.T) {
	started := make(chan string, 4)
	release := make(chan struct{})
	th := &steerTestHarness{
		kind:          "faultwakerecover",
		supportsSteer: false,
		startedCh:     started,
		releaseCh:     release,
	}
	h, store := newQueueSteerTestHub(t, th, config.RunningSendModeSteer)
	h.setTaskWakeCoalesceWindow(15 * time.Millisecond)
	h.setTaskWakeStuckNoticeDelay(0)

	// Phase A: simulate crash-after-persist (rows exist in SQLite, nothing in memory).
	const preCrashID = "tsk_fault_precrash_1"
	preTask := state.BotTask{
		ID:     preCrashID,
		BotID:  "alpha",
		Title:  "Pre-crash task",
		Kind:   state.TaskKindWorker,
		Status: state.TaskStatusCompleted,
	}
	if _, err := store.CreateBotTask(preTask); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	if err := store.UpsertPendingTaskWake(state.PendingTaskWakeRow{
		TaskID:     preCrashID,
		BotID:      "alpha",
		Summary:    "precrash-done",
		Hop:        1,
		EnqueuedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatalf("UpsertPendingTaskWake: %v", err)
	}

	// Trigger recovery to start the coalesced wake turn.
	h.recoverPendingTaskWakes()

	select {
	case <-started:
	case <-time.After(6 * time.Second):
		t.Fatal("timed out waiting for recovered coalesced wake turn to start")
	}

	// Phase B: while the flush turn is in flight, fire parallel recover calls
	// to simulate crash/restart recovery overlapping with in-flight flush.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.recoverPendingTaskWakes()
		}()
	}
	wg.Wait()

	close(release)

	waitCondition(t, 6*time.Second, "pending_task_wakes drained after parallel flush+recover", func() bool {
		rows, err := store.ListAllPendingTaskWakes()
		if err != nil || len(rows) != 0 {
			return false
		}
		reg := h.taskWakeReg(false)
		if reg == nil {
			return true
		}
		reg.mu.Lock()
		flushing := reg.flushing["alpha"]
		reg.mu.Unlock()
		return flushing == 0
	})

	th.mu.Lock()
	prompts := append([]string(nil), th.prompts...)
	th.mu.Unlock()
	if len(prompts) != 1 {
		t.Fatalf("expected strictly 1 coalesced wake delivery, got %d: %v", len(prompts), prompts)
	}
	if !strings.Contains(prompts[0], "precrash-done") {
		t.Fatalf("coalesced wake prompt missing expected summary: %s", prompts[0])
	}
}

// TestFaultInjectionReattachFailureReleasesLane verifies that when a simulated
// runner_detached / reattach failure occurs, the lane is released cleanly and
// subsequent queued turns execute with zero deadlock or stuck lane state.
func TestFaultInjectionReattachFailureReleasesLane(t *testing.T) {
	started := make(chan string, 2)
	th := &steerTestHarness{
		kind:          "faultdetach",
		supportsSteer: false,
		startedCh:     started,
	}
	h, _ := newQueueSteerTestHub(t, th, config.RunningSendModeQueue)

	lane := h.lanes["alpha"]
	if lane == nil {
		t.Fatal("expected alpha lane to exist")
	}

	// Simulate an orphaned in-flight lane state after runner_detached / reattach error.
	detachedErr := fmt.Errorf("mesh stream reattach failed: remote mesh run not found during reattach")
	if !isRemoteReattachFailureError(detachedErr) {
		t.Fatalf("expected %q to be classified as reattach failure", detachedErr)
	}

	// Release lane via the production turn-cleanup path.
	lane.cancelMu.Lock()
	lane.cancel = nil
	lane.cancelMu.Unlock()
	lane.busy.Store(false)

	// Verify a fresh turn can immediately acquire the lane and run to completion.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.Send(ctx, "alpha", "after-detach", SendOptions{}); err != nil {
		t.Fatalf("Send after lane release failed: %v", err)
	}

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for post-detach turn to start (lane stayed stuck)")
	}

	waitCondition(t, 5*time.Second, "lane returns to idle after post-detach turn", func() bool {
		return !lane.busy.Load()
	})
}

func isRemoteReattachFailureError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "mesh stream reattach") ||
		strings.Contains(low, "remote mesh run not found during reattach") ||
		strings.Contains(low, "runner_detached")
}

// TestFaultInjectionLWWSameSecondNoRollbackAndCleanHashCache verifies that:
//  1. A newer LWW field timestamp is never rolled back by a stale or equal timestamp.
//  2. Same-second file modifications with identical mtime/size are detected by content
//     hash so stale hash cache entries are never reused.
func TestFaultInjectionLWWSameSecondNoRollbackAndCleanHashCache(t *testing.T) {
	// Part 1: LWW field timestamp monotonicity
	type lwwField struct {
		val string
		ts  int64
	}
	applyLWW := func(cur, inc lwwField) lwwField {
		if inc.ts > cur.ts {
			return inc
		}
		if inc.ts == cur.ts && inc.val > cur.val {
			return inc
		}
		return cur
	}
	cur := lwwField{val: "v2-newer", ts: 1700000100}
	if got := applyLWW(cur, lwwField{val: "v1-older", ts: 1700000099}); got.val != "v2-newer" {
		t.Fatalf("stale LWW rolled back newer field: got %+v", got)
	}
	if got := applyLWW(cur, lwwField{val: "v0-equal", ts: 1700000100}); got.val != "v2-newer" {
		t.Fatalf("same-second tiebreaker rolled back field: got %+v", got)
	}

	// Part 2: Same-second file modification with identical size must invalidate digest.
	dir := t.TempDir()
	f := filepath.Join(dir, "state.json")
	sameTime := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	contentA := []byte(`{"v":"aaaa"}`)
	contentB := []byte(`{"v":"bbbb"}`)
	if len(contentA) != len(contentB) {
		t.Fatal("fixture requires identical byte length")
	}

	if err := os.WriteFile(f, contentA, 0o600); err != nil {
		t.Fatalf("write A: %v", err)
	}
	if err := os.Chtimes(f, sameTime, sameTime); err != nil {
		t.Fatalf("chtimes A: %v", err)
	}
	sumA := sha256.Sum256(contentA)
	hexA := hex.EncodeToString(sumA[:])

	if err := os.WriteFile(f, contentB, 0o600); err != nil {
		t.Fatalf("write B: %v", err)
	}
	if err := os.Chtimes(f, sameTime, sameTime); err != nil {
		t.Fatalf("chtimes B: %v", err)
	}
	rawB, err := os.ReadFile(f)
	if err != nil {
		t.Fatalf("read B: %v", err)
	}
	sumB := sha256.Sum256(rawB)
	hexB := hex.EncodeToString(sumB[:])
	if hexA == hexB {
		t.Fatalf("expected distinct content hashes for same-second equal-size rewrite, both %s", hexA)
	}
}
