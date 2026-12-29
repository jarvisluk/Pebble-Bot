package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	WorkspaceAuthApprovalKind     = "workspace_auth"
	WorkspaceAuthApprovalToolName = "remote_workspace"
)

func isWorkspaceAuthApproval(item PendingApproval) bool {
	return strings.EqualFold(strings.TrimSpace(item.Kind), WorkspaceAuthApprovalKind) ||
		strings.EqualFold(strings.TrimSpace(item.ToolName), WorkspaceAuthApprovalToolName)
}

func (h *Hub) SetRemoteWorkspaceHooks(
	addFn func(ctx context.Context, deviceID, path, name string) error,
	grantOnceFn func(ctx context.Context, deviceID string, req TempWorkspaceGrantRequest) error,
) {
	if h == nil {
		return
	}
	h.remoteWorkspaceHookMu.Lock()
	h.remoteWorkspaceAddHook = addFn
	h.remoteWorkspaceGrantOnceHook = grantOnceFn
	h.remoteWorkspaceHookMu.Unlock()
}

type TaskAuthMeta struct {
	Kind    string
	Trigger string
	Title   string
	Prompt  string
}

func (h *Hub) LookupTaskAuthMeta(taskID string) (TaskAuthMeta, bool) {
	if h == nil || h.store == nil {
		return TaskAuthMeta{}, false
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return TaskAuthMeta{}, false
	}
	t, ok, err := h.store.GetBotTask(tid)
	if err != nil || !ok {
		return TaskAuthMeta{}, false
	}
	return TaskAuthMeta{
		Kind:    strings.TrimSpace(t.Kind),
		Trigger: strings.TrimSpace(t.Trigger),
		Title:   strings.TrimSpace(t.Title),
		Prompt:  strings.TrimSpace(t.Prompt),
	}, true
}

func (h *Hub) LookupTaskPermissionMode(taskID string) (string, bool) {
	if h == nil || h.store == nil {
		return "", false
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return "", false
	}
	t, ok, err := h.store.GetBotTask(tid)
	if err != nil || !ok {
		return "", false
	}
	return h.effectiveTaskPermissionMode(t), true
}

func (h *Hub) resolveRemoteDeviceDisplayName(deviceID string) string {
	id := strings.TrimSpace(deviceID)
	if id == "" || h == nil {
		return id
	}
	if h.nodes != nil {
		if info, ok := h.nodes.Get(id); ok && strings.TrimSpace(info.Name) != "" {
			return strings.TrimSpace(info.Name)
		}
	}
	if st := h.execPlaneState(); st != nil {
		lowerID := strings.ToLower(id)
		st.mu.Lock()
		if cap, ok := st.meshDeviceCaps[lowerID]; ok && strings.TrimSpace(cap.Name) != "" {
			name := strings.TrimSpace(cap.Name)
			st.mu.Unlock()
			return name
		}
		st.mu.Unlock()
	}
	h.projectsMu.Lock()
	if st, ok := h.meshPeerWorkspaces[strings.ToLower(id)]; ok && strings.TrimSpace(st.PeerName) != "" {
		name := strings.TrimSpace(st.PeerName)
		h.projectsMu.Unlock()
		return name
	}
	h.projectsMu.Unlock()
	h.lanesMu.RLock()
	if h.cfg != nil && h.cfg.Sync != nil {
		for _, sp := range h.cfg.Sync.Peers {
			if strings.EqualFold(strings.TrimSpace(sp.ID), id) && strings.TrimSpace(sp.Label) != "" {
				name := strings.TrimSpace(sp.Label)
				h.lanesMu.RUnlock()
				return name
			}
		}
	}
	h.lanesMu.RUnlock()
	return id
}

func isNonInteractiveWorkspaceAuthTrigger(trigger string) bool {
	t := strings.ToLower(strings.TrimSpace(trigger))
	if t == "" {
		return false
	}
	switch t {
	case "cron", "webhook", "schedule", "routine":
		return true
	}
	return strings.HasPrefix(t, "cron:") ||
		strings.HasPrefix(t, "webhook:") ||
		strings.HasPrefix(t, "schedule:") ||
		strings.HasPrefix(t, "routine:")
}

func formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, reason string) string {
	devLabel := strings.TrimSpace(deviceName)
	id := strings.TrimSpace(deviceID)
	if devLabel == "" {
		devLabel = cmp.Or(id, "remote device")
	}
	devFull := devLabel
	if id != "" && !strings.EqualFold(devLabel, id) {
		devFull = fmt.Sprintf("%s (%s)", devLabel, id)
	}
	pathPart := strings.TrimSpace(targetPath)
	if pathPart == "" {
		pathPart = "(unspecified path)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Folder %q is not authorized on device %s", pathPart, devFull)
	if r := strings.TrimSpace(reason); r != "" {
		fmt.Fprintf(&b, " (%s)", r)
	}
	fmt.Fprintf(&b, ". Folder restrictions apply when the device enables Restrict to authorized folders or the effective permission mode is \"ask\". Add this folder (or disable folder restriction) in Settings -> Devices -> %s -> Authorized Folders, or switch permission mode to \"auto\".", devLabel)
	return b.String()
}

type WorkspaceAuthPromptRequest struct {
	BotID           string
	TaskID          string
	TaskKind        string
	Trigger         string
	TaskTitle       string
	TaskSummary     string
	DeviceID        string
	Path            string
	MCPRole         string
	UseOneShotGrant bool
}

// HandleWorkspaceNotAuthorized handles an ErrCodeWorkspaceNotAuthorized failure:
//   - In non-interactive contexts (routines, cron/webhook/schedule triggers, no
//     valid bot session, closed hub, or cancelled ctx), it returns a clear
//     English error with device name, path, and Settings guidance without
//     creating an approval card.
//   - In interactive contexts, it prompts the user via Hub.RequestApprovalForTask
//     (human-only) and, upon allow_once or allow_always, registers the grant or
//     permanent workspace on the target device and returns nil so the caller
//     can retry once.
func (h *Hub) HandleWorkspaceNotAuthorized(ctx context.Context, req WorkspaceAuthPromptRequest, origErr error) error {
	deviceID := strings.TrimSpace(req.DeviceID)
	deviceName := h.resolveRemoteDeviceDisplayName(deviceID)
	targetPath := strings.TrimSpace(req.Path)
	if werr, ok := protocol.AsWorkspaceNotAuthorized(origErr); ok && strings.TrimSpace(werr.Path) != "" {
		targetPath = strings.TrimSpace(werr.Path)
	}

	if h == nil || h.isClosed() || ctx == nil || ctx.Err() != nil {
		reason := "non-interactive context"
		if ctx != nil && ctx.Err() != nil {
			reason = ctx.Err().Error()
		}
		return errors.New(formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, reason))
	}
	if strings.EqualFold(strings.TrimSpace(req.TaskKind), state.TaskKindRoutine) ||
		isNonInteractiveWorkspaceAuthTrigger(req.Trigger) ||
		strings.EqualFold(strings.TrimSpace(req.MCPRole), "watch_probe") {
		return errors.New(formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, "non-interactive background run"))
	}
	botID := strings.TrimSpace(req.BotID)
	if botID == "" {
		return errors.New(formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, "no active bot session for interactive approval"))
	}
	bot, ok := h.GetBot(botID)
	if !ok {
		return errors.New(formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, "no active bot session for interactive approval"))
	}
	if targetPath == "" {
		return errors.New(formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, "target folder path is empty"))
	}

	title := fmt.Sprintf("Authorize folder on %s", deviceName)
	summary := fmt.Sprintf("%s · %s", deviceName, targetPath)
	rawInput := map[string]any{
		"deviceId":    deviceID,
		"deviceName":  deviceName,
		"path":        targetPath,
		"taskTitle":   strings.TrimSpace(req.TaskTitle),
		"taskSummary": firstLineSummary(strings.TrimSpace(req.TaskSummary), 200),
	}
	permReq := harness.PermissionRequest{
		ToolName: WorkspaceAuthApprovalToolName,
		Kind:     WorkspaceAuthApprovalKind,
		Title:    title,
		Summary:  summary,
		RawInput: rawInput,
		Options: []harness.PermissionOption{
			{ID: "allow_once", Label: "Allow once", Kind: "allow_once"},
			{ID: "allow_always", Label: "Always allow", Kind: "allow_always"},
			{ID: "reject", Label: "Reject", Kind: "reject"},
		},
	}

	resp, err := h.RequestApprovalForTask(ctx, bot, strings.TrimSpace(req.TaskID), deviceID, config.PermissionModeAsk, permReq)
	if err != nil {
		reason := "approval cancelled or timed out"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "approval timed out"
		} else if errors.Is(err, context.Canceled) {
			reason = "approval cancelled"
		}
		return errors.New(formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, reason))
	}

	switch strings.ToLower(strings.TrimSpace(resp.Decision)) {
	case "allow_once":
		grantReq := TempWorkspaceGrantRequest{
			Path:       targetPath,
			TTLSeconds: int(defaultHubTempWorkspaceGrantTTL / time.Second),
		}
		if !req.UseOneShotGrant && strings.TrimSpace(req.TaskID) != "" {
			grantReq.TaskID = strings.TrimSpace(req.TaskID)
		}
		if mn := h.MeshNode(); mn != nil {
			grantReq.PeerID = mn.PeerIDString()
		}
		if gerr := h.applyRemoteWorkspaceGrantOnce(ctx, deviceID, grantReq); gerr != nil {
			return fmt.Errorf("failed to register temporary folder authorization on %s: %w", deviceName, gerr)
		}
		if grantReq.TaskID != "" {
			h.recordTaskTempGrantTarget(grantReq.TaskID, deviceID)
		}
		return nil

	case "allow_always":
		if aerr := h.applyRemoteWorkspaceAdd(ctx, deviceID, targetPath, ""); aerr != nil {
			return fmt.Errorf("failed to add authorized folder on %s: %w", deviceName, aerr)
		}
		return nil

	default:
		reason := strings.TrimSpace(resp.Reason)
		if reason == "" {
			reason = "rejected by user"
		}
		return errors.New(formatWorkspaceNotAuthorizedGuidance(deviceID, deviceName, targetPath, reason))
	}
}

