package hub

import (
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type taskStallStage uint8

const (
	taskStallStageNone             taskStallStage = iota
	taskStallStageCoordinatorCheck                // Stage 1: 15m reached, Coordinator woken to self-check
	taskStallStageUserCard                        // Stage 1B: Escalated to user interactive stall card
)

const (
	defaultTaskStallThreshold            = 15 * time.Minute
	defaultTaskStallEscalateGrace        = 3 * time.Minute
	defaultTaskHardStopThreshold         = 30 * time.Minute
	defaultTaskToolStallThreshold        = defaultTaskStallThreshold
	defaultTaskToolHardStopThreshold     = 60 * time.Minute
	defaultTaskSubagentStallThreshold    = defaultTaskStallThreshold
	defaultTaskSubagentHardStopThreshold = 60 * time.Minute
	defaultTaskSubagentAsyncWindow       = 15 * time.Minute
	defaultTaskStallWatchdogTick         = 30 * time.Second
	defaultTaskProgressPersistInterval   = 15 * time.Second
	defaultRemoteRecoveryGrace           = 15 * time.Second
	defaultFencedOrphanGrace             = 30 * time.Second
	defaultStallContextRecentWindow      = 30 * time.Minute
	maxKeepWaitingExtendMinutes          = 120
	maxKeepWaitingHistoryEntries         = 8
	minKeepWaitingReasonRunes            = 8

	taskPhaseThinking        = "thinking"
	taskPhaseRunningTool     = "running_tool"
	taskPhaseWaitingSubagent = "waiting_subagent"
	taskPhaseWaitingUser     = "waiting_user"
	taskPhaseReconnecting    = "reconnecting"

	CardCodeTaskStalled         = "task_stalled"
	CardCodeTaskRecoveryConfirm = "task_recovery_confirm"
	CardCodeTaskRecoveryOffline = "task_recovery_offline"
)

// ErrKeepWaitingReasonRequired is returned when a non-user caller attempts to
// extend or allow a stalled task without substantive verification evidence.
var ErrKeepWaitingReasonRequired = errors.New("verification evidence in 'reason' is required before keeping a stalled task waiting")

var genericKeepWaitingReasons = map[string]struct{}{
	"ok": {}, "okay": {}, "yes": {}, "yep": {}, "sure": {}, "fine": {}, "good": {},
	"wait": {}, "waiting": {}, "keep waiting": {}, "keep_waiting": {}, "keep-waiting": {},
	"continue": {}, "continue waiting": {}, "continuing": {}, "still running": {},
	"still working": {}, "still busy": {}, "still going": {}, "still active": {},
	"in progress": {}, "running": {}, "working": {}, "normal": {}, "healthy": {},
	"looks good": {}, "looks fine": {}, "looks ok": {}, "seems fine": {}, "seems ok": {},
	"seems healthy": {}, "probably fine": {}, "busy": {}, "slow": {}, "loading": {},
	"pending": {}, "retry": {}, "extend": {}, "extended": {}, "snooze": {},
	"ignore": {}, "ignored": {}, "allow": {}, "allowed": {}, "pass": {}, "passed": {},
	"n/a": {}, "na": {}, "none": {}, "null": {}, "nil": {}, "tbd": {}, "todo": {},
	"test": {}, "testing": {}, "no reason": {}, "just wait": {},
	"give it more time": {}, "need more time": {}, "needs more time": {},
	"继续等": {}, "继续等待": {}, "再等等": {}, "再等一下": {}, "正常": {}, "运行中": {}, "正常运行": {}, "还在跑": {}, "还在运行": {}, "工作中": {}, "放行": {}, "忽略": {}, "好的": {}, "可以": {}, "没问题": {}, "无": {}, "略": {}, // i18n:allow-cjk
}

// ValidateKeepWaitingReason enforces that Coordinator / bot keep-waiting calls
// include concrete, non-placeholder verification evidence (no blind one-click allow).
func ValidateKeepWaitingReason(reason string) error {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(reason)), " ")
	if cleaned == "" {
		return fmt.Errorf("%w: inspect real progress first (e.g. task_read, logs, workspace, or host process) and state concrete verification evidence", ErrKeepWaitingReasonRequired)
	}
	norm := strings.ToLower(strings.TrimFunc(cleaned, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}))
	if _, generic := genericKeepWaitingReasons[norm]; generic {
		return fmt.Errorf("%w: %q is too generic — state what you inspected (logs, task_read output, process, or workspace changes) and why the task is still progressing", ErrKeepWaitingReasonRequired, cleaned)
	}
	if utf8.RuneCountInString(cleaned) < minKeepWaitingReasonRunes {
		return fmt.Errorf("%w: reason is too brief (%q) — provide concrete verification evidence from inspecting the task", ErrKeepWaitingReasonRequired, cleaned)
	}
	distinctAlnum := make(map[rune]struct{}, 8)
	for _, r := range norm {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			distinctAlnum[r] = struct{}{}
		}
	}
	if len(distinctAlnum) < 2 {
		return fmt.Errorf("%w: reason must contain concrete verification evidence", ErrKeepWaitingReasonRequired)
	}
	return nil
}

func mergeTaskStallMeta(a, b *state.TaskStallMeta) *state.TaskStallMeta {
	return state.MergeTaskStallMeta(a, b)
}

func stripRandomHostIDSuffix(id string) (string, bool) {
	if len(id) <= 5 || id[len(id)-5] != '-' {
		return "", false
	}
	suf := id[len(id)-4:]
	for i := 0; i < 4; i++ {
		c := suf[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return "", false
		}
	}
	return id[:len(id)-5], true
}

func (h *Hub) isConfiguredSyncPeerID(id string) bool {
	if h == nil || strings.TrimSpace(id) == "" {
		return false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil || h.cfg.Sync == nil {
		return false
	}
	for _, p := range h.cfg.Sync.Peers {
		if strings.EqualFold(strings.TrimSpace(p.ID), strings.TrimSpace(id)) {
			return true
		}
	}
	return false
}

// isSelfOriginHost reports whether originHost refers to this Hub instance
// (empty, "local", HostID, selfCanonicalScheduleID, or local project node ID).
func (h *Hub) isSelfOriginHost(originHost string) bool {
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, "local") {
		return true
	}
	if h == nil {
		return false
	}
	if hid := strings.TrimSpace(h.HostID()); hid != "" {
		if strings.EqualFold(origin, hid) {
			return true
		}
		if base, ok := stripRandomHostIDSuffix(hid); ok && strings.EqualFold(origin, base) && !h.isConfiguredSyncPeerID(origin) {
			return true
		}
	}
	if sid := strings.TrimSpace(h.selfCanonicalScheduleID()); sid != "" {
		if strings.EqualFold(origin, sid) {
			return true
		}
		if base, ok := stripRandomHostIDSuffix(sid); ok && strings.EqualFold(origin, base) && !h.isConfiguredSyncPeerID(origin) {
			return true
		}
	}
	if h.isLocalNodeTarget(origin) {
		return true
	}
	return false
}

// isTaskHostedRemotely reports whether tk is owned/hosted by a different cluster
// node (no local activeTaskRun and a non-local OriginHost or live remote owner).
// Non-owner nodes must never run local stall checks, self-check wakes, stall
// cards, or auto stop-loss on remotely hosted tasks unless explicit failover
// transfers ownership and launches a local run.
func (h *Hub) isTaskHostedRemotely(tk state.BotTask) bool {
	if h == nil {
		return false
	}
	if h.lookupTaskRun(tk.ID) != nil {
		return false
	}
	if origin := strings.TrimSpace(tk.OriginHost); origin != "" && !h.isSelfOriginHost(origin) {
		return true
	}
	if origin, ok := h.LookupRemoteTaskOrigin(tk.ID); ok && !h.isSelfOriginHost(origin) {
		return true
	}
	return false
}

func (h *Hub) claimStallEscalateInFlight(taskID string) bool {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return false
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	if h.stallEscalateInFlight == nil {
		h.stallEscalateInFlight = make(map[string]struct{})
	}
	if _, busy := h.stallEscalateInFlight[taskID]; busy {
		return false
	}
	h.stallEscalateInFlight[taskID] = struct{}{}
	return true
}

func (h *Hub) releaseStallEscalateInFlight(taskID string) {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	h.tasksMu.Lock()
	delete(h.stallEscalateInFlight, taskID)
	h.tasksMu.Unlock()
}

