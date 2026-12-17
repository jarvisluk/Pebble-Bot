package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/mesh"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
	"bot-hub/internal/update"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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
	UpdateState         string                  `json:"updateState,omitempty"`
	SelfBundleSupported bool                    `json:"selfBundleSupported,omitempty"`
	CompatStatus        string                  `json:"compatStatus,omitempty"`
	CompatReason        string                  `json:"compatReason,omitempty"`
	RequiredVersion     string                  `json:"requiredVersion,omitempty"`
	Priority            int                     `json:"priority"`
	Rank                int                     `json:"rank"`
	IsSelf              bool                    `json:"isSelf"`
	RoleState           cluster.RoleState       `json:"roleState"`
	Online              bool                    `json:"online"`
	LastSyncAt          string                  `json:"lastSyncAt,omitempty"`
	AllowPeerView       bool                    `json:"allowPeerView"`
	AllowPeerControl    bool                    `json:"allowPeerControl"`
	AllowPeerIntranet   bool                    `json:"allowPeerIntranet"`
	PriorityTier        string                  `json:"priorityTier,omitempty"`
	PriorityWeight      int                     `json:"priorityWeight,omitempty"`
	OnBattery           bool                    `json:"onBattery,omitempty"`
	ActiveTaskCount     int                     `json:"activeTaskCount,omitempty"`
	Harnesses           []string                `json:"harnesses,omitempty"`
	InstalledBins       []string                `json:"installedBins,omitempty"`
	Workspaces          []cluster.PeerWorkspace `json:"workspaces,omitempty"`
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
	now := time.Now()
	s.fleetWakeMu.Lock()
	if !s.fleetLastWake.IsZero() && now.Sub(s.fleetLastWake) < 200*time.Millisecond {
		s.fleetWakeMu.Unlock()
		return
	}
	s.fleetLastWake = now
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
		if strings.HasPrefix(strings.ToLower(cleanURL), "mesh://") {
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
func (s *HTTPServer) attachMeshPeerLifecycleHooks(mn *mesh.Node) {
	if s == nil || mn == nil {
		return
	}
	mn.SetOnPeerConnected(s.onMeshPeerConnected)
}
func (s *HTTPServer) onMeshPeerConnected(pid mesh.PeerID, remote net.Addr) {
	if s == nil || s.hub == nil || pid.IsZero() {
		return
	}
	peerCfg, ok := s.findConfiguredPeerByMeshID(pid)
	if !ok {
		return
	}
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
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && mesh.IsPrivateOrLoopbackIP(ip) {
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
	curClass := tunnel.ClassifyMeshRemoteAddr(curRemote)
	aliveDirectLAN := curRemote != nil && (curClass == tunnel.ClassLAN || curClass == tunnel.ClassLoopback)
	aliveDirectLANStillValid := aliveDirectLAN && remoteAddrIPInList(curRemote, discovered.Addrs)
	if aliveDirectLANStillValid {
		mn.AddPeerHint(pid, discovered.Addrs...)
	} else {
		mn.AddPeer(pid, discovered.Addrs...)
	}
	s.fleetObsMu.Lock()
	obs := s.fleetPeerObs[peerCfg.ID]
	s.fleetObsMu.Unlock()
	needsDirectUpgrade := curRemote != nil && !aliveDirectLAN
	if !obs.Online || (addrChanged && !aliveDirectLANStillValid) {
		s.peerPool().evictMeshPeer(pid)
		s.wakeFleetHeartbeat()
	}
	if needsDirectUpgrade {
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.evaluateFleetOwnership(ctx)
		case <-wakeCh:
			t := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			s.evaluateFleetOwnership(ctx)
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
	selfBundleSupported bool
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
	workspaces      []cluster.PeerWorkspace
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
			UpdateState         string                  `json:"updateState"`
			SelfBundleSupported bool                    `json:"selfBundleSupported"`
			IsSelf              bool                    `json:"isSelf"`
			Online              bool                    `json:"online"`
			AllowPeerView       *bool                   `json:"allowPeerView"`
			AllowPeerControl    *bool                   `json:"allowPeerControl"`
			AllowPeerIntranet   *bool                   `json:"allowPeerIntranet"`
			PriorityTier        string                  `json:"priorityTier"`
			PriorityWeight      int                     `json:"priorityWeight"`
			OnBattery           bool                    `json:"onBattery"`
			ActiveTaskCount     int                     `json:"activeTaskCount"`
			Harnesses           []string                `json:"harnesses"`
			InstalledBins       []string                `json:"installedBins"`
			Workspaces          []cluster.PeerWorkspace `json:"workspaces"`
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
			Harnesses         []string `json:"harnesses"`
			InstalledBins     []string `json:"installedBins"`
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
		obs := cluster.PeerObservation{HostID: p.ID, Priority: p.Priority, Online: pr.online, RoleState: pr.roleState, ActiveHostID: pr.activeHostID, ActiveHostOnline: pr.activeHostOnline, Version: pr.version, Commit: pr.commit, OS: pr.os, Arch: pr.arch, InstallKind: pr.installKind, MinPeerVersion: pr.minPeerVersion, UpdateState: pr.updateState, SelfBundleSupported: pr.selfBundleSupported, AllowPeerView: pr.allowPeerView, AllowPeerControl: pr.allowPeerControl, AllowPeerIntranet: pr.allowPeerIntranet, PriorityTier: pr.priorityTier, PriorityWeight: pr.priorityWeight, OnBattery: pr.onBattery, ActiveTaskCount: pr.activeTaskCount, Harnesses: append([]string(nil), pr.harnesses...), InstalledBins: append([]string(nil), pr.installedBins...), Workspaces: append([]cluster.PeerWorkspace(nil), pr.workspaces...)}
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
			obs.Harnesses = append([]string(nil), prev.Harnesses...)
			obs.InstalledBins = append([]string(nil), prev.InstalledBins...)
			obs.Workspaces = append([]cluster.PeerWorkspace(nil), prev.Workspaces...)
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
			s.hub.SetPeerProjectWorkspaces(p.ID, peerName, obs.Online, obs.Workspaces)
			cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(p.URL))
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cleanURL)), "mesh://") {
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
				syncEnabled := ws.SyncEnabled == nil || *ws.SyncEnabled
				isGit := strings.TrimSpace(ws.DefaultBranch) != "" || strings.TrimSpace(ws.CurrentBranch) != "" || strings.TrimSpace(ws.ProjectID) != ""
				workspaces = append(workspaces, execplane.WorkspaceCap{ID: ws.ID, Name: ws.Name, Path: ws.Path, ProjectID: ws.ProjectID, IsGit: isGit, SyncEnabled: syncEnabled})
			}
			hasDesktop := !isClientOnly && (obs.AllowPeerControl == nil || *obs.AllowPeerControl)
			s.hub.SetDeviceMeshCapability(p.ID, execplane.PeerCapability{
				PeerID:         p.ID,
				Name:           peerName,
				IsLocal:        false,
				Online:         obs.Online,
				PriorityTier:   tier,
				PriorityWeight: weight,
				OnBattery:      obs.OnBattery,
				ActiveTasks:    obs.ActiveTaskCount,
				Harnesses:      harnesses,
				InstalledBins:  append([]string(nil), obs.InstalledBins...),
				Workspaces:     workspaces,
				HasDesktop:     hasDesktop,
				HasShell:       !isClientOnly,
				HasAgent:       !isClientOnly,
			})
		}
	}
	s.fleetObsMu.Lock()
	s.fleetPeerObs = nextObs
	s.fleetObsMu.Unlock()
	rt.Evaluate(selfHostID, selfPriority, obsSlice, now, fleetFailoverGrace)
	for _, rp := range recoveredPeers {
		s.triggerPeerReconnectSync(rp)
	}
	s.maybeAutoFollowPeerUpdate(ctx, filtered, nextObs)
}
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
	selfVer := mgr.CurrentVersion()
	selfTarget := mgr.InstallTarget()
	var (
		bestPeer   config.SyncPeerConfig
		bestObs    cluster.PeerObservation
		bestNative bool
		foundBest  bool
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
		nativeMatch := obs.SelfBundleSupported && canPeerServeNative(obs, runtime.GOOS, runtime.GOARCH, selfTarget.Kind)
		if mgr.IsPeerVersionSkipped(candV.Normalized) {
			if !nativeMatch || mgr.IsPeerVersionPermanentlyFailed(candV.Normalized) {
				continue
			}
			mgr.ClearPeerFailure(candV.Normalized)
		}
		if !foundBest {
			bestPeer, bestObs, bestNative, foundBest = p, obs, nativeMatch, true
			continue
		}
		bestV, _ := update.ParseVersion(bestObs.Version)
		if (nativeMatch && !bestNative) || (nativeMatch == bestNative && update.Compare(candV, bestV) > 0) {
			bestPeer, bestObs, bestNative = p, obs, nativeMatch
		}
	}
	if !foundBest {
		return
	}
	log.Printf("[update] mesh auto-follow selected peer=%s version=%s native=%v (self=%s)", bestPeer.ID, bestObs.Version, bestNative, selfVer)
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
func (s *HTTPServer) handleClusterStatus(w http.ResponseWriter, r *http.Request) {
	selfHostID := s.selfHostID()
	hostDisplay, _ := os.Hostname()
	if hostDisplay = strings.TrimSpace(hostDisplay); hostDisplay == "" {
		hostDisplay = selfHostID
	}
	rt := s.fleetRuntime()
	roleState, activeHostID, lastMergeSummary, lastMergedAt := rt.Snapshot()
	if activeHostID == "" {
		activeHostID = selfHostID
	}
	selfPriority := 10
	if s.hub != nil {
		selfPriority, _, _, _ = s.hub.ClusterSyncSnapshot()
	}
	botsByDevice := make(map[string][]clusterBotBadge)
	if s.hub != nil {
		if bots, err := s.hub.Status(""); err == nil {
			for _, b := range bots {
				if !b.Busy {
					continue
				}
				target := strings.TrimSpace(b.DesktopTarget)
				if target == "" || target == "local" {
					target = selfHostID
				}
				botsByDevice[target] = append(botsByDevice[target], clusterBotBadge{ID: b.ID, Name: b.Name, Avatar: b.Avatar, Color: b.Color})
			}
		}
	}
	syncSt := syncer.SyncStatus{}
	if s.hub != nil && s.hub.Config() != nil {
		syncSt = s.syncService().Status()
	}
	lastSyncAt := ""
	if syncSt.LastSync != nil {
		lastSyncAt = syncSt.LastSync.CompletedAt
	}
	updStatus := s.updateManager().Status()
	selfVersion := updStatus.CurrentVersion
	if selfVersion == "" {
		selfVersion = protocol.AppVersion
	}
	var selfNodeSettings struct {
		PriorityTier   string
		PriorityWeight int
	}
	if s.hub != nil {
		ns := s.hub.NodeSettings()
		selfNodeSettings.PriorityTier = ns.PriorityTier
		selfNodeSettings.PriorityWeight = ns.PriorityWeight
	}
	localCap, capsByPeerID, extraMeshCaps := s.collectPeerCapsForStatus(r.Context())
	hosts := []clusterHostView{{HostID: selfHostID, Name: hostDisplay, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: selfVersion, Commit: protocol.BuildCommit, InstallKind: updStatus.InstallKind, MinPeerVersion: protocol.MinPeerVersion, UpdateState: updStatus.State, SelfBundleSupported: updStatus.SelfUpdateSupported, CompatStatus: protocol.CompatCompatible, Priority: selfPriority, IsSelf: true, RoleState: roleState, Online: true, LastSyncAt: lastSyncAt, AllowPeerView: s.peerDesktopViewAllowed(), AllowPeerControl: s.peerDesktopControlAllowed(), AllowPeerIntranet: s.peerIntranetAllowed(), PriorityTier: selfNodeSettings.PriorityTier, PriorityWeight: selfNodeSettings.PriorityWeight, OnBattery: localCap.OnBattery, ActiveTaskCount: localCap.ActiveTasks, Harnesses: localCap.ReadyHarnesses(), InstalledBins: append([]string(nil), localCap.InstalledBins...), Workspaces: s.hub.SnapshotLocalProjectWorkspaces(r.Context()), ActiveBots: botsByDevice[selfHostID]}}
	s.fleetObsMu.Lock()
	peerObsSnap := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		peerObsSnap[k] = v
	}
	s.fleetObsMu.Unlock()
	peerIDs := make(map[string]bool)
	for _, p := range s.configuredPeerHosts() {
		if p.ID == "" || p.ID == selfHostID {
			continue
		}
		peerIDs[p.ID] = true
		label := strings.TrimSpace(p.Label)
		if label == "" {
			label = p.ID
		}
		pState := cluster.RoleStandby
		if activeHostID == p.ID {
			pState = cluster.RoleActive
		}
		obs := peerObsSnap[p.ID]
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
		hosts = append(hosts, clusterHostView{HostID: p.ID, Name: label, OS: obs.OS, Arch: obs.Arch, Version: obs.Version, Commit: obs.Commit, InstallKind: obs.InstallKind, MinPeerVersion: obs.MinPeerVersion, UpdateState: obs.UpdateState, SelfBundleSupported: obs.SelfBundleSupported, CompatStatus: obs.CompatStatus, CompatReason: obs.CompatReason, RequiredVersion: obs.RequiredVersion, Priority: p.Priority, IsSelf: false, RoleState: pState, Online: obs.Online, LastSyncAt: lastSyncAt, AllowPeerView: peerAllowView, AllowPeerControl: peerAllowControl, AllowPeerIntranet: peerAllowIntranet, PriorityTier: obs.PriorityTier, PriorityWeight: obs.PriorityWeight, OnBattery: obs.OnBattery, ActiveTaskCount: obs.ActiveTaskCount, Harnesses: append([]string(nil), obs.Harnesses...), InstalledBins: append([]string(nil), obs.InstalledBins...), Workspaces: append([]cluster.PeerWorkspace(nil), obs.Workspaces...), ActiveBots: botsByDevice["host:"+p.ID]})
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
	nodesOut := make([]clusterNodeView, 0)
	for _, n := range s.nodes().List() {
		if peerIDs[n.ID] {
			continue
		}
		wsList := make([]any, 0, len(n.Workspaces))
		for _, ws := range n.Workspaces {
			wsList = append(wsList, ws)
		}
		nodesOut = append(nodesOut, clusterNodeView{ID: n.ID, Name: n.Name, OS: n.OS, Arch: n.Arch, Version: n.Version, InstallKind: n.InstallKind, SelfUpdateSupported: n.SelfUpdateSupported, UpdateState: n.UpdateState, CompatStatus: n.CompatStatus, CompatReason: n.CompatReason, RequiredVersion: n.RequiredVersion, Online: n.Connected, PriorityTier: n.PriorityTier, PriorityWeight: n.PriorityWeight, ActiveTaskCount: n.ActiveTaskCount, OnBattery: n.OnBattery, RTTMs: n.RTTMs, Permissions: n.Permissions, Workspaces: wsList, MaxPermissionMode: n.MaxPermissionMode, ActiveBots: botsByDevice[n.ID]})
	}
	mobiles := make([]clusterMobileView, 0)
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
	}
	var conflicts []state.SyncConflict
	if s.hub != nil && s.hub.Store() != nil {
		conflicts, _ = s.hub.Store().ListSyncConflicts(false)
	}
	if conflicts == nil {
		conflicts = []state.SyncConflict{}
	}
	meshPeers, schedSnap := s.buildMeshPeersView(selfHostID, hosts, nodesOut, localCap, capsByPeerID, extraMeshCaps, botsByDevice)
	s.annotateMeshPeersClientDevice(r, meshPeers)
	deviceOrder := schedSnap.DeviceOrder
	if deviceOrder == nil {
		deviceOrder = []string{}
	}
	onDemandDevices := schedSnap.OnDemandDevices
	if onDemandDevices == nil {
		onDemandDevices = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"selfHostId": selfHostID, "activeHostId": activeHostID, "roleState": roleState, "version": selfVersion, "minPeerVersion": protocol.MinPeerVersion, "minNodeVersion": protocol.MinNodeVersion, "minClientVersion": protocol.MinClientVersion, "offline": roleState == cluster.RoleOfflineLocal, "hosts": hosts, "nodes": nodesOut, "peers": meshPeers, "deviceOrder": deviceOrder, "onDemandDevices": onDemandDevices, "deviceOrderUpdatedAt": schedSnap.UpdatedAt, "mobileClients": mobiles, "conflicts": conflicts, "lastSync": syncSt.LastSync, "lastMergeSummary": lastMergeSummary, "lastMergedAt": lastMergedAt, "mesh": s.meshStatus()})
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
	targetID := strings.TrimSpace(body.HostID)
	if targetID == s.selfHostID() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot remove the current local host"})
		return
	}
	authCtx := withOwnerAuthPIN(r.Context(), r.Header.Get(ownerAuthPINHeader))
	if err := s.verifyHostOwnerAuth(authCtx, fmt.Sprintf("Remove cluster host %s", targetID)); err != nil {
		writeOwnerAuthError(w, err)
		return
	}
	if err := s.hub.RemoveClusterHost(targetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_, _ = s.syncClusterManifest("", nil, targetID)
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{"removedHostId": targetID})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removedHostId": targetID})
}
func (s *HTTPServer) handleClusterYield(w http.ResponseWriter, _ *http.Request) {
	rt := s.fleetRuntime()
	rt.Yield(fleetYieldDuration, time.Now())
	if s.hub != nil {
		s.hub.BroadcastEvent("cluster_handback", "", map[string]any{"fromHostId": s.selfHostID(), "reason": "yield", "at": time.Now().UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleSyncConflictsList(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Store() == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	includeResolved := r.URL.Query().Get("all") == "1"
	includeDiff := r.URL.Query().Get("diff") == "1" || strings.EqualFold(r.URL.Query().Get("diff"), "true")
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
	s.hub.BroadcastEvent("sync_conflict_resolved", "", resolved)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "conflict": resolved})
}

const clusterManifestMetaKey = "cluster_manifest_v1"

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
	if reflect.DeepEqual(cur.Hosts, nextHosts) &&
		reflect.DeepEqual(cur.RevokedHostIDs, nextRevoked) &&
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
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Hostname() != "" {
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
	remoteBundle, remoteManifest, _, _, cli, base, tok, cleanup, err := s.fetchPeerJoinArtifacts(ctx, peerCfg, true)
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
	pullSum, pullErr := svc.PullFromPeerWithOptions(ctx, cli, base, tok, syncer.PullOptions{SkipPortable: true})
	if pullErr != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("join pull sync failed: %v", pullErr)})
		return
	}
	pushSum, pushErr := svc.PushToPeer(ctx, cli, base, tok)
	if pushErr != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("join push sync failed: %v", pushErr)})
		return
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
	s.ensureAutoSyncLoop()
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{"joinedHostId": remoteHostID, "clusterId": manifest.ClusterID, "epoch": manifest.Epoch})
	totalMsgs := pullSum.MessagesSynced + pushSum.MessagesSynced
	totalFiles := pullSum.FilesSynced + pushSum.FilesSynced
	if totalConflicts := len(pullSum.Conflicts) + len(pushSum.Conflicts); totalMsgs > 0 || totalFiles > 0 || totalConflicts > 0 {
		s.hub.BroadcastEvent("sync_merged", "", map[string]any{"messagesSynced": totalMsgs, "filesSynced": totalFiles, "conflicts": totalConflicts})
	}
	peerResp := peerCfg
	peerResp.Token = ""
	peerResp.URL = sanitizePeerPublicURL(peerCfg.URL)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "peer": peerResp, "plan": plan, "applied": applyRes, "pull": pullSum, "push": pushSum, "manifest": manifest})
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
	s.fleetObsMu.Lock()
	obsSnap := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		obsSnap[k] = v
	}
	s.fleetObsMu.Unlock()
	var (
		mu            sync.Mutex
		wg            sync.WaitGroup
		sem           = make(chan struct{}, fastPeerSyncMaxConcurrency)
		broadcastMsgs int
		routineDelta  int
	)
	for _, p := range peers {
		if ctx.Err() != nil {
			break
		}
		if obs, ok := obsSnap[p.ID]; ok && obs.Incompatible {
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
				localFiles     int
				localConflicts int
				peerOK         bool
			)
			var peerWG sync.WaitGroup
			if s.hub.MeshSync() != nil {
				peerWG.Add(1)
				go func() {
					defer peerWG.Done()
					if pid, ok := s.resolvePeerMeshID(pctx, peer); ok {
						if mres, merr := s.syncPeerViaMesh(pctx, peer.ID, pid); merr == nil {
							localMu.Lock()
							peerOK = true
							localMsgs += mres.ReplayedMessages
							localFiles += mres.MediaBlobsMaterialized
							localMu.Unlock()
						}
					}
				}()
			}
			peerWG.Add(1)
			go func() {
				defer peerWG.Done()
				if direction == "pull" || direction == "both" {
					if sum, serr := svc.PullFromPeer(pctx, cli, base, tok); serr == nil {
						localMu.Lock()
						peerOK = true
						localSums = append(localSums, sum)
						localMsgs += sum.MessagesSynced
						localBcastMsgs += sum.MessagesSynced
						localRoutines += sum.RoutineRunsSynced + sum.RoutineAcksSynced
						localFiles += sum.FilesSynced
						localConflicts += len(sum.Conflicts)
						localMu.Unlock()
					}
				}
				if direction == "push" || direction == "both" {
					if sum, serr := svc.PushToPeer(pctx, cli, base, tok); serr == nil {
						localMu.Lock()
						peerOK = true
						localSums = append(localSums, sum)
						localMsgs += sum.MessagesSynced
						localFiles += sum.FilesSynced
						localConflicts += len(sum.Conflicts)
						localMu.Unlock()
					}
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
			totalFiles += localFiles
			totalConflicts += localConflicts
			mu.Unlock()
		}()
	}
	wg.Wait()
	if routineDelta > 0 {
		s.hub.InvalidateBotStatusCache("")
		for _, b := range s.hub.Bots() {
			s.hub.BroadcastLocalSSE("routine_updated", b.ID, map[string]any{"botId": b.ID, "synced": true})
		}
	}
	if broadcastMsgs > 0 || totalFiles > 0 || totalConflicts > 0 {
		s.hub.BroadcastLocalSSE("sync_merged", "", map[string]any{"messagesSynced": broadcastMsgs, "filesSynced": totalFiles, "conflicts": totalConflicts})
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
