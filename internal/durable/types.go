package durable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const DefaultLeaseTTL, FixedWidthUTCFormat = 30 * time.Second, "2006-01-02T15:04:05.000000000Z"

var ErrStaleLease, ErrLeaseHeld, ErrNoActiveLease, ErrTaskNotFound, ErrTaskExists, ErrTaskTerminal, ErrInvalidTransition, ErrApprovalHandlerMissing = errors.New("stale lease epoch"), errors.New("task lease is currently held"), errors.New("no active lease for task"), errors.New("durable task not found"), errors.New("durable task already exists"), errors.New("durable task is already in a terminal state"), errors.New("invalid durable task state transition"), errors.New("approval handler is required to resolve pending approval")

type TaskState string

const StateQueued, StatePlaced, StateRunning, StateAwaitingApproval, StateResuming, StateCompleted, StateFailed, StateCancelled TaskState = "queued", "placed", "running", "awaiting_approval", "resuming", "completed", "failed", "cancelled"

func (s TaskState) Valid() bool {
	switch s {
	case StateQueued, StatePlaced, StateRunning, StateAwaitingApproval, StateResuming, StateCompleted, StateFailed, StateCancelled:
		return true
	default:
		return false
	}
}
func (s TaskState) IsTerminal() bool {
	switch s {
	case StateCompleted, StateFailed, StateCancelled:
		return true
	default:
		return false
	}
}
func CanTransition(from, to TaskState) bool {
	if !to.Valid() {
		return false
	}
	if from == "" {
		return to == StateQueued
	}
	if !from.Valid() || from.IsTerminal() {
		return false
	}
	switch from {
	case StateQueued:
		return to == StatePlaced || to == StateRunning || to == StateResuming || to == StateCancelled || to == StateFailed
	case StatePlaced:
		return to == StateRunning || to == StateResuming || to == StateCancelled || to == StateFailed
	case StateRunning:
		return to == StateAwaitingApproval || to == StateResuming || to == StateCompleted || to == StateFailed || to == StateCancelled
	case StateAwaitingApproval:
		return to == StateResuming || to == StateRunning || to == StateCompleted || to == StateFailed || to == StateCancelled
	case StateResuming:
		return to == StateResuming || to == StateRunning || to == StateAwaitingApproval || to == StateCompleted || to == StateFailed || to == StateCancelled
	default:
		return false
	}
}

type EventKind string

const EventTaskCreated, EventTaskPlaced, EventTaskStateChanged, EventStepStarted, EventStepCompleted, EventApprovalRequested, EventApprovalResolved EventKind = "task.created", "task.placed", "task.state_changed", "step.started", "step.completed", "approval.requested", "approval.resolved"

type StepStatus string

const StepStatusStarted, StepStatusDone, StepStatusFailed StepStatus = "started", "done", "failed"

type Lease struct {
	TaskID     string    `json:"taskId"`
	OwnerPeer  string    `json:"ownerPeer"`
	Epoch      uint64    `json:"epoch"`
	AcquiredAt time.Time `json:"acquiredAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	Active     bool      `json:"active"`
}
type StepRecord struct {
	LogSeq         uint64          `json:"logSeq,omitempty"`
	TaskID         string          `json:"taskId"`
	StepSeq        uint64          `json:"stepSeq,omitempty"`
	EventKind      EventKind       `json:"eventKind"`
	StepKind       string          `json:"stepKind,omitempty"`
	State          TaskState       `json:"state,omitempty"`
	Status         StepStatus      `json:"status,omitempty"`
	LeaseEpoch     uint64          `json:"leaseEpoch"`
	OwnerPeer      string          `json:"ownerPeer,omitempty"`
	IdempotencyKey string          `json:"idempotencyKey,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	Error          string          `json:"error,omitempty"`
	CreatedAt      time.Time       `json:"createdAt"`
}
type StepLog interface {
	AppendStep(ctx context.Context, record StepRecord) error
	LoadSteps(ctx context.Context, taskID string) ([]StepRecord, error)
	AcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error)
	RenewLease(ctx context.Context, lease Lease, ttl time.Duration) (Lease, error)
	ReleaseLease(ctx context.Context, lease Lease) error
}
type LeaseFencer interface {
	CurrentLease(ctx context.Context, taskID string) (Lease, bool, error)
	ForceAcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error)
}
type StepResult struct {
	TaskID     string          `json:"taskId"`
	StepSeq    uint64          `json:"stepSeq"`
	Kind       string          `json:"kind"`
	Status     StepStatus      `json:"status"`
	Output     json.RawMessage `json:"output,omitempty"`
	Error      string          `json:"error,omitempty"`
	Replayed   bool            `json:"replayed"`
	LeaseEpoch uint64          `json:"leaseEpoch"`
}

