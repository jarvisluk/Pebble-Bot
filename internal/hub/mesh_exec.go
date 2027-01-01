package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"cmp"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var ErrMeshPolicyDenied = errors.New("mesh execution policy denied")

type meshRemoteTaskTracker interface {
	EvictTask(taskID string)
	HasStartedTask(taskID string) bool
}

func (h *Hub) registerRemoteNodeMeshFromInfo(nodeID, rawPeerID string, addrs []string) {
	if h == nil || strings.TrimSpace(rawPeerID) == "" {
		return
	}
	pid, err := mesh.ParsePeerID(rawPeerID)
	if err != nil || pid.IsZero() {
		return
	}
	h.RegisterDeviceMeshPeer(nodeID, pid, addrs...)
}
func (h *Hub) SetDeviceMeshCapability(deviceID string, cap execplane.PeerCapability) {
	if h == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(deviceID))
	if id == "" {
		return
	}
	zzIf(strings.TrimSpace(cap.PeerID) == "", func() { cap.PeerID = strings.TrimSpace(deviceID) })
	if len(cap.Capabilities) > 0 {
		cap.Capabilities = protocol.NormalizeCapabilities(cap.Capabilities)
	}
	st := h.execPlaneState()
	st.mu.Lock()
	zzIf(st.meshDeviceCaps == nil, func() { st.meshDeviceCaps = make(map[string]execplane.PeerCapability) })
	zzIf(st.meshDeviceCapsLastSeen == nil, func() { st.meshDeviceCapsLastSeen = make(map[string]time.Time) })
	st.meshDeviceCaps[id] = cap
	st.meshDeviceCapsLastSeen[id] = time.Now()
	st.mu.Unlock()
}

const (
	meshObservedCapsNegativeTTL = 30 * time.Second
	meshObservedCapsDialFailTTL = 5 * time.Second
	meshCapsProbeTimeout        = 2 * time.Second
)

func (h *Hub) recordMeshPeerCardCapabilities(peerID mesh.PeerID, caps []string) {
	if h == nil || peerID.IsZero() {
		return
	}
	norm := protocol.NormalizeCapabilities(caps)
	st := h.execPlaneState()
	st.mu.Lock()
	if st.meshPeerCardCaps == nil {
		st.meshPeerCardCaps = make(map[mesh.PeerID][]string)
	}
	if len(norm) == 0 {
		delete(st.meshPeerCardCaps, peerID)
	} else {
		st.meshPeerCardCaps[peerID] = norm
	}
	st.mu.Unlock()
}

func (h *Hub) recordMeshObservedCapabilities(peerID mesh.PeerID, caps []string, probed bool) {
	if h == nil || peerID.IsZero() {
		return
	}
	norm := protocol.NormalizeCapabilities(caps)
	st := h.execPlaneState()
	st.mu.Lock()
	if st.meshObservedCaps == nil {
		st.meshObservedCaps = make(map[mesh.PeerID]meshObservedCapsEntry)
	}
	prev := st.meshObservedCaps[peerID]
	if len(norm) > 0 {
		merged := make([]string, 0, len(prev.caps)+len(norm))
		merged = append(merged, prev.caps...)
		merged = append(merged, norm...)
		st.meshObservedCaps[peerID] = meshObservedCapsEntry{
			caps:     protocol.NormalizeCapabilities(merged),
			probedAt: time.Now(),
			probed:   probed || prev.probed,
		}
	} else if probed {
		st.meshObservedCaps[peerID] = meshObservedCapsEntry{
			caps:     prev.caps,
			probedAt: time.Now(),
			probed:   true,
		}
	}
	st.mu.Unlock()
}

