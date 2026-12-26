package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"github.com/jarvisluk/pebble-kit/procutil"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
	"unsafe"
	"weak"
)

var ErrProjectNotFound, ErrProjectExists, ErrNodeOffline = errors.New("project not found"), errors.New("project already exists"), errors.New("target node is offline")

const defaultHubProjectPollInterval, defaultHubProjectDebounce, defaultHubProjectStandbyInterval = 2 * time.Second, 3 * time.Second, 60 * time.Second

type ProjectMountView struct {
	NodeID          string `json:"nodeId"`
	NodeName        string `json:"nodeName"`
	Online          bool   `json:"online"`
	WorkspaceID     string `json:"workspaceId"`
	Path            string `json:"path"`
	CurrentBranch   string `json:"currentBranch,omitempty"`
	Dirty           bool   `json:"dirty"`
	SyncEnabled     bool   `json:"syncEnabled"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
	LastSyncAt      string `json:"lastSyncAt,omitempty"`
	LastError       string `json:"lastError,omitempty"`
}
type projectAccessFilterKey struct{}

func WithProjectAccessFilter(ctx context.Context, allow func(projectID string) bool) context.Context {
	if allow == nil {
		return ctx
	}
	return context.WithValue(ctx, projectAccessFilterKey{}, allow)
}
func checkProjectAccessFilter(ctx context.Context, projectID string) error {
	if ctx == nil {
		return nil
	}
	allow, ok := ctx.Value(projectAccessFilterKey{}).(func(string) bool)
	if !ok || allow == nil {
		return nil
	}
	if !allow(projectID) {
		return &project.Error{Code: "project_forbidden", Message: "bot is not permitted to access this project", Err: ErrForbidden}
	}
	return nil
}

type ProjectView struct {
	Config       project.ProjectConfig `json:"config"`
	Mounts       []ProjectMountView    `json:"mounts"`
	Mirror       *project.MirrorStatus `json:"mirror,omitempty"`
	Deduplicated bool                  `json:"deduplicated,omitempty"`
	DedupReason  string                `json:"dedupReason,omitempty"`
}
type ProjectInitialMount struct {
	NodeID          string `json:"nodeId,omitempty"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Path            string `json:"path,omitempty"`
	SyncEnabled     *bool  `json:"syncEnabled,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
}
type ProjectCreateRequest struct {
	ID              string                  `json:"id"`
	Name            string                  `json:"name,omitempty"`
	Description     string                  `json:"description,omitempty"`
	DefaultBranch   string                  `json:"defaultBranch,omitempty"`
	RootCommit      string                  `json:"rootCommit,omitempty"`
	CanonicalOrigin string                  `json:"canonicalOrigin,omitempty"`
	Relay           project.RelayConfig     `json:"relay,omitempty"`
	Upstream        *project.UpstreamConfig `json:"upstream,omitempty"`
	Sync            project.SyncPolicy      `json:"sync,omitempty"`
	BackupPeers     []string                `json:"backupPeers,omitempty"`
	InitialMount    *ProjectInitialMount    `json:"initialMount,omitempty"`
}
type ProjectRelayPatch struct {
	Mode         *string `json:"mode,omitempty"`
	URL          *string `json:"url,omitempty"`
	RefNamespace *string `json:"refNamespace,omitempty"`
	CredEnvVar   *string `json:"credEnvVar,omitempty"`
}
type ProjectUpstreamPatch struct {
	URL         *string `json:"url,omitempty"`
	MirrorFetch *bool   `json:"mirrorFetch,omitempty"`
	IntervalSec *int    `json:"intervalSec,omitempty"`
	CredEnvVar  *string `json:"credEnvVar,omitempty"`
}
type ProjectSyncPatch struct {
	AutoPush           *bool   `json:"autoPush,omitempty"`
	AutoFetch          *bool   `json:"autoFetch,omitempty"`
	IntervalSec        *int    `json:"intervalSec,omitempty"`
	ShadowWIP          *bool   `json:"shadowWip,omitempty"`
	ShadowWIPUntracked *bool   `json:"shadowWipUntracked,omitempty"`
	AutoFastForward    *string `json:"autoFastForward,omitempty"`
}
type ProjectUpdateRequest struct {
	Name          *string               `json:"name,omitempty"`
	Description   *string               `json:"description,omitempty"`
	DefaultBranch *string               `json:"defaultBranch,omitempty"`
	Relay         *ProjectRelayPatch    `json:"relay,omitempty"`
	Upstream      *ProjectUpstreamPatch `json:"upstream,omitempty"`
	ClearUpstream bool                  `json:"clearUpstream,omitempty"`
	Sync          *ProjectSyncPatch     `json:"sync,omitempty"`
	BackupPeers   *[]string             `json:"backupPeers,omitempty"`
}
type ProjectAttachRequest struct {
	NodeID          string `json:"nodeId,omitempty"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Path            string `json:"path,omitempty"`
	SyncEnabled     *bool  `json:"syncEnabled,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
}
type ProjectCheckoutRequest struct {
	NodeID            string `json:"nodeId,omitempty"`
	TargetDir         string `json:"targetDir"`
	WorkspaceName     string `json:"workspaceName,omitempty"`
	FromRef           string `json:"fromRef,omitempty"`
	Branch            string `json:"branch,omitempty"`
	AllowUpstream     *bool  `json:"allowUpstream,omitempty"`
	RegisterWorkspace *bool  `json:"registerWorkspace,omitempty"`
}
type ProjectCheckoutResponse struct {
	project.CheckoutResult
	WorkspaceID string `json:"workspaceId,omitempty"`
	NodeID      string `json:"nodeId,omitempty"`
}
type ProjectSyncRequest struct {
	NodeIDs         []string `json:"nodeIds,omitempty"`
	Direction       string   `json:"direction,omitempty"`
	FetchUpstream   *bool    `json:"fetchUpstream,omitempty"`
	AutoFastForward string   `json:"autoFastForward,omitempty"`
}
type ProjectNodeSyncResult struct {
	NodeID string               `json:"nodeId"`
	OK     bool                 `json:"ok"`
	Push   *project.PushResult  `json:"push,omitempty"`
	Fetch  *project.FetchResult `json:"fetch,omitempty"`
	Error  string               `json:"error,omitempty"`
}
type ProjectSyncResponse struct {
	ProjectID string                       `json:"projectId"`
	Upstream  *project.UpstreamFetchResult `json:"upstream,omitempty"`
	Nodes     []ProjectNodeSyncResult      `json:"nodes"`
}
type projectMountRuntime struct {
	lastSyncAt, lastError, lastDigest, pendingDigest string
	pendingSince, lastReconcile                      time.Time
	fetchQueued                                      bool
	currentBranch                                    string
	dirty                                            bool
}
type peerMirrorPushReq struct {
	refNS        string
	sourceNodeID string
}

func (h *Hub) Mirrors() *project.MirrorManager {
	if h == nil {
		return nil
	}
	return h.mirrors
}
func (h *Hub) SetStandbyMirrorSyncFunc(fn func(ctx context.Context)) {
	if h == nil {
		return
	}
	h.projectsMu.Lock()
	h.standbyMirrorSyncFn = fn
	h.projectsMu.Unlock()
}
func (h *Hub) SetPeerMirrorPushFunc(fn func(ctx context.Context, projectID, refNamespace, sourceNodeID string)) {
	if h == nil {
		return
	}
	h.projectsMu.Lock()
	h.peerMirrorPushFn = fn
	h.projectsMu.Unlock()
}
func (h *Hub) EnsureKnownProjectMirror(ctx context.Context, projectID string) error {
	if h == nil || h.mirrors == nil {
		return nil
	}
	if _, ok := h.findProjectConfig(projectID); !ok {
		return nil
	}
	_, err := h.mirrors.EnsureMirror(ctx, projectID)
	if err == nil {
		h.invalidateMirrorDigest(projectID)
	}
	return err
}
func (h *Hub) SetProjectSyncIntervals(poll, debounce, standby time.Duration) {
	if h == nil {
		return
	}
	h.projectsMu.Lock()
	h.projectPollInterval, h.projectDebounce, h.projectStandbyInterval = poll, debounce, standby
	h.projectsMu.Unlock()
	h.wakeProjectSyncLoop()
}
func (h *Hub) wakeProjectSyncLoop() {
	if h == nil || h.projectSyncWake == nil {
		return
	}
	select {
	case h.projectSyncWake <- struct{}{}:
	default:
	}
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
func (h *Hub) findProjectConfig(id string) (project.ProjectConfig, bool) {
	pid := strings.TrimSpace(id)
	if h == nil || h.cfg == nil || pid == "" {
		return project.ProjectConfig{}, false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	for _, p := range h.cfg.Projects {
		if p.ID == pid {
			return config.CloneProjectConfig(p), true
		}
	}
	return project.ProjectConfig{}, false
}
func (h *Hub) snapshotProjectConfigs() []project.ProjectConfig {
	if h == nil || h.cfg == nil {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return config.CloneProjects(h.cfg.Projects)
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
		if ws.SyncEnabled != nil {
			v := *ws.SyncEnabled
			cp.SyncEnabled = &v
		}
		if ws.ShadowWIP != nil {
			v := *ws.ShadowWIP
			cp.ShadowWIP = &v
		}
		out[i] = cp
	}
	return out
}
func (h *Hub) ProjectExists(projectID string) bool {
	_, ok := h.findProjectConfig(projectID)
	return ok
}
func (h *Hub) ProjectConfig(projectID string) (project.ProjectConfig, bool) {
	return h.findProjectConfig(projectID)
}
func (h *Hub) ProjectRefNamespace(projectID string) string {
	if proj, ok := h.findProjectConfig(projectID); ok {
		return proj.Relay.EffectiveRefNamespace()
	}
	return project.DefaultRefNamespace
}
func (h *Hub) persistProjectsRawLocked(cfg *config.HubConfig, mutateRaw func(raw *config.HubConfig) error) error {
	if cfg == nil || strings.TrimSpace(cfg.ConfigPath) == "" {
		return nil
	}
	err := h.cfgPersist.updateRawSync(cfg, mutateRaw)
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		_, saveErr := config.SaveLocal(cfg)
		return saveErr
	}
	return err
}
func cloneBoolPtrHub(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func hasDotDotPathSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(filepath.ToSlash(p), func(r rune) bool { return r == '/' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}
func rejectAPIEnvRefURL(field, raw string) error {
	if config.ContainsEnvRef(raw) {
		return &project.Error{Code: project.ErrCodeInvalidRemoteURL, Message: fmt.Sprintf("%s must not contain ${VAR} environment variable references via API; configure them directly in bots.json or use credEnvVar", field)}
	}
	return nil
}
func expandHomePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
func slugifyLocalWorkspaceID(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-'; ok {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	return cmp.Or(s, "workspace")
}
func (h *Hub) mountRuntimeKey(projectID, nodeID, workspacePath string) string {
	return strings.TrimSpace(projectID) + "\x00" + strings.TrimSpace(nodeID) + "\x00" + filepath.Clean(strings.TrimSpace(workspacePath))
}
func (h *Hub) recordMountSync(projectID, nodeID, wsPath, currentBranch string, dirty bool, syncErr error) {
	key, now := h.mountRuntimeKey(projectID, nodeID, wsPath), time.Now().UTC().Format(time.RFC3339)
	h.projectsMu.Lock()
	if h.projectMounts == nil {
		h.projectMounts = make(map[string]*projectMountRuntime)
	}
	st, ok := h.projectMounts[key]
	if !ok {
		st = &projectMountRuntime{}
		h.projectMounts[key] = st
	}
	if currentBranch != "" {
		st.currentBranch = currentBranch
	}
	if st.dirty = dirty; syncErr != nil {
		st.lastError = syncErr.Error()
	} else {
		st.lastSyncAt, st.lastError = now, ""
	}
	h.projectsMu.Unlock()
}
func (h *Hub) getMountRuntime(projectID, nodeID, wsPath string) (lastSyncAt, lastError, branch string, dirty bool) {
	key := h.mountRuntimeKey(projectID, nodeID, wsPath)
	h.projectsMu.Lock()
	defer h.projectsMu.Unlock()
	if st, ok := h.projectMounts[key]; ok {
		return st.lastSyncAt, st.lastError, st.currentBranch, st.dirty
	}
	prefix := strings.TrimSpace(projectID) + "\x00" + strings.TrimSpace(nodeID) + "\x00"
	for k, st := range h.projectMounts {
		if strings.HasPrefix(k, prefix) && st.lastSyncAt != "" {
			return st.lastSyncAt, st.lastError, st.currentBranch, st.dirty
		}
	}
	return "", "", "", false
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
	probeOne := func(ws config.NodeWorkspaceConfig) cluster.PeerWorkspace {
		pid := strings.TrimSpace(ws.ProjectID)
		lastSync, lastErr, branch, dirty := h.getMountRuntime(pid, localID, ws.Path)
		if b, d, isGit := project.FastProbeBranchAndDirty(ctx, ws.Path); isGit {
			branch, dirty = b, d
		}
		branch = cmp.Or(branch, ws.DefaultBranch)
		syncEnabled := ws.IsSyncEnabled()
		return cluster.PeerWorkspace{ID: ws.ID, Name: ws.Name, Path: ws.Path, ProjectID: pid, DefaultBranch: ws.DefaultBranch, CurrentBranch: branch, Dirty: dirty, SyncEnabled: &syncEnabled, AutoFastForward: ws.AutoFastForward, ShadowWIP: cloneBoolPtrHub(ws.ShadowWIP), LastSyncAt: lastSync, LastError: lastErr}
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
func (h *Hub) buildProjectMounts(ctx context.Context, proj project.ProjectConfig) []ProjectMountView {
	mounts, localID, localName := make([]ProjectMountView, 0), h.localProjectNodeID(), h.localProjectNodeName()
	seenNodes := map[string]bool{strings.ToLower(strings.TrimSpace(localID)): true}
	for _, ws := range h.snapshotLocalWorkspaces() {
		if strings.TrimSpace(ws.ProjectID) != proj.ID {
			continue
		}
		lastSync, lastErr, branch, dirty := h.getMountRuntime(proj.ID, localID, ws.Path)
		if b, d, isGit := project.FastProbeBranchAndDirty(ctx, ws.Path); isGit {
			branch, dirty = b, d
		}
		mounts = append(mounts, ProjectMountView{NodeID: localID, NodeName: localName, Online: true, WorkspaceID: ws.ID, Path: ws.Path, CurrentBranch: branch, Dirty: dirty, SyncEnabled: ws.IsSyncEnabled(), AutoFastForward: ws.AutoFastForward, ShadowWIP: cloneBoolPtrHub(ws.ShadowWIP), LastSyncAt: lastSync, LastError: lastErr})
	}
	if h.nodes != nil {
		for _, n := range h.nodes.List() {
			seenNodes[strings.ToLower(strings.TrimSpace(n.ID))] = true
			for _, ws := range n.Workspaces {
				if strings.TrimSpace(ws.ProjectID) != proj.ID {
					continue
				}
				lastSync, lastErr, branch, dirty := h.getMountRuntime(proj.ID, n.ID, ws.Path)
				branch = cmp.Or(branch, ws.DefaultBranch)
				online := n.Connected || h.isRemoteProjectNodeOnline(n.ID)
				mounts = append(mounts, ProjectMountView{NodeID: n.ID, NodeName: n.Name, Online: online, WorkspaceID: ws.ID, Path: ws.Path, CurrentBranch: branch, Dirty: dirty, SyncEnabled: ws.IsSyncEnabled(), AutoFastForward: ws.AutoFastForward, ShadowWIP: cloneBoolPtrHub(ws.ShadowWIP), LastSyncAt: lastSync, LastError: lastErr})
			}
		}
	}
	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		if seenNodes[strings.ToLower(strings.TrimSpace(peer.PeerID))] {
			continue
		}
		for _, ws := range peer.Workspaces {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			syncEnabled := true
			if ws.SyncEnabled != nil {
				syncEnabled = *ws.SyncEnabled
			}
			branch := strings.TrimSpace(ws.CurrentBranch)
			if branch == "" {
				branch = strings.TrimSpace(ws.DefaultBranch)
			}
			mounts = append(mounts, ProjectMountView{NodeID: peer.PeerID, NodeName: peer.PeerName, Online: peer.Online, WorkspaceID: ws.ID, Path: ws.Path, CurrentBranch: branch, Dirty: ws.Dirty, SyncEnabled: syncEnabled, AutoFastForward: ws.AutoFastForward, ShadowWIP: cloneBoolPtrHub(ws.ShadowWIP), LastSyncAt: ws.LastSyncAt, LastError: ws.LastError})
		}
	}
	return mounts
}
func (h *Hub) inspectProjectMirror(ctx context.Context, proj project.ProjectConfig) (*project.MirrorStatus, error) {
	if h.mirrors == nil {
		return &project.MirrorStatus{ProjectID: proj.ID, Exists: false, DefaultBranch: proj.DefaultBranch, RootCommit: proj.RootCommit, Nodes: []project.NodeMirrorState{}}, nil
	}
	ns := proj.Relay.EffectiveRefNamespace()
	st, err := h.mirrors.InspectMirrorWithNamespace(ctx, proj.ID, ns)
	if err != nil {
		return nil, err
	}
	st.DefaultBranch = cmp.Or(st.DefaultBranch, proj.DefaultBranch)
	if st.RootCommit = cmp.Or(st.RootCommit, proj.RootCommit); st.Upstream == nil && proj.Upstream != nil && strings.TrimSpace(proj.Upstream.URL) != "" {
		st.Upstream = &project.UpstreamMirrorState{URL: project.SanitizeURL(proj.Upstream.URL), DefaultBranch: proj.DefaultBranch, Branches: []project.RefInfo{}}
	}
	return st, nil
}
func (h *Hub) buildProjectView(ctx context.Context, proj project.ProjectConfig) *ProjectView {
	mounts := h.buildProjectMounts(ctx, proj)
	mirror, _ := h.inspectProjectMirror(ctx, proj)
	return &ProjectView{Config: proj, Mounts: mounts, Mirror: mirror}
}
func (h *Hub) ListProjects(ctx context.Context) ([]ProjectView, error) {
	if h == nil || h.cfg == nil {
		return []ProjectView{}, nil
	}
	cfgs := h.snapshotProjectConfigs()
	if len(cfgs) <= 1 {
		out := make([]ProjectView, 0, len(cfgs))
		for _, p := range cfgs {
			out = append(out, *h.buildProjectView(ctx, p))
		}
		return out, nil
	}
	out, sem := make([]ProjectView, len(cfgs)), make(chan struct{}, min(4, len(cfgs)))
	var wg sync.WaitGroup
	for i, p := range cfgs {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, proj project.ProjectConfig) {
			defer wg.Done()
			defer func() { <-sem }()
			out[idx] = *h.buildProjectView(ctx, proj)
		}(i, p)
	}
	wg.Wait()
	return out, nil
}
func (h *Hub) GetProject(ctx context.Context, id string) (*ProjectView, error) {
	proj, ok := h.findProjectConfig(id)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	return h.buildProjectView(ctx, proj), nil
}
func (h *Hub) probeMountTarget(ctx context.Context, nodeID, workspaceID, rawPath string) (probe *project.RepoProbe, existingProjectID string, err error) {
	wsID, dir := strings.TrimSpace(workspaceID), strings.TrimSpace(rawPath)
	if h.isLocalNodeTarget(nodeID) {
		localWS := h.snapshotLocalWorkspaces()
		var matchedWS *config.NodeWorkspaceConfig
		if wsID != "" {
			for i := range localWS {
				if localWS[i].ID == wsID {
					cp := localWS[i]
					matchedWS, dir = &cp, cmp.Or(dir, cp.Path)
					break
				}
			}
		}
		if dir == "" {
			return nil, "", errors.New("path or workspaceId is required")
		}
		if hasDotDotPathSegment(dir) {
			return nil, "", fmt.Errorf("path %q contains invalid path traversal segment", rawPath)
		}
		if dir = expandHomePath(dir); !filepath.IsAbs(dir) && h.cfg != nil && h.cfg.ProjectRoot != "" {
			dir = filepath.Join(h.cfg.ProjectRoot, dir)
		}
		dir = filepath.Clean(dir)
		p, perr := project.ProbeRepo(ctx, dir)
		if perr != nil {
			return nil, "", perr
		}
		if !p.IsGit {
			return nil, "", &project.Error{Code: project.ErrCodeNotGitRepo, Message: fmt.Sprintf("%q is not a git repository", dir), Err: project.ErrNotGitRepo}
		}
		repoCanon := evalCleanPath(p.RepoRoot)
		if mainRoot := project.MainWorktreeRoot(p); mainRoot != "" {
			mainCanon := evalCleanPath(mainRoot)
			for i := range localWS {
				if evalCleanPath(localWS[i].Path) == mainCanon {
					if mainProbe, merr := project.ProbeRepo(ctx, mainRoot); merr == nil && mainProbe != nil && mainProbe.IsGit {
						p = mainProbe
						repoCanon = evalCleanPath(p.RepoRoot)
					}
					cp := localWS[i]
					matchedWS = &cp
					break
				}
			}
		}
		if matchedWS == nil {
			for i := range localWS {
				if evalCleanPath(localWS[i].Path) == repoCanon {
					cp := localWS[i]
					matchedWS = &cp
					break
				}
			}
		}
		if matchedWS != nil {
			existingProjectID = strings.TrimSpace(matchedWS.ProjectID)
		}
		return p, existingProjectID, nil
	}
	targetNodeID := strings.TrimSpace(nodeID)
	if !h.isRemoteProjectNodeOnline(targetNodeID) {
		return nil, "", fmt.Errorf("node %q is offline: %w", targetNodeID, ErrNodeOffline)
	}
	res, callErr := h.callRemoteProjectRPC(ctx, targetNodeID, "project_probe", node.ProjectProbeArgs{WorkspaceID: wsID, Path: dir}, 30*time.Second)
	if callErr != nil {
		return nil, "", callErr
	}
	if !res.OK {
		return nil, "", parseNodeRPCError(res, "remote project_probe failed")
	}
	var p project.RepoProbe
	if uerr := json.Unmarshal([]byte(res.Output), &p); uerr != nil {
		return nil, "", fmt.Errorf("decode remote project_probe response: %w", uerr)
	}
	if !p.IsGit {
		return nil, "", &project.Error{Code: project.ErrCodeNotGitRepo, Message: fmt.Sprintf("%q is not a git repository", dir), Err: project.ErrNotGitRepo}
	}
	remoteWorkspaces := h.findRemoteNodeWorkspaces(targetNodeID)
	var matchedWS *remoteNodeWorkspace
	if wsID != "" {
		for i := range remoteWorkspaces {
			if remoteWorkspaces[i].ID == wsID {
				cp := remoteWorkspaces[i]
				matchedWS = &cp
				break
			}
		}
	}
	if mainRoot := project.MainWorktreeRoot(&p); mainRoot != "" {
		mainClean := filepath.Clean(mainRoot)
		for i := range remoteWorkspaces {
			if filepath.Clean(remoteWorkspaces[i].Path) == mainClean {
				cp := remoteWorkspaces[i]
				matchedWS = &cp
				break
			}
		}
	}
	if matchedWS == nil && p.RepoRoot != "" {
		repoClean := filepath.Clean(p.RepoRoot)
		for i := range remoteWorkspaces {
			if filepath.Clean(remoteWorkspaces[i].Path) == repoClean {
				cp := remoteWorkspaces[i]
				matchedWS = &cp
				break
			}
		}
	}
	if matchedWS != nil {
		existingProjectID = strings.TrimSpace(matchedWS.ProjectID)
	}
	return &p, existingProjectID, nil
}
func (h *Hub) findMatchingProjectForProbe(probe *project.RepoProbe) (project.ProjectConfig, string, bool) {
	if probe == nil {
		return project.ProjectConfig{}, "", false
	}
	cfgs := h.snapshotProjectConfigs()
	hasRoots := probe.HasRootCommits()
	if hasRoots {
		for _, p := range cfgs {
			if p.RootCommit != "" && probe.MatchesRootCommit(p.RootCommit) {
				return p, "matched_root_commit", true
			}
		}
	}
	if probe.CanonicalOrigin != "" {
		for _, p := range cfgs {
			if p.CanonicalOrigin == "" || !strings.EqualFold(p.CanonicalOrigin, probe.CanonicalOrigin) {
				continue
			}
			if p.RootCommit != "" && hasRoots && !probe.MatchesRootCommit(p.RootCommit) {
				continue
			}
			return p, "matched_canonical_origin", true
		}
	}
	return project.ProjectConfig{}, "", false
}
func (h *Hub) AddProject(ctx context.Context, req ProjectCreateRequest) (*ProjectView, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.cfg == nil {
		return nil, errors.New("hub config unavailable")
	}
	id, name, hasInitialMount := strings.TrimSpace(req.ID), strings.TrimSpace(req.Name), req.InitialMount != nil && (strings.TrimSpace(req.InitialMount.Path) != "" || strings.TrimSpace(req.InitialMount.WorkspaceID) != "")
	var preProbe *project.RepoProbe
	if hasInitialMount {
		probe, mountedProjID, perr := h.probeMountTarget(ctx, req.InitialMount.NodeID, req.InitialMount.WorkspaceID, req.InitialMount.Path)
		if perr != nil {
			return nil, perr
		}
		if preProbe = probe; mountedProjID != "" {
			if existingProj, ok := h.findProjectConfig(mountedProjID); ok {
				if err := checkProjectAccessFilter(ctx, existingProj.ID); err != nil {
					return nil, err
				}
				view, aerr := h.AttachProject(ctx, existingProj.ID, ProjectAttachRequest{NodeID: req.InitialMount.NodeID, WorkspaceID: req.InitialMount.WorkspaceID, Path: req.InitialMount.Path, SyncEnabled: req.InitialMount.SyncEnabled, AutoFastForward: req.InitialMount.AutoFastForward, ShadowWIP: req.InitialMount.ShadowWIP})
				if aerr != nil {
					return nil, aerr
				}
				view.Deduplicated, view.DedupReason = true, "already_mounted"
				return view, nil
			}
		}
		if id != "" {
			if existingByID, ok := h.findProjectConfig(id); ok {
				if existingByID.RootCommit != "" && probe.HasRootCommits() && !probe.MatchesRootCommit(existingByID.RootCommit) {
					return nil, &project.Error{Code: project.ErrCodeRootCommitMismatch, Message: fmt.Sprintf("repository root commit %s does not match existing project %q root commit %s", probe.RootCommit, existingByID.ID, existingByID.RootCommit), Err: project.ErrRootCommitMismatch}
				}
				if err := checkProjectAccessFilter(ctx, existingByID.ID); err != nil {
					return nil, err
				}
				view, aerr := h.AttachProject(ctx, existingByID.ID, ProjectAttachRequest{NodeID: req.InitialMount.NodeID, WorkspaceID: req.InitialMount.WorkspaceID, Path: req.InitialMount.Path, SyncEnabled: req.InitialMount.SyncEnabled, AutoFastForward: req.InitialMount.AutoFastForward, ShadowWIP: req.InitialMount.ShadowWIP})
				if aerr != nil {
					return nil, aerr
				}
				view.Deduplicated = true
				view.DedupReason = cmp.Or(view.DedupReason, "matched_project_id")
				return view, nil
			}
		}
		if matchedProj, reason, ok := h.findMatchingProjectForProbe(probe); ok {
			if err := checkProjectAccessFilter(ctx, matchedProj.ID); err != nil {
				return nil, err
			}
			view, aerr := h.AttachProject(ctx, matchedProj.ID, ProjectAttachRequest{NodeID: req.InitialMount.NodeID, WorkspaceID: req.InitialMount.WorkspaceID, Path: req.InitialMount.Path, SyncEnabled: req.InitialMount.SyncEnabled, AutoFastForward: req.InitialMount.AutoFastForward, ShadowWIP: req.InitialMount.ShadowWIP})
			if aerr != nil {
				return nil, aerr
			}
			view.Deduplicated = true
			view.DedupReason = cmp.Or(view.DedupReason, reason)
			return view, nil
		}
	}
	if id == "" && name != "" {
		id = project.SlugifyProjectID(name)
	}
	if id == "" && preProbe != nil && strings.TrimSpace(preProbe.RepoRoot) != "" {
		id = project.SlugifyProjectID(filepath.Base(preProbe.RepoRoot))
	}
	if name == "" {
		if preProbe != nil && strings.TrimSpace(preProbe.RepoRoot) != "" && id == project.SlugifyProjectID(filepath.Base(preProbe.RepoRoot)) {
			name = filepath.Base(preProbe.RepoRoot)
		} else {
			name = id
		}
	}
	if id != "" {
		if err := checkProjectAccessFilter(ctx, id); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	proj := project.ProjectConfig{ID: id, Name: name, Description: strings.TrimSpace(req.Description), DefaultBranch: strings.TrimSpace(req.DefaultBranch), RootCommit: strings.TrimSpace(req.RootCommit), CanonicalOrigin: strings.TrimSpace(req.CanonicalOrigin), Relay: req.Relay, Upstream: req.Upstream, Sync: req.Sync, CreatedAt: now, UpdatedAt: now}
	proj.Relay.Mode = proj.Relay.EffectiveMode()
	proj.Relay.URL = strings.TrimSpace(proj.Relay.URL)
	proj.Relay.CredEnvVar = strings.TrimSpace(proj.Relay.CredEnvVar)
	if err := rejectAPIEnvRefURL("relay.url", proj.Relay.URL); err != nil {
		return nil, err
	}
	if proj.Upstream != nil {
		u := *proj.Upstream
		u.URL = strings.TrimSpace(u.URL)
		u.CredEnvVar = strings.TrimSpace(u.CredEnvVar)
		if err := rejectAPIEnvRefURL("upstream.url", u.URL); err != nil {
			return nil, err
		}
		if u.URL == "" && u.CredEnvVar == "" {
			proj.Upstream = nil
		} else {
			if proj.Upstream = &u; proj.CanonicalOrigin == "" && u.URL != "" {
				proj.CanonicalOrigin = project.CanonicalOriginURL(u.URL)
			}
		}
	}
	if len(req.BackupPeers) > 0 {
		proj.BackupPeers = append([]string(nil), req.BackupPeers...)
	}
	if err := config.ValidateProjectConfig(proj); err != nil {
		return nil, err
	}
	proj.BackupPeers = proj.NormalizedBackupPeers()
	proj.Relay.RefNamespace = proj.Relay.EffectiveRefNamespace()
	proj.Sync.AutoFastForward = proj.Sync.EffectiveAutoFastForward()
	h.lanesMu.RLock()
	for _, existing := range h.cfg.Projects {
		if existing.ID == proj.ID {
			h.lanesMu.RUnlock()
			return nil, fmt.Errorf("project %q already exists: %w", proj.ID, ErrProjectExists)
		}
	}
	h.lanesMu.RUnlock()
	if proj.Relay.EffectiveMode() == project.RelayModeHubMirror && h.mirrors != nil {
		if _, err := h.mirrors.EnsureMirror(ctx, proj.ID); err != nil {
			return nil, err
		}
		if proj.Upstream != nil && proj.Upstream.ShouldMirrorFetch() && !config.ContainsEnvRef(proj.Upstream.URL) {
			upCtx, upCancel := context.WithTimeout(ctx, 45*time.Second)
			upRes, upErr := h.mirrors.CloneBareFromUpstream(upCtx, proj.ID, proj.Upstream.URL, proj.Upstream.CredEnvVar)
			upCancel()
			if upErr == nil && upRes != nil {
				if proj.RootCommit != "" {
					if verr := h.mirrors.VerifyRootCommit(ctx, proj.ID, proj.RootCommit); verr != nil {
						_ = h.mirrors.DeleteMirror(proj.ID)
						if errors.Is(verr, project.ErrRootCommitMismatch) {
							return nil, &project.Error{Code: project.ErrCodeRootCommitMismatch, Message: fmt.Sprintf("upstream root commit %s does not match expected %s", upRes.RootCommit, proj.RootCommit), Err: project.ErrRootCommitMismatch}
						}
						return nil, verr
					}
				} else if upRes.RootCommit != "" {
					proj.RootCommit = upRes.RootCommit
				}
				if proj.DefaultBranch == "" && upRes.DefaultBranch != "" {
					proj.DefaultBranch = upRes.DefaultBranch
				}
				h.recordProjectUpstreamSuccess(proj.ID, proj.Upstream, time.Now())
			} else if upErr != nil {
				log.Printf("[projects] initial upstream mirror fetch for %q deferred: %s", proj.ID, compactLogError(upErr))
			}
		}
	}
	h.lanesMu.Lock()
	for _, existing := range h.cfg.Projects {
		if existing.ID == proj.ID {
			h.lanesMu.Unlock()
			return nil, fmt.Errorf("project %q already exists: %w", proj.ID, ErrProjectExists)
		}
	}
	prev := config.CloneProjects(h.cfg.Projects)
	h.cfg.Projects = append(h.cfg.Projects, config.CloneProjectConfig(proj))
	if err := h.persistProjectsRawLocked(h.cfg, func(raw *config.HubConfig) error {
		for _, p := range raw.Projects {
			if p.ID == proj.ID {
				return fmt.Errorf("project %q already exists: %w", proj.ID, ErrProjectExists)
			}
		}
		raw.Projects = append(raw.Projects, config.CloneProjectConfig(proj))
		return nil
	}); err != nil {
		h.cfg.Projects = prev
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	h.invalidateMirrorDigest(proj.ID)
	if req.InitialMount != nil && (strings.TrimSpace(req.InitialMount.Path) != "" || strings.TrimSpace(req.InitialMount.WorkspaceID) != "") {
		if _, attachErr := h.AttachProject(ctx, proj.ID, ProjectAttachRequest{NodeID: req.InitialMount.NodeID, WorkspaceID: req.InitialMount.WorkspaceID, Path: req.InitialMount.Path, SyncEnabled: req.InitialMount.SyncEnabled, AutoFastForward: req.InitialMount.AutoFastForward, ShadowWIP: req.InitialMount.ShadowWIP}); attachErr != nil {
			_ = h.RemoveProject(ctx, proj.ID, true)
			return nil, attachErr
		}
	}
	h.SyncPortableMetaSnapshotForProject(proj.ID)
	h.notifyLocalSyncChange("portable", "")
	h.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": proj.ID, "action": "created"}})
	h.wakeProjectSyncLoop()
	return h.GetProject(ctx, proj.ID)
}
func (h *Hub) UpdateProject(ctx context.Context, id string, req ProjectUpdateRequest) (*ProjectView, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.cfg == nil {
		return nil, errors.New("hub config unavailable")
	}
	pid := strings.TrimSpace(id)
	if req.Relay != nil && req.Relay.URL != nil {
		if err := rejectAPIEnvRefURL("relay.url", *req.Relay.URL); err != nil {
			return nil, err
		}
	}
	if req.Upstream != nil && req.Upstream.URL != nil {
		if err := rejectAPIEnvRefURL("upstream.url", *req.Upstream.URL); err != nil {
			return nil, err
		}
	}
	h.lanesMu.Lock()
	idx := -1
	for i, p := range h.cfg.Projects {
		if p.ID == pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("project %q not found: %w", pid, ErrProjectNotFound)
	}
	prev, updated := config.CloneProjects(h.cfg.Projects), config.CloneProjectConfig(h.cfg.Projects[idx])
	prevMemRelayURL, prevMemUpstreamURL := strings.TrimSpace(updated.Relay.URL), ""
	if updated.Upstream != nil {
		prevMemUpstreamURL = strings.TrimSpace(updated.Upstream.URL)
	}
	applyPatch := func(dst *project.ProjectConfig, preserveRawURLs bool) {
		if req.Name != nil {
			if n := strings.TrimSpace(*req.Name); n != "" {
				dst.Name = n
			}
		}
		if req.Description != nil {
			dst.Description = strings.TrimSpace(*req.Description)
		}
		if req.DefaultBranch != nil {
			dst.DefaultBranch = strings.TrimSpace(*req.DefaultBranch)
		}
		if req.Relay != nil {
			if req.Relay.Mode != nil {
				dst.Relay.Mode = strings.TrimSpace(*req.Relay.Mode)
			}
			if req.Relay.URL != nil {
				if u := strings.TrimSpace(*req.Relay.URL); preserveRawURLs && config.ContainsEnvRef(dst.Relay.URL) && u != "" && u == prevMemRelayURL {
				} else {
					dst.Relay.URL = u
				}
			}
			if req.Relay.RefNamespace != nil {
				dst.Relay.RefNamespace = strings.TrimSpace(*req.Relay.RefNamespace)
			}
			if req.Relay.CredEnvVar != nil {
				dst.Relay.CredEnvVar = strings.TrimSpace(*req.Relay.CredEnvVar)
			}
		}
		if req.ClearUpstream || (req.Upstream != nil && req.Upstream.URL != nil && strings.TrimSpace(*req.Upstream.URL) == "") {
			dst.Upstream = nil
		} else if req.Upstream != nil {
			if dst.Upstream == nil {
				dst.Upstream = &project.UpstreamConfig{}
			} else {
				uCopy := *dst.Upstream
				uCopy.MirrorFetch = cloneBoolPtrHub(dst.Upstream.MirrorFetch)
				dst.Upstream = &uCopy
			}
			if req.Upstream.URL != nil {
				u := strings.TrimSpace(*req.Upstream.URL)
				if preserveRawURLs && config.ContainsEnvRef(dst.Upstream.URL) && u == prevMemUpstreamURL {
				} else {
					dst.Upstream.URL = u
				}
				if u != "" && !config.ContainsEnvRef(u) {
					dst.CanonicalOrigin = project.CanonicalOriginURL(u)
				}
			}
			if req.Upstream.MirrorFetch != nil {
				v := *req.Upstream.MirrorFetch
				dst.Upstream.MirrorFetch = &v
			}
			if req.Upstream.IntervalSec != nil {
				dst.Upstream.IntervalSec = *req.Upstream.IntervalSec
			}
			if req.Upstream.CredEnvVar != nil {
				dst.Upstream.CredEnvVar = strings.TrimSpace(*req.Upstream.CredEnvVar)
			}
			if strings.TrimSpace(dst.Upstream.URL) == "" && strings.TrimSpace(dst.Upstream.CredEnvVar) == "" {
				dst.Upstream = nil
			}
		}
		if req.Sync != nil {
			if req.Sync.AutoPush != nil {
				v := *req.Sync.AutoPush
				dst.Sync.AutoPush = &v
			}
			if req.Sync.AutoFetch != nil {
				v := *req.Sync.AutoFetch
				dst.Sync.AutoFetch = &v
			}
			if req.Sync.IntervalSec != nil {
				dst.Sync.IntervalSec = *req.Sync.IntervalSec
			}
			if req.Sync.ShadowWIP != nil {
				dst.Sync.ShadowWIP = *req.Sync.ShadowWIP
			}
			if req.Sync.ShadowWIPUntracked != nil {
				v := *req.Sync.ShadowWIPUntracked
				dst.Sync.ShadowWIPUntracked = &v
			}
			if req.Sync.AutoFastForward != nil {
				dst.Sync.AutoFastForward = strings.ToLower(strings.TrimSpace(*req.Sync.AutoFastForward))
			}
		}
		if req.BackupPeers != nil {
			dst.BackupPeers = append([]string(nil), (*req.BackupPeers)...)
		}
		dst.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	applyPatch(&updated, false)
	if err := config.ValidateProjectConfig(updated); err != nil {
		h.lanesMu.Unlock()
		return nil, err
	}
	updated.BackupPeers = updated.NormalizedBackupPeers()
	updated.Relay.Mode = updated.Relay.EffectiveMode()
	updated.Relay.RefNamespace = updated.Relay.EffectiveRefNamespace()
	updated.Sync.AutoFastForward = updated.Sync.EffectiveAutoFastForward()
	h.cfg.Projects[idx] = config.CloneProjectConfig(updated)
	if err := h.persistProjectsRawLocked(h.cfg, func(raw *config.HubConfig) error {
		for i := range raw.Projects {
			if raw.Projects[i].ID == pid {
				cp := config.CloneProjectConfig(raw.Projects[i])
				applyPatch(&cp, true)
				cp.BackupPeers = cp.NormalizedBackupPeers()
				cp.Relay.Mode = cp.Relay.EffectiveMode()
				cp.Relay.RefNamespace = cp.Relay.EffectiveRefNamespace()
				cp.Sync.AutoFastForward = cp.Sync.EffectiveAutoFastForward()
				raw.Projects[i] = cp
				return nil
			}
		}
		raw.Projects = append(raw.Projects, config.CloneProjectConfig(updated))
		return nil
	}); err != nil {
		h.cfg.Projects = prev
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	if updated.Relay.EffectiveMode() == project.RelayModeHubMirror && h.mirrors != nil {
		_, _ = h.mirrors.EnsureMirror(ctx, pid)
	}
	h.invalidateMirrorDigest(pid)
	h.SyncPortableMetaSnapshot()
	h.notifyLocalSyncChange("portable", "")
	h.broadcastProjectPolicyToNodes(ctx, updated, "config", "", nil)
	h.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": pid, "action": "updated"}})
	h.wakeProjectSyncLoop()
	return h.GetProject(ctx, pid)
}
func (h *Hub) RemoveProject(ctx context.Context, id string, deleteMirror bool) error {
	if h.isClosed() {
		return ErrHubClosed
	}
	if h.cfg == nil {
		return errors.New("hub config unavailable")
	}
	pid := strings.TrimSpace(id)
	h.lanesMu.Lock()
	idx := -1
	for i, p := range h.cfg.Projects {
		if p.ID == pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.lanesMu.Unlock()
		return fmt.Errorf("project %q not found: %w", pid, ErrProjectNotFound)
	}
	prevProjs := config.CloneProjects(h.cfg.Projects)
	prevNode := h.cfg.Node
	if h.cfg.Projects = append(h.cfg.Projects[:idx], h.cfg.Projects[idx+1:]...); prevNode != nil {
		nextNode := *prevNode
		nextNode.Workspaces = append([]config.NodeWorkspaceConfig(nil), prevNode.Workspaces...)
		for i := range nextNode.Workspaces {
			if strings.TrimSpace(nextNode.Workspaces[i].ProjectID) == pid {
				nextNode.Workspaces[i].ProjectID = ""
			}
		}
		h.cfg.Node = &nextNode
	}
	if err := h.persistProjectsRawLocked(h.cfg, func(raw *config.HubConfig) error {
		next := make([]project.ProjectConfig, 0, len(raw.Projects))
		for _, p := range raw.Projects {
			if p.ID != pid {
				next = append(next, p)
			}
		}
		if raw.Projects = next; raw.Node != nil {
			for i := range raw.Node.Workspaces {
				if strings.TrimSpace(raw.Node.Workspaces[i].ProjectID) == pid {
					raw.Node.Workspaces[i].ProjectID = ""
				}
			}
		}
		return nil
	}); err != nil {
		h.cfg.Projects = prevProjs
		h.cfg.Node = prevNode
		h.lanesMu.Unlock()
		return fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	if deleteMirror && h.mirrors != nil {
		_ = h.mirrors.DeleteMirror(pid)
	}
	h.invalidateMirrorDigest(pid)
	h.projectsMu.Lock()
	prefix := pid + "\x00"
	for k := range h.projectMounts {
		if strings.HasPrefix(k, prefix) {
			delete(h.projectMounts, k)
		}
	}
	delete(h.projectUpstreamState, pid)
	h.projectsMu.Unlock()
	h.RecordProjectDeletionTombstone(pid)
	h.SyncPortableMetaSnapshot()
	h.notifyLocalSyncChange("portable", "")
	h.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": pid, "action": "deleted"}})
	return nil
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
func parseNodeRPCError(res *node.Result, fallback string) error {
	if res == nil {
		return errors.New(fallback)
	}
	if strings.TrimSpace(res.Output) != "" {
		var structured struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(res.Output), &structured) == nil && structured.Code != "" {
			msg := structured.Error
			msg = cmp.Or(msg, res.Error)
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
func (h *Hub) updateProjectMetadataFromProbe(pid string, probe *project.RepoProbe) error {
	if probe == nil {
		return nil
	}
	h.lanesMu.Lock()
	idx := -1
	for i := range h.cfg.Projects {
		if h.cfg.Projects[i].ID == pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.lanesMu.Unlock()
		return nil
	}
	apply := func(p *project.ProjectConfig) bool {
		changed := false
		if p.RootCommit == "" && probe.RootCommit != "" {
			p.RootCommit, changed = probe.RootCommit, true
		}
		if p.DefaultBranch == "" && probe.DefaultBranch != "" {
			p.DefaultBranch, changed = probe.DefaultBranch, true
		}
		if p.CanonicalOrigin == "" && probe.CanonicalOrigin != "" {
			p.CanonicalOrigin, changed = probe.CanonicalOrigin, true
		}
		if p.Upstream == nil && probe.OriginURL != "" && project.ValidateRemoteURL(probe.OriginURL) == nil {
			p.Upstream, changed = &project.UpstreamConfig{URL: probe.OriginURL}, true
		}
		if changed {
			p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		return changed
	}
	prev := config.CloneProjects(h.cfg.Projects)
	if !apply(&h.cfg.Projects[idx]) {
		h.lanesMu.Unlock()
		return nil
	}
	if err := h.persistProjectsRawLocked(h.cfg, func(raw *config.HubConfig) error {
		for i := range raw.Projects {
			if raw.Projects[i].ID == pid {
				apply(&raw.Projects[i])
				return nil
			}
		}
		return nil
	}); err != nil {
		h.cfg.Projects = prev
		h.lanesMu.Unlock()
		return err
	}
	h.lanesMu.Unlock()
	h.SyncPortableMetaSnapshot()
	h.notifyLocalSyncChange("portable", "")
	return nil
}
func (h *Hub) upsertLocalProjectWorkspace(ws config.NodeWorkspaceConfig) (string, error) {
	if err := config.ValidateNodeWorkspaceConfig(ws); err != nil {
		return "", err
	}
	h.lanesMu.Lock()
	defer h.lanesMu.Unlock()
	prevNode := h.cfg.Node
	var nextNode config.NodeConfig
	if prevNode != nil {
		nextNode = *prevNode
		nextNode.Workspaces = append([]config.NodeWorkspaceConfig(nil), prevNode.Workspaces...)
	}
	apply := func(nc **config.NodeConfig) string {
		if *nc == nil {
			*nc = &config.NodeConfig{}
		}
		list, cleanPath := (*nc).Workspaces, filepath.Clean(ws.Path)
		canonPath, matched := evalCleanPath(cleanPath), -1
		for i := range list {
			if (ws.ID != "" && list[i].ID == ws.ID) || evalCleanPath(list[i].Path) == canonPath {
				matched = i
				break
			}
		}
		wsID, wsName := strings.TrimSpace(ws.ID), strings.TrimSpace(ws.Name)
		if wsName == "" {
			wsName = filepath.Base(cleanPath)
		}
		if matched >= 0 {
			if wsID == "" {
				wsID = list[matched].ID
			}
			if ws.Name == "" && list[matched].Name != "" {
				wsName = list[matched].Name
			}
			ws.ID, ws.Name, ws.Path = wsID, wsName, cleanPath
			list[matched] = ws
			deduped := list[:0]
			for i, item := range list {
				if i != matched && evalCleanPath(item.Path) == canonPath {
					continue
				}
				deduped = append(deduped, item)
			}
			list = deduped
		} else {
			if wsID == "" {
				base := slugifyLocalWorkspaceID(wsName)
				wsID = base
				used := make(map[string]bool, len(list))
				for _, item := range list {
					used[item.ID] = true
				}
				for n := 2; used[wsID]; n++ {
					wsID = fmt.Sprintf("%s-%d", base, n)
				}
			}
			ws.ID = wsID
			ws.Name = wsName
			ws.Path = cleanPath
			list = append(list, ws)
		}
		(*nc).Workspaces = list
		return wsID
	}
	nextNodePtr := &nextNode
	wsID := apply(&nextNodePtr)
	h.cfg.Node = nextNodePtr
	if err := h.persistProjectsRawLocked(h.cfg, func(raw *config.HubConfig) error {
		rawWS := ws
		if rawWS.ID = wsID; raw.Node == nil {
			raw.Node = &config.NodeConfig{}
		}
		cleanPath := filepath.Clean(rawWS.Path)
		canonPath, matched := evalCleanPath(cleanPath), -1
		for i := range raw.Node.Workspaces {
			if raw.Node.Workspaces[i].ID == wsID || evalCleanPath(raw.Node.Workspaces[i].Path) == canonPath {
				matched = i
				break
			}
		}
		if matched >= 0 {
			raw.Node.Workspaces[matched] = rawWS
			deduped := raw.Node.Workspaces[:0]
			for i, item := range raw.Node.Workspaces {
				if i != matched && evalCleanPath(item.Path) == canonPath {
					continue
				}
				deduped = append(deduped, item)
			}
			raw.Node.Workspaces = deduped
		} else {
			raw.Node.Workspaces = append(raw.Node.Workspaces, rawWS)
		}
		return nil
	}); err != nil {
		h.cfg.Node = prevNode
		return "", err
	}
	return wsID, nil
}
func (h *Hub) AttachProject(ctx context.Context, id string, req ProjectAttachRequest) (*ProjectView, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	proj, ok := h.findProjectConfig(id)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	if err := project.ValidateAutoFastForward(req.AutoFastForward); err != nil {
		return nil, err
	}
	alreadyMounted := false
	if h.isLocalNodeTarget(req.NodeID) {
		dir, localWS := strings.TrimSpace(req.Path), h.snapshotLocalWorkspaces()
		var existingWS *config.NodeWorkspaceConfig
		if wsID := strings.TrimSpace(req.WorkspaceID); wsID != "" {
			for _, ws := range localWS {
				if ws.ID == wsID {
					cp := ws
					existingWS, dir = &cp, cmp.Or(dir, ws.Path)
					break
				}
			}
		}
		if dir == "" {
			return nil, errors.New("path or workspaceId is required")
		}
		if hasDotDotPathSegment(dir) {
			return nil, fmt.Errorf("path %q contains invalid path traversal segment", req.Path)
		}
		if dir = expandHomePath(dir); !filepath.IsAbs(dir) && h.cfg != nil && h.cfg.ProjectRoot != "" {
			dir = filepath.Join(h.cfg.ProjectRoot, dir)
		}
		dir = filepath.Clean(dir)
		probe, err := project.ProbeRepo(ctx, dir)
		if err != nil {
			return nil, err
		}
		if !probe.IsGit {
			return nil, &project.Error{Code: project.ErrCodeNotGitRepo, Message: fmt.Sprintf("%q is not a git repository", dir), Err: project.ErrNotGitRepo}
		}
		repoCanon := evalCleanPath(probe.RepoRoot)
		if mainRoot := project.MainWorktreeRoot(probe); mainRoot != "" {
			mainCanon := evalCleanPath(mainRoot)
			for _, ws := range localWS {
				if evalCleanPath(ws.Path) == mainCanon {
					if mainProbe, merr := project.ProbeRepo(ctx, mainRoot); merr == nil && mainProbe != nil && mainProbe.IsGit {
						probe = mainProbe
						repoCanon = evalCleanPath(probe.RepoRoot)
					}
					cp := ws
					existingWS = &cp
					break
				}
			}
		}
		if existingWS == nil {
			for _, ws := range localWS {
				if evalCleanPath(ws.Path) == repoCanon {
					cp := ws
					existingWS = &cp
					break
				}
			}
		}
		if existingWS != nil && strings.TrimSpace(existingWS.ProjectID) != "" && strings.TrimSpace(existingWS.ProjectID) != proj.ID {
			return nil, &project.Error{Code: project.ErrCodeMountConflict, Message: fmt.Sprintf("directory %q is already mounted to project %q (workspace %q)", existingWS.Path, existingWS.ProjectID, existingWS.ID), Err: project.ErrMountConflict}
		}
		if proj.RootCommit != "" {
			if err := project.VerifyLocalRootCommit(ctx, probe.RepoRoot, proj.RootCommit); err != nil {
				return nil, err
			}
		}
		for _, other := range localWS {
			if strings.TrimSpace(other.ProjectID) != proj.ID {
				continue
			}
			if evalCleanPath(other.Path) == repoCanon {
				continue
			}
			if info, serr := os.Stat(other.Path); serr == nil && info.IsDir() {
				return nil, &project.Error{Code: project.ErrCodeNodeAlreadyMounted, Message: fmt.Sprintf("project %q is already mounted on node %q at %q (workspace %q)", proj.ID, h.localProjectNodeID(), other.Path, other.ID), Err: project.ErrNodeAlreadyMounted}
			}
		}
		alreadyMounted = existingWS != nil && strings.TrimSpace(existingWS.ProjectID) == proj.ID
		remoteURL, credEnv, err := h.localRelayURLForProject(ctx, proj)
		if err != nil {
			return nil, err
		}
		if err := project.EnsureSyncRemote(ctx, probe.RepoRoot, project.DefaultRemoteName, remoteURL); err != nil {
			return nil, err
		}
		if err := h.updateProjectMetadataFromProbe(proj.ID, probe); err != nil {
			return nil, fmt.Errorf("update project metadata: %w", err)
		}
		if updated, ok := h.findProjectConfig(proj.ID); ok {
			proj = updated
		}
		wsRoot := probe.RootCommit
		if proj.RootCommit != "" && probe.HasRootCommits() {
			wsRoot = proj.RootCommit
		}
		wsCfg := config.NodeWorkspaceConfig{ID: strings.TrimSpace(req.WorkspaceID), Name: filepath.Base(probe.RepoRoot), Path: probe.RepoRoot, IsGit: true, DefaultBranch: probe.DefaultBranch, ProjectID: proj.ID, SyncEnabled: cloneBoolPtrHub(req.SyncEnabled), AutoFastForward: strings.ToLower(strings.TrimSpace(req.AutoFastForward)), ShadowWIP: cloneBoolPtrHub(req.ShadowWIP), RootCommit: wsRoot, CanonicalOrigin: probe.CanonicalOrigin, UpstreamURL: probe.OriginURL}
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
		if _, err := h.upsertLocalProjectWorkspace(wsCfg); err != nil {
			return nil, fmt.Errorf("save local mount: %w", err)
		}
		localNodeID, shadowWIP := h.localProjectNodeID(), proj.Sync.ShadowWIP
		if wsCfg.ShadowWIP != nil {
			shadowWIP = *wsCfg.ShadowWIP
		}
		pushRes, pushErr := project.PushNodeRefs(ctx, project.PushOptions{Dir: probe.RepoRoot, NodeID: localNodeID, RemoteName: project.DefaultRemoteName, RemoteURL: remoteURL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: credEnv, ShadowWIP: shadowWIP, IncludeUntracked: shadowWIP && proj.Sync.IsShadowWIPUntracked(), ExpectedRoot: proj.RootCommit})
		h.recordMountSync(proj.ID, localNodeID, probe.RepoRoot, probe.CurrentBranch, probe.Dirty, pushErr)
		if pushErr == nil && pushRes != nil && pushRes.Pushed {
			h.recordLocalMountDigest(proj.ID, localNodeID, probe.RepoRoot, pushRes.RefsDigest)
			h.notifyAfterPush(proj, localNodeID, pushRes.PushedRefs)
		}
	} else {
		targetNodeID := strings.TrimSpace(req.NodeID)
		if !h.isRemoteProjectNodeOnline(targetNodeID) {
			return nil, fmt.Errorf("node %q is offline: %w", targetNodeID, ErrNodeOffline)
		}
		if proj.Relay.EffectiveMode() == project.RelayModeHubMirror && h.mirrors != nil {
			if _, err := h.mirrors.EnsureMirror(ctx, proj.ID); err != nil {
				return nil, err
			}
			h.invalidateMirrorDigest(proj.ID)
		}
		rpcArgs := node.ProjectAttachArgs{ProjectID: proj.ID, WorkspaceID: strings.TrimSpace(req.WorkspaceID), Path: strings.TrimSpace(req.Path), RemoteName: project.DefaultRemoteName, RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: proj.Relay.CredEnvVar, ExpectedRoot: proj.RootCommit, SyncEnabled: req.SyncEnabled, AutoFastForward: strings.ToLower(strings.TrimSpace(req.AutoFastForward)), ShadowWIP: req.ShadowWIP}
		res, err := h.callRemoteProjectRPC(ctx, targetNodeID, "project_attach", rpcArgs, 60*time.Second)
		if err != nil {
			return nil, err
		}
		if !res.OK {
			return nil, parseNodeRPCError(res, "remote project_attach failed")
		}
		var attachResp node.ProjectAttachResponse
		if err := json.Unmarshal([]byte(res.Output), &attachResp); err != nil {
			return nil, fmt.Errorf("decode remote project_attach response: %w", err)
		}
		alreadyMounted = attachResp.Deduplicated
		if err := h.updateProjectMetadataFromProbe(proj.ID, attachResp.Probe); err != nil {
			return nil, fmt.Errorf("update project metadata: %w", err)
		}
		if updated, ok := h.findProjectConfig(proj.ID); ok {
			proj = updated
		}
		wsPath, branch, defaultBranch, dirty := strings.TrimSpace(req.Path), "", proj.DefaultBranch, false
		if attachResp.Probe != nil {
			wsPath = cmp.Or(strings.TrimSpace(attachResp.Probe.RepoRoot), wsPath)
			branch = strings.TrimSpace(attachResp.Probe.CurrentBranch)
			defaultBranch = cmp.Or(strings.TrimSpace(attachResp.Probe.DefaultBranch), defaultBranch)
			dirty = attachResp.Probe.Dirty
		}
		h.upsertMeshPeerAttachedWorkspace(targetNodeID, cluster.PeerWorkspace{
			ID:              attachResp.WorkspaceID,
			Name:            filepath.Base(wsPath),
			Path:            wsPath,
			ProjectID:       proj.ID,
			DefaultBranch:   defaultBranch,
			CurrentBranch:   branch,
			Dirty:           dirty,
			SyncEnabled:     cloneBoolPtrHub(req.SyncEnabled),
			AutoFastForward: strings.ToLower(strings.TrimSpace(req.AutoFastForward)),
			ShadowWIP:       cloneBoolPtrHub(req.ShadowWIP),
		})
		shadowWIP := proj.Sync.ShadowWIP
		if req.ShadowWIP != nil {
			shadowWIP = *req.ShadowWIP
		}
		syncRes, syncErr := h.callRemoteProjectRPC(ctx, targetNodeID, "project_sync", node.ProjectSyncArgs{ProjectID: proj.ID, WorkspaceID: attachResp.WorkspaceID, Direction: "push", RemoteName: project.DefaultRemoteName, RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: proj.Relay.CredEnvVar, ShadowWIP: &shadowWIP, ExpectedRoot: proj.RootCommit}, 90*time.Second)
		if syncErr != nil {
			h.recordMountSync(proj.ID, targetNodeID, wsPath, branch, dirty, syncErr)
		} else if syncRes != nil && !syncRes.OK {
			h.recordMountSync(proj.ID, targetNodeID, wsPath, branch, dirty, parseNodeRPCError(syncRes, "initial push failed"))
		} else {
			h.recordMountSync(proj.ID, targetNodeID, wsPath, branch, dirty, nil)
		}
	}
	h.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": proj.ID, "action": "attached"}})
	h.wakeProjectSyncLoop()
	view, err := h.GetProject(ctx, proj.ID)
	if err != nil {
		return nil, err
	}
	if alreadyMounted {
		view.Deduplicated, view.DedupReason = true, "already_mounted"
	}
	return view, nil
}
func (h *Hub) CheckoutProject(ctx context.Context, id string, req ProjectCheckoutRequest) (*ProjectCheckoutResponse, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	proj, ok := h.findProjectConfig(id)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	targetDir := strings.TrimSpace(req.TargetDir)
	if targetDir == "" {
		return nil, &project.Error{Code: project.ErrCodeCheckoutFailed, Message: "targetDir is required"}
	}
	var upstreamURL, upstreamCred string
	if proj.Upstream != nil {
		upstreamURL, upstreamCred = strings.TrimSpace(proj.Upstream.URL), strings.TrimSpace(proj.Upstream.CredEnvVar)
	}
	if h.isLocalNodeTarget(req.NodeID) {
		if hasDotDotPathSegment(targetDir) {
			return nil, &project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q contains invalid path traversal segment", targetDir)}
		}
		expanded := expandHomePath(targetDir)
		if !filepath.IsAbs(expanded) && h.cfg != nil && h.cfg.ProjectRoot != "" {
			expanded = filepath.Join(h.cfg.ProjectRoot, expanded)
		}
		expanded = filepath.Clean(expanded)
		localNodeID := h.localProjectNodeID()
		var res *project.CheckoutResult
		relayURL, relayCred, err := h.localRelayURLForProject(ctx, proj)
		if err != nil {
			meshRes, meshErr := h.tryCheckoutProjectFromMeshPeer(ctx, proj, expanded)
			if meshErr != nil {
				return nil, err
			}
			res = meshRes
		} else {
			res, err = project.CheckoutProject(ctx, project.CheckoutOptions{TargetDir: expanded, UpstreamURL: upstreamURL, UpstreamCredEnv: upstreamCred, AllowUpstream: req.AllowUpstream, RelayURL: relayURL, RemoteName: project.DefaultRemoteName, RefNamespace: proj.Relay.EffectiveRefNamespace(), SelfNodeID: localNodeID, RelayCredEnv: relayCred, FromRef: strings.TrimSpace(req.FromRef), Branch: strings.TrimSpace(req.Branch), ExpectedRoot: proj.RootCommit})
			if err != nil {
				meshRes, meshErr := h.tryCheckoutProjectFromMeshPeer(ctx, proj, expanded)
				if meshErr != nil {
					return nil, err
				}
				res = meshRes
			} else if res != nil && strings.TrimSpace(res.HeadSHA) == "" && strings.TrimSpace(res.RootCommit) == "" && len(h.meshGitSyncCandidates(ctx, proj.ID)) > 0 {
				tmpDir := filepath.Join(filepath.Dir(expanded), "."+filepath.Base(expanded)+".mesh-tmp")
				_ = os.RemoveAll(tmpDir)
				if meshRes, meshErr := h.tryCheckoutProjectFromMeshPeer(ctx, proj, tmpDir); meshErr == nil {
					_ = os.RemoveAll(expanded)
					if rerr := os.Rename(tmpDir, expanded); rerr == nil {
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
		if req.RegisterWorkspace == nil || *req.RegisterWorkspace {
			wsName := strings.TrimSpace(req.WorkspaceName)
			if wsName == "" {
				wsName = filepath.Base(res.TargetDir)
			}
			if wsID, err = h.upsertLocalProjectWorkspace(config.NodeWorkspaceConfig{Name: wsName, Path: res.TargetDir, IsGit: true, DefaultBranch: res.CurrentBranch, ProjectID: proj.ID, RootCommit: res.RootCommit, CanonicalOrigin: project.CanonicalOriginURL(res.OriginURL), UpstreamURL: res.OriginURL}); err != nil {
				return nil, fmt.Errorf("register local workspace: %w", err)
			}
		}
		if res.RootCommit != "" && proj.RootCommit == "" {
			_ = h.updateProjectMetadataFromProbe(proj.ID, &project.RepoProbe{IsGit: true, RootCommit: res.RootCommit, DefaultBranch: res.CurrentBranch})
		}
		h.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": proj.ID, "action": "checked_out"}})
		h.wakeProjectSyncLoop()
		return &ProjectCheckoutResponse{CheckoutResult: *res, WorkspaceID: wsID, NodeID: localNodeID}, nil
	}
	targetNodeID := strings.TrimSpace(req.NodeID)
	if !h.isRemoteProjectNodeOnline(targetNodeID) {
		return nil, fmt.Errorf("node %q is offline: %w", targetNodeID, ErrNodeOffline)
	}
	if proj.Relay.EffectiveMode() == project.RelayModeHubMirror && h.mirrors != nil {
		if _, err := h.mirrors.EnsureMirror(ctx, proj.ID); err != nil {
			return nil, err
		}
		h.invalidateMirrorDigest(proj.ID)
	}
	rpcRes, err := h.callRemoteProjectRPC(ctx, targetNodeID, "project_checkout", node.ProjectCheckoutArgs{ProjectID: proj.ID, TargetDir: targetDir, WorkspaceName: strings.TrimSpace(req.WorkspaceName), UpstreamURL: upstreamURL, UpstreamCredEnv: upstreamCred, AllowUpstream: req.AllowUpstream, RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, RefNamespace: proj.Relay.EffectiveRefNamespace(), RelayCredEnv: proj.Relay.CredEnvVar, FromRef: strings.TrimSpace(req.FromRef), Branch: strings.TrimSpace(req.Branch), ExpectedRoot: proj.RootCommit, RegisterWorkspace: req.RegisterWorkspace}, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	if !rpcRes.OK {
		return nil, parseNodeRPCError(rpcRes, "remote project_checkout failed")
	}
	var out node.ProjectCheckoutResponse
	if err := json.Unmarshal([]byte(rpcRes.Output), &out); err != nil {
		return nil, fmt.Errorf("decode remote project_checkout response: %w", err)
	}
	if out.Checkout == nil {
		return nil, errors.New("empty checkout response from remote node")
	}
	if req.RegisterWorkspace == nil || *req.RegisterWorkspace {
		wsName := cmp.Or(strings.TrimSpace(req.WorkspaceName), filepath.Base(out.Checkout.TargetDir))
		h.upsertMeshPeerAttachedWorkspace(targetNodeID, cluster.PeerWorkspace{
			ID:            out.WorkspaceID,
			Name:          wsName,
			Path:          out.Checkout.TargetDir,
			ProjectID:     proj.ID,
			DefaultBranch: out.Checkout.CurrentBranch,
			CurrentBranch: out.Checkout.CurrentBranch,
		})
	}
	h.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": proj.ID, "action": "checked_out"}})
	return &ProjectCheckoutResponse{CheckoutResult: *out.Checkout, WorkspaceID: out.WorkspaceID, NodeID: targetNodeID}, nil
}
func (h *Hub) SyncProject(ctx context.Context, id string, req ProjectSyncRequest) (*ProjectSyncResponse, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	proj, ok := h.findProjectConfig(id)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	direction := strings.ToLower(strings.TrimSpace(req.Direction))
	if direction = cmp.Or(direction, "both"); direction != "both" && direction != "push" && direction != "fetch" {
		return nil, &project.Error{Code: project.ErrCodeInvalidConfig, Message: fmt.Sprintf("invalid direction %q (expected both, push, or fetch)", req.Direction)}
	}
	if err := project.ValidateAutoFastForward(req.AutoFastForward); err != nil {
		return nil, err
	}
	resp, wantUpstream := &ProjectSyncResponse{ProjectID: proj.ID, Nodes: []ProjectNodeSyncResult{}}, false
	if proj.Relay.EffectiveMode() == project.RelayModeHubMirror && proj.Upstream != nil && strings.TrimSpace(proj.Upstream.URL) != "" {
		if req.FetchUpstream != nil {
			wantUpstream = *req.FetchUpstream
		} else {
			wantUpstream = proj.Upstream.ShouldMirrorFetch()
		}
	}
	if wantUpstream && h.mirrors != nil {
		upRes, upErr := h.mirrors.FetchUpstream(ctx, proj.ID, proj.Upstream.URL, proj.Upstream.CredEnvVar)
		if upErr != nil {
			return nil, upErr
		}
		resp.Upstream = upRes
		h.recordProjectUpstreamSuccess(proj.ID, proj.Upstream, time.Now())
		if upRes != nil && (upRes.RootCommit != "" || upRes.DefaultBranch != "") {
			_ = h.updateProjectMetadataFromProbe(proj.ID, &project.RepoProbe{IsGit: true, RootCommit: upRes.RootCommit, DefaultBranch: upRes.DefaultBranch})
			if updated, ok := h.findProjectConfig(proj.ID); ok {
				proj = updated
			}
		}
		if upRes != nil && upRes.Changed {
			h.invalidateMirrorDigest(proj.ID)
			h.broadcastProjectPolicyToNodes(ctx, proj, "upstream", "", nil)
			h.broadcast(Event{Type: "project_synced", Payload: map[string]any{"projectId": proj.ID, "source": "upstream", "updatedAt": upRes.UpdatedAt}})
		}
	}
	localNodeID, filterNodes, wantLocalExplicit := h.localProjectNodeID(), make(map[string]bool, len(req.NodeIDs)), false
	for _, raw := range req.NodeIDs {
		nid := strings.TrimSpace(raw)
		if nid == "" {
			continue
		}
		if h.isLocalNodeTarget(nid) {
			wantLocalExplicit, filterNodes[localNodeID] = true, true
		} else {
			filterNodes[nid] = true
		}
	}
	hasFilter := len(filterNodes) > 0
	type syncTarget struct {
		isLocal                    bool
		nodeID, wsID, path, autoFF string
		shadowWIP                  bool
	}
	var targets []syncTarget
	matchedFilter := make(map[string]bool)
	for _, ws := range h.snapshotLocalWorkspaces() {
		if strings.TrimSpace(ws.ProjectID) != proj.ID {
			continue
		}
		if hasFilter && !wantLocalExplicit {
			continue
		}
		if !hasFilter && !ws.IsSyncEnabled() {
			continue
		}
		autoFF := strings.ToLower(strings.TrimSpace(req.AutoFastForward))
		if autoFF == "" {
			autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
		}
		if autoFF == "" {
			autoFF = proj.Sync.EffectiveAutoFastForward()
		}
		sw := proj.Sync.ShadowWIP
		if ws.ShadowWIP != nil {
			sw = *ws.ShadowWIP
		}
		targets, matchedFilter[localNodeID] = append(targets, syncTarget{isLocal: true, nodeID: localNodeID, wsID: ws.ID, path: ws.Path, autoFF: autoFF, shadowWIP: sw}), true
	}
	seenRemoteNodes := make(map[string]bool)
	matchFilterKey := func(id, name string) (string, bool) {
		if !hasFilter {
			return id, true
		}
		if filterNodes[id] {
			return id, true
		}
		for fid := range filterNodes {
			if strings.EqualFold(fid, id) || (name != "" && strings.EqualFold(fid, name)) {
				return fid, true
			}
		}
		return "", false
	}
	if h.nodes != nil {
		for _, n := range h.nodes.List() {
			seenRemoteNodes[strings.ToLower(strings.TrimSpace(n.ID))] = true
			for _, ws := range n.Workspaces {
				if strings.TrimSpace(ws.ProjectID) != proj.ID {
					continue
				}
				fKey, matched := matchFilterKey(n.ID, n.Name)
				if !matched {
					continue
				}
				online := n.Connected || h.isRemoteProjectNodeOnline(n.ID)
				if !hasFilter && (!online || !ws.IsSyncEnabled()) {
					continue
				}
				if matchedFilter[fKey] = true; !online {
					resp.Nodes = append(resp.Nodes, ProjectNodeSyncResult{NodeID: n.ID, OK: false, Error: ErrNodeOffline.Error()})
					continue
				}
				autoFF := strings.ToLower(strings.TrimSpace(req.AutoFastForward))
				if autoFF == "" {
					autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
				}
				if autoFF == "" {
					autoFF = proj.Sync.EffectiveAutoFastForward()
				}
				sw := proj.Sync.ShadowWIP
				if ws.ShadowWIP != nil {
					sw = *ws.ShadowWIP
				}
				targets = append(targets, syncTarget{isLocal: false, nodeID: n.ID, wsID: ws.ID, path: ws.Path, autoFF: autoFF, shadowWIP: sw})
			}
		}
	}
	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		if seenRemoteNodes[strings.ToLower(strings.TrimSpace(peer.PeerID))] {
			continue
		}
		seenRemoteNodes[strings.ToLower(strings.TrimSpace(peer.PeerID))] = true
		for _, ws := range peer.Workspaces {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			fKey, matched := matchFilterKey(peer.PeerID, peer.PeerName)
			if !matched {
				continue
			}
			online := peer.Online || h.isRemoteProjectNodeOnline(peer.PeerID)
			syncEnabled := ws.SyncEnabled == nil || *ws.SyncEnabled
			if !hasFilter && (!online || !syncEnabled) {
				continue
			}
			if matchedFilter[fKey] = true; !online {
				resp.Nodes = append(resp.Nodes, ProjectNodeSyncResult{NodeID: peer.PeerID, OK: false, Error: ErrNodeOffline.Error()})
				continue
			}
			autoFF := strings.ToLower(strings.TrimSpace(req.AutoFastForward))
			if autoFF == "" {
				autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
			}
			if autoFF == "" {
				autoFF = proj.Sync.EffectiveAutoFastForward()
			}
			sw := proj.Sync.ShadowWIP
			if ws.ShadowWIP != nil {
				sw = *ws.ShadowWIP
			}
			targets = append(targets, syncTarget{isLocal: false, nodeID: peer.PeerID, wsID: ws.ID, path: ws.Path, autoFF: autoFF, shadowWIP: sw})
		}
	}
	if hasFilter {
		for nid := range filterNodes {
			if !matchedFilter[nid] {
				resp.Nodes = append(resp.Nodes, ProjectNodeSyncResult{NodeID: nid, OK: false, Error: fmt.Sprintf("project %q is not mounted on node %q", proj.ID, nid)})
			}
		}
	}
	resultByIdx := make([]ProjectNodeSyncResult, len(targets))
	for i, t := range targets {
		resultByIdx[i] = ProjectNodeSyncResult{NodeID: t.nodeID, OK: true}
	}
	var localRelayURL, localCredEnv string
	if proj.Relay.EffectiveMode() == project.RelayModeHubMirror || len(targets) > 0 {
		for _, t := range targets {
			if t.isLocal {
				var err error
				if localRelayURL, localCredEnv, err = h.localRelayURLForProject(ctx, proj); err != nil {
					return nil, err
				}
				break
			}
		}
	}
	if direction == "push" || direction == "both" {
		for i, t := range targets {
			if t.isLocal {
				if pushRes, perr := project.PushNodeRefs(ctx, project.PushOptions{Dir: t.path, NodeID: t.nodeID, RemoteName: project.DefaultRemoteName, RemoteURL: localRelayURL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: localCredEnv, ShadowWIP: t.shadowWIP, IncludeUntracked: t.shadowWIP && proj.Sync.IsShadowWIPUntracked(), ExpectedRoot: proj.RootCommit}); perr != nil {
					resultByIdx[i].OK, resultByIdx[i].Error = false, perr.Error()
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, perr)
				} else {
					resultByIdx[i].Push = pushRes
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, nil)
					if pushRes != nil && pushRes.RefsDigest != "" && !pushRes.Deferred {
						h.recordLocalMountDigest(proj.ID, t.nodeID, t.path, pushRes.RefsDigest)
					}
					if pushRes != nil && pushRes.Pushed {
						h.notifyAfterPush(proj, t.nodeID, pushRes.PushedRefs)
					}
				}
			} else {
				sw, swUntracked := t.shadowWIP, proj.Sync.IsShadowWIPUntracked()
				if rpcRes, err := h.callRemoteProjectRPC(ctx, t.nodeID, "project_sync", node.ProjectSyncArgs{ProjectID: proj.ID, WorkspaceID: t.wsID, Direction: "push", RemoteName: project.DefaultRemoteName, RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: proj.Relay.CredEnvVar, ShadowWIP: &sw, ShadowWIPUntracked: &swUntracked, ExpectedRoot: proj.RootCommit}, 90*time.Second); err != nil {
					resultByIdx[i].OK, resultByIdx[i].Error = false, err.Error()
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, err)
				} else if !rpcRes.OK {
					rerr := parseNodeRPCError(rpcRes, "remote push failed")
					resultByIdx[i].OK, resultByIdx[i].Error = false, rerr.Error()
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, rerr)
				} else {
					var sr node.ProjectSyncResponse
					if json.Unmarshal([]byte(rpcRes.Output), &sr) == nil {
						resultByIdx[i].Push = sr.Push
					}
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, nil)
				}
			}
		}
	}
	if direction == "fetch" || direction == "both" {
		for i, t := range targets {
			if t.isLocal {
				if fetchRes, ferr := project.FetchNodeRefs(ctx, project.FetchOptions{Dir: t.path, SelfNodeID: t.nodeID, RemoteName: project.DefaultRemoteName, RemoteURL: localRelayURL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: localCredEnv, AutoFastForward: t.autoFF}); ferr != nil {
					if resultByIdx[i].OK = false; resultByIdx[i].Error != "" {
						resultByIdx[i].Error += "; " + ferr.Error()
					} else {
						resultByIdx[i].Error = ferr.Error()
					}
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, ferr)
				} else {
					if resultByIdx[i].Fetch = fetchRes; resultByIdx[i].OK {
						h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, nil)
					}
				}
			} else {
				if rpcRes, err := h.callRemoteProjectRPC(ctx, t.nodeID, "project_sync", node.ProjectSyncArgs{ProjectID: proj.ID, WorkspaceID: t.wsID, Direction: "fetch", RemoteName: project.DefaultRemoteName, RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: proj.Relay.CredEnvVar, AutoFastForward: t.autoFF, ExpectedRoot: proj.RootCommit}, 90*time.Second); err != nil {
					if resultByIdx[i].OK = false; resultByIdx[i].Error != "" {
						resultByIdx[i].Error += "; " + err.Error()
					} else {
						resultByIdx[i].Error = err.Error()
					}
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, err)
				} else if !rpcRes.OK {
					rerr := parseNodeRPCError(rpcRes, "remote fetch failed")
					if resultByIdx[i].OK = false; resultByIdx[i].Error != "" {
						resultByIdx[i].Error += "; " + rerr.Error()
					} else {
						resultByIdx[i].Error = rerr.Error()
					}
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, rerr)
				} else {
					var sr node.ProjectSyncResponse
					if json.Unmarshal([]byte(rpcRes.Output), &sr) == nil {
						resultByIdx[i].Fetch = sr.Fetch
					}
					if resultByIdx[i].OK {
						h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, nil)
					}
				}
			}
		}
	}
	resp.Nodes = append(resp.Nodes, resultByIdx...)
	h.broadcast(Event{Type: "project_synced", Payload: map[string]any{"projectId": proj.ID, "source": "sync", "updatedAt": time.Now().UTC().Format(time.RFC3339)}})
	h.checkProjectDivergenceAsync(proj)
	return resp, nil
}
func (h *Hub) GetProjectStatus(ctx context.Context, id string) (*project.MirrorStatus, error) {
	proj, ok := h.findProjectConfig(id)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	return h.inspectProjectMirror(ctx, proj)
}
func (h *Hub) GetProjectLog(ctx context.Context, id, ref string, limit int) ([]project.CommitInfo, string, error) {
	proj, ok := h.findProjectConfig(id)
	if !ok {
		return nil, "", fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	if h.mirrors == nil {
		return nil, "", errors.New("mirror manager unavailable")
	}
	targetRef := strings.TrimSpace(ref)
	if targetRef == "" {
		st, err := h.inspectProjectMirror(ctx, proj)
		if err != nil {
			return nil, "", err
		}
		if targetRef = pickDefaultMirrorRef(st); targetRef == "" {
			return []project.CommitInfo{}, "", nil
		}
	}
	commits, err := h.mirrors.LogRef(ctx, proj.ID, targetRef, limit)
	if err != nil {
		return nil, targetRef, err
	}
	return commits, targetRef, nil
}
func pickDefaultMirrorRef(st *project.MirrorStatus) string {
	if st == nil || !st.Exists {
		return ""
	}
	if st.Upstream != nil && len(st.Upstream.Branches) > 0 {
		for _, b := range st.Upstream.Branches {
			if st.Upstream.DefaultBranch != "" && b.Name == st.Upstream.DefaultBranch {
				return b.FullRef
			}
		}
		return st.Upstream.Branches[0].FullRef
	}
	for _, n := range st.Nodes {
		for _, b := range n.Branches {
			if b.Name == st.DefaultBranch || b.Name == "main" || b.Name == "master" {
				return b.FullRef
			}
		}
	}
	for _, n := range st.Nodes {
		if len(n.Branches) > 0 {
			return n.Branches[0].FullRef
		}
	}
	return ""
}
func (h *Hub) GetProjectDiff(ctx context.Context, id, fromRef, toRef string, maxBytes int) (*project.DiffResult, error) {
	proj, ok := h.findProjectConfig(id)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	if h.mirrors == nil {
		return nil, errors.New("mirror manager unavailable")
	}
	return h.mirrors.DiffRefs(ctx, proj.ID, fromRef, toRef, maxBytes)
}
func (h *Hub) OnMirrorPush(projectID, sourceNodeID string, updatedRefs []project.RefUpdate) {
	if h == nil || h.isClosed() {
		return
	}
	h.invalidateMirrorDigest(projectID)
	refNames := make([]string, 0, len(updatedRefs))
	for _, u := range updatedRefs {
		if u.Ref != "" {
			refNames = append(refNames, u.Ref)
		}
	}
	proj, ok := h.findProjectConfig(projectID)
	if !ok {
		proj = project.ProjectConfig{ID: projectID, Relay: project.RelayConfig{Mode: project.RelayModeHubMirror, RefNamespace: project.DefaultRefNamespace}}
	}
	if sourceNodeID != "" {
		h.recordMountSync(projectID, sourceNodeID, "", "", false, nil)
	}
	h.notifyAfterPush(proj, sourceNodeID, refNames)
}
func (h *Hub) handleProjectSyncPushed(nodeID string, payload node.ProjectSyncPushedPayload) {
	if h == nil || h.isClosed() {
		return
	}
	pid := strings.TrimSpace(payload.ProjectID)
	if pid == "" {
		return
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return
	}
	if payload.RootCommit != "" && proj.RootCommit == "" {
		_ = h.updateProjectMetadataFromProbe(pid, &project.RepoProbe{IsGit: true, RootCommit: payload.RootCommit})
	}
	h.recordMountSync(pid, nodeID, "", "", false, nil)
	h.notifyAfterPush(proj, nodeID, payload.PushedRefs)
}
func (h *Hub) notifyAfterPush(proj project.ProjectConfig, sourceNodeID string, updatedRefs []string) {
	h.invalidateMirrorDigest(proj.ID)
	h.broadcastProjectPolicyToNodes(context.Background(), proj, "node", sourceNodeID, updatedRefs)
	localID := h.localProjectNodeID()
	if sourceNodeID != localID {
		h.queueLocalProjectFetch(proj.ID)
	} else if sourceNodeID != "" && proj.Relay.EffectiveMode() == project.RelayModeHubMirror {
		h.schedulePeerMirrorPush(proj.ID, proj.Relay.EffectiveRefNamespace(), sourceNodeID)
	}
	h.broadcast(Event{Type: "project_synced", Payload: map[string]any{"projectId": proj.ID, "source": "node", "nodeId": sourceNodeID, "updatedRefs": updatedRefs, "updatedAt": time.Now().UTC().Format(time.RFC3339)}})
	h.checkProjectDivergenceAsync(proj)
}
func (h *Hub) schedulePeerMirrorPush(projectID, refNS, sourceNodeID string) {
	if h == nil || h.isClosed() || strings.TrimSpace(projectID) == "" || strings.TrimSpace(sourceNodeID) == "" {
		return
	}
	h.projectsMu.Lock()
	fn := h.peerMirrorPushFn
	if fn == nil {
		h.projectsMu.Unlock()
		return
	}
	if h.projectPeerPushInFlight == nil {
		h.projectPeerPushInFlight = make(map[string]bool)
	}
	if h.projectPeerPushPending == nil {
		h.projectPeerPushPending = make(map[string]peerMirrorPushReq)
	}
	if h.projectPeerPushInFlight[projectID] {
		h.projectPeerPushPending[projectID] = peerMirrorPushReq{refNS: refNS, sourceNodeID: sourceNodeID}
		h.projectsMu.Unlock()
		return
	}
	h.projectPeerPushInFlight[projectID] = true
	h.projectsMu.Unlock()
	if !h.GoBackground(func() {
		curRefNS, curSourceNodeID := refNS, sourceNodeID
		for {
			baseCtx := h.bgCtx
			if baseCtx == nil {
				baseCtx = context.Background()
			}
			pctx, cancel := context.WithTimeout(baseCtx, 45*time.Second)
			fn(pctx, projectID, curRefNS, curSourceNodeID)
			cancel()
			h.projectsMu.Lock()
			next, hasPending := h.projectPeerPushPending[projectID]
			if !hasPending || h.isClosed() {
				delete(h.projectPeerPushInFlight, projectID)
				delete(h.projectPeerPushPending, projectID)
				h.projectsMu.Unlock()
				return
			}
			delete(h.projectPeerPushPending, projectID)
			curRefNS, curSourceNodeID = next.refNS, next.sourceNodeID
			h.projectsMu.Unlock()
		}
	}) {
		h.projectsMu.Lock()
		delete(h.projectPeerPushInFlight, projectID)
		delete(h.projectPeerPushPending, projectID)
		h.projectsMu.Unlock()
	}
}
func (h *Hub) buildNotifyPayload(proj project.ProjectConfig, source, sourceNodeID string, updatedRefs []string) node.ProjectSyncNotifyPayload {
	sw, swUntracked := proj.Sync.ShadowWIP, proj.Sync.IsShadowWIPUntracked()
	return node.ProjectSyncNotifyPayload{ProjectID: proj.ID, SourceNodeID: sourceNodeID, Source: source, RefNamespace: proj.Relay.EffectiveRefNamespace(), RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, CredEnvVar: proj.Relay.CredEnvVar, AutoPush: cloneBoolPtrHub(proj.Sync.AutoPush), AutoFetch: cloneBoolPtrHub(proj.Sync.AutoFetch), IntervalSec: proj.Sync.EffectiveIntervalSec(), ShadowWIP: &sw, ShadowWIPUntracked: &swUntracked, AutoFastForward: proj.Sync.EffectiveAutoFastForward(), ExpectedRoot: proj.RootCommit, UpdatedRefs: append([]string(nil), updatedRefs...), Timestamp: time.Now().Unix()}
}
func (h *Hub) broadcastProjectPolicyToNodes(ctx context.Context, proj project.ProjectConfig, source, excludeNodeID string, updatedRefs []string) {
	if h.nodes == nil {
		return
	}
	payload := h.buildNotifyPayload(proj, source, excludeNodeID, updatedRefs)
	h.nodes.BroadcastProjectSyncNotify(ctx, payload, excludeNodeID)
}
func (h *Hub) onNodeReconnectedProjects(nodeID string, info node.NodeInfo) {
	if h == nil || h.nodes == nil || h.isClosed() {
		return
	}
	boundProjects := make(map[string]bool)
	for _, ws := range info.Workspaces {
		if pid := strings.TrimSpace(ws.ProjectID); pid != "" && ws.IsSyncEnabled() {
			boundProjects[pid] = true
		}
	}
	if len(boundProjects) == 0 {
		return
	}
	for _, proj := range h.snapshotProjectConfigs() {
		if !boundProjects[proj.ID] {
			continue
		}
		payload := h.buildNotifyPayload(proj, "reconnect", "", nil)
		_ = h.nodes.SendProjectSyncNotify(context.Background(), nodeID, payload)
	}
}
func (h *Hub) recordLocalMountDigest(projectID, nodeID, wsPath, digest string) {
	key := h.mountRuntimeKey(projectID, nodeID, wsPath)
	h.projectsMu.Lock()
	if h.projectMounts == nil {
		h.projectMounts = make(map[string]*projectMountRuntime)
	}
	st, ok := h.projectMounts[key]
	if !ok {
		st = &projectMountRuntime{}
		h.projectMounts[key] = st
	}
	st.lastDigest, st.pendingDigest = digest, ""
	h.projectsMu.Unlock()
}
func (h *Hub) queueLocalProjectFetch(projectID string) {
	localID, workspaces, queued := h.localProjectNodeID(), h.snapshotLocalWorkspaces(), false
	h.projectsMu.Lock()
	if h.projectMounts == nil {
		h.projectMounts = make(map[string]*projectMountRuntime)
	}
	for _, ws := range workspaces {
		if strings.TrimSpace(ws.ProjectID) != projectID || !ws.IsSyncEnabled() {
			continue
		}
		key := h.mountRuntimeKey(projectID, localID, ws.Path)
		st, ok := h.projectMounts[key]
		if !ok {
			st = &projectMountRuntime{}
			h.projectMounts[key] = st
		}
		st.fetchQueued, queued = true, true
	}
	h.projectsMu.Unlock()
	if queued {
		h.wakeProjectSyncLoop()
	}
}
func (h *Hub) startProjectSyncLoops() { h.GoBackground(func() { h.runProjectSyncLoop(h.bgCtx) }) }
func (h *Hub) runProjectSyncLoop(ctx context.Context) {
	for {
		h.projectsMu.Lock()
		poll := h.projectPollInterval
		h.projectsMu.Unlock()
		if poll <= 0 {
			poll = defaultHubProjectPollInterval
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			h.projectSyncTick(ctx)
		case <-h.projectSyncWake:
			timer.Stop()
			h.projectSyncTick(ctx)
		}
	}
}
func (h *Hub) projectSyncTick(ctx context.Context) {
	if ctx.Err() != nil || h.isClosed() {
		return
	}
	projects := h.snapshotProjectConfigs()
	if len(projects) == 0 {
		return
	}
	projByID := make(map[string]project.ProjectConfig, len(projects))
	for _, p := range projects {
		projByID[p.ID] = p
	}
	h.projectsMu.Lock()
	debounce, standbyInterval, standbyFn, lastStandby := h.projectDebounce, h.projectStandbyInterval, h.standbyMirrorSyncFn, h.projectStandbyLastSync
	h.projectsMu.Unlock()
	if debounce <= 0 {
		debounce = defaultHubProjectDebounce
	}
	if standbyInterval <= 0 {
		standbyInterval = defaultHubProjectStandbyInterval
	}
	now, localNodeID := time.Now(), h.localProjectNodeID()
	for _, ws := range h.snapshotLocalWorkspaces() {
		if ctx.Err() != nil {
			return
		}
		if !ws.IsSyncEnabled() || strings.TrimSpace(ws.Path) == "" {
			continue
		}
		proj, ok := projByID[strings.TrimSpace(ws.ProjectID)]
		if !ok {
			continue
		}
		remoteURL, credEnv, err := h.localRelayURLForProject(ctx, proj)
		if err != nil {
			continue
		}
		refNS, autoFF := proj.Relay.EffectiveRefNamespace(), strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
		if autoFF == "" {
			autoFF = proj.Sync.EffectiveAutoFastForward()
		}
		shadowWIP := proj.Sync.ShadowWIP
		if ws.ShadowWIP != nil {
			shadowWIP = *ws.ShadowWIP
		}
		reconcileInterval, key := time.Duration(proj.Sync.EffectiveIntervalSec())*time.Second, h.mountRuntimeKey(proj.ID, localNodeID, ws.Path)
		h.projectsMu.Lock()
		if h.projectMounts == nil {
			h.projectMounts = make(map[string]*projectMountRuntime)
		}
		st, exists := h.projectMounts[key]
		if !exists {
			st = &projectMountRuntime{lastReconcile: now}
			h.projectMounts[key] = st
		}
		needFetch, lastDigest, pendingDigest, pendingSince, dueReconcile := st.fetchQueued, st.lastDigest, st.pendingDigest, st.pendingSince, !st.lastReconcile.IsZero() && now.Sub(st.lastReconcile) >= reconcileInterval
		h.projectsMu.Unlock()
		if (needFetch || dueReconcile) && proj.Sync.IsAutoFetch() {
			if busy, _ := project.IsRepoBusy(ws.Path); !busy {
				fctx, fcancel := context.WithTimeout(ctx, 45*time.Second)
				fres, ferr := project.FetchNodeRefs(fctx, project.FetchOptions{Dir: ws.Path, SelfNodeID: localNodeID, RemoteName: project.DefaultRemoteName, RemoteURL: remoteURL, RefNamespace: refNS, CredEnvVar: credEnv, AutoFastForward: autoFF})
				fcancel()
				if ferr != nil {
					h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, ferr)
					h.projectsMu.Lock()
					st.fetchQueued = false
					if dueReconcile {
						st.lastReconcile = now
					}
					h.projectsMu.Unlock()
				} else if fres == nil || !fres.Deferred {
					h.projectsMu.Lock()
					st.fetchQueued = false
					st.lastError = ""
					if dueReconcile {
						st.lastReconcile = now
					}
					h.projectsMu.Unlock()
				}
			}
		} else if dueReconcile {
			h.projectsMu.Lock()
			st.lastReconcile = now
			h.projectsMu.Unlock()
		}
		if !proj.Sync.IsAutoPush() {
			continue
		}
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		digest, derr := project.ComputeRefsDigest(dctx, ws.Path)
		dcancel()
		if derr != nil {
			h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, derr)
			continue
		}
		if digest == "" {
			continue
		}
		shouldPush := false
		if digest != lastDigest {
			if pendingDigest != digest {
				h.projectsMu.Lock()
				st.pendingDigest, st.pendingSince = digest, now
				h.projectsMu.Unlock()
			} else if now.Sub(pendingSince) >= debounce {
				shouldPush = true
			}
		} else if dueReconcile && shadowWIP {
			shouldPush = true
		}
		if !shouldPush {
			continue
		}
		if busy, _ := project.IsRepoBusy(ws.Path); busy {
			continue
		}
		pctx, pcancel := context.WithTimeout(ctx, 60*time.Second)
		pres, perr := project.PushNodeRefs(pctx, project.PushOptions{Dir: ws.Path, NodeID: localNodeID, RemoteName: project.DefaultRemoteName, RemoteURL: remoteURL, RefNamespace: refNS, CredEnvVar: credEnv, ShadowWIP: shadowWIP, IncludeUntracked: shadowWIP && proj.Sync.IsShadowWIPUntracked(), ExpectedRoot: proj.RootCommit})
		pcancel()
		if perr != nil {
			h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, perr)
			continue
		}
		if pres == nil || pres.Deferred {
			continue
		}
		h.projectsMu.Lock()
		if pres.RefsDigest != "" {
			st.lastDigest = pres.RefsDigest
		}
		st.pendingDigest, st.lastReconcile = "", now
		h.projectsMu.Unlock()
		h.recordMountSync(proj.ID, localNodeID, ws.Path, "", false, nil)
		if pres.Pushed {
			h.notifyAfterPush(proj, localNodeID, pres.PushedRefs)
		}
	}
	if h.mirrors != nil {
		for _, proj := range projects {
			if ctx.Err() != nil {
				return
			}
			if proj.Relay.EffectiveMode() != project.RelayModeHubMirror || !proj.Upstream.ShouldMirrorFetch() {
				continue
			}
			if config.ContainsEnvRef(proj.Upstream.URL) {
				continue
			}
			interval := time.Duration(proj.Upstream.EffectiveIntervalSec()) * time.Second
			fp := projectUpstreamFingerprint(proj.Upstream)
			h.projectsMu.Lock()
			if h.projectUpstreamState == nil {
				h.projectUpstreamState = make(map[string]*projectUpstreamSyncState)
			}
			ust, seen := h.projectUpstreamState[proj.ID]
			if !seen {
				h.projectUpstreamState[proj.ID] = &projectUpstreamSyncState{lastFetch: now, fingerprint: fp}
				h.projectsMu.Unlock()
				continue
			}
			if ust.fingerprint != fp {
				ust.fingerprint, ust.consecFailures, ust.nextRetryAt, ust.lastErr, ust.lastLogAt, ust.suppressedLogs = fp, 0, time.Time{}, "", time.Time{}, 0
			}
			var due bool
			if ust.consecFailures > 0 {
				due = !now.Before(ust.nextRetryAt)
			} else {
				due = now.Sub(ust.lastFetch) >= interval
			}
			if due {
				ust.lastFetch = now
			}
			h.projectsMu.Unlock()
			if !due {
				continue
			}
			uctx, ucancel := context.WithTimeout(ctx, 60*time.Second)
			upRes, upErr := h.mirrors.FetchUpstream(uctx, proj.ID, proj.Upstream.URL, proj.Upstream.CredEnvVar)
			ucancel()
			if upErr != nil {
				h.recordProjectUpstreamFailure(proj.ID, fp, interval, now, upErr)
				continue
			}
			if recoveredFrom := h.recordProjectUpstreamSuccess(proj.ID, proj.Upstream, now); recoveredFrom > 0 {
				log.Printf("[projects] periodic upstream fetch recovered for %q after %d failure(s)", proj.ID, recoveredFrom)
			}
			if upRes != nil && upRes.Changed {
				h.invalidateMirrorDigest(proj.ID)
				if upRes.RootCommit != "" || upRes.DefaultBranch != "" {
					_ = h.updateProjectMetadataFromProbe(proj.ID, &project.RepoProbe{IsGit: true, RootCommit: upRes.RootCommit, DefaultBranch: upRes.DefaultBranch})
				}
				h.broadcastProjectPolicyToNodes(ctx, proj, "upstream", "", nil)
				h.queueLocalProjectFetch(proj.ID)
				h.broadcast(Event{Type: "project_synced", Payload: map[string]any{"projectId": proj.ID, "source": "upstream", "updatedAt": upRes.UpdatedAt}})
				h.checkProjectDivergenceAsync(proj)
			}
		}
	}
	if standbyFn != nil {
		due := false
		if lastStandby.IsZero() {
			h.projectsMu.Lock()
			h.projectStandbyLastSync = now
			h.projectsMu.Unlock()
		} else if now.Sub(lastStandby) >= standbyInterval {
			h.projectsMu.Lock()
			h.projectStandbyLastSync = now
			h.projectsMu.Unlock()
			due = true
		}
		if due {
			sctx, scancel := context.WithTimeout(ctx, 60*time.Second)
			standbyFn(sctx)
			scancel()
		}
	}
}

var peerMirrorDigestClient = &http.Client{}

const (
	defaultMirrorDigestCacheTTL    = 2 * time.Minute
	maxMirrorDigestParallelWorkers = 8
	maxPeerDigestETagCacheEntries  = 64
)

type cachedMirrorDigest struct {
	refNamespace string
	digest       string
	ok           bool
	computedAt   time.Time
}

type mirrorDigestTarget struct {
	id string
	ns string
}

type mirrorDigestFlight struct {
	done   chan struct{}
	result map[string]string
}

type mirrorDigestCache struct {
	owner weak.Pointer[Hub]

	mu                  sync.RWMutex
	ttl                 time.Duration
	gen                 uint64
	snapshot            map[string]string
	snapshotTargetsHash uint64
	snapshotAt          time.Time
	snapshotValid       bool
	perProject          map[string]cachedMirrorDigest
	projectGen          map[string]uint64

	sfMu     sync.Mutex
	sfFlight *mirrorDigestFlight
}

var hubMirrorDigestCaches sync.Map // map[uintptr]*mirrorDigestCache

func (h *Hub) mirrorDigestCache() *mirrorDigestCache {
	if h == nil {
		return nil
	}
	key := uintptr(unsafe.Pointer(h))
	if v, ok := hubMirrorDigestCaches.Load(key); ok {
		if c := v.(*mirrorDigestCache); c.owner.Value() == h {
			return c
		}
	}
	c := &mirrorDigestCache{
		owner:      weak.Make(h),
		ttl:        defaultMirrorDigestCacheTTL,
		perProject: make(map[string]cachedMirrorDigest),
		projectGen: make(map[string]uint64),
	}
	for {
		actual, loaded := hubMirrorDigestCaches.LoadOrStore(key, c)
		if !loaded {
			runtime.AddCleanup(h, func(k uintptr) {
				if v, ok := hubMirrorDigestCaches.Load(k); ok {
					if existing := v.(*mirrorDigestCache); existing.owner.Value() == nil {
						hubMirrorDigestCaches.CompareAndDelete(k, existing)
					}
				}
			}, key)
			return c
		}
		if existing := actual.(*mirrorDigestCache); existing.owner.Value() == h {
			return existing
		}
		hubMirrorDigestCaches.CompareAndDelete(key, actual)
	}
}

// InvalidateMirrorDigest invalidates cached mirror digest entries for projectID
// (or all projects when projectID is empty) so the next read recomputes fresh refs.
func (h *Hub) InvalidateMirrorDigest(projectID string) {
	h.invalidateMirrorDigest(projectID)
}

func (h *Hub) invalidateMirrorDigest(projectID string) {
	c := h.mirrorDigestCache()
	if c == nil {
		return
	}
	pid := strings.TrimSpace(projectID)
	c.mu.Lock()
	c.gen++
	c.snapshotValid = false
	c.snapshot = nil
	if pid == "" {
		clear(c.perProject)
		for k := range c.projectGen {
			c.projectGen[k]++
		}
	} else {
		c.projectGen[pid]++
		delete(c.perProject, pid)
	}
	c.mu.Unlock()
}

func (h *Hub) setMirrorDigestCacheTTLForTest(ttl time.Duration) {
	if c := h.mirrorDigestCache(); c != nil {
		c.mu.Lock()
		c.ttl = ttl
		c.mu.Unlock()
	}
}

func hashMirrorDigestTarget(hw *uint64, id, ns string) {
	// Inline FNV-1a 64-bit to avoid heap allocation.
	const prime64 = 1099511628211
	v := *hw
	for i := 0; i < len(id); i++ {
		v ^= uint64(id[i])
		v *= prime64
	}
	v ^= 0
	v *= prime64
	for i := 0; i < len(ns); i++ {
		v ^= uint64(ns[i])
		v *= prime64
	}
	v ^= 0xff
	v *= prime64
	*hw = v
}

func (h *Hub) mirrorDigestTargetsHash() (uint64, bool) {
	if h == nil || h.cfg == nil {
		return 0, false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	const offset64 = 14695981039346656037
	var hash uint64 = offset64
	hasAny := false
	for i := range h.cfg.Projects {
		p := &h.cfg.Projects[i]
		if p.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		hasAny = true
		hashMirrorDigestTarget(&hash, p.ID, p.Relay.EffectiveRefNamespace())
	}
	return hash, hasAny
}

func (h *Hub) snapshotMirrorDigestTargets() ([]mirrorDigestTarget, uint64) {
	if h == nil || h.cfg == nil {
		return nil, 0
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	const offset64 = 14695981039346656037
	var hash uint64 = offset64
	targets := make([]mirrorDigestTarget, 0, len(h.cfg.Projects))
	for i := range h.cfg.Projects {
		p := &h.cfg.Projects[i]
		if p.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		ns := p.Relay.EffectiveRefNamespace()
		targets = append(targets, mirrorDigestTarget{id: p.ID, ns: ns})
		hashMirrorDigestTarget(&hash, p.ID, ns)
	}
	return targets, hash
}

func cloneMirrorDigestMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (h *Hub) mirrorRefsDigestCached(projectID, refNamespace string) (string, bool) {
	if h == nil || h.mirrors == nil {
		return "", false
	}
	c := h.mirrorDigestCache()
	if c == nil {
		return h.mirrors.MirrorRefsDigest(projectID, refNamespace)
	}
	now := time.Now()
	c.mu.RLock()
	ttl := c.ttl
	if entry, ok := c.perProject[projectID]; ok && entry.refNamespace == refNamespace && now.Sub(entry.computedAt) < ttl {
		c.mu.RUnlock()
		return entry.digest, entry.ok
	}
	startProjGen := c.projectGen[projectID]
	c.mu.RUnlock()

	digest, ok := h.mirrors.MirrorRefsDigest(projectID, refNamespace)
	computedAt := time.Now()

	c.mu.Lock()
	if c.projectGen[projectID] == startProjGen {
		c.perProject[projectID] = cachedMirrorDigest{
			refNamespace: refNamespace,
			digest:       digest,
			ok:           ok,
			computedAt:   computedAt,
		}
	}
	c.mu.Unlock()
	return digest, ok
}

func (h *Hub) ProjectMirrorDigests() map[string]string {
	if h == nil || h.mirrors == nil {
		return make(map[string]string)
	}
	targetsHash, hasAny := h.mirrorDigestTargetsHash()
	if !hasAny {
		return make(map[string]string)
	}
	c := h.mirrorDigestCache()
	now := time.Now()
	c.mu.RLock()
	if c.snapshotValid && c.snapshotTargetsHash == targetsHash && now.Sub(c.snapshotAt) < c.ttl {
		out := cloneMirrorDigestMap(c.snapshot)
		c.mu.RUnlock()
		return out
	}
	c.mu.RUnlock()

	// Coalesce concurrent cold/invalidated callers via singleflight.
	c.sfMu.Lock()
	if flight := c.sfFlight; flight != nil {
		c.sfMu.Unlock()
		<-flight.done
		return cloneMirrorDigestMap(flight.result)
	}
	flight := &mirrorDigestFlight{done: make(chan struct{})}
	c.sfFlight = flight
	c.sfMu.Unlock()

	result := h.computeProjectMirrorDigestsLockedFlight(c)

	c.sfMu.Lock()
	flight.result = result
	c.sfFlight = nil
	close(flight.done)
	c.sfMu.Unlock()
	return cloneMirrorDigestMap(result)
}

func (h *Hub) computeProjectMirrorDigestsLockedFlight(c *mirrorDigestCache) map[string]string {
	// Re-check snapshot in case a previous flight just populated it.
	targets, targetsHash := h.snapshotMirrorDigestTargets()
	if len(targets) == 0 {
		return make(map[string]string)
	}
	now := time.Now()
	c.mu.RLock()
	ttl := c.ttl
	if c.snapshotValid && c.snapshotTargetsHash == targetsHash && now.Sub(c.snapshotAt) < ttl {
		out := cloneMirrorDigestMap(c.snapshot)
		c.mu.RUnlock()
		return out
	}
	startGen := c.gen
	type missingItem struct {
		idx          int
		id           string
		ns           string
		startProjGen uint64
		digest       string
		ok           bool
	}
	resolved := make([]cachedMirrorDigest, len(targets))
	var missing []missingItem
	for i, t := range targets {
		if entry, ok := c.perProject[t.id]; ok && entry.refNamespace == t.ns && now.Sub(entry.computedAt) < ttl {
			resolved[i] = entry
		} else {
			missing = append(missing, missingItem{
				idx:          i,
				id:           t.id,
				ns:           t.ns,
				startProjGen: c.projectGen[t.id],
			})
		}
	}
	c.mu.RUnlock()

	if len(missing) == 1 {
		missing[0].digest, missing[0].ok = h.mirrors.MirrorRefsDigest(missing[0].id, missing[0].ns)
	} else if len(missing) > 1 {
		workers := maxMirrorDigestParallelWorkers
		if len(missing) < workers {
			workers = len(missing)
		}
		if cpu := runtime.NumCPU(); cpu > 0 && cpu < workers {
			workers = cpu
		}
		jobs := make(chan int, len(missing))
		for i := range missing {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					missing[i].digest, missing[i].ok = h.mirrors.MirrorRefsDigest(missing[i].id, missing[i].ns)
				}
			}()
		}
		wg.Wait()
	}

	computedAt := time.Now()
	out := make(map[string]string, len(targets))
	c.mu.Lock()
	for _, m := range missing {
		entry := cachedMirrorDigest{
			refNamespace: m.ns,
			digest:       m.digest,
			ok:           m.ok,
			computedAt:   computedAt,
		}
		resolved[m.idx] = entry
		if c.projectGen[m.id] == m.startProjGen {
			c.perProject[m.id] = entry
		}
	}
	for i, t := range targets {
		if resolved[i].ok {
			out[t.id] = resolved[i].digest
		}
	}
	if c.gen == startGen {
		c.snapshot = out
		c.snapshotTargetsHash = targetsHash
		c.snapshotAt = computedAt
		c.snapshotValid = true
	}
	c.mu.Unlock()
	return out
}

type peerDigestETagEntry struct {
	etag    string
	digests map[string]string
}

var (
	peerDigestETagMu    sync.RWMutex
	peerDigestETagCache = make(map[string]peerDigestETagEntry)
)

func peerDigestETagKey(baseURL, token string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(baseURL))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(token))
	return fmt.Sprintf("%s#%x", baseURL, h.Sum64())
}

func fetchPeerMirrorDigests(ctx context.Context, cli *http.Client, baseURL, token string) (map[string]string, bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+"/api/projects/mirrors/digests", nil)
	if err != nil {
		return nil, false, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	cacheKey := peerDigestETagKey(baseURL, token)
	peerDigestETagMu.RLock()
	cached, hasCached := peerDigestETagCache[cacheKey]
	peerDigestETagMu.RUnlock()
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	if cli == nil {
		cli = peerMirrorDigestClient
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotModified && hasCached && cached.digests != nil {
		return cloneMirrorDigestMap(cached.digests), true, nil
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		return nil, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("peer mirror digests returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Digests map[string]string `json:"digests"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || payload.Digests == nil {
		return nil, false, nil
	}
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		peerDigestETagMu.Lock()
		if len(peerDigestETagCache) >= maxPeerDigestETagCacheEntries {
			clear(peerDigestETagCache)
		}
		peerDigestETagCache[cacheKey] = peerDigestETagEntry{
			etag:    etag,
			digests: cloneMirrorDigestMap(payload.Digests),
		}
		peerDigestETagMu.Unlock()
	}
	return payload.Digests, true, nil
}
func (h *Hub) SyncProjectMirrorsFromPeer(ctx context.Context, peerBaseURL, peerToken string) (int, error) {
	return h.SyncProjectMirrorsFromPeerWithDigests(ctx, peerBaseURL, peerToken, nil, false)
}
func (h *Hub) ProjectMirrorsNeedSync(ctx context.Context, cli *http.Client, peerBaseURL, peerToken string) (map[string]string, bool, bool) {
	if h == nil || h.mirrors == nil {
		return nil, false, false
	}
	projects := h.snapshotProjectConfigs()
	if len(projects) == 0 {
		return nil, true, false
	}
	peerDigests, hasPeerDigests, digestErr := fetchPeerMirrorDigests(ctx, cli, strings.TrimRight(strings.TrimSpace(peerBaseURL), "/"), strings.TrimSpace(peerToken))
	if digestErr != nil {
		return nil, false, false
	}
	if !hasPeerDigests {
		for _, proj := range projects {
			if proj.Relay.EffectiveMode() == project.RelayModeHubMirror {
				return nil, false, true
			}
		}
		return nil, false, false
	}
	for _, proj := range projects {
		if proj.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		peerDigest, existsOnPeer := peerDigests[proj.ID]
		if localDigest, hasLocal := h.mirrorRefsDigestCached(proj.ID, proj.Relay.EffectiveRefNamespace()); (!existsOnPeer && (!hasLocal || localDigest == "")) || (existsOnPeer && hasLocal && localDigest == peerDigest) {
			continue
		}
		return peerDigests, true, true
	}
	return peerDigests, true, false
}
func (h *Hub) SyncProjectMirrorsFromPeerWithDigests(ctx context.Context, peerBaseURL, peerToken string, preloadedDigests map[string]string, hasPreloadedDigests bool) (int, error) {
	if h == nil || h.mirrors == nil {
		return 0, errors.New("mirror manager unavailable")
	}
	base := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if base == "" {
		return 0, errors.New("peer base URL is required")
	}
	if err := project.ValidateRemoteURL(base); err != nil {
		return 0, err
	}
	if parsedBase, perr := url.Parse(base); perr != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" || parsedBase.User != nil || parsedBase.RawQuery != "" || parsedBase.Fragment != "" {
		return 0, &project.Error{Code: project.ErrCodeInvalidRemoteURL, Message: "peerBaseURL must be an http:// or https:// URL without credentials, query, or fragment"}
	}
	projects := h.snapshotProjectConfigs()
	if len(projects) == 0 {
		return 0, nil
	}
	var extraEnv []string
	tok := strings.TrimSpace(peerToken)
	if strings.ContainsAny(tok, "\r\n\x00") {
		return 0, errors.New("peer token contains invalid control characters")
	}
	if tok != "" {
		extraEnv = append(extraEnv, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Bearer "+tok)
	}
	peerDigests, hasPeerDigests := preloadedDigests, hasPreloadedDigests
	if !hasPeerDigests {
		var digestErr error
		peerDigests, hasPeerDigests, digestErr = fetchPeerMirrorDigests(ctx, nil, base, tok)
		if digestErr != nil {
			return 0, fmt.Errorf("fetch peer mirror digests: %w", digestErr)
		}
	}
	targets := make([]project.ProjectConfig, 0, len(projects))
	for _, proj := range projects {
		if proj.Relay.EffectiveMode() != project.RelayModeHubMirror {
			continue
		}
		if hasPeerDigests {
			peerDigest, existsOnPeer := peerDigests[proj.ID]
			localDigest, hasLocal := h.mirrorRefsDigestCached(proj.ID, proj.Relay.EffectiveRefNamespace())
			if !existsOnPeer && (!hasLocal || localDigest == "") {
				continue
			}
			if existsOnPeer && hasLocal && localDigest == peerDigest {
				continue
			}
		}
		targets = append(targets, proj)
	}
	if len(targets) == 0 {
		return 0, nil
	}
	workers := 4
	if len(targets) < workers {
		workers = len(targets)
	}
	baseEnv := filterMirrorGitEnv(os.Environ())
	baseEnv = append(baseEnv, "GIT_TERMINAL_PROMPT=0")
	baseEnv = append(baseEnv, extraEnv...)
	var synced atomic.Int64
	var errMu sync.Mutex
	var firstErr error
	var jobs = make(chan project.ProjectConfig, len(targets))
	var wg sync.WaitGroup
	for _, proj := range targets {
		jobs <- proj
	}
	close(jobs)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for proj := range jobs {
				if ctx.Err() != nil {
					recordErr(ctx.Err())
					return
				}
				mirrorPath, err := h.mirrors.EnsureMirror(ctx, proj.ID)
				if err != nil {
					recordErr(err)
					continue
				}
				ns := proj.Relay.EffectiveRefNamespace()
				beforeDigest, _ := h.mirrorRefsDigestCached(proj.ID, ns)
				peerGitURL := base + "/api/git/" + proj.ID + ".git"
				args := []string{"-c", "core.quotepath=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never", "-C", mirrorPath, "fetch", "--prune", "--no-tags", peerGitURL, fmt.Sprintf("+%s/*:%s/*", ns, ns), fmt.Sprintf("+%s/*:%s/*", project.UpstreamRefsPrefix, project.UpstreamRefsPrefix)}
				skipNotFound, fetchErr := func() (bool, error) {
					unlock := h.mirrors.LockProject(proj.ID)
					defer unlock()
					cmd := exec.CommandContext(ctx, "git", args...)
					procutil.HideWindowNoConsole(cmd)
					cmd.Env = baseEnv
					var stderr bytes.Buffer
					cmd.Stderr = &stderr
					if err := cmd.Run(); err != nil {
						msg := strings.TrimSpace(stderr.String())
						if tok != "" && len(tok) >= 4 {
							msg = strings.ReplaceAll(msg, tok, "[REDACTED]")
						}
						if lower := strings.ToLower(msg); strings.Contains(lower, "404") || strings.Contains(lower, "not found") {
							return true, nil
						}
						return false, fmt.Errorf("sync mirror %q from peer: %s", proj.ID, msg)
					}
					h.mirrors.InvalidateInspectCache(proj.ID)
					return false, nil
				}()
				if skipNotFound {
					continue
				}
				if fetchErr != nil {
					recordErr(fetchErr)
					continue
				}
				synced.Add(1)
				h.invalidateMirrorDigest(proj.ID)
				if afterDigest, ok := h.mirrorRefsDigestCached(proj.ID, ns); !ok || afterDigest != beforeDigest {
					h.broadcastProjectPolicyToNodes(ctx, proj, "peer_mirror", "", nil)
					h.queueLocalProjectFetch(proj.ID)
				}
			}
		}()
	}
	wg.Wait()
	return int(synced.Load()), firstErr
}
func (h *Hub) PushProjectMirrorToPeer(ctx context.Context, peerBaseURL, peerToken, projectID, refNamespace, sourceNodeID string) error {
	if h == nil || h.mirrors == nil {
		return errors.New("mirror manager unavailable")
	}
	if err := project.ValidateProjectID(projectID); err != nil {
		return err
	}
	if err := project.ValidateNodeID(sourceNodeID); err != nil {
		return err
	}
	ns, err := project.NormalizeRefNamespace(refNamespace)
	if err != nil {
		return err
	}
	base := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if base == "" {
		return errors.New("peer base URL is required")
	}
	if err := project.ValidateRemoteURL(base); err != nil {
		return err
	}
	if parsedBase, perr := url.Parse(base); perr != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" || parsedBase.User != nil || parsedBase.RawQuery != "" || parsedBase.Fragment != "" {
		return &project.Error{Code: project.ErrCodeInvalidRemoteURL, Message: "peerBaseURL must be an http:// or https:// URL without credentials, query, or fragment"}
	}
	tok := strings.TrimSpace(peerToken)
	if strings.ContainsAny(tok, "\r\n\x00") {
		return errors.New("peer token contains invalid control characters")
	}
	if !h.mirrors.MirrorExists(projectID) {
		return nil
	}
	mirrorPath, err := h.mirrors.MirrorPath(projectID)
	if err != nil {
		return err
	}
	baseEnv := filterMirrorGitEnv(os.Environ())
	baseEnv = append(baseEnv, "GIT_TERMINAL_PROMPT=0")
	if tok != "" {
		baseEnv = append(baseEnv, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Bearer "+tok)
	}
	peerGitURL := base + "/api/git/" + projectID + ".git"
	refspec := fmt.Sprintf("+%s/%s/*:%s/%s/*", ns, sourceNodeID, ns, sourceNodeID)
	args := []string{"-c", "core.quotepath=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never", "-C", mirrorPath, "push", "--prune", "--no-tags", peerGitURL, refspec}
	cmd := exec.CommandContext(ctx, "git", args...)
	procutil.HideWindowNoConsole(cmd)
	cmd.Env = baseEnv
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if tok != "" && len(tok) >= 4 {
			msg = strings.ReplaceAll(msg, tok, "[REDACTED]")
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("push mirror %q to peer: %s", projectID, msg)
	}
	return nil
}
func filterMirrorGitEnv(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "GIT_DIR", k == "GIT_WORK_TREE", k == "GIT_INDEX_FILE", k == "GIT_OBJECT_DIRECTORY", k == "GIT_ALTERNATE_OBJECT_DIRECTORIES", k == "GIT_TERMINAL_PROMPT", k == "GIT_CONFIG_COUNT", k == "GIT_CONFIG_PARAMETERS", k == "GIT_EXTERNAL_DIFF", k == "GIT_CURL_VERBOSE", k == "GIT_TRACE_CURL", k == "GIT_TRACE_CURL_NO_DATA", strings.HasPrefix(k, "GIT_CONFIG_KEY_"), strings.HasPrefix(k, "GIT_CONFIG_VALUE_"):
			continue
		}
		out = append(out, kv)
	}
	return out
}
func (h *Hub) resolveProjectForMount(deviceID, workspaceID, workdir string) (project.ProjectConfig, string, bool) {
	if h == nil || h.cfg == nil {
		return project.ProjectConfig{}, "", false
	}
	cleanDir := ""
	if strings.TrimSpace(workdir) != "" {
		cleanDir = evalCleanPath(workdir)
	}
	wsID := strings.TrimSpace(workspaceID)
	if h.isLocalNodeTarget(deviceID) {
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) == "" {
				continue
			}
			wsClean := evalCleanPath(ws.Path)
			if matched := (wsID != "" && ws.ID == wsID) || (cleanDir != "" && (cleanDir == wsClean || strings.HasPrefix(cleanDir, wsClean+string(os.PathSeparator)))); matched {
				if proj, ok := h.findProjectConfig(ws.ProjectID); ok {
					return proj, ws.Path, true
				}
			}
		}
		return project.ProjectConfig{}, "", false
	}
	for _, ws := range h.findRemoteNodeWorkspaces(deviceID) {
		if strings.TrimSpace(ws.ProjectID) == "" {
			continue
		}
		if matched := (wsID != "" && ws.ID == wsID) || (cleanDir != "" && filepath.Clean(ws.Path) == filepath.Clean(workdir)); matched {
			if proj, ok := h.findProjectConfig(ws.ProjectID); ok {
				return proj, ws.Path, true
			}
		}
	}
	return project.ProjectConfig{}, "", false
}
var (
	handoffFlushPushTimeout  = 7 * time.Second
	handoffFlushFetchTimeout = 8 * time.Second
)

