package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

const (
	peerOfflineDedupWindow             = 15 * time.Second
	defaultWakeupRemoteGrace           = 3 * time.Second
	clusterRejoinReconcileMeshTimeout  = 2 * time.Second
	clusterRejoinReconcileLocalTimeout = 150 * time.Millisecond
)

// PeerOfflineFailoverResult summarizes actions taken when a peer host is
// confirmed offline.
type PeerOfflineFailoverResult struct {
	HostID              string   `json:"hostId"`
	ClearedBots         []string `json:"clearedBots,omitempty"`
	ClearedTasks        []string `json:"clearedTasks,omitempty"`
	ClearedApprovals    int      `json:"clearedApprovals,omitempty"`
	ClearedQuestions    int      `json:"clearedQuestions,omitempty"`
	ClearedSecrets      int      `json:"clearedSecrets,omitempty"`
	ClearedDesktopLocks int      `json:"clearedDesktopLocks,omitempty"`
	ClearedGhostCards   []string `json:"clearedGhostCards,omitempty"`
	ClearedTerminals    int      `json:"clearedTerminals,omitempty"`
	PausedTaskIDs       []string `json:"pausedTaskIds,omitempty"`
	PausedDepTaskIDs    []string `json:"pausedDepTaskIds,omitempty"`
	WokenBotIDs         []string `json:"wokenBotIds,omitempty"`
	FiredWakeupIDs      []string `json:"firedWakeupIds,omitempty"`
	Deduplicated        bool     `json:"deduplicated,omitempty"`
}

func (h *Hub) hasConfiguredClusterPeers() bool {
	if h == nil {
		return false
	}
	h.lanesMu.RLock()
	hasSyncPeers := h.cfg != nil && h.cfg.Sync != nil && len(h.cfg.Sync.Peers) > 0
	h.lanesMu.RUnlock()
	if hasSyncPeers {
		return true
	}
	if h.store != nil {
		if raw := h.getClusterManifestMeta(); raw != "" {
			var cm cluster.ClusterManifest
			if json.Unmarshal([]byte(raw), &cm) == nil && len(cm.Hosts) > 1 {
				return true
			}
		}
	}
	return false
}

// IsPeerHostOnline reports whether hostID is currently reachable over Mesh or WS nodes.
func (h *Hub) IsPeerHostOnline(hostID string) bool {
	return h.isPeerHostOnline(hostID)
}

// isPeerHostOnline reports whether hostID is currently reachable over Mesh or WS nodes.
func (h *Hub) isPeerHostOnline(hostID string) bool {
	if h == nil {
		return false
	}
	target := strings.TrimSpace(hostID)
	if target == "" || strings.EqualFold(target, "local") || strings.EqualFold(target, h.selfCanonicalScheduleID()) {
		return true
	}
	if h.isFullMeshPeerOnline(target) {
		return true
	}
	if h.nodes != nil {
		if _, ok := h.nodes.Get(target); ok {
			return true
		}
	}
	return false
}

// NotePeerHostOnline clears any recent offline failover dedup state for hostID
// so a subsequent disconnect can trigger immediate failover again.
func (h *Hub) NotePeerHostOnline(hostID string) {
	if h == nil {
		return
	}
	key := strings.ToLower(strings.TrimSpace(hostID))
	if key == "" {
		return
	}
	h.peerOfflineMu.Lock()
	delete(h.peerOfflineNotified, key)
	h.peerOfflineMu.Unlock()
	h.ObservePrimaryHostPeer(hostID, "", "", nil, true)
}

func (h *Hub) claimPeerOfflineNotification(hostID string) bool {
	if h == nil {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(hostID))
	if key == "" {
		return false
	}
	now := h.now().UTC()
	h.peerOfflineMu.Lock()
	defer h.peerOfflineMu.Unlock()
	if h.peerOfflineNotified == nil {
		h.peerOfflineNotified = make(map[string]time.Time)
	}
	if prev, ok := h.peerOfflineNotified[key]; ok && now.Sub(prev) < peerOfflineDedupWindow {
		return false
	}
	h.peerOfflineNotified[key] = now
	return true
}

func taskHasPotentialUnlandedChanges(tk state.BotTask) bool {
	return strings.TrimSpace(tk.WorktreeBranch) != "" ||
		strings.TrimSpace(tk.WorktreePath) != "" ||
		strings.TrimSpace(tk.CheckpointRef) != ""
}

func isRemoteOfflineTaskError(errMsg string) bool {
	low := strings.ToLower(strings.TrimSpace(errMsg))
	if low == "" {
		return false
	}
	return strings.Contains(low, "remote device offline") ||
		strings.Contains(low, "remote device node disconnected") ||
		strings.Contains(low, "remote device node offline") ||
		strings.Contains(low, "is offline") ||
		strings.Contains(low, "went offline") ||
		strings.Contains(low, "mesh stream reattach") ||
		strings.Contains(low, "remote mesh run not found during reattach")
}

