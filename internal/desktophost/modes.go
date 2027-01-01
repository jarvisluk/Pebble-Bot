package desktophost

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type JoinMeshRequest struct {
	Link          string `json:"link"`
	Token         string `json:"token,omitempty"`
	DeviceName    string `json:"deviceName,omitempty"`
	PriorityTier  string `json:"priorityTier,omitempty"`
	LegacyMigrate bool   `json:"legacyMigrate,omitempty"`
}
type LANDiscoveryResponse struct {
	Peers  []mesh.LANDiscoveredPeer `json:"peers"`
	Groups []mesh.LANMeshGroup      `json:"groups"`
}

func (h *Host) Start(p Prefs) {
	h.CancelLANJoinRequest()
	h.preemptActiveStart()
	h.opMu.Lock()
	modeURL, ok := h.startLocked(p)
	h.opMu.Unlock()
	zzIf(ok && h.hooks.OnModeURL != nil, func() { h.hooks.OnModeURL(modeURL) })
}
func (h *Host) StartCreateMesh(deviceName, priorityTier string) {
	p := h.Prefs()
	p.Mode = "local"
	zzIf(strings.TrimSpace(deviceName) != "", func() { p.DeviceName = strings.TrimSpace(deviceName) })
	if strings.TrimSpace(priorityTier) != "" {
		if norm, err := protocol.NormalizePriorityTier(priorityTier); err == nil && norm != "" {
			p.PriorityTier = norm
		}
	}
	p.LegacyRemoteLink, p.LegacyRemoteToken = "", ""
	h.Start(p)
}
func (h *Host) startLocked(p Prefs) (string, bool) {
	h.haltLocked()
	h.setStatusState("starting", "")
	if mode := strings.ToLower(strings.TrimSpace(p.Mode)); mode != "local" {
		h.setStatusState("error", "desktop runs exclusively as a local mesh peer; remote proxy mode has been removed")
		return "", false
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.setActiveStartCancel(cancel)
	defer h.setActiveStartCancel(nil)
	h.mu.Lock()
	h.localSessionGen++
	sessionGen := h.localSessionGen
	h.mu.Unlock()
	committed := make(chan struct{})
	done := make(chan struct{})
	modeURL, tok, err := h.startLocal(ctx, p, sessionGen, committed, done)
	if err != nil {
		preempted := ctx.Err() != nil
		cancel()
		close(committed)
		<-done
		zzIf(!preempted, func() { h.setStatusState("error", err.Error()) })
		return "", false
	}
	if ctx.Err() != nil {
		cancel()
		close(committed)
		<-done
		return "", false
	}
	h.mu.Lock()
	prevPrefs := h.prefs
	h.prefs.Mode = "local"
	zzIf(strings.TrimSpace(p.DeviceName) != "", func() { h.prefs.DeviceName = strings.TrimSpace(p.DeviceName) })
	zzIf(strings.TrimSpace(p.PriorityTier) != "", func() { h.prefs.PriorityTier = protocol.EffectivePriorityTier(p.PriorityTier) })
	h.prefs.LegacyRemoteLink, h.prefs.LegacyRemoteToken, h.activeURL, h.activeToken = "", "", strings.TrimRight(modeURL, "/"), tok
	prefsChanged := h.prefs != prevPrefs
	h.stop = func() { cancel(); <-done }
	h.mu.Unlock()
	h.setStatusState("", "")
	close(committed)
	zzIf(prefsChanged, func() { h.Save() })
	return modeURL, true
}
var (
	localDrainRetryTimeout   = 40 * time.Second
	localOtherPebbleGrace    = 3 * time.Second
	localAddrInUsePollPeriod = 150 * time.Millisecond
	localStartReadyTimeout   = 15 * time.Second
	localReusedMonitorPeriod = 2 * time.Second
)

type localMetaProbe struct {
	status   int
	pid      string
	draining bool
	info     protocol.ServerInfo
	err      error
}

func isUpgradeVersionMismatch(info protocol.ServerInfo) bool {
	if v := strings.TrimSpace(info.Version); v != "" && protocol.AppVersion != "" && v != protocol.AppVersion {
		return true
	}
	if c := strings.TrimSpace(info.Commit); c != "" && protocol.BuildCommit != "" && c != protocol.BuildCommit {
		return true
	}
	return false
}

func probeLocalMeta(ctx context.Context, client *http.Client, base, token string) localMetaProbe {
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/meta", nil)
	if err != nil {
		return localMetaProbe{err: err}
	}
	zzIf(token != "", func() { req.Header.Set("Authorization", "Bearer "+token) })
	r, err := client.Do(req)
	if err != nil {
		return localMetaProbe{err: err}
	}
	defer r.Body.Close()
	out := localMetaProbe{
		status:   r.StatusCode,
		pid:      strings.TrimSpace(r.Header.Get("X-Pebble-PID")),
		draining: strings.TrimSpace(r.Header.Get("X-Pebble-Draining")) == "1",
	}
	if r.StatusCode == http.StatusOK {
		_ = json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&out.info)
		if out.info.Draining {
			out.draining = true
		}
	}
	return out
}

