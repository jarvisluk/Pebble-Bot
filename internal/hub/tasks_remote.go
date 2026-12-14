package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxIdleRemoteBridges = 64

type remoteTaskBridge struct {
	mu                sync.Mutex
	taskID            string
	bot               config.BotConfig
	permMode          string
	nodeID            string
	activeDispatchSeq int64
	sawNodeStart      bool
	idleAt            time.Time
	queue             []node.AgentEvent
	notifyCh          chan struct{}
}

func newRemoteTaskBridge(taskID, nodeID string, bot config.BotConfig, permMode string, dispatchSeq int64) *remoteTaskBridge {
	return &remoteTaskBridge{
		taskID:            taskID,
		nodeID:            nodeID,
		bot:               bot,
		permMode:          permMode,
		activeDispatchSeq: dispatchSeq,
		notifyCh:          make(chan struct{}, 1),
	}
}

func (b *remoteTaskBridge) setTurnContext(bot config.BotConfig, permMode string, dispatchSeq int64) {
	b.mu.Lock()
	b.bot = bot
	b.permMode = permMode
	b.activeDispatchSeq = dispatchSeq
	b.idleAt = time.Time{}
	b.queue = nil
	b.mu.Unlock()
	select {
	case <-b.notifyCh:
	default:
	}
}

func (b *remoteTaskBridge) pushEvent(evt node.AgentEvent) {
	b.mu.Lock()
	if b.activeDispatchSeq > 0 && evt.DispatchSeq > 0 && evt.DispatchSeq != b.activeDispatchSeq {
		activeSeq := b.activeDispatchSeq
		b.mu.Unlock()
		log.Printf("[tasks] dropping stale remote event task=%s type=%s eventSeq=%d activeSeq=%d", b.taskID, evt.Type, evt.DispatchSeq, activeSeq)
		return
	}
	if evt.Type == node.AgentEventStatus || evt.Type == node.AgentEventChunk ||
		evt.Type == node.AgentEventToolUse || evt.Type == node.AgentEventDone {
		b.sawNodeStart = true
	}
	b.queue = append(b.queue, evt)
	b.mu.Unlock()
	select {
	case b.notifyCh <- struct{}{}:
	default:
	}
}

func (b *remoteTaskBridge) popEvents() []node.AgentEvent {
	b.mu.Lock()
	if len(b.queue) == 0 {
		b.mu.Unlock()
		return nil
	}
	out := b.queue
	b.queue = nil
	b.mu.Unlock()
	return out
}

func (b *remoteTaskBridge) hasStartedOnNode() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sawNodeStart
}

func (b *remoteTaskBridge) markStartedOnNode() {
	b.mu.Lock()
	b.sawNodeStart = true
	b.mu.Unlock()
}

func (b *remoteTaskBridge) snapshotBot() (config.BotConfig, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bot, b.permMode
}

func isRemoteAgentTask(kind, deviceID string) bool {
	if kind == state.TaskKindDesktop {
		return false
	}
	id := strings.TrimSpace(deviceID)
	return id != "" && !strings.EqualFold(id, "local")
}

