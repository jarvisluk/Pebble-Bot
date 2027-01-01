package node

import (
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	defaultNodeProjectPollInterval      = 1 * time.Second
	defaultNodeProjectDebounce          = 3 * time.Second
	defaultNodeProjectReconcileInterval = 300 * time.Second
	defaultNodeProjectWIPInterval       = 5 * time.Second
	nodeProjectSyncErrLogCooldown       = 60 * time.Second
	nodePush413FirstBackoff             = 5 * time.Minute
	nodePush413SecondBackoff            = 30 * time.Minute
	nodePush413ChurnFirstCooldown       = 5 * time.Minute
	nodePush413ChurnSecondCooldown      = 15 * time.Minute
	nodePush413ChurnMaxCooldown         = 30 * time.Minute
	nodePush413ChurnResetWindow         = time.Hour
	wipPollMetaKey                      = "\x00wip_poll_interval"
	wipCleanDigest                      = "clean"
)

type nodeProjectRelayMeta struct {
	RelayMode, RelayURL, RefNamespace, CredEnvVar string
	AutoPush, AutoFetch                           *bool
	IntervalSec                                   int
	ShadowWIP                                     *bool
	ShadowWIPUntracked                            *bool
	AutoFastForward, ExpectedRoot                 string
	wipPollInterval                               time.Duration
}