func buildOfflineInterruptedSummary(tk state.BotTask, hostName string) string {
	base := buildTaskRecoverySummary(tk, nil, "")
	if base == "" {
		base = state.CleanAutoTitle(tk.Prompt, 160)
	}
	note := fmt.Sprintf("Interrupted when host %s went offline", cmp.Or(strings.TrimSpace(hostName), strings.TrimSpace(tk.DeviceID), strings.TrimSpace(tk.OriginHost), "remote"))
	if taskHasPotentialUnlandedChanges(tk) {
		branch := strings.TrimSpace(tk.WorktreeBranch)
		if branch != "" {
			note += fmt.Sprintf(" (may have unlanded worktree changes on branch %s)", branch)
		} else {
			note += " (may have unlanded worktree changes)"
		}
	}
	if base != "" {
		return note + " · " + base
	}
	return note
}

func (h *Hub) pauseTaskForOfflineHost(tk state.BotTask, hostID, hostName string) (state.BotTask, []state.BotTask, bool) {
	return h.pauseTaskForOfflineHostFencedWithFrozen(tk, hostID, hostName, 0, false, "")
}

func (h *Hub) pauseTaskForOfflineHostFenced(tk state.BotTask, hostID, hostName string, dispatchSeq int64, requireNoActiveRun bool) (state.BotTask, []state.BotTask, bool) {
	return h.pauseTaskForOfflineHostFencedWithFrozen(tk, hostID, hostName, dispatchSeq, requireNoActiveRun, "")
}

func (h *Hub) pauseTaskForOfflineHostFencedWithFrozen(tk state.BotTask, hostID, hostName string, dispatchSeq int64, requireNoActiveRun bool, frozenLiveText string) (state.BotTask, []state.BotTask, bool) {
	if h == nil || h.store == nil {
		return tk, nil, false
	}
	displayHost := cmp.Or(strings.TrimSpace(hostName), strings.TrimSpace(hostID), "remote")

	h.tasksMu.Lock()
	activeRun := h.activeTaskRunLocked(tk.ID)
	if requireNoActiveRun && activeRun != nil {
		h.tasksMu.Unlock()
		return tk, nil, false
	}
	var runLiveText string
	if activeRun != nil {
		runLiveText, _ = activeRun.liveSnapshot()
	}
	fresh, ok, err := h.store.GetBotTaskFresh(tk.ID)
	if err != nil || !ok {
		h.tasksMu.Unlock()
		return tk, nil, false
	}
	if state.IsTaskTerminalStatus(fresh.Status) || fresh.Status == state.TaskStatusPausedOffline {
		h.tasksMu.Unlock()
		return fresh, nil, false
	}
	if dispatchSeq > 0 && fresh.DispatchSeq != dispatchSeq {
		h.tasksMu.Unlock()
		return fresh, nil, false
	}
	// Never interrupt a task actively running locally on this host unless it is
	// a remote-execution task whose target execution node is the offline host
	// (and the caller did not require no active run).
	if activeRun != nil && !strings.EqualFold(strings.TrimSpace(fresh.DeviceID), strings.TrimSpace(hostID)) {
		h.tasksMu.Unlock()
		return fresh, nil, false
	}

	errMsg := fmt.Sprintf("Origin/execution host %q went offline (remote device offline); paused for main bot decision", displayHost)
	summary := buildOfflineInterruptedSummary(fresh, displayHost)

	frozenText := cmp.Or(strings.TrimSpace(frozenLiveText), strings.TrimSpace(runLiveText), strings.TrimSpace(fresh.LiveText))
	if frozenText != "" {
		if strings.TrimSpace(fresh.Output) == "" {
			fresh.Output = frozenText
		} else if !strings.Contains(fresh.Output, frozenText) {
			fresh.Output = strings.TrimSpace(fresh.Output) + "\n\n" + frozenText
		}
	}
	fresh.LiveText = ""
	fresh.Status = state.TaskStatusPausedOffline
	fresh.Error = errMsg
	fresh.StalledAt = ""
	fresh.CurrentAction = "host_offline"
	fresh.RecoveryState = state.TaskRecoveryDeviceOffline
	fresh.RecoverySummary = summary
	reasonParams := map[string]string{"host": displayHost}
	if br := strings.TrimSpace(fresh.WorktreeBranch); br != "" {
		reasonParams["branch"] = br
	}
	fresh.StatusReason = state.NewLocalizedNotice(state.TaskReasonHostOffline, reasonParams)
	fresh.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
	if dispatchSeq > 0 {
		updated, uErr := h.store.UpdateBotTaskFenced(fresh, dispatchSeq)
		h.tasksMu.Unlock()
		if uErr != nil || !updated {
			if uErr != nil {
				log.Printf("[failover] pauseTaskForOfflineHost fenced update failed task=%s: %v", fresh.ID, uErr)
			}
			return fresh, nil, false
		}
	} else {
		uErr := h.store.UpdateBotTask(fresh)
		h.tasksMu.Unlock()
		if uErr != nil {
			log.Printf("[failover] pauseTaskForOfflineHost update failed task=%s: %v", fresh.ID, uErr)
			return fresh, nil, false
		}
	}

	if frozenText != "" {
		_, _ = h.store.AppendBotTaskEvent(fresh.ID, fresh.BotID, state.TaskEventMessage, map[string]any{
			"role":              "assistant",
			"text":              frozenText,
			"interrupted":       true,
			"interruptedReason": "host_offline",
			"offlineHost":       displayHost,
		})
	}

	h.CancelApprovalsByTask(fresh.ID)
	h.CancelQuestionsByTask(fresh.ID)
	h.CancelSecretsByTask(fresh.ID)
	// Preserve vault_save_proposal / vault_save_overwrite cards across host
	// offline failover so users can still confirm saving on any surviving online host.
	if h.desktop != nil {
		h.desktop.CancelTakeoversByTask(fresh.ID)
	}

	_, _ = h.store.AppendBotTaskEvent(fresh.ID, fresh.BotID, state.TaskEventStatus, map[string]any{
		"status":          state.TaskStatusPausedOffline,
		"recoveryState":   state.TaskRecoveryDeviceOffline,
		"reasonCode":      state.TaskReasonHostOffline,
		"reasonParams":    reasonParams,
		"offlineHost":     hostID,
		"offlineHostName": displayHost,
		"error":           errMsg,
		"unlandedHint":    taskHasPotentialUnlandedChanges(fresh),
	})
	h.hydrateTaskLiveState(&fresh)
	h.hydrateTaskWorktreeSync(&fresh)
	h.broadcast(Event{Type: "task_updated", BotID: fresh.BotID, Payload: fresh})
	if fresh.RippleID != "" {
		h.broadcastRippleUpdated(fresh.RippleID)
	}
	if strings.TrimSpace(fresh.ReplyToBotID) != "" && strings.EqualFold(strings.TrimSpace(fresh.ReplyDelivery), state.TaskReplyDeliveryRecord) {
		h.deliverTaskBotReply(fresh, 0)
	}
	h.notifyTaskWaiters(fresh.ID)

	pausedDeps := h.pauseDownstreamTasksForOfflineUpstream(fresh, displayHost)
	return fresh, pausedDeps, true
}

