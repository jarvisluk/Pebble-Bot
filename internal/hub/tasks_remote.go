package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const maxIdleRemoteBridges = 64

type remoteTaskBridge struct {
	mu                sync.Mutex
	taskID            string
	bot               config.BotConfig
	permMode, nodeID  string
	activeDispatchSeq int64
	sawNodeStart      bool
	idleAt            time.Time
	queue             []node.AgentEvent
	notifyCh          chan struct{}
}

func newRemoteTaskBridge(taskID, nodeID string, bot config.BotConfig, permMode string, dispatchSeq int64) *remoteTaskBridge {
	return &remoteTaskBridge{taskID: taskID, nodeID: nodeID, bot: bot, permMode: permMode, activeDispatchSeq: dispatchSeq, notifyCh: make(chan struct{}, 1)}
}
func (b *remoteTaskBridge) setTurnContext(bot config.BotConfig, permMode string, dispatchSeq int64) {
	b.mu.Lock()
	b.bot, b.permMode, b.activeDispatchSeq, b.idleAt, b.queue = bot, permMode, dispatchSeq, time.Time{}, nil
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
	if evt.Type == node.AgentEventStatus || evt.Type == node.AgentEventChunk || evt.Type == node.AgentEventToolUse || evt.Type == node.AgentEventDone {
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
	return h.validateRemoteAgentNodeWithContext(nil, deviceID)
}
func (h *Hub) validateRemoteAgentNodeWithContext(ctx context.Context, deviceID string) (node.NodeInfo, error) {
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
					_, _, meshCaps, _ := h.lookupMeshPeerCapabilitySnapshot(id, peerID)
					if len(meshCaps) > 0 {
						merged := make([]string, 0, len(info.Capabilities)+len(meshCaps))
						merged = append(merged, info.Capabilities...)
						merged = append(merged, meshCaps...)
						info.Capabilities = protocol.NormalizeCapabilities(merged)
					}
					return info, nil
				}
			}
			capRec, hasCap, caps, _ := h.lookupMeshPeerCapabilitySnapshot(id, peerID)
			if len(caps) == 0 && ctx != nil {
				if probed := h.probeMeshPeerCapabilitiesIfNeeded(ctx, id, peerID); len(probed) > 0 {
					caps = probed
				}
			}
			tier := protocol.PeerPriorityStandard
			weight := protocol.DefaultWeightStandard
			name := id
			perms := []string{node.PermAgent, node.PermExec, node.PermFiles}
			var workspaces []node.NodeWorkspace
			var restrictWS bool
			var maxPerm, ver string
			var protoVer int
			if hasCap {
				tier = capRec.EffectiveTier()
				weight = capRec.EffectiveWeight()
				if tier == protocol.PeerPriorityClientOnly {
					return node.NodeInfo{}, fmt.Errorf("remote device %q has priorityTier %q and cannot run agent tasks", id, protocol.PeerPriorityClientOnly)
				}
				if capRec.PermsKnown {
					perms = append([]string(nil), capRec.Permissions...)
					if !slices.Contains(perms, node.PermAgent) {
						return node.NodeInfo{}, fmt.Errorf("remote device %q does not have %q permission enabled", id, node.PermLabel(node.PermAgent))
					}
				}
				if n := strings.TrimSpace(capRec.Name); n != "" {
					name = n
				}
				restrictWS = capRec.RestrictWorkspaces
				maxPerm = strings.TrimSpace(capRec.MaxPermissionMode)
				ver = strings.TrimSpace(capRec.Version)
				protoVer = capRec.ProtocolVersion
				if len(capRec.Workspaces) > 0 {
					workspaces = make([]node.NodeWorkspace, 0, len(capRec.Workspaces))
					for _, ws := range capRec.Workspaces {
						syncEnabled := ws.SyncEnabled
						workspaces = append(workspaces, node.NodeWorkspace{
							ID:          ws.ID,
							Name:        ws.Name,
							Path:        ws.Path,
							IsGit:       ws.IsGit,
							ProjectID:   ws.ProjectID,
							SyncEnabled: &syncEnabled,
						})
					}
				}
			}
			return node.NodeInfo{
				ID:                 id,
				Name:               name,
				Connected:          true,
				Transport:          "mesh",
				PriorityTier:       tier,
				PriorityWeight:     weight,
				Permissions:        perms,
				ProtocolVersion:    protoVer,
				Capabilities:       caps,
				Version:            ver,
				Workspaces:         workspaces,
				RestrictWorkspaces: restrictWS,
				MaxPermissionMode:  maxPerm,
				MeshPeerID:         peerID.String(),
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
	st := h.taskStateLocked(taskID)
	if b := st.remoteBridge; b != nil && b.nodeID == nodeID {
		if prevBot, _ := b.snapshotBot(); prevBot.Harness == bot.Harness && prevBot.Model == bot.Model {
			b.setTurnContext(bot, permMode, dispatchSeq)
			return b, true
		}
	}
	b := newRemoteTaskBridge(taskID, nodeID, bot, permMode, dispatchSeq)
	st.remoteBridge = b
	return b, false
}
func (h *Hub) removeRemoteBridge(taskID string) {
	var nodeID string
	h.tasksMu.Lock()
	if st := h.getTaskStateLocked(taskID); st != nil && st.remoteBridge != nil {
		nodeID = st.remoteBridge.nodeID
		st.remoteBridge = nil
		h.gcTaskStateLocked(taskID)
	}
	h.tasksMu.Unlock()
	h.evictRemoteExecutorTask(nodeID, taskID)
	h.revokeRemoteTaskTempWorkspaceGrants(taskID)
	if h.nodes != nil {
		h.nodes.RemoveAgentTask(taskID)
	}
}
func (h *Hub) evictRemoteBridge(taskID string) { h.removeRemoteBridge(taskID) }
func (h *Hub) markRemoteBridgeIdle(taskID string) {
	now := time.Now()
	var evicted []string
	h.tasksMu.Lock()
	if st := h.getTaskStateLocked(taskID); st != nil && st.remoteBridge != nil {
		b := st.remoteBridge
		b.mu.Lock()
		b.idleAt = now
		b.mu.Unlock()
	}
	type idleEntry struct {
		id     string
		idleAt time.Time
	}
	var idleList []idleEntry
	for tid, st := range h.tasks {
		if st == nil || st.remoteBridge == nil || st.run != nil {
			continue
		}
		b := st.remoteBridge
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
			id := idleList[i].id
			if st := h.getTaskStateLocked(id); st != nil {
				st.remoteBridge = nil
				h.gcTaskStateLocked(id)
			}
			evicted = append(evicted, id)
		}
	}
	h.tasksMu.Unlock()
	for _, tid := range evicted {
		h.evictRemoteExecutorTask("", tid)
		h.revokeRemoteTaskTempWorkspaceGrants(tid)
	}
	if h.nodes != nil {
		for _, tid := range evicted {
			h.nodes.RemoveAgentTask(tid)
		}
	}
}
func (h *Hub) buildRemoteContextSummary(bot config.BotConfig, isComputerUse bool) string {
	// Shared global rules (_shared/USER.md) are now injected in full via SystemPromptAppend
	// (never truncated into ContextSummary) across all remote tasks.
	return ""
}

