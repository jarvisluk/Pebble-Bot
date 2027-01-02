package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"bot-hub/internal/intranet"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
	"bot-hub/internal/update"
	"bot-hub/internal/web"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/coalesce"
	"github.com/jarvisluk/pebble-kit/compat"
	"github.com/jarvisluk/pebble-kit/mesh"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type RoutineScheduler interface {
	Status(botID string) map[string]scheduler.RoutineRuntimeStatus
	RunNow(ctx context.Context, botID, routineID string) (*state.RoutineRun, error)
	TriggerWebhook(ctx context.Context, botID, routineID, payload string) (*state.RoutineRun, error)
}
type HTTPServer struct {
	hub                                                                                                                                                                        *hub.Hub
	cfgMu                                                                                                                                                                      sync.RWMutex
	cfg                                                                                                                                                                        config.HTTPConfig
	deviceTokensGen                                                                                                                                                            uint64
	authIdx                                                                                                                                                                    atomic.Pointer[authTokenIndex]
	hasDynamicTokens                                                                                                                                                           atomic.Bool
	dynamicTokens                                                                                                                                                              sync.Map // [32]byte -> deviceTokenEntry
	dynamicRevokedTokens                                                                                                                                                       sync.Map // [32]byte -> struct{}
	dynamicTrustedPeers                                                                                                                                                        sync.Map // mesh.PeerID -> struct{}
	peerMeshTrustSnap                                                                                                                                                          atomic.Pointer[map[mesh.PeerID]struct{}]
	manifestTrustSnap                                                                                                                                                          atomic.Pointer[httpManifestTrustSnapshot]
	srv                                                                                                                                                                        *http.Server
	schedMu                                                                                                                                                                    sync.RWMutex
	sched                                                                                                                                                                      RoutineScheduler
	updaterMu                                                                                                                                                                  sync.RWMutex
	updater                                                                                                                                                                    *update.Manager
	updateApprovalTTL                                                                                                                                                          time.Duration
	bundleSem                                                                                                                                                                  chan struct{}
	peerAutoUpdateIdleOverride                                                                                                                                                 time.Duration
	peerAutoFollowCooldown                                                                                                                                                     time.Duration
	lastAutoFollowAt                                                                                                                                                           time.Time
	tailcat                                                                                                                                                                    tailcatServe
	tailscale                                                                                                                                                                  tailscaleServe
	meshHTTP                                                                                                                                                                   meshHTTPServe
	nodesOnce                                                                                                                                                                  sync.Once
	fallbackNodes                                                                                                                                                              *node.Registry
	deskCoordOnce                                                                                                                                                              sync.Once
	fallbackDesk                                                                                                                                                               *desktop.Coordinator
	desktopSessionCoordsMu                                                                                                                                                     sync.Mutex
	desktopSessionCoords                                                                                                                                                       map[string]*desktop.SessionCoordinator
	deskPoolOnce                                                                                                                                                               sync.Once
	fallbackEngineMu                                                                                                                                                           sync.Mutex
	fallbackEngine                                                                                                                                                             *desktop.EnginePool
	fallbackStatusEngine                                                                                                                                                       *desktop.Engine
	syncOnce                                                                                                                                                                   sync.Once
	syncSvc                                                                                                                                                                    *syncer.Syncer
	portableCache                                                                                                                                                              portableExportCache
	frameCachePtr                                                                                                                                                              atomic.Pointer[desktopFrameCache]
	gitHandlerOnce                                                                                                                                                             sync.Once
	gitHandler                                                                                                                                                                 *project.SmartHTTPHandler
	ensuredProjectMirrors                                                                                                                                                      sync.Map // projectID -> struct{}
	localGitProxyMu                                                                                                                                                            sync.Mutex
	localGitProxies                                                                                                                                                            map[localGitProxyKey]*cachedLocalGitProxy
	standbyMirrorBackoffMu                                                                                                                                                     sync.Mutex
	standbyMirrorBackoffs                                                                                                                                                      map[string]*standbyMirrorBackoffState
	fleetOnce                                                                                                                                                                  sync.Once
	fleetRt                                                                                                                                                                    *cluster.FleetRuntime
	fleetObsMu                                                                                                                                                                 sync.Mutex
	fleetPeerObs                                                                                                                                                               map[string]cluster.PeerObservation
	peerLANWebURLs                                                                                                                                                             map[string]string
	fleetOfferDedupMu                                                                                                                                                          sync.Mutex
	fleetOfferLastAt                                                                                                                                                           map[string]time.Time
	fleetWakeMu                                                                                                                                                                sync.Mutex
	fleetWakeCh                                                                                                                                                                chan struct{}
	fleetLastWake                                                                                                                                                              time.Time
	clusterMu                                                                                                                                                                  sync.Mutex
	hostIdentity                                                                                                                                                               *cluster.HostIdentity
	manifestState                                                                                                                                                              *cluster.ClusterManifest
	autoSyncMu                                                                                                                                                                 sync.Mutex
	autoSyncRunning                                                                                                                                                            bool
	autoSyncInFlight                                                                                                                                                           atomic.Bool
	autoSyncIntervalOverride                                                                                                                                                   time.Duration
	warmAsyncTimeoutOverride                                                                                                                                                   time.Duration
	warmConfirmTimeoutOverride                                                                                                                                                 time.Duration
	warmConfirmBackoffOverride                                                                                                                                                 time.Duration
	warmControlTimeoutOverride                                                                                                                                                 time.Duration
	voiceASRForwardTimeoutOverride                                                                                                                                             time.Duration
	voiceASRFailoverTimeoutOverride                                                                                                                                            time.Duration
	fastSyncMu                                                                                                                                                                 sync.Mutex
	fastSyncTimer                                                                                                                                                              *time.Timer
	fastSyncRunning, fastSyncPortable, fastSyncSettingsOnly, fastSyncMessages, fastSyncEventLog, fastSyncReadState, fastSyncCompaction, fastSyncPinnedArtifacts, fastSyncFiles bool
	fastSyncLastPortableDone                                                                                                                                                   time.Time
	fastSyncLastMsgDone                                                                                                                                                        time.Time
	fastSyncBotIDs                                                                                                                                                             map[string]struct{}
	fastSyncMsgUIDs                                                                                                                                                            map[string]struct{}
	fastSyncDebounceOverride                                                                                                                                                   time.Duration
	fastSyncDispatcher                                                                                                                                                         *coalesce.PeerDispatcher[string, fastPeerSyncTask]
	fastSyncSentHashMu                                                                                                                                                         sync.Mutex
	fastSyncLastSentHash                                                                                                                                                       map[string]string
	settingsTopoCacheMu                                                                                                                                                        sync.Mutex
	settingsTopoCachedAt                                                                                                                                                       time.Time
	settingsTopoGen                                                                                                                                                            uint64
	settingsTopoRefreshing                                                                                                                                                     bool
	settingsTopoWaitCh                                                                                                                                                         chan struct{}
	settingsTopoHarnesses                                                                                                                                                      []hub.HarnessInfo
	settingsTopoMeshPeers                                                                                                                                                      []meshPeerView
	settingsTopoLocalCap                                                                                                                                                       execplane.PeerCapability
	settingsTopoCapsByID                                                                                                                                                       map[string]execplane.PeerCapability
	settingsTopoExtraCaps                                                                                                                                                      []execplane.PeerCapability
	settingsTopoComputeOverride                                                                                                                                                func(context.Context) (settingsTopoSnapshot, int64, int64)
	modelsCache                                                                                                                                                                modelsCacheState
	peerDesktopStateMu                                                                                                                                                         sync.Mutex
	peerDesktopStateCache                                                                                                                                                      map[string]*peerDesktopStateCacheEntry
	localDeskStatus                                                                                                                                                            localDeskStatusCacheState
	intranetServicesMu                                                                                                                                                         sync.Mutex
	intranetServicesCache                                                                                                                                                      map[intranetServicesCacheKey]*intranetServicesCacheEntry
	intranetServicesGen                                                                                                                                                        uint64
	reconnectSyncMu                                                                                                                                                            sync.Mutex
	reconnectSyncInFlight                                                                                                                                                      map[string]bool
	liveSyncMu                                                                                                                                                                 sync.Mutex
	liveSyncHeartbeatTimer                                                                                                                                                     *time.Timer
	liveReaperRunning                                                                                                                                                          bool
	liveSyncActiveBots                                                                                                                                                         map[string]bool
	liveSyncPeerBackoff                                                                                                                                                        map[string]time.Time
	liveSyncNeedsReconcile                                                                                                                                                     map[string]bool
	liveSyncOfflinePeers                                                                                                                                                       map[string]bool
	liveSyncMeshIDCache                                                                                                                                                        map[string]mesh.PeerID
	liveSyncCoalescer                                                                                                                                                          *coalesce.LeadingCoalescer[liveSyncPending]
	liveSyncDispatcher                                                                                                                                                         *coalesce.PeerDispatcher[string, livePeerPayload]
	liveSyncDebounceOverride                                                                                                                                                   time.Duration
	liveSyncHeartbeatOverride                                                                                                                                                  time.Duration
	liveSyncReapOverride                                                                                                                                                       time.Duration
	peerOfflineConfirmMu                                                                                                                                                       sync.Mutex
	peerOfflineTimers                                                                                                                                                          map[mesh.PeerID]*time.Timer
	peerOfflineConfirmGraceOverride                                                                                                                                            time.Duration
	meshReplayMu                                                                                                                                                               sync.Mutex
	meshReplayLastGen                                                                                                                                                          uint64
	meshReplayLastRemoteGen                                                                                                                                                    uint64
	meshReplayInit                                                                                                                                                             bool
	meshReplayDirty                                                                                                                                                            bool
	meshReplayDirtyMinHLC                                                                                                                                                      eventlog.HLC
	meshReplayPendingMinHLC                                                                                                                                                    eventlog.HLC
	meshReplayWantMedia                                                                                                                                                        bool
	meshReplayMediaDirty                                                                                                                                                       bool
	mediaEnsureSF                                                                                                                                                              singleflightGroup[string, bool]
	wsFileEnsureSF                                                                                                                                                             singleflightGroup[string, bool]
	mediaTicketsMu                                                                                                                                                             sync.RWMutex
	mediaTickets                                                                                                                                                               map[string]mediaTicket
	fileTicketsMu                                                                                                                                                              sync.RWMutex
	fileTickets                                                                                                                                                                map[string]fileTicket
	mediaServeCache                                                                                                                                                            mediaServeCache
	wsFileContentCache                                                                                                                                                         wsFileContentCache
	baseMu                                                                                                                                                                     sync.Mutex
	baseCtx                                                                                                                                                                    context.Context
	baseCancel                                                                                                                                                                 context.CancelFunc
	wsWG, bgWG                                                                                                                                                                 sync.WaitGroup
	sseResetMu                                                                                                                                                                 sync.Mutex
	sseReset                                                                                                                                                                   chan struct{}
	sseClosed                                                                                                                                                                  bool
	sseConns                                                                                                                                                                   map[uint64]*sseDeadlineGuard
	sseConnSeq                                                                                                                                                                 uint64
	sseClientPresenceMu                                                                                                                                                        sync.Mutex
	sseClientPresenceCounts                                                                                                                                                    map[string]int
	presenceSyncMu                                                                                                                                                             sync.Mutex
	presenceSyncTimer                                                                                                                                                          *time.Timer
	presenceSyncOrigin                                                                                                                                                         string
	presenceSyncSnap                                                                                                                                                           []hub.ClientPresence
	presenceSyncDebounceOverride                                                                                                                                               time.Duration
	virtualSupOnce                                                                                                                                                             sync.Once
	virtualSup                                                                                                                                                                 bool
	hevcSupportedOverride                                                                                                                                                      *bool
	v2ViewersMu                                                                                                                                                                sync.Mutex
	v2Viewers                                                                                                                                                                  map[string]int
	v2MaxViewers                                                                                                                                                               int
	v2LocalHooks                                                                                                                                                               *desktopV2LocalHooks
	activeVideoStreamsMu                                                                                                                                                       sync.Mutex
	activeVideoStreamTargets                                                                                                                                                   map[string]int
	activeVideoStreamsCount                                                                                                                                                    atomic.Int64
	nodeVideoMu                                                                                                                                                                sync.Mutex
	nodeVideoPending                                                                                                                                                           map[string]*nodeVideoRendezvousEntry
	diagLogsOnce                                                                                                                                                               sync.Once
	fallbackDiagLogs                                                                                                                                                           *diaglog.Store
	diagHostNameOnce                                                                                                                                                           sync.Once
	diagHostName                                                                                                                                                               string
	diagHTTPHandlerOnce                                                                                                                                                        sync.Once
	diagHTTPHandler                                                                                                                                                            *diaglog.HTTPHandler
	speedtestHandlerOnce                                                                                                                                                       sync.Once
	speedtestHandler                                                                                                                                                           *diaglog.SpeedtestHandler
	meshBridgeMu                                                                                                                                                               sync.Mutex
	meshBridgeClosed                                                                                                                                                           bool
	meshBridge                                                                                                                                                                 *DesktopMeshBridge
	peerMeshMu                                                                                                                                                                 sync.Mutex
	peerMeshEndpoints                                                                                                                                                          map[string]peerMeshEndpoint
	peerMeshUpgradeAt                                                                                                                                                          map[mesh.PeerID]time.Time
	peerMeshUpgrading                                                                                                                                                          map[mesh.PeerID]chan struct{}
	activeMeshSync                                                                                                                                                             map[mesh.PeerID]int
	meshSyncSF                                                                                                                                                                 singleflightGroup[mesh.PeerID, MeshSyncPeerResult]
	meshSyncFailCache                                                                                                                                                          map[mesh.PeerID]meshSyncFailure
	meshPeerSyncMetrics                                                                                                                                                        map[string]*meshPeerSyncState
	lastMeshSync                                                                                                                                                               *MeshSyncSnapshot
	httpLatencyOnce                                                                                                                                                            sync.Once
	httpLatency                                                                                                                                                                *diaglog.LatencyRegistry
	deskPoolStatsMu                                                                                                                                                            sync.Mutex
	deskPoolStatsPool                                                                                                                                                          *desktop.EnginePool
	deskPoolStatsVal                                                                                                                                                           desktop.EnginePoolRuntimeStats
	deskPoolStatsAt                                                                                                                                                            time.Time
	meshOnboard                                                                                                                                                                meshOnboardingState
	intranetOnce                                                                                                                                                               sync.Once
	intranetScanner                                                                                                                                                            *intranet.Scanner
	intranetSessions                                                                                                                                                           *intranet.SessionManager
	intranetForwards                                                                                                                                                           *intranet.ForwardManager
	intranetMesh                                                                                                                                                               *intranet.MeshServer
	startedAt                                                                                                                                                                  time.Time
	healthNowFn                                                                                                                                                                func() time.Time
	healthHarnessesFn                                                                                                                                                          func(context.Context) []hub.HarnessInfo
	healthCacheTTL                                                                                                                                                             time.Duration
	healthCache                                                                                                                                                                healthReportCacheState
	harnessesCacheTTL                                                                                                                                                          time.Duration
	harnessesCache                                                                                                                                                             harnessesCacheState
	harnessesComputeFn                                                                                                                                                         func(context.Context, bool) (peerHarnessesResponse, error)
	botMsgHTTPMu                                                                                                                                                               sync.Mutex
	botMsgHTTPSeq                                                                                                                                                              uint64
	botMsgHTTPCache                                                                                                                                                            map[botMsgHTTPCacheKey]botMsgHTTPCacheEntry
	directMeshLinkMu                                                                                                                                                           sync.Mutex
	directMeshLinkVal                                                                                                                                                          string
	directMeshLinkExp                                                                                                                                                          time.Time
	meshEntryLinksVal                                                                                                                                                          []string
	meshEntryLinksExp                                                                                                                                                          time.Time
	bootstrapCache                                                                                                                                                             bootstrapSubCache
	ownerAuthMu                                                                                                                                                                sync.RWMutex
	ownerAuthVerifier                                                                                                                                                          OwnerAuthVerifier
	ownerAuthTimeout                                                                                                                                                           time.Duration
	ownerAuthClock                                                                                                                                                             func() time.Time
	ownerPINLockout                                                                                                                                                            ownerPINLockoutState
	loginLimiter                                                                                                                                                               *ipRateLimiter
	meshJoinLimiter                                                                                                                                                            *ipRateLimiter
}
type botMsgHTTPCacheKey struct {
	botID string
	limit int
}
type botMsgHTTPCacheEntry struct {
	epoch           string
	ver, rewriteVer uint64
	etag            string
	etagVal         []string
	weakETagVal     []string
	lastAccess      uint64
	raw, gz         []byte
}
type mediaTicket struct {
	mediaID   string
	expiresAt time.Time
}
type fileTicket struct {
	botID, relPath string
	expiresAt      time.Time
}

