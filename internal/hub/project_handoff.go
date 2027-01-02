package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func (h *Hub) resolveProjectForMount(deviceID, workspaceID, workdir string) (project.ProjectConfig, string, bool) {
	if h == nil || h.cfg == nil {
		return project.ProjectConfig{}, "", false
	}
	cleanDir := ""
	if strings.TrimSpace(workdir) != "" {
		cleanDir = evalCleanPath(workdir)
	}
	wsID := strings.TrimSpace(workspaceID)
	if h.isLocalNodeTarget(deviceID) {
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) == "" {
				continue
			}
			wsClean := evalCleanPath(ws.Path)
			if matched := (wsID != "" && ws.ID == wsID) || (cleanDir != "" && (cleanDir == wsClean || strings.HasPrefix(cleanDir, wsClean+string(os.PathSeparator)))); matched {
				if proj, ok := h.findProjectConfig(ws.ProjectID); ok {
					return proj, ws.Path, true
				}
			}
		}
		return project.ProjectConfig{}, "", false
	}
	rawDirClean := ""
	if strings.TrimSpace(workdir) != "" {
		rawDirClean = filepath.ToSlash(filepath.Clean(strings.TrimSpace(workdir)))
	}
	for _, ws := range h.findRemoteNodeWorkspaces(deviceID) {
		if strings.TrimSpace(ws.ProjectID) == "" {
			continue
		}
		wsClean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(ws.Path)))
		pathMatched := rawDirClean != "" && wsClean != "" && wsClean != "." && (rawDirClean == wsClean || strings.HasPrefix(rawDirClean, strings.TrimRight(wsClean, "/")+"/"))
		if matched := (wsID != "" && ws.ID == wsID) || pathMatched; matched {
			if proj, ok := h.findProjectConfig(ws.ProjectID); ok {
				return proj, ws.Path, true
			}
		}
	}
	return project.ProjectConfig{}, "", false
}

var (
	handoffFlushPushTimeout  = 7 * time.Second
	handoffFlushFetchTimeout = 8 * time.Second
	handoffPeerBaseCooldown  = 30 * time.Second
	handoffPeerMaxCooldown   = 5 * time.Minute
	handoffPeerNowFunc       = time.Now
)

type handoffPeerBreakerState struct {
	consecutiveFailures int
	openUntil           time.Time
	offlineLogged       bool
	breakerLogged       bool
}

func handoffPeerBreakerKey(nodeID string) string {
	return strings.ToLower(strings.TrimSpace(nodeID))
}

func (h *Hub) isMeshProjectPeerDisconnected(nodeID string) bool {
	if h == nil || h.isLocalNodeTarget(nodeID) {
		return false
	}
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return false
	}
	if h.nodes != nil {
		if info, found := h.nodes.Get(id); found && info.Connected && !info.Reconnecting {
			return false
		}
	}
	mn := h.MeshNode()
	if mn == nil {
		return false
	}
	pid, ok := h.ResolveDeviceMeshPeer(id)
	if !ok || pid.IsZero() || pid == mn.PeerID() {
		return false
	}
	return mn.PeerRemoteAddr(pid) == nil
}

func (h *Hub) shouldShortCircuitHandoffPeer(nodeID string) (bool, string) {
	if h == nil || h.isLocalNodeTarget(nodeID) {
		return false, ""
	}
	key := handoffPeerBreakerKey(nodeID)
	if key == "" {
		return false, ""
	}
	if h.isMeshProjectPeerDisconnected(nodeID) {
		var shouldLog bool
		h.projectsMu.Lock()
		if h.handoffPeerBreakers == nil {
			h.handoffPeerBreakers = make(map[string]*handoffPeerBreakerState)
		}
		st := h.handoffPeerBreakers[key]
		if st == nil {
			st = &handoffPeerBreakerState{}
			h.handoffPeerBreakers[key] = st
		}
		if !st.offlineLogged {
			st.offlineLogged = true
			shouldLog = true
		}
		h.projectsMu.Unlock()
		if shouldLog {
			log.Printf("[projects] handoff peer=%s mesh disconnected; short-circuiting flush until reconnect", nodeID)
		}
		return true, "mesh_disconnected"
	}
	now := handoffPeerNowFunc()
	h.projectsMu.Lock()
	st := h.handoffPeerBreakers[key]
	if st != nil {
		st.offlineLogged = false
		if !st.openUntil.IsZero() && now.Before(st.openUntil) {
			h.projectsMu.Unlock()
			return true, "circuit_open"
		}
	}
	h.projectsMu.Unlock()
	return false, ""
}

func (h *Hub) recordHandoffPeerFailure(nodeID string, err error) {
	if h == nil || err == nil || h.isLocalNodeTarget(nodeID) || errors.Is(err, context.Canceled) {
		return
	}
	key := handoffPeerBreakerKey(nodeID)
	if key == "" {
		return
	}
	now := handoffPeerNowFunc()
	h.projectsMu.Lock()
	if h.handoffPeerBreakers == nil {
		h.handoffPeerBreakers = make(map[string]*handoffPeerBreakerState)
	}
	st := h.handoffPeerBreakers[key]
	if st == nil {
		st = &handoffPeerBreakerState{}
		h.handoffPeerBreakers[key] = st
	}
	st.consecutiveFailures++
	shift := st.consecutiveFailures - 1
	if shift > 6 {
		shift = 6
	}
	cooldown := handoffPeerBaseCooldown << shift
	if cooldown <= 0 || cooldown > handoffPeerMaxCooldown {
		cooldown = handoffPeerMaxCooldown
	}
	st.openUntil = now.Add(cooldown)
	failures := st.consecutiveFailures
	st.breakerLogged = true
	h.projectsMu.Unlock()
	h.RecordCircuitBreakerTrip()
	log.Printf("[projects] handoff peer=%s circuit open for %s after %d failure(s): %s", nodeID, cooldown.Round(time.Second), failures, compactLogError(err))
}

func (h *Hub) recordHandoffPeerSuccess(nodeID string) {
	h.ResetProjectHandoffPeer(nodeID)
}

// ResetProjectHandoffPeer clears any open handoff circuit breaker or offline
// suppression state for nodeID (and its resolved Mesh peer ID, if known).
func (h *Hub) ResetProjectHandoffPeer(nodeID string) {
	if h == nil {
		return
	}
	key := handoffPeerBreakerKey(nodeID)
	if key == "" {
		return
	}
	var meshKey string
	if pid, ok := h.ResolveDeviceMeshPeer(nodeID); ok && !pid.IsZero() {
		meshKey = handoffPeerBreakerKey(pid.String())
	}
	h.projectsMu.Lock()
	if h.handoffPeerBreakers != nil {
		delete(h.handoffPeerBreakers, key)
		if meshKey != "" && meshKey != key {
			delete(h.handoffPeerBreakers, meshKey)
		}
	}
	h.projectsMu.Unlock()
}

