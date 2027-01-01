package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

// ProjectOp classifies project control-plane operations for unified Hub authorization.
type ProjectOp string

const (
	ProjectOpList     ProjectOp = "list"
	ProjectOpRead     ProjectOp = "read"
	ProjectOpCreate   ProjectOp = "create"
	ProjectOpUpdate   ProjectOp = "update"
	ProjectOpDelete   ProjectOp = "delete"
	ProjectOpAttach   ProjectOp = "attach"
	ProjectOpCheckout ProjectOp = "checkout"
	ProjectOpSync     ProjectOp = "sync"
	ProjectOpContext  ProjectOp = "context"
	ProjectOpHandoff  ProjectOp = "handoff"
)

// ProjectAccessPolicy carries caller-scoped project access rules through context.Context.
type ProjectAccessPolicy struct {
	CallerBotID  string
	AllowProject func(projectID string) bool
	AllowOp      func(op ProjectOp) bool
}

type projectAccessPolicyKey struct{}

// WithProjectAccessPolicy attaches a unified ProjectAccessPolicy to ctx.
func WithProjectAccessPolicy(ctx context.Context, policy ProjectAccessPolicy) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, projectAccessPolicyKey{}, policy)
}

// WithProjectAccessFilter attaches a project-ID allow predicate to ctx.
// Retained for backward compatibility; integrates with ProjectAccessPolicy.
func WithProjectAccessFilter(ctx context.Context, allow func(projectID string) bool) context.Context {
	if allow == nil {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if existing, ok := projectAccessPolicyFromContext(ctx); ok {
		prevAllow := existing.AllowProject
		if prevAllow == nil {
			existing.AllowProject = allow
		} else {
			existing.AllowProject = func(projectID string) bool {
				return prevAllow(projectID) && allow(projectID)
			}
		}
		return context.WithValue(ctx, projectAccessPolicyKey{}, existing)
	}
	return context.WithValue(ctx, projectAccessPolicyKey{}, ProjectAccessPolicy{AllowProject: allow})
}

func projectAccessPolicyFromContext(ctx context.Context) (ProjectAccessPolicy, bool) {
	if ctx == nil {
		return ProjectAccessPolicy{}, false
	}
	p, ok := ctx.Value(projectAccessPolicyKey{}).(ProjectAccessPolicy)
	return p, ok
}

func projectForbiddenError() error {
	return &project.Error{
		Code:    "project_forbidden",
		Message: "bot is not permitted to access this project",
		Err:     errors.Join(ErrProjectForbidden, ErrForbidden),
	}
}

// authorizeProjectAccess is the single Hub authorization gate for all project
// operations. It enforces operation-level restrictions, explicit project allow
// predicates, and bot-level AllowedProjects derived from CallerBotID.
func (h *Hub) authorizeProjectAccess(ctx context.Context, projectID string, op ProjectOp) error {
	if ctx == nil {
		return nil
	}
	pid := strings.TrimSpace(projectID)
	policy, hasPolicy := projectAccessPolicyFromContext(ctx)
	if hasPolicy {
		if policy.AllowOp != nil && !policy.AllowOp(op) {
			return &project.Error{
				Code:    "forbidden",
				Message: fmt.Sprintf("not permitted to perform project operation %q", op),
				Err:     ErrForbidden,
			}
		}
		if pid != "" && policy.AllowProject != nil && !policy.AllowProject(pid) {
			return projectForbiddenError()
		}
	}
	botID := strings.TrimSpace(policy.CallerBotID)
	if botID == "" {
		botID = callerBotIDFromContext(ctx)
	}
	if botID != "" && pid != "" && (!hasPolicy || policy.AllowProject == nil) && h != nil {
		if bot, ok := h.GetBot(botID); ok && !bot.CanAccessProject(pid) {
			return projectForbiddenError()
		}
	}
	return nil
}

func (h *Hub) localProjectNodeID() string {
	if h != nil && h.cfg != nil {
		h.lanesMu.RLock()
		var id string
		if h.cfg.Node != nil {
			id = strings.TrimSpace(h.cfg.Node.ID)
		}
		h.lanesMu.RUnlock()
		if id != "" && project.ValidateNodeID(id) == nil {
			return id
		}
	}
	if h != nil {
		if hostID := strings.TrimSpace(h.HostID()); hostID != "" && project.ValidateNodeID(hostID) == nil {
			return hostID
		}
	}
	return "local"
}

func (h *Hub) localProjectNodeName() string {
	if h != nil && h.cfg != nil {
		h.lanesMu.RLock()
		var name string
		if h.cfg.Node != nil {
			name = strings.TrimSpace(h.cfg.Node.Name)
		}
		h.lanesMu.RUnlock()
		if name != "" {
			return name
		}
	}
	if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
		return strings.TrimSpace(host)
	}
	if h != nil {
		if hostID := strings.TrimSpace(h.HostID()); hostID != "" {
			return hostID
		}
	}
	return h.localProjectNodeID()
}

func (h *Hub) isLocalNodeTarget(nodeID string) bool {
	id := strings.TrimSpace(nodeID)
	if id == "" || strings.EqualFold(id, "local") {
		return true
	}
	return id == h.localProjectNodeID()
}

func (h *Hub) snapshotLocalWorkspaces() []config.NodeWorkspaceConfig {
	if h == nil || h.cfg == nil {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg.Node == nil || len(h.cfg.Node.Workspaces) == 0 {
		return nil
	}
	out := make([]config.NodeWorkspaceConfig, len(h.cfg.Node.Workspaces))
	for i, ws := range h.cfg.Node.Workspaces {
		cp := ws
		cp.SyncEnabled = cloneBoolPtrHub(ws.SyncEnabled)
		cp.ShadowWIP = cloneBoolPtrHub(ws.ShadowWIP)
		out[i] = cp
	}
	return out
}

type meshPeerWorkspaceState struct {
	PeerID, PeerName string
	Online           bool
	Workspaces       []cluster.PeerWorkspace
}

func (h *Hub) SetPeerProjectWorkspaces(peerID, peerName string, online bool, workspaces []cluster.PeerWorkspace) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(peerID)
	if id == "" {
		return
	}
	name, cloned := cmp.Or(strings.TrimSpace(peerName), id), make([]cluster.PeerWorkspace, 0, len(workspaces))
	for _, ws := range workspaces {
		if strings.TrimSpace(ws.ProjectID) == "" {
			continue
		}
		cp := ws
		cp.SyncEnabled = cloneBoolPtrHub(ws.SyncEnabled)
		cp.ShadowWIP = cloneBoolPtrHub(ws.ShadowWIP)
		cloned = append(cloned, cp)
	}
	h.projectsMu.Lock()
	if h.meshPeerWorkspaces == nil {
		h.meshPeerWorkspaces = make(map[string]meshPeerWorkspaceState)
	}
	h.meshPeerWorkspaces[strings.ToLower(id)] = meshPeerWorkspaceState{PeerID: id, PeerName: name, Online: online, Workspaces: cloned}
	h.projectsMu.Unlock()
}

func (h *Hub) snapshotMeshPeerWorkspaces() []meshPeerWorkspaceState {
	if h == nil {
		return nil
	}
	h.projectsMu.Lock()
	defer h.projectsMu.Unlock()
	if len(h.meshPeerWorkspaces) == 0 {
		return nil
	}
	out := make([]meshPeerWorkspaceState, 0, len(h.meshPeerWorkspaces))
	for _, st := range h.meshPeerWorkspaces {
		cp := meshPeerWorkspaceState{PeerID: st.PeerID, PeerName: st.PeerName, Online: st.Online, Workspaces: append([]cluster.PeerWorkspace(nil), st.Workspaces...)}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].PeerID) < strings.ToLower(out[j].PeerID)
	})
	return out
}

func (h *Hub) meshPeerHasProjectMount(peerID, projectID string) bool {
	if h == nil {
		return false
	}
	pid, key := strings.TrimSpace(projectID), strings.ToLower(strings.TrimSpace(peerID))
	if pid == "" || key == "" {
		return false
	}
	h.projectsMu.Lock()
	defer h.projectsMu.Unlock()
	st, ok := h.meshPeerWorkspaces[key]
	if !ok {
		return false
	}
	for _, ws := range st.Workspaces {
		if strings.TrimSpace(ws.ProjectID) == pid {
			return true
		}
	}
	return false
}

