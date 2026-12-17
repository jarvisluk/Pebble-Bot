package channel

import (
	"net/http"
	"runtime"
	"strings"
	"time"

	"bot-hub/internal/cluster"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/protocol"
)

type meshPeerCompatItem struct {
	ID               string `json:"id"`
	PeerID           string `json:"peerId"`
	DeviceName       string `json:"deviceName"`
	OS               string `json:"os,omitempty"`
	Arch             string `json:"arch,omitempty"`
	JoinedAt         string `json:"joinedAt"`
	LastSeenAt       string `json:"lastSeenAt"`
	Online           *bool  `json:"online,omitempty"`
	IsSelf           bool   `json:"isSelf,omitempty"`
	DesktopTarget    string `json:"desktopTarget,omitempty"`
	Source           string `json:"source,omitempty"`
	AllowPeerView    bool   `json:"allowPeerView,omitempty"`
	AllowPeerControl bool   `json:"allowPeerControl,omitempty"`
}

// handleHostInfo serves a fast (<1ms) Pebble Remote Desktop compatible GET /api/info
// payload from cached local state without blocking on network probes.
func (s *HTTPServer) handleHostInfo(w http.ResponseWriter, _ *http.Request) {
	nodeID := strings.TrimSpace(s.selfHostID())
	peerID := ""
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			peerID = mn.PeerID().String()
			if nodeID == "" {
				nodeID = mn.PeerID().ShortString()
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hostname":     s.localDeviceDisplayName(),
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		"nodeId":       nodeID,
		"peerId":       peerID,
		"version":      protocol.AppVersion,
		"pebbleLinked": true,
		"meshPeers":    s.cachedMeshPeerCount(),
	})
}

// handleMeshPeersList serves GET /api/mesh/peers in Pebble Remote Desktop's peer schema
// from in-memory mesh/fleet snapshots (<1ms, zero blocking network I/O) so connecting
// to any node in a Pebble Mesh immediately surfaces all mesh machines.
func (s *HTTPServer) handleMeshPeersList(w http.ResponseWriter, _ *http.Request) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	selfHostID := strings.TrimSpace(s.selfHostID())
	selfPeerID := selfHostID
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			if pid := strings.TrimSpace(mn.PeerID().String()); pid != "" {
				selfPeerID = pid
			}
		}
	}

	s.fleetObsMu.Lock()
	obsSnap := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		obsSnap[k] = v
	}
	s.fleetObsMu.Unlock()

	onlineTrue := true
	peers := make([]meshPeerCompatItem, 0, 1+len(obsSnap))
	seen := make(map[string]struct{})

	if selfHostID != "" {
		seen[selfHostID] = struct{}{}
		peers = append(peers, meshPeerCompatItem{
			ID:               selfHostID,
			PeerID:           selfPeerID,
			DeviceName:       s.localDeviceDisplayName(),
			OS:               runtime.GOOS,
			Arch:             runtime.GOARCH,
			JoinedAt:         nowStr,
			LastSeenAt:       nowStr,
			Online:           &onlineTrue,
			IsSelf:           true,
			DesktopTarget:    "host:" + selfHostID,
			Source:           "pebble-mesh",
			AllowPeerView:    s.peerDesktopViewAllowed(),
			AllowPeerControl: s.peerDesktopControlAllowed(),
		})
	}

	for _, p := range s.configuredPeerHosts() {
		id := strings.TrimSpace(p.ID)
		if id == "" || id == selfHostID {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		obs := obsSnap[id]
		label := mesh.CleanDisplayHostname(strings.TrimSpace(p.Label))
		if label == "" {
			label = id
		}
		online := obs.Online
		allowView := true
		if obs.AllowPeerView != nil {
			allowView = *obs.AllowPeerView
		}
		allowControl := false
		if obs.AllowPeerControl != nil {
			allowControl = *obs.AllowPeerControl
		}
		lastSeen := nowStr
		if !obs.LastSeenAt.IsZero() {
			lastSeen = obs.LastSeenAt.UTC().Format(time.RFC3339)
		}
		peers = append(peers, meshPeerCompatItem{
			ID:               id,
			PeerID:           id,
			DeviceName:       label,
			OS:               strings.TrimSpace(obs.OS),
			Arch:             strings.TrimSpace(obs.Arch),
			JoinedAt:         lastSeen,
			LastSeenAt:       lastSeen,
			Online:           &online,
			IsSelf:           false,
			DesktopTarget:    "host:" + id,
			Source:           "pebble-mesh",
			AllowPeerView:    allowView,
			AllowPeerControl: allowControl,
		})
	}

	for id, obs := range obsSnap {
		id = strings.TrimSpace(id)
		if id == "" || id == selfHostID {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		label := mesh.CleanDisplayHostname(id)
		if label == "" {
			label = id
		}
		online := obs.Online
		allowView := true
		if obs.AllowPeerView != nil {
			allowView = *obs.AllowPeerView
		}
		allowControl := false
		if obs.AllowPeerControl != nil {
			allowControl = *obs.AllowPeerControl
		}
		lastSeen := nowStr
		if !obs.LastSeenAt.IsZero() {
			lastSeen = obs.LastSeenAt.UTC().Format(time.RFC3339)
		}
		peers = append(peers, meshPeerCompatItem{
			ID:               id,
			PeerID:           id,
			DeviceName:       label,
			OS:               strings.TrimSpace(obs.OS),
			Arch:             strings.TrimSpace(obs.Arch),
			JoinedAt:         lastSeen,
			LastSeenAt:       lastSeen,
			Online:           &online,
			IsSelf:           false,
			DesktopTarget:    "host:" + id,
			Source:           "pebble-mesh",
			AllowPeerView:    allowView,
			AllowPeerControl: allowControl,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"peers": peers,
	})
}
