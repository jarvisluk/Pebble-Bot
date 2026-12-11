package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const MaxBotHopDepth = 4

// ErrBotNotFound indicates that the requested bot ID is not registered in the hub.
var ErrBotNotFound = errors.New("bot not found")

// ErrRoutineNotFound indicates that the requested routine ID does not exist on the bot.
var ErrRoutineNotFound = errors.New("routine not found")

// ErrDesktopTaskBusy indicates a computer-use worker is already running on the target desktop.
var ErrDesktopTaskBusy = errors.New("desktop task already running for target")

// ErrLocalDesktopDisabled indicates local host desktop automation is turned off in settings.
var ErrLocalDesktopDisabled = errors.New("local desktop control is disabled in Settings -> Connection & Devices")

// ErrBoundDesktopOffline indicates a bot's explicitly bound desktop target is offline or unavailable.
var ErrBoundDesktopOffline = errors.New("bound desktop node is offline or desktop permission is disabled")

// ErrNodeUpgradeRequired indicates the target remote node is running an older version that lacks a required capability.
var ErrNodeUpgradeRequired = errors.New("remote node version is too old for this feature; please upgrade the node")

// ErrForbidden indicates the caller is not permitted to access another bot's private sessions.
var ErrForbidden = errors.New("forbidden")

// ErrQuestionNotFound indicates that the requested pending question does not exist or has already been settled.
var ErrQuestionNotFound = errors.New("question not found")

// ErrApprovalNotFound indicates that the requested pending approval does not exist or has already been settled.
var ErrApprovalNotFound = errors.New("approval not found")

// ErrHubClosed indicates the hub is shutting down and no longer accepts new background work.
var ErrHubClosed = errors.New("hub is shutting down")

type Event struct {
	Seq     uint64 `json:"seq,omitempty"`
	Type    string `json:"type"` // "message" | "tool_use" | "bot_status" | "bot_created" | "bot_deleted" | "task_*"
	BotID   string `json:"botId,omitempty"`
	Payload any    `json:"payload"`
}

// SSEFrame carries a pre-serialized SSE wire frame safe for lock-free sharing across subscribers.
type SSEFrame struct {
	Seq  uint64
	Wire []byte
}

const (
	SSEEventResyncRequired = "resync_required"

	ResyncReasonEpochMismatch = "epoch_mismatch"
	ResyncReasonRingEvicted   = "ring_evicted"
)

// ResyncRequiredPayload is emitted in a resync_required SSE event whenever a
// reconnecting client's cursor cannot be replayed losslessly from the current hub ring.
type ResyncRequiredPayload struct {
	Epoch     string `json:"epoch"`
	LatestSeq uint64 `json:"latestSeq"`
	Reason    string `json:"reason"`
}

// SSECursor represents a parsed SSE resume cursor from Last-Event-ID or query parameters.
// Supported wire formats are "<epoch>:<seq>" and legacy bare "<seq>".
type SSECursor struct {
	Epoch    string
	Seq      uint64
	HasEpoch bool
}

// SSEResumeResult captures the atomic replay or resync decision returned when
// subscribing to the hub SSE stream.
type SSEResumeResult struct {
	Missed       []SSEFrame
	NeedsResync  bool
	ResyncReason string
	ResyncFrame  SSEFrame
	Epoch        string
	LatestSeq    uint64
}

// FormatSSEEventID formats an SSE event id as "<epoch>:<seq>", or bare "<seq>" when epoch is empty.
func FormatSSEEventID(epoch string, seq uint64) string {
	if epoch == "" {
		return strconv.FormatUint(seq, 10)
	}
	return epoch + ":" + strconv.FormatUint(seq, 10)
}

// ParseSSECursor parses an SSE resume cursor in "<epoch>:<seq>" or legacy "<seq>" format.
func ParseSSECursor(raw string) (SSECursor, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return SSECursor{}, errors.New("empty sse cursor")
	}
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		epoch := s[:idx]
		seqStr := s[idx+1:]
		if epoch == "" || len(epoch) > 128 || seqStr == "" {
			return SSECursor{}, errors.New("invalid sse cursor")
		}
		for i := 0; i < len(epoch); i++ {
			c := epoch[i]
			if c <= 0x20 || c >= 0x7f || c == ':' {
				return SSECursor{}, errors.New("invalid sse epoch")
			}
		}
		seq, err := strconv.ParseUint(seqStr, 10, 64)
		if err != nil {
			return SSECursor{}, err
		}
		return SSECursor{Epoch: epoch, Seq: seq, HasEpoch: true}, nil
	}
	seq, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return SSECursor{}, err
	}
	return SSECursor{Seq: seq}, nil
}