const (
	maxSubagentContractRunes     = 1500
	maxRelatedProjectRulesRunes  = 1500
)

func extractSubagentContractSection(workspace string, maxRunes int) string {
	ws := strings.TrimSpace(workspace)
	if ws == "" || maxRunes <= 0 {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(ws, "AGENTS.md"))
	if err != nil || len(raw) == 0 {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.EqualFold(trimmed, "## Subagent Contract") {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	var out []string
	out = append(out, lines[start])
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "## ") {
			break
		}
		out = append(out, lines[i])
	}
	return truncateRunesSummary(strings.TrimSpace(strings.Join(out, "\n")), maxRunes)
}

func (h *Hub) buildRelatedProjectsRulesBlock(ctx context.Context, bot config.BotConfig, primaryProjectID string, relatedIDs []string) string {
	if len(relatedIDs) == 0 {
		return ""
	}
	primaryNorm := strings.ToLower(strings.TrimSpace(primaryProjectID))
	seen := make(map[string]bool, len(relatedIDs))
	remaining := maxRelatedProjectRulesRunes
	var sections []string
	for _, rawID := range relatedIDs {
		if remaining <= 0 {
			break
		}
		projID := strings.TrimSpace(rawID)
		if projID == "" || strings.ContainsAny(projID, `/\`) {
			continue
		}
		norm := strings.ToLower(projID)
		if norm == primaryNorm || seen[norm] {
			continue
		}
		if !bot.CanAccessProject(projID) {
			continue
		}
		seen[norm] = true
		pctxCtx, pctxCancel := context.WithTimeout(ctx, 2*time.Second)
		pctx, pErr := h.GetProjectContext(pctxCtx, ProjectContextRequest{ProjectID: projID})
		pctxCancel()
		if pErr != nil {
			log.Printf("[project_ctx] collect failed bot=%s related_project=%s err=%v", bot.ID, projID, pErr)
			continue
		}
		if pctx == nil || len(pctx.Rules) == 0 {
			continue
		}
		var sb strings.Builder
		sb.WriteString("[Related Repo Rules: ")
		sb.WriteString(projID)
		sb.WriteString("]\n")
		for _, r := range pctx.Rules {
			sb.WriteString("- `")
			sb.WriteString(r.Path)
			sb.WriteByte('`')
			if r.Description != "" {
				sb.WriteString(": ")
				sb.WriteString(r.Description)
			}
			sb.WriteByte('\n')
		}
		sec := strings.TrimSpace(sb.String())
		if sec == "" {
			continue
		}
		rc := utf8.RuneCountInString(sec)
		if rc > remaining {
			sec = truncateRunesSummary(sec, remaining)
			remaining = 0
		} else {
			remaining -= rc
		}
		sections = append(sections, sec)
	}
	return strings.Join(sections, "\n\n")
}
func truncateRunesSummary(s string, max int) string {
	if s = strings.TrimSpace(s); s == "" || max <= 0 || len(s) <= max {
		return s
	}
	count := 0
	cut := 0
	for i := range s {
		if count == max-1 {
			cut = i
		}
		if count == max {
			if max <= 1 {
				return s[:i]
			}
			return strings.TrimSpace(s[:cut]) + "…"
		}
		count++
	}
	return s
}
func normalizeRemoteAgentError(errMsg string) string {
	msg := strings.TrimSpace(errMsg)
	if lower := strings.ToLower(msg); strings.Contains(lower, "remote device node disconnected") || strings.Contains(lower, "remote device node offline") || strings.Contains(lower, "remote device offline") {
		return "remote device offline"
	}
	return cmp.Or(msg, "remote task failed")
}
type remoteTaskReceiptMeta struct {
	sysPromptAppend          string
	subagentContractIncluded bool
	projectMemoryInjected    bool
}

