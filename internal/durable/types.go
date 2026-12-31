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
type readOnlyStepsLoader interface {
	loadStepsReadOnly(ctx context.Context, taskID string) ([]StepRecord, error)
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
				recCopy := *rec
				recCopy.Payload = cloneRawJSON(rec.Payload)
				snap.StartedSteps[rec.StepSeq] = recCopy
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
	if t.IsZero() {
		t = time.Now().UTC()
	} else {
		t = t.UTC()
	}
	year, month, day := t.Date()
	if year < 0 || year > 9999 {
		return t.Format(FixedWidthUTCFormat)
	}
	hour, min, sec := t.Clock()
	nsec := t.Nanosecond()
	var buf [30]byte
	buf[0] = byte('0' + year/1000)
	buf[1] = byte('0' + (year/100)%10)
	buf[2] = byte('0' + (year/10)%10)
	buf[3] = byte('0' + year%10)
	buf[4] = '-'
	buf[5] = byte('0' + month/10)
	buf[6] = byte('0' + month%10)
	buf[7] = '-'
	buf[8] = byte('0' + day/10)
	buf[9] = byte('0' + day%10)
	buf[10] = 'T'
	buf[11] = byte('0' + hour/10)
	buf[12] = byte('0' + hour%10)
	buf[13] = ':'
	buf[14] = byte('0' + min/10)
	buf[15] = byte('0' + min%10)
	buf[16] = ':'
	buf[17] = byte('0' + sec/10)
	buf[18] = byte('0' + sec%10)
	buf[19] = '.'
	for i := 28; i >= 20; i-- {
		buf[i] = byte('0' + nsec%10)
		nsec /= 10
	}
	buf[29] = 'Z'
	return string(buf[:])
}

func parse2Digits(s string, i int) (int, bool) {
	a, b := s[i]-'0', s[i+1]-'0'
	if a > 9 || b > 9 {
		return 0, false
	}
	return int(a)*10 + int(b), true
}

func parseTimeUTC(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	// Fast path for standard RFC3339 UTC format: "2006-01-02T15:04:05Z" (20 bytes).
	if len(s) == 20 && s[4] == '-' && s[7] == '-' && s[10] == 'T' &&
		s[13] == ':' && s[16] == ':' && s[19] == 'Z' {
		yHi, ok1 := parse2Digits(s, 0)
		yLo, ok2 := parse2Digits(s, 2)
		mo, ok3 := parse2Digits(s, 5)
		day, ok4 := parse2Digits(s, 8)
		hr, ok5 := parse2Digits(s, 11)
		mi, ok6 := parse2Digits(s, 14)
		sc, ok7 := parse2Digits(s, 17)
		if ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 &&
			mo >= 1 && mo <= 12 && day >= 1 && day <= 31 && hr <= 23 && mi <= 59 && sc <= 59 {
			year := yHi*100 + yLo
			t := time.Date(year, time.Month(mo), day, hr, mi, sc, 0, time.UTC)
			if t.Year() == year && int(t.Month()) == mo && t.Day() == day {
				return t
			}
		}
	}
	// Fast path for FixedWidthUTCFormat: "2006-01-02T15:04:05.000000000Z" (30 bytes).
	if len(s) == 30 && s[4] == '-' && s[7] == '-' && s[10] == 'T' &&
		s[13] == ':' && s[16] == ':' && s[19] == '.' && s[29] == 'Z' {
		yHi, ok1 := parse2Digits(s, 0)
		yLo, ok2 := parse2Digits(s, 2)
		mo, ok3 := parse2Digits(s, 5)
		day, ok4 := parse2Digits(s, 8)
		hr, ok5 := parse2Digits(s, 11)
		mi, ok6 := parse2Digits(s, 14)
		sc, ok7 := parse2Digits(s, 17)
		if ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 &&
			mo >= 1 && mo <= 12 && day >= 1 && day <= 31 && hr <= 23 && mi <= 59 && sc <= 59 {
			nsec := 0
			okN := true
			for i := 20; i < 29; i++ {
				d := s[i] - '0'
				if d > 9 {
					okN = false
					break
				}
				nsec = nsec*10 + int(d)
			}
			if okN {
				year := yHi*100 + yLo
				t := time.Date(year, time.Month(mo), day, hr, mi, sc, nsec, time.UTC)
				// Reject out-of-range calendar dates (e.g. Feb 30) that time.Date normalizes.
				if t.Year() == year && int(t.Month()) == mo && t.Day() == day {
					return t
				}
			}
		}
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