type taskProjectHandoffRequest struct {
	ProjectID    string
	FromRef      string
	Branch       string
	DeviceID     string
	WorkspaceID  string
	Workdir      string
	IncludeDirty bool
	RippleID     string
	ParentTaskID string
}

type taskProjectHandoffResult struct {
	WorkspaceID      string
	Workdir          string
	ResolvedFromRef  string
	DivergenceNotice string
	FlushedPeers     []string
}

func (h *Hub) prepareTaskProjectContext(ctx context.Context, projectID, fromRef, deviceID, workspaceID, workdir string) (resolvedWSID, resolvedWorkdir string, err error) {
	res, err := h.prepareTaskProjectHandoff(ctx, taskProjectHandoffRequest{
		ProjectID:   projectID,
		FromRef:     fromRef,
		DeviceID:    deviceID,
		WorkspaceID: workspaceID,
		Workdir:     workdir,
	})
	if err != nil {
		return "", "", err
	}
	return res.WorkspaceID, res.Workdir, nil
}

// isManagedWorktreeDirHint reports whether p looks like a host-local Pebble managed
// worktree or task scratch directory (POSIX or Windows path separators).
func isManagedWorktreeDirHint(p string) bool {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
	return strings.Contains(s, "/state/worktrees/") || strings.Contains(s, "/state/task-dirs/") ||
		strings.HasSuffix(s, "/state/worktrees") || strings.HasSuffix(s, "/state/task-dirs")
}

// isAbsoluteCrossPlatformPath detects POSIX (/...) or Windows (C:/... or //...) absolute paths
// regardless of the current Hub's OS.
func isAbsoluteCrossPlatformPath(p string) bool {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if strings.HasPrefix(s, "/") {
		return true
	}
	return len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' && s[2] == '/'
}

// isCrossHostMismatchedAbsWorkdir returns true when a caller supplied an absolute workdir
// from another host (or a host-local managed worktree path) that does not fall under the
// remote target node's mounted workspace root. Relative subdirs are always preserved.
func isCrossHostMismatchedAbsWorkdir(rawWorkdir, remoteWSRoot string) bool {
	wd := strings.TrimSpace(rawWorkdir)
	root := strings.TrimSpace(remoteWSRoot)
	if wd == "" || root == "" {
		return false
	}
	if isManagedWorktreeDirHint(wd) {
		return true
	}
	if !isAbsoluteCrossPlatformPath(wd) {
		return false
	}
	normWD := strings.TrimRight(strings.ReplaceAll(wd, "\\", "/"), "/")
	normRoot := strings.TrimRight(strings.ReplaceAll(root, "\\", "/"), "/")
	if normWD == normRoot || strings.HasPrefix(normWD, normRoot+"/") {
		return false
	}
	return true
}

func (h *Hub) prepareTaskProjectHandoff(ctx context.Context, req taskProjectHandoffRequest) (*taskProjectHandoffResult, error) {
	pid := strings.TrimSpace(req.ProjectID)
	resolvedWSID, resolvedWorkdir := strings.TrimSpace(req.WorkspaceID), strings.TrimSpace(req.Workdir)
	if pid == "" {
		return &taskProjectHandoffResult{WorkspaceID: resolvedWSID, Workdir: resolvedWorkdir}, nil
	}
	if err := h.authorizeProjectAccess(ctx, pid, ProjectOpHandoff); err != nil {
		return nil, err
	}
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		return nil, fmt.Errorf("project %q not found: %w", pid, ErrProjectNotFound)
	}
	ref := strings.TrimSpace(req.FromRef)
	if ref != "" {
		if err := project.ValidateRefName(ref); err != nil {
			return nil, err
		}
	}
	isLocalTarget := h.isLocalNodeTarget(req.DeviceID)
	targetRemoteNodeID := strings.TrimSpace(req.DeviceID)
	if isLocalTarget {
		var matched *config.NodeWorkspaceConfig
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			if resolvedWSID != "" && ws.ID != resolvedWSID {
				continue
			}
			cp := ws
			matched = &cp
			break
		}
		if matched == nil && resolvedWorkdir == "" {
			return nil, fmt.Errorf("project %q is not mounted on local host", proj.ID)
		}
		if matched != nil {
			resolvedWorkdir, resolvedWSID = cmp.Or(resolvedWorkdir, matched.Path), cmp.Or(resolvedWSID, matched.ID)
		}
	} else {
		if !h.isRemoteProjectNodeOnline(targetRemoteNodeID) {
			return nil, fmt.Errorf("node %q is offline: %w", req.DeviceID, ErrNodeOffline)
		}
		remoteWorkspaces := h.findRemoteNodeWorkspaces(targetRemoteNodeID)
		var matchedWS *remoteNodeWorkspace
		for i := range remoteWorkspaces {
			ws := remoteWorkspaces[i]
			if strings.TrimSpace(ws.ProjectID) != proj.ID {
				continue
			}
			if resolvedWSID != "" && ws.ID != resolvedWSID {
				continue
			}
			cp := ws
			matchedWS = &cp
			break
		}
		if matchedWS == nil && resolvedWorkdir == "" {
			return nil, fmt.Errorf("project %q is not mounted on node %q", proj.ID, req.DeviceID)
		}
		if matchedWS != nil {
			if resolvedWorkdir != "" && isCrossHostMismatchedAbsWorkdir(resolvedWorkdir, matchedWS.Path) {
				resolvedWorkdir = matchedWS.Path
			}
			resolvedWSID, resolvedWorkdir = cmp.Or(resolvedWSID, matchedWS.ID), cmp.Or(resolvedWorkdir, matchedWS.Path)
		}
	}

	explicitSrcNode := extractSourceNodeFromRef(ref, proj.Relay.EffectiveRefNamespace(), h.knownProjectNodes(proj.ID))
	flushedPeers := h.handoffFlushOtherPeersForProject(ctx, proj, req.DeviceID, explicitSrcNode, req.IncludeDirty)

	if execNode, exErr := h.projectNodeExecutor(req.DeviceID); exErr == nil && (!isLocalTarget || resolvedWorkdir != "") {
		fctx, fcancel := context.WithTimeout(ctx, handoffFlushFetchTimeout)
		fres, ferr := execNode.Sync(fctx, node.ProjectSyncArgs{
			ProjectID:    proj.ID,
			WorkspaceID:  resolvedWSID,
			Path:         resolvedWorkdir,
			Direction:    "fetch",
			RemoteName:   project.DefaultRemoteName,
			RelayMode:    proj.Relay.EffectiveMode(),
			RelayURL:     proj.Relay.URL,
			RefNamespace: proj.Relay.EffectiveRefNamespace(),
			CredEnvVar:   proj.Relay.CredEnvVar,
			ExpectedRoot: proj.RootCommit,
		})
		fcancel()
		if ferr != nil {
			log.Printf("[projects] handoff fetch skipped project=%s node=%s err=%s", proj.ID, execNode.NodeID(), compactLogError(ferr))
		} else if fres != nil && fres.Fetch != nil && fres.Fetch.Deferred {
			log.Printf("[projects] handoff fetch deferred project=%s node=%s busyOp=%s", proj.ID, execNode.NodeID(), fres.Fetch.BusyOp)
		}
	}

	res := &taskProjectHandoffResult{
		WorkspaceID:  resolvedWSID,
		Workdir:      resolvedWorkdir,
		FlushedPeers: flushedPeers,
	}
	if ref == "" {
		res.ResolvedFromRef, res.DivergenceNotice = h.resolveTaskAutoAlignRef(ctx, proj, req.DeviceID, resolvedWorkdir, req.Branch, req.IncludeDirty)
		res.ResolvedFromRef, res.DivergenceNotice = h.resolveOrPinBatchBaseRef(ctx, proj, req, resolvedWorkdir, res.ResolvedFromRef, res.DivergenceNotice)
	}
	return res, nil
}

