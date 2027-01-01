package durable

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type leaseContextKey struct{}

func WithLease(ctx context.Context, lease Lease) context.Context {
	return context.WithValue(ctx, leaseContextKey{}, lease)
}
func LeaseFromContext(ctx context.Context) (Lease, bool) {
	if ctx == nil {
		return Lease{}, false
	}
	lease, ok := ctx.Value(leaseContextKey{}).(Lease)
	return lease, ok && lease.Epoch > 0
}

type StepFunc func(ctx context.Context) (any, error)
type ApprovalHandler func(ctx context.Context, taskID string, req ApprovalRequest) (ApprovalDecision, error)
type TaskFunc func(ctx context.Context, tc *TaskContext) (any, error)
type EngineOptions struct {
	OwnerPeer                   string
	LeaseTTL, HeartbeatInterval time.Duration
	Clock                       func() time.Time
	ApprovalHandler             ApprovalHandler
}
type RunOption func(*runConfig)
type runConfig struct {
	approvalHandler ApprovalHandler
	forceTakeover   bool
	leaseTTL        time.Duration
}

func WithApprovalHandler(h ApprovalHandler) RunOption {
	return func(c *runConfig) { c.approvalHandler = h }
}
func WithForceTakeover() RunOption { return func(c *runConfig) { c.forceTakeover = true } }
func WithTurnLeaseTTL(ttl time.Duration) RunOption {
	return func(c *runConfig) { zzIf(ttl > 0, func() { c.leaseTTL = ttl }) }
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
type TaskContext struct {
	engine   *Engine
	taskID   string
	lease    Lease
	snapshot *TaskSnapshot
	handler  ApprovalHandler
}

func (tc *TaskContext) TaskID() string          { return tc.taskID }
func (tc *TaskContext) Lease() Lease            { return tc.lease }
func (tc *TaskContext) Snapshot() *TaskSnapshot { return tc.snapshot }
func (tc *TaskContext) RunStep(ctx context.Context, stepSeq uint64, kind string, fn StepFunc) (StepResult, error) {
	return tc.engine.RunStep(WithLease(ctx, tc.lease), tc.taskID, stepSeq, kind, fn)
}
func (tc *TaskContext) RequestApproval(ctx context.Context, stepSeq uint64, req ApprovalRequest) (ApprovalDecision, error) {
	return tc.engine.requestApprovalWithHandler(WithLease(ctx, tc.lease), tc.taskID, stepSeq, req, tc.handler)
}

type Engine struct {
	store                       StepLog
	ownerPeer                   string
	leaseTTL, heartbeatInterval time.Duration
	clock                       func() time.Time
	approvalHandler             ApprovalHandler
	mu                          sync.Mutex
	activeTurns                 map[string]*activeTurn
	approvalWaiters             map[approvalWaitKey]*approvalWaiter
}

func NewEngine(store StepLog, opts EngineOptions) *Engine {
	owner, ttl := cmp.Or(strings.TrimSpace(opts.OwnerPeer), "local"), opts.LeaseTTL
	zzIf(ttl <= 0, func() { ttl = DefaultLeaseTTL })
	hb := opts.HeartbeatInterval
	if hb <= 0 {
		hb = ttl / 3
		zzIf(hb <= 0, func() { hb = 10 * time.Millisecond })
	}
	clk := opts.Clock
	if clk == nil {
		clk = func() time.Time { return time.Now().UTC() }
	}
	return &Engine{store: store, ownerPeer: owner, leaseTTL: ttl, heartbeatInterval: hb, clock: clk, approvalHandler: opts.ApprovalHandler, activeTurns: make(map[string]*activeTurn), approvalWaiters: make(map[approvalWaitKey]*approvalWaiter)}
}
func (e *Engine) now() time.Time { return e.clock().UTC() }
func (e *Engine) loadStepsReadOnly(ctx context.Context, taskID string) ([]StepRecord, error) {
	if loader, ok := e.store.(readOnlyStepsLoader); ok {
		return loader.loadStepsReadOnly(ctx, taskID)
	}
	return e.store.LoadSteps(ctx, taskID)
}
func (e *Engine) CreateTask(ctx context.Context, taskID string, input any) (*TaskSnapshot, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	existing, err := e.loadStepsReadOnly(ctx, taskID)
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
	if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, EventKind: EventTaskCreated, State: StateQueued, LeaseEpoch: 0, OwnerPeer: e.ownerPeer, Payload: payload, CreatedAt: e.now()}); err != nil {
		return nil, err
	}
	return e.Inspect(ctx, taskID)
}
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
	if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, EventKind: EventTaskPlaced, State: StatePlaced, LeaseEpoch: 0, OwnerPeer: e.ownerPeer, Payload: payload, CreatedAt: e.now()}); err != nil {
		return nil, err
	}
	return e.Inspect(ctx, taskID)
}
func (e *Engine) Inspect(ctx context.Context, taskID string) (*TaskSnapshot, error) {
	steps, err := e.loadStepsReadOnly(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return Replay(taskID, steps)
}
func (e *Engine) RunTask(ctx context.Context, taskID string, fn TaskFunc, opts ...RunOption) (*TaskSnapshot, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	if fn == nil {
		return nil, fmt.Errorf("task workflow function is required")
	}
	steps, err := e.loadStepsReadOnly(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if len(steps) == 0 {
		if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, EventKind: EventTaskCreated, State: StateQueued, LeaseEpoch: 0, OwnerPeer: e.ownerPeer, CreatedAt: e.now()}); err != nil {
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
func (e *Engine) ResumeTask(ctx context.Context, taskID string, fn TaskFunc, opts ...RunOption) (*TaskSnapshot, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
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
	cfg := runConfig{approvalHandler: e.approvalHandler, leaseTTL: e.leaseTTL}
	for _, opt := range opts {
		zzIf(opt != nil, func() { opt(&cfg) })
	}
	var lease Lease
	var err error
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
	turnEntry := &activeTurn{lease: lease, ctx: turnCtx, cancel: cancelTurn, done: make(chan struct{})}
	e.registerActiveTurn(taskID, turnEntry)
	hbStop := make(chan struct{})
	var hbWG sync.WaitGroup
	var lostLease atomic.Bool
	markLostLease := func() { lostLease.Store(true) }
	isLostLease := func() bool { return lostLease.Load() }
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
			zzIf(errors.Is(err, ErrStaleLease), func() { markLostLease() })
			return nil, err
		}
		if snap.State = StateResuming; snap.PendingApproval != nil {
			pending := snap.PendingApproval
			if _, err := e.requestApprovalWithHandler(WithLease(turnCtx, lease), taskID, pending.StepSeq, pending.Request, cfg.approvalHandler); err != nil {
				if errors.Is(err, ErrStaleLease) || errors.Is(context.Cause(turnCtx), ErrStaleLease) {
					markLostLease()
					return nil, ErrStaleLease
				}
				return e.safeInspect(taskID, snap), err
			}
			if snap, err = e.Inspect(turnCtx, taskID); err != nil {
				return nil, err
			}
		}
	}
	if snap.State != StateRunning {
		if !CanTransition(snap.State, StateRunning) {
			return snap, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, snap.State, StateRunning)
		}
		if err := e.appendStateChange(turnCtx, taskID, lease, StateRunning, nil, ""); err != nil {
			zzIf(errors.Is(err, ErrStaleLease), func() { markLostLease() })
			return nil, err
		}
		snap.State = StateRunning
	}
	if fn == nil {
		return e.Inspect(turnCtx, taskID)
	}
	leasedCtx, tc := WithLease(turnCtx, lease), &TaskContext{engine: e, taskID: taskID, lease: lease, snapshot: snap, handler: cfg.approvalHandler}
	out, runErr := fn(leasedCtx, tc)
	if errors.Is(runErr, ErrStaleLease) || errors.Is(context.Cause(turnCtx), ErrStaleLease) {
		markLostLease()
		return nil, ErrStaleLease
	}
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
type completedStepLoader interface {
	LoadCompletedStep(ctx context.Context, taskID string, stepSeq uint64) (StepResult, bool, error)
}

func formatApprovalIdemKey(taskID string, stepSeq uint64) string {
	const mid = ":approval:"
	var buf [64]byte
	b := buf[:0]
	if len(taskID)+len(mid)+20 > len(buf) {
		b = make([]byte, 0, len(taskID)+len(mid)+20)
	}
	b = append(b, taskID...)
	b = append(b, mid...)
	b = strconv.AppendUint(b, stepSeq, 10)
	return string(b)
}

func formatStepIdemKey(taskID string, stepSeq uint64) string {
	var buf [64]byte
	b := buf[:0]
	if len(taskID)+1+20 > len(buf) {
		b = make([]byte, 0, len(taskID)+1+20)
	}
	b = append(b, taskID...)
	b = append(b, ':')
	b = strconv.AppendUint(b, stepSeq, 10)
	return string(b)
}

func (e *Engine) RunStep(ctx context.Context, taskID string, stepSeq uint64, kind string, fn StepFunc) (StepResult, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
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
	if loader, ok := e.store.(completedStepLoader); ok {
		cached, found, lErr := loader.LoadCompletedStep(ctx, taskID, stepSeq)
		if lErr != nil {
			return StepResult{}, lErr
		}
		if found {
			cached.Replayed = true
			if cached.Status == StepStatusFailed {
				return cached, errors.New(cached.Error)
			}
			return cached, nil
		}
	} else {
		steps, err := e.loadStepsReadOnly(ctx, taskID)
		if err != nil {
			return StepResult{}, err
		}
		if len(steps) > 0 {
			snap, rErr := Replay(taskID, steps)
			if rErr != nil {
				return StepResult{}, rErr
			}
			if cached, ok := snap.CompletedSteps[stepSeq]; ok {
				if cached.Replayed = true; cached.Status == StepStatusFailed {
					return cached, errors.New(cached.Error)
				}
				return cached, nil
			}
		}
	}
	idemKey := formatStepIdemKey(taskID, stepSeq)
	if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, StepSeq: stepSeq, EventKind: EventStepStarted, StepKind: kind, Status: StepStatusStarted, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer, IdempotencyKey: idemKey, CreatedAt: e.now()}); err != nil {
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
		if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, StepSeq: stepSeq, EventKind: EventStepCompleted, StepKind: kind, Status: StepStatusFailed, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer, IdempotencyKey: idemKey, Error: fnErr.Error(), CreatedAt: e.now()}); err != nil {
			return StepResult{}, err
		}
		return StepResult{TaskID: taskID, StepSeq: stepSeq, Kind: kind, Status: StepStatusFailed, Error: fnErr.Error(), Replayed: false, LeaseEpoch: lease.Epoch}, fnErr
	}
	payload, err := marshalStepPayload(out)
	if err != nil {
		return StepResult{}, fmt.Errorf("marshal step %d output: %w", stepSeq, err)
	}
	if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, StepSeq: stepSeq, EventKind: EventStepCompleted, StepKind: kind, Status: StepStatusDone, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer, IdempotencyKey: idemKey, Payload: payload, CreatedAt: e.now()}); err != nil {
		return StepResult{}, err
	}
	return StepResult{TaskID: taskID, StepSeq: stepSeq, Kind: kind, Status: StepStatusDone, Output: payload, Replayed: false, LeaseEpoch: lease.Epoch}, nil
}
func (e *Engine) RequestApproval(ctx context.Context, taskID string, stepSeq uint64, req ApprovalRequest) (ApprovalDecision, error) {
	return e.requestApprovalWithHandler(ctx, taskID, stepSeq, req, e.approvalHandler)
}
func (e *Engine) requestApprovalWithHandler(ctx context.Context, taskID string, stepSeq uint64, req ApprovalRequest, handler ApprovalHandler) (ApprovalDecision, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return ApprovalDecision{}, fmt.Errorf("task id is required")
	}
	if stepSeq == 0 {
		return ApprovalDecision{}, fmt.Errorf("step sequence must be greater than zero")
	}
	zzIf(req.ID == "", func() { req.ID = fmt.Sprintf("apr-%s-%d", taskID, stepSeq) })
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
	steps, err := e.loadStepsReadOnly(ctx, taskID)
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
			zzIf(req.ToolName == "", func() { req = snap.PendingApproval.Request })
		}
	}
	if !alreadyRequested {
		payload, err := marshalStepPayload(req)
		if err != nil {
			return ApprovalDecision{}, fmt.Errorf("marshal approval request: %w", err)
		}
		if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, StepSeq: stepSeq, EventKind: EventApprovalRequested, StepKind: "approval", State: StateAwaitingApproval, Status: StepStatusStarted, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer, IdempotencyKey: formatApprovalIdemKey(taskID, stepSeq), Payload: payload, CreatedAt: e.now()}); err != nil {
			return ApprovalDecision{}, err
		}
	} else {
		if err := e.appendStateChange(ctx, taskID, lease, StateAwaitingApproval, nil, ""); err != nil {
			return ApprovalDecision{}, err
		}
	}
	waitKey, waiter := approvalWaitKey{taskID: taskID, stepSeq: stepSeq}, &approvalWaiter{ch: make(chan approvalDelivery), done: make(chan struct{})}
	e.mu.Lock()
	e.approvalWaiters[waitKey] = waiter
	e.mu.Unlock()
	var deliveryAck chan error
	var ackSent bool
	sendAck := func(ackErr error) {
		if deliveryAck != nil && !ackSent {
			ackSent = true
			deliveryAck <- ackErr
		}
	}
	defer func() {
		sendAck(errors.New("approval waiter exited before persisting decision"))
		e.mu.Lock()
		zzIf(e.approvalWaiters[waitKey] == waiter, func() { delete(e.approvalWaiters, waitKey) })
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
			dec, deliveryAck = ext.decision, ext.ack
		case <-ctx.Done():
			hCancel()
			if errors.Is(context.Cause(ctx), ErrStaleLease) {
				return ApprovalDecision{}, ErrStaleLease
			}
			return ApprovalDecision{}, ctx.Err()
		}
	} else {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			return ApprovalDecision{}, fmt.Errorf("%w: task %q step %d", ErrApprovalHandlerMissing, taskID, stepSeq)
		}
		select {
		case ext := <-waiter.ch:
			dec, deliveryAck = ext.decision, ext.ack
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), ErrStaleLease) {
				return ApprovalDecision{}, ErrStaleLease
			}
			return ApprovalDecision{}, ctx.Err()
		}
	}
	dec.RequestID = cmp.Or(dec.RequestID, req.ID)
	zzIf(dec.DecidedAt.IsZero(), func() { dec.DecidedAt = e.now() })
	zzIf(dec.Decision == "", func() { dec.Decision = zzPick(dec.Approved, "allow_once", "reject") })
	decPayload, err := marshalStepPayload(dec)
	if err != nil {
		sendAck(err)
		return ApprovalDecision{}, fmt.Errorf("marshal approval decision: %w", err)
	}
	if err := e.store.AppendStep(ctx, StepRecord{TaskID: taskID, StepSeq: stepSeq, EventKind: EventApprovalResolved, StepKind: "approval", Status: StepStatusDone, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer, IdempotencyKey: formatApprovalIdemKey(taskID, stepSeq), Payload: decPayload, CreatedAt: e.now()}); err != nil {
		sendAck(err)
		return ApprovalDecision{}, err
	}
	sendAck(nil)
	if err := e.appendStateChange(ctx, taskID, lease, StateRunning, nil, ""); err != nil {
		return ApprovalDecision{}, err
	}
	return dec, nil
}
func (e *Engine) SubmitApproval(ctx context.Context, taskID string, stepSeq uint64, dec ApprovalDecision) error {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return fmt.Errorf("task id is required")
	}
	if stepSeq == 0 {
		return fmt.Errorf("step sequence must be greater than zero")
	}
	zzIf(dec.DecidedAt.IsZero(), func() { dec.DecidedAt = e.now() })
	zzIf(dec.Decision == "", func() { dec.Decision = zzPick(dec.Approved, "allow_once", "reject") })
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
		if snap, err := e.Inspect(ctx, taskID); err == nil {
			if _, already := snap.Approvals[stepSeq]; already {
				return nil
			}
		}
	}
	if act != nil && act.ctx != nil && act.ctx.Err() != nil {
		select {
		case <-act.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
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
	zzIf(dec.RequestID == "" && snap.PendingApproval != nil && snap.PendingApproval.StepSeq == stepSeq, func() { dec.RequestID = snap.PendingApproval.Request.ID })
	payload, err := marshalStepPayload(dec)
	if err != nil {
		return fmt.Errorf("marshal approval decision: %w", err)
	}
	return e.store.AppendStep(ctx, StepRecord{TaskID: taskID, StepSeq: stepSeq, EventKind: EventApprovalResolved, StepKind: "approval", Status: StepStatusDone, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer, IdempotencyKey: formatApprovalIdemKey(taskID, stepSeq), Payload: payload, CreatedAt: e.now()})
}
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
	if snap, err = e.Inspect(ctx, taskID); err != nil {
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
	return e.store.AppendStep(ctx, StepRecord{TaskID: taskID, EventKind: EventTaskStateChanged, State: state, LeaseEpoch: lease.Epoch, OwnerPeer: lease.OwnerPeer, Payload: payload, Error: errText, CreatedAt: e.now()})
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
	if !exists || cur.Epoch != lease.Epoch || !cur.Active || !now.Before(cur.ExpiresAt) || (lease.OwnerPeer != "" && cur.OwnerPeer != lease.OwnerPeer) {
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
	zzIf(e.activeTurns[taskID] == act, func() { delete(e.activeTurns, taskID) })
	e.mu.Unlock()
}
func (e *Engine) safeInspect(taskID string, fallback *TaskSnapshot) *TaskSnapshot {
	snap, err := e.Inspect(context.Background(), taskID)
	return zzPick(err != nil, fallback, snap)
}
