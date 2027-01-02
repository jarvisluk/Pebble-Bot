package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const PermFiles, PermExec, PermDesktop, PermAgent, defaultDisconnectGracePeriod = "files", "exec", "desktop", "agent", 30 * time.Second

func IsValidNodeID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || id == "." || id == ".." {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
func ValidPerms(in []string) []string {
	var mask uint8
	for _, p := range in {
		switch strings.TrimSpace(p) {
		case PermFiles:
			mask |= 1 << 0
		case PermExec:
			mask |= 1 << 1
		case PermDesktop:
			mask |= 1 << 2
		case PermAgent:
			mask |= 1 << 3
		}
	}
	if mask == 0 {
		return nil
	}
	n := int((mask & 1) + ((mask >> 1) & 1) + ((mask >> 2) & 1) + ((mask >> 3) & 1))
	out := make([]string, 0, n)
	if mask&(1<<0) != 0 {
		out = append(out, PermFiles)
	}
	if mask&(1<<1) != 0 {
		out = append(out, PermExec)
	}
	if mask&(1<<2) != 0 {
		out = append(out, PermDesktop)
	}
	if mask&(1<<3) != 0 {
		out = append(out, PermAgent)
	}
	return out
}
func PermLabel(p string) string {
	switch p {
	case PermFiles:
		return "File Access"
	case PermExec:
		return "Run Commands"
	case PermDesktop:
		return "Desktop & Automation"
	case PermAgent:
		return "Run Agents"
	default:
		return p
	}
}
func RequiredPerm(action string) (string, error) {
	switch action {
	case "file_read", "file_write", "file_list", "project_probe", "project_context", "project_attach", "project_sync", "project_checkout":
		return PermFiles, nil
	case "exec", "osascript", "secret_write", "secret_revoke":
		return PermExec, nil
	case "screenshot", "open", "desktop_status", "desktop_permissions", "desktop_permission_request", "desktop_windows", "desktop_focus", "desktop_frame", "desktop_thumb", "desktop_input", "desktop_stream_set_input", "desktop_setup", "desktop_power":
		return PermDesktop, nil
	case "agent_start", "agent_send", "agent_cancel", "worktree_prepare", "worktree_checkpoint", "worktree_diff", "worktree_land", "worktree_rollback", "worktree_remove", "worktree_ensure_target", "worktree_cleanup_target", "worktree_list", "worktree_prune":
		return PermAgent, nil
	case "embed", "workspace_add", "workspace_remove", "workspace_grant_once", "workspace_revoke_task", "workspace_set_policy":
		return "", nil
	default:
		return "", fmt.Errorf("unsupported node action %q", action)
	}
}
func RequiredPermForCall(action string, rawArgs json.RawMessage) (string, error) {
	return RequiredPermForCallOnOS(action, rawArgs, runtime.GOOS)
}
func RequiredPermForCallOnOS(action string, rawArgs json.RawMessage, _ string) (string, error) {
	if action == "open" {
		var args struct {
			Target string `json:"target"`
			App    string `json:"app"`
		}
		if len(rawArgs) > 0 && json.Unmarshal(rawArgs, &args) == nil {
			target := strings.TrimSpace(args.Target)
			if app := strings.TrimSpace(args.App); app == "" && isSafeDesktopOpenURL(target) {
				return PermDesktop, nil
			}
		}
		return PermExec, nil
	}
	return RequiredPerm(action)
}
func parsePermissionMode(mode string) (canonical string, rank int, ok bool) {
	m := strings.TrimSpace(mode)
	switch {
	case strings.EqualFold(m, config.PermissionModePlan):
		return config.PermissionModePlan, 0, true
	case strings.EqualFold(m, config.PermissionModeAsk), strings.EqualFold(m, "edit"):
		return config.PermissionModeAsk, 1, true
	case strings.EqualFold(m, config.PermissionModeAuto):
		return config.PermissionModeAuto, 2, true
	default:
		return "", 0, false
	}
}
func permissionRank(mode string) (int, bool) {
	_, rank, ok := parsePermissionMode(mode)
	return rank, ok
}
func IntersectPermissionMode(requested, ceiling string) string {
	var req string
	var rRank int
	if strings.TrimSpace(requested) == "" {
		req, rRank = config.PermissionModeAuto, 2
	} else if c, r, ok := parsePermissionMode(requested); ok {
		req, rRank = c, r
	} else {
		req, rRank = config.PermissionModeAsk, 1
	}
	var ceil string
	var cRank int
	if strings.TrimSpace(ceiling) == "" {
		ceil, cRank = config.PermissionModeAuto, 2
	} else if c, r, ok := parsePermissionMode(ceiling); ok {
		ceil, cRank = c, r
	} else {
		ceil, cRank = config.PermissionModePlan, 0
	}
	return zzPick(cRank < rRank, ceil, req)
}

type NodeHarnessInfo struct {
	Kind                   string                         `json:"kind"`
	Label                  string                         `json:"label,omitempty"`
	Installed              bool                           `json:"installed"`
	AuthStatus             string                         `json:"authStatus,omitempty"`
	AuthDetail             string                         `json:"authDetail,omitempty"`
	PermissionCapabilities harness.PermissionCapabilities `json:"permissionCapabilities,omitempty"`
}
type NodeWorkspace struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Path            string `json:"path"`
	IsGit           bool   `json:"isGit,omitempty"`
	DefaultBranch   string `json:"defaultBranch,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	SyncEnabled     *bool  `json:"syncEnabled,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
	RootCommit      string `json:"rootCommit,omitempty"`
	CanonicalOrigin string `json:"canonicalOrigin,omitempty"`
	UpstreamURL     string `json:"upstreamUrl,omitempty"`
}

