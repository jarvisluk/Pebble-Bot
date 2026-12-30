package hub

import (
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	defaultTaskStallThreshold          = 10 * time.Minute
	defaultTaskToolStallThreshold      = 30 * time.Minute
	defaultTaskStallWatchdogTick       = 30 * time.Second
	defaultTaskProgressPersistInterval = 15 * time.Second
	defaultRemoteRecoveryGrace         = 15 * time.Second
	defaultFencedOrphanGrace           = 30 * time.Second

	taskPhaseThinking     = "thinking"
	taskPhaseRunningTool  = "running_tool"
	taskPhaseWaitingUser  = "waiting_user"
	taskPhaseReconnecting = "reconnecting"

	CardCodeTaskStalled         = "task_stalled"
	CardCodeTaskRecoveryConfirm = "task_recovery_confirm"
	CardCodeTaskRecoveryOffline = "task_recovery_offline"
)

type fencedTaskRecord struct {
	observedSeq int64
	fencedAt    time.Time
}

// SetFencedOrphanGrace overrides how long the watchdog waits before settling a
// running task whose runner was fenced out with no live replacement runner.
func (h *Hub) SetFencedOrphanGrace(grace time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.fencedOrphanGrace = grace
	h.tasksMu.Unlock()
}

func (h *Hub) effectiveFencedOrphanGrace() time.Duration {
	if h == nil {
		return defaultFencedOrphanGrace
	}
	h.tasksMu.Lock()
	d := h.fencedOrphanGrace
	h.tasksMu.Unlock()
	if d <= 0 {
		return defaultFencedOrphanGrace
	}
	return d
}

func (h *Hub) recordFencedTaskLocked(taskID string, observedSeq int64) {
	if h == nil || strings.TrimSpace(taskID) == "" || observedSeq <= 0 {
		return
	}
	if h.fencedTasks == nil {
		h.fencedTasks = make(map[string]fencedTaskRecord)
	}
	if prev, ok := h.fencedTasks[taskID]; ok && prev.observedSeq == observedSeq {
		return
	}
	h.fencedTasks[taskID] = fencedTaskRecord{
		observedSeq: observedSeq,
		fencedAt:    h.now().UTC(),
	}
}

func (h *Hub) recordFencedTask(taskID string, observedSeq int64) {
	if h == nil || strings.TrimSpace(taskID) == "" || observedSeq <= 0 {
		return
	}
	h.tasksMu.Lock()
	h.recordFencedTaskLocked(taskID, observedSeq)
	h.tasksMu.Unlock()
}

func isFencedOrphanSettleableStatus(status string) bool {
	switch status {
	case state.TaskStatusRunning,
		state.TaskStatusQueued,
		state.TaskStatusWaitingApproval,
		state.TaskStatusWaitingQuestion,
		state.TaskStatusWaitingSecret,
		state.TaskStatusWaitingTakeover:
		return true
	default:
		return false
	}
}

func (h *Hub) hasLiveRunnerTaskRun(taskID string) bool {
	rc := h.RunnerClient()
	if rc == nil || strings.TrimSpace(taskID) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	runs, err := rc.ListRuns(ctx)
	if err != nil {
		return false
	}
	for _, r := range runs {
		if r.OwnerKind == state.InFlightOwnerTask && r.OwnerID == taskID && r.Status == runnerd.RunStatusRunning {
			return true
		}
	}
	return false
}

// maybeSettleFencedOrphanTask checks whether a non-terminal active DB task
// with no local activeTaskRun was previously fenced out at the same
// dispatch_seq and has no active replacement runner (neither in-process nor in
// runnerd). If so, after the orphan grace window it transitions the task to
// failed using a fenced write so it never stays permanently stranded as a
// zombie task.
func (h *Hub) maybeSettleFencedOrphanTask(tk state.BotTask, now time.Time) bool {
	if h == nil || h.store == nil || !isFencedOrphanSettleableStatus(tk.Status) {
		return false
	}
	h.tasksMu.RLock()
	rec, ok := h.fencedTasks[tk.ID]
	h.tasksMu.RUnlock()
	if !ok {
		return false
	}
	if tk.DispatchSeq != rec.observedSeq {
		h.tasksMu.Lock()
		if cur, exists := h.fencedTasks[tk.ID]; exists && cur.observedSeq == rec.observedSeq {
			if tk.DispatchSeq > rec.observedSeq {
				h.fencedTasks[tk.ID] = fencedTaskRecord{observedSeq: tk.DispatchSeq, fencedAt: now}
			} else {
				delete(h.fencedTasks, tk.ID)
			}
		}
		h.tasksMu.Unlock()
		return false
	}
	if now.Sub(rec.fencedAt) < h.effectiveFencedOrphanGrace() {
		return false
	}
	if h.hasLiveRunnerTaskRun(tk.ID) {
		// Keep watching: if the detached runnerd run finishes or dies without
		// a local consumer attaching, subsequent watchdog ticks must re-check
		// rather than abandoning the task permanently.
		h.tasksMu.Lock()
		if cur, exists := h.fencedTasks[tk.ID]; exists && cur.observedSeq == rec.observedSeq {
			cur.fencedAt = now
			h.fencedTasks[tk.ID] = cur
		}
		h.tasksMu.Unlock()
		return false
	}
	const errMsg = "task runner fenced out without an active replacement runner"
	settled := h.settleTaskFailureFenced(&tk, taskFailureSettleOpts{
		errMsg:             errMsg,
		errCode:            "fenced_orphan",
		cardSummary:        "Task ended after runner was fenced out",
		dispatchSeq:        rec.observedSeq,
		requireNoActiveRun: true,
		clearInFlightRuns:  true,
		notifyRippleFailed: true,
		notifyWaiters:      true,
	})
	if settled {
		log.Printf("[tasks] settled orphaned fenced task=%s dispatchSeq=%d", tk.ID, rec.observedSeq)
	}
	return settled
}