func (h *Hub) pauseDownstreamTasksForOfflineUpstream(upstream state.BotTask, hostName string) []state.BotTask {
	if h == nil || h.store == nil || strings.TrimSpace(upstream.ID) == "" {
		return nil
	}
	dependents, err := h.store.ListDependentBotTasks(upstream.ID)
	if err != nil || len(dependents) == 0 {
		return nil
	}
	upLabel := cmp.Or(strings.TrimSpace(upstream.Alias), strings.TrimSpace(upstream.Title), upstream.ID)
	if strings.TrimSpace(upstream.Alias) != "" && !strings.HasPrefix(upLabel, "@") {
		upLabel = "@" + upLabel
	}
	var paused []state.BotTask
	for _, dep := range dependents {
		if state.IsTaskTerminalStatus(dep.Status) || dep.Status == state.TaskStatusPausedOffline {
			continue
		}
		if dep.Status == state.TaskStatusWaiting && dep.CurrentAction == "waiting_dep_offline" {
			paused = append(paused, dep)
			continue
		}
		// If a local goroutine is waiting in waitForTaskDependencies, notifyTaskWaiters
		// wakes it and it also transitions cleanly, while updating DB here guarantees
		// cross-host synced downstream tasks without a local goroutine also pause immediately.
		dep.Status = state.TaskStatusWaiting
		dep.CurrentAction = "waiting_dep_offline"
		dep.RecoveryState = state.TaskRecoveryDeviceOffline
		depHost := cmp.Or(strings.TrimSpace(hostName), "offline host")
		dep.RecoverySummary = fmt.Sprintf("Paused waiting on offline-interrupted upstream %s (%s on %s); awaiting main bot decision", upLabel, upstream.ID, depHost)
		dep.StatusReason = state.NewLocalizedNotice(state.TaskReasonWaitingDepOffline, map[string]string{"upstream": upLabel, "taskId": upstream.ID, "host": strings.TrimSpace(hostName)})
		dep.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
		if uErr := h.store.UpdateBotTask(dep); uErr != nil {
			continue
		}
		_, _ = h.store.AppendBotTaskEvent(dep.ID, dep.BotID, state.TaskEventStatus, map[string]any{
			"status":          state.TaskStatusWaiting,
			"currentAction":   "waiting_dep_offline",
			"recoveryState":   state.TaskRecoveryDeviceOffline,
			"blockedByTaskId": upstream.ID,
		})
		h.hydrateTaskLiveState(&dep)
		h.broadcast(Event{Type: "task_updated", BotID: dep.BotID, Payload: dep})
		if dep.RippleID != "" {
			h.broadcastRippleUpdated(dep.RippleID)
		}
		paused = append(paused, dep)
	}
	return paused
}