func generateHubEpoch() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

func encodeSSEFrameWithID(id string, evt Event) ([]byte, error) {
	raw, err := json.Marshal(evt)
	if err != nil {
		return nil, err
	}
	n := len("event: ") + len(evt.Type) + len("\ndata: ") + len(raw) + len("\n\n")
	if id != "" {
		n += len("id: ") + len(id) + 1
	}
	buf := make([]byte, 0, n)
	if id != "" {
		buf = append(buf, "id: "...)
		buf = append(buf, id...)
		buf = append(buf, '\n')
	}
	buf = append(buf, "event: "...)
	buf = append(buf, evt.Type...)
	buf = append(buf, "\ndata: "...)
	buf = append(buf, raw...)
	buf = append(buf, '\n', '\n')
	return buf, nil
}

// EncodeSSEFrameWithEpoch encodes evt into its complete SSE wire representation
// ("id: <epoch>:<seq>\nevent: <type>\ndata: <json>\n\n", falling back to
// "id: <seq>" when epoch is empty, and omitting id when Seq == 0).
// The returned byte slice is immutable and may be written directly to any number of subscribers.
func EncodeSSEFrameWithEpoch(epoch string, evt Event) ([]byte, error) {
	id := ""
	if evt.Seq > 0 {
		id = FormatSSEEventID(epoch, evt.Seq)
	}
	return encodeSSEFrameWithID(id, evt)
}

// EncodeSSEFrame encodes evt into its complete SSE wire representation
// ("id: <seq>\nevent: <type>\ndata: <json>\n\n", omitting id when Seq == 0).
// The returned byte slice is immutable and may be written directly to any number of subscribers.
func EncodeSSEFrame(evt Event) ([]byte, error) {
	return EncodeSSEFrameWithEpoch("", evt)
}

// EncodeResyncRequiredFrame encodes a resync_required SSE control frame carrying
// the current hub epoch, latest sequence number, and resync reason.
func EncodeResyncRequiredFrame(epoch string, latestSeq uint64, reason string) ([]byte, error) {
	id := ""
	if epoch != "" {
		id = FormatSSEEventID(epoch, latestSeq)
	} else if latestSeq > 0 {
		id = strconv.FormatUint(latestSeq, 10)
	}
	return encodeSSEFrameWithID(id, Event{
		Type: SSEEventResyncRequired,
		Payload: ResyncRequiredPayload{
			Epoch:     epoch,
			LatestSeq: latestSeq,
			Reason:    reason,
		},
	})
}

type eventRingEntry struct {
	evt  Event
	wire []byte
}

