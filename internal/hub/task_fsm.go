package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"log"
	"strings"
	"time"
)

// prepareTaskTurnTimeout constructs the single source of truth outer turn
// timeout context shared by local, runnerd, and remote task executions.
// Standard timeouts (>= 60s) use idle-extending deadlines (touched by text,
// thought, plan, tool, tool-state, and usage progress) capped at
// max(4*timeout, 2h), while explicit short timeouts (< 60s) keep fixed budgets.
func prepareTaskTurnTimeout(ctx context.Context, timeoutSec int, permMode, taskKind string) (context.Context, *harness.TurnTimeoutPauseGroup, context.CancelFunc) {
	turnCtx, pauseGroup := harness.WithTurnTimeoutPauseGroup(ctx)
	if timeoutSec > 0 && (permMode == config.PermissionModeAuto || taskKind == state.TaskKindRoutine) {
		tctx, cancel := harness.NewTurnTimeout(turnCtx, timeoutSec)
		return tctx, pauseGroup, cancel
	}
	tctx, cancel := context.WithCancel(turnCtx)
	return tctx, pauseGroup, cancel
}

type taskFailureSettleOpts struct {
	errMsg             string
	errCode            string
	statusReason       *state.LocalizedNotice
	cardSummary        string
	recoveryState      string
	recoverySummary    string
	preservedFollowUps int
	dispatchSeq        int64
	requireNoActiveRun bool
	clearInFlightRuns  bool
	notifyRippleFailed bool
	notifyWaiters      bool
	logDiag            bool
	run                *activeTaskRun
	req                TaskSpawnRequest
	hop                int
	managedDelivery    bool
}

