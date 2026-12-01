package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TaskSpawnRequest configures a new durable BotTask execution under a Bot.
type TaskSpawnRequest struct {
	BotID           string              `json:"botId"`
	CallerBotID     string              `json:"callerBotId,omitempty"`
	Kind            string              `json:"kind,omitempty"`           // "worker" (default) | "routine" | "desktop"
	Title           string            `json:"title,omitempty"`
	Prompt          string            `json:"prompt"`
	DeviceID        string            `json:"deviceId,omitempty"`       // default "local"
	WorkspaceID     string            `json:"workspaceId,omitempty"`
	Isolation       string            `json:"isolation,omitempty"`      // "" | "current" | "worktree" | "temp_dir"
	IncludeDirty    bool              `json:"includeDirty,omitempty"`
	SetupCmd        string            `json:"setupCmd,omitempty"`
	RippleID        string            `json:"rippleId,omitempty"`
	Alias           string            `json:"alias,omitempty"`
	Role            string            `json:"role,omitempty"`
	GroupName       string            `json:"groupName,omitempty"`
	LastReadSeq     int64             `json:"lastReadSeq,omitempty"`
	ForkedFrom      string            `json:"forkedFrom,omitempty"`
	Harness         string            `json:"harness,omitempty"`
	Model           string            `json:"model,omitempty"`
	PermissionMode  string            `json:"permissionMode,omitempty"`
	Workdir         string            `json:"workdir,omitempty"`
	Delivery        string            `json:"delivery,omitempty"`       // "wake" | "receipt" (default) | "silent"
	DependsOn       []string          `json:"dependsOn,omitempty"`
	ParentTaskID    string            `json:"parentTaskId,omitempty"`
	RoutineID       string            `json:"routineId,omitempty"`
	RoutineName     string            `json:"routineName,omitempty"`
	Trigger         string            `json:"trigger,omitempty"`
	SlotKey         string            `json:"slotKey,omitempty"`
	MCPRole         string            `json:"mcpRole,omitempty"`
	TimeoutSec      int               `json:"timeoutSec,omitempty"`
	ExtraEnv        map[string]string    `json:"-"`
	Attachments     []harness.Attachment `json:"-"`
	Hop             int                  `json:"hop,omitempty"`
	ManagedDelivery bool                 `json:"-"`
	OnFinished      func(state.BotTask)  `json:"-"`
	OnToolUse       func(toolName string) `json:"-"`
	OnText          func(chunk string)    `json:"-"`
}

// TaskSendOptions supplies optional attachments for a follow-up message sent to a sub-bot task.
type TaskSendOptions struct {
	MediaIDs []string
}

// TaskUpdate patches runtime settings (harness, model, permissionMode) for any sub-bot task.
type TaskUpdate struct {
	Harness        *string
	Model          *string
	PermissionMode *string
}

type taskFollowUp struct {
	Text        string
	Attachments []harness.Attachment
}

type activeTaskRun struct {
	taskID     string
	botID      string
	kind       string
	hop        int
	cancel     context.CancelFunc
	done       chan struct{}
	mu         sync.Mutex
	cancelled  bool
	finishing  bool
	followUps  []taskFollowUp
	req        TaskSpawnRequest
	finishOnce sync.Once
}

func (r *activeTaskRun) isCancelled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelled
}

func (r *activeTaskRun) markFinishing() []taskFollowUp {
	r.mu.Lock()
	r.finishing = true
	dropped := r.followUps
	r.followUps = nil
	r.mu.Unlock()
	return dropped
}

func (r *activeTaskRun) invokeOnFinished(task state.BotTask) {
	if r == nil || r.req.OnFinished == nil {
		return
	}
	r.finishOnce.Do(func() {
		r.req.OnFinished(task)
	})
}

func (h *Hub) notifyTaskWaiters(taskID string) {
	h.tasksMu.Lock()
	waiters := h.taskWaiters[taskID]
	delete(h.taskWaiters, taskID)
	h.tasksMu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}

func (h *Hub) removeTaskWaiter(taskID string, target chan struct{}) {
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	waiters := h.taskWaiters[taskID]
	for i, ch := range waiters {
		if ch == target {
			waiters = append(waiters[:i], waiters[i+1:]...)
			if len(waiters) == 0 {
				delete(h.taskWaiters, taskID)
			} else {
				h.taskWaiters[taskID] = waiters
			}
			return
		}
	}
}

