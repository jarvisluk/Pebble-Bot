package node

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/update"
	"bot-hub/internal/worktree"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxExecOutputBytes, maxFileReadBytes, defaultFileReadCap, maxScreenshotBytes, maxOfflineDiagEntries = 512 * 1024, 1024 * 1024, 256 * 1024, 4 * 1024 * 1024, 64

type AgentOptions struct {
	NodeID, Name, PriorityTier                                                 string
	PriorityWeight                                                             int
	OnBatteryFunc                                                              func() bool
	BaseURL, Token                                                             string
	Permissions                                                                []string
	Enabled                                                                    bool
	HTTPClient                                                                 *http.Client
	OnState                                                                    func()
	OnWorkspacesChanged                                                        func([]NodeWorkspace)
	OnConfigChanged                                                            func(tier string, weight int, perms []string, maxPermissionMode string)
	Workspaces                                                                 []NodeWorkspace
	RestrictWorkspaces                                                         bool
	StateDir, MaxPermissionMode                                                string
	HarnessRegistry                                                            *harness.Registry
	DisableWS                                                                  bool
	ProbeHarnesses                                                             func(context.Context, *harness.Registry) []NodeHarnessInfo
	ProjectSyncPollInterval, ProjectSyncDebounce, ProjectSyncReconcileInterval time.Duration
	AutoUpdate                                                                 bool
	UpdateStateDir, UpdateTargetPath                                           string
	UpdateIdleSeconds                                                          int
	UpdateIdleWait                                                             time.Duration
	UpdateNoRestart, SkipCodesignVerify                                        bool
	VersionOverride, MeshPeerID                                                string
	MeshListenAddrs                                                            []string
	EmbedProvider                                                              EmbedProvider
	OnUpdateRestart                                                            func(update.RestartRequest)
}
type EmbedProvider interface {
	InstalledModelIDs() []string
	IsWarm(modelID string) bool
	Embed(ctx context.Context, modelID string, inputs []string) ([][]float32, error)
}
type AgentStatus struct {
	Enabled           bool              `json:"enabled"`
	Connected         bool              `json:"connected"`
	Status            string            `json:"status"`
	Transport         string            `json:"transport,omitempty"`
	Error             string            `json:"error,omitempty"`
	NodeID            string            `json:"nodeId"`
	Name              string            `json:"name"`
	PriorityTier      string            `json:"priorityTier,omitempty"`
	PriorityWeight    int               `json:"priorityWeight,omitempty"`
	ActiveTaskCount   int               `json:"activeTaskCount,omitempty"`
	OnBattery         bool              `json:"onBattery,omitempty"`
	Permissions       []string          `json:"permissions"`
	Harnesses         []NodeHarnessInfo `json:"harnesses,omitempty"`
	Workspaces         []NodeWorkspace   `json:"workspaces,omitempty"`
	RestrictWorkspaces bool              `json:"restrictWorkspaces"`
	MaxPermissionMode  string            `json:"maxPermissionMode,omitempty"`
}

