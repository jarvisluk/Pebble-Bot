package channel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"time"

	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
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
	DeviceID      string `json:"deviceId"`
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	ConnectedHost string `json:"connectedHost,omitempty"`
	LastSeenAt    string `json:"lastSeenAt,omitempty"`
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
	_, _ = s.syncClusterManifest("", nil, "")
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
	_, _ = s.syncClusterManifest("", nil, targetID)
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
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return ""
	}
	if u, err := url.Parse(clean); err == nil && u.Scheme != "" {
		u.User = nil
		u.Fragment = ""
		u.RawFragment = ""
		if u.RawQuery != "" {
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
	token = strings.TrimSpace(explicitToken)
	if token == "" {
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
	hostDisplay = strings.TrimSpace(hostDisplay)
	if hostDisplay == "" {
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
	selfEntry := cluster.ManifestHost{
		HostID:   selfHostID,
		Name:     hostDisplay,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Priority: selfPriority,
		PubKey:   id.PublicKeyBase64(),
	}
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
		entry := cluster.ManifestHost{
			HostID:   pid,
			Name:     label,
			Priority: p.Priority,
			URL:      sanitizePeerPublicURL(p.URL),
		}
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
		ehID := strings.TrimSpace(extraHost.HostID)
		if ehID != "" && !seen[ehID] {
			seen[ehID] = true
			cp := *extraHost
			cp.URL = sanitizePeerPublicURL(cp.URL)
			if cp.Priority <= 0 {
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
		rid = strings.TrimSpace(rid)
		if rid != "" && !seen[rid] {
			revokedSet[rid] = true
		}
	}
	if rid := strings.TrimSpace(revokedHostID); rid != "" && rid != selfHostID {
		revokedSet[rid] = true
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
		m := cluster.ClusterManifest{
			ClusterID:      clusterID,
			Epoch:          1,
			UpdatedAt:      nowStr,
			Hosts:          nextHosts,
			RevokedHostIDs: nextRevoked,
		}
		if err := m.SignWithRoot(id.PrivateKey); err != nil {
			return cluster.ClusterManifest{}, err
		}
		s.persistManifestLocked(m)
		return m, nil
	}

	if adoptID != "" && cur.ClusterID != adoptID && len(cur.Hosts) <= 1 {
		m := cluster.ClusterManifest{
			ClusterID:      adoptID,
			Epoch:          1,
			UpdatedAt:      nowStr,
			Hosts:          nextHosts,
			RevokedHostIDs: nextRevoked,
		}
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
		return cur, nil
	}

	prevHash, err := cur.Hash()
	if err != nil {
		return cluster.ClusterManifest{}, err
	}
	next := cluster.ClusterManifest{
		ClusterID:      cur.ClusterID,
		Epoch:          cur.Epoch + 1,
		PrevHash:       prevHash,
		UpdatedAt:      nowStr,
		Hosts:          nextHosts,
		RevokedHostIDs: nextRevoked,
	}
	if err := next.SignWithRoot(id.PrivateKey); err != nil {
		return cluster.ClusterManifest{}, err
	}
	s.persistManifestLocked(next)
	return next, nil
}

func (s *HTTPServer) persistManifestLocked(m cluster.ClusterManifest) {
	cp := m
	s.manifestState = &cp
	if s.hub != nil && s.hub.Store() != nil {
		if raw, err := json.Marshal(m); err == nil {
			_ = s.hub.Store().SetMeta(clusterManifestMetaKey, string(raw))
		}
	}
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

func (s *HTTPServer) fetchPeerJoinArtifacts(ctx context.Context, peerCfg config.SyncPeerConfig) (config.PortableBundle, *cluster.ClusterManifest, *http.Client, string, string, func(), error) {
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peerCfg, 15*time.Second)
	if err != nil {
		return config.PortableBundle{}, nil, nil, "", "", func() {}, err
	}
	var bundle config.PortableBundle
	if _, err := doPeerJSONGet(ctx, cli, base+"/api/sync/portable", tok, &bundle); err != nil {
		cleanup()
		return config.PortableBundle{}, nil, nil, "", "", func() {}, fmt.Errorf("fetch remote portable bundle: %w", err)
	}
	var remoteManifest *cluster.ClusterManifest
	var m cluster.ClusterManifest
	status, merr := doPeerJSONGet(ctx, cli, base+"/api/cluster/manifest", tok, &m)
	if merr == nil && m.ClusterID != "" {
		if strings.TrimSpace(m.Signature) != "" {
			if verr := m.VerifyRootSignature(""); verr != nil {
				cleanup()
				return config.PortableBundle{}, nil, nil, "", "", func() {}, fmt.Errorf("invalid remote cluster manifest signature: %w", verr)
			}
		}
		remoteManifest = &m
	} else if merr != nil && status != http.StatusNotFound {
		// Older peers may not expose /api/cluster/manifest (404); ignore 404 gracefully,
		// and also tolerate transient non-fatal manifest absence during preview.
	}
	return bundle, remoteManifest, cli, base, tok, cleanup, nil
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
	peerCfg := config.SyncPeerConfig{
		ID:    strings.TrimSpace(body.PeerID),
		Label: strings.TrimSpace(body.PeerLabel),
		URL:   cleanPeerURL,
		Token: peerTok,
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	bundle, remoteManifest, _, _, _, cleanup, err := s.fetchPeerJoinArtifacts(ctx, peerCfg)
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

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"dryRun":         true,
		"remoteHostId":   remoteHostID,
		"plan":           plan,
		"remoteManifest": remoteManifest,
	})
}

func isValidJoinBotID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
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
	peerCfg := config.SyncPeerConfig{
		ID:       strings.TrimSpace(body.PeerID),
		Label:    strings.TrimSpace(body.PeerLabel),
		URL:      cleanPeerURL,
		Token:    peerTok,
		Priority: body.Priority,
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	remoteBundle, remoteManifest, cli, base, tok, cleanup, err := s.fetchPeerJoinArtifacts(ctx, peerCfg)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	defer cleanup()

	localCfg := s.hub.ConfigSnapshotForJoin()
	plan := syncer.BuildJoinMergePlan(localCfg, remoteBundle, s.selfHostID())

	type renameOp struct {
		oldID string
		newID string
	}
	var botRenames []renameOp
	var projRenames []renameOp
	remoteProjRewrite := make(map[string]string)
	applyOpts := config.PortableApplyOptions{
		SkipBots:        make(map[string]bool),
		ForceRemoteBots: make(map[string]bool),
		MergeBots:       make(map[string]bool),
		SkipProjects:    make(map[string]bool),
	}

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
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": fmt.Sprintf("unsupported bot resolution strategy %q for bot %q", strategy, item.BotID),
			})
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
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": fmt.Sprintf("unsupported project resolution strategy %q for project %q", strategy, item.ProjectID),
				})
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
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": fmt.Sprintf("unsupported project resolution strategy %q for project %q", strategy, item.ProjectID),
				})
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
	peerCfg.ID = remoteHostID
	if peerCfg.Label == "" {
		peerCfg.Label = remoteHostID
		if remoteManifest != nil {
			for _, h := range remoteManifest.Hosts {
				if h.HostID == remoteHostID && strings.TrimSpace(h.Name) != "" {
					peerCfg.Label = h.Name
					break
				}
			}
		}
	}
	if peerCfg.Priority <= 0 {
		peerCfg.Priority = 10
		if remoteManifest != nil {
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
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{
		"joinedHostId": remoteHostID,
		"clusterId":    manifest.ClusterID,
		"epoch":        manifest.Epoch,
	})
	totalMsgs := pullSum.MessagesSynced + pushSum.MessagesSynced
	totalFiles := pullSum.FilesSynced + pushSum.FilesSynced
	totalConflicts := len(pullSum.Conflicts) + len(pushSum.Conflicts)
	if totalMsgs > 0 || totalFiles > 0 || totalConflicts > 0 {
		s.hub.BroadcastEvent("sync_merged", "", map[string]any{
			"messagesSynced": totalMsgs,
			"filesSynced":    totalFiles,
			"conflicts":      totalConflicts,
		})
	}

	peerResp := peerCfg
	peerResp.Token = ""
	peerResp.URL = sanitizePeerPublicURL(peerCfg.URL)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"peer":     peerResp,
		"plan":     plan,
		"applied":  applyRes,
		"pull":     pullSum,
		"push":     pushSum,
		"manifest": manifest,
	})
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
	for _, p := range peers {
		if ctx.Err() != nil {
			break
		}
		pctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, p, 20*time.Second)
		if err != nil {
			cancel()
			continue
		}
		peerOK := false
		if direction == "pull" || direction == "both" {
			sum, serr := svc.PullFromPeer(pctx, cli, base, tok)
			if serr == nil {
				peerOK = true
				summaries = append(summaries, sum)
				totalMsgs += sum.MessagesSynced
				totalFiles += sum.FilesSynced
				totalConflicts += len(sum.Conflicts)
			}
		}
		if direction == "push" || direction == "both" {
			sum, serr := svc.PushToPeer(pctx, cli, base, tok)
			if serr == nil {
				peerOK = true
				summaries = append(summaries, sum)
				totalMsgs += sum.MessagesSynced
				totalFiles += sum.FilesSynced
				totalConflicts += len(sum.Conflicts)
			}
		}
		cleanup()
		cancel()
		if peerOK {
			syncedPeers++
			mctx, mcancel := context.WithTimeout(ctx, 30*time.Second)
			_, _ = s.syncPeerProjectMirrors(mctx, p)
			mcancel()
		}
	}
	if totalMsgs > 0 || totalFiles > 0 || totalConflicts > 0 {
		s.hub.BroadcastEvent("sync_merged", "", map[string]any{
			"messagesSynced": totalMsgs,
			"filesSynced":    totalFiles,
			"conflicts":      totalConflicts,
		})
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
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"direction":   direction,
		"syncedPeers": syncedPeers,
		"summaries":   summaries,
	})
}