func (h *Host) isSameOriginProbe(probe localMetaProbe) bool {
	expectedHostID := strings.TrimSpace(h.localHostID())
	actualHostID := strings.TrimSpace(probe.info.HostID)
	if expectedHostID != "" && actualHostID != "" && actualHostID != expectedHostID {
		return false
	}
	return true
}

func (h *Host) waitForPortReleaseOnAddrInUse(ctx context.Context, client *http.Client, base, token, myPID string, retryStarted time.Time) bool {
	sawDrainingOrUpgrade := false
	var lastLogAt time.Time
	for {
		if ctx.Err() != nil {
			return false
		}
		probe := probeLocalMeta(ctx, client, base, token)
		if probe.err != nil {
			// Port may have just been released between ListenAndServe and this probe.
			budget := localOtherPebbleGrace
			if sawDrainingOrUpgrade {
				budget = localDrainRetryTimeout
			}
			if time.Since(retryStarted) >= budget {
				return false
			}
			timer := time.NewTimer(localAddrInUsePollPeriod)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false
			case <-timer.C:
				return true
			}
		}
		isPebble := probe.status == http.StatusOK && (probe.pid != "" || probe.info.ProtocolVersion > 0 || strings.TrimSpace(probe.info.HostID) != "")
		if !isPebble || (probe.pid == myPID && !probe.draining) || !h.isSameOriginProbe(probe) {
			return false
		}
		if probe.draining || isUpgradeVersionMismatch(probe.info) {
			sawDrainingOrUpgrade = true
		}
		budget := localOtherPebbleGrace
		if sawDrainingOrUpgrade {
			budget = localDrainRetryTimeout
		}
		if lastLogAt.IsZero() || time.Since(lastLogAt) >= 5*time.Second {
			log.Printf("[desktophost] waiting for local Pebble instance (pid=%s draining=%v version=%s) to release %s (budget=%s)", probe.pid, probe.draining, strings.TrimSpace(probe.info.Version), base, budget)
			lastLogAt = time.Now()
		}
		if time.Since(retryStarted) >= budget {
			return false
		}
		timer := time.NewTimer(localAddrInUsePollPeriod)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

func (h *Host) watchReusedLocalService(ctx context.Context, p Prefs, base, token, reusedPID string, done chan struct{}) {
	defer close(done)
	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: 1500 * time.Millisecond, Transport: tr}
	interval := localReusedMonitorPeriod
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	consecutiveFails := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		probe := probeLocalMeta(ctx, client, base, token)
		if ctx.Err() != nil {
			return
		}
		if probe.status == http.StatusUnauthorized {
			if fresh := h.RefreshLocalToken(true); fresh != token {
				token = fresh
				probe = probeLocalMeta(ctx, client, base, token)
				if ctx.Err() != nil {
					return
				}
			}
		}
		if probe.err != nil || probe.status != http.StatusOK {
			consecutiveFails++
			if consecutiveFails >= 2 {
				log.Printf("[desktophost] reused local Pebble service (pid=%s) stopped responding; starting embedded Hub on %s", reusedPID, base)
				if ctx.Err() == nil {
					go h.Start(p)
				}
				return
			}
			continue
		}
		if probe.draining || isUpgradeVersionMismatch(probe.info) {
			log.Printf("[desktophost] reused local Pebble service (pid=%s draining=%v version=%s) is shutting down; taking over %s", reusedPID, probe.draining, strings.TrimSpace(probe.info.Version), base)
			if ctx.Err() == nil {
				go h.Start(p)
			}
			return
		}
		consecutiveFails = 0
	}
}