func (h *Hub) SnapshotLocalProjectWorkspaces(ctx context.Context) []cluster.PeerWorkspace {
	if h == nil {
		return nil
	}
	localID, raw := h.localProjectNodeID(), h.snapshotLocalWorkspaces()
	if len(raw) == 0 {
		return nil
	}
	filtered := make([]config.NodeWorkspaceConfig, 0, len(raw))
	for _, ws := range raw {
		if strings.TrimSpace(ws.ProjectID) == "" {
			continue
		}
		filtered = append(filtered, ws)
	}
	if len(filtered) == 0 {
		return []cluster.PeerWorkspace{}
	}
	return h.probeLocalProjectWorkspaceSlice(ctx, localID, filtered)
}

// SnapshotLocalFastWorkspaces returns all local authorized workspaces purely
// from in-memory config with zero filesystem or git probing, used as a fast
// cold-cache fallback in cluster/status.
func (h *Hub) SnapshotLocalFastWorkspaces() []cluster.PeerWorkspace {
	if h == nil {
		return nil
	}
	raw := h.snapshotLocalWorkspaces()
	if len(raw) == 0 {
		return nil
	}
	out := make([]cluster.PeerWorkspace, 0, len(raw))
	for _, ws := range raw {
		if strings.TrimSpace(ws.Path) == "" {
			continue
		}
		item := cluster.PeerWorkspace{
			ID:        ws.ID,
			Name:      ws.Name,
			Path:      ws.Path,
			IsGit:     ws.IsGit,
			ProjectID: strings.TrimSpace(ws.ProjectID),
		}
		if item.ProjectID != "" {
			syncEnabled := ws.IsSyncEnabled()
			item.DefaultBranch = ws.DefaultBranch
			item.CurrentBranch = ws.DefaultBranch
			item.SyncEnabled = &syncEnabled
			item.AutoFastForward = ws.AutoFastForward
			item.ShadowWIP = cloneBoolPtrHub(ws.ShadowWIP)
		}
		out = append(out, item)
	}
	return out
}

// SnapshotLocalAdvertisedWorkspaces returns all local authorized workspaces for
// cluster/status broadcast. General folders (ProjectID == "") bypass git probes
// completely (zero fork) while synced project mounts retain branch/dirty probing.
func (h *Hub) SnapshotLocalAdvertisedWorkspaces(ctx context.Context) []cluster.PeerWorkspace {
	if h == nil {
		return nil
	}
	localID, raw := h.localProjectNodeID(), h.snapshotLocalWorkspaces()
	if len(raw) == 0 {
		return nil
	}
	out := make([]cluster.PeerWorkspace, len(raw))
	type projItem struct {
		outIdx int
		ws     config.NodeWorkspaceConfig
	}
	var projItems []projItem
	for i, ws := range raw {
		if strings.TrimSpace(ws.ProjectID) == "" {
			out[i] = cluster.PeerWorkspace{
				ID:    ws.ID,
				Name:  ws.Name,
				Path:  ws.Path,
				IsGit: ws.IsGit,
			}
			continue
		}
		projItems = append(projItems, projItem{outIdx: i, ws: ws})
	}
	if len(projItems) == 0 {
		return out
	}
	toProbe := make([]config.NodeWorkspaceConfig, len(projItems))
	for i, it := range projItems {
		toProbe[i] = it.ws
	}
	probed := h.probeLocalProjectWorkspaceSlice(ctx, localID, toProbe)
	for i, it := range projItems {
		out[it.outIdx] = probed[i]
	}
	return out
}

func (h *Hub) probeLocalProjectWorkspaceSlice(ctx context.Context, localID string, filtered []config.NodeWorkspaceConfig) []cluster.PeerWorkspace {
	probeOne := func(ws config.NodeWorkspaceConfig) cluster.PeerWorkspace {
		pid := strings.TrimSpace(ws.ProjectID)
		lastSync, lastErr, branch, dirty := h.getMountRuntime(pid, localID, ws.Path)
		isGit := ws.IsGit
		if b, d, gitDetected := project.FastProbeBranchAndDirty(ctx, ws.Path); gitDetected {
			branch, dirty, isGit = b, d, true
		}
		branch = cmp.Or(branch, ws.DefaultBranch)
		syncEnabled := ws.IsSyncEnabled()
		return cluster.PeerWorkspace{ID: ws.ID, Name: ws.Name, Path: ws.Path, IsGit: isGit, ProjectID: pid, DefaultBranch: ws.DefaultBranch, CurrentBranch: branch, Dirty: dirty, SyncEnabled: &syncEnabled, AutoFastForward: ws.AutoFastForward, ShadowWIP: cloneBoolPtrHub(ws.ShadowWIP), LastSyncAt: lastSync, LastError: lastErr}
	}
	if len(filtered) == 1 {
		return []cluster.PeerWorkspace{probeOne(filtered[0])}
	}
	out := make([]cluster.PeerWorkspace, len(filtered))
	sem := make(chan struct{}, min(8, len(filtered)))
	var wg sync.WaitGroup
	for i, ws := range filtered {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, w config.NodeWorkspaceConfig) {
			defer wg.Done()
			defer func() { <-sem }()
			out[idx] = probeOne(w)
		}(i, ws)
	}
	wg.Wait()
	return out
}

type projectNodeTransport uint8

const (
	projectNodeLocal projectNodeTransport = iota
	projectNodeLegacyWS
	projectNodeMeshPeer
)

// projectNodeWorkspace is the unified mount snapshot returned by listProjectMounts
// across Local, Legacy WS Node, and QUIC Mesh Peer tracks.
type projectNodeWorkspace struct {
	Transport       projectNodeTransport
	IsLocal         bool
	NodeID          string
	NodeName        string
	Online          bool
	PriorityTier    string
	Permissions     []string
	PermsKnown      bool
	WorkspaceID     string
	WorkspaceName   string
	Path            string
	ProjectID       string
	DefaultBranch   string
	CurrentBranch   string
	Dirty           bool
	SyncEnabled     *bool
	AutoFastForward string
	ShadowWIP       *bool
	LastSyncAt      string
	LastError       string
}

func (m projectNodeWorkspace) IsSyncEnabled() bool {
	return m.SyncEnabled == nil || *m.SyncEnabled
}

func (m projectNodeWorkspace) IsClientOnly() bool {
	return protocol.EffectivePriorityTier(m.PriorityTier) == protocol.PeerPriorityClientOnly
}

// Permits reports whether the mount's node policy permits the requested permission.
// For legacy Mesh peers that did not advertise permissions (PermsKnown == false),
// caller-side routing allows the call through so remote authorizePeer arbitrates.
// Explicit empty permissions ([]string{}) fail closed.
func (m projectNodeWorkspace) Permits(requiredPerm string) bool {
	if m.IsLocal {
		return true
	}
	if m.IsClientOnly() {
		return false
	}
	if requiredPerm == "" {
		return true
	}
	if m.Transport == projectNodeLegacyWS {
		return slices.Contains(m.Permissions, requiredPerm)
	}
	if m.PermsKnown {
		return meshPermAllows(m.Permissions, true, requiredPerm)
	}
	return true
}

// remoteMeshPeerPolicy resolves known caller-side priorityTier and permissions
// for a Mesh peer from device capability snapshots and legacy node metadata.
// When a peer has not advertised permissions (legacy peer), permsKnown is false.
func (h *Hub) remoteMeshPeerPolicy(targetNodeID string) (tier string, perms []string, permsKnown bool) {
	if h == nil {
		return protocol.PeerPriorityStandard, nil, false
	}
	id := strings.TrimSpace(targetNodeID)
	if id == "" {
		return protocol.PeerPriorityStandard, nil, false
	}
	lowerID := strings.ToLower(id)

	var capFound bool
	var cap execplane.PeerCapability
	if st := h.execPlaneState(); st != nil {
		st.mu.Lock()
		if c, ok := st.meshDeviceCaps[lowerID]; ok {
			cap, capFound = c, true
		} else {
			for _, c := range st.meshDeviceCaps {
				if strings.EqualFold(strings.TrimSpace(c.PeerID), id) || strings.EqualFold(strings.TrimSpace(c.Name), id) {
					cap, capFound = c, true
					break
				}
			}
		}
		st.mu.Unlock()
	}
	if !capFound {
		var aliasKey string
		h.projectsMu.Lock()
		for k, wsState := range h.meshPeerWorkspaces {
			if strings.EqualFold(strings.TrimSpace(wsState.PeerName), id) {
				aliasKey = k
				break
			}
		}
		h.projectsMu.Unlock()
		if aliasKey != "" {
			if st := h.execPlaneState(); st != nil {
				st.mu.Lock()
				if c, ok := st.meshDeviceCaps[aliasKey]; ok {
					cap, capFound = c, true
				}
				st.mu.Unlock()
			}
		}
	}
	if capFound {
		tier = protocol.EffectivePriorityTier(cap.PriorityTier)
		if cap.PermsKnown || cap.Permissions != nil {
			permsKnown = true
			perms = append([]string{}, cap.Permissions...)
		}
		return tier, perms, permsKnown
	}
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found {
			tier = protocol.EffectivePriorityTier(info.PriorityTier)
			if info.Permissions != nil {
				permsKnown = true
				perms = append([]string{}, info.Permissions...)
			}
			return tier, perms, permsKnown
		}
	}
	return protocol.PeerPriorityStandard, nil, false
}

