package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"github.com/jarvisluk/pebble-kit/mesh"
	"log"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

const TaskEventPlacement, maxCachedTaskPlacements = "placement", 512

type taskPlacementRecord struct {
	Decision                                                    execplane.PlacementDecision
	ProjectID, TargetDeviceID, TargetWorkspaceID, TargetWorkdir string
}
type cachedTaskPlacement struct {
	rec   taskPlacementRecord
	found bool
	gen   uint64
}
type taskPlacementOrderEntry struct {
	taskID string
	gen    uint64
}
type localHarnessProbeFlight struct {
	key  string
	done chan struct{}
	out  []execplane.HarnessCap
	ok   bool
}
type meshObservedCapsEntry struct {
	caps     []string
	probedAt time.Time
	probed   bool
}
type hubExecPlaneState struct {
	mu                     sync.Mutex
	registry               *execplane.Registry
	remoteBridge           *node.RegistryBridge
	remoteExecs            map[string]*execplane.RemoteNodeExecutor
	meshRemoteExecs        map[string]*execplane.MeshRemoteExecutor
	meshDeviceCaps         map[string]execplane.PeerCapability
	meshDeviceCapsLastSeen map[string]time.Time
	meshPeerCardCaps       map[mesh.PeerID][]string
	meshObservedCaps       map[mesh.PeerID]meshObservedCapsEntry
	taskPlacements         map[string]cachedTaskPlacement
	taskPlacementOrder     []taskPlacementOrderEntry
	taskPlacementHead      int
	taskPlacementGen       uint64
	localHarnessProbe      func(ctx context.Context) []execplane.HarnessCap
	localBatteryHook       func() bool
	localHarnessesCache    []execplane.HarnessCap
	localHarnessesCacheKey string
	localHarnessesCachedAt time.Time
	localHarnessesInFlight *localHarnessProbeFlight
	installedBinsCache      []string
	installedBinsCacheKey   string
	installedBinsCachedAt   time.Time
	localVirtualEng         *desktop.Engine
	localVirtualSupported   bool
	localVirtualCheckedAt   time.Time
}

func newHubExecPlaneState() *hubExecPlaneState {
	return &hubExecPlaneState{remoteExecs: make(map[string]*execplane.RemoteNodeExecutor), meshRemoteExecs: make(map[string]*execplane.MeshRemoteExecutor), meshDeviceCaps: make(map[string]execplane.PeerCapability), meshDeviceCapsLastSeen: make(map[string]time.Time), meshPeerCardCaps: make(map[mesh.PeerID][]string), meshObservedCaps: make(map[mesh.PeerID]meshObservedCapsEntry), taskPlacements: make(map[string]cachedTaskPlacement)}
}
func (h *Hub) execPlaneState() *hubExecPlaneState {
	h.execPlaneMu.Lock()
	defer h.execPlaneMu.Unlock()
	if h.execPlane == nil {
		h.execPlane = newHubExecPlaneState()
	}
	return h.execPlane
}
func (h *Hub) closeExecPlane() {
	h.execPlaneMu.Lock()
	st := h.execPlane
	h.execPlane = nil
	h.execPlaneMu.Unlock()
	if st == nil {
		return
	}
	st.mu.Lock()
	st.registry, st.remoteBridge = nil, nil
	clear(st.remoteExecs)
	clear(st.meshRemoteExecs)
	clear(st.meshDeviceCaps)
	clear(st.meshDeviceCapsLastSeen)
	clear(st.meshPeerCardCaps)
	clear(st.meshObservedCaps)
	clear(st.taskPlacements)
	st.taskPlacementOrder, st.localHarnessesCache, st.localHarnessesCacheKey, st.localHarnessesCachedAt = nil, nil, "", time.Time{}
	st.installedBinsCache, st.installedBinsCacheKey, st.installedBinsCachedAt = nil, "", time.Time{}
	st.localVirtualEng, st.localVirtualSupported, st.localVirtualCheckedAt = nil, false, time.Time{}
	st.mu.Unlock()
}
func (h *Hub) SetLocalHarnessProber(fn func(context.Context) []execplane.HarnessCap) {
	st := h.execPlaneState()
	st.mu.Lock()
	st.localHarnessProbe = fn
	st.mu.Unlock()
}
func (h *Hub) SetLocalBatteryHook(fn func() bool) {
	st := h.execPlaneState()
	st.mu.Lock()
	st.localBatteryHook = fn
	st.mu.Unlock()
}
func (h *Hub) ExecPlane() *execplane.Registry {
	st := h.execPlaneState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.registry != nil {
		return st.registry
	}
	localName := ""
	h.lanesMu.RLock()
	if h.cfg != nil && h.cfg.Node != nil {
		if n := strings.TrimSpace(h.cfg.Node.Name); n != "" {
			localName = n
		} else if id := strings.TrimSpace(h.cfg.Node.ID); id != "" {
			localName = id
		}
	}
	h.lanesMu.RUnlock()
	if localName == "" {
		if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
			localName = strings.TrimSpace(hn)
		} else {
			localName = strings.TrimSpace(h.HostID())
		}
	}
	localExec := execplane.NewLocalExecutor(execplane.LocalExecutorConfig{PeerID: "local", Name: localName, Harnesses: h.registry, InspectFn: func(ctx context.Context) execplane.PeerCapability { return h.inspectLocalPeerCapability(ctx) }})
	reg := execplane.NewRegistry(localExec, execplane.NewRouter())
	reg.SetDynamicRemoteProvider(func(_ context.Context) []execplane.Executor {
		if h.nodes == nil {
			return nil
		}
		nodes := h.nodes.List()
		out := make([]execplane.Executor, 0, len(nodes))
		for _, info := range nodes {
			out = append(out, h.remoteExecutorFor(info.ID))
		}
		return out
	})
	st.registry = reg
	return reg
}
func (h *Hub) remoteExecutorFor(nodeID string) *execplane.RemoteNodeExecutor {
	id, st := strings.TrimSpace(nodeID), h.execPlaneState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.remoteBridge == nil && h.nodes != nil {
		st.remoteBridge = node.NewRegistryBridge(h.nodes)
	}
	if ex, ok := st.remoteExecs[id]; ok {
		return ex
	}
	ex := execplane.NewRemoteNodeExecutor(id, st.remoteBridge)
	st.remoteExecs[id] = ex
	return ex
}
func (h *Hub) evictRemoteExecutorTask(nodeID, taskID string) {
	st := h.execPlaneState()
	st.mu.Lock()
	if strings.TrimSpace(nodeID) != "" {
		trimmed := strings.TrimSpace(nodeID)
		if ex, ok := st.remoteExecs[trimmed]; ok {
			ex.EvictTask(taskID)
		}
		prefix := trimmed + ":"
		for k, mx := range st.meshRemoteExecs {
			if strings.HasPrefix(k, prefix) {
				mx.EvictTask(taskID)
			}
		}
	} else {
		for _, ex := range st.remoteExecs {
			ex.EvictTask(taskID)
		}
		for _, mx := range st.meshRemoteExecs {
			mx.EvictTask(taskID)
		}
	}
	st.mu.Unlock()
}
func isBuiltinHarnessRunner(r harness.Harness) bool {
	if r == nil {
		return false
	}
	t := reflect.TypeOf(r)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.PkgPath() == "bot-hub/internal/harness"
}

