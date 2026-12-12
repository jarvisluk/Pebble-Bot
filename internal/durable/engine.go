package durable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type leaseContextKey struct{}

// WithLease attaches an execution Lease to ctx so Engine.RunStep and
// Engine.RequestApproval fence writes under that lease's monotonic epoch.
func WithLease(ctx context.Context, lease Lease) context.Context {
	return context.WithValue(ctx, leaseContextKey{}, lease)
}

// LeaseFromContext extracts the execution Lease attached by WithLease or Engine.
func LeaseFromContext(ctx context.Context) (Lease, bool) {
	if ctx == nil {
		return Lease{}, false
	}
	lease, ok := ctx.Value(leaseContextKey{}).(Lease)
	return lease, ok && lease.Epoch > 0
}

// StepFunc executes one side-effecting step of a durable task and returns a
// JSON-serializable output value.
type StepFunc func(ctx context.Context) (any, error)

// ApprovalHandler prompts a human or policy engine to decide a pending approval.
type ApprovalHandler func(ctx context.Context, taskID string, req ApprovalRequest) (ApprovalDecision, error)

// TaskFunc implements a durable task/turn workflow that uses TaskContext or
// Engine.RunStep / Engine.RequestApproval to execute idempotent steps.
type TaskFunc func(ctx context.Context, tc *TaskContext) (any, error)

// EngineOptions configures a durable execution Engine.
type EngineOptions struct {
	OwnerPeer         string
	LeaseTTL          time.Duration
	HeartbeatInterval time.Duration
	Clock             func() time.Time
	ApprovalHandler   ApprovalHandler
}

// RunOption customizes a single RunTask or ResumeTask invocation.
type RunOption func(*runConfig)

type runConfig struct {
	approvalHandler ApprovalHandler
	forceTakeover   bool
	leaseTTL        time.Duration
}

// WithApprovalHandler overrides the approval handler for this turn or resume.
func WithApprovalHandler(h ApprovalHandler) RunOption {
	return func(c *runConfig) {
		c.approvalHandler = h
	}
}

// WithForceTakeover allows ResumeTask to force-bump the lease epoch if the
// underlying StepLog supports LeaseFencer (e.g. immediate restart after crash).
func WithForceTakeover() RunOption {
	return func(c *runConfig) {
		c.forceTakeover = true
	}
}

// WithTurnLeaseTTL overrides the lease TTL for a single turn execution.
func WithTurnLeaseTTL(ttl time.Duration) RunOption {
	return func(c *runConfig) {
		if ttl > 0 {
			c.leaseTTL = ttl
		}
	}
}

type approvalWaitKey struct {
	taskID  string
	stepSeq uint64
}

type approvalDelivery struct {
	decision ApprovalDecision
	ack      chan error
}

type approvalWaiter struct {
	ch   chan approvalDelivery
	done chan struct{}
}

