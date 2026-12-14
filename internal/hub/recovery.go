package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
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
)

const (
	maxAutoRecoveries       = 2
	maxInFlightRecoveryAge  = 30 * time.Minute
	inFlightProgressMinStep = 2 * time.Second
)

var errTaskShutdownRecoverable = errors.New("task interrupted by hub shutdown; scheduled for recovery")

type HubOptions struct {
	RunnerClient        *runnerd.Client
	DisableAutoRecovery bool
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
	h.detachOnce.Do(func() {
		if h.detachCh != nil {
			close(h.detachCh)
		}
	})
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
	if h == nil || h.store == nil || h.disableAutoRecovery {
		return false
	}
	if isAutoCompact || isSlash {
		return false
	}
	return recoveryCount < maxAutoRecoveries
}

func buildCrashRecoveryPrompt(originalPrompt string, tools []string, partialText string) string {
	var notes []string
	if len(tools) > 0 {
		shown := tools
		if len(shown) > 12 {
			shown = shown[len(shown)-12:]
		}
		notes = append(notes, "Tools already invoked before restart: "+strings.Join(shown, ", ")+".")
	}
	if trimmed := strings.TrimSpace(partialText); trimmed != "" {
		excerpt := trimmed
		if len(excerpt) > 600 {
			excerpt = "..." + excerpt[len(excerpt)-600:]
		}
		notes = append(notes, "Partial output before restart:\n"+excerpt)
	}
	if len(notes) == 0 {
		return originalPrompt
	}
	return "[System recovery note: Your previous execution of this turn was unexpectedly interrupted by a Hub restart. " +
		strings.Join(notes, " ") +
		" Inspect the current workspace/state first so you do not duplicate completed side effects, then continue and complete the original request below.]\n\n" +
		originalPrompt
}

type inFlightProgressTracker struct {
	store     *state.Store
	runID     string
	mu        sync.Mutex
	lastSeq   int64
	lastFlush time.Time
	textBuf   strings.Builder
	toolOrder []string
	toolSeen  map[string]bool
	dirty     bool
	flushing  bool
}

func newInFlightProgressTracker(store *state.Store, runID string) *inFlightProgressTracker {
	return &inFlightProgressTracker{
		store:    store,
		runID:    runID,
		toolSeen: make(map[string]bool),
	}
}

func (p *inFlightProgressTracker) scheduleAsyncFlushLocked() {
	if p.store == nil || p.runID == "" {
		return
	}
	p.dirty = true
	if p.flushing {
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
	if seq > p.lastSeq {
		p.lastSeq = seq
	}
	if time.Since(p.lastFlush) >= inFlightProgressMinStep {
		p.scheduleAsyncFlushLocked()
	}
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
		p.textBuf.Reset()
		p.textBuf.WriteString(raw[len(raw)-8000:])
	}
	if p.store != nil && p.runID != "" && time.Since(p.lastFlush) >= inFlightProgressMinStep {
		p.scheduleAsyncFlushLocked()
	}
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
	if p.store != nil && p.runID != "" {
		p.scheduleAsyncFlushLocked()
	}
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

func (h *Hub) clearInFlightRun(runID string, ackInRunner bool) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return
	}
	if h.store != nil {
		_ = h.store.DeleteInFlightRun(runID)
	}
	if ackInRunner {
		if rc := h.RunnerClient(); rc != nil {
			actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = rc.AckRun(actx, runID)
			acancel()
		}
	}
}

