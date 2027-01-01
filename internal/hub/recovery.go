package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const maxAutoRecoveries, maxInFlightRecoveryAge, inFlightProgressMinStep = 2, 24 * time.Hour, 2 * time.Second

const (
	inFlightDetachedReaperInterval = 1 * time.Minute
	inFlightDetachedNoProgressTTL  = 30 * time.Minute
)

var errTaskShutdownRecoverable = errors.New("task interrupted by hub shutdown; scheduled for recovery")

type HubOptions struct {
	RunnerClient            *runnerd.Client
	DisableAutoRecovery     bool
	SkipStartupSettlement   bool
	InstanceLock            *InstanceLock
	ClusterReconcileTimeout time.Duration
}

func randomRunSuffix() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
func makeBotTurnRunID(botID, userMsgID string) string {
	if strings.TrimSpace(userMsgID) != "" {
		return "turn:" + botID + ":" + userMsgID + ":" + randomRunSuffix()
	}
	return "turn:" + botID + ":" + randomRunSuffix()
}
func makeTaskTurnRunID(taskID string, dispatchSeq int64) string {
	return fmt.Sprintf("task:%s:%d:%s", taskID, dispatchSeq, randomRunSuffix())
}
func (h *Hub) RunnerClient() *runnerd.Client {
	if h == nil {
		return nil
	}
	h.runnerMu.RLock()
	defer h.runnerMu.RUnlock()
	return h.runnerClient
}
func (h *Hub) SetRunnerClient(rc *runnerd.Client) {
	if h == nil {
		return
	}
	h.runnerMu.Lock()
	h.runnerClient = rc
	h.runnerMu.Unlock()
}
func (h *Hub) BeginDetach() {
	if h == nil {
		return
	}
	h.detachOnce.Do(func() { zzIf(h.detachCh != nil, func() { close(h.detachCh) }) })
}
func (h *Hub) isDetaching() bool {
	if h == nil || h.detachCh == nil {
		return false
	}
	select {
	case <-h.detachCh:
		return true
	default:
		return false
	}
}
func (h *Hub) DetachedRunnerRuns() int64 {
	if h == nil {
		return 0
	}
	return h.detachedRunnerRuns.Load()
}
func (h *Hub) HasOnlyDetachedRunnerActivity(act DrainActivity) bool {
	if h == nil || h.RunnerClient() == nil {
		return false
	}
	active := act.ActiveTurns + act.ActiveTasks
	if active == 0 {
		return act.QueuedTurns == 0
	}
	return act.QueuedTurns == 0 && h.detachedRunnerRuns.Load() >= int64(active)
}
func (h *Hub) shouldAutoRecoverShutdown(isAutoCompact, isSlash bool, recoveryCount int) bool {
	if h == nil || h.store == nil || h.disableAutoRecovery || isAutoCompact || isSlash {
		return false
	}
	return recoveryCount < maxAutoRecoveries
}
func buildCrashRecoveryPrompt(originalPrompt string, tools []string, partialText string) string {
	return buildCrashRecoveryPromptWithCount(originalPrompt, tools, partialText, 0)
}
func buildCrashRecoveryPromptWithCount(originalPrompt string, tools []string, partialText string, recoveryCount int) string {
	var notes []string
	if recoveryCount > 0 {
		notes = append(notes, fmt.Sprintf("Cumulative crash recovery attempt #%d.", recoveryCount))
	}
	if len(tools) > 0 {
		shown := tools
		zzIf(len(shown) > 12, func() { shown = shown[len(shown)-12:] })
		if compact := formatCompactToolSummary(shown); compact != "" {
			notes = append(notes, "Tools already invoked before restart: "+compact+".")
		}
	}
	if trimmed := strings.TrimSpace(partialText); trimmed != "" {
		excerpt := trimmed
		if len(excerpt) > 600 {
			cut := len(excerpt) - 600
			for cut < len(excerpt) && !utf8.RuneStart(excerpt[cut]) {
				cut++
			}
			excerpt = "..." + excerpt[cut:]
		}
		notes = append(notes, "Partial output before restart:\n"+excerpt)
	}
	if len(notes) == 0 {
		return originalPrompt
	}
	return "[System recovery note: Your previous execution of this turn was unexpectedly interrupted by a Hub restart. " + strings.Join(notes, " ") + " Inspect the current workspace/state first so you do not duplicate completed side effects, then continue and complete the original request below.]\n\n" + originalPrompt
}

type inFlightProgressTracker struct {
	store           *state.Store
	runID           string
	mu              sync.Mutex
	lastSeq         int64
	lastFlush       time.Time
	textBuf         strings.Builder
	toolOrder       []string
	toolSeen        map[string]bool
	dirty, flushing bool
}