type activeTurn struct {
	lease  Lease
	ctx    context.Context
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// TaskContext is passed to TaskFunc during RunTask and ResumeTask and provides
// ergonomic access to the active Lease, replayed snapshot, and step helpers.
type TaskContext struct {
	engine   *Engine
	taskID   string
	lease    Lease
	snapshot *TaskSnapshot
	handler  ApprovalHandler
}

// TaskID returns the durable task identifier.
func (tc *TaskContext) TaskID() string { return tc.taskID }

// Lease returns the active monotonic epoch lease held by this turn.
func (tc *TaskContext) Lease() Lease { return tc.lease }

// Snapshot returns the reconstructed task snapshot at the start of this turn/resume.
func (tc *TaskContext) Snapshot() *TaskSnapshot { return tc.snapshot }

// RunStep executes (or replays from cache) an idempotent step under this turn's lease.
func (tc *TaskContext) RunStep(ctx context.Context, stepSeq uint64, kind string, fn StepFunc) (StepResult, error) {
	return tc.engine.RunStep(WithLease(ctx, tc.lease), tc.taskID, stepSeq, kind, fn)
}

// RequestApproval pauses the task in AwaitingApproval until decided (or returns the
// cached ApprovalDecision if already resolved in the durable log).
func (tc *TaskContext) RequestApproval(ctx context.Context, stepSeq uint64, req ApprovalRequest) (ApprovalDecision, error) {
	return tc.engine.requestApprovalWithHandler(WithLease(ctx, tc.lease), tc.taskID, stepSeq, req, tc.handler)
}

// Engine coordinates durable task lifecycles, lease heartbeats, epoch fencing,
// idempotent step replay, approval pause/resume, and crash recovery.
type Engine struct {
	store             StepLog
	ownerPeer         string
	leaseTTL          time.Duration
	heartbeatInterval time.Duration
	clock             func() time.Time
	approvalHandler   ApprovalHandler

	mu              sync.Mutex
	activeTurns     map[string]*activeTurn
	approvalWaiters map[approvalWaitKey]*approvalWaiter
}

// NewEngine constructs a durable execution Engine backed by store.
func NewEngine(store StepLog, opts EngineOptions) *Engine {
	owner := strings.TrimSpace(opts.OwnerPeer)
	if owner == "" {
		owner = "local"
	}
	ttl := opts.LeaseTTL
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	hb := opts.HeartbeatInterval
	if hb <= 0 {
		hb = ttl / 3
		if hb <= 0 {
			hb = 10 * time.Millisecond
		}
	}
	clk := opts.Clock
	if clk == nil {
		clk = func() time.Time { return time.Now().UTC() }
	}
	return &Engine{
		store:             store,
		ownerPeer:         owner,
		leaseTTL:          ttl,
		heartbeatInterval: hb,
		clock:             clk,
		approvalHandler:   opts.ApprovalHandler,
		activeTurns:       make(map[string]*activeTurn),
		approvalWaiters:   make(map[approvalWaitKey]*approvalWaiter),
	}
}

func (e *Engine) now() time.Time {
	return e.clock().UTC()
}

// CreateTask initializes a new durable task in StateQueued.
func (e *Engine) CreateTask(ctx context.Context, taskID string, input any) (*TaskSnapshot, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	existing, err := e.store.LoadSteps(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrTaskExists, taskID)
	}
	payload, err := marshalStepPayload(input)
	if err != nil {
		return nil, fmt.Errorf("marshal task input: %w", err)
	}
	if err := e.store.AppendStep(ctx, StepRecord{
		TaskID:     taskID,
		EventKind:  EventTaskCreated,
		State:      StateQueued,
		LeaseEpoch: 0,
		OwnerPeer:  e.ownerPeer,
		Payload:    payload,
		CreatedAt:  e.now(),
	}); err != nil {
		return nil, err
	}
	return e.Inspect(ctx, taskID)
}

// PlaceTask transitions a Queued task into StatePlaced with placement metadata.
func (e *Engine) PlaceTask(ctx context.Context, taskID string, meta PlacementMeta) (*TaskSnapshot, error) {
	taskID = strings.TrimSpace(taskID)
	snap, err := e.Inspect(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if !CanTransition(snap.State, StatePlaced) {
		return nil, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, snap.State, StatePlaced)
	}
	payload, err := marshalStepPayload(meta)
	if err != nil {
		return nil, fmt.Errorf("marshal placement metadata: %w", err)
	}
	if err := e.store.AppendStep(ctx, StepRecord{
		TaskID:     taskID,
		EventKind:  EventTaskPlaced,
		State:      StatePlaced,
		LeaseEpoch: 0,
		OwnerPeer:  e.ownerPeer,
		Payload:    payload,
		CreatedAt:  e.now(),
	}); err != nil {
		return nil, err
	}
	return e.Inspect(ctx, taskID)
}

