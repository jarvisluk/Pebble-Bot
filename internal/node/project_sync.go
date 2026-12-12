package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bot-hub/internal/project"
)

const (
	defaultNodeProjectPollInterval      = 1 * time.Second
	defaultNodeProjectDebounce          = 3 * time.Second
	defaultNodeProjectReconcileInterval = 300 * time.Second
)

type nodeProjectRelayMeta struct {
	RelayMode       string
	RelayURL        string
	RefNamespace    string
	CredEnvVar      string
	AutoPush        *bool
	AutoFetch       *bool
	IntervalSec     int
	ShadowWIP       *bool
	AutoFastForward string
	ExpectedRoot    string
}

func (m nodeProjectRelayMeta) effectiveMode() string {
	if strings.EqualFold(strings.TrimSpace(m.RelayMode), project.RelayModeExternal) {
		return project.RelayModeExternal
	}
	return project.RelayModeHubMirror
}

func (m nodeProjectRelayMeta) effectiveRefNamespace() string {
	ns, err := project.NormalizeRefNamespace(m.RefNamespace)
	if err != nil {
		return project.DefaultRefNamespace
	}
	return ns
}

func (m nodeProjectRelayMeta) isAutoPush() bool {
	return m.AutoPush == nil || *m.AutoPush
}

func (m nodeProjectRelayMeta) isAutoFetch() bool {
	return m.AutoFetch == nil || *m.AutoFetch
}

type nodeWorkspaceSyncState struct {
	lastDigest    string
	pendingDigest string
	pendingSince  time.Time
	lastReconcile time.Time
	fetchQueued   bool
}

type ProjectProbeArgs struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Path        string `json:"path,omitempty"`
}

