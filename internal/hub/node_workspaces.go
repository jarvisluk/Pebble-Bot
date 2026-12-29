package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultHubTempWorkspaceGrantTTL = 1800 * time.Second
	maxHubTempWorkspaceGrantTTL     = 24 * time.Hour
)

var (
	ErrNodeWorkspaceNotFound   = errors.New("workspace not found")
	ErrWorkspaceBoundToProject = errors.New("workspace is bound to a synced project")
)

type NodeWorkspaceView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	DisplayPath string `json:"displayPath"`
	ProjectID   string `json:"projectId,omitempty"`
	Exists      bool   `json:"exists"`
}

type NodeWorkspacesSnapshot struct {
	HomeDir            string              `json:"homeDir"`
	RestrictWorkspaces bool                `json:"restrictWorkspaces"`
	Workspaces         []NodeWorkspaceView `json:"workspaces"`
}

type TempWorkspaceGrantRequest struct {
	Path       string `json:"path"`
	TaskID     string `json:"taskId,omitempty"`
	PeerID     string `json:"peerId,omitempty"`
	TTLSeconds int    `json:"ttlSeconds,omitempty"`
}

type TempWorkspaceGrantView struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	TaskID    string `json:"taskId,omitempty"`
	PeerID    string `json:"peerId,omitempty"`
	ExpiresAt string `json:"expiresAt"`
}

type hubTempWorkspaceGrant struct {
	id           string
	rawPath      string
	path         string // canonical resolved path
	callerPeerID string
	taskID       string
	expiresAt    time.Time
	consumed     bool
}

func newHubTempGrantID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "twg_" + hex.EncodeToString(b[:])
}

func userHomeDirBestEffort() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Clean(strings.TrimSpace(home))
	}
	return ""
}

func formatDisplayWorkspacePath(p, homeDir string) string {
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

func validateNodeWorkspacePathInput(rawPath string) (cleanPath, canonPath string, err error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", "", errors.New("path is required")
	}
	if protocol.HasDotDotSegment(trimmed) {
		return "", "", fmt.Errorf("path %q contains invalid path traversal segment", rawPath)
	}
	expanded := expandMeshWorkspacePath(trimmed)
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

func workspaceToView(ws config.NodeWorkspaceConfig, homeDir string) NodeWorkspaceView {
	clean := filepath.Clean(strings.TrimSpace(expandMeshWorkspacePath(ws.Path)))
	exists := false
	if clean != "" {
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			exists = true
		}
	}
	name := strings.TrimSpace(ws.Name)
	if name == "" && clean != "" {
		name = filepath.Base(clean)
	}
	return NodeWorkspaceView{
		ID:          strings.TrimSpace(ws.ID),
		Name:        name,
		Path:        clean,
		DisplayPath: formatDisplayWorkspacePath(clean, homeDir),
		ProjectID:   strings.TrimSpace(ws.ProjectID),
		Exists:      exists,
	}
}

func (h *Hub) RestrictWorkspaces() bool {
	if h == nil {
		return false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg != nil && h.cfg.Node != nil && h.cfg.Node.RestrictWorkspaces
}

func (h *Hub) localNodeMaxPermissionMode() string {
	if h == nil {
		return ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil || h.cfg.Node == nil {
		return ""
	}
	return strings.TrimSpace(h.cfg.Node.MaxPermissionMode)
}

func (h *Hub) SetNodeWorkspaceRestriction(enabled bool) (NodeWorkspacesSnapshot, error) {
	if h == nil {
		return NodeWorkspacesSnapshot{}, errors.New("hub unavailable")
	}
	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return NodeWorkspacesSnapshot{}, errors.New("hub config unavailable")
	}
	prevNode := h.cfg.Node
	var nextNode config.NodeConfig
	if prevNode != nil {
		nextNode = *prevNode
		if prevNode.Workspaces != nil {
			nextNode.Workspaces = make([]config.NodeWorkspaceConfig, len(prevNode.Workspaces))
			for i, ws := range prevNode.Workspaces {
				cp := ws
				cp.SyncEnabled = cloneBoolPtrHub(ws.SyncEnabled)
				cp.ShadowWIP = cloneBoolPtrHub(ws.ShadowWIP)
				nextNode.Workspaces[i] = cp
			}
		}
	}
	nextNode.RestrictWorkspaces = enabled
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
			if raw.Node == nil {
				raw.Node = &config.NodeConfig{}
			}
			raw.Node.RestrictWorkspaces = enabled
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return NodeWorkspacesSnapshot{}, fmt.Errorf("save config: %w", err)
		}
	}
	h.cfg.Node = &nextNode
	h.lanesMu.Unlock()

	h.broadcast(Event{Type: "settings_changed", Payload: SettingsChangedPayload{Section: "node"}})
	return h.ListNodeWorkspaces(), nil
}