func (s *HTTPServer) SetScheduler(sched RoutineScheduler) {
	s.schedMu.Lock()
	s.sched = sched
	s.schedMu.Unlock()
	if tsSetter, ok := sched.(interface {
		SetTailscaleDialer(func(context.Context, string) (net.Conn, error))
	}); ok {
		tsSetter.SetTailscaleDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			s.tailscale.mu.Lock()
			n := s.tailscale.node
			s.tailscale.mu.Unlock()
			if n != nil {
				return n.Dial(ctx, addr)
			}
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		})
	}
}
func (s *HTTPServer) scheduler() RoutineScheduler {
	s.schedMu.RLock()
	defer s.schedMu.RUnlock()
	return s.sched
}
func (s *HTTPServer) SetUpdater(u *update.Manager) {
	s.updaterMu.Lock()
	s.updater = u
	s.updaterMu.Unlock()
	s.invalidateBootstrapSubCache("update")
	if s.hub != nil && u != nil {
		s.hub.SetUpdateRollbackProvider(u.RollbackEvent)
	}
}
func (s *HTTPServer) apiToken() string {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg.APIToken
}
func (s *HTTPServer) webhookSecret() string {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return strings.TrimSpace(s.cfg.WebhookSecret)
}
func (s *HTTPServer) hasWebhookSecretForPath(reqPath string) bool {
	if s.webhookSecret() != "" {
		return true
	}
	if s.hub == nil {
		return false
	}
	cp := cleanAPIPath(reqPath)
	const prefix = "/hooks/"
	if !strings.HasPrefix(cp, prefix) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(cp, prefix), "/")
	if len(parts) != 3 || parts[1] != "routines" || parts[0] == "" || parts[2] == "" {
		return false
	}
	list, err := s.hub.ListRoutines(parts[0])
	if err != nil {
		return false
	}
	for _, sc := range list {
		if sc.EffectiveID() == parts[2] {
			return sc.IsEnabled() && sc.WebhookTrigger && strings.TrimSpace(sc.WebhookSecret) != ""
		}
	}
	return false
}
func (s *HTTPServer) serverBaseContext() context.Context {
	s.baseMu.Lock()
	defer s.baseMu.Unlock()
	if s.baseCtx == nil {
		s.baseCtx, s.baseCancel = context.WithCancel(context.Background())
	}
	return s.baseCtx
}
func (s *HTTPServer) cancelBaseContext() {
	s.baseMu.Lock()
	if s.baseCtx == nil {
		s.baseCtx, s.baseCancel = context.WithCancel(context.Background())
	}
	cancel := s.baseCancel
	s.baseMu.Unlock()
	if cancel != nil {
		cancel()
	}
}
func (s *HTTPServer) sseResetChan() <-chan struct{} {
	s.sseResetMu.Lock()
	defer s.sseResetMu.Unlock()
	if s.sseReset == nil {
		s.sseReset = make(chan struct{})
		if s.sseClosed {
			close(s.sseReset)
		}
	}
	return s.sseReset
}
func (s *HTTPServer) notifyTokenChanged(token string) {
	s.closeAllSSE(false)
	s.syncSystemTailscaleListenerAsync()
	if fn := OnAPITokenChanged; fn != nil {
		fn(token)
	}
}
func NewHTTPServer(h *hub.Hub, cfg config.HTTPConfig) *HTTPServer {
	if len(cfg.DeviceTokens) > 0 {
		cloned := make([]config.DeviceTokenConfig, len(cfg.DeviceTokens))
		for i, dt := range cfg.DeviceTokens {
			if len(dt.Scopes) > 0 {
				dt.Scopes = append([]string(nil), dt.Scopes...)
			}
			cloned[i] = dt
		}
		cfg.DeviceTokens = cloned
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	s := &HTTPServer{hub: h, cfg: cfg, bundleSem: make(chan struct{}, 3), baseCtx: baseCtx, baseCancel: baseCancel, sseReset: make(chan struct{}), startedAt: time.Now().UTC(), healthCacheTTL: defaultHealthCacheTTL, harnessesCacheTTL: defaultHarnessesCacheTTL, loginLimiter: newIPRateLimiter(10, 6*time.Second), meshJoinLimiter: newIPRateLimiter(10, 6*time.Second)}
	s.rebuildAuthTokenIndexLocked()
	if h != nil {
		if cfgSnap := h.Config(); cfgSnap != nil && strings.TrimSpace(cfgSnap.ProjectRoot) != "" && h.Store() != nil {
			syncer.ReconcileManagedWorkspaceArtifacts(cfgSnap.ProjectRoot, s.selfHostID(), h.Store())
		}
		h.SetUpdateConfigHook(func(patch update.ConfigPatch) error {
			_, err := s.updateManager().UpdateConfig(patch)
			if err == nil {
				s.invalidateBootstrapSubCache("update")
			}
			return err
		})
		h.SetLocalUpdateStatusHook(func() *update.Status {
			st := s.updateManager().Status()
			return &st
		})
		h.SetRemoteUpdateConfigHook(func(ctx context.Context, hostID string, patch update.ConfigPatch) error {
			cleanID := normalizePeerTargetID(hostID)
			if s.isSelfPeerTarget(cleanID) {
				_, err := s.updateManager().UpdateConfig(patch)
				if err == nil {
					s.invalidateBootstrapSubCache("update")
				}
				return err
			}
			var resp update.Status
			if err := s.callPeerJSON(ctx, cleanID, http.MethodPatch, "/api/update/config", patch, &resp); err != nil {
				return fmt.Errorf("update settings on host %q failed (host offline or unreachable): %w", cleanID, err)
			}
			return nil
		})
		h.SetRemoteNodePriorityHook(func(nodeID string, tier *string, weight *int) error {
			_, err := s.nodes().SetPriority(nodeID, tier, weight)
			return err
		})
		h.SetRemoteHostSettingsHooks(
			func(ctx context.Context, hostID string) (*hub.RemoteHostSettingsSnapshot, error) {
				cleanID := normalizePeerTargetID(hostID)
				if s.isSelfPeerTarget(cleanID) {
					st := s.updateManager().Status()
					return &hub.RemoteHostSettingsSnapshot{
						HostID:                  s.selfHostID(),
						Name:                    s.localDeviceDisplayName(),
						Node:                    s.hub.NodeSettings(),
						Desktop:                 s.hub.DesktopSharingSnapshot(),
						IntranetAllowPeerAccess: s.peerIntranetAllowed(),
						LocalAsr:                s.hub.HostLocalASRConfig(),
						LocalEmbed:              s.hub.HostLocalEmbedConfig(),
						Update:                  &st,
					}, nil
				}
				var hs hostSettingsResponse
				if err := s.callPeerJSON(ctx, cleanID, http.MethodGet, "/api/host/settings", nil, &hs); err != nil {
					return nil, err
				}
				snap := &hub.RemoteHostSettingsSnapshot{
					HostID:                  cmp.Or(strings.TrimSpace(hs.HostID), cleanID),
					Name:                    cmp.Or(strings.TrimSpace(hs.Name), strings.TrimSpace(hs.Node.Name), cleanID),
					Node:                    hs.Node,
					Desktop:                 hs.Desktop,
					IntranetAllowPeerAccess: hs.Intranet.AllowPeerAccess,
					LocalAsr:                hs.LocalAsr,
					LocalEmbed:              hs.LocalEmbed,
				}
				var updSt update.Status
				if err := s.callPeerJSON(ctx, cleanID, http.MethodGet, "/api/update", nil, &updSt); err == nil {
					snap.Update = &updSt
				}
				return snap, nil
			},
			func(ctx context.Context, hostID string, patch hub.RemoteHostSettingsPatch) error {
				cleanID := normalizePeerTargetID(hostID)
				if s.isSelfPeerTarget(cleanID) {
					return nil
				}
				body := hostSettingsPatch{
					LocalAsr:   patch.LocalAsr,
					LocalEmbed: patch.LocalEmbed,
				}
				if patch.NodeName != nil || patch.PriorityTier != nil || patch.PriorityWeight != nil || patch.Permissions != nil || patch.MaxPermissionMode != nil {
					body.Node = &settingsNodePatch{
						Name:              patch.NodeName,
						PriorityTier:      patch.PriorityTier,
						PriorityWeight:    patch.PriorityWeight,
						Permissions:       patch.Permissions,
						MaxPermissionMode: patch.MaxPermissionMode,
					}
				}
				if patch.AllowPeerView != nil || patch.AllowPeerControl != nil {
					body.Desktop = &settingsDesktopPatch{
						AllowPeerView:    patch.AllowPeerView,
						AllowPeerControl: patch.AllowPeerControl,
					}
				}
				if patch.AllowPeerIntranet != nil {
					body.Intranet = &settingsIntranetPatch{
						AllowPeerAccess: patch.AllowPeerIntranet,
					}
				}
				var hs hostSettingsResponse
				if err := s.callPeerJSON(ctx, cleanID, http.MethodPatch, "/api/host/settings", body, &hs); err != nil {
					// Fallback to thin node priority/gate update when only node fields were patched.
					if patch.LocalAsr == nil && patch.LocalEmbed == nil && patch.AllowPeerView == nil && patch.AllowPeerControl == nil && patch.AllowPeerIntranet == nil && patch.NodeName == nil && s.nodes() != nil {
						if _, nErr := s.nodes().UpdateNodeConfig(ctx, cleanID, node.NodeConfigUpdatePayload{
							PriorityTier:      patch.PriorityTier,
							PriorityWeight:    patch.PriorityWeight,
							Permissions:       patch.Permissions,
							MaxPermissionMode: patch.MaxPermissionMode,
						}); nErr == nil {
							s.invalidateSettingsTopoCache()
							s.hub.BroadcastEvent("cluster_status", "", map[string]any{"nodeId": cleanID})
							return nil
						}
					}
					return fmt.Errorf("apply host settings on %q failed (host offline or unreachable): %w", cleanID, err)
				}
				s.invalidateSettingsTopoCache()
				s.invalidateBootstrapSubCache("settings")
				s.wakeFleetHeartbeat()
				s.hub.BroadcastEvent("settings_changed", "", map[string]any{"section": "node", "peerId": cleanID})
				s.hub.BroadcastEvent("cluster_status", "", map[string]any{"peerId": cleanID})
				return nil
			},
		)
		h.SetRemoteTerminalHook(s.openPeerTerminal)
		h.SetPeerQuotaFetcher(s.fetchPeerQuotasForAlerts)
		h.SetOnVaultChanged(s.triggerAsyncVaultSync)
		h.SetRemoteWorkspaceHooks(s.addRemoteWorkspaceViaHTTP, s.grantRemoteWorkspaceOnceViaHTTP)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api/health", s.handleAPIHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/bots", s.handleListBots)
	mux.HandleFunc("GET /api/bootstrap", s.handleBootstrap)
	mux.HandleFunc("POST /api/auth/upgrade-device-token", s.handleUpgradeDeviceToken)
	mux.HandleFunc("POST /api/bots", s.handleCreateBotWithMeta)
	mux.HandleFunc("GET /api/bots/trash", s.handleListTrashedBots)
	mux.HandleFunc("POST /api/bots/trash/{id}/restore", s.handleRestoreTrashedBotWithMeta)
	mux.HandleFunc("DELETE /api/bots/trash/{id}", s.handlePurgeTrashedBot)
	mux.HandleFunc("GET /api/bots/{id}", s.handleBotDetail)
	mux.HandleFunc("GET /api/bots/{id}/messages", s.handleBotMessages)
	mux.HandleFunc("PUT /api/bots/{id}/read", s.handleBotReadPut)
	mux.HandleFunc("PUT /api/presence", s.handlePresencePut)
	mux.HandleFunc("GET /api/search/messages", s.handleSearchMessages)
	mux.HandleFunc("POST /api/bots/{id}/messages/forward", s.handleForwardMessages)
	mux.HandleFunc("POST /api/bots/{id}/messages/{msgId}/forward", s.handleForwardMessage)
	mux.HandleFunc("GET /api/bots/{id}/collab/{peerId}", s.handleBotCollabMessages)
	mux.HandleFunc("POST /api/bots/{id}/message", s.handleMessage)
	mux.HandleFunc("POST /api/bots/{id}/outbound", s.handleOutboundMessage)
	mux.HandleFunc("GET /api/bots/{id}/commands", s.handleBotCommands)
	mux.HandleFunc("GET /api/bots/{id}/mentions", s.handleBotMentions)
	mux.HandleFunc("GET /api/bots/{id}/attachments", s.handleListAttachments)
	mux.HandleFunc("POST /api/bots/{id}/attachments", s.handleUploadAttachment)
	mux.HandleFunc("POST /api/bots/{id}/attachments/check", s.handleCheckAttachmentHash)
	mux.HandleFunc("DELETE /api/bots/{id}/attachments/{attId}", s.handleDeleteStagedAttachment)
	mux.HandleFunc("POST /api/bots/{id}/attachments/{attId}/materialize", s.handleMaterializeAttachment)
	mux.HandleFunc("POST /api/bots/{id}/attachments/uploads", s.handleInitChunkedUpload)
	mux.HandleFunc("PUT /api/bots/{id}/attachments/uploads/{uploadId}", s.handleAppendUploadChunk)
	mux.HandleFunc("POST /api/bots/{id}/attachments/uploads/{uploadId}/complete", s.handleCompleteChunkedUpload)
	mux.HandleFunc("DELETE /api/bots/{id}/attachments/uploads/{uploadId}", s.handleAbortChunkedUpload)
	mux.HandleFunc("GET /api/bots/{id}/files", s.handleBotFilesList)
	mux.HandleFunc("GET /api/bots/{id}/files/content", s.handleBotFileContent)
	mux.HandleFunc("POST /api/bots/{id}/files/ticket", s.handleBotFileTicket)
	mux.HandleFunc("GET /api/bots/{id}/files/raw", s.handleBotFileRaw)
	mux.HandleFunc("GET /api/bots/{id}/pinned-artifacts", s.handleListPinnedArtifacts)
	mux.HandleFunc("POST /api/bots/{id}/pinned-artifacts", s.handlePinArtifact)
	mux.HandleFunc("POST /api/bots/{id}/pinned-artifacts/unpin", s.handleUnpinArtifact)
	mux.HandleFunc("POST /api/bots/{id}/stage", s.handleBotStageOpen)
	mux.HandleFunc("GET /api/bots/{id}/terminals", s.handleListBotTerminals)
	mux.HandleFunc("POST /api/bots/{id}/terminals", s.handleCreateBotTerminal)
	mux.HandleFunc("POST /api/bots/{id}/terminals/run", s.handleRunBotTerminal)
	mux.HandleFunc("GET /api/terminals/targets", s.handleTerminalTargets)
	mux.HandleFunc("POST /api/terminals/{termId}/exec", s.handleTerminalExec)
	mux.HandleFunc("POST /api/terminals/{termId}/handback", s.handleTerminalHandback)
	mux.HandleFunc("GET /api/terminals/{termId}/output", s.handleTerminalOutput)
	mux.HandleFunc("GET /api/terminals/{termId}/ws", s.handleTerminalWS)
	mux.HandleFunc("DELETE /api/terminals/{termId}", s.handleDeleteTerminal)
	mux.HandleFunc("POST /api/media/{id}/ticket", s.handleMediaTicket)
	mux.HandleFunc("GET /api/media/{id}/preview", s.handleMediaPreview)
	mux.HandleFunc("GET /api/media/{id}", s.handleMedia)
	mux.HandleFunc("POST /api/bots/{id}/reset", s.handleReset)
	mux.HandleFunc("POST /api/bots/{id}/rotate", s.handleRotate)
	mux.HandleFunc("POST /api/bots/{id}/checkpoint", s.handleCheckpointSession)
	mux.HandleFunc("GET /api/bots/{id}/context-status", s.handleGetContextStatus)
	mux.HandleFunc("GET /api/bots/{id}/compaction-blocks", s.handleListCompactionBlocks)
	mux.HandleFunc("POST /api/bots/{id}/compaction-blocks/{blockId}/expand", s.handleExpandCompactedBlock)
	mux.HandleFunc("GET /api/bots/{id}/context-receipts", s.handleListContextReceipts)
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("GET /api/bots/{id}/sessions", s.handleListBotSessions)
	mux.HandleFunc("GET /api/wakeups", s.handleListWakeups)
	mux.HandleFunc("POST /api/wakeups", s.handleScheduleWakeup)
	mux.HandleFunc("POST /api/wakeups/{id}/fire", s.handleFireWakeupNow)
	mux.HandleFunc("DELETE /api/wakeups/{id}", s.handleCancelWakeup)
	mux.HandleFunc("GET /api/sessions/{sessionId}", s.handleRecallSession)
	mux.HandleFunc("GET /api/bots/{id}/sessions/{sessionId}", s.handleRecallBotSession)
	mux.HandleFunc("GET /api/history", s.handleSearchHistory)
	mux.HandleFunc("GET /api/bots/{id}/history", s.handleSearchBotHistory)
	mux.HandleFunc("GET /api/cache-windows", s.handleListCacheWindows)
	mux.HandleFunc("POST /api/cache-windows/probe", s.handleStartCacheProbe)
	mux.HandleFunc("POST /api/cache-windows/probe/cancel", s.handleCancelCacheProbe)
	mux.HandleFunc("POST /api/cache-windows/profile/delete", s.handleDeleteCacheProfile)
	mux.HandleFunc("GET /api/context-stats", s.handleContextStats)
	mux.HandleFunc("GET /api/memory", s.handleMemorySearch)
	mux.HandleFunc("POST /api/memory", s.handleMemorySave)
	mux.HandleFunc("GET /api/memory/index", s.handleMemoryIndexGet)
	mux.HandleFunc("PUT /api/memory/index", s.handleMemoryIndexPut)
	mux.HandleFunc("GET /api/memory/status", s.handleMemoryStatus)
	mux.HandleFunc("GET /api/memory/local-embed", s.handleMemoryLocalEmbedStatus)
	mux.HandleFunc("POST /api/memory/local-embed/install", s.handleMemoryLocalEmbedInstall)
	mux.HandleFunc("POST /api/memory/local-embed/cancel", s.handleMemoryLocalEmbedCancel)
	mux.HandleFunc("POST /api/memory/local-embed/uninstall", s.handleMemoryLocalEmbedUninstall)
	mux.HandleFunc("POST /api/memory/local-embed/stop", s.handleMemoryLocalEmbedStop)
	mux.HandleFunc("POST /api/memory/vectors/lookup", s.handleMemoryVectorsLookup)
	mux.HandleFunc("POST /api/memory/dream", s.handleMemoryDream)
	mux.HandleFunc("POST /api/memory/reindex", s.handleMemoryReindex)
	mux.HandleFunc("POST /api/memory/import/magpie", s.handleMemoryImportMagpie)
	mux.HandleFunc("POST /api/memory/import/preview", s.handleMemoryImportPreview)
	mux.HandleFunc("POST /api/memory/import/commit", s.handleMemoryImportCommit)
	mux.HandleFunc("POST /api/memory/import/rollback", s.handleMemoryImportRollback)
	mux.HandleFunc("GET /api/memory/{id}", s.handleMemoryGet)
	mux.HandleFunc("PATCH /api/memory/{id}", s.handleMemoryPatch)
	mux.HandleFunc("DELETE /api/memory/{id}", s.handleMemoryDelete)
	mux.HandleFunc("PATCH /api/bots/{id}", s.handleUpdateBotWithMeta)
	mux.HandleFunc("POST /api/bots/{id}/validate", s.handleValidateBot)
	mux.HandleFunc("GET /api/bots/{id}/preflight", s.handleBotPreflight)
	mux.HandleFunc("POST /api/bots/{id}/bootstrap", s.handleBotBootstrap)
	mux.HandleFunc("DELETE /api/bots/{id}", s.handleDeleteBotWithTombstone)
	mux.HandleFunc("POST /api/bots/{id}/interrupt", s.handleInterrupt)
	mux.HandleFunc("POST /api/bots/{id}/composer-prediction/clear", s.handleClearComposerPrediction)
	mux.HandleFunc("POST /api/bots/{id}/composer-prediction/trigger", s.handleTriggerComposerPrediction)
	mux.HandleFunc("DELETE /api/bots/{id}/queue/{itemId}", s.handleBotQueueDelete)
	mux.HandleFunc("PATCH /api/bots/{id}/queue/{itemId}", s.handleBotQueueUpdate)
	mux.HandleFunc("POST /api/bots/{id}/queue/{itemId}/steer", s.handleBotQueueSteer)
	mux.HandleFunc("POST /api/bots/{id}/queue/resume", s.handleBotQueueResume)
	mux.HandleFunc("GET /api/bots/{id}/project-focus", s.handleGetBotProjectFocus)
	mux.HandleFunc("POST /api/bots/{id}/project-focus", s.handleSetBotProjectFocus)
	mux.HandleFunc("GET /api/bots/{id}/host", s.handleGetBotHost)
	mux.HandleFunc("POST /api/bots/{id}/host", s.handleSetBotHost)
	mux.HandleFunc("GET /api/questions", s.handleQuestions)
	mux.HandleFunc("POST /api/questions/{id}/reply", s.handleQuestionReply)
	mux.HandleFunc("GET /api/approvals", s.handleApprovals)
	mux.HandleFunc("POST /api/approvals/{id}/reply", s.handleApprovalReply)
	mux.HandleFunc("GET /api/secrets", s.handleSecretsList)
	mux.HandleFunc("POST /api/bots/{id}/secrets", s.handleBotSecretRequest)
	mux.HandleFunc("POST /api/secrets/{id}/respond", s.handleSecretRespond)
	mux.HandleFunc("DELETE /api/secrets/{id}", s.handleSecretRevoke)
	mux.HandleFunc("GET /api/vault/status", s.handleVaultStatus)
	mux.HandleFunc("POST /api/vault/config", s.handleVaultConfig)
	mux.HandleFunc("POST /api/vault/install-agent", s.handleVaultInstallAgent)
	mux.HandleFunc("GET /api/vault/items", s.handleVaultListItems)
	mux.HandleFunc("POST /api/vault/items", s.handleVaultCreateItem)
	mux.HandleFunc("POST /api/vault/items/check-duplicate", s.handleVaultCheckDuplicate)
	mux.HandleFunc("PATCH /api/vault/items/{id}", s.handleVaultUpdateItem)
	mux.HandleFunc("DELETE /api/vault/items/{id}", s.handleVaultDeleteItem)
	mux.HandleFunc("POST /api/vault/items/{id}/reveal", s.handleVaultRevealItem)
	mux.HandleFunc("POST /api/vault/dedup/scan", s.handleVaultDedupScan)
	mux.HandleFunc("POST /api/vault/dedup/preview", s.handleVaultDedupPreview)
	mux.HandleFunc("POST /api/vault/dedup/merge", s.handleVaultDedupMerge)
	mux.HandleFunc("GET /api/vault/dedup/ignores", s.handleVaultDedupIgnoresList)
	mux.HandleFunc("POST /api/vault/dedup/ignores", s.handleVaultDedupIgnoresAdd)
	mux.HandleFunc("DELETE /api/vault/dedup/ignores", s.handleVaultDedupIgnoresDelete)
	mux.HandleFunc("GET /api/vault/conflicts", s.handleVaultListConflicts)
	mux.HandleFunc("GET /api/vault/conflicts/{id}", s.handleVaultGetConflict)
	mux.HandleFunc("POST /api/vault/conflicts/{id}/resolve", s.handleVaultResolveConflict)
	mux.HandleFunc("POST /api/vault/checkout", s.handleVaultCheckout)
	mux.HandleFunc("POST /api/vault/passkey/assert", s.handleVaultPasskeyAssert)
	mux.HandleFunc("POST /api/vault/otp", s.handleVaultOTP)
	mux.HandleFunc("POST /api/vault/import", s.handleVaultImport)
	mux.HandleFunc("GET /api/vault/import/browsers", s.handleVaultImportBrowsers)
	mux.HandleFunc("POST /api/vault/import/browser", s.handleVaultImportFromBrowser)
	mux.HandleFunc("POST /api/vault/export", s.handleVaultExport)
	mux.HandleFunc("GET /api/sync/vault", s.handleSyncVaultGet)
	mux.HandleFunc("POST /api/sync/vault", s.handleSyncVaultPost)
	mux.HandleFunc("POST /api/bots/{id}/cards", s.handleBotCardCreate)
	mux.HandleFunc("POST /api/bots/{id}/vault-proposals", s.handleBotVaultSaveProposal)
	mux.HandleFunc("POST /api/cards/{id}/respond", s.handleCardRespond)
	mux.HandleFunc("POST /api/messages/{id}/next-step", s.handleMessageNextStep)
	mux.HandleFunc("GET /api/routines", s.handleListAllRoutines)
	mux.HandleFunc("GET /api/bots/{id}/routines", s.handleListRoutines)
	mux.HandleFunc("POST /api/bots/{id}/routines", s.handleCreateRoutineWithMeta)
	mux.HandleFunc("PATCH /api/bots/{id}/routines/{routineId}", s.handleUpdateRoutineWithMeta)
	mux.HandleFunc("DELETE /api/bots/{id}/routines/{routineId}", s.handleDeleteRoutineWithTombstone)
	mux.HandleFunc("POST /api/bots/{id}/routines/{routineId}/run", s.handleRunRoutine)
	mux.HandleFunc("GET /api/bots/{id}/routines/{routineId}/preflight", s.handleRoutinePreflight)
	mux.HandleFunc("POST /api/bots/{id}/routines/{routineId}/ack-error", s.handleAckRoutineError)
	mux.HandleFunc("POST /api/bots/{id}/routines/ack-errors", s.handleAckAllRoutineErrors)
	mux.HandleFunc("GET /api/bots/{id}/routine-runs", s.handleListRoutineRuns)
	mux.HandleFunc("GET /api/workloads", s.handleListWorkloads)
	mux.HandleFunc("POST /api/workloads/claim", s.handleClaimWorkload)
	mux.HandleFunc("POST /api/workloads/heartbeat", s.handleHeartbeatWorkload)
	mux.HandleFunc("POST /api/workloads/release", s.handleReleaseWorkload)
	mux.HandleFunc("GET /api/bots/{id}/tasks", s.handleListBotTasks)
	mux.HandleFunc("POST /api/bots/{id}/tasks", s.handleSpawnTask)
	mux.HandleFunc("GET /api/tasks/{taskId}", s.handleGetTask)
	mux.HandleFunc("PATCH /api/tasks/{taskId}", s.handleUpdateTask)
	mux.HandleFunc("GET /api/tasks/{taskId}/events", s.handleListTaskEvents)
	mux.HandleFunc("POST /api/tasks/{taskId}/send", s.handleSendToTask)
	mux.HandleFunc("DELETE /api/tasks/{taskId}/queue/{itemId}", s.handleTaskQueueDelete)
	mux.HandleFunc("PATCH /api/tasks/{taskId}/queue/{itemId}", s.handleTaskQueueUpdate)
	mux.HandleFunc("POST /api/tasks/{taskId}/queue/{itemId}/steer", s.handleTaskQueueSteer)
	mux.HandleFunc("POST /api/tasks/{taskId}/queue/resume", s.handleTaskQueueResume)
	mux.HandleFunc("POST /api/tasks/{taskId}/cancel", s.handleCancelTask)
	mux.HandleFunc("POST /api/tasks/{taskId}/keep-waiting", s.handleKeepWaitingTask)
	mux.HandleFunc("POST /api/tasks/{taskId}/redispatch", s.handleRedispatchTask)
	mux.HandleFunc("POST /api/tasks/{taskId}/resume", s.handleResumeTask)
	mux.HandleFunc("GET /api/tasks/{taskId}/diff", s.handleTaskDiff)
	mux.HandleFunc("GET /api/tasks/{taskId}/context-receipt", s.handleGetTaskContextReceipt)
	mux.HandleFunc("POST /api/tasks/{taskId}/rollback", s.handleTaskRollback)
	mux.HandleFunc("POST /api/tasks/{taskId}/land", s.handleTaskLand)
	mux.HandleFunc("GET /api/bots/{id}/ripples", s.handleListBotRipples)
	mux.HandleFunc("POST /api/bots/{id}/ripples", s.handleCreateRipple)
	mux.HandleFunc("GET /api/ripples", s.handleListRipples)
	mux.HandleFunc("GET /api/ripples/{rippleId}", s.handleGetRipple)
	mux.HandleFunc("PATCH /api/ripples/{rippleId}", s.handleUpdateRipple)
	mux.HandleFunc("POST /api/ripples/{rippleId}/members", s.handleAddRippleMembers)
	mux.HandleFunc("GET /api/ripples/{rippleId}/members/{alias}/diff", s.handleRippleMemberDiff)
	mux.HandleFunc("POST /api/ripples/{rippleId}/members/{alias}/model", s.handleSwitchRippleMemberModel)
	mux.HandleFunc("POST /api/ripples/{rippleId}/members/{alias}/land", s.handleLandRippleMember)
	mux.HandleFunc("POST /api/ripples/{rippleId}/members/{alias}/retire", s.handleRetireRippleMember)
	mux.HandleFunc("GET /api/ripples/{rippleId}/posts", s.handleListRipplePosts)
	mux.HandleFunc("POST /api/ripples/{rippleId}/posts", s.handlePostRippleBoard)
	mux.HandleFunc("GET /api/worktrees", s.handleListWorktrees)
	mux.HandleFunc("POST /api/worktrees/prune", s.handlePruneWorktrees)
	mux.HandleFunc("DELETE /api/worktrees/{id...}", s.handleRemoveWorktree)
	mux.HandleFunc("GET /api/settings", s.handleSettings)
	mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	mux.HandleFunc("PATCH /api/settings", s.handlePutSettings)
	mux.HandleFunc("GET /api/host/settings", s.handleGetHostSettings)
	mux.HandleFunc("PATCH /api/host/settings", s.handlePatchHostSettings)
	mux.HandleFunc("POST /api/settings/background-model/test", s.handleTestBackgroundModel)
	mux.HandleFunc("POST /api/settings/voice-polish-model/test", s.handleTestVoicePolishModel)
	mux.HandleFunc("POST /api/settings/voice-asr/test", s.handleTestVoiceASR)
	mux.HandleFunc("POST /api/voice/polish", s.handleVoicePolish)
	mux.HandleFunc("POST /api/voice/transcribe", s.handleVoiceTranscribe)
	mux.HandleFunc("GET /api/voice/local-asr", s.handleVoiceLocalASRStatus)
	mux.HandleFunc("POST /api/voice/local-asr/install", s.handleVoiceLocalASRInstall)
	mux.HandleFunc("POST /api/voice/local-asr/cancel", s.handleVoiceLocalASRCancel)
	mux.HandleFunc("POST /api/voice/local-asr/uninstall", s.handleVoiceLocalASRUninstall)
	mux.HandleFunc("POST /api/voice/local-asr/stop", s.handleVoiceLocalASRStop)
	mux.HandleFunc("GET /api/update", s.handleUpdateStatus)
	mux.HandleFunc("GET /api/debug/logs", s.handleDebugLogsGet)
	mux.HandleFunc("POST /api/debug/logs", s.handleDebugLogsPost)
	mux.HandleFunc("DELETE /api/debug/logs", s.handleDebugLogsClear)
	mux.HandleFunc("GET /api/debug/speedtest", s.handleDebugSpeedtestGet)
	mux.HandleFunc("POST /api/debug/speedtest", s.handleDebugSpeedtestPost)
	mux.HandleFunc("GET /api/debug/runtime", s.handleDebugRuntime)
	mux.HandleFunc("GET /api/debug/pprof/", s.handleDebugPprof)
	mux.HandleFunc("GET /api/debug/pprof/{profile}", s.handleDebugPprof)
	mux.HandleFunc("GET /api/update/self-bundle", s.handleUpdateSelfBundle)
	mux.HandleFunc("GET /api/update/release-artifact", s.handleUpdateReleaseArtifact)
	mux.HandleFunc("POST /api/cluster/update-offer", s.handleClusterUpdateOffer)
	mux.HandleFunc("POST /api/update/check", s.handleUpdateCheck)
	mux.HandleFunc("POST /api/update/apply", s.handleUpdateApply)
	mux.HandleFunc("POST /api/update/cancel", s.handleUpdateCancel)
	mux.HandleFunc("POST /api/update/restart-now", s.handleUpdateRestartNow)
	mux.HandleFunc("PUT /api/update/config", s.handleUpdateConfig)
	mux.HandleFunc("PATCH /api/update/config", s.handleUpdateConfig)
	mux.HandleFunc("POST /api/desktop/reset", s.handleDesktopReset)
	mux.HandleFunc("POST /api/push/register", s.handlePushRegister)
	mux.HandleFunc("POST /api/push/activity-token", s.handlePushActivityToken)
	mux.HandleFunc("DELETE /api/push/devices/{deviceId}", s.handlePushDeleteDevice)
	mux.HandleFunc("GET /api/push/status", s.handlePushStatus)
	mux.HandleFunc("GET /api/push/categories", s.handleGetPushCategories)
	mux.HandleFunc("PUT /api/push/categories", s.handlePutPushCategories)
	mux.HandleFunc("GET /api/system/alerts", s.handleSystemAlerts)
	mux.HandleFunc("POST /api/system/alerts/{id}/dismiss", s.handleSystemAlertDismiss)
	mux.HandleFunc("GET /api/models", s.handleModels)
	mux.HandleFunc("GET /api/harnesses", s.handleHarnesses)
	mux.HandleFunc("GET /api/harnesses/quota", s.handleHarnessQuotas)
	mux.HandleFunc("GET /api/harnesses/quota/alerts/config", s.handleGetQuotaAlertsConfig)
	mux.HandleFunc("PUT /api/harnesses/quota/alerts/config", s.handlePutQuotaAlertsConfig)
	mux.HandleFunc("POST /api/harnesses/quota/alerts/test", s.handleTestQuotaAlert)
	mux.HandleFunc("POST /api/harnesses/{id}/install", s.handleHarnessInstallStart)
	mux.HandleFunc("GET /api/harnesses/{id}/install", s.handleHarnessInstallStatus)
	mux.HandleFunc("POST /api/harnesses/{id}/install-all", s.handleHarnessInstallAllStart)
	mux.HandleFunc("GET /api/harnesses/{id}/install-all", s.handleHarnessInstallAllStatus)
	mux.HandleFunc("POST /api/harnesses/{id}/login", s.handleHarnessLoginStart)
	mux.HandleFunc("GET /api/harnesses/{id}/login", s.handleHarnessLoginStatus)
	mux.HandleFunc("GET /api/desktop/targets", s.handleDesktopTargets)
	mux.HandleFunc("GET /api/desktop/viewer", s.handleDesktopViewerGet)
	mux.HandleFunc("PUT /api/desktop/viewer", s.handleDesktopViewerSet)
	mux.HandleFunc("POST /api/desktop/viewer", s.handleDesktopViewerSet)
	mux.HandleFunc("PUT /api/desktop/target", s.handleDesktopTargetSet)
	mux.HandleFunc("POST /api/desktop/target", s.handleDesktopTargetSet)
	mux.HandleFunc("GET /api/desktop/state", s.handleDesktopState)
	mux.HandleFunc("GET /api/desktop/permissions", s.handleDesktopPermissions)
	mux.HandleFunc("POST /api/desktop/permissions/request", s.handleDesktopPermissionRequest)
	mux.HandleFunc("GET /api/desktop/windows", s.handleDesktopWindows)
	mux.HandleFunc("POST /api/desktop/window/borrow", s.handleDesktopWindowBorrow)
	mux.HandleFunc("POST /api/desktop/window/return", s.handleDesktopWindowReturn)
	mux.HandleFunc("GET /api/desktop/window/borrowed", s.handleDesktopWindowBorrowed)
	mux.HandleFunc("POST /api/desktop/focus", s.handleDesktopFocus)
	mux.HandleFunc("GET /api/desktop/frame", s.handleDesktopFrame)
	mux.HandleFunc("POST /api/desktop/input", s.handleDesktopInput)
	mux.HandleFunc("GET /api/desktop/stream/ws", s.handleDesktopStreamWS)
	mux.HandleFunc("GET /api/desktop/grid/ws", s.handleDesktopGridWS)
	mux.HandleFunc("GET /api/desktop/v2/video/ws", s.handleDesktopV2VideoWS)
	mux.HandleFunc("GET /api/desktop/v2/control/ws", s.handleDesktopV2ControlWS)
	mux.HandleFunc("GET /api/desktop/v2/audio/ws", s.handleDesktopV2AudioWS)
	mux.HandleFunc("POST /api/desktop/v2/files/upload", s.handleDesktopV2FilesUpload)
	mux.HandleFunc("GET /api/desktop/v2/files/list", s.handleDesktopV2FilesList)
	mux.HandleFunc("GET /api/desktop/v2/files/download", s.handleDesktopV2FilesDownload)
	mux.HandleFunc("GET /api/peer/desktop/thumb", s.handlePeerDesktopThumb)
	mux.HandleFunc("GET /api/peer/desktop/state", s.handlePeerDesktopState)
	mux.HandleFunc("GET /api/peer/desktop/frame", s.handlePeerDesktopFrame)
	mux.HandleFunc("GET /api/peer/desktop/windows", s.handlePeerDesktopWindows)
	mux.HandleFunc("GET /api/peer/desktop/permissions", s.handlePeerDesktopPermissions)
	mux.HandleFunc("POST /api/peer/desktop/permissions/request", s.handlePeerDesktopPermissionRequest)
	mux.HandleFunc("POST /api/peer/desktop/focus", s.handlePeerDesktopFocus)
	mux.HandleFunc("POST /api/peer/desktop/input", s.handlePeerDesktopInput)
	mux.HandleFunc("GET /api/peer/desktop/v2/video/ws", s.handlePeerDesktopV2VideoWS)
	mux.HandleFunc("GET /api/peer/desktop/v2/control/ws", s.handlePeerDesktopV2ControlWS)
	mux.HandleFunc("GET /api/peer/desktop/v2/audio/ws", s.handlePeerDesktopV2AudioWS)
	mux.HandleFunc("POST /api/peer/desktop/v2/files/upload", s.handlePeerDesktopV2FilesUpload)
	mux.HandleFunc("GET /api/peer/desktop/v2/files/list", s.handlePeerDesktopV2FilesList)
	mux.HandleFunc("GET /api/peer/desktop/v2/files/download", s.handlePeerDesktopV2FilesDownload)
	mux.HandleFunc("POST /api/peer/desktop/mesh/start", s.handlePeerDesktopMeshStart)
	mux.HandleFunc("POST /api/peer/desktop/mesh/stop", s.handlePeerDesktopMeshStop)
	mux.HandleFunc("POST /api/peer/desktop/mesh/qos", s.handlePeerDesktopMeshQoS)
	mux.HandleFunc("POST /api/peer/desktop/mesh/clipboard", s.handlePeerDesktopMeshClipboard)
	mux.HandleFunc("POST /api/desktop/setup", s.handleDesktopSetup)
	mux.HandleFunc("POST /api/desktop/power", s.handleDesktopPower)
	mux.HandleFunc("GET /api/desktop/takeovers", s.handleDesktopTakeovers)
	mux.HandleFunc("POST /api/desktop/takeover/request", s.handleDesktopTakeoverRequest)
	mux.HandleFunc("POST /api/desktop/takeover/resolve", s.handleDesktopTakeoverResolve)
	mux.HandleFunc("POST /api/desktop/takeover/revoke", s.handleDesktopTakeoverRevoke)
	mux.HandleFunc("POST /api/desktop/task", s.handleDesktopTask)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("GET /api/tailcat", s.handleTailcat)
	mux.HandleFunc("POST /api/tailcat", s.handleSetTailcat)
	mux.HandleFunc("GET /api/tailcat/qr.png", s.handleTailcatQR)
	mux.HandleFunc("GET /api/tailscale", s.handleTailscale)
	mux.HandleFunc("POST /api/tailscale", s.handleSetTailscale)
	mux.HandleFunc("GET /api/tailscale/qr.png", s.handleTailscaleQR)
	mux.HandleFunc("GET /api/info", s.handleHostInfo)
	mux.HandleFunc("GET /api/mesh/peers", s.handleMeshPeersList)
	mux.HandleFunc("GET /api/mesh/status", s.handleMeshStatus)
	mux.HandleFunc("GET /api/mesh/upgrade-status", s.handleMeshUpgradeStatus)
	mux.HandleFunc("POST /api/mesh/peer-card", s.handleMeshPeerCard)
	mux.HandleFunc("POST /api/mesh/punch", s.handleMeshPunch)
	mux.HandleFunc("POST /api/mesh/sync", s.handleMeshSync)
	mux.HandleFunc("GET /api/mesh/devices", s.handleMeshDevicesList)
	mux.HandleFunc("DELETE /api/mesh/devices/{id}", s.handleMeshDeviceDelete)
	mux.HandleFunc("POST /api/mesh/devices/order", s.handleMeshDevicesOrder)
	mux.HandleFunc("POST /api/mesh/devices/{id}/schedule", s.handleMeshDeviceSchedule)
	mux.HandleFunc("POST /api/mesh/invites", s.handleMeshInvitesCreate)
	mux.HandleFunc("GET /api/mesh/invites", s.handleMeshInvitesList)
	mux.HandleFunc("DELETE /api/mesh/invites/{id}", s.handleMeshInvitesDelete)
	mux.HandleFunc("GET /api/mesh/invites/{id}/qr.png", s.handleMeshInviteQR)
	mux.HandleFunc("POST /api/mesh/join-requests", s.handleMeshJoinRequestCreate)
	mux.HandleFunc("GET /api/mesh/join-requests", s.handleMeshJoinRequestsList)
	mux.HandleFunc("GET /api/mesh/join-requests/{id}", s.handleMeshJoinRequestPoll)
	mux.HandleFunc("POST /api/mesh/join-requests/{id}/approve", s.handleMeshJoinRequestApprove)
	mux.HandleFunc("POST /api/mesh/join-requests/{id}/reject", s.handleMeshJoinRequestReject)
	mux.HandleFunc("POST /api/mesh/join", s.handleMeshJoin)
	mux.HandleFunc("POST /api/mesh/leave", s.handleMeshLeave)
	mux.HandleFunc("GET /api/mesh/profiles", s.handleMeshProfilesList)
	mux.HandleFunc("POST /api/mesh/profiles/{meshId}/switch", s.handleMeshProfileSwitch)
	mux.HandleFunc("GET /api/nodes", s.handleNodes)
	mux.HandleFunc("GET /api/devices", s.handleListDevices)
	mux.HandleFunc("GET /api/node/workspaces", s.handleListNodeWorkspaces)
	mux.HandleFunc("POST /api/node/workspaces", s.handleAddNodeWorkspace)
	mux.HandleFunc("DELETE /api/node/workspaces/{id}", s.handleDeleteNodeWorkspace)
	mux.HandleFunc("PUT /api/node/workspaces/policy", s.handleSetNodeWorkspacePolicy)
	mux.HandleFunc("POST /api/node/workspaces/grant-once", s.handleGrantNodeWorkspaceOnce)
	mux.HandleFunc("PATCH /api/nodes/{id}", s.handlePatchNode)
	mux.HandleFunc("GET /api/local-node", s.handleLocalNodeStub)
	mux.HandleFunc("GET /api/nodes/ws", s.handleNodeWS)
	mux.HandleFunc("GET /api/nodes/desktop/v2/video/ws", s.handleNodeDesktopV2VideoWS)
	mux.HandleFunc("POST /api/nodes/poll", s.handleNodePoll)
	mux.HandleFunc("POST /api/nodes/result", s.handleNodeResult)
	mux.HandleFunc("POST /api/nodes/disconnect", s.handleNodeDisconnect)
	mux.HandleFunc("POST /api/nodes/{id}/call", s.handleNodeCall)
	mux.HandleFunc("GET /api/mcp/catalog", s.handleMCPCatalog)
	mux.HandleFunc("POST /api/mcp/call", s.handleMCPCall)
	mux.HandleFunc("POST /api/mcp/tool-event", s.handleMCPToolEvent)
	mux.HandleFunc("GET /api/mcp/servers", s.handleMCPServersList)
	mux.HandleFunc("PATCH /api/mcp/servers", s.handleMCPServersPatch)
	mux.HandleFunc("GET /api/projects", s.handleListProjects)
	mux.HandleFunc("GET /api/projects/mirrors/digests", s.handleProjectMirrorDigests)
	mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	mux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	mux.HandleFunc("PATCH /api/projects/{id}", s.handleUpdateProject)
	mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	mux.HandleFunc("POST /api/projects/{id}/attach", s.handleAttachProject)
	mux.HandleFunc("POST /api/projects/{id}/checkout", s.handleCheckoutProject)
	mux.HandleFunc("POST /api/projects/{id}/sync", s.handleSyncProject)
	mux.HandleFunc("GET /api/projects/{id}/status", s.handleProjectStatus)
	mux.HandleFunc("GET /api/projects/{id}/log", s.handleProjectLog)
	mux.HandleFunc("GET /api/projects/{id}/diff", s.handleProjectDiff)
	mux.HandleFunc("GET /api/projects/{id}/context", s.handleProjectContext)
	mux.HandleFunc("GET /api/project-context", s.handleProjectContext)
	mux.HandleFunc("GET /api/git/{rest...}", s.handleGitSmartHTTP)
	mux.HandleFunc("POST /api/git/{rest...}", s.handleGitSmartHTTP)
	mux.HandleFunc("GET /api/intranet/services", s.handleIntranetServices)
	mux.HandleFunc("POST /api/intranet/sessions", s.handleCreateIntranetSession)
	mux.HandleFunc("GET /api/intranet/connect", s.handleIntranetConnectWS)
	mux.HandleFunc("GET /api/intranet/forwards", s.handleListIntranetForwards)
	mux.HandleFunc("POST /api/intranet/forwards", s.handleUpsertIntranetForward)
	mux.HandleFunc("PATCH /api/intranet/forwards/{id}", s.handleUpsertIntranetForward)
	mux.HandleFunc("DELETE /api/intranet/forwards/{id}", s.handleDeleteIntranetForward)
	mux.HandleFunc("POST /api/intranet/hidden-ports", s.handleSetIntranetHiddenPort)
	mux.HandleFunc("GET /api/peer/intranet/services", s.handlePeerIntranetServices)
	mux.HandleFunc("GET /api/peer/intranet/connect", s.handlePeerIntranetConnectWS)
	mux.HandleFunc("GET /api/cluster/status", s.handleClusterStatus)
	mux.HandleFunc("GET /api/cluster/manifest", s.handleClusterManifest)
	mux.HandleFunc("POST /api/cluster/join/preview", s.handleClusterJoinPreview)
	mux.HandleFunc("POST /api/cluster/join", s.handleClusterJoin)
	mux.HandleFunc("POST /api/cluster/hosts/reorder", s.handleClusterHostsReorder)
	mux.HandleFunc("POST /api/cluster/hosts/remove", s.handleClusterHostsRemove)
	mux.HandleFunc("DELETE /api/cluster/hosts/{id}", s.handleClusterHostDelete)
	mux.HandleFunc("PATCH /api/cluster/hosts/{id}", s.handlePatchClusterHost)
	mux.HandleFunc("GET /api/sync/status", s.handleSyncStatus)
	mux.HandleFunc("POST /api/sync/now", s.handleSyncNow)
	mux.HandleFunc("GET /api/sync/conflicts", s.handleSyncConflictsList)
	mux.HandleFunc("POST /api/sync/conflicts/{id}/resolve", s.handleSyncConflictResolve)
	mux.HandleFunc("GET /api/sync/portable", s.handleSyncPortableGet)
	mux.HandleFunc("POST /api/sync/portable", s.handleSyncPortablePost)
	mux.HandleFunc("GET /api/config/snapshots", s.handleConfigSnapshotsList)
	mux.HandleFunc("POST /api/config/snapshots", s.handleConfigSnapshotCreate)
	mux.HandleFunc("GET /api/config/snapshots/{rev}/diff", s.handleConfigSnapshotDiff)
	mux.HandleFunc("POST /api/config/snapshots/{rev}/rollback", s.handleConfigSnapshotRollback)
	mux.HandleFunc("GET /api/sync/manifest", s.handleSyncManifest)
	mux.HandleFunc("GET /api/sync/file", s.handleSyncFileGet)
	mux.HandleFunc("PUT /api/sync/file", s.handleSyncFilePut)
	mux.HandleFunc("GET /api/sync/delta", s.handleSyncDeltaGet)
	mux.HandleFunc("POST /api/sync/delta", s.handleSyncDeltaPost)
	mux.HandleFunc("POST /api/sync/live", s.handleSyncLivePost)
	mux.HandleFunc("POST /api/sync/peer/presence", s.handleSyncPeerPresencePost)
	mux.HandleFunc("POST /api/sync/peer/pull", s.handleSyncPeerPull)
	mux.HandleFunc("POST /api/sync/peer/push", s.handleSyncPeerPush)
	mux.HandleFunc("POST /api/sync/git/checkpoint", s.handleSyncGitCheckpoint)
	mux.HandleFunc("POST /api/sync/git/pull", s.handleSyncGitPull)
	s.mountWebDAVIfEnabled(mux)
	mux.HandleFunc("POST /hooks/{id}", s.handleWebhook)
	mux.HandleFunc("POST /hooks/{id}/routines/{routineId}", s.handleRoutineWebhook)
	s.srv = &http.Server{Addr: fmt.Sprintf("%s:%d", cfg.Host, cfg.Port), Handler: s.recoverPanic(s.recordSlowAPI(s.guard(withSyncGetWriteDeadline(withGzip(mux))))), ReadHeaderTimeout: 10 * time.Second, Protocols: newH2CServerProtocols(), BaseContext: func(net.Listener) context.Context { return s.serverBaseContext() }}
	if h != nil {
		h.SetStandbyMirrorSyncFunc(s.syncStandbyProjectMirrors)
		h.SetPeerMirrorPushFunc(s.pushProjectMirrorToPeers)
		h.SetOnLocalSyncChange(s.scheduleFastPeerSync)
		h.SetPostExecutionSyncHook(s.triggerAsyncWorkspaceSync)
		h.SetOnLocalLiveEvent(s.enqueueLiveSyncEvent)
		h.SetOnLocalPresenceChanged(s.schedulePresencePeerSync)
		h.SetOnMeshEventSync(s.onPassiveMeshEventSync)
		h.SetInternalWarmWakeForwarder(s.forwardInternalWarmWake)
		h.SyncPortableMetaSnapshot()
		h.SetMeshRevocationChecker(s.isMeshPeerRevoked)
		h.SetMeshTrustedChecker(s.isMeshPeerTrustedLocal)
		h.SetMeshVectorCache(newHTTPMeshVectorCache(s))
		h.OnMeshReady(s.attachDesktopMeshBridge)
		h.OnMeshReady(s.attachIntranetMeshServer)
		h.OnMeshReady(s.attachMeshHTTPServer)
		h.OnMeshReady(s.attachTailcatMeshUnderlay)
		h.OnMeshReady(s.attachLANDiscoveryAdvertiser)
		h.OnMeshReady(s.attachMeshPeerLifecycleHooks)
	}
	s.initIntranet()
	return s
}

var (
	httpListenDrainRetryTimeout = 40 * time.Second
	httpListenOtherPebbleGrace  = 3 * time.Second
	httpListenRetryPollInterval = 150 * time.Millisecond
)

func isHTTPAddrInUseError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "address already in use") ||
		strings.Contains(msg, "only one usage of each socket address")
}

