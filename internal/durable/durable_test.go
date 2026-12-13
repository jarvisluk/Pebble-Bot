package durable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	cur time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{cur: start.UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.cur = c.cur.Add(d)
	c.mu.Unlock()
}

type memEventLogSink struct {
	mu      sync.Mutex
	streams map[string][]EventLogEntry
}

func newMemEventLogSink() *memEventLogSink {
	return &memEventLogSink{streams: make(map[string][]EventLogEntry)}
}

func (m *memEventLogSink) AppendEvent(_ context.Context, streamID, kind string, payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]byte, len(payload))
	copy(cp, payload)
	m.streams[streamID] = append(m.streams[streamID], EventLogEntry{
		StreamID:  streamID,
		Kind:      kind,
		Payload:   cp,
		Timestamp: time.Now().UTC(),
	})
	return nil
}

func (m *memEventLogSink) ReadStream(_ context.Context, streamID string) ([]EventLogEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.streams[streamID]
	out := make([]EventLogEntry, len(src))
	copy(out, src)
	return out, nil
}

func TestStateMachineTransitions(t *testing.T) {
	t.Parallel()

	valid := [][2]TaskState{
		{"", StateQueued},
		{StateQueued, StatePlaced},
		{StateQueued, StateRunning},
		{StatePlaced, StateRunning},
		{StateRunning, StateAwaitingApproval},
		{StateAwaitingApproval, StateResuming},
		{StateResuming, StateResuming},
		{StateResuming, StateRunning},
		{StateRunning, StateCompleted},
		{StateRunning, StateFailed},
		{StateRunning, StateCancelled},
		{StateAwaitingApproval, StateCancelled},
		{StateResuming, StateAwaitingApproval},
		{StateResuming, StateCompleted},
	}
	for _, tc := range valid {
		if !CanTransition(tc[0], tc[1]) {
			t.Fatalf("expected CanTransition(%q, %q) == true", tc[0], tc[1])
		}
	}

	invalid := [][2]TaskState{
		{"", StateRunning},
		{StateCompleted, StateRunning},
		{StateCompleted, StateResuming},
		{StateFailed, StateResuming},
		{StateFailed, StateCompleted},
		{StateCancelled, StateRunning},
		{StateCancelled, StateResuming},
		{StateQueued, StateCompleted},
		{StatePlaced, StateAwaitingApproval},
		{StateRunning, StateQueued},
		{StateRunning, TaskState("bogus")},
	}
	for _, tc := range invalid {
		if CanTransition(tc[0], tc[1]) {
			t.Fatalf("expected CanTransition(%q, %q) == false", tc[0], tc[1])
		}
	}
}

func TestDurableFullLifecycleAndIdempotentReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "durable.db")

	store, err := OpenSQLiteStepStore(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer store.Close()

	eng := NewEngine(store, EngineOptions{
		OwnerPeer:         "peer-primary",
		LeaseTTL:          5 * time.Second,
		HeartbeatInterval: 200 * time.Millisecond,
	})

	snap, err := eng.CreateTask(ctx, "tsk-life", map[string]string{"prompt": "refactor"})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if snap.State != StateQueued {
		t.Fatalf("state = %q, want %q", snap.State, StateQueued)
	}

	snap, err = eng.PlaceTask(ctx, "tsk-life", PlacementMeta{
		Mode:        "local_same_peer",
		BrainPeerID: "peer-primary",
		HandsPeerID: "peer-primary",
		Harness:     "codex",
	})
	if err != nil {
		t.Fatalf("PlaceTask: %v", err)
	}
	if snap.State != StatePlaced || snap.Placement == nil || snap.Placement.BrainPeerID != "peer-primary" {
		t.Fatalf("unexpected placed snapshot: %+v", snap)
	}

	var step1Runs, step2Runs atomic.Int32
	finalSnap, err := eng.RunTask(ctx, "tsk-life", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		r1, err := tc.RunStep(turnCtx, 1, "read_repo", func(context.Context) (any, error) {
			step1Runs.Add(1)
			return map[string]int{"files": 42}, nil
		})
		if err != nil {
			return nil, err
		}
		if r1.Replayed {
			t.Fatalf("expected step 1 initial run to have Replayed=false")
		}
		// Calling the same stepSeq again within the same turn must hit idempotency cache.
		r1Again, err := eng.RunStep(turnCtx, tc.TaskID(), 1, "read_repo", func(context.Context) (any, error) {
			step1Runs.Add(1)
			return map[string]int{"files": 999}, nil
		})
		if err != nil {
			return nil, err
		}
		if !r1Again.Replayed {
			t.Fatalf("expected repeated RunStep(1) to return cached Replayed=true")
		}
		var out1 map[string]int
		if err := r1Again.Decode(&out1); err != nil || out1["files"] != 42 {
			t.Fatalf("unexpected cached step 1 output: %+v err=%v", out1, err)
		}

		r2, err := tc.RunStep(turnCtx, 2, "edit_file", func(context.Context) (any, error) {
			step2Runs.Add(1)
			return map[string]string{"patch": "applied"}, nil
		})
		if err != nil {
			return nil, err
		}
		var out2 map[string]string
		if err := r2.Decode(&out2); err != nil {
			return nil, err
		}
		return map[string]any{"files": out1["files"], "patch": out2["patch"]}, nil
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if finalSnap.State != StateCompleted || finalSnap.LeaseEpoch != 1 {
		t.Fatalf("unexpected final snapshot: %+v", finalSnap)
	}
	if step1Runs.Load() != 1 || step2Runs.Load() != 1 {
		t.Fatalf("side effects ran wrong number of times: step1=%d step2=%d", step1Runs.Load(), step2Runs.Load())
	}

	// Resuming an already completed task must be idempotent and never re-run workflow.
	var resumedRuns atomic.Int32
	resumedSnap, err := eng.ResumeTask(ctx, "tsk-life", func(context.Context, *TaskContext) (any, error) {
		resumedRuns.Add(1)
		return nil, nil
	})
	if err != nil {
		t.Fatalf("ResumeTask on completed task: %v", err)
	}
	if resumedSnap.State != StateCompleted || resumedRuns.Load() != 0 {
		t.Fatalf("expected completed task not to re-run, snap=%+v runs=%d", resumedSnap, resumedRuns.Load())
	}
}

func TestDurableMidTurnDisconnectAndProcessRestartRecovery(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "crash-recovery.db")
	clk := newFakeClock(time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC))

	// Process 1 starts task, completes step 1 & step 2, then disconnects mid-step 3.
	store1, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(1): %v", err)
	}
	eng1 := NewEngine(store1, EngineOptions{
		OwnerPeer:         "laptop-1",
		LeaseTTL:          30 * time.Second,
		HeartbeatInterval: 10 * time.Second,
		Clock:             clk.Now,
	})

	var s1Count, s2Count, s3Started, s3Completed atomic.Int32

	workflow := func(turnCtx context.Context, tc *TaskContext) (any, error) {
		r1, err := tc.RunStep(turnCtx, 1, "git_snapshot", func(context.Context) (any, error) {
			s1Count.Add(1)
			return map[string]string{"tree": "abc123"}, nil
		})
		if err != nil {
			return nil, err
		}
		r2, err := tc.RunStep(turnCtx, 2, "llm_plan", func(context.Context) (any, error) {
			s2Count.Add(1)
			return map[string]string{"plan": "step-by-step"}, nil
		})
		if err != nil {
			return nil, err
		}
		r3, err := tc.RunStep(turnCtx, 3, "apply_changes", func(stepCtx context.Context) (any, error) {
			s3Started.Add(1)
			if err := stepCtx.Err(); err != nil {
				return nil, err
			}
			// Simulate disconnect during first attempt of step 3.
			if s3Started.Load() == 1 {
				return nil, context.Canceled
			}
			s3Completed.Add(1)
			return map[string]string{"status": "patched"}, nil
		})
		if err != nil {
			return nil, err
		}
		return map[string]json.RawMessage{
			"s1": r1.Output,
			"s2": r2.Output,
			"s3": r3.Output,
		}, nil
	}

	if _, err := eng1.CreateTask(context.Background(), "tsk-crash", nil); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := eng1.PlaceTask(context.Background(), "tsk-crash", PlacementMeta{
		Mode:        "split_git_sync",
		BrainPeerID: "laptop-1",
		HandsPeerID: "desktop-1",
	}); err != nil {
		t.Fatalf("PlaceTask: %v", err)
	}

	turnCtx1, cancel1 := context.WithCancel(context.Background())
	_, runErr := eng1.RunTask(turnCtx1, "tsk-crash", func(ctx context.Context, tc *TaskContext) (any, error) {
		// Run workflow; step 3 returns context.Canceled after we cancel turnCtx1.
		return workflow(ctx, tc)
	})
	cancel1()
	if !errors.Is(runErr, context.Canceled) {
		t.Fatalf("expected context.Canceled on simulated disconnect, got %v", runErr)
	}
	// Simulate hard process exit by closing SQLite handle #1 completely.
	if err := store1.Close(); err != nil {
		t.Fatalf("close store1: %v", err)
	}

	// Verify state persisted across restart: Running, steps 1 & 2 Done, step 3 started (incomplete).
	store2, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(2): %v", err)
	}
	defer store2.Close()

	eng2 := NewEngine(store2, EngineOptions{
		OwnerPeer:         "desktop-1",
		LeaseTTL:          30 * time.Second,
		HeartbeatInterval: 10 * time.Second,
		Clock:             clk.Now,
	})

	midSnap, err := eng2.Inspect(context.Background(), "tsk-crash")
	if err != nil {
		t.Fatalf("Inspect after restart: %v", err)
	}
	if midSnap.State != StateRunning {
		t.Fatalf("expected non-terminal state %q after mid-turn disconnect, got %q", StateRunning, midSnap.State)
	}
	if len(midSnap.CompletedSteps) != 2 {
		t.Fatalf("expected 2 completed steps before crash, got %d", len(midSnap.CompletedSteps))
	}
	if _, incomplete := midSnap.StartedSteps[3]; !incomplete {
		t.Fatalf("expected step 3 to be recorded as interrupted/started, got %+v", midSnap.StartedSteps)
	}

	// Process 2 resumes from SQLite.
	finalSnap, err := eng2.ResumeTask(context.Background(), "tsk-crash", workflow)
	if err != nil {
		t.Fatalf("ResumeTask after restart: %v", err)
	}
	if finalSnap.State != StateCompleted {
		t.Fatalf("final state = %q, want %q", finalSnap.State, StateCompleted)
	}
	if finalSnap.LeaseEpoch != 2 {
		t.Fatalf("expected monotonic LeaseEpoch=2 on resume, got %d", finalSnap.LeaseEpoch)
	}
	// Crucial invariant: side effects for step 1 & step 2 ran STRICTLY ONCE across crash+resume!
	if s1Count.Load() != 1 || s2Count.Load() != 1 {
		t.Fatalf("idempotency violated: step1=%d step2=%d (want 1 each)", s1Count.Load(), s2Count.Load())
	}
	if s3Started.Load() != 2 || s3Completed.Load() != 1 {
		t.Fatalf("expected step 3 retried after mid-step disconnect (started=2, completed=1), got started=%d completed=%d", s3Started.Load(), s3Completed.Load())
	}
}