func newInFlightProgressTracker(store *state.Store, runID string) *inFlightProgressTracker {
	return &inFlightProgressTracker{store: store, runID: runID, toolSeen: make(map[string]bool)}
}
func (p *inFlightProgressTracker) scheduleAsyncFlushLocked() {
	if p.store == nil || p.runID == "" {
		return
	}
	if p.dirty = true; p.flushing {
		return
	}
	p.flushing = true
	go p.drainAsync()
}
func (p *inFlightProgressTracker) drainAsync() {
	for {
		p.mu.Lock()
		if !p.dirty {
			p.flushing = false
			p.mu.Unlock()
			return
		}
		p.dirty = false
		s, txt, tools := p.snapshotLocked()
		p.lastFlush = time.Now()
		p.mu.Unlock()
		_ = p.store.UpdateInFlightRunProgress(p.runID, s, "", txt, tools)
	}
}
func (p *inFlightProgressTracker) onSeq(seq int64) {
	if p == nil || p.store == nil || p.runID == "" {
		return
	}
	p.mu.Lock()
	zzIf(seq > p.lastSeq, func() { p.lastSeq = seq })
	zzIf(time.Since(p.lastFlush) >= inFlightProgressMinStep, func() { p.scheduleAsyncFlushLocked() })
	p.mu.Unlock()
}
func (p *inFlightProgressTracker) onText(chunk string) {
	if p == nil || chunk == "" {
		return
	}
	p.mu.Lock()
	p.textBuf.WriteString(chunk)
	if p.textBuf.Len() > 12000 {
		raw := p.textBuf.String()
		cut := len(raw) - 8000
		for cut < len(raw) && !utf8.RuneStart(raw[cut]) {
			cut++
		}
		p.textBuf.Reset()
		p.textBuf.WriteString(raw[cut:])
	}
	zzIf(p.store != nil && p.runID != "" && time.Since(p.lastFlush) >= inFlightProgressMinStep, func() { p.scheduleAsyncFlushLocked() })
	p.mu.Unlock()
}
func (p *inFlightProgressTracker) onTool(toolName string) {
	if p == nil || toolName == "" {
		return
	}
	p.mu.Lock()
	if !p.toolSeen[toolName] {
		p.toolSeen[toolName] = true
		p.toolOrder = append(p.toolOrder, toolName)
	}
	zzIf(p.store != nil && p.runID != "", func() { p.scheduleAsyncFlushLocked() })
	p.mu.Unlock()
}
func (p *inFlightProgressTracker) flush(runtimeSessionID string) {
	if p == nil || p.store == nil || p.runID == "" {
		return
	}
	p.mu.Lock()
	p.dirty = false
	s, txt, tools := p.snapshotLocked()
	p.lastFlush = time.Now()
	p.mu.Unlock()
	_ = p.store.UpdateInFlightRunProgress(p.runID, s, runtimeSessionID, txt, tools)
}
func (p *inFlightProgressTracker) snapshotLocked() (int64, string, []string) {
	tools := append([]string(nil), p.toolOrder...)
	return p.lastSeq, p.textBuf.String(), tools
}
func (h *Hub) ackRunnerRun(runID string) {
	if runID = strings.TrimSpace(runID); runID == "" {
		return
	}
	if rc := h.RunnerClient(); rc != nil {
		actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = rc.AckRun(actx, runID)
		acancel()
	}
}
func (h *Hub) clearInFlightRun(runID string, ackInRunner bool) {
	if runID = strings.TrimSpace(runID); runID == "" {
		return
	}
	zzIf(h.store != nil, func() { _ = h.store.DeleteInFlightRun(runID) })
	if ackInRunner {
		h.ackRunnerRun(runID)
	}
}
func (h *Hub) executeViaRunnerOrLocal(ctx context.Context, runID, ownerKind, ownerID string, attachMode, detachable bool, harnessKind string, runner harness.Harness, runOpts harness.RunOptions, timeoutSec int, tracker *inFlightProgressTracker) (*harness.TurnResult, bool, error) {
	redactedOpts, finalizeRedact := harness.WrapRunOptionsWithRedaction(runOpts)
	if rc := h.RunnerClient(); rc != nil && (attachMode || detachable) {
		cbs := runnerd.RunCallbacks{
			OnSeq: func(seq int64) { zzIf(tracker != nil, func() { tracker.onSeq(seq) }) },
			OnText: func(chunk string) {
				zzIf(tracker != nil, func() { tracker.onText(chunk) })
				zzIf(redactedOpts.OnText != nil, func() { redactedOpts.OnText(chunk) })
			},
			OnTextBreak: redactedOpts.OnTextBreak, OnThought: redactedOpts.OnThought,
			OnToolUse: func(toolName string) {
				zzIf(tracker != nil, func() { tracker.onTool(toolName) })
				zzIf(redactedOpts.OnToolUse != nil, func() { redactedOpts.OnToolUse(toolName) })
			},
			OnToolState: redactedOpts.OnToolState,
			OnPlan:      redactedOpts.OnPlan, OnUsage: redactedOpts.OnUsage, OnSteerConsumed: redactedOpts.OnSteerConsumed, OnQuestion: redactedOpts.OnQuestion, OnPermission: redactedOpts.OnPermission, SteerCh: redactedOpts.SteerCh,
		}
		if attachMode {
			h.detachedRunnerRuns.Add(1)
			h.notifyDrainState()
			res, err := rc.AttachRun(ctx, h.detachCh, runID, 0, cbs)
			h.detachedRunnerRuns.Add(-1)
			h.notifyDrainState()
			res, err = finalizeRedact(res, err)
			return res, true, err
		}
		serOpts := runnerd.SerializableRunOptions{Bot: redactedOpts.Bot, Prompt: redactedOpts.Prompt, Attachments: redactedOpts.Attachments, SessionID: redactedOpts.SessionID, Ephemeral: redactedOpts.Ephemeral, NoPool: redactedOpts.NoPool, ProbeMode: redactedOpts.ProbeMode, TextOnly: redactedOpts.TextOnly, SkipWorkspaceWrites: redactedOpts.SkipWorkspaceWrites, WorkspaceSandbox: redactedOpts.WorkspaceSandbox, ReadOnlyPaths: redactedOpts.ReadOnlyPaths, PermissionMode: redactedOpts.PermissionMode, PlatformInstructionsPath: redactedOpts.PlatformInstructionsPath, ConfigWorkspace: redactedOpts.ConfigWorkspace, SystemPromptAppend: redactedOpts.SystemPromptAppend, MCPCommand: redactedOpts.MCPCommand, MCPEnv: redactedOpts.MCPEnv, ExtraEnv: redactedOpts.ExtraEnv, ContextWindowTokens: redactedOpts.ContextWindowTokens, AutoCompactThresholdPct: redactedOpts.AutoCompactThresholdPct, TimeoutSec: timeoutSec, HasQuestion: redactedOpts.OnQuestion != nil, HasPermission: redactedOpts.OnPermission != nil, AllowSteer: redactedOpts.SteerCh != nil}
		if _, readyErr := rc.EnsureReady(ctx); readyErr == nil {
			h.detachedRunnerRuns.Add(1)
			h.notifyDrainState()
			res, err := rc.StartRun(ctx, h.detachCh, runnerd.StartRunRequest{RunID: runID, OwnerKind: ownerKind, OwnerID: ownerID, HarnessKind: harnessKind, Options: serOpts}, cbs)
			h.detachedRunnerRuns.Add(-1)
			h.notifyDrainState()
			res, err = finalizeRedact(res, err)
			return res, true, err
		} else {
			log.Printf("[runnerd] unavailable (%v); falling back to in-process execution for run=%s", readyErr, runID)
		}
	}
	if attachMode {
		return nil, false, runnerd.ErrRunNotFound
	}
	wrappedOpts, origOnText, origOnTool := redactedOpts, redactedOpts.OnText, redactedOpts.OnToolUse
	wrappedOpts.OnText = func(chunk string) {
		zzIf(tracker != nil, func() { tracker.onText(chunk) })
		zzIf(origOnText != nil, func() { origOnText(chunk) })
	}
	wrappedOpts.OnToolUse = func(toolName string) {
		zzIf(tracker != nil, func() { tracker.onTool(toolName) })
		zzIf(origOnTool != nil, func() { origOnTool(toolName) })
	}
	if runner == nil {
		return nil, false, errors.New("harness runner unavailable")
	}
	res, err := runner.RunTurn(ctx, wrappedOpts)
	res, err = finalizeRedact(res, err)
	return res, false, err
}