// HandlePeerHostOffline converges all in-flight state owned by or executing on
// an offline peer host:
//  1. Immediately clears remote live bot/task/pending states and triggers APNs
//     Live Activity end/downgrade cleanup.
//  2. Transitions active sub-tasks, Ripple members, and cross-bot async tasks
//     on the offline host to `paused_offline` (NEVER blindly auto-rerunning).
//  3. Pauses downstream `dependsOn` tasks instead of cascading permanent failure.
//  4. Immediately wakes each affected initiating main Bot with a structured
//     decision report (task inventory, progress, unlanded worktree warning).
//  5. Fails over any due `wakeup_schedule` entries originated by the offline host.
func (h *Hub) HandlePeerHostOffline(hostID string) PeerOfflineFailoverResult {
	res := PeerOfflineFailoverResult{HostID: strings.TrimSpace(hostID)}
	if h == nil || h.isClosed() || res.HostID == "" {
		return res
	}
	if strings.EqualFold(res.HostID, h.selfCanonicalScheduleID()) || strings.EqualFold(res.HostID, "local") {
		return res
	}
	if !h.claimPeerOfflineNotification(res.HostID) {
		res.Deduplicated = true
		return res
	}

	hostDisplayName := h.resolveDeviceDisplayName(res.HostID)
	h.notePrimaryHostOfflineFromFailover(res.HostID, hostDisplayName)
	clearedBots, clearedTasks, frozenTaskText := h.clearRemoteLiveHostWithTaskText(res.HostID)
	res.ClearedBots = clearedBots
	res.ClearedTasks = clearedTasks

	// Also signal any active remote bridges / Mesh remote executors bound to hostID.
	h.evictRemoteBridgesForOfflineHost(res.HostID)

	// Clear any dangling approvals, questions, secrets, and hung desktop occupation
	// locks associated with the offline host (both task-scoped and main-session).
	res.ClearedApprovals = h.CancelApprovalsByHost(res.HostID)
	res.ClearedQuestions = h.CancelQuestionsByHost(res.HostID)
	res.ClearedSecrets = h.CancelSecretsByHost(res.HostID)
	res.ClearedDesktopLocks = h.CleanupHungDesktopLocksForOfflineHost(res.HostID)
	res.ClearedTerminals = h.CleanupTerminalsForOfflineHost(res.HostID)

	var affected []state.BotTask
	var pausedDeps []state.BotTask
	seenAffected := make(map[string]bool)
	seenDeps := make(map[string]bool)

	if h.store != nil {
		if tasks, err := h.store.ListActiveTasksForHost(res.HostID, 200); err == nil {
			for _, tk := range tasks {
				pausedTask, deps, changed := h.pauseTaskForOfflineHostFencedWithFrozen(tk, res.HostID, hostDisplayName, 0, false, frozenTaskText[tk.ID])
				if changed && !seenAffected[pausedTask.ID] {
					seenAffected[pausedTask.ID] = true
					res.PausedTaskIDs = append(res.PausedTaskIDs, pausedTask.ID)
					if pausedTask.Kind == state.TaskKindRoutine && strings.TrimSpace(pausedTask.RoutineID) != "" {
						h.handleInterruptedRoutineForOfflineHost(pausedTask, res.HostID, hostDisplayName)
					} else {
						affected = append(affected, pausedTask)
					}
				}
				for _, d := range deps {
					if !seenDeps[d.ID] {
						seenDeps[d.ID] = true
						pausedDeps = append(pausedDeps, d)
						res.PausedDepTaskIDs = append(res.PausedDepTaskIDs, d.ID)
					}
				}
			}
		}
	}

	if len(affected) > 0 || len(pausedDeps) > 0 {
		res.WokenBotIDs = h.wakeMainBotsForOfflineHost(res.HostID, hostDisplayName, affected, pausedDeps)
	}

	// Dismiss dangling ghost interactive chat cards while strictly protecting
	// cross-host vault_save_proposal / vault_save_overwrite cards.
	res.ClearedGhostCards = h.DismissGhostChatCardsForOfflineHost(res.HostID, res.PausedTaskIDs)

	res.FiredWakeupIDs = h.SweepDueWakeupsForOfflineHost(res.HostID)
	log.Printf("[failover] peer host offline host=%s (%s) clearedBots=%d pausedTasks=%d pausedDeps=%d clearedCards=%d clearedDesktopLocks=%d wokenBots=%d firedWakeups=%d",
		res.HostID, hostDisplayName, len(res.ClearedBots), len(res.PausedTaskIDs), len(res.PausedDepTaskIDs), len(res.ClearedGhostCards), res.ClearedDesktopLocks, len(res.WokenBotIDs), len(res.FiredWakeupIDs))
	return res
}