// SetTaskStallWatchdogConfig overrides the stall detection threshold and poll interval (intended for tests).
func (h *Hub) SetTaskStallWatchdogConfig(threshold, tick time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.taskStallThreshold = threshold
	h.taskStallTick = tick
	h.tasksMu.Unlock()
}

// SetTaskToolStallThreshold overrides how long an actively executing tool call
// may run silently before triggering a stall alert (intended for tests).
func (h *Hub) SetTaskToolStallThreshold(threshold time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.taskToolStallThreshold = threshold
	h.tasksMu.Unlock()
}

// SetRemoteRecoveryGrace overrides how long startup recovery waits for an offline remote device to reconnect.
func (h *Hub) SetRemoteRecoveryGrace(grace time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.remoteRecoveryGrace = grace
	h.tasksMu.Unlock()
}

func (h *Hub) effectiveTaskStallThreshold() time.Duration {
	if h == nil {
		return defaultTaskStallThreshold
	}
	h.tasksMu.Lock()
	d := h.taskStallThreshold
	h.tasksMu.Unlock()
	if d <= 0 {
		return defaultTaskStallThreshold
	}
	return d
}

func (h *Hub) effectiveTaskToolStallThreshold() time.Duration {
	if h == nil {
		return defaultTaskToolStallThreshold
	}
	h.tasksMu.Lock()
	toolD := h.taskToolStallThreshold
	baseD := h.taskStallThreshold
	h.tasksMu.Unlock()
	if toolD > 0 {
		return toolD
	}
	if baseD > 0 {
		return baseD * 3
	}
	return defaultTaskToolStallThreshold
}

func (h *Hub) effectiveTaskStallTick() time.Duration {
	if h == nil {
		return defaultTaskStallWatchdogTick
	}
	h.tasksMu.Lock()
	d := h.taskStallTick
	h.tasksMu.Unlock()
	if d <= 0 {
		return defaultTaskStallWatchdogTick
	}
	return d
}

func (h *Hub) effectiveRemoteRecoveryGrace() time.Duration {
	if h == nil {
		return defaultRemoteRecoveryGrace
	}
	h.tasksMu.Lock()
	d := h.remoteRecoveryGrace
	h.tasksMu.Unlock()
	if d <= 0 {
		return defaultRemoteRecoveryGrace
	}
	return d
}

func (r *activeTaskRun) recordProgress(now time.Time, action string, persistInterval time.Duration) (clearedStall bool, oldCardID string, shouldPersist bool, lastProgressStr, curAction, stalledAtStr, cardIDStr string) {
	if r == nil {
		return false, "", false, "", "", "", ""
	}
	now = now.UTC()
	action = strings.TrimSpace(action)
	r.mu.Lock()
	r.lastProgressAt = now
	if action != "" {
		r.currentAction = action
	}
	if !r.stalledAt.IsZero() {
		clearedStall = true
		r.stalledAt = time.Time{}
		oldCardID = r.stallAlertCardID
		r.stallAlertCardID = ""
	}
	if clearedStall || r.lastProgressPersist.IsZero() || now.Sub(r.lastProgressPersist) >= persistInterval {
		shouldPersist = true
		r.lastProgressPersist = now
		lastProgressStr = r.lastProgressAt.Format(state.FixedWidthUTCFormat)
		curAction = r.currentAction
		if !clearedStall {
			if !r.stalledAt.IsZero() {
				stalledAtStr = r.stalledAt.UTC().Format(state.FixedWidthUTCFormat)
			}
			cardIDStr = r.stallAlertCardID
		}
	}
	r.mu.Unlock()
	return clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr
}

func (r *activeTaskRun) progressSnapshot() (lastProgressAt, currentAction, stalledAt, stallAlertCardID string) {
	if r == nil {
		return "", "", "", ""
	}
	r.mu.Lock()
	if !r.lastProgressAt.IsZero() {
		lastProgressAt = r.lastProgressAt.UTC().Format(state.FixedWidthUTCFormat)
	}
	currentAction = r.currentAction
	if !r.stalledAt.IsZero() {
		stalledAt = r.stalledAt.UTC().Format(state.FixedWidthUTCFormat)
	}
	stallAlertCardID = r.stallAlertCardID
	r.mu.Unlock()
	return lastProgressAt, currentAction, stalledAt, stallAlertCardID
}

func (r *activeTaskRun) recordToolState(now time.Time, openCount int, activeTool string, persistInterval time.Duration) (clearedStall bool, oldCardID string, shouldPersist bool, lastProgressStr, curAction, stalledAtStr, cardIDStr string) {
	if r == nil {
		return false, "", false, "", "", "", ""
	}
	now = now.UTC()
	if openCount < 0 {
		openCount = 0
	}
	activeTool = strings.TrimSpace(activeTool)
	r.mu.Lock()
	r.openToolCount = openCount
	r.lastHeartbeatAt = now
	r.lastProgressAt = now
	if openCount > 0 {
		if activeTool != "" {
			r.activeTool = activeTool
			r.currentAction = activeTool
		}
		if !r.reconnecting {
			r.phase = taskPhaseRunningTool
		}
	} else {
		r.activeTool = ""
		if !r.reconnecting {
			r.phase = taskPhaseThinking
		}
	}
	if !r.stalledAt.IsZero() {
		clearedStall = true
		r.stalledAt = time.Time{}
		oldCardID = r.stallAlertCardID
		r.stallAlertCardID = ""
	}
	if clearedStall || r.lastProgressPersist.IsZero() || now.Sub(r.lastProgressPersist) >= persistInterval {
		shouldPersist = true
		r.lastProgressPersist = now
		lastProgressStr = r.lastProgressAt.Format(state.FixedWidthUTCFormat)
		curAction = r.currentAction
		if !clearedStall {
			if !r.stalledAt.IsZero() {
				stalledAtStr = r.stalledAt.UTC().Format(state.FixedWidthUTCFormat)
			}
			cardIDStr = r.stallAlertCardID
		}
	}
	r.mu.Unlock()
	return clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr
}

