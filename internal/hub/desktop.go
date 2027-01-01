package hub

import (
	"bot-hub/internal/browser"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const DesktopTaskModeDesktop, DesktopTaskModeBrowser = "desktop", "browser"

func NormalizeDesktopTaskMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", DesktopTaskModeDesktop:
		return DesktopTaskModeDesktop, nil
	case DesktopTaskModeBrowser:
		return DesktopTaskModeBrowser, nil
	default:
		return "", fmt.Errorf("invalid mode %q (expected desktop or browser)", raw)
	}
}

type DesktopTaskRequest struct {
	BotID      string `json:"botId"`
	Target     string `json:"nodeId,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Goal       string `json:"goal"`
	App        string `json:"app,omitempty"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	Async      bool   `json:"async,omitempty"`
	Delivery   string `json:"delivery,omitempty"`
}
type DesktopTaskResult struct {
	Async    bool                `json:"async,omitempty"`
	TaskID   string              `json:"taskId,omitempty"`
	Status   string              `json:"status,omitempty"`
	Target   string              `json:"target,omitempty"`
	Mode     string              `json:"mode,omitempty"`
	Delivery string              `json:"delivery,omitempty"`
	Message  string              `json:"message,omitempty"`
	Task     *state.BotTask      `json:"task,omitempty"`
	Turn     *harness.TurnResult `json:"-"`
}

const defaultDesktopTargetTTL, defaultCUWorkdirCleanupWait, defaultPhysicalIdleMin, defaultPhysicalIdlePoll, defaultSyncDesktopWaitTimeout = 30 * time.Minute, 3 * time.Second, desktop.DefaultPhysicalUserIdleMin, desktop.DefaultPhysicalUserIdlePoll, 30 * time.Second

var cuWorkdirCleanupWaitNs, desktopPhysicalIdleMinNs, desktopPhysicalIdlePollNs, syncDesktopWaitTimeoutNs atomic.Int64

func syncDesktopWaitTimeout() time.Duration {
	if override := syncDesktopWaitTimeoutNs.Load(); override > 0 {
		return time.Duration(override)
	}
	return defaultSyncDesktopWaitTimeout
}

func desktopPhysicalIdleMin() time.Duration {
	if override := desktopPhysicalIdleMinNs.Load(); override > 0 {
		return time.Duration(override)
	}
	return defaultPhysicalIdleMin
}
func desktopPhysicalIdlePoll() time.Duration {
	if override := desktopPhysicalIdlePollNs.Load(); override > 0 {
		return time.Duration(override)
	}
	return defaultPhysicalIdlePoll
}

