package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
)

const meshRoutineSlotStreamPrefix, meshRoutineSlotEventKind = "routine:slot:", "routine.slot.recorded"
const (
	MeshRoutineLeaseTTL               = 5 * time.Minute
	LegacyMeshRoutineLeaseTTL         = 30 * time.Minute
	MeshRoutineLeaseHeartbeatInterval = 90 * time.Second
	MeshDeviceCapsOnlineTTL           = 2 * time.Minute
	MeshLeaderReasonIsolatedStandby   = "isolated standby (no online mesh peers)"
)

type meshRoutineSlotEvent struct {
	SlotKey     string `json:"slotKey"`
	BotID       string `json:"botId,omitempty"`
	RoutineID   string `json:"routineId,omitempty"`
	Status      string `json:"status,omitempty"`
	HostID      string `json:"hostId,omitempty"`
	RecordedAt  string `json:"recordedAt,omitempty"`
	LeaseTTLSec int    `json:"leaseTtlSec,omitempty"`
}

func (h *Hub) SetElectionVetoReason(reason string) {
	if h == nil {
		return
	}
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		h.electionVetoReason.Store(nil)
		return
	}
	h.electionVetoReason.Store(&trimmed)
}

func (h *Hub) ElectionVetoReason() string {
	if h == nil {
		return ""
	}
	if p := h.electionVetoReason.Load(); p != nil && *p != "" {
		return *p
	}
	if cfg := h.Config(); cfg != nil {
		return strings.TrimSpace(cfg.ConfigVetoReason)
	}
	return ""
}

func (h *Hub) getClusterManifestMeta() string {
	if h == nil || h.store == nil {
		return ""
	}
	if raw := strings.TrimSpace(h.store.GetMeta(cluster.ManifestMetaKey)); raw != "" {
		return raw
	}
	return strings.TrimSpace(h.store.GetMeta(cluster.LegacyManifestMetaKey))
}

func (h *Hub) ClusterManifestInfo() (fingerprint string, epoch int64) {
	if h == nil || h.store == nil {
		return "", 0
	}
	raw := h.getClusterManifestMeta()
	if raw == "" {
		return "", 0
	}
	var cm cluster.ClusterManifest
	if err := json.Unmarshal([]byte(raw), &cm); err != nil {
		return "", 0
	}
	return cm.ClusterFingerprint(), cm.Epoch
}

func (h *Hub) ClusterFingerprint() string {
	fp, _ := h.ClusterManifestInfo()
	return fp
}