func (h *Hub) handleInterruptedRoutineForOfflineHost(tk state.BotTask, offlineHostID, hostDisplayName string) {
	if h == nil || h.isClosed() || tk.Kind != state.TaskKindRoutine || strings.TrimSpace(tk.RoutineID) == "" {
		return
	}
	nowStr := h.now().UTC().Format(state.FixedWidthUTCFormat)
	startedAt := cmp.Or(strings.TrimSpace(tk.StartedAt), strings.TrimSpace(tk.CreatedAt), nowStr)
	routineName := cmp.Or(strings.TrimSpace(tk.RoutineName), strings.TrimSpace(tk.Title), tk.RoutineID)
	run := state.RoutineRun{
		ID:          tk.ID,
		BotID:       tk.BotID,
		RoutineID:   tk.RoutineID,
		RoutineName: routineName,
		Trigger:     cmp.Or(strings.TrimSpace(tk.Trigger), "schedule"),
		Status:      "interrupted",
		Delivery:    cmp.Or(strings.TrimSpace(tk.Delivery), "receipt"),
		Harness:     tk.Harness,
		Model:       tk.Model,
		Output:      strings.TrimSpace(tk.Output),
		Error:       fmt.Sprintf("Interrupted when host %s went offline", cmp.Or(strings.TrimSpace(hostDisplayName), offlineHostID)),
		StartedAt:   startedAt,
		FinishedAt:  nowStr,
		SlotKey:     "",
	}
	if h.store != nil {
		if saved, err := h.store.RecordRoutineRun(run); err == nil {
			run = saved
		}
	}
	h.BroadcastRoutineRun(run)

	var matchedSched *config.ScheduleConfig
	if list, err := h.ListRoutines(tk.BotID); err == nil {
		for i := range list {
			if list[i].EffectiveID() == tk.RoutineID {
				sc := list[i]
				matchedSched = &sc
				break
			}
		}
	}
	if matchedSched != nil && matchedSched.IsHardPinnedHost() {
		h.AppendRoutineNoticeWithTask(
			tk.BotID,
			routineName,
			fmt.Sprintf("Interrupted when pinned host %s went offline. Because this routine is pinned to %s, it will not be migrated to another host.", hostDisplayName, hostDisplayName),
			tk.ID,
		)
		return
	}
	if matchedSched != nil && !matchedSched.IsEnabled() {
		return
	}
	// General (portable) routine: surviving online leader seamlessly takes over.
	if h.MeshNode() != nil {
		if isLeader, _, _ := h.IsMeshScheduleLeader(h.bgCtx); !isLeader {
			return
		}
	}
	if h.IsLocalPeerClientOnly() {
		return
	}
	botID, rid := tk.BotID, tk.RoutineID
	h.GoBackground(func() {
		if h.isClosed() || h.IsDraining() {
			return
		}
		if err := h.TriggerRoutineNow(h.bgCtx, botID, rid); err != nil {
			log.Printf("[failover] routine online takeover failed bot=%s routine=%s: %v", botID, rid, err)
		} else {
			log.Printf("[failover] routine seamlessly taken over on surviving online host bot=%s routine=%s (prevHost=%s)", botID, rid, offlineHostID)
		}
	})
}

func (h *Hub) evictRemoteBridgesForOfflineHost(nodeID string) {
	if h == nil || strings.TrimSpace(nodeID) == "" {
		return
	}
	h.tasksMu.Lock()
	var bridges []*remoteTaskBridge
	for tid, st := range h.tasks {
		if st == nil || st.remoteBridge == nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(st.remoteBridge.nodeID), strings.TrimSpace(nodeID)) {
			bridges = append(bridges, st.remoteBridge)
			st.remoteBridge = nil
			h.gcTaskStateLocked(tid)
		}
	}
	h.tasksMu.Unlock()
	for _, b := range bridges {
		b.pushEvent(node.AgentEvent{TaskID: b.taskID, Type: node.AgentEventError, Error: "remote device offline"})
		remoteExec := h.remoteExecutorFor(b.nodeID)
		remoteExec.PushExternalEvent(b.taskID, execplane.RemoteTurnEvent{TaskID: b.taskID, Type: execplane.RemoteEventError, Error: "remote device offline"})
		remoteExec.EvictTask(b.taskID)
	}
}

