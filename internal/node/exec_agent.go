package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/worktree"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const minInteractiveRemoteTimeoutSec, maxOutboundQueueSize, remoteTaskIdleTTL, maxRetainedRemoteTasks = 900, 128, 2 * time.Hour, 64

type remoteAgentTask struct {
	taskID                                                                                     string
	bot                                                                                        config.BotConfig
	harnessKind, workdir, baseWorkdir, isolation, worktreePath, baseRef, scratchDir, mcpHubURL string
	extraEnv                                                                                   map[string]string
	permissionMode, systemPromptAppend, setupCommand                                           string
	turnMu, mu                                                                                 sync.Mutex
	running, inTurn, cancelled                                                                 bool
	lastActiveAt                                                                               time.Time
	sessionID                                                                                  string
	activeCancel                                                                               context.CancelFunc
	activeTurnID, nextTurnID                                                                   uint64
	activeDispatchSeq, latestDispatchSeq, cancelledSeq                                         int64
	scratchOnce                                                                                sync.Once
}

func (t *remoteAgentTask) cleanupScratch() {
	t.scratchOnce.Do(func() {
		if t.scratchDir != "" {
			_ = os.RemoveAll(t.scratchDir)
		}
	})
}
func normalizeCeilingMode(mode string) string {
	trimmed := strings.ToLower(strings.TrimSpace(mode))
	if trimmed == "" {
		return ""
	}
	norm, err := config.NormalizePermissionMode(trimmed)
	if err != nil {
		return config.PermissionModePlan
	}
	return norm
}
func slugifyWorkspaceID(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-'; ok {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	return cmp.Or(s, "workspace")
}
func canonicalNodePath(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return clean
	}
	if resolved, err := resolvePathFollowingSymlinks(clean); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return clean
}
func NormalizeWorkspaces(in []NodeWorkspace, homeDir string) []NodeWorkspace {
	if len(in) == 0 {
		return nil
	}
	out, usedIDs, seenCanon := make([]NodeWorkspace, 0, len(in)), make(map[string]int, len(in)), make(map[string]int, len(in))
	for _, ws := range in {
		p := expandHome(ws.Path, homeDir)
		if p == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		p = filepath.Clean(p)
		canon := canonicalNodePath(p)
		if idx, dup := seenCanon[canon]; dup {
			dst := &out[idx]
			if dst.ProjectID == "" && strings.TrimSpace(ws.ProjectID) != "" {
				dst.ProjectID = strings.TrimSpace(ws.ProjectID)
			}
			if dst.SyncEnabled == nil && ws.SyncEnabled != nil {
				dst.SyncEnabled = cloneBoolPtr(ws.SyncEnabled)
			}
			if dst.AutoFastForward == "" && strings.TrimSpace(ws.AutoFastForward) != "" {
				dst.AutoFastForward = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
			}
			if dst.ShadowWIP == nil && ws.ShadowWIP != nil {
				dst.ShadowWIP = cloneBoolPtr(ws.ShadowWIP)
			}
			if dst.DefaultBranch == "" && strings.TrimSpace(ws.DefaultBranch) != "" {
				dst.DefaultBranch = strings.TrimSpace(ws.DefaultBranch)
			}
			if dst.RootCommit == "" && strings.TrimSpace(ws.RootCommit) != "" {
				dst.RootCommit = strings.TrimSpace(ws.RootCommit)
			}
			if dst.CanonicalOrigin == "" && strings.TrimSpace(ws.CanonicalOrigin) != "" {
				dst.CanonicalOrigin = strings.TrimSpace(ws.CanonicalOrigin)
			}
			if dst.UpstreamURL == "" && strings.TrimSpace(ws.UpstreamURL) != "" {
				dst.UpstreamURL = strings.TrimSpace(ws.UpstreamURL)
			}
			zzSet(!dst.IsGit && ws.IsGit, &dst.IsGit, true)
			continue
		}
		name := strings.TrimSpace(ws.Name)
		zzSet(name == "", &name, filepath.Base(p))
		baseID := strings.TrimSpace(ws.ID)
		if baseID == "" {
			baseID = slugifyWorkspaceID(name)
		}
		id := baseID
		if n, exists := usedIDs[id]; exists {
			for {
				n++
				if cand := fmt.Sprintf("%s-%d", baseID, n); usedIDs[cand] == 0 {
					id, usedIDs[baseID] = cand, n
					break
				}
			}
		}
		usedIDs[id] = 1
		isGit := ws.IsGit
		if !isGit {
			if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
				isGit = true
			}
		}
		seenCanon[canon] = len(out)
		out = append(out, NodeWorkspace{ID: id, Name: name, Path: p, IsGit: isGit, DefaultBranch: strings.TrimSpace(ws.DefaultBranch), ProjectID: strings.TrimSpace(ws.ProjectID), SyncEnabled: cloneBoolPtr(ws.SyncEnabled), AutoFastForward: strings.ToLower(strings.TrimSpace(ws.AutoFastForward)), ShadowWIP: cloneBoolPtr(ws.ShadowWIP), RootCommit: strings.TrimSpace(ws.RootCommit), CanonicalOrigin: strings.TrimSpace(ws.CanonicalOrigin), UpstreamURL: strings.TrimSpace(ws.UpstreamURL)})
	}
	return out
}
func (a *Agent) snapshotMaxPermissionMode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.maxPermissionMode
}
func (a *Agent) snapshotWorkspaces() []NodeWorkspace {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneNodeWorkspaces(a.workspaces)
}
func (a *Agent) ensureHarnessRegistry() (*harness.Registry, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.harnessRegistry == nil {
		a.harnessRegistry = harness.NewDefaultRegistry(&config.HubConfig{})
		a.ownsRegistry = true
	}
	return a.harnessRegistry, a.ownsRegistry
}
func (a *Agent) probeLocalHarnesses(ctx context.Context) []NodeHarnessInfo {
	if !a.hasPerm(PermAgent) {
		return nil
	}
	reg, owns := a.ensureHarnessRegistry()
	var list []NodeHarnessInfo
	if a.probeHarnesses != nil {
		list = a.probeHarnesses(ctx, reg)
	} else {
		all := reg.All()
		list = make([]NodeHarnessInfo, 0, len(all))
		for _, h := range all {
			if bd, ok := h.(harness.BinaryDetector); ok && bd.IsCustom() {
				if installed, _ := bd.DetectBinary(); !installed {
					continue
				}
				list = append(list, NodeHarnessInfo{Kind: h.Kind(), Label: h.Label(), Installed: true, AuthStatus: "ready", PermissionCapabilities: harness.CapabilitiesOf(h)})
				continue
			}
			if !owns {
				list = append(list, NodeHarnessInfo{Kind: h.Kind(), Label: h.Label(), Installed: true, AuthStatus: "ready", PermissionCapabilities: harness.CapabilitiesOf(h)})
				continue
			}
			if installed, _ := harness.DetectHarnessCached(h.Kind()); !installed {
				continue
			}
			authStatus, authDetail := harness.DetectHarnessAuthCached(ctx, h.Kind())
			list = append(list, NodeHarnessInfo{Kind: h.Kind(), Label: h.Label(), Installed: true, AuthStatus: authStatus, AuthDetail: authDetail, PermissionCapabilities: harness.CapabilitiesOf(h)})
		}
	}
	a.mu.Lock()
	a.harnesses = append([]NodeHarnessInfo(nil), list...)
	a.mu.Unlock()
	return list
}
func (a *Agent) activeTaskIDs() []string {
	a.tasksMu.Lock()
	defer a.tasksMu.Unlock()
	var ids []string
	for tid, t := range a.tasks {
		t.mu.Lock()
		running := t.running
		t.mu.Unlock()
		if running {
			ids = append(ids, tid)
		}
	}
	sort.Strings(ids)
	return ids
}
func (a *Agent) buildHelloPayload(ctx context.Context) WSHelloPayload {
	name, perms, _ := a.snapshot()
	prioTier, prioWeight := a.snapshotPriority()
	var harnesses []NodeHarnessInfo
	harnessesProbed := false
	if a.hasPerm(PermAgent) {
		harnesses = a.probeLocalHarnesses(ctx)
		harnessesProbed = true
	}
	workspaces, activeIDs := a.snapshotWorkspaces(), a.activeTaskIDs()
	a.mu.Lock()
	updSt, meshPeerID, meshListenAddrs := a.updateState, a.meshPeerID, append([]string(nil), a.meshListenAddrs...)
	a.mu.Unlock()
	target, ver := a.nodeInstallTarget(), cmp.Or(strings.TrimSpace(a.versionOverride), protocol.AppVersion)
	embedModels, embedWarm := a.snapshotEmbedding()
	return WSHelloPayload{ID: a.nodeID, Name: name, OS: runtime.GOOS, Arch: runtime.GOARCH, Hostname: a.hostname, HomeDir: a.homeDir, PriorityTier: prioTier, PriorityWeight: prioWeight, ActiveTaskCount: len(activeIDs), OnBattery: a.isOnBattery(), Permissions: perms, ProtocolVersion: protocol.CurrentProtocol, Capabilities: a.capabilities(), Version: ver, InstallKind: target.Kind, SelfUpdateSupported: target.Supported, UpdateState: updSt, Harnesses: harnesses, HarnessesProbed: harnessesProbed, Workspaces: workspaces, RestrictWorkspaces: a.RestrictWorkspaces(), MaxPermissionMode: a.snapshotMaxPermissionMode(), ActiveTaskIDs: activeIDs, MeshPeerID: meshPeerID, MeshListenAddrs: meshListenAddrs, EmbeddingModels: embedModels, EmbeddingWarm: embedWarm, VirtualScreens: a.activeVirtualScreens()}
}
func (a *Agent) buildHeartbeatPayload(ctx context.Context, ts int64) WSPingPayload {
	prioTier, prioWeight := a.snapshotPriority()
	activeCnt, onBatt := len(a.activeTaskIDs()), a.isOnBattery()
	embedModels, embedWarm := a.snapshotEmbedding()
	restrictWS := a.RestrictWorkspaces()
	p := WSPingPayload{Timestamp: ts, PriorityTier: prioTier, PriorityWeight: prioWeight, ActiveTaskCount: &activeCnt, OnBattery: &onBatt, EmbeddingModels: embedModels, EmbeddingWarm: &embedWarm, RestrictWorkspaces: &restrictWS}
	if a.hasPerm(PermAgent) {
		probed := true
		p.Harnesses = a.probeLocalHarnesses(ctx)
		p.HarnessesProbed = &probed
	}
	return p
}
func (a *Agent) taskBaseContext() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.taskBaseCtx == nil {
		return context.Background()
	}
	return a.taskBaseCtx
}
func extractTopLevelJSONStringField(data []byte, field string) (val []byte, found bool, ok bool) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return nil, false, false
	}
	i = skipWSJSONSpace(data, i+1)
	if i < len(data) && data[i] == '}' {
		return nil, false, true
	}
	for {
		if i >= len(data) || data[i] != '"' {
			return nil, false, false
		}
		keyStart := i + 1
		i = keyStart
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				return nil, false, false
			}
			i++
		}
		if i >= len(data) {
			return nil, false, false
		}
		key := data[keyStart:i]
		i = skipWSJSONSpace(data, i+1)
		if i >= len(data) || data[i] != ':' {
			return nil, false, false
		}
		i = skipWSJSONSpace(data, i+1)
		if i >= len(data) {
			return nil, false, false
		}
		if string(key) == field {
			if data[i] != '"' {
				return nil, true, false
			}
			valStart := i + 1
			j := valStart
			for j < len(data) && data[j] != '"' {
				if data[j] == '\\' || data[j] < 0x20 {
					return nil, true, false
				}
				j++
			}
			if j >= len(data) {
				return nil, false, false
			}
			return data[valStart:j], true, true
		}
		end, scanned := scanWSJSONValue(data, i)
		if !scanned {
			return nil, false, false
		}
		i = skipWSJSONSpace(data, end)
		if i >= len(data) {
			return nil, false, false
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' {
			return nil, false, true
		}
		return nil, false, false
	}
}

