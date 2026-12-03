// Package node implements remote device nodes that connect to the hub over
// the authenticated Tailcat HTTP channel so bots can run files, shell, and
// desktop actions inside a secondary machine's GUI session.
package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
)

const (
	PermFiles   = "files"
	PermExec    = "exec"
	PermDesktop = "desktop"
	PermAgent   = "agent"

	defaultDisconnectGracePeriod = 30 * time.Second
)

var validNodeIDRe = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// IsValidNodeID reports whether id is a valid non-traversal node identifier.
func IsValidNodeID(id string) bool {
	id = strings.TrimSpace(id)
	return id != "" && id != "." && id != ".." && validNodeIDRe.MatchString(id)
}

// ValidPerms normalizes and filters permissions into canonical order.
func ValidPerms(in []string) []string {
	has := make(map[string]bool, len(in))
	for _, p := range in {
		has[strings.TrimSpace(p)] = true
	}
	var out []string
	for _, p := range []string{PermFiles, PermExec, PermDesktop, PermAgent} {
		if has[p] {
			out = append(out, p)
		}
	}
	return out
}

// PermLabel returns a concise label for a permission scope.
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

// RequiredPerm maps a node command action to its required permission scope.
func RequiredPerm(action string) (string, error) {
	switch action {
	case "file_read", "file_write", "file_list",
		"project_probe", "project_attach", "project_sync", "project_checkout":
		return PermFiles, nil
	case "exec", "osascript":
		return PermExec, nil
	case "screenshot", "open",
		"desktop_status", "desktop_permissions", "desktop_permission_request",
		"desktop_windows", "desktop_focus",
		"desktop_frame", "desktop_thumb", "desktop_input", "desktop_stream_offer",
		"desktop_stream_close", "desktop_stream_set_input",
		"desktop_setup", "desktop_power":
		return PermDesktop, nil
	case "agent_start", "agent_send", "agent_cancel":
		return PermAgent, nil
	default:
		return "", fmt.Errorf("unsupported node action %q", action)
	}
}

// RequiredPermForCall resolves the required permission scope for an action
// taking its arguments and the local OS into account (for example, bare
// executable launches via "open" require PermExec).
func RequiredPermForCall(action string, rawArgs json.RawMessage) (string, error) {
	return RequiredPermForCallOnOS(action, rawArgs, runtime.GOOS)
}

// RequiredPermForCallOnOS resolves the required permission scope for an action
// targeting targetOS. Under PermDesktop, "open" is restricted strictly to
// url.Parse-validated http/https/mailto URLs with app == ""; any local path,
// explicit app launch, or other scheme requires PermExec.
func RequiredPermForCallOnOS(action string, rawArgs json.RawMessage, _ string) (string, error) {
	if action == "open" {
		var args struct {
			Target string `json:"target"`
			App    string `json:"app"`
		}
		if len(rawArgs) > 0 && json.Unmarshal(rawArgs, &args) == nil {
			target := strings.TrimSpace(args.Target)
			app := strings.TrimSpace(args.App)
			if app == "" && isSafeDesktopOpenURL(target) {
				return PermDesktop, nil
			}
		}
		return PermExec, nil
	}
	return RequiredPerm(action)
}

func permissionRank(mode string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case config.PermissionModePlan:
		return 0, true
	case config.PermissionModeAsk, "edit":
		return 1, true
	case config.PermissionModeAuto:
		return 2, true
	default:
		return 0, false
	}
}

// IntersectPermissionMode returns the stricter (less permissive) of requested
// and ceiling, enforcing downward-only permission mode intersection.
// Legacy "edit" is normalized to "ask".
func IntersectPermissionMode(requested, ceiling string) string {
	req := strings.ToLower(strings.TrimSpace(requested))
	if req == "" {
		req = config.PermissionModeAuto
	} else if req == "edit" {
		req = config.PermissionModeAsk
	}
	ceil := strings.ToLower(strings.TrimSpace(ceiling))
	if ceil == "" {
		ceil = config.PermissionModeAuto
	} else if ceil == "edit" {
		ceil = config.PermissionModeAsk
	}
	rRank, rOK := permissionRank(req)
	if !rOK {
		req = config.PermissionModeAsk
		rRank = 1
	}
	cRank, cOK := permissionRank(ceil)
	if !cOK {
		ceil = config.PermissionModePlan
		cRank = 0
	}
	if cRank < rRank {
		return ceil
	}
	return req
}

