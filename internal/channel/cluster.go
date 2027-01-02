package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
	"bot-hub/internal/update"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/compat"
	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/pairing"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type clusterHostView struct {
	HostID              string                  `json:"hostId"`
	Name                string                  `json:"name"`
	OS                  string                  `json:"os,omitempty"`
	Arch                string                  `json:"arch,omitempty"`
	Version             string                  `json:"version,omitempty"`
	Commit              string                  `json:"commit,omitempty"`
	InstallKind         string                  `json:"installKind,omitempty"`
	MinPeerVersion      string                  `json:"minPeerVersion,omitempty"`
	UpdateState            string                  `json:"updateState,omitempty"`
	SelfBundleSupported    bool                    `json:"selfBundleSupported,omitempty"`
	ArtifactRelaySupported bool                    `json:"artifactRelaySupported,omitempty"`
	CompatStatus           string                  `json:"compatStatus,omitempty"`
	CompatReason        string                  `json:"compatReason,omitempty"`
	RequiredVersion     string                  `json:"requiredVersion,omitempty"`
	Priority            int                     `json:"priority"`
	Rank                int                     `json:"rank"`
	IsSelf              bool                    `json:"isSelf"`
	RoleState           cluster.RoleState       `json:"roleState"`
	Online              bool                    `json:"online"`
	LastSyncAt          string                  `json:"lastSyncAt,omitempty"`
	AllowPeerView       bool                        `json:"allowPeerView"`
	AllowPeerControl    bool                        `json:"allowPeerControl"`
	AllowPeerIntranet   bool                        `json:"allowPeerIntranet"`
	VirtualScreens      []cluster.PeerVirtualScreen `json:"virtualScreens,omitempty"`
	PriorityTier        string                  `json:"priorityTier,omitempty"`
	PriorityWeight      int                     `json:"priorityWeight,omitempty"`
	AlwaysOn            bool                    `json:"alwaysOn,omitempty"`
	OnBattery           bool                    `json:"onBattery,omitempty"`
	ActiveTaskCount     int                     `json:"activeTaskCount,omitempty"`
	Harnesses           []string                `json:"harnesses,omitempty"`
	InstalledBins       []string                `json:"installedBins,omitempty"`
	Workspaces          []cluster.PeerWorkspace `json:"workspaces,omitempty"`
	RestrictWorkspaces  bool                    `json:"restrictWorkspaces"`
	Permissions         *[]string               `json:"permissions,omitempty"`
	MaxPermissionMode   string                  `json:"maxPermissionMode,omitempty"`
	Capabilities        []string                `json:"capabilities,omitempty"`
	EmbeddingModels     []string                `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool                    `json:"embeddingWarm,omitempty"`
	ASRModels           []string                `json:"asrModels,omitempty"`
	ASRWarm             bool                    `json:"asrWarm,omitempty"`
	CPUCores            int                     `json:"cpuCores,omitempty"`
	MemoryGB            int                     `json:"memoryGb,omitempty"`
	AvailableMemoryMB   int                     `json:"availableMemoryMb,omitempty"`
	HasDiscreteGPU      bool                    `json:"hasDiscreteGpu,omitempty"`
	GPUName             string                  `json:"gpuName,omitempty"`
	GPUMemoryGB         int                     `json:"gpuMemoryGb,omitempty"`
	ComputeScore        int                     `json:"computeScore,omitempty"`
	SlotCap             int                     `json:"slotCap,omitempty"`
	Load1m              float64                 `json:"load1m,omitempty"`
	WebURL              string                  `json:"webUrl,omitempty"`
	ActiveBots          []clusterBotBadge       `json:"activeBots,omitempty"`
}
type clusterBotBadge struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	Color  string `json:"color,omitempty"`
	Task   string `json:"task,omitempty"`
}
type clusterNodeView struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	OS                  string            `json:"os,omitempty"`
	Arch                string            `json:"arch,omitempty"`
	Version             string            `json:"version,omitempty"`
	InstallKind         string            `json:"installKind,omitempty"`
	SelfUpdateSupported bool              `json:"selfUpdateSupported,omitempty"`
	UpdateState         string            `json:"updateState,omitempty"`
	CompatStatus        string            `json:"compatStatus,omitempty"`
	CompatReason        string            `json:"compatReason,omitempty"`
	RequiredVersion     string            `json:"requiredVersion,omitempty"`
	Online              bool              `json:"online"`
	PriorityTier        string            `json:"priorityTier,omitempty"`
	PriorityWeight      int               `json:"priorityWeight,omitempty"`
	ActiveTaskCount     int               `json:"activeTaskCount,omitempty"`
	OnBattery           bool              `json:"onBattery,omitempty"`
	RTTMs               int               `json:"rttMs,omitempty"`
	Permissions         []string          `json:"permissions,omitempty"`
	Workspaces          []any             `json:"workspaces,omitempty"`
	RestrictWorkspaces  bool              `json:"restrictWorkspaces"`
	MaxPermissionMode   string            `json:"maxPermissionMode,omitempty"`
	ActiveBots          []clusterBotBadge `json:"activeBots,omitempty"`
}
type clusterMobileView struct {
	DeviceID      string `json:"deviceId"`
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	ConnectedHost string `json:"connectedHost,omitempty"`
	LastSeenAt    string `json:"lastSeenAt,omitempty"`
}

const (
	fleetHeartbeatInterval = 10 * time.Second
	fleetPeerProbeTimeout  = 8 * time.Second
	fleetYieldDuration     = 30 * time.Second
	fleetFailoverGrace     = 25 * time.Second
)

func (s *HTTPServer) fleetRuntime() *cluster.FleetRuntime {
	s.fleetOnce.Do(func() {
		hasPeers := len(s.configuredPeerHosts()) > 0
		s.fleetRt = cluster.NewFleetRuntime(s.selfHostID(), hasPeers)
	})
	return s.fleetRt
}
func (s *HTTPServer) ensureFleetWakeCh() chan struct{} {
	s.fleetWakeMu.Lock()
	defer s.fleetWakeMu.Unlock()
	if s.fleetWakeCh == nil {
		s.fleetWakeCh = make(chan struct{}, 1)
	}
	return s.fleetWakeCh
}
func (s *HTTPServer) wakeFleetHeartbeat() {
	if s == nil {
		return
	}
	s.fleetWakeMu.Lock()
	s.fleetLastWake = time.Now()
	if s.fleetWakeCh == nil {
		s.fleetWakeCh = make(chan struct{}, 1)
	}
	ch := s.fleetWakeCh
	s.fleetWakeMu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (s *HTTPServer) findConfiguredPeerByMeshID(pid mesh.PeerID) (config.SyncPeerConfig, bool) {
	if s == nil || pid.IsZero() {
		return config.SyncPeerConfig{}, false
	}
	selfHostID := s.selfHostID()
	for _, p := range s.configuredPeerHosts() {
		if p.ID == "" || p.ID == selfHostID {
			continue
		}
		cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(p.URL))
		cleanURL = strings.TrimRight(strings.TrimSpace(cleanURL), "/")
		if tunnel.IsMeshURL(cleanURL) {
			if parsed, err := tunnel.ParseMeshLinkFull(cleanURL); err == nil && parsed.Peer != nil && *parsed.Peer == pid {
				return p, true
			}
		}
		if key := strings.ToLower(strings.TrimSpace(p.ID)); key != "" {
			s.peerMeshMu.Lock()
			ep, ok := s.peerMeshEndpoints[key]
			s.peerMeshMu.Unlock()
			if ok && ep.PeerID == pid {
				return p, true
			}
			if s.hub != nil {
				if resolved, ok := s.hub.ResolveDeviceMeshPeer(key); ok && resolved == pid {
					return p, true
				}
			}
		}
	}
	return config.SyncPeerConfig{}, false
}
const defaultPeerOfflineConfirmGrace = 10 * time.Second

// SetPeerOfflineConfirmGrace overrides how long HTTPServer waits after a Mesh
// PeerEventDisconnected before confirming the peer offline and triggering Hub
// failover (intended for tests).
func (s *HTTPServer) SetPeerOfflineConfirmGrace(d time.Duration) {
	if s == nil {
		return
	}
	s.peerOfflineConfirmMu.Lock()
	s.peerOfflineConfirmGraceOverride = d
	s.peerOfflineConfirmMu.Unlock()
}

func (s *HTTPServer) effectivePeerOfflineConfirmGrace() time.Duration {
	if s == nil {
		return defaultPeerOfflineConfirmGrace
	}
	s.peerOfflineConfirmMu.Lock()
	d := s.peerOfflineConfirmGraceOverride
	s.peerOfflineConfirmMu.Unlock()
	if d <= 0 {
		return defaultPeerOfflineConfirmGrace
	}
	return d
}

func (s *HTTPServer) cancelPeerOfflineConfirmTimer(pid mesh.PeerID) {
	if s == nil || pid.IsZero() {
		return
	}
	s.peerOfflineConfirmMu.Lock()
	if t, ok := s.peerOfflineTimers[pid]; ok {
		if t != nil {
			t.Stop()
		}
		delete(s.peerOfflineTimers, pid)
	}
	s.peerOfflineConfirmMu.Unlock()
}

func (s *HTTPServer) schedulePeerOfflineConfirm(pid mesh.PeerID) {
	if s == nil || s.hub == nil || pid.IsZero() {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	hostID := pid.String()
	if peerCfg, ok := s.findConfiguredPeerByMeshID(pid); ok && strings.TrimSpace(peerCfg.ID) != "" {
		hostID = strings.TrimSpace(peerCfg.ID)
	}
	grace := s.effectivePeerOfflineConfirmGrace()
	s.peerOfflineConfirmMu.Lock()
	if s.peerOfflineTimers == nil {
		s.peerOfflineTimers = make(map[mesh.PeerID]*time.Timer)
	}
	if old := s.peerOfflineTimers[pid]; old != nil {
		old.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(grace, func() {
		s.peerOfflineConfirmMu.Lock()
		if cur, ok := s.peerOfflineTimers[pid]; !ok || cur != timer {
			s.peerOfflineConfirmMu.Unlock()
			return
		}
		delete(s.peerOfflineTimers, pid)
		s.peerOfflineConfirmMu.Unlock()
		if ctx.Err() != nil || s.hub == nil {
			return
		}
		if mn := s.hub.MeshNode(); mn != nil && s.isMeshPeerConnected(mn, pid) {
			return
		}
		s.hub.HandlePeerHostOffline(hostID)
	})
	s.peerOfflineTimers[pid] = timer
	s.peerOfflineConfirmMu.Unlock()
}

func (s *HTTPServer) attachMeshPeerLifecycleHooks(mn *mesh.Node) {
	if s == nil || mn == nil {
		return
	}
	evCh, unsub := mn.SubscribePeerEvents(64)
	ctx := s.serverBaseContext()
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer unsub()
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-evCh:
				if ev.Peer.IsZero() {
					continue
				}
				switch ev.Kind {
				case mesh.PeerEventConnected, mesh.PeerEventPathChanged:
					s.cancelPeerOfflineConfirmTimer(ev.Peer)
					s.onMeshPeerConnected(ev.Peer, ev.RemoteAddr)
				case mesh.PeerEventDisconnected:
					s.peerPool().evictMeshPeer(ev.Peer)
					s.onLiveSyncMeshPeerDisconnected(ev.Peer)
					s.schedulePeerOfflineConfirm(ev.Peer)
					s.wakeFleetHeartbeat()
				}
			}
		}
	}()
}
func (s *HTTPServer) onMeshPeerConnected(pid mesh.PeerID, remote net.Addr) {
	if s == nil || s.hub == nil || pid.IsZero() {
		return
	}
	s.hub.NotePeerHostOnline(pid.String())
	s.hub.ResetProjectHandoffPeer(pid.String())
	peerCfg, ok := s.findConfiguredPeerByMeshID(pid)
	if !ok {
		s.onLiveSyncMeshPeerConnected(pid, peerCfg, false)
		return
	}
	s.hub.NotePeerHostOnline(peerCfg.ID)
	s.hub.ResetProjectHandoffPeer(peerCfg.ID)
	endpointChanged := false
	if ua, isUDP := remote.(*net.UDPAddr); isUDP && ua != nil && ua.IP != nil && ua.Port > 0 && !ua.IP.IsUnspecified() {
		if !ua.IP.IsLoopback() {
			endpointChanged = s.hub.RefreshPeerMeshEndpoint(peerCfg.ID, pid, ua.String())
		}
	}
	s.fleetObsMu.Lock()
	obs := s.fleetPeerObs[peerCfg.ID]
	s.fleetObsMu.Unlock()
	if !obs.Online || endpointChanged {
		s.peerPool().evictMeshPeer(pid)
		s.wakeFleetHeartbeat()
		s.triggerPeerReconnectSync(peerCfg)
	}
	s.onLiveSyncMeshPeerConnected(pid, peerCfg, true)
}
func addrSetsEqualIgnoreOrder(a, b []string) bool {
	setA := make(map[string]struct{}, len(a))
	for _, raw := range a {
		if s := strings.ToLower(strings.TrimSpace(raw)); s != "" {
			setA[s] = struct{}{}
		}
	}
	setB := make(map[string]struct{}, len(b))
	for _, raw := range b {
		if s := strings.ToLower(strings.TrimSpace(raw)); s != "" {
			setB[s] = struct{}{}
		}
	}
	if len(setA) != len(setB) {
		return false
	}
	for k := range setA {
		if _, ok := setB[k]; !ok {
			return false
		}
	}
	return true
}
func lanAddrsOnly(addrs []string) []string {
	out := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		host := s
		if h, _, err := net.SplitHostPort(s); err == nil {
			host = h
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && mesh.IsLANIP(ip) {
			out = append(out, s)
		}
	}
	return out
}
func remoteAddrIPInList(remote net.Addr, addrs []string) bool {
	if remote == nil || len(addrs) == 0 {
		return false
	}
	var curIP net.IP
	switch a := remote.(type) {
	case *net.UDPAddr:
		curIP = a.IP
	case *net.TCPAddr:
		curIP = a.IP
	default:
		host := strings.TrimSpace(remote.String())
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		curIP = net.ParseIP(strings.Trim(host, "[]"))
	}
	if curIP == nil {
		return false
	}
	for _, raw := range addrs {
		host := strings.TrimSpace(raw)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.Equal(curIP) {
			return true
		}
	}
	return false
}
func buildLANPeerWebURL(addrs []string, httpPort int) string {
	if httpPort <= 0 || httpPort > 65535 {
		return ""
	}
	var fallbackIPv6 string
	for _, raw := range addrs {
		host := strings.TrimSpace(raw)
		if host == "" {
			continue
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = strings.TrimSpace(h)
		}
		host = strings.Trim(host, "[]")
		ip := net.ParseIP(host)
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			return fmt.Sprintf("http://%s", net.JoinHostPort(v4.String(), fmt.Sprintf("%d", httpPort)))
		}
		if fallbackIPv6 == "" {
			fallbackIPv6 = fmt.Sprintf("http://%s", net.JoinHostPort(ip.String(), fmt.Sprintf("%d", httpPort)))
		}
	}
	return fallbackIPv6
}

func (s *HTTPServer) resolvePeerWebURL(hostID, rawURL string) string {
	cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(rawURL))
	cleanURL = strings.TrimSpace(cleanURL)
	if cleanURL != "" && !tunnel.IsMeshURL(cleanURL) {
		if u, err := url.Parse(cleanURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.TrimSpace(u.Host) != "" {
			return u.Scheme + "://" + u.Host
		}
	}
	if s == nil {
		return ""
	}
	s.fleetObsMu.Lock()
	defer s.fleetObsMu.Unlock()
	if s.peerLANWebURLs != nil {
		if u := strings.TrimSpace(s.peerLANWebURLs[hostID]); u != "" {
			return u
		}
	}
	return ""
}

func (s *HTTPServer) onLANDiscoveredPeer(discovered mesh.LANDiscoveredPeer) {
	if s == nil || s.hub == nil || len(discovered.Addrs) == 0 {
		return
	}
	mn := s.hub.MeshNode()
	if mn == nil {
		return
	}
	pid, err := mesh.ParsePeerID(strings.TrimSpace(discovered.PeerID))
	if err != nil || pid.IsZero() || pid == mn.PeerID() {
		return
	}
	peerCfg, ok := s.findConfiguredPeerByMeshID(pid)
	if !ok {
		return
	}
	prevAddrs := mn.PeerAddrs(pid)
	addrChanged := len(prevAddrs) == 0 || !addrSetsEqualIgnoreOrder(lanAddrsOnly(prevAddrs), discovered.Addrs)
	curRemote := mn.PeerRemoteAddr(pid)
	curClass := tunnel.ClassifyMeshPeer(mn, pid, curRemote)
	aliveDirectLAN := curRemote != nil && !tunnel.IsMeshUnderlayAddr(curRemote) && (curClass == tunnel.ClassLAN || curClass == tunnel.ClassLoopback)
	aliveDirectLANStillValid := aliveDirectLAN && remoteAddrIPInList(curRemote, discovered.Addrs)
	if aliveDirectLANStillValid {
		mn.AddPeerHint(pid, discovered.Addrs...)
	} else {
		mn.AddPeer(pid, discovered.Addrs...)
		s.clearPeerMeshUpgradeCooldown(pid)
	}
	s.fleetObsMu.Lock()
	obs := s.fleetPeerObs[peerCfg.ID]
	if discovered.HTTPPort > 0 {
		if webURL := buildLANPeerWebURL(discovered.Addrs, discovered.HTTPPort); webURL != "" {
			if s.peerLANWebURLs == nil {
				s.peerLANWebURLs = make(map[string]string)
			}
			s.peerLANWebURLs[peerCfg.ID] = webURL
		}
	}
	s.fleetObsMu.Unlock()
	needsDirectWarmOrUpgrade := !aliveDirectLAN && len(discovered.Addrs) > 0
	if !obs.Online || (addrChanged && !aliveDirectLANStillValid) {
		s.peerPool().evictMeshPeer(pid)
		s.wakeFleetHeartbeat()
	}
	if needsDirectWarmOrUpgrade {
		go func(nodeRef *mesh.Node, targetPeer mesh.PeerID) {
			uctx, ucancel := context.WithTimeout(s.serverBaseContext(), 2*time.Second)
			defer ucancel()
			nodeRef.UpgradePeerToDirectLAN(uctx, targetPeer)
		}(mn, pid)
	}
}
func (s *HTTPServer) runFleetHeartbeatLoop(ctx context.Context) {
	if ctx == nil {
		return
	}
	if len(s.configuredPeerHosts()) > 0 {
		s.evaluateFleetOwnership(ctx)
	}
	wakeCh := s.ensureFleetWakeCh()
	ticker := time.NewTicker(fleetHeartbeatInterval)
	defer ticker.Stop()
	var lastEval time.Time
	const wakeLeadingWindow = 8 * time.Millisecond
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.evaluateFleetOwnership(ctx)
			lastEval = time.Now()
		case <-wakeCh:
			if !lastEval.IsZero() {
				if rem := wakeLeadingWindow - time.Since(lastEval); rem > 0 {
					t := time.NewTimer(rem)
					select {
					case <-ctx.Done():
						t.Stop()
						return
					case <-t.C:
					}
				}
			}
			s.evaluateFleetOwnership(ctx)
			lastEval = time.Now()
			ticker.Reset(fleetHeartbeatInterval)
		}
	}
}

type peerProbeResult struct {
	online           bool
	roleState        cluster.RoleState
	activeHostID     string
	activeHostOnline bool
	version,
	commit,
	os,
	arch,
	installKind,
	minPeerVersion,
	updateState string
	selfBundleSupported    bool
	artifactRelaySupported bool
	meshPeerID          string
	meshListenAddrs     []string
	meshRelayAddr,
	meshLink string
	allowPeerView,
	allowPeerControl,
	allowPeerIntranet *bool
	priorityTier    string
	priorityWeight  int
	onBattery       bool
	activeTaskCount int
	harnesses       []string
	installedBins   []string
	workspaces         []cluster.PeerWorkspace
	restrictWorkspaces bool
	permissions        []string
	embeddingModels    []string
	embeddingWarm      bool
	asrModels          []string
	asrWarm            bool
	cpuCores           int
	memoryGB           int
	availableMemoryMB  int
	hasDiscreteGPU     bool
	gpuName            string
	gpuMemoryGB        int
	computeScore       int
	slotCap            int
	load1m             float64
	permsKnown         bool
	maxPermissionMode  string
	capabilities       []string
	virtualScreens     []cluster.PeerVirtualScreen
}

func (s *HTTPServer) probePeerClusterStatus(ctx context.Context, p config.SyncPeerConfig) peerProbeResult {
	pctx, cancel := context.WithTimeout(ctx, fleetPeerProbeTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, p, fleetPeerProbeTimeout)
	if err != nil {
		return peerProbeResult{}
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, base+"/api/cluster/status", nil)
	if err != nil {
		return peerProbeResult{}
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return peerProbeResult{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return peerProbeResult{}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return peerProbeResult{}
	}
	var payload struct {
		SelfHostID     string            `json:"selfHostId"`
		ActiveHostID   string            `json:"activeHostId"`
		RoleState      cluster.RoleState `json:"roleState"`
		Version        string            `json:"version"`
		MinPeerVersion string            `json:"minPeerVersion"`
		Hosts          []struct {
			HostID              string                  `json:"hostId"`
			OS                  string                  `json:"os"`
			Arch                string                  `json:"arch"`
			Version             string                  `json:"version"`
			Commit              string                  `json:"commit"`
			InstallKind         string                  `json:"installKind"`
			MinPeerVersion      string                  `json:"minPeerVersion"`
			UpdateState            string                  `json:"updateState"`
			SelfBundleSupported    bool                    `json:"selfBundleSupported"`
			ArtifactRelaySupported bool                    `json:"artifactRelaySupported"`
			IsSelf              bool                    `json:"isSelf"`
			Online              bool                    `json:"online"`
			AllowPeerView       *bool                       `json:"allowPeerView"`
			AllowPeerControl    *bool                       `json:"allowPeerControl"`
			AllowPeerIntranet   *bool                       `json:"allowPeerIntranet"`
			VirtualScreens      []cluster.PeerVirtualScreen `json:"virtualScreens"`
			PriorityTier        string                  `json:"priorityTier"`
			PriorityWeight      int                     `json:"priorityWeight"`
			OnBattery           bool                    `json:"onBattery"`
			ActiveTaskCount     int                     `json:"activeTaskCount"`
			Harnesses           []string                `json:"harnesses"`
			InstalledBins       []string                `json:"installedBins"`
			Workspaces          []cluster.PeerWorkspace `json:"workspaces"`
			RestrictWorkspaces  bool                    `json:"restrictWorkspaces"`
			Permissions         *[]string               `json:"permissions"`
			MaxPermissionMode   string                  `json:"maxPermissionMode"`
			Capabilities        []string                `json:"capabilities"`
			EmbeddingModels     []string                `json:"embeddingModels"`
			EmbeddingWarm       bool                    `json:"embeddingWarm"`
			ASRModels           []string                `json:"asrModels"`
			ASRWarm             bool                    `json:"asrWarm"`
			CPUCores            int                     `json:"cpuCores"`
			MemoryGB            int                     `json:"memoryGb"`
			AvailableMemoryMB   int                     `json:"availableMemoryMb"`
			HasDiscreteGPU      bool                    `json:"hasDiscreteGpu"`
			GPUName             string                  `json:"gpuName"`
			GPUMemoryGB         int                     `json:"gpuMemoryGb"`
			ComputeScore        int                     `json:"computeScore"`
			SlotCap             int                     `json:"slotCap"`
			Load1m              float64                 `json:"load1m"`
		} `json:"hosts"`
		Peers []struct {
			ID                string   `json:"id"`
			IsSelf            bool     `json:"isSelf"`
			AllowPeerView     *bool    `json:"allowPeerView"`
			AllowPeerControl  *bool    `json:"allowPeerControl"`
			AllowPeerIntranet *bool    `json:"allowPeerIntranet"`
			PriorityTier      string   `json:"priorityTier"`
			PriorityWeight    int      `json:"priorityWeight"`
			OnBattery         bool     `json:"onBattery"`
			ActiveTaskCount   int      `json:"activeTaskCount"`
			Harnesses          []string `json:"harnesses"`
			InstalledBins      []string `json:"installedBins"`
			RestrictWorkspaces bool     `json:"restrictWorkspaces"`
			MaxPermissionMode  string   `json:"maxPermissionMode"`
			Capabilities       []string `json:"capabilities"`
		} `json:"peers"`
		Mesh struct {
			Enabled     bool     `json:"enabled"`
			PeerID      string   `json:"peerId"`
			Link        string   `json:"link"`
			ListenAddrs []string `json:"listenAddrs"`
			RelayAddr   string   `json:"relayAddr"`
		} `json:"mesh"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return peerProbeResult{online: true}
	}
	activeID := strings.TrimSpace(payload.ActiveHostID)
	role := cluster.RoleState(strings.TrimSpace(string(payload.RoleState)))
	res := peerProbeResult{online: true, roleState: role, activeHostID: activeID, version: strings.TrimSpace(payload.Version), minPeerVersion: strings.TrimSpace(payload.MinPeerVersion)}
	if res.version == "" {
		res.version = strings.TrimSpace(resp.Header.Get(protocol.HeaderVersion))
	}
	for _, h := range payload.Hosts {
		hid := strings.TrimSpace(h.HostID)
		if activeID != "" && hid == activeID && h.Online {
			res.activeHostOnline = true
		}
		if h.IsSelf || (payload.SelfHostID != "" && hid == strings.TrimSpace(payload.SelfHostID)) || hid == p.ID {
			if h.Version != "" {
				res.version = strings.TrimSpace(h.Version)
			}
			if h.Commit != "" {
				res.commit = strings.TrimSpace(h.Commit)
			}
			if h.OS != "" {
				res.os = strings.TrimSpace(h.OS)
			}
			if h.Arch != "" {
				res.arch = strings.TrimSpace(h.Arch)
			}
			if h.InstallKind != "" {
				res.installKind = strings.TrimSpace(h.InstallKind)
			}
			if h.MinPeerVersion != "" {
				res.minPeerVersion = strings.TrimSpace(h.MinPeerVersion)
			}
			if h.UpdateState != "" {
				res.updateState = strings.TrimSpace(h.UpdateState)
			}
			if h.SelfBundleSupported {
				res.selfBundleSupported = true
			}
			if h.ArtifactRelaySupported {
				res.artifactRelaySupported = true
			}
			if h.AllowPeerView != nil {
				v := *h.AllowPeerView
				res.allowPeerView = &v
			}
			if h.AllowPeerControl != nil {
				c := *h.AllowPeerControl
				res.allowPeerControl = &c
			}
			if h.AllowPeerIntranet != nil {
				in := *h.AllowPeerIntranet
				res.allowPeerIntranet = &in
			}
			if len(h.VirtualScreens) > 0 {
				res.virtualScreens = filterActivePeerVirtualScreens(h.VirtualScreens)
			}
			if h.PriorityTier != "" {
				res.priorityTier = strings.TrimSpace(h.PriorityTier)
			}
			if h.PriorityWeight > 0 {
				res.priorityWeight = h.PriorityWeight
			}
			res.onBattery = h.OnBattery
			if res.activeTaskCount = h.ActiveTaskCount; len(h.Harnesses) > 0 {
				res.harnesses = append([]string(nil), h.Harnesses...)
			}
			if len(h.InstalledBins) > 0 {
				res.installedBins = append([]string(nil), h.InstalledBins...)
			}
			if len(h.Workspaces) > 0 {
				res.workspaces = append([]cluster.PeerWorkspace(nil), h.Workspaces...)
			}
			res.restrictWorkspaces = h.RestrictWorkspaces
			if h.Permissions != nil {
				res.permsKnown = true
				res.permissions = append([]string{}, (*h.Permissions)...)
			}
			if strings.TrimSpace(h.MaxPermissionMode) != "" {
				res.maxPermissionMode = strings.TrimSpace(h.MaxPermissionMode)
			}
			if len(h.Capabilities) > 0 {
				res.capabilities = protocol.NormalizeCapabilities(h.Capabilities)
			}
			if len(h.EmbeddingModels) > 0 {
				res.embeddingModels = append([]string(nil), h.EmbeddingModels...)
			}
			res.embeddingWarm = h.EmbeddingWarm
			if len(h.ASRModels) > 0 {
				res.asrModels = append([]string(nil), h.ASRModels...)
			}
			res.asrWarm = h.ASRWarm
			res.cpuCores = h.CPUCores
			res.memoryGB = h.MemoryGB
			res.availableMemoryMB = h.AvailableMemoryMB
			res.hasDiscreteGPU = h.HasDiscreteGPU
			res.gpuName = strings.TrimSpace(h.GPUName)
			res.gpuMemoryGB = h.GPUMemoryGB
			res.computeScore = h.ComputeScore
			res.slotCap = h.SlotCap
			res.load1m = h.Load1m
		}
	}
	for _, peer := range payload.Peers {
		if pid := strings.TrimSpace(peer.ID); !(peer.IsSelf || (payload.SelfHostID != "" && pid == strings.TrimSpace(payload.SelfHostID)) || pid == p.ID) {
			continue
		}
		if res.allowPeerView == nil && peer.AllowPeerView != nil {
			v := *peer.AllowPeerView
			res.allowPeerView = &v
		}
		if res.allowPeerControl == nil && peer.AllowPeerControl != nil {
			c := *peer.AllowPeerControl
			res.allowPeerControl = &c
		}
		if res.allowPeerIntranet == nil && peer.AllowPeerIntranet != nil {
			in := *peer.AllowPeerIntranet
			res.allowPeerIntranet = &in
		}
		if res.priorityTier == "" && peer.PriorityTier != "" {
			res.priorityTier = strings.TrimSpace(peer.PriorityTier)
		}
		if res.priorityWeight == 0 && peer.PriorityWeight > 0 {
			res.priorityWeight = peer.PriorityWeight
		}
		if len(res.harnesses) == 0 && len(peer.Harnesses) > 0 {
			res.harnesses = append([]string(nil), peer.Harnesses...)
		}
		if len(res.installedBins) == 0 && len(peer.InstalledBins) > 0 {
			res.installedBins = append([]string(nil), peer.InstalledBins...)
		}
		if !res.onBattery {
			res.onBattery = peer.OnBattery
		}
		if res.activeTaskCount == 0 {
			res.activeTaskCount = peer.ActiveTaskCount
		}
		if peer.RestrictWorkspaces {
			res.restrictWorkspaces = true
		}
		if res.maxPermissionMode == "" && strings.TrimSpace(peer.MaxPermissionMode) != "" {
			res.maxPermissionMode = strings.TrimSpace(peer.MaxPermissionMode)
		}
		if len(res.capabilities) == 0 && len(peer.Capabilities) > 0 {
			res.capabilities = protocol.NormalizeCapabilities(peer.Capabilities)
		}
	}
	if !res.activeHostOnline && activeID != "" && activeID == p.ID && role == cluster.RoleActive {
		res.activeHostOnline = true
	}
	if payload.Mesh.Enabled && strings.TrimSpace(payload.Mesh.PeerID) != "" {
		res.meshPeerID = strings.TrimSpace(payload.Mesh.PeerID)
		res.meshListenAddrs = append([]string(nil), payload.Mesh.ListenAddrs...)
		res.meshRelayAddr = strings.TrimSpace(payload.Mesh.RelayAddr)
		res.meshLink = strings.TrimSpace(payload.Mesh.Link)
		s.recordDiscoveredPeerMesh(p, res.meshPeerID, res.meshListenAddrs, res.meshLink)
	}
	return res
}
func (s *HTTPServer) evaluateFleetOwnership(ctx context.Context) {
	selfHostID := s.selfHostID()
	rt := s.fleetRuntime()
	peers := s.configuredPeerHosts()
	filtered := make([]config.SyncPeerConfig, 0, len(peers))
	for _, p := range peers {
		if p.ID == "" || p.ID == selfHostID {
			continue
		}
		filtered = append(filtered, p)
	}
	if len(filtered) == 0 {
		s.fleetObsMu.Lock()
		s.fleetPeerObs = nil
		s.fleetObsMu.Unlock()
		rt.SetState(cluster.RoleStandalone, selfHostID)
		return
	}
	selfPriority := 10
	if s.hub != nil {
		selfPriority, _, _, _ = s.hub.ClusterSyncSnapshot()
	}
	selfVersion := s.updateManager().CurrentVersion()
	now := time.Now()
	s.fleetObsMu.Lock()
	prevObs := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		prevObs[k] = v
	}
	s.fleetObsMu.Unlock()
	probeResults := make([]peerProbeResult, len(filtered))
	var probeWG sync.WaitGroup
	for i, p := range filtered {
		if ctx.Err() != nil {
			break
		}
		probeWG.Add(1)
		go func(idx int, peer config.SyncPeerConfig) {
			defer probeWG.Done()
			probeResults[idx] = s.probePeerClusterStatus(ctx, peer)
		}(i, p)
	}
	probeWG.Wait()
	if ctx.Err() != nil {
		return
	}
	nextObs := make(map[string]cluster.PeerObservation, len(filtered))
	obsSlice := make([]cluster.PeerObservation, 0, len(filtered))
	var recoveredPeers []config.SyncPeerConfig
	for i, p := range filtered {
		pr := probeResults[i]
		obs := cluster.PeerObservation{HostID: p.ID, Priority: p.Priority, Online: pr.online, RoleState: pr.roleState, ActiveHostID: pr.activeHostID, ActiveHostOnline: pr.activeHostOnline, Version: pr.version, Commit: pr.commit, OS: pr.os, Arch: pr.arch, InstallKind: pr.installKind, MinPeerVersion: pr.minPeerVersion, UpdateState: pr.updateState, SelfBundleSupported: pr.selfBundleSupported, ArtifactRelaySupported: pr.artifactRelaySupported, AllowPeerView: pr.allowPeerView, AllowPeerControl: pr.allowPeerControl, AllowPeerIntranet: pr.allowPeerIntranet, VirtualScreens: append([]cluster.PeerVirtualScreen(nil), pr.virtualScreens...), PriorityTier: pr.priorityTier, PriorityWeight: pr.priorityWeight, AlwaysOn: p.AlwaysOn, OnBattery: pr.onBattery, ActiveTaskCount: pr.activeTaskCount, Harnesses: append([]string(nil), pr.harnesses...), InstalledBins: append([]string(nil), pr.installedBins...), Workspaces: append([]cluster.PeerWorkspace(nil), pr.workspaces...), RestrictWorkspaces: pr.restrictWorkspaces, Permissions: pr.permissions, PermsKnown: pr.permsKnown, MaxPermissionMode: pr.maxPermissionMode, Capabilities: append([]string(nil), pr.capabilities...), EmbeddingModels: append([]string(nil), pr.embeddingModels...), EmbeddingWarm: pr.embeddingWarm, ASRModels: append([]string(nil), pr.asrModels...), ASRWarm: pr.asrWarm, CPUCores: pr.cpuCores, MemoryGB: pr.memoryGB, AvailableMemoryMB: pr.availableMemoryMB, HasDiscreteGPU: pr.hasDiscreteGPU, GPUName: pr.gpuName, GPUMemoryGB: pr.gpuMemoryGB, ComputeScore: pr.computeScore, SlotCap: pr.slotCap, Load1m: pr.load1m}
		if obs.PriorityTier == "" && strings.TrimSpace(p.PriorityTier) != "" {
			obs.PriorityTier = strings.TrimSpace(p.PriorityTier)
		}
		if pr.online {
			obs.LastSeenAt = now
			compat := protocol.EvaluatePeerCompat(pr.version, pr.minPeerVersion, selfVersion, protocol.MinPeerVersion)
			obs.CompatStatus = compat.Status
			obs.CompatReason = compat.Reason
			obs.RequiredVersion = compat.RequiredVersion
			obs.Incompatible = compat.Status == protocol.CompatIncompatible
		} else if prev, ok := prevObs[p.ID]; ok {
			obs.LastSeenAt = prev.LastSeenAt
			obs.Version = prev.Version
			obs.Commit = prev.Commit
			obs.OS = prev.OS
			obs.Arch = prev.Arch
			obs.InstallKind = prev.InstallKind
			obs.MinPeerVersion = prev.MinPeerVersion
			obs.CompatStatus = prev.CompatStatus
			obs.CompatReason = prev.CompatReason
			obs.RequiredVersion = prev.RequiredVersion
			obs.Incompatible = prev.Incompatible
			obs.AllowPeerView = prev.AllowPeerView
			obs.AllowPeerControl = prev.AllowPeerControl
			obs.AllowPeerIntranet = prev.AllowPeerIntranet
			obs.PriorityTier = prev.PriorityTier
			obs.PriorityWeight = prev.PriorityWeight
			if obs.AlwaysOn == nil {
				obs.AlwaysOn = prev.AlwaysOn
			}
			obs.Harnesses = append([]string(nil), prev.Harnesses...)
			obs.InstalledBins = append([]string(nil), prev.InstalledBins...)
			obs.Workspaces = append([]cluster.PeerWorkspace(nil), prev.Workspaces...)
			obs.RestrictWorkspaces = prev.RestrictWorkspaces
			obs.PermsKnown = prev.PermsKnown
			if prev.PermsKnown {
				obs.Permissions = append([]string{}, prev.Permissions...)
			}
			obs.MaxPermissionMode = prev.MaxPermissionMode
			obs.Capabilities = append([]string(nil), prev.Capabilities...)
		}
		nextObs[p.ID] = obs
		if prev, hadPrev := prevObs[p.ID]; hadPrev && !prev.Online && obs.Online && !obs.Incompatible {
			recoveredPeers = append(recoveredPeers, p)
		}
		if obsSlice = append(obsSlice, obs); s.hub != nil {
			peerName := strings.TrimSpace(p.Label)
			if peerName == "" {
				peerName = p.ID
			}
			s.hub.ObservePrimaryHostPeer(p.ID, peerName, obs.PriorityTier, obs.AlwaysOn, obs.Online)
			s.hub.SetPeerProjectWorkspaces(p.ID, peerName, obs.Online, obs.Workspaces)
			cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(p.URL))
			if tunnel.IsMeshURL(cleanURL) {
				if parsed, perr := tunnel.ParseMeshLinkFull(strings.TrimSpace(cleanURL)); perr == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
					s.hub.RegisterDeviceMeshPeer(p.ID, *parsed.Peer)
					if parsed.Addr != "" {
						if mn := s.hub.MeshNode(); mn != nil && *parsed.Peer != mn.PeerID() {
							mn.AddPeerHint(*parsed.Peer, parsed.Addr)
						}
					}
				}
			}
			tier := protocol.EffectivePriorityTier(obs.PriorityTier)
			weight := protocol.EffectivePriorityWeight(tier, obs.PriorityWeight)
			isClientOnly := tier == protocol.PeerPriorityClientOnly
			harnesses := make([]execplane.HarnessCap, 0, len(obs.Harnesses))
			for _, hk := range obs.Harnesses {
				if hk = strings.TrimSpace(hk); hk != "" {
					harnesses = append(harnesses, execplane.HarnessCap{Kind: hk, Installed: true, AuthStatus: "ready"})
				}
			}
			workspaces := make([]execplane.WorkspaceCap, 0, len(obs.Workspaces))
			for _, ws := range obs.Workspaces {
				syncEnabled := strings.TrimSpace(ws.ProjectID) != "" && (ws.SyncEnabled == nil || *ws.SyncEnabled)
				isGit := ws.IsGit || strings.TrimSpace(ws.DefaultBranch) != "" || strings.TrimSpace(ws.CurrentBranch) != "" || strings.TrimSpace(ws.ProjectID) != ""
				workspaces = append(workspaces, execplane.WorkspaceCap{ID: ws.ID, Name: ws.Name, Path: ws.Path, ProjectID: ws.ProjectID, IsGit: isGit, SyncEnabled: syncEnabled})
			}
			allowAgent := !obs.PermsKnown || slices.Contains(obs.Permissions, node.PermAgent)
			allowExec := !obs.PermsKnown || slices.Contains(obs.Permissions, node.PermExec)
			allowDesktop := !obs.PermsKnown || slices.Contains(obs.Permissions, node.PermDesktop)
			hasDesktop := !isClientOnly && allowDesktop && (obs.AllowPeerControl == nil || *obs.AllowPeerControl)
			var allowPeerViewPtr, allowPeerControlPtr *bool
			if obs.AllowPeerView != nil {
				v := *obs.AllowPeerView
				allowPeerViewPtr = &v
			}
			if obs.AllowPeerControl != nil {
				c := *obs.AllowPeerControl
				allowPeerControlPtr = &c
			}
			s.hub.SetDeviceMeshCapability(p.ID, execplane.PeerCapability{
				PeerID:           p.ID,
				Name:             peerName,
				Version:          obs.Version,
				ProtocolVersion:  obs.ProtocolVersion,
				IsLocal:          false,
				Online:           obs.Online,
				PriorityTier:     tier,
				PriorityWeight:   weight,
				OnBattery:        obs.OnBattery,
				ActiveTasks:      obs.ActiveTaskCount,
				Harnesses:        harnesses,
				InstalledBins:      append([]string(nil), obs.InstalledBins...),
				Workspaces:         workspaces,
				RestrictWorkspaces: obs.RestrictWorkspaces,
				HasDesktop:         hasDesktop,
				AllowPeerView:    allowPeerViewPtr,
				AllowPeerControl: allowPeerControlPtr,
				HasShell:          !isClientOnly && allowExec,
				HasAgent:          !isClientOnly && allowAgent,
				HasEmbedding:      !isClientOnly && len(obs.EmbeddingModels) > 0,
				EmbeddingModels:   append([]string(nil), obs.EmbeddingModels...),
				EmbeddingWarm:     obs.EmbeddingWarm,
				HasASR:            !isClientOnly && len(obs.ASRModels) > 0,
				ASRModels:         append([]string(nil), obs.ASRModels...),
				ASRWarm:           obs.ASRWarm,
				CPUCores:          obs.CPUCores,
				MemoryGB:          obs.MemoryGB,
				AvailableMemoryMB: obs.AvailableMemoryMB,
				HasDiscreteGPU:    obs.HasDiscreteGPU,
				GPUName:           obs.GPUName,
				GPUMemoryGB:       obs.GPUMemoryGB,
				ComputeScore:      obs.ComputeScore,
				OS:                obs.OS,
				Arch:              obs.Arch,
				SlotCap:           obs.SlotCap,
				Load1m:            obs.Load1m,
				Permissions:       obs.Permissions,
				PermsKnown:       obs.PermsKnown,
				MaxPermissionMode: obs.MaxPermissionMode,
				Capabilities:      append([]string(nil), obs.Capabilities...),
			})
		}
	}
	s.fleetObsMu.Lock()
	s.fleetPeerObs = nextObs
	s.fleetObsMu.Unlock()
	rt.StatusCache().BumpVersion()
	rt.Evaluate(selfHostID, selfPriority, obsSlice, now, fleetFailoverGrace)
	for _, rp := range recoveredPeers {
		s.triggerPeerReconnectSync(rp)
	}
	s.maybeAutoFollowPeerUpdate(ctx, filtered, nextObs)
}
const defaultPeerAutoFollowCooldown = 5 * time.Minute

