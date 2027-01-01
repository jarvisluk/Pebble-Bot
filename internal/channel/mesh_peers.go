package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"
)

type meshPeerView struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	IsSelf              bool              `json:"isSelf"`
	IsClientDevice      *bool             `json:"isClientDevice,omitempty"`
	Online              bool              `json:"online"`
	OS                  string            `json:"os,omitempty"`
	Arch                string            `json:"arch,omitempty"`
	Version             string            `json:"version,omitempty"`
	Commit              string            `json:"commit,omitempty"`
	InstallKind         string            `json:"installKind,omitempty"`
	MinPeerVersion      string            `json:"minPeerVersion,omitempty"`
	UpdateState         string            `json:"updateState,omitempty"`
	SelfBundleSupported bool              `json:"selfBundleSupported,omitempty"`
	CompatStatus        string            `json:"compatStatus,omitempty"`
	CompatReason        string            `json:"compatReason,omitempty"`
	RequiredVersion     string            `json:"requiredVersion,omitempty"`
	ScheduleMode        string            `json:"scheduleMode"`
	ScheduleRank        int               `json:"scheduleRank"`
	PriorityTier        string            `json:"priorityTier,omitempty"`
	PriorityWeight      int               `json:"priorityWeight,omitempty"`
	OnBattery           bool              `json:"onBattery,omitempty"`
	ActiveTaskCount     int               `json:"activeTaskCount,omitempty"`
	RTTMs               int               `json:"rttMs,omitempty"`
	AllowPeerView       bool              `json:"allowPeerView"`
	AllowPeerControl    bool              `json:"allowPeerControl"`
	AllowPeerIntranet   bool              `json:"allowPeerIntranet"`
	DesktopTarget       string            `json:"desktopTarget,omitempty"`
	SourceKind          string            `json:"sourceKind,omitempty"`
	CanRemove           bool              `json:"canRemove,omitempty"`
	Workspaces          []any             `json:"workspaces,omitempty"`
	RestrictWorkspaces  bool              `json:"restrictWorkspaces"`
	Harnesses           []string          `json:"harnesses,omitempty"`
	InstalledBins       []string          `json:"installedBins,omitempty"`
	EmbeddingModels      []string          `json:"embeddingModels,omitempty"`
	EmbeddingWarm        bool              `json:"embeddingWarm,omitempty"`
	ASRModels            []string          `json:"asrModels,omitempty"`
	ASRWarm              bool              `json:"asrWarm,omitempty"`
	CPUCores             int               `json:"cpuCores,omitempty"`
	MemoryGB             int               `json:"memoryGb,omitempty"`
	AvailableMemoryMB    int               `json:"availableMemoryMb,omitempty"`
	HasDiscreteGPU       bool              `json:"hasDiscreteGpu,omitempty"`
	GPUName              string            `json:"gpuName,omitempty"`
	GPUMemoryGB          int               `json:"gpuMemoryGb,omitempty"`
	ComputeScore         int               `json:"computeScore,omitempty"`
	SlotCap              int               `json:"slotCap,omitempty"`
	Load1m               float64           `json:"load1m,omitempty"`
	RecommendedModelHost bool              `json:"recommendedModelHost,omitempty"`
	Permissions          []string          `json:"permissions,omitempty"`
	MaxPermissionMode   string            `json:"maxPermissionMode,omitempty"`
	WebURL              string            `json:"webUrl,omitempty"`
	ActiveBots          []clusterBotBadge `json:"activeBots,omitempty"`
	LastSyncAt          string            `json:"lastSyncAt,omitempty"`
}

