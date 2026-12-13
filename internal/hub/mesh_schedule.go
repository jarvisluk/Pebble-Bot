package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	meshDeviceScheduleStreamID  = "mesh:device_schedule"
	meshDeviceScheduleEventKind = "mesh.device_schedule.updated"
)

type MeshDeviceSchedule struct {
	DeviceOrder     []string `json:"deviceOrder,omitempty"`
	OnDemandDevices []string `json:"onDemandDevices,omitempty"`
	UpdatedAt       string   `json:"updatedAt,omitempty"`
}

func canonicalizeScheduleDeviceID(raw, selfHostID string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.EqualFold(trimmed, "local") && strings.TrimSpace(selfHostID) != "" {
		return strings.TrimSpace(selfHostID)
	}
	return trimmed
}

func normalizeScheduleList(in []string, selfHostID string, exclude map[string]bool) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		id := canonicalizeScheduleDeviceID(raw, selfHostID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if exclude[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeMeshDeviceSchedule(order, onDemand []string, updatedAt, selfHostID string) MeshDeviceSchedule {
	normOnDemand := normalizeScheduleList(onDemand, selfHostID, nil)
	onDemandSet := make(map[string]bool, len(normOnDemand))
	for _, id := range normOnDemand {
		onDemandSet[strings.ToLower(id)] = true
	}
	normOrder := normalizeScheduleList(order, selfHostID, onDemandSet)
	return MeshDeviceSchedule{
		DeviceOrder:     normOrder,
		OnDemandDevices: normOnDemand,
		UpdatedAt:       strings.TrimSpace(updatedAt),
	}
}

func parseMeshScheduleTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func isScheduleNewer(candidate, baseline string) (newer bool, equal bool) {
	ct, cok := parseMeshScheduleTime(candidate)
	bt, bok := parseMeshScheduleTime(baseline)
	if cok && bok {
		if ct.After(bt) {
			return true, false
		}
		if ct.Equal(bt) {
			return false, true
		}
		return false, false
	}
	if cok && !bok {
		return true, false
	}
	if !cok && !bok && candidate == baseline {
		return false, true
	}
	return false, false
}

func scheduleSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func persistMeshConfigLocked(cfg *config.HubConfig, mutateRaw func(mc *config.MeshConfig)) error {
	if cfg == nil || strings.TrimSpace(cfg.ConfigPath) == "" {
		return nil
	}
	err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		if raw.Mesh == nil {
			raw.Mesh = &config.MeshConfig{}
		}
		mutateRaw(raw.Mesh)
		return nil
	})
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		_, saveErr := config.SaveLocal(cfg)
		return saveErr
	}
	return err
}

