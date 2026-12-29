package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func isEphemeralBotSessionHex(s string) bool {
	if len(s) < 6 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isEphemeralTaskSessionID(s string) bool {
	if len(s) <= 5 || !strings.HasPrefix(s, "task-") {
		return false
	}
	for i := 5; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func sanitizeBrowserTaskSegment(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := b.String()
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", "_")
	}
	for strings.HasSuffix(strings.ToLower(s), ".lock") {
		s = s[:len(s)-5]
	}
	s = strings.Trim(s, ".")
	s = strings.TrimLeft(s, "-")
	return s
}

func isAllowedScopedEphemeralBrowserSession(botID, taskID, raw string) bool {
	sess := strings.TrimSpace(raw)
	if sess == "" {
		return false
	}
	if botID = strings.TrimSpace(botID); botID != "" {
		prefix := "bot-" + botID + "-"
		if strings.HasPrefix(sess, prefix) {
			return isEphemeralBotSessionHex(sess[len(prefix):])
		}
	}
	if isEphemeralTaskSessionID(sess) {
		if tid := strings.TrimSpace(taskID); tid != "" {
			return sess == "task-"+tid || sess == "task-"+sanitizeBrowserTaskSegment(tid)
		}
		return true
	}
	return false
}

func (s *HTTPServer) nodes() *node.Registry {
	var reg *node.Registry
	if s.hub != nil && s.hub.Nodes() != nil {
		reg = s.hub.Nodes()
	} else {
		s.nodesOnce.Do(func() { s.fallbackNodes = node.NewRegistry(nil) })
		reg = s.fallbackNodes
	}
	reg.SetUpdateOfferProvider(func() node.NodeUpdateOffer {
		mgr := s.updateManager()
		target := mgr.InstallTarget()
		return node.NodeUpdateOffer{Version: mgr.CurrentVersion(), Commit: protocol.BuildCommit, OS: runtime.GOOS, Arch: runtime.GOARCH, InstallKind: target.Kind, MinNodeVersion: protocol.MinNodeVersion, SelfBundleAvailable: target.Supported}
	})
	reg.SetDiagLogHandler(func(nodeID, nodeName string, entries []diaglog.Entry) {
		st := s.diagLogs()
		if st == nil || len(entries) == 0 {
			return
		}
		batch := make([]diaglog.Entry, len(entries))
		copy(batch, entries)
		for i := range batch {
			batch[i].Source, batch[i].SourceID = "node", nodeID
			zzIf(strings.TrimSpace(batch[i].SourceName) == "", func() { batch[i].SourceName = nodeName })
		}
		st.AppendBatch(batch)
	})
	return reg
}
func (s *HTTPServer) handleNodes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"nodes": s.nodes().List()})
}
func (s *HTTPServer) handlePatchNode(w http.ResponseWriter, r *http.Request) {
	s.handlePatchHostOrNode(w, r, true)
}
func (s *HTTPServer) handleNodeWS(w http.ResponseWriter, r *http.Request) {
	if !s.enforceNodeProtocol(w, r, 0) {
		return
	}
	auth, resetCh := s.nodeAuthForRequest(r), s.sseResetChan()
	if auth.TokenID == "" {
		select {
		case <-resetCh:
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "token rotated"})
			return
		default:
		}
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	wsCtx, wsCancel := context.WithCancel(r.Context())
	defer wsCancel()
	if auth.TokenID == "" {
		go func() {
			select {
			case <-resetCh:
				wsCancel()
				_ = conn.Close(websocket.StatusPolicyViolation, "token rotated")
			case <-wsCtx.Done():
			}
		}()
	}
	s.nodes().ServeWSWithAuth(wsCtx, conn, auth)
}
func (s *HTTPServer) handleLocalNodeStub(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"available": false})
}
func (s *HTTPServer) handleNodePoll(w http.ResponseWriter, r *http.Request) {
	var req node.PollRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if !s.enforceNodeProtocol(w, r, req.ProtocolVersion) {
		return
	}
	cmd, err := s.nodes().PollWithAuth(r.Context(), req, 25*time.Second, s.nodeAuthForRequest(r))
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		status := http.StatusBadRequest
		zzIf(strings.Contains(err.Error(), "credential") || strings.Contains(err.Error(), "bound to node"), func() { status = http.StatusForbidden })
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if cmd == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, cmd)
}
func (s *HTTPServer) handleNodeResult(w http.ResponseWriter, r *http.Request) {
	if !s.enforceNodeProtocol(w, r, 0) {
		return
	}
	var res node.Result
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&res); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	senderNodeID := strings.TrimSpace(res.NodeID)
	if p := authPrincipalFromRequest(r); p.Kind == principalDevice && p.TokenID != "" {
		boundID, ok := s.nodes().NodeIDForToken(p.TokenID)
		if !ok {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "device token is not bound to a registered node"})
			return
		}
		if senderNodeID != "" && senderNodeID != boundID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "result nodeId does not match authenticated device"})
			return
		}
		senderNodeID, res.NodeID = boundID, boundID
	}
	ok := s.nodes().DeliverFromNode(senderNodeID, res)
	writeJSON(w, http.StatusOK, map[string]any{"delivered": ok})
}
func (s *HTTPServer) handleNodeDisconnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	s.nodes().Disconnect(req.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) resolveTargetNodeInfo(nodeID string) (node.NodeInfo, bool) {
	if id := strings.TrimSpace(nodeID); id != "" {
		lookup, spec := id, desktop.ParseTarget(id)
		switch spec.Kind {
		case desktop.TargetKindNode:
			if nid := strings.TrimSpace(spec.NodeID); nid != "" {
				lookup = nid
			}
		case desktop.TargetKindHost:
			if !spec.IsLocalFor(s.selfHostID()) {
				if hid := strings.TrimSpace(spec.HostID); hid != "" {
					lookup = hid
				}
			}
		}
		if info, ok := s.nodes().ResolveConnected(lookup); ok {
			return info, true
		}
		return s.nodes().Get(lookup)
	}
	var sole node.NodeInfo
	count := 0
	for _, n := range s.nodes().List() {
		if n.Connected {
			sole = n
			count++
			if count > 1 {
				return node.NodeInfo{}, false
			}
		}
	}
	if count == 1 {
		return sole, true
	}
	return node.NodeInfo{}, false
}
func (s *HTTPServer) handleNodeCall(w http.ResponseWriter, r *http.Request) {
	rawNodeID := strings.TrimSpace(r.PathValue("id"))
	zzIf(rawNodeID == "_default", func() { rawNodeID = "" })
	nodeID := rawNodeID
	if nodeID != "" {
		if info, ok := s.resolveTargetNodeInfo(nodeID); ok && info.Connected {
			nodeID = info.ID
		} else if spec := desktop.ParseTarget(nodeID); spec.Kind == desktop.TargetKindHost && !spec.IsLocalFor(s.selfHostID()) && strings.TrimSpace(spec.HostID) != "" {
			nodeID = strings.TrimSpace(spec.HostID)
		} else if spec.Kind == desktop.TargetKindNode && strings.TrimSpace(spec.NodeID) != "" {
			nodeID = strings.TrimSpace(spec.NodeID)
		}
	}
	var req struct {
		Action     string          `json:"action"`
		Args       json.RawMessage `json:"args"`
		TimeoutSec int             `json:"timeoutSec"`
		BotID      string          `json:"botId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	p, action := authPrincipalFromRequest(r), strings.TrimSpace(req.Action)
	if p.Kind == principalDevice && (strings.HasPrefix(action, "project_") || strings.HasPrefix(action, "worktree_") || strings.HasPrefix(action, "workspace_") || strings.HasPrefix(action, "mcp.")) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "device token is not permitted to invoke project, worktree, workspace, or MCP RPCs", "code": "forbidden"})
		return
	}
	isScoped := p.Kind == principalScoped
	if isScoped && (strings.HasPrefix(action, "worktree_") || strings.HasPrefix(action, "workspace_")) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "worktree and workspace RPCs are internal; use task, ripple, or workspace APIs instead", "code": "forbidden"})
		return
	}
	var enforcedSlot string
	if isScoped {
		if req.BotID = p.BotID; strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
			switch action {
			case "exec", "file_read", "file_write", "file_list":
			default:
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "action not permitted for computer_use worker"})
				return
			}
			allowedNode, allowedSlot, matched := matchComputerUseNodeTarget(p.DeviceID, rawNodeID, s.selfHostID())
			if allowedNode == "" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use worker is not authorized for remote nodes"})
				return
			}
			if !matched {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use worker is bound to a different device"})
				return
			}
			nodeID = allowedNode
			if info, ok := s.resolveTargetNodeInfo(allowedNode); ok && info.Connected {
				nodeID = info.ID
			}
			enforcedSlot = allowedSlot
		} else {
			switch action {
			case "project_attach", "project_checkout":
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "action requires admin privileges", "code": "forbidden"})
				return
			}
		}
	}
	timeout := time.Duration(req.TimeoutSec) * time.Second
	zzIf(timeout <= 0, func() { timeout = 60 * time.Second })
	callArgs := req.Args
	if isScoped && action == "project_sync" {
		if s.hub == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
			return
		}
		var syncArgs node.ProjectSyncArgs
		if err := json.Unmarshal(callArgs, &syncArgs); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid project_sync args"})
			return
		}
		proj, ok := s.hub.ProjectConfig(syncArgs.ProjectID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("project %q not found", syncArgs.ProjectID), "code": "project_not_found"})
			return
		}
		if !p.canAccessProject(proj.ID) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot is not permitted to access this project", "code": "project_forbidden"})
			return
		}
		dir := strings.ToLower(strings.TrimSpace(syncArgs.Direction))
		switch dir {
		case "", "both", "push", "fetch":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid sync direction %q", syncArgs.Direction), "code": project.ErrCodeInvalidConfig})
			return
		}
		sanitized := node.ProjectSyncArgs{ProjectID: proj.ID, WorkspaceID: strings.TrimSpace(syncArgs.WorkspaceID), Path: "", Direction: dir, RemoteName: project.DefaultRemoteName, RelayMode: proj.Relay.EffectiveMode(), RelayURL: proj.Relay.URL, RefNamespace: proj.Relay.EffectiveRefNamespace(), CredEnvVar: proj.Relay.CredEnvVar, ShadowWIP: nil, AutoFastForward: proj.Sync.EffectiveAutoFastForward(), ExpectedRoot: proj.RootCommit}
		b, err := json.Marshal(sanitized)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to encode project_sync args"})
			return
		}
		callArgs = b
	}
	if req.BotID != "" && s.hub != nil {
		session, isolated, boundNodeID, boundSlot := s.hub.GetBotBrowserInfo(req.BotID)
		zzIf(nodeID == "" && boundNodeID != "", func() { nodeID = boundNodeID })
		targetNode, hasTargetNode := s.resolveTargetNodeInfo(nodeID)
		if boundSlot != "" && (nodeID == "" || nodeID == boundNodeID) && hasTargetNode && !targetNode.HasCapability(protocol.CapNodeVirtualSlots) {
			writeNodeUpgradeErr(w, http.StatusUnprocessableEntity, fmt.Sprintf("remote node %q is outdated and does not support dedicated virtual screens; upgrade the node or bind its main desktop in Bot Details", targetNode.ID), protocol.CapNodeVirtualSlots)
			return
		}
		if req.Action == "exec" {
			var m map[string]any
			if len(callArgs) == 0 || json.Unmarshal(callArgs, &m) == nil {
				zzIf(m == nil, func() { m = make(map[string]any) })
				if isScoped {
					if envMap, ok := m["env"].(map[string]any); ok && envMap != nil {
						delete(envMap, "AGENT_BROWSER_PROFILE")
						delete(envMap, "BOT_HUB_BOT_ID")
					}
					delete(m, "browserProfileBotId")
					delete(m, "desktopSlot")
				}
				isEphemeralBrowserSession := false
				if !hasTargetNode || targetNode.HasCapability(protocol.CapNodeExecEnv) {
					envMap, _ := m["env"].(map[string]any)
					zzIf(envMap == nil, func() { envMap = make(map[string]any) })
					callerSess, _ := envMap["AGENT_BROWSER_SESSION"].(string)
					callerSess = strings.TrimSpace(callerSess)
					if isScoped {
						envMap["PEBBLE_BOT_ID"] = req.BotID
						delete(envMap, "BOT_HUB_BOT_ID")
						delete(envMap, "AGENT_BROWSER_PROFILE")
						if isAllowedScopedEphemeralBrowserSession(req.BotID, p.TaskID, callerSess) {
							envMap["AGENT_BROWSER_SESSION"] = callerSess
							isEphemeralBrowserSession = true
						} else if session != "" {
							envMap["AGENT_BROWSER_SESSION"] = session
						} else {
							delete(envMap, "AGENT_BROWSER_SESSION")
						}
					} else {
						if _, hasPebble := envMap["PEBBLE_BOT_ID"]; !hasPebble {
							if _, hasLegacy := envMap["BOT_HUB_BOT_ID"]; !hasLegacy {
								envMap["PEBBLE_BOT_ID"] = req.BotID
							}
						}
						if isAllowedScopedEphemeralBrowserSession(req.BotID, p.TaskID, callerSess) {
							isEphemeralBrowserSession = true
						}
						if _, ok := envMap["AGENT_BROWSER_SESSION"]; !ok && session != "" {
							envMap["AGENT_BROWSER_SESSION"] = session
						}
					}
					m["env"] = envMap
				}
				if isolated && !isEphemeralBrowserSession && (!hasTargetNode || targetNode.HasCapability(protocol.CapNodeBrowserProfile)) {
					if isScoped {
						m["browserProfileBotId"] = req.BotID
					} else if _, ok := m["browserProfileBotId"]; !ok {
						m["browserProfileBotId"] = req.BotID
					}
				}
				if effectiveSlot := zzPick(enforcedSlot != "", enforcedSlot, boundSlot); effectiveSlot != "" && (enforcedSlot != "" || nodeID == "" || nodeID == boundNodeID) && (!hasTargetNode || targetNode.HasCapability(protocol.CapNodeVirtualSlots)) {
					if isScoped {
						m["desktopSlot"] = effectiveSlot
					} else if _, ok := m["desktopSlot"]; !ok {
						m["desktopSlot"] = effectiveSlot
					}
				}
				if b, merr := json.Marshal(m); merr == nil {
					callArgs = b
				}
			} else if isScoped {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid exec args"})
				return
			}
		}
	}
	effPermMode := s.resolveNodeCallPermissionMode(p, req.BotID)
	if action == "exec" || action == "file_read" || action == "file_write" || action == "file_list" {
		var m map[string]any
		if len(callArgs) == 0 || json.Unmarshal(callArgs, &m) == nil {
			zzIf(m == nil, func() { m = make(map[string]any) })
			if existing, _ := m["permissionMode"].(string); isScoped || strings.TrimSpace(existing) == "" {
				m["permissionMode"] = effPermMode
				if b, merr := json.Marshal(m); merr == nil {
					callArgs = b
				}
			} else if norm, err := config.NormalizePermissionMode(existing); err == nil && norm != "" {
				effPermMode = norm
			}
		}
	}
	if action == "exec" && s.hub != nil && s.hub.MeshNode() != nil {
		var execArgs struct {
			Command             string            `json:"command"`
			Cwd                 string            `json:"cwd"`
			Workdir             string            `json:"workdir"`
			Env                 map[string]string `json:"env"`
			DesktopSlot         string            `json:"desktopSlot"`
			BrowserProfileBotID string            `json:"browserProfileBotId"`
		}
		if json.Unmarshal(callArgs, &execArgs) == nil && strings.TrimSpace(execArgs.DesktopSlot) == "" && strings.TrimSpace(execArgs.BrowserProfileBotID) == "" {
			effNodeID := strings.TrimSpace(nodeID)
			if effNodeID == "" {
				if sole, ok := s.resolveTargetNodeInfo(""); ok {
					effNodeID = strings.TrimSpace(sole.ID)
				}
			}
			if effNodeID != "" && s.hub.HasRemoteMeshPeer(effNodeID) {
				cwd := strings.TrimSpace(execArgs.Cwd)
				zzIf(cwd == "", func() { cwd = strings.TrimSpace(execArgs.Workdir) })
				shellReq := execplane.ShellRequest{Command: execArgs.Command, Cwd: cwd, PermissionMode: effPermMode, Env: execArgs.Env, TimeoutSec: req.TimeoutSec}
				sr, shellErr := s.hub.RunRemoteShell(r.Context(), effNodeID, shellReq)
				if werr, isWSUnauth := protocol.AsWorkspaceNotAuthorized(shellErr); isWSUnauth {
					targetPath := strings.TrimSpace(werr.Path)
					zzIf(targetPath == "", func() { targetPath = cwd })
					authReq := s.buildNodeCallWorkspaceAuthReq(p, req.BotID, effNodeID, targetPath, action)
					if authErr := s.hub.HandleWorkspaceNotAuthorized(r.Context(), authReq, shellErr); authErr != nil {
						writeJSON(w, http.StatusForbidden, map[string]any{
							"error": authErr.Error(),
							"code":  protocol.ErrCodeWorkspaceNotAuthorized,
						})
						return
					}
					sr, shellErr = s.hub.RunRemoteShell(r.Context(), effNodeID, shellReq)
				}
				if shellErr == nil && sr != nil {
					writeJSON(w, http.StatusOK, &node.Result{NodeID: effNodeID, OK: sr.OK, Output: sr.Output, ExitCode: sr.ExitCode, Error: sr.Error})
					return
				}
				if errors.Is(shellErr, hub.ErrMeshPolicyDenied) {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": shellErr.Error()})
					return
				}
				if info, hasWSNode := s.nodes().Get(effNodeID); !hasWSNode || !info.Connected {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": shellErr.Error()})
					return
				}
			}
		}
	}
	res, resolvedID, err := s.nodes().Call(r.Context(), nodeID, req.Action, callArgs, timeout)
	if err == nil && res != nil && !res.OK && strings.TrimSpace(res.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized && s.hub != nil {
		targetPath := strings.TrimSpace(res.ErrorPath)
		if targetPath == "" {
			targetPath = extractNodeCallPath(callArgs)
		}
		targetDev := resolvedID
		zzIf(targetDev == "", func() { targetDev = nodeID })
		authReq := s.buildNodeCallWorkspaceAuthReq(p, req.BotID, targetDev, targetPath, action)
		origErr := &protocol.WorkspaceNotAuthorizedError{Path: targetPath, Message: res.Error}
		if authErr := s.hub.HandleWorkspaceNotAuthorized(r.Context(), authReq, origErr); authErr != nil {
			res.Error = authErr.Error()
		} else {
			res, resolvedID, err = s.nodes().Call(r.Context(), nodeID, req.Action, callArgs, timeout)
		}
	}
	if err != nil {
		var ue *protocol.UpgradeError
		if errors.As(err, &ue) && ue != nil {
			writeJSON(w, http.StatusUpgradeRequired, protocol.WriteErrorPayload(err))
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if res != nil && res.OK && res.DataBase64 != "" {
		if path, saveErr := s.saveNodeBinary(req.BotID, resolvedID, res); saveErr == nil {
			res.SavedPath, res.DataBase64 = path, ""
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) resolveNodeCallPermissionMode(p authPrincipal, reqBotID string) string {
	if s != nil && s.hub != nil {
		if tid := strings.TrimSpace(p.TaskID); tid != "" {
			if pm, ok := s.hub.LookupTaskPermissionMode(tid); ok && pm != "" {
				return pm
			}
		}
		botID := strings.TrimSpace(reqBotID)
		if p.Kind == principalScoped && p.BotID != "" {
			botID = p.BotID
		}
		if botID != "" {
			if bot, ok := s.hub.GetBot(botID); ok {
				return bot.EffectivePermissionMode()
			}
		}
		return s.hub.DefaultPermissionMode()
	}
	return config.PermissionModeAuto
}

func (s *HTTPServer) buildNodeCallWorkspaceAuthReq(p authPrincipal, reqBotID, deviceID, targetPath, action string) hub.WorkspaceAuthPromptRequest {
	botID := strings.TrimSpace(reqBotID)
	if p.Kind == principalScoped && p.BotID != "" {
		botID = p.BotID
	}
	authReq := hub.WorkspaceAuthPromptRequest{
		BotID:           botID,
		TaskID:          strings.TrimSpace(p.TaskID),
		TaskKind:        strings.TrimSpace(p.TaskKind),
		TaskTitle:       fmt.Sprintf("Remote %s", action),
		DeviceID:        strings.TrimSpace(deviceID),
		Path:            strings.TrimSpace(targetPath),
		MCPRole:         strings.TrimSpace(p.Role),
		UseOneShotGrant: true,
	}
	if s.hub != nil && authReq.TaskID != "" {
		if meta, ok := s.hub.LookupTaskAuthMeta(authReq.TaskID); ok {
			if authReq.TaskKind == "" {
				authReq.TaskKind = meta.Kind
			}
			authReq.Trigger = meta.Trigger
			if meta.Title != "" {
				authReq.TaskTitle = meta.Title
			}
			authReq.TaskSummary = meta.Prompt
		}
	}
	return authReq
}

func extractNodeCallPath(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var args struct {
		Path    string `json:"path"`
		Cwd     string `json:"cwd"`
		Workdir string `json:"workdir"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return ""
	}
	if p := strings.TrimSpace(args.Path); p != "" {
		return p
	}
	if p := strings.TrimSpace(args.Cwd); p != "" {
		return p
	}
	return strings.TrimSpace(args.Workdir)
}
func (s *HTTPServer) saveNodeBinary(botID, nodeID string, res *node.Result) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(res.DataBase64)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(os.TempDir(), "bot-hub-remote")
	if s.hub != nil {
		if ws := s.hub.BotWorkspace(botID); ws != "" {
			dir = filepath.Join(ws, "_remote")
		} else if shared := s.hub.Config().SharedDir; shared != "" {
			dir = filepath.Join(shared, "remote")
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	ext := zzPick(res.MimeType == "image/png", ".png", ".jpg")
	name := fmt.Sprintf("%s-%d%s", filepath.Base(nodeID), time.Now().UnixMilli(), ext)
	fullPath := filepath.Join(dir, name)
	if err := os.WriteFile(fullPath, raw, 0o600); err != nil {
		return "", err
	}
	return fullPath, nil
}
