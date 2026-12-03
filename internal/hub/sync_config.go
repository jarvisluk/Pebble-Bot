package hub

import (
	"bot-hub/internal/config"
	"errors"
	"fmt"
	"os"
	"strings"
)

func (h *Hub) isClosed() bool {
	if h == nil {
		return true
	}
	h.closeMu.Lock()
	closed := h.closed
	h.closeMu.Unlock()
	return closed
}

func cloneBotsSlice(bots []config.BotConfig) []config.BotConfig {
	if bots == nil {
		return nil
	}
	out := make([]config.BotConfig, len(bots))
	for i, b := range bots {
		cp := b
		if b.Schedules != nil {
			cp.Schedules = make([]config.ScheduleConfig, len(b.Schedules))
			copy(cp.Schedules, b.Schedules)
		}
		if b.Env != nil {
			cp.Env = make(map[string]string, len(b.Env))
			for k, v := range b.Env {
				cp.Env[k] = v
			}
		}
		if b.CoordinatorCanApprove != nil {
			v := *b.CoordinatorCanApprove
			cp.CoordinatorCanApprove = &v
		}
		if b.AutoApprove != nil {
			v := *b.AutoApprove
			cp.AutoApprove = &v
		}
		cp.SessionContext = cloneSessionContextConfig(b.SessionContext)
		out[i] = cp
	}
	return out
}

func cloneSyncConfig(sc *config.SyncConfig) *config.SyncConfig {
	if sc == nil {
		return nil
	}
	cp := *sc
	if sc.AutoSync != nil {
		v := *sc.AutoSync
		cp.AutoSync = &v
	}
	if sc.Peers != nil {
		cp.Peers = make([]config.SyncPeerConfig, len(sc.Peers))
		copy(cp.Peers, sc.Peers)
	}
	if sc.Git != nil {
		g := *sc.Git
		cp.Git = &g
	}
	if sc.WebDAV != nil {
		w := *sc.WebDAV
		cp.WebDAV = &w
	}
	return &cp
}

// ExportPortableBundle safely snapshots the portable bot and memory config
// under the hub's lane lock.
func (h *Hub) ExportPortableBundle(sourceHost string) config.PortableBundle {
	if h == nil {
		return config.PortableBundle{}
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return config.PortableBundle{}
	}
	return config.ExportPortable(h.cfg, sourceHost)
}

// ApplyPortableBundle merges a portable sync bundle into HubConfig under
// lanesMu, reconciles active bot lanes and schedules, and returns a detached
// HubConfig snapshot safe for rebuilding workspace glue outside the lock.
func (h *Hub) ApplyPortableBundle(bundle config.PortableBundle) (changed bool, added []string, updated []string, cfgSnap *config.HubConfig, err error) {
	if h == nil || h.cfg == nil {
		return false, nil, nil, nil, errors.New("hub unavailable")
	}

	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return false, nil, nil, nil, ErrHubClosed
	}

	prevBots := cloneBotsSlice(h.cfg.Bots)
	prevMem := cloneMemoryConfig(h.cfg.Memory)
	prevProjects := config.CloneProjects(h.cfg.Projects)

	changed, added, updated, err = config.ApplyPortable(h.cfg, bundle)
	if err != nil {
		h.cfg.Bots = prevBots
		h.cfg.Memory = prevMem
		h.cfg.Projects = prevProjects
		h.lanesMu.Unlock()
		return false, nil, nil, nil, err
	}

	updatedSet := make(map[string]bool, len(updated))
	for _, id := range updated {
		updatedSet[id] = true
	}

	cfgByID := make(map[string]bool, len(h.cfg.Bots))
	for _, b := range h.cfg.Bots {
		cfgByID[b.ID] = true
	}

	type removedLane struct {
		botID string
		lane  *botLane
	}
	var removed []removedLane
	for id, lane := range h.lanes {
		if !cfgByID[id] {
			delete(h.lanes, id)
			lane.beginStop(errTurnUserStopped)
			removed = append(removed, removedLane{botID: id, lane: lane})
		}
	}

	var addedSnaps []botLaneSnapshot
	var updatedSnaps []botLaneSnapshot
	nextOrder := make([]string, 0, len(h.cfg.Bots))
	for i := range h.cfg.Bots {
		b := h.cfg.Bots[i]
		nextOrder = append(nextOrder, b.ID)
		if lane, exists := h.lanes[b.ID]; exists {
			lane.bot = b
			if updatedSet[b.ID] {
				updatedSnaps = append(updatedSnaps, h.snapshotLaneLocked(lane))
			}
			continue
		}
		config.NormalizeBot(&b, h.cfg)
		h.cfg.Bots[i] = b
		h.startLaneLocked(b)
		h.syncBotWorkspaceTokenLocked(&b)
		if lane := h.lanes[b.ID]; lane != nil {
			addedSnaps = append(addedSnaps, h.snapshotLaneLocked(lane))
		}
	}
	h.order = nextOrder

	cfgSnap = &config.HubConfig{
		ProjectRoot: h.cfg.ProjectRoot,
		SharedDir:   h.cfg.SharedDir,
		Projects:    config.CloneProjects(h.cfg.Projects),
		Bots:        cloneBotsSlice(h.cfg.Bots),
	}
	h.lanesMu.Unlock()

	for _, rem := range removed {
		rem.lane.beginStop(errTurnUserStopped)
		h.cancelIsolatedByBot(rem.botID)
		h.cancelTasksByBot(rem.botID)
		if h.desktop != nil {
			h.desktop.CancelTakeoversByBot(rem.botID)
		}
		h.CancelApprovalsByBot(rem.botID)
		h.CancelQuestionsByBot(rem.botID)
		h.clearSessionAllow(rem.botID)
		h.RevokeBotToken(rem.botID)
		if h.localDeskPool != nil {
			h.localDeskPool.RemoveSlot(rem.botID)
		}
		rem.lane.waitStopped()
		h.InvalidateBotStatusCache(rem.botID)
		h.stageMu.Lock()
		delete(h.latestStages, rem.botID)
		if h.stageGen == nil {
			h.stageGen = make(map[string]uint64)
		}
		h.stageGen[rem.botID]++
		h.stageMu.Unlock()
		h.broadcast(Event{
			Type:    "bot_deleted",
			BotID:   rem.botID,
			Payload: map[string]any{"id": rem.botID},
		})
	}
	for _, snap := range addedSnaps {
		h.InvalidateBotStatusCache(snap.bot.ID)
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_created", BotID: st.ID, Payload: st})
	}
	for _, snap := range updatedSnaps {
		h.InvalidateBotStatusCache(snap.bot.ID)
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
	}
	if changed {
		h.notifySchedulesChanged()
	}
	return changed, added, updated, cfgSnap, nil
}