func (h *Hub) lookupMeshPeerCapabilitySnapshot(deviceID string, peerID mesh.PeerID) (execplane.PeerCapability, bool, []string, bool) {
	if h == nil {
		return execplane.PeerCapability{}, false, nil, false
	}
	lowerID := strings.ToLower(strings.TrimSpace(deviceID))
	lowerPeer := ""
	if !peerID.IsZero() {
		lowerPeer = strings.ToLower(peerID.String())
	}
	st := h.execPlaneState()
	st.mu.Lock()
	capRec, hasCap := st.meshDeviceCaps[lowerID]
	if !hasCap && lowerPeer != "" && lowerPeer != lowerID {
		capRec, hasCap = st.meshDeviceCaps[lowerPeer]
	}
	var cardCaps []string
	var obs meshObservedCapsEntry
	if !peerID.IsZero() {
		if c := st.meshPeerCardCaps[peerID]; len(c) > 0 {
			cardCaps = append([]string(nil), c...)
		}
		obs = st.meshObservedCaps[peerID]
	}
	st.mu.Unlock()

	var merged []string
	if hasCap && len(capRec.Capabilities) > 0 {
		merged = append(merged, capRec.Capabilities...)
	}
	if len(cardCaps) > 0 {
		merged = append(merged, cardCaps...)
	}
	if len(obs.caps) > 0 {
		merged = append(merged, obs.caps...)
	}
	merged = protocol.NormalizeCapabilities(merged)
	recentlyProbed := false
	if obs.probed && !obs.probedAt.IsZero() {
		ttl := meshObservedCapsNegativeTTL
		if len(obs.caps) > 0 {
			recentlyProbed = true
		} else if time.Since(obs.probedAt) < ttl {
			recentlyProbed = true
		}
	} else if !obs.probedAt.IsZero() && time.Since(obs.probedAt) < meshObservedCapsDialFailTTL {
		recentlyProbed = true
	}
	return capRec, hasCap, merged, recentlyProbed
}