func (h *Hub) selfCanonicalScheduleID() string {
	if h == nil {
		return "local"
	}
	if id := strings.TrimSpace(h.HostID()); id != "" {
		return id
	}
	h.lanesMu.RLock()
	var nodeID string
	zzIf(h.cfg != nil && h.cfg.Node != nil, func() { nodeID = strings.TrimSpace(h.cfg.Node.ID) })
	h.lanesMu.RUnlock()
	return cmp.Or(nodeID, "local")
}
func (h *Hub) isFullMeshPeerOnline(peerID string) bool {
	if h == nil {
		return false
	}
	mn := h.MeshNode()
	if mn == nil {
		return false
	}
	pid, ok := h.ResolveDeviceMeshPeer(peerID)
	if !ok || pid.IsZero() || pid == mn.PeerID() || h.isMeshPeerRevoked(pid) {
		return false
	}
	for _, connected := range mn.ConnectedPeers() {
		if connected == pid {
			return true
		}
	}
	key := strings.ToLower(strings.TrimSpace(peerID))
	st := h.execPlaneState()
	st.mu.Lock()
	cap, hasCap := st.meshDeviceCaps[key]
	lastSeen := st.meshDeviceCapsLastSeen[key]
	st.mu.Unlock()
	if hasCap && cap.Online && !lastSeen.IsZero() && time.Since(lastSeen) <= MeshDeviceCapsOnlineTTL {
		return true
	}
	return false
}
func (h *Hub) ResolveRoutineTargetDevice(ctx context.Context, rawTarget string) (isLocal bool, isOnline bool, canonicalID string) {
	isLocal, isOnline, canonicalID, _ = h.ResolveRoutineTargetDeviceInfo(ctx, rawTarget)
	return isLocal, isOnline, canonicalID
}
func (h *Hub) ResolveRoutineTargetDeviceInfo(ctx context.Context, rawTarget string) (isLocal bool, isOnline bool, canonicalID string, displayName string) {
	target := strings.TrimSpace(rawTarget)
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "host:") {
		target = strings.TrimSpace(target[len("host:"):])
	} else if strings.HasPrefix(lower, "node:") {
		target = strings.TrimSpace(target[len("node:"):])
	}
	selfID := h.selfCanonicalScheduleID()
	if target == "" || strings.EqualFold(target, "auto") {
		return false, false, "", ""
	}
	if strings.EqualFold(target, "local") || strings.EqualFold(target, selfID) || h.isLocalNodeTarget(target) {
		selfName := selfID
		if h != nil {
			if ns := h.NodeSettings(); strings.TrimSpace(ns.Name) != "" {
				selfName = strings.TrimSpace(ns.Name)
			}
		}
		return true, true, selfID, selfName
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	for _, p := range h.buildExecPlanePeers(ctx, "") {
		if p.IsLocal {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(p.PeerID), target) || strings.EqualFold(strings.TrimSpace(p.Name), target) {
			cid := strings.TrimSpace(p.PeerID)
			if cid == "" {
				cid = target
			}
			name := cmp.Or(strings.TrimSpace(p.Name), cid)
			online := p.Online && !p.IsClientOnly()
			if online && h.MeshNode() != nil {
				if _, isMeshPeer := h.ResolveDeviceMeshPeer(cid); isMeshPeer {
					online = h.isFullMeshPeerOnline(cid)
				}
			}
			return false, online, cid, name
		}
	}
	return false, false, target, target
}
func (h *Hub) IsHighestConfiguredScheduleDevice() bool {
	return h.MeshScheduleHigherDeviceCount() == 0
}
func (h *Hub) MeshScheduleHigherDeviceCount() int {
	if h == nil {
		return 0
	}
	sched := h.MeshDeviceScheduleSnapshot()
	if len(sched.DeviceOrder) == 0 {
		return 0
	}
	selfID := strings.TrimSpace(h.selfCanonicalScheduleID())
	onDemand := make(map[string]bool, len(sched.OnDemandDevices))
	for _, id := range sched.OnDemandDevices {
		if k := strings.ToLower(strings.TrimSpace(id)); k != "" {
			onDemand[k] = true
		}
	}
	higher := 0
	for _, raw := range sched.DeviceOrder {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if strings.EqualFold(id, selfID) {
			return higher
		}
		if !onDemand[strings.ToLower(id)] {
			higher++
		}
	}
	return higher
}
func (h *Hub) IsLocalPeerClientOnly() bool {
	if h == nil {
		return false
	}
	return h.NodeSettings().PriorityTier == "client_only"
}
type ScheduleLeaderOptions struct {
	RequiresBins []string
}

func (h *Hub) IsMeshScheduleLeader(ctx context.Context) (bool, string, string) {
	return h.IsMeshScheduleLeaderFor(ctx, ScheduleLeaderOptions{})
}