const localHarnessProbeTTL = 30 * time.Second

func localHarnessRegistryKey(all []harness.Harness) string {
	kinds := make([]string, 0, len(all))
	for _, r := range all {
		if r != nil {
			kinds = append(kinds, r.Kind())
		}
	}
	slices.Sort(kinds)
	return strings.Join(kinds, "\x00")
}
func (h *Hub) probeLocalPeerHarnesses(ctx context.Context) []execplane.HarnessCap {
	st := h.execPlaneState()
	st.mu.Lock()
	if customProbe := st.localHarnessProbe; customProbe != nil {
		st.mu.Unlock()
		return customProbe(ctx)
	}
	st.mu.Unlock()
	if h.registry == nil {
		return nil
	}
	all := h.registry.All()
	if len(all) == 0 {
		return nil
	}
	regKey := localHarnessRegistryKey(all)
	st.mu.Lock()
	if st.localHarnessesCache != nil && st.localHarnessesCacheKey == regKey && time.Since(st.localHarnessesCachedAt) < localHarnessProbeTTL {
		cached := append([]execplane.HarnessCap(nil), st.localHarnessesCache...)
		st.mu.Unlock()
		return cached
	}
	flight := st.localHarnessesInFlight
	isLeader := false
	if flight == nil || flight.key != regKey {
		flight = &localHarnessProbeFlight{key: regKey, done: make(chan struct{})}
		st.localHarnessesInFlight = flight
		isLeader = true
	}
	st.mu.Unlock()
	if isLeader {
		go func(runners []harness.Harness, f *localHarnessProbeFlight) {
			// Detach the shared probe from any single caller's cancellation so an
			// early caller timeout cannot poison the 30s cache with partial results.
			probeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			out := make([]execplane.HarnessCap, len(runners))
			var wg sync.WaitGroup
			for i, r := range runners {
				if !isBuiltinHarnessRunner(r) {
					out[i] = execplane.HarnessCap{Kind: r.Kind(), Label: r.Label(), Installed: true, AuthStatus: "ready"}
					continue
				}
				wg.Add(1)
				go func(idx int, runner harness.Harness) {
					defer wg.Done()
					if installed, _ := currentDetectHarnessFunc()(runner.Kind()); !installed {
						out[idx] = execplane.HarnessCap{Kind: runner.Kind(), Label: runner.Label(), Installed: false, AuthStatus: "unknown"}
						return
					}
					meta := harness.HarnessInstallMeta(runner.Kind())
					authStatus, authDetail := currentDetectHarnessAuthFunc()(probeCtx, runner.Kind())
					if strings.TrimSpace(authStatus) == "" || (authStatus == "unknown" && !meta.RequiresLogin) {
						zzSet(!meta.RequiresLogin, &authStatus, "ready")
					}
					out[idx] = execplane.HarnessCap{Kind: runner.Kind(), Label: runner.Label(), Installed: true, AuthStatus: authStatus, AuthDetail: authDetail}
				}(i, r)
			}
			wg.Wait()
			ok := probeCtx.Err() == nil
			f.out = out
			f.ok = ok
			st.mu.Lock()
			if st.localHarnessesInFlight == f {
				st.localHarnessesInFlight = nil
				if ok {
					st.localHarnessesCache = append([]execplane.HarnessCap(nil), out...)
					st.localHarnessesCacheKey = f.key
					st.localHarnessesCachedAt = time.Now()
				}
			}
			st.mu.Unlock()
			close(f.done)
		}(all, flight)
	}
	var callerDone <-chan struct{}
	if ctx != nil {
		callerDone = ctx.Done()
	}
	select {
	case <-flight.done:
		if flight.ok {
			return append([]execplane.HarnessCap(nil), flight.out...)
		}
		st.mu.Lock()
		cached := append([]execplane.HarnessCap(nil), st.localHarnessesCache...)
		st.mu.Unlock()
		if len(cached) > 0 {
			return cached
		}
		return append([]execplane.HarnessCap(nil), flight.out...)
	case <-callerDone:
		st.mu.Lock()
		cached := append([]execplane.HarnessCap(nil), st.localHarnessesCache...)
		st.mu.Unlock()
		if len(cached) > 0 {
			return cached
		}
		return nil
	}
}
func (h *Hub) detectInstalledBinsCached(st *hubExecPlaneState) []string {
	req := h.allDeclaredRequiredBins()
	if len(req) == 0 {
		return nil
	}
	key := strings.Join(req, "\x00")
	st.mu.Lock()
	if st.installedBinsCacheKey == key && !st.installedBinsCachedAt.IsZero() && time.Since(st.installedBinsCachedAt) < localHarnessProbeTTL {
		cached := append([]string(nil), st.installedBinsCache...)
		st.mu.Unlock()
		return cached
	}
	st.mu.Unlock()
	detected := runtimeenv.DetectInstalledBins(req, "")
	st.mu.Lock()
	st.installedBinsCache = append([]string(nil), detected...)
	st.installedBinsCacheKey = key
	st.installedBinsCachedAt = time.Now()
	st.mu.Unlock()
	return detected
}
func (h *Hub) localVirtualSupportedCached(eng *desktop.Engine) bool {
	if h == nil || eng == nil {
		return false
	}
	st := h.execPlaneState()
	now := time.Now()
	st.mu.Lock()
	if st.localVirtualEng == eng && !st.localVirtualCheckedAt.IsZero() && now.Sub(st.localVirtualCheckedAt) < localHarnessProbeTTL {
		supported := st.localVirtualSupported
		st.mu.Unlock()
		return supported
	}
	st.mu.Unlock()
	supported := eng.VirtualSupported()
	st.mu.Lock()
	st.localVirtualEng = eng
	st.localVirtualSupported = supported
	st.localVirtualCheckedAt = now
	st.mu.Unlock()
	return supported
}