func (r *activeTaskRun) recordReconnectState(now time.Time, reconnecting bool, attempt int) (clearedStall bool, oldCardID, lastProgressStr, curAction string) {
	if r == nil {
		return false, "", "", ""
	}
	now = now.UTC()
	r.mu.Lock()
	r.reconnecting = reconnecting
	r.lastHeartbeatAt = now
	if reconnecting {
		r.phase = taskPhaseReconnecting
		if attempt < 1 {
			attempt = 1
		}
		r.currentAction = fmt.Sprintf("reconnecting (%d)", attempt)
	} else {
		r.lastProgressAt = now
		if r.openToolCount > 0 {
			r.phase = taskPhaseRunningTool
			if r.activeTool != "" {
				r.currentAction = r.activeTool
			}
		} else {
			r.phase = taskPhaseThinking
			if strings.HasPrefix(r.currentAction, "reconnecting") {
				r.currentAction = "working"
			}
		}
		if !r.stalledAt.IsZero() {
			clearedStall = true
			r.stalledAt = time.Time{}
			oldCardID = r.stallAlertCardID
			r.stallAlertCardID = ""
		}
	}
	r.lastProgressPersist = now
	if !r.lastProgressAt.IsZero() {
		lastProgressStr = r.lastProgressAt.Format(state.FixedWidthUTCFormat)
	}
	curAction = r.currentAction
	r.mu.Unlock()
	return clearedStall, oldCardID, lastProgressStr, curAction
}

func (r *activeTaskRun) recordHeartbeat(now time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.lastHeartbeatAt = now.UTC()
	r.mu.Unlock()
}

func (r *activeTaskRun) stallCheckSnapshot() (lastProgressAt, lastHeartbeatAt, stalledAt, snoozedUntil time.Time, phase string, openToolCount int, reconnecting bool, currentAction, activeTool, stallAlertCardID string) {
	if r == nil {
		return time.Time{}, time.Time{}, time.Time{}, time.Time{}, "", 0, false, "", "", ""
	}
	r.mu.Lock()
	lastProgressAt = r.lastProgressAt
	lastHeartbeatAt = r.lastHeartbeatAt
	stalledAt = r.stalledAt
	snoozedUntil = r.stallSnoozedUntil
	phase = r.phase
	openToolCount = r.openToolCount
	reconnecting = r.reconnecting
	currentAction = r.currentAction
	activeTool = r.activeTool
	stallAlertCardID = r.stallAlertCardID
	r.mu.Unlock()
	return lastProgressAt, lastHeartbeatAt, stalledAt, snoozedUntil, phase, openToolCount, reconnecting, currentAction, activeTool, stallAlertCardID
}

func (r *activeTaskRun) markStalled(now time.Time, cardID string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.stalledAt.IsZero() {
		return false
	}
	r.stalledAt = now.UTC()
	r.stallAlertCardID = strings.TrimSpace(cardID)
	return true
}

func (r *activeTaskRun) snoozeStall(now, snoozeUntil time.Time) string {
	if r == nil {
		return ""
	}
	now = now.UTC()
	r.mu.Lock()
	oldCardID := r.stallAlertCardID
	r.lastProgressAt = now
	r.stalledAt = time.Time{}
	r.stallAlertCardID = ""
	r.stallSnoozedUntil = snoozeUntil.UTC()
	r.lastProgressPersist = now
	r.mu.Unlock()
	return oldCardID
}

func (h *Hub) applyTaskProgressUpdate(taskID string, clearedStall bool, oldCardID string, shouldPersist bool, lastProgressStr, curAction, stalledAtStr, cardIDStr string) {
	if !clearedStall && !shouldPersist {
		return
	}
	if h.store == nil {
		return
	}
	_ = h.store.UpdateBotTaskProgress(taskID, lastProgressStr, curAction, stalledAtStr, cardIDStr)
	if clearedStall {
		if oldCardID != "" {
			h.resolveTaskSystemCard(oldCardID, state.ChatCardStatusDismissed, "resumed", "Resumed", "Task resumed producing progress")
		}
		if tk, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
			_, _ = h.store.AppendBotTaskEvent(tk.ID, tk.BotID, state.TaskEventStatus, map[string]any{
				"status":    tk.Status,
				"stalled":   false,
				"recovered": true,
			})
			h.hydrateTaskLiveState(&tk)
			h.broadcast(Event{Type: "task_updated", BotID: tk.BotID, Payload: tk})
			if tk.RippleID != "" {
				h.broadcastRippleUpdated(tk.RippleID)
			}
		}
	}
}

func (h *Hub) recordTaskProgress(taskID, action string) {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	run := h.lookupTaskRun(taskID)
	if run == nil {
		return
	}
	now := h.now().UTC()
	clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr := run.recordProgress(now, action, defaultTaskProgressPersistInterval)
	h.applyTaskProgressUpdate(taskID, clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr)
}

func (h *Hub) recordTaskToolState(taskID string, openCount int, activeTool string) {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	run := h.lookupTaskRun(taskID)
	if run == nil {
		return
	}
	now := h.now().UTC()
	clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr := run.recordToolState(now, openCount, activeTool, defaultTaskProgressPersistInterval)
	h.applyTaskProgressUpdate(taskID, clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr)
}

func (h *Hub) recordTaskReconnectState(taskID string, reconnecting bool, attempt int) {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	run := h.lookupTaskRun(taskID)
	if run == nil {
		return
	}
	now := h.now().UTC()
	clearedStall, oldCardID, lastProgressStr, curAction := run.recordReconnectState(now, reconnecting, attempt)
	h.applyTaskProgressUpdate(taskID, clearedStall, oldCardID, true, lastProgressStr, curAction, "", "")
}

func (h *Hub) recordTaskHeartbeat(taskID string) {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	run := h.lookupTaskRun(taskID)
	if run == nil {
		return
	}
	run.recordHeartbeat(h.now().UTC())
}

func (h *Hub) effectiveStallThresholdForPhase(phase string, openToolCount int) time.Duration {
	if phase == taskPhaseRunningTool && openToolCount > 0 {
		return h.effectiveTaskToolStallThreshold()
	}
	return h.effectiveTaskStallThreshold()
}

