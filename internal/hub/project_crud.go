package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var ErrProjectNotFound, ErrProjectExists, ErrNodeOffline = errors.New("project not found"), errors.New("project already exists"), errors.New("target node is offline")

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
	lastWIPDigest, pendingWIPDigest                  string
	pendingSince, lastReconcile, lastWIPCheck        time.Time
	fetchQueued                                      bool
	currentBranch                                    string
	dirty                                            bool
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

func (h *Hub) buildProjectMounts(ctx context.Context, proj project.ProjectConfig) []ProjectMountView {
	rawMounts := h.listProjectMounts(proj.ID)
	mounts := make([]ProjectMountView, 0, len(rawMounts))
	for _, m := range rawMounts {
		switch m.Transport {
		case projectNodeLocal:
			lastSync, lastErr, branch, dirty := h.getMountRuntime(proj.ID, m.NodeID, m.Path)
			if b, d, isGit := project.FastProbeBranchAndDirty(ctx, m.Path); isGit {
				branch, dirty = b, d
			}
			mounts = append(mounts, ProjectMountView{
				NodeID:          m.NodeID,
				NodeName:        m.NodeName,
				Online:          true,
				WorkspaceID:     m.WorkspaceID,
				Path:            m.Path,
				CurrentBranch:   branch,
				Dirty:           dirty,
				SyncEnabled:     m.IsSyncEnabled(),
				AutoFastForward: m.AutoFastForward,
				ShadowWIP:       cloneBoolPtrHub(m.ShadowWIP),
				LastSyncAt:      lastSync,
				LastError:       lastErr,
			})
		case projectNodeLegacyWS:
			lastSync, lastErr, branch, dirty := h.getMountRuntime(proj.ID, m.NodeID, m.Path)
			branch = cmp.Or(branch, m.DefaultBranch)
			mounts = append(mounts, ProjectMountView{
				NodeID:          m.NodeID,
				NodeName:        m.NodeName,
				Online:          m.Online,
				WorkspaceID:     m.WorkspaceID,
				Path:            m.Path,
				CurrentBranch:   branch,
				Dirty:           dirty,
				SyncEnabled:     m.IsSyncEnabled(),
				AutoFastForward: m.AutoFastForward,
				ShadowWIP:       cloneBoolPtrHub(m.ShadowWIP),
				LastSyncAt:      lastSync,
				LastError:       lastErr,
			})
		case projectNodeMeshPeer:
			branch := cmp.Or(strings.TrimSpace(m.CurrentBranch), strings.TrimSpace(m.DefaultBranch))
			lastSync, lastErr := m.LastSyncAt, m.LastError
			if lastSync == "" && lastErr == "" {
				rtSync, rtErr, rtBranch, _ := h.getMountRuntime(proj.ID, m.NodeID, m.Path)
				lastSync, lastErr = rtSync, rtErr
				branch = cmp.Or(branch, rtBranch)
			}
			mounts = append(mounts, ProjectMountView{
				NodeID:          m.NodeID,
				NodeName:        m.NodeName,
				Online:          m.Online,
				WorkspaceID:     m.WorkspaceID,
				Path:            m.Path,
				CurrentBranch:   branch,
				Dirty:           m.Dirty,
				SyncEnabled:     m.IsSyncEnabled(),
				AutoFastForward: m.AutoFastForward,
				ShadowWIP:       cloneBoolPtrHub(m.ShadowWIP),
				LastSyncAt:      lastSync,
				LastError:       lastErr,
			})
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
	if err := h.authorizeProjectAccess(ctx, "", ProjectOpList); err != nil {
		return nil, err
	}
	allCfgs := h.snapshotProjectConfigs()
	cfgs := make([]project.ProjectConfig, 0, len(allCfgs))
	for _, p := range allCfgs {
		if h.authorizeProjectAccess(ctx, p.ID, ProjectOpRead) == nil {
			cfgs = append(cfgs, p)
		}
	}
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
	pid := strings.TrimSpace(id)
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpRead); err != nil {
		return nil, err
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	return h.buildProjectView(ctx, proj), nil
}

func (h *Hub) probeMountTarget(ctx context.Context, nodeID, workspaceID, rawPath string) (probe *project.RepoProbe, existingProjectID string, err error) {
	wsID, dir := strings.TrimSpace(workspaceID), strings.TrimSpace(rawPath)
	execNode, err := h.projectNodeExecutor(nodeID)
	if err != nil {
		return nil, "", err
	}
	p, err := execNode.Probe(ctx, node.ProjectProbeArgs{WorkspaceID: wsID, Path: dir})
	if err != nil {
		return nil, "", err
	}
	if p == nil || !p.IsGit {
		return nil, "", &project.Error{Code: project.ErrCodeNotGitRepo, Message: fmt.Sprintf("%q is not a git repository", cmp.Or(dir, wsID)), Err: project.ErrNotGitRepo}
	}
	if execNode.IsLocal() {
		localWS := h.snapshotLocalWorkspaces()
		var matchedWS *config.NodeWorkspaceConfig
		if wsID != "" {
			for i := range localWS {
				if localWS[i].ID == wsID {
					cp := localWS[i]
					matchedWS = &cp
					break
				}
			}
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
	remoteWorkspaces := h.findRemoteNodeWorkspaces(execNode.NodeID())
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
	if mainRoot := project.MainWorktreeRoot(p); mainRoot != "" {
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
	return p, existingProjectID, nil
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
	if err := h.authorizeProjectAccess(ctx, "", ProjectOpCreate); err != nil {
		return nil, err
	}
	id, name, hasInitialMount := strings.TrimSpace(req.ID), strings.TrimSpace(req.Name), req.InitialMount != nil && (strings.TrimSpace(req.InitialMount.Path) != "" || strings.TrimSpace(req.InitialMount.WorkspaceID) != "")
	if id != "" {
		if existingByID, ok := h.findProjectConfig(id); ok {
			if err := h.authorizeProjectAccess(ctx, existingByID.ID, ProjectOpCreate); err != nil {
				return nil, err
			}
		}
	}
	var preProbe *project.RepoProbe
	if hasInitialMount {
		if mountedProj, _, ok := h.resolveProjectForMount(req.InitialMount.NodeID, req.InitialMount.WorkspaceID, req.InitialMount.Path); ok {
			if err := h.authorizeProjectAccess(ctx, mountedProj.ID, ProjectOpCreate); err != nil {
				return nil, err
			}
		}
		probe, mountedProjID, perr := h.probeMountTarget(ctx, req.InitialMount.NodeID, req.InitialMount.WorkspaceID, req.InitialMount.Path)
		if perr != nil {
			return nil, perr
		}
		if preProbe = probe; mountedProjID != "" {
			if existingProj, ok := h.findProjectConfig(mountedProjID); ok {
				if err := h.authorizeProjectAccess(ctx, existingProj.ID, ProjectOpCreate); err != nil {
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
				if err := h.authorizeProjectAccess(ctx, existingByID.ID, ProjectOpCreate); err != nil {
					return nil, err
				}
				if existingByID.RootCommit != "" && probe.HasRootCommits() && !probe.MatchesRootCommit(existingByID.RootCommit) {
					return nil, &project.Error{Code: project.ErrCodeRootCommitMismatch, Message: fmt.Sprintf("repository root commit %s does not match existing project %q root commit %s", probe.RootCommit, existingByID.ID, existingByID.RootCommit), Err: project.ErrRootCommitMismatch}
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
			if err := h.authorizeProjectAccess(ctx, matchedProj.ID, ProjectOpCreate); err != nil {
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
		if err := h.authorizeProjectAccess(ctx, id, ProjectOpCreate); err != nil {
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
			_ = h.removeProjectInternal(ctx, proj.ID, true)
			return nil, attachErr
		}
	}
	h.SyncPortableMetaSnapshotForProject(proj.ID)
	h.notifyLocalSyncChange("portable", "")
	h.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: proj.ID, Action: "created"}})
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
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpUpdate); err != nil {
		return nil, err
	}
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
	h.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: pid, Action: "updated"}})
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
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpDelete); err != nil {
		return err
	}
	return h.removeProjectInternal(ctx, pid, deleteMirror)
}

func (h *Hub) removeProjectInternal(_ context.Context, pid string, deleteMirror bool) error {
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
	h.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: pid, Action: "deleted"}})
	return nil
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
	pid := strings.TrimSpace(id)
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpAttach); err != nil {
		return nil, err
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	if err := project.ValidateAutoFastForward(req.AutoFastForward); err != nil {
		return nil, err
	}
	execNode, err := h.projectNodeExecutor(req.NodeID)
	if err != nil {
		return nil, err
	}
	if !execNode.IsLocal() && proj.Relay.EffectiveMode() == project.RelayModeHubMirror && h.mirrors != nil {
		if _, err := h.mirrors.EnsureMirror(ctx, proj.ID); err != nil {
			return nil, err
		}
		h.invalidateMirrorDigest(proj.ID)
	}
	attachArgs := node.ProjectAttachArgs{
		ProjectID:       proj.ID,
		WorkspaceID:     strings.TrimSpace(req.WorkspaceID),
		Path:            strings.TrimSpace(req.Path),
		RemoteName:      project.DefaultRemoteName,
		RelayMode:       proj.Relay.EffectiveMode(),
		RelayURL:        proj.Relay.URL,
		RefNamespace:    proj.Relay.EffectiveRefNamespace(),
		CredEnvVar:      proj.Relay.CredEnvVar,
		ExpectedRoot:    proj.RootCommit,
		SyncEnabled:     req.SyncEnabled,
		AutoFastForward: strings.ToLower(strings.TrimSpace(req.AutoFastForward)),
		ShadowWIP:       req.ShadowWIP,
	}
	attachResp, err := execNode.Attach(ctx, attachArgs)
	if err != nil {
		return nil, err
	}
	alreadyMounted := attachResp.Deduplicated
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
	if !execNode.IsLocal() {
		h.upsertMeshPeerAttachedWorkspace(execNode.NodeID(), cluster.PeerWorkspace{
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
	}
	shadowWIP := proj.Sync.ShadowWIP
	if req.ShadowWIP != nil {
		shadowWIP = *req.ShadowWIP
	}
	swUntracked := proj.Sync.IsShadowWIPUntracked()
	_, syncErr := execNode.Sync(ctx, node.ProjectSyncArgs{
		ProjectID:          proj.ID,
		WorkspaceID:        attachResp.WorkspaceID,
		Path:               wsPath,
		Direction:          "push",
		RemoteName:         project.DefaultRemoteName,
		RelayMode:          proj.Relay.EffectiveMode(),
		RelayURL:           proj.Relay.URL,
		RefNamespace:       proj.Relay.EffectiveRefNamespace(),
		CredEnvVar:         proj.Relay.CredEnvVar,
		ShadowWIP:          &shadowWIP,
		ShadowWIPUntracked: &swUntracked,
		ExpectedRoot:       proj.RootCommit,
	})
	h.recordMountSync(proj.ID, execNode.NodeID(), wsPath, branch, dirty, syncErr)
	h.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: proj.ID, Action: "attached"}})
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
	pid := strings.TrimSpace(id)
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpCheckout); err != nil {
		return nil, err
	}
	proj, ok := h.findProjectConfig(pid)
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
	execNode, err := h.projectNodeExecutor(req.NodeID)
	if err != nil {
		return nil, err
	}
	if !execNode.IsLocal() && proj.Relay.EffectiveMode() == project.RelayModeHubMirror && h.mirrors != nil {
		if _, err := h.mirrors.EnsureMirror(ctx, proj.ID); err != nil {
			return nil, err
		}
		h.invalidateMirrorDigest(proj.ID)
	}
	out, err := execNode.Checkout(ctx, node.ProjectCheckoutArgs{
		ProjectID:         proj.ID,
		TargetDir:         targetDir,
		WorkspaceName:     strings.TrimSpace(req.WorkspaceName),
		UpstreamURL:       upstreamURL,
		UpstreamCredEnv:   upstreamCred,
		AllowUpstream:     req.AllowUpstream,
		RelayMode:         proj.Relay.EffectiveMode(),
		RelayURL:          proj.Relay.URL,
		RefNamespace:      proj.Relay.EffectiveRefNamespace(),
		RelayCredEnv:      proj.Relay.CredEnvVar,
		FromRef:           strings.TrimSpace(req.FromRef),
		Branch:            strings.TrimSpace(req.Branch),
		ExpectedRoot:      proj.RootCommit,
		RegisterWorkspace: req.RegisterWorkspace,
	})
	if err != nil {
		return nil, err
	}
	if execNode.IsLocal() {
		if out.Checkout != nil && out.Checkout.RootCommit != "" && proj.RootCommit == "" {
			_ = h.updateProjectMetadataFromProbe(proj.ID, &project.RepoProbe{IsGit: true, RootCommit: out.Checkout.RootCommit, DefaultBranch: out.Checkout.CurrentBranch})
		}
		h.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: proj.ID, Action: "checked_out"}})
		h.wakeProjectSyncLoop()
		return &ProjectCheckoutResponse{CheckoutResult: *out.Checkout, WorkspaceID: out.WorkspaceID, NodeID: execNode.NodeID()}, nil
	}
	if req.RegisterWorkspace == nil || *req.RegisterWorkspace {
		wsName := cmp.Or(strings.TrimSpace(req.WorkspaceName), filepath.Base(out.Checkout.TargetDir))
		h.upsertMeshPeerAttachedWorkspace(execNode.NodeID(), cluster.PeerWorkspace{
			ID:            out.WorkspaceID,
			Name:          wsName,
			Path:          out.Checkout.TargetDir,
			ProjectID:     proj.ID,
			DefaultBranch: out.Checkout.CurrentBranch,
			CurrentBranch: out.Checkout.CurrentBranch,
		})
	}
	h.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: proj.ID, Action: "checked_out"}})
	return &ProjectCheckoutResponse{CheckoutResult: *out.Checkout, WorkspaceID: out.WorkspaceID, NodeID: execNode.NodeID()}, nil
}