type Hub struct {
	cfg           *config.HubConfig
	store         *state.Store
	messages      *state.MessageStore
	memory        *memory.Store
	mediaDir      string
	registry      *harness.Registry
	nodes         *node.Registry
	mirrors       *project.MirrorManager
	localDeskPool *desktop.EnginePool
	desktop       *desktop.Coordinator

	projectsMu               sync.Mutex
	projectMounts            map[string]*projectMountRuntime
	projectUpstreamLastFetch map[string]time.Time
	projectStandbyLastSync   time.Time
	projectSyncWake          chan struct{}
	projectPollInterval      time.Duration
	projectDebounce          time.Duration
	projectStandbyInterval   time.Duration
	standbyMirrorSyncFn      func(ctx context.Context)

	bgCtx       context.Context
	bgCancel    context.CancelCauseFunc
	bgWG        sync.WaitGroup
	dreamMu     sync.Mutex
	dreamActive map[string]bool

	lanesMu sync.RWMutex
	lanes   map[string]*botLane
	order   []string
	laneWG  sync.WaitGroup

	reloadMu      sync.Mutex
	pendingReload map[string]bool

	activeEphemeralMu sync.Mutex
	activeEphemeral   map[string]int

	isolatedCancelsMu sync.Mutex
	isolatedCancels   map[string]map[uint64]context.CancelFunc
	isolatedSeq       atomic.Uint64

	desktopTaskMu         sync.Mutex
	activeDesktopTasks    map[string]string // target -> botID
	closeBrowserSessionFn func(session string)

	desktopTargetMu      sync.Mutex
	activeDesktopTarget  string
	activeDesktopExpires time.Time
	activeDesktopTimer   *time.Timer

	schedMu            sync.RWMutex
	onSchedulesChanged func()

	subsMu         sync.Mutex
	subs           map[uint64]chan Event
	sseSubs        map[uint64]chan SSEFrame
	subSeq         atomic.Uint64
	hubEpoch       string
	eventSeq       uint64
	eventRing      []eventRingEntry
	eventRingHead  int
	eventRingCount int
	eventRingCap   int

	taskBaseCtx    context.Context
	taskBaseCancel context.CancelFunc
	taskWg         sync.WaitGroup
	tasksMu              sync.Mutex
	taskRuns             map[string]*activeTaskRun
	taskWaiters          map[string][]chan struct{}
	remoteTasks          map[string]*remoteTaskBridge
	rollingBackTasks     map[string]chan struct{}
	taskOps              map[string]string        // taskID -> exclusive op ("land" | "rollback" | "retire" | "prune")
	taskOpDone           map[string]chan struct{} // taskID -> closed when exclusive op finishes
	inFlightWorktreeDirs map[string]int           // managed dir basename -> active creator refcount
	startupGCDone        chan struct{}            // closed once initial startup worktree GC pass completes

	repoLocksMu sync.Mutex
	repoLocks   map[string]*sync.Mutex

	rippleMu            sync.Mutex
	rippleStallNotified map[string]int64

	push *push.Manager

	closeMu sync.Mutex
	closed  bool

	drainMu        sync.Mutex
	draining       bool
	drainReason    string
	drainStartedAt time.Time
	drainNotify    chan struct{}

	// hops records the bot-to-bot hop depth of each bot's in-flight turn and
	// worker tasks, plus active synchronous call edges for AB-BA cycle detection.
	hopsMu          sync.Mutex
	hops            map[string]int
	taskHops        map[string]int
	botTaskHops     map[string]map[string]int
	activeSyncCalls map[string]map[string]int

	scopedTokensMu  sync.Mutex
	scopedTokens    map[[32]byte]ScopedTokenClaims
	botScopedTokens map[string]string

	questionsMu sync.Mutex
	questions   map[string]*pendingQuestionEntry

	approvalsMu sync.Mutex
	approvals   map[string]*pendingApprovalEntry

	allowlistMu  sync.Mutex
	sessionAllow map[string]map[string]bool

	inboundAttsMu sync.Mutex
	inboundAtts   map[string]inboundAttEntry

	stageMu      sync.RWMutex
	latestStages map[string]*state.StageRef
	stageGen     map[string]uint64

	botStatsMu      sync.RWMutex
	botStats        map[string]botStatusStats
	botStatsGen     map[string]uint64
	botStatsLoading map[string]chan struct{}
	botStatsAllGen  uint64

	cacheProber       *cachewindow.Prober
	probeRunner       *hubProbeRunner
	probeJobsMu       sync.Mutex
	probeJobs         map[string]CacheProbeJob
	probeRuns         map[string]*activeHubProbe
	probeOptsOverride func() cachewindow.ProbeOptions
	nowFunc           func() time.Time
	turnRetryBackoff  atomic.Pointer[func(retryIdx int) time.Duration]
}