func (h *Hub) startTaskStallWatchdog() {
	if h == nil || h.store == nil {
		return
	}
	h.bgWG.Add(1)
	go func() {
		defer h.bgWG.Done()
		ticker := time.NewTicker(h.effectiveTaskStallTick())
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case <-ticker.C:
				h.CheckStalledTasksAt(h.now().UTC())
			}
		}
	}()
}

// CheckStalledTasksAt inspects running tasks at the given timestamp and raises mild stall alerts
// for tasks with no new progress for >= threshold. It never auto-kills running tasks.
func (h *Hub) CheckStalledTasksAt(now time.Time) {
	if h == nil || h.isClosed() || h.store == nil || h.IsDraining() {
		return
	}
	now = now.UTC()
	threshold := h.effectiveTaskStallThreshold()
	activeTasks, err := h.store.ListBotTasks("", state.TaskListFilter{
		Statuses: []string{
			state.TaskStatusRunning,
			state.TaskStatusQueued,
			state.TaskStatusWaitingApproval,
			state.TaskStatusWaitingQuestion,
			state.TaskStatusWaitingSecret,
			state.TaskStatusWaitingTakeover,
		},
		Limit:       200,
		BypassCache: true,
	})
	if err != nil || len(activeTasks) == 0 {
		return
	}
	for _, tk := range activeTasks {
		if h.isClosed() || h.IsDraining() {
			return
		}
		run := h.lookupTaskRun(tk.ID)
		if run == nil && h.maybeSettleFencedOrphanTask(tk, now) {
			continue
		}
		if tk.Status != state.TaskStatusRunning {
			continue
		}
		if strings.TrimSpace(tk.StalledAt) != "" {
			continue
		}
		var lastActivity time.Time
		var curAction string
		effectiveThreshold := threshold
		if run != nil {
			if run.isCancelled() || run.isFinishing() {
				continue
			}
			lp, _, sa, snoozedUntil, phase, openToolCount, reconnecting, act, activeTool, _ := run.stallCheckSnapshot()
			if !sa.IsZero() {
				continue
			}
			if !snoozedUntil.IsZero() && now.Before(snoozedUntil) {
				continue
			}
			if reconnecting || phase == taskPhaseReconnecting {
				// Remote stream reattach has its own bounded timeout window;
				// do not emit misleading stall cards while actively reconnecting.
				continue
			}
			effectiveThreshold = h.effectiveStallThresholdForPhase(phase, openToolCount)
			lastActivity = lp
			curAction = act
			if curAction == "" && activeTool != "" {
				curAction = activeTool
			}
		}
		if lastActivity.IsZero() {
			if ts, ok := parseTimestamp(tk.LastProgressAt); ok {
				lastActivity = ts
			} else if ts, ok := parseTimestamp(tk.StartedAt); ok {
				lastActivity = ts
			} else if ts, ok := parseTimestamp(tk.CreatedAt); ok {
				lastActivity = ts
			}
		}
		if lastActivity.IsZero() {
			continue
		}
		silent := now.Sub(lastActivity)
		if silent < effectiveThreshold {
			continue
		}
		if curAction == "" {
			curAction = strings.TrimSpace(tk.CurrentAction)
		}
		h.flagTaskStalled(tk, run, now, silent, effectiveThreshold, curAction)
	}
}

func formatCompactSilentDuration(d time.Duration) string {
	if d < time.Minute {
		sec := int(d.Seconds())
		if sec < 1 {
			sec = 1
		}
		return fmt.Sprintf("%ds", sec)
	}
	mins := int(d.Minutes())
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hrs := mins / 60
	rem := mins % 60
	if rem == 0 {
		return fmt.Sprintf("%dh", hrs)
	}
	return fmt.Sprintf("%dh %dm", hrs, rem)
}

func (h *Hub) flagTaskStalled(tk state.BotTask, run *activeTaskRun, now time.Time, silent, threshold time.Duration, curAction string) {
	if h == nil || h.store == nil {
		return
	}
	// Re-check latest DB state to avoid racing with completion/waiting transitions.
	latest, ok, err := h.store.GetBotTask(tk.ID)
	if err != nil || !ok || latest.Status != state.TaskStatusRunning || strings.TrimSpace(latest.StalledAt) != "" {
		return
	}
	if run != nil {
		lp, _, sa, snoozedUntil, phase, openToolCount, reconnecting, _, _, _ := run.stallCheckSnapshot()
		if reconnecting || phase == taskPhaseReconnecting {
			return
		}
		effThreshold := h.effectiveStallThresholdForPhase(phase, openToolCount)
		if !sa.IsZero() || (!snoozedUntil.IsZero() && now.Before(snoozedUntil)) || (!lp.IsZero() && now.Sub(lp) < effThreshold) {
			return
		}
		threshold = effThreshold
	}
	if threshold <= 0 {
		threshold = h.effectiveTaskStallThreshold()
	}
	stalledAtStr := now.UTC().Format(state.FixedWidthUTCFormat)
	lastProgStr := latest.LastProgressAt
	if run != nil {
		if lp, act, _, _ := run.progressSnapshot(); lp != "" {
			lastProgStr = lp
			if curAction == "" {
				curAction = act
			}
		}
	}
	if lastProgStr == "" {
		lastProgStr = latest.StartedAt
		if lastProgStr == "" {
			lastProgStr = latest.CreatedAt
		}
	}
	cardID := strings.TrimSpace(latest.StallAlertCardID)
	if cardID == "" {
		if _, botExists := h.GetBot(latest.BotID); botExists {
			fields := []state.ChatCardField{
				{Label: "Task", Value: firstNonEmptyTrimmed(latest.Title, latest.ID)},
				{Label: "Silent", Value: formatCompactSilentDuration(silent)},
			}
			if curAction != "" {
				fields = append(fields, state.ChatCardField{Label: "Last action", Value: curAction, Mono: true})
			}
			wakeFalse := false
			saved, cErr := h.CreateChatCard(latest.BotID, ChatCardCreateRequest{
				Kind:          "confirm",
				Code:          CardCodeTaskStalled,
				Badge:         "May be stalled",
				Title:         "Sub-bot has no new progress",
				Description:   fmt.Sprintf("No new progress for over %s. The task is still running — choose whether to keep waiting, stop, or re-dispatch.", formatCompactSilentDuration(threshold)),
				Fields:        fields,
				TaskID:        latest.ID,
				WakeOnResolve: &wakeFalse,
				Actions: []state.ChatCardAction{
					{ID: "keep_waiting", Label: "Keep waiting", Style: "secondary", Kind: "task_keep_waiting", Payload: map[string]any{"taskId": latest.ID}},
					{ID: "stop", Label: "Stop", Style: "danger", Kind: "task_cancel", Payload: map[string]any{"taskId": latest.ID}},
					{ID: "redispatch", Label: "Re-dispatch", Style: "primary", Kind: "task_redispatch", Payload: map[string]any{"taskId": latest.ID}},
				},
			})
			if cErr == nil && saved.Card != nil {
				cardID = saved.Card.ID
			}
		}
	}
	if run != nil {
		run.markStalled(now, cardID)
	}
	_ = h.store.UpdateBotTaskProgress(latest.ID, lastProgStr, curAction, stalledAtStr, cardID)
	_, _ = h.store.AppendBotTaskEvent(latest.ID, latest.BotID, state.TaskEventStatus, map[string]any{
		"status":    latest.Status,
		"stalled":   true,
		"silentSec": int(silent.Seconds()),
	})
	if updated, uok, _ := h.store.GetBotTask(latest.ID); uok {
		h.hydrateTaskLiveState(&updated)
		h.broadcast(Event{Type: "task_updated", BotID: updated.BotID, Payload: updated})
		if updated.RippleID != "" {
			h.broadcastRippleUpdated(updated.RippleID)
		}
	}
}