func (h *Hub) recordTaskTempGrantTarget(taskID, deviceID string) {
	tid, dev := strings.TrimSpace(taskID), strings.TrimSpace(deviceID)
	if h == nil || tid == "" || dev == "" {
		return
	}
	h.taskTempGrantTargetsMu.Lock()
	if h.taskTempGrantTargets == nil {
		h.taskTempGrantTargets = make(map[string]map[string]struct{})
	}
	if h.taskTempGrantTargets[tid] == nil {
		h.taskTempGrantTargets[tid] = make(map[string]struct{})
	}
	h.taskTempGrantTargets[tid][dev] = struct{}{}
	h.taskTempGrantTargetsMu.Unlock()
}

func (h *Hub) revokeRemoteTaskTempWorkspaceGrants(taskID string) {
	tid := strings.TrimSpace(taskID)
	if h == nil || tid == "" {
		return
	}
	h.RevokeTempWorkspaceGrantsByTask(tid)
	h.taskTempGrantTargetsMu.Lock()
	targets := h.taskTempGrantTargets[tid]
	delete(h.taskTempGrantTargets, tid)
	h.taskTempGrantTargetsMu.Unlock()
	if len(targets) == 0 {
		return
	}
	devs := make([]string, 0, len(targets))
	for d := range targets {
		devs = append(devs, d)
	}
	h.GoBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, dev := range devs {
			if h.isLocalNodeTarget(dev) {
				continue
			}
			if mn := h.MeshNode(); mn != nil {
				if peerID, ok := h.ResolveDeviceMeshPeer(dev); ok && !peerID.IsZero() && !h.isMeshPeerRevoked(peerID) {
					_, _ = CallMeshProjectRPC(ctx, mn, peerID, "workspace_revoke_task", node.WorkspaceRevokeTaskArgs{TaskID: tid}, 4*time.Second)
					continue
				}
			}
			if h.nodes != nil {
				if info, found := h.nodes.Get(dev); found && info.Connected && !info.Reconnecting {
					_, _, _ = h.nodes.Call(ctx, dev, "workspace_revoke_task", node.WorkspaceRevokeTaskArgs{TaskID: tid}, 4*time.Second)
				}
			}
		}
	})
}