type botInFlightMeta struct {
	ScopedTokenHash      string                `json:"scopedTokenHash,omitempty"`
	RotatedPrevSessionID string                `json:"rotatedPrevSessionId,omitempty"`
	RotatedPrevTurns     int                   `json:"rotatedPrevTurns,omitempty"`
	CrossHostSuperseded  bool                  `json:"crossHostSuperseded,omitempty"`
	PendingColdReason    state.ColdReason      `json:"pendingColdReason,omitempty"`
	HandoffKind          string                `json:"handoffKind,omitempty"`
	TurnStartAt          string                `json:"turnStartAt,omitempty"`
	NotifyUser           bool                  `json:"notifyUser,omitempty"`
	AsyncReply           bool                  `json:"asyncReply,omitempty"`
	ReplyDelivery        string                `json:"replyDelivery,omitempty"`
	SteeredReplies       []crossBotReplyTarget `json:"steeredReplies,omitempty"`
	SteeredNotifyUser    bool                  `json:"steeredNotifyUser,omitempty"`
}
type taskInFlightMeta struct {
	IsFollowUp      bool              `json:"isFollowUp,omitempty"`
	Hop             int               `json:"hop,omitempty"`
	MCPRole         string            `json:"mcpRole,omitempty"`
	TimeoutSec      int               `json:"timeoutSec,omitempty"`
	ExtraEnv        map[string]string `json:"extraEnv,omitempty"`
	ScopedTokenHash string            `json:"scopedTokenHash,omitempty"`
	ScopedDeviceID  string            `json:"scopedDeviceId,omitempty"`
}
type inFlightRecoveryAction struct {
	row        state.InFlightRun
	attachMode bool
}
type startupRecoveryPlan struct {
	actions             []inFlightRecoveryAction
	queuedTasks         []state.BotTask
	settledTasks        []state.BotTask
	settledBots         []state.InFlightRun
	pausedOnRejoinTasks []state.BotTask
}

func (h *Hub) pauseTaskOnClusterRestart(task state.BotTask, tools []string, partialText string) (state.BotTask, bool) {
	if h == nil || h.store == nil || state.IsTaskTerminalStatus(task.Status) || task.Status == state.TaskStatusPausedOffline {
		return task, false
	}
	summary := buildTaskRecoverySummary(task, tools, partialText)
	if summary == "" {
		summary = state.CleanAutoTitle(task.Prompt, 160)
	}
	note := "Node restarted in cluster; paused for cluster sync reconciliation and main bot decision (not auto-restarted)"
	if summary != "" {
		summary = note + " · " + summary
	} else {
		summary = note
	}
	task.Status = state.TaskStatusPausedOffline
	task.Error = note
	task.StalledAt = ""
	task.CurrentAction = "host_offline"
	task.RecoveryState = state.TaskRecoveryDeviceOffline
	task.RecoverySummary = summary
	task.StatusReason = state.NewLocalizedNotice(state.TaskReasonClusterRestartReconcile, nil)
	task.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
	if err := h.store.UpdateBotTask(task); err != nil {
		return task, false
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":        state.TaskStatusPausedOffline,
		"recoveryState": state.TaskRecoveryDeviceOffline,
		"reason":        "cluster_restart_reconcile",
		"reasonCode":    state.TaskReasonClusterRestartReconcile,
	})
	return task, true
}

func inFlightRunAge(row state.InFlightRun, now time.Time) (time.Duration, bool) {
	refTS := strings.TrimSpace(row.CreatedAt)
	ts, ok := parseTimestamp(refTS)
	if !ok {
		ts, ok = parseTimestamp(strings.TrimSpace(row.UpdatedAt))
	}
	if !ok {
		return 0, false
	}
	return now.Sub(ts), true
}

func shouldClearLiveRunnerInFlight(row state.InFlightRun, summary runnerd.RunSummary, now time.Time) (bool, string) {
	if age, ok := inFlightRunAge(row, now); ok && age > maxInFlightRecoveryAge {
		return true, "inflight_max_age_exceeded"
	}
	st := strings.ToLower(strings.TrimSpace(summary.Status))
	if st != "" && st != runnerd.RunStatusRunning && st != runnerd.RunStatusDone && st != runnerd.RunStatusError {
		return true, "runner_terminal_status:" + st
	}
	if (st == runnerd.RunStatusDone || st == runnerd.RunStatusError) && strings.TrimSpace(summary.FinishedAt) != "" {
		if finishedAt, ok := parseTimestamp(summary.FinishedAt); ok && now.Sub(finishedAt) > maxInFlightRecoveryAge {
			return true, "runner_finished_expired"
		}
	}
	return false, ""
}

func (h *Hub) isInFlightRunActiveLocally(row state.InFlightRun) bool {
	if h == nil {
		return false
	}
	if row.OwnerKind == state.InFlightOwnerTask {
		h.tasksMu.Lock()
		active := h.activeTaskRunLocked(row.OwnerID) != nil
		h.tasksMu.Unlock()
		return active
	}
	h.lanesMu.RLock()
	lane := h.lanes[row.BotID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return false
	}
	lane.cancelMu.Lock()
	active := lane.activeRunnerRunID != "" && lane.activeRunnerRunID == row.RunID
	lane.cancelMu.Unlock()
	return active
}

func (h *Hub) releaseBotLaneForInFlight(botID, runID string) {
	if h == nil {
		return
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return
	}
	lane.cancelMu.Lock()
	if runID == "" || lane.activeRunnerRunID == runID {
		lane.activeRunnerRunID = ""
	}
	lane.cancelMu.Unlock()
	lane.clearActiveInFlightMeta()
	h.emitStatus(lane)
	h.notifyDrainState()
}

func (h *Hub) cancelRunnerRun(runID, reason string) {
	if runID = strings.TrimSpace(runID); runID == "" {
		return
	}
	if rc := h.RunnerClient(); rc != nil {
		cctx, ccancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := rc.CancelRun(cctx, runID, reason); err != nil {
			log.Printf("[pebble] detached inflight reaper: cancel run=%s failed (%v)", runID, err)
		}
		ccancel()
	}
}

