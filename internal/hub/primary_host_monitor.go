package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/protocol"
	"cmp"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

const defaultPrimaryHostOfflineAlertDelay = 2 * time.Minute

// PrimaryHostOfflineAlert describes an always-on primary host that has remained
// unreachable past the offline alert threshold (>2m). Clients render a subtle
// topbar banner from this structured payload and automatically dismiss it once
// the host reconnects.
type PrimaryHostOfflineAlert struct {
	HostID       string `json:"hostId"`
	HostName     string `json:"hostName"`
	OfflineSince string `json:"offlineSince"`
	AlertedAt    string `json:"alertedAt"`
	DurationSec  int64  `json:"durationSec"`
	PriorityTier string `json:"priorityTier,omitempty"`
}

type primaryHostMonitorEntry struct {
	HostID       string
	HostName     string
	PriorityTier string
	AlwaysOn     *bool
	Online       bool
	OfflineSince time.Time
	Alerted      bool
	AlertedAt    time.Time
	Timer        *time.Timer
	TimerGen     uint64
}

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

// IsLocalAlwaysOnPrimary reports whether this Hub host is configured as an
// always-on primary host (e.g. desktop server / Mac mini) rather than a
// portable laptop or on-demand/client-only device.
func (h *Hub) IsLocalAlwaysOnPrimary() bool {
	if h == nil {
		return false
	}
	h.lanesMu.RLock()
	cfg := h.cfg
	h.lanesMu.RUnlock()
	if cfg == nil || cfg.Node == nil {
		return false
	}
	return cfg.Node.IsAlwaysOnPrimary()
}

// SetPrimaryHostOfflineAlertDelay overrides the offline duration threshold
// before an always-on primary host triggers a phone push and topbar banner
// (default 2 minutes; intended for deterministic tests).
func (h *Hub) SetPrimaryHostOfflineAlertDelay(d time.Duration) {
	if h == nil {
		return
	}
	h.primaryHostMonitorMu.Lock()
	h.primaryHostOfflineDelay = d
	h.primaryHostMonitorMu.Unlock()
}

func (h *Hub) primaryHostOfflineAlertDelayLocked() time.Duration {
	if h != nil && h.primaryHostOfflineDelay > 0 {
		return h.primaryHostOfflineDelay
	}
	return defaultPrimaryHostOfflineAlertDelay
}

func (h *Hub) lookupPeerAlwaysOnRole(hostID string) (displayName, priorityTier string, alwaysOn *bool, known bool) {
	if h == nil {
		return "", "", nil, false
	}
	target := strings.TrimSpace(hostID)
	if target == "" {
		return "", "", nil, false
	}
	// 1. Check live / cached mesh capability first.
	st := h.execPlaneState()
	st.mu.Lock()
	cap, ok := st.meshDeviceCaps[strings.ToLower(target)]
	st.mu.Unlock()
	if ok {
		displayName = strings.TrimSpace(cap.Name)
		if strings.TrimSpace(cap.PriorityTier) != "" {
			priorityTier = cap.PriorityTier
			known = true
		}
	}
	// 2. Check configured Sync peers.
	h.lanesMu.RLock()
	cfg := h.cfg
	h.lanesMu.RUnlock()
	if cfg != nil && cfg.Sync != nil {
		for _, p := range cfg.Sync.Peers {
			if strings.EqualFold(strings.TrimSpace(p.ID), target) {
				if displayName == "" {
					displayName = strings.TrimSpace(p.Label)
				}
				if p.AlwaysOn != nil {
					alwaysOn = cloneBoolPtr(p.AlwaysOn)
					known = true
				}
				if strings.TrimSpace(p.PriorityTier) != "" {
					priorityTier = p.PriorityTier
					known = true
				}
				break
			}
		}
	}
	// 3. Check cluster manifest hosts if still missing role info.
	if h.store != nil {
		if raw := h.getClusterManifestMeta(); raw != "" {
			var cm cluster.ClusterManifest
			if json.Unmarshal([]byte(raw), &cm) == nil {
				for _, mh := range cm.Hosts {
					if strings.EqualFold(strings.TrimSpace(mh.HostID), target) {
						if displayName == "" {
							displayName = strings.TrimSpace(mh.Name)
						}
						if alwaysOn == nil && mh.AlwaysOn != nil {
							alwaysOn = cloneBoolPtr(mh.AlwaysOn)
							known = true
						}
						if priorityTier == "" && strings.TrimSpace(mh.PriorityTier) != "" {
							priorityTier = mh.PriorityTier
							known = true
						}
						break
					}
				}
			}
		}
	}
	if displayName == "" {
		displayName = h.resolveDeviceDisplayName(target)
	}
	return displayName, priorityTier, alwaysOn, known
}

