package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxMeshProjectRPCFrameBytes        = 8 << 20
	defaultMeshProjectRPCTimeout       = 30 * time.Second
	meshProjectRPCFrameIOTimeout       = 15 * time.Second
	meshProjectRPCMaxServerExecTimeout = 3 * time.Minute
)

// MeshProjectRPCRequest carries a cross-node project RPC invocation over
// mesh.StreamProjectRPC, using the same action names and payload types as
// legacy node.Registry.Call ("project_probe", "project_context",
// "project_attach", "project_sync", "project_checkout").
type MeshProjectRPCRequest struct {
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args,omitempty"`
}

type meshProjectRPCServer struct {
	hub    *Hub
	mu     sync.Mutex
	node   *mesh.Node
	closed bool
}

func newMeshProjectRPCServer(h *Hub) *meshProjectRPCServer {
	return &meshProjectRPCServer{hub: h}
}

func (s *meshProjectRPCServer) AttachToNode(n *mesh.Node) {
	if s == nil || n == nil {
		return
	}
	s.mu.Lock()
	s.node = n
	s.mu.Unlock()
	n.HandleStream(mesh.StreamProjectRPC, s.handleStream)
}

func (s *meshProjectRPCServer) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	n := s.node
	s.node = nil
	s.mu.Unlock()
	if n != nil {
		n.HandleStream(mesh.StreamProjectRPC, nil)
	}
}