func (h *Host) watchEmbeddedLocalExit(ctx context.Context, sessionGen uint64, committed <-chan struct{}, attemptDone <-chan struct{}, errc <-chan error, done chan struct{}) {
	defer close(done)
	<-attemptDone
	var serveErr error
	select {
	case serveErr = <-errc:
	default:
	}
	select {
	case <-committed:
	case <-ctx.Done():
		return
	}
	if ctx.Err() != nil {
		return
	}
	errMsg := "local service exited unexpectedly"
	if serveErr != nil {
		errMsg = fmt.Sprintf("local service exited: %v", serveErr)
	}
	log.Printf("[desktophost] embedded local service exited unexpectedly: %s", errMsg)
	notify := false
	h.mu.Lock()
	if h.localSessionGen == sessionGen {
		h.activeURL = ""
		h.activeToken = ""
		h.stop = nil
		h.status = ""
		h.statusState = "error"
		h.statusError = errMsg
		notify = true
	}
	h.mu.Unlock()
	if notify {
		h.notify()
	}
}

func (h *Host) startLocal(ctx context.Context, p Prefs, sessionGen uint64, committed <-chan struct{}, done chan struct{}) (string, string, error) {
	if h.hooks.ServeLocal == nil {
		close(done)
		return "", "", errors.New("local server handler not configured")
	}
	if err := EnsureConfig(h.dir); err != nil {
		close(done)
		return "", "", err
	}
	cfg, _, err := config.Load(h.dir, "")
	if err != nil {
		close(done)
		return "", "", err
	}
	needName := strings.TrimSpace(p.DeviceName) != "" && (cfg.Node == nil || strings.TrimSpace(cfg.Node.Name) == "")
	needTier := strings.TrimSpace(p.PriorityTier) != "" && (cfg.Node == nil || strings.TrimSpace(cfg.Node.PriorityTier) == "")
	if needName || needTier {
		_ = config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
			zzIf(raw.Node == nil, func() { raw.Node = &config.NodeConfig{} })
			zzIf(strings.TrimSpace(p.DeviceName) != "" && strings.TrimSpace(raw.Node.Name) == "", func() { raw.Node.Name = strings.TrimSpace(p.DeviceName) })
			zzIf(strings.TrimSpace(p.PriorityTier) != "" && strings.TrimSpace(raw.Node.PriorityTier) == "", func() { raw.Node.PriorityTier = protocol.EffectivePriorityTier(p.PriorityTier) })
			return nil
		})
	}
	base := cfg.HTTP.BaseURL()
	warmClient := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	warmSettingsAsync := func() {
		// Warm /api/settings asynchronously so cold start never stalls activeURL broadcast.
		go func(apiBase, apiTok string) {
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			defer wcancel()
			if sreq, serr := http.NewRequestWithContext(wctx, http.MethodGet, apiBase+"/api/settings", nil); serr == nil {
				zzIf(apiTok != "", func() { sreq.Header.Set("Authorization", "Bearer "+apiTok) })
				if sr, serr := warmClient.Do(sreq); serr == nil {
					sr.Body.Close()
				}
			}
		}(base, cfg.HTTP.APIToken)
	}
	myPID := strconv.Itoa(os.Getpid())
	// Probe for an already-running, healthy, same-origin local Pebble service BEFORE
	// launching ServeLocal so we never open hub.db/Mesh/Vault or tear down an online
	// service's Vault socket when attaching to an existing instance.
	if pid, hostID, ok := h.probeReusableLocalService(ctx, warmClient, base, cfg.HTTP.APIToken); ok {
		log.Printf("[desktophost] local port already served by healthy Pebble instance (pid=%s hostId=%s); reusing %s", pid, hostID, base)
		warmSettingsAsync()
		go h.watchReusedLocalService(ctx, p, base, cfg.HTTP.APIToken, pid, done)
		return base + "/", cfg.HTTP.APIToken, nil
	}
	retryStarted := time.Now()
	maxHandoverDeadline := retryStarted.Add(localDrainRetryTimeout + localStartReadyTimeout)
	for {
		attemptDone := make(chan struct{})
		errc := make(chan error, 1)
		go func() { errc <- h.hooks.ServeLocal(ctx, h.dir); close(attemptDone) }()
		startedAt := time.Now()
		readyDeadline := startedAt.Add(localStartReadyTimeout)
		retryAddrInUse := false
		handleServeExit := func(serveErr error) (string, string, error, bool) {
			if isAddrInUseError(serveErr) || errors.Is(serveErr, hub.ErrHubInstanceLocked) {
				if h.waitForPortReleaseOnAddrInUse(ctx, warmClient, base, cfg.HTTP.APIToken, myPID, retryStarted) {
					return "", "", nil, true
				}
				if pid, hostID, ok := h.probeReusableLocalService(ctx, warmClient, base, cfg.HTTP.APIToken); ok {
					log.Printf("[desktophost] local port already served by healthy Pebble instance (pid=%s hostId=%s); reusing %s", pid, hostID, base)
					warmSettingsAsync()
					go h.watchReusedLocalService(ctx, p, base, cfg.HTTP.APIToken, pid, done)
					return base + "/", cfg.HTTP.APIToken, nil, false
				}
				if errors.Is(serveErr, hub.ErrHubInstanceLocked) {
					close(done)
					return "", "", fmt.Errorf("local state directory is already locked by another Pebble process: %w", serveErr), false
				}
				addr := strings.TrimPrefix(strings.TrimPrefix(base, "http://"), "https://")
				close(done)
				return "", "", fmt.Errorf("local port %s is already in use by another process", addr), false
			}
			close(done)
			return "", "", fmt.Errorf("local service exited: %v", serveErr), false
		}
		for time.Now().Before(readyDeadline) {
			if err := ctx.Err(); err != nil {
				go func() { <-attemptDone; close(done) }()
				return "", "", err
			}
			select {
			case err := <-errc:
				<-attemptDone
				url, tok, rerr, retry := handleServeExit(err)
				if retry {
					retryAddrInUse = true
					break
				}
				return url, tok, rerr
			default:
			}
			probe := probeLocalMeta(ctx, warmClient, base, cfg.HTTP.APIToken)
			if probe.err == nil && probe.status == http.StatusOK {
				if (probe.pid == "" || probe.pid == myPID) && !probe.draining {
					go h.watchEmbeddedLocalExit(ctx, sessionGen, committed, attemptDone, errc, done)
					warmSettingsAsync()
					return base + "/", cfg.HTTP.APIToken, nil
				}
				// Another same-origin Pebble is draining or upgrading while ServeLocal waits in Listen(ctx).
				if h.isSameOriginProbe(probe) && (probe.draining || isUpgradeVersionMismatch(probe.info)) {
					if extended := time.Now().Add(localStartReadyTimeout); extended.After(readyDeadline) {
						if extended.After(maxHandoverDeadline) {
							readyDeadline = maxHandoverDeadline
						} else {
							readyDeadline = extended
						}
					}
				}
			}
			pollInterval := 15 * time.Millisecond
			if time.Since(startedAt) >= 2*time.Second {
				pollInterval = 50 * time.Millisecond
			}
			timer := time.NewTimer(pollInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				go func() { <-attemptDone; close(done) }()
				return "", "", ctx.Err()
			case err := <-errc:
				timer.Stop()
				<-attemptDone
				url, tok, rerr, retry := handleServeExit(err)
				if retry {
					retryAddrInUse = true
					break
				}
				return url, tok, rerr
			case <-timer.C:
			}
			if retryAddrInUse {
				break
			}
		}
		if retryAddrInUse {
			continue
		}
		go func() { <-attemptDone; close(done) }()
		return "", "", errors.New("local service did not respond")
	}
}

