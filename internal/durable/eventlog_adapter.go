package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultEventLogStreamPrefix prefixes task IDs when mapping durable tasks to eventlog streams.
	DefaultEventLogStreamPrefix = "task:"
	// EventLogKindStep is the event kind written into EventLogSink for StepRecord entries.
	EventLogKindStep = "durable.step"
	// EventLogKindLease is the event kind written into EventLogSink for lease transitions.
	EventLogKindLease = "durable.lease"
)

// EventLogEntry represents a single causal-log entry returned by EventLogSink.ReadStream.
// This decoupled shape allows Wave 2 wiring to bind internal/eventlog without circular imports.
type EventLogEntry struct {
	StreamID   string    `json:"streamId"`
	Kind       string    `json:"kind"`
	Payload    []byte    `json:"payload"`
	AuthorPeer string    `json:"authorPeer,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

// EventLogSink defines the minimal append-only stream contract implemented by
// internal/eventlog adapters in Wave 2.
type EventLogSink interface {
	AppendEvent(ctx context.Context, streamID, kind string, payload []byte) error
	ReadStream(ctx context.Context, streamID string) ([]EventLogEntry, error)
}

type leaseEnvelope struct {
	Lease     Lease     `json:"lease"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// EventLogOption configures an EventLogStepStore.
type EventLogOption func(*EventLogStepStore)

// WithEventLogStreamPrefix sets the stream ID prefix (default "task:").
func WithEventLogStreamPrefix(prefix string) EventLogOption {
	return func(s *EventLogStepStore) {
		if strings.TrimSpace(prefix) != "" {
			s.streamPrefix = prefix
		}
	}
}

// WithEventLogClock overrides the clock used for lease expiry checks and timestamps.
func WithEventLogClock(clock func() time.Time) EventLogOption {
	return func(s *EventLogStepStore) {
		if clock != nil {
			s.clock = clock
		}
	}
}

// EventLogStepStore implements StepLog and LeaseFencer directly on top of an EventLogSink,
// allowing internal/durable to run natively over internal/eventlog's replicated causal log.
type EventLogStepStore struct {
	sink         EventLogSink
	streamPrefix string
	clock        func() time.Time
	mu           sync.Mutex
}

var (
	_ StepLog     = (*EventLogStepStore)(nil)
	_ LeaseFencer = (*EventLogStepStore)(nil)
)

// NewEventLogStepStore creates a StepLog adapter backed by sink.
func NewEventLogStepStore(sink EventLogSink, opts ...EventLogOption) *EventLogStepStore {
	s := &EventLogStepStore{
		sink:         sink,
		streamPrefix: DefaultEventLogStreamPrefix,
		clock:        func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (s *EventLogStepStore) streamID(taskID string) string {
	return s.streamPrefix + strings.TrimSpace(taskID)
}

func (s *EventLogStepStore) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

func (s *EventLogStepStore) readLeaseUnlocked(ctx context.Context, taskID string) (Lease, bool, error) {
	entries, err := s.sink.ReadStream(ctx, s.streamID(taskID))
	if err != nil {
		return Lease{}, false, err
	}
	var (
		best   Lease
		bestUp time.Time
		found  bool
	)
	for _, e := range entries {
		if e.Kind != EventLogKindLease {
			continue
		}
		var env leaseEnvelope
		if err := json.Unmarshal(e.Payload, &env); err != nil {
			continue
		}
		if !found {
			best = env.Lease
			bestUp = env.UpdatedAt
			found = true
			continue
		}
		// Deterministic highest-epoch resolution across peers.
		if env.Lease.Epoch > best.Epoch {
			best = env.Lease
			bestUp = env.UpdatedAt
			continue
		}
		if env.Lease.Epoch < best.Epoch {
			continue
		}
		if env.Lease.OwnerPeer > best.OwnerPeer {
			best = env.Lease
			bestUp = env.UpdatedAt
			continue
		}
		if env.Lease.OwnerPeer < best.OwnerPeer {
			continue
		}
		// Same epoch and owner: inactive (release) or later renewal wins.
		if !env.Lease.Active && best.Active {
			best = env.Lease
			bestUp = env.UpdatedAt
		} else if env.Lease.Active == best.Active && !env.UpdatedAt.Before(bestUp) {
			best = env.Lease
			bestUp = env.UpdatedAt
		}
	}
	return best, found, nil
}

// CurrentLease reconstructs the latest lease state for taskID from the underlying stream.
func (s *EventLogStepStore) CurrentLease(ctx context.Context, taskID string) (Lease, bool, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return Lease{}, false, fmt.Errorf("task id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLeaseUnlocked(ctx, taskID)
}

// AcquireLease acquires a monotonically bumped lease if none is currently active and unexpired.
func (s *EventLogStepStore) AcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	return s.acquireLease(ctx, taskID, ownerPeer, ttl, false)
}

// ForceAcquireLease unconditionally bumps the lease epoch and claims ownership.
func (s *EventLogStepStore) ForceAcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	return s.acquireLease(ctx, taskID, ownerPeer, ttl, true)
}

func (s *EventLogStepStore) acquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration, force bool) (Lease, error) {
	taskID = strings.TrimSpace(taskID)
	ownerPeer = strings.TrimSpace(ownerPeer)
	if taskID == "" {
		return Lease{}, fmt.Errorf("task id is required")
	}
	if ownerPeer == "" {
		return Lease{}, fmt.Errorf("owner peer is required")
	}
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	cur, exists, err := s.readLeaseUnlocked(ctx, taskID)
	if err != nil {
		return Lease{}, err
	}
	if exists && !force && cur.Active && now.Before(cur.ExpiresAt) {
		return Lease{}, fmt.Errorf("%w: task %q held by %q (epoch %d)", ErrLeaseHeld, taskID, cur.OwnerPeer, cur.Epoch)
	}
	nextEpoch := uint64(1)
	if exists {
		nextEpoch = cur.Epoch + 1
	}
	lease := Lease{
		TaskID:     taskID,
		OwnerPeer:  ownerPeer,
		Epoch:      nextEpoch,
		AcquiredAt: now,
		ExpiresAt:  now.Add(ttl),
		Active:     true,
	}
	raw, err := json.Marshal(leaseEnvelope{Lease: lease, UpdatedAt: now})
	if err != nil {
		return Lease{}, err
	}
	if err := s.sink.AppendEvent(ctx, s.streamID(taskID), EventLogKindLease, raw); err != nil {
		return Lease{}, err
	}
	return lease, nil
}

// RenewLease appends a renewed lease event if lease is still active, unexpired, and current.
func (s *EventLogStepStore) RenewLease(ctx context.Context, lease Lease, ttl time.Duration) (Lease, error) {
	taskID := strings.TrimSpace(lease.TaskID)
	if taskID == "" || lease.Epoch == 0 {
		return Lease{}, fmt.Errorf("%w: invalid lease", ErrStaleLease)
	}
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	cur, exists, err := s.readLeaseUnlocked(ctx, taskID)
	if err != nil {
		return Lease{}, err
	}
	if !exists || cur.Epoch != lease.Epoch || !cur.Active || !now.Before(cur.ExpiresAt) ||
		(lease.OwnerPeer != "" && cur.OwnerPeer != lease.OwnerPeer) {
		return Lease{}, fmt.Errorf("%w: cannot renew task %q epoch %d (current epoch %d)", ErrStaleLease, taskID, lease.Epoch, cur.Epoch)
	}
	renewed := cur
	renewed.ExpiresAt = now.Add(ttl)
	renewed.Active = true
	raw, err := json.Marshal(leaseEnvelope{Lease: renewed, UpdatedAt: now})
	if err != nil {
		return Lease{}, err
	}
	if err := s.sink.AppendEvent(ctx, s.streamID(taskID), EventLogKindLease, raw); err != nil {
		return Lease{}, err
	}
	return renewed, nil
}

// ReleaseLease marks lease inactive in the stream while preserving its monotonic epoch.
func (s *EventLogStepStore) ReleaseLease(ctx context.Context, lease Lease) error {
	taskID := strings.TrimSpace(lease.TaskID)
	if taskID == "" || lease.Epoch == 0 {
		return fmt.Errorf("%w: invalid lease", ErrStaleLease)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	cur, exists, err := s.readLeaseUnlocked(ctx, taskID)
	if err != nil {
		return err
	}
	if !exists || cur.Epoch != lease.Epoch || (lease.OwnerPeer != "" && cur.OwnerPeer != lease.OwnerPeer) {
		return fmt.Errorf("%w: cannot release task %q epoch %d (current epoch %d)", ErrStaleLease, taskID, lease.Epoch, cur.Epoch)
	}
	if !cur.Active {
		return nil
	}
	released := cur
	released.Active = false
	raw, err := json.Marshal(leaseEnvelope{Lease: released, UpdatedAt: now})
	if err != nil {
		return err
	}
	return s.sink.AppendEvent(ctx, s.streamID(taskID), EventLogKindLease, raw)
}

// AppendStep appends record into EventLogSink after enforcing lease epoch fencing.
func (s *EventLogStepStore) AppendStep(ctx context.Context, record StepRecord) error {
	record.TaskID = strings.TrimSpace(record.TaskID)
	if record.TaskID == "" {
		return fmt.Errorf("task id is required")
	}
	if record.EventKind == "" {
		return fmt.Errorf("event kind is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	cur, exists, err := s.readLeaseUnlocked(ctx, record.TaskID)
	if err != nil {
		return err
	}
	if !exists {
		if record.LeaseEpoch != 0 {
			return fmt.Errorf("%w: task %q has no lease for epoch %d", ErrStaleLease, record.TaskID, record.LeaseEpoch)
		}
	} else {
		if record.LeaseEpoch != cur.Epoch || !cur.Active || !now.Before(cur.ExpiresAt) ||
			(record.OwnerPeer != "" && cur.OwnerPeer != "" && record.OwnerPeer != cur.OwnerPeer) {
			return fmt.Errorf("%w: task %q write epoch %d rejected (current epoch %d, active=%v)", ErrStaleLease, record.TaskID, record.LeaseEpoch, cur.Epoch, cur.Active)
		}
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return s.sink.AppendEvent(ctx, s.streamID(record.TaskID), EventLogKindStep, raw)
}

// LoadSteps decodes all durable.step entries from the task's EventLogSink stream in order.
func (s *EventLogStepStore) LoadSteps(ctx context.Context, taskID string) ([]StepRecord, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	entries, err := s.sink.ReadStream(ctx, s.streamID(taskID))
	if err != nil {
		return nil, err
	}
	var out []StepRecord
	var seq uint64
	for _, e := range entries {
		if e.Kind != EventLogKindStep {
			continue
		}
		var rec StepRecord
		if err := json.Unmarshal(e.Payload, &rec); err != nil {
			return nil, fmt.Errorf("decode durable step from eventlog stream %q: %w", e.StreamID, err)
		}
		seq++
		rec.LogSeq = seq
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = e.Timestamp
		}
		out = append(out, rec)
	}
	return out, nil
}

// MirroredStepLog wraps a primary ACID StepLog (typically SQLiteStepStore) and
// mirrors every committed step and lease transition into an EventLogSink for
// cross-peer replication in Wave 2.
type MirroredStepLog struct {
	primary      StepLog
	sink         EventLogSink
	streamPrefix string
}

var (
	_ StepLog     = (*MirroredStepLog)(nil)
	_ LeaseFencer = (*MirroredStepLog)(nil)
)

// NewMirroredStepLog creates a dual-write StepLog that commits to primary first
// and then publishes committed records to sink.
func NewMirroredStepLog(primary StepLog, sink EventLogSink, streamPrefix string) *MirroredStepLog {
	if strings.TrimSpace(streamPrefix) == "" {
		streamPrefix = DefaultEventLogStreamPrefix
	}
	return &MirroredStepLog{
		primary:      primary,
		sink:         sink,
		streamPrefix: streamPrefix,
	}
}

func (m *MirroredStepLog) streamID(taskID string) string {
	return m.streamPrefix + strings.TrimSpace(taskID)
}

func (m *MirroredStepLog) now() time.Time {
	if cp, ok := m.primary.(interface{ now() time.Time }); ok {
		return cp.now()
	}
	return time.Now().UTC()
}

func (m *MirroredStepLog) mirrorLease(ctx context.Context, lease Lease) error {
	if m.sink == nil {
		return nil
	}
	raw, err := json.Marshal(leaseEnvelope{Lease: lease, UpdatedAt: time.Now().UTC()})
	if err != nil {
		return err
	}
	return m.sink.AppendEvent(ctx, m.streamID(lease.TaskID), EventLogKindLease, raw)
}

func (m *MirroredStepLog) AppendStep(ctx context.Context, record StepRecord) error {
	if err := m.primary.AppendStep(ctx, record); err != nil {
		return err
	}
	if m.sink == nil {
		return nil
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return m.sink.AppendEvent(ctx, m.streamID(record.TaskID), EventLogKindStep, raw)
}

func (m *MirroredStepLog) LoadSteps(ctx context.Context, taskID string) ([]StepRecord, error) {
	return m.primary.LoadSteps(ctx, taskID)
}

func (m *MirroredStepLog) AcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	lease, err := m.primary.AcquireLease(ctx, taskID, ownerPeer, ttl)
	if err != nil {
		return Lease{}, err
	}
	if err := m.mirrorLease(ctx, lease); err != nil {
		_ = m.primary.ReleaseLease(context.Background(), lease)
		return Lease{}, err
	}
	return lease, nil
}

func (m *MirroredStepLog) RenewLease(ctx context.Context, lease Lease, ttl time.Duration) (Lease, error) {
	renewed, err := m.primary.RenewLease(ctx, lease, ttl)
	if err != nil {
		return Lease{}, err
	}
	if err := m.mirrorLease(ctx, renewed); err != nil {
		return renewed, err
	}
	return renewed, nil
}

func (m *MirroredStepLog) ReleaseLease(ctx context.Context, lease Lease) error {
	if err := m.primary.ReleaseLease(ctx, lease); err != nil {
		return err
	}
	released := lease
	released.Active = false
	return m.mirrorLease(ctx, released)
}

func (m *MirroredStepLog) CurrentLease(ctx context.Context, taskID string) (Lease, bool, error) {
	if f, ok := m.primary.(LeaseFencer); ok {
		return f.CurrentLease(ctx, taskID)
	}
	return Lease{}, false, nil
}

func (m *MirroredStepLog) ForceAcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	f, ok := m.primary.(LeaseFencer)
	if !ok {
		return m.AcquireLease(ctx, taskID, ownerPeer, ttl)
	}
	lease, err := f.ForceAcquireLease(ctx, taskID, ownerPeer, ttl)
	if err != nil {
		return Lease{}, err
	}
	if err := m.mirrorLease(ctx, lease); err != nil {
		return lease, err
	}
	return lease, nil
}