func New(cfg *config.HubConfig, store *state.Store, messages *state.MessageStore, reg *harness.Registry) *Hub {
	if reg == nil {
		reg = harness.NewDefaultRegistry(cfg)
	}
	deskCfg := desktop.VirtualConfig{
		Mode:                  cfg.Desktop.EffectiveMode(),
		AutoInstall:           cfg.Desktop.AutoInstall,
		Resolution:            cfg.Desktop.EffectiveResolution(),
		IdleFreeze:            time.Duration(cfg.Desktop.EffectiveIdleFreezeMinutes()) * time.Minute,
		IdleStop:              time.Duration(cfg.Desktop.EffectiveIdleStopMinutes()) * time.Minute,
		StopOnlyWhenNoWindows: cfg.Desktop.ShouldStopOnlyWhenNoWindows(),
	}
	mediaDir := filepath.Join(os.TempDir(), "pebble-media")
	localEmbedDir := filepath.Join(os.TempDir(), "pebble-local-embed")
	if store != nil && store.DBPath() != "" && store.DBPath() != ":memory:" {
		stateDir := filepath.Dir(store.DBPath())
		mediaDir = filepath.Join(stateDir, "media")
		localEmbedDir = filepath.Join(stateDir, "local-embed")
	} else if cfg != nil && cfg.StateFile != "" {
		stateDir := filepath.Dir(cfg.StateFile)
		mediaDir = filepath.Join(stateDir, "media")
		localEmbedDir = filepath.Join(stateDir, "local-embed")
	} else if cfg != nil && cfg.MessagesDir != "" {
		stateDir := filepath.Dir(cfg.MessagesDir)
		mediaDir = filepath.Join(stateDir, "media")
		localEmbedDir = filepath.Join(stateDir, "local-embed")
	} else if cfg != nil && cfg.ProjectRoot != "" {
		localEmbedDir = filepath.Join(cfg.ProjectRoot, "state", "local-embed")
	}
	bgCtx, bgCancel := context.WithCancelCause(context.Background())
	var memStore *memory.Store
	if wsDir := resolveWorkspacesDir(cfg); wsDir != "" {
		if ms, err := memory.NewStore(wsDir, store, buildMemoryEngineConfig(cfg.Memory, localEmbedDir)); err == nil {
			memStore = ms
		}
	}
	taskBaseCtx, taskBaseCancel := context.WithCancel(context.Background())
	h := &Hub{
		cfg:                cfg,
		store:              store,
		messages:           messages,
		memory:             memStore,
		mediaDir:           mediaDir,
		registry:           reg,
		localDeskPool:      desktop.NewEnginePool(deskCfg),
		bgCtx:              bgCtx,
		bgCancel:           bgCancel,
		dreamActive:        make(map[string]bool),
		lanes:              make(map[string]*botLane, len(cfg.Bots)),
		order:              make([]string, 0, len(cfg.Bots)),
		pendingReload:      make(map[string]bool),
		activeEphemeral:    make(map[string]int),
		isolatedCancels:    make(map[string]map[uint64]context.CancelFunc),
		activeDesktopTasks: make(map[string]string),
		subs:               make(map[uint64]chan Event),
		sseSubs:            make(map[uint64]chan SSEFrame),
		hubEpoch:           generateHubEpoch(),
		eventRingCap:       2048,
		taskBaseCtx:              taskBaseCtx,
		taskBaseCancel:           taskBaseCancel,
		projectMounts:            make(map[string]*projectMountRuntime),
		projectUpstreamLastFetch: make(map[string]time.Time),
		projectSyncWake:          make(chan struct{}, 1),
		taskRuns:                 make(map[string]*activeTaskRun),
		taskWaiters:              make(map[string][]chan struct{}),
		remoteTasks:              make(map[string]*remoteTaskBridge),
		rollingBackTasks:         make(map[string]chan struct{}),
		taskOps:                  make(map[string]string),
		taskOpDone:               make(map[string]chan struct{}),
		inFlightWorktreeDirs:     make(map[string]int),
		startupGCDone:            make(chan struct{}),
		repoLocks:                make(map[string]*sync.Mutex),
		rippleStallNotified: make(map[string]int64),
		hops:               make(map[string]int),
		taskHops:           make(map[string]int),
		botTaskHops:        make(map[string]map[string]int),
		activeSyncCalls:    make(map[string]map[string]int),
		scopedTokens:       make(map[[32]byte]ScopedTokenClaims),
		botScopedTokens:    make(map[string]string),
		questions:          make(map[string]*pendingQuestionEntry),
		approvals:          make(map[string]*pendingApprovalEntry),
		sessionAllow:       make(map[string]map[string]bool),
		inboundAtts:        make(map[string]inboundAttEntry),
		latestStages:       make(map[string]*state.StageRef),
		stageGen:           make(map[string]uint64),
		botStats:           make(map[string]botStatusStats),
		botStatsGen:        make(map[string]uint64),
		botStatsLoading:    make(map[string]chan struct{}),
		probeJobs:          make(map[string]CacheProbeJob),
		probeRuns:          make(map[string]*activeHubProbe),
		push:               push.NewManager(cfg, store),
		drainNotify:        make(chan struct{}, 1),
	}
	h.mirrors = project.NewMirrorManagerFromStateDir(h.stateDir())
	h.probeRunner = newHubProbeRunner(h)
	h.cacheProber = cachewindow.NewProber(h.probeRunner)
	if h.memory != nil && h.memory.LocalLlama() != nil {
		h.memory.LocalLlama().SetOnChange(func(st memory.LocalEmbedStatus) {
			h.broadcast(Event{
				Type:    "local_embed_status",
				Payload: st,
			})
		})
	}
	if store != nil {
		_, _ = store.SettleInterruptedTasks("interrupted by hub restart")
		_, _ = store.RecoverInFlightDeliveries()
	}
	h.nodes = node.NewRegistry(func() {
		h.reconcileActiveDesktopTarget()
		h.broadcast(Event{
			Type:    "nodes_changed",
			Payload: map[string]any{"nodes": h.nodes.List()},
		})
	})
	h.nodes.SetLifecycleHooks(node.NodeLifecycleHooks{
		OnNodeReconnected:   h.handleRemoteNodeReconnected,
		OnNodeOffline:       h.handleRemoteNodeOffline,
		OnProjectSyncPushed: h.handleProjectSyncPushed,
	})
	h.desktop = desktop.NewCoordinator(
		func(st desktop.ScreenState) {
			h.broadcast(Event{Type: "desktop", Payload: st})
		},
		func(items []desktop.TakeoverRequest) {
			h.broadcast(Event{Type: "takeover", Payload: map[string]any{"items": items}})
			h.notifyDrainState()
		},
	)
	h.localDeskPool.SetHasTakeover(func(target string) bool {
		t := desktop.NormalizeTarget(target)
		for _, item := range h.desktop.ListTakeovers() {
			if desktop.NormalizeTarget(item.Target) == t {
				return true
			}
		}
		return false
	})
	for i := range cfg.Bots {
		h.startLaneLocked(cfg.Bots[i])
		h.syncBotWorkspaceTokenLocked(&cfg.Bots[i])
	}
	h.startRippleWatchdog()
	h.startPendingDeliveryRecovery()
	h.startWorktreeGC()
	h.startProjectSyncLoops()
	return h
}