func writeMeshProjectRPCFrame(w io.Writer, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(raw) > maxMeshProjectRPCFrameBytes {
		return fmt.Errorf("mesh project rpc frame exceeds %d bytes", maxMeshProjectRPCFrameBytes)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(raw) > 0 {
		if _, err := w.Write(raw); err != nil {
			return err
		}
	}
	return nil
}

func readMeshProjectRPCFrame(r io.Reader, dst any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxMeshProjectRPCFrameBytes {
		return fmt.Errorf("invalid mesh project rpc frame size %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, dst)
}

func meshProjectErrorResult(err error) node.Result {
	if err == nil {
		return node.Result{OK: true}
	}
	res := node.Result{OK: false, Error: err.Error()}
	if code := project.ErrorCode(err); code != "" {
		if b, merr := json.Marshal(map[string]string{"code": code, "error": err.Error()}); merr == nil {
			res.Output = string(b)
		}
	}
	return res
}

func (s *meshProjectRPCServer) authorizePeer(peer mesh.PeerID) error {
	if s == nil || s.hub == nil {
		return errors.New("hub unavailable")
	}
	if peer.IsZero() {
		return errors.New("missing authenticated mesh peer identity")
	}
	if s.hub.isMeshPeerRevoked(peer) {
		return fmt.Errorf("%w: mesh peer %s is revoked", ErrMeshPolicyDenied, peer.ShortString())
	}
	if !s.hub.isMeshPeerTrusted(peer) {
		return fmt.Errorf("%w: mesh peer %s is not paired or trusted", ErrMeshPolicyDenied, peer.ShortString())
	}
	tier, perms, explicitPerms := s.hub.localMeshNodePermissions()
	if tier == protocol.PeerPriorityClientOnly {
		return fmt.Errorf("%w: client_only peer does not permit project operations", ErrMeshPolicyDenied)
	}
	if !meshPermAllows(perms, explicitPerms, node.PermFiles) {
		return fmt.Errorf("%w: node permissions do not permit project file access", ErrMeshPolicyDenied)
	}
	return nil
}

func (s *meshProjectRPCServer) handleStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()
	writeResp := func(res node.Result) {
		if wd, ok := stream.(interface{ SetWriteDeadline(time.Time) error }); ok {
			_ = wd.SetWriteDeadline(time.Now().Add(meshProjectRPCFrameIOTimeout))
		}
		_ = writeMeshProjectRPCFrame(stream, res)
	}
	if err := s.authorizePeer(peer); err != nil {
		writeResp(node.Result{OK: false, Error: err.Error()})
		return
	}
	rd, hasRD := stream.(interface{ SetReadDeadline(time.Time) error })
	if hasRD {
		_ = rd.SetReadDeadline(time.Now().Add(meshProjectRPCFrameIOTimeout))
	}
	var req MeshProjectRPCRequest
	if err := readMeshProjectRPCFrame(stream, &req); err != nil {
		writeResp(node.Result{OK: false, Error: err.Error()})
		return
	}
	if hasRD {
		_ = rd.SetReadDeadline(time.Time{})
	}
	if ctx == nil {
		ctx = context.Background()
	}
	execCtx, cancel := context.WithTimeout(ctx, meshProjectRPCMaxServerExecTimeout)
	defer cancel()
	var res node.Result
	switch strings.TrimSpace(req.Action) {
	case "project_probe":
		res = s.rpcProjectProbe(execCtx, req.Args)
	case "project_context":
		res = s.rpcProjectContext(execCtx, req.Args)
	case "project_attach":
		res = s.rpcProjectAttach(execCtx, req.Args)
	case "project_sync":
		res = s.rpcProjectSync(execCtx, req.Args)
	case "project_checkout":
		res = s.rpcProjectCheckout(execCtx, req.Args)
	default:
		res = node.Result{OK: false, Error: fmt.Sprintf("unsupported mesh project rpc action %q", req.Action)}
	}
	writeResp(res)
}

func (s *meshProjectRPCServer) resolveLocalDir(projectID, workspaceID, rawPath string) (string, *config.NodeWorkspaceConfig, error) {
	workspaces := s.hub.snapshotLocalWorkspaces()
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
			return "", nil, fmt.Errorf("workspace %q not found on node", wsID)
		}
	}
	if p != "" {
		if hasDotDotPathSegment(p) {
			return "", nil, fmt.Errorf("path %q contains invalid path traversal segment", rawPath)
		}
		expanded := expandHomePath(p)
		if !filepath.IsAbs(expanded) {
			return "", nil, fmt.Errorf("path %q must be an absolute path", rawPath)
		}
		clean := filepath.Clean(expanded)
		canon := evalCleanPath(clean)
		for i := range workspaces {
			if evalCleanPath(workspaces[i].Path) == canon {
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

func (s *meshProjectRPCServer) relayURLForRPC(ctx context.Context, projectID, relayMode, relayURL, credEnvVar string) (remoteURL, effectiveCredEnv string, err error) {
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
	if s.hub.mirrors == nil {
		return "", "", errors.New("mirror manager unavailable")
	}
	mirrorPath, err := s.hub.mirrors.EnsureMirror(ctx, projectID)
	if err != nil {
		return "", "", err
	}
	return mirrorPath, "", nil
}

func (s *meshProjectRPCServer) rpcProjectProbe(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectProbeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_probe args"}
	}
	dir, _, err := s.resolveLocalDir("", args.WorkspaceID, args.Path)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	probe, err := project.ProbeRepo(ctx, dir)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	b, err := json.Marshal(probe)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectContext(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectContextArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return node.Result{OK: false, Error: "invalid project_context args"}
		}
	}
	dir, ws, err := s.resolveLocalDir(args.ProjectID, args.WorkspaceID, args.Path)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	opts := project.ContextOptions{
		ProjectID: strings.TrimSpace(args.ProjectID),
		NodeID:    s.hub.localProjectNodeID(),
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
		return meshProjectErrorResult(err)
	}
	pctx.Source = project.ContextSourceNode
	b, err := json.Marshal(pctx)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectAttach(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectAttachArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_attach args"}
	}
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return meshProjectErrorResult(err)
	}
	if err := project.ValidateAutoFastForward(args.AutoFastForward); err != nil {
		return meshProjectErrorResult(err)
	}
	dir, existingWS, err := s.resolveLocalDir("", args.WorkspaceID, args.Path)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	probe, err := project.ProbeRepo(ctx, dir)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	if !probe.IsGit {
		return meshProjectErrorResult(&project.Error{
			Code:    project.ErrCodeNotGitRepo,
			Message: fmt.Sprintf("%q is not a git repository", dir),
			Err:     project.ErrNotGitRepo,
		})
	}
	workspaces := s.hub.snapshotLocalWorkspaces()
	repoCanon := evalCleanPath(probe.RepoRoot)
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
		return meshProjectErrorResult(&project.Error{
			Code:    project.ErrCodeMountConflict,
			Message: fmt.Sprintf("directory %q is already mounted to project %q (workspace %q)", existingWS.Path, existingWS.ProjectID, existingWS.ID),
			Err:     project.ErrMountConflict,
		})
	}
	if expected := strings.TrimSpace(args.ExpectedRoot); expected != "" {
		if err := project.ValidateRootCommit(expected); err != nil {
			return meshProjectErrorResult(err)
		}
		if probe.RootCommit != "" && !strings.EqualFold(probe.RootCommit, expected) {
			return meshProjectErrorResult(&project.Error{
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
		if evalCleanPath(other.Path) == repoCanon {
			continue
		}
		if info, serr := os.Stat(other.Path); serr == nil && info.IsDir() {
			return meshProjectErrorResult(&project.Error{
				Code:    project.ErrCodeNodeAlreadyMounted,
				Message: fmt.Sprintf("project %q is already mounted on this node at %q (workspace %q)", projectID, other.Path, other.ID),
				Err:     project.ErrNodeAlreadyMounted,
			})
		}
	}
	alreadyMounted := existingWS != nil && strings.TrimSpace(existingWS.ProjectID) == projectID
	remoteName := cmp.Or(strings.TrimSpace(args.RemoteName), project.DefaultRemoteName)
	if remoteURL, _, rerr := s.relayURLForRPC(ctx, projectID, args.RelayMode, args.RelayURL, args.CredEnvVar); rerr == nil && remoteURL != "" {
		if err := project.EnsureSyncRemote(ctx, probe.RepoRoot, remoteName, remoteURL); err != nil {
			return meshProjectErrorResult(err)
		}
	} else if strings.EqualFold(strings.TrimSpace(args.RelayMode), project.RelayModeExternal) {
		return meshProjectErrorResult(rerr)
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
		RootCommit:      probe.RootCommit,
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
	savedWSID, err := s.hub.upsertLocalProjectWorkspace(wsCfg)
	if err != nil {
		return meshProjectErrorResult(fmt.Errorf("save local mount: %w", err))
	}
	s.hub.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": projectID, "action": "attached"}})
	s.hub.wakeProjectSyncLoop()
	resp := node.ProjectAttachResponse{
		Attached:     true,
		Deduplicated: alreadyMounted,
		Probe:        probe,
		WorkspaceID:  savedWSID,
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectSync(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectSyncArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_sync args"}
	}
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return meshProjectErrorResult(err)
	}
	dir, ws, err := s.resolveLocalDir(projectID, args.WorkspaceID, args.Path)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	remoteURL, credEnv, err := s.relayURLForRPC(ctx, projectID, args.RelayMode, args.RelayURL, args.CredEnvVar)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	direction := strings.ToLower(strings.TrimSpace(args.Direction))
	if direction == "" {
		direction = "both"
	}
	if direction != "both" && direction != "push" && direction != "fetch" {
		return meshProjectErrorResult(&project.Error{
			Code:    project.ErrCodeInvalidConfig,
			Message: fmt.Sprintf("invalid direction %q (expected both, push, or fetch)", args.Direction),
		})
	}
	refNS := strings.TrimSpace(args.RefNamespace)
	if refNS == "" {
		refNS = project.DefaultRefNamespace
	}
	remoteName := cmp.Or(strings.TrimSpace(args.RemoteName), project.DefaultRemoteName)
	localNodeID := s.hub.localProjectNodeID()
	var resp node.ProjectSyncResponse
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
			ExpectedRoot:     strings.TrimSpace(args.ExpectedRoot),
		})
		s.hub.recordMountSync(projectID, localNodeID, dir, "", false, perr)
		if perr != nil {
			return meshProjectErrorResult(perr)
		}
		resp.Push = pushRes
		if pushRes != nil && pushRes.RefsDigest != "" && !pushRes.Deferred {
			s.hub.recordLocalMountDigest(projectID, localNodeID, dir, pushRes.RefsDigest)
		}
		if pushRes != nil && pushRes.Pushed {
			if proj, ok := s.hub.findProjectConfig(projectID); ok {
				s.hub.notifyAfterPush(proj, localNodeID, pushRes.PushedRefs)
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
		s.hub.recordMountSync(projectID, localNodeID, dir, "", false, ferr)
		if ferr != nil {
			return meshProjectErrorResult(ferr)
		}
		resp.Fetch = fetchRes
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectCheckout(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectCheckoutArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_checkout args"}
	}
	projectID := strings.TrimSpace(args.ProjectID)
	if err := project.ValidateProjectID(projectID); err != nil {
		return meshProjectErrorResult(err)
	}
	targetDir := strings.TrimSpace(args.TargetDir)
	if targetDir == "" {
		return meshProjectErrorResult(&project.Error{Code: project.ErrCodeCheckoutFailed, Message: "targetDir is required"})
	}
	if hasDotDotPathSegment(targetDir) {
		return meshProjectErrorResult(&project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q contains invalid path traversal segment", targetDir)})
	}
	expanded := expandHomePath(targetDir)
	if !filepath.IsAbs(expanded) {
		return meshProjectErrorResult(&project.Error{Code: project.ErrCodeCheckoutFailed, Message: fmt.Sprintf("targetDir %q must be an absolute path", targetDir)})
	}
	expanded = filepath.Clean(expanded)
	localNodeID := s.hub.localProjectNodeID()
	refNS := strings.TrimSpace(args.RefNamespace)
	if refNS == "" {
		refNS = project.DefaultRefNamespace
	}
	relayURL, relayCred, rerr := s.relayURLForRPC(ctx, projectID, args.RelayMode, args.RelayURL, args.RelayCredEnv)
	var res *project.CheckoutResult
	if rerr != nil {
		projCfg, ok := s.hub.findProjectConfig(projectID)
		if !ok {
			projCfg = project.ProjectConfig{ID: projectID, RootCommit: strings.TrimSpace(args.ExpectedRoot)}
		}
		meshRes, meshErr := s.hub.tryCheckoutProjectFromMeshPeer(ctx, projCfg, expanded)
		if meshErr != nil {
			return meshProjectErrorResult(rerr)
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
			projCfg, ok := s.hub.findProjectConfig(projectID)
			if !ok {
				projCfg = project.ProjectConfig{ID: projectID, RootCommit: strings.TrimSpace(args.ExpectedRoot)}
			}
			meshRes, meshErr := s.hub.tryCheckoutProjectFromMeshPeer(ctx, projCfg, expanded)
			if meshErr != nil {
				return meshProjectErrorResult(cerr)
			}
			res = meshRes
		}
	}
	var wsID string
	if args.RegisterWorkspace == nil || *args.RegisterWorkspace {
		wsName := strings.TrimSpace(args.WorkspaceName)
		if wsName == "" {
			wsName = filepath.Base(res.TargetDir)
		}
		var uerr error
		wsID, uerr = s.hub.upsertLocalProjectWorkspace(config.NodeWorkspaceConfig{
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
			return meshProjectErrorResult(fmt.Errorf("register local workspace: %w", uerr))
		}
	}
	s.hub.broadcast(Event{Type: "projects_changed", Payload: map[string]any{"projectId": projectID, "action": "checked_out"}})
	s.hub.wakeProjectSyncLoop()
	b, err := json.Marshal(node.ProjectCheckoutResponse{Checkout: res, WorkspaceID: wsID})
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

// CallMeshProjectRPC invokes a project RPC action on a remote QUIC Mesh peer.
func CallMeshProjectRPC(ctx context.Context, n *mesh.Node, peer mesh.PeerID, action string, args any, timeout time.Duration) (*node.Result, error) {
	if n == nil {
		return nil, errors.New("mesh node unavailable")
	}
	if peer.IsZero() {
		return nil, errors.New("mesh peer id is required")
	}
	if timeout <= 0 {
		timeout = defaultMeshProjectRPCTimeout
	}
	callCtx := ctx
	if callCtx == nil {
		callCtx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(callCtx, timeout)
	defer cancel()
	var rawArgs json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("marshal %s args: %w", action, err)
		}
		rawArgs = b
	}
	stream, err := n.OpenStream(callCtx, peer, mesh.StreamProjectRPC)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	if dl, ok := callCtx.Deadline(); ok {
		if dc, ok := stream.(interface{ SetDeadline(time.Time) error }); ok {
			_ = dc.SetDeadline(dl)
		}
	}
	if err := writeMeshProjectRPCFrame(stream, MeshProjectRPCRequest{Action: action, Args: rawArgs}); err != nil {
		return nil, err
	}
	var res node.Result
	if err := readMeshProjectRPCFrame(stream, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// resolveOnlineMeshProjectPeer returns the QUIC Mesh PeerID for targetNodeID
// if a mesh node is active, the peer is known, not self, not revoked, not
// marked client_only, and currently reachable/online over QUIC Mesh.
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
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found {
			if protocol.EffectivePriorityTier(info.PriorityTier) == protocol.PeerPriorityClientOnly {
				return mesh.ZeroPeerID, false
			}
		}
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

// callRemoteProjectRPC routes a cross-node project RPC ("project_probe",
// "project_context", "project_attach", "project_sync", "project_checkout") to
// either a connected legacy WebSocket node in h.nodes or an online QUIC Mesh
// peer over mesh.StreamProjectRPC.
func (h *Hub) callRemoteProjectRPC(ctx context.Context, targetNodeID, action string, args any, timeout time.Duration) (*node.Result, error) {
	id := strings.TrimSpace(targetNodeID)
	if h == nil || id == "" {
		return nil, fmt.Errorf("node %q is offline: %w", id, ErrNodeOffline)
	}
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			if !slices.Contains(info.Permissions, node.PermFiles) {
				return nil, fmt.Errorf("node %q does not have %q permission enabled", id, node.PermLabel(node.PermFiles))
			}
			res, _, err := h.nodes.Call(ctx, id, action, args, timeout)
			return res, err
		}
	}
	peerID, ok := h.resolveOnlineMeshProjectPeer(id)
	if !ok {
		return nil, fmt.Errorf("node %q is offline: %w", id, ErrNodeOffline)
	}
	res, err := CallMeshProjectRPC(ctx, h.MeshNode(), peerID, action, args, timeout)
	if err != nil {
		if errors.Is(err, mesh.ErrUnknownPeer) || errors.Is(err, mesh.ErrNodeClosed) {
			return nil, fmt.Errorf("node %q is offline: %w", id, ErrNodeOffline)
		}
		return nil, err
	}
	return res, nil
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
			return out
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
	return nil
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