// SpawnTask creates a durable BotTask, persists it, and schedules concurrent execution
// without blocking the Bot's serial main botLane.
func (h *Hub) SpawnTask(ctx context.Context, req TaskSpawnRequest) (*state.BotTask, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	botID := strings.TrimSpace(req.BotID)
	if h.IsDraining() && strings.TrimSpace(req.ParentTaskID) == "" && req.Hop == 0 && !h.isBotLaneBusy(botID) {
		return nil, ErrHubDraining
	}
	if botID == "" {
		return nil, fmt.Errorf("botId is required: %w", ErrBotNotFound)
	}
	bot, ok := h.GetBot(botID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}

	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = state.TaskKindWorker
	}
	switch kind {
	case state.TaskKindWorker, state.TaskKindRoutine, state.TaskKindDesktop:
	default:
		return nil, fmt.Errorf("invalid task kind %q (expected worker, routine, or desktop)", req.Kind)
	}

	delivery := strings.ToLower(strings.TrimSpace(req.Delivery))
	if delivery == "" {
		delivery = state.TaskDeliveryReceipt
	}
	switch delivery {
	case state.TaskDeliveryWake, state.TaskDeliveryReceipt, state.TaskDeliverySilent:
	default:
		return nil, fmt.Errorf("invalid delivery %q (expected wake, receipt, or silent)", req.Delivery)
	}

	isolation, err := normalizeTaskIsolation(req.Isolation)
	if err != nil {
		return nil, err
	}

	permMode := strings.TrimSpace(req.PermissionMode)
	if permMode != "" {
		norm, err := config.NormalizePermissionMode(permMode)
		if err != nil {
			return nil, err
		}
		permMode = norm
	} else {
		permMode = bot.EffectivePermissionMode()
	}

	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" || strings.EqualFold(deviceID, "local") {
		deviceID = "local"
	}
	remote := isRemoteAgentTask(kind, deviceID)
	if remote {
		if isolation == state.TaskIsolationWorktree || isolation == state.TaskIsolationTempDir {
			return nil, fmt.Errorf("isolation %q is not supported for remote device %q", isolation, deviceID)
		}
		if _, err := h.validateRemoteAgentNode(deviceID); err != nil {
			return nil, err
		}
	}

	targetHarness := strings.TrimSpace(req.Harness)
	if targetHarness == "" {
		targetHarness = bot.Harness
	}
	if !remote {
		if _, err := h.registry.Get(targetHarness); err != nil {
			return nil, err
		}
	}
	targetModel := strings.TrimSpace(req.Model)
	if targetModel == "" {
		if targetHarness == bot.Harness {
			targetModel = bot.Model
		} else if bot.ModelInherited {
			h.lanesMu.RLock()
			targetModel = h.cfg.DefaultModelFor(targetHarness)
			h.lanesMu.RUnlock()
		}
	}

	callerBotID := strings.TrimSpace(req.CallerBotID)
	if callerBotID == "" {
		callerBotID = callerBotIDFromContext(ctx)
	}

	explicitWorkdir := strings.TrimSpace(req.Workdir) != ""
	workdir := strings.TrimSpace(req.Workdir)
	if !remote {
		if workdir == "" {
			workdir = bot.Workspace
		} else if !filepath.IsAbs(workdir) && bot.Workspace != "" {
			workdir = filepath.Join(bot.Workspace, workdir)
		}
		if callerBotID != "" && explicitWorkdir {
			if err := h.checkPrivateBotWorkdirAccess(callerBotID, workdir); err != nil {
				return nil, err
			}
		}
	}

	var deps []string
	seenDeps := make(map[string]bool, len(req.DependsOn))
	for _, rawDep := range req.DependsOn {
		depID := strings.TrimSpace(rawDep)
		if depID == "" || seenDeps[depID] {
			continue
		}
		if _, found, err := h.store.GetBotTask(depID); err != nil {
			return nil, err
		} else if !found {
			return nil, fmt.Errorf("dependency task %q not found: %w", depID, state.ErrTaskNotFound)
		}
		seenDeps[depID] = true
		deps = append(deps, depID)
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		if strings.TrimSpace(req.RoutineName) != "" {
			title = strings.TrimSpace(req.RoutineName)
		} else {
			title = firstLineSummary(prompt, 80)
		}
	}

	parentID := strings.TrimSpace(req.ParentTaskID)
	if parentID == "" {
		parentID = callerTaskIDFromContext(ctx)
	}
	hopBotID := callerBotID
	if hopBotID == "" {
		hopBotID = botID
	}
	hop := h.effectiveCallerHop(hopBotID, parentID, req.Hop)
	if parentID != "" {
		parentHop := h.effectiveCallerHop(hopBotID, parentID, 0)
		h.tasksMu.Lock()
		if pr, ok := h.taskRuns[parentID]; ok && pr.hop > parentHop {
			parentHop = pr.hop
		}
		h.tasksMu.Unlock()
		if parentHop+1 > hop {
			hop = parentHop + 1
		}
		if hop > MaxBotHopDepth {
			return nil, fmt.Errorf("task spawn hop depth limit (%d) exceeded", MaxBotHopDepth)
		}
	}

	if !h.tryAddTask() {
		return nil, ErrHubClosed
	}

	// Atomically persist the queued BotTask and register its activeTaskRun under
	// tasksMu so async node-reconnect orphan reconciliation can never settle a
	// brand-new task before registerTaskRun runs.
	h.tasksMu.Lock()
	task, err := h.store.CreateBotTask(state.BotTask{
		BotID:          botID,
		Kind:           kind,
		Title:          title,
		Prompt:         prompt,
		Status:         state.TaskStatusQueued,
		DeviceID:       deviceID,
		Harness:        targetHarness,
		Model:          targetModel,
		PermissionMode: permMode,
		Workdir:        workdir,
		WorkspaceID:    strings.TrimSpace(req.WorkspaceID),
		Isolation:      isolation,
		RippleID:       strings.TrimSpace(req.RippleID),
		Alias:          strings.TrimSpace(req.Alias),
		Role:           strings.TrimSpace(req.Role),
		GroupName:      strings.TrimSpace(req.GroupName),
		LastReadSeq:    req.LastReadSeq,
		ForkedFrom:     strings.TrimSpace(req.ForkedFrom),
		Delivery:       delivery,
		DependsOn:      deps,
		ParentTaskID:   parentID,
		RoutineID:      strings.TrimSpace(req.RoutineID),
		RoutineName:    strings.TrimSpace(req.RoutineName),
		Trigger:        strings.TrimSpace(req.Trigger),
		SlotKey:        strings.TrimSpace(req.SlotKey),
	})
	if err != nil {
		h.tasksMu.Unlock()
		h.taskWg.Done()
		return nil, err
	}
	run := h.registerTaskRunLocked(task, hop, req)
	h.tasksMu.Unlock()
	h.notifyDrainState()

	setupCmd := strings.TrimSpace(req.SetupCmd)
	if setupCmd == "" && strings.TrimSpace(req.RippleID) != "" {
		if r, rOk, _ := h.store.GetRipple(strings.TrimSpace(req.RippleID)); rOk {
			setupCmd = strings.TrimSpace(r.SetupCmd)
		}
	}

	if err := h.prepareTaskIsolation(ctx, &task, req.IncludeDirty, setupCmd); err != nil {
		h.tasksMu.Lock()
		if cur, ok := h.taskRuns[task.ID]; ok && cur == run {
			delete(h.taskRuns, task.ID)
		}
		cur, hasCur, _ := h.store.GetBotTask(task.ID)
		if !hasCur || cur.Status != state.TaskStatusCancelled {
			if hasCur {
				task = cur
			}
			task.Status = state.TaskStatusFailed
			task.Error = err.Error()
			task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			_ = h.store.UpdateBotTask(task)
		}
		h.tasksMu.Unlock()
		close(run.done)
		h.notifyTaskWaiters(task.ID)
		h.notifyDrainState()
		h.taskWg.Done()
		return nil, err
	}

	// Atomically verify the task was not cancelled while prepareTaskIsolation ran.
	// If cancelled, clean up the newly created worktree/branch/refs without emitting
	// task_created or launching runBotTask.
	h.tasksMu.Lock()
	cur, hasCur, gErr := h.store.GetBotTask(task.ID)
	wasCancelled := run.isCancelled() || (gErr == nil && hasCur && cur.Status == state.TaskStatusCancelled)
	if wasCancelled {
		if activeRun, ok := h.taskRuns[task.ID]; ok && activeRun == run {
			delete(h.taskRuns, task.ID)
		}
		h.tasksMu.Unlock()

		h.cleanupTaskIsolation(ctx, task)
		_ = h.store.UpdateBotTaskWorktree(task.ID, "", "", "", "")
		close(run.done)
		h.notifyTaskWaiters(task.ID)
		h.notifyDrainState()
		h.taskWg.Done()
		if hasCur {
			cur.WorktreePath = ""
			cur.WorktreeBranch = ""
			cur.BaseRef = ""
			cur.CheckpointRef = ""
			return &cur, nil
		}
		return nil, context.Canceled
	}
	if task.WorktreePath != "" || task.WorktreeBranch != "" || task.BaseRef != "" {
		_ = h.store.UpdateBotTaskWorktree(task.ID, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef)
		if gErr == nil && hasCur {
			cur.WorktreePath = task.WorktreePath
			cur.WorktreeBranch = task.WorktreeBranch
			cur.BaseRef = task.BaseRef
			cur.CheckpointRef = task.CheckpointRef
			task = cur
		}
	}
	h.tasksMu.Unlock()

	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status": state.TaskStatusQueued,
	})

	h.broadcast(Event{
		Type:    "task_created",
		BotID:   task.BotID,
		Payload: task,
	})

	go h.runBotTask(run, task, prompt, req, false)
	return &task, nil
}

// AcquireTaskOp registers an exclusive per-task operation (e.g. "land", "rollback", "retire", "prune")
// under tasksMu. When requireNotRunning is true, it rejects if the task currently has an active run.
// The returned release function is idempotent.
func (h *Hub) AcquireTaskOp(taskID, op string, requireNotRunning bool) (func(), error) {
	taskID = strings.TrimSpace(taskID)
	h.tasksMu.Lock()
	if requireNotRunning {
		if _, active := h.taskRuns[taskID]; active {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("cannot %s active task; cancel it first", op)
		}
	}
	if existing := h.taskOps[taskID]; existing != "" {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %s already has %s in progress", taskID, existing)
	}
	if h.taskOps == nil {
		h.taskOps = make(map[string]string)
	}
	h.taskOps[taskID] = op
	h.tasksMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			h.tasksMu.Lock()
			if h.taskOps[taskID] == op {
				delete(h.taskOps, taskID)
			}
			h.tasksMu.Unlock()
		})
	}, nil
}

func (h *Hub) checkPrivateBotWorkdirAccess(callerBotID, workdir string) error {
	cleanDir := evalCleanPath(workdir)
	if cleanDir == "" {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return nil
	}
	for _, b := range h.cfg.Bots {
		if !b.PrivateSessions || b.ID == callerBotID || strings.TrimSpace(b.Workspace) == "" {
			continue
		}
		if isPathWithinDir(evalCleanPath(b.Workspace), cleanDir) {
			return fmt.Errorf("workdir falls inside private bot %q workspace: %w", b.ID, ErrForbidden)
		}
	}
	return nil
}