// checkMeshPeerPermission enforces symmetric caller-side client_only and
// requiredPerm checks for QUIC Mesh peers before opening a stream.
func (h *Hub) checkMeshPeerPermission(targetNodeID, requiredPerm string) error {
	tier, perms, permsKnown := h.remoteMeshPeerPolicy(targetNodeID)
	if tier == protocol.PeerPriorityClientOnly {
		return fmt.Errorf("%w: mesh peer %q has priorityTier %q and does not permit remote operations", ErrMeshPolicyDenied, targetNodeID, protocol.PeerPriorityClientOnly)
	}
	if requiredPerm != "" && permsKnown && !meshPermAllows(perms, true, requiredPerm) {
		return fmt.Errorf("%w: mesh peer %q does not have %q permission enabled", ErrMeshPolicyDenied, targetNodeID, node.PermLabel(requiredPerm))
	}
	return nil
}

// listAllProjectMounts is the single snapshot enumerator across Local, Legacy WS
// Node, and QUIC Mesh Peer tracks. Pass projectID="" for all project-bound mounts
// or a specific projectID to filter to that project.
func (h *Hub) listAllProjectMounts(projectID string) []projectNodeWorkspace {
	if h == nil {
		return nil
	}
	wantPID := strings.TrimSpace(projectID)
	localID, localName := h.localProjectNodeID(), h.localProjectNodeName()
	seenNodes := map[string]bool{strings.ToLower(strings.TrimSpace(localID)): true}
	var out []projectNodeWorkspace

	for _, ws := range h.snapshotLocalWorkspaces() {
		pid := strings.TrimSpace(ws.ProjectID)
		if pid == "" || (wantPID != "" && pid != wantPID) {
			continue
		}
		out = append(out, projectNodeWorkspace{
			Transport:       projectNodeLocal,
			IsLocal:         true,
			NodeID:          localID,
			NodeName:        localName,
			Online:          true,
			WorkspaceID:     ws.ID,
			WorkspaceName:   ws.Name,
			Path:            ws.Path,
			ProjectID:       pid,
			DefaultBranch:   ws.DefaultBranch,
			SyncEnabled:     cloneBoolPtrHub(ws.SyncEnabled),
			AutoFastForward: ws.AutoFastForward,
			ShadowWIP:       cloneBoolPtrHub(ws.ShadowWIP),
		})
	}

	var offlineWSNodes []node.NodeInfo
	appendWSNode := func(n node.NodeInfo, online bool) {
		seenNodes[strings.ToLower(strings.TrimSpace(n.ID))] = true
		tier := protocol.EffectivePriorityTier(n.PriorityTier)
		perms := append([]string{}, n.Permissions...)
		for _, ws := range n.Workspaces {
			pid := strings.TrimSpace(ws.ProjectID)
			if pid == "" || (wantPID != "" && pid != wantPID) {
				continue
			}
			out = append(out, projectNodeWorkspace{
				Transport:       projectNodeLegacyWS,
				IsLocal:         false,
				NodeID:          n.ID,
				NodeName:        n.Name,
				Online:          online,
				PriorityTier:    tier,
				Permissions:     perms,
				PermsKnown:      true,
				WorkspaceID:     ws.ID,
				WorkspaceName:   ws.Name,
				Path:            ws.Path,
				ProjectID:       pid,
				DefaultBranch:   ws.DefaultBranch,
				SyncEnabled:     cloneBoolPtrHub(ws.SyncEnabled),
				AutoFastForward: ws.AutoFastForward,
				ShadowWIP:       cloneBoolPtrHub(ws.ShadowWIP),
			})
		}
	}

	if h.nodes != nil {
		nodesList := h.nodes.List()
		if len(nodesList) > 1 {
			sort.Slice(nodesList, func(i, j int) bool { return nodesList[i].ID < nodesList[j].ID })
		}
		for _, n := range nodesList {
			if n.Connected && !n.Reconnecting {
				appendWSNode(n, true)
			} else {
				offlineWSNodes = append(offlineWSNodes, n)
			}
		}
	}

	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		key := strings.ToLower(strings.TrimSpace(peer.PeerID))
		if seenNodes[key] {
			continue
		}
		seenNodes[key] = true
		online := peer.Online || h.isRemoteProjectNodeOnline(peer.PeerID)
		tier, perms, permsKnown := h.remoteMeshPeerPolicy(peer.PeerID)
		for _, ws := range peer.Workspaces {
			pid := strings.TrimSpace(ws.ProjectID)
			if pid == "" || (wantPID != "" && pid != wantPID) {
				continue
			}
			out = append(out, projectNodeWorkspace{
				Transport:       projectNodeMeshPeer,
				IsLocal:         false,
				NodeID:          peer.PeerID,
				NodeName:        peer.PeerName,
				Online:          online,
				PriorityTier:    tier,
				Permissions:     perms,
				PermsKnown:      permsKnown,
				WorkspaceID:     ws.ID,
				WorkspaceName:   ws.Name,
				Path:            ws.Path,
				ProjectID:       pid,
				DefaultBranch:   ws.DefaultBranch,
				CurrentBranch:   ws.CurrentBranch,
				Dirty:           ws.Dirty,
				SyncEnabled:     cloneBoolPtrHub(ws.SyncEnabled),
				AutoFastForward: ws.AutoFastForward,
				ShadowWIP:       cloneBoolPtrHub(ws.ShadowWIP),
				LastSyncAt:      ws.LastSyncAt,
				LastError:       ws.LastError,
			})
		}
	}

	for _, n := range offlineWSNodes {
		key := strings.ToLower(strings.TrimSpace(n.ID))
		if seenNodes[key] {
			continue
		}
		appendWSNode(n, h.isRemoteProjectNodeOnline(n.ID))
	}
	return out
}

// listProjectMounts returns all known mounts for projectID across Local,
// Legacy WS Node, and QUIC Mesh Peer tracks.
func (h *Hub) listProjectMounts(projectID string) []projectNodeWorkspace {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return nil
	}
	return h.listAllProjectMounts(pid)
}

type remoteNodeWorkspace struct {
	ID              string
	Name            string
	Path            string
	ProjectID       string
	DefaultBranch   string
	SyncEnabled     *bool
	AutoFastForward string
	ShadowWIP       *bool
}

func (w remoteNodeWorkspace) isSyncEnabled() bool {
	return w.SyncEnabled == nil || *w.SyncEnabled
}

// findRemoteNodeWorkspaces returns the known workspaces for targetNodeID from
// either the legacy node registry or the QUIC Mesh peer workspace snapshot.
func (h *Hub) findRemoteNodeWorkspaces(targetNodeID string) []remoteNodeWorkspace {
	if h == nil {
		return nil
	}
	id := strings.TrimSpace(targetNodeID)
	if id == "" {
		return nil
	}
	var offlineWSFallback []remoteNodeWorkspace
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && len(info.Workspaces) > 0 {
			out := make([]remoteNodeWorkspace, 0, len(info.Workspaces))
			for _, ws := range info.Workspaces {
				out = append(out, remoteNodeWorkspace{
					ID:              ws.ID,
					Name:            ws.Name,
					Path:            ws.Path,
					ProjectID:       ws.ProjectID,
					DefaultBranch:   ws.DefaultBranch,
					SyncEnabled:     cloneBoolPtrHub(ws.SyncEnabled),
					AutoFastForward: ws.AutoFastForward,
					ShadowWIP:       cloneBoolPtrHub(ws.ShadowWIP),
				})
			}
			if info.Connected && !info.Reconnecting {
				return out
			}
			offlineWSFallback = out
		}
	}
	targetPeer, hasTargetPeer := h.ResolveDeviceMeshPeer(id)
	lowerID := strings.ToLower(id)
	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		matched := strings.ToLower(strings.TrimSpace(peer.PeerID)) == lowerID ||
			strings.ToLower(strings.TrimSpace(peer.PeerName)) == lowerID
		if !matched && hasTargetPeer && !targetPeer.IsZero() {
			if pp, ok := h.ResolveDeviceMeshPeer(peer.PeerID); ok && pp == targetPeer {
				matched = true
			}
		}
		if !matched {
			continue
		}
		if len(peer.Workspaces) == 0 && !peer.Online && !h.isRemoteProjectNodeOnline(peer.PeerID) && len(offlineWSFallback) > 0 {
			return offlineWSFallback
		}
		out := make([]remoteNodeWorkspace, 0, len(peer.Workspaces))
		for _, ws := range peer.Workspaces {
			out = append(out, remoteNodeWorkspace{
				ID:              ws.ID,
				Name:            ws.Name,
				Path:            ws.Path,
				ProjectID:       ws.ProjectID,
				DefaultBranch:   ws.DefaultBranch,
				SyncEnabled:     cloneBoolPtrHub(ws.SyncEnabled),
				AutoFastForward: ws.AutoFastForward,
				ShadowWIP:       cloneBoolPtrHub(ws.ShadowWIP),
			})
		}
		return out
	}
	return offlineWSFallback
}