func (h *Hub) emitTaskNotice(taskID, botID, code, message string, details map[string]any) {
	if h == nil || h.store == nil {
		return
	}
	taskID = strings.TrimSpace(taskID)
	code = strings.TrimSpace(code)
	message = strings.TrimSpace(message)
	if taskID == "" || code == "" || message == "" {
		return
	}
	detailsKey := ""
	if len(details) > 0 {
		if b, err := json.Marshal(details); err == nil {
			detailsKey = string(b)
		}
	}
	dedupKey := code + "|" + detailsKey
	h.tasksMu.Lock()
	if len(h.tasks) > maxTaskFrozenSysPrompts {
		for id, st := range h.tasks {
			if id == taskID || st == nil || st.run != nil || len(st.emittedNotices) == 0 {
				continue
			}
			st.emittedNotices = nil
			h.gcTaskStateLocked(id)
			if len(h.tasks) <= maxTaskFrozenSysPrompts {
				break
			}
		}
	}
	st := h.taskStateLocked(taskID)
	if st.emittedNotices == nil {
		st.emittedNotices = make(map[string]struct{}, 4)
	}
	if _, exists := st.emittedNotices[dedupKey]; exists {
		h.tasksMu.Unlock()
		return
	}
	st.emittedNotices[dedupKey] = struct{}{}
	h.tasksMu.Unlock()

	payload := map[string]any{
		"code":    code,
		"message": message,
	}
	if len(details) > 0 {
		payload["details"] = details
	}
	if ev, err := h.store.AppendBotTaskEvent(taskID, botID, state.TaskEventNotice, payload); err == nil {
		h.broadcast(Event{Type: "task_event", BotID: botID, Payload: ev})
	}
}

type remoteTaskEnvPayload struct {
	userEnv          map[string]string
	sensitiveEnvKeys []string
	vaultSecrets     []string
	setupCommand     string
}

func (h *Hub) prepareRemoteTaskEnvAndSetup(task *state.BotTask, bot config.BotConfig, req TaskSpawnRequest, brainNodeID string, nodeInfo node.NodeInfo) remoteTaskEnvPayload {
	var out remoteTaskEnvPayload
	if h == nil || task == nil {
		return out
	}
	vaultEnv, missingRefs, vaultErr := h.ResolveExecutionVaultEnvForTarget(bot, req.EnvRefs, task.ID, brainNodeID)
	if vaultErr != nil {
		details := map[string]any{}
		if len(missingRefs) > 0 {
			details["refs"] = missingRefs
		}
		h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeVaultUnavailable, "Vault is unavailable; configured environment variable references could not be injected.", details)
	} else if len(missingRefs) > 0 {
		h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeVaultEnvRefMissing, fmt.Sprintf("Some Vault environment variable references are missing or unauthorized for node %q: %s", brainNodeID, strings.Join(missingRefs, ", ")), map[string]any{"refs": missingRefs, "nodeId": brainNodeID})
	}

	rawUserEnv := make(map[string]string, len(vaultEnv)+len(bot.Env))
	sensitiveSet := make(map[string]struct{}, len(vaultEnv))
	for k, v := range vaultEnv {
		if k == "" {
			continue
		}
		rawUserEnv[k] = v
		if v != "" {
			sensitiveSet[k] = struct{}{}
		}
	}
	for k, v := range bot.Env {
		if k == "" {
			continue
		}
		rawUserEnv[k] = v
		delete(sensitiveSet, k)
	}

	filteredUserEnv, blockedKeys := config.FilterRemoteUserEnv(rawUserEnv)
	clear(rawUserEnv)
	if len(blockedKeys) > 0 {
		h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeRemoteEnvKeysBlocked, fmt.Sprintf("Blocked restricted remote environment variable(s): %s", strings.Join(blockedKeys, ", ")), map[string]any{"keys": blockedKeys})
	}

	var sensitiveKeys []string
	var vaultSecrets []string
	for k := range sensitiveSet {
		if v, ok := filteredUserEnv[k]; ok && v != "" {
			sensitiveKeys = append(sensitiveKeys, k)
			vaultSecrets = append(vaultSecrets, v)
		}
	}
	if len(sensitiveKeys) > 1 {
		sort.Strings(sensitiveKeys)
	}

	setupCmd := firstNonEmptyTrimmed(req.RuntimeSetupCommand, bot.SetupCommand)

	// Enforce unified capability checks across both WS nodes and Mesh peers.
	// Never transmit secrets to a remote node that lacks CapNodeRemoteEnv.
	if len(filteredUserEnv) > 0 && !nodeInfo.HasCapability(protocol.CapNodeRemoteEnv) {
		h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeRemoteNodeEnvUnsupported, fmt.Sprintf("Remote node %q does not support remote environment variable injection; upgrade the node to enable it.", brainNodeID), map[string]any{"nodeId": brainNodeID})
		clear(filteredUserEnv)
		filteredUserEnv = nil
		sensitiveKeys = nil
	}
	if setupCmd != "" && !nodeInfo.HasCapability(protocol.CapNodeRemoteSetup) {
		h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeRemoteSetupSkippedUnsupported, fmt.Sprintf("Remote node %q does not support remote setup commands; upgrade the node to enable it.", brainNodeID), map[string]any{"nodeId": brainNodeID})
		setupCmd = ""
	}

	out.userEnv = filteredUserEnv
	out.sensitiveEnvKeys = sensitiveKeys
	out.vaultSecrets = vaultSecrets
	out.setupCommand = setupCmd
	return out
}