func batchAnchorKey(rippleID, parentTaskID, projectID string) (key string, isRipple bool) {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return "", false
	}
	if rid := strings.TrimSpace(rippleID); rid != "" {
		return "ripple:" + rid + ":" + strings.ToLower(pid), true
	}
	if par := strings.TrimSpace(parentTaskID); par != "" {
		return "parent:" + par + ":" + strings.ToLower(pid), false
	}
	return "", false
}

func (h *Hub) resolveOrPinBatchBaseRef(ctx context.Context, proj project.ProjectConfig, req taskProjectHandoffRequest, resolvedWorkdir, autoAlignRef, divergenceNotice string) (string, string) {
	if h == nil || strings.TrimSpace(req.FromRef) != "" {
		return autoAlignRef, divergenceNotice
	}
	key, isRipple := batchAnchorKey(req.RippleID, req.ParentTaskID, proj.ID)
	if key == "" {
		return autoAlignRef, divergenceNotice
	}
	// Check in-memory cache first.
	h.projectsMu.Lock()
	existing := strings.TrimSpace(h.batchBaseRefs[key])
	h.projectsMu.Unlock()
	if existing != "" {
		return existing, divergenceNotice
	}
	// For Ripples, check persisted base_ref on the Ripple record.
	if isRipple && h.store != nil {
		if r, ok, err := h.store.GetRipple(strings.TrimSpace(req.RippleID)); err == nil && ok {
			if saved := strings.TrimSpace(r.BaseRef); saved != "" && (strings.TrimSpace(r.ProjectID) == "" || strings.EqualFold(strings.TrimSpace(r.ProjectID), proj.ID)) {
				h.projectsMu.Lock()
				if h.batchBaseRefs == nil {
					h.batchBaseRefs = make(map[string]string)
				}
				h.batchBaseRefs[key] = saved
				h.projectsMu.Unlock()
				return saved, divergenceNotice
			}
		}
	}
	// Do not silently pin a drifting commit when branch divergence is unresolved.
	if strings.TrimSpace(divergenceNotice) != "" {
		log.Printf("[projects] batch base_ref anchor skipped due to divergence project=%s batch=%s", proj.ID, key)
		return "", divergenceNotice
	}
	var anchorSHA string
	isLocal := h.isLocalNodeTarget(req.DeviceID)
	var mirrorPath string
	if h.mirrors != nil {
		if mp, err := h.mirrors.MirrorPath(proj.ID); err == nil {
			mirrorPath = mp
		}
	}
	tryRevParse := func(dir, ref string) string {
		dir, ref = strings.TrimSpace(dir), strings.TrimSpace(ref)
		if dir == "" || ref == "" {
			return ""
		}
		if sha, err := runGit(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", ref+"^{commit}"); err == nil {
			return strings.TrimSpace(sha)
		}
		return ""
	}
	if autoAlignRef != "" {
		if mirrorPath != "" {
			anchorSHA = tryRevParse(mirrorPath, autoAlignRef)
		}
		if anchorSHA == "" && isLocal && resolvedWorkdir != "" {
			anchorSHA, _ = resolveTaskFromRef(ctx, resolvedWorkdir, autoAlignRef, proj.Relay.EffectiveRefNamespace())
		}
	}
	if anchorSHA == "" && mirrorPath != "" {
		for _, cand := range []string{req.Branch, proj.DefaultBranch, "HEAD"} {
			if cand = strings.TrimSpace(cand); cand == "" {
				continue
			}
			if sha := tryRevParse(mirrorPath, cand); sha != "" {
				anchorSHA = sha
				break
			}
			if !strings.HasPrefix(cand, "refs/") && cand != "HEAD" {
				if sha := tryRevParse(mirrorPath, "refs/heads/"+cand); sha != "" {
					anchorSHA = sha
					break
				}
			}
		}
	}
	if anchorSHA == "" && isLocal && resolvedWorkdir != "" {
		anchorSHA = tryRevParse(resolvedWorkdir, "HEAD")
	}
	if anchorSHA == "" {
		log.Printf("[projects] batch base_ref anchor unavailable project=%s batch=%s (no consistent baseline commit)", proj.ID, key)
		return autoAlignRef, divergenceNotice
	}
	h.projectsMu.Lock()
	if h.batchBaseRefs == nil {
		h.batchBaseRefs = make(map[string]string)
	}
	if prev := strings.TrimSpace(h.batchBaseRefs[key]); prev != "" {
		h.projectsMu.Unlock()
		return prev, divergenceNotice
	}
	h.batchBaseRefs[key] = anchorSHA
	h.projectsMu.Unlock()
	if isRipple && h.store != nil {
		if r, ok, err := h.store.GetRipple(strings.TrimSpace(req.RippleID)); err == nil && ok && strings.TrimSpace(r.BaseRef) == "" {
			r.BaseRef = anchorSHA
			if uErr := h.store.UpdateRipple(r); uErr != nil {
				log.Printf("[projects] failed to persist ripple base_ref ripple=%s baseRef=%s err=%v", r.ID, anchorSHA, uErr)
			}
		}
	}
	log.Printf("[projects] batch base_ref anchored project=%s batch=%s baseRef=%s", proj.ID, key, anchorSHA)
	return anchorSHA, divergenceNotice
}