// Inspect loads and replays all persisted events for taskID into a TaskSnapshot.
func (e *Engine) Inspect(ctx context.Context, taskID string) (*TaskSnapshot, error) {
	steps, err := e.store.LoadSteps(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return Replay(taskID, steps)
}

// RunTask executes a queued or placed task under a newly acquired monotonic lease.
// If taskID does not yet exist, RunTask creates it in StateQueued first.
func (e *Engine) RunTask(ctx context.Context, taskID string, fn TaskFunc, opts ...RunOption) (*TaskSnapshot, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	if fn == nil {
		return nil, fmt.Errorf("task workflow function is required")
	}

	steps, err := e.store.LoadSteps(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if len(steps) == 0 {
		if _, err := e.CreateTask(ctx, taskID, nil); err != nil && !errors.Is(err, ErrTaskExists) {
			return nil, err
		}
	} else {
		snap, err := Replay(taskID, steps)
		if err != nil {
			return nil, err
		}
		if snap.State.IsTerminal() {
			return snap, fmt.Errorf("%w: task %q is %s", ErrTaskTerminal, taskID, snap.State)
		}
		if snap.State != StateQueued && snap.State != StatePlaced {
			return snap, fmt.Errorf("%w: task %q is in state %s (use ResumeTask)", ErrInvalidTransition, taskID, snap.State)
		}
	}

	return e.executeTask(ctx, taskID, fn, false, opts...)
}

// ResumeTask recovers a durable task from its persisted StepLog:
//   - Acquires a monotonically bumped LeaseEpoch (fencing out stale writers).
//   - Replays all persisted events to reconstruct exact turn state & step cache.
//   - If already Completed, returns the persisted snapshot without re-running fn.
//   - If Failed or Cancelled, returns ErrTaskTerminal.
//   - Transitions through StateResuming, re-prompts any pending approval if the
//     task was interrupted while AwaitingApproval, transitions to StateRunning,
//     and executes fn skipping already-completed steps via idempotency cache.
func (e *Engine) ResumeTask(ctx context.Context, taskID string, fn TaskFunc, opts ...RunOption) (*TaskSnapshot, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	snap, err := e.Inspect(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if snap.State == StateCompleted {
		return snap, nil
	}
	if snap.State.IsTerminal() {
		return snap, fmt.Errorf("%w: task %q is %s", ErrTaskTerminal, taskID, snap.State)
	}
	return e.executeTask(ctx, taskID, fn, true, opts...)
}

func (e *Engine) executeTask(ctx context.Context, taskID string, fn TaskFunc, isResume bool, opts ...RunOption) (*TaskSnapshot, error) {
	cfg := runConfig{
		approvalHandler: e.approvalHandler,
		leaseTTL:        e.leaseTTL,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var (
		lease Lease
		err   error
	)
	if cfg.forceTakeover {
		if f, ok := e.store.(LeaseFencer); ok {
			lease, err = f.ForceAcquireLease(ctx, taskID, e.ownerPeer, cfg.leaseTTL)
		} else {
			lease, err = e.store.AcquireLease(ctx, taskID, e.ownerPeer, cfg.leaseTTL)
		}
	} else {
		lease, err = e.store.AcquireLease(ctx, taskID, e.ownerPeer, cfg.leaseTTL)
	}
	if err != nil {
		return nil, err
	}

	turnCtx, cancelTurn := context.WithCancelCause(ctx)
	turnEntry := &activeTurn{
		lease:  lease,
		ctx:    turnCtx,
		cancel: cancelTurn,
		done:   make(chan struct{}),
	}
	e.registerActiveTurn(taskID, turnEntry)

	hbStop := make(chan struct{})
	var hbWG sync.WaitGroup
	var lostLeaseMu sync.Mutex
	var lostLease bool

	markLostLease := func() {
		lostLeaseMu.Lock()
		lostLease = true
		lostLeaseMu.Unlock()
	}
	isLostLease := func() bool {
		lostLeaseMu.Lock()
		defer lostLeaseMu.Unlock()
		return lostLease
	}

	hbWG.Add(1)
	go func() {
		defer hbWG.Done()
		ticker := time.NewTicker(e.heartbeatInterval)
		defer ticker.Stop()
		curLease := lease
		for {
			select {
			case <-hbStop:
				return
			case <-turnCtx.Done():
				return
			case <-ticker.C:
				renewed, rErr := e.store.RenewLease(turnCtx, curLease, cfg.leaseTTL)
				if rErr != nil {
					if errors.Is(rErr, ErrStaleLease) {
						markLostLease()
						cancelTurn(ErrStaleLease)
						return
					}
					if turnCtx.Err() != nil {
						return
					}
					continue
				}
				curLease = renewed
			}
		}
	}()

	defer func() {
		close(hbStop)
		cancelTurn(nil)
		hbWG.Wait()
		if !isLostLease() {
			relCtx, relCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = e.store.ReleaseLease(relCtx, lease)
			relCancel()
		}
		e.unregisterActiveTurn(taskID, turnEntry)
		close(turnEntry.done)
	}()

	// Replay AFTER acquiring lease to avoid TOCTOU with any prior epoch holder.
	snap, err := e.Inspect(turnCtx, taskID)
	if err != nil {
		return nil, err
	}
	if snap.State == StateCompleted {
		return snap, nil
	}
	if snap.State.IsTerminal() {
		return snap, fmt.Errorf("%w: task %q is %s", ErrTaskTerminal, taskID, snap.State)
	}

	if isResume {
		if !CanTransition(snap.State, StateResuming) {
			return snap, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, snap.State, StateResuming)
		}
		if err := e.appendStateChange(turnCtx, taskID, lease, StateResuming, nil, ""); err != nil {
			if errors.Is(err, ErrStaleLease) {
				markLostLease()
			}
			return nil, err
		}
		snap.State = StateResuming

		// If interrupted while awaiting approval, re-prompt the pending approval
		// before continuing workflow replay so the resolved decision is durably cached.
		if snap.PendingApproval != nil {
			pending := snap.PendingApproval
			if _, err := e.requestApprovalWithHandler(
				WithLease(turnCtx, lease),
				taskID,
				pending.StepSeq,
				pending.Request,
				cfg.approvalHandler,
			); err != nil {
				if errors.Is(err, ErrStaleLease) || errors.Is(context.Cause(turnCtx), ErrStaleLease) {
					markLostLease()
					return nil, ErrStaleLease
				}
				return e.safeInspect(taskID, snap), err
			}
			snap, err = e.Inspect(turnCtx, taskID)
			if err != nil {
				return nil, err
			}
		}
	}

	if snap.State != StateRunning {
		if !CanTransition(snap.State, StateRunning) {
			return snap, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, snap.State, StateRunning)
		}
		if err := e.appendStateChange(turnCtx, taskID, lease, StateRunning, nil, ""); err != nil {
			if errors.Is(err, ErrStaleLease) {
				markLostLease()
			}
			return nil, err
		}
		snap.State = StateRunning
	}

	if fn == nil {
		return e.Inspect(turnCtx, taskID)
	}

	leasedCtx := WithLease(turnCtx, lease)
	tc := &TaskContext{
		engine:   e,
		taskID:   taskID,
		lease:    lease,
		snapshot: snap,
		handler:  cfg.approvalHandler,
	}

	out, runErr := fn(leasedCtx, tc)
	if errors.Is(runErr, ErrStaleLease) || errors.Is(context.Cause(turnCtx), ErrStaleLease) {
		markLostLease()
		return nil, ErrStaleLease
	}

	// Disconnect / context cancellation leaves the task non-terminal so a later
	// ResumeTask can recover cleanly from the exact interruption point.
	if runErr != nil && (turnCtx.Err() != nil || errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded)) {
		return e.safeInspect(taskID, snap), runErr
	}

	if runErr != nil {
		if err := e.appendStateChange(turnCtx, taskID, lease, StateFailed, nil, runErr.Error()); err != nil {
			if errors.Is(err, ErrStaleLease) {
				markLostLease()
				return nil, ErrStaleLease
			}
			return nil, err
		}
		finalSnap := e.safeInspect(taskID, snap)
		return finalSnap, runErr
	}

	payload, err := marshalStepPayload(out)
	if err != nil {
		return nil, fmt.Errorf("marshal task output: %w", err)
	}
	if err := e.appendStateChange(turnCtx, taskID, lease, StateCompleted, payload, ""); err != nil {
		if errors.Is(err, ErrStaleLease) {
			markLostLease()
			return nil, ErrStaleLease
		}
		return nil, err
	}
	return e.Inspect(context.Background(), taskID)
}

// RunStep executes an idempotent step identified by (taskID, stepSeq).
// Before executing fn, RunStep checks the persisted StepLog:
//   - If (taskID, stepSeq) is already completed (StepStatusDone), returns the
//     cached StepResult with Replayed=true without executing fn.
//   - Otherwise persists StepStarted -> runs fn -> persists StepCompleted,
//     fencing every write with the caller's LeaseEpoch.
func (e *Engine) RunStep(ctx context.Context, taskID string, stepSeq uint64, kind string, fn StepFunc) (StepResult, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return StepResult{}, fmt.Errorf("task id is required")
	}
	if stepSeq == 0 {
		return StepResult{}, fmt.Errorf("step sequence must be greater than zero")
	}
	if fn == nil {
		return StepResult{}, fmt.Errorf("step function is required")
	}

	lease, err := e.resolveLease(ctx, taskID)
	if err != nil {
		return StepResult{}, err
	}
	if errors.Is(context.Cause(ctx), ErrStaleLease) {
		return StepResult{}, ErrStaleLease
	}
	if err := ctx.Err(); err != nil {
		return StepResult{}, err
	}
	if err := e.verifyLeaseFresh(ctx, lease); err != nil {
		return StepResult{}, err
	}

	steps, err := e.store.LoadSteps(ctx, taskID)
	if err != nil {
		return StepResult{}, err
	}
	if len(steps) > 0 {
		snap, rErr := Replay(taskID, steps)
		if rErr != nil {
			return StepResult{}, rErr
		}
		if cached, ok := snap.CompletedSteps[stepSeq]; ok {
			cached.Replayed = true
			if cached.Status == StepStatusFailed {
				return cached, errors.New(cached.Error)
			}
			return cached, nil
		}
	}

	idemKey := fmt.Sprintf("%s:%d", taskID, stepSeq)
	if err := e.store.AppendStep(ctx, StepRecord{
		TaskID:         taskID,
		StepSeq:        stepSeq,
		EventKind:      EventStepStarted,
		StepKind:       kind,
		Status:         StepStatusStarted,
		LeaseEpoch:     lease.Epoch,
		OwnerPeer:      lease.OwnerPeer,
		IdempotencyKey: idemKey,
		CreatedAt:      e.now(),
	}); err != nil {
		return StepResult{}, err
	}

	out, fnErr := fn(ctx)
	if errors.Is(fnErr, ErrStaleLease) || errors.Is(context.Cause(ctx), ErrStaleLease) {
		return StepResult{}, ErrStaleLease
	}
	if fnErr != nil && (ctx.Err() != nil || errors.Is(fnErr, context.Canceled) || errors.Is(fnErr, context.DeadlineExceeded)) {
		return StepResult{}, fnErr
	}

	if fnErr != nil {
		if err := e.store.AppendStep(ctx, StepRecord{
			TaskID:         taskID,
			StepSeq:        stepSeq,
			EventKind:      EventStepCompleted,
			StepKind:       kind,
			Status:         StepStatusFailed,
			LeaseEpoch:     lease.Epoch,
			OwnerPeer:      lease.OwnerPeer,
			IdempotencyKey: idemKey,
			Error:          fnErr.Error(),
			CreatedAt:      e.now(),
		}); err != nil {
			return StepResult{}, err
		}
		return StepResult{
			TaskID:     taskID,
			StepSeq:    stepSeq,
			Kind:       kind,
			Status:     StepStatusFailed,
			Error:      fnErr.Error(),
			Replayed:   false,
			LeaseEpoch: lease.Epoch,
		}, fnErr
	}

	payload, err := marshalStepPayload(out)
	if err != nil {
		return StepResult{}, fmt.Errorf("marshal step %d output: %w", stepSeq, err)
	}
	if err := e.store.AppendStep(ctx, StepRecord{
		TaskID:         taskID,
		StepSeq:        stepSeq,
		EventKind:      EventStepCompleted,
		StepKind:       kind,
		Status:         StepStatusDone,
		LeaseEpoch:     lease.Epoch,
		OwnerPeer:      lease.OwnerPeer,
		IdempotencyKey: idemKey,
		Payload:        payload,
		CreatedAt:      e.now(),
	}); err != nil {
		return StepResult{}, err
	}

	return StepResult{
		TaskID:     taskID,
		StepSeq:    stepSeq,
		Kind:       kind,
		Status:     StepStatusDone,
		Output:     payload,
		Replayed:   false,
		LeaseEpoch: lease.Epoch,
	}, nil
}