func TestDurableHardCrashUnreleasedLeaseExpiryAndStaleLeaseFencing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fencing.db")
	clk := newFakeClock(time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC))

	storeA, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(A): %v", err)
	}
	defer storeA.Close()

	storeB, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(B): %v", err)
	}
	defer storeB.Close()

	engA := NewEngine(storeA, EngineOptions{OwnerPeer: "peer-a", LeaseTTL: 10 * time.Second, Clock: clk.Now})
	engB := NewEngine(storeB, EngineOptions{OwnerPeer: "peer-b", LeaseTTL: 10 * time.Second, Clock: clk.Now})

	if _, err := engA.CreateTask(ctx, "tsk-fence", nil); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Peer A acquires epoch 1 and executes step 1, then goes to sleep without releasing the lease.
	leaseA, err := storeA.AcquireLease(ctx, "tsk-fence", "peer-a", 10*time.Second)
	if err != nil || leaseA.Epoch != 1 {
		t.Fatalf("AcquireLease(A): lease=%+v err=%v", leaseA, err)
	}
	if err := storeA.AppendStep(ctx, StepRecord{
		TaskID:     "tsk-fence",
		EventKind:  EventTaskStateChanged,
		State:      StateRunning,
		LeaseEpoch: leaseA.Epoch,
		OwnerPeer:  "peer-a",
	}); err != nil {
		t.Fatalf("AppendStep(Running): %v", err)
	}

	var step1Execs, step2Execs atomic.Int32
	ctxA := WithLease(ctx, leaseA)
	if _, err := engA.RunStep(ctxA, "tsk-fence", 1, "side_effect_1", func(context.Context) (any, error) {
		step1Execs.Add(1)
		return "done-1", nil
	}); err != nil {
		t.Fatalf("Peer A RunStep(1): %v", err)
	}

	// While lease A is still unexpired, Peer B cannot steal it via normal AcquireLease.
	if _, err := storeB.AcquireLease(ctx, "tsk-fence", "peer-b", 10*time.Second); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("expected ErrLeaseHeld before TTL expiry, got %v", err)
	}

	// Peer A sleeps past the 10s lease TTL.
	clk.Advance(11 * time.Second)

	// Peer A's expired lease can no longer renew or write.
	if _, err := storeA.RenewLease(ctx, leaseA, 10*time.Second); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease renewing expired lease A, got %v", err)
	}

	// Peer B resumes the task and acquires monotonic epoch 2.
	finalSnap, err := engB.ResumeTask(ctx, "tsk-fence", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		if tc.Lease().Epoch != 2 {
			return nil, fmt.Errorf("expected epoch 2, got %d", tc.Lease().Epoch)
		}
		// Step 1 must be skipped via idempotency cache.
		r1, err := tc.RunStep(turnCtx, 1, "side_effect_1", func(context.Context) (any, error) {
			step1Execs.Add(1)
			return "duplicate", nil
		})
		if err != nil {
			return nil, err
		}
		if !r1.Replayed {
			return nil, errors.New("expected step 1 to replay from persisted log")
		}
		// Step 2 runs on Peer B under epoch 2.
		if _, err := tc.RunStep(turnCtx, 2, "side_effect_2", func(context.Context) (any, error) {
			step2Execs.Add(1)
			return "done-2", nil
		}); err != nil {
			return nil, err
		}
		return "completed-by-peer-b", nil
	})
	if err != nil {
		t.Fatalf("Peer B ResumeTask: %v", err)
	}
	if finalSnap.State != StateCompleted || finalSnap.LeaseEpoch != 2 {
		t.Fatalf("unexpected final snap: %+v", finalSnap)
	}
	if step1Execs.Load() != 1 || step2Execs.Load() != 1 {
		t.Fatalf("expected step1=1 step2=1, got %d, %d", step1Execs.Load(), step2Execs.Load())
	}

	// Stale Peer A wakes up with old epoch 1 and tries to write, run a step, renew, or release:
	// every single operation MUST be fenced with ErrStaleLease!
	if err := storeA.AppendStep(ctx, StepRecord{
		TaskID:     "tsk-fence",
		EventKind:  EventStepStarted,
		StepSeq:    99,
		LeaseEpoch: leaseA.Epoch,
		OwnerPeer:  "peer-a",
	}); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected stale AppendStep to return ErrStaleLease, got %v", err)
	}
	if _, err := engA.RunStep(ctxA, "tsk-fence", 3, "stale_step", func(context.Context) (any, error) {
		t.Errorf("stale writer step function must never execute")
		return nil, nil
	}); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected stale RunStep to return ErrStaleLease, got %v", err)
	}
	if _, err := engA.RunStep(ctxA, "tsk-fence", 1, "side_effect_1", func(context.Context) (any, error) {
		return nil, nil
	}); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected stale RunStep on cached step to still fence with ErrStaleLease, got %v", err)
	}
	if err := storeA.ReleaseLease(ctx, leaseA); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected stale ReleaseLease to return ErrStaleLease, got %v", err)
	}
}

func TestDurableHeartbeatDetectsTakeoverAndCancelsTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer store.Close()

	engA := NewEngine(store, EngineOptions{
		OwnerPeer:         "peer-a",
		LeaseTTL:          2 * time.Second,
		HeartbeatInterval: 20 * time.Millisecond,
	})
	engB := NewEngine(store, EngineOptions{
		OwnerPeer:         "peer-b",
		LeaseTTL:          2 * time.Second,
		HeartbeatInterval: 20 * time.Millisecond,
	})

	started := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		_, err := engA.RunTask(ctx, "tsk-hb", func(turnCtx context.Context, tc *TaskContext) (any, error) {
			close(started)
			<-turnCtx.Done()
			return nil, context.Cause(turnCtx)
		})
		errCh <- err
	}()

	<-started

	// Peer B forces takeover (or cancels) bumping epoch 1 -> 2.
	if _, err := engB.CancelTask(ctx, "tsk-hb", "operator cancelled"); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}

	select {
	case runErr := <-errCh:
		if !errors.Is(runErr, ErrStaleLease) {
			t.Fatalf("expected Peer A turn to be fenced with ErrStaleLease, got %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Peer A turn was not cancelled after lease epoch takeover")
	}

	snap, err := engB.Inspect(ctx, "tsk-hb")
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if snap.State != StateCancelled || snap.Error != "operator cancelled" {
		t.Fatalf("expected StateCancelled preserved, got %+v", snap)
	}
}