func (h *Hub) latestEventLogMeshSchedule(selfHostID string) (MeshDeviceSchedule, bool) {
	if h == nil {
		return MeshDeviceSchedule{}, false
	}
	evLog := h.EventLog()
	if evLog == nil {
		return MeshDeviceSchedule{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(ctx, meshDeviceScheduleStreamID, eventlog.HLC{}, 0)
	if err != nil || len(events) == 0 {
		return MeshDeviceSchedule{}, false
	}
	var best MeshDeviceSchedule
	found := false
	for _, ev := range events {
		var s MeshDeviceSchedule
		if json.Unmarshal(ev.Payload, &s) != nil {
			continue
		}
		norm := normalizeMeshDeviceSchedule(s.DeviceOrder, s.OnDemandDevices, s.UpdatedAt, selfHostID)
		if !found {
			best = norm
			found = true
			continue
		}
		newer, equal := isScheduleNewer(norm.UpdatedAt, best.UpdatedAt)
		if newer || equal {
			best = norm
		}
	}
	return best, found
}

func (h *Hub) MeshDeviceScheduleSnapshot() MeshDeviceSchedule {
	if h == nil {
		return MeshDeviceSchedule{}
	}
	selfHostID := h.HostID()

	h.lanesMu.RLock()
	var cfgOrder, cfgOnDemand []string
	var cfgUpdatedAt string
	if h.cfg != nil && h.cfg.Mesh != nil {
		cfgOrder = h.cfg.Mesh.DeviceOrder
		cfgOnDemand = h.cfg.Mesh.OnDemandDevices
		cfgUpdatedAt = h.cfg.Mesh.DeviceOrderUpdatedAt
	}
	h.lanesMu.RUnlock()

	cfgSched := normalizeMeshDeviceSchedule(cfgOrder, cfgOnDemand, cfgUpdatedAt, selfHostID)
	evSched, hasEv := h.latestEventLogMeshSchedule(selfHostID)
	if !hasEv {
		return cfgSched
	}

	evEmpty := len(evSched.DeviceOrder) == 0 && len(evSched.OnDemandDevices) == 0 && evSched.UpdatedAt == ""
	if evEmpty {
		return cfgSched
	}

	adopt := false
	cfgEmpty := len(cfgSched.DeviceOrder) == 0 && len(cfgSched.OnDemandDevices) == 0 && cfgSched.UpdatedAt == ""
	if cfgEmpty {
		adopt = true
	} else {
		newer, equal := isScheduleNewer(evSched.UpdatedAt, cfgSched.UpdatedAt)
		if newer {
			adopt = true
		} else if equal && (!scheduleSliceEqual(evSched.DeviceOrder, cfgSched.DeviceOrder) || !scheduleSliceEqual(evSched.OnDemandDevices, cfgSched.OnDemandDevices)) {
			adopt = true
		}
	}
	if !adopt {
		return cfgSched
	}

	h.lanesMu.Lock()
	if h.cfg != nil && !h.isClosed() {
		if h.cfg.Mesh == nil {
			h.cfg.Mesh = &config.MeshConfig{}
		}
		h.cfg.Mesh.DeviceOrder = append([]string(nil), evSched.DeviceOrder...)
		h.cfg.Mesh.OnDemandDevices = append([]string(nil), evSched.OnDemandDevices...)
		h.cfg.Mesh.DeviceOrderUpdatedAt = evSched.UpdatedAt
		_ = persistMeshConfigLocked(h.cfg, func(mc *config.MeshConfig) {
			mc.DeviceOrder = append([]string(nil), evSched.DeviceOrder...)
			mc.OnDemandDevices = append([]string(nil), evSched.OnDemandDevices...)
			mc.DeviceOrderUpdatedAt = evSched.UpdatedAt
		})
	}
	h.lanesMu.Unlock()
	return evSched
}

func (h *Hub) recordMeshScheduleToEventLog(sched MeshDeviceSchedule) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(sched)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, raw)
}