func (h *Hub) wakeMainBotsForOfflineHost(hostID, hostName string, affected []state.BotTask, pausedDeps []state.BotTask) []string {
	if h == nil || h.isClosed() || (len(affected) == 0 && len(pausedDeps) == 0) {
		return nil
	}
	displayHost := cmp.Or(strings.TrimSpace(hostName), strings.TrimSpace(hostID), "offline host")

	// Group Ripple members by rippleID so each Ripple receives one board post + coordinator wake.
	rippleMembers := make(map[string][]state.BotTask)
	rippleDeps := make(map[string][]state.BotTask)
	botTasks := make(map[string][]state.BotTask)
	botDeps := make(map[string][]state.BotTask)

	for _, tk := range affected {
		if rid := strings.TrimSpace(tk.RippleID); rid != "" {
			rippleMembers[rid] = append(rippleMembers[rid], tk)
			continue
		}
		// Cross-bot async dispatch wakes the initiating caller Bot (ReplyToBotID)
		// unless ReplyDelivery explicitly requested passive record-only delivery.
		targetBot := strings.TrimSpace(tk.ReplyToBotID)
		if targetBot != "" && strings.EqualFold(strings.TrimSpace(tk.ReplyDelivery), state.TaskReplyDeliveryRecord) {
			continue
		}
		if targetBot == "" {
			targetBot = strings.TrimSpace(tk.BotID)
		}
		if targetBot != "" {
			botTasks[targetBot] = append(botTasks[targetBot], tk)
		}
	}
	for _, dep := range pausedDeps {
		if rid := strings.TrimSpace(dep.RippleID); rid != "" {
			rippleDeps[rid] = append(rippleDeps[rid], dep)
			continue
		}
		targetBot := strings.TrimSpace(dep.ReplyToBotID)
		if targetBot == "" {
			targetBot = strings.TrimSpace(dep.BotID)
		}
		if targetBot != "" {
			botDeps[targetBot] = append(botDeps[targetBot], dep)
		}
	}

	wokenSet := make(map[string]struct{})
	formatTaskLine := func(tk state.BotTask) string {
		label := cmp.Or(strings.TrimSpace(tk.Title), strings.TrimSpace(tk.Alias), tk.ID)
		if al := strings.TrimSpace(tk.Alias); al != "" && !strings.HasPrefix(label, "@") {
			label = "@" + al + " (" + label + ")"
		}
		kindTag := cmp.Or(strings.TrimSpace(tk.Kind), state.TaskKindWorker)
		if strings.TrimSpace(tk.ReplyToBotID) != "" {
			kindTag = "cross_bot:" + tk.BotID
		}
		var extras []string
		if sum := strings.TrimSpace(tk.RecoverySummary); sum != "" {
			extras = append(extras, "progress="+truncateRunesSummary(sum, 180))
		}
		if taskHasPotentialUnlandedChanges(tk) {
			if tk.WorktreeSync == nil {
				h.hydrateTaskWorktreeSync(&tk)
			}
			br := cmp.Or(strings.TrimSpace(tk.WorktreeBranch), "worktree")
			if ws := tk.WorktreeSync; ws != nil && (ws.State == state.WorktreeSyncStateOfflineReplica || ws.State == state.WorktreeSyncStateTakenOver) {
				var syncMeta []string
				syncMeta = append(syncMeta, "branch="+br)
				if ws.SyncedAt != "" {
					syncMeta = append(syncMeta, "syncedAt="+ws.SyncedAt)
				}
				if ws.HeadSHA != "" {
					shortHead := ws.HeadSHA
					if len(shortHead) > 8 {
						shortHead = shortHead[:8]
					}
					syncMeta = append(syncMeta, "head="+shortHead)
				}
				if ws.HasUncommittedWIP {
					syncMeta = append(syncMeta, "wip=included")
				}
				extras = append(extras, fmt.Sprintf("worktree_synced=yes(%s; ready to inspect diff or take over directly on this host)", strings.Join(syncMeta, ", ")))
			} else {
				extras = append(extras, fmt.Sprintf("worktree_synced=no(branch=%s; unlanded_changes_possible on offline host)", br))
			}
		}
		if len(extras) > 0 {
			return fmt.Sprintf("- %s (id=%s, kind=%s, status=%s): %s", label, tk.ID, kindTag, tk.Status, strings.Join(extras, "; "))
		}
		return fmt.Sprintf("- %s (id=%s, kind=%s, status=%s)", label, tk.ID, kindTag, tk.Status)
	}

	// 1. Notify affected Ripple coordinators via Ripple board post + coordinator wake.
	rippleIDs := make([]string, 0, len(rippleMembers)+len(rippleDeps))
	seenRipples := make(map[string]bool)
	for rid := range rippleMembers {
		seenRipples[rid] = true
		rippleIDs = append(rippleIDs, rid)
	}
	for rid := range rippleDeps {
		if !seenRipples[rid] {
			seenRipples[rid] = true
			rippleIDs = append(rippleIDs, rid)
		}
	}
	sort.Strings(rippleIDs)
	for _, rid := range rippleIDs {
		var b strings.Builder
		fmt.Fprintf(&b, "@coordinator Host `%s` went offline (remote device offline). The following Ripple member(s) were paused in `paused_offline` (NOT auto-rerun):\n", displayHost)
		for _, tk := range rippleMembers[rid] {
			b.WriteString(formatTaskLine(tk))
			b.WriteByte('\n')
		}
		if deps := rippleDeps[rid]; len(deps) > 0 {
			b.WriteString("\nDownstream dependent member(s) paused awaiting your decision (not marked permanently failed):\n")
			for _, d := range deps {
				b.WriteString(formatTaskLine(d))
				b.WriteByte('\n')
			}
		}
		b.WriteString("\nPlease inspect progress/unlanded changes and decide whether to take over on an online host, re-dispatch, wait for the host to return, or cancel.")
		if r, ok, _ := h.store.GetRipple(rid); ok {
			if _, pErr := h.PostRippleBoard(context.Background(), rid, RipplePostRequest{
				AuthorKind:           state.RippleAuthorSystem,
				AuthorID:             "system",
				AuthorAlias:          "system",
				Kind:                 state.RipplePostKindSystem,
				Mentions:             []string{"coordinator"},
				ExplicitMentionsOnly: true,
				Body:                 b.String(),
			}); pErr == nil && r.BotID != "" {
				wokenSet[r.BotID] = struct{}{}
			}
		}
	}

	// 2. Notify affected main Bots directly (one coalesced wake per Bot).
	botIDs := make([]string, 0, len(botTasks)+len(botDeps))
	seenBots := make(map[string]bool)
	for bid := range botTasks {
		seenBots[bid] = true
		botIDs = append(botIDs, bid)
	}
	for bid := range botDeps {
		if !seenBots[bid] {
			seenBots[bid] = true
			botIDs = append(botIDs, bid)
		}
	}
	sort.Strings(botIDs)
	for _, bid := range botIDs {
		if !h.hasBot(bid) {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "[Host offline interruption: %s (%s)]\n", displayHost, hostID)
		b.WriteString("The host went offline. Affected background task(s) were transitioned to `paused_offline` and were NOT automatically re-run to avoid duplicate side effects:\n")
		for _, tk := range botTasks[bid] {
			b.WriteString(formatTaskLine(tk))
			b.WriteByte('\n')
		}
		if deps := botDeps[bid]; len(deps) > 0 {
			b.WriteString("\nDownstream dependent task(s) paused in `waiting` (awaiting your decision, not cascaded to failed):\n")
			for _, d := range deps {
				b.WriteString(formatTaskLine(d))
				b.WriteByte('\n')
			}
		}
		b.WriteString("\n[Coordinator action: decide whether to inspect/take over on an online host, re-dispatch, wait for the offline host to return, or cancel. Use `task_read` for full progress details.]")
		if _, _, _, err := h.HandleInputAsyncWithReceipt(bid, b.String(), SendOptions{
			Source: "system:node_offline",
			Hop:    1,
		}); err == nil {
			wokenSet[bid] = struct{}{}
		}
	}

	out := make([]string, 0, len(wokenSet))
	for bid := range wokenSet {
		out = append(out, bid)
	}
	sort.Strings(out)
	return out
}