// upsertMeshPeerAttachedWorkspace optimistically records a newly attached or
// checked-out workspace on a QUIC Mesh peer so ProjectView.Mounts reflects it
// immediately before the next periodic cluster workspace gossip cycle.
func (h *Hub) upsertMeshPeerAttachedWorkspace(targetNodeID string, ws cluster.PeerWorkspace) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(targetNodeID)
	if id == "" {
		return
	}
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			return
		}
	}
	key := strings.ToLower(id)
	h.projectsMu.Lock()
	defer h.projectsMu.Unlock()
	if h.meshPeerWorkspaces == nil {
		h.meshPeerWorkspaces = make(map[string]meshPeerWorkspaceState)
	}
	st, exists := h.meshPeerWorkspaces[key]
	if !exists {
		for k, existing := range h.meshPeerWorkspaces {
			if strings.EqualFold(strings.TrimSpace(existing.PeerName), id) {
				key, st, exists = k, existing, true
				break
			}
		}
	}
	if !exists {
		st = meshPeerWorkspaceState{PeerID: id, PeerName: id, Online: true}
	} else {
		st.Online = true
	}
	next := append([]cluster.PeerWorkspace(nil), st.Workspaces...)
	updated := false
	cleanPath := filepath.Clean(strings.TrimSpace(ws.Path))
	for i := range next {
		if (ws.ID != "" && next[i].ID == ws.ID) ||
			(cleanPath != "" && cleanPath != "." && filepath.Clean(strings.TrimSpace(next[i].Path)) == cleanPath) {
			next[i] = ws
			updated = true
			break
		}
	}
	if !updated {
		next = append(next, ws)
	}
	st.Workspaces = next
	h.meshPeerWorkspaces[key] = st
}

// resolveOnlineMeshProjectPeer returns the QUIC Mesh PeerID for targetNodeID
// if a mesh node is active, the peer is known, not self, not revoked, and
// currently reachable/online over QUIC Mesh. Permission / client_only policy
// checks are enforced separately by checkMeshPeerPermission so callers receive
// explicit ErrMeshPolicyDenied errors instead of ErrNodeOffline.
func (h *Hub) resolveOnlineMeshProjectPeer(targetNodeID string) (mesh.PeerID, bool) {
	if h == nil {
		return mesh.ZeroPeerID, false
	}
	id := strings.TrimSpace(targetNodeID)
	if id == "" || h.isLocalNodeTarget(id) {
		return mesh.ZeroPeerID, false
	}
	mn := h.MeshNode()
	if mn == nil {
		return mesh.ZeroPeerID, false
	}
	pid, ok := h.ResolveDeviceMeshPeer(id)
	if !ok || pid.IsZero() || pid == mn.PeerID() || h.isMeshPeerRevoked(pid) {
		return mesh.ZeroPeerID, false
	}
	for _, connected := range mn.ConnectedPeers() {
		if connected == pid {
			return pid, true
		}
	}
	if len(mn.PeerAddrs(pid)) > 0 {
		return pid, true
	}
	if h.isFullMeshPeerOnline(id) {
		return pid, true
	}
	lowerID := strings.ToLower(id)
	h.projectsMu.Lock()
	for _, st := range h.meshPeerWorkspaces {
		if st.Online && (strings.ToLower(strings.TrimSpace(st.PeerID)) == lowerID || strings.ToLower(strings.TrimSpace(st.PeerName)) == lowerID) {
			h.projectsMu.Unlock()
			return pid, true
		}
	}
	h.projectsMu.Unlock()
	return mesh.ZeroPeerID, false
}

// isRemoteProjectNodeOnline reports whether targetNodeID is reachable for
// cross-node project RPCs via either a connected legacy WebSocket node or an
// online QUIC Mesh peer.
func (h *Hub) isRemoteProjectNodeOnline(targetNodeID string) bool {
	if h == nil {
		return false
	}
	id := strings.TrimSpace(targetNodeID)
	if id == "" {
		return false
	}
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			return true
		}
	}
	_, ok := h.resolveOnlineMeshProjectPeer(id)
	return ok
}

func (h *Hub) callLegacyWSNodeRPC(ctx context.Context, targetNodeID, requiredPerm, action string, args any, timeout time.Duration) (*node.Result, error) {
	if h == nil || h.nodes == nil {
		return nil, fmt.Errorf("node %q is offline: %w", targetNodeID, ErrNodeOffline)
	}
	info, found := h.nodes.Get(targetNodeID)
	if !found || !info.Connected || info.Reconnecting {
		return nil, fmt.Errorf("node %q is offline: %w", targetNodeID, ErrNodeOffline)
	}
	if protocol.EffectivePriorityTier(info.PriorityTier) == protocol.PeerPriorityClientOnly {
		return nil, fmt.Errorf("%w: node %q has priorityTier %q and does not permit remote operations", ErrMeshPolicyDenied, targetNodeID, protocol.PeerPriorityClientOnly)
	}
	if requiredPerm != "" && !slices.Contains(info.Permissions, requiredPerm) {
		return nil, fmt.Errorf("%w: node %q does not have %q permission enabled", ErrMeshPolicyDenied, targetNodeID, node.PermLabel(requiredPerm))
	}
	res, _, err := h.nodes.Call(ctx, targetNodeID, action, args, timeout)
	return res, err
}

func (h *Hub) callMeshPeerNodeRPC(ctx context.Context, targetNodeID string, peerID mesh.PeerID, requiredPerm, action string, args any, timeout time.Duration) (*node.Result, error) {
	if h == nil {
		return nil, fmt.Errorf("node %q is offline: %w", targetNodeID, ErrNodeOffline)
	}
	if err := h.checkMeshPeerPermission(targetNodeID, requiredPerm); err != nil {
		return nil, err
	}
	res, err := CallMeshProjectRPC(ctx, h.MeshNode(), peerID, action, args, timeout)
	if err != nil {
		if errors.Is(err, mesh.ErrUnknownPeer) || errors.Is(err, mesh.ErrNodeClosed) {
			return nil, fmt.Errorf("node %q is offline: %w", targetNodeID, ErrNodeOffline)
		}
		return nil, err
	}
	return res, nil
}

// callRemoteNodeRPC routes a cross-node RPC to either a connected legacy WebSocket
// node in h.nodes or an online QUIC Mesh peer over mesh.StreamProjectRPC, enforcing
// symmetric client_only and requiredPerm checks on both tracks.
func (h *Hub) callRemoteNodeRPC(ctx context.Context, targetNodeID, requiredPerm, action string, args any, timeout time.Duration) (*node.Result, error) {
	id := strings.TrimSpace(targetNodeID)
	if h == nil || id == "" {
		return nil, fmt.Errorf("node %q is offline: %w", id, ErrNodeOffline)
	}
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			return h.callLegacyWSNodeRPC(ctx, id, requiredPerm, action, args, timeout)
		}
	}
	peerID, ok := h.resolveOnlineMeshProjectPeer(id)
	if !ok {
		return nil, fmt.Errorf("node %q is offline: %w", id, ErrNodeOffline)
	}
	return h.callMeshPeerNodeRPC(ctx, id, peerID, requiredPerm, action, args, timeout)
}