func (h *Hub) executeRemoteBotTaskTurn(ctx context.Context, task *state.BotTask, bot config.BotConfig, permMode, hubURL string, extraEnv map[string]string, prompt string, attachments []harness.Attachment, req TaskSpawnRequest, isFollowUp bool, dispatchSeq int64, excludeEventSeqs map[int64]bool) (*harness.TurnResult, remoteTaskReceiptMeta, error) {
	brainNodeID := strings.TrimSpace(task.DeviceID)
	placementRec, hasPlacement := h.getTaskPlacementRecord(task.ID)
	if hasPlacement && !placementRec.Decision.BrainIsLocal && strings.TrimSpace(placementRec.Decision.BrainPeerID) != "" {
		brainNodeID = strings.TrimSpace(placementRec.Decision.BrainPeerID)
	}
	nodeInfo, err := h.validateRemoteAgentNodeWithContext(ctx, brainNodeID)
	if err != nil {
		return nil, remoteTaskReceiptMeta{}, err
	}
	bridge, existed := h.getOrCreateRemoteBridge(task.ID, brainNodeID, bot, permMode, dispatchSeq)
	remoteExec := h.remoteExecutorForExecution(brainNodeID)
	envPayload := h.prepareRemoteTaskEnvAndSetup(task, bot, req, brainNodeID, nodeInfo)
	defer clear(envPayload.userEnv)
	if !existed || !bridge.hasStartedOnNode() {
		if tracker, ok := remoteExec.(meshRemoteTaskTracker); ok {
			tracker.EvictTask(task.ID)
		}
	}
	turnCtx, pauseGroup, turnCancel := prepareTaskTurnTimeout(ctx, req.TimeoutSec, permMode, task.Kind)
	defer turnCancel()
	activeRun := h.lookupTaskRun(task.ID)
	if activeRun != nil {
		activeRun.setActivePauseGroup(pauseGroup)
		defer activeRun.setActivePauseGroup(nil)
		activeRun.clearPendingReads()
		for seq := range excludeEventSeqs {
			activeRun.addPendingInitialEvent(seq)
		}
	}
	isComputerUse := strings.EqualFold(strings.TrimSpace(req.MCPRole), "computer_use") || strings.EqualFold(strings.TrimSpace(extraEnv["PEBBLE_MCP_ROLE"]), "computer_use")
	var sysPromptParts []string
	var subagentContractIncluded bool
	if !isComputerUse && task != nil {
		if plat := strings.TrimSpace(subtaskPlatformInstructions(*task)); plat != "" {
			sysPromptParts = append(sysPromptParts, plat)
		}
		if userBlock := formatSharedUserRulesBlock(h.SharedUserMD()); userBlock != "" {
			sysPromptParts = append(sysPromptParts, userBlock)
		}
		if contract := extractSubagentContractSection(bot.Workspace, maxSubagentContractRunes); contract != "" {
			sysPromptParts = append(sysPromptParts, contract)
			subagentContractIncluded = true
		}
	}
	if !isComputerUse && hasPlacement && placementRec.Decision.IsSplit() {
		if splitInstr := strings.TrimSpace(buildSplitPlacementInstructions(placementRec)); splitInstr != "" {
			sysPromptParts = append(sysPromptParts, splitInstr)
		}
	}
	sysPromptAppend, contextSummary := strings.Join(sysPromptParts, "\n\n"), ""
	receiptMeta := remoteTaskReceiptMeta{
		sysPromptAppend:          sysPromptAppend,
		subagentContractIncluded: subagentContractIncluded,
		projectMemoryInjected:    false,
	}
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
				pctx, pErr := h.GetProjectContext(pctxCtx, ProjectContextRequest{ProjectID: pid, Ref: strings.TrimSpace(req.FromRef)})
				pctxCancel()
				if pErr != nil {
					log.Printf("[project_ctx] collect failed task=%s project=%s ref=%q err=%v", task.ID, pid, strings.TrimSpace(req.FromRef), pErr)
				} else if pctx != nil && !pctx.IsEmpty() {
					if block := strings.TrimSpace(pctx.FormatForCoordinator()); block != "" {
						contextSummary += "\n\n" + block
					}
				}
			}
		}
		if len(req.RelatedProjects) > 0 {
			if relBlock := h.buildRelatedProjectsRulesBlock(turnCtx, bot, strings.TrimSpace(req.ProjectID), req.RelatedProjects); relBlock != "" {
				if contextSummary != "" {
					contextSummary += "\n\n" + relBlock
				} else {
					contextSummary = relBlock
				}
			}
		}
	}
	streamer := h.newTaskLiveStreamer(task, brainNodeID)
	defer streamer.Close()
	trackInFlight := h.store != nil && !req.ManagedDelivery && taskSupportsPersistentSession(task.Kind)
	runID := ""
	var progressTracker *inFlightProgressTracker
	if trackInFlight {
		if strings.TrimSpace(req.InFlightRunID) != "" {
			runID = strings.TrimSpace(req.InFlightRunID)
		} else {
			runID = makeTaskTurnRunID(task.ID, dispatchSeq)
		}
		_ = h.store.UpsertInFlightRun(serializeTaskInFlightRun(runID, *task, bot, task.RuntimeSessionID, dispatchSeq, prompt, attachments, req, req.Hop, isFollowUp, false, req.RecoveryCount, "", brainNodeID))
		progressTracker = newInFlightProgressTracker(h.store, runID)
	}
	remoteBot := bot
	remoteBot.Workspace = ""
	remoteBot.Env = nil
	remoteBot.SetupCommand = ""
	rawOnText := func(chunk string) {
		harness.TouchTurnTimeout(turnCtx)
		bridge.markStartedOnNode()
		if progressTracker != nil {
			progressTracker.onText(chunk)
		}
		if chunk != "" {
			h.markTaskInitialRead(task, activeRun)
			streamer.AppendText(chunk)
		}
		if req.OnText != nil {
			req.OnText(chunk)
		}
	}
	wrappedRedactOpts, finalizeRedaction := harness.WrapRunOptionsWithRedaction(harness.RunOptions{
		RedactSecrets: envPayload.vaultSecrets,
		OnText:        rawOnText,
	})
	sentUserEnv := len(envPayload.userEnv) > 0
	sentSetupCmd := strings.TrimSpace(envPayload.setupCommand) != ""
	turnReq := execplane.TurnRequest{
		TaskID: task.ID, DispatchSeq: dispatchSeq, IsFollowUp: isFollowUp && existed && bridge.hasStartedOnNode(), Bot: remoteBot, Prompt: prompt, Attachments: attachments, SessionID: task.RuntimeSessionID, NoPool: true, SkipWorkspaceWrites: true, WorkspaceSandbox: bot.WorkspaceSandbox, PermissionMode: permMode, Workdir: task.Workdir, WorkspaceID: task.WorkspaceID, Isolation: task.Isolation, WorktreePath: task.WorktreePath, WorktreeBranch: task.WorktreeBranch, BaseRef: task.BaseRef, ContextSummary: contextSummary, SystemPromptAppend: sysPromptAppend, MCPHubURL: hubURL, TimeoutSec: bot.TimeoutSec, ExtraEnv: extraEnv, UserEnv: envPayload.userEnv, SensitiveEnvKeys: envPayload.sensitiveEnvKeys, SetupCommand: envPayload.setupCommand,
		OnText: wrappedRedactOpts.OnText,
		OnThought: func(chunk string) {
			if chunk != "" {
				harness.TouchTurnTimeout(turnCtx)
				bridge.markStartedOnNode()
				h.recordTaskProgress(task.ID, "")
			}
		},
		OnPlan: func(plan harness.PlanProgress) {
			harness.TouchTurnTimeout(turnCtx)
			bridge.markStartedOnNode()
			h.recordTaskProgress(task.ID, plan.Current)
		},
		OnNotice: func(code, message string, details map[string]any) {
			redactedMsg := harness.RedactString(message, envPayload.vaultSecrets)
			h.emitTaskNotice(task.ID, task.BotID, code, redactedMsg, details)
		},
		OnRemoteCaps: func(caps []string) {
			if peerID, ok := h.ResolveDeviceMeshPeer(brainNodeID); ok && !peerID.IsZero() && len(caps) > 0 {
				h.recordMeshObservedCapabilities(peerID, caps, false)
			}
			if sentUserEnv && !slices.Contains(caps, protocol.CapNodeRemoteEnv) {
				h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeRemoteNodeEnvUnsupported, fmt.Sprintf("Remote node %q did not confirm remote environment variable support; upgrade the node to enable it.", brainNodeID), map[string]any{"nodeId": brainNodeID})
			}
			if sentSetupCmd && !slices.Contains(caps, protocol.CapNodeRemoteSetup) {
				h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeRemoteSetupSkippedUnsupported, fmt.Sprintf("Remote node %q did not confirm remote setup command support; upgrade the node to enable it.", brainNodeID), map[string]any{"nodeId": brainNodeID})
			}
		},
		OnToolUse: func(toolName string) {
			harness.TouchTurnTimeout(turnCtx)
			bridge.markStartedOnNode()
			if progressTracker != nil {
				progressTracker.onTool(toolName)
			}
			if toolName != "" {
				h.markTaskInitialRead(task, activeRun)
				streamer.RecordTool(toolName)
			}
			if req.OnToolUse != nil {
				req.OnToolUse(toolName)
			}
		},
		OnToolState: func(openCount int, activeTool string) {
			harness.TouchTurnTimeout(turnCtx)
			bridge.markStartedOnNode()
			h.recordTaskToolState(task.ID, openCount, normalizeHubToolName(activeTool))
		},
		OnHeartbeat: func() {
			h.recordTaskHeartbeat(task.ID)
		},
		OnReconnectState: func(reconnecting bool, attempt int, rerr error) {
			if reconnecting {
				log.Printf("[tasks] remote mesh stream reconnecting task=%s device=%s attempt=%d err=%v", task.ID, brainNodeID, attempt, rerr)
			} else {
				harness.TouchTurnTimeout(turnCtx)
				log.Printf("[tasks] remote mesh stream reattach settled task=%s device=%s attempts=%d err=%v", task.ID, brainNodeID, attempt, rerr)
			}
			h.recordTaskReconnectState(task.ID, reconnecting, attempt)
		},
		OnUsage: func(usedTokens, windowTokens int) {
			harness.TouchTurnTimeout(turnCtx)
			bridge.markStartedOnNode()
			h.emitTaskLiveUsage(task.ID, usedTokens, windowTokens)
		},
		OnSteerConsumed: func() {
			h.markTaskSteeredRead(task, activeRun)
		},
		OnStatus: func(rawStatus string) {
			bridge.markStartedOnNode()
			if st := strings.TrimSpace(rawStatus); (st == state.TaskStatusRunning || st == state.TaskStatusQueued) && h.store != nil {
				var updatedTask state.BotTask
				var didUpdate bool
				h.tasksMu.Lock()
				if run := h.activeTaskRunLocked(task.ID); run != nil && !run.isCancelled() {
					if cur, ok, gErr := h.store.GetBotTask(task.ID); gErr == nil && ok && !state.IsTaskTerminalStatus(cur.Status) && cur.Status != st && cur.Status != state.TaskStatusWaitingApproval && cur.Status != state.TaskStatusWaitingQuestion && cur.Status != state.TaskStatusWaitingSecret && cur.Status != state.TaskStatusWaitingTakeover {
						if cur.Status = st; dispatchSeq > 0 {
							if updated, uErr := h.store.UpdateBotTaskFenced(cur, dispatchSeq); uErr == nil && updated {
								updatedTask, didUpdate = cur, true
								run.setQueued(st == state.TaskStatusQueued)
							}
						} else if h.store.UpdateBotTask(cur) == nil {
							updatedTask, didUpdate = cur, true
							run.setQueued(st == state.TaskStatusQueued)
						}
					}
				}
				h.tasksMu.Unlock()
				if didUpdate {
					h.hydrateTaskLiveState(&updatedTask)
					_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": st})
					h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: updatedTask})
				}
			}
		},
		OnCheckpoint: func(ckpt string) {
			if ckpt = strings.TrimSpace(ckpt); ckpt != "" {
				if task.CheckpointRef = ckpt; h.store != nil {
					_ = h.store.UpdateBotTaskCheckpoint(task.ID, ckpt)
				}
			}
		},
		OnPermissionClamped: func(info execplane.PermissionClampInfo) {
			if strings.TrimSpace(info.DeviceID) == "" {
				info.DeviceID = brainNodeID
			}
			h.recordTaskPermissionClamp(task, dispatchSeq, info)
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
	if werr, isWSUnauth := protocol.AsWorkspaceNotAuthorized(err); isWSUnauth {
		targetPath := cmp.Or(strings.TrimSpace(werr.Path), strings.TrimSpace(task.Workdir), strings.TrimSpace(task.WorkspaceID))
		if authErr := h.HandleWorkspaceNotAuthorized(turnCtx, WorkspaceAuthPromptRequest{
			BotID:       task.BotID,
			TaskID:      task.ID,
			TaskKind:    task.Kind,
			Trigger:     task.Trigger,
			TaskTitle:   task.Title,
			TaskSummary: task.Prompt,
			DeviceID:    brainNodeID,
			Path:        targetPath,
			MCPRole:     req.MCPRole,
		}, err); authErr != nil {
			err = authErr
		} else {
			if tracker, ok := remoteExec.(meshRemoteTaskTracker); ok {
				tracker.EvictTask(task.ID)
			}
			turnReq.IsFollowUp = false
			res, err = remoteExec.RunTurn(turnCtx, turnReq)
		}
	}
	res, err = finalizeRedaction(res, err)
	if activeRun != nil {
		if err == nil {
			h.markTaskAllPendingRead(task, activeRun)
		} else {
			activeRun.clearPendingReads()
		}
	}
	tools := streamer.Close()
	if tracker, ok := remoteExec.(meshRemoteTaskTracker); ok && tracker.HasStartedTask(task.ID) {
		bridge.markStartedOnNode()
	}
	if res != nil && len(res.Tools) == 0 && len(tools) > 0 {
		res.Tools = tools
	}
	if err != nil && trackInFlight && h.isClosed() && errors.Is(turnCtx.Err(), context.Canceled) {
		explicitCancel := activeRun != nil && activeRun.isCancelled()
		if !explicitCancel && h.shouldAutoRecoverShutdown(false, false, req.RecoveryCount) {
			rtID := task.RuntimeSessionID
			if res != nil && strings.TrimSpace(res.SessionID) != "" {
				rtID = strings.TrimSpace(res.SessionID)
			}
			progressTracker.flush(rtID)
			return nil, receiptMeta, errTaskShutdownRecoverable
		}
	}
	if trackInFlight {
		h.clearInFlightRun(runID, false)
	}
	return res, receiptMeta, err
}
func (h *Hub) handleRemoteNodeOffline(nodeID string, activeTaskIDs []string) {
	nodeID = strings.TrimSpace(nodeID)
	if h == nil || h.isClosed() || nodeID == "" {
		return
	}
	seen := make(map[string]bool, len(activeTaskIDs))
	for _, tid := range activeTaskIDs {
		if tid != "" {
			seen[tid] = true
		}
	}
	h.tasksMu.Lock()
	bridges := make([]*remoteTaskBridge, 0, len(seen))
	for tid, st := range h.tasks {
		if st == nil || st.remoteBridge == nil {
			continue
		}
		b := st.remoteBridge
		if b.nodeID == nodeID || seen[tid] {
			seen[tid], bridges = true, append(bridges, b)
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
	hostName := h.resolveDeviceDisplayName(nodeID)
	h.notePrimaryHostOfflineFromFailover(nodeID, hostName)

	var (
		settledTaskIDs []string
		affected       []state.BotTask
		pausedDeps     []state.BotTask
	)
	seenSettled := make(map[string]bool, len(seen))
	seenAffected := make(map[string]bool, len(seen))
	seenDeps := make(map[string]bool)

	processTask := func(tk state.BotTask) {
		if tk.ID == "" || seenSettled[tk.ID] {
			return
		}
		seenSettled[tk.ID] = true
		settledTaskIDs = append(settledTaskIDs, tk.ID)
		h.CancelApprovalsByTask(tk.ID)
		h.CancelQuestionsByTask(tk.ID)
		h.CancelSecretsByTask(tk.ID)
		if h.desktop != nil {
			h.desktop.CancelTakeoversByTask(tk.ID)
		}
		pausedTask, deps, changed := h.pauseTaskForOfflineHostFenced(tk, nodeID, hostName, tk.DispatchSeq, false)
		if changed && !seenAffected[pausedTask.ID] {
			seenAffected[pausedTask.ID] = true
			if pausedTask.Kind == state.TaskKindRoutine && strings.TrimSpace(pausedTask.RoutineID) != "" {
				h.handleInterruptedRoutineForOfflineHost(pausedTask, nodeID, hostName)
			} else {
				affected = append(affected, pausedTask)
			}
		}
		for _, d := range deps {
			if !seenDeps[d.ID] {
				seenDeps[d.ID] = true
				pausedDeps = append(pausedDeps, d)
			}
		}
	}

	if h.store != nil {
		for tid := range seen {
			if tk, ok, err := h.store.GetBotTaskFresh(tid); err == nil && ok {
				processTask(tk)
			} else {
				settledTaskIDs = append(settledTaskIDs, tid)
				h.CancelApprovalsByTask(tid)
				h.CancelQuestionsByTask(tid)
				h.CancelSecretsByTask(tid)
				if h.desktop != nil {
					h.desktop.CancelTakeoversByTask(tid)
				}
			}
		}
		if hostTasks, err := h.store.ListActiveTasksForHost(nodeID, 200); err == nil {
			for _, tk := range hostTasks {
				processTask(tk)
			}
		}
		for _, status := range []string{state.TaskStatusQueued, state.TaskStatusRunning, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover} {
			tasks, err := h.store.ListBotTasks("", state.TaskListFilter{Status: status, Limit: 200})
			if err != nil {
				continue
			}
			for _, tk := range tasks {
				if tk.DeviceID != nodeID || !isRemoteAgentTask(tk.Kind, tk.DeviceID) {
					continue
				}
				processTask(tk)
			}
		}
	} else {
		for tid := range seen {
			settledTaskIDs = append(settledTaskIDs, tid)
			h.CancelApprovalsByTask(tid)
			h.CancelQuestionsByTask(tid)
			h.CancelSecretsByTask(tid)
			if h.desktop != nil {
				h.desktop.CancelTakeoversByTask(tid)
			}
		}
	}

	if len(affected) > 0 || len(pausedDeps) > 0 {
		h.wakeMainBotsForOfflineHost(nodeID, hostName, affected, pausedDeps)
	}
	h.CancelApprovalsByHost(nodeID)
	h.CancelQuestionsByHost(nodeID)
	h.CancelSecretsByHost(nodeID)
	h.CleanupHungDesktopLocksForOfflineHost(nodeID)
	h.CleanupTerminalsForOfflineHost(nodeID)
	h.DismissGhostChatCardsForOfflineHost(nodeID, settledTaskIDs)
	h.SweepDueWakeupsForOfflineHost(nodeID)
}
func (h *Hub) handleRemoteNodeReconnected(nodeID string, info node.NodeInfo, activeTaskIDs []string) {
	log.Printf("[tasks] remote node %s (%s) reconnected (activeTaskIds=%v)", nodeID, info.Name, activeTaskIDs)
	h.NotePeerHostOnline(nodeID)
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
	for tid, st := range h.tasks {
		if st == nil || st.remoteBridge == nil {
			continue
		}
		if st.remoteBridge.nodeID == nodeID && !activeSet[tid] && st.run == nil {
			st.remoteBridge = nil
			h.gcTaskStateLocked(tid)
			evictedOnReconnect = append(evictedOnReconnect, tid)
		}
	}
	h.tasksMu.Unlock()
	for _, tid := range evictedOnReconnect {
		h.evictRemoteExecutorTask(nodeID, tid)
	}
	if h.store == nil {
		return
	}
	for _, status := range []string{state.TaskStatusQueued, state.TaskStatusRunning, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover} {
		tasks, err := h.store.ListBotTasks("", state.TaskListFilter{Status: status, Limit: 200})
		if err != nil {
			continue
		}
		for _, t := range tasks {
			if t.DeviceID != nodeID || !isRemoteAgentTask(t.Kind, t.DeviceID) || activeSet[t.ID] {
				continue
			}
			h.tasksMu.Lock()
			hasRun := h.activeTaskRunLocked(t.ID) != nil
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
func (h *Hub) resolveDeviceDisplayName(deviceID string) string {
	id := strings.TrimSpace(deviceID)
	if id == "" || strings.EqualFold(id, "local") {
		if h != nil {
			ns := h.NodeSettings()
			return cmp.Or(strings.TrimSpace(ns.Name), strings.TrimSpace(h.HostID()), "local")
		}
		return "local"
	}
	if h == nil {
		return id
	}
	if h.nodes != nil {
		if info, ok := h.nodes.Get(id); ok && strings.TrimSpace(info.Name) != "" {
			return strings.TrimSpace(info.Name)
		}
	}
	st := h.execPlaneState()
	st.mu.Lock()
	if cap, ok := st.meshDeviceCaps[id]; ok && strings.TrimSpace(cap.Name) != "" {
		st.mu.Unlock()
		return strings.TrimSpace(cap.Name)
	}
	for _, cap := range st.meshDeviceCaps {
		if strings.EqualFold(strings.TrimSpace(cap.PeerID), id) && strings.TrimSpace(cap.Name) != "" {
			st.mu.Unlock()
			return strings.TrimSpace(cap.Name)
		}
	}
	st.mu.Unlock()
	h.lanesMu.RLock()
	if h.cfg != nil && h.cfg.Sync != nil {
		for _, peer := range h.cfg.Sync.Peers {
			if strings.EqualFold(strings.TrimSpace(peer.ID), id) && strings.TrimSpace(peer.Label) != "" {
				h.lanesMu.RUnlock()
				return strings.TrimSpace(peer.Label)
			}
		}
	}
	h.lanesMu.RUnlock()
	return id
}

func (h *Hub) recordTaskPermissionClamp(task *state.BotTask, dispatchSeq int64, info execplane.PermissionClampInfo) {
	if h == nil || task == nil {
		return
	}
	devID := strings.TrimSpace(info.DeviceID)
	if devID == "" {
		devID = strings.TrimSpace(task.DeviceID)
	}
	devName := strings.TrimSpace(info.DeviceName)
	if devName == "" && devID != "" {
		devName = h.resolveDeviceDisplayName(devID)
	}
	reason := strings.TrimSpace(info.Reason)
	if reason == "" {
		reason = execplane.PermissionClampReasonDeviceCeiling
	}
	clamp := &state.PermissionClampInfo{
		RequestedMode: strings.TrimSpace(info.RequestedMode),
		EffectiveMode: strings.TrimSpace(info.EffectiveMode),
		CeilingMode:   strings.TrimSpace(info.CeilingMode),
		DeviceID:      devID,
		DeviceName:    devName,
		Reason:        reason,
	}
	if clamp.EffectiveMode != "" {
		task.PermissionMode = clamp.EffectiveMode
	}
	task.PermissionClamp = clamp
	if h.store == nil {
		return
	}
	var updatedTask state.BotTask
	var didUpdate bool
	h.tasksMu.Lock()
	if cur, ok, gErr := h.store.GetBotTask(task.ID); gErr == nil && ok {
		if clamp.EffectiveMode != "" {
			cur.PermissionMode = clamp.EffectiveMode
		}
		cur.PermissionClamp = clamp
		if dispatchSeq > 0 {
			if updated, uErr := h.store.UpdateBotTaskFenced(cur, dispatchSeq); uErr == nil && updated {
				updatedTask, didUpdate = cur, true
			}
		} else if h.store.UpdateBotTask(cur) == nil {
			updatedTask, didUpdate = cur, true
		}
	}
	h.tasksMu.Unlock()
	if ev, evErr := h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventPermissionClamped, clamp); evErr == nil {
		h.broadcast(Event{Type: "task_event", BotID: task.BotID, Payload: ev})
	}
	if didUpdate {
		h.hydrateTaskLiveState(&updatedTask)
		h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: updatedTask})
	}
}

func (h *Hub) settleOrphanedRemoteTask(taskID, errMsg string) {
	if h == nil || h.store == nil {
		return
	}
	t, ok, err := h.store.GetBotTaskFresh(taskID)
	if err != nil || !ok || state.IsTaskTerminalStatus(t.Status) || t.Status == state.TaskStatusPausedOffline {
		return
	}
	if errMsg == "remote device offline" {
		hostID := cmp.Or(strings.TrimSpace(t.DeviceID), strings.TrimSpace(t.OriginHost), "remote")
		hostName := h.resolveDeviceDisplayName(hostID)
		if paused, deps, changed := h.pauseTaskForOfflineHostFenced(t, hostID, hostName, t.DispatchSeq, true); changed {
			h.wakeMainBotsForOfflineHost(hostID, hostName, []state.BotTask{paused}, deps)
		}
		return
	}
	h.settleTaskFailureFenced(&t, taskFailureSettleOpts{
		errMsg:             errMsg,
		cardSummary:        "Remote task ended",
		dispatchSeq:        t.DispatchSeq,
		requireNoActiveRun: true,
		notifyRippleFailed: true,
		notifyWaiters:      true,
	})
}