func (h *Hub) validateRemoteAgentNode(deviceID string) (node.NodeInfo, error) {
	id := strings.TrimSpace(deviceID)
	if id == "" || strings.EqualFold(id, "local") {
		return node.NodeInfo{}, nil
	}
	if h.MeshNode() != nil {
		if peerID, ok := h.ResolveDeviceMeshPeer(id); ok {
			if h.isMeshPeerRevoked(peerID) {
				return node.NodeInfo{}, fmt.Errorf("remote device %q mesh peer is revoked", id)
			}
			if h.nodes != nil {
				if info, found := h.nodes.Get(id); found {
					if !info.Connected || info.Reconnecting {
						return node.NodeInfo{}, fmt.Errorf("remote device %q is offline", id)
					}
					if protocol.EffectivePriorityTier(info.PriorityTier) == protocol.PeerPriorityClientOnly {
						return node.NodeInfo{}, fmt.Errorf("remote device %q has priorityTier %q and cannot run agent tasks", id, protocol.PeerPriorityClientOnly)
					}
					if !slices.Contains(info.Permissions, node.PermAgent) {
						return node.NodeInfo{}, fmt.Errorf("remote device %q does not have %q permission enabled", id, node.PermLabel(node.PermAgent))
					}
					return info, nil
				}
			}
			return node.NodeInfo{
				ID:           id,
				Name:         id,
				Connected:    true,
				Transport:    "mesh",
				PriorityTier: protocol.PeerPriorityStandard,
				Permissions:  []string{node.PermAgent, node.PermExec, node.PermFiles},
				MeshPeerID:   peerID.String(),
			}, nil
		}
	}
	if h.nodes == nil {
		return node.NodeInfo{}, fmt.Errorf("remote device %q is unavailable", id)
	}
	info, ok := h.nodes.Get(id)
	if !ok {
		return node.NodeInfo{}, fmt.Errorf("remote device %q not found", id)
	}
	if !info.Connected || info.Reconnecting {
		return node.NodeInfo{}, fmt.Errorf("remote device %q is offline", id)
	}
	if info.Transport != "" && info.Transport != "ws" && info.Transport != "mesh" {
		return node.NodeInfo{}, fmt.Errorf("remote device %q is not connected over WebSocket", id)
	}
	if protocol.EffectivePriorityTier(info.PriorityTier) == protocol.PeerPriorityClientOnly {
		return node.NodeInfo{}, fmt.Errorf("remote device %q has priorityTier %q and cannot run agent tasks", id, protocol.PeerPriorityClientOnly)
	}
	if !slices.Contains(info.Permissions, node.PermAgent) {
		return node.NodeInfo{}, fmt.Errorf("remote device %q does not have %q permission enabled", id, node.PermLabel(node.PermAgent))
	}
	return info, nil
}

func (h *Hub) getOrCreateRemoteBridge(taskID, nodeID string, bot config.BotConfig, permMode string, dispatchSeq int64) (*remoteTaskBridge, bool) {
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	if h.remoteTasks == nil {
		h.remoteTasks = make(map[string]*remoteTaskBridge)
	}
	if b, ok := h.remoteTasks[taskID]; ok && b.nodeID == nodeID {
		prevBot, _ := b.snapshotBot()
		if prevBot.Harness == bot.Harness && prevBot.Model == bot.Model {
			b.setTurnContext(bot, permMode, dispatchSeq)
			return b, true
		}
	}
	b := newRemoteTaskBridge(taskID, nodeID, bot, permMode, dispatchSeq)
	h.remoteTasks[taskID] = b
	return b, false
}

func (h *Hub) removeRemoteBridge(taskID string) {
	var nodeID string
	h.tasksMu.Lock()
	if b, ok := h.remoteTasks[taskID]; ok && b != nil {
		nodeID = b.nodeID
	}
	delete(h.remoteTasks, taskID)
	h.tasksMu.Unlock()
	h.evictRemoteExecutorTask(nodeID, taskID)
	if h.nodes != nil {
		h.nodes.RemoveAgentTask(taskID)
	}
}

func (h *Hub) evictRemoteBridge(taskID string) {
	h.removeRemoteBridge(taskID)
}

func (h *Hub) markRemoteBridgeIdle(taskID string) {
	now := time.Now()
	var evicted []string
	h.tasksMu.Lock()
	if b, ok := h.remoteTasks[taskID]; ok {
		b.mu.Lock()
		b.idleAt = now
		b.mu.Unlock()
	}
	type idleEntry struct {
		id     string
		idleAt time.Time
	}
	var idleList []idleEntry
	for tid, b := range h.remoteTasks {
		if _, running := h.taskRuns[tid]; running {
			continue
		}
		b.mu.Lock()
		at := b.idleAt
		b.mu.Unlock()
		if !at.IsZero() {
			idleList = append(idleList, idleEntry{id: tid, idleAt: at})
		}
	}
	if len(idleList) > maxIdleRemoteBridges {
		slices.SortFunc(idleList, func(a, b idleEntry) int {
			if a.idleAt.Before(b.idleAt) {
				return -1
			}
			if a.idleAt.After(b.idleAt) {
				return 1
			}
			return strings.Compare(a.id, b.id)
		})
		drop := len(idleList) - maxIdleRemoteBridges
		for i := 0; i < drop; i++ {
			delete(h.remoteTasks, idleList[i].id)
			evicted = append(evicted, idleList[i].id)
		}
	}
	h.tasksMu.Unlock()
	for _, tid := range evicted {
		h.evictRemoteExecutorTask("", tid)
	}
	if h.nodes != nil {
		for _, tid := range evicted {
			h.nodes.RemoveAgentTask(tid)
		}
	}
}