func (s *HTTPServer) maybeAutoFollowPeerUpdate(
	ctx context.Context,
	peers []config.SyncPeerConfig,
	obsByID map[string]cluster.PeerObservation,
) {
	mgr := s.updateManager()
	st := mgr.Status()
	if !st.Config.AutoFollowPeers || !st.SelfUpdateSupported || update.IsApplyingState(st.State) {
		return
	}
	for _, obs := range obsByID {
		if obs.Online && (obs.UpdateState == update.StateDraining || obs.UpdateState == update.StateRestarting) {
			return
		}
	}
	cooldown := s.peerAutoFollowCooldown
	if cooldown <= 0 {
		cooldown = defaultPeerAutoFollowCooldown
	}
	now := time.Now()
	s.fleetObsMu.Lock()
	inCooldown := !s.lastAutoFollowAt.IsZero() && now.Sub(s.lastAutoFollowAt) < cooldown
	s.fleetObsMu.Unlock()
	if inCooldown {
		return
	}
	selfVer := mgr.CurrentVersion()
	selfTarget := mgr.InstallTarget()
	var (
		bestPeer  config.SyncPeerConfig
		bestObs   cluster.PeerObservation
		foundBest bool
	)
	for _, p := range peers {
		obs, ok := obsByID[p.ID]
		if !ok || !obs.Online || strings.TrimSpace(obs.Version) == "" {
			continue
		}
		candV, okV := update.ParseVersion(obs.Version)
		if !okV {
			continue
		}
		if st.Config.Channel == update.ChannelStable && len(candV.Prerelease) > 0 {
			continue
		}
		if !update.IsNewer(candV.Normalized, selfVer) {
			continue
		}
		if !obs.SelfBundleSupported || !canPeerServeNative(obs, runtime.GOOS, runtime.GOARCH, selfTarget.Kind) {
			continue
		}
		if mgr.IsPeerVersionSkipped(candV.Normalized) {
			continue
		}
		if !foundBest {
			bestPeer, bestObs, foundBest = p, obs, true
			continue
		}
		bestV, _ := update.ParseVersion(bestObs.Version)
		if update.Compare(candV, bestV) > 0 {
			bestPeer, bestObs = p, obs
		}
	}
	if !foundBest {
		return
	}
	s.fleetObsMu.Lock()
	s.lastAutoFollowAt = now
	s.fleetObsMu.Unlock()
	log.Printf("[update] mesh auto-follow selected peer=%s version=%s os=%s/%s kind=%s (self=%s)", bestPeer.ID, bestObs.Version, bestObs.OS, bestObs.Arch, bestObs.InstallKind, selfVer)
	idleSec := update.DefaultPeerIdleSeconds
	idleWait := s.peerAutoUpdateIdleOverride
	if idleWait > 0 {
		idleSec = 0
	}
	_, _ = s.startApplyFromPeerHost(ctx, bestPeer, bestObs.Version, idleSec, idleWait, 0, false, true)
}
func canPeerServeNative(obs cluster.PeerObservation, wantOS, wantArch, wantKind string) bool {
	peerTarget := update.InstallTarget{Supported: obs.SelfBundleSupported, Kind: obs.InstallKind, Path: "remote"}
	_, ok := update.CanServeSelfBundleFor(peerTarget, obs.OS, obs.Arch, wantOS, wantArch, wantKind)
	return ok
}