func DefaultIdentity() (id, name string) {
	host, _ := os.Hostname()
	name = strings.TrimSpace(host)
	for _, sfx := range []string{".local", ".lan", ".home"} {
		if strings.HasSuffix(strings.ToLower(name), sfx) {
			name = name[:len(name)-len(sfx)]
			break
		}
	}
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(name) {
		if ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'; ok {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	id = strings.Trim(b.String(), "-._")
	zzSet(id == "", &id, runtime.GOOS+"-node")
	name = cmp.Or(name, id)
	return id, name
}

type Agent struct {
	nodeID, baseURL, hostname, homeDir, stateDir          string
	wtLocker                                              *worktree.Locker
	bootstrapOnce                                         sync.Once
	bootstrapMgr                                          *runtimeenv.BootstrapManager
	client                                                *http.Client
	onState                                               func()
	onWorkspacesChanged                                   func([]NodeWorkspace)
	onConfigChanged                                       func(tier string, weight int, perms []string, maxPermissionMode string)
	disableWS                                             bool
	probeHarnesses                                        func(context.Context, *harness.Registry) []NodeHarnessInfo
	projPollInterval, projDebounce, projReconcileInterval time.Duration
	autoUpdate                                            bool
	updateStateDir, updateTargetPath                      string
	updateIdleSeconds                                     int
	updateIdleWait                                        time.Duration
	updateNoRestart, skipCodesignVerify                   bool
	versionOverride                                       string
	onUpdateRestart                                       func(update.RestartRequest)
	updMu                                                 sync.Mutex
	updater                                               *update.Manager
	mu                                                    sync.Mutex
	enabled                                               bool
	name                                                  string
	embedProvider                                         EmbedProvider
	priorityTier                                          string
	priorityWeight                                        int
	onBatteryFunc                                         func() bool
	helloDirty                                            bool
	perms                                                 []string
	token, status, transport, errMsg                      string
	connected                                             bool
	updateState                                           string
	workspaces                                            []NodeWorkspace
	restrictWorkspaces                                    bool
	tempGrantsMu                                          sync.RWMutex
	tempGrants                                            []*tempWorkspaceGrant
	maxPermissionMode                                     string
	harnesses                                             []NodeHarnessInfo
	harnessRegistry                                       *harness.Registry
	ownsRegistry                                          bool
	meshPeerID                                            string
	meshListenAddrs                                       []string
	loopCancel                                            context.CancelFunc
	loopDone                                              chan struct{}
	taskBaseCtx                                           context.Context
	taskBaseCancel                                        context.CancelFunc
	wakeCh                                                chan struct{}
	closed                                                bool
	wsMu                                                  sync.Mutex
	wsActive                                              *wsConn
	outboundQueue                                         []WSFrame
	offlineDiagBuf                                        []diaglog.Entry
	tasksMu                                               sync.Mutex
	tasks                                                 map[string]*remoteAgentTask
	promptsMu                                             sync.Mutex
	pendingApprovals                                      map[string]chan AgentApprovalResponse
	pendingQuestions                                      map[string]chan AgentQuestionResponse
	deskMu                                                sync.Mutex
	desk                                                  *desktop.EnginePool
	deskProbe                                             *desktop.Engine
	deskHooks                                             *NodeDesktopTestHooks
	deskInputWorkers                                      map[string]*nodeFastInputWorker
	secretsMu                                             sync.Mutex
	secrets                                               *secretstore.Store
	projSyncMu                                            sync.Mutex
	projRelays                                            map[string]nodeProjectRelayMeta
	projStates                                            map[string]*nodeWorkspaceSyncState
	projSyncWake                                          chan struct{}
}

func NewAgent(opts AgentOptions) *Agent {
	defID, defName := DefaultIdentity()
	id := strings.TrimSpace(opts.NodeID)
	zzSet(!IsValidNodeID(id), &id, defID)
	name := cmp.Or(strings.TrimSpace(opts.Name), defName)
	host, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	client := opts.HTTPClient
	zzSet(client == nil, &client, &http.Client{Timeout: 40 * time.Second})
	perms, prioTier := ValidPerms(opts.Permissions), protocol.EffectivePriorityTier(opts.PriorityTier)
	prioWeight := protocol.EffectivePriorityWeight(prioTier, opts.PriorityWeight)
	taskCtx, taskCancel := context.WithCancel(context.Background())
	a := &Agent{nodeID: id, baseURL: strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/"), hostname: host, homeDir: home, stateDir: strings.TrimSpace(opts.StateDir), wtLocker: worktree.NewLocker(), client: client, onState: opts.OnState, onWorkspacesChanged: opts.OnWorkspacesChanged, onConfigChanged: opts.OnConfigChanged, disableWS: opts.DisableWS, probeHarnesses: opts.ProbeHarnesses, projPollInterval: opts.ProjectSyncPollInterval, projDebounce: opts.ProjectSyncDebounce, projReconcileInterval: opts.ProjectSyncReconcileInterval, autoUpdate: opts.AutoUpdate, updateStateDir: strings.TrimSpace(opts.UpdateStateDir), updateTargetPath: strings.TrimSpace(opts.UpdateTargetPath), updateIdleSeconds: opts.UpdateIdleSeconds, updateIdleWait: opts.UpdateIdleWait, updateNoRestart: opts.UpdateNoRestart, skipCodesignVerify: opts.SkipCodesignVerify, versionOverride: strings.TrimSpace(opts.VersionOverride), onUpdateRestart: opts.OnUpdateRestart, enabled: opts.Enabled, name: name, embedProvider: opts.EmbedProvider, priorityTier: prioTier, priorityWeight: prioWeight, onBatteryFunc: opts.OnBatteryFunc, perms: perms, token: strings.TrimSpace(opts.Token), status: "disabled", workspaces: NormalizeWorkspaces(opts.Workspaces, home), restrictWorkspaces: opts.RestrictWorkspaces, maxPermissionMode: normalizeCeilingMode(opts.MaxPermissionMode), harnessRegistry: opts.HarnessRegistry, meshPeerID: strings.TrimSpace(opts.MeshPeerID), meshListenAddrs: append([]string(nil), opts.MeshListenAddrs...), taskBaseCtx: taskCtx, taskBaseCancel: taskCancel, wakeCh: make(chan struct{}, 1), tasks: make(map[string]*remoteAgentTask), pendingApprovals: make(map[string]chan AgentApprovalResponse), pendingQuestions: make(map[string]chan AgentQuestionResponse), projRelays: make(map[string]nodeProjectRelayMeta), projStates: make(map[string]*nodeWorkspaceSyncState), projSyncWake: make(chan struct{}, 1)}
	if opts.Enabled {
		a.Configure(true, name, perms)
	}
	return a
}
func (a *Agent) notifyState() {
	if a.onState != nil {
		go a.onState()
	}
}
func (a *Agent) Status() AgentStatus {
	activeCnt, onBatt := len(a.activeTaskIDs()), a.isOnBattery()
	a.mu.Lock()
	defer a.mu.Unlock()
	return AgentStatus{Enabled: a.enabled, Connected: a.connected, Status: a.status, Transport: a.transport, Error: a.errMsg, NodeID: a.nodeID, Name: a.name, PriorityTier: a.priorityTier, PriorityWeight: a.priorityWeight, ActiveTaskCount: activeCnt, OnBattery: onBatt, Permissions: append([]string(nil), a.perms...), Harnesses: append([]NodeHarnessInfo(nil), a.harnesses...), Workspaces: cloneNodeWorkspaces(a.workspaces), RestrictWorkspaces: a.restrictWorkspaces, MaxPermissionMode: a.maxPermissionMode}
}
func (a *Agent) SetPriority(tier string, weight int) {
	effTier := protocol.EffectivePriorityTier(tier)
	effWeight := protocol.EffectivePriorityWeight(effTier, weight)
	a.mu.Lock()
	a.priorityTier, a.priorityWeight, a.helloDirty = effTier, effWeight, true
	a.mu.Unlock()
	a.pushLiveHello()
}
func (a *Agent) SetOnBatteryFunc(fn func() bool) {
	a.mu.Lock()
	a.onBatteryFunc = fn
	a.mu.Unlock()
}
func (a *Agent) isOnBattery() bool {
	a.mu.Lock()
	fn := a.onBatteryFunc
	a.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return DetectOnBattery()
}
func (a *Agent) snapshotPriority() (string, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	tier := protocol.EffectivePriorityTier(a.priorityTier)
	return tier, protocol.EffectivePriorityWeight(tier, a.priorityWeight)
}
func (a *Agent) SetWorkspaces(ws []NodeWorkspace) {
	norm := NormalizeWorkspaces(ws, a.homeDir)
	a.mu.Lock()
	a.workspaces, a.helloDirty = norm, true
	a.mu.Unlock()
	a.wakeProjectSync()
	a.pushLiveHello()
	if a.onWorkspacesChanged != nil {
		go a.onWorkspacesChanged(cloneNodeWorkspaces(norm))
	}
}
func (a *Agent) RestrictWorkspaces() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restrictWorkspaces
}
func (a *Agent) SetRestrictWorkspaces(enabled bool) {
	a.mu.Lock()
	a.restrictWorkspaces, a.helloDirty = enabled, true
	a.mu.Unlock()
	a.pushLiveHello()
}
func (a *Agent) SetMaxPermissionMode(mode string) {
	norm := normalizeCeilingMode(mode)
	a.mu.Lock()
	a.maxPermissionMode, a.helloDirty = norm, true
	a.mu.Unlock()
	a.pushLiveHello()
}
func (a *Agent) SetPermissions(perms []string) {
	valid := ValidPerms(perms)
	if valid == nil {
		valid = []string{}
	}
	a.mu.Lock()
	a.perms, a.helloDirty = valid, true
	a.mu.Unlock()
	a.pushLiveHello()
}
func (a *Agent) applyRemoteConfigUpdate(upd NodeConfigUpdatePayload) {
	a.mu.Lock()
	nextTier := protocol.EffectivePriorityTier(a.priorityTier)
	nextWeight := protocol.EffectivePriorityWeight(nextTier, a.priorityWeight)
	if upd.PriorityTier != nil {
		if norm, err := protocol.NormalizePriorityTier(*upd.PriorityTier); err == nil {
			nextTier = cmp.Or(norm, protocol.PeerPriorityStandard)
			if upd.PriorityWeight == nil {
				nextWeight = protocol.DefaultPriorityWeight(nextTier)
			}
		}
	}
	if upd.PriorityWeight != nil {
		if err := protocol.ValidatePriorityWeight(*upd.PriorityWeight); err == nil {
			nextWeight = protocol.EffectivePriorityWeight(nextTier, *upd.PriorityWeight)
		}
	}
	if nextTier == protocol.PeerPriorityClientOnly {
		nextWeight = 0
	}
	a.priorityTier, a.priorityWeight = nextTier, nextWeight
	if upd.Permissions != nil {
		valid := ValidPerms(*upd.Permissions)
		if valid == nil {
			valid = []string{}
		}
		a.perms = valid
	}
	if upd.MaxPermissionMode != nil {
		a.maxPermissionMode = normalizeCeilingMode(*upd.MaxPermissionMode)
	}
	a.helloDirty = true
	permsCopy := append([]string(nil), a.perms...)
	maxPerm := a.maxPermissionMode
	onCfg := a.onConfigChanged
	a.mu.Unlock()
	a.pushLiveHello()
	if onCfg != nil {
		go onCfg(nextTier, nextWeight, permsCopy, maxPerm)
	}
}
func (a *Agent) pushLiveHello() {
	a.wsMu.Lock()
	wsc := a.wsActive
	a.wsMu.Unlock()
	if wsc == nil {
		return
	}
	a.mu.Lock()
	a.helloDirty = false
	a.mu.Unlock()
	hello := a.buildHelloPayload(context.Background())
	_ = wsc.writeFrame(context.Background(), FrameHello, hello)
}
func (a *Agent) SetToken(token string) {
	token = strings.TrimSpace(token)
	a.mu.Lock()
	if a.token == token {
		a.mu.Unlock()
		return
	}
	a.token = token
	select {
	case a.wakeCh <- struct{}{}:
	default:
	}
	a.mu.Unlock()
}
func (a *Agent) Configure(enabled bool, name string, perms []string) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	prevCancel, prevDone := a.loopCancel, a.loopDone
	a.loopCancel, a.loopDone, a.enabled = nil, nil, enabled
	if n := strings.TrimSpace(name); n != "" {
		a.name = n
	}
	if perms != nil {
		a.perms = ValidPerms(perms)
	}
	if prevCancel != nil {
		prevCancel()
	}
	a.mu.Unlock()
	if prevDone != nil {
		<-prevDone
	}
	if !enabled {
		a.cancelAllTasks("node agent disabled")
		a.closeActiveWS("node disabled")
		a.sendDisconnect()
		a.mu.Lock()
		a.status, a.transport, a.connected, a.errMsg = "disabled", "", false, ""
		a.mu.Unlock()
		a.notifyState()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.mu.Lock()
	if a.closed || !a.enabled {
		a.mu.Unlock()
		cancel()
		return
	}
	if a.taskBaseCtx == nil || a.taskBaseCtx.Err() != nil {
		a.taskBaseCtx, a.taskBaseCancel = context.WithCancel(context.Background())
	}
	a.status, a.connected, a.errMsg, a.loopCancel, a.loopDone = "connecting", false, "", cancel, done
	a.mu.Unlock()
	a.notifyState()
	go a.loop(ctx, done)
}
func (a *Agent) Close() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	wasEnabled := a.enabled || a.connected
	a.enabled = false
	cancel, done, taskCancel := a.loopCancel, a.loopDone, a.taskBaseCancel
	a.loopCancel, a.loopDone, a.taskBaseCancel = nil, nil, nil
	reg, ownsReg := a.harnessRegistry, a.ownsRegistry
	a.harnessRegistry, a.ownsRegistry = nil, false
	a.mu.Unlock()
	a.cancelAllTasks("node agent closed")
	if taskCancel != nil {
		taskCancel()
	}
	a.closeActiveWS("node closing")
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	if wasEnabled {
		a.sendDisconnect()
	}
	if ownsReg && reg != nil {
		reg.Close()
	}
	a.secretsMu.Lock()
	sec := a.secrets
	a.secrets = nil
	a.secretsMu.Unlock()
	if sec != nil {
		sec.Close()
	}
	a.closeDesktopInputWorkers()
	a.deskMu.Lock()
	d := a.desk
	a.desk = nil
	dp := a.deskProbe
	a.deskProbe = nil
	a.deskMu.Unlock()
	if d != nil {
		d.Close()
	}
	if dp != nil {
		dp.Close()
	}
}
func (a *Agent) desktopStatusEngine() *desktop.Engine {
	a.deskMu.Lock()
	defer a.deskMu.Unlock()
	if a.desk != nil {
		return a.desk.Default()
	}
	if a.deskProbe == nil {
		a.deskProbe = desktop.NewEngine()
	}
	return a.deskProbe
}
func (a *Agent) desktopPool() *desktop.EnginePool {
	a.deskMu.Lock()
	defer a.deskMu.Unlock()
	if a.desk == nil {
		a.desk = desktop.NewEnginePool(desktop.VirtualConfig{})
	}
	return a.desk
}
func (a *Agent) desktopEngine() *desktop.Engine { return a.desktopPool().Default() }