type taskProjectHandoffRequest struct {
	ProjectID    string
	FromRef      string
	Branch       string
	DeviceID     string
	WorkspaceID  string
	Workdir      string
	IncludeDirty bool
}

type taskProjectHandoffResult struct {
	WorkspaceID      string
	Workdir          string
	ResolvedFromRef  string
	DivergenceNotice string
	FlushedPeers     []string
}

func (h *Hub) prepareTaskProjectContext(ctx context.Context, projectID, fromRef, deviceID, workspaceID, workdir string) (resolvedWSID, resolvedWorkdir string, err error) {
	res, err := h.prepareTaskProjectHandoff(ctx, taskProjectHandoffRequest{
		ProjectID:   projectID,
		FromRef:     fromRef,
		DeviceID:    deviceID,
		WorkspaceID: workspaceID,
		Workdir:     workdir,
	})
	if err != nil {
		return "", "", err
	}
	return res.WorkspaceID, res.Workdir, nil
}

func (h *Hub) prepareTaskProjectHandoff(ctx context.Context, req taskProjectHandoffRequest) (*taskProjectHandoffResult, error) {
	pid := strings.TrimSpace(req.ProjectID)
	resolvedWSID, resolvedWorkdir := strings.TrimSpace(req.WorkspaceID), strings.TrimSpace(req.Workdir)
	if pid == "" {
		return &taskProjectHandoffResult{WorkspaceID: resolvedWSID, Workdir: resolvedWorkdir}, nil
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", pid, ErrProjectNotFound)
	}
	ref := strings.TrimSpace(req.FromRef)
	if ref != "" {
		if err := project.ValidateRefName(ref); err != nil {
			return nil, err
		}
	}
	isLocalTarget := h.isLocalNodeTarget(req.DeviceID)
	targetRemoteNodeID := strings.TrimSpace(req.DeviceID)
	if isLocalTarget {
		var matched *config.NodeWorkspaceConfig
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			if resolvedWSID != "" && ws.ID != resolvedWSID {
				continue
			}
			cp := ws
			matched = &cp
			break
		}
		if matched == nil && resolvedWorkdir == "" {
			return nil, fmt.Errorf("project %q is not mounted on local host", proj.ID)
		}
		if matched != nil {
			resolvedWorkdir, resolvedWSID = cmp.Or(resolvedWorkdir, matched.Path), cmp.Or(resolvedWSID, matched.ID)
		}
	} else {
		if !h.isRemoteProjectNodeOnline(targetRemoteNodeID) {
			return nil, fmt.Errorf("node %q is offline: %w", req.DeviceID, ErrNodeOffline)
		}
		remoteWorkspaces := h.findRemoteNodeWorkspaces(targetRemoteNodeID)
		var matchedWS *remoteNodeWorkspace
		for i := range remoteWorkspaces {
			ws := remoteWorkspaces[i]
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			if resolvedWSID != "" && ws.ID != resolvedWSID {
				continue
			}
			cp := ws
			matchedWS = &cp
			break
		}
		if matchedWS == nil && resolvedWorkdir == "" {
			return nil, fmt.Errorf("project %q is not mounted on node %q", proj.ID, req.DeviceID)
		}
		if matchedWS != nil {
			resolvedWSID, resolvedWorkdir = cmp.Or(resolvedWSID, matchedWS.ID), cmp.Or(resolvedWorkdir, matchedWS.Path)
		}
	}

	explicitSrcNode := extractSourceNodeFromRef(ref, proj.Relay.EffectiveRefNamespace(), h.knownProjectNodes(proj.ID))
	flushedPeers := h.handoffFlushOtherPeersForProject(ctx, proj, req.DeviceID, explicitSrcNode, req.IncludeDirty)

	if isLocalTarget {
		if resolvedWorkdir != "" {
			if relayURL, credEnv, rErr := h.localRelayURLForProject(ctx, proj); rErr == nil {
				fctx, fcancel := context.WithTimeout(ctx, handoffFlushFetchTimeout)
				fres, ferr := project.FetchNodeRefs(fctx, project.FetchOptions{
					Dir:          resolvedWorkdir,
					SelfNodeID:   h.localProjectNodeID(),
					RemoteName:   project.DefaultRemoteName,
					RemoteURL:    relayURL,
					RefNamespace: proj.Relay.EffectiveRefNamespace(),
					CredEnvVar:   credEnv,
				})
				fcancel()
				if ferr != nil {
					log.Printf("[projects] handoff fetch skipped project=%s node=%s err=%s", proj.ID, h.localProjectNodeID(), compactLogError(ferr))
				} else if fres != nil && fres.Deferred {
					log.Printf("[projects] handoff fetch deferred project=%s node=%s busyOp=%s", proj.ID, h.localProjectNodeID(), fres.BusyOp)
				}
			}
		}
	} else {
		fctx, fcancel := context.WithTimeout(ctx, handoffFlushFetchTimeout)
		rpcRes, ferr := h.callRemoteProjectRPC(fctx, targetRemoteNodeID, "project_sync", node.ProjectSyncArgs{
			ProjectID:    proj.ID,
			WorkspaceID:  resolvedWSID,
			Path:         resolvedWorkdir,
			Direction:    "fetch",
			RemoteName:   project.DefaultRemoteName,
			RelayMode:    proj.Relay.EffectiveMode(),
			RelayURL:     proj.Relay.URL,
			RefNamespace: proj.Relay.EffectiveRefNamespace(),
			CredEnvVar:   proj.Relay.CredEnvVar,
			ExpectedRoot: proj.RootCommit,
		}, handoffFlushFetchTimeout)
		fcancel()
		if ferr != nil {
			log.Printf("[projects] handoff fetch skipped project=%s node=%s err=%s", proj.ID, targetRemoteNodeID, compactLogError(ferr))
		} else if rpcRes == nil || !rpcRes.OK {
			log.Printf("[projects] handoff fetch deferred project=%s node=%s err=%v", proj.ID, targetRemoteNodeID, parseNodeRPCError(rpcRes, "remote fetch failed"))
		}
	}

	res := &taskProjectHandoffResult{
		WorkspaceID:  resolvedWSID,
		Workdir:      resolvedWorkdir,
		FlushedPeers: flushedPeers,
	}
	if ref == "" {
		res.ResolvedFromRef, res.DivergenceNotice = h.resolveTaskAutoAlignRef(ctx, proj, req.DeviceID, resolvedWorkdir, req.Branch, req.IncludeDirty)
	}
	return res, nil
}