func TestDurableApprovalPauseInterruptAndRePromptOnResume(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "approval.db")
	clk := newFakeClock(time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC))

	store1, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(1): %v", err)
	}
	eng1 := NewEngine(store1, EngineOptions{
		OwnerPeer:         "peer-1",
		LeaseTTL:          30 * time.Second,
		HeartbeatInterval: 10 * time.Second,
		Clock:             clk.Now,
	})

	var (
		preStepRuns    atomic.Int32
		postStepRuns   atomic.Int32
		promptAttempts atomic.Int32
		lastPromptReq  ApprovalRequest
		promptMu       sync.Mutex
	)

	approvalReq := ApprovalRequest{
		ID:       "apr-shell-1",
		ToolName: "bash",
		Summary:  "rm -rf build/cache",
		Arguments: map[string]any{
			"command": "rm -rf build/cache",
		},
	}

	workflow := func(turnCtx context.Context, tc *TaskContext) (any, error) {
		if _, err := tc.RunStep(turnCtx, 1, "prepare", func(context.Context) (any, error) {
			preStepRuns.Add(1)
			return "prepared", nil
		}); err != nil {
			return nil, err
		}
		dec, err := tc.RequestApproval(turnCtx, 2, approvalReq)
		if err != nil {
			return nil, err
		}
		if !dec.Approved {
			return map[string]string{"outcome": "denied"}, nil
		}
		if _, err := tc.RunStep(turnCtx, 3, "execute_clean", func(context.Context) (any, error) {
			postStepRuns.Add(1)
			return "cleaned", nil
		}); err != nil {
			return nil, err
		}
		return map[string]string{"outcome": "approved_and_executed"}, nil
	}

	if _, err := eng1.CreateTask(context.Background(), "tsk-apr", nil); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Run 1: interrupts while AwaitingApproval (simulating laptop disconnect/sleep before user clicks).
	runCtx1, cancel1 := context.WithCancel(context.Background())
	_, err = eng1.RunTask(runCtx1, "tsk-apr", workflow, WithApprovalHandler(func(hCtx context.Context, taskID string, req ApprovalRequest) (ApprovalDecision, error) {
		promptAttempts.Add(1)
		cancel1()
		<-hCtx.Done()
		return ApprovalDecision{}, hCtx.Err()
	}))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled during approval pause, got %v", err)
	}
	if err := store1.Close(); err != nil {
		t.Fatalf("close store1: %v", err)
	}

	// Restart from disk into a brand-new SQLiteStepStore + Engine.
	store2, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(2): %v", err)
	}
	defer store2.Close()

	eng2 := NewEngine(store2, EngineOptions{
		OwnerPeer:         "peer-2",
		LeaseTTL:          30 * time.Second,
		HeartbeatInterval: 10 * time.Second,
		Clock:             clk.Now,
	})

	pausedSnap, err := eng2.Inspect(context.Background(), "tsk-apr")
	if err != nil {
		t.Fatalf("Inspect paused task: %v", err)
	}
	if pausedSnap.State != StateAwaitingApproval {
		t.Fatalf("expected state %q after interrupt, got %q", StateAwaitingApproval, pausedSnap.State)
	}
	if pausedSnap.PendingApproval == nil || pausedSnap.PendingApproval.StepSeq != 2 || pausedSnap.PendingApproval.Request.ID != "apr-shell-1" {
		t.Fatalf("unexpected pending approval: %+v", pausedSnap.PendingApproval)
	}

	// Resume: must re-prompt the pending approval ONCE, skip step 1 from cache, and execute step 3 ONCE.
	finalSnap, err := eng2.ResumeTask(context.Background(), "tsk-apr", workflow, WithApprovalHandler(func(_ context.Context, taskID string, req ApprovalRequest) (ApprovalDecision, error) {
		promptAttempts.Add(1)
		promptMu.Lock()
		lastPromptReq = req
		promptMu.Unlock()
		return ApprovalDecision{
			RequestID: req.ID,
			Approved:  true,
			Decision:  "allow_once",
			DecidedBy: "user-mobile",
		}, nil
	}))
	if err != nil {
		t.Fatalf("ResumeTask after approval interrupt: %v", err)
	}
	if finalSnap.State != StateCompleted {
		t.Fatalf("final state = %q, want %q", finalSnap.State, StateCompleted)
	}
	if finalSnap.PendingApproval != nil {
		t.Fatalf("expected PendingApproval cleared after resolution, got %+v", finalSnap.PendingApproval)
	}
	if preStepRuns.Load() != 1 {
		t.Fatalf("expected step 1 to run strictly once across pause+resume, got %d", preStepRuns.Load())
	}
	if postStepRuns.Load() != 1 {
		t.Fatalf("expected step 3 to run strictly once after approval, got %d", postStepRuns.Load())
	}
	// 1st prompt was interrupted before decision; 2nd prompt resolved on resume; workflow replay must NOT prompt a 3rd time!
	if promptAttempts.Load() != 2 {
		t.Fatalf("expected exactly 2 approval prompts (1 interrupted + 1 re-prompt on resume), got %d", promptAttempts.Load())
	}
	promptMu.Lock()
	gotReq := lastPromptReq
	promptMu.Unlock()
	if gotReq.ToolName != "bash" || gotReq.Summary != "rm -rf build/cache" {
		t.Fatalf("re-prompted request mismatch: %+v", gotReq)
	}
}

