package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/durable"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/push"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/state"
	"bot-hub/internal/terminal"
	"bot-hub/internal/update"
	"bot-hub/internal/vault"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
	"log"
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

var ErrBotNotFound = errors.New("bot not found")
var ErrRoutineNotFound = errors.New("routine not found")
var ErrDesktopTaskBusy = errors.New("desktop task already running for target")
var ErrLocalDesktopDisabled = errors.New("local desktop control is disabled; call send_card(kind='settings') so the user can enable it (or inspect available remote nodes with `pebble node list`)")
var ErrBoundDesktopOffline = errors.New("desktop target is offline or peer control permission is disabled; check Mesh host status and allowPeerView/allowPeerControl permissions, then call send_card(kind='settings') or send_card(kind='choice') to let the user reconnect or switch targets")
var ErrNodeUpgradeRequired = errors.New("remote node version is too old for this feature; please upgrade the node")
var ErrDesktopModelNotConfigured = errors.New("desktopModel is not configured; inspect models with `pebble settings models` and ask the user to confirm one with `send_card`")
var ErrCardNotFound = errors.New("interactive card not found")
var ErrCardAlreadyResolved = errors.New("interactive card is already resolved")
var ErrForbidden = errors.New("forbidden")
var ErrQuestionNotFound = errors.New("question not found")
var ErrApprovalNotFound = errors.New("approval not found")
var ErrHubClosed = errors.New("hub is shutting down")

type Event struct {
	Seq     uint64 `json:"seq,omitempty"`
	Type    string `json:"type"`
	BotID   string `json:"botId,omitempty"`
	Payload any    `json:"payload"`
}
type SSEFrame struct {
	Seq  uint64
	Wire []byte
}

const SSEEventResyncRequired, ResyncReasonEpochMismatch, ResyncReasonRingEvicted, ResyncReasonSlowConsumer, defaultSSESubCap = "resync_required", "epoch_mismatch", "ring_evicted", "slow_consumer", 256

type ResyncRequiredPayload struct {
	Epoch     string `json:"epoch"`
	LatestSeq uint64 `json:"latestSeq"`
	Reason    string `json:"reason"`
}
type SSECursor struct {
	Epoch    string
	Seq      uint64
	HasEpoch bool
}
type SSEResumeResult struct {
	Missed       []SSEFrame
	NeedsResync  bool
	ResyncReason string
	ResyncFrame  SSEFrame
	Epoch        string
	LatestSeq    uint64
	Dropped      <-chan struct{}
}
type sseSubscription struct {
	ch     chan SSEFrame
	dropCh chan struct{}
}