type ProjectContextArgs struct {
	ProjectID   string `json:"projectId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Path        string `json:"path,omitempty"`
	MaxChars    int    `json:"maxChars,omitempty"`
}

type ProjectAttachArgs struct {
	ProjectID       string `json:"projectId"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Path            string `json:"path,omitempty"`
	RemoteName      string `json:"remoteName,omitempty"`
	RelayMode       string `json:"relayMode,omitempty"`
	RelayURL        string `json:"relayUrl,omitempty"`
	RefNamespace    string `json:"refNamespace,omitempty"`
	CredEnvVar      string `json:"credEnvVar,omitempty"`
	ExpectedRoot    string `json:"expectedRoot,omitempty"`
	SyncEnabled     *bool  `json:"syncEnabled,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
}

type ProjectAttachResponse struct {
	Attached     bool               `json:"attached"`
	Deduplicated bool               `json:"deduplicated,omitempty"`
	Probe        *project.RepoProbe `json:"probe"`
	WorkspaceID  string             `json:"workspaceId"`
}

type ProjectSyncArgs struct {
	ProjectID       string `json:"projectId"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Path            string `json:"path,omitempty"`
	Direction       string `json:"direction,omitempty"`
	RemoteName      string `json:"remoteName,omitempty"`
	RelayMode       string `json:"relayMode,omitempty"`
	RelayURL        string `json:"relayUrl,omitempty"`
	RefNamespace    string `json:"refNamespace,omitempty"`
	CredEnvVar      string `json:"credEnvVar,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ExpectedRoot    string `json:"expectedRoot,omitempty"`
}

type ProjectSyncResponse struct {
	Push  *project.PushResult  `json:"push,omitempty"`
	Fetch *project.FetchResult `json:"fetch,omitempty"`
}

type ProjectCheckoutArgs struct {
	ProjectID         string `json:"projectId"`
	TargetDir         string `json:"targetDir"`
	WorkspaceName     string `json:"workspaceName,omitempty"`
	UpstreamURL       string `json:"upstreamUrl,omitempty"`
	UpstreamCredEnv   string `json:"upstreamCredEnv,omitempty"`
	AllowUpstream     *bool  `json:"allowUpstream,omitempty"`
	RelayMode         string `json:"relayMode,omitempty"`
	RelayURL          string `json:"relayUrl,omitempty"`
	RefNamespace      string `json:"refNamespace,omitempty"`
	RelayCredEnv      string `json:"relayCredEnv,omitempty"`
	FromRef           string `json:"fromRef,omitempty"`
	Branch            string `json:"branch,omitempty"`
	ExpectedRoot      string `json:"expectedRoot,omitempty"`
	RegisterWorkspace *bool  `json:"registerWorkspace,omitempty"`
}

type ProjectCheckoutResponse struct {
	Checkout    *project.CheckoutResult `json:"checkout"`
	WorkspaceID string                  `json:"workspaceId,omitempty"`
}

func projectErrorResult(err error) Result {
	if err == nil {
		return Result{OK: true}
	}
	res := Result{
		OK:    false,
		Error: err.Error(),
	}
	if code := project.ErrorCode(err); code != "" {
		if b, merr := json.Marshal(map[string]string{
			"code":  code,
			"error": err.Error(),
		}); merr == nil {
			res.Output = string(b)
		}
	}
	return res
}

func (a *Agent) isConnected() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.connected
}

func (a *Agent) currentToken() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token
}

func (a *Agent) wakeProjectSync() {
	if a.projSyncWake == nil {
		return
	}
	select {
	case a.projSyncWake <- struct{}{}:
	default:
	}
}

func (a *Agent) projectRelayURLAndAuth(projectID, relayMode, relayURL, credEnvVar string) (remoteURL, bearerToken, effectiveCredEnv string, err error) {
	mode := strings.ToLower(strings.TrimSpace(relayMode))
	if mode == project.RelayModeExternal {
		u := strings.TrimSpace(relayURL)
		if u == "" {
			return "", "", "", &project.Error{
				Code:    project.ErrCodeInvalidRemoteURL,
				Message: "relayUrl is required when relayMode is external",
			}
		}
		if err := project.ValidateRemoteURL(u); err != nil {
			return "", "", "", err
		}
		if err := project.ValidateCredEnvVar(credEnvVar); err != nil {
			return "", "", "", err
		}
		return u, "", strings.TrimSpace(credEnvVar), nil
	}
	if err := project.ValidateProjectID(projectID); err != nil {
		return "", "", "", err
	}
	base := strings.TrimRight(strings.TrimSpace(a.baseURL), "/")
	if base == "" {
		return "", "", "", errors.New("node hub baseURL is not configured")
	}
	return base + "/api/git/" + projectID + ".git", a.currentToken(), "", nil
}

func (a *Agent) resolveProjectDir(projectID, workspaceID, rawPath string) (string, *NodeWorkspace, error) {
	workspaces := a.snapshotWorkspaces()
	wsID := strings.TrimSpace(workspaceID)
	pid := strings.TrimSpace(projectID)
	p := strings.TrimSpace(rawPath)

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
			return "", nil, fmt.Errorf("workspace %q not found on node", wsID)
		}
	}
	if p != "" {
		if hasDotDotSegment(p) {
			return "", nil, fmt.Errorf("path %q contains invalid path traversal segment", rawPath)
		}
		expanded := expandHome(p, a.homeDir)
		if !filepath.IsAbs(expanded) {
			return "", nil, fmt.Errorf("path %q must be an absolute path", rawPath)
		}
		clean := filepath.Clean(expanded)
		canon := canonicalNodePath(clean)
		for i := range workspaces {
			if canonicalNodePath(workspaces[i].Path) == canon {
				ws := workspaces[i]
				return ws.Path, &ws, nil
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
	return "", nil, errors.New("workspaceId or path is required")
}

func (a *Agent) upsertBoundWorkspace(ws NodeWorkspace) NodeWorkspace {
	a.mu.Lock()
	existing := cloneNodeWorkspaces(a.workspaces)
	targetCanon := canonicalNodePath(ws.Path)
	matched := -1
	for i := range existing {
		if (ws.ID != "" && existing[i].ID == ws.ID) || (targetCanon != "" && canonicalNodePath(existing[i].Path) == targetCanon) {
			matched = i
			break
		}
	}
	if matched >= 0 {
		if ws.ID == "" {
			ws.ID = existing[matched].ID
		}
		if ws.Name == "" {
			ws.Name = existing[matched].Name
		}
		existing[matched] = cloneNodeWorkspace(ws)
	} else {
		existing = append(existing, cloneNodeWorkspace(ws))
	}
	norm := NormalizeWorkspaces(existing, a.homeDir)
	a.workspaces = norm
	connected := a.connected
	var result NodeWorkspace
	for _, item := range norm {
		if (ws.ID != "" && item.ID == ws.ID) || (targetCanon != "" && canonicalNodePath(item.Path) == targetCanon) {
			result = cloneNodeWorkspace(item)
			break
		}
	}
	a.mu.Unlock()

	a.wakeProjectSync()
	if connected {
		a.pushLiveHello()
	}
	if a.onWorkspacesChanged != nil {
		go a.onWorkspacesChanged(cloneNodeWorkspaces(norm))
	}
	return result
}

func (a *Agent) updateProjectRelayMeta(projectID string, update func(m *nodeProjectRelayMeta)) {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return
	}
	a.projSyncMu.Lock()
	if a.projRelays == nil {
		a.projRelays = make(map[string]nodeProjectRelayMeta)
	}
	m := a.projRelays[pid]
	update(&m)
	a.projRelays[pid] = m
	a.projSyncMu.Unlock()
}

func (a *Agent) relayMetaFor(projectID string) nodeProjectRelayMeta {
	a.projSyncMu.Lock()
	defer a.projSyncMu.Unlock()
	return a.projRelays[strings.TrimSpace(projectID)]
}

func (a *Agent) rpcProjectProbe(ctx context.Context, raw json.RawMessage) Result {
	var args ProjectProbeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid project_probe args"}
	}
	dir, _, err := a.resolveProjectDir("", args.WorkspaceID, args.Path)
	if err != nil {
		return projectErrorResult(err)
	}
	probe, err := project.ProbeRepo(ctx, dir)
	if err != nil {
		return projectErrorResult(err)
	}
	b, err := json.Marshal(probe)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(b)}
}

func (a *Agent) rpcProjectContext(ctx context.Context, raw json.RawMessage) Result {
	var args ProjectContextArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return Result{OK: false, Error: "invalid project_context args"}
		}
	}
	dir, ws, err := a.resolveProjectDir(args.ProjectID, args.WorkspaceID, args.Path)
	if err != nil {
		return projectErrorResult(err)
	}
	opts := project.ContextOptions{
		ProjectID: strings.TrimSpace(args.ProjectID),
		NodeID:    a.nodeID,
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
		return projectErrorResult(err)
	}
	pctx.Source = project.ContextSourceNode
	b, err := json.Marshal(pctx)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(b)}
}

func (a *Agent) rpcProjectAttach(ctx context.Context, raw json.RawMessage) Result {
	var args ProjectAttachArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid project_attach args"}
	}
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return projectErrorResult(err)
	}
	dir, existingWS, err := a.resolveProjectDir("", args.WorkspaceID, args.Path)
	if err != nil {
		return projectErrorResult(err)
	}

	probe, err := project.ProbeRepo(ctx, dir)
	if err != nil {
		return projectErrorResult(err)
	}
	if !probe.IsGit {
		return projectErrorResult(&project.Error{
			Code:    project.ErrCodeNotGitRepo,
			Message: fmt.Sprintf("%q is not a git repository", dir),
			Err:     project.ErrNotGitRepo,
		})
	}

	workspaces := a.snapshotWorkspaces()
	repoCanon := canonicalNodePath(probe.RepoRoot)
	if mainRoot := project.MainWorktreeRoot(probe); mainRoot != "" {
		mainCanon := canonicalNodePath(mainRoot)
		for i := range workspaces {
			if canonicalNodePath(workspaces[i].Path) == mainCanon {
				if mainProbe, merr := project.ProbeRepo(ctx, mainRoot); merr == nil && mainProbe != nil && mainProbe.IsGit {
					probe = mainProbe
					repoCanon = canonicalNodePath(probe.RepoRoot)
				}
				wsCopy := workspaces[i]
				existingWS = &wsCopy
				break
			}
		}
	}
	if existingWS == nil {
		for i := range workspaces {
			if canonicalNodePath(workspaces[i].Path) == repoCanon {
				wsCopy := workspaces[i]
				existingWS = &wsCopy
				break
			}
		}
	}
	if existingWS != nil && strings.TrimSpace(existingWS.ProjectID) != "" && strings.TrimSpace(existingWS.ProjectID) != projectID {
		return projectErrorResult(&project.Error{
			Code:    project.ErrCodeMountConflict,
			Message: fmt.Sprintf("directory %q is already mounted to project %q (workspace %q)", existingWS.Path, existingWS.ProjectID, existingWS.ID),
			Err:     project.ErrMountConflict,
		})
	}
	if expected := strings.TrimSpace(args.ExpectedRoot); expected != "" {
		if err := project.ValidateRootCommit(expected); err != nil {
			return projectErrorResult(err)
		}
		if probe.RootCommit != "" && !strings.EqualFold(probe.RootCommit, expected) {
			return projectErrorResult(&project.Error{
				Code:    project.ErrCodeRootCommitMismatch,
				Message: fmt.Sprintf("repository root commit %s does not match project root commit %s", probe.RootCommit, expected),
				Err:     project.ErrRootCommitMismatch,
			})
		}
	}
	for _, other := range workspaces {
		if strings.TrimSpace(other.ProjectID) != projectID {
			continue
		}
		if canonicalNodePath(other.Path) == repoCanon {
			continue
		}
		if info, serr := os.Stat(other.Path); serr == nil && info.IsDir() {
			return projectErrorResult(&project.Error{
				Code:    project.ErrCodeNodeAlreadyMounted,
				Message: fmt.Sprintf("project %q is already mounted on this node at %q (workspace %q)", projectID, other.Path, other.ID),
				Err:     project.ErrNodeAlreadyMounted,
			})
		}
	}
	alreadyMounted := existingWS != nil && strings.TrimSpace(existingWS.ProjectID) == projectID

	remoteURL, _, _, err := a.projectRelayURLAndAuth(projectID, args.RelayMode, args.RelayURL, args.CredEnvVar)
	if err != nil {
		return projectErrorResult(err)
	}
	remoteName := strings.TrimSpace(args.RemoteName)
	if remoteName == "" {
		remoteName = project.DefaultRemoteName
	}
	if err := project.EnsureSyncRemote(ctx, probe.RepoRoot, remoteName, remoteURL); err != nil {
		return projectErrorResult(err)
	}

	a.updateProjectRelayMeta(projectID, func(m *nodeProjectRelayMeta) {
		if strings.TrimSpace(args.RelayMode) != "" {
			m.RelayMode = strings.TrimSpace(args.RelayMode)
		}
		if strings.TrimSpace(args.RelayURL) != "" || m.effectiveMode() == project.RelayModeHubMirror {
			m.RelayURL = strings.TrimSpace(args.RelayURL)
		}
		if strings.TrimSpace(args.RefNamespace) != "" {
			m.RefNamespace = strings.TrimSpace(args.RefNamespace)
		}
		if strings.TrimSpace(args.CredEnvVar) != "" || m.effectiveMode() == project.RelayModeHubMirror {
			m.CredEnvVar = strings.TrimSpace(args.CredEnvVar)
		}
		if strings.TrimSpace(args.ExpectedRoot) != "" {
			m.ExpectedRoot = strings.TrimSpace(args.ExpectedRoot)
		} else if probe.RootCommit != "" {
			m.ExpectedRoot = probe.RootCommit
		}
	})

	ws := NodeWorkspace{
		Path:            probe.RepoRoot,
		IsGit:           true,
		DefaultBranch:   probe.DefaultBranch,
		ProjectID:       projectID,
		SyncEnabled:     cloneBoolPtr(args.SyncEnabled),
		AutoFastForward: strings.ToLower(strings.TrimSpace(args.AutoFastForward)),
		ShadowWIP:       cloneBoolPtr(args.ShadowWIP),
		RootCommit:      probe.RootCommit,
		CanonicalOrigin: probe.CanonicalOrigin,
		UpstreamURL:     probe.OriginURL,
	}
	if existingWS != nil {
		ws.ID = existingWS.ID
		ws.Name = existingWS.Name
		if alreadyMounted {
			if ws.SyncEnabled == nil {
				ws.SyncEnabled = cloneBoolPtr(existingWS.SyncEnabled)
			}
			if ws.AutoFastForward == "" {
				ws.AutoFastForward = strings.ToLower(strings.TrimSpace(existingWS.AutoFastForward))
			}
			if ws.ShadowWIP == nil {
				ws.ShadowWIP = cloneBoolPtr(existingWS.ShadowWIP)
			}
		}
	} else {
		ws.ID = strings.TrimSpace(args.WorkspaceID)
		ws.Name = filepath.Base(probe.RepoRoot)
	}
	saved := a.upsertBoundWorkspace(ws)

	resp := ProjectAttachResponse{
		Attached:     true,
		Deduplicated: alreadyMounted,
		Probe:        probe,
		WorkspaceID:  saved.ID,
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(b)}
}

func (a *Agent) rpcProjectSync(ctx context.Context, raw json.RawMessage) Result {
	var args ProjectSyncArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid project_sync args"}
	}
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return projectErrorResult(err)
	}
	dir, ws, err := a.resolveProjectDir(projectID, args.WorkspaceID, args.Path)
	if err != nil {
		return projectErrorResult(err)
	}

	relayMode := strings.TrimSpace(args.RelayMode)
	relayURL := strings.TrimSpace(args.RelayURL)
	refNS := strings.TrimSpace(args.RefNamespace)
	credEnv := strings.TrimSpace(args.CredEnvVar)
	if relayMode == "" {
		meta := a.relayMetaFor(projectID)
		relayMode = meta.effectiveMode()
		if relayURL == "" {
			relayURL = meta.RelayURL
		}
		if refNS == "" {
			refNS = meta.effectiveRefNamespace()
		}
		if credEnv == "" {
			credEnv = meta.CredEnvVar
		}
	}

	a.updateProjectRelayMeta(projectID, func(m *nodeProjectRelayMeta) {
		m.RelayMode = relayMode
		m.RelayURL = relayURL
		if refNS != "" {
			m.RefNamespace = refNS
		}
		m.CredEnvVar = credEnv
		if args.ExpectedRoot != "" {
			m.ExpectedRoot = strings.TrimSpace(args.ExpectedRoot)
		}
		if args.AutoFastForward != "" {
			m.AutoFastForward = strings.ToLower(strings.TrimSpace(args.AutoFastForward))
		}
		if args.ShadowWIP != nil {
			m.ShadowWIP = cloneBoolPtr(args.ShadowWIP)
		}
	})

	remoteURL, bearerToken, effectiveCred, err := a.projectRelayURLAndAuth(projectID, relayMode, relayURL, credEnv)
	if err != nil {
		return projectErrorResult(err)
	}

	direction := strings.ToLower(strings.TrimSpace(args.Direction))
	if direction == "" {
		direction = "both"
	}
	if direction != "both" && direction != "push" && direction != "fetch" {
		return projectErrorResult(&project.Error{
			Code:    project.ErrCodeInvalidConfig,
			Message: fmt.Sprintf("invalid sync direction %q (expected both, push, or fetch)", args.Direction),
		})
	}

	remoteName := strings.TrimSpace(args.RemoteName)
	if remoteName == "" {
		remoteName = project.DefaultRemoteName
	}

	shadowWIP := false
	if args.ShadowWIP != nil {
		shadowWIP = *args.ShadowWIP
	} else if ws != nil && ws.ShadowWIP != nil {
		shadowWIP = *ws.ShadowWIP
	} else {
		meta := a.relayMetaFor(projectID)
		if meta.ShadowWIP != nil {
			shadowWIP = *meta.ShadowWIP
		}
	}
	autoFF := strings.ToLower(strings.TrimSpace(args.AutoFastForward))
	if autoFF == "" && ws != nil {
		autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
	}
	if autoFF == "" {
		meta := a.relayMetaFor(projectID)
		autoFF = strings.ToLower(strings.TrimSpace(meta.AutoFastForward))
	}

	var resp ProjectSyncResponse
	if direction == "push" || direction == "both" {
		pushRes, perr := project.PushNodeRefs(ctx, project.PushOptions{
			Dir:          dir,
			NodeID:       a.nodeID,
			RemoteName:   remoteName,
			RemoteURL:    remoteURL,
			RefNamespace: refNS,
			BearerToken:  bearerToken,
			CredEnvVar:   effectiveCred,
			ShadowWIP:    shadowWIP,
			ExpectedRoot: strings.TrimSpace(args.ExpectedRoot),
		})
		if perr != nil {
			return projectErrorResult(perr)
		}
		resp.Push = pushRes
		if pushRes != nil && pushRes.RefsDigest != "" && !pushRes.Deferred {
			a.recordWorkspaceDigest(projectID, dir, pushRes.RefsDigest)
		}
		if pushRes != nil && pushRes.Pushed && strings.EqualFold(relayMode, project.RelayModeExternal) {
			wsID := args.WorkspaceID
			if wsID == "" && ws != nil {
				wsID = ws.ID
			}
			a.emitExternalProjectPushed(projectID, wsID, pushRes)
		}
	}

	if direction == "fetch" || direction == "both" {
		fetchRes, ferr := project.FetchNodeRefs(ctx, project.FetchOptions{
			Dir:             dir,
			SelfNodeID:      a.nodeID,
			RemoteName:      remoteName,
			RemoteURL:       remoteURL,
			RefNamespace:    refNS,
			BearerToken:     bearerToken,
			CredEnvVar:      effectiveCred,
			AutoFastForward: autoFF,
		})
		if ferr != nil {
			return projectErrorResult(ferr)
		}
		resp.Fetch = fetchRes
	}

	b, err := json.Marshal(resp)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(b)}
}

func (a *Agent) rpcProjectCheckout(ctx context.Context, raw json.RawMessage) Result {
	var args ProjectCheckoutArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid project_checkout args"}
	}
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return projectErrorResult(err)
	}
	targetDir := strings.TrimSpace(args.TargetDir)
	if targetDir == "" {
		return projectErrorResult(&project.Error{
			Code:    project.ErrCodeCheckoutFailed,
			Message: "targetDir is required",
		})
	}
	if hasDotDotSegment(targetDir) {
		return projectErrorResult(&project.Error{
			Code:    project.ErrCodeCheckoutFailed,
			Message: fmt.Sprintf("targetDir %q contains invalid path traversal segment", targetDir),
		})
	}
	expandedTarget := expandHome(targetDir, a.homeDir)
	if !filepath.IsAbs(expandedTarget) {
		return projectErrorResult(&project.Error{
			Code:    project.ErrCodeCheckoutFailed,
			Message: fmt.Sprintf("targetDir %q must be an absolute path", targetDir),
		})
	}

	relayURL, bearerToken, relayCredEnv, err := a.projectRelayURLAndAuth(projectID, args.RelayMode, args.RelayURL, args.RelayCredEnv)
	if err != nil {
		return projectErrorResult(err)
	}

	res, err := project.CheckoutProject(ctx, project.CheckoutOptions{
		TargetDir:       expandedTarget,
		UpstreamURL:     strings.TrimSpace(args.UpstreamURL),
		UpstreamCredEnv: strings.TrimSpace(args.UpstreamCredEnv),
		AllowUpstream:   args.AllowUpstream,
		RelayURL:        relayURL,
		RemoteName:      project.DefaultRemoteName,
		RefNamespace:    strings.TrimSpace(args.RefNamespace),
		SelfNodeID:      a.nodeID,
		BearerToken:     bearerToken,
		RelayCredEnv:    relayCredEnv,
		FromRef:         strings.TrimSpace(args.FromRef),
		Branch:          strings.TrimSpace(args.Branch),
		ExpectedRoot:    strings.TrimSpace(args.ExpectedRoot),
	})
	if err != nil {
		return projectErrorResult(err)
	}

	a.updateProjectRelayMeta(projectID, func(m *nodeProjectRelayMeta) {
		if strings.TrimSpace(args.RelayMode) != "" {
			m.RelayMode = strings.TrimSpace(args.RelayMode)
		}
		m.RelayURL = strings.TrimSpace(args.RelayURL)
		if strings.TrimSpace(args.RefNamespace) != "" {
			m.RefNamespace = strings.TrimSpace(args.RefNamespace)
		}
		m.CredEnvVar = strings.TrimSpace(args.RelayCredEnv)
		if res.RootCommit != "" {
			m.ExpectedRoot = res.RootCommit
		}
	})

	var wsID string
	if args.RegisterWorkspace == nil || *args.RegisterWorkspace {
		name := strings.TrimSpace(args.WorkspaceName)
		if name == "" {
			name = filepath.Base(res.TargetDir)
		}
		saved := a.upsertBoundWorkspace(NodeWorkspace{
			Name:            name,
			Path:            res.TargetDir,
			IsGit:           true,
			DefaultBranch:   res.CurrentBranch,
			ProjectID:       projectID,
			RootCommit:      res.RootCommit,
			CanonicalOrigin: project.CanonicalOriginURL(res.OriginURL),
			UpstreamURL:     res.OriginURL,
		})
		wsID = saved.ID
	}

	out := ProjectCheckoutResponse{
		Checkout:    res,
		WorkspaceID: wsID,
	}
	b, err := json.Marshal(out)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(b)}
}

func (a *Agent) workspaceSyncKey(projectID, dir string) string {
	return strings.TrimSpace(projectID) + "\x00" + filepath.Clean(strings.TrimSpace(dir))
}

func (a *Agent) recordWorkspaceDigest(projectID, dir, digest string) {
	key := a.workspaceSyncKey(projectID, dir)
	a.projSyncMu.Lock()
	if a.projStates == nil {
		a.projStates = make(map[string]*nodeWorkspaceSyncState)
	}
	st, ok := a.projStates[key]
	if !ok {
		st = &nodeWorkspaceSyncState{}
		a.projStates[key] = st
	}
	st.lastDigest = digest
	st.pendingDigest = ""
	a.projSyncMu.Unlock()
}

func (a *Agent) emitExternalProjectPushed(projectID, workspaceID string, pushRes *project.PushResult) {
	if pushRes == nil {
		return
	}
	a.sendAgentWSFrame(FrameProjectSyncPushed, ProjectSyncPushedPayload{
		ProjectID:   projectID,
		NodeID:      a.nodeID,
		WorkspaceID: workspaceID,
		RefsDigest:  pushRes.RefsDigest,
		PushedRefs:  append([]string(nil), pushRes.PushedRefs...),
		WIPRef:      pushRes.WIPRef,
		RootCommit:  pushRes.RootCommit,
		Timestamp:   time.Now().Unix(),
	}, true)
}

func (a *Agent) handleProjectSyncNotify(notify ProjectSyncNotifyPayload) {
	pid := strings.TrimSpace(notify.ProjectID)
	if pid == "" {
		return
	}
	a.updateProjectRelayMeta(pid, func(m *nodeProjectRelayMeta) {
		if strings.TrimSpace(notify.RelayMode) != "" {
			m.RelayMode = strings.TrimSpace(notify.RelayMode)
		}
		if strings.TrimSpace(notify.RelayURL) != "" || m.effectiveMode() == project.RelayModeHubMirror {
			m.RelayURL = strings.TrimSpace(notify.RelayURL)
		}
		if strings.TrimSpace(notify.RefNamespace) != "" {
			m.RefNamespace = strings.TrimSpace(notify.RefNamespace)
		}
		if strings.TrimSpace(notify.CredEnvVar) != "" || m.effectiveMode() == project.RelayModeHubMirror {
			m.CredEnvVar = strings.TrimSpace(notify.CredEnvVar)
		}
		if notify.AutoPush != nil {
			m.AutoPush = cloneBoolPtr(notify.AutoPush)
		}
		if notify.AutoFetch != nil {
			m.AutoFetch = cloneBoolPtr(notify.AutoFetch)
		}
		if notify.IntervalSec > 0 {
			m.IntervalSec = notify.IntervalSec
		}
		if notify.ShadowWIP != nil {
			m.ShadowWIP = cloneBoolPtr(notify.ShadowWIP)
		}
		if strings.TrimSpace(notify.AutoFastForward) != "" {
			m.AutoFastForward = strings.ToLower(strings.TrimSpace(notify.AutoFastForward))
		}
		if strings.TrimSpace(notify.ExpectedRoot) != "" {
			m.ExpectedRoot = strings.TrimSpace(notify.ExpectedRoot)
		}
	})

	if strings.TrimSpace(notify.SourceNodeID) == a.nodeID {
		return
	}
	if strings.EqualFold(strings.TrimSpace(notify.Source), "config") {
		a.wakeProjectSync()
		return
	}

	workspaces := a.snapshotWorkspaces()
	a.projSyncMu.Lock()
	if a.projStates == nil {
		a.projStates = make(map[string]*nodeWorkspaceSyncState)
	}
	for _, ws := range workspaces {
		if strings.TrimSpace(ws.ProjectID) != pid || !ws.IsSyncEnabled() {
			continue
		}
		key := a.workspaceSyncKey(pid, ws.Path)
		st, ok := a.projStates[key]
		if !ok {
			st = &nodeWorkspaceSyncState{}
			a.projStates[key] = st
		}
		st.fetchQueued = true
	}
	a.projSyncMu.Unlock()
	a.wakeProjectSync()
}

func (a *Agent) onProjectSyncReconnect() {
	workspaces := a.snapshotWorkspaces()
	a.projSyncMu.Lock()
	if a.projStates == nil {
		a.projStates = make(map[string]*nodeWorkspaceSyncState)
	}
	hasBound := false
	for _, ws := range workspaces {
		if !ws.IsSyncEnabled() {
			continue
		}
		hasBound = true
		key := a.workspaceSyncKey(ws.ProjectID, ws.Path)
		st, ok := a.projStates[key]
		if !ok {
			st = &nodeWorkspaceSyncState{}
			a.projStates[key] = st
		}
		st.fetchQueued = true
	}
	a.projSyncMu.Unlock()
	if hasBound {
		a.wakeProjectSync()
	}
}

func (a *Agent) runProjectSyncLoop(ctx context.Context) {
	pollInterval := a.projPollInterval
	if pollInterval <= 0 {
		pollInterval = defaultNodeProjectPollInterval
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.projectSyncTick(ctx)
		case <-a.projSyncWake:
			a.projectSyncTick(ctx)
		}
	}
}

func (a *Agent) projectSyncTick(ctx context.Context) {
	if ctx.Err() != nil || !a.hasPerm(PermFiles) {
		return
	}
	workspaces := a.snapshotWorkspaces()
	if len(workspaces) == 0 {
		return
	}

	debounce := a.projDebounce
	if debounce <= 0 {
		debounce = defaultNodeProjectDebounce
	}
	defaultReconcile := a.projReconcileInterval
	if defaultReconcile <= 0 {
		defaultReconcile = defaultNodeProjectReconcileInterval
	}
	now := time.Now()
	connected := a.isConnected()

	for _, ws := range workspaces {
		if ctx.Err() != nil {
			return
		}
		if !ws.IsSyncEnabled() || strings.TrimSpace(ws.Path) == "" {
			continue
		}
		projectID := strings.TrimSpace(ws.ProjectID)
		meta := a.relayMetaFor(projectID)
		mode := meta.effectiveMode()
		if mode == project.RelayModeHubMirror && !connected {
			continue
		}
		remoteURL, bearerToken, credEnv, err := a.projectRelayURLAndAuth(projectID, mode, meta.RelayURL, meta.CredEnvVar)
		if err != nil {
			continue
		}
		refNS := meta.effectiveRefNamespace()
		shadowWIP := false
		if meta.ShadowWIP != nil {
			shadowWIP = *meta.ShadowWIP
		}
		if ws.ShadowWIP != nil {
			shadowWIP = *ws.ShadowWIP
		}
		autoFF := meta.AutoFastForward
		if strings.TrimSpace(ws.AutoFastForward) != "" {
			autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
		}
		expectedRoot := meta.ExpectedRoot
		if expectedRoot == "" {
			expectedRoot = ws.RootCommit
		}

		reconcileInterval := defaultReconcile
		if a.projReconcileInterval <= 0 && meta.IntervalSec > 0 {
			reconcileInterval = time.Duration(meta.IntervalSec) * time.Second
		}

		key := a.workspaceSyncKey(projectID, ws.Path)
		a.projSyncMu.Lock()
		if a.projStates == nil {
			a.projStates = make(map[string]*nodeWorkspaceSyncState)
		}
		st, ok := a.projStates[key]
		if !ok {
			st = &nodeWorkspaceSyncState{}
			a.projStates[key] = st
		}
		needFetch := st.fetchQueued
		lastDigest := st.lastDigest
		pendingDigest := st.pendingDigest
		pendingSince := st.pendingSince
		dueReconcile := st.lastReconcile.IsZero() || now.Sub(st.lastReconcile) >= reconcileInterval
		a.projSyncMu.Unlock()

		if (needFetch || dueReconcile) && meta.isAutoFetch() {
			if busy, _ := project.IsRepoBusy(ws.Path); !busy {
				fctx, fcancel := context.WithTimeout(ctx, 45*time.Second)
				fres, ferr := project.FetchNodeRefs(fctx, project.FetchOptions{
					Dir:             ws.Path,
					SelfNodeID:      a.nodeID,
					RemoteName:      project.DefaultRemoteName,
					RemoteURL:       remoteURL,
					RefNamespace:    refNS,
					BearerToken:     bearerToken,
					CredEnvVar:      credEnv,
					AutoFastForward: autoFF,
				})
				fcancel()
				if ferr == nil && (fres == nil || !fres.Deferred) {
					a.projSyncMu.Lock()
					st.fetchQueued = false
					if dueReconcile {
						st.lastReconcile = now
					}
					a.projSyncMu.Unlock()
				}
			}
		} else if dueReconcile {
			a.projSyncMu.Lock()
			st.lastReconcile = now
			a.projSyncMu.Unlock()
		}

		if !meta.isAutoPush() {
			continue
		}
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		digest, derr := project.ComputeRefsDigest(dctx, ws.Path)
		dcancel()
		if derr != nil || digest == "" {
			continue
		}

		shouldPush := false
		if digest != lastDigest {
			if pendingDigest != digest {
				a.projSyncMu.Lock()
				st.pendingDigest = digest
				st.pendingSince = now
				a.projSyncMu.Unlock()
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
		pres, perr := project.PushNodeRefs(pctx, project.PushOptions{
			Dir:          ws.Path,
			NodeID:       a.nodeID,
			RemoteName:   project.DefaultRemoteName,
			RemoteURL:    remoteURL,
			RefNamespace: refNS,
			BearerToken:  bearerToken,
			CredEnvVar:   credEnv,
			ShadowWIP:    shadowWIP,
			ExpectedRoot: expectedRoot,
		})
		pcancel()
		if perr != nil || pres == nil || pres.Deferred {
			continue
		}

		a.projSyncMu.Lock()
		if pres.RefsDigest != "" {
			st.lastDigest = pres.RefsDigest
		}
		st.pendingDigest = ""
		st.lastReconcile = now
		a.projSyncMu.Unlock()

		if pres.Pushed && mode == project.RelayModeExternal {
			a.emitExternalProjectPushed(projectID, ws.ID, pres)
		}
	}
}