func TestDurableExternalSubmitApprovalWhilePaused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer store.Close()

	eng := NewEngine(store, EngineOptions{
		OwnerPeer:         "peer-1",
		LeaseTTL:          10 * time.Second,
		HeartbeatInterval: 2 * time.Second,
	})

	var step1Count, step3Count, resumePromptCount atomic.Int32
	workflow := func(turnCtx context.Context, tc *TaskContext) (any, error) {
		if _, err := tc.RunStep(turnCtx, 1, "prep", func(context.Context) (any, error) {
			step1Count.Add(1)
			return "ok", nil
		}); err != nil {
			return nil, err
		}
		dec, err := tc.RequestApproval(turnCtx, 2, ApprovalRequest{ID: "apr-ext", ToolName: "write_file", Summary: "write config"})
		if err != nil {
			return nil, err
		}
		if !dec.Approved {
			return "rejected:" + dec.Reason, nil
		}
		if _, err := tc.RunStep(turnCtx, 3, "write", func(context.Context) (any, error) {
			step3Count.Add(1)
			return "written", nil
		}); err != nil {
			return nil, err
		}
		return "done", nil
	}

	// Pause during approval by cancelling the turn.
	c1, cancel1 := context.WithCancel(ctx)
	_, err = eng.RunTask(c1, "tsk-ext-apr", workflow, WithApprovalHandler(func(hCtx context.Context, _ string, _ ApprovalRequest) (ApprovalDecision, error) {
		cancel1()
		<-hCtx.Done()
		return ApprovalDecision{}, hCtx.Err()
	}))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// User rejects asynchronously from mobile while the task is paused.
	if err := eng.SubmitApproval(ctx, "tsk-ext-apr", 2, ApprovalDecision{
		Approved:  false,
		Decision:  "reject",
		Reason:    "not now",
		DecidedBy: "iphone",
	}); err != nil {
		t.Fatalf("SubmitApproval: %v", err)
	}

	// Resume must pick up the cached rejection without re-prompting or executing step 3.
	snap, err := eng.ResumeTask(ctx, "tsk-ext-apr", workflow, WithApprovalHandler(func(context.Context, string, ApprovalRequest) (ApprovalDecision, error) {
		resumePromptCount.Add(1)
		return ApprovalDecision{Approved: true}, nil
	}))
	if err != nil {
		t.Fatalf("ResumeTask: %v", err)
	}
	if snap.State != StateCompleted {
		t.Fatalf("state = %q, want %q", snap.State, StateCompleted)
	}
	if resumePromptCount.Load() != 0 {
		t.Fatalf("expected 0 re-prompts after external SubmitApproval, got %d", resumePromptCount.Load())
	}
	if step1Count.Load() != 1 || step3Count.Load() != 0 {
		t.Fatalf("unexpected side effect counts: step1=%d step3=%d", step1Count.Load(), step3Count.Load())
	}
	var out string
	if err := json.Unmarshal(snap.Output, &out); err != nil || out != "rejected:not now" {
		t.Fatalf("unexpected output: %s err=%v", string(snap.Output), err)
	}
}

func TestDurableConcurrentLeaseContentionRace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "race.db")

	store1, err := OpenSQLiteStepStore(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(1): %v", err)
	}
	defer store1.Close()

	store2, err := OpenSQLiteStepStore(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(2): %v", err)
	}
	defer store2.Close()

	engInit := NewEngine(store1, EngineOptions{OwnerPeer: "init"})
	if _, err := engInit.CreateTask(ctx, "tsk-race", nil); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	const workers = 10
	var (
		wg             sync.WaitGroup
		mu             sync.Mutex
		epochsSeen     = make(map[uint64]bool)
		sideEffectRuns atomic.Int32
		wins           atomic.Int32
	)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		idx := i
		st := store1
		if idx%2 == 1 {
			st = store2
		}
		go func() {
			defer wg.Done()
			peer := fmt.Sprintf("peer-%d", idx)
			lease, err := st.AcquireLease(ctx, "tsk-race", peer, 5*time.Second)
			if err != nil {
				if !errors.Is(err, ErrLeaseHeld) {
					t.Errorf("worker %s unexpected AcquireLease err: %v", peer, err)
				}
				return
			}
			wins.Add(1)
			mu.Lock()
			if epochsSeen[lease.Epoch] {
				t.Errorf("duplicate lease epoch %d granted", lease.Epoch)
			}
			epochsSeen[lease.Epoch] = true
			mu.Unlock()

			eng := NewEngine(st, EngineOptions{OwnerPeer: peer, LeaseTTL: 5 * time.Second})
			if _, err := eng.RunStep(WithLease(ctx, lease), "tsk-race", 1, "once_only", func(context.Context) (any, error) {
				sideEffectRuns.Add(1)
				return peer, nil
			}); err != nil {
				t.Errorf("worker %s RunStep failed: %v", peer, err)
			}
			if err := st.ReleaseLease(ctx, lease); err != nil {
				t.Errorf("worker %s ReleaseLease failed: %v", peer, err)
			}
		}()
	}
	wg.Wait()

	if wins.Load() == 0 {
		t.Fatal("expected at least one worker to acquire lease")
	}
	if sideEffectRuns.Load() != 1 {
		t.Fatalf("expected idempotent step 1 to execute strictly once across %d winning epochs, got %d", wins.Load(), sideEffectRuns.Load())
	}
}

func TestEventLogStepStoreAndMirroredStepLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC))

	t.Run("EventLogStepStore full lifecycle and fencing", func(t *testing.T) {
		t.Parallel()
		sink := newMemEventLogSink()
		elStore := NewEventLogStepStore(sink, WithEventLogClock(clk.Now))
		eng := NewEngine(elStore, EngineOptions{
			OwnerPeer:         "peer-el-1",
			LeaseTTL:          10 * time.Second,
			HeartbeatInterval: 3 * time.Second,
			Clock:             clk.Now,
		})

		var step1Runs atomic.Int32
		if _, err := eng.CreateTask(ctx, "tsk-el", map[string]string{"k": "v"}); err != nil {
			t.Fatalf("CreateTask: %v", err)
		}

		// Acquire lease epoch 1, run step 1, then let lease expire without release.
		l1, err := elStore.AcquireLease(ctx, "tsk-el", "peer-el-1", 10*time.Second)
		if err != nil || l1.Epoch != 1 {
			t.Fatalf("AcquireLease: %+v err=%v", l1, err)
		}
		if err := elStore.AppendStep(ctx, StepRecord{
			TaskID:     "tsk-el",
			EventKind:  EventTaskStateChanged,
			State:      StateRunning,
			LeaseEpoch: l1.Epoch,
			OwnerPeer:  "peer-el-1",
		}); err != nil {
			t.Fatalf("AppendStep(Running): %v", err)
		}
		if _, err := eng.RunStep(WithLease(ctx, l1), "tsk-el", 1, "work", func(context.Context) (any, error) {
			step1Runs.Add(1)
			return "step1-ok", nil
		}); err != nil {
			t.Fatalf("RunStep(1): %v", err)
		}

		clk.Advance(15 * time.Second)

		eng2 := NewEngine(elStore, EngineOptions{
			OwnerPeer:         "peer-el-2",
			LeaseTTL:          10 * time.Second,
			HeartbeatInterval: 3 * time.Second,
			Clock:             clk.Now,
		})
		snap, err := eng2.ResumeTask(ctx, "tsk-el", func(turnCtx context.Context, tc *TaskContext) (any, error) {
			r1, err := tc.RunStep(turnCtx, 1, "work", func(context.Context) (any, error) {
				step1Runs.Add(1)
				return "dup", nil
			})
			if err != nil {
				return nil, err
			}
			if !r1.Replayed {
				return nil, errors.New("expected step 1 replayed from EventLogStepStore")
			}
			return "all-good", nil
		})
		if err != nil {
			t.Fatalf("ResumeTask: %v", err)
		}
		if snap.State != StateCompleted || snap.LeaseEpoch != 2 || step1Runs.Load() != 1 {
			t.Fatalf("unexpected snap=%+v step1Runs=%d", snap, step1Runs.Load())
		}

		// Stale epoch 1 write must be rejected.
		if err := elStore.AppendStep(ctx, StepRecord{
			TaskID:     "tsk-el",
			EventKind:  EventStepStarted,
			StepSeq:    2,
			LeaseEpoch: l1.Epoch,
			OwnerPeer:  "peer-el-1",
		}); !errors.Is(err, ErrStaleLease) {
			t.Fatalf("expected ErrStaleLease on stale EventLogStepStore write, got %v", err)
		}

		entries, err := sink.ReadStream(ctx, "task:tsk-el")
		if err != nil || len(entries) == 0 {
			t.Fatalf("expected durable entries in stream task:tsk-el, got %d err=%v", len(entries), err)
		}
	})

	t.Run("MirroredStepLog mirrors SQLite commits into EventLogSink", func(t *testing.T) {
		t.Parallel()
		mirrorClk := newFakeClock(time.Date(2026, 12, 13, 5, 30, 0, 0, time.UTC))
		sqlStore, err := OpenSQLiteStepStore(":memory:", WithSQLiteClock(mirrorClk.Now))
		if err != nil {
			t.Fatalf("OpenSQLiteStepStore: %v", err)
		}
		defer sqlStore.Close()

		sink := newMemEventLogSink()
		mirrored := NewMirroredStepLog(sqlStore, sink, "")
		eng := NewEngine(mirrored, EngineOptions{OwnerPeer: "peer-m", Clock: mirrorClk.Now})

		snap, err := eng.RunTask(ctx, "tsk-mirror", func(turnCtx context.Context, tc *TaskContext) (any, error) {
			if _, err := tc.RunStep(turnCtx, 1, "compute", func(context.Context) (any, error) {
				return 123, nil
			}); err != nil {
				return nil, err
			}
			return "mirrored-ok", nil
		})
		if err != nil || snap.State != StateCompleted {
			t.Fatalf("RunTask mirrored: snap=%+v err=%v", snap, err)
		}

		// Verify mirrored lease envelopes used the injected deterministic clock (m.now()).
		entries, err := sink.ReadStream(ctx, "task:tsk-mirror")
		if err != nil {
			t.Fatalf("ReadStream: %v", err)
		}
		foundLease := false
		for _, e := range entries {
			if e.Kind != EventLogKindLease {
				continue
			}
			var env leaseEnvelope
			if err := json.Unmarshal(e.Payload, &env); err != nil {
				t.Fatalf("unmarshal lease envelope: %v", err)
			}
			foundLease = true
			if !env.UpdatedAt.Equal(mirrorClk.Now()) {
				t.Fatalf("mirrored lease UpdatedAt = %v, want deterministic clock %v", env.UpdatedAt, mirrorClk.Now())
			}
		}
		if !foundLease {
			t.Fatal("expected mirrored durable.lease entry in EventLogSink")
		}

		// Verify a second peer reading ONLY from the EventLogSink reconstructs the identical snapshot!
		replicaStore := NewEventLogStepStore(sink)
		replicaSteps, err := replicaStore.LoadSteps(ctx, "tsk-mirror")
		if err != nil {
			t.Fatalf("replica LoadSteps: %v", err)
		}
		replicaSnap, err := Replay("tsk-mirror", replicaSteps)
		if err != nil {
			t.Fatalf("replica Replay: %v", err)
		}
		if replicaSnap.State != StateCompleted || len(replicaSnap.CompletedSteps) != 1 {
			t.Fatalf("replica snapshot mismatch: %+v", replicaSnap)
		}
	})
}

func TestDurableHeartbeatKeepsLeaseAlivePastTTL(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer store.Close()

	eng := NewEngine(store, EngineOptions{
		OwnerPeer:         "peer-hb",
		LeaseTTL:          150 * time.Millisecond,
		HeartbeatInterval: 30 * time.Millisecond,
	})

	snap, err := eng.RunTask(ctx, "tsk-long", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		res, err := tc.RunStep(turnCtx, 1, "slow_work", func(stepCtx context.Context) (any, error) {
			select {
			case <-time.After(320 * time.Millisecond):
			case <-stepCtx.Done():
				return nil, stepCtx.Err()
			}
			// Verify rival peer still sees ErrLeaseHeld because heartbeat kept extending TTL.
			if _, aErr := store.AcquireLease(ctx, "tsk-long", "rival-peer", time.Second); !errors.Is(aErr, ErrLeaseHeld) {
				return nil, fmt.Errorf("expected ErrLeaseHeld during active heartbeat, got %v", aErr)
			}
			return "alive", nil
		})
		if err != nil {
			return nil, err
		}
		return res.Output, nil
	})
	if err != nil {
		t.Fatalf("RunTask failed despite active heartbeat: %v", err)
	}
	if snap.State != StateCompleted || snap.LeaseEpoch != 1 {
		t.Fatalf("unexpected snap: %+v", snap)
	}
}