// IsPeerAlwaysOnPrimary reports whether peerHostID is known to be an always-on
// primary host (eligible for offline primary alerting and APNs HA Vault sync).
func (h *Hub) IsPeerAlwaysOnPrimary(peerHostID string) bool {
	if h == nil {
		return false
	}
	target := strings.TrimSpace(peerHostID)
	if target == "" {
		return false
	}
	if strings.EqualFold(target, "local") || strings.EqualFold(target, h.selfCanonicalScheduleID()) || strings.EqualFold(target, h.HostID()) {
		return h.IsLocalAlwaysOnPrimary()
	}
	key := strings.ToLower(target)
	h.primaryHostMonitorMu.Lock()
	ent := h.primaryHostMonitor[key]
	if ent != nil {
		res := protocol.IsAlwaysOnPrimaryHost(ent.PriorityTier, ent.AlwaysOn)
		h.primaryHostMonitorMu.Unlock()
		return res
	}
	h.primaryHostMonitorMu.Unlock()

	_, tier, alwaysOn, known := h.lookupPeerAlwaysOnRole(target)
	if !known {
		return false
	}
	return protocol.IsAlwaysOnPrimaryHost(tier, alwaysOn)
}

// ObservePrimaryHostPeer updates the monitored always-on state of a peer host.
// Portable laptops (standard / on_demand / client_only, or alwaysOn=false) are
// never alerted when offline. Always-on primary hosts that stay offline beyond
// 2 minutes emit a single collapsed phone push and topbar banner alert, which
// automatically clears as soon as the host comes back online.
func (h *Hub) ObservePrimaryHostPeer(hostID, hostName, priorityTier string, alwaysOn *bool, online bool) {
	if h == nil || h.isClosed() {
		return
	}
	cleanID := strings.TrimSpace(hostID)
	if cleanID == "" || strings.EqualFold(cleanID, "local") || strings.EqualFold(cleanID, h.selfCanonicalScheduleID()) || strings.EqualFold(cleanID, h.HostID()) {
		return
	}
	key := strings.ToLower(cleanID)
	now := h.now().UTC()

	var (
		broadcastChanged bool
		snapshot         []PrimaryHostOfflineAlert
	)

	h.primaryHostMonitorMu.Lock()
	if h.primaryHostMonitor == nil {
		h.primaryHostMonitor = make(map[string]*primaryHostMonitorEntry)
	}
	ent := h.primaryHostMonitor[key]
	if ent == nil {
		ent = &primaryHostMonitorEntry{
			HostID: cleanID,
			Online: true,
		}
		h.primaryHostMonitor[key] = ent
	}
	if strings.TrimSpace(hostName) != "" {
		ent.HostName = strings.TrimSpace(hostName)
	}
	if strings.TrimSpace(priorityTier) != "" {
		ent.PriorityTier = strings.TrimSpace(priorityTier)
	}
	if alwaysOn != nil {
		ent.AlwaysOn = cloneBoolPtr(alwaysOn)
	}

	monitored := protocol.IsAlwaysOnPrimaryHost(ent.PriorityTier, ent.AlwaysOn)
	if !monitored || online {
		if ent.Timer != nil {
			ent.Timer.Stop()
			ent.Timer = nil
		}
		ent.TimerGen++
		ent.Online = online
		ent.OfflineSince = time.Time{}
		if ent.Alerted {
			ent.Alerted = false
			ent.AlertedAt = time.Time{}
			broadcastChanged = true
			snapshot = h.activePrimaryHostOfflineAlertsLocked(now)
		}
		h.primaryHostMonitorMu.Unlock()
		if broadcastChanged {
			h.broadcast(Event{
				Type:    "primary_host_offline_alerts",
				Payload: map[string]any{"alerts": snapshot},
			})
		}
		return
	}

	// Monitored always-on primary host is offline.
	if ent.Online || ent.OfflineSince.IsZero() {
		ent.Online = false
		ent.OfflineSince = now
	}
	if ent.Alerted || ent.Timer != nil {
		h.primaryHostMonitorMu.Unlock()
		return
	}
	delay := h.primaryHostOfflineAlertDelayLocked()
	ent.TimerGen++
	gen := ent.TimerGen
	ent.Timer = time.AfterFunc(delay, func() {
		h.firePrimaryHostOfflineAlert(key, gen)
	})
	h.primaryHostMonitorMu.Unlock()
}