func (h *Hub) SetMeshDeviceSchedule(deviceOrder []string, onDemandDevices *[]string) (MeshDeviceSchedule, error) {
	if h == nil || h.cfg == nil {
		return MeshDeviceSchedule{}, errors.New("hub unavailable")
	}
	selfHostID := h.HostID()
	cur := h.MeshDeviceScheduleSnapshot()

	var rawOnDemand []string
	if onDemandDevices != nil {
		rawOnDemand = *onDemandDevices
	} else {
		rawOnDemand = cur.OnDemandDevices
	}
	next := normalizeMeshDeviceSchedule(deviceOrder, rawOnDemand, "", selfHostID)

	now := time.Now().UTC()
	if prevTime, ok := parseMeshScheduleTime(cur.UpdatedAt); ok && !now.After(prevTime) {
		now = prevTime.Add(time.Nanosecond)
	}
	next.UpdatedAt = now.Format(state.FixedWidthUTCFormat)

	onDemandSet := make(map[string]bool, len(next.OnDemandDevices))
	for _, id := range next.OnDemandDevices {
		onDemandSet[strings.ToLower(id)] = true
	}
	orderRank := make(map[string]int, len(next.DeviceOrder))
	for i, id := range next.DeviceOrder {
		orderRank[strings.ToLower(id)] = i
	}
	selfKey := strings.ToLower(strings.TrimSpace(selfHostID))

	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return MeshDeviceSchedule{}, ErrHubClosed
	}
	prevMesh := config.CloneMeshConfig(h.cfg.Mesh)
	var prevNode *config.NodeConfig
	if h.cfg.Node != nil {
		cp := *h.cfg.Node
		prevNode = &cp
	}

	if h.cfg.Mesh == nil {
		h.cfg.Mesh = &config.MeshConfig{}
	}
	h.cfg.Mesh.DeviceOrder = append([]string(nil), next.DeviceOrder...)
	h.cfg.Mesh.OnDemandDevices = append([]string(nil), next.OnDemandDevices...)
	h.cfg.Mesh.DeviceOrderUpdatedAt = next.UpdatedAt

	nextLocalTier := ""
	nextLocalWeight := 0
	syncLocalNode := false
	if selfKey != "" && (h.cfg.Node == nil || h.cfg.Node.EffectivePriorityTier() != protocol.PeerPriorityClientOnly) {
		if onDemandSet[selfKey] {
			syncLocalNode = true
			nextLocalTier = protocol.PeerPriorityOnDemand
			nextLocalWeight = protocol.DefaultWeightOnDemand
		} else if idx, ok := orderRank[selfKey]; ok {
			syncLocalNode = true
			nextLocalTier = protocol.PeerPriorityPrimary
			nextLocalWeight = protocol.MaxPeerPriorityWeight - idx
			if nextLocalWeight < protocol.DefaultWeightPrimary {
				nextLocalWeight = protocol.DefaultWeightPrimary
			}
		}
	}
	if syncLocalNode {
		if h.cfg.Node == nil {
			h.cfg.Node = &config.NodeConfig{}
		}
		h.cfg.Node.PriorityTier = nextLocalTier
		h.cfg.Node.PriorityWeight = nextLocalWeight
	}

	if err := h.persistMeshAndNodeScheduleLocked(next, syncLocalNode, nextLocalTier, nextLocalWeight); err != nil {
		h.cfg.Mesh = prevMesh
		h.cfg.Node = prevNode
		h.lanesMu.Unlock()
		return MeshDeviceSchedule{}, fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()

	h.recordMeshScheduleToEventLog(next)
	h.BroadcastEvent("cluster_status", "", map[string]any{
		"selfHostId":      selfHostID,
		"deviceOrder":     next.DeviceOrder,
		"onDemandDevices": next.OnDemandDevices,
	})
	return next, nil
}

func (h *Hub) persistMeshAndNodeScheduleLocked(sched MeshDeviceSchedule, syncNode bool, tier string, weight int) error {
	if h.cfg == nil || strings.TrimSpace(h.cfg.ConfigPath) == "" {
		return nil
	}
	err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
		if raw.Mesh == nil {
			raw.Mesh = &config.MeshConfig{}
		}
		raw.Mesh.DeviceOrder = append([]string(nil), sched.DeviceOrder...)
		raw.Mesh.OnDemandDevices = append([]string(nil), sched.OnDemandDevices...)
		raw.Mesh.DeviceOrderUpdatedAt = sched.UpdatedAt
		if syncNode {
			if raw.Node == nil {
				raw.Node = &config.NodeConfig{}
			}
			raw.Node.PriorityTier = tier
			raw.Node.PriorityWeight = weight
		}
		return nil
	})
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		_, saveErr := config.SaveLocal(h.cfg)
		return saveErr
	}
	return err
}