func (h *Hub) resolveTaskSystemCard(cardID, nextStatus, actionID, resolvedLabel, summary string) {
	if h == nil || h.store == nil {
		return
	}
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return
	}
	msg, found, err := h.store.GetMessageByUID(cardID)
	if err != nil || !found || msg.Role != "card" || msg.Card == nil {
		return
	}
	card := *msg.Card
	if card.Status == state.ChatCardStatusConfirmed || card.Status == state.ChatCardStatusDismissed {
		return
	}
	card.Status = nextStatus
	card.ResolvedActionID = actionID
	card.ResolvedLabel = resolvedLabel
	card.ResultSummary = summary
	card.ErrorText = ""
	card.ResolvedAt = h.now().UTC().Format(time.RFC3339)
	if updated, ok, uerr := h.store.UpdateMessageCardWithBase(msg, card); uerr == nil && ok {
		h.publishUpdatedMessage(updated)
	}
}

// KeepWaitingTask clears a task's suspected-stalled flag and snoozes stall alerts for another threshold window.
func (h *Hub) KeepWaitingTask(taskID string) (*state.BotTask, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, state.ErrTaskNotFound
	}
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if state.IsTaskTerminalStatus(task.Status) {
		return &task, nil
	}
	now := h.now().UTC()
	nowStr := now.Format(state.FixedWidthUTCFormat)
	snoozeUntil := now.Add(h.effectiveTaskStallThreshold())
	oldCardID := strings.TrimSpace(task.StallAlertCardID)
	curAction := strings.TrimSpace(task.CurrentAction)
	if run := h.lookupTaskRun(taskID); run != nil {
		if runCard := run.snoozeStall(now, snoozeUntil); runCard != "" && oldCardID == "" {
			oldCardID = runCard
		}
		_, act, _, _ := run.progressSnapshot()
		if act != "" {
			curAction = act
		}
	}
	if err := h.store.UpdateBotTaskProgress(taskID, nowStr, curAction, "", ""); err != nil {
		return nil, err
	}
	if oldCardID != "" {
		h.resolveTaskSystemCard(oldCardID, state.ChatCardStatusConfirmed, "keep_waiting", "Keep waiting", "Continuing to wait")
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":  task.Status,
		"stalled": false,
		"action":  "keep_waiting",
	})
	updated, _, _ := h.store.GetBotTask(taskID)
	h.hydrateTaskLiveState(&updated)
	h.broadcast(Event{Type: "task_updated", BotID: updated.BotID, Payload: updated})
	if updated.RippleID != "" {
		h.broadcastRippleUpdated(updated.RippleID)
	}
	return &updated, nil
}

// RedispatchTask stops the existing stalled/interrupted task (if still active) and spawns a fresh replacement task.
func (h *Hub) RedispatchTask(ctx context.Context, taskID string) (*state.BotTask, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, state.ErrTaskNotFound
	}
	orig, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	oldCardID := strings.TrimSpace(orig.StallAlertCardID)
	summary := strings.TrimSpace(orig.RecoverySummary)
	if summary == "" {
		var liveText string
		var liveTools []string
		if run := h.lookupTaskRun(orig.ID); run != nil {
			liveText, liveTools = run.liveSnapshot()
		}
		summary = buildTaskRecoverySummary(orig, liveTools, liveText)
	}
	if !state.IsTaskTerminalStatus(orig.Status) || h.lookupTaskRun(orig.ID) != nil {
		_, _ = h.cancelTask(orig.ID, true)
	}
	if oldCardID != "" {
		h.resolveTaskSystemCard(oldCardID, state.ChatCardStatusConfirmed, "redispatch", "Re-dispatch", "Re-dispatched as a new task")
	}
	prompt := orig.Prompt
	if summary != "" {
		prompt = fmt.Sprintf("[Re-dispatched from previous task %s. Prior progress summary:\n%s\nInspect current workspace/state first to avoid duplicating completed work, then complete the original request below.]\n\n%s", orig.ID, summary, orig.Prompt)
	}
	req := TaskSpawnRequest{
		BotID:          orig.BotID,
		Kind:           orig.Kind,
		Title:          orig.Title,
		Prompt:         prompt,
		DeviceID:       orig.DeviceID,
		WorkspaceID:    orig.WorkspaceID,
		ProjectID:      orig.ProjectID,
		Isolation:      orig.Isolation,
		RippleID:       orig.RippleID,
		Alias:          orig.Alias,
		Role:           orig.Role,
		GroupName:      orig.GroupName,
		Harness:        orig.Harness,
		Model:          orig.Model,
		PermissionMode: orig.PermissionMode,
		Workdir:        orig.Workdir,
		Delivery:       orig.Delivery,
		ReplyToBotID:   orig.ReplyToBotID,
		ReplyDelivery:  orig.ReplyDelivery,
		ParentTaskID:   orig.ParentTaskID,
	}
	return h.SpawnTask(ctx, req)
}