func mergeExternalTaskFields(dst *state.BotTask, cur state.BotTask) {
	if cur.LastReadSeq > dst.LastReadSeq {
		dst.LastReadSeq = cur.LastReadSeq
	}
	if cur.Harness != "" && cur.Harness != dst.Harness {
		dst.Harness = cur.Harness
		dst.RuntimeSessionID = cur.RuntimeSessionID
	} else if dst.RuntimeSessionID == "" {
		dst.RuntimeSessionID = cur.RuntimeSessionID
	}
	dst.Model = cur.Model
	dst.PermissionMode = cur.PermissionMode
	dst.WorktreePath = cur.WorktreePath
	dst.WorktreeBranch = cur.WorktreeBranch
	dst.BaseRef = cur.BaseRef
	if dst.CheckpointRef == "" {
		dst.CheckpointRef = cur.CheckpointRef
	}
}

func (h *Hub) registerTaskRunLocked(task state.BotTask, hop int, req TaskSpawnRequest) *activeTaskRun {
	baseCtx := h.taskBaseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	_, cancel := context.WithCancel(baseCtx)
	run := &activeTaskRun{
		taskID: task.ID,
		botID:  task.BotID,
		kind:   task.Kind,
		hop:    hop,
		cancel: cancel,
		done:   make(chan struct{}),
		req:    req,
	}
	if h.taskRuns == nil {
		h.taskRuns = make(map[string]*activeTaskRun)
	}
	h.taskRuns[task.ID] = run
	return run
}

// SendToTask delivers a follow-up message to an existing BotTask while preserving
// its runtimeSessionId (queuing onto an active task or re-activating a finished one).
func (h *Hub) SendToTask(ctx context.Context, taskID, message string) (*state.BotTask, error) {
	return h.SendToTaskWithOptions(ctx, taskID, message, TaskSendOptions{})
}

func (h *Hub) SendToTaskWithOptions(ctx context.Context, taskID, message string, opts TaskSendOptions) (*state.BotTask, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	taskID = strings.TrimSpace(taskID)
	message = strings.TrimSpace(message)
	if taskID == "" {
		return nil, state.ErrTaskNotFound
	}

	var media []state.MessageMedia
	var atts []harness.Attachment
	if len(opts.MediaIDs) > 0 {
		h.inboundAttsMu.Lock()
		for _, id := range opts.MediaIDs {
			if entry, ok := h.inboundAtts[id]; ok {
				media = append(media, entry.media)
				atts = append(atts, entry.att)
			}
		}
		h.inboundAttsMu.Unlock()
	}

	if message == "" && len(atts) == 0 {
		return nil, errors.New("message or attachments is required")
	}

	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if task.Kind != state.TaskKindWorker {
		return nil, fmt.Errorf("cannot send follow-up message to %s task (only worker tasks support follow-ups)", task.Kind)
	}
	if task.Status == state.TaskStatusCancelled {
		return nil, errors.New("cannot send message to cancelled task")
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		if task.Isolation == state.TaskIsolationWorktree || task.Isolation == state.TaskIsolationTempDir {
			return nil, fmt.Errorf("isolation %q is not supported for remote device %q", task.Isolation, task.DeviceID)
		}
		if _, err := h.validateRemoteAgentNode(task.DeviceID); err != nil {
			return nil, err
		}
	}

	callerTaskID := callerTaskIDFromContext(ctx)
	callerBotID := callerBotIDFromContext(ctx)
	hopBotID := callerBotID
	if hopBotID == "" {
		hopBotID = task.BotID
	}
	hop := h.effectiveCallerHop(hopBotID, callerTaskID, 0)

	userEventPayload := func() map[string]any {
		ev := map[string]any{
			"role": "user",
			"text": message,
		}
		if len(media) > 0 {
			ev["media"] = media
		}
		return ev
	}

	// Pre-check isolated workspace directory outside tasksMu so filesystem stat never runs under lock.
	checkedWTPath := ""
	if !isRemoteAgentTask(task.Kind, task.DeviceID) && (task.Isolation == state.TaskIsolationWorktree || task.Isolation == state.TaskIsolationTempDir) {
		if strings.TrimSpace(task.WorktreePath) == "" {
			return nil, errors.New("cannot send follow-up message to task whose isolated workspace was removed")
		}
		if info, statErr := os.Stat(task.WorktreePath); statErr != nil || !info.IsDir() {
			return nil, errors.New("cannot send follow-up message: isolated task workspace is missing")
		}
		checkedWTPath = task.WorktreePath
	}

	for {
		h.tasksMu.Lock()
		if op := h.taskOps[taskID]; op != "" {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("cannot send message while task %s is in progress", op)
		}
		if run, active := h.taskRuns[taskID]; active {
			run.mu.Lock()
			if run.cancelled {
				run.mu.Unlock()
				h.tasksMu.Unlock()
				return nil, errors.New("cannot send message to cancelled task")
			}
			if !run.finishing {
				run.followUps = append(run.followUps, taskFollowUp{Text: message, Attachments: atts})
				run.mu.Unlock()
				h.tasksMu.Unlock()
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, userEventPayload())
				return &task, nil
			}
			waitDone := run.done
			run.mu.Unlock()
			h.tasksMu.Unlock()

			select {
			case <-waitDone:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		// No active run for taskID: atomically re-read, check closed, register run,
		// and mark queued while still holding tasksMu so concurrent SendToTask calls
		// cannot spawn duplicate runBotTask goroutines.
		latest, found, gerr := h.store.GetBotTask(taskID)
		if gerr != nil {
			h.tasksMu.Unlock()
			return nil, gerr
		}
		if !found {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
		}
		if latest.Kind != state.TaskKindWorker {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("cannot send follow-up message to %s task (only worker tasks support follow-ups)", latest.Kind)
		}
		if latest.Status == state.TaskStatusCancelled {
			h.tasksMu.Unlock()
			return nil, errors.New("cannot send message to cancelled task")
		}
		if isRemoteAgentTask(latest.Kind, latest.DeviceID) && (latest.Isolation == state.TaskIsolationWorktree || latest.Isolation == state.TaskIsolationTempDir) {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("isolation %q is not supported for remote device %q", latest.Isolation, latest.DeviceID)
		}
		if !isRemoteAgentTask(latest.Kind, latest.DeviceID) && (latest.Isolation == state.TaskIsolationWorktree || latest.Isolation == state.TaskIsolationTempDir) {
			if strings.TrimSpace(latest.WorktreePath) == "" {
				h.tasksMu.Unlock()
				return nil, errors.New("cannot send follow-up message to task whose isolated workspace was removed")
			}
			if latest.WorktreePath != checkedWTPath {
				wtToCheck := latest.WorktreePath
				h.tasksMu.Unlock()
				if info, statErr := os.Stat(wtToCheck); statErr != nil || !info.IsDir() {
					return nil, errors.New("cannot send follow-up message: isolated task workspace is missing")
				}
				checkedWTPath = wtToCheck
				continue
			}
		}
		if !h.tryAddTask() {
			h.tasksMu.Unlock()
			return nil, ErrHubClosed
		}

		// Clear stale checkpoint_ref via field-scoped update so active/subsequent diffs
		// inspect the live worktree instead of a previous turn's checkpoint.
		if latest.CheckpointRef != "" {
			_ = h.store.UpdateBotTaskCheckpoint(latest.ID, "")
			latest.CheckpointRef = ""
		}
		latest.Status = state.TaskStatusQueued
		latest.Error = ""
		latest.FinishedAt = ""
		latest.InjectedAt = ""
		if uerr := h.store.UpdateBotTask(latest); uerr != nil {
			h.tasksMu.Unlock()
			h.taskWg.Done()
			return nil, uerr
		}

		req := TaskSpawnRequest{
			BotID:          latest.BotID,
			Kind:           latest.Kind,
			Title:          latest.Title,
			Prompt:         message,
			DeviceID:       latest.DeviceID,
			WorkspaceID:    latest.WorkspaceID,
			Isolation:      latest.Isolation,
			RippleID:       latest.RippleID,
			Alias:          latest.Alias,
			Role:           latest.Role,
			GroupName:      latest.GroupName,
			Harness:        latest.Harness,
			Model:          latest.Model,
			PermissionMode: latest.PermissionMode,
			Workdir:        latest.Workdir,
			Delivery:       latest.Delivery,
			Attachments:    atts,
		}
		run := h.registerTaskRunLocked(latest, hop, req)
		h.tasksMu.Unlock()

		_, _ = h.store.AppendBotTaskEvent(latest.ID, latest.BotID, state.TaskEventMessage, userEventPayload())
		_, _ = h.store.AppendBotTaskEvent(latest.ID, latest.BotID, state.TaskEventStatus, map[string]any{
			"status": state.TaskStatusQueued,
		})
		h.notifyDrainState()
		h.broadcast(Event{
			Type:    "task_updated",
			BotID:   latest.BotID,
			Payload: latest,
		})
		go h.runBotTask(run, latest, message, req, true)
		return &latest, nil
	}
}

// UpdateTask patches runtime settings (harness, model, permissionMode) on any sub-bot task.
func (h *Hub) UpdateTask(_ context.Context, taskID string, patch TaskUpdate) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, state.ErrTaskNotFound
	}

	var requestedHarness string
	if patch.Harness != nil {
		requestedHarness = strings.TrimSpace(*patch.Harness)
	}
	var validatedPermMode string
	if patch.PermissionMode != nil {
		rawMode := strings.TrimSpace(*patch.PermissionMode)
		if rawMode != "" {
			norm, err := config.NormalizePermissionMode(rawMode)
			if err != nil || norm == "" {
				return nil, fmt.Errorf("invalid permission mode %q", rawMode)
			}
			validatedPermMode = norm
		}
	}

	h.tasksMu.Lock()
	if op := h.taskOps[taskID]; op != "" {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("cannot update task while %s is in progress", op)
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
	if task.Status == state.TaskStatusCancelled {
		h.tasksMu.Unlock()
		return nil, errors.New("cannot update cancelled task")
	}

	remote := isRemoteAgentTask(task.Kind, task.DeviceID)
	validatedHarness := ""
	if requestedHarness != "" {
		if !remote {
			if _, err := h.registry.Get(requestedHarness); err != nil {
				h.tasksMu.Unlock()
				return nil, fmt.Errorf("harness %q unavailable: %w", requestedHarness, err)
			}
		}
		validatedHarness = requestedHarness
	}

	prevHarness := strings.TrimSpace(task.Harness)
	changedModelOrHarness := false

	if validatedHarness != "" && validatedHarness != prevHarness {
		task.Harness = validatedHarness
		task.RuntimeSessionID = ""
		changedModelOrHarness = true
	}
	if patch.Model != nil {
		m := strings.TrimSpace(*patch.Model)
		if m != strings.TrimSpace(task.Model) {
			task.Model = m
			changedModelOrHarness = true
		}
	}
	if validatedPermMode != "" {
		task.PermissionMode = validatedPermMode
	}
	if changedModelOrHarness && task.Status == state.TaskStatusPausedQuota {
		task.Status = state.TaskStatusWaiting
		task.Error = ""
	}
	if err := h.store.UpdateBotTask(task); err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	h.tasksMu.Unlock()

	if remote && changedModelOrHarness {
		h.evictRemoteBridge(task.ID)
	}

	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status":         task.Status,
		"harness":        task.Harness,
		"model":          task.Model,
		"permissionMode": task.PermissionMode,
	})
	h.broadcast(Event{
		Type:    "task_updated",
		BotID:   task.BotID,
		Payload: task,
	})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	return &task, nil
}