const (
	clusterStatusSlowTimeout       = 1500 * time.Millisecond
	clusterStatusWorkspaceTimeout  = 800 * time.Millisecond
	clusterStatusMaxClientVariants = 16
)

var (
	cachedOSHostnameOnce sync.Once
	cachedOSHostnameVal  string
)

func cachedHostDisplay(fallback string) string {
	cachedOSHostnameOnce.Do(func() {
		if h, err := os.Hostname(); err == nil {
			cachedOSHostnameVal = strings.TrimSpace(h)
		}
	})
	if cachedOSHostnameVal != "" {
		return cachedOSHostnameVal
	}
	return fallback
}

type fnv64a uint64

const (
	fnvOffset64 fnv64a = 14695981039346656037
	fnvPrime64  fnv64a = 1099511628211
)

func (h *fnv64a) writeByte(b byte) {
	*h ^= fnv64a(b)
	*h *= fnvPrime64
}
func (h *fnv64a) writeString(s string) {
	for i := 0; i < len(s); i++ {
		*h ^= fnv64a(s[i])
		*h *= fnvPrime64
	}
	h.writeByte(0xff)
}
func (h *fnv64a) writeUint64(v uint64) {
	for i := 0; i < 8; i++ {
		*h ^= fnv64a(byte(v))
		*h *= fnvPrime64
		v >>= 8
	}
}
func (h *fnv64a) writeInt(v int) {
	h.writeUint64(uint64(v))
}
func (h *fnv64a) writeBool(v bool) {
	if v {
		h.writeByte(1)
	} else {
		h.writeByte(0)
	}
}
func (h *fnv64a) writeBoolPtr(v *bool) {
	if v == nil {
		h.writeByte(2)
		return
	}
	h.writeBool(*v)
}