func (h *Hub) repoMutex(repoRoot string) *sync.Mutex {
	key := evalCleanPath(repoRoot)
	h.repoLocksMu.Lock()
	defer h.repoLocksMu.Unlock()
	if h.repoLocks == nil {
		h.repoLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := h.repoLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		h.repoLocks[key] = mu
	}
	return mu
}

// lockRepos acquires per-canonical-repo mutexes in deterministic sorted order to prevent AB-BA deadlocks.
func (h *Hub) lockRepos(paths ...string) func() {
	seen := make(map[string]bool, len(paths))
	keys := make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		k := evalCleanPath(p)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return func() {}
	}
	sort.Strings(keys)
	mus := make([]*sync.Mutex, 0, len(keys))
	for _, k := range keys {
		mu := h.repoMutex(k)
		mu.Lock()
		mus = append(mus, mu)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(mus) - 1; i >= 0; i-- {
				mus[i].Unlock()
			}
		})
	}
}

// TurnContext returns a hub-scoped context for bot turns decoupled from
// transient caller connections (such as HTTP client timeouts or disconnects).
// Turns using this context are cancelled on explicit Interrupt/Reset/Delete,
// bot TimeoutSec, or hub shutdown.
func (h *Hub) TurnContext() context.Context {
	if h == nil || h.bgCtx == nil {
		return context.Background()
	}
	return h.bgCtx
}

func (h *Hub) tryAddBG() bool {
	if h == nil {
		return false
	}
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	if h.closed {
		return false
	}
	h.bgWG.Add(1)
	return true
}

func (h *Hub) tryAddTask() bool {
	if h == nil {
		return false
	}
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	if h.closed {
		return false
	}
	h.taskWg.Add(1)
	return true
}

// GoBackground runs fn in a tracked background goroutine if the hub is not
// closed. Returns false when the hub is shutting down or already closed.
func (h *Hub) GoBackground(fn func()) bool {
	if !h.tryAddBG() {
		return false
	}
	go func() {
		defer h.bgWG.Done()
		fn()
	}()
	return true
}