func (h *Hub) buildRemoteContextSummary(bot config.BotConfig, isComputerUse bool) string {
	// Never prepend parent bot AGENTS.md or Description into scoped remote worker/Ripple tasks;
	// keep only non-private shared user preferences when appropriate.
	if isComputerUse || bot.PrivateSessions {
		return ""
	}
	if userMD := truncateRunesSummary(h.SharedUserMD(), 1000); userMD != "" {
		return "User Preferences (_shared/USER.md):\n" + userMD
	}
	return ""
}

func truncateRunesSummary(s string, max int) string {
	s = strings.TrimSpace(s)
	if s == "" || max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

func normalizeRemoteAgentError(errMsg string) string {
	msg := strings.TrimSpace(errMsg)
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "remote device node disconnected") ||
		strings.Contains(lower, "remote device node offline") ||
		strings.Contains(lower, "remote device offline") {
		return "remote device offline"
	}
	if msg == "" {
		return "remote task failed"
	}
	return msg
}

func (h *Hub) executeRemoteBotTaskTurn(
	ctx context.Context,
	task *state.BotTask,
	bot config.BotConfig,
	permMode string,
	hubURL string,
	extraEnv map[string]string,
	prompt string,
	attachments []harness.Attachment,
	req TaskSpawnRequest,
	isFollowUp bool,
	dispatchSeq int64,
	excludeEventSeqs map[int64]bool,
) (*harness.TurnResult, error) {
	brainNodeID := strings.TrimSpace(task.DeviceID)
	placementRec, hasPlacement := h.getTaskPlacementRecord(task.ID)
	if hasPlacement && !placementRec.Decision.BrainIsLocal && strings.TrimSpace(placementRec.Decision.BrainPeerID) != "" {
		brainNodeID = strings.TrimSpace(placementRec.Decision.BrainPeerID)
	}
	if _, err := h.validateRemoteAgentNode(brainNodeID); err != nil {
		return nil, err
	}

	bridge, existed := h.getOrCreateRemoteBridge(task.ID, brainNodeID, bot, permMode, dispatchSeq)
	remoteExec := h.remoteExecutorForExecution(brainNodeID)
	if !existed || !bridge.hasStartedOnNode() {
		if tracker, ok := remoteExec.(meshRemoteTaskTracker); ok {
			tracker.EvictTask(task.ID)
		}
	}

	turnCtx, pauseGroup := harness.WithTurnTimeoutPauseGroup(ctx)
	var turnCancel context.CancelFunc
	if req.TimeoutSec > 0 && (permMode == config.PermissionModeAuto || task.Kind == state.TaskKindRoutine) {
		turnCtx, turnCancel = harness.NewPausableTimeout(turnCtx, time.Duration(req.TimeoutSec)*time.Second)
	} else {
		turnCtx, turnCancel = context.WithCancel(turnCtx)
	}
	defer turnCancel()
	activeRun := h.lookupTaskRun(task.ID)
	if activeRun != nil {
		activeRun.setActivePauseGroup(pauseGroup)
		defer activeRun.setActivePauseGroup(nil)
		activeRun.clearPendingSteerEvents()
		for seq := range excludeEventSeqs {
			activeRun.addPendingSteerEvent(seq)
		}
	}

	isComputerUse := strings.EqualFold(strings.TrimSpace(req.MCPRole), "computer_use") ||
		strings.EqualFold(strings.TrimSpace(extraEnv["PEBBLE_MCP_ROLE"]), "computer_use")
	var sysPromptParts []string
	if !isComputerUse && task != nil {
		if plat := strings.TrimSpace(subtaskPlatformInstructions(*task)); plat != "" {
			sysPromptParts = append(sysPromptParts, plat)
		}
	}
	if hasPlacement && placementRec.Decision.IsSplit() {
		if splitInstr := strings.TrimSpace(buildSplitPlacementInstructions(placementRec)); splitInstr != "" {
			sysPromptParts = append(sysPromptParts, splitInstr)
		}
	}
	sysPromptAppend := strings.Join(sysPromptParts, "\n\n")

	contextSummary := ""
	if !isFollowUp && strings.TrimSpace(task.RuntimeSessionID) == "" {
		contextSummary = h.buildRemoteContextSummary(bot, isComputerUse)
		if pid := strings.TrimSpace(req.ProjectID); pid != "" {
			projNote := fmt.Sprintf("Synced Project: %s", pid)
			if ref := strings.TrimSpace(req.FromRef); ref != "" {
				projNote += fmt.Sprintf(" (fetched starting ref: %s; relay tracking refs available under refs/remotes/pebble/* and refs/remotes/pebble-upstream/*)", ref)
			}
			if contextSummary != "" {
				contextSummary += "\n\n" + projNote
			} else {
				contextSummary = projNote
			}
			if strings.TrimSpace(task.Workdir) == "" && strings.TrimSpace(task.WorkspaceID) == "" && strings.TrimSpace(task.WorktreePath) == "" {
				pctxCtx, pctxCancel := context.WithTimeout(turnCtx, 5*time.Second)
				pctx, pErr := h.GetProjectContext(pctxCtx, ProjectContextRequest{
					ProjectID: pid,
					Ref:       strings.TrimSpace(req.FromRef),
				})
				pctxCancel()
				if pErr == nil && pctx != nil && !pctx.IsEmpty() {
					if block := strings.TrimSpace(pctx.FormatForCoordinator()); block != "" {
						contextSummary += "\n\n" + block
					}
				}
			}
		}
	}

	streamer := h.newTaskLiveStreamer(task, brainNodeID)
	defer streamer.Close()

	turnReq := execplane.TurnRequest{
		TaskID:             task.ID,
		DispatchSeq:        dispatchSeq,
		IsFollowUp:         isFollowUp && existed && bridge.hasStartedOnNode(),
		Bot:                bot,
		Prompt:             prompt,
		Attachments:        attachments,
		SessionID:          task.RuntimeSessionID,
		WorkspaceSandbox:   bot.WorkspaceSandbox,
		PermissionMode:     permMode,
		Workdir:            task.Workdir,
		WorkspaceID:        task.WorkspaceID,
		Isolation:          task.Isolation,
		WorktreePath:       task.WorktreePath,
		WorktreeBranch:     task.WorktreeBranch,
		BaseRef:            task.BaseRef,
		ContextSummary:     contextSummary,
		SystemPromptAppend: sysPromptAppend,
		MCPHubURL:          hubURL,
		TimeoutSec:         bot.TimeoutSec,
		ExtraEnv:           extraEnv,
		OnText: func(chunk string) {
			bridge.markStartedOnNode()
			if chunk != "" {
				h.markTaskSteeredRead(task, activeRun)
				streamer.AppendText(chunk)
			}
			if req.OnText != nil {
				req.OnText(chunk)
			}
		},
		OnToolUse: func(toolName string) {
			bridge.markStartedOnNode()
			if toolName != "" {
				h.markTaskSteeredRead(task, activeRun)
				streamer.RecordTool(toolName)
			}
			if req.OnToolUse != nil {
				req.OnToolUse(toolName)
			}
		},
		OnStatus: func(rawStatus string) {
			bridge.markStartedOnNode()
			st := strings.TrimSpace(rawStatus)
			if (st == state.TaskStatusRunning || st == state.TaskStatusQueued) && h.store != nil {
				var (
					updatedTask state.BotTask
					didUpdate   bool
				)
				h.tasksMu.Lock()
				run := h.taskRuns[task.ID]
				if run != nil && !run.isCancelled() {
					if cur, ok, gErr := h.store.GetBotTask(task.ID); gErr == nil && ok &&
						!state.IsTaskTerminalStatus(cur.Status) &&
						cur.Status != st &&
						cur.Status != state.TaskStatusWaitingApproval &&
						cur.Status != state.TaskStatusWaitingQuestion &&
						cur.Status != state.TaskStatusWaitingSecret &&
						cur.Status != state.TaskStatusWaitingTakeover {
						cur.Status = st
						if dispatchSeq > 0 {
							if updated, uErr := h.store.UpdateBotTaskFenced(cur, dispatchSeq); uErr == nil && updated {
								updatedTask = cur
								didUpdate = true
							}
						} else if h.store.UpdateBotTask(cur) == nil {
							updatedTask = cur
							didUpdate = true
						}
					}
				}
				h.tasksMu.Unlock()
				if didUpdate {
					h.hydrateTaskLiveState(&updatedTask)
					_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
						"status": st,
					})
					h.broadcast(Event{
						Type:    "task_updated",
						BotID:   task.BotID,
						Payload: updatedTask,
					})
				}
			}
		},
		OnCheckpoint: func(ckpt string) {
			ckpt = strings.TrimSpace(ckpt)
			if ckpt != "" {
				task.CheckpointRef = ckpt
				if h.store != nil {
					_ = h.store.UpdateBotTaskCheckpoint(task.ID, ckpt)
				}
			}
		},
		OnPermission: func(pCtx context.Context, pReq harness.PermissionRequest) (harness.PermissionResponse, error) {
			defer harness.PauseTurnTimeout(turnCtx)()
			bCfg, pMode := bridge.snapshotBot()
			return h.RequestApprovalForTask(pCtx, bCfg, task.ID, brainNodeID, pMode, pReq)
		},
		OnQuestion: func(qCtx context.Context, qReq harness.QuestionRequest) (harness.QuestionResponse, error) {
			defer harness.PauseTurnTimeout(turnCtx)()
			bCfg, _ := bridge.snapshotBot()
			return h.AskQuestionForTask(qCtx, bCfg, task.ID, brainNodeID, qReq)
		},
	}

	res, err := remoteExec.RunTurn(turnCtx, turnReq)
	if activeRun != nil {
		if err == nil {
			h.markTaskSteeredRead(task, activeRun)
		} else {
			activeRun.clearPendingSteerEvents()
		}
	}
	tools := streamer.Close()
	if tracker, ok := remoteExec.(meshRemoteTaskTracker); ok && tracker.HasStartedTask(task.ID) {
		bridge.markStartedOnNode()
	}
	if res != nil && len(res.Tools) == 0 && len(tools) > 0 {
		res.Tools = tools
	}
	return res, err
}