func (r StepResult) Decode(dst any) error {
	if len(r.Output) == 0 {
		return nil
	}
	return json.Unmarshal(r.Output, dst)
}

type PlacementMeta struct {
	Mode        string `json:"mode,omitempty"`
	BrainPeerID string `json:"brainPeerId,omitempty"`
	HandsPeerID string `json:"handsPeerId,omitempty"`
	Harness     string `json:"harness,omitempty"`
	Reason      string `json:"reason,omitempty"`
}
type ApprovalRequest struct {
	ID        string         `json:"id"`
	ToolName  string         `json:"toolName"`
	Summary   string         `json:"summary,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
}
type ApprovalDecision struct {
	RequestID string    `json:"requestId"`
	Approved  bool      `json:"approved"`
	Decision  string    `json:"decision"`
	Reason    string    `json:"reason,omitempty"`
	DecidedBy string    `json:"decidedBy,omitempty"`
	DecidedAt time.Time `json:"decidedAt"`
}
type PendingApproval struct {
	StepSeq     uint64          `json:"stepSeq"`
	Request     ApprovalRequest `json:"request"`
	RequestedAt time.Time       `json:"requestedAt"`
}
type TaskSnapshot struct {
	TaskID          string                      `json:"taskId"`
	State           TaskState                   `json:"state"`
	OwnerPeer       string                      `json:"ownerPeer,omitempty"`
	LeaseEpoch      uint64                      `json:"leaseEpoch"`
	Placement       *PlacementMeta              `json:"placement,omitempty"`
	CompletedSteps  map[uint64]StepResult       `json:"completedSteps,omitempty"`
	StartedSteps    map[uint64]StepRecord       `json:"startedSteps,omitempty"`
	PendingApproval *PendingApproval            `json:"pendingApproval,omitempty"`
	Approvals       map[uint64]ApprovalDecision `json:"approvals,omitempty"`
	LastStepSeq     uint64                      `json:"lastStepSeq"`
	Output          json.RawMessage             `json:"output,omitempty"`
	Error           string                      `json:"error,omitempty"`
	CreatedAt       time.Time                   `json:"createdAt"`
	UpdatedAt       time.Time                   `json:"updatedAt"`
}

func Replay(taskID string, steps []StepRecord) (*TaskSnapshot, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
	}
	snap := &TaskSnapshot{
		TaskID:         taskID,
		CompletedSteps: make(map[uint64]StepResult, len(steps)/2),
		StartedSteps:   make(map[uint64]StepRecord),
		Approvals:      make(map[uint64]ApprovalDecision),
	}
	for i := range steps {
		rec := &steps[i]
		if snap.CreatedAt.IsZero() && !rec.CreatedAt.IsZero() {
			snap.CreatedAt = rec.CreatedAt
		}
		if !rec.CreatedAt.IsZero() {
			snap.UpdatedAt = rec.CreatedAt
		}
		if rec.LeaseEpoch > snap.LeaseEpoch {
			snap.LeaseEpoch = rec.LeaseEpoch
		}
		if rec.OwnerPeer != "" {
			snap.OwnerPeer = rec.OwnerPeer
		}
		switch rec.EventKind {
		case EventTaskCreated:
			snap.State = StateQueued
			if rec.State != "" {
				snap.State = rec.State
			}
		case EventTaskPlaced:
			if snap.State = StatePlaced; len(rec.Payload) > 0 {
				var pm PlacementMeta
				if err := json.Unmarshal(rec.Payload, &pm); err == nil {
					snap.Placement = &pm
				}
			}
		case EventTaskStateChanged:
			if rec.State != "" {
				snap.State = rec.State
			}
			switch rec.State {
			case StateCompleted:
				if len(rec.Payload) > 0 {
					snap.Output = cloneRawJSON(rec.Payload)
				}
				snap.Error, snap.PendingApproval = "", nil
			case StateFailed, StateCancelled:
				snap.Error, snap.PendingApproval = rec.Error, nil
			}
		case EventStepStarted:
			if rec.StepSeq > snap.LastStepSeq {
				snap.LastStepSeq = rec.StepSeq
			}
			if _, done := snap.CompletedSteps[rec.StepSeq]; !done {
				snap.StartedSteps[rec.StepSeq] = *rec
			}
		case EventStepCompleted:
			if rec.StepSeq > snap.LastStepSeq {
				snap.LastStepSeq = rec.StepSeq
			}
			delete(snap.StartedSteps, rec.StepSeq)
			status := rec.Status
			if status == "" {
				if rec.Error != "" {
					status = StepStatusFailed
				} else {
					status = StepStatusDone
				}
			}
			snap.CompletedSteps[rec.StepSeq] = StepResult{TaskID: taskID, StepSeq: rec.StepSeq, Kind: rec.StepKind, Status: status, Output: cloneRawJSON(rec.Payload), Error: rec.Error, Replayed: true, LeaseEpoch: rec.LeaseEpoch}
		case EventApprovalRequested:
			if rec.StepSeq > snap.LastStepSeq {
				snap.LastStepSeq = rec.StepSeq
			}
			snap.State = StateAwaitingApproval
			var req ApprovalRequest
			if len(rec.Payload) > 0 {
				_ = json.Unmarshal(rec.Payload, &req)
			}
			if _, alreadyResolved := snap.Approvals[rec.StepSeq]; !alreadyResolved {
				snap.PendingApproval = &PendingApproval{StepSeq: rec.StepSeq, Request: req, RequestedAt: rec.CreatedAt}
			}
		case EventApprovalResolved:
			if rec.StepSeq > snap.LastStepSeq {
				snap.LastStepSeq = rec.StepSeq
			}
			var dec ApprovalDecision
			if len(rec.Payload) > 0 {
				_ = json.Unmarshal(rec.Payload, &dec)
			}
			snap.Approvals[rec.StepSeq] = dec
			if snap.PendingApproval != nil && snap.PendingApproval.StepSeq == rec.StepSeq {
				snap.PendingApproval = nil
			}
		}
	}
	return snap, nil
}
func cloneRawJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	cp := make(json.RawMessage, len(raw))
	copy(cp, raw)
	return cp
}
func formatTimeUTC(t time.Time) string {
	zzIf(t.IsZero(), func() { t = time.Now().UTC() })
	return t.UTC().Format(FixedWidthUTCFormat)
}
func parseTimeUTC(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}
func marshalStepPayload(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	switch raw := v.(type) {
	case json.RawMessage:
		if len(raw) == 0 {
			return nil, nil
		}
		if !json.Valid(raw) {
			return nil, fmt.Errorf("invalid json raw message payload")
		}
		return cloneRawJSON(raw), nil
	case []byte:
		if len(raw) == 0 {
			return nil, nil
		}
		if json.Valid(raw) {
			return cloneRawJSON(json.RawMessage(raw)), nil
		}
		b, err := json.Marshal(raw)
		if err != nil {
			return nil, err
		}
		return json.RawMessage(b), nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return json.RawMessage(b), nil
	}
}