func (h *Hub) cancelAllIsolated() {
	h.isolatedCancelsMu.Lock()
	var cancels []context.CancelFunc
	for botID, m := range h.isolatedCancels {
		for _, fn := range m {
			cancels = append(cancels, fn)
		}
		delete(h.isolatedCancels, botID)
	}
	h.isolatedCancelsMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func (h *Hub) Close() {
	h.closeMu.Lock()
	if h.closed {
		h.closeMu.Unlock()
		return
	}
	h.closed = true
	bgCancel := h.bgCancel
	taskBaseCancel := h.taskBaseCancel
	h.closeMu.Unlock()

	if bgCancel != nil {
		bgCancel(errTurnHubShutdown)
	}
	if taskBaseCancel != nil {
		taskBaseCancel()
	}
	h.cancelAllCacheProbes()

	h.lanesMu.RLock()
	lanes := make([]*botLane, 0, len(h.order))
	botIDs := make([]string, 0, len(h.order))
	for _, id := range h.order {
		lanes = append(lanes, h.lanes[id])
		botIDs = append(botIDs, id)
	}
	h.lanesMu.RUnlock()

	// Cancel all in-flight lanes, isolated runs, approvals, questions, and takeovers
	// BEFORE waiting on <-lane.stopped so turns blocked on interactive prompts or
	// taskBaseCtx wake turns cannot deadlock shutdown.
	for _, lane := range lanes {
		lane.beginStop(errTurnHubShutdown)
	}
	h.cancelAllIsolated()
	h.CancelApprovalsByBot("")
	h.CancelQuestionsByBot("")
	if h.desktop != nil {
		seenBots := make(map[string]bool, len(botIDs))
		for _, id := range botIDs {
			seenBots[id] = true
			h.desktop.CancelTakeoversByBot(id)
		}
		for _, item := range h.desktop.ListTakeovers() {
			if item.BotID != "" && !seenBots[item.BotID] {
				seenBots[item.BotID] = true
				h.desktop.CancelTakeoversByBot(item.BotID)
			}
		}
	}

	for _, lane := range lanes {
		lane.waitStopped()
	}
	h.laneWG.Wait()
	h.taskWg.Wait()
	h.bgWG.Wait()
	h.desktopTargetMu.Lock()
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
		h.activeDesktopTimer = nil
	}
	h.desktopTargetMu.Unlock()
	h.localDeskPool.Close()
	h.registry.Close()
	if h.push != nil {
		h.push.Close()
	}
	if h.memory != nil {
		h.memory.Close()
	}
	if h.store != nil {
		_ = h.store.Close()
	}
}

func (h *Hub) Config() *config.HubConfig {
	return h.cfg
}

func (h *Hub) Nodes() *node.Registry {
	return h.nodes
}

func (h *Hub) Store() *state.Store {
	return h.store
}

func (h *Hub) LocalDesktop() *desktop.Engine {
	if h.localDeskPool == nil {
		return nil
	}
	return h.localDeskPool.Default()
}

func (h *Hub) LocalDesktopPool() *desktop.EnginePool {
	return h.localDeskPool
}

func (h *Hub) Desktop() *desktop.Coordinator {
	return h.desktop
}

func (h *Hub) syncBotWorkspaceTokenLocked(bot *config.BotConfig) {
	if h == nil || h.cfg == nil || bot == nil || strings.TrimSpace(bot.Workspace) == "" {
		return
	}
	if info, err := os.Stat(bot.Workspace); err != nil || !info.IsDir() {
		return
	}
	// Only refresh existing managed workspace files on startup so bare test repos
	// or unprovisioned directories passed to hub.New are not dirtied with new files.
	ctxPath := filepath.Join(bot.Workspace, config.WorkspaceContextDir, config.WorkspaceContextFile)
	if _, err := os.Stat(ctxPath); err == nil {
		_ = config.EnsureWorkspaceContext(bot, h.cfg)
	}
	ocPath := filepath.Join(bot.Workspace, "opencode.json")
	if _, err := os.Stat(ocPath); err == nil {
		_ = config.EnsureOpenCodeMCPConfig(bot, h.cfg, h.GetOrIssueBotToken(bot.ID))
	}
}

// SetAPIToken updates the in-memory API token, rotates all per-bot scoped
// tokens, and re-syncs workspace MCP configs with the rotated bot-scoped
// pbl_s_ tokens (never writing the master apiToken into bot workspaces).
func (h *Hub) SetAPIToken(token string) {
	h.lanesMu.Lock()
	defer h.lanesMu.Unlock()
	h.cfg.HTTP.APIToken = token
	for i := range h.cfg.Bots {
		newTok := h.RotateBotToken(h.cfg.Bots[i].ID)
		_ = config.EnsureWorkspaceWithToken(&h.cfg.Bots[i], h.cfg, "", newTok)
	}
}

func (h *Hub) Subscribe() (uint64, <-chan Event) {
	id, ch, _ := h.SubscribeSince(0, false)
	return id, ch
}