// CancelTask cancels an active or queued BotTask and any pending approvals/questions/takeovers bound to it.
func (h *Hub) CancelTask(taskID string) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)

	var cancelFn context.CancelFunc
	h.tasksMu.Lock()
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	if !ok {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if state.IsTaskTerminalStatus(task.Status) {
		h.tasksMu.Unlock()
		return &task, nil
	}
	if run, exists := h.taskRuns[taskID]; exists {
		run.mu.Lock()
		run.cancelled = true
		cancelFn = run.cancel
		run.mu.Unlock()
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	task.Status = state.TaskStatusCancelled
	if task.FinishedAt == "" {
		task.FinishedAt = now
	}
	_ = h.store.UpdateBotTask(task)
	h.tasksMu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) && h.nodes != nil {
		cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = h.nodes.CancelAgentTask(cctx, task.DeviceID, taskID, "task cancelled")
		ccancel()
		h.removeRemoteBridge(taskID)
	}
	h.CancelApprovalsByTask(taskID)
	h.CancelQuestionsByTask(taskID)
	h.clearTaskSessionAllow(task.BotID, taskID)
	if h.desktop != nil {
		h.desktop.CancelTakeoversByTask(taskID)
	}

	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status": state.TaskStatusCancelled,
	})
	h.broadcast(Event{
		Type:    "task_updated",
		BotID:   task.BotID,
		Payload: task,
	})
	h.broadcast(Event{
		Type:    "task_completed",
		BotID:   task.BotID,
		Payload: task,
	})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	h.notifyTaskWaiters(task.ID)
	return &task, nil
}

// GetTask returns a single persisted BotTask by ID.
func (h *Hub) GetTask(taskID string) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	t, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	return &t, nil
}

// ListTasks returns BotTasks filtered by optional botID, kind, and status.
func (h *Hub) ListTasks(botID string, filter state.TaskListFilter) ([]state.BotTask, error) {
	if strings.TrimSpace(botID) != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
	}
	if h.store == nil {
		return []state.BotTask{}, nil
	}
	return h.store.ListBotTasks(botID, filter)
}

// ListTaskEvents returns sequenced events for taskID with seq > afterSeq.
func (h *Hub) ListTaskEvents(taskID string, afterSeq int64, limit int) ([]state.BotTaskEvent, error) {
	if h.store == nil {
		return []state.BotTaskEvent{}, nil
	}
	if _, ok, err := h.store.GetBotTask(taskID); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	return h.store.ListBotTaskEvents(taskID, afterSeq, limit)
}

// WaitTask blocks until taskID reaches a terminal status or ctx is cancelled.
func (h *Hub) WaitTask(ctx context.Context, taskID string) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	for {
		ch := make(chan struct{})
		h.tasksMu.Lock()
		t, ok, err := h.store.GetBotTask(taskID)
		if err != nil {
			h.tasksMu.Unlock()
			return nil, err
		}
		if !ok {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
		}
		if state.IsTaskTerminalStatus(t.Status) {
			h.tasksMu.Unlock()
			return &t, nil
		}
		if h.taskWaiters == nil {
			h.taskWaiters = make(map[string][]chan struct{})
		}
		h.taskWaiters[taskID] = append(h.taskWaiters[taskID], ch)
		h.tasksMu.Unlock()

		select {
		case <-ch:
		case <-ctx.Done():
			h.removeTaskWaiter(taskID, ch)
			return nil, ctx.Err()
		}
	}
}

func (h *Hub) cancelTasksByBot(botID string) int {
	h.tasksMu.Lock()
	var ids []string
	for id, run := range h.taskRuns {
		if run.botID == botID {
			ids = append(ids, id)
		}
	}
	h.tasksMu.Unlock()
	for _, id := range ids {
		_, _ = h.CancelTask(id)
	}
	return len(ids)
}