// RequestApproval pauses the durable task in StateAwaitingApproval and waits for
// an ApprovalDecision. If the approval for (taskID, stepSeq) was already resolved
// in the persisted log, returns the cached decision without re-prompting.
func (e *Engine) RequestApproval(ctx context.Context, taskID string, stepSeq uint64, req ApprovalRequest) (ApprovalDecision, error) {
	return e.requestApprovalWithHandler(ctx, taskID, stepSeq, req, e.approvalHandler)
}

func (e *Engine) requestApprovalWithHandler(ctx context.Context, taskID string, stepSeq uint64, req ApprovalRequest, handler ApprovalHandler) (ApprovalDecision, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return ApprovalDecision{}, fmt.Errorf("task id is required")
	}
	if stepSeq == 0 {
		return ApprovalDecision{}, fmt.Errorf("step sequence must be greater than zero")
	}
	if req.ID == "" {
		req.ID = fmt.Sprintf("apr-%s-%d", taskID, stepSeq)
	}

	lease, err := e.resolveLease(ctx, taskID)
	if err != nil {
		return ApprovalDecision{}, err
	}
	if errors.Is(context.Cause(ctx), ErrStaleLease) {
		return ApprovalDecision{}, ErrStaleLease
	}
	if err := e.verifyLeaseFresh(ctx, lease); err != nil {
		return ApprovalDecision{}, err
	}

	steps, err := e.store.LoadSteps(ctx, taskID)
	if err != nil {
		return ApprovalDecision{}, err
	}
	var alreadyRequested bool
	if len(steps) > 0 {
		snap, rErr := Replay(taskID, steps)
		if rErr != nil {
			return ApprovalDecision{}, rErr
		}
		if dec, ok := snap.Approvals[stepSeq]; ok {
			return dec, nil
		}
		if snap.PendingApproval != nil && snap.PendingApproval.StepSeq == stepSeq {
			alreadyRequested = true
			if req.ToolName == "" {
				req = snap.PendingApproval.Request
			}
		}
	}

	if !alreadyRequested {
		payload, err := marshalStepPayload(req)
		if err != nil {
			return ApprovalDecision{}, fmt.Errorf("marshal approval request: %w", err)
		}
		if err := e.store.AppendStep(ctx, StepRecord{
			TaskID:         taskID,
			StepSeq:        stepSeq,
			EventKind:      EventApprovalRequested,
			StepKind:       "approval",
			State:          StateAwaitingApproval,
			Status:         StepStatusStarted,
			LeaseEpoch:     lease.Epoch,
			OwnerPeer:      lease.OwnerPeer,
			IdempotencyKey: fmt.Sprintf("%s:approval:%d", taskID, stepSeq),
			Payload:        payload,
			CreatedAt:      e.now(),
		}); err != nil {
			return ApprovalDecision{}, err
		}
	} else {
		// Ensure state reflects AwaitingApproval while re-prompting on resume.
		if err := e.appendStateChange(ctx, taskID, lease, StateAwaitingApproval, nil, ""); err != nil {
			return ApprovalDecision{}, err
		}
	}

	// Register unbuffered local waiter so SubmitApproval performs a confirmed,
	// non-dropping handoff or cleanly falls back to durable persistence if this waiter exits.
	waitKey := approvalWaitKey{taskID: taskID, stepSeq: stepSeq}
	waiter := &approvalWaiter{
		ch:   make(chan approvalDelivery),
		done: make(chan struct{}),
	}
	e.mu.Lock()
	e.approvalWaiters[waitKey] = waiter
	e.mu.Unlock()

	var (
		deliveryAck chan error
		ackSent     bool
	)
	sendAck := func(ackErr error) {
		if deliveryAck != nil && !ackSent {
			ackSent = true
			deliveryAck <- ackErr
		}
	}
	defer func() {
		sendAck(errors.New("approval waiter exited before persisting decision"))
		e.mu.Lock()
		if e.approvalWaiters[waitKey] == waiter {
			delete(e.approvalWaiters, waitKey)
		}
		e.mu.Unlock()
		close(waiter.done)
	}()

	var dec ApprovalDecision
	if handler != nil {
		type handlerOutcome struct {
			dec ApprovalDecision
			err error
		}
		hCtx, hCancel := context.WithCancel(ctx)
		defer hCancel()
		hCh := make(chan handlerOutcome, 1)
		go func() {
			d, hErr := handler(hCtx, taskID, req)
			hCh <- handlerOutcome{dec: d, err: hErr}
		}()
		select {
		case res := <-hCh:
			if res.err != nil {
				return ApprovalDecision{}, res.err
			}
			dec = res.dec
		case ext := <-waiter.ch:
			hCancel()
			dec = ext.decision
			deliveryAck = ext.ack
		case <-ctx.Done():
			hCancel()
			if errors.Is(context.Cause(ctx), ErrStaleLease) {
				return ApprovalDecision{}, ErrStaleLease
			}
			return ApprovalDecision{}, ctx.Err()
		}
	} else {
		// Without an inline handler, wait for an external SubmitApproval if ctx carries a deadline;
		// otherwise fail fast so unattended resumes cannot block indefinitely.
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			return ApprovalDecision{}, fmt.Errorf("%w: task %q step %d", ErrApprovalHandlerMissing, taskID, stepSeq)
		}
		select {
		case ext := <-waiter.ch:
			dec = ext.decision
			deliveryAck = ext.ack
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), ErrStaleLease) {
				return ApprovalDecision{}, ErrStaleLease
			}
			return ApprovalDecision{}, ctx.Err()
		}
	}

	if dec.RequestID == "" {
		dec.RequestID = req.ID
	}
	if dec.DecidedAt.IsZero() {
		dec.DecidedAt = e.now()
	}
	if dec.Decision == "" {
		if dec.Approved {
			dec.Decision = "allow_once"
		} else {
			dec.Decision = "reject"
		}
	}

	decPayload, err := marshalStepPayload(dec)
	if err != nil {
		sendAck(err)
		return ApprovalDecision{}, fmt.Errorf("marshal approval decision: %w", err)
	}
	if err := e.store.AppendStep(ctx, StepRecord{
		TaskID:         taskID,
		StepSeq:        stepSeq,
		EventKind:      EventApprovalResolved,
		StepKind:       "approval",
		Status:         StepStatusDone,
		LeaseEpoch:     lease.Epoch,
		OwnerPeer:      lease.OwnerPeer,
		IdempotencyKey: fmt.Sprintf("%s:approval:%d", taskID, stepSeq),
		Payload:        decPayload,
		CreatedAt:      e.now(),
	}); err != nil {
		sendAck(err)
		return ApprovalDecision{}, err
	}
	sendAck(nil)

	// Transition back to Running now that the approval pause resolved.
	if err := e.appendStateChange(ctx, taskID, lease, StateRunning, nil, ""); err != nil {
		return ApprovalDecision{}, err
	}
	return dec, nil
}