func (h *Hub) handleRemoteNodeOffline(nodeID string, activeTaskIDs []string) {
	seen := make(map[string]bool, len(activeTaskIDs))
	for _, tid := range activeTaskIDs {
		if tid != "" {
			seen[tid] = true
		}
	}

	h.tasksMu.Lock()
	bridges := make([]*remoteTaskBridge, 0, len(seen))
	for tid, b := range h.remoteTasks {
		if b.nodeID == nodeID || seen[tid] {
			seen[tid] = true
			bridges = append(bridges, b)
			delete(h.remoteTasks, tid)
		}
	}
	h.tasksMu.Unlock()

	for _, b := range bridges {
		b.pushEvent(node.AgentEvent{
			TaskID: b.taskID,
			Type:   node.AgentEventError,
			Error:  "remote device offline",
		})
		remoteExec := h.remoteExecutorFor(b.nodeID)
		remoteExec.PushExternalEvent(b.taskID, execplane.RemoteTurnEvent{
			TaskID: b.taskID,
			Type:   execplane.RemoteEventError,
			Error:  "remote device offline",
		})
		remoteExec.EvictTask(b.taskID)
	}

	for tid := range seen {
		h.CancelApprovalsByTask(tid)
		h.CancelQuestionsByTask(tid)
		h.CancelSecretsByTask(tid)
		if h.desktop != nil {
			h.desktop.CancelTakeoversByTask(tid)
		}
		h.tasksMu.Lock()
		_, hasRun := h.taskRuns[tid]
		h.tasksMu.Unlock()
		if !hasRun {
			h.settleOrphanedRemoteTask(tid, "remote device offline")
		}
	}

	if h.store != nil {
		for _, status := range []string{
			state.TaskStatusQueued,
			state.TaskStatusRunning,
			state.TaskStatusWaitingApproval,
			state.TaskStatusWaitingQuestion,
			state.TaskStatusWaitingSecret,
			state.TaskStatusWaitingTakeover,
		} {
			tasks, err := h.store.ListBotTasks("", state.TaskListFilter{Status: status, Limit: 200})
			if err != nil {
				continue
			}
			for _, t := range tasks {
				if t.DeviceID != nodeID || !isRemoteAgentTask(t.Kind, t.DeviceID) {
					continue
				}
				h.tasksMu.Lock()
				_, hasRun := h.taskRuns[t.ID]
				h.tasksMu.Unlock()
				if hasRun {
					continue
				}
				h.CancelApprovalsByTask(t.ID)
				h.CancelQuestionsByTask(t.ID)
				h.CancelSecretsByTask(t.ID)
				if h.desktop != nil {
					h.desktop.CancelTakeoversByTask(t.ID)
				}
				h.settleOrphanedRemoteTask(t.ID, "remote device offline")
			}
		}
	}
}

