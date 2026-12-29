package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type workspaceProxyCaptureWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *workspaceProxyCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *workspaceProxyCaptureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.body.Len() < 1<<20 {
		w.body.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

func formatRemoteDisplayPath(p, homeDir string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return ""
	}
	home := filepath.Clean(strings.TrimSpace(homeDir))
	if home == "" || home == "." {
		return clean
	}
	if clean == home {
		return "~"
	}
	prefix := home + string(os.PathSeparator)
	if strings.HasPrefix(clean, prefix) {
		return "~" + string(os.PathSeparator) + strings.TrimPrefix(clean, prefix)
	}
	return clean
}

func nodeWorkspacesToViews(list []node.NodeWorkspace, homeDir string) []hub.NodeWorkspaceView {
	out := make([]hub.NodeWorkspaceView, 0, len(list))
	for _, ws := range list {
		p := strings.TrimSpace(ws.Path)
		if p == "" {
			continue
		}
		name := cmp.Or(strings.TrimSpace(ws.Name), filepath.Base(p))
		out = append(out, hub.NodeWorkspaceView{
			ID:          strings.TrimSpace(ws.ID),
			Name:        name,
			Path:        p,
			DisplayPath: formatRemoteDisplayPath(p, homeDir),
			ProjectID:   strings.TrimSpace(ws.ProjectID),
			Exists:      true,
		})
	}
	return out
}

func (s *HTTPServer) invalidatePeerWorkspacesCache(peerID string, updated []hub.NodeWorkspaceView) {
	s.invalidatePeerWorkspacePolicyCache(peerID, nil, updated)
}

func (s *HTTPServer) invalidatePeerWorkspacePolicyCache(peerID string, restrictWorkspaces *bool, updated []hub.NodeWorkspaceView) {
	if s == nil {
		return
	}
	id := strings.TrimSpace(peerID)
	if id != "" {
		s.fleetObsMu.Lock()
		if obs, ok := s.fleetPeerObs[id]; ok {
			if restrictWorkspaces != nil {
				obs.RestrictWorkspaces = *restrictWorkspaces
			}
			if updated != nil {
				existingByID := make(map[string]cluster.PeerWorkspace, len(obs.Workspaces))
				for _, existing := range obs.Workspaces {
					existingByID[existing.ID] = existing
				}
				nextWS := make([]cluster.PeerWorkspace, 0, len(updated))
				for _, u := range updated {
					if prev, exists := existingByID[u.ID]; exists {
						prev.Name = u.Name
						prev.Path = u.Path
						nextWS = append(nextWS, prev)
					} else {
						nextWS = append(nextWS, cluster.PeerWorkspace{
							ID:        u.ID,
							Name:      u.Name,
							Path:      u.Path,
							ProjectID: u.ProjectID,
						})
					}
				}
				obs.Workspaces = nextWS
				if s.hub != nil {
					capWS := make([]execplane.WorkspaceCap, 0, len(nextWS))
					for _, ws := range nextWS {
						syncEnabled := strings.TrimSpace(ws.ProjectID) != "" && (ws.SyncEnabled == nil || *ws.SyncEnabled)
						isGit := ws.IsGit || strings.TrimSpace(ws.ProjectID) != ""
						capWS = append(capWS, execplane.WorkspaceCap{
							ID:          ws.ID,
							Name:        ws.Name,
							Path:        ws.Path,
							ProjectID:   ws.ProjectID,
							IsGit:       isGit,
							SyncEnabled: syncEnabled,
						})
					}
					s.hub.UpdateDeviceMeshCapabilityWorkspaces(id, capWS)
				}
			}
			s.fleetPeerObs[id] = obs
		}
		s.fleetObsMu.Unlock()
		if restrictWorkspaces != nil && s.hub != nil {
			s.hub.UpdateDeviceMeshCapabilityRestriction(id, *restrictWorkspaces)
		}
	}
	s.invalidateSettingsTopoCache()
	s.fleetRuntime().InvalidateStatus()
	s.wakeFleetHeartbeat()
}