func isAddrInUseError(err error) bool {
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

// probeReusableLocalService checks whether an already-listening service at base is a healthy,
// non-draining, same-origin Pebble instance (same hostId when known, or authenticated with our API token).
func (h *Host) probeReusableLocalService(ctx context.Context, client *http.Client, base, apiToken string) (string, string, bool) {
	probe := probeLocalMeta(ctx, client, base, apiToken)
	if probe.err != nil || probe.status != http.StatusOK {
		return "", "", false
	}
	info := probe.info
	if info.ProtocolVersion <= 0 && strings.TrimSpace(info.HostID) == "" {
		return "", "", false
	}
	if probe.draining || isUpgradeVersionMismatch(info) {
		return "", "", false
	}
	if probe.pid != "" && probe.pid == strconv.Itoa(os.Getpid()) {
		return "", "", false
	}
	expectedHostID := strings.TrimSpace(h.localHostID())
	actualHostID := strings.TrimSpace(info.HostID)
	if expectedHostID != "" {
		if actualHostID == "" || actualHostID != expectedHostID {
			return "", "", false
		}
	} else if strings.TrimSpace(apiToken) == "" || info.ProtocolVersion <= 0 {
		return "", "", false
	}
	return probe.pid, actualHostID, true
}
func isJoinableLANMeshPeer(p mesh.LANDiscoveredPeer) bool {
	if st := strings.ToLower(strings.TrimSpace(p.ServiceType)); st != "" {
		stNorm := strings.TrimSuffix(st, ".")
		if !strings.HasSuffix(stNorm, ".local") {
			stNorm += ".local"
		}
		if stNorm+"." != mesh.MDNSServiceType {
			return false
		}
	}
	if svc := strings.ToLower(strings.TrimSpace(p.Service)); svc == "pebble-remote-desktop" || svc == "pebble-desktop" {
		return false
	}
	link := strings.TrimSpace(p.MeshLink)
	if !mesh.IsMeshURL(link) || !strings.Contains(link, "@") {
		return false
	}
	return len(p.Addrs) > 0 && strings.TrimSpace(p.PeerID) != ""
}

func (h *Host) DiscoverLANPeers(ctx context.Context, timeout time.Duration) LANDiscoveryResponse {
	zzIf(timeout <= 0, func() { timeout = 1500 * time.Millisecond })
	excludePeer := ""
	if id, err := mesh.LoadIdentity(mesh.IdentityPath(filepath.Join(h.dir, "state"))); err == nil && id != nil {
		excludePeer = id.PeerID.String()
	}
	browse := h.browseLANFn
	zzIf(browse == nil, func() { browse = mesh.BrowseLANPeers })
	peers, err := browse(ctx, timeout, excludePeer)
	if err != nil {
		return LANDiscoveryResponse{Peers: []mesh.LANDiscoveredPeer{}, Groups: []mesh.LANMeshGroup{}}
	}
	peers = mesh.FilterOutLocalPeers(peers)
	filtered := make([]mesh.LANDiscoveredPeer, 0, len(peers))
	for _, p := range peers {
		if isJoinableLANMeshPeer(p) {
			filtered = append(filtered, p)
		}
	}
	deduped := mesh.DeduplicateLANPeers(filtered)
	return LANDiscoveryResponse{Peers: deduped, Groups: mesh.GroupLANPeersByMesh(deduped)}
}
func (h *Host) resolveDeviceIdentityForJoin(deviceName, priorityTier string) (*mesh.Identity, string, string, error) {
	stateDir := filepath.Join(h.dir, "state")
	id, err := mesh.LoadOrCreateIdentity(stateDir)
	if err != nil {
		return nil, "", "", err
	}
	name := strings.TrimSpace(deviceName)
	zzIf(name == "", func() { name = strings.TrimSpace(h.Prefs().DeviceName) })
	zzIf(name == "", func() { name, _ = os.Hostname() })
	name = cmp.Or(name, "Desktop")
	tier := strings.TrimSpace(priorityTier)
	if tier == "" {
		tier = protocol.PeerPriorityStandard
	} else if norm, nerr := protocol.NormalizePriorityTier(tier); nerr == nil && norm != "" {
		tier = norm
	} else {
		tier = protocol.PeerPriorityStandard
	}
	return id, name, tier, nil
}
func (h *Host) applyJoinedBootstrapAndStart(devName, tier string, bootstrap tunnel.MeshBootstrapResult, skipLocalUnbox bool) error {
	if err := EnsureConfig(h.dir); err != nil {
		return err
	}
	cfg, _, err := config.Load(h.dir, "")
	if err != nil {
		return err
	}
	if err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		zzIf(raw.Node == nil, func() { raw.Node = &config.NodeConfig{} })
		raw.Node.Name, raw.Node.PriorityTier = devName, tier
		enabled := true
		zzIf(raw.Mesh == nil, func() { raw.Mesh = &config.MeshConfig{} })
		raw.Mesh.Enabled, raw.OnboardingCompleted = &enabled, true
		zzIf(raw.Sync == nil, func() { raw.Sync = &config.SyncConfig{} })
		peerID := strings.TrimSpace(bootstrap.RemoteHostID)
		zzIf(peerID == "", func() { peerID = strings.TrimSpace(bootstrap.InviterPeerID) })
		if peerURL := strings.TrimSpace(bootstrap.MeshLink); peerURL != "" {
			updated := false
			for i := range raw.Sync.Peers {
				if strings.EqualFold(strings.TrimSpace(raw.Sync.Peers[i].ID), peerID) || strings.TrimSpace(raw.Sync.Peers[i].URL) == peerURL {
					raw.Sync.Peers[i].URL = peerURL
					zzIf(bootstrap.Token != "", func() { raw.Sync.Peers[i].Token = bootstrap.Token })
					zzIf(bootstrap.InviterName != "", func() { raw.Sync.Peers[i].Label = bootstrap.InviterName })
					updated = true
					break
				}
			}
			if !updated {
				raw.Sync.Peers = append(raw.Sync.Peers, config.SyncPeerConfig{ID: peerID, Label: bootstrap.InviterName, URL: peerURL, Token: bootstrap.Token})
			}
		}
		return nil
	}); err != nil {
		return err
	}
	stateDir := config.StateDir(cfg, "")
	if stateDir == "" && strings.TrimSpace(cfg.StateFile) != "" {
		stateDir = filepath.Dir(cfg.StateFile)
	}
	var joinLock *hub.InstanceLock
	if stateDir != "" {
		var lockErr error
		joinLock, lockErr = hub.TryAcquireInstanceLock(stateDir)
		if lockErr != nil {
			return fmt.Errorf("acquire hub instance lock before join: %w", lockErr)
		}
	}
	if st, serr := state.NewStore(cfg.StateFile); serr == nil {
		if skipLocalUnbox {
			_ = st.SetMeta("local_setup_completed", "1")
		} else {
			_ = st.SetMeta("local_setup_completed", "0")
		}
		if meshID := strings.TrimSpace(bootstrap.MeshID); meshID != "" {
			_ = st.SetMeta(hub.GenesisMeshIDMetaKey, meshID)
		}
		if len(cfg.Bots) == 1 && config.IsUnmodifiedStarterBot(cfg.Bots[0]) {
			_ = st.SetMeta("pending_initial_mesh_sync", "1")
		}
		_ = st.Close()
	}
	if joinLock != nil {
		joinLock.Close()
	}
	h.mu.Lock()
	if bootstrap.Compat != nil {
		cp := *bootstrap.Compat
		h.joinCompat = &cp
	} else {
		h.joinCompat = nil
	}
	h.initialSyncWarning = ""
	h.mu.Unlock()
	p := h.Prefs()
	p.Mode, p.DeviceName, p.PriorityTier, p.LegacyRemoteLink, p.LegacyRemoteToken = "local", devName, tier, "", ""
	modeURL, ok := h.startLocked(p)
	if !ok {
		return errors.New("failed to start local peer after join")
	}
	syncBase, syncTok := strings.TrimRight(modeURL, "/"), h.Snapshot().ActiveToken
	go func() {
		sctx, scancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer scancel()
		req, rerr := http.NewRequestWithContext(sctx, http.MethodPost, syncBase+"/api/sync/now", strings.NewReader(`{"direction":"both"}`))
		if rerr != nil {
			h.setInitialSyncWarning(fmt.Sprintf("initial sync request failed: %v", rerr))
			return
		}
		req.Header.Set("Content-Type", "application/json")
		zzIf(syncTok != "", func() { req.Header.Set("Authorization", "Bearer "+syncTok) })
		resp, derr := (&http.Client{Timeout: 20 * time.Second}).Do(req)
		if derr != nil {
			h.setInitialSyncWarning(fmt.Sprintf("initial sync failed: %v", derr))
			return
		}
		if resp == nil {
			h.setInitialSyncWarning("initial sync failed: empty response")
			return
		}
		rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			var errPayload struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			_ = json.Unmarshal(rawBody, &errPayload)
			detail := strings.TrimSpace(errPayload.Error)
			if detail == "" {
				detail = strings.TrimSpace(string(rawBody))
			}
			if detail == "" {
				detail = http.StatusText(resp.StatusCode)
			}
			h.setInitialSyncWarning(fmt.Sprintf("initial sync failed (HTTP %d): %s", resp.StatusCode, detail))
			return
		}
		var syncResp struct {
			Error       string `json:"error"`
			SyncedPeers int    `json:"syncedPeers"`
		}
		if len(rawBody) > 0 && json.Unmarshal(rawBody, &syncResp) == nil && strings.TrimSpace(syncResp.Error) != "" {
			h.setInitialSyncWarning(fmt.Sprintf("initial sync warning: %s", strings.TrimSpace(syncResp.Error)))
			return
		}
		h.setInitialSyncWarning("")
	}()
	zzIf(h.hooks.OnModeURL != nil, func() { h.hooks.OnModeURL(modeURL) })
	return nil
}