// callRemoteProjectRPC routes a cross-node project RPC with node.PermFiles enforcement.
func (h *Hub) callRemoteProjectRPC(ctx context.Context, targetNodeID, action string, args any, timeout time.Duration) (*node.Result, error) {
	return h.callRemoteNodeRPC(ctx, targetNodeID, node.PermFiles, action, args, timeout)
}

func (h *Hub) localRelayURLForProject(ctx context.Context, proj project.ProjectConfig) (remoteURL, credEnv string, err error) {
	if proj.Relay.EffectiveMode() == project.RelayModeExternal {
		return strings.TrimSpace(proj.Relay.URL), strings.TrimSpace(proj.Relay.CredEnvVar), nil
	}
	if h.mirrors == nil {
		return "", "", errors.New("mirror manager unavailable")
	}
	mirrorPath, err := h.mirrors.EnsureMirror(ctx, proj.ID)
	if err != nil {
		return "", "", err
	}
	return mirrorPath, "", nil
}

func (h *Hub) localRelayURLForArgs(ctx context.Context, projectID, relayMode, relayURL, credEnvVar string) (remoteURL, effectiveCredEnv string, err error) {
	if strings.EqualFold(strings.TrimSpace(relayMode), project.RelayModeExternal) {
		u := strings.TrimSpace(relayURL)
		if u == "" {
			return "", "", &project.Error{Code: project.ErrCodeInvalidRemoteURL, Message: "relayUrl is required when relayMode is external"}
		}
		if err := project.ValidateRemoteURL(u); err != nil {
			return "", "", err
		}
		if err := project.ValidateCredEnvVar(credEnvVar); err != nil {
			return "", "", err
		}
		return u, strings.TrimSpace(credEnvVar), nil
	}
	if err := project.ValidateProjectID(projectID); err != nil {
		return "", "", err
	}
	if u := strings.TrimSpace(relayURL); u != "" {
		if err := project.ValidateRemoteURL(u); err != nil {
			return "", "", err
		}
		if err := project.ValidateCredEnvVar(credEnvVar); err != nil {
			return "", "", err
		}
		return u, strings.TrimSpace(credEnvVar), nil
	}
	if h == nil || h.mirrors == nil {
		return "", "", errors.New("mirror manager unavailable")
	}
	mirrorPath, err := h.mirrors.EnsureMirror(ctx, projectID)
	if err != nil {
		return "", "", err
	}
	return mirrorPath, "", nil
}

func parseNodeRPCError(res *node.Result, fallback string) error {
	if res == nil {
		return errors.New(fallback)
	}
	if strings.TrimSpace(res.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized {
		msg := cmp.Or(strings.TrimSpace(res.Error), fallback)
		return &protocol.WorkspaceNotAuthorizedError{Path: strings.TrimSpace(res.ErrorPath), Message: msg}
	}
	if strings.TrimSpace(res.Output) != "" {
		var structured struct {
			Code  string `json:"code"`
			Error string `json:"error"`
			Path  string `json:"path"`
		}
		if json.Unmarshal([]byte(res.Output), &structured) == nil && structured.Code != "" {
			msg := cmp.Or(structured.Error, res.Error)
			if structured.Code == protocol.ErrCodeWorkspaceNotAuthorized {
				return &protocol.WorkspaceNotAuthorizedError{Path: cmp.Or(strings.TrimSpace(structured.Path), strings.TrimSpace(res.ErrorPath)), Message: msg}
			}
			var cause error
			switch structured.Code {
			case project.ErrCodeRootCommitMismatch:
				cause = project.ErrRootCommitMismatch
			case project.ErrCodeNotGitRepo:
				cause = project.ErrNotGitRepo
			case project.ErrCodeMountConflict:
				cause = project.ErrMountConflict
			case project.ErrCodeNodeAlreadyMounted:
				cause = project.ErrNodeAlreadyMounted
			case project.ErrCodeRepoBusy:
				cause = project.ErrRepoBusy
			case project.ErrCodeMirrorNotFound:
				cause = project.ErrMirrorNotFound
			case project.ErrCodeRefForbidden:
				cause = project.ErrRefForbidden
			case project.ErrCodeWriteForbidden:
				cause = project.ErrWriteForbidden
			}
			return &project.Error{Code: structured.Code, Message: msg, Err: cause}
		}
	}
	msg := cmp.Or(strings.TrimSpace(res.Error), fallback)
	return errors.New(msg)
}

// ProjectNodeExecutor abstracts live project operations executed on a specific
// target node across Local, Legacy WS Node, and QUIC Mesh Peer transports.
type ProjectNodeExecutor interface {
	NodeID() string
	IsLocal() bool
	Probe(ctx context.Context, args node.ProjectProbeArgs) (*project.RepoProbe, error)
	Context(ctx context.Context, args node.ProjectContextArgs) (*project.ProjectContext, error)
	Attach(ctx context.Context, args node.ProjectAttachArgs) (*node.ProjectAttachResponse, error)
	Sync(ctx context.Context, args node.ProjectSyncArgs) (*node.ProjectSyncResponse, error)
	Checkout(ctx context.Context, args node.ProjectCheckoutArgs) (*node.ProjectCheckoutResponse, error)
}

func (h *Hub) localProjectExecutor(strictRemotePaths bool) localProjectNodeExecutor {
	return localProjectNodeExecutor{hub: h, strictRemotePaths: strictRemotePaths}
}

func (h *Hub) projectNodeExecutor(targetNodeID string) (ProjectNodeExecutor, error) {
	if h == nil {
		return nil, fmt.Errorf("node %q is offline: %w", strings.TrimSpace(targetNodeID), ErrNodeOffline)
	}
	if h.isLocalNodeTarget(targetNodeID) {
		return h.localProjectExecutor(false), nil
	}
	id := strings.TrimSpace(targetNodeID)
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			return legacyWSProjectNodeExecutor{hub: h, nodeID: id}, nil
		}
	}
	if peerID, ok := h.resolveOnlineMeshProjectPeer(id); ok {
		return meshPeerProjectNodeExecutor{hub: h, nodeID: id, peerID: peerID}, nil
	}
	return nil, fmt.Errorf("node %q is offline: %w", id, ErrNodeOffline)
}

type localProjectNodeExecutor struct {
	hub               *Hub
	strictRemotePaths bool
}

func (e localProjectNodeExecutor) NodeID() string { return e.hub.localProjectNodeID() }
func (e localProjectNodeExecutor) IsLocal() bool  { return true }

func isPathWithinConfiguredWorkspaces(candidate string, workspaces []config.NodeWorkspaceConfig) bool {
	realCand, err := protocol.ResolvePathFollowingSymlinks(candidate)
	if err != nil {
		return false
	}
	for i := range workspaces {
		wsPath := strings.TrimSpace(expandMeshWorkspacePath(workspaces[i].Path))
		if wsPath == "" {
			continue
		}
		wsReal, werr := protocol.ResolvePathFollowingSymlinks(wsPath)
		if werr != nil {
			continue
		}
		if protocol.IsSubpath(wsReal, realCand) {
			return true
		}
	}
	return false
}