func (h *Hub) ListNodeWorkspaces() NodeWorkspacesSnapshot {
	home := userHomeDirBestEffort()
	raw := h.snapshotLocalWorkspaces()
	items := make([]NodeWorkspaceView, 0, len(raw))
	for _, ws := range raw {
		if strings.TrimSpace(ws.Path) == "" {
			continue
		}
		items = append(items, workspaceToView(ws, home))
	}
	return NodeWorkspacesSnapshot{
		HomeDir:            home,
		RestrictWorkspaces: h.RestrictWorkspaces(),
		Workspaces:         items,
	}
}

func (h *Hub) AddNodeWorkspace(rawPath, rawName string) (NodeWorkspaceView, []NodeWorkspaceView, error) {
	if h == nil {
		return NodeWorkspaceView{}, nil, errors.New("hub unavailable")
	}
	cleanPath, canonPath, err := validateNodeWorkspacePathInput(rawPath)
	if err != nil {
		return NodeWorkspaceView{}, nil, err
	}
	reqName := strings.TrimSpace(rawName)
	home := userHomeDirBestEffort()

	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return NodeWorkspaceView{}, nil, errors.New("hub config unavailable")
	}
	prevNode := h.cfg.Node
	var nextNode config.NodeConfig
	if prevNode != nil {
		nextNode = *prevNode
		nextNode.Workspaces = make([]config.NodeWorkspaceConfig, len(prevNode.Workspaces))
		for i, ws := range prevNode.Workspaces {
			cp := ws
			cp.SyncEnabled = cloneBoolPtrHub(ws.SyncEnabled)
			cp.ShadowWIP = cloneBoolPtrHub(ws.ShadowWIP)
			nextNode.Workspaces[i] = cp
		}
	}

	applyList := func(list []config.NodeWorkspaceConfig) (config.NodeWorkspaceConfig, []config.NodeWorkspaceConfig) {
		matched := -1
		for i := range list {
			existingPath := expandMeshWorkspacePath(list[i].Path)
			if existingCanon, rerr := protocol.ResolvePathFollowingSymlinks(existingPath); rerr == nil && existingCanon == canonPath {
				matched = i
				break
			}
		}
		if matched >= 0 {
			existing := list[matched]
			if reqName != "" {
				existing.Name = reqName
			} else if strings.TrimSpace(existing.Name) == "" {
				existing.Name = filepath.Base(cleanPath)
			}
			list[matched] = existing
			return existing, list
		}
		name := reqName
		if name == "" {
			name = filepath.Base(cleanPath)
		}
		baseID := slugifyLocalWorkspaceID(name)
		wsID := baseID
		used := make(map[string]bool, len(list))
		for _, item := range list {
			used[strings.TrimSpace(item.ID)] = true
		}
		for n := 2; used[wsID]; n++ {
			wsID = fmt.Sprintf("%s-%d", baseID, n)
		}
		isGit := false
		if _, serr := os.Stat(filepath.Join(cleanPath, ".git")); serr == nil {
			isGit = true
		}
		added := config.NodeWorkspaceConfig{
			ID:    wsID,
			Name:  name,
			Path:  cleanPath,
			IsGit: isGit,
		}
		list = append(list, added)
		return added, list
	}

	savedCfg, nextList := applyList(nextNode.Workspaces)
	nextNode.Workspaces = nextList
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
			if raw.Node == nil {
				raw.Node = &config.NodeConfig{}
			}
			_, updated := applyList(raw.Node.Workspaces)
			raw.Node.Workspaces = updated
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return NodeWorkspaceView{}, nil, fmt.Errorf("save config: %w", err)
		}
	}
	h.cfg.Node = &nextNode
	h.lanesMu.Unlock()

	h.broadcast(Event{Type: "settings_changed", Payload: SettingsChangedPayload{Section: "node"}})
	snap := h.ListNodeWorkspaces()
	return workspaceToView(savedCfg, home), snap.Workspaces, nil
}

func (h *Hub) RemoveNodeWorkspace(id string) ([]NodeWorkspaceView, error) {
	if h == nil {
		return nil, errors.New("hub unavailable")
	}
	targetID := strings.TrimSpace(id)
	if targetID == "" {
		return nil, errors.New("workspace id is required")
	}

	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return nil, errors.New("hub config unavailable")
	}
	prevNode := h.cfg.Node
	if prevNode == nil || len(prevNode.Workspaces) == 0 {
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("%w: %q", ErrNodeWorkspaceNotFound, targetID)
	}
	idx := -1
	for i := range prevNode.Workspaces {
		if strings.TrimSpace(prevNode.Workspaces[i].ID) == targetID {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("%w: %q", ErrNodeWorkspaceNotFound, targetID)
	}
	if pid := strings.TrimSpace(prevNode.Workspaces[idx].ProjectID); pid != "" {
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("%w: workspace %q is bound to project %q", ErrWorkspaceBoundToProject, targetID, pid)
	}

	nextNode := *prevNode
	nextList := make([]config.NodeWorkspaceConfig, 0, len(prevNode.Workspaces)-1)
	for i, ws := range prevNode.Workspaces {
		if i == idx {
			continue
		}
		cp := ws
		cp.SyncEnabled = cloneBoolPtrHub(ws.SyncEnabled)
		cp.ShadowWIP = cloneBoolPtrHub(ws.ShadowWIP)
		nextList = append(nextList, cp)
	}
	nextNode.Workspaces = nextList

	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
			if raw.Node == nil {
				return nil
			}
			filtered := raw.Node.Workspaces[:0]
			for _, ws := range raw.Node.Workspaces {
				if strings.TrimSpace(ws.ID) == targetID {
					continue
				}
				filtered = append(filtered, ws)
			}
			raw.Node.Workspaces = filtered
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return nil, fmt.Errorf("save config: %w", err)
		}
	}
	h.cfg.Node = &nextNode
	h.lanesMu.Unlock()

	h.broadcast(Event{Type: "settings_changed", Payload: SettingsChangedPayload{Section: "node"}})
	return h.ListNodeWorkspaces().Workspaces, nil
}