func TestDurableFailureTerminalAndPersistedStepErrorReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer store.Close()

	eng := NewEngine(store, EngineOptions{OwnerPeer: "peer-err"})

	// 1. Real workflow failure transitions to terminal StateFailed and blocks resume.
	snap, err := eng.RunTask(ctx, "tsk-fail", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		_, err := tc.RunStep(turnCtx, 1, "compile", func(context.Context) (any, error) {
			return nil, errors.New("syntax error on line 7")
		})
		return nil, err
	})
	if err == nil || snap == nil || snap.State != StateFailed {
		t.Fatalf("expected StateFailed, snap=%+v err=%v", snap, err)
	}
	if _, err := eng.ResumeTask(ctx, "tsk-fail", func(context.Context, *TaskContext) (any, error) {
		t.Fatal("failed terminal task must not resume")
		return nil, nil
	}); !errors.Is(err, ErrTaskTerminal) {
		t.Fatalf("expected ErrTaskTerminal on ResumeTask of failed task, got %v", err)
	}

	// 2. Caught step error replays deterministically without re-executing side effect on resume.
	var flakyCalls atomic.Int32
	c1, cancel1 := context.WithCancel(ctx)
	_, err = eng.RunTask(c1, "tsk-caught", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		_, stepErr := tc.RunStep(turnCtx, 1, "probe_optional", func(context.Context) (any, error) {
			flakyCalls.Add(1)
			return nil, errors.New("optional tool unavailable")
		})
		if stepErr == nil {
			return nil, errors.New("expected step 1 error")
		}
		// Disconnect before step 2 completes.
		cancel1()
		_, err := tc.RunStep(turnCtx, 2, "fallback", func(sCtx context.Context) (any, error) {
			return nil, sCtx.Err()
		})
		return nil, err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	resumed, err := eng.ResumeTask(ctx, "tsk-caught", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		r1, stepErr := tc.RunStep(turnCtx, 1, "probe_optional", func(context.Context) (any, error) {
			flakyCalls.Add(1)
			return "should-not-run", nil
		})
		if stepErr == nil || !r1.Replayed {
			return nil, fmt.Errorf("expected replayed step 1 error, r1=%+v err=%v", r1, stepErr)
		}
		r2, err := tc.RunStep(turnCtx, 2, "fallback", func(context.Context) (any, error) {
			return "used-fallback", nil
		})
		if err != nil {
			return nil, err
		}
		return r2.Output, nil
	})
	if err != nil || resumed.State != StateCompleted {
		t.Fatalf("ResumeTask caught error workflow failed: snap=%+v err=%v", resumed, err)
	}
	if flakyCalls.Load() != 1 {
		t.Fatalf("expected failed step 1 to execute strictly once and replay its error, got %d", flakyCalls.Load())
	}

	ids, err := store.ListTaskIDs(ctx)
	if err != nil || len(ids) != 2 || ids[0] != "tsk-fail" || ids[1] != "tsk-caught" {
		t.Fatalf("ListTaskIDs = %v err=%v, want [tsk-fail tsk-caught]", ids, err)
	}
}

func TestDurableCrashDuringStateResumingRecoversCleanly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "resuming-crash.db")
	clk := newFakeClock(time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC))

	store1, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(1): %v", err)
	}
	eng1 := NewEngine(store1, EngineOptions{OwnerPeer: "peer-1", LeaseTTL: 10 * time.Second, Clock: clk.Now})

	if _, err := eng1.CreateTask(ctx, "tsk-resuming-crash", nil); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	// Peer 1 acquires epoch 1, completes step 1, then crashes without releasing.
	l1, err := store1.AcquireLease(ctx, "tsk-resuming-crash", "peer-1", 10*time.Second)
	if err != nil || l1.Epoch != 1 {
		t.Fatalf("AcquireLease(1): %+v err=%v", l1, err)
	}
	if err := store1.AppendStep(ctx, StepRecord{
		TaskID:     "tsk-resuming-crash",
		EventKind:  EventTaskStateChanged,
		State:      StateRunning,
		LeaseEpoch: l1.Epoch,
		OwnerPeer:  "peer-1",
	}); err != nil {
		t.Fatalf("AppendStep(Running): %v", err)
	}
	var step1Runs, step2Runs atomic.Int32
	if _, err := eng1.RunStep(WithLease(ctx, l1), "tsk-resuming-crash", 1, "step1", func(context.Context) (any, error) {
		step1Runs.Add(1)
		return "s1-done", nil
	}); err != nil {
		t.Fatalf("RunStep(1): %v", err)
	}

	// Peer 1 lease expires; Peer 2 begins recovery, persists StateResuming (epoch 2),
	// and crashes BEFORE transitioning to StateRunning!
	clk.Advance(15 * time.Second)
	l2, err := store1.AcquireLease(ctx, "tsk-resuming-crash", "peer-2", 10*time.Second)
	if err != nil || l2.Epoch != 2 {
		t.Fatalf("AcquireLease(2): %+v err=%v", l2, err)
	}
	if err := store1.AppendStep(ctx, StepRecord{
		TaskID:     "tsk-resuming-crash",
		EventKind:  EventTaskStateChanged,
		State:      StateResuming,
		LeaseEpoch: l2.Epoch,
		OwnerPeer:  "peer-2",
	}); err != nil {
		t.Fatalf("AppendStep(Resuming): %v", err)
	}
	if err := store1.Close(); err != nil {
		t.Fatalf("close store1: %v", err)
	}

	// Peer 2 lease also expires; Peer 3 opens SQLite and resumes from StateResuming.
	clk.Advance(15 * time.Second)
	store3, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore(3): %v", err)
	}
	defer store3.Close()

	eng3 := NewEngine(store3, EngineOptions{OwnerPeer: "peer-3", LeaseTTL: 10 * time.Second, Clock: clk.Now})
	midSnap, err := eng3.Inspect(ctx, "tsk-resuming-crash")
	if err != nil || midSnap.State != StateResuming {
		t.Fatalf("expected persisted StateResuming before Peer 3 resume, got snap=%+v err=%v", midSnap, err)
	}

	finalSnap, err := eng3.ResumeTask(ctx, "tsk-resuming-crash", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		r1, err := tc.RunStep(turnCtx, 1, "step1", func(context.Context) (any, error) {
			step1Runs.Add(1)
			return "dup", nil
		})
		if err != nil || !r1.Replayed {
			return nil, fmt.Errorf("expected step 1 replayed, r1=%+v err=%v", r1, err)
		}
		if _, err := tc.RunStep(turnCtx, 2, "step2", func(context.Context) (any, error) {
			step2Runs.Add(1)
			return "s2-done", nil
		}); err != nil {
			return nil, err
		}
		return "recovered-from-resuming", nil
	})
	if err != nil {
		t.Fatalf("ResumeTask from StateResuming failed: %v", err)
	}
	if finalSnap.State != StateCompleted || finalSnap.LeaseEpoch != 3 {
		t.Fatalf("expected StateCompleted at epoch 3, got %+v", finalSnap)
	}
	if step1Runs.Load() != 1 || step2Runs.Load() != 1 {
		t.Fatalf("expected step1=1 step2=1, got %d, %d", step1Runs.Load(), step2Runs.Load())
	}
}

