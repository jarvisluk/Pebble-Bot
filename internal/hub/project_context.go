package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
	execNode, err := h.projectNodeExecutor(nodeID)
	if err != nil {
		return nil, err
	}
	return execNode.Context(ctx, args)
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

func (h *Hub) validateProjectContextTarget(ctx context.Context, expectedProjectID, nodeID, wsID, targetPath string) error {
	checkMatched := func(matchedProjID, targetKind, targetVal string) error {
		if matchedProjID == "" {
			return nil
		}
		if err := h.authorizeProjectAccess(ctx, matchedProjID, ProjectOpContext); err != nil {
			return err
		}
		if expectedProjectID != "" && matchedProjID != expectedProjectID {
			return fmt.Errorf("%s %q belongs to project %q, not %q", targetKind, targetVal, matchedProjID, expectedProjectID)
		}
		return nil
	}
	if wsID != "" {
		if proj, _, ok := h.resolveProjectForMount(nodeID, wsID, ""); ok {
			if err := checkMatched(proj.ID, "workspace", wsID); err != nil {
				return err
			}
		}
	}
	if targetPath != "" {
		if proj, _, ok := h.resolveProjectForMount(nodeID, "", targetPath); ok {
			if err := checkMatched(proj.ID, "path", targetPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *Hub) GetProjectContext(ctx context.Context, req ProjectContextRequest) (*project.ProjectContext, error) {
	if h == nil {
		return nil, errors.New("hub unavailable")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	pid, nodeID, wsID, rawPath, ref, maxChars := strings.TrimSpace(req.ProjectID), strings.TrimSpace(req.NodeID), strings.TrimSpace(req.WorkspaceID), strings.TrimSpace(req.Path), strings.TrimSpace(req.Ref), req.MaxChars
	if pid != "" {
		if err := h.authorizeProjectAccess(ctx, pid, ProjectOpContext); err != nil {
			return nil, err
		}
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
				checkPath := ""
				if rawPath != "" && !hasDotDotPathSegment(rawPath) {
					checkPath = expandHomePath(rawPath)
				}
				if err := h.validateProjectContextTarget(ctx, proj.ID, "", wsID, checkPath); err != nil {
					return nil, err
				}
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
					if err := h.validateProjectContextTarget(ctx, proj.ID, "", wsID, dir); err != nil {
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
			if err := h.validateProjectContextTarget(ctx, proj.ID, nodeID, wsID, rawPath); err != nil {
				return nil, err
			}
			pctx, rpcErr := h.callNodeProjectContext(ctx, nodeID, node.ProjectContextArgs{ProjectID: proj.ID, WorkspaceID: wsID, Path: rawPath, MaxChars: maxChars})
			if rpcErr == nil {
				if pctx != nil && strings.TrimSpace(pctx.ProjectID) != "" && strings.TrimSpace(pctx.ProjectID) != proj.ID {
					if err := h.authorizeProjectAccess(ctx, pctx.ProjectID, ProjectOpContext); err != nil {
						return nil, err
					}
					return nil, fmt.Errorf("remote context belongs to project %q, not %q", pctx.ProjectID, proj.ID)
				}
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
		if wsID != "" {
			for _, m := range h.listAllProjectMounts("") {
				if m.WorkspaceID == wsID && m.ProjectID != proj.ID {
					if err := h.authorizeProjectAccess(ctx, m.ProjectID, ProjectOpContext); err != nil {
						return nil, err
					}
					return nil, fmt.Errorf("workspace %q belongs to project %q, not %q", wsID, m.ProjectID, proj.ID)
				}
			}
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
		for _, m := range h.listProjectMounts(proj.ID) {
			if m.IsLocal || !m.Online || !m.Permits(node.PermFiles) {
				continue
			}
			if wsID != "" && m.WorkspaceID != wsID {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(m.NodeID))
			if seenRemote[key] {
				continue
			}
			seenRemote[key] = true
			cands = append(cands, remoteCand{nodeID: m.NodeID, wsID: m.WorkspaceID})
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
	if err := h.authorizeProjectAccess(ctx, "", ProjectOpContext); err != nil {
		return nil, err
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
		if matchedProjID == "" && resolvedDir != "" {
			if proj, _, ok := h.resolveProjectForMount("", matchedWSID, resolvedDir); ok {
				matchedProjID = proj.ID
			}
		}
		if matchedProjID != "" {
			if err := h.authorizeProjectAccess(ctx, matchedProjID, ProjectOpContext); err != nil {
				return nil, err
			}
		}
		return h.collectLocalDirContext(ctx, resolvedDir, matchedProjID, matchedWSID, maxChars)
	}
	if err := h.validateProjectContextTarget(ctx, "", nodeID, wsID, rawPath); err != nil {
		return nil, err
	}
	pctx, err := h.callNodeProjectContext(ctx, nodeID, node.ProjectContextArgs{WorkspaceID: wsID, Path: rawPath, MaxChars: maxChars})
	if err != nil {
		return nil, err
	}
	if pctx != nil && strings.TrimSpace(pctx.ProjectID) != "" {
		if err := h.authorizeProjectAccess(ctx, pctx.ProjectID, ProjectOpContext); err != nil {
			return nil, err
		}
	}
	return pctx, nil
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
	var onlineNodes []string
	seenNodes := make(map[string]bool)
	for _, m := range h.listProjectMounts(pid) {
		if m.IsLocal {
			return "local", nil
		}
		if !m.Online || !m.Permits(node.PermAgent) {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(m.NodeID))
		if seenNodes[key] {
			continue
		}
		seenNodes[key] = true
		onlineNodes = append(onlineNodes, m.NodeID)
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

// resolveProjectEligiblePeers returns all online PermAgent peers mounting
// projectID (including "local" if mounted locally), deduplicated and sorted.
func (h *Hub) resolveProjectEligiblePeers(projectID string) ([]string, error) {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return nil, nil
	}
	var peers []string
	seen := make(map[string]bool)
	for _, m := range h.listProjectMounts(pid) {
		if m.IsLocal {
			if !seen["local"] {
				seen["local"] = true
				peers = append(peers, "local")
			}
			continue
		}
		if !m.Online || !m.Permits(node.PermAgent) {
			continue
		}
		nid := strings.TrimSpace(m.NodeID)
		key := strings.ToLower(nid)
		if nid == "" || seen[key] {
			continue
		}
		seen[key] = true
		peers = append(peers, nid)
	}
	sort.Strings(peers)
	return peers, nil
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