// syncUpstreamDepsBeforeRun flushes upstream dependency nodes to the Hub mirror
// and runs a bounded blocking fetch on the downstream task's execution node so
// upstream worktree refs (refs/pebble/nodes/*) are present before the agent runs.
// Returns an optional warning notice to inject into the task prompt on failure.
func (h *Hub) syncUpstreamDepsBeforeRun(ctx context.Context, task state.BotTask) string {
	if h == nil || strings.TrimSpace(task.ProjectID) == "" || len(task.DependsOn) == 0 {
		return ""
	}
	pid := strings.TrimSpace(task.ProjectID)
	proj, ok := h.findProjectConfig(pid)
	if !ok {
		msg := fmt.Sprintf("[Mirror Sync Warning] project %q not found while syncing upstream dependencies for task %s; refs/pebble/nodes/* may be stale.", pid, task.ID)
		log.Printf("[projects] post-dep sync skipped task=%s project=%s err=project_not_found", task.ID, pid)
		return msg
	}
	targetIsLocal := h.isLocalNodeTarget(task.DeviceID)
	targetCanon := strings.TrimSpace(task.DeviceID)
	if targetIsLocal {
		targetCanon = h.localProjectNodeID()
	}

	type depNode struct {
		nodeID  string
		isLocal bool
	}
	seen := make(map[string]bool)
	var upNodes []depNode
	if h.store != nil {
		for _, depID := range task.DependsOn {
			dep, found, err := h.store.GetBotTask(depID)
			if err != nil || !found {
				continue
			}
			isLoc := h.isLocalNodeTarget(dep.DeviceID)
			nid := strings.TrimSpace(dep.DeviceID)
			if isLoc {
				nid = h.localProjectNodeID()
			}
			key := strings.ToLower(nid)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			if isLoc == targetIsLocal && strings.EqualFold(nid, targetCanon) {
				continue
			}
			upNodes = append(upNodes, depNode{nodeID: nid, isLocal: isLoc})
		}
	}

	var warnings []string
	if len(upNodes) > 0 {
		pushCtx, pushCancel := context.WithTimeout(ctx, handoffFlushPushTimeout)
		var mu sync.Mutex
		var wg sync.WaitGroup
		pushedAny := false
		for _, un := range upNodes {
			wg.Add(1)
			go func(u depNode) {
				defer wg.Done()
				ok := h.handoffPushSinglePeer(pushCtx, proj, u.nodeID, u.isLocal, false)
				mu.Lock()
				if ok {
					pushedAny = true
				} else {
					warnings = append(warnings, fmt.Sprintf("push-flush from upstream node %q did not complete (timeout or error)", u.nodeID))
				}
				mu.Unlock()
			}(un)
		}
		wg.Wait()
		pushCancel()
		if pushedAny {
			h.invalidateMirrorDigest(proj.ID)
			if h.mirrors != nil {
				h.mirrors.InvalidateInspectCache(proj.ID)
			}
		}
	}

	execNode, exErr := h.projectNodeExecutor(task.DeviceID)
	if exErr != nil {
		warn := fmt.Sprintf("fetch on downstream node %q unavailable: %s", cmp.Or(strings.TrimSpace(task.DeviceID), "local"), compactLogError(exErr))
		warnings = append(warnings, warn)
		log.Printf("[projects] post-dep fetch skipped task=%s project=%s node=%s err=%s", task.ID, proj.ID, task.DeviceID, compactLogError(exErr))
	} else if !targetIsLocal || strings.TrimSpace(task.Workdir) != "" {
		fctx, fcancel := context.WithTimeout(ctx, handoffFlushFetchTimeout)
		fres, ferr := execNode.Sync(fctx, node.ProjectSyncArgs{
			ProjectID:    proj.ID,
			WorkspaceID:  task.WorkspaceID,
			Path:         task.Workdir,
			Direction:    "fetch",
			RemoteName:   project.DefaultRemoteName,
			RelayMode:    proj.Relay.EffectiveMode(),
			RelayURL:     proj.Relay.URL,
			RefNamespace: proj.Relay.EffectiveRefNamespace(),
			CredEnvVar:   proj.Relay.CredEnvVar,
			ExpectedRoot: proj.RootCommit,
		})
		fcancel()
		if ferr != nil {
			warn := fmt.Sprintf("fetch refs/pebble/nodes/* on node %q failed: %s", execNode.NodeID(), compactLogError(ferr))
			warnings = append(warnings, warn)
			log.Printf("[projects] post-dep fetch failed task=%s project=%s node=%s err=%s", task.ID, proj.ID, execNode.NodeID(), compactLogError(ferr))
		} else if fres != nil && fres.Fetch != nil && fres.Fetch.Deferred {
			warn := fmt.Sprintf("fetch refs/pebble/nodes/* on node %q deferred (busyOp=%s)", execNode.NodeID(), fres.Fetch.BusyOp)
			warnings = append(warnings, warn)
			log.Printf("[projects] post-dep fetch deferred task=%s project=%s node=%s busyOp=%s", task.ID, proj.ID, execNode.NodeID(), fres.Fetch.BusyOp)
		}
	}

	if len(warnings) == 0 {
		return ""
	}
	return "[Mirror Sync Warning] " + strings.Join(warnings, "; ") + ". Upstream refs/pebble/nodes/* may be stale—verify commit SHAs before editing or merging."
}

type handoffPeerCandidate struct {
	nodeID   string
	isLocal  bool
	explicit bool
	freshAt  time.Time
}

func (h *Hub) handoffFlushOtherPeersForProject(ctx context.Context, proj project.ProjectConfig, targetDeviceID, explicitSrcNode string, includeDirty bool) []string {
	if h == nil {
		return nil
	}
	localID := h.localProjectNodeID()
	targetIsLocal := h.isLocalNodeTarget(targetDeviceID)
	targetCanon := strings.TrimSpace(targetDeviceID)
	if targetIsLocal {
		targetCanon = localID
	}
	freshness := h.peerProjectFreshness(ctx, proj.ID)

	var cands []handoffPeerCandidate
	seen := make(map[string]bool)
	for _, m := range h.listProjectMounts(proj.ID) {
		if !m.Online || (!m.IsLocal && !m.Permits(node.PermFiles)) {
			continue
		}
		if m.IsLocal && targetIsLocal {
			continue
		}
		if !m.IsLocal && strings.EqualFold(strings.TrimSpace(m.NodeID), targetCanon) {
			continue
		}
		if !m.IsLocal {
			if skip, _ := h.shouldShortCircuitHandoffPeer(m.NodeID); skip {
				continue
			}
		}
		isExplicit := explicitSrcNode != "" && (strings.EqualFold(m.NodeID, explicitSrcNode) || (m.IsLocal && h.isLocalNodeTarget(explicitSrcNode)))
		if !m.IsSyncEnabled() && !isExplicit {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(m.NodeID))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		cands = append(cands, handoffPeerCandidate{
			nodeID:   strings.TrimSpace(m.NodeID),
			isLocal:  m.IsLocal,
			explicit: isExplicit,
			freshAt:  freshness[key],
		})
	}
	if len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].explicit != cands[j].explicit {
			return cands[i].explicit
		}
		if !cands[i].freshAt.Equal(cands[j].freshAt) {
			return cands[i].freshAt.After(cands[j].freshAt)
		}
		return strings.ToLower(cands[i].nodeID) < strings.ToLower(cands[j].nodeID)
	})

	pushCtx, cancel := context.WithTimeout(ctx, handoffFlushPushTimeout)
	defer cancel()

	var mu sync.Mutex
	var flushed []string
	var wg sync.WaitGroup
	for _, cand := range cands {
		wg.Add(1)
		go func(c handoffPeerCandidate) {
			defer wg.Done()
			if h.handoffPushSinglePeer(pushCtx, proj, c.nodeID, c.isLocal, includeDirty) {
				mu.Lock()
				flushed = append(flushed, c.nodeID)
				mu.Unlock()
			}
		}(cand)
	}
	wg.Wait()
	if len(flushed) > 0 {
		sort.Strings(flushed)
		h.invalidateMirrorDigest(proj.ID)
		if h.mirrors != nil {
			h.mirrors.InvalidateInspectCache(proj.ID)
		}
	}
	return flushed
}

