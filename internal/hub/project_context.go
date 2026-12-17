package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

type ProjectContextRequest struct {
	ProjectID   string `json:"projectId,omitempty"`
	NodeID      string `json:"nodeId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Path        string `json:"path,omitempty"`
	Ref         string `json:"ref,omitempty"`
	MaxChars    int    `json:"maxChars,omitempty"`
}

func (h *Hub) callNodeProjectContext(ctx context.Context, nodeID string, args node.ProjectContextArgs) (*project.ProjectContext, error) {
	if h == nil {
		return nil, fmt.Errorf("node %q is offline: %w", nodeID, ErrNodeOffline)
	}
	rpcRes, err := h.callRemoteProjectRPC(ctx, nodeID, "project_context", args, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if rpcRes == nil || !rpcRes.OK {
		return nil, parseNodeRPCError(rpcRes, "remote project_context failed")
	}
	var pctx project.ProjectContext
	if err := json.Unmarshal([]byte(rpcRes.Output), &pctx); err != nil {
		return nil, fmt.Errorf("decode remote project_context response: %w", err)
	}
	pctx.Source = cmp.Or(pctx.Source, project.ContextSourceNode)
	pctx.NodeID = cmp.Or(pctx.NodeID, nodeID)
	return &pctx, nil
}
func (h *Hub) collectLocalDirContext(ctx context.Context, dir, projectID, workspaceID string, maxChars int) (*project.ProjectContext, error) {
	pctx, err := project.CollectProjectContext(ctx, dir, project.ContextOptions{ProjectID: projectID, NodeID: h.localProjectNodeID(), WorkspaceID: workspaceID, MaxChars: maxChars})
	if err != nil {
		return nil, err
	}
	pctx.Source = project.ContextSourceLocal
	return pctx, nil
}
func (h *Hub) collectMirrorProjectContext(ctx context.Context, proj project.ProjectConfig, preferredNodeID, ref string, maxChars int) (*project.ProjectContext, error) {
	if h == nil || h.mirrors == nil {
		return nil, fmt.Errorf("mirror unavailable for project %q", proj.ID)
	}
	pctx, err := h.mirrors.CollectProjectContextFromMirror(ctx, proj.ID, ref, project.ContextOptions{ProjectID: proj.ID, NodeID: strings.TrimSpace(preferredNodeID), MaxChars: maxChars})
	if err != nil {
		return nil, err
	}
	pctx.Source = project.ContextSourceMirror
	return pctx, nil
}
func (h *Hub) GetProjectContext(ctx context.Context, req ProjectContextRequest) (*project.ProjectContext, error) {
	if h == nil {
		return nil, errors.New("hub unavailable")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	pid, nodeID, wsID, rawPath, ref, maxChars := strings.TrimSpace(req.ProjectID), strings.TrimSpace(req.NodeID), strings.TrimSpace(req.WorkspaceID), strings.TrimSpace(req.Path), strings.TrimSpace(req.Ref), req.MaxChars
	if pid != "" {
		proj, ok := h.findProjectConfig(pid)
		if !ok {
			return nil, fmt.Errorf("project %q not found: %w", pid, ErrProjectNotFound)
		}
		if ref != "" {
			if err := project.ValidateRefName(ref); err != nil {
				return nil, err
			}
			pctx, err := h.collectMirrorProjectContext(ctx, proj, nodeID, ref, maxChars)
			if err != nil {
				return nil, err
			}
			h.appendProjectDivergenceNotice(ctx, proj, pctx)
			return pctx, nil
		}
		findLocalMount := func() *config.NodeWorkspaceConfig {
			for _, ws := range h.snapshotLocalWorkspaces() {
				if strings.TrimSpace(ws.ProjectID) != proj.ID {
					continue
				}
				if wsID != "" && ws.ID != wsID {
					continue
				}
				cp := ws
				return &cp
			}
			return nil
		}
		if nodeID != "" {
			if h.isLocalNodeTarget(nodeID) {
				if ws := findLocalMount(); ws != nil {
					pctx, err := h.collectLocalDirContext(ctx, ws.Path, proj.ID, ws.ID, maxChars)
					if err != nil {
						return nil, err
					}
					h.appendProjectDivergenceNotice(ctx, proj, pctx)
					return pctx, nil
				}
				if rawPath != "" {
					dir, err := h.resolveAdHocLocalContextPath(ctx, rawPath)
					if err != nil {
						return nil, err
					}
					pctx, err := h.collectLocalDirContext(ctx, dir, proj.ID, wsID, maxChars)
					if err != nil {
						return nil, err
					}
					h.appendProjectDivergenceNotice(ctx, proj, pctx)
					return pctx, nil
				}
				if pctx, merr := h.collectMirrorProjectContext(ctx, proj, h.localProjectNodeID(), "", maxChars); merr == nil {
					h.appendProjectDivergenceNotice(ctx, proj, pctx)
					return pctx, nil
				}
				return nil, fmt.Errorf("project %q is not mounted on local host", proj.ID)
			}
			pctx, rpcErr := h.callNodeProjectContext(ctx, nodeID, node.ProjectContextArgs{ProjectID: proj.ID, WorkspaceID: wsID, Path: rawPath, MaxChars: maxChars})
			if rpcErr == nil {
				h.appendProjectDivergenceNotice(ctx, proj, pctx)
				return pctx, nil
			}
			if rawPath == "" {
				if mpctx, merr := h.collectMirrorProjectContext(ctx, proj, nodeID, "", maxChars); merr == nil {
					h.appendProjectDivergenceNotice(ctx, proj, mpctx)
					return mpctx, nil
				}
			}
			return nil, rpcErr
		}
		if ws := findLocalMount(); ws != nil {
			if pctx, lerr := h.collectLocalDirContext(ctx, ws.Path, proj.ID, ws.ID, maxChars); lerr == nil {
				h.appendProjectDivergenceNotice(ctx, proj, pctx)
				return pctx, nil
			}
		}
		type remoteCand struct {
			nodeID, wsID string
		}
		var cands []remoteCand
		seenRemote := make(map[string]bool)
		if h.nodes != nil {
			for _, n := range h.nodes.List() {
				if !n.Connected || n.Reconnecting || !slices.Contains(n.Permissions, node.PermFiles) {
					continue
				}
				for _, ws := range n.Workspaces {
					if strings.TrimSpace(ws.ProjectID) != proj.ID {
						continue
					}
					if wsID != "" && ws.ID != wsID {
						continue
					}
					cands = append(cands, remoteCand{nodeID: n.ID, wsID: ws.ID})
					seenRemote[strings.ToLower(strings.TrimSpace(n.ID))] = true
					break
				}
			}
		}
		for _, peer := range h.snapshotMeshPeerWorkspaces() {
			if seenRemote[strings.ToLower(strings.TrimSpace(peer.PeerID))] {
				continue
			}
			if !peer.Online && !h.isRemoteProjectNodeOnline(peer.PeerID) {
				continue
			}
			for _, ws := range peer.Workspaces {
				if strings.TrimSpace(ws.ProjectID) != proj.ID {
					continue
				}
				if wsID != "" && ws.ID != wsID {
					continue
				}
				cands = append(cands, remoteCand{nodeID: peer.PeerID, wsID: ws.ID})
				seenRemote[strings.ToLower(strings.TrimSpace(peer.PeerID))] = true
				break
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].nodeID < cands[j].nodeID })
		for _, c := range cands {
			if pctx, err := h.callNodeProjectContext(ctx, c.nodeID, node.ProjectContextArgs{ProjectID: proj.ID, WorkspaceID: c.wsID, MaxChars: maxChars}); err == nil {
				h.appendProjectDivergenceNotice(ctx, proj, pctx)
				return pctx, nil
			}
		}
		if mpctx, merr := h.collectMirrorProjectContext(ctx, proj, "", "", maxChars); merr == nil {
			h.appendProjectDivergenceNotice(ctx, proj, mpctx)
			return mpctx, nil
		}
		return nil, fmt.Errorf("project %q has no accessible local mount, online node mount, or mirror snapshot", proj.ID)
	}
	if wsID == "" && rawPath == "" {
		return nil, errors.New("projectId, workspaceId, or path is required")
	}
	if h.isLocalNodeTarget(nodeID) {
		var resolvedDir, matchedWSID, matchedProjID string
		if wsID != "" {
			for _, ws := range h.snapshotLocalWorkspaces() {
				if ws.ID == wsID {
					resolvedDir, matchedWSID, matchedProjID = ws.Path, ws.ID, strings.TrimSpace(ws.ProjectID)
					break
				}
			}
			if resolvedDir == "" && rawPath == "" {
				return nil, fmt.Errorf("local workspace %q not found", wsID)
			}
		}
		if resolvedDir == "" && rawPath != "" {
			dir, err := h.resolveAdHocLocalContextPath(ctx, rawPath)
			if err != nil {
				return nil, err
			}
			resolvedDir = dir
		}
		return h.collectLocalDirContext(ctx, resolvedDir, matchedProjID, matchedWSID, maxChars)
	}
	return h.callNodeProjectContext(ctx, nodeID, node.ProjectContextArgs{WorkspaceID: wsID, Path: rawPath, MaxChars: maxChars})
}
func (h *Hub) resolveAdHocLocalContextPath(ctx context.Context, rawPath string) (string, error) {
	if hasDotDotPathSegment(rawPath) {
		return "", fmt.Errorf("path %q contains invalid path traversal segment", rawPath)
	}
	expanded := expandHomePath(rawPath)
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("path %q must be an absolute path", rawPath)
	}
	clean := filepath.Clean(expanded)
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("path %q does not exist or is not a directory", rawPath)
	}
	if callerBotID := callerBotIDFromContext(ctx); callerBotID != "" {
		if err := h.checkPrivateBotWorkdirAccess(callerBotID, clean); err != nil {
			return "", err
		}
	}
	return clean, nil
}
func (h *Hub) resolveProjectAutoDevice(projectID, preferredNodeID string) (string, error) {
	pid := strings.TrimSpace(projectID)
	if pref := strings.TrimSpace(preferredNodeID); pref != "" {
		if h.isLocalNodeTarget(pref) {
			return "local", nil
		}
		return pref, nil
	}
	if pid == "" {
		return "", nil
	}
	for _, ws := range h.snapshotLocalWorkspaces() {
		if strings.TrimSpace(ws.ProjectID) == pid {
			return "local", nil
		}
	}
	var onlineNodes []string
	seenNodes := make(map[string]bool)
	if h.nodes != nil {
		for _, n := range h.nodes.List() {
			if !n.Connected || n.Reconnecting || !slices.Contains(n.Permissions, node.PermAgent) {
				continue
			}
			for _, ws := range n.Workspaces {
				if strings.TrimSpace(ws.ProjectID) == pid {
					onlineNodes = append(onlineNodes, n.ID)
					seenNodes[strings.ToLower(strings.TrimSpace(n.ID))] = true
					break
				}
			}
		}
	}
	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		if seenNodes[strings.ToLower(strings.TrimSpace(peer.PeerID))] {
			continue
		}
		if !peer.Online && !h.isRemoteProjectNodeOnline(peer.PeerID) {
			continue
		}
		for _, ws := range peer.Workspaces {
			if strings.TrimSpace(ws.ProjectID) == pid {
				onlineNodes = append(onlineNodes, peer.PeerID)
				seenNodes[strings.ToLower(strings.TrimSpace(peer.PeerID))] = true
				break
			}
		}
	}
	sort.Strings(onlineNodes)
	if len(onlineNodes) == 1 {
		return onlineNodes[0], nil
	}
	if len(onlineNodes) > 1 {
		return "", fmt.Errorf("project %q is not mounted locally and is mounted on multiple online nodes (%s); specify --device or bind %s@<nodeId>", pid, strings.Join(onlineNodes, ", "), pid)
	}
	return "", nil
}

func (h *Hub) appendProjectDivergenceNotice(ctx context.Context, proj project.ProjectConfig, pctx *project.ProjectContext) {
	if h == nil || pctx == nil {
		return
	}
	notice := h.buildProjectMirrorDivergenceNotice(ctx, proj)
	if notice == "" {
		return
	}
	pctx.Instructions = append(pctx.Instructions, project.ContextInstruction{
		Path:    ".pebble/mesh-divergence-notice.md",
		Kind:    project.ContextKindRule,
		Content: notice,
		Bytes:   len(notice),
	})
	sum := sha256.Sum256([]byte(pctx.Digest + "\n" + notice))
	pctx.Digest = hex.EncodeToString(sum[:])
}