// ClusterSyncSnapshot returns a race-free snapshot of the sync priority, peers,
// and legacy single-peer settings.
func (h *Hub) ClusterSyncSnapshot() (priority int, peers []config.SyncPeerConfig, peerURL string, peerToken string) {
	priority = 10
	if h == nil {
		return priority, nil, "", ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil || h.cfg.Sync == nil {
		return priority, nil, "", ""
	}
	sc := h.cfg.Sync
	priority = sc.EffectivePriority()
	if len(sc.Peers) > 0 {
		peers = make([]config.SyncPeerConfig, len(sc.Peers))
		copy(peers, sc.Peers)
	}
	return priority, peers, sc.PeerURL, sc.PeerToken
}

func persistSyncConfigLocked(cfg *config.HubConfig, mutateRaw func(sc *config.SyncConfig)) error {
	if cfg == nil || strings.TrimSpace(cfg.ConfigPath) == "" {
		return nil
	}
	err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		if raw.Sync == nil {
			raw.Sync = &config.SyncConfig{}
		}
		mutateRaw(raw.Sync)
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

// ReorderClusterHosts updates host priority ordering under lanesMu and persists
// the updated configuration, rolling back in-memory state if persistence fails.
func (h *Hub) ReorderClusterHosts(selfHostID string, hostIDs []string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	rankByID := make(map[string]int, len(hostIDs))
	for i, raw := range hostIDs {
		id := strings.TrimSpace(raw)
		if id != "" {
			rankByID[id] = (i + 1) * 10
		}
	}

	apply := func(sc *config.SyncConfig) {
		if prio, ok := rankByID[selfHostID]; ok {
			sc.Priority = prio
		}
		for i := range sc.Peers {
			id := strings.TrimSpace(sc.Peers[i].ID)
			if id == "" {
				id = strings.TrimSpace(sc.Peers[i].Label)
			}
			if prio, ok := rankByID[id]; ok {
				sc.Peers[i].Priority = prio
			}
		}
	}

	h.lanesMu.Lock()
	prevSync := cloneSyncConfig(h.cfg.Sync)
	if h.cfg.Sync == nil {
		h.cfg.Sync = &config.SyncConfig{}
	}
	apply(h.cfg.Sync)
	if err := persistSyncConfigLocked(h.cfg, apply); err != nil {
		h.cfg.Sync = prevSync
		h.lanesMu.Unlock()
		return fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	return nil
}

// RemoveClusterHost removes a configured peer host under lanesMu and persists
// the change, rolling back in-memory state if persistence fails.
func (h *Hub) RemoveClusterHost(targetID string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	targetID = strings.TrimSpace(targetID)

	apply := func(sc *config.SyncConfig) {
		kept := make([]config.SyncPeerConfig, 0, len(sc.Peers))
		for _, p := range sc.Peers {
			id := strings.TrimSpace(p.ID)
			if id == "" {
				id = strings.TrimSpace(p.Label)
			}
			if id == targetID {
				continue
			}
			kept = append(kept, p)
		}
		sc.Peers = kept
		if targetID == "peer" && len(kept) == 0 {
			sc.PeerURL = ""
			sc.PeerToken = ""
		}
	}

	h.lanesMu.Lock()
	if h.cfg.Sync == nil {
		h.lanesMu.Unlock()
		return nil
	}
	prevSync := cloneSyncConfig(h.cfg.Sync)
	apply(h.cfg.Sync)
	if err := persistSyncConfigLocked(h.cfg, apply); err != nil {
		h.cfg.Sync = prevSync
		h.lanesMu.Unlock()
		return fmt.Errorf("save config: %w", err)
	}
	h.lanesMu.Unlock()
	return nil
}