func (h *Hub) handoffPushSinglePeer(ctx context.Context, proj project.ProjectConfig, nodeID string, isLocal, includeDirty bool) bool {
	if !isLocal {
		if skip, _ := h.shouldShortCircuitHandoffPeer(nodeID); skip {
			return false
		}
	}
	targetID := nodeID
	if isLocal {
		targetID = "local"
	}
	execNode, err := h.projectNodeExecutor(targetID)
	if err != nil {
		if !isLocal {
			h.recordHandoffPeerFailure(nodeID, err)
		}
		return false
	}
	pushedAny := false
	rpcSucceeded := false
	swUntracked := proj.Sync.IsShadowWIPUntracked()
	for _, m := range h.listProjectMounts(proj.ID) {
		if isLocal != m.IsLocal || (!isLocal && !strings.EqualFold(strings.TrimSpace(m.NodeID), strings.TrimSpace(nodeID))) {
			continue
		}
		sw := proj.Sync.ShadowWIP
		if m.ShadowWIP != nil {
			sw = *m.ShadowWIP
		}
		if includeDirty {
			sw = true
		}
		sr, perr := execNode.Sync(ctx, node.ProjectSyncArgs{
			ProjectID:          proj.ID,
			WorkspaceID:        m.WorkspaceID,
			Path:               m.Path,
			Direction:          "push",
			RemoteName:         project.DefaultRemoteName,
			RelayMode:          proj.Relay.EffectiveMode(),
			RelayURL:           proj.Relay.URL,
			RefNamespace:       proj.Relay.EffectiveRefNamespace(),
			CredEnvVar:         proj.Relay.CredEnvVar,
			ShadowWIP:          &sw,
			ShadowWIPUntracked: &swUntracked,
			ExpectedRoot:       proj.RootCommit,
		})
		if perr != nil {
			if !isLocal {
				h.recordHandoffPeerFailure(nodeID, perr)
				break
			}
			log.Printf("[projects] handoff flush push skipped project=%s node=%s err=%s", proj.ID, execNode.NodeID(), compactLogError(perr))
			continue
		}
		rpcSucceeded = true
		if sr != nil && sr.Push != nil {
			if sr.Push.Deferred {
				log.Printf("[projects] handoff flush push deferred project=%s node=%s busyOp=%s", proj.ID, execNode.NodeID(), sr.Push.BusyOp)
				continue
			}
			if sr.Push.Pushed {
				pushedAny = true
			}
		} else if !isLocal {
			pushedAny = true
		}
	}
	if !isLocal && rpcSucceeded {
		h.recordHandoffPeerSuccess(nodeID)
	}
	return pushedAny
}

type branchPeerTip struct {
	nodeID      string
	fullRef     string
	sha         string
	shortSHA    string
	committedAt string
}

func shortGitSHA(sha string) string {
	s := strings.TrimSpace(sha)
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func isGitAncestor(ctx context.Context, dir, ancestorSHA, descendantSHA string) bool {
	a, d := strings.TrimSpace(ancestorSHA), strings.TrimSpace(descendantSHA)
	if a == "" || d == "" {
		return false
	}
	if strings.EqualFold(a, d) {
		return true
	}
	_, err := runGit(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "merge-base", "--is-ancestor", a, d)
	return err == nil
}

func hasGitCommit(ctx context.Context, dir, sha string) bool {
	s := strings.TrimSpace(sha)
	if dir == "" || s == "" {
		return false
	}
	_, err := runGit(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", s+"^{commit}")
	return err == nil
}

func formatBranchDivergenceNotice(projectID, branch string, tips []branchPeerTip) string {
	if len(tips) == 0 {
		return ""
	}
	sorted := append([]branchPeerTip(nil), tips...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].nodeID != sorted[j].nodeID {
			return strings.ToLower(sorted[i].nodeID) < strings.ToLower(sorted[j].nodeID)
		}
		return sorted[i].fullRef < sorted[j].fullRef
	})
	var b strings.Builder
	fmt.Fprintf(&b, "[Mesh Sync Divergence Notice]\nProject %q branch %q has diverged across mesh peers; auto-alignment was skipped to avoid silently picking or overwriting a branch tip.\nDiverged peer refs:\n", projectID, branch)
	for _, tip := range sorted {
		refLabel := strings.TrimSpace(tip.fullRef)
		if refLabel == "" {
			refLabel = tip.nodeID + "/" + branch
		}
		fmt.Fprintf(&b, "- %s: %s (%s)\n", tip.nodeID, refLabel, cmp.Or(tip.shortSHA, shortGitSHA(tip.sha)))
	}
	b.WriteString("Specify fromRef explicitly (for example <nodeId>/" + branch + ") or reconcile the diverged branches before syncing.")
	return b.String()
}

func (h *Hub) buildProjectMirrorDivergenceNotice(ctx context.Context, proj project.ProjectConfig) string {
	if h == nil || h.mirrors == nil {
		return ""
	}
	st, err := h.inspectProjectMirror(ctx, proj)
	if err != nil || st == nil || !st.Exists || len(st.Comparisons) == 0 {
		return ""
	}
	var notices []string
	for _, comp := range st.Comparisons {
		if !comp.Diverged {
			continue
		}
		tips := make([]branchPeerTip, 0, len(comp.Nodes))
		for _, n := range comp.Nodes {
			if strings.TrimSpace(n.SHA) == "" {
				continue
			}
			tips = append(tips, branchPeerTip{
				nodeID:      n.NodeID,
				fullRef:     n.FullRef,
				sha:         n.SHA,
				shortSHA:    cmp.Or(n.ShortSHA, shortGitSHA(n.SHA)),
				committedAt: n.CommittedAt,
			})
		}
		if len(tips) >= 2 {
			notices = append(notices, formatBranchDivergenceNotice(proj.ID, comp.Branch, tips))
		}
	}
	return strings.Join(notices, "\n\n")
}