func httpProbeBaseURL(addr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || strings.TrimSpace(port) == "" {
		return ""
	}
	host = strings.TrimSpace(host)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func isHTTPVersionMismatch(info protocol.ServerInfo) bool {
	if v := strings.TrimSpace(info.Version); v != "" && protocol.AppVersion != "" && v != protocol.AppVersion {
		return true
	}
	if c := strings.TrimSpace(info.Commit); c != "" && protocol.BuildCommit != "" && c != protocol.BuildCommit {
		return true
	}
	return false
}

type localHTTPMetaProbe struct {
	status   int
	pid      string
	draining bool
	info     protocol.ServerInfo
	err      error
}

func probeLocalHTTPMeta(ctx context.Context, client *http.Client, base, token string) localHTTPMetaProbe {
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/meta", nil)
	if err != nil {
		return localHTTPMetaProbe{err: err}
	}
	if tok := strings.TrimSpace(token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return localHTTPMetaProbe{err: err}
	}
	defer resp.Body.Close()
	out := localHTTPMetaProbe{
		status:   resp.StatusCode,
		pid:      strings.TrimSpace(resp.Header.Get("X-Pebble-PID")),
		draining: strings.TrimSpace(resp.Header.Get("X-Pebble-Draining")) == "1",
	}
	if resp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&out.info)
		if out.info.Draining {
			out.draining = true
		}
	}
	return out
}