func (s *HTTPServer) tryHandleLegacyWSNodeWorkspaces(w http.ResponseWriter, r *http.Request, op string) bool {
	rawPeerID := s.extractTargetPeerID(r)
	if s.isSelfPeerTarget(rawPeerID) {
		return false
	}
	cleanPeerID := normalizePeerTargetID(rawPeerID)
	if _, isMeshPeer := s.findPeerHost(cleanPeerID); isMeshPeer {
		return false
	}
	info, ok := s.nodes().Get(cleanPeerID)
	if !ok {
		return false
	}
	if !canPrincipalProxyPeer(authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "remote host management requires admin privileges",
			"code":  "peer_proxy_forbidden",
		})
		return true
	}
	switch op {
	case "list":
		writeJSON(w, http.StatusOK, hub.NodeWorkspacesSnapshot{
			HomeDir:            info.HomeDir,
			RestrictWorkspaces: info.RestrictWorkspaces,
			Workspaces:         nodeWorkspacesToViews(info.Workspaces, info.HomeDir),
		})
		return true
	case "add":
		var body struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return true
		}
		res, _, err := s.nodes().Call(r.Context(), info.ID, "workspace_add", node.WorkspaceAddArgs{Path: body.Path, Name: body.Name}, 15*time.Second)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return true
		}
		if res == nil || !res.OK {
			msg := "failed to add workspace on remote node"
			if res != nil && strings.TrimSpace(res.Error) != "" {
				msg = strings.TrimSpace(res.Error)
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg})
			return true
		}
		var rpcOut node.WorkspaceAddResult
		_ = json.Unmarshal([]byte(res.Output), &rpcOut)
		wsViews := nodeWorkspacesToViews(rpcOut.Workspaces, info.HomeDir)
		addedView := hub.NodeWorkspaceView{
			ID:          rpcOut.Workspace.ID,
			Name:        rpcOut.Workspace.Name,
			Path:        rpcOut.Workspace.Path,
			DisplayPath: formatRemoteDisplayPath(rpcOut.Workspace.Path, info.HomeDir),
			ProjectID:   rpcOut.Workspace.ProjectID,
			Exists:      true,
		}
		s.invalidateSettingsTopoCache()
		writeJSON(w, http.StatusOK, map[string]any{
			"workspace":          addedView,
			"workspaces":         wsViews,
			"restrictWorkspaces": rpcOut.RestrictWorkspaces,
		})
		return true
	case "remove":
		wsID := strings.TrimSpace(r.PathValue("id"))
		res, _, err := s.nodes().Call(r.Context(), info.ID, "workspace_remove", node.WorkspaceRemoveArgs{ID: wsID}, 15*time.Second)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return true
		}
		if res == nil || !res.OK {
			if res != nil && strings.TrimSpace(res.ErrorCode) == protocol.ErrCodeWorkspaceBoundToProject {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error": res.Error,
					"code":  protocol.ErrCodeWorkspaceBoundToProject,
				})
				return true
			}
			msg := "failed to remove workspace on remote node"
			if res != nil && strings.TrimSpace(res.Error) != "" {
				msg = strings.TrimSpace(res.Error)
			}
			status := http.StatusBadRequest
			if strings.Contains(strings.ToLower(msg), "not found") {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]any{"error": msg})
			return true
		}
		var rpcOut node.WorkspaceRemoveResult
		_ = json.Unmarshal([]byte(res.Output), &rpcOut)
		s.invalidateSettingsTopoCache()
		writeJSON(w, http.StatusOK, map[string]any{
			"removed":            true,
			"workspaces":         nodeWorkspacesToViews(rpcOut.Workspaces, info.HomeDir),
			"restrictWorkspaces": rpcOut.RestrictWorkspaces,
		})
		return true
	case "grant_once":
		var body hub.TempWorkspaceGrantRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return true
		}
		res, _, err := s.nodes().Call(r.Context(), info.ID, "workspace_grant_once", node.WorkspaceGrantOnceArgs{
			Path:       body.Path,
			TaskID:     body.TaskID,
			PeerID:     body.PeerID,
			TTLSeconds: body.TTLSeconds,
		}, 15*time.Second)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return true
		}
		if res == nil || !res.OK {
			msg := "failed to register temporary workspace grant on remote node"
			if res != nil && strings.TrimSpace(res.Error) != "" {
				msg = strings.TrimSpace(res.Error)
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg})
			return true
		}
		var rpcOut node.WorkspaceGrantOnceResult
		_ = json.Unmarshal([]byte(res.Output), &rpcOut)
		writeJSON(w, http.StatusOK, rpcOut)
		return true
	case "set_policy":
		var body struct {
			RestrictWorkspaces bool `json:"restrictWorkspaces"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return true
		}
		res, _, err := s.nodes().Call(r.Context(), info.ID, "workspace_set_policy", node.WorkspaceSetPolicyArgs{
			RestrictWorkspaces: body.RestrictWorkspaces,
		}, 15*time.Second)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return true
		}
		if res == nil || !res.OK {
			msg := "failed to update workspace policy on remote node"
			if res != nil && strings.TrimSpace(res.Error) != "" {
				msg = strings.TrimSpace(res.Error)
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg})
			return true
		}
		var rpcOut node.WorkspaceSetPolicyResult
		_ = json.Unmarshal([]byte(res.Output), &rpcOut)
		home := cmp.Or(strings.TrimSpace(rpcOut.HomeDir), info.HomeDir)
		s.invalidateSettingsTopoCache()
		writeJSON(w, http.StatusOK, hub.NodeWorkspacesSnapshot{
			HomeDir:            home,
			RestrictWorkspaces: rpcOut.RestrictWorkspaces,
			Workspaces:         nodeWorkspacesToViews(rpcOut.Workspaces, home),
		})
		return true
	}
	return false
}

func (s *HTTPServer) handleListNodeWorkspaces(w http.ResponseWriter, r *http.Request) {
	if s.tryHandleLegacyWSNodeWorkspaces(w, r, "list") {
		return
	}
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.hub.ListNodeWorkspaces())
}

func (s *HTTPServer) handleAddNodeWorkspace(w http.ResponseWriter, r *http.Request) {
	if !canPrincipalProxyPeer(authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "managing authorized workspaces requires admin privileges",
			"code":  "forbidden",
		})
		return
	}
	if s.tryHandleLegacyWSNodeWorkspaces(w, r, "add") {
		return
	}
	rawPeerID := s.extractTargetPeerID(r)
	if !s.isSelfPeerTarget(rawPeerID) {
		cw := &workspaceProxyCaptureWriter{ResponseWriter: w}
		if s.tryProxyPeerRequest(cw, r, PeerProxyOptions{}) {
			if cw.status >= 200 && cw.status < 300 {
				var parsed struct {
					Workspaces []hub.NodeWorkspaceView `json:"workspaces"`
				}
				_ = json.Unmarshal(cw.body.Bytes(), &parsed)
				s.invalidatePeerWorkspacesCache(normalizePeerTargetID(rawPeerID), parsed.Workspaces)
			}
			return
		}
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ws, all, err := s.hub.AddNodeWorkspace(body.Path, body.Name)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateSettingsTopoCache()
	s.fleetRuntime().InvalidateStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":          ws,
		"workspaces":         all,
		"restrictWorkspaces": s.hub.RestrictWorkspaces(),
	})
}

func (s *HTTPServer) handleDeleteNodeWorkspace(w http.ResponseWriter, r *http.Request) {
	if !canPrincipalProxyPeer(authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "managing authorized workspaces requires admin privileges",
			"code":  "forbidden",
		})
		return
	}
	if s.tryHandleLegacyWSNodeWorkspaces(w, r, "remove") {
		return
	}
	rawPeerID := s.extractTargetPeerID(r)
	if !s.isSelfPeerTarget(rawPeerID) {
		cw := &workspaceProxyCaptureWriter{ResponseWriter: w}
		if s.tryProxyPeerRequest(cw, r, PeerProxyOptions{}) {
			if cw.status >= 200 && cw.status < 300 {
				var parsed struct {
					Workspaces []hub.NodeWorkspaceView `json:"workspaces"`
				}
				_ = json.Unmarshal(cw.body.Bytes(), &parsed)
				s.invalidatePeerWorkspacesCache(normalizePeerTargetID(rawPeerID), parsed.Workspaces)
			}
			return
		}
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	if wsID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workspace id is required"})
		return
	}
	all, err := s.hub.RemoveNodeWorkspace(wsID)
	if err != nil {
		if errors.Is(err, hub.ErrWorkspaceBoundToProject) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": err.Error(),
				"code":  protocol.ErrCodeWorkspaceBoundToProject,
			})
			return
		}
		if errors.Is(err, hub.ErrNodeWorkspaceNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateSettingsTopoCache()
	s.fleetRuntime().InvalidateStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"removed":            true,
		"workspaces":         all,
		"restrictWorkspaces": s.hub.RestrictWorkspaces(),
	})
}

func (s *HTTPServer) handleSetNodeWorkspacePolicy(w http.ResponseWriter, r *http.Request) {
	if !canPrincipalProxyPeer(authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "managing authorized workspaces requires admin privileges",
			"code":  "forbidden",
		})
		return
	}
	if s.tryHandleLegacyWSNodeWorkspaces(w, r, "set_policy") {
		return
	}
	rawPeerID := s.extractTargetPeerID(r)
	if !s.isSelfPeerTarget(rawPeerID) {
		cw := &workspaceProxyCaptureWriter{ResponseWriter: w}
		if s.tryProxyPeerRequest(cw, r, PeerProxyOptions{}) {
			if cw.status >= 200 && cw.status < 300 {
				var parsed hub.NodeWorkspacesSnapshot
				if json.Unmarshal(cw.body.Bytes(), &parsed) == nil {
					restrict := parsed.RestrictWorkspaces
					s.invalidatePeerWorkspacePolicyCache(normalizePeerTargetID(rawPeerID), &restrict, parsed.Workspaces)
				}
			}
			return
		}
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		RestrictWorkspaces bool `json:"restrictWorkspaces"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	snap, err := s.hub.SetNodeWorkspaceRestriction(body.RestrictWorkspaces)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateSettingsTopoCache()
	s.fleetRuntime().InvalidateStatus()
	writeJSON(w, http.StatusOK, snap)
}