func (h *Hub) resolveTaskAutoAlignRef(ctx context.Context, proj project.ProjectConfig, deviceID, resolvedWorkdir, requestedBranch string, includeDirty bool) (resolvedFromRef, divergenceNotice string) {
	if h == nil || h.mirrors == nil {
		return "", ""
	}
	mirrorStatus, err := h.inspectProjectMirror(ctx, proj)
	if err != nil || mirrorStatus == nil || !mirrorStatus.Exists || len(mirrorStatus.Comparisons) == 0 {
		return "", ""
	}
	mirrorPath, err := h.mirrors.MirrorPath(proj.ID)
	if err != nil {
		return "", ""
	}

	isLocal := h.isLocalNodeTarget(deviceID)
	targetNodeID := strings.TrimSpace(deviceID)
	if isLocal {
		targetNodeID = h.localProjectNodeID()
	}

	var targetCurrentBranch string
	var targetLocalDirty bool
	if isLocal && resolvedWorkdir != "" {
		if b, dirty, isGit := project.FastProbeBranchAndDirty(ctx, resolvedWorkdir); isGit {
			targetCurrentBranch, targetLocalDirty = strings.TrimSpace(b), dirty
		}
	}

	findComp := func(branchName string) *project.BranchComparison {
		want := strings.TrimSpace(branchName)
		if want == "" {
			return nil
		}
		for i := range mirrorStatus.Comparisons {
			if mirrorStatus.Comparisons[i].Branch == want {
				return &mirrorStatus.Comparisons[i]
			}
		}
		return nil
	}
	var comp *project.BranchComparison
	for _, candidateBranch := range []string{requestedBranch, targetCurrentBranch, proj.DefaultBranch, mirrorStatus.DefaultBranch} {
		if c := findComp(candidateBranch); c != nil {
			comp = c
			break
		}
	}
	if comp == nil {
		return "", ""
	}

	var targetSHA string
	if isLocal && resolvedWorkdir != "" {
		if sha, rerr := runGit(ctx, resolvedWorkdir, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", "refs/heads/"+comp.Branch+"^{commit}"); rerr == nil && strings.TrimSpace(sha) != "" {
			targetSHA = strings.TrimSpace(sha)
		} else if sha, herr := runGit(ctx, resolvedWorkdir, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", "HEAD^{commit}"); herr == nil && strings.TrimSpace(sha) != "" {
			targetSHA = strings.TrimSpace(sha)
		}
	} else {
		for _, n := range comp.Nodes {
			if strings.EqualFold(strings.TrimSpace(n.NodeID), targetNodeID) {
				targetSHA = strings.TrimSpace(n.SHA)
				break
			}
		}
	}

	tips := make([]branchPeerTip, 0, len(comp.Nodes)+1)
	replacedTarget := false
	for _, n := range comp.Nodes {
		sha := strings.TrimSpace(n.SHA)
		if sha == "" {
			continue
		}
		if isLocal && targetSHA != "" && strings.EqualFold(strings.TrimSpace(n.NodeID), targetNodeID) {
			tips = append(tips, branchPeerTip{
				nodeID:      targetNodeID,
				fullRef:     cmp.Or(n.FullRef, "refs/heads/"+comp.Branch),
				sha:         targetSHA,
				shortSHA:    shortGitSHA(targetSHA),
				committedAt: n.CommittedAt,
			})
			replacedTarget = true
			continue
		}
		tips = append(tips, branchPeerTip{
			nodeID:      n.NodeID,
			fullRef:     n.FullRef,
			sha:         sha,
			shortSHA:    cmp.Or(n.ShortSHA, shortGitSHA(sha)),
			committedAt: n.CommittedAt,
		})
	}
	if isLocal && targetSHA != "" && !replacedTarget {
		tips = append(tips, branchPeerTip{
			nodeID:   targetNodeID,
			fullRef:  "refs/heads/" + comp.Branch,
			sha:      targetSHA,
			shortSHA: shortGitSHA(targetSHA),
		})
	}

	ancestorCheck := func(ancSHA, descSHA string) (isAnc bool, known bool) {
		if strings.EqualFold(ancSHA, descSHA) {
			return true, true
		}
		if isLocal && resolvedWorkdir != "" && hasGitCommit(ctx, resolvedWorkdir, ancSHA) && hasGitCommit(ctx, resolvedWorkdir, descSHA) {
			return isGitAncestor(ctx, resolvedWorkdir, ancSHA, descSHA), true
		}
		if hasGitCommit(ctx, mirrorPath, ancSHA) && hasGitCommit(ctx, mirrorPath, descSHA) {
			return isGitAncestor(ctx, mirrorPath, ancSHA, descSHA), true
		}
		return false, false
	}

	diverged := comp.Diverged
	if !diverged && len(tips) > 1 {
	pairCheck:
		for i := 0; i < len(tips); i++ {
			for j := i + 1; j < len(tips); j++ {
				if strings.EqualFold(tips[i].sha, tips[j].sha) {
					continue
				}
				iAncJ, okIJ := ancestorCheck(tips[i].sha, tips[j].sha)
				jAncI, okJI := ancestorCheck(tips[j].sha, tips[i].sha)
				if okIJ && okJI && !iAncJ && !jAncI {
					diverged = true
					break pairCheck
				}
			}
		}
	}
	if diverged {
		return "", formatBranchDivergenceNotice(proj.ID, comp.Branch, tips)
	}

	if includeDirty && targetLocalDirty {
		return "", ""
	}
	if targetSHA == "" {
		return "", ""
	}

	var best *branchPeerTip
	for i := range tips {
		cand := tips[i]
		if strings.EqualFold(strings.TrimSpace(cand.nodeID), targetNodeID) {
			continue
		}
		if strings.EqualFold(cand.sha, targetSHA) {
			continue
		}
		ahead, ok := ancestorCheck(targetSHA, cand.sha)
		if !ok || !ahead {
			continue
		}
		if best == nil {
			cp := cand
			best = &cp
			continue
		}
		if strings.EqualFold(best.sha, cand.sha) {
			if parseSyncTimestamp(cand.committedAt).After(parseSyncTimestamp(best.committedAt)) ||
				(parseSyncTimestamp(cand.committedAt).Equal(parseSyncTimestamp(best.committedAt)) && strings.ToLower(cand.nodeID) < strings.ToLower(best.nodeID)) {
				cp := cand
				best = &cp
			}
			continue
		}
		if candAhead, cok := ancestorCheck(best.sha, cand.sha); cok && candAhead {
			cp := cand
			best = &cp
		}
	}
	if best == nil || strings.TrimSpace(best.fullRef) == "" {
		return "", ""
	}
	if isLocal && resolvedWorkdir != "" {
		if _, rerr := resolveTaskFromRef(ctx, resolvedWorkdir, best.fullRef, proj.Relay.EffectiveRefNamespace()); rerr != nil {
			log.Printf("[projects] auto-align ref %q not yet resolvable in %q: %v", best.fullRef, resolvedWorkdir, rerr)
			return "", ""
		}
	}
	return best.fullRef, ""
}

