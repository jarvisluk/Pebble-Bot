package node

import (
	"bot-hub/internal/protocol"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultTempWorkspaceGrantTTL = 1800 * time.Second
	maxTempWorkspaceGrantTTL     = 24 * time.Hour
)

type WorkspaceAddArgs struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

type WorkspaceAddResult struct {
	Workspace          NodeWorkspace   `json:"workspace"`
	Workspaces         []NodeWorkspace `json:"workspaces"`
	RestrictWorkspaces bool            `json:"restrictWorkspaces"`
}

type WorkspaceRemoveArgs struct {
	ID string `json:"id"`
}

type WorkspaceRemoveResult struct {
	Removed            bool            `json:"removed"`
	Workspaces         []NodeWorkspace `json:"workspaces"`
	RestrictWorkspaces bool            `json:"restrictWorkspaces"`
}

type WorkspaceSetPolicyArgs struct {
	RestrictWorkspaces bool `json:"restrictWorkspaces"`
}

type WorkspaceSetPolicyResult struct {
	HomeDir            string          `json:"homeDir"`
	RestrictWorkspaces bool            `json:"restrictWorkspaces"`
	Workspaces         []NodeWorkspace `json:"workspaces"`
}

type WorkspaceGrantOnceArgs struct {
	Path       string `json:"path"`
	TaskID     string `json:"taskId,omitempty"`
	PeerID     string `json:"peerId,omitempty"`
	TTLSeconds int    `json:"ttlSeconds,omitempty"`
}

type WorkspaceGrantOnceResult struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	TaskID    string `json:"taskId,omitempty"`
	ExpiresAt string `json:"expiresAt"`
}

type WorkspaceRevokeTaskArgs struct {
	TaskID string `json:"taskId"`
}

type tempWorkspaceGrant struct {
	id           string
	rawPath      string
	path         string // canonical resolved path
	callerPeerID string
	taskID       string
	expiresAt    time.Time
	consumed     bool
}

func newTempGrantID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "twg_" + hex.EncodeToString(b[:])
}

// ValidateAndCanonicalizeWorkspacePath validates an incoming workspace path
// against traversal, filesystem root, and symlink-loop rules, returning the
// cleaned expanded absolute path and its symlink-resolved canonical path.
func ValidateAndCanonicalizeWorkspacePath(rawPath, homeDir string) (cleanPath, canonPath string, err error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", "", errors.New("path is required")
	}
	if protocol.HasDotDotSegment(trimmed) {
		return "", "", fmt.Errorf("path %q contains invalid path traversal segment", rawPath)
	}
	expanded := expandHome(trimmed, homeDir)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", "", fmt.Errorf("invalid path %q: %w", rawPath, err)
	}
	clean := filepath.Clean(abs)
	if protocol.IsFilesystemRoot(clean) {
		return "", "", fmt.Errorf("path %q cannot be a filesystem root", rawPath)
	}
	canon, err := protocol.ResolvePathFollowingSymlinks(clean)
	if err != nil {
		return "", "", fmt.Errorf("cannot resolve path %q: %w", rawPath, err)
	}
	if protocol.IsFilesystemRoot(canon) {
		return "", "", fmt.Errorf("path %q resolves to a filesystem root", rawPath)
	}
	return clean, canon, nil
}

func (a *Agent) GrantTempWorkspaceOnce(args WorkspaceGrantOnceArgs) (WorkspaceGrantOnceResult, error) {
	clean, canon, err := ValidateAndCanonicalizeWorkspacePath(args.Path, a.homeDir)
	if err != nil {
		return WorkspaceGrantOnceResult{}, err
	}
	ttl := time.Duration(args.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = defaultTempWorkspaceGrantTTL
	}
	if ttl > maxTempWorkspaceGrantTTL {
		ttl = maxTempWorkspaceGrantTTL
	}
	now := time.Now().UTC()
	exp := now.Add(ttl)
	grant := &tempWorkspaceGrant{
		id:           newTempGrantID(),
		rawPath:      clean,
		path:         canon,
		callerPeerID: strings.ToLower(strings.TrimSpace(args.PeerID)),
		taskID:       strings.TrimSpace(args.TaskID),
		expiresAt:    exp,
	}
	a.tempGrantsMu.Lock()
	a.pruneTempGrantsLocked(now)
	a.tempGrants = append(a.tempGrants, grant)
	a.tempGrantsMu.Unlock()
	return WorkspaceGrantOnceResult{
		ID:        grant.id,
		Path:      clean,
		TaskID:    grant.taskID,
		ExpiresAt: exp.Format(time.RFC3339Nano),
	}, nil
}

func (a *Agent) RevokeTempWorkspaceGrantsByTask(taskID string) int {
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return 0
	}
	now := time.Now().UTC()
	a.tempGrantsMu.Lock()
	defer a.tempGrantsMu.Unlock()
	removed := 0
	kept := a.tempGrants[:0]
	for _, g := range a.tempGrants {
		if g == nil || g.consumed || !now.Before(g.expiresAt) {
			continue
		}
		if g.taskID == tid {
			removed++
			continue
		}
		kept = append(kept, g)
	}
	a.tempGrants = kept
	return removed
}

