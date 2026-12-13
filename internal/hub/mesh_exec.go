package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"context"
	"crypto/rand"
	"encoding/hex"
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
	if strings.TrimSpace(cap.PeerID) == "" {
		cap.PeerID = strings.TrimSpace(deviceID)
	}
	st := h.execPlaneState()
	st.mu.Lock()
	if st.meshDeviceCaps == nil {
		st.meshDeviceCaps = make(map[string]execplane.PeerCapability)
	}
	st.meshDeviceCaps[id] = cap
	st.mu.Unlock()
}

func (h *Hub) snapshotMeshOnlyPeerCapabilities(seen map[string]bool, requestedHarness string) []execplane.PeerCapability {
	if h == nil {
		return nil
	}
	mn := h.MeshNode()
	if mn == nil {
		return nil
	}

	h.meshMu.Lock()
	peersCopy := make(map[string]mesh.PeerID, len(h.meshDevicePeers))
	for id, pid := range h.meshDevicePeers {
		peersCopy[id] = pid
	}
	h.meshMu.Unlock()

	if len(peersCopy) == 0 {
		return nil
	}

	connected := make(map[mesh.PeerID]bool)
	for _, p := range mn.ConnectedPeers() {
		connected[p] = true
	}

	st := h.execPlaneState()
	st.mu.Lock()
	capsCopy := make(map[string]execplane.PeerCapability, len(st.meshDeviceCaps))
	for k, v := range st.meshDeviceCaps {
		capsCopy[k] = v
	}
	st.mu.Unlock()

	out := make([]execplane.PeerCapability, 0, len(peersCopy))
	for lowerID, pid := range peersCopy {
		if seen[lowerID] || pid.IsZero() || pid == mn.PeerID() || h.isMeshPeerRevoked(pid) {
			continue
		}
		online := connected[pid] || len(mn.PeerAddrs(pid)) > 0
		if explicitCap, ok := capsCopy[lowerID]; ok {
			if strings.TrimSpace(explicitCap.PeerID) == "" {
				explicitCap.PeerID = lowerID
			}
			explicitCap.IsLocal = false
			if !explicitCap.Online {
				explicitCap.Online = online
			}
			out = append(out, explicitCap)
			continue
		}
		cap := execplane.PeerCapability{
			PeerID:         lowerID,
			Name:           lowerID,
			IsLocal:        false,
			Online:         online,
			PriorityTier:   execplane.PriorityStandard,
			PriorityWeight: execplane.DefaultWeightStandard,
			HasAgent:       true,
			HasShell:       true,
			HasDesktop:     true,
		}
		if requestedHarness != "" {
			cap.Harnesses = []execplane.HarnessCap{
				{
					Kind:       requestedHarness,
					Installed:  true,
					AuthStatus: "ready",
				},
			}
		}
		out = append(out, cap)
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
	if !ok || peerID.IsZero() {
		return nil, false
	}
	if h.isMeshPeerRevoked(peerID) {
		return nil, false
	}
	id := strings.TrimSpace(deviceID)
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found {
			if protocol.EffectivePriorityTier(info.PriorityTier) == protocol.PeerPriorityClientOnly {
				return nil, false
			}
			if !slices.Contains(info.Permissions, node.PermAgent) {
				return nil, false
			}
		}
	}

	key := id + ":" + peerID.String()
	st := h.execPlaneState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.meshRemoteExecs == nil {
		st.meshRemoteExecs = make(map[string]*execplane.MeshRemoteExecutor)
	}
	if ex, exists := st.meshRemoteExecs[key]; exists && ex != nil {
		return ex, true
	}
	ex := execplane.NewMeshRemoteExecutor(id, peerID, mn, func(ctx context.Context) (execplane.PeerCapability, error) {
		if h.nodes != nil {
			if info, found := h.nodes.Get(id); found {
				return info.ToPeerCapability(), nil
			}
		}
		return execplane.PeerCapability{
			PeerID:         id,
			Name:           id,
			IsLocal:        false,
			Online:         true,
			PriorityTier:   execplane.PriorityStandard,
			PriorityWeight: execplane.DefaultWeightStandard,
			HasAgent:       true,
			HasShell:       true,
		}, nil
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
	if ctx == nil {
		ctx = context.Background()
	}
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
			mx := execplane.NewMeshRemoteExecutor(id, peerID, mn, nil)
			res, err := mx.RunShell(ctx, req)
			if err != nil {
				lower := strings.ToLower(err.Error())
				if errors.Is(err, mesh.ErrPeerRevoked) ||
					errors.Is(err, mesh.ErrSSHUnauthorized) ||
					errors.Is(err, mesh.ErrPQCAuthFailed) ||
					errors.Is(err, mesh.ErrPQCKeyMismatch) ||
					errors.Is(err, mesh.ErrPostQuantumKEXRequired) ||
					strings.Contains(lower, "unauthorized") ||
					strings.Contains(lower, "permission") ||
					strings.Contains(lower, "revoked") ||
					strings.Contains(lower, "bad certificate") ||
					strings.Contains(lower, "client_only") ||
					strings.Contains(lower, "mesh ssh handshake") ||
					strings.Contains(lower, "ssh: command ") ||
					strings.Contains(lower, "ssh: rejected") {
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

func (h *Hub) prepareSplitGitSyncSnapshot(ctx context.Context, rec taskPlacementRecord, projectID string) (string, eventlog.GitSnapshot, bool, error) {
	if h == nil {
		return "", eventlog.GitSnapshot{}, false, nil
	}
	ms := h.MeshSync()
	if ms == nil || rec.Decision.Mode != execplane.ModeSplitGitSync {
		return "", eventlog.GitSnapshot{}, false, nil
	}

	handsID := strings.TrimSpace(rec.TargetDeviceID)
	if handsID == "" {
		handsID = strings.TrimSpace(rec.Decision.HandsPeerID)
	}
	if handsID == "" || h.isLocalNodeTarget(handsID) {
		return "", eventlog.GitSnapshot{}, false, nil
	}

	handsPeer, ok := h.ResolveDeviceMeshPeer(handsID)
	if !ok || handsPeer.IsZero() {
		return "", eventlog.GitSnapshot{}, false, nil
	}
	if h.isMeshPeerRevoked(handsPeer) {
		return "", eventlog.GitSnapshot{}, false, fmt.Errorf("%w: hands peer %s is revoked", ErrMeshPolicyDenied, handsPeer.ShortString())
	}

	wsToken := strings.TrimSpace(rec.TargetWorkspaceID)
	if wsToken == "" {
		wsToken = strings.TrimSpace(projectID)
	}
	if wsToken == "" {
		wsToken = strings.TrimSpace(rec.TargetWorkdir)
	}

	var snapDir string
	if sd := strings.TrimSpace(h.stateDir()); sd != "" {
		base := filepath.Join(sd, "task-dirs")
		if err := os.MkdirAll(base, 0o755); err != nil {
			return "", eventlog.GitSnapshot{}, false, err
		}
		dir, err := os.MkdirTemp(base, "split-"+randomSplitSnapshotSuffix()+"-")
		if err != nil {
			return "", eventlog.GitSnapshot{}, false, err
		}
		snapDir = dir
	} else {
		dir, err := os.MkdirTemp("", "pebble-split-git-"+randomSplitSnapshotSuffix()+"-")
		if err != nil {
			return "", eventlog.GitSnapshot{}, false, err
		}
		snapDir = dir
	}

	snapCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	snap, err := ms.FetchGitSnapshotToDir(snapCtx, handsPeer, eventlog.GitPackAuthReq{Workspace: wsToken}, snapDir)
	if err != nil {
		_ = os.RemoveAll(snapDir)
		return "", eventlog.GitSnapshot{}, false, err
	}
	return snapDir, snap, true, nil
}