func (h *Hub) knownProjectNodes(projectID string) map[string]bool {
	out := make(map[string]bool)
	for _, m := range h.listProjectMounts(projectID) {
		out[m.NodeID] = true
		if m.IsLocal {
			out["local"] = true
		}
	}
	return out
}

func extractSourceNodeFromRef(fromRef, refNamespace string, knownNodes map[string]bool) string {
	ref := strings.TrimSpace(fromRef)
	if ref == "" {
		return ""
	}
	ns := strings.TrimRight(refNamespace, "/")
	ns = cmp.Or(ns, project.DefaultRefNamespace)
	for _, prefix := range []string{ns + "/", project.DefaultRefNamespace + "/", project.LocalNodeTrackingBase + "/", "pebble/"} {
		if strings.HasPrefix(ref, prefix) {
			rest := strings.TrimPrefix(ref, prefix)
			if nodeID, _, ok := strings.Cut(rest, "/"); ok && nodeID != "" {
				return nodeID
			}
		}
	}
	if !strings.HasPrefix(ref, "refs/") {
		if seg, rest, ok := strings.Cut(ref, "/"); ok && seg != "" && rest != "" && knownNodes[seg] {
			return seg
		}
	}
	return ""
}

func (h *Hub) bestEffortPushNodeForProject(ctx context.Context, proj project.ProjectConfig, nodeID string) {
	isLocal := h.isLocalNodeTarget(nodeID)
	if !isLocal {
		if skip, _ := h.shouldShortCircuitHandoffPeer(nodeID); skip {
			return
		}
	}
	execNode, err := h.projectNodeExecutor(nodeID)
	if err != nil {
		if !isLocal {
			h.recordHandoffPeerFailure(nodeID, err)
		}
		return
	}
	swUntracked := proj.Sync.IsShadowWIPUntracked()
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for _, m := range h.listProjectMounts(proj.ID) {
		if isLocal != m.IsLocal || (!isLocal && !strings.EqualFold(strings.TrimSpace(m.NodeID), strings.TrimSpace(nodeID))) {
			continue
		}
		sw := proj.Sync.ShadowWIP
		if m.ShadowWIP != nil {
			sw = *m.ShadowWIP
		}
		if _, perr := execNode.Sync(pctx, node.ProjectSyncArgs{
			ProjectID:          proj.ID,
			WorkspaceID:        m.WorkspaceID,
			Path:               m.Path,
			Direction:          "push",
			RemoteName:         project.DefaultRemoteName,
			RelayMode:          proj.Relay.EffectiveMode(),
			RelayURL:           proj.Relay.URL,
			RefNamespace:       proj.Relay.EffectiveRefNamespace(),
			CredEnvVar:         proj.Relay.CredEnvVar,
			ShadowWIP:          &sw,
			ShadowWIPUntracked: &swUntracked,
			ExpectedRoot:       proj.RootCommit,
		}); perr != nil {
			if !isLocal {
				h.recordHandoffPeerFailure(nodeID, perr)
				return
			}
		} else if !isLocal {
			h.recordHandoffPeerSuccess(nodeID)
		}
	}
}

func (h *Hub) triggerBestEffortProjectPush(projectID, deviceID, workspaceID, workdir string) {
	if h == nil || h.isClosed() {
		return
	}
	var proj project.ProjectConfig
	var ok bool
	if pid := strings.TrimSpace(projectID); pid != "" {
		proj, ok = h.findProjectConfig(pid)
	}
	if !ok {
		proj, _, ok = h.resolveProjectForMount(deviceID, workspaceID, workdir)
	}
	if !ok {
		return
	}
	h.GoBackground(func() {
		pctx, cancel := context.WithTimeout(h.bgCtx, 30*time.Second)
		defer cancel()
		h.bestEffortPushNodeForProject(pctx, proj, deviceID)
	})
}

func resolveTaskFromRef(ctx context.Context, repoRoot, fromRef, refNamespace string) (string, error) {
	ref := strings.TrimSpace(fromRef)
	if ref == "" {
		return "", nil
	}
	if err := project.ValidateRefName(ref); err != nil {
		return "", err
	}
	ns := strings.TrimRight(strings.TrimSpace(refNamespace), "/")
	ns = cmp.Or(ns, project.DefaultRefNamespace)
	candidates := []string{ref}
	if strings.HasPrefix(ref, ns+"/") {
		mapped := project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, ns+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if ns != project.DefaultRefNamespace && strings.HasPrefix(ref, project.DefaultRefNamespace+"/") {
		mapped := project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, project.DefaultRefNamespace+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(ref, project.UpstreamRefsPrefix+"/") {
		mapped := project.LocalUpstreamTrackingBase + "/" + strings.TrimPrefix(ref, project.UpstreamRefsPrefix+"/")
		candidates = append([]string{mapped}, candidates...)
	}
	if strings.HasPrefix(ref, "pebble/") {
		candidates = append([]string{project.LocalNodeTrackingBase + "/" + strings.TrimPrefix(ref, "pebble/")}, candidates...)
	}
	if strings.HasPrefix(ref, "pebble-upstream/") {
		candidates = append([]string{project.LocalUpstreamTrackingBase + "/" + strings.TrimPrefix(ref, "pebble-upstream/")}, candidates...)
	}
	if strings.HasPrefix(ref, "upstream/") {
		branch := strings.TrimPrefix(ref, "upstream/")
		candidates = append([]string{project.LocalUpstreamTrackingBase + "/heads/" + branch, project.LocalUpstreamTrackingBase + "/" + branch}, candidates...)
	}
	if !strings.HasPrefix(ref, "refs/") {
		if nodeSeg, branchSeg, ok := strings.Cut(ref, "/"); ok && nodeSeg != "" && branchSeg != "" {
			candidates = append([]string{project.LocalNodeTrackingBase + "/" + nodeSeg + "/heads/" + branchSeg, project.LocalNodeTrackingBase + "/" + nodeSeg + "/" + branchSeg}, candidates...)
		}
		candidates = append(candidates, "refs/heads/"+ref, "refs/remotes/origin/"+ref, project.LocalUpstreamTrackingBase+"/heads/"+ref)
	}
	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		if cand == "" || seen[cand] {
			continue
		}
		seen[cand] = true
		if sha, err := runGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "rev-parse", "--verify", cand+"^{commit}"); err == nil && strings.TrimSpace(sha) != "" {
			return strings.TrimSpace(sha), nil
		}
	}
	if !strings.HasPrefix(ref, "refs/") {
		if out, err := runGit(ctx, repoRoot, []string{"GIT_OPTIONAL_LOCKS=0"}, "for-each-ref", "--format=%(refname) %(objectname)", project.LocalNodeTrackingBase); err == nil {
			prefix := project.LocalNodeTrackingBase + "/"
			var matches []string
			for _, line := range strings.Split(out, "\n") {
				fields := strings.Fields(line)
				if len(fields) != 2 || !strings.HasPrefix(fields[0], prefix) {
					continue
				}
				rest := strings.TrimPrefix(fields[0], prefix)
				if _, sub, ok := strings.Cut(rest, "/"); ok && strings.HasPrefix(sub, "heads/") && strings.TrimPrefix(sub, "heads/") == ref {
					matches = append(matches, fields[1])
				}
			}
			sort.Strings(matches)
			if len(matches) == 1 || (len(matches) > 1 && matches[0] == matches[len(matches)-1]) {
				return matches[0], nil
			}
			if len(matches) > 1 {
				return "", &project.Error{Code: project.ErrCodeInvalidRef, Message: fmt.Sprintf("fromRef %q is ambiguous across multiple nodes; specify <nodeId>/%s or full ref", ref, ref)}
			}
		}
	}
	return "", &project.Error{Code: project.ErrCodeInvalidRef, Message: fmt.Sprintf("fromRef %q could not be resolved in %q", ref, repoRoot)}
}

