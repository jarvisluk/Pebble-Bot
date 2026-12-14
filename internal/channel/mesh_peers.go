package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/execplane"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"net/http"
	"os"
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
	Harnesses           []string          `json:"harnesses,omitempty"`
	EmbeddingModels     []string          `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool              `json:"embeddingWarm,omitempty"`
	Permissions         []string          `json:"permissions,omitempty"`
	MaxPermissionMode   string            `json:"maxPermissionMode,omitempty"`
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
		key := strings.ToLower(strings.TrimSpace(c.PeerID))
		if key != "" {
			byID[key] = c
			extra = append(extra, c)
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

func permissionsForCap(c execplane.PeerCapability) []string {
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

func (s *HTTPServer) buildMeshPeersView(
	selfHostID string,
	hosts []clusterHostView,
	nodesOut []clusterNodeView,
	localCap execplane.PeerCapability,
	capsByPeerID map[string]execplane.PeerCapability,
	extraMeshCaps []execplane.PeerCapability,
	botsByDevice map[string][]clusterBotBadge,
) ([]meshPeerView, hub.MeshDeviceSchedule) {
	var sched hub.MeshDeviceSchedule
	if s.hub != nil {
		sched = s.hub.MeshDeviceScheduleSnapshot()
	}

	peers := make([]meshPeerView, 0, len(hosts)+len(nodesOut))
	seenKeys := make(map[string]bool, len(hosts)+len(nodesOut))
	nodeHarnesses := nodeReadyHarnesses(nodesOut, capsByPeerID)

	for _, h := range hosts {
		id := strings.TrimSpace(h.HostID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		seenKeys[key] = true

		view := meshPeerView{
			ID:                  id,
			Name:                strings.TrimSpace(h.Name),
			IsSelf:              h.IsSelf,
			Online:              h.Online,
			OS:                  h.OS,
			Arch:                h.Arch,
			Version:             h.Version,
			Commit:              h.Commit,
			InstallKind:         h.InstallKind,
			MinPeerVersion:      h.MinPeerVersion,
			UpdateState:         h.UpdateState,
			SelfBundleSupported: h.SelfBundleSupported,
			CompatStatus:        h.CompatStatus,
			CompatReason:        h.CompatReason,
			RequiredVersion:     h.RequiredVersion,
			PriorityTier:        h.PriorityTier,
			PriorityWeight:      h.PriorityWeight,
			OnBattery:           h.OnBattery,
			ActiveTaskCount:     h.ActiveTaskCount,
			AllowPeerView:       h.AllowPeerView,
			AllowPeerControl:    h.AllowPeerControl,
			AllowPeerIntranet:   h.AllowPeerIntranet,
			SourceKind:          "host",
			CanRemove:           !h.IsSelf,
			Harnesses:           append([]string(nil), h.Harnesses...),
			ActiveBots:          h.ActiveBots,
			LastSyncAt:          h.LastSyncAt,
		}
		if view.Name == "" {
			view.Name = id
		}
		if h.IsSelf {
			view.DesktopTarget = "local"
			view.Workspaces = workspaceCapsToAny(localCap.Workspaces)
			view.Permissions = permissionsForCap(localCap)
			if len(view.Harnesses) == 0 {
				view.Harnesses = localCap.ReadyHarnesses()
			}
			view.EmbeddingModels = append([]string(nil), localCap.EmbeddingModels...)
			view.EmbeddingWarm = localCap.EmbeddingWarm
			view.OnBattery = localCap.OnBattery
			view.ActiveTaskCount = localCap.ActiveTasks
		} else {
			view.DesktopTarget = "host:" + id
			if cap, ok := capsByPeerID[key]; ok {
				if len(view.Harnesses) == 0 {
					view.Harnesses = cap.ReadyHarnesses()
				}
				if len(view.EmbeddingModels) == 0 {
					view.EmbeddingModels = append([]string(nil), cap.EmbeddingModels...)
				}
				if cap.EmbeddingWarm {
					view.EmbeddingWarm = true
				}
				if len(view.Workspaces) == 0 {
					view.Workspaces = workspaceCapsToAny(cap.Workspaces)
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
		name := strings.TrimSpace(n.Name)
		if name == "" {
			name = id
		}
		hasDesk := hasPermission(n.Permissions, "desktop")
		var embedModels []string
		var embedWarm bool
		if cap, ok := capsByPeerID[key]; ok {
			embedModels = append([]string(nil), cap.EmbeddingModels...)
			embedWarm = cap.EmbeddingWarm
		}
		peers = append(peers, meshPeerView{
			ID:                id,
			Name:              name,
			IsSelf:            false,
			Online:            n.Online,
			OS:                n.OS,
			Arch:              n.Arch,
			Version:           n.Version,
			InstallKind:       n.InstallKind,
			UpdateState:       n.UpdateState,
			CompatStatus:      n.CompatStatus,
			CompatReason:      n.CompatReason,
			RequiredVersion:   n.RequiredVersion,
			PriorityTier:      n.PriorityTier,
			PriorityWeight:    n.PriorityWeight,
			OnBattery:         n.OnBattery,
			ActiveTaskCount:   n.ActiveTaskCount,
			RTTMs:             n.RTTMs,
			AllowPeerView:     hasDesk,
			AllowPeerControl:  hasDesk,
			AllowPeerIntranet: true,
			DesktopTarget:     id,
			SourceKind:        "node",
			CanRemove:         false,
			Workspaces:        n.Workspaces,
			Harnesses:         nodeHarnesses[n.ID],
			EmbeddingModels:   embedModels,
			EmbeddingWarm:     embedWarm,
			Permissions:       n.Permissions,
			MaxPermissionMode: n.MaxPermissionMode,
			ActiveBots:        n.ActiveBots,
		})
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
		peers = append(peers, meshPeerView{
			ID:               id,
			Name:             c.DisplayName(),
			IsSelf:           false,
			Online:           c.Online,
			PriorityTier:     c.PriorityTier,
			PriorityWeight:   c.PriorityWeight,
			OnBattery:        c.OnBattery,
			ActiveTaskCount:  c.ActiveTasks,
			RTTMs:            c.RTTMs,
			AllowPeerView:    c.HasDesktop,
			AllowPeerControl: c.HasDesktop,
			AllowPeerIntranet: true,
			DesktopTarget:    id,
			SourceKind:       "mesh",
			CanRemove:        false,
			Workspaces:       workspaceCapsToAny(c.Workspaces),
			Harnesses:        c.ReadyHarnesses(),
			EmbeddingModels:  append([]string(nil), c.EmbeddingModels...),
			EmbeddingWarm:    c.EmbeddingWarm,
			Permissions:      permissionsForCap(c),
			ActiveBots:       botsByDevice[id],
		})
	}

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
	for _, id := range sched.OnDemandDevices {
		key := strings.ToLower(strings.TrimSpace(id))
		if key == "" {
			continue
		}
		if key == "local" && selfHostID != "" {
			key = strings.ToLower(strings.TrimSpace(selfHostID))
		}
		onDemandSet[key] = true
	}

	for i := range peers {
		p := peers[i]
		key := strings.ToLower(strings.TrimSpace(p.ID))
		if strings.EqualFold(p.PriorityTier, protocol.PeerPriorityClientOnly) {
			p.ScheduleMode = protocol.PeerPriorityClientOnly
			p.PriorityTier = protocol.PeerPriorityClientOnly
			p.PriorityWeight = 0
		} else if onDemandSet[key] {
			p.ScheduleMode = protocol.PeerPriorityOnDemand
			p.PriorityTier = protocol.PeerPriorityOnDemand
			p.PriorityWeight = protocol.DefaultWeightOnDemand
		} else if idx, ok := orderRank[key]; ok {
			p.ScheduleMode = "auto"
			p.PriorityTier = protocol.PeerPriorityPrimary
			w := protocol.MaxPeerPriorityWeight - idx
			if w < protocol.DefaultWeightPrimary {
				w = protocol.DefaultWeightPrimary
			}
			p.PriorityWeight = w
		} else if strings.EqualFold(p.PriorityTier, protocol.PeerPriorityOnDemand) {
			p.ScheduleMode = protocol.PeerPriorityOnDemand
			p.PriorityTier = protocol.PeerPriorityOnDemand
			p.PriorityWeight = protocol.DefaultWeightOnDemand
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
		ba, bb := modeBucket(a.ScheduleMode), modeBucket(b.ScheduleMode)
		if ba != bb {
			return ba < bb
		}
		if a.ScheduleMode == "auto" {
			ra, oka := orderRank[strings.ToLower(a.ID)]
			rb, okb := orderRank[strings.ToLower(b.ID)]
			if oka != okb {
				return oka
			}
			if oka && ra != rb {
				return ra < rb
			}
			if a.PriorityWeight != b.PriorityWeight {
				return a.PriorityWeight > b.PriorityWeight
			}
			if a.IsSelf != b.IsSelf {
				return a.IsSelf
			}
			return strings.ToLower(a.ID) < strings.ToLower(b.ID)
		}
		if a.Online != b.Online {
			return a.Online
		}
		if a.IsSelf != b.IsSelf {
			return a.IsSelf
		}
		return strings.ToLower(a.ID) < strings.ToLower(b.ID)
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
	nonMobile := isNonMobileClient(r)
	sameHost := s.isSameHostInteractiveClient(r)
	clientHostID := strings.TrimSpace(r.Header.Get(headerClientHostID))
	clientNodeID := strings.TrimSpace(r.Header.Get(headerClientNodeID))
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
	if s.hub != nil {
		ns := s.hub.NodeSettings()
		selfTier = ns.PriorityTier
		selfWeight = ns.PriorityWeight
	}
	hosts := []clusterHostView{
		{
			HostID:           selfHostID,
			Name:             hostDisplay,
			IsSelf:           true,
			Online:           true,
			Version:          selfVersion,
			AllowPeerView:    s.peerDesktopViewAllowed(),
			AllowPeerControl: s.peerDesktopControlAllowed(),
			PriorityTier:     selfTier,
			PriorityWeight:   selfWeight,
		},
	}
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
		hosts = append(hosts, clusterHostView{
			HostID:         p.ID,
			Name:           p.Label,
			Online:         obs.Online,
			PriorityTier:   obs.PriorityTier,
			PriorityWeight: obs.PriorityWeight,
			Harnesses:      append([]string(nil), obs.Harnesses...),
		})
	}
	nodesOut := make([]clusterNodeView, 0)
	for _, n := range s.nodes().List() {
		if peerIDs[n.ID] {
			continue
		}
		nodesOut = append(nodesOut, clusterNodeView{
			ID:             n.ID,
			Name:           n.Name,
			Online:         n.Connected,
			PriorityTier:   n.PriorityTier,
			PriorityWeight: n.PriorityWeight,
			Permissions:    n.Permissions,
		})
	}
	localCap, capsByPeerID, extraMeshCaps := s.collectPeerCapsForStatus(ctx)
	peers, _ := s.buildMeshPeersView(selfHostID, hosts, nodesOut, localCap, capsByPeerID, extraMeshCaps, nil)
	return peers, capsByPeerID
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

	known := s.currentMeshPeersSnapshot(r.Context())
	clientOnlySet := make(map[string]bool)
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

	sched, err := s.hub.SetMeshDeviceSchedule(filteredOrder, filteredOnDemandPtr)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if len(filteredOrder) > 0 {
		_ = s.hub.ReorderClusterHosts(s.selfHostID(), filteredOrder)
	}
	deviceOrder := sched.DeviceOrder
	if deviceOrder == nil {
		deviceOrder = []string{}
	}
	onDemandDevices := sched.OnDemandDevices
	if onDemandDevices == nil {
		onDemandDevices = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"deviceOrder":     deviceOrder,
		"onDemandDevices": onDemandDevices,
		"updatedAt":       sched.UpdatedAt,
	})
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

	selfHostID := s.selfHostID()
	targetID := rawID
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
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"deviceOrder":     deviceOrder,
		"onDemandDevices": onDemandDevices,
		"updatedAt":       sched.UpdatedAt,
	})
}