type clusterStatusFastState struct {
	selfHostID         string
	hostDisplay        string
	roleState          cluster.RoleState
	activeHostID       string
	lastMergeSummary   string
	lastMergedAt       string
	selfPriority       int
	selfVersion        string
	updStatus          update.Status
	selfPriorityTier   string
	selfPriorityWeight int
	allowPeerView      bool
	allowPeerControl   bool
	allowPeerIntranet  bool
	configuredPeers    []config.SyncPeerConfig
	peerObsSnap        map[string]cluster.PeerObservation
	nodesList          []node.NodeInfo
	schedSnap          hub.MeshDeviceSchedule
	stateHash          uint64
	topoHash           uint64
}

type clusterSlowSnapshot struct {
	localCap        execplane.PeerCapability
	capsByPeerID    map[string]execplane.PeerCapability
	extraMeshCaps   []execplane.PeerCapability
	localWorkspaces []cluster.PeerWorkspace
	botsByDevice    map[string][]clusterBotBadge
	mobiles         []clusterMobileView
	conflicts       []syncer.ConflictDetail
	mesh            hub.MeshStatus
	lastSync        *syncer.SyncSummary
	lastSyncAt      string
}

type clusterStatusResponse struct {
	SelfHostID             string               `json:"selfHostId"`
	MeshID                 string               `json:"meshId,omitempty"`
	ActiveHostID           string               `json:"activeHostId"`
	RecommendedModelHostID string               `json:"recommendedModelHostId,omitempty"`
	RoleState            cluster.RoleState    `json:"roleState"`
	Version              string               `json:"version"`
	MinPeerVersion       string               `json:"minPeerVersion"`
	MinNodeVersion       string               `json:"minNodeVersion"`
	MinClientVersion     string               `json:"minClientVersion"`
	Offline              bool                 `json:"offline"`
	Hosts                []clusterHostView    `json:"hosts"`
	Nodes                []clusterNodeView    `json:"nodes"`
	Peers                []meshPeerView       `json:"peers"`
	DeviceOrder          []string             `json:"deviceOrder"`
	OnDemandDevices      []string             `json:"onDemandDevices"`
	DeviceOrderUpdatedAt string               `json:"deviceOrderUpdatedAt"`
	MobileClients        []clusterMobileView     `json:"mobileClients"`
	Conflicts            []syncer.ConflictDetail `json:"conflicts"`
	LastSync             *syncer.SyncSummary     `json:"lastSync"`
	LastMergeSummary       string                       `json:"lastMergeSummary"`
	LastMergedAt           string                       `json:"lastMergedAt"`
	OfflinePrimaryHosts    []hub.PrimaryHostOfflineAlert `json:"offlinePrimaryHosts,omitempty"`
	Mesh                   hub.MeshStatus               `json:"mesh"`
}

func (s *HTTPServer) collectClusterStatusFastState(rt *cluster.FleetRuntime) clusterStatusFastState {
	var f clusterStatusFastState
	f.selfHostID = s.selfHostID()
	f.hostDisplay = cachedHostDisplay(f.selfHostID)
	f.roleState, f.activeHostID, f.lastMergeSummary, f.lastMergedAt = rt.Snapshot()
	if f.activeHostID == "" {
		f.activeHostID = f.selfHostID
	}
	f.selfPriority = 10
	if s.hub != nil {
		f.selfPriority, _, _, _ = s.hub.ClusterSyncSnapshot()
		ns := s.hub.NodeSettings()
		f.selfPriorityTier = ns.PriorityTier
		f.selfPriorityWeight = ns.PriorityWeight
		f.schedSnap = s.hub.MeshDeviceScheduleSnapshot()
	}
	f.updStatus = s.updateManager().Status()
	f.selfVersion = f.updStatus.CurrentVersion
	if f.selfVersion == "" {
		f.selfVersion = protocol.AppVersion
	}
	f.allowPeerView = s.peerDesktopViewAllowed()
	f.allowPeerControl = s.peerDesktopControlAllowed()
	f.allowPeerIntranet = s.peerIntranetAllowed()
	f.configuredPeers = s.configuredPeerHosts()
	f.nodesList = s.nodes().List()

	// Hash topology (configured peers + node IDs/connectivity + live mesh connections)
	// so any join/leave/connect/disconnect triggers an immediate store/mesh refresh.
	// Volatile node telemetry (RTTMs, ActiveTaskCount, OnBattery, etc.) is hashed
	// into stateHash only so routine ping fluctuations never invalidate slowSnap or
	// trigger synchronous SQLite/OS re-probes.
	th := fnvOffset64
	if s.hub != nil {
		th.writeBool(s.hub.RestrictWorkspaces())
		for _, ws := range s.hub.SnapshotLocalFastWorkspaces() {
			th.writeString(ws.ID)
			th.writeString(ws.Name)
			th.writeString(ws.Path)
			th.writeString(ws.ProjectID)
		}
	}
	th.writeInt(len(f.configuredPeers))
	for _, p := range f.configuredPeers {
		if p.ID == "" || p.ID == f.selfHostID {
			continue
		}
		th.writeString(p.ID)
		th.writeString(p.Label)
		th.writeInt(p.Priority)
	}
	th.writeInt(len(f.nodesList))
	for _, n := range f.nodesList {
		th.writeString(n.ID)
		th.writeBool(n.Connected)
	}
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			connPeers := mn.ConnectedPeers()
			th.writeInt(len(connPeers))
			if len(connPeers) > 0 {
				ids := make([]string, len(connPeers))
				for i, pid := range connPeers {
					ids[i] = pid.String()
				}
				sort.Strings(ids)
				for _, id := range ids {
					th.writeString(id)
				}
			}
		}
	}
	f.topoHash = uint64(th)

	// Hash full fast state (topology + volatile node telemetry + role/settings/schedule/peer observations).
	sh := fnvOffset64
	sh.writeUint64(f.topoHash)
	sh.writeUint64(rt.StatusCache().Version())
	for _, n := range f.nodesList {
		sh.writeString(n.Name)
		sh.writeString(n.Version)
		sh.writeString(n.PriorityTier)
		sh.writeInt(n.PriorityWeight)
		sh.writeBool(n.OnBattery)
		sh.writeInt(n.ActiveTaskCount)
		sh.writeInt(n.RTTMs)
		sh.writeString(n.MaxPermissionMode)
		sh.writeBool(n.RestrictWorkspaces)
		sh.writeInt(len(n.Workspaces))
		sh.writeInt(len(n.Permissions))
	}
	sh.writeString(f.selfHostID)
	sh.writeString(f.hostDisplay)
	sh.writeString(string(f.roleState))
	sh.writeString(f.activeHostID)
	sh.writeString(f.lastMergeSummary)
	sh.writeString(f.lastMergedAt)
	sh.writeInt(f.selfPriority)
	sh.writeString(f.selfVersion)
	sh.writeString(f.updStatus.InstallKind)
	sh.writeString(f.updStatus.State)
	sh.writeBool(f.updStatus.SelfUpdateSupported)
	sh.writeString(f.selfPriorityTier)
	sh.writeInt(f.selfPriorityWeight)
	sh.writeBool(f.allowPeerView)
	sh.writeBool(f.allowPeerControl)
	sh.writeBool(f.allowPeerIntranet)
	if s.hub != nil {
		ns := s.hub.NodeSettings()
		sh.writeString(ns.MaxPermissionMode)
		sh.writeBool(ns.PermissionsExplicit)
		for _, perm := range ns.Permissions {
			sh.writeString(perm)
		}
	}
	s.fleetObsMu.Lock()
	for _, p := range f.configuredPeers {
		if p.ID == "" || p.ID == f.selfHostID {
			continue
		}
		obs := s.fleetPeerObs[p.ID]
		sh.writeString(p.ID)
		sh.writeBool(obs.Online)
		sh.writeString(string(obs.RoleState))
		sh.writeString(obs.Version)
		sh.writeString(obs.Commit)
		sh.writeString(obs.OS)
		sh.writeString(obs.Arch)
		sh.writeString(obs.InstallKind)
		sh.writeString(obs.MinPeerVersion)
		sh.writeString(obs.UpdateState)
		sh.writeBool(obs.RestrictWorkspaces)
		sh.writeString(obs.MaxPermissionMode)
		sh.writeBool(obs.PermsKnown)
		for _, perm := range obs.Permissions {
			sh.writeString(perm)
		}
		sh.writeBool(obs.SelfBundleSupported)
		sh.writeBool(obs.ArtifactRelaySupported)
		sh.writeString(obs.CompatStatus)
		sh.writeString(obs.CompatReason)
		sh.writeString(obs.RequiredVersion)
		sh.writeBoolPtr(obs.AllowPeerView)
		sh.writeBoolPtr(obs.AllowPeerControl)
		sh.writeBoolPtr(obs.AllowPeerIntranet)
		sh.writeString(obs.PriorityTier)
		sh.writeInt(obs.PriorityWeight)
		sh.writeBool(obs.OnBattery)
		sh.writeInt(obs.ActiveTaskCount)
		sh.writeInt(len(obs.Harnesses))
		sh.writeInt(len(obs.InstalledBins))
		sh.writeInt(len(obs.Workspaces))
		sh.writeInt(len(obs.Capabilities))
		for _, capName := range obs.Capabilities {
			sh.writeString(capName)
		}
	}
	s.fleetObsMu.Unlock()
	sh.writeString(f.schedSnap.UpdatedAt)
	sh.writeInt(len(f.schedSnap.DeviceOrder))
	for _, id := range f.schedSnap.DeviceOrder {
		sh.writeString(id)
	}
	sh.writeInt(len(f.schedSnap.OnDemandDevices))
	for _, id := range f.schedSnap.OnDemandDevices {
		sh.writeString(id)
	}
	if s.hub != nil {
		offlineAlerts := s.hub.ActivePrimaryHostOfflineAlerts()
		sh.writeInt(len(offlineAlerts))
		for _, a := range offlineAlerts {
			sh.writeString(a.HostID)
			sh.writeString(a.OfflineSince)
			sh.writeString(a.AlertedAt)
		}
	}
	f.stateHash = uint64(sh)
	return f
}

func (s *HTTPServer) collectClusterBotsByDevice(selfHostID string) map[string][]clusterBotBadge {
	botsByDevice := make(map[string][]clusterBotBadge)
	if s.hub == nil {
		return botsByDevice
	}
	for _, b := range s.hub.BusyBotsSnapshot() {
		target := strings.TrimSpace(b.DesktopTarget)
		if target == "" || target == "local" {
			target = selfHostID
		}
		botsByDevice[target] = append(botsByDevice[target], clusterBotBadge{ID: b.ID, Name: b.Name, Avatar: b.Avatar, Color: b.Color})
	}
	return botsByDevice
}

func (s *HTTPServer) collectClusterStoreAndMesh(activeHostID string) ([]clusterMobileView, []syncer.ConflictDetail, hub.MeshStatus, *syncer.SyncSummary, string) {
	mobiles := make([]clusterMobileView, 0)
	var conflicts []syncer.ConflictDetail
	var lastSync *syncer.SyncSummary
	lastSyncAt := ""
	if s.hub != nil && s.hub.Store() != nil {
		if devs, err := s.hub.Store().ListPushDevices(); err == nil {
			for _, d := range devs {
				name := strings.ToUpper(d.Platform)
				switch strings.ToLower(d.Platform) {
				case "ios":
					name = "iPhone / iPad"
				case "android":
					name = "Android"
				case "macos":
					name = "Mac"
				}
				mobiles = append(mobiles, clusterMobileView{DeviceID: d.DeviceID, Name: name, Platform: d.Platform, ConnectedHost: activeHostID, LastSeenAt: d.UpdatedAt})
			}
		}
		if rawConflicts, err := s.hub.Store().ListSyncConflicts(false); err == nil && len(rawConflicts) > 0 {
			projectRoot := ""
			if cfg := s.hub.Config(); cfg != nil {
				projectRoot = cfg.ProjectRoot
			}
			conflicts = make([]syncer.ConflictDetail, 0, len(rawConflicts))
			for _, c := range rawConflicts {
				conflicts = append(conflicts, syncer.ReadConflictDetail(projectRoot, c, false))
			}
		}
	}
	if s.hub != nil && s.hub.Config() != nil {
		if st := s.syncService().Status(); st.LastSync != nil {
			lastSync = st.LastSync
			lastSyncAt = st.LastSync.CompletedAt
		}
	}
	if conflicts == nil {
		conflicts = []syncer.ConflictDetail{}
	}
	return mobiles, conflicts, s.meshStatus(), lastSync, lastSyncAt
}

func (s *HTTPServer) collectClusterSlowSnapshot(baseCtx context.Context, selfHostID, activeHostID string, prev *clusterSlowSnapshot) *clusterSlowSnapshot {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, clusterStatusSlowTimeout)
	defer cancel()

	var (
		snapMu        sync.Mutex
		localCap      execplane.PeerCapability
		capsByPeerID  map[string]execplane.PeerCapability
		extraMeshCaps []execplane.PeerCapability
		localWS       []cluster.PeerWorkspace
		botsByDevice  map[string][]clusterBotBadge
		mobiles       []clusterMobileView
		conflicts     []syncer.ConflictDetail
		meshSt        hub.MeshStatus
		lastSync      *syncer.SyncSummary
		lastSyncAt    string
		gotCaps       bool
		gotWS         bool
		gotBots       bool
		gotStore      bool
	)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		lc, cbp, emc := s.collectPeerCapsForStatus(ctx)
		snapMu.Lock()
		localCap, capsByPeerID, extraMeshCaps, gotCaps = lc, cbp, emc, true
		snapMu.Unlock()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		if s.hub == nil {
			return
		}
		wsCtx, wsCancel := context.WithTimeout(ctx, clusterStatusWorkspaceTimeout)
		defer wsCancel()
		ws := s.hub.SnapshotLocalAdvertisedWorkspaces(wsCtx)
		if wsCtx.Err() != nil && len(ws) == 0 && prev != nil && len(prev.localWorkspaces) > 0 {
			ws = prev.localWorkspaces
		}
		snapMu.Lock()
		localWS, gotWS = ws, true
		snapMu.Unlock()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		bd := s.collectClusterBotsByDevice(selfHostID)
		snapMu.Lock()
		botsByDevice, gotBots = bd, true
		snapMu.Unlock()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		m, cf, ms, ls, lsa := s.collectClusterStoreAndMesh(activeHostID)
		snapMu.Lock()
		mobiles, conflicts, meshSt, lastSync, lastSyncAt, gotStore = m, cf, ms, ls, lsa, true
		snapMu.Unlock()
	}()

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()
	select {
	case <-doneCh:
	case <-ctx.Done():
	}

	snap := &clusterSlowSnapshot{}
	snapMu.Lock()
	if gotCaps {
		snap.localCap, snap.capsByPeerID, snap.extraMeshCaps = localCap, capsByPeerID, extraMeshCaps
	} else if prev != nil {
		snap.localCap, snap.capsByPeerID, snap.extraMeshCaps = prev.localCap, prev.capsByPeerID, prev.extraMeshCaps
	}
	if gotWS {
		snap.localWorkspaces = localWS
	} else if prev != nil {
		snap.localWorkspaces = prev.localWorkspaces
	}
	if gotBots {
		snap.botsByDevice = botsByDevice
	} else if prev != nil {
		snap.botsByDevice = prev.botsByDevice
	}
	if gotStore {
		snap.mobiles, snap.conflicts, snap.mesh, snap.lastSync, snap.lastSyncAt = mobiles, conflicts, meshSt, lastSync, lastSyncAt
	} else if prev != nil {
		snap.mobiles, snap.conflicts, snap.mesh, snap.lastSync, snap.lastSyncAt = prev.mobiles, prev.conflicts, prev.mesh, prev.lastSync, prev.lastSyncAt
	}
	snapMu.Unlock()
	return snap
}