func (h *Hub) setTaskWaitingState(taskID, botID, waitingStatus, eventType string, payload any) {
	if h.store == nil || taskID == "" {
		return
	}
	h.tasksMu.Lock()
	if run, ok := h.taskRuns[taskID]; ok && run.isCancelled() {
		h.tasksMu.Unlock()
		return
	}
	t, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || state.IsTaskTerminalStatus(t.Status) {
		h.tasksMu.Unlock()
		return
	}
	t.Status = waitingStatus
	_ = h.store.UpdateBotTask(t)
	h.tasksMu.Unlock()
	if eventType != "" {
		_, _ = h.store.AppendBotTaskEvent(taskID, botID, eventType, payload)
	}
	_, _ = h.store.AppendBotTaskEvent(taskID, botID, state.TaskEventStatus, map[string]any{
		"status": waitingStatus,
	})
	h.broadcast(Event{
		Type:    "task_updated",
		BotID:   botID,
		Payload: t,
	})
}

func (h *Hub) waitTaskRunStopped(taskID string, timeout time.Duration) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return
	}
	h.tasksMu.Lock()
	run := h.taskRuns[taskID]
	h.tasksMu.Unlock()
	if run == nil {
		return
	}
	if timeout <= 0 {
		<-run.done
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-run.done:
	case <-timer.C:
	}
}

func (h *Hub) hasPendingTakeoverForTask(taskID string) bool {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" || h.desktop == nil {
		return false
	}
	for _, item := range h.desktop.ListTakeovers() {
		if item.TaskID == taskID {
			return true
		}
	}
	return false
}

func (h *Hub) restoreTaskRunningState(taskID, botID, fromWaitingStatus string) {
	if h.store == nil || taskID == "" {
		return
	}
	nextStatus := state.TaskStatusRunning
	switch {
	case h.hasPendingApprovalForTask(taskID):
		nextStatus = state.TaskStatusWaitingApproval
	case h.hasPendingQuestionForTask(taskID):
		nextStatus = state.TaskStatusWaitingQuestion
	case h.hasPendingTakeoverForTask(taskID):
		nextStatus = state.TaskStatusWaitingTakeover
	}

	h.tasksMu.Lock()
	if run, ok := h.taskRuns[taskID]; ok && run.isCancelled() {
		h.tasksMu.Unlock()
		return
	}
	t, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || t.Status != fromWaitingStatus || t.Status == nextStatus {
		h.tasksMu.Unlock()
		return
	}
	t.Status = nextStatus
	_ = h.store.UpdateBotTask(t)
	h.tasksMu.Unlock()
	_, _ = h.store.AppendBotTaskEvent(taskID, botID, state.TaskEventStatus, map[string]any{
		"status": nextStatus,
	})
	h.broadcast(Event{
		Type:    "task_updated",
		BotID:   botID,
		Payload: t,
	})
}

// NotifyTaskTakeoverStarted transitions a desktop BotTask into waiting_takeover and logs an event.
func (h *Hub) NotifyTaskTakeoverStarted(taskID, target string) {
	if h.store == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	if t, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
		h.setTaskWaitingState(taskID, t.BotID, state.TaskStatusWaitingTakeover, state.TaskEventTakeover, map[string]any{
			"target": target,
			"state":  "requested",
		})
	}
}

// NotifyTaskTakeoverEnded restores a desktop BotTask from waiting_takeover back to running.
func (h *Hub) NotifyTaskTakeoverEnded(taskID string) {
	if h.store == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	if t, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
		h.restoreTaskRunningState(taskID, t.BotID, state.TaskStatusWaitingTakeover)
	}
}

func (h *Hub) waitForTaskDependencies(ctx context.Context, task state.BotTask) error {
	for _, depID := range task.DependsOn {
		for {
			ch := make(chan struct{})
			h.tasksMu.Lock()
			dep, ok, err := h.store.GetBotTask(depID)
			if err != nil {
				h.tasksMu.Unlock()
				return err
			}
			if !ok {
				h.tasksMu.Unlock()
				return fmt.Errorf("dependency task %s not found", depID)
			}
			switch dep.Status {
			case state.TaskStatusCompleted:
				h.tasksMu.Unlock()
				goto nextDep
			case state.TaskStatusFailed, state.TaskStatusCancelled:
				h.tasksMu.Unlock()
				return fmt.Errorf("dependency task %s %s", depID, dep.Status)
			}
			if h.taskWaiters == nil {
				h.taskWaiters = make(map[string][]chan struct{})
			}
			h.taskWaiters[depID] = append(h.taskWaiters[depID], ch)
			h.tasksMu.Unlock()

			select {
			case <-ch:
			case <-ctx.Done():
				h.removeTaskWaiter(depID, ch)
				return ctx.Err()
			}
		}
	nextDep:
	}
	return nil
}