func (h *Hub) applyRemoteWorkspaceGrantOnce(ctx context.Context, deviceID string, req TempWorkspaceGrantRequest) error {
	if h == nil {
		return errors.New("hub unavailable")
	}
	id := strings.TrimSpace(deviceID)
	if id == "" || h.isLocalNodeTarget(id) {
		_, err := h.GrantTempWorkspaceOnce(req)
		return err
	}
	// 1. Prefer QUIC Mesh peer (try HTTP proxy hook first when configured, else Mesh RPC).
	if mn := h.MeshNode(); mn != nil {
		if peerID, ok := h.ResolveDeviceMeshPeer(id); ok && !peerID.IsZero() {
			if h.isMeshPeerRevoked(peerID) {
				return fmt.Errorf("%w: mesh peer %s is revoked", ErrMeshPolicyDenied, peerID.ShortString())
			}
			h.remoteWorkspaceHookMu.RLock()
			hook := h.remoteWorkspaceGrantOnceHook
			h.remoteWorkspaceHookMu.RUnlock()
			if hook != nil {
				if err := hook(ctx, id, req); err == nil {
					return nil
				}
			}
			res, err := CallMeshProjectRPC(ctx, mn, peerID, "workspace_grant_once", req, 15*time.Second)
			if err != nil {
				return err
			}
			if res == nil || !res.OK {
				msg := "failed to register temporary workspace grant"
				if res != nil && strings.TrimSpace(res.Error) != "" {
					msg = strings.TrimSpace(res.Error)
				}
				return errors.New(msg)
			}
			return nil
		}
	}
	// 2. Legacy WS thin node.
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			res, _, err := h.nodes.Call(ctx, id, "workspace_grant_once", node.WorkspaceGrantOnceArgs{
				Path:       req.Path,
				TaskID:     req.TaskID,
				PeerID:     req.PeerID,
				TTLSeconds: req.TTLSeconds,
			}, 15*time.Second)
			if err != nil {
				return err
			}
			if res == nil || !res.OK {
				msg := "failed to register temporary workspace grant on remote node"
				if res != nil && strings.TrimSpace(res.Error) != "" {
					msg = strings.TrimSpace(res.Error)
				}
				return errors.New(msg)
			}
			return nil
		}
	}
	// 3. HTTP peer fallback.
	h.remoteWorkspaceHookMu.RLock()
	hook := h.remoteWorkspaceGrantOnceHook
	h.remoteWorkspaceHookMu.RUnlock()
	if hook != nil {
		return hook(ctx, id, req)
	}
	return fmt.Errorf("device %q is offline: %w", id, ErrNodeOffline)
}

func (h *Hub) applyRemoteWorkspaceAdd(ctx context.Context, deviceID, path, name string) error {
	if h == nil {
		return errors.New("hub unavailable")
	}
	id := strings.TrimSpace(deviceID)
	if id == "" || h.isLocalNodeTarget(id) {
		_, _, err := h.AddNodeWorkspace(path, name)
		return err
	}
	// 1. Mesh peer (HTTP proxy hook first to also refresh fleetPeerObs cache, else Mesh RPC).
	if mn := h.MeshNode(); mn != nil {
		if peerID, ok := h.ResolveDeviceMeshPeer(id); ok && !peerID.IsZero() {
			if h.isMeshPeerRevoked(peerID) {
				return fmt.Errorf("%w: mesh peer %s is revoked", ErrMeshPolicyDenied, peerID.ShortString())
			}
			h.remoteWorkspaceHookMu.RLock()
			hook := h.remoteWorkspaceAddHook
			h.remoteWorkspaceHookMu.RUnlock()
			if hook != nil {
				if err := hook(ctx, id, path, name); err == nil {
					return nil
				}
			}
			res, err := CallMeshProjectRPC(ctx, mn, peerID, "workspace_add", node.WorkspaceAddArgs{Path: path, Name: name}, 15*time.Second)
			if err != nil {
				return err
			}
			if res == nil || !res.OK {
				msg := "failed to add authorized workspace"
				if res != nil && strings.TrimSpace(res.Error) != "" {
					msg = strings.TrimSpace(res.Error)
				}
				return errors.New(msg)
			}
			return nil
		}
	}
	// 2. Legacy WS thin node.
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			res, _, err := h.nodes.Call(ctx, id, "workspace_add", node.WorkspaceAddArgs{Path: path, Name: name}, 15*time.Second)
			if err != nil {
				return err
			}
			if res == nil || !res.OK {
				msg := "failed to add authorized workspace on remote node"
				if res != nil && strings.TrimSpace(res.Error) != "" {
					msg = strings.TrimSpace(res.Error)
				}
				return errors.New(msg)
			}
			return nil
		}
	}
	// 3. HTTP peer fallback.
	h.remoteWorkspaceHookMu.RLock()
	hook := h.remoteWorkspaceAddHook
	h.remoteWorkspaceHookMu.RUnlock()
	if hook != nil {
		return hook(ctx, id, path, name)
	}
	return fmt.Errorf("device %q is offline: %w", id, ErrNodeOffline)
}
