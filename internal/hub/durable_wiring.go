package hub

import (
	"bot-hub/internal/durable"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type durableTaskInput struct {
	BotID       string `json:"botId"`
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	Harness     string `json:"harness,omitempty"`
	Model       string `json:"model,omitempty"`
	DeviceID    string `json:"deviceId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	ProjectID   string `json:"projectId,omitempty"`
}

type durableTurnStepInput struct {
	Harness  string `json:"harness,omitempty"`
	Model    string `json:"model,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
	FollowUp bool   `json:"followUp,omitempty"`
}

type durableTurnStepOutput struct {
	SessionID  string   `json:"sessionId,omitempty"`
	Model      string   `json:"model,omitempty"`
	DurationMs int64    `json:"durationMs,omitempty"`
	TextLen    int      `json:"textLen,omitempty"`
	Tools      []string `json:"tools,omitempty"`
}

func (h *Hub) durableOwnerPeerIDLocked() string {
	if h.durableEventLog != nil {
		pid := h.durableEventLog.PeerID()
		return hex.EncodeToString(pid[:])
	}
	var nodeID, nodeName string
	h.lanesMu.RLock()
	if h.cfg != nil && h.cfg.Node != nil {
		nodeID = strings.TrimSpace(h.cfg.Node.ID)
		nodeName = strings.TrimSpace(h.cfg.Node.Name)
	}
	h.lanesMu.RUnlock()
	if nodeID != "" {
		return nodeID
	}
	if nodeName != "" {
		return nodeName
	}
	if host := strings.TrimSpace(h.HostID()); host != "" {
		return host
	}
	return "local"
}

func (h *Hub) durableDBPath() string {
	if h.store != nil {
		p := strings.TrimSpace(h.store.DBPath())
		if p != "" && p != ":memory:" {
			return filepath.Join(filepath.Dir(p), "durable.db")
		}
	}
	return ":memory:"
}

func (h *Hub) initDurableRuntime() {
	if h == nil {
		return
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	h.ensureDurableLocked()
}

func (h *Hub) ensureDurableLocked() *durable.Engine {
	if h.durableClosed {
		return nil
	}
	if h.durableLeases == nil {
		h.durableLeases = make(map[string]durable.Lease)
	}
	if h.durableStepDB == nil {
		dbPath := h.durableDBPath()
		st, err := durable.OpenSQLiteStepStore(dbPath)
		if err != nil && dbPath != ":memory:" {
			log.Printf("[durable] open %s failed (%v); falling back to in-memory step store", dbPath, err)
			st, err = durable.OpenSQLiteStepStore(":memory:")
		}
		if err != nil {
			log.Printf("[durable] failed to initialize step store: %v", err)
			return nil
		}
		h.durableStepDB = st
	}
	if h.durableEngine == nil {
		h.rebuildDurableEngineLocked()
	}
	return h.durableEngine
}

func (h *Hub) rebuildDurableEngineLocked() {
	if h.durableStepDB == nil {
		h.durableStepLog = nil
		h.durableEngine = nil
		return
	}
	var stepLog durable.StepLog = h.durableStepDB
	if h.durableEventLog != nil {
		if mirrored, err := durable.NewMirroredEventLogStepStore(h.durableStepDB, h.durableEventLog, durable.DefaultEventLogStreamPrefix); err == nil {
			stepLog = mirrored
		} else {
			log.Printf("[durable] attach eventlog mirror failed: %v", err)
		}
	}
	h.durableStepLog = stepLog
	if h.store != nil && h.durableEventLog != nil {
		h.eventLogBridge = state.NewEventLogBridge(h.store, h.durableEventLog, h.HostID())
	} else {
		h.eventLogBridge = nil
	}
	h.durableEngine = durable.NewEngine(stepLog, durable.EngineOptions{
		OwnerPeer:         h.durableOwnerPeerIDLocked(),
		LeaseTTL:          durable.DefaultLeaseTTL,
		HeartbeatInterval: durable.DefaultLeaseTTL / 3,
	})
}

// DurableEngine returns the Hub's durable task execution engine.
func (h *Hub) DurableEngine() *durable.Engine {
	if h == nil {
		return nil
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	return h.ensureDurableLocked()
}

// DurableStepLog returns the Hub's active durable StepLog (SQLiteStepStore or
// MirroredStepLog when an *eventlog.Log is attached).
func (h *Hub) DurableStepLog() durable.StepLog {
	if h == nil {
		return nil
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	h.ensureDurableLocked()
	return h.durableStepLog
}

// AttachEventLog attaches an external *eventlog.Log to the Hub so all durable task
// placement, lease, and step records mirror automatically into the replicated causal log.
// Passing nil detaches the event log while preserving the local SQLite step store.
// The caller retains ownership of evLog's Close lifecycle.
func (h *Hub) AttachEventLog(evLog *eventlog.Log) {
	if h == nil {
		return
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	if h.durableClosed {
		return
	}
	if h.durableOwnsLog && h.durableEventLog != nil && h.durableEventLog != evLog {
		_ = h.durableEventLog.Close()
	}
	h.durableEventLog = evLog
	h.durableOwnsLog = false
	h.ensureDurableLocked()
	h.rebuildDurableEngineLocked()
}

// OpenEventLog opens a Hub-owned *eventlog.Log and attaches it to the Hub's durable
// engine. The log is automatically closed when Hub.Close() runs.
func (h *Hub) OpenEventLog(dbPath string, privKey ed25519.PrivateKey, opts ...eventlog.Option) (*eventlog.Log, error) {
	if h == nil {
		return nil, errors.New("hub is nil")
	}
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	evLog, err := eventlog.Open(dbPath, privKey, opts...)
	if err != nil {
		return nil, err
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	if h.durableClosed {
		_ = evLog.Close()
		return nil, ErrHubClosed
	}
	if h.durableOwnsLog && h.durableEventLog != nil {
		_ = h.durableEventLog.Close()
	}
	h.durableEventLog = evLog
	h.durableOwnsLog = true
	h.ensureDurableLocked()
	h.rebuildDurableEngineLocked()
	return evLog, nil
}

func (h *Hub) EventLog() *eventlog.Log {
	if h == nil {
		return nil
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	return h.durableEventLog
}

func (h *Hub) EventLogBridge() *state.EventLogBridge {
	if h == nil {
		return nil
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	return h.eventLogBridge
}

// GetDurableTaskSnapshot replays and returns the durable TaskSnapshot for taskID.
func (h *Hub) GetDurableTaskSnapshot(ctx context.Context, taskID string) (*durable.TaskSnapshot, error) {
	eng := h.DurableEngine()
	if eng == nil {
		return nil, durable.ErrTaskNotFound
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return eng.Inspect(ctx, taskID)
}

// DurableTaskLease returns the currently held active durable lease for taskID, if any.
func (h *Hub) DurableTaskLease(taskID string) (durable.Lease, bool) {
	if h == nil {
		return durable.Lease{}, false
	}
	h.durableMu.Lock()
	defer h.durableMu.Unlock()
	l, ok := h.durableLeases[strings.TrimSpace(taskID)]
	return l, ok
}

func (h *Hub) closeDurable() {
	if h == nil {
		return
	}
	h.durableMu.Lock()
	if h.durableClosed {
		h.durableMu.Unlock()
		return
	}
	h.durableClosed = true
	stepLog := h.durableStepLog
	stepDB := h.durableStepDB
	evLog := h.durableEventLog
	ownsLog := h.durableOwnsLog
	leases := make([]durable.Lease, 0, len(h.durableLeases))
	for _, l := range h.durableLeases {
		leases = append(leases, l)
	}
	h.durableLeases = nil
	h.durableStepLog = nil
	h.durableEngine = nil
	h.durableStepDB = nil
	h.durableEventLog = nil
	h.eventLogBridge = nil
	h.durableOwnsLog = false
	h.durableMu.Unlock()

	if stepLog != nil && len(leases) > 0 {
		relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		for _, l := range leases {
			_ = stepLog.ReleaseLease(relCtx, l)
		}
		cancel()
	}
	if stepDB != nil {
		_ = stepDB.Close()
	}
	if ownsLog && evLog != nil {
		_ = evLog.Close()
	}
}

func (h *Hub) recordDurableTaskCreatedAndPlaced(task state.BotTask, rec taskPlacementRecord) {
	eng := h.DurableEngine()
	if eng == nil || strings.TrimSpace(task.ID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	workspaceID := strings.TrimSpace(task.WorkspaceID)
	if workspaceID == "" {
		workspaceID = strings.TrimSpace(rec.TargetWorkspaceID)
	}
	if _, err := eng.CreateTask(ctx, task.ID, durableTaskInput{
		BotID:       task.BotID,
		Kind:        task.Kind,
		Title:       task.Title,
		Harness:     task.Harness,
		Model:       task.Model,
		DeviceID:    task.DeviceID,
		WorkspaceID: workspaceID,
		ProjectID:   strings.TrimSpace(rec.ProjectID),
	}); err != nil && !errors.Is(err, durable.ErrTaskExists) {
		log.Printf("[durable] create task=%s failed: %v", task.ID, err)
		return
	}
	d := rec.Decision
	if d.Mode != "" {
		if _, err := eng.PlaceTask(ctx, task.ID, durable.PlacementMeta{
			Mode:        string(d.Mode),
			BrainPeerID: d.BrainPeerID,
			HandsPeerID: d.HandsPeerID,
			Harness:     d.SelectedHarness,
			Reason:      d.Reason,
		}); err != nil && !errors.Is(err, durable.ErrInvalidTransition) {
			log.Printf("[durable] place task=%s failed: %v", task.ID, err)
		}
	}
}

type durableTaskRunHandle struct {
	hub           *Hub
	taskID        string
	durableTaskID string
	stepLog       durable.StepLog
	lease         durable.Lease
	nextStepSeq   uint64

	mu        sync.Mutex
	closed    bool
	lostLease bool
	hbStop    chan struct{}
	hbWG      sync.WaitGroup
}

func (h *Hub) beginDurableTaskRun(ctx context.Context, task state.BotTask, isFollowUp bool) *durableTaskRunHandle {
	if h == nil || strings.TrimSpace(task.ID) == "" {
		return nil
	}
	h.durableMu.Lock()
	eng := h.ensureDurableLocked()
	stepLog := h.durableStepLog
	ownerPeer := h.durableOwnerPeerIDLocked()
	h.durableMu.Unlock()
	if eng == nil || stepLog == nil {
		return nil
	}

	opCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	durableID := task.ID
	snap, err := eng.Inspect(opCtx, durableID)
	if errors.Is(err, durable.ErrTaskNotFound) {
		snap, err = eng.CreateTask(opCtx, durableID, durableTaskInput{
			BotID:    task.BotID,
			Kind:     task.Kind,
			Title:    task.Title,
			Harness:  task.Harness,
			Model:    task.Model,
			DeviceID: task.DeviceID,
		})
	}
	if err != nil {
		log.Printf("[durable] inspect/create task=%s failed: %v", task.ID, err)
		return nil
	}
	// Follow-up turns sent to an already-completed worker task open a fresh durable
	// continuation stream so completed snapshots stay immutable and valid.
	if snap.State.IsTerminal() {
		if !isFollowUp {
			return nil
		}
		durableID = fmt.Sprintf("%s:followup:%d", task.ID, task.DispatchSeq)
		snap, err = eng.CreateTask(opCtx, durableID, durableTaskInput{
			BotID:    task.BotID,
			Kind:     task.Kind,
			Title:    task.Title,
			Harness:  task.Harness,
			Model:    task.Model,
			DeviceID: task.DeviceID,
		})
		if err != nil && !errors.Is(err, durable.ErrTaskExists) {
			return nil
		}
		if snap == nil {
			snap, err = eng.Inspect(opCtx, durableID)
			if err != nil {
				return nil
			}
		}
	}

	var lease durable.Lease
	if isFollowUp {
		if f, ok := stepLog.(durable.LeaseFencer); ok {
			lease, err = f.ForceAcquireLease(opCtx, durableID, ownerPeer, durable.DefaultLeaseTTL)
		} else {
			lease, err = stepLog.AcquireLease(opCtx, durableID, ownerPeer, durable.DefaultLeaseTTL)
		}
	} else {
		lease, err = stepLog.AcquireLease(opCtx, durableID, ownerPeer, durable.DefaultLeaseTTL)
		if errors.Is(err, durable.ErrLeaseHeld) {
			if f, ok := stepLog.(durable.LeaseFencer); ok {
				lease, err = f.ForceAcquireLease(opCtx, durableID, ownerPeer, durable.DefaultLeaseTTL)
			}
		}
	}
	if err != nil {
		log.Printf("[durable] acquire lease task=%s failed: %v", durableID, err)
		return nil
	}

	now := time.Now().UTC()
	if snap.State == durable.StateRunning || snap.State == durable.StateAwaitingApproval || snap.State == durable.StateResuming {
		_ = stepLog.AppendStep(opCtx, durable.StepRecord{
			TaskID:     durableID,
			EventKind:  durable.EventTaskStateChanged,
			State:      durable.StateResuming,
			LeaseEpoch: lease.Epoch,
			OwnerPeer:  lease.OwnerPeer,
			CreatedAt:  now,
		})
	}
	_ = stepLog.AppendStep(opCtx, durable.StepRecord{
		TaskID:     durableID,
		EventKind:  durable.EventTaskStateChanged,
		State:      durable.StateRunning,
		LeaseEpoch: lease.Epoch,
		OwnerPeer:  lease.OwnerPeer,
		CreatedAt:  now,
	})

	h.durableMu.Lock()
	if h.durableLeases != nil {
		h.durableLeases[task.ID] = lease
	}
	h.durableMu.Unlock()

	handle := &durableTaskRunHandle{
		hub:           h,
		taskID:        task.ID,
		durableTaskID: durableID,
		stepLog:       stepLog,
		lease:         lease,
		nextStepSeq:   snap.LastStepSeq + 1,
		hbStop:        make(chan struct{}),
	}

	hbInterval := durable.DefaultLeaseTTL / 3
	handle.hbWG.Add(1)
	go func() {
		defer handle.hbWG.Done()
		ticker := time.NewTicker(hbInterval)
		defer ticker.Stop()
		for {
			select {
			case <-handle.hbStop:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				handle.mu.Lock()
				curLease := handle.lease
				handle.mu.Unlock()
				rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Second)
				renewed, rErr := stepLog.RenewLease(rctx, curLease, durable.DefaultLeaseTTL)
				rcancel()
				if rErr != nil {
					if errors.Is(rErr, durable.ErrStaleLease) {
						handle.mu.Lock()
						handle.lostLease = true
						handle.mu.Unlock()
						return
					}
					continue
				}
				handle.mu.Lock()
				handle.lease = renewed
				handle.mu.Unlock()
				h.durableMu.Lock()
				if h.durableLeases != nil {
					if cur, ok := h.durableLeases[task.ID]; ok && cur.Epoch == renewed.Epoch {
						h.durableLeases[task.ID] = renewed
					}
				}
				h.durableMu.Unlock()
			}
		}
	}()

	return handle
}

func (r *durableTaskRunHandle) beginTurnStep(stepKind string, in durableTurnStepInput) uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	if r.closed || r.lostLease {
		r.mu.Unlock()
		return 0
	}
	seq := r.nextStepSeq
	r.nextStepSeq++
	lease := r.lease
	r.mu.Unlock()

	raw, _ := json.Marshal(in)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.stepLog.AppendStep(ctx, durable.StepRecord{
		TaskID:         r.durableTaskID,
		StepSeq:        seq,
		EventKind:      durable.EventStepStarted,
		StepKind:       stepKind,
		Status:         durable.StepStatusStarted,
		LeaseEpoch:     lease.Epoch,
		OwnerPeer:      lease.OwnerPeer,
		IdempotencyKey: fmt.Sprintf("%s:%d", r.durableTaskID, seq),
		Payload:        raw,
		CreatedAt:      time.Now().UTC(),
	}); errors.Is(err, durable.ErrStaleLease) {
		r.mu.Lock()
		r.lostLease = true
		r.mu.Unlock()
	}
	return seq
}

func (r *durableTaskRunHandle) completeTurnStep(seq uint64, res *harness.TurnResult, turnErr error) {
	if r == nil || seq == 0 {
		return
	}
	r.mu.Lock()
	if r.closed || r.lostLease {
		r.mu.Unlock()
		return
	}
	lease := r.lease
	r.mu.Unlock()

	rec := durable.StepRecord{
		TaskID:         r.durableTaskID,
		StepSeq:        seq,
		EventKind:      durable.EventStepCompleted,
		StepKind:       "harness_turn",
		LeaseEpoch:     lease.Epoch,
		OwnerPeer:      lease.OwnerPeer,
		IdempotencyKey: fmt.Sprintf("%s:%d", r.durableTaskID, seq),
		CreatedAt:      time.Now().UTC(),
	}
	if turnErr != nil {
		if errors.Is(turnErr, context.Canceled) || errors.Is(turnErr, context.DeadlineExceeded) {
			// Leave step unfinished on cancellation so a subsequent failover resume can replay cleanly.
			return
		}
		rec.Status = durable.StepStatusFailed
		rec.Error = turnErr.Error()
	} else {
		rec.Status = durable.StepStatusDone
		out := durableTurnStepOutput{}
		if res != nil {
			out.SessionID = res.SessionID
			out.Model = res.Model
			out.DurationMs = res.DurationMs
			out.TextLen = len(res.Text)
			if len(res.Tools) > 0 {
				out.Tools = append([]string(nil), res.Tools...)
			}
		}
		rec.Payload, _ = json.Marshal(out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.stepLog.AppendStep(ctx, rec); errors.Is(err, durable.ErrStaleLease) {
		r.mu.Lock()
		r.lostLease = true
		r.mu.Unlock()
	}
}

func (r *durableTaskRunHandle) finishCompleted(output string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed || r.lostLease {
		r.mu.Unlock()
		return
	}
	lease := r.lease
	r.mu.Unlock()

	payload, _ := json.Marshal(map[string]any{"outputLen": len(output)})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.stepLog.AppendStep(ctx, durable.StepRecord{
		TaskID:     r.durableTaskID,
		EventKind:  durable.EventTaskStateChanged,
		State:      durable.StateCompleted,
		LeaseEpoch: lease.Epoch,
		OwnerPeer:  lease.OwnerPeer,
		Payload:    payload,
		CreatedAt:  time.Now().UTC(),
	}); errors.Is(err, durable.ErrStaleLease) {
		r.mu.Lock()
		r.lostLease = true
		r.mu.Unlock()
	}
}

func (r *durableTaskRunHandle) finishFailed(errMsg string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed || r.lostLease {
		r.mu.Unlock()
		return
	}
	lease := r.lease
	r.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.stepLog.AppendStep(ctx, durable.StepRecord{
		TaskID:     r.durableTaskID,
		EventKind:  durable.EventTaskStateChanged,
		State:      durable.StateFailed,
		LeaseEpoch: lease.Epoch,
		OwnerPeer:  lease.OwnerPeer,
		Error:      strings.TrimSpace(errMsg),
		CreatedAt:  time.Now().UTC(),
	}); errors.Is(err, durable.ErrStaleLease) {
		r.mu.Lock()
		r.lostLease = true
		r.mu.Unlock()
	}
}

func (r *durableTaskRunHandle) finishCancelled(reason string) {
	if r == nil || strings.TrimSpace(r.durableTaskID) == "" {
		return
	}
	r.hub.cancelDurableStream(r.durableTaskID, reason)
}

func (r *durableTaskRunHandle) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	hbStop := r.hbStop
	r.mu.Unlock()

	if hbStop != nil {
		close(hbStop)
	}
	r.hbWG.Wait()

	r.mu.Lock()
	lost := r.lostLease
	lease := r.lease
	r.mu.Unlock()

	r.hub.durableMu.Lock()
	if r.hub.durableLeases != nil {
		if cur, ok := r.hub.durableLeases[r.taskID]; ok && cur.Epoch == lease.Epoch {
			delete(r.hub.durableLeases, r.taskID)
		}
	}
	r.hub.durableMu.Unlock()

	if !lost && r.stepLog != nil && lease.Epoch > 0 {
		relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = r.stepLog.ReleaseLease(relCtx, lease)
		cancel()
	}
}

func (h *Hub) cancelDurableStream(durableTaskID, reason string) {
	eng := h.DurableEngine()
	targetID := strings.TrimSpace(durableTaskID)
	if eng == nil || targetID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = eng.CancelTask(ctx, targetID, strings.TrimSpace(reason))
}

func (h *Hub) cancelDurableTask(taskID, reason string) {
	id := strings.TrimSpace(taskID)
	if id == "" {
		return
	}
	targetID := id
	if lease, ok := h.DurableTaskLease(id); ok && strings.TrimSpace(lease.TaskID) != "" {
		targetID = strings.TrimSpace(lease.TaskID)
	}
	h.cancelDurableStream(targetID, reason)
}