func (e localProjectNodeExecutor) resolveLocalDir(projectID, workspaceID, rawPath string) (string, *config.NodeWorkspaceConfig, error) {
	workspaces := e.hub.snapshotLocalWorkspaces()
	wsID, pid, p := strings.TrimSpace(workspaceID), strings.TrimSpace(projectID), strings.TrimSpace(rawPath)
	if wsID != "" {
		for i := range workspaces {
			if workspaces[i].ID == wsID {
				ws := workspaces[i]
				if pid != "" && strings.TrimSpace(ws.ProjectID) != pid {
					return "", nil, fmt.Errorf("workspace %q is not bound to project %q", wsID, pid)
				}
				return ws.Path, &ws, nil
			}
		}
		if p == "" {
			if e.strictRemotePaths {
				return "", nil, &protocol.WorkspaceNotAuthorizedError{
					Path:    wsID,
					Reason:  "workspace_id_not_authorized",
					Message: fmt.Sprintf("workspace %q not found on node", wsID),
				}
			}
			return "", nil, errors.New("path or workspaceId is required")
		}
	}
	if p != "" {
		if protocol.HasDotDotSegment(p) {
			return "", nil, fmt.Errorf("path %q contains invalid path traversal segment", rawPath)
		}
		expanded := expandHomePath(p)
		if !filepath.IsAbs(expanded) {
			if !e.strictRemotePaths && e.hub != nil && e.hub.cfg != nil && e.hub.cfg.ProjectRoot != "" {
				expanded = filepath.Join(e.hub.cfg.ProjectRoot, expanded)
			} else {
				return "", nil, fmt.Errorf("path %q must be an absolute path", rawPath)
			}
		}
		clean := filepath.Clean(expanded)
		canon, rerr := protocol.ResolvePathFollowingSymlinks(clean)
		if rerr != nil {
			return "", nil, fmt.Errorf("path %q cannot be resolved: %w", rawPath, rerr)
		}
		var matchedWS *config.NodeWorkspaceConfig
		bestLen := -1
		symlinkEscape := false
		for i := range workspaces {
			wsPath := expandMeshWorkspacePath(workspaces[i].Path)
			if strings.TrimSpace(wsPath) == "" {
				continue
			}
			wsClean := filepath.Clean(wsPath)
			wsCanon, werr := protocol.ResolvePathFollowingSymlinks(wsClean)
			if werr != nil || wsCanon == "" {
				continue
			}
			if protocol.IsSubpath(wsCanon, canon) {
				if len(wsCanon) > bestLen {
					ws := workspaces[i]
					matchedWS = &ws
					bestLen = len(wsCanon)
				}
				continue
			}
			if protocol.IsLexicallyWithin(wsClean, clean) || protocol.IsLexicallyWithin(wsCanon, clean) {
				symlinkEscape = true
			}
		}
		if matchedWS != nil {
			if pid != "" && strings.TrimSpace(matchedWS.ProjectID) != "" && strings.TrimSpace(matchedWS.ProjectID) != pid {
				return "", nil, fmt.Errorf("path %q is bound to project %q, not %q", rawPath, matchedWS.ProjectID, pid)
			}
			if wsCanon, err := protocol.ResolvePathFollowingSymlinks(expandMeshWorkspacePath(matchedWS.Path)); err == nil && wsCanon == canon {
				return matchedWS.Path, matchedWS, nil
			}
			return clean, matchedWS, nil
		}
		if e.strictRemotePaths {
			if symlinkEscape {
				return "", nil, fmt.Errorf("path %q resolves outside authorized workspaces via symlink", rawPath)
			}
			if len(workspaces) == 0 {
				return "", nil, &protocol.WorkspaceNotAuthorizedError{
					Path:    clean,
					Reason:  "no_authorized_workspaces",
					Message: fmt.Sprintf("path %q is rejected: no authorized workspaces configured", rawPath),
				}
			}
			return "", nil, &protocol.WorkspaceNotAuthorizedError{
				Path:    clean,
				Reason:  "outside_authorized_workspaces",
				Message: fmt.Sprintf("path %q is outside authorized workspaces", rawPath),
			}
		}
		return clean, nil, nil
	}
	if pid != "" {
		for i := range workspaces {
			if strings.TrimSpace(workspaces[i].ProjectID) == pid {
				ws := workspaces[i]
				return ws.Path, &ws, nil
			}
		}
		return "", nil, fmt.Errorf("project %q is not mounted on this node", pid)
	}
	if e.strictRemotePaths {
		return "", nil, errors.New("workspaceId or path is required")
	}
	return "", nil, errors.New("path or workspaceId is required")
}

func (e localProjectNodeExecutor) Probe(ctx context.Context, args node.ProjectProbeArgs) (*project.RepoProbe, error) {
	dir, _, err := e.resolveLocalDir("", args.WorkspaceID, args.Path)
	if err != nil {
		return nil, err
	}
	return project.ProbeRepo(ctx, dir)
}

func (e localProjectNodeExecutor) Context(ctx context.Context, args node.ProjectContextArgs) (*project.ProjectContext, error) {
	dir, ws, err := e.resolveLocalDir(args.ProjectID, args.WorkspaceID, args.Path)
	if err != nil {
		return nil, err
	}
	opts := project.ContextOptions{
		ProjectID: strings.TrimSpace(args.ProjectID),
		NodeID:    e.hub.localProjectNodeID(),
		MaxChars:  args.MaxChars,
	}
	if ws != nil {
		opts.WorkspaceID = ws.ID
		if opts.ProjectID == "" {
			opts.ProjectID = strings.TrimSpace(ws.ProjectID)
		}
	}
	pctx, err := project.CollectProjectContext(ctx, dir, opts)
	if err != nil {
		return nil, err
	}
	if e.strictRemotePaths {
		pctx.Source = project.ContextSourceNode
	} else {
		pctx.Source = project.ContextSourceLocal
	}
	return pctx, nil
}

func (e localProjectNodeExecutor) Attach(ctx context.Context, args node.ProjectAttachArgs) (*node.ProjectAttachResponse, error) {
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return nil, err
	}
	if err := project.ValidateAutoFastForward(args.AutoFastForward); err != nil {
		return nil, err
	}
	dir, existingWS, err := e.resolveLocalDir("", args.WorkspaceID, args.Path)
	if err != nil {
		return nil, err
	}
	probe, err := project.ProbeRepo(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !probe.IsGit {
		return nil, &project.Error{
			Code:    project.ErrCodeNotGitRepo,
			Message: fmt.Sprintf("%q is not a git repository", dir),
			Err:     project.ErrNotGitRepo,
		}
	}
	workspaces := e.hub.snapshotLocalWorkspaces()
	if e.strictRemotePaths && len(workspaces) > 0 && !isPathWithinConfiguredWorkspaces(probe.RepoRoot, workspaces) {
		return nil, fmt.Errorf("repository root %q is outside authorized workspaces", probe.RepoRoot)
	}
	repoCanon := evalCleanPath(probe.RepoRoot)
	if existingWS != nil && strings.TrimSpace(args.WorkspaceID) == "" && evalCleanPath(existingWS.Path) != repoCanon {
		existingWS = nil
	}
	if mainRoot := project.MainWorktreeRoot(probe); mainRoot != "" {
		mainCanon := evalCleanPath(mainRoot)
		for i := range workspaces {
			if evalCleanPath(workspaces[i].Path) == mainCanon {
				if mainProbe, merr := project.ProbeRepo(ctx, mainRoot); merr == nil && mainProbe != nil && mainProbe.IsGit {
					probe = mainProbe
					repoCanon = evalCleanPath(probe.RepoRoot)
				}
				cp := workspaces[i]
				existingWS = &cp
				break
			}
		}
	}
	if existingWS == nil {
		for i := range workspaces {
			if evalCleanPath(workspaces[i].Path) == repoCanon {
				cp := workspaces[i]
				existingWS = &cp
				break
			}
		}
	}
	if existingWS != nil && strings.TrimSpace(existingWS.ProjectID) != "" && strings.TrimSpace(existingWS.ProjectID) != projectID {
		return nil, &project.Error{
			Code:    project.ErrCodeMountConflict,
			Message: fmt.Sprintf("directory %q is already mounted to project %q (workspace %q)", existingWS.Path, existingWS.ProjectID, existingWS.ID),
			Err:     project.ErrMountConflict,
		}
	}
	expectedRoot := strings.TrimSpace(args.ExpectedRoot)
	if expectedRoot != "" {
		if err := project.VerifyLocalRootCommit(ctx, probe.RepoRoot, expectedRoot); err != nil {
			return nil, err
		}
	}
	for _, other := range workspaces {
		if strings.TrimSpace(other.ProjectID) != projectID {
			continue
		}
		if evalCleanPath(other.Path) == repoCanon {
			continue
		}
		if info, serr := os.Stat(other.Path); serr == nil && info.IsDir() {
			return nil, &project.Error{
				Code:    project.ErrCodeNodeAlreadyMounted,
				Message: fmt.Sprintf("project %q is already mounted on node %q at %q (workspace %q)", projectID, e.hub.localProjectNodeID(), other.Path, other.ID),
				Err:     project.ErrNodeAlreadyMounted,
			}
		}
	}
	alreadyMounted := existingWS != nil && strings.TrimSpace(existingWS.ProjectID) == projectID
	remoteName := cmp.Or(strings.TrimSpace(args.RemoteName), project.DefaultRemoteName)
	if remoteURL, _, rerr := e.hub.localRelayURLForArgs(ctx, projectID, args.RelayMode, args.RelayURL, args.CredEnvVar); rerr == nil && remoteURL != "" {
		if err := project.EnsureSyncRemote(ctx, probe.RepoRoot, remoteName, remoteURL); err != nil {
			return nil, err
		}
	} else if !e.strictRemotePaths || strings.EqualFold(strings.TrimSpace(args.RelayMode), project.RelayModeExternal) {
		return nil, rerr
	}
	wsRoot := probe.RootCommit
	if expectedRoot != "" && probe.HasRootCommits() {
		wsRoot = expectedRoot
	}
	wsCfg := config.NodeWorkspaceConfig{
		ID:              strings.TrimSpace(args.WorkspaceID),
		Name:            filepath.Base(probe.RepoRoot),
		Path:            probe.RepoRoot,
		IsGit:           true,
		DefaultBranch:   probe.DefaultBranch,
		ProjectID:       projectID,
		SyncEnabled:     cloneBoolPtrHub(args.SyncEnabled),
		AutoFastForward: strings.ToLower(strings.TrimSpace(args.AutoFastForward)),
		ShadowWIP:       cloneBoolPtrHub(args.ShadowWIP),
		RootCommit:      wsRoot,
		CanonicalOrigin: probe.CanonicalOrigin,
		UpstreamURL:     probe.OriginURL,
	}
	if existingWS != nil {
		wsCfg.ID, wsCfg.Name = existingWS.ID, existingWS.Name
		if alreadyMounted {
			if wsCfg.SyncEnabled == nil {
				wsCfg.SyncEnabled = cloneBoolPtrHub(existingWS.SyncEnabled)
			}
			if wsCfg.AutoFastForward == "" {
				wsCfg.AutoFastForward = strings.ToLower(strings.TrimSpace(existingWS.AutoFastForward))
			}
			if wsCfg.ShadowWIP == nil {
				wsCfg.ShadowWIP = cloneBoolPtrHub(existingWS.ShadowWIP)
			}
		}
	}
	savedWSID, err := e.hub.upsertLocalProjectWorkspace(wsCfg)
	if err != nil {
		return nil, fmt.Errorf("save local mount: %w", err)
	}
	return &node.ProjectAttachResponse{
		Attached:     true,
		Deduplicated: alreadyMounted,
		Probe:        probe,
		WorkspaceID:  savedWSID,
	}, nil
}