func TestDurableSubmitApprovalRaceNeverDropsDecision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLiteStepStore: %v", err)
	}
	defer store.Close()

	eng := NewEngine(store, EngineOptions{
		OwnerPeer:         "peer-apr-race",
		LeaseTTL:          5 * time.Second,
		HeartbeatInterval: 200 * time.Millisecond,
	})

	// 1. Live handoff confirms durable persistence before SubmitApproval returns.
	entered := make(chan struct{})
	runDone := make(chan error, 1)
	go func() {
		_, err := eng.RunTask(ctx, "tsk-live-apr", func(turnCtx context.Context, tc *TaskContext) (any, error) {
			dec, err := tc.RequestApproval(turnCtx, 2, ApprovalRequest{ID: "apr-live", ToolName: "bash", Summary: "echo hi"})
			if err != nil {
				return nil, err
			}
			if !dec.Approved {
				return nil, errors.New("expected approved")
			}
			return "ok", nil
		}, WithApprovalHandler(func(hCtx context.Context, _ string, _ ApprovalRequest) (ApprovalDecision, error) {
			close(entered)
			<-hCtx.Done()
			return ApprovalDecision{}, hCtx.Err()
		}))
		runDone <- err
	}()
	<-entered
	if err := eng.SubmitApproval(ctx, "tsk-live-apr", 2, ApprovalDecision{Approved: true, Decision: "allow_once", DecidedBy: "web"}); err != nil {
		t.Fatalf("live SubmitApproval: %v", err)
	}
	// Immediately after SubmitApproval returns nil, EventApprovalResolved MUST already be persisted.
	liveSnap, err := eng.Inspect(ctx, "tsk-live-apr")
	if err != nil {
		t.Fatalf("Inspect live approval: %v", err)
	}
	if dec, ok := liveSnap.Approvals[2]; !ok || !dec.Approved {
		t.Fatalf("expected ApprovalDecision durably persisted before SubmitApproval returned, got %+v", liveSnap.Approvals)
	}
	if err := <-runDone; err != nil {
		t.Fatalf("live RunTask failed: %v", err)
	}

	// 2. Concurrent race between turn cancel and SubmitApproval must NEVER drop the decision.
	for i := 0; i < 20; i++ {
		taskID := fmt.Sprintf("tsk-apr-race-%d", i)
		waiting := make(chan struct{})
		turnCtx, cancelTurn := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = eng.RunTask(turnCtx, taskID, func(tCtx context.Context, tc *TaskContext) (any, error) {
				_, err := tc.RequestApproval(tCtx, 2, ApprovalRequest{ID: "apr-r", ToolName: "bash"})
				return nil, err
			}, WithApprovalHandler(func(hCtx context.Context, _ string, _ ApprovalRequest) (ApprovalDecision, error) {
				close(waiting)
				<-hCtx.Done()
				return ApprovalDecision{}, hCtx.Err()
			}))
		}()
		<-waiting

		// Race cancelTurn() and SubmitApproval() concurrently!
		var wg sync.WaitGroup
		wg.Add(2)
		var submitErr error
		go func() {
			defer wg.Done()
			cancelTurn()
		}()
		go func() {
			defer wg.Done()
			submitErr = eng.SubmitApproval(ctx, taskID, 2, ApprovalDecision{
				Approved:  true,
				Decision:  "allow_once",
				DecidedBy: "mobile",
			})
		}()
		wg.Wait()
		<-done

		if submitErr != nil {
			t.Fatalf("iter %d: SubmitApproval failed during cancel race: %v", i, submitErr)
		}
		snap, err := eng.Inspect(ctx, taskID)
		if err != nil {
			t.Fatalf("iter %d: Inspect: %v", i, err)
		}
		if dec, ok := snap.Approvals[2]; !ok || !dec.Approved {
			t.Fatalf("iter %d: SubmitApproval returned nil but dropped approval decision (approvals=%+v, state=%s)", i, snap.Approvals, snap.State)
		}
	}
}