func (h *Hub) executeViaRunnerOrLocal(
	ctx context.Context,
	runID string,
	ownerKind string,
	ownerID string,
	attachMode bool,
	harnessKind string,
	runner harness.Harness,
	runOpts harness.RunOptions,
	timeoutSec int,
	tracker *inFlightProgressTracker,
) (*harness.TurnResult, bool, error) {
	rc := h.RunnerClient()
	if rc != nil {
		cbs := runnerd.RunCallbacks{
			OnSeq: func(seq int64) {
				if tracker != nil {
					tracker.onSeq(seq)
				}
			},
			OnText: func(chunk string) {
				if tracker != nil {
					tracker.onText(chunk)
				}
				if runOpts.OnText != nil {
					runOpts.OnText(chunk)
				}
			},
			OnTextBreak: runOpts.OnTextBreak,
			OnThought:   runOpts.OnThought,
			OnToolUse: func(toolName string) {
				if tracker != nil {
					tracker.onTool(toolName)
				}
				if runOpts.OnToolUse != nil {
					runOpts.OnToolUse(toolName)
				}
			},
			OnPlan:       runOpts.OnPlan,
			OnQuestion:   runOpts.OnQuestion,
			OnPermission: runOpts.OnPermission,
			SteerCh:      runOpts.SteerCh,
		}

		h.detachedRunnerRuns.Add(1)
		if attachMode {
			res, err := rc.AttachRun(ctx, h.detachCh, runID, 0, cbs)
			h.detachedRunnerRuns.Add(-1)
			return res, true, err
		}

		serOpts := runnerd.SerializableRunOptions{
			Bot:                      runOpts.Bot,
			Prompt:                   runOpts.Prompt,
			Attachments:              runOpts.Attachments,
			SessionID:                runOpts.SessionID,
			Ephemeral:                runOpts.Ephemeral,
			NoPool:                   runOpts.NoPool,
			ProbeMode:                runOpts.ProbeMode,
			TextOnly:                 runOpts.TextOnly,
			SkipWorkspaceWrites:      runOpts.SkipWorkspaceWrites,
			WorkspaceSandbox:         runOpts.WorkspaceSandbox,
			ReadOnlyPaths:            runOpts.ReadOnlyPaths,
			PermissionMode:           runOpts.PermissionMode,
			PlatformInstructionsPath: runOpts.PlatformInstructionsPath,
			ConfigWorkspace:          runOpts.ConfigWorkspace,
			SystemPromptAppend:       runOpts.SystemPromptAppend,
			MCPCommand:               runOpts.MCPCommand,
			MCPEnv:                   runOpts.MCPEnv,
			ExtraEnv:                 runOpts.ExtraEnv,
			TimeoutSec:               timeoutSec,
			HasQuestion:              runOpts.OnQuestion != nil,
			HasPermission:            runOpts.OnPermission != nil,
			AllowSteer:               runOpts.SteerCh != nil,
		}
		if _, readyErr := rc.EnsureReady(ctx); readyErr == nil {
			res, err := rc.StartRun(ctx, h.detachCh, runnerd.StartRunRequest{
				RunID:       runID,
				OwnerKind:   ownerKind,
				OwnerID:     ownerID,
				HarnessKind: harnessKind,
				Options:     serOpts,
			}, cbs)
			h.detachedRunnerRuns.Add(-1)
			return res, true, err
		} else {
			h.detachedRunnerRuns.Add(-1)
			log.Printf("[runnerd] unavailable (%v); falling back to in-process execution for run=%s", readyErr, runID)
		}
	}

	if attachMode {
		return nil, false, runnerd.ErrRunNotFound
	}

	wrappedOpts := runOpts
	origOnText := runOpts.OnText
	origOnTool := runOpts.OnToolUse
	wrappedOpts.OnText = func(chunk string) {
		if tracker != nil {
			tracker.onText(chunk)
		}
		if origOnText != nil {
			origOnText(chunk)
		}
	}
	wrappedOpts.OnToolUse = func(toolName string) {
		if tracker != nil {
			tracker.onTool(toolName)
		}
		if origOnTool != nil {
			origOnTool(toolName)
		}
	}
	res, err := runner.RunTurn(ctx, wrappedOpts)
	return res, false, err
}

type botInFlightMeta struct {
	ScopedTokenHash string `json:"scopedTokenHash,omitempty"`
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
	actions      []inFlightRecoveryAction
	settledTasks []state.BotTask
}