func (h *Hub) notePrimaryHostOfflineFromFailover(hostID, hostDisplayName string) {
	if h == nil || h.isClosed() {
		return
	}
	cleanID := strings.TrimSpace(hostID)
	if cleanID == "" {
		return
	}
	name, tier, alwaysOn, known := h.lookupPeerAlwaysOnRole(cleanID)
	if strings.TrimSpace(hostDisplayName) != "" {
		name = strings.TrimSpace(hostDisplayName)
	}
	// Preserve previously observed role metadata if lookup returned empty.
	key := strings.ToLower(cleanID)
	h.primaryHostMonitorMu.Lock()
	if ent := h.primaryHostMonitor[key]; ent != nil {
		if tier == "" {
			tier = ent.PriorityTier
		}
		if alwaysOn == nil {
			alwaysOn = cloneBoolPtr(ent.AlwaysOn)
		}
		if name == "" {
			name = ent.HostName
		}
		known = true
	}
	h.primaryHostMonitorMu.Unlock()
	if !known {
		return
	}
	h.ObservePrimaryHostPeer(cleanID, name, tier, alwaysOn, false)
}

func (h *Hub) firePrimaryHostOfflineAlert(key string, gen uint64) {
	if h == nil || h.isClosed() {
		return
	}
	now := h.now().UTC()
	h.primaryHostMonitorMu.Lock()
	ent := h.primaryHostMonitor[key]
	if ent == nil || ent.TimerGen != gen || ent.Online {
		h.primaryHostMonitorMu.Unlock()
		return
	}
	ent.Timer = nil
	if !protocol.IsAlwaysOnPrimaryHost(ent.PriorityTier, ent.AlwaysOn) {
		h.primaryHostMonitorMu.Unlock()
		return
	}
	// Double-check live reachability before alerting.
	hostID := ent.HostID
	h.primaryHostMonitorMu.Unlock()
	if h.isPeerHostOnline(hostID) {
		h.NotePeerHostOnline(hostID)
		return
	}

	h.primaryHostMonitorMu.Lock()
	ent = h.primaryHostMonitor[key]
	if ent == nil || ent.TimerGen != gen || ent.Online {
		h.primaryHostMonitorMu.Unlock()
		return
	}
	ent.Alerted = true
	ent.AlertedAt = now
	hostName := cmp.Or(strings.TrimSpace(ent.HostName), ent.HostID)
	offlineSince := ent.OfflineSince
	snapshot := h.activePrimaryHostOfflineAlertsLocked(now)
	h.primaryHostMonitorMu.Unlock()

	if h.push != nil {
		h.push.NotifyPrimaryHostOfflineAlert(hostID, hostName, offlineSince)
	}
	h.broadcast(Event{
		Type:    "primary_host_offline_alerts",
		Payload: map[string]any{"alerts": snapshot},
	})
}

func (h *Hub) activePrimaryHostOfflineAlertsLocked(now time.Time) []PrimaryHostOfflineAlert {
	if len(h.primaryHostMonitor) == 0 {
		return nil
	}
	var out []PrimaryHostOfflineAlert
	for _, ent := range h.primaryHostMonitor {
		if ent == nil || ent.Online || !ent.Alerted {
			continue
		}
		if !protocol.IsAlwaysOnPrimaryHost(ent.PriorityTier, ent.AlwaysOn) {
			continue
		}
		dur := int64(now.Sub(ent.OfflineSince).Seconds())
		if dur < 0 {
			dur = 0
		}
		out = append(out, PrimaryHostOfflineAlert{
			HostID:       ent.HostID,
			HostName:     cmp.Or(strings.TrimSpace(ent.HostName), ent.HostID),
			OfflineSince: ent.OfflineSince.UTC().Format(time.RFC3339),
			AlertedAt:    ent.AlertedAt.UTC().Format(time.RFC3339),
			DurationSec:  dur,
			PriorityTier: protocol.EffectivePriorityTier(ent.PriorityTier),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].OfflineSince != out[j].OfflineSince {
			return out[i].OfflineSince < out[j].OfflineSince
		}
		return out[i].HostID < out[j].HostID
	})
	return out
}

// ActivePrimaryHostOfflineAlerts returns all currently active (>2m offline)
// always-on primary host alerts for topbar banner rendering.
func (h *Hub) ActivePrimaryHostOfflineAlerts() []PrimaryHostOfflineAlert {
	if h == nil {
		return nil
	}
	now := h.now().UTC()
	h.primaryHostMonitorMu.Lock()
	defer h.primaryHostMonitorMu.Unlock()
	return h.activePrimaryHostOfflineAlertsLocked(now)
}

func (h *Hub) stopPrimaryHostMonitorTimers() {
	if h == nil {
		return
	}
	h.primaryHostMonitorMu.Lock()
	for _, ent := range h.primaryHostMonitor {
		if ent != nil && ent.Timer != nil {
			ent.Timer.Stop()
			ent.Timer = nil
		}
	}
	h.primaryHostMonitorMu.Unlock()
}