func (s *HTTPServer) collectPeerCapsForStatus(ctx context.Context) (execplane.PeerCapability, map[string]execplane.PeerCapability, []execplane.PeerCapability) {
	var localCap execplane.PeerCapability
	byID := make(map[string]execplane.PeerCapability)
	var extra []execplane.PeerCapability
	if s.hub == nil {
		return localCap, byID, extra
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	caps := s.hub.PeerCapabilities(pctx)
	for _, c := range caps {
		if c.IsLocal || strings.EqualFold(strings.TrimSpace(c.PeerID), "local") {
			localCap = c
			continue
		}
		if key := strings.ToLower(strings.TrimSpace(c.PeerID)); key != "" {
			byID[key], extra = c, append(extra, c)
		}
	}
	return localCap, byID, extra
}
func workspaceCapsToAny(ws []execplane.WorkspaceCap) []any {
	if len(ws) == 0 {
		return nil
	}
	out := make([]any, 0, len(ws))
	for _, item := range ws {
		out = append(out, item)
	}
	return out
}
func peerWorkspacesToAny(ws []cluster.PeerWorkspace) []any {
	if len(ws) == 0 {
		return nil
	}
	out := make([]any, 0, len(ws))
	for _, item := range ws {
		syncEnabled := strings.TrimSpace(item.ProjectID) != "" && (item.SyncEnabled == nil || *item.SyncEnabled)
		isGit := item.IsGit || strings.TrimSpace(item.DefaultBranch) != "" || strings.TrimSpace(item.CurrentBranch) != "" || strings.TrimSpace(item.ProjectID) != ""
		out = append(out, execplane.WorkspaceCap{
			ID:          item.ID,
			Name:        item.Name,
			Path:        item.Path,
			ProjectID:   item.ProjectID,
			IsGit:       isGit,
			SyncEnabled: syncEnabled,
		})
	}
	return out
}
func permissionsForCap(c execplane.PeerCapability) []string {
	if c.PermsKnown {
		return append([]string{}, c.Permissions...)
	}
	var out []string
	if c.HasAgent {
		out = append(out, "agent")
	}
	if c.HasShell {
		out = append(out, "exec")
	}
	if c.HasDesktop {
		out = append(out, "desktop")
	}
	if len(c.Workspaces) > 0 {
		out = append(out, "files")
	}
	return out
}
func hasPermission(perms []string, want string) bool {
	for _, p := range perms {
		if strings.EqualFold(strings.TrimSpace(p), want) {
			return true
		}
	}
	return false
}
func nodeReadyHarnesses(nodes []clusterNodeView, nodeByID map[string]execplane.PeerCapability) map[string][]string {
	out := make(map[string][]string, len(nodes))
	for _, n := range nodes {
		if cap, ok := nodeByID[strings.ToLower(strings.TrimSpace(n.ID))]; ok {
			out[n.ID] = cap.ReadyHarnesses()
		}
	}
	return out
}
func (s *HTTPServer) buildMeshPeersView(selfHostID string, hosts []clusterHostView, nodesOut []clusterNodeView, localCap execplane.PeerCapability, capsByPeerID map[string]execplane.PeerCapability, extraMeshCaps []execplane.PeerCapability, botsByDevice map[string][]clusterBotBadge) ([]meshPeerView, hub.MeshDeviceSchedule) {
	var sched hub.MeshDeviceSchedule
	if s.hub != nil {
		sched = s.hub.MeshDeviceScheduleSnapshot()
	}
	return s.buildMeshPeersViewWithSchedule(selfHostID, hosts, nodesOut, localCap, capsByPeerID, extraMeshCaps, botsByDevice, sched)
}

func (s *HTTPServer) buildMeshPeersViewWithSchedule(selfHostID string, hosts []clusterHostView, nodesOut []clusterNodeView, localCap execplane.PeerCapability, capsByPeerID map[string]execplane.PeerCapability, extraMeshCaps []execplane.PeerCapability, botsByDevice map[string][]clusterBotBadge, sched hub.MeshDeviceSchedule) ([]meshPeerView, hub.MeshDeviceSchedule) {
	peers, seenKeys, nodeHarnesses := make([]meshPeerView, 0, len(hosts)+len(nodesOut)), make(map[string]bool, len(hosts)+len(nodesOut)), nodeReadyHarnesses(nodesOut, capsByPeerID)
	hostSyncPriority := make(map[string]int, len(hosts))
	for _, h := range hosts {
		id := strings.TrimSpace(h.HostID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		seenKeys[key] = true
		if h.Priority > 0 {
			hostSyncPriority[key] = h.Priority
		}
		view := meshPeerView{ID: id, Name: strings.TrimSpace(h.Name), IsSelf: h.IsSelf, Online: h.Online, OS: h.OS, Arch: h.Arch, Version: h.Version, Commit: h.Commit, InstallKind: h.InstallKind, MinPeerVersion: h.MinPeerVersion, UpdateState: h.UpdateState, SelfBundleSupported: h.SelfBundleSupported, CompatStatus: h.CompatStatus, CompatReason: h.CompatReason, RequiredVersion: h.RequiredVersion, PriorityTier: h.PriorityTier, PriorityWeight: h.PriorityWeight, OnBattery: h.OnBattery, ActiveTaskCount: h.ActiveTaskCount, AllowPeerView: h.AllowPeerView, AllowPeerControl: h.AllowPeerControl, AllowPeerIntranet: h.AllowPeerIntranet, SourceKind: "host", CanRemove: !h.IsSelf, RestrictWorkspaces: h.RestrictWorkspaces, MaxPermissionMode: h.MaxPermissionMode, WebURL: h.WebURL, Harnesses: append([]string(nil), h.Harnesses...), ActiveBots: h.ActiveBots, LastSyncAt: h.LastSyncAt}
		if view.Name = cmp.Or(view.Name, id); h.IsSelf {
			view.DesktopTarget = "host:" + id
			view.Workspaces = workspaceCapsToAny(localCap.Workspaces)
			if len(view.Workspaces) == 0 && len(h.Workspaces) > 0 {
				view.Workspaces = peerWorkspacesToAny(h.Workspaces)
			}
			view.RestrictWorkspaces = h.RestrictWorkspaces || localCap.RestrictWorkspaces
			view.MaxPermissionMode = cmp.Or(view.MaxPermissionMode, localCap.MaxPermissionMode)
			if h.Permissions != nil {
				view.Permissions = append([]string{}, (*h.Permissions)...)
			} else if localCap.PermsKnown {
				view.Permissions = append([]string{}, localCap.Permissions...)
			} else {
				view.Permissions = permissionsForCap(localCap)
			}
			if len(view.Harnesses) == 0 {
				view.Harnesses = localCap.ReadyHarnesses()
			}
			view.EmbeddingModels, view.EmbeddingWarm, view.OnBattery, view.ActiveTaskCount = append([]string(nil), localCap.EmbeddingModels...), localCap.EmbeddingWarm, localCap.OnBattery, localCap.ActiveTasks
			view.ASRModels, view.ASRWarm = append([]string(nil), localCap.ASRModels...), localCap.ASRWarm
			view.CPUCores, view.MemoryGB, view.AvailableMemoryMB, view.HasDiscreteGPU, view.GPUName, view.GPUMemoryGB, view.ComputeScore = localCap.CPUCores, localCap.MemoryGB, localCap.AvailableMemoryMB, localCap.HasDiscreteGPU, localCap.GPUName, localCap.GPUMemoryGB, localCap.ComputeScore
			view.SlotCap, view.Load1m = localCap.SlotCap, localCap.Load1m
			view.InstalledBins = append([]string(nil), localCap.InstalledBins...)
		} else {
			view.DesktopTarget = "host:" + id
			if len(h.Workspaces) > 0 {
				view.Workspaces = peerWorkspacesToAny(h.Workspaces)
			}
			if h.Permissions != nil {
				view.Permissions = append([]string{}, (*h.Permissions)...)
			}
			if cap, ok := capsByPeerID[key]; ok {
				if len(view.Harnesses) == 0 {
					view.Harnesses = cap.ReadyHarnesses()
				}
				if len(view.EmbeddingModels) == 0 {
					view.EmbeddingModels = append([]string(nil), cap.EmbeddingModels...)
				}
				if len(view.InstalledBins) == 0 {
					view.InstalledBins = append([]string(nil), cap.InstalledBins...)
				}
				if cap.EmbeddingWarm {
					view.EmbeddingWarm = true
				}
				if len(view.ASRModels) == 0 {
					view.ASRModels = append([]string(nil), cap.ASRModels...)
				}
				if cap.ASRWarm {
					view.ASRWarm = true
				}
				if view.CPUCores == 0 {
					view.CPUCores = cap.CPUCores
				}
				if view.MemoryGB == 0 {
					view.MemoryGB = cap.MemoryGB
				}
				if view.AvailableMemoryMB == 0 {
					view.AvailableMemoryMB = cap.AvailableMemoryMB
				}
				if cap.HasDiscreteGPU {
					view.HasDiscreteGPU = true
				}
				if view.GPUName == "" {
					view.GPUName = cap.GPUName
				}
				if view.GPUMemoryGB == 0 {
					view.GPUMemoryGB = cap.GPUMemoryGB
				}
				if view.ComputeScore == 0 {
					view.ComputeScore = cap.ComputeScore
				}
				if view.SlotCap == 0 {
					view.SlotCap = cap.SlotCap
				}
				if view.Load1m == 0 {
					view.Load1m = cap.Load1m
				}
				if len(view.Workspaces) == 0 {
					view.Workspaces = workspaceCapsToAny(cap.Workspaces)
				}
				if h.Permissions == nil {
					if cap.PermsKnown {
						view.Permissions = append([]string{}, cap.Permissions...)
					} else if len(view.Permissions) == 0 {
						view.Permissions = permissionsForCap(cap)
					}
				}
				if view.MaxPermissionMode == "" {
					view.MaxPermissionMode = cap.MaxPermissionMode
				}
				if cap.RestrictWorkspaces {
					view.RestrictWorkspaces = true
				}
				if view.RTTMs == 0 {
					view.RTTMs = cap.RTTMs
				}
			}
		}
		peers = append(peers, view)
	}
	for _, n := range nodesOut {
		id := strings.TrimSpace(n.ID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if seenKeys[key] {
			continue
		}
		seenKeys[key] = true
		name, hasDesk := cmp.Or(strings.TrimSpace(n.Name), id), hasPermission(n.Permissions, "desktop")
		var embedModels []string
		var embedWarm bool
		if cap, ok := capsByPeerID[key]; ok {
			embedModels, embedWarm = append([]string(nil), cap.EmbeddingModels...), cap.EmbeddingWarm
		}
		peers = append(peers, meshPeerView{ID: id, Name: name, IsSelf: false, Online: n.Online, OS: n.OS, Arch: n.Arch, Version: n.Version, InstallKind: n.InstallKind, UpdateState: n.UpdateState, CompatStatus: n.CompatStatus, CompatReason: n.CompatReason, RequiredVersion: n.RequiredVersion, PriorityTier: n.PriorityTier, PriorityWeight: n.PriorityWeight, OnBattery: n.OnBattery, ActiveTaskCount: n.ActiveTaskCount, RTTMs: n.RTTMs, AllowPeerView: hasDesk, AllowPeerControl: hasDesk, AllowPeerIntranet: true, DesktopTarget: id, SourceKind: "node", CanRemove: false, Workspaces: n.Workspaces, RestrictWorkspaces: n.RestrictWorkspaces, Harnesses: nodeHarnesses[n.ID], EmbeddingModels: embedModels, EmbeddingWarm: embedWarm, Permissions: n.Permissions, MaxPermissionMode: n.MaxPermissionMode, ActiveBots: n.ActiveBots})
	}
	for _, c := range extraMeshCaps {
		id := strings.TrimSpace(c.PeerID)
		if id == "" || c.IsLocal {
			continue
		}
		key := strings.ToLower(id)
		if seenKeys[key] {
			continue
		}
		seenKeys[key] = true
		peers = append(peers, meshPeerView{ID: id, Name: c.DisplayName(), IsSelf: false, Online: c.Online, PriorityTier: c.PriorityTier, PriorityWeight: c.PriorityWeight, OnBattery: c.OnBattery, ActiveTaskCount: c.ActiveTasks, RTTMs: c.RTTMs, AllowPeerView: c.HasDesktop, AllowPeerControl: c.HasDesktop, AllowPeerIntranet: true, DesktopTarget: id, SourceKind: "mesh", CanRemove: false, Workspaces: workspaceCapsToAny(c.Workspaces), RestrictWorkspaces: c.RestrictWorkspaces, Harnesses: c.ReadyHarnesses(), InstalledBins: append([]string(nil), c.InstalledBins...), EmbeddingModels: append([]string(nil), c.EmbeddingModels...), EmbeddingWarm: c.EmbeddingWarm, Permissions: permissionsForCap(c), ActiveBots: botsByDevice[id]})
	}
	appendOfflineScheduled := func(ids []string) {
		for _, raw := range ids {
			id := strings.TrimSpace(raw)
			if id == "" || strings.EqualFold(id, "local") {
				continue
			}
			key := strings.ToLower(id)
			if seenKeys[key] {
				continue
			}
			seenKeys[key] = true
			peers = append(peers, meshPeerView{
				ID:         id,
				Name:       id,
				IsSelf:     false,
				Online:     false,
				SourceKind: "schedule",
				CanRemove:  true,
			})
		}
	}
	appendOfflineScheduled(sched.DeviceOrder)
	appendOfflineScheduled(sched.OnDemandDevices)
	orderRank := make(map[string]int, len(sched.DeviceOrder))
	for i, id := range sched.DeviceOrder {
		key := strings.ToLower(strings.TrimSpace(id))
		if key == "" {
			continue
		}
		if key == "local" && selfHostID != "" {
			key = strings.ToLower(strings.TrimSpace(selfHostID))
		}
		orderRank[key] = i
	}
	onDemandSet := make(map[string]bool, len(sched.OnDemandDevices))
	onDemandRank := make(map[string]int, len(sched.OnDemandDevices))
	for i, id := range sched.OnDemandDevices {
		key := strings.ToLower(strings.TrimSpace(id))
		if key == "" {
			continue
		}
		if key == "local" && selfHostID != "" {
			key = strings.ToLower(strings.TrimSpace(selfHostID))
		}
		onDemandSet[key] = true
		if _, exists := onDemandRank[key]; !exists {
			onDemandRank[key] = i
		}
	}
	for i := range peers {
		p := peers[i]
		if key := strings.ToLower(strings.TrimSpace(p.ID)); strings.EqualFold(p.PriorityTier, protocol.PeerPriorityClientOnly) {
			p.ScheduleMode, p.PriorityTier, p.PriorityWeight = protocol.PeerPriorityClientOnly, protocol.PeerPriorityClientOnly, 0
		} else if onDemandSet[key] {
			p.ScheduleMode, p.PriorityTier, p.PriorityWeight = protocol.PeerPriorityOnDemand, protocol.PeerPriorityOnDemand, protocol.DefaultWeightOnDemand
		} else if idx, ok := orderRank[key]; ok {
			p.ScheduleMode, p.PriorityTier = "auto", protocol.PeerPriorityPrimary
			w := protocol.MaxPeerPriorityWeight - idx
			if w < protocol.DefaultWeightPrimary {
				w = protocol.DefaultWeightPrimary
			}
			p.PriorityWeight = w
		} else if strings.EqualFold(p.PriorityTier, protocol.PeerPriorityOnDemand) {
			p.ScheduleMode, p.PriorityTier, p.PriorityWeight = protocol.PeerPriorityOnDemand, protocol.PeerPriorityOnDemand, protocol.DefaultWeightOnDemand
		} else {
			p.ScheduleMode = "auto"
			p.PriorityTier = protocol.EffectivePriorityTier(p.PriorityTier)
			p.PriorityWeight = protocol.EffectivePriorityWeight(p.PriorityTier, p.PriorityWeight)
		}
		peers[i] = p
	}
	modeBucket := func(mode string) int {
		switch mode {
		case "auto":
			return 0
		case protocol.PeerPriorityOnDemand:
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(peers, func(i, j int) bool {
		a, b := peers[i], peers[j]
		if ba, bb := modeBucket(a.ScheduleMode), modeBucket(b.ScheduleMode); ba != bb {
			return ba < bb
		}
		ka, kb := strings.ToLower(a.ID), strings.ToLower(b.ID)
		if a.ScheduleMode == "auto" {
			ra, oka := orderRank[ka]
			rb, okb := orderRank[kb]
			if oka != okb {
				return oka
			}
			if oka && ra != rb {
				return ra < rb
			}
			pa, okpa := hostSyncPriority[ka]
			pb, okpb := hostSyncPriority[kb]
			if okpa && okpb && pa != pb {
				return pa < pb
			}
			if a.PriorityWeight != b.PriorityWeight {
				return a.PriorityWeight > b.PriorityWeight
			}
			if a.IsSelf != b.IsSelf {
				return a.IsSelf
			}
			return ka < kb
		}
		if a.ScheduleMode == protocol.PeerPriorityOnDemand {
			ra, oka := onDemandRank[ka]
			rb, okb := onDemandRank[kb]
			if oka != okb {
				return oka
			}
			if oka && ra != rb {
				return ra < rb
			}
		}
		if a.IsSelf != b.IsSelf {
			return a.IsSelf
		}
		return ka < kb
	})
	rank := 1
	for i := range peers {
		if peers[i].ScheduleMode == "auto" {
			peers[i].ScheduleRank = rank
			rank++
		} else {
			peers[i].ScheduleRank = 0
		}
	}
	return peers, sched
}
func (s *HTTPServer) annotateMeshPeersClientDevice(r *http.Request, peers []meshPeerView) {
	if r == nil || len(peers) == 0 {
		return
	}
	nonMobile, sameHost, clientHostID, clientNodeID := isNonMobileClient(r), s.isSameHostInteractiveClient(r), strings.TrimSpace(r.Header.Get(headerClientHostID)), strings.TrimSpace(r.Header.Get(headerClientNodeID))
	for i := range peers {
		matched := false
		if nonMobile {
			if peers[i].IsSelf {
				matched = sameHost
			} else if clientHostID != "" && strings.EqualFold(peers[i].ID, clientHostID) {
				matched = true
			} else if clientNodeID != "" && strings.EqualFold(peers[i].ID, clientNodeID) {
				matched = true
			}
		}
		v := matched
		peers[i].IsClientDevice = &v
	}
}
func (s *HTTPServer) currentMeshPeersSnapshot(ctx context.Context) []meshPeerView {
	peers, _ := s.currentMeshPeersSnapshotWithCaps(ctx)
	return peers
}
func (s *HTTPServer) currentMeshPeersSnapshotWithCaps(ctx context.Context) ([]meshPeerView, map[string]execplane.PeerCapability) {
	peers, _, capsByPeerID, _ := s.currentMeshPeersSnapshotWithAllCaps(ctx)
	return peers, capsByPeerID
}
func (s *HTTPServer) currentMeshPeersSnapshotWithAllCaps(ctx context.Context) ([]meshPeerView, execplane.PeerCapability, map[string]execplane.PeerCapability, []execplane.PeerCapability) {
	selfHostID := s.selfHostID()
	hostDisplay, _ := osHostnameFallback(selfHostID)
	selfVersion := protocol.AppVersion
	if s.updateManager() != nil {
		if v := s.updateManager().CurrentVersion(); v != "" {
			selfVersion = v
		}
	}
	var selfTier string
	var selfWeight int
	var selfRestrictWS bool
	if s.hub != nil {
		ns := s.hub.NodeSettings()
		selfTier, selfWeight, selfRestrictWS = ns.PriorityTier, ns.PriorityWeight, ns.RestrictWorkspaces
	}
	hosts := []clusterHostView{{HostID: selfHostID, Name: hostDisplay, OS: runtime.GOOS, Arch: runtime.GOARCH, IsSelf: true, Online: true, Version: selfVersion, AllowPeerView: s.peerDesktopViewAllowed(), AllowPeerControl: s.peerDesktopControlAllowed(), PriorityTier: selfTier, PriorityWeight: selfWeight, RestrictWorkspaces: selfRestrictWS}}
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
		obs := peerObsSnap[p.ID]
		var peerPermsPtr *[]string
		if obs.PermsKnown {
			cp := append([]string{}, obs.Permissions...)
			peerPermsPtr = &cp
		}
		hosts = append(hosts, clusterHostView{HostID: p.ID, Name: p.Label, OS: obs.OS, Arch: obs.Arch, Online: obs.Online, PriorityTier: obs.PriorityTier, PriorityWeight: obs.PriorityWeight, Harnesses: append([]string(nil), obs.Harnesses...), Workspaces: append([]cluster.PeerWorkspace(nil), obs.Workspaces...), RestrictWorkspaces: obs.RestrictWorkspaces, Permissions: peerPermsPtr})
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
		nodesOut = append(nodesOut, clusterNodeView{ID: n.ID, Name: n.Name, OS: n.OS, Arch: n.Arch, Online: n.Connected, PriorityTier: n.PriorityTier, PriorityWeight: n.PriorityWeight, Permissions: n.Permissions, Workspaces: wsList, RestrictWorkspaces: n.RestrictWorkspaces})
	}
	localCap, capsByPeerID, extraMeshCaps := s.collectPeerCapsForStatus(ctx)
	peers, _ := s.buildMeshPeersView(selfHostID, hosts, nodesOut, localCap, capsByPeerID, extraMeshCaps, nil)
	return peers, localCap, capsByPeerID, extraMeshCaps
}
func osHostnameFallback(fallback string) (string, error) {
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h), nil
	}
	return fallback, nil
}
func (s *HTTPServer) handleMeshDevicesOrder(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		DeviceOrder     []string  `json:"deviceOrder"`
		OnDemandDevices *[]string `json:"onDemandDevices,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if len(body.DeviceOrder) == 0 && body.OnDemandDevices == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "deviceOrder or onDemandDevices is required"})
		return
	}
	known, clientOnlySet := s.currentMeshPeersSnapshot(r.Context()), make(map[string]bool)
	for _, p := range known {
		if p.ScheduleMode == protocol.PeerPriorityClientOnly {
			clientOnlySet[strings.ToLower(strings.TrimSpace(p.ID))] = true
		}
	}
	filterWritable := func(in []string) []string {
		out := make([]string, 0, len(in))
		for _, id := range in {
			if clientOnlySet[strings.ToLower(strings.TrimSpace(id))] {
				continue
			}
			out = append(out, id)
		}
		return out
	}
	filteredOrder := filterWritable(body.DeviceOrder)
	var filteredOnDemandPtr *[]string
	if body.OnDemandDevices != nil {
		f := filterWritable(*body.OnDemandDevices)
		filteredOnDemandPtr = &f
	}
	selfHostID := s.selfHostID()
	curSched := s.hub.MeshDeviceScheduleSnapshot()
	canonKey := func(raw string) string {
		id := strings.TrimSpace(raw)
		if strings.EqualFold(id, "local") && selfHostID != "" {
			id = selfHostID
		}
		return strings.ToLower(id)
	}
	seenInNext := make(map[string]bool, len(filteredOrder)+len(curSched.OnDemandDevices))
	for _, id := range filteredOrder {
		if k := canonKey(id); k != "" {
			seenInNext[k] = true
		}
	}
	effectiveOnDemand := curSched.OnDemandDevices
	if filteredOnDemandPtr != nil {
		effectiveOnDemand = *filteredOnDemandPtr
	}
	for _, id := range effectiveOnDemand {
		if k := canonKey(id); k != "" {
			seenInNext[k] = true
		}
	}
	for _, prevID := range curSched.DeviceOrder {
		if k := canonKey(prevID); k != "" && !seenInNext[k] && !clientOnlySet[k] {
			seenInNext[k] = true
			filteredOrder = append(filteredOrder, prevID)
		}
	}
	if filteredOnDemandPtr != nil {
		preserved := *filteredOnDemandPtr
		for _, prevID := range curSched.OnDemandDevices {
			if k := canonKey(prevID); k != "" && !seenInNext[k] && !clientOnlySet[k] {
				seenInNext[k] = true
				preserved = append(preserved, prevID)
			}
		}
		filteredOnDemandPtr = &preserved
	}
	sched, err := s.hub.SetMeshDeviceSchedule(filteredOrder, filteredOnDemandPtr)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if len(sched.DeviceOrder) > 0 {
		_ = s.hub.ReorderClusterHosts(selfHostID, sched.DeviceOrder)
	}
	deviceOrder := sched.DeviceOrder
	if deviceOrder == nil {
		deviceOrder = []string{}
	}
	onDemandDevices := sched.OnDemandDevices
	if onDemandDevices == nil {
		onDemandDevices = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deviceOrder": deviceOrder, "onDemandDevices": onDemandDevices, "updatedAt": sched.UpdatedAt})
}
func (s *HTTPServer) handleMeshDeviceSchedule(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	rawID := strings.TrimSpace(r.PathValue("id"))
	if rawID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "device id is required"})
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode != "auto" && mode != protocol.PeerPriorityOnDemand {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "mode must be auto or on_demand"})
		return
	}
	selfHostID, targetID := s.selfHostID(), rawID
	if strings.EqualFold(targetID, "local") && selfHostID != "" {
		targetID = selfHostID
	}
	known := s.currentMeshPeersSnapshot(r.Context())
	knownAuto := make([]string, 0, len(known))
	for _, p := range known {
		if strings.EqualFold(p.ID, targetID) && p.ScheduleMode == protocol.PeerPriorityClientOnly {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "client_only device cannot change schedule mode"})
			return
		}
		if p.ScheduleMode == "auto" {
			knownAuto = append(knownAuto, p.ID)
		}
	}
	sched, err := s.hub.SetPeerScheduleMode(targetID, mode, knownAuto)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if len(sched.DeviceOrder) > 0 {
		_ = s.hub.ReorderClusterHosts(selfHostID, sched.DeviceOrder)
	}
	deviceOrder := sched.DeviceOrder
	if deviceOrder == nil {
		deviceOrder = []string{}
	}
	onDemandDevices := sched.OnDemandDevices
	if onDemandDevices == nil {
		onDemandDevices = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deviceOrder": deviceOrder, "onDemandDevices": onDemandDevices, "updatedAt": sched.UpdatedAt})
}
