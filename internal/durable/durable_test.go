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

func newFakeClock(start time.Time) *fakeClock { return &fakeClock{cur: start.UTC()} }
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
	m.streams[streamID] = append(m.streams[streamID], EventLogEntry{StreamID: streamID, Kind: kind, Payload: cp, Timestamp: time.Now().UTC()})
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
	valid := [][2]TaskState{{"", StateQueued}, {StateQueued, StatePlaced}, {StateQueued, StateRunning}, {StatePlaced, StateRunning}, {StateRunning, StateAwaitingApproval}, {StateAwaitingApproval, StateResuming}, {StateResuming, StateResuming}, {StateResuming, StateRunning}, {StateRunning, StateCompleted}, {StateRunning, StateFailed}, {StateRunning, StateCancelled}, {StateAwaitingApproval, StateCancelled}, {StateResuming, StateAwaitingApproval}, {StateResuming, StateCompleted}}
	for _, tc := range valid {
		tbLazyF(t, !CanTransition(tc[0], tc[1]), "expected CanTransition(%q, %q) == true", func() []any { return []any{tc[0], tc[1]} })
	}
	invalid := [][2]TaskState{{"", StateRunning}, {StateCompleted, StateRunning}, {StateCompleted, StateResuming}, {StateFailed, StateResuming}, {StateFailed, StateCompleted}, {StateCancelled, StateRunning}, {StateCancelled, StateResuming}, {StateQueued, StateCompleted}, {StatePlaced, StateAwaitingApproval}, {StateRunning, StateQueued}, {StateRunning, TaskState("bogus")}}
	for _, tc := range invalid {
		tbLazyF(t, CanTransition(tc[0], tc[1]), "expected CanTransition(%q, %q) == false", func() []any { return []any{tc[0], tc[1]} })
	}
}
func TestDurableFullLifecycleAndIdempotentReplay(t *testing.T) {
	t.Parallel()
	ctx, dbPath := context.Background(), filepath.Join(t.TempDir(), "durable.db")
	store, err := OpenSQLiteStepStore(dbPath)
	tbFailIf(t, err != nil, "OpenSQLiteStepStore: %v", err)
	defer store.Close()
	eng := NewEngine(store, EngineOptions{OwnerPeer: "peer-primary", LeaseTTL: 5 * time.Second, HeartbeatInterval: 200 * time.Millisecond})
	snap, err := eng.CreateTask(ctx, "tsk-life", map[string]string{"prompt": "refactor"})
	tbFailIf(t, err != nil, "CreateTask: %v", err)
	tbFailIf(t, snap.State != StateQueued, "state = %q, want %q", snap.State, StateQueued)
	snap, err = eng.PlaceTask(ctx, "tsk-life", PlacementMeta{Mode: "local_same_peer", BrainPeerID: "peer-primary", HandsPeerID: "peer-primary", Harness: "codex"})
	tbFailIf(t, err != nil, "PlaceTask: %v", err)
	tbFailIf(t, snap.State != StatePlaced || snap.Placement == nil || snap.Placement.BrainPeerID != "peer-primary", "unexpected placed snapshot: %+v", snap)
	var step1Runs, step2Runs atomic.Int32
	finalSnap, err := eng.RunTask(ctx, "tsk-life", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		r1, err := tc.RunStep(turnCtx, 1, "read_repo", func(context.Context) (any, error) {
			step1Runs.Add(1)
			return map[string]int{"files": 42}, nil
		})
		if err != nil {
			return nil, err
		}
		tbFailIf(t, r1.Replayed, "expected step 1 initial run to have Replayed=false")
		r1Again, err := eng.RunStep(turnCtx, tc.TaskID(), 1, "read_repo", func(context.Context) (any, error) {
			step1Runs.Add(1)
			return map[string]int{"files": 999}, nil
		})
		if err != nil {
			return nil, err
		}
		tbFailIf(t, !r1Again.Replayed, "expected repeated RunStep(1) to return cached Replayed=true")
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
	tbFailIf(t, err != nil, "RunTask: %v", err)
	tbFailIf(t, finalSnap.State != StateCompleted || finalSnap.LeaseEpoch != 1, "unexpected final snapshot: %+v", finalSnap)
	tbLazyF(t, step1Runs.Load() != 1 || step2Runs.Load() != 1, "side effects ran wrong number of times: step1=%d step2=%d", func() []any { return []any{step1Runs.Load(), step2Runs.Load()} })
	var resumedRuns atomic.Int32
	resumedSnap, err := eng.ResumeTask(ctx, "tsk-life", func(context.Context, *TaskContext) (any, error) {
		resumedRuns.Add(1)
		return nil, nil
	})
	tbFailIf(t, err != nil, "ResumeTask on completed task: %v", err)
	tbLazyF(t, resumedSnap.State != StateCompleted || resumedRuns.Load() != 0, "expected completed task not to re-run, snap=%+v runs=%d", func() []any { return []any{resumedSnap, resumedRuns.Load()} })
}
func TestDurableMidTurnDisconnectAndProcessRestartRecovery(t *testing.T) {
	t.Parallel()
	dbPath, clk := filepath.Join(t.TempDir(), "crash-recovery.db"), newFakeClock(time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC))
	store1, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(1): %v", err)
	eng1 := NewEngine(store1, EngineOptions{OwnerPeer: "laptop-1", LeaseTTL: 30 * time.Second, HeartbeatInterval: 10 * time.Second, Clock: clk.Now})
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
			if s3Started.Load() == 1 {
				return nil, context.Canceled
			}
			s3Completed.Add(1)
			return map[string]string{"status": "patched"}, nil
		})
		if err != nil {
			return nil, err
		}
		return map[string]json.RawMessage{"s1": r1.Output, "s2": r2.Output, "s3": r3.Output}, nil
	}
	tbMustf(t, tbDrop1(eng1.CreateTask(context.Background(), "tsk-crash", nil)), "CreateTask: %v")
	tbMustf(t, tbDrop1(eng1.PlaceTask(context.Background(), "tsk-crash", PlacementMeta{Mode: "split_git_sync", BrainPeerID: "laptop-1", HandsPeerID: "desktop-1"})), "PlaceTask: %v")
	turnCtx1, cancel1 := context.WithCancel(context.Background())
	_, runErr := eng1.RunTask(turnCtx1, "tsk-crash", func(ctx context.Context, tc *TaskContext) (any, error) { return workflow(ctx, tc) })
	cancel1()
	tbFailIf(t, !errors.Is(runErr, context.Canceled), "expected context.Canceled on simulated disconnect, got %v", runErr)
	tbMustf(t, store1.Close(), "close store1: %v")
	store2 := tbVal(OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now)))(t, "OpenSQLiteStepStore(2): %v")
	defer store2.Close()
	eng2 := NewEngine(store2, EngineOptions{OwnerPeer: "desktop-1", LeaseTTL: 30 * time.Second, HeartbeatInterval: 10 * time.Second, Clock: clk.Now})
	midSnap := tbVal(eng2.Inspect(context.Background(), "tsk-crash"))(t, "Inspect after restart: %v")
	tbFailIf(t, midSnap.State != StateRunning, "expected non-terminal state %q after mid-turn disconnect, got %q", StateRunning, midSnap.State)
	tbLazyF(t, len(midSnap.CompletedSteps) != 2, "expected 2 completed steps before crash, got %d", func() []any { return []any{len(midSnap.CompletedSteps)} })
	if _, incomplete := midSnap.StartedSteps[3]; !incomplete {
		t.Fatalf("expected step 3 to be recorded as interrupted/started, got %+v", midSnap.StartedSteps)
	}
	finalSnap := tbVal(eng2.ResumeTask(context.Background(), "tsk-crash", workflow))(t, "ResumeTask after restart: %v")
	tbFailIf(t, finalSnap.State != StateCompleted, "final state = %q, want %q", finalSnap.State, StateCompleted)
	tbFailIf(t, finalSnap.LeaseEpoch != 2, "expected monotonic LeaseEpoch=2 on resume, got %d", finalSnap.LeaseEpoch)
	tbLazyF(t, s1Count.Load() != 1 || s2Count.Load() != 1, "idempotency violated: step1=%d step2=%d (want 1 each)", func() []any { return []any{s1Count.Load(), s2Count.Load()} })
	tbLazyF(t, s3Started.Load() != 2 || s3Completed.Load() != 1, "expected step 3 retried after mid-step disconnect (started=2, completed=1), got started=%d completed=%d", func() []any { return []any{s3Started.Load(), s3Completed.Load()} })
}
func TestDurableHardCrashUnreleasedLeaseExpiryAndStaleLeaseFencing(t *testing.T) {
	t.Parallel()
	ctx, dbPath, clk := context.Background(), filepath.Join(t.TempDir(), "fencing.db"), newFakeClock(time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC))
	storeA, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(A): %v", err)
	defer storeA.Close()
	storeB, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(B): %v", err)
	defer storeB.Close()
	engA, engB := NewEngine(storeA, EngineOptions{OwnerPeer: "peer-a", LeaseTTL: 10 * time.Second, Clock: clk.Now}), NewEngine(storeB, EngineOptions{OwnerPeer: "peer-b", LeaseTTL: 10 * time.Second, Clock: clk.Now})
	tbMustf(t, tbDrop1(engA.CreateTask(ctx, "tsk-fence", nil)), "CreateTask: %v")
	leaseA, err := storeA.AcquireLease(ctx, "tsk-fence", "peer-a", 10*time.Second)
	tbFailIf(t, err != nil || leaseA.Epoch != 1, "AcquireLease(A): lease=%+v err=%v", leaseA, err)
	tbMustf(t, storeA.AppendStep(ctx, StepRecord{TaskID: "tsk-fence", EventKind: EventTaskStateChanged, State: StateRunning, LeaseEpoch: leaseA.Epoch, OwnerPeer: "peer-a"}), "AppendStep(Running): %v")
	var step1Execs, step2Execs atomic.Int32
	ctxA := WithLease(ctx, leaseA)
	if _, err := engA.RunStep(ctxA, "tsk-fence", 1, "side_effect_1", func(context.Context) (any, error) {
		step1Execs.Add(1)
		return "done-1", nil
	}); err != nil {
		t.Fatalf("Peer A RunStep(1): %v", err)
	}
	if _, err := storeB.AcquireLease(ctx, "tsk-fence", "peer-b", 10*time.Second); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("expected ErrLeaseHeld before TTL expiry, got %v", err)
	}
	clk.Advance(11 * time.Second)
	if _, err := storeA.RenewLease(ctx, leaseA, 10*time.Second); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected ErrStaleLease renewing expired lease A, got %v", err)
	}
	finalSnap, err := engB.ResumeTask(ctx, "tsk-fence", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		if tc.Lease().Epoch != 2 {
			return nil, fmt.Errorf("expected epoch 2, got %d", tc.Lease().Epoch)
		}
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
		if _, err := tc.RunStep(turnCtx, 2, "side_effect_2", func(context.Context) (any, error) {
			step2Execs.Add(1)
			return "done-2", nil
		}); err != nil {
			return nil, err
		}
		return "completed-by-peer-b", nil
	})
	tbFailIf(t, err != nil, "Peer B ResumeTask: %v", err)
	tbFailIf(t, finalSnap.State != StateCompleted || finalSnap.LeaseEpoch != 2, "unexpected final snap: %+v", finalSnap)
	tbLazyF(t, step1Execs.Load() != 1 || step2Execs.Load() != 1, "expected step1=1 step2=1, got %d, %d", func() []any { return []any{step1Execs.Load(), step2Execs.Load()} })
	if err := storeA.AppendStep(ctx, StepRecord{TaskID: "tsk-fence", EventKind: EventStepStarted, StepSeq: 99, LeaseEpoch: leaseA.Epoch, OwnerPeer: "peer-a"}); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected stale AppendStep to return ErrStaleLease, got %v", err)
	}
	if _, err := engA.RunStep(ctxA, "tsk-fence", 3, "stale_step", func(context.Context) (any, error) {
		t.Errorf("stale writer step function must never execute")
		return nil, nil
	}); !errors.Is(err, ErrStaleLease) {
		t.Fatalf("expected stale RunStep to return ErrStaleLease, got %v", err)
	}
	if _, err := engA.RunStep(ctxA, "tsk-fence", 1, "side_effect_1", func(context.Context) (any, error) { return nil, nil }); !errors.Is(err, ErrStaleLease) {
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
	tbFailIf(t, err != nil, "OpenSQLiteStepStore: %v", err)
	defer store.Close()
	engA, engB, started, errCh := NewEngine(store, EngineOptions{OwnerPeer: "peer-a", LeaseTTL: 2 * time.Second, HeartbeatInterval: 20 * time.Millisecond}), NewEngine(store, EngineOptions{OwnerPeer: "peer-b", LeaseTTL: 2 * time.Second, HeartbeatInterval: 20 * time.Millisecond}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := engA.RunTask(ctx, "tsk-hb", func(turnCtx context.Context, tc *TaskContext) (any, error) {
			close(started)
			<-turnCtx.Done()
			return nil, context.Cause(turnCtx)
		})
		errCh <- err
	}()
	<-started
	tbMustf(t, tbDrop1(engB.CancelTask(ctx, "tsk-hb", "operator cancelled")), "CancelTask: %v")
	select {
	case runErr := <-errCh:
		tbFailIf(t, !errors.Is(runErr, ErrStaleLease), "expected Peer A turn to be fenced with ErrStaleLease, got %v", runErr)
	case <-time.After(3 * time.Second):
		t.Fatal("Peer A turn was not cancelled after lease epoch takeover")
	}
	snap := tbVal(engB.Inspect(ctx, "tsk-hb"))(t, "Inspect: %v")
	tbFailIf(t, snap.State != StateCancelled || snap.Error != "operator cancelled", "expected StateCancelled preserved, got %+v", snap)
}
func TestDurableApprovalPauseInterruptAndRePromptOnResume(t *testing.T) {
	t.Parallel()
	dbPath, clk := filepath.Join(t.TempDir(), "approval.db"), newFakeClock(time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC))
	store1, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(1): %v", err)
	eng1 := NewEngine(store1, EngineOptions{OwnerPeer: "peer-1", LeaseTTL: 30 * time.Second, HeartbeatInterval: 10 * time.Second, Clock: clk.Now})
	var preStepRuns, postStepRuns, promptAttempts atomic.Int32
	var lastPromptReq ApprovalRequest
	var promptMu sync.Mutex
	approvalReq := ApprovalRequest{ID: "apr-shell-1", ToolName: "bash", Summary: "rm -rf build/cache", Arguments: map[string]any{"command": "rm -rf build/cache"}}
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
	tbMustf(t, tbDrop1(eng1.CreateTask(context.Background(), "tsk-apr", nil)), "CreateTask: %v")
	runCtx1, cancel1 := context.WithCancel(context.Background())
	_, err = eng1.RunTask(
		runCtx1, "tsk-apr", workflow,
		WithApprovalHandler(func(hCtx context.Context, taskID string, req ApprovalRequest) (ApprovalDecision, error) {
			promptAttempts.Add(1)
			cancel1()
			<-hCtx.Done()
			return ApprovalDecision{}, hCtx.Err()
		}),
	)
	tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled during approval pause, got %v", err)
	tbMustf(t, store1.Close(), "close store1: %v")
	store2, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(2): %v", err)
	defer store2.Close()
	eng2 := NewEngine(store2, EngineOptions{OwnerPeer: "peer-2", LeaseTTL: 30 * time.Second, HeartbeatInterval: 10 * time.Second, Clock: clk.Now})
	pausedSnap, err := eng2.Inspect(context.Background(), "tsk-apr")
	tbFailIf(t, err != nil, "Inspect paused task: %v", err)
	tbFailIf(t, pausedSnap.State != StateAwaitingApproval, "expected state %q after interrupt, got %q", StateAwaitingApproval, pausedSnap.State)
	tbFailIf(t, pausedSnap.PendingApproval == nil || pausedSnap.PendingApproval.StepSeq != 2 || pausedSnap.PendingApproval.Request.ID != "apr-shell-1", "unexpected pending approval: %+v", pausedSnap.PendingApproval)
	finalSnap, err := eng2.ResumeTask(
		context.Background(), "tsk-apr", workflow,
		WithApprovalHandler(func(_ context.Context, taskID string, req ApprovalRequest) (ApprovalDecision, error) {
			promptAttempts.Add(1)
			promptMu.Lock()
			lastPromptReq = req
			promptMu.Unlock()
			return ApprovalDecision{RequestID: req.ID, Approved: true, Decision: "allow_once", DecidedBy: "user-mobile"}, nil
		}),
	)
	tbFailIf(t, err != nil, "ResumeTask after approval interrupt: %v", err)
	tbFailIf(t, finalSnap.State != StateCompleted, "final state = %q, want %q", finalSnap.State, StateCompleted)
	tbFailIf(t, finalSnap.PendingApproval != nil, "expected PendingApproval cleared after resolution, got %+v", finalSnap.PendingApproval)
	tbLazyF(t, preStepRuns.Load() != 1, "expected step 1 to run strictly once across pause+resume, got %d", func() []any { return []any{preStepRuns.Load()} })
	tbLazyF(t, postStepRuns.Load() != 1, "expected step 3 to run strictly once after approval, got %d", func() []any { return []any{postStepRuns.Load()} })
	tbLazyF(t, promptAttempts.Load() != 2, "expected exactly 2 approval prompts (1 interrupted + 1 re-prompt on resume), got %d", func() []any { return []any{promptAttempts.Load()} })
	promptMu.Lock()
	gotReq := lastPromptReq
	promptMu.Unlock()
	tbFailIf(t, gotReq.ToolName != "bash" || gotReq.Summary != "rm -rf build/cache", "re-prompted request mismatch: %+v", gotReq)
}
func TestDurableExternalSubmitApprovalWhilePaused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	tbFailIf(t, err != nil, "OpenSQLiteStepStore: %v", err)
	defer store.Close()
	eng := NewEngine(store, EngineOptions{OwnerPeer: "peer-1", LeaseTTL: 10 * time.Second, HeartbeatInterval: 2 * time.Second})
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
	c1, cancel1 := context.WithCancel(ctx)
	_, err = eng.RunTask(
		c1, "tsk-ext-apr", workflow,
		WithApprovalHandler(func(hCtx context.Context, _ string, _ ApprovalRequest) (ApprovalDecision, error) {
			cancel1()
			<-hCtx.Done()
			return ApprovalDecision{}, hCtx.Err()
		}),
	)
	tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
	tbMustf(t, eng.SubmitApproval(ctx, "tsk-ext-apr", 2, ApprovalDecision{Approved: false, Decision: "reject", Reason: "not now", DecidedBy: "iphone"}), "SubmitApproval: %v")
	snap, err := eng.ResumeTask(ctx, "tsk-ext-apr", workflow, WithApprovalHandler(func(context.Context, string, ApprovalRequest) (ApprovalDecision, error) {
		resumePromptCount.Add(1)
		return ApprovalDecision{Approved: true}, nil
	}))
	tbFailIf(t, err != nil, "ResumeTask: %v", err)
	tbFailIf(t, snap.State != StateCompleted, "state = %q, want %q", snap.State, StateCompleted)
	tbLazyF(t, resumePromptCount.Load() != 0, "expected 0 re-prompts after external SubmitApproval, got %d", func() []any { return []any{resumePromptCount.Load()} })
	tbLazyF(t, step1Count.Load() != 1 || step3Count.Load() != 0, "unexpected side effect counts: step1=%d step3=%d", func() []any { return []any{step1Count.Load(), step3Count.Load()} })
	var out string
	if err := json.Unmarshal(snap.Output, &out); err != nil || out != "rejected:not now" {
		t.Fatalf("unexpected output: %s err=%v", string(snap.Output), err)
	}
}
func TestDurableConcurrentLeaseContentionRace(t *testing.T) {
	t.Parallel()
	ctx, dbPath := context.Background(), filepath.Join(t.TempDir(), "race.db")
	store1, err := OpenSQLiteStepStore(dbPath)
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(1): %v", err)
	defer store1.Close()
	store2, err := OpenSQLiteStepStore(dbPath)
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(2): %v", err)
	defer store2.Close()
	engInit := NewEngine(store1, EngineOptions{OwnerPeer: "init"})
	tbMustf(t, tbDrop1(engInit.CreateTask(ctx, "tsk-race", nil)), "CreateTask: %v")
	const workers = 10
	var wg sync.WaitGroup
	var mu sync.Mutex
	var epochsSeen = make(map[uint64]bool)
	var sideEffectRuns, wins atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		idx, st := i, store1
		tbIf(idx%2 == 1, func() { st = store2 })
		go func() {
			defer wg.Done()
			peer := fmt.Sprintf("peer-%d", idx)
			lease, err := st.AcquireLease(ctx, "tsk-race", peer, 5*time.Second)
			if err != nil {
				tbErrIf(t, !errors.Is(err, ErrLeaseHeld), "worker %s unexpected AcquireLease err: %v", peer, err)
				return
			}
			wins.Add(1)
			mu.Lock()
			tbLazyErrF(t, epochsSeen[lease.Epoch], "duplicate lease epoch %d granted", func() []any { return []any{lease.Epoch} })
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
	tbFailNowIf(t, wins.Load() == 0, "expected at least one worker to acquire lease")
	tbLazyF(t, sideEffectRuns.Load() != 1, "expected idempotent step 1 to execute strictly once across %d winning epochs, got %d", func() []any { return []any{wins.Load(), sideEffectRuns.Load()} })
}
func TestEventLogStepStoreAndMirroredStepLog(t *testing.T) {
	t.Parallel()
	ctx, clk := context.Background(), newFakeClock(time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC))
	t.Run("EventLogStepStore full lifecycle and fencing", func(t *testing.T) {
		t.Parallel()
		sink := newMemEventLogSink()
		elStore := NewEventLogStepStore(sink, WithEventLogClock(clk.Now))
		eng := NewEngine(elStore, EngineOptions{OwnerPeer: "peer-el-1", LeaseTTL: 10 * time.Second, HeartbeatInterval: 3 * time.Second, Clock: clk.Now})
		var step1Runs atomic.Int32
		tbMustf(t, tbDrop1(eng.CreateTask(ctx, "tsk-el", map[string]string{"k": "v"})), "CreateTask: %v")
		l1, err := elStore.AcquireLease(ctx, "tsk-el", "peer-el-1", 10*time.Second)
		tbFailIf(t, err != nil || l1.Epoch != 1, "AcquireLease: %+v err=%v", l1, err)
		tbMustf(t, elStore.AppendStep(ctx, StepRecord{TaskID: "tsk-el", EventKind: EventTaskStateChanged, State: StateRunning, LeaseEpoch: l1.Epoch, OwnerPeer: "peer-el-1"}), "AppendStep(Running): %v")
		if _, err := eng.RunStep(WithLease(ctx, l1), "tsk-el", 1, "work", func(context.Context) (any, error) {
			step1Runs.Add(1)
			return "step1-ok", nil
		}); err != nil {
			t.Fatalf("RunStep(1): %v", err)
		}
		clk.Advance(15 * time.Second)
		eng2 := NewEngine(elStore, EngineOptions{OwnerPeer: "peer-el-2", LeaseTTL: 10 * time.Second, HeartbeatInterval: 3 * time.Second, Clock: clk.Now})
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
		tbFailIf(t, err != nil, "ResumeTask: %v", err)
		tbLazyF(t, snap.State != StateCompleted || snap.LeaseEpoch != 2 || step1Runs.Load() != 1, "unexpected snap=%+v step1Runs=%d", func() []any { return []any{snap, step1Runs.Load()} })
		if err := elStore.AppendStep(ctx, StepRecord{TaskID: "tsk-el", EventKind: EventStepStarted, StepSeq: 2, LeaseEpoch: l1.Epoch, OwnerPeer: "peer-el-1"}); !errors.Is(err, ErrStaleLease) {
			t.Fatalf("expected ErrStaleLease on stale EventLogStepStore write, got %v", err)
		}
		entries, err := sink.ReadStream(ctx, "task:tsk-el")
		tbFailIf(t, err != nil || len(entries) == 0, "expected durable entries in stream task:tsk-el, got %d err=%v", len(entries), err)
	})
	t.Run("MirroredStepLog mirrors SQLite commits into EventLogSink", func(t *testing.T) {
		t.Parallel()
		mirrorClk := newFakeClock(time.Date(2026, 12, 13, 5, 30, 0, 0, time.UTC))
		sqlStore, err := OpenSQLiteStepStore(":memory:", WithSQLiteClock(mirrorClk.Now))
		tbFailIf(t, err != nil, "OpenSQLiteStepStore: %v", err)
		defer sqlStore.Close()
		sink := newMemEventLogSink()
		mirrored := NewMirroredStepLog(sqlStore, sink, "")
		eng := NewEngine(mirrored, EngineOptions{OwnerPeer: "peer-m", Clock: mirrorClk.Now})
		snap, err := eng.RunTask(ctx, "tsk-mirror", func(turnCtx context.Context, tc *TaskContext) (any, error) {
			if _, err := tc.RunStep(turnCtx, 1, "compute", func(context.Context) (any, error) { return 123, nil }); err != nil {
				return nil, err
			}
			return "mirrored-ok", nil
		})
		tbFailIf(t, err != nil || snap.State != StateCompleted, "RunTask mirrored: snap=%+v err=%v", snap, err)
		entries, foundLease := tbVal(sink.ReadStream(ctx, "task:tsk-mirror"))(t, "ReadStream: %v"), false
		for _, e := range entries {
			if e.Kind != EventLogKindLease {
				continue
			}
			var env leaseEnvelope
			tbMustf(t, json.Unmarshal(e.Payload, &env), "unmarshal lease envelope: %v")
			foundLease = true
			tbLazyF(t, !env.UpdatedAt.Equal(mirrorClk.Now()), "mirrored lease UpdatedAt = %v, want deterministic clock %v", func() []any { return []any{env.UpdatedAt, mirrorClk.Now()} })
		}
		tbFailNowIf(t, !foundLease, "expected mirrored durable.lease entry in EventLogSink")
		replicaStore := NewEventLogStepStore(sink)
		replicaSteps := tbVal(replicaStore.LoadSteps(ctx, "tsk-mirror"))(t, "replica LoadSteps: %v")
		replicaSnap := tbVal(Replay("tsk-mirror", replicaSteps))(t, "replica Replay: %v")
		tbFailIf(t, replicaSnap.State != StateCompleted || len(replicaSnap.CompletedSteps) != 1, "replica snapshot mismatch: %+v", replicaSnap)
	})
}
func TestDurableHeartbeatKeepsLeaseAlivePastTTL(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	tbFailIf(t, err != nil, "OpenSQLiteStepStore: %v", err)
	defer store.Close()
	eng := NewEngine(store, EngineOptions{OwnerPeer: "peer-hb", LeaseTTL: 150 * time.Millisecond, HeartbeatInterval: 30 * time.Millisecond})
	snap, err := eng.RunTask(ctx, "tsk-long", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		res, err := tc.RunStep(turnCtx, 1, "slow_work", func(stepCtx context.Context) (any, error) {
			select {
			case <-time.After(320 * time.Millisecond):
			case <-stepCtx.Done():
				return nil, stepCtx.Err()
			}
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
	tbFailIf(t, err != nil, "RunTask failed despite active heartbeat: %v", err)
	tbFailIf(t, snap.State != StateCompleted || snap.LeaseEpoch != 1, "unexpected snap: %+v", snap)
}
func TestDurableFailureTerminalAndPersistedStepErrorReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	tbFailIf(t, err != nil, "OpenSQLiteStepStore: %v", err)
	defer store.Close()
	eng := NewEngine(store, EngineOptions{OwnerPeer: "peer-err"})
	snap, err := eng.RunTask(ctx, "tsk-fail", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		_, err := tc.RunStep(turnCtx, 1, "compile", func(context.Context) (any, error) { return nil, errors.New("syntax error on line 7") })
		return nil, err
	})
	tbFailIf(t, err == nil || snap == nil || snap.State != StateFailed, "expected StateFailed, snap=%+v err=%v", snap, err)
	if _, err := eng.ResumeTask(ctx, "tsk-fail", func(context.Context, *TaskContext) (any, error) {
		t.Fatal("failed terminal task must not resume")
		return nil, nil
	}); !errors.Is(err, ErrTaskTerminal) {
		t.Fatalf("expected ErrTaskTerminal on ResumeTask of failed task, got %v", err)
	}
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
		cancel1()
		_, err := tc.RunStep(turnCtx, 2, "fallback", func(sCtx context.Context) (any, error) { return nil, sCtx.Err() })
		return nil, err
	})
	tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
	resumed, err := eng.ResumeTask(ctx, "tsk-caught", func(turnCtx context.Context, tc *TaskContext) (any, error) {
		r1, stepErr := tc.RunStep(turnCtx, 1, "probe_optional", func(context.Context) (any, error) {
			flakyCalls.Add(1)
			return "should-not-run", nil
		})
		if stepErr == nil || !r1.Replayed {
			return nil, fmt.Errorf("expected replayed step 1 error, r1=%+v err=%v", r1, stepErr)
		}
		r2, err := tc.RunStep(turnCtx, 2, "fallback", func(context.Context) (any, error) { return "used-fallback", nil })
		if err != nil {
			return nil, err
		}
		return r2.Output, nil
	})
	tbFailIf(t, err != nil || resumed.State != StateCompleted, "ResumeTask caught error workflow failed: snap=%+v err=%v", resumed, err)
	tbLazyF(t, flakyCalls.Load() != 1, "expected failed step 1 to execute strictly once and replay its error, got %d", func() []any { return []any{flakyCalls.Load()} })
	ids, err := store.ListTaskIDs(ctx)
	tbFailIf(t, err != nil || len(ids) != 2 || ids[0] != "tsk-fail" || ids[1] != "tsk-caught", "ListTaskIDs = %v err=%v, want [tsk-fail tsk-caught]", ids, err)
}
func TestDurableCrashDuringStateResumingRecoversCleanly(t *testing.T) {
	t.Parallel()
	ctx, dbPath, clk := context.Background(), filepath.Join(t.TempDir(), "resuming-crash.db"), newFakeClock(time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC))
	store1, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(1): %v", err)
	eng1 := NewEngine(store1, EngineOptions{OwnerPeer: "peer-1", LeaseTTL: 10 * time.Second, Clock: clk.Now})
	tbMustf(t, tbDrop1(eng1.CreateTask(ctx, "tsk-resuming-crash", nil)), "CreateTask: %v")
	l1, err := store1.AcquireLease(ctx, "tsk-resuming-crash", "peer-1", 10*time.Second)
	tbFailIf(t, err != nil || l1.Epoch != 1, "AcquireLease(1): %+v err=%v", l1, err)
	tbMustf(t, store1.AppendStep(ctx, StepRecord{TaskID: "tsk-resuming-crash", EventKind: EventTaskStateChanged, State: StateRunning, LeaseEpoch: l1.Epoch, OwnerPeer: "peer-1"}), "AppendStep(Running): %v")
	var step1Runs, step2Runs atomic.Int32
	if _, err := eng1.RunStep(WithLease(ctx, l1), "tsk-resuming-crash", 1, "step1", func(context.Context) (any, error) {
		step1Runs.Add(1)
		return "s1-done", nil
	}); err != nil {
		t.Fatalf("RunStep(1): %v", err)
	}
	clk.Advance(15 * time.Second)
	l2, err := store1.AcquireLease(ctx, "tsk-resuming-crash", "peer-2", 10*time.Second)
	tbFailIf(t, err != nil || l2.Epoch != 2, "AcquireLease(2): %+v err=%v", l2, err)
	tbMustf(t, store1.AppendStep(ctx, StepRecord{TaskID: "tsk-resuming-crash", EventKind: EventTaskStateChanged, State: StateResuming, LeaseEpoch: l2.Epoch, OwnerPeer: "peer-2"}), "AppendStep(Resuming): %v")
	tbMustf(t, store1.Close(), "close store1: %v")
	clk.Advance(15 * time.Second)
	store3, err := OpenSQLiteStepStore(dbPath, WithSQLiteClock(clk.Now))
	tbFailIf(t, err != nil, "OpenSQLiteStepStore(3): %v", err)
	defer store3.Close()
	eng3 := NewEngine(store3, EngineOptions{OwnerPeer: "peer-3", LeaseTTL: 10 * time.Second, Clock: clk.Now})
	midSnap, err := eng3.Inspect(ctx, "tsk-resuming-crash")
	tbFailIf(t, err != nil || midSnap.State != StateResuming, "expected persisted StateResuming before Peer 3 resume, got snap=%+v err=%v", midSnap, err)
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
	tbFailIf(t, err != nil, "ResumeTask from StateResuming failed: %v", err)
	tbFailIf(t, finalSnap.State != StateCompleted || finalSnap.LeaseEpoch != 3, "expected StateCompleted at epoch 3, got %+v", finalSnap)
	tbLazyF(t, step1Runs.Load() != 1 || step2Runs.Load() != 1, "expected step1=1 step2=1, got %d, %d", func() []any { return []any{step1Runs.Load(), step2Runs.Load()} })
}
func TestDurableSubmitApprovalRaceNeverDropsDecision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenSQLiteStepStore(":memory:")
	tbFailIf(t, err != nil, "OpenSQLiteStepStore: %v", err)
	defer store.Close()
	eng, entered, runDone := NewEngine(store, EngineOptions{OwnerPeer: "peer-apr-race", LeaseTTL: 5 * time.Second, HeartbeatInterval: 200 * time.Millisecond}), make(chan struct{}), make(chan error, 1)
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
		},
			WithApprovalHandler(func(hCtx context.Context, _ string, _ ApprovalRequest) (ApprovalDecision, error) {
				close(entered)
				<-hCtx.Done()
				return ApprovalDecision{}, hCtx.Err()
			}),
		)
		runDone <- err
	}()
	<-entered
	tbMustf(t, eng.SubmitApproval(ctx, "tsk-live-apr", 2, ApprovalDecision{Approved: true, Decision: "allow_once", DecidedBy: "web"}), "live SubmitApproval: %v")
	liveSnap, err := eng.Inspect(ctx, "tsk-live-apr")
	tbFailIf(t, err != nil, "Inspect live approval: %v", err)
	if dec, ok := liveSnap.Approvals[2]; !ok || !dec.Approved {
		t.Fatalf("expected ApprovalDecision durably persisted before SubmitApproval returned, got %+v", liveSnap.Approvals)
	}
	tbMustf(t, <-runDone, "live RunTask failed: %v")
	for i := 0; i < 20; i++ {
		taskID, waiting := fmt.Sprintf("tsk-apr-race-%d", i), make(chan struct{})
		turnCtx, cancelTurn := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = eng.RunTask(turnCtx, taskID, func(tCtx context.Context, tc *TaskContext) (any, error) {
				_, err := tc.RequestApproval(tCtx, 2, ApprovalRequest{ID: "apr-r", ToolName: "bash"})
				return nil, err
			},
				WithApprovalHandler(func(hCtx context.Context, _ string, _ ApprovalRequest) (ApprovalDecision, error) {
					close(waiting)
					<-hCtx.Done()
					return ApprovalDecision{}, hCtx.Err()
				}),
			)
		}()
		<-waiting
		var wg sync.WaitGroup
		wg.Add(2)
		var submitErr error
		go func() {
			defer wg.Done()
			cancelTurn()
		}()
		go func() {
			defer wg.Done()
			submitErr = eng.SubmitApproval(ctx, taskID, 2, ApprovalDecision{Approved: true, Decision: "allow_once", DecidedBy: "mobile"})
		}()
		wg.Wait()
		<-done
		tbFailIf(t, submitErr != nil, "iter %d: SubmitApproval failed during cancel race: %v", i, submitErr)
		snap, err := eng.Inspect(ctx, taskID)
		tbFailIf(t, err != nil, "iter %d: Inspect: %v", i, err)
		if dec, ok := snap.Approvals[2]; !ok || !dec.Approved {
			t.Fatalf("iter %d: SubmitApproval returned nil but dropped approval decision (approvals=%+v, state=%s)", i, snap.Approvals, snap.State)
		}
	}
}