type handoffPeerCandidate struct {
	nodeID   string
	isLocal  bool
	explicit bool
	freshAt  time.Time
}

func (h *Hub) handoffFlushOtherPeersForProject(ctx context.Context, proj project.ProjectConfig, targetDeviceID, explicitSrcNode string, includeDirty bool) []string {
	if h == nil {
		return nil
	}
	localID := h.localProjectNodeID()
	targetIsLocal := h.isLocalNodeTarget(targetDeviceID)
	targetCanon := strings.TrimSpace(targetDeviceID)
	if targetIsLocal {
		targetCanon = localID
	}
	freshness := h.peerProjectFreshness(ctx, proj.ID)

	var cands []handoffPeerCandidate
	seen := make(map[string]bool)
	addCand := func(nodeID string, isLocal bool) {
		key := strings.ToLower(strings.TrimSpace(nodeID))
		if key == "" || seen[key] {
			return
		}
		if isLocal && targetIsLocal {
			return
		}
		if !isLocal && strings.EqualFold(strings.TrimSpace(nodeID), targetCanon) {
			return
		}
		seen[key] = true
		cands = append(cands, handoffPeerCandidate{
			nodeID:   strings.TrimSpace(nodeID),
			isLocal:  isLocal,
			explicit: explicitSrcNode != "" && (strings.EqualFold(nodeID, explicitSrcNode) || (isLocal && h.isLocalNodeTarget(explicitSrcNode))),
			freshAt:  freshness[key],
		})
	}

	if !targetIsLocal {
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			if ws.IsSyncEnabled() || (explicitSrcNode != "" && h.isLocalNodeTarget(explicitSrcNode)) {
				addCand(localID, true)
				break
			}
		}
	}
	if h.nodes != nil {
		for _, n := range h.nodes.List() {
			if !n.Connected || n.Reconnecting {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(n.ID), targetCanon) {
				continue
			}
			for _, ws := range n.Workspaces {
				if strings.TrimSpace(ws.ProjectID) != proj.ID {
					continue
				}
				if ws.IsSyncEnabled() || (explicitSrcNode != "" && strings.EqualFold(n.ID, explicitSrcNode)) {
					addCand(n.ID, false)
					break
				}
			}
		}
	}
	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		if !peer.Online && !h.isRemoteProjectNodeOnline(peer.PeerID) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(peer.PeerID), targetCanon) {
			continue
		}
		for _, ws := range peer.Workspaces {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			syncEnabled := ws.SyncEnabled == nil || *ws.SyncEnabled
			if syncEnabled || (explicitSrcNode != "" && strings.EqualFold(peer.PeerID, explicitSrcNode)) {
				addCand(peer.PeerID, false)
				break
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].explicit != cands[j].explicit {
			return cands[i].explicit
		}
		if !cands[i].freshAt.Equal(cands[j].freshAt) {
			return cands[i].freshAt.After(cands[j].freshAt)
		}
		return strings.ToLower(cands[i].nodeID) < strings.ToLower(cands[j].nodeID)
	})

	pushCtx, cancel := context.WithTimeout(ctx, handoffFlushPushTimeout)
	defer cancel()

	var mu sync.Mutex
	var flushed []string
	var wg sync.WaitGroup
	for _, cand := range cands {
		wg.Add(1)
		go func(c handoffPeerCandidate) {
			defer wg.Done()
			if h.handoffPushSinglePeer(pushCtx, proj, c.nodeID, c.isLocal, includeDirty) {
				mu.Lock()
				flushed = append(flushed, c.nodeID)
				mu.Unlock()
			}
		}(cand)
	}
	wg.Wait()
	if len(flushed) > 0 {
		sort.Strings(flushed)
		h.invalidateMirrorDigest(proj.ID)
		if h.mirrors != nil {
			h.mirrors.InvalidateInspectCache(proj.ID)
		}
	}
	return flushed
}