func (h *Hub) reapStaleDetachedInFlightRuns(now time.Time, staleAfter time.Duration) int {
	if h == nil || h.store == nil {
		return 0
	}
	if now.IsZero() {
		now = h.now().UTC()
	} else {
		now = now.UTC()
	}
	candidates, err := h.store.ListStaleDetachedInFlightRuns(now, staleAfter)
	if err != nil {
		log.Printf("[pebble] detached inflight reaper: ListStaleDetachedInFlightRuns failed: %v", err)
		return 0
	}
	if len(candidates) == 0 {
		return 0
	}
	rc := h.RunnerClient()
	runnerRuns := make(map[string]runnerd.RunSummary)
	var listErr error
	if rc != nil {
		lctx, lcancel := context.WithTimeout(context.Background(), 3*time.Second)
		listed, lErr := rc.ListRuns(lctx)
		lcancel()
		if lErr != nil {
			listErr = lErr
			log.Printf("[pebble] detached inflight reaper: runnerd ListRuns failed (%v); only reaping runs older than %s", lErr, maxInFlightRecoveryAge)
		} else {
			for _, item := range listed {
				runnerRuns[item.RunID] = item
			}
		}
	}
	reaped := 0
	for _, row := range candidates {
		if h.isInFlightRunActiveLocally(row) {
			continue
		}
		age, ageOK := inFlightRunAge(row, now)
		shouldReap := false
		shouldCancelAck := false
		reason := ""
		switch {
		case rc == nil:
			shouldReap = true
			reason = "runner_client_unavailable"
		case listErr != nil:
			if ageOK && age > maxInFlightRecoveryAge {
				shouldReap = true
				shouldCancelAck = true
				reason = "list_runs_error_max_age_exceeded"
			}
		default:
			summary, live := runnerRuns[row.RunID]
			if !live {
				shouldReap = true
				reason = "missing_from_runner"
			} else if clear, clearReason := shouldClearLiveRunnerInFlight(row, summary, now); clear {
				shouldReap = true
				shouldCancelAck = true
				reason = clearReason
			} else if summary.LastSeq <= row.LastSeq && ageOK && age > staleAfter {
				shouldReap = true
				shouldCancelAck = true
				reason = "no_seq_progress"
			}
		}
		if !shouldReap {
			continue
		}
		log.Printf("[pebble] detached inflight reaper: reaping run=%s bot=%s owner=%s:%s reason=%s lastSeq=%d", row.RunID, row.BotID, row.OwnerKind, row.OwnerID, reason, row.LastSeq)
		if shouldCancelAck {
			h.cancelRunnerRun(row.RunID, "stale_detached_reaper:"+reason)
		}
		h.clearInFlightRun(row.RunID, shouldCancelAck)
		if row.OwnerKind == state.InFlightOwnerBot {
			h.releaseBotLaneForInFlight(row.BotID, row.RunID)
		}
		reaped++
	}
	return reaped
}

func (h *Hub) startInFlightDetachedReaper() {
	if h == nil || h.store == nil {
		return
	}
	h.GoBackground(func() {
		ctx := h.bgCtx
		if ctx == nil {
			ctx = context.Background()
		}
		ticker := time.NewTicker(inFlightDetachedReaperInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if h.isClosed() {
					return
				}
				h.reapStaleDetachedInFlightRuns(h.now().UTC(), inFlightDetachedNoProgressTTL)
			}
		}
	})
}