func (s *HTTPServer) validateStartConfig() error {
	if !s.cfg.IsLoopback() && s.cfg.APIToken == "" {
		return fmt.Errorf("refusing to listen on %s without http.apiToken (bots run tools with autoApprove)", s.cfg.Host)
	}
	if s.cfg.TailcatEnabled() && s.cfg.APIToken == "" {
		return errors.New("refusing to enable http.tailcat without http.apiToken (bots run tools with autoApprove)")
	}
	if s.cfg.TailscaleEnabled() && s.cfg.APIToken == "" {
		return errors.New("refusing to enable http.tailscale without http.apiToken (bots run tools with autoApprove)")
	}
	return nil
}

// Listen binds the HTTP TCP listener, retrying briefly on EADDRINUSE when the port
// is held by a draining or version-mismatched same-origin Pebble instance.
func (s *HTTPServer) Listen(ctx context.Context) (net.Listener, error) {
	if err := s.validateStartConfig(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = s.serverBaseContext()
	}
	ln, err := net.Listen("tcp", s.srv.Addr)
	if err == nil || !isHTTPAddrInUseError(err) {
		return ln, err
	}
	probeBase := httpProbeBaseURL(s.srv.Addr)
	if probeBase == "" {
		return nil, err
	}
	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: 1500 * time.Millisecond, Transport: tr}
	myPID := strconv.Itoa(os.Getpid())
	selfHostID := strings.TrimSpace(s.selfHostID())
	retryStarted := time.Now()
	var lastLogAt time.Time
	sawDrainingOrUpgrade := false
	lastErr := err

	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		probe := probeLocalHTTPMeta(ctx, client, probeBase, s.cfg.APIToken)
		if probe.err == nil {
			isPebble := probe.status == http.StatusOK && (probe.pid != "" || probe.info.ProtocolVersion > 0 || strings.TrimSpace(probe.info.HostID) != "")
			if !isPebble || (probe.pid == myPID && !probe.draining) {
				return nil, lastErr
			}
			actualHostID := strings.TrimSpace(probe.info.HostID)
			if selfHostID != "" && actualHostID != "" && actualHostID != selfHostID {
				return nil, lastErr
			}
			versionMismatch := isHTTPVersionMismatch(probe.info)
			if probe.draining || versionMismatch {
				sawDrainingOrUpgrade = true
			}
			budget := httpListenOtherPebbleGrace
			if sawDrainingOrUpgrade {
				budget = httpListenDrainRetryTimeout
			}
			if lastLogAt.IsZero() || time.Since(lastLogAt) >= 5*time.Second {
				log.Printf("[http] port %s held by Pebble instance (pid=%s draining=%v version=%s); waiting up to %s for release", s.srv.Addr, probe.pid, probe.draining, strings.TrimSpace(probe.info.Version), budget)
				lastLogAt = time.Now()
			}
			if time.Since(retryStarted) >= budget {
				log.Printf("[http] timed out after %s waiting for port %s release (occupant pid=%s draining=%v version=%s)", budget, s.srv.Addr, probe.pid, probe.draining, strings.TrimSpace(probe.info.Version))
				return nil, lastErr
			}
		} else {
			budget := httpListenOtherPebbleGrace
			if sawDrainingOrUpgrade {
				budget = httpListenDrainRetryTimeout
			}
			if time.Since(retryStarted) >= budget {
				return nil, lastErr
			}
		}
		timer := time.NewTimer(httpListenRetryPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		ln, err = net.Listen("tcp", s.srv.Addr)
		if err == nil {
			log.Printf("[http] acquired port %s after %s handover wait", s.srv.Addr, time.Since(retryStarted).Round(time.Millisecond))
			return ln, nil
		}
		if !isHTTPAddrInUseError(err) {
			return nil, err
		}
		lastErr = err
	}
}