// NodeHarnessInfo describes an agent harness installed on a remote node.
type NodeHarnessInfo struct {
	Kind                   string                         `json:"kind"`
	Label                  string                         `json:"label,omitempty"`
	Installed              bool                           `json:"installed"`
	AuthStatus             string                         `json:"authStatus,omitempty"` // "ready" | "needs_login" | "unknown"
	AuthDetail             string                         `json:"authDetail,omitempty"`
	PermissionCapabilities harness.PermissionCapabilities `json:"permissionCapabilities,omitempty"`
}

// NodeWorkspace describes a user-authorized directory or git repository on a remote node.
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

// IsSyncEnabled reports whether project Git sync is active for this workspace mount.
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
		if a[i].ID != b[i].ID ||
			a[i].Name != b[i].Name ||
			a[i].Path != b[i].Path ||
			a[i].IsGit != b[i].IsGit ||
			a[i].DefaultBranch != b[i].DefaultBranch ||
			a[i].ProjectID != b[i].ProjectID ||
			!equalBoolPtr(a[i].SyncEnabled, b[i].SyncEnabled) ||
			a[i].AutoFastForward != b[i].AutoFastForward ||
			!equalBoolPtr(a[i].ShadowWIP, b[i].ShadowWIP) ||
			a[i].RootCommit != b[i].RootCommit ||
			a[i].CanonicalOrigin != b[i].CanonicalOrigin ||
			a[i].UpstreamURL != b[i].UpstreamURL {
			return false
		}
	}
	return true
}

// NodeInfo describes a connected or recently seen remote device node.
type NodeInfo struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	OS                string            `json:"os"`
	Arch              string            `json:"arch"`
	Hostname          string            `json:"hostname"`
	HomeDir           string            `json:"homeDir,omitempty"`
	Permissions       []string          `json:"permissions"`
	ProtocolVersion   int               `json:"protocolVersion"`
	Capabilities      []string          `json:"capabilities,omitempty"`
	Version           string            `json:"version,omitempty"`
	Connected         bool              `json:"connected"`
	Reconnecting      bool              `json:"reconnecting,omitempty"`
	Transport         string            `json:"transport,omitempty"` // "ws" | "poll"
	LastSeenAt        string            `json:"lastSeenAt,omitempty"`
	Harnesses         []NodeHarnessInfo `json:"harnesses,omitempty"`
	Workspaces        []NodeWorkspace   `json:"workspaces,omitempty"`
	MaxPermissionMode string            `json:"maxPermissionMode,omitempty"`
	ActiveTaskIDs     []string          `json:"activeTaskIds,omitempty"`
}

// HasCapability reports whether the node advertised capability capName.
func (n NodeInfo) HasCapability(capName string) bool {
	return protocol.HasCapability(n.Capabilities, capName)
}

// IsOutdated reports whether the node's protocol generation trails CurrentProtocol.
func (n NodeInfo) IsOutdated() bool {
	return protocol.NormalizeProtocol(n.ProtocolVersion) < protocol.CurrentProtocol
}

// PollRequest is sent by a remote node when long-polling for commands.
type PollRequest struct {
	ID                string            `json:"id"`
	Name              string            `json:"name,omitempty"`
	OS                string            `json:"os,omitempty"`
	Arch              string            `json:"arch,omitempty"`
	Hostname          string            `json:"hostname,omitempty"`
	HomeDir           string            `json:"homeDir,omitempty"`
	Permissions       []string          `json:"permissions,omitempty"`
	ProtocolVersion   int               `json:"protocolVersion,omitempty"`
	Capabilities      []string          `json:"capabilities,omitempty"`
	Version           string            `json:"version,omitempty"`
	Harnesses         []NodeHarnessInfo `json:"harnesses,omitempty"`
	Workspaces        []NodeWorkspace   `json:"workspaces,omitempty"`
	MaxPermissionMode string            `json:"maxPermissionMode,omitempty"`
}

// Command is a single RPC invocation dispatched from the hub to a node.
type Command struct {
	CallID     string          `json:"callId"`
	Action     string          `json:"action"`
	Args       json.RawMessage `json:"args,omitempty"`
	TimeoutSec int             `json:"timeoutSec,omitempty"`
}