// scheduleRestartPausedTasksNotification delays notifying main Bots of
// cluster-restart paused tasks until the first Mesh/EventLog reconciliation
// round completes (with a bounded short timeout fallback), then filters out
// any task that has already settled to terminal or been taken over by a
// surviving online peer before emitting one coalesced wake per Bot.
func (h *Hub) scheduleRestartPausedTasksNotification(paused []state.BotTask) {
	if h == nil || h.isClosed() || len(paused) == 0 {
		return
	}
	tasksCopy := append([]state.BotTask(nil), paused...)
	waitDur := clusterRejoinReconcileLocalTimeout
	if h.MeshNode() != nil || h.EventLog() != nil {
		waitDur = clusterRejoinReconcileMeshTimeout
	}
	if d := h.clusterReconcileTimeoutDuration(); d > 0 {
		waitDur = d
	}
	reconcileCh := h.clusterReconcileCh
	go func() {
		if reconcileCh != nil && waitDur > 0 {
			timer := time.NewTimer(waitDur)
			select {
			case <-reconcileCh:
				timer.Stop()
			case <-timer.C:
			case <-h.bgCtx.Done():
				timer.Stop()
				return
			}
		}
		if h.isClosed() {
			return
		}
		if h.EventLog() != nil {
			h.SyncMeshLedger(h.bgCtx)
		}
		h.ReconcileAndNotifyRestartPausedTasks(tasksCopy)
	}()
}