func (s *HTTPServer) Serve(ln net.Listener) error {
	if ln == nil {
		return errors.New("http listener is nil")
	}
	defer ln.Close()
	s.startTailcat(s.srv.Handler)
	listenPort := s.cfg.Port
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.Port > 0 {
		listenPort = tcpAddr.Port
	}
	s.startTailscaleWithPort(s.srv.Handler, listenPort, true)
	if s.hub != nil {
		if err := s.hub.StartMesh(); err != nil {
			log.Printf("[mesh] failed to start peer mesh: %v", err)
		}
		go func() {
			ctx, cancel := context.WithTimeout(s.serverBaseContext(), 30*time.Second)
			defer cancel()
			s.hub.WarmModelsCache(ctx)
		}()
		go func() {
			ctx, cancel := context.WithTimeout(s.serverBaseContext(), 20*time.Second)
			defer cancel()
			_ = s.hub.ListFederatedMCPCatalog(ctx)
		}()
		go s.runFleetHeartbeatLoop(s.serverBaseContext())
		s.ensureAutoSyncLoop()
		s.scheduleManifestPrewarm()
		s.schedulePortablePrewarm()
		s.scheduleClusterStatusPrewarm()
		s.PrewarmSettingsTopo()
		s.PrewarmBootstrapSubCaches()
	}
	log.Printf("[http] Web UI & API listening on http://%s", ln.Addr().String())
	err := s.srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *HTTPServer) Start() error {
	ln, err := s.Listen(s.serverBaseContext())
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

type sseDeadlineGuard struct {
	mu                   sync.Mutex
	rc                   *http.ResponseController
	aborted              atomic.Bool
	unsupported          atomic.Bool
	lastDeadlineUnixNano atomic.Int64
}

func (g *sseDeadlineGuard) setWriteDeadline(t time.Time) bool {
	if g == nil {
		return true
	}
	if g.aborted.Load() {
		return false
	}
	if g.unsupported.Load() {
		return true
	}
	tNano := t.UnixNano()
	if last := g.lastDeadlineUnixNano.Load(); last != 0 && tNano-last < int64(sseWriteTimeout/2) {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.aborted.Load() {
		return false
	}
	if g.unsupported.Load() {
		return true
	}
	if g.rc != nil {
		if err := g.rc.SetWriteDeadline(t); errors.Is(err, http.ErrNotSupported) {
			g.unsupported.Store(true)
			return true
		}
	}
	g.lastDeadlineUnixNano.Store(tNano)
	return true
}
func (g *sseDeadlineGuard) clearWriteDeadline() {
	if g == nil || g.unsupported.Load() || g.aborted.Load() {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.aborted.Load() || g.unsupported.Load() {
		return
	}
	if g.rc != nil {
		if err := g.rc.SetWriteDeadline(time.Time{}); errors.Is(err, http.ErrNotSupported) {
			g.unsupported.Store(true)
		}
	}
	g.lastDeadlineUnixNano.Store(0)
}
func (g *sseDeadlineGuard) abort() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.aborted.Load() {
		return
	}
	g.aborted.Store(true)
	if g.rc != nil && !g.unsupported.Load() {
		if err := g.rc.SetWriteDeadline(time.Now()); errors.Is(err, http.ErrNotSupported) {
			g.unsupported.Store(true)
		}
	}
}
func (g *sseDeadlineGuard) markDone() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.aborted.Store(true)
	g.rc = nil
	g.mu.Unlock()
}
func (s *HTTPServer) registerSSE(rc *http.ResponseController) (<-chan struct{}, *sseDeadlineGuard, func()) {
	g := &sseDeadlineGuard{rc: rc}
	s.sseResetMu.Lock()
	if s.sseClosed {
		ch := s.sseReset
		if ch == nil {
			closed := make(chan struct{})
			close(closed)
			ch = closed
		}
		s.sseResetMu.Unlock()
		g.markDone()
		return ch, g, func() {}
	}
	if s.sseReset == nil {
		s.sseReset = make(chan struct{})
	}
	if s.sseConns == nil {
		s.sseConns = make(map[uint64]*sseDeadlineGuard)
	}
	s.sseConnSeq++
	id := s.sseConnSeq
	s.sseConns[id] = g
	ch := s.sseReset
	s.sseResetMu.Unlock()
	return ch, g, func() {
		s.sseResetMu.Lock()
		delete(s.sseConns, id)
		s.sseResetMu.Unlock()
		g.markDone()
	}
}
func (s *HTTPServer) closeAllSSE(permanent bool) {
	s.sseResetMu.Lock()
	if s.sseClosed {
		s.sseResetMu.Unlock()
		return
	}
	guards := make([]*sseDeadlineGuard, 0, len(s.sseConns))
	for _, g := range s.sseConns {
		guards = append(guards, g)
	}
	if permanent {
		s.sseConns = nil
	} else if len(s.sseConns) > 0 {
		s.sseConns = make(map[uint64]*sseDeadlineGuard)
	}
	if s.sseReset != nil {
		close(s.sseReset)
	} else if permanent {
		s.sseReset = make(chan struct{})
		close(s.sseReset)
	}
	if permanent {
		s.sseClosed = true
	} else {
		s.sseReset = make(chan struct{})
	}
	s.sseResetMu.Unlock()
	for _, g := range guards {
		g.abort()
	}
}
func (s *HTTPServer) Shutdown(ctx context.Context) error {
	if s.hub != nil {
		s.hub.SetOnLocalSyncChange(nil)
		s.hub.SetOnLocalLiveEvent(nil)
		s.hub.SetOnLocalPresenceChanged(nil)
		s.hub.SetOnMeshEventSync(nil)
		s.hub.SetInternalWarmWakeForwarder(nil)
	}
	s.stopPresencePeerSync()
	s.stopManifestPrewarmAndMemorySync()
	s.cancelBaseContext()
	s.closeAllSSE(true)
	s.stopLANDiscoveryAdvertiser()
	s.closeDesktopMeshBridge()
	s.closeIntranet()
	s.closeLocalGitProxies()
	var wg sync.WaitGroup
	var mainErr error
	wg.Add(6)
	go func() {
		defer wg.Done()
		s.stopFastPeerSyncContext(ctx)
	}()
	go func() {
		defer wg.Done()
		s.stopLivePeerSyncContext(ctx)
	}()
	go func() {
		defer wg.Done()
		s.tailcat.shutdown(ctx)
	}()
	go func() {
		defer wg.Done()
		s.tailscale.shutdown(ctx)
	}()
	go func() {
		defer wg.Done()
		s.meshHTTP.shutdown(ctx)
	}()
	go func() {
		defer wg.Done()
		if s.srv == nil {
			return
		}
		if err := s.srv.Shutdown(ctx); err != nil {
			_ = s.srv.Close()
			mainErr = err
		}
	}()
	wg.Wait()
	wsDone := make(chan struct{})
	go func() {
		s.wsWG.Wait()
		s.bgWG.Wait()
		s.fleetRuntime().StatusCache().Wait(ctx)
		close(wsDone)
	}()
	select {
	case <-wsDone:
	case <-ctx.Done():
	}
	s.fallbackEngineMu.Lock()
	eng := s.fallbackEngine
	s.fallbackEngine = nil
	statusEng := s.fallbackStatusEngine
	s.fallbackStatusEngine = nil
	s.fallbackEngineMu.Unlock()
	if eng != nil {
		eng.Close()
	}
	if statusEng != nil {
		statusEng.Close()
	}
	return mainErr
}

const authCookie = "bot_hub_token"

func isPublicRootAsset(reqPath string) bool {
	switch reqPath {
	case "/favicon.svg", "/favicon.ico", "/favicon.png", "/apple-touch-icon.png":
		return true
	default:
		return false
	}
}
func (s *HTTPServer) enforceClientProtocol(w http.ResponseWriter, r *http.Request) bool {
	if err := protocol.CheckClientProtocol(protocol.ParseClientMeta(r)); err != nil {
		w.Header().Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
		writeJSON(w, http.StatusUpgradeRequired, protocol.WriteErrorPayload(err))
		return false
	}
	return true
}
func (s *HTTPServer) enforceNodeProtocol(w http.ResponseWriter, r *http.Request, bodyProto int) bool {
	if err := protocol.CheckNodeProtocol(protocol.ParseClientMeta(r), bodyProto); err != nil {
		w.Header().Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
		writeJSON(w, http.StatusUpgradeRequired, protocol.WriteErrorPayload(err))
		return false
	}
	return true
}
func formatConcisePanicStack(raw []byte) string {
	lines := strings.Split(string(raw), "\n")
	frames := make([]string, 0, 4)
	for i := 1; i+1 < len(lines); i += 2 {
		fn := strings.TrimSpace(lines[i])
		loc := strings.TrimSpace(lines[i+1])
		if fn == "" || strings.HasPrefix(fn, "runtime.gopanic") || strings.Contains(fn, "recoverPanic") {
			continue
		}
		if idx := strings.LastIndex(loc, " +0x"); idx > 0 {
			loc = strings.TrimSpace(loc[:idx])
		}
		if idx := strings.LastIndex(loc, "/"); idx >= 0 {
			loc = loc[idx+1:]
		}
		if idx := strings.LastIndex(fn, "/"); idx >= 0 {
			fn = fn[idx+1:]
		}
		if p := strings.Index(fn, "("); p > 0 {
			fn = fn[:p]
		}
		frames = append(frames, fn+"@"+loc)
		if len(frames) >= 4 {
			break
		}
	}
	if len(frames) == 0 {
		return strings.TrimSpace(string(raw))
	}
	return strings.Join(frames, " | ")
}
func (s *HTTPServer) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			buf := make([]byte, 4096)
			n := runtime.Stack(buf, false)
			stack := formatConcisePanicStack(buf[:n])
			s.logDiag("error", "crash", fmt.Sprintf("http panic on %s %s: %v", r.Method, r.URL.Path, rec), map[string]string{
				"method": r.Method,
				"path":   r.URL.Path,
				"panic":  fmt.Sprintf("%v", rec),
				"stack":  stack,
			})
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal server error"})
		}()
		next.ServeHTTP(w, r)
	})
}