// Result is returned by a remote node for a Command.
type Result struct {
	CallID     string `json:"callId"`
	NodeID     string `json:"nodeId"`
	OK         bool   `json:"ok"`
	Output     string `json:"output,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
	MimeType   string `json:"mimeType,omitempty"`
	ExitCode   int    `json:"exitCode,omitempty"`
	Error      string `json:"error,omitempty"`
	SavedPath  string `json:"savedPath,omitempty"`
}

// NodeAuth carries the authenticated caller's credential binding for node
// registration over WebSocket or long-polling. An empty TokenID represents a
// master/admin credential.
type NodeAuth struct {
	TokenID          string
	AllowedNodeID    string
	ForbiddenNodeIDs map[string]bool
}

type nodeEntry struct {
	info         NodeInfo
	ownerTokenID string
	lastSeen     time.Time
	activePolls  int
	connected    bool
	inGrace      bool
	transport    string // "ws" | "poll"
	cmdCh        chan Command
	ws           *wsConn
	offlineTimer *time.Timer
	graceTimer   *time.Timer
	activeTasks  map[string]struct{}
}

// NodeLifecycleHooks receives asynchronous notifications when a WS node
// connects/reconnects, reports a project push, or becomes permanently offline
// after its grace period.
type NodeLifecycleHooks struct {
	OnNodeReconnected   func(nodeID string, info NodeInfo, activeTaskIDs []string)
	OnNodeOffline       func(nodeID string, activeTaskIDs []string)
	OnProjectSyncPushed func(nodeID string, payload ProjectSyncPushedPayload)
}

// AgentTaskCallbacks receives streaming events and interactive prompts from a remote agent task.
type AgentTaskCallbacks struct {
	OnEvent    func(evt AgentEvent)
	OnApproval func(ctx context.Context, req AgentApprovalRequest) (harness.PermissionResponse, error)
	OnQuestion func(ctx context.Context, req AgentQuestionRequest) (harness.QuestionResponse, error)
}

// NodeAgentDispatcher is the Hub-side interface for dispatching and controlling
// remote agent tasks on connected device nodes.
type NodeAgentDispatcher interface {
	StartAgentTask(ctx context.Context, nodeID string, req AgentStartRequest, cb AgentTaskCallbacks) error
	SendAgentTask(ctx context.Context, nodeID string, req AgentSendRequest) error
	CancelAgentTask(ctx context.Context, nodeID, taskID, reason string) error
	CancelAgentTaskWithDispatch(ctx context.Context, nodeID, taskID string, dispatchSeq int64, reason string) error
}

const defaultMaxIdleAgentTasks = 64

type agentTaskEntry struct {
	nodeID      string
	taskID      string
	dispatchSeq int64
	cb          AgentTaskCallbacks
	running     bool
	doneAt      time.Time
	ctx         context.Context
	cancel      context.CancelFunc
}

var _ NodeAgentDispatcher = (*Registry)(nil)

// Registry tracks remote device nodes connected to the hub and routes RPC calls
// and remote agent tasks.
type Registry struct {
	mu                    sync.Mutex
	nodes                 map[string]*nodeEntry
	tokenNode             map[string]string
	pending               map[string]chan Result
	pendingNode           map[string]string
	agentTasks            map[string]*agentTaskEntry
	maxIdleAgentTasks     int
	disconnectGracePeriod time.Duration
	hooks                 NodeLifecycleHooks
	onChange              func()
}

// NewRegistry creates a Registry. onChange is invoked asynchronously outside
// locks whenever a node connects, disconnects, or updates its permissions.
func NewRegistry(onChange func()) *Registry {
	return &Registry{
		nodes:                 make(map[string]*nodeEntry),
		tokenNode:             make(map[string]string),
		pending:               make(map[string]chan Result),
		pendingNode:           make(map[string]string),
		agentTasks:            make(map[string]*agentTaskEntry),
		maxIdleAgentTasks:     defaultMaxIdleAgentTasks,
		disconnectGracePeriod: defaultDisconnectGracePeriod,
		onChange:              onChange,
	}
}

// RemoveAgentTask removes taskID from the registry's tracked remote agent tasks
// and cancels its prompt context if still active.
func (r *Registry) RemoveAgentTask(taskID string) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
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

// NodeIDForToken returns the node ID currently bound to device tokenID.
func (r *Registry) NodeIDForToken(tokenID string) (string, bool) {
	tokID := strings.TrimSpace(tokenID)
	if tokID == "" {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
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
	tokID := strings.TrimSpace(auth.TokenID)
	if tokID != "" {
		e.ownerTokenID = tokID
		r.tokenNode[tokID] = id
		return
	}
	if e.ownerTokenID != "" {
		delete(r.tokenNode, e.ownerTokenID)
		e.ownerTokenID = ""
	}
}

// SetDisconnectGracePeriod configures how long a WS-disconnected node with
// active remote agent tasks remains in grace before being declared offline.
func (r *Registry) SetDisconnectGracePeriod(d time.Duration) {
	if d < 0 {
		d = 0
	}
	r.mu.Lock()
	r.disconnectGracePeriod = d
	r.mu.Unlock()
}

// SetLifecycleHooks installs callbacks for WS node reconnect and offline reconciliation.
func (r *Registry) SetLifecycleHooks(hooks NodeLifecycleHooks) {
	r.mu.Lock()
	r.hooks = hooks
	r.mu.Unlock()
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
	info.Permissions = append([]string(nil), e.info.Permissions...)
	info.Capabilities = append([]string(nil), e.info.Capabilities...)
	info.Harnesses = append([]NodeHarnessInfo(nil), e.info.Harnesses...)
	info.Workspaces = cloneNodeWorkspaces(e.info.Workspaces)
	if len(e.activeTasks) > 0 {
		ids := make([]string, 0, len(e.activeTasks))
		for tid := range e.activeTasks {
			ids = append(ids, tid)
		}
		sort.Strings(ids)
		info.ActiveTaskIDs = ids
	} else {
		info.ActiveTaskIDs = append([]string(nil), e.info.ActiveTaskIDs...)
	}
	info.ProtocolVersion = protocol.NormalizeProtocol(e.info.ProtocolVersion)
	info.Connected = isConnectedLocked(e, now)
	info.Reconnecting = e.inGrace
	info.Transport = e.transport
	if !e.lastSeen.IsZero() {
		info.LastSeenAt = e.lastSeen.UTC().Format(time.RFC3339)
	}
	return info
}

// List returns all known remote nodes sorted by ID.
func (r *Registry) List() []NodeInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	out := make([]NodeInfo, 0, len(r.nodes))
	for _, e := range r.nodes {
		out = append(out, snapshotInfoLocked(e, now))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get returns a snapshot of nodeID if registered.
func (r *Registry) Get(nodeID string) (NodeInfo, bool) {
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return NodeInfo{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.nodes[id]
	if !ok {
		return NodeInfo{}, false
	}
	return snapshotInfoLocked(e, time.Now()), true
}

// Poll registers/refreshes a node and waits up to wait for a pending command.
// Returning (nil, nil) indicates the long-poll timed out cleanly with no work.
func (r *Registry) Poll(ctx context.Context, req PollRequest, wait time.Duration) (*Command, error) {
	return r.PollWithAuth(ctx, req, wait, NodeAuth{})
}

// PollWithAuth registers/refreshes a node with credential ownership checks and
// waits up to wait for a pending command.
func (r *Registry) PollWithAuth(ctx context.Context, req PollRequest, wait time.Duration, auth NodeAuth) (*Command, error) {
	id := strings.TrimSpace(req.ID)
	if !IsValidNodeID(id) {
		return nil, fmt.Errorf("invalid node id %q", req.ID)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = id
	}
	perms := ValidPerms(req.Permissions)
	proto := protocol.NormalizeProtocol(req.ProtocolVersion)
	caps := protocol.NormalizeCapabilities(req.Capabilities)
	ver := strings.TrimSpace(req.Version)
	now := time.Now()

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
	wasConnected := isConnectedLocked(e, now)
	changed := !ok || !wasConnected ||
		e.info.Name != name ||
		e.info.OS != req.OS ||
		e.info.Arch != req.Arch ||
		e.info.Hostname != req.Hostname ||
		e.info.HomeDir != req.HomeDir ||
		e.info.ProtocolVersion != proto ||
		e.info.Version != ver ||
		e.info.MaxPermissionMode != maxPerm ||
		!slices.Equal(e.info.Capabilities, caps) ||
		!slices.Equal(e.info.Permissions, perms) ||
		!equalNodeWorkspaces(e.info.Workspaces, req.Workspaces)

	if e.offlineTimer != nil {
		e.offlineTimer.Stop()
		e.offlineTimer = nil
	}
	if e.graceTimer != nil {
		e.graceTimer.Stop()
		e.graceTimer = nil
	}
	e.inGrace = false
	e.transport = "poll"
	e.info = NodeInfo{
		ID:                id,
		Name:              name,
		OS:                req.OS,
		Arch:              req.Arch,
		Hostname:          req.Hostname,
		HomeDir:           req.HomeDir,
		Permissions:       perms,
		ProtocolVersion:   proto,
		Capabilities:      caps,
		Version:           ver,
		Harnesses:         append([]NodeHarnessInfo(nil), req.Harnesses...),
		Workspaces:        cloneNodeWorkspaces(req.Workspaces),
		MaxPermissionMode: maxPerm,
	}
	e.connected = true
	e.lastSeen = now
	e.activePolls++
	cmdCh := e.cmdCh
	r.mu.Unlock()

	if changed {
		r.notify()
	}

	defer func() {
		r.mu.Lock()
		e.activePolls--
		e.lastSeen = time.Now()
		if e.activePolls <= 0 && e.connected && e.ws == nil && !e.inGrace {
			if e.offlineTimer != nil {
				e.offlineTimer.Stop()
			}
			e.offlineTimer = time.AfterFunc(4*time.Second, func() {
				r.mu.Lock()
				cur := r.nodes[id]
				if cur != e || cur.activePolls > 0 || cur.ws != nil || cur.inGrace || !cur.connected || time.Since(cur.lastSeen) < 3500*time.Millisecond {
					r.mu.Unlock()
					return
				}
				cur.connected = false
				cur.offlineTimer = nil
				r.mu.Unlock()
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

// Disconnect marks a node offline immediately and fails any queued commands and active agent tasks.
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
	e.connected = false
	e.inGrace = false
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
	r.notifyLostTasks(id, lostTasks, offlineHook, "remote device node disconnected")
	if wasConnected {
		r.notify()
	}
}

func (r *Registry) failNodeTasksLocked(e *nodeEntry) ([]*agentTaskEntry, func(string, []string)) {
	nodeID := e.info.ID
	var lost []*agentTaskEntry
	for tid, task := range r.agentTasks {
		if task.nodeID != nodeID {
			continue
		}
		if task.running {
			task.running = false
			if task.cancel != nil {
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
	if len(lost) == 0 {
		return nil, nil
	}
	return lost, r.hooks.OnNodeOffline
}

func (r *Registry) notifyLostTasks(nodeID string, lost []*agentTaskEntry, offlineHook func(string, []string), reason string) {
	if len(lost) == 0 {
		return
	}
	lostIDs := make([]string, 0, len(lost))
	for _, task := range lost {
		lostIDs = append(lostIDs, task.taskID)
		if task.cb.OnEvent != nil {
			task.cb.OnEvent(AgentEvent{
				TaskID:      task.taskID,
				DispatchSeq: task.dispatchSeq,
				Type:        AgentEventError,
				Error:       reason,
			})
		}
	}
	sort.Strings(lostIDs)
	if offlineHook != nil {
		go offlineHook(nodeID, lostIDs)
	}
}

// Call dispatches an action to nodeID (or auto-selects the sole connected node
// when nodeID is empty) and waits for its result.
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
	reqPerm, permErr := RequiredPermForCallOnOS(action, rawArgs, e.info.OS)
	if permErr != nil {
		r.mu.Unlock()
		return nil, targetID, permErr
	}
	if reqPerm != "" && !slices.Contains(e.info.Permissions, reqPerm) {
		r.mu.Unlock()
		return nil, targetID, fmt.Errorf("node %q does not have %q permission enabled", targetID, PermLabel(reqPerm))
	}

	callID := newCallID()
	resCh := make(chan Result, 1)
	r.pending[callID] = resCh
	r.pendingNode[callID] = targetID
	cmdCh := e.cmdCh
	ws := e.ws
	inGrace := e.inGrace
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		delete(r.pending, callID)
		delete(r.pendingNode, callID)
		r.mu.Unlock()
	}()

	cmd := Command{
		CallID:     callID,
		Action:     action,
		Args:       rawArgs,
		TimeoutSec: int(timeout.Seconds()),
	}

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
		if res.NodeID == "" {
			res.NodeID = targetID
		}
		return &res, targetID, nil
	case <-waitTimer.C:
		return nil, targetID, fmt.Errorf("node %q timed out (%s)", targetID, timeout)
	case <-ctx.Done():
		return nil, targetID, ctx.Err()
	}
}

// resolveConnectedNodeLocked acquires r.mu and returns the resolved targetID and nodeEntry
// with r.mu STILL HELD on success (and unlocked on error).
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
			return "", nil, errors.New("no connected remote device nodes (enable \"Allow Primary Host to Control This Device\" in Pebble Settings -> Connection & Devices on the other computer)")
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

// DeliverFromNode supplies a command Result from senderNodeID back to its
// waiting Call, rejecting results whose sender does not match the node that
// owns the pending call without consuming the call.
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
	expectedNode := strings.TrimSpace(r.pendingNode[res.CallID])
	if expectedNode != "" && sender != "" && expectedNode != sender {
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

// Deliver supplies a command Result from a node back to its waiting Call.
func (r *Registry) Deliver(res Result) bool {
	return r.DeliverFromNode(res.NodeID, res)
}

func newCallID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