func (w NodeWorkspace) IsSyncEnabled() bool {
	return strings.TrimSpace(w.ProjectID) != "" && (w.SyncEnabled == nil || *w.SyncEnabled)
}
func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func equalBoolPtr(a, b *bool) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
func cloneNodeWorkspace(ws NodeWorkspace) NodeWorkspace {
	cp := ws
	cp.SyncEnabled = cloneBoolPtr(ws.SyncEnabled)
	cp.ShadowWIP = cloneBoolPtr(ws.ShadowWIP)
	return cp
}
func cloneNodeWorkspaces(in []NodeWorkspace) []NodeWorkspace {
	if len(in) == 0 {
		return nil
	}
	out := make([]NodeWorkspace, len(in))
	for i, ws := range in {
		out[i] = cloneNodeWorkspace(ws)
	}
	return out
}
func equalNodeWorkspaces(a, b []NodeWorkspace) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Name != b[i].Name || a[i].Path != b[i].Path || a[i].IsGit != b[i].IsGit || a[i].DefaultBranch != b[i].DefaultBranch || a[i].ProjectID != b[i].ProjectID || !equalBoolPtr(a[i].SyncEnabled, b[i].SyncEnabled) || a[i].AutoFastForward != b[i].AutoFastForward || !equalBoolPtr(a[i].ShadowWIP, b[i].ShadowWIP) || a[i].RootCommit != b[i].RootCommit || a[i].CanonicalOrigin != b[i].CanonicalOrigin || a[i].UpstreamURL != b[i].UpstreamURL {
			return false
		}
	}
	return true
}
func equalNodeHarnesses(a, b []NodeHarnessInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind || a[i].Label != b[i].Label || a[i].Installed != b[i].Installed || a[i].AuthStatus != b[i].AuthStatus || a[i].AuthDetail != b[i].AuthDetail {
			return false
		}
	}
	return true
}