// scheduleClusterStatusPrewarm triggers a non-blocking background warm-up of
// FleetRuntime's StatusCache so the first GET /api/cluster/status hits a warm
// lock-free snapshot instead of stalling on cold OS/git/harness probes.
func (s *HTTPServer) scheduleClusterStatusPrewarm() {
	if s == nil || s.hub == nil {
		return
	}
	baseCtx := s.serverBaseContext()
	if baseCtx.Err() != nil {
		return
	}
	rt := s.fleetRuntime()
	cache := rt.StatusCache()
	fast := s.collectClusterStatusFastState(rt)
	cache.Prewarm(baseCtx, fast.topoHash, func(prev any) any {
		var prevSnap *clusterSlowSnapshot
		if prev != nil {
			prevSnap, _ = prev.(*clusterSlowSnapshot)
		}
		return s.collectClusterSlowSnapshot(baseCtx, fast.selfHostID, fast.activeHostID, prevSnap)
	})
}

func (s *HTTPServer) collectClusterStorePart(selfHostID, activeHostID string, prev *clusterSlowSnapshot) *clusterSlowSnapshot {
	snap := &clusterSlowSnapshot{}
	if prev != nil {
		snap.localCap = prev.localCap
		snap.capsByPeerID = prev.capsByPeerID
		snap.extraMeshCaps = prev.extraMeshCaps
		snap.localWorkspaces = prev.localWorkspaces
	}
	if s.hub != nil {
		fastWS := s.hub.SnapshotLocalFastWorkspaces()
		if prev != nil && len(prev.localWorkspaces) > 0 && len(fastWS) > 0 {
			prevByPath := make(map[string]cluster.PeerWorkspace, len(prev.localWorkspaces))
			for _, pw := range prev.localWorkspaces {
				prevByPath[pw.Path] = pw
			}
			for i := range fastWS {
				if pw, ok := prevByPath[fastWS[i].Path]; ok && fastWS[i].ProjectID != "" && pw.ProjectID == fastWS[i].ProjectID {
					fastWS[i].CurrentBranch = pw.CurrentBranch
					fastWS[i].Dirty = pw.Dirty
					fastWS[i].IsGit = pw.IsGit || fastWS[i].IsGit
					fastWS[i].LastSyncAt = pw.LastSyncAt
					fastWS[i].LastError = pw.LastError
				}
			}
		}
		snap.localWorkspaces = fastWS
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		snap.botsByDevice = s.collectClusterBotsByDevice(selfHostID)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		snap.mobiles, snap.conflicts, snap.mesh, snap.lastSync, snap.lastSyncAt = s.collectClusterStoreAndMesh(activeHostID)
	}()
	wg.Wait()
	return snap
}

func (s *HTTPServer) assembleClusterStatusResponse(f *clusterStatusFastState, slow *clusterSlowSnapshot) *clusterStatusResponse {
	if slow == nil {
		var fastWS []cluster.PeerWorkspace
		if s.hub != nil {
			fastWS = s.hub.SnapshotLocalFastWorkspaces()
		}
		slow = &clusterSlowSnapshot{
			capsByPeerID:    map[string]execplane.PeerCapability{},
			localWorkspaces: fastWS,
			botsByDevice:    map[string][]clusterBotBadge{},
			mobiles:         []clusterMobileView{},
			conflicts:       []syncer.ConflictDetail{},
			mesh:            s.meshStatus(),
		}
	}
	var selfPermsPtr *[]string
	if slow.localCap.PermsKnown {
		cp := append([]string{}, slow.localCap.Permissions...)
		selfPermsPtr = &cp
	}
	selfRestrictWS := slow.localCap.RestrictWorkspaces
	selfMaxPerm := slow.localCap.MaxPermissionMode
	if s.hub != nil {
		ns := s.hub.NodeSettings()
		selfRestrictWS = ns.RestrictWorkspaces
		selfMaxPerm = ns.MaxPermissionMode
		if ns.PermissionsExplicit {
			cp := append([]string{}, ns.Permissions...)
			selfPermsPtr = &cp
		} else {
			selfPermsPtr = nil
		}
	}
	selfCaps := append([]string(nil), slow.localCap.Capabilities...)
	if len(selfCaps) == 0 && s.hub != nil {
		selfCaps = s.hub.LocalNodeCapabilities()
	}
	hosts := make([]clusterHostView, 0, 1+len(f.configuredPeers))
	hosts = append(hosts, clusterHostView{
		HostID:              f.selfHostID,
		Name:                f.hostDisplay,
		OS:                  runtime.GOOS,
		Arch:                runtime.GOARCH,
		Version:             f.selfVersion,
		Commit:              protocol.BuildCommit,
		InstallKind:         f.updStatus.InstallKind,
		MinPeerVersion:      protocol.MinPeerVersion,
		UpdateState:         f.updStatus.State,
		SelfBundleSupported:    f.updStatus.SelfUpdateSupported,
		ArtifactRelaySupported: true,
		CompatStatus:        protocol.CompatCompatible,
		Priority:            f.selfPriority,
		IsSelf:              true,
		RoleState:           f.roleState,
		Online:              true,
		LastSyncAt:          slow.lastSyncAt,
		AllowPeerView:       f.allowPeerView,
		AllowPeerControl:    f.allowPeerControl,
		AllowPeerIntranet:   f.allowPeerIntranet,
		VirtualScreens:      s.activeLocalPeerVirtualScreens(),
		PriorityTier:        f.selfPriorityTier,
		PriorityWeight:      f.selfPriorityWeight,
		AlwaysOn:            s.hub != nil && s.hub.IsLocalAlwaysOnPrimary(),
		OnBattery:           slow.localCap.OnBattery,
		ActiveTaskCount:     slow.localCap.ActiveTasks,
		Harnesses:           slow.localCap.ReadyHarnesses(),
		InstalledBins:       append([]string(nil), slow.localCap.InstalledBins...),
		Workspaces:          slow.localWorkspaces,
		RestrictWorkspaces:  selfRestrictWS,
		Permissions:         selfPermsPtr,
		MaxPermissionMode:   selfMaxPerm,
		Capabilities:        selfCaps,
		EmbeddingModels:     append([]string(nil), slow.localCap.EmbeddingModels...),
		EmbeddingWarm:       slow.localCap.EmbeddingWarm,
		ASRModels:           append([]string(nil), slow.localCap.ASRModels...),
		ASRWarm:             slow.localCap.ASRWarm,
		CPUCores:            slow.localCap.CPUCores,
		MemoryGB:            slow.localCap.MemoryGB,
		AvailableMemoryMB:   slow.localCap.AvailableMemoryMB,
		HasDiscreteGPU:      slow.localCap.HasDiscreteGPU,
		GPUName:             slow.localCap.GPUName,
		GPUMemoryGB:         slow.localCap.GPUMemoryGB,
		ComputeScore:        slow.localCap.ComputeScore,
		SlotCap:             slow.localCap.SlotCap,
		Load1m:              slow.localCap.Load1m,
		ActiveBots:          slow.botsByDevice[f.selfHostID],
	})
	peerIDs := make(map[string]bool, len(f.configuredPeers))
	for _, p := range f.configuredPeers {
		if p.ID == "" || p.ID == f.selfHostID {
			continue
		}
		peerIDs[p.ID] = true
		label := strings.TrimSpace(p.Label)
		if label == "" {
			label = p.ID
		}
		pState := cluster.RoleStandby
		if f.activeHostID == p.ID {
			pState = cluster.RoleActive
		}
		obs := f.peerObsSnap[p.ID]
		peerAllowView := true
		if obs.AllowPeerView != nil {
			peerAllowView = *obs.AllowPeerView
		}
		peerAllowControl := peerAllowView
		if obs.AllowPeerControl != nil {
			peerAllowControl = *obs.AllowPeerControl
		}
		peerAllowIntranet := true
		if obs.AllowPeerIntranet != nil {
			peerAllowIntranet = *obs.AllowPeerIntranet
		}
		var peerPermsPtr *[]string
		if obs.PermsKnown {
			cp := append([]string{}, obs.Permissions...)
			peerPermsPtr = &cp
		}
		hosts = append(hosts, clusterHostView{
			HostID:              p.ID,
			Name:                label,
			OS:                  obs.OS,
			Arch:                obs.Arch,
			Version:             obs.Version,
			Commit:              obs.Commit,
			InstallKind:         obs.InstallKind,
			MinPeerVersion:      obs.MinPeerVersion,
			UpdateState:         obs.UpdateState,
			SelfBundleSupported:    obs.SelfBundleSupported,
			ArtifactRelaySupported: obs.ArtifactRelaySupported,
			CompatStatus:        obs.CompatStatus,
			CompatReason:        obs.CompatReason,
			RequiredVersion:     obs.RequiredVersion,
			Priority:            p.Priority,
			IsSelf:              false,
			RoleState:           pState,
			Online:              obs.Online,
			LastSyncAt:          slow.lastSyncAt,
			AllowPeerView:       peerAllowView,
			AllowPeerControl:    peerAllowControl,
			AllowPeerIntranet:   peerAllowIntranet,
			VirtualScreens:      filterActivePeerVirtualScreens(obs.VirtualScreens),
			PriorityTier:        obs.PriorityTier,
			PriorityWeight:      obs.PriorityWeight,
			AlwaysOn:            protocol.IsAlwaysOnPrimaryHost(obs.PriorityTier, obs.AlwaysOn),
			OnBattery:           obs.OnBattery,
			ActiveTaskCount:     obs.ActiveTaskCount,
			Harnesses:           append([]string(nil), obs.Harnesses...),
			InstalledBins:       append([]string(nil), obs.InstalledBins...),
			Workspaces:          append([]cluster.PeerWorkspace(nil), obs.Workspaces...),
			RestrictWorkspaces:  obs.RestrictWorkspaces,
			Permissions:         peerPermsPtr,
			MaxPermissionMode:   obs.MaxPermissionMode,
			Capabilities:        append([]string(nil), obs.Capabilities...),
			EmbeddingModels:     append([]string(nil), obs.EmbeddingModels...),
			EmbeddingWarm:       obs.EmbeddingWarm,
			ASRModels:           append([]string(nil), obs.ASRModels...),
			ASRWarm:             obs.ASRWarm,
			CPUCores:            obs.CPUCores,
			MemoryGB:            obs.MemoryGB,
			AvailableMemoryMB:   obs.AvailableMemoryMB,
			HasDiscreteGPU:      obs.HasDiscreteGPU,
			GPUName:             obs.GPUName,
			GPUMemoryGB:         obs.GPUMemoryGB,
			ComputeScore:        obs.ComputeScore,
			SlotCap:             obs.SlotCap,
			Load1m:              obs.Load1m,
			WebURL:              s.resolvePeerWebURL(p.ID, p.URL),
			ActiveBots:          slow.botsByDevice["host:"+p.ID],
		})
	}
	sort.Slice(hosts, func(i, j int) bool {
		if hosts[i].Priority != hosts[j].Priority {
			return hosts[i].Priority < hosts[j].Priority
		}
		return hosts[i].HostID < hosts[j].HostID
	})
	for i := range hosts {
		hosts[i].Rank = i + 1
	}
	nodesOut := make([]clusterNodeView, 0, len(f.nodesList))
	for _, n := range f.nodesList {
		if peerIDs[n.ID] {
			continue
		}
		wsList := make([]any, 0, len(n.Workspaces))
		for _, ws := range n.Workspaces {
			wsList = append(wsList, ws)
		}
		nodesOut = append(nodesOut, clusterNodeView{
			ID:                  n.ID,
			Name:                n.Name,
			OS:                  n.OS,
			Arch:                n.Arch,
			Version:             n.Version,
			InstallKind:         n.InstallKind,
			SelfUpdateSupported: n.SelfUpdateSupported,
			UpdateState:         n.UpdateState,
			CompatStatus:        n.CompatStatus,
			CompatReason:        n.CompatReason,
			RequiredVersion:     n.RequiredVersion,
			Online:              n.Connected,
			PriorityTier:        n.PriorityTier,
			PriorityWeight:      n.PriorityWeight,
			ActiveTaskCount:     n.ActiveTaskCount,
			OnBattery:           n.OnBattery,
			RTTMs:               n.RTTMs,
			Permissions:         n.Permissions,
			Workspaces:          wsList,
			RestrictWorkspaces:  n.RestrictWorkspaces,
			MaxPermissionMode:   n.MaxPermissionMode,
			ActiveBots:          slow.botsByDevice[n.ID],
		})
	}
	mobiles := make([]clusterMobileView, len(slow.mobiles))
	for i, m := range slow.mobiles {
		m.ConnectedHost = f.activeHostID
		mobiles[i] = m
	}
	conflicts := slow.conflicts
	if conflicts == nil {
		conflicts = []syncer.ConflictDetail{}
	}
	meshPeers, schedSnap := s.buildMeshPeersViewWithSchedule(f.selfHostID, hosts, nodesOut, slow.localCap, slow.capsByPeerID, slow.extraMeshCaps, slow.botsByDevice, f.schedSnap)
	deviceOrder := schedSnap.DeviceOrder
	if deviceOrder == nil {
		deviceOrder = []string{}
	}
	onDemandDevices := schedSnap.OnDemandDevices
	if onDemandDevices == nil {
		onDemandDevices = []string{}
	}
	recModelHostID := ""
	if s.hub != nil {
		if rec, ok := s.hub.RecommendedPrimaryModelHost(context.Background()); ok {
			if rec.IsLocal {
				recModelHostID = f.selfHostID
			} else {
				recModelHostID = rec.PeerID
			}
			for i := range meshPeers {
				if strings.EqualFold(meshPeers[i].ID, recModelHostID) {
					meshPeers[i].RecommendedModelHost = true
				}
			}
		}
	}
	var offlinePrimaryHosts []hub.PrimaryHostOfflineAlert
	if s.hub != nil {
		offlinePrimaryHosts = s.hub.ActivePrimaryHostOfflineAlerts()
	}
	return &clusterStatusResponse{
		SelfHostID:             f.selfHostID,
		MeshID:                 s.meshFingerprint(),
		ActiveHostID:           f.activeHostID,
		RecommendedModelHostID: recModelHostID,
		RoleState:              f.roleState,
		Version:                f.selfVersion,
		MinPeerVersion:         protocol.MinPeerVersion,
		MinNodeVersion:         protocol.MinNodeVersion,
		MinClientVersion:       protocol.MinClientVersion,
		Offline:                f.roleState == cluster.RoleOfflineLocal,
		Hosts:                  hosts,
		Nodes:                  nodesOut,
		Peers:                  meshPeers,
		DeviceOrder:            deviceOrder,
		OnDemandDevices:        onDemandDevices,
		DeviceOrderUpdatedAt:   schedSnap.UpdatedAt,
		MobileClients:          mobiles,
		Conflicts:              conflicts,
		LastSync:               slow.lastSync,
		LastMergeSummary:       f.lastMergeSummary,
		LastMergedAt:           f.lastMergedAt,
		OfflinePrimaryHosts:    offlinePrimaryHosts,
		Mesh:                   slow.mesh,
	}
}