func (h *Hub) GrantTempWorkspaceOnce(req TempWorkspaceGrantRequest) (TempWorkspaceGrantView, error) {
	if h == nil {
		return TempWorkspaceGrantView{}, errors.New("hub unavailable")
	}
	clean, canon, err := validateNodeWorkspacePathInput(req.Path)
	if err != nil {
		return TempWorkspaceGrantView{}, err
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = defaultHubTempWorkspaceGrantTTL
	}
	if ttl > maxHubTempWorkspaceGrantTTL {
		ttl = maxHubTempWorkspaceGrantTTL
	}
	now := h.now().UTC()
	exp := now.Add(ttl)
	grant := &hubTempWorkspaceGrant{
		id:           newHubTempGrantID(),
		rawPath:      clean,
		path:         canon,
		callerPeerID: strings.ToLower(strings.TrimSpace(req.PeerID)),
		taskID:       strings.TrimSpace(req.TaskID),
		expiresAt:    exp,
	}
	h.tempWorkspaceGrantsMu.Lock()
	h.pruneTempWorkspaceGrantsLocked(now)
	h.tempWorkspaceGrants = append(h.tempWorkspaceGrants, grant)
	h.tempWorkspaceGrantsMu.Unlock()
	return TempWorkspaceGrantView{
		ID:        grant.id,
		Path:      clean,
		TaskID:    grant.taskID,
		PeerID:    grant.callerPeerID,
		ExpiresAt: exp.Format(time.RFC3339Nano),
	}, nil
}

func (h *Hub) RevokeTempWorkspaceGrantsByTask(taskID string) int {
	if h == nil {
		return 0
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return 0
	}
	now := h.now().UTC()
	h.tempWorkspaceGrantsMu.Lock()
	defer h.tempWorkspaceGrantsMu.Unlock()
	removed := 0
	kept := h.tempWorkspaceGrants[:0]
	for _, g := range h.tempWorkspaceGrants {
		if g == nil || g.consumed || !now.Before(g.expiresAt) {
			continue
		}
		if g.taskID == tid {
			removed++
			continue
		}
		kept = append(kept, g)
	}
	h.tempWorkspaceGrants = kept
	return removed
}

func (h *Hub) pruneTempWorkspaceGrantsLocked(now time.Time) {
	if len(h.tempWorkspaceGrants) == 0 {
		return
	}
	kept := h.tempWorkspaceGrants[:0]
	for _, g := range h.tempWorkspaceGrants {
		if g == nil || g.consumed || !now.Before(g.expiresAt) {
			continue
		}
		kept = append(kept, g)
	}
	h.tempWorkspaceGrants = kept
}

func (h *Hub) matchTempWorkspaceGrant(callerPeerID, realCand, cleanCand, taskID string, consume bool) (grantRoot string, matched bool, symlinkEscape bool) {
	if h == nil {
		return "", false, false
	}
	h.tempWorkspaceGrantsMu.RLock()
	hasAny := len(h.tempWorkspaceGrants) > 0
	h.tempWorkspaceGrantsMu.RUnlock()
	if !hasAny {
		return "", false, false
	}

	now := h.now().UTC()
	peerKey := strings.ToLower(strings.TrimSpace(callerPeerID))
	tid := strings.TrimSpace(taskID)

	h.tempWorkspaceGrantsMu.Lock()
	defer h.tempWorkspaceGrantsMu.Unlock()
	h.pruneTempWorkspaceGrantsLocked(now)
	for _, g := range h.tempWorkspaceGrants {
		if g.callerPeerID != "" && peerKey != "" && g.callerPeerID != peerKey {
			continue
		}
		if g.callerPeerID != "" && peerKey == "" {
			continue
		}
		if g.taskID != "" && g.taskID != tid {
			continue
		}
		if protocol.IsSubpath(g.path, realCand) {
			if g.taskID == "" && consume {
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