func (h *Hub) handoffPushSinglePeer(ctx context.Context, proj project.ProjectConfig, nodeID string, isLocal, includeDirty bool) bool {
	if isLocal {
		localID := h.localProjectNodeID()
		relayURL, credEnv, err := h.localRelayURLForProject(ctx, proj)
		if err != nil {
			log.Printf("[projects] handoff flush push skipped project=%s node=%s err=%s", proj.ID, localID, compactLogError(err))
			return false
		}
		pushedAny := false
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			sw := proj.Sync.ShadowWIP
			if ws.ShadowWIP != nil {
				sw = *ws.ShadowWIP
			}
			if includeDirty {
				sw = true
			}
			pres, perr := project.PushNodeRefs(ctx, project.PushOptions{
				Dir:              ws.Path,
				NodeID:           localID,
				RemoteName:       project.DefaultRemoteName,
				RemoteURL:        relayURL,
				RefNamespace:     proj.Relay.EffectiveRefNamespace(),
				CredEnvVar:       credEnv,
				ShadowWIP:        sw,
				IncludeUntracked: sw && proj.Sync.IsShadowWIPUntracked(),
				ExpectedRoot:     proj.RootCommit,
			})
			if perr != nil {
				log.Printf("[projects] handoff flush push skipped project=%s node=%s err=%s", proj.ID, localID, compactLogError(perr))
				continue
			}
			if pres != nil && pres.Deferred {
				log.Printf("[projects] handoff flush push deferred project=%s node=%s busyOp=%s", proj.ID, localID, pres.BusyOp)
				continue
			}
			if pres != nil && pres.Pushed {
				h.recordLocalMountDigest(proj.ID, localID, ws.Path, pres.RefsDigest)
				h.recordMountSync(proj.ID, localID, ws.Path, "", false, nil)
				h.notifyAfterPush(proj, localID, pres.PushedRefs)
				pushedAny = true
			}
		}
		return pushedAny
	}
	targetID := strings.TrimSpace(nodeID)
	if !h.isRemoteProjectNodeOnline(targetID) {
		return false
	}
	pushedAny := false
	for _, ws := range h.findRemoteNodeWorkspaces(targetID) {
		if strings.TrimSpace(ws.ProjectID) != proj.ID {
			continue
		}
		sw := proj.Sync.ShadowWIP
		if ws.ShadowWIP != nil {
			sw = *ws.ShadowWIP
		}
		if includeDirty {
			sw = true
		}
		swUntracked := proj.Sync.IsShadowWIPUntracked()
		rpcRes, err := h.callRemoteProjectRPC(ctx, targetID, "project_sync", node.ProjectSyncArgs{
			ProjectID:          proj.ID,
			WorkspaceID:        ws.ID,
			Direction:          "push",
			RemoteName:         project.DefaultRemoteName,
			RelayMode:          proj.Relay.EffectiveMode(),
			RelayURL:           proj.Relay.URL,
			RefNamespace:       proj.Relay.EffectiveRefNamespace(),
			CredEnvVar:         proj.Relay.CredEnvVar,
			ShadowWIP:          &sw,
			ShadowWIPUntracked: &swUntracked,
			ExpectedRoot:       proj.RootCommit,
		}, handoffFlushPushTimeout)
		if err != nil {
			log.Printf("[projects] handoff flush push skipped project=%s node=%s err=%s", proj.ID, targetID, compactLogError(err))
			continue
		}
		if rpcRes == nil || !rpcRes.OK {
			log.Printf("[projects] handoff flush push deferred project=%s node=%s err=%v", proj.ID, targetID, parseNodeRPCError(rpcRes, "remote push failed"))
			continue
		}
		var pushOut struct {
			Pushed   bool   `json:"pushed"`
			Deferred bool   `json:"deferred"`
			BusyOp   string `json:"busyOp"`
		}
		if strings.TrimSpace(rpcRes.Output) != "" && json.Unmarshal([]byte(rpcRes.Output), &pushOut) == nil {
			if pushOut.Deferred {
				log.Printf("[projects] handoff flush push deferred project=%s node=%s busyOp=%s", proj.ID, targetID, pushOut.BusyOp)
				continue
			}
			if pushOut.Pushed {
				pushedAny = true
			}
		} else {
			pushedAny = true
		}
	}
	return pushedAny
}

