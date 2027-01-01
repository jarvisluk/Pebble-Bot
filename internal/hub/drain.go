package hub

import (
	"bot-hub/internal/state"
	"context"
	"errors"
	"sync"
	"time"
)

var ErrHubDraining = errors.New("hub is draining for update")

type DrainActivity struct {
	ActiveTurns   int `json:"activeTurns"`
	QueuedTurns   int `json:"queuedTurns"`
	ActiveTasks   int `json:"activeTasks"`
	PendingInputs int `json:"pendingInputs"`
}

func (a DrainActivity) Total() int   { return a.ActiveTurns + a.QueuedTurns + a.ActiveTasks }
func (a DrainActivity) IsIdle() bool { return a.Total() == 0 && a.PendingInputs == 0 }
func (h *Hub) IsDraining() bool {
	if h == nil {
		return false
	}
	h.drainMu.Lock()
	defer h.drainMu.Unlock()
	return h.draining
}
func (h *Hub) IsClosed() bool { return h.isClosed() }
func (h *Hub) BeginRoutineExecution() func() {
	if h == nil {
		return func() {}
	}
	h.activeSchedulerRoutines.Add(1)
	h.notifyDrainState()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.activeSchedulerRoutines.Add(-1)
			h.notifyDrainState()
		})
	}
}
func (h *Hub) BeginDrain(reason string) DrainActivity {
	if h == nil {
		return DrainActivity{}
	}
	h.drainMu.Lock()
	h.draining, h.drainReason = true, reason
	zzIf(h.drainStartedAt.IsZero(), func() { h.drainStartedAt = h.now() })
	h.drainMu.Unlock()
	h.cancelAllCacheProbes()
	h.notifyDrainState()
	return h.DrainActivity()
}
func (h *Hub) EndDrain() {
	if h == nil {
		return
	}
	h.drainMu.Lock()
	was := h.draining
	h.draining, h.drainReason, h.drainStartedAt = false, "", time.Time{}
	h.drainMu.Unlock()
	zzIf(was, func() { h.notifyDrainState() })
}
func (h *Hub) DrainActivity() DrainActivity {
	if h == nil {
		return DrainActivity{}
	}
	var act DrainActivity
	h.lanesMu.RLock()
	for _, lane := range h.lanes {
		zzIf(lane.busy.Load(), func() { act.ActiveTurns++ })
		if q := int(lane.queued.Load()); q > 0 {
			act.QueuedTurns += q
		}
	}
	h.lanesMu.RUnlock()
	h.tasksMu.Lock()
	nonRoutineTasks, routineTasks := 0, 0
	for _, st := range h.tasks {
		if st == nil || st.run == nil {
			continue
		}
		if st.run.kind == state.TaskKindRoutine {
			routineTasks++
		} else {
			nonRoutineTasks++
		}
	}
	h.tasksMu.Unlock()
	if schedRoutines := int(h.activeSchedulerRoutines.Load()); schedRoutines > routineTasks {
		routineTasks = schedRoutines
	}
	taskCount := nonRoutineTasks + routineTasks
	h.isolatedCancelsMu.Lock()
	isoCount := 0
	for _, m := range h.isolatedCancels {
		isoCount += len(m)
	}
	h.isolatedCancelsMu.Unlock()
	h.dreamMu.Lock()
	dreamCount := len(h.dreamActive)
	h.dreamMu.Unlock()
	extra := isoCount
	zzIf(dreamCount > extra, func() { extra = dreamCount })
	act.ActiveTasks = taskCount + extra
	h.approvalsMu.Lock()
	approvalsCount := 0
	for _, entry := range h.approvals {
		if entry != nil && !entry.persistent {
			approvalsCount++
		}
	}
	h.approvalsMu.Unlock()
	h.questionsMu.Lock()
	questionsCount := len(h.questions)
	h.questionsMu.Unlock()
	h.secretsMu.Lock()
	secretsCount := len(h.secrets)
	h.secretsMu.Unlock()
	takeoversCount := 0
	zzIf(h.desktop != nil, func() { takeoversCount = len(h.desktop.ListTakeovers()) })
	act.PendingInputs = approvalsCount + questionsCount + secretsCount + takeoversCount
	return act
}
func (h *Hub) WaitDrained(ctx context.Context, onChange func(DrainActivity)) error {
	return h.waitDrainUntil(ctx, onChange, func(cur DrainActivity) bool { return cur.Total() == 0 })
}
func (h *Hub) WaitDrainedOrDetachable(ctx context.Context, onChange func(DrainActivity)) error {
	return h.waitDrainUntil(ctx, onChange, func(cur DrainActivity) bool {
		return cur.Total() == 0 || h.HasOnlyDetachedRunnerActivity(cur)
	})
}
func (h *Hub) waitDrainUntil(ctx context.Context, onChange func(DrainActivity), done func(DrainActivity) bool) error {
	if h == nil {
		return nil
	}
	last := h.DrainActivity()
	zzIf(onChange != nil, func() { onChange(last) })
	if done(last) {
		return nil
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.drainNotify:
		case <-ticker.C:
		}
		if !h.IsDraining() {
			return context.Canceled
		}
		cur := h.DrainActivity()
		if cur != last {
			last = cur
			zzIf(onChange != nil, func() { onChange(cur) })
		}
		if done(cur) {
			return nil
		}
	}
}
func (h *Hub) WaitIdle(ctx context.Context, quiet time.Duration, onChange func(DrainActivity)) error {
	if h == nil {
		return nil
	}
	quiet = max(quiet, 0)
	last := h.DrainActivity()
	zzIf(onChange != nil, func() { onChange(last) })
	var idleSince time.Time
	if last.IsIdle() {
		if quiet == 0 {
			return nil
		}
		idleSince = h.now()
	}
	pollInterval := 250 * time.Millisecond
	if quiet > 0 && quiet/4 < pollInterval {
		pollInterval = quiet / 4
		zzIf(pollInterval < 25*time.Millisecond, func() { pollInterval = 25 * time.Millisecond })
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.drainNotify:
		case <-ticker.C:
		}
		cur := h.DrainActivity()
		if cur != last {
			last = cur
			zzIf(onChange != nil, func() { onChange(cur) })
		}
		if cur.IsIdle() {
			if idleSince.IsZero() {
				if quiet == 0 {
					return nil
				}
				idleSince = h.now()
			} else if h.now().Sub(idleSince) >= quiet {
				return nil
			}
		} else {
			idleSince = time.Time{}
		}
	}
}
func (h *Hub) notifyDrainState() {
	if h == nil || h.drainNotify == nil {
		return
	}
	select {
	case h.drainNotify <- struct{}{}:
	default:
	}
}
func (h *Hub) isBotLaneBusy(botID string) bool {
	if h == nil || botID == "" {
		return false
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	return lane != nil && lane.busy.Load()
}
func (h *Hub) isBotActiveForDrain(botID string) bool {
	if h.isBotLaneBusy(botID) {
		return true
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	for _, st := range h.tasks {
		if st != nil && st.run != nil && st.run.botID == botID {
			return true
		}
	}
	return false
}