func (h *Hub) SyncProject(ctx context.Context, id string, req ProjectSyncRequest) (*ProjectSyncResponse, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	pid := strings.TrimSpace(id)
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpSync); err != nil {
		return nil, err
	}
	proj, ok := h.findProjectConfig(pid)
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
	matchFilterKey := func(nodeID, nodeName string, isLocal bool) (string, bool) {
		if !hasFilter {
			return nodeID, true
		}
		if isLocal {
			if wantLocalExplicit {
				return localNodeID, true
			}
			return "", false
		}
		if filterNodes[nodeID] {
			return nodeID, true
		}
		for fid := range filterNodes {
			if strings.EqualFold(fid, nodeID) || (nodeName != "" && strings.EqualFold(fid, nodeName)) {
				return fid, true
			}
		}
		return "", false
	}
	type syncTarget struct {
		isLocal                    bool
		nodeID, wsID, path, autoFF string
		shadowWIP                  bool
	}
	var targets []syncTarget
	matchedFilter := make(map[string]bool)
	for _, m := range h.listProjectMounts(proj.ID) {
		fKey, matched := matchFilterKey(m.NodeID, m.NodeName, m.IsLocal)
		if !matched {
			continue
		}
		if !hasFilter && (!m.Online || !m.IsSyncEnabled() || (!m.IsLocal && !m.Permits(node.PermFiles))) {
			continue
		}
		matchedFilter[fKey] = true
		if !m.IsLocal && !m.Online {
			resp.Nodes = append(resp.Nodes, ProjectNodeSyncResult{NodeID: m.NodeID, OK: false, Error: ErrNodeOffline.Error()})
			continue
		}
		autoFF := strings.ToLower(strings.TrimSpace(req.AutoFastForward))
		if autoFF == "" {
			autoFF = strings.ToLower(strings.TrimSpace(m.AutoFastForward))
		}
		if autoFF == "" {
			autoFF = proj.Sync.EffectiveAutoFastForward()
		}
		sw := proj.Sync.ShadowWIP
		if m.ShadowWIP != nil {
			sw = *m.ShadowWIP
		}
		targets = append(targets, syncTarget{isLocal: m.IsLocal, nodeID: m.NodeID, wsID: m.WorkspaceID, path: m.Path, autoFF: autoFF, shadowWIP: sw})
	}
	if hasFilter {
		for nid := range filterNodes {
			if !matchedFilter[nid] {
				resp.Nodes = append(resp.Nodes, ProjectNodeSyncResult{NodeID: nid, OK: false, Error: fmt.Sprintf("project %q is not mounted on node %q", proj.ID, nid)})
			}
		}
	}
	resultByIdx := make([]ProjectNodeSyncResult, len(targets))
	execByIdx := make([]ProjectNodeExecutor, len(targets))
	for i, t := range targets {
		resultByIdx[i] = ProjectNodeSyncResult{NodeID: t.nodeID, OK: true}
		if t.isLocal {
			if _, _, err := h.localRelayURLForProject(ctx, proj); err != nil {
				return nil, err
			}
			execByIdx[i] = h.localProjectExecutor(false)
		} else if ex, err := h.projectNodeExecutor(t.nodeID); err == nil {
			execByIdx[i] = ex
		} else {
			resultByIdx[i].OK, resultByIdx[i].Error = false, err.Error()
		}
	}
	swUntracked := proj.Sync.IsShadowWIPUntracked()
	if direction == "push" || direction == "both" {
		for i, t := range targets {
			if execByIdx[i] == nil {
				continue
			}
			sw := t.shadowWIP
			sr, err := execByIdx[i].Sync(ctx, node.ProjectSyncArgs{
				ProjectID:          proj.ID,
				WorkspaceID:        t.wsID,
				Path:               t.path,
				Direction:          "push",
				RemoteName:         project.DefaultRemoteName,
				RelayMode:          proj.Relay.EffectiveMode(),
				RelayURL:           proj.Relay.URL,
				RefNamespace:       proj.Relay.EffectiveRefNamespace(),
				CredEnvVar:         proj.Relay.CredEnvVar,
				ShadowWIP:          &sw,
				ShadowWIPUntracked: &swUntracked,
				ExpectedRoot:       proj.RootCommit,
			})
			if err != nil {
				resultByIdx[i].OK, resultByIdx[i].Error = false, err.Error()
				if !t.isLocal {
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, err)
				}
				continue
			}
			if sr != nil {
				resultByIdx[i].Push = sr.Push
			}
			if !t.isLocal {
				h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, nil)
			}
		}
	}
	if direction == "fetch" || direction == "both" {
		for i, t := range targets {
			if execByIdx[i] == nil {
				continue
			}
			sr, err := execByIdx[i].Sync(ctx, node.ProjectSyncArgs{
				ProjectID:       proj.ID,
				WorkspaceID:     t.wsID,
				Path:            t.path,
				Direction:       "fetch",
				RemoteName:      project.DefaultRemoteName,
				RelayMode:       proj.Relay.EffectiveMode(),
				RelayURL:        proj.Relay.URL,
				RefNamespace:    proj.Relay.EffectiveRefNamespace(),
				CredEnvVar:      proj.Relay.CredEnvVar,
				AutoFastForward: t.autoFF,
				ExpectedRoot:    proj.RootCommit,
			})
			if err != nil {
				resultByIdx[i].OK = false
				if resultByIdx[i].Error != "" {
					resultByIdx[i].Error += "; " + err.Error()
				} else {
					resultByIdx[i].Error = err.Error()
				}
				if !t.isLocal {
					h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, err)
				}
				continue
			}
			if sr != nil {
				resultByIdx[i].Fetch = sr.Fetch
			}
			if !t.isLocal && resultByIdx[i].OK {
				h.recordMountSync(proj.ID, t.nodeID, t.path, "", false, nil)
			}
		}
	}
	resp.Nodes = append(resp.Nodes, resultByIdx...)
	h.broadcast(Event{Type: "project_synced", Payload: map[string]any{"projectId": proj.ID, "source": "sync", "updatedAt": time.Now().UTC().Format(time.RFC3339)}})
	h.checkProjectDivergenceAsync(proj)
	return resp, nil
}

func (h *Hub) GetProjectStatus(ctx context.Context, id string) (*project.MirrorStatus, error) {
	pid := strings.TrimSpace(id)
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpRead); err != nil {
		return nil, err
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	return h.inspectProjectMirror(ctx, proj)
}

func (h *Hub) GetProjectLog(ctx context.Context, id, ref string, limit int) ([]project.CommitInfo, string, error) {
	pid := strings.TrimSpace(id)
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpRead); err != nil {
		return nil, "", err
	}
	proj, ok := h.findProjectConfig(pid)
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
	pid := strings.TrimSpace(id)
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpRead); err != nil {
		return nil, err
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", id, ErrProjectNotFound)
	}
	if h.mirrors == nil {
		return nil, errors.New("mirror manager unavailable")
	}
	return h.mirrors.DiffRefs(ctx, proj.ID, fromRef, toRef, maxBytes)
}