// LocalNodeCapabilities returns the canonical set of node capabilities
// advertised by this Hub when acting as a Mesh peer (used by PeerCard,
// GET /api/cluster/status, and Mesh node_capabilities RPC).
func (h *Hub) LocalNodeCapabilities() []string {
	if h == nil {
		return nil
	}
	tier, localPerms, localPermsKnown := h.localMeshNodePermissions()
	isClientOnly := tier == protocol.PeerPriorityClientOnly
	caps := []string{
		protocol.CapNodeExecEnv,
		protocol.CapNodeExecPlane,
		protocol.CapNodeBrowserProfile,
		protocol.CapNodeDesktopPermissions,
		protocol.CapNodeDesktopPower,
		protocol.CapNodeConfigUpdate,
	}
	if !isClientOnly {
		allowAgent := (!localPermsKnown || slices.Contains(localPerms, node.PermAgent)) && h.registry != nil
		allowFiles := !localPermsKnown || slices.Contains(localPerms, node.PermFiles)
		allowDesktop := !localPermsKnown || slices.Contains(localPerms, node.PermDesktop)
		if allowAgent {
			caps = append(caps,
				protocol.CapNodeAgentExec,
				protocol.CapNodeWorkspaces,
				protocol.CapNodeWorktrees,
				protocol.CapNodeRemoteEnv,
				protocol.CapNodeRemoteSetup,
				protocol.CapNodeMeshTurnReattach,
			)
		}
		if allowFiles {
			caps = append(caps, protocol.CapNodeWorkspaces, protocol.CapNodeProjectSync)
		}
		if allowDesktop {
			if eng := h.LocalDesktopStatusEngine(); eng != nil && h.localVirtualSupportedCached(eng) {
				caps = append(caps, protocol.CapNodeVirtualSlots)
			}
		}
		if h.memory != nil {
			if embedModels, _ := h.memory.LocalEmbedCapabilities(); len(embedModels) > 0 {
				caps = append(caps, protocol.CapNodeEmbedding)
			}
		}
	}
	return protocol.NormalizeCapabilities(caps)
}
func (h *Hub) inspectLocalPeerCapability(ctx context.Context) execplane.PeerCapability {
	h.lanesMu.RLock()
	var nodeCfg *config.NodeConfig
	hasDesktopAllow := true
	if h.cfg != nil {
		nodeCfg = h.cfg.Node
		hasDesktopAllow = h.cfg.Desktop.ShouldAllowPeerControl()
	}
	h.lanesMu.RUnlock()
	tier, weight := nodeCfg.EffectivePriorityTier(), nodeCfg.EffectivePriorityWeight()
	isClientOnly, name := tier == protocol.PeerPriorityClientOnly, ""
	if nodeCfg != nil {
		if n := strings.TrimSpace(nodeCfg.Name); n != "" {
			name = n
		} else if id := strings.TrimSpace(nodeCfg.ID); id != "" {
			name = id
		}
	}
	if name == "" {
		if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
			name = strings.TrimSpace(hn)
		} else if host := strings.TrimSpace(h.HostID()); host != "" {
			name = host
		}
	}
	st := h.execPlaneState()
	st.mu.Lock()
	battHook := st.localBatteryHook
	st.mu.Unlock()
	onBattery := false
	if battHook != nil {
		onBattery = battHook()
	} else {
		onBattery = node.DetectOnBattery()
	}
	activeLocal := 0
	h.tasksMu.Lock()
	for _, st := range h.tasks {
		if st != nil && st.run != nil && !st.run.isQueued() && !isRemoteAgentTask(st.run.kind, st.run.deviceID) {
			activeLocal++
		}
	}
	h.tasksMu.Unlock()
	localWS := h.snapshotLocalWorkspaces()
	workspaces := make([]execplane.WorkspaceCap, 0, len(localWS))
	for _, ws := range localWS {
		workspaces = append(workspaces, execplane.WorkspaceCap{ID: ws.ID, Name: ws.Name, Path: ws.Path, ProjectID: ws.ProjectID, IsGit: ws.IsGit, SyncEnabled: ws.IsSyncEnabled()})
	}
	var harnesses []execplane.HarnessCap
	if !isClientOnly {
		harnesses = h.probeLocalPeerHarnesses(ctx)
	}
	var embedModels []string
	var embedWarm bool
	if !isClientOnly && h.memory != nil {
		embedModels, embedWarm = h.memory.LocalEmbedCapabilities()
	}
	var asrModels []string
	var asrWarm bool
	if !isClientOnly {
		asrModels, asrWarm = h.LocalASRCapabilities()
	}
	compute := node.DetectComputeProfile(onBattery)
	var installedBins []string
	if !isClientOnly {
		installedBins = h.detectInstalledBinsCached(st)
	}
	clusterFP, manifestEpoch := h.ClusterManifestInfo()
	_, localPerms, localPermsKnown := h.localMeshNodePermissions()
	allowAgent := !localPermsKnown || slices.Contains(localPerms, node.PermAgent)
	allowExec := !localPermsKnown || slices.Contains(localPerms, node.PermExec)
	allowDesktop := !localPermsKnown || slices.Contains(localPerms, node.PermDesktop)
	return execplane.PeerCapability{PeerID: "local", Name: name, Version: protocol.AppVersion, ProtocolVersion: protocol.CurrentProtocol, IsLocal: true, Online: true, PriorityTier: tier, PriorityWeight: weight, OnBattery: onBattery, ActiveTasks: activeLocal, RTTMs: 0, Harnesses: harnesses, Workspaces: workspaces, RestrictWorkspaces: h.RestrictWorkspaces(), HasDesktop: !isClientOnly && allowDesktop && (h.LocalDesktopStatusEngine() != nil || hasDesktopAllow), HasShell: !isClientOnly && allowExec, HasAgent: !isClientOnly && allowAgent && h.registry != nil, HasEmbedding: !isClientOnly && len(embedModels) > 0, EmbeddingModels: embedModels, EmbeddingWarm: embedWarm, HasASR: !isClientOnly && len(asrModels) > 0, ASRModels: asrModels, ASRWarm: asrWarm, CPUCores: compute.CPUCores, MemoryGB: compute.MemoryGB, AvailableMemoryMB: compute.AvailableMemoryMB, HasDiscreteGPU: compute.HasDiscreteGPU, GPUName: compute.GPUName, GPUMemoryGB: compute.GPUMemoryGB, ComputeScore: compute.ComputeScore, OS: compute.OS, Arch: compute.Arch, SlotCap: compute.SlotCap, Load1m: compute.Load1m, InstalledBins: installedBins, Permissions: localPerms, PermsKnown: localPermsKnown, MaxPermissionMode: h.localNodeMaxPermissionMode(), Capabilities: h.LocalNodeCapabilities(), ClusterFingerprint: clusterFP, ManifestEpoch: manifestEpoch}
}