// SubscribeSince registers an event subscriber and, when replay is true, atomically
// snapshots buffered events with Seq > since before live delivery resumes.
func (h *Hub) SubscribeSince(since uint64, replay bool) (uint64, <-chan Event, []Event) {
	id := h.subSeq.Add(1)
	ch := make(chan Event, 128)
	h.subsMu.Lock()
	var missed []Event
	if replay && h.eventRingCount > 0 {
		n := h.eventRingCount
		ringLen := len(h.eventRing)
		start := sort.Search(n, func(i int) bool {
			return h.eventRing[(h.eventRingHead+i)%ringLen].evt.Seq > since
		})
		if start < n {
			missed = make([]Event, 0, n-start)
			for i := start; i < n; i++ {
				missed = append(missed, h.eventRing[(h.eventRingHead+i)%ringLen].evt)
			}
		}
	}
	h.subs[id] = ch
	h.subsMu.Unlock()
	return id, ch, missed
}

// Epoch returns this hub process's unique SSE epoch identifier.
// It rotates on every Hub instance creation so reconnecting clients can detect restarts.
func (h *Hub) Epoch() string {
	if h == nil {
		return ""
	}
	return h.hubEpoch
}

func (h *Hub) collectMissedSSELocked(since uint64) []SSEFrame {
	if h.eventRingCount <= 0 {
		return nil
	}
	n := h.eventRingCount
	ringLen := len(h.eventRing)
	start := sort.Search(n, func(i int) bool {
		return h.eventRing[(h.eventRingHead+i)%ringLen].evt.Seq > since
	})
	if start >= n {
		return nil
	}
	missed := make([]SSEFrame, 0, n-start)
	for i := start; i < n; i++ {
		entry := &h.eventRing[(h.eventRingHead+i)%ringLen]
		if entry.wire == nil {
			wire, err := EncodeSSEFrameWithEpoch(h.hubEpoch, entry.evt)
			if err != nil {
				continue
			}
			entry.wire = wire
		}
		missed = append(missed, SSEFrame{
			Seq:  entry.evt.Seq,
			Wire: entry.wire,
		})
	}
	return missed
}

// SubscribeSSESince registers an SSE subscriber that receives pre-serialized wire frames.
// When replay is true, buffered events with Seq > since are returned as pre-encoded frames
// atomically before live delivery begins, caching encoded bytes in the replay ring so
// reconnect storms never re-marshal JSON per subscriber.
func (h *Hub) SubscribeSSESince(since uint64, replay bool) (uint64, <-chan SSEFrame, []SSEFrame) {
	id := h.subSeq.Add(1)
	ch := make(chan SSEFrame, 128)
	h.subsMu.Lock()
	var missed []SSEFrame
	if replay {
		missed = h.collectMissedSSELocked(since)
	}
	if h.sseSubs == nil {
		h.sseSubs = make(map[uint64]chan SSEFrame)
	}
	h.sseSubs[id] = ch
	h.subsMu.Unlock()
	return id, ch, missed
}

// SubscribeSSEWithResume registers an SSE subscriber and atomically evaluates
// lastEventID ("<epoch>:<seq>" or legacy "<seq>") against the hub epoch and replay ring
// before live delivery begins. Empty lastEventID represents a fresh connection and
// neither replays buffered events nor requests a resync.
func (h *Hub) SubscribeSSEWithResume(lastEventID string) (uint64, <-chan SSEFrame, SSEResumeResult) {
	id := h.subSeq.Add(1)
	ch := make(chan SSEFrame, 128)
	h.subsMu.Lock()
	res := SSEResumeResult{
		Epoch:     h.hubEpoch,
		LatestSeq: h.eventSeq,
	}
	if raw := strings.TrimSpace(lastEventID); raw != "" {
		cursor, err := ParseSSECursor(raw)
		switch {
		case err != nil:
			res.NeedsResync = true
			res.ResyncReason = ResyncReasonEpochMismatch
		case cursor.HasEpoch && cursor.Epoch != h.hubEpoch:
			res.NeedsResync = true
			res.ResyncReason = ResyncReasonEpochMismatch
		case cursor.Seq > h.eventSeq:
			res.NeedsResync = true
			res.ResyncReason = ResyncReasonEpochMismatch
		case cursor.Seq < h.eventSeq:
			if h.eventRingCount == 0 {
				res.NeedsResync = true
				res.ResyncReason = ResyncReasonRingEvicted
			} else {
				oldestSeq := h.eventRing[h.eventRingHead].evt.Seq
				if oldestSeq > 1 && cursor.Seq < oldestSeq-1 {
					res.NeedsResync = true
					res.ResyncReason = ResyncReasonRingEvicted
				} else {
					res.Missed = h.collectMissedSSELocked(cursor.Seq)
				}
			}
		}
		if res.NeedsResync {
			if wire, encErr := EncodeResyncRequiredFrame(h.hubEpoch, h.eventSeq, res.ResyncReason); encErr == nil {
				res.ResyncFrame = SSEFrame{
					Seq:  h.eventSeq,
					Wire: wire,
				}
			}
		}
	}
	if h.sseSubs == nil {
		h.sseSubs = make(map[uint64]chan SSEFrame)
	}
	h.sseSubs[id] = ch
	h.subsMu.Unlock()
	return id, ch, res
}