// ResumeInterruptedTask resumes a task that was safely paused in waiting_confirm after a restart.
func (h *Hub) ResumeInterruptedTask(ctx context.Context, taskID string) (*state.BotTask, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, state.ErrTaskNotFound
	}
	h.tasksMu.Lock()
	if h.activeTaskRunLocked(taskID) != nil {
		h.tasksMu.Unlock()
		return nil, errors.New("task is already running")
	}
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	if !ok {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if task.Status != state.TaskStatusWaitingConfirm {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %q is not awaiting recovery confirmation (status=%s)", taskID, task.Status)
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		if _, vErr := h.validateRemoteAgentNode(task.DeviceID); vErr != nil {
			h.tasksMu.Unlock()
			return nil, vErr
		}
	}
	if !h.tryAddTask() {
		h.tasksMu.Unlock()
		return nil, ErrHubClosed
	}
	oldCardID := strings.TrimSpace(task.StallAlertCardID)
	summary := strings.TrimSpace(task.RecoverySummary)
	nowStr := h.now().UTC().Format(state.FixedWidthUTCFormat)
	task.Status = state.TaskStatusQueued
	task.Error = ""
	task.FinishedAt = ""
	task.StalledAt = ""
	task.StallAlertCardID = ""
	task.RecoveryState = state.TaskRecoveryAutoResumed
	task.LastProgressAt = nowStr
	task.CurrentAction = "resuming"
	if err := h.store.UpdateBotTask(task); err != nil {
		h.tasksMu.Unlock()
		h.taskWg.Done()
		return nil, err
	}
	overridePrompt := task.Prompt
	if summary != "" {
		overridePrompt = "[System recovery note: This task was paused after a Hub restart because it may involve high-risk actions. The user explicitly confirmed resuming. Prior progress before restart:\n" + summary + "\nVerify current state first to avoid duplicating any completed side effects, then continue and complete the request below.]\n\n" + task.Prompt
	}
	req := buildWakeTaskSpawnRequest(task, task.Prompt)
	req.ProjectID = task.ProjectID
	req.OverridePrompt = overridePrompt
	if task.Kind == state.TaskKindDesktop {
		req.MCPRole = "computer_use"
		h.attachRecoveredDesktopLease(task, &req)
	}
	run := h.registerTaskRunLocked(task, 0, req)
	run.mu.Lock()
	run.lastProgressAt = h.now().UTC()
	run.currentAction = "resuming"
	run.mu.Unlock()
	h.tasksMu.Unlock()
	if oldCardID != "" {
		h.resolveTaskSystemCard(oldCardID, state.ChatCardStatusConfirmed, "resume", "Resume", "Resumed after user confirmation")
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":        state.TaskStatusQueued,
		"recoveryState": state.TaskRecoveryAutoResumed,
		"action":        "confirmed_resume",
	})
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	go h.runBotTask(run, task, task.Prompt, req, false, false, 0)
	return &task, nil
}

func (h *Hub) hydrateTaskPendingSummary(t *state.BotTask) {
	if h == nil || t == nil {
		return
	}
	if t.Status != state.TaskStatusCompleted || t.Delivery != state.TaskDeliveryWake || strings.TrimSpace(t.InjectedAt) != "" {
		t.PendingSummary = false
		return
	}
	if h.hasInMemoryPendingTaskWake(t.BotID, t.ID) {
		t.PendingSummary = true
		return
	}
	if h.store != nil {
		if has, err := h.store.HasPendingTaskWake(t.ID); err == nil && has {
			t.PendingSummary = true
			return
		}
	}
	t.PendingSummary = false
}

func (h *Hub) hydrateTasksPendingSummary(tasks []state.BotTask) {
	if h == nil || len(tasks) == 0 {
		return
	}
	var candidateIDs []string
	var candidateIdxs []int
	for i := range tasks {
		t := &tasks[i]
		if t.Status != state.TaskStatusCompleted || t.Delivery != state.TaskDeliveryWake || strings.TrimSpace(t.InjectedAt) != "" {
			t.PendingSummary = false
			continue
		}
		if h.hasInMemoryPendingTaskWake(t.BotID, t.ID) {
			t.PendingSummary = true
			continue
		}
		candidateIDs = append(candidateIDs, t.ID)
		candidateIdxs = append(candidateIdxs, i)
	}
	if len(candidateIDs) == 0 || h.store == nil {
		return
	}
	pendingMap, err := h.store.ListPendingTaskWakeIDs(candidateIDs)
	if err != nil || len(pendingMap) == 0 {
		return
	}
	for _, idx := range candidateIdxs {
		if pendingMap[tasks[idx].ID] {
			tasks[idx].PendingSummary = true
		}
	}
}