type branchPeerTip struct {
	nodeID      string
	fullRef     string
	sha         string
	shortSHA    string
	committedAt string
}

func shortGitSHA(sha string) string {
	s := strings.TrimSpace(sha)
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func isGitAncestor(ctx context.Context, dir, ancestorSHA, descendantSHA string) bool {
	a, d := strings.TrimSpace(ancestorSHA), strings.TrimSpace(descendantSHA)
	if a == "" || d == "" {
		return false
	}
	if strings.EqualFold(a, d) {
		return true
	}
	_, err := runGit(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "merge-base", "--is-ancestor", a, d)
	return err == nil
}

func hasGitCommit(ctx context.Context, dir, sha string) bool {
	s := strings.TrimSpace(sha)
	if dir == "" || s == "" {
		return false
	}
	_, err := runGit(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", s+"^{commit}")
	return err == nil
}

func formatBranchDivergenceNotice(projectID, branch string, tips []branchPeerTip) string {
	if len(tips) == 0 {
		return ""
	}
	sorted := append([]branchPeerTip(nil), tips...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].nodeID != sorted[j].nodeID {
			return strings.ToLower(sorted[i].nodeID) < strings.ToLower(sorted[j].nodeID)
		}
		return sorted[i].fullRef < sorted[j].fullRef
	})
	var b strings.Builder
	fmt.Fprintf(&b, "[Mesh Sync Divergence Notice]\nProject %q branch %q has diverged across mesh peers; auto-alignment was skipped to avoid silently picking or overwriting a branch tip.\nDiverged peer refs:\n", projectID, branch)
	for _, tip := range sorted {
		refLabel := strings.TrimSpace(tip.fullRef)
		if refLabel == "" {
			refLabel = tip.nodeID + "/" + branch
		}
		fmt.Fprintf(&b, "- %s: %s (%s)\n", tip.nodeID, refLabel, cmp.Or(tip.shortSHA, shortGitSHA(tip.sha)))
	}
	b.WriteString("Specify fromRef explicitly (for example <nodeId>/" + branch + ") or reconcile the diverged branches before syncing.")
	return b.String()
}

