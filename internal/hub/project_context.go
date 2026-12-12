package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"context"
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
	if h == nil || h.nodes == nil {
		return nil, fmt.Errorf("node %q is offline: %w", nodeID, ErrNodeOffline)
	}
	info, ok := h.nodes.Get(nodeID)
	if !ok || !info.Connected || info.Reconnecting {
		return nil, fmt.Errorf("node %q is offline: %w", nodeID, ErrNodeOffline)
	}
	if !slices.Contains(info.Permissions, node.PermFiles) {
		return nil, fmt.Errorf("node %q does not have %q permission enabled", nodeID, node.PermLabel(node.PermFiles))
	}
	rpcRes, _, err := h.nodes.Call(ctx, nodeID, "project_context", args, 10*time.Second)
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
	if pctx.Source == "" {
		pctx.Source = project.ContextSourceNode
	}
	if pctx.NodeID == "" {
		pctx.NodeID = nodeID
	}
	return &pctx, nil
}

func (h *Hub) collectLocalDirContext(ctx context.Context, dir, projectID, workspaceID string, maxChars int) (*project.ProjectContext, error) {
	pctx, err := project.CollectProjectContext(ctx, dir, project.ContextOptions{
		ProjectID:   projectID,
		NodeID:      h.localProjectNodeID(),
		WorkspaceID: workspaceID,
		MaxChars:    maxChars,
	})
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
	pctx, err := h.mirrors.CollectProjectContextFromMirror(ctx, proj.ID, ref, project.ContextOptions{
		ProjectID: proj.ID,
		NodeID:    strings.TrimSpace(preferredNodeID),
		MaxChars:  maxChars,
	})
	if err != nil {
		return nil, err
	}
	pctx.Source = project.ContextSourceMirror
	return pctx, nil
}

// GetProjectContext aggregates a project's instruction files, skills, rules,
// agents, commands, and key doc index from:
// 1. Live local filesystem mount (fastest, zero network),
// 2. Live remote node RPC (`project_context`), or
// 3. Hub bare Git mirror fallback (works offline or for explicit refs).
func (h *Hub) GetProjectContext(ctx context.Context, req ProjectContextRequest) (*project.ProjectContext, error) {
	if h == nil {
		return nil, errors.New("hub unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pid := strings.TrimSpace(req.ProjectID)
	nodeID := strings.TrimSpace(req.NodeID)
	wsID := strings.TrimSpace(req.WorkspaceID)
	rawPath := strings.TrimSpace(req.Path)
	ref := strings.TrimSpace(req.Ref)
	maxChars := req.MaxChars

	if pid != "" {
		proj, ok := h.findProjectConfig(pid)
		if !ok {
			return nil, fmt.Errorf("project %q not found: %w", pid, ErrProjectNotFound)
		}
		if ref != "" {
			if err := project.ValidateRefName(ref); err != nil {
				return nil, err
			}
			return h.collectMirrorProjectContext(ctx, proj, nodeID, ref, maxChars)
		}

		// Helper to find matching local mount for this project.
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

		// Explicit node requested.
		if nodeID != "" {
			if h.isLocalNodeTarget(nodeID) {
				if ws := findLocalMount(); ws != nil {
					return h.collectLocalDirContext(ctx, ws.Path, proj.ID, ws.ID, maxChars)
				}
				if rawPath != "" {
					dir, err := h.resolveAdHocLocalContextPath(ctx, rawPath)
					if err != nil {
						return nil, err
					}
					return h.collectLocalDirContext(ctx, dir, proj.ID, wsID, maxChars)
				}
				// Fall back to mirror if available before failing.
				if pctx, merr := h.collectMirrorProjectContext(ctx, proj, h.localProjectNodeID(), "", maxChars); merr == nil {
					return pctx, nil
				}
				return nil, fmt.Errorf("project %q is not mounted on local host", proj.ID)
			}

			// Explicit remote node: try live RPC first, then offline mirror fallback.
			pctx, rpcErr := h.callNodeProjectContext(ctx, nodeID, node.ProjectContextArgs{
				ProjectID:   proj.ID,
				WorkspaceID: wsID,
				Path:        rawPath,
				MaxChars:    maxChars,
			})
			if rpcErr == nil {
				return pctx, nil
			}
			if rawPath == "" {
				if mpctx, merr := h.collectMirrorProjectContext(ctx, proj, nodeID, "", maxChars); merr == nil {
					return mpctx, nil
				}
			}
			return nil, rpcErr
		}

		// No explicit node: prefer local mount -> online remote mount -> mirror fallback.
		if ws := findLocalMount(); ws != nil {
			if pctx, lerr := h.collectLocalDirContext(ctx, ws.Path, proj.ID, ws.ID, maxChars); lerr == nil {
				return pctx, nil
			}
		}

		if h.nodes != nil {
			type remoteCand struct {
				nodeID string
				wsID   string
			}
			var cands []remoteCand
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
					break
				}
			}
			sort.Slice(cands, func(i, j int) bool { return cands[i].nodeID < cands[j].nodeID })
			for _, c := range cands {
				if pctx, err := h.callNodeProjectContext(ctx, c.nodeID, node.ProjectContextArgs{
					ProjectID:   proj.ID,
					WorkspaceID: c.wsID,
					MaxChars:    maxChars,
				}); err == nil {
					return pctx, nil
				}
			}
		}

		if mpctx, merr := h.collectMirrorProjectContext(ctx, proj, "", "", maxChars); merr == nil {
			return mpctx, nil
		}
		return nil, fmt.Errorf("project %q has no accessible local mount, online node mount, or mirror snapshot", proj.ID)
	}

	// Ad-hoc context lookup by workspaceId / path (no registered projectId).
	if wsID == "" && rawPath == "" {
		return nil, errors.New("projectId, workspaceId, or path is required")
	}
	if h.isLocalNodeTarget(nodeID) {
		var resolvedDir string
		var matchedWSID string
		var matchedProjID string
		if wsID != "" {
			for _, ws := range h.snapshotLocalWorkspaces() {
				if ws.ID == wsID {
					resolvedDir = ws.Path
					matchedWSID = ws.ID
					matchedProjID = strings.TrimSpace(ws.ProjectID)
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

	return h.callNodeProjectContext(ctx, nodeID, node.ProjectContextArgs{
		WorkspaceID: wsID,
		Path:        rawPath,
		MaxChars:    maxChars,
	})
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

// resolveProjectAutoDevice picks an execution device for a project when the
// caller did not explicitly specify one.
func (h *Hub) resolveProjectAutoDevice(projectID, preferredNodeID string) (string, error) {
	pid := strings.TrimSpace(projectID)
	pref := strings.TrimSpace(preferredNodeID)
	if pref != "" {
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
	if h.nodes == nil {
		return "", nil
	}
	var onlineNodes []string
	for _, n := range h.nodes.List() {
		if !n.Connected || n.Reconnecting || !slices.Contains(n.Permissions, node.PermAgent) {
			continue
		}
		for _, ws := range n.Workspaces {
			if strings.TrimSpace(ws.ProjectID) == pid {
				onlineNodes = append(onlineNodes, n.ID)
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