// ReconcileAndNotifyRestartPausedTasks re-reads candidate paused tasks after
// cluster reconciliation, drops any tasks that already reached terminal status
// or were taken over by a surviving peer, and wakes affected main Bots once
// with the remaining paused_offline tasks.
func (h *Hub) ReconcileAndNotifyRestartPausedTasks(paused []state.BotTask) (stillPaused []state.BotTask, adopted []state.BotTask) {
	if h == nil || h.store == nil || len(paused) == 0 {
		return nil, nil
	}
	selfHost := h.selfCanonicalScheduleID()
	seen := make(map[string]bool, len(paused))
	for _, tk := range paused {
		if tk.ID == "" || seen[tk.ID] {
			continue
		}
		seen[tk.ID] = true
		fresh, ok, err := h.store.GetBotTaskFresh(tk.ID)
		if err != nil || !ok {
			continue
		}
		if state.IsTaskTerminalStatus(fresh.Status) {
			adopted = append(adopted, fresh)
			continue
		}
		if fresh.Status != state.TaskStatusPausedOffline {
			adopted = append(adopted, fresh)
			continue
		}
		origin := strings.TrimSpace(fresh.OriginHost)
		if origin != "" && !strings.EqualFold(origin, selfHost) && !strings.EqualFold(origin, "local") && h.isPeerHostOnline(origin) {
			adopted = append(adopted, fresh)
			continue
		}
		stillPaused = append(stillPaused, fresh)
	}
	if len(stillPaused) > 0 && !h.isClosed() {
		h.notifyMainBotsOfRestartPausedTasks(stillPaused)
	}
	return stillPaused, adopted
}

// notifyMainBotsOfRestartPausedTasks emits one coalesced wake-up per affected
// main Bot when a cluster node restarts/rejoins and holds pre-crash tasks in
// paused_offline instead of blindly batch-restarting them.
func (h *Hub) notifyMainBotsOfRestartPausedTasks(paused []state.BotTask) {
	if h == nil || h.isClosed() || len(paused) == 0 {
		return
	}
	selfID := h.selfCanonicalScheduleID()
	selfName := h.resolveDeviceDisplayName(selfID)
	byBot := make(map[string][]state.BotTask)
	for _, tk := range paused {
		targetBot := cmp.Or(strings.TrimSpace(tk.ReplyToBotID), strings.TrimSpace(tk.BotID))
		if targetBot == "" || !h.hasBot(targetBot) {
			continue
		}
		byBot[targetBot] = append(byBot[targetBot], tk)
	}
	for bid, list := range byBot {
		var b strings.Builder
		fmt.Fprintf(&b, "[Host restarted in cluster: %s (%s)]\n", selfName, selfID)
		fmt.Fprintf(&b, "%d pre-restart task(s) were paused in `paused_offline` awaiting cluster reconciliation and your decision (NOT blindly batch-restarted):\n", len(list))
		for _, tk := range list {
			label := cmp.Or(strings.TrimSpace(tk.Title), strings.TrimSpace(tk.Alias), tk.ID)
			hint := ""
			if taskHasPotentialUnlandedChanges(tk) {
				if tk.WorktreeSync == nil {
					h.hydrateTaskWorktreeSync(&tk)
				}
				if ws := tk.WorktreeSync; ws != nil && (ws.State == state.WorktreeSyncStateOfflineReplica || ws.State == state.WorktreeSyncStateTakenOver) {
					hint = fmt.Sprintf(" [worktree_synced=yes branch=%s]", cmp.Or(strings.TrimSpace(tk.WorktreeBranch), "worktree"))
				} else {
					hint = " [worktree_synced=no; unlanded worktree/branch possible]"
				}
			}
			fmt.Fprintf(&b, "- %s (id=%s, status=%s)%s\n", label, tk.ID, tk.Status, hint)
		}
		b.WriteString("\n[Coordinator action: check cluster state and decide which tasks to resume, re-dispatch, or cancel. Reply with ONLY `NO_REPLY` if no user update is needed.]")
		_, _, _, _ = h.HandleInputAsyncWithReceipt(bid, b.String(), SendOptions{
			Source: "system:cluster_rejoin",
			Hop:    1,
		})
	}
}