func (h *Hub) IsMeshScheduleLeaderFor(ctx context.Context, opts ScheduleLeaderOptions) (bool, string, string) {
	if h == nil {
		return true, "local", "standalone"
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	selfID, allPeers := h.selfCanonicalScheduleID(), h.buildExecPlanePeers(ctx, "")
	type leaderCandidate struct {
		peer        execplane.PeerCapability
		canonicalID string
		isOnDemand  bool
		binRank     int
	}
	binRankFor := func(p execplane.PeerCapability) int {
		if len(opts.RequiresBins) == 0 {
			return 0
		}
		if p.HasAllBins(opts.RequiresBins) {
			return 0
		}
		if !p.BinsKnown() {
			return 1
		}
		return 2
	}
	var localPeer *execplane.PeerCapability
	cands, remoteMeshCount := make([]leaderCandidate, 0, len(allPeers)), 0
	for _, p := range allPeers {
		if p.IsLocal {
			cp := p
			if localPeer = &cp; !p.IsClientOnly() && p.Online {
				cands = append(cands, leaderCandidate{peer: p, canonicalID: selfID, isOnDemand: p.EffectiveTier() == execplane.PriorityOnDemand, binRank: binRankFor(p)})
			}
			continue
		}
		if !p.Online || p.IsClientOnly() {
			continue
		}
		if !h.isFullMeshPeerOnline(p.PeerID) {
			continue
		}
		remoteMeshCount++
		cands = append(cands, leaderCandidate{peer: p, canonicalID: strings.TrimSpace(p.PeerID), isOnDemand: p.EffectiveTier() == execplane.PriorityOnDemand, binRank: binRankFor(p)})
	}
	sortCands := func() {
		slices.SortFunc(cands, func(a, b leaderCandidate) int {
			if a.binRank != b.binRank {
				if a.binRank < b.binRank {
					return -1
				}
				return 1
			}
			return compareScheduleLeaderCandidates(a.peer, a.canonicalID, a.isOnDemand, b.peer, b.canonicalID, b.isOnDemand)
		})
	}
	if localPeer != nil && localPeer.IsClientOnly() {
		if len(cands) > 0 {
			sortCands()
			return false, cands[0].canonicalID, "local peer is client_only"
		}
		return false, "", "local peer is client_only"
	}
	if remoteMeshCount == 0 || len(cands) <= 1 {
		if h.MeshScheduleHigherDeviceCount() > 0 {
			return true, selfID, MeshLeaderReasonIsolatedStandby
		}
		return true, selfID, "standalone"
	}
	sortCands()
	winner := cands[0]
	if winner.peer.IsLocal {
		selfFP, selfEpoch := h.ClusterManifestInfo()
		for _, c := range cands[1:] {
			if peerFP := strings.TrimSpace(c.peer.ClusterFingerprint); selfFP != "" && peerFP != "" && peerFP != selfFP {
				log.Printf("[cluster] ALERT: split-brain detected: local clusterFingerprint=%s != peer %s clusterFingerprint=%s", selfFP, c.canonicalID, peerFP)
				return false, c.canonicalID, fmt.Sprintf("split_brain_cluster_fingerprint_mismatch: local=%s peer=%s", selfFP, peerFP)
			}
			if selfEpoch > 0 && c.peer.ManifestEpoch > selfEpoch {
				log.Printf("[cluster] ALERT: manifest epoch behind: local epoch=%d < peer %s epoch=%d", selfEpoch, c.canonicalID, c.peer.ManifestEpoch)
				return false, c.canonicalID, fmt.Sprintf("split_brain_manifest_epoch_behind: local=%d peer=%d", selfEpoch, c.peer.ManifestEpoch)
			}
			if c.peer.ProtocolVersion > protocol.CurrentProtocol ||
				(strings.TrimSpace(c.peer.MinSupportedVersion) != "" && protocol.IsVersionNewer(c.peer.MinSupportedVersion, protocol.AppVersion)) ||
				(strings.TrimSpace(c.peer.Version) != "" && protocol.IsVersionNewer(c.peer.Version, protocol.AppVersion)) {
				return false, c.canonicalID, fmt.Sprintf("upgrade_required: mesh peer %s advertises newer version/protocol", c.canonicalID)
			}
		}
		return true, winner.canonicalID, fmt.Sprintf("mesh leader (%s, weight=%d)", winner.peer.EffectiveTier(), winner.peer.EffectiveWeight())
	}
	if len(opts.RequiresBins) > 0 && localPeer != nil && binRankFor(*localPeer) > winner.binRank {
		return false, winner.canonicalID, fmt.Sprintf("capable mesh peer %s satisfies required binaries", winner.canonicalID)
	}
	return false, winner.canonicalID, fmt.Sprintf("higher-priority mesh peer %s (%s, weight=%d)", winner.canonicalID, winner.peer.EffectiveTier(), winner.peer.EffectiveWeight())
}
func compareScheduleLeaderCandidates(a execplane.PeerCapability, aID string, aOnDemand bool, b execplane.PeerCapability, bID string, bOnDemand bool) int {
	if aOnDemand != bOnDemand {
		if !aOnDemand {
			return -1
		}
		return 1
	}
	if aw, bw := a.EffectiveWeight(), b.EffectiveWeight(); aw != bw {
		if aw > bw {
			return -1
		}
		return 1
	}
	if a.OnBattery != b.OnBattery {
		if !a.OnBattery {
			return -1
		}
		return 1
	}
	return strings.Compare(strings.ToLower(strings.TrimSpace(aID)), strings.ToLower(strings.TrimSpace(bID)))
}
func (h *Hub) recordMeshRoutineSlot(run state.RoutineRun) {
	if h == nil {
		return
	}
	slotKey := strings.TrimSpace(run.SlotKey)
	if slotKey == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	leaseTTLSec := 0
	if strings.EqualFold(strings.TrimSpace(run.Status), "running") {
		leaseTTLSec = int(MeshRoutineLeaseTTL.Seconds())
	}
	raw, err := json.Marshal(meshRoutineSlotEvent{SlotKey: slotKey, BotID: strings.TrimSpace(run.BotID), RoutineID: strings.TrimSpace(run.RoutineID), Status: strings.TrimSpace(run.Status), HostID: h.selfCanonicalScheduleID(), RecordedAt: time.Now().UTC().Format(time.RFC3339Nano), LeaseTTLSec: leaseTTLSec})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshRoutineSlotStreamPrefix+slotKey, meshRoutineSlotEventKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}
func (h *Hub) RecordMeshRoutineSlotStarted(botID, routineID, slotKey string) {
	if h == nil || strings.TrimSpace(slotKey) == "" {
		return
	}
	h.recordMeshRoutineSlot(state.RoutineRun{BotID: botID, RoutineID: routineID, SlotKey: slotKey, Status: "running"})
}
func (h *Hub) RenewMeshRoutineSlotLease(botID, routineID, slotKey string) {
	if h == nil || strings.TrimSpace(slotKey) == "" {
		return
	}
	h.recordMeshRoutineSlot(state.RoutineRun{BotID: botID, RoutineID: routineID, SlotKey: slotKey, Status: "running"})
}
func (h *Hub) StartMeshRoutineSlotLeaseLoop(ctx context.Context, botID, routineID, slotKey string) func() {
	return h.startMeshRoutineSlotLeaseLoopInterval(ctx, botID, routineID, slotKey, MeshRoutineLeaseHeartbeatInterval)
}
func (h *Hub) startMeshRoutineSlotLeaseLoopInterval(ctx context.Context, botID, routineID, slotKey string, interval time.Duration) func() {
	if h == nil || strings.TrimSpace(slotKey) == "" || interval <= 0 {
		return func() {}
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-lctx.Done():
				return
			case <-t.C:
				h.RenewMeshRoutineSlotLease(botID, routineID, slotKey)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
func (h *Hub) HasMeshRoutineSlotKey(slotKey string, completedOnly bool) bool {
	if slotKey = strings.TrimSpace(slotKey); h == nil || slotKey == "" {
		return false
	}
	if h.store != nil {
		if completedOnly {
			if h.store.HasCompletedRoutineSlotKey(slotKey) {
				return true
			}
		} else if h.store.HasRoutineSlotKey(slotKey) {
			return true
		}
	}
	evLog := h.EventLog()
	if evLog == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(ctx, meshRoutineSlotStreamPrefix+slotKey, eventlog.HLC{}, 0)
	if err != nil || len(events) == 0 {
		return false
	}
	if !completedOnly {
		return true
	}
	latestByHost := make(map[string]meshRoutineSlotEvent)
	for _, ev := range events {
		var rec meshRoutineSlotEvent
		if json.Unmarshal(ev.Payload, &rec) != nil {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(rec.Status))
		if st == "" || st == "ok" || st == "completed" {
			return true
		}
		hostKey := strings.ToLower(strings.TrimSpace(rec.HostID))
		latestByHost[hostKey] = rec
	}
	now := time.Now().UTC()
	for _, rec := range latestByHost {
		if strings.EqualFold(strings.TrimSpace(rec.Status), "running") {
			leaseTTL := LegacyMeshRoutineLeaseTTL
			if rec.LeaseTTLSec > 0 {
				leaseTTL = time.Duration(rec.LeaseTTLSec) * time.Second
			}
			if recAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rec.RecordedAt)); err == nil && now.Sub(recAt) > leaseTTL {
				continue
			}
			return true
		}
	}
	return false
}