type execPlanePeersCtxKey struct{}

type execPlanePeersSnapshot struct {
	once  sync.Once
	peers []execplane.PeerCapability
}

// WithExecPlanePeersSnapshot returns a derived context that caches a single lazy
// buildExecPlanePeers(ctx, "") snapshot for the lifetime of the request/operation.
func WithExecPlanePeersSnapshot(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(execPlanePeersCtxKey{}).(*execPlanePeersSnapshot); ok {
		return ctx
	}
	return context.WithValue(ctx, execPlanePeersCtxKey{}, &execPlanePeersSnapshot{})
}

func (h *Hub) buildExecPlanePeers(ctx context.Context, requestedHarness string) []execplane.PeerCapability {
	want := strings.TrimSpace(requestedHarness)
	if want == "" && ctx != nil {
		if snap, ok := ctx.Value(execPlanePeersCtxKey{}).(*execPlanePeersSnapshot); ok && snap != nil {
			snap.once.Do(func() {
				snap.peers = h.buildExecPlanePeersUncached(ctx, "")
			})
			return snap.peers
		}
	}
	return h.buildExecPlanePeersUncached(ctx, want)
}
func (h *Hub) buildExecPlanePeersUncached(ctx context.Context, want string) []execplane.PeerCapability {
	peers, seen := []execplane.PeerCapability{h.inspectLocalPeerCapability(ctx)}, map[string]bool{"local": true}
	if h.nodes != nil {
		for _, info := range h.nodes.List() {
			cap := info.ToPeerCapability()
			if cap.Online && cap.HasAgent && len(info.Harnesses) == 0 && !info.HarnessesProbed && want != "" {
				cap.Harnesses = []execplane.HarnessCap{{Kind: want, Installed: true, AuthStatus: "ready"}}
			}
			peers = append(peers, cap)
			if id := strings.TrimSpace(cap.PeerID); id != "" {
				seen[strings.ToLower(id)] = true
			}
		}
	}
	peers = append(peers, h.snapshotMeshOnlyPeerCapabilities(seen, want)...)
	return h.applyMeshScheduleToPeers(peers)
}
func (h *Hub) PeerCapabilities(ctx context.Context) []execplane.PeerCapability {
	return h.buildExecPlanePeers(ctx, "")
}
func (h *Hub) DecideTaskPlacement(ctx context.Context, req execplane.PlacementRequest) (execplane.PlacementDecision, error) {
	peers := h.buildExecPlanePeers(ctx, req.RequestedHarness)
	return h.ExecPlane().Router().DecidePlacement(peers, req)
}
func (h *Hub) isProjectGitSyncedForTask(projectID, deviceID, workspaceID string) bool {
	if pid := strings.TrimSpace(projectID); pid != "" {
		return h.ProjectExists(pid)
	}
	wsID := strings.TrimSpace(workspaceID)
	if wsID == "" {
		return false
	}
	if h.isLocalNodeTarget(deviceID) {
		for _, ws := range h.snapshotLocalWorkspaces() {
			if ws.ID == wsID && ws.IsSyncEnabled() && h.ProjectExists(ws.ProjectID) {
				return true
			}
		}
		return false
	}
	if h.nodes != nil {
		if info, ok := h.nodes.Get(deviceID); ok {
			for _, ws := range info.Workspaces {
				if ws.ID == wsID && ws.IsSyncEnabled() && h.ProjectExists(ws.ProjectID) {
					return true
				}
			}
		}
	}
	return false
}
func (h *Hub) inferPlacementTaskKind(req TaskSpawnRequest, kind string) string {
	if explicit := strings.TrimSpace(req.PlacementTaskKind); explicit != "" {
		return explicit
	}
	if kind == state.TaskKindDesktop || strings.EqualFold(strings.TrimSpace(req.MCPRole), "computer_use") {
		return execplane.TaskKindDesktop
	}
	if strings.TrimSpace(req.ProjectID) != "" || strings.TrimSpace(req.WorkspaceID) != "" || strings.TrimSpace(req.Workdir) != "" {
		return execplane.TaskKindCoding
	}
	return execplane.TaskKindGeneral
}
func (h *Hub) resolvePlacementTargetDevice(kind, rawDeviceID string) string {
	dev := strings.TrimSpace(rawDeviceID)
	if strings.EqualFold(dev, "auto") {
		return ""
	}
	if kind == state.TaskKindDesktop && dev != "" {
		spec := desktop.ParseTarget(dev)
		if spec.IsLocalFor(h.HostID()) {
			return "local"
		}
		if spec.NodeID != "" {
			return spec.NodeID
		}
	}
	if dev == "" || h.isLocalNodeTarget(dev) {
		return "local"
	}
	return dev
}
func (h *Hub) peerHasProjectMount(peerID, projectID string) bool {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return false
	}
	if peerID == "" || strings.EqualFold(peerID, "local") {
		for _, ws := range h.snapshotLocalWorkspaces() {
			if strings.TrimSpace(ws.ProjectID) == pid {
				return true
			}
		}
		return false
	}
	if h.nodes != nil {
		if info, ok := h.nodes.Get(peerID); ok {
			for _, ws := range info.Workspaces {
				if strings.TrimSpace(ws.ProjectID) == pid {
					return true
				}
			}
		}
	}
	return h.meshPeerHasProjectMount(peerID, pid)
}
func putTaskPlacementCacheLocked(st *hubExecPlaneState, taskID string, entry cachedTaskPlacement) {
	st.taskPlacementGen++
	entry.gen = st.taskPlacementGen
	st.taskPlacements[taskID] = entry
	st.taskPlacementOrder = append(st.taskPlacementOrder, taskPlacementOrderEntry{taskID: taskID, gen: entry.gen})
	for len(st.taskPlacements) > maxCachedTaskPlacements && st.taskPlacementHead < len(st.taskPlacementOrder) {
		evict := st.taskPlacementOrder[st.taskPlacementHead]
		st.taskPlacementOrder[st.taskPlacementHead] = taskPlacementOrderEntry{}
		st.taskPlacementHead++
		if cur, ok := st.taskPlacements[evict.taskID]; ok && cur.gen == evict.gen {
			delete(st.taskPlacements, evict.taskID)
		}
	}
	if st.taskPlacementHead > 0 && (st.taskPlacementHead >= maxCachedTaskPlacements || st.taskPlacementHead*2 >= len(st.taskPlacementOrder)) {
		if remaining := len(st.taskPlacementOrder) - st.taskPlacementHead; remaining == 0 {
			st.taskPlacementOrder = st.taskPlacementOrder[:0]
		} else {
			copy(st.taskPlacementOrder, st.taskPlacementOrder[st.taskPlacementHead:])
			clear(st.taskPlacementOrder[remaining:])
			st.taskPlacementOrder = st.taskPlacementOrder[:remaining]
		}
		st.taskPlacementHead = 0
	}
}
func (h *Hub) InvalidateTaskPlacementCache(taskID string) {
	if h == nil {
		return
	}
	st := h.execPlaneState()
	st.mu.Lock()
	if tid := strings.TrimSpace(taskID); tid == "" {
		clear(st.taskPlacements)
		st.taskPlacementOrder, st.taskPlacementHead = nil, 0
	} else {
		delete(st.taskPlacements, tid)
	}
	st.mu.Unlock()
}
func (h *Hub) cacheTaskPlacement(taskID string, rec taskPlacementRecord) {
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return
	}
	st := h.execPlaneState()
	st.mu.Lock()
	putTaskPlacementCacheLocked(st, tid, cachedTaskPlacement{rec: rec, found: true})
	st.mu.Unlock()
	d := rec.Decision
	log.Printf("[execplane] task=%s mode=%s brain=%s hands=%s harness=%s reason=%s", tid, d.Mode, d.BrainPeerID, d.HandsPeerID, d.SelectedHarness, d.Reason)
}
func (h *Hub) persistCachedTaskPlacement(taskID, botID string) {
	tid := strings.TrimSpace(taskID)
	if tid == "" || h.store == nil {
		return
	}
	st := h.execPlaneState()
	st.mu.Lock()
	entry, ok := st.taskPlacements[tid]
	st.mu.Unlock()
	if !ok || !entry.found {
		return
	}
	rec := entry.rec
	d := rec.Decision
	payload := map[string]any{"mode": string(d.Mode), "brainPeerId": d.BrainPeerID, "brainPeerName": d.BrainPeerName, "brainIsLocal": d.BrainIsLocal, "handsPeerId": d.HandsPeerID, "handsPeerName": d.HandsPeerName, "handsIsLocal": d.HandsIsLocal, "selectedHarness": d.SelectedHarness, "harnessFallback": d.HarnessFallback, "effectiveScore": d.EffectiveScore, "reason": d.Reason}
	if rec.ProjectID != "" {
		payload["projectId"] = rec.ProjectID
	}
	if rec.TargetDeviceID != "" {
		payload["targetDeviceId"] = rec.TargetDeviceID
	}
	if rec.TargetWorkspaceID != "" {
		payload["targetWorkspaceId"] = rec.TargetWorkspaceID
	}
	if rec.TargetWorkdir != "" {
		payload["targetWorkdir"] = rec.TargetWorkdir
	}
	_, _ = h.store.AppendBotTaskEvent(tid, botID, TaskEventPlacement, payload)
}
func placementMapString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}
func placementMapBool(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}
func placementMapInt(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
		if f, err := v.Float64(); err == nil {
			return int(f)
		}
	}
	return 0
}
func parseTaskPlacementEvent(ev state.BotTaskEvent) (taskPlacementRecord, bool) {
	if ev.EventType != TaskEventPlacement || ev.Payload == nil {
		return taskPlacementRecord{}, false
	}
	if m, ok := ev.Payload.(map[string]any); ok {
		mode := execplane.PlacementMode(placementMapString(m, "mode"))
		if mode == "" {
			return taskPlacementRecord{}, false
		}
		return taskPlacementRecord{
			Decision: execplane.PlacementDecision{
				Mode:            mode,
				BrainPeerID:     placementMapString(m, "brainPeerId"),
				BrainPeerName:   placementMapString(m, "brainPeerName"),
				BrainIsLocal:    placementMapBool(m, "brainIsLocal"),
				HandsPeerID:     placementMapString(m, "handsPeerId"),
				HandsPeerName:   placementMapString(m, "handsPeerName"),
				HandsIsLocal:    placementMapBool(m, "handsIsLocal"),
				SelectedHarness: placementMapString(m, "selectedHarness"),
				HarnessFallback: placementMapBool(m, "harnessFallback"),
				EffectiveScore:  placementMapInt(m, "effectiveScore"),
				Reason:          placementMapString(m, "reason"),
			},
			ProjectID:         placementMapString(m, "projectId"),
			TargetDeviceID:    placementMapString(m, "targetDeviceId"),
			TargetWorkspaceID: placementMapString(m, "targetWorkspaceId"),
			TargetWorkdir:     placementMapString(m, "targetWorkdir"),
		}, true
	}
	raw, err := json.Marshal(ev.Payload)
	if err != nil {
		return taskPlacementRecord{}, false
	}
	var p struct {
		Mode              execplane.PlacementMode `json:"mode"`
		BrainPeerID       string                  `json:"brainPeerId"`
		BrainPeerName     string                  `json:"brainPeerName"`
		BrainIsLocal      bool                    `json:"brainIsLocal"`
		HandsPeerID       string                  `json:"handsPeerId"`
		HandsPeerName     string                  `json:"handsPeerName"`
		HandsIsLocal      bool                    `json:"handsIsLocal"`
		SelectedHarness   string                  `json:"selectedHarness"`
		HarnessFallback   bool                    `json:"harnessFallback"`
		EffectiveScore    int                     `json:"effectiveScore"`
		Reason            string                  `json:"reason"`
		ProjectID         string                  `json:"projectId"`
		TargetDeviceID    string                  `json:"targetDeviceId"`
		TargetWorkspaceID string                  `json:"targetWorkspaceId"`
		TargetWorkdir     string                  `json:"targetWorkdir"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Mode == "" {
		return taskPlacementRecord{}, false
	}
	return taskPlacementRecord{Decision: execplane.PlacementDecision{Mode: p.Mode, BrainPeerID: p.BrainPeerID, BrainPeerName: p.BrainPeerName, BrainIsLocal: p.BrainIsLocal, HandsPeerID: p.HandsPeerID, HandsPeerName: p.HandsPeerName, HandsIsLocal: p.HandsIsLocal, SelectedHarness: p.SelectedHarness, HarnessFallback: p.HarnessFallback, EffectiveScore: p.EffectiveScore, Reason: p.Reason}, ProjectID: p.ProjectID, TargetDeviceID: p.TargetDeviceID, TargetWorkspaceID: p.TargetWorkspaceID, TargetWorkdir: p.TargetWorkdir}, true
}
func (h *Hub) preloadTaskPlacements(taskIDs []string) {
	if h == nil || h.store == nil || len(taskIDs) == 0 {
		return
	}
	st := h.execPlaneState()
	st.mu.Lock()
	var missing []string
	var seen map[string]struct{}
	for _, raw := range taskIDs {
		tid := strings.TrimSpace(raw)
		if tid == "" {
			continue
		}
		if _, cached := st.taskPlacements[tid]; cached {
			continue
		}
		if seen == nil {
			seen = make(map[string]struct{}, 8)
		}
		if _, dup := seen[tid]; dup {
			continue
		}
		seen[tid] = struct{}{}
		missing = append(missing, tid)
	}
	st.mu.Unlock()
	if len(missing) == 0 {
		return
	}
	evByTask, err := h.store.GetLatestBotTaskEventsByType(missing, TaskEventPlacement)
	if err != nil {
		return
	}
	st.mu.Lock()
	for _, tid := range missing {
		if _, exists := st.taskPlacements[tid]; exists {
			continue
		}
		if ev, ok := evByTask[tid]; ok {
			if rec, parsed := parseTaskPlacementEvent(ev); parsed {
				putTaskPlacementCacheLocked(st, tid, cachedTaskPlacement{rec: rec, found: true})
				continue
			}
		}
		putTaskPlacementCacheLocked(st, tid, cachedTaskPlacement{found: false})
	}
	st.mu.Unlock()
}
func (h *Hub) getTaskPlacementRecord(taskID string) (taskPlacementRecord, bool) {
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return taskPlacementRecord{}, false
	}
	st := h.execPlaneState()
	st.mu.Lock()
	entry, ok := st.taskPlacements[tid]
	st.mu.Unlock()
	if ok {
		return entry.rec, entry.found
	}
	if h.store == nil {
		return taskPlacementRecord{}, false
	}
	ev, found, err := h.store.GetLatestBotTaskEventByType(tid, TaskEventPlacement)
	if err != nil {
		return taskPlacementRecord{}, false
	}
	var cached cachedTaskPlacement
	if found {
		if rec, parsed := parseTaskPlacementEvent(ev); parsed {
			cached = cachedTaskPlacement{rec: rec, found: true}
		}
	}
	st.mu.Lock()
	if existing, exists := st.taskPlacements[tid]; exists {
		st.mu.Unlock()
		return existing.rec, existing.found
	}
	putTaskPlacementCacheLocked(st, tid, cached)
	st.mu.Unlock()
	return cached.rec, cached.found
}

type TaskPlacementView = state.TaskPlacementView

func (h *Hub) GetTaskPlacement(taskID string) (execplane.PlacementDecision, bool) {
	rec, ok := h.getTaskPlacementRecord(taskID)
	if !ok {
		return execplane.PlacementDecision{}, false
	}
	return rec.Decision, true
}
func (h *Hub) resolvePlacementPeerDisplayName(peerID, recordedName string, isLocal bool) string {
	id, recName := strings.TrimSpace(peerID), strings.TrimSpace(recordedName)
	if isLocal || id == "" || strings.EqualFold(id, "local") {
		h.lanesMu.RLock()
		var nodeName, nodeID string
		if h.cfg != nil && h.cfg.Node != nil {
			nodeName, nodeID = strings.TrimSpace(h.cfg.Node.Name), strings.TrimSpace(h.cfg.Node.ID)
		}
		h.lanesMu.RUnlock()
		if nodeName != "" {
			return nodeName
		}
		if nodeID != "" {
			return nodeID
		}
		if host := strings.TrimSpace(h.HostID()); host != "" {
			return host
		}
		if recName != "" {
			return recName
		}
		return cmp.Or(id, "local")
	}
	if h.nodes != nil {
		if info, ok := h.nodes.Get(id); ok {
			if name := strings.TrimSpace(info.Name); name != "" {
				return name
			}
		}
	}
	if recName != "" {
		return recName
	}
	return id
}
var taskPlacementReasonReplacer = strings.NewReplacer("brain-hands split", "split execution", "Brain-Hands split", "Split execution", "Brain-Hands Split", "Split Execution", "routed brain to", "routed agent host to", "higher-tier brain peer", "higher-tier agent host", "brain peer", "agent host", "Brain peer", "Agent host", "brain tasks", "agent tasks", "hands target peer", "target device", "hands desktop peer", "target device", "hands peer", "target device", "Hands peer", "Target device")

func sanitizeTaskPlacementReason(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	return taskPlacementReasonReplacer.Replace(s)
}
type placementViewContext struct {
	selfID           string
	localDisplayName string
	resolved         bool
}

func (h *Hub) newPlacementViewContext() placementViewContext {
	selfID := strings.TrimSpace(h.HostID())
	h.lanesMu.RLock()
	var nodeName, nodeID string
	if h.cfg != nil && h.cfg.Node != nil {
		nodeName, nodeID = strings.TrimSpace(h.cfg.Node.Name), strings.TrimSpace(h.cfg.Node.ID)
	}
	h.lanesMu.RUnlock()
	localName := nodeName
	if localName == "" {
		localName = nodeID
	}
	if localName == "" {
		localName = selfID
	}
	return placementViewContext{
		selfID:           selfID,
		localDisplayName: localName,
		resolved:         true,
	}
}

func (h *Hub) buildTaskPlacementViewFromRecord(rec taskPlacementRecord) *state.TaskPlacementView {
	return h.buildTaskPlacementViewFromRecordWithCtx(rec, placementViewContext{})
}

func (h *Hub) buildTaskPlacementViewFromRecordWithCtx(rec taskPlacementRecord, pctx placementViewContext) *state.TaskPlacementView {
	if rec.Decision.Mode == "" {
		return nil
	}
	d := rec.Decision
	agentID, targetID := strings.TrimSpace(d.BrainPeerID), strings.TrimSpace(rec.TargetDeviceID)
	zzSet(targetID == "", &targetID, strings.TrimSpace(d.HandsPeerID))
	agentIsLocal, targetIsLocal := d.BrainIsLocal || agentID == "" || strings.EqualFold(agentID, "local"), d.HandsIsLocal || targetID == "" || strings.EqualFold(targetID, "local")
	if targetID != "" && !strings.EqualFold(targetID, "local") && strings.TrimSpace(rec.TargetDeviceID) != "" {
		targetIsLocal = h.isLocalNodeTarget(targetID)
	}
	selfID := pctx.selfID
	if !pctx.resolved {
		selfID = strings.TrimSpace(h.HostID())
	}
	if agentIsLocal && (agentID == "" || strings.EqualFold(agentID, "local")) && selfID != "" {
		agentID = selfID
	}
	if targetIsLocal && (targetID == "" || strings.EqualFold(targetID, "local")) && selfID != "" {
		targetID = selfID
	}
	resolveName := func(peerID, recordedName string, isLocal bool) string {
		if pctx.resolved && (isLocal || peerID == "" || strings.EqualFold(peerID, "local")) {
			if pctx.localDisplayName != "" {
				return pctx.localDisplayName
			}
			if recName := strings.TrimSpace(recordedName); recName != "" {
				return recName
			}
			return cmp.Or(strings.TrimSpace(peerID), "local")
		}
		return h.resolvePlacementPeerDisplayName(peerID, recordedName, isLocal)
	}
	return &state.TaskPlacementView{Mode: string(d.Mode), AgentHostID: agentID, AgentHostName: resolveName(agentID, d.BrainPeerName, agentIsLocal), TargetDeviceID: targetID, TargetDeviceName: resolveName(targetID, d.HandsPeerName, targetIsLocal), Reason: sanitizeTaskPlacementReason(d.Reason)}
}
func (h *Hub) BuildTaskPlacementView(taskID string) *state.TaskPlacementView {
	rec, ok := h.getTaskPlacementRecord(taskID)
	if !ok || rec.Decision.Mode == "" {
		return nil
	}
	return h.buildTaskPlacementViewFromRecord(rec)
}
func (h *Hub) HydrateTaskPlacement(t *state.BotTask) {
	if h == nil || t == nil || t.Placement != nil || strings.TrimSpace(t.ID) == "" {
		return
	}
	t.Placement = h.BuildTaskPlacementView(t.ID)
}
func (h *Hub) HydrateTasksPlacement(tasks []state.BotTask) {
	if h == nil || len(tasks) == 0 {
		return
	}
	st := h.execPlaneState()
	var missing []string
	var missingFirst map[string]int
	type dupRef struct {
		tid string
		idx int
	}
	var missingDups []dupRef
	type pendingView struct {
		idx int
		rec taskPlacementRecord
	}
	var toBuild []pendingView
	st.mu.Lock()
	for i := range tasks {
		if tasks[i].Placement != nil {
			continue
		}
		tid := strings.TrimSpace(tasks[i].ID)
		if tid == "" {
			continue
		}
		if entry, ok := st.taskPlacements[tid]; ok {
			if entry.found && entry.rec.Decision.Mode != "" {
				toBuild = append(toBuild, pendingView{idx: i, rec: entry.rec})
			}
			continue
		}
		if h.store != nil {
			if missingFirst == nil {
				missingFirst = make(map[string]int, len(tasks)-i)
				missing = make([]string, 0, len(tasks)-i)
			}
			if _, dup := missingFirst[tid]; !dup {
				missingFirst[tid] = i
				missing = append(missing, tid)
			} else {
				missingDups = append(missingDups, dupRef{tid: tid, idx: i})
			}
		}
	}
	st.mu.Unlock()
	if len(missing) > 0 {
		if evByTask, err := h.store.GetLatestBotTaskEventsByType(missing, TaskEventPlacement); err == nil {
			if cap(toBuild)-len(toBuild) < len(missing) {
				grown := make([]pendingView, len(toBuild), len(toBuild)+len(missing))
				copy(grown, toBuild)
				toBuild = grown
			}
			st.mu.Lock()
			for _, tid := range missing {
				if entry, exists := st.taskPlacements[tid]; exists {
					if entry.found && entry.rec.Decision.Mode != "" {
						toBuild = append(toBuild, pendingView{idx: missingFirst[tid], rec: entry.rec})
					}
					continue
				}
				if ev, ok := evByTask[tid]; ok {
					if rec, parsed := parseTaskPlacementEvent(ev); parsed {
						putTaskPlacementCacheLocked(st, tid, cachedTaskPlacement{rec: rec, found: true})
						if rec.Decision.Mode != "" {
							toBuild = append(toBuild, pendingView{idx: missingFirst[tid], rec: rec})
						}
						continue
					}
				}
				putTaskPlacementCacheLocked(st, tid, cachedTaskPlacement{found: false})
			}
			for _, dup := range missingDups {
				if entry, exists := st.taskPlacements[dup.tid]; exists && entry.found && entry.rec.Decision.Mode != "" {
					toBuild = append(toBuild, pendingView{idx: dup.idx, rec: entry.rec})
				}
			}
			st.mu.Unlock()
		} else {
			for _, tid := range missing {
				if view := h.BuildTaskPlacementView(tid); view != nil {
					tasks[missingFirst[tid]].Placement = view
				}
			}
			for _, dup := range missingDups {
				if view := h.BuildTaskPlacementView(dup.tid); view != nil {
					tasks[dup.idx].Placement = view
				}
			}
		}
	}
	if len(toBuild) == 0 {
		return
	}
	pctx := h.newPlacementViewContext()
	for i := range toBuild {
		tasks[toBuild[i].idx].Placement = h.buildTaskPlacementViewFromRecordWithCtx(toBuild[i].rec, pctx)
	}
}
func buildSplitPlacementInstructions(rec taskPlacementRecord) string {
	d := rec.Decision
	if !d.IsSplit() {
		return ""
	}
	targetID := cmp.Or(strings.TrimSpace(rec.TargetDeviceID), d.HandsPeerID)
	switch d.Mode {
	case execplane.ModeSplitRemoteShell:
		lines := []string{"# Pebble Brain-Hands Split Execution (Pinned Remote Shell)", fmt.Sprintf("- Placement mode: `%s` (Brain peer: `%s`, Hands target peer: `%s`).", d.Mode, d.BrainPeerID, targetID), fmt.Sprintf("- Target peer `%s` does not host your CLI harness/auth locally; zero-proxy policy keeps your Brain on `%s`.", targetID, d.BrainPeerID), fmt.Sprintf("- Keep all command execution and file edits pinned to target device `%s` (via `node_exec`, `node_file_read`, `node_file_write`, or a remote shell targeting `%s`) rather than the Brain host disk.", targetID, targetID)}
		if rec.TargetWorkspaceID != "" {
			lines = append(lines, fmt.Sprintf("- Target workspaceId on `%s`: `%s`.", targetID, rec.TargetWorkspaceID))
		}
		if rec.TargetWorkdir != "" {
			lines = append(lines, fmt.Sprintf("- Target workdir on `%s`: `%s`.", targetID, rec.TargetWorkdir))
		}
		return strings.Join(lines, "\n")
	case execplane.ModeSplitRemoteTools:
		return strings.Join([]string{"# Pebble Brain-Hands Split Execution (Remote Desktop Tools)", fmt.Sprintf("- Placement mode: `%s` (Brain peer: `%s`, Hands desktop peer: `%s`).", d.Mode, d.BrainPeerID, targetID), fmt.Sprintf("- Direct all desktop/GUI observations and actions to target peer `%s`'s logged-in desktop session via Pebble desktop/node tools.", targetID)}, "\n")
	case execplane.ModeSplitGitSync:
		return strings.Join([]string{"# Pebble Brain-Hands Split Execution (Git Synced Worktree)", fmt.Sprintf("- Placement mode: `%s` (Brain peer: `%s`, Hands target peer: `%s`).", d.Mode, d.BrainPeerID, targetID), "- Work inside this synced project worktree; Pebble will synchronize your checkpoint back to the project relay for the target peer."}, "\n")
	default:
		return ""
	}
}
func applySplitPlacementEnv(env map[string]string, rec taskPlacementRecord) {
	if env == nil {
		return
	}
	d := rec.Decision
	if d.Mode == "" {
		return
	}
	if env["PEBBLE_PLACEMENT_MODE"] = string(d.Mode); d.BrainPeerID != "" {
		env["PEBBLE_BRAIN_PEER_ID"] = d.BrainPeerID
	}
	if d.HandsPeerID != "" {
		env["PEBBLE_HANDS_PEER_ID"] = d.HandsPeerID
	}
	if d.IsSplit() {
		if targetID := cmp.Or(strings.TrimSpace(rec.TargetDeviceID), d.HandsPeerID); targetID != "" {
			env["PEBBLE_TARGET_DEVICE_ID"] = targetID
		}
		if rec.TargetWorkspaceID != "" {
			env["PEBBLE_TARGET_WORKSPACE_ID"] = rec.TargetWorkspaceID
		}
		if rec.TargetWorkdir != "" {
			env["PEBBLE_TARGET_WORKDIR"] = rec.TargetWorkdir
		}
	}
}