func (h *Hub) SetPeerScheduleMode(peerID, mode string, knownAutoPeers []string) (MeshDeviceSchedule, error) {
	if h == nil || h.cfg == nil {
		return MeshDeviceSchedule{}, errors.New("hub unavailable")
	}
	selfHostID := h.HostID()
	targetID := canonicalizeScheduleDeviceID(peerID, selfHostID)
	if targetID == "" {
		return MeshDeviceSchedule{}, errors.New("peerId is required")
	}
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode != "auto" && normMode != protocol.PeerPriorityOnDemand {
		return MeshDeviceSchedule{}, fmt.Errorf("invalid schedule mode %q", mode)
	}

	if strings.EqualFold(targetID, selfHostID) && h.NodeSettings().PriorityTier == protocol.PeerPriorityClientOnly {
		return MeshDeviceSchedule{}, errors.New("client_only peer cannot change scheduling mode")
	}

	cur := h.MeshDeviceScheduleSnapshot()
	onDemandSet := make(map[string]bool, len(cur.OnDemandDevices))
	for _, id := range cur.OnDemandDevices {
		onDemandSet[strings.ToLower(id)] = true
	}

	order := append([]string(nil), cur.DeviceOrder...)
	seenOrder := make(map[string]bool, len(order))
	for _, id := range order {
		seenOrder[strings.ToLower(id)] = true
	}
	for _, known := range knownAutoPeers {
		kid := canonicalizeScheduleDeviceID(known, selfHostID)
		if kid == "" {
			continue
		}
		kkey := strings.ToLower(kid)
		if onDemandSet[kkey] || seenOrder[kkey] {
			continue
		}
		seenOrder[kkey] = true
		order = append(order, kid)
	}

	targetKey := strings.ToLower(targetID)
	nextOrder := make([]string, 0, len(order)+1)
	for _, id := range order {
		if !strings.EqualFold(id, targetKey) {
			nextOrder = append(nextOrder, id)
		}
	}
	nextOnDemand := make([]string, 0, len(cur.OnDemandDevices)+1)
	for _, id := range cur.OnDemandDevices {
		if !strings.EqualFold(id, targetKey) {
			nextOnDemand = append(nextOnDemand, id)
		}
	}

	if normMode == protocol.PeerPriorityOnDemand {
		nextOnDemand = append(nextOnDemand, targetID)
	} else {
		nextOrder = append(nextOrder, targetID)
	}

	return h.SetMeshDeviceSchedule(nextOrder, &nextOnDemand)
}

func (h *Hub) applyMeshScheduleToPeers(peers []execplane.PeerCapability) []execplane.PeerCapability {
	if h == nil || len(peers) == 0 {
		return peers
	}
	sched := h.MeshDeviceScheduleSnapshot()
	if len(sched.DeviceOrder) == 0 && len(sched.OnDemandDevices) == 0 {
		return peers
	}

	selfHostID := strings.TrimSpace(h.HostID())
	selfKey := strings.ToLower(selfHostID)

	orderRank := make(map[string]int, len(sched.DeviceOrder))
	for i, id := range sched.DeviceOrder {
		key := strings.ToLower(strings.TrimSpace(id))
		if key != "" {
			orderRank[key] = i
		}
	}
	onDemandSet := make(map[string]bool, len(sched.OnDemandDevices))
	for _, id := range sched.OnDemandDevices {
		key := strings.ToLower(strings.TrimSpace(id))
		if key != "" {
			onDemandSet[key] = true
		}
	}

	out := make([]execplane.PeerCapability, len(peers))
	copy(out, peers)
	for i := range out {
		p := out[i]
		if p.EffectiveTier() == execplane.PriorityClientOnly {
			p.PriorityTier = execplane.PriorityClientOnly
			p.PriorityWeight = 0
			out[i] = p
			continue
		}
		key := strings.ToLower(strings.TrimSpace(p.PeerID))
		if p.IsLocal || key == "local" {
			if selfKey != "" {
				key = selfKey
			}
		}
		if onDemandSet[key] {
			p.PriorityTier = execplane.PriorityOnDemand
			p.PriorityWeight = execplane.DefaultWeightOnDemand
		} else if idx, ok := orderRank[key]; ok {
			p.PriorityTier = execplane.PriorityPrimary
			weight := protocol.MaxPeerPriorityWeight - idx
			if weight < protocol.DefaultWeightPrimary {
				weight = protocol.DefaultWeightPrimary
			}
			p.PriorityWeight = weight
		} else if p.EffectiveTier() == execplane.PriorityOnDemand {
			p.PriorityTier = execplane.PriorityOnDemand
			p.PriorityWeight = execplane.DefaultWeightOnDemand
		} else {
			p.PriorityTier = execplane.PriorityStandard
			p.PriorityWeight = execplane.DefaultWeightStandard
		}
		out[i] = p
	}
	return out
}