func (h *Hub) Unsubscribe(id uint64) {
	h.subsMu.Lock()
	if ch, ok := h.subs[id]; ok {
		delete(h.subs, id)
		close(ch)
	}
	if ch, ok := h.sseSubs[id]; ok {
		delete(h.sseSubs, id)
		close(ch)
	}
	h.subsMu.Unlock()
}

func (h *Hub) broadcast(evt Event) {
	h.subsMu.Lock()
	h.eventSeq++
	evt.Seq = h.eventSeq
	var wire []byte
	if len(h.sseSubs) > 0 {
		if encoded, err := EncodeSSEFrameWithEpoch(h.hubEpoch, evt); err == nil {
			wire = encoded
		}
	}
	if h.eventRingCap > 0 {
		entry := eventRingEntry{evt: evt, wire: wire}
		if len(h.eventRing) < h.eventRingCap {
			h.eventRing = append(h.eventRing, entry)
			h.eventRingCount = len(h.eventRing)
		} else {
			h.eventRing[h.eventRingHead] = entry
			h.eventRingHead = (h.eventRingHead + 1) % h.eventRingCap
			h.eventRingCount = h.eventRingCap
		}
	}
	for _, ch := range h.subs {
		select {
		case ch <- evt:
		default:
			// Drop if a slow subscriber lags behind.
		}
	}
	if len(wire) > 0 {
		frame := SSEFrame{Seq: evt.Seq, Wire: wire}
		for _, ch := range h.sseSubs {
			select {
			case ch <- frame:
			default:
				// Drop if a slow web client lags behind.
			}
		}
	}
	h.subsMu.Unlock()
	if h.push != nil {
		h.push.EnqueueEvent(evt.Type, evt.BotID, evt.Payload)
	}
}

func (h *Hub) BroadcastUpdateStatus(payload any) {
	h.broadcast(Event{
		Type:    "update_status",
		Payload: payload,
	})
}

// BroadcastEvent emits a server-side SSE event to all connected clients.
func (h *Hub) BroadcastEvent(eventType, botID string, payload any) {
	if h == nil || eventType == "" {
		return
	}
	h.broadcast(Event{
		Type:    eventType,
		BotID:   botID,
		Payload: payload,
	})
}

// HostID returns this hub's stable host identifier (persisted in SQLite when available).
func (h *Hub) HostID() string {
	fallback, _ := os.Hostname()
	if fallback == "" {
		fallback = "pebble"
	}
	if h != nil && h.store != nil {
		return h.store.GetOrCreateHostID(fallback)
	}
	return fallback
}

func (h *Hub) PushStatus() push.Status {
	if h.push == nil {
		return push.Status{Mode: "disabled"}
	}
	return h.push.Status()
}

func (h *Hub) UpsertPushDevice(d state.PushDevice) error {
	if h.store == nil {
		return errors.New("state store unavailable")
	}
	return h.store.UpsertPushDevice(d)
}

func (h *Hub) SetPushActivityToken(deviceID, activityKey, token string) error {
	if h.store == nil {
		return errors.New("state store unavailable")
	}
	return h.store.SetPushActivityToken(deviceID, activityKey, token)
}

func (h *Hub) DeletePushDevice(deviceID string) error {
	if h.store == nil {
		return errors.New("state store unavailable")
	}
	return h.store.DeletePushDevice(deviceID)
}

// SetOnSchedulesChanged registers a callback invoked whenever bots or routines change.
func (h *Hub) SetOnSchedulesChanged(fn func()) {
	h.schedMu.Lock()
	h.onSchedulesChanged = fn
	h.schedMu.Unlock()
}

func (h *Hub) notifySchedulesChanged() {
	h.schedMu.RLock()
	fn := h.onSchedulesChanged
	h.schedMu.RUnlock()
	if fn != nil {
		fn()
	}
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