func (a *Agent) pruneTempGrantsLocked(now time.Time) {
	if len(a.tempGrants) == 0 {
		return
	}
	kept := a.tempGrants[:0]
	for _, g := range a.tempGrants {
		if g == nil || g.consumed || !now.Before(g.expiresAt) {
			continue
		}
		kept = append(kept, g)
	}
	a.tempGrants = kept
}

func (a *Agent) matchTempWorkspaceGrant(realCand, cleanCand, taskID string) (grantRoot string, matched bool, symlinkEscape bool) {
	now := time.Now().UTC()
	tid := strings.TrimSpace(taskID)

	a.tempGrantsMu.RLock()
	hasAny := len(a.tempGrants) > 0
	a.tempGrantsMu.RUnlock()
	if !hasAny {
		return "", false, false
	}

	a.tempGrantsMu.Lock()
	defer a.tempGrantsMu.Unlock()
	a.pruneTempGrantsLocked(now)
	for _, g := range a.tempGrants {
		if g.taskID != "" && g.taskID != tid {
			continue
		}
		if protocol.IsSubpath(g.path, realCand) {
			if g.taskID == "" {
				g.consumed = true
			}
			return g.path, true, false
		}
		if protocol.IsLexicallyWithin(g.rawPath, cleanCand) || protocol.IsLexicallyWithin(g.path, cleanCand) {
			symlinkEscape = true
		}
	}
	return "", false, symlinkEscape
}

func (a *Agent) rpcWorkspaceAdd(raw json.RawMessage) Result {
	var args WorkspaceAddArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid workspace_add args"}
	}
	clean, canon, err := ValidateAndCanonicalizeWorkspacePath(args.Path, a.homeDir)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	name := strings.TrimSpace(args.Name)
	current := a.snapshotWorkspaces()
	updatedIdx := -1
	for i := range current {
		if canonicalNodePath(current[i].Path) == canon {
			updatedIdx = i
			break
		}
	}
	if updatedIdx >= 0 {
		if name != "" {
			current[updatedIdx].Name = name
		}
	} else {
		if name == "" {
			name = filepath.Base(clean)
		}
		current = append(current, NodeWorkspace{
			Name: name,
			Path: clean,
		})
	}
	a.SetWorkspaces(current)
	finalList := a.snapshotWorkspaces()
	var saved NodeWorkspace
	for _, ws := range finalList {
		if canonicalNodePath(ws.Path) == canon {
			saved = ws
			break
		}
	}
	return jsonRPCResult(WorkspaceAddResult{Workspace: saved, Workspaces: finalList, RestrictWorkspaces: a.RestrictWorkspaces()})
}

func (a *Agent) rpcWorkspaceRemove(raw json.RawMessage) Result {
	var args WorkspaceRemoveArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid workspace_remove args"}
	}
	targetID := strings.TrimSpace(args.ID)
	if targetID == "" {
		return Result{OK: false, Error: "workspace id is required"}
	}
	current := a.snapshotWorkspaces()
	idx := -1
	for i := range current {
		if current[i].ID == targetID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Result{OK: false, Error: fmt.Sprintf("workspace %q not found", targetID)}
	}
	if pid := strings.TrimSpace(current[idx].ProjectID); pid != "" {
		return Result{
			OK:        false,
			Error:     fmt.Sprintf("workspace %q is bound to synced project %q and cannot be removed here", targetID, pid),
			ErrorCode: protocol.ErrCodeWorkspaceBoundToProject,
		}
	}
	next := append(current[:idx], current[idx+1:]...)
	a.SetWorkspaces(next)
	return jsonRPCResult(WorkspaceRemoveResult{Removed: true, Workspaces: a.snapshotWorkspaces(), RestrictWorkspaces: a.RestrictWorkspaces()})
}

func (a *Agent) rpcWorkspaceGrantOnce(raw json.RawMessage) Result {
	var args WorkspaceGrantOnceArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid workspace_grant_once args"}
	}
	res, err := a.GrantTempWorkspaceOnce(args)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return jsonRPCResult(res)
}

func (a *Agent) rpcWorkspaceRevokeTask(raw json.RawMessage) Result {
	var args WorkspaceRevokeTaskArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid workspace_revoke_task args"}
	}
	removed := a.RevokeTempWorkspaceGrantsByTask(args.TaskID)
	return jsonRPCResult(map[string]any{"removed": removed})
}

func (a *Agent) rpcWorkspaceSetPolicy(raw json.RawMessage) Result {
	var args WorkspaceSetPolicyArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid workspace_set_policy args"}
	}
	a.SetRestrictWorkspaces(args.RestrictWorkspaces)
	return jsonRPCResult(WorkspaceSetPolicyResult{
		HomeDir:            a.homeDir,
		RestrictWorkspaces: a.RestrictWorkspaces(),
		Workspaces:         a.snapshotWorkspaces(),
	})
}
