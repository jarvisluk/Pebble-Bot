package channel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
)

type clusterHostView struct {
	HostID           string            `json:"hostId"`
	Name             string            `json:"name"`
	OS               string            `json:"os,omitempty"`
	Arch             string            `json:"arch,omitempty"`
	Priority         int               `json:"priority"`
	Rank             int               `json:"rank"`
	IsSelf           bool              `json:"isSelf"`
	RoleState        cluster.RoleState `json:"roleState"`
	Online           bool              `json:"online"`
	LastSyncAt       string            `json:"lastSyncAt,omitempty"`
	AllowPeerView    bool              `json:"allowPeerView"`
	AllowPeerControl bool              `json:"allowPeerControl"`
	ActiveBots       []clusterBotBadge `json:"activeBots,omitempty"`
}

type clusterBotBadge struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	Color  string `json:"color,omitempty"`
	Task   string `json:"task,omitempty"`
}

type clusterNodeView struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	OS                string            `json:"os,omitempty"`
	Arch              string            `json:"arch,omitempty"`
	Online            bool              `json:"online"`
	Permissions       []string          `json:"permissions,omitempty"`
	Workspaces        []any             `json:"workspaces,omitempty"`
	MaxPermissionMode string            `json:"maxPermissionMode,omitempty"`
	ActiveBots        []clusterBotBadge `json:"activeBots,omitempty"`
}

type clusterMobileView struct {
	DeviceID       string `json:"deviceId"`
	Name           string `json:"name"`
	Platform       string `json:"platform"`
	ConnectedHost  string `json:"connectedHost,omitempty"`
	LastSeenAt     string `json:"lastSeenAt,omitempty"`
}

const (
	fleetHeartbeatInterval = 10 * time.Second
	fleetPeerProbeTimeout  = 3 * time.Second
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

func (s *HTTPServer) runFleetHeartbeatLoop(ctx context.Context) {
	if ctx == nil {
		return
	}
	if len(s.configuredPeerHosts()) > 0 {
		s.evaluateFleetOwnership(ctx)
	}
	ticker := time.NewTicker(fleetHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.evaluateFleetOwnership(ctx)
		}
	}
}