// settleTaskFailureFenced is the unified fenced failure settlement transition
// shared by active task execution failures, fenced orphan reaping, and orphaned
// remote task cleanup. It atomically enforces dispatch_seq fencing, clears
// transient stall/alert state, persists terminal events, performs resource
// cleanup, broadcasts completion, and delivers outcomes without duplicate paths.
func (h *Hub) settleTaskFailureFenced(task *state.BotTask, opts taskFailureSettleOpts) bool {
	if h == nil || h.store == nil || task == nil || strings.TrimSpace(task.ID) == "" {
		return false
	}
	now := h.now().UTC()
	var oldCardID string
	var cancelledCur state.BotTask
	var wasCancelled bool

	h.tasksMu.Lock()
	if opts.requireNoActiveRun && h.activeTaskRunLocked(task.ID) != nil {
		delete(h.fencedTasks, task.ID)
		h.tasksMu.Unlock()
		return false
	}
	cur, ok, gErr := h.store.GetBotTaskFresh(task.ID)
	if gErr != nil || !ok {
		if opts.requireNoActiveRun {
			delete(h.fencedTasks, task.ID)
		}
		h.tasksMu.Unlock()
		return false
	}
	expectedSeq := opts.dispatchSeq
	if expectedSeq <= 0 {
		expectedSeq = cur.DispatchSeq
	}
	if cur.DispatchSeq != expectedSeq {
		if !state.IsTaskTerminalStatus(cur.Status) && cur.DispatchSeq > expectedSeq {
			h.recordFencedTaskLocked(task.ID, cur.DispatchSeq)
		} else if opts.requireNoActiveRun {
			delete(h.fencedTasks, task.ID)
		}
		h.tasksMu.Unlock()
		log.Printf("[tasks] fenced out persisting failed task=%s dispatchSeq=%d currentSeq=%d", task.ID, expectedSeq, cur.DispatchSeq)
		return false
	}
	if opts.requireNoActiveRun && !isFencedOrphanSettleableStatus(cur.Status) {
		delete(h.fencedTasks, task.ID)
		h.tasksMu.Unlock()
		return false
	}
	if state.IsTaskTerminalStatus(cur.Status) {
		if cur.Status == state.TaskStatusCancelled && !opts.requireNoActiveRun {
			wasCancelled = true
			cancelledCur = cur
		}
		if opts.requireNoActiveRun {
			delete(h.fencedTasks, task.ID)
		}
		h.tasksMu.Unlock()
		if wasCancelled {
			h.removeRemoteBridge(task.ID)
			if opts.run != nil {
				opts.run.invokeOnFinished(cancelledCur)
			} else if opts.req.OnFinished != nil {
				opts.req.OnFinished(cancelledCur)
			}
		}
		return false
	}
	if opts.requireNoActiveRun {
		*task = cur
	} else {
		mergeExternalTaskFields(task, cur)
	}
	oldCardID = strings.TrimSpace(cur.StallAlertCardID)
	if oldCardID == "" && opts.run != nil {
		_, _, _, oldCardID = opts.run.progressSnapshot()
	}
	if opts.run != nil {
		mergeRunProgressIntoTask(task, opts.run)
	}
	task.Status = state.TaskStatusFailed
	task.Error = opts.errMsg
	task.StalledAt = ""
	task.StallAlertCardID = ""
	resolvedReason := state.CloneLocalizedNotice(opts.statusReason)
	if !resolvedReason.HasContent() && opts.errCode == "fenced_orphan" {
		resolvedReason = state.NewLocalizedNotice(state.TaskReasonFencedOrphan, nil)
	}
	task.StatusReason = resolvedReason
	if opts.requireNoActiveRun && opts.errCode == "fenced_orphan" {
		task.CurrentAction = ""
	}
	if opts.recoveryState != "" {
		task.RecoveryState = opts.recoveryState
	}
	if opts.recoverySummary != "" && strings.TrimSpace(task.RecoverySummary) == "" {
		task.RecoverySummary = opts.recoverySummary
	}
	if task.FinishedAt == "" {
		task.FinishedAt = now.Format(time.RFC3339Nano)
	}
	updated, uErr := h.store.UpdateBotTaskFenced(*task, expectedSeq)
	if opts.requireNoActiveRun {
		delete(h.fencedTasks, task.ID)
	}
	h.tasksMu.Unlock()

	if uErr != nil || !updated {
		if uErr == nil && !updated {
			if cur2, ok2, _ := h.store.GetBotTaskFresh(task.ID); ok2 && !state.IsTaskTerminalStatus(cur2.Status) && cur2.DispatchSeq > expectedSeq {
				h.recordFencedTask(task.ID, cur2.DispatchSeq)
			}
		}
		log.Printf("[tasks] fenced out persisting failed task=%s dispatchSeq=%d err=%v", task.ID, expectedSeq, uErr)
		return false
	}

	if oldCardID != "" {
		summary := strings.TrimSpace(opts.cardSummary)
		if summary == "" {
			summary = "Task ended with error"
		}
		if briefErr := firstLineSummary(opts.errMsg, 140); briefErr != "" && summary == "Task ended with error" {
			summary = "Task failed: " + briefErr
		}
		h.resolveTaskSystemCard(oldCardID, state.ChatCardStatusDismissed, state.CardResolveReasonFailed, "Failed", summary)
	}
	if opts.logDiag {
		h.LogDiag("error", "task", fmt.Sprintf("Background task failed: %s", opts.errMsg), map[string]string{
			"botId":   task.BotID,
			"taskId":  task.ID,
			"kind":    string(task.Kind),
			"harness": task.Harness,
			"err":     opts.errMsg,
		})
	}
	if opts.clearInFlightRuns {
		_ = h.store.DeleteInFlightRunsByOwner(state.InFlightOwnerTask, task.ID)
	}
	h.removeRemoteBridge(task.ID)
	h.CancelSecretsByTask(task.ID)
	h.CancelVaultSaveProposalsByTask(task.ID)
	h.cleanupTaskHarnessState(task.ID)

	if opts.preservedFollowUps > 0 {
		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{
			"error":              opts.errMsg,
			"preservedFollowUps": opts.preservedFollowUps,
		})
	}
	errPayload := map[string]any{"error": opts.errMsg}
	if opts.errCode != "" {
		errPayload["code"] = opts.errCode
		errPayload["dispatchSeq"] = expectedSeq
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, errPayload)
	statusPayload := map[string]any{"status": state.TaskStatusFailed, "error": opts.errMsg}
	if task.StatusReason.HasContent() {
		statusPayload["reasonCode"] = task.StatusReason.Code
		if len(task.StatusReason.Params) > 0 {
			statusPayload["reasonParams"] = task.StatusReason.Params
		}
	}
	if task.RecoveryState != "" {
		statusPayload["recoveryState"] = task.RecoveryState
	}
	if oldCardID != "" {
		statusPayload["stallCardId"] = oldCardID
		statusPayload["stallCardStatus"] = state.ChatCardStatusDismissed
		statusPayload["stallCardReason"] = state.CardResolveReasonFailed
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, statusPayload)

	h.recordBotConsecutiveError(task.BotID)
	h.hydrateTaskLiveState(task)
	h.broadcast(Event{Type: "task_completed", BotID: task.BotID, Payload: *task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
		if opts.notifyRippleFailed {
			h.notifyRippleWorkerFailed(*task, opts.errMsg)
		}
	}
	h.deliverTaskOutcomeOnce(opts.run, *task, opts.hop, opts.managedDelivery)
	if opts.notifyWaiters {
		h.notifyTaskWaiters(task.ID)
	}
	if opts.run != nil {
		opts.run.invokeOnFinished(*task)
	} else if opts.req.OnFinished != nil {
		opts.req.OnFinished(*task)
	}
	return true
}