func (h *Hub) prepareInFlightStartupSettlement() startupRecoveryPlan {
	if h == nil || h.store == nil {
		return startupRecoveryPlan{}
	}
	botConfigured := make(map[string]bool, len(h.cfg.Bots))
	for _, b := range h.cfg.Bots {
		botConfigured[b.ID] = true
	}
	protectedTaskIDs, attachProtectedTaskIDs, now := make(map[string]bool), make(map[string]bool), h.now().UTC()
	clusterMode := h.hasConfiguredClusterPeers()
	var actions []inFlightRecoveryAction
	var settledBots []state.InFlightRun
	var pausedOnRejoinTasks []state.BotTask
	settleBotRow := func(row state.InFlightRun, ackInRunner bool) {
		h.clearInFlightRun(row.RunID, ackInRunner)
		if row.OwnerKind != state.InFlightOwnerBot {
			return
		}
		if partial := strings.TrimSpace(row.PartialText); partial != "" && !IsNoReplyMarker(partial) {
			h.appendMessage(state.ChatMessage{
				BotID:             row.BotID,
				SessionID:         row.SessionID,
				Turn:              row.TurnNum,
				Tools:             row.Tools,
				Role:              "assistant",
				From:              "bot:" + row.BotID,
				Text:              partial,
				ClientMsgID:       "freeze:restart:" + row.RunID,
				Interrupted:       true,
				InterruptedReason: "hub_restart",
			})
		} else {
			h.appendMessage(state.ChatMessage{BotID: row.BotID, SessionID: row.SessionID, Turn: row.TurnNum, Tools: row.Tools, Role: "system", From: "error", Text: "Execution failed: interrupted by hub shutdown", Notice: state.NewLocalizedNotice(state.NoticeExecutionInterruptedShutdown, nil)})
		}
		settledBots = append(settledBots, row)
	}
	rows, err := h.store.ListRunningInFlightRuns()
	if err == nil && len(rows) > 0 {
		runnerRuns := make(map[string]runnerd.RunSummary)
		if rc := h.RunnerClient(); rc != nil {
			lctx, lcancel := context.WithTimeout(context.Background(), 3*time.Second)
			listed, lErr := rc.ListRuns(lctx)
			lcancel()
			if lErr != nil {
				log.Printf("[pebble] startup recovery: runnerd ListRuns failed (%v); cannot verify live runner runs (inflight=%d)", lErr, len(rows))
			} else if listed == nil {
				log.Printf("[pebble] startup recovery: runnerd ListRuns unavailable or returned nil (inflight=%d)", len(rows))
			} else {
				if len(listed) == 0 {
					log.Printf("[pebble] startup recovery: runnerd ListRuns returned empty list (inflight=%d)", len(rows))
				}
				for _, item := range listed {
					runnerRuns[item.RunID] = item
				}
			}
		}
		for _, row := range rows {
			if !botConfigured[row.BotID] {
				_ = h.store.DeleteInFlightRun(row.RunID)
				continue
			}
			if summary, liveInRunner := runnerRuns[row.RunID]; liveInRunner {
				if clear, reason := shouldClearLiveRunnerInFlight(row, summary, now); clear {
					log.Printf("[pebble] startup recovery: clearing stale live runner inflight run=%s bot=%s owner=%s:%s reason=%s", row.RunID, row.BotID, row.OwnerKind, row.OwnerID, reason)
					settleBotRow(row, true)
					continue
				}
				if row.OwnerKind == state.InFlightOwnerTask {
					if tk, ok, _ := h.store.GetBotTask(row.OwnerID); ok && tk.Status != state.TaskStatusCancelled && tk.Status != state.TaskStatusCompleted && tk.Status != state.TaskStatusFailed {
						protectedTaskIDs[row.OwnerID] = true
						attachProtectedTaskIDs[row.OwnerID] = true
						actions = append(actions, inFlightRecoveryAction{row: row, attachMode: true})
					} else {
						h.clearInFlightRun(row.RunID, true)
					}
				} else {
					actions = append(actions, inFlightRecoveryAction{row: row, attachMode: true})
				}
				continue
			}
			tooOld := false
			if age, ok := inFlightRunAge(row, now); ok && age > maxInFlightRecoveryAge {
				tooOld = true
			}
			if h.disableAutoRecovery || tooOld || row.RecoveryCount >= maxAutoRecoveries || (clusterMode && row.OwnerKind == state.InFlightOwnerBot) {
				settleBotRow(row, false)
				continue
			}
			if row.OwnerKind == state.InFlightOwnerTask {
				tk, ok, _ := h.store.GetBotTask(row.OwnerID)
				if !ok || tk.Status == state.TaskStatusCancelled || tk.Status == state.TaskStatusCompleted || tk.Status == state.TaskStatusFailed {
					_ = h.store.DeleteInFlightRun(row.RunID)
					continue
				}
				if clusterMode {
					// Product Rule: when a cluster node restarts/rejoins, never blindly
					// batch-restart pre-crash tasks before reconciling with the surviving
					// cluster. Mark them paused_offline and hand off to the main Bot.
					_ = h.store.DeleteInFlightRun(row.RunID)
					protectedTaskIDs[row.OwnerID] = true
					if paused, ok := h.pauseTaskOnClusterRestart(tk, row.Tools, row.PartialText); ok {
						pausedOnRejoinTasks = append(pausedOnRejoinTasks, paused)
					}
					continue
				}
				protectedTaskIDs[row.OwnerID] = true
			}
			nextCount, incErr := h.store.IncrementInFlightRunRecovery(row.RunID)
			zzIf(incErr != nil, func() { nextCount = row.RecoveryCount + 1 })
			row.RecoveryCount = nextCount
			actions = append(actions, inFlightRecoveryAction{row: row, attachMode: false})
		}
	}
	// Protect non-terminal tasks owned by remote cluster hosts: restarting THIS
	// node did not interrupt tasks running on another host, so startup recovery
	// must neither fail them nor mark them paused_offline.
	if remoteActive, rErr := h.store.ListBotTasks("", state.TaskListFilter{
		Statuses: []string{
			state.TaskStatusQueued,
			state.TaskStatusRunning,
			state.TaskStatusWaitingApproval,
			state.TaskStatusWaitingQuestion,
			state.TaskStatusWaitingSecret,
			state.TaskStatusWaitingTakeover,
		},
		Limit:       500,
		BypassCache: true,
	}); rErr == nil {
		for _, tk := range remoteActive {
			if origin := strings.TrimSpace(tk.OriginHost); origin != "" && !h.isSelfOriginHost(origin) {
				protectedTaskIDs[tk.ID] = true
			}
		}
	}
	var queuedTasks []state.BotTask
	if !h.disableAutoRecovery {
		if queued, qErr := h.store.ListBotTasks("", state.TaskListFilter{Status: state.TaskStatusQueued, Limit: 200}); qErr == nil {
			for _, tk := range queued {
				if protectedTaskIDs[tk.ID] || !botConfigured[tk.BotID] {
					continue
				}
				if tk.Kind != state.TaskKindWorker && tk.Kind != state.TaskKindDesktop {
					continue
				}
				if ts, ok := parseTimestamp(tk.CreatedAt); ok && now.Sub(ts) > maxInFlightRecoveryAge {
					continue
				}
				protectedTaskIDs[tk.ID] = true
				if clusterMode {
					if paused, ok := h.pauseTaskOnClusterRestart(tk, nil, ""); ok {
						pausedOnRejoinTasks = append(pausedOnRejoinTasks, paused)
					}
					continue
				}
				queuedTasks = append(queuedTasks, tk)
			}
		}
		if clusterMode {
			// In cluster mode, also pause any pre-crash in-flight tasks that lack an
			// in_flight_runs row (e.g., abrupt power cut or synced remote tasks) so
			// SettleInterruptedTasksReturningExcept never fails them prematurely before
			// first-round cluster reconciliation.
			for _, st := range []string{
				state.TaskStatusRunning,
				state.TaskStatusWaitingApproval,
				state.TaskStatusWaitingQuestion,
				state.TaskStatusWaitingSecret,
				state.TaskStatusWaitingTakeover,
			} {
				if lingering, lErr := h.store.ListBotTasks("", state.TaskListFilter{Status: st, Limit: 200}); lErr == nil {
					for _, tk := range lingering {
						if protectedTaskIDs[tk.ID] || !botConfigured[tk.BotID] {
							continue
						}
						if tk.Kind != state.TaskKindWorker && tk.Kind != state.TaskKindDesktop {
							continue
						}
						protectedTaskIDs[tk.ID] = true
						if paused, ok := h.pauseTaskOnClusterRestart(tk, nil, ""); ok {
							pausedOnRejoinTasks = append(pausedOnRejoinTasks, paused)
						}
					}
				}
			}
		}
	}
	settledTasks, _ := h.store.SettleInterruptedTasksReturningExcept(protectedTaskIDs, "interrupted by hub restart")
	_, _ = h.store.RecoverInFlightDeliveriesExcept(attachProtectedTaskIDs)
	return startupRecoveryPlan{actions: actions, queuedTasks: queuedTasks, settledTasks: settledTasks, settledBots: settledBots, pausedOnRejoinTasks: pausedOnRejoinTasks}
}
func (h *Hub) dispatchInFlightRecoveryActions(plan startupRecoveryPlan) {
	h.startInFlightDetachedReaper()
	for _, act := range plan.actions {
		switch act.row.OwnerKind {
		case state.InFlightOwnerBot:
			h.enqueueBotRecoveryJob(act.row, act.attachMode)
		case state.InFlightOwnerTask:
			h.resumeTaskFromInFlight(act.row, act.attachMode)
		}
	}
	for _, tk := range plan.queuedTasks {
		h.resumeQueuedTaskOnStartup(tk)
	}
	if len(plan.pausedOnRejoinTasks) > 0 && !h.isClosed() {
		h.scheduleRestartPausedTasksNotification(plan.pausedOnRejoinTasks)
	}
	if !h.isClosed() {
		for _, row := range plan.settledBots {
			var botMeta botInFlightMeta
			zzIf(strings.TrimSpace(row.MetaJSON) != "" && row.MetaJSON != "{}", func() { _ = json.Unmarshal([]byte(row.MetaJSON), &botMeta) })
			if !botMeta.AsyncReply && len(botMeta.SteeredReplies) == 0 {
				continue
			}
			opts := SendOptions{Source: row.Source, FromBotID: row.FromBotID, Hop: row.Hop, NotifyUser: botMeta.NotifyUser, asyncReply: botMeta.AsyncReply, replyDelivery: botMeta.ReplyDelivery}
			h.deliverTurnCrossBotErrorReplies(row.BotID, row.RunID, opts, botMeta.SteeredReplies, "interrupted by hub shutdown")
		}
	}
	if h.disableAutoRecovery || h.isClosed() {
		return
	}
	for _, tk := range plan.settledTasks {
		if tk.RippleID != "" {
			continue
		}
		if _, ok := h.GetBot(tk.BotID); !ok {
			continue
		}
		h.deliverTaskOutcomeOnce(nil, tk, 0, false)
	}
}
func (h *Hub) enqueueBotRecoveryJob(row state.InFlightRun, attachMode bool) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[row.BotID]
	h.lanesMu.RUnlock()
	if !ok || lane == nil {
		_ = h.store.DeleteInFlightRun(row.RunID)
		return
	}
	var atts []harness.Attachment
	zzIf(strings.TrimSpace(row.AttachmentsJSON) != "" && row.AttachmentsJSON != "[]", func() { _ = json.Unmarshal([]byte(row.AttachmentsJSON), &atts) })
	var stageRef *state.StageRef
	if strings.TrimSpace(row.StageJSON) != "" {
		var sr state.StageRef
		zzIf(json.Unmarshal([]byte(row.StageJSON), &sr) == nil, func() { stageRef = &sr })
	}
	var botMeta botInFlightMeta
	zzIf(strings.TrimSpace(row.MetaJSON) != "" && row.MetaJSON != "{}", func() { _ = json.Unmarshal([]byte(row.MetaJSON), &botMeta) })
	opts := SendOptions{Source: row.Source, FromBotID: row.FromBotID, Hop: row.Hop, NotifyUser: botMeta.NotifyUser, Stage: stageRef, SkipWarmRoute: true, displayText: row.DisplayText, asyncReply: botMeta.AsyncReply, replyDelivery: botMeta.ReplyDelivery}
	var revokeRestored func()
	var restoredScopedTokenHash string
	var restoredMeta botInFlightMeta
	var restoredTurnStart time.Time
	if attachMode {
		restoredMeta = botMeta
		if strings.TrimSpace(botMeta.ScopedTokenHash) != "" {
			restoredScopedTokenHash = strings.TrimSpace(botMeta.ScopedTokenHash)
			restoredMeta.ScopedTokenHash = restoredScopedTokenHash
			revokeRestored = h.RestoreScopedTokenHash(restoredScopedTokenHash, ScopedTokenClaims{BotID: row.BotID, DynamicApprove: true})
		}
		if ts, ok := parseTimestamp(botMeta.TurnStartAt); ok {
			restoredTurnStart = ts
		} else if ts, ok := parseTimestamp(row.CreatedAt); ok {
			restoredTurnStart = ts
		}
	} else {
		restoredMeta.SteeredReplies = append([]crossBotReplyTarget(nil), botMeta.SteeredReplies...)
		restoredMeta.SteeredNotifyUser = botMeta.SteeredNotifyUser
	}
	overridePrompt, attachRunID := "", ""
	if attachMode {
		attachRunID = row.RunID
		log.Printf("[pebble] reattaching in-flight bot turn bot=%s run=%s", row.BotID, row.RunID)
	} else {
		h.RecordModelHarnessFailure(lane.bot.Harness, lane.bot.Model, ModelFailureKindCrash, row.BotID, "")
		overridePrompt = buildCrashRecoveryPromptWithCount(row.Prompt, row.Tools, row.PartialText, row.RecoveryCount)
		log.Printf("[pebble] auto-recovering interrupted bot turn bot=%s run=%s attempt=%d/%d", row.BotID, row.RunID, row.RecoveryCount, maxAutoRecoveries)
	}
	lane.enqueueMu.Lock()
	if lane.stopping {
		lane.enqueueMu.Unlock()
		zzIf(revokeRestored != nil, func() { revokeRestored() })
		return
	}
	lane.queueMu.Lock()
	lane.nextMemSeq++
	qJob := &queuedBotJob{id: -lane.nextMemSeq, priority: 0, mode: state.DeliveryModeQueuedFront, createdAt: row.CreatedAt, persisted: false, msgPersisted: true, job: turnJob{ctx: h.TurnContext(), prompt: row.Prompt, overridePrompt: overridePrompt, attachments: atts, opts: opts, userMsgID: row.UserMsgID, queuedSessionID: row.SessionID, queuedTurn: row.TurnNum, attachRunID: attachRunID, inFlightRunID: row.RunID, recoveryCount: row.RecoveryCount, restoredScopedTokenHash: restoredScopedTokenHash, restoredMeta: restoredMeta, restoredTurnStart: restoredTurnStart, onTurnDone: revokeRestored}}
	if lane.slots != nil {
		select {
		case lane.slots <- struct{}{}:
		default:
		}
	}
	lane.pendingJobs = append([]*queuedBotJob{qJob}, lane.pendingJobs...)
	lane.queued.Store(int64(len(lane.pendingJobs)))
	lane.queueMu.Unlock()
	lane.enqueueMu.Unlock()
	lane.signalWake()
	h.emitStatus(lane)
	h.notifyDrainState()
}
func (h *Hub) resumeTaskFromInFlight(row state.InFlightRun, attachMode bool) {
	if h.store == nil {
		return
	}
	task, ok, err := h.store.GetBotTask(row.OwnerID)
	if err != nil || !ok {
		_ = h.store.DeleteInFlightRun(row.RunID)
		return
	}
	if task.Status == state.TaskStatusCancelled || task.Status == state.TaskStatusCompleted || task.Status == state.TaskStatusFailed {
		h.clearInFlightRun(row.RunID, attachMode)
		return
	}
	if !attachMode {
		if highRisk, riskReason := classifyTaskRecoveryRisk(task, row.Tools, row.PartialText); highRisk {
			log.Printf("[tasks] pausing interrupted high-risk task=%s bot=%s reason=%s for user confirmation", task.ID, task.BotID, riskReason)
			_ = h.store.DeleteInFlightRun(row.RunID)
			h.pauseTaskForRecoveryConfirm(task, row.Tools, row.PartialText, riskReason)
			return
		}
		if isRemoteAgentTask(task.Kind, task.DeviceID) {
			if _, vErr := h.validateRemoteAgentNode(task.DeviceID); vErr != nil {
				log.Printf("[tasks] remote device %s offline during startup recovery for task=%s; waiting up to %s", task.DeviceID, task.ID, h.effectiveRemoteRecoveryGrace())
				h.GoBackground(func() {
					if !h.waitForRemoteDeviceOnline(task.DeviceID, h.effectiveRemoteRecoveryGrace()) {
						_ = h.store.DeleteInFlightRun(row.RunID)
						if latest, ok, _ := h.store.GetBotTask(task.ID); ok && !state.IsTaskTerminalStatus(latest.Status) {
							h.settleTaskDeviceOfflineAfterRestart(latest, row.Tools, row.PartialText)
						}
						return
					}
					h.launchRecoveredTaskFromInFlight(row, false)
				})
				return
			}
		}
	}
	h.launchRecoveredTaskFromInFlight(row, attachMode)
}