func (s *HTTPServer) clusterStatusClientKey(r *http.Request) string {
	if r == nil {
		return "nil"
	}
	nonMobile := isNonMobileClient(r)
	sameHost := s.isSameHostInteractiveClient(r)
	clientHostID := strings.TrimSpace(r.Header.Get(headerClientHostID))
	if clientHostID != "" {
		clientHostID = strings.ToLower(clientHostID)
	}
	clientNodeID := strings.TrimSpace(r.Header.Get(headerClientNodeID))
	if clientNodeID != "" {
		clientNodeID = strings.ToLower(clientNodeID)
	}
	var b strings.Builder
	b.Grow(4 + len(clientHostID) + len(clientNodeID))
	if nonMobile {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	if sameHost {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	b.WriteByte('|')
	b.WriteString(clientHostID)
	b.WriteByte('|')
	b.WriteString(clientNodeID)
	return b.String()
}

var clusterStatusEncodeBufPool = sync.Pool{
	New: func() any { return bytes.NewBuffer(make([]byte, 0, 4096)) },
}

func (s *HTTPServer) encodeClusterStatusForClient(base *clusterStatusResponse, r *http.Request) []byte {
	resp := *base
	if len(base.Peers) > 0 {
		resp.Peers = append([]meshPeerView(nil), base.Peers...)
		s.annotateMeshPeersClientDevice(r, resp.Peers)
	}
	buf := clusterStatusEncodeBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	_ = json.NewEncoder(buf).Encode(&resp)
	out := append([]byte(nil), buf.Bytes()...)
	if buf.Cap() <= 256<<10 {
		buf.Reset()
		clusterStatusEncodeBufPool.Put(buf)
	}
	return out
}

func writePreencodedJSON(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (s *HTTPServer) handleClusterStatus(w http.ResponseWriter, r *http.Request) {
	rt := s.fleetRuntime()
	cache := rt.StatusCache()
	fast := s.collectClusterStatusFastState(rt)
	clientKey := s.clusterStatusClientKey(r)
	storeGen := cache.StoreVersion()
	baseCtx := s.serverBaseContext()

	fullRefresh := func(prev any) any {
		var prevSnap *clusterSlowSnapshot
		if prev != nil {
			prevSnap, _ = prev.(*clusterSlowSnapshot)
		}
		return s.collectClusterSlowSnapshot(baseCtx, fast.selfHostID, fast.activeHostID, prevSnap)
	}

	// Lock-free fast path: stateHash, storeGen, and topoHash all match the cached rendered snapshot.
	if rendered := cache.LoadRendered(); rendered != nil &&
		rendered.StateHash == fast.stateHash &&
		rendered.SlowStoreGen == storeGen &&
		rendered.SlowTopoHash == fast.topoHash {
		if time.Since(rendered.SlowUpdatedAt) >= cache.FreshTTL() {
			cache.TriggerAsyncFullRefresh(baseCtx, fast.topoHash, fullRefresh)
		}
		if raw, ok := rendered.GetEncoded(clientKey); ok {
			writePreencodedJSON(w, http.StatusOK, raw)
			return
		}
		if base, ok := rendered.BasePayload.(*clusterStatusResponse); ok && base != nil {
			raw := s.encodeClusterStatusForClient(base, r)
			rendered.PutEncoded(clientKey, raw, clusterStatusMaxClientVariants)
			writePreencodedJSON(w, http.StatusOK, raw)
			return
		}
	}

	storeRefresh := func(prev any) any {
		var prevSnap *clusterSlowSnapshot
		if prev != nil {
			prevSnap, _ = prev.(*clusterSlowSnapshot)
		}
		return s.collectClusterStorePart(fast.selfHostID, fast.activeHostID, prevSnap)
	}

	slowAny, slowUpdatedAt, gotStoreGen, gotTopoHash := cache.GetOrRefreshSlowWithColdFallback(
		r.Context(),
		baseCtx,
		storeGen,
		fast.topoHash,
		fullRefresh,
		storeRefresh,
	)
	s.fleetObsMu.Lock()
	fast.peerObsSnap = make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		fast.peerObsSnap[k] = v
	}
	s.fleetObsMu.Unlock()
	var slowSnap *clusterSlowSnapshot
	if slowAny != nil {
		slowSnap, _ = slowAny.(*clusterSlowSnapshot)
	}
	base := s.assembleClusterStatusResponse(&fast, slowSnap)
	raw := s.encodeClusterStatusForClient(base, r)
	if slowSnap != nil && gotStoreGen == cache.StoreVersion() {
		rendered := cluster.NewRenderedStatusCache(fast.stateHash, slowUpdatedAt, gotStoreGen, gotTopoHash, base)
		rendered.PutEncoded(clientKey, raw, clusterStatusMaxClientVariants)
		cache.StoreRendered(rendered)
	}
	writePreencodedJSON(w, http.StatusOK, raw)
}
func (s *HTTPServer) handleClusterHostsReorder(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		HostIDs []string `json:"hostIds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || len(body.HostIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "hostIds is required"})
		return
	}
	selfHostID := s.selfHostID()
	if err := s.hub.ReorderClusterHosts(selfHostID, body.HostIDs); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_, _ = s.syncClusterManifest("", nil, "")
	s.fleetRuntime().InvalidateStatus()
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": selfHostID, "reordered": body.HostIDs})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleClusterHostsRemove(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		HostID           string `json:"hostId"`
		ConfirmLocalAuth bool   `json:"confirmLocalAuth"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || strings.TrimSpace(body.HostID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "hostId is required"})
		return
	}
	s.removeClusterHost(w, r, strings.TrimSpace(body.HostID))
}
func (s *HTTPServer) handleClusterHostDelete(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	targetID := strings.TrimSpace(r.PathValue("id"))
	if targetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "hostId is required"})
		return
	}
	s.removeClusterHost(w, r, targetID)
}
func (s *HTTPServer) removeClusterHost(w http.ResponseWriter, r *http.Request, targetID string) {
	if targetID == s.selfHostID() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot remove the current local host"})
		return
	}
	if err := s.verifyOwnerAuth(r, pairing.OwnerAuthRequest{
		Action:     ownerAuthActionClusterHostRemove,
		DeviceName: targetID,
		Reason:     fmt.Sprintf("Remove cluster host %s", targetID),
	}); err != nil {
		writeOwnerAuthError(w, err)
		return
	}
	if err := s.hub.RemoveClusterHost(targetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_, _ = s.syncClusterManifest("", nil, targetID)
	s.fleetRuntime().InvalidateStatus()
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{"removedHostId": targetID})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removedHostId": targetID})
}
func (s *HTTPServer) handleSyncConflictsList(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Store() == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	rawQ := r.URL.RawQuery
	includeResolved := queryParamFast(rawQ, "all") == "1"
	diffVal := queryParamFast(rawQ, "diff")
	includeDiff := diffVal == "1" || strings.EqualFold(diffVal, "true")
	list, err := s.hub.Store().ListSyncConflicts(includeResolved)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := make([]syncer.ConflictDetail, 0, len(list))
	for _, c := range list {
		out = append(out, syncer.ReadConflictDetail(s.hub.Config().ProjectRoot, c, includeDiff))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}
func (s *HTTPServer) handleSyncConflictResolve(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Store() == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "store unavailable"})
		return
	}
	conflictID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	resolved, err := syncer.ResolveConflict(s.hub.Config().ProjectRoot, s.selfHostID(), s.hub.Store(), conflictID, body.Action)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.syncService().InvalidateManifestCache()
	s.fleetRuntime().InvalidateStatus()
	s.hub.BroadcastEvent("sync_conflict_resolved", "", resolved)
	s.hub.SyncSystemAlerts()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "conflict": resolved})
}

const clusterManifestMetaKey = cluster.ManifestMetaKey

func sanitizePeerPublicURL(raw string) string {
	clean, _ := tunnel.ExtractTokenFromLink(raw)
	if clean = strings.TrimSpace(clean); clean == "" {
		return ""
	}
	if u, err := url.Parse(clean); err == nil && u.Scheme != "" {
		u.User = nil
		u.Fragment = ""
		if u.RawFragment = ""; u.RawQuery != "" {
			q := u.Query()
			removed := false
			for k := range q {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "token", "access_token", "api_token", "apitoken", "secret":
					q.Del(k)
					removed = true
				}
			}
			if removed {
				u.RawQuery = q.Encode()
			}
		}
		clean = u.String()
	} else if idx := strings.IndexByte(clean, '#'); idx >= 0 {
		clean = clean[:idx]
	}
	return strings.TrimRight(strings.TrimSpace(clean), "/")
}
func splitPeerURLAndToken(rawURL, explicitToken string) (cleanURL, token string) {
	clean, linkTok := tunnel.ExtractTokenFromLink(rawURL)
	if token = strings.TrimSpace(explicitToken); token == "" {
		token = strings.TrimSpace(linkTok)
	}
	if token == "" {
		if u, err := url.Parse(strings.TrimSpace(clean)); err == nil && u.Scheme != "" && u.RawQuery != "" {
			q := u.Query()
			for k, vals := range q {
				if strings.EqualFold(strings.TrimSpace(k), "token") && len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
					token = strings.TrimSpace(vals[0])
					break
				}
			}
		}
	}
	return sanitizePeerPublicURL(rawURL), token
}
func (s *HTTPServer) clusterIdentityPath() string {
	if s.hub != nil && s.hub.Config() != nil {
		cfg := s.hub.Config()
		if sf := strings.TrimSpace(cfg.StateFile); sf != "" {
			return filepath.Join(filepath.Dir(sf), "cluster-identity.json")
		}
		if root := strings.TrimSpace(cfg.ProjectRoot); root != "" {
			return filepath.Join(root, "state", "cluster-identity.json")
		}
	}
	return filepath.Join(os.TempDir(), "pebble-cluster-identity.json")
}
func (s *HTTPServer) ensureHostIdentityLocked() (*cluster.HostIdentity, error) {
	if s.hostIdentity != nil {
		return s.hostIdentity, nil
	}
	id, err := cluster.LoadOrCreateIdentity(s.clusterIdentityPath(), s.selfHostID())
	if err != nil {
		return nil, err
	}
	s.hostIdentity = id
	return id, nil
}
func (s *HTTPServer) ensureHostIdentity() (*cluster.HostIdentity, error) {
	s.clusterMu.Lock()
	defer s.clusterMu.Unlock()
	return s.ensureHostIdentityLocked()
}
func (s *HTTPServer) clusterManifest() (cluster.ClusterManifest, error) {
	return s.syncClusterManifest("", nil, "")
}
func (s *HTTPServer) syncClusterManifest(adoptClusterID string, extraHost *cluster.ManifestHost, revokedHostID string) (cluster.ClusterManifest, error) {
	s.clusterMu.Lock()
	defer s.clusterMu.Unlock()
	id, err := s.ensureHostIdentityLocked()
	if err != nil {
		return cluster.ClusterManifest{}, err
	}
	selfHostID := s.selfHostID()
	hostDisplay, _ := os.Hostname()
	if hostDisplay = strings.TrimSpace(hostDisplay); hostDisplay == "" {
		hostDisplay = selfHostID
	}
	selfPriority := 10
	if s.hub != nil {
		selfPriority, _, _, _ = s.hub.ClusterSyncSnapshot()
	}
	var cur cluster.ClusterManifest
	hasCur := false
	if s.manifestState != nil {
		cur = *s.manifestState
		hasCur = true
	} else if s.hub != nil && s.hub.Store() != nil {
		if raw := strings.TrimSpace(s.hub.Store().GetMeta(clusterManifestMetaKey)); raw != "" {
			if err := json.Unmarshal([]byte(raw), &cur); err == nil && cur.ClusterID != "" && cur.Epoch > 0 {
				hasCur = true
			}
		}
	}
	prevHostsByID := make(map[string]cluster.ManifestHost, len(cur.Hosts))
	for _, h := range cur.Hosts {
		prevHostsByID[strings.TrimSpace(h.HostID)] = h
	}
	nextHosts := make([]cluster.ManifestHost, 0, len(s.configuredPeerHosts())+2)
	seen := make(map[string]bool)
	selfEntry := cluster.ManifestHost{HostID: selfHostID, Name: hostDisplay, OS: runtime.GOOS, Arch: runtime.GOARCH, Priority: selfPriority, PubKey: id.PublicKeyBase64()}
	nextHosts = append(nextHosts, selfEntry)
	seen[selfHostID] = true
	for _, p := range s.configuredPeerHosts() {
		pid := strings.TrimSpace(p.ID)
		if pid == "" || seen[pid] {
			continue
		}
		seen[pid] = true
		label := strings.TrimSpace(p.Label)
		if label == "" {
			label = pid
		}
		entry := cluster.ManifestHost{HostID: pid, Name: label, Priority: p.Priority, URL: sanitizePeerPublicURL(p.URL)}
		if prev, ok := prevHostsByID[pid]; ok {
			entry.OS = prev.OS
			entry.Arch = prev.Arch
			entry.PubKey = prev.PubKey
			entry.Addresses = append([]string(nil), prev.Addresses...)
		}
		if extraHost != nil && strings.TrimSpace(extraHost.HostID) == pid {
			if extraHost.Name != "" {
				entry.Name = extraHost.Name
			}
			if extraHost.OS != "" {
				entry.OS = extraHost.OS
			}
			if extraHost.Arch != "" {
				entry.Arch = extraHost.Arch
			}
			if extraHost.PubKey != "" {
				entry.PubKey = extraHost.PubKey
			}
			if cleanExtraURL := sanitizePeerPublicURL(extraHost.URL); cleanExtraURL != "" {
				entry.URL = cleanExtraURL
			}
		}
		nextHosts = append(nextHosts, entry)
	}
	if extraHost != nil {
		if ehID := strings.TrimSpace(extraHost.HostID); ehID != "" && !seen[ehID] {
			seen[ehID] = true
			cp := *extraHost
			if cp.URL = sanitizePeerPublicURL(cp.URL); cp.Priority <= 0 {
				cp.Priority = 20
			}
			if cp.Name == "" {
				cp.Name = ehID
			}
			nextHosts = append(nextHosts, cp)
		}
	}
	sort.Slice(nextHosts, func(i, j int) bool {
		if nextHosts[i].Priority != nextHosts[j].Priority {
			return nextHosts[i].Priority < nextHosts[j].Priority
		}
		return nextHosts[i].HostID < nextHosts[j].HostID
	})
	revokedSet := make(map[string]bool, len(cur.RevokedHostIDs)+1)
	for _, rid := range cur.RevokedHostIDs {
		if rid = strings.TrimSpace(rid); rid != "" && !seen[rid] {
			revokedSet[rid] = true
		}
	}
	if rid := strings.TrimSpace(revokedHostID); rid != "" && rid != selfHostID {
		revokedSet[rid] = true
		if prevHost, ok := prevHostsByID[rid]; ok && strings.TrimSpace(prevHost.PubKey) != "" {
			if rawKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(prevHost.PubKey)); err == nil && len(rawKey) == 32 {
				var pid mesh.PeerID
				copy(pid[:], rawKey)
				if !pid.IsZero() && s.hub != nil {
					s.hub.RevokeMeshPeer(pid)
				}
			}
		}
	}
	var nextRevoked []string
	if len(revokedSet) > 0 {
		nextRevoked = make([]string, 0, len(revokedSet))
		for rid := range revokedSet {
			nextRevoked = append(nextRevoked, rid)
		}
		sort.Strings(nextRevoked)
	}
	adoptID := strings.TrimSpace(adoptClusterID)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	if !hasCur {
		clusterID := adoptID
		if clusterID == "" {
			sum := sha256.Sum256(id.PublicKey)
			clusterID = "cls_" + hex.EncodeToString(sum[:8])
		}
		m := cluster.ClusterManifest{ClusterID: clusterID, Epoch: 1, UpdatedAt: nowStr, Hosts: nextHosts, RevokedHostIDs: nextRevoked}
		if err := m.SignWithRoot(id.PrivateKey); err != nil {
			return cluster.ClusterManifest{}, err
		}
		s.persistManifestLocked(m)
		return m, nil
	}
	if adoptID != "" && cur.ClusterID != adoptID && len(cur.Hosts) <= 1 {
		m := cluster.ClusterManifest{ClusterID: adoptID, Epoch: 1, UpdatedAt: nowStr, Hosts: nextHosts, RevokedHostIDs: nextRevoked}
		if err := m.SignWithRoot(id.PrivateKey); err != nil {
			return cluster.ClusterManifest{}, err
		}
		s.persistManifestLocked(m)
		return m, nil
	}
	if manifestHostsEqual(cur.Hosts, nextHosts) &&
		slices.Equal(cur.RevokedHostIDs, nextRevoked) &&
		strings.TrimSpace(cur.Signature) != "" {
		s.manifestState = &cur
		s.rebuildManifestTrustSnapshotLocked(&cur)
		return cur, nil
	}
	prevHash, err := cur.Hash()
	if err != nil {
		return cluster.ClusterManifest{}, err
	}
	next := cluster.ClusterManifest{ClusterID: cur.ClusterID, Epoch: cur.Epoch + 1, PrevHash: prevHash, UpdatedAt: nowStr, Hosts: nextHosts, RevokedHostIDs: nextRevoked}
	if err := next.SignWithRoot(id.PrivateKey); err != nil {
		return cluster.ClusterManifest{}, err
	}
	s.persistManifestLocked(next)
	return next, nil
}
func manifestHostsEqual(a, b []cluster.ManifestHost) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].HostID != b[i].HostID ||
			a[i].Name != b[i].Name ||
			a[i].OS != b[i].OS ||
			a[i].Arch != b[i].Arch ||
			a[i].Priority != b[i].Priority ||
			a[i].URL != b[i].URL ||
			a[i].PubKey != b[i].PubKey ||
			!slices.Equal(a[i].Addresses, b[i].Addresses) {
			return false
		}
	}
	return true
}
func (s *HTTPServer) persistManifestLocked(m cluster.ClusterManifest) {
	cp := m
	if s.manifestState = &cp; s.hub != nil && s.hub.Store() != nil {
		if raw, err := json.Marshal(m); err == nil {
			_ = s.hub.Store().SetMeta(clusterManifestMetaKey, string(raw))
		}
	}
	s.rebuildManifestTrustSnapshotLocked(&cp)
	if s.hub != nil {
		for _, rid := range m.RevokedHostIDs {
			if pid, err := mesh.ParsePeerID(rid); err == nil {
				s.hub.RevokeMeshPeer(pid)
			} else if rawKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rid)); err == nil && len(rawKey) == 32 {
				var pid mesh.PeerID
				copy(pid[:], rawKey)
				if !pid.IsZero() {
					s.hub.RevokeMeshPeer(pid)
				}
			}
		}
	}
}