func (s *HTTPServer) probePeerClusterStatus(ctx context.Context, p config.SyncPeerConfig) (online bool, roleState cluster.RoleState, activeHostID string, activeHostOnline bool) {
	pctx, cancel := context.WithTimeout(ctx, fleetPeerProbeTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, p, fleetPeerProbeTimeout)
	if err != nil {
		return false, "", "", false
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, base+"/api/cluster/status", nil)
	if err != nil {
		return false, "", "", false
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return false, "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, "", "", false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, "", "", false
	}
	var payload struct {
		ActiveHostID string            `json:"activeHostId"`
		RoleState    cluster.RoleState `json:"roleState"`
		Hosts        []struct {
			HostID string `json:"hostId"`
			Online bool   `json:"online"`
		} `json:"hosts"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return true, "", "", false
	}
	activeID := strings.TrimSpace(payload.ActiveHostID)
	role := cluster.RoleState(strings.TrimSpace(string(payload.RoleState)))
	activeOnline := false
	if activeID != "" {
		for _, h := range payload.Hosts {
			if strings.TrimSpace(h.HostID) == activeID && h.Online {
				activeOnline = true
				break
			}
		}
		if !activeOnline && activeID == p.ID && role == cluster.RoleActive {
			activeOnline = true
		}
	}
	return true, role, activeID, activeOnline
}

// evaluateFleetOwnership probes configured Host Group peers, records real peer
// reachability, and applies cluster.FleetRuntime.Evaluate.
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

	now := time.Now()
	s.fleetObsMu.Lock()
	prevObs := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		prevObs[k] = v
	}
	s.fleetObsMu.Unlock()

	nextObs := make(map[string]cluster.PeerObservation, len(filtered))
	obsSlice := make([]cluster.PeerObservation, 0, len(filtered))
	for _, p := range filtered {
		if ctx.Err() != nil {
			return
		}
		online, peerRole, peerActive, peerActiveOnline := s.probePeerClusterStatus(ctx, p)
		obs := cluster.PeerObservation{
			HostID:           p.ID,
			Priority:         p.Priority,
			Online:           online,
			RoleState:        peerRole,
			ActiveHostID:     peerActive,
			ActiveHostOnline: peerActiveOnline,
		}
		if online {
			obs.LastSeenAt = now
		} else if prev, ok := prevObs[p.ID]; ok {
			obs.LastSeenAt = prev.LastSeenAt
		}
		nextObs[p.ID] = obs
		obsSlice = append(obsSlice, obs)
	}

	s.fleetObsMu.Lock()
	s.fleetPeerObs = nextObs
	s.fleetObsMu.Unlock()

	rt.Evaluate(selfHostID, selfPriority, obsSlice, now, fleetFailoverGrace)
}

func (s *HTTPServer) handleClusterStatus(w http.ResponseWriter, r *http.Request) {
	selfHostID := s.selfHostID()
	hostDisplay, _ := os.Hostname()
	hostDisplay = strings.TrimSpace(hostDisplay)
	if hostDisplay == "" {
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

	// Build active bot badges per target device.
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
				botsByDevice[target] = append(botsByDevice[target], clusterBotBadge{
					ID:     b.ID,
					Name:   b.Name,
					Avatar: b.Avatar,
					Color:  b.Color,
				})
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

	hosts := []clusterHostView{
		{
			HostID:           selfHostID,
			Name:             hostDisplay,
			OS:               runtime.GOOS,
			Arch:             runtime.GOARCH,
			Priority:         selfPriority,
			IsSelf:           true,
			RoleState:        roleState,
			Online:           true,
			LastSyncAt:       lastSyncAt,
			AllowPeerView:    s.peerDesktopViewAllowed(),
			AllowPeerControl: s.peerDesktopControlAllowed(),
			ActiveBots:       botsByDevice[selfHostID],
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
		label := strings.TrimSpace(p.Label)
		if label == "" {
			label = p.ID
		}
		pState := cluster.RoleStandby
		if activeHostID == p.ID {
			pState = cluster.RoleActive
		}
		peerOnline := false
		if obs, ok := peerObsSnap[p.ID]; ok {
			peerOnline = obs.Online
		}
		hosts = append(hosts, clusterHostView{
			HostID:           p.ID,
			Name:             label,
			Priority:         p.Priority,
			IsSelf:           false,
			RoleState:        pState,
			Online:           peerOnline,
			LastSyncAt:       lastSyncAt,
			AllowPeerView:    true,
			AllowPeerControl: true,
			ActiveBots:       botsByDevice["host:"+p.ID],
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

	nodesOut := make([]clusterNodeView, 0)
	for _, n := range s.nodes().List() {
		if peerIDs[n.ID] {
			continue
		}
		wsList := make([]any, 0, len(n.Workspaces))
		for _, ws := range n.Workspaces {
			wsList = append(wsList, ws)
		}
		nodesOut = append(nodesOut, clusterNodeView{
			ID:                n.ID,
			Name:              n.Name,
			OS:                n.OS,
			Arch:              n.Arch,
			Online:            n.Connected,
			Permissions:       n.Permissions,
			Workspaces:        wsList,
			MaxPermissionMode: n.MaxPermissionMode,
			ActiveBots:        botsByDevice[n.ID],
		})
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
				mobiles = append(mobiles, clusterMobileView{
					DeviceID:      d.DeviceID,
					Name:          name,
					Platform:      d.Platform,
					ConnectedHost: activeHostID,
					LastSeenAt:    d.UpdatedAt,
				})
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

	writeJSON(w, http.StatusOK, map[string]any{
		"selfHostId":       selfHostID,
		"activeHostId":     activeHostID,
		"roleState":        roleState,
		"offline":          roleState == cluster.RoleOfflineLocal,
		"hosts":            hosts,
		"nodes":            nodesOut,
		"mobileClients":    mobiles,
		"conflicts":        conflicts,
		"lastSync":         syncSt.LastSync,
		"lastMergeSummary": lastMergeSummary,
		"lastMergedAt":     lastMergedAt,
	})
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
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{
		"selfHostId": selfHostID,
		"reordered":  body.HostIDs,
	})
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
	if !body.ConfirmLocalAuth {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "local system authentication confirmation is required to remove a host",
			"code":  "local_auth_required",
		})
		return
	}
	targetID := strings.TrimSpace(body.HostID)
	if targetID == s.selfHostID() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot remove the current local host"})
		return
	}
	if err := s.hub.RemoveClusterHost(targetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{
		"removedHostId": targetID,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removedHostId": targetID})
}

func (s *HTTPServer) handleClusterYield(w http.ResponseWriter, _ *http.Request) {
	rt := s.fleetRuntime()
	rt.Yield(fleetYieldDuration, time.Now())
	if s.hub != nil {
		s.hub.BroadcastEvent("cluster_handback", "", map[string]any{
			"fromHostId": s.selfHostID(),
			"reason":     "yield",
			"at":         time.Now().UTC().Format(time.RFC3339),
		})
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
		Action string `json:"action"` // keep_local | keep_conflict | keep_both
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

func (s *HTTPServer) handleSyncNow(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "syncedPeers": 0})
		return
	}
	svc := s.syncService()
	var summaries []syncer.SyncSummary
	totalMsgs := 0
	totalFiles := 0
	totalConflicts := 0
	for _, p := range peers {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, p, 20*time.Second)
		if err != nil {
			cancel()
			continue
		}
		sum, serr := svc.PullFromPeer(ctx, cli, base, tok)
		cleanup()
		cancel()
		if serr == nil {
			summaries = append(summaries, sum)
			totalMsgs += sum.MessagesSynced
			totalFiles += sum.FilesSynced
			totalConflicts += len(sum.Conflicts)
		}
		mctx, mcancel := context.WithTimeout(r.Context(), 30*time.Second)
		_, _ = s.syncPeerProjectMirrors(mctx, p)
		mcancel()
	}
	if totalMsgs > 0 || totalFiles > 0 || totalConflicts > 0 {
		s.hub.BroadcastEvent("sync_merged", "", map[string]any{
			"messagesSynced": totalMsgs,
			"filesSynced":    totalFiles,
			"conflicts":      totalConflicts,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"syncedPeers": len(summaries),
		"summaries":   summaries,
	})
}