func (s *HTTPServer) handleGrantNodeWorkspaceOnce(w http.ResponseWriter, r *http.Request) {
	if !canPrincipalProxyPeer(authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "temporary workspace grants require trusted peer or admin privileges",
			"code":  "forbidden",
		})
		return
	}
	if s.tryHandleLegacyWSNodeWorkspaces(w, r, "grant_once") {
		return
	}
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var req hub.TempWorkspaceGrantRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	grant, err := s.hub.GrantTempWorkspaceOnce(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, grant)
}

func (s *HTTPServer) addRemoteWorkspaceViaHTTP(ctx context.Context, deviceID, path, name string) error {
	cleanID := normalizePeerTargetID(deviceID)
	peer, ok := s.findPeerHost(cleanID)
	if !ok {
		return fmt.Errorf("peer %q not configured for HTTP proxy", cleanID)
	}
	var resp struct {
		Workspaces []hub.NodeWorkspaceView `json:"workspaces"`
	}
	if err := s.callPeerJSON(ctx, peer.ID, http.MethodPost, "/api/node/workspaces", map[string]any{
		"path": path,
		"name": name,
	}, &resp); err != nil {
		return err
	}
	s.invalidatePeerWorkspacesCache(peer.ID, resp.Workspaces)
	return nil
}

func (s *HTTPServer) grantRemoteWorkspaceOnceViaHTTP(ctx context.Context, deviceID string, req hub.TempWorkspaceGrantRequest) error {
	cleanID := normalizePeerTargetID(deviceID)
	peer, ok := s.findPeerHost(cleanID)
	if !ok {
		return fmt.Errorf("peer %q not configured for HTTP proxy", cleanID)
	}
	return s.callPeerJSON(ctx, peer.ID, http.MethodPost, "/api/node/workspaces/grant-once", req, nil)
}