func (h *Hub) runBotTask(run *activeTaskRun, task state.BotTask, initialPrompt string, req TaskSpawnRequest, isFollowUp bool) {
	defer func() {
		h.tasksMu.Lock()
		if cur, ok := h.taskRuns[task.ID]; ok && cur == run {
			delete(h.taskRuns, task.ID)
		}
		h.tasksMu.Unlock()
		close(run.done)
		h.notifyTaskWaiters(task.ID)
		h.notifyDrainState()
		h.taskWg.Done()
	}()

	baseCtx := h.taskBaseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	taskCtx, cancel := context.WithCancel(baseCtx)
	run.mu.Lock()
	if run.cancelled {
		run.finishing = true
		run.followUps = nil
		run.mu.Unlock()
		cancel()
		h.tasksMu.Lock()
		latest, ok, _ := h.store.GetBotTask(task.ID)
		h.tasksMu.Unlock()
		if ok && latest.Status == state.TaskStatusCancelled {
			run.invokeOnFinished(latest)
			return
		}
		h.finalizeTaskCancelled(&task, run, req)
		return
	}
	oldCancel := run.cancel
	run.cancel = cancel
	run.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	defer cancel()

	if !isFollowUp && len(task.DependsOn) > 0 {
		if err := h.waitForTaskDependencies(taskCtx, task); err != nil {
			dropped := run.markFinishing()
			if run.isCancelled() || errors.Is(err, context.Canceled) {
				h.tasksMu.Lock()
				latest, ok, _ := h.store.GetBotTask(task.ID)
				h.tasksMu.Unlock()
				if ok && latest.Status == state.TaskStatusCancelled {
					run.invokeOnFinished(latest)
					return
				}
				h.finalizeTaskCancelled(&task, run, req)
				return
			}
			errMsg := err.Error()
			if len(dropped) > 0 {
				errMsg = fmt.Sprintf("%s (%d queued follow-up message(s) aborted)", errMsg, len(dropped))
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{
					"error":            errMsg,
					"droppedFollowUps": len(dropped),
				})
			}
			h.finalizeTaskFailed(&task, errMsg, run, req, run.hop)
			return
		}
	}

	prompt := initialPrompt
	turnAttachments := req.Attachments
	turnFollowUp := isFollowUp
	for {
		// Atomically verify the task has not been cancelled before transitioning to running
		// so CancelTask's terminal status can never be resurrected back to running.
		h.tasksMu.Lock()
		latest, hasLatest, _ := h.store.GetBotTask(task.ID)
		alreadyCancelled := (hasLatest && latest.Status == state.TaskStatusCancelled)
		if run.isCancelled() || taskCtx.Err() != nil || alreadyCancelled {
			h.tasksMu.Unlock()
			_ = run.markFinishing()
			if alreadyCancelled {
				h.removeRemoteBridge(task.ID)
				run.invokeOnFinished(latest)
				return
			}
			h.finalizeTaskCancelled(&task, run, req)
			return
		}

		now := time.Now().UTC().Format(time.RFC3339Nano)
		if hasLatest {
			mergeExternalTaskFields(&task, latest)
		}
		task.Status = state.TaskStatusRunning
		if task.StartedAt == "" {
			task.StartedAt = now
		}
		// Clear stale checkpoint_ref while executing so live diff inspects the worktree.
		task.CheckpointRef = ""
		_ = h.store.UpdateBotTask(task)
		h.tasksMu.Unlock()

		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
			"status": state.TaskStatusRunning,
		})
		h.broadcast(Event{
			Type:    "task_updated",
			BotID:   task.BotID,
			Payload: task,
		})

		turnStartedAt := time.Now().UTC()
		started := time.Now()
		effectiveTurnPrompt := prompt
		if task.RippleID != "" {
			if handoff := h.takePendingRippleBrief(task.ID); handoff != "" {
				effectiveTurnPrompt = handoff + "\n\n" + prompt
			}
		}
		res, err := h.executeBotTaskTurn(taskCtx, &task, effectiveTurnPrompt, turnAttachments, req, run.hop, turnFollowUp)
		elapsedMs := time.Since(started).Milliseconds()

		var turnCost float64
		if res != nil {
			if res.SessionID != "" {
				task.RuntimeSessionID = res.SessionID
			}
			if len(res.Tools) > 0 {
				task.Tools = append(task.Tools, res.Tools...)
			}
			dur := res.DurationMs
			if dur <= 0 {
				dur = elapsedMs
			}
			task.DurationMs += dur
			turnCost = res.Usage.CostUSD
			task.CostUSD = roundCost(task.CostUSD + turnCost)
			task.InputTokens += res.Usage.InputTokens
			task.OutputTokens += res.Usage.OutputTokens
			if strings.TrimSpace(res.Text) != "" || err == nil {
				task.Output = res.Text
			}
		} else if err != nil {
			task.DurationMs += elapsedMs
		}
		if task.RippleID != "" && h.store != nil {
			_ = h.store.IncrementRippleStats(task.RippleID, 1, turnCost)
		}

		h.tasksMu.Lock()
		latestAfter, hasLatestAfter, _ := h.store.GetBotTask(task.ID)
		dbCancelled := hasLatestAfter && latestAfter.Status == state.TaskStatusCancelled
		if run.isCancelled() || errors.Is(taskCtx.Err(), context.Canceled) || dbCancelled {
			if hasLatestAfter {
				mergeExternalTaskFields(&task, latestAfter)
			}
			task.Status = state.TaskStatusCancelled
			if dbCancelled && latestAfter.FinishedAt != "" {
				task.FinishedAt = latestAfter.FinishedAt
			} else if task.FinishedAt == "" {
				task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
			_ = h.store.UpdateBotTask(task)
			h.tasksMu.Unlock()
			_ = run.markFinishing()
			if dbCancelled {
				h.removeRemoteBridge(task.ID)
				if task.RippleID != "" {
					h.broadcastRippleUpdated(task.RippleID)
				}
				run.invokeOnFinished(task)
				return
			}
			h.finalizeTaskCancelled(&task, run, req)
			return
		}
		h.tasksMu.Unlock()

		if err != nil {
			dropped := run.markFinishing()
			errMsg := err.Error()
			if len(dropped) > 0 {
				errMsg = fmt.Sprintf("%s (%d queued follow-up message(s) aborted)", errMsg, len(dropped))
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{
					"error":            errMsg,
					"droppedFollowUps": len(dropped),
				})
			}
			if task.RippleID != "" && isRippleQuotaError(err) {
				h.pauseRippleTaskForQuota(&task, errMsg)
				return
			}
			h.finalizeTaskFailed(&task, errMsg, run, req, run.hop)
			if task.RippleID != "" {
				h.notifyRippleWorkerFailed(task, errMsg)
			}
			return
		}

		if res != nil {
			_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, map[string]any{
				"role":             "assistant",
				"text":             res.Text,
				"runtimeSessionId": task.RuntimeSessionID,
			})
			if task.RippleID != "" {
				h.maybeAutoPostRippleWorkerOutput(task, res.Text, turnStartedAt)
			}
		}

		run.mu.Lock()
		if len(run.followUps) > 0 {
			nextFU := run.followUps[0]
			run.followUps = run.followUps[1:]
			prompt = nextFU.Text
			turnAttachments = nextFU.Attachments
			turnFollowUp = true
			run.mu.Unlock()
			h.tasksMu.Lock()
			if cur, ok, _ := h.store.GetBotTask(task.ID); ok {
				if cur.Status != state.TaskStatusCancelled {
					mergeExternalTaskFields(&task, cur)
					task.CheckpointRef = ""
					_ = h.store.UpdateBotTask(task)
				}
			} else {
				task.CheckpointRef = ""
				_ = h.store.UpdateBotTask(task)
			}
			h.tasksMu.Unlock()
			continue
		}
		run.finishing = true
		run.mu.Unlock()
		break
	}

	h.tasksMu.Lock()
	cur, hasCur, _ := h.store.GetBotTask(task.ID)
	if (hasCur && cur.Status == state.TaskStatusCancelled) || run.isCancelled() {
		if hasCur {
			mergeExternalTaskFields(&task, cur)
		}
		task.Status = state.TaskStatusCancelled
		if hasCur && cur.FinishedAt != "" {
			task.FinishedAt = cur.FinishedAt
		} else if task.FinishedAt == "" {
			task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
		_ = h.store.UpdateBotTask(task)
		h.tasksMu.Unlock()
		h.removeRemoteBridge(task.ID)
		if task.RippleID != "" {
			h.broadcastRippleUpdated(task.RippleID)
		}
		run.invokeOnFinished(task)
		return
	}
	if hasCur {
		mergeExternalTaskFields(&task, cur)
	}
	if task.RippleID != "" && h.shouldRippleMemberWait(task.RippleID) {
		task.Status = state.TaskStatusWaiting
		task.Error = ""
		_ = h.store.UpdateBotTask(task)
		h.tasksMu.Unlock()
		if isRemoteAgentTask(task.Kind, task.DeviceID) {
			h.markRemoteBridgeIdle(task.ID)
		}
		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
			"status": state.TaskStatusWaiting,
		})
		h.broadcast(Event{
			Type:    "task_updated",
			BotID:   task.BotID,
			Payload: task,
		})
		h.broadcastRippleUpdated(task.RippleID)
		run.invokeOnFinished(task)
		return
	}
	task.Status = state.TaskStatusCompleted
	task.Error = ""
	task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	_ = h.store.UpdateBotTask(task)
	h.tasksMu.Unlock()

	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		if task.Kind != state.TaskKindWorker {
			h.removeRemoteBridge(task.ID)
		} else {
			h.markRemoteBridgeIdle(task.ID)
		}
	}

	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status": state.TaskStatusCompleted,
	})
	h.broadcast(Event{
		Type:    "task_completed",
		BotID:   task.BotID,
		Payload: task,
	})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	if !req.ManagedDelivery {
		h.deliverTaskResult(task, run.hop)
	}
	run.invokeOnFinished(task)
}

func (h *Hub) finalizeTaskCancelled(task *state.BotTask, run *activeTaskRun, req TaskSpawnRequest) {
	h.removeRemoteBridge(task.ID)
	h.tasksMu.Lock()
	if cur, ok, _ := h.store.GetBotTask(task.ID); ok {
		mergeExternalTaskFields(task, cur)
	}
	task.Status = state.TaskStatusCancelled
	if task.FinishedAt == "" {
		task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	_ = h.store.UpdateBotTask(*task)
	h.tasksMu.Unlock()
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status": state.TaskStatusCancelled,
	})
	h.broadcast(Event{
		Type:    "task_updated",
		BotID:   task.BotID,
		Payload: *task,
	})
	h.broadcast(Event{
		Type:    "task_completed",
		BotID:   task.BotID,
		Payload: *task,
	})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	if run != nil {
		run.invokeOnFinished(*task)
	} else if req.OnFinished != nil {
		req.OnFinished(*task)
	}
}