type httpManifestTrustSnapshot struct {
	trusted map[mesh.PeerID]struct{}
	revoked map[mesh.PeerID]struct{}
}

func buildHTTPManifestTrustSnapshot(m *cluster.ClusterManifest) *httpManifestTrustSnapshot {
	snap := &httpManifestTrustSnapshot{}
	if m == nil {
		return snap
	}
	if len(m.RevokedHostIDs) > 0 {
		snap.revoked = make(map[mesh.PeerID]struct{}, len(m.RevokedHostIDs))
	}
	revokedHostIDs := make(map[string]struct{}, len(m.RevokedHostIDs))
	for _, raw := range m.RevokedHostIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		revokedHostIDs[id] = struct{}{}
		if pid, err := mesh.ParsePeerID(id); err == nil && !pid.IsZero() {
			if snap.revoked == nil {
				snap.revoked = make(map[mesh.PeerID]struct{})
			}
			snap.revoked[pid] = struct{}{}
		} else if rawKey, err := base64.StdEncoding.DecodeString(id); err == nil && len(rawKey) == len(mesh.ZeroPeerID) {
			var pid mesh.PeerID
			copy(pid[:], rawKey)
			if !pid.IsZero() {
				if snap.revoked == nil {
					snap.revoked = make(map[mesh.PeerID]struct{})
				}
				snap.revoked[pid] = struct{}{}
			}
		}
	}
	if len(m.Hosts) > 0 {
		snap.trusted = make(map[mesh.PeerID]struct{}, len(m.Hosts))
	}
	for _, host := range m.Hosts {
		pk := strings.TrimSpace(host.PubKey)
		if pk == "" {
			continue
		}
		rawKey, err := base64.StdEncoding.DecodeString(pk)
		if err != nil || len(rawKey) != len(mesh.ZeroPeerID) {
			continue
		}
		var pid mesh.PeerID
		copy(pid[:], rawKey)
		if pid.IsZero() {
			continue
		}
		if _, isRev := revokedHostIDs[strings.TrimSpace(host.HostID)]; isRev {
			if snap.revoked == nil {
				snap.revoked = make(map[mesh.PeerID]struct{})
			}
			snap.revoked[pid] = struct{}{}
			continue
		}
		if _, isRev := snap.revoked[pid]; !isRev {
			snap.trusted[pid] = struct{}{}
		}
	}
	return snap
}

func (s *HTTPServer) rebuildManifestTrustSnapshotLocked(m *cluster.ClusterManifest) *httpManifestTrustSnapshot {
	snap := buildHTTPManifestTrustSnapshot(m)
	s.manifestTrustSnap.Store(snap)
	return snap
}

func (s *HTTPServer) loadManifestTrustSnapshot() *httpManifestTrustSnapshot {
	if snap := s.manifestTrustSnap.Load(); snap != nil {
		return snap
	}
	s.clusterMu.Lock()
	defer s.clusterMu.Unlock()
	if snap := s.manifestTrustSnap.Load(); snap != nil {
		return snap
	}
	var m *cluster.ClusterManifest
	if s.manifestState != nil {
		cp := *s.manifestState
		m = &cp
	} else if s.hub != nil && s.hub.Store() != nil {
		if raw := strings.TrimSpace(s.hub.Store().GetMeta(clusterManifestMetaKey)); raw != "" {
			var parsed cluster.ClusterManifest
			if json.Unmarshal([]byte(raw), &parsed) == nil && parsed.ClusterID != "" {
				m = &parsed
			}
		}
	}
	return s.rebuildManifestTrustSnapshotLocked(m)
}