func (h *Hub) handleRemoteNodeReconnected(nodeID string, info node.NodeInfo, activeTaskIDs []string) {
	log.Printf("[tasks] remote node %s (%s) reconnected (activeTaskIds=%v)", nodeID, info.Name, activeTaskIDs)
	h.registerRemoteNodeMeshFromInfo(nodeID, info.MeshPeerID, info.MeshListenAddrs)
	h.onNodeReconnectedProjects(nodeID, info)
	activeSet := make(map[string]bool, len(activeTaskIDs))
	for _, tid := range activeTaskIDs {
		if tid != "" {
			activeSet[tid] = true
		}
	}
	var evictedOnReconnect []string
	h.tasksMu.Lock()
	for tid, b := range h.remoteTasks {
		if b.nodeID == nodeID && !activeSet[tid] {
			if _, hasRun := h.taskRuns[tid]; !hasRun {
				delete(h.remoteTasks, tid)
				evictedOnReconnect = append(evictedOnReconnect, tid)
			}
		}
	}
	h.tasksMu.Unlock()
	for _, tid := range evictedOnReconnect {
		h.evictRemoteExecutorTask(nodeID, tid)
	}

	if h.store == nil {
		return
	}
	for _, status := range []string{
		state.TaskStatusQueued,
		state.TaskStatusRunning,
		state.TaskStatusWaitingApproval,
		state.TaskStatusWaitingQuestion,
		state.TaskStatusWaitingSecret,
		state.TaskStatusWaitingTakeover,
	} {
		tasks, err := h.store.ListBotTasks("", state.TaskListFilter{Status: status, Limit: 200})
		if err != nil {
			continue
		}
		for _, t := range tasks {
			if t.DeviceID != nodeID || !isRemoteAgentTask(t.Kind, t.DeviceID) || activeSet[t.ID] {
				continue
			}
			h.tasksMu.Lock()
			_, hasRun := h.taskRuns[t.ID]
			h.tasksMu.Unlock()
			if hasRun {
				continue
			}
			if h.desktop != nil {
				h.desktop.CancelTakeoversByTask(t.ID)
			}
			h.settleOrphanedRemoteTask(t.ID, "remote task lost after node reconnect")
		}
	}
}