func (e localProjectNodeExecutor) Sync(ctx context.Context, args node.ProjectSyncArgs) (*node.ProjectSyncResponse, error) {
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return nil, err
	}
	dir, ws, err := e.resolveLocalDir(projectID, args.WorkspaceID, args.Path)
	if err != nil {
		return nil, err
	}
	remoteURL, credEnv, err := e.hub.localRelayURLForArgs(ctx, projectID, args.RelayMode, args.RelayURL, args.CredEnvVar)
	if err != nil {
		return nil, err
	}
	direction := strings.ToLower(strings.TrimSpace(args.Direction))
	if direction == "" {
		direction = "both"
	}
	if direction != "both" && direction != "push" && direction != "fetch" {
		return nil, &project.Error{
			Code:    project.ErrCodeInvalidConfig,
			Message: fmt.Sprintf("invalid direction %q (expected both, push, or fetch)", args.Direction),
		}
	}
	refNS := cmp.Or(strings.TrimSpace(args.RefNamespace), project.DefaultRefNamespace)
	remoteName := cmp.Or(strings.TrimSpace(args.RemoteName), project.DefaultRemoteName)
	localNodeID := e.hub.localProjectNodeID()
	resp := &node.ProjectSyncResponse{}
	if direction == "push" || direction == "both" {
		shadowWIP := false
		if args.ShadowWIP != nil {
			shadowWIP = *args.ShadowWIP
		} else if ws != nil && ws.ShadowWIP != nil {
			shadowWIP = *ws.ShadowWIP
		}
		includeUntracked := shadowWIP
		if args.ShadowWIPUntracked != nil {
			includeUntracked = shadowWIP && *args.ShadowWIPUntracked
		}
		pushRes, perr := project.PushNodeRefs(ctx, project.PushOptions{
			Dir:              dir,
			NodeID:           localNodeID,
			RemoteName:       remoteName,
			RemoteURL:        remoteURL,
			RefNamespace:     refNS,
			CredEnvVar:       credEnv,
			ShadowWIP:        shadowWIP,
			IncludeUntracked: includeUntracked,
			SyncWorktrees:    true,
			ExpectedRoot:     strings.TrimSpace(args.ExpectedRoot),
		})
		e.hub.recordMountSync(projectID, localNodeID, dir, "", false, perr)
		if perr != nil {
			return nil, perr
		}
		resp.Push = pushRes
		if pushRes != nil && pushRes.RefsDigest != "" && !pushRes.Deferred {
			e.hub.recordLocalMountDigest(projectID, localNodeID, dir, pushRes.RefsDigest)
		}
		if pushRes != nil && pushRes.Pushed {
			if proj, ok := e.hub.findProjectConfig(projectID); ok {
				e.hub.notifyAfterPush(proj, localNodeID, pushRes.PushedRefs)
			}
		}
	}
	if direction == "fetch" || direction == "both" {
		autoFF := strings.ToLower(strings.TrimSpace(args.AutoFastForward))
		if autoFF == "" && ws != nil {
			autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
		}
		fetchRes, ferr := project.FetchNodeRefs(ctx, project.FetchOptions{
			Dir:             dir,
			SelfNodeID:      localNodeID,
			RemoteName:      remoteName,
			RemoteURL:       remoteURL,
			RefNamespace:    refNS,
			CredEnvVar:      credEnv,
			AutoFastForward: autoFF,
		})
		e.hub.recordMountSync(projectID, localNodeID, dir, "", false, ferr)
		if ferr != nil {
			return nil, ferr
		}
		resp.Fetch = fetchRes
	}
	return resp, nil
}

func (e localProjectNodeExecutor) Checkout(ctx context.Context, args node.ProjectCheckoutArgs) (*node.ProjectCheckoutResponse, error) {
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return nil, err
	}
	targetDir := strings.TrimSpace(args.TargetDir)
	if targetDir == "" {
		return nil, &project.Error{Code: project.ErrCodeCheckoutFailed, Message: "targetDir is required"}
	}
	if hasDotDotPathSegment(targetDir) {
		return nil, &project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q contains invalid path traversal segment", targetDir)}
	}
	expanded := expandHomePath(targetDir)
	if !filepath.IsAbs(expanded) {
		if !e.strictRemotePaths && e.hub != nil && e.hub.cfg != nil && e.hub.cfg.ProjectRoot != "" {
			expanded = filepath.Join(e.hub.cfg.ProjectRoot, expanded)
		} else {
			return nil, &project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q must be an absolute path", targetDir)}
		}
	}
	expanded = filepath.Clean(expanded)
	if e.strictRemotePaths {
		if workspaces := e.hub.snapshotLocalWorkspaces(); len(workspaces) > 0 && !isPathWithinConfiguredWorkspaces(expanded, workspaces) {
			return nil, &project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q is outside authorized workspaces", targetDir)}
		}
	}
	localNodeID := e.hub.localProjectNodeID()
	refNS := cmp.Or(strings.TrimSpace(args.RefNamespace), project.DefaultRefNamespace)
	projCfg, ok := e.hub.findProjectConfig(projectID)
	if !ok {
		projCfg = project.ProjectConfig{ID: projectID, RootCommit: strings.TrimSpace(args.ExpectedRoot)}
	}
	relayURL, relayCred, rerr := e.hub.localRelayURLForArgs(ctx, projectID, args.RelayMode, args.RelayURL, args.RelayCredEnv)
	var res *project.CheckoutResult
	if rerr != nil {
		meshRes, meshErr := e.hub.tryCheckoutProjectFromMeshPeer(ctx, projCfg, expanded)
		if meshErr != nil {
			return nil, rerr
		}
		res = meshRes
	} else {
		var cerr error
		res, cerr = project.CheckoutProject(ctx, project.CheckoutOptions{
			TargetDir:       expanded,
			UpstreamURL:     strings.TrimSpace(args.UpstreamURL),
			UpstreamCredEnv: strings.TrimSpace(args.UpstreamCredEnv),
			AllowUpstream:   args.AllowUpstream,
			RelayURL:        relayURL,
			RemoteName:      project.DefaultRemoteName,
			RefNamespace:    refNS,
			SelfNodeID:      localNodeID,
			RelayCredEnv:    relayCred,
			FromRef:         strings.TrimSpace(args.FromRef),
			Branch:          strings.TrimSpace(args.Branch),
			ExpectedRoot:    strings.TrimSpace(args.ExpectedRoot),
		})
		if cerr != nil {
			meshRes, meshErr := e.hub.tryCheckoutProjectFromMeshPeer(ctx, projCfg, expanded)
			if meshErr != nil {
				return nil, cerr
			}
			res = meshRes
		} else if res != nil && strings.TrimSpace(res.HeadSHA) == "" && strings.TrimSpace(res.RootCommit) == "" && len(e.hub.meshGitSyncCandidates(ctx, projectID)) > 0 {
			tmpDir := filepath.Join(filepath.Dir(expanded), "."+filepath.Base(expanded)+".mesh-tmp")
			_ = os.RemoveAll(tmpDir)
			if meshRes, meshErr := e.hub.tryCheckoutProjectFromMeshPeer(ctx, projCfg, tmpDir); meshErr == nil {
				_ = os.RemoveAll(expanded)
				if renErr := os.Rename(tmpDir, expanded); renErr == nil {
					meshRes.TargetDir = expanded
					res = meshRes
				} else {
					_ = os.RemoveAll(tmpDir)
				}
			} else {
				_ = os.RemoveAll(tmpDir)
			}
		}
	}
	var wsID string
	if args.RegisterWorkspace == nil || *args.RegisterWorkspace {
		wsName := cmp.Or(strings.TrimSpace(args.WorkspaceName), filepath.Base(res.TargetDir))
		var uerr error
		wsID, uerr = e.hub.upsertLocalProjectWorkspace(config.NodeWorkspaceConfig{
			Name:            wsName,
			Path:            res.TargetDir,
			IsGit:           true,
			DefaultBranch:   res.CurrentBranch,
			ProjectID:       projectID,
			RootCommit:      res.RootCommit,
			CanonicalOrigin: project.CanonicalOriginURL(res.OriginURL),
			UpstreamURL:     res.OriginURL,
		})
		if uerr != nil {
			return nil, fmt.Errorf("register local workspace: %w", uerr)
		}
	}
	return &node.ProjectCheckoutResponse{Checkout: res, WorkspaceID: wsID}, nil
}