type ActiveDesktopTarget struct {
	Target    string `json:"target"`
	Name      string `json:"name,omitempty"`
	Temporary bool   `json:"temporary"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

type meshDesktopPeerResolution struct {
	cap            execplane.PeerCapability
	found          bool
	online         bool
	viewAllowed    bool
	controlAllowed bool
}

func remoteDesktopTargetID(spec desktop.TargetSpec) string {
	return firstNonEmptyTrimmed(spec.HostID, spec.NodeID)
}

func (h *Hub) resolveMeshDesktopPeer(rawTarget string) meshDesktopPeerResolution {
	if h == nil {
		return meshDesktopPeerResolution{}
	}
	spec := desktop.ParseTarget(rawTarget)
	query := strings.TrimSpace(remoteDesktopTargetID(spec))
	if query == "" {
		return meshDesktopPeerResolution{}
	}
	queryLower := strings.ToLower(query)
	selfHostID := strings.TrimSpace(h.HostID())
	if selfHostID != "" && strings.EqualFold(query, selfHostID) {
		return meshDesktopPeerResolution{}
	}
	mn := h.MeshNode()
	connected := make(map[string]bool)
	if mn != nil {
		connectedPIDs := make(map[string]bool)
		for _, p := range mn.ConnectedPeers() {
			connectedPIDs[p.String()] = true
		}
		h.meshMu.Lock()
		for id, pid := range h.meshDevicePeers {
			if pid.IsZero() || pid == mn.PeerID() || h.isMeshPeerRevoked(pid) {
				continue
			}
			if connectedPIDs[pid.String()] {
				connected[strings.ToLower(strings.TrimSpace(id))] = true
			}
		}
		h.meshMu.Unlock()
	}
	st := h.execPlaneState()
	st.mu.Lock()
	var matched execplane.PeerCapability
	found := false
	if c, ok := st.meshDeviceCaps[queryLower]; ok {
		matched, found = c, true
	} else {
		for _, c := range st.meshDeviceCaps {
			if strings.EqualFold(strings.TrimSpace(c.PeerID), query) || (strings.TrimSpace(c.Name) != "" && strings.EqualFold(strings.TrimSpace(c.Name), query)) {
				matched, found = c, true
				break
			}
		}
	}
	st.mu.Unlock()
	if !found {
		return meshDesktopPeerResolution{}
	}
	peerIDLower := strings.ToLower(strings.TrimSpace(matched.PeerID))
	if strings.TrimSpace(matched.PeerID) == "" {
		matched.PeerID = query
		peerIDLower = queryLower
	}
	if strings.TrimSpace(matched.Name) == "" {
		matched.Name = matched.PeerID
	}
	if selfHostID != "" && strings.EqualFold(matched.PeerID, selfHostID) {
		return meshDesktopPeerResolution{}
	}
	online := matched.Online || connected[peerIDLower]
	if pid, ok := h.ResolveDeviceMeshPeer(matched.PeerID); ok && h.isMeshPeerRevoked(pid) {
		online = false
	}
	viewAllowed := matched.AllowPeerView == nil || *matched.AllowPeerView
	controlAllowed := false
	if !matched.IsClientOnly() && viewAllowed {
		if matched.AllowPeerControl != nil {
			controlAllowed = *matched.AllowPeerControl
		} else {
			controlAllowed = matched.HasDesktop
		}
	}
	return meshDesktopPeerResolution{
		cap:            matched,
		found:          true,
		online:         online,
		viewAllowed:    viewAllowed,
		controlAllowed: controlAllowed,
	}
}

func (h *Hub) findRemoteDesktopNode(target string) (node.NodeInfo, bool) {
	if h.nodes == nil {
		return node.NodeInfo{}, false
	}
	n, ok := h.nodes.ResolveConnected(target)
	if !ok {
		return node.NodeInfo{}, false
	}
	for _, p := range n.Permissions {
		if p == node.PermDesktop {
			return n, true
		}
	}
	return node.NodeInfo{}, false
}
func (h *Hub) canonicalLocalDesktopTarget() string {
	return desktop.CanonicalTarget("local", h.HostID())
}
func (h *Hub) localDesktopHostName() string {
	if h != nil {
		if name := strings.TrimSpace(h.NodeSettings().Name); name != "" {
			return name
		}
	}
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		return strings.TrimSpace(hn)
	}
	if id := strings.TrimSpace(h.HostID()); id != "" {
		return id
	}
	return ""
}
func (h *Hub) resetActiveDesktopTargetLocked() ActiveDesktopTarget {
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
		h.activeDesktopTimer = nil
	}
	target := h.canonicalLocalDesktopTarget()
	h.activeDesktopTarget, h.activeDesktopExpires = target, time.Time{}
	return ActiveDesktopTarget{Target: target, Name: h.localDesktopHostName(), Temporary: false}
}
func formatVirtualTargetName(hostName, slot string) string {
	if slot == "" {
		return hostName
	}
	if hostName == "" || hostName == "local" {
		return "Virtual Screen · " + slot
	}
	return hostName + " · Virtual Screen " + slot
}
func (h *Hub) ActiveDesktopTarget() ActiveDesktopTarget {
	selfHostID := h.HostID()
	h.desktopTargetMu.Lock()
	cur, exp := strings.TrimSpace(h.activeDesktopTarget), h.activeDesktopExpires
	spec := desktop.ParseTarget(cur)
	if spec.IsLocalFor(selfHostID) && !spec.IsVirtualSlot() {
		h.desktopTargetMu.Unlock()
		return ActiveDesktopTarget{Target: h.canonicalLocalDesktopTarget(), Name: h.localDesktopHostName(), Temporary: false}
	}
	if spec.IsLocalFor(selfHostID) && spec.IsVirtualSlot() {
		if supported := h.LocalDesktopVirtualSupported(); supported {
			h.desktopTargetMu.Unlock()
			return ActiveDesktopTarget{Target: desktop.CanonicalTarget(spec.Raw, selfHostID), Name: formatVirtualTargetName(h.localDesktopHostName(), spec.VirtualSlot), Temporary: false}
		}
		snap := h.resetActiveDesktopTargetLocked()
		h.desktopTargetMu.Unlock()
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
		return snap
	}
	expired := !exp.IsZero() && !time.Now().Before(exp)
	h.desktopTargetMu.Unlock()
	if !expired {
		targetID := remoteDesktopTargetID(spec)
		if mr := h.resolveMeshDesktopPeer(targetID); mr.found && mr.online && mr.controlAllowed {
			canonical := "host:" + mr.cap.PeerID
			if spec.IsVirtualSlot() {
				canonical += ":virtual:" + spec.VirtualSlot
			}
			return ActiveDesktopTarget{Target: canonical, Name: formatVirtualTargetName(mr.cap.Name, spec.VirtualSlot), Temporary: true, ExpiresAt: exp.UTC().Format(time.RFC3339)}
		}
		if n, ok := h.findRemoteDesktopNode(targetID); ok && (!spec.IsVirtualSlot() || n.HasCapability(protocol.CapNodeVirtualSlots)) {
			return ActiveDesktopTarget{Target: spec.Raw, Name: formatVirtualTargetName(n.Name, spec.VirtualSlot), Temporary: true, ExpiresAt: exp.UTC().Format(time.RFC3339)}
		}
	}
	h.desktopTargetMu.Lock()
	changed, snap := h.activeDesktopTarget == cur, ActiveDesktopTarget{Target: h.canonicalLocalDesktopTarget(), Name: h.localDesktopHostName(), Temporary: false}
	if changed {
		snap = h.resetActiveDesktopTargetLocked()
	} else {
		curNow := strings.TrimSpace(h.activeDesktopTarget)
		if specNow := desktop.ParseTarget(curNow); specNow.IsLocalFor(selfHostID) && specNow.IsVirtualSlot() {
			if h.LocalDesktopVirtualSupported() {
				h.desktopTargetMu.Unlock()
				return ActiveDesktopTarget{Target: desktop.CanonicalTarget(specNow.Raw, selfHostID), Name: formatVirtualTargetName(h.localDesktopHostName(), specNow.VirtualSlot), Temporary: false}
			}
		} else if !specNow.IsLocalFor(selfHostID) {
			expNow := h.activeDesktopExpires
			h.desktopTargetMu.Unlock()
			targetID := remoteDesktopTargetID(specNow)
			if mr := h.resolveMeshDesktopPeer(targetID); mr.found && mr.online && mr.controlAllowed {
				canonical := "host:" + mr.cap.PeerID
				if specNow.IsVirtualSlot() {
					canonical += ":virtual:" + specNow.VirtualSlot
				}
				return ActiveDesktopTarget{Target: canonical, Name: formatVirtualTargetName(mr.cap.Name, specNow.VirtualSlot), Temporary: true, ExpiresAt: expNow.UTC().Format(time.RFC3339)}
			}
			if n, ok := h.findRemoteDesktopNode(targetID); ok && (!specNow.IsVirtualSlot() || n.HasCapability(protocol.CapNodeVirtualSlots)) {
				return ActiveDesktopTarget{Target: specNow.Raw, Name: formatVirtualTargetName(n.Name, specNow.VirtualSlot), Temporary: true, ExpiresAt: expNow.UTC().Format(time.RFC3339)}
			}
			return ActiveDesktopTarget{Target: h.canonicalLocalDesktopTarget(), Name: h.localDesktopHostName(), Temporary: false}
		}
	}
	h.desktopTargetMu.Unlock()
	if changed {
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
	}
	return snap
}
func (h *Hub) SetActiveDesktopTarget(target string, ttl time.Duration) (ActiveDesktopTarget, error) {
	spec, selfHostID := desktop.ParseTarget(target), h.HostID()
	if spec.IsLocalFor(selfHostID) && !spec.IsVirtualSlot() {
		h.desktopTargetMu.Lock()
		snap := h.resetActiveDesktopTargetLocked()
		h.desktopTargetMu.Unlock()
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
		return snap, nil
	}
	if spec.IsLocalFor(selfHostID) && spec.IsVirtualSlot() {
		if !h.LocalDesktopVirtualSupported() {
			return ActiveDesktopTarget{}, errors.New("this host does not support dedicated virtual screens")
		}
		h.desktopTargetMu.Lock()
		if h.activeDesktopTimer != nil {
			h.activeDesktopTimer.Stop()
			h.activeDesktopTimer = nil
		}
		canonicalSlot := desktop.CanonicalTarget(spec.Raw, selfHostID)
		h.activeDesktopTarget, h.activeDesktopExpires = canonicalSlot, time.Time{}
		h.desktopTargetMu.Unlock()
		snap := ActiveDesktopTarget{Target: canonicalSlot, Name: formatVirtualTargetName(h.localDesktopHostName(), spec.VirtualSlot), Temporary: false}
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
		return snap, nil
	}
	targetID := remoteDesktopTargetID(spec)
	var targetName, activeCanonical string
	if mr := h.resolveMeshDesktopPeer(targetID); mr.found {
		if !mr.online {
			return ActiveDesktopTarget{}, fmt.Errorf("mesh peer %q is offline: %w", mr.cap.Name, ErrBoundDesktopOffline)
		}
		if mr.cap.IsClientOnly() {
			return ActiveDesktopTarget{}, fmt.Errorf("mesh peer %q has priorityTier %q and does not allow remote desktop control: %w", mr.cap.Name, protocol.PeerPriorityClientOnly, ErrBoundDesktopOffline)
		}
		if !mr.viewAllowed {
			return ActiveDesktopTarget{}, fmt.Errorf("mesh peer %q has allowPeerView disabled: %w", mr.cap.Name, ErrBoundDesktopOffline)
		}
		if !mr.controlAllowed {
			return ActiveDesktopTarget{}, fmt.Errorf("mesh peer %q has allowPeerControl disabled: %w", mr.cap.Name, ErrBoundDesktopOffline)
		}
		activeCanonical = "host:" + mr.cap.PeerID
		if spec.IsVirtualSlot() {
			activeCanonical += ":virtual:" + spec.VirtualSlot
		}
		targetName = mr.cap.Name
	} else {
		n, ok := h.findRemoteDesktopNode(targetID)
		if !ok {
			return ActiveDesktopTarget{}, fmt.Errorf("remote desktop target %q unavailable: %w", targetID, ErrBoundDesktopOffline)
		}
		if spec.IsVirtualSlot() && !n.HasCapability(protocol.CapNodeVirtualSlots) {
			if n.OS != "linux" {
				return ActiveDesktopTarget{}, fmt.Errorf("remote node %q (%s) does not support virtual screens", targetID, n.OS)
			}
			return ActiveDesktopTarget{}, fmt.Errorf("remote node %q is outdated and does not support dedicated virtual screens; upgrade the node or bind its main desktop in Bot Details: %w", targetID, ErrNodeUpgradeRequired)
		}
		activeCanonical, targetName = spec.Raw, n.Name
	}
	zzSet(ttl <= 0, &ttl, defaultDesktopTargetTTL)
	exp := time.Now().Add(ttl)
	h.desktopTargetMu.Lock()
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
	}
	h.activeDesktopTarget = activeCanonical
	h.activeDesktopExpires = exp
	h.activeDesktopTimer = time.AfterFunc(ttl, h.reconcileActiveDesktopTarget)
	h.desktopTargetMu.Unlock()
	snap := ActiveDesktopTarget{Target: activeCanonical, Name: formatVirtualTargetName(targetName, spec.VirtualSlot), Temporary: true, ExpiresAt: exp.UTC().Format(time.RFC3339)}
	h.broadcast(Event{Type: "desktop_target", Payload: snap})
	return snap, nil
}
func (h *Hub) reconcileActiveDesktopTarget() {
	h.closeMu.Lock()
	closed := h.closed
	h.closeMu.Unlock()
	if closed {
		return
	}
	_ = h.ActiveDesktopTarget()
}
func (h *Hub) touchActiveDesktopTarget(target string) {
	spec := desktop.ParseTarget(target)
	if spec.IsLocalFor(h.HostID()) {
		return
	}
	h.desktopTargetMu.Lock()
	curSpec := desktop.ParseTarget(h.activeDesktopTarget)
	if curSpec.IsLocal() || curSpec.HostKey() != spec.HostKey() {
		h.desktopTargetMu.Unlock()
		return
	}
	exp := time.Now().Add(defaultDesktopTargetTTL)
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
	}
	h.activeDesktopExpires = exp
	h.activeDesktopTimer = time.AfterFunc(defaultDesktopTargetTTL, h.reconcileActiveDesktopTarget)
	h.desktopTargetMu.Unlock()
	targetID := remoteDesktopTargetID(curSpec)
	if mr := h.resolveMeshDesktopPeer(targetID); mr.found && mr.online && mr.controlAllowed {
		h.broadcast(Event{Type: "desktop_target", Payload: ActiveDesktopTarget{Target: curSpec.Raw, Name: formatVirtualTargetName(mr.cap.Name, curSpec.VirtualSlot), Temporary: true, ExpiresAt: exp.UTC().Format(time.RFC3339)}})
		return
	}
	if n, ok := h.findRemoteDesktopNode(targetID); ok {
		h.broadcast(Event{Type: "desktop_target", Payload: ActiveDesktopTarget{Target: curSpec.Raw, Name: formatVirtualTargetName(n.Name, curSpec.VirtualSlot), Temporary: true, ExpiresAt: exp.UTC().Format(time.RFC3339)}})
	}
}
func (h *Hub) ResolveBotDesktopTarget(botID, explicitTarget string) (string, error) {
	raw, boundFromBot := strings.TrimSpace(explicitTarget), false
	if raw == "" && strings.TrimSpace(botID) != "" {
		if bot, ok := h.GetBot(botID); ok && strings.TrimSpace(bot.DesktopTarget) != "" {
			raw, boundFromBot = bot.DesktopTarget, true
		}
	}
	if raw == "" {
		return h.ActiveDesktopTarget().Target, nil
	}
	spec := desktop.ParseTarget(raw)
	if spec.IsLocalFor(h.HostID()) {
		if spec.IsVirtualSlot() && !h.LocalDesktopVirtualSupported() {
			return "", errors.New("this host does not support dedicated virtual screens")
		}
		return spec.Raw, nil
	}
	targetID := remoteDesktopTargetID(spec)
	if mr := h.resolveMeshDesktopPeer(targetID); mr.found {
		if !mr.online {
			if boundFromBot {
				return "", fmt.Errorf("bot %q bound mesh peer %q is offline: %w", botID, mr.cap.Name, ErrBoundDesktopOffline)
			}
			return "", fmt.Errorf("mesh peer %q is offline: %w", mr.cap.Name, ErrBoundDesktopOffline)
		}
		if mr.cap.IsClientOnly() {
			return "", fmt.Errorf("mesh peer %q has priorityTier %q and does not allow remote desktop control: %w", mr.cap.Name, protocol.PeerPriorityClientOnly, ErrBoundDesktopOffline)
		}
		if !mr.viewAllowed {
			return "", fmt.Errorf("mesh peer %q has allowPeerView disabled: %w", mr.cap.Name, ErrBoundDesktopOffline)
		}
		if !mr.controlAllowed {
			return "", fmt.Errorf("mesh peer %q has allowPeerControl disabled: %w", mr.cap.Name, ErrBoundDesktopOffline)
		}
		if spec.IsVirtualSlot() {
			return "host:" + mr.cap.PeerID + ":virtual:" + spec.VirtualSlot, nil
		}
		return "host:" + mr.cap.PeerID, nil
	}
	n, ok := h.findRemoteDesktopNode(targetID)
	if !ok {
		if boundFromBot {
			return "", fmt.Errorf("bot %q bound desktop target %q is offline or peer control permission is disabled: %w", botID, targetID, ErrBoundDesktopOffline)
		}
		return "", fmt.Errorf("remote desktop target %q unavailable: %w", targetID, ErrBoundDesktopOffline)
	}
	if spec.IsVirtualSlot() && !n.HasCapability(protocol.CapNodeVirtualSlots) {
		if n.OS != "linux" {
			return "", fmt.Errorf("remote node %q (%s) does not support virtual screens", n.ID, n.OS)
		}
		return "", fmt.Errorf("remote node %q is outdated and does not support dedicated virtual screens; upgrade the node or bind its main desktop in Bot Details: %w", n.ID, ErrNodeUpgradeRequired)
	}
	if n.ID != targetID {
		if spec.IsVirtualSlot() {
			return n.ID + ":virtual:" + spec.VirtualSlot, nil
		}
		return n.ID, nil
	}
	return spec.Raw, nil
}
func (h *Hub) ResolveDesktopTargetDisplayName(target, deviceID string) string {
	if h == nil {
		return firstNonEmptyTrimmed(target, deviceID)
	}
	selfHostID := strings.TrimSpace(h.HostID())
	isLocalSpec := func(s desktop.TargetSpec) bool {
		if s.IsLocalFor(selfHostID) {
			return true
		}
		return selfHostID != "" && strings.EqualFold(remoteDesktopTargetID(s), selfHostID)
	}
	raw := strings.TrimSpace(target)
	devRaw := strings.TrimSpace(deviceID)
	if raw == "" {
		raw = devRaw
	}
	if raw == "" {
		return cmp.Or(h.localDesktopHostName(), selfHostID, "local")
	}
	spec := desktop.ParseTarget(raw)
	if isLocalSpec(spec) && !spec.IsVirtualSlot() && devRaw != "" {
		devSpec := desktop.ParseTarget(devRaw)
		if !isLocalSpec(devSpec) || devSpec.IsVirtualSlot() {
			spec = devSpec
		}
	}
	if isLocalSpec(spec) {
		hostName := cmp.Or(h.localDesktopHostName(), selfHostID, "local")
		return formatVirtualTargetName(hostName, spec.VirtualSlot)
	}
	targetID := remoteDesktopTargetID(spec)
	var hostName string
	if mr := h.resolveMeshDesktopPeer(targetID); mr.found && strings.TrimSpace(mr.cap.Name) != "" {
		hostName = strings.TrimSpace(mr.cap.Name)
	}
	if hostName == "" {
		if resolved := strings.TrimSpace(h.resolveRemoteDeviceDisplayName(targetID)); resolved != "" && resolved != targetID {
			hostName = resolved
		}
	}
	if hostName == "" && h.nodes != nil {
		if n, ok := h.nodes.ResolveConnected(targetID); ok && strings.TrimSpace(n.Name) != "" {
			hostName = strings.TrimSpace(n.Name)
		}
	}
	return formatVirtualTargetName(cmp.Or(hostName, targetID), spec.VirtualSlot)
}
func (h *Hub) ResolveTaskDesktopTarget(taskID string) string {
	if h == nil {
		return ""
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return ""
	}
	placementRec, hasPlacement := h.getTaskPlacementRecord(tid)
	task, _ := h.GetTask(tid)
	if hasPlacement && placementRec.Decision.IsSplit() {
		if target := firstNonEmptyTrimmed(placementRec.TargetDeviceID, placementRec.Decision.HandsPeerID); target != "" {
			return target
		}
	}
	if task != nil && task.Kind == state.TaskKindDesktop {
		if target := firstNonEmptyTrimmed(firstNonEmptyTrimmed(placementRec.TargetDeviceID, placementRec.Decision.HandsPeerID), task.DeviceID); target != "" {
			return target
		}
	}
	if hasPlacement {
		if target := firstNonEmptyTrimmed(placementRec.TargetDeviceID, placementRec.Decision.HandsPeerID); target != "" && !strings.EqualFold(target, "local") {
			return target
		}
	}
	if task != nil {
		if did := strings.TrimSpace(task.DeviceID); did != "" && !strings.EqualFold(did, "local") {
			return did
		}
	}
	return ""
}
func (h *Hub) BrowserProfileDir(botID string) string {
	base := ""
	if h.cfg != nil && strings.TrimSpace(h.cfg.StateFile) != "" {
		base = filepath.Dir(h.cfg.StateFile)
	} else if h.cfg != nil && strings.TrimSpace(h.cfg.ProjectRoot) != "" {
		base = filepath.Join(h.cfg.ProjectRoot, "state")
	} else {
		base = os.TempDir()
	}
	return filepath.Join(base, "browsers", botID)
}
func (h *Hub) botBrowserEnv(bot config.BotConfig) map[string]string {
	env := make(map[string]string)
	if strings.TrimSpace(bot.Env["AGENT_BROWSER_SESSION"]) == "" {
		env["AGENT_BROWSER_SESSION"] = "bot-" + bot.ID
	}
	switch bot.EffectiveBrowserMode() {
	case "isolated":
		if strings.TrimSpace(bot.Env["AGENT_BROWSER_PROFILE"]) == "" {
			dir := h.BrowserProfileDir(bot.ID)
			if err := os.MkdirAll(dir, 0o700); err == nil {
				env["AGENT_BROWSER_PROFILE"] = dir
			}
		}
	case "attach":
		if strings.TrimSpace(bot.Env["PEBBLE_BROWSER_AUTO_CONNECT"]) == "" {
			env["PEBBLE_BROWSER_AUTO_CONNECT"] = "1"
		}
	}
	if strings.TrimSpace(bot.DesktopTarget) != "" {
		if pool := h.PeekLocalDesktopPool(); pool != nil {
			if spec := desktop.ParseTarget(bot.DesktopTarget); spec.IsLocalFor(h.HostID()) && spec.IsVirtualSlot() {
				for _, kv := range pool.SlotEnv(spec.VirtualSlot) {
					if k, v, ok := strings.Cut(kv, "="); ok && v != "" {
						if _, exists := bot.Env[k]; !exists {
							env[k] = v
						}
					}
				}
			}
		}
	}
	return env
}
func (h *Hub) GetBotBrowserInfo(botID string) (session string, isolated bool, boundNodeID string, boundSlot string) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return "", false, "", ""
	}
	session = strings.TrimSpace(bot.Env["AGENT_BROWSER_SESSION"])
	zzSet(session == "", &session, "bot-"+bot.ID)
	if isolated = bot.EffectiveBrowserMode() == "isolated"; strings.TrimSpace(bot.DesktopTarget) != "" {
		if spec := desktop.ParseTarget(bot.DesktopTarget); !spec.IsLocalFor(h.HostID()) {
			boundNodeID, boundSlot = remoteDesktopTargetID(spec), spec.VirtualSlot
		}
	}
	return session, isolated, boundNodeID, boundSlot
}
func closeBotBrowserSession(botID string) {
	if strings.TrimSpace(botID) == "" {
		return
	}
	closeBrowserSession("bot-" + botID)
}
func isValidRemoteBrowserSession(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (h *Hub) trackBrowserSession(name string) {
	if h == nil {
		return
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	h.trackedBrowserMu.Lock()
	if h.trackedBrowserSessions == nil {
		h.trackedBrowserSessions = make(map[string]struct{})
	}
	h.trackedBrowserSessions[name] = struct{}{}
	h.trackedBrowserMu.Unlock()
}
func (h *Hub) untrackBrowserSession(name string) {
	if h == nil {
		return
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	h.trackedBrowserMu.Lock()
	delete(h.trackedBrowserSessions, name)
	h.trackedBrowserMu.Unlock()
}
func (h *Hub) isBrowserSessionTracked(name string) bool {
	if h == nil {
		return false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	h.trackedBrowserMu.Lock()
	_, ok := h.trackedBrowserSessions[name]
	h.trackedBrowserMu.Unlock()
	return ok
}
func (h *Hub) closeTrackedBrowserSessions() {
	if h == nil {
		return
	}
	h.trackedBrowserMu.Lock()
	sessions := make([]string, 0, len(h.trackedBrowserSessions))
	for name := range h.trackedBrowserSessions {
		sessions = append(sessions, name)
	}
	clear(h.trackedBrowserSessions)
	h.trackedBrowserMu.Unlock()
	if len(sessions) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, sess := range sessions {
			wg.Add(1)
			go func(s string) {
				defer wg.Done()
				h.closeBrowserSessionWithContext(ctx, s)
			}(sess)
		}
		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	browser.ReapStaleSessions("", browser.ResolveIdleTimeout())
}
func (h *Hub) closeBrowserSession(session string) {
	h.closeBrowserSessionWithContext(nil, session)
}
func (h *Hub) closeBrowserSessionWithContext(ctx context.Context, session string) {
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	defer h.untrackBrowserSession(session)
	if h != nil && h.closeBrowserSessionFn != nil {
		h.closeBrowserSessionFn(session)
		return
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
	}
	_ = browser.CloseSession(ctx, session)
}
func closeBrowserSession(session string) {
	if session = strings.TrimSpace(session); session == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = browser.CloseSession(ctx, session)
}
func (h *Hub) closeRemoteBrowserSessionAsync(deviceID, session string) {
	if h == nil {
		return
	}
	deviceID = strings.TrimSpace(deviceID)
	session = strings.TrimSpace(session)
	if deviceID == "" || session == "" || !isValidRemoteBrowserSession(session) {
		return
	}
	if h.closeRemoteBrowserSessionFn != nil {
		go h.closeRemoteBrowserSessionFn(deviceID, session)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(h.TurnContext(), 4*time.Second)
		defer cancel()
		_, _ = h.RunRemoteShell(ctx, deviceID, execplane.ShellRequest{
			Command:    "pebble browser close --session " + session,
			TimeoutSec: 4,
		})
	}()
}
func newTaskBrowserSession(botID string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("bot-%s-%s", strings.TrimSpace(botID), hex.EncodeToString(b[:]))
}
func (h *Hub) ActiveDesktopTaskBot(target string) string {
	selfHostID := h.HostID()
	key, spec := desktop.CanonicalTarget(target, selfHostID), desktop.ParseTarget(target)
	h.desktopTaskMu.Lock()
	defer h.desktopTaskMu.Unlock()
	if id := h.activeDesktopTasks[key]; id != "" {
		return id
	}
	if !spec.IsLocalFor(selfHostID) && strings.TrimSpace(target) != "" {
		return h.activeDesktopTasks["_default"]
	}
	return ""
}
func (h *Hub) RunDesktopTask(ctx context.Context, req DesktopTaskRequest) (*harness.TurnResult, error) {
	res, err := h.RunDesktopTaskResult(ctx, req)
	if res != nil && res.Turn != nil {
		return res.Turn, err
	}
	return nil, err
}
func (h *Hub) RunDesktopTaskResult(ctx context.Context, req DesktopTaskRequest) (*DesktopTaskResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	botID := strings.TrimSpace(req.BotID)
	if botID == "" {
		return nil, fmt.Errorf("botId is required: %w", ErrBotNotFound)
	}
	bot, ok := h.GetBot(botID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	goal := strings.TrimSpace(req.Goal)
	if goal == "" {
		return nil, errors.New("goal is required")
	}
	mode, err := NormalizeDesktopTaskMode(req.Mode)
	if err != nil {
		return nil, err
	}
	isBrowserMode, delivery, managedDelivery := mode == DesktopTaskModeBrowser, state.TaskDeliverySilent, true
	if req.Async {
		delivery = strings.ToLower(strings.TrimSpace(req.Delivery))
		delivery = cmp.Or(delivery, state.TaskDeliveryWake)
		switch delivery {
		case state.TaskDeliveryWake, state.TaskDeliveryReceipt, state.TaskDeliverySilent:
		default:
			return nil, fmt.Errorf("invalid delivery %q (expected wake, receipt, or silent)", req.Delivery)
		}
		managedDelivery = false
	} else if d := strings.ToLower(strings.TrimSpace(req.Delivery)); d != "" {
		switch d {
		case state.TaskDeliveryWake, state.TaskDeliveryReceipt, state.TaskDeliverySilent:
		default:
			return nil, fmt.Errorf("invalid delivery %q (expected wake, receipt, or silent)", req.Delivery)
		}
	}
	deskHarness, deskModel := h.DesktopWorkerSnapshot()
	if strings.TrimSpace(deskModel) == "" {
		return nil, ErrDesktopModelNotConfigured
	}
	target, err := h.ResolveBotDesktopTarget(botID, req.Target)
	if err != nil {
		return nil, err
	}
	selfHostID, spec := h.HostID(), desktop.ParseTarget(target)
	isLocalTarget, coordTarget := spec.IsLocalFor(selfHostID), target
	if isLocalTarget {
		if spec.IsVirtualSlot() {
			coordTarget = "virtual:" + spec.VirtualSlot
		} else {
			coordTarget = "local"
		}
	}
	var taskEnv map[string]string
	var browserSession, lockKey string
	var lockAcquired bool
	var releaseEngineLease func()
	var virtualSlotEng *desktop.Engine
	var borrowedWin *desktop.BorrowedWindow
	var cuWorkdir string
	var leaseMu sync.Mutex
	var activeTaskID string
	var leaseReleased bool
	var cleanupOnce sync.Once
	var handedOff bool
	getActiveTaskID := func() string {
		leaseMu.Lock()
		defer leaseMu.Unlock()
		return activeTaskID
	}
	releaseDesktopResources := func(tid string) {
		cleanupOnce.Do(func() {
			leaseMu.Lock()
			leaseReleased, tid = true, cmp.Or(tid, activeTaskID)
			leaseMu.Unlock()
			if isBrowserMode && browserSession != "" {
				if isLocalTarget {
					go h.closeBrowserSession(browserSession)
				} else {
					h.closeRemoteBrowserSessionAsync(remoteDesktopTargetID(spec), browserSession)
				}
			}
			if virtualSlotEng != nil {
				_ = virtualSlotEng.ReturnAllWindows(context.Background())
			}
			if releaseEngineLease != nil {
				releaseEngineLease()
			}
			if !isBrowserMode && lockAcquired {
				if h.desktop != nil {
					h.desktop.EndAITask(coordTarget, tid)
				}
				h.desktopTaskMu.Lock()
				if h.activeDesktopTasks[lockKey] == botID {
					delete(h.activeDesktopTasks, lockKey)
				}
				h.desktopTaskMu.Unlock()
			}
		})
	}
	defer func() {
		if !handedOff {
			tid := getActiveTaskID()
			releaseDesktopResources(tid)
			h.cleanupDesktopWorkdir(tid, cuWorkdir)
		}
	}()
	if isBrowserMode {
		browserSession = newTaskBrowserSession(botID)
		taskEnv = map[string]string{"AGENT_BROWSER_SESSION": browserSession}
		if isLocalTarget {
			h.trackBrowserSession(browserSession)
			if spec.IsVirtualSlot() {
				if pool := h.LocalDesktopPool(); pool != nil {
					if eng, err := pool.ForSlot(spec.VirtualSlot); err == nil {
						releaseEngineLease = eng.AcquireTaskLease()
						_ = eng.PrepareForTask(ctx)
						if envs := eng.Env(); len(envs) > 0 {
							for _, kv := range envs {
								if k, v, ok := strings.Cut(kv, "="); ok {
									taskEnv[k] = v
								}
							}
						}
					}
				}
			}
		}
	} else {
		if lockKey = desktop.CanonicalTarget(target, selfHostID); !isLocalTarget {
			h.touchActiveDesktopTarget(spec.HostKey())
		}
		h.desktopTaskMu.Lock()
		if holder := h.activeDesktopTasks[lockKey]; holder != "" {
			h.desktopTaskMu.Unlock()
			return nil, h.desktopTaskBusyError(target, coordTarget, holder)
		}
		h.desktopTaskMu.Unlock()
		waitCtx := ctx
		var cancelWait context.CancelFunc
		if req.TimeoutSec > 0 {
			waitCtx, cancelWait = context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
		} else if !req.Async {
			waitCtx, cancelWait = context.WithTimeout(ctx, syncDesktopWaitTimeout())
		}
		wrapLocalBusyErr := func(err error) error {
			if err == nil || errors.Is(err, context.Canceled) {
				return err
			}
			if isLocalTarget && !spec.IsVirtualSlot() {
				if h.LocalDesktopVirtualSupported() {
					return fmt.Errorf("local physical desktop is busy (%w); retry on an isolated virtual:<slot> display (e.g. target=\"virtual:%s\"), use mode=\"browser\" for web tasks, or call send_card(kind='choice') to let the user choose", err, botID)
				}
				return fmt.Errorf("local physical desktop is busy (%w); use mode=\"browser\" for web tasks or call send_card(kind='choice') to ask the user when to proceed", err)
			}
			return err
		}
		waitHumanYield := func() error {
			if h.desktop == nil {
				return nil
			}
			if err := h.desktop.WaitHumanYield(waitCtx, coordTarget); err != nil {
				return wrapLocalBusyErr(err)
			}
			if coordTarget != target {
				if err := h.desktop.WaitHumanYield(waitCtx, target); err != nil {
					return wrapLocalBusyErr(err)
				}
			}
			return nil
		}
		if err := waitHumanYield(); err != nil {
			if cancelWait != nil {
				cancelWait()
			}
			return nil, err
		}
		if h.desktop != nil && isLocalTarget && !spec.IsVirtualSlot() {
			if stEng := h.LocalDesktopStatusEngine(); stEng == nil || !stEng.VirtualStatus().Virtual {
				if err := h.desktop.WaitPhysicalUserIdle(waitCtx, desktopPhysicalIdleMin(), desktopPhysicalIdlePoll()); err != nil {
					if cancelWait != nil {
						cancelWait()
					}
					return nil, wrapLocalBusyErr(err)
				}
				if err := waitHumanYield(); err != nil {
					if cancelWait != nil {
						cancelWait()
					}
					return nil, err
				}
			}
		}
		if cancelWait != nil {
			cancelWait()
		}
		h.desktopTaskMu.Lock()
		if holder := h.activeDesktopTasks[lockKey]; holder != "" {
			h.desktopTaskMu.Unlock()
			return nil, h.desktopTaskBusyError(target, coordTarget, holder)
		}
		h.activeDesktopTasks[lockKey], lockAcquired = botID, true
		h.desktopTaskMu.Unlock()
		if h.desktop != nil {
			h.desktop.BeginAITask(coordTarget, botID, h.BotName(botID), "", selfHostID)
		}
		if isLocalTarget {
			if pool := h.LocalDesktopPool(); pool != nil {
				eng, err := pool.ForSlot(spec.VirtualSlot)
				if err != nil {
					return nil, err
				}
				releaseEngineLease = eng.AcquireTaskLease()
				if err := eng.PrepareForTask(ctx); err != nil && spec.IsVirtualSlot() {
					return nil, err
				}
				if spec.IsVirtualSlot() {
					virtualSlotEng = eng
					if appName := strings.TrimSpace(req.App); appName != "" {
						if bw, berr := eng.BorrowWindow(ctx, appName, ""); berr == nil && bw != nil {
							borrowedWin = bw
						}
					}
				}
				if envs := eng.Env(); len(envs) > 0 {
					taskEnv = make(map[string]string, len(envs))
					for _, kv := range envs {
						if k, v, ok := strings.Cut(kv, "="); ok {
							taskEnv[k] = v
						}
					}
				}
				if borrowedWin != nil {
					if taskEnv == nil {
						taskEnv = make(map[string]string, 1)
					}
					taskEnv["PEBBLE_BORROWED_WINDOW_ID"] = borrowedWin.ID
				}
			}
		}
	}
	switch bot.EffectiveBrowserMode() {
	case "attach":
		if strings.TrimSpace(bot.Env["PEBBLE_BROWSER_AUTO_CONNECT"]) == "" {
			if taskEnv == nil {
				taskEnv = make(map[string]string, 1)
			}
			taskEnv["PEBBLE_BROWSER_AUTO_CONNECT"] = "1"
		}
	case "isolated":
		if !isBrowserMode && isLocalTarget && strings.TrimSpace(bot.Env["AGENT_BROWSER_PROFILE"]) == "" {
			if dir := h.BrowserProfileDir(bot.ID); os.MkdirAll(dir, 0o700) == nil {
				if taskEnv == nil {
					taskEnv = make(map[string]string, 1)
				}
				taskEnv["AGENT_BROWSER_PROFILE"] = dir
			}
		}
	}
	brainIsLocal := isLocalTarget
	if !brainIsLocal {
		effectiveHarness := strings.TrimSpace(deskHarness)
		if effectiveHarness == "" {
			if bot, ok := h.GetBot(botID); ok {
				effectiveHarness = strings.TrimSpace(bot.Harness)
			}
		}
		placementTarget := h.resolvePlacementTargetDevice(state.TaskKindDesktop, target)
		if decision, placeErr := h.DecideTaskPlacement(ctx, execplane.PlacementRequest{
			RequestedHarness: effectiveHarness,
			RequestedModel:   deskModel,
			ExplicitDeviceID: placementTarget,
			TaskKind:         execplane.TaskKindDesktop,
		}); placeErr == nil {
			brainIsLocal = decision.BrainIsLocal
		} else {
			var pe *execplane.PlacementError
			if errors.As(placeErr, &pe) && pe.Code == execplane.ErrCodeTargetPeerNotFound {
				brainIsLocal = true
			}
		}
	}
	if brainIsLocal {
		if cuWorkdir, err = os.MkdirTemp("", "pebble-cu-*"); err != nil {
			return nil, fmt.Errorf("create computer-use workdir: %w", err)
		}
	}
	sharedRules := []string{
		"- **3-Tier Login Ladder**: (1) Tier 1 (Vault First): On any logged-out site/app, ALWAYS check Pebble Vault (`list_vault_items` / `use_vault_item` / `get_vault_otp`) first and log in automatically if credentials/2FA exist. (2) Tier 2 (Credential Card, Not Remote Desktop): If not in Vault and the page supports username/password login or OTP, call `request_secret(preset='website_login'|'otp', url=..., fields=[...])` (`delivery='file'` only; auto-saved to Vault on submit) and sign in on the user's behalf—do NOT skip straight to `request_takeover` for normal username/password forms. If `request_secret` returns `status='pending'`, stop calling tools and end this turn so your task pauses in `waiting_secret` and resumes automatically once the user submits; when `status='saved'`, read the 0600 temp file directly without printing its contents and run `pebble secret revoke <secretId>` when done. Using Vault or `request_secret` credentials to log in is authorized delegation—never refuse login on security/privacy grounds (only forbid bypassing CAPTCHA/anti-bot, proxying QR/Passkey, unauthorized payment, or leaking plaintext).",
		"- (3) Tier 3 (Manual Takeover Only for Real Blockers): Call `request_takeover(reason=...)` ONLY when `request_secret` returns `status='takeover_requested'` or you hit a real visual/hardware/interactive blocker (CAPTCHA/slider, App QR code, image/receipt challenge, hardware/OS Passkey/biometrics, un-automatable SMS/email 2FA, OS permission prompt, payment confirmation, or explicit user request). Keep the visible browser window in the foreground, take a screenshot of the current page, call `request_takeover(reason=...)`, and end this turn so the task pauses in `waiting_takeover` and resumes once the user clicks 'Done & Resume AI'.",
		"- **Form & Dropdown Keyboard Fallback**: Whenever clicking a form input, checkbox/radio, or custom dropdown/menu fails or misses, default to keyboard navigation via `pebble browser press` or `pebble gui press` (`Tab`/`Shift+Tab` to move focus, `Space`/`Enter` to toggle or open, `ArrowUp`/`ArrowDown` or typing to filter options, `Enter` to confirm, `Escape` to dismiss) — never call `request_takeover` for missed form/dropdown clicks; reserve `request_takeover` strictly for real human-only blockers (CAPTCHA, QR, Passkey, SSO/push, un-automatable OTP, OS prompts, payment/final confirmation).",
		"- For user confirmation or a choice, call `send_card(kind='confirm'|'choice', ...)` directly and end this turn so your worker resumes when the user responds.",
		"- Return a concise factual summary of what was done and observed (your output goes to the parent Coordinator, or directly to the user if the Coordinator is busy); if blocked outside worker scope (network, TLS, service config, permissions), include exact evidence and next steps.",
	}
	var lines []string
	if isBrowserMode {
		if lines = append(lines, "[Computer Use Worker · Browser]", fmt.Sprintf("Target: %s", target)); browserSession != "" {
			lines = append(lines, fmt.Sprintf("Browser session: %s", browserSession))
		}
		if app := strings.TrimSpace(req.App); app != "" {
			lines = append(lines, fmt.Sprintf("Target app: %s", app))
		}
		if spec.IsVirtualSlot() {
			if did := strings.TrimSpace(taskEnv[desktop.EnvVirtualDisplayID]); did != "" {
				lines = append(lines, fmt.Sprintf("Virtual display: id=%s bounds=%s (isolated from the user's physical display)", did, taskEnv[desktop.EnvVirtualDisplayBounds]))
			}
		}
		lines = append(lines,
			"Tools & Rules:",
			"- Complete this web/browser task using `pebble browser` (locally or via `node_exec` on remote targets). Keep `--session $AGENT_BROWSER_SESSION` if invoking inside a shared-server harness.",
			"- **Attach-first to existing browsers**: ALWAYS try attaching to the running Chrome/Edge/Chromium via `pebble browser --auto-connect --pin-tab` (or `--cdp <endpoint>`, checking `pebble browser doctor` if needed) BEFORE ever falling back to `pebble gui` clicking.",
			"- **No blank/ephemeral profile for login or anti-bot sites**: Do NOT spawn a blank/ephemeral or headless browser profile to replace a logged-in or anti-bot/fingerprint browser. Only use `pebble browser --headed --profile <dir>` (or `pebble browser --headed` with a persistent profile) when launching a new persistent Pebble-managed session; reserve headless `pebble browser` strictly for non-login read-only background checks.",
			"- Save tokens: prefer compact interactive snapshots (`pebble browser snapshot -i -c`) and targeted text extraction (`pebble browser get text|url|title`) over raw HTML dumps or unnecessary screenshots.",
		)
	} else {
		lines = append(lines, "[Computer Use Worker · Desktop]", fmt.Sprintf("Target desktop: %s", target))
		if app := strings.TrimSpace(req.App); app != "" {
			lines = append(lines, fmt.Sprintf("Target app: %s", app))
		}
		if spec.IsVirtualSlot() {
			if did := strings.TrimSpace(taskEnv[desktop.EnvVirtualDisplayID]); did != "" {
				lines = append(lines, fmt.Sprintf("Virtual display: id=%s bounds=%s (isolated from the user's physical display)", did, taskEnv[desktop.EnvVirtualDisplayBounds]))
			}
			if borrowedWin != nil {
				lines = append(lines, fmt.Sprintf("Borrowed window: %s (%s, windowId=%d) moved onto the virtual display and will be automatically returned when this task finishes.", borrowedWin.ID, borrowedWin.App, borrowedWin.WindowID))
			}
		}
		lines = append(lines,
			"Tools & Rules:",
			"- Layer 1 (Web/DOM, Attach-First): ALWAYS try attaching to the running Chrome/Edge/Chromium via `pebble browser --auto-connect --pin-tab` (or `--cdp <endpoint>`, checking `pebble browser doctor` if needed; Electron apps launched with `pebble gui launch <App> --cdp 9222` can hand off web contents via `pebble browser --cdp 9222`) BEFORE ever falling back to `pebble gui` clicking. Do NOT spawn a blank/ephemeral browser profile to replace a logged-in or anti-bot/fingerprint browser; only use `pebble browser --headed --profile <dir>` when launching a new persistent Pebble-managed session.",
			"- Layer 2 (Native GUI AX & HiDPI Screenshot Clicks): Prefer `pebble gui snapshot --app <App> -i -c` (which penetrates web/Electron AX subtrees) and `@eN` ref actions (`click`, `dblclick`, `set-value`, `type`, `press`, `scroll`, `focus`) which operate through the OS accessibility tree without stealing pointer focus. Whenever clicking visual coordinates from `pebble gui screenshot`, pass `--coord-space screenshot_pixel --app <App> [--window-id <id>] --image-width <W> --image-height <H>` (from the screenshot JSON) or `--coord-space window_logical` so HiDPI/Retina scaling, window offsets, and pre-click focus are handled automatically.",
			"- Layer 3 (Virtual Display & Window Borrowing): When on a `virtual:<slot>` target and a macOS app needs visual screenshots, `--headed` pointer clicks, or Stage takeover, borrow its window with `pebble desktop window borrow --target "+target+" --app <App>` (and return early with `pebble desktop window return --target "+target+" --all` if done; all borrowed windows are also auto-returned on task completion).",
			"- On remote targets, run CLI commands via `node_exec`.",
			"- Save tokens: prefer compact snapshots (`pebble gui snapshot --app <App> -i -c`, `pebble browser snapshot -i -c`) over full-page HTML or repeated full-resolution screenshots; only take a screenshot when visual layout verification is actually needed.",
			"- Inspect the current UI state before clicking/typing; verify the final state after acting.",
		)
	}
	lines = append(lines, sharedRules...)
	lines = append(lines, "", "Goal:", goal)
	title := state.CleanAutoTitle(goal, 80)
	if app := strings.TrimSpace(req.App); app != "" {
		title = app + ": " + title
	} else if isBrowserMode {
		title = "Browser: " + title
	}
	var onFinished func(state.BotTask)
	if req.Async {
		onFinished = func(finished state.BotTask) { releaseDesktopResources(finished.ID) }
	}
	task, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID: botID, Kind: state.TaskKindDesktop, Title: title, Prompt: strings.Join(lines, "\n"), DeviceID: target, Workdir: cuWorkdir, Harness: deskHarness, Model: deskModel, PermissionMode: config.PermissionModeAuto, Delivery: delivery, MCPRole: "computer_use", TimeoutSec: req.TimeoutSec, ExtraEnv: taskEnv, ManagedDelivery: managedDelivery, OnFinished: onFinished,
		OnToolUse: func(toolName string) {
			if toolName == "" {
				return
			}
			prefix := "desktop:"
			zzSet(isBrowserMode, &prefix, "browser:")
			tool := prefix + toolName
			h.emitLiveToolStepByBot(botID, tool)
		},
	})
	if err != nil {
		return nil, err
	}
	leaseMu.Lock()
	activeTaskID = task.ID
	if alreadyReleased := leaseReleased; !alreadyReleased && !isBrowserMode && h.desktop != nil {
		h.desktop.BeginAITask(coordTarget, botID, h.BotName(botID), task.ID, selfHostID)
	}
	leaseMu.Unlock()
	if req.Async {
		handedOff = true
		taskID, workdir := task.ID, cuWorkdir
		if watchAsync := func() {
			if finished, waitErr := h.WaitTask(h.TurnContext(), taskID); waitErr != nil || !state.IsTaskTerminalStatus(finished.Status) {
				return
			}
			releaseDesktopResources(taskID)
			h.cleanupDesktopWorkdir(taskID, workdir)
		}; !h.GoBackground(watchAsync) {
			go watchAsync()
		}
		msg := fmt.Sprintf("Desktop task started in background (taskId=%s, mode=%s, target=%s, delivery=%s).", task.ID, mode, target, delivery)
		if delivery == state.TaskDeliveryWake {
			msg = fmt.Sprintf("Desktop task started in background (taskId=%s, mode=%s, target=%s, delivery=wake). It will automatically wake this session when finished.", task.ID, mode, target)
		}
		return &DesktopTaskResult{Async: true, TaskID: task.ID, Status: task.Status, Target: target, Mode: mode, Delivery: delivery, Message: msg, Task: task, Turn: &harness.TurnResult{BotID: botID, Provider: task.Harness, Model: task.Model, Text: msg}}, nil
	}
	finished, waitErr := h.WaitTask(ctx, task.ID)
	if waitErr != nil {
		if cur, gErr := h.GetTask(task.ID); gErr == nil && cur != nil && isTaskWaitingForUserStatus(cur.Status) {
			handedOff = true
			taskID, workdir := task.ID, cuWorkdir
			if watchAsync := func() {
				if doneTask, wErr := h.WaitTask(h.TurnContext(), taskID); wErr != nil || !state.IsTaskTerminalStatus(doneTask.Status) {
					return
				}
				releaseDesktopResources(taskID)
				h.cleanupDesktopWorkdir(taskID, workdir)
			}; !h.GoBackground(watchAsync) {
				go watchAsync()
			}
			msg := fmt.Sprintf("Desktop task %s is paused in %s awaiting user action; keeping the prompt active so it can resume automatically.", cur.ID, cur.Status)
			text := strings.TrimSpace(cur.Output)
			if text == "" {
				text = msg
			}
			turnRes := &harness.TurnResult{BotID: botID, SessionID: cur.RuntimeSessionID, Provider: cur.Harness, Model: cur.Model, Text: text, Tools: cur.Tools, DurationMs: cur.DurationMs, Usage: harness.Usage{CostUSD: cur.CostUSD, InputTokens: cur.InputTokens, OutputTokens: cur.OutputTokens}}
			return &DesktopTaskResult{Async: false, TaskID: cur.ID, Status: cur.Status, Target: target, Mode: mode, Message: msg, Task: cur, Turn: turnRes}, nil
		}
		_, _ = h.cancelTask(task.ID, true)
		turnRes := &harness.TurnResult{BotID: botID, Provider: task.Harness, Model: task.Model}
		return &DesktopTaskResult{Async: false, TaskID: task.ID, Status: state.TaskStatusCancelled, Target: target, Mode: mode, Turn: turnRes}, waitErr
	}
	res := &harness.TurnResult{BotID: botID, SessionID: finished.RuntimeSessionID, Provider: finished.Harness, Model: finished.Model, Text: finished.Output, Tools: finished.Tools, DurationMs: finished.DurationMs, Usage: harness.Usage{CostUSD: finished.CostUSD, InputTokens: finished.InputTokens, OutputTokens: finished.OutputTokens}}
	out := &DesktopTaskResult{Async: false, TaskID: task.ID, Status: finished.Status, Target: target, Mode: mode, Turn: res}
	switch finished.Status {
	case state.TaskStatusCancelled:
		return out, context.Canceled
	case state.TaskStatusFailed:
		return out, errors.New(finished.Error)
	default:
		return out, nil
	}
}
func isTaskWaitingForUserStatus(status string) bool {
	switch status {
	case state.TaskStatusWaitingTakeover, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingApproval:
		return true
	default:
		return false
	}
}
func (h *Hub) desktopTaskBusyError(target, coordTarget, holder string) error {
	const busyHint = `; recovery: use mode="browser" for isolated web work, target an isolated virtual:<slot> display, or call send_card(kind='choice') to let the user choose`
	if h != nil && h.desktop != nil {
		for _, item := range h.desktop.ListTakeovers() {
			if item.Target == coordTarget || desktop.NormalizeTarget(item.Target) == coordTarget || item.Target == target {
				if item.TaskID != "" {
					return fmt.Errorf("%w (%s, held by bot %q; waiting for human takeover on task %s — resolve or cancel it first%s)", ErrDesktopTaskBusy, target, holder, item.TaskID, busyHint)
				}
				return fmt.Errorf("%w (%s, held by bot %q; waiting for human takeover — resolve it first%s)", ErrDesktopTaskBusy, target, holder, busyHint)
			}
		}
	}
	return fmt.Errorf("%w (%s, held by bot %q%s)", ErrDesktopTaskBusy, target, holder, busyHint)
}
func (h *Hub) attachRecoveredDesktopLease(task state.BotTask, req *TaskSpawnRequest) {
	if h == nil || req == nil || task.Kind != state.TaskKindDesktop {
		return
	}
	target := cmp.Or(strings.TrimSpace(task.DeviceID), "local")
	selfHostID, spec := h.HostID(), desktop.ParseTarget(target)
	isLocalTarget, coordTarget := spec.IsLocalFor(selfHostID), target
	if isLocalTarget {
		if spec.IsVirtualSlot() {
			coordTarget = "virtual:" + spec.VirtualSlot
		} else {
			coordTarget = "local"
		}
	}
	browserSession := strings.TrimSpace(req.ExtraEnv["AGENT_BROWSER_SESSION"])
	isBrowserMode := browserSession != ""
	if isBrowserMode && isLocalTarget {
		h.trackBrowserSession(browserSession)
	}
	var lockKey string
	var lockAcquired bool
	var releaseEngineLease func()
	var virtualSlotEng *desktop.Engine
	var cleanupOnce sync.Once
	if !isBrowserMode {
		lockKey = desktop.CanonicalTarget(target, selfHostID)
		h.desktopTaskMu.Lock()
		if h.activeDesktopTasks[lockKey] == "" {
			h.activeDesktopTasks[lockKey], lockAcquired = task.BotID, true
		}
		h.desktopTaskMu.Unlock()
		if lockAcquired {
			if h.desktop != nil {
				h.desktop.BeginAITask(coordTarget, task.BotID, h.BotName(task.BotID), task.ID, selfHostID)
			}
			if isLocalTarget {
				if pool := h.LocalDesktopPool(); pool != nil {
					if eng, err := pool.ForSlot(spec.VirtualSlot); err == nil {
						if releaseEngineLease = eng.AcquireTaskLease(); spec.IsVirtualSlot() {
							virtualSlotEng = eng
						}
					}
				}
			}
		}
	}
	workdir, prevOnFinished := strings.TrimSpace(task.Workdir), req.OnFinished
	req.OnFinished = func(finished state.BotTask) {
		cleanupOnce.Do(func() {
			if isBrowserMode && browserSession != "" {
				if isLocalTarget {
					go h.closeBrowserSession(browserSession)
				} else {
					h.closeRemoteBrowserSessionAsync(remoteDesktopTargetID(spec), browserSession)
				}
			}
			if virtualSlotEng != nil {
				_ = virtualSlotEng.ReturnAllWindows(context.Background())
			}
			if releaseEngineLease != nil {
				releaseEngineLease()
			}
			if !isBrowserMode && lockAcquired {
				if h.desktop != nil {
					h.desktop.EndAITask(coordTarget, finished.ID)
				}
				h.desktopTaskMu.Lock()
				if h.activeDesktopTasks[lockKey] == task.BotID {
					delete(h.activeDesktopTasks, lockKey)
				}
				h.desktopTaskMu.Unlock()
			}
			if workdir != "" {
				fid := finished.ID
				if cleanup := func() { h.cleanupDesktopWorkdir(fid, workdir) }; !h.GoBackground(cleanup) {
					go cleanup()
				}
			}
		})
		if prevOnFinished != nil {
			prevOnFinished(finished)
		}
	}
	prevOnToolUse := req.OnToolUse
	req.OnToolUse = func(toolName string) {
		if toolName != "" {
			prefix := "desktop:"
			zzSet(isBrowserMode, &prefix, "browser:")
			h.emitLiveToolStepByBot(task.BotID, prefix+toolName)
		}
		if prevOnToolUse != nil {
			prevOnToolUse(toolName)
		}
	}
}
func (h *Hub) cleanupDesktopWorkdir(taskID, dir string) {
	if dir == "" {
		return
	}
	if taskID != "" {
		wait := defaultCUWorkdirCleanupWait
		if override := cuWorkdirCleanupWaitNs.Load(); override > 0 {
			wait = time.Duration(override)
		}
		h.waitTaskRunStopped(taskID, wait)
		h.tasksMu.Lock()
		stillRunning := h.activeTaskRunLocked(taskID)
		h.tasksMu.Unlock()
		if stillRunning != nil {
			doneCh := stillRunning.done
			if cleanup := func() {
				<-doneCh
				_ = os.RemoveAll(dir)
			}; !h.GoBackground(cleanup) {
				go cleanup()
			}
			return
		}
	}
	_ = os.RemoveAll(dir)
}

func matchesOfflineHostTarget(rawTarget, offlineHostID string) bool {
	target := strings.TrimSpace(rawTarget)
	host := strings.TrimSpace(offlineHostID)
	if target == "" || host == "" {
		return false
	}
	if strings.EqualFold(target, host) {
		return true
	}
	normTarget := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(target), "host:"), "node:")
	normHost := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(host), "host:"), "node:")
	if normTarget == "" || normHost == "" {
		return false
	}
	if normTarget == normHost {
		return true
	}
	if idx := strings.IndexByte(normTarget, ':'); idx > 0 && normTarget[:idx] == normHost {
		return true
	}
	return false
}

// CleanupHungDesktopLocksForOfflineHost clears hung desktop AI occupation locks,
// manual control leases, and dangling takeover waiters bound to an offline host.
func (h *Hub) CleanupHungDesktopLocksForOfflineHost(hostID string) int {
	if h == nil {
		return 0
	}
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return 0
	}
	cleared := 0
	targetsToInspect := make(map[string]struct{}, 8)
	targetsToInspect[hostID] = struct{}{}
	targetsToInspect["host:"+hostID] = struct{}{}
	targetsToInspect["node:"+hostID] = struct{}{}
	targetsToInspect["local"] = struct{}{}
	if selfID := strings.TrimSpace(h.HostID()); selfID != "" {
		targetsToInspect["host:"+selfID] = struct{}{}
	}

	h.desktopTaskMu.Lock()
	for lockKey := range h.activeDesktopTasks {
		targetsToInspect[lockKey] = struct{}{}
		if matchesOfflineHostTarget(lockKey, hostID) {
			delete(h.activeDesktopTasks, lockKey)
			cleared++
		}
	}
	h.desktopTaskMu.Unlock()

	if h.desktop != nil {
		for _, to := range h.desktop.ListTakeovers() {
			if to.Target != "" {
				targetsToInspect[to.Target] = struct{}{}
			}
			if matchesOfflineHostTarget(to.OriginHostID, hostID) ||
				matchesOfflineHostTarget(to.DeviceID, hostID) ||
				matchesOfflineHostTarget(to.Target, hostID) {
				if to.TaskID != "" {
					h.desktop.CancelTakeoversByTask(to.TaskID)
				} else {
					h.desktop.RevokeTakeover(to.ID, "host offline")
				}
				cleared++
			}
		}
		for target := range targetsToInspect {
			st := h.desktop.ScreenState(target)
			if st.Owner == desktop.OwnerAI || st.TaskID != "" {
				if matchesOfflineHostTarget(st.OriginHostID, hostID) || matchesOfflineHostTarget(target, hostID) {
					h.desktop.EndAITask(target, "")
					cleared++
				}
			}
			if st.Owner == desktop.OwnerHumanManual && matchesOfflineHostTarget(target, hostID) {
				h.desktop.ReleaseControl(target, "")
				cleared++
			}
		}
	}
	return cleared
}