// PurgeIdleCaches evicts expired desktop frame/snapshot caches if a desktop
// engine pool has been initialized on this node agent.
func (a *Agent) activeVirtualScreens() []NodeVirtualScreen {
	if a == nil {
		return nil
	}
	a.deskMu.Lock()
	pool := a.desk
	a.deskMu.Unlock()
	if pool == nil {
		return nil
	}
	raw := pool.ListSlots()
	if len(raw) == 0 {
		return nil
	}
	out := make([]NodeVirtualScreen, 0, len(raw))
	for _, slot := range raw {
		if slot.PowerState != desktop.PowerRunning && slot.PowerState != desktop.PowerFrozen {
			continue
		}
		out = append(out, NodeVirtualScreen{Slot: slot.Slot, PowerState: string(slot.PowerState)})
	}
	return out
}

func (a *Agent) PurgeIdleCaches() {
	if a == nil {
		return
	}
	a.deskMu.Lock()
	pool := a.desk
	a.deskMu.Unlock()
	if pool == nil {
		return
	}
	if eng := pool.Default(); eng != nil {
		eng.PurgeIdleCaches()
	}
	for _, slot := range pool.ListSlots() {
		if eng := pool.PeekSlot(slot.Slot); eng != nil {
			eng.PurgeIdleCaches()
		}
	}
}
func (a *Agent) setState(status string, connected bool, errMsg string) {
	a.mu.Lock()
	changed := a.status != status || a.connected != connected || a.errMsg != errMsg
	a.status, a.connected, a.errMsg = status, connected, errMsg
	a.mu.Unlock()
	if changed {
		a.notifyState()
	}
}
func (a *Agent) snapshot() (name string, perms []string, token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.name, append([]string(nil), a.perms...), a.token
}
func (a *Agent) hasPerm(perm string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.perms, perm)
}
func (a *Agent) setTransport(tr string) {
	a.mu.Lock()
	a.transport = tr
	a.mu.Unlock()
}
func (a *Agent) closeActiveWS(reason string) {
	a.wsMu.Lock()
	wsc := a.wsActive
	a.wsActive = nil
	a.wsMu.Unlock()
	if wsc != nil {
		wsc.closeNormal(reason)
	}
}
func (a *Agent) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		a.runProjectSyncLoop(ctx)
	}()
	defer func() { <-syncDone }()
	if a.disableWS {
		a.runPollLoop(ctx)
		return
	}
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		wsUnsupported, statusCode, err := a.runWSOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if wsUnsupported {
			a.runPollLoop(ctx)
			return
		}
		if statusCode == http.StatusUnauthorized {
			a.setState("waiting_auth", false, "Waiting to sign in to remote peer")
			select {
			case <-time.After(2 * time.Second):
			case <-a.wakeCh:
			case <-ctx.Done():
				return
			}
			continue
		}
		if err != nil {
			a.setState("error", false, err.Error())
		} else {
			a.setState("connecting", false, "")
			backoff = 2 * time.Second
		}
		select {
		case <-time.After(backoff):
		case <-a.wakeCh:
			backoff = 2 * time.Second
		case <-ctx.Done():
			return
		}
		if err != nil && backoff < 8*time.Second {
			backoff *= 2
		}
	}
}
func (a *Agent) runPollLoop(ctx context.Context) {
	a.setTransport("poll")
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		cmd, statusCode, err := a.pollOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if statusCode == http.StatusUnauthorized {
				a.setState("waiting_auth", false, "Waiting to sign in to remote peer")
				wait := 2 * time.Second
				select {
				case <-time.After(wait):
				case <-a.wakeCh:
				case <-ctx.Done():
					return
				}
				continue
			}
			a.setState("error", false, err.Error())
			select {
			case <-time.After(backoff):
			case <-a.wakeCh:
				backoff = 2 * time.Second
			case <-ctx.Done():
				return
			}
			if backoff < 8*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 2 * time.Second
		a.setState("connected", true, "")
		if cmd != nil {
			c := *cmd
			go a.runCommand(ctx, c)
		}
	}
}
func (a *Agent) wsEndpointURL() (string, error) {
	u, err := url.Parse(a.baseURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported base URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/nodes/ws"
	return u.String(), nil
}
func (a *Agent) runWSOnce(ctx context.Context) (wsUnsupported bool, statusCode int, err error) {
	wsURL, err := a.wsEndpointURL()
	if err != nil {
		return false, 0, err
	}
	_, _, token := a.snapshot()
	hdr := http.Header{}
	if token != "" {
		hdr.Set("Authorization", "Bearer "+token)
	}
	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	rawConn, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{HTTPClient: a.client, HTTPHeader: hdr})
	dialCancel()
	if err != nil {
		code := 0
		if resp != nil {
			if code = resp.StatusCode; resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
		if code == http.StatusNotFound || code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented {
			return true, code, err
		}
		return false, code, err
	}
	defer rawConn.CloseNow()
	wsc := newWSConn(rawConn)
	a.mu.Lock()
	a.helloDirty = false
	a.mu.Unlock()
	hello := a.buildHelloPayload(ctx)
	if err := wsc.writeFrame(ctx, FrameHello, hello); err != nil {
		return false, 0, err
	}
	ackCtx, ackCancel := context.WithTimeout(ctx, wsHelloTimeout)
	ackFrame, err := wsc.readFrame(ackCtx)
	ackCancel()
	if err != nil {
		return false, 0, err
	}
	if ackFrame.Type != FrameHelloAck {
		return false, 0, fmt.Errorf("expected %s, got %s", FrameHelloAck, ackFrame.Type)
	}
	var ack WSHelloAckPayload
	if err := json.Unmarshal(ackFrame.Payload, &ack); err != nil {
		return false, 0, err
	}
	if !ack.OK {
		ack.Error = cmp.Or(ack.Error, "node registration rejected")
		return false, 0, errors.New(ack.Error)
	}
	if werr := a.flushOutboundAndActivate(ctx, wsc, wsc.writeRawFrame); werr != nil {
		return false, 0, werr
	}
	a.flushOfflineDiag(ctx, wsc)
	a.mu.Lock()
	dirty := a.helloDirty
	a.mu.Unlock()
	if dirty {
		a.pushLiveHello()
	}
	defer func() {
		a.wsMu.Lock()
		zzSet(a.wsActive == wsc, &a.wsActive, nil)
		a.wsMu.Unlock()
	}()
	a.setTransport("ws")
	a.setState("connected", true, "")
	a.onProjectSyncReconnect()
	if ack.UpdateOffer != nil {
		go a.handleHubUpdateOffer(ctx, *ack.UpdateOffer)
	}
	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()
	go func() {
		ticker := time.NewTicker(wsKeepalivePeriod)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				_ = wsc.writeFrame(connCtx, FramePing, a.buildHeartbeatPayload(connCtx, time.Now().UnixMilli()))
			}
		}
	}()
	for {
		frame, rerr := wsc.readFrame(connCtx)
		if rerr != nil {
			return false, 0, rerr
		}
		switch frame.Type {
		case FramePing:
			p, _ := unmarshalWSPingPayload(frame.Payload)
			_ = wsc.writeFrame(connCtx, FramePong, a.buildHeartbeatPayload(connCtx, p.Timestamp))
		case FramePong:
		case FrameRPCCall:
			if cmd, uerr := unmarshalCommand(frame.Payload); uerr == nil {
				go a.runWSCommand(connCtx, wsc, cmd)
			}
		case FrameAgentStart:
			var req AgentStartRequest
			if json.Unmarshal(frame.Payload, &req) == nil {
				go a.handleAgentStart(req)
			}
		case FrameAgentSend:
			var req AgentSendRequest
			if json.Unmarshal(frame.Payload, &req) == nil {
				go a.handleAgentSend(req)
			}
		case FrameAgentCancel:
			var req AgentCancelRequest
			if json.Unmarshal(frame.Payload, &req) == nil {
				a.handleAgentCancel(req)
			}
		case FrameAgentApprovalResp:
			var resp AgentApprovalResponse
			if json.Unmarshal(frame.Payload, &resp) == nil {
				a.deliverApprovalResponse(resp)
			}
		case FrameAgentQuestionResp:
			var resp AgentQuestionResponse
			if json.Unmarshal(frame.Payload, &resp) == nil {
				a.deliverQuestionResponse(resp)
			}
		case FrameProjectSyncNotify:
			var notify ProjectSyncNotifyPayload
			if json.Unmarshal(frame.Payload, &notify) == nil && strings.TrimSpace(notify.ProjectID) != "" {
				a.handleProjectSyncNotify(notify)
			}
		case FrameUpdateAvailable:
			var offer NodeUpdateOffer
			if json.Unmarshal(frame.Payload, &offer) == nil && strings.TrimSpace(offer.Version) != "" {
				go a.handleHubUpdateOffer(connCtx, offer)
			}
		case FrameDesktopVideoOpen:
			var req DesktopVideoOpenRequest
			if json.Unmarshal(frame.Payload, &req) == nil && strings.TrimSpace(req.StreamID) != "" {
				go a.serveDesktopVideoTunnel(connCtx, req)
			}
		case FrameDesktopInput:
			if req, uerr := unmarshalDesktopFastInputFrame(frame.Payload); uerr == nil {
				a.handleFastDesktopInput(connCtx, req)
			}
		case FrameNodeConfigUpdate:
			var upd NodeConfigUpdatePayload
			if json.Unmarshal(frame.Payload, &upd) == nil {
				a.applyRemoteConfigUpdate(upd)
			}
		}
	}
}
func cloneDiagFields(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
func (a *Agent) bufferOfflineDiag(entry diaglog.Entry) {
	a.wsMu.Lock()
	a.offlineDiagBuf = append(a.offlineDiagBuf, entry)
	if len(a.offlineDiagBuf) > maxOfflineDiagEntries {
		a.offlineDiagBuf = append([]diaglog.Entry(nil), a.offlineDiagBuf[len(a.offlineDiagBuf)-maxOfflineDiagEntries:]...)
	}
	a.wsMu.Unlock()
}
func (a *Agent) requeueOfflineDiagFront(entries []diaglog.Entry) {
	if len(entries) == 0 {
		return
	}
	a.wsMu.Lock()
	combined := make([]diaglog.Entry, 0, len(entries)+len(a.offlineDiagBuf))
	combined = append(combined, entries...)
	combined = append(combined, a.offlineDiagBuf...)
	if len(combined) > maxOfflineDiagEntries {
		combined = combined[len(combined)-maxOfflineDiagEntries:]
	}
	a.offlineDiagBuf = combined
	a.wsMu.Unlock()
}
func (a *Agent) flushOfflineDiag(ctx context.Context, wsc *wsConn) {
	if a == nil || wsc == nil {
		return
	}
	a.wsMu.Lock()
	if len(a.offlineDiagBuf) == 0 {
		a.wsMu.Unlock()
		return
	}
	pending := a.offlineDiagBuf
	a.offlineDiagBuf = nil
	a.wsMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := wsc.writeFrame(wctx, FrameDiagLog, DiagLogPayload{Entries: pending}); err != nil {
		a.requeueOfflineDiagFront(pending)
	}
}
func (a *Agent) emitDiag(level, category, msg string, fields map[string]string) {
	if a == nil || strings.TrimSpace(msg) == "" {
		return
	}
	lvl := diaglog.NormalizeLevel(level)
	if lvl == "warn" || lvl == "error" {
		log.Printf("[node/%s][%s] %s %v", category, lvl, msg, fields)
	}
	name, _, _ := a.snapshot()
	entry := diaglog.Entry{TS: time.Now().UTC().UnixMilli(), Level: lvl, Source: "node", SourceID: a.nodeID, SourceName: name, Category: category, Message: msg, Fields: cloneDiagFields(fields)}
	a.wsMu.Lock()
	wsc := a.wsActive
	if wsc == nil {
		a.offlineDiagBuf = append(a.offlineDiagBuf, entry)
		if len(a.offlineDiagBuf) > maxOfflineDiagEntries {
			a.offlineDiagBuf = append([]diaglog.Entry(nil), a.offlineDiagBuf[len(a.offlineDiagBuf)-maxOfflineDiagEntries:]...)
		}
		a.wsMu.Unlock()
		return
	}
	a.wsMu.Unlock()
	go func() {
		wctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := wsc.writeFrame(wctx, FrameDiagLog, DiagLogPayload{Entries: []diaglog.Entry{entry}}); err != nil {
			a.bufferOfflineDiag(entry)
		}
	}()
}
func (a *Agent) runWSCommand(parentCtx context.Context, wsc *wsConn, cmd Command) {
	timeout := time.Duration(cmd.TimeoutSec) * time.Second
	zzSet(timeout <= 0, &timeout, 60*time.Second)
	zzSet(timeout > 5*time.Minute, &timeout, 5*time.Minute)
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()
	res := a.execute(ctx, cmd)
	res.CallID, res.NodeID = cmd.CallID, a.nodeID
	_ = wsc.writeFrame(parentCtx, FrameRPCResult, res)
}
func (a *Agent) capabilities() []string {
	caps := []string{protocol.CapNodeExecEnv, protocol.CapNodeExecPlane, protocol.CapNodeBrowserProfile, protocol.CapNodeDesktopPermissions, protocol.CapNodeDesktopPower, protocol.CapNodeConfigUpdate}
	if !a.disableWS {
		if caps = append(caps, protocol.CapNodeWS); a.hasPerm(PermDesktop) {
			caps = append(caps, protocol.CapNodeDesktopV2Video)
		}
	}
	if a.hasPerm(PermAgent) {
		caps = append(caps, protocol.CapNodeAgentExec, protocol.CapNodeWorkspaces, protocol.CapNodeWorktrees, protocol.CapNodeRemoteEnv, protocol.CapNodeRemoteSetup)
	}
	if a.hasPerm(PermFiles) {
		caps = append(caps, protocol.CapNodeWorkspaces, protocol.CapNodeProjectSync)
	}
	if a.desktopStatusEngine().VirtualSupported() {
		caps = append(caps, protocol.CapNodeVirtualSlots)
	}
	if a.autoUpdate && a.nodeInstallTarget().Supported {
		caps = append(caps, protocol.CapNodeSelfUpdate)
	}
	if models, _ := a.snapshotEmbedding(); len(models) > 0 {
		caps = append(caps, protocol.CapNodeEmbedding)
	}
	return protocol.NormalizeCapabilities(caps)
}
func (a *Agent) SetEmbedProvider(p EmbedProvider) {
	a.mu.Lock()
	a.embedProvider = p
	a.mu.Unlock()
}
func (a *Agent) snapshotEmbedding() ([]string, bool) {
	a.mu.Lock()
	p := a.embedProvider
	a.mu.Unlock()
	if p == nil {
		return nil, false
	}
	models := p.InstalledModelIDs()
	if len(models) == 0 {
		return nil, false
	}
	return append([]string(nil), models...), p.IsWarm("")
}
func (a *Agent) pollOnce(ctx context.Context) (*Command, int, error) {
	name, perms, token := a.snapshot()
	prioTier, prioWeight := a.snapshotPriority()
	var harnesses []NodeHarnessInfo
	harnessesProbed := false
	if a.hasPerm(PermAgent) {
		harnesses = a.probeLocalHarnesses(ctx)
		harnessesProbed = true
	}
	a.mu.Lock()
	updSt, meshPeerID, meshListenAddrs := a.updateState, a.meshPeerID, append([]string(nil), a.meshListenAddrs...)
	a.mu.Unlock()
	target, ver := a.nodeInstallTarget(), strings.TrimSpace(a.versionOverride)
	ver = cmp.Or(ver, protocol.AppVersion)
	embedModels, embedWarm := a.snapshotEmbedding()
	payload, _ := json.Marshal(PollRequest{ID: a.nodeID, Name: name, OS: runtime.GOOS, Arch: runtime.GOARCH, Hostname: a.hostname, HomeDir: a.homeDir, PriorityTier: prioTier, PriorityWeight: prioWeight, ActiveTaskCount: len(a.activeTaskIDs()), OnBattery: a.isOnBattery(), Permissions: perms, ProtocolVersion: protocol.CurrentProtocol, Capabilities: a.capabilities(), Version: ver, InstallKind: target.Kind, SelfUpdateSupported: target.Supported, UpdateState: updSt, Harnesses: harnesses, HarnessesProbed: harnessesProbed, Workspaces: a.snapshotWorkspaces(), MeshPeerID: meshPeerID, MeshListenAddrs: meshListenAddrs, EmbeddingModels: embedModels, EmbeddingWarm: embedWarm, VirtualScreens: a.activeVirtualScreens()})
	reqCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, a.baseURL+"/api/nodes/poll", bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, resp.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode >= 300 {
		var errObj struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &errObj) == nil && errObj.Error != "" {
			return nil, resp.StatusCode, errors.New(errObj.Error)
		}
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var cmd Command
	if err := json.Unmarshal(body, &cmd); err != nil {
		return nil, resp.StatusCode, err
	}
	return &cmd, resp.StatusCode, nil
}
func (a *Agent) sendDisconnect() {
	if a.baseURL == "" {
		return
	}
	_, _, token := a.snapshot()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	payload, _ := json.Marshal(map[string]string{"id": a.nodeID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/api/nodes/disconnect", bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if resp, err := a.client.Do(req); err == nil {
		resp.Body.Close()
	}
}
func (a *Agent) runCommand(parentCtx context.Context, cmd Command) {
	timeout := time.Duration(cmd.TimeoutSec) * time.Second
	zzSet(timeout <= 0, &timeout, 60*time.Second)
	zzSet(timeout > 5*time.Minute, &timeout, 5*time.Minute)
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()
	res := a.execute(ctx, cmd)
	res.CallID, res.NodeID = cmd.CallID, a.nodeID
	_, _, token := a.snapshot()
	postCtx, postCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer postCancel()
	raw, _ := json.Marshal(res)
	req, err := http.NewRequestWithContext(postCtx, http.MethodPost, a.baseURL+"/api/nodes/result", bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if resp, err := a.client.Do(req); err == nil {
		resp.Body.Close()
	}
}
func (a *Agent) execute(ctx context.Context, cmd Command) Result {
	reqPerm, err := RequiredPermForCall(cmd.Action, cmd.Args)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	if reqPerm != "" && !a.hasPerm(reqPerm) {
		return Result{OK: false, Error: fmt.Sprintf("%q permission is not enabled on this host", PermLabel(reqPerm))}
	}
	switch cmd.Action {
	case "embed":
		return a.execEmbed(ctx, cmd.Args)
	case "exec":
		return a.execShell(ctx, cmd.Args)
	case "secret_write":
		return a.secretWrite(cmd.Args)
	case "secret_revoke":
		return a.secretRevoke(cmd.Args)
	case "file_read":
		return a.fileRead(cmd.Args)
	case "file_write":
		return a.fileWrite(cmd.Args)
	case "file_list":
		return a.fileList(cmd.Args)
	case "workspace_add":
		return a.rpcWorkspaceAdd(cmd.Args)
	case "workspace_remove":
		return a.rpcWorkspaceRemove(cmd.Args)
	case "workspace_grant_once":
		return a.rpcWorkspaceGrantOnce(cmd.Args)
	case "workspace_revoke_task":
		return a.rpcWorkspaceRevokeTask(cmd.Args)
	case "workspace_set_policy":
		return a.rpcWorkspaceSetPolicy(cmd.Args)
	case "project_probe":
		return a.rpcProjectProbe(ctx, cmd.Args)
	case "project_context":
		return a.rpcProjectContext(ctx, cmd.Args)
	case "project_attach":
		return a.rpcProjectAttach(ctx, cmd.Args)
	case "project_sync":
		return a.rpcProjectSync(ctx, cmd.Args)
	case "project_checkout":
		return a.rpcProjectCheckout(ctx, cmd.Args)
	case "worktree_prepare":
		return a.rpcWorktreePrepare(ctx, cmd.Args)
	case "worktree_checkpoint":
		return a.rpcWorktreeCheckpoint(ctx, cmd.Args)
	case "worktree_diff":
		return a.rpcWorktreeDiff(ctx, cmd.Args)
	case "worktree_land":
		return a.rpcWorktreeLand(ctx, cmd.Args)
	case "worktree_rollback":
		return a.rpcWorktreeRollback(ctx, cmd.Args)
	case "worktree_remove":
		return a.rpcWorktreeRemove(ctx, cmd.Args)
	case "worktree_ensure_target":
		return a.rpcWorktreeEnsureTarget(ctx, cmd.Args)
	case "worktree_cleanup_target":
		return a.rpcWorktreeCleanupTarget(ctx, cmd.Args)
	case "worktree_list":
		return a.rpcWorktreeList(ctx, cmd.Args)
	case "worktree_prune":
		return a.rpcWorktreePrune(ctx, cmd.Args)
	case "screenshot":
		return a.takeScreenshot(ctx, cmd.Args)
	case "osascript":
		return a.runOSAScript(ctx, cmd.Args)
	case "open":
		return a.openTarget(ctx, cmd.Args)
	case "desktop_status", "desktop_permissions", "desktop_permission_request", "desktop_windows", "desktop_focus", "desktop_frame", "desktop_thumb", "desktop_input", "desktop_stream_set_input", "desktop_setup", "desktop_power":
		return a.execDesktop(ctx, cmd.Action, cmd.Args)
	default:
		return Result{OK: false, Error: fmt.Sprintf("unsupported action %q", cmd.Action)}
	}
}