func (h *Hub) waitForRemoteDeviceOnline(deviceID string, grace time.Duration) bool {
	if h == nil || strings.TrimSpace(deviceID) == "" {
		return false
	}
	if _, err := h.validateRemoteAgentNode(deviceID); err == nil {
		return true
	}
	if grace <= 0 {
		return false
	}
	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	poll := time.NewTicker(min(250*time.Millisecond, max(20*time.Millisecond, grace/5)))
	defer poll.Stop()
	ctx := h.bgCtx
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			_, err := h.validateRemoteAgentNode(deviceID)
			return err == nil
		case <-poll.C:
			if h.isClosed() {
				return false
			}
			if _, err := h.validateRemoteAgentNode(deviceID); err == nil {
				return true
			}
		}
	}
}

func (h *Hub) launchRecoveredTaskFromInFlight(row state.InFlightRun, attachMode bool) {
	if h.store == nil || h.isClosed() {
		return
	}
	task, ok, err := h.store.GetBotTask(row.OwnerID)
	if err != nil || !ok {
		_ = h.store.DeleteInFlightRun(row.RunID)
		return
	}
	if task.Status == state.TaskStatusCancelled || task.Status == state.TaskStatusCompleted || task.Status == state.TaskStatusFailed {
		h.clearInFlightRun(row.RunID, attachMode)
		return
	}
	var atts []harness.Attachment
	zzIf(strings.TrimSpace(row.AttachmentsJSON) != "" && row.AttachmentsJSON != "[]", func() { _ = json.Unmarshal([]byte(row.AttachmentsJSON), &atts) })
	var meta taskInFlightMeta
	zzIf(strings.TrimSpace(row.MetaJSON) != "" && row.MetaJSON != "{}", func() { _ = json.Unmarshal([]byte(row.MetaJSON), &meta) })
	prompt := row.Prompt
	prompt = cmp.Or(prompt, task.Prompt)
	overridePrompt, attachRunID := "", ""
	if attachMode {
		attachRunID = row.RunID
		log.Printf("[tasks] reattaching in-flight task=%s bot=%s run=%s", task.ID, task.BotID, row.RunID)
	} else {
		h.seedTaskCrashRecovery(task.ID, row.RecoveryCount)
		h.RecordModelHarnessFailure(task.Harness, task.Model, ModelFailureKindCrash, task.BotID, task.ID)
		overridePrompt = buildCrashRecoveryPromptWithCount(prompt, row.Tools, row.PartialText, row.RecoveryCount)
		log.Printf("[tasks] auto-recovering interrupted task=%s bot=%s run=%s attempt=%d/%d", task.ID, task.BotID, row.RunID, row.RecoveryCount, maxAutoRecoveries)
	}
	mcpRole := strings.TrimSpace(meta.MCPRole)
	zzIf(mcpRole == "" && task.Kind == state.TaskKindDesktop, func() { mcpRole = "computer_use" })
	zzIf(task.Kind == state.TaskKindDesktop && !attachMode && strings.TrimSpace(task.Workdir) != "", func() { _ = os.MkdirAll(strings.TrimSpace(task.Workdir), 0o700) })
	req := TaskSpawnRequest{BotID: task.BotID, Kind: task.Kind, Title: task.Title, Prompt: prompt, DeviceID: task.DeviceID, WorkspaceID: task.WorkspaceID, ProjectID: task.ProjectID, Isolation: task.Isolation, RippleID: task.RippleID, Alias: task.Alias, Role: task.Role, GroupName: task.GroupName, LastReadSeq: task.LastReadSeq, Harness: task.Harness, Model: task.Model, PermissionMode: task.PermissionMode, Workdir: task.Workdir, Delivery: task.Delivery, ReplyToBotID: task.ReplyToBotID, ReplyDelivery: task.ReplyDelivery, ParentTaskID: task.ParentTaskID, RoutineID: task.RoutineID, RoutineName: task.RoutineName, Trigger: task.Trigger, SlotKey: task.SlotKey, MCPRole: mcpRole, TimeoutSec: meta.TimeoutSec, ExtraEnv: meta.ExtraEnv, Attachments: atts, Hop: meta.Hop, AttachRunID: attachRunID, InFlightRunID: row.RunID, RecoveryCount: row.RecoveryCount, OverridePrompt: overridePrompt, RestoredScopedTokenHash: strings.TrimSpace(meta.ScopedTokenHash)}
	zzIf(task.Kind == state.TaskKindDesktop, func() { h.attachRecoveredDesktopLease(task, &req) })
	var revokeRestored func()
	if attachMode && strings.TrimSpace(meta.ScopedTokenHash) != "" {
		scopedDev := strings.TrimSpace(meta.ScopedDeviceID)
		zzIf(scopedDev == "", func() { scopedDev = strings.TrimSpace(task.DeviceID) })
		revokeRestored = h.RestoreScopedTokenHash(meta.ScopedTokenHash, ScopedTokenClaims{BotID: task.BotID, TaskID: task.ID, TaskKind: task.Kind, DeviceID: scopedDev, Role: mcpRole, CanApprove: false})
	}
	now := h.now().UTC()
	h.tasksMu.Lock()
	if h.activeTaskRunLocked(task.ID) != nil {
		h.tasksMu.Unlock()
		zzIf(revokeRestored != nil, func() { revokeRestored() })
		return
	}
	if !h.tryAddTask() {
		h.tasksMu.Unlock()
		zzIf(revokeRestored != nil, func() { revokeRestored() })
		return
	}
	oldStallCardID := strings.TrimSpace(task.StallAlertCardID)
	task.RecoveryState = state.TaskRecoveryAutoResumed
	task.LastProgressAt = now.Format(state.FixedWidthUTCFormat)
	task.CurrentAction = "resuming"
	task.StalledAt = ""
	task.StallAlertCardID = ""
	_ = h.store.UpdateBotTask(task)
	run := h.registerTaskRunLocked(task, meta.Hop, req)
	run.mu.Lock()
	run.lastProgressAt = now
	run.currentAction = "resuming"
	run.mu.Unlock()
	h.tasksMu.Unlock()
	if oldStallCardID != "" {
		h.resolveTaskSystemCard(oldStallCardID, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Resumed", "Task auto-resumed after restart")
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":        task.Status,
		"recoveryState": state.TaskRecoveryAutoResumed,
	})
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	go func() {
		if revokeRestored != nil {
			defer revokeRestored()
		}
		h.runBotTask(run, task, prompt, req, meta.IsFollowUp, false, 0)
	}()
}