type remoteProjectRPCCall func(ctx context.Context, action string, args any, timeout time.Duration) (*node.Result, error)

func invokeRemoteProjectProbe(ctx context.Context, call remoteProjectRPCCall, args node.ProjectProbeArgs) (*project.RepoProbe, error) {
	res, err := call(ctx, "project_probe", args, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if res == nil || !res.OK {
		return nil, parseNodeRPCError(res, "remote project_probe failed")
	}
	var p project.RepoProbe
	if uerr := json.Unmarshal([]byte(res.Output), &p); uerr != nil {
		return nil, fmt.Errorf("decode remote project_probe response: %w", uerr)
	}
	return &p, nil
}

func invokeRemoteProjectContext(ctx context.Context, nodeID string, call remoteProjectRPCCall, args node.ProjectContextArgs) (*project.ProjectContext, error) {
	res, err := call(ctx, "project_context", args, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if res == nil || !res.OK {
		return nil, parseNodeRPCError(res, "remote project_context failed")
	}
	var pctx project.ProjectContext
	if uerr := json.Unmarshal([]byte(res.Output), &pctx); uerr != nil {
		return nil, fmt.Errorf("decode remote project_context response: %w", uerr)
	}
	pctx.Source = cmp.Or(pctx.Source, project.ContextSourceNode)
	pctx.NodeID = cmp.Or(pctx.NodeID, nodeID)
	return &pctx, nil
}

func invokeRemoteProjectAttach(ctx context.Context, call remoteProjectRPCCall, args node.ProjectAttachArgs) (*node.ProjectAttachResponse, error) {
	res, err := call(ctx, "project_attach", args, 60*time.Second)
	if err != nil {
		return nil, err
	}
	if res == nil || !res.OK {
		return nil, parseNodeRPCError(res, "remote project_attach failed")
	}
	var out node.ProjectAttachResponse
	if uerr := json.Unmarshal([]byte(res.Output), &out); uerr != nil {
		return nil, fmt.Errorf("decode remote project_attach response: %w", uerr)
	}
	return &out, nil
}

func invokeRemoteProjectSync(ctx context.Context, call remoteProjectRPCCall, args node.ProjectSyncArgs) (*node.ProjectSyncResponse, error) {
	timeout := 90 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < timeout {
			timeout = rem
		}
	}
	res, err := call(ctx, "project_sync", args, timeout)
	if err != nil {
		return nil, err
	}
	if res == nil || !res.OK {
		return nil, parseNodeRPCError(res, "remote project_sync failed")
	}
	var out node.ProjectSyncResponse
	if strings.TrimSpace(res.Output) != "" {
		_ = json.Unmarshal([]byte(res.Output), &out)
	}
	return &out, nil
}

func invokeRemoteProjectCheckout(ctx context.Context, call remoteProjectRPCCall, args node.ProjectCheckoutArgs) (*node.ProjectCheckoutResponse, error) {
	res, err := call(ctx, "project_checkout", args, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	if res == nil || !res.OK {
		return nil, parseNodeRPCError(res, "remote project_checkout failed")
	}
	var out node.ProjectCheckoutResponse
	if uerr := json.Unmarshal([]byte(res.Output), &out); uerr != nil {
		return nil, fmt.Errorf("decode remote project_checkout response: %w", uerr)
	}
	if out.Checkout == nil {
		return nil, errors.New("empty checkout response from remote node")
	}
	return &out, nil
}

type legacyWSProjectNodeExecutor struct {
	hub    *Hub
	nodeID string
}

func (e legacyWSProjectNodeExecutor) NodeID() string { return e.nodeID }
func (e legacyWSProjectNodeExecutor) IsLocal() bool  { return false }
func (e legacyWSProjectNodeExecutor) call(ctx context.Context, action string, args any, timeout time.Duration) (*node.Result, error) {
	return e.hub.callLegacyWSNodeRPC(ctx, e.nodeID, node.PermFiles, action, args, timeout)
}
func (e legacyWSProjectNodeExecutor) Probe(ctx context.Context, args node.ProjectProbeArgs) (*project.RepoProbe, error) {
	return invokeRemoteProjectProbe(ctx, e.call, args)
}
func (e legacyWSProjectNodeExecutor) Context(ctx context.Context, args node.ProjectContextArgs) (*project.ProjectContext, error) {
	return invokeRemoteProjectContext(ctx, e.nodeID, e.call, args)
}
func (e legacyWSProjectNodeExecutor) Attach(ctx context.Context, args node.ProjectAttachArgs) (*node.ProjectAttachResponse, error) {
	return invokeRemoteProjectAttach(ctx, e.call, args)
}
func (e legacyWSProjectNodeExecutor) Sync(ctx context.Context, args node.ProjectSyncArgs) (*node.ProjectSyncResponse, error) {
	return invokeRemoteProjectSync(ctx, e.call, args)
}
func (e legacyWSProjectNodeExecutor) Checkout(ctx context.Context, args node.ProjectCheckoutArgs) (*node.ProjectCheckoutResponse, error) {
	return invokeRemoteProjectCheckout(ctx, e.call, args)
}

type meshPeerProjectNodeExecutor struct {
	hub    *Hub
	nodeID string
	peerID mesh.PeerID
}

func (e meshPeerProjectNodeExecutor) NodeID() string { return e.nodeID }
func (e meshPeerProjectNodeExecutor) IsLocal() bool  { return false }
func (e meshPeerProjectNodeExecutor) call(ctx context.Context, action string, args any, timeout time.Duration) (*node.Result, error) {
	return e.hub.callMeshPeerNodeRPC(ctx, e.nodeID, e.peerID, node.PermFiles, action, args, timeout)
}
func (e meshPeerProjectNodeExecutor) Probe(ctx context.Context, args node.ProjectProbeArgs) (*project.RepoProbe, error) {
	return invokeRemoteProjectProbe(ctx, e.call, args)
}
func (e meshPeerProjectNodeExecutor) Context(ctx context.Context, args node.ProjectContextArgs) (*project.ProjectContext, error) {
	return invokeRemoteProjectContext(ctx, e.nodeID, e.call, args)
}
func (e meshPeerProjectNodeExecutor) Attach(ctx context.Context, args node.ProjectAttachArgs) (*node.ProjectAttachResponse, error) {
	return invokeRemoteProjectAttach(ctx, e.call, args)
}
func (e meshPeerProjectNodeExecutor) Sync(ctx context.Context, args node.ProjectSyncArgs) (*node.ProjectSyncResponse, error) {
	return invokeRemoteProjectSync(ctx, e.call, args)
}
func (e meshPeerProjectNodeExecutor) Checkout(ctx context.Context, args node.ProjectCheckoutArgs) (*node.ProjectCheckoutResponse, error) {
	return invokeRemoteProjectCheckout(ctx, e.call, args)
}