func (h *Hub) findPendingTaskStallCards(botID, taskID string) []state.ChatMessage {
	if h == nil || h.store == nil {
		return nil
	}
	botID = strings.TrimSpace(botID)
	taskID = strings.TrimSpace(taskID)
	if botID == "" || taskID == "" {
		return nil
	}
	cards, err := h.store.ListRecentBotCards(botID, 50)
	if err != nil || len(cards) == 0 {
		return nil
	}
	var out []state.ChatMessage
	for _, msg := range cards {
		if msg.Card == nil || msg.Card.Code != CardCodeTaskStalled {
			continue
		}
		if msg.Card.Status != state.ChatCardStatusPending {
			continue
		}
		if strings.TrimSpace(msg.Card.TaskID) != taskID {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func (h *Hub) resolveAllPendingTaskStallCards(botID, taskID, knownCardID, excludeCardID, nextStatus, reason, resolvedLabel, summary string) int {
	if h == nil || h.store == nil {
		return 0
	}
	excludeCardID = strings.TrimSpace(excludeCardID)
	seen := make(map[string]struct{})
	resolved := 0
	resolveOne := func(cid string) {
		cid = strings.TrimSpace(cid)
		if cid == "" || cid == excludeCardID {
			return
		}
		if _, dup := seen[cid]; dup {
			return
		}
		seen[cid] = struct{}{}
		h.resolveTaskSystemCard(cid, nextStatus, reason, resolvedLabel, summary)
		resolved++
	}
	if knownCardID != "" {
		resolveOne(knownCardID)
	}
	for _, msg := range h.findPendingTaskStallCards(botID, taskID) {
		if msg.Card != nil {
			resolveOne(msg.Card.ID)
		}
	}
	return resolved
}

// reconcileSyncedTaskStallCards resolves any local pending stall alert cards
// when a peer-replicated task update proves the task has terminated, been
// extended via keep-waiting, or resumed real progress after the card was created.
func (h *Hub) reconcileSyncedTaskStallCards(prev state.BotTask, hadPrev bool, next state.BotTask) {
	if h == nil || h.store == nil || strings.TrimSpace(next.ID) == "" || strings.TrimSpace(next.BotID) == "" {
		return
	}
	pending := h.findPendingTaskStallCards(next.BotID, next.ID)
	if len(pending) == 0 {
		return
	}
	if state.IsTaskTerminalStatus(next.Status) {
		status := state.ChatCardStatusDismissed
		reason := state.CardResolveReasonCompleted
		label := "Completed"
		summary := "Task completed"
		switch next.Status {
		case state.TaskStatusCancelled:
			status = state.ChatCardStatusConfirmed
			reason = state.CardResolveReasonStop
			label = "Stopped"
			summary = firstNonEmptyTrimmed(next.Error, "Task stopped")
		case state.TaskStatusFailed:
			status = state.ChatCardStatusDismissed
			reason = state.CardResolveReasonFailed
			label = "Failed"
			summary = firstNonEmptyTrimmed(next.Error, "Task failed")
		}
		for _, msg := range pending {
			if msg.Card != nil {
				h.resolveTaskSystemCard(msg.Card.ID, status, reason, label, summary)
			}
		}
		return
	}
	if strings.TrimSpace(next.StalledAt) != "" || strings.TrimSpace(next.StallAlertCardID) != "" {
		return
	}
	prevKeepCount := 0
	prevLastKeep := ""
	if hadPrev && prev.StallMeta != nil {
		prevKeepCount = prev.StallMeta.KeepWaitingCount
		prevLastKeep = state.NormalizeTimestampUTC(strings.TrimSpace(prev.StallMeta.LastKeepWaitingAt))
	}
	nextKeepCount := 0
	nextLastKeep := ""
	var latestKeepReason string
	var latestKeepExtend int
	if next.StallMeta != nil {
		nextKeepCount = next.StallMeta.KeepWaitingCount
		nextLastKeep = state.NormalizeTimestampUTC(strings.TrimSpace(next.StallMeta.LastKeepWaitingAt))
		if n := len(next.StallMeta.KeepWaitingHistory); n > 0 {
			lastRec := next.StallMeta.KeepWaitingHistory[n-1]
			latestKeepReason = strings.TrimSpace(lastRec.Reason)
			latestKeepExtend = lastRec.ExtendMinutes
		}
	}
	keepWaitingAdvanced := nextKeepCount > prevKeepCount || (nextLastKeep != "" && nextLastKeep > prevLastKeep)
	wasStalled := hadPrev && (strings.TrimSpace(prev.StalledAt) != "" || strings.TrimSpace(prev.StallAlertCardID) != "")
	nextProgressNorm := state.NormalizeTimestampUTC(strings.TrimSpace(next.LastProgressAt))
	for _, msg := range pending {
		if msg.Card == nil {
			continue
		}
		cardCreatedNorm := state.NormalizeTimestampUTC(strings.TrimSpace(msg.CreatedAt))
		if keepWaitingAdvanced || (nextLastKeep != "" && cardCreatedNorm != "" && nextLastKeep >= cardCreatedNorm) {
			cardSummary := "Continuing to wait"
			if latestKeepReason != "" {
				cardSummary = "Continuing to wait: " + truncateRunesSummary(latestKeepReason, 160)
			} else if latestKeepExtend > 0 {
				cardSummary = fmt.Sprintf("Continuing to wait (+%dm)", latestKeepExtend)
			}
			h.resolveTaskSystemCard(msg.Card.ID, state.ChatCardStatusConfirmed, state.CardResolveReasonKeepWaiting, "Keep waiting", cardSummary)
			continue
		}
		if wasStalled || (nextProgressNorm != "" && cardCreatedNorm != "" && nextProgressNorm > cardCreatedNorm) {
			resumeSummary := "Task resumed producing progress"
			if displayAct := sanitizeUserFacingAction(next.CurrentAction); displayAct != "" && !strings.EqualFold(displayAct, "working") {
				resumeSummary = fmt.Sprintf("Task resumed progress (%s)", displayAct)
			}
			h.resolveTaskSystemCard(msg.Card.ID, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Resumed", resumeSummary)
		}
	}
}

// ApplyForwardedKeepWaitingResult synchronizes a remote origin host's
// keep-waiting response into local SQLite, remote live cache, and local pending
// stall alert cards immediately so there is no drift or lingering pending card
// while waiting for background EventLog convergence.
func (h *Hub) ApplyForwardedKeepWaitingResult(updated state.BotTask, opts KeepWaitingOptions) {
	if h == nil || strings.TrimSpace(updated.ID) == "" {
		return
	}
	if h.store != nil && strings.TrimSpace(updated.BotID) != "" {
		_, _ = h.store.UpsertSyncedBotTask(updated)
		if fresh, ok, err := h.store.GetBotTask(updated.ID); err == nil && ok {
			updated = fresh
		}
	}
	if run := h.lookupTaskRun(updated.ID); run != nil && updated.StallMeta != nil {
		run.mergeSyncedStallMeta(updated.StallMeta, h.now().UTC())
	}
	h.remoteLiveMu.Lock()
	if entry := h.remoteLiveTasks[updated.ID]; entry != nil {
		entry.task = updated
		entry.expiresAt = h.now().Add(remoteTaskLiveTTL)
	}
	h.remoteLiveMu.Unlock()
	if !opts.SkipCardResolve && strings.TrimSpace(updated.BotID) != "" {
		cardSummary := "Continuing to wait"
		if reason := strings.Join(strings.Fields(strings.TrimSpace(opts.Reason)), " "); reason != "" {
			cardSummary = "Continuing to wait: " + truncateRunesSummary(reason, 160)
		} else if opts.ExtendMinutes > 0 {
			cardSummary = fmt.Sprintf("Continuing to wait (+%dm)", opts.ExtendMinutes)
		}
		h.resolveAllPendingTaskStallCards(updated.BotID, updated.ID, "", "", state.ChatCardStatusConfirmed, state.CardResolveReasonKeepWaiting, "Keep waiting", cardSummary)
	}
	if strings.TrimSpace(updated.BotID) != "" {
		h.hydrateTaskLiveState(&updated)
		h.BroadcastLocalSSE("task_updated", updated.BotID, updated)
		if updated.RippleID != "" {
			h.broadcastRippleUpdated(updated.RippleID)
		}
	}
}

// ApplyForwardedCardResolution mirrors a remote origin host's resolved card
// state into local SQLite immediately so local UI/context sees the resolution
// without waiting for background EventLog sync.
func (h *Hub) ApplyForwardedCardResolution(resolved state.ChatMessage) {
	if h == nil || h.store == nil || resolved.Card == nil || strings.TrimSpace(resolved.Card.ID) == "" {
		return
	}
	card := *resolved.Card
	if card.Status != state.ChatCardStatusConfirmed && card.Status != state.ChatCardStatusDismissed {
		return
	}
	reason := firstNonEmptyTrimmed(card.ResolvedReason, card.ResolvedActionID)
	h.resolveTaskSystemCard(card.ID, card.Status, reason, card.ResolvedLabel, card.ResultSummary)
	if card.Code == CardCodeTaskStalled && strings.TrimSpace(card.TaskID) != "" {
		botID := firstNonEmptyTrimmed(resolved.BotID, "")
		if botID == "" {
			if tk, ok, err := h.store.GetBotTask(card.TaskID); err == nil && ok {
				botID = tk.BotID
			}
		}
		if botID != "" {
			h.resolveAllPendingTaskStallCards(botID, card.TaskID, "", card.ID, card.Status, reason, card.ResolvedLabel, card.ResultSummary)
		}
	}
}

// LookupCardTaskActionTarget inspects a pending interactive card and returns
// (taskID, actionKind, true) when the chosen action directly controls a task
// (task_keep_waiting, task_cancel, task_redispatch, task_resume).
func (h *Hub) LookupCardTaskActionTarget(cardID, actionID string) (taskID string, actionKind string, ok bool) {
	if h == nil || h.store == nil || strings.TrimSpace(cardID) == "" {
		return "", "", false
	}
	msg, found, err := h.store.GetMessageByUID(strings.TrimSpace(cardID))
	if err != nil || !found || msg.Role != "card" || msg.Card == nil {
		return "", "", false
	}
	actID := strings.TrimSpace(actionID)
	for _, act := range msg.Card.Actions {
		if strings.TrimSpace(act.ID) != actID {
			continue
		}
		switch act.Kind {
		case "task_keep_waiting", "task_cancel", "task_redispatch", "task_resume":
			tid, _ := cardPayloadString(act.Payload, "taskId", "task_id")
			if tid == "" {
				tid = strings.TrimSpace(msg.Card.TaskID)
			}
			if tid != "" {
				return tid, act.Kind, true
			}
		}
	}
	return "", "", false
}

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
		h.RecordWatchdogFencedOrphanSettle()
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

// SetTaskStallEscalateGrace overrides how long the watchdog waits after waking
// the Coordinator before escalating an unresolved stall to a user-facing card (intended for tests).
func (h *Hub) SetTaskStallEscalateGrace(grace time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.taskStallEscalateGrace = grace
	h.tasksMu.Unlock()
}

// SetTaskHardStopThreshold overrides the Stage 3 continuous-silence auto
// stop-loss threshold and KeepWaiting extension unit (intended for tests).
func (h *Hub) SetTaskHardStopThreshold(threshold time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.taskHardStopThreshold = threshold
	h.tasksMu.Unlock()
}

// SetTaskToolStallThreshold overrides how long an actively executing blocking
// long-running tool call may run silently before Stage 1 stall check.
func (h *Hub) SetTaskToolStallThreshold(threshold time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.taskToolStallThreshold = threshold
	h.tasksMu.Unlock()
}

// SetTaskToolHardStopThreshold overrides the Stage 3 auto stop-loss ceiling for
// an actively executing blocking long-running tool call (intended for tests).
func (h *Hub) SetTaskToolHardStopThreshold(threshold time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.taskToolHardStopThreshold = threshold
	h.tasksMu.Unlock()
}

// SetTaskSubagentStallThreshold overrides how long a task waiting on an opaque
// internal harness subagent may remain silent before Stage 1 stall check.
func (h *Hub) SetTaskSubagentStallThreshold(threshold time.Duration) {
	if h == nil {
		return
	}
	h.tasksMu.Lock()
	h.taskSubagentStallThreshold = threshold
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

func (h *Hub) effectiveTaskStallEscalateGrace() time.Duration {
	if h == nil {
		return defaultTaskStallEscalateGrace
	}
	h.tasksMu.Lock()
	d := h.taskStallEscalateGrace
	h.tasksMu.Unlock()
	if d <= 0 {
		return defaultTaskStallEscalateGrace
	}
	return d
}

func (h *Hub) effectiveTaskHardStopThreshold() time.Duration {
	if h == nil {
		return defaultTaskHardStopThreshold
	}
	h.tasksMu.Lock()
	hardD := h.taskHardStopThreshold
	baseD := h.taskStallThreshold
	h.tasksMu.Unlock()
	if hardD > 0 {
		return hardD
	}
	if baseD > defaultTaskHardStopThreshold {
		return baseD * 3
	}
	return defaultTaskHardStopThreshold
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
		return baseD
	}
	return defaultTaskToolStallThreshold
}

func (h *Hub) effectiveTaskToolHardStopThreshold() time.Duration {
	if h == nil {
		return defaultTaskToolHardStopThreshold
	}
	h.tasksMu.Lock()
	toolHardD := h.taskToolHardStopThreshold
	custom := h.taskToolStallThreshold > 0 || h.taskHardStopThreshold > 0 || h.taskStallThreshold > 0
	h.tasksMu.Unlock()
	if toolHardD > 0 {
		return toolHardD
	}
	hardD := h.effectiveTaskHardStopThreshold()
	toolStall := h.effectiveTaskToolStallThreshold()
	candidate := hardD * 2
	if minWithGrace := toolStall + hardD; minWithGrace > candidate {
		candidate = minWithGrace
	}
	if candidate < defaultTaskToolHardStopThreshold && !custom {
		return defaultTaskToolHardStopThreshold
	}
	return candidate
}

func (h *Hub) effectiveTaskSubagentStallThreshold() time.Duration {
	if h == nil {
		return defaultTaskSubagentStallThreshold
	}
	h.tasksMu.Lock()
	subD := h.taskSubagentStallThreshold
	baseD := h.taskStallThreshold
	h.tasksMu.Unlock()
	if subD > 0 {
		return subD
	}
	if baseD > 0 {
		return baseD
	}
	return defaultTaskSubagentStallThreshold
}

func (h *Hub) effectiveTaskSubagentHardStopThreshold() time.Duration {
	hardD := h.effectiveTaskHardStopThreshold()
	subStall := h.effectiveTaskSubagentStallThreshold()
	candidate := hardD * 2
	if minWithGrace := subStall + hardD; minWithGrace > candidate {
		candidate = minWithGrace
	}
	if candidate < defaultTaskSubagentHardStopThreshold && h != nil {
		h.tasksMu.Lock()
		custom := h.taskSubagentStallThreshold > 0 || h.taskHardStopThreshold > 0 || h.taskStallThreshold > 0
		h.tasksMu.Unlock()
		if !custom {
			return defaultTaskSubagentHardStopThreshold
		}
	}
	return candidate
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

func (r *activeTaskRun) resetStallStateLocked() (clearedStall bool, resetMeta bool, oldCardID string) {
	if !r.stalledAt.IsZero() || r.stallStage != taskStallStageNone {
		clearedStall = true
		r.stalledAt = time.Time{}
		oldCardID = r.stallAlertCardID
		r.stallAlertCardID = ""
		r.stallStage = taskStallStageNone
		r.stallCheckWakeAt = time.Time{}
		r.stallEpisodeSeq++
	}
	if clearedStall || r.consecutiveStallCheckCount > 0 || !r.stallSnoozedUntil.IsZero() || !r.hardStopDeadline.IsZero() {
		r.stallProgressEpoch++
		r.consecutiveStallCheckCount = 0
		r.stallSnoozedUntil = time.Time{}
		r.hardStopDeadline = time.Time{}
		resetMeta = true
	}
	return clearedStall, resetMeta, oldCardID
}

func (r *activeTaskRun) clearStaleStallWhileSnoozed(now time.Time) bool {
	if r == nil {
		return false
	}
	now = now.UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stalledAt.IsZero() && r.stallStage == taskStallStageNone && r.stallAlertCardID == "" {
		return false
	}
	if !r.stallSnoozedUntil.IsZero() && !now.Before(r.stallSnoozedUntil) {
		return false
	}
	r.stalledAt = time.Time{}
	r.stallAlertCardID = ""
	r.stallStage = taskStallStageNone
	r.stallCheckWakeAt = time.Time{}
	r.stallEpisodeSeq++
	return true
}

// mergeSyncedStallMeta folds peer-replicated or forwarded stall/grace state
// into an active local run without disturbing live execution progress.
func (r *activeTaskRun) mergeSyncedStallMeta(meta *state.TaskStallMeta, now time.Time) *state.TaskStallMeta {
	if r == nil || meta == nil {
		return nil
	}
	now = now.UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	cur := r.stallMetaSnapshotLocked()
	merged := mergeTaskStallMeta(cur, meta)
	if merged == nil || state.TaskStallMetaEqual(cur, merged) {
		return nil
	}
	r.stallCheckCount = merged.CheckCount
	r.consecutiveStallCheckCount = merged.ConsecutiveCheckCount
	r.stallProgressEpoch = merged.ProgressEpoch
	r.keepWaitingCount = merged.KeepWaitingCount
	if ts, ok := parseTimestamp(merged.ActionStartedAt); ok {
		r.actionStartedAt = ts
	}
	if ts, ok := parseTimestamp(merged.LastKeepWaitingAt); ok {
		r.lastKeepWaitingAt = ts
	}
	if ts, ok := parseTimestamp(merged.SnoozedUntil); ok {
		r.stallSnoozedUntil = ts
	} else {
		r.stallSnoozedUntil = time.Time{}
	}
	if ts, ok := parseTimestamp(merged.HardStopDeadline); ok {
		r.hardStopDeadline = ts
	} else {
		r.hardStopDeadline = time.Time{}
	}
	if len(merged.KeepWaitingHistory) > 0 {
		r.keepWaitingHistory = append([]state.TaskKeepWaitingRecord(nil), merged.KeepWaitingHistory...)
	}
	if !r.stallSnoozedUntil.IsZero() && now.Before(r.stallSnoozedUntil) && (!r.stalledAt.IsZero() || r.stallStage != taskStallStageNone) {
		r.stalledAt = time.Time{}
		r.stallAlertCardID = ""
		r.stallStage = taskStallStageNone
		r.stallCheckWakeAt = time.Time{}
		r.stallEpisodeSeq++
	}
	return merged
}

func (r *activeTaskRun) resetTurnDelegationState() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.subagentDelegatedAt = time.Time{}
	r.subagentTool = ""
	r.mu.Unlock()
}

func (r *activeTaskRun) stallMetaSnapshotLocked() *state.TaskStallMeta {
	var actionStartedStr, lastKeepStr, snoozedUntilStr, hardStopStr string
	if !r.actionStartedAt.IsZero() {
		actionStartedStr = r.actionStartedAt.UTC().Format(state.FixedWidthUTCFormat)
	}
	if !r.lastKeepWaitingAt.IsZero() {
		lastKeepStr = r.lastKeepWaitingAt.UTC().Format(state.FixedWidthUTCFormat)
	}
	if !r.stallSnoozedUntil.IsZero() {
		snoozedUntilStr = r.stallSnoozedUntil.UTC().Format(state.FixedWidthUTCFormat)
	}
	if !r.hardStopDeadline.IsZero() {
		hardStopStr = r.hardStopDeadline.UTC().Format(state.FixedWidthUTCFormat)
	}
	if r.stallCheckCount == 0 && r.consecutiveStallCheckCount == 0 && r.stallProgressEpoch == 0 &&
		r.keepWaitingCount == 0 && actionStartedStr == "" && lastKeepStr == "" &&
		snoozedUntilStr == "" && hardStopStr == "" && len(r.keepWaitingHistory) == 0 {
		return nil
	}
	var hist []state.TaskKeepWaitingRecord
	if len(r.keepWaitingHistory) > 0 {
		hist = append([]state.TaskKeepWaitingRecord(nil), r.keepWaitingHistory...)
	}
	return &state.TaskStallMeta{
		CheckCount:            r.stallCheckCount,
		ConsecutiveCheckCount: r.consecutiveStallCheckCount,
		ProgressEpoch:         r.stallProgressEpoch,
		KeepWaitingCount:      r.keepWaitingCount,
		ActionStartedAt:       actionStartedStr,
		LastKeepWaitingAt:     lastKeepStr,
		SnoozedUntil:          snoozedUntilStr,
		HardStopDeadline:      hardStopStr,
		KeepWaitingHistory:    hist,
	}
}

func (r *activeTaskRun) stallMetaSnapshot() *state.TaskStallMeta {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	meta := r.stallMetaSnapshotLocked()
	r.mu.Unlock()
	return meta
}

func (r *activeTaskRun) recordProgress(now time.Time, action string, persistInterval time.Duration) (clearedStall bool, oldCardID string, shouldPersist bool, lastProgressStr, curAction, stalledAtStr, cardIDStr string, stallMeta *state.TaskStallMeta) {
	if r == nil {
		return false, "", false, "", "", "", "", nil
	}
	now = now.UTC()
	action = strings.TrimSpace(action)
	r.mu.Lock()
	r.lastProgressAt = now
	if action != "" {
		if action != r.currentAction || r.actionStartedAt.IsZero() {
			r.actionStartedAt = now
		}
		r.currentAction = action
		if isAsyncInternalSubagentLauncher(action) {
			r.subagentDelegatedAt = now
			r.subagentTool = action
		}
	} else if r.actionStartedAt.IsZero() {
		r.actionStartedAt = now
	}
	var resetMeta bool
	clearedStall, resetMeta, oldCardID = r.resetStallStateLocked()
	if clearedStall || resetMeta || r.lastProgressPersist.IsZero() || now.Sub(r.lastProgressPersist) >= persistInterval {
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
		stallMeta = r.stallMetaSnapshotLocked()
	}
	r.mu.Unlock()
	return clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr, stallMeta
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

func (r *activeTaskRun) recordToolState(now time.Time, openCount int, activeTool string, persistInterval time.Duration) (clearedStall bool, oldCardID string, shouldPersist bool, lastProgressStr, curAction, stalledAtStr, cardIDStr string, stallMeta *state.TaskStallMeta) {
	if r == nil {
		return false, "", false, "", "", "", "", nil
	}
	now = now.UTC()
	if openCount < 0 {
		openCount = 0
	}
	activeTool = strings.TrimSpace(activeTool)
	r.mu.Lock()
	prevOpen := r.openToolCount
	prevTool := r.activeTool
	r.openToolCount = openCount
	r.lastHeartbeatAt = now
	r.lastProgressAt = now
	if openCount > 0 {
		if activeTool != "" {
			// Preserve actionStartedAt when the same long-running tool emits repeated state updates.
			if prevOpen == 0 || activeTool != prevTool || r.actionStartedAt.IsZero() {
				r.actionStartedAt = now
			}
			r.activeTool = activeTool
			r.currentAction = activeTool
			if isAsyncInternalSubagentLauncher(activeTool) {
				r.subagentDelegatedAt = now
				r.subagentTool = activeTool
			}
		} else if r.actionStartedAt.IsZero() {
			r.actionStartedAt = now
		}
		if !r.reconnecting && r.waitingUserSince.IsZero() {
			r.phase = taskPhaseRunningTool
		}
	} else {
		if prevOpen > 0 || r.actionStartedAt.IsZero() {
			r.actionStartedAt = now
		}
		r.activeTool = ""
		if !r.reconnecting && r.waitingUserSince.IsZero() {
			r.phase = taskPhaseThinking
		}
	}
	var resetMeta bool
	clearedStall, resetMeta, oldCardID = r.resetStallStateLocked()
	if clearedStall || resetMeta || r.lastProgressPersist.IsZero() || now.Sub(r.lastProgressPersist) >= persistInterval {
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
		stallMeta = r.stallMetaSnapshotLocked()
	}
	r.mu.Unlock()
	return clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr, stallMeta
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
		if !r.waitingUserSince.IsZero() {
			r.phase = taskPhaseWaitingUser
		} else if r.openToolCount > 0 {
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
		clearedStall, _, oldCardID = r.resetStallStateLocked()
	}
	r.lastProgressPersist = now
	if !r.lastProgressAt.IsZero() {
		lastProgressStr = r.lastProgressAt.Format(state.FixedWidthUTCFormat)
	}
	curAction = r.currentAction
	r.mu.Unlock()
	return clearedStall, oldCardID, lastProgressStr, curAction
}

func (r *activeTaskRun) enterWaitingUser(now time.Time) {
	if r == nil {
		return
	}
	now = now.UTC()
	r.mu.Lock()
	if r.waitingUserSince.IsZero() {
		r.waitingUserSince = now
	}
	if r.phase != taskPhaseWaitingUser {
		r.waitingUserPrevPhase = r.phase
	}
	r.phase = taskPhaseWaitingUser
	r.mu.Unlock()
}

func (r *activeTaskRun) isWaitingUser() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	waiting := r.phase == taskPhaseWaitingUser
	r.mu.Unlock()
	return waiting
}

func (r *activeTaskRun) exitWaitingUser(now time.Time) string {
	if r == nil {
		return ""
	}
	now = now.UTC()
	r.mu.Lock()
	r.waitingUserSince = time.Time{}
	if r.reconnecting {
		r.phase = taskPhaseReconnecting
	} else if r.openToolCount > 0 {
		r.phase = taskPhaseRunningTool
	} else {
		r.phase = taskPhaseThinking
	}
	r.waitingUserPrevPhase = ""
	r.lastProgressAt = now
	r.lastProgressPersist = now
	_, _, oldCardID := r.resetStallStateLocked()
	r.mu.Unlock()
	return oldCardID
}

func (r *activeTaskRun) recordHeartbeat(now time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.lastHeartbeatAt = now.UTC()
	r.mu.Unlock()
}

type taskStallSnapshot struct {
	lastProgressAt             time.Time
	lastHeartbeatAt            time.Time
	actionStartedAt            time.Time
	stalledAt                  time.Time
	snoozedUntil               time.Time
	hardStopDeadline           time.Time
	waitingUserSince           time.Time
	stallCheckWakeAt           time.Time
	subagentDelegatedAt        time.Time
	subagentTool               string
	phase                      string
	openToolCount              int
	reconnecting               bool
	currentAction              string
	activeTool                 string
	stallAlertCardID           string
	stallStage                 taskStallStage
	stallEpisodeSeq            uint64
	stallCheckCount            int
	consecutiveStallCheckCount int
	progressEpoch              int
	keepWaitingCount           int
	keepWaitingHistory         []state.TaskKeepWaitingRecord
}

func (r *activeTaskRun) stallCheckSnapshot() taskStallSnapshot {
	if r == nil {
		return taskStallSnapshot{}
	}
	r.mu.Lock()
	var hist []state.TaskKeepWaitingRecord
	if len(r.keepWaitingHistory) > 0 {
		hist = append([]state.TaskKeepWaitingRecord(nil), r.keepWaitingHistory...)
	}
	snap := taskStallSnapshot{
		lastProgressAt:             r.lastProgressAt,
		lastHeartbeatAt:            r.lastHeartbeatAt,
		actionStartedAt:            r.actionStartedAt,
		stalledAt:                  r.stalledAt,
		snoozedUntil:               r.stallSnoozedUntil,
		hardStopDeadline:           r.hardStopDeadline,
		waitingUserSince:           r.waitingUserSince,
		stallCheckWakeAt:           r.stallCheckWakeAt,
		subagentDelegatedAt:        r.subagentDelegatedAt,
		subagentTool:               r.subagentTool,
		phase:                      r.phase,
		openToolCount:              r.openToolCount,
		reconnecting:               r.reconnecting,
		currentAction:              r.currentAction,
		activeTool:                 r.activeTool,
		stallAlertCardID:           r.stallAlertCardID,
		stallStage:                 r.stallStage,
		stallEpisodeSeq:            r.stallEpisodeSeq,
		stallCheckCount:            r.stallCheckCount,
		consecutiveStallCheckCount: r.consecutiveStallCheckCount,
		progressEpoch:              r.stallProgressEpoch,
		keepWaitingCount:           r.keepWaitingCount,
		keepWaitingHistory:         hist,
	}
	r.mu.Unlock()
	return snap
}

func (r *activeTaskRun) beginStallCoordinatorCheck(now time.Time) (uint64, int, int, *state.TaskStallMeta, bool) {
	if r == nil {
		return 0, 0, 0, nil, false
	}
	now = now.UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancelled || r.finishing || r.reconnecting || !r.waitingUserSince.IsZero() || r.phase == taskPhaseWaitingUser || r.stallStage != taskStallStageNone {
		return 0, 0, 0, nil, false
	}
	if !r.stallSnoozedUntil.IsZero() && now.Before(r.stallSnoozedUntil) {
		return 0, 0, 0, nil, false
	}
	r.stallStage = taskStallStageCoordinatorCheck
	r.stalledAt = now
	r.stallCheckWakeAt = now
	r.stallEpisodeSeq++
	r.stallCheckCount++
	r.consecutiveStallCheckCount++
	return r.stallEpisodeSeq, r.stallCheckCount, r.consecutiveStallCheckCount, r.stallMetaSnapshotLocked(), true
}

func (r *activeTaskRun) markStallEscalatedCard(now time.Time, expectedEpisode uint64, cardID string) bool {
	if r == nil {
		return false
	}
	now = now.UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancelled || r.finishing || r.reconnecting || !r.waitingUserSince.IsZero() || r.phase == taskPhaseWaitingUser {
		return false
	}
	if !r.stallSnoozedUntil.IsZero() && now.Before(r.stallSnoozedUntil) {
		return false
	}
	if r.stallEpisodeSeq != expectedEpisode || r.stallStage != taskStallStageCoordinatorCheck || r.stallAlertCardID != "" {
		return false
	}
	r.stallStage = taskStallStageUserCard
	if r.stalledAt.IsZero() {
		r.stalledAt = now
	}
	r.stallAlertCardID = strings.TrimSpace(cardID)
	return true
}

// snoozeStall clears the active stall alert and extends the next check and
// Stage 3 hard-stop windows WITHOUT resetting lastProgressAt, actionStartedAt,
// stallCheckCount, consecutiveStallCheckCount, or keepWaitingCount, so
// cumulative durations, consecutive silence counts, and prior allowances
// remain visible on subsequent self-checks.
func (r *activeTaskRun) snoozeStall(now, snoozeUntil, nextHardStop time.Time, rec state.TaskKeepWaitingRecord) (string, *state.TaskStallMeta) {
	if r == nil {
		return "", nil
	}
	now = now.UTC()
	snoozeUntil = snoozeUntil.UTC()
	nextHardStop = nextHardStop.UTC()
	r.mu.Lock()
	oldCardID := r.stallAlertCardID
	r.stalledAt = time.Time{}
	r.stallAlertCardID = ""
	r.stallStage = taskStallStageNone
	r.stallEpisodeSeq++
	r.stallCheckWakeAt = time.Time{}
	if snoozeUntil.After(r.stallSnoozedUntil) {
		r.stallSnoozedUntil = snoozeUntil
	}
	if nextHardStop.After(r.hardStopDeadline) {
		r.hardStopDeadline = nextHardStop
	}
	r.keepWaitingCount++
	r.lastKeepWaitingAt = now
	r.keepWaitingHistory = append(r.keepWaitingHistory, rec)
	if len(r.keepWaitingHistory) > maxKeepWaitingHistoryEntries {
		r.keepWaitingHistory = append([]state.TaskKeepWaitingRecord(nil), r.keepWaitingHistory[len(r.keepWaitingHistory)-maxKeepWaitingHistoryEntries:]...)
	}
	meta := r.stallMetaSnapshotLocked()
	r.mu.Unlock()
	return oldCardID, meta
}

func (r *activeTaskRun) recordLastStallAlert(view *state.TaskStallAlertView) {
	if r == nil || view == nil {
		return
	}
	cp := *view
	r.mu.Lock()
	r.lastStallAlert = &cp
	r.mu.Unlock()
}

func (r *activeTaskRun) lastStallAlertSnapshot() *state.TaskStallAlertView {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastStallAlert == nil {
		return nil
	}
	cp := *r.lastStallAlert
	return &cp
}

func (h *Hub) applyTaskProgressUpdate(taskID string, clearedStall bool, oldCardID string, shouldPersist bool, lastProgressStr, curAction, stalledAtStr, cardIDStr string, stallMeta *state.TaskStallMeta) {
	if !clearedStall && !shouldPersist {
		return
	}
	if h.store == nil {
		return
	}
	_ = h.store.UpdateBotTaskProgress(taskID, lastProgressStr, curAction, stalledAtStr, cardIDStr)
	if stallMeta != nil {
		_ = h.store.UpdateBotTaskStallMeta(taskID, stallMeta)
	}
	if clearedStall {
		resumeSummary := "Task resumed producing progress"
		if displayAct := sanitizeUserFacingAction(curAction); displayAct != "" && !strings.EqualFold(displayAct, "working") {
			resumeSummary = fmt.Sprintf("Task resumed progress (%s)", displayAct)
		}
		if tk, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
			h.resolveAllPendingTaskStallCards(tk.BotID, tk.ID, oldCardID, "", state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Resumed", resumeSummary)
			evPayload := map[string]any{
				"status":    tk.Status,
				"stalled":   false,
				"recovered": true,
			}
			if oldCardID != "" {
				evPayload["stallCardId"] = oldCardID
				evPayload["stallCardStatus"] = state.ChatCardStatusDismissed
				evPayload["stallCardReason"] = state.CardResolveReasonResumed
				evPayload["stallCardSummary"] = resumeSummary
			}
			_, _ = h.store.AppendBotTaskEvent(tk.ID, tk.BotID, state.TaskEventStatus, evPayload)
			h.hydrateTaskLiveState(&tk)
			h.broadcast(Event{Type: "task_updated", BotID: tk.BotID, Payload: tk})
			if tk.RippleID != "" {
				h.broadcastRippleUpdated(tk.RippleID)
			}
		} else if oldCardID != "" {
			h.resolveTaskSystemCard(oldCardID, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Resumed", resumeSummary)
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
	clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr, stallMeta := run.recordProgress(now, action, defaultTaskProgressPersistInterval)
	h.applyTaskProgressUpdate(taskID, clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr, stallMeta)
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
	clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr, stallMeta := run.recordToolState(now, openCount, activeTool, defaultTaskProgressPersistInterval)
	h.applyTaskProgressUpdate(taskID, clearedStall, oldCardID, shouldPersist, lastProgressStr, curAction, stalledAtStr, cardIDStr, stallMeta)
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
	h.applyTaskProgressUpdate(taskID, clearedStall, oldCardID, true, lastProgressStr, curAction, "", "", run.stallMetaSnapshot())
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

func stripLeadingEventSeqAndPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) > 1 && s[0] == '#' {
		i := 1
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i > 1 && i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			s = strings.TrimSpace(s[i:])
		}
	}
	low := strings.ToLower(s)
	for _, pfx := range []string{"tool:", "status:", "notice:", "error:"} {
		if strings.HasPrefix(low, pfx) {
			s = strings.TrimSpace(s[len(pfx):])
			break
		}
	}
	return s
}

func extractNormalizedToolIdentifier(raw string) string {
	s := stripLeadingEventSeqAndPrefix(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	for _, pfx := range []string{"run ", "call ", "invoke "} {
		if strings.HasPrefix(low, pfx) {
			if rest := strings.TrimSpace(low[len(pfx):]); rest != "" {
				low = rest
				break
			}
		}
	}
	end := len(low)
	for i := 0; i < len(low); i++ {
		switch low[i] {
		case ' ', '\t', '\n', '\r', '(', ')', '[', ']', ',', '=':
			end = i
		}
		if end != len(low) {
			break
		}
	}
	tok := strings.Trim(low[:end], ".:;\"'`")
	if idx := strings.LastIndex(tok, "__"); idx >= 0 && idx+2 < len(tok) {
		tok = tok[idx+2:]
	}
	if idx := strings.LastIndex(tok, ":"); idx >= 0 && idx+1 < len(tok) {
		tok = tok[idx+1:]
	}
	if idx := strings.LastIndex(tok, "/"); idx >= 0 && idx+1 < len(tok) {
		tok = tok[idx+1:]
	}
	return strings.TrimSpace(tok)
}

func isInternalSubagentTool(raw string) bool {
	switch extractNormalizedToolIdentifier(raw) {
	case "invoke_subagent",
		"run_workflow",
		"swarm",
		"agent",
		"task",
		"taskoutput",
		"task_output",
		"subagent",
		"run_subagent",
		"spawn_subagent",
		"invoke_agent",
		"spawn_agent",
		"wait_agent",
		"dispatch_agent",
		"delegate_task",
		"collab_agent_tool_call",
		"collabagenttoolcall":
		return true
	default:
		return false
	}
}

func isAsyncInternalSubagentLauncher(raw string) bool {
	switch extractNormalizedToolIdentifier(raw) {
	case "invoke_subagent",
		"run_workflow",
		"swarm",
		"agent",
		"task",
		"spawn_agent",
		"spawn_subagent":
		return true
	default:
		return false
	}
}

func isWaitingOnInternalSubagent(snap taskStallSnapshot, curAction string, lastActivity time.Time) bool {
	if snap.openToolCount > 0 && isInternalSubagentTool(snap.activeTool) {
		return true
	}
	if isInternalSubagentTool(curAction) {
		return true
	}
	if !snap.subagentDelegatedAt.IsZero() && !lastActivity.IsZero() &&
		!lastActivity.Before(snap.subagentDelegatedAt) &&
		lastActivity.Sub(snap.subagentDelegatedAt) <= defaultTaskSubagentAsyncWindow {
		return true
	}
	return false
}

// isLongRunningBlockingTool classifies tool/command identifiers that legitimately
// block for extended durations without streaming intermediate events (shell/command
// execution across all harnesses, builds, test suites, CI watches, container builds,
// and large downloads), while excluding fast local metadata/file-edit tools.
func isLongRunningBlockingTool(raw string) bool {
	tok := extractNormalizedToolIdentifier(raw)
	if tok == "" {
		return false
	}
	switch tok {
	case "read_file", "edit_file", "write_file", "create_file", "delete_file",
		"list_dir", "find_by_name", "grep_search", "search_web", "web_search",
		"update_steps", "todo_write", "todowrite",
		"task_status", "task_read", "task_send", "task_cancel", "task_keep_waiting",
		"task_diff", "task_land", "task_rollback", "task_update", "task_spawn",
		"list_bots", "list_devices", "recall_memory", "read_memory", "save_memory",
		"forget_memory", "recall_session", "search_history", "send_message", "send_card",
		"open_stage", "discover_tools", "call_tool", "compact_context", "expand_compact",
		"list_vault_items", "use_vault_item", "propose_vault_save":
		return false
	}
	switch tok {
	case "bash", "shell", "sh", "zsh", "fish",
		"shell_command", "exec_command", "execute_command", "local_shell_call",
		"command_execution", "run_command", "run_shell", "run_shell_command",
		"run_terminal_cmd", "run_in_terminal", "command_status", "terminal",
		"exec", "powershell", "pwsh", "cmd", "node_exec", "desktop_task",
		"go", "make", "gmake", "cmake", "ninja", "bazel", "buck", "buck2",
		"xcodebuild", "swift", "swiftc", "clang", "clang++", "gcc", "g++",
		"rustc", "cargo", "gradle", "gradlew", "mvn", "mvnw", "ant", "sbt",
		"dotnet", "msbuild", "npm", "npx", "pnpm", "yarn", "bun", "deno",
		"vite", "webpack", "esbuild", "tsc", "jest", "vitest", "playwright",
		"cypress", "pytest", "unittest", "tox", "nox", "pip", "pip3", "uv",
		"poetry", "conda", "flutter", "dart", "pod", "fastlane",
		"docker", "docker-compose", "podman", "buildah", "helm", "kubectl",
		"terraform", "ansible", "gh", "glab", "ci",
		"curl", "wget", "rsync", "scp", "brew", "apt", "apt-get", "yum",
		"dnf", "pacman", "apk", "tar", "zip", "unzip", "ffmpeg":
		return true
	}
	for _, ext := range []string{".sh", ".bash", ".zsh", ".py", ".rb", ".ps1"} {
		if strings.HasSuffix(tok, ext) && len(tok) > len(ext) {
			return true
		}
	}
	parts := strings.FieldsFunc(tok, func(r rune) bool {
		return r == '_' || r == '-' || r == '.'
	})
	for _, part := range parts {
		switch part {
		case "build", "compile", "assemble", "archive", "bundle",
			"test", "tests", "lint", "bench", "benchmark", "deploy",
			"package", "install", "download", "migrate", "ci",
			"regress", "e2e", "integration", "shell", "exec", "command", "cmd":
			return true
		}
	}
	return false
}

func isRunningLongBlockingTool(snap taskStallSnapshot, curAction string) bool {
	if snap.openToolCount <= 0 {
		return false
	}
	if isLongRunningBlockingTool(snap.activeTool) {
		return true
	}
	if strings.TrimSpace(snap.activeTool) == "" && isLongRunningBlockingTool(curAction) {
		return true
	}
	return false
}

func (h *Hub) effectiveThresholdsForTask(snap taskStallSnapshot, curAction string, lastActivity time.Time, hasActiveChild bool, basePhase string) (effStall, effHardStop time.Duration, phase string) {
	effStall = h.effectiveTaskStallThreshold()
	effHardStop = h.effectiveTaskHardStopThreshold()
	phase = basePhase
	if phase == "" {
		if snap.openToolCount > 0 {
			phase = taskPhaseRunningTool
		} else {
			phase = taskPhaseThinking
		}
	}
	if isWaitingOnInternalSubagent(snap, curAction, lastActivity) {
		return h.effectiveTaskSubagentStallThreshold(), h.effectiveTaskSubagentHardStopThreshold(), taskPhaseWaitingSubagent
	}
	if isRunningLongBlockingTool(snap, curAction) {
		return h.effectiveTaskToolStallThreshold(), h.effectiveTaskToolHardStopThreshold(), taskPhaseRunningTool
	}
	if hasActiveChild {
		phase = taskPhaseWaitingSubagent
	}
	return effStall, effHardStop, phase
}

func isTaskWaitingUserStatus(status string) bool {
	switch status {
	case state.TaskStatusWaitingApproval,
		state.TaskStatusWaitingQuestion,
		state.TaskStatusWaitingSecret,
		state.TaskStatusWaitingTakeover:
		return true
	default:
		return false
	}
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

// effectiveTaskStallDeadlines resolves the effective grace snooze deadline and
// Stage 3 hard-stop deadline by combining in-memory activeTaskRun state with
// persisted/synced TaskStallMeta (respecting ProgressEpoch so stale epochs never
// resurrect a cleared snooze, while also recovering legacy peers that only
// persisted LastKeepWaitingAt).
func effectiveTaskStallDeadlines(tk state.BotTask, snap taskStallSnapshot, lastActivity time.Time, effStall time.Duration) (snoozedUntil, hardStopDeadline time.Time) {
	snoozedUntil = snap.snoozedUntil
	hardStopDeadline = snap.hardStopDeadline
	meta := tk.StallMeta
	if meta == nil {
		return snoozedUntil, hardStopDeadline
	}
	if meta.ProgressEpoch < snap.progressEpoch {
		return snoozedUntil, hardStopDeadline
	}
	if meta.ProgressEpoch > snap.progressEpoch {
		// Persisted/synced state has a newer progress reset epoch than the local snapshot.
		snoozedUntil = time.Time{}
		hardStopDeadline = time.Time{}
	}
	if ts, ok := parseTimestamp(meta.SnoozedUntil); ok && ts.After(snoozedUntil) {
		snoozedUntil = ts
	}
	if ts, ok := parseTimestamp(meta.HardStopDeadline); ok && ts.After(hardStopDeadline) {
		hardStopDeadline = ts
	}
	// Legacy heterogeneous peer fallback: older hosts did not persist SnoozedUntil,
	// only LastKeepWaitingAt + KeepWaitingHistory. Only apply when ProgressEpoch == 0
	// and no real progress occurred after LastKeepWaitingAt.
	if snoozedUntil.IsZero() && meta.ProgressEpoch == 0 && snap.progressEpoch == 0 && strings.TrimSpace(meta.LastKeepWaitingAt) != "" {
		if lkw, ok := parseTimestamp(meta.LastKeepWaitingAt); ok && (lastActivity.IsZero() || !lastActivity.After(lkw)) {
			extDur := effStall
			if extDur <= 0 {
				extDur = defaultTaskStallThreshold
			}
			for i := len(meta.KeepWaitingHistory) - 1; i >= 0; i-- {
				rec := meta.KeepWaitingHistory[i]
				if strings.TrimSpace(rec.At) == strings.TrimSpace(meta.LastKeepWaitingAt) && rec.ExtendMinutes > 0 {
					extDur = time.Duration(rec.ExtendMinutes) * time.Minute
					break
				}
			}
			if cand := lkw.Add(extDur); cand.After(snoozedUntil) {
				snoozedUntil = cand
			}
		}
	}
	return snoozedUntil, hardStopDeadline
}

// isSilentTaskStallAllow reports whether a task:stall:<taskId> Coordinator turn
// completed a routine Check #1 keep-waiting allow (active grace period, no
// active intervention tool, and consecutive check <= 1) so routine "verified
// still running, extended 15m" prose is silenced automatically instead of
// spamming the user's main chat stream.
func (h *Hub) isSilentTaskStallAllow(opts SendOptions, tools []string) bool {
	if h == nil || h.store == nil {
		return false
	}
	src := strings.TrimSpace(opts.Source)
	if !strings.HasPrefix(src, "task:stall:") {
		return false
	}
	taskID := strings.TrimSpace(strings.TrimPrefix(src, "task:stall:"))
	if taskID == "" || hasStallInterventionTool(tools) {
		return false
	}
	tk, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || tk.Status != state.TaskStatusRunning || strings.TrimSpace(tk.StalledAt) != "" {
		return false
	}
	var snap taskStallSnapshot
	if run := h.lookupTaskRun(taskID); run != nil {
		snap = run.stallCheckSnapshot()
	}
	consec := snap.consecutiveStallCheckCount
	if tk.StallMeta != nil {
		if tk.StallMeta.ProgressEpoch > snap.progressEpoch {
			consec = tk.StallMeta.ConsecutiveCheckCount
		} else if tk.StallMeta.ProgressEpoch == snap.progressEpoch && tk.StallMeta.ConsecutiveCheckCount > consec {
			consec = tk.StallMeta.ConsecutiveCheckCount
		}
	}
	if consec >= 2 {
		return false
	}
	lastAct := snap.lastProgressAt
	if lastAct.IsZero() {
		if ts, parsed := parseTimestamp(tk.LastProgressAt); parsed {
			lastAct = ts
		} else if ts, parsed := parseTimestamp(tk.StartedAt); parsed {
			lastAct = ts
		} else if ts, parsed := parseTimestamp(tk.CreatedAt); parsed {
			lastAct = ts
		}
	}
	snoozedUntil, _ := effectiveTaskStallDeadlines(tk, snap, lastAct, h.effectiveTaskStallThreshold())
	return !snoozedUntil.IsZero() && h.now().UTC().Before(snoozedUntil)
}

// CheckStalledTasksAt inspects running tasks at the given timestamp using the
// unified stall/timeout policy:
//   - Stage 1 (unified fixed 15m no real progress, both initial and re-checks):
//     wake owning Coordinator first to self-check and diagnose (no immediate
//     user card). Healthy allow on check #1 is silent (NO_REPLY); check #2+
//     escalates pressure to optimize instead of blindly waiting. If unresolved
//     after self-check (or escalate grace) outside any valid grace window,
//     escalate to the interactive user card.
//   - Stage 2 (human/bot closed loop): KeepWaiting extends next check by fixed
//     15m (persisted & synced across hosts) and extends Stage 3 hard-stop
//     without resetting cumulative/consecutive counters or total durations.
//   - Stage 3 (safety-net continuous-silence stop-loss, extended by KeepWaiting):
//     auto-stop the task for stop-loss and immediately wake the Coordinator.
func (h *Hub) CheckStalledTasksAt(now time.Time) {
	if h == nil || h.isClosed() || h.store == nil || h.IsDraining() {
		return
	}
	now = now.UTC()
	escalateGrace := h.effectiveTaskStallEscalateGrace()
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
	childrenByParent := make(map[string][]state.BotTask)
	for _, item := range activeTasks {
		if pid := strings.TrimSpace(item.ParentTaskID); pid != "" && pid != item.ID {
			childrenByParent[pid] = append(childrenByParent[pid], item)
		}
	}
	descendantActivity := func(parentID string) (waitingUser bool, hasActive bool, latestProgress time.Time) {
		queue := childrenByParent[parentID]
		if len(queue) == 0 {
			return false, false, time.Time{}
		}
		visited := map[string]bool{parentID: true}
		for len(queue) > 0 {
			child := queue[0]
			queue = queue[1:]
			if visited[child.ID] {
				continue
			}
			visited[child.ID] = true
			if grand := childrenByParent[child.ID]; len(grand) > 0 {
				queue = append(queue, grand...)
			}
			childRun := h.lookupTaskRun(child.ID)
			if isTaskWaitingUserStatus(child.Status) {
				waitingUser = true
				continue
			}
			var childLast time.Time
			if childRun != nil {
				if childRun.isCancelled() || childRun.isFinishing() {
					continue
				}
				csnap := childRun.stallCheckSnapshot()
				if !csnap.waitingUserSince.IsZero() || csnap.phase == taskPhaseWaitingUser {
					waitingUser = true
					continue
				}
				if csnap.reconnecting || csnap.phase == taskPhaseReconnecting {
					hasActive = true
					if now.After(latestProgress) {
						latestProgress = now
					}
					continue
				}
				childLast = csnap.lastProgressAt
			}
			if child.Status != state.TaskStatusRunning && child.Status != state.TaskStatusQueued {
				continue
			}
			if childLast.IsZero() {
				if ts, ok := parseTimestamp(child.LastProgressAt); ok {
					childLast = ts
				} else if ts, ok := parseTimestamp(child.StartedAt); ok {
					childLast = ts
				} else if ts, ok := parseTimestamp(child.CreatedAt); ok {
					childLast = ts
				}
			}
			hasActive = true
			if childLast.After(latestProgress) {
				latestProgress = childLast
			}
		}
		return waitingUser, hasActive, latestProgress
	}
	for _, tk := range activeTasks {
		if h.isClosed() || h.IsDraining() {
			return
		}
		if h.isTaskHostedRemotely(tk) {
			// Non-owner cluster nodes never run local stall checks, self-check
			// wakes, stall cards, or stop-loss on synced remote tasks.
			continue
		}
		run := h.lookupTaskRun(tk.ID)
		if run == nil && h.maybeSettleFencedOrphanTask(tk, now) {
			continue
		}
		if tk.Status != state.TaskStatusRunning || len(tk.WaitingOnDeps) > 0 {
			continue
		}
		var (
			snap             taskStallSnapshot
			lastActivity     time.Time
			snoozedUntil     time.Time
			hardStopDeadline time.Time
			checkWakeAt      time.Time
			curAction        string
			activeTool       string
			phase            = taskPhaseThinking
			stage            taskStallStage
			episodeSeq       uint64
			cardID           = strings.TrimSpace(tk.StallAlertCardID)
		)
		if run != nil {
			if run.isCancelled() || run.isFinishing() {
				continue
			}
			snap = run.stallCheckSnapshot()
			if !snap.waitingUserSince.IsZero() || snap.phase == taskPhaseWaitingUser {
				// Waiting for user approval/question/secret/takeover pauses stall & stop-loss timers.
				continue
			}
			if snap.reconnecting || snap.phase == taskPhaseReconnecting {
				// Remote stream reattach has its own bounded timeout window;
				// do not emit misleading stall alerts or stop-loss while actively reconnecting.
				continue
			}
			lastActivity = snap.lastProgressAt
			snoozedUntil = snap.snoozedUntil
			hardStopDeadline = snap.hardStopDeadline
			checkWakeAt = snap.stallCheckWakeAt
			phase = snap.phase
			if phase == "" {
				if snap.openToolCount > 0 {
					phase = taskPhaseRunningTool
				} else {
					phase = taskPhaseThinking
				}
			}
			activeTool = snap.activeTool
			curAction = snap.currentAction
			if curAction == "" && activeTool != "" {
				curAction = activeTool
			}
			stage = snap.stallStage
			episodeSeq = snap.stallEpisodeSeq
			if cardID == "" {
				cardID = strings.TrimSpace(snap.stallAlertCardID)
			}
		} else if strings.TrimSpace(tk.StalledAt) != "" {
			if cardID != "" {
				stage = taskStallStageUserCard
			} else {
				stage = taskStallStageCoordinatorCheck
				if ts, ok := parseTimestamp(tk.StalledAt); ok {
					checkWakeAt = ts
				}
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
		if curAction == "" {
			curAction = strings.TrimSpace(tk.CurrentAction)
		}
		if strings.EqualFold(curAction, "waiting_deps") {
			// Tasks queued on dependsOn must never be treated as stalled.
			continue
		}

		// Active Pebble child tasks (ParentTaskID): inherit user-wait pause and fresher child progress.
		childWaitingUser, hasActiveChild, childLastActivity := descendantActivity(tk.ID)
		if childWaitingUser {
			continue
		}
		if hasActiveChild && !childLastActivity.IsZero() && childLastActivity.After(lastActivity) {
			lastActivity = childLastActivity
		}

		// Apply unified fixed 15m check interval across all phases (no 10m first
		// check, no stepped backoff) while preserving phase diagnostics & Stage 3 ceilings.
		effStallThreshold, effHardStopThreshold, phase := h.effectiveThresholdsForTask(snap, curAction, lastActivity, hasActiveChild, phase)

		snoozedUntil, hardStopDeadline = effectiveTaskStallDeadlines(tk, snap, lastActivity, effStallThreshold)

		silent := now.Sub(lastActivity)
		if silent < 0 {
			silent = 0
		}
		hardStopAt := lastActivity.Add(effHardStopThreshold)
		if !hardStopDeadline.IsZero() && hardStopDeadline.After(hardStopAt) {
			hardStopAt = hardStopDeadline
		}

		// Stage 3: Long-silence stop-loss ceiling (extended by KeepWaiting).
		if !now.Before(hardStopAt) {
			h.autoStopStalledTask(tk, run, now, silent, curAction)
			continue
		}

		// Stage 1 & 1B: Grace period is strictly honored across host switches,
		// restarts, and concurrent ticks — never re-check or escalate while valid.
		if !snoozedUntil.IsZero() && now.Before(snoozedUntil) {
			h.RecordWatchdogCrossHostGrace()
			continue
		}
		if stage == taskStallStageNone && strings.TrimSpace(tk.StalledAt) == "" {
			if silent >= effStallThreshold {
				h.RecordWatchdogStallCheck()
				hostCong := h.computeSameHostCongestion(activeTasks, tk, now, descendantActivity)
				h.beginTaskStallCoordinatorCheck(tk, run, now, silent, effStallThreshold, hardStopAt, phase, activeTool, curAction, hostCong)
			}
			continue
		}
		if stage == taskStallStageCoordinatorCheck && cardID == "" && strings.TrimSpace(tk.StallAlertCardID) == "" {
			if silent < effStallThreshold {
				// Active child task resumed progress while waiting on Coordinator check.
				continue
			}
			if !checkWakeAt.IsZero() && now.Sub(checkWakeAt) >= escalateGrace {
				h.RecordWatchdogEscalation()
				h.escalateTaskStallToUserCard(tk.ID, episodeSeq, now, "")
			}
		}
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

func (h *Hub) buildTaskStallRecentEventsSummary(taskID string, run *activeTaskRun) string {
	var parts []string
	if h != nil && h.store != nil {
		if evs, err := h.store.ListBotTaskEventsFiltered(taskID, 0, 20, true); err == nil && len(evs) > 0 {
			start := 0
			if len(evs) > 6 {
				start = len(evs) - 6
			}
			var lines []string
			for _, ev := range evs[start:] {
				desc := ev.EventType
				if m, ok := ev.Payload.(map[string]any); ok {
					switch ev.EventType {
					case state.TaskEventToolUse:
						if tool, _ := m["tool"].(string); strings.TrimSpace(tool) != "" {
							desc = "tool:" + strings.TrimSpace(tool)
						}
					case state.TaskEventStatus:
						if st, _ := m["status"].(string); strings.TrimSpace(st) != "" {
							desc = "status:" + strings.TrimSpace(st)
						}
					case state.TaskEventNotice:
						if msg, _ := m["message"].(string); strings.TrimSpace(msg) != "" {
							desc = "notice:" + firstLineSummary(msg, 100)
						}
					case state.TaskEventError:
						if msg, _ := m["error"].(string); strings.TrimSpace(msg) != "" {
							desc = "error:" + firstLineSummary(msg, 100)
						}
					}
				}
				lines = append(lines, fmt.Sprintf("#%d %s", ev.Seq, desc))
			}
			if len(lines) > 0 {
				parts = append(parts, "Recent events: "+strings.Join(lines, " -> "))
			}
		}
	}
	if run != nil {
		liveText, liveTools := run.liveSnapshot()
		if len(liveTools) > 0 {
			shown := liveTools
			if len(shown) > 6 {
				shown = shown[len(shown)-6:]
			}
			if compact := formatCompactToolSummary(shown); compact != "" {
				parts = append(parts, "Tools: "+compact)
			}
		}
		if excerpt := firstLineSummary(liveText, 180); excerpt != "" {
			parts = append(parts, "Last output: "+excerpt)
		}
	}
	return truncateRunesSummary(strings.Join(parts, " | "), 600)
}

func isPathLikeToken(tok string) bool {
	if tok == "" {
		return false
	}
	cleaned := strings.Trim(tok, "\"'`(),;:")
	if cleaned == "" {
		return false
	}
	if strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "~/") || strings.HasPrefix(cleaned, "./") || strings.HasPrefix(cleaned, "../") {
		return true
	}
	if len(cleaned) >= 3 && cleaned[1] == ':' && (cleaned[2] == '\\' || cleaned[2] == '/') {
		return true
	}
	return strings.Contains(cleaned, "/") || strings.Contains(cleaned, "\\")
}

func baseCommandToken(tok string) string {
	cleaned := strings.Trim(tok, "\"'`")
	if idx := strings.LastIndexAny(cleaned, "/\\"); idx >= 0 && idx+1 < len(cleaned) {
		cleaned = cleaned[idx+1:]
	}
	return cleaned
}

func sanitizeUserFacingAction(raw string) string {
	s := strings.Join(strings.Fields(stripLeadingEventSeqAndPrefix(raw)), " ")
	if s == "" {
		return ""
	}
	// Humanize well-known internal harness / MCP tools cleanly.
	switch extractNormalizedToolIdentifier(s) {
	case "invoke_subagent", "run_subagent", "spawn_subagent", "invoke_agent", "spawn_agent", "wait_agent", "dispatch_agent", "subagent", "collab_agent_tool_call", "collabagenttoolcall":
		return "Sub-agent"
	case "run_workflow":
		return "Workflow"
	case "swarm":
		return "Swarm"
	case "update_steps":
		return "Update steps"
	case "read_file":
		return "Read file"
	case "edit_file":
		return "Edit file"
	case "write_file":
		return "Write file"
	case "run_command":
		return "Run command"
	case "search_web":
		return "Web search"
	case "task_spawn":
		return "Spawn sub-task"
	case "desktop_task":
		return "Desktop task"
	}
	// Strip leading "Run " / "Call " when followed by a single internal identifier (e.g. "Run read_file").
	low := strings.ToLower(s)
	for _, pfx := range []string{"run ", "call "} {
		if strings.HasPrefix(low, pfx) {
			rest := strings.TrimSpace(s[len(pfx):])
			if rest != "" {
				s = rest
				break
			}
		}
	}
	// Compact shell/CLI strings that contain paths or verbose flags (e.g. "git -C /home/acer/... status").
	tokens := strings.Fields(s)
	if len(tokens) > 1 || isPathLikeToken(tokens[0]) {
		cmd := baseCommandToken(tokens[0])
		if strings.EqualFold(cmd, "git") {
			subcmd := ""
			for i := 1; i < len(tokens); i++ {
				t := tokens[i]
				if t == "-C" || t == "--git-dir" || t == "--work-tree" || t == "-c" {
					i++
					continue
				}
				if strings.HasPrefix(t, "-") || isPathLikeToken(t) {
					continue
				}
				subcmd = t
				break
			}
			if subcmd != "" {
				return truncateRunesSummary("git "+subcmd, 48)
			}
			return "git"
		}
		var kept []string
		kept = append(kept, cmd)
		for _, t := range tokens[1:] {
			if len(kept) >= 2 {
				break
			}
			if strings.HasPrefix(t, "-") || isPathLikeToken(t) || strings.Contains(t, "=") {
				continue
			}
			kept = append(kept, strings.Trim(t, "\"'`"))
		}
		return truncateRunesSummary(strings.Join(kept, " "), 48)
	}
	return truncateRunesSummary(s, 48)
}

func sanitizeCoordinatorDiagnosisForCard(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// If the diagnosis accidentally echoed raw "#12345 tool:... -> #12346 ..." logs,
	// strip the raw event chain rather than leaking internal seq IDs/paths.
	if strings.Contains(s, "tool:") && strings.Contains(s, "->") {
		if idx := strings.Index(s, "Recent events:"); idx >= 0 {
			s = strings.TrimSpace(strings.TrimRight(s[:idx], " ·|:-"))
		}
	}
	// Redact long absolute filesystem paths that look like internal workspace paths.
	tokens := strings.Fields(s)
	changed := false
	for i, tok := range tokens {
		trimmed := strings.Trim(tok, "\"'`(),;:")
		if (strings.HasPrefix(trimmed, "/home/") || strings.HasPrefix(trimmed, "/Users/") || strings.HasPrefix(trimmed, "/var/") || strings.HasPrefix(trimmed, "/tmp/") || strings.HasPrefix(trimmed, "/private/")) && strings.Count(trimmed, "/") >= 3 {
			base := baseCommandToken(trimmed)
			if base != "" {
				tokens[i] = strings.Replace(tok, trimmed, base, 1)
			} else {
				tokens[i] = "..."
			}
			changed = true
		}
	}
	if changed {
		s = strings.Join(tokens, " ")
	}
	return truncateRunesSummary(strings.TrimSpace(s), 180)
}

func (h *Hub) buildTaskStallUserProgressSummary(taskID string, run *activeTaskRun, phase, activeTool, curAction string) string {
	var parts []string
	primaryAction := sanitizeUserFacingAction(firstNonEmptyTrimmed(activeTool, curAction))
	switch phase {
	case taskPhaseWaitingSubagent:
		parts = append(parts, "Waiting for sub-agent")
	case taskPhaseRunningTool:
		if primaryAction == "Sub-agent" {
			parts = append(parts, "Waiting for sub-agent")
		} else if primaryAction != "" {
			parts = append(parts, "Running "+primaryAction)
		} else {
			parts = append(parts, "Running tool")
		}
	case taskPhaseReconnecting:
		parts = append(parts, "Reconnecting")
	default:
		if primaryAction == "Sub-agent" {
			parts = append(parts, "Waiting for sub-agent")
		} else {
			parts = append(parts, "Working")
		}
	}

	var recentActions []string
	seenActions := make(map[string]struct{})
	addAction := func(raw string) {
		clean := sanitizeUserFacingAction(raw)
		if clean == "" {
			return
		}
		key := strings.ToLower(clean)
		if _, dup := seenActions[key]; dup {
			return
		}
		seenActions[key] = struct{}{}
		recentActions = append(recentActions, clean)
	}
	if h != nil && h.store != nil {
		if evs, err := h.store.ListBotTaskEventsFiltered(taskID, 0, 20, true); err == nil && len(evs) > 0 {
			for i := len(evs) - 1; i >= 0 && len(recentActions) < 3; i-- {
				ev := evs[i]
				if ev.EventType != state.TaskEventToolUse {
					continue
				}
				if m, ok := ev.Payload.(map[string]any); ok {
					if tool, _ := m["tool"].(string); strings.TrimSpace(tool) != "" {
						addAction(tool)
					}
				}
			}
			// Reverse to chronological order.
			for i, j := 0, len(recentActions)-1; i < j; i, j = i+1, j-1 {
				recentActions[i], recentActions[j] = recentActions[j], recentActions[i]
			}
		}
	}
	if len(recentActions) == 0 && run != nil {
		_, liveTools := run.liveSnapshot()
		for i := len(liveTools) - 1; i >= 0 && len(recentActions) < 3; i-- {
			addAction(liveTools[i])
		}
		for i, j := 0, len(recentActions)-1; i < j; i, j = i+1, j-1 {
			recentActions[i], recentActions[j] = recentActions[j], recentActions[i]
		}
	}
	if len(recentActions) > 0 {
		// Avoid repeating a single action that is already stated verbatim in the phase phrase.
		if !(len(recentActions) == 1 && (strings.EqualFold(recentActions[0], primaryAction) || (recentActions[0] == "Sub-agent" && phase == taskPhaseWaitingSubagent))) {
			parts = append(parts, "Recent: "+strings.Join(recentActions, ", "))
		}
	}
	if run != nil {
		liveText, _ := run.liveSnapshot()
		if excerpt := firstLineSummary(liveText, 90); excerpt != "" {
			parts = append(parts, excerpt)
		}
	}
	return truncateRunesSummary(strings.Join(parts, " · "), 180)
}

type hostCongestionSummary struct {
	HostKey          string
	HostDisplay      string
	StalledCount     int
	QueuedCount      int
	OtherRunning     int
	WaitingUserCount int
}

func (s hostCongestionSummary) StalledOrQueued() int {
	return s.StalledCount + s.QueuedCount
}

func (s hostCongestionSummary) FormatDetail() string {
	host := firstNonEmptyTrimmed(s.HostDisplay, firstNonEmptyTrimmed(s.HostKey, "local"))
	total := s.StalledOrQueued()
	var parts []string
	if s.StalledCount > 0 {
		parts = append(parts, fmt.Sprintf("%d stalled", s.StalledCount))
	}
	if s.QueuedCount > 0 {
		parts = append(parts, fmt.Sprintf("%d queued", s.QueuedCount))
	}
	var extra []string
	if s.OtherRunning > 0 {
		extra = append(extra, fmt.Sprintf("%d other running", s.OtherRunning))
	}
	if s.WaitingUserCount > 0 {
		extra = append(extra, fmt.Sprintf("%d waiting_user", s.WaitingUserCount))
	}
	base := fmt.Sprintf("%d other task(s) stalled/queued on host %s", total, host)
	if len(parts) > 0 && len(extra) > 0 {
		return fmt.Sprintf("%s (%s; %s)", base, strings.Join(parts, ", "), strings.Join(extra, ", "))
	}
	if len(parts) > 0 {
		return fmt.Sprintf("%s (%s)", base, strings.Join(parts, ", "))
	}
	if len(extra) > 0 {
		return fmt.Sprintf("%s (%s)", base, strings.Join(extra, ", "))
	}
	return base
}

func (h *Hub) canonicalHostKeyForDevice(deviceID string) string {
	dev := strings.TrimSpace(deviceID)
	if dev == "" || strings.EqualFold(dev, "local") || (h != nil && h.isLocalNodeTarget(dev)) {
		return "local"
	}
	return strings.ToLower(dev)
}

func (h *Hub) canonicalTaskHostKey(tk state.BotTask) string {
	if h != nil && strings.TrimSpace(tk.ID) != "" {
		if rec, ok := h.getTaskPlacementRecord(tk.ID); ok && rec.Decision.Mode != "" {
			if rec.Decision.BrainIsLocal {
				return "local"
			}
			if brain := strings.TrimSpace(rec.Decision.BrainPeerID); brain != "" {
				return h.canonicalHostKeyForDevice(brain)
			}
		}
	}
	if tk.Placement != nil && strings.TrimSpace(tk.Placement.AgentHostID) != "" {
		return h.canonicalHostKeyForDevice(tk.Placement.AgentHostID)
	}
	dev := strings.TrimSpace(tk.DeviceID)
	if (dev == "" || strings.EqualFold(dev, "local")) && strings.TrimSpace(tk.OriginHost) != "" && !h.isSelfOriginHost(tk.OriginHost) {
		return h.canonicalHostKeyForDevice(tk.OriginHost)
	}
	return h.canonicalHostKeyForDevice(dev)
}

func (h *Hub) resolveTaskHostDisplayName(tk state.BotTask) string {
	if h != nil && strings.TrimSpace(tk.ID) != "" {
		if rec, ok := h.getTaskPlacementRecord(tk.ID); ok && rec.Decision.Mode != "" {
			if rec.Decision.BrainIsLocal {
				return firstNonEmptyTrimmed(h.resolveDeviceDisplayName("local"), "local")
			}
			if name := strings.TrimSpace(rec.Decision.BrainPeerName); name != "" {
				return name
			}
			if brain := strings.TrimSpace(rec.Decision.BrainPeerID); brain != "" {
				return firstNonEmptyTrimmed(h.resolveDeviceDisplayName(brain), brain)
			}
		}
	}
	if tk.Placement != nil {
		if name := strings.TrimSpace(tk.Placement.AgentHostName); name != "" {
			return name
		}
		if aid := strings.TrimSpace(tk.Placement.AgentHostID); aid != "" {
			return firstNonEmptyTrimmed(h.resolveDeviceDisplayName(aid), aid)
		}
	}
	dev := strings.TrimSpace(tk.DeviceID)
	if (dev == "" || strings.EqualFold(dev, "local")) && strings.TrimSpace(tk.OriginHost) != "" && !h.isSelfOriginHost(tk.OriginHost) {
		return firstNonEmptyTrimmed(h.resolveDeviceDisplayName(tk.OriginHost), tk.OriginHost)
	}
	return firstNonEmptyTrimmed(h.resolveDeviceDisplayName(dev), "local")
}

func (h *Hub) computeSameHostCongestion(activeTasks []state.BotTask, target state.BotTask, now time.Time, descendantActivity func(string) (bool, bool, time.Time)) hostCongestionSummary {
	targetKey := h.canonicalTaskHostKey(target)
	summary := hostCongestionSummary{
		HostKey:     targetKey,
		HostDisplay: h.resolveTaskHostDisplayName(target),
	}
	for _, other := range activeTasks {
		if other.ID == target.ID {
			continue
		}
		if h.canonicalTaskHostKey(other) != targetKey {
			continue
		}
		switch other.Status {
		case state.TaskStatusQueued:
			summary.QueuedCount++
		case state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover:
			summary.WaitingUserCount++
		case state.TaskStatusRunning:
			otherRun := h.lookupTaskRun(other.ID)
			var otherSnap taskStallSnapshot
			if otherRun != nil {
				if otherRun.isCancelled() || otherRun.isFinishing() {
					continue
				}
				otherSnap = otherRun.stallCheckSnapshot()
				if !otherSnap.waitingUserSince.IsZero() || otherSnap.phase == taskPhaseWaitingUser {
					summary.WaitingUserCount++
					continue
				}
				if otherSnap.reconnecting || otherSnap.phase == taskPhaseReconnecting {
					summary.OtherRunning++
					continue
				}
			}
			isStalled := strings.TrimSpace(other.StalledAt) != "" ||
				(otherRun != nil && (!otherSnap.stalledAt.IsZero() || otherSnap.stallStage != taskStallStageNone))
			if !isStalled && len(other.WaitingOnDeps) == 0 && !strings.EqualFold(strings.TrimSpace(other.CurrentAction), "waiting_deps") {
				otherLast := otherSnap.lastProgressAt
				if otherLast.IsZero() {
					if ts, ok := parseTimestamp(other.LastProgressAt); ok {
						otherLast = ts
					} else if ts, ok := parseTimestamp(other.StartedAt); ok {
						otherLast = ts
					} else if ts, ok := parseTimestamp(other.CreatedAt); ok {
						otherLast = ts
					}
				}
				var hasActiveChild bool
				if descendantActivity != nil {
					childWait, hasChild, childLast := descendantActivity(other.ID)
					if childWait {
						summary.WaitingUserCount++
						continue
					}
					hasActiveChild = hasChild
					if hasChild && !childLast.IsZero() && childLast.After(otherLast) {
						otherLast = childLast
					}
				}
				if !otherLast.IsZero() {
					otherAction := firstNonEmptyTrimmed(otherSnap.currentAction, firstNonEmptyTrimmed(otherSnap.activeTool, other.CurrentAction))
					otherThresh, _, _ := h.effectiveThresholdsForTask(otherSnap, otherAction, otherLast, hasActiveChild, otherSnap.phase)
					otherSnooze, _ := effectiveTaskStallDeadlines(other, otherSnap, otherLast, otherThresh)
					if now.Sub(otherLast) >= otherThresh && (otherSnooze.IsZero() || !now.Before(otherSnooze)) {
						isStalled = true
					}
				}
			}
			if isStalled {
				summary.StalledCount++
			} else {
				summary.OtherRunning++
			}
		}
	}
	return summary
}

func (h *Hub) computeHostCongestionForDevice(now time.Time, deviceID, excludeTaskID string) hostCongestionSummary {
	hostKey := h.canonicalHostKeyForDevice(deviceID)
	summary := hostCongestionSummary{
		HostKey:     hostKey,
		HostDisplay: firstNonEmptyTrimmed(h.resolveDeviceDisplayName(deviceID), "local"),
	}
	if h == nil || h.store == nil {
		return summary
	}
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
		return summary
	}
	return h.computeSameHostCongestion(activeTasks, state.BotTask{ID: excludeTaskID, DeviceID: deviceID}, now.UTC(), nil)
}

func resolveTaskCumulativeDurations(tk state.BotTask, snap taskStallSnapshot, now time.Time, silent time.Duration) (actionElapsed, taskElapsed time.Duration) {
	if silent < 0 {
		silent = 0
	}
	var taskStart time.Time
	if ts, ok := parseTimestamp(tk.StartedAt); ok {
		taskStart = ts
	} else if ts, ok := parseTimestamp(tk.CreatedAt); ok {
		taskStart = ts
	} else if !snap.lastProgressAt.IsZero() {
		taskStart = snap.lastProgressAt
	}
	if !taskStart.IsZero() {
		taskElapsed = now.Sub(taskStart)
		if taskElapsed < 0 {
			taskElapsed = 0
		}
	}
	actionStart := snap.actionStartedAt
	if actionStart.IsZero() && tk.StallMeta != nil {
		if ts, ok := parseTimestamp(tk.StallMeta.ActionStartedAt); ok {
			actionStart = ts
		}
	}
	if actionStart.IsZero() {
		if !snap.lastProgressAt.IsZero() {
			actionStart = snap.lastProgressAt
		} else if ts, ok := parseTimestamp(tk.LastProgressAt); ok {
			actionStart = ts
		} else {
			actionStart = taskStart
		}
	}
	if !actionStart.IsZero() {
		actionElapsed = now.Sub(actionStart)
		if actionElapsed < 0 {
			actionElapsed = 0
		}
	}
	if silent > actionElapsed {
		actionElapsed = silent
	}
	if actionElapsed > taskElapsed {
		taskElapsed = actionElapsed
	}
	return actionElapsed, taskElapsed
}

type taskStallPromptContext struct {
	TriggerCount          int
	ConsecutiveCheckCount int
	KeepWaitingCount      int
	KeepWaitingHistory    []state.TaskKeepWaitingRecord
	Phase                 string
	ActiveTool            string
	CurrentAction         string
	LastProgressAt        string
	Silent                time.Duration
	CommandElapsed        time.Duration
	TaskElapsed           time.Duration
	EffStallThreshold     time.Duration
	RemainingToHardStop   time.Duration
	HostCongestion        hostCongestionSummary
	RecentSummary         string
}

func (h *Hub) buildTaskStallSelfCheckPrompt(tk state.BotTask, pctx taskStallPromptContext) string {
	label := firstNonEmptyTrimmed(tk.Title, tk.ID)
	device := firstNonEmptyTrimmed(pctx.HostCongestion.HostDisplay, h.resolveTaskHostDisplayName(tk))
	triggerNum := pctx.TriggerCount
	if triggerNum < 1 {
		triggerNum = 1
	}
	consecNum := pctx.ConsecutiveCheckCount
	if consecNum < 1 {
		consecNum = 1
	}
	cmdName := firstNonEmptyTrimmed(pctx.ActiveTool, firstNonEmptyTrimmed(pctx.CurrentAction, pctx.Phase))
	var b strings.Builder
	fmt.Fprintf(&b, "[Task Stall Self-Check: %s (id=%s, kind=%s)]\n", label, tk.ID, tk.Kind)
	fmt.Fprintf(&b, "Trigger: #%d (consecutive no-progress check #%d; previously allowed %d time(s) via keep-waiting)\n", triggerNum, consecNum, pctx.KeepWaitingCount)
	if tk.RippleID != "" {
		fmt.Fprintf(&b, "Ripple: %s (member=@%s)\n", tk.RippleID, firstNonEmptyTrimmed(tk.Alias, tk.ID))
	}
	fmt.Fprintf(&b, "Device: %s\n", firstNonEmptyTrimmed(device, "local"))
	fmt.Fprintf(&b, "Phase: %s", firstNonEmptyTrimmed(pctx.Phase, taskPhaseThinking))
	if pctx.ActiveTool != "" {
		fmt.Fprintf(&b, " (activeTool=%s)", pctx.ActiveTool)
	}
	b.WriteByte('\n')
	if cmdName != "" {
		fmt.Fprintf(&b, "Current command/action: %s (command elapsed %s, silent %s; task elapsed %s)\n",
			cmdName,
			formatCompactSilentDuration(pctx.CommandElapsed),
			formatCompactSilentDuration(pctx.Silent),
			formatCompactSilentDuration(pctx.TaskElapsed),
		)
	} else {
		fmt.Fprintf(&b, "Elapsed: command %s, silent %s; task elapsed %s\n",
			formatCompactSilentDuration(pctx.CommandElapsed),
			formatCompactSilentDuration(pctx.Silent),
			formatCompactSilentDuration(pctx.TaskElapsed),
		)
	}
	fmt.Fprintf(&b, "Last progress at: %s (silent for %s)\n", firstNonEmptyTrimmed(pctx.LastProgressAt, "unknown"), formatCompactSilentDuration(pctx.Silent))
	if pctx.RemainingToHardStop > 0 {
		fmt.Fprintf(&b, "Auto stop-loss in: %s (unless progress resumes or extended)\n", formatCompactSilentDuration(pctx.RemainingToHardStop))
	}
	fmt.Fprintf(&b, "Same-host congestion: %s\n", pctx.HostCongestion.FormatDetail())
	if consecNum >= 2 || pctx.KeepWaitingCount >= 2 || pctx.HostCongestion.StalledOrQueued() > 0 {
		var warnings []string
		if consecNum >= 2 {
			warnings = append(warnings, fmt.Sprintf("consecutive no-progress check #%d with no substantive new progress since %s", consecNum, firstNonEmptyTrimmed(pctx.LastProgressAt, "unknown")))
		}
		if pctx.KeepWaitingCount >= 2 {
			warnings = append(warnings, fmt.Sprintf("already allowed %d time(s) with no reset of elapsed time", pctx.KeepWaitingCount))
		}
		if pctx.HostCongestion.StalledOrQueued() > 0 {
			warnings = append(warnings, fmt.Sprintf("%d other task(s) stalled/queued on the same host (possible host-wide congestion)", pctx.HostCongestion.StalledOrQueued()))
		}
		fmt.Fprintf(&b, "Risk signal: %s\n", strings.Join(warnings, "; "))
	}
	if len(pctx.KeepWaitingHistory) > 0 {
		b.WriteString("Recent keep-waiting verification records:\n")
		startIdx := pctx.KeepWaitingCount - len(pctx.KeepWaitingHistory) + 1
		if startIdx < 1 {
			startIdx = 1
		}
		for i, rec := range pctx.KeepWaitingHistory {
			var metaParts []string
			if rec.Source != "" {
				metaParts = append(metaParts, rec.Source)
			}
			if rec.ExtendMinutes > 0 {
				metaParts = append(metaParts, fmt.Sprintf("+%dm", rec.ExtendMinutes))
			}
			if rec.SilentSec > 0 {
				metaParts = append(metaParts, "silent "+formatCompactSilentDuration(time.Duration(rec.SilentSec)*time.Second))
			}
			if rec.CommandDurationSec > 0 {
				metaParts = append(metaParts, "cmd "+formatCompactSilentDuration(time.Duration(rec.CommandDurationSec)*time.Second))
			}
			note := firstNonEmptyTrimmed(rec.Reason, "(no note)")
			fmt.Fprintf(&b, "- #%d at %s (%s): %s\n", startIdx+i, firstNonEmptyTrimmed(rec.At, "unknown"), strings.Join(metaParts, ", "), note)
		}
	}
	if pctx.RecentSummary != "" {
		fmt.Fprintf(&b, "Summary: %s\n", pctx.RecentSummary)
	}
	effStallThreshold := pctx.EffStallThreshold
	if effStallThreshold <= 0 {
		effStallThreshold = h.effectiveTaskStallThreshold()
	}
	fmt.Fprintf(&b, "\n[Coordinator action — inspect BEFORE deciding (fixed %s check interval; no stepped backoff): this sub-task has produced no real progress for %s (consecutive check #%d).\n", formatCompactSilentDuration(effStallThreshold), formatCompactSilentDuration(pctx.Silent), consecNum)
	b.WriteString("- First inspect actual progress (`task_status`, `task_read`, logs/workspace, or host process checks via `node_exec`) before taking action.\n")
	if consecNum >= 2 {
		fmt.Fprintf(&b, "- ESCALATED PRESSURE (consecutive check #%d, %s without new progress): DO NOT blindly extend and keep waiting. Actively diagnose why it is stuck/slow and switch to a better approach — for example, do NOT keep a sub-task slot blocked synchronously watching external CI (`gh run watch` / polling); cancel or steer it to finish and schedule an async check (`wakeup_schedule`), diagnose slowness/deadlock, split the task, or stop-loss (`task_cancel`) and re-dispatch.\n", consecNum, formatCompactSilentDuration(pctx.Silent))
		fmt.Fprintf(&b, "- Call `task_keep_waiting` (`pebble task keep-waiting --id %s --reason \"<verified evidence and why optimization is impossible>\"`) ONLY if you confirmed a better approach is genuinely impossible and continuing to wait is strictly necessary (default extends fixed %s; do not lengthen intervals). Explain briefly to the user why waiting is unavoidable (or reply ONLY `NO_REPLY` if no user update is needed).\n", tk.ID, formatCompactSilentDuration(effStallThreshold))
	} else {
		fmt.Fprintf(&b, "- If you verify concrete progress on a normal long-running task (e.g. compiling, running tests, waiting on external CI): call `task_keep_waiting` (`pebble task keep-waiting --id %s --reason \"<verified evidence>\"`, optional `extendMinutes`, default fixed %s — `reason` is REQUIRED and blank/generic reasons are rejected) and reply with ONLY `NO_REPLY` to stay completely silent (do NOT post a \"verified still running, extended 15m\" chat bubble to the user).\n", tk.ID, formatCompactSilentDuration(effStallThreshold))
		b.WriteString("- Only post a visible update to the user if you actively intervene (steer/change approach/cancel/re-dispatch) or need user judgment.\n")
	}
	b.WriteString("- If same-host congestion shows other tasks on this host are also stalled/queued, treat it as possible host-wide congestion: stop/steer stuck tasks, pause dispatching new tasks to this host, and escalate to the user if needed.\n")
	b.WriteString("- If user judgment is needed (or you cannot unblock it), omit `task_keep_waiting` and reply with a brief 1-2 sentence diagnosis — Pebble will automatically present the interactive Keep Waiting / Stop / Re-dispatch card to the user with your diagnosis if the stall remains unresolved.]")
	return b.String()
}

func (h *Hub) beginTaskStallCoordinatorCheck(tk state.BotTask, run *activeTaskRun, now time.Time, silent, effStallThreshold time.Duration, hardStopAt time.Time, phase, activeTool, curAction string, hostCong hostCongestionSummary) {
	if h == nil || h.store == nil {
		return
	}
	latest, ok, err := h.store.GetBotTask(tk.ID)
	if err != nil || !ok || latest.Status != state.TaskStatusRunning || strings.TrimSpace(latest.StalledAt) != "" {
		return
	}
	if h.isTaskHostedRemotely(latest) {
		return
	}
	var preSnap taskStallSnapshot
	if run != nil {
		preSnap = run.stallCheckSnapshot()
	}
	var preLastAct time.Time
	if !preSnap.lastProgressAt.IsZero() {
		preLastAct = preSnap.lastProgressAt
	} else if ts, parsed := parseTimestamp(latest.LastProgressAt); parsed {
		preLastAct = ts
	} else if ts, parsed := parseTimestamp(latest.StartedAt); parsed {
		preLastAct = ts
	} else if ts, parsed := parseTimestamp(latest.CreatedAt); parsed {
		preLastAct = ts
	}
	if snoozedUntil, _ := effectiveTaskStallDeadlines(latest, preSnap, preLastAct, effStallThreshold); !snoozedUntil.IsZero() && now.Before(snoozedUntil) {
		return
	}
	var (
		episodeSeq       uint64
		triggerCount     int
		consecutiveCount int
		nextMeta         *state.TaskStallMeta
		snap             taskStallSnapshot
	)
	if run != nil {
		var transitioned bool
		episodeSeq, triggerCount, consecutiveCount, nextMeta, transitioned = run.beginStallCoordinatorCheck(now)
		if !transitioned {
			return
		}
		snap = run.stallCheckSnapshot()
	} else {
		nextMeta = state.CloneTaskStallMeta(latest.StallMeta)
		if nextMeta == nil {
			nextMeta = &state.TaskStallMeta{}
		}
		nextMeta.CheckCount++
		nextMeta.ConsecutiveCheckCount++
		triggerCount = nextMeta.CheckCount
		consecutiveCount = nextMeta.ConsecutiveCheckCount
	}
	nextMeta = mergeTaskStallMeta(latest.StallMeta, nextMeta)
	if nextMeta != nil {
		if nextMeta.CheckCount > triggerCount {
			triggerCount = nextMeta.CheckCount
		}
		if nextMeta.ConsecutiveCheckCount > consecutiveCount {
			consecutiveCount = nextMeta.ConsecutiveCheckCount
		}
	}
	if consecutiveCount < 1 {
		consecutiveCount = 1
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
		lastProgStr = firstNonEmptyTrimmed(latest.StartedAt, latest.CreatedAt)
	}
	cmdElapsed, taskElapsed := resolveTaskCumulativeDurations(latest, snap, now, silent)
	_ = h.store.UpdateBotTaskProgress(latest.ID, lastProgStr, curAction, stalledAtStr, "")
	if nextMeta != nil {
		_ = h.store.UpdateBotTaskStallMeta(latest.ID, nextMeta)
	}
	keepWaitingCount := 0
	var history []state.TaskKeepWaitingRecord
	if nextMeta != nil {
		keepWaitingCount = nextMeta.KeepWaitingCount
		history = nextMeta.KeepWaitingHistory
	}
	_, _ = h.store.AppendBotTaskEvent(latest.ID, latest.BotID, state.TaskEventStatus, map[string]any{
		"status":                 latest.Status,
		"stalled":                true,
		"stage":                  "coordinator_check",
		"phase":                  firstNonEmptyTrimmed(phase, taskPhaseThinking),
		"silentSec":              int(silent.Seconds()),
		"commandDurationSec":     int(cmdElapsed.Seconds()),
		"taskDurationSec":        int(taskElapsed.Seconds()),
		"triggerCount":           triggerCount,
		"consecutiveCheckCount":  consecutiveCount,
		"keepWaitingCount":       keepWaitingCount,
		"hostKey":                hostCong.HostKey,
		"hostStalledQueuedCount": hostCong.StalledOrQueued(),
		"hostStalledCount":       hostCong.StalledCount,
		"hostQueuedCount":        hostCong.QueuedCount,
	})
	if updated, uok, _ := h.store.GetBotTask(latest.ID); uok {
		h.hydrateTaskLiveState(&updated)
		h.broadcast(Event{Type: "task_updated", BotID: updated.BotID, Payload: updated})
		if updated.RippleID != "" {
			h.broadcastRippleUpdated(updated.RippleID)
		}
	}
	if !h.hasBot(latest.BotID) {
		return
	}
	recentSummary := h.buildTaskStallRecentEventsSummary(latest.ID, run)
	prompt := h.buildTaskStallSelfCheckPrompt(latest, taskStallPromptContext{
		TriggerCount:          triggerCount,
		ConsecutiveCheckCount: consecutiveCount,
		KeepWaitingCount:      keepWaitingCount,
		KeepWaitingHistory:    history,
		Phase:                 phase,
		ActiveTool:            activeTool,
		CurrentAction:         curAction,
		LastProgressAt:        lastProgStr,
		Silent:                silent,
		CommandElapsed:        cmdElapsed,
		TaskElapsed:           taskElapsed,
		EffStallThreshold:     effStallThreshold,
		RemainingToHardStop:   hardStopAt.Sub(now),
		HostCongestion:        hostCong,
		RecentSummary:         recentSummary,
	})
	taskID := latest.ID
	botID := latest.BotID
	stageRef := TaskStageRef(latest)
	wakeFn := func() {
		if h.isClosed() || h.IsDraining() {
			return
		}
		// Re-verify before waking Coordinator: if a concurrent keep-waiting,
		// synced grace update, or fresh progress resolved this episode while
		// queued, skip the redundant wake cleanly.
		if curTk, curOK, curErr := h.store.GetBotTask(taskID); curErr == nil && curOK {
			if curTk.Status != state.TaskStatusRunning || strings.TrimSpace(curTk.StalledAt) == "" || h.isTaskHostedRemotely(curTk) {
				return
			}
			curRun := h.lookupTaskRun(taskID)
			var curSnap taskStallSnapshot
			if curRun != nil {
				curSnap = curRun.stallCheckSnapshot()
				if curSnap.stallEpisodeSeq != episodeSeq || curSnap.stallStage != taskStallStageCoordinatorCheck {
					return
				}
			}
			curLastAct := curSnap.lastProgressAt
			if curLastAct.IsZero() {
				if ts, parsed := parseTimestamp(curTk.LastProgressAt); parsed {
					curLastAct = ts
				} else if ts, parsed := parseTimestamp(curTk.StartedAt); parsed {
					curLastAct = ts
				}
			}
			if snoozedUntil, _ := effectiveTaskStallDeadlines(curTk, curSnap, curLastAct, effStallThreshold); !snoozedUntil.IsZero() && h.now().UTC().Before(snoozedUntil) {
				if curRun != nil {
					curRun.clearStaleStallWhileSnoozed(h.now().UTC())
				}
				lp := firstNonEmptyTrimmed(curTk.LastProgressAt, firstNonEmptyTrimmed(curTk.StartedAt, curTk.CreatedAt))
				_ = h.store.UpdateBotTaskProgress(curTk.ID, lp, strings.TrimSpace(curTk.CurrentAction), "", "")
				return
			}
		}
		ctx := h.taskBaseCtx
		if ctx == nil {
			ctx = context.Background()
		}
		res, sendErr := h.Send(ctx, botID, prompt, SendOptions{
			Source: "task:stall:" + taskID,
			Stage:  stageRef,
		})
		if h.isClosed() || h.IsDraining() {
			return
		}
		var diagnosis string
		if sendErr == nil && res != nil {
			if txt := strings.TrimSpace(res.Text); txt != "" && !IsNoReplyMarker(txt) {
				diagnosis = firstLineSummary(txt, 240)
			}
		}
		h.escalateTaskStallToUserCard(taskID, episodeSeq, h.now().UTC(), diagnosis)
	}
	if !h.GoBackground(wakeFn) {
		h.escalateTaskStallToUserCard(taskID, episodeSeq, now, "")
	}
}

func (h *Hub) escalateTaskStallToUserCard(taskID string, expectedEpisode uint64, now time.Time, diagnosis string) {
	if h == nil || h.store == nil || h.isClosed() || h.IsDraining() {
		return
	}
	if !h.claimStallEscalateInFlight(taskID) {
		return
	}
	defer h.releaseStallEscalateInFlight(taskID)
	latest, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || latest.Status != state.TaskStatusRunning || strings.TrimSpace(latest.StalledAt) == "" || strings.TrimSpace(latest.StallAlertCardID) != "" {
		return
	}
	if h.isTaskHostedRemotely(latest) {
		return
	}
	h.RecordWatchdogUserCard()
	run := h.lookupTaskRun(taskID)
	// Deduplicate: never create a second pending stall card for the same task
	// in the same silent window. If one already exists in the store, re-attach
	// it (and dismiss any stray duplicates) instead of creating another.
	if existingPending := h.findPendingTaskStallCards(latest.BotID, latest.ID); len(existingPending) > 0 && existingPending[0].Card != nil {
		keepMsg := existingPending[0]
		keepCardID := keepMsg.Card.ID
		for _, dup := range existingPending[1:] {
			if dup.Card != nil {
				h.resolveTaskSystemCard(dup.Card.ID, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Superseded", "Superseded by active stall alert card")
			}
		}
		if run != nil {
			if run.markStallEscalatedCard(now, expectedEpisode, keepCardID) {
				run.recordLastStallAlert(buildTaskStallAlertView(keepMsg))
			}
		}
		lastProgStr := firstNonEmptyTrimmed(latest.LastProgressAt, firstNonEmptyTrimmed(latest.StartedAt, latest.CreatedAt))
		_ = h.store.UpdateBotTaskProgress(latest.ID, lastProgStr, strings.TrimSpace(latest.CurrentAction), strings.TrimSpace(latest.StalledAt), keepCardID)
		return
	}
	var (
		snap         taskStallSnapshot
		lastActivity time.Time
		curAction    string
		activeTool   string
		phase        = taskPhaseThinking
	)
	if run != nil {
		if run.isCancelled() || run.isFinishing() {
			return
		}
		snap = run.stallCheckSnapshot()
		if !snap.waitingUserSince.IsZero() || snap.phase == taskPhaseWaitingUser || snap.reconnecting || snap.phase == taskPhaseReconnecting {
			return
		}
		if snap.stallEpisodeSeq != expectedEpisode || snap.stallStage != taskStallStageCoordinatorCheck || snap.stallAlertCardID != "" {
			return
		}
		lastActivity = snap.lastProgressAt
		activeTool = snap.activeTool
		curAction = firstNonEmptyTrimmed(snap.currentAction, snap.activeTool)
		if snap.phase != "" {
			phase = snap.phase
		}
	}
	if lastActivity.IsZero() {
		if ts, ok := parseTimestamp(latest.LastProgressAt); ok {
			lastActivity = ts
		} else if ts, ok := parseTimestamp(latest.StartedAt); ok {
			lastActivity = ts
		} else if ts, ok := parseTimestamp(latest.CreatedAt); ok {
			lastActivity = ts
		}
	}
	silent := now.Sub(lastActivity)
	if silent < 0 {
		silent = 0
	}
	if curAction == "" {
		curAction = strings.TrimSpace(latest.CurrentAction)
	}
	effStallThreshold, _, phase := h.effectiveThresholdsForTask(snap, curAction, lastActivity, false, phase)
	// Never pop an orange "May be stalled" user card while a valid keep-waiting
	// grace deadline is active (even if the Coordinator recognized the active
	// grace window and intentionally did not call task_keep_waiting a second time).
	if snoozedUntil, _ := effectiveTaskStallDeadlines(latest, snap, lastActivity, effStallThreshold); !snoozedUntil.IsZero() && now.Before(snoozedUntil) {
		if run != nil {
			run.clearStaleStallWhileSnoozed(now)
		}
		lastProgStr := firstNonEmptyTrimmed(latest.LastProgressAt, firstNonEmptyTrimmed(latest.StartedAt, latest.CreatedAt))
		_ = h.store.UpdateBotTaskProgress(latest.ID, lastProgStr, curAction, "", "")
		if updated, uok, _ := h.store.GetBotTask(latest.ID); uok {
			h.hydrateTaskLiveState(&updated)
			h.broadcast(Event{Type: "task_updated", BotID: updated.BotID, Payload: updated})
			if updated.RippleID != "" {
				h.broadcastRippleUpdated(updated.RippleID)
			}
		}
		return
	}
	diag := sanitizeCoordinatorDiagnosisForCard(diagnosis)
	if diag == "" {
		diag = h.buildTaskStallUserProgressSummary(latest.ID, run, phase, activeTool, curAction)
	}
	taskDisplayTitle := truncateRunesSummary(firstNonEmptyTrimmed(latest.Title, firstNonEmptyTrimmed(state.CleanAutoTitle(latest.Prompt, 96), latest.ID)), 96)
	var cardID string
	var savedMsg state.ChatMessage
	if h.hasBot(latest.BotID) {
		fields := []state.ChatCardField{
			{Label: "Task", Value: taskDisplayTitle},
			{Label: "Silent", Value: formatCompactSilentDuration(silent)},
		}
		if displayAction := sanitizeUserFacingAction(curAction); displayAction != "" {
			fields = append(fields, state.ChatCardField{Label: "Last action", Value: displayAction})
		}
		if diag != "" {
			fields = append(fields, state.ChatCardField{Label: "Summary", Value: diag})
		}
		wakeFalse := false
		saved, cErr := h.CreateChatCard(latest.BotID, ChatCardCreateRequest{
			Kind:          "confirm",
			Code:          CardCodeTaskStalled,
			Badge:         "May be stalled",
			Title:         "Sub-bot has no new progress",
			Description:   fmt.Sprintf("No new progress for over %s. Choose whether to keep waiting, stop, or re-dispatch.", formatCompactSilentDuration(effStallThreshold)),
			Fields:        fields,
			TaskID:        latest.ID,
			TaskTitle:     taskDisplayTitle,
			WakeOnResolve: &wakeFalse,
			Actions: []state.ChatCardAction{
				{ID: "keep_waiting", Label: "Keep waiting", Style: "secondary", Kind: "task_keep_waiting", Payload: map[string]any{"taskId": latest.ID}},
				{ID: "stop", Label: "Stop", Style: "danger", Kind: "task_cancel", Payload: map[string]any{"taskId": latest.ID}},
				{ID: "redispatch", Label: "Re-dispatch", Style: "primary", Kind: "task_redispatch", Payload: map[string]any{"taskId": latest.ID}},
			},
		})
		if cErr == nil && saved.Card != nil {
			cardID = saved.Card.ID
			savedMsg = saved
		}
	}
	if cardID == "" {
		return
	}
	if run != nil {
		if !run.markStallEscalatedCard(now, expectedEpisode, cardID) {
			h.resolveTaskSystemCard(cardID, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Resumed", "Task state changed before card was attached")
			return
		}
		run.recordLastStallAlert(buildTaskStallAlertView(savedMsg))
	}
	stalledAtStr := strings.TrimSpace(latest.StalledAt)
	if stalledAtStr == "" {
		stalledAtStr = now.UTC().Format(state.FixedWidthUTCFormat)
	}
	lastProgStr := firstNonEmptyTrimmed(latest.LastProgressAt, firstNonEmptyTrimmed(latest.StartedAt, latest.CreatedAt))
	if run != nil {
		if lp, act, _, _ := run.progressSnapshot(); lp != "" {
			lastProgStr = lp
			if curAction == "" {
				curAction = act
			}
		}
	}
	_ = h.store.UpdateBotTaskProgress(latest.ID, lastProgStr, curAction, stalledAtStr, cardID)
	evPayload := map[string]any{
		"status":    latest.Status,
		"stalled":   true,
		"stage":     "user_card",
		"cardId":    cardID,
		"silentSec": int(silent.Seconds()),
	}
	if diag != "" {
		evPayload["diagnosis"] = diag
	}
	_, _ = h.store.AppendBotTaskEvent(latest.ID, latest.BotID, state.TaskEventStatus, evPayload)
	if updated, uok, _ := h.store.GetBotTask(latest.ID); uok {
		h.hydrateTaskLiveState(&updated)
		h.broadcast(Event{Type: "task_updated", BotID: updated.BotID, Payload: updated})
		if updated.RippleID != "" {
			h.broadcastRippleUpdated(updated.RippleID)
		}
	}
}

func (h *Hub) autoStopStalledTask(tk state.BotTask, run *activeTaskRun, now time.Time, silent time.Duration, curAction string) {
	if h == nil || h.store == nil {
		return
	}
	latest, ok, err := h.store.GetBotTask(tk.ID)
	if err != nil || !ok || latest.Status != state.TaskStatusRunning {
		return
	}
	if h.isTaskHostedRemotely(latest) {
		return
	}
	h.RecordWatchdogAutoStop()
	if run != nil {
		if run.isCancelled() || run.isFinishing() {
			return
		}
		snap := run.stallCheckSnapshot()
		if !snap.waitingUserSince.IsZero() || snap.phase == taskPhaseWaitingUser || snap.reconnecting || snap.phase == taskPhaseReconnecting {
			return
		}
		lastAct := snap.lastProgressAt
		if lastAct.IsZero() {
			if ts, ok := parseTimestamp(latest.LastProgressAt); ok {
				lastAct = ts
			} else if ts, ok := parseTimestamp(latest.StartedAt); ok {
				lastAct = ts
			}
		}
		if !lastAct.IsZero() {
			effStall, effThreshold, _ := h.effectiveThresholdsForTask(snap, firstNonEmptyTrimmed(curAction, snap.currentAction), lastAct, false, snap.phase)
			_, persistedHardStop := effectiveTaskStallDeadlines(latest, snap, lastAct, effStall)
			effHardStop := lastAct.Add(effThreshold)
			if !persistedHardStop.IsZero() && persistedHardStop.After(effHardStop) {
				effHardStop = persistedHardStop
			}
			if now.Before(effHardStop) {
				return
			}
			silent = now.Sub(lastAct)
		}
	}
	silentDur := formatCompactSilentDuration(silent)
	reason := fmt.Sprintf("Auto-stopped after %s with no progress", silentDur)
	if curAction != "" {
		reason += fmt.Sprintf(" (last action: %s)", curAction)
	}
	log.Printf("[tasks] auto-stopping long-silent task=%s bot=%s silent=%s", latest.ID, latest.BotID, silentDur)
	_, _ = h.cancelTaskWithOptions(latest.ID, taskCancelOptions{
		reason:            reason,
		reasonNotice:      state.NewLocalizedNotice(state.TaskReasonAutoStoppedSilent, map[string]string{"duration": silentDur, "action": curAction}),
		cardSummary:       reason,
		autoStopped:       true,
		notifyCoordinator: true,
	})
}

func (h *Hub) resolveCardTaskTitle(card state.ChatCard) string {
	if title := strings.TrimSpace(card.TaskTitle); title != "" {
		return title
	}
	if tid := strings.TrimSpace(card.TaskID); tid != "" && h != nil {
		_, title, _ := h.lookupTaskAttribution(tid)
		if title != "" {
			return truncateRunesSummary(title, 96)
		}
	}
	for _, f := range card.Fields {
		if strings.EqualFold(strings.TrimSpace(f.Label), "task") && strings.TrimSpace(f.Value) != "" {
			return strings.TrimSpace(f.Value)
		}
	}
	return strings.TrimSpace(card.TaskID)
}

func buildTaskStallAlertView(msg state.ChatMessage) *state.TaskStallAlertView {
	if msg.Card == nil {
		return nil
	}
	card := msg.Card
	reason := firstNonEmptyTrimmed(card.ResolvedReason, card.ResolvedActionID)
	summary := strings.TrimSpace(card.ResultSummary)
	if summary == "" && card.Status == state.ChatCardStatusPending {
		for _, f := range card.Fields {
			if strings.EqualFold(strings.TrimSpace(f.Label), "summary") && strings.TrimSpace(f.Value) != "" {
				summary = strings.TrimSpace(f.Value)
				break
			}
		}
	}
	taskTitle := strings.TrimSpace(card.TaskTitle)
	if taskTitle == "" {
		for _, f := range card.Fields {
			if strings.EqualFold(strings.TrimSpace(f.Label), "task") && strings.TrimSpace(f.Value) != "" {
				taskTitle = strings.TrimSpace(f.Value)
				break
			}
		}
	}
	return &state.TaskStallAlertView{
		CardID:     card.ID,
		Status:     card.Status,
		Reason:     reason,
		Label:      strings.TrimSpace(card.ResolvedLabel),
		Summary:    summary,
		TaskTitle:  taskTitle,
		CreatedAt:  msg.CreatedAt,
		ResolvedAt: strings.TrimSpace(card.ResolvedAt),
	}
}

func (h *Hub) hydrateTaskStallAlert(t *state.BotTask, lookupHistory bool) {
	if h == nil || t == nil || h.store == nil {
		return
	}
	if cid := strings.TrimSpace(t.StallAlertCardID); cid != "" {
		if msg, found, err := h.store.GetMessageByUID(cid); err == nil && found && msg.Card != nil {
			t.StallAlert = buildTaskStallAlertView(msg)
			return
		}
	}
	if t.StallAlert != nil {
		return
	}
	if !lookupHistory || strings.TrimSpace(t.BotID) == "" || strings.TrimSpace(t.ID) == "" {
		return
	}
	cards, err := h.store.ListRecentBotCards(t.BotID, 30)
	if err != nil {
		return
	}
	for _, msg := range cards {
		if msg.Card == nil || msg.Card.Code != CardCodeTaskStalled {
			continue
		}
		if strings.TrimSpace(msg.Card.TaskID) == t.ID {
			t.StallAlert = buildTaskStallAlertView(msg)
			return
		}
	}
}

// formatStallAlertsContextBlock summarizes active (pending) and recently resolved
// suspected-stall alert cards for a bot so the main Bot never has a blind spot
// when the user asks about a stall alert or follows up on a background task.
func (h *Hub) formatStallAlertsContextBlock(botID, sessionID string) string {
	if h == nil || h.store == nil {
		return ""
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return ""
	}
	cards, err := h.store.ListRecentBotCards(botID, 20)
	if err != nil || len(cards) == 0 {
		return ""
	}
	now := h.now().UTC()
	var pendingLines []string
	var resolvedLines []string
	const maxResolved = 5
	for _, msg := range cards {
		if msg.Card == nil || msg.Card.Code != CardCodeTaskStalled {
			continue
		}
		card := msg.Card
		taskTitle := h.resolveCardTaskTitle(*card)
		taskRef := strings.TrimSpace(card.TaskID)
		if taskTitle != "" && taskTitle != taskRef {
			taskRef = fmt.Sprintf("%q (%s)", taskTitle, taskRef)
		}
		switch card.Status {
		case state.ChatCardStatusPending:
			parts := []string{
				fmt.Sprintf("cardId=%s", card.ID),
				fmt.Sprintf("task=%s", taskRef),
				"status=pending",
			}
			for _, f := range card.Fields {
				lbl := strings.TrimSpace(f.Label)
				if strings.EqualFold(lbl, "silent") || strings.EqualFold(lbl, "last action") {
					parts = append(parts, fmt.Sprintf("%s=%s", strings.ToLower(lbl), strings.TrimSpace(f.Value)))
				}
			}
			if tid := strings.TrimSpace(card.TaskID); tid != "" {
				if tk, ok, gErr := h.store.GetBotTask(tid); gErr == nil && ok {
					h.hydrateTaskLiveState(&tk)
					if tk.StallMeta != nil && (tk.StallMeta.CheckCount > 0 || tk.StallMeta.KeepWaitingCount > 0) {
						parts = append(parts, fmt.Sprintf("triggers=%d | allowed=%d", tk.StallMeta.CheckCount, tk.StallMeta.KeepWaitingCount))
					}
				}
			}
			pendingLines = append(pendingLines, "- "+strings.Join(parts, " | "))
		case state.ChatCardStatusConfirmed, state.ChatCardStatusDismissed:
			if len(resolvedLines) >= maxResolved {
				continue
			}
			if sessionID != "" && msg.SessionID != "" && msg.SessionID != sessionID {
				continue
			}
			resolvedTS, ok := parseTimestamp(card.ResolvedAt)
			if !ok {
				resolvedTS, ok = parseTimestamp(msg.CreatedAt)
			}
			if ok && now.Sub(resolvedTS) > defaultStallContextRecentWindow {
				continue
			}
			reason := firstNonEmptyTrimmed(card.ResolvedReason, firstNonEmptyTrimmed(card.ResolvedActionID, card.Status))
			parts := []string{
				fmt.Sprintf("cardId=%s", card.ID),
				fmt.Sprintf("task=%s", taskRef),
				fmt.Sprintf("status=%s", card.Status),
				fmt.Sprintf("reason=%s", reason),
			}
			if summary := strings.TrimSpace(card.ResultSummary); summary != "" {
				parts = append(parts, "summary: "+truncateRunesSummary(summary, 120))
			}
			resolvedLines = append(resolvedLines, "- "+strings.Join(parts, " | "))
		}
	}
	if len(pendingLines) == 0 && len(resolvedLines) == 0 {
		return ""
	}
	var lines []string
	lines = append(lines, "[Sub-task Stall Alert Cards — Live State]")
	if len(pendingLines) > 0 {
		lines = append(lines, "Active stall cards currently visible to the user (inspect actual progress first via `task_read`/logs before calling `task_keep_waiting` with concrete verification `reason`, or call `task_cancel` if hung):")
		lines = append(lines, pendingLines...)
	}
	if len(resolvedLines) > 0 {
		lines = append(lines, "Recently resolved stall cards in this session:")
		lines = append(lines, resolvedLines...)
	}
	return strings.Join(lines, "\n")
}

func (h *Hub) resolveTaskSystemCard(cardID, nextStatus, reason, resolvedLabel, summary string) {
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
	reason = strings.TrimSpace(reason)
	if strings.TrimSpace(card.TaskTitle) == "" && strings.TrimSpace(card.TaskID) != "" {
		card.TaskTitle = h.resolveCardTaskTitle(card)
	}
	card.Status = nextStatus
	card.ResolvedActionID = reason
	card.ResolvedReason = reason
	card.ResolvedLabel = resolvedLabel
	card.ResultSummary = summary
	card.ErrorText = ""
	card.ResolvedAt = h.now().UTC().Format(time.RFC3339)
	if updated, ok, uerr := h.store.UpdateMessageCardWithBase(msg, card); uerr == nil && ok {
		h.publishUpdatedMessage(updated)
		if card.Code == CardCodeTaskStalled && strings.TrimSpace(card.TaskID) != "" {
			if run := h.lookupTaskRun(card.TaskID); run != nil {
				run.recordLastStallAlert(buildTaskStallAlertView(updated))
			}
		}
	}
}

// KeepWaitingOptions configures optional parameters when extending a task's stall monitoring window.
type KeepWaitingOptions struct {
	ExtendMinutes   int    `json:"extendMinutes,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Source          string `json:"source,omitempty"`
	SkipCardResolve bool   `json:"-"`
}

// KeepWaitingTask clears a task's suspected-stalled flag, snoozes the next stall check,
// and genuinely extends both the Stage 3 hard-stop deadline and any underlying turn timeout.
func (h *Hub) KeepWaitingTask(taskID string) (*state.BotTask, error) {
	return h.KeepWaitingTaskWithOptions(taskID, KeepWaitingOptions{})
}

// KeepWaitingTaskWithOptions extends stall monitoring and hard-stop deadlines with
// mandatory verification evidence for non-user callers (Coordinator/MCP/CLI/API).
// Cumulative trigger/allow counts and command/task durations are NEVER reset.
func (h *Hub) KeepWaitingTaskWithOptions(taskID string, opts KeepWaitingOptions) (*state.BotTask, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, state.ErrTaskNotFound
	}
	source := strings.ToLower(strings.TrimSpace(opts.Source))
	if source == "" {
		source = "coordinator"
	}
	reasonTrimmed := strings.Join(strings.Fields(strings.TrimSpace(opts.Reason)), " ")
	if source != "user" {
		if err := ValidateKeepWaitingReason(reasonTrimmed); err != nil {
			return nil, err
		}
	}
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if state.IsTaskTerminalStatus(task.Status) {
		h.hydrateTaskLiveState(&task)
		h.hydrateTaskStallAlert(&task, true)
		return &task, nil
	}
	now := h.now().UTC()
	nowStr := now.Format(state.FixedWidthUTCFormat)
	oldCardID := strings.TrimSpace(task.StallAlertCardID)
	curAction := strings.TrimSpace(task.CurrentAction)
	lastProgStr := strings.TrimSpace(task.LastProgressAt)
	run := h.lookupTaskRun(taskID)
	var snap taskStallSnapshot
	if run != nil {
		snap = run.stallCheckSnapshot()
		if act := firstNonEmptyTrimmed(snap.currentAction, snap.activeTool); act != "" {
			curAction = act
		}
		if lp, _, _, _ := run.progressSnapshot(); lp != "" {
			lastProgStr = lp
		}
	}
	if lastProgStr == "" {
		lastProgStr = firstNonEmptyTrimmed(task.StartedAt, firstNonEmptyTrimmed(task.CreatedAt, nowStr))
	}
	lastActivity := snap.lastProgressAt
	if lastActivity.IsZero() {
		if ts, parsed := parseTimestamp(lastProgStr); parsed {
			lastActivity = ts
		} else {
			lastActivity = now
		}
	}
	silent := now.Sub(lastActivity)
	if silent < 0 {
		silent = 0
	}
	cmdElapsed, taskElapsed := resolveTaskCumulativeDurations(task, snap, now, silent)
	effStall, effHardStop, _ := h.effectiveThresholdsForTask(snap, curAction, now, false, snap.phase)
	snoozeDur := h.effectiveTaskStallThreshold()
	hardStopExt := effHardStop
	extendMinutes := opts.ExtendMinutes
	if extendMinutes > 0 {
		if extendMinutes > maxKeepWaitingExtendMinutes {
			extendMinutes = maxKeepWaitingExtendMinutes
		}
		snoozeDur = time.Duration(extendMinutes) * time.Minute
		if minHard := snoozeDur + effStall; minHard > hardStopExt {
			hardStopExt = minHard
		}
	}
	snoozeUntil := now.Add(snoozeDur)
	nextHardStop := now.Add(hardStopExt)
	snoozeUntilStr := snoozeUntil.UTC().Format(state.FixedWidthUTCFormat)
	nextHardStopStr := nextHardStop.UTC().Format(state.FixedWidthUTCFormat)
	reasonNote := truncateRunesSummary(reasonTrimmed, 240)
	recordedReason := reasonNote
	if recordedReason == "" && source == "user" {
		recordedReason = "User confirmed keep waiting"
	}
	rec := state.TaskKeepWaitingRecord{
		At:                 nowStr,
		Source:             source,
		ExtendMinutes:      extendMinutes,
		Reason:             recordedReason,
		Action:             truncateRunesSummary(curAction, 120),
		SilentSec:          int(silent.Seconds()),
		CommandDurationSec: int(cmdElapsed.Seconds()),
		TaskDurationSec:    int(taskElapsed.Seconds()),
	}
	var nextMeta *state.TaskStallMeta
	if run != nil {
		runCard, runMeta := run.snoozeStall(now, snoozeUntil, nextHardStop, rec)
		if runCard != "" && oldCardID == "" {
			oldCardID = runCard
		}
		nextMeta = mergeTaskStallMeta(task.StallMeta, runMeta)
		run.extendActiveTurn(hardStopExt)
		if runID := run.activeRunnerRunIDSnapshot(); runID != "" {
			h.extendRunnerRunTimeout(runID, hardStopExt)
		}
		_, act, _, _ := run.progressSnapshot()
		if act != "" {
			curAction = act
		}
	} else {
		nextMeta = state.CloneTaskStallMeta(task.StallMeta)
		if nextMeta == nil {
			nextMeta = &state.TaskStallMeta{}
		}
		nextMeta.KeepWaitingCount++
		nextMeta.LastKeepWaitingAt = nowStr
		if snoozeUntilStr > nextMeta.SnoozedUntil {
			nextMeta.SnoozedUntil = snoozeUntilStr
		}
		if nextHardStopStr > nextMeta.HardStopDeadline {
			nextMeta.HardStopDeadline = nextHardStopStr
		}
		nextMeta.KeepWaitingHistory = append(nextMeta.KeepWaitingHistory, rec)
		if len(nextMeta.KeepWaitingHistory) > maxKeepWaitingHistoryEntries {
			nextMeta.KeepWaitingHistory = append([]state.TaskKeepWaitingRecord(nil), nextMeta.KeepWaitingHistory[len(nextMeta.KeepWaitingHistory)-maxKeepWaitingHistoryEntries:]...)
		}
	}
	// Preserve lastProgStr (real last progress timestamp) instead of overwriting with nowStr!
	if err := h.store.UpdateBotTaskProgress(taskID, lastProgStr, curAction, "", ""); err != nil {
		return nil, err
	}
	if nextMeta != nil {
		if err := h.store.UpdateBotTaskStallMeta(taskID, nextMeta); err != nil {
			return nil, err
		}
		h.RecordWatchdogSilentAllow()
	}
	cardSummary := "Continuing to wait"
	if reasonNote != "" {
		cardSummary = "Continuing to wait: " + truncateRunesSummary(reasonNote, 160)
	} else if extendMinutes > 0 {
		cardSummary = fmt.Sprintf("Continuing to wait (+%dm)", extendMinutes)
	}
	if !opts.SkipCardResolve {
		h.resolveAllPendingTaskStallCards(task.BotID, task.ID, oldCardID, "", state.ChatCardStatusConfirmed, state.CardResolveReasonKeepWaiting, "Keep waiting", cardSummary)
	}
	evPayload := map[string]any{
		"status":             task.Status,
		"stalled":            false,
		"action":             state.CardResolveReasonKeepWaiting,
		"source":             source,
		"snoozedUntil":       snoozeUntil.Format(state.FixedWidthUTCFormat),
		"hardStopAt":         nextHardStop.Format(state.FixedWidthUTCFormat),
		"silentSec":          int(silent.Seconds()),
		"commandDurationSec": int(cmdElapsed.Seconds()),
		"taskDurationSec":    int(taskElapsed.Seconds()),
	}
	if nextMeta != nil {
		evPayload["stallCheckCount"] = nextMeta.CheckCount
		evPayload["keepWaitingCount"] = nextMeta.KeepWaitingCount
	}
	if extendMinutes > 0 {
		evPayload["extendMinutes"] = extendMinutes
	}
	if reasonNote != "" {
		evPayload["reason"] = reasonNote
	}
	if oldCardID != "" {
		evPayload["stallCardId"] = oldCardID
		evPayload["stallCardStatus"] = state.ChatCardStatusConfirmed
		evPayload["stallCardReason"] = state.CardResolveReasonKeepWaiting
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, evPayload)
	updated, _, _ := h.store.GetBotTask(taskID)
	h.hydrateTaskLiveState(&updated)
	h.hydrateTaskStallAlert(&updated, true)
	h.broadcast(Event{Type: "task_updated", BotID: updated.BotID, Payload: updated})
	if updated.RippleID != "" {
		h.broadcastRippleUpdated(updated.RippleID)
	}
	return &updated, nil
}

func (h *Hub) notifyCoordinatorTaskRedispatched(orig, replacement state.BotTask, wasStalled bool) {
	if h == nil || h.isClosed() || !h.hasBot(orig.BotID) {
		return
	}
	label := firstNonEmptyTrimmed(orig.Title, orig.ID)
	if strings.TrimSpace(orig.RippleID) != "" {
		alias := firstNonEmptyTrimmed(orig.Alias, orig.ID)
		body := fmt.Sprintf("@coordinator Member @%s (old task=%s) was re-dispatched as new task %s", alias, orig.ID, replacement.ID)
		if wasStalled {
			body += " (suspected stalled)"
		}
		if replacement.TimeoutSec > 0 {
			body += fmt.Sprintf(" [timeoutSec=%d preserved]", replacement.TimeoutSec)
		}
		if _, err := h.PostRippleBoard(context.Background(), orig.RippleID, RipplePostRequest{
			AuthorKind:           state.RippleAuthorSystem,
			AuthorID:             "system",
			AuthorAlias:          "system",
			Kind:                 state.RipplePostKindSystem,
			Mentions:             []string{"coordinator"},
			ExplicitMentionsOnly: true,
			Body:                 body,
		}); err == nil {
			return
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Task re-dispatched: %s (old=%s -> new=%s, kind=%s)]\n", label, orig.ID, replacement.ID, replacement.Kind)
	if wasStalled {
		b.WriteString("Reason: User re-dispatched suspected stalled task\n")
	} else {
		b.WriteString("Reason: User re-dispatched task\n")
	}
	if replacement.TimeoutSec > 0 {
		fmt.Fprintf(&b, "Timeout policy preserved: %ds\n", replacement.TimeoutSec)
	}
	b.WriteString("\n[Coordinator action: the previous task has been stopped and replaced by the new task above. Track the new task ID going forward and do not spawn a duplicate task. Reply with ONLY `NO_REPLY` if no immediate user update is needed.]")
	h.enqueueTaskWakeCoalesced(replacement, b.String(), 1)
}

// RedispatchTask stops the existing stalled/interrupted task (if still active),
// spawns a fresh replacement preserving timeout & routing policy, and notifies the Coordinator.
func (h *Hub) RedispatchTask(ctx context.Context, taskID string) (*state.BotTask, error) {
	return h.redispatchTaskWithOptions(ctx, taskID, false)
}

func (h *Hub) redispatchTaskWithOptions(ctx context.Context, taskID string, skipCardResolve bool) (*state.BotTask, error) {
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
	origTimeoutSec := orig.TimeoutSec
	var origMCPRole, origFromRef string
	wasStalled := strings.TrimSpace(orig.StalledAt) != ""
	summary := strings.TrimSpace(orig.RecoverySummary)
	if run := h.lookupTaskRun(orig.ID); run != nil {
		run.mu.Lock()
		if origTimeoutSec <= 0 {
			origTimeoutSec = run.req.TimeoutSec
		}
		origMCPRole = strings.TrimSpace(run.req.MCPRole)
		origFromRef = strings.TrimSpace(run.req.FromRef)
		if !run.stalledAt.IsZero() {
			wasStalled = true
		}
		if oldCardID == "" {
			oldCardID = strings.TrimSpace(run.stallAlertCardID)
		}
		run.mu.Unlock()
		if summary == "" {
			liveText, liveTools := run.liveSnapshot()
			summary = buildTaskRecoverySummary(orig, liveTools, liveText)
		}
	}
	if summary == "" {
		summary = buildTaskRecoverySummary(orig, nil, "")
	}
	if origMCPRole == "" && orig.Kind == state.TaskKindDesktop {
		origMCPRole = "computer_use"
	}
	if !state.IsTaskTerminalStatus(orig.Status) || h.lookupTaskRun(orig.ID) != nil {
		_, _ = h.cancelTaskWithOptions(orig.ID, taskCancelOptions{
			suppressDelivery: true,
			reason:           "Re-dispatched by user",
			skipCardResolve:  true,
		})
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
		FromRef:        origFromRef,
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
		MCPRole:        origMCPRole,
		TimeoutSec:     origTimeoutSec,
	}
	newTask, err := h.SpawnTask(ctx, req)
	if err != nil {
		if !skipCardResolve {
			h.resolveAllPendingTaskStallCards(orig.BotID, orig.ID, oldCardID, "", state.ChatCardStatusConfirmed, state.CardResolveReasonStop, "Stopped", "Task stopped (re-dispatch failed)")
		}
		return nil, err
	}
	if !skipCardResolve {
		h.resolveAllPendingTaskStallCards(orig.BotID, orig.ID, oldCardID, "", state.ChatCardStatusConfirmed, state.CardResolveReasonRedispatch, "Re-dispatched", "Re-dispatched ("+newTask.ID+")")
	}
	evPayload := map[string]any{
		"status":            state.TaskStatusCancelled,
		"action":            "redispatched",
		"replacementTaskId": newTask.ID,
	}
	if oldCardID != "" {
		evPayload["stallCardId"] = oldCardID
		evPayload["stallCardStatus"] = state.ChatCardStatusConfirmed
		evPayload["stallCardReason"] = state.CardResolveReasonRedispatch
	}
	_, _ = h.store.AppendBotTaskEvent(orig.ID, orig.BotID, state.TaskEventStatus, evPayload)
	_, _ = h.store.AppendBotTaskEvent(newTask.ID, newTask.BotID, state.TaskEventStatus, map[string]any{
		"status":           newTask.Status,
		"redispatchedFrom": orig.ID,
	})
	h.notifyCoordinatorTaskRedispatched(orig, *newTask, wasStalled)
	return newTask, nil
}

// ResumeInterruptedTask resumes a task that was safely paused in waiting_confirm after a restart.
func (h *Hub) ResumeInterruptedTask(ctx context.Context, taskID string) (*state.BotTask, error) {
	return h.resumeInterruptedTaskWithOptions(ctx, taskID, false)
}

func (h *Hub) resumeInterruptedTaskWithOptions(ctx context.Context, taskID string, skipCardResolve bool) (*state.BotTask, error) {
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
	// If resuming a paused_offline worktree task whose origin/execution host is
	// offline (or whose worktree directory only exists on another host), seamlessly
	// materialize the synced worktree copy locally before acquiring tasksMu.
	takenOverOffline := false
	if preTask, preOK, preErr := h.store.GetBotTask(taskID); preErr == nil && preOK &&
		(preTask.Status == state.TaskStatusPausedOffline || preTask.RecoveryState == state.TaskRecoveryDeviceOffline) &&
		(preTask.Isolation == state.TaskIsolationWorktree || strings.TrimSpace(preTask.WorktreeBranch) != "") {
		needLocalTakeover := false
		if isRemoteAgentTask(preTask.Kind, preTask.DeviceID) {
			if !h.isPeerHostOnline(preTask.DeviceID) {
				needLocalTakeover = true
			} else if _, vErr := h.validateRemoteAgentNode(preTask.DeviceID); vErr != nil && isOfflineNodeError(vErr) {
				needLocalTakeover = true
			}
		} else if info, statErr := os.Stat(preTask.WorktreePath); strings.TrimSpace(preTask.WorktreePath) == "" || statErr != nil || !info.IsDir() {
			needLocalTakeover = true
		}
		if needLocalTakeover {
			if _, tErr := h.TakeoverTaskWorktree(ctx, taskID); tErr == nil {
				takenOverOffline = true
			}
		}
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
	if task.Status != state.TaskStatusWaitingConfirm && task.Status != state.TaskStatusPausedOffline && !(takenOverOffline && task.Status == state.TaskStatusWaiting) {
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
	if selfHost := strings.TrimSpace(h.selfCanonicalScheduleID()); selfHost != "" {
		task.OriginHost = selfHost
	}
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
	if !skipCardResolve {
		h.resolveAllPendingTaskStallCards(task.BotID, task.ID, oldCardID, "", state.ChatCardStatusConfirmed, state.CardResolveReasonResume, "Resumed", "Resumed after user confirmation")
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
			tl = sanitizeUserFacingAction(tl)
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
		taskDisplayTitle := truncateRunesSummary(firstNonEmptyTrimmed(task.Title, firstNonEmptyTrimmed(state.CleanAutoTitle(task.Prompt, 96), task.ID)), 96)
		fields := []state.ChatCardField{
			{Label: "Task", Value: taskDisplayTitle},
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
			TaskTitle:     taskDisplayTitle,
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
		taskDisplayTitle := truncateRunesSummary(firstNonEmptyTrimmed(task.Title, firstNonEmptyTrimmed(state.CleanAutoTitle(task.Prompt, 96), task.ID)), 96)
		fields := []state.ChatCardField{
			{Label: "Task", Value: taskDisplayTitle},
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
			TaskTitle:     taskDisplayTitle,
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
	task.Status = state.TaskStatusPausedOffline
	task.Error = errMsg
	task.StalledAt = ""
	task.CurrentAction = "host_offline"
	task.StallAlertCardID = cardID
	task.RecoveryState = state.TaskRecoveryDeviceOffline
	task.RecoverySummary = summary
	task.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
	if err := h.store.UpdateBotTask(task); err != nil {
		log.Printf("[tasks] settleTaskDeviceOfflineAfterRestart update failed task=%s: %v", task.ID, err)
		return
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":        state.TaskStatusPausedOffline,
		"recoveryState": state.TaskRecoveryDeviceOffline,
		"error":         errMsg,
	})
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	h.notifyTaskWaiters(task.ID)
	deps := h.pauseDownstreamTasksForOfflineUpstream(task, h.resolveDeviceDisplayName(task.DeviceID))
	h.wakeMainBotsForOfflineHost(firstNonEmptyTrimmed(task.DeviceID, "remote"), h.resolveDeviceDisplayName(task.DeviceID), []state.BotTask{task}, deps)
}
