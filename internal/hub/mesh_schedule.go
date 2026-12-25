package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const meshDeviceScheduleStreamID, meshDeviceScheduleEventKind = "mesh:device_schedule", "mesh.device_schedule.updated"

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
	seen, out := make(map[string]bool, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		id := canonicalizeScheduleDeviceID(raw, selfHostID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if exclude[key] || seen[key] {
			continue
		}
		seen[key], out = true, append(out, id)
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
	return MeshDeviceSchedule{DeviceOrder: normOrder, OnDemandDevices: normOnDemand, UpdatedAt: strings.TrimSpace(updatedAt)}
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
func isEventTieBreakWinner(cand, base eventlog.Event) bool {
	if c := cand.HLC.Compare(base.HLC); c != 0 {
		return c > 0
	}
	if c := bytes.Compare(cand.AuthorPeer[:], base.AuthorPeer[:]); c != 0 {
		return c > 0
	}
	return bytes.Compare(cand.ID[:], base.ID[:]) > 0
}
type meshScheduleCursorCache struct {
	evLog      *eventlog.Log
	evGen      uint64
	hasEvGen   bool
	selfHostID string
	cursor     eventlog.HLC
	best       MeshDeviceSchedule
	bestEv     eventlog.Event
	found      bool
}

func cloneMeshDeviceSchedule(s MeshDeviceSchedule) MeshDeviceSchedule {
	if s.DeviceOrder != nil {
		s.DeviceOrder = append([]string(nil), s.DeviceOrder...)
	}
	if s.OnDemandDevices != nil {
		s.OnDemandDevices = append([]string(nil), s.OnDemandDevices...)
	}
	return s
}

func (h *Hub) invalidateMeshScheduleCache() {
	if h == nil {
		return
	}
	h.meshSchedCacheMu.Lock()
	h.meshSchedCacheGen++
	h.meshSchedCache = meshScheduleCursorCache{}
	h.meshSchedCacheMu.Unlock()
}

func (h *Hub) latestEventLogMeshSchedule(selfHostID string) (MeshDeviceSchedule, bool) {
	if h == nil {
		return MeshDeviceSchedule{}, false
	}
	evLog := h.EventLog()
	if evLog == nil {
		return MeshDeviceSchedule{}, false
	}
	evGen := evLog.LocalAppendGen()
	h.meshSchedCacheMu.Lock()
	gen := h.meshSchedCacheGen
	cache := h.meshSchedCache
	if cache.evLog != evLog || cache.selfHostID != selfHostID {
		cache = meshScheduleCursorCache{evLog: evLog, selfHostID: selfHostID}
	} else if cache.hasEvGen && cache.evGen == evGen {
		best, found := cloneMeshDeviceSchedule(cache.best), cache.found
		h.meshSchedCacheMu.Unlock()
		return best, found
	}
	cursor := cache.cursor
	best := cloneMeshDeviceSchedule(cache.best)
	bestEv := cache.bestEv
	found := cache.found
	h.meshSchedCacheMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(ctx, meshDeviceScheduleStreamID, cursor, 0)
	if err != nil {
		return best, found
	}
	maxHLC := cursor
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		var s MeshDeviceSchedule
		if json.Unmarshal(ev.Payload, &s) != nil {
			continue
		}
		norm := normalizeMeshDeviceSchedule(s.DeviceOrder, s.OnDemandDevices, s.UpdatedAt, selfHostID)
		if !found {
			best, bestEv, found = norm, ev, true
			continue
		}
		if newer, equal := isScheduleNewer(norm.UpdatedAt, best.UpdatedAt); newer || (equal && isEventTieBreakWinner(ev, bestEv)) {
			best, bestEv = norm, ev
		}
	}
	h.meshSchedCacheMu.Lock()
	if h.meshSchedCacheGen == gen && (h.meshSchedCache.evLog != evLog || h.meshSchedCache.selfHostID != selfHostID || maxHLC.Compare(h.meshSchedCache.cursor) >= 0) {
		h.meshSchedCache = meshScheduleCursorCache{
			evLog:      evLog,
			evGen:      evGen,
			hasEvGen:   true,
			selfHostID: selfHostID,
			cursor:     maxHLC,
			best:       cloneMeshDeviceSchedule(best),
			bestEv:     bestEv,
			found:      found,
		}
	}
	h.meshSchedCacheMu.Unlock()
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
		cfgOrder, cfgOnDemand, cfgUpdatedAt = h.cfg.Mesh.DeviceOrder, h.cfg.Mesh.OnDemandDevices, h.cfg.Mesh.DeviceOrderUpdatedAt
	}
	h.lanesMu.RUnlock()
	cfgSched := normalizeMeshDeviceSchedule(cfgOrder, cfgOnDemand, cfgUpdatedAt, selfHostID)
	evSched, hasEv := h.latestEventLogMeshSchedule(selfHostID)
	if !hasEv {
		h.reconcileMeshScheduleConfig(cfgSched, selfHostID, false)
		return cfgSched
	}
	if evEmpty := len(evSched.DeviceOrder) == 0 && len(evSched.OnDemandDevices) == 0 && evSched.UpdatedAt == ""; evEmpty {
		h.reconcileMeshScheduleConfig(cfgSched, selfHostID, false)
		return cfgSched
	}
	adopt, cfgEmpty := false, len(cfgSched.DeviceOrder) == 0 && len(cfgSched.OnDemandDevices) == 0 && cfgSched.UpdatedAt == ""
	if cfgEmpty {
		adopt = true
	} else {
		if newer, equal := isScheduleNewer(evSched.UpdatedAt, cfgSched.UpdatedAt); newer {
			adopt = true
		} else if equal && (!scheduleSliceEqual(evSched.DeviceOrder, cfgSched.DeviceOrder) || !scheduleSliceEqual(evSched.OnDemandDevices, cfgSched.OnDemandDevices)) {
			adopt = true
		}
	}
	if h.cfg == nil {
		return cfgSched
	}
	effSched := cfgSched
	if adopt {
		effSched = evSched
	}
	h.reconcileMeshScheduleConfig(effSched, selfHostID, adopt)
	return effSched
}
func computeLocalScheduleNodePriority(sched MeshDeviceSchedule, selfHostID string, nodeCfg *config.NodeConfig) (tier string, weight int, ok bool) {
	selfKey := strings.ToLower(strings.TrimSpace(selfHostID))
	if selfKey == "" || (nodeCfg != nil && nodeCfg.EffectivePriorityTier() == protocol.PeerPriorityClientOnly) {
		return "", 0, false
	}
	for _, id := range sched.OnDemandDevices {
		if strings.EqualFold(strings.TrimSpace(id), selfKey) {
			return protocol.PeerPriorityOnDemand, protocol.DefaultWeightOnDemand, true
		}
	}
	for idx, id := range sched.DeviceOrder {
		if strings.EqualFold(strings.TrimSpace(id), selfKey) {
			w := protocol.MaxPeerPriorityWeight - idx
			if w < protocol.DefaultWeightPrimary {
				w = protocol.DefaultWeightPrimary
			}
			return protocol.PeerPriorityPrimary, w, true
		}
	}
	return "", 0, false
}
func buildScheduleSyncRankMap(sched MeshDeviceSchedule) map[string]int {
	if len(sched.DeviceOrder) == 0 && len(sched.OnDemandDevices) == 0 {
		return nil
	}
	rankByID := make(map[string]int, len(sched.DeviceOrder)+len(sched.OnDemandDevices))
	for i, raw := range sched.DeviceOrder {
		if key := strings.ToLower(strings.TrimSpace(raw)); key != "" {
			rankByID[key] = (i + 1) * 10
		}
	}
	baseOnDemand := (len(sched.DeviceOrder) + 1) * 10
	for i, raw := range sched.OnDemandDevices {
		if key := strings.ToLower(strings.TrimSpace(raw)); key != "" {
			if _, exists := rankByID[key]; !exists {
				rankByID[key] = baseOnDemand + i*10
			}
		}
	}
	return rankByID
}
func syncConfigNeedsScheduleUpdate(sc *config.SyncConfig, selfHostID string, rankByID map[string]int) bool {
	if sc == nil || len(rankByID) == 0 {
		return false
	}
	if selfKey := strings.ToLower(strings.TrimSpace(selfHostID)); selfKey != "" {
		if prio, ok := rankByID[selfKey]; ok && sc.Priority != prio {
			return true
		}
	}
	for _, p := range sc.Peers {
		id := strings.ToLower(strings.TrimSpace(p.ID))
		if id == "" {
			id = strings.ToLower(strings.TrimSpace(p.Label))
		}
		if prio, ok := rankByID[id]; ok && p.Priority != prio {
			return true
		}
	}
	return false
}
func applyScheduleToSyncConfig(sc *config.SyncConfig, selfHostID string, rankByID map[string]int) {
	if sc == nil || len(rankByID) == 0 {
		return
	}
	if selfKey := strings.ToLower(strings.TrimSpace(selfHostID)); selfKey != "" {
		if prio, ok := rankByID[selfKey]; ok {
			sc.Priority = prio
		}
	}
	for i := range sc.Peers {
		id := strings.ToLower(strings.TrimSpace(sc.Peers[i].ID))
		if id == "" {
			id = strings.ToLower(strings.TrimSpace(sc.Peers[i].Label))
		}
		if prio, ok := rankByID[id]; ok {
			sc.Peers[i].Priority = prio
		}
	}
}
func (h *Hub) reconcileMeshScheduleConfig(sched MeshDeviceSchedule, selfHostID string, meshChanged bool) {
	if len(sched.DeviceOrder) == 0 && len(sched.OnDemandDevices) == 0 && !meshChanged {
		return
	}
	h.lanesMu.Lock()
	if h.cfg == nil || h.isClosed() {
		h.lanesMu.Unlock()
		return
	}
	nextTier, nextWeight, wantNode := computeLocalScheduleNodePriority(sched, selfHostID, h.cfg.Node)
	nodeNeeds := wantNode && (h.cfg.Node == nil || h.cfg.Node.PriorityTier != nextTier || h.cfg.Node.PriorityWeight != nextWeight)
	rankByID := buildScheduleSyncRankMap(sched)
	syncNeeds := syncConfigNeedsScheduleUpdate(h.cfg.Sync, selfHostID, rankByID)
	if !meshChanged && !nodeNeeds && !syncNeeds {
		h.lanesMu.Unlock()
		return
	}
	if meshChanged {
		if h.cfg.Mesh == nil {
			h.cfg.Mesh = &config.MeshConfig{}
		}
		h.cfg.Mesh.DeviceOrder, h.cfg.Mesh.OnDemandDevices, h.cfg.Mesh.DeviceOrderUpdatedAt = append([]string(nil), sched.DeviceOrder...), append([]string(nil), sched.OnDemandDevices...), sched.UpdatedAt
	}
	if nodeNeeds {
		var nextNode config.NodeConfig
		if h.cfg.Node != nil {
			nextNode = *h.cfg.Node
		}
		nextNode.PriorityTier, nextNode.PriorityWeight = nextTier, nextWeight
		h.cfg.Node = &nextNode
	}
	if syncNeeds {
		applyScheduleToSyncConfig(h.cfg.Sync, selfHostID, rankByID)
	}
	_ = h.persistMeshNodeAndSyncScheduleLocked(sched, meshChanged, nodeNeeds, nextTier, nextWeight, syncNeeds, selfHostID, rankByID)
	h.lanesMu.Unlock()
	h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": selfHostID, "deviceOrder": sched.DeviceOrder, "onDemandDevices": sched.OnDemandDevices})
}
func (h *Hub) persistMeshNodeAndSyncScheduleLocked(sched MeshDeviceSchedule, saveMesh, syncNode bool, tier string, weight int, syncPriorities bool, selfHostID string, rankByID map[string]int) error {
	if h.cfg == nil || strings.TrimSpace(h.cfg.ConfigPath) == "" {
		return nil
	}
	err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
		if saveMesh {
			if raw.Mesh == nil {
				raw.Mesh = &config.MeshConfig{}
			}
			raw.Mesh.DeviceOrder, raw.Mesh.OnDemandDevices, raw.Mesh.DeviceOrderUpdatedAt = append([]string(nil), sched.DeviceOrder...), append([]string(nil), sched.OnDemandDevices...), sched.UpdatedAt
		}
		if syncNode {
			if raw.Node == nil {
				raw.Node = &config.NodeConfig{}
			}
			raw.Node.PriorityTier, raw.Node.PriorityWeight = tier, weight
		}
		if syncPriorities && raw.Sync != nil {
			applyScheduleToSyncConfig(raw.Sync, selfHostID, rankByID)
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
	selfHostID, cur := h.HostID(), h.MeshDeviceScheduleSnapshot()
	var rawOnDemand []string
	if onDemandDevices != nil {
		rawOnDemand = *onDemandDevices
	} else {
		rawOnDemand = cur.OnDemandDevices
	}
	next, now := normalizeMeshDeviceSchedule(deviceOrder, rawOnDemand, "", selfHostID), time.Now().UTC()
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
	h.cfg.Mesh.DeviceOrder, h.cfg.Mesh.OnDemandDevices, h.cfg.Mesh.DeviceOrderUpdatedAt = append([]string(nil), next.DeviceOrder...), append([]string(nil), next.OnDemandDevices...), next.UpdatedAt
	nextLocalTier, nextLocalWeight, syncLocalNode := "", 0, false
	if selfKey != "" && (h.cfg.Node == nil || h.cfg.Node.EffectivePriorityTier() != protocol.PeerPriorityClientOnly) {
		if onDemandSet[selfKey] {
			syncLocalNode, nextLocalTier, nextLocalWeight = true, protocol.PeerPriorityOnDemand, protocol.DefaultWeightOnDemand
		} else if idx, ok := orderRank[selfKey]; ok {
			syncLocalNode, nextLocalTier, nextLocalWeight = true, protocol.PeerPriorityPrimary, protocol.MaxPeerPriorityWeight-idx
			if nextLocalWeight < protocol.DefaultWeightPrimary {
				nextLocalWeight = protocol.DefaultWeightPrimary
			}
		}
	}
	if syncLocalNode {
		var nextNode config.NodeConfig
		if h.cfg.Node != nil {
			nextNode = *h.cfg.Node
		}
		nextNode.PriorityTier, nextNode.PriorityWeight = nextLocalTier, nextLocalWeight
		h.cfg.Node = &nextNode
	}
	if err := h.persistMeshAndNodeScheduleLocked(next, syncLocalNode, nextLocalTier, nextLocalWeight); err != nil {
		h.cfg.Mesh, h.cfg.Node = prevMesh, prevNode
		h.lanesMu.Unlock()
		return MeshDeviceSchedule{}, fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	h.recordMeshScheduleToEventLog(next)
	h.notifyLocalSyncChange("eventlog", "")
	h.notifyLocalSyncChange("portable", "")
	h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": selfHostID, "deviceOrder": next.DeviceOrder, "onDemandDevices": next.OnDemandDevices})
	return next, nil
}
func (h *Hub) persistMeshAndNodeScheduleLocked(sched MeshDeviceSchedule, syncNode bool, tier string, weight int) error {
	if h.cfg == nil || strings.TrimSpace(h.cfg.ConfigPath) == "" {
		return nil
	}
	err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
		if raw.Mesh == nil {
			raw.Mesh = &config.MeshConfig{}
		}
		raw.Mesh.DeviceOrder, raw.Mesh.OnDemandDevices, raw.Mesh.DeviceOrderUpdatedAt = append([]string(nil), sched.DeviceOrder...), append([]string(nil), sched.OnDemandDevices...), sched.UpdatedAt
		if syncNode {
			if raw.Node == nil {
				raw.Node = &config.NodeConfig{}
			}
			raw.Node.PriorityTier, raw.Node.PriorityWeight = tier, weight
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
		seenOrder[kkey], order = true, append(order, kid)
	}
	targetKey, nextOrder := strings.ToLower(targetID), make([]string, 0, len(order)+1)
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
func (h *Hub) RemoveDeviceFromMeshSchedule(deviceID string) error {
	if h == nil || h.cfg == nil {
		return nil
	}
	selfHostID := h.HostID()
	targetID := canonicalizeScheduleDeviceID(deviceID, selfHostID)
	if targetID == "" {
		return nil
	}
	cur := h.MeshDeviceScheduleSnapshot()
	found := false
	nextOrder := make([]string, 0, len(cur.DeviceOrder))
	for _, id := range cur.DeviceOrder {
		if strings.EqualFold(id, targetID) {
			found = true
			continue
		}
		nextOrder = append(nextOrder, id)
	}
	nextOnDemand := make([]string, 0, len(cur.OnDemandDevices))
	for _, id := range cur.OnDemandDevices {
		if strings.EqualFold(id, targetID) {
			found = true
			continue
		}
		nextOnDemand = append(nextOnDemand, id)
	}
	if !found {
		return nil
	}
	_, err := h.SetMeshDeviceSchedule(nextOrder, &nextOnDemand)
	return err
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
	selfKey, orderRank := strings.ToLower(selfHostID), make(map[string]int, len(sched.DeviceOrder))
	for i, id := range sched.DeviceOrder {
		if key := strings.ToLower(strings.TrimSpace(id)); key != "" {
			orderRank[key] = i
		}
	}
	onDemandSet := make(map[string]bool, len(sched.OnDemandDevices))
	for _, id := range sched.OnDemandDevices {
		if key := strings.ToLower(strings.TrimSpace(id)); key != "" {
			onDemandSet[key] = true
		}
	}
	out := make([]execplane.PeerCapability, len(peers))
	copy(out, peers)
	for i := range out {
		p := out[i]
		if p.EffectiveTier() == execplane.PriorityClientOnly {
			p.PriorityTier, p.PriorityWeight = execplane.PriorityClientOnly, 0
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
			p.PriorityTier, p.PriorityWeight = execplane.PriorityOnDemand, execplane.DefaultWeightOnDemand
		} else if idx, ok := orderRank[key]; ok {
			p.PriorityTier = execplane.PriorityPrimary
			weight := protocol.MaxPeerPriorityWeight - idx
			if weight < protocol.DefaultWeightPrimary {
				weight = protocol.DefaultWeightPrimary
			}
			p.PriorityWeight = weight
		} else if p.EffectiveTier() == execplane.PriorityOnDemand {
			p.PriorityTier, p.PriorityWeight = execplane.PriorityOnDemand, execplane.DefaultWeightOnDemand
		} else {
			p.PriorityTier, p.PriorityWeight = execplane.PriorityStandard, execplane.DefaultWeightStandard
		}
		out[i] = p
	}
	return out
}