func (h *Hub) prepareInFlightStartupSettlement() startupRecoveryPlan {
	if h == nil || h.store == nil {
		return startupRecoveryPlan{}
	}

	rows, err := h.store.ListRunningInFlightRuns()
	if err != nil || len(rows) == 0 {
		settledTasks, _ := h.store.SettleInterruptedTasksReturningExcept(nil, "interrupted by hub restart")
		_, _ = h.store.RecoverInFlightDeliveries()
		return startupRecoveryPlan{settledTasks: settledTasks}
	}

	runnerRuns := make(map[string]runnerd.RunSummary)
	if rc := h.RunnerClient(); rc != nil {
		lctx, lcancel := context.WithTimeout(context.Background(), 3*time.Second)
		if listed, lErr := rc.ListRuns(lctx); lErr == nil {
			for _, item := range listed {
				runnerRuns[item.RunID] = item
			}
		}
		lcancel()
	}

	botConfigured := make(map[string]bool, len(h.cfg.Bots))
	for _, b := range h.cfg.Bots {
		botConfigured[b.ID] = true
	}

	var actions []inFlightRecoveryAction
	protectedTaskIDs := make(map[string]bool)
	now := h.now().UTC()

	for _, row := range rows {
		if !botConfigured[row.BotID] {
			_ = h.store.DeleteInFlightRun(row.RunID)
			continue
		}

		if _, liveInRunner := runnerRuns[row.RunID]; liveInRunner {
			if row.OwnerKind == state.InFlightOwnerTask {
				if tk, ok, _ := h.store.GetBotTask(row.OwnerID); ok && tk.Status != state.TaskStatusCancelled && tk.Status != state.TaskStatusCompleted && tk.Status != state.TaskStatusFailed {
					protectedTaskIDs[row.OwnerID] = true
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
		if ts, tErr := time.Parse(time.RFC3339Nano, row.CreatedAt); tErr == nil && now.Sub(ts) > maxInFlightRecoveryAge {
			tooOld = true
		}

		if h.disableAutoRecovery || tooOld || row.RecoveryCount >= maxAutoRecoveries {
			_ = h.store.DeleteInFlightRun(row.RunID)
			if row.OwnerKind == state.InFlightOwnerBot {
				h.appendMessage(state.ChatMessage{
					BotID:     row.BotID,
					SessionID: row.SessionID,
					Turn:      row.TurnNum,
					Tools:     row.Tools,
					Role:      "system",
					From:      "error",
					Text:      "Execution failed: interrupted by hub shutdown",
				})
			}
			continue
		}

		if row.OwnerKind == state.InFlightOwnerTask {
			tk, ok, _ := h.store.GetBotTask(row.OwnerID)
			if !ok || tk.Status == state.TaskStatusCancelled || tk.Status == state.TaskStatusCompleted || tk.Status == state.TaskStatusFailed {
				_ = h.store.DeleteInFlightRun(row.RunID)
				continue
			}
			protectedTaskIDs[row.OwnerID] = true
		}

		nextCount, incErr := h.store.IncrementInFlightRunRecovery(row.RunID)
		if incErr != nil {
			nextCount = row.RecoveryCount + 1
		}
		row.RecoveryCount = nextCount
		actions = append(actions, inFlightRecoveryAction{row: row, attachMode: false})
	}

	settledTasks, _ := h.store.SettleInterruptedTasksReturningExcept(protectedTaskIDs, "interrupted by hub restart")
	_, _ = h.store.RecoverInFlightDeliveries()
	return startupRecoveryPlan{actions: actions, settledTasks: settledTasks}
}

func (h *Hub) dispatchInFlightRecoveryActions(plan startupRecoveryPlan) {
	for _, act := range plan.actions {
		switch act.row.OwnerKind {
		case state.InFlightOwnerBot:
			h.enqueueBotRecoveryJob(act.row, act.attachMode)
		case state.InFlightOwnerTask:
			h.resumeTaskFromInFlight(act.row, act.attachMode)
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
		h.deliverTaskResult(tk, 0)
		h.deliverTaskBotReply(tk, 0)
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
	if strings.TrimSpace(row.AttachmentsJSON) != "" && row.AttachmentsJSON != "[]" {
		_ = json.Unmarshal([]byte(row.AttachmentsJSON), &atts)
	}
	var stageRef *state.StageRef
	if strings.TrimSpace(row.StageJSON) != "" {
		var sr state.StageRef
		if json.Unmarshal([]byte(row.StageJSON), &sr) == nil {
			stageRef = &sr
		}
	}

	opts := SendOptions{
		Source:      row.Source,
		FromBotID:   row.FromBotID,
		Hop:         row.Hop,
		Stage:       stageRef,
		displayText: row.DisplayText,
	}

	var botMeta botInFlightMeta
	if strings.TrimSpace(row.MetaJSON) != "" && row.MetaJSON != "{}" {
		_ = json.Unmarshal([]byte(row.MetaJSON), &botMeta)
	}
	var (
		revokeRestored          func()
		restoredScopedTokenHash string
	)
	if attachMode && strings.TrimSpace(botMeta.ScopedTokenHash) != "" {
		restoredScopedTokenHash = strings.TrimSpace(botMeta.ScopedTokenHash)
		revokeRestored = h.RestoreScopedTokenHash(restoredScopedTokenHash, ScopedTokenClaims{
			BotID:          row.BotID,
			DynamicApprove: true,
		})
	}

	overridePrompt := ""
	attachRunID := ""
	if attachMode {
		attachRunID = row.RunID
		log.Printf("[hub] reattaching in-flight bot turn bot=%s run=%s", row.BotID, row.RunID)
	} else {
		overridePrompt = buildCrashRecoveryPrompt(row.Prompt, row.Tools, row.PartialText)
		log.Printf("[hub] auto-recovering interrupted bot turn bot=%s run=%s attempt=%d/%d", row.BotID, row.RunID, row.RecoveryCount, maxAutoRecoveries)
	}

	lane.enqueueMu.Lock()
	if lane.stopping {
		lane.enqueueMu.Unlock()
		if revokeRestored != nil {
			revokeRestored()
		}
		return
	}
	lane.queueMu.Lock()
	lane.nextMemSeq++
	qJob := &queuedBotJob{
		id:           -lane.nextMemSeq,
		priority:     0,
		mode:         state.DeliveryModeQueuedFront,
		createdAt:    row.CreatedAt,
		persisted:    false,
		msgPersisted: true,
		job: turnJob{
			ctx:                     h.TurnContext(),
			prompt:                  row.Prompt,
			overridePrompt:          overridePrompt,
			attachments:             atts,
			opts:                    opts,
			userMsgID:               row.UserMsgID,
			queuedSessionID:         row.SessionID,
			queuedTurn:              row.TurnNum,
			attachRunID:             attachRunID,
			inFlightRunID:           row.RunID,
			recoveryCount:           row.RecoveryCount,
			restoredScopedTokenHash: restoredScopedTokenHash,
			onTurnDone:              revokeRestored,
		},
	}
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

	var atts []harness.Attachment
	if strings.TrimSpace(row.AttachmentsJSON) != "" && row.AttachmentsJSON != "[]" {
		_ = json.Unmarshal([]byte(row.AttachmentsJSON), &atts)
	}
	var meta taskInFlightMeta
	if strings.TrimSpace(row.MetaJSON) != "" && row.MetaJSON != "{}" {
		_ = json.Unmarshal([]byte(row.MetaJSON), &meta)
	}

	prompt := row.Prompt
	if prompt == "" {
		prompt = task.Prompt
	}
	overridePrompt := ""
	attachRunID := ""
	if attachMode {
		attachRunID = row.RunID
		log.Printf("[tasks] reattaching in-flight task=%s bot=%s run=%s", task.ID, task.BotID, row.RunID)
	} else {
		overridePrompt = buildCrashRecoveryPrompt(prompt, row.Tools, row.PartialText)
		log.Printf("[tasks] auto-recovering interrupted task=%s bot=%s run=%s attempt=%d/%d", task.ID, task.BotID, row.RunID, row.RecoveryCount, maxAutoRecoveries)
	}

	mcpRole := strings.TrimSpace(meta.MCPRole)
	if mcpRole == "" && task.Kind == state.TaskKindDesktop {
		mcpRole = "computer_use"
	}
	if task.Kind == state.TaskKindDesktop && !attachMode && strings.TrimSpace(task.Workdir) != "" {
		_ = os.MkdirAll(strings.TrimSpace(task.Workdir), 0o700)
	}

	req := TaskSpawnRequest{
		BotID:                   task.BotID,
		Kind:                    task.Kind,
		Title:                   task.Title,
		Prompt:                  prompt,
		DeviceID:                task.DeviceID,
		WorkspaceID:             task.WorkspaceID,
		ProjectID:               task.ProjectID,
		Isolation:               task.Isolation,
		RippleID:                task.RippleID,
		Alias:                   task.Alias,
		Role:                    task.Role,
		GroupName:               task.GroupName,
		LastReadSeq:             task.LastReadSeq,
		Harness:                 task.Harness,
		Model:                   task.Model,
		PermissionMode:          task.PermissionMode,
		Workdir:                 task.Workdir,
		Delivery:                task.Delivery,
		ReplyToBotID:            task.ReplyToBotID,
		ReplyDelivery:           task.ReplyDelivery,
		ParentTaskID:            task.ParentTaskID,
		RoutineID:               task.RoutineID,
		RoutineName:             task.RoutineName,
		Trigger:                 task.Trigger,
		SlotKey:                 task.SlotKey,
		MCPRole:                 mcpRole,
		TimeoutSec:              meta.TimeoutSec,
		ExtraEnv:                meta.ExtraEnv,
		Attachments:             atts,
		Hop:                     meta.Hop,
		AttachRunID:             attachRunID,
		InFlightRunID:           row.RunID,
		RecoveryCount:           row.RecoveryCount,
		OverridePrompt:          overridePrompt,
		RestoredScopedTokenHash: strings.TrimSpace(meta.ScopedTokenHash),
	}

	if task.Kind == state.TaskKindDesktop {
		h.attachRecoveredDesktopLease(task, &req)
	}

	var revokeRestored func()
	if attachMode && strings.TrimSpace(meta.ScopedTokenHash) != "" {
		scopedDev := strings.TrimSpace(meta.ScopedDeviceID)
		if scopedDev == "" {
			scopedDev = strings.TrimSpace(task.DeviceID)
		}
		revokeRestored = h.RestoreScopedTokenHash(meta.ScopedTokenHash, ScopedTokenClaims{
			BotID:      task.BotID,
			TaskID:     task.ID,
			DeviceID:   scopedDev,
			Role:       mcpRole,
			CanApprove: false,
		})
	}

	run := &activeTaskRun{
		taskID:   task.ID,
		botID:    task.BotID,
		kind:     task.Kind,
		deviceID: task.DeviceID,
		hop:      meta.Hop,
		done:     make(chan struct{}),
		req:      req,
	}
	h.tasksMu.Lock()
	if _, exists := h.taskRuns[task.ID]; exists {
		h.tasksMu.Unlock()
		if revokeRestored != nil {
			revokeRestored()
		}
		return
	}
	h.taskRuns[task.ID] = run
	h.tasksMu.Unlock()

	h.taskWg.Add(1)
	go func() {
		if revokeRestored != nil {
			defer revokeRestored()
		}
		h.runBotTask(run, task, prompt, req, meta.IsFollowUp, false, 0)
	}()
}

func serializeBotInFlightRun(
	runID string,
	bot config.BotConfig,
	sessID string,
	runtimeSessID string,
	turnNum int,
	userMsgID string,
	prompt string,
	attachments []harness.Attachment,
	opts SendOptions,
	detached bool,
	recoveryCount int,
	scopedTokenHash string,
) state.InFlightRun {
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
	metaJSON := "{}"
	if strings.TrimSpace(scopedTokenHash) != "" {
		if b, err := json.Marshal(botInFlightMeta{
			ScopedTokenHash: strings.TrimSpace(scopedTokenHash),
		}); err == nil {
			metaJSON = string(b)
		}
	}
	return state.InFlightRun{
		RunID:            runID,
		OwnerKind:        state.InFlightOwnerBot,
		OwnerID:          bot.ID,
		BotID:            bot.ID,
		SessionID:        sessID,
		RuntimeSessionID: runtimeSessID,
		Harness:          bot.Harness,
		Model:            bot.Model,
		TurnNum:          turnNum,
		UserMsgID:        userMsgID,
		Prompt:           prompt,
		DisplayText:      opts.displayText,
		Source:           opts.Source,
		FromBotID:        opts.FromBotID,
		Hop:              opts.Hop,
		AttachmentsJSON:  attJSON,
		StageJSON:        stageJSON,
		MetaJSON:         metaJSON,
		RunnerDetached:   detached,
		RecoveryCount:    recoveryCount,
		Status:           state.InFlightStatusRunning,
	}
}

func serializeTaskInFlightRun(
	runID string,
	task state.BotTask,
	bot config.BotConfig,
	runtimeSessID string,
	dispatchSeq int64,
	prompt string,
	attachments []harness.Attachment,
	req TaskSpawnRequest,
	hop int,
	isFollowUp bool,
	detached bool,
	recoveryCount int,
	scopedTokenHash string,
	scopedDeviceID string,
) state.InFlightRun {
	attJSON := "[]"
	if len(attachments) > 0 {
		if b, err := json.Marshal(attachments); err == nil {
			attJSON = string(b)
		}
	}
	metaJSON := "{}"
	if b, err := json.Marshal(taskInFlightMeta{
		IsFollowUp:      isFollowUp,
		Hop:             hop,
		MCPRole:         req.MCPRole,
		TimeoutSec:      req.TimeoutSec,
		ExtraEnv:        req.ExtraEnv,
		ScopedTokenHash: strings.TrimSpace(scopedTokenHash),
		ScopedDeviceID:  strings.TrimSpace(scopedDeviceID),
	}); err == nil {
		metaJSON = string(b)
	}
	return state.InFlightRun{
		RunID:            runID,
		OwnerKind:        state.InFlightOwnerTask,
		OwnerID:          task.ID,
		BotID:            task.BotID,
		RuntimeSessionID: runtimeSessID,
		Harness:          bot.Harness,
		Model:            bot.Model,
		DispatchSeq:      dispatchSeq,
		Prompt:           prompt,
		AttachmentsJSON:  attJSON,
		MetaJSON:         metaJSON,
		RunnerDetached:   detached,
		RecoveryCount:    recoveryCount,
		Status:           state.InFlightStatusRunning,
	}
}