func (h *Hub) hasInMemoryPendingTaskWake(botID, taskID string) bool {
	reg := h.taskWakeReg(false)
	if reg == nil {
		return false
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	batch := reg.pending[botID]
	if batch == nil {
		return false
	}
	for _, e := range batch.entries {
		if e.taskID == taskID {
			return true
		}
	}
	return false
}

func buildTaskRecoverySummary(task state.BotTask, tools []string, partialText string) string {
	var parts []string
	mergedTools := make([]string, 0, len(task.Tools)+len(tools))
	seen := make(map[string]struct{}, len(task.Tools)+len(tools))
	appendUnique := func(list []string) {
		for _, tl := range list {
			tl = strings.TrimSpace(tl)
			if tl == "" {
				continue
			}
			if _, dup := seen[tl]; dup {
				continue
			}
			seen[tl] = struct{}{}
			mergedTools = append(mergedTools, tl)
		}
	}
	appendUnique(task.Tools)
	appendUnique(tools)
	if len(mergedTools) > 0 {
		shown := mergedTools
		if len(shown) > 8 {
			shown = shown[len(shown)-8:]
		}
		if compact := formatCompactToolSummary(shown); compact != "" {
			parts = append(parts, "Tools: "+compact)
		}
	}
	if branch := strings.TrimSpace(task.WorktreeBranch); branch != "" {
		parts = append(parts, "Branch: "+branch)
	}
	if dev := strings.TrimSpace(task.DeviceID); dev != "" && !strings.EqualFold(dev, "local") {
		parts = append(parts, "Device: "+dev)
	}
	text := strings.TrimSpace(partialText)
	if text == "" {
		text = strings.TrimSpace(task.Output)
	}
	if text != "" {
		excerpt := firstLineSummary(text, 220)
		if excerpt != "" {
			parts = append(parts, "Last output: "+excerpt)
		}
	}
	return strings.Join(parts, " · ")
}

func containsWordOrPhrase(haystackLower, phrase string) bool {
	if phrase == "" || haystackLower == "" {
		return false
	}
	// For pure ASCII phrases, require word boundaries so e.g. "mint" doesn't match "minute".
	isASCII := true
	for i := 0; i < len(phrase); i++ {
		if phrase[i] >= utf8.RuneSelf {
			isASCII = false
			break
		}
	}
	if !isASCII {
		return strings.Contains(haystackLower, phrase)
	}
	idx := 0
	for {
		pos := strings.Index(haystackLower[idx:], phrase)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(phrase)
		leftOK := true
		if start > 0 {
			b := haystackLower[start-1]
			if b < utf8.RuneSelf {
				leftOK = !isIdentRune(rune(b))
			} else {
				r, _ := utf8.DecodeLastRuneInString(haystackLower[:start])
				leftOK = !isIdentRune(r)
			}
		}
		rightOK := true
		if end < len(haystackLower) {
			b := haystackLower[end]
			if b < utf8.RuneSelf {
				rightOK = !isIdentRune(rune(b))
			} else {
				r, _ := utf8.DecodeRuneInString(haystackLower[end:])
				rightOK = !isIdentRune(r)
			}
		}
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isIdentRune(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
	}
	// CJK scripts do not separate adjacent ASCII commands/phrases with spaces
	// (e.g. "帮我deploy to production" or "执行npm publish").
	if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

var (
	highRiskToolTokens = []string{
		"send_email", "send_mail", "gmail_send", "smtp_send", "send_sms",
		"post_tweet", "publish_post", "slack_post", "discord_send", "telegram_send",
		"transfer", "withdraw", "place_order", "execute_trade", "submit_payment", "charge", "refund",
		"npm_publish", "gh_release", "deploy_prod", "terraform_apply", "kubectl_apply",
	}
	highRiskFinancialKeywords = []string{
		"transfer funds", "wire transfer", "send money", "make payment", "pay invoice",
		"place order", "checkout", "execute trade", "buy order", "sell order", "swap token",
		"withdraw", "refund payment", "subscribe", "renew subscription",
		"转账", "汇款", "付款", "支付订单", "下单购买", "买入", "卖出", "交易下单", "提现", "续费", "退款", // i18n:allow-cjk
	}
	highRiskExternalMsgKeywords = []string{
		"send email", "send an email", "send mail", "email to ", "send sms", "post tweet",
		"publish tweet", "post to slack", "send message to external", "broadcast email",
		"发邮件", "发送邮件", "群发消息", "发短信", "发推文", "发外部消息", // i18n:allow-cjk
	}
	highRiskReleaseDeployKeywords = []string{
		"deploy to production", "deploy to prod", "production deploy", "publish release",
		"release to production", "npm publish", "gh release create", "git push --force",
		"git push -f", "force push", "kubectl apply", "terraform apply", "drop table",
		"delete remote data", "delete production",
		"发布上线", "正式发布", "生产部署", "强推", "删除远程数据", // i18n:allow-cjk
	}
	safeDevWorkIndicators = []string{
		"investigate", "research", "analyze", "audit", "debug", "diagnose", "review",
		"refactor", "unit test", "write test", "fix bug", "fix typo", "update docs", "documentation",
		"调研", "排查", "分析", "审查", "重构", "单测", "测试", "修复", "文档", // i18n:allow-cjk
	}
)

// classifyTaskRecoveryRisk decides whether an interrupted task involves irreversible high-risk
// operations where automatic re-execution after a restart could cause duplicate side effects.
func classifyTaskRecoveryRisk(task state.BotTask, tools []string, partialText string) (bool, string) {
	// 1. Check tools already invoked before interruption: irreversible external/financial/deploy tools always require confirmation.
	checkHighRiskTool := func(list []string) (bool, string) {
		for _, tl := range list {
			low := strings.ToLower(strings.TrimSpace(tl))
			if low == "" {
				continue
			}
			for _, tok := range highRiskToolTokens {
				if strings.Contains(low, tok) {
					return true, "high_risk_tool:" + tl
				}
			}
		}
		return false, ""
	}
	if risky, reason := checkHighRiskTool(task.Tools); risky {
		return true, reason
	}
	if risky, reason := checkHighRiskTool(tools); risky {
		return true, reason
	}

	combined := strings.ToLower(strings.TrimSpace(task.Title + "\n" + task.Prompt))
	// 2. Always flag unambiguous high-risk operational actions even if combined with other text.
	for _, kw := range highRiskExternalMsgKeywords {
		if containsWordOrPhrase(combined, kw) {
			return true, "external_message"
		}
	}
	for _, kw := range highRiskReleaseDeployKeywords {
		if containsWordOrPhrase(combined, kw) {
			return true, "release_or_destructive"
		}
	}
	for _, kw := range highRiskFinancialKeywords {
		if containsWordOrPhrase(combined, kw) {
			// Avoid false positives when a developer task is purely investigating/testing payment code.
			isPureDev := false
			for _, devKw := range safeDevWorkIndicators {
				if containsWordOrPhrase(combined, devKw) {
					isPureDev = true
					break
				}
			}
			if !isPureDev {
				return true, "financial_or_order"
			}
		}
	}
	// 3. Also inspect partial output for signs of mid-flight force-push/deploy/publish execution.
	if partialLower := strings.ToLower(strings.TrimSpace(partialText)); partialLower != "" {
		for _, kw := range []string{"git push --force", "npm publish", "gh release create", "kubectl apply", "terraform apply"} {
			if strings.Contains(partialLower, kw) {
				return true, "release_or_destructive"
			}
		}
	}
	return false, ""
}

func (h *Hub) pauseTaskForRecoveryConfirm(task state.BotTask, tools []string, partialText, riskReason string) {
	if h == nil || h.store == nil {
		return
	}
	summary := buildTaskRecoverySummary(task, tools, partialText)
	if summary == "" {
		summary = state.CleanAutoTitle(task.Prompt, 180)
	}
	var cardID string
	if _, botExists := h.GetBot(task.BotID); botExists {
		fields := []state.ChatCardField{
			{Label: "Task", Value: firstNonEmptyTrimmed(task.Title, task.ID)},
			{Label: "Reason", Value: riskReason},
		}
		if summary != "" {
			fields = append(fields, state.ChatCardField{Label: "Progress", Value: summary})
		}
		wakeFalse := false
		saved, err := h.CreateChatCard(task.BotID, ChatCardCreateRequest{
			Kind:          "confirm",
			Code:          CardCodeTaskRecoveryConfirm,
			Badge:         "Needs confirmation",
			Title:         "Confirm resuming interrupted task",
			Description:   "This task was interrupted during a potentially irreversible action before restart. Review the saved progress before resuming.",
			Fields:        fields,
			TaskID:        task.ID,
			WakeOnResolve: &wakeFalse,
			Actions: []state.ChatCardAction{
				{ID: "stop", Label: "Stop", Style: "danger", Kind: "task_cancel", Payload: map[string]any{"taskId": task.ID}},
				{ID: "resume", Label: "Resume", Style: "primary", Kind: "task_resume", Payload: map[string]any{"taskId": task.ID}},
			},
		})
		if err == nil && saved.Card != nil {
			cardID = saved.Card.ID
		}
	}
	task.Status = state.TaskStatusWaitingConfirm
	task.Error = ""
	task.FinishedAt = ""
	task.StalledAt = ""
	task.StallAlertCardID = cardID
	task.RecoveryState = state.TaskRecoveryNeedsConfirm
	task.RecoverySummary = summary
	if err := h.store.UpdateBotTask(task); err != nil {
		log.Printf("[tasks] pauseTaskForRecoveryConfirm update failed task=%s: %v", task.ID, err)
		return
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":        state.TaskStatusWaitingConfirm,
		"recoveryState": state.TaskRecoveryNeedsConfirm,
		"reason":        riskReason,
	})
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
}

func (h *Hub) settleTaskDeviceOfflineAfterRestart(task state.BotTask, tools []string, partialText string) {
	if h == nil || h.store == nil {
		return
	}
	summary := buildTaskRecoverySummary(task, tools, partialText)
	if summary == "" {
		summary = state.CleanAutoTitle(task.Prompt, 180)
	}
	errMsg := fmt.Sprintf("Target device %q is offline and could not auto-resume after restart", firstNonEmptyTrimmed(task.DeviceID, "remote"))
	var cardID string
	if _, botExists := h.GetBot(task.BotID); botExists {
		fields := []state.ChatCardField{
			{Label: "Task", Value: firstNonEmptyTrimmed(task.Title, task.ID)},
			{Label: "Device", Value: firstNonEmptyTrimmed(task.DeviceID, "remote")},
		}
		if summary != "" {
			fields = append(fields, state.ChatCardField{Label: "Progress", Value: summary})
		}
		wakeFalse := false
		saved, err := h.CreateChatCard(task.BotID, ChatCardCreateRequest{
			Kind:          "confirm",
			Code:          CardCodeTaskRecoveryOffline,
			Badge:         "Device offline",
			Title:         "Interrupted task could not auto-resume",
			Description:   "The target device is offline. Review the progress saved before interruption or re-dispatch once available.",
			Fields:        fields,
			TaskID:        task.ID,
			WakeOnResolve: &wakeFalse,
			Actions: []state.ChatCardAction{
				{ID: "dismiss", Label: "Dismiss", Style: "secondary", Kind: "dismiss"},
				{ID: "redispatch", Label: "Re-dispatch", Style: "primary", Kind: "task_redispatch", Payload: map[string]any{"taskId": task.ID}},
			},
		})
		if err == nil && saved.Card != nil {
			cardID = saved.Card.ID
		}
	}
	task.Status = state.TaskStatusFailed
	task.Error = errMsg
	if task.FinishedAt == "" {
		task.FinishedAt = h.now().UTC().Format(time.RFC3339Nano)
	}
	task.StalledAt = ""
	task.StallAlertCardID = cardID
	task.RecoveryState = state.TaskRecoveryDeviceOffline
	task.RecoverySummary = summary
	if err := h.store.UpdateBotTask(task); err != nil {
		log.Printf("[tasks] settleTaskDeviceOfflineAfterRestart update failed task=%s: %v", task.ID, err)
		return
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{
		"error":         errMsg,
		"recoveryState": state.TaskRecoveryDeviceOffline,
	})
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":        state.TaskStatusFailed,
		"recoveryState": state.TaskRecoveryDeviceOffline,
		"error":         errMsg,
	})
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_completed", BotID: task.BotID, Payload: task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	h.notifyTaskWaiters(task.ID)
}