func isCriticalOutboundFrame(f WSFrame) bool {
	switch f.Type {
	case FrameAgentApprovalReq, FrameAgentQuestionReq:
		return true
	case FrameAgentEvent:
		if val, found, ok := extractTopLevelJSONStringField(f.Payload, "type"); ok {
			if !found {
				return false
			}
			return string(val) == AgentEventDone || string(val) == AgentEventError
		}
		var meta struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(f.Payload, &meta) == nil {
			return meta.Type == AgentEventDone || meta.Type == AgentEventError
		}
		return false
	default:
		return false
	}
}
func (a *Agent) enqueueOutbound(f WSFrame) {
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	a.enqueueOutboundLocked(f)
}
func (a *Agent) enqueueOutboundLocked(f WSFrame) {
	if len(a.outboundQueue) < maxOutboundQueueSize {
		a.outboundQueue = append(a.outboundQueue, f)
		return
	}
	for idx, existing := range a.outboundQueue {
		if !isCriticalOutboundFrame(existing) {
			copy(a.outboundQueue[idx:], a.outboundQueue[idx+1:])
			a.outboundQueue[len(a.outboundQueue)-1] = f
			return
		}
	}
	if !isCriticalOutboundFrame(f) {
		return
	}
	copy(a.outboundQueue, a.outboundQueue[1:])
	a.outboundQueue[len(a.outboundQueue)-1] = f
}
func (a *Agent) requeueOutboundFront(frames []WSFrame) {
	if len(frames) == 0 {
		return
	}
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	combined := make([]WSFrame, 0, len(frames)+len(a.outboundQueue))
	combined = append(combined, frames...)
	combined = append(combined, a.outboundQueue...)
	for len(combined) > maxOutboundQueueSize {
		evictIdx := -1
		for i, f := range combined {
			if !isCriticalOutboundFrame(f) {
				evictIdx = i
				break
			}
		}
		evictIdx = max(evictIdx, 0)
		combined = append(combined[:evictIdx], combined[evictIdx+1:]...)
	}
	a.outboundQueue = combined
}
func (a *Agent) flushOutboundAndActivate(ctx context.Context, wsc *wsConn, writeFn func(context.Context, WSFrame) error) error {
	for {
		a.wsMu.Lock()
		if len(a.outboundQueue) == 0 {
			a.wsActive = wsc
			a.wsMu.Unlock()
			return nil
		}
		queued := append([]WSFrame(nil), a.outboundQueue...)
		a.outboundQueue = nil
		a.wsMu.Unlock()
		for i, f := range queued {
			if werr := writeFn(ctx, f); werr != nil {
				a.requeueOutboundFront(queued[i:])
				return werr
			}
		}
	}
}
func (a *Agent) sendAgentWSFrame(frameType string, payload any, queueIfOffline bool) {
	frame, err := encodeWSFrame(frameType, payload)
	if err != nil {
		return
	}
	a.wsMu.Lock()
	wsc := a.wsActive
	if wsc == nil {
		if queueIfOffline {
			a.enqueueOutboundLocked(frame)
		}
		a.wsMu.Unlock()
		return
	}
	a.wsMu.Unlock()
	if err := wsc.writeRawFrame(context.Background(), frame); err != nil && queueIfOffline {
		// Re-check under wsMu: if a newer WS connection already activated and
		// flushed outboundQueue while the old write failed, send on the new
		// connection instead of stranding the frame in outboundQueue.
		a.wsMu.Lock()
		next := a.wsActive
		if next == nil || next == wsc {
			a.enqueueOutboundLocked(frame)
			a.wsMu.Unlock()
			return
		}
		a.wsMu.Unlock()
		if err2 := next.writeRawFrame(context.Background(), frame); err2 != nil {
			a.enqueueOutbound(frame)
		}
	}
}
func (a *Agent) sendAgentError(taskID string, dispatchSeq int64, msg string) {
	a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: taskID, DispatchSeq: dispatchSeq, Type: AgentEventError, Error: msg}, true)
}
func (a *Agent) sendAgentErrorWithErr(taskID string, dispatchSeq int64, err error) {
	if err == nil {
		return
	}
	evt := AgentEvent{TaskID: taskID, DispatchSeq: dispatchSeq, Type: AgentEventError, Error: err.Error()}
	if werr, ok := protocol.AsWorkspaceNotAuthorized(err); ok {
		evt.ErrorCode = protocol.ErrCodeWorkspaceNotAuthorized
		evt.ErrorPath = werr.Path
	}
	a.sendAgentWSFrame(FrameAgentEvent, evt, true)
}
func (a *Agent) sendAgentNotice(taskID string, dispatchSeq int64, code, message string, details map[string]any) {
	a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: taskID, DispatchSeq: dispatchSeq, Type: AgentEventNotice, Code: code, Text: message, Details: details}, false)
}
func (a *Agent) runtimeBootstrapManager() *runtimeenv.BootstrapManager {
	a.bootstrapOnce.Do(func() {
		sd, _ := a.worktreeStateDir()
		a.bootstrapMgr = runtimeenv.NewBootstrapManager(sd)
	})
	return a.bootstrapMgr
}
func managedDirEntrySegment(stateDir, wtPath string) (string, bool) {
	clean := worktree.EvalCleanPath(wtPath)
	if clean == "" {
		return "", false
	}
	for _, sub := range []string{"worktrees", "task-dirs"} {
		root := worktree.EvalCleanPath(filepath.Join(stateDir, sub))
		if root == "" || clean == root || !worktree.IsPathWithinDir(root, clean) {
			continue
		}
		rel, err := filepath.Rel(root, clean)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		seg, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if seg != "" {
			return seg, true
		}
	}
	return "", false
}
func (a *Agent) validateIsolatedWorktreeDir(taskID, isolation, wtPath string) error {
	iso := strings.ToLower(strings.TrimSpace(isolation))
	isIsolated := iso == worktree.IsolationWorktree || iso == worktree.IsolationTempDir
	wtPath = strings.TrimSpace(wtPath)
	if !isIsolated && wtPath == "" {
		return nil
	}
	if wtPath == "" {
		return errors.New("isolated task workspace was removed or missing")
	}
	stateDir, serr := a.worktreeStateDir()
	if serr != nil {
		return serr
	}
	if err := a.validateManagedDirPath(stateDir, wtPath); err != nil {
		return err
	}
	seg, ok := managedDirEntrySegment(stateDir, wtPath)
	if !ok {
		return fmt.Errorf("path %q is outside node managed worktree directory", wtPath)
	}
	if expected := worktree.SanitizeSegment(strings.TrimSpace(taskID)); expected != "" && seg != expected {
		return fmt.Errorf("worktree path %q does not belong to task %q", wtPath, taskID)
	}
	info, statErr := os.Stat(wtPath)
	if statErr != nil || !info.IsDir() {
		return fmt.Errorf("isolated worktree directory %q is missing", wtPath)
	}
	if iso == worktree.IsolationWorktree {
		if _, gErr := os.Stat(filepath.Join(wtPath, ".git")); gErr != nil {
			return fmt.Errorf("isolated worktree directory %q is not a valid git worktree", wtPath)
		}
	}
	return nil
}
func sanitizeTaskSegment(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), ".")
	return cmp.Or(s, "task")
}
func evalExistingSymlinks(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := abs
	var suffix []string
	for {
		if resolved, rerr := filepath.EvalSymlinks(cur); rerr == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs), nil
		}
		suffix, cur = append(suffix, filepath.Base(cur)), parent
	}
}
func isWithinRoot(root, candidate string) bool {
	realRoot, err1 := evalExistingSymlinks(root)
	realCand, err2 := evalExistingSymlinks(candidate)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(realRoot, realCand)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func hasDotDotSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(filepath.ToSlash(p), func(r rune) bool { return r == '/' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}
func isAllowedAgentExtraEnvKey(k string) bool {
	switch k {
	case "PEBBLE_URL", "PEBBLE_BOT_ID", "PEBBLE_HOP", "PEBBLE_TASK_ID", "PEBBLE_TASK_KIND", "PEBBLE_REPLY_TO_BOT_ID", "PEBBLE_DEVICE_ID", "PEBBLE_API_TOKEN", "PEBBLE_MCP_ROLE", "PEBBLE_MCP_TOOLSET", "PEBBLE_RIPPLE_ID", "PEBBLE_RIPPLE_ALIAS", "PEBBLE_RIPPLE_ROLE", "PEBBLE_PROJECT_ID", "PEBBLE_PLACEMENT_MODE", "PEBBLE_BRAIN_PEER_ID", "PEBBLE_HANDS_PEER_ID", "PEBBLE_TARGET_DEVICE_ID", "PEBBLE_TARGET_WORKSPACE_ID", "PEBBLE_TARGET_WORKDIR", "PEBBLE_BROWSER_AUTO_CONNECT", "CLAUDE_CODE_DISABLE_AUTO_MEMORY":
		return true
	}
	return zzPick(strings.HasPrefix(k, "AGENT_BROWSER_") && k != "AGENT_BROWSER_EXECUTABLE_PATH" && k != "AGENT_BROWSER_PROFILE", true, false)
}
func isLoopbackURL(raw string) bool {
	if raw = strings.TrimSpace(raw); raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}
func resolveMCPHubURL(reqMCPHubURL, reqTunnelProxy, agentBaseURL string) string {
	mcpURL, tunnelURL, baseURL := strings.TrimRight(strings.TrimSpace(reqMCPHubURL), "/"), strings.TrimRight(strings.TrimSpace(reqTunnelProxy), "/"), strings.TrimRight(strings.TrimSpace(agentBaseURL), "/")
	if remoteNode := baseURL != "" && !isLoopbackURL(baseURL); mcpURL != "" && !(remoteNode && isLoopbackURL(mcpURL)) {
		return mcpURL
	}
	if tunnelURL != "" {
		return tunnelURL
	}
	return zzPick(baseURL != "", baseURL, mcpURL)
}
func filterAgentExtraEnv(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if k == "" || v == "" {
			continue
		}
		if isAllowedAgentExtraEnvKey(k) {
			out[k] = v
		}
	}
	return out
}
func nodeScratchParentDir(sub string) (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		base = os.TempDir()
	}
	root := filepath.Join(base, "pebble-node")
	if info, lerr := os.Lstat(root); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("invalid node scratch root %q", root)
		}
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(root, 0o700)
	dir := filepath.Join(root, sub)
	if info, lerr := os.Lstat(dir); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("invalid node scratch dir %q", dir)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	return dir, nil
}
func (a *Agent) shouldEnforceWorkspaceWhitelist(requestedPermMode string) (effectiveMode string, enforce bool) {
	effectiveMode = IntersectPermissionMode(requestedPermMode, a.snapshotMaxPermissionMode())
	return effectiveMode, a.RestrictWorkspaces() || effectiveMode == config.PermissionModeAsk
}
func (a *Agent) resolveTaskWorkdir(workspaceID, workdir, taskID string) (dir string, scratchDir string, err error) {
	return a.resolveTaskWorkdirWithMode(workspaceID, workdir, taskID, "")
}
func (a *Agent) resolveTaskWorkdirWithMode(workspaceID, workdir, taskID, permMode string) (dir string, scratchDir string, err error) {
	workspaces, wsID, rawDir := a.snapshotWorkspaces(), strings.TrimSpace(workspaceID), strings.TrimSpace(workdir)
	if wsID != "" {
		var matched *NodeWorkspace
		for i := range workspaces {
			if workspaces[i].ID == wsID {
				matched = &workspaces[i]
				break
			}
		}
		if matched == nil {
			errPath := rawDir
			if errPath == "" {
				errPath = wsID
			}
			return "", "", &protocol.WorkspaceNotAuthorizedError{
				Path:    errPath,
				Reason:  "workspace_id_not_authorized",
				Message: fmt.Sprintf("workspace %q is not authorized on this node", wsID),
			}
		}
		if rawDir == "" {
			return matched.Path, "", nil
		}
		if protocol.HasDotDotSegment(rawDir) {
			return "", "", fmt.Errorf("workdir %q contains invalid path traversal segment and escapes authorized workspace %q", workdir, wsID)
		}
		cand := expandHome(rawDir, a.homeDir)
		if !filepath.IsAbs(cand) {
			cand = filepath.Join(matched.Path, cand)
		}
		cand = filepath.Clean(cand)
		if !pathWithinAuthorizedRoot(matched.Path, cand) {
			return "", "", fmt.Errorf("workdir %q escapes authorized workspace %q", workdir, wsID)
		}
		return cand, "", nil
	}
	if rawDir != "" {
		if protocol.HasDotDotSegment(rawDir) {
			return "", "", fmt.Errorf("workdir %q contains invalid path traversal segment and escapes authorized workspace %q", workdir, wsID)
		}
		cand := expandHome(rawDir, a.homeDir)
		if !filepath.IsAbs(cand) {
			return "", "", fmt.Errorf("workdir %q must be an absolute path when workspaceId is omitted", workdir)
		}
		cand = filepath.Clean(cand)
		if protocol.IsFilesystemRoot(cand) {
			return "", "", fmt.Errorf("workdir %q cannot be a filesystem root", workdir)
		}
		realCand, rerr := protocol.ResolvePathFollowingSymlinks(cand)
		if rerr != nil {
			return "", "", fmt.Errorf("workdir %q cannot be resolved: %w", workdir, rerr)
		}
		if protocol.IsFilesystemRoot(realCand) {
			return "", "", fmt.Errorf("workdir %q resolves to a filesystem root", workdir)
		}
		symlinkEscape := false
		for _, ws := range workspaces {
			wsPath := strings.TrimSpace(ws.Path)
			if wsPath == "" {
				continue
			}
			wsReal, werr := protocol.ResolvePathFollowingSymlinks(wsPath)
			if werr != nil {
				continue
			}
			if protocol.IsSubpath(wsReal, realCand) {
				return cand, "", nil
			}
			if protocol.IsLexicallyWithin(wsPath, cand) || protocol.IsLexicallyWithin(wsReal, cand) {
				symlinkEscape = true
			}
		}
		if scratchRoot := nodeScratchRootDir(); scratchRoot != "" {
			if scratchReal, serr := protocol.ResolvePathFollowingSymlinks(scratchRoot); serr == nil {
				if protocol.IsSubpath(scratchReal, realCand) {
					return cand, "", nil
				}
				if protocol.IsLexicallyWithin(scratchRoot, cand) || protocol.IsLexicallyWithin(scratchReal, cand) {
					symlinkEscape = true
				}
			}
		}
		_, enforceWhitelist := a.shouldEnforceWorkspaceWhitelist(permMode)
		if !enforceWhitelist {
			return cand, "", nil
		}
		if symlinkEscape {
			return "", "", fmt.Errorf("workdir %q resolves outside authorized workspaces via symlink", workdir)
		}
		if _, ok, grantEscape := a.matchTempWorkspaceGrant(realCand, cand, taskID); ok {
			return cand, "", nil
		} else if grantEscape {
			return "", "", fmt.Errorf("workdir %q resolves outside authorized workspaces via symlink", workdir)
		}
		if len(workspaces) == 0 {
			return "", "", &protocol.WorkspaceNotAuthorizedError{
				Path:    cand,
				Reason:  "no_authorized_workspaces",
				Message: fmt.Sprintf("workdir %q is rejected: no authorized workspaces configured", workdir),
			}
		}
		return "", "", &protocol.WorkspaceNotAuthorizedError{
			Path:    cand,
			Reason:  "outside_authorized_workspaces",
			Message: fmt.Sprintf("workdir %q is outside authorized workspaces", workdir),
		}
	}
	parent, err := nodeScratchParentDir("tasks")
	if err != nil {
		return "", "", err
	}
	scratch, err := os.MkdirTemp(parent, sanitizeTaskSegment(taskID)+"-*")
	if err != nil {
		return "", "", err
	}
	_ = os.Chmod(scratch, 0o700)
	return scratch, scratch, nil
}
func materializeContextFiles(taskID string, files []AgentContextFile) (string, []string, error) {
	if len(files) == 0 {
		return "", nil, nil
	}
	parent, err := nodeScratchParentDir("context")
	if err != nil {
		return "", nil, err
	}
	baseDir, err := os.MkdirTemp(parent, sanitizeTaskSegment(taskID)+"-*")
	if err != nil {
		return "", nil, err
	}
	_ = os.Chmod(baseDir, 0o700)
	written := make([]string, 0, len(files))
	for _, cf := range files {
		rel := strings.TrimSpace(cf.Path)
		if rel == "" {
			continue
		}
		if filepath.IsAbs(rel) || hasDotDotSegment(rel) {
			_ = os.RemoveAll(baseDir)
			return "", nil, fmt.Errorf("invalid context file path %q", cf.Path)
		}
		target := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(rel)))
		if !isWithinRoot(baseDir, target) {
			_ = os.RemoveAll(baseDir)
			return "", nil, fmt.Errorf("context file path %q escapes context directory", cf.Path)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			_ = os.RemoveAll(baseDir)
			return "", nil, err
		}
		if err := os.WriteFile(target, []byte(cf.Content), 0o600); err != nil {
			_ = os.RemoveAll(baseDir)
			return "", nil, err
		}
		written = append(written, target)
	}
	return baseDir, written, nil
}
func buildRemotePrompt(prompt, contextSummary string, contextPaths []string) string {
	var parts []string
	if sum := strings.TrimSpace(contextSummary); sum != "" {
		parts = append(parts, "[Context Summary]\n"+sum)
	}
	if len(contextPaths) > 0 {
		parts = append(parts, "[Context Files]\n"+strings.Join(contextPaths, "\n"))
	}
	if p := strings.TrimSpace(prompt); p != "" {
		parts = append(parts, p)
	}
	return strings.Join(parts, "\n\n")
}
func resolveNodePebbleBinary() string {
	if exe, err := os.Executable(); err == nil && exe != "" && !strings.Contains(exe, "go-build") && !strings.HasSuffix(exe, ".test") {
		return exe
	}
	if p, err := exec.LookPath("pebble"); err == nil && p != "" {
		return p
	}
	return "pebble"
}
func (a *Agent) pruneIdleTasks(now time.Time) {
	type idleEntry struct {
		id         string
		task       *remoteAgentTask
		lastActive time.Time
	}
	var toClean []*remoteAgentTask
	var remainingIdle []idleEntry
	a.tasksMu.Lock()
	for tid, t := range a.tasks {
		t.mu.Lock()
		busy, lastActive := t.running || t.inTurn, t.lastActiveAt
		t.mu.Unlock()
		if busy {
			continue
		}
		if !lastActive.IsZero() && now.Sub(lastActive) >= remoteTaskIdleTTL {
			delete(a.tasks, tid)
			toClean = append(toClean, t)
			continue
		}
		remainingIdle = append(remainingIdle, idleEntry{id: tid, task: t, lastActive: lastActive})
	}
	if len(a.tasks) > maxRetainedRemoteTasks && len(remainingIdle) > 0 {
		sort.Slice(remainingIdle, func(i, j int) bool {
			return remainingIdle[i].lastActive.Before(remainingIdle[j].lastActive)
		})
		for _, ent := range remainingIdle {
			if len(a.tasks) <= maxRetainedRemoteTasks {
				break
			}
			if a.tasks[ent.id] == ent.task {
				delete(a.tasks, ent.id)
				toClean = append(toClean, ent.task)
			}
		}
	}
	a.tasksMu.Unlock()
	for _, t := range toClean {
		t.cleanupScratch()
	}
}
func (a *Agent) handleAgentStart(req AgentStartRequest) {
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return
	}
	if !a.hasPerm(PermAgent) {
		a.sendAgentError(taskID, req.DispatchSeq, fmt.Sprintf("%q permission is not enabled on this host", PermLabel(PermAgent)))
		return
	}
	ceiling := a.snapshotMaxPermissionMode()
	reqNorm := IntersectPermissionMode(req.PermissionMode, "")
	effectiveMode := IntersectPermissionMode(req.PermissionMode, ceiling)
	if effectiveMode != reqNorm {
		devName, _, _ := a.snapshot()
		a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{
			TaskID:      taskID,
			DispatchSeq: req.DispatchSeq,
			Type:        AgentEventPermissionClamped,
			PermissionClamp: &execplane.PermissionClampInfo{
				RequestedMode: reqNorm,
				EffectiveMode: effectiveMode,
				CeilingMode:   cmp.Or(ceiling, effectiveMode),
				DeviceID:      a.nodeID,
				DeviceName:    devName,
				Reason:        execplane.PermissionClampReasonDeviceCeiling,
			},
		}, true)
	}
	var baseWorkdir, scratchDir string
	var err error
	isolation, wtPath := strings.ToLower(strings.TrimSpace(req.Isolation)), strings.TrimSpace(req.WorktreePath)
	if isolation == worktree.IsolationWorktree || isolation == worktree.IsolationTempDir {
		if err := a.validateIsolatedWorktreeDir(taskID, isolation, wtPath); err != nil {
			a.sendAgentError(taskID, req.DispatchSeq, err.Error())
			return
		}
	}
	if wtPath != "" && strings.TrimSpace(req.WorkspaceID) == "" && strings.TrimSpace(req.Workdir) == "" {
		baseWorkdir = ""
	} else {
		if baseWorkdir, scratchDir, err = a.resolveTaskWorkdirWithMode(req.WorkspaceID, req.Workdir, taskID, effectiveMode); err != nil {
			a.sendAgentErrorWithErr(taskID, req.DispatchSeq, err)
			return
		}
	}
	cleanupEarlyScratch := func() {
		if scratchDir != "" {
			_ = os.RemoveAll(scratchDir)
		}
	}
	execDir := baseWorkdir
	if wtPath != "" {
		if err := a.validateIsolatedWorktreeDir(taskID, isolation, wtPath); err != nil {
			cleanupEarlyScratch()
			a.sendAgentError(taskID, req.DispatchSeq, err.Error())
			return
		}
		execDir = worktree.EffectiveExecDir(wtPath, isolation, baseWorkdir, wtPath)
	}
	workdir := execDir
	reg, _ := a.ensureHarnessRegistry()
	runner, err := reg.Get(strings.TrimSpace(req.Harness))
	if err != nil {
		cleanupEarlyScratch()
		a.sendAgentError(taskID, req.DispatchSeq, err.Error())
		return
	}
	contextDir, contextPaths, err := materializeContextFiles(taskID, req.ContextFiles)
	if err != nil {
		cleanupEarlyScratch()
		a.sendAgentError(taskID, req.DispatchSeq, err.Error())
		return
	}
	if contextDir != "" {
		defer func() { _ = os.RemoveAll(contextDir) }()
	}
	mcpHubURL := resolveMCPHubURL(req.MCPHubURL, req.TunnelProxy, a.baseURL)
	bot := config.BotConfig{ID: strings.TrimSpace(req.BotID), Name: strings.TrimSpace(req.BotName), Workspace: workdir, Harness: runner.Kind(), Model: strings.TrimSpace(req.Model), Agent: strings.TrimSpace(req.Agent), PermissionMode: effectiveMode, WorkspaceSandbox: req.WorkspaceSandbox, TimeoutSec: req.TimeoutSec}
	bot.ID = cmp.Or(bot.ID, "remote-task")
	bot.Name = cmp.Or(bot.Name, bot.ID)
	filteredExtraEnv := filterAgentExtraEnv(req.ExtraEnv)
	isComputerUse, sysPromptAppend := strings.EqualFold(strings.TrimSpace(filteredExtraEnv["PEBBLE_MCP_ROLE"]), "computer_use"), strings.TrimSpace(req.SystemPromptAppend)
	if !isComputerUse && scratchDir == "" && isolation != worktree.IsolationTempDir && strings.TrimSpace(workdir) != "" {
		pctxCtx, pctxCancel := context.WithTimeout(a.taskBaseContext(), 3*time.Second)
		pctx, pErr := project.CollectProjectContext(pctxCtx, workdir, project.ContextOptions{})
		pctxCancel()
		if pErr == nil && pctx != nil {
			if supp := strings.TrimSpace(pctx.FormatSupplementalForHarness(runner.Kind())); supp != "" {
				if sysPromptAppend != "" {
					sysPromptAppend += "\n\n" + supp
				} else {
					sysPromptAppend = supp
				}
			}
		}
	}
	task := &remoteAgentTask{taskID: taskID, bot: bot, harnessKind: runner.Kind(), workdir: workdir, baseWorkdir: baseWorkdir, isolation: isolation, worktreePath: wtPath, baseRef: strings.TrimSpace(req.BaseRef), scratchDir: scratchDir, mcpHubURL: mcpHubURL, extraEnv: filteredExtraEnv, permissionMode: effectiveMode, systemPromptAppend: sysPromptAppend, setupCommand: strings.TrimSpace(req.SetupCommand), lastActiveAt: time.Now(), sessionID: strings.TrimSpace(req.SessionID), latestDispatchSeq: req.DispatchSeq}
	a.pruneIdleTasks(time.Now())
	var replaced *remoteAgentTask
	var prevCancel context.CancelFunc
	a.tasksMu.Lock()
	if prev := a.tasks[taskID]; prev != nil && prev != task {
		prev.mu.Lock()
		if req.DispatchSeq > 0 && prev.latestDispatchSeq > req.DispatchSeq {
			prev.mu.Unlock()
			a.tasksMu.Unlock()
			cleanupEarlyScratch()
			return
		}
		prevCancel = prev.activeCancel
		zzSet(req.DispatchSeq > prev.latestDispatchSeq, &prev.latestDispatchSeq, req.DispatchSeq)
		zzSet(!prev.running && !prev.inTurn, &replaced, prev)
		prev.mu.Unlock()
	}
	a.tasks[taskID] = task
	a.tasksMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	if replaced != nil {
		replaced.cleanupScratch()
	}
	prompt := buildRemotePrompt(req.Prompt, req.ContextSummary, contextPaths)
	a.executeAgentTurn(task, runner, prompt, effectiveMode, req.TimeoutSec, nil, req.UserEnv, req.SensitiveEnvKeys, req.DispatchSeq)
}
func (a *Agent) handleAgentSend(req AgentSendRequest) {
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return
	}
	if !a.hasPerm(PermAgent) {
		a.sendAgentError(taskID, req.DispatchSeq, fmt.Sprintf("%q permission is not enabled on this host", PermLabel(PermAgent)))
		return
	}
	a.tasksMu.Lock()
	task := a.tasks[taskID]
	a.tasksMu.Unlock()
	if task == nil {
		a.sendAgentError(taskID, req.DispatchSeq, fmt.Sprintf("unknown remote task %q", taskID))
		return
	}
	if task.isolation == worktree.IsolationWorktree || task.isolation == worktree.IsolationTempDir || strings.TrimSpace(task.worktreePath) != "" {
		if err := a.validateIsolatedWorktreeDir(task.taskID, task.isolation, task.worktreePath); err != nil {
			a.tasksMu.Lock()
			if a.tasks[taskID] == task {
				delete(a.tasks, taskID)
			}
			a.tasksMu.Unlock()
			task.cleanupScratch()
			a.sendAgentError(taskID, req.DispatchSeq, err.Error())
			return
		}
	}
	reg, _ := a.ensureHarnessRegistry()
	runner, err := reg.Get(task.harnessKind)
	if err != nil {
		a.sendAgentError(taskID, req.DispatchSeq, err.Error())
		return
	}
	if req.DispatchSeq > 0 {
		task.mu.Lock()
		if req.DispatchSeq < task.latestDispatchSeq {
			task.mu.Unlock()
			return
		}
		var prevCancel context.CancelFunc
		if req.DispatchSeq > task.latestDispatchSeq {
			task.latestDispatchSeq = req.DispatchSeq
			zzSet(task.running && task.activeDispatchSeq < req.DispatchSeq, &prevCancel, task.activeCancel)
		}
		task.mu.Unlock()
		if prevCancel != nil {
			prevCancel()
		}
	}
	reqMode := cmp.Or(strings.TrimSpace(req.PermissionMode), task.permissionMode)
	ceiling := a.snapshotMaxPermissionMode()
	reqNorm := IntersectPermissionMode(reqMode, "")
	effectiveMode := IntersectPermissionMode(reqMode, ceiling)
	if effectiveMode != reqNorm {
		devName, _, _ := a.snapshot()
		a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{
			TaskID:      taskID,
			DispatchSeq: req.DispatchSeq,
			Type:        AgentEventPermissionClamped,
			PermissionClamp: &execplane.PermissionClampInfo{
				RequestedMode: reqNorm,
				EffectiveMode: effectiveMode,
				CeilingMode:   cmp.Or(ceiling, effectiveMode),
				DeviceID:      a.nodeID,
				DeviceName:    devName,
				Reason:        execplane.PermissionClampReasonDeviceCeiling,
			},
		}, true)
	}
	a.executeAgentTurn(task, runner, req.Prompt, effectiveMode, req.TimeoutSec, req.ExtraEnv, req.UserEnv, req.SensitiveEnvKeys, req.DispatchSeq)
}
func (a *Agent) handleAgentCancel(req AgentCancelRequest) {
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return
	}
	a.RevokeTempWorkspaceGrantsByTask(taskID)
	a.tasksMu.Lock()
	task := a.tasks[taskID]
	a.tasksMu.Unlock()
	if task == nil {
		return
	}
	var cancel context.CancelFunc
	var removeTask, inTurn bool
	task.mu.Lock()
	if req.DispatchSeq > 0 {
		if req.DispatchSeq == task.activeDispatchSeq && task.activeCancel != nil {
			cancel = task.activeCancel
		} else if req.DispatchSeq == task.latestDispatchSeq && req.DispatchSeq > task.activeDispatchSeq {
			zzSet(req.DispatchSeq > task.cancelledSeq, &task.cancelledSeq, req.DispatchSeq)
		} else {
			task.mu.Unlock()
			return
		}
		inTurn = task.inTurn
	} else {
		task.cancelled = true
		cancel = task.activeCancel
		inTurn = task.inTurn
		removeTask = true
	}
	task.mu.Unlock()
	if removeTask && !inTurn {
		a.tasksMu.Lock()
		if a.tasks[taskID] == task {
			delete(a.tasks, taskID)
		}
		a.tasksMu.Unlock()
		task.cleanupScratch()
	}
	if cancel != nil {
		cancel()
	}
}
func (a *Agent) cancelAllTasks(_ string) {
	a.tasksMu.Lock()
	tasks := make([]*remoteAgentTask, 0, len(a.tasks))
	for _, t := range a.tasks {
		tasks = append(tasks, t)
	}
	a.tasksMu.Unlock()
	for _, t := range tasks {
		t.mu.Lock()
		t.cancelled = true
		cancel, inTurn := t.activeCancel, t.inTurn
		t.mu.Unlock()
		if !inTurn {
			a.tasksMu.Lock()
			if a.tasks[t.taskID] == t {
				delete(a.tasks, t.taskID)
			}
			a.tasksMu.Unlock()
			t.cleanupScratch()
		}
		if cancel != nil {
			cancel()
		}
	}
}
func effectiveRemoteTurnTimeoutSec(requestedSec, botTimeoutSec int, permMode string) int {
	timeoutSec := requestedSec
	zzSet(timeoutSec <= 0, &timeoutSec, botTimeoutSec)
	// Do not inject a hidden 5-minute hard kill when no explicit timeout is configured;
	// local and remote tasks share the same Hub-level stall watchdog and 30m stop-loss.
	if timeoutSec <= 0 {
		return 0
	}
	mode := strings.ToLower(strings.TrimSpace(permMode))
	zzSet(mode != "" && mode != config.PermissionModeAuto && timeoutSec < minInteractiveRemoteTimeoutSec, &timeoutSec, minInteractiveRemoteTimeoutSec)
	return timeoutSec
}
func (a *Agent) executeAgentTurn(task *remoteAgentTask, runner harness.Harness, prompt, effectiveMode string, timeoutSec int, turnExtraEnv map[string]string, turnUserEnvIn map[string]string, turnSensitiveKeys []string, dispatchSeq int64) {
	task.turnMu.Lock()
	defer task.turnMu.Unlock()
	turnUserEnv, blockedUserEnvKeys := config.FilterRemoteUserEnv(turnUserEnvIn)
	defer func() {
		clear(turnUserEnv)
		clear(turnUserEnvIn)
	}()
	var redactSecrets []string
	if len(turnSensitiveKeys) > 0 && len(turnUserEnv) > 0 {
		for _, k := range turnSensitiveKeys {
			if v := turnUserEnv[k]; v != "" {
				redactSecrets = append(redactSecrets, v)
			}
		}
	}
	a.tasksMu.Lock()
	curRegistered := a.tasks[task.taskID]
	a.tasksMu.Unlock()
	if curRegistered != task {
		return
	}
	task.mu.Lock()
	if task.cancelled {
		task.mu.Unlock()
		task.cleanupScratch()
		a.sendAgentError(task.taskID, dispatchSeq, "task cancelled")
		return
	}
	task.inTurn = true
	task.mu.Unlock()
	if len(turnExtraEnv) > 0 {
		task.extraEnv = filterAgentExtraEnv(turnExtraEnv)
	}
	timeoutSec = effectiveRemoteTurnTimeoutSec(timeoutSec, task.bot.TimeoutSec, effectiveMode)
	baseCtx := a.taskBaseContext()
	if baseCtx.Err() != nil {
		task.mu.Lock()
		task.inTurn, task.lastActiveAt = false, time.Now()
		cancelled := task.cancelled
		task.mu.Unlock()
		if cancelled {
			task.cleanupScratch()
		}
		a.sendAgentError(task.taskID, dispatchSeq, "node agent stopped")
		return
	}
	turnBase, _ := harness.WithTurnTimeoutPauseGroup(baseCtx)
	turnCtx, cancel := harness.NewTurnTimeout(turnBase, timeoutSec)
	defer cancel()
	task.mu.Lock()
	if dispatchSeq > 0 && task.latestDispatchSeq > dispatchSeq {
		task.inTurn, task.lastActiveAt = false, time.Now()
		task.mu.Unlock()
		return
	}
	if dispatchSeq > 0 && task.cancelledSeq >= dispatchSeq {
		task.inTurn, task.lastActiveAt = false, time.Now()
		task.mu.Unlock()
		a.sendAgentError(task.taskID, dispatchSeq, "task cancelled")
		return
	}
	task.nextTurnID++
	turnID := task.nextTurnID
	task.running, task.activeTurnID, task.activeDispatchSeq = true, turnID, dispatchSeq
	zzSet(dispatchSeq > task.latestDispatchSeq, &task.latestDispatchSeq, dispatchSeq)
	task.activeCancel = cancel
	sessionID := task.sessionID
	task.mu.Unlock()
	defer func() {
		task.mu.Lock()
		if task.activeTurnID == turnID {
			task.running, task.activeCancel, task.activeDispatchSeq = false, nil, 0
		}
		task.inTurn, task.lastActiveAt = false, time.Now()
		cancelled := task.cancelled
		task.mu.Unlock()
		if cancelled {
			a.tasksMu.Lock()
			if a.tasks[task.taskID] == task {
				delete(a.tasks, task.taskID)
			}
			a.tasksMu.Unlock()
			task.cleanupScratch()
		}
	}()
	isCurrentTurn := func() bool {
		a.tasksMu.Lock()
		curTask := a.tasks[task.taskID]
		a.tasksMu.Unlock()
		if curTask != task {
			return false
		}
		task.mu.Lock()
		ok := task.running && task.activeTurnID == turnID && (dispatchSeq == 0 || task.latestDispatchSeq <= dispatchSeq)
		task.mu.Unlock()
		return ok
	}
	pebbleBin := resolveNodePebbleBinary()
	var mcpCmd []string
	if task.mcpHubURL != "" {
		mcpCmd = []string{pebbleBin, "mcp", "--hub-url", task.mcpHubURL, "--bot-id", task.bot.ID}
	}
	extraEnv := make(map[string]string, len(task.extraEnv)+4)
	for k, v := range filterAgentExtraEnv(task.extraEnv) {
		extraEnv[k] = v
	}
	if task.mcpHubURL != "" {
		extraEnv["PEBBLE_URL"] = task.mcpHubURL
	}
	extraEnv["PEBBLE_BOT_ID"], extraEnv["PEBBLE_TASK_ID"] = task.bot.ID, task.taskID
	apiToken, mcpEnv := strings.TrimSpace(extraEnv["PEBBLE_API_TOKEN"]), map[string]string{"PEBBLE_BOT_ID": task.bot.ID, "PEBBLE_TASK_ID": task.taskID}
	if task.mcpHubURL != "" {
		mcpEnv["PEBBLE_URL"] = task.mcpHubURL
	}
	if apiToken != "" {
		mcpEnv["PEBBLE_API_TOKEN"] = apiToken
	}
	for _, k := range []string{"PEBBLE_MCP_ROLE", "PEBBLE_MCP_TOOLSET", "PEBBLE_TASK_KIND", "PEBBLE_REPLY_TO_BOT_ID", "PEBBLE_DEVICE_ID", "PEBBLE_RIPPLE_ID", "PEBBLE_RIPPLE_ALIAS", "PEBBLE_RIPPLE_ROLE"} {
		if v := strings.TrimSpace(extraEnv[k]); v != "" {
			mcpEnv[k] = v
		}
	}
	botCopy := task.bot
	botCopy.PermissionMode, botCopy.TimeoutSec = effectiveMode, timeoutSec
	botCopy.Env = turnUserEnv
	a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventStatus, Status: "running"}, false)
	if len(blockedUserEnvKeys) > 0 {
		a.sendAgentNotice(task.taskID, dispatchSeq, protocol.NoticeRemoteEnvKeysBlocked, fmt.Sprintf("Blocked restricted remote environment variable(s): %s", strings.Join(blockedUserEnvKeys, ", ")), map[string]any{"keys": blockedUserEnvKeys})
	}
	if setupCmd := strings.TrimSpace(task.setupCommand); setupCmd != "" {
		prioTier, _ := a.snapshotPriority()
		switch {
		case protocol.EffectivePriorityTier(prioTier) == protocol.PeerPriorityClientOnly:
			a.sendAgentNotice(task.taskID, dispatchSeq, protocol.NoticeRemoteSetupSkippedNoExecPerm, "Skipped remote setup command because this node is client_only.", nil)
		case !a.hasPerm(PermExec):
			a.sendAgentNotice(task.taskID, dispatchSeq, protocol.NoticeRemoteSetupSkippedNoExecPerm, "Skipped remote setup command because exec permission is not enabled on the target node.", nil)
		case effectiveMode == config.PermissionModePlan:
			a.sendAgentNotice(task.taskID, dispatchSeq, protocol.NoticeRemoteSetupSkippedPlanMode, "Skipped remote setup command because effective permission mode is plan.", nil)
		case task.scratchDir != "":
			a.sendAgentNotice(task.taskID, dispatchSeq, protocol.NoticeRemoteSetupSkippedScratchDir, "Skipped remote setup command because the task is running in a temporary scratch directory without an authorized workspace.", nil)
		default:
			wdSum := sha256.Sum256([]byte(task.workdir))
			stampBotID := botCopy.ID + "-" + hex.EncodeToString(wdSum[:6])
			if _, bErr := a.runtimeBootstrapManager().EnsureReady(turnCtx, runtimeenv.BootstrapRequest{
				BotID:         stampBotID,
				Workdir:       task.workdir,
				SetupCommand:  setupCmd,
				ExtraEnv:      turnUserEnv,
				RedactSecrets: redactSecrets,
			}); bErr != nil {
				redactedErr := harness.RedactString(bErr.Error(), redactSecrets)
				a.sendAgentNotice(task.taskID, dispatchSeq, protocol.NoticeRemoteSetupFailed, fmt.Sprintf("Remote setup command failed: %s", redactedErr), map[string]any{"error": redactedErr})
				if strings.EqualFold(extraEnv["PEBBLE_TASK_KIND"], "routine") {
					if isCurrentTurn() {
						ckptRef := a.captureRemoteTaskCheckpoint(task)
						a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventError, CheckpointRef: ckptRef, Error: redactedErr}, true)
					}
					return
				}
			}
		}
	}
	effectivePrompt := prompt
	const agentChunkBatchDelay = 30 * time.Millisecond
	const agentChunkBatchBytes = 512
	var chunkMu sync.Mutex
	var chunkBuf strings.Builder
	var chunkTimer *time.Timer
	var flushChunks func()
	flushChunks = func() {
		chunkMu.Lock()
		if chunkTimer != nil {
			chunkTimer.Stop()
			chunkTimer = nil
		}
		if chunkBuf.Len() == 0 {
			chunkMu.Unlock()
			return
		}
		text := chunkBuf.String()
		chunkBuf.Reset()
		chunkMu.Unlock()
		if !isCurrentTurn() {
			return
		}
		a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventChunk, Chunk: text}, false)
	}
	defer flushChunks()
	res, err := harness.RunTurnWithRedaction(turnCtx, runner, harness.RunOptions{
		Bot: botCopy, Prompt: effectivePrompt, SessionID: sessionID, PermissionMode: effectiveMode, NoPool: true, SkipWorkspaceWrites: true, WorkspaceSandbox: botCopy.WorkspaceSandbox, SystemPromptAppend: task.systemPromptAppend, MCPCommand: mcpCmd, MCPEnv: mcpEnv, ExtraEnv: extraEnv, RedactSecrets: redactSecrets,
		OnText: func(chunk string) {
			if chunk == "" || !isCurrentTurn() {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			var immediate string
			chunkMu.Lock()
			chunkBuf.WriteString(chunk)
			if chunkBuf.Len() >= agentChunkBatchBytes {
				if chunkTimer != nil {
					chunkTimer.Stop()
					chunkTimer = nil
				}
				immediate = chunkBuf.String()
				chunkBuf.Reset()
			} else if chunkTimer == nil {
				chunkTimer = time.AfterFunc(agentChunkBatchDelay, flushChunks)
			}
			chunkMu.Unlock()
			if immediate != "" && isCurrentTurn() {
				a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventChunk, Chunk: immediate}, false)
			}
		},
		OnThought: func(chunk string) {
			if chunk != "" && isCurrentTurn() {
				harness.TouchTurnTimeout(turnCtx)
				a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventThought, Chunk: chunk}, false)
			}
		},
		OnPlan: func(plan harness.PlanProgress) {
			if isCurrentTurn() {
				harness.TouchTurnTimeout(turnCtx)
				cp := plan
				a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventPlan, Plan: &cp}, false)
			}
		},
		OnToolUse: func(toolName string) {
			if toolName == "" || !isCurrentTurn() {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			flushChunks()
			a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventToolUse, ToolName: toolName}, false)
		},
		OnToolState: func(openCount int, activeTool string) {
			if !isCurrentTurn() {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventToolState, OpenTools: openCount, ActiveTool: activeTool}, false)
		},
		OnUsage: func(usedTokens, windowTokens int) {
			if usedTokens <= 0 || !isCurrentTurn() {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventUsage, Usage: &harness.Usage{ContextUsedTokens: usedTokens, ContextWindowTokens: windowTokens}}, false)
		},
		OnPermission: func(pCtx context.Context, req harness.PermissionRequest) (harness.PermissionResponse, error) {
			flushChunks()
			defer harness.PauseTurnTimeout(pCtx)()
			defer harness.PauseTurnTimeout(turnCtx)()
			return a.bridgeApproval(pCtx, task.taskID, botCopy.ID, req)
		},
		OnQuestion: func(qCtx context.Context, req harness.QuestionRequest) (harness.QuestionResponse, error) {
			flushChunks()
			defer harness.PauseTurnTimeout(qCtx)()
			defer harness.PauseTurnTimeout(turnCtx)()
			return a.bridgeQuestion(qCtx, task.taskID, botCopy.ID, req)
		},
	})
	flushChunks()
	if err != nil {
		if !isCurrentTurn() {
			return
		}
		msg := harness.RedactString(err.Error(), redactSecrets)
		zzSet(errors.Is(err, context.Canceled), &msg, "task cancelled")
		ckptRef := a.captureRemoteTaskCheckpoint(task)
		a.sendAgentWSFrame(FrameAgentEvent, AgentEvent{TaskID: task.taskID, DispatchSeq: dispatchSeq, Type: AgentEventError, CheckpointRef: ckptRef, Error: msg}, true)
		return
	}
	if !isCurrentTurn() {
		return
	}
	var doneEvt AgentEvent
	doneEvt.TaskID, doneEvt.DispatchSeq, doneEvt.Type = task.taskID, dispatchSeq, AgentEventDone
	if doneEvt.CheckpointRef = a.captureRemoteTaskCheckpoint(task); res != nil {
		if res.SessionID != "" {
			task.mu.Lock()
			if task.activeTurnID == turnID && (dispatchSeq == 0 || task.latestDispatchSeq <= dispatchSeq) {
				task.sessionID = res.SessionID
			}
			task.mu.Unlock()
		}
		doneEvt.Text, doneEvt.SessionID, doneEvt.Tools, doneEvt.DurationMs = res.Text, res.SessionID, append([]string(nil), res.Tools...), res.DurationMs
		u := res.Usage
		doneEvt.Usage = &u
	}
	a.sendAgentWSFrame(FrameAgentEvent, doneEvt, true)
}
func (a *Agent) bridgeApproval(ctx context.Context, taskID, botID string, req harness.PermissionRequest) (harness.PermissionResponse, error) {
	reqID, ch := newCallID(), make(chan AgentApprovalResponse, 1)
	a.promptsMu.Lock()
	a.pendingApprovals[reqID] = ch
	a.promptsMu.Unlock()
	defer func() {
		a.promptsMu.Lock()
		delete(a.pendingApprovals, reqID)
		a.promptsMu.Unlock()
	}()
	a.sendAgentWSFrame(FrameAgentApprovalReq, AgentApprovalRequest{RequestID: reqID, TaskID: taskID, BotID: botID, Request: req}, true)
	select {
	case resp := <-ch:
		if resp.Error != "" && resp.Response.Decision == "" {
			return harness.PermissionResponse{Decision: "reject", Reason: resp.Error}, nil
		}
		return resp.Response, nil
	case <-ctx.Done():
		return harness.PermissionResponse{Decision: "cancelled", Reason: "cancelled"}, ctx.Err()
	}
}
func (a *Agent) deliverApprovalResponse(resp AgentApprovalResponse) {
	a.promptsMu.Lock()
	ch, ok := a.pendingApprovals[resp.RequestID]
	if ok {
		delete(a.pendingApprovals, resp.RequestID)
	}
	a.promptsMu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- resp:
	default:
	}
}
func (a *Agent) bridgeQuestion(ctx context.Context, taskID, botID string, req harness.QuestionRequest) (harness.QuestionResponse, error) {
	reqID, ch := newCallID(), make(chan AgentQuestionResponse, 1)
	a.promptsMu.Lock()
	a.pendingQuestions[reqID] = ch
	a.promptsMu.Unlock()
	defer func() {
		a.promptsMu.Lock()
		delete(a.pendingQuestions, reqID)
		a.promptsMu.Unlock()
	}()
	a.sendAgentWSFrame(FrameAgentQuestionReq, AgentQuestionRequest{RequestID: reqID, TaskID: taskID, BotID: botID, Request: req}, true)
	select {
	case resp := <-ch:
		if resp.Error != "" && !resp.Response.Cancelled && len(resp.Response.Answers) == 0 {
			return harness.QuestionResponse{Cancelled: true, Message: resp.Error}, nil
		}
		return resp.Response, nil
	case <-ctx.Done():
		return harness.QuestionResponse{Cancelled: true, Message: "cancelled"}, ctx.Err()
	}
}
func (a *Agent) deliverQuestionResponse(resp AgentQuestionResponse) {
	a.promptsMu.Lock()
	ch, ok := a.pendingQuestions[resp.RequestID]
	if ok {
		delete(a.pendingQuestions, resp.RequestID)
	}
	a.promptsMu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- resp:
	default:
	}
}

var _ = json.Marshal