func (s *HTTPServer) isMeshPeerTrustedLocal(peer mesh.PeerID) bool {
	if s == nil || peer.IsZero() {
		return false
	}
	if s.isMeshPeerRevoked(peer) {
		return false
	}
	if idx := s.loadAuthTokenIndex(); idx != nil {
		if _, ok := idx.trustedPeers[peer]; ok {
			return true
		}
	}
	if s.hasDynamicTokens.Load() {
		if _, ok := s.dynamicTrustedPeers.Load(peer); ok {
			return true
		}
	}
	if pm := s.peerMeshTrustSnap.Load(); pm != nil {
		if _, ok := (*pm)[peer]; ok {
			return true
		}
	}
	if snap := s.loadManifestTrustSnapshot(); snap != nil {
		if _, ok := snap.trusted[peer]; ok {
			return true
		}
	}
	if s.hub == nil {
		if _, ok := s.findConfiguredPeerByMeshID(peer); ok {
			return true
		}
	}
	return false
}
func (s *HTTPServer) isMeshPeerTrusted(peer mesh.PeerID) bool {
	if s == nil || peer.IsZero() {
		return false
	}
	if s.isMeshPeerRevoked(peer) {
		return false
	}
	if s.hub != nil {
		return s.hub.IsMeshPeerTrusted(peer)
	}
	return s.isMeshPeerTrustedLocal(peer)
}
func (s *HTTPServer) isMeshPeerRevoked(peer mesh.PeerID) bool {
	if s == nil || peer.IsZero() {
		return false
	}
	if snap := s.loadManifestTrustSnapshot(); snap != nil {
		if _, revoked := snap.revoked[peer]; revoked {
			return true
		}
	}
	return false
}
func (s *HTTPServer) handleClusterManifest(w http.ResponseWriter, _ *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	m, err := s.clusterManifest()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, m)
}
func doPeerJSONGet(ctx context.Context, cli *http.Client, targetURL, token string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		return resp.StatusCode, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}
func (s *HTTPServer) fetchPeerJoinArtifacts(ctx context.Context, peerCfg config.SyncPeerConfig, rejectIncompatible bool) (config.PortableBundle, *cluster.ClusterManifest, *protocol.ServerInfo, protocol.VersionCompatResult, *http.Client, string, string, func(), error) {
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peerCfg, 15*time.Second)
	if err != nil {
		return config.PortableBundle{}, nil, nil, protocol.VersionCompatResult{Status: protocol.CompatCompatible}, nil, "", "", func() {}, err
	}
	var remoteMeta *protocol.ServerInfo
	var info protocol.ServerInfo
	if _, metaErr := doPeerJSONGet(ctx, cli, base+"/api/meta", tok, &info); metaErr == nil && (info.Version != "" || info.MinPeerVersion != "") {
		remoteMeta = &info
	}
	localVer := s.updateManager().CurrentVersion()
	compat := protocol.VersionCompatResult{Status: protocol.CompatCompatible}
	if remoteMeta != nil {
		if compat = protocol.EvaluatePeerCompat(remoteMeta.Version, remoteMeta.MinPeerVersion, localVer, protocol.MinPeerVersion); compat.Status == protocol.CompatIncompatible {
			if rejectIncompatible {
				cleanup()
				msg := fmt.Sprintf("peer version %s is incompatible with local peer compatibility requirement >= %s", remoteMeta.Version, compat.RequiredVersion)
				if compat.Reason == protocol.ErrCodeLocalVersionTooOld {
					msg = fmt.Sprintf("local version %s is too old for peer %s (requires >= %s)", localVer, remoteMeta.Version, compat.RequiredVersion)
				}
				return config.PortableBundle{}, nil, remoteMeta, compat, nil, "", "", func() {}, &protocol.UpgradeError{Code: compat.Reason, Message: msg, MinVersion: compat.RequiredVersion, CurrentVersion: localVer, ServerVersion: remoteMeta.Version}
			}
			return config.PortableBundle{SourceHost: strings.TrimSpace(remoteMeta.HostID)}, nil, remoteMeta, compat, cli, base, tok, cleanup, nil
		}
	}
	var bundle config.PortableBundle
	if _, err := doPeerJSONGet(ctx, cli, base+"/api/sync/portable", tok, &bundle); err != nil {
		cleanup()
		return config.PortableBundle{}, nil, remoteMeta, compat, nil, "", "", func() {}, fmt.Errorf("fetch remote portable bundle: %w", err)
	}
	var remoteManifest *cluster.ClusterManifest
	var m cluster.ClusterManifest
	if status, merr := doPeerJSONGet(ctx, cli, base+"/api/cluster/manifest", tok, &m); merr == nil && m.ClusterID != "" {
		if strings.TrimSpace(m.Signature) != "" {
			if verr := m.VerifyRootSignature(""); verr != nil {
				cleanup()
				return config.PortableBundle{}, nil, remoteMeta, compat, nil, "", "", func() {}, fmt.Errorf("invalid remote cluster manifest signature: %w", verr)
			}
		}
		remoteManifest = &m
	} else if merr != nil && status != http.StatusNotFound {
	}
	return bundle, remoteManifest, remoteMeta, compat, cli, base, tok, cleanup, nil
}
func derivePeerHostID(reqID, sourceHost, rawURL string, remoteManifest *cluster.ClusterManifest) string {
	if id := strings.TrimSpace(reqID); id != "" {
		return id
	}
	if id := strings.TrimSpace(sourceHost); id != "" {
		return id
	}
	if remoteManifest != nil {
		for _, h := range remoteManifest.Hosts {
			if id := strings.TrimSpace(h.HostID); id != "" {
				return id
			}
		}
	}
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	return "peer"
}
func (s *HTTPServer) handleClusterJoinPreview(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		PeerURL   string `json:"peerUrl"`
		PeerToken string `json:"peerToken"`
		PeerID    string `json:"peerId"`
		PeerLabel string `json:"peerLabel"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	peerURL := strings.TrimSpace(body.PeerURL)
	if peerURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "peerUrl is required"})
		return
	}
	cleanPeerURL, peerTok := splitPeerURLAndToken(peerURL, body.PeerToken)
	peerCfg := config.SyncPeerConfig{ID: strings.TrimSpace(body.PeerID), Label: strings.TrimSpace(body.PeerLabel), URL: cleanPeerURL, Token: peerTok}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	bundle, remoteManifest, remoteMeta, compat, _, _, _, cleanup, err := s.fetchPeerJoinArtifacts(ctx, peerCfg, false)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	cleanup()
	localCfg := s.hub.ConfigSnapshotForJoin()
	plan := syncer.BuildJoinMergePlan(localCfg, bundle, s.selfHostID())
	remoteHostID := derivePeerHostID(body.PeerID, bundle.SourceHost, cleanPeerURL, remoteManifest)
	if plan.RemoteHostID == "" {
		plan.RemoteHostID = remoteHostID
	}
	var remoteVer, remoteMinPeer string
	if remoteMeta != nil {
		remoteVer = strings.TrimSpace(remoteMeta.Version)
		remoteMinPeer = strings.TrimSpace(remoteMeta.MinPeerVersion)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dryRun": true, "remoteHostId": remoteHostID, "remoteVersion": remoteVer, "remoteMinPeerVersion": remoteMinPeer, "compatStatus": compat.Status, "compatReason": compat.Reason, "requiredVersion": compat.RequiredVersion, "plan": plan, "remoteManifest": remoteManifest})
}
func isValidJoinBotID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'; !ok {
			return false
		}
	}
	return true
}
func (s *HTTPServer) handleClusterJoin(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		PeerURL            string                             `json:"peerUrl"`
		PeerToken          string                             `json:"peerToken"`
		PeerID             string                             `json:"peerId"`
		PeerLabel          string                             `json:"peerLabel"`
		Priority           int                                `json:"priority"`
		BotResolutions     map[string]syncer.ResolutionChoice `json:"botResolutions"`
		ProjectResolutions map[string]syncer.ResolutionChoice `json:"projectResolutions"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	peerURL := strings.TrimSpace(body.PeerURL)
	if peerURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "peerUrl is required"})
		return
	}
	cleanPeerURL, peerTok := splitPeerURLAndToken(peerURL, body.PeerToken)
	peerCfg := config.SyncPeerConfig{ID: strings.TrimSpace(body.PeerID), Label: strings.TrimSpace(body.PeerLabel), URL: cleanPeerURL, Token: peerTok, Priority: body.Priority}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	remoteBundle, remoteManifest, remoteMeta, compatRes, cli, base, tok, cleanup, err := s.fetchPeerJoinArtifacts(ctx, peerCfg, false)
	if err != nil {
		var ue *protocol.UpgradeError
		if errors.As(err, &ue) && ue != nil {
			writeJSON(w, http.StatusUpgradeRequired, protocol.WriteErrorPayload(err))
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	defer cleanup()
	localVer := s.updateManager().CurrentVersion()
	var remoteVer, remoteMinPeer string
	var remoteProto int
	var remoteCaps []string
	if remoteMeta != nil {
		remoteVer = strings.TrimSpace(remoteMeta.Version)
		remoteMinPeer = strings.TrimSpace(remoteMeta.MinPeerVersion)
		remoteProto = remoteMeta.ProtocolVersion
		remoteCaps = remoteMeta.Capabilities
	}
	joinCompatReport := compat.Evaluate(
		compat.EndpointDescriptor{
			App:             compat.AppPebble,
			Version:         localVer,
			MinVersion:      protocol.MinPeerVersion,
			ProtocolVersion: protocol.CurrentProtocol,
			MinProtocol:     protocol.MinClientProtocol,
		},
		compat.EndpointDescriptor{
			App:             compat.AppPebble,
			Version:         remoteVer,
			MinVersion:      remoteMinPeer,
			ProtocolVersion: remoteProto,
			Capabilities:    remoteCaps,
		},
		nil,
	)
	degradedJoin := compatRes.Status == protocol.CompatIncompatible ||
		joinCompatReport.Status == compat.StatusDegraded ||
		joinCompatReport.Severity == compat.SeverityWarning
	localCfg := s.hub.ConfigSnapshotForJoin()
	plan := syncer.BuildJoinMergePlan(localCfg, remoteBundle, s.selfHostID())
	type renameOp struct {
		oldID,
		newID string
	}
	var botRenames []renameOp
	var projRenames []renameOp
	remoteProjRewrite := make(map[string]string)
	applyOpts := config.PortableApplyOptions{SkipBots: make(map[string]bool), ForceRemoteBots: make(map[string]bool), MergeBots: make(map[string]bool), SkipProjects: make(map[string]bool)}
	for _, item := range plan.Bots {
		if item.Classification != syncer.BotPlanCollision {
			continue
		}
		choice := body.BotResolutions[item.BotID]
		strategy := strings.ToLower(strings.TrimSpace(choice.Strategy))
		if strategy == "" {
			strategy = item.DefaultStrategy
		}
		switch strategy {
		case syncer.BotStrategyKeepRemote:
			applyOpts.ForceRemoteBots[item.BotID] = true
		case syncer.BotStrategyMerge:
			applyOpts.MergeBots[item.BotID] = true
		case syncer.BotStrategyKeepLocal:
			applyOpts.SkipBots[item.BotID] = true
		case syncer.BotStrategyRenameLocal:
			newID := strings.TrimSpace(choice.NewID)
			if newID == "" {
				newID = item.SuggestedRenameID
			}
			if newID == "" || newID == item.BotID || !isValidJoinBotID(newID) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid newId %q for bot %q", newID, item.BotID)})
				return
			}
			if _, exists := s.hub.GetBot(newID); exists {
				writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("bot %q already exists", newID)})
				return
			}
			botRenames = append(botRenames, renameOp{oldID: item.BotID, newID: newID})
			applyOpts.ForceRemoteBots[item.BotID] = true
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unsupported bot resolution strategy %q for bot %q", strategy, item.BotID)})
			return
		}
	}
	for _, item := range plan.Projects {
		switch item.Classification {
		case syncer.ProjectPlanIDCollisionDiffRepo:
			choice := body.ProjectResolutions[item.ProjectID]
			strategy := strings.ToLower(strings.TrimSpace(choice.Strategy))
			if strategy == "" {
				strategy = item.DefaultStrategy
			}
			switch strategy {
			case syncer.ProjectStrategyKeepLocal, syncer.ProjectStrategySkip:
				applyOpts.SkipProjects[item.RemoteProjectID] = true
			case syncer.ProjectStrategyRenameLocal:
				newID := strings.TrimSpace(choice.NewID)
				if newID == "" {
					newID = item.SuggestedRenameID
				}
				if err := project.ValidateProjectID(newID); err != nil || newID == item.LocalProjectID {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid newId %q for project %q", newID, item.LocalProjectID)})
					return
				}
				projRenames = append(projRenames, renameOp{oldID: item.LocalProjectID, newID: newID})
			case syncer.ProjectStrategyRenameRemote:
				newID := strings.TrimSpace(choice.NewID)
				if newID == "" {
					newID = item.SuggestedRenameID
				}
				if err := project.ValidateProjectID(newID); err != nil || newID == item.RemoteProjectID {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid newId %q for remote project %q", newID, item.RemoteProjectID)})
					return
				}
				remoteProjRewrite[item.RemoteProjectID] = newID
			default:
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unsupported project resolution strategy %q for project %q", strategy, item.ProjectID)})
				return
			}
		case syncer.ProjectPlanSameRepoDiffID:
			choice, ok := body.ProjectResolutions[item.RemoteProjectID]
			if !ok {
				choice = body.ProjectResolutions[item.LocalProjectID]
			}
			strategy := strings.ToLower(strings.TrimSpace(choice.Strategy))
			if strategy == "" {
				strategy = item.DefaultStrategy
			}
			switch strategy {
			case syncer.ProjectStrategyUnifyRemote:
				projRenames = append(projRenames, renameOp{oldID: item.LocalProjectID, newID: item.RemoteProjectID})
			case syncer.ProjectStrategyUnifyLocal:
				remoteProjRewrite[item.RemoteProjectID] = item.LocalProjectID
			case syncer.ProjectStrategySkip:
				applyOpts.SkipProjects[item.RemoteProjectID] = true
			default:
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unsupported project resolution strategy %q for project %q", strategy, item.ProjectID)})
				return
			}
		}
	}
	for _, op := range botRenames {
		if err := s.hub.RenameLocalBotForJoin(op.oldID, op.newID); err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
	}
	for _, op := range projRenames {
		if err := s.hub.RenameLocalProjectForJoin(op.oldID, op.newID); err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
	}
	applyBundle := remoteBundle
	if len(remoteProjRewrite) > 0 && len(applyBundle.Projects) > 0 {
		rewritten := config.CloneProjects(applyBundle.Projects)
		for i := range rewritten {
			if nextID, ok := remoteProjRewrite[rewritten[i].ID]; ok {
				rewritten[i].ID = nextID
			}
		}
		applyBundle.Projects = rewritten
	}
	applyRes, cfgSnap, err := s.hub.ApplyPortableBundleWithOptions(applyBundle, applyOpts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if applyRes.Changed {
		s.invalidatePortableExportCache()
	}
	if err := syncer.RebuildWorkspaceGlue(cfgSnap); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	remoteHostID := derivePeerHostID(body.PeerID, remoteBundle.SourceHost, cleanPeerURL, remoteManifest)
	if peerCfg.ID = remoteHostID; peerCfg.Label == "" {
		if peerCfg.Label = remoteHostID; remoteManifest != nil {
			for _, h := range remoteManifest.Hosts {
				if h.HostID == remoteHostID && strings.TrimSpace(h.Name) != "" {
					peerCfg.Label = h.Name
					break
				}
			}
		}
	}
	if peerCfg.Priority <= 0 {
		if peerCfg.Priority = 10; remoteManifest != nil {
			for _, h := range remoteManifest.Hosts {
				if h.HostID == remoteHostID && h.Priority > 0 {
					peerCfg.Priority = h.Priority
					break
				}
			}
		}
	}
	if err := s.hub.UpsertClusterPeer(peerCfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	svc := s.syncService()
	var pullSum, pushSum syncer.SyncSummary
	var syncWarnings []string
	if degradedJoin {
		// Cross-version degraded pairing: keep the peer paired even if older sync endpoints are unavailable,
		// and surface any pull/push failures as concrete syncWarnings instead of swallowing them.
		if ps, pErr := svc.PullFromPeerWithOptions(ctx, cli, base, tok, syncer.PullOptions{SkipPortable: true}); pErr == nil {
			pullSum = ps
		} else {
			syncWarnings = append(syncWarnings, fmt.Sprintf("pull sync degraded: %v", pErr))
		}
		if ps, pErr := svc.PushToPeer(ctx, cli, base, tok); pErr == nil {
			pushSum = ps
		} else {
			syncWarnings = append(syncWarnings, fmt.Sprintf("push sync degraded: %v", pErr))
		}
	} else {
		var pullErr, pushErr error
		pullSum, pullErr = svc.PullFromPeerWithOptions(ctx, cli, base, tok, syncer.PullOptions{SkipPortable: true})
		if pullErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("join pull sync failed: %v", pullErr)})
			return
		}
		pushSum, pushErr = svc.PushToPeer(ctx, cli, base, tok)
		if pushErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("join push sync failed: %v", pushErr)})
			return
		}
	}
	_, _ = s.syncPeerProjectMirrors(ctx, peerCfg)
	var adoptClusterID string
	var extraHost *cluster.ManifestHost
	if remoteManifest != nil {
		adoptClusterID = remoteManifest.ClusterID
		for i := range remoteManifest.Hosts {
			if remoteManifest.Hosts[i].HostID == remoteHostID {
				cp := remoteManifest.Hosts[i]
				cp.URL = sanitizePeerPublicURL(cleanPeerURL)
				extraHost = &cp
				break
			}
		}
	}
	manifest, merr := s.syncClusterManifest(adoptClusterID, extraHost, "")
	if merr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": merr.Error()})
		return
	}
	var remoteMeshStatus struct {
		MeshID string `json:"meshId"`
	}
	if _, rerr := doPeerJSONGet(ctx, cli, base+"/api/mesh/status", tok, &remoteMeshStatus); rerr == nil && strings.TrimSpace(remoteMeshStatus.MeshID) != "" {
		_, _ = s.hub.SetGenesisMeshID(remoteMeshStatus.MeshID)
	}
	s.ensureAutoSyncLoop()
	s.fleetRuntime().InvalidateStatus()
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{"joinedHostId": remoteHostID, "clusterId": manifest.ClusterID, "epoch": manifest.Epoch})
	totalMsgs := pullSum.MessagesSynced + pushSum.MessagesSynced
	totalFiles := pullSum.FilesSynced + pushSum.FilesSynced
	if totalConflicts := len(pullSum.Conflicts) + len(pushSum.Conflicts); totalMsgs > 0 || totalFiles > 0 || totalConflicts > 0 {
		s.hub.BroadcastEvent("sync_merged", "", map[string]any{"messagesSynced": totalMsgs, "filesSynced": totalFiles, "conflicts": totalConflicts})
		if totalConflicts > 0 {
			s.hub.SyncSystemAlerts()
		}
	}
	peerResp := peerCfg
	peerResp.Token = ""
	peerResp.URL = sanitizePeerPublicURL(peerCfg.URL)
	if joinCompatReport.Status != "" && joinCompatReport.Status != compat.StatusCompatible {
		w.Header().Set(compat.HeaderCompatStatus, string(joinCompatReport.Status))
	}
	respPayload := map[string]any{
		"ok":              true,
		"degraded":        degradedJoin,
		"compatStatus":    compatRes.Status,
		"compatReason":    compatRes.Reason,
		"requiredVersion": compatRes.RequiredVersion,
		"compat":          joinCompatReport,
		"peer":            peerResp,
		"plan":            plan,
		"applied":         applyRes,
		"pull":            pullSum,
		"push":            pushSum,
		"manifest":        manifest,
	}
	if len(syncWarnings) > 0 {
		respPayload["syncWarnings"] = syncWarnings
	}
	writeJSON(w, http.StatusOK, respPayload)
}
func (s *HTTPServer) syncConfiguredPeers(ctx context.Context, direction string) (summaries []syncer.SyncSummary, syncedPeers int, totalMsgs int, totalFiles int, totalConflicts int) {
	if s.hub == nil || s.hub.Config() == nil {
		return nil, 0, 0, 0, 0
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return nil, 0, 0, 0, 0
	}
	svc := s.syncService()
	incompatible := s.incompatiblePeerIDs(peers)
	var (
		mu            sync.Mutex
		wg            sync.WaitGroup
		sem           = make(chan struct{}, fastPeerSyncMaxConcurrency)
		broadcastMsgs int
		routineDelta  int
		sessionDelta  int
	)
	for _, p := range peers {
		if ctx.Err() != nil {
			break
		}
		if incompatible[p.ID] {
			continue
		}
		peer := p
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() {
				<-sem
				wg.Done()
			}()
			pctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, 20*time.Second)
			if err != nil {
				cancel()
				return
			}
			var (
				localMu        sync.Mutex
				localSums      []syncer.SyncSummary
				localMsgs      int
				localBcastMsgs int
				localRoutines  int
				localSessions  int
				localFiles     int
				localConflicts int
				peerOK         bool
			)
			// Run Mesh sync first so HTTP syncer knows whether Mesh already
			// reconciled messages and media blobs (single division of labor).
			// When Mesh is unavailable or fails, HTTP falls back to full sync.
			meshSynced := false
			if s.hub.MeshSync() != nil {
				if pid, ok := s.resolvePeerMeshID(pctx, peer); ok {
					if mres, merr := s.syncPeerViaMesh(pctx, peer.ID, pid); merr == nil {
						meshSynced = true
						localMu.Lock()
						peerOK = true
						localMsgs += mres.ReplayedMessages
						localFiles += mres.MediaBlobsMaterialized
						localMu.Unlock()
					}
				}
			}
			httpOpts := syncer.SyncOptions{
				SkipMedia:    meshSynced,
				SkipMessages: meshSynced,
			}
			var peerWG sync.WaitGroup
			peerWG.Add(1)
			go func() {
				defer peerWG.Done()
				if sums, serr := svc.SyncWithPeerWithOptions(pctx, cli, base, tok, direction, httpOpts); serr == nil && len(sums) > 0 {
					localMu.Lock()
					peerOK = true
					for _, sum := range sums {
						localSums = append(localSums, sum)
						localMsgs += sum.MessagesSynced
						if sum.Direction == "pull" {
							localBcastMsgs += sum.MessagesSynced
							localRoutines += sum.RoutineRunsSynced + sum.RoutineAcksSynced
							localSessions += sum.SessionsSynced
						}
						localFiles += sum.FilesSynced
						localConflicts += len(sum.Conflicts)
					}
					localMu.Unlock()
				}
			}()
			peerWG.Add(1)
			go func() {
				defer peerWG.Done()
				if s.syncPeerVault(pctx, cli, base, tok, direction, peer.ID) {
					localMu.Lock()
					peerOK = true
					localMu.Unlock()
				}
			}()
			peerWG.Add(1)
			go func() {
				defer peerWG.Done()
				_, _ = s.syncPeerProjectMirrorsWithClient(pctx, peer, cli, base, tok)
			}()
			peerWG.Wait()
			cleanup()
			cancel()
			mu.Lock()
			if peerOK {
				syncedPeers++
			}
			summaries = append(summaries, localSums...)
			totalMsgs += localMsgs
			broadcastMsgs += localBcastMsgs
			routineDelta += localRoutines
			sessionDelta += localSessions
			totalFiles += localFiles
			totalConflicts += localConflicts
			mu.Unlock()
		}()
	}
	wg.Wait()
	if syncedPeers > 0 && s.hub != nil {
		s.hub.SignalClusterReconciled()
	}
	if routineDelta > 0 || sessionDelta > 0 {
		s.hub.InvalidateBotStatusCache("")
		if routineDelta > 0 {
			for _, b := range s.hub.Bots() {
				s.hub.BroadcastLocalSSE("routine_updated", b.ID, map[string]any{"botId": b.ID, "synced": true})
			}
		}
		if sessionDelta > 0 {
			if sts, err := s.hub.Status(""); err == nil {
				for _, st := range sts {
					s.hub.BroadcastLocalSSE("bot_status", st.ID, st)
				}
			}
		}
	}
	if broadcastMsgs > 0 || totalFiles > 0 || totalConflicts > 0 {
		s.hub.BroadcastLocalSSE("sync_merged", "", map[string]any{"messagesSynced": broadcastMsgs, "filesSynced": totalFiles, "conflicts": totalConflicts})
		if totalConflicts > 0 {
			s.hub.SyncSystemAlerts()
		}
	}
	return summaries, syncedPeers, totalMsgs, totalFiles, totalConflicts
}
func (s *HTTPServer) handleSyncNow(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		Direction string `json:"direction"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	direction := strings.ToLower(strings.TrimSpace(body.Direction))
	if direction == "" {
		direction = "pull"
	}
	switch direction {
	case "pull", "push", "both":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid direction (expected pull, push, or both)"})
		return
	}
	if len(s.configuredPeerHosts()) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "direction": direction, "syncedPeers": 0})
		return
	}
	summaries, syncedPeers, _, _, _ := s.syncConfiguredPeers(r.Context(), direction)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "direction": direction, "syncedPeers": syncedPeers, "summaries": summaries})
}
