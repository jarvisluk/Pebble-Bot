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
	done := make(chan struct{})
	modeURL, tok, err := h.startLocal(ctx, p, done)
	if err != nil {
		preempted := ctx.Err() != nil
		cancel()
		<-done
		zzIf(!preempted, func() { h.setStatusState("error", err.Error()) })
		return "", false
	}
	if ctx.Err() != nil {
		cancel()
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
	zzIf(prefsChanged, func() { h.Save() })
	return modeURL, true
}
func (h *Host) startLocal(ctx context.Context, p Prefs, done chan struct{}) (string, string, error) {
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
	base, errc := cfg.HTTP.BaseURL(), make(chan error, 1)
	go func() { errc <- h.hooks.ServeLocal(ctx, h.dir); close(done) }()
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
	handleServeExit := func(serveErr error) (string, string, error) {
		if isAddrInUseError(serveErr) {
			if pid, hostID, ok := h.probeReusableLocalService(ctx, warmClient, base, cfg.HTTP.APIToken); ok {
				log.Printf("[desktophost] local port already served by healthy Pebble instance (pid=%s hostId=%s); reusing %s", pid, hostID, base)
				warmSettingsAsync()
				return base + "/", cfg.HTTP.APIToken, nil
			}
			addr := strings.TrimPrefix(strings.TrimPrefix(base, "http://"), "https://")
			return "", "", fmt.Errorf("local port %s is already in use by another process", addr)
		}
		return "", "", fmt.Errorf("local service exited: %v", serveErr)
	}
	startedAt := time.Now()
	for deadline := startedAt.Add(15 * time.Second); time.Now().Before(deadline); {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		select {
		case err := <-errc:
			return handleServeExit(err)
		default:
		}
		if req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/meta", nil); rerr == nil {
			zzIf(cfg.HTTP.APIToken != "", func() { req.Header.Set("Authorization", "Bearer "+cfg.HTTP.APIToken) })
			if r, err := warmClient.Do(req); err == nil {
				pidHdr := strings.TrimSpace(r.Header.Get("X-Pebble-PID"))
				r.Body.Close()
				if r.StatusCode == http.StatusOK && (pidHdr == "" || pidHdr == strconv.Itoa(os.Getpid())) {
					warmSettingsAsync()
					return base + "/", cfg.HTTP.APIToken, nil
				}
			}
		}
		pollInterval := 15 * time.Millisecond
		if time.Since(startedAt) >= 2*time.Second {
			pollInterval = 50 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case err := <-errc:
			return handleServeExit(err)
		case <-time.After(pollInterval):
		}
	}
	return "", "", errors.New("local service did not respond")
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
// same-origin Pebble instance (same hostId when known, or authenticated with our API token).
func (h *Host) probeReusableLocalService(ctx context.Context, client *http.Client, base, apiToken string) (string, string, bool) {
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/meta", nil)
	if err != nil {
		return "", "", false
	}
	if tok := strings.TrimSpace(apiToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil || resp == nil {
		return "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", false
	}
	var info protocol.ServerInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&info); err != nil {
		return "", "", false
	}
	if info.ProtocolVersion <= 0 && strings.TrimSpace(info.HostID) == "" {
		return "", "", false
	}
	if info.Draining {
		return "", "", false
	}
	pid := strings.TrimSpace(resp.Header.Get("X-Pebble-PID"))
	if pid != "" && pid == strconv.Itoa(os.Getpid()) {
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
	return pid, actualHostID, true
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