func (m nodeProjectRelayMeta) isShadowWIPUntracked() bool {
	return m.ShadowWIPUntracked == nil || *m.ShadowWIPUntracked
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
func (m nodeProjectRelayMeta) isAutoPush() bool  { return m.AutoPush == nil || *m.AutoPush }
func (m nodeProjectRelayMeta) isAutoFetch() bool { return m.AutoFetch == nil || *m.AutoFetch }
func (m nodeProjectRelayMeta) effectiveAutoFastForward() string {
	switch strings.ToLower(strings.TrimSpace(m.AutoFastForward)) {
	case project.AutoFFOff:
		return project.AutoFFOff
	case project.AutoFFNonCurrent:
		return project.AutoFFNonCurrent
	case project.AutoFFCleanCurrent:
		return project.AutoFFCleanCurrent
	default:
		return project.AutoFFCleanCurrent
	}
}

type nodeWorkspaceSyncState struct {
	lastDigest, pendingDigest       string
	lastWIPDigest, pendingWIPDigest string
	pendingSince, lastReconcile     time.Time
	lastWIPCheck                    time.Time
	lastFetchAt, lastPushAt         time.Time
	lastSkippedFF                   []string
	lastBusyOp                      string
	fetchQueued                     bool
	push413Digest                   string
	push413Attempts                 int
	push413ConsecAcross             int
	push413NextRetryAt              time.Time
	push413MinCooldownUntil         time.Time
	push413LastFailAt               time.Time
	push413Suppressed               bool
	lastSyncErr                     string
	lastSyncErrOp                   string
	lastSyncErrAt                   time.Time
	lastSyncErrLoggedAt             time.Time
}

func (st *nodeWorkspaceSyncState) shouldSuppressPush413(digest string, now time.Time) bool {
	if st == nil || st.push413Attempts == 0 {
		return false
	}
	if st.push413Digest != digest {
		if !st.push413MinCooldownUntil.IsZero() && now.Before(st.push413MinCooldownUntil) {
			return true
		}
		return false
	}
	if st.push413Suppressed {
		return true
	}
	return !st.push413NextRetryAt.IsZero() && now.Before(st.push413NextRetryAt)
}

func (st *nodeWorkspaceSyncState) recordPush413Failure(digest string, now time.Time) {
	if st == nil {
		return
	}
	if st.push413Attempts > 0 && st.push413Digest != digest {
		if !st.push413LastFailAt.IsZero() && now.Sub(st.push413LastFailAt) > nodePush413ChurnResetWindow {
			st.push413ConsecAcross = 0
		} else {
			st.push413ConsecAcross++
		}
		st.push413Attempts = 0
		st.push413Suppressed = false
		switch st.push413ConsecAcross {
		case 0:
			st.push413MinCooldownUntil = time.Time{}
		case 1:
			st.push413MinCooldownUntil = now.Add(nodePush413ChurnFirstCooldown)
		case 2:
			st.push413MinCooldownUntil = now.Add(nodePush413ChurnSecondCooldown)
		default:
			st.push413MinCooldownUntil = now.Add(nodePush413ChurnMaxCooldown)
		}
	}
	st.push413Digest = digest
	st.push413Attempts++
	st.push413LastFailAt = now
	switch st.push413Attempts {
	case 1:
		st.push413NextRetryAt = now.Add(nodePush413FirstBackoff)
		if !st.push413MinCooldownUntil.IsZero() && st.push413MinCooldownUntil.After(st.push413NextRetryAt) {
			st.push413NextRetryAt = st.push413MinCooldownUntil
		}
		st.push413Suppressed = false
	case 2:
		st.push413NextRetryAt = now.Add(nodePush413SecondBackoff)
		if !st.push413MinCooldownUntil.IsZero() && st.push413MinCooldownUntil.After(st.push413NextRetryAt) {
			st.push413NextRetryAt = st.push413MinCooldownUntil
		}
		st.push413Suppressed = false
	default:
		st.push413Suppressed = true
		st.push413NextRetryAt = time.Time{}
	}
}

func (st *nodeWorkspaceSyncState) clearPush413Backoff() {
	if st == nil {
		return
	}
	st.push413Digest = ""
	st.push413Attempts = 0
	st.push413ConsecAcross = 0
	st.push413NextRetryAt = time.Time{}
	st.push413MinCooldownUntil = time.Time{}
	st.push413LastFailAt = time.Time{}
	st.push413Suppressed = false
}

type WorkspaceSyncDiagnostic struct {
	ProjectID     string    `json:"projectId"`
	WorkspaceID   string    `json:"workspaceId,omitempty"`
	Path          string    `json:"path"`
	LastDigest    string    `json:"lastDigest,omitempty"`
	LastWIPDigest string    `json:"lastWipDigest,omitempty"`
	LastSkippedFF []string  `json:"lastSkippedFf,omitempty"`
	LastBusyOp    string    `json:"lastBusyOp,omitempty"`
	LastFetchAt   time.Time `json:"lastFetchAt,omitempty"`
	LastPushAt    time.Time `json:"lastPushAt,omitempty"`
	FetchQueued   bool      `json:"fetchQueued,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
	LastErrorOp   string    `json:"lastErrorOp,omitempty"`
	LastErrorAt   time.Time `json:"lastErrorAt,omitempty"`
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
	ShadowWIP          *bool  `json:"shadowWip,omitempty"`
	ShadowWIPUntracked *bool  `json:"shadowWipUntracked,omitempty"`
	AutoFastForward    string `json:"autoFastForward,omitempty"`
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
	res := Result{OK: false, Error: err.Error()}
	if werr, ok := protocol.AsWorkspaceNotAuthorized(err); ok {
		res.ErrorCode = protocol.ErrCodeWorkspaceNotAuthorized
		res.ErrorPath = werr.Path
		if b, merr := json.Marshal(map[string]string{"code": protocol.ErrCodeWorkspaceNotAuthorized, "error": err.Error(), "path": werr.Path}); merr == nil {
			res.Output = string(b)
		}
		return res
	}
	if code := project.ErrorCode(err); code != "" {
		if b, merr := json.Marshal(map[string]string{"code": code, "error": err.Error()}); merr == nil {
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
	if mode := strings.ToLower(strings.TrimSpace(relayMode)); mode == project.RelayModeExternal {
		u := strings.TrimSpace(relayURL)
		if u == "" {
			return "", "", "", &project.Error{Code: project.ErrCodeInvalidRemoteURL, Message: "relayUrl is required when relayMode is external"}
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
func isPathWithinNodeWorkspaces(candidate string, workspaces []NodeWorkspace) bool {
	for i := range workspaces {
		if strings.TrimSpace(workspaces[i].Path) != "" && pathWithinAuthorizedRoot(workspaces[i].Path, candidate) {
			return true
		}
	}
	return false
}
func (a *Agent) resolveProjectDir(projectID, workspaceID, rawPath string) (string, *NodeWorkspace, error) {
	workspaces, wsID, pid, p := a.snapshotWorkspaces(), strings.TrimSpace(workspaceID), strings.TrimSpace(projectID), strings.TrimSpace(rawPath)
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
		var matchedWS *NodeWorkspace
		bestLen := -1
		for i := range workspaces {
			wsCanon := canonicalNodePath(workspaces[i].Path)
			if wsCanon == "" {
				continue
			}
			if wsCanon == canon || strings.HasPrefix(canon, wsCanon+string(os.PathSeparator)) {
				if len(wsCanon) > bestLen {
					ws := workspaces[i]
					matchedWS = &ws
					bestLen = len(wsCanon)
				}
			}
		}
		if matchedWS != nil {
			if pid != "" && strings.TrimSpace(matchedWS.ProjectID) != "" && strings.TrimSpace(matchedWS.ProjectID) != pid {
				return "", nil, fmt.Errorf("path %q is bound to project %q, not %q", rawPath, matchedWS.ProjectID, pid)
			}
			if canonicalNodePath(matchedWS.Path) == canon {
				return matchedWS.Path, matchedWS, nil
			}
			return clean, matchedWS, nil
		}
		if len(workspaces) > 0 && !isPathWithinNodeWorkspaces(clean, workspaces) {
			return "", nil, fmt.Errorf("path %q is outside authorized workspaces", rawPath)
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
	existing, targetCanon, matched := cloneNodeWorkspaces(a.workspaces), canonicalNodePath(ws.Path), -1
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
	opts := project.ContextOptions{ProjectID: strings.TrimSpace(args.ProjectID), NodeID: a.nodeID, MaxChars: args.MaxChars}
	if ws != nil {
		if opts.WorkspaceID = ws.ID; opts.ProjectID == "" {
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
		return projectErrorResult(&project.Error{Code: project.ErrCodeNotGitRepo, Message: fmt.Sprintf("%q is not a git repository", dir), Err: project.ErrNotGitRepo})
	}
	workspaces, repoCanon := a.snapshotWorkspaces(), canonicalNodePath(probe.RepoRoot)
	if len(workspaces) > 0 && !isPathWithinNodeWorkspaces(probe.RepoRoot, workspaces) {
		return projectErrorResult(fmt.Errorf("repository root %q is outside authorized workspaces", probe.RepoRoot))
	}
	if existingWS != nil && strings.TrimSpace(args.WorkspaceID) == "" && canonicalNodePath(existingWS.Path) != repoCanon {
		existingWS = nil
	}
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
		return projectErrorResult(&project.Error{Code: project.ErrCodeMountConflict, Message: fmt.Sprintf("directory %q is already mounted to project %q (workspace %q)", existingWS.Path, existingWS.ProjectID, existingWS.ID), Err: project.ErrMountConflict})
	}
	expectedRoot := strings.TrimSpace(args.ExpectedRoot)
	if expectedRoot != "" {
		if err := project.VerifyLocalRootCommit(ctx, probe.RepoRoot, expectedRoot); err != nil {
			return projectErrorResult(err)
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
			return projectErrorResult(&project.Error{Code: project.ErrCodeNodeAlreadyMounted, Message: fmt.Sprintf("project %q is already mounted on this node at %q (workspace %q)", projectID, other.Path, other.ID), Err: project.ErrNodeAlreadyMounted})
		}
	}
	alreadyMounted := existingWS != nil && strings.TrimSpace(existingWS.ProjectID) == projectID
	remoteURL, _, _, err := a.projectRelayURLAndAuth(projectID, args.RelayMode, args.RelayURL, args.CredEnvVar)
	if err != nil {
		return projectErrorResult(err)
	}
	remoteName := cmp.Or(strings.TrimSpace(args.RemoteName), project.DefaultRemoteName)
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
		if expectedRoot != "" {
			m.ExpectedRoot = expectedRoot
		} else if probe.RootCommit != "" {
			m.ExpectedRoot = probe.RootCommit
		}
	})
	wsRoot := probe.RootCommit
	if expectedRoot != "" && probe.HasRootCommits() {
		wsRoot = expectedRoot
	}
	ws := NodeWorkspace{Path: probe.RepoRoot, IsGit: true, DefaultBranch: probe.DefaultBranch, ProjectID: projectID, SyncEnabled: cloneBoolPtr(args.SyncEnabled), AutoFastForward: strings.ToLower(strings.TrimSpace(args.AutoFastForward)), ShadowWIP: cloneBoolPtr(args.ShadowWIP), RootCommit: wsRoot, CanonicalOrigin: probe.CanonicalOrigin, UpstreamURL: probe.OriginURL}
	if existingWS != nil {
		ws.ID, ws.Name = existingWS.ID, existingWS.Name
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
		ws.ID, ws.Name = strings.TrimSpace(args.WorkspaceID), filepath.Base(probe.RepoRoot)
	}
	saved := a.upsertBoundWorkspace(ws)
	resp := ProjectAttachResponse{Attached: true, Deduplicated: alreadyMounted, Probe: probe, WorkspaceID: saved.ID}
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
	relayMode, relayURL, refNS, credEnv := strings.TrimSpace(args.RelayMode), strings.TrimSpace(args.RelayURL), strings.TrimSpace(args.RefNamespace), strings.TrimSpace(args.CredEnvVar)
	if relayMode == "" {
		meta := a.relayMetaFor(projectID)
		relayMode = meta.effectiveMode()
		if relayURL = cmp.Or(relayURL, meta.RelayURL); refNS == "" {
			refNS = meta.effectiveRefNamespace()
		}
		credEnv = cmp.Or(credEnv, meta.CredEnvVar)
	}
	a.updateProjectRelayMeta(projectID, func(m *nodeProjectRelayMeta) {
		m.RelayMode, m.RelayURL = relayMode, relayURL
		if refNS != "" {
			m.RefNamespace = refNS
		}
		if m.CredEnvVar = credEnv; args.ExpectedRoot != "" {
			m.ExpectedRoot = strings.TrimSpace(args.ExpectedRoot)
		}
		if args.AutoFastForward != "" {
			m.AutoFastForward = strings.ToLower(strings.TrimSpace(args.AutoFastForward))
		}
		if args.ShadowWIP != nil {
			m.ShadowWIP = cloneBoolPtr(args.ShadowWIP)
		}
		if args.ShadowWIPUntracked != nil {
			m.ShadowWIPUntracked = cloneBoolPtr(args.ShadowWIPUntracked)
		}
	})
	remoteURL, bearerToken, effectiveCred, err := a.projectRelayURLAndAuth(projectID, relayMode, relayURL, credEnv)
	if err != nil {
		return projectErrorResult(err)
	}
	direction := strings.ToLower(strings.TrimSpace(args.Direction))
	if direction = cmp.Or(direction, "both"); direction != "both" && direction != "push" && direction != "fetch" {
		return projectErrorResult(&project.Error{Code: project.ErrCodeInvalidConfig, Message: fmt.Sprintf("invalid sync direction %q (expected both, push, or fetch)", args.Direction)})
	}
	remoteName, shadowWIP := cmp.Or(strings.TrimSpace(args.RemoteName), project.DefaultRemoteName), false
	if args.ShadowWIP != nil {
		shadowWIP = *args.ShadowWIP
	} else if ws != nil && ws.ShadowWIP != nil {
		shadowWIP = *ws.ShadowWIP
	} else {
		if meta := a.relayMetaFor(projectID); meta.ShadowWIP != nil {
			shadowWIP = *meta.ShadowWIP
		}
	}
	autoFF := strings.ToLower(strings.TrimSpace(args.AutoFastForward))
	if autoFF == "" && ws != nil {
		autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
	}
	if autoFF == "" {
		meta := a.relayMetaFor(projectID)
		autoFF = meta.effectiveAutoFastForward()
	}
	includeUntracked := shadowWIP && a.relayMetaFor(projectID).isShadowWIPUntracked()
	if args.ShadowWIPUntracked != nil {
		includeUntracked = shadowWIP && *args.ShadowWIPUntracked
	}
	var resp ProjectSyncResponse
	if direction == "push" || direction == "both" {
		pushRes, perr := project.PushNodeRefs(ctx, project.PushOptions{Dir: dir, NodeID: a.nodeID, RemoteName: remoteName, RemoteURL: remoteURL, RefNamespace: refNS, BearerToken: bearerToken, CredEnvVar: effectiveCred, ShadowWIP: shadowWIP, IncludeUntracked: includeUntracked, SyncWorktrees: true, ExpectedRoot: strings.TrimSpace(args.ExpectedRoot)})
		if perr != nil {
			return projectErrorResult(perr)
		}
		if resp.Push = pushRes; pushRes != nil {
			if pushRes.Deferred {
				a.recordWorkspaceBusyOp(projectID, dir, pushRes.BusyOp)
			} else {
				a.recordWorkspacePush(projectID, dir, pushRes.RefsDigest, "", time.Now())
			}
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
		fetchRes, ferr := project.FetchNodeRefs(ctx, project.FetchOptions{Dir: dir, SelfNodeID: a.nodeID, RemoteName: remoteName, RemoteURL: remoteURL, RefNamespace: refNS, BearerToken: bearerToken, CredEnvVar: effectiveCred, AutoFastForward: autoFF})
		if ferr != nil {
			return projectErrorResult(ferr)
		}
		resp.Fetch = fetchRes
		if fetchRes != nil {
			if fetchRes.Deferred {
				a.recordWorkspaceBusyOp(projectID, dir, fetchRes.BusyOp)
			} else {
				a.recordWorkspaceFetch(projectID, dir, fetchRes.SkippedFF, time.Now(), false)
			}
		}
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
		return projectErrorResult(&project.Error{Code: project.ErrCodeCheckoutFailed, Message: "targetDir is required"})
	}
	if hasDotDotSegment(targetDir) {
		return projectErrorResult(&project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q contains invalid path traversal segment", targetDir)})
	}
	expandedTarget := expandHome(targetDir, a.homeDir)
	if !filepath.IsAbs(expandedTarget) {
		return projectErrorResult(&project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q must be an absolute path", targetDir)})
	}
	expandedTarget = filepath.Clean(expandedTarget)
	if workspaces := a.snapshotWorkspaces(); len(workspaces) > 0 && !isPathWithinNodeWorkspaces(expandedTarget, workspaces) {
		return projectErrorResult(&project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q is outside authorized workspaces", targetDir)})
	}
	relayURL, bearerToken, relayCredEnv, err := a.projectRelayURLAndAuth(projectID, args.RelayMode, args.RelayURL, args.RelayCredEnv)
	if err != nil {
		return projectErrorResult(err)
	}
	res, err := project.CheckoutProject(ctx, project.CheckoutOptions{TargetDir: expandedTarget, UpstreamURL: strings.TrimSpace(args.UpstreamURL), UpstreamCredEnv: strings.TrimSpace(args.UpstreamCredEnv), AllowUpstream: args.AllowUpstream, RelayURL: relayURL, RemoteName: project.DefaultRemoteName, RefNamespace: strings.TrimSpace(args.RefNamespace), SelfNodeID: a.nodeID, BearerToken: bearerToken, RelayCredEnv: relayCredEnv, FromRef: strings.TrimSpace(args.FromRef), Branch: strings.TrimSpace(args.Branch), ExpectedRoot: strings.TrimSpace(args.ExpectedRoot)})
	if err != nil {
		return projectErrorResult(err)
	}
	a.updateProjectRelayMeta(projectID, func(m *nodeProjectRelayMeta) {
		if strings.TrimSpace(args.RelayMode) != "" {
			m.RelayMode = strings.TrimSpace(args.RelayMode)
		}
		if m.RelayURL = strings.TrimSpace(args.RelayURL); strings.TrimSpace(args.RefNamespace) != "" {
			m.RefNamespace = strings.TrimSpace(args.RefNamespace)
		}
		m.CredEnvVar = strings.TrimSpace(args.RelayCredEnv)
		if expected := strings.TrimSpace(args.ExpectedRoot); expected != "" {
			m.ExpectedRoot = expected
		} else if res.RootCommit != "" {
			m.ExpectedRoot = res.RootCommit
		}
	})
	var wsID string
	if args.RegisterWorkspace == nil || *args.RegisterWorkspace {
		name := strings.TrimSpace(args.WorkspaceName)
		if name == "" {
			name = filepath.Base(res.TargetDir)
		}
		saved := a.upsertBoundWorkspace(NodeWorkspace{Name: name, Path: res.TargetDir, IsGit: true, DefaultBranch: res.CurrentBranch, ProjectID: projectID, RootCommit: res.RootCommit, CanonicalOrigin: project.CanonicalOriginURL(res.OriginURL), UpstreamURL: res.OriginURL})
		wsID = saved.ID
	}
	out := ProjectCheckoutResponse{Checkout: res, WorkspaceID: wsID}
	b, err := json.Marshal(out)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(b)}
}
func (a *Agent) SetProjectSyncWIPInterval(d time.Duration) {
	a.projSyncMu.Lock()
	if a.projRelays == nil {
		a.projRelays = make(map[string]nodeProjectRelayMeta)
	}
	m := a.projRelays[wipPollMetaKey]
	m.wipPollInterval = d
	a.projRelays[wipPollMetaKey] = m
	a.projSyncMu.Unlock()
}

func (a *Agent) projectWIPInterval() time.Duration {
	a.projSyncMu.Lock()
	d := a.projRelays[wipPollMetaKey].wipPollInterval
	a.projSyncMu.Unlock()
	if d > 0 {
		return d
	}
	return defaultNodeProjectWIPInterval
}

func (a *Agent) workspaceSyncKey(projectID, dir string) string {
	return strings.TrimSpace(projectID) + "\x00" + filepath.Clean(strings.TrimSpace(dir))
}

func (a *Agent) ensureWorkspaceSyncStateLocked(projectID, dir string) *nodeWorkspaceSyncState {
	key := a.workspaceSyncKey(projectID, dir)
	if a.projStates == nil {
		a.projStates = make(map[string]*nodeWorkspaceSyncState)
	}
	st, ok := a.projStates[key]
	if !ok {
		st = &nodeWorkspaceSyncState{}
		a.projStates[key] = st
	}
	return st
}

func (a *Agent) recordWorkspaceDigest(projectID, dir, digest string) {
	a.projSyncMu.Lock()
	st := a.ensureWorkspaceSyncStateLocked(projectID, dir)
	st.lastDigest, st.pendingDigest = digest, ""
	a.projSyncMu.Unlock()
}

func (a *Agent) recordWorkspaceBusyOp(projectID, dir, busyOp string) {
	a.projSyncMu.Lock()
	st := a.ensureWorkspaceSyncStateLocked(projectID, dir)
	st.lastBusyOp = strings.TrimSpace(busyOp)
	a.projSyncMu.Unlock()
}

func (a *Agent) recordWorkspaceFetch(projectID, dir string, skippedFF []string, at time.Time, updateReconcile bool) {
	a.projSyncMu.Lock()
	st := a.ensureWorkspaceSyncStateLocked(projectID, dir)
	st.fetchQueued = false
	st.lastFetchAt = at
	st.lastBusyOp = ""
	st.lastSyncErr = ""
	st.lastSyncErrOp = ""
	st.lastSyncErrAt = time.Time{}
	st.lastSkippedFF = append([]string(nil), skippedFF...)
	if updateReconcile {
		st.lastReconcile = at
	}
	a.projSyncMu.Unlock()
}

func (a *Agent) recordWorkspacePush(projectID, dir, refsDigest, wipDigest string, at time.Time) {
	a.projSyncMu.Lock()
	st := a.ensureWorkspaceSyncStateLocked(projectID, dir)
	if refsDigest != "" {
		st.lastDigest = refsDigest
	}
	if wipDigest != "" {
		st.lastWIPDigest = wipDigest
	}
	st.pendingDigest = ""
	st.pendingWIPDigest = ""
	st.lastPushAt = at
	st.lastBusyOp = ""
	st.lastSyncErr = ""
	st.lastSyncErrOp = ""
	st.lastSyncErrAt = time.Time{}
	st.lastReconcile = at
	a.projSyncMu.Unlock()
}

func (a *Agent) recordWorkspaceSyncError(projectID, dir, op string, err error, at time.Time) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	errMsg := err.Error()
	shouldLog := false
	a.projSyncMu.Lock()
	st := a.ensureWorkspaceSyncStateLocked(projectID, dir)
	if st.lastSyncErr != errMsg || st.lastSyncErrOp != op || st.lastSyncErrLoggedAt.IsZero() || at.Sub(st.lastSyncErrLoggedAt) >= nodeProjectSyncErrLogCooldown {
		st.lastSyncErrLoggedAt = at
		shouldLog = true
	}
	st.lastSyncErr = errMsg
	st.lastSyncErrOp = op
	st.lastSyncErrAt = at
	a.projSyncMu.Unlock()
	if shouldLog {
		log.Printf("[node-project-sync] %s failed node=%s project=%s path=%s: %v", op, a.nodeID, projectID, dir, err)
	}
}

func (a *Agent) WorkspaceSyncDiagnostics() []WorkspaceSyncDiagnostic {
	workspaces := a.snapshotWorkspaces()
	wsByKey := make(map[string]string, len(workspaces))
	for _, ws := range workspaces {
		if strings.TrimSpace(ws.ProjectID) == "" || strings.TrimSpace(ws.Path) == "" {
			continue
		}
		wsByKey[a.workspaceSyncKey(ws.ProjectID, ws.Path)] = ws.ID
	}
	a.projSyncMu.Lock()
	out := make([]WorkspaceSyncDiagnostic, 0, len(a.projStates))
	for key, st := range a.projStates {
		if st == nil {
			continue
		}
		pid, dir, ok := strings.Cut(key, "\x00")
		if !ok {
			continue
		}
		out = append(out, WorkspaceSyncDiagnostic{
			ProjectID:     pid,
			WorkspaceID:   wsByKey[key],
			Path:          dir,
			LastDigest:    st.lastDigest,
			LastWIPDigest: st.lastWIPDigest,
			LastSkippedFF: append([]string(nil), st.lastSkippedFF...),
			LastBusyOp:    st.lastBusyOp,
			LastFetchAt:   st.lastFetchAt,
			LastPushAt:    st.lastPushAt,
			FetchQueued:   st.fetchQueued,
			LastError:     st.lastSyncErr,
			LastErrorOp:   st.lastSyncErrOp,
			LastErrorAt:   st.lastSyncErrAt,
		})
	}
	a.projSyncMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].ProjectID != out[j].ProjectID {
			return out[i].ProjectID < out[j].ProjectID
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func computeNodeWIPDigest(ctx context.Context, dir string) (string, error) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return "", errors.New("empty workspace directory")
	}
	if busy, op := project.IsRepoBusy(cleanDir); busy {
		return "", &project.Error{Code: project.ErrCodeRepoBusy, Message: op}
	}
	cmd := exec.CommandContext(ctx, "git",
		"-c", "core.quotepath=false",
		"-c", "core.hooksPath="+os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"-C", cleanDir,
		"status", "--porcelain=v1",
	)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimRight(string(out), "\r\n")
	if trimmed == "" {
		return wipCleanDigest, nil
	}
	h := sha256.New()
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		h.Write([]byte(line))
		h.Write([]byte{0})
		if len(line) > 3 {
			relPath := line[3:]
			if idx := strings.Index(relPath, " -> "); idx >= 0 {
				relPath = relPath[idx+4:]
			}
			if info, serr := os.Lstat(filepath.Join(cleanDir, filepath.FromSlash(relPath))); serr == nil {
				fmt.Fprintf(h, "%d:%d:%d", info.Mode(), info.Size(), info.ModTime().UnixNano())
			}
		}
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (a *Agent) emitExternalProjectPushed(projectID, workspaceID string, pushRes *project.PushResult) {
	if pushRes == nil {
		return
	}
	a.sendAgentWSFrame(FrameProjectSyncPushed, ProjectSyncPushedPayload{ProjectID: projectID, NodeID: a.nodeID, WorkspaceID: workspaceID, RefsDigest: pushRes.RefsDigest, PushedRefs: append([]string(nil), pushRes.PushedRefs...), WIPRef: pushRes.WIPRef, RootCommit: pushRes.RootCommit, Timestamp: time.Now().Unix()}, true)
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
		if notify.ShadowWIPUntracked != nil {
			m.ShadowWIPUntracked = cloneBoolPtr(notify.ShadowWIPUntracked)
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
	wipInterval := a.projectWIPInterval()
	now, connected := time.Now(), a.isConnected()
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
			a.recordWorkspaceSyncError(projectID, ws.Path, "resolve_relay", err, now)
			continue
		}
		refNS, shadowWIP := meta.effectiveRefNamespace(), false
		if meta.ShadowWIP != nil {
			shadowWIP = *meta.ShadowWIP
		}
		if ws.ShadowWIP != nil {
			shadowWIP = *ws.ShadowWIP
		}
		autoFF := meta.effectiveAutoFastForward()
		if strings.TrimSpace(ws.AutoFastForward) != "" {
			autoFF = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
		}
		expectedRoot := meta.ExpectedRoot
		expectedRoot = cmp.Or(expectedRoot, ws.RootCommit)
		reconcileInterval := defaultReconcile
		if a.projReconcileInterval <= 0 && meta.IntervalSec > 0 {
			reconcileInterval = time.Duration(meta.IntervalSec) * time.Second
		}
		a.projSyncMu.Lock()
		st := a.ensureWorkspaceSyncStateLocked(projectID, ws.Path)
		needFetch := st.fetchQueued
		lastDigest, pendingDigest := st.lastDigest, st.pendingDigest
		lastWIPDigest, pendingWIPDigest := st.lastWIPDigest, st.pendingWIPDigest
		pendingSince := st.pendingSince
		dueReconcile := st.lastReconcile.IsZero() || now.Sub(st.lastReconcile) >= reconcileInterval
		dueWIPCheck := st.lastWIPCheck.IsZero() || now.Sub(st.lastWIPCheck) >= wipInterval
		a.projSyncMu.Unlock()
		if (needFetch || dueReconcile) && meta.isAutoFetch() {
			if busy, op := project.IsRepoBusy(ws.Path); busy {
				a.recordWorkspaceBusyOp(projectID, ws.Path, op)
			} else {
				fctx, fcancel := context.WithTimeout(ctx, 45*time.Second)
				fres, ferr := project.FetchNodeRefs(fctx, project.FetchOptions{Dir: ws.Path, SelfNodeID: a.nodeID, RemoteName: project.DefaultRemoteName, RemoteURL: remoteURL, RefNamespace: refNS, BearerToken: bearerToken, CredEnvVar: credEnv, AutoFastForward: autoFF})
				fcancel()
				if ferr != nil {
					a.recordWorkspaceSyncError(projectID, ws.Path, "fetch", ferr, now)
				} else if fres != nil {
					if fres.Deferred {
						a.recordWorkspaceBusyOp(projectID, ws.Path, fres.BusyOp)
					} else {
						a.recordWorkspaceFetch(projectID, ws.Path, fres.SkippedFF, now, dueReconcile)
					}
				} else {
					a.recordWorkspaceFetch(projectID, ws.Path, nil, now, dueReconcile)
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
		digest, derr := project.ComputeSyncRefsDigest(dctx, ws.Path, true)
		dcancel()
		if derr != nil {
			a.recordWorkspaceSyncError(projectID, ws.Path, "refs_digest", derr, now)
			continue
		}
		if digest == "" {
			continue
		}
		effectiveWIPDigest := lastWIPDigest
		if dueWIPCheck {
			if busy, op := project.IsRepoBusy(ws.Path); busy {
				a.recordWorkspaceBusyOp(projectID, ws.Path, op)
				continue
			}
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			wipDigest, werr := project.ComputeWorktreesWIPDigest(wctx, ws.Path, shadowWIP, true)
			wcancel()
			if werr != nil {
				a.recordWorkspaceSyncError(projectID, ws.Path, "wip_digest", werr, now)
			} else if wipDigest != "" {
				a.projSyncMu.Lock()
				st.lastWIPCheck = now
				if st.lastWIPDigest == "" && wipDigest == wipCleanDigest {
					st.lastWIPDigest = wipCleanDigest
					lastWIPDigest = wipCleanDigest
				}
				a.projSyncMu.Unlock()
				effectiveWIPDigest = wipDigest
			}
		} else if pendingWIPDigest != "" {
			effectiveWIPDigest = pendingWIPDigest
		}
		refsChanged := digest != lastDigest
		wipChanged := effectiveWIPDigest != "" && effectiveWIPDigest != lastWIPDigest
		shouldPush := false
		if refsChanged || wipChanged {
			if pendingDigest != digest || pendingWIPDigest != effectiveWIPDigest {
				a.projSyncMu.Lock()
				st.pendingDigest = digest
				st.pendingWIPDigest = effectiveWIPDigest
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
		push413Digest := digest
		if effectiveWIPDigest != "" {
			push413Digest = digest + ":" + effectiveWIPDigest
		}
		a.projSyncMu.Lock()
		suppressed413 := st.shouldSuppressPush413(push413Digest, now)
		a.projSyncMu.Unlock()
		if suppressed413 {
			continue
		}
		if busy, op := project.IsRepoBusy(ws.Path); busy {
			a.recordWorkspaceBusyOp(projectID, ws.Path, op)
			continue
		}
		pctx, pcancel := context.WithTimeout(ctx, 60*time.Second)
		pres, perr := project.PushNodeRefs(pctx, project.PushOptions{Dir: ws.Path, NodeID: a.nodeID, RemoteName: project.DefaultRemoteName, RemoteURL: remoteURL, RefNamespace: refNS, BearerToken: bearerToken, CredEnvVar: credEnv, ShadowWIP: shadowWIP, IncludeUntracked: shadowWIP && meta.isShadowWIPUntracked(), SyncWorktrees: true, ExpectedRoot: expectedRoot})
		pcancel()
		if perr != nil {
			a.recordWorkspaceSyncError(projectID, ws.Path, "push", perr, now)
			if project.IsPayloadTooLargeError(perr) {
				a.projSyncMu.Lock()
				st.recordPush413Failure(push413Digest, now)
				a.projSyncMu.Unlock()
			}
			continue
		}
		if pres == nil {
			continue
		}
		if pres.Deferred {
			a.recordWorkspaceBusyOp(projectID, ws.Path, pres.BusyOp)
			continue
		}
		a.projSyncMu.Lock()
		st.clearPush413Backoff()
		a.projSyncMu.Unlock()
		pushedWIP := effectiveWIPDigest
		a.recordWorkspacePush(projectID, ws.Path, pres.RefsDigest, pushedWIP, now)
		if pres.Pushed && mode == project.RelayModeExternal {
			a.emitExternalProjectPushed(projectID, ws.ID, pres)
		}
	}
}