const slowHTTPAPIThreshold = 500 * time.Millisecond

type statusRecorder struct {
	http.ResponseWriter
	status     int
	headerSent bool
	ttfb       time.Time
	writeErr   error
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.headerSent {
		r.headerSent = true
		r.ttfb = time.Now()
	}
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.headerSent {
		r.headerSent = true
		r.ttfb = time.Now()
	}
	n, err := r.ResponseWriter.Write(p)
	if err != nil && r.writeErr == nil {
		r.writeErr = err
	}
	return n, err
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *statusRecorder) Flush() {
	if fl, ok := r.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := r.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, fmt.Errorf("response writer does not support hijacking")
}

func (r *statusRecorder) ReadFrom(src io.Reader) (int64, error) {
	if rf, ok := r.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(r.ResponseWriter, src)
}

var statusRecorderPool = sync.Pool{
	New: func() any { return &statusRecorder{} },
}

var streamingAPIPathSubs = [...]string{
	"/events", "/stream", "/video", "/audio", "/terminal", "/pty", "/ws",
	"/desktop/v2", "/desktop/control", "/desktop/screen", "/debug/speedtest",
	"/update/self-bundle", "/update/release-artifact",
}

func isStreamingAPIPath(r *http.Request) bool {
	if r == nil {
		return true
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") {
		return true
	}
	if vals := r.Header["Upgrade"]; len(vals) > 0 && strings.EqualFold(vals[0], "websocket") {
		return true
	}
	if vals := r.Header["Accept"]; len(vals) > 0 && containsASCIIFold(vals[0], "text/event-stream") {
		return true
	}
	// Every entry in streamingAPIPathSubs begins with '/', so scan segment boundaries
	// starting at the '/' after "/api" instead of running 12 full strings.Contains scans.
	for i := 4; i < len(p); {
		rel := strings.IndexByte(p[i:], '/')
		if rel < 0 {
			break
		}
		i += rel
		rem := p[i:]
		if len(rem) < 3 {
			break
		}
		switch rem[1] {
		case 'a':
			if strings.HasPrefix(rem, "/audio") {
				return true
			}
		case 'd':
			if strings.HasPrefix(rem, "/desktop/v2") || strings.HasPrefix(rem, "/desktop/control") || strings.HasPrefix(rem, "/desktop/screen") || strings.HasPrefix(rem, "/debug/speedtest") {
				return true
			}
		case 'e':
			if strings.HasPrefix(rem, "/events") {
				return true
			}
		case 'p':
			if strings.HasPrefix(rem, "/pty") {
				return true
			}
		case 's':
			if strings.HasPrefix(rem, "/stream") {
				return true
			}
		case 't':
			if strings.HasPrefix(rem, "/terminal") {
				return true
			}
		case 'u':
			if strings.HasPrefix(rem, "/update/self-bundle") || strings.HasPrefix(rem, "/update/release-artifact") {
				return true
			}
		case 'v':
			if strings.HasPrefix(rem, "/video") {
				return true
			}
		case 'w':
			if strings.HasPrefix(rem, "/ws") {
				return true
			}
		}
		i++
	}
	return false
}