func (h *Hub) finalizeTaskFailed(task *state.BotTask, errMsg string, run *activeTaskRun, req TaskSpawnRequest, hop int) {
	h.removeRemoteBridge(task.ID)
	h.tasksMu.Lock()
	if cur, ok, _ := h.store.GetBotTask(task.ID); ok {
		if cur.Status == state.TaskStatusCancelled {
			h.tasksMu.Unlock()
			if run != nil {
				run.invokeOnFinished(cur)
			} else if req.OnFinished != nil {
				req.OnFinished(cur)
			}
			return
		}
		mergeExternalTaskFields(task, cur)
	}
	task.Status = state.TaskStatusFailed
	task.Error = errMsg
	task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	_ = h.store.UpdateBotTask(*task)
	h.tasksMu.Unlock()
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{
		"error": errMsg,
	})
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status": state.TaskStatusFailed,
		"error":  errMsg,
	})
	h.broadcast(Event{
		Type:    "task_completed",
		BotID:   task.BotID,
		Payload: *task,
	})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	if !req.ManagedDelivery {
		h.deliverTaskResult(*task, hop)
	}
	if run != nil {
		run.invokeOnFinished(*task)
	} else if req.OnFinished != nil {
		req.OnFinished(*task)
	}
}

func (h *Hub) executeBotTaskTurn(ctx context.Context, task *state.BotTask, prompt string, attachments []harness.Attachment, req TaskSpawnRequest, hop int, isFollowUp bool) (*harness.TurnResult, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[task.BotID]
	var bot config.BotConfig
	var hubURL string
	var cfgPath string
	var mcpCmd []string
	if ok {
		bot = lane.bot
		hubURL = h.cfg.HTTP.BaseURL()
		cfgPath = h.cfg.ConfigPath
		mcpCmd = config.MCPCommand(h.cfg, bot.ID)
	}
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", task.BotID, ErrBotNotFound)
	}

	if hk := strings.TrimSpace(task.Harness); hk != "" && hk != bot.Harness {
		bot.Harness = hk
		if strings.TrimSpace(task.Model) == "" && bot.ModelInherited {
			h.lanesMu.RLock()
			bot.Model = h.cfg.DefaultModelFor(bot.Harness)
			h.lanesMu.RUnlock()
		}
	}
	if m := strings.TrimSpace(task.Model); m != "" {
		bot.Model = m
		bot.ModelInherited = false
	}
	if req.TimeoutSec > 0 {
		bot.TimeoutSec = req.TimeoutSec
	}
	permMode := bot.EffectivePermissionMode()
	if norm, err := config.NormalizePermissionMode(task.PermissionMode); err == nil && norm != "" {
		permMode = norm
		bot.PermissionMode = norm
		bot.AutoApprove = nil
	}

	// Track active worker/task hop depth server-side so MessageBot / MessageBotAsync
	// cannot bypass MaxBotHopDepth even when MCP runs in a shared long-lived process.
	h.recordTaskHop(bot.ID, task.ID, hop)
	defer h.clearTaskHop(bot.ID, task.ID)

	role := strings.TrimSpace(req.MCPRole)
	isComputerUse := strings.EqualFold(role, "computer_use")
	// Task workers, desktop computer-use workers, and routines are never allowed to
	// self-approve tool permission prompts; only the parent bot's main coordinator
	// lane can approve child tasks when CoordinatorCanApprove is enabled.
	canApprove := false
	scopedTok := h.IssueScopedToken(ScopedTokenClaims{
		BotID:      bot.ID,
		TaskID:     task.ID,
		DeviceID:   strings.TrimSpace(task.DeviceID),
		Role:       role,
		CanApprove: canApprove,
	})
	defer h.RevokeScopedToken(scopedTok)

	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		remoteEnv := make(map[string]string, len(req.ExtraEnv)+10)
		for k, v := range req.ExtraEnv {
			if k != "" && v != "" {
				remoteEnv[k] = v
			}
		}
		remoteEnv["PEBBLE_HOP"] = strconv.Itoa(hop)
		if task.ID != "" {
			remoteEnv["PEBBLE_TASK_ID"] = task.ID
		}
		if task.Kind != "" {
			remoteEnv["PEBBLE_TASK_KIND"] = task.Kind
		}
		if task.RippleID != "" {
			remoteEnv["PEBBLE_RIPPLE_ID"] = task.RippleID
			if task.Alias != "" {
				remoteEnv["PEBBLE_RIPPLE_ALIAS"] = task.Alias
			}
			if task.Role != "" {
				remoteEnv["PEBBLE_RIPPLE_ROLE"] = task.Role
			}
		}
		if scopedTok != "" {
			remoteEnv["PEBBLE_API_TOKEN"] = scopedTok
		}
		if role != "" {
			remoteEnv["PEBBLE_MCP_ROLE"] = role
		}
		delete(remoteEnv, "PEBBLE_COORDINATOR_CAN_APPROVE")
		return h.executeRemoteBotTaskTurn(ctx, task, bot, permMode, hubURL, remoteEnv, prompt, req, isFollowUp)
	}

	origBotWorkspace := bot.Workspace
	bot.Workspace = h.effectiveTaskExecDir(*task, bot.Workspace)

	runner, err := h.registry.Get(bot.Harness)
	if err != nil {
		return nil, err
	}

	h.activeEphemeralMu.Lock()
	h.activeEphemeral[bot.Harness]++
	h.activeEphemeralMu.Unlock()
	defer func() {
		h.activeEphemeralMu.Lock()
		if h.activeEphemeral[bot.Harness] > 0 {
			h.activeEphemeral[bot.Harness]--
		}
		h.activeEphemeralMu.Unlock()
		h.flushPendingReload(bot.Harness)
	}()

	platPath := h.platformInstructionsPath()
	effectivePrompt := prompt
	if bot.Harness == "dsh" && platPath != "" {
		if raw, err := os.ReadFile(platPath); err == nil && len(raw) > 0 {
			effectivePrompt = strings.TrimSpace(string(raw)) + "\n\n" + prompt
		}
	}

	extraEnv := make(map[string]string, len(req.ExtraEnv)+14)
	for k, v := range h.botBrowserEnv(bot) {
		if k != "" && v != "" {
			extraEnv[k] = v
		}
	}
	for k, v := range req.ExtraEnv {
		if k != "" && v != "" {
			extraEnv[k] = v
		}
	}
	extraEnv["PEBBLE_URL"] = hubURL
	extraEnv["PEBBLE_BOT_ID"] = bot.ID
	extraEnv["PEBBLE_HOP"] = strconv.Itoa(hop)
	extraEnv["PEBBLE_TASK_ID"] = task.ID
	extraEnv["PEBBLE_TASK_KIND"] = task.Kind
	extraEnv["PEBBLE_DEVICE_ID"] = task.DeviceID
	if task.RippleID != "" {
		extraEnv["PEBBLE_RIPPLE_ID"] = task.RippleID
		if task.Alias != "" {
			extraEnv["PEBBLE_RIPPLE_ALIAS"] = task.Alias
		}
		if task.Role != "" {
			extraEnv["PEBBLE_RIPPLE_ROLE"] = task.Role
		}
	}
	if cfgPath != "" && !isComputerUse {
		extraEnv["PEBBLE_CONFIG"] = cfgPath
	} else {
		delete(extraEnv, "PEBBLE_CONFIG")
	}
	var mcpEnv map[string]string
	if scopedTok != "" {
		extraEnv["PEBBLE_API_TOKEN"] = scopedTok
		mcpEnv = map[string]string{"PEBBLE_API_TOKEN": scopedTok}
	}
	if role != "" {
		extraEnv["PEBBLE_MCP_ROLE"] = role
		if mcpEnv == nil {
			mcpEnv = make(map[string]string, 1)
		}
		mcpEnv["PEBBLE_MCP_ROLE"] = role
	}
	if mcpEnv == nil {
		mcpEnv = make(map[string]string, 4)
	}
	mcpEnv["PEBBLE_TASK_ID"] = task.ID
	mcpEnv["PEBBLE_TASK_KIND"] = task.Kind
	mcpEnv["PEBBLE_DEVICE_ID"] = task.DeviceID
	if task.RippleID != "" {
		mcpEnv["PEBBLE_RIPPLE_ID"] = task.RippleID
		if task.Alias != "" {
			mcpEnv["PEBBLE_RIPPLE_ALIAS"] = task.Alias
		}
		if task.Role != "" {
			mcpEnv["PEBBLE_RIPPLE_ROLE"] = task.Role
		}
	}
	delete(extraEnv, "PEBBLE_COORDINATOR_CAN_APPROVE")

	var toolMu sync.Mutex
	var toolOrder []string
	toolCounts := make(map[string]int)

	ephemeral := task.Kind != state.TaskKindWorker
	sessionID := ""
	if !ephemeral {
		sessionID = task.RuntimeSessionID
	}

	var onQuestion func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)
	var onPermission func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error)
	if task.Kind != state.TaskKindRoutine {
		onQuestion = func(qCtx context.Context, qReq harness.QuestionRequest) (harness.QuestionResponse, error) {
			return h.AskQuestionForTask(qCtx, bot, task.ID, task.DeviceID, qReq)
		}
		onPermission = func(pCtx context.Context, pReq harness.PermissionRequest) (harness.PermissionResponse, error) {
			return h.RequestApprovalForTask(pCtx, bot, task.ID, task.DeviceID, permMode, pReq)
		}
	}

	turnCtx := ctx
	var turnCancel context.CancelFunc
	if req.TimeoutSec > 0 && (permMode == config.PermissionModeAuto || task.Kind == state.TaskKindRoutine) {
		turnCtx, turnCancel = context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
	} else {
		turnCtx, turnCancel = context.WithCancel(ctx)
	}
	defer turnCancel()

	// Always run task turns unpooled (NoPool: true) so concurrent TaskKindWorker
	// executions never share or evict/SIGKILL the bot's main-lane pooled harness
	// process while still honoring SessionID persistence across SendToTask calls.
	res, err := runner.RunTurn(turnCtx, harness.RunOptions{
		Bot:                      bot,
		Prompt:                   effectivePrompt,
		Attachments:              attachments,
		SessionID:                sessionID,
		Ephemeral:                ephemeral,
		NoPool:                   true,
		PermissionMode:           permMode,
		PlatformInstructionsPath: platPath,
		ConfigWorkspace:          origBotWorkspace,
		MCPCommand:               mcpCmd,
		MCPEnv:                   mcpEnv,
		ExtraEnv:                 extraEnv,
		OnText: func(chunk string) {
			if chunk != "" {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventChunk, map[string]any{
					"chunk": chunk,
				})
				h.broadcast(Event{
					Type:  "task_chunk",
					BotID: task.BotID,
					Payload: map[string]any{
						"taskId": task.ID,
						"botId":  task.BotID,
						"kind":   task.Kind,
						"chunk":  chunk,
					},
				})
			}
			if req.OnText != nil {
				req.OnText(chunk)
			}
		},
		OnQuestion:   onQuestion,
		OnPermission: onPermission,
		OnToolUse: func(toolName string) {
			if toolName != "" {
				toolMu.Lock()
				if toolCounts[toolName] == 0 {
					toolOrder = append(toolOrder, toolName)
				}
				toolCounts[toolName]++
				toolMu.Unlock()
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventToolUse, map[string]any{
					"tool": toolName,
				})
				h.broadcast(Event{
					Type:  "task_tool_use",
					BotID: task.BotID,
					Payload: map[string]any{
						"taskId": task.ID,
						"botId":  task.BotID,
						"kind":   task.Kind,
						"tool":   toolName,
					},
				})
			}
			if req.OnToolUse != nil {
				req.OnToolUse(toolName)
			}
		},
	})
	toolMu.Lock()
	tools := formatToolCounts(toolOrder, toolCounts)
	toolMu.Unlock()
	if res != nil && len(res.Tools) == 0 && len(tools) > 0 {
		res.Tools = tools
	}
	// Always capture checkpoint even when the turn failed or was cancelled so
	// current-isolation rollback and post-cancel diff inspection still work.
	ckptTimeout := 10 * time.Second
	if h.isClosed() {
		ckptTimeout = 2 * time.Second
	}
	ckptCtx, ckptCancel := detachedGitContext(ctx, ckptTimeout)
	_ = h.captureTaskCheckpoint(ckptCtx, task)
	ckptCancel()
	return res, err
}