func FormatSSEEventID(epoch string, seq uint64) string {
	if epoch == "" {
		return strconv.FormatUint(seq, 10)
	}
	return epoch + ":" + strconv.FormatUint(seq, 10)
}
func ParseSSECursor(raw string) (SSECursor, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return SSECursor{}, errors.New("empty sse cursor")
	}
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		epoch, seqStr := s[:idx], s[idx+1:]
		if epoch == "" || len(epoch) > 128 || seqStr == "" {
			return SSECursor{}, errors.New("invalid sse cursor")
		}
		for i := 0; i < len(epoch); i++ {
			if c := epoch[i]; c <= 0x20 || c >= 0x7f || c == ':' {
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
func preMarshalEventSuffix(evt Event) ([]byte, error) {
	if out, ok := appendEventSuffixFast(make([]byte, 0, 256), evt); ok {
		return out, nil
	}
	evt.Seq = 0
	raw, err := json.Marshal(evt)
	if err != nil {
		return nil, err
	}
	if len(raw) < 2 || raw[0] != '{' {
		return nil, errors.New("unexpected marshaled event json")
	}
	return raw[1:], nil
}
func preMarshalEventSuffixPooled(evt Event) ([]byte, *[]byte, error) {
	bp := sseSuffixBufPool.Get().(*[]byte)
	if out, ok := appendEventSuffixFast((*bp)[:0], evt); ok {
		*bp = out
		return out, bp, nil
	}
	*bp = (*bp)[:0]
	sseSuffixBufPool.Put(bp)
	evt.Seq = 0
	raw, err := json.Marshal(evt)
	if err != nil {
		return nil, nil, err
	}
	if len(raw) < 2 || raw[0] != '{' {
		return nil, nil, errors.New("unexpected marshaled event json")
	}
	return raw[1:], nil, nil
}
func buildSSEFrameFromSuffix(epoch string, seq uint64, evtType string, bodySuffix []byte) []byte {
	var seqBuf [20]byte
	seqBytes := strconv.AppendUint(seqBuf[:0], seq, 10)
	idLen := len(seqBytes)
	if epoch != "" {
		idLen += len(epoch) + 1
	}
	n := len("id: ") + idLen + len("\nevent: ") + len(evtType) + len("\ndata: {\"seq\":,") + len(seqBytes) + len(bodySuffix) + len("\n\n")
	buf := make([]byte, 0, n)
	if buf = append(buf, "id: "...); epoch != "" {
		buf = append(buf, epoch...)
		buf = append(buf, ':')
	}
	buf = append(buf, seqBytes...)
	buf = append(buf, "\nevent: "...)
	buf = append(buf, evtType...)
	buf = append(buf, "\ndata: {\"seq\":"...)
	buf = append(buf, seqBytes...)
	buf = append(buf, ',')
	buf = append(buf, bodySuffix...)
	buf = append(buf, '\n', '\n')
	return buf
}
func buildSSEFrameWithIDFromSuffix(id, evtType string, bodySuffix []byte) []byte {
	n := len("event: ") + len(evtType) + len("\ndata: {") + len(bodySuffix) + len("\n\n")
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
	buf = append(buf, evtType...)
	buf = append(buf, "\ndata: {"...)
	buf = append(buf, bodySuffix...)
	buf = append(buf, '\n', '\n')
	return buf
}
func EncodeSSEFrameWithEpoch(epoch string, evt Event) ([]byte, error) {
	bp := sseSuffixBufPool.Get().(*[]byte)
	if suffix, ok := appendEventSuffixFast((*bp)[:0], evt); ok {
		*bp = suffix
		var wire []byte
		if evt.Seq > 0 {
			wire = buildSSEFrameFromSuffix(epoch, evt.Seq, evt.Type, suffix)
		} else {
			wire = buildSSEFrameWithIDFromSuffix("", evt.Type, suffix)
		}
		if cap(*bp) <= 64*1024 {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		return wire, nil
	}
	*bp = (*bp)[:0]
	sseSuffixBufPool.Put(bp)
	id := ""
	if evt.Seq > 0 {
		id = FormatSSEEventID(epoch, evt.Seq)
	}
	return encodeSSEFrameWithID(id, evt)
}
func EncodeSSEFrame(evt Event) ([]byte, error) { return EncodeSSEFrameWithEpoch("", evt) }
func EncodeResyncRequiredFrame(epoch string, latestSeq uint64, reason string) ([]byte, error) {
	var idBuf [160]byte
	var id string
	if epoch != "" {
		b := append(idBuf[:0], epoch...)
		b = append(b, ':')
		b = strconv.AppendUint(b, latestSeq, 10)
		id = string(b)
	} else if latestSeq > 0 {
		id = strconv.FormatUint(latestSeq, 10)
	}
	bp := sseSuffixBufPool.Get().(*[]byte)
	suffix, ok := appendEventSuffixFast((*bp)[:0], Event{Type: SSEEventResyncRequired, Payload: ResyncRequiredPayload{Epoch: epoch, LatestSeq: latestSeq, Reason: reason}})
	if ok {
		*bp = suffix
		n := len("event: ") + len(SSEEventResyncRequired) + len("\ndata: {") + len(suffix) + len("\n\n")
		if id != "" {
			n += len("id: ") + len(id) + 1
		}
		wire := make([]byte, 0, n)
		if id != "" {
			wire = append(wire, "id: "...)
			wire = append(wire, id...)
			wire = append(wire, '\n')
		}
		wire = append(wire, "event: "...)
		wire = append(wire, SSEEventResyncRequired...)
		wire = append(wire, "\ndata: {"...)
		wire = append(wire, suffix...)
		wire = append(wire, '\n', '\n')
		if cap(*bp) <= 64*1024 {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		return wire, nil
	}
	*bp = (*bp)[:0]
	sseSuffixBufPool.Put(bp)
	return encodeSSEFrameWithID(id, Event{Type: SSEEventResyncRequired, Payload: ResyncRequiredPayload{Epoch: epoch, LatestSeq: latestSeq, Reason: reason}})
}

type eventRingEntry struct {
	evt  Event
	wire []byte
}
type Hub struct {
	cfg                                                          *config.HubConfig
	store                                                        *state.Store
	messages                                                     *state.MessageStore
	memory                                                       *memory.Store
	localWhisper                                                 *LocalWhisperManager
	mediaDir                                                     string
	registry                                                     *harness.Registry
	nodes                                                        *node.Registry
	mirrors                                                      *project.MirrorManager
	localDeskCfg                                                 desktop.VirtualConfig
	localDeskMu                                                  sync.Mutex
	localDeskPool                                                *desktop.EnginePool
	localDeskProbe                                               *desktop.Engine
	localDeskClosed                                              bool
	desktop                                                      *desktop.Coordinator
	takeoverCardsMu                                              sync.Mutex
	activeTakeoverCards                                          map[string]*activeTakeoverCard
	settledTakeoverCards                                         map[string]takeoverCardResolution
	remoteTakeoverHookMu                                         sync.RWMutex
	remoteTakeoverHook                                           func(ctx context.Context, originHost, takeoverID string, cancelled bool, note string) error
	terminalsOnce                                                sync.Once
	terminals                                                    *terminal.Manager
	remoteTerminalMu                                             sync.RWMutex
	remoteTerminalHook                                           func(ctx context.Context, botID string, req CreateTerminalRequest) (*terminal.OpenResult, error)
	projectsMu                                                   sync.Mutex
	projectMounts                                                map[string]*projectMountRuntime
	batchBaseRefs                                                map[string]string
	meshPeerWorkspaces                                           map[string]meshPeerWorkspaceState
	handoffPeerBreakers                                          map[string]*handoffPeerBreakerState
	tempWorkspaceGrantsMu                                        sync.RWMutex
	tempWorkspaceGrants                                          []*hubTempWorkspaceGrant
	taskTempGrantTargetsMu                                       sync.Mutex
	taskTempGrantTargets                                         map[string]map[string]struct{}
	remoteWorkspaceHookMu                                        sync.RWMutex
	remoteWorkspaceAddHook                                       func(ctx context.Context, deviceID, path, name string) error
	remoteWorkspaceGrantOnceHook                                 func(ctx context.Context, deviceID string, req TempWorkspaceGrantRequest) error
	projectUpstreamState                                         map[string]*projectUpstreamSyncState
	projectDivergenceFingerprints                                map[string]string
	projectDivergenceStates                                      map[string]ProjectDivergedEvent
	projectStandbyLastSync                                       time.Time
	projectStandbyInFlight                                       bool
	projectTmpCleanLastAt                                        time.Time
	projectSyncWake                                              chan struct{}
	projectPollInterval, projectDebounce, projectStandbyInterval time.Duration
	standbyMirrorSyncFn                                          func(ctx context.Context)
	peerMirrorPushFn                                             func(ctx context.Context, projectID, refNamespace, sourceNodeID string)
	projectPeerPushInFlight                                      map[string]bool
	projectPeerPushPending                                       map[string]peerMirrorPushReq
	staleMirrorSyncs                                             staleMirrorSyncTracker
	push413Backoffs                                              push413BackoffTracker
	mirrorDigestCaches                                           mirrorDigestCache
	bgCtx                                                        context.Context
	bgCancel                                                     context.CancelCauseFunc
	bgWG                                                         sync.WaitGroup
	bgModelSem                                                   chan struct{}
	dreamMu                                                      sync.Mutex
	dreamActive                                                  map[string]bool
	electionVetoReason                                           atomic.Pointer[string]
	lanesMu                                                      sync.RWMutex
	lanes                                                        map[string]*botLane
	order                                                        []string
	deviceTokensGen                                              uint64
	laneWG                                                       sync.WaitGroup
	reloadMu                                                     sync.Mutex
	pendingReload                                                map[string]bool
	cmdCacheMu                                                   sync.RWMutex
	cmdCache                                                     map[string]botCommandsCacheEntry
	activeEphemeralMu                                            sync.Mutex
	activeEphemeral                                              map[string]int
	isolatedCancelsMu                                            sync.Mutex
	isolatedCancels                                              map[string]map[uint64]context.CancelFunc
	isolatedSeq                                                  atomic.Uint64
	desktopTaskMu                                                sync.Mutex
	activeDesktopTasks                                           map[string]string
	trackedBrowserMu                                             sync.Mutex
	trackedBrowserSessions                                       map[string]struct{}
	closeBrowserSessionFn                                        func(session string)
	closeRemoteBrowserSessionFn                                  func(deviceID, session string)
	desktopTargetMu                                              sync.Mutex
	activeDesktopTarget                                          string
	activeDesktopExpires                                         time.Time
	activeDesktopTimer                                           *time.Timer
	schedMu                                                      sync.RWMutex
	onSchedulesChanged                                           func()
	routineRunNowFn                                              func(ctx context.Context, botID, routineID string) error
	syncHookMu                                                   sync.RWMutex
	onLocalSyncChange                                            func(kind, msgID string)
	onMeshEventSync                                              func(peer mesh.PeerID, stats eventlog.ReconcileStats)
	onLocalLiveEvent                                             func(evt Event)
	internalWarmWakeForwarder                                    InternalWarmWakeForwarder
	postExecSyncMu                                               sync.RWMutex
	onPostExecSync                                               func(botID string)
	runtimeBootstrapOnce                                         sync.Once
	runtimeBootstrapMgr                                          *runtimeenv.BootstrapManager
	workloadMu                                                   sync.RWMutex
	workloadLeases                                               map[string]WorkloadLease
	remoteLiveMu                                                 sync.RWMutex
	remoteLiveBots                                               map[string]*remoteLiveBotEntry
	remoteLiveSettled                                            map[string]remoteLiveSettledMark
	remoteLiveBotCount                                           atomic.Int32
	remoteLiveTasks                                              map[string]*remoteLiveTaskEntry
	remoteLiveSecrets                                            remotePendingStore[PendingSecretRequest]
	remoteLiveQuestions                                          remotePendingStore[PendingQuestion]
	remoteLiveApprovals                                          remotePendingStore[PendingApproval]
	remoteLiveTakeovers                                          remotePendingStore[desktop.TakeoverRequest]
	broadcastMu                                                  sync.Mutex
	subsMu                                                       sync.Mutex
	subs                                                         map[uint64]chan Event
	subList                                                      []chan Event
	sseSubs                                                      map[uint64]*sseSubscription
	sseSubCount                                                  atomic.Int32
	sseSubCap                                                    int
	subSeq                                                       atomic.Uint64
	hubEpoch                                                     string
	eventSeq                                                     uint64
	eventRing                                                    []eventRingEntry
	eventRingHead, eventRingCount, eventRingCap                  int
	taskBaseCtx                                                  context.Context
	taskBaseCancel                                               context.CancelFunc
	taskWg                                                       sync.WaitGroup
	taskWakeCoalescer                                            atomic.Pointer[taskWakeCoalescer]
	tasksMu                                                      sync.RWMutex
	tasks                                                        map[string]*taskRuntimeState
	taskStallThreshold                                           time.Duration
	taskStallEscalateGrace                                       time.Duration
	taskHardStopThreshold                                        time.Duration
	taskToolStallThreshold                                       time.Duration
	taskToolHardStopThreshold                                    time.Duration
	taskSubagentStallThreshold                                   time.Duration
	taskStallTick                                                time.Duration
	fencedOrphanGrace                                            time.Duration
	remoteRecoveryGrace                                          time.Duration
	fencedTasks                                                  map[string]fencedTaskRecord
	stallEscalateInFlight                                        map[string]struct{}
	frozenSysPromptCount                                         int
	inFlightWorktreeDirs                                         map[string]int
	startupGCDone                                                chan struct{}
	repoLocksMu                                                  sync.Mutex
	repoLocks                                                    map[string]*sync.Mutex
	rippleMu                                                     sync.Mutex
	rippleStallNotified                                          map[string]int64
	rippleStallNoticeCount                                       map[string]int
	rippleStallState                                             map[string]*rippleStallTracker
	rippleWakeFailures                                           map[string]map[string]*rippleWakeFailureState
	modelFailuresMu                                              sync.Mutex
	modelFailures                                                []modelFailureEvent
	interactionWaitMu                                            sync.Mutex
	pendingWaitCards                                             map[string]*pendingWaitCardEntry
	interactionWaitState                                         map[string]*interactionWaitEscalation
	interactionWaitThresholds                                    []time.Duration
	interactionWaitTick                                          time.Duration
	push                                                         *push.Manager
	primaryHostMonitorMu                                         sync.Mutex
	primaryHostMonitor                                           map[string]*primaryHostMonitorEntry
	primaryHostOfflineDelay                                      time.Duration
	systemAlertsMu                                               sync.Mutex
	systemAlertsDispatched                                       map[string]systemAlertDispatchMark
	systemAlertsLastDigest                                       string
	systemAlertsDismissed                                        map[string]string
	updateRollbackProvider                                       func() *update.RollbackEvent
	vaultConflictsTestProvider                                   func() []vault.SyncConflict
	apnsVaultMu                                                  sync.Mutex
	apnsVaultActiveFP                                            string
	diagLogs                                                     *diaglog.Store
	closeMu                                                      sync.Mutex
	closed                                                       bool
	drainMu                                                      sync.Mutex
	draining                                                     bool
	drainReason                                                  string
	drainStartedAt                                               time.Time
	drainNotify                                                  chan struct{}
	hopsMu                                                       sync.Mutex
	hops, taskHops                                               map[string]int
	activeSyncCalls                                              map[string]map[string]int
	scopedTokensMu                                               sync.RWMutex
	scopedTokenSweep                                             uint64
	scopedTokens                                                 map[[32]byte]ScopedTokenClaims
	botScopedTokens                                              map[string]string
	questionsMu                                                  sync.RWMutex
	questions                                                    map[string]*pendingQuestionEntry
	approvalsMu                                                  sync.RWMutex
	approvals                                                    map[string]*pendingApprovalEntry
	settledUpdateApprovals                                       map[string]string
	secretsMu                                                    sync.Mutex
	secrets                                                      map[string]*pendingSecretEntry
	secretNodes                                                  map[string]string
	taskSecrets                                                  map[string]map[string]struct{}
	secretTasks                                                  map[string]string
	recentSecretReqs                                             map[string]time.Time
	secretStoreMu                                                sync.Mutex
	secretStore                                                  *secretstore.Store
	vaultMu                                                      sync.Mutex
	vaultSvc                                                     *vault.Service
	browserDetector                                              func() vault.LocalBrowsersStatus
	vaultAutoCache                                               map[string]time.Time
	vaultSSHSocks                                                map[string]*vault.SSHAgentServer
	vaultRedirectsLoaded                                         bool
	vaultRedirects                                               map[string]string
	vaultSaveMu                                                  sync.Mutex
	vaultSaveProposals                                           map[string]*pendingVaultSaveEntry
	sshConfigSyncPathsFn                                         func() (outPath, pubDir, sockPath string, ok bool)
	onVaultChangedMu                                             sync.RWMutex
	onVaultChanged                                               func()
	cardsMu                                                      sync.Mutex
	resolvingCards                                               map[string]bool
	cardItemLocks                                                map[string]*sync.Mutex
	cardHooksMu                                                  sync.RWMutex
	updateConfigHook                                             func(update.ConfigPatch) error
	localUpdateStatusHook                                        func() *update.Status
	remoteUpdateConfigHook                                       func(ctx context.Context, hostID string, patch update.ConfigPatch) error
	remoteNodePriorityHook                                       func(nodeID string, tier *string, weight *int) error
	remoteHostSettingsReadHook                                   func(ctx context.Context, hostID string) (*RemoteHostSettingsSnapshot, error)
	remoteHostSettingsApplyHook                                  func(ctx context.Context, hostID string, patch RemoteHostSettingsPatch) error
	allowlistMu                                                  sync.RWMutex
	sessionAllow                                                 map[string]map[string]bool
	inboundAttsMu                                                sync.Mutex
	inboundAtts                                                  map[string]inboundAttEntry
	chunkUploadsMu                                               sync.Mutex
	chunkUploads                                                 map[string]*ChunkedUploadSession
	stageMu                                                      sync.RWMutex
	latestStages                                                 map[string]*state.StageRef
	stageGen                                                     map[string]uint64
	composerPredMu                                               sync.Mutex
	composerPreds                                                map[string]*composerPredState
	botStatsMu                                                   sync.RWMutex
	botStats                                                     map[string]botStatusStats
	botStatsGen                                                  map[string]uint64
	botStatsLoading                                              map[string]chan struct{}
	botStatsAllGen                                               uint64
	botStatsCounters                                             botStatusCacheCounters
	msgVerEpoch                                                  string
	msgVerMu                                                     sync.RWMutex
	msgVers                                                      map[string]*atomic.Uint64
	cacheProber                                                  *cachewindow.Prober
	probeRunner                                                  *hubProbeRunner
	probeJobsMu                                                  sync.Mutex
	probeJobs                                                    map[string]CacheProbeJob
	probeRuns                                                    map[string]*activeHubProbe
	probeOptsOverride                                            func() cachewindow.ProbeOptions
	cacheExploreMu                                               sync.Mutex
	cacheExploreCounts                                           map[string]int
	wakeupsMu                                                    sync.Mutex
	wakeupTimers                                                 map[string]hubTimer
	wakeupSweepTick                                              time.Duration
	nowFunc                                                      atomic.Pointer[func() time.Time]
	afterFunc                                                    atomic.Pointer[func(d time.Duration, cb func()) hubTimer]
	idleCompactGraceOverride                                     atomic.Int64
	expandedFileCache                                            expandedBlockFileCache
	turnRetryBackoff                                             atomic.Pointer[func(retryIdx int) time.Duration]
	execPlaneMu                                                  sync.Mutex
	execPlane                                                    *hubExecPlaneState
	runnerMu                                                     sync.RWMutex
	runnerClient                                                 *runnerd.Client
	detachCh                                                     chan struct{}
	detachOnce                                                   sync.Once
	detachedRunnerRuns                                           atomic.Int64
	activeSchedulerRoutines                                      atomic.Int64
	disableAutoRecovery                                          bool
	skipStartupSettlement                                        bool
	ownsStateDir                                                 bool
	instanceLockMu                                               sync.Mutex
	instanceLock                                                 *InstanceLock
	durableMu                                                    sync.Mutex
	durableClosed                                                bool
	durableStepDB                                                *durable.SQLiteStepStore
	durableInitErr                                               error
	durableDegraded                                              bool
	durableEventLog                                              *eventlog.Log
	eventLogBridge                                               *state.EventLogBridge
	eventLogBridgePtr                                            atomic.Pointer[state.EventLogBridge]
	eventLogMirrorMu                                             sync.Mutex
	eventLogMirrorCond                                           *sync.Cond
	eventLogMirrorPending                                        []eventLogMirrorJob
	eventLogMirrorRunning                                        bool
	eventLogMirrorInFlight                                       bool
	eventLogMirrorClosed                                         bool
	eventLogMirrorDone                                           chan struct{}
	durableOwnsLog                                               bool
	durableStepLog                                               durable.StepLog
	durableEngine                                                *durable.Engine
	durableLeases                                                map[string]durable.Lease
	meshStartMu, meshMu                                          sync.Mutex
	meshClosed                                                   bool
	meshIdentity                                                 *mesh.Identity
	meshManifest                                                 *mesh.ClusterManifest
	meshUpgradeOnce                                              sync.Once
	meshMigrator                                                 *upgrade.Migrator
	peerCardStore                                                *upgrade.PeerCardStore
	meshUpgradeErr                                               error
	localCardCache                                               upgrade.LocalCardCache
	meshUpgradeJSON                                              atomic.Pointer[meshUpgradeStatusCache]
	meshRevokedFn                                                func(mesh.PeerID) bool
	meshTrustedFn                                                func(mesh.PeerID) bool
	meshRevokedFnPtr                                             atomic.Pointer[func(mesh.PeerID) bool]
	meshTrustedFnPtr                                             atomic.Pointer[func(mesh.PeerID) bool]
	meshTrustBuildMu                                             sync.Mutex
	meshTrustSnap                                                atomic.Pointer[meshTrustSnapshot]
	meshNode                                                     *mesh.Node
	meshSync                                                     *eventlog.MeshSync
	meshPushSyncMu                                               sync.Mutex
	meshPushDedupMu                                              sync.Mutex
	meshPushClaimSeq                                             uint64
	meshPushLastClaim                                            map[string]string
	meshPushSyncCursor                                           eventlog.HLC
	meshPushSyncLog                                              *eventlog.Log
	meshPushSyncInit                                             bool
	meshQuotaAlertSyncMu                                         sync.Mutex
	meshQuotaAlertSyncCursor                                     eventlog.HLC
	meshQuotaAlertSyncLog                                        *eventlog.Log
	meshQuotaAlertSyncInit                                       bool
	meshBotReadSyncMu                                            sync.Mutex
	meshBotReadSyncCursor                                        eventlog.HLC
	meshBotReadSyncLog                                           *eventlog.Log
	meshBotReadSyncInit                                          bool
	meshComposerPredSyncMu                                       sync.Mutex
	meshComposerPredSyncCursor                                   eventlog.HLC
	meshComposerPredSyncLog                                      *eventlog.Log
	meshComposerPredSyncInit                                     bool
	meshPinnedArtifactsSyncMu                                    sync.Mutex
	meshPinnedArtifactsSyncCursor                                eventlog.HLC
	meshPinnedArtifactsSyncLog                                   *eventlog.Log
	meshPinnedArtifactsSyncInit                                  bool
	meshLedgerSyncMu                                             sync.Mutex
	meshLedgerSyncCursor                                         eventlog.HLC
	meshLedgerSyncLog                                            *eventlog.Log
	meshLedgerSyncInit                                           bool
	meshWakeupClaimMu                                            sync.Mutex
	clusterReconcileOnce                                         sync.Once
	clusterReconcileCh                                           chan struct{}
	clusterReconcileTimeout                                      atomic.Int64
	peerOfflineMu                                                sync.Mutex
	peerOfflineNotified                                          map[string]time.Time
	wakeupRemoteGrace                                            time.Duration
	presenceMu                                                   sync.Mutex
	localPresences                                               map[string]presenceEntry
	remotePresences                                              map[string]map[string]presenceEntry
	presenceTTL                                                  time.Duration
	onLocalPresenceChangedMu                                     sync.RWMutex
	onLocalPresenceChanged                                       func(originHost string, snapshot []ClientPresence)
	peerQuotaFetcherMu                                           sync.RWMutex
	peerQuotaFetcher                                             func(ctx context.Context, peerID string) ([]harness.HarnessQuota, error)
	meshBotTrashSyncMu                                           sync.Mutex
	meshBotTrashSyncCursor                                       eventlog.HLC
	meshBotTrashSyncLog                                          *eventlog.Log
	meshBotTrashSyncEvGen                                        uint64
	meshBotTrashSyncRemoteGen                                    uint64
	meshBotTrashSyncHasEvGen                                     bool
	botHostAffinityMu                                            sync.Mutex
	botHostAffinityGen                                           uint64
	botHostAffinityCache                                         map[string]botHostAffinityCursorEntry
	meshSchedCacheMu                                             sync.Mutex
	meshSchedCacheGen                                            uint64
	meshSchedCache                                               meshScheduleCursorCache
	meshEmbedCacheMu                                             sync.Mutex
	meshEmbedCacheGen                                            uint64
	meshEmbedCache                                               meshEmbedPolicyCursorCache
	meshSSH                                                      *mesh.SSHServer
	meshTurnSrv                                                  *execplane.MeshTurnServer
	meshEmbedSrv                                                 *execplane.MeshEmbedServer
	meshTaskTraceSrv                                             *meshTaskTraceServer
	meshTaskTraceCacheMu                                         sync.Mutex
	meshTaskTraceCache                                           map[meshTaskTraceCacheKey]*meshTaskTraceCacheEntry
	meshDiagLogSrv                                               *meshDiagLogServer
	meshProjectRPCSrv                                            *meshProjectRPCServer
	meshDiagLogCacheMu                                           sync.Mutex
	meshDiagLogCache                                             map[meshDiagLogCacheKey]*meshDiagLogCacheEntry
	meshDiagLogCacheGen                                          uint64
	meshRelay                                                    mesh.RelayTransport
	meshRetryCancel                                              context.CancelFunc
	meshDevicePeers                                              map[string]mesh.PeerID
	meshReadyHooks                                               []func(*mesh.Node)
	meshErr                                                      string
	meshIPv6Warnings                                             []mesh.IPv6DirectWarning
	cfgPersist                                                   *configPersistFlusher
	configSnapMu                                                 sync.Mutex
	configSnap                                                   *configSnapshotManager
	portableMetaMu                                               sync.RWMutex
	portableMetaCached                                           state.PortableMetaState
	portableBotMetaCached                                        map[string]config.PortableBotMeta
	portableProjMetaCached                                       map[string]config.PortableProjectMeta
	portableMetaValid                                            bool
	portableMetaHasBase                                          bool
	portableMetaGen                                              atomic.Uint64
	settingsFieldTS                                              map[string]string // guarded by lanesMu
	portableReconcileMu                                          sync.Mutex
	portableReconcileFlight                                      *portableMetaReconcileFlight
	portableEntitiesDirty                                        atomic.Bool
	settingsBatchMu                                              sync.Mutex
	settingsBatchDepth                                           int
	settingsBatchDirty                                           bool
	appliedPortableHashMu                                        sync.RWMutex
	appliedPortableHashes                                        map[uint64]struct{}
	telemetry                                                    hubTelemetry
	runtimeSampler                                               *runtimeenv.RuntimeSampler
}

func New(cfg *config.HubConfig, store *state.Store, messages *state.MessageStore, reg *harness.Registry) *Hub {
	return NewWithOptions(cfg, store, messages, reg, HubOptions{})
}
func NewWithOptions(cfg *config.HubConfig, store *state.Store, messages *state.MessageStore, reg *harness.Registry, opts HubOptions) *Hub {
	if reg == nil {
		reg = harness.NewDefaultRegistry(cfg)
	}
	deskCfg, dbPath := desktop.VirtualConfig{Mode: cfg.Desktop.EffectiveMode(), AutoInstall: cfg.Desktop.AutoInstall, Resolution: cfg.Desktop.EffectiveResolution(), IdleFreeze: time.Duration(cfg.Desktop.EffectiveIdleFreezeMinutes()) * time.Minute, IdleStop: time.Duration(cfg.Desktop.EffectiveIdleStopMinutes()) * time.Minute, StopOnlyWhenNoWindows: cfg.Desktop.ShouldStopOnlyWhenNoWindows()}, ""
	if store != nil {
		dbPath = strings.TrimSpace(store.DBPath())
	}
	instLock := opts.InstanceLock
	skipStartupSettlement := opts.SkipStartupSettlement
	ownsStateDir := true
	if store != nil && dbPath != "" && dbPath != ":memory:" {
		if instLock != nil {
			ownsStateDir = true
		} else if skipStartupSettlement {
			ownsStateDir = false
		} else {
			lock, lockErr := TryAcquireInstanceLock(filepath.Dir(dbPath))
			if lockErr == nil {
				instLock = lock
				ownsStateDir = true
			} else {
				log.Printf("[hub] state directory %s lock unavailable (%v); disabling startup settlement, background loops, mesh, and vault", filepath.Dir(dbPath), lockErr)
				ownsStateDir = false
				skipStartupSettlement = true
			}
		}
	}
	mediaDir, localEmbedDir := config.MediaDirWithDB(cfg, dbPath), filepath.Join(os.TempDir(), "pebble-local-embed")
	localASRDir := filepath.Join(os.TempDir(), "pebble-local-asr")
	if sd := config.StateDir(cfg, dbPath); sd != "" {
		localEmbedDir = filepath.Join(sd, "local-embed")
		localASRDir = filepath.Join(sd, "local-asr")
	}
	var localWhisperMgr *LocalWhisperManager
	if ownsStateDir {
		localWhisperMgr = NewLocalWhisperManager(localASRDir)
		activeASRModel, asrIdleSec := "", config.DefaultVoiceASRIdleSec
		if cfg != nil && cfg.Node != nil && cfg.Node.LocalASR != nil && cfg.Node.LocalASR.IdleTimeoutSec > 0 {
			asrIdleSec = cfg.Node.LocalASR.IdleTimeoutSec
		}
		if cfg != nil && cfg.VoiceASR != nil {
			if cfg.VoiceASR.EffectiveProvider() == config.VoiceASRProviderLocal {
				activeASRModel = cfg.VoiceASR.EffectiveLocalModel()
			}
			if asrIdleSec == config.DefaultVoiceASRIdleSec && cfg.VoiceASR.IdleTimeoutSec > 0 {
				asrIdleSec = cfg.VoiceASR.IdleTimeoutSec
			}
		}
		localWhisperMgr.SetConfig(activeASRModel, asrIdleSec)
	}
	bgCtx, bgCancel := context.WithCancelCause(context.Background())
	var memStore *memory.Store
	if ownsStateDir {
		if wsDir := resolveWorkspacesDir(cfg); wsDir != "" {
			if ms, err := memory.NewStore(wsDir, store, buildMemoryEngineConfig(cfg.Memory, localEmbedDir)); err == nil {
				memStore = ms
			}
		}
	}
	taskBaseCtx, taskBaseCancel := context.WithCancel(context.Background())
	h := &Hub{
		cfg: cfg, store: store, messages: messages, memory: memStore, localWhisper: localWhisperMgr, mediaDir: mediaDir, registry: reg, localDeskCfg: deskCfg, bgCtx: bgCtx, bgCancel: bgCancel, bgModelSem: make(chan struct{}, 2), dreamActive: make(map[string]bool), lanes: make(map[string]*botLane, len(cfg.Bots)), msgVerEpoch: generateHubEpoch(), msgVers: make(map[string]*atomic.Uint64), order: make([]string, 0, len(cfg.Bots)), pendingReload: make(map[string]bool), activeEphemeral: make(map[string]int), isolatedCancels: make(map[string]map[uint64]context.CancelFunc), activeDesktopTasks: make(map[string]string), subs: make(map[uint64]chan Event),
		sseSubs: make(map[uint64]*sseSubscription), hubEpoch: generateHubEpoch(), eventRingCap: 2048, taskBaseCtx: taskBaseCtx, taskBaseCancel: taskBaseCancel, runnerClient: opts.RunnerClient, detachCh: make(chan struct{}), disableAutoRecovery: opts.DisableAutoRecovery, skipStartupSettlement: skipStartupSettlement, ownsStateDir: ownsStateDir, instanceLock: instLock, projectMounts: make(map[string]*projectMountRuntime), projectUpstreamState: make(map[string]*projectUpstreamSyncState), projectSyncWake: make(chan struct{}, 1), tasks: make(map[string]*taskRuntimeState), fencedTasks: make(map[string]fencedTaskRecord),
		inFlightWorktreeDirs: make(map[string]int), startupGCDone: make(chan struct{}), repoLocks: make(map[string]*sync.Mutex), rippleStallNotified: make(map[string]int64), rippleStallNoticeCount: make(map[string]int), rippleStallState: make(map[string]*rippleStallTracker), rippleWakeFailures: make(map[string]map[string]*rippleWakeFailureState), hops: make(map[string]int), taskHops: make(map[string]int), activeSyncCalls: make(map[string]map[string]int), scopedTokens: make(map[[32]byte]ScopedTokenClaims), botScopedTokens: make(map[string]string), questions: make(map[string]*pendingQuestionEntry), approvals: make(map[string]*pendingApprovalEntry),
		secrets: make(map[string]*pendingSecretEntry), secretNodes: make(map[string]string), taskSecrets: make(map[string]map[string]struct{}), secretTasks: make(map[string]string), recentSecretReqs: make(map[string]time.Time), vaultSaveProposals: make(map[string]*pendingVaultSaveEntry), resolvingCards: make(map[string]bool), sessionAllow: make(map[string]map[string]bool), inboundAtts: make(map[string]inboundAttEntry), chunkUploads: make(map[string]*ChunkedUploadSession), latestStages: make(map[string]*state.StageRef), stageGen: make(map[string]uint64), botStats: make(map[string]botStatusStats), botStatsGen: make(map[string]uint64), botStatsLoading: make(map[string]chan struct{}), probeJobs: make(map[string]CacheProbeJob), probeRuns: make(map[string]*activeHubProbe), push: push.NewManager(cfg, store),
		drainNotify: make(chan struct{}, 1), execPlane: newHubExecPlaneState(), durableLeases: make(map[string]durable.Lease), trackedBrowserSessions: make(map[string]struct{}),
		cfgPersist: newConfigPersistFlusher(), appliedPortableHashes: make(map[uint64]struct{}, 16), clusterReconcileCh: make(chan struct{}),
	}
	if opts.ClusterReconcileTimeout > 0 {
		h.clusterReconcileTimeout.Store(int64(opts.ClusterReconcileTimeout))
	}
	h.portableEntitiesDirty.Store(true)
	h.rebuildMeshTrustSnapshot()
	h.mirrors = project.NewMirrorManagerFromStateDir(h.stateDir())
	diagPath := ""
	if ownsStateDir {
		if sd := h.stateDir(); sd != "" {
			diagPath = filepath.Join(sd, "debug-logs.jsonl")
		}
	}
	h.diagLogs = diaglog.NewStore(diagPath, diaglog.DefaultCapacity)
	h.cfgPersist.setOnError(func(err error) {
		h.LogDiag("error", "config", fmt.Sprintf("async config persist failed: %v", err), map[string]string{
			"err": err.Error(),
		})
	})
	if h.push != nil {
		h.push.SetBotLookup(func(botID string) (push.BotProfile, bool) {
			h.lanesMu.RLock()
			defer h.lanesMu.RUnlock()
			lane, ok := h.lanes[botID]
			if !ok || lane == nil {
				return push.BotProfile{}, false
			}
			idx := -1
			for i, id := range h.order {
				if id == botID {
					idx = i
					break
				}
			}
			return push.BotProfile{ID: lane.bot.ID, Name: lane.bot.Name, Avatar: lane.bot.Avatar, Color: lane.bot.Color, Index: idx}, true
		})
		h.push.SetTaskLookup(func(taskID string) (push.TaskProfile, bool) {
			tid := strings.TrimSpace(taskID)
			if tid == "" {
				return push.TaskProfile{}, false
			}
			alias, title, _ := h.lookupTaskAttribution(tid)
			if alias == "" && title == "" {
				return push.TaskProfile{}, false
			}
			return push.TaskProfile{ID: tid, Alias: alias, Title: title}, true
		})
		h.push.SetSelfHostID(h.HostID())
		h.push.SetHostLookup(h.resolveHostDisplayName)
		h.push.SetDispatchGuard(h.shouldDispatchPush)
		h.push.SetAlertDedup(h.claimMeshPushAlert)
		h.push.SetAlertDedupRelease(h.releaseMeshPushAlert)
		h.push.SetDiagLogger(h.LogDiag)
		h.push.SetBeforeDispatch(h.SyncMeshPushDevices)
		h.push.SetOnTokenCleared(h.publishMeshPushTokenClear)
		h.push.SetActivePresenceCheck(h.ActivePresenceForBot)
		h.push.SetBadgeCountFunc(h.TotalUnreadBadgeCount)
	}
	h.probeRunner = newHubProbeRunner(h)
	if h.cacheProber = cachewindow.NewProber(h.probeRunner); h.memory != nil {
		h.memory.SetMeshEmbedRouter(newHubMeshEmbedRouter(h))
		if lbl := h.BackgroundModelEffectiveLabel(); lbl != "" {
			h.memory.UpdateConfig(h.buildMemoryEngineConfigResolved(cfg.Memory, localEmbedDir, lbl))
		} else if cfg != nil && cfg.Memory != nil && cfg.Memory.Embedding != nil && strings.TrimSpace(cfg.Memory.Embedding.APIKeyVaultRef) != "" {
			h.memory.UpdateConfig(h.buildMemoryEngineConfigResolved(cfg.Memory, localEmbedDir, ""))
		}
		if h.memory.LocalLlama() != nil {
			h.memory.LocalLlama().SetOnChange(func(st memory.LocalEmbedStatus) { h.broadcast(Event{Type: "local_embed_status", Payload: st}) })
		}
	}
	if h.localWhisper != nil {
		h.localWhisper.SetOnChange(func(st LocalASRStatus) { h.broadcast(Event{Type: "local_asr_status", Payload: st}) })
	}
	if ownsStateDir {
		h.migrateLegacyQuotaAndPushConfig()
	}
	if cfg != nil {
		if ownsStateDir && !cfg.GlobalPermissionModeMigrated {
			if _, merr := config.MigrateGlobalPermissionMode(cfg); merr != nil {
				log.Printf("[hub] WARN: global permission mode migration persist failed: %v", merr)
			}
		}
		defH := h.DefaultHarness()
		if ownsStateDir && strings.TrimSpace(cfg.ConfigPath) != "" && !cfg.GlobalModelHarnessMigrated {
			if _, merr := config.MigrateGlobalModelHarness(cfg, defH); merr != nil {
				log.Printf("[hub] WARN: global model/harness migration persist failed: %v", merr)
			}
		}
		if ownsStateDir && !cfg.HostLocalServicesMigrated {
			if migrated, merr := config.MigrateHostLocalServices(cfg, h.HostID()); merr != nil {
				log.Printf("[hub] WARN: host-local services migration persist failed: %v", merr)
			} else if migrated {
				if h.localWhisper != nil && cfg.Node != nil && cfg.Node.LocalASR != nil && cfg.Node.LocalASR.IdleTimeoutSec > 0 {
					activeM := ""
					if cfg.VoiceASR != nil && cfg.VoiceASR.EffectiveProvider() == config.VoiceASRProviderLocal {
						activeM = cfg.VoiceASR.EffectiveLocalModel()
					}
					h.localWhisper.SetConfig(activeM, cfg.Node.LocalASR.IdleTimeoutSec)
				}
				if h.memory != nil {
					h.memory.UpdateConfig(h.buildMemoryEngineConfigResolved(cfg.Memory, localEmbedDir, h.BackgroundModelEffectiveLabel()))
				}
			}
		}
		effDefaultPM := cfg.EffectiveDefaultPermissionMode()
		for i := range cfg.Bots {
			b := &cfg.Bots[i]
			if b.HarnessInherited || strings.TrimSpace(b.Harness) == "" {
				b.HarnessInherited = true
				b.Harness = defH
			}
			if b.ModelInherited {
				b.Model = cfg.DefaultModelFor(b.Harness)
			}
			if b.PermissionMode == "" && b.AutoApprove == nil {
				b.PermissionModeInherited = true
			}
			if b.PermissionModeInherited {
				b.PermissionMode = h.clampPermissionModeForHarness(b.Harness, effDefaultPM)
			}
		}
	}
	var startupRecoveryPlan startupRecoveryPlan
	if store != nil {
		h.loadPersistedBotTokens()
		if !h.skipStartupSettlement {
			startupRecoveryPlan = h.prepareInFlightStartupSettlement()
		}
	}
	h.nodes = node.NewRegistry(func() {
		h.reconcileActiveDesktopTarget()
		h.maybeKickMeshBackgroundEmbed()
		h.broadcast(Event{Type: "nodes_changed", Payload: map[string]any{"nodes": h.nodes.List()}})
	})
	h.nodes.SetLifecycleHooks(node.NodeLifecycleHooks{OnNodeReconnected: h.handleRemoteNodeReconnected, OnNodeOffline: h.handleRemoteNodeOffline, OnProjectSyncPushed: h.handleProjectSyncPushed})
	h.desktop = desktop.NewCoordinator(func(st desktop.ScreenState) { h.broadcast(Event{Type: "desktop", Payload: st}) }, func(items []desktop.TakeoverRequest) {
		h.broadcastTakeovers(items)
	})
	for i := range cfg.Bots {
		h.startLaneLocked(cfg.Bots[i])
		if ownsStateDir {
			h.syncBotWorkspaceTokenLocked(&cfg.Bots[i])
		}
	}
	if store != nil {
		store.SetStorageDiagHook(func(level, event, msg string, fields map[string]string) {
			f := make(map[string]string, len(fields)+1)
			for k, v := range fields {
				f[k] = v
			}
			if event != "" {
				f["event"] = event
			}
			h.LogDiag(level, diaglog.CategoryStorage, msg, f)
		})
	}
	if ownsStateDir {
		pprofDir := ""
		if sd := h.stateDir(); sd != "" {
			pprofDir = filepath.Join(sd, "pprof")
		}
		sampler := runtimeenv.NewRuntimeSampler(runtimeenv.RuntimeSamplerOptions{
			PprofDir: pprofDir,
			OnAlert: func(sample runtimeenv.RuntimeSample, alerts []runtimeenv.RuntimeAlert, dump *runtimeenv.PprofDumpRecord) {
				codes := make([]string, 0, len(alerts))
				for _, a := range alerts {
					codes = append(codes, a.Code)
				}
				fields := map[string]string{
					"alerts":          strings.Join(codes, ","),
					"rssBytes":        strconv.FormatUint(sample.RSSBytes, 10),
					"heapAllocBytes":  strconv.FormatUint(sample.HeapAllocBytes, 10),
					"heapSysBytes":    strconv.FormatUint(sample.HeapSysBytes, 10),
					"nativeRssBytes":  strconv.FormatUint(sample.NativeRSSBytes, 10),
					"goMemLimitBytes": strconv.FormatInt(sample.GoMemLimitBytes, 10),
					"numGoroutine":    strconv.Itoa(sample.NumGoroutine),
					"openFds":         strconv.Itoa(sample.OpenFDs),
					"maxFds":          strconv.FormatUint(sample.MaxFDs, 10),
				}
				if dump != nil {
					if dump.GoroutineFile != "" {
						fields["goroutinePprof"] = dump.GoroutineFile
					}
					if dump.HeapFile != "" {
						fields["heapPprof"] = dump.HeapFile
					}
					if dump.Error != "" {
						fields["pprofErr"] = dump.Error
					}
				}
				msg := alerts[0].Message
				if len(alerts) > 1 {
					msg += " (+" + strconv.Itoa(len(alerts)-1) + " more)"
				}
				h.LogDiag(diaglog.LevelWarn, diaglog.CategoryRuntime, msg, fields)
			},
		})
		h.runtimeSampler = sampler
		runtimeenv.SetDefaultRuntimeSampler(sampler)
		sampler.Start(h.bgCtx)
	}
	if ownsStateDir {
		h.initDurableRuntime()
		h.recomputeAllCacheWindowProfiles()
		if cfg != nil && cfg.Mesh != nil && cfg.Mesh.IsEnabled() {
			if err := h.StartMesh(); err != nil {
				log.Printf("[mesh] startup failed: %v; scheduling background retry", err)
				h.scheduleMeshStartRetry()
			}
		}
		if !h.skipStartupSettlement {
			h.dispatchInFlightRecoveryActions(startupRecoveryPlan)
		}
		if store != nil && !isTempVaultPath(h.stateDir()) {
			if _, err := h.EnsureVault(); err != nil {
				log.Printf("[vault] startup init failed: %v", err)
			} else if err := h.SyncAPNsCredentialsWithVault(); err != nil {
				log.Printf("[push] startup APNs vault sync warning: %v", err)
			}
		}
		if !h.skipStartupSettlement {
			h.startRippleWatchdog()
			h.startTaskStallWatchdog()
			h.startInteractionWaitWatchdog()
			h.startPendingDeliveryRecovery()
			h.startWakeupRecovery()
			h.startWorktreeGC()
		}
		h.startAttachmentGCLoop()
		if store != nil {
			if cfg != nil && strings.TrimSpace(cfg.ProjectRoot) != "" {
				store.SetProjectRoot(cfg.ProjectRoot)
			}
			store.StartMaintenanceLoop(h.bgCtx, time.Hour)
		}
		h.startBotTrashGCLoop()
		h.startProjectSyncLoops()
		h.startQuotaAlertsLoop()
		h.initConfigSnapshots()
	} else {
		close(h.startupGCDone)
	}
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
func (h *Hub) lockRepos(paths ...string) func() {
	seen, keys := make(map[string]bool, len(paths)), make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		k := evalCleanPath(p)
		if k == "" || seen[k] {
			continue
		}
		seen[k], keys = true, append(keys, k)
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
	bgCancel, taskBaseCancel := h.bgCancel, h.taskBaseCancel
	h.closeMu.Unlock()
	h.BeginDetach()
	if bgCancel != nil {
		bgCancel(errTurnHubShutdown)
	}
	if taskBaseCancel != nil {
		taskBaseCancel()
	}
	h.cancelAllCacheProbes()
	h.cancelAllComposerPredictionsSilent()
	h.stopAllWakeupTimers()
	h.stopPrimaryHostMonitorTimers()
	h.cleanupTaskWakeCoalescer()
	h.closeMCPCatalogCache()
	h.lanesMu.RLock()
	lanes, botIDs := make([]*botLane, 0, len(h.order)), make([]string, 0, len(h.order))
	for _, id := range h.order {
		lanes, botIDs = append(lanes, h.lanes[id]), append(botIDs, id)
	}
	h.lanesMu.RUnlock()
	for _, lane := range lanes {
		lane.beginStop(errTurnHubShutdown)
	}
	h.cancelAllIsolated()
	h.CancelApprovalsByBot("")
	h.CancelQuestionsByBot("")
	h.CancelSecretsByBot("")
	h.CancelVaultSaveProposalsByBot("")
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
		h.reconcileActiveTakeoverCards(nil)
	}
	for _, lane := range lanes {
		lane.waitStopped()
	}
	h.laneWG.Wait()
	h.taskWg.Wait()
	h.closeTrackedBrowserSessions()
	if h.terminals != nil {
		h.terminals.Close()
	}
	h.bgWG.Wait()
	if h.cfgPersist != nil {
		_ = h.cfgPersist.closeAndFlush()
	}
	h.closeConfigSnapshots()
	h.desktopTargetMu.Lock()
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
		h.activeDesktopTimer = nil
	}
	h.desktopTargetMu.Unlock()
	h.localDeskMu.Lock()
	h.localDeskClosed = true
	deskPool := h.localDeskPool
	h.localDeskPool = nil
	deskProbe := h.localDeskProbe
	h.localDeskProbe = nil
	h.localDeskMu.Unlock()
	if deskPool != nil {
		deskPool.Close()
	}
	if deskProbe != nil {
		deskProbe.Close()
	}
	h.registry.Close()
	if h.push != nil {
		h.push.Close()
	}
	if h.memory != nil {
		h.memory.Close()
	}
	if h.localWhisper != nil {
		h.localWhisper.Close()
	}
	h.secretStoreMu.Lock()
	secStore := h.secretStore
	h.secretStore = nil
	h.secretStoreMu.Unlock()
	if secStore != nil {
		secStore.Close()
	}
	h.closeVault()
	h.closeMesh()
	h.closeExecPlane()
	h.closeDurable()
	if h.store != nil {
		_ = h.store.Close()
	}
	h.instanceLockMu.Lock()
	instLock := h.instanceLock
	h.instanceLock = nil
	h.instanceLockMu.Unlock()
	if instLock != nil {
		instLock.Close()
	}
	if h.diagLogs != nil {
		_ = h.diagLogs.Close()
	}
}
func (h *Hub) Config() *config.HubConfig { return h.cfg }
func (h *Hub) Nodes() *node.Registry     { return h.nodes }
func (h *Hub) Store() *state.Store       { return h.store }

// ShrinkMemory releases idle SQLite page-cache memory and expired desktop
// frame/snapshot caches without interrupting active queries or streams.
func (h *Hub) ShrinkMemory(ctx context.Context) {
	if h == nil {
		return
	}
	if h.store != nil {
		h.store.ShrinkMemory(ctx)
	}
	if el := h.EventLog(); el != nil {
		el.ShrinkMemory(ctx)
	}
	if pool := h.PeekLocalDesktopPool(); pool != nil {
		if eng := pool.Default(); eng != nil {
			eng.PurgeIdleCaches()
		}
		for _, slot := range pool.ListSlots() {
			if eng := pool.PeekSlot(slot.Slot); eng != nil {
				eng.PurgeIdleCaches()
			}
		}
	}
}
func (h *Hub) hasTakeoverForTarget(target string) bool {
	if h == nil || h.desktop == nil {
		return false
	}
	t := desktop.NormalizeTarget(target)
	for _, item := range h.desktop.ListTakeovers() {
		if desktop.NormalizeTarget(item.Target) == t {
			return true
		}
	}
	return false
}
func (h *Hub) LocalDesktop() *desktop.Engine {
	pool := h.LocalDesktopPool()
	if pool == nil {
		return nil
	}
	return pool.Default()
}
func (h *Hub) LocalDesktopPool() *desktop.EnginePool {
	if h == nil {
		return nil
	}
	h.localDeskMu.Lock()
	defer h.localDeskMu.Unlock()
	if h.localDeskClosed {
		return nil
	}
	if h.localDeskPool == nil {
		pool := desktop.NewEnginePool(h.localDeskCfg)
		pool.SetHasTakeover(h.hasTakeoverForTarget)
		h.localDeskPool = pool
	}
	return h.localDeskPool
}
func (h *Hub) PeekLocalDesktopPool() *desktop.EnginePool {
	if h == nil {
		return nil
	}
	h.localDeskMu.Lock()
	defer h.localDeskMu.Unlock()
	return h.localDeskPool
}

// LocalDesktopStatusEngine returns a lightweight desktop Engine for read-only
// status, permissions, and virtual-display capability queries without eagerly
// constructing an EnginePool (which triggers macOS SCStream prewarm).
func (h *Hub) LocalDesktopStatusEngine() *desktop.Engine {
	if h == nil {
		return nil
	}
	h.localDeskMu.Lock()
	defer h.localDeskMu.Unlock()
	if h.localDeskClosed {
		return nil
	}
	if h.localDeskPool != nil {
		return h.localDeskPool.Default()
	}
	if h.localDeskProbe == nil {
		h.localDeskProbe = desktop.NewEngineWithConfig(h.localDeskCfg)
	}
	return h.localDeskProbe
}
func (h *Hub) LocalDesktopVirtualSupported() bool {
	if eng := h.LocalDesktopStatusEngine(); eng != nil {
		return eng.VirtualSupported()
	}
	return false
}
func (h *Hub) Desktop() *desktop.Coordinator { return h.desktop }
func (h *Hub) syncBotWorkspaceTokenLocked(bot *config.BotConfig) {
	if h == nil || h.cfg == nil || bot == nil || strings.TrimSpace(bot.Workspace) == "" {
		return
	}
	if info, err := os.Stat(bot.Workspace); err != nil || !info.IsDir() {
		return
	}
	ctxPath := filepath.Join(bot.Workspace, config.WorkspaceContextDir, config.WorkspaceContextFile)
	if _, err := os.Stat(ctxPath); err == nil {
		_ = config.EnsureWorkspaceContext(bot, h.cfg)
	}
	ocPath := filepath.Join(bot.Workspace, "opencode.json")
	if _, err := os.Stat(ocPath); err == nil {
		_ = config.EnsureOpenCodeMCPConfig(bot, h.cfg, h.GetOrIssueBotToken(bot.ID))
	}
}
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
func (h *Hub) SubscribeSince(since uint64, replay bool) (uint64, <-chan Event, []Event) {
	id, ch := h.subSeq.Add(1), make(chan Event, 128)
	h.subsMu.Lock()
	var missed []Event
	if replay && h.eventRingCount > 0 {
		n, ringLen := h.eventRingCount, len(h.eventRing)
		start := sort.Search(n, func(i int) bool { return h.eventRing[(h.eventRingHead+i)%ringLen].evt.Seq > since })
		if start < n {
			missed = make([]Event, 0, n-start)
			for i := start; i < n; i++ {
				missed = append(missed, h.eventRing[(h.eventRingHead+i)%ringLen].evt)
			}
		}
	}
	h.subs[id] = ch
	h.subList = append(h.subList, ch)
	h.subsMu.Unlock()
	return id, ch, missed
}
func (h *Hub) Epoch() string {
	if h == nil {
		return ""
	}
	return h.hubEpoch
}
func (h *Hub) collectMissedRingEntriesLocked(since uint64) []eventRingEntry {
	if h.eventRingCount <= 0 {
		return nil
	}
	n, ringLen := h.eventRingCount, len(h.eventRing)
	start := sort.Search(n, func(i int) bool { return h.eventRing[(h.eventRingHead+i)%ringLen].evt.Seq > since })
	if start >= n {
		return nil
	}
	entries := make([]eventRingEntry, 0, n-start)
	for i := start; i < n; i++ {
		pos := (h.eventRingHead + i) % ringLen
		entries = append(entries, h.eventRing[pos])
	}
	return entries
}
func materializeMissedSSE(epoch string, entries []eventRingEntry) []SSEFrame {
	if len(entries) == 0 {
		return nil
	}
	missed := make([]SSEFrame, 0, len(entries))
	var bp *[]byte
	for _, entry := range entries {
		wire := entry.wire
		if wire == nil {
			if entry.evt.Seq > 0 {
				if bp == nil {
					bp = sseSuffixBufPool.Get().(*[]byte)
				}
				if suffix, ok := appendEventSuffixFast((*bp)[:0], entry.evt); ok {
					*bp = suffix
					wire = buildSSEFrameFromSuffix(epoch, entry.evt.Seq, entry.evt.Type, suffix)
				}
			}
			if wire == nil {
				encoded, err := EncodeSSEFrameWithEpoch(epoch, entry.evt)
				if err != nil {
					continue
				}
				wire = encoded
			}
		}
		missed = append(missed, SSEFrame{Seq: entry.evt.Seq, Wire: wire})
	}
	if bp != nil {
		if cap(*bp) <= 64*1024 {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
	}
	return missed
}
func (h *Hub) CurrentSSECursor() (epoch string, seq uint64, cursor string) {
	if h == nil {
		return "", 0, ""
	}
	h.subsMu.Lock()
	epoch, seq = h.hubEpoch, h.eventSeq
	h.subsMu.Unlock()
	if epoch != "" {
		cursor = FormatSSEEventID(epoch, seq)
	} else if seq > 0 {
		cursor = strconv.FormatUint(seq, 10)
	}
	return epoch, seq, cursor
}
func (h *Hub) ResyncFrameNow(reason string) []byte {
	if h == nil {
		return nil
	}
	h.subsMu.Lock()
	epoch, seq := h.hubEpoch, h.eventSeq
	h.subsMu.Unlock()
	wire, err := EncodeResyncRequiredFrame(epoch, seq, reason)
	if err != nil {
		return nil
	}
	return wire
}
func (h *Hub) sseSubscriptionCapacityLocked() int {
	if h != nil && h.sseSubCap > 0 {
		return h.sseSubCap
	}
	return defaultSSESubCap
}
func (h *Hub) SubscribeSSESince(since uint64, replay bool) (uint64, <-chan SSEFrame, []SSEFrame) {
	id := h.subSeq.Add(1)
	h.subsMu.Lock()
	sub := &sseSubscription{ch: make(chan SSEFrame, h.sseSubscriptionCapacityLocked()), dropCh: make(chan struct{})}
	var entries []eventRingEntry
	if replay {
		entries = h.collectMissedRingEntriesLocked(since)
	}
	epoch := h.hubEpoch
	if h.sseSubs == nil {
		h.sseSubs = make(map[uint64]*sseSubscription)
	}
	h.sseSubs[id] = sub
	h.sseSubCount.Store(int32(len(h.sseSubs)))
	h.subsMu.Unlock()
	missed := materializeMissedSSE(epoch, entries)
	h.cacheMissedSSEWires(entries, missed)
	return id, sub.ch, missed
}
func (h *Hub) cacheMissedSSEWires(entries []eventRingEntry, missed []SSEFrame) {
	if len(entries) == 0 || len(missed) == 0 {
		return
	}
	hasNil := false
	for i := range entries {
		if entries[i].wire == nil {
			hasNil = true
			break
		}
	}
	if !hasNil {
		return
	}
	h.subsMu.Lock()
	if h.eventRingCount > 0 && len(h.eventRing) > 0 {
		ringLen := len(h.eventRing)
		cursor := 0
		hasCursor := false
		aligned := len(missed) == len(entries)
		entryIdx := 0
		for i := range missed {
			seq := missed[i].Seq
			if aligned {
				if entries[i].wire != nil {
					continue
				}
			} else {
				for entryIdx < len(entries) && entries[entryIdx].evt.Seq < seq {
					entryIdx++
				}
				if entryIdx < len(entries) && entries[entryIdx].evt.Seq == seq {
					hasWire := entries[entryIdx].wire != nil
					entryIdx++
					if hasWire {
						continue
					}
				}
			}
			wire := missed[i].Wire
			if len(wire) == 0 {
				continue
			}
			var pos int
			if hasCursor && cursor < h.eventRingCount {
				curSeq := h.eventRing[(h.eventRingHead+cursor)%ringLen].evt.Seq
				if curSeq == seq {
					pos = cursor
				} else if curSeq < seq {
					pos = cursor + 1
					for pos < h.eventRingCount && h.eventRing[(h.eventRingHead+pos)%ringLen].evt.Seq < seq {
						pos++
					}
				} else {
					pos = sort.Search(h.eventRingCount, func(j int) bool {
						return h.eventRing[(h.eventRingHead+j)%ringLen].evt.Seq >= seq
					})
				}
			} else {
				pos = sort.Search(h.eventRingCount, func(j int) bool {
					return h.eventRing[(h.eventRingHead+j)%ringLen].evt.Seq >= seq
				})
			}
			if pos < h.eventRingCount {
				idx := (h.eventRingHead + pos) % ringLen
				if h.eventRing[idx].evt.Seq == seq && h.eventRing[idx].wire == nil {
					h.eventRing[idx].wire = wire
				}
				cursor = pos + 1
				hasCursor = true
			}
		}
	}
	h.subsMu.Unlock()
}
func (h *Hub) SubscribeSSEWithResume(lastEventID string) (uint64, <-chan SSEFrame, SSEResumeResult) {
	id := h.subSeq.Add(1)
	h.subsMu.Lock()
	sub := &sseSubscription{ch: make(chan SSEFrame, h.sseSubscriptionCapacityLocked()), dropCh: make(chan struct{})}
	res := SSEResumeResult{Epoch: h.hubEpoch, LatestSeq: h.eventSeq, Dropped: sub.dropCh}
	var missedEntries []eventRingEntry
	if raw := strings.TrimSpace(lastEventID); raw != "" {
		cursor, err := ParseSSECursor(raw)
		switch {
		case err != nil:
			res.NeedsResync, res.ResyncReason = true, ResyncReasonEpochMismatch
		case cursor.HasEpoch && cursor.Epoch != h.hubEpoch:
			res.NeedsResync, res.ResyncReason = true, ResyncReasonEpochMismatch
		case cursor.Seq > h.eventSeq:
			res.NeedsResync, res.ResyncReason = true, ResyncReasonEpochMismatch
		case cursor.Seq < h.eventSeq:
			if h.eventRingCount == 0 {
				res.NeedsResync, res.ResyncReason = true, ResyncReasonRingEvicted
			} else {
				oldestSeq := h.eventRing[h.eventRingHead].evt.Seq
				if oldestSeq > 1 && cursor.Seq < oldestSeq-1 {
					res.NeedsResync, res.ResyncReason = true, ResyncReasonRingEvicted
				} else {
					missedEntries = h.collectMissedRingEntriesLocked(cursor.Seq)
				}
			}
		}
	}
	if h.sseSubs == nil {
		h.sseSubs = make(map[uint64]*sseSubscription)
	}
	h.sseSubs[id] = sub
	h.sseSubCount.Store(int32(len(h.sseSubs)))
	h.subsMu.Unlock()
	if res.NeedsResync {
		h.telemetry.sseHistoryGapResync.Add(1)
		if wire, encErr := EncodeResyncRequiredFrame(res.Epoch, res.LatestSeq, res.ResyncReason); encErr == nil {
			res.ResyncFrame = SSEFrame{Seq: res.LatestSeq, Wire: wire}
		}
	} else if len(missedEntries) > 0 {
		res.Missed = materializeMissedSSE(res.Epoch, missedEntries)
		h.cacheMissedSSEWires(missedEntries, res.Missed)
	}
	return id, sub.ch, res
}
func (h *Hub) Unsubscribe(id uint64) {
	h.subsMu.Lock()
	if ch, ok := h.subs[id]; ok {
		delete(h.subs, id)
		for i, c := range h.subList {
			if c == ch {
				last := len(h.subList) - 1
				h.subList[i], h.subList[last] = h.subList[last], nil
				h.subList = h.subList[:last]
				break
			}
		}
		close(ch)
	}
	if sub, ok := h.sseSubs[id]; ok {
		delete(h.sseSubs, id)
		h.sseSubCount.Store(int32(len(h.sseSubs)))
		close(sub.ch)
	}
	h.subsMu.Unlock()
}
func (h *Hub) enrichBroadcastEvent(evt *Event) {
	if h == nil || evt == nil {
		return
	}
	switch evt.Type {
	case "task_created", "task_updated", "task_completed":
		switch p := evt.Payload.(type) {
		case state.BotTask:
			if p.Placement == nil {
				h.HydrateTaskPlacement(&p)
				evt.Payload = p
			}
		case *state.BotTask:
			if p != nil && p.Placement == nil {
				cp := *p
				h.HydrateTaskPlacement(&cp)
				evt.Payload = cp
			}
		}
	}
}
func (h *Hub) SetOnLocalSyncChange(fn func(kind, msgID string)) {
	if h == nil {
		return
	}
	h.syncHookMu.Lock()
	h.onLocalSyncChange = fn
	h.syncHookMu.Unlock()
}
func (h *Hub) notifyLocalSyncChange(kind, msgID string) {
	if h == nil || kind == "" {
		return
	}
	if kind == "portable" && msgID == "settings" {
		h.reconcileCurrentSettingsFieldMeta(time.Now())
	}
	if kind == "portable" && msgID != "settings" && !strings.HasPrefix(msgID, "bot:") {
		h.markPortableEntitiesDirty()
	}
	if kind == "portable" && msgID != "rollback" {
		h.ScheduleConfigSnapshot("local", h.HostID(), cmp.Or(strings.TrimSpace(msgID), "portable-change"))
	}
	h.syncHookMu.RLock()
	fn := h.onLocalSyncChange
	h.syncHookMu.RUnlock()
	if fn != nil {
		fn(kind, msgID)
	}
}
func (h *Hub) SetOnMeshEventSync(fn func(peer mesh.PeerID, stats eventlog.ReconcileStats)) {
	if h == nil {
		return
	}
	h.syncHookMu.Lock()
	h.onMeshEventSync = fn
	h.syncHookMu.Unlock()
}
const defaultClusterSyncReadyTimeout = 8 * time.Second

func (h *Hub) signalClusterReconciled() {
	if h == nil || h.clusterReconcileCh == nil {
		return
	}
	h.clusterReconcileOnce.Do(func() {
		close(h.clusterReconcileCh)
	})
}

// SignalClusterReconciled notifies startup cluster recovery that at least one
// peer EventLog/Mesh or HTTP sync reconciliation round has completed.
func (h *Hub) SignalClusterReconciled() {
	h.signalClusterReconciled()
}

// SetRoutineRunNowHook registers the scheduler callback used to execute a
// routine on demand (e.g., stale one-shot confirmation cards or offline failover takeover).
func (h *Hub) SetRoutineRunNowHook(fn func(ctx context.Context, botID, routineID string) error) {
	if h == nil {
		return
	}
	h.schedMu.Lock()
	h.routineRunNowFn = fn
	h.schedMu.Unlock()
}

// TriggerRoutineNow runs the specified routine immediately via the registered scheduler hook.
func (h *Hub) TriggerRoutineNow(ctx context.Context, botID, routineID string) error {
	if h == nil {
		return errors.New("hub unavailable")
	}
	h.schedMu.RLock()
	fn := h.routineRunNowFn
	h.schedMu.RUnlock()
	if fn == nil {
		return errors.New("routine scheduler unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return fn(ctx, strings.TrimSpace(botID), strings.TrimSpace(routineID))
}

// SetClusterReconcileTimeout overrides the bounded fallback timeout used by
// WaitClusterSyncReady and startup reconciliation (intended for tests).
func (h *Hub) SetClusterReconcileTimeout(d time.Duration) {
	if h == nil {
		return
	}
	h.clusterReconcileTimeout.Store(int64(d))
}

func (h *Hub) clusterReconcileTimeoutDuration() time.Duration {
	if h == nil {
		return 0
	}
	return time.Duration(h.clusterReconcileTimeout.Load())
}

// IsClusterSyncReady reports whether this node has completed initial cluster
// reconciliation (or runs standalone without configured cluster peers).
func (h *Hub) IsClusterSyncReady() bool {
	if h == nil || !h.hasConfiguredClusterPeers() || h.clusterReconcileCh == nil {
		return true
	}
	select {
	case <-h.clusterReconcileCh:
		return true
	default:
		return false
	}
}

// WaitClusterSyncReady blocks until initial cluster reconciliation completes
// or the bounded fallback timeout elapses so a rebooting/rejoining cluster node
// never races stale local timers, wakeups, or project pushes before converging
// with surviving peers. Returns false only if ctx or Hub shuts down first.
func (h *Hub) WaitClusterSyncReady(ctx context.Context) bool {
	if h == nil || h.isClosed() {
		return false
	}
	if !h.hasConfiguredClusterPeers() || h.clusterReconcileCh == nil {
		return true
	}
	select {
	case <-h.clusterReconcileCh:
		return true
	default:
	}
	waitDur := defaultClusterSyncReadyTimeout
	if d := h.clusterReconcileTimeoutDuration(); d > 0 {
		waitDur = d
	}
	timer := time.NewTimer(waitDur)
	defer timer.Stop()
	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	var bgDone <-chan struct{}
	if h.bgCtx != nil {
		bgDone = h.bgCtx.Done()
	}
	select {
	case <-h.clusterReconcileCh:
		return !h.isClosed()
	case <-timer.C:
		// Bounded fallback: unblock so a lone surviving node never deadlocks.
		h.signalClusterReconciled()
		return !h.isClosed()
	case <-ctxDone:
		return false
	case <-bgDone:
		return false
	}
}

// SetPushManager replaces the hub's push.Manager (used by tests and chaos
// harnesses to capture real push alerts without external APNs calls).
func (h *Hub) SetPushManager(m *push.Manager) {
	if h == nil {
		return
	}
	old := h.push
	h.push = m
	if m != nil {
		m.SetBotLookup(func(botID string) (push.BotProfile, bool) {
			h.lanesMu.RLock()
			defer h.lanesMu.RUnlock()
			lane, ok := h.lanes[botID]
			if !ok || lane == nil {
				return push.BotProfile{}, false
			}
			idx := -1
			for i, id := range h.order {
				if id == botID {
					idx = i
					break
				}
			}
			return push.BotProfile{ID: lane.bot.ID, Name: lane.bot.Name, Avatar: lane.bot.Avatar, Color: lane.bot.Color, Index: idx}, true
		})
		m.SetTaskLookup(func(taskID string) (push.TaskProfile, bool) {
			tid := strings.TrimSpace(taskID)
			if tid == "" {
				return push.TaskProfile{}, false
			}
			alias, title, _ := h.lookupTaskAttribution(tid)
			if alias == "" && title == "" {
				return push.TaskProfile{}, false
			}
			return push.TaskProfile{ID: tid, Alias: alias, Title: title}, true
		})
		if hostID := strings.TrimSpace(h.selfCanonicalScheduleID()); hostID != "" {
			m.SetSelfHostID(hostID)
		}
		m.SetHostLookup(h.resolveHostDisplayName)
	}
	if old != nil && old != m {
		old.Close()
	}
}

func (h *Hub) notifyMeshEventSync(peer mesh.PeerID, stats eventlog.ReconcileStats) {
	if h == nil {
		return
	}
	h.syncHookMu.RLock()
	fn := h.onMeshEventSync
	h.syncHookMu.RUnlock()
	if fn != nil {
		fn(peer, stats)
	}
}

type broadcastPushMode uint8

const (
	pushModeNormal broadcastPushMode = iota
	pushModeSkip
	pushModeForceAlert
	pushModeNoPush
)

func (h *Hub) broadcast(evt Event) { h.broadcastInternalWithMode(evt, pushModeNormal) }
func (h *Hub) broadcastInternal(evt Event, skipPush bool) {
	mode := pushModeNormal
	if skipPush {
		mode = pushModeSkip
	}
	h.broadcastInternalWithMode(evt, mode)
}
func (h *Hub) broadcastInternalWithMode(evt Event, pushMode broadcastPushMode) {
	h.enrichBroadcastEvent(&evt)
	var bodySuffix []byte
	var pooledSuffix *[]byte
	var preErr error
	if h.sseSubCount.Load() > 0 {
		bodySuffix, pooledSuffix, preErr = preMarshalEventSuffixPooled(evt)
	}
	h.broadcastMu.Lock()
	h.subsMu.Lock()
	evt.Seq = h.eventSeq + 1
	epoch := h.hubEpoch
	needWire := len(h.sseSubs) > 0
	h.subsMu.Unlock()

	var wire []byte
	if needWire {
		if bodySuffix != nil && preErr == nil {
			wire = buildSSEFrameFromSuffix(epoch, evt.Seq, evt.Type, bodySuffix)
		} else if encoded, err := EncodeSSEFrameWithEpoch(epoch, evt); err == nil {
			wire = encoded
		}
	}

	h.subsMu.Lock()
	h.eventSeq = evt.Seq
	h.telemetry.ssePublished.Add(1)
	if len(wire) == 0 && len(h.sseSubs) > 0 {
		if bodySuffix != nil && preErr == nil {
			wire = buildSSEFrameFromSuffix(h.hubEpoch, evt.Seq, evt.Type, bodySuffix)
		} else if encoded, err := EncodeSSEFrameWithEpoch(h.hubEpoch, evt); err == nil {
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
			h.eventRingHead, h.eventRingCount = (h.eventRingHead+1)%h.eventRingCap, h.eventRingCap
		}
	}
	for _, ch := range h.subList {
		select {
		case ch <- evt:
		default:
		}
	}
	if len(wire) > 0 {
		frame, dropped := SSEFrame{Seq: evt.Seq, Wire: wire}, false
		for subID, sub := range h.sseSubs {
			select {
			case sub.ch <- frame:
			default:
				delete(h.sseSubs, subID)
				close(sub.dropCh)
				close(sub.ch)
				h.telemetry.sseSlowOverflows.Add(1)
				h.telemetry.sseSlowDrops.Add(1)
				dropped = true
			}
		}
		if dropped {
			h.sseSubCount.Store(int32(len(h.sseSubs)))
		}
	}
	h.subsMu.Unlock()
	h.broadcastMu.Unlock()
	if pooledSuffix != nil && cap(*pooledSuffix) <= 64*1024 {
		*pooledSuffix = (*pooledSuffix)[:0]
		sseSuffixBufPool.Put(pooledSuffix)
	}
	if pushMode != pushModeSkip {
		h.publishLedgerFromLocalEvent(evt)
		h.notifyLocalLiveEvent(evt)
		if h.push != nil && pushMode != pushModeNoPush && !strings.HasPrefix(strings.TrimSpace(evt.BotID), "_") {
			if pushMode == pushModeForceAlert && evt.Type == "message" {
				h.push.EnqueueMessage(evt.BotID, evt.Payload, true)
			} else {
				h.push.EnqueueEvent(evt.Type, evt.BotID, evt.Payload)
			}
		}
	}
	if evt.Type == "task_updated" || evt.Type == "task_completed" {
		h.syncTaskStageCardFromEvent(evt)
	}
}
func (h *Hub) syncTaskStageCardFromEvent(evt Event) {
	if h == nil || h.store == nil {
		return
	}
	var botID, taskID, status string
	switch p := evt.Payload.(type) {
	case state.BotTask:
		botID, taskID, status = p.BotID, p.ID, string(p.Status)
	case *state.BotTask:
		if p != nil {
			botID, taskID, status = p.BotID, p.ID, string(p.Status)
		}
	}
	if botID == "" {
		botID = evt.BotID
	}
	if botID == "" || taskID == "" || status == "" {
		return
	}
	if updated, ok, err := h.store.UpdateTaskStageCard(botID, taskID, status); err == nil && ok {
		h.publishUpdatedMessage(updated)
	}
}
func (h *Hub) BroadcastLocalSSE(eventType, botID string, payload any) {
	if h == nil || eventType == "" {
		return
	}
	h.broadcastInternalWithMode(Event{Type: eventType, BotID: botID, Payload: payload}, pushModeSkip)
}
func (h *Hub) BroadcastUpdateStatus(payload any) {
	h.broadcast(Event{Type: "update_status", Payload: payload})
}
func (h *Hub) BroadcastEvent(eventType, botID string, payload any) {
	if h == nil || eventType == "" {
		return
	}
	h.broadcast(Event{Type: eventType, BotID: botID, Payload: payload})
}

var (
	processHostnameOnce sync.Once
	processHostnameVal  string
)

func cachedProcessHostname() string {
	processHostnameOnce.Do(func() {
		fallback, _ := os.Hostname()
		processHostnameVal = cmp.Or(fallback, "pebble")
	})
	return processHostnameVal
}

func (h *Hub) HostID() string {
	if h != nil && h.store != nil {
		return h.store.GetOrCreateHostID(cachedProcessHostname())
	}
	return cachedProcessHostname()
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
	changed, err := h.store.UpsertPushDeviceChanged(d)
	if err != nil {
		return err
	}
	if changed {
		h.publishMeshPushDeviceUpsert(d)
	}
	return nil
}
func (h *Hub) SetPushActivityToken(deviceID, activityKey, token string) error {
	if h.store == nil {
		return errors.New("state store unavailable")
	}
	changed, err := h.store.SetPushActivityTokenChanged(deviceID, activityKey, token)
	if err != nil {
		return err
	}
	if h.push != nil {
		h.push.OnActivityTokenRegistered(deviceID, activityKey, token)
	}
	if changed {
		h.publishMeshPushActivityToken(deviceID, activityKey, token)
	}
	return nil
}
func (h *Hub) DeletePushDevice(deviceID string) error {
	if h.store == nil {
		return errors.New("state store unavailable")
	}
	if err := h.store.DeletePushDevice(deviceID); err != nil {
		return err
	}
	h.publishMeshPushDeviceDelete(deviceID)
	return nil
}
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
