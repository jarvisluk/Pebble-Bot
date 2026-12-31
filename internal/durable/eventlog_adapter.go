package durable

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

const DefaultEventLogStreamPrefix, EventLogKindStep, EventLogKindLease = "task:", "durable.step", "durable.lease"

type EventLogEntry struct {
	StreamID   string    `json:"streamId"`
	Kind       string    `json:"kind"`
	Payload    []byte    `json:"payload"`
	AuthorPeer string    `json:"authorPeer,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}
type EventLogSink interface {
	AppendEvent(ctx context.Context, streamID, kind string, payload []byte) error
	ReadStream(ctx context.Context, streamID string) ([]EventLogEntry, error)
}
type leaseEnvelope struct {
	Lease     Lease     `json:"lease"`
	UpdatedAt time.Time `json:"updatedAt"`
}
type EventLogOption func(*EventLogStepStore)

func WithEventLogStreamPrefix(prefix string) EventLogOption {
	return func(s *EventLogStepStore) {
		if strings.TrimSpace(prefix) != "" {
			s.streamPrefix = prefix
		}
	}
}
func WithEventLogClock(clock func() time.Time) EventLogOption {
	return func(s *EventLogStepStore) {
		if clock != nil {
			s.clock = clock
		}
	}
}

type eventLogLeaseCursor struct {
	seenLen int
	best    Lease
	bestUp  time.Time
	found   bool
}

const maxEventLogLeaseCacheEntries = 1024

type EventLogStepStore struct {
	sink          EventLogSink
	streamPrefix  string
	clock         func() time.Time
	mu            sync.Mutex
	leaseCache    map[string]eventLogLeaseCursor
	localRenewals map[string]Lease
}

var _ StepLog = (*EventLogStepStore)(nil)
var _ LeaseFencer = (*EventLogStepStore)(nil)

func NewEventLogStepStore(sink EventLogSink, opts ...EventLogOption) *EventLogStepStore {
	s := &EventLogStepStore{
		sink:          sink,
		streamPrefix:  DefaultEventLogStreamPrefix,
		clock:         func() time.Time { return time.Now().UTC() },
		leaseCache:    make(map[string]eventLogLeaseCursor),
		localRenewals: make(map[string]Lease),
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
type eventLogTailReader interface {
	ReadStreamFrom(ctx context.Context, streamID string, afterIdx int) ([]EventLogEntry, int, error)
}
type eventLogLeaseTailReader interface {
	ReadLeaseTailFrom(ctx context.Context, streamID string, afterIdx int) ([]EventLogEntry, int, error)
}

func (s *EventLogStepStore) readLeaseUnlocked(ctx context.Context, taskID string) (Lease, bool, error) {
	cur, hasCur := s.leaseCache[taskID]
	var (
		entries  []EventLogEntry
		totalLen int
		startIdx int
		err      error
		best     Lease
		bestUp   time.Time
		found    bool
	)
	if hasCur {
		best, bestUp, found = cur.best, cur.bestUp, cur.found
		startIdx = cur.seenLen
	}
	if ltr, ok := s.sink.(eventLogLeaseTailReader); ok {
		entries, totalLen, err = ltr.ReadLeaseTailFrom(ctx, s.streamID(taskID), startIdx)
		if err != nil {
			return Lease{}, false, err
		}
		if totalLen < startIdx {
			best, bestUp, found, startIdx = Lease{}, time.Time{}, false, 0
			entries, totalLen, err = ltr.ReadLeaseTailFrom(ctx, s.streamID(taskID), 0)
			if err != nil {
				return Lease{}, false, err
			}
		}
		if len(entries) == 0 && totalLen == startIdx && hasCur {
			return s.applyLocalRenewalLocked(taskID, best, found), found, nil
		}
		startIdx = 0
	} else if tr, ok := s.sink.(eventLogTailReader); ok {
		entries, totalLen, err = tr.ReadStreamFrom(ctx, s.streamID(taskID), startIdx)
		if err != nil {
			return Lease{}, false, err
		}
		if totalLen < startIdx {
			// Stream was truncated or replaced; re-read from the start.
			best, bestUp, found, startIdx = Lease{}, time.Time{}, false, 0
			entries, totalLen, err = tr.ReadStreamFrom(ctx, s.streamID(taskID), 0)
			if err != nil {
				return Lease{}, false, err
			}
		}
		if len(entries) == 0 && totalLen == startIdx && hasCur {
			return s.applyLocalRenewalLocked(taskID, best, found), found, nil
		}
		startIdx = 0
	} else {
		entries, err = s.sink.ReadStream(ctx, s.streamID(taskID))
		if err != nil {
			return Lease{}, false, err
		}
		totalLen = len(entries)
		if hasCur && totalLen >= cur.seenLen {
			startIdx = cur.seenLen
		} else {
			best, bestUp, found, startIdx = Lease{}, time.Time{}, false, 0
		}
	}
	for i := startIdx; i < len(entries); i++ {
		e := &entries[i]
		if e.Kind != EventLogKindLease {
			continue
		}
		var env leaseEnvelope
		if err := unmarshalLeaseEnvelopeFast(e.Payload, &env); err != nil {
			continue
		}
		if !found {
			best, bestUp, found = env.Lease, env.UpdatedAt, true
			continue
		}
		if env.Lease.Epoch > best.Epoch {
			best, bestUp = env.Lease, env.UpdatedAt
			continue
		}
		if env.Lease.Epoch < best.Epoch {
			continue
		}
		if env.Lease.OwnerPeer > best.OwnerPeer {
			best, bestUp = env.Lease, env.UpdatedAt
			continue
		}
		if env.Lease.OwnerPeer < best.OwnerPeer {
			continue
		}
		if !env.Lease.Active && best.Active {
			best, bestUp = env.Lease, env.UpdatedAt
		} else if env.Lease.Active == best.Active && !env.UpdatedAt.Before(bestUp) {
			best, bestUp = env.Lease, env.UpdatedAt
		}
	}
	if s.leaseCache == nil || len(s.leaseCache) >= maxEventLogLeaseCacheEntries {
		s.leaseCache = make(map[string]eventLogLeaseCursor, 64)
	}
	s.leaseCache[taskID] = eventLogLeaseCursor{
		seenLen: totalLen,
		best:    best,
		bestUp:  bestUp,
		found:   found,
	}
	return s.applyLocalRenewalLocked(taskID, best, found), found, nil
}

func (s *EventLogStepStore) applyLocalRenewalLocked(taskID string, best Lease, found bool) Lease {
	if !found || len(s.localRenewals) == 0 {
		return best
	}
	lr, ok := s.localRenewals[taskID]
	if !ok {
		return best
	}
	if best.Active && lr.Epoch == best.Epoch && lr.OwnerPeer == best.OwnerPeer {
		if lr.ExpiresAt.After(best.ExpiresAt) {
			best.ExpiresAt = lr.ExpiresAt
		}
		return best
	}
	if best.Epoch > lr.Epoch || !best.Active || best.OwnerPeer != lr.OwnerPeer {
		delete(s.localRenewals, taskID)
	}
	return best
}
func (s *EventLogStepStore) CurrentLease(ctx context.Context, taskID string) (Lease, bool, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return Lease{}, false, fmt.Errorf("task id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLeaseUnlocked(ctx, taskID)
}
func (s *EventLogStepStore) AcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	return s.acquireLease(ctx, taskID, ownerPeer, ttl, false)
}
func (s *EventLogStepStore) ForceAcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	return s.acquireLease(ctx, taskID, ownerPeer, ttl, true)
}
func (s *EventLogStepStore) acquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration, force bool) (Lease, error) {
	taskID, ownerPeer = strings.TrimSpace(taskID), strings.TrimSpace(ownerPeer)
	if taskID == "" {
		return Lease{}, fmt.Errorf("task id is required")
	}
	if ownerPeer == "" {
		return Lease{}, fmt.Errorf("owner peer is required")
	}
	zzSet(ttl <= 0, &ttl, DefaultLeaseTTL)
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
	lease := Lease{TaskID: taskID, OwnerPeer: ownerPeer, Epoch: nextEpoch, AcquiredAt: now, ExpiresAt: now.Add(ttl), Active: true}
	raw, err := marshalLeaseEnvelopeFast(leaseEnvelope{Lease: lease, UpdatedAt: now})
	if err != nil {
		return Lease{}, err
	}
	if err := s.sink.AppendEvent(ctx, s.streamID(taskID), EventLogKindLease, raw); err != nil {
		return Lease{}, err
	}
	delete(s.localRenewals, taskID)
	return lease, nil
}
func (s *EventLogStepStore) RenewLease(ctx context.Context, lease Lease, ttl time.Duration) (Lease, error) {
	taskID := strings.TrimSpace(lease.TaskID)
	if taskID == "" || lease.Epoch == 0 {
		return Lease{}, fmt.Errorf("%w: invalid lease", ErrStaleLease)
	}
	zzSet(ttl <= 0, &ttl, DefaultLeaseTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	cur, exists, err := s.readLeaseUnlocked(ctx, taskID)
	if err != nil {
		return Lease{}, err
	}
	if !exists || cur.Epoch != lease.Epoch || !cur.Active || !now.Before(cur.ExpiresAt) || (lease.OwnerPeer != "" && cur.OwnerPeer != lease.OwnerPeer) {
		return Lease{}, fmt.Errorf("%w: cannot renew task %q epoch %d (current epoch %d)", ErrStaleLease, taskID, lease.Epoch, cur.Epoch)
	}
	renewed := cur
	renewed.ExpiresAt = now.Add(ttl)
	renewed.Active = true
	if s.localRenewals == nil {
		s.localRenewals = make(map[string]Lease)
	} else if len(s.localRenewals) >= maxEventLogLeaseCacheEntries {
		for k, v := range s.localRenewals {
			if !now.Before(v.ExpiresAt) {
				delete(s.localRenewals, k)
			}
		}
	}
	s.localRenewals[taskID] = renewed
	return renewed, nil
}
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
		delete(s.localRenewals, taskID)
		return nil
	}
	released := cur
	released.Active = false
	raw, err := marshalLeaseEnvelopeFast(leaseEnvelope{Lease: released, UpdatedAt: now})
	if err != nil {
		return err
	}
	if err := s.sink.AppendEvent(ctx, s.streamID(taskID), EventLogKindLease, raw); err != nil {
		return err
	}
	delete(s.localRenewals, taskID)
	return nil
}
func (s *EventLogStepStore) AppendStep(ctx context.Context, record StepRecord) error {
	if record.TaskID = strings.TrimSpace(record.TaskID); record.TaskID == "" {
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
		if record.LeaseEpoch != cur.Epoch || !cur.Active || !now.Before(cur.ExpiresAt) || (record.OwnerPeer != "" && cur.OwnerPeer != "" && record.OwnerPeer != cur.OwnerPeer) {
			return fmt.Errorf("%w: task %q write epoch %d rejected (current epoch %d, active=%v)", ErrStaleLease, record.TaskID, record.LeaseEpoch, cur.Epoch, cur.Active)
		}
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	raw, err := marshalStepRecordFast(record)
	if err != nil {
		return err
	}
	return s.sink.AppendEvent(ctx, s.streamID(record.TaskID), EventLogKindStep, raw)
}
func (s *EventLogStepStore) LoadSteps(ctx context.Context, taskID string) ([]StepRecord, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	entries, err := s.sink.ReadStream(ctx, s.streamID(taskID))
	if err != nil {
		return nil, err
	}
	out := make([]StepRecord, 0, len(entries))
	var seq uint64
	var lastOwner, lastStepKind string
	var payloadSlab []byte
	for i := range entries {
		e := &entries[i]
		if e.Kind != EventLogKindStep {
			continue
		}
		var rec StepRecord
		if err := unmarshalStepRecordFastWithHints(e.Payload, &rec, taskID, lastOwner, lastStepKind, &payloadSlab); err != nil {
			return nil, fmt.Errorf("decode durable step from eventlog stream %q: %w", e.StreamID, err)
		}
		if rec.OwnerPeer != "" {
			lastOwner = rec.OwnerPeer
		}
		if rec.StepKind != "" {
			lastStepKind = rec.StepKind
		}
		seq++
		if rec.LogSeq = seq; rec.CreatedAt.IsZero() {
			rec.CreatedAt = e.Timestamp
		}
		out = append(out, rec)
	}
	return out, nil
}

type MirroredStepLog struct {
	primary      StepLog
	sink         EventLogSink
	streamPrefix string
}

var _ StepLog = (*MirroredStepLog)(nil)
var _ LeaseFencer = (*MirroredStepLog)(nil)

func NewMirroredStepLog(primary StepLog, sink EventLogSink, streamPrefix string) *MirroredStepLog {
	zzSet(strings.TrimSpace(streamPrefix) == "", &streamPrefix, DefaultEventLogStreamPrefix)
	return &MirroredStepLog{primary: primary, sink: sink, streamPrefix: streamPrefix}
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
	raw, err := marshalLeaseEnvelopeFast(leaseEnvelope{Lease: lease, UpdatedAt: m.now()})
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
	raw, err := marshalStepRecordFast(record)
	if err != nil {
		return err
	}
	return m.sink.AppendEvent(ctx, m.streamID(record.TaskID), EventLogKindStep, raw)
}
func (m *MirroredStepLog) LoadSteps(ctx context.Context, taskID string) ([]StepRecord, error) {
	return m.primary.LoadSteps(ctx, taskID)
}
func (m *MirroredStepLog) loadStepsReadOnly(ctx context.Context, taskID string) ([]StepRecord, error) {
	if loader, ok := m.primary.(readOnlyStepsLoader); ok {
		return loader.loadStepsReadOnly(ctx, taskID)
	}
	return m.primary.LoadSteps(ctx, taskID)
}
func (m *MirroredStepLog) LoadCompletedStep(ctx context.Context, taskID string, stepSeq uint64) (StepResult, bool, error) {
	if loader, ok := m.primary.(completedStepLoader); ok {
		return loader.LoadCompletedStep(ctx, taskID, stepSeq)
	}
	steps, err := m.loadStepsReadOnly(ctx, taskID)
	if err != nil || len(steps) == 0 {
		return StepResult{}, false, err
	}
	snap, err := Replay(taskID, steps)
	if err != nil {
		return StepResult{}, false, err
	}
	res, ok := snap.CompletedSteps[stepSeq]
	return res, ok, nil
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
	// Volatile lease heartbeat renewals update the local durable_leases table
	// in-place without writing immutable Ed25519 events to eventlog. Only real
	// lease state transitions (Acquire, ForceAcquire/Epoch bump, Release) are
	// mirrored to eventlog.
	if renewed.Epoch != lease.Epoch || renewed.OwnerPeer != lease.OwnerPeer || renewed.Active != lease.Active {
		if err := m.mirrorLease(ctx, renewed); err != nil {
			return renewed, err
		}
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