func (h *Hub) deliverTaskResult(task state.BotTask, hop int) {
	label := strings.TrimSpace(task.Title)
	if label == "" {
		label = task.ID
	}

	switch task.Delivery {
	case state.TaskDeliverySilent:
		return

	case state.TaskDeliveryReceipt:
		var text string
		if task.Status == state.TaskStatusCompleted {
			text = strings.TrimSpace(task.Output)
		} else if task.Status == state.TaskStatusFailed {
			text = fmt.Sprintf("Task failed: %s", task.Error)
		}
		if text == "" {
			return
		}
		var sessID string
		var turn int
		if h.store != nil {
			if rec, ok := h.store.Get(task.BotID); ok {
				sessID = rec.ID
				turn = rec.TurnCount
			}
		}
		h.appendMessage(state.ChatMessage{
			BotID:        task.BotID,
			SessionID:    sessID,
			Turn:         turn,
			Role:         "assistant",
			From:         "task:" + label,
			Text:         text,
			Tools:        task.Tools,
			DurationMs:   task.DurationMs,
			CostUSD:      task.CostUSD,
			InputTokens:  task.InputTokens,
			OutputTokens: task.OutputTokens,
		})

	case state.TaskDeliveryWake:
		var summary string
		if task.Status == state.TaskStatusCompleted {
			body := strings.TrimSpace(task.Output)
			if body == "" {
				body = "(no output)"
			}
			summary = fmt.Sprintf("[Task completed: %s (id=%s, kind=%s)]\n%s", label, task.ID, task.Kind, body)
		} else {
			summary = fmt.Sprintf("[Task failed: %s (id=%s, kind=%s)]\nError: %s", label, task.ID, task.Kind, task.Error)
			if body := strings.TrimSpace(task.Output); body != "" {
				summary += "\nOutput:\n" + body
			}
		}

		if hop >= MaxBotHopDepth {
			log.Printf("[tasks] hop limit reached (%d) waking bot=%s from task=%s; recording receipt instead", MaxBotHopDepth, task.BotID, task.ID)
			var sessID string
			var turn int
			if h.store != nil {
				if rec, ok := h.store.Get(task.BotID); ok {
					sessID = rec.ID
					turn = rec.TurnCount
				}
			}
			h.appendMessage(state.ChatMessage{
				BotID:     task.BotID,
				SessionID: sessID,
				Turn:      turn,
				Role:      "system",
				From:      "system",
				Text:      summary,
			})
			return
		}

		if h.IsDraining() {
			// Preserve completed task output as a pending receipt so the next
			// turn after restart receives it without starting a new turn mid-drain.
			task.Delivery = state.TaskDeliveryReceipt
			if h.store != nil {
				_ = h.store.UpdateBotTask(task)
			}
			return
		}

		if !h.tryAddTask() {
			return
		}
		go func(t state.BotTask, msg string, nextHop int) {
			defer h.taskWg.Done()
			ctx := h.taskBaseCtx
			if ctx == nil {
				ctx = context.Background()
			}
			if _, err := h.Send(ctx, t.BotID, msg, SendOptions{
				Source: "task:" + t.ID,
				Hop:    nextHop,
			}); err != nil {
				if !errors.Is(err, context.Canceled) {
					log.Printf("[tasks] wake bot=%s for task=%s failed: %v", t.BotID, t.ID, err)
				}
				return
			}
			if h.store != nil {
				_ = h.store.MarkReceiptsInjected([]string{t.ID})
			}
		}(task, summary, hop+1)
	}
}

func roundCost(v float64) float64 {
	return float64(int64(v*1e6+0.5)) / 1e6
}