func (h *Host) setInitialSyncWarning(msg string) {
	msg = strings.TrimSpace(msg)
	h.mu.Lock()
	changed := h.initialSyncWarning != msg
	h.initialSyncWarning = msg
	h.mu.Unlock()
	if changed {
		h.notify()
	}
}
func (h *Host) StartJoinMesh(req JoinMeshRequest) {
	h.CancelLANJoinRequest()
	h.preemptActiveStart()
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.haltLocked()
	h.setStatusState("starting", "")
	link, tok, skipUnbox, pSnap := strings.TrimSpace(req.Link), strings.TrimSpace(req.Token), req.LegacyMigrate, h.Prefs()
	if link == "" {
		link = strings.TrimSpace(pSnap.LegacyRemoteLink)
		zzIf(link != "", func() { skipUnbox = true })
		zzIf(tok == "", func() { tok = strings.TrimSpace(pSnap.LegacyRemoteToken) })
	} else if !skipUnbox && strings.TrimSpace(pSnap.LegacyRemoteLink) != "" && link == strings.TrimSpace(pSnap.LegacyRemoteLink) {
		skipUnbox = true
		zzIf(tok == "", func() { tok = strings.TrimSpace(pSnap.LegacyRemoteToken) })
	}
	if link == "" {
		h.setStatusState("error", "invite link is required")
		return
	}
	id, devName, tier, err := h.resolveDeviceIdentityForJoin(req.DeviceName, req.PriorityTier)
	if err != nil {
		h.setStatusState("error", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	h.setActiveStartCancel(cancel)
	defer func() {
		h.setActiveStartCancel(nil)
		cancel()
	}()
	joinFn := h.joinInviteFn
	zzIf(joinFn == nil, func() { joinFn = tunnel.JoinMeshByInvite })
	bs, err := joinFn(ctx, link, tunnel.MeshJoinClientOptions{Identity: id, Name: devName, Role: "peer", PriorityTier: tier, ExplicitTok: tok})
	if err != nil {
		zzIf(ctx.Err() == nil, func() { h.setStatusState("error", err.Error()) })
		return
	}
	if err := h.applyJoinedBootstrapAndStart(devName, tier, bs, skipUnbox); err != nil {
		h.setStatusState("error", err.Error())
	}
}
func (h *Host) StartLANJoinRequest(ctx context.Context, targetLink, deviceName, priorityTier string) (tunnel.LANJoinPending, error) {
	if targetLink = strings.TrimSpace(targetLink); targetLink == "" {
		return tunnel.LANJoinPending{}, errors.New("targetLink is required")
	}
	h.CancelLANJoinRequest()
	id, devName, tier, err := h.resolveDeviceIdentityForJoin(deviceName, priorityTier)
	if err != nil {
		return tunnel.LANJoinPending{}, err
	}
	reqFn := h.reqLANJoinFn
	zzIf(reqFn == nil, func() { reqFn = tunnel.RequestLANJoin })
	pending, err := reqFn(ctx, targetLink, tunnel.MeshJoinClientOptions{Identity: id, Name: devName, Role: "peer", PriorityTier: tier})
	if err != nil {
		return tunnel.LANJoinPending{}, err
	}
	pctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
	h.lanJoinMu.Lock()
	h.lanJoinCancel = cancel
	cp := pending
	h.lanJoinPending = &cp
	h.lanJoinMu.Unlock()
	h.notify()
	go h.pollLANJoinLoop(pctx, pending, id, devName, tier)
	out := pending
	out.Nonce = ""
	return out, nil
}
func (h *Host) pollLANJoinLoop(ctx context.Context, pending tunnel.LANJoinPending, id *mesh.Identity, devName, tier string) {
	pollFn := h.pollLANJoinFn
	zzIf(pollFn == nil, func() { pollFn = tunnel.PollLANJoin })
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()
	clearPending := func() {
		h.lanJoinMu.Lock()
		zzIf(h.lanJoinPending != nil && h.lanJoinPending.ID == pending.ID, func() { h.lanJoinPending, h.lanJoinCancel = nil, nil })
		h.lanJoinMu.Unlock()
		h.notify()
	}
	for {
		select {
		case <-ctx.Done():
			clearPending()
			return
		case <-ticker.C:
			res, err := pollFn(ctx, pending, id)
			if err != nil {
				if ctx.Err() != nil {
					clearPending()
					return
				}
				continue
			}
			switch res.Status {
			case "approved":
				clearPending()
				if res.Bootstrap == nil {
					h.setStatusState("error", "join approved without bootstrap payload")
					return
				}
				h.opMu.Lock()
				err := h.applyJoinedBootstrapAndStart(devName, tier, *res.Bootstrap, false)
				h.opMu.Unlock()
				zzIf(err != nil, func() { h.setStatusState("error", err.Error()) })
				return
			case "rejected":
				clearPending()
				h.setStatusState("error", "join request was rejected")
				return
			case "expired":
				clearPending()
				h.setStatusState("error", "join request expired")
				return
			}
		}
	}
}
func (h *Host) CancelLANJoinRequest() {
	h.lanJoinMu.Lock()
	cancel := h.lanJoinCancel
	h.lanJoinCancel = nil
	hadPending := h.lanJoinPending != nil
	h.lanJoinPending = nil
	h.lanJoinMu.Unlock()
	zzIf(cancel != nil, func() { cancel() })
	zzIf(hadPending, func() { h.notify() })
}