func (h *Hub) settleOrphanedRemoteTask(taskID, errMsg string) {
	if h.store == nil {
		return
	}
	h.tasksMu.Lock()
	if _, hasRun := h.taskRuns[taskID]; hasRun {
		h.tasksMu.Unlock()
		return
	}
	t, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || state.IsTaskTerminalStatus(t.Status) {
		h.tasksMu.Unlock()
		return
	}
	t.Status = state.TaskStatusFailed
	t.Error = errMsg
	if t.FinishedAt == "" {
		t.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	updated, uErr := h.store.UpdateBotTaskFenced(t, t.DispatchSeq)
	h.tasksMu.Unlock()
	if uErr != nil || !updated {
		log.Printf("[tasks] fenced out settling orphaned remote task=%s dispatchSeq=%d err=%v", t.ID, t.DispatchSeq, uErr)
		return
	}

	_, _ = h.store.AppendBotTaskEvent(t.ID, t.BotID, state.TaskEventError, map[string]any{
		"error": errMsg,
	})
	_, _ = h.store.AppendBotTaskEvent(t.ID, t.BotID, state.TaskEventStatus, map[string]any{
		"status": state.TaskStatusFailed,
		"error":  errMsg,
	})
	h.broadcast(Event{
		Type:    "task_completed",
		BotID:   t.BotID,
		Payload: t,
	})
	h.deliverTaskResult(t, 0)
	h.notifyTaskWaiters(t.ID)
	h.removeRemoteBridge(t.ID)
}