func (h *Hub) probeMeshPeerCapabilitiesIfNeeded(ctx context.Context, deviceID string, peerID mesh.PeerID) []string {
	if h == nil || peerID.IsZero() {
		return nil
	}
	_, _, merged, recentlyProbed := h.lookupMeshPeerCapabilitySnapshot(deviceID, peerID)
	if len(merged) > 0 || recentlyProbed {
		return merged
	}
	mn := h.MeshNode()
	if mn == nil || peerID == mn.PeerID() || h.isMeshPeerRevoked(peerID) {
		return nil
	}
	reachable := len(mn.PeerAddrs(peerID)) > 0
	if !reachable {
		for _, p := range mn.ConnectedPeers() {
			if p == peerID {
				reachable = true
				break
			}
		}
	}
	if !reachable {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := CallMeshProjectRPC(ctx, mn, peerID, "node_capabilities", nil, meshCapsProbeTimeout)
	if err != nil {
		st := h.execPlaneState()
		st.mu.Lock()
		if st.meshObservedCaps == nil {
			st.meshObservedCaps = make(map[mesh.PeerID]meshObservedCapsEntry)
		}
		cur := st.meshObservedCaps[peerID]
		cur.probedAt = time.Now()
		st.meshObservedCaps[peerID] = cur
		st.mu.Unlock()
		return nil
	}
	if res == nil || !res.OK {
		h.recordMeshObservedCapabilities(peerID, nil, true)
		return nil
	}
	var payload struct {
		Capabilities []string `json:"capabilities"`
	}
	if strings.TrimSpace(res.Output) != "" && json.Unmarshal([]byte(res.Output), &payload) == nil {
		h.recordMeshObservedCapabilities(peerID, payload.Capabilities, true)
		_, _, merged, _ = h.lookupMeshPeerCapabilitySnapshot(deviceID, peerID)
		return merged
	}
	h.recordMeshObservedCapabilities(peerID, nil, true)
	return nil
}
func (h *Hub) UpdateDeviceMeshCapabilityWorkspaces(deviceID string, workspaces []execplane.WorkspaceCap) {
	if h == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(deviceID))
	if id == "" {
		return
	}
	st := h.execPlaneState()
	st.mu.Lock()
	if cur, ok := st.meshDeviceCaps[id]; ok {
		cur.Workspaces = append([]execplane.WorkspaceCap(nil), workspaces...)
		st.meshDeviceCaps[id] = cur
	}
	st.mu.Unlock()
}
func (h *Hub) UpdateDeviceMeshCapabilityRestriction(deviceID string, restrictWorkspaces bool) {
	if h == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(deviceID))
	if id == "" {
		return
	}
	st := h.execPlaneState()
	st.mu.Lock()
	if cur, ok := st.meshDeviceCaps[id]; ok {
		cur.RestrictWorkspaces = restrictWorkspaces
		st.meshDeviceCaps[id] = cur
	}
	st.mu.Unlock()
}
func (h *Hub) snapshotMeshOnlyPeerCapabilities(seen map[string]bool, requestedHarness string) []execplane.PeerCapability {
	if h == nil {
		return nil
	}
	mn := h.MeshNode()
	var peersCopy map[string]mesh.PeerID
	var connected map[mesh.PeerID]bool
	if mn != nil {
		h.meshMu.Lock()
		peersCopy = make(map[string]mesh.PeerID, len(h.meshDevicePeers))
		for id, pid := range h.meshDevicePeers {
			peersCopy[id] = pid
		}
		h.meshMu.Unlock()
		connected = make(map[mesh.PeerID]bool)
		for _, p := range mn.ConnectedPeers() {
			connected[p] = true
		}
	}
	st := h.execPlaneState()
	st.mu.Lock()
	capsCopy := make(map[string]execplane.PeerCapability, len(st.meshDeviceCaps))
	for k, v := range st.meshDeviceCaps {
		capsCopy[k] = v
	}
	st.mu.Unlock()
	if len(peersCopy) == 0 && len(capsCopy) == 0 {
		return nil
	}
	emitted := make(map[string]bool, len(peersCopy)+len(capsCopy))
	out := make([]execplane.PeerCapability, 0, len(peersCopy)+len(capsCopy))
	if mn != nil {
		for lowerID, pid := range peersCopy {
			if seen[lowerID] || pid.IsZero() || pid == mn.PeerID() || h.isMeshPeerRevoked(pid) {
				continue
			}
			emitted[lowerID] = true
			online := connected[pid] || len(mn.PeerAddrs(pid)) > 0
			_, _, mergedCaps, _ := h.lookupMeshPeerCapabilitySnapshot(lowerID, pid)
			if explicitCap, ok := capsCopy[lowerID]; ok {
				zzIf(strings.TrimSpace(explicitCap.PeerID) == "", func() { explicitCap.PeerID = lowerID })
				explicitCap.IsLocal = false
				zzIf(!explicitCap.Online && connected[pid], func() { explicitCap.Online = true })
				if len(mergedCaps) > 0 {
					explicitCap.Capabilities = mergedCaps
				}
				out = append(out, explicitCap)
				continue
			}
			cap := execplane.PeerCapability{PeerID: lowerID, Name: lowerID, IsLocal: false, Online: online, PriorityTier: execplane.PriorityStandard, PriorityWeight: execplane.DefaultWeightStandard, HasAgent: true, HasShell: true, HasDesktop: true, Capabilities: mergedCaps}
			if requestedHarness != "" {
				cap.Harnesses = []execplane.HarnessCap{{Kind: requestedHarness, Installed: true, AuthStatus: "ready"}}
			}
			out = append(out, cap)
		}
	}
	for lowerID, explicitCap := range capsCopy {
		if seen[lowerID] || emitted[lowerID] {
			continue
		}
		if strings.EqualFold(lowerID, strings.TrimSpace(h.HostID())) {
			continue
		}
		zzIf(strings.TrimSpace(explicitCap.PeerID) == "", func() { explicitCap.PeerID = lowerID })
		explicitCap.IsLocal = false
		out = append(out, explicitCap)
	}
	return out
}
func (h *Hub) meshRemoteExecutorFor(deviceID string) (*execplane.MeshRemoteExecutor, bool) {
	if h == nil {
		return nil, false
	}
	mn := h.MeshNode()
	if mn == nil {
		return nil, false
	}
	peerID, ok := h.ResolveDeviceMeshPeer(deviceID)
	if !ok || peerID.IsZero() || h.isMeshPeerRevoked(peerID) {
		return nil, false
	}
	id := strings.TrimSpace(deviceID)
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found {
			if protocol.EffectivePriorityTier(info.PriorityTier) == protocol.PeerPriorityClientOnly || !slices.Contains(info.Permissions, node.PermAgent) {
				return nil, false
			}
		}
	}
	key, st := id+":"+peerID.String(), h.execPlaneState()
	st.mu.Lock()
	defer st.mu.Unlock()
	zzIf(st.meshRemoteExecs == nil, func() { st.meshRemoteExecs = make(map[string]*execplane.MeshRemoteExecutor) })
	if ex, exists := st.meshRemoteExecs[key]; exists && ex != nil {
		return ex, true
	}
	ex := execplane.NewMeshRemoteExecutor(id, peerID, mn, func(ctx context.Context) (execplane.PeerCapability, error) {
		if h.nodes != nil {
			if info, found := h.nodes.Get(id); found {
				return info.ToPeerCapability(), nil
			}
		}
		return execplane.PeerCapability{PeerID: id, Name: id, IsLocal: false, Online: true, PriorityTier: execplane.PriorityStandard, PriorityWeight: execplane.DefaultWeightStandard, HasAgent: true, HasShell: true}, nil
	})
	st.meshRemoteExecs[key] = ex
	return ex, true
}
func (h *Hub) remoteExecutorForExecution(deviceID string) execplane.Executor {
	if mx, ok := h.meshRemoteExecutorFor(deviceID); ok {
		return mx
	}
	return h.remoteExecutorFor(deviceID)
}
func (h *Hub) RunRemoteShell(ctx context.Context, deviceID string, req execplane.ShellRequest) (*execplane.ShellResult, error) {
	if h == nil {
		return nil, errors.New("hub unavailable")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	id := strings.TrimSpace(deviceID)
	if id == "" || h.isLocalNodeTarget(id) {
		return h.ExecPlane().Local().RunShell(ctx, req)
	}
	if mn := h.MeshNode(); mn != nil {
		if peerID, ok := h.ResolveDeviceMeshPeer(id); ok {
			if h.isMeshPeerRevoked(peerID) {
				return nil, fmt.Errorf("%w: peer %s is revoked", ErrMeshPolicyDenied, peerID.ShortString())
			}
			if h.nodes != nil {
				if info, found := h.nodes.Get(id); found {
					if protocol.EffectivePriorityTier(info.PriorityTier) == protocol.PeerPriorityClientOnly {
						return nil, fmt.Errorf("%w: remote device %q has priorityTier %q and cannot execute shell commands", ErrMeshPolicyDenied, id, protocol.PeerPriorityClientOnly)
					}
					if !slices.Contains(info.Permissions, node.PermExec) {
						return nil, fmt.Errorf("%w: remote device %q does not have %q permission enabled", ErrMeshPolicyDenied, id, node.PermLabel(node.PermExec))
					}
				}
			}
			if cwd := strings.TrimSpace(req.Cwd); cwd != "" && strings.EqualFold(strings.TrimSpace(req.PermissionMode), config.PermissionModeAsk) {
				chkRes, chkErr := CallMeshProjectRPC(ctx, mn, peerID, "workspace_check", map[string]any{
					"path":           cwd,
					"perm":           node.PermExec,
					"permissionMode": config.PermissionModeAsk,
					"consume":        true,
				}, 5*time.Second)
				if chkErr == nil && chkRes != nil && !chkRes.OK {
					if strings.TrimSpace(chkRes.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized {
						wsErr := &protocol.WorkspaceNotAuthorizedError{
							Path:    cmp.Or(strings.TrimSpace(chkRes.ErrorPath), cwd),
							Message: strings.TrimSpace(chkRes.Error),
						}
						return nil, fmt.Errorf("%w: %w", ErrMeshPolicyDenied, wsErr)
					}
					if msg := strings.TrimSpace(chkRes.Error); msg != "" {
						return nil, fmt.Errorf("%w: %s", ErrMeshPolicyDenied, msg)
					}
				}
			}
			mx := execplane.NewMeshRemoteExecutor(id, peerID, mn, nil)
			res, err := mx.RunShell(ctx, req)
			if err != nil {
				if lower := strings.ToLower(err.Error()); errors.Is(err, mesh.ErrPeerRevoked) || errors.Is(err, mesh.ErrSSHUnauthorized) || errors.Is(err, mesh.ErrPQCAuthFailed) || errors.Is(err, mesh.ErrPQCKeyMismatch) || errors.Is(err, mesh.ErrPostQuantumKEXRequired) || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "permission") || strings.Contains(lower, "revoked") || strings.Contains(lower, "bad certificate") || strings.Contains(lower, "client_only") || strings.Contains(lower, "mesh ssh handshake") || strings.Contains(lower, "ssh: command ") || strings.Contains(lower, "ssh: rejected") {
					// If SSH auth failed with a non-empty Cwd, probe workspace_check
					// over StreamProjectRPC to distinguish workspace_not_authorized
					// from revocation / client_only / missing PermExec / symlink escape.
					if cwd := strings.TrimSpace(req.Cwd); cwd != "" && (strings.Contains(lower, "mesh ssh handshake") || strings.Contains(lower, "unable to authenticate") || errors.Is(err, mesh.ErrSSHUnauthorized)) {
						chkArgs := map[string]any{"path": cwd, "perm": node.PermExec}
						if pm := strings.TrimSpace(req.PermissionMode); pm != "" {
							chkArgs["permissionMode"] = pm
						}
						chkRes, chkErr := CallMeshProjectRPC(ctx, mn, peerID, "workspace_check", chkArgs, 5*time.Second)
						if chkErr == nil && chkRes != nil && !chkRes.OK && strings.TrimSpace(chkRes.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized {
							wsErr := &protocol.WorkspaceNotAuthorizedError{
								Path:    strings.TrimSpace(chkRes.ErrorPath),
								Message: strings.TrimSpace(chkRes.Error),
							}
							return nil, fmt.Errorf("%w: %w", ErrMeshPolicyDenied, wsErr)
						}
					}
					return nil, fmt.Errorf("%w: %v", ErrMeshPolicyDenied, err)
				}
				return res, err
			}
			return res, nil
		}
	}
	return h.remoteExecutorFor(id).RunShell(ctx, req)
}
func randomSplitSnapshotSuffix() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
func (h *Hub) prepareSplitGitSyncSnapshot(ctx context.Context, rec taskPlacementRecord, projectID string) (string, eventlog.GitSnapshot, func(), bool, error) {
	if h == nil {
		return "", eventlog.GitSnapshot{}, nil, false, nil
	}
	ms := h.MeshSync()
	if ms == nil || rec.Decision.Mode != execplane.ModeSplitGitSync {
		return "", eventlog.GitSnapshot{}, nil, false, nil
	}
	handsID := strings.TrimSpace(rec.TargetDeviceID)
	zzIf(handsID == "", func() { handsID = strings.TrimSpace(rec.Decision.HandsPeerID) })
	if handsID == "" || h.isLocalNodeTarget(handsID) {
		return "", eventlog.GitSnapshot{}, nil, false, nil
	}
	handsPeer, ok := h.ResolveDeviceMeshPeer(handsID)
	if !ok || handsPeer.IsZero() {
		return "", eventlog.GitSnapshot{}, nil, false, nil
	}
	if h.isMeshPeerRevoked(handsPeer) {
		return "", eventlog.GitSnapshot{}, nil, false, fmt.Errorf("%w: hands peer %s is revoked", ErrMeshPolicyDenied, handsPeer.ShortString())
	}
	wsToken := strings.TrimSpace(rec.TargetWorkspaceID)
	zzIf(wsToken == "", func() { wsToken = strings.TrimSpace(projectID) })
	zzIf(wsToken == "", func() { wsToken = strings.TrimSpace(rec.TargetWorkdir) })
	var snapDir string
	releaseInFlight := func() {}
	if sd := strings.TrimSpace(h.stateDir()); sd != "" {
		base := filepath.Join(sd, "task-dirs")
		if err := os.MkdirAll(base, 0o755); err != nil {
			return "", eventlog.GitSnapshot{}, nil, false, err
		}
		dirName := fmt.Sprintf("split-%s-%d", randomSplitSnapshotSuffix(), time.Now().UnixNano())
		// Register the managed dir as in-flight before creating it so startup/background worktree GC
		// cannot prune it while git init/unpack/checkout or the task is still running.
		releaseInFlight = h.acquireInFlightManagedDir(dirName)
		snapDir = filepath.Join(base, dirName)
		if err := os.MkdirAll(snapDir, 0o755); err != nil {
			releaseInFlight()
			return "", eventlog.GitSnapshot{}, nil, false, err
		}
	} else {
		dir, err := os.MkdirTemp("", "pebble-split-git-"+randomSplitSnapshotSuffix()+"-")
		if err != nil {
			return "", eventlog.GitSnapshot{}, nil, false, err
		}
		snapDir = dir
	}
	snapCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	snap, err := ms.FetchGitSnapshotToDir(snapCtx, handsPeer, eventlog.GitPackAuthReq{Workspace: wsToken}, snapDir)
	if err != nil {
		_ = os.RemoveAll(snapDir)
		releaseInFlight()
		return "", eventlog.GitSnapshot{}, nil, false, err
	}
	return snapDir, snap, releaseInFlight, true, nil
}