func (h *Hub) buildProjectMirrorDivergenceNotice(ctx context.Context, proj project.ProjectConfig) string {
	if h == nil || h.mirrors == nil {
		return ""
	}
	st, err := h.inspectProjectMirror(ctx, proj)
	if err != nil || st == nil || !st.Exists || len(st.Comparisons) == 0 {
		return ""
	}
	var notices []string
	for _, comp := range st.Comparisons {
		if !comp.Diverged {
			continue
		}
		tips := make([]branchPeerTip, 0, len(comp.Nodes))
		for _, n := range comp.Nodes {
			if strings.TrimSpace(n.SHA) == "" {
				continue
			}
			tips = append(tips, branchPeerTip{
				nodeID:      n.NodeID,
				fullRef:     n.FullRef,
				sha:         n.SHA,
				shortSHA:    cmp.Or(n.ShortSHA, shortGitSHA(n.SHA)),
				committedAt: n.CommittedAt,
			})
		}
		if len(tips) >= 2 {
			notices = append(notices, formatBranchDivergenceNotice(proj.ID, comp.Branch, tips))
		}
	}
	return strings.Join(notices, "\n\n")
}

func (h *Hub) resolveTaskAutoAlignRef(ctx context.Context, proj project.ProjectConfig, deviceID, resolvedWorkdir, requestedBranch string, includeDirty bool) (resolvedFromRef, divergenceNotice string) {
	if h == nil || h.mirrors == nil {
		return "", ""
	}
	mirrorStatus, err := h.inspectProjectMirror(ctx, proj)
	if err != nil || mirrorStatus == nil || !mirrorStatus.Exists || len(mirrorStatus.Comparisons) == 0 {
		return "", ""
	}
	mirrorPath, err := h.mirrors.MirrorPath(proj.ID)
	if err != nil {
		return "", ""
	}

	isLocal := h.isLocalNodeTarget(deviceID)
	targetNodeID := strings.TrimSpace(deviceID)
	if isLocal {
		targetNodeID = h.localProjectNodeID()
	}

	var targetCurrentBranch string
	var targetLocalDirty bool
	if isLocal && resolvedWorkdir != "" {
		if b, dirty, isGit := project.FastProbeBranchAndDirty(ctx, resolvedWorkdir); isGit {
			targetCurrentBranch, targetLocalDirty = strings.TrimSpace(b), dirty
		}
	}

	findComp := func(branchName string) *project.BranchComparison {
		want := strings.TrimSpace(branchName)
		if want == "" {
			return nil
		}
		for i := range mirrorStatus.Comparisons {
			if mirrorStatus.Comparisons[i].Branch == want {
				return &mirrorStatus.Comparisons[i]
			}
		}
		return nil
	}
	var comp *project.BranchComparison
	for _, candidateBranch := range []string{requestedBranch, targetCurrentBranch, proj.DefaultBranch, mirrorStatus.DefaultBranch} {
		if c := findComp(candidateBranch); c != nil {
			comp = c
			break
		}
	}
	if comp == nil {
		return "", ""
	}

	var targetSHA string
	if isLocal && resolvedWorkdir != "" {
		if sha, rerr := runGit(ctx, resolvedWorkdir, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", "refs/heads/"+comp.Branch+"^{commit}"); rerr == nil && strings.TrimSpace(sha) != "" {
			targetSHA = strings.TrimSpace(sha)
		} else if sha, herr := runGit(ctx, resolvedWorkdir, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", "HEAD^{commit}"); herr == nil && strings.TrimSpace(sha) != "" {
			targetSHA = strings.TrimSpace(sha)
		}
	} else {
		for _, n := range comp.Nodes {
			if strings.EqualFold(strings.TrimSpace(n.NodeID), targetNodeID) {
				targetSHA = strings.TrimSpace(n.SHA)
				break
			}
		}
	}

	tips := make([]branchPeerTip, 0, len(comp.Nodes)+1)
	replacedTarget := false
	for _, n := range comp.Nodes {
		sha := strings.TrimSpace(n.SHA)
		if sha == "" {
			continue
		}
		if isLocal && targetSHA != "" && strings.EqualFold(strings.TrimSpace(n.NodeID), targetNodeID) {
			tips = append(tips, branchPeerTip{
				nodeID:      targetNodeID,
				fullRef:     cmp.Or(n.FullRef, "refs/heads/"+comp.Branch),
				sha:         targetSHA,
				shortSHA:    shortGitSHA(targetSHA),
				committedAt: n.CommittedAt,
			})
			replacedTarget = true
			continue
		}
		tips = append(tips, branchPeerTip{
			nodeID:      n.NodeID,
			fullRef:     n.FullRef,
			sha:         sha,
			shortSHA:    cmp.Or(n.ShortSHA, shortGitSHA(sha)),
			committedAt: n.CommittedAt,
		})
	}
	if isLocal && targetSHA != "" && !replacedTarget {
		tips = append(tips, branchPeerTip{
			nodeID:   targetNodeID,
			fullRef:  "refs/heads/" + comp.Branch,
			sha:      targetSHA,
			shortSHA: shortGitSHA(targetSHA),
		})
	}

	ancestorCheck := func(ancSHA, descSHA string) (isAnc bool, known bool) {
		if strings.EqualFold(ancSHA, descSHA) {
			return true, true
		}
		if isLocal && resolvedWorkdir != "" && hasGitCommit(ctx, resolvedWorkdir, ancSHA) && hasGitCommit(ctx, resolvedWorkdir, descSHA) {
			return isGitAncestor(ctx, resolvedWorkdir, ancSHA, descSHA), true
		}
		if hasGitCommit(ctx, mirrorPath, ancSHA) && hasGitCommit(ctx, mirrorPath, descSHA) {
			return isGitAncestor(ctx, mirrorPath, ancSHA, descSHA), true
		}
		return false, false
	}

	diverged := comp.Diverged
	if !diverged && len(tips) > 1 {
	pairCheck:
		for i := 0; i < len(tips); i++ {
			for j := i + 1; j < len(tips); j++ {
				if strings.EqualFold(tips[i].sha, tips[j].sha) {
					continue
				}
				iAncJ, okIJ := ancestorCheck(tips[i].sha, tips[j].sha)
				jAncI, okJI := ancestorCheck(tips[j].sha, tips[i].sha)
				if okIJ && okJI && !iAncJ && !jAncI {
					diverged = true
					break pairCheck
				}
			}
		}
	}
	if diverged {
		return "", formatBranchDivergenceNotice(proj.ID, comp.Branch, tips)
	}

	if includeDirty && targetLocalDirty {
		return "", ""
	}
	if targetSHA == "" {
		return "", ""
	}

	var best *branchPeerTip
	for i := range tips {
		cand := tips[i]
		if strings.EqualFold(strings.TrimSpace(cand.nodeID), targetNodeID) {
			continue
		}
		if strings.EqualFold(cand.sha, targetSHA) {
			continue
		}
		ahead, ok := ancestorCheck(targetSHA, cand.sha)
		if !ok || !ahead {
			continue
		}
		if best == nil {
			cp := cand
			best = &cp
			continue
		}
		if strings.EqualFold(best.sha, cand.sha) {
			if parseSyncTimestamp(cand.committedAt).After(parseSyncTimestamp(best.committedAt)) ||
				(parseSyncTimestamp(cand.committedAt).Equal(parseSyncTimestamp(best.committedAt)) && strings.ToLower(cand.nodeID) < strings.ToLower(best.nodeID)) {
				cp := cand
				best = &cp
			}
			continue
		}
		if candAhead, cok := ancestorCheck(best.sha, cand.sha); cok && candAhead {
			cp := cand
			best = &cp
		}
	}
	if best == nil || strings.TrimSpace(best.fullRef) == "" {
		return "", ""
	}
	if isLocal && resolvedWorkdir != "" {
		if _, rerr := resolveTaskFromRef(ctx, resolvedWorkdir, best.fullRef, proj.Relay.EffectiveRefNamespace()); rerr != nil {
			log.Printf("[projects] auto-align ref %q not yet resolvable in %q: %v", best.fullRef, resolvedWorkdir, rerr)
			return "", ""
		}
	}
	return best.fullRef, ""
}
func (h *Hub) knownProjectNodes(projectID string) map[string]bool {
	out, localID := make(map[string]bool), h.localProjectNodeID()
	for _, ws := range h.snapshotLocalWorkspaces() {
		if strings.TrimSpace(ws.ProjectID) == projectID {
			out[localID], out["local"] = true, true
			break
		}
	}
	if h.nodes != nil {
		for _, n := range h.nodes.List() {
			for _, ws := range n.Workspaces {
				if strings.TrimSpace(ws.ProjectID) == projectID {
					out[n.ID] = true
					break
				}
			}
		}
	}
	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		for _, ws := range peer.Workspaces {
			if strings.TrimSpace(ws.ProjectID) == projectID {
				out[peer.PeerID] = true
				break
			}
		}
	}
	return out
}
func extractSourceNodeFromRef(fromRef, refNamespace string, knownNodes map[string]bool) string {
	ref := strings.TrimSpace(fromRef)
	if ref == "" {
		return ""
	}
	ns := strings.TrimRight(refNamespace, "/")
	ns = cmp.Or(ns, project.DefaultRefNamespace)
	for _, prefix := range []string{ns + "/", project.DefaultRefNamespace + "/", project.LocalNodeTrackingBase + "/", "pebble/"} {
		if strings.HasPrefix(ref, prefix) {
			rest := strings.TrimPrefix(ref, prefix)
			if nodeID, _, ok := strings.Cut(rest, "/"); ok && nodeID != "" {
				return nodeID
			}
		}
	}
	if !strings.HasPrefix(ref, "refs/") {
		if seg, rest, ok := strings.Cut(ref, "/"); ok && seg != "" && rest != "" && knownNodes[seg] {
			return seg
		}
	}
	return ""
}
func (h *Hub) bestEffortPushNodeForProject(ctx context.Context, proj project.ProjectConfig, nodeID string) {
	if h.isLocalNodeTarget(nodeID) {
		localID := h.localProjectNodeID()
		relayURL, credEnv, err := h.localRelayURLForProject(ctx, proj)
		if err != nil {
			return
		}
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			sw := proj.Sync.ShadowWIP
			if ws.ShadowWIP != nil {
				sw = *ws.ShadowWIP
			}
			if pres, perr := project.PushNodeRefs(ctx, project.PushOptions{Dir: ws.Path, NodeID: localID, RemoteName: project.DefaultRemoteName, RemoteURL: relayURL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: credEnv, ShadowWIP: sw, IncludeUntracked: sw && proj.Sync.IsShadowWIPUntracked(), ExpectedRoot: proj.RootCommit}); perr == nil && pres != nil && pres.Pushed {
				h.recordLocalMountDigest(proj.ID, localID, ws.Path, pres.RefsDigest)
				h.notifyAfterPush(proj, localID, pres.PushedRefs)
			}
		}
		return
	}
	targetID := strings.TrimSpace(nodeID)
	if !h.isRemoteProjectNodeOnline(targetID) {
		return
	}
	for _, ws := range h.findRemoteNodeWorkspaces(targetID) {
		if strings.TrimSpace(ws.ProjectID) != proj.ID {
			continue
		}
		sw := proj.Sync.ShadowWIP
		if ws.ShadowWIP != nil {
			sw = *ws.ShadowWIP
		}
		swUntracked := proj.Sync.IsShadowWIPUntracked()
		_, _ = h.callRemoteProjectRPC(ctx, targetID, "project_sync", node.ProjectSyncArgs{ProjectID: proj.ID, WorkspaceID: ws.ID, Direction: "push", RemoteName: project.DefaultRemoteName, RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: proj.Relay.CredEnvVar, ShadowWIP: &sw, ShadowWIPUntracked: &swUntracked, ExpectedRoot: proj.RootCommit}, 20*time.Second)
	}
}
func (h *Hub) triggerBestEffortProjectPush(projectID, deviceID, workspaceID, workdir string) {
	if h == nil || h.isClosed() {
		return
	}
	var proj project.ProjectConfig
	var ok bool
	if pid := strings.TrimSpace(projectID); pid != "" {
		proj, ok = h.findProjectConfig(pid)
	}
	if !ok {
		proj, _, ok = h.resolveProjectForMount(deviceID, workspaceID, workdir)
	}
	if !ok {
		return
	}
	h.GoBackground(func() {
		pctx, cancel := context.WithTimeout(h.bgCtx, 30*time.Second)
		defer cancel()
		h.bestEffortPushNodeForProject(pctx, proj, deviceID)
	})
}
func resolveTaskFromRef(ctx context.Context, repoRoot, fromRef, refNamespace string) (string, error) {
	ref := strings.TrimSpace(fromRef)
	if ref == "" {
		return "", nil
	}
	if err := project.ValidateRefName(ref); err != nil {
		return "", err
	}
	ns := strings.TrimRight(strings.TrimSpace(refNamespace), "/")
	ns = cmp.Or(ns, project.DefaultRefNamespace)
	candidates := []string{ref}
	if strings.HasPrefix(ref, ns+"/") {
		mapped := project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, ns+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if ns != project.DefaultRefNamespace && strings.HasPrefix(ref, project.DefaultRefNamespace+"/") {
		mapped := project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, project.DefaultRefNamespace+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(ref, project.UpstreamRefsPrefix+"/") {
		mapped := project.LocalUpstreamTrackingBase + "/" + strings.TrimPrefix(ref, project.UpstreamRefsPrefix+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(ref, "pebble/") {
		candidates = append([]string{project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, "pebble/")}, candidates...)
	}
	if strings.HasPrefix(ref, "pebble-upstream/") {
		candidates = append([]string{project.LocalUpstreamTrackingBase + "/" + strings.TrimPrefix(ref, "pebble-upstream/")}, candidates...)
	}
	if strings.HasPrefix(ref, "upstream/") {
		branch := strings.TrimPrefix(ref, "upstream/")
		candidates = append([]string{project.LocalUpstreamTrackingBase + "/heads/" + branch, project.LocalUpstreamTrackingBase + "/" + branch}, candidates...)
	}
	if !strings.HasPrefix(ref, "refs/") {
		if nodeSeg, branchSeg, ok := strings.Cut(ref, "/"); ok && nodeSeg != "" && branchSeg != "" {
			candidates = append([]string{project.LocalNodeTrackingBase + "/" + nodeSeg + "/heads/" + branchSeg, project.LocalNodeTrackingBase + "/" + nodeSeg + "/" + branchSeg}, candidates...)
		}
		candidates = append(candidates, "refs/heads/"+ref, "refs/remotes/origin/"+ref, project.LocalUpstreamTrackingBase+"/heads/"+ref)
	}
	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		if cand == "" || seen[cand] {
			continue
		}
		seen[cand] = true
		if sha, err := runGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", cand+"^{commit}"); err == nil && strings.TrimSpace(sha) != "" {
			return strings.TrimSpace(sha), nil
		}
	}
	if !strings.HasPrefix(ref, "refs/") {
		if out, err := runGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "for-each-ref", "--format=%(refname) %(objectname)", project.LocalNodeTrackingBase); err == nil {
			prefix := project.LocalNodeTrackingBase + "/"
			var matches []string
			for _, line := range strings.Split(out, "\n") {
				fields := strings.Fields(line)
				if len(fields) != 2 || !strings.HasPrefix(fields[0], prefix) {
					continue
				}
				rest := strings.TrimPrefix(fields[0], prefix)
				if _, sub, ok := strings.Cut(rest, "/"); ok && strings.HasPrefix(sub, "heads/") && strings.TrimPrefix(sub, "heads/") == ref {
					matches = append(matches, fields[1])
				}
			}
			sort.Strings(matches)
			if len(matches) == 1 || (len(matches) > 1 && matches[0] == matches[len(matches)-1]) {
				return matches[0], nil
			}
			if len(matches) > 1 {
				return "", &project.Error{Code: project.ErrCodeInvalidRef, Message: fmt.Sprintf("fromRef %q is ambiguous across multiple nodes; specify <nodeId>/%s or full ref", ref, ref)}
			}
		}
	}
	return "", &project.Error{Code: project.ErrCodeInvalidRef, Message: fmt.Sprintf("fromRef %q could not be resolved in %q", ref, repoRoot)}
}