func isLongPollApprovalAPIPath(r *http.Request) bool {
	if r == nil {
		return false
	}
	p := r.URL.Path
	// Interactive human-wait endpoints may block indefinitely until the user responds.
	if r.Method == http.MethodPost && ((strings.HasPrefix(p, "/api/bots/") && strings.HasSuffix(p, "/secrets")) || p == "/api/vault/checkout" || p == "/api/desktop/takeover/request") {
		return true
	}
	// GET /api/mesh/join-requests/{id}?wait=1|true long-polls up to 25s for host approval.
	if r.Method == http.MethodGet && strings.HasPrefix(p, "/api/mesh/join-requests/") {
		waitParam := queryParamFast(r.URL.RawQuery, "wait")
		return waitParam == "1" || strings.EqualFold(waitParam, "true")
	}
	return false
}

func (s *HTTPServer) recordSlowAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isStreamingAPIPath(r) || isLongPollApprovalAPIPath(r) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := statusRecorderPool.Get().(*statusRecorder)
		rec.ResponseWriter = w
		rec.status = http.StatusOK
		rec.headerSent = false
		rec.ttfb = time.Time{}
		rec.writeErr = nil
		next.ServeHTTP(rec, r)
		status := rec.status
		ttfb := rec.ttfb
		writeErr := rec.writeErr
		rec.ResponseWriter = nil
		rec.writeErr = nil
		statusRecorderPool.Put(rec)
		dur := time.Since(start)
		s.observeHTTPRequest(r, dur, status >= http.StatusInternalServerError || writeErr != nil)
		if dur >= slowHTTPAPIThreshold {
			fields := map[string]string{
				"method":     r.Method,
				"path":       r.URL.Path,
				"status":     strconv.Itoa(status),
				"durationMs": strconv.FormatInt(dur.Milliseconds(), 10),
			}
			if !ttfb.IsZero() {
				fields["ttfbMs"] = strconv.FormatInt(ttfb.Sub(start).Milliseconds(), 10)
			}
			if writeErr != nil {
				fields["writeErr"] = writeErr.Error()
			}
			if pm, ok := tunnel.PeerMetaFromContext(r.Context()); ok {
				if pm.Scheme != "" {
					fields["scheme"] = pm.Scheme
				}
				if pm.TransportClass != "" {
					fields["transport"] = string(pm.TransportClass)
				}
				if pm.HostID != "" {
					fields["hostId"] = pm.HostID
				}
				if !pm.PeerID.IsZero() {
					pid := pm.PeerID.String()
					if len(pid) > 12 {
						pid = pid[:12]
					}
					fields["peer"] = pid
				}
			}
			s.logDiag("warn", "perf", fmt.Sprintf("slow_http_api %s %s (%dms)", r.Method, r.URL.Path, dur.Milliseconds()), fields)
		}
	})
}

func originHostMatches(origin, reqHost string) bool {
	// Fast path for standard http://host[:port] and https://host[:port] origins
	// without allocating *url.URL via url.Parse.
	var rest string
	switch {
	case strings.HasPrefix(origin, "https://"):
		rest = origin[8:]
	case strings.HasPrefix(origin, "http://"):
		rest = origin[7:]
	default:
		u, err := url.Parse(origin)
		return err == nil && u.Host == reqHost
	}
	if rest == "" {
		return false
	}
	host := rest
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		host = rest[:slash]
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c <= ' ' || c == '@' || c == '?' || c == '#' || c == '%' || c == '\\' || c >= 0x7f {
			u, err := url.Parse(origin)
			return err == nil && u.Host == reqHost
		}
	}
	return host == reqHost
}

var (
	canonicalHeaderProtocol        = http.CanonicalHeaderKey(protocol.HeaderProtocol)
	canonicalHeaderVersion         = http.CanonicalHeaderKey(protocol.HeaderVersion)
	canonicalHeaderApp             = http.CanonicalHeaderKey(compat.HeaderApp)
	canonicalHeaderH2C             = http.CanonicalHeaderKey("X-Pebble-H2C")
	canonicalHeaderAcceptGzip      = http.CanonicalHeaderKey("X-Pebble-Accept-Gzip")
	canonicalHeaderContentType     = "Content-Type"
	canonicalHeaderCacheControl    = "Cache-Control"
	canonicalHeaderVary            = "Vary"
	canonicalHeaderETag            = "Etag"
	canonicalHeaderIfNoneMatch     = "If-None-Match"
	canonicalHeaderContentLength   = "Content-Length"
	canonicalHeaderContentEncoding = "Content-Encoding"
	headerValProtocol              = []string{currentProtocolHeaderVal}
	headerValVersion               = []string{protocol.AppVersion}
	headerValApp                   = []string{compat.AppPebble}
	headerValOne                   = []string{"1"}
	headerValJSONUTF8              = []string{"application/json; charset=utf-8"}
	headerValJSON                  = []string{"application/json"}
	headerValNoCache               = []string{"no-cache"}
	headerValAcceptEncoding        = []string{"Accept-Encoding"}
	headerValGzip                  = []string{"gzip"}
)

func isLoopbackRequestHost(host string) bool {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	// Fast path for standard host:port without net.SplitHostPort.
	if strings.HasPrefix(host, "127.0.0.1:") || strings.HasPrefix(host, "localhost:") || strings.HasPrefix(host, "[::1]:") {
		return true
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h == "127.0.0.1" || h == "localhost" || h == "::1"
	}
	return false
}