type NodeInfo struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	OS                  string            `json:"os"`
	Arch                string            `json:"arch"`
	Hostname            string            `json:"hostname"`
	HomeDir             string            `json:"homeDir,omitempty"`
	PriorityTier        string            `json:"priorityTier"`
	PriorityWeight      int               `json:"priorityWeight"`
	ActiveTaskCount     int               `json:"activeTaskCount"`
	OnBattery           bool              `json:"onBattery"`
	RTTMs               int               `json:"rttMs"`
	Permissions         []string          `json:"permissions"`
	ProtocolVersion     int               `json:"protocolVersion"`
	Capabilities        []string          `json:"capabilities,omitempty"`
	Version             string            `json:"version,omitempty"`
	InstallKind         string            `json:"installKind,omitempty"`
	SelfUpdateSupported bool              `json:"selfUpdateSupported,omitempty"`
	UpdateState         string            `json:"updateState,omitempty"`
	CompatStatus        string            `json:"compatStatus,omitempty"`
	CompatReason        string            `json:"compatReason,omitempty"`
	RequiredVersion     string            `json:"requiredVersion,omitempty"`
	Connected           bool              `json:"connected"`
	Reconnecting        bool              `json:"reconnecting,omitempty"`
	Transport           string            `json:"transport,omitempty"`
	LastSeenAt          string            `json:"lastSeenAt,omitempty"`
	Harnesses           []NodeHarnessInfo `json:"harnesses,omitempty"`
	HarnessesProbed     bool              `json:"harnessesProbed,omitempty"`
	Workspaces          []NodeWorkspace   `json:"workspaces,omitempty"`
	RestrictWorkspaces  bool              `json:"restrictWorkspaces"`
	MaxPermissionMode   string            `json:"maxPermissionMode,omitempty"`
	ActiveTaskIDs       []string          `json:"activeTaskIds,omitempty"`
	MeshPeerID          string            `json:"meshPeerId,omitempty"`
	MeshListenAddrs     []string            `json:"meshListenAddrs,omitempty"`
	EmbeddingModels     []string            `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool                `json:"embeddingWarm,omitempty"`
	VirtualScreens      []NodeVirtualScreen `json:"virtualScreens,omitempty"`
}

type NodeVirtualScreen struct {
	Slot       string `json:"slot"`
	PowerState string `json:"powerState,omitempty"`
}

func (n NodeInfo) HasCapability(capName string) bool {
	return protocol.HasCapability(n.Capabilities, capName)
}
func (n NodeInfo) IsOutdated() bool {
	return protocol.NormalizeProtocol(n.ProtocolVersion) < protocol.CurrentProtocol || n.CompatStatus == protocol.CompatOutdated || n.CompatStatus == protocol.CompatIncompatible
}
func (n NodeInfo) IsIncompatible() bool { return n.CompatStatus == protocol.CompatIncompatible }

type PollRequest struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name,omitempty"`
	OS                  string            `json:"os,omitempty"`
	Arch                string            `json:"arch,omitempty"`
	Hostname            string            `json:"hostname,omitempty"`
	HomeDir             string            `json:"homeDir,omitempty"`
	PriorityTier        string            `json:"priorityTier,omitempty"`
	PriorityWeight      int               `json:"priorityWeight,omitempty"`
	ActiveTaskCount     int               `json:"activeTaskCount,omitempty"`
	OnBattery           bool              `json:"onBattery,omitempty"`
	Permissions         []string          `json:"permissions,omitempty"`
	ProtocolVersion     int               `json:"protocolVersion,omitempty"`
	Capabilities        []string          `json:"capabilities,omitempty"`
	Version             string            `json:"version,omitempty"`
	InstallKind         string            `json:"installKind,omitempty"`
	SelfUpdateSupported bool              `json:"selfUpdateSupported,omitempty"`
	UpdateState         string            `json:"updateState,omitempty"`
	Harnesses           []NodeHarnessInfo `json:"harnesses,omitempty"`
	HarnessesProbed     bool              `json:"harnessesProbed,omitempty"`
	Workspaces          []NodeWorkspace   `json:"workspaces,omitempty"`
	RestrictWorkspaces  bool              `json:"restrictWorkspaces,omitempty"`
	MaxPermissionMode   string              `json:"maxPermissionMode,omitempty"`
	MeshPeerID          string              `json:"meshPeerId,omitempty"`
	MeshListenAddrs     []string            `json:"meshListenAddrs,omitempty"`
	EmbeddingModels     []string            `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool                `json:"embeddingWarm,omitempty"`
	VirtualScreens      []NodeVirtualScreen `json:"virtualScreens,omitempty"`
}

func (r *Registry) SetVirtualScreens(nodeID string, slots []NodeVirtualScreen) {
	id := strings.TrimSpace(nodeID)
	if r == nil || id == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.nodes[id]; ok && e != nil {
		e.info.VirtualScreens = append([]NodeVirtualScreen(nil), slots...)
	}
}
type Command struct {
	CallID     string          `json:"callId"`
	Action     string          `json:"action"`
	Args       json.RawMessage `json:"args,omitempty"`
	TimeoutSec int             `json:"timeoutSec,omitempty"`
}
type Result struct {
	CallID     string `json:"callId"`
	NodeID     string `json:"nodeId"`
	OK         bool   `json:"ok"`
	Output     string `json:"output,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
	MimeType   string `json:"mimeType,omitempty"`
	ExitCode   int    `json:"exitCode,omitempty"`
	Error      string `json:"error,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
	ErrorPath  string `json:"errorPath,omitempty"`
	SavedPath  string `json:"savedPath,omitempty"`
}
type NodeAuth struct {
	TokenID, AllowedNodeID string
	ForbiddenNodeIDs       map[string]bool
}
type nodeEntry struct {
	info                       NodeInfo
	ownerTokenID               string
	lastSeen                   time.Time
	lastSeenSec                int64
	lastSeenRFC3339            string
	activePolls                int
	connected, inGrace         bool
	transport                  string
	cmdCh                      chan Command
	ws                         *wsConn
	offlineTimer, graceTimer   *time.Timer
	activeTasks                map[string]struct{}
	reportedActiveTasks, rttMs int
	priorityOverride           bool
	reportedPriorityTier       string
	reportedPriorityWeight     int
}

func (e *nodeEntry) setLastSeen(t time.Time) {
	e.lastSeen = t
	if t.IsZero() {
		e.lastSeenSec = 0
		e.lastSeenRFC3339 = ""
		return
	}
	sec := t.Unix()
	if sec != e.lastSeenSec || e.lastSeenRFC3339 == "" {
		e.lastSeenSec = sec
		e.lastSeenRFC3339 = t.UTC().Format(time.RFC3339)
	}
}
type NodeLifecycleHooks struct {
	OnNodeReconnected   func(nodeID string, info NodeInfo, activeTaskIDs []string)
	OnNodeOffline       func(nodeID string, activeTaskIDs []string)
	OnProjectSyncPushed func(nodeID string, payload ProjectSyncPushedPayload)
}
type AgentTaskCallbacks struct {
	OnEvent    func(evt AgentEvent)
	OnApproval func(ctx context.Context, req AgentApprovalRequest) (harness.PermissionResponse, error)
	OnQuestion func(ctx context.Context, req AgentQuestionRequest) (harness.QuestionResponse, error)
}
type NodeAgentDispatcher interface {
	StartAgentTask(ctx context.Context, nodeID string, req AgentStartRequest, cb AgentTaskCallbacks) error
	SendAgentTask(ctx context.Context, nodeID string, req AgentSendRequest) error
	CancelAgentTask(ctx context.Context, nodeID, taskID, reason string) error
	CancelAgentTaskWithDispatch(ctx context.Context, nodeID, taskID string, dispatchSeq int64, reason string) error
}

const defaultMaxIdleAgentTasks = 64
const defaultPollOfflineTimeout = 4 * time.Second

type agentTaskEntry struct {
	nodeID, taskID string
	dispatchSeq    int64
	cb             AgentTaskCallbacks
	running        bool
	doneAt         time.Time
	ctx            context.Context
	cancel         context.CancelFunc
}

var _ NodeAgentDispatcher = (*Registry)(nil)

type Registry struct {
	mu                    sync.RWMutex
	nodes                 map[string]*nodeEntry
	meshPeerCount         atomic.Int32
	tokenNode             map[string]string
	pending               map[string]chan Result
	pendingNode           map[string]string
	agentTasks            map[string]*agentTaskEntry
	maxIdleAgentTasks     int
	disconnectGracePeriod time.Duration
	pollOfflineTimeout    time.Duration
	hooks                 NodeLifecycleHooks
	updateOfferFn         func() NodeUpdateOffer
	diagLogFn             func(nodeID, nodeName string, entries []diaglog.Entry)
	onChange              func()
}

func NewRegistry(onChange func()) *Registry {
	return &Registry{nodes: make(map[string]*nodeEntry), tokenNode: make(map[string]string), pending: make(map[string]chan Result), pendingNode: make(map[string]string), agentTasks: make(map[string]*agentTaskEntry), maxIdleAgentTasks: defaultMaxIdleAgentTasks, disconnectGracePeriod: defaultDisconnectGracePeriod, pollOfflineTimeout: defaultPollOfflineTimeout, onChange: onChange}
}
func (r *Registry) RemoveAgentTask(taskID string) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return
	}
	r.mu.Lock()
	task, ok := r.agentTasks[taskID]
	var cancel context.CancelFunc
	if ok {
		delete(r.agentTasks, taskID)
		if e, exists := r.nodes[task.nodeID]; exists {
			delete(e.activeTasks, taskID)
		}
		task.running = false
		cancel = task.cancel
	}
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
func (r *Registry) NodeIDForToken(tokenID string) (string, bool) {
	tokID := strings.TrimSpace(tokenID)
	if tokID == "" {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.tokenNode[tokID]
	return id, ok && id != ""
}
func (r *Registry) authorizeNodeBindingLocked(id string, e *nodeEntry, exists bool, _ time.Time, auth NodeAuth) error {
	tokID := strings.TrimSpace(auth.TokenID)
	if tokID == "" {
		return nil
	}
	if allowed := strings.TrimSpace(auth.AllowedNodeID); allowed != "" && allowed != id {
		return fmt.Errorf("device token is restricted to node %q and cannot claim %q", allowed, id)
	}
	if auth.ForbiddenNodeIDs != nil && auth.ForbiddenNodeIDs[id] {
		return fmt.Errorf("node id %q belongs to another device credential", id)
	}
	if bound, ok := r.tokenNode[tokID]; ok && bound != id {
		return fmt.Errorf("device token is bound to node %q and cannot claim %q", bound, id)
	}
	if exists {
		if e.ownerTokenID == "" {
			return fmt.Errorf("node id %q is owned by an admin credential and cannot be claimed by a device token", id)
		}
		if e.ownerTokenID != tokID {
			return fmt.Errorf("node id %q is already owned by another device credential", id)
		}
	}
	return nil
}
func (r *Registry) bindNodeOwnershipLocked(id string, e *nodeEntry, auth NodeAuth) {
	if tokID := strings.TrimSpace(auth.TokenID); tokID != "" {
		e.ownerTokenID, r.tokenNode[tokID] = tokID, id
		return
	}
	if e.ownerTokenID != "" {
		delete(r.tokenNode, e.ownerTokenID)
		e.ownerTokenID = ""
	}
}
func (r *Registry) SetDisconnectGracePeriod(d time.Duration) {
	d = max(d, 0)
	r.mu.Lock()
	r.disconnectGracePeriod = d
	r.mu.Unlock()
}
func (r *Registry) SetPollOfflineTimeout(d time.Duration) {
	if d <= 0 {
		d = defaultPollOfflineTimeout
	}
	r.mu.Lock()
	r.pollOfflineTimeout = d
	r.mu.Unlock()
}
func (r *Registry) SetLifecycleHooks(hooks NodeLifecycleHooks) {
	r.mu.Lock()
	r.hooks = hooks
	r.mu.Unlock()
}
func (r *Registry) SetUpdateOfferProvider(fn func() NodeUpdateOffer) {
	r.mu.Lock()
	r.updateOfferFn = fn
	r.mu.Unlock()
}
func (r *Registry) currentUpdateOffer() NodeUpdateOffer {
	r.mu.RLock()
	fn := r.updateOfferFn
	r.mu.RUnlock()
	if fn != nil {
		return fn()
	}
	target := update.DetectInstallTarget("")
	return NodeUpdateOffer{Version: protocol.AppVersion, Commit: protocol.BuildCommit, OS: runtime.GOOS, Arch: runtime.GOARCH, InstallKind: target.Kind, MinNodeVersion: protocol.MinNodeVersion, SelfBundleAvailable: target.Supported}
}
func (r *Registry) notify() {
	if r.onChange != nil {
		go r.onChange()
	}
}
func isConnectedLocked(e *nodeEntry, now time.Time) bool {
	if !e.connected {
		return false
	}
	if e.ws != nil || e.inGrace {
		return true
	}
	return e.activePolls > 0 || now.Sub(e.lastSeen) < 15*time.Second
}
func snapshotInfoLocked(e *nodeEntry, now time.Time) NodeInfo {
	info := e.info
	info.Permissions, info.Capabilities, info.Harnesses = append([]string(nil), e.info.Permissions...), append([]string(nil), e.info.Capabilities...), append([]NodeHarnessInfo(nil), e.info.Harnesses...)
	info.Workspaces = cloneNodeWorkspaces(e.info.Workspaces)
	if info.MeshListenAddrs = append([]string(nil), e.info.MeshListenAddrs...); len(e.activeTasks) > 0 {
		ids := make([]string, 0, len(e.activeTasks))
		for tid := range e.activeTasks {
			ids = append(ids, tid)
		}
		slices.Sort(ids)
		info.ActiveTaskIDs = ids
	} else {
		info.ActiveTaskIDs = append([]string(nil), e.info.ActiveTaskIDs...)
	}
	info.PriorityTier = protocol.EffectivePriorityTier(e.info.PriorityTier)
	info.PriorityWeight = protocol.EffectivePriorityWeight(info.PriorityTier, e.info.PriorityWeight)
	activeCount := len(e.activeTasks)
	if e.reportedActiveTasks > activeCount {
		activeCount = e.reportedActiveTasks
	}
	info.ActiveTaskCount, info.RTTMs = activeCount, e.rttMs
	info.ProtocolVersion = protocol.NormalizeProtocol(e.info.ProtocolVersion)
	info.Connected = isConnectedLocked(e, now)
	info.Reconnecting, info.Transport = e.inGrace, e.transport
	if !e.lastSeen.IsZero() {
		if e.lastSeenRFC3339 != "" && e.lastSeen.Unix() == e.lastSeenSec {
			info.LastSeenAt = e.lastSeenRFC3339
		} else {
			info.LastSeenAt = e.lastSeen.UTC().Format(time.RFC3339)
		}
	}
	return info
}
func (r *Registry) HasAnyMeshPeer() bool {
	return r != nil && r.meshPeerCount.Load() > 0
}
func (r *Registry) refreshMeshPeerCountLocked() {
	var n int32
	for _, e := range r.nodes {
		if strings.TrimSpace(e.info.MeshPeerID) != "" {
			n++
		}
	}
	r.meshPeerCount.Store(n)
}
func (r *Registry) List() []NodeInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	now, out := time.Now(), make([]NodeInfo, 0, len(r.nodes))
	for _, e := range r.nodes {
		out = append(out, snapshotInfoLocked(e, now))
	}
	slices.SortFunc(out, func(a, b NodeInfo) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// HasConnectedOSWithCapability reports whether any currently connected node
// matches osName and advertises capName, without cloning or sorting NodeInfo.
func (r *Registry) HasConnectedOSWithCapability(osName, capName string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	now := time.Now()
	for _, e := range r.nodes {
		if e.info.OS == osName && isConnectedLocked(e, now) && e.info.HasCapability(capName) {
			return true
		}
	}
	return false
}
func (r *Registry) Get(nodeID string) (NodeInfo, bool) {
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return NodeInfo{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.nodes[id]
	if !ok {
		return NodeInfo{}, false
	}
	return snapshotInfoLocked(e, time.Now()), true
}
func (r *Registry) ResolveConnected(target string) (NodeInfo, bool) {
	id := strings.TrimSpace(target)
	if id == "" {
		return NodeInfo{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	now := time.Now()
	if e, ok := r.nodes[id]; ok && isConnectedLocked(e, now) {
		return snapshotInfoLocked(e, now), true
	}
	var matched *nodeEntry
	matches := 0
	for _, e := range r.nodes {
		if !isConnectedLocked(e, now) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(e.info.ID), id) || strings.EqualFold(strings.TrimSpace(e.info.Name), id) {
			matched = e
			matches++
			if matches > 1 {
				return NodeInfo{}, false
			}
		}
	}
	if matches == 1 {
		return snapshotInfoLocked(matched, now), true
	}
	return NodeInfo{}, false
}

var ErrNodeNotFound = errors.New("node not found")
var ErrUnsupportedRemoteGateUpdate = errors.New("node does not support remote gate updates")

func ValidatePermissionsList(in []string) ([]string, error) {
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		p := strings.ToLower(strings.TrimSpace(raw))
		switch p {
		case PermAgent, PermExec, PermFiles, PermDesktop:
			seen[p] = true
		default:
			return nil, fmt.Errorf("invalid node permission %q (expected agent, exec, files, or desktop)", raw)
		}
	}
	out := make([]string, 0, len(seen))
	for _, p := range []string{PermAgent, PermExec, PermFiles, PermDesktop} {
		if seen[p] {
			out = append(out, p)
		}
	}
	return out, nil
}
func (r *Registry) UpdateNodeConfig(ctx context.Context, nodeID string, upd NodeConfigUpdatePayload) (NodeInfo, error) {
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return NodeInfo{}, ErrNodeNotFound
	}
	var normTier string
	if upd.PriorityTier != nil {
		var err error
		if normTier, err = protocol.NormalizePriorityTier(*upd.PriorityTier); err != nil {
			return NodeInfo{}, err
		}
		normTier = cmp.Or(normTier, protocol.PeerPriorityStandard)
	}
	if upd.PriorityWeight != nil {
		if err := protocol.ValidatePriorityWeight(*upd.PriorityWeight); err != nil {
			return NodeInfo{}, err
		}
	}
	var normPerms []string
	if upd.Permissions != nil {
		var err error
		normPerms, err = ValidatePermissionsList(*upd.Permissions)
		if err != nil {
			return NodeInfo{}, err
		}
	}
	var normMaxPerm string
	if upd.MaxPermissionMode != nil {
		norm, err := config.NormalizePermissionMode(*upd.MaxPermissionMode)
		if err != nil {
			return NodeInfo{}, err
		}
		if norm == config.PermissionModeAuto {
			norm = ""
		}
		normMaxPerm = norm
	}
	wantsGates := upd.Permissions != nil || upd.MaxPermissionMode != nil
	r.mu.Lock()
	e, ok := r.nodes[id]
	if !ok {
		r.mu.Unlock()
		return NodeInfo{}, fmt.Errorf("node %q not found: %w", id, ErrNodeNotFound)
	}
	hasCap := slices.Contains(e.info.Capabilities, protocol.CapNodeConfigUpdate)
	wsc := e.ws
	r.mu.Unlock()
	if !hasCap || wsc == nil {
		if wantsGates {
			return NodeInfo{}, ErrUnsupportedRemoteGateUpdate
		}
		return r.SetPriority(id, upd.PriorityTier, upd.PriorityWeight)
	}
	wireUpd := NodeConfigUpdatePayload{}
	if upd.PriorityTier != nil {
		t := normTier
		wireUpd.PriorityTier = &t
	}
	if upd.PriorityWeight != nil {
		w := *upd.PriorityWeight
		wireUpd.PriorityWeight = &w
	}
	if upd.Permissions != nil {
		p := append([]string{}, normPerms...)
		wireUpd.Permissions = &p
	}
	if upd.MaxPermissionMode != nil {
		m := normMaxPerm
		wireUpd.MaxPermissionMode = &m
	}
	if ctx == nil {
		ctx = context.Background()
	}
	wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	if err := wsc.writeFrame(wctx, FrameNodeConfigUpdate, wireUpd); err != nil {
		return NodeInfo{}, fmt.Errorf("send node config update: %w", err)
	}
	r.mu.Lock()
	e, ok = r.nodes[id]
	if !ok {
		r.mu.Unlock()
		return NodeInfo{}, fmt.Errorf("node %q not found: %w", id, ErrNodeNotFound)
	}
	nextTier, nextWeight := protocol.EffectivePriorityTier(e.info.PriorityTier), e.info.PriorityWeight
	if upd.PriorityTier != nil {
		if nextTier = normTier; upd.PriorityWeight == nil {
			nextWeight = protocol.DefaultPriorityWeight(nextTier)
		}
	}
	if upd.PriorityWeight != nil {
		nextWeight = protocol.EffectivePriorityWeight(nextTier, *upd.PriorityWeight)
	}
	if nextTier == protocol.PeerPriorityClientOnly {
		nextWeight = 0
	}
	e.info.PriorityTier, e.info.PriorityWeight = nextTier, nextWeight
	if upd.PriorityTier != nil || upd.PriorityWeight != nil {
		e.priorityOverride = false
	}
	if upd.Permissions != nil {
		e.info.Permissions = append([]string{}, normPerms...)
	}
	if upd.MaxPermissionMode != nil {
		e.info.MaxPermissionMode = normMaxPerm
	}
	snap := snapshotInfoLocked(e, time.Now())
	r.mu.Unlock()
	r.notify()
	return snap, nil
}

func (r *Registry) SetPriority(nodeID string, tier *string, weight *int) (NodeInfo, error) {
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return NodeInfo{}, ErrNodeNotFound
	}
	var normTier string
	if tier != nil {
		var err error
		if normTier, err = protocol.NormalizePriorityTier(*tier); err != nil {
			return NodeInfo{}, err
		}
		normTier = cmp.Or(normTier, protocol.PeerPriorityStandard)
	}
	if weight != nil {
		if err := protocol.ValidatePriorityWeight(*weight); err != nil {
			return NodeInfo{}, err
		}
	}
	r.mu.Lock()
	e, ok := r.nodes[id]
	if !ok {
		r.mu.Unlock()
		return NodeInfo{}, fmt.Errorf("node %q not found: %w", id, ErrNodeNotFound)
	}
	nextTier, nextWeight := protocol.EffectivePriorityTier(e.info.PriorityTier), e.info.PriorityWeight
	if tier != nil {
		if nextTier = normTier; weight == nil {
			nextWeight = protocol.DefaultPriorityWeight(nextTier)
		}
	}
	if weight != nil {
		nextWeight = protocol.EffectivePriorityWeight(nextTier, *weight)
	}
	if nextTier == protocol.PeerPriorityClientOnly {
		nextWeight = 0
	}
	changed := e.info.PriorityTier != nextTier || e.info.PriorityWeight != nextWeight
	e.info.PriorityTier, e.info.PriorityWeight, e.priorityOverride = nextTier, nextWeight, true
	snap := snapshotInfoLocked(e, time.Now())
	r.mu.Unlock()
	if changed {
		r.notify()
	}
	return snap, nil
}
func (r *Registry) Poll(ctx context.Context, req PollRequest, wait time.Duration) (*Command, error) {
	return r.PollWithAuth(ctx, req, wait, NodeAuth{})
}
func (r *Registry) PollWithAuth(ctx context.Context, req PollRequest, wait time.Duration, auth NodeAuth) (*Command, error) {
	id := strings.TrimSpace(req.ID)
	if !IsValidNodeID(id) {
		return nil, fmt.Errorf("invalid node id %q", req.ID)
	}
	name, perms, proto, caps, ver, now := cmp.Or(strings.TrimSpace(req.Name), id), ValidPerms(req.Permissions), protocol.NormalizeProtocol(req.ProtocolVersion), protocol.NormalizeCapabilities(req.Capabilities), strings.TrimSpace(req.Version), time.Now()
	r.mu.Lock()
	e, ok := r.nodes[id]
	if err := r.authorizeNodeBindingLocked(id, e, ok, now, auth); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	if !ok {
		e = &nodeEntry{cmdCh: make(chan Command, 8), activeTasks: make(map[string]struct{})}
		r.nodes[id] = e
	}
	r.bindNodeOwnershipLocked(id, e, auth)
	maxPerm := strings.TrimSpace(req.MaxPermissionMode)
	if norm, err := config.NormalizePermissionMode(maxPerm); err == nil {
		maxPerm = norm
	}
	prioTier := protocol.EffectivePriorityTier(req.PriorityTier)
	prioWeight := protocol.EffectivePriorityWeight(prioTier, req.PriorityWeight)
	if ok && e.priorityOverride && e.reportedPriorityTier == prioTier && e.reportedPriorityWeight == prioWeight {
		prioTier = protocol.EffectivePriorityTier(e.info.PriorityTier)
		prioWeight = protocol.EffectivePriorityWeight(prioTier, e.info.PriorityWeight)
	} else {
		e.reportedPriorityTier, e.reportedPriorityWeight, e.priorityOverride = prioTier, prioWeight, false
	}
	reportedActive := req.ActiveTaskCount
	reportedActive = max(reportedActive, 0)
	compat, wasConnected := protocol.EvaluateNodeCompat(ver, protocol.AppVersion, protocol.MinNodeVersion), isConnectedLocked(e, now)
	changed := !ok || !wasConnected || e.info.Name != name || e.info.OS != req.OS || e.info.Arch != req.Arch || e.info.Hostname != req.Hostname || e.info.HomeDir != req.HomeDir || e.info.PriorityTier != prioTier || e.info.PriorityWeight != prioWeight || e.info.OnBattery != req.OnBattery || e.info.ProtocolVersion != proto || e.info.Version != ver || e.info.InstallKind != strings.TrimSpace(req.InstallKind) || e.info.SelfUpdateSupported != req.SelfUpdateSupported || e.info.UpdateState != strings.TrimSpace(req.UpdateState) || e.info.CompatStatus != compat.Status || e.info.CompatReason != compat.Reason ||
		e.info.RequiredVersion != compat.RequiredVersion ||
		e.info.MaxPermissionMode != maxPerm ||
		!slices.Equal(e.info.Capabilities, caps) ||
		!slices.Equal(e.info.Permissions, perms) ||
		!equalNodeHarnesses(e.info.Harnesses, req.Harnesses) ||
		!equalNodeWorkspaces(e.info.Workspaces, req.Workspaces) ||
		e.info.MeshPeerID != strings.TrimSpace(req.MeshPeerID) ||
		!slices.Equal(e.info.MeshListenAddrs, req.MeshListenAddrs) ||
		!slices.Equal(e.info.EmbeddingModels, req.EmbeddingModels) ||
		e.info.EmbeddingWarm != req.EmbeddingWarm ||
		!slices.Equal(e.info.VirtualScreens, req.VirtualScreens)
	if e.offlineTimer != nil {
		e.offlineTimer.Stop()
		e.offlineTimer = nil
	}
	if e.graceTimer != nil {
		e.graceTimer.Stop()
		e.graceTimer = nil
	}
	e.inGrace, e.transport, e.reportedActiveTasks = false, "poll", reportedActive
	e.info = NodeInfo{ID: id, Name: name, OS: req.OS, Arch: req.Arch, Hostname: req.Hostname, HomeDir: req.HomeDir, PriorityTier: prioTier, PriorityWeight: prioWeight, ActiveTaskCount: reportedActive, OnBattery: req.OnBattery, Permissions: perms, ProtocolVersion: proto, Capabilities: caps, Version: ver, InstallKind: strings.TrimSpace(req.InstallKind), SelfUpdateSupported: req.SelfUpdateSupported, UpdateState: strings.TrimSpace(req.UpdateState), CompatStatus: compat.Status, CompatReason: compat.Reason, RequiredVersion: compat.RequiredVersion, Harnesses: append([]NodeHarnessInfo(nil), req.Harnesses...), HarnessesProbed: req.HarnessesProbed, Workspaces: cloneNodeWorkspaces(req.Workspaces), RestrictWorkspaces: req.RestrictWorkspaces, MaxPermissionMode: maxPerm, MeshPeerID: strings.TrimSpace(req.MeshPeerID), MeshListenAddrs: append([]string(nil), req.MeshListenAddrs...), EmbeddingModels: append([]string(nil), req.EmbeddingModels...), EmbeddingWarm: req.EmbeddingWarm, VirtualScreens: append([]NodeVirtualScreen(nil), req.VirtualScreens...)}
	e.connected = true
	e.setLastSeen(now)
	e.activePolls++
	r.refreshMeshPeerCountLocked()
	cmdCh := e.cmdCh
	r.mu.Unlock()
	if changed {
		r.notify()
	}
	defer func() {
		r.mu.Lock()
		e.activePolls--
		e.setLastSeen(time.Now())
		if e.activePolls <= 0 && e.connected && e.ws == nil && !e.inGrace {
			if e.offlineTimer != nil {
				e.offlineTimer.Stop()
			}
			timeout := r.pollOfflineTimeout
			if timeout <= 0 {
				timeout = defaultPollOfflineTimeout
			}
			minIdle := timeout - timeout/8
			e.offlineTimer = time.AfterFunc(timeout, func() {
				r.mu.Lock()
				cur := r.nodes[id]
				if cur != e || cur.activePolls > 0 || cur.ws != nil || cur.inGrace || !cur.connected || time.Since(cur.lastSeen) < minIdle {
					r.mu.Unlock()
					return
				}
				cur.connected, cur.offlineTimer, cur.reportedActiveTasks = false, nil, 0
				type pendingFail struct {
					callID string
					ch     chan Result
				}
				var waiters []pendingFail
				for {
					select {
					case cmd := <-cur.cmdCh:
						if ch, ok := r.pending[cmd.CallID]; ok {
							waiters = append(waiters, pendingFail{callID: cmd.CallID, ch: ch})
							delete(r.pending, cmd.CallID)
							delete(r.pendingNode, cmd.CallID)
						}
					default:
						goto drainedPoll
					}
				}
			drainedPoll:
				for callID, nid := range r.pendingNode {
					if nid != id {
						continue
					}
					if ch, ok := r.pending[callID]; ok {
						waiters = append(waiters, pendingFail{callID: callID, ch: ch})
						delete(r.pending, callID)
					}
					delete(r.pendingNode, callID)
				}
				lostTasks, offlineHook := r.failNodeTasksLocked(cur)
				r.clearPendingPromptFramesLocked(id, "")
				r.mu.Unlock()
				for _, w := range waiters {
					select {
					case w.ch <- Result{CallID: w.callID, NodeID: id, OK: false, Error: "remote device node disconnected"}:
					default:
					}
				}
				r.notifyLostTasks(id, lostTasks, offlineHook, true, "remote device node offline (poll timeout)")
				r.notify()
			})
		}
		r.mu.Unlock()
	}()
	if wait <= 0 {
		wait = 25 * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case cmd := <-cmdCh:
		return &cmd, nil
	case <-timer.C:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (r *Registry) Disconnect(nodeID string) {
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return
	}
	r.mu.Lock()
	e, ok := r.nodes[id]
	if !ok {
		r.mu.Unlock()
		return
	}
	if e.offlineTimer != nil {
		e.offlineTimer.Stop()
		e.offlineTimer = nil
	}
	if e.graceTimer != nil {
		e.graceTimer.Stop()
		e.graceTimer = nil
	}
	wasConnected := e.connected
	e.connected, e.inGrace, e.reportedActiveTasks = false, false, 0
	ws := e.ws
	e.ws = nil
	type pendingFail struct {
		callID string
		ch     chan Result
	}
	var waiters []pendingFail
	for {
		select {
		case cmd := <-e.cmdCh:
			if ch, ok := r.pending[cmd.CallID]; ok {
				waiters = append(waiters, pendingFail{callID: cmd.CallID, ch: ch})
				delete(r.pending, cmd.CallID)
				delete(r.pendingNode, cmd.CallID)
			}
		default:
			goto drained
		}
	}
drained:
	for callID, nid := range r.pendingNode {
		if nid != id {
			continue
		}
		if ch, ok := r.pending[callID]; ok {
			waiters = append(waiters, pendingFail{callID: callID, ch: ch})
			delete(r.pending, callID)
		}
		delete(r.pendingNode, callID)
	}
	lostTasks, offlineHook := r.failNodeTasksLocked(e)
	r.mu.Unlock()
	if ws != nil {
		go ws.closeNormal("node disconnected")
	}
	for _, w := range waiters {
		select {
		case w.ch <- Result{CallID: w.callID, NodeID: id, OK: false, Error: "remote device node disconnected"}:
		default:
		}
	}
	r.notifyLostTasks(id, lostTasks, offlineHook, wasConnected, "remote device node disconnected")
	if wasConnected {
		r.notify()
	}
}
func (r *Registry) ClearAll() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if len(r.nodes) == 0 && len(r.tokenNode) == 0 {
		r.mu.Unlock()
		return nil
	}
	type pendingFail struct {
		nodeID string
		callID string
		ch     chan Result
	}
	type lostNodeTasks struct {
		nodeID string
		tasks  []*agentTaskEntry
	}
	ids := make([]string, 0, len(r.nodes))
	var sockets []*wsConn
	var waiters []pendingFail
	var lostByNode []lostNodeTasks
	offlineHook := r.hooks.OnNodeOffline

	for id, e := range r.nodes {
		ids = append(ids, id)
		if e.offlineTimer != nil {
			e.offlineTimer.Stop()
			e.offlineTimer = nil
		}
		if e.graceTimer != nil {
			e.graceTimer.Stop()
			e.graceTimer = nil
		}
		e.connected, e.inGrace, e.reportedActiveTasks = false, false, 0
		if e.ws != nil {
			sockets = append(sockets, e.ws)
			e.ws = nil
		}
		for {
			select {
			case cmd := <-e.cmdCh:
				if ch, ok := r.pending[cmd.CallID]; ok {
					waiters = append(waiters, pendingFail{nodeID: id, callID: cmd.CallID, ch: ch})
					delete(r.pending, cmd.CallID)
					delete(r.pendingNode, cmd.CallID)
				}
			default:
				goto drainedNode
			}
		}
	drainedNode:
		if len(r.agentTasks) > 0 {
			if lost, _ := r.failNodeTasksLocked(e); len(lost) > 0 {
				lostByNode = append(lostByNode, lostNodeTasks{nodeID: id, tasks: lost})
			}
		} else if len(e.activeTasks) > 0 {
			clear(e.activeTasks)
		}
	}
	if len(r.pendingNode) > 0 {
		for callID, nid := range r.pendingNode {
			if _, removing := r.nodes[nid]; !removing {
				continue
			}
			if ch, ok := r.pending[callID]; ok {
				waiters = append(waiters, pendingFail{nodeID: nid, callID: callID, ch: ch})
				delete(r.pending, callID)
			}
			delete(r.pendingNode, callID)
		}
	}
	removed := len(r.nodes)
	clear(r.nodes)
	clear(r.tokenNode)
	r.mu.Unlock()

	for _, ws := range sockets {
		w := ws
		go w.closeNormal("node disconnected")
	}
	for _, w := range waiters {
		select {
		case w.ch <- Result{CallID: w.callID, NodeID: w.nodeID, OK: false, Error: "remote device node disconnected"}:
		default:
		}
	}
	for _, entry := range lostByNode {
		r.notifyLostTasks(entry.nodeID, entry.tasks, offlineHook, false, "remote device node disconnected")
	}
	if removed > 0 {
		r.notify()
	}
	return ids
}
func (r *Registry) failNodeTasksLocked(e *nodeEntry) ([]*agentTaskEntry, func(string, []string)) {
	nodeID := e.info.ID
	var lost []*agentTaskEntry
	for tid, task := range r.agentTasks {
		if task.nodeID != nodeID {
			continue
		}
		if task.running {
			if task.running = false; task.cancel != nil {
				task.cancel()
			}
			lost = append(lost, task)
		}
		delete(r.agentTasks, tid)
		delete(e.activeTasks, tid)
	}
	for tid := range e.activeTasks {
		delete(e.activeTasks, tid)
	}
	return lost, r.hooks.OnNodeOffline
}
func (r *Registry) notifyLostTasks(nodeID string, lost []*agentTaskEntry, offlineHook func(string, []string), invokeWhenEmpty bool, reason string) {
	if len(lost) == 0 && !invokeWhenEmpty {
		return
	}
	var lostIDs []string
	if len(lost) > 0 {
		lostIDs = make([]string, 0, len(lost))
		for _, task := range lost {
			if lostIDs = append(lostIDs, task.taskID); task.cb.OnEvent != nil {
				task.cb.OnEvent(AgentEvent{TaskID: task.taskID, DispatchSeq: task.dispatchSeq, Type: AgentEventError, Error: reason})
			}
		}
		sort.Strings(lostIDs)
	}
	if offlineHook != nil {
		go offlineHook(nodeID, lostIDs)
	}
}
func (r *Registry) Call(ctx context.Context, nodeID, action string, args any, timeout time.Duration) (*Result, string, error) {
	var rawArgs json.RawMessage
	if args != nil {
		switch v := args.(type) {
		case json.RawMessage:
			rawArgs = v
		case []byte:
			rawArgs = v
		default:
			b, err := json.Marshal(args)
			if err != nil {
				return nil, "", err
			}
			rawArgs = b
		}
	}
	if _, err := RequiredPerm(action); err != nil {
		return nil, "", err
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if timeout > 5*time.Minute {
		timeout = 5 * time.Minute
	}
	targetID, e, err := r.resolveConnectedNodeLocked(nodeID, "")
	if err != nil {
		return nil, targetID, err
	}
	if e.info.IsIncompatible() {
		ver, minVer := e.info.Version, e.info.RequiredVersion
		minVer = cmp.Or(minVer, protocol.MinNodeVersion)
		r.mu.Unlock()
		return nil, targetID, &protocol.UpgradeError{Code: protocol.ErrCodeNodeVersionTooOld, Message: fmt.Sprintf("node %q version %s is too old; minimum required node version is %s", targetID, ver, minVer), MinVersion: minVer, CurrentVersion: ver, ServerVersion: protocol.AppVersion}
	}
	reqPerm, permErr := RequiredPermForCallOnOS(action, rawArgs, e.info.OS)
	if permErr != nil {
		r.mu.Unlock()
		return nil, targetID, permErr
	}
	if reqPerm != "" && !slices.Contains(e.info.Permissions, reqPerm) {
		r.mu.Unlock()
		return nil, targetID, fmt.Errorf("node %q does not have %q permission enabled", targetID, PermLabel(reqPerm))
	}
	callID, resCh := newCallID(), make(chan Result, 1)
	r.pending[callID], r.pendingNode[callID] = resCh, targetID
	cmdCh, ws, inGrace := e.cmdCh, e.ws, e.inGrace
	r.mu.Unlock()
	delivered := false
	defer func() {
		if delivered {
			return
		}
		r.mu.Lock()
		delete(r.pending, callID)
		delete(r.pendingNode, callID)
		r.mu.Unlock()
	}()
	cmd := Command{CallID: callID, Action: action, Args: rawArgs, TimeoutSec: int(timeout.Seconds())}
	if ws != nil {
		if werr := ws.writeFrame(ctx, FrameRPCCall, cmd); werr != nil {
			return nil, targetID, fmt.Errorf("failed to send rpc_call to node %q: %w", targetID, werr)
		}
	} else if inGrace {
		return nil, targetID, fmt.Errorf("node %q is temporarily disconnected", targetID)
	} else {
		enqTimer := time.NewTimer(5 * time.Second)
		select {
		case cmdCh <- cmd:
			enqTimer.Stop()
		case <-enqTimer.C:
			return nil, targetID, fmt.Errorf("node %q command queue is full", targetID)
		case <-ctx.Done():
			enqTimer.Stop()
			return nil, targetID, ctx.Err()
		}
	}
	waitTimer := time.NewTimer(timeout)
	defer waitTimer.Stop()
	select {
	case res := <-resCh:
		delivered = true
		res.NodeID = cmp.Or(res.NodeID, targetID)
		return &res, targetID, nil
	case <-waitTimer.C:
		return nil, targetID, fmt.Errorf("node %q timed out (%s)", targetID, timeout)
	case <-ctx.Done():
		return nil, targetID, ctx.Err()
	}
}
func (r *Registry) resolveConnectedNodeLocked(nodeID, reqPerm string) (string, *nodeEntry, error) {
	targetID := strings.TrimSpace(nodeID)
	r.mu.Lock()
	now := time.Now()
	if targetID == "" {
		var connected []string
		for id, e := range r.nodes {
			if isConnectedLocked(e, now) {
				connected = append(connected, id)
			}
		}
		sort.Strings(connected)
		switch len(connected) {
		case 0:
			r.mu.Unlock()
			return "", nil, errors.New("no connected remote Mesh devices (join the same Mesh in Pebble Settings -> Devices & Network on the other computer)")
		case 1:
			targetID = connected[0]
		default:
			r.mu.Unlock()
			return "", nil, fmt.Errorf("multiple devices connected (%s); specify nodeId", strings.Join(connected, ", "))
		}
	}
	e, ok := r.nodes[targetID]
	if !ok || !isConnectedLocked(e, now) {
		r.mu.Unlock()
		return targetID, nil, fmt.Errorf("node %q is not connected", targetID)
	}
	if reqPerm != "" && !slices.Contains(e.info.Permissions, reqPerm) {
		r.mu.Unlock()
		return targetID, nil, fmt.Errorf("node %q does not have %q permission enabled", targetID, PermLabel(reqPerm))
	}
	return targetID, e, nil
}
func (r *Registry) DeliverFromNode(senderNodeID string, res Result) bool {
	if res.CallID == "" {
		return false
	}
	sender := strings.TrimSpace(senderNodeID)
	r.mu.Lock()
	ch, ok := r.pending[res.CallID]
	if !ok {
		r.mu.Unlock()
		return false
	}
	if expectedNode := strings.TrimSpace(r.pendingNode[res.CallID]); expectedNode != "" && sender != "" && expectedNode != sender {
		r.mu.Unlock()
		return false
	}
	if sender != "" {
		res.NodeID = sender
	}
	delete(r.pending, res.CallID)
	delete(r.pendingNode, res.CallID)
	r.mu.Unlock()
	select {
	case ch <- res:
		return true
	default:
		return false
	}
}
func (r *Registry) Deliver(res Result) bool { return r.DeliverFromNode(res.NodeID, res) }
func newCallID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