// SubmitApproval delivers an approval decision either to an actively waiting local
// turn (waiting for durable persistence confirmation) or durably to the StepLog
// (acquiring a brief epoch-fenced lease) when the task is paused/disconnected
// while AwaitingApproval.
func (e *Engine) SubmitApproval(ctx context.Context, taskID string, stepSeq uint64, dec ApprovalDecision) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	if stepSeq == 0 {
		return fmt.Errorf("step sequence must be greater than zero")
	}
	if dec.DecidedAt.IsZero() {
		dec.DecidedAt = e.now()
	}
	if dec.Decision == "" {
		if dec.Approved {
			dec.Decision = "allow_once"
		} else {
			dec.Decision = "reject"
		}
	}

	e.mu.Lock()
	waiter, waiting := e.approvalWaiters[approvalWaitKey{taskID: taskID, stepSeq: stepSeq}]
	act := e.activeTurns[taskID]
	e.mu.Unlock()
	if waiting {
		ack := make(chan error, 1)
		select {
		case waiter.ch <- approvalDelivery{decision: dec, ack: ack}:
			select {
			case err := <-ack:
				if err == nil {
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		case <-waiter.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		// Waiter exited without confirming persistence; check if another path
		// (e.g. inline ApprovalHandler) already persisted the resolution.
		if snap, err := e.Inspect(ctx, taskID); err == nil {
			if _, already := snap.Approvals[stepSeq]; already {
				return nil
			}
		}
	}

	// If a local turn for taskID is currently unwinding from cancellation, wait
	// deterministically until its defer ReleaseLease finishes before acquiring.
	if act != nil && act.ctx != nil && act.ctx.Err() != nil {
		select {
		case <-act.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// No active local waiter persisted the decision: acquire an epoch-fenced
	// lease, persist EventApprovalResolved, and release.
	lease, err := e.store.AcquireLease(ctx, taskID, e.ownerPeer, e.leaseTTL)
	if err != nil {
		return err
	}
	defer func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = e.store.ReleaseLease(relCtx, lease)
		cancel()
	}()

	snap, err := e.Inspect(ctx, taskID)
	if err != nil {
		return err
	}
	if snap.State.IsTerminal() {
		return fmt.Errorf("%w: task %q is %s", ErrTaskTerminal, taskID, snap.State)
	}
	if _, already := snap.Approvals[stepSeq]; already {
		return nil
	}
	if dec.RequestID == "" && snap.PendingApproval != nil && snap.PendingApproval.StepSeq == stepSeq {
		dec.RequestID = snap.PendingApproval.Request.ID
	}
	payload, err := marshalStepPayload(dec)
	if err != nil {
		return fmt.Errorf("marshal approval decision: %w", err)
	}
	return e.store.AppendStep(ctx, StepRecord{
		TaskID:         taskID,
		StepSeq:        stepSeq,
		EventKind:      EventApprovalResolved,
		StepKind:       "approval",
		Status:         StepStatusDone,
		LeaseEpoch:     lease.Epoch,
		OwnerPeer:      lease.OwnerPeer,
		IdempotencyKey: fmt.Sprintf("%s:approval:%d", taskID, stepSeq),
		Payload:        payload,
		CreatedAt:      e.now(),
	})
}

// CancelTask fences out any active turn by bumping the lease epoch and records
// the terminal StateCancelled transition.
func (e *Engine) CancelTask(ctx context.Context, taskID, reason string) (*TaskSnapshot, error) {
	taskID = strings.TrimSpace(taskID)
	snap, err := e.Inspect(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if snap.State == StateCancelled {
		return snap, nil
	}
	if snap.State.IsTerminal() {
		return snap, fmt.Errorf("%w: task %q is %s", ErrTaskTerminal, taskID, snap.State)
	}

	// Cancel any local in-flight turn immediately.
	e.mu.Lock()
	if act, ok := e.activeTurns[taskID]; ok && act.cancel != nil {
		act.cancel(ErrStaleLease)
	}
	e.mu.Unlock()

	var lease Lease
	if f, ok := e.store.(LeaseFencer); ok {
		lease, err = f.ForceAcquireLease(ctx, taskID, e.ownerPeer, e.leaseTTL)
	} else {
		lease, err = e.store.AcquireLease(ctx, taskID, e.ownerPeer, e.leaseTTL)
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = e.store.ReleaseLease(relCtx, lease)
		cancel()
	}()

	// Re-check terminal state after winning the fencing epoch.
	snap, err = e.Inspect(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if snap.State == StateCancelled {
		return snap, nil
	}
	if snap.State.IsTerminal() {
		return snap, fmt.Errorf("%w: task %q is %s", ErrTaskTerminal, taskID, snap.State)
	}

	if err := e.appendStateChange(ctx, taskID, lease, StateCancelled, nil, strings.TrimSpace(reason)); err != nil {
		return nil, err
	}
	return e.Inspect(ctx, taskID)
}

func (e *Engine) appendStateChange(ctx context.Context, taskID string, lease Lease, state TaskState, payload json.RawMessage, errText string) error {
	return e.store.AppendStep(ctx, StepRecord{
		TaskID:     taskID,
		EventKind:  EventTaskStateChanged,
		State:      state,
		LeaseEpoch: lease.Epoch,
		OwnerPeer:  lease.OwnerPeer,
		Payload:    payload,
		Error:      errText,
		CreatedAt:  e.now(),
	})
}

func (e *Engine) resolveLease(ctx context.Context, taskID string) (Lease, error) {
	if lease, ok := LeaseFromContext(ctx); ok {
		if lease.TaskID != "" && lease.TaskID != taskID {
			return Lease{}, fmt.Errorf("%w: lease task %q does not match %q", ErrStaleLease, lease.TaskID, taskID)
		}
		return lease, nil
	}
	e.mu.Lock()
	act, ok := e.activeTurns[taskID]
	e.mu.Unlock()
	if ok && act.lease.Epoch > 0 {
		return act.lease, nil
	}
	return Lease{}, fmt.Errorf("%w: task %q", ErrNoActiveLease, taskID)
}

func (e *Engine) verifyLeaseFresh(ctx context.Context, lease Lease) error {
	f, ok := e.store.(LeaseFencer)
	if !ok {
		return nil
	}
	cur, exists, err := f.CurrentLease(ctx, lease.TaskID)
	if err != nil {
		return err
	}
	now := e.now()
	if cp, ok := e.store.(interface{ now() time.Time }); ok {
		now = cp.now()
	}
	if !exists || cur.Epoch != lease.Epoch || !cur.Active || !now.Before(cur.ExpiresAt) ||
		(lease.OwnerPeer != "" && cur.OwnerPeer != lease.OwnerPeer) {
		return fmt.Errorf("%w: task %q epoch %d superseded by epoch %d", ErrStaleLease, lease.TaskID, lease.Epoch, cur.Epoch)
	}
	return nil
}

func (e *Engine) registerActiveTurn(taskID string, act *activeTurn) {
	e.mu.Lock()
	e.activeTurns[taskID] = act
	e.mu.Unlock()
}

func (e *Engine) unregisterActiveTurn(taskID string, act *activeTurn) {
	e.mu.Lock()
	if e.activeTurns[taskID] == act {
		delete(e.activeTurns, taskID)
	}
	e.mu.Unlock()
}

func (e *Engine) safeInspect(taskID string, fallback *TaskSnapshot) *TaskSnapshot {
	snap, err := e.Inspect(context.Background(), taskID)
	if err != nil {
		return fallback
	}
	return snap
}