func (s *HTTPServer) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origins := r.Header["Origin"]; len(origins) > 0 && origins[0] != "" {
			if !originHostMatches(origins[0], r.Host) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin request rejected"})
				return
			}
		}
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/hooks/") && s.hasWebhookSecretForPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		tunneled := viaTailcat(r) || viaTailscale(r) || tunnel.ViaTunnel(r)
		if isLoopbackHost(s.cfg.Host) && !tunneled {
			if !isLoopbackRequestHost(r.Host) {
				writeForbidden(w, "invalid_host", "non-loopback Host header rejected for loopback-bound Hub")
				return
			}
		}
		publicAssetOrTicket := r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/assets/") || ((r.Method == http.MethodGet || r.Method == http.MethodHead) && isPublicRootAsset(r.URL.Path)) || r.URL.Path == "/api/login" || isPublicMeshOnboardingRoute(r.Method, r.URL.Path) || (r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/media/") && s.validMediaTicket(strings.TrimPrefix(r.URL.Path, "/api/media/"), queryParamFast(r.URL.RawQuery, "ticket"))) || (r.Method == http.MethodGet && s.validWorkspaceFileRawRequest(r))
		if !publicAssetOrTicket {
			principal, denial, ok := s.authenticateRequestDetailed(r, tunneled)
			if !ok {
				status := denial.status
				if status != http.StatusForbidden {
					status = http.StatusUnauthorized
				}
				code := denial.code
				if code == "" {
					if status == http.StatusForbidden {
						code = "forbidden"
					} else {
						code = "unauthorized"
					}
				}
				reason := denial.reason
				if reason == "" {
					reason = code
				}
				peerID := cmp.Or(strings.TrimSpace(denial.peerID), s.selfPeerID())
				w.Header().Set(HeaderPebbleErrorCode, code)
				if peerID != "" {
					w.Header().Set(HeaderPebblePeerID, peerID)
				}
				payload := map[string]any{
					"error":     reason,
					"code":      code,
					"retryable": denial.retryable,
					"reason":    reason,
					"message":   reason,
				}
				if peerID != "" {
					payload["peerId"] = peerID
				}
				writeJSON(w, status, payload)
				return
			}
			r = r.WithContext(withAuthPrincipal(r.Context(), principal))
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			hdr := w.Header()
			hdr[canonicalHeaderProtocol] = headerValProtocol
			hdr[canonicalHeaderVersion] = headerValVersion
			hdr[canonicalHeaderApp] = headerValApp
			hdr[canonicalHeaderH2C] = headerValOne
			hdr[canonicalHeaderAcceptGzip] = headerValOne
			if !publicAssetOrTicket {
				if !compat.IsPairingExemptPath(r.URL.Path) {
					if isNodeAgentRoute(r.Method, r.URL.Path) {
						if !s.enforceNodeProtocol(w, r, 0) {
							return
						}
					} else if !isNodeBundleRoute(r.Method, r.URL.Path) && !s.enforceClientProtocol(w, r) {
						return
					}
				}
				if tunneled && s.shouldAdvertiseDirectMeshUpgrade(r) {
					if dlink := s.cachedDirectMeshLink(); dlink != "" {
						w.Header().Set("X-Pebble-Direct-Mesh", dlink)
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
func isLoopbackHost(host string) bool {
	switch host {
	case "", "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}
func (s *HTTPServer) hasAuthConfigured() bool {
	return s.loadAuthTokenIndex().hasAuth
}
func (s *HTTPServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.loginLimiter != nil && !s.loginLimiter.Allow(extractRemoteIP(r), time.Now()) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many login attempts, please retry later", "code": "rate_limited"})
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	token := s.apiToken()
	if token == "" {
		tunneled := viaTailcat(r) || viaTailscale(r) || tunnel.ViaTunnel(r)
		if !s.hasAuthConfigured() || (!tunneled && s.isTrustedDirectLoopbackRequest(r)) {
			http.SetCookie(w, &http.Cookie{Name: authCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: -1})
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid token"})
		return
	}
	if !constantTimeStringEqual(req.Token, token) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid token"})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: authCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: 30 * 24 * 3600})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

var (
	embeddedDistOnce       sync.Once
	embeddedDistFS         fs.FS
	embeddedDistFileServer http.Handler
	embeddedIndexHTML      []byte
	embeddedIndexErr       error
)

func getEmbeddedWebDist() (fs.FS, http.Handler, []byte, error) {
	embeddedDistOnce.Do(func() {
		embeddedDistFS = web.DistFS()
		embeddedDistFileServer = http.FileServer(http.FS(embeddedDistFS))
		embeddedIndexHTML, embeddedIndexErr = fs.ReadFile(embeddedDistFS, "index.html")
	})
	return embeddedDistFS, embeddedDistFileServer, embeddedIndexHTML, embeddedIndexErr
}

func webDistFS() fs.FS {
	if dir := strings.TrimSpace(os.Getenv("PEBBLE_WEB_DIST_DIR")); dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return os.DirFS(dir)
		}
	}
	dist, _, _, _ := getEmbeddedWebDist()
	return dist
}

const webUICSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"

func setWebSecurityHeaders(w http.ResponseWriter, includeCSP bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if includeCSP {
		w.Header().Set("Content-Security-Policy", webUICSP)
	}
}
func (s *HTTPServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	var dist fs.FS
	var fileSrv http.Handler
	var indexData []byte
	var indexErr error
	useEmbedded := true
	if dir := strings.TrimSpace(os.Getenv("PEBBLE_WEB_DIST_DIR")); dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			dist = os.DirFS(dir)
			useEmbedded = false
		}
	}
	if useEmbedded {
		dist, fileSrv, indexData, indexErr = getEmbeddedWebDist()
	}
	clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if clean == "" || clean == "." {
		var data []byte
		var err error
		if useEmbedded {
			data, err = indexData, indexErr
		} else {
			data, err = fs.ReadFile(dist, "index.html")
		}
		if err != nil {
			http.Error(w, "web ui not built", http.StatusInternalServerError)
			return
		}
		setWebSecurityHeaders(w, true)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	if info, err := fs.Stat(dist, clean); err == nil && !info.IsDir() {
		setWebSecurityHeaders(w, false)
		if strings.HasPrefix(clean, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if fileSrv == nil {
			fileSrv = http.FileServer(http.FS(dist))
		}
		fileSrv.ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}
func (s *HTTPServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

const sseMaxFlushBatch = 16

var sseWriteTimeout = 10 * time.Second

var sseReadyFrame, ssePingFrame = []byte("event: ready\ndata: {}\n\n"), []byte(": ping\n\n")
var sseKeepaliveInterval = 6 * time.Second

func writeSSEBytes(w http.ResponseWriter, guard *sseDeadlineGuard, data []byte) error {
	if guard != nil && !guard.setWriteDeadline(time.Now().Add(sseWriteTimeout)) {
		return context.Canceled
	}
	_, err := w.Write(data)
	return err
}
func flushSSE(rc *http.ResponseController, guard *sseDeadlineGuard) error {
	if guard != nil && !guard.setWriteDeadline(time.Now().Add(sseWriteTimeout)) {
		return context.Canceled
	}
	err := rc.Flush()
	if guard != nil {
		guard.clearWriteDeadline()
	}
	return err
}

type sseReadyFrameCacheEntry struct {
	epoch string
	wire  []byte
}

var sseReadyFrameCache atomic.Pointer[sseReadyFrameCacheEntry]

func formatSSEReadyFrame(epoch string) []byte {
	if epoch == "" {
		return sseReadyFrame
	}
	if cached := sseReadyFrameCache.Load(); cached != nil && cached.epoch == epoch {
		return cached.wire
	}
	wire := []byte(": epoch=" + epoch + "\nevent: ready\ndata: {}\n\n")
	sseReadyFrameCache.Store(&sseReadyFrameCacheEntry{epoch: epoch, wire: wire})
	return wire
}
func (s *HTTPServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	if s.hub == nil {
		http.Error(w, "hub unavailable", http.StatusServiceUnavailable)
		return
	}
	var lastEventID string
	if r.URL.RawQuery != "" {
		if rawSince, hasSince := queryParamFastOK(r.URL.RawQuery, "since"); hasSince {
			if rawSince = strings.TrimSpace(rawSince); rawSince == "" {
				lastEventID = "0"
			} else {
				if _, err := hub.ParseSSECursor(rawSince); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid since cursor"})
					return
				}
				lastEventID = rawSince
			}
		} else if rawLastID := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "lastEventId")); rawLastID != "" {
			if _, err := hub.ParseSSECursor(rawLastID); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid lastEventId cursor"})
				return
			}
			lastEventID = rawLastID
		} else {
			lastEventID = strings.TrimSpace(r.Header.Get("Last-Event-ID"))
		}
	} else {
		lastEventID = strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	}
	rc := http.NewResponseController(w)
	resetCh, guard, unregisterSSE := s.registerSSE(rc)
	defer unregisterSSE()
	if clientID := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "clientId")); clientID != "" {
		untrackPresence := s.trackSSEClientPresence(clientID)
		defer untrackPresence()
	}
	select {
	case <-resetCh:
		return
	case <-r.Context().Done():
		return
	default:
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	subID, ch, resume := s.hub.SubscribeSSEWithResume(lastEventID)
	defer s.hub.Unsubscribe(subID)
	sendSlowConsumerResync := func() {
		if wire := s.hub.ResyncFrameNow(hub.ResyncReasonSlowConsumer); len(wire) > 0 {
			if writeSSEBytes(w, guard, wire) == nil {
				_ = flushSSE(rc, guard)
			}
		}
	}
	if err := writeSSEBytes(w, guard, formatSSEReadyFrame(resume.Epoch)); err != nil {
		return
	}
	if resume.NeedsResync && len(resume.ResyncFrame.Wire) > 0 {
		select {
		case <-r.Context().Done():
			return
		case <-resetCh:
			return
		case <-resume.Dropped:
			sendSlowConsumerResync()
			return
		default:
		}
		if err := writeSSEBytes(w, guard, resume.ResyncFrame.Wire); err != nil {
			return
		}
	}
	for _, frame := range resume.Missed {
		select {
		case <-r.Context().Done():
			return
		case <-resetCh:
			return
		case <-resume.Dropped:
			sendSlowConsumerResync()
			return
		default:
		}
		if len(frame.Wire) == 0 {
			continue
		}
		if err := writeSSEBytes(w, guard, frame.Wire); err != nil {
			return
		}
	}
	if err := flushSSE(rc, guard); err != nil {
		return
	}
	keepalive := time.NewTicker(sseKeepaliveInterval)
	defer keepalive.Stop()
	var batchBuf []byte
	for {
		select {
		case <-r.Context().Done():
			return
		case <-resetCh:
			return
		case <-resume.Dropped:
			sendSlowConsumerResync()
			return
		default:
		}
		select {
		case <-r.Context().Done():
			return
		case <-resetCh:
			return
		case <-resume.Dropped:
			sendSlowConsumerResync()
			return
		case <-keepalive.C:
			if err := writeSSEBytes(w, guard, ssePingFrame); err != nil {
				return
			}
			if err := flushSSE(rc, guard); err != nil {
				return
			}
		case frame, ok := <-ch:
			if !ok {
				select {
				case <-resume.Dropped:
					sendSlowConsumerResync()
				default:
				}
				return
			}
			var singleWire []byte
			batchBuf = batchBuf[:0]
			written := 0
			if len(frame.Wire) > 0 {
				singleWire = frame.Wire
				written = 1
			}
			channelClosed := false
			for written < sseMaxFlushBatch {
				select {
				case <-r.Context().Done():
					return
				case <-resetCh:
					return
				case <-resume.Dropped:
					sendSlowConsumerResync()
					return
				default:
				}
				select {
				case nextFrame, ok := <-ch:
					if !ok {
						channelClosed = true
						goto flushBatch
					}
					if len(nextFrame.Wire) == 0 {
						continue
					}
					if written == 0 {
						singleWire = nextFrame.Wire
						written = 1
						continue
					}
					if written == 1 {
						batchBuf = append(batchBuf, singleWire...)
						singleWire = nil
					}
					batchBuf = append(batchBuf, nextFrame.Wire...)
					written++
				default:
					goto flushBatch
				}
			}
		flushBatch:
			if written > 0 {
				out := batchBuf
				if written == 1 {
					out = singleWire
				}
				if err := writeSSEBytes(w, guard, out); err != nil {
					return
				}
				if err := flushSSE(rc, guard); err != nil {
					return
				}
				zzSet(cap(batchBuf) > 256<<10, &batchBuf, nil)
			}
			if channelClosed {
				select {
				case <-resume.Dropped:
					sendSlowConsumerResync()
				default:
				}
				return
			}
		}
	}
}
func (s *HTTPServer) virtualSupported() bool {
	s.virtualSupOnce.Do(func() {
		if eng := s.localDeskStatusEngine(); eng != nil {
			s.virtualSup = eng.VirtualSupported()
		}
	})
	return s.virtualSup
}
func (s *HTTPServer) localHEVCSupported() bool {
	if s.hevcSupportedOverride != nil {
		return *s.hevcSupportedOverride
	}
	return protocol.HostSupportsDesktopWSHEVC()
}
func (s *HTTPServer) hevcSupported() bool {
	if s.hevcSupportedOverride != nil {
		return *s.hevcSupportedOverride
	}
	if protocol.HostSupportsDesktopWSHEVC() {
		return true
	}
	return s.nodes().HasConnectedOSWithCapability("darwin", protocol.CapNodeDesktopV2Video)
}
func (s *HTTPServer) serverInfo() protocol.ServerInfo {
	info := protocol.BuildServerInfoWithOptions(protocol.ServerCapabilitiesOptions{VirtualSupported: s.virtualSupported(), HEVCSupported: s.hevcSupported()})
	info.HostID = s.selfHostID()
	info.Draining = s.hub != nil && s.hub.IsDraining()
	return info
}
func (s *HTTPServer) serverInfoForSameHost(same bool) protocol.ServerInfo {
	info := s.serverInfo()
	info.ClientSameHost = &same
	return info
}
func (s *HTTPServer) serverInfoForRequest(r *http.Request) protocol.ServerInfo {
	return s.serverInfoForSameHost(s.isSameHostInteractiveClient(r))
}
func (s *HTTPServer) handleMeta(w http.ResponseWriter, r *http.Request) {
	if !viaTailcat(r) && !viaTailscale(r) {
		w.Header().Set("X-Pebble-PID", strconv.Itoa(os.Getpid()))
		if s.hub != nil && s.hub.IsDraining() {
			w.Header().Set("X-Pebble-Draining", "1")
		}
	}
	writeJSON(w, http.StatusOK, s.serverInfoForRequest(r))
}
func queryBool(r *http.Request, name string) bool {
	if r == nil || r.URL == nil {
		return false
	}
	v := strings.TrimSpace(queryParamFast(r.URL.RawQuery, name))
	return v == "1" || strings.EqualFold(v, "true")
}

const maxPooledJSONBufCap = 256 << 10

type pooledJSONEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var jsonBufPool = sync.Pool{
	New: func() any {
		p := &pooledJSONEncoder{}
		p.buf.Grow(2048)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	p := jsonBufPool.Get().(*pooledJSONEncoder)
	p.buf.Reset()
	err := p.enc.Encode(payload)
	w.Header()[canonicalHeaderContentType] = headerValJSONUTF8
	w.WriteHeader(status)
	_, _ = w.Write(p.buf.Bytes())
	if err == nil && p.buf.Cap() <= maxPooledJSONBufCap {
		p.buf.Reset()
		jsonBufPool.Put(p)
	}
}
func writeDecodeMessageBodyErr(w http.ResponseWriter, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error": "message exceeds maximum size limit; send long content as a file attachment",
			"code":  protocol.ErrCodeMessageTooLarge,
		})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
}
func writeHubErr(w http.ResponseWriter, err error) {
	if errors.Is(err, hub.ErrHubDraining) {
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "hub_draining", "draining": true})
		return
	}
	var portErr *config.RoutinePortabilityError
	if errors.As(err, &portErr) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": portErr.Error(), "code": "routine_not_portable", "issues": portErr.Issues})
		return
	}
	status, code := http.StatusBadRequest, project.ErrorCode(err)
	switch {
	case errors.Is(err, hub.ErrKeepWaitingReasonRequired):
		status, code = http.StatusBadRequest, "keep_waiting_reason_required"
	case errors.Is(err, hub.ErrProjectNotFound):
		status, code = http.StatusNotFound, cmp.Or(code, "project_not_found")
	case errors.Is(err, hub.ErrProjectExists):
		status, code = http.StatusConflict, cmp.Or(code, "project_exists")
	case errors.Is(err, hub.ErrNodeOffline):
		status, code = http.StatusServiceUnavailable, cmp.Or(code, "node_offline")
	case errors.Is(err, scheduler.ErrTargetDeviceOffline):
		status, code = http.StatusBadGateway, cmp.Or(code, "target_device_offline")
	case errors.Is(err, hub.ErrBotNotFound):
		status, code = http.StatusNotFound, cmp.Or(code, "bot_not_found")
	case errors.Is(err, hub.ErrRoutineNotFound):
		status, code = http.StatusNotFound, cmp.Or(code, "routine_not_found")
	case errors.Is(err, state.ErrTaskNotFound):
		status, code = http.StatusNotFound, cmp.Or(code, "task_not_found")
	case errors.Is(err, state.ErrRippleNotFound):
		status, code = http.StatusNotFound, cmp.Or(code, "ripple_not_found")
	case errors.Is(err, hub.ErrWorktreeNotFound):
		status, code = http.StatusNotFound, cmp.Or(code, "worktree_not_found")
	case errors.Is(err, project.ErrMirrorNotFound):
		status, code = http.StatusNotFound, cmp.Or(code, "mirror_not_found")
	case errors.Is(err, hub.ErrForbidden), errors.Is(err, hub.ErrProjectForbidden), errors.Is(err, project.ErrRefForbidden), errors.Is(err, project.ErrWriteForbidden):
		status, code = http.StatusForbidden, cmp.Or(code, "forbidden")
	case errors.Is(err, scheduler.ErrRoutineAlreadyRunning):
		status, code = http.StatusConflict, cmp.Or(code, "routine_already_running")
	case errors.Is(err, hub.ErrLandConflict):
		status, code = http.StatusConflict, cmp.Or(code, "land_conflict")
	case errors.Is(err, hub.ErrUnlandedWorktreeChanges):
		status, code = http.StatusConflict, cmp.Or(code, "worktree_unlanded_changes")
	case errors.Is(err, project.ErrRootCommitMismatch):
		status, code = http.StatusConflict, cmp.Or(code, "root_commit_mismatch")
	case errors.Is(err, project.ErrRepoBusy):
		status, code = http.StatusConflict, cmp.Or(code, "repo_busy")
	case errors.Is(err, project.ErrMountConflict):
		status, code = http.StatusConflict, cmp.Or(code, "mount_conflict")
	case errors.Is(err, project.ErrNodeAlreadyMounted):
		status, code = http.StatusConflict, cmp.Or(code, "node_already_mounted")
	case errors.Is(err, project.ErrPayloadTooLarge):
		status, code = http.StatusRequestEntityTooLarge, cmp.Or(code, "payload_too_large")
	case code == project.ErrCodeUpstreamSyncFailed:
		status = http.StatusBadGateway
	}
	payload := map[string]any{"error": err.Error()}
	if code != "" {
		payload["code"] = code
	}
	writeJSON(w, status, payload)
}