func (h *Hub) resumeQueuedTaskOnStartup(task state.BotTask) {
	if h.store == nil || h.isClosed() {
		return
	}
	latest, ok, err := h.store.GetBotTask(task.ID)
	if err != nil || !ok || latest.Status != state.TaskStatusQueued {
		return
	}
	if highRisk, riskReason := classifyTaskRecoveryRisk(latest, nil, ""); highRisk {
		log.Printf("[tasks] pausing queued high-risk task=%s bot=%s reason=%s for user confirmation", latest.ID, latest.BotID, riskReason)
		h.pauseTaskForRecoveryConfirm(latest, nil, "", riskReason)
		return
	}
	launch := func(tk state.BotTask) {
		if h.isClosed() {
			return
		}
		h.tasksMu.Lock()
		if h.activeTaskRunLocked(tk.ID) != nil {
			h.tasksMu.Unlock()
			return
		}
		if !h.tryAddTask() {
			h.tasksMu.Unlock()
			return
		}
		now := h.now().UTC()
		tk.RecoveryState = state.TaskRecoveryAutoResumed
		tk.LastProgressAt = now.Format(state.FixedWidthUTCFormat)
		tk.CurrentAction = "resuming"
		_ = h.store.UpdateBotTask(tk)
		req := buildWakeTaskSpawnRequest(tk, tk.Prompt)
		req.ProjectID = tk.ProjectID
		if tk.Kind == state.TaskKindDesktop {
			req.MCPRole = "computer_use"
			h.attachRecoveredDesktopLease(tk, &req)
		}
		run := h.registerTaskRunLocked(tk, 0, req)
		run.mu.Lock()
		run.lastProgressAt = now
		run.currentAction = "resuming"
		run.mu.Unlock()
		h.tasksMu.Unlock()
		_, _ = h.store.AppendBotTaskEvent(tk.ID, tk.BotID, state.TaskEventStatus, map[string]any{
			"status":        tk.Status,
			"recoveryState": state.TaskRecoveryAutoResumed,
		})
		h.hydrateTaskLiveState(&tk)
		h.broadcast(Event{Type: "task_updated", BotID: tk.BotID, Payload: tk})
		go h.runBotTask(run, tk, tk.Prompt, req, false, false, 0)
	}
	if isRemoteAgentTask(latest.Kind, latest.DeviceID) {
		if _, vErr := h.validateRemoteAgentNode(latest.DeviceID); vErr != nil {
			h.GoBackground(func() {
				if !h.waitForRemoteDeviceOnline(latest.DeviceID, h.effectiveRemoteRecoveryGrace()) {
					if cur, ok, _ := h.store.GetBotTask(latest.ID); ok && !state.IsTaskTerminalStatus(cur.Status) {
						h.settleTaskDeviceOfflineAfterRestart(cur, nil, "")
					}
					return
				}
				if cur, ok, _ := h.store.GetBotTask(latest.ID); ok && cur.Status == state.TaskStatusQueued {
					launch(cur)
				}
			})
			return
		}
	}
	launch(latest)
}
func encodeBotInFlightMeta(meta botInFlightMeta) string {
	meta.ScopedTokenHash = strings.TrimSpace(meta.ScopedTokenHash)
	meta.RotatedPrevSessionID = strings.TrimSpace(meta.RotatedPrevSessionID)
	meta.PendingColdReason = state.NormalizeColdReason(string(meta.PendingColdReason))
	if hk := strings.TrimSpace(meta.HandoffKind); hk == "" || hk == "none" {
		meta.HandoffKind = ""
	} else {
		meta.HandoffKind = hk
	}
	meta.TurnStartAt = strings.TrimSpace(meta.TurnStartAt)
	meta.ReplyDelivery = strings.TrimSpace(meta.ReplyDelivery)
	if meta.ScopedTokenHash != "" || meta.RotatedPrevSessionID != "" || meta.RotatedPrevTurns > 0 || meta.CrossHostSuperseded || meta.PendingColdReason != state.ColdReasonNone || meta.HandoffKind != "" || meta.TurnStartAt != "" || meta.NotifyUser || meta.AsyncReply || meta.ReplyDelivery != "" || len(meta.SteeredReplies) > 0 || meta.SteeredNotifyUser {
		if b, err := json.Marshal(meta); err == nil {
			return string(b)
		}
	}
	return "{}"
}
func serializeBotInFlightRun(runID string, bot config.BotConfig, sessID, runtimeSessID string, turnNum int, userMsgID, prompt string, attachments []harness.Attachment, opts SendOptions, detached bool, recoveryCount int, meta botInFlightMeta) state.InFlightRun {
	attJSON := "[]"
	if len(attachments) > 0 {
		if b, err := json.Marshal(attachments); err == nil {
			attJSON = string(b)
		}
	}
	stageJSON := ""
	if opts.Stage != nil {
		if b, err := json.Marshal(opts.Stage); err == nil {
			stageJSON = string(b)
		}
	}
	metaJSON := encodeBotInFlightMeta(meta)
	return state.InFlightRun{RunID: runID, OwnerKind: state.InFlightOwnerBot, OwnerID: bot.ID, BotID: bot.ID, SessionID: sessID, RuntimeSessionID: runtimeSessID, Harness: bot.Harness, Model: bot.Model, TurnNum: turnNum, UserMsgID: userMsgID, Prompt: prompt, DisplayText: opts.displayText, Source: opts.Source, FromBotID: opts.FromBotID, Hop: opts.Hop, AttachmentsJSON: attJSON, StageJSON: stageJSON, MetaJSON: metaJSON, RunnerDetached: detached, RecoveryCount: recoveryCount, Status: state.InFlightStatusRunning}
}
func serializeTaskInFlightRun(runID string, task state.BotTask, bot config.BotConfig, runtimeSessID string, dispatchSeq int64, prompt string, attachments []harness.Attachment, req TaskSpawnRequest, hop int, isFollowUp, detached bool, recoveryCount int, scopedTokenHash, scopedDeviceID string) state.InFlightRun {
	attJSON := "[]"
	if len(attachments) > 0 {
		if b, err := json.Marshal(attachments); err == nil {
			attJSON = string(b)
		}
	}
	metaJSON := "{}"
	if b, err := json.Marshal(taskInFlightMeta{IsFollowUp: isFollowUp, Hop: hop, MCPRole: req.MCPRole, TimeoutSec: req.TimeoutSec, ExtraEnv: req.ExtraEnv, ScopedTokenHash: strings.TrimSpace(scopedTokenHash), ScopedDeviceID: strings.TrimSpace(scopedDeviceID)}); err == nil {
		metaJSON = string(b)
	}
	return state.InFlightRun{RunID: runID, OwnerKind: state.InFlightOwnerTask, OwnerID: task.ID, BotID: task.BotID, RuntimeSessionID: runtimeSessID, Harness: bot.Harness, Model: bot.Model, DispatchSeq: dispatchSeq, Prompt: prompt, AttachmentsJSON: attJSON, MetaJSON: metaJSON, RunnerDetached: detached, RecoveryCount: recoveryCount, Status: state.InFlightStatusRunning}
}