const projectsContextOpenTag, projectsContextCloseTag, maxBotProjectsContextChars = `<pebble_projects_context kind="reference-data">`, `</pebble_projects_context>`, 3000

func isActiveOrWaitingTaskStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case state.TaskStatusQueued, state.TaskStatusRunning, state.TaskStatusWaiting, state.TaskStatusPausedQuota, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover:
		return true
	default:
		return false
	}
}

func formatBoundedProjectsContext(body string, maxChars int) string {
	if body = strings.TrimSpace(body); body == "" {
		return ""
	}
	if maxChars <= 0 {
		maxChars = maxBotProjectsContextChars
	}
	wrapperOverhead := len(projectsContextOpenTag) + len(projectsContextCloseTag) + 2
	maxBody := maxChars - wrapperOverhead
	if maxBody <= 0 {
		return projectsContextOpenTag + "\n" + projectsContextCloseTag
	}
	if len(body) > maxBody && utf8.RuneCountInString(body) > maxBody {
		const truncNote = "\n... [truncated; run `pebble project list` or `pebble worktree list` for full list]"
		if noteRunes := len(truncNote); maxBody > noteRunes {
			cut := sliceFirstRunes(body, maxBody-noteRunes)
			if idx := strings.LastIndex(cut, "\n"); idx > 0 {
				cut = cut[:idx]
			}
			body = strings.TrimRight(cut, "\n") + truncNote
		} else {
			body = sliceFirstRunes(body, maxBody)
		}
	}
	var b strings.Builder
	b.Grow(len(projectsContextOpenTag) + len(body) + len(projectsContextCloseTag) + 2)
	b.WriteString(projectsContextOpenTag)
	b.WriteByte('\n')
	b.WriteString(body)
	b.WriteByte('\n')
	b.WriteString(projectsContextCloseTag)
	return b.String()
}

func (h *Hub) BuildBotProjectsContext(botID string) string {
	if h == nil {
		return ""
	}
	botID = strings.TrimSpace(botID)
	var bot config.BotConfig
	var hasBot bool
	if botID != "" {
		bot, hasBot = h.GetBot(botID)
	}
	cfgs := h.snapshotProjectConfigs()
	if len(cfgs) == 0 {
		return ""
	}
	var accessible []project.ProjectConfig
	if !hasBot {
		accessible = cfgs
	} else {
		accessible = make([]project.ProjectConfig, 0, len(cfgs))
		for _, p := range cfgs {
			if bot.CanAccessProject(p.ID) {
				accessible = append(accessible, p)
			}
		}
	}
	if len(accessible) == 0 {
		return ""
	}
	if len(accessible) > 1 {
		sort.Slice(accessible, func(i, j int) bool { return accessible[i].ID < accessible[j].ID })
	}
	allMounts := h.listAllProjectMounts("")
	mountsByProject := make(map[string][]projectNodeWorkspace, len(accessible))
	for _, m := range allMounts {
		mountsByProject[m.ProjectID] = append(mountsByProject[m.ProjectID], m)
	}
	var b strings.Builder
	b.Grow(len(accessible)*160 + 160)
	b.WriteString("## Projects")
	var quoteBuf [64]byte
	for _, proj := range accessible {
		b.WriteString("\n- ")
		b.WriteString(proj.ID)
		name := strings.TrimSpace(proj.Name)
		hasName := name != "" && name != proj.ID
		defBranch := strings.TrimSpace(proj.DefaultBranch)
		hasBranch := defBranch != ""
		if hasName || hasBranch {
			b.WriteString(" (")
			if hasName {
				b.WriteString("name=")
				b.Write(strconv.AppendQuote(quoteBuf[:0], name))
				if hasBranch {
					b.WriteString(", ")
				}
			}
			if hasBranch {
				b.WriteString("defaultBranch=")
				b.WriteString(defBranch)
			}
			b.WriteByte(')')
		}
		mounts := mountsByProject[proj.ID]
		if len(mounts) > 1 {
			sort.Slice(mounts, func(i, j int) bool {
				if mounts[i].IsLocal != mounts[j].IsLocal {
					return mounts[i].IsLocal
				}
				if mounts[i].NodeID != mounts[j].NodeID {
					return mounts[i].NodeID < mounts[j].NodeID
				}
				if mounts[i].WorkspaceID != mounts[j].WorkspaceID {
					return mounts[i].WorkspaceID < mounts[j].WorkspaceID
				}
				return mounts[i].Path < mounts[j].Path
			})
		}
		for _, m := range mounts {
			b.WriteString("\n  - node=")
			b.WriteString(m.NodeID)
			if m.IsLocal {
				b.WriteString(" [local] path=")
			} else {
				b.WriteString(" [remote] path=")
			}
			b.WriteString(m.Path)
		}
	}
	b.WriteString("\nFor live branch, dirty state, or active worktrees, run `pebble project status` or `pebble worktree list`.")
	return formatBoundedProjectsContext(b.String(), maxBotProjectsContextChars)
}