const projectsContextOpenTag, projectsContextCloseTag, maxBotProjectsContextChars = `<pebble_projects_context kind="reference-data">`, `</pebble_projects_context>`, 3000

func isActiveOrWaitingTaskStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case state.TaskStatusQueued, state.TaskStatusRunning, state.TaskStatusWaiting, state.TaskStatusPausedQuota, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover:
		return true
	default:
		return false
	}
}
func formatBoundedProjectsContext(body string, maxChars int) string {
	if body = strings.TrimSpace(body); body == "" {
		return ""
	}
	if maxChars <= 0 {
		maxChars = maxBotProjectsContextChars
	}
	wrapperOverhead := len(projectsContextOpenTag) + len(projectsContextCloseTag) + 2
	maxBody := maxChars - wrapperOverhead
	if maxBody <= 0 {
		return projectsContextOpenTag + "\n" + projectsContextCloseTag
	}
	if len(body) > maxBody && utf8.RuneCountInString(body) > maxBody {
		const truncNote = "\n... [truncated; run `pebble project list` or `pebble worktree list` for full list]"
		if noteRunes := len(truncNote); maxBody > noteRunes {
			r := []rune(body)
			cut := string(r[:maxBody-noteRunes])
			if idx := strings.LastIndex(cut, "\n"); idx > 0 {
				cut = cut[:idx]
			}
			body = strings.TrimRight(cut, "\n") + truncNote
		} else {
			body = string([]rune(body)[:maxBody])
		}
	}
	var b strings.Builder
	b.Grow(len(projectsContextOpenTag) + len(body) + len(projectsContextCloseTag) + 2)
	b.WriteString(projectsContextOpenTag)
	b.WriteByte('\n')
	b.WriteString(body)
	b.WriteByte('\n')
	b.WriteString(projectsContextCloseTag)
	return b.String()
}
func (h *Hub) BuildBotProjectsContext(botID string) string {
	if h == nil {
		return ""
	}
	botID = strings.TrimSpace(botID)
	var bot config.BotConfig
	var hasBot bool
	if botID != "" {
		bot, hasBot = h.GetBot(botID)
	}
	cfgs := h.snapshotProjectConfigs()
	if len(cfgs) == 0 {
		return ""
	}
	var accessible []project.ProjectConfig
	if !hasBot {
		accessible = cfgs
	} else {
		accessible = make([]project.ProjectConfig, 0, len(cfgs))
		for _, p := range cfgs {
			if bot.CanAccessProject(p.ID) {
				accessible = append(accessible, p)
			}
		}
	}
	if len(accessible) == 0 {
		return ""
	}
	if len(accessible) > 1 {
		sort.Slice(accessible, func(i, j int) bool { return accessible[i].ID < accessible[j].ID })
	}
	localID, localWorkspaces := h.localProjectNodeID(), h.snapshotLocalWorkspaces()
	var knownNodes []node.NodeInfo
	var seenNodes map[string]bool
	meshPeers := h.snapshotMeshPeerWorkspaces()
	if h.nodes != nil {
		knownNodes = h.nodes.List()
		if len(knownNodes) > 1 {
			sort.Slice(knownNodes, func(i, j int) bool { return knownNodes[i].ID < knownNodes[j].ID })
		}
		if len(meshPeers) > 0 && len(knownNodes) > 0 {
			seenNodes = make(map[string]bool, len(knownNodes))
			for i := range knownNodes {
				seenNodes[fastLowerTrimHub(knownNodes[i].ID)] = true
			}
		}
	}
	type mountSummary struct {
		isLocal                   bool
		nodeID, workspaceID, path string
	}
	var mounts []mountSummary
	var b strings.Builder
	b.Grow(len(accessible)*160 + 160)
	b.WriteString("## Projects")
	var quoteBuf [64]byte
	for _, proj := range accessible {
		b.WriteString("\n- ")
		b.WriteString(proj.ID)
		name := strings.TrimSpace(proj.Name)
		hasName := name != "" && name != proj.ID
		defBranch := strings.TrimSpace(proj.DefaultBranch)
		hasBranch := defBranch != ""
		if hasName || hasBranch {
			b.WriteString(" (")
			if hasName {
				b.WriteString("name=")
				b.Write(strconv.AppendQuote(quoteBuf[:0], name))
				if hasBranch {
					b.WriteString(", ")
				}
			}
			if hasBranch {
				b.WriteString("defaultBranch=")
				b.WriteString(defBranch)
			}
			b.WriteByte(')')
		}
		mounts = mounts[:0]
		for _, ws := range localWorkspaces {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			mounts = append(mounts, mountSummary{isLocal: true, nodeID: localID, workspaceID: ws.ID, path: ws.Path})
		}
		for _, n := range knownNodes {
			for _, ws := range n.Workspaces {
				if strings.TrimSpace(ws.ProjectID) != proj.ID {
					continue
				}
				mounts = append(mounts, mountSummary{isLocal: false, nodeID: n.ID, workspaceID: ws.ID, path: ws.Path})
			}
		}
		for _, peer := range meshPeers {
			if seenNodes != nil && seenNodes[fastLowerTrimHub(peer.PeerID)] {
				continue
			}
			for _, ws := range peer.Workspaces {
				if strings.TrimSpace(ws.ProjectID) != proj.ID {
					continue
				}
				mounts = append(mounts, mountSummary{isLocal: false, nodeID: peer.PeerID, workspaceID: ws.ID, path: ws.Path})
			}
		}
		if len(mounts) > 1 {
			sort.Slice(mounts, func(i, j int) bool {
				if mounts[i].isLocal != mounts[j].isLocal {
					return mounts[i].isLocal
				}
				if mounts[i].nodeID != mounts[j].nodeID {
					return mounts[i].nodeID < mounts[j].nodeID
				}
				if mounts[i].workspaceID != mounts[j].workspaceID {
					return mounts[i].workspaceID < mounts[j].workspaceID
				}
				return mounts[i].path < mounts[j].path
			})
		}
		for _, m := range mounts {
			b.WriteString("\n  - node=")
			b.WriteString(m.nodeID)
			if m.isLocal {
				b.WriteString(" [local] path=")
			} else {
				b.WriteString(" [remote] path=")
			}
			b.WriteString(m.path)
		}
	}
	b.WriteString("\nFor live branch, dirty state, or active worktrees, run `pebble project status` or `pebble worktree list`.")
	return formatBoundedProjectsContext(b.String(), maxBotProjectsContextChars)
}
